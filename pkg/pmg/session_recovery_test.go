package pmg

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// A login answered with 200 but no ticket must fail. Accepting it left the
// client without credentials until the next renewal, 90 minutes later.
func TestLoginWithoutTicketIsNotASession(t *testing.T) {
	for _, body := range []string{`{"data":null}`, `{"data":{}}`, `{}`, `{"data":{"ticket":""}}`, `<html></html>`} {
		t.Run(body, func(t *testing.T) {
			var broken atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/api2/json/access/ticket" && broken.Load():
					fmt.Fprint(w, body)
				case r.URL.Path == "/api2/json/access/ticket":
					fmt.Fprint(w, `{"data":{"ticket":"good","CSRFPreventionToken":"csrf"}}`)
				default:
					if cookie, err := r.Cookie("PMGAuthCookie"); err != nil || cookie.Value != "good" {
						http.Error(w, "no ticket", http.StatusUnauthorized)
						return
					}
					fmt.Fprint(w, `{"data":{"version":"8.1"}}`)
				}
			}))
			defer server.Close()
			cfg := ClientConfig{Host: server.URL, User: "fixture@pmg", Password: "fixture"}
			broken.Store(true)
			if _, err := NewClient(cfg); err == nil {
				t.Error("client created without a session")
			}
			broken.Store(false)
			client, err := NewClient(cfg)
			if err != nil {
				t.Fatal(err)
			}
			broken.Store(true)
			client.auth.expiresAt = time.Now().Add(-time.Minute)
			if _, err := client.GetVersion(context.Background()); err == nil {
				t.Error("renewal without a ticket accepted")
			}
			broken.Store(false)
			if _, err := client.GetVersion(context.Background()); err != nil {
				t.Errorf("read after the server recovered: %v", err)
			}
		})
	}
}
