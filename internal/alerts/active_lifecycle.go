package alerts

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/eventlog"
	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/reducer"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationaltrust"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// addRecentlyResolvedUnlocked records a resolved alert under resolvedMutex.
// Callers may hold m.mu because lock order is strictly m.mu -> resolvedMutex.
func (m *Manager) addRecentlyResolvedUnlocked(resolved *ResolvedAlert) {
	m.resolvedMutex.Lock()
	if resolved == nil || resolved.Alert == nil {
		m.resolvedMutex.Unlock()
		return
	}
	storageKey := activeAlertStorageKey(resolved.Alert, resolved.Alert.ID)
	m.recentlyResolved[storageKey] = resolved
	m.registerResolvedAliasUnlocked(storageKey, resolved)
	m.pruneRecentlyResolvedUnlocked(time.Now())
	m.resolvedMutex.Unlock()
}

func (m *Manager) pruneRecentlyResolvedUnlocked(now time.Time) {
	type candidate struct {
		key        string
		resolvedAt time.Time
	}

	cutoff := now.Add(-recentlyResolvedRetention)
	candidates := make([]candidate, 0, len(m.recentlyResolved))
	for key, resolved := range m.recentlyResolved {
		if resolved == nil || resolved.ResolvedTime.Before(cutoff) {
			m.removeResolvedAlertUnlocked(key)
			continue
		}
		candidates = append(candidates, candidate{key: key, resolvedAt: resolved.ResolvedTime})
	}

	overflow := len(m.recentlyResolved) - maxRecentlyResolvedAlerts
	if overflow <= 0 {
		return
	}

	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].resolvedAt.Before(candidates[j].resolvedAt)
	})

	for _, candidate := range candidates {
		if overflow <= 0 {
			return
		}
		if _, removed := m.removeResolvedAlertUnlocked(candidate.key); removed {
			overflow--
		}
	}
}

// consumeRecentlyResolvedForRefireWithPrimaryLock consumes a resolved alert
// that is still inside the refire window. The final return value reports that
// a prior resolved occurrence exists even when it is too old to reactivate, so
// callers can explicitly append the genuine new occurrence to history.
// The caller must hold m.mu.
//
// Lock order is always m.mu -> resolvedMutex. This helper performs only
// resolved-map access while resolvedMutex is held; history, dispatch, and
// notification work remain the caller's responsibility.
func (m *Manager) consumeRecentlyResolvedForRefireWithPrimaryLock(storageKey string, now time.Time) (time.Time, time.Time, bool, bool) {
	m.resolvedMutex.Lock()
	defer m.resolvedMutex.Unlock()

	resolved, ok := m.getResolvedAlertNoLock(storageKey)
	if !ok || resolved == nil || resolved.Alert == nil {
		return time.Time{}, time.Time{}, false, false
	}
	if !resolved.ResolvedTime.After(now.Add(-recentlyResolvedRetention)) {
		return time.Time{}, resolved.ResolvedTime, false, true
	}

	startTime := resolved.Alert.StartTime
	resolvedAt := resolved.ResolvedTime
	m.removeResolvedAlertUnlocked(storageKey)
	return startTime, resolvedAt, true, true
}

// clearAlert removes an alert if it exists.
func (m *Manager) clearAlert(alertID string) {
	m.clearAlertWithResolution(alertID, nil)
}

// clearAlertWithResolution removes an alert if it exists. A non-nil
// resolution marks the close as something other than a recovery.
func (m *Manager) clearAlertWithResolution(alertID string, resolution *AlertResolution) {
	m.mu.Lock()
	alert, exists := m.getActiveAlertNoLock(alertID)
	if !exists {
		m.mu.Unlock()
		return
	}
	publicID := effectiveAlertID(alert, alertID)
	m.mirrorForgetAlertNoLock(alert)
	m.removeActiveAlertNoLock(alertID)
	alert.Resolution = resolution.Clone()
	resolvedAlert := m.newResolvedAlert(alert, time.Now(), nil)
	m.addRecentlyResolvedUnlocked(resolvedAlert)
	m.mu.Unlock()

	m.safeCallResolvedAlertCallback(resolvedAlert, publicID, false)
	m.saveActiveAlertsAsync("alert-cleared")

	log.Info().
		Str("alertID", publicID).
		Msg("Alert cleared")
}

