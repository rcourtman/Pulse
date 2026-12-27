package proxmox

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
)

// Before libpve-http-server-perl 5.2.0 the 'json' formatter leaves the message
// out of the body; only the HTTP status line carries it.
func TestGuestAgentFailureReasonInStatusLine(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, phrase, reason string
		paused               bool
	}{
		{"not-running", "QEMU guest agent is not running", "agent-not-running", false},
		{"timeout", "VM 105 qmp command 'guest-get-fsinfo' failed - got timeout", "agent-completion-unverified", true},
		{"no-reason", "Internal Server Error", "agent-completion-unverified", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := guestAgentFirstReplyClient(t, func(w http.ResponseWriter, _ *http.Request) {
				conn, buf, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				defer conn.Close()
				const body = `{"data":null}`
				fmt.Fprintf(buf, "HTTP/1.1 500 %s\r\nContent-Type: application/json;charset=UTF-8\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", tc.phrase, len(body), body)
				buf.Flush()
			})
			_, err := c.GetVMFSInfo(context.Background(), "node", 105)
			if got := GuestAgentErrorReason(err); got != tc.reason {
				t.Errorf("reason = %q, want %q (%v)", got, tc.reason, err)
			}
			if got := errors.Is(err, ErrGuestAgentDeferred); got != tc.paused {
				t.Errorf("paused = %t, want %t", got, tc.paused)
			}
		})
	}
}
