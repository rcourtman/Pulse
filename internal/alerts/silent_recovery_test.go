package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// Proxmox reports a guest as unknown when its node stops answering. That is a
// gap in what we can see, not a recovery.
func TestUnreadableGuestKeepsItsMetricAlert(t *testing.T) {
	m := newTestManager(t)
	m.ClearActiveAlerts()
	cfg := m.GetConfig()
	cfg.Enabled, cfg.ActivationState = true, ActivationActive
	cfg.TimeThresholds = map[string]int{}
	cfg.MetricTimeThresholds = nil
	m.UpdateConfig(cfg)

	guest := models.VM{ID: "lab:a:100", Name: "web", Node: "a", Instance: "lab", VMID: 100, Type: "qemu", Status: "running", CPU: 0.99}
	hasCPU := func() bool {
		for _, alert := range m.GetActiveAlerts() {
			if alert.ResourceID == guest.ID && alert.Type == "cpu" {
				return true
			}
		}
		return false
	}
	now := time.Now()
	m.mu.Lock()
	m.now = func() time.Time { return now }
	m.mu.Unlock()
	for range 20 {
		now = now.Add(time.Minute)
		guest.LastSeen = now
		m.CheckGuest(guest, "lab")
	}
	if !hasCPU() {
		t.Fatal("setup: no CPU alert")
	}
	unread := guest
	unread.Status, unread.CPU = "unknown", 0
	m.CheckGuest(unread, "lab")
	if !hasCPU() {
		t.Fatal("losing sight of the guest cleared its CPU alert")
	}
	stopped := guest
	stopped.Status, stopped.CPU = "stopped", 0
	m.CheckGuest(stopped, "lab")
	if hasCPU() {
		t.Fatal("a stopped guest kept its CPU alert")
	}
}

func TestQuarantineHistoryReachesTwoHoursAtMinutePolling(t *testing.T) {
	start := time.Now().Add(-3 * time.Hour)
	var history []pmgQuarantineSnapshot
	for i := range 180 {
		history = thinPMGQuarantineSnapshots(append(history, pmgQuarantineSnapshot{Spam: i, Timestamp: start.Add(time.Duration(i) * time.Minute)}))
	}
	if len(history) > 48 {
		t.Errorf("kept %d readings", len(history))
	}
	if newest := history[len(history)-1]; newest.Spam != 179 {
		t.Errorf("newest reading is %d", newest.Spam)
	}
	for i := 1; i < len(history); i++ {
		if gap := history[i].Timestamp.Sub(history[i-1].Timestamp); gap > 8*time.Minute {
			t.Errorf("gap of %s in the history", gap)
		}
	}
	if !history[0].Timestamp.Equal(start) {
		t.Error("the oldest reading was dropped")
	}
}
