package unified

import (
	"fmt"
	"testing"
	"testing/synctest"
	"time"
)

func TestCleanupDropsOnlyFindingsResolvedLongAgo(t *testing.T) {
	store := NewUnifiedStore(DefaultAlertToFindingConfig())
	now := time.Now()
	old, recent := now.Add(-31*24*time.Hour), now.Add(-29*24*time.Hour)
	add := func(name string, resolved *time.Time) *UnifiedFinding {
		finding, _ := store.AddFromAlert(&SimpleAlertAdapter{
			AlertIdentifier: name, AlertType: "cpu", AlertLevel: "warning", ResourceID: "host", StartTime: now, LastSeen: now,
		})
		finding.ResolvedAt = resolved
		return finding
	}
	for i := range 50 {
		add(fmt.Sprintf("gone-%d", i), &old)
	}
	add("recent", &recent)
	add("active", nil)
	add("dismissed", &old).DismissedReason = "not_an_issue"

	if removed := store.Cleanup(resolvedFindingRetention); removed != 50 {
		t.Fatalf("removed %d findings, want 50", removed)
	}
	for _, name := range []string{"recent", "active", "dismissed"} {
		if store.GetByAlertIdentifier(name) == nil {
			t.Errorf("%s was removed", name)
		}
	}
	if a, b, c := len(store.byAlertIdentifier), len(store.byResource["host"]), len(store.bySource[SourceThreshold]); a != 3 || b != 3 || c != 3 {
		t.Errorf("indexes hold %d, %d and %d entries, want 3 each", a, b, c)
	}
	// The alert can still open a finding again.
	if _, outcome := store.RecordAlert(&SimpleAlertAdapter{
		AlertIdentifier: "gone-1", AlertType: "cpu", ResourceID: "host", StartTime: now, LastSeen: now,
	}); outcome != AlertRecordCreated {
		t.Errorf("outcome = %v, want a new finding", outcome)
	}
}

func TestRunningBridgeForgetsResolvedFindings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := NewUnifiedStore(DefaultAlertToFindingConfig())
		bridge := NewAlertBridge(store, DefaultBridgeConfig())
		bridge.Start()
		defer bridge.Stop()
		old := time.Now().Add(-31 * 24 * time.Hour)
		finding, _ := store.AddFromAlert(&SimpleAlertAdapter{AlertIdentifier: "gone", AlertType: "cpu", ResourceID: "host", StartTime: old, LastSeen: old})
		finding.ResolvedAt = &old

		time.Sleep(time.Hour)
		synctest.Wait()

		if got := len(store.GetAll()); got != 0 {
			t.Errorf("%d findings left, want none", got)
		}
	})
}
