package alerts

// Parity: the event-log history projection must reproduce the JSON-backed
// history manager's output for the same lifecycle run
// (docs/ALERT_ENGINE_EVOLUTION.md — the event log becomes the sole history
// authority only once this holds). The JSON history characterizes the
// projection: a divergence is a projection bug unless investigation proves
// a history-manager defect, which is then fixed first.

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/eventlog"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationaltrust"
)

func TestHistoryProjectionIncrementalReadersPreserveChronologyAndIsolation(t *testing.T) {
	t.Parallel()
	m := newHistoryParityManager(t)
	store := m.eventLogStore()
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	appendEvent := func(kind, id string, occurred time.Time, value float64) {
		t.Helper()
		snapshot, err := json.Marshal(Alert{ID: id, ResourceID: "vm-" + id, StartTime: at, LastSeen: occurred, Value: value})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.AppendDurable(eventlog.Event{Type: kind, AlertID: id, OccurredAt: occurred, Snapshot: snapshot}); err != nil {
			t.Fatal(err)
		}
	}
	read := func() []Alert {
		t.Helper()
		result, ok := m.AlertHistoryFromEvents(time.Time{}, 0)
		if !ok {
			t.Fatal("history unavailable")
		}
		return result
	}
	compareFresh := func() {
		t.Helper()
		incremental := read()
		m.historyProjectionMu.Lock()
		m.historyProjection = nil
		m.historyProjectionMu.Unlock()
		if fresh := read(); !reflect.DeepEqual(incremental, fresh) {
			t.Fatalf("incremental history differs from a complete chronological replay:\n%+v\n%+v", incremental, fresh)
		}
	}
	appendEvent(eventlog.TypeFired, "one", at, 90)
	first := read()
	first[0].Value = -1
	if got := read(); got[0].Value != 90 {
		t.Fatal("caller mutation contaminated the durable history fold")
	}
	appendEvent(eventlog.TypeResolved, "one", at.Add(2*time.Minute), 30)
	compareFresh()
	// A delayed earlier event must be placed before the resolution, not
	// overwrite it just because its durable insertion ID is newer.
	appendEvent(eventlog.TypeFired, "one", at.Add(time.Minute), 99)
	compareFresh()
	if got := read(); got[0].Value != 30 {
		t.Fatalf("late event replaced the later resolution: %+v", got)
	}
	if err := store.AppendDurable(eventlog.Event{Type: eventlog.TypeHistoryCleared, OccurredAt: at.Add(3 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if got := read(); len(got) != 0 {
		t.Fatalf("clear left cached occurrences: %+v", got)
	}
	appendEvent(eventlog.TypeFired, "two", at.Add(4*time.Minute), 85)
	compareFresh()
	if _, ok := m.AlertHistoryFromEvents(at.Add(4*time.Minute), 5); !ok {
		t.Fatal("windowed history unavailable")
	}
	want := read()
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, ok := m.AlertHistoryFromEvents(time.Time{}, 5)
			if !ok || !reflect.DeepEqual(got, want) {
				t.Errorf("concurrent history: %+v, available=%v", got, ok)
			}
			if len(got) > 0 {
				got[0].Value = -2
			}
		}()
	}
	wg.Wait()
	if got := read(); !reflect.DeepEqual(got, want) {
		t.Fatal("parallel callers contaminated the retained fold")
	}
}

func newHistoryParityManager(t *testing.T) *Manager {
	t.Helper()
	m := NewManagerWithDataDir(t.TempDir())
	t.Cleanup(m.Stop)
	m.UpdateConfig(contractTestConfig(m))
	store, err := eventlog.OpenInMemory()
	if err != nil {
		t.Fatalf("open in-memory event log: %v", err)
	}
	m.SetEventLog(store)
	t.Cleanup(func() { m.SetEventLog(nil) })
	return m
}

// assertHistoryParity compares the projection against the JSON history on
// the fields the history API exposes.
func assertHistoryParity(t *testing.T, m *Manager) {
	t.Helper()
	// Read the JSON-backed side directly: GetAlertHistory itself now
	// returns the projection, so going through it would compare the
	// projection with itself.
	legacy := m.applyCurrentNodeDisplayNames(canonicalizeAlertHistoryForOutput(m.historyManager.GetAllHistory(0)))
	projected, ok := m.AlertHistoryFromEvents(time.Time{}, 0)
	if !ok {
		t.Fatal("projection unavailable despite an enabled event log")
	}
	if len(projected) != len(legacy) {
		t.Fatalf("projection has %d entries, JSON history has %d\nprojected: %+v\nlegacy: %+v",
			len(projected), len(legacy), summarizeHistory(projected), summarizeHistory(legacy))
	}
	for i := range legacy {
		l, p := legacy[i], projected[i]
		if l.ID != p.ID {
			t.Errorf("entry %d: ID diverges: legacy=%q projected=%q", i, l.ID, p.ID)
			continue
		}
		if l.ResourceID != p.ResourceID {
			t.Errorf("entry %d (%s): ResourceID legacy=%q projected=%q", i, l.ID, l.ResourceID, p.ResourceID)
		}
		if l.Level != p.Level {
			t.Errorf("entry %d (%s): Level legacy=%q projected=%q", i, l.ID, l.Level, p.Level)
		}
		if !l.StartTime.Truncate(time.Second).Equal(p.StartTime.Truncate(time.Second)) {
			t.Errorf("entry %d (%s): StartTime legacy=%v projected=%v", i, l.ID, l.StartTime, p.StartTime)
		}
		if l.Acknowledged != p.Acknowledged {
			t.Errorf("entry %d (%s): Acknowledged legacy=%v projected=%v", i, l.ID, l.Acknowledged, p.Acknowledged)
		}
		if l.Value != p.Value {
			t.Errorf("entry %d (%s): Value legacy=%v projected=%v", i, l.ID, l.Value, p.Value)
		}
		if l.ResourceName != p.ResourceName {
			t.Errorf("entry %d (%s): ResourceName legacy=%q projected=%q", i, l.ID, l.ResourceName, p.ResourceName)
		}
		if l.Node != p.Node {
			t.Errorf("entry %d (%s): Node legacy=%q projected=%q", i, l.ID, l.Node, p.Node)
		}
		if l.Message != p.Message {
			t.Errorf("entry %d (%s): Message legacy=%q projected=%q", i, l.ID, l.Message, p.Message)
		}
		if l.Type != p.Type {
			t.Errorf("entry %d (%s): Type legacy=%q projected=%q", i, l.ID, l.Type, p.Type)
		}
		// The two sides stamp resolve-time LastSeen at slightly different
		// instants; hold them within a small tolerance.
		if delta := l.LastSeen.Sub(p.LastSeen); delta > 2*time.Second || delta < -2*time.Second {
			t.Errorf("entry %d (%s): LastSeen legacy=%v projected=%v", i, l.ID, l.LastSeen, p.LastSeen)
		}
	}
}

func summarizeHistory(entries []Alert) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.ID+"@"+e.StartTime.Format(time.RFC3339))
	}
	return out
}

