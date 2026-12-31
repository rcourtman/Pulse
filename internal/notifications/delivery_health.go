package notifications

import "time"

// Delivery health is the queue's own verdict on whether configured
// destinations are reaching anyone. It lives here, next to the queue that
// produces the counts, so the API surface and the monitoring loop that raises
// the notification-delivery system alert share one rule instead of each
// carrying their own copy of it.

// DeliveryHealthStatus is the coarse verdict callers act on.
type DeliveryHealthStatus string

const (
	// DeliveryHealthy means no terminal failure is retained and no delivery
	// keeps failing.
	DeliveryHealthy DeliveryHealthStatus = "healthy"
	// DeliveryDegraded means deliveries failed, were dead-lettered, or keep
	// failing while they are retried.
	DeliveryDegraded DeliveryHealthStatus = "degraded"
	// DeliveryUnavailable means the queue could not report, so delivery cannot
	// be vouched for either way.
	DeliveryUnavailable DeliveryHealthStatus = "unavailable"
)

const (
	NotificationReasonConfigurationUnavailable     = "notification_configuration_unavailable"
	NotificationReasonStorageBootstrapUnavailable  = "notification_storage_bootstrap_unavailable"
	NotificationReasonOccurrenceUnavailable        = "occurrence_lifecycle_unavailable"
	NotificationReasonStorageUnsettled             = "notification_storage_unsettled"
	reasonRetainedFailedDeliveries                 = "retained_failed_deliveries"
	NotificationReasonRetainedDeadLetterDeliveries = "retained_dead_letter_deliveries"
	NotificationReasonDeliveriesRetrying           = "deliveries_retrying"
	reasonQueueStatsUnavailable                    = "queue_stats_unavailable"
)

// retryingAttentionAttempts is how many failed attempts make a delivery that is
// still being retried count as a problem. The fourth fails after 36 seconds at
// the earliest and the next follows two minutes later, while Pulse gives up
// only after about half an hour.
const retryingAttentionAttempts = 4

// stuckDestinationAge is how long a destination must have been failing before
// attempts at different messages count together. A receiver that hangs gets one
// message at a time, so with many waiting none reaches its own fourth attempt
// for a long time.
const stuckDestinationAge = 2 * time.Minute

// stuckDeliveriesLocked counts the messages that failed at least once at
// destinations where they add up to retryingAttentionAttempts failures and the
// first of them is old enough. Call with nq.mu held.
func (nq *NotificationQueue) stuckDeliveriesLocked() (int, error) {
	var stuck int
	err := nq.db.QueryRow(`
		SELECT COALESCE(SUM(waiting), 0) FROM (
			SELECT COUNT(DISTINCT n.id) AS waiting
			FROM notification_queue n JOIN notification_audit a ON a.notification_id = n.id
			WHERE n.status IN ('pending', 'sending') AND COALESCE(n.last_error, '') NOT IN ('', ?, ?)
			GROUP BY n.type, n.config
			HAVING MAX(a.success) = 0 AND COUNT(*) >= ? AND MIN(a.timestamp) <= ?
		)`, notificationSettlementPendingMessage, notificationOccurrencePendingMessage,
		retryingAttentionAttempts, time.Now().Add(-stuckDestinationAge).Unix()).Scan(&stuck)
	return stuck, err
}

// DeliveryHealth is a content-free view of delivery outcomes. It carries no
// destination, alert, or recipient identity.
type DeliveryHealth struct {
	Status            DeliveryHealthStatus
	Healthy           bool
	AttentionRequired int
	ReasonCodes       []string
	Failed            int
	Retrying          int
	DeadLetter        int
}

// ClassifyQueueHealth turns raw queue counts into the delivery verdict.
// The first retries deliberately do not count as delivery failure, so a blip
// stays quiet. A delivery that keeps failing does.
// An unsettled local storage obligation instead makes authority unavailable
// until settlement succeeds, without inventing a provider rejection.
func ClassifyQueueHealth(stats map[string]int) DeliveryHealth {
	failed := stats[string(QueueStatusFailed)]
	deadLetter := stats[string(QueueStatusDLQ)]
	retrying := stats["retrying"]
	unsettled := stats["settlement_pending"]
	occurrencePending := stats["occurrence_pending"]

	reasonCodes := make([]string, 0, 2)
	if failed > 0 {
		reasonCodes = append(reasonCodes, reasonRetainedFailedDeliveries)
	}
	if deadLetter > 0 {
		reasonCodes = append(reasonCodes, NotificationReasonRetainedDeadLetterDeliveries)
	}
	if retrying > 0 {
		reasonCodes = append(reasonCodes, NotificationReasonDeliveriesRetrying)
	}
	if unsettled > 0 {
		reasonCodes = append(reasonCodes, NotificationReasonStorageUnsettled)
	}

	if occurrencePending > 0 {
		reasonCodes = append(reasonCodes, NotificationReasonOccurrenceUnavailable)
	}
	attentionRequired := failed + deadLetter + retrying + unsettled + occurrencePending
	health := DeliveryHealth{
		Healthy:           attentionRequired == 0,
		AttentionRequired: attentionRequired,
		ReasonCodes:       reasonCodes,
		Failed:            failed,
		DeadLetter:        deadLetter,
		Retrying:          retrying,
	}
	if unsettled > 0 || occurrencePending > 0 {
		health.Status = DeliveryUnavailable
	} else if health.Healthy {
		health.Status = DeliveryHealthy
	} else {
		health.Status = DeliveryDegraded
	}
	return health
}

// UnavailableDeliveryHealth is the verdict when the queue cannot be read.
func UnavailableDeliveryHealth() DeliveryHealth {
	return DeliveryHealth{
		Status:      DeliveryUnavailable,
		Healthy:     false,
		ReasonCodes: []string{reasonQueueStatsUnavailable},
	}
}

// DeliveryHealth reports the queue's current delivery verdict. A queue that
// cannot be read is reported as unavailable rather than healthy, because the
// whole point of this signal is that silence must not read as success.
func (n *NotificationManager) DeliveryHealth() DeliveryHealth {
	if n == nil {
		return UnavailableDeliveryHealth()
	}
	if n.ConfigurationError() != nil {
		health := UnavailableDeliveryHealth()
		health.ReasonCodes = []string{ConfigurationHoldReason(n.ConfigurationError())}
		return health
	}
	// The monitor already owns this projection. It cannot re-enter the
	// delivery health callback while holding its projection lock.
	stats, err := n.queueStats(nil)
	if err != nil || stats == nil {
		return UnavailableDeliveryHealth()
	}
	return ClassifyQueueHealth(stats)
}
