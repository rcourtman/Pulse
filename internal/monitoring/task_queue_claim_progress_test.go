package monitoring

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
)

func TestPollClaimProgressStall(t *testing.T) {
	t.Parallel()
	const after = 3 * time.Minute
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	pve := taskQueueKey{InstanceTypePVE, "pve-a"}
	pbs := taskQueueKey{InstanceTypePBS, "pbs-a"}

	t.Run("idle queue is not stalled", func(t *testing.T) {
		var p pollClaimProgress
		if _, stalled := p.stall(now, after); stalled {
			t.Fatal("a queue that never claimed work reported a stall")
		}
		p.claim(pve, now.Add(-time.Hour))
		p.release(pve, now.Add(-time.Hour), true)
		if _, stalled := p.stall(now, after); stalled {
			t.Fatal("an idle queue with an old return reported a stall")
		}
	})

	t.Run("claims younger than the threshold are not stalled", func(t *testing.T) {
		var p pollClaimProgress
		p.claim(pve, now.Add(-after+time.Nanosecond))
		if _, stalled := p.stall(now, after); stalled {
			t.Fatal("a claim inside its budget reported a stall")
		}
	})

	t.Run("one hung claim while others return is not stalled", func(t *testing.T) {
		var p pollClaimProgress
		p.claim(pve, now.Add(-time.Hour))
		p.claim(pbs, now.Add(-time.Minute))
		p.release(pbs, now.Add(-time.Second), true)
		if _, stalled := p.stall(now, after); stalled {
			t.Fatal("a single slow target stalled the whole scheduler")
		}
	})

	t.Run("every claim hung past the threshold is stalled", func(t *testing.T) {
		var p pollClaimProgress
		p.claim(pve, now.Add(-10*time.Minute))
		p.release(pve, now.Add(-9*time.Minute), true)
		p.claim(pve, now.Add(-8*time.Minute))
		p.claim(pbs, now.Add(-5*time.Minute))
		progress, stalled := p.stall(now, after)
		if !stalled {
			t.Fatal("wedged claims were reported as progress")
		}
		if want := now.Add(-8 * time.Minute); !progress.Equal(want) {
			t.Fatalf("progress = %s, want oldest live claim %s", progress, want)
		}

		// A return after the oldest live claim is the newer evidence.
		p.claim(taskQueueKey{InstanceTypePMG, "pmg-a"}, now.Add(-7*time.Minute))
		p.release(taskQueueKey{InstanceTypePMG, "pmg-a"}, now.Add(-6*time.Minute), true)
		progress, stalled = p.stall(now, after)
		if !stalled || !progress.Equal(now.Add(-6*time.Minute)) {
			t.Fatalf("progress = %s stalled=%t, want last return %s", progress, stalled, now.Add(-6*time.Minute))
		}
	})

	t.Run("a returned claim recovers", func(t *testing.T) {
		var p pollClaimProgress
		p.claim(pve, now.Add(-10*time.Minute))
		p.claim(pbs, now.Add(-10*time.Minute))
		p.release(pbs, now, true)
		if _, stalled := p.stall(now, after); stalled {
			t.Fatal("a fresh return did not clear the stall")
		}
		p.release(pve, now, true)
		if _, stalled := p.stall(now.Add(time.Hour), after); stalled {
			t.Fatal("released claims kept the stall alive")
		}
	})

	t.Run("one hung target does not flap while a slower target keeps returning", func(t *testing.T) {
		// pbs polls every five minutes, longer than the stall threshold, so
		// it sits idle past the threshold between returns. The pve hang is
		// one slow target, not a stopped scheduler, at every point.
		var p pollClaimProgress
		start := now.Add(-time.Hour)
		p.claim(pbs, start.Add(-time.Second))
		p.release(pbs, start, true)
		p.claim(pve, start.Add(time.Second))
		const cadence = 5 * time.Minute
		nextPBS := start.Add(cadence)
		for at := start.Add(cadence + 2*time.Second); at.Before(now); at = at.Add(10 * time.Second) {
			if !at.Before(nextPBS) {
				p.claim(pbs, nextPBS)
				p.release(pbs, nextPBS.Add(time.Second), true)
				nextPBS = nextPBS.Add(cadence)
			}
			if _, stalled := p.stall(at, after); stalled {
				t.Fatalf("one hung target reported a stall at %s, %s after the last pbs return", at, at.Sub(nextPBS.Add(-cadence+time.Second)))
			}
		}
	})

	t.Run("a target that left the queue no longer shows progress", func(t *testing.T) {
		var p pollClaimProgress
		p.claim(pve, now.Add(-time.Hour))
		p.claim(pbs, now.Add(-10*time.Minute))
		p.release(pbs, now.Add(-10*time.Minute+time.Second), true)
		if _, stalled := p.stall(now, after); stalled {
			t.Fatal("a target that returned after the hang began did not count")
		}
		p.forget(pbs)
		progress, stalled := p.stall(now, after)
		if !stalled {
			t.Fatal("a removed target kept vouching for the only remaining, hung target")
		}
		if want := now.Add(-time.Hour); !progress.Equal(want) {
			t.Fatalf("progress = %s, want hung claim %s", progress, want)
		}
	})

	t.Run("latest return follows live targets across retirement", func(t *testing.T) {
		var p pollClaimProgress
		p.claim(pve, now.Add(-20*time.Minute))
		p.claim(pbs, now.Add(-10*time.Minute))
		a := taskQueueKey{InstanceTypeAvailability, "a"}
		b := taskQueueKey{InstanceTypeAvailability, "b"}
		peer := taskQueueKey{InstanceTypePMG, "peer"}
		returnAt := func(key taskQueueKey, at time.Time) {
			p.claim(key, at.Add(-time.Second))
			p.release(key, at, true)
		}
		expect := func(want time.Time, wantStalled bool) {
			t.Helper()
			got, stalled := p.stall(now, after)
			if !got.Equal(want) || stalled != wantStalled {
				t.Fatalf("progress = %v, stalled = %t; want %v, %t", got, stalled, want, wantStalled)
			}
		}

		top := now.Add(-time.Minute)
		returnAt(a, top)
		returnAt(b, top)
		p.forget(a)
		expect(time.Time{}, false) // The equal return on b is still live.

		p.forget(b)
		earlier := now.Add(-15 * time.Minute)
		returnAt(peer, earlier)
		expect(earlier, true) // The removed maximum is not evidence of progress.
		expect(earlier, true) // A second read must give the same evidence.

		p.forget(peer)
		returnAt(a, now.Add(-time.Second))
		expect(time.Time{}, false) // New evidence supersedes an invalid maximum.
		p.forget(a)
		expect(now.Add(-20*time.Minute), true)
	})

	t.Run("a new claim neither causes nor clears a wedge", func(t *testing.T) {
		var p pollClaimProgress
		p.claim(pve, now.Add(-10*time.Minute))
		p.claim(pbs, now.Add(-5*time.Minute))
		if _, stalled := p.stall(now, after); !stalled {
			t.Fatal("two wedged claims were not a stall")
		}
		p.claim(taskQueueKey{InstanceTypePMG, "pmg-a"}, now.Add(-time.Second))
		if _, stalled := p.stall(now, after); !stalled {
			t.Fatal("a claim still inside its budget hid the wedged workers")
		}
	})

	t.Run("a target that wedges later restarts the comparison", func(t *testing.T) {
		// pbs returned after pve hung, then hung itself: nothing has
		// returned since the most recent wedge, so polling has stopped.
		var p pollClaimProgress
		p.claim(pve, now.Add(-time.Hour))
		p.claim(pbs, now.Add(-30*time.Minute))
		p.release(pbs, now.Add(-30*time.Minute+time.Second), true)
		p.claim(pbs, now.Add(-20*time.Minute))
		if _, stalled := p.stall(now, after); !stalled {
			t.Fatal("every scheduled target wedged without a later return was not a stall")
		}
	})

	t.Run("a claim handed back unstarted is not a return", func(t *testing.T) {
		var p pollClaimProgress
		p.claim(pve, now.Add(-10*time.Minute))
		p.claim(pbs, now.Add(-5*time.Second))
		p.release(pbs, now, false)
		if _, stalled := p.stall(now, after); !stalled {
			t.Fatal("a dispatcher returning an unadmitted claim hid wedged workers")
		}
	})
}

