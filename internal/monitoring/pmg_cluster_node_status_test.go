package monitoring

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pmg"
)

// PMG's /config/cluster/status merges each member's node status into its
// cluster entry: type is the role, conn_error replaces the status of a member
// it could not reach, and insync is 0 once a sync is over three minutes old.
// loadavg comes from a regex capture, so its numbers arrive as strings.
func TestPMGPollReportsClusterNodeState(t *testing.T) {
	const status = `"time":1700000000,"uptime":%d,"loadavg":["0.42","0.30","0.21"],"insync":%d,` +
		`"memory":{"free":1,"total":4,"used":3},"rootfs":{"total":10,"avail":5,"used":5,"free":5}`
	for _, tc := range []struct {
		name, reply string
		want        []models.PMGNodeStatus
	}{
		{
			name: "cluster",
			reply: `{"cid":"1","name":"mx1","type":"master","ip":"10.0.0.1",` + fmt.Sprintf(status, 86400, 1) + `},` +
				`{"cid":"2","name":"mx2","type":"node","ip":"10.0.0.2",` + fmt.Sprintf(status, 7200, 0) + `},` +
				`{"cid":"3","name":"mx3","type":"node","ip":"10.0.0.3","conn_error":"500 Can't connect to 10.0.0.3:8006 (No route to host)\n"}`,
			want: []models.PMGNodeStatus{
				{Name: "mx1", Role: "master", Status: "online", Uptime: 86400, LoadAvg: "0.42"},
				{Name: "mx2", Role: "node", Status: "degraded", Uptime: 7200, LoadAvg: "0.42"},
				{Name: "mx3", Role: "node", Status: "unreachable"},
			},
		},
		{
			name:  "single node",
			reply: `{"cid":0,"name":"mx1","type":"-","ip":"10.0.0.1","fingerprint":"-",` + fmt.Sprintf(status, 3600, 1) + `}`,
			want:  []models.PMGNodeStatus{{Name: "mx1", Role: "-", Status: "online", Uptime: 3600, LoadAvg: "0.42"}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api2/json/version":
					fmt.Fprint(w, `{"data":{"version":"9.0"}}`)
				case "/api2/json/config/cluster/status":
					fmt.Fprintf(w, `{"data":[%s]}`, tc.reply)
				default:
					fmt.Fprint(w, `{"data":[]}`)
				}
			}))
			t.Cleanup(server.Close)
			client, err := pmg.NewClient(pmg.ClientConfig{Host: server.URL, TokenName: "fixture@pmg!reader", TokenValue: "synthetic-only"})
			if err != nil {
				t.Fatal(err)
			}
			m := pmgScopeMonitor(config.PMGInstance{Host: server.URL, MonitoringConfigured: true})
			m.pollPMGInstance(context.Background(), "gateway", client)
			instances := m.state.GetSnapshot().PMGInstances
			if len(instances) != 1 || len(instances[0].Nodes) != len(tc.want) {
				t.Fatalf("unexpected PMG publication: %+v", instances)
			}
			for i, want := range tc.want {
				got := instances[0].Nodes[i]
				got.Usage = nil // TestBackupServerAndMailGatewayChartsHaveHistory checks it.
				if got != want {
					t.Errorf("node %s = %+v; want %+v", want.Name, got, want)
				}
			}
		})
	}
}
