package monitoring

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/rs/zerolog"
)

func TestWatchdogDetectsDuePollWithNoWorkerClaim(t *testing.T) {
	testWatchdogDetectsUndispatchedPoll(t, false)
}

func TestWatchdogDetectsUndispatchedPollBehindWedgedClaim(t *testing.T) {
	testWatchdogDetectsUndispatchedPoll(t, true)
}

func testWatchdogDetectsUndispatchedPoll(t *testing.T, holdEarlierClaim bool) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var reads int
		m := newScheduleFixture(ctx, false, func(context.Context) ([]proxmox.Node, error) {
			reads++
			return []proxmox.Node{{Node: scheduleFixtureNode, Status: "online", CPU: 0.42, Uptime: 36000}}, nil
		})
		m.pollTimeout = time.Minute
		budget := m.pollTimeout + deadManPollStallGrace
		if err := m.RegisterPollProvider(testPollProvider{
			providerType: InstanceTypePBS,
			buildPollTask: func(string) (PollTask, error) {
				panic("fixture poll preparation panic")
			},
		}); err != nil {
			t.Fatal(err)
		}

		entered, release := make(chan struct{}), make(chan struct{})
		unblock := sync.OnceFunc(func() { close(release) })
		defer setPackageTestLogOutput(t, stalledPollPanicLog{entered, release}, zerolog.ErrorLevel)()
		defer unblock()
		manager := alerts.NewManagerWithDataDir(t.TempDir(), alerts.WithoutPersistedAlertRestore())
		defer manager.Stop()
		var signal string
		m.deadMan = newDeadManTestRuntime(t, time.Now(), deadManRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			signal = r.URL.Path
			return deadManResponse(http.StatusOK, "OK"), nil
		}))
		m.deadMan.now = time.Now
		m.deadManConfig = notifications.DeadManConfig{PingURL: "https://watchdog.example.com/ping/fixture"}
		check := func(label, wantState, wantSignal string) {
			t.Helper()
			// The scheduler select loop is alive throughout the whole outage.
			m.markDeadManMonitoringProgress(time.Now())
			m.deadMan.runCycle(ctx, func() string { return m.DeadManConfig().PingURL }, m.deadManMonitoringProgress)
			m.deadMan.alertProjection.drain(manager)
			status := m.DeadManStatus()
			payload, err := json.Marshal(status)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("WATCHDOG_STATUS %s %s", label, payload)
			t.Logf("%s watchdog signal: %s", label, signal)
			if status.State != wantState || signal != wantSignal {
				t.Errorf("%s: watchdog status=%q signal=%q; want %q %q", label, status.State, signal, wantState, wantSignal)
			}
			var active *alerts.Alert
			for _, alert := range manager.GetActiveAlerts() {
				if alert.Type == alerts.DeadManMonitoringStalledAlertType {
					active = &alert
				}
			}
			if (active != nil) != (wantState == "monitor_stalled") {
				t.Errorf("%s: local stall alert active=%t, want %t", label, active != nil, wantState == "monitor_stalled")
			}
			if active != nil {
				record, err := json.Marshal(active)
				if err != nil {
					t.Fatal(err)
				}
				t.Logf("WATCHDOG_ALERT %s %s", label, record)
			}
		}

		q := m.taskQueue
		if holdEarlierClaim {
			// One worker never returns its claim. Another finishes a read
			// after that claim starts, so the claim-only rule sees a partial
			// slowdown even after the second worker is parked below.
			take := func(name string) ScheduledTask {
				t.Helper()
				q.Upsert(ScheduledTask{InstanceType: InstanceTypePBS, InstanceName: name, NextRun: time.Now()})
				task, ok := q.WaitNext(ctx)
				if !ok || task.InstanceName != name {
					t.Fatalf("want claim for %s, got %+v", name, task)
				}
				return task
			}
			take("hung-sibling")
			time.Sleep(time.Second)
			previous := take("previous-return")
			previous.NextRun = time.Now().Add(time.Hour)
			q.completeClaim(previous, previous, pollOnCadence)
		}
		peerDue := time.Now().Add(2 * budget)
		q.Upsert(ScheduledTask{InstanceType: InstanceTypePVE, InstanceName: scheduleFixtureNode, NextRun: peerDue, Interval: scheduleFixtureCadence})
		q.Upsert(ScheduledTask{InstanceType: InstanceTypePBS, InstanceName: "fixture-fault", NextRun: time.Now()})
		go m.taskWorker(ctx, 0)
		synctest.Wait()
		select {
		case <-entered:
		default:
			t.Fatal("worker did not reach the held panic diagnostic")
		}

		time.Sleep(budget)
		check("future", "healthy", "/ping/fixture")
		time.Sleep(time.Until(peerDue) + budget - time.Second)
		check("within", "healthy", "/ping/fixture")

		time.Sleep(time.Second)
		if next, ok := q.Get(InstanceTypePVE, scheduleFixtureNode); reads != 0 || !ok || !next.NextRun.Equal(peerDue) {
			t.Fatalf("expected the peer still queued at %s with no provider read; got %+v queued=%v reads=%d", peerDue, next, ok, reads)
		}
		if _, stalled := q.pollClaimStall(time.Now(), budget); stalled {
			t.Fatal("the unclaimed backlog, not the claim-based check, must explain this stall")
		}
		check("stalled", "monitor_stalled", "/ping/fixture/fail")

		// A newly inserted, backdated deadline moves to the front of the heap,
		// but the original peer is still due and no worker came back.
		q.Upsert(ScheduledTask{InstanceType: InstanceTypePBS, InstanceName: "backdated", NextRun: peerDue.Add(-time.Hour)})
		check("reordered", "monitor_stalled", "/ping/fixture/fail")
		q.Remove(InstanceTypePBS, "backdated")

		unblock()
		synctest.Wait()
		if next, ok := q.Get(InstanceTypePVE, scheduleFixtureNode); reads != 1 || !ok || !next.NextRun.After(time.Now()) {
			t.Fatalf("released worker did not read and reschedule the peer: reads=%d next=%+v queued=%v", reads, next, ok)
		}
		check("recovered", "healthy", "/ping/fixture")
	})
}

