package monitoring

import (
	"context"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// A disk on an offline node stays listed with its last temperature. Writing
// that temperature again on every disk poll charts a healthy flat line for a
// machine that is switched off.
func TestPhysicalDiskHistoryStopsWhileNodeIsOffline(t *testing.T) {
	store := newHistoryObservationStore(t)
	m := &Monitor{
		state:                models.NewState(),
		lastPhysicalDiskPoll: map[string]time.Time{},
		metricsHistory:       NewMetricsHistory(16, time.Hour),
		metricsStore:         store,
	}
	hours := int64(1234)
	m.state.UpdateNodesForInstance("pve1", []models.Node{{ID: "pve1-node1", Name: "node1", Instance: "pve1", Status: "offline"}})
	m.state.UpdatePhysicalDisks("pve1", []models.PhysicalDisk{{
		ID: "disk-1", Instance: "pve1", Node: "node1", DevPath: "/dev/sda", Serial: "SERIAL-OFFLINE-1",
		Temperature: 38, LastChecked: time.Now().Add(-time.Hour),
		SmartAttributes: &models.SMARTAttributes{PowerOnHours: &hours},
	}})

	m.maybePollPhysicalDisksAsync(context.Background(), "pve1", &config.PVEInstance{}, &mockPVEClientExtra{},
		[]proxmox.Node{{Node: "node1", Status: "offline"}}, map[string]string{"node1": "offline"}, []models.Node{{Name: "node1"}})

	deadline := time.Now().Add(5 * time.Second)
	refreshed := false
	for time.Now().Before(deadline) && !refreshed {
		disks := m.state.GetSnapshot().PhysicalDisks
		// The poll stamps its schedule on every row it publishes.
		refreshed = len(disks) == 1 && disks[0].ExpectedUpdateInterval > 0
		time.Sleep(5 * time.Millisecond)
	}
	if !refreshed {
		t.Fatal("the offline node's disk must stay listed after the disk poll")
	}
	store.Flush()
	stored, err := store.QueryAll("disk", "SERIAL-OFFLINE-1", time.Now().Add(-time.Hour), time.Now(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored) != 0 || len(m.metricsHistory.GetDiskMetrics("SERIAL-OFFLINE-1", "smart_temp", time.Hour)) != 0 {
		t.Fatalf("history recorded readings for a disk on an offline node: %+v", stored)
	}
}
