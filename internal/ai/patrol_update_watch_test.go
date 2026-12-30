package ai

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func (h *updateHarness) availability(up bool, failures int) {
	checked := h.now
	h.resource.AvailabilityChecks = []unifiedresources.AvailabilityData{{
		TargetID: "web", Name: "Pi-hole web", Enabled: true, Available: up,
		ConsecutiveFailures: failures, FailureThreshold: 2, LastChecked: &checked,
	}}
}

// minutes sweeps once a minute, the way Patrol's own clock does.
func (h *updateHarness) minutes(count int, each func()) PatrolUpdatePlan {
	var plan PatrolUpdatePlan
	for range count {
		h.now = h.now.Add(time.Minute)
		if each != nil {
			each()
		}
		plan = h.sweep(0)
	}
	return plan
}

func TestPatrolSaysThatAnUpdateStillWorksLater(t *testing.T) {
	h := newUpdateHarness(t, nil)
	h.availability(true, 0)
	if plan := h.sweep(0); plan.Watch == nil || len(plan.Watch.Worked) != 2 {
		t.Fatalf("not looking after the update: %+v", plan.Watch)
	}
	if plan := h.minutes(14, func() { h.availability(true, 0) }); plan.Watch == nil || plan.LastRun.StillWorked {
		t.Fatalf("done too early: %+v", plan)
	}
	plan := h.minutes(2, func() { h.availability(true, 0) })
	if plan.Watch != nil || !plan.LastRun.StillWorked || !strings.HasSuffix(plan.LastRun.Summary, "It still worked 15 minutes later.") {
		t.Fatalf("after a while: %+v", plan.LastRun)
	}
	if entries := h.patrol.Log(); len(entries) != 1 || entries[0].Summary != plan.LastRun.Summary {
		t.Fatalf("log: %+v", entries)
	}
	if len(h.open()) != 0 {
		t.Fatal("a good update raised something")
	}
}

func TestPatrolStopsWhenAnUpdateBrokeSomething(t *testing.T) {
	h := newUpdateHarness(t, nil)
	h.installer.status = PatrolUpdateStatus{Waiting: 1, Packages: []string{"nginx"}, Guest: true, LastBackup: h.now.Add(-26 * time.Hour)}
	h.availability(true, 0)
	h.sweep(0)
	plan := h.minutes(8, func() { h.availability(false, 5) })
	if !plan.Stopped || plan.Watch != nil || plan.LastRun.State != PatrolUpdateFailed ||
		plan.LastRun.Summary != "Installed 1 update: nginx. Since then: The availability check “Pi-hole web” is failing." {
		t.Fatalf("after breaking: %+v, %+v", plan, plan.LastRun)
	}
	open := h.open()
	if len(open) != 1 || len(h.findings) != 1 || !strings.HasSuffix(open[0].Title, " stopped working after an update") || !strings.HasPrefix(open[0].Title, open[0].ResourceName) || open[0].ResourceName == "" ||
		!strings.Contains(open[0].Description, "Pulse recorded a backup before the update on 30 November 2026 at 01:00:00 +00:00. Check its verification in Proxmox before restoring. Do not use a failed copy.") {
		t.Fatalf("findings: %+v", open)
	}
	if entries := h.patrol.Log(); entries[0].Kind != PatrolLogFailed {
		t.Fatalf("log: %+v", entries[0])
	}
}

