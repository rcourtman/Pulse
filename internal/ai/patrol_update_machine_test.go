package ai

import (
	"strings"
	"testing"
	"time"
)

func TestPatrolUpdateScheduleStaysWithItsMachine(t *testing.T) {
	h := newUpdateHarness(t, nil)
	first := PatrolUpdateMachine{GuestUID: "u1", Name: "pihole", AgentID: "a1"}
	h.installer.status.Machine = first
	if plan := h.sweep(0); plan.LastRun == nil || plan.LastRun.State != PatrolUpdateInstalled || plan.Machine != first {
		t.Fatalf("a schedule from before adopts the machine that is there: %+v", plan)
	}
	for name, other := range map[string]PatrolUpdateMachine{
		"another guest": {GuestUID: "u2", Name: "pihole", AgentID: "a1"},
		"another agent": {GuestUID: "u1", Name: "pihole", AgentID: "a2"},
	} {
		h.installer.status.Machine = other
		plan := h.sweep(24 * time.Hour)
		if len(h.installer.requests) != 1 || plan.LastRun.State != PatrolUpdateSkipped || !strings.Contains(plan.LastRun.Summary, "another machine") || plan.Machine != first {
			t.Fatalf("%s: %+v", name, plan)
		}
		status := plan.forItsMachine(h.installer.status)
		if state, summary := plan.keptUp(status, h.now); state != PatrolRoundAttention || !strings.Contains(summary, "Let Patrol carry on") {
			t.Fatalf("%s: a round says %v %q", name, state, summary)
		}
	}
}

func TestPatrolUpdateBackupRuleIsKeptOrRefused(t *testing.T) {
	now := time.Now()
	plan := PatrolUpdatePlan{BackupDays: 7}
	for name, test := range map[string]struct {
		status PatrolUpdateStatus
		ok     bool
	}{
		"recent":            {PatrolUpdateStatus{Guest: true, LastBackup: now.Add(-time.Hour)}, true},
		"clock a bit ahead": {PatrolUpdateStatus{Guest: true, LastBackup: now.Add(time.Minute)}, true},
		"from the future":   {PatrolUpdateStatus{Guest: true, LastBackup: now.Add(48 * time.Hour)}, false},
		"not a guest":       {PatrolUpdateStatus{}, false},
	} {
		if gap := plan.backupGap(test.status, now); (gap == "") != test.ok {
			t.Errorf("%s: %q", name, gap)
		}
	}
}

func TestPatrolMergesSchedulesOfOneMachine(t *testing.T) {
	h := newUpdateHarness(t, nil)
	alias := dailyUpdatePlan()
	alias.ResourceID = "docker:pihole"
	if _, err := h.plans.Save(alias, h.now); err != nil {
		t.Fatal(err)
	}
	h.installer.status.ResourceID = "pihole"
	h.sweep(0)
	if plans := h.plans.List(); len(plans) != 1 || plans[0].ResourceID != "pihole" || len(h.installer.requests) != 1 {
		t.Fatalf("plans = %+v, installed %d times", plans, len(h.installer.requests))
	}
}
