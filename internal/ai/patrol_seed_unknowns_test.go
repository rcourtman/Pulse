package ai

import (
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func seedFromInventory(t *testing.T, ps *PatrolService, snapshot models.StateSnapshot) (*TriageResult, patrolRuntimeState) {
	t.Helper()
	adapter := unifiedresources.NewMonitorAdapter(nil)
	adapter.PopulateFromSnapshot(snapshot)
	state := newPatrolRuntimeStateWithProviders(snapshot, adapter, adapter)
	return ps.runDeterministicTriageState(t.Context(), state, nil, nil), state
}

func TestPatrolSeedDoesNotShowUnknownDiskUseAsEmpty(t *testing.T) {
	now := time.Now()
	snapshot := models.StateSnapshot{
		// Proxmox can't look inside a VM without a guest agent.
		VMs: []models.VM{{
			ID: "home:pve1:100", VMID: 100, Name: "noagent", Node: "pve1", Instance: "home", Type: "qemu", Status: "running",
			Disk: models.Disk{Total: 1 << 35, Usage: -1}, LastSeen: now,
		}},
		Storage: []models.Storage{{ID: "home-pve1-nas", Name: "nas", Node: "pve1", Instance: "home", Type: "nfs", Status: "unavailable", Enabled: true, LastSeen: now}},
	}
	ps := NewPatrolService(nil, nil)
	_, state := seedFromInventory(t, ps, snapshot)
	inventory := ps.seedResourceInventoryState(state, nil, PatrolConfig{AnalyzeGuests: true, AnalyzeStorage: true}, now, false, nil)
	for _, name := range []string{"noagent", "nas"} {
		for line := range strings.Lines(inventory) {
			if strings.HasPrefix(line, "| "+name+" ") && !strings.Contains(line, "| unknown |") {
				t.Errorf("unknown disk use shown as a reading: %s", line)
			}
		}
	}
}

func TestPatrolDoesNotCallASpinningDiskWornOut(t *testing.T) {
	now := time.Now()
	disk := func(name, kind string) models.PhysicalDisk {
		return models.PhysicalDisk{ID: name, Node: "pve1", Instance: "home", DevPath: "/dev/" + name, Model: name, Serial: "SN-" + name, Type: kind, Health: "PASSED", Wearout: 0, LastChecked: now}
	}
	triage, _ := seedFromInventory(t, NewPatrolService(nil, nil), models.StateSnapshot{PhysicalDisks: []models.PhysicalDisk{disk("spinning", "hdd"), disk("worn", "ssd")}})
	var worn []string
	for _, flag := range triage.Flags {
		worn = append(worn, flag.ResourceName)
	}
	if strings.Join(worn, ",") != "worn" {
		t.Fatalf("worn-out disks: %v, want only the SSD", worn)
	}
}
