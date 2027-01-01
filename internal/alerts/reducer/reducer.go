// Package reducer is the deterministic alert transition core scoped by
// docs/ALERT_ENGINE_EVOLUTION.md Phase 1. It reimplements the alert
// manager's transition semantics as a pure function over explicit state:
// no locks, no I/O, no wall clock — time enters only through the signal's
// ObservedAt. That determinism is what lets the parity harness in the
// alerts package diff this core against the live manager on identical
// input sequences, and what will let the lifecycle contract suite run
// exhaustively once families cut over (Phase 2).
//
// Scope of this slice: the metric-threshold family — hysteresis
// trigger/clear, sustained-for delay with dip reset, and warning/critical
// severity derivation. The semantics are characterized from
// Manager.checkMetric, not designed fresh; behavior differences are bugs
// here, never improvements. Notification policy (cooldown, quiet hours,
// rate limits) is out of scope by design: it stays a downstream consumer
// of transition events.
package reducer

import (
	"fmt"
	"time"
)

// MetricSignal is one observation of one metric on one resource.
type MetricSignal struct {
	ResourceID   string
	ResourceType string
	// Key is the incident sub-key (the canonical metric spec ID). When
	// empty it falls back to Metric, which older callers and tests use.
	Key string
	// Metric is the metric name, used for percentage classification.
	Metric string
	Value  float64
	// RuntimeTick mirrors DiscreteSignal: a monotonic reading (valid when
	// RuntimeTickValid) that the intent gate accrues grace on.
	RuntimeTick      time.Duration
	RuntimeTickValid bool
	ObservedAt       time.Time
}

func (s MetricSignal) subKey() string {
	if s.Key != "" {
		return s.Key
	}
	return s.Metric
}

// MetricRule is the resolved threshold policy for one resource+metric.
// A Trigger <= 0 disables the rule: any pending or firing incident for the
// key is cleared, mirroring the manager's disabled-threshold path.
type MetricRule struct {
	Trigger float64
	// Clear is the hysteresis release threshold. When <= 0 it falls back to
	// Trigger, exactly as the manager does.
	Clear float64
	// Critical, when set, escalates severity at/above it (the canonical
	// spec family carries an explicit critical threshold). When nil, the
	// legacy derived escalation (trigger+10, percent-capped at 99) applies
	// unless CriticalDisabled — the canonical family omits escalation
	// entirely at triggers where the derived value would not exceed the
	// trigger.
	Critical         *float64
	CriticalDisabled bool
	// DelaySeconds is the sustained-above-trigger duration required before
	// firing. Zero fires on the first exceeding observation. Ignored when
	// an explicit Intent gate is supplied — the manager's explicit intent
	// policies replace the legacy time-threshold delay.
	DelaySeconds int
	// CriticalBypassesDelay lets urgent evidence activate immediately while
	// warning-level evidence still has to survive the stability window. It is
	// intentionally ignored when an explicit Intent gate is present: explicit
	// operator policy remains authoritative.
	CriticalBypassesDelay bool
	// RecoveryDelaySeconds is the continuous time at or below Clear required
	// before a firing incident resolves. A value <= 0 preserves immediate
	// hysteresis recovery.
	RecoveryDelaySeconds int
	// Intent is the resolved intent-policy context for this observation
	// (metric.<name> signals); nil means no gate.
	Intent *DiscreteIntent
}

// Severity mirrors the manager's two-level model.
type Severity string

const (
	SeverityWarning  Severity = "warning"
	SeverityCritical Severity = "critical"
)

// IncidentState is the explicit lifecycle state of one incident.
type IncidentState string

const (
	// StatePending: the value is above trigger but the sustained-for delay
	// has not elapsed yet.
	StatePending IncidentState = "pending"
	// StateFiring: the incident is active.
	StateFiring IncidentState = "firing"
)

