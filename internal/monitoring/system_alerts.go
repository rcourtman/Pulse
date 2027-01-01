package monitoring

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	pkgmetrics "github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
)

// notificationDeliveryCheckInterval throttles the delivery-health evaluation.
// The poll ticker runs on the configured polling cadence, which can be a few
// seconds, and reading queue health costs a SQLite query, so the check runs on
// a slower cadence than polling.
const notificationDeliveryCheckInterval = 5 * time.Minute

// metricsPersistenceCheckInterval is how often the monitor evaluates zero-SQL
// metrics ingestion health and projects the metrics-persistence system alert.
const metricsPersistenceCheckInterval = 30 * time.Second

func (m *Monitor) runPeriodicMetricsPersistenceChecks(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = metricsPersistenceCheckInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	m.evaluateAlertSettings()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if ctx.Err() != nil {
				return
			}
			m.evaluateAlertSettings()
			m.evaluateMetricsPersistence(now)
		}
	}
}

// evaluateMetricsPersistence raises or clears the metrics-persistence system
// alert when the store could not be opened at startup, and otherwise using the store's zero-SQL IngestionHealth snapshot. It runs regardless
// of whether an external dead-man watchdog is configured and clears once
// writes have recovered cleanly.
func (m *Monitor) evaluateMetricsPersistence(now time.Time) {
	if m == nil {
		return
	}
	store := m.GetMetricsStore()
	alertManager := m.GetAlertManager()
	if alertManager == nil {
		return
	}
	if store == nil {
		if m.metricsStoreErr != nil {
			alertManager.RaiseSystemAlert(alerts.SystemAlertInput{
				Type:        alerts.MetricsPersistenceAlertType,
				Level:       alerts.AlertLevelWarning,
				Message:     metricsStoreUnavailableMessage,
				Fingerprint: "unavailable",
			})
		}
		return
	}

	health := store.IngestionHealth()
	if !health.WriteStalled {
		if health.ConsecutiveWriteErrors == 0 {
			alertManager.ClearSystemAlert(alerts.MetricsPersistenceAlertType)
		}
		return
	}

	alertManager.RaiseSystemAlert(alerts.SystemAlertInput{
		Type:        alerts.MetricsPersistenceAlertType,
		Level:       alerts.AlertLevelWarning,
		Message:     metricsPersistenceAlertMessage(health),
		Fingerprint: "stalled",
		Metadata: map[string]interface{}{
			"activeWritePhase":          health.ActiveWritePhase,
			"writeStallDurationSeconds": int64(health.WriteStallDurationSeconds),
			"writeQueueDepth":           health.WriteQueueDepth,
			"writeQueueCapacity":        health.WriteQueueCapacity,
			"droppedBatches":            health.DroppedBatches,
			"consecutiveWriteErrors":    health.ConsecutiveWriteErrors,
			"lastWriteError":            health.LastWriteError,
		},
	})
}

const metricsStoreUnavailableMessage = "Pulse could not open the metrics history (metrics.db). Charts show only what was collected since Pulse started, and nothing is saved. Check disk space, file ownership and the Pulse logs. Pulse tries again by itself."

const alertSettingsUnavailableMessage = "Pulse could not read the saved alert settings (alerts.json). Default thresholds apply and alerts are not sent. Restore the file from a backup, or review the thresholds and turn alerts on again. A damaged file is kept next to the new one."

// evaluateAlertSettings shows that the saved alert settings could not be
// loaded. Nothing else does: alerts still appear, but none are sent. The defaults
// are soon saved in place of a damaged file, so a restart alone does not end
// this. Turning alerts on again does.
func (m *Monitor) evaluateAlertSettings() {
	alertManager := m.GetAlertManager()
	if alertManager == nil {
		return
	}
	lost := alertManager.GetConfig().ActivationState == alerts.ActivationPending &&
		(m.alertConfigErr != nil || m.configPersist != nil && m.configPersist.AlertConfigWasSetAside())
	if !lost {
		alertManager.ClearSystemAlert(alerts.AlertSettingsAlertType)
		return
	}
	alertManager.RaiseSystemAlert(alerts.SystemAlertInput{
		Type:        alerts.AlertSettingsAlertType,
		Level:       alerts.AlertLevelWarning,
		Message:     alertSettingsUnavailableMessage,
		Fingerprint: "unavailable",
	})
}

