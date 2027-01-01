package store

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
	truenasmapper "github.com/rcourtman/pulse-go-rewrite/internal/recovery/mapper/truenas"
	"github.com/rcourtman/pulse-go-rewrite/internal/truenas"
)

// replicationPolls answers each poll of replication.query with the next
// "state" object, in the shape zettarepl.py stores it, and returns the history
// that is left afterwards.
func replicationPolls(t *testing.T, states ...string) []recovery.RecoveryPoint {
	t.Helper()
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var state string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2.0/system/info":
			fmt.Fprint(w, `{"hostname":"nas","version":"TrueNAS-13.3-U1"}`)
		case "/api/v2.0/replication":
			fmt.Fprintf(w, `[{"id":7,"name":"offsite","direction":"PUSH","source_datasets":["tank/data"],"target_dataset":"vault/data","enabled":true,"state":%s}]`, state)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	client, err := truenas.NewClient(truenas.ClientConfig{Host: server.URL, APIKey: "synthetic", InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	for _, state = range states {
		tasks, err := client.GetReplicationTasks(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.UpsertPoints(ctx, truenasmapper.FromTrueNASSnapshot("nas-a", &truenas.FixtureSnapshot{ReplicationTasks: tasks})); err != nil {
			t.Fatal(err)
		}
	}
	points, _, err := db.ListPoints(ctx, recovery.ListPointsOptions{Provider: recovery.ProviderTrueNAS})
	if err != nil {
		t.Fatal(err)
	}
	return points
}

func replicationState(state string, minute int, extra string) string {
	at := time.Now().Add(-time.Hour).Add(time.Duration(minute) * time.Minute).UnixMilli()
	return fmt.Sprintf(`{"state":%q,"datetime":{"$date":%d}%s}`, state, at, extra)
}

// zettarepl.py stores a new "datetime" with every progress message.
func TestStore_TrueNASRunningReplicationIsOneRun(t *testing.T) {
	t.Parallel()
	progress := `,"progress":{"dataset":"tank/data","snapshot":"auto","snapshots_sent":0,"snapshots_total":1,"bytes_sent":1,"bytes_total":9}`
	points := replicationPolls(t,
		replicationState("FINISHED", 0, `,"warnings":[]`),
		replicationState("RUNNING", 10, ""),
		replicationState("RUNNING", 11, progress),
		replicationState("RUNNING", 12, progress),
	)
	if len(points) != 2 || points[0].Outcome != recovery.OutcomeRunning || points[1].Outcome != recovery.OutcomeSuccess {
		for _, p := range points {
			t.Logf("%s %v", p.Outcome, p.CompletedAt)
		}
		t.Fatalf("history has %d entries, want the finished run and one running one", len(points))
	}
}

// zettarepl.py dates WAITING and HOLD by when the task began to wait or was
// put on hold, for instance because its dataset is locked.
func TestStore_TrueNASHeldReplicationIsNotARun(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"WAITING", "HOLD"} {
		held := []string{
			replicationState("FINISHED", 0, `,"warnings":[]`),
			replicationState(state, 10, `,"reason":"Dataset 'tank/data' is locked"`),
		}
		points := replicationPolls(t, held...)
		dated := 0
		for _, p := range points {
			if p.CompletedAt != nil {
				dated++
			}
		}
		if len(points) != 2 || dated != 1 {
			t.Errorf("%s: %d entries, %d with a run time; want only the finished run dated", state, len(points), dated)
		}
		points = replicationPolls(t, append(held, replicationState("FINISHED", 20, `,"warnings":[]`))...)
		if len(points) != 2 || points[0].Outcome != recovery.OutcomeSuccess || points[1].Outcome != recovery.OutcomeSuccess {
			t.Errorf("%s: %d entries after the next run, want the two finished runs", state, len(points))
		}
	}
}

func TestStore_TrueNASReplicationWarningsAreNotPlainSuccess(t *testing.T) {
	t.Parallel()
	points := replicationPolls(t, replicationState("FINISHED", 0, `,"warnings":["Dataset 'vault/data' was not found, its properties were not set"]`))
	if len(points) != 1 || points[0].Outcome != recovery.OutcomeWarning {
		t.Fatalf("points = %+v, want one with a warning", points)
	}
	if warnings, _ := points[0].Details["warnings"].([]any); len(warnings) != 1 {
		t.Fatalf("details = %v, want the warning text", points[0].Details)
	}
}

// Before held and waiting tasks were listed without a run time, each one left a
// row dated by when it began to wait. A held or waiting task is not running
// either, so the Running row of a run whose end was missed goes too.
func TestStore_TrueNASHeldReplicationClearsEarlierRows(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	at := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	later := at.Add(time.Hour)
	for _, state := range []string{"WAITING", "HOLD"} {
		for _, next := range []truenas.ReplicationTask{
			{LastState: "WAITING"}, {LastState: "HOLD"}, {LastState: "FINISHED", LastRun: &later},
		} {
			db, err := Open(filepath.Join(t.TempDir(), "recovery.db"))
			if err != nil {
				t.Fatal(err)
			}
			waited, run := at.Add(time.Minute), at.Add(2*time.Minute)
			for _, task := range []truenas.ReplicationTask{
				{LastState: "FINISHED", LastRun: &at},
				{LastState: state, LastRun: &waited},
				{LastState: "RUNNING", LastRun: &run},
				next,
			} {
				tasks := []truenas.ReplicationTask{task, {ID: "8", Name: "other", LastState: "RUNNING", LastRun: &run}}
				tasks[0].ID, tasks[0].Name = "7", "offsite"
				if err := db.UpsertPoints(ctx, truenasmapper.FromTrueNASSnapshot("nas-a", &truenas.FixtureSnapshot{ReplicationTasks: tasks})); err != nil {
					t.Fatal(err)
				}
			}
			points, _, err := db.ListPoints(ctx, recovery.ListPointsOptions{Provider: recovery.ProviderTrueNAS})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, p := range points {
				if p.Details["taskId"] == "7" {
					got = append(got, fmt.Sprintf("%v dated=%t", p.Details["lastState"], p.CompletedAt != nil))
				}
			}
			slices.Sort(got)
			want := []string{"FINISHED dated=true", fmt.Sprintf("%s dated=%t", next.LastState, next.LastRun != nil)}
			if !slices.Equal(got, want) {
				t.Errorf("%s, then %s: history = %q, want %q", state, next.LastState, got, want)
			}
			if len(points) != 3 {
				t.Errorf("%s, then %s: %d entries, want the other task's run kept", state, next.LastState, len(points))
			}
			_ = db.Close()
		}
	}
}
