package monitoring

import (
	"context"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// Shutting a guest down and then deleting it is the usual way to get rid of
// one. Its powered-off alert must go with it.
func TestDeletedGuestTakesItsPoweredOffAlertWithIt(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	m := &Monitor{
		state:                    models.NewState(),
		guestAgentFSInfoTimeout:  time.Second,
		guestAgentNetworkTimeout: time.Second,
		guestAgentOSInfoTimeout:  time.Second,
		guestAgentVersionTimeout: time.Second,
		guestMetadataCache:       make(map[string]guestMetadataCacheEntry),
		guestMetadataLimiter:     make(map[string]time.Time),
		rateTracker:              NewRateTracker(),
		metricsHistory:           NewMetricsHistory(100, time.Hour),
		alertManager:             alerts.NewManager(),
		stalenessTracker:         NewStalenessTracker(nil),
	}
	defer m.alertManager.Stop()

	const gib = 1 << 30
	vm := proxmox.ClusterResource{Type: "qemu", VMID: 100, Name: "old-vm", Node: "node1", Status: "stopped", MaxMem: gib, MaxDisk: gib}
	kept := proxmox.ClusterResource{Type: "qemu", VMID: 101, Name: "kept", Node: "node1", Status: "stopped", MaxMem: gib, MaxDisk: gib}
	client := &mockPVEClientExtra{}
	poll := func(nodeStatus string, resources ...proxmox.ClusterResource) {
		t.Helper()
		client.resources = resources
		nodes := []proxmox.Node{{Node: "node1", Status: nodeStatus}}
		if !m.pollVMsAndContainersEfficient(context.Background(), "pve1", "", false, client, nodes, map[string]string{"node1": "online"}) {
			t.Fatal("guest poll failed")
		}
	}
	alerting := func() map[string]bool {
		names := make(map[string]bool)
		for _, alert := range m.alertManager.GetActiveAlerts() {
			if alert.Type == "powered-off" {
				names[alert.ResourceName] = true
			}
		}
		return names
	}

	poll("online", vm, kept)
	poll("online", vm, kept)
	if got := alerting(); !got["old-vm"] || !got["kept"] {
		t.Fatalf("powered-off alerts = %v, want both stopped guests", got)
	}

	poll("offline")
	if got := alerting(); !got["old-vm"] || !got["kept"] {
		t.Fatalf("after a poll that could not read the node: alerts = %v, want both kept", got)
	}

	poll("online", kept)
	if got := alerting(); got["old-vm"] || !got["kept"] {
		t.Fatalf("after deleting old-vm: alerts = %v, want only kept", got)
	}
}