func TestTaskQueueTracksClaimsForPollStall(t *testing.T) {
	t.Parallel()
	const after = 3 * time.Minute
	q := NewTaskQueue()
	q.Upsert(ScheduledTask{InstanceType: InstanceTypePVE, InstanceName: "pve-a", NextRun: time.Now().Add(-time.Second), Interval: 10 * time.Second})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	task, ok := q.WaitNext(ctx)
	if !ok {
		t.Fatal("due task was not claimed")
	}
	if _, stalled := q.pollClaimStall(time.Now(), after); stalled {
		t.Fatal("a fresh claim reported a stall")
	}
	if _, stalled := q.pollClaimStall(time.Now().Add(after), after); !stalled {
		t.Fatal("a claim out past the threshold without returns was not a stall")
	}

	// A stale completion for a target that is no longer claimed must not
	// count as a worker return.
	q.completeClaim(ScheduledTask{InstanceType: InstanceTypePBS, InstanceName: "unclaimed"}, ScheduledTask{}, pollOnCadence)
	if _, stalled := q.pollClaimStall(time.Now().Add(after), after); !stalled {
		t.Fatal("completion of an unclaimed target counted as poll progress")
	}

	next := task
	next.NextRun = time.Now().Add(time.Hour)
	q.completeClaim(task, next, pollOnCadence)
	if _, stalled := q.pollClaimStall(time.Now().Add(time.Hour), after); stalled {
		t.Fatal("a returned claim kept the stall alive")
	}

	// A target that returned after a hang began shows the scheduler is
	// serving others, until it is removed from the queue.
	hung := task
	hung.NextRun = time.Now().Add(-time.Second)
	q.Upsert(hung)
	if claimed, ok := q.WaitNext(ctx); !ok || claimed.InstanceName != hung.InstanceName {
		t.Fatalf("hung pve task was not claimed: %+v ok=%t", claimed, ok)
	}
	q.Upsert(ScheduledTask{InstanceType: InstanceTypePBS, InstanceName: "pbs-a", NextRun: time.Now().Add(-time.Second), Interval: 10 * time.Second})
	pbsTask, ok := q.WaitNext(ctx)
	if !ok || pbsTask.InstanceName != "pbs-a" {
		t.Fatalf("due pbs task was not claimed: %+v ok=%t", pbsTask, ok)
	}
	pbsNext := pbsTask
	pbsNext.NextRun = time.Now().Add(time.Hour)
	q.completeClaim(pbsTask, pbsNext, pollOnCadence)
	if _, stalled := q.pollClaimStall(time.Now().Add(after), after); stalled {
		t.Fatal("an idle target that returned after the hang began did not count")
	}
	q.Remove(InstanceTypePBS, "pbs-a")
	if _, stalled := q.pollClaimStall(time.Now().Add(after), after); !stalled {
		t.Fatal("a removed target kept vouching for the hung one")
	}
	q.completeClaim(hung, ScheduledTask{}, noPollReschedule)

	var nilQueue *TaskQueue
	if _, stalled := nilQueue.pollClaimStall(time.Now(), after); stalled {
		t.Fatal("a monitor without a scheduler reported a stall")
	}
}

