package monitoring

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

type controllableReadRefreshStore struct {
	*unifiedresources.MonitorAdapter
	mu           sync.Mutex
	lastRebuilt  time.Time
	rebuildCalls atomic.Int32
	blockCh      chan struct{}
	enteredCh    chan struct{}
	enteredOnce  sync.Once
}

func (s *controllableReadRefreshStore) LastRebuiltAt() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastRebuilt
}

func (s *controllableReadRefreshStore) setLastRebuilt(t time.Time) {
	s.mu.Lock()
	s.lastRebuilt = t
	s.mu.Unlock()
}

func (s *controllableReadRefreshStore) TryReplaceRegistryForRead(snapshot models.StateSnapshot, maxAge time.Duration, supply func() map[unifiedresources.DataSource][]unifiedresources.IngestRecord) bool {
	s.rebuildCalls.Add(1)
	if s.enteredCh != nil {
		s.enteredOnce.Do(func() { close(s.enteredCh) })
	}
	if s.blockCh != nil {
		<-s.blockCh
	}
	rebuilt := s.MonitorAdapter.TryReplaceRegistryForRead(snapshot, 0, supply)
	if rebuilt {
		s.setLastRebuilt(time.Now())
	}
	return rebuilt
}

func TestWarmBroadcastReadRefresh_NonBlockingAndDrainsOnStop(t *testing.T) {
	t.Parallel()
	state := models.NewState()
	state.UpdateNodes([]models.Node{{ID: "node-1", Name: "node-1", Instance: "pve", Status: "online", LastSeen: time.Now()}})
	adapter := unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(nil))
	store := &controllableReadRefreshStore{MonitorAdapter: adapter}
	m := &Monitor{
		config:        &config.Config{DataPath: t.TempDir()},
		state:         state,
		resourceStore: store,
	}

	// Cold start (LastRebuiltAt().IsZero()) runs synchronously.
	_ = m.BuildFrontendState()
	if got := store.rebuildCalls.Load(); got != 1 {
		t.Fatalf("expected 1 synchronous cold rebuild, got %d", got)
	}

	// Mark store stale and block warm rebuild on a barrier: caller must return immediately.
	store.blockCh = make(chan struct{})
	store.enteredCh = make(chan struct{})
	store.setLastRebuilt(time.Now().Add(-time.Minute))

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = m.BuildFrontendState()
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		close(store.blockCh)
		t.Fatal("BuildFrontendState blocked on warm registry rebuild")
	}

	// Ensure background worker entered TryReplaceRegistryForRead, and concurrent read coalesces.
	select {
	case <-store.enteredCh:
	case <-time.After(2 * time.Second):
		close(store.blockCh)
		t.Fatal("warm background refresh did not start")
	}
	_ = m.BuildFrontendState()

	stopDone := make(chan struct{})
	go func() {
		defer close(stopDone)
		m.stopReadRefresh()
	}()
	select {
	case <-stopDone:
		close(store.blockCh)
		t.Fatal("stopReadRefresh returned before in-flight warm refresh finished")
	case <-time.After(30 * time.Millisecond):
	}

	close(store.blockCh)
	select {
	case <-stopDone:
	case <-time.After(2 * time.Second):
		t.Fatal("stopReadRefresh timed out waiting for background refresh")
	}
	if got := store.rebuildCalls.Load(); got != 2 {
		t.Fatalf("expected exactly 2 rebuilds (1 cold + 1 coalesced warm), got %d", got)
	}
}

func TestFrontendStateCacheKey_HandlesNilAlertTimestamps(t *testing.T) {
	state := models.NewState()
	state.UpdateNodes([]models.Node{{ID: "node-1", Name: "node-1", Instance: "pve", Status: "online", LastSeen: time.Now()}})
	adapter := unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(nil))
	adapter.PopulateFromSnapshot(state.GetSnapshot())
	store := &controllableReadRefreshStore{MonitorAdapter: adapter, lastRebuilt: time.Now()}
	m := &Monitor{
		config:        &config.Config{DataPath: t.TempDir()},
		state:         state,
		resourceStore: store,
	}

	now := time.Now().UTC()
	state.UpdateActiveAlerts([]models.Alert{{
		ID:        "alert-nil-ptrs",
		Level:     "warning",
		StartTime: now,
		AckTime:   nil,
		LastSeen:  nil,
	}})
	key1 := m.FrontendStateCacheKey()
	if key1 == "" {
		t.Fatal("expected non-empty cache key after warm state with active alert")
	}

	ackAt := now.Add(time.Second)
	state.UpdateActiveAlerts([]models.Alert{{
		ID:           "alert-nil-ptrs",
		Level:        "warning",
		StartTime:    now,
		Acknowledged: true,
		AckTime:      &ackAt,
	}})
	key2 := m.FrontendStateCacheKey()
	if key2 == "" || key2 == key1 {
		t.Fatalf("expected cache key change on alert acknowledge: %q vs %q", key1, key2)
	}
}
