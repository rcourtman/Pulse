package monitoring

import (
	"testing"
	"time"

	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

func (p *agentReportApplyProgress) inFlight() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.startedAt)
}

func TestAgentReportApplyProgressStall(t *testing.T) {
	t.Parallel()
	const after = agentReportApplyStallAfter
	now := time.Now()

	t.Run("nothing in flight is not a stall", func(t *testing.T) {
		var p agentReportApplyProgress
		if _, stalled := p.stall(now, after); stalled {
			t.Fatal("empty intake reported as stalled")
		}
		id := p.begin(now.Add(-time.Hour))
		p.end(id, now.Add(-time.Hour), true)
		if _, stalled := p.stall(now, after); stalled {
			t.Fatal("intake with no apply in flight reported as stalled")
		}
		if got := p.inFlight(); got != 0 {
			t.Fatalf("in-flight applies after end = %d, want 0", got)
		}
	})

	t.Run("young apply is not a stall", func(t *testing.T) {
		var p agentReportApplyProgress
		p.begin(now.Add(-after + time.Second))
		if _, stalled := p.stall(now, after); stalled {
			t.Fatal("apply younger than the threshold reported as stalled")
		}
	})

	t.Run("wedged apply with no completion stalls at its start", func(t *testing.T) {
		var p agentReportApplyProgress
		wedgedAt := now.Add(-after - time.Minute)
		p.begin(wedgedAt)
		p.begin(now.Add(-time.Second))
		at, stalled := p.stall(now, after)
		if !stalled {
			t.Fatal("wedged apply not reported as stalled")
		}
		if !at.Equal(wedgedAt) {
			t.Fatalf("stall progress = %s, want oldest start %s", at, wedgedAt)
		}
	})

	t.Run("completion before the wedge reports last completion", func(t *testing.T) {
		var p agentReportApplyProgress
		done := p.begin(now.Add(-after - 3*time.Minute))
		completedAt := now.Add(-after - 2*time.Minute)
		p.end(done, completedAt, true)
		p.begin(now.Add(-after - 4*time.Minute))
		p.begin(now.Add(-after - time.Minute))
		at, stalled := p.stall(now, after)
		if !stalled {
			t.Fatal("wedged applies with no later completion not reported as stalled")
		}
		if !at.Equal(completedAt) {
			t.Fatalf("stall progress = %s, want last completion %s", at, completedAt)
		}
	})

	t.Run("completion after the newest wedge keeps intake healthy", func(t *testing.T) {
		var p agentReportApplyProgress
		p.begin(now.Add(-after - time.Hour))
		other := p.begin(now.Add(-time.Second))
		p.end(other, now, true)
		if _, stalled := p.stall(now, after); stalled {
			t.Fatal("one stuck report flapped the watchdog while others still landed")
		}
	})

	t.Run("a sibling completion expires while an apply is still stuck", func(t *testing.T) {
		var p agentReportApplyProgress
		hung := p.begin(now.Add(-2 * after))
		other := p.begin(now.Add(-time.Second))
		p.end(other, now, true)

		if _, stalled := p.stall(now.Add(after-time.Nanosecond), after); stalled {
			t.Fatal("a recent successful apply should keep intake healthy")
		}
		rejected := p.begin(now.Add(after - time.Second))
		p.end(rejected, now.Add(after), false)
		at, stalled := p.stall(now.Add(after), after)
		if !stalled || !at.Equal(now) {
			t.Fatalf("after successful completion expires: stall = %v at %v, want true at %v", stalled, at, now)
		}

		other = p.begin(now.Add(after))
		p.end(other, now.Add(after+time.Second), true)
		if _, stalled := p.stall(now.Add(after+time.Second), after); stalled {
			t.Fatal("a new successful apply did not restore healthy intake")
		}
		p.end(hung, now.Add(2*after), false)
		if _, stalled := p.stall(now.Add(3*after), after); stalled {
			t.Fatal("an idle intake should not be reported as wedged")
		}
	})

	t.Run("failed return does not clear a stall", func(t *testing.T) {
		var p agentReportApplyProgress
		p.begin(now.Add(-after - time.Hour))
		rejected := p.begin(now.Add(-time.Second))
		p.end(rejected, now, false)
		if _, stalled := p.stall(now, after); !stalled {
			t.Fatal("a rejected report counted as intake progress")
		}
		if got := p.inFlight(); got != 1 {
			t.Fatalf("in-flight applies after rejected end = %d, want 1", got)
		}
	})
}

