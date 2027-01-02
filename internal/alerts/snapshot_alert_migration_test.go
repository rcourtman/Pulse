package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// A snapshot moves with its guest, so its alert does too.
func TestSnapshotAlertFollowsItsGuestToAnotherNode(t *testing.T) {
	m := newTestManager(t)
	m.mu.Lock()
	m.config.Enabled = true
	m.config.SnapshotDefaults = SnapshotAlertConfig{Enabled: true, WarningDays: 7, CriticalDays: 14}
	m.mu.Unlock()
	taken := time.Now().Add(-10 * 24 * time.Hour)
	check := func(node string) {
		var snapshots []models.GuestSnapshot
		for _, name := range []string{"pre", "pve1-100-pre"} {
			snapshots = append(snapshots, models.GuestSnapshot{ID: "lab-" + node + "-100-" + name, Name: name, Node: node,
				Instance: "lab", Type: "qemu", VMID: 100, Time: taken})
		}
		key := BuildGuestKey("lab", node, 100)
		m.CheckSnapshotsForInstance("lab", snapshots, map[string]GuestLookup{
			key: {ResourceID: key, Name: "db", Instance: "lab", Node: node, Type: "qemu", VMID: 100}})
	}
	check("pve1")
	open := m.GetActiveAlerts()
	if len(open) != 2 {
		t.Fatalf("%d open alerts, want 2", len(open))
	}
	names := map[string]bool{}
	for _, alert := range open {
		if alert.Metadata["snapshotName"] == "pre" {
			if err := m.AcknowledgeAlert(alert.ID, "operator"); err != nil {
				t.Fatal(err)
			}
		}
	}
	check("pve2")
	open = m.GetActiveAlerts()
	for _, alert := range open {
		name, _ := alert.Metadata["snapshotName"].(string)
		names[name] = true
		if alert.Node != "pve2" || alert.Acknowledged != (name == "pre") {
			t.Errorf("after the move: snapshot %q on %s, acknowledged %v", name, alert.Node, alert.Acknowledged)
		}
	}
	if len(open) != 2 || len(names) != 2 {
		t.Errorf("open alerts for %v, want both snapshots", names)
	}
	if resolved := m.GetRecentlyResolved(); len(resolved) != 0 {
		t.Errorf("%d alerts reported as resolved, want 0", len(resolved))
	}
}