func TestHistoryProjectionParityActiveAlert(t *testing.T) {
	t.Parallel()
	m := newHistoryParityManager(t)
	contractRaiseGuestCPUAlert(t, m, "hp-vm-1", 95)
	assertHistoryParity(t, m)
}

func TestHistoryProjectionParityResolvedAlert(t *testing.T) {
	t.Parallel()
	m := newHistoryParityManager(t)
	cfg := m.GetConfig()
	contractRaiseGuestCPUAlert(t, m, "hp-vm-2", 95)
	// A clearing observation resolves through the real evaluation path.
	m.checkMetric("hp-vm-2", "Contract VM hp-vm-2", "node1", "inst1", "guest", "cpu", 50, cfg.GuestDefaults.CPU, nil)
	assertHistoryParity(t, m)
}

func TestHistoryProjectionParityAcknowledgedAlert(t *testing.T) {
	t.Parallel()
	m := newHistoryParityManager(t)
	alert := contractRaiseGuestCPUAlert(t, m, "hp-vm-3", 95)
	if err := m.AcknowledgeAlert(alert.ID, "parity-user"); err != nil {
		t.Fatalf("acknowledge: %v", err)
	}
	assertHistoryParity(t, m)
}

func TestHistoryProjectionParityMultipleResources(t *testing.T) {
	t.Parallel()
	m := newHistoryParityManager(t)
	cfg := m.GetConfig()
	contractRaiseGuestCPUAlert(t, m, "hp-vm-4", 92)
	contractRaiseGuestCPUAlert(t, m, "hp-vm-5", 93)
	contractRaiseGuestCPUAlert(t, m, "hp-vm-6", 94)
	m.checkMetric("hp-vm-5", "Contract VM hp-vm-5", "node1", "inst1", "guest", "cpu", 40, cfg.GuestDefaults.CPU, nil)
	assertHistoryParity(t, m)
}