func TestDeadManMonitoringProgressReportsWedgedAgentReports(t *testing.T) {
	t.Parallel()
	loop := time.Now().UTC()
	m := &Monitor{taskQueue: NewTaskQueue(), pollTimeout: time.Minute}
	m.markDeadManMonitoringProgress(loop)

	wedgedAt := time.Now().Add(-agentReportApplyStallAfter - time.Second)
	id := m.agentReportApplies.begin(wedgedAt)
	got := m.deadManMonitoringProgress()
	if !got.Equal(wedgedAt.UTC()) {
		t.Fatalf("wedged agent intake progress = %s, want %s", got, wedgedAt.UTC())
	}
	if time.Since(got) <= deadManMonitoringFreshness {
		t.Fatal("wedged agent intake would still pass the watchdog freshness check")
	}

	m.agentReportApplies.end(id, time.Now(), false)
	if got := m.deadManMonitoringProgress(); !got.Equal(loop) {
		t.Fatalf("progress after the wedged apply returned = %s, want loop progress %s", got, loop)
	}

	// The earlier of a poll stall and an intake stall wins.
	pollWedgedAt := time.Now().Add(-time.Minute - deadManPollStallGrace - time.Second)
	m.taskQueue.claimProgress.claim(taskQueueKey{InstanceTypePVE, "pve-a"}, pollWedgedAt)
	intakeWedgedAt := time.Now().Add(-time.Hour)
	m.agentReportApplies.begin(intakeWedgedAt)
	if got := m.deadManMonitoringProgress(); !got.Equal(intakeWedgedAt.UTC()) {
		t.Fatalf("combined stall progress = %s, want earliest %s", got, intakeWedgedAt.UTC())
	}

	// Without a loop mark, an intake wedge still reports its own time.
	bare := &Monitor{taskQueue: NewTaskQueue()}
	bare.agentReportApplies.begin(time.Now().Add(-time.Hour))
	if got := bare.deadManMonitoringProgress(); got.IsZero() {
		t.Fatal("wedged agent intake progress was lost without a loop mark")
	}
}

func TestApplyHostReportTracksBlockedApplyForWatchdog(t *testing.T) {
	t.Parallel()
	m := &Monitor{taskQueue: NewTaskQueue()}
	m.hostAgentLifecycleMu.Lock()

	done := make(chan error, 1)
	go func() {
		_, _, err := m.ApplyHostReportWithStatus(agentshost.Report{}, nil)
		done <- err
	}()

	deadline := time.Now().Add(5 * time.Second)
	for m.agentReportApplies.inFlight() != 1 {
		if time.Now().After(deadline) {
			m.hostAgentLifecycleMu.Unlock()
			t.Fatal("blocked host report apply was not tracked as in flight")
		}
		time.Sleep(time.Millisecond)
	}
	if _, stalled := m.agentReportApplies.stall(time.Now().Add(agentReportApplyStallAfter+time.Second), agentReportApplyStallAfter); !stalled {
		m.hostAgentLifecycleMu.Unlock()
		t.Fatal("host report blocked past the threshold was not reported as stalled")
	}

	m.hostAgentLifecycleMu.Unlock()
	if err := <-done; err == nil {
		t.Fatal("empty host report was accepted")
	}
	if got := m.agentReportApplies.inFlight(); got != 0 {
		t.Fatalf("in-flight applies after return = %d, want 0", got)
	}
	if !m.agentReportApplies.returnedAt.IsZero() {
		t.Fatal("rejected host report counted as intake progress")
	}
}