// Incident is the reducer's record for one resource+metric key. Absence
// from State means idle.
type Incident struct {
	ResourceID   string
	ResourceType string
	// Key is the incident sub-key: the metric name for the metric family,
	// the discrete state key for the confirmation family.
	Key          string
	State        IncidentState
	Severity     Severity
	PendingSince time.Time
	StartedAt    time.Time
	LastValue    float64
	// Confirmations is the consecutive-match count for the confirmation
	// family; unused by the metric family.
	Confirmations int
	// RecoveryCount is the consecutive non-matching count while firing,
	// toward DiscreteRule.RecoveryConfirmations; reset by any matching
	// observation. Unused by the metric family.
	RecoveryCount int
	// RecoverySince and its monotonic companions track a continuous healthy
	// run for metric rules with a recovery stability window.
	RecoverySince           time.Time
	RecoveryElapsed         time.Duration
	RecoveryTicksSupplied   bool
	LastRecoveryRuntimeTick time.Duration
	Acknowledged            bool
	AckUser                 string
	AckAt                   time.Time
	// Backup-run bookkeeping for the intent gate's backup-offline deferral
	// sub-policy (confirmation family only).
	BackupActive       bool
	BackupEnded        bool
	BackupEndedElapsed time.Duration
	// GraceElapsed accrues the intent gate's condition-active time from the
	// signal's monotonic RuntimeTick when supplied, making the gate immune
	// to wall-clock jumps exactly as the manager's intent machinery is.
	GraceElapsed    time.Duration
	TicksSupplied   bool
	LastRuntimeTick time.Duration
	LastObservedAt  time.Time
}

// EventType enumerates transition events emitted by Apply.
type EventType string

const (
	EventPending        EventType = "pending"
	EventPendingCleared EventType = "pending_cleared"
	EventFired          EventType = "fired"
	// EventRefired reopens the same occurrence. It keeps its original
	// start and history entry and can notify again.
	EventRefired         EventType = "refired"
	EventSeverityChanged EventType = "severity_changed"
	EventResolved        EventType = "resolved"
)

// RefireRetention is how long a new observation inherits a resolved
// occurrence's start. A detector that already knows the identical start
// keeps that occurrence even after this interval.
const RefireRetention = 5 * time.Minute

// AckRetention is how long an acknowledgement survives after its incident
// resolves. Even an exact occurrence match cannot extend this window.
// Time is measured on the signal's ObservedAt.
const AckRetention = RefireRetention

// Event is one transition emitted by Apply.
type Event struct {
	Type       EventType
	ResourceID string
	Key        string
	Severity   Severity
	Value      float64
	At         time.Time
}

// resolvedRecord identifies the last resolved occurrence for a re-fire.
type resolvedRecord struct {
	StartedAt  time.Time
	ResolvedAt time.Time
}

// ackRecord preserves an acknowledgement across incident rebuilds and
// short resolve/re-fire cycles, mirroring the manager's canonical ack
// records.
type ackRecord struct {
	User       string
	At         time.Time
	InactiveAt time.Time // zero while the incident is still firing
}

// State holds every incident the reducer tracks. It is not safe for
// concurrent use; the owner serializes Apply calls.
type State struct {
	incidents map[string]*Incident
	resolved  map[string]resolvedRecord
	acks      map[string]ackRecord
}

// NewState returns an empty reducer state.
func NewState() *State {
	return &State{
		incidents: make(map[string]*Incident),
		resolved:  make(map[string]resolvedRecord),
		acks:      make(map[string]ackRecord),
	}
}

// Acknowledge marks a firing incident acknowledged and records the
// acknowledgement so rebuilds and short resolve/re-fire cycles keep it.
// Returns false when no firing incident exists for the key, mirroring the
// manager's not-found error.
func (s *State) Acknowledge(resourceID, subKey, user string, at time.Time) bool {
	key := incidentKey(resourceID, subKey)
	incident, ok := s.incidents[key]
	if !ok || incident.State != StateFiring {
		return false
	}
	if incident.Acknowledged {
		return true
	}
	incident.Acknowledged = true
	incident.AckUser = user
	incident.AckAt = at
	s.acks[key] = ackRecord{User: user, At: at}
	return true
}

// Unacknowledge removes an acknowledgement from a firing incident and
// deletes its record. Returns false when no firing incident exists.
func (s *State) Unacknowledge(resourceID, subKey string) bool {
	key := incidentKey(resourceID, subKey)
	incident, ok := s.incidents[key]
	if !ok || incident.State != StateFiring {
		return false
	}
	incident.Acknowledged = false
	incident.AckUser = ""
	incident.AckAt = time.Time{}
	delete(s.acks, key)
	return true
}

// markAckInactive stamps the ack record when its incident resolves, which
// starts the AckRetention window.
func (s *State) markAckInactive(key string, at time.Time) {
	if record, ok := s.acks[key]; ok && record.InactiveAt.IsZero() {
		record.InactiveAt = at
		s.acks[key] = record
	}
}