func TestHistoryProjectionParitySecondOccurrence(t *testing.T) {
	t.Parallel()
	m := newHistoryParityManager(t)
	cfg := m.GetConfig()

	contractRaiseGuestCPUAlert(t, m, "hp-vm-7", 95)
	m.checkMetric("hp-vm-7", "Contract VM hp-vm-7", "node1", "inst1", "guest", "cpu", 40, cfg.GuestDefaults.CPU, nil)

	// Age the resolved occurrence past the refire window in both the
	// manager's ledger and the core so the next trigger opens a genuinely
	// new occurrence (a new history row) instead of a reactivation.
	m.resolvedMutex.Lock()
	for key, record := range m.recentlyResolved {
		record.ResolvedTime = record.ResolvedTime.Add(-10 * time.Minute)
		m.recentlyResolved[key] = record
	}
	m.resolvedMutex.Unlock()
	m.mu.Lock()
	m.core.ShiftResolved(-10 * time.Minute)
	m.mu.Unlock()

	contractRaiseGuestCPUAlert(t, m, "hp-vm-7", 97)
	assertHistoryParity(t, m)
}

func TestHistoryProjectionWalksEveryLifecycleEventBeyondQueryCap(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	store, err := eventlog.OpenInMemory()
	if err != nil {
		t.Fatalf("open in-memory event log: %v", err)
	}
	m.SetEventLog(store)
	t.Cleanup(func() { m.SetEventLog(nil) })

	const occurrenceCount = 1205
	base := time.Now().Add(-occurrenceCount * time.Second).UTC()
	events := make([]eventlog.Event, 0, occurrenceCount)
	for i := 0; i < occurrenceCount; i++ {
		occurredAt := base.Add(time.Duration(i) * time.Second)
		id := fmt.Sprintf("history-cap-%04d", i)
		snapshot, marshalErr := json.Marshal(Alert{
			ID:           id,
			Type:         "cpu",
			Level:        AlertLevelWarning,
			ResourceID:   id,
			ResourceName: id,
			StartTime:    occurredAt,
			LastSeen:     occurredAt,
		})
		if marshalErr != nil {
			t.Fatalf("marshal fixture %d: %v", i, marshalErr)
		}
		events = append(events, eventlog.Event{
			OccurredAt: occurredAt,
			Type:       eventlog.TypeHistoryImported,
			AlertID:    id,
			Snapshot:   snapshot,
		})
	}
	if err := store.ImportEvents(events); err != nil {
		t.Fatalf("import history fixtures: %v", err)
	}

	projected, ok := m.AlertHistoryFromEvents(time.Time{}, 0)
	if !ok {
		t.Fatal("projection unavailable")
	}
	if len(projected) != occurrenceCount {
		t.Fatalf("projection returned %d occurrences, want %d", len(projected), occurrenceCount)
	}
	if projected[0].ID != "history-cap-1204" || projected[len(projected)-1].ID != "history-cap-0000" {
		t.Fatalf("projection order = %q ... %q, want newest through oldest",
			projected[0].ID, projected[len(projected)-1].ID)
	}

	limited, ok := m.AlertHistoryFromEvents(time.Time{}, 25)
	if !ok || len(limited) != 25 {
		t.Fatalf("limited projection = %d entries, ok=%v; want 25, true", len(limited), ok)
	}
	if limited[0].ID != "history-cap-1204" || limited[24].ID != "history-cap-1180" {
		t.Fatalf("limited projection order = %q ... %q", limited[0].ID, limited[24].ID)
	}
}

// Windowed and limited history reads are answered from the one shared
// full-history fold (#1803). Before, every read deep-copied the whole fold and
// every Since read re-decoded each snapshot in its window. These tests hold
// the shared answer equal to an independent walk of only the window's events,
// which is the original algorithm.

