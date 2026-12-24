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

	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if ctx.Err() != nil {
				return
			}
			m.evaluateMetricsPersistence(now)
		}
	}
}

// evaluateMetricsPersistence raises or clears the metrics-persistence system
// alert using the store's zero-SQL IngestionHealth snapshot. It runs regardless
// of whether an external dead-man watchdog is configured and clears once
// writes have recovered cleanly.
func (m *Monitor) evaluateMetricsPersistence(now time.Time) {
	if m == nil {
		return
	}
	store := m.GetMetricsStore()
	alertManager := m.GetAlertManager()
	if store == nil || alertManager == nil {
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

	m.projectNotificationDeliveryHealth(alertManager, notificationMgr.DeliveryHealth)
}

// projectNotificationDeliveryHealth serializes the entire read/apply operation.
// Locking only the alert mutation lets a paused, older health read overwrite a
// newer reconciliation (either resurrecting a dismissed warning or hiding a
// new failure). Queue callbacks enter here after releasing the queue lock.
func (m *Monitor) projectNotificationDeliveryHealth(alertManager *alerts.Manager, readHealth func() notifications.DeliveryHealth) {
	m.deliveryHealthProjectionMu.Lock()
	defer m.deliveryHealthProjectionMu.Unlock()

	health := readHealth()
	if health.Healthy {
		alertManager.ClearSystemAlert(alerts.NotificationDeliveryAlertType)
		return
	}

	alertManager.RaiseSystemAlert(alerts.SystemAlertInput{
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
// Once a delivery has been given up on, others that are still retried stay out
// too: this alert's own message to the broken destination is one of them, so it
// would announce itself again each time that message is given up on.
func deliveryHealthFingerprint(health notifications.DeliveryHealth) string {
	reasons := make([]string, 0, len(health.ReasonCodes))
	for _, reason := range health.ReasonCodes {
		if reason != notifications.NotificationReasonDeliveriesRetrying || health.Failed+health.DeadLetter == 0 {
			reasons = append(reasons, reason)
		}
	}
	return string(health.Status) + "|" + strings.Join(reasons, ",")
}

// notificationDeliveryAlertMessage says what failed and where to fix it. The
// operator reading this has, by definition, not received a notification about
// it, so the message has to stand on its own.
func notificationDeliveryAlertMessage(health notifications.DeliveryHealth) string {
	if health.Status == notifications.DeliveryUnavailable {
		var messages []string
		for _, reason := range health.ReasonCodes {
			switch reason {
			case notifications.NotificationReasonStorageBootstrapUnavailable:
				messages = append(messages, "Pulse cannot prepare saved notification delivery records. Check server storage and logs, then restart Pulse. Existing queued notifications are paused. New notifications are not queued.")
			case notifications.NotificationReasonConfigurationUnavailable:
				messages = append(messages, "Pulse could not load saved notification settings. Restore a configuration backup and restart Pulse. Existing queued notifications are paused. New notifications are not queued.")
			case notifications.NotificationReasonOccurrenceUnavailable:
				messages = append(messages, "Pulse is waiting for a trustworthy current alert state before replaying retained notifications. Check alert state and server logs, then refresh delivery status.")
			case "notification_storage_unsettled":
				messages = append(messages, "Pulse is waiting to save notification delivery records. Check server storage and the Pulse logs, then refresh delivery status.")
			}
		}
		if len(messages) == 0 {
			return "Pulse cannot read the notification queue, so alert delivery cannot be confirmed. Check the Pulse logs and the notification settings."
		}
		var retained []string
		if health.Failed > 0 {
			retained = append(retained, pluralDeliveries(health.Failed, "failed delivery", "failed deliveries"))
		}
		if health.DeadLetter > 0 {
			retained = append(retained, pluralDeliveries(health.DeadLetter, "dead-lettered delivery", "dead-lettered deliveries"))
		}
		if len(retained) > 0 {
			messages = append(messages, strings.Join(retained, " and ")+" also remain available for retry or dismissal under Alerts, Notifications.")
		}
		return strings.Join(messages, " ")
	}

	switch {
	case health.Failed+health.DeadLetter == 0 && health.Retrying > 0:
		return fmt.Sprintf(
			"Alert notifications are not reaching their destinations. %s failed repeatedly and Pulse is still trying. Check that the destination can be reached and its settings under Alerts, Notifications.",
			pluralDeliveries(health.Retrying, "delivery", "deliveries"),
		)
	case health.Failed > 0 && health.DeadLetter > 0:
		return fmt.Sprintf(
			"Alert notifications are not reaching their destinations. %s and %s were not delivered. Check destination credentials and settings under Alerts, Notifications.",
			pluralDeliveries(health.Failed, "failed delivery", "failed deliveries"),
			pluralDeliveries(health.DeadLetter, "dead-lettered delivery", "dead-lettered deliveries"),
		)
	case health.DeadLetter > 0:
		return fmt.Sprintf(
			"Alert notifications are not reaching their destinations. %s gave up after repeated failures. Check destination credentials and settings under Alerts, Notifications.",
			pluralDeliveries(health.DeadLetter, "dead-lettered delivery", "dead-lettered deliveries"),
		)
	default:
		return fmt.Sprintf(
			"Alert notifications are not reaching their destinations. %s were not delivered. Check destination credentials and settings under Alerts, Notifications.",
			pluralDeliveries(health.Failed, "failed delivery", "failed deliveries"),
		)
	}
}

func pluralDeliveries(count int, singular, plural string) string {
	if count == 1 {
		return fmt.Sprintf("%d %s", count, singular)
	}
	return fmt.Sprintf("%d %s", count, plural)
}
