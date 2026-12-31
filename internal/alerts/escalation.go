package alerts

import (
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/logging"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationaltrust"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// escalationChecker runs periodically to check for alerts that need escalation and cleanup
func (m *Manager) escalationChecker() {
	ticker := time.NewTicker(1 * time.Minute)
	cleanupTicker := time.NewTicker(10 * time.Minute) // Run cleanup every 10 minutes
	defer ticker.Stop()
	defer cleanupTicker.Stop()

	for {
		select {
		case <-ticker.C:
			m.checkEscalations()
		case <-cleanupTicker.C:
			m.Cleanup(24 * time.Hour) // Clean up acknowledged alerts older than 24 hours
		case <-m.escalationStop:
			return
		}
	}
}

type escalationDiagnostic struct {
	alertID     string
	trackingKey string
	level       int
	notify      string
	repeatEvery int
	repeat      bool
}

// checkEscalations checks all active alerts for escalation.
func (m *Manager) checkEscalations() {
	m.expireOperationalSuppressions()
	m.sendHeldNotifications()
	for _, diagnostic := range m.applyEscalations() {
		event := log.Info().
			Str("alertID", diagnostic.alertID).
			Str("trackingKey", diagnostic.trackingKey).
			Int("level", diagnostic.level)
		if diagnostic.repeat {
			event.Int("repeatEveryMinutes", diagnostic.repeatEvery).Msg("Critical alert escalation repeated")
		} else {
			event.Str("notify", diagnostic.notify).Msg("Alert escalated")
		}
	}
}

func (m *Manager) applyEscalations() []escalationDiagnostic {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.policyNow()
	// Respect global alert and activation controls before escalating.
	// Escalations should never bypass a user disabling alerts.
	if !m.config.Enabled || m.config.ActivationState != ActivationActive || !m.config.Schedule.Escalation.Enabled {
		for _, alert := range m.activeAlerts {
			if alert != nil {
				alert.EscalationFrom = now
			}
		}
		return nil
	}

	// Keep lifecycle records and callback admission with the state update.
	// The routine diagnostics need only scalar values and must not hold
	// the alert lock or delay admission for other alerts in this scan.
	var diagnostics []escalationDiagnostic
	info := logging.IsLevelEnabled(zerolog.InfoLevel)
	escalated := false
	for _, alert := range m.activeAlerts {
		if alert == nil {
			continue
		}
		// Pause escalation while delivery for this alert is suppressed or its
		// initial notification is still held back, so levels never fire through
		// a hold or arrive overdue when it ends.
		if m.escalationSuppressedNoLock(alert, now) {
			alert.EscalationFrom = now
			continue
		}

		// Check each escalation level
		// The levels count from the first notification or the end of the last
		// wait, so time that nobody was meant to be told about does not make
		// every level overdue at once.
		escalationBaseline := alert.StartTime
		if alert.EscalationFrom.After(escalationBaseline) {
			escalationBaseline = alert.EscalationFrom
		}
		if transition := alert.LatestTransition; transition != nil &&
			transition.Cause == operationaltrust.TransitionSuppressionExpired &&
			transition.At.After(escalationBaseline) {
			// Snoozed escalation levels are deliberately skipped, not replayed in
			// a burst. After resume, the remaining escalation schedule starts
			// from the explicit resume transition while incident age is preserved.
			escalationBaseline = transition.At
		}
		if alert.LastEscalation == 0 && m.config.Schedule.QuietHours.Enabled {
			if replayAt := alert.QuietHoursReplayAfter(escalationBaseline); replayAt != nil && !replayAt.After(now) {
				escalationBaseline = *replayAt
			}
		}
		for i, level := range m.config.Schedule.Escalation.Levels {
			// Skip if we've already escalated to this level
			if alert.LastEscalation >= i+1 {
				continue
			}

			// Check if it's time to escalate
			escalateTime := escalationBaseline.Add(time.Duration(level.After) * time.Minute)
			if now.After(escalateTime) {
				// Update alert escalation state
				alert.LastEscalation = i + 1
				alert.EscalationTimes = append(alert.EscalationTimes, now)
				if alert.CriticalNotice == criticalNoticeSent && NormalizeAlertLevel(alert.Level) != AlertLevelCritical {
					// Like a reminder, it tells people that the alert eased.
					alert.CriticalNotice = criticalNoticeEased
				}
				escalated = true

				if info {
					diagnostics = append(diagnostics, escalationDiagnostic{
						alertID: alert.ID, trackingKey: canonicalTrackingKeyForAlert(alert),
						level: i + 1, notify: level.Notify,
					})
				}

				// Trigger escalation callback
				m.safeCallEscalateCallback(alert, i+1)
			}
		}

		escalation := m.config.Schedule.Escalation
		if !escalation.RepeatCritical || NormalizeAlertLevel(alert.Level) != AlertLevelCritical || len(escalation.Levels) == 0 || alert.LastEscalation < len(escalation.Levels) {
			continue
		}
		repeatEvery := time.Duration(escalation.RepeatEvery) * time.Minute
		if repeatEvery <= 0 {
			continue
		}
		repeatBaseline := escalationBaseline
		if count := len(alert.EscalationTimes); count > 0 {
			if last := alert.EscalationTimes[count-1]; last.After(repeatBaseline) {
				repeatBaseline = last
			}
		} else {
			lastLevel := escalation.Levels[len(escalation.Levels)-1]
			if fallback := alert.StartTime.Add(time.Duration(lastLevel.After) * time.Minute); fallback.After(repeatBaseline) {
				repeatBaseline = fallback
			}
		}
		if !now.After(repeatBaseline.Add(repeatEvery)) {
			continue
		}

		alert.EscalationTimes = append(alert.EscalationTimes, now)
		escalated = true
		if info {
			diagnostics = append(diagnostics, escalationDiagnostic{
				alertID: alert.ID, trackingKey: canonicalTrackingKeyForAlert(alert),
				level: len(escalation.Levels), repeatEvery: escalation.RepeatEvery, repeat: true,
			})
		}
		m.safeCallEscalationRepeatCallback(alert, len(escalation.Levels))
	}
	if escalated {
		m.saveActiveAlertsAsync("alert escalation")
	}
	return diagnostics
}

// escalationSuppressedNoLock reports whether escalation and critical repeats
// must pause for alert. Caller MUST hold m.mu.
func (m *Manager) escalationSuppressedNoLock(alert *Alert, now time.Time) bool {
	if alert == nil || alert.Acknowledged || isMonitorOnlyAlert(alert) || isSupportedInfrastructureSymptom(alert) ||
		m.answeredByRequestNoLock(alert) || m.awaitsBackupRevalidationNoLock(alert) ||
		(alert.NotificationHeld && alert.LastNotified == nil) {
		return true
	}
	if _, snoozed := alertSnoozeUntil(alert, now); snoozed || m.suppressionWindowActiveNoLock(canonicalTrackingKeyForAlert(alert), now) {
		return true
	}
	if suppressed, _ := m.shouldSuppressForQuietHoursAtNoLock(alert, now, nil); suppressed {
		return true
	}
	suppressed, _ := m.operatorSuppressionForAlertNoLock(alert, now.UTC())
	return suppressed
}

// PrepareEscalationNotification revalidates an asynchronously dispatched
// escalation against the current policy and occurrence. The callback snapshot
// is not authority to send after recovery, acknowledgement or a policy edit.
// This does not recall a notification already handed to a destination.
func (m *Manager) PrepareEscalationNotification(snapshot *Alert, level int) (*Alert, EscalationLevel, bool) {
	if m == nil || snapshot == nil {
		return nil, EscalationLevel{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	escalation := m.config.Schedule.Escalation
	if !m.config.Enabled || m.config.ActivationState != ActivationActive || !escalation.Enabled || level <= 0 || level > len(escalation.Levels) {
		return nil, EscalationLevel{}, false
	}
	active, ok := m.getActiveAlertNoLock(snapshot.ID)
	if !ok || active == nil || !active.StartTime.Equal(snapshot.StartTime) || m.escalationSuppressedNoLock(active, m.policyNow()) {
		return nil, EscalationLevel{}, false
	}
	if snapshot.Reminder && (!escalation.RepeatCritical || escalation.RepeatEvery <= 0 || NormalizeAlertLevel(active.Level) != AlertLevelCritical || level != len(escalation.Levels)) {
		return nil, EscalationLevel{}, false
	}
	target := escalation.Levels[level-1]
	target.DestinationIDs = append([]string(nil), target.DestinationIDs...)
	out := cloneAlertForOutput(active)
	out.Reminder = snapshot.Reminder
	return out, target, true
}
