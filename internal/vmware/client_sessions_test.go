package vmware

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// sessionTrackingVCenter wraps the vCenter fixture and counts open logins.
type sessionTrackingVCenter struct {
	mu   sync.Mutex
	next int
	open map[string]bool
}

func (v *sessionTrackingVCenter) openSessions() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.open)
}

func (v *sessionTrackingVCenter) wrap(upstream http.Handler, intercept func(http.ResponseWriter, *http.Request) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := func(kind string) string {
			v.mu.Lock()
			defer v.mu.Unlock()
			v.next++
			id := fmt.Sprintf("%s-%d", kind, v.next)
			v.open[id] = true
			return id
		}
		id := r.Header.Get("vmware-api-session-id")
		switch {
		case r.URL.Path == "/api/session" && r.Method == http.MethodPost:
			fmt.Fprintf(w, "%q", start("automation"))
			return
		case strings.HasSuffix(r.URL.Path, "/Login"):
			w.Header().Set("vmware-api-session-id", start("vi"))
			fmt.Fprint(w, `{}`)
			return
		case r.URL.Path == "/api/session" && r.Method == http.MethodDelete,
			r.URL.Path == "/sdk/vim25/9.0.0.0/SessionManager/SessionManager/Logout" && r.Method == http.MethodPost:
			v.mu.Lock()
			delete(v.open, id)
			v.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if intercept != nil && intercept(w, r) {
			return
		}
		// The fixture checks for its own fixed session names.
		if strings.HasPrefix(id, "automation-") {
			r.Header.Set("vmware-api-session-id", "automation-session")
		} else if strings.HasPrefix(id, "vi-") {
			r.Header.Set("vmware-api-session-id", "vi-session")
		}
		upstream.ServeHTTP(w, r)
	})
}

func newSessionTrackingVCenter(t *testing.T, intercept func(http.ResponseWriter, *http.Request) bool) (*sessionTrackingVCenter, *Client) {
	t.Helper()
	fixture := newVMwareTestServer(t, vmwareTestServerConfig{})
	t.Cleanup(fixture.Close)
	vcenter := &sessionTrackingVCenter{open: map[string]bool{}}
	server := httptest.NewTLSServer(vcenter.wrap(fixture.Config.Handler, intercept))
	t.Cleanup(server.Close)
	client, err := NewClient(ClientConfig{Host: server.URL, Username: "admin", Password: "secret", InsecureSkipVerify: true, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return vcenter, client
}

// Every poll signs in twice. Without a logout each one stayed on vCenter until
// its idle timeout, and vCenter refuses new logins once too many are open.
func TestClientLogsOutOfVCenterAfterEveryCollection(t *testing.T) {
	vcenter, client := newSessionTrackingVCenter(t, nil)
	for range 3 {
		if _, err := client.CollectInventory(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := client.TestConnection(context.Background()); err != nil {
		t.Fatal(err)
	}
	if vcenter.next != 8 || vcenter.openSessions() != 0 {
		t.Fatalf("%d of %d vCenter sessions left open", vcenter.openSessions(), vcenter.next)
	}
}

func TestClientLogsOutOfVCenterWhenCollectionFails(t *testing.T) {
	for name, path := range map[string]string{
		"inventory list":  "/api/vcenter/vm",
		"counter catalog": "/sdk/vim25/9.0.0.0/PerformanceManager/PerformanceManager/perfCounter",
	} {
		t.Run(name, func(t *testing.T) {
			release := make(chan struct{})
			vcenter, client := newSessionTrackingVCenter(t, func(_ http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path != path {
					return false
				}
				select {
				case <-r.Context().Done():
				case <-release:
				}
				return true
			})
			defer close(release)
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cancel()
			if _, err := client.CollectInventory(ctx); err == nil {
				t.Fatal("stalled collection succeeded")
			}
			if vcenter.next == 0 || vcenter.openSessions() != 0 {
				t.Fatalf("%d of %d vCenter sessions left open", vcenter.openSessions(), vcenter.next)
			}
		})
	}
}
