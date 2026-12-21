package monitoring

import (
	"sync"
	"time"
)

// pollClaimProgress records when each claimed poll left the queue and when
// each target last returned a claim it had admitted. The external watchdog
// uses it to tell an idle or partly slow scheduler from one where every
// in-flight poll has stopped returning.
//
// The queue holds at most one claim per target: a claimed entry stays indexed
// until completeClaim, and edits or removals made meanwhile are stored on it.
// The lock is only ever taken after TaskQueue.mu, and the watchdog read takes
// this lock alone, so the read never waits for queue or provider work.
type pollClaimProgress struct {
	mu                 sync.Mutex
	claimedAt          map[taskQueueKey]time.Time
	returnedAt         map[taskQueueKey]time.Time
	latestReturn       time.Time
	latestReturnDirty  bool      // latestReturn is an upper bound until rebuilt
	queueEligibleAt    time.Time // start of the current due backlog, or next deadline if all work is future
	lastWorkerProgress time.Time // any dequeue or return, including queue-only handoffs
}

func (p *pollClaimProgress) claim(key taskQueueKey, at time.Time) {
	p.mu.Lock()
	if p.claimedAt == nil {
		p.claimedAt = make(map[taskQueueKey]time.Time)
	}
	p.claimedAt[key] = at
	p.lastWorkerProgress = at
	p.mu.Unlock()
}

// release ends a claim's record. Only a claim whose provider work was
// admitted proves that a worker came back: a dispatcher handing back a claim
// it could not start says nothing about the workers holding the slots.
func (p *pollClaimProgress) release(key taskQueueKey, at time.Time, admitted bool) {
	p.mu.Lock()
	delete(p.claimedAt, key)
	p.lastWorkerProgress = at
	if admitted {
		if p.returnedAt == nil {
			p.returnedAt = make(map[taskQueueKey]time.Time)
		}
		if at.After(p.returnedAt[key]) {
			p.returnedAt[key] = at
			if !at.Before(p.latestReturn) {
				// A return at or beyond the old maximum makes it exact
				// again even after a target removal.
				p.latestReturn = at
				p.latestReturnDirty = false
			}
		}
	}
	p.mu.Unlock()
}

// forget drops a target that has left the queue. Its earlier returns no
// longer show that the scheduler is serving the targets that remain.
func (p *pollClaimProgress) forget(key taskQueueKey) {
	p.mu.Lock()
	if at, ok := p.returnedAt[key]; ok {
		delete(p.returnedAt, key)
		if at.Equal(p.latestReturn) {
			p.latestReturnDirty = true
		}
	}
	p.mu.Unlock()
}

// Most watchdog reads need only the current maximum. Scan once after removing
// a target that held it, not on every check while a claim remains overdue.
// Delay the scan until a check actually needs return evidence, so removal and
// completion don't scan the inventory under the worker queue lock.
func (p *pollClaimProgress) latestReturnLocked() time.Time {
	if p.latestReturnDirty {
		p.latestReturn = time.Time{}
		for _, at := range p.returnedAt {
			if at.After(p.latestReturn) {
				p.latestReturn = at
			}
		}
		p.latestReturnDirty = false
	}
	return p.latestReturn
}

// stall reports whether polling has stopped. A claim out for at least after
// is wedged. The scheduler is stalled when some claim is wedged and no target
// still in the queue has returned an admitted claim since the most recently
// wedged claim left the heap.
//
// Comparing returns with that claim, rather than with a fixed window, keeps
// one hung target from flapping the watchdog: another target polled every
// few minutes may sit idle for longer than after between its returns, but it
// has still returned since the hang began. A later claim that is not yet
// wedged neither causes nor clears a stall, and an empty queue is never
// stalled. The returned time is the latest evidence of poll progress.
func (p *pollClaimProgress) stall(now time.Time, after time.Duration) (time.Time, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var oldest, newestWedged time.Time
	wedged := false
	for _, at := range p.claimedAt {
		if oldest.IsZero() || at.Before(oldest) {
			oldest = at
		}
		if now.Sub(at) >= after && (!wedged || at.After(newestWedged)) {
			newestWedged = at
			wedged = true
		}
	}
	if !wedged {
		return time.Time{}, false
	}
	lastReturn := p.latestReturnLocked()
	if !lastReturn.IsZero() && !lastReturn.Before(newestWedged) {
		return time.Time{}, false
	}
	if lastReturn.After(oldest) {
		return lastReturn, true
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

// pollDispatchStall catches due work nobody is taking. An outstanding claim
// is not evidence of current dispatch: a wedged worker may still own it while
// its peers have stopped. A recent dequeue or hand-back buys a full budget,
// so a backlog being served does not count as a stall.
func (q *TaskQueue) pollDispatchStall(now time.Time, after time.Duration) time.Time {
	if q == nil {
		return time.Time{}
	}
	since := q.claimProgress.dispatchIdleSince()
	if since.IsZero() || now.Sub(since) < after {
		return time.Time{}
	}
	return since
}

// dispatchIdleSince returns the queue clock shared by the watchdog and the
// Prometheus collector. A zero means there is no queued work; a future time
// means no work is due yet. Neither reader needs the worker queue lock.
func (p *pollClaimProgress) dispatchIdleSince() time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.queueEligibleAt.IsZero() {
		return time.Time{}
	}
	if p.lastWorkerProgress.After(p.queueEligibleAt) {
		return p.lastWorkerProgress
	}
	return p.queueEligibleAt
}

func (p *pollClaimProgress) noteDispatchHead(next time.Time, hasHead bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	switch {
	case !hasHead:
		p.queueEligibleAt = time.Time{}
	case next.After(now):
		p.queueEligibleAt = next
	case p.queueEligibleAt.IsZero() || p.queueEligibleAt.After(now):
		// A first due task may have a backdated or zero deadline. Age it
		// only from now: the queue did not have eligible work before this.
		p.queueEligibleAt = now
	}
	// If work was already due and still is, changing the heap head is not
	// dispatch progress. Dequeues and hand-backs have their own timestamp.
}