// AcknowledgeAlert acknowledges an alert.
func (m *Manager) AcknowledgeAlert(alertID, user string) error {
	m.mu.Lock()

	key, exists := m.resolveActiveAlertKeyNoLock(alertID)
	if !exists {
		m.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrAlertNotFound, alertID)
	}
	alert, ok := m.getActiveAlertNoLock(key)
	if !ok || alert == nil {
		m.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrAlertNotFound, alertID)
	}
	if alert.Acknowledged {
		m.mu.Unlock()
		return nil
	}

	alert.Acknowledged = true
	now := time.Now()
	alert.AckTime = &now
	alert.AckUser = user

	m.setActiveAlertNoLock(key, alert)
	m.setAckRecordNoLock(alert, alertID, ackRecord{
		acknowledged: true,
		user:         user,
		time:         now,
	})
	m.mirrorAcknowledgeNoLock(alert, user, now)

	alertCopy := alert.Clone()
	m.mu.Unlock()
	m.saveActiveAlertsAsync("acknowledge")

	log.Debug().
		Str("alertID", alertID).
		Str("user", user).
		Time("ackTime", now).
		Msg("Alert acknowledgment recorded")

	m.safeCallAcknowledgedCallback(alertCopy, user)
	return nil
}

// UnacknowledgeAlert removes the acknowledged status from an alert.
func (m *Manager) UnacknowledgeAlert(alertID string) error {
	m.mu.Lock()

	key, exists := m.resolveActiveAlertKeyNoLock(alertID)
	if !exists {
		m.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrAlertNotFound, alertID)
	}
	alert, ok := m.getActiveAlertNoLock(key)
	if !ok || alert == nil {
		m.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrAlertNotFound, alertID)
	}
	if !alert.Acknowledged {
		m.mu.Unlock()
		return nil
	}

	alert.Acknowledged = false
	alert.AckTime = nil
	alert.AckUser = ""
	alert.EscalationFrom = m.policyNow()
	if alert.LastNotified == nil {
		// Acknowledged before anybody was told, for example while delivery
		// was off. Most alerts are dispatched only when they fire.
		alert.NotificationHeld = true
	}

	m.setActiveAlertNoLock(key, alert)
	m.deleteAckRecordNoLock(alert, alertID)
	m.mirrorUnacknowledgeNoLock(alert)

	alertCopy := alert.Clone()
	m.mu.Unlock()
	m.saveActiveAlertsAsync("unacknowledge")

	log.Info().
		Str("alertID", alertID).
		Msg("Alert unacknowledged")

	m.safeCallUnacknowledgedCallback(alertCopy, "")
	return nil
}

// MaxOperationalSuppressionReasonRunes bounds the operator-written reason of a
// suppression. The reason is retained in the alert's lifecycle transitions, and
// every later alert event snapshots the whole alert, so an unbounded reason is
// multiplied by the transition bound in each subsequent event.
const MaxOperationalSuppressionReasonRunes = 240

