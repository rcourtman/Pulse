package monitoring

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// Quorum is lost on the corosync network. Each member's API can stay reachable
// throughout, serving reads while the cluster refuses every change.
func TestPVEConnectionHealthReportsQuorumLossWhileEveryEndpointAnswers(t *testing.T) {
	for _, tc := range []struct {
		name    string
		quorate int
		want    string
	}{
		{name: "quorum lost", quorate: 0, want: "degraded"},
		{name: "quorate", quorate: 1, want: "healthy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			member := func(local string) *httptest.Server {
				// A member without quorum sees only itself online.
				online := map[string]int{"pve1": tc.quorate, "pve2": tc.quorate}
				online[local] = 1
				isLocal := map[string]int{local: 1}
				status := map[int]string{0: "offline", 1: "online"}
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					switch r.URL.Path {
					case "/api2/json/nodes":
						fmt.Fprintf(w, `{"data":[{"node":"pve1","id":"node/pve1","type":"node","status":%q},{"node":"pve2","id":"node/pve2","type":"node","status":%q}]}`,
							status[online["pve1"]], status[online["pve2"]])
					case "/api2/json/cluster/status":
						fmt.Fprintf(w, `{"data":[
							{"type":"cluster","id":"cluster","name":"lab","nodes":2,"version":2,"quorate":%d},
							{"type":"node","id":"node/pve1","name":"pve1","nodeid":1,"ip":"192.0.2.1","local":%d,"online":%d,"level":""},
							{"type":"node","id":"node/pve2","name":"pve2","nodeid":2,"ip":"192.0.2.2","local":%d,"online":%d,"level":""}]}`,
							tc.quorate, isLocal["pve1"], online["pve1"], isLocal["pve2"], online["pve2"])
					default:
						http.NotFound(w, r)
					}
				}))
				t.Cleanup(server.Close)
				return server
			}
			first, second := member("pve1"), member("pve2")

			m := newTestPVEMonitor("lab")
			defer m.alertManager.Stop()
			defer m.notificationMgr.Stop()
			client := proxmox.NewClusterClient("lab", proxmox.ClientConfig{
				Host: first.URL, TokenName: "pulse@pve!t", TokenValue: "secret",
			}, []string{first.URL, second.URL}, nil)

			if got := m.updatePVEConnectionHealth(context.Background(), "lab", client); got != tc.want {
				t.Fatalf("connection health = %q, want %q", got, tc.want)
			}
			for endpoint, healthy := range client.GetHealthStatus() {
				if !healthy {
					t.Fatalf("endpoint %s should have stayed reachable", endpoint)
				}
			}
		})
	}
}
