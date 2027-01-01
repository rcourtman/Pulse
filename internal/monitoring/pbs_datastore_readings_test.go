package monitoring

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func pollPBSReadings(t *testing.T, listing, status string, prepare ...func(*Monitor)) models.StateSnapshot {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api2/json/version":
			fmt.Fprint(w, `{"data":{"version":"3.2","release":"2","repoid":"x"}}`)
		case "/api2/json/admin/datastore":
			fmt.Fprint(w, listing)
		case "/api2/json/admin/datastore/main/status":
			fmt.Fprint(w, status)
		case "/api2/json/admin/datastore/main/namespace":
			fmt.Fprint(w, `{"data":[{"ns":""}]}`)
		case "/api2/json/admin/datastore/main/rrd", "/api2/json/admin/datastore/main/gc":
			fmt.Fprint(w, `{"data":null}`)
		default:
			// What PBS answers a token without Sys.Audit on /system/status.
			http.Error(w, "permission check failed", http.StatusForbidden)
		}
	}))
	t.Cleanup(server.Close)
	instance := config.PBSInstance{Name: "pbs", Host: server.URL, MonitorDatastores: true}
	m := newPBSHealthAuthorityMonitor([]config.PBSInstance{instance})
	for _, apply := range prepare {
		apply(m)
	}
	client := newPBSHealthTestClient(t, server.URL)
	for range 2 { // a fill forecast needs a second look
		m.pollPBSInstance(context.Background(), instance.Name, client)
	}
	return m.state.GetSnapshot()
}

// An ext4 datastore keeps 5% for root: PBS reports it full once avail is 0,
// while used is still only 95% of total.
func TestPBSDatastoreUsageMatchesPBSDashboard(t *testing.T) {
	for _, tc := range []struct {
		used, avail int64
		want        float64
	}{{950, 0, 100}, {760, 190, 80}, {0, 950, 0}} {
		state := pollPBSReadings(t, `{"data":[{"store":"main","comment":null}]}`,
			fmt.Sprintf(`{"data":{"total":1000,"used":%d,"avail":%d}}`, tc.used, tc.avail))
		ds := pbsInstanceByName(t, state, "pbs").Datastores
		if len(ds) != 1 || math.Abs(ds[0].Usage-tc.want) > 0.01 || ds[0].Total != 1000 {
			t.Errorf("used=%d avail=%d: datastores = %+v, want usage %.0f%%", tc.used, tc.avail, ds, tc.want)
		}
	}
}

func TestPBSReadOnlyDatastoreIsAWarning(t *testing.T) {
	state := pollPBSReadings(t, `{"data":[{"store":"main","comment":null,"maintenance":"read-only,message=moving"}]}`,
		`{"data":{"total":1000,"used":200,"avail":800}}`)
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(state)
	for _, resource := range registry.List() {
		if resource.Type != unifiedresources.ResourceTypeStorage {
			continue
		}
		if resource.Status != unifiedresources.StatusWarning || resource.Metrics.Disk == nil {
			t.Fatalf("read-only datastore = %s %+v, want warning with its usage", resource.Status, resource.Metrics)
		}
		return
	}
	t.Fatal("datastore missing from unified resources")
}
