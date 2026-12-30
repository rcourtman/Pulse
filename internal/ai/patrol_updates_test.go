package ai

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func dailyUpdatePlan() PatrolUpdatePlan {
	return PatrolUpdatePlan{ResourceID: "pihole", StartMinute: 3 * 60, EndMinute: 5 * 60, Timezone: "Europe/London"}
}

func TestPatrolUpdatePlanWindow(t *testing.T) {
	at := func(value string) time.Time {
		parsed, err := time.Parse(time.RFC3339, value)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	overnight := PatrolUpdatePlan{Days: []string{"sat"}, StartMinute: 23 * 60, EndMinute: 2 * 60, Timezone: "UTC"}
	for name, test := range map[string]struct {
		plan PatrolUpdatePlan
		now  string
		open string
	}{
		"inside":                      {dailyUpdatePlan(), "2026-12-01T03:00:00Z", "2026-12-01T03:00:00Z"},
		"before":                      {dailyUpdatePlan(), "2026-12-01T02:59:00Z", ""},
		"at the end":                  {dailyUpdatePlan(), "2026-12-01T05:00:00Z", ""},
		"summer time":                 {dailyUpdatePlan(), "2026-07-01T02:30:00Z", "2026-07-01T02:00:00Z"},
		"saturday night":              {overnight, "2026-12-05T23:30:00Z", "2026-12-05T23:00:00Z"},
		"its sunday morning":          {overnight, "2026-12-06T01:30:00Z", "2026-12-05T23:00:00Z"},
		"sunday night":                {overnight, "2026-12-06T23:30:00Z", ""},
		"saturday morning, too early": {overnight, "2026-12-05T01:30:00Z", ""},
	} {
		start, open := test.plan.OpenWindow(at(test.now))
		if open != (test.open != "") || (open && !start.Equal(at(test.open))) {
			t.Errorf("%s: OpenWindow = %v, %v", name, start, open)
		}
	}
}

func TestPatrolUpdateWindowFollowsTheLocalClock(t *testing.T) {
	// London jumps from 00:59 to 02:00 in March. In October 01:00 to
	// 01:59 happens twice. Neither change gives Patrol any extra minutes.
	for _, test := range []struct {
		name       string
		start, end int
		now        string
		want       string
	}{
		{"skipped end", 30, 90, "2026-03-29T01:15Z", ""},
		{"skipped start", 90, 180, "2026-03-29T01:05Z", "2026-03-29T01:00Z"},
		{"skipped hour", 60, 120, "2026-03-29T01:00Z", ""},
		{"overnight", 1380, 90, "2026-03-29T01:10Z", ""},
		{"first 01:50", 30, 90, "2026-10-25T00:50Z", ""},
		{"second 01:50", 30, 90, "2026-10-25T01:50Z", ""},
		{"before repeated start", 90, 180, "2026-10-25T01:15Z", ""},
		{"first 01:15", 60, 120, "2026-10-25T00:15Z", "2026-10-25T00:00Z"},
		{"second 01:15", 60, 120, "2026-10-25T01:15Z", "2026-10-25T00:00Z"},
	} {
		t.Run(test.name, func(t *testing.T) {
			const layout = "2006-01-02T15:04Z"
			now, err := time.Parse(layout, test.now)
			if err != nil {
				t.Fatal(err)
			}
			h := newUpdateHarness(t, func(plan *PatrolUpdatePlan) {
				plan.StartMinute, plan.EndMinute = test.start, test.end
			})
			h.now = now
			plan := h.sweep(0)
			if test.want == "" {
				if len(h.installer.requests) != 0 {
					t.Fatalf("started outside the selected hours at %s", test.now)
				}
				return
			}
			if len(h.installer.requests) != 1 || plan.Progress.Window.Format(layout) != test.want {
				t.Fatalf("got %d requests for window %s, want one for %s", len(h.installer.requests), plan.Progress.Window, test.want)
			}
			if plan.due(now.Add(time.Hour)) {
				t.Fatal("the second occurrence of an hour opened another window")
			}
		})
	}
}

func TestPatrolDoesNotReportASkippedHourAsAMissedWindow(t *testing.T) {
	plan := dailyUpdatePlan()
	plan.StartMinute, plan.EndMinute = 60, 120
	afterJump := time.Date(2026, time.March, 29, 2, 0, 0, 0, time.UTC)
	want := time.Date(2026, time.March, 28, 1, 0, 0, 0, time.UTC)
	if last, ok := plan.lastWindow(afterJump); !ok || !last.Equal(want) {
		t.Fatalf("last window = %v, want %v", last, want)
	}
}

func TestPatrolUpdatePlanRejectsWhatItCannotKeep(t *testing.T) {
	store := NewInMemoryPatrolUpdatePlanStore()
	for name, change := range map[string]func(*PatrolUpdatePlan){
		"no resource":   func(p *PatrolUpdatePlan) { p.ResourceID = " " },
		"unknown day":   func(p *PatrolUpdatePlan) { p.Days = []string{"someday"} },
		"same day":      func(p *PatrolUpdatePlan) { p.Days = []string{"mon", "mon"} },
		"no window":     func(p *PatrolUpdatePlan) { p.EndMinute = p.StartMinute },
		"short window":  func(p *PatrolUpdatePlan) { p.EndMinute = p.StartMinute + 30 },
		"past midnight": func(p *PatrolUpdatePlan) { p.EndMinute = 24 * 60 },
		"no time zone":  func(p *PatrolUpdatePlan) { p.Timezone = "" },
		"wrong zone":    func(p *PatrolUpdatePlan) { p.Timezone = "Mars/Base" },
		"old backup":    func(p *PatrolUpdatePlan) { p.BackupDays = 365 },
	} {
		plan := dailyUpdatePlan()
		change(&plan)
		if _, err := store.Save(plan, time.Now()); !errors.Is(err, ErrPatrolUpdatePlanInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	saved, err := store.Save(dailyUpdatePlan(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Save(dailyUpdatePlan(), time.Now()); !errors.Is(err, ErrPatrolUpdatePlanConflict) {
		t.Fatalf("an outdated page replaced the schedule: %v", err)
	}
	saved.Days = slices.Clone(patrolUpdateWeekdays)
	if saved, err = store.Save(saved, time.Now()); err != nil || len(saved.Days) != 0 {
		t.Fatalf("all days: %+v, %v", saved, err)
	}
}

type fakeUpdateInstaller struct {
	status   PatrolUpdateStatus
	subjects []PatrolUpdateSubject
	requests []PatrolUpdateRequest
	run      func(PatrolUpdateRequest) PatrolUpdateRun
}

func (f *fakeUpdateInstaller) UpdateStatus(context.Context, string) PatrolUpdateStatus {
	return f.status
}

func (f *fakeUpdateInstaller) UpdateSubjects(context.Context) ([]PatrolUpdateSubject, error) {
	return f.subjects, nil
}

func (f *fakeUpdateInstaller) InstallUpdates(_ context.Context, _ PatrolUpdatePlan, request PatrolUpdateRequest) PatrolUpdateRun {
	f.requests = append(f.requests, request)
	return f.run(request)
}

type updateHarness struct {
	*watchHarness
	plans     *PatrolUpdatePlanStore
	installer *fakeUpdateInstaller
}

func newUpdateHarness(t *testing.T, change func(*PatrolUpdatePlan)) *updateHarness {
	t.Helper()
	h := &updateHarness{watchHarness: newWatchHarness(t), plans: NewInMemoryPatrolUpdatePlanStore()}
	h.now = time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	h.installer = &fakeUpdateInstaller{status: PatrolUpdateStatus{Waiting: 3}, run: func(request PatrolUpdateRequest) PatrolUpdateRun {
		if err := request.Planned("action-1"); err != nil {
			t.Fatal(err)
		}
		return PatrolUpdateRun{State: PatrolUpdateInstalled, Summary: "Updates installed.", ActionID: "action-1"}
	}}
	h.patrol.SetUpdatePlanStore(h.plans)
	plan := dailyUpdatePlan()
	if change != nil {
		change(&plan)
	}
	if _, err := h.patrol.SaveUpdatePlan(plan, h.now); err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *updateHarness) sweep(after time.Duration) PatrolUpdatePlan {
	h.t.Helper()
	h.now = h.now.Add(after)
	h.patrol.installDueUpdates(context.Background(), h.plans, h.installer, h.now)
	plan, _ := h.plans.Get("pihole")
	return plan
}

func TestPatrolInstallsOncePerWindow(t *testing.T) {
	h := newUpdateHarness(t, nil)
	if plan := h.sweep(-time.Hour); plan.LastRun != nil || len(h.installer.requests) != 0 {
		t.Fatalf("installed outside the window: %+v", plan)
	}
	if plan := h.sweep(time.Hour); plan.LastRun == nil || plan.LastRun.State != PatrolUpdateInstalled {
		t.Fatalf("in the window: %+v", plan)
	}
	h.sweep(time.Hour)
	if len(h.installer.requests) != 1 {
		t.Fatalf("installed %d times in one window", len(h.installer.requests))
	}
	h.sweep(23 * time.Hour)
	if len(h.installer.requests) != 2 || h.installer.requests[0].ID == h.installer.requests[1].ID {
		t.Fatalf("next night: %+v", h.installer.requests)
	}
	if open := h.open(); len(open) != 0 {
		t.Fatalf("a normal update raised %+v", open[0])
	}
}

// Turning the everyday checks off stops only those. Somebody asked for the
// schedule by itself.
func TestPatrolInstallsWithTheEverydayChecksOff(t *testing.T) {
	h := newUpdateHarness(t, nil)
	if err := h.patrol.SetRoundsOn(false); err != nil {
		t.Fatal(err)
	}
	if plan := h.sweep(0); plan.LastRun == nil || plan.LastRun.State != PatrolUpdateInstalled {
		t.Fatalf("the schedule stopped with the checks: %+v", plan)
	}
	if h.patrol.LatestRound() != nil {
		t.Fatal("made a round while the checks are off")
	}
}

// Many machines never refresh their package lists, so "nothing is waiting" may
// be old news.
func TestPatrolLooksForNewUpdatesOncePerWindow(t *testing.T) {
	h := newUpdateHarness(t, func(p *PatrolUpdatePlan) { p.BackupDays = 7 })
	h.patrol.SetBackupPostures(recentGuestBackups(&h.now))
	h.installer.status = PatrolUpdateStatus{CanCheck: true, Guest: true}
	install := h.installer.run
	h.installer.run = func(request PatrolUpdateRequest) PatrolUpdateRun {
		if !request.CheckOnly {
			return install(request)
		}
		h.installer.status = PatrolUpdateStatus{Waiting: 2, Guest: true}
		return PatrolUpdateRun{State: PatrolUpdateChecked, Summary: "Looked for new updates."}
	}
	if plan := h.sweep(0); plan.LastRun == nil || plan.LastRun.State != PatrolUpdateChecked || plan.Progress.Done {
		t.Fatalf("after looking: %+v", plan)
	}
	// Looking needs no backup. Installing does.
	if plan := h.sweep(patrolUpdateRecheck + time.Second); plan.LastRun.State != PatrolUpdateSkipped || len(h.installer.requests) != 1 {
		t.Fatalf("without a backup: %+v", plan.LastRun)
	}
	h.installer.status.LastBackup = h.now
	if plan := h.sweep(patrolUpdateRetryAfter + time.Second); plan.LastRun.State != PatrolUpdateInstalled || h.installer.requests[1].CheckOnly {
		t.Fatalf("after a backup: %+v", plan.LastRun)
	}

	h = newUpdateHarness(t, nil)
	h.installer.status = PatrolUpdateStatus{CanCheck: true}
	h.installer.run = func(PatrolUpdateRequest) PatrolUpdateRun {
		return PatrolUpdateRun{State: PatrolUpdateChecked, Summary: "Looked for new updates."}
	}
	for range 5 {
		h.sweep(patrolUpdateRetryAfter)
	}
	if len(h.installer.requests) != 1 {
		t.Fatalf("looked %d times in one window", len(h.installer.requests))
	}
	h.sweep(24 * time.Hour)
	if len(h.installer.requests) != 2 {
		t.Fatal("did not look again the next night")
	}
}

func TestPatrolDoesNotInstallWhen(t *testing.T) {
	for name, test := range map[string]struct {
		status PatrolUpdateStatus
		plan   func(*PatrolUpdatePlan)
		says   string
	}{
		"nothing waits":   {status: PatrolUpdateStatus{}},
		"it can't":        {status: PatrolUpdateStatus{Waiting: 1, Gap: "No agent.", Fix: "agent"}, says: "No agent."},
		"it may not":      {status: PatrolUpdateStatus{Waiting: 1, Blocked: "All stopped."}, says: "All stopped."},
		"license ended":   {status: PatrolUpdateStatus{Waiting: 1, NeedsPro: true}, says: "Pulse Pro"},
		"no backup":       {status: PatrolUpdateStatus{Waiting: 1, Guest: true}, plan: func(p *PatrolUpdatePlan) { p.BackupDays = 7 }, says: "has not seen a backup"},
		"backup too old":  {status: PatrolUpdateStatus{Waiting: 1, Guest: true, LastBackup: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)}, plan: func(p *PatrolUpdatePlan) { p.BackupDays = 7 }, says: "last backup is"},
		"day not allowed": {status: PatrolUpdateStatus{Waiting: 1}, plan: func(p *PatrolUpdatePlan) { p.Days = []string{"wed"} }},
	} {
		h := newUpdateHarness(t, test.plan)
		h.installer.status = test.status
		plan := h.sweep(0)
		if len(h.installer.requests) != 0 {
			t.Errorf("%s: installed", name)
		}
		if test.says == "" && plan.LastRun != nil {
			t.Errorf("%s: wrote %+v", name, plan.LastRun)
		}
		if test.says != "" && (plan.LastRun == nil || plan.LastRun.State != PatrolUpdateSkipped || !strings.Contains(plan.LastRun.Summary, test.says)) {
			t.Errorf("%s: last run %+v", name, plan.LastRun)
		}
	}
}

func TestPatrolStopsAfterAFailedUpdateUntilToldToCarryOn(t *testing.T) {
	h := newUpdateHarness(t, nil)
	h.installer.run = func(PatrolUpdateRequest) PatrolUpdateRun {
		return PatrolUpdateRun{State: PatrolUpdateFailed, Summary: "The new image did not start."}
	}
	plan := h.sweep(0)
	if !plan.Stopped {
		t.Fatalf("still going after a failure: %+v", plan)
	}
	open := h.open()
	if len(open) != 1 || !IsPatrolRequestedFinding(open[0]) || !strings.Contains(open[0].Description, "The new image did not start.") {
		t.Fatalf("findings = %+v", open)
	}
	if len(h.findings) != 1 {
		t.Fatalf("notified %d times", len(h.findings))
	}
	h.sweep(24 * time.Hour)
	if len(h.installer.requests) != 1 {
		t.Fatal("installed again without a person")
	}
	plan.StartMinute = 60
	plan, err := h.patrol.SaveUpdatePlan(plan, h.now)
	if err != nil || !plan.Stopped || len(h.open()) != 1 {
		t.Fatalf("other hours let a stopped schedule go on: %+v, %v", plan, err)
	}
	plan.StartMinute, plan.CarryOn = 180, true
	plan, err = h.patrol.SaveUpdatePlan(plan, h.now)
	if err != nil || plan.Stopped || plan.CarryOn {
		t.Fatalf("carrying on: %+v, %v", plan, err)
	}
	if open := h.open(); len(open) != 0 {
		t.Fatalf("the finding stayed open: %+v", open[0])
	}
	h.sweep(0)
	if len(h.installer.requests) != 2 {
		t.Fatal("did not carry on")
	}
}

func TestPatrolTriesASkippedUpdateThroughTheWindow(t *testing.T) {
	h := newUpdateHarness(t, nil)
	start := h.now
	var tried []int
	h.installer.run = func(PatrolUpdateRequest) PatrolUpdateRun {
		tried = append(tried, int(h.now.Sub(start).Minutes()))
		return PatrolUpdateRun{State: PatrolUpdateSkipped, Summary: "The machine took too long to answer."}
	}
	for range 6 * 60 {
		h.sweep(time.Minute)
	}
	// A window from three to five gets its last try well into the second hour.
	if last := len(tried) - 1; len(tried) != patrolUpdateMaxAttempts || tried[1]-tried[0] > 12 || tried[last] < 90 || tried[last] >= 120 {
		t.Fatalf("tried after %v minutes", tried)
	}
	if plan, _ := h.plans.Get("pihole"); plan.Stopped || len(h.open()) != 0 {
		t.Fatal("an update that changed nothing is not a failure")
	}
}

func TestPatrolInstallsOnceABusyMachineIsFree(t *testing.T) {
	h := newUpdateHarness(t, nil)
	start, install := h.now, h.installer.run
	h.installer.run = func(request PatrolUpdateRequest) PatrolUpdateRun {
		if h.now.Sub(start) < time.Hour {
			return PatrolUpdateRun{State: PatrolUpdateSkipped, Summary: "The machine took too long to answer."}
		}
		return install(request)
	}
	for range 2 * 60 / 5 {
		h.sweep(5 * time.Minute)
	}
	if plan, _ := h.plans.Get("pihole"); plan.LastRun == nil || plan.LastRun.State != PatrolUpdateInstalled {
		t.Fatalf("last run = %+v", plan.LastRun)
	}
}

func TestPatrolFollowsAnUpdateThatOutlivesPulse(t *testing.T) {
	h := newUpdateHarness(t, nil)
	h.installer.run = func(request PatrolUpdateRequest) PatrolUpdateRun {
		if request.ActionID == "" {
			if err := request.Planned("action-1"); err != nil {
				t.Fatal(err)
			}
		}
		return PatrolUpdateRun{State: PatrolUpdateRunning}
	}
	h.sweep(0)
	// Past the end of the window: what started is still followed.
	h.sweep(2 * time.Hour)
	if len(h.installer.requests) != 2 || h.installer.requests[1].ActionID != "action-1" {
		t.Fatalf("requests = %+v", h.installer.requests)
	}
	plan, _ := h.plans.Get("pihole")
	if !plan.Stopped || plan.LastRun.State != PatrolUpdateFailed || !strings.Contains(plan.LastRun.Summary, "lost contact") {
		t.Fatalf("after losing it: %+v", plan)
	}
	if open := h.open(); len(open) != 1 || strings.Contains(open[0].Title, "did not finish") {
		t.Fatalf("the outcome is unknown: %+v", open)
	}
}

func TestPatrolStartsOverWhenPulseStoppedBeforePlanning(t *testing.T) {
	h := newUpdateHarness(t, nil)
	if err := h.plans.record("pihole", func(plan *PatrolUpdatePlan) {
		window, _ := plan.OpenWindow(h.now)
		plan.Progress = PatrolUpdateProgress{Window: window, Attempt: 1, RequestID: "lost", StartedAt: h.now}
	}); err != nil {
		t.Fatal(err)
	}
	h.sweep(0)
	if len(h.installer.requests) != 1 || h.installer.requests[0].ID == "lost" || h.installer.requests[0].ActionID != "" {
		t.Fatalf("requests = %+v", h.installer.requests)
	}
}

func TestPatrolWithdrawsPermissionWhenTheScheduleChanges(t *testing.T) {
	for name, change := range map[string]func(*updateHarness){
		"removed": func(h *updateHarness) { _ = h.patrol.DeleteUpdatePlan(context.Background(), "pihole") },
		"edited": func(h *updateHarness) {
			plan, _ := h.plans.Get("pihole")
			_, _ = h.patrol.SaveUpdatePlan(plan, h.now)
		},
	} {
		h := newUpdateHarness(t, nil)
		h.installer.run = func(request PatrolUpdateRequest) PatrolUpdateRun {
			if !request.Allowed(h.now) || request.Allowed(h.now.Add(3*time.Hour)) {
				t.Errorf("%s: permission does not follow the window", name)
			}
			change(h)
			if request.Allowed(h.now) {
				t.Errorf("%s: still allowed", name)
			}
			return PatrolUpdateRun{State: PatrolUpdateSkipped}
		}
		h.sweep(0)
	}
}

func TestPatrolUpdatePlansSurviveARestart(t *testing.T) {
	dir := t.TempDir()
	store, err := NewPatrolUpdatePlanStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Save(dailyUpdatePlan(), time.Now()); err != nil {
		t.Fatal(err)
	}
	reopened, err := NewPatrolUpdatePlanStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if plan, found := reopened.Get("pihole"); !found || plan.Schedule() != "every day between 03:00 and 05:00 (Europe/London)" {
		t.Fatalf("plan = %+v, %v", plan, found)
	}
}

func TestPatrolUpdatePlanMovesOnlyBetweenUpdates(t *testing.T) {
	store := NewInMemoryPatrolUpdatePlanStore()
	if _, err := store.Save(dailyUpdatePlan(), time.Now()); err != nil {
		t.Fatal(err)
	}
	running := func(id string) {
		if err := store.record("pihole", func(plan *PatrolUpdatePlan) { plan.Progress.ActionID = id }); err != nil {
			t.Fatal(err)
		}
	}
	running("request")
	if err := store.move("pihole", "pihole-2"); err != nil {
		t.Fatal(err)
	}
	if _, found := store.Get("pihole"); !found {
		t.Fatal("moved while an update was under way")
	}
	running("")
	if err := store.move("pihole", "pihole-2"); err != nil {
		t.Fatal(err)
	}
	if plan, found := store.Get("pihole-2"); !found || plan.ResourceID != "pihole-2" {
		t.Fatalf("plan = %+v, %v", plan, found)
	}
}

// The same window can hold an attempt from before the schedule was saved again.
// Its action is a finished record, so the next one needs an identity of its own.
func TestPatrolUpdateSavedAgainInItsWindowIsANewUpdate(t *testing.T) {
	h := newUpdateHarness(t, nil)
	h.installer.run = func(PatrolUpdateRequest) PatrolUpdateRun { return PatrolUpdateRun{State: PatrolUpdateSkipped} }
	plan := h.sweep(0)
	plan.EndMinute += 30
	if _, err := h.patrol.SaveUpdatePlan(plan, h.now); err != nil {
		t.Fatal(err)
	}
	h.sweep(time.Minute)
	if got := h.installer.requests; len(got) != 2 || got[0].ID == got[1].ID {
		t.Fatalf("requests = %+v", got)
	}
}

// Right after Pulse starts, no agent has reported what its machine allows.
func TestPatrolUpdatesWaitForAgentsAfterAStart(t *testing.T) {
	h := newUpdateHarness(t, func(plan *PatrolUpdatePlan) { plan.StartMinute, plan.EndMinute = 0, 24*60-1 })
	done := make(chan struct{}, 1)
	h.installer.run = func(PatrolUpdateRequest) PatrolUpdateRun {
		done <- struct{}{}
		return PatrolUpdateRun{State: PatrolUpdateInstalled}
	}
	h.patrol.SetUpdateInstaller(h.installer)
	now := time.Now()
	day := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.UTC)
	h.patrol.updatesFrom = day.Add(patrolUpdateSettle)
	h.patrol.startDueUpdates(context.Background(), day)
	if h.patrol.updatesRunning.Load() {
		t.Fatal("updates started before agents could report")
	}
	h.patrol.startDueUpdates(context.Background(), day.Add(patrolUpdateSettle))
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("updates did not start afterwards")
	}
}

func TestPatrolListsWhatItCouldKeepUpdated(t *testing.T) {
	h := newUpdateHarness(t, nil)
	h.patrol.SetUpdateInstaller(h.installer)
	planned := dailyUpdatePlan().ResourceID
	list := func() []PatrolUpdateSubject {
		t.Helper()
		subjects, err := h.patrol.UpdateSubjects(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return subjects
	}

	h.installer.subjects = []PatrolUpdateSubject{
		{ResourceID: "z", Name: "zeta"}, {ResourceID: planned, Name: "Beta"}, {ResourceID: "inside", Name: "alpha", Repeats: true},
	}
	if got := list(); len(got) != 2 || got[0].ResourceID != planned || got[0].Plan == nil || got[1].Plan != nil {
		t.Fatalf("listed %+v", got)
	}
	// A schedule on the agent inside a guest stays in sight.
	h.installer.subjects = []PatrolUpdateSubject{{ResourceID: planned, Name: "Beta", Repeats: true}}
	if got := list(); len(got) != 1 || got[0].Plan == nil {
		t.Fatalf("listed %+v", got)
	}
	// So does one for something that is gone, so that it can be removed.
	h.installer.subjects = nil
	if got := list(); len(got) != 1 || got[0].ResourceID != planned || got[0].Name != "" {
		t.Fatalf("listed %+v", got)
	}
}

func TestPatrolWritesDownWhatItInstalledAndWhyItDidNot(t *testing.T) {
	h := newUpdateHarness(t, nil)
	h.installer.status = PatrolUpdateStatus{Gap: "The node did not answer."}
	h.sweep(0)
	h.sweep(patrolUpdateRetryAfter + time.Second)
	if entries := h.patrol.Log(); len(entries) != 1 || entries[0].Kind != PatrolLogSkipped || entries[0].Summary != "Patrol could not update it. The node did not answer." {
		t.Fatalf("the same reason in one window belongs in the log once: %+v", entries)
	}
	h.installer.status = PatrolUpdateStatus{Waiting: 4, Packages: []string{"bash 5.2", "openssl 3.0", "curl 8.5", "sudo 1.9"}}
	const says = "Installed 4 updates: bash, openssl, curl and 1 more."
	if plan := h.sweep(patrolUpdateRetryAfter + time.Second); plan.LastRun.Summary != says {
		t.Fatalf("last run: %+v", plan.LastRun)
	}
	if entries := h.patrol.Log(); len(entries) != 2 || entries[0].Kind != PatrolLogUpdated || entries[0].Summary != says {
		t.Fatalf("log: %+v", entries)
	}
	for says, status := range map[string]PatrolUpdateStatus{
		"":                                      {Waiting: 1},
		"Installed 1 update: bash.":             {Waiting: 1, Packages: []string{"bash"}},
		"Installed 2 updates: bash and curl.":   {Waiting: 2, Packages: []string{"bash", "curl"}},
		"Installed 9 updates: bash and 8 more.": {Waiting: 9, Packages: []string{"bash"}},
	} {
		if got := status.installedSentence(); got != says {
			t.Errorf("got %q, want %q", got, says)
		}
	}
}

func TestPatrolIgnoresACountFromBeforeItsUpdate(t *testing.T) {
	h := newUpdateHarness(t, nil)
	h.installer.status = PatrolUpdateStatus{Waiting: 3, Packages: []string{"a", "b", "c"}, CheckedAt: h.now.Add(-time.Minute)}
	plan := h.sweep(0)
	if plan.LastRun.State != PatrolUpdateInstalled {
		t.Fatalf("last run: %+v", plan.LastRun)
	}
	h.patrol.SetUpdateInstaller(h.installer)
	if status, _ := h.patrol.UpdateStatus(context.Background(), "pihole"); status.Waiting != 0 {
		t.Fatalf("still counts what was installed: %+v", status)
	}
	h.sweep(24 * time.Hour)
	if len(h.installer.requests) != 1 {
		t.Fatal("acted on a count from before the last update")
	}
	h.installer.status.CheckedAt = h.now
	if h.sweep(patrolUpdateRecheck + time.Second); len(h.installer.requests) != 2 {
		t.Fatal("did not install what came after")
	}
}

func TestPatrolRoundDoesNotTrustAZeroAfterAFailedRefresh(t *testing.T) {
	h := newRoundHarness(t, roundContainer())
	updates := h.resources[0].Proxmox.PackageUpdates
	updates.PendingCount, updates.Packages, updates.APTRefreshMarkerAt = 0, nil, h.now
	store := NewInMemoryPatrolUpdatePlanStore()
	if _, err := store.Save(dailyUpdatePlan(), h.now); err != nil {
		t.Fatal(err)
	}
	installer := &fakeUpdateInstaller{
		subjects: []PatrolUpdateSubject{{ResourceID: "pihole", Status: PatrolUpdateStatus{CanCheck: true}}},
	}
	h.patrol.SetUpdatePlanStore(store)
	h.patrol.SetUpdateInstaller(installer)
	h.patrol.updatesFrom = h.now
	look := func(state PatrolUpdateState) PatrolRoundCheck {
		if err := store.record("pihole", func(plan *PatrolUpdatePlan) {
			plan.Progress = PatrolUpdateProgress{Looking: true, Checked: state == PatrolUpdateChecked}
			plan.LastRun = &PatrolUpdateRun{At: h.now, State: state}
		}); err != nil {
			t.Fatal(err)
		}
		h.round(time.Minute)
		return h.check("pihole", PatrolRoundSecurity)
	}
	if check := look(PatrolUpdateSkipped); check.State != PatrolRoundUnknown || !strings.Contains(check.Summary, "can't tell") {
		t.Errorf("failed refresh: %+v", check)
	}
	if check := h.check("pihole", PatrolRoundUpdates); check.State != PatrolRoundUnknown || !strings.Contains(check.Summary, "couldn't check") {
		t.Errorf("schedule after a failed refresh: %+v", check)
	}
	if check := look(PatrolUpdateChecked); check.State != PatrolRoundOK || check.Summary != "No updates waiting." {
		t.Errorf("after successful retry: %+v", check)
	}
	if check := h.check("pihole", PatrolRoundUpdates); check.State != PatrolRoundOK {
		t.Errorf("schedule after a successful retry: %+v", check)
	}
	// The agent can't say when a container's lists were fetched. Patrol can, if
	// it was the one to do it.
	updates.APTRefreshMarkerAt = time.Time{}
	installer.subjects[0].Status.LocalLists = true
	for state, known := range map[PatrolUpdateState]bool{PatrolUpdateChecked: true, PatrolUpdateInstalled: true, PatrolUpdateSkipped: false} {
		check := look(state)
		subjects, err := h.patrol.UpdateSubjects(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if (check.Summary == "No updates waiting.") != known || subjects[0].Status.LocalLists == known {
			t.Errorf("%s: %+v, local lists %t", state, check, subjects[0].Status.LocalLists)
		}
	}
}

func TestPatrolRoundSaysWhenAScheduleCannotRun(t *testing.T) {
	container := roundContainer()
	rounds := newRoundHarness(t, container)
	store := NewInMemoryPatrolUpdatePlanStore()
	installer := &fakeUpdateInstaller{}
	rounds.patrol.SetUpdatePlanStore(store)
	rounds.patrol.SetUpdateInstaller(installer)
	rounds.patrol.updatesFrom = rounds.now
	if _, err := store.Save(dailyUpdatePlan(), rounds.now); err != nil {
		t.Fatal(err)
	}
	look := func(status PatrolUpdateStatus) PatrolRoundCheck {
		installer.subjects = []PatrolUpdateSubject{{ResourceID: "pihole", Status: status}}
		rounds.round(time.Minute)
		return rounds.check("pihole", PatrolRoundUpdates)
	}
	if check := look(PatrolUpdateStatus{Waiting: 2}); check.State != PatrolRoundOK || check.Summary != "Patrol keeps it updated." {
		t.Fatalf("a schedule that works: %+v", check)
	}
	if check := rounds.check("pihole", PatrolRoundSecurity); check.State != PatrolRoundOK {
		t.Fatalf("security updates that Patrol installs are taken care of: %+v", check)
	}
	if check := look(PatrolUpdateStatus{Gap: "Commands are off.", Fix: PatrolUpdateFixCommands}); check.State != PatrolRoundAttention || !strings.HasSuffix(check.Summary, "Commands are off.") {
		t.Fatalf("a schedule that needs setup: %+v", check)
	}
	if err := store.record("pihole", func(plan *PatrolUpdatePlan) {
		plan.Held = &PatrolUpdateHeld{Since: rounds.now, Summary: "No recent backup."}
	}); err != nil {
		t.Fatal(err)
	}
	if check := look(PatrolUpdateStatus{Waiting: 2}); check.State != PatrolRoundAttention || check.Summary != "No recent backup." {
		t.Fatalf("a window that passed without an update: %+v", check)
	}
	// Somebody else installed them.
	if check := look(PatrolUpdateStatus{}); check.State != PatrolRoundOK {
		t.Fatalf("nothing left to install: %+v", check)
	}
}

func TestPatrolRoundDoesNotCountWhatItJustInstalled(t *testing.T) {
	rounds := newRoundHarness(t, roundContainer())
	store := NewInMemoryPatrolUpdatePlanStore()
	installer := &fakeUpdateInstaller{}
	rounds.patrol.SetUpdatePlanStore(store)
	rounds.patrol.SetUpdateInstaller(installer)
	rounds.patrol.updatesFrom = rounds.now
	if _, err := store.Save(dailyUpdatePlan(), rounds.now); err != nil {
		t.Fatal(err)
	}
	if err := store.record("pihole", func(plan *PatrolUpdatePlan) {
		plan.LastRun = &PatrolUpdateRun{At: rounds.now, State: PatrolUpdateInstalled, Summary: "Installed 2 updates."}
	}); err != nil {
		t.Fatal(err)
	}
	reported := func(at time.Time) {
		installer.subjects = []PatrolUpdateSubject{{ResourceID: "pihole", Status: PatrolUpdateStatus{Waiting: 2, CheckedAt: at}}}
	}
	reported(rounds.now.Add(-time.Minute))
	round := rounds.round(20 * time.Second)
	if check := rounds.check("pihole", PatrolRoundSecurity); check.State != PatrolRoundOK || strings.Contains(check.Summary, "waiting.") {
		t.Fatalf("before the machine reported: %+v", check)
	}
	if wait := round.NextAt.Sub(rounds.now); wait != patrolRoundSettling {
		t.Fatalf("looks again after %s", wait)
	}
	reported(rounds.now)
	rounds.round(time.Minute)
	if check := rounds.check("pihole", PatrolRoundSecurity); !strings.Contains(check.Summary, "1 security update waiting.") {
		t.Fatalf("what is still there after the report: %+v", check)
	}
}

func TestPatrolLooksAsSoonAsItHasInstalled(t *testing.T) {
	for _, state := range []PatrolUpdateState{PatrolUpdateInstalled, PatrolUpdateFailed} {
		h := newUpdateHarness(t, nil)
		h.installer.run = func(PatrolUpdateRequest) PatrolUpdateRun { return PatrolUpdateRun{State: state} }
		before := time.Now()
		h.sweep(0)
		if round := h.patrol.LatestRound(); round == nil || round.CompletedAt.Before(before) {
			t.Fatalf("%s: the last round is from before it: %+v", state, round)
		}
	}
}

func TestPatrolKeepsWhatItInstalledWhenItOnlyLooksAgain(t *testing.T) {
	h := newUpdateHarness(t, nil)
	h.installer.status.Packages = []string{"a", "b", "c"}
	h.sweep(0)
	h.installer.status = PatrolUpdateStatus{CanCheck: true}
	h.installer.run = func(PatrolUpdateRequest) PatrolUpdateRun {
		return PatrolUpdateRun{State: PatrolUpdateChecked, Summary: "Looked for new updates."}
	}
	if plan := h.sweep(24 * time.Hour); len(h.installer.requests) != 2 || !strings.HasPrefix(plan.LastRun.Summary, "Installed 3 updates: a, b and c.") || !plan.Progress.Checked {
		t.Fatalf("after looking again: %+v, %+v", plan.LastRun, plan.Progress)
	}
}

func TestPatrolLogSaysASkippedUpdateOnce(t *testing.T) {
	rounds := newPatrolRounds()
	now := time.Now()
	look := func(summary string) int {
		looked := &PatrolRoundResource{ResourceID: "pihole", Checks: []PatrolRoundCheck{{ID: PatrolRoundUpdates, State: PatrolRoundAttention, Summary: summary}}}
		rounds.follow(looked, nil, false, now)
		return len(rounds.log)
	}
	rounds.write(PatrolLogEntry{At: now, Kind: PatrolLogSkipped, ResourceID: "pihole", Summary: "No recent backup."})
	if entries := look("No recent backup."); entries != 1 {
		t.Fatalf("%d entries for one skipped update", entries)
	}
	if entries := look("Commands are off."); entries != 2 {
		t.Fatalf("%d entries, and the new problem is missing", entries)
	}
}

func TestPatrolLooksAgainSoonAfterAScheduleChanged(t *testing.T) {
	h := newUpdateHarness(t, nil)
	h.patrol.rounds.nextAt = h.now.Add(time.Hour)
	if err := h.patrol.DeleteUpdatePlan(context.Background(), "pihole"); err != nil {
		t.Fatal(err)
	}
	if !h.patrol.rounds.nextAt.IsZero() {
		t.Fatal("the last round still speaks of the schedule")
	}
}

func TestPatrolGivesARestartingAgentAMoment(t *testing.T) {
	h := newUpdateHarness(t, nil)
	waiting := h.installer.status
	h.installer.status = PatrolUpdateStatus{Gap: "The Pulse agent has not reported its updates yet."}
	if plan := h.sweep(0); plan.LastRun != nil {
		t.Fatalf("written down at once: %+v", plan.LastRun)
	}
	h.installer.status = waiting
	if plan := h.sweep(patrolUpdateRecheck + time.Second); plan.LastRun == nil || plan.LastRun.State != PatrolUpdateInstalled {
		t.Fatalf("once the agent is back: %+v", plan.LastRun)
	}
	h = newUpdateHarness(t, nil)
	h.installer.status = PatrolUpdateStatus{Gap: "No information."}
	h.sweep(0)
	if plan := h.sweep(patrolUpdateGapGrace + time.Second); plan.LastRun == nil || plan.LastRun.State != PatrolUpdateSkipped {
		t.Fatalf("still nothing: %+v", plan.LastRun)
	}
}

func TestPatrolSaysThatItIsInstalling(t *testing.T) {
	h := newUpdateHarness(t, nil)
	h.patrol.SetUpdateInstaller(h.installer)
	install := h.installer.run
	during := PatrolUpdateStatus{}
	h.installer.run = func(request PatrolUpdateRequest) PatrolUpdateRun {
		run := install(request)
		during, _ = h.patrol.UpdateStatus(context.Background(), "pihole")
		return run
	}
	h.sweep(0)
	after, _ := h.patrol.UpdateStatus(context.Background(), "pihole")
	if !during.Installing || after.Installing {
		t.Fatalf("installing: %v while it runs, %v after", during.Installing, after.Installing)
	}
}

func TestPatrolDoesNotVouchForWhatItCannotSee(t *testing.T) {
	plan := dailyUpdatePlan()
	state, summary := plan.keptUp(PatrolUpdateStatus{Gap: "Its package manager reports a problem."}, time.Now())
	if state != PatrolRoundUnknown || !strings.Contains(summary, "package manager") {
		t.Fatalf("%s: %s", state, summary)
	}
}

func TestPatrolWaitsForARefusalThatPasses(t *testing.T) {
	h := newUpdateHarness(t, nil)
	h.installer.status = PatrolUpdateStatus{Waiting: 3, Blocked: "The Pulse agent on this machine is not connected.", Passing: true}
	if plan := h.sweep(0); plan.LastRun != nil {
		t.Fatalf("written down at once: %+v", plan.LastRun)
	}
	if plan := h.sweep(patrolUpdateGapGrace + time.Second); plan.LastRun == nil || plan.LastRun.State != PatrolUpdateSkipped {
		t.Fatalf("still away: %+v", plan.LastRun)
	}
	h.installer.status = PatrolUpdateStatus{Waiting: 3}
	if plan := h.sweep(patrolUpdateRetryAfter + time.Second); plan.LastRun.State != PatrolUpdateInstalled {
		t.Fatalf("back again: %+v", plan.LastRun)
	}
}

func TestPatrolUpdateIsDueWhileItsWindowIsOpen(t *testing.T) {
	plan := dailyUpdatePlan()
	open := time.Date(2026, 12, 1, 3, 30, 0, 0, time.UTC)
	if !plan.due(open) || plan.due(open.Add(-time.Hour)) {
		t.Fatal("due must follow the window")
	}
	window, _ := plan.OpenWindow(open)
	plan.Progress = PatrolUpdateProgress{Window: window, Done: true}
	if plan.due(open) || !plan.due(open.Add(24*time.Hour)) {
		t.Fatal("done covers one window")
	}
	plan.Stopped = true
	if plan.due(open.Add(24 * time.Hour)) {
		t.Fatal("a stopped schedule is not due")
	}
}

// What Patrol looked at before Pulse stopped says nothing about now, such as
// whether the backup is still recent enough.
func TestPatrolLooksAgainBeforeItStartsWhatPulseOnlyPlanned(t *testing.T) {
	h := newUpdateHarness(t, nil)
	if err := h.plans.record("pihole", func(plan *PatrolUpdatePlan) {
		window, _ := plan.OpenWindow(h.now)
		plan.Progress = PatrolUpdateProgress{Window: window, Attempt: 1, RequestID: "planned", ActionID: "action-1", StartedAt: h.now}
	}); err != nil {
		t.Fatal(err)
	}
	h.installer.run = func(request PatrolUpdateRequest) PatrolUpdateRun {
		if allowed := request.Allowed(h.now); allowed != (request.ActionID == "") {
			t.Errorf("request %+v allowed: %t", request, allowed)
		}
		return PatrolUpdateRun{State: PatrolUpdateSkipped}
	}
	h.sweep(3 * time.Minute)
	h.sweep(patrolUpdateRetryAfter + time.Minute)
	if len(h.installer.requests) != 2 || h.installer.requests[0].ActionID != "action-1" || h.installer.requests[1].ActionID != "" {
		t.Fatalf("requests = %+v", h.installer.requests)
	}
}
