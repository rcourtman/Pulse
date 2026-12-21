package alerts

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func activeOccurrenceFromSnapshot(m *Manager, id string, startedAt time.Time) bool {
	for _, active := range m.GetActiveAlerts() {
		if active.ID == id && (startedAt.IsZero() || active.StartTime.IsZero() || startedAt.Equal(active.StartTime)) {
			return true
		}
	}
	return false
}

func TestActiveAlertOccurrenceMatchesSnapshot(t *testing.T) {
	t.Parallel()
	startedAt := time.Unix(1700000000, 0)
	older := startedAt.Add(-time.Hour)
	canonical := canonicalMetricStateID("fixture", "cpu")
	legacy := &Alert{ID: "other-cpu", ResourceID: "old-resource", Type: "cpu", StartTime: startedAt}
	restored := &Alert{ID: "restored", ResourceID: "restored-resource", Type: "cpu",
		Metadata: map[string]any{"canonicalSpecID": "metric-threshold:cpu"}}
	m := &Manager{activeAlerts: map[string]*Alert{
		canonical:       {ID: "fixture-cpu", CanonicalState: canonical, StartTime: startedAt},
		"old-key":       {ID: "older", CanonicalState: canonical, StartTime: older},
		"legacy-key":    legacy,
		"restored-key":  restored,
		"system-key":    {ID: "pulse-system-test", StartTime: startedAt},
		"unrelated-key": {ID: "different", CanonicalState: "unrelated", StartTime: startedAt},
	}}
	for _, tc := range []struct {
		name, id string
		start    time.Time
		want     bool
	}{
		{"primary match", canonical, startedAt.UTC(), true},
		{"same ID different key and start", canonical, older, true},
		{"same ID unknown occurrence", canonical, older.Add(-time.Second), false},
		{"missing candidate start", canonical, time.Time{}, true},
		{"inferred legacy identity", canonicalMetricStateID("other", "cpu"), startedAt, true},
		{"legacy raw ID is not exported", legacy.ID, startedAt, false},
		{"metadata identity without saved start", canonicalMetricStateID("restored-resource", "cpu"), older, true},
		{"raw fallback", "pulse-system-test", startedAt, true},
		{"storage key is not exported", "unrelated-key", startedAt, false},
		{"missing", "no-such-alert", startedAt, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, activeOccurrenceFromSnapshot(m, tc.id, tc.start))
			require.Equal(t, tc.want, m.HasActiveAlertOccurrence(tc.id, tc.start))
		})
	}
	require.Equal(t, "old-resource", legacy.ResourceID, "read must not backfill the stored alert")
	require.Empty(t, legacy.CanonicalState)
	require.Empty(t, restored.CanonicalSpecID)
}

func BenchmarkActiveAlertOccurrence(b *testing.B) {
	startedAt := time.Unix(1700000000, 0)
	m := &Manager{activeAlerts: make(map[string]*Alert, 1024)}
	for i := range 1024 {
		resource := fmt.Sprintf("fixture-%d", i)
		id := canonicalMetricStateID(resource, "cpu")
		m.activeAlerts[id] = &Alert{ID: resource + "-cpu", ResourceID: resource,
			CanonicalState: id, Level: AlertLevelWarning, StartTime: startedAt,
			Metadata: map[string]any{"nested": map[string]any{"source": "synthetic"}}}
	}
	// A previously resolved occurrence shares its ID with a newer active
	// occurrence. This exercises the scan, not just the indexed hit.
	id := canonicalMetricStateID("fixture-512", "cpu")
	startedAt = startedAt.Add(-time.Hour)
	for _, test := range []struct {
		name  string
		match func(string, time.Time) bool
	}{
		{"snapshot", func(id string, at time.Time) bool { return activeOccurrenceFromSnapshot(m, id, at) }},
		{"occurrence", m.HasActiveAlertOccurrence},
	} {
		b.Run(test.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if test.match(id, startedAt) {
					b.Fatal("resolved occurrence matched newer active alert")
				}
			}
		})
	}
}
