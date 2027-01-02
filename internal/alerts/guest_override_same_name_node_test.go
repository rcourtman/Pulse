package alerts

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// A cluster connection is often named after one of its nodes. A guest that
// moves onto or off that node keeps its override, and the stored key follows
// so that the thresholds page still shows it.
func TestGuestOverrideSurvivesMoveOntoNodeNamedLikeConnection(t *testing.T) {
	const onOther, onSame = "guest:pve1:100", "pve1:pve1:100"
	for _, test := range []struct{ name, key, node, want string }{
		{"onto", onOther, "pve1", onSame},
		{"off", onSame, "pve2", onOther},
	} {
		t.Run(test.name, func(t *testing.T) {
			vm := models.VM{ID: "pve1:" + test.node + ":100", Instance: "pve1", Node: test.node, VMID: 100}
			diskKey, wantDisk := "guest-disk:"+test.key+"/disk:root", "guest-disk:"+test.want+"/disk:root"
			config := AlertConfig{Overrides: map[string]ThresholdConfig{
				test.key: {Disabled: true},
				diskKey:  {Disabled: true},
			}}
			if override, ok := lookupGuestOverride(config.Overrides, vm, vm.ID); !ok || !override.Disabled {
				t.Error("the guest's mute no longer applies after the move")
			}

			plan := PlanAlertIdentityMigration(config, []unifiedresources.Resource{{
				ID: "vm-1", Type: unifiedresources.ResourceTypeVM,
				Proxmox: &unifiedresources.ProxmoxData{Instance: "pve1", NodeName: test.node, VMID: 100},
			}})
			if !ApplyAlertIdentityMigration(&config, plan) {
				t.Fatal("no migration planned")
			}
			for _, key := range []string{test.want, wantDisk} {
				if _, ok := config.Overrides[key]; !ok || len(config.Overrides) != 2 {
					t.Errorf("overrides after migration = %v, want %s", config.Overrides, key)
				}
			}
			if _, ok := lookupGuestDiskOverride(config.Overrides, vm, vm.ID, "root"); !ok {
				t.Error("the disk's override no longer applies after the move")
			}
		})
	}
}

// A limit already stored under the key for the guest's current node is the
// newer choice, and a second pass finds nothing to do.
func TestGuestOverrideMoveKeepsNewerChoice(t *testing.T) {
	for _, test := range []struct{ node, current, earlier string }{
		{"pve1", "pve1:pve1:100", "guest:pve1:100"},
		{"pve2", "guest:pve1:100", "pve1:pve1:100"},
	} {
		vm := models.VM{ID: "pve1:" + test.node + ":100", Instance: "pve1", Node: test.node, VMID: 100}
		resources := []unifiedresources.Resource{{
			ID: "vm-1", Type: unifiedresources.ResourceTypeVM,
			Proxmox: &unifiedresources.ProxmoxData{Instance: "pve1", NodeName: test.node, VMID: 100},
		}}
		config := AlertConfig{Overrides: map[string]ThresholdConfig{
			test.current: {CPU: &HysteresisThreshold{Trigger: 70, Clear: 65}},
			test.earlier: {Disabled: true},
		}}
		if override, _ := lookupGuestOverride(config.Overrides, vm, vm.ID); override.Disabled || override.CPU == nil {
			t.Errorf("on %s: the earlier row replaced the current one: %+v", test.node, override)
		}
		ApplyAlertIdentityMigration(&config, PlanAlertIdentityMigration(config, resources))
		if got := config.Overrides[test.current]; len(config.Overrides) != 1 || got.Disabled || got.CPU == nil {
			t.Errorf("on %s: overrides after migration = %v", test.node, config.Overrides)
		}
		if plan := PlanAlertIdentityMigration(config, resources); plan.Changed() {
			t.Errorf("on %s: second pass still plans changes: %+v", test.node, plan)
		}
	}
}
