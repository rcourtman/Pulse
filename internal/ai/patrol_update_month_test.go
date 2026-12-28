package ai

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// updateMonth is a home lab whose owner chose everything once and then left
// Patrol alone.
type updateMonth struct {
	t         *testing.T
	now       time.Time
	patrol    *PatrolService
	plans     *PatrolUpdatePlanStore
	installed map[string]int
	notified  []*Finding
	machines  []string
	waiting   func(id string, now time.Time) []string
	backup    func(id string, now time.Time) time.Time
	fails     func(id string, now time.Time) bool
	done      map[string][]string
	order     []string
}

func (m *updateMonth) UpdateStatus(_ context.Context, id string) PatrolUpdateStatus {
	var packages []string
	for _, pkg := range m.waiting(id, m.now) {
		if !slices.Contains(m.done[id], pkg) {
			packages = append(packages, pkg)
		}
	}
	return PatrolUpdateStatus{ResourceID: id, Guest: true, LastBackup: m.backup(id, m.now), Waiting: len(packages), Packages: packages, CheckedAt: m.now}
}

func (m *updateMonth) UpdateSubjects(ctx context.Context) ([]PatrolUpdateSubject, error) {
	var subjects []PatrolUpdateSubject
	for _, id := range m.machines {
		subjects = append(subjects, PatrolUpdateSubject{ResourceID: id, Name: id, Status: m.UpdateStatus(ctx, id)})
	}
	return subjects, nil
}

func (m *updateMonth) InstallUpdates(ctx context.Context, plan PatrolUpdatePlan, request PatrolUpdateRequest) PatrolUpdateRun {
	id := plan.ResourceID
	if err := request.Planned("action-" + id); err != nil {
		m.t.Fatal(err)
	}
	if m.fails(id, m.now) {
		return PatrolUpdateRun{State: PatrolUpdateFailed, Summary: "Installing the updates failed partway."}
	}
	m.done[id] = append(m.done[id], m.UpdateStatus(ctx, id).Packages...)
	m.installed[id]++
	m.order = append(m.order, id)
	return PatrolUpdateRun{State: PatrolUpdateInstalled, Summary: "Updates installed."}
}

func newUpdateMonth(t *testing.T, machines int) *updateMonth {
	m := &updateMonth{
		t: t, now: time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC), plans: NewInMemoryPatrolUpdatePlanStore(),
		installed: map[string]int{}, done: map[string][]string{},
		// Everything gets the same updates every third day.
		waiting: func(_ string, now time.Time) []string {
			return []string{fmt.Sprintf("openssl %d", now.YearDay()/3)}
		},
		backup: func(_ string, now time.Time) time.Time {
			return time.Date(now.Year(), now.Month(), now.Day()-1, 22, 0, 0, 0, time.UTC)
		},
		fails: func(string, time.Time) bool { return false },
	}
	for i := range machines {
		m.machines = append(m.machines, fmt.Sprintf("guest-%02d", i+1))
	}
	m.patrol = NewPatrolService(nil, nil)
	m.patrol.SetBackupPostures(recentGuestBackups(&m.now))
	m.patrol.SetFindingNotifyCallback(func(f *Finding) { m.notified = append(m.notified, f) })
	m.patrol.SetUnifiedResourceProvider(&mockUnifiedResourceProvider{getAllFunc: func() []unifiedresources.Resource {
		var all []unifiedresources.Resource
		for _, id := range m.machines {
			all = append(all, unifiedresources.Resource{
				ID: id, Name: id, Type: unifiedresources.ResourceTypeSystemContainer, Status: unifiedresources.StatusOnline, LastSeen: m.now,
				Proxmox: &unifiedresources.ProxmoxData{LastBackup: m.backup(id, m.now)},
			})
		}
		return all
	}})
	m.patrol.SetUpdatePlanStore(m.plans)
	m.patrol.SetUpdateInstaller(m)
	for _, id := range m.machines {
		plan := dailyUpdatePlan()
		plan.ResourceID, plan.BackupDays = id, 7
		if _, err := m.patrol.SaveUpdatePlan(plan, m.now); err != nil {
			t.Fatal(err)
		}
	}
	return m
}

// days lets Patrol's clock run: it looks after updates each minute and makes a
// round every five.
func (m *updateMonth) days(count int) {
	for end := m.now.AddDate(0, 0, count); m.now.Before(end); m.now = m.now.Add(time.Minute) {
		if hour := m.now.Hour(); hour >= 3 && hour < 6 {
			m.patrol.installDueUpdates(context.Background(), m.plans, m, m.now)
		}
		if m.now.Minute()%5 == 0 {
			m.patrol.makeRound(m.now)
		}
	}
}

// said is what the log holds about one machine, in words.
func (m *updateMonth) said(id string) []string {
	var lines []string
	for _, entry := range m.patrol.Log() {
		if entry.ResourceID == id {
			lines = append(lines, entry.At.Format("02 15:04 ")+string(entry.Kind)+": "+strings.TrimSpace(entry.Summary))
		}
	}
	return lines
}

