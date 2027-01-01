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

// A member whose API accepts connections but stops answering must not take the
// whole cluster down with it while its siblings still answer.
func TestNodesReadFailsOverFromMemberThatStopsAnswering(t *testing.T) {
	const nodes = `{"data":[{"node":"pve1","status":"online"}]}`
	for name, broken := range map[string]http.HandlerFunc{
		"hangs": func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() },
		"hangs mid-answer": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "44")
			_, _ = w.Write([]byte(nodes[:20]))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		},
		"cannot reach its own service": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(595) },
		"hangs up":                     func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) },
		"answers a page":               func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>maintenance</html>")) },
		"answers no nodes":             func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"data":null}`)) },
	} {
		t.Run(name, func(t *testing.T) {
			var failing atomic.Bool
			first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if failing.Load() {
					broken(w, r)
					return
				}
				_, _ = w.Write([]byte(nodes))
			}))
			defer first.Close()
			second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(nodes))
			}))
			defer second.Close()

			cc := NewClusterClient("cluster", ClientConfig{
				Host: first.URL, TokenName: "pulse@pve!monitor", TokenValue: "secret", Timeout: 300 * time.Millisecond,
			}, []string{first.URL, second.URL}, nil)
			failing.Store(true)

			if _, err := cc.GetNodes(t.Context()); err != nil {
				t.Fatalf("cluster was not read from the second endpoint: %v", err)
			}
			health := cc.GetHealthStatusWithErrors()
			if health[first.URL].Healthy || health[first.URL].LastError == "" {
				t.Fatalf("the endpoint that stopped answering is reported as %+v", health[first.URL])
			}
			if !health[second.URL].Healthy {
				t.Fatal("the answering endpoint is called unhealthy")
			}
		})
	}
}

// A caller that gives up early says nothing about the endpoint it asked.
func TestNodesReadKeepsEndpointWhenCallerGivesUp(t *testing.T) {
	var slow atomic.Bool
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if slow.Load() {
			<-r.Context().Done()
			return
		}
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer first.Close()
	cc := NewClusterClient("cluster", ClientConfig{Host: first.URL, TokenName: "pulse@pve!monitor", TokenValue: "secret"},
		[]string{first.URL, first.URL + "/"}, nil)
	slow.Store(true)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := cc.GetNodes(ctx); err == nil {
		t.Fatal("expected the abandoned read to fail")
	}
	if !cc.GetHealthStatus()[first.URL] {
		t.Fatal("the caller's own deadline marked the endpoint unhealthy")
	}
}

// Another usable member bounds the wait for a hanging one; the last usable
// member keeps the connection's own timeout.
func TestNodesReadWaitIsShortOnlyWhileAnotherEndpointIsUsable(t *testing.T) {
	cc := &ClusterClient{endpoints: []string{"a", "b"}, nodeHealth: map[string]bool{"a": true, "b": true}}
	ctx, cancel := cc.nodesReadContext(t.Context())
	_, bounded := ctx.Deadline()
	cancel()
	if !bounded {
		t.Fatal("a hanging endpoint would hold up the poll for the whole connection timeout")
	}
	cc.nodeHealth["b"] = false
	ctx, cancel = cc.nodesReadContext(t.Context())
	defer cancel()
	if _, bounded := ctx.Deadline(); bounded {
		t.Fatal("the only usable endpoint lost part of its timeout")
	}
}
