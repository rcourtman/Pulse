package ai

import (
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

type noticeAlerts struct {
	PatrolAlerts
	paused bool
}

func (a *noticeAlerts) SendsNotifications() bool { return !a.paused }
func (a *noticeAlerts) ToldAbout(string) bool    { return false }

type noticeRig struct {
	t      *testing.T
	ps     *PatrolService
	alerts *noticeAlerts
	window *ResourceOperatorStateMaintenanceWindow
	sent   []string
}

func newNoticeRig(t *testing.T) *noticeRig {
	rig := &noticeRig{t: t, ps: NewPatrolService(nil, nil), alerts: &noticeAlerts{}}
	rig.ps.SetAlerts(rig.alerts)
	rig.ps.SetFindingNotifyCallback(func(f *Finding) { rig.sent = append(rig.sent, string(f.Severity)) })
	rig.ps.SetFindingResolvedCallback(func(*Finding) { rig.sent = append(rig.sent, "resolved") })
	rig.ps.findings.SetResourceOperatorStateProvider(ResourceOperatorStateProviderFunc(func(string, time.Time) (ResourceOperatorStateProjection, bool) {
		return ResourceOperatorStateProjection{MaintenanceWindow: rig.window}, rig.window != nil
	}))
	return rig
}

func (r *noticeRig) report(severity FindingSeverity) {
	r.ps.recordFinding(&Finding{ID: "f1", Severity: severity, Category: FindingCategoryPerformance, ResourceID: "vm-101", ResourceName: "web", Title: "web is slow"})
	r.ps.sendOwedNotices(time.Now())
}

func (r *noticeRig) resolve(reason string) {
	r.t.Helper()
	if !r.ps.findings.ResolveWithReason("f1", reason) {
		r.t.Fatal("the finding did not resolve")
	}
	r.ps.sendOwedNotices(time.Now())
}

func (r *noticeRig) wantSent(what string, want ...string) {
	r.t.Helper()
	if got := strings.Join(r.sent, " "); got != strings.Join(want, " ") {
		r.t.Fatalf("%s: people got %q, want %q", what, got, strings.Join(want, " "))
	}
}

func TestFindingThatTurnsCriticalIsAnnouncedOnce(t *testing.T) {
	r := newNoticeRig(t)
	r.report(FindingSeverityInfo)
	r.wantSent("info")
	for range 2 {
		r.report(FindingSeverityWarning)
	}
	r.wantSent("warning", "warning")
	for _, severity := range []FindingSeverity{FindingSeverityCritical, FindingSeverityWarning, FindingSeverityCritical} {
		r.report(severity)
	}
	r.wantSent("critical, and back and forth", "warning", "critical")
}

// The model can fold what it reports into an open finding with another key.
func TestFindingThatTurnsCriticalUnderAnotherKeyIsAnnounced(t *testing.T) {
	r := newNoticeRig(t)
	r.report(FindingSeverityWarning)
	r.ps.recordFinding(&Finding{ID: "f2", Severity: FindingSeverityCritical, Category: FindingCategoryPerformance, ResourceID: "vm-101", ResourceName: "web", Title: "web is slow"})
	if r.ps.findings.Get("f2") != nil {
		t.Fatal("the report was not merged, so this proves nothing")
	}
	r.wantSent("merged", "warning", "critical")
}

func TestResolvedFindingIsAnnouncedAndItsReturnIsNew(t *testing.T) {
	r := newNoticeRig(t)
	r.report(FindingSeverityWarning)
	r.resolve(clearedAlertResolveReason)
	r.wantSent("resolved", "warning", "resolved")
	r.ps.sendOwedNotices(time.Now())
	r.report(FindingSeverityWarning)
	r.wantSent("came back", "warning", "resolved", "warning")
}

// The model doesn't mention everything in every run. What one run leaves out
// and the next reports again must not send anything.
func TestFindingThatFlickersBetweenRunsSendsNothing(t *testing.T) {
	r := newNoticeRig(t)
	r.report(FindingSeverityWarning)
	r.resolve(staleFindingResolveReason)
	r.report(FindingSeverityWarning)
	r.resolve(staleFindingResolveReason)
	r.wantSent("one run without it", "warning")

	r.ps.runHistoryStore.Add(PatrolRunRecord{ID: "scoped", Type: "scoped", StartedAt: time.Now()})
	r.ps.runHistoryStore.Add(PatrolRunRecord{ID: "failed", Type: "patrol", StartedAt: time.Now(), ErrorCount: 1})
	r.ps.sendOwedNotices(time.Now())
	r.wantSent("runs that say nothing about it", "warning")

	r.ps.runHistoryStore.Add(PatrolRunRecord{ID: "full", Type: "patrol", StartedAt: time.Now()})
	r.ps.sendOwedNotices(time.Now())
	r.wantSent("two runs without it", "warning", "resolved")
}

func TestFlappingFindingIsAnnouncedOnceUntilItRests(t *testing.T) {
	r := newNoticeRig(t)
	r.ps.findings.SetStormThrottler(newFindingStormThrottler())
	for range 6 {
		r.report(FindingSeverityWarning)
		r.resolve(clearedAlertResolveReason)
	}
	if r.ps.findings.Get("f1").Flapping == nil {
		t.Fatal("the finding is not flapping, so this proves nothing")
	}
	sent := len(r.sent)
	r.report(FindingSeverityWarning)
	r.resolve(clearedAlertResolveReason)
	if len(r.sent) != sent || sent > 5 {
		t.Fatalf("a flapping finding sent %v", r.sent)
	}
	if removed := r.ps.findings.Cleanup(0); removed != 0 {
		t.Fatal("the finding was removed before its last message")
	}
	r.ps.sendOwedNotices(time.Now().Add(findingFlapWindow))
	if len(r.sent) != sent+1 || r.sent[sent] != "resolved" {
		t.Fatalf("after a day of rest people got %v", r.sent)
	}
}

func TestFindingIsSentWhenMaintenanceEnds(t *testing.T) {
	r := newNoticeRig(t)
	r.window = &ResourceOperatorStateMaintenanceWindow{EndAt: time.Now().Add(time.Hour)}
	r.report(FindingSeverityWarning)
	r.report(FindingSeverityCritical)
	r.wantSent("in maintenance")
	r.window = nil
	r.report(FindingSeverityCritical)
	r.wantSent("after maintenance", "critical")

	r.window = &ResourceOperatorStateMaintenanceWindow{EndAt: time.Now().Add(time.Hour)}
	r.resolve(clearedAlertResolveReason)
	r.wantSent("resolved in maintenance", "critical")
	r.window = nil
	r.ps.sendOwedNotices(time.Now())
	r.wantSent("maintenance over", "critical", "resolved")
}

func TestFindingRaisedWhilePausedIsSentAfterwards(t *testing.T) {
	r := newNoticeRig(t)
	r.alerts.paused = true
	r.report(FindingSeverityWarning)
	r.wantSent("paused")

	// What people never heard about needs no resolved message either.
	r.resolve(clearedAlertResolveReason)
	r.report(FindingSeverityWarning)
	r.alerts.paused = false
	r.ps.sendOwedNotices(time.Now())
	r.ps.sendOwedNotices(time.Now())
	r.wantSent("turned on", "warning")

	r.alerts.paused = true
	r.resolve(clearedAlertResolveReason)
	r.wantSent("resolved while paused", "warning")
	r.alerts.paused = false
	r.ps.sendOwedNotices(time.Now())
	r.wantSent("turned on again", "warning", "resolved")
}

func TestFindingNoticesSurviveARestart(t *testing.T) {
	r := newNoticeRig(t)
	persistence := NewFindingsPersistenceAdapter(config.NewConfigPersistence(t.TempDir()))
	if err := r.ps.findings.SetPersistence(persistence); err != nil {
		t.Fatal(err)
	}
	r.report(FindingSeverityWarning)
	r.resolve(staleFindingResolveReason)
	if err := r.ps.findings.ForceSave(); err != nil {
		t.Fatal(err)
	}
	again := newNoticeRig(t)
	if err := again.ps.findings.SetPersistence(persistence); err != nil {
		t.Fatal(err)
	}
	if got, want := again.ps.findings.Get("f1").Notice, r.ps.findings.Get("f1").Notice; got.Severity != want.Severity || got.Owed != noticeOwedResolved || !got.At.Equal(want.At) {
		t.Fatalf("after a restart the notice is %+v, want %+v", got, want)
	}
	again.ps.sendOwedNotices(time.Now().Add(findingFlapWindow))
	again.wantSent("a day later", "resolved")
}

// The rise to critical could not be sent, but people still know the warning.
func TestResolvedAfterAnUnsentRiseIsStillSent(t *testing.T) {
	for name, hold := range map[string]func(*noticeRig, bool){
		"notifications off": func(r *noticeRig, on bool) { r.alerts.paused = on },
		"maintenance": func(r *noticeRig, on bool) {
			r.window = nil
			if on {
				r.window = &ResourceOperatorStateMaintenanceWindow{EndAt: time.Now().Add(time.Hour)}
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newNoticeRig(t)
			r.report(FindingSeverityWarning)
			hold(r, true)
			r.report(FindingSeverityCritical)
			r.resolve(clearedAlertResolveReason)
			hold(r, false)
			r.ps.sendOwedNotices(time.Now())
			r.wantSent("afterwards", "warning", "resolved")
		})
	}
}

// A stopped service is not its machine being offline.
func TestFindingAboutAPartDoesNotSilenceItsMachine(t *testing.T) {
	now := time.Now()
	snapshot := models.StateSnapshot{Nodes: []models.Node{{ID: "pve-n1", Name: "n1", Instance: "pve", Status: "online", LastSeen: now}}}
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(snapshot)
	for title, alert := range map[string]*alerts.Alert{
		"pve-ha-lrm stopped on n1":     {ID: "a", ResourceID: "pve-n1", Type: "connectivity", Level: alerts.AlertLevelCritical},
		"Disk /mnt/backup is 91% full": {ID: "a", ResourceID: "pve-n1", Type: "disk", Level: alerts.AlertLevelWarning},
	} {
		category := FindingCategoryReliability
		if alert.Type == "disk" {
			category = FindingCategoryCapacity
		}
		ps := NewPatrolService(nil, &mockStateProvider{state: snapshot})
		ps.SetFindingNotifyCallback(func(*Finding) {})
		ps.recordFinding(&Finding{ID: "f1", Severity: FindingSeverityCritical, Category: category, ResourceID: registry.List()[0].ID, ResourceName: "n1", Title: title, Description: title})
		if ps.findings.Get("f1").Notice.Severity == "" {
			t.Fatal("the finding was not announced")
		}
		if ps.FindingThatToldAbout(alert) != nil {
			t.Errorf("%q silenced the %s alert", title, alert.Type)
		}
	}
}

// Findings from before notices were kept count as told.
func TestFindingsFromAnOlderVersionAreNotSentAgain(t *testing.T) {
	r := newNoticeRig(t)
	r.ps.findings.Add(&Finding{ID: "f1", Severity: FindingSeverityWarning, Category: FindingCategoryPerformance, ResourceID: "vm-101", ResourceName: "web", Title: "web is slow"})
	r.report(FindingSeverityWarning)
	r.wantSent("after the upgrade")
	r.report(FindingSeverityCritical)
	r.wantSent("critical", "critical")
}

func TestAlertStaysQuietAboutWhatAFindingJustSaid(t *testing.T) {
	now := time.Now()
	snapshot := models.StateSnapshot{Hosts: []models.Host{{ID: "host-src-1", Hostname: "backup-box", MachineID: "machine-1", Status: "online", LastSeen: now}}}
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(snapshot)
	resourceID := registry.List()[0].ID
	alert := func(mountpoint string, level alerts.AlertLevel) *alerts.Alert {
		return &alerts.Alert{ID: "a1", ResourceID: "agent:host-src-1/disk:data", Type: "disk", Level: level, Metadata: map[string]interface{}{"mountpoint": mountpoint}}
	}
	reminder := alert("/data", alerts.AlertLevelWarning)
	reminder.Reminder = true
	back := alert("/data", alerts.AlertLevelWarning)
	back.BackToCritical = true
	for name, tc := range map[string]struct {
		title string
		alert *alerts.Alert
		age   time.Duration
		want  bool
	}{
		"the same disk":                 {"Disk /data is 91% full", alert("/data", alerts.AlertLevelWarning), 0, true},
		"another disk":                  {"Disk /data is 91% full", alert("/", alerts.AlertLevelWarning), 0, false},
		"a finding that names no disk":  {"Disk is 91% full", alert("/data", alerts.AlertLevelWarning), 0, false},
		"the alert is more serious":     {"Disk /data is 91% full", alert("/data", alerts.AlertLevelCritical), 0, false},
		"a reminder":                    {"Disk /data is 91% full", reminder, 0, false},
		"a return to critical":          {"Disk /data is 91% full", back, 0, false},
		"the finding was sent long ago": {"Disk /data is 91% full", alert("/data", alerts.AlertLevelWarning), 2 * time.Hour, false},
	} {
		t.Run(name, func(t *testing.T) {
			ps := NewPatrolService(nil, &mockStateProvider{state: snapshot})
			ps.SetFindingNotifyCallback(func(*Finding) {})
			var resolved int
			ps.SetFindingResolvedCallback(func(*Finding) { resolved++ })
			ps.recordFinding(&Finding{ID: "f1", Severity: FindingSeverityWarning, Category: FindingCategoryCapacity, ResourceID: resourceID, ResourceName: "backup-box", Title: tc.title})
			stored := ps.findings.Get("f1")
			ps.findings.setNotice(stored, FindingNotice{Severity: stored.Notice.Severity, At: stored.Notice.At.Add(-tc.age)})
			found := ps.FindingThatToldAbout(tc.alert)
			if (found != nil) != tc.want {
				t.Fatalf("finding %v, want told %v", found, tc.want)
			}
			if !tc.want {
				return
			}
			ps.LinkFindingToAlert(found.ID, tc.alert.ID)
			if ps.ResolveFindingsForClearedAlert(tc.alert.ID, tc.alert.ResourceID, tc.alert.Type) != 1 {
				t.Fatal("the finding stayed open when the alert cleared")
			}
			ps.sendOwedNotices(time.Now())
			if resolved != 1 {
				t.Fatalf("sent %d resolved messages, want 1", resolved)
			}
		})
	}
}
