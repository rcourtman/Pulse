package eventlog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testActiveEvent(t *testing.T, eventType, alertID string, startedAt, occurredAt time.Time, value float64) Event {
	t.Helper()
	snapshot, err := json.Marshal(map[string]any{
		"id":        alertID,
		"startTime": startedAt,
		"lastSeen":  occurredAt,
		"value":     value,
	})
	if err != nil {
		t.Fatal(err)
	}
	return Event{
		Type:       eventType,
		AlertID:    alertID,
		OccurredAt: occurredAt,
		Snapshot:   snapshot,
	}
}

func TestLifecycleEventsTransactionallyProjectActiveState(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	startedAt := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Hour)

	if err := store.AppendDurable(testActiveEvent(t, TypeFired, "alert-1", startedAt, startedAt, 91)); err != nil {
		t.Fatalf("append fired: %v", err)
	}
	initialized, err := store.ActiveStateInitialized()
	if err != nil || !initialized {
		t.Fatalf("ActiveStateInitialized = %v, %v; want true, nil", initialized, err)
	}
	active, err := store.LoadActiveState()
	if err != nil || len(active) != 1 {
		t.Fatalf("LoadActiveState = %+v, %v; want one alert", active, err)
	}
	if active[0].AlertID != "alert-1" || !active[0].OccurrenceStartedAt.Equal(startedAt) {
		t.Fatalf("active state = %+v", active[0])
	}

	acknowledgedAt := startedAt.Add(10 * time.Minute)
	if err := store.AppendDurable(testActiveEvent(t, TypeAcknowledged, "alert-1", startedAt, acknowledgedAt, 96)); err != nil {
		t.Fatalf("append acknowledgement: %v", err)
	}
	active, err = store.LoadActiveState()
	if err != nil || len(active) != 1 {
		t.Fatalf("active state after acknowledgement = %+v, %v", active, err)
	}
	var acknowledged map[string]any
	if err := json.Unmarshal(active[0].Snapshot, &acknowledged); err != nil {
		t.Fatal(err)
	}
	if acknowledged["value"] != float64(96) {
		t.Fatalf("acknowledged snapshot value = %v, want 96", acknowledged["value"])
	}

	if err := store.AppendDurable(testActiveEvent(t, TypeResolved, "alert-1", startedAt, acknowledgedAt.Add(time.Minute), 40)); err != nil {
		t.Fatalf("append resolution: %v", err)
	}
	active, err = store.LoadActiveState()
	if err != nil || len(active) != 0 {
		t.Fatalf("active state after resolution = %+v, %v; want empty", active, err)
	}
}

func TestDelayedResolutionCannotDeleteNewerOccurrence(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	oldStart := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Hour)
	newStart := oldStart.Add(time.Hour)

	if err := store.AppendDurable(testActiveEvent(t, TypeFired, "reused-alert", oldStart, oldStart, 91)); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendDurable(testActiveEvent(t, TypeFired, "reused-alert", newStart, newStart, 94)); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendDurable(testActiveEvent(t, TypeResolved, "reused-alert", oldStart, newStart.Add(time.Minute), 20)); err != nil {
		t.Fatal(err)
	}

	active, err := store.LoadActiveState()
	if err != nil || len(active) != 1 {
		t.Fatalf("LoadActiveState = %+v, %v; want newer occurrence", active, err)
	}
	if !active[0].OccurrenceStartedAt.Equal(newStart) {
		t.Fatalf("remaining occurrence = %v, want %v", active[0].OccurrenceStartedAt, newStart)
	}
}

func TestStaleCheckpointCannotOverwriteLifecycleTransaction(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	startedAt := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Hour)
	activeEvent := testActiveEvent(t, TypeFired, "cas-alert", startedAt, startedAt, 91)
	initial := ActiveStateSnapshot{
		AlertID:             activeEvent.AlertID,
		OccurrenceStartedAt: startedAt,
		Snapshot:            activeEvent.Snapshot,
	}
	if err := store.ReplaceActiveState([]ActiveStateSnapshot{initial}); err != nil {
		t.Fatal(err)
	}
	revision, err := store.ActiveStateRevision()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AppendDurable(testActiveEvent(t, TypeResolved, "cas-alert", startedAt, startedAt.Add(time.Minute), 20)); err != nil {
		t.Fatal(err)
	}

	replaced, err := store.ReplaceActiveStateIfRevision([]ActiveStateSnapshot{initial}, revision)
	if err != nil {
		t.Fatal(err)
	}
	if replaced {
		t.Fatal("stale checkpoint replaced a newer lifecycle transaction")
	}
	active, err := store.LoadActiveState()
	if err != nil || len(active) != 0 {
		t.Fatalf("active state = %+v, %v; resolved alert was resurrected", active, err)
	}
}

