package ai

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/mockruntime"
	"github.com/rcourtman/pulse-go-rewrite/pkg/aicontracts"
)

// mockPatrolHistoryPersistence implements PatrolHistoryPersistence for testing
type mockPatrolHistoryPersistence struct {
	mu               sync.Mutex
	runs             []PatrolRunRecord
	saveErr          error
	loadErr          error
	saveCalls        atomic.Int32
	loadCalls        atomic.Int32
	nextScheduledAt  time.Time
	scheduleInterval time.Duration
	scheduleSaves    atomic.Int32
}

func TestPatrolHistorySchedulePersistenceAndRetry(t *testing.T) {
	want := time.Now().Add(5 * time.Minute).UTC()
	persistence := &mockPatrolHistoryPersistence{saveErr: errors.New("schedule write failed")}
	store := NewPatrolRunHistoryStore(10)
	if err := store.SetPersistence(persistence); err != nil {
		t.Fatal(err)
	}
	if err := store.SetSchedule(want, 10*time.Minute); err == nil {
		t.Fatal("schedule persistence failure was hidden")
	}
	if err, _, _ := store.GetPersistenceStatus(); err == nil {
		t.Fatal("schedule persistence failure was not retained")
	}
	persistence.mu.Lock()
	persistence.saveErr = nil
	persistence.mu.Unlock()
	if err := store.SetSchedule(want, 10*time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := store.SetSchedule(want, 10*time.Minute); err != nil {
		t.Fatal(err)
	}
	if persistence.scheduleSaves.Load() != 2 {
		t.Fatal("identical failed deadline must retry; identical saved deadline must not rewrite")
	}
	restored := NewPatrolRunHistoryStore(10)
	if err := restored.SetPersistence(persistence); err != nil {
		t.Fatal(err)
	}
	next, interval := restored.Schedule()
	if !next.Equal(want) || interval != 10*time.Minute {
		t.Fatalf("restored deadline %v/%v, want %v/10m", next, interval, want)
	}
}

func TestPatrolHistoryScheduleSurvivesFileReconstruction(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	want := time.Now().Add(5 * time.Minute).UTC()
	store := NewPatrolRunHistoryStore(10)
	if err := store.SetPersistence(NewPatrolHistoryPersistenceAdapter(config.NewConfigPersistence(dir))); err != nil {
		t.Fatal(err)
	}
	if err := store.SetSchedule(want, 10*time.Minute); err != nil {
		t.Fatal(err)
	}
	store.Add(PatrolRunRecord{ID: "scoped", Type: "scoped", CompletedAt: time.Now()})
	if err := store.FlushPersistence(); err != nil {
		t.Fatal(err)
	}
	restored := NewPatrolRunHistoryStore(10)
	if err := restored.SetPersistence(NewPatrolHistoryPersistenceAdapter(config.NewConfigPersistence(dir))); err != nil {
		t.Fatal(err)
	}
	next, interval := restored.Schedule()
	if !next.Equal(want) || interval != 10*time.Minute || restored.Count() != 1 {
		t.Fatalf("reconstructed history lost deadline or records: %v/%v count=%d", next, interval, restored.Count())
	}
}

type errorPatrolHistoryPersistence struct {
	err error
}

func (e *errorPatrolHistoryPersistence) SavePatrolRunHistory(runs []PatrolRunRecord) error {
	return e.err
}

func (e *errorPatrolHistoryPersistence) LoadPatrolRunHistory() ([]PatrolRunRecord, error) {
	return nil, nil
}

func (e *errorPatrolHistoryPersistence) SavePatrolSchedule(time.Time, time.Duration) error {
	return e.err
}

func (e *errorPatrolHistoryPersistence) LoadPatrolSchedule() (time.Time, time.Duration, error) {
	return time.Time{}, 0, nil
}

func (m *mockPatrolHistoryPersistence) SavePatrolSchedule(next time.Time, interval time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.scheduleSaves.Add(1)
	if m.saveErr != nil {
		return m.saveErr
	}
	m.nextScheduledAt, m.scheduleInterval = next, interval
	return nil
}

func (m *mockPatrolHistoryPersistence) LoadPatrolSchedule() (time.Time, time.Duration, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.nextScheduledAt, m.scheduleInterval, m.loadErr
}

func (m *mockPatrolHistoryPersistence) SavePatrolRunHistory(runs []PatrolRunRecord) error {
	m.saveCalls.Add(1)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.saveErr != nil {
		return m.saveErr
	}
	m.runs = runs
	return nil
}

func (m *mockPatrolHistoryPersistence) LoadPatrolRunHistory() ([]PatrolRunRecord, error) {
	m.loadCalls.Add(1)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.loadErr != nil {
		return nil, m.loadErr
	}
	return m.runs, nil
}

func TestNewPatrolRunHistoryStore(t *testing.T) {
	t.Parallel()
	// Test with positive maxRuns
	store := NewPatrolRunHistoryStore(50)
	if store == nil {
		t.Fatal("Expected non-nil store")
	}
	if store.maxRuns != 50 {
		t.Errorf("Expected maxRuns=50, got %d", store.maxRuns)
	}

	// Test with zero maxRuns (should use default)
	storeDefault := NewPatrolRunHistoryStore(0)
	if storeDefault.maxRuns != MaxPatrolRunHistory {
		t.Errorf("Expected maxRuns=%d (default), got %d", MaxPatrolRunHistory, storeDefault.maxRuns)
	}

	// Test with negative maxRuns (should use default)
	storeNegative := NewPatrolRunHistoryStore(-10)
	if storeNegative.maxRuns != MaxPatrolRunHistory {
		t.Errorf("Expected maxRuns=%d (default), got %d", MaxPatrolRunHistory, storeNegative.maxRuns)
	}
}

func TestPatrolRunHistoryStore_Add(t *testing.T) {
	t.Parallel()
	store := NewPatrolRunHistoryStore(3)

	run1 := PatrolRunRecord{ID: "run-1", StartedAt: time.Now()}
	run2 := PatrolRunRecord{ID: "run-2", StartedAt: time.Now()}
	run3 := PatrolRunRecord{ID: "run-3", StartedAt: time.Now()}
	run4 := PatrolRunRecord{ID: "run-4", StartedAt: time.Now()}

	store.Add(run1)
	if store.Count() != 1 {
		t.Errorf("Expected count=1, got %d", store.Count())
	}

	store.Add(run2)
	store.Add(run3)
	if store.Count() != 3 {
		t.Errorf("Expected count=3, got %d", store.Count())
	}

	// Adding 4th run should trim to maxRuns
	store.Add(run4)
	if store.Count() != 3 {
		t.Errorf("Expected count=3 (trimmed), got %d", store.Count())
	}

	// Newest should be first
	runs := store.GetAll()
	if runs[0].ID != "run-4" {
		t.Errorf("Expected newest run first, got %s", runs[0].ID)
	}
}

func TestPatrolRunHistoryStore_GetAll(t *testing.T) {
	t.Parallel()
	store := NewPatrolRunHistoryStore(10)

	// Empty store
	runs := store.GetAll()
	if len(runs) != 0 {
		t.Errorf("Expected empty slice, got %d runs", len(runs))
	}

	// Add runs
	store.Add(PatrolRunRecord{ID: "run-1"})
	store.Add(PatrolRunRecord{ID: "run-2"})

	runs = store.GetAll()
	if len(runs) != 2 {
		t.Errorf("Expected 2 runs, got %d", len(runs))
	}

	// Verify it returns a copy (modification shouldn't affect store)
	runs[0].ID = "modified"
	storedRuns := store.GetAll()
	if storedRuns[0].ID == "modified" {
		t.Error("GetAll should return a copy, not the original slice")
	}
}

func TestPatrolRunHistoryStore_GetRecent(t *testing.T) {
	t.Parallel()
	store := NewPatrolRunHistoryStore(10)

	store.Add(PatrolRunRecord{ID: "run-1"})
	store.Add(PatrolRunRecord{ID: "run-2"})
	store.Add(PatrolRunRecord{ID: "run-3"})

	// Get 2 recent
	runs := store.GetRecent(2)
	if len(runs) != 2 {
		t.Errorf("Expected 2 runs, got %d", len(runs))
	}
	if runs[0].ID != "run-3" {
		t.Errorf("Expected run-3 first, got %s", runs[0].ID)
	}

	// Get more than available
	runsAll := store.GetRecent(10)
	if len(runsAll) != 3 {
		t.Errorf("Expected 3 runs (all available), got %d", len(runsAll))
	}

	// Get 0 or negative
	runsZero := store.GetRecent(0)
	if len(runsZero) != 3 {
		t.Errorf("Expected 3 runs for n=0, got %d", len(runsZero))
	}

	runsNeg := store.GetRecent(-5)
	if len(runsNeg) != 3 {
		t.Errorf("Expected 3 runs for n=-5, got %d", len(runsNeg))
	}
}

func TestPatrolRunHistoryStore_GetByID(t *testing.T) {
	t.Parallel()
	store := NewPatrolRunHistoryStore(10)
	store.Add(PatrolRunRecord{ID: "run-1"})
	store.Add(PatrolRunRecord{ID: "run-2"})

	run, ok := store.GetByID("run-1")
	if !ok {
		t.Fatal("expected run-1 to be found")
	}
	if run.ID != "run-1" {
		t.Fatalf("expected run-1, got %s", run.ID)
	}

	if _, ok := store.GetByID("missing"); ok {
		t.Fatal("expected missing run lookup to fail")
	}
}

func TestPatrolRunHistoryStore_Count(t *testing.T) {
	t.Parallel()
	store := NewPatrolRunHistoryStore(10)

	if store.Count() != 0 {
		t.Errorf("Expected count=0, got %d", store.Count())
	}

	store.Add(PatrolRunRecord{ID: "run-1"})
	if store.Count() != 1 {
		t.Errorf("Expected count=1, got %d", store.Count())
	}

	store.Add(PatrolRunRecord{ID: "run-2"})
	store.Add(PatrolRunRecord{ID: "run-3"})
	if store.Count() != 3 {
		t.Errorf("Expected count=3, got %d", store.Count())
	}
}

func TestPatrolRunHistoryStore_SetPersistence(t *testing.T) {
	t.Parallel()
	store := NewPatrolRunHistoryStore(10)

	// Create mock with existing runs
	mockPersistence := &mockPatrolHistoryPersistence{
		runs: []PatrolRunRecord{
			{ID: "persisted-1"},
			{ID: "persisted-2"},
		},
	}

	err := store.SetPersistence(mockPersistence)
	if err != nil {
		t.Fatalf("SetPersistence failed: %v", err)
	}

	// Should have loaded runs
	if store.Count() != 2 {
		t.Errorf("Expected 2 runs loaded, got %d", store.Count())
	}

	runs := store.GetAll()
	if runs[0].ID != "persisted-1" {
		t.Errorf("Expected persisted-1, got %s", runs[0].ID)
	}
}

func TestPatrolHistoryPersistenceAdapter_NormalizesAlertIdentity(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	persistence := config.NewConfigPersistence(tmp)
	adapter := NewPatrolHistoryPersistenceAdapter(persistence)

	runs := []PatrolRunRecord{
		{
			ID:              "run-1",
			StartedAt:       time.Now().Add(-time.Minute),
			CompletedAt:     time.Now(),
			DurationMs:      60000,
			AlertIdentifier: "instance:node:100::metric/cpu",
		},
	}

	if err := adapter.SavePatrolRunHistory(runs); err != nil {
		t.Fatalf("save patrol run history: %v", err)
	}

	loaded, err := adapter.LoadPatrolRunHistory()
	if err != nil {
		t.Fatalf("load patrol run history: %v", err)
	}
	if len(loaded) != 1 {
		t.Fatalf("expected 1 loaded patrol run, got %d", len(loaded))
	}
	if loaded[0].AlertIdentifier != "instance:node:100::metric/cpu" {
		t.Fatalf("expected canonical alert identifier after load, got %q", loaded[0].AlertIdentifier)
	}
}

func TestPatrolHistoryPersistenceAdapterRetainsObjectiveTriggeredAllClear(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	adapter := NewPatrolHistoryPersistenceAdapter(config.NewConfigPersistence(tmp))
	observedAt := time.Date(2026, 8, 14, 2, 0, 0, 0, time.UTC)
	run := PatrolRunRecord{
		ID:            "objective-run",
		StartedAt:     observedAt,
		CompletedAt:   observedAt.Add(time.Second),
		Type:          "scoped",
		TriggerReason: string(TriggerReasonObjectiveEvidence),
		Status:        "healthy",
		FindingIDs:    []string{},
		ObjectiveContext: &aicontracts.PatrolObjectiveContext{
			ObjectiveID:         "objective-1",
			Revision:            3,
			Brief:               "Keep playback smooth",
			ObserverID:          "observer-1",
			ObserverVersion:     2,
			ObservedResourceIDs: []string{"jellyfin-1"},
			Evidence:            "local predicate breached",
			ObservedAt:          observedAt,
		},
	}
	if err := adapter.SavePatrolRunHistory([]PatrolRunRecord{run}); err != nil {
		t.Fatalf("save objective run: %v", err)
	}
	loaded, err := adapter.LoadPatrolRunHistory()
	if err != nil {
		t.Fatalf("load objective run: %v", err)
	}
	if len(loaded) != 1 || loaded[0].ObjectiveContext == nil || loaded[0].ObjectiveContext.ObjectiveID != "objective-1" || loaded[0].ObjectiveContext.Brief != "Keep playback smooth" {
		t.Fatalf("persisted objective run = %+v", loaded)
	}
	loaded[0].ObjectiveContext.ObservedResourceIDs[0] = "mutated"
	if run.ObjectiveContext.ObservedResourceIDs[0] != "jellyfin-1" {
		t.Fatal("persisted objective run aliases caller memory")
	}
}

func TestPatrolHistoryPersistenceAdapter_DoesNotPersistDemoRuns(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	persistence := config.NewConfigPersistence(tmp)
	adapter := NewPatrolHistoryPersistenceAdapter(persistence)
	now := time.Date(2026, 5, 8, 10, 0, 0, 0, time.UTC)

	runs := []PatrolRunRecord{
		{
			ID:               "live-run-1",
			StartedAt:        now.Add(-10 * time.Minute),
			CompletedAt:      now.Add(-9 * time.Minute),
			Type:             "patrol",
			FindingsSummary:  "No issues found",
			FindingIDs:       []string{},
			Status:           "healthy",
			ResourcesChecked: 4,
		},
		{
			ID:               "demo-run-current",
			Source:           PatrolRunSourceDemo,
			StartedAt:        now.Add(-5 * time.Minute),
			CompletedAt:      now.Add(-4 * time.Minute),
			Type:             "patrol",
			FindingsSummary:  "2 critical, 3 warnings",
			FindingIDs:       []string{"demo-storage-critical"},
			Status:           "issues_found",
			ResourcesChecked: 47,
		},
		{
			ID:               "demo-run-legacy",
			StartedAt:        now.Add(-3 * time.Minute),
			CompletedAt:      now.Add(-2 * time.Minute),
			Type:             "patrol",
			FindingsSummary:  "2 critical, 3 warnings",
			FindingIDs:       []string{"demo-storage-critical"},
			Status:           "issues_found",
			ResourcesChecked: 47,
		},
	}

	if err := adapter.SavePatrolRunHistory(runs); err != nil {
		t.Fatalf("save patrol run history: %v", err)
	}

	persisted, err := persistence.LoadPatrolRunHistory()
	if err != nil {
		t.Fatalf("load raw patrol run history: %v", err)
	}
	if len(persisted.Runs) != 1 {
		t.Fatalf("expected one persisted live run, got %d", len(persisted.Runs))
	}
	if persisted.Runs[0].ID != "live-run-1" {
		t.Fatalf("expected persisted live run, got %q", persisted.Runs[0].ID)
	}
}

func TestPatrolHistoryPersistenceAdapter_PrunesDemoRunsOnLoadOutsideDemoMode(t *testing.T) {
	original := mockruntime.IsEnabled()
	t.Cleanup(func() { mockruntime.SetEnabled(original) })
	mockruntime.SetEnabled(false)

	tmp := t.TempDir()
	persistence := config.NewConfigPersistence(tmp)
	now := time.Date(2026, 5, 8, 10, 0, 0, 0, time.UTC)
	if err := persistence.SavePatrolRunHistory([]config.PatrolRunRecord{
		{
			ID:               "live-run-1",
			StartedAt:        now.Add(-10 * time.Minute),
			CompletedAt:      now.Add(-9 * time.Minute),
			Type:             "patrol",
			FindingsSummary:  "No issues found",
			FindingIDs:       []string{},
			Status:           "healthy",
			ResourcesChecked: 4,
		},
		{
			ID:               "demo-run-source",
			Source:           PatrolRunSourceDemo,
			StartedAt:        now.Add(-5 * time.Minute),
			CompletedAt:      now.Add(-4 * time.Minute),
			Type:             "patrol",
			FindingsSummary:  "2 critical, 3 warnings",
			FindingIDs:       []string{"demo-storage-critical"},
			Status:           "issues_found",
			ResourcesChecked: 47,
		},
		{
			ID:               "demo-run-legacy",
			StartedAt:        now.Add(-3 * time.Minute),
			CompletedAt:      now.Add(-2 * time.Minute),
			Type:             "patrol",
			FindingsSummary:  "2 critical, 3 warnings",
			FindingIDs:       []string{"demo-storage-critical"},
			Status:           "issues_found",
			ResourcesChecked: 47,
		},
	}); err != nil {
		t.Fatalf("save raw patrol run history: %v", err)
	}

	adapter := NewPatrolHistoryPersistenceAdapter(persistence)
	loaded, err := adapter.LoadPatrolRunHistory()
	if err != nil {
		t.Fatalf("load patrol run history: %v", err)
	}
	if len(loaded) != 1 {
		t.Fatalf("expected one live run after pruning demo runs, got %d", len(loaded))
	}
	if loaded[0].ID != "live-run-1" {
		t.Fatalf("expected live-run-1 after pruning demo runs, got %q", loaded[0].ID)
	}
}

func TestPatrolHistoryPersistenceAdapter_LoadPatrolRunHistoryCapsRuns(t *testing.T) {
	t.Parallel()
	records := make([]config.PatrolRunRecord, MaxPatrolRunHistory+10)
	for i := range records {
		records[i] = config.PatrolRunRecord{ID: fmt.Sprintf("run-%d", i)}
	}

	persistence := config.NewConfigPersistence(t.TempDir())
	if err := persistence.SavePatrolRunHistory(records); err != nil {
		t.Fatalf("SavePatrolRunHistory failed: %v", err)
	}

	adapter := NewPatrolHistoryPersistenceAdapter(persistence)
	loaded, err := adapter.LoadPatrolRunHistory()
	if err != nil {
		t.Fatalf("LoadPatrolRunHistory failed: %v", err)
	}
	if len(loaded) != MaxPatrolRunHistory {
		t.Fatalf("expected %d runs, got %d", MaxPatrolRunHistory, len(loaded))
	}
}

func TestPatrolRunHistoryStore_PersistenceStatusAndErrors(t *testing.T) {
	t.Parallel()
	store := NewPatrolRunHistoryStore(5)
	store.saveDebounce = 0

	saveErr := errors.New("save failed")
	errPersistence := &errorPatrolHistoryPersistence{err: saveErr}

	if err := store.SetPersistence(errPersistence); err != nil {
		t.Fatalf("SetPersistence failed: %v", err)
	}

	errCh := make(chan error, 1)
	store.SetOnSaveError(func(err error) {
		errCh <- err
	})

	store.Add(PatrolRunRecord{ID: "run-1"})

	select {
	case err := <-errCh:
		if err == nil || err.Error() != "save failed" {
			t.Fatalf("unexpected error callback: %v", err)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for save error callback")
	}

	lastErr, lastSaveTime, hasPersistence := store.GetPersistenceStatus()
	if lastErr == nil {
		t.Fatal("expected last save error to be recorded")
	}
	if !lastSaveTime.IsZero() {
		t.Fatalf("expected last save time to be zero on failure, got %v", lastSaveTime)
	}
	if !hasPersistence {
		t.Fatal("expected persistence to be configured")
	}
}

func TestConvertPatrolToolCalls(t *testing.T) {
	t.Parallel()
	aiCalls := []ToolCallRecord{
		{
			ID:        "call-1",
			ToolName:  "pulse_query",
			Input:     `{"action":"get"}`,
			Output:    `{"status":"ok"}`,
			Success:   true,
			StartTime: 123,
			EndTime:   456,
			Duration:  333,
		},
	}

	cfgCalls := convertAIToolCallsToConfig(aiCalls)
	if len(cfgCalls) != 1 {
		t.Fatalf("expected 1 config tool call, got %d", len(cfgCalls))
	}
	if cfgCalls[0].ToolName != "pulse_query" || cfgCalls[0].Duration != 333 {
		t.Fatalf("unexpected config tool call: %+v", cfgCalls[0])
	}

	roundTrip := convertConfigToolCallsToAI(cfgCalls)
	if len(roundTrip) != 1 {
		t.Fatalf("expected 1 AI tool call, got %d", len(roundTrip))
	}
	if roundTrip[0].ID != "call-1" || roundTrip[0].Output != `{"status":"ok"}` {
		t.Fatalf("unexpected AI tool call: %+v", roundTrip[0])
	}
}

func TestPatrolRunHistoryStore_SetPersistence_Nil(t *testing.T) {
	t.Parallel()
	store := NewPatrolRunHistoryStore(10)

	// Setting nil persistence should not error
	err := store.SetPersistence(nil)
	if err != nil {
		t.Fatalf("SetPersistence(nil) should not error: %v", err)
	}
}

func TestPatrolRunHistoryStore_SetPersistence_TrimToMax(t *testing.T) {
	t.Parallel()
	store := NewPatrolRunHistoryStore(2) // Only allow 2 runs

	// Create mock with more runs than maxRuns
	mockPersistence := &mockPatrolHistoryPersistence{
		runs: []PatrolRunRecord{
			{ID: "run-1"},
			{ID: "run-2"},
			{ID: "run-3"},
			{ID: "run-4"},
		},
	}

	err := store.SetPersistence(mockPersistence)
	if err != nil {
		t.Fatalf("SetPersistence failed: %v", err)
	}

	// Should have trimmed to max
	if store.Count() != 2 {
		t.Errorf("Expected 2 runs (trimmed), got %d", store.Count())
	}
}

func TestPatrolRunHistoryStore_SetPersistence_LoadError(t *testing.T) {
	t.Parallel()
	store := NewPatrolRunHistoryStore(10)
	mockPersistence := &mockPatrolHistoryPersistence{
		loadErr: errors.New("load failed"),
	}

	err := store.SetPersistence(mockPersistence)
	if err == nil {
		t.Fatal("expected error from SetPersistence when load fails")
	}
}

func TestPatrolRunHistoryStore_FlushPersistence(t *testing.T) {
	t.Parallel()
	store := NewPatrolRunHistoryStore(10)

	mockPersistence := &mockPatrolHistoryPersistence{}
	_ = store.SetPersistence(mockPersistence)

	store.Add(PatrolRunRecord{ID: "run-1"})
	store.Add(PatrolRunRecord{ID: "run-2"})

	err := store.FlushPersistence()
	if err != nil {
		t.Fatalf("FlushPersistence failed: %v", err)
	}

	// Should have saved
	if len(mockPersistence.runs) != 2 {
		t.Errorf("Expected 2 runs saved, got %d", len(mockPersistence.runs))
	}
}

func TestPatrolRunHistoryStore_FlushPersistence_NoPersistence(t *testing.T) {
	t.Parallel()
	store := NewPatrolRunHistoryStore(10)

	store.Add(PatrolRunRecord{ID: "run-1"})

	// Should not error when no persistence is set
	err := store.FlushPersistence()
	if err != nil {
		t.Fatalf("FlushPersistence without persistence should not error: %v", err)
	}
}

func TestPatrolRunHistoryStore_ScheduleSave(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := NewPatrolRunHistoryStore(10)
		store.saveDebounce = 50 * time.Millisecond // Short debounce for testing

		mockPersistence := &mockPatrolHistoryPersistence{}
		_ = store.SetPersistence(mockPersistence)
		mockPersistence.saveCalls.Store(0) // Reset after SetPersistence load

		// Add a run (triggers scheduleSave)
		store.Add(PatrolRunRecord{ID: "run-1"})

		// Wait for debounce
		time.Sleep(100 * time.Millisecond)
		synctest.Wait()

		if mockPersistence.saveCalls.Load() < 1 {
			t.Errorf("Expected at least 1 save call after debounce, got %d", mockPersistence.saveCalls.Load())
		}
	})
}