// restoreAck applies a preserved acknowledgement to a newly activated
// incident when its record is still inside AckRetention; expired records
// are dropped.
func (s *State) restoreAck(key string, incident *Incident, observedAt time.Time) {
	record, ok := s.acks[key]
	if !ok {
		return
	}
	if !record.InactiveAt.IsZero() && !record.InactiveAt.After(observedAt.Add(-AckRetention)) {
		delete(s.acks, key)
		return
	}
	// The record becomes live again with the incident.
	record.InactiveAt = time.Time{}
	s.acks[key] = record
	incident.Acknowledged = true
	incident.AckUser = record.User
	incident.AckAt = record.At
}

func incidentKey(resourceID, subKey string) string {
	return fmt.Sprintf("%s\x00%s", resourceID, subKey)
}

// Incident returns a copy of the tracked incident for the key, if any.
func (s *State) Incident(resourceID, subKey string) (Incident, bool) {
	if s == nil {
		return Incident{}, false
	}
	incident, ok := s.incidents[incidentKey(resourceID, subKey)]
	if !ok {
		return Incident{}, false
	}
	return *incident, true
}

// FiringCount reports how many incidents are currently firing.
func (s *State) FiringCount() int {
	count := 0
	for _, incident := range s.incidents {
		if incident.State == StateFiring {
			count++
		}
	}
	return count
}

// PruneStalePending drops pending (never-activated) incidents whose last
// observation is older than cutoff. A resource that stops being observed
// mid-run would otherwise leak its pending incident forever.
func (s *State) PruneStalePending(cutoff time.Time) int {
	removed := 0
	for key, incident := range s.incidents {
		if incident.State == StatePending && incident.LastObservedAt.Before(cutoff) {
			delete(s.incidents, key)
			removed++
		}
	}
	return removed
}

// PruneResolved drops what is remembered of occurrences that resolved before
// cutoff. A container or guest that is gone never fires again, so nothing else
// would remove its entries. An image update that is still pending gives its
// first sighting as the start and can reopen an old occurrence, so the cutoff
// has to lie well past RefireRetention.
func (s *State) PruneResolved(cutoff time.Time) int {
	removed := 0
	for key, record := range s.resolved {
		if record.ResolvedAt.Before(cutoff) {
			delete(s.resolved, key)
			removed++
		}
	}
	for key, record := range s.acks {
		if !record.InactiveAt.IsZero() && record.InactiveAt.Before(cutoff) {
			delete(s.acks, key)
			removed++
		}
	}
	return removed
}

// PendingCount reports how many incidents are in a pending (not yet
// activated) confirmation or delay run.
func (s *State) PendingCount() int {
	count := 0
	for _, incident := range s.incidents {
		if incident.State == StatePending {
			count++
		}
	}
	return count
}

// isPercentageMetric mirrors the manager's classification: these metrics
// live on a 0–100 scale, which caps the derived critical threshold.
func isPercentageMetric(metric string) bool {
	switch metric {
	case "cpu", "memory", "disk", "usage":
		return true
	default:
		return false
	}
}

// criticalThreshold mirrors the manager: critical is trigger+10, capped at
// 99 for percentage metrics so escalation stays reachable at high triggers.
func criticalThreshold(trigger float64, metric string) float64 {
	critical := trigger + 10
	if isPercentageMetric(metric) && critical > 99 {
		return 99
	}
	return critical
}

func severityFor(value float64, rule MetricRule, metric string) Severity {
	if rule.Critical != nil {
		if value >= *rule.Critical {
			return SeverityCritical
		}
		return SeverityWarning
	}
	if rule.CriticalDisabled {
		return SeverityWarning
	}
	if value >= criticalThreshold(rule.Trigger, metric) {
		return SeverityCritical
	}
	return SeverityWarning
}

