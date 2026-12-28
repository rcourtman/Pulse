package ai

import (
	"context"
	"strings"
	"testing"
	"time"

	recoverymodel "github.com/rcourtman/pulse-go-rewrite/internal/recovery/model"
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

func recentGuestBackups(now *time.Time) PatrolBackupPostures {
	return func(_ context.Context, ids []string) (map[string]recoverymodel.ProtectionPosture, bool) {
		result := make(map[string]recoverymodel.ProtectionPosture, len(ids))
		for _, id := range ids {
			result[id] = recoverymodel.ProtectionPosture{SubjectResourceID: id, Reason: recoverymodel.ProtectionReasonRecent, LastSuccessfulPointAt: now}
		}
		return result, true
	}
}

func TestPatrolWaitsForAGoodBackupAfterAFailure(t *testing.T) {
	h := newUpdateHarness(t, func(plan *PatrolUpdatePlan) { plan.BackupDays = 3 })
	last := h.now.Add(-time.Hour)
	h.installer.status = PatrolUpdateStatus{Waiting: 1, Guest: true, LastBackup: last}
	h.patrol.SetBackupPostures(func(_ context.Context, ids []string) (map[string]recoverymodel.ProtectionPosture, bool) {
		if len(ids) != 1 || ids[0] != "pihole" {
			t.Fatalf("checked the wrong guest: %v", ids)
		}
		return map[string]recoverymodel.ProtectionPosture{
			"pihole": {LastSuccessfulPointAt: &last, Reason: recoverymodel.ProtectionReasonSourceFailed},
		}, true
	})
	plan := h.sweep(0)
	if len(h.installer.requests) != 0 || plan.LastRun == nil || plan.LastRun.State != PatrolUpdateSkipped ||
		!strings.Contains(plan.LastRun.Summary, "backup of this guest failed") {
		t.Fatalf("the earlier success hid a failure: %+v", plan.LastRun)
	}
	h.patrol.SetBackupPostures(recentGuestBackups(&h.now))
	h.installer.status.LastBackup = h.now
	if plan := h.sweep(patrolUpdateRetryAfter + time.Second); len(h.installer.requests) != 1 || plan.LastRun.State != PatrolUpdateInstalled {
		t.Fatalf("a new backup should allow the retry: %+v", plan.LastRun)
	}
}

func TestPatrolSeesAFailedBackupBehindAnotherReason(t *testing.T) {
	good := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, reason := range []recoverymodel.ProtectionReason{
		recoverymodel.ProtectionReasonExcluded, recoverymodel.ProtectionReasonHistoryPartial,
	} {
		for _, failed := range []bool{true, false} {
			h := newUpdateHarness(t, func(plan *PatrolUpdatePlan) { plan.BackupDays = 3 })
			h.installer.status = PatrolUpdateStatus{Waiting: 1, Guest: true, LastBackup: h.now}
			h.patrol.SetBackupPostures(func(context.Context, []string) (map[string]recoverymodel.ProtectionPosture, bool) {
				return map[string]recoverymodel.ProtectionPosture{
					"pihole": {Reason: reason, LatestBackupFailed: failed, LastSuccessfulPointAt: &good},
				}, true
			})
			if plan := h.sweep(0); (len(h.installer.requests) == 0) != failed {
				t.Errorf("%s, failed %t: %d installs, %+v", reason, failed, len(h.installer.requests), plan.LastRun)
			}
		}
	}
}

func TestPatrolWaitsWhenItCannotCheckARequiredBackup(t *testing.T) {
	for name, read := range map[string]PatrolBackupPostures{
		"no reader": nil,
		"missing": func(context.Context, []string) (map[string]recoverymodel.ProtectionPosture, bool) {
			return nil, true
		},
		"incomplete": func(context.Context, []string) (map[string]recoverymodel.ProtectionPosture, bool) {
			return nil, false
		},
		"no backup in history": func(context.Context, []string) (map[string]recoverymodel.ProtectionPosture, bool) {
			return map[string]recoverymodel.ProtectionPosture{"pihole": {Reason: recoverymodel.ProtectionReasonNoBackup}}, true
		},
	} {
		h := newUpdateHarness(t, func(plan *PatrolUpdatePlan) { plan.BackupDays = 3 })
		h.installer.status = PatrolUpdateStatus{Waiting: 1, Guest: true, LastBackup: h.now}
		h.patrol.SetBackupPostures(read)
		plan := h.sweep(0)
		if len(h.installer.requests) != 0 || plan.LastRun == nil || plan.LastRun.State != PatrolUpdateSkipped ||
			!strings.Contains(plan.LastRun.Summary, "can't check") {
			t.Errorf("%s: %+v", name, plan.LastRun)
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

// Pulse links an agent to a container by name. One that shows up later may run
// on another machine.
func TestPatrolDoesNotFollowANewAgentToAnotherMachine(t *testing.T) {
	h := newUpdateHarness(t, nil)
	container := PatrolUpdateMachine{GuestUID: "u1", Name: "pihole"}
	h.installer.status.Machine = container
	h.sweep(0)
	h.installer.status.Machine.AgentID = "elsewhere"
	plan := h.sweep(24 * time.Hour)
	if len(h.installer.requests) != 1 || plan.LastRun.State != PatrolUpdateSkipped || plan.Machine != container {
		t.Fatalf("the schedule moved: %+v", plan)
	}

	// While nothing can update it, Patrol does not decide which agent would.
	h = newUpdateHarness(t, nil)
	h.installer.status = PatrolUpdateStatus{Gap: "Its agent isn't reporting.", Machine: container}
	if plan := h.sweep(0); plan.Machine != (PatrolUpdateMachine{}) {
		t.Fatalf("learned %+v without a way to update it", plan.Machine)
	}
}

func TestPatrolWantsABackupOfTheNewGuest(t *testing.T) {
	store := NewInMemoryPatrolUpdatePlanStore()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	save := func(uid, agent string, at time.Time) PatrolUpdatePlan {
		t.Helper()
		plan := dailyUpdatePlan()
		current, _ := store.Get(plan.ResourceID)
		plan.BackupDays, plan.Revision = 7, current.Revision
		plan.Machine = PatrolUpdateMachine{GuestUID: uid, AgentID: agent}
		plan.CarryOn = true
		saved, err := store.Save(plan, at)
		if err != nil {
			t.Fatal(err)
		}
		return saved
	}
	allowed := func(plan PatrolUpdatePlan, backup time.Time) bool {
		return plan.backupGap(PatrolUpdateStatus{Guest: true, LastBackup: backup}, now.Add(3*time.Hour)) == ""
	}
	if first := save("u1", "a1", now); !allowed(first, now.Add(-time.Hour)) {
		t.Fatal("a backup from before the first save counts")
	}
	if agent := save("u1", "a2", now.Add(time.Minute)); !allowed(agent, now.Add(-time.Hour)) {
		t.Fatal("another agent in the same guest changes nothing about its backup")
	}
	changed, _ := store.Get("pihole")
	changed.Machine = PatrolUpdateMachine{GuestUID: "u2", AgentID: "a2"}
	if kept, err := store.Save(changed, now.Add(2*time.Minute)); err != nil || kept.Machine.GuestUID != "u1" {
		t.Fatalf("saving other hours moved the schedule to another guest: %+v, %v", kept.Machine, err)
	}
	save("u2", "a2", now.Add(time.Hour))
	plan := save("u2", "a2", now.Add(2*time.Hour))
	if allowed(plan, now.Add(-time.Hour)) || !allowed(plan, now.Add(90*time.Minute)) {
		t.Fatalf("a backup of the earlier guest counts for the new one: %+v", plan)
	}
}

func TestPatrolForgetsAnUpdateThatNeverBecameAnAction(t *testing.T) {
	store := NewInMemoryPatrolUpdatePlanStore()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	if _, err := store.Save(dailyUpdatePlan(), now); err != nil {
		t.Fatal(err)
	}
	_ = store.record("pihole", func(plan *PatrolUpdatePlan) {
		plan.Progress = PatrolUpdateProgress{RequestID: "lost", StartedAt: now}
	})
	if err := store.Ask("pihole", "sam", 1, now.Add(time.Minute)); err == nil {
		t.Fatal("asked while the update is being prepared")
	}
	if err := store.Ask("pihole", "sam", 1, now.Add(time.Hour)); err != nil {
		t.Fatalf("a leftover request blocks for good: %v", err)
	}
	if err := store.forgetAsked(); err != nil {
		t.Fatal(err)
	}
	if plan, _ := store.Get("pihole"); plan.Asked != nil {
		t.Fatal("still asked after all changes were stopped")
	}
	_ = store.record("pihole", func(plan *PatrolUpdatePlan) { plan.Progress.RequestID = "lost" })
	if err := store.move("pihole", "vm:101"); err != nil {
		t.Fatal(err)
	}
	if _, moved := store.Get("vm:101"); !moved {
		t.Fatal("a leftover request keeps the schedule under its old ID")
	}
}

func TestPatrolDeletesEverySpellingOfASchedule(t *testing.T) {
	h := newUpdateHarness(t, nil)
	h.addMachine("docker:pihole")
	h.installer.status.ResourceID = "pihole"
	h.patrol.SetUpdateInstaller(h.installer)
	if err := h.patrol.DeleteUpdatePlan(t.Context(), "docker:pihole"); err != nil {
		t.Fatal(err)
	}
	if plans := h.plans.List(); len(plans) != 0 {
		t.Fatalf("still scheduled: %+v", plans)
	}
}

func TestPatrolRequiredBackupChecksSuccessAgainAtDispatch(t *testing.T) {
	h := newUpdateHarness(t, func(p *PatrolUpdatePlan) { p.BackupDays = 1 })
	now := h.now
	h.installer.status = PatrolUpdateStatus{Waiting: 1, Guest: true, LastBackup: now}
	good := now.Add(-time.Hour)
	damaged := now.Add(-time.Minute)
	posture := recoverymodel.ProtectionPosture{LastSuccessfulPointAt: &good, Reason: recoverymodel.ProtectionReasonVerificationOverdue}
	h.patrol.SetBackupPostures(func(context.Context, []string) (map[string]recoverymodel.ProtectionPosture, bool) {
		return map[string]recoverymodel.ProtectionPosture{"pihole": posture}, true
	})
	h.sweep(0)
	if len(h.installer.requests) != 1 {
		t.Fatal("a successful copy need not have been verified")
	}
	gap := h.installer.requests[0].BackupGap
	posture.LastDamagedAt = &damaged
	for _, reason := range []recoverymodel.ProtectionReason{recoverymodel.ProtectionReasonHistoryPartial, recoverymodel.ProtectionReasonExcluded} {
		posture.Reason = reason
		if got := gap(context.Background(), h.installer.status, now); !strings.Contains(got, "failed verification") {
			t.Fatalf("%s: %q", reason, got)
		}
	}
	posture.LastSuccessfulPointAt = &now
	if got := gap(context.Background(), h.installer.status, now); got != "" {
		t.Fatalf("later success: %q", got)
	}
	posture.LastDamagedAt = nil
	old := now.Add(-48 * time.Hour)
	posture.LastSuccessfulPointAt = &old
	if gap(context.Background(), h.installer.status, now) == "" {
		t.Fatal("completion hid an old success")
	}
	posture.LastSuccessfulPointAt = &good
	plan := PatrolUpdatePlan{ResourceID: "pihole", BackupDays: 1, MachineSince: damaged}
	if got := h.patrol.updateBackupGap(context.Background(), plan, h.installer.status, now); !strings.Contains(got, "since you chose") {
		t.Fatalf("previous guest: %q", got)
	}
}