// SuppressOperationalAlert moves one canonical operational record out of the
// default attention queue without changing the detector's underlying finding.
// Suppression is bounded by an optional expiry and remains inspectable.
func (m *Manager) SuppressOperationalAlert(
	alertID string,
	actor string,
	reason string,
	expiresAt *time.Time,
) error {
	actor = strings.TrimSpace(actor)
	reason = strings.TrimSpace(reason)
	if actor == "" {
		return fmt.Errorf("suppression actor is required")
	}
	if reason == "" {
		return fmt.Errorf("suppression reason is required")
	}
	if utf8.RuneCountInString(reason) > MaxOperationalSuppressionReasonRunes {
		return fmt.Errorf(
			"suppression reason must be at most %d characters",
			MaxOperationalSuppressionReasonRunes,
		)
	}

	now := m.policyNow().UTC()
	if expiresAt != nil {
		value := expiresAt.UTC()
		if !value.After(now) {
			return fmt.Errorf("suppression expiry must be in the future")
		}
		expiresAt = &value
	}

	m.mu.Lock()
	key, exists := m.resolveActiveAlertKeyNoLock(alertID)
	if !exists {
		m.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrAlertNotFound, alertID)
	}
	alert, ok := m.getActiveAlertNoLock(key)
	if !ok || alert == nil {
		m.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrAlertNotFound, alertID)
	}
	ensureOperationalContract(alert, now)
	if alert.OperationalRecord == nil {
		m.mu.Unlock()
		return fmt.Errorf("operational record is unavailable: %s", alertID)
	}

	from := alert.OperationalRecord.State
	alert.OperationalRecord.State = operationaltrust.OperationalSuppressed
	alert.OperationalRecord.StateChangedAt = now
	alert.OperationalRecord.Suppression = &operationaltrust.Suppression{
		At:        now,
		By:        actor,
		Reason:    reason,
		ExpiresAt: expiresAt,
	}
	appendExplicitOperationalTransition(
		alert,
		from,
		operationaltrust.OperationalSuppressed,
		now,
		operationaltrust.TransitionSuppression,
		reason,
		alert.OperationalRecord.EvidenceIDs,
	)
	m.setActiveAlertNoLock(key, alert)
	alertCopy := alert.Clone()
	m.mu.Unlock()
	details := map[string]string{"actor": actor}
	if expiresAt != nil {
		details["until"] = expiresAt.UTC().Format(time.RFC3339Nano)
	}
	m.recordAlertEvent(eventlog.TypeSnoozed, alertCopy, alertID, reason,
		"Alert notifications and escalations snoozed.", details)
	m.saveActiveAlertsAsync("operational suppression")
	return nil
}

// UnsuppressOperationalAlert returns a suppressed record to the detector-owned
// active state. It does not resolve or erase the underlying alert.
func (m *Manager) UnsuppressOperationalAlert(alertID string) error {
	return m.unsuppressOperationalAlert(alertID, "suppression_removed", "system")
}

// SnoozeAlert is the user-facing, bounded alert hold. It deliberately reuses
// the canonical operational suppression record so every surface observes one
// lifecycle state rather than a UI-only timer.
func (m *Manager) SnoozeAlert(alertID, actor string, until time.Time) error {
	now := m.policyNow().UTC()
	until = until.UTC()
	if !until.After(now) {
		return fmt.Errorf("snooze expiry must be in the future")
	}
	if until.After(now.Add(30 * 24 * time.Hour)) {
		return fmt.Errorf("snooze expiry cannot be more than 30 days away")
	}
	return m.SuppressOperationalAlert(alertID, actor, "user_snooze", &until)
}

// UnsnoozeAlert resumes normal delivery policy without resolving the finding.
func (m *Manager) UnsnoozeAlert(alertID, actor string) error {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return fmt.Errorf("unsnooze actor is required")
	}
	return m.unsuppressOperationalAlert(alertID, "user_resumed", actor)
}

func (m *Manager) unsuppressOperationalAlert(alertID, reason, actor string) error {
	now := m.policyNow().UTC()
	m.mu.Lock()
	key, exists := m.resolveActiveAlertKeyNoLock(alertID)
	if !exists {
		m.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrAlertNotFound, alertID)
	}
	alert, ok := m.getActiveAlertNoLock(key)
	if !ok || alert == nil {
		m.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrAlertNotFound, alertID)
	}
	ensureOperationalContract(alert, now)
	if alert.OperationalRecord == nil || alert.OperationalRecord.State != operationaltrust.OperationalSuppressed {
		m.mu.Unlock()
		return nil
	}
	from := alert.OperationalRecord.State
	to := operationaltrust.OperationalOpen
	if alert.Acknowledged {
		to = operationaltrust.OperationalAcknowledged
	}
	alert.OperationalRecord.State = to
	alert.OperationalRecord.StateChangedAt = now
	alert.OperationalRecord.Suppression = nil
	appendExplicitOperationalTransition(alert, from, to, now,
		operationaltrust.TransitionSuppressionExpired, reason, alert.OperationalRecord.EvidenceIDs)
	m.setActiveAlertNoLock(key, alert)
	alertCopy := alert.Clone()
	m.mu.Unlock()
	m.recordAlertEvent(eventlog.TypeUnsnoozed, alertCopy, alertID, reason,
		"Alert snooze ended; normal delivery policy resumed.", map[string]string{"actor": actor})
	m.saveActiveAlertsAsync("operational unsuppression")
	return nil
}