// ApplyMetric advances the state for one metric observation under one rule
// and returns the transition events, in order. It is deterministic: the
// same state, signal, and rule always produce the same result.
func (s *State) ApplyMetric(signal MetricSignal, rule MetricRule) []Event {
	key := incidentKey(signal.ResourceID, signal.subKey())
	incident := s.incidents[key]

	event := func(eventType EventType, severity Severity) Event {
		return Event{
			Type:       eventType,
			ResourceID: signal.ResourceID,
			Key:        signal.subKey(),
			Severity:   severity,
			Value:      signal.Value,
			At:         signal.ObservedAt,
		}
	}

	// Disabled rule: drop pending, resolve firing. Mirrors the manager's
	// nil/zero-trigger clear path.
	if rule.Trigger <= 0 {
		if incident == nil {
			return nil
		}
		delete(s.incidents, key)
		if incident.State == StateFiring {
			s.markAckInactive(key, signal.ObservedAt)
			return []Event{event(EventResolved, incident.Severity)}
		}
		return []Event{event(EventPendingCleared, "")}
	}

	if signal.Value >= rule.Trigger {
		// Firing already: refresh value and re-derive severity. The manager
		// recomputes level on every tick, so severity can demote as well as
		// escalate while firing.
		if incident != nil && incident.State == StateFiring {
			resetMetricRecoveryRun(incident)
			previous := incident.Severity
			incident.Severity = severityFor(signal.Value, rule, signal.Metric)
			incident.LastValue = signal.Value
			incident.LastObservedAt = signal.ObservedAt
			if incident.Severity != previous {
				return []Event{event(EventSeverityChanged, incident.Severity)}
			}
			return nil
		}

		// The run enters or advances pending, then attempts activation.
		// An explicit Intent gate replaces the legacy sustained-for delay,
		// exactly as the manager's explicit intent policies replace the
		// time-threshold branch. StartedAt is the pending entry time,
		// matching the manager's use of the pending timestamp as the alert
		// start time.
		entered := false
		if incident == nil {
			incident = &Incident{
				ResourceID:      signal.ResourceID,
				ResourceType:    signal.ResourceType,
				Key:             signal.subKey(),
				State:           StatePending,
				PendingSince:    signal.ObservedAt,
				LastValue:       signal.Value,
				TicksSupplied:   signal.RuntimeTickValid,
				LastRuntimeTick: signal.RuntimeTick,
				LastObservedAt:  signal.ObservedAt,
			}
			s.incidents[key] = incident
			entered = true
		} else {
			if signal.ResourceType != "" {
				incident.ResourceType = signal.ResourceType
			}
			incident.LastValue = signal.Value
			incident.LastObservedAt = signal.ObservedAt
			if signal.RuntimeTickValid {
				if incident.TicksSupplied && signal.RuntimeTick >= incident.LastRuntimeTick {
					incident.GraceElapsed += signal.RuntimeTick - incident.LastRuntimeTick
				}
				incident.TicksSupplied = true
				incident.LastRuntimeTick = signal.RuntimeTick
			}
		}

		pendingResult := func() []Event {
			if entered {
				return []Event{event(EventPending, "")}
			}
			return nil
		}

		if rule.Intent != nil {
			if intentHoldsActivation(rule.Intent, incident, signal.ObservedAt) {
				return pendingResult()
			}
		} else if rule.DelaySeconds > 0 {
			critical := severityFor(signal.Value, rule, signal.Metric) == SeverityCritical
			if !(critical && rule.CriticalBypassesDelay) &&
				signal.ObservedAt.Sub(incident.PendingSince) < time.Duration(rule.DelaySeconds)*time.Second {
				return pendingResult()
			}
		}

		severity := severityFor(signal.Value, rule, signal.Metric)
		incident.State = StateFiring
		incident.Severity = severity
		incident.StartedAt = incident.PendingSince
		s.restoreAck(key, incident, signal.ObservedAt)
		return []Event{event(EventFired, severity)}
	}

	// Below trigger.
	if incident == nil {
		return nil
	}

	if incident.State == StatePending {
		// A dip below trigger resets the sustained-for delay entirely.
		delete(s.incidents, key)
		return []Event{event(EventPendingCleared, "")}
	}

	clear := rule.Clear
	if clear <= 0 {
		clear = rule.Trigger
	}
	if signal.Value <= clear {
		if rule.RecoveryDelaySeconds > 0 {
			if incident.RecoverySince.IsZero() {
				incident.RecoverySince = signal.ObservedAt
				incident.RecoveryTicksSupplied = signal.RuntimeTickValid
				incident.LastRecoveryRuntimeTick = signal.RuntimeTick
				incident.RecoveryElapsed = 0
				incident.LastObservedAt = signal.ObservedAt
				return nil
			}
			if signal.RuntimeTickValid {
				if incident.RecoveryTicksSupplied && signal.RuntimeTick >= incident.LastRecoveryRuntimeTick {
					incident.RecoveryElapsed += signal.RuntimeTick - incident.LastRecoveryRuntimeTick
				}
				incident.RecoveryTicksSupplied = true
				incident.LastRecoveryRuntimeTick = signal.RuntimeTick
			}
			elapsed := signal.ObservedAt.Sub(incident.RecoverySince)
			if incident.RecoveryTicksSupplied {
				elapsed = incident.RecoveryElapsed
			}
			incident.LastObservedAt = signal.ObservedAt
			if elapsed < time.Duration(rule.RecoveryDelaySeconds)*time.Second {
				return nil
			}
		}
		severity := incident.Severity
		delete(s.incidents, key)
		s.markAckInactive(key, signal.ObservedAt)
		return []Event{event(EventResolved, severity)}
	}

	// Hysteresis hold: between clear and trigger the incident stays firing.
	// The manager does not refresh value or last-seen in this band; the
	// reducer mirrors that so parity diffs stay exact.
	resetMetricRecoveryRun(incident)
	return nil
}