func TestDeadManMonitoringProgressReportsWedgedPolls(t *testing.T) {
	t.Parallel()
	loop := time.Now().UTC()
	m := &Monitor{taskQueue: NewTaskQueue(), pollTimeout: time.Minute}
	m.markDeadManMonitoringProgress(loop)

	if got := m.deadManMonitoringProgress(); !got.Equal(loop) {
		t.Fatalf("idle scheduler progress = %s, want loop progress %s", got, loop)
	}

	key := taskQueueKey{InstanceTypePVE, "pve-a"}
	wedgedAt := time.Now().Add(-time.Minute - deadManPollStallGrace - time.Second)
	m.taskQueue.claimProgress.claim(key, wedgedAt)
	got := m.deadManMonitoringProgress()
	if !got.Equal(wedgedAt.UTC()) {
		t.Fatalf("wedged poll progress = %s, want last poll progress %s", got, wedgedAt.UTC())
	}
	if time.Since(got) <= deadManMonitoringFreshness {
		t.Fatal("wedged poll progress would still pass the watchdog freshness check")
	}

	m.taskQueue.claimProgress.release(key, time.Now(), true)
	if got := m.deadManMonitoringProgress(); !got.Equal(loop) {
		t.Fatalf("recovered progress = %s, want loop progress %s", got, loop)
	}

	// Without a loop mark, a wedge still reports its own progress time.
	bare := &Monitor{taskQueue: NewTaskQueue()}
	bare.taskQueue.claimProgress.claim(key, time.Now().Add(-time.Hour))
	if got := bare.deadManMonitoringProgress(); got.IsZero() {
		t.Fatal("wedged poll progress was lost without a loop mark")
	}
}