func TestPatrolRunHistoryStore_ScheduleSave_StopsExistingTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := NewPatrolRunHistoryStore(10)
		store.saveDebounce = 50 * time.Millisecond

		mockPersistence := &mockPatrolHistoryPersistence{}
		_ = store.SetPersistence(mockPersistence)
		mockPersistence.saveCalls.Store(0)

		store.Add(PatrolRunRecord{ID: "run-1"})
		store.Add(PatrolRunRecord{ID: "run-2"})

		time.Sleep(120 * time.Millisecond)
		synctest.Wait()

		if mockPersistence.saveCalls.Load() != 1 {
			t.Errorf("expected 1 save call after reschedule, got %d", mockPersistence.saveCalls.Load())
		}
	})
}

func TestPatrolRunHistoryStore_ScheduleSave_Cancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := NewPatrolRunHistoryStore(10)
		store.saveDebounce = 50 * time.Millisecond

		mockPersistence := &mockPatrolHistoryPersistence{}
		_ = store.SetPersistence(mockPersistence)
		mockPersistence.saveCalls.Store(0)

		store.Add(PatrolRunRecord{ID: "run-1"})

		store.mu.Lock()
		store.savePending = false
		store.mu.Unlock()

		time.Sleep(120 * time.Millisecond)
		synctest.Wait()

		if mockPersistence.saveCalls.Load() != 0 {
			t.Errorf("expected no save calls after cancellation, got %d", mockPersistence.saveCalls.Load())
		}
	})
}

