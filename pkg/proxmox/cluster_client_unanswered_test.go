package proxmox

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The request's address is part of a transport error's text. A guest numbered
// 403 (or a host named after rack 403) must not turn an unreachable endpoint
// into a refused login, which is returned without trying the next one.
func TestUnreachableEndpointFailsOverForGuestNumberedLikeARefusal(t *testing.T) {
	answer := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json;charset=UTF-8")
		if r.URL.Path == "/api2/json/nodes" {
			_, _ = w.Write([]byte(`{"data":[{"node":"pve1","status":"online"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"hostname":"web"}}`))
	}
	first := httptest.NewServer(http.HandlerFunc(answer))
	second := httptest.NewServer(http.HandlerFunc(answer))
	defer second.Close()

	cc := NewClusterClient("cluster", ClientConfig{Host: first.URL, TokenName: "pulse@pve!monitor", TokenValue: "secret"},
		[]string{first.URL, second.URL}, nil)
	first.Close()

	cfg, err := cc.GetContainerConfig(t.Context(), "pve1", 403)
	if err != nil {
		t.Fatalf("container 403 was not read from the second endpoint: %v", err)
	}
	if cfg["hostname"] != "web" {
		t.Fatalf("config = %v", cfg)
	}
	if cc.GetHealthStatus()[first.URL] {
		t.Fatal("the unreachable endpoint is still called healthy")
	}
}

// /access/ticket is a protected call: pveproxy hands it to pvedaemon on
// localhost:85. While pvedaemon is down, pveproxy keeps serving the unprotected
// calls and answers the login with 595 "Connection refused" and no body.
func TestExpiredTicketFailsOverWhenSignInServiceIsDown(t *testing.T) {
	var daemonDown atomic.Bool
	server := func(down *atomic.Bool) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api2/json/access/ticket" {
				if down != nil && down.Load() {
					w.WriteHeader(595)
					return
				}
				_, _ = w.Write([]byte(`{"data":{"ticket":"PVE:pulse@pve:1","CSRFPreventionToken":"1:x","username":"pulse@pve"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"node":"pve1","status":"online"}]}`))
		}))
	}
	first, second := server(&daemonDown), server(nil)
	defer first.Close()
	defer second.Close()

	cc := NewClusterClient("cluster", ClientConfig{Host: first.URL, User: "pulse@pve", Password: "correct"},
		[]string{first.URL, second.URL}, nil)
	daemonDown.Store(true)
	client := cc.clients[first.URL]
	client.authMu.Lock()
	client.auth.expiresAt = time.Now().Add(-time.Minute)
	client.authMu.Unlock()

	if _, err := cc.GetNodes(context.Background()); err != nil {
		t.Fatalf("cluster was not read from the second endpoint: %v", err)
	}
	health := cc.GetHealthStatusWithErrors()[first.URL]
	if health.Healthy {
		t.Fatal("the endpoint that cannot sign in is still called healthy")
	}
	if strings.Contains(health.LastError, "check API token or credentials") {
		t.Fatalf("a stopped service is blamed on the credentials: %q", health.LastError)
	}
}