func TestWatchdogDoesNotCountBreakerDeferralAsPollProgress(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		q := NewTaskQueue()
		// A VE claim entered the scheduler earlier and has never returned.
		hung := ScheduledTask{InstanceType: InstanceTypePVE, InstanceName: "fixture-ve", NextRun: time.Now()}
		q.Upsert(hung)
		if _, ok := q.WaitNext(ctx); !ok {
			t.Fatal("could not claim fixture VE poll")
		}
		time.Sleep(time.Minute + deadManPollStallGrace + time.Second)

		task := ScheduledTask{InstanceType: InstanceTypePBS, InstanceName: "fixture-pbs", Interval: time.Minute, NextRun: time.Now()}
		breaker := newCircuitBreaker(1, time.Minute, 5*time.Minute, time.Minute)
		breaker.recordFailure(time.Now())
		_, _, retryAt := breaker.State()
		m := &Monitor{
			taskQueue: q, pollTimeout: time.Minute,
			circuitBreakers: map[string]*circuitBreaker{schedulerKey(task.InstanceType, task.InstanceName): breaker},
		}
		m.executor = newRealExecutor(m)
		built, ran := 0, 0
		if err := m.RegisterPollProvider(testPollProvider{
			providerType: task.InstanceType,
			buildPollTask: func(string) (PollTask, error) {
				built++
				return PollTask{Run: func(context.Context) { ran++ }}, nil
			},
		}); err != nil {
			t.Fatal(err)
		}

		manager := alerts.NewManagerWithDataDir(t.TempDir(), alerts.WithoutPersistedAlertRestore())
		defer manager.Stop()
		var path string
		d := newDeadManTestRuntime(t, time.Now(), deadManRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			path = r.URL.Path
			return deadManResponse(http.StatusOK, "OK"), nil
		}))
		d.now = time.Now
		checkCycle := func(wantPath string, wantAlert bool) {
			t.Helper()
			m.markDeadManMonitoringProgress(time.Now())
			d.runCycle(ctx, func() string { return "https://watchdog.example.com/ping/fixture" }, m.deadManMonitoringProgress)
			d.alertProjection.drain(manager)
			if path != wantPath {
				t.Errorf("watchdog path = %q, want %q", path, wantPath)
			}
			found := false
			for _, alert := range manager.GetActiveAlerts() {
				found = found || alert.Type == alerts.DeadManMonitoringStalledAlertType
			}
			if found != wantAlert {
				t.Errorf("active monitoring stall alert = %t, want %t", found, wantAlert)
			}
		}

		q.Upsert(task)
		runNext := func() {
			t.Helper()
			claimed, ok := q.WaitNext(ctx)
			if !ok || claimed.InstanceName != task.InstanceName {
				t.Fatalf("could not claim fixture PBS poll: %+v", claimed)
			}
			m.executeAndRescheduleTask(ctx, claimed, nil, 0)
		}
		runNext()
		if built != 0 || ran != 0 {
			t.Fatalf("breaker deferral built %d and ran %d provider tasks; want neither", built, ran)
		}
		if retry, ok := q.Get(task.InstanceType, task.InstanceName); !ok || !retry.NextRun.Equal(retryAt) || retry.Interval != task.Interval {
			t.Fatalf("deferred retry = %+v, present=%t, want existing interval and retry at %v", retry, ok, retryAt)
		}
		// A routine plan refresh cannot erase the retry deadline.
		q.upsertPlan(task, 0)
		if retry, ok := q.Get(task.InstanceType, task.InstanceName); !ok || !retry.NextRun.Equal(retryAt) {
			t.Fatalf("plan refresh lost deferred retry: %+v, present=%t", retry, ok)
		}
		checkCycle("/ping/fixture/fail", true)

		// The next claim waits for the half-open probe and actually runs.
		// A returning sibling still suppresses a false whole-scheduler alarm.
		runNext()
		if built != 1 || ran != 1 || !time.Now().Equal(retryAt) {
			t.Fatalf("probe built=%d ran=%d at %v, want one probe at %v", built, ran, time.Now(), retryAt)
		}
		checkCycle("/ping/fixture", false)
	})
}

