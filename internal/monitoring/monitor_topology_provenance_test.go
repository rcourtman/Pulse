package monitoring

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

type midReadRebuildStore struct {
	resources     []unifiedresources.Resource
	onGetAll      func()
	lastRebuiltAt time.Time
}

func (s *midReadRebuildStore) ShouldSkipAPIPolling(string) bool              { return false }
func (s *midReadRebuildStore) GetPollingRecommendations() map[string]float64 { return nil }
func (s *midReadRebuildStore) PopulateFromSnapshot(models.StateSnapshot)     {}
func (s *midReadRebuildStore) LastRebuiltAt() time.Time                      { return s.lastRebuiltAt }
func (s *midReadRebuildStore) GetAll() []unifiedresources.Resource {
	if s.onGetAll != nil {
		s.onGetAll()
	}
	return append([]unifiedresources.Resource(nil), s.resources...)
}

func TestMonitorUnifiedResourceSnapshotProvenanceDuringAndAfterDisable(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	if err := mock.SetEnabled(false); err != nil {
		t.Fatalf("mock.SetEnabled(false): %v", err)
	}
	t.Cleanup(func() { _ = mock.SetEnabled(prevMock) })

	t.Run("read after mock flag clears but before monitor ends mock epoch reports mock=true", func(t *testing.T) {
		m := &Monitor{
			state: models.NewState(),
		}
		m.mockModeAlignedAtomic.Store(true)
		m.mockModeSwitchesAtomic.Store(mockModeSwitchCount.Load())

		_, _, _, isMock := m.UnifiedResourceSnapshotWithStaleThresholdsAndProvenance()
		if !isMock {
			t.Fatalf("expected isMock=true while monitor is still aligned to mock mode")
		}
	})

	t.Run("refresh between first fence advance and resetStateLocked cannot certify pre-reset state", func(t *testing.T) {
		adapter := unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(nil))
		m := &Monitor{
			state:          models.NewState(),
			resourceStore:  adapter,
			alertManager:   alerts.NewManagerWithDataDir(t.TempDir()),
			metricsHistory: NewMetricsHistory(10, time.Hour),
		}
		m.state.UpdateNodes([]models.Node{{ID: "pre-reset-mock-1", Name: "pre-reset-mock-1", Instance: "mock", Status: "online"}})
		m.mockModeAligned = true
		m.mockModeAlignedAtomic.Store(true)
		m.mockModeSwitchesAtomic.Store(mockModeSwitchCount.Load())

		midRefreshPublishedPreReset := false
		m.testBeforeStateReset = func() {
			m.refreshUnifiedResourceRead()
			for _, r := range adapter.GetAll() {
				if r.Name == "pre-reset-mock-1" {
					midRefreshPublishedPreReset = true
				}
			}
		}

		m.endMockModeEpoch(false)
		if !midRefreshPublishedPreReset {
			t.Fatalf("expected mid-reset refresh to publish pre-reset-mock-1 into adapter")
		}
		if m.mockModeFence.registryCurrent() {
			t.Fatalf("expected registryCurrent=false after endMockModeEpoch despite mid-reset refresh")
		}

		m.resourcePublishMu.Lock()
		_, _, _, isMockWhileBlocked := m.UnifiedResourceSnapshotWithStaleThresholdsAndProvenance()
		m.resourcePublishMu.Unlock()
		if !isMockWhileBlocked {
			t.Fatalf("expected isMock=true while adapter still holds mid-reset pre-reset publish")
		}

		m.state.UpdateNodes([]models.Node{{ID: "post-reset-live-1", Name: "post-reset-live-1", Instance: "live", Status: "online"}})
		resources, _, _, isMockAfterReplace := m.UnifiedResourceSnapshotWithStaleThresholdsAndProvenance()
		if isMockAfterReplace {
			t.Fatalf("expected isMock=false after post-reset replacement")
		}
		foundLive := false
		for _, r := range resources {
			if r.Name == "pre-reset-mock-1" {
				t.Fatalf("pre-reset mock resource leaked after post-reset replacement: %+v", resources)
			}
			if r.Name == "post-reset-live-1" {
				foundLive = true
			}
		}
		if !foundLive {
			t.Fatalf("expected post-reset-live-1 after replacement, got %+v", resources)
		}
	})

	t.Run("mock exit completing after second old-epoch fence sample and before eligibility check still reports mock=true", func(t *testing.T) {
		adapter := unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(nil))
		m := &Monitor{
			state:          models.NewState(),
			resourceStore:  adapter,
			alertManager:   alerts.NewManagerWithDataDir(t.TempDir()),
			metricsHistory: NewMetricsHistory(10, time.Hour),
		}
		mockScope := m.mockModeFence.begin()
		m.updateResourceStore(models.StateSnapshot{
			Nodes: []models.Node{{ID: "mock-race-node", Name: "mock-race-node", Instance: "mock", Status: "online"}},
		}, mockScope)
		m.mockModeAligned = true
		m.mockModeAlignedAtomic.Store(true)
		m.mockModeSwitchesAtomic.Store(mockModeSwitchCount.Load())

		resetRan := false
		m.testAfterProvenanceSample = func() {
			m.endMockModeEpoch(false)
			resetRan = true
		}

		_, _, _, isMock := m.UnifiedResourceSnapshotWithStaleThresholdsAndProvenance()
		if !resetRan {
			t.Fatalf("expected testAfterProvenanceSample hook to run")
		}
		if !isMock {
			t.Fatalf("expected isMock=true when mock exit completed after post-view fence sample")
		}
		if m.mockModeAlignedAtomic.Load() {
			t.Fatalf("expected endMockModeEpoch(false) to have cleared mockModeAlignedAtomic")
		}
	})

	t.Run("read when monitor lags behind process-wide mock switch count reports mock=true", func(t *testing.T) {
		m := &Monitor{
			state: models.NewState(),
		}
		m.mockModeAlignedAtomic.Store(false)
		m.mockModeSwitchesAtomic.Store(mockModeSwitchCount.Load() + 1)

		_, _, _, isMock := m.UnifiedResourceSnapshotWithStaleThresholdsAndProvenance()
		if !isMock {
			t.Fatalf("expected isMock=true when monitor switch count lags process count")
		}
	})

	t.Run("first live read after mock exit forces real MonitorAdapter replacement even inside freshness window", func(t *testing.T) {
		adapter := unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(nil))
		m := &Monitor{
			state:         models.NewState(),
			resourceStore: adapter,
		}
		m.mockModeAlignedAtomic.Store(false)
		m.mockModeSwitchesAtomic.Store(mockModeSwitchCount.Load())

		mockScope := m.mockModeFence.begin()
		mockSnap := models.StateSnapshot{
			Nodes: []models.Node{{ID: "mock-pve-1", Name: "mock-pve-1", Instance: "mock", Status: "online"}},
		}
		m.updateResourceStore(mockSnap, mockScope)
		rebuiltBeforeExit := adapter.LastRebuiltAt()
		if rebuiltBeforeExit.IsZero() {
			t.Fatalf("expected mock-epoch rebuild to populate LastRebuiltAt")
		}

		m.mockModeFence.advance()
		if m.mockModeFence.registryCurrent() {
			t.Fatalf("expected registryCurrent=false immediately after mockModeFence.advance()")
		}
		m.state.UpdateNodes([]models.Node{{ID: "live-pve-1", Name: "live-pve-1", Instance: "live", Status: "online"}})

		resources, _, _, isMock := m.UnifiedResourceSnapshotWithStaleThresholdsAndProvenance()
		if isMock {
			t.Fatalf("expected first live read after mock exit to rebuild and report isMock=false")
		}
		if !adapter.LastRebuiltAt().After(rebuiltBeforeExit) {
			t.Fatalf("expected real MonitorAdapter replacement: before=%v after=%v", rebuiltBeforeExit, adapter.LastRebuiltAt())
		}
		if !m.mockModeFence.registryCurrent() {
			t.Fatalf("expected registryCurrent=true after undisturbed post-exit replacement")
		}
		foundLive := false
		for _, r := range resources {
			if r.Name == "mock-pve-1" {
				t.Fatalf("mock resource leaked after post-exit replacement: %+v", resources)
			}
			if r.Name == "live-pve-1" {
				foundLive = true
			}
		}
		if !foundLive {
			t.Fatalf("expected live-pve-1 after real post-exit replacement, got %+v", resources)
		}
	})

	t.Run("late old-epoch publication with post-reset timestamp stays mock=true until undisturbed replacement", func(t *testing.T) {
		adapter := unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(nil))
		m := &Monitor{
			state:         models.NewState(),
			resourceStore: adapter,
		}
		m.mockModeAlignedAtomic.Store(false)
		m.mockModeSwitchesAtomic.Store(mockModeSwitchCount.Load())

		oldScope := m.mockModeFence.begin()
		entered := make(chan struct{})
		release := make(chan struct{})
		done := make(chan struct{})

		go func() {
			defer close(done)
			oldScope.publish(func() bool {
				close(entered)
				<-release
				adapter.TryReplaceRegistryForRead(models.StateSnapshot{
					Nodes: []models.Node{{ID: "late-mock-1", Name: "late-mock-1", Instance: "mock", Status: "online"}},
				}, 0, nil)
				return true
			})
		}()

		<-entered
		m.mockModeFence.advance()

		_, _, _, isMockInFlight := m.UnifiedResourceSnapshotWithStaleThresholdsAndProvenance()
		if !isMockInFlight {
			t.Fatalf("expected isMock=true while an old-epoch publication is still in flight")
		}

		close(release)
		<-done
		if m.mockModeFence.registryCurrent() {
			t.Fatalf("expected registryCurrent=false after late old-epoch publish finished")
		}

		m.resourcePublishMu.Lock()
		_, _, _, isMockBlocked := m.UnifiedResourceSnapshotWithStaleThresholdsAndProvenance()
		m.resourcePublishMu.Unlock()
		if !isMockBlocked {
			t.Fatalf("expected isMock=true when adapter holds late old-epoch publish with post-reset timestamp")
		}

		_, _, _, isMockRecovered := m.UnifiedResourceSnapshotWithStaleThresholdsAndProvenance()
		if isMockRecovered {
			t.Fatalf("expected isMock=false after undisturbed replacement post-late-publish")
		}
	})

	t.Run("replacement landing between view capture and provenance inspection still reports mock=true", func(t *testing.T) {
		m := &Monitor{
			state: models.NewState(),
		}
		m.mockModeAlignedAtomic.Store(false)
		m.mockModeSwitchesAtomic.Store(mockModeSwitchCount.Load())

		m.mockModeFence.advance()
		store := &midReadRebuildStore{
			resources: []unifiedresources.Resource{
				{ID: "stale-fixture-1", Type: unifiedresources.ResourceTypeAgent, Name: "stale-fixture", Status: unifiedresources.StatusOnline},
			},
			lastRebuiltAt: time.Now(),
			onGetAll: func() {
				newScope := m.mockModeFence.begin()
				newScope.publish(func() bool { return true })
			},
		}
		m.resourceStore = store

		_, _, _, isMock := m.UnifiedResourceSnapshotWithStaleThresholdsAndProvenance()
		if !isMock {
			t.Fatalf("expected isMock=true when view capture began before registryCurrent became true")
		}
		if !m.mockModeFence.registryCurrent() {
			t.Fatalf("expected mid-read publish to have marked registryCurrent=true afterwards")
		}
	})
}

// Medium #3 regression: retiring a monitor at the start of Stop() or
// MultiTenantMonitor.stop() must immediately invalidate live provenance so a
// request reading the stopped monitor during reload's 1-second wait cannot
// certify a live topology day.
func TestRetiredMonitorInvalidatesLiveTopologyProvenanceImmediately(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	_ = mock.SetEnabled(false)
	t.Cleanup(func() { _ = mock.SetEnabled(prevMock) })

	m := testTelemetryMonitor(
		[]models.Node{{ID: "node-1", Name: "pve-1", Instance: "pve-1"}},
		nil, nil, nil, nil, nil, nil, 0,
	)
	_, _, _, isMockBefore := m.UnifiedResourceSnapshotWithStaleThresholdsAndProvenance()
	if isMockBefore {
		t.Fatal("expected live non-mock provenance before retirement")
	}

	m.Stop()
	_, _, _, isMockAfter := m.UnifiedResourceSnapshotWithStaleThresholdsAndProvenance()
	if !isMockAfter {
		t.Fatal("retired monitor still reported live provenance after Stop()")
	}
}