func alertSnoozeUntil(alert *Alert, now time.Time) (*time.Time, bool) {
	if alert == nil || alert.OperationalRecord == nil ||
		alert.OperationalRecord.State != operationaltrust.OperationalSuppressed ||
		alert.OperationalRecord.Suppression == nil {
		return nil, false
	}
	if alert.OperationalRecord.Suppression.ExpiresAt == nil {
		return nil, true
	}
	until := alert.OperationalRecord.Suppression.ExpiresAt.UTC()
	if !until.After(now) {
		return &until, false
	}
	return &until, true
}

// resolvedWhileSnoozed reports whether the snooze was still running when the
// alert resolved. Resolving moves the record out of the suppressed state, so
// alertSnoozeUntil no longer sees the snooze on a resolved alert.
func resolvedWhileSnoozed(alert *Alert) bool {
	if alert == nil || alert.OperationalRecord == nil || alert.OperationalRecord.Suppression == nil || alert.LatestTransition == nil ||
		alert.LatestTransition.From != operationaltrust.OperationalSuppressed ||
		alert.LatestTransition.To != operationaltrust.OperationalResolved {
		return false
	}
	until := alert.OperationalRecord.Suppression.ExpiresAt
	return until == nil || until.After(alert.LatestTransition.At)
}

// expireOperationalSuppressions makes time-based lifecycle changes explicit
// and durable. Reads never silently mutate an expired suppression.
func (m *Manager) expireOperationalSuppressions() {
	now := m.policyNow().UTC()
	m.mu.RLock()
	ids := make([]string, 0)
	for key, alert := range m.activeAlerts {
		if until, active := alertSnoozeUntil(alert, now); until != nil && !active {
			ids = append(ids, effectiveAlertID(alert, key))
		}
	}
	m.mu.RUnlock()
	for _, id := range ids {
		if err := m.unsuppressOperationalAlert(id, "snooze_expired", "system"); err != nil {
			log.Warn().Err(err).Str("alertID", id).Msg("failed to expire alert snooze")
		}
	}
}

// MarkOperationalCollectionStale preserves an open finding when its source is
// no longer current. Missing observations therefore cannot resolve it.
func (m *Manager) MarkOperationalCollectionStale(
	alertID string,
	evidence operationaltrust.EvidenceEnvelope,
	reason string,
) error {
	return m.updateExplicitOperationalState(
		alertID,
		operationaltrust.OperationalStale,
		operationaltrust.TransitionCollectionStale,
		reason,
		&evidence,
		nil,
	)
}

// MarkOperationalCollectionUnknown preserves an open finding when collection
// completeness, permission, or provider state cannot support a stronger claim.
func (m *Manager) MarkOperationalCollectionUnknown(
	alertID string,
	evidence operationaltrust.EvidenceEnvelope,
	reason string,
) error {
	return m.updateExplicitOperationalState(
		alertID,
		operationaltrust.OperationalUnknown,
		operationaltrust.TransitionCollectionUnknown,
		reason,
		&evidence,
		nil,
	)
}

// MarkOperationalResolving records fresh recovery evidence while verification
// is still pending. Resolution remains detector-owned and requires a later
// decisive recovery observation.
func (m *Manager) MarkOperationalResolving(
	alertID string,
	evidence operationaltrust.EvidenceEnvelope,
	reason string,
) error {
	return m.updateExplicitOperationalState(
		alertID,
		operationaltrust.OperationalResolving,
		operationaltrust.TransitionRecoveryEvidence,
		reason,
		&evidence,
		nil,
	)
}

// RestoreOperationalCollectionState reopens a stale or unknown record from a
// fresh detector observation while retaining its timeline and evidence.
func (m *Manager) RestoreOperationalCollectionState(
	alertID string,
	evidence operationaltrust.EvidenceEnvelope,
) error {
	return m.updateExplicitOperationalState(
		alertID,
		operationaltrust.OperationalOpen,
		operationaltrust.TransitionDetectorDecision,
		"collection_restored",
		&evidence,
		nil,
	)
}

