package alerts

import (
	"sort"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/eventlog"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

const (
	// MetadataQuietHoursSuppressed marks notifications that were held by alert
	// quiet-hours policy and must be replayed by the notification queue.
	MetadataQuietHoursSuppressed = "quietHoursSuppressed"
	// MetadataQuietHoursSuppressionReason records the quiet-hours rule that
	// deferred notification delivery.
	MetadataQuietHoursSuppressionReason = "quietHoursSuppressionReason"
	// MetadataQuietHoursReplayAt stores the earliest RFC3339 UTC time that the
	// notification queue may retry delivery.
	MetadataQuietHoursReplayAt = "quietHoursReplayAt"
)

const (
	AlertDeliveryStatusWouldSend  = "would_send"
	AlertDeliveryStatusDeferred   = "deferred"
	AlertDeliveryStatusSuppressed = "suppressed"

	AlertDeliveryReasonReady                 = "ready"
	AlertDeliveryReasonAcknowledged          = "acknowledged"
	AlertDeliveryReasonSnoozed               = "snoozed"
	AlertDeliveryReasonNotificationsDisabled = "notifications_disabled"
	AlertDeliveryReasonNotificationsInactive = "notifications_inactive"
	AlertDeliveryReasonSuppressionWindow     = "suppression_window"
	AlertDeliveryReasonFlapping              = "flapping"
	AlertDeliveryReasonRateLimited           = "rate_limited"
	AlertDeliveryReasonCooldown              = "cooldown"
	AlertDeliveryReasonQuietHours            = "quiet_hours"
	AlertDeliveryReasonMonitorOnly           = "monitor_only"
	AlertDeliveryReasonCorrelatedPrimary     = "correlated_primary"
	AlertDeliveryReasonAlreadyRequested      = "already_requested"
)

// AlertDeliveryDiagnosis is a read-only projection of the alert manager's
// current delivery policy for one active alert. It is intentionally
// non-mutating: it does not dispatch callbacks or advance flapping/rate-limit
// counters.
type AlertDeliveryDiagnosis struct {
	AlertIdentifier         string     `json:"alertIdentifier"`
	AlertID                 string     `json:"alertId"`
	TrackingKey             string     `json:"trackingKey"`
	Status                  string     `json:"status"`
	Reason                  string     `json:"reason"`
	Message                 string     `json:"message"`
	AlertType               string     `json:"alertType"`
	Level                   AlertLevel `json:"level"`
	ResourceID              string     `json:"resourceId,omitempty"`
	ResourceName            string     `json:"resourceName,omitempty"`
	Node                    string     `json:"node,omitempty"`
	NotificationsEnabled    bool       `json:"notificationsEnabled"`
	ActivationState         string     `json:"activationState"`
	CooldownMinutes         int        `json:"cooldownMinutes"`
	MaxAlertsHour           int        `json:"maxAlertsHour"`
	RecentAlertsInHour      int        `json:"recentAlertsInHour"`
	FlappingActive          bool       `json:"flappingActive"`
	FlappingHistoryInWindow int        `json:"flappingHistoryInWindow"`
	FlappingThreshold       int        `json:"flappingThreshold"`
	FlappingWindowSeconds   int        `json:"flappingWindowSeconds"`
	LastNotified            *time.Time `json:"lastNotified,omitempty"`
	NextEligibleAt          *time.Time `json:"nextEligibleAt,omitempty"`
	QuietHoursReplayAt      *time.Time `json:"quietHoursReplayAt,omitempty"`
	SuppressedUntil         *time.Time `json:"suppressedUntil,omitempty"`
}

func (m *Manager) suppressionWindowActiveNoLock(trackingKey string, now time.Time) bool {
	return now.Before(m.suppressedUntil[trackingKey]) && (!m.flappingActive[trackingKey] || m.config.FlappingEnabled)
}

func (m *Manager) checkSuppressionCooldownNoLock(trackingKey string, now time.Time) bool {
	if now.Before(m.suppressedUntil[trackingKey]) {
		return true
	}
	m.expireSuppressionNoLock(trackingKey, now)
	return false
}

// checkFlappingLocked detects alert flapping and returns whether the alert
// should be suppressed and whether this call is the first transition into
// the flapping state for the current cooldown window. justTransitioned is
// the signal callers use to fire a one-shot postmortem hook on first
// detection -- it is true only on the call that flips
// flappingActive[trackingKey] from false to true.
//
// It modifies flappingHistory, flappingActive, and suppressedUntil maps.
// IMPORTANT: Caller MUST hold m.mu before calling this function. The
// transition signal is returned so the caller can dispatch the
// flapping-detected callback OUTSIDE the lock (typically via a goroutine).
func (m *Manager) checkFlappingLocked(trackingKey string) (suppress bool, justTransitioned bool) {
	if !m.config.FlappingEnabled {
		return false, false
	}

	now := m.policyNow()
	windowDuration := time.Duration(m.config.FlappingWindowSeconds) * time.Second

	// Honour an active cooldown before anything else so suppression holds for
	// FlappingCooldownMinutes even after the sliding-window count dips.
	if m.checkSuppressionCooldownNoLock(trackingKey, now) {
		return true, false
	}

	// Record this state change. dispatchAlert reaches here once per firing of
	// an alert (checkFlappingForDispatchLocked), not once per dispatch.
	m.flappingHistory[trackingKey] = append(m.flappingHistory[trackingKey], now)

	// Remove state changes outside the window
	history := m.flappingHistory[trackingKey]
	validHistory := []time.Time{}
	for _, t := range history {
		if now.Sub(t) <= windowDuration {
			validHistory = append(validHistory, t)
		}
	}
	// Keep enough observations to reach the configured threshold. A fixed
	// ten-entry cap silently disabled flapping suppression for accepted
	// thresholds above ten. Retain the old diagnostic allowance for smaller
	// thresholds, while still bounding history by configuration rather than
	// the number of dispatch attempts.
	maxFlappingHistory := max(10, m.config.FlappingThreshold)
	if len(validHistory) > maxFlappingHistory {
		validHistory = validHistory[len(validHistory)-maxFlappingHistory:]
	}
	m.flappingHistory[trackingKey] = validHistory

	// Check if we've exceeded the threshold
	if len(validHistory) >= m.config.FlappingThreshold {
		// Mark as flapping
		if !m.flappingActive[trackingKey] {
			m.flappingActive[trackingKey] = true

			// Set cooldown period
			cooldownDuration := time.Duration(m.config.FlappingCooldownMinutes) * time.Minute
			m.suppressedUntil[trackingKey] = now.Add(cooldownDuration)

			// Record suppression metric
			if recordAlertSuppressed != nil {
				recordAlertSuppressed("flapping")
			}
			return true, true
		}
		return true, false
	}

	return false, false
}

// checkFlappingForDispatchLocked is the flapping check for one dispatch of an
// alert. Flapping is an alert that keeps firing and clearing, so what it counts
// is firings: the first dispatch of each firing records one state change
// (checkFlappingLocked), and every later dispatch of that same firing only asks
// whether a flapping hold is in force.
//
// An alert that fires once and stays active is dispatched many times: again on
// every poll while delivery is not turned on, because nothing was delivered,
// and again for each reminder and escalation once it is. Counting those made a
// steady alert "flap" within five polls on an install whose delivery was still
// pending, which paused its notifications, cut it off from firing subscribers
// and raised a flapping finding for an alert that had changed state once.
//
// Caller MUST hold m.mu.
func (m *Manager) checkFlappingForDispatchLocked(trackingKey string, alert *Alert) (suppress bool, justTransitioned bool) {
	if !m.config.FlappingEnabled {
		return false, false
	}
	if alert != nil && alert.flappingCounted {
		return m.checkSuppressionCooldownNoLock(trackingKey, m.policyNow()), false
	}
	if alert != nil {
		alert.flappingCounted = true
		// Callers usually pass the active alert itself. When they pass a copy,
		// the active one must remember the count too.
		if active, exists := m.getActiveAlertNoLock(trackingKey); exists && active != nil {
			active.flappingCounted = true
		} else if alert.ID != "" {
			if active, exists := m.getActiveAlertNoLock(alert.ID); exists && active != nil {
				active.flappingCounted = true
			}
		}
	}
	return m.checkFlappingLocked(trackingKey)
}

// expireSuppressionNoLock retires a served suppression and its episode together.
// Cleanup must use the same reset as dispatch: deleting only the deadline leaves
// a latched flapping episode that can suppress delivery without ever rearming a
// cooldown or notifying the flapping callback. Caller MUST hold m.mu.
func (m *Manager) expireSuppressionNoLock(trackingKey string, now time.Time) bool {
	until, exists := m.suppressedUntil[trackingKey]
	if !exists || now.Before(until) {
		return false
	}
	delete(m.suppressedUntil, trackingKey)
	delete(m.flappingActive, trackingKey)
	delete(m.flappingHistory, trackingKey)
	if active, ok := m.getActiveAlertNoLock(trackingKey); ok {
		active.FlappingUntil = time.Time{}
	}
	return true
}

const alertDeliveryReasonBackupRevalidation = "awaiting_backup_evaluation"

// Caller holds mu. The occurrence check prevents a deferred startup snapshot
// from suppressing a later alert that happens to reuse the same identity.
func (m *Manager) awaitsBackupRevalidationNoLock(alert *Alert) bool {
	if alert == nil || alert.Type != "backup-age" {
		return false
	}
	startedAt, pending := m.restoredBackupNotifications[canonicalTrackingKeyForAlert(alert)]
	return pending && startedAt.Equal(alert.StartTime)
}

// A valid, matched canonical evaluation releases the startup delivery hold.
// Recovery/removal retires the hold through the active lifecycle owner instead.
func (m *Manager) revalidateBackupNotificationNoLock(alert *Alert) bool {
	if !m.awaitsBackupRevalidationNoLock(alert) {
		return false
	}
	delete(m.restoredBackupNotifications, canonicalTrackingKeyForAlert(alert))
	return true
}

// dispatchAlertLocked decides what one alert dispatch reaches. The per-alert
// rules come first and hold the alert back from everyone. Past them, firing
// subscribers always hear the alert, and delivery callbacks hear it only when
// alert delivery is turned on. The return value reports delivery alone.
// The caller holds m.mu and emits diagnostics after releasing it.
func (m *Manager) dispatchAlertLocked(alert *Alert, async bool, diagnostics *notificationPolicyDiagnostics) bool {
	callbacks := m.getAlertCallbacks()
	firingCallbacks := m.getAlertFiringCallbacks()
	if (len(callbacks) == 0 && len(firingCallbacks) == 0) || alert == nil {
		return false
	}
	if m.awaitsBackupRevalidationNoLock(alert) {
		m.recordAlertEventWithDiagnostics(eventlog.TypeNotificationSuppressed, alert, "",
			alertDeliveryReasonBackupRevalidation,
			"Restored backup alert is awaiting a successful backup evaluation.", nil, diagnostics)
		return false
	}

	// Don't dispatch notifications for acknowledged alerts
	if alert.Acknowledged {
		diagnostics.add("Alert notification suppressed - already acknowledged", log.Debug().
			Str("alertID", alert.ID).
			Str("ackUser", alert.AckUser))
		m.recordAlertEventWithDiagnostics(eventlog.TypeNotificationSuppressed, alert, "",
			AlertDeliveryReasonAcknowledged, "Notification suppressed: alert is acknowledged.", nil, diagnostics)
		return false
	}
	if until, snoozed := alertSnoozeUntil(alert, m.policyNow()); snoozed {
		m.holdNotificationNoLock(canonicalTrackingKeyForAlert(alert))
		details := map[string]string(nil)
		if until != nil {
			details = map[string]string{"until": until.Format(time.RFC3339Nano)}
		}
		m.recordAlertEventWithDiagnostics(eventlog.TypeNotificationSuppressed, alert, "",
			AlertDeliveryReasonSnoozed, "Notification suppressed: alert is snoozed.",
			details, diagnostics)
		return false
	}
	if isSupportedInfrastructureSymptom(alert) {
		m.recordAlertEventWithDiagnostics(eventlog.TypeNotificationSuppressed, alert, "",
			AlertDeliveryReasonCorrelatedPrimary,
			"Notification suppressed: a supported primary infrastructure alert owns delivery for this incident group.",
			map[string]string{"primaryAlertId": alert.Correlation.PrimaryAlertID}, diagnostics)
		return false
	}
	// Resource monitoring policy is a terminal suppression, unlike quiet hours.
	// An alert already active when the policy changes must not be queued for
	// replay or reach a callback before reconciliation clears it. Maintenance is
	// temporary, so keep NotificationHeld for sendHeldNotifications once it ends.
	if suppressed, reason := m.operatorSuppressionForAlertNoLock(alert, m.policyNow().UTC()); suppressed {
		clearQuietHoursNotificationReplay(alert)
		if reason == "operator_maintenance" {
			m.holdNotificationNoLock(canonicalTrackingKeyForAlert(alert))
		}
		m.recordAlertEventWithDiagnostics(eventlog.TypeNotificationSuppressed, alert, "", reason,
			"Notification suppressed by resource monitoring policy.", nil, diagnostics)
		return false
	}
	if isMonitorOnlyAlert(alert) {
		clearQuietHoursNotificationReplay(alert)
		m.recordAlertEventWithDiagnostics(eventlog.TypeNotificationSuppressed, alert, "",
			AlertDeliveryReasonMonitorOnly, "Notification suppressed: alert is monitor-only.", nil, diagnostics)
		return false
	}
	if m.answeredByRequestNoLock(alert) {
		m.recordAlertEventWithDiagnostics(eventlog.TypeNotificationSuppressed, alert, "",
			AlertDeliveryReasonAlreadyRequested, "Notification suppressed: an alert somebody asked for already said this.", nil, diagnostics)
		return false
	}

	trackingKey := canonicalTrackingKeyForAlert(alert)

	// Check for flapping (caller must hold m.mu). Only the first dispatch of
	// a firing counts as a state change. When this call is the
	// first transition into the flapping state for the current cooldown
	// window, fire the flapping-detected callback so a postmortem patrol
	// can be triggered. The callback runs in its own goroutine because
	// the caller of dispatchAlertLocked holds m.mu and the callback is allowed
	// to take its own locks or re-enter the alerts package.
	suppress, justTransitioned := m.checkFlappingForDispatchLocked(trackingKey, alert)
	if justTransitioned {
		diagnostics.add("Flapping detected - suppressing alert", log.Warn().
			Str("trackingKey", trackingKey).
			Int("stateChanges", len(m.flappingHistory[trackingKey])).
			Int("threshold", m.config.FlappingThreshold).
			Int("windowSeconds", m.config.FlappingWindowSeconds))
		m.recordAlertEventWithDiagnostics(eventlog.TypeFlappingDetected, alert, "",
			AlertDeliveryReasonFlapping, "Alert entered flapping suppression.",
			map[string]string{"trackingKey": trackingKey}, diagnostics)
		cb := m.callbacks.flappingDetectedCallback()
		if cb != nil {
			alertCopy := cloneAlertForOutput(alert)
			m.dispatchCallback(true, func() {
				defer func() {
					if r := recover(); r != nil {
						log.Error().
							Interface("panic", r).
							Str("alertID", alertCopy.ID).
							Str("trackingKey", trackingKey).
							Msg("Panic in onFlappingDetected callback")
					}
				}()
				cb(alertCopy, trackingKey)
			})
		}
	}
	if suppress {
		m.holdNotificationNoLock(trackingKey)
		diagnostics.add("Alert suppressed due to flapping", log.Debug().
			Str("alertID", alert.ID).
			Str("trackingKey", trackingKey))
		m.recordAlertEventWithDiagnostics(eventlog.TypeNotificationSuppressed, alert, "",
			AlertDeliveryReasonFlapping, "This alert kept coming back. Check Alerts Overview.",
			map[string]string{"trackingKey": trackingKey}, diagnostics)
		return false
	}

	if len(callbacks) == 0 {
		m.dispatchAlertFiring(alert, firingCallbacks, async)
		return false
	}

	// Check activation state - only dispatch notifications if active. The
	// alert still fired, so firing subscribers hear it either way.
	if m.config.ActivationState != ActivationActive {
		diagnostics.add("Alert notification suppressed - not activated", log.Debug().
			Str("alertID", alert.ID).
			Str("activationState", string(m.config.ActivationState)))
		m.recordAlertEventWithDiagnostics(eventlog.TypeNotificationSuppressed, alert, "",
			AlertDeliveryReasonNotificationsInactive, "Notification suppressed: alert delivery is not turned on.",
			map[string]string{"activationState": string(m.config.ActivationState)}, diagnostics)
		m.dispatchAlertFiring(alert, firingCallbacks, async)
		return false
	}

	if suppressed, reason := m.shouldSuppressNotificationWithDiagnostics(alert, diagnostics); suppressed {
		replayAt := m.quietHoursReplayAtWithDiagnostics(diagnostics)
		markQuietHoursNotificationReplay(alert, reason, replayAt)
		diagnostics.add("Alert notification deferred during quiet hours", log.Debug().
			Str("alertID", alert.ID).
			Str("type", alert.Type).
			Str("level", string(alert.Level)).
			Str("quietHoursRule", reason).
			Time("replayAt", replayAt))
		deferredReason := AlertDeliveryReasonQuietHours
		if reason != "" {
			deferredReason += ":" + reason
		}
		m.recordAlertEventWithDiagnostics(eventlog.TypeNotificationDeferred, alert, "",
			deferredReason, "Pulse checks whether the alert is still active when quiet hours end.",
			map[string]string{"replayAt": replayAt.UTC().Format(time.RFC3339)}, diagnostics)
	} else {
		clearQuietHoursNotificationReplay(alert)
	}

	// Refused producer admission must not advance LastNotified or claim a
	// dispatch. Stop owns every accepted callback, even before it is scheduled.
	if !m.beginCallback() {
		return false
	}
	m.dispatchAlertFiring(alert, firingCallbacks, async)

	reminder := alert.LastNotified != nil && m.shouldNotifyAfterCooldown(alert)
	notifiedAt := m.policyNow()
	backToCritical := m.recordAlertNotifiedNoLock(alert, notifiedAt, reminder)
	m.saveActiveAlertsAsync("alert-dispatch")
	m.recordAlertEventWithDiagnostics(eventlog.TypeNotificationDispatched, alert, "",
		AlertDeliveryReasonReady, "Notification dispatched to the delivery pipeline.", nil, diagnostics)

	alertCopy := cloneAlertForOutput(alert)
	alertCopy.Reminder, alertCopy.BackToCritical = reminder, backToCritical
	m.runAdmittedCallback(async, func() {
		callAlertSubscribers(alertCopy, callbacks, "Panic in onAlert callback")
	})
	return true
}

// dispatchAlertFiring tells firing subscribers about an alert that passed the
// per-alert rules. It keeps the caller's synchronous or asynchronous contract
// and is owned by Stop like every other callback.
func (m *Manager) dispatchAlertFiring(alert *Alert, callbacks []func(alert *Alert), async bool) {
	if len(callbacks) == 0 || alert == nil {
		return
	}
	alertCopy := cloneAlertForOutput(alert)
	m.dispatchCallback(async, func() {
		callAlertSubscribers(alertCopy, callbacks, "Panic in alert firing callback")
	})
}

// callAlertSubscribers owns the already-exported snapshot. Each subscriber may
// retain or mutate its copy, or panic, without changing what its peers receive.
// Keep the final snapshot for the last subscriber: no other consumer has seen
// it, and the ordinary single-subscriber path needs no additional clone.
func callAlertSubscribers(snapshot *Alert, callbacks []func(*Alert), panicMessage string) {
	alertID, alertType := snapshot.ID, snapshot.Type
	for index, callback := range callbacks {
		func() {
			defer func() {
				if r := recover(); r != nil {
					log.Error().
						Interface("panic", r).
						Str("alertID", alertID).
						Str("type", alertType).
						Msg(panicMessage)
				}
			}()
			owned := snapshot
			if index < len(callbacks)-1 {
				owned = snapshot.Clone()
			}
			callback(owned)
		}()
	}
}

func (m *Manager) holdNotificationNoLock(trackingKey string) {
	active, exists := m.getActiveAlertNoLock(trackingKey)
	if !exists {
		return
	}
	active.NotificationHeld = true
	// Only checkpoint a new pause or a new firing inside that pause. A
	// repeated poll must neither extend the deadline nor schedule a write.
	until := m.suppressedUntil[trackingKey]
	if m.flappingActive[trackingKey] && !until.Equal(active.FlappingUntil) {
		active.FlappingUntil = until
		m.setActiveRecoveryAlert(active, trackingKey)
		m.saveActiveAlertsAsync("flapping pause")
	}
}

// sendHeldNotifications announces alerts whose notification came due during a
// flapping pause, a snooze or over the hourly limit, once that hold has ended. Most
// alerts are dispatched only when they fire, so without this an outage that
// outlasts the hold would never be announced.
func (m *Manager) sendHeldNotifications() {
	var diagnostics notificationPolicyDiagnostics
	defer diagnostics.emit()
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.config.Enabled || m.config.ActivationState != ActivationActive || len(m.getAlertCallbacks()) == 0 {
		return
	}
	now := m.policyNow()
	for _, alert := range m.activeAlerts {
		if alert == nil || !alert.NotificationHeld || alert.Acknowledged || awaitsMetricReading(alert) {
			continue
		}
		if _, snoozed := alertSnoozeUntil(alert, now); snoozed || m.answeredByRequestNoLock(alert) ||
			m.awaitsBackupRevalidationNoLock(alert) || isSupportedInfrastructureSymptom(alert) {
			continue
		}
		if suppressed, reason := m.operatorSuppressionForAlertNoLock(alert, now.UTC()); suppressed {
			if reason != "operator_maintenance" {
				alert.NotificationHeld = false
			}
			continue
		}
		if isMonitorOnlyAlert(alert) {
			alert.NotificationHeld = false
			continue
		}
		trackingKey := canonicalTrackingKeyForAlert(alert)
		if m.suppressionWindowActiveNoLock(trackingKey, now) {
			continue
		}
		if !m.checkRateLimit(trackingKey) {
			continue
		}
		m.dispatchRateLimitedNoLock(trackingKey, alert, &diagnostics)
	}
}

// owedRiseNoLock tracks a severity transition across delivery holds (ack,
// snooze, flapping, maintenance, or paused delivery): a rise to critical stays
// owed until sent, and easing back to warning forgets the owed rise when an
// earlier notification already went out.
func (m *Manager) owedRiseNoLock(alert *Alert, trackingKey string, notifyCritical bool) {
	if alert == nil {
		return
	}
	if NormalizeAlertLevel(alert.Level) == AlertLevelCritical {
		if notifyCritical {
			m.holdNotificationNoLock(trackingKey)
		}
	} else if alert.LastNotified != nil {
		alert.NotificationHeld = false
	}
}

const (
	// maintenanceRecoveryMetadata marks a recovery that came during a
	// maintenance window. The delivery queue keeps it until the window ends.
	maintenanceRecoveryMetadata = "maintenanceRecovery"
	// maintenanceRecoverySettle is how long after the window the alert has to
	// come back. A window closes its alerts without looking at the problem, so
	// until every check has run again "resolved" may not be true.
	maintenanceRecoverySettle = recentlyResolvedRetention
	// quietFiringRestoreGrace is how long after a start a message from quiet
	// hours waits for a check to see the problem again. It may have ended while
	// Pulse was off. An alert that no check confirms or closes is sent after that.
	quietFiringRestoreGrace = 5 * time.Minute
)

// NotificationHold tells the queue when to check the alert again.
// Neither the deadline nor a change of state authorizes a send.
type NotificationHold struct {
	Held    bool
	CheckBy time.Time
	Changed <-chan struct{}
}

type firingWait struct {
	start   time.Time
	paused  bool
	until   time.Time
	changed chan struct{}
}

func firingPause(active *Alert, now time.Time) (time.Time, bool) {
	if active.Acknowledged {
		return time.Time{}, true
	}
	until, paused := alertSnoozeUntil(active, now)
	if !paused || until == nil {
		return time.Time{}, paused
	}
	return *until, true
}

func (m *Manager) closeFiringWaitNoLock(key string) {
	if wait, ok := m.firingWaits[key]; ok {
		delete(m.firingWaits, key)
		close(wait.changed)
	}
}

func (m *Manager) closeAllFiringWaitsNoLock() {
	for _, wait := range m.firingWaits {
		close(wait.changed)
	}
	m.firingWaits = nil
}

// A pause and the first reading after restart can both end early.
// Every destination shares the same signal for this occurrence.
func (m *Manager) waitForFiringNoLock(active *Alert, until time.Time, paused bool) NotificationHold {
	key := canonicalTrackingKeyForAlert(active)
	wait, ok := m.firingWaits[key]
	if !ok || !wait.start.Equal(active.StartTime) || wait.paused != paused || !wait.until.Equal(until) {
		m.closeFiringWaitNoLock(key)
		if m.firingWaits == nil {
			m.firingWaits = make(map[string]firingWait)
		}
		wait = firingWait{start: active.StartTime, paused: paused, until: until, changed: make(chan struct{})}
		m.firingWaits[key] = wait
	}
	return NotificationHold{Held: true, CheckBy: until, Changed: wait.changed}
}

// Active alerts can be updated in place. Compare against the state the
// queue saw. A routine reading during a snooze must leave the timer alone.
func (m *Manager) recheckFiringWaitNoLock(active *Alert) {
	if len(m.firingWaits) == 0 {
		return
	}
	key := canonicalTrackingKeyForAlert(active)
	wait, ok := m.firingWaits[key]
	if !ok {
		return
	}
	if wait.start.Equal(active.StartTime) {
		if wait.paused {
			if until, paused := firingPause(active, m.policyNow()); paused && until.Equal(wait.until) {
				return
			}
		} else if active.LastSeen.Before(m.unifiedIncidentTrackingSince) {
			return
		}
	}
	m.closeFiringWaitNoLock(key)
}

// HoldNotification reports whether a queued message about an alert has to wait
// for now, whatever the schedule says. The delivery queue asks before every
// first attempt, without holding any of its own locks.
//
// A firing waits while its alert is acknowledged, snoozed or in maintenance, and
// a warning also waits when the critical message that replaces it is owed. One
// from quiet hours waits after a start until a check sees the problem again. A
// recovery from a maintenance window waits until the window is over and the
// alert has had time to come back.
func (m *Manager) HoldNotification(alert *Alert, resolved bool) NotificationHold {
	if m == nil || alert == nil {
		return NotificationHold{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.policyNow()
	active, open := m.getActiveAlertNoLock(alert.ID)
	if !open {
		// A guest that moved to another node keeps the ID its messages went out
		// under.
		for _, candidate := range m.activeAlerts {
			if candidate.isOccurrence(alert.ID, alert.StartTime) {
				active, open = candidate, true
				break
			}
		}
	}
	if !resolved {
		if !open || !active.StartTime.Equal(alert.StartTime) {
			return NotificationHold{}
		}
		if until, paused := firingPause(active, now); paused {
			return m.waitForFiringNoLock(active, until, true)
		}
		// A snooze can reach its deadline without an active alert update.
		m.recheckFiringWaitNoLock(active)
		if policy := m.operatorDecisionForAlertNoLock(active, now.UTC()); policy.Suppressed {
			return NotificationHold{Held: true, CheckBy: policy.EligibleAt}
		}
		if _, waited := alert.Metadata[MetadataQuietHoursReplayAt]; waited && active.LastSeen.Before(m.unifiedIncidentTrackingSince) {
			until := m.unifiedIncidentTrackingSince.Add(quietFiringRestoreGrace)
			if now.Before(until) {
				return m.waitForFiringNoLock(active, until, false)
			}
			m.closeFiringWaitNoLock(canonicalTrackingKeyForAlert(active))
		}
		return NotificationHold{Held: active.NotificationHeld && NormalizeAlertLevel(active.Level) == AlertLevelCritical && NormalizeAlertLevel(alert.Level) != AlertLevelCritical}
	}
	if held, _ := alert.Metadata[maintenanceRecoveryMetadata].(bool); !held {
		return NotificationHold{}
	}
	key := alert.ID + "\x00" + alert.StartTime.UTC().Format(time.RFC3339Nano)
	policy := m.operatorDecisionForAlertNoLock(alert, now.UTC())
	if open || policy.Suppressed || m.resourceOfflineNoLock(alert.ResourceID) {
		// Time spent in maintenance or without a working check cannot
		// confirm a recovery. Start over at the first eligible check.
		delete(m.maintenanceRecoveries, key)
		return NotificationHold{Held: true, CheckBy: policy.EligibleAt}
	}
	since, waiting := m.maintenanceRecoveries[key]
	if !waiting {
		if m.maintenanceRecoveries == nil {
			m.maintenanceRecoveries = make(map[string]time.Time)
		}
		since = now
		m.maintenanceRecoveries[key] = since
	}
	// The entry stays: every destination has its own copy of the recovery.
	if until := since.Add(maintenanceRecoverySettle); now.Before(until) {
		return NotificationHold{Held: true, CheckBy: until}
	}
	return NotificationHold{}
}

// resourceOfflineNoLock reports an open offline alert on the resource or on the
// machine it is part of ("agent:<id>" for "agent:<id>/disk:<label>"). Nothing
// can be said to have recovered there.
func (m *Manager) resourceOfflineNoLock(resourceID string) bool {
	for _, alert := range m.activeAlerts {
		if alert != nil && alert.ResourceID != "" && quietHoursCategoryForAlert(alert) == "offline" &&
			(alert.ResourceID == resourceID || strings.HasPrefix(resourceID, alert.ResourceID+"/")) {
			return true
		}
	}
	return false
}

// NotifyOpenAlerts sends what is still wrong when delivery is turned on: every
// open alert that nobody was told about, every critical one, and every one with
// a message that was still waiting when delivery was turned off. waiting names
// those and may be nil. Acknowledged alerts and warnings sent before a pause
// are not repeated.
func (m *Manager) NotifyOpenAlerts(waiting func(alertID string, start time.Time) bool) {
	m.mu.Lock()
	for _, alert := range m.activeAlerts {
		if alert == nil || alert.Acknowledged {
			continue
		}
		if alert.LastNotified == nil || NormalizeAlertLevel(alert.Level) == AlertLevelCritical ||
			(waiting != nil && waiting(exportedAlertID(alert, alert.ID), alert.StartTime)) {
			alert.NotificationHeld = true
		}
	}
	m.mu.Unlock()
	m.sendHeldNotifications()
}

// recordAlertNotifiedNoLock reports whether the dispatch says critical after a
// reminder that said less.
func (m *Manager) recordAlertNotifiedNoLock(alert *Alert, notifiedAt time.Time, reminder bool) (backToCritical bool) {
	if alert == nil {
		return false
	}

	notice := alert.CriticalNotice
	switch {
	case NormalizeAlertLevel(alert.Level) == AlertLevelCritical:
		backToCritical = notice == criticalNoticeEased
		notice = criticalNoticeSent
	case reminder && notice == criticalNoticeSent:
		notice = criticalNoticeEased
	}
	now := m.policyNow()
	applyNotified := func(target *Alert) {
		if target.LastNotified == nil {
			target.EscalationFrom = now
		}
		setAlertLastNotified(target, notifiedAt)
		target.NotificationHeld = false
		target.FlappingUntil = time.Time{}
		target.CriticalNotice = notice
	}
	applyNotified(alert)

	var active *Alert
	if trackingKey := canonicalTrackingKeyForAlert(alert); trackingKey != "" {
		active, _ = m.getActiveAlertNoLock(trackingKey)
	}
	if active == nil && alert.ID != "" {
		active, _ = m.getActiveAlertNoLock(alert.ID)
	}
	if active != nil && active != alert {
		applyNotified(active)
	}
	return backToCritical
}

const (
	criticalNoticeSent  = "sent"
	criticalNoticeEased = "eased"
)

func setAlertLastNotified(alert *Alert, notifiedAt time.Time) {
	if alert == nil {
		return
	}
	t := notifiedAt
	alert.LastNotified = &t
}

func isMonitorOnlyAlert(alert *Alert) bool {
	if alert == nil || alert.Metadata == nil {
		return false
	}

	if value, ok := alert.Metadata["monitorOnly"]; ok {
		switch v := value.(type) {
		case bool:
			return v
		case string:
			return strings.EqualFold(v, "true")
		}
	}
	return false
}

func isSupportedInfrastructureSymptom(alert *Alert) bool {
	return alert != nil &&
		alert.Correlation != nil &&
		alert.Correlation.Kind == AlertCorrelationKindInfrastructureIncident &&
		alert.Correlation.Role == AlertCorrelationRoleSupporting &&
		alert.Correlation.Inference == AlertCorrelationInferenceSupportedCause &&
		strings.TrimSpace(alert.Correlation.PrimaryAlertID) != ""
}

// quietHoursClock compares civil clock minutes, not date-constructed instants.
// time.Date chooses only one side of a repeated hour and normalizes missing
// minutes to a different hour, neither of which is the user's daily schedule.
type quietHoursClock struct {
	location *time.Location
	start    int
	end      int
	days     [7]bool
}

func (m *Manager) quietHoursClock(diagnostics *notificationPolicyDiagnostics) (quietHoursClock, bool) {
	quiet := m.config.Schedule.QuietHours
	if !quiet.Enabled {
		return quietHoursClock{}, false
	}
	loc := m.quietHoursLoc
	if loc == nil {
		var err error
		loc, err = time.LoadLocation(quiet.Timezone)
		if err != nil {
			diagnostics.add("failed to load timezone, using local time", log.Warn().Err(err).Str("timezone", quiet.Timezone))
			loc = time.Local
		}
		// Do not populate the cache here: public suppression helpers can call
		// this path while holding only a read lock. UpdateConfig owns the cache.
	}
	start, err := time.Parse("15:04", quiet.Start)
	if err != nil {
		diagnostics.add("failed to parse quiet hours start time", log.Warn().Err(err).Str("start", quiet.Start))
		return quietHoursClock{}, false
	}
	end, err := time.Parse("15:04", quiet.End)
	if err != nil {
		diagnostics.add("failed to parse quiet hours end time", log.Warn().Err(err).Str("end", quiet.End))
		return quietHoursClock{}, false
	}
	clock := quietHoursClock{location: loc, start: start.Hour()*60 + start.Minute(), end: end.Hour()*60 + end.Minute()}
	for i, day := range [...]string{"sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"} {
		clock.days[i] = quiet.Days[day]
	}
	return clock, true
}

func (clock quietHoursClock) contains(at time.Time) bool {
	local := at.In(clock.location)
	if !clock.days[local.Weekday()] {
		return false
	}
	minute := local.Hour()*60 + local.Minute()
	if clock.start > clock.end {
		return minute >= clock.start || minute <= clock.end
	}
	return minute >= clock.start && minute <= clock.end
}

// isInQuietHoursWithDiagnostics checks the selected local calendar day and includes the whole
// configured end minute, including both copies of it during a clock rollback.
func (m *Manager) isInQuietHoursWithDiagnostics(diagnostics *notificationPolicyDiagnostics) bool {
	clock, valid := m.quietHoursClock(diagnostics)
	return valid && clock.contains(m.policyNow())
}

func quietHoursCategoryForAlert(alert *Alert) string {
	if alert == nil {
		return ""
	}

	switch alert.Type {
	case "cpu", "memory", "disk", "diskRead", "diskWrite", "networkIn", "networkOut", "temperature", "notification-rehearsal",
		RequestedDiskAlertType, RequestedDiskForecastAlertType, RequestedCPUAlertType, RequestedMemoryAlertType, RequestedTemperatureAlertType:
		return "performance"
	case "queue-depth", "queue-total", "queue-deferred", "queue-hold", "message-age",
		"docker-container-health", "docker-container-restart-loop",
		"docker-container-oom-kill", "docker-container-memory-limit",
		"diskTemperature", "disk_temperature", "custom-sensor":
		return "performance"
	case "usage", "disk-health", "disk-wearout", "zfs-pool-state", "zfs-pool-errors", "zfs-device", "storage-incident", "backup-storage-incident", "backup-posture-incident",
		"raid", "storage-topology", "backup-age", "snapshot-age", ReplicationFailedAlertType:
		return "storage"
	case "resource-incident":
		if metadataStringValue(alert.Metadata, "incidentCategory") == unifiedresources.IncidentCategoryAvailability {
			return "offline"
		}
		return "performance"
	case "connectivity", "offline", "powered-off", "docker-host-offline", "docker-service-health", connectionDegradedAlertType,
		HostOfflineAlertType, ExternalProbeUnavailableAlertType, RequestedDownAlertType, RequestedAppAlertType:
		return "offline"
	}

	if strings.HasPrefix(alert.Type, "docker-container-") {
		if alert.Type == "docker-container-state" {
			return "offline"
		}
		return "performance"
	}
	if strings.HasPrefix(alert.Type, "quarantine-") || strings.HasPrefix(alert.Type, "anomaly-") {
		return "performance"
	}

	return ""
}

func (m *Manager) shouldSuppressNotificationWithDiagnostics(alert *Alert, diagnostics *notificationPolicyDiagnostics) (bool, string) {
	// Only quiet-hours matches are replayable. Operator policy is checked by
	// each caller before this helper, because it must drop rather than defer.
	return m.shouldSuppressForQuietHoursAtNoLock(alert, m.policyNow(), diagnostics)
}

func (m *Manager) shouldSuppressForQuietHoursAtNoLock(alert *Alert, now time.Time, diagnostics *notificationPolicyDiagnostics) (bool, string) {
	clock, valid := m.quietHoursClock(diagnostics)
	if !valid || !clock.contains(now) {
		return false, ""
	}
	return quietHoursSuppressionForAlert(alert, m.config.Schedule.QuietHours.Suppress)
}

func quietHoursSuppressionForAlert(alert *Alert, suppress QuietHoursSuppression) (bool, string) {
	if alert == nil {
		return false, ""
	}

	if NormalizeAlertLevel(alert.Level) != AlertLevelCritical {
		return true, "non-critical"
	}

	category := quietHoursCategoryForAlert(alert)
	switch category {
	case "performance":
		if suppress.Performance {
			return true, category
		}
	case "storage":
		if suppress.Storage {
			return true, category
		}
	case "offline":
		if suppress.Offline {
			return true, category
		}
	}

	return false, ""
}

func (m *Manager) quietHoursReplayAtWithDiagnostics(diagnostics *notificationPolicyDiagnostics) time.Time {
	now := m.policyNow()
	clock, valid := m.quietHoursClock(diagnostics)
	if !valid {
		return now.Add(time.Minute).UTC()
	}
	return clock.replayAtWithDiagnostics(now, diagnostics)
}

// QuietHoursNotificationPolicy returns an immutable snapshot of the current
// quiet-hours rule. The delivery owner obtains it before taking queue or
// per-alert delivery locks, so evaluation never calls back into this manager
// while cancellation is waiting for those locks. It does not mutate alert
// lifecycle, acknowledgement, metadata or destination selection.
func (m *Manager) QuietHoursNotificationPolicy() func(*Alert, time.Time) *time.Time {
	var diagnostics notificationPolicyDiagnostics
	m.mu.RLock()
	clock, valid := m.quietHoursClock(&diagnostics)
	suppress := m.config.Schedule.QuietHours.Suppress
	m.mu.RUnlock()
	diagnostics.emit()
	return func(alert *Alert, now time.Time) *time.Time {
		if !valid || !clock.contains(now) {
			return nil
		}
		if suppressed, _ := quietHoursSuppressionForAlert(alert, suppress); !suppressed {
			return nil
		}
		replayAt := clock.replayAt(now)
		return &replayAt
	}
}

func (clock quietHoursClock) replayAt(now time.Time) time.Time {
	return clock.replayAtWithDiagnostics(now, nil)
}

func (clock quietHoursClock) replayAtWithDiagnostics(now time.Time, diagnostics *notificationPolicyDiagnostics) time.Time {
	if !clock.contains(now) {
		return now.Add(time.Minute).UTC()
	}

	// A full-day window has no non-quiet clock minute. Preserve its existing
	// daily revalidation boundary. The queue must check policy again there,
	// not invent an end to a continuous schedule or attempt a provider send.
	if (clock.end-clock.start+24*60)%(24*60) == 24*60-1 {
		local := now.In(clock.location)
		endExclusive := time.Date(local.Year(), local.Month(), local.Day(), clock.end/60, clock.end%60, 0, 0, clock.location).Add(time.Minute)
		if clock.start > clock.end && local.Hour()*60+local.Minute() >= clock.start {
			endExclusive = endExclusive.AddDate(0, 0, 1)
		}
		if endExclusive.After(now) {
			return endExclusive.UTC()
		}
		return now.Add(time.Minute).UTC()
	}

	// Walk real minutes through the current window, rather than constructing
	// its end on a local date. This handles repeated ends, skipped ends, half-
	// hour DST transitions and a midnight leading into an unselected day. A
	// non-full-day window has an exit within three real days even when a
	// forward clock change skips its entire gap on the first day.
	candidate := now.Truncate(time.Minute).Add(time.Minute)
	limit := candidate.Add(72 * time.Hour)
	for candidate.Before(limit) {
		if !clock.contains(candidate) {
			return candidate.UTC()
		}
		candidate = candidate.Add(time.Minute)
	}
	diagnostics.add("could not find quiet-hours window end within three days", log.Warn())
	return now.Add(time.Minute).UTC()
}

// QuietHoursReplayAfter reads the dispatch's recorded hold, including older
// saved representations. A future timestamp is evidence of deferral. The
// current schedule still decides whether and when the hold applies.
func (alert *Alert) QuietHoursReplayAfter(now time.Time) *time.Time {
	if alert == nil || alert.Metadata == nil {
		return nil
	}
	raw, ok := alert.Metadata[MetadataQuietHoursReplayAt]
	if !ok {
		return nil
	}

	var parsed time.Time
	switch value := raw.(type) {
	case string:
		ts, err := time.Parse(time.RFC3339, strings.TrimSpace(value))
		if err != nil {
			return nil
		}
		parsed = ts
	case time.Time:
		parsed = value
	case float64:
		if value <= 0 {
			return nil
		}
		parsed = time.Unix(int64(value), 0)
	default:
		return nil
	}

	if !parsed.After(now) {
		return nil
	}
	parsed = parsed.UTC()
	return &parsed
}

func markQuietHoursNotificationReplay(alert *Alert, reason string, replayAt time.Time) {
	if alert == nil {
		return
	}
	if alert.Metadata == nil {
		alert.Metadata = make(map[string]interface{}, 3)
	}
	alert.Metadata[MetadataQuietHoursSuppressed] = true
	alert.Metadata[MetadataQuietHoursSuppressionReason] = reason
	alert.Metadata[MetadataQuietHoursReplayAt] = replayAt.UTC().Format(time.RFC3339)
}

func clearQuietHoursNotificationReplay(alert *Alert) {
	if alert == nil || alert.Metadata == nil {
		return
	}
	delete(alert.Metadata, MetadataQuietHoursSuppressed)
	delete(alert.Metadata, MetadataQuietHoursSuppressionReason)
	delete(alert.Metadata, MetadataQuietHoursReplayAt)
}

type notificationPolicyDiagnostic struct {
	event   *zerolog.Event
	message string
}

// Capture scalar fields while dispatch owns alert state, but leave the hooks
// and synchronous writer to the caller after unlock. No entries are retained
// for disabled log levels.
type notificationPolicyDiagnostics []notificationPolicyDiagnostic

func (d *notificationPolicyDiagnostics) add(message string, event *zerolog.Event) {
	if event == nil {
		return
	}
	if d == nil {
		event.Msg(message)
		return
	}
	*d = append(*d, notificationPolicyDiagnostic{event: event, message: message})
}

func (d *notificationPolicyDiagnostics) emit() {
	if d == nil {
		return
	}
	for _, diagnostic := range *d {
		diagnostic.event.Msg(diagnostic.message)
	}
}

func (m *Manager) finishNotificationPolicyRead(diagnostics *notificationPolicyDiagnostics) {
	// The fields describe the decision just made. Only publish after unlocking:
	// a slow log writer must not hold up another alert's evaluation.
	m.mu.RUnlock()
	diagnostics.emit()
}

// ShouldSuppressNotification checks whether a notification must be dropped at
// the alert-policy layer. Quiet-hours matches are replayable, so this helper
// annotates the alert for notification-queue retry and returns false to let
// bypass callers hand the alert to the delivery owner.
func (m *Manager) ShouldSuppressNotification(alert *Alert) bool {
	if alert == nil {
		return false
	}

	m.mu.RLock()
	var diagnostics notificationPolicyDiagnostics
	defer m.finishNotificationPolicyRead(&diagnostics)
	if m.awaitsBackupRevalidationNoLock(alert) {
		return true
	}
	now := m.policyNow()
	if _, snoozed := alertSnoozeUntil(alert, now); snoozed ||
		isSupportedInfrastructureSymptom(alert) ||
		isMonitorOnlyAlert(alert) ||
		m.answeredByRequestNoLock(alert) ||
		m.suppressionWindowActiveNoLock(canonicalTrackingKeyForAlert(alert), now) {
		clearQuietHoursNotificationReplay(alert)
		return true
	}
	if suppressed, reason := m.operatorSuppressionForAlertNoLock(alert, now.UTC()); suppressed {
		clearQuietHoursNotificationReplay(alert)
		diagnostics.add("Notification suppressed by resource monitoring policy", log.Debug().
			Str("alertID", alert.ID).
			Str("type", alert.Type).
			Str("operatorPolicy", reason))
		return true
	}

	suppressed, reason := m.shouldSuppressNotificationWithDiagnostics(alert, &diagnostics)
	if suppressed {
		replayAt := m.quietHoursReplayAtWithDiagnostics(&diagnostics)
		markQuietHoursNotificationReplay(alert, reason, replayAt)
		diagnostics.add("Notification deferred during quiet hours", log.Debug().
			Str("alertID", alert.ID).
			Str("type", alert.Type).
			Str("level", string(alert.Level)).
			Str("quietHoursRule", reason).
			Time("replayAt", replayAt))
		return false
	}
	clearQuietHoursNotificationReplay(alert)
	return false
}

// ShouldSuppressResolvedNotification checks if a recovery notification must be
// dropped. It does not look at quiet hours or at whether the firing was sent:
// the delivery queue only sends a recovery where that firing was delivered, and
// holds it until quiet hours end by the severity the destination was told. A
// recovery during maintenance is marked for HoldNotification, not dropped: the
// people who got the alert are told once the window is over.
func (m *Manager) ShouldSuppressResolvedNotification(alert *Alert) bool {
	if alert == nil {
		return false
	}

	m.mu.RLock()
	var diagnostics notificationPolicyDiagnostics
	defer m.finishNotificationPolicyRead(&diagnostics)

	if alert.Acknowledged {
		diagnostics.add("Recovery notification suppressed for acknowledged alert", log.Debug().
			Str("alertID", alert.ID).
			Str("type", alert.Type))
		return true
	}
	now := m.policyNow()
	if _, snoozed := alertSnoozeUntil(alert, now); snoozed || resolvedWhileSnoozed(alert) {
		clearQuietHoursNotificationReplay(alert)
		diagnostics.add("Recovery notification suppressed for snoozed alert", log.Debug().Str("alertID", alert.ID))
		return true
	}
	if suppressed, reason := m.operatorSuppressionForAlertNoLock(alert, now.UTC()); suppressed {
		clearQuietHoursNotificationReplay(alert)
		if reason == "operator_maintenance" && !isMonitorOnlyAlert(alert) {
			if alert.Metadata == nil {
				alert.Metadata = make(map[string]interface{}, 1)
			}
			alert.Metadata[maintenanceRecoveryMetadata] = true
			return false
		}
		diagnostics.add("Recovery notification suppressed by resource monitoring policy", log.Debug().
			Str("alertID", alert.ID).
			Str("type", alert.Type).
			Str("operatorPolicy", reason))
		return true
	}
	if isMonitorOnlyAlert(alert) {
		clearQuietHoursNotificationReplay(alert)
		return true
	}

	// The firing may have been held until an end that has since been moved.
	if held, _ := m.shouldSuppressNotificationWithDiagnostics(alert, &diagnostics); !held {
		clearQuietHoursNotificationReplay(alert)
	}
	return false
}

// shouldNotifyAfterCooldown decides whether a re-notification can be sent for
// an existing alert based on the configured cooldown.
//
// Cooldown semantics:
//   - cooldown > 0: re-notify after that many minutes have passed since the
//     last notification.
//   - cooldown <= 0: cooldown is disabled, so only the first notification for
//     an alert occurrence is allowed. The alert evaluation loop runs every
//     metric tick, so treating disabled cooldown as "always allow" causes
//     repeated notifications for the same active alert.
//
// Level-escalation re-notifications are handled separately at the call site.
// Returns true if a notification should be sent, false otherwise.
func (m *Manager) shouldNotifyAfterCooldown(alert *Alert) bool {
	return m.cooldownAllowsDeliveryLocked(alert, m.policyNow())
}

// DiagnoseAlertDelivery reports the current notification policy outcome for
// one active alert without sending a notification or updating any delivery
// tracking maps.
func (m *Manager) DiagnoseAlertDelivery(alertIdentifier string) (AlertDeliveryDiagnosis, bool) {
	diagnosis := AlertDeliveryDiagnosis{
		AlertIdentifier: strings.TrimSpace(alertIdentifier),
		Status:          AlertDeliveryStatusSuppressed,
		Reason:          "not_found",
	}
	if m == nil || diagnosis.AlertIdentifier == "" {
		return diagnosis, false
	}

	var diagnostics notificationPolicyDiagnostics
	m.mu.Lock()
	defer func() {
		m.mu.Unlock()
		diagnostics.emit()
	}()

	alert, exists := m.getActiveAlertNoLock(diagnosis.AlertIdentifier)
	if !exists || alert == nil {
		return diagnosis, false
	}

	resolved := m.diagnoseActiveAlertWithDiagnosticsLocked(alert, &diagnostics)
	resolved.AlertIdentifier = diagnosis.AlertIdentifier
	return resolved, true
}

// DiagnoseActiveAlertDeliveries reports the delivery policy outcome for every
// active alert in one pass, with AlertIdentifier set to the canonical alert
// ID. Like DiagnoseAlertDelivery it is read-only: it sends nothing and
// advances no delivery tracking state.
func (m *Manager) DiagnoseActiveAlertDeliveries() []AlertDeliveryDiagnosis {
	if m == nil {
		return nil
	}

	var diagnostics notificationPolicyDiagnostics
	m.mu.Lock()
	defer func() {
		m.mu.Unlock()
		diagnostics.emit()
	}()

	diagnoses := make([]AlertDeliveryDiagnosis, 0, len(m.activeAlerts))
	for _, alert := range m.activeAlerts {
		if alert == nil {
			continue
		}
		diagnosis := m.diagnoseActiveAlertWithDiagnosticsLocked(alert, &diagnostics)
		diagnosis.AlertIdentifier = alert.ID
		diagnoses = append(diagnoses, diagnosis)
	}
	sort.Slice(diagnoses, func(i, j int) bool {
		return diagnoses[i].AlertID < diagnoses[j].AlertID
	})
	return diagnoses
}

// diagnoseActiveAlertWithDiagnosticsLocked computes the delivery diagnosis for one active
// alert. Caller MUST hold m.mu.
func (m *Manager) diagnoseActiveAlertWithDiagnosticsLocked(alert *Alert, diagnostics *notificationPolicyDiagnostics) AlertDeliveryDiagnosis {
	var diagnosis AlertDeliveryDiagnosis
	now := m.policyNow()
	trackingKey := canonicalTrackingKeyForAlert(alert)
	diagnosis.AlertID = alert.ID
	diagnosis.TrackingKey = trackingKey
	diagnosis.AlertType = alert.Type
	diagnosis.Level = alert.Level
	diagnosis.ResourceID = alert.ResourceID
	diagnosis.ResourceName = alert.ResourceName
	diagnosis.Node = alert.Node
	diagnosis.NotificationsEnabled = m.config.Enabled && m.config.ActivationState == ActivationActive
	diagnosis.ActivationState = string(m.config.ActivationState)
	diagnosis.CooldownMinutes = m.config.Schedule.Cooldown
	diagnosis.MaxAlertsHour = m.config.Schedule.MaxAlertsHour
	diagnosis.FlappingThreshold = m.config.FlappingThreshold
	diagnosis.FlappingWindowSeconds = m.config.FlappingWindowSeconds
	if alert.LastNotified != nil {
		lastNotified := *alert.LastNotified
		diagnosis.LastNotified = &lastNotified
	}

	diagnosis.FlappingActive, diagnosis.FlappingHistoryInWindow, diagnosis.SuppressedUntil = m.flappingSnapshotLocked(trackingKey, now)
	diagnosis.RecentAlertsInHour = m.rateLimitCountLocked(trackingKey, now)
	rateLimited := m.rateLimitExceededLocked(diagnosis.RecentAlertsInHour)
	cooling := !m.cooldownAllowsDeliveryLocked(alert, now)

	switch {
	case m.awaitsBackupRevalidationNoLock(alert):
		diagnosis.setSuppressed(alertDeliveryReasonBackupRevalidation, "Restored backup alert is awaiting a successful backup evaluation.")
	case alert.Acknowledged:
		diagnosis.setSuppressed(AlertDeliveryReasonAcknowledged, "Alert is acknowledged, so firing notifications are suppressed.")
	case isSupportedInfrastructureSymptom(alert):
		diagnosis.setSuppressed(AlertDeliveryReasonCorrelatedPrimary, "A supported primary infrastructure alert owns notification delivery for this grouped symptom.")
	case func() bool {
		until, snoozed := alertSnoozeUntil(alert, now)
		if !snoozed {
			return false
		}
		diagnosis.SuppressedUntil = until
		diagnosis.setSuppressed(AlertDeliveryReasonSnoozed, "Alert is snoozed, so notifications and escalations are paused until the selected time.")
		return true
	}():
	case func() bool {
		suppressed, reason := m.operatorSuppressionForAlertNoLock(alert, now.UTC())
		if !suppressed {
			return false
		}
		diagnosis.setSuppressed(reason, "Alert notification is suppressed by the resource monitoring policy.")
		return true
	}():
	case isMonitorOnlyAlert(alert):
		diagnosis.setSuppressed(AlertDeliveryReasonMonitorOnly, "Alert is marked monitor-only, so it stays visible without notification delivery.")
	case m.answeredByRequestNoLock(alert):
		diagnosis.setSuppressed(AlertDeliveryReasonAlreadyRequested, "An alert you asked for on this resource already told you.")
	case !m.config.Enabled:
		diagnosis.setSuppressed(AlertDeliveryReasonNotificationsDisabled, "Alert notifications are disabled in the alert configuration.")
	case m.config.ActivationState != ActivationActive:
		diagnosis.setSuppressed(AlertDeliveryReasonNotificationsInactive, "Alert notifications are not active yet.")
	case diagnosis.SuppressedUntil != nil && diagnosis.SuppressedUntil.After(now):
		reason := AlertDeliveryReasonSuppressionWindow
		message := "Alert delivery is inside an active suppression window."
		if diagnosis.FlappingActive {
			reason = AlertDeliveryReasonFlapping
			message = "Alert delivery is suppressed because this alert is flapping."
		}
		diagnosis.setSuppressed(reason, message)
	case func() bool {
		// Dispatch consumes the hourly slot and sets LastNotified even
		// when its message must wait for quiet hours. Those limits govern
		// another dispatch, not the one already waiting in the queue.
		if (rateLimited || cooling) && (alert.LastNotified == nil || alert.QuietHoursReplayAfter(now) == nil) {
			return false
		}
		suppressed, reason := m.shouldSuppressNotificationWithDiagnostics(alert, diagnostics)
		if !suppressed {
			return false
		}
		replayAt := m.quietHoursReplayAtWithDiagnostics(diagnostics)
		diagnosis.QuietHoursReplayAt = &replayAt
		if reason != "" {
			diagnosis.Reason = AlertDeliveryReasonQuietHours + ":" + reason
		} else {
			diagnosis.Reason = AlertDeliveryReasonQuietHours
		}
		diagnosis.Status = AlertDeliveryStatusDeferred
		diagnosis.Message = "Quiet hours are holding this notification. Pulse will check again when they end."
		return true
	}():
	case rateLimited:
		diagnosis.setSuppressed(AlertDeliveryReasonRateLimited, "Alert delivery has reached the configured per-hour rate limit.")
	case cooling:
		// LastNotified records dispatch, even if the first send is still in
		// the queue. The cooldown describes only a possible reminder.
		diagnosis.NextEligibleAt = m.nextCooldownEligibleAtLocked(alert)
		message := "Reminders are off. Check Recent delivery activity."
		if diagnosis.NextEligibleAt != nil {
			message = "The cooldown applies to reminders. Check Recent delivery activity."
		}
		diagnosis.setSuppressed(AlertDeliveryReasonCooldown, message)
	default:
		diagnosis.Status = AlertDeliveryStatusWouldSend
		diagnosis.Reason = AlertDeliveryReasonReady
		diagnosis.Message = "Alert delivery is currently eligible for notification delivery."
	}

	return diagnosis
}

func (d *AlertDeliveryDiagnosis) setSuppressed(reason, message string) {
	d.Status = AlertDeliveryStatusSuppressed
	d.Reason = reason
	d.Message = message
}

func (m *Manager) policyNow() time.Time {
	if m != nil && m.now != nil {
		return m.now()
	}
	return time.Now()
}

func (m *Manager) flappingSnapshotLocked(trackingKey string, now time.Time) (bool, int, *time.Time) {
	if trackingKey == "" {
		return false, 0, nil
	}

	flapping := m.config.FlappingEnabled && m.flappingActive[trackingKey]
	validCount := 0
	if m.config.FlappingEnabled {
		windowDuration := time.Duration(m.config.FlappingWindowSeconds) * time.Second
		for _, t := range m.flappingHistory[trackingKey] {
			if now.Sub(t) <= windowDuration {
				validCount++
			}
		}
	}

	var suppressedUntil *time.Time
	if until, ok := m.suppressedUntil[trackingKey]; ok && (!m.flappingActive[trackingKey] || m.config.FlappingEnabled) {
		u := until
		suppressedUntil = &u
	}

	return flapping, validCount, suppressedUntil
}

func (m *Manager) rateLimitCountLocked(trackingKey string, now time.Time) int {
	if trackingKey == "" || m.config.Schedule.MaxAlertsHour <= 0 {
		return 0
	}
	cutoff := now.Add(-1 * time.Hour)
	recentCount := 0
	for _, t := range m.alertRateLimit[trackingKey] {
		if t.After(cutoff) {
			recentCount++
		}
	}
	return recentCount
}

func (m *Manager) rateLimitExceededLocked(recentCount int) bool {
	return m.config.Schedule.MaxAlertsHour > 0 && recentCount >= m.config.Schedule.MaxAlertsHour
}

func (m *Manager) cooldownAllowsDeliveryLocked(alert *Alert, now time.Time) bool {
	if alert == nil || alert.LastNotified == nil {
		return true
	}
	if m.config.Schedule.Cooldown <= 0 {
		return false
	}
	return !now.Before(alert.LastNotified.Add(time.Duration(m.config.Schedule.Cooldown) * time.Minute))
}

func (m *Manager) nextCooldownEligibleAtLocked(alert *Alert) *time.Time {
	if alert == nil || alert.LastNotified == nil || m.config.Schedule.Cooldown <= 0 {
		return nil
	}
	next := alert.LastNotified.Add(time.Duration(m.config.Schedule.Cooldown) * time.Minute)
	return &next
}

func (m *Manager) allowNotificationByRateLimit(trackingKey string, alert *Alert, reason string, diagnostics *notificationPolicyDiagnostics) bool {
	if trackingKey == "" && alert != nil {
		trackingKey = canonicalTrackingKeyForAlert(alert)
	}
	if trackingKey == "" && alert != nil {
		trackingKey = alert.ID
	}
	if m.checkRateLimit(trackingKey) {
		return true
	}

	diagnostics.add("Alert notification suppressed due to rate limit", log.Debug().
		Str("alertID", alertIDForLog(alert)).
		Str("trackingKey", trackingKey).
		Str("reason", reason).
		Int("maxPerHour", m.config.Schedule.MaxAlertsHour))
	return false
}

// dispatchRateLimitedNoLock dispatches an alert that just took an hourly slot
// and gives the slot back when nothing was sent. While delivery is off or rate
// limiting is disabled no slot was taken, so there is none to give back.
func (m *Manager) dispatchRateLimitedNoLock(trackingKey string, alert *Alert, diagnostics *notificationPolicyDiagnostics) {
	m.dispatchRateLimitedWithAsyncNoLock(trackingKey, alert, true, diagnostics)
}

func (m *Manager) dispatchRateLimitedWithAsyncNoLock(trackingKey string, alert *Alert, async bool, diagnostics *notificationPolicyDiagnostics) {
	if m.dispatchAlertLocked(alert, async, diagnostics) {
		return
	}
	if used := m.alertRateLimit[trackingKey]; len(used) > 0 && m.config.Schedule.MaxAlertsHour > 0 && m.config.ActivationState == ActivationActive {
		m.alertRateLimit[trackingKey] = used[:len(used)-1]
	}
}

func alertIDForLog(alert *Alert) string {
	if alert == nil {
		return ""
	}
	return alert.ID
}

// checkRateLimit checks if an alert has exceeded rate limit
func (m *Manager) checkRateLimit(alertID string) bool {
	// Nothing is sent while delivery is off, so nothing counts.
	if m.config.Schedule.MaxAlertsHour <= 0 || m.config.ActivationState != ActivationActive {
		return true
	}

	now := m.policyNow()
	cutoff := now.Add(-1 * time.Hour)

	// Clean old entries and count recent alerts
	var recentAlerts []time.Time
	if times, exists := m.alertRateLimit[alertID]; exists {
		for _, t := range times {
			if t.After(cutoff) {
				recentAlerts = append(recentAlerts, t)
			}
		}
	}

	// Check if we've hit the limit
	if len(recentAlerts) >= m.config.Schedule.MaxAlertsHour {
		// A held alert asks again on every pass. It is one suppressed alert.
		if active, ok := m.getActiveAlertNoLock(alertID); ok && !active.NotificationHeld && recordAlertSuppressed != nil {
			recordAlertSuppressed("rate_limit")
		}
		m.holdNotificationNoLock(alertID)
		return false
	}

	// Add current time
	recentAlerts = append(recentAlerts, now)
	m.alertRateLimit[alertID] = recentAlerts

	return true
}
