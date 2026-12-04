package monitoring

import (
	"context"
	"testing"
	"time"
)

func TestPollClaimProgressStall(t *testing.T) {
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