func (m *Manager) updateExplicitOperationalState(
	alertID string,
	state operationaltrust.OperationalState,
	cause operationaltrust.TransitionCause,
	reason string,
	evidence *operationaltrust.EvidenceEnvelope,
	mutate func(*operationaltrust.OperationalRecord),
) error {
	now := time.Now().UTC()
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return fmt.Errorf("operational transition reason is required")
	}
	if evidence != nil {
		if err := evidence.Validate(); err != nil {
			return fmt.Errorf("operational transition evidence: %w", err)
		}
	}

	m.mu.Lock()
	key, exists := m.resolveActiveAlertKeyNoLock(alertID)
	if !exists {
		m.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrAlertNotFound, alertID)
	}
	alert, ok := m.getActiveAlertNoLock(key)
	if !ok || alert == nil {
		m.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrAlertNotFound, alertID)
	}
	ensureOperationalContract(alert, now)
	if alert.OperationalRecord == nil {
		m.mu.Unlock()
		return fmt.Errorf("operational record is unavailable: %s", alertID)
	}
	from := alert.OperationalRecord.State
	if from == state {
		if evidence != nil {
			alert.Evidence = appendOperationalEvidence(alert.Evidence, evidence.Clone())
			alert.OperationalRecord.EvidenceIDs = operationalEvidenceIDs(alert.Evidence)
			if evidence.ObservedAt.After(alert.OperationalRecord.LastObservedAt) {
				alert.OperationalRecord.LastObservedAt = evidence.ObservedAt.UTC()
			}
			m.setActiveAlertNoLock(key, alert)
			m.mu.Unlock()
			operationaltrust.GetMetrics().ObserveEvidence(*evidence, now)
			m.saveActiveAlertsAsync("operational evidence refresh")
			return nil
		}
		m.mu.Unlock()
		return nil
	}

	evidenceIDs := append([]string(nil), alert.OperationalRecord.EvidenceIDs...)
	if evidence != nil {
		alert.Evidence = appendOperationalEvidence(alert.Evidence, evidence.Clone())
		evidenceIDs = []string{evidence.ID}
		alert.OperationalRecord.EvidenceIDs = operationalEvidenceIDs(alert.Evidence)
		operationaltrust.GetMetrics().ObserveEvidence(*evidence, now)
	}
	alert.OperationalRecord.State = state
	alert.OperationalRecord.StateChangedAt = now
	alert.OperationalRecord.ResolvedAt = nil
	if mutate != nil {
		mutate(alert.OperationalRecord)
	}
	appendExplicitOperationalTransition(alert, from, state, now, cause, reason, evidenceIDs)
	m.setActiveAlertNoLock(key, alert)
	m.mu.Unlock()
	m.saveActiveAlertsAsync("operational lifecycle transition")
	return nil
}

func appendExplicitOperationalTransition(
	alert *Alert,
	from operationaltrust.OperationalState,
	to operationaltrust.OperationalState,
	at time.Time,
	cause operationaltrust.TransitionCause,
	reason string,
	evidenceIDs []string,
) {
	if alert == nil || alert.OperationalRecord == nil || from == to {
		return
	}
	id, err := operationaltrust.NewTransitionID(
		alert.OperationalRecord.ID,
		from,
		to,
		at,
		cause,
		alert.OperationalRecord.CauseKey,
		evidenceIDs,
	)
	if err != nil {
		return
	}
	transition := operationaltrust.LifecycleTransition{
		ID:                  id,
		OperationalRecordID: alert.OperationalRecord.ID,
		From:                from,
		To:                  to,
		At:                  at,
		Cause:               cause,
		CauseKey:            alert.OperationalRecord.CauseKey,
		EvidenceIDs:         append([]string(nil), evidenceIDs...),
		Reason:              strings.TrimSpace(reason),
	}
	alert.LatestTransition = &transition
	alert.Transitions = appendOperationalTransition(alert.Transitions, transition.Clone())
}

type alertStatePreservationDiagnostic struct {
	alertID   string
	startTime time.Time
	duration  time.Duration
}

func (d *alertStatePreservationDiagnostic) emit() {
	if d.alertID != "" {
		log.Debug().
			Str("alertID", d.alertID).
			Time("originalStartTime", d.startTime).
			Dur("currentDuration", d.duration).
			Msg("Preserving alert state including StartTime")
	}
}