func resetMetricRecoveryRun(incident *Incident) {
	if incident == nil {
		return
	}
	incident.RecoverySince = time.Time{}
	incident.RecoveryElapsed = 0
	incident.RecoveryTicksSupplied = false
	incident.LastRecoveryRuntimeTick = 0
}

// SeedFiringIncident installs a firing incident directly, bypassing the
// transition functions. Shadow mode uses it to align the reducer with
// pre-existing manager state (persisted-alert restore, divergence resync);
// it is not part of normal evaluation.
func (s *State) SeedFiringIncident(resourceID, subKey string, severity Severity, startedAt time.Time, acknowledged bool, ackUser string, ackAt time.Time) {
	key := incidentKey(resourceID, subKey)
	incident := &Incident{
		ResourceID:     resourceID,
		Key:            subKey,
		State:          StateFiring,
		Severity:       severity,
		StartedAt:      startedAt,
		Confirmations:  1,
		Acknowledged:   acknowledged,
		AckUser:        ackUser,
		AckAt:          ackAt,
		LastObservedAt: startedAt,
	}
	s.incidents[key] = incident
	if acknowledged {
		if ackAt.IsZero() {
			ackAt = startedAt
		}
		s.acks[key] = ackRecord{User: ackUser, At: ackAt}
	}
}

// Forget drops any incident for the key without emitting events — the
// mirror for manual clears and the shadow feed's divergence resync. A
// firing incident is recorded as a resolved occurrence (the manager's
// manual clear adds to recently-resolved the same way), so a quick
// re-fire reactivates it, and its acknowledgement enters the retention
// window.
func (s *State) Forget(resourceID, subKey string, at time.Time) {
	key := incidentKey(resourceID, subKey)
	if incident, ok := s.incidents[key]; ok {
		if incident.State == StateFiring {
			s.recordResolved(key, incident, at)
			s.markAckInactive(key, at)
		}
		delete(s.incidents, key)
	}
}

// InterruptMetricRun ends the timing evidence for one metric key without
// resolving anything: a pending activation run is dropped and a firing
// incident's recovery run restarts. Evaluators call it when an observation is
// missing, so neither a sustained-for delay nor a recovery delay spans a gap
// in evidence. It reports whether a run was interrupted.
func (s *State) InterruptMetricRun(resourceID, subKey string) bool {
	key := incidentKey(resourceID, subKey)
	incident, ok := s.incidents[key]
	if !ok {
		return false
	}
	switch incident.State {
	case StatePending:
		delete(s.incidents, key)
		return true
	case StateFiring:
		interrupted := !incident.RecoverySince.IsZero()
		resetMetricRecoveryRun(incident)
		return interrupted
	}
	return false
}

// HasInterruptibleRuns reports whether any incident currently holds a pending
// activation/confirmation run or an in-flight recovery run on a firing alert.
func (s *State) HasInterruptibleRuns() bool {
	if s == nil {
		return false
	}
	for _, incident := range s.incidents {
		if incident.State == StatePending ||
			(incident.State == StateFiring && (!incident.RecoverySince.IsZero() || incident.RecoveryCount != 0)) {
			return true
		}
	}
	return false
}

// InterruptAllRuns ends every in-flight activation, confirmation, and recovery
// run without resolving any firing incident. Pending incidents are dropped;
// firing incidents keep their occurrence, severity, and acknowledgement while
// resetting both metric recovery windows and discrete recovery confirmation
// counts. It reports whether any run was interrupted.
func (s *State) InterruptAllRuns() bool {
	if s == nil {
		return false
	}
	interrupted := false
	for key, incident := range s.incidents {
		switch incident.State {
		case StatePending:
			delete(s.incidents, key)
			interrupted = true
		case StateFiring:
			if !incident.RecoverySince.IsZero() {
				resetMetricRecoveryRun(incident)
				interrupted = true
			}
			if incident.RecoveryCount != 0 {
				incident.RecoveryCount = 0
				interrupted = true
			}
		}
	}
	return interrupted
}

