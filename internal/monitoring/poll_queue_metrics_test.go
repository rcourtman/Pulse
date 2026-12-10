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
