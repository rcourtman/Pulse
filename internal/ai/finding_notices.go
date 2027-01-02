// finding_notices.go decides when people are told about a finding: when it
// opens, when it becomes critical, when it is resolved, and when it returns.
package ai

import (
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/relay"
)

const (
	// noticeOwedOpened means nobody has been told yet, because of maintenance
	// or a snooze.
	noticeOwedOpened = "opened"
	// noticeOwedDelivery means only the phone app has been told, because alert
	// notifications are off.
	noticeOwedDelivery = "delivery"
	// noticeOwedResolved means that people still think the finding is open.
	noticeOwedResolved = "resolved"

	// staleFindingResolveReason closes a finding a full run didn't mention.
	staleFindingResolveReason = "No longer detected by patrol"

	// noticeOwedLimit is how long a resolved finding is kept for the message
	// that is still to go out.
	noticeOwedLimit = 7 * 24 * time.Hour
)

// FindingNotice is what people have been told about a finding.
type FindingNotice struct {
	// Severity is the highest one they were told since it last opened. It is
	// empty on findings from before this was kept, which count as told.
	Severity FindingSeverity
	// Owed is the message that could not go out yet.
	Owed string
	// At is when the last message that it is open was handed over.
	At time.Time
}

func (n *FindingNotice) resolved() {
	if n.Severity == "" && (n.Owed == noticeOwedOpened || n.Owed == noticeOwedDelivery) {
		*n = FindingNotice{} // Nobody was told, so there is nothing to take back.
		return
	}
	n.Owed = noticeOwedResolved
}

// keeps holds a resolved finding in the store until its message has gone out.
func (n FindingNotice) keeps(f *Finding, now time.Time) bool {
	return n.Severity != "" && n.Owed == noticeOwedResolved && f.ResolvedAt != nil && now.Sub(*f.ResolvedAt) < noticeOwedLimit
}

// setNotice records what people were told, unless the finding has opened or
// closed since from was read.
func (s *FindingsStore) setNotice(from *Finding, notice FindingNotice) {
	s.mu.Lock()
	f := s.findings[from.ID]
	changed := f != nil && (f.ResolvedAt == nil) == (from.ResolvedAt == nil) && f.Notice != notice
	if changed {
		f.Notice = notice
	}
	s.mu.Unlock()
	if changed {
		_ = s.ForceSave()
	}
}

func (s *FindingsStore) owedNotices() []*Finding {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var owed []*Finding
	for _, f := range s.findings {
		if f.Notice.Owed != "" {
			clone := *f
			owed = append(owed, &clone)
		}
	}
	return owed
}

func (s *FindingsStore) equivalentOpen(f *Finding) *Finding {
	s.mu.RLock()
	defer s.mu.RUnlock()
	found := s.findEquivalentActiveFindingLocked(f)
	if found == nil {
		return nil
	}
	clone := *found
	return &clone
}

// noticeFinding tells people about a finding that was just recorded, when it is
// news: it is new, it came back after they were told it was resolved, or it is
// more serious than they know. before is the finding as it was, or nil.
func (p *PatrolService) noticeFinding(before, stored *Finding) {
	if findingSeverityRank(stored.Severity) < findingSeverityRank(FindingSeverityWarning) {
		return
	}
	// A suppression rule kept it resolved, so there is nothing to say.
	if stored.ResolvedAt != nil {
		return
	}
	p.noticeMu.Lock()
	defer p.noticeMu.Unlock()
	switch {
	case before == nil, stored.Notice.Owed == noticeOwedOpened:
	case before.ResolvedAt != nil && before.Notice.Owed != noticeOwedResolved:
	default:
		known := before.Notice.Severity
		if known == "" {
			known = before.Severity
		}
		if findingSeverityRank(stored.Severity) <= findingSeverityRank(known) {
			return
		}
	}
	p.sendOpenedNotice(stored, true)
}