func TestPatrolDoesNotBlameAnUpdateFor(t *testing.T) {
	for name, test := range map[string]struct {
		before func(*updateHarness)
		after  func(*updateHarness, int)
	}{
		"something that was broken already": {
			before: func(h *updateHarness) { h.availability(false, 9) },
			after:  func(h *updateHarness, _ int) { h.availability(false, 9) },
		},
		"a slow start": {
			before: func(h *updateHarness) { h.availability(true, 0) },
			after:  func(h *updateHarness, minute int) { h.availability(minute > 4, 3) },
		},
		"a check that failed once": {
			before: func(h *updateHarness) { h.availability(true, 0) },
			after:  func(h *updateHarness, minute int) { h.availability(minute != 6, 1) },
		},
		"a gap in the data": {
			before: func(h *updateHarness) { h.availability(true, 0) },
			after:  func(h *updateHarness, _ int) { h.resource.LastSeen = time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC) },
		},
	} {
		h := newUpdateHarness(t, nil)
		test.before(h)
		h.sweep(0)
		minute := 0
		plan := h.minutes(31, func() { minute++; test.after(h, minute) })
		if plan.Stopped || plan.Watch != nil || len(h.open()) != 0 {
			t.Errorf("%s: %+v", name, plan)
		}
	}
}

func TestPatrolSaysWhenItCouldNotTell(t *testing.T) {
	h := newUpdateHarness(t, nil)
	h.sweep(0)
	h.gone = true
	plan := h.minutes(31, nil)
	if plan.Watch != nil || plan.LastRun.StillWorked || !strings.Contains(plan.LastRun.Summary, "could not tell") {
		t.Fatalf("without data: %+v", plan.LastRun)
	}
}

// addMachine gives a second machine the same schedule.
func (h *updateHarness) addMachine(id string) {
	plan := dailyUpdatePlan()
	plan.ResourceID = id
	if _, err := h.plans.Save(plan, h.now); err != nil {
		h.t.Fatal(err)
	}
}

func TestPatrolTriesUpdatesOnOneMachineFirst(t *testing.T) {
	for _, breaks := range []bool{false, true} {
		h := newUpdateHarness(t, nil)
		h.installer.status = PatrolUpdateStatus{Waiting: 1, Packages: []string{"openssl"}}
		h.addMachine("zigbee")
		h.minutes(10, nil)
		if len(h.installer.requests) != 1 {
			t.Fatalf("installed on %d machines before the first was known to work", len(h.installer.requests))
		}
		if breaks {
			h.resource.Status = unifiedresources.StatusOffline
		}
		h.minutes(10, nil)
		other, _ := h.plans.Get("zigbee")
		if breaks {
			if len(h.installer.requests) != 1 || other.LastRun == nil || !strings.Contains(other.LastRun.Summary, "went wrong on pihole") {
				t.Fatalf("the same update went on: %+v", other.LastRun)
			}
		} else if other.LastRun == nil || other.LastRun.State != PatrolUpdateInstalled {
			t.Fatalf("the second machine was left behind: %+v", other)
		}
	}
}

// An install that fails partway breaks a machine as surely as an update that
// goes wrong later.
func TestPatrolKeepsAFailedInstallFromTheOtherMachines(t *testing.T) {
	h := newUpdateHarness(t, nil)
	h.installer.status = PatrolUpdateStatus{Waiting: 2, Packages: []string{"nginx 1.24.0-2ubuntu7.23", "openssl 3.0.13-0ubuntu3.15"}}
	install := h.installer.run
	h.installer.run = func(PatrolUpdateRequest) PatrolUpdateRun {
		return PatrolUpdateRun{State: PatrolUpdateFailed, Summary: "Installing the updates failed partway."}
	}
	h.addMachine("zigbee")
	h.minutes(30, nil)
	other, _ := h.plans.Get("zigbee")
	if len(h.installer.requests) != 1 || other.LastRun == nil || other.LastRun.State != PatrolUpdateSkipped ||
		!strings.Contains(other.LastRun.Summary, "went wrong on pihole") {
		t.Fatalf("the failed update went on to %d machines: %+v", len(h.installer.requests), other.LastRun)
	}

	// A later version is another update.
	h.installer.run = install
	h.installer.status.Packages = []string{"nginx 1.24.0-2ubuntu7.24"}
	h.minutes(20, nil)
	if other, _ = h.plans.Get("zigbee"); other.LastRun.State != PatrolUpdateInstalled {
		t.Fatalf("the fixed version was held back: %+v", other.LastRun)
	}
}