// What goes on for a month is said once. Somebody who comes back to a page full
// of the same line learns to ignore the page.
func TestPatrolStaysQuietForAMonth(t *testing.T) {
	m := newUpdateMonth(t, 20)
	good := m.backup
	m.backup = func(id string, now time.Time) time.Time {
		switch id {
		case "guest-05":
			return time.Time{}
		case "guest-06":
			return time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
		}
		return good(id, now)
	}
	m.fails = func(id string, now time.Time) bool { return id == "guest-09" && now.Day() > 12 }
	m.days(30)

	if lines := m.said("guest-05"); len(lines) != 1 || !strings.Contains(lines[0], "has not seen a backup") {
		t.Errorf("a guest without a backup: %q", lines)
	}
	skipped := 0
	for _, line := range m.said("guest-06") {
		if strings.Contains(line, "skipped") {
			skipped++
		}
	}
	if skipped != 1 {
		t.Errorf("a backup that only gets older was reported %d times", skipped)
	}
	if lines := m.said("guest-09"); !strings.Contains(lines[0], "failed") {
		t.Errorf("the failed one: %q", lines)
	}
	// The others missed at most what went wrong on guest-09, which depends on
	// whose turn came first, and each update was said once.
	for _, id := range []string{"guest-10", "guest-20"} {
		if m.installed[id] < 10 || m.installed[id] > 11 || len(m.said(id)) != m.installed[id] {
			t.Errorf("%s was updated %d times: %q", id, m.installed[id], m.said(id))
		}
	}
	if len(m.notified) != 1 || m.notified[0].ResourceID != "guest-09" {
		t.Errorf("sent %d messages", len(m.notified))
	}
	var need []string
	for _, looked := range m.patrol.LatestRound().Resources {
		for _, check := range looked.Checks {
			if check.State == PatrolRoundAttention && check.ID == PatrolRoundUpdates {
				need = append(need, looked.ResourceID)
			}
		}
	}
	if !slices.Equal(need, []string{"guest-05", "guest-06"}) {
		t.Errorf("needs somebody: %v", need)
	}
}

func TestPatrolKeepsSayingWhatHoldsAScheduleDuringItsHours(t *testing.T) {
	m := newUpdateMonth(t, 1)
	m.backup = func(string, time.Time) time.Time { return time.Time{} }
	m.now = time.Date(2030, 1, 2, 2, 0, 0, 0, time.UTC)
	state := func() PatrolRoundState {
		for _, check := range m.patrol.LatestRound().Resources[0].Checks {
			if check.ID == PatrolRoundUpdates {
				return check.State
			}
		}
		return ""
	}
	m.days(1)
	m.now = time.Date(2030, 1, 3, 4, 0, 0, 0, time.UTC)
	m.patrol.installDueUpdates(context.Background(), m.plans, m, m.now)
	m.patrol.makeRound(m.now)
	if state() != PatrolRoundAttention {
		t.Fatalf("an old problem is gone while Patrol tries again: %s", state())
	}
	m.backup = func(_ string, now time.Time) time.Time { return now.Add(-time.Hour) }
	m.now = m.now.Add(patrolUpdateRetryAfter + time.Minute)
	m.patrol.installDueUpdates(context.Background(), m.plans, m, m.now)
	m.patrol.makeRound(m.now)
	if plan, _ := m.plans.Get("guest-01"); plan.Held != nil || state() != PatrolRoundOK {
		t.Fatalf("after a backup: %+v, %s", plan.Held, state())
	}
}

func TestPatrolUpdatesTheChosenMachineFirst(t *testing.T) {
	choose := func(m *updateMonth, id string) {
		t.Helper()
		plan, _ := m.plans.Get(id)
		plan.First = true
		if _, err := m.patrol.SaveUpdatePlan(plan, m.now); err != nil {
			t.Fatal(err)
		}
	}
	m := newUpdateMonth(t, 3)
	choose(m, "guest-02")
	choose(m, "guest-03")
	if plan, _ := m.plans.Get("guest-02"); plan.First {
		t.Fatal("two machines go first")
	}
	m.days(10)
	for i := 0; i < len(m.order); i += 3 {
		if m.order[i] != "guest-03" {
			t.Fatalf("order = %v", m.order)
		}
	}
	if len(m.order) < 9 {
		t.Fatalf("only %d updates", len(m.order))
	}

	// One that can't be updated keeps nobody waiting.
	m = newUpdateMonth(t, 3)
	choose(m, "guest-03")
	m.backup = func(id string, now time.Time) time.Time {
		if id == "guest-03" {
			return time.Time{}
		}
		return now.Add(-time.Hour)
	}
	m.days(4)
	if m.installed["guest-01"] == 0 || m.installed["guest-02"] == 0 || m.installed["guest-03"] != 0 {
		t.Fatalf("installed = %v", m.installed)
	}
}

func TestPatrolWaitsWhileTheFirstMachineLooksForUpdates(t *testing.T) {
	m := newUpdateMonth(t, 2)
	now := time.Date(2030, 1, 2, 3, 1, 0, 0, time.UTC)
	first, _ := m.plans.Get("guest-02")
	first.First = true
	if _, err := m.plans.Save(first, m.now); err != nil {
		t.Fatal(err)
	}
	look := &fakeUpdateInstaller{status: PatrolUpdateStatus{CanCheck: true}}
	other, _ := m.plans.Get("guest-01")
	waits := func(plan PatrolUpdatePlan) bool {
		return m.patrol.waitsForFirst(context.Background(), m.plans, look, plan, []string{"openssl 3"}, now)
	}
	if !waits(other) {
		t.Fatal("didn't wait for what the first one finds")
	}
	asked := other
	asked.Asked = &PatrolUpdateAsk{At: now}
	if waits(asked) {
		t.Fatal("somebody asked for this one alone")
	}
	look.status = PatrolUpdateStatus{Waiting: 1, Packages: []string{"curl 8"}}
	if waits(other) {
		t.Fatal("waited for a machine that gets other updates")
	}
	look.status = PatrolUpdateStatus{Waiting: 1, Packages: []string{"openssl 3"}, Gap: "It is off."}
	if waits(other) {
		t.Fatal("waited for a machine that is off")
	}
}