// sendOpenedNotice sends the message that a finding is open, or records that it
// is owed. push is false when the phone app already has it.
func (p *PatrolService) sendOpenedNotice(f *Finding, push bool) {
	hold := func(owed string) {
		p.findings.setNotice(f, FindingNotice{Severity: f.Notice.Severity, Owed: owed, At: f.Notice.At})
	}
	if !f.IsActive() || p.maintenanceSilences(f) {
		hold(noticeOwedOpened)
		return
	}
	if p.alertAlreadyTold(f) {
		p.findings.setNotice(f, FindingNotice{Severity: f.Severity})
		return
	}
	p.mu.RLock()
	pushCb, notifyCb := p.pushNotifyCallback, p.findingNotifyCallback
	p.mu.RUnlock()
	if push && pushCb != nil {
		pushCb(relay.NewPatrolFindingNotification(f.ID, string(f.Severity), string(f.Category), f.Title))
	}
	if notifyCb != nil {
		if p.notificationsPaused() {
			hold(noticeOwedDelivery)
			return
		}
		notifyCb(f)
	}
	p.findings.setNotice(f, FindingNotice{Severity: f.Severity, At: time.Now()})
}

// sendOwedNotices sends what had to wait. It runs between Patrol's own runs,
// so a message doesn't wait for the next one.
func (p *PatrolService) sendOwedNotices(now time.Time) {
	if p == nil || p.findings == nil {
		return
	}
	p.noticeMu.Lock()
	defer p.noticeMu.Unlock()
	owed := p.findings.owedNotices()
	if len(owed) == 0 {
		return
	}
	paused := p.notificationsPaused()
	for _, f := range owed {
		switch {
		case f.Notice.Owed == noticeOwedResolved:
			if f.ResolvedAt == nil {
				p.findings.setNotice(f, FindingNotice{Severity: f.Notice.Severity, At: f.Notice.At})
			} else if !paused && p.resolutionSettled(f, now) && !p.maintenanceSilences(f) && !p.mirrorsOpenAlert(f) {
				p.mu.RLock()
				resolvedCb := p.findingResolvedCallback
				p.mu.RUnlock()
				if resolvedCb != nil {
					resolvedCb(f)
				}
				p.findings.setNotice(f, FindingNotice{})
			}
		case f.IsActive() && !(paused && f.Notice.Owed == noticeOwedDelivery):
			p.sendOpenedNotice(f, f.Notice.Owed == noticeOwedOpened)
		}
	}
}

// resolutionSettled keeps a finding that comes and goes between runs from
// sending a message each time. What a person closed or Pulse checked is over at
// once. What the model only stopped mentioning is over when the next full run
// doesn't mention it either, and a flapping one after a day of rest.
func (p *PatrolService) resolutionSettled(f *Finding, now time.Time) bool {
	switch {
	case !f.AutoResolved, now.Sub(*f.ResolvedAt) >= findingFlapWindow:
		return true
	case f.Flapping != nil:
		return false
	case f.ResolveReason != staleFindingResolveReason && f.ResolveReason != "":
		return true
	case patrolFindingUsesSyntheticRuntimeResource(f):
		return true // Closed by a run that worked.
	}
	for _, run := range p.runHistoryStore.GetAll() {
		if run.Type == "patrol" && run.ErrorCount == 0 && !run.TriageSkippedLLM && run.StartedAt.After(*f.ResolvedAt) {
			return true
		}
	}
	return false
}

func (p *PatrolService) maintenanceSilences(f *Finding) bool {
	projection, found := p.findings.OperatorStateProjectionFor(f.ResourceID, time.Now())
	return found && projection.suppressesFinding(f)
}

func (p *PatrolService) notificationsPaused() bool {
	owner := p.patrolAlerts()
	return owner != nil && !owner.SendsNotifications()
}

// mirrorsOpenAlert reports whether an open alert still says what f said.
func (p *PatrolService) mirrorsOpenAlert(f *Finding) bool {
	if p.stateProvider == nil {
		return false
	}
	for _, alert := range p.alertMirrorCandidates() {
		if same, _ := findingFilesystemMatch(f, alert); same || findingMirrorsAlert(f, alert) {
			return true
		}
	}
	return false
}