// ShiftResolved moves every resolved-occurrence timestamp by delta
// (negative = older), with the acknowledgements those occurrences left. It exists for tests and simulations that age
// resolved records past RefireRetention; production code has no reason to
// rewrite history.
func (s *State) ShiftResolved(delta time.Duration) {
	for key, record := range s.resolved {
		record.ResolvedAt = record.ResolvedAt.Add(delta)
		s.resolved[key] = record
	}
	for key, record := range s.acks {
		if !record.InactiveAt.IsZero() {
			record.InactiveAt = record.InactiveAt.Add(delta)
			s.acks[key] = record
		}
	}
}

// ShiftPending moves every pending run's start (and observation anchor) by
// delta (negative = older), for tests that simulate elapsed sustained-for
// time without waiting.
func (s *State) ShiftPending(delta time.Duration) {
	for _, incident := range s.incidents {
		if incident.State == StatePending {
			incident.PendingSince = incident.PendingSince.Add(delta)
		}
	}
}

// Reset drops every incident and record — the mirror for the manager's
// full transition-state clears (mock-mode switches, clear-all actions).
func (s *State) Reset() {
	s.incidents = make(map[string]*Incident)
	s.resolved = make(map[string]resolvedRecord)
	s.acks = make(map[string]ackRecord)
}

// DropPendingMatching clears pending (not firing) incidents matching match.
func (s *State) DropPendingMatching(match func(Incident) bool) int {
	dropped := 0
	for key, incident := range s.incidents {
		if incident.State == StatePending && (match == nil || match(*incident)) {
			delete(s.incidents, key)
			dropped++
		}
	}
	return dropped
}

// VisitPending invokes fn for each pending (not firing) incident without
// mutating state. The caller serializes access, and fn must not mutate s.
func (s *State) VisitPending(fn func(Incident)) {
	if fn == nil {
		return
	}
	for _, incident := range s.incidents {
		if incident.State == StatePending {
			fn(*incident)
		}
	}
}

// DropPendingForResourceMatching clears pending (not firing) incidents for one
// resource whose sub-key satisfies match (nil matches every sub-key).
func (s *State) DropPendingForResourceMatching(resourceID string, match func(subKey string) bool) int {
	return s.DropPendingMatching(func(incident Incident) bool {
		return incident.ResourceID == resourceID && (match == nil || match(incident.Key))
	})
}

// DropPendingForResource clears pending (not firing) incidents for one
// resource — the mirror for the manager's per-resource pending resets
// (guest suppression, threshold changes). It reports how many runs were
// dropped so callers can tell whether anything was cleared.
func (s *State) DropPendingForResource(resourceID string) int {
	return s.DropPendingForResourceMatching(resourceID, nil)
}

// DropPendingForResourceExcept clears pending (not firing) incidents for one
// resource except keepSubKey, so offline metric cleanup can discard pre-outage
// runs without resetting an active offline confirmation run on the same resource.
func (s *State) DropPendingForResourceExcept(resourceID, keepSubKey string) int {
	return s.DropPendingForResourceMatching(resourceID, func(subKey string) bool {
		return keepSubKey == "" || subKey != keepSubKey
	})
}

// CollectPendingResourceIDs adds pending (not firing) resource IDs to an
// initialized caller-owned set. include may be nil to collect every resource.
// Filtering before insertion lets per-resource cleanup merge core and shadow
// observations without allocating and deduplicating a fleet-sized snapshot
// for each state. It does not mutate incidents; the owner serializes access,
// and include must not change the state.
func (s *State) CollectPendingResourceIDs(ids map[string]struct{}, include func(string) bool) {
	for _, incident := range s.incidents {
		if incident.State == StatePending && (include == nil || include(incident.ResourceID)) {
			ids[incident.ResourceID] = struct{}{}
		}
	}
}

// PendingResourceIDs lists the resource IDs with a pending (not firing)
// incident — the enumeration hook for callers that reap runs whose
// resources disappeared (removed containers, decommissioned hosts).
func (s *State) PendingResourceIDs() []string {
	ids := make([]string, 0)
	seen := make(map[string]struct{})
	for _, incident := range s.incidents {
		if incident.State != StatePending {
			continue
		}
		if _, dup := seen[incident.ResourceID]; dup {
			continue
		}
		seen[incident.ResourceID] = struct{}{}
		ids = append(ids, incident.ResourceID)
	}
	return ids
}
