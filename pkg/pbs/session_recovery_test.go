package pbs

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// A ticket can stop working before Pulse renews it, for example after the
// server's signing key changed. Reads must recover at once, not at the next
// scheduled renewal, without repeating a refused read or login.
func TestReadSignsInAgainWhenSessionIsRefused(t *testing.T) {
	var logins, reads atomic.Int32
	var valid atomic.Value
	var refuseLogin atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api2/json/access/ticket" {
			n := logins.Add(1)
			if refuseLogin.Load() {
				http.Error(w, "authentication failure", http.StatusUnauthorized)
				return
			}
			ticket := fmt.Sprintf("ticket-%d", n)
			valid.Store(ticket)
			fmt.Fprintf(w, `{"data":{"ticket":%q,"CSRFPreventionToken":"csrf"}}`, ticket)
			return
		}
		reads.Add(1)
		if cookie, err := r.Cookie("PBSAuthCookie"); err != nil || cookie.Value != valid.Load() {
			http.Error(w, "invalid ticket", http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, `{"data":{"version":"8.1"}}`)
	}))
	defer server.Close()
	client, err := NewClient(ClientConfig{Host: server.URL, User: "fixture@pbs", Password: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	valid.Store("none of the issued tickets")
	if _, err := client.GetVersion(context.Background()); err == nil {
		t.Fatal("dropped session still answered")
	}
	if _, err := client.GetVersion(context.Background()); err != nil {
		t.Fatalf("next read did not recover from a dropped session: %v", err)
	}
	if logins.Load() != 2 || reads.Load() != 2 {
		t.Errorf("logins=%d reads=%d, want 2 and 2", logins.Load(), reads.Load())
	}

	refuseLogin.Store(true)
	valid.Store("none of the issued tickets")
	for range 2 {
		if _, err := client.GetVersion(context.Background()); err == nil {
			t.Error("read succeeded without a session")
		}
	}
	if logins.Load() != 3 || reads.Load() != 3 {
		t.Errorf("after a refused login: logins=%d reads=%d, want 3 and 3", logins.Load(), reads.Load())
	}

	token, err := NewClient(ClientConfig{Host: server.URL, User: "fixture@pbs", TokenName: "reader", TokenValue: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := token.GetVersion(context.Background()); err == nil || logins.Load() != 3 || reads.Load() != 4 {
		t.Errorf("refused token: err=%v logins=%d reads=%d, want one read and no login", err, logins.Load(), reads.Load())
	}
}
