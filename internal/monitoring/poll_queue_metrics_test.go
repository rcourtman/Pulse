package monitoring

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

func TestSchedulerQueueScrapeSurvivesWorkerExit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		reg := prometheus.NewPedanticRegistry()
		m := &Monitor{
			pollMetrics: newPollMetrics(reg), taskQueue: NewTaskQueue(),
			pollProviders: map[InstanceType]PollProvider{
				InstanceTypePVE: testPollProvider{
					providerType: InstanceTypePVE,
					buildPollTask: func(string) (PollTask, error) {
						// Model a lost worker, not a normal poll error or a
						// scheduler cancellation. Worker defers still run.
						return PollTask{Run: func(context.Context) { runtime.Goexit() }}, nil
					},
				},
			},
		}
		m.executor = newRealExecutor(m)
		defer m.trackSchedulerQueues(ctx)()

		now := time.Now()
		m.taskQueue.Upsert(ScheduledTask{InstanceType: InstanceTypePVE, InstanceName: "exiting", NextRun: now})
		m.taskQueue.Upsert(ScheduledTask{InstanceType: InstanceTypePBS, InstanceName: "unclaimed", NextRun: now.Add(time.Second)})
		exited := make(chan struct{})
		go func() {
			defer close(exited)
			m.taskWorker(ctx, 0)
		}()
		synctest.Wait()
		select {
		case <-exited:
		default:
			t.Fatal("fixture worker did not exit")
		}
		if ctx.Err() != nil || m.taskQueue.Size() != 1 {
			t.Fatal("fixture must retain one queued poll in a live scheduler")
		}
		handler := promhttp.HandlerFor(reg, promhttp.HandlerOpts{})
		scrape := func(phase string, age, queued int) {
			t.Helper()
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: scrape returned HTTP %d", phase, rec.Code)
			}
			body := rec.Body.String()
			for _, sample := range []string{
				fmt.Sprintf("pulse_monitor_poll_queue_depth %d", queued),
				fmt.Sprintf("pulse_scheduler_queue_due_soon %d", queued),
				fmt.Sprintf("pulse_scheduler_queue_depth{instance_type=%q} %d", "pbs", queued),
				fmt.Sprintf("pulse_scheduler_queued_poll_overdue_seconds %d", age),
				fmt.Sprintf("pulse_scheduler_due_poll_dispatch_idle_seconds %d", age),
				`pulse_scheduler_claimed_poll_count{budget="overdue",stage="running"} 0`,
				`pulse_scheduler_claimed_poll_count{budget="within",stage="running"} 0`,
				`pulse_scheduler_claimed_poll_count{budget="overdue",stage="waiting_for_slot"} 0`,
				`pulse_scheduler_claimed_poll_count{budget="within",stage="waiting_for_slot"} 0`,
			} {
				if !strings.Contains(body, "\n"+sample+"\n") {
					t.Errorf("%s: missing %q", phase, sample)
				}
			}
			t.Logf("%s: expected depth, due, and PBS count %d; overdue age %ds; no claims", phase, queued, age)
		}
		time.Sleep(4 * time.Second)
		scrape("worker exited", 3, 1)
		time.Sleep(4 * time.Second)
		scrape("no new worker or result", 7, 1)
		cancel()
		if m.taskQueue.Size() != 1 {
			t.Fatal("stopping the scheduler must not be confused with draining the queue")
		}
		scrape("scheduler cancelled", 0, 0)
	})
}

