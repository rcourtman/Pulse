package pbs

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// Non-parallel: restores the process logger after the fixture.
func TestGetNodeStatusLogsResponseOnlyAtDebug(t *testing.T) {
	const body = `{"data":{"cpu":0.25,"memory":{"used":40,"total":1000},"other":"escaped \"text\""}}`
	client := &Client{
		baseURL: "https://pbs.example.test/api2/json",
		httpClient: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.Method != http.MethodGet || req.URL.Path != "/api2/json/nodes/localhost/status" {
				return nil, fmt.Errorf("unexpected PBS status request: %s %s", req.Method, req.URL.Path)
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
		})},
	}

	var output bytes.Buffer
	previousLogger, previousLevel := log.Logger, zerolog.GlobalLevel()
	defer func() {
		log.Logger = previousLogger
		zerolog.SetGlobalLevel(previousLevel)
	}()
	for _, tc := range []struct {
		name   string
		local  zerolog.Level
		global zerolog.Level
		debug  bool
	}{
		{"enabled", zerolog.DebugLevel, zerolog.DebugLevel, true},
		{"logger filters", zerolog.InfoLevel, zerolog.DebugLevel, false},
		{"global filters", zerolog.DebugLevel, zerolog.InfoLevel, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			output.Reset()
			log.Logger = zerolog.New(&output).Level(tc.local)
			zerolog.SetGlobalLevel(tc.global)

			status, err := client.GetNodeStatus(t.Context())
			if err != nil || status == nil || status.CPU != 0.25 || status.Memory.Used != 40 || status.Memory.Total != 1000 {
				t.Fatalf("node status = %+v, %v; want observed CPU and memory", status, err)
			}
			var responses []string
			decoder := json.NewDecoder(&output)
			for decoder.More() {
				var entry struct {
					Message  string `json:"message"`
					Response string `json:"response"`
				}
				if err := decoder.Decode(&entry); err != nil {
					t.Fatal(err)
				}
				if entry.Message == "PBS node status response" {
					responses = append(responses, entry.Response)
				}
			}
			if tc.debug {
				if len(responses) != 1 || responses[0] != body {
					t.Fatalf("Debug must emit the original response diagnostic exactly once, got %q", responses)
				}
			} else if len(responses) != 0 {
				t.Fatalf("filtered Debug emitted %d response diagnostics", len(responses))
			}
		})
	}
}
