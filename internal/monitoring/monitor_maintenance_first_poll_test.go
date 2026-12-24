package monitoring

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pbs"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pmg"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// Restart Pulse during a maintenance window and run the real first poll. The
// alert checks inside that poll must already see the window, not only the
// checks after the next registry refresh.
func TestFirstPollAfterRestartHonorsMaintenanceWindows(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	t.Setenv("PULSE_DISABLE_ZFS_MONITORING", "true")

	pmgServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api2/json/version":
			fmt.Fprint(w, `{"data":{"version":"9.0-fixture"}}`)
		case r.URL.Path == "/api2/json/config/cluster/status":
			fmt.Fprint(w, `{"data":[{"name":"relay","type":"master"}]}`)
		case strings.HasSuffix(r.URL.Path, "/postfix/qshape"):
			fmt.Fprint(w, `{"data":[{"domain":"TOTAL","total":500,"5m":500}]}`)
		default:
			fmt.Fprint(w, `{"data":[]}`)
		}
	}))
	t.Cleanup(pmgServer.Close)
	pmgClient, err := pmg.NewClient(pmg.ClientConfig{Host: pmgServer.URL, TokenName: "fixture@pmg!reader", TokenValue: "synthetic-only"})
	if err != nil {
		t.Fatal(err)
	}

	pbsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api2/json/version":
			fmt.Fprint(w, `{"data":{"version":"3.4","release":"1"}}`)
		case "/api2/json/admin/datastore":
			fmt.Fprint(w, `{"data":[{"store":"main"}]}`)
		case "/api2/json/admin/datastore/main/status":
			fmt.Fprint(w, `{"data":{"total":1000,"used":950,"avail":50}}`)
		default:
			fmt.Fprint(w, `{"data":[]}`)
		}
	}))
	t.Cleanup(pbsServer.Close)
	pbsClient, err := pbs.NewClient(pbs.ClientConfig{Host: pbsServer.URL, TokenName: "root@pam!fixture", TokenValue: "synthetic-only"})
	if err != nil {
		t.Fatal(err)
	}

	node := models.Node{ID: "pve1-node1", Instance: "pve1", Name: "node1", Host: "https://192.0.2.10:8006", Status: "online", LastSeen: time.Now()}
	pveStorage := &fakeStorageClient{storageByNode: map[string][]proxmox.Storage{
		"node1": {
			{Storage: "local", Type: "dir", Content: "images", Total: 1000, Used: 950, Available: 50, Enabled: 1, Active: 1},
			// Healthy rows of other shapes. Each must resolve once published, or
			// every later poll would rebuild the registry looking for it.
			{Storage: "nfs", Type: "nfs", Content: "images", Total: 1000, Used: 10, Available: 990, Enabled: 1, Active: 1, Shared: 1},
			{Storage: "backups", Type: "pbs", Content: "backup", Total: 1000, Used: 10, Available: 990, Enabled: 1, Active: 1, Shared: 1},
			{Storage: "unused", Type: "dir", Content: "iso"},
		},
	}}

	for _, tc := range []struct {
		name string
		// ref names the resource the owner put in maintenance.
		ref   string
		scope unifiedresources.MaintenanceScope
		poll  func(*Monitor)
	}{
		{
			name: "PVE storage", ref: "pve1-node1-local", scope: unifiedresources.MaintenanceScopeResource,
			poll: func(m *Monitor) {
				m.applyStorageFallbackAndRecordNodeMetrics("pve1", nil, []models.Node{node}, nil, nil)
				m.pollStorageWithNodes(context.Background(), "pve1", pveStorage, []proxmox.Node{{Node: "node1", Status: "online"}})
			},
		},
		{
			name: "PVE storage under its node", ref: "pve1-node1", scope: unifiedresources.MaintenanceScopeResourceAndDescendants,
			poll: func(m *Monitor) {
				m.applyStorageFallbackAndRecordNodeMetrics("pve1", nil, []models.Node{node}, nil, nil)
				m.pollStorageWithNodes(context.Background(), "pve1", pveStorage, []proxmox.Node{{Node: "node1", Status: "online"}})
			},
		},
		{
			name: "PBS datastore", ref: PBSMonitorResourceID("backup") + "/main", scope: unifiedresources.MaintenanceScopeResource,
			poll: func(m *Monitor) { m.pollPBSInstance(context.Background(), "backup", pbsClient) },
		},
		{
			name: "PMG", ref: PMGMonitorResourceID("gateway"), scope: unifiedresources.MaintenanceScopeResource,
			poll: func(m *Monitor) { m.pollPMGInstance(context.Background(), "gateway", pmgClient) },
		},
		{
			name: "Ceph pool", ref: models.CephPoolStorageID("pve1", "vm-pool"), scope: unifiedresources.MaintenanceScopeResource,
			poll: func(m *Monitor) {
				for _, cluster := range m.state.UpdateCephClustersForInstance("pve1", []models.CephCluster{{
					ID: "pve1-fsid", Instance: "pve1", Name: "ceph", FSID: "fsid", Health: "HEALTH_OK",
					Pools: []models.CephPool{{ID: 1, Name: "vm-pool", StoredBytes: 950, AvailableBytes: 50, PercentUsed: 95}},
				}}) {
					m.checkCephPoolStorage(cluster)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := unifiedresources.NewMemoryStore()
			// start models one Pulse process over the same saved store.
			start := func() (*Monitor, *unifiedresources.MonitorAdapter) {
				manager := alerts.NewManagerWithDataDir(t.TempDir())
				t.Cleanup(manager.Stop)
				cfg := manager.GetConfig()
				cfg.Enabled = true
				cfg.ActivationState = alerts.ActivationActive
				cfg.TimeThresholds = map[string]int{"storage": 0, "pmg": 0, "pbs": 0, "node": 0, "all": 0}
				cfg.PMGDefaults.QueueTotalWarning, cfg.PMGDefaults.QueueTotalCritical = 100, 200
				manager.UpdateConfig(cfg)
				adapter := unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(store))
				m := &Monitor{
					config: &config.Config{
						PBSInstances: []config.PBSInstance{{Name: "backup", Host: pbsServer.URL, MonitorDatastores: true}},
						PMGInstances: []config.PMGInstance{{Name: "gateway", Host: pmgServer.URL, MonitoringConfigured: true, MonitorQueues: true}},
					},
					state:           models.NewState(),
					metricsHistory:  NewMetricsHistory(16, time.Hour),
					alertManager:    manager,
					authFailures:    map[string]int{},
					lastAuthAttempt: map[string]time.Time{},
					pollStatusMap:   map[string]*pollStatus{},
					circuitBreakers: map[string]*circuitBreaker{},
				}
				m.SetResourceStore(adapter)
				return m, adapter
			}

			// Control: without a window this poll does raise alerts.
			before, beforeAdapter := start()
			tc.poll(before)
			if len(before.alertManager.GetActiveAlerts()) == 0 {
				t.Fatal("fixture raised no alert without a maintenance window")
			}
			before.updateResourceStore(before.currentStateWithScope())
			canonicalID, ok := beforeAdapter.ResolveCanonicalResourceID(tc.ref)
			if !ok {
				t.Fatalf("fixture resource %q was not published", tc.ref)
			}

			from, until := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
			if err := store.SetResourceOperatorState(unifiedresources.ResourceOperatorState{
				CanonicalID:        canonicalID,
				MaintenanceStartAt: &from,
				MaintenanceEndAt:   &until,
				MaintenanceScope:   tc.scope,
				MaintenanceReason:  "planned work",
			}); err != nil {
				t.Fatal(err)
			}

			restarted, adapter := start()
			tc.poll(restarted)
			for _, active := range restarted.alertManager.GetActiveAlerts() {
				t.Errorf("first poll raised %s for %s during its maintenance window", active.Type, active.ResourceID)
			}
			// A later publication in the same poll can close an alert that was
			// already raised and sent.
			for _, resolved := range restarted.alertManager.GetRecentlyResolved() {
				t.Errorf("first poll raised and then closed %s for %s during its maintenance window", resolved.Type, resolved.ResourceID)
			}

			// Once published, the same poll only looks resources up.
			settled := adapter.Generation()
			tc.poll(restarted)
			if adapter.Generation() != settled {
				t.Error("steady-state poll rebuilt the resource registry")
			}
		})
	}
}
