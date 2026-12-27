package monitoring

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

type stubHAClient struct {
	stubPVEClient
	entries []proxmox.HAStatusEntry
	err     error
	calls   int
}

func (s *stubHAClient) GetClusterHAStatus(ctx context.Context) ([]proxmox.HAStatusEntry, error) {
	s.calls++
	if s.err != nil {
		return nil, s.err
	}
	return s.entries, nil
}

func TestPollPVEClusterHAStates(t *testing.T) {
	t.Run("skips standalone single-node instances", func(t *testing.T) {
		client := &stubHAClient{}
		got := (&Monitor{}).pollPVEClusterHAStates(
			context.Background(),
			"standalone",
			&config.PVEInstance{Name: "standalone", IsCluster: false},
			client,
			[]proxmox.Node{{Node: "pve1"}},
			nil,
		)
		if client.calls != 0 || got != nil {
			t.Fatalf("expected no HA status call for standalone node; calls=%d got=%v", client.calls, got)
		}
	})

	t.Run("extracts LRM maintenance state on clustered instances", func(t *testing.T) {
		client := &stubHAClient{
			entries: []proxmox.HAStatusEntry{
				{ID: "lrm:pve1", Type: "lrm", Node: "pve1", Status: "pve1 (active, Wed Nov 25 20:00:00 2026)"},
				{ID: "lrm:pve2", Type: "lrm", Node: "pve2", State: "maintenance", Status: "pve2 (maintenance mode, Wed Nov 25 20:00:00 2026)"},
			},
		}
		got := (&Monitor{}).pollPVEClusterHAStates(
			context.Background(),
			"cluster-a",
			&config.PVEInstance{Name: "cluster-a", IsCluster: true},
			client,
			[]proxmox.Node{{Node: "pve1"}, {Node: "pve2"}},
			nil,
		)
		if client.calls != 1 {
			t.Fatalf("calls = %d, want 1", client.calls)
		}
		if got["pve1"].maintenance || got["pve1"].state != "active" {
			t.Fatalf("pve1 state = %+v, want active/false", got["pve1"])
		}
		if !got["pve2"].maintenance || got["pve2"].state != "maintenance" {
			t.Fatalf("pve2 state = %+v, want maintenance/true", got["pve2"])
		}
	})

	t.Run("carries forward previous HA maintenance state on transient poll error", func(t *testing.T) {
		client := &stubHAClient{err: errors.New("temporary 595")}
		prev := []models.Node{
			{Name: "pve2", HAMaintenance: true, HAState: "maintenance"},
		}
		got := (&Monitor{}).pollPVEClusterHAStates(
			context.Background(),
			"cluster-a",
			&config.PVEInstance{Name: "cluster-a", IsCluster: true},
			client,
			[]proxmox.Node{{Node: "pve1"}, {Node: "pve2"}},
			prev,
		)
		if !got["pve2"].maintenance || got["pve2"].state != "maintenance" {
			t.Fatalf("expected pve2 HA maintenance state carried forward, got %+v", got["pve2"])
		}
	})
	t.Run("a node down for maintenance stays in maintenance", func(t *testing.T) {
		// Proxmox keeps reporting the mode with the time the node last answered.
		client := &stubHAClient{entries: []proxmox.HAStatusEntry{
			{ID: "lrm:pve", Type: "lrm", Node: "pve", Status: "pve (maintenance mode, Wed Feb 26 20:45:49 2025)"},
		}}
		got := (&Monitor{}).pollPVEClusterHAStates(
			context.Background(), "cluster-a", &config.PVEInstance{IsCluster: true}, client,
			[]proxmox.Node{{Node: "pve"}}, nil,
		)
		if !got["pve"].maintenance {
			t.Fatalf("pve state = %+v, want maintenance", got["pve"])
		}
	})

	t.Run("a lasting failure stops silencing the node", func(t *testing.T) {
		mon := &Monitor{}
		client := &stubHAClient{err: errors.New("403 permission denied")}
		prev := []models.Node{{Name: "pve2", HAMaintenance: true, HAState: "maintenance"}}
		poll := func() map[string]pveNodeHAState {
			return mon.pollPVEClusterHAStates(
				context.Background(), "cluster-a", &config.PVEInstance{IsCluster: true}, client,
				[]proxmox.Node{{Node: "pve2"}}, prev,
			)
		}
		if !poll()["pve2"].maintenance {
			t.Fatal("the first failed read must keep the last-known maintenance state")
		}
		mon.pveHAStatusFailures.since["cluster-a"] = time.Now().Add(-pveHAStatusRetention)
		if poll()["pve2"].maintenance {
			t.Fatal("maintenance must be dropped once HA status stays unreadable")
		}

		client.err = nil
		poll()
		client.err = errors.New("temporary 595")
		if !poll()["pve2"].maintenance {
			t.Fatal("a successful read must restart the retention period")
		}
	})
}