// preserveAlertState copies acknowledgement and escalation metadata from an existing alert
// into a freshly constructed alert before it replaces the existing entry in the map. This
// prevents UI state from regressing when alerts are rebuilt during polling. The caller
// holds m.mu and emits the returned diagnostic after unlocking, so refreshing one
// firing occurrence cannot hold up unrelated evaluation on the log sink.
func (m *Manager) preserveAlertState(alertID string, updated *Alert) alertStatePreservationDiagnostic {
	if updated == nil {
		return alertStatePreservationDiagnostic{}
	}
	backfillCanonicalIdentity(updated)

	if updated.NodeDisplayName == "" && updated.Node != "" {
		updated.NodeDisplayName = m.resolveNodeDisplayName(updated.Instance, updated.Node)
	}

	existing, exists := m.getActiveAlertNoLock(alertID)
	if exists && existing != nil {
		updated.StartTime = existing.StartTime
		updated.flappingCounted = existing.flappingCounted
		updated.NotificationHeld = existing.NotificationHeld
		updated.CriticalNotice = existing.CriticalNotice
		updated.FlappingUntil = existing.FlappingUntil
		updated.Connection = existing.Connection
		updated.DeliveryID = existing.DeliveryID
		if existing.LastNotified != nil {
			t := *existing.LastNotified
			updated.LastNotified = &t
		} else {
			updated.LastNotified = nil
		}
		updated.Acknowledged = existing.Acknowledged
		updated.AckUser = existing.AckUser
		if existing.AckTime != nil {
			t := *existing.AckTime
			updated.AckTime = &t
		} else {
			updated.AckTime = nil
		}
		updated.LastEscalation = existing.LastEscalation
		updated.EscalationFrom = existing.EscalationFrom
		if len(existing.EscalationTimes) > 0 {
			updated.EscalationTimes = append([]time.Time(nil), existing.EscalationTimes...)
		} else {
			updated.EscalationTimes = nil
		}
		if existing.OperationalRecord != nil {
			value := existing.OperationalRecord.Clone()
			updated.OperationalRecord = &value
		}
		if existing.LatestTransition != nil {
			value := existing.LatestTransition.Clone()
			updated.LatestTransition = &value
		}
		for _, transition := range existing.Transitions {
			updated.Transitions = appendOperationalTransition(
				updated.Transitions,
				transition.Clone(),
			)
		}
		for _, envelope := range existing.Evidence {
			updated.Evidence = appendOperationalEvidence(updated.Evidence, envelope.Clone())
		}

		return alertStatePreservationDiagnostic{
			alertID:   alertID,
			startTime: existing.StartTime,
			duration:  time.Since(existing.StartTime),
		}
	}

	if m.historyManager != nil {
		previous := m.historyManager.LatestAlertForAlert(updated)
		if previous != nil &&
			previous.OperationalRecord != nil &&
			previous.OperationalRecord.ResolvedAt != nil &&
			(previous.OperationalRecord.ResolvedAt.After(time.Now().Add(-recentlyResolvedRetention)) ||
				(!previous.StartTime.IsZero() && previous.StartTime.Equal(updated.StartTime))) {
			if !previous.StartTime.IsZero() {
				updated.StartTime = previous.StartTime
			}
			mergeOperationalRecurrence(updated, previous, updated.LastSeen)
		}
	}

	if record, ok := m.getAckRecordNoLock(updated, alertID); ok && record.acknowledged {
		updated.Acknowledged = true
		updated.AckUser = record.user
		t := record.time
		updated.AckTime = &t
	}
	return alertStatePreservationDiagnostic{}
}

func (m *Manager) removeActiveAlertNoLock(alertID string) {
	publicID := alertID
	var currentAlert *Alert
	key, exists := m.resolveActiveAlertKeyNoLock(alertID)
	if !exists {
		key, exists = m.resolveActiveAlertKeyByCanonicalStateNoLock(alertID)
	}
	if alert, ok := m.getActiveAlertNoLock(alertID); exists && ok && alert != nil {
		currentAlert = alert
		backfillCanonicalIdentity(alert)
		publicID = effectiveAlertID(alert, alertID)
		m.historyManager.UpdateAlertLastSeenForAlert(alert, alert.LastSeen)
		m.unregisterActiveAlertAliasNoLock(key, alert)
	}
	if exists {
		delete(m.activeAlerts, key)
		delete(m.unifiedIncidentRecoveries, key)
		if currentAlert != nil {
			trackingKey := canonicalTrackingKeyForAlert(currentAlert)
			delete(m.unifiedIncidentRecoveries, trackingKey)
			delete(m.restoredBackupNotifications, trackingKey)
			m.closeFiringWaitNoLock(trackingKey)
		}
		m.removeActiveRecoveryAlert(currentAlert, key)
	}

	// Preserve acknowledgement state so quick alert rebuilds keep user intent.
	if exists {
		m.markAckInactiveNoLock(currentAlert, publicID, time.Now())
	}
}