func TestSchedulerQueueScrapeAggregatesLiveTypeCounts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := prometheus.NewRegistry()
		pm := newPollMetrics(reg)
		left, right := NewTaskQueue(), NewTaskQueue()
		now := time.Now()
		add := func(q *TaskQueue, kind, name string, due time.Time) {
			q.Upsert(ScheduledTask{InstanceType: InstanceType(kind), InstanceName: name, NextRun: due})
		}
		add(left, "pve", "first", now.Add(-15*time.Second))
		add(left, " pve ", "second", now.Add(time.Minute))
		// More types than the collector's inline scratch capacity.
		for i := range 9 {
			add(left, fmt.Sprintf("provider-%d", i), "peer", now.Add(time.Minute))
		}
		add(right, "pve", "third", now.Add(12*time.Second))
		add(right, "", "unknown", time.Time{})

		leftCtx, cancelLeft := context.WithCancel(context.Background())
		defer cancelLeft()
		defer pm.trackTaskQueue(leftCtx, left)()
		defer pm.trackTaskQueue(leftCtx, left)() // Overlapping registrations, one queue.
		defer pm.trackTaskQueue(context.Background(), right)()

		scrape := func(depth, due, age, pve, other int) {
			t.Helper()
			want := fmt.Sprintf(`# HELP pulse_monitor_poll_queue_depth Approximate number of poll tasks waiting to complete in the current cycle.
# TYPE pulse_monitor_poll_queue_depth gauge
pulse_monitor_poll_queue_depth %d
# HELP pulse_scheduler_queue_due_soon Number of tasks due to run within the immediate window (12s).
# TYPE pulse_scheduler_queue_due_soon gauge
pulse_scheduler_queue_due_soon %d
# HELP pulse_scheduler_queued_poll_overdue_seconds Seconds past the scheduled time of the most overdue timestamped poll still queued in running schedulers; zero if none.
# TYPE pulse_scheduler_queued_poll_overdue_seconds gauge
pulse_scheduler_queued_poll_overdue_seconds %d
# HELP pulse_scheduler_queue_depth Current scheduler queue depth partitioned by instance type.
# TYPE pulse_scheduler_queue_depth gauge
pulse_scheduler_queue_depth{instance_type="pve"} %d
pulse_scheduler_queue_depth{instance_type="unknown"} 1
`, depth, due, age, pve)
			for i := range 9 {
				want += fmt.Sprintf("pulse_scheduler_queue_depth{instance_type=\"provider-%d\"} %d\n", i, other)
			}
			if err := testutil.GatherAndCompare(reg, strings.NewReader(want),
				"pulse_monitor_poll_queue_depth", "pulse_scheduler_queue_due_soon",
				"pulse_scheduler_queued_poll_overdue_seconds", "pulse_scheduler_queue_depth"); err != nil {
				t.Fatal(err)
			}
		}

		scrape(13, 3, 15, 3, 1)
		cancelLeft() // Its live registration has stopped but its backlog still exists.
		scrape(2, 2, 0, 1, 0)
	})
}

func TestSchedulerDispatchIdleScrapeSeparatesBacklogFromNoProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := prometheus.NewPedanticRegistry()
		pm := newPollMetrics(reg)
		handler := promhttp.HandlerFor(reg, promhttp.HandlerOpts{})
		check := func(phase string, late, idle int) {
			t.Helper()
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: scrape returned HTTP %d", phase, rec.Code)
			}
			for _, sample := range []string{
				fmt.Sprintf("pulse_scheduler_queued_poll_overdue_seconds %d", late),
				fmt.Sprintf("pulse_scheduler_due_poll_dispatch_idle_seconds %d", idle),
			} {
				if !strings.Contains(rec.Body.String(), "\n"+sample+"\n") {
					t.Errorf("%s: missing %q", phase, sample)
				}
			}
		}

		check("before a scheduler starts", 0, 0)
		q := NewTaskQueue()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		defer pm.trackTaskQueue(ctx, q)()
		now := time.Now()
		q.Upsert(ScheduledTask{InstanceType: InstanceTypePBS, InstanceName: "future-retry", NextRun: now.Add(time.Hour)})
		check("future work only", 0, 0)
		q.Upsert(ScheduledTask{InstanceType: InstanceTypePBS, InstanceName: "older", NextRun: now.Add(-time.Minute)})
		q.Upsert(ScheduledTask{InstanceType: InstanceTypePVE, InstanceName: "other", NextRun: now.Add(-30 * time.Second)})
		check("backdated work just entered", 60, 0)
		time.Sleep(4 * time.Second)
		check("no recent dispatch", 64, 4)

		task, ok := q.WaitNext(ctx)
		if !ok || task.InstanceName != "older" {
			t.Fatalf("expected worker to claim the oldest task, got %+v", task)
		}
		check("worker took work but left an overdue backlog", 34, 0)
		time.Sleep(3 * time.Second)
		check("no new dispatch while a claim is owned", 37, 3)
		q.completeClaim(task, ScheduledTask{}, noPollReschedule)
		check("worker returned without claiming the rest", 37, 0)
		time.Sleep(2 * time.Second)

		// An independent scheduler's dispatch must not reset this queue's age.
		peer := NewTaskQueue()
		defer pm.trackTaskQueue(t.Context(), peer)()
		peer.Upsert(ScheduledTask{InstanceType: InstanceTypePBS, InstanceName: "immediate"})
		check("one scheduler just became due while the other is idle", 39, 2)
		cancel()
		check("cancelled queue no longer contributes", 0, 0)
		time.Sleep(2 * time.Second)
		check("untimestamped work can still go undispatched", 0, 2)
		peer.Remove(InstanceTypePBS, "immediate")
		check("drained queue", 0, 0)
	})
}