func metricsPersistenceAlertMessage(health pkgmetrics.IngestionHealth) string {
	base := "Metrics history is not being saved. Historical charts may have gaps until writes recover. Check server storage and the Pulse logs."
	if health.DroppedBatches == 1 {
		return fmt.Sprintf("%s 1 write batch has been dropped (queue %d/%d).", base, health.WriteQueueDepth, health.WriteQueueCapacity)
	}
	if health.DroppedBatches > 1 {
		return fmt.Sprintf("%s %d write batches have been dropped (queue %d/%d).", base, health.DroppedBatches, health.WriteQueueDepth, health.WriteQueueCapacity)
	}
	return base
}

func (m *Monitor) runPeriodicNotificationDeliveryChecks(ctx context.Context, ticks <-chan struct{}) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticks:
			if ctx.Err() != nil {
				// The pending wake is not an admitted check on shutdown.
				return
			}
			// A tick is only a wake-up. Apply the interval to the current
			// time if an earlier projection held the worker for a while.
			m.evaluateNotificationDelivery(time.Now())
		}
	}
}

// evaluateNotificationDelivery raises or clears the notification-delivery
// system alert. A destination that has stopped delivering cannot announce
// itself through a notification, so this is the path that puts it in the alert
// list and the navigation badge instead.
//
// RaiseSystemAlert is idempotent for an unchanged condition, so repeating this
// on a timer neither re-notifies nor accumulates alerts.
func (m *Monitor) evaluateNotificationDelivery(now time.Time) {
	m.evaluateNotificationDeliveryAt(now, false)
}

// reconcileNotificationDelivery projects a committed queue-health transition
// immediately. Timer-driven evaluations remain throttled, but an operator's
// retry or dismissal must not leave a known-stale warning visible until the
// next polling interval.
func (m *Monitor) reconcileNotificationDelivery() {
	m.evaluateNotificationDeliveryAt(time.Now(), true)
}

func (m *Monitor) evaluateNotificationDeliveryAt(now time.Time, force bool) {
	if m == nil {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}

	// A check may already be stalled while waiting to read the monitor
	// state, before it can decide whether the cadence permits a queue read.
	// Keep one progress record through the entire evaluation.
	progress := m.pollWorkProgress()
	work := progress.beginDeliveryHealthCheck(time.Now())
	defer progress.finishDeliveryHealthCheck(work)

	m.mu.Lock()
	if !force && !m.lastDeliveryHealthCheck.IsZero() &&
		now.Sub(m.lastDeliveryHealthCheck) < notificationDeliveryCheckInterval {
		m.mu.Unlock()
		return
	}
	m.lastDeliveryHealthCheck = now
	notificationMgr := m.notificationMgr
	m.mu.Unlock()

	alertManager := m.GetAlertManager()
	if alertManager == nil || notificationMgr == nil {
		return
	}

	if m.projectNotificationDeliveryHealth(alertManager, notificationMgr.DeliveryHealth) {
		// The alert list and badge use state snapshots. On a transition,
		// request the current tenant state after releasing the projection
		// lock. Unchanged checks and moving counts can wait for polling.
		m.broadcastStateUpdate()
	}
}

// projectNotificationDeliveryHealth serializes the entire read/apply operation.
// Locking only the alert mutation lets a paused, older health read overwrite a
// newer reconciliation (either resurrecting a dismissed warning or hiding a
// new failure). Queue callbacks enter here after releasing the queue lock.
func (m *Monitor) projectNotificationDeliveryHealth(alertManager *alerts.Manager, readHealth func() notifications.DeliveryHealth) bool {
	m.deliveryHealthProjectionMu.Lock()
	defer m.deliveryHealthProjectionMu.Unlock()

	health := readHealth()
	if health.Healthy {
		return alertManager.ClearSystemAlert(alerts.NotificationDeliveryAlertType)
	}

	return alertManager.RaiseSystemAlert(alerts.SystemAlertInput{
		Type:    alerts.NotificationDeliveryAlertType,
		Level:   alerts.AlertLevelWarning,
		Message: notificationDeliveryAlertMessage(health),
		// The message embeds delivery counts, which move as retained failures
		// accumulate or expire. Fingerprinting on status and reason codes keeps
		// the standing alert's text current without re-notifying on every
		// count tick (#1721).
		Fingerprint: deliveryHealthFingerprint(health),
		Metadata: map[string]interface{}{
			"deliveryStatus":    string(health.Status),
			"failedDeliveries":  health.Failed,
			"retryingCount":     health.Retrying,
			"deadLetterCount":   health.DeadLetter,
			"attentionRequired": health.AttentionRequired,
			"reasonCodes":       health.ReasonCodes,
		},
	})
}

