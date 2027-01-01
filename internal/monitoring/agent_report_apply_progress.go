package monitoring

import (
	"errors"
	"sync"
	"time"
)

// agentReportApplyStallAfter is how long one agent report may spend being
// applied before it counts as wedged. Applying a report updates local state
// and should take well under a second; minutes mean it is waiting on a lock
// or write that is not coming back.
const agentReportApplyStallAfter = 3 * time.Minute

// agentReportApplyProgress records when each agent report started being
// applied and when an apply last completed. The external watchdog uses it so
// that agent intake, which runs on request goroutines rather than the poll
// scheduler, cannot stop while the monitor loop keeps sending healthy
// heartbeats. An install with only agents has an empty poll queue, so the
// poll-claim check alone never sees this kind of stall.
//
// The lock guards only this bookkeeping and is never held while a report is
// applied, so the watchdog read cannot wait on agent or monitor work.
type agentReportApplyProgress struct {
	mu         sync.Mutex
	next       uint64
	startedAt  map[uint64]time.Time
	returnedAt time.Time
}

func (p *agentReportApplyProgress) begin(at time.Time) uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.startedAt == nil {
		p.startedAt = make(map[uint64]time.Time)
	}
	p.next++
	p.startedAt[p.next] = at
	return p.next
}

// end closes an apply's record. Only an apply that completed without error
// proves intake is moving: a report rejected before it reached the monitor's
// state says nothing about the applies that are stuck. A panicking apply is
// still removed, so it cannot be mistaken for a wedge forever.
func (p *agentReportApplyProgress) end(id uint64, at time.Time, completed bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.startedAt, id)
	if completed && at.After(p.returnedAt) {
		p.returnedAt = at
	}
}

// stall reports whether agent intake has stopped. An apply running for at
// least after is wedged. A successful completion since the newest wedged
// apply started shows that intake is still moving, but only for after.
// Unlike scheduled polling, intake has no next scheduled run to wait for.
// Without an expiry, a single completion can mask a wedge forever. No
// applies in flight is never a stall. The returned time is the latest
// evidence that intake was moving.
func (p *agentReportApplyProgress) stall(now time.Time, after time.Duration) (time.Time, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var oldest, newestWedged time.Time
	wedged := false
	for _, at := range p.startedAt {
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
	if !p.returnedAt.IsZero() && !p.returnedAt.Before(newestWedged) && now.Sub(p.returnedAt) < after {
		return time.Time{}, false
	}
	if p.returnedAt.After(oldest) {
		return p.returnedAt, true
	}
	return oldest, true
}

// trackAgentReportApply records one report apply for the external watchdog
// and the process-wide Prometheus scrape. Both records end when the call
// returns or unwinds; only the watchdog considers the return outcome.
func (m *Monitor) trackAgentReportApply() func(completed bool) {
	at := time.Now()
	id := m.agentReportApplies.begin(at)
	progress := m.pollWorkProgress()
	work := progress.beginReportApply(at)
	return func(completed bool) {
		m.agentReportApplies.end(id, time.Now(), completed)
		progress.finishReportApply(work)
	}
}

// ErrMonitorStopped reports that an agent report reached a monitor that was
// stopped for a reload or for the deletion of its organization.
var ErrMonitorStopped = errors.New("monitoring is restarting or has stopped, send the report again")

// agentReportIntakeDrainTimeout bounds how long Stop waits for reports that
// are still being applied, so a wedged report cannot block a reload.
const agentReportIntakeDrainTimeout = 2 * time.Second

// agentReportIntake refuses agent reports once the monitor stops. A request
// can hold the monitor across that stop. Its report would be acknowledged and
// then lost, and would write into the directory of a deleted organization.
type agentReportIntake struct {
	mu       sync.Mutex
	stopped  bool
	applying int
	drained  chan struct{} // set by stop, closed when the last report finishes
}

func (i *agentReportIntake) enter() error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.stopped {
		return ErrMonitorStopped
	}
	i.applying++
	return nil
}

func (i *agentReportIntake) leave() {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.applying--
	if i.stopped && i.applying == 0 {
		close(i.drained)
	}
}

// stop refuses further reports and returns whether those already being applied
// finished within timeout. It may be called again to keep waiting.
func (i *agentReportIntake) stop(timeout time.Duration) bool {
	i.mu.Lock()
	if !i.stopped {
		i.stopped = true
		i.drained = make(chan struct{})
		if i.applying == 0 {
			close(i.drained)
		}
	}
	drained := i.drained
	i.mu.Unlock()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-drained:
		return true
	case <-timer.C:
		return false
	}
}
