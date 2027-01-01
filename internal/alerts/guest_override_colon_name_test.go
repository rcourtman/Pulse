package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// A connection added by IPv6 address is named after it, so its name has colons.
func TestGuestOverrideAppliesWhenConnectionNameHasColons(t *testing.T) {
	t.Parallel()
	for _, instance := range []string{"lab", "fd00::1", "Site A: pve"} {
		t.Run(instance, func(t *testing.T) {
			m := newTestManager(t)
			m.ClearActiveAlerts()
			key := BuildGuestKey(instance, "node", 100)
			cfg := AlertConfig{
				Enabled:          true,
				ActivationState:  ActivationActive,
				GuestDefaults:    ThresholdConfig{CPU: &HysteresisThreshold{Trigger: 80, Clear: 75}},
				StorageDefault:   HysteresisThreshold{Trigger: 85, Clear: 80},
				SnapshotDefaults: SnapshotAlertConfig{Enabled: true, WarningDays: 7, CriticalDays: 14},
				Overrides: map[string]ThresholdConfig{
					stableGuestOverrideKey(instance, 100): {
						CPU:      &HysteresisThreshold{Trigger: 50, Clear: 45},
						Snapshot: &SnapshotAlertConfig{Enabled: true, WarningDays: 60, CriticalDays: 90},
					},
				},
			}
			m.UpdateConfig(cfg)
			m.mu.Lock()
			m.config.TimeThresholds = map[string]int{}
			m.mu.Unlock()
			alertTypes := func() (types []string) {
				for _, alert := range m.GetActiveAlerts() {
					types = append(types, alert.Type)
				}
				return types
			}

			m.CheckSnapshotsForInstance(instance, []models.GuestSnapshot{{
				ID: instance + "-node-100-weekly", Name: "weekly", Node: "node", Instance: instance,
				Type: "qemu", VMID: 100, Time: time.Now().Add(-15 * 24 * time.Hour),
			}}, map[string]GuestLookup{key: {ResourceID: key, Name: "app", Instance: instance, Node: "node", Type: "qemu", VMID: 100}})
			if got := alertTypes(); len(got) != 0 {
				t.Errorf("15 day old snapshot under a 60 day override raised %v", got)
			}
			m.ClearActiveAlerts()

			m.CheckGuest(models.VM{ID: key, Name: "app", Node: "node", Instance: instance, VMID: 100, Type: "qemu", Status: "running", CPU: 0.6}, instance)
			if got := alertTypes(); len(got) != 1 {
				t.Fatalf("CPU at 60%% under a 50%% override raised %v, want one alert", got)
			}
			m.UpdateConfig(cfg)
			if got := alertTypes(); len(got) != 1 {
				t.Errorf("saving the same settings left %v, want the CPU alert kept", got)
			}
		})
	}
}