// deliveryHealthFingerprint identifies the notify-worthy state of the delivery
// verdict: which coarse status holds and which failure classes are present.
// Counts deliberately stay out so their drift does not page.
//
// An outage that exhausts its retry budget is still the same outage. Use
// the existing terminal fingerprint from its first warning. The actual
// reasons stay in the alert metadata and the message changes in place.
func deliveryHealthFingerprint(health notifications.DeliveryHealth) string {
	reasons := make([]string, 0, len(health.ReasonCodes))
	for _, reason := range health.ReasonCodes {
		if reason == notifications.NotificationReasonDeliveriesRetrying {
			// The warning itself can be retrying at a broken destination.
			if health.Failed+health.DeadLetter > 0 {
				continue
			}
			if health.Status == notifications.DeliveryDegraded {
				reason = notifications.NotificationReasonRetainedDeadLetterDeliveries
			}
		}
		reasons = append(reasons, reason)
	}
	return string(health.Status) + "|" + strings.Join(reasons, ",")
}

// A permanent rejection can end the first attempt. A lost acknowledgement
// can also leave delivery uncertain. Describe what Pulse is doing and point
// to the per-attempt evidence instead of guessing a cause or retry count.
func notificationDeliveryAlertMessage(health notifications.DeliveryHealth) string {
	if health.Status == notifications.DeliveryUnavailable {
		var messages []string
		var occurrenceUnavailable, storageUnsettled bool
		for _, reason := range health.ReasonCodes {
			switch reason {
			case notifications.NotificationReasonStorageBootstrapUnavailable:
				messages = append(messages, "Pulse cannot prepare saved notification delivery records. Check server storage and logs. Pulse tries again by itself. Existing queued notifications are paused. New notifications are not queued.")
			case notifications.NotificationReasonConfigurationUnavailable:
				messages = append(messages, "Pulse could not load saved notification settings. Restore a configuration backup and restart Pulse. Existing queued notifications are paused. New notifications are not queued.")
			case notifications.NotificationReasonOccurrenceUnavailable:
				occurrenceUnavailable = true
			case notifications.NotificationReasonStorageUnsettled:
				storageUnsettled = true
			}
		}
		switch {
		case occurrenceUnavailable && storageUnsettled:
			messages = append(messages, "Pulse cannot verify active alerts or save delivery records. Check server logs, disk space and write permissions, then refresh delivery status.")
		case occurrenceUnavailable:
			messages = append(messages, "Delivery is paused until Pulse can verify active alerts. Check the alerts and server logs, then refresh delivery status.")
		case storageUnsettled:
			messages = append(messages, "Pulse cannot save delivery records. Check server disk space and write permissions, then refresh delivery status.")
		}
		if len(messages) == 0 {
			return "Pulse cannot read the notification queue, so alert delivery cannot be confirmed. Check the Pulse logs and the notification settings."
		}
		if stopped := health.Failed + health.DeadLetter; stopped > 0 {
			noun := pluralDeliveries(stopped, "failed delivery", "failed deliveries")
			messages = append(messages, "Open Alerts, Notifications to review "+noun+" for retry or dismissal.")
		}
		return strings.Join(messages, " ")
	}

	var messages []string
	if stopped := health.Failed + health.DeadLetter; stopped > 0 {
		messages = append(messages, "Pulse stopped trying to send "+pluralDeliveries(stopped, "notification", "notifications")+".")
		if health.Retrying > 0 {
			messages = append(messages, "It is retrying "+pluralDeliveries(health.Retrying, "other notification", "other notifications")+".")
		}
	} else if health.Retrying > 0 {
		messages = append(messages, "Pulse is still trying to send "+pluralDeliveries(health.Retrying, "notification", "notifications")+".")
	}
	messages = append(messages, "Open Alerts, Notifications and check Recent delivery activity for the destination and cause.")
	return strings.Join(messages, " ")
}

func pluralDeliveries(count int, singular, plural string) string {
	if count == 1 {
		return fmt.Sprintf("%d %s", count, singular)
	}
	return fmt.Sprintf("%d %s", count, plural)
}