// referenceWindowedHistory is the original read path: a fresh fold of only
// the events the log's Since filter admits, the live overlay, then the sort.
func referenceWindowedHistory(t *testing.T, m *Manager, since time.Time, limit int) []Alert {
	t.Helper()
	type occurrence struct {
		alert      Alert
		firstEvent time.Time
	}
	occurrences := map[string]*occurrence{}
	var order []string
	err := m.eventLogStore().WalkOldest(eventlog.Filter{
		Types: []string{
			eventlog.TypeFired, eventlog.TypeRefired, eventlog.TypeResolved,
			eventlog.TypeAcknowledged, eventlog.TypeUnacknowledged,
			eventlog.TypeSnoozed, eventlog.TypeUnsnoozed, eventlog.TypeEscalated,
			eventlog.TypeHistoryImported, eventlog.TypeHistoryCleared,
		},
		Since: since,
	}, func(event eventlog.Event) error {
		if event.Type == eventlog.TypeHistoryCleared {
			occurrences = map[string]*occurrence{}
			order = order[:0]
			return nil
		}
		var snapshot Alert
		if len(event.Snapshot) == 0 || json.Unmarshal(event.Snapshot, &snapshot) != nil {
			return nil
		}
		key := historyOccurrenceKey(event.AlertID, &snapshot)
		occ, exists := occurrences[key]
		if !exists {
			occ = &occurrence{alert: snapshot, firstEvent: event.OccurredAt}
			occurrences[key] = occ
			order = append(order, key)
		} else {
			occ.alert = mergeHistoryAlertSnapshots(occ.alert, snapshot)
		}
		if event.Type == eventlog.TypeResolved && event.OccurredAt.After(occ.alert.LastSeen) {
			occ.alert.LastSeen = event.OccurredAt
		}
		return nil
	})
	if err != nil {
		t.Fatalf("reference walk: %v", err)
	}
	m.mu.RLock()
	var active []*Alert
	for storageKey, alert := range m.activeAlerts {
		exported := cloneAlertForOutput(alert)
		if exported.ID == "" {
			exported.ID = effectiveAlertID(alert, storageKey)
		}
		active = append(active, exported)
	}
	m.mu.RUnlock()
	for _, alert := range active {
		key := historyOccurrenceKey(alert.ID, alert)
		if occ, exists := occurrences[key]; exists {
			ack, ackTime, ackUser := occ.alert.Acknowledged, occ.alert.AckTime, occ.alert.AckUser
			occ.alert = *alert
			if ack && !occ.alert.Acknowledged {
				occ.alert.Acknowledged, occ.alert.AckTime, occ.alert.AckUser = true, ackTime, ackUser
			}
		} else if since.IsZero() || alert.StartTime.After(since) {
			occurrences[key] = &occurrence{alert: *alert, firstEvent: alert.StartTime}
			order = append(order, key)
		}
	}
	sort.SliceStable(order, func(i, j int) bool {
		return occurrences[order[i]].firstEvent.Before(occurrences[order[j]].firstEvent)
	})
	results := []Alert{}
	for i := len(order) - 1; i >= 0; i-- {
		if limit > 0 && len(results) >= limit {
			break
		}
		results = append(results, occurrences[order[i]].alert)
	}
	return m.applyCurrentNodeDisplayNames(canonicalizeAlertHistoryForOutput(results))
}

// recentHistoryParityBase anchors eventlog fixtures inside the 90-day
// retention window so background startup pruning does not drop test rows.
func recentHistoryParityBase() time.Time {
	return time.Now().UTC().Truncate(time.Second).Add(-48 * time.Hour)
}

