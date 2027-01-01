package hostagent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
)

// Pulse closes the connection on a message over 1 MiB, which loses the result
// and cancels everything else the agent is running.
func TestLargeCommandOutputReachesPulse(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	server := agentexec.NewServer(func(string, string, string) bool { return true })
	defer server.Shutdown()
	ts := httptest.NewServer(http.HandlerFunc(server.HandleWebSocket))
	defer ts.Close()
	client := &CommandClient{
		pulseURL: ts.URL, apiToken: "token", agentID: "agent-1", hostname: "host-1",
		platform: "linux", version: "1.2.3", logger: zerolog.Nop(), done: make(chan struct{}),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	go func() { _ = client.connectAndHandle(ctx) }()
	for !server.IsAgentConnected("agent-1") {
		if ctx.Err() != nil {
			t.Fatal("agent did not connect")
		}
		time.Sleep(10 * time.Millisecond)
	}

	for name, command := range map[string]string{
		"long text":   `yes 'a line of an ordinary log file' | head -c 3000000`,
		"markup":      `yes '<tag attr="x">&amp;</tag>' | head -c 900000`,
		"not text":    `head -c 900000 /dev/zero | tr '\0' '\377'`,
		"two streams": `yes out | head -c 800000; yes err | head -c 800000 >&2`,
	} {
		result, err := server.ExecuteCommand(ctx, "agent-1", agentexec.ExecuteCommandPayload{Command: command, Trusted: true, Timeout: 20})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !result.Success || len(result.Stdout) < 100000 || !strings.HasSuffix(result.Stdout, outputTruncatedMsg) {
			t.Errorf("%s: success=%v error=%q with %d bytes of output, want a cut result", name, result.Success, result.Error, len(result.Stdout))
		}
	}
}

func TestLimitCommandResultOutput(t *testing.T) {
	small := commandResultPayload{Stdout: "ok\n", Stderr: "warn"}
	limitCommandResultOutput(&small, 1000)
	if small.Stdout != "ok\n" || small.Stderr != "warn" {
		t.Fatalf("output that fits was changed: %+v", small)
	}
	for _, text := range []string{"plain", "\x00\x01\b\f\n\r\t\"\\", "<&>\u2028\u2029", "\xff\xfe", "é€😀", "\x7f"} {
		encoded, err := json.Marshal(text)
		if err != nil {
			t.Fatal(err)
		}
		size, end := jsonTextPrefix(text, 1000)
		if want := len(encoded) - 2; size < want || end != len(text) {
			t.Errorf("%q: counted %d bytes, JSON takes %d", text, size, want)
		}
	}
	// Errors stay readable next to a flood of output.
	flood := commandResultPayload{Stdout: strings.Repeat("x", 5000), Stderr: strings.Repeat("e", 200)}
	limitCommandResultOutput(&flood, 1000)
	if flood.Stderr != strings.Repeat("e", 200) || flood.Stdout != strings.Repeat("x", 800)+outputTruncatedMsg {
		t.Fatalf("kept %d bytes of stdout and %d of stderr", len(flood.Stdout), len(flood.Stderr))
	}
}
