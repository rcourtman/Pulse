package monitoring

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// A server that stops answering keeps its last datastores, version and reading
// time, so the figures can be shown as old instead of missing or current.
func TestPBSOutageKeepsLastReading(t *testing.T) {
	var down atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			http.Error(w, "proxy error", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api2/json/version":
			fmt.Fprint(w, `{"data":{"version":"3.2","release":"2","repoid":"x"}}`)
		case "/api2/json/admin/datastore":
			fmt.Fprint(w, `{"data":[{"store":"main","comment":null}]}`)
		case "/api2/json/admin/datastore/main/status":
			fmt.Fprint(w, `{"data":{"total":1000,"used":200,"avail":800}}`)
		case "/api2/json/admin/datastore/main/namespace":
			fmt.Fprint(w, `{"data":[{"ns":""}]}`)
		case "/api2/json/admin/datastore/main/rrd", "/api2/json/admin/datastore/main/gc":
			fmt.Fprint(w, `{"data":null}`)
		default:
			http.Error(w, "permission check failed", http.StatusForbidden)
		}
	}))
	t.Cleanup(server.Close)
	instance := config.PBSInstance{Name: "pbs", Host: server.URL, MonitorDatastores: true}
	m := newPBSHealthAuthorityMonitor([]config.PBSInstance{instance})
	client := newPBSHealthTestClient(t, server.URL)

	m.pollPBSInstance(context.Background(), instance.Name, client)
	good := pbsInstanceByName(t, m.state.GetSnapshot(), "pbs")
	if good.Status != "online" || len(good.Datastores) != 1 || good.LastSeen.IsZero() {
		t.Fatalf("first poll = %+v", good)
	}

	down.Store(true)
	for range 2 {
		m.pollPBSInstance(context.Background(), instance.Name, client)
	}
	lost := pbsInstanceByName(t, m.state.GetSnapshot(), "pbs")
	if lost.Status != "offline" || lost.ConnectionHealth != "error" {
		t.Fatalf("status = %s/%s, want offline/error", lost.Status, lost.ConnectionHealth)
	}
	if len(lost.Datastores) != 1 || lost.Datastores[0].Used != 200 || lost.Version != good.Version {
		t.Errorf("outage dropped the last reading: version %q, datastores %+v", lost.Version, lost.Datastores)
	}
	if !lost.LastSeen.Equal(good.LastSeen) {
		t.Errorf("last seen moved from %s to %s without a reading", good.LastSeen, lost.LastSeen)
	}
}
