package proxmox

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGetNodeTimeZone(t *testing.T) {
	for _, zone := range []string{"Europe/London", "UTC", "", "Local", "Invalid/TimeZone"} {
		t.Run(zone, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/api2/json/nodes/worker/time" {
					http.NotFound(w, r)
					return
				}
				fmt.Fprintf(w, `{"data":{"timezone":%q}}`, zone)
			}))
			defer server.Close()
			c, err := NewClient(ClientConfig{Host: server.URL, TokenName: "test@pam!token", TokenValue: "fixture"})
			require.NoError(t, err)
			got, err := c.GetNodeTimeZone(context.Background(), "worker")
			if zone == "UTC" || zone == "Europe/London" {
				require.NoError(t, err)
				require.Equal(t, zone, got.String())
			} else {
				require.Error(t, err)
			}
		})
	}
}
