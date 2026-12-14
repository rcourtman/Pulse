package metrics

import (
	"context"
	"reflect"
	"testing"
	"time"
)

func TestAvailabilityIntervals(t *testing.T) {
	t.Parallel()
	store, err := NewStore(DefaultConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	start := time.Now().UTC().Truncate(time.Minute).Add(-time.Hour)
	at := func(sec int) time.Time { return start.Add(time.Duration(sec) * time.Second) }
	write := func(id, target string, sec, valid int, outcome AvailabilityOutcome, rev int64) {
		t.Helper()
		if err := store.WriteAvailabilityObservationSync(AvailabilityObservation{
			ObservationID: id, TargetID: target, TimelineAt: at(sec), ObservedAt: at(sec - 300), IngestedAt: at(sec),
			ValidFor: time.Duration(valid) * time.Second, Outcome: outcome, ConfigRevision: rev, ExecutionSource: AvailabilitySourceAssignedAgent,
		}); err != nil {
			t.Fatal(err)
		}
	}
	write("other", "other", 0, 60, AvailabilityUnreachable, 1)
	write("before", "a", -5, 60, AvailabilityReachable, 1)
	write("same", "a", 1, 4, AvailabilityReachable, 1)
	write("fail", "a", 3, 5, AvailabilityUnreachable, 1)
	write("superseded", "a", 10, 1, AvailabilityUnreachable, 1)
	write("uncertain", "a", 10, 5, AvailabilityIndeterminate, 1)
	write("changed", "a", 15, 20, AvailabilityIndeterminate, 2)
	write("after", "a", 20, 5, AvailabilityUnreachable, 2)
	got, err := store.QueryAvailabilityIntervals(context.Background(), "a", AvailabilityWindow{at(0), at(20)}, AvailabilityWindow{at(0), at(20)})
	want := []AvailabilityInterval{
		{at(0), at(3), AvailabilityReachable, 1, 1},
		{at(3), at(8), AvailabilityUnreachable, 1, 1},
		{at(10), at(15), AvailabilityIndeterminate, 1, 1},
		{at(15), at(20), AvailabilityIndeterminate, 2, 1},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("intervals = %+v, %v, want %+v", got, err, want)
	}
	write("first", "b", -20, 60, AvailabilityReachable, 1)
	write("second", "b", 5, 60, AvailabilityReachable, 1)
	write("equal", "b", 5, 60, AvailabilityReachable, 1)
	write("third", "b", 10, 60, AvailabilityReachable, 1)
	write("last", "b", 12, 60, AvailabilityReachable, 1)
	bounds := AvailabilityWindow{at(0), at(20)}
	for _, tc := range []struct{ a, b, n int }{{0, 5, 0}, {5, 12, 2}, {6, 10, 0}, {0, 20, 3}} {
		intervals, err := store.QueryAvailabilityIntervals(context.Background(), "b", bounds, AvailabilityWindow{at(tc.a), at(tc.b)})
		if err != nil || len(intervals) != 1 || intervals[0].WindowReadings != tc.n {
			t.Fatalf("merged readings %+v: %+v, %v", tc, intervals, err)
		}
	}
	for _, bad := range []AvailabilityWindow{{at(-1), at(5)}, {at(2), at(2)}, {at(1), at(21)}} {
		if _, err := store.QueryAvailabilityIntervals(context.Background(), "b", bounds, bad); err == nil {
			t.Fatalf("accepted invalid window %+v", bad)
		}
	}
	empty, err := store.QueryAvailabilityIntervals(context.Background(), "a", AvailabilityWindow{at(8), at(10)}, AvailabilityWindow{at(8), at(10)})
	if err != nil || len(empty) != 0 {
		t.Fatalf("expired coverage = %+v, %v", empty, err)
	}
}

func TestAvailabilityIntervalsRefuseTruncation(t *testing.T) {
	t.Parallel()
	store, err := NewStore(DefaultConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	start := time.Now().UTC().Add(-time.Hour)
	_, err = store.db.Exec(`
 WITH RECURSIVE ticks(n) AS (SELECT 0 UNION ALL SELECT n+1 FROM ticks WHERE n<1024)
 INSERT INTO availability_observations
 (observation_id,target_id,config_revision,outcome,observed_at_ns,timeline_at_ns,ingested_at_ns,valid_until_ns,execution_source)
 SELECT 'flip-'||n, 'busy', 1, CASE WHEN n%2=0 THEN 'reachable' ELSE 'unreachable' END,
 ?1+n*1000000000,?1+n*1000000000,?1+n*1000000000,?1+(n+1)*1000000000,'local' FROM ticks`, start.UnixNano())
	if err != nil {
		t.Fatal(err)
	}
	intervals, err := store.QueryAvailabilityIntervals(context.Background(), "busy", AvailabilityWindow{start, start.Add(1024 * time.Second)}, AvailabilityWindow{start, start.Add(1024 * time.Second)})
	if err != nil || len(intervals) != 1024 {
		t.Fatalf("at limit: %d intervals, %v", len(intervals), err)
	}
	intervals, err = store.QueryAvailabilityIntervals(context.Background(), "busy", AvailabilityWindow{start, start.Add(1025 * time.Second)}, AvailabilityWindow{start, start.Add(1025 * time.Second)})
	if err != ErrAvailabilityDetailLimit || intervals != nil {
		t.Fatalf("over limit: %d intervals, %v", len(intervals), err)
	}
}
