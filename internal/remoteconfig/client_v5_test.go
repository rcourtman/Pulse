package remoteconfig

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestFetchV5RollbackAndReupgrade(t *testing.T) {
	pub, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PULSE_AGENT_CONFIG_PUBLIC_KEYS", base64.StdEncoding.EncodeToString(pub))
	t.Setenv("PULSE_AGENT_CONFIG_SIGNATURE_REQUIRED", "true")
	var modern atomic.Bool
	var mode atomic.Value
	mode.Store("valid")
	var v5Fetches, unifiedFetches atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/pulse/api/version" {
			if modern.Load() {
				_, _ = io.WriteString(w, `{"version":"6.11.0"}`)
			} else {
				_, _ = io.WriteString(w, `{"version":"v5.1.36"}`)
			}
			return
		}
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer unchanged" || r.Header.Get("X-API-Token") != "unchanged" {
			t.Error("unexpected request or credential")
		}
		path := r.URL.Path
		if !modern.Load() && strings.HasPrefix(path, "/pulse/api/agents/agent/") {
			http.NotFound(w, r)
			return
		}
		idField := "hostId"
		kind := "host"
		if modern.Load() {
			idField = "agentId"
			kind = "agent"
		}
		switch path {
		case "/pulse/api/agents/" + kind + "/lookup":
			if r.URL.Query().Get("hostname") != "lab node" {
				t.Error("wrong hostname")
			}
			_, _ = fmt.Fprintf(w, `{"success":true,"%s":{"id":"enrolled"}}`, kind)
			return
		case "/pulse/api/agents/" + kind + "/enrolled/config":
			if modern.Load() {
				unifiedFetches.Add(1)
			} else {
				v5Fetches.Add(1)
			}
		default:
			t.Errorf("unexpected config request %s", path)
			w.WriteHeader(500)
			return
		}
		id, signField := "enrolled", idField
		issued := time.Now().UTC()
		switch mode.Load().(string) {
		case "other id":
			id = "unrelated"
		case "expired":
			issued = issued.Add(-time.Hour)
		case "other protocol":
			if modern.Load() {
				signField = "hostId"
			} else {
				signField = "agentId"
			}
		}
		expires := issued.Add(5 * time.Minute)
		// Use the released wire layout independently of the production encoder.
		raw := fmt.Sprintf(`{"%s":"%s","issuedAt":"%s","expiresAt":"%s","commandsEnabled":true,"settings":{"enable_docker":false,"interval":"30s"}}`, signField, id, issued.Format(time.RFC3339Nano), expires.Format(time.RFC3339Nano))
		signature := base64.StdEncoding.EncodeToString(ed25519.Sign(private, []byte(raw)))
		if mode.Load() == "unsigned" {
			signature = ""
		}
		cfg := map[string]any{"issuedAt": issued, "expiresAt": expires, "commandsEnabled": true, "signature": signature, "settings": map[string]any{"interval": "30s", "enable_docker": false}}
		if mode.Load() == "tampered" {
			cfg["commandsEnabled"] = false
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, idField: id, "config": cfg})
	}))
	defer server.Close()
	client := New(Config{PulseURL: server.URL + "/pulse/", APIToken: "unchanged", AgentID: "local", Hostname: "lab node"})
	defer client.Close()
	for _, current := range []bool{false, true} {
		modern.Store(current)
		for _, test := range []struct{ scenario, want string }{
			{"valid", ""}, {"other id", "agent mismatch"}, {"expired", "expired"}, {"unsigned", "required but missing"},
			{"tampered", "signature verification failed"}, {"other protocol", "signature verification failed"}, {"valid", ""},
		} {
			mode.Store(test.scenario)
			settings, enabled, err := client.Fetch(context.Background())
			if test.want != "" {
				if err == nil || !strings.Contains(err.Error(), test.want) || settings != nil || enabled != nil {
					t.Errorf("modern=%t %s returned config or wrong error: %v", current, test.scenario, err)
				}
			} else if err != nil || settings["interval"] != "30s" || enabled == nil || !*enabled {
				t.Fatalf("modern=%t valid signed config rejected: %v", current, err)
			}
		}
	}
	if unifiedFetches.Load() != 7 || v5Fetches.Load() != 7 {
		t.Errorf("unexpected config retries, unified=%d v5=%d", unifiedFetches.Load(), v5Fetches.Load())
	}
}