func TestPollDispatchStallBoundaries(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		const budget = 3 * time.Minute
		ctx := t.Context()
		q := NewTaskQueue()
		check := func(label string, want time.Time) {
			t.Helper()
			if got := q.pollDispatchStall(time.Now(), budget); !got.Equal(want) {
				t.Errorf("%s: stall starts at %v, want %v", label, got, want)
			}
		}
		check("empty", time.Time{})
		enqueuedAt := time.Now()
		old := ScheduledTask{InstanceType: InstanceTypePBS, InstanceName: "old", NextRun: enqueuedAt.Add(-time.Hour)}
		q.Upsert(old)
		check("backdated task just inserted", time.Time{})
		time.Sleep(budget)
		q.upsertPlan(old, 0)
		check("planner did not reset due time", enqueuedAt)

		// The watchdog reads even while another path owns the queue mutex.
		q.mu.Lock()
		check("queue mutex held", enqueuedAt)
		q.mu.Unlock()

		q.Upsert(ScheduledTask{InstanceType: InstanceTypePVE, InstanceName: "older", NextRun: enqueuedAt.Add(-2 * time.Hour)})
		check("a new head did not interrupt the due backlog", enqueuedAt)
		claim, ok := q.WaitNext(ctx)
		if !ok || claim.InstanceName != "older" {
			t.Fatalf("expected older claim, got %+v", claim)
		}
		check("old backlog with an active claim", time.Time{})
		time.Sleep(budget)
		check("outstanding claim does not mask a full budget without dispatch", time.Now().Add(-budget))
		q.completeClaim(claim, ScheduledTask{}, noPollReschedule)
		returnedAt := time.Now()
		check("worker just returned", time.Time{})
		time.Sleep(budget)
		check("no next dequeue after a full budget", returnedAt)

		old.NextRun = time.Now().Add(time.Hour)
		q.Upsert(old)
		check("explicit retime to future", time.Time{})
		q.Remove(old.InstanceType, old.InstanceName)
		immediate := ScheduledTask{InstanceType: InstanceTypePBS, InstanceName: "immediate"}
		insertedAt := time.Now()
		q.Upsert(immediate)
		check("zero due time is new work", time.Time{})
		time.Sleep(budget)
		check("zero due time can age", insertedAt)
		immediate.NextRun = time.Now().Add(-time.Hour)
		q.Upsert(immediate)
		check("retiming due work to another past deadline did not reset its age", insertedAt)
		q.Remove(immediate.InstanceType, immediate.InstanceName)
		check("removal clears overdue head", time.Time{})
		immediate.NextRun = time.Now().Add(-time.Hour)
		newlyDue := time.Now()
		q.Upsert(immediate)
		check("new due work started an independent interval", time.Time{})
		time.Sleep(budget)
		check("age starts after idle, not at the old deadline", newlyDue)
	})
}
