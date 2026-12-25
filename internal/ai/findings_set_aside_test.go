package ai

import (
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
