package proxmox

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestIsGuestConfigMissing(t *testing.T) {
	t.Parallel()
	const gone = "Configuration file 'nodes/pve1/qemu-server/202.conf' does not exist"
	for name, tc := range map[string]struct {
		status       int
		reason, body string
		want         bool
	}{
		"reason in the status line": {500, gone, `{"data":null}`, true},
		"reason in the body":        {500, "Internal Server Error", `{"data":null,"message":"` + gone + `\n"}`, true},
		"another guest":             {500, "Configuration file 'nodes/pve1/qemu-server/203.conf' does not exist", `{"data":null}`, false},
		"another node":              {500, "Configuration file 'nodes/pve2/qemu-server/202.conf' does not exist", `{"data":null}`, false},
		"other failure":             {500, "got timeout", `{"data":null}`, false},
		"refused":                   {403, gone, `{"data":null}`, false},
		"node unreachable":          {595, "No route to host", ``, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				conn, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				defer conn.Close()
				fmt.Fprintf(conn, "HTTP/1.1 %d %s\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", tc.status, tc.reason, len(tc.body), tc.body)
			}))
			defer server.Close()
			client, err := NewClient(ClientConfig{Host: server.URL, TokenName: "root@pam!t", TokenValue: "secret"})
			if err != nil {
				t.Fatal(err)
			}
			_, err = client.GetVMSnapshots(context.Background(), "pve1", 202)
			if err == nil || IsGuestConfigMissing(err) != tc.want {
				t.Fatalf("err = %v, missing = %v, want %v", err, IsGuestConfigMissing(err), tc.want)
			}
		})
	}
}