// writeRandomHistory appends a lifecycle history with acknowledgements on
// both sides of window boundaries, out-of-order LastSeen values, uneven
// fractional seconds (so RFC3339Nano text order and time order can differ),
// same-instant events and a history clear. It returns every event time.
func writeRandomHistory(t *testing.T, m *Manager, seed int64, base time.Time) []time.Time {
	t.Helper()
	rng := rand.New(rand.NewSource(seed))
	store := m.eventLogStore()
	kinds := []string{
		eventlog.TypeFired, eventlog.TypeRefired, eventlog.TypeAcknowledged,
		eventlog.TypeUnacknowledged, eventlog.TypeSnoozed, eventlog.TypeEscalated, eventlog.TypeResolved,
	}
	fractions := []time.Duration{0, 500 * time.Millisecond, 50 * time.Millisecond, 123456789}
	var times []time.Time
	events := make([]eventlog.Event, 0, 120)
	at := base
	for i := 0; i < 120; i++ {
		if rng.Intn(4) != 0 {
			at = at.Add(time.Duration(rng.Intn(3)) * time.Second)
		}
		occurred := at.Add(fractions[rng.Intn(len(fractions))])
		times = append(times, occurred)
		if i == 60 {
			events = append(events, eventlog.Event{Type: eventlog.TypeHistoryCleared, AlertID: "history", OccurredAt: occurred})
			continue
		}
		id := fmt.Sprintf("alert-%d", rng.Intn(5))
		snapshot := Alert{
			ID:         id,
			ResourceID: "vm-" + id,
			StartTime:  base.Add(time.Duration(rng.Intn(3)) * time.Hour),
			LastSeen:   occurred.Add(time.Duration(rng.Intn(240)-120) * time.Second),
			Value:      float64(i),
		}
		kind := kinds[rng.Intn(len(kinds))]
		if kind == eventlog.TypeAcknowledged || (kind != eventlog.TypeUnacknowledged && rng.Intn(5) == 0) {
			ackTime := occurred
			snapshot.Acknowledged, snapshot.AckTime, snapshot.AckUser = true, &ackTime, fmt.Sprintf("user-%d", i)
		}
		payload, err := json.Marshal(snapshot)
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, eventlog.Event{Type: kind, AlertID: id, OccurredAt: occurred, Snapshot: payload})
	}
	if err := store.ImportEvents(events); err != nil {
		t.Fatal(err)
	}
	return times
}

func TestWindowedHistoryMatchesAWalkOfOnlyTheWindow(t *testing.T) {
	for seed := int64(1); seed <= 25; seed++ {
		t.Run(fmt.Sprintf("seed-%d", seed), func(t *testing.T) {
			t.Parallel()
			m := newHistoryParityManager(t)
			base := recentHistoryParityBase()
			times := writeRandomHistory(t, m, seed, base)
			// Live overlay: one alert the log knows (with a fresh value) and
			// one it never saw fire.
			m.mu.Lock()
			m.activeAlerts["live-known"] = &Alert{ID: "alert-1", ResourceID: "vm-alert-1",
				StartTime: base.Add(time.Hour), LastSeen: times[len(times)-1], Value: 999}
			m.activeAlerts["live-new"] = &Alert{ID: "alert-new", ResourceID: "vm-new",
				StartTime: times[len(times)/2], LastSeen: times[len(times)-1], Value: 7}
			m.mu.Unlock()

			windows := []time.Time{{}, times[0].Add(-time.Hour), times[len(times)-1].Add(time.Hour)}
			for i := 0; i < len(times); i += 7 {
				windows = append(windows, times[i], times[i].Add(time.Nanosecond), times[i].Add(-time.Nanosecond))
			}
			for _, since := range windows {
				wantAll := referenceWindowedHistory(t, m, since, 0)
				for _, limit := range []int{0, 1, 3} {
					got, ok := m.AlertHistoryFromEvents(since, limit)
					if !ok {
						t.Fatal("history unavailable")
					}
					want := wantAll
					if limit > 0 && len(want) > limit {
						want = want[:limit]
					}
					if !reflect.DeepEqual(got, want) {
						t.Fatalf("since=%s limit=%d: shared fold differs from a walk of only the window\n got: %+v\nwant: %+v",
							since.Format(time.RFC3339Nano), limit, got, want)
					}
				}
			}
		})
	}
}

func TestWindowedHistoryReusesTheFullHistoryFold(t *testing.T) {
	t.Parallel()
	m := newHistoryParityManager(t)
	times := writeRandomHistory(t, m, 7, recentHistoryParityBase())
	if _, ok := m.AlertHistoryFromEvents(time.Time{}, 0); !ok {
		t.Fatal("history unavailable")
	}
	m.historyProjectionMu.Lock()
	full := m.historyProjection
	m.historyProjectionMu.Unlock()
	if full == nil {
		t.Fatal("a full-history read did not keep its fold")
	}
	for _, since := range []time.Time{times[10], times[90], times[len(times)-1]} {
		if _, ok := m.AlertHistoryFromEvents(since, 0); !ok {
			t.Fatal("history unavailable")
		}
		m.historyProjectionMu.Lock()
		current := m.historyProjection
		m.historyProjectionMu.Unlock()
		if current != full {
			t.Fatalf("a Since read at %s replaced the shared fold instead of reusing it", since)
		}
	}
}