func TestPatrolInstallsDifferentUpdatesWithoutWaiting(t *testing.T) {
	h := newUpdateHarness(t, nil)
	h.installer.status = PatrolUpdateStatus{Waiting: 1}
	h.addMachine("zigbee")
	h.sweep(0)
	if len(h.installer.requests) != 2 {
		t.Fatalf("installed on %d", len(h.installer.requests))
	}
}

func TestPatrolUpdatesNowWhenAsked(t *testing.T) {
	h := newUpdateHarness(t, nil)
	h.now = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	h.sweep(0)
	if len(h.installer.requests) != 0 {
		t.Fatal("installed outside the window")
	}
	if err := h.patrol.UpdateNow("pihole", "sam", 9, h.now); err != ErrPatrolUpdatePlanConflict {
		t.Fatalf("outdated page: %v", err)
	}
	if err := h.patrol.UpdateNow("pihole", "sam", 1, h.now); err != nil {
		t.Fatal(err)
	}
	waiting, _ := h.plans.Get("pihole")
	if by, asked := waiting.AskedBy(h.now); !asked || by != "sam" {
		t.Fatalf("asked by %q", by)
	}
	plan := h.sweep(time.Second)
	if len(h.installer.requests) != 1 || plan.LastRun.State != PatrolUpdateInstalled {
		t.Fatalf("asked: %+v", plan)
	}
	if _, asked := plan.AskedBy(h.now); asked {
		t.Fatal("still open after it was done")
	}
	if err := h.patrol.UpdateNow("pihole", "sam", 1, h.now); err == nil {
		t.Fatal("asked again while the last update is being checked")
	}
	h.minutes(20, nil)
	if len(h.installer.requests) != 1 {
		t.Fatal("asked once, installed twice")
	}
	// What turns up later waits for the schedule.
	h.installer.status = PatrolUpdateStatus{}
	if err := h.patrol.UpdateNow("pihole", "sam", 1, h.now); err != nil {
		t.Fatal(err)
	}
	h.sweep(0)
	h.installer.status = PatrolUpdateStatus{Waiting: 1}
	if h.sweep(patrolUpdateRetryAfter + time.Second); len(h.installer.requests) != 1 {
		t.Fatal("installed something that nobody asked for")
	}
	// Asking doesn't get around what the schedule requires.
	h = newUpdateHarness(t, func(p *PatrolUpdatePlan) { p.BackupDays = 7 })
	h.now = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	h.installer.status = PatrolUpdateStatus{Waiting: 1, Guest: true}
	if err := h.patrol.UpdateNow("pihole", "sam", 1, h.now); err != nil {
		t.Fatal(err)
	}
	if plan := h.sweep(0); plan.LastRun.State != PatrolUpdateSkipped || len(h.installer.requests) != 0 {
		t.Fatalf("without a backup: %+v", plan.LastRun)
	}
}

func TestPatrolWatchesAnUpdateAcrossARestart(t *testing.T) {
	dir := t.TempDir()
	store, err := NewPatrolUpdatePlanStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	h := newUpdateHarness(t, nil)
	h.plans = store
	h.patrol.SetUpdatePlanStore(store)
	if _, err := store.Save(dailyUpdatePlan(), h.now); err != nil {
		t.Fatal(err)
	}
	h.sweep(0)
	if store, err = NewPatrolUpdatePlanStore(dir); err != nil {
		t.Fatal(err)
	}
	h.plans = store
	h.patrol.SetUpdatePlanStore(store)
	h.resource.Status = unifiedresources.StatusOffline
	h.patrol.installDueUpdates(context.Background(), store, h.installer, h.now)
	if plan := h.minutes(8, nil); !plan.Stopped {
		t.Fatalf("forgot the update: %+v", plan)
	}
}