// A node that shuts down with the "migrate" shutdown policy enters maintenance
// mode by itself and leaves it only once it is back online. Proxmox goes on
// reporting the mode with the time the node last answered, so a node that never
// returns must not stay silent. pve-ha-manager 5.2.7 tells the two apart with
// "maintenance-requested".
func TestPollPVEClusterHAStatesBoundsShutdownMaintenance(t *testing.T) {
	const mode, active = "maintenance mode, watchdog standby", "active, watchdog active"
	for _, tc := range []struct {
		name   string
		status string
		age    time.Duration
		fields string
		want   bool
	}{
		{"requested by an operator, node down", mode, 24 * time.Hour, `,"maintenance-requested":1,"maintenance-request-queued":0`, true},
		{"rebooting with the migrate policy", mode, 5 * time.Minute, `,"maintenance-requested":0,"maintenance-request-queued":0`, true},
		{"never came back from a migrate shutdown", mode, 24 * time.Hour, `,"maintenance-requested":0,"maintenance-request-queued":0`, false},
		{"older Proxmox without the request field", mode, 24 * time.Hour, ``, true},
		{"working node", active, 0, `,"maintenance-requested":0,"maintenance-request-queued":0`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stamp := time.Now().Add(-tc.age)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"data":[
					{"id":"quorum","type":"quorum","node":"pve1","status":"OK","quorate":1},
					{"id":"lrm:pve2","type":"lrm","node":"pve2","status":"pve2 (%s, %s)","timestamp":%d%s}
				]}`, tc.status, stamp.Format(time.ANSIC), stamp.Unix(), tc.fields)
			}))
			defer srv.Close()
			client, err := proxmox.NewClient(proxmox.ClientConfig{Host: srv.URL, TokenName: "pulse@pve!token", TokenValue: "secret"})
			if err != nil {
				t.Fatalf("NewClient() error = %v", err)
			}
			got, ok := (&Monitor{}).pollPVEClusterHAStates(
				context.Background(), "cluster-a", &config.PVEInstance{IsCluster: true}, client,
				[]proxmox.Node{{Node: "pve1"}, {Node: "pve2"}}, nil,
			)["pve2"]
			if !ok || got.maintenance != tc.want {
				t.Fatalf("pve2 = %+v (present %v), want maintenance %v", got, ok, tc.want)
			}
		})
	}
}

// When no cluster endpoint answers, the poll stops before HA status is read, so
// the limit on last-known maintenance has to hold on that path too.
func TestUnreachableClusterDropsNodeMaintenance(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	host := srv.URL
	srv.Close() // the whole cluster is down: connection refused

	instanceCfg := config.PVEInstance{Name: "cluster-a", Host: host, IsCluster: true, ClusterName: "lab"}
	mon := &Monitor{
		config:         &config.Config{PVEInstances: []config.PVEInstance{instanceCfg}},
		state:          models.NewState(),
		nodeLastOnline: make(map[string]time.Time),
	}
	mon.state.UpdateNodesForInstance("cluster-a", []models.Node{{
		ID: "cluster-a-pve2", Name: "pve2", Instance: "cluster-a", Status: "offline",
		HAMaintenance: true, HAState: "maintenance",
	}})
	client, err := proxmox.NewClient(proxmox.ClientConfig{Host: host, TokenName: "pulse@pve!token", TokenValue: "secret"})
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}
	if _, err := client.GetNodes(context.Background()); err == nil {
		t.Fatal("GetNodes() succeeded against a closed server")
	}

	mon.markPVEInstanceNodesUnreachable("cluster-a")
	if nodes := mon.state.GetSnapshot().Nodes; len(nodes) != 1 || !nodes[0].HAMaintenance {
		t.Fatalf("nodes after the first failed poll = %+v, want pve2 still in maintenance", nodes)
	}

	mon.pveHAStatusFailures.mu.Lock()
	mon.pveHAStatusFailures.since = map[string]time.Time{"cluster-a": time.Now().Add(-pveHAStatusRetention)}
	mon.pveHAStatusFailures.mu.Unlock()
	mon.markPVEInstanceNodesUnreachable("cluster-a")
	if nodes := mon.state.GetSnapshot().Nodes; len(nodes) != 1 || nodes[0].HAMaintenance || nodes[0].HAState != "" {
		t.Fatalf("nodes after %s without an answer = %+v, want maintenance dropped", pveHAStatusRetention, nodes)
	}
}

func TestOperatorIntentResolverProjectsProxmoxHAMaintenanceForNodeOnly(t *testing.T) {
	registry := unifiedresources.NewRegistry(nil)
	now := time.Now().UTC()

	node := models.Node{
		ID:              "cluster-a-pve2",
		Name:            "pve2",
		Instance:        "cluster-a",
		Status:          "online",
		IsClusterMember: true,
		ClusterName:     "cluster-a",
		HAMaintenance:   true,
		HAState:         "maintenance",
		LastSeen:        now,
	}
	vm := models.VM{
		ID:       "cluster-a:pve2:101",
		VMID:     101,
		Name:     "app-vm",
		Node:     "pve2",
		Instance: "cluster-a",
		Status:   "running",
		Type:     "qemu",
		LastSeen: now,
	}
	registry.IngestSnapshot(models.StateSnapshot{
		Nodes:      []models.Node{node},
		VMs:        []models.VM{vm},
		LastUpdate: now,
	})

	adapter := unifiedresources.NewMonitorAdapter(registry)
	am := alerts.NewManager()
	defer am.Stop()

	mon := &Monitor{
		alertManager:  am,
		state:         models.NewState(),
		resourceStore: adapter,
	}
	mon.installOperatorIntentResolver(adapter)

	nodeCanonicalID, ok := adapter.ResolveCanonicalResourceID(node.ID)
	if !ok {
		t.Fatalf("failed to resolve canonical ID for node %q", node.ID)
	}
	vmCanonicalID, ok := adapter.ResolveCanonicalResourceID(vm.ID)
	if !ok {
		t.Fatalf("failed to resolve canonical ID for vm %q", vm.ID)
	}

	// Verify node gets read-only Proxmox HA maintenance suppression without mutating persisted operator state.
	if _, persisted, err := adapter.GetResourceOperatorState(nodeCanonicalID); err != nil || persisted {
		t.Fatalf("expected no persisted operator state row, got persisted=%v err=%v", persisted, err)
	}

	// End-to-end AlertManager check: going offline during HA maintenance must not raise a node-offline alert.
	offlineNode := node
	offlineNode.Status = "offline"
	offlineNode.ConnectionHealth = "offline"
	am.CheckNode(offlineNode)
	if activeAlerts := am.GetActiveAlerts(); len(activeAlerts) != 0 {
		t.Fatalf("expected 0 active alerts while node is in Proxmox HA maintenance, got %+v", activeAlerts)
	}

	// Verify ProviderMaintenanceCoverageAt returns active node-scoped coverage for the node and false for the VM.
	cov, active := unifiedresources.ProviderMaintenanceCoverageAt(now, adapter, nodeCanonicalID)
	if !active || cov.Reason != unifiedresources.ProxmoxHAMaintenanceReason || cov.Scope != unifiedresources.MaintenanceScopeResource || cov.Inherited {
		t.Fatalf("unexpected node HA maintenance coverage: active=%v cov=%+v", active, cov)
	}
	if _, vmActive := unifiedresources.ProviderMaintenanceCoverageAt(now, adapter, vmCanonicalID); vmActive {
		t.Fatalf("expected VM not to inherit node HA maintenance coverage")
	}

	// Exiting HA maintenance clears the facet cleanly on the next snapshot.
	node.HAMaintenance = false
	node.HAState = "active"
	registry.IngestSnapshot(models.StateSnapshot{
		Nodes:      []models.Node{node},
		VMs:        []models.VM{vm},
		LastUpdate: now.Add(10 * time.Second),
	})
	if _, stillActive := unifiedresources.ProviderMaintenanceCoverageAt(now.Add(10*time.Second), adapter, nodeCanonicalID); stillActive {
		t.Fatalf("expected HA maintenance coverage to stop after Proxmox exits maintenance")
	}
}
