package api

import (
	"net/http"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// Agents behind a trusted proxy must not share one connection limit: a client
// that fills its own share leaves the others alone.
func TestAgentWebSocketLimitFollowsTheClientBehindATrustedProxy(t *testing.T) {
	t.Setenv("PULSE_TRUSTED_PROXY_CIDRS", "127.0.0.1/32")
	resetTrustedProxyCIDRsForTests()
	t.Cleanup(resetTrustedProxyCIDRsForTests)

	record := newTokenRecord(t, "agent-ws-limit-token-123.12345678", []string{config.ScopeAgentExec}, nil)
	router := newTestRouter(t, newTestConfigWithTokens(t, record), nil, nil, nil, nil, "1.0.0")
	ts := newIPv4HTTPServer(t, router.Handler())
	defer ts.Close()

	dial := func(path, client string) int {
		t.Helper()
		headers := wsHeadersForHTTP(t, ts.URL)
		headers.Set("X-Forwarded-For", client)
		conn, resp, err := websocket.DefaultDialer.Dial(wsURLForHTTP(ts.URL)+path, headers)
		if err == nil {
			t.Cleanup(func() { conn.Close() })
		}
		if resp == nil {
			t.Fatalf("no response: %v", err)
		}
		return resp.StatusCode
	}

	refused := false
	for range 200 {
		if dial("/api/agent/ws", "192.0.2.10") == http.StatusTooManyRequests {
			refused = true
			break
		}
	}
	if !refused {
		t.Fatal("one client was never limited")
	}
	for _, path := range []string{"/api/agent/ws", "/api/agent/proxmox-proxy/ws"} {
		if got := dial(path, "192.0.2.20"); got != http.StatusSwitchingProtocols {
			t.Fatalf("%s for another client = %d, want %d", path, got, http.StatusSwitchingProtocols)
		}
	}
}