// clearOnlineConnectivityAlert clears pending offline confirmation/intent
// tracking and resolves any open connectivity alert when an agent or Docker
// host reports online again.
func (m *Manager) clearOnlineConnectivityAlert(resourceID, saveReason string) {
	alertID := canonicalConnectivityStateID(resourceID)

	m.mu.Lock()
	exists := m.hasActiveAlertNoLock(alertID)
	// The resource was observed online: a healthy observation ends any
	// in-flight offline confirmation run and pending intent grace.
	m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: resourceID, Key: canonicalConnectivitySpecID(resourceID), Matched: false, ObservedAt: m.policyNow()}, reducer.DiscreteRule{})
	intentChanged := m.clearIntentPendingNoLock(alertID)
	m.mu.Unlock()

	if exists {
		m.clearAlert(alertID)
	} else if intentChanged {
		m.saveActiveAlertsAsync(saveReason)
	}
}

// clearResourceOfflineAlert removes an offline alert when a poll-driven resource
// stays healthy for enough consecutive polls to confirm recovery. The
// reducer core owns the recovery gate.
func (m *Manager) clearResourceOfflineAlert(resourceID, resourceName, host, resourceKind string, requiredRecoveryCount int) {
	alertID := canonicalConnectivityStateID(resourceID)
	specKey := canonicalConnectivitySpecID(resourceID)

	var diagnostic discreteRecoveryDiagnostic
	intentChanged := false
	m.mu.Lock()
	defer func() {
		m.mu.Unlock()
		if intentChanged && diagnostic.outcome != discreteRecoveryConfirmed {
			m.saveActiveAlertsAsync("offline intent cleared")
		}
		diagnostic.emit(resourceKind, resourceName, host, requiredRecoveryCount)
	}()

	intentChanged = m.clearIntentPendingNoLock(alertID)
	diagnostic = m.resolveDiscreteRecoveryNoLock(resourceID, specKey, alertID, requiredRecoveryCount)
}

type discreteRecoveryOutcome uint8

const (
	discreteRecoveryNoAlert discreteRecoveryOutcome = iota
	discreteRecoveryPending
	discreteRecoveryConfirmed
)

type discreteRecoveryDiagnostic struct {
	outcome  discreteRecoveryOutcome
	downtime time.Duration
}

// emit runs outside the shared alert lock. A stalled log sink must not make
// an observation for one resource hold up alert processing for other resources.
func (d discreteRecoveryDiagnostic) emit(resourceKind, resourceName, host string, requiredRecoveryCount int) {
	switch d.outcome {
	case discreteRecoveryPending:
		log.Debug().
			Str(strings.ToLower(resourceKind), resourceName).
			Int("required", requiredRecoveryCount).
			Msg(resourceKind + " appears back online, waiting for recovery confirmation")
	case discreteRecoveryConfirmed:
		log.Info().
			Str(strings.ToLower(resourceKind), resourceName).
			Str("host", host).
			Dur("downtime", d.downtime).
			Msg(resourceKind + " instance is back online")
	}
}

