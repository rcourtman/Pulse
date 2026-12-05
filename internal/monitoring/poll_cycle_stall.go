package monitoring

import (
	"sync"
	"time"
)

const maxConcurrentPollCycles = 2

// pollCycleProgress records only ordinary poll cycle slots for one scheduler.
// A cycle can stop before it makes a claim, or after planning while it projects
// alert state. Neither is visible to the claim watchdog. A detached
// Availability planner uses no ordinary slot and is deliberately not counted.
type pollCycleProgress struct {
	mu      sync.Mutex
	started [maxConcurrentPollCycles]time.Time
}

func (p *pollCycleProgress) begin(at time.Time) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, started := range p.started {
		if started.IsZero() {
			p.started[i] = at
			return i
		}
	}
	// The caller already owns an ordinary cycle slot, so normally there is
	// always space. An untracked pass must never replace a live marker.
	return -1
}

func (p *pollCycleProgress) finish(slot int) {
	if slot < 0 {
		return
	}
	p.mu.Lock()
	p.started[slot] = time.Time{}
	p.mu.Unlock()
}

func (p *pollCycleProgress) stalledSince(now time.Time, budget time.Duration) time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	var newest time.Time
	for _, started := range p.started {
		if started.IsZero() || now.Sub(started) < budget {
			return time.Time{}
		}
		if started.After(newest) {
			newest = started
		}
	}
	// No ordinary slot has been available since the newer cycle started.
	return newest
}
