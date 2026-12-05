package monitoring

import (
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

// stall reports whether agent intake has stopped, using the same rule as the
// poll-claim check: an apply running for at least after is wedged, and intake
// is stalled when some apply is wedged and none has completed since the most
// recently wedged one started. Another agent's report completing since then
// keeps intake healthy, so one stuck report does not flap the watchdog while
// others still land. No applies in flight is never a stall. The returned time
// is the latest evidence that intake was moving.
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
	if !p.returnedAt.IsZero() && !p.returnedAt.Before(newestWedged) {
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
