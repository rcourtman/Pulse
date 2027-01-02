package alerts

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// A cluster connection is often named after one of its members, so a guest on
// that member has the same instance and node name. Overrides saved on any other
// node must still apply there, and the other way round.
func TestGuestOverridesFollowGuestOntoNodeNamedLikeItsConnection(t *testing.T) {
	t.Parallel()
	disk := models.Disk{Mountpoint: "/data", Usage: 95, Total: 100, Used: 95, Free: 5}
	for _, move := range []struct{ name, from, to string }{
		{"onto the node", "pve2", "pve"},
		{"off the node", "pve", "pve2"},
	} {
		t.Run(move.name, func(t *testing.T) {
			guestOn := func(node string) models.VM {
				return models.VM{
					ID: BuildGuestKey("pve", node, 100), Name: "app", Instance: "pve", Node: node,
					VMID: 100, Status: "running", CPU: 0.95, Disks: []models.Disk{disk},
				}
			}
			before := guestOn(move.from)
			_, _, diskKey := guestDiskIdentity(disk, 0)
			mgr := newTestManager(t)
			configureOverrideNormalizationTestManager(t, mgr, AlertConfig{
				Enabled:         true,
				ActivationState: ActivationActive,
				GuestDefaults: ThresholdConfig{
					CPU:  &HysteresisThreshold{Trigger: 80, Clear: 75},
					Disk: &HysteresisThreshold{Trigger: 80, Clear: 75},
				},
				Overrides: map[string]ThresholdConfig{
					guestOverridePrimaryKey(before, before.ID): {
						CPU: &HysteresisThreshold{Trigger: 99, Clear: 98},
					},
					guestDiskOverrideKey(before, before.ID, diskKey): {Disabled: true},
				},
			})

			for _, node := range []string{move.from, move.to} {
				mgr.CheckGuest(guestOn(node), "pve")
				for _, alert := range mgr.GetActiveAlerts() {
					t.Errorf("guest on %s: override ignored, got %s alert %q", node, alert.Type, alert.ID)
				}
			}
		})
	}
}