func TestHistoryReadResultsDoNotAliasTheSharedFold(t *testing.T) {
	t.Parallel()
	m := newHistoryParityManager(t)
	base := recentHistoryParityBase()
	times := writeRandomHistory(t, m, 11, base)
	m.mu.Lock()
	m.activeAlerts["live-known"] = &Alert{ID: "alert-2", ResourceID: "vm-alert-2",
		StartTime: base.Add(2 * time.Hour), LastSeen: times[len(times)-1]}
	m.mu.Unlock()
	for _, since := range []time.Time{{}, times[30], times[100]} {
		first, _ := m.AlertHistoryFromEvents(since, 0)
		before := referenceWindowedHistory(t, m, since, 0)
		for i := range first {
			first[i].Value = -1
			first[i].LastSeen = time.Time{}
			if first[i].AckTime != nil {
				*first[i].AckTime = time.Time{}
			}
		}
		if again, _ := m.AlertHistoryFromEvents(since, 0); !reflect.DeepEqual(again, before) {
			t.Fatalf("since=%s: mutating a result changed the next read", since)
		}
	}
}

// A limited read copies only the rows it returns, not the whole fold.
func TestLimitedHistoryReadCopiesOnlyReturnedRows(t *testing.T) {
	// TotalAlloc is process-wide: unrelated parallel tests (and workers they
	// leave behind) otherwise count against this read's unchanged budget.
	// Keep the parent parallel, but measure alone in the same test binary,
	// retaining race instrumentation and the actual public read path.
	const childEnv = "PULSE_LIMITED_HISTORY_ALLOCATION_CHILD"
	const complete = "limited History allocation guard and full-copy control completed"
	if os.Getenv(childEnv) != "1" {
		t.Parallel()
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0],
			"-test.run=^TestLimitedHistoryReadCopiesOnlyReturnedRows$",
			"-test.count=1", "-test.v", "-test.timeout=45s")
		cmd.Env = append(os.Environ(), childEnv+"=1")
		output, err := cmd.CombinedOutput()
		t.Logf("isolated History allocation check:\n%s", output)
		if err != nil || !strings.Contains(string(output), complete) {
			t.Fatalf("isolated History allocation guard/control did not complete: %v", err)
		}
		return
	}
	m := newHistoryParityManager(t)
	store := m.eventLogStore()
	at := recentHistoryParityBase()
	const totalRows = 400
	metadata := map[string]interface{}{}
	for i := 0; i < 12; i++ {
		metadata[fmt.Sprintf("key-%d", i)] = fmt.Sprintf("value-%d-with-some-detail", i)
	}
	events := make([]eventlog.Event, 0, totalRows)
	for i := 0; i < totalRows; i++ {
		occurred := at.Add(time.Duration(i) * time.Minute)
		snapshot, err := json.Marshal(Alert{ID: fmt.Sprintf("alert-%d", i), ResourceID: "vm", StartTime: occurred,
			LastSeen: occurred, Message: "disk usage above threshold on a long resource name", Metadata: metadata})
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, eventlog.Event{Type: eventlog.TypeFired, AlertID: fmt.Sprintf("alert-%d", i),
			OccurredAt: occurred, Snapshot: snapshot})
	}
	if err := store.ImportEvents(events); err != nil {
		t.Fatal(err)
	}
	allocated := func(limit int) uint64 {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		want := totalRows
		if limit > 0 {
			want = limit
		}
		if got, ok := m.AlertHistoryFromEvents(time.Time{}, limit); !ok || len(got) != want {
			t.Fatalf("history read with limit %d failed", limit)
		}
		runtime.ReadMemStats(&after)
		return after.TotalAlloc - before.TotalAlloc
	}
	allocated(0) // build the shared fold
	everything, ten := allocated(0), allocated(10)
	t.Logf("limited read: %d bytes; all %d rows: %d bytes", ten, totalRows, everything)
	if ten*5 > everything {
		t.Fatalf("a 10-row read allocated %d bytes against %d for all %d rows; it must not copy the whole fold", ten, everything, totalRows)
	}
	// A second full read models copying the entire fold before applying a
	// limit. The same budget must reject it; isolation must not hide that
	// regression, nor can an empty/disabled reader satisfy the row checks.
	fullCopy := allocated(0)
	t.Logf("full-copy control: %d bytes", fullCopy)
	if fullCopy*5 <= everything {
		t.Fatal("unchanged allocation budget did not detect full-fold copying")
	}
	t.Log(complete)
}