func TestPatrolKeepsItsRecordOfUpdates(t *testing.T) {
	rounds := newPatrolRounds()
	rounds.write(PatrolLogEntry{Kind: PatrolLogUpdated, Summary: "first"})
	for range 2 * patrolLogMaxEntries {
		rounds.write(PatrolLogEntry{Kind: PatrolLogProblem})
	}
	if len(rounds.log) != patrolLogMaxEntries+1 || rounds.log[0].Summary != "first" {
		t.Fatalf("kept %d, first %+v", len(rounds.log), rounds.log[0])
	}
}

func TestPatrolTriesAnImageOnOneContainerFirst(t *testing.T) {
	h := newUpdateHarness(t, nil)
	h.installer.status = PatrolUpdateStatus{Waiting: 1, Image: "web@sha256:new"}
	h.addMachine("zigbee")
	if h.minutes(10, nil); len(h.installer.requests) != 1 {
		t.Fatalf("installed on %d containers before the first was known to work", len(h.installer.requests))
	}
	if h.minutes(20, nil); len(h.installer.requests) != 2 {
		t.Fatalf("installed on %d", len(h.installer.requests))
	}
}

func TestPatrolSaysThatItMissedAWindow(t *testing.T) {
	saved := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	last := time.Date(2026, 12, 3, 3, 0, 0, 0, time.UTC)
	now := last.Add(6 * time.Hour)
	waiting := PatrolUpdateStatus{Waiting: 2}
	for name, test := range map[string]struct {
		change func(*PatrolUpdatePlan)
		status PatrolUpdateStatus
		now    time.Time
		missed bool
	}{
		"Pulse was off":                {nil, waiting, now, true},
		"it was still waiting":         {func(p *PatrolUpdatePlan) { p.Progress = PatrolUpdateProgress{Window: last, Waited: true} }, waiting, now, true},
		"updates came after it":        {func(p *PatrolUpdatePlan) { p.Progress = PatrolUpdateProgress{Window: last} }, waiting, now, false},
		"updated by hand since":        {func(p *PatrolUpdatePlan) { p.Progress = PatrolUpdateProgress{Window: last.Add(time.Hour)} }, waiting, now, false},
		"nothing waits":                {nil, PatrolUpdateStatus{}, now, false},
		"the window is still open":     {nil, waiting, last.Add(time.Hour), false},
		"no window since it was saved": {func(p *PatrolUpdatePlan) { p.UpdatedAt = last.Add(time.Hour) }, waiting, now, false},
	} {
		plan := dailyUpdatePlan()
		plan.UpdatedAt = saved
		if test.change != nil {
			test.change(&plan)
		}
		state, summary := plan.keptUp(test.status, test.now)
		if missed := state == PatrolRoundNote && strings.Contains(summary, "did not get to"); missed != test.missed {
			t.Errorf("%s: %s: %s", name, state, summary)
		}
	}
}

func TestPatrolUpdatesWhatWaitedLongestFirst(t *testing.T) {
	at := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	ordered := patrolUpdateOrder([]PatrolUpdatePlan{
		{ResourceID: "yesterday", LastRun: &PatrolUpdateRun{At: at.Add(24 * time.Hour), State: PatrolUpdateInstalled}},
		{ResourceID: "before", LastRun: &PatrolUpdateRun{At: at, State: PatrolUpdateInstalled}},
		{ResourceID: "skipped", LastRun: &PatrolUpdateRun{At: at.Add(25 * time.Hour), State: PatrolUpdateSkipped}},
	})
	if ordered[0].ResourceID != "skipped" || ordered[1].ResourceID != "before" || ordered[2].ResourceID != "yesterday" {
		t.Fatalf("%+v", ordered)
	}
}

func TestPatrolWaitsWhileTheFirstInstallIsUnresolved(t *testing.T) {
	h := newUpdateHarness(t, nil)
	h.installer.status = PatrolUpdateStatus{Waiting: 1, Packages: []string{"openssl 3.0.13"}}
	h.installer.run = func(request PatrolUpdateRequest) PatrolUpdateRun {
		if request.ActionID == "" {
			_ = request.Planned("act")
		}
		return PatrolUpdateRun{State: PatrolUpdateRunning, Summary: "Installing updates."}
	}
	h.addMachine("zigbee")
	h.minutes(20, nil)
	if other, _ := h.plans.Get("zigbee"); other.Progress.Attempt != 0 || other.LastRun != nil {
		t.Fatalf("the second machine did not wait: %+v", other)
	}
}

