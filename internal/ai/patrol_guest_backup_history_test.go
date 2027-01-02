package ai

import (
	"context"
	"strings"
	"testing"
	"time"

	recoverymodel "github.com/rcourtman/pulse-go-rewrite/internal/recovery/model"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// Triage and the guest table go by what Pulse can know about backups: nothing
// for a VMware machine, and more than the live state has after a restart.
func TestPatrolBriefingKnowsWhichBackupsPulseCanJudge(t *testing.T) {
	now := time.Now()
	guest := func(id string, proxmox *unifiedresources.ProxmoxData) *unifiedresources.VMView {
		view := unifiedresources.NewVMView(&unifiedresources.Resource{
			ID: id, Name: id, Type: unifiedresources.ResourceTypeVM, Status: unifiedresources.StatusOnline, Proxmox: proxmox,
		})
		return &view
	}
	proxmox := func(vmid int, last time.Time) *unifiedresources.ProxmoxData {
		return &unifiedresources.ProxmoxData{Instance: "home", NodeName: "pve1", VMID: vmid, LastBackup: last}
	}
	snap := patrolRuntimeState{readState: &mockReadState{vms: []*unifiedresources.VMView{
		guest("esxi-vm", nil),
		guest("scratch", proxmox(101, time.Time{})),
		guest("new", proxmox(102, time.Time{})),
		guest("pbs-away", proxmox(103, time.Time{})),
		guest("stale", proxmox(104, now.Add(-72*time.Hour))),
		guest("ahead", proxmox(105, now.Add(400*24*time.Hour))),
	}}}
	patrol := NewPatrolService(nil, nil)
	yesterday := now.Add(-20 * time.Hour)
	patrol.SetBackupPostures(func(_ context.Context, ids []string) (map[string]recoverymodel.ProtectionPosture, bool) {
		return map[string]recoverymodel.ProtectionPosture{
			"scratch":  {State: recoverymodel.ProtectionStateExcluded, Reason: recoverymodel.ProtectionReasonExcluded},
			"new":      {State: recoverymodel.ProtectionStateUnknown, Reason: recoverymodel.ProtectionReasonNoHistory},
			"pbs-away": {State: recoverymodel.ProtectionStateUnknown, LastSuccessfulPointAt: &yesterday},
		}, true
	})

	triage := patrol.runDeterministicTriageState(context.Background(), snap, nil, nil)
	flagged := map[string]string{}
	for _, flag := range triage.Flags {
		if flag.Category == "backup" {
			flagged[flag.ResourceID] = flag.Reason
		}
	}
	if len(flagged) != 2 || flagged["new"] != "Never backed up" || flagged["stale"] != "Last backup 72h ago (threshold: 48h)" {
		t.Errorf("flagged %v", flagged)
	}

	inventory := patrol.seedResourceInventoryState(snap, nil, DefaultPatrolConfig(), now, false, nil)
	for id, want := range map[string]string{
		"esxi-vm": "unknown (Pulse does not read this platform's backups)", "scratch": "left out of backup checks by the user", "new": "never",
		"pbs-away": "20h ago", "stale": "3d ago", "ahead": "dated in the future",
	} {
		found := false
		for _, line := range strings.Split(inventory, "\n") {
			found = found || strings.HasPrefix(line, "| "+id+" |") && strings.HasSuffix(line, "| "+want+" |")
		}
		if !found {
			t.Errorf("%s is not shown as %q:\n%s", id, want, inventory)
		}
	}
}