func TestPatrolRunHistoryStore_ScheduleSave_Error(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := NewPatrolRunHistoryStore(10)
		store.saveDebounce = 50 * time.Millisecond

		mockPersistence := &mockPatrolHistoryPersistence{saveErr: errors.New("save failed")}
		_ = store.SetPersistence(mockPersistence)
		mockPersistence.saveCalls.Store(0)

		store.Add(PatrolRunRecord{ID: "run-1"})

		time.Sleep(120 * time.Millisecond)
		synctest.Wait()

		if mockPersistence.saveCalls.Load() < 1 {
			t.Errorf("expected save to be attempted, got %d calls", mockPersistence.saveCalls.Load())
		}
	})
}

func TestPatrolRunHistoryStore_ScheduleSave_NoPersistence(t *testing.T) {
	t.Parallel()
	store := NewPatrolRunHistoryStore(10)

	// Add without persistence - should not panic
	store.Add(PatrolRunRecord{ID: "run-1"})

	// Give time for any potential async operation
	time.Sleep(10 * time.Millisecond)

	// No error or panic is success
}

func TestPatrolHistoryPersistenceAdapter_SaveAndLoad(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	persistence := config.NewConfigPersistence(tmp)

	adapter := NewPatrolHistoryPersistenceAdapter(persistence)
	if adapter == nil {
		t.Fatal("expected adapter to be created")
	}

	runs := []PatrolRunRecord{
		{
			ID:                        "run-1",
			StartedAt:                 time.Now().Add(-2 * time.Minute),
			CompletedAt:               time.Now().Add(-1 * time.Minute),
			Duration:                  time.Minute,
			Type:                      "manual",
			ScopeResourceIDs:          []string{"node-1"},
			EffectiveScopeResourceIDs: []string{"node-1", "qemu/101"},
			ResourcesChecked:          10,
			NodesChecked:              2,
			GuestsChecked:             5,
			DockerChecked:             1,
			StorageChecked:            1,
			HostsChecked:              0,
			TrueNASChecked:            1,
			PBSChecked:                0,
			NewFindings:               1,
			ExistingFindings:          2,
			ResolvedFindings:          1,
			FindingsSummary:           "summary",
			FindingIDs:                []string{"f1", "f2"},
			ErrorCount:                0,
			Status:                    "ok",
			AIAnalysis:                "analysis",
			InputTokens:               100,
			OutputTokens:              200,
		},
	}

	if err := adapter.SavePatrolRunHistory(runs); err != nil {
		t.Fatalf("save failed: %v", err)
	}

	loaded, err := adapter.LoadPatrolRunHistory()
	if err != nil {
		t.Fatalf("load failed: %v", err)
	}
	if len(loaded) != 1 || loaded[0].ID != "run-1" {
		t.Fatalf("unexpected loaded runs: %+v", loaded)
	}
	if loaded[0].Duration != runs[0].Duration {
		t.Fatalf("expected duration %v, got %v", runs[0].Duration, loaded[0].Duration)
	}
	if strings.Join(loaded[0].EffectiveScopeResourceIDs, ",") != strings.Join(runs[0].EffectiveScopeResourceIDs, ",") {
		t.Fatalf("expected effective scope IDs %v, got %v", runs[0].EffectiveScopeResourceIDs, loaded[0].EffectiveScopeResourceIDs)
	}
	if loaded[0].TrueNASChecked != runs[0].TrueNASChecked {
		t.Fatalf("expected TrueNASChecked=%d, got %d", runs[0].TrueNASChecked, loaded[0].TrueNASChecked)
	}
}