func TestWatchdogDoesNotCountRetiredClaimAsPollProgress(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		q := NewTaskQueue()
		hung := ScheduledTask{InstanceType: InstanceTypePVE, InstanceName: "fixture-ve", NextRun: time.Now()}
		q.Upsert(hung)
		if _, ok := q.WaitNext(ctx); !ok {
			t.Fatal("could not claim the VE poll")
		}
		time.Sleep(time.Minute + deadManPollStallGrace + time.Second)

		m := &Monitor{taskQueue: q, pollTimeout: time.Minute}
		m.executor = newRealExecutor(m)
		peer := ScheduledTask{InstanceType: InstanceTypePBS, InstanceName: "fixture-pbs", NextRun: time.Now(), Interval: time.Minute}
		release := make(chan struct{})
		runs := 0
		if err := m.RegisterPollProvider(testPollProvider{
			providerType: peer.InstanceType,
			buildPollTask: func(string) (PollTask, error) {
				return PollTask{Run: func(context.Context) {
					runs++
					if runs == 2 {
						<-release
					}
				}}, nil
			},
		}); err != nil {
			t.Fatal(err)
		}
		claimDue := func(task ScheduledTask) ScheduledTask {
			t.Helper()
			claim, ok := q.WaitNext(ctx)
			if !ok || claim != task {
				t.Fatalf("claim = %+v, present=%t, want %+v", claim, ok, task)
			}
			return claim
		}

		manager := alerts.NewManagerWithDataDir(t.TempDir(), alerts.WithoutPersistedAlertRestore())
		defer manager.Stop()
		var path string
		m.deadMan = newDeadManTestRuntime(t, time.Now(), deadManRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			path = r.URL.Path
			return deadManResponse(http.StatusOK, "OK"), nil
		}))
		m.deadMan.now = time.Now
		m.deadManConfig = notifications.DeadManConfig{PingURL: "https://watchdog.example.com/ping/fixture"}
		check := func(phase string, stalled bool) {
			t.Helper()
			m.markDeadManMonitoringProgress(time.Now())
			m.deadMan.runCycle(ctx, func() string { return m.DeadManConfig().PingURL }, m.deadManMonitoringProgress)
			m.deadMan.alertProjection.drain(manager)
			wantPath, wantState := "/ping/fixture", "healthy"
			if stalled {
				wantPath, wantState = "/ping/fixture/fail", "monitor_stalled"
			}
			active := false
			for _, alert := range manager.GetActiveAlerts() {
				active = active || alert.Type == alerts.DeadManMonitoringStalledAlertType
			}
			status := m.DeadManStatus()
			if path != wantPath || status.State != wantState || active != stalled {
				t.Errorf("%s: got signal=%q state=%q alert=%t; want %q %q %t",
					phase, path, status.State, active, wantPath, wantState, stalled)
			}
			payload, err := json.Marshal(status)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("WATCHDOG_STATUS %s %s", phase, payload)
		}
		q.Upsert(peer)
		m.executeAndRescheduleTask(ctx, claimDue(peer), nil, 0)
		check("original-healthy", false)

		peer.NextRun = time.Now()
		q.Upsert(peer)
		old := claimDue(peer)
		done := make(chan struct{})
		go func() {
			defer close(done)
			m.executeAndRescheduleTask(ctx, old, nil, 0)
		}()
		defer func() {
			close(release)
			<-done
		}()
		synctest.Wait()
		if runs != 2 {
			t.Fatalf("old provider wasn't admitted: runs=%d", runs)
		}
		q.Remove(peer.InstanceType, peer.InstanceName)
		peer.NextRun = time.Now().Add(time.Minute)
		q.Upsert(peer)
		check("retired-held", true)

		// A pre-retirement claim still holds the queue slot until it returns,
		// then hands it over without vouching for its replacement.
		if _, queued := q.Get(peer.InstanceType, peer.InstanceName); queued {
			t.Fatal("replacement was queued before the old worker returned")
		}
		release <- struct{}{}
		<-done
		check("retired-returned", true)
		m.executeAndRescheduleTask(ctx, claimDue(peer), nil, 0)
		if runs != 3 {
			t.Fatalf("replacement did not run: runs=%d", runs)
		}
		check("replacement-returned", false)
	})
}
