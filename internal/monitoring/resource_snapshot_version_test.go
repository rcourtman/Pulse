package monitoring

import (
	"maps"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// The resources API keeps its registry while the version stands still, so the
// version has to say exactly what the full snapshot says, or nothing.
func TestUnifiedResourceSnapshotVersionMatchesTheFullSnapshot(t *testing.T) {
	mustSetMockEnabled(t, false)
	thresholds := map[unifiedresources.DataSource]time.Duration{unifiedresources.SourceProxmox: 7 * time.Minute}
	adapter := unifiedresources.NewMonitorAdapterWithStaleThresholds(unifiedresources.NewRegistry(nil), thresholds)
	m := &Monitor{state: models.NewState()}
	m.mockModeSwitchesAtomic.Store(mockModeSwitchCount.Load())
	m.state.UpdateNodes([]models.Node{{ID: "live-1", Name: "live-1", Instance: "live", Status: "online"}})
	m.SetResourceStore(adapter)

	matches := func(step string) time.Time {
		t.Helper()
		version, versionThresholds, ok := m.UnifiedResourceSnapshotVersion()
		_, freshness, snapshotThresholds, isMock := m.UnifiedResourceSnapshotWithStaleThresholdsAndProvenance()
		if !ok || isMock || version.IsZero() || !version.Equal(freshness) || !maps.Equal(versionThresholds, snapshotThresholds) {
			t.Fatalf("%s: version %v %v ok=%t, snapshot %v %v mock=%t", step, version, versionThresholds, ok, freshness, snapshotThresholds, isMock)
		}
		return version
	}
	first := matches("first read")
	adapter.PopulateFromSnapshot(m.GetState())
	if second := matches("after a rebuild"); !second.After(first) {
		t.Fatalf("version stayed at %v after a rebuild", second)
	}

	// Until the store is rebuilt in the new mode epoch it may hold fixtures.
	m.mockModeSwitchesAtomic.Store(mockModeSwitchCount.Load() + 1)
	if _, _, ok := m.UnifiedResourceSnapshotVersion(); ok {
		t.Fatal("a monitor behind on a mode switch answered for its version")
	}
	m.mockModeSwitchesAtomic.Store(mockModeSwitchCount.Load())
	m.resourceStore = nil
	if _, _, ok := m.UnifiedResourceSnapshotVersion(); ok {
		t.Fatal("a monitor without a store answered for its version")
	}
	t.Cleanup(func() { mustSetMockEnabled(t, false) })
	mustSetMockEnabled(t, true)
	if _, _, ok := m.UnifiedResourceSnapshotVersion(); ok {
		t.Fatal("mock mode answered for a live version")
	}
}
