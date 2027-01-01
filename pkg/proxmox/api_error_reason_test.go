package proxmox

import (
	"bufio"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Proxmox answers a failure with {"data":null} and puts the reason in the
// status line, which net/http's own server cannot write.
func TestAPIErrorReasonComesFromTheStatusLine(t *testing.T) {
	for _, tc := range []struct{ status, want string }{
		{"500 hostname lookup 'pve9' failed - got timeout", "hostname lookup 'pve9' failed - got timeout"},
		{"595 Connection refused", "Connection refused"},
		{"403 Permission check failed (/vms, VM.Audit)", "Permission check failed (/vms, VM.Audit)"},
		{"500 Internal Server Error", ""},
		{"500 " + strings.Repeat("x", 500), strings.Repeat("x", maxStatusLineReason)},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			defer conn.Close()
			out := bufio.NewWriter(conn)
			fmt.Fprintf(out, "HTTP/1.1 %s\r\nContent-Length: 13\r\nConnection: close\r\n\r\n{\"data\":null}", tc.status)
			_ = out.Flush()
		}))
		client, err := NewClient(ClientConfig{Host: server.URL, TokenName: "pulse@pve!monitor", TokenValue: "secret"})
		if err != nil {
			t.Fatal(err)
		}
		_, err = client.GetNodes(t.Context())
		server.Close()
		if got := APIErrorReason(fmt.Errorf("poll: %w", err)); got != tc.want {
			t.Errorf("%s: reason = %q, want %q", tc.status, got, tc.want)
		}
		if tc.want != "" && strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: the reason reached the text that callers match: %v", tc.status, err)
		}
	}
}