// historyEvidence builds n envelopes whose ObservedAt order differs from their
// position, so "newest" must be chosen by time, not by slice order.
func historyEvidence(base time.Time, n int, newestIndex int) []operationaltrust.EvidenceEnvelope {
	evidence := make([]operationaltrust.EvidenceEnvelope, 0, n)
	for i := 0; i < n; i++ {
		observed := base.Add(time.Duration(n-i) * time.Second)
		if i == newestIndex {
			observed = base.Add(time.Hour)
		}
		evidence = append(evidence, operationaltrust.EvidenceEnvelope{ID: fmt.Sprintf("ev-%02d", i), ObservedAt: observed})
	}
	return evidence
}

func TestNewestHistoryEvidenceChoosesByObservationTime(t *testing.T) {
	t.Parallel()
	base := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	if got := newestHistoryEvidence(nil); got != nil {
		t.Fatalf("no evidence must stay nil, got %+v", got)
	}
	got := newestHistoryEvidence(historyEvidence(base, 64, 17))
	if len(got) != 1 || got[0].ID != "ev-17" {
		t.Fatalf("newest by ObservedAt = %+v, want ev-17", got)
	}
	tied := []operationaltrust.EvidenceEnvelope{{ID: "first", ObservedAt: base}, {ID: "second", ObservedAt: base}}
	if got := newestHistoryEvidence(tied); len(got) != 1 || got[0].ID != "second" {
		t.Fatalf("a tie must keep the later envelope, got %+v", got)
	}
}