func TestReplaceActiveStateIfRevisionSkipsUnchangedCheckpoints(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(store.Close)

	walSize := func() int64 {
		info, err := os.Stat(filepath.Join(dir, eventLogFileName+"-wal"))
		if os.IsNotExist(err) {
			return 0
		}
		if err != nil {
			t.Fatalf("stat wal: %v", err)
		}
		return info.Size()
	}

	// Empty idle set: first checkpoint initializes and marks checkpoint complete.
	rev0, err := store.ActiveStateRevision()
	if err != nil {
		t.Fatalf("ActiveStateRevision: %v", err)
	}
	replaced, err := store.ReplaceActiveStateIfRevision(nil, rev0)
	if err != nil || !replaced {
		t.Fatalf("initial empty checkpoint = (%v, %v), want (true, nil)", replaced, err)
	}
	complete, err := store.ActiveCheckpointComplete()
	if err != nil || !complete {
		t.Fatalf("ActiveCheckpointComplete = (%v, %v), want (true, nil)", complete, err)
	}
	rev1, err := store.ActiveStateRevision()
	if err != nil || rev1 <= rev0 {
		t.Fatalf("revision after initial checkpoint = %d (before %d), err = %v", rev1, rev0, err)
	}
	walAfterInit := walSize()

	// Repeated empty checkpoints must roll back read-only with no WAL writes or revision churn.
	for i := 0; i < 3; i++ {
		replaced, err = store.ReplaceActiveStateIfRevision(nil, rev1)
		if err != nil || !replaced {
			t.Fatalf("unchanged empty checkpoint #%d = (%v, %v), want (true, nil)", i+1, replaced, err)
		}
	}
	revAfterIdle, err := store.ActiveStateRevision()
	if err != nil || revAfterIdle != rev1 {
		t.Fatalf("revision after unchanged empty checkpoints = %d, want %d (err=%v)", revAfterIdle, rev1, err)
	}
	if got := walSize(); got != walAfterInit {
		t.Fatalf("WAL grew on unchanged empty checkpoints: %d -> %d bytes", walAfterInit, got)
	}

	// Non-empty active set: first write persists rows; identical set in different slice order skips.
	startedAt := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	snapA := ActiveStateSnapshot{
		AlertID:             "alert-a",
		OccurrenceStartedAt: startedAt,
		UpdatedAt:           startedAt.Add(time.Minute),
		Snapshot:            testActiveEvent(t, TypeFired, "alert-a", startedAt, startedAt, 88).Snapshot,
	}
	snapB := ActiveStateSnapshot{
		AlertID:             "alert-b",
		OccurrenceStartedAt: startedAt,
		UpdatedAt:           startedAt.Add(time.Minute),
		Snapshot:            testActiveEvent(t, TypeFired, "alert-b", startedAt, startedAt, 92).Snapshot,
	}
	replaced, err = store.ReplaceActiveStateIfRevision([]ActiveStateSnapshot{snapB, snapA}, rev1)
	if err != nil || !replaced {
		t.Fatalf("non-empty checkpoint = (%v, %v), want (true, nil)", replaced, err)
	}
	rev2, err := store.ActiveStateRevision()
	if err != nil || rev2 <= rev1 {
		t.Fatalf("revision after non-empty checkpoint = %d, want > %d (err=%v)", rev2, rev1, err)
	}
	beforeRows, err := store.LoadActiveState()
	if err != nil || len(beforeRows) != 2 {
		t.Fatalf("LoadActiveState = (%d rows, %v), want 2", len(beforeRows), err)
	}
	walAfterWrite := walSize()

	snapAUpdatedClock := snapA
	snapAUpdatedClock.UpdatedAt = startedAt.Add(10 * time.Minute)
	snapBUpdatedClock := snapB
	snapBUpdatedClock.UpdatedAt = startedAt.Add(10 * time.Minute)
	replaced, err = store.ReplaceActiveStateIfRevision([]ActiveStateSnapshot{snapAUpdatedClock, snapBUpdatedClock}, rev2)
	if err != nil || !replaced {
		t.Fatalf("unchanged non-empty checkpoint = (%v, %v), want (true, nil)", replaced, err)
	}
	revAfterSame, err := store.ActiveStateRevision()
	if err != nil || revAfterSame != rev2 {
		t.Fatalf("revision after unchanged non-empty checkpoint = %d, want %d (err=%v)", revAfterSame, rev2, err)
	}
	if got := walSize(); got != walAfterWrite {
		t.Fatalf("WAL grew on unchanged non-empty checkpoint: %d -> %d bytes", walAfterWrite, got)
	}
	afterRows, err := store.LoadActiveState()
	if err != nil || len(afterRows) != 2 {
		t.Fatalf("LoadActiveState after unchanged = (%d rows, %v), want 2", len(afterRows), err)
	}
	if !afterRows[0].UpdatedAt.Equal(beforeRows[0].UpdatedAt) || !afterRows[1].UpdatedAt.Equal(beforeRows[1].UpdatedAt) {
		t.Fatalf("unchanged checkpoint overwrote UpdatedAt: before=%+v after=%+v", beforeRows, afterRows)
	}

	// Mutating a snapshot field still writes and advances revision.
	snapBMutated := snapB
	snapBMutated.Snapshot = testActiveEvent(t, TypeFired, "alert-b", startedAt, startedAt.Add(5*time.Minute), 97).Snapshot
	replaced, err = store.ReplaceActiveStateIfRevision([]ActiveStateSnapshot{snapA, snapBMutated}, rev2)
	if err != nil || !replaced {
		t.Fatalf("mutated checkpoint = (%v, %v), want (true, nil)", replaced, err)
	}
	rev3, err := store.ActiveStateRevision()
	if err != nil || rev3 <= rev2 {
		t.Fatalf("revision after mutated checkpoint = %d, want > %d (err=%v)", rev3, rev2, err)
	}
}