func TestPatrolHistoryPersistenceAdapter_PreservesEmptySnapshotsAndParityFields(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	persistence := config.NewConfigPersistence(tmp)
	adapter := NewPatrolHistoryPersistenceAdapter(persistence)

	runs := []PatrolRunRecord{
		{
			ID:                        "run-empty",
			StartedAt:                 time.Now().Add(-2 * time.Minute),
			CompletedAt:               time.Now().Add(-1 * time.Minute),
			Duration:                  time.Minute,
			Type:                      "scoped",
			TriggerReason:             "alert_fired",
			ScopeResourceIDs:          []string{"seed-resource"},
			EffectiveScopeResourceIDs: []string{},
			ScopeResourceTypes:        []string{"vm"},
			ResourcesChecked:          2,
			GuestsChecked:             2,
			TrueNASChecked:            1,
			PMGChecked:                1,
			NewFindings:               0,
			ExistingFindings:          1,
			RejectedFindings:          1,
			ResolvedFindings:          0,
			FindingsSummary:           "Nothing matched",
			FindingIDs:                []string{},
			ErrorCount:                0,
			Status:                    "healthy",
			ErrorSummary:              "Selected model does not support Patrol tools",
			ErrorDetail:               "provider rejected tool_choice",
			TriageFlags:               3,
			TriageSkippedLLM:          true,
		},
	}

	if err := adapter.SavePatrolRunHistory(runs); err != nil {
		t.Fatalf("save failed: %v", err)
	}

	loaded, err := adapter.LoadPatrolRunHistory()
	if err != nil {
		t.Fatalf("load failed: %v", err)
	}
	if len(loaded) != 1 {
		t.Fatalf("expected one loaded run, got %d", len(loaded))
	}
	if loaded[0].EffectiveScopeResourceIDs == nil {
		t.Fatal("expected explicit empty effective scope ids to survive persistence")
	}
	if len(loaded[0].EffectiveScopeResourceIDs) != 0 {
		t.Fatalf("expected empty effective scope ids, got %v", loaded[0].EffectiveScopeResourceIDs)
	}
	if loaded[0].FindingIDs == nil {
		t.Fatal("expected explicit empty finding ids to survive persistence")
	}
	if len(loaded[0].FindingIDs) != 0 {
		t.Fatalf("expected empty finding ids, got %v", loaded[0].FindingIDs)
	}
	if loaded[0].PMGChecked != 1 {
		t.Fatalf("expected PMGChecked=1, got %d", loaded[0].PMGChecked)
	}
	if loaded[0].TrueNASChecked != 1 {
		t.Fatalf("expected TrueNASChecked=1, got %d", loaded[0].TrueNASChecked)
	}
	if loaded[0].RejectedFindings != 1 {
		t.Fatalf("expected RejectedFindings=1, got %d", loaded[0].RejectedFindings)
	}
	if loaded[0].TriageFlags != 3 {
		t.Fatalf("expected TriageFlags=3, got %d", loaded[0].TriageFlags)
	}
	if !loaded[0].TriageSkippedLLM {
		t.Fatal("expected TriageSkippedLLM to survive persistence")
	}
	if loaded[0].ErrorSummary != "Selected model does not support Patrol tools" {
		t.Fatalf("expected ErrorSummary to survive persistence, got %q", loaded[0].ErrorSummary)
	}
	if strings.Contains(loaded[0].ErrorDetail, "tool_choice") {
		t.Fatalf("expected ErrorDetail to serialize safe classified detail, got %q", loaded[0].ErrorDetail)
	}
	if !strings.Contains(loaded[0].ErrorDetail, "Provider rejected Patrol tool calls") {
		t.Fatalf("expected ErrorDetail to preserve actionable provider classification, got %q", loaded[0].ErrorDetail)
	}
}