// A history entry carries only its newest evidence envelope, in the shared
// fold as well as the response; the event log and the record keep everything.
func TestHistoryEntriesKeepOnlyTheNewestEvidence(t *testing.T) {
	t.Parallel()
	m := newHistoryParityManager(t)
	store := m.eventLogStore()
	start := recentHistoryParityBase()
	ids := make([]string, 0, 64)
	for i := 0; i < 64; i++ {
		ids = append(ids, fmt.Sprintf("ev-%02d", i))
	}
	write := func(kind string, occurred time.Time, evidence []operationaltrust.EvidenceEnvelope) {
		t.Helper()
		snapshot, err := json.Marshal(Alert{ID: "disk-1", ResourceID: "vm-1", StartTime: start, LastSeen: occurred,
			Evidence: evidence, OperationalRecord: &operationaltrust.OperationalRecord{ID: "record-1", EvidenceIDs: ids}})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.AppendDurable(eventlog.Event{Type: kind, AlertID: "disk-1", OccurredAt: occurred, Snapshot: snapshot}); err != nil {
			t.Fatal(err)
		}
	}
	write(eventlog.TypeFired, start, historyEvidence(start, 5, 2))
	write(eventlog.TypeResolved, start.Add(time.Minute), historyEvidence(start, 64, 40))

	for _, since := range []time.Time{{}, start.Add(30 * time.Second)} {
		history, ok := m.AlertHistoryFromEvents(since, 0)
		if !ok || len(history) != 1 {
			t.Fatalf("since=%s: history = %d entries, ok=%v", since, len(history), ok)
		}
		if got := history[0].Evidence; len(got) != 1 || got[0].ID != "ev-40" {
			t.Fatalf("since=%s: evidence = %+v, want only the newest envelope ev-40", since, got)
		}
		if got := history[0].OperationalRecord; got == nil || len(got.EvidenceIDs) != 64 {
			t.Fatalf("since=%s: the record must keep its full evidence ID list, got %+v", since, got)
		}
	}
	m.historyProjectionMu.Lock()
	for _, occ := range m.historyProjection.occurrences {
		if len(occ.alert.Evidence) != 1 {
			t.Errorf("the shared fold holds %d evidence envelopes; it must hold only the newest", len(occ.alert.Evidence))
		}
	}
	m.historyProjectionMu.Unlock()

	var logged []int
	if err := store.WalkOldest(eventlog.Filter{AlertID: "disk-1"}, func(event eventlog.Event) error {
		var snapshot Alert
		if err := json.Unmarshal(event.Snapshot, &snapshot); err != nil {
			return err
		}
		logged = append(logged, len(snapshot.Evidence))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(logged, []int{5, 64}) {
		t.Fatalf("the event log must keep every snapshot whole, evidence lengths = %v", logged)
	}
}

func TestHistoryOverlayKeepsOnlyTheNewestEvidence(t *testing.T) {
	t.Parallel()
	start := recentHistoryParityBase()
	m := newHistoryParityManager(t)
	m.mu.Lock()
	m.activeAlerts["live"] = &Alert{ID: "cpu-1", ResourceID: "vm-2", StartTime: start, LastSeen: start,
		Evidence: historyEvidence(start, 12, 3)}
	m.mu.Unlock()
	history, ok := m.AlertHistoryFromEvents(time.Time{}, 0)
	if !ok || len(history) != 1 {
		t.Fatalf("overlay history = %d entries, ok=%v", len(history), ok)
	}
	if got := history[0].Evidence; len(got) != 1 || got[0].ID != "ev-03" {
		t.Fatalf("a live overlay entry carries %+v, want only ev-03", got)
	}
	m.mu.RLock()
	live := len(m.activeAlerts["live"].Evidence)
	m.mu.RUnlock()
	if live != 12 {
		t.Fatalf("trimming history output changed the live alert's evidence to %d envelopes", live)
	}
}

// A separate test: two newTestManager calls on one t deadlock.
func TestHistoryFallbackKeepsOnlyTheNewestEvidence(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	fallback := newTestManager(t)
	fallback.SetEventLog(nil) // read the JSON-backed history, not a projection
	fallback.historyManager.AddAlert(Alert{ID: "mem-1", ResourceID: "vm-3", StartTime: start, LastSeen: start,
		Evidence: historyEvidence(start, 9, 6)})
	entries := fallback.GetAlertHistory(0)
	if len(entries) != 1 {
		t.Fatalf("fallback history = %d entries", len(entries))
	}
	if got := entries[0].Evidence; len(got) != 1 || got[0].ID != "ev-06" {
		t.Fatalf("a JSON-history entry carries %+v, want only ev-06", got)
	}
}

func TestFindAlertHistoryMatchesBeforeLimiting(t *testing.T) {
	t.Parallel()
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	entry := func(i int) Alert {
		// Two old criticals, one under its legacy level name, sit behind
		// newer warnings.
		level := AlertLevelWarning
		switch i {
		case 0:
			level = "error"
		case 1:
			level = AlertLevelCritical
		}
		start := at.Add(time.Duration(i) * time.Minute)
		return Alert{ID: fmt.Sprintf("a%d", i), ResourceID: fmt.Sprintf("vm-%d", i), Level: level, StartTime: start, LastSeen: start}
	}
	critical := func(alert Alert) bool { return alert.Level == AlertLevelCritical }
	check := func(t *testing.T, m *Manager) {
		t.Helper()
		ids := func(alerts []Alert) string {
			var out []string
			for _, alert := range alerts {
				out = append(out, alert.ResourceID)
			}
			return strings.Join(out, ",")
		}
		if got := ids(m.FindAlertHistory(time.Time{}, 2, critical)); got != "vm-1,vm-0" {
			t.Errorf("criticals = %q, want vm-1,vm-0", got)
		}
		if got := ids(m.FindAlertHistory(time.Time{}, 1, critical)); got != "vm-1" {
			t.Errorf("limited criticals = %q, want vm-1", got)
		}
		if got := ids(m.FindAlertHistory(at.Add(30*time.Second), 2, critical)); got != "vm-1" {
			t.Errorf("criticals since = %q, want vm-1", got)
		}
	}
	t.Run("event log", func(t *testing.T) {
		m := newHistoryParityManager(t)
		for i := 0; i < 6; i++ {
			alert := entry(i)
			snapshot, err := json.Marshal(alert)
			if err != nil {
				t.Fatal(err)
			}
			if err := m.eventLogStore().AppendDurable(eventlog.Event{Type: eventlog.TypeFired, AlertID: alert.ID, OccurredAt: alert.StartTime, Snapshot: snapshot}); err != nil {
				t.Fatal(err)
			}
		}
		if _, ok := m.AlertHistoryFromEvents(time.Time{}, 0); !ok {
			t.Fatal("event history unavailable")
		}
		check(t, m)
	})
	t.Run("saved history", func(t *testing.T) {
		m := newTestManager(t)
		m.historyManager.mu.Lock()
		m.historyManager.history = nil
		for i := 0; i < 6; i++ {
			alert := entry(i)
			m.historyManager.history = append(m.historyManager.history, HistoryEntry{Alert: alert, Timestamp: alert.StartTime})
		}
		m.historyManager.mu.Unlock()
		if _, ok := m.AlertHistoryFromEvents(time.Time{}, 0); ok {
			t.Fatal("expected the saved history fallback")
		}
		check(t, m)
	})
}