// resolveDiscreteRecoveryNoLock feeds one healthy observation for a
// poll-driven discrete condition to the reducer core and resolves the
// active alert once the core's recovery gate confirms. Caller holds m.mu
// and emits the returned diagnostic only after releasing it.
func (m *Manager) resolveDiscreteRecoveryNoLock(resourceID, specKey, alertID string, requiredRecoveryCount int) discreteRecoveryDiagnostic {
	// An existing alert the core does not know about means it was firing:
	// adopt it before the healthy observation, exactly as the old engine
	// treated any active alert as previously firing.
	if adopted, adoptedExists := m.getActiveAlertNoLock(alertID); adoptedExists {
		m.ensureReducerIncidentSeededNoLock(resourceID, specKey, adopted)
	}

	events := m.core.ApplyDiscrete(reducer.DiscreteSignal{
		ResourceID: resourceID,
		Key:        specKey,
		Matched:    false,
		ObservedAt: time.Now(),
	}, reducer.DiscreteRule{RecoveryConfirmations: requiredRecoveryCount})

	alert, exists := m.getActiveAlertNoLock(alertID)
	if !exists {
		return discreteRecoveryDiagnostic{}
	}

	resolved := false
	for _, event := range events {
		if event.Type == reducer.EventResolved {
			resolved = true
			break
		}
	}
	if !resolved {
		// Self-heal in the authoritative direction: an alert with no core
		// incident resolves immediately rather than sticking.
		if _, hasIncident := m.core.Incident(resourceID, specKey); hasIncident {
			return discreteRecoveryDiagnostic{outcome: discreteRecoveryPending}
		}
	}

	m.resolveActiveAlertNoLock(alertID)

	return discreteRecoveryDiagnostic{outcome: discreteRecoveryConfirmed, downtime: time.Since(alert.StartTime)}
}

// ClearAlert removes an alert from active alerts while keeping it in history.
func (m *Manager) ClearAlert(alertID string) bool {
	m.mu.Lock()
	alert, exists := m.getActiveAlertNoLock(alertID)
	if !exists || alert == nil {
		m.mu.Unlock()
		return false
	}
	trackingKey := canonicalTrackingKeyForAlert(alert)

	publicID, cleared := m.resolveActiveAlertNoLock(alertID)
	for _, key := range [...]string{alertID, trackingKey} {
		if key == "" {
			continue
		}
		delete(m.recentAlerts, key)
		delete(m.suppressedUntil, key)
		delete(m.flappingActive, key)
		delete(m.flappingHistory, key)
		delete(m.alertRateLimit, key)
	}
	m.mu.Unlock()

	// The operator's clear is settled. A slow diagnostic sink must not
	// prevent unrelated alerts from being evaluated or read.
	if cleared {
		logClearedAlert(publicID)
	}
	return true
}

// Keep the identity of each resolved occurrence while holding the alert lock,
// but let a slow diagnostic sink block only the caller, not other resources.
type alertClearDiagnostics []string

func (d *alertClearDiagnostics) resolveNoLock(m *Manager, alertID string) {
	if publicID, cleared := m.resolveActiveAlertNoLock(alertID); cleared {
		*d = append(*d, publicID)
	}
}

func (d alertClearDiagnostics) emit() {
	for _, publicID := range d {
		logClearedAlert(publicID)
	}
}

// resolveActiveAlertNoLock performs the existing resolution under the caller's
// m.mu ownership, returning the public ID for callers that log after unlocking.
func (m *Manager) resolveActiveAlertNoLock(alertID string) (string, bool) {
	alert, exists := m.getActiveAlertNoLock(alertID)
	if !exists {
		return "", false
	}
	publicID := effectiveAlertID(alert, alertID)

	m.mirrorForgetAlertNoLock(alert)
	m.removeActiveAlertNoLock(alertID)
	resolvedAlert := m.newResolvedAlert(alert, time.Now(), nil)

	m.addRecentlyResolvedUnlocked(resolvedAlert)

	m.safeCallResolvedAlertCallback(resolvedAlert, publicID, true)
	m.saveActiveAlertsAsync("alert-resolved")
	return publicID, true
}

func logClearedAlert(publicID string) {
	log.Info().
		Str("alertID", publicID).
		Msg("Alert cleared")
}

type policyAlertClear struct {
	stateID  string
	label    string
	publicID string
	cleared  bool
}

// clearAlertsDisabledByPolicy closes the existing batch under the shared lock,
// then emits its diagnostics from captured values so polling unrelated resources
// and reading alert state do not wait on the log sink.
func (m *Manager) clearAlertsDisabledByPolicy(clears []policyAlertClear, resourceType, resourceName, reason string, level zerolog.Level) {
	m.mu.Lock()
	for i := range clears {
		clears[i].publicID, clears[i].cleared = m.resolveActiveAlertNoLock(clears[i].stateID)
	}
	m.mu.Unlock()

	for _, clear := range clears {
		if clear.cleared {
			logClearedAlert(clear.publicID)
			log.WithLevel(level).
				Str("alertID", clear.stateID).
				Str(resourceType, resourceName).
				Msg("Cleared " + clear.label + " alert - " + reason)
		}
	}
}