func TestPatrolGoesOneByOneWhenItCannotTell(t *testing.T) {
	h := newUpdateHarness(t, nil)
	h.installer.status = PatrolUpdateStatus{Waiting: 1, Packages: []string{"openssl 3.0.13"}}
	h.gone = true
	h.addMachine("zigbee")
	h.addMachine("zwave")
	if h.minutes(29, nil); len(h.installer.requests) != 1 {
		t.Fatalf("%d were updated at once", len(h.installer.requests))
	}
	if h.minutes(10, nil); len(h.installer.requests) != 2 {
		t.Fatalf("then %d were updated, not one more", len(h.installer.requests))
	}
	if first, _ := h.plans.Get("pihole"); first.LastRun.StillWorked || !strings.Contains(first.LastRun.Summary, "could not tell") {
		t.Fatalf("claims to know: %+v", first.LastRun)
	}
}

// A backup made after the update may hold what it broke.
func TestPatrolNamesTheBackupFromBeforeAFailedUpdate(t *testing.T) {
	for name, test := range map[string]struct {
		before time.Duration
		says   string
	}{
		"backed up":       {26 * time.Hour, "Pulse recorded a backup before the update on 30 November 2026 at 01:00:00 +00:00. Check its verification in Proxmox before restoring. Do not use a failed copy."},
		"never backed up": {0, "Pulse has not seen a backup of it from before the update."},
	} {
		h := newUpdateHarness(t, nil)
		h.installer.status = PatrolUpdateStatus{Waiting: 1, Packages: []string{"nginx"}, Guest: true}
		if test.before > 0 {
			h.installer.status.LastBackup = h.now.Add(-test.before)
		}
		h.installer.run = func(request PatrolUpdateRequest) PatrolUpdateRun {
			if err := request.Planned("action-1"); err != nil {
				t.Fatal(err)
			}
			h.installer.status.LastBackup = h.now.Add(10 * time.Minute)
			return PatrolUpdateRun{State: PatrolUpdateFailed, Summary: "The update failed partway."}
		}
		h.sweep(0)
		if open := h.open(); len(open) != 1 || !strings.Contains(open[0].Description, test.says) {
			t.Errorf("%s: %+v", name, open)
		}
	}
}

func TestPatrolBackupBeforeWindow(t *testing.T) {
	start := time.Date(2026, 10, 25, 2, 0, 0, 0, time.UTC)
	since := start.Add(-90 * time.Minute)
	plan := PatrolUpdatePlan{Timezone: "Europe/London", MachineSince: since, Progress: PatrolUpdateProgress{StartedAt: start}}
	for _, tc := range []struct {
		at   time.Time
		want string
	}{
		{since.Add(-time.Second), "has not seen"},
		{since, "01:30:00 +01:00"},
		{since.Add(time.Hour + time.Second), "01:30:01 +00:00"},
		{start, "has not seen"},
		{start.Add(time.Minute), "has not seen"},
	} {
		for _, saved := range []bool{false, true} {
			status := PatrolUpdateStatus{Guest: true, LastBackup: tc.at}
			plan.Progress.Backup = time.Time{}
			if saved {
				plan.Progress.Backup = tc.at
				status.LastBackup = start
			}
			if got := plan.backupBefore(status); !strings.Contains(got, tc.want) {
				t.Errorf("saved=%t %s: %s", saved, tc.at, got)
			}
		}
	}
	plan.Progress.Backup = since
	plan.Machine.GuestUID = "first"
	if got := plan.backupBefore(PatrolUpdateStatus{Guest: true, Machine: PatrolUpdateMachine{GuestUID: "second"}}); got != "" {
		t.Fatal(got)
	}
}
