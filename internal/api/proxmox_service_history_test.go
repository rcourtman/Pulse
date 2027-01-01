package api

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// Each Backup Server and Mail Gateway chart must have readings from a real
// poll: a simulated server, the real client and poller, and the History API
// the drawer asks.
func TestBackupServerAndMailGatewayChartsHaveHistory(t *testing.T) {
	setMockModeForTest(t, false)
	serve := func(answers map[string]string) string {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			data, ok := answers[r.URL.Path]
			if !ok {
				data = "[]"
			}
			fmt.Fprintf(w, `{"data":%s}`, data)
		}))
		t.Cleanup(server.Close)
		return server.URL
	}
	// pbs-api-types/src/node.rs NodeStatus, lib.rs StorageStatus.
	pbs := serve(map[string]string{
		"/api2/json/version":                        `{"version":"3.4","release":"1","repoid":"x"}`,
		"/api2/json/nodes":                          `[{"node":"backup"}]`,
		"/api2/json/admin/datastore":                `[{"store":"backups"}]`,
		"/api2/json/admin/datastore/backups/status": `{"total":1000,"used":900,"avail":50}`,
		"/api2/json/nodes/localhost/status": `{"cpu":0.25,"wait":0,"uptime":1000,"loadavg":[0.1,0.1,0.1],
			"memory":{"total":1000,"used":400,"free":600},"swap":{"total":0,"used":0,"free":0},
			"root":{"total":1000,"used":300,"avail":650}}`,
	})
	// pmg-api src/PMG/API2/Nodes.pm status, merged into each Cluster.pm entry.
	// A member's first answer has no CPU, and one it cannot reach has no status.
	pmg := serve(map[string]string{
		"/api2/json/version": `{"version":"9.0","release":"1"}`,
		"/api2/json/config/cluster/status": `[
			{"cid":1,"name":"mail1","type":"master","ip":"192.0.2.1","insync":1,"uptime":"1000.5","loadavg":["0.5","0.4","0.3"],
			 "cpu":0.2,"memory":{"total":1000,"used":"300","free":700},"rootfs":{"total":2000,"used":200,"avail":1700,"free":1800}},
			{"cid":2,"name":"mail2","type":"node","ip":"192.0.2.2","insync":1,"uptime":10,"loadavg":[1,1,1],
			 "cpu":null,"memory":{"total":1000,"used":500,"free":500},"rootfs":{"total":2000,"used":600,"avail":1300,"free":1400}},
			{"cid":3,"name":"mail3","type":"node","ip":"192.0.2.3","conn_error":"timeout"}]`,
	})
	monitor, err := monitoring.New(&config.Config{
		DataPath:     t.TempDir(),
		PBSInstances: []config.PBSInstance{{Name: "backup", Host: pbs, User: "a@pbs", TokenName: "a@pbs!t", TokenValue: "s", MonitorDatastores: true}},
		PMGInstances: []config.PMGInstance{{Name: "mail", Host: pmg, User: "a@pmg", TokenName: "t", TokenValue: "s"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	monitor.SetResourceStoreAndProviders(unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(nil)), nil)
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { defer close(stopped); monitor.Start(ctx, nil) }()
	t.Cleanup(func() { cancel(); <-stopped; monitor.Stop() })
	router := &Router{monitor: monitor}

	history := func(resourceType, id string) metricsHistoryAllResponse {
		rec := httptest.NewRecorder()
		router.handleMetricsHistory(rec, httptest.NewRequest(http.MethodGet,
			"/api/metrics-store/history?resourceType="+resourceType+"&resourceId="+id+"&range=1h", nil))
		var resp metricsHistoryAllResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("%v: %s", err, rec.Body.String())
		}
		return resp
	}
	for _, tc := range []struct {
		resourceType, id string
		want             map[string]float64
	}{
		{"agent", monitoring.PBSMonitorResourceID("backup"), map[string]float64{"cpu": 25, "memory": 40, "disk": 30}},
		{"storage", monitoring.PBSMonitorResourceID("backup") + "/backups", map[string]float64{"usage": 900.0 / 950 * 100, "used": 900, "avail": 50, "total": 1000}},
		{"agent", monitoring.PMGMonitorResourceID("mail"), map[string]float64{"cpu": 20, "memory": 40, "disk": 20}},
	} {
		// A live point is not history: wait for what the poll stored.
		stored := func(got metricsHistoryAllResponse) bool {
			return got.Source != "live" && len(got.Metrics) >= len(tc.want)
		}
		got := history(tc.resourceType, tc.id)
		for deadline := time.Now().Add(20 * time.Second); !stored(got) && time.Now().Before(deadline); got = history(tc.resourceType, tc.id) {
			time.Sleep(50 * time.Millisecond)
		}
		if got.Source == "live" {
			t.Errorf("%s has no stored history", tc.id)
		}
		for metric, want := range tc.want {
			points := got.Metrics[metric]
			if len(points) == 0 || math.Abs(points[0].Value-want) > 0.01 {
				t.Errorf("%s %s = %+v, want %v", tc.id, metric, points, want)
			}
		}
		if len(got.Metrics) != len(tc.want) {
			t.Errorf("%s has series %v, want only those the drawer charts", tc.id, got.Metrics)
		}
	}
}
