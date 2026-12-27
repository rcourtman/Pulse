package ai

import (
	"strings"
	"testing"
	"time"
)

func setAsideStore(projection *ResourceOperatorStateProjection) *FindingsStore {
	store := NewFindingsStore()
	store.SetResourceOperatorStateProvider(ResourceOperatorStateProviderFunc(func(string, time.Time) (ResourceOperatorStateProjection, bool) {
		return *projection, true
	}))
	return store
}

func setAsideFinding(severity FindingSeverity) *Finding {
	return &Finding{ID: "f1", Key: "slow", ResourceID: "vm-101", ResourceName: "web", Category: FindingCategoryPerformance, Severity: severity, Title: "web answers slowly"}
}

func setAsideWindow() *ResourceOperatorStateMaintenanceWindow {
	return &ResourceOperatorStateMaintenanceWindow{StartAt: time.Now().Add(-time.Hour), EndAt: time.Now().Add(time.Hour)}
}

func TestFindingThatReturnsOnASilencedResourceStaysQuiet(t *testing.T) {
	for name, silenced := range map[string]ResourceOperatorStateProjection{
		"muted":       {MonitoringMode: "muted"},
		"retired":     {LifecycleState: "retired"},
		"maintenance": {MaintenanceWindow: setAsideWindow()},
	} {
		t.Run(name, func(t *testing.T) {
			projection := ResourceOperatorStateProjection{}
			store := setAsideStore(&projection)
			store.Add(setAsideFinding(FindingSeverityWarning))
			store.SetUserNote("f1", "the NAS is slow at night")
			store.ResolveWithReason("f1", "it cleared")

			projection = silenced
			store.Add(setAsideFinding(FindingSeverityWarning))
			got := store.Get("f1")
			if got.IsActive() || got.ShouldInvestigate("full") {
				t.Fatalf("active again although set aside: %+v", got)
			}
			if got.UserNote != "the NAS is slow at night" {
				t.Fatalf("the person's note became %q", got.UserNote)
			}

			projection = ResourceOperatorStateProjection{}
			store.Add(setAsideFinding(FindingSeverityWarning))
			if got := store.Get("f1"); !got.IsActive() {
				t.Fatalf("still quiet afterwards: %+v", got)
			}
		})
	}
}

func TestFindingThatWorsensOnASilencedResourceStaysQuiet(t *testing.T) {
	projection := ResourceOperatorStateProjection{MaintenanceWindow: setAsideWindow()}
	store := setAsideStore(&projection)
	store.Add(setAsideFinding(FindingSeverityWarning))
	store.Add(setAsideFinding(FindingSeverityCritical))
	if got := store.Get("f1"); got.IsActive() {
		t.Fatalf("spoke up in the middle of maintenance: %+v", got)
	}
	projection = ResourceOperatorStateProjection{}
	store.Add(setAsideFinding(FindingSeverityCritical))
	if got := store.Get("f1"); !got.IsActive() || got.Severity != FindingSeverityCritical {
		t.Fatalf("after maintenance: %+v", got)
	}
}

func TestModelIsNotToldToKeepQuietAfterMaintenance(t *testing.T) {
	projection := ResourceOperatorStateProjection{MaintenanceWindow: setAsideWindow()}
	store := setAsideStore(&projection)
	store.Add(setAsideFinding(FindingSeverityWarning))
	if text := store.GetDismissedForContext(); !strings.Contains(text, "web answers slowly") {
		t.Fatalf("during maintenance the model reads %q", text)
	}
	projection = ResourceOperatorStateProjection{}
	text := store.GetDismissedForContext()
	if strings.Contains(text, "Dismissed by User") || strings.Contains(text, "Do NOT") {
		t.Fatalf("after maintenance the model reads %q", text)
	}
	if !strings.Contains(text, "web answers slowly") || !strings.Contains(text, "Report it again if it is still there") {
		t.Fatalf("after maintenance the model isn't asked to look again: %q", text)
	}

	store.Dismiss("f1", "expected_behavior", "")
	if text := store.GetDismissedForContext(); !strings.Contains(text, "Dismissed by User") {
		t.Fatalf("a person's own dismissal reads %q", text)
	}
}

func TestFindingSpeaksUpAfterALongMute(t *testing.T) {
	projection := ResourceOperatorStateProjection{MonitoringMode: "muted"}
	store := setAsideStore(&projection)
	for range 2 * maxFindingLifecycleEvents {
		store.Add(setAsideFinding(FindingSeverityWarning))
	}
	projection = ResourceOperatorStateProjection{}
	store.Add(setAsideFinding(FindingSeverityWarning))
	if got := store.Get("f1"); !got.IsActive() {
		t.Fatalf("still quiet after the mute was lifted: %s", got.DismissedReason)
	}
}

func TestDigestCountsOnlyWhatAPersonDismissed(t *testing.T) {
	projection := ResourceOperatorStateProjection{MonitoringMode: "muted"}
	store := setAsideStore(&projection)
	store.Add(setAsideFinding(FindingSeverityWarning))
	other := setAsideFinding(FindingSeverityWarning)
	other.ID, other.Title = "f2", "web is out of memory"
	store.Add(other)
	store.Dismiss("f2", "expected_behavior", "")
	var digest PatrolDigest
	summarizeDigestFindings(&digest, store.GetAll(nil), func(time.Time) bool { return true })
	if digest.Findings.Dismissed != 1 {
		t.Fatalf("%d dismissed by you, want 1", digest.Findings.Dismissed)
	}
}
