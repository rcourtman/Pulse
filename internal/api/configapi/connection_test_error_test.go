package configapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring/errors"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pbs"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pmg"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// A password sign-in that never reached the server must not be reported as a
// wrong password.
func TestPasswordSignInFailureNamesTheRealProblem(t *testing.T) {
	rejecting := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "authentication failure", http.StatusUnauthorized)
	}))
	defer rejecting.Close()
	closed := httptest.NewTLSServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close()

	clients := map[string]func(host string, verify bool) error{
		"pve": func(host string, verify bool) error {
			_, err := proxmox.NewClientWithContext(context.Background(), proxmox.ClientConfig{Host: host, User: "root@pam", Password: "secret", VerifySSL: verify})
			return err
		},
		"pbs": func(host string, verify bool) error {
			_, err := pbs.NewClientWithContext(context.Background(), pbs.ClientConfig{Host: host, User: "root@pam", Password: "secret", VerifySSL: verify})
			return err
		},
		"pmg": func(host string, verify bool) error {
			_, err := pmg.NewClientWithContext(context.Background(), pmg.ClientConfig{Host: host, User: "root@pam", Password: "secret", VerifySSL: verify})
			return err
		},
	}
	for product, connect := range clients {
		for _, tc := range []struct {
			name, host, want string
			verify, auth     bool
		}{
			{"untrusted certificate", rejecting.URL, "does not trust this server's certificate", true, false},
			{"closed port", closedURL, "Connection refused", false, false},
			{"wrong password", rejecting.URL, "Authentication failed", false, true},
		} {
			t.Run(product+"/"+tc.name, func(t *testing.T) {
				err := connect(tc.host, tc.verify)
				if err == nil {
					t.Fatal("expected an error")
				}
				if got := classifyConnectionTestError(err); !strings.Contains(got, tc.want) {
					t.Errorf("message = %q, want it to contain %q (error: %v)", got, tc.want, err)
				}
				if got := errors.IsAuthError(err); got != tc.auth {
					t.Errorf("IsAuthError = %v, want %v (error: %v)", got, tc.auth, err)
				}
			})
		}
	}
}

func TestUnreachableProxmoxServiceIsNotReportedAsAWrongPassword(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(595) }))
	defer server.Close()
	_, signIn := proxmox.NewClientWithContext(t.Context(), proxmox.ClientConfig{Host: server.URL, User: "root@pam", Password: "secret"})
	token, err := proxmox.NewClient(proxmox.ClientConfig{Host: server.URL, TokenName: "pulse@pve!monitor", TokenValue: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	_, read := token.GetNodes(t.Context())
	for name, err := range map[string]error{"password": signIn, "token": read} {
		if got := classifyConnectionTestError(err); !strings.Contains(got, "could not reach the node or service") || errors.IsAuthError(err) {
			t.Errorf("%s: message = %q (error: %v)", name, got, err)
		}
	}
}