func TestReplaceActiveStateIfRevisionCompletesCheckpointAfterLifecycleOnlyInit(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	startedAt := time.Now().UTC().Truncate(time.Second).Add(-30 * time.Minute)
	fired := testActiveEvent(t, TypeFired, "lifecycle-only", startedAt, startedAt, 95)
	if err := store.AppendDurable(fired); err != nil {
		t.Fatalf("AppendDurable: %v", err)
	}
	complete, err := store.ActiveCheckpointComplete()
	if err != nil || complete {
		t.Fatalf("ActiveCheckpointComplete before first full checkpoint = (%v, %v), want (false, nil)", complete, err)
	}
	revBefore, err := store.ActiveStateRevision()
	if err != nil {
		t.Fatalf("ActiveStateRevision: %v", err)
	}

	// Even though alert_active_state already holds the fired row, the first full
	// checkpoint must still record active_state_checkpoint_complete='1'.
	snap := ActiveStateSnapshot{
		AlertID:             fired.AlertID,
		OccurrenceStartedAt: startedAt,
		Snapshot:            fired.Snapshot,
	}
	replaced, err := store.ReplaceActiveStateIfRevision([]ActiveStateSnapshot{snap}, revBefore)
	if err != nil || !replaced {
		t.Fatalf("first full checkpoint = (%v, %v), want (true, nil)", replaced, err)
	}
	complete, err = store.ActiveCheckpointComplete()
	if err != nil || !complete {
		t.Fatalf("ActiveCheckpointComplete after first full checkpoint = (%v, %v), want (true, nil)", complete, err)
	}
	revAfterComplete, err := store.ActiveStateRevision()
	if err != nil || revAfterComplete <= revBefore {
		t.Fatalf("revision after completing checkpoint = %d, want > %d (err=%v)", revAfterComplete, revBefore, err)
	}

	// Now that the full checkpoint marker is durable, the next identical call skips.
	replaced, err = store.ReplaceActiveStateIfRevision([]ActiveStateSnapshot{snap}, revAfterComplete)
	if err != nil || !replaced {
		t.Fatalf("second identical checkpoint = (%v, %v), want (true, nil)", replaced, err)
	}
	revAfterSkip, err := store.ActiveStateRevision()
	if err != nil || revAfterSkip != revAfterComplete {
		t.Fatalf("revision after skipped checkpoint = %d, want %d (err=%v)", revAfterSkip, revAfterComplete, err)
	}
}

// Whether people last heard that a critical alert eased has to survive control
// events: an escalation sets it, and a late event must not bring back the older one.
func TestCriticalNoticeSurvivesControlEvents(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	start := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Hour)
	add := func(kind string, seen, notified time.Duration, notice string) {
		t.Helper()
		snapshot, err := json.Marshal(map[string]any{"id": "disk", "startTime": start, "lastSeen": start.Add(seen),
			"lastNotified": start.Add(notified), "criticalNotice": notice})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.AppendDurable(Event{Type: kind, AlertID: "disk", OccurredAt: start.Add(seen), Snapshot: snapshot}); err != nil {
			t.Fatal(err)
		}
	}
	saved := func(want string) {
		t.Helper()
		active, err := store.LoadActiveState()
		if err != nil || len(active) != 1 {
			t.Fatalf("LoadActiveState = %+v, %v", active, err)
		}
		var got struct {
			CriticalNotice string `json:"criticalNotice"`
		}
		if err := json.Unmarshal(active[0].Snapshot, &got); err != nil || got.CriticalNotice != want {
			t.Fatalf("saved %q, %v; want %q", got.CriticalNotice, err, want)
		}
	}
	add(TypeFired, 0, 0, "sent")
	add(TypeEscalated, 0, 0, "eased")
	saved("eased")
	add(TypeSnoozed, 2*time.Minute, -time.Minute, "sent")
	saved("eased")
	add(TypeSnoozed, 3*time.Minute, 3*time.Minute, "sent")
	saved("sent")
}