func TestSchedulerQueueScrapeSurvivesBusyTaskQueue(t *testing.T) {
	t.Parallel()
	reg := prometheus.NewPedanticRegistry()
	pm := newPollMetrics(reg)
	busy, peer, dead := NewTaskQueue(), NewTaskQueue(), NewTaskQueue()
	defer pm.trackTaskQueue(t.Context(), busy)()
	defer pm.trackTaskQueue(t.Context(), peer)()
	defer pm.trackDeadLetterQueue(t.Context(), dead)()
	busy.Upsert(ScheduledTask{InstanceType: InstanceTypePVE, InstanceName: "busy", NextRun: time.Now().Add(-time.Minute)})
	peer.Upsert(ScheduledTask{InstanceType: InstanceTypePBS, InstanceName: "peer", NextRun: time.Now().Add(time.Hour)})
	dead.Upsert(ScheduledTask{InstanceType: InstanceTypePVE, InstanceName: "parked"})

	handler := promhttp.HandlerFor(reg, promhttp.HandlerOpts{})
	scrape := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		return rec
	}
	assertComplete := func(rec *httptest.ResponseRecorder) {
		t.Helper()
		if rec.Code != http.StatusOK {
			t.Fatalf("complete scrape returned HTTP %d", rec.Code)
		}
		for _, sample := range []string{
			"pulse_monitor_poll_queue_depth 2",
			"pulse_scheduler_queue_due_soon 1",
			`pulse_scheduler_queue_depth{instance_type="pve"} 1`,
			`pulse_scheduler_queue_depth{instance_type="pbs"} 1`,
		} {
			if !strings.Contains(rec.Body.String(), "\n"+sample+"\n") {
				t.Errorf("complete scrape missing %q", sample)
			}
		}
	}
	assertComplete(scrape())

	// Hold the queue through the response: a scrape must not wait for the
	// lock, turn a busy queue into a zero, or publish totals from only one peer.
	result := make(chan *httptest.ResponseRecorder, 1)
	busy.mu.Lock()
	go func() { result <- scrape() }()
	var rec *httptest.ResponseRecorder
	select {
	case rec = <-result:
	case <-time.After(2 * time.Second):
	}
	busy.mu.Unlock()
	if rec == nil {
		select {
		case <-result:
			t.Fatal("scrape only answered after releasing the task queue lock")
		case <-time.After(5 * time.Second):
			t.Fatal("scrape still did not answer after releasing the task queue lock")
		}
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("scrape while task queue busy returned HTTP %d", rec.Code)
	}
	body := rec.Body.String()
	for _, prefix := range []string{
		"pulse_monitor_poll_queue_depth ",
		"pulse_scheduler_queue_due_soon ",
		"pulse_scheduler_queue_depth{",
		"pulse_scheduler_queued_poll_overdue_seconds ",
	} {
		if strings.Contains(body, "\n"+prefix) {
			t.Errorf("busy scrape exposed incomplete heap data: %s", prefix)
		}
	}
	for _, prefix := range []string{
		"pulse_scheduler_due_poll_dispatch_idle_seconds ",
		`pulse_scheduler_dead_letter_depth{instance="parked",instance_type="pve"} 1`,
		"pulse_scheduler_claimed_poll_count{",
	} {
		if !strings.Contains(body, "\n"+prefix) {
			t.Errorf("busy scrape lost unrelated evidence: %s", prefix)
		}
	}
	t.Log("busy task queue: HTTP 200, heap data absent, dispatch/claim/dead-letter evidence still served")
	assertComplete(scrape())
}
