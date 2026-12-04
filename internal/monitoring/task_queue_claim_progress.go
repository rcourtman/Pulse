package monitoring

import (
	"sync"
	"time"
)

// pollClaimProgress records when each claimed poll left the queue and when a
// worker last returned a claim it had admitted. The external watchdog uses it
// to tell an idle or partly slow scheduler from one where every in-flight poll
// has stopped returning.
//
// The queue holds at most one claim per target: a claimed entry stays indexed
// until completeClaim, and edits or removals made meanwhile are stored on it.
// The lock is only ever taken after TaskQueue.mu, and the watchdog read takes
// this lock alone, so the read never waits for queue or provider work.
type pollClaimProgress struct {
	mu         sync.Mutex
	claimedAt  map[taskQueueKey]time.Time
	lastReturn time.Time
}

func (p *pollClaimProgress) claim(key taskQueueKey, at time.Time) {
	p.mu.Lock()
	if p.claimedAt == nil {
		p.claimedAt = make(map[taskQueueKey]time.Time)
	}
	p.claimedAt[key] = at
	p.mu.Unlock()
}

// release ends a claim's record. Only a claim whose provider work was
// admitted proves that a worker came back: a dispatcher handing back a claim
// it could not start says nothing about the workers holding the slots.
func (p *pollClaimProgress) release(key taskQueueKey, at time.Time, admitted bool) {
	p.mu.Lock()
	delete(p.claimedAt, key)
	if admitted && at.After(p.lastReturn) {
		p.lastReturn = at
	}
	p.mu.Unlock()
}

// stall reports whether polling has stopped: some claim has been out for at
// least after, and no admitted claim has returned within that window. One
// slow target among others that keep returning is not a stall, and neither is
// an empty queue. The returned time is the latest evidence of poll progress.
func (p *pollClaimProgress) stall(now time.Time, after time.Duration) (time.Time, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.claimedAt) == 0 {
		return time.Time{}, false
	}
	var oldest time.Time
	for _, at := range p.claimedAt {
		if oldest.IsZero() || at.Before(oldest) {
			oldest = at
		}
	}
	if now.Sub(oldest) < after {
		return time.Time{}, false
	}
	if !p.lastReturn.IsZero() && now.Sub(p.lastReturn) < after {
		return time.Time{}, false
	}
	if p.lastReturn.After(oldest) {
		return p.lastReturn, true
	}
	return oldest, true
}

// pollClaimStall is nil-safe for monitors built without a scheduler.
func (q *TaskQueue) pollClaimStall(now time.Time, after time.Duration) (time.Time, bool) {
	if q == nil {
		return time.Time{}, false
	}
	return q.claimProgress.stall(now, after)
}