func TestPatrolHistoryPersistenceAdapter_LoadError(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	persistence := config.NewConfigPersistence(tmp)
	adapter := NewPatrolHistoryPersistenceAdapter(persistence)

	badPath := filepath.Join(tmp, "ai_patrol_runs.json")
	if err := os.Mkdir(badPath, 0700); err != nil {
		t.Fatalf("failed to create directory at %s: %v", badPath, err)
	}

	if _, err := adapter.LoadPatrolRunHistory(); err == nil {
		t.Fatal("expected error when patrol runs path is a directory")
	}
}

func TestPatrolRunHistoryStoreServiceShutdown(t *testing.T) {
	store := NewPatrolRunHistoryStore(10)
	store.saveDebounce = time.Hour
	persistence := &mockPatrolHistoryPersistence{}
	if err := store.SetPersistence(persistence); err != nil {
		t.Fatal(err)
	}
	service := &Service{patrolService: &PatrolService{runHistoryStore: store}}
	store.Add(PatrolRunRecord{ID: "queued"})
	service.Stop()
	store.Add(PatrolRunRecord{ID: "late"})
	service.Stop()
	if calls := persistence.saveCalls.Load(); calls != 1 {
		t.Fatalf("history writes = %d, want one final write", calls)
	}
	if len(persistence.runs) != 1 || persistence.runs[0].ID != "queued" {
		t.Fatal("shutdown did not persist the queued snapshot")
	}
	if _, _, attached := store.GetPersistenceStatus(); attached {
		t.Fatal("stopped service retained tenant persistence")
	}
}

type blockedHistoryWrite struct {
	mockPatrolHistoryPersistence
	started chan struct{}
	release chan struct{}
}

func (p *blockedHistoryWrite) SavePatrolRunHistory(runs []PatrolRunRecord) error {
	if len(runs) == 1 {
		close(p.started)
		<-p.release
	}
	return p.mockPatrolHistoryPersistence.SavePatrolRunHistory(runs)
}

func TestPatrolRunHistoryStoreDrainsActiveSaveBeforeFinalSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := NewPatrolRunHistoryStore(10)
		p := &blockedHistoryWrite{started: make(chan struct{}), release: make(chan struct{})}
		if err := store.SetPersistence(p); err != nil {
			t.Fatal(err)
		}
		store.Add(PatrolRunRecord{ID: "first"})
		<-p.started
		store.Add(PatrolRunRecord{ID: "last"})
		done := make(chan error, 1)
		go func() { done <- store.closePersistence() }()
		synctest.Wait()
		if len(done) != 0 {
			t.Error("shutdown returned with a save still running")
		}
		close(p.release)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if len(p.runs) != 2 || p.runs[0].ID != "last" {
			t.Fatal("shutdown lost the newest history")
		}
	})
}
