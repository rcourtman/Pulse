package notifications

import (
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rs/zerolog/log"
)

// A checkpoint waits for grouping. A schedule edit cannot end that wait.
const firingGroupMethod = "firing-group"

// checkpointPendingFiringGroupLocked transfers the accepted window into ordinary
// queued delivery while n.mu is held and queue workers are stopped. A restart is
// not a flush: retain the original membership, destination snapshots and deadline
// and let the restarted worker apply quiet hours when the group is due.
// Without a policy owner, keep the alert's saved quiet-hours deadline.
//
// Admitted queue/policy cancellations finish before the handoff. Never fall
// back to an immediate provider send on a checkpoint error: it would violate the
// window and quiet hours. Storage errors are reported rather than called durable.
func (n *NotificationManager) checkpointPendingFiringGroupLocked(queue *NotificationQueue) {
	defer func() {
		clear(n.pendingAlerts)
		n.pendingAlerts = n.pendingAlerts[:0]
		n.pendingAlertIndex = nil
		n.groupDeadline = time.Time{}
	}()
	if len(n.pendingAlerts) == 0 || !n.enabled {
		return
	}
	if queue == nil {
		log.Error().Int("alertCount", len(n.pendingAlerts)).Msg("cannot preserve buffered notifications at shutdown: queue unavailable")
		return
	}
	deadline := n.groupDeadline
	if deadline.IsZero() {
		// Legacy manually constructed managers may lack a timer deadline.
		deadline = time.Now().Add(n.groupWindow)
	}
	jobs := buildNotificationDeliveryJobsForTarget(copyEmailConfig(n.emailConfig), copyWebhookConfigs(n.webhooks),
		copyAppriseConfig(n.appriseConfig), n.pendingAlerts, eventAlert, time.Time{}, n.initialTarget)
	queue.mu.RLock()
	checkAtDelivery := queue.quietHoursPolicy != nil
	queue.mu.RUnlock()
	var admittedJobs []notificationDeliveryJob
	handedOver := true
	for _, job := range jobs {
		var dueAlerts []*alerts.Alert
		for _, alert := range job.Alerts {
			record, found, err := queue.deliveryReceipt(alert, notificationDeliveryDestinationKey(job))
			if err != nil || !found || !receiptInCooldown(record, alert, n.cooldown) {
				dueAlerts = append(dueAlerts, alert)
			}
		}
		job.Alerts = dueAlerts
		if len(dueAlerts) == 0 {
			continue
		}
		admittedJobs = append(admittedJobs, job)
		epoch, err := queue.activateDeliveryDestination(notificationDeliveryDestinationKey(job), notificationDeliveryConfigurationFingerprint(job))
		if err != nil {
			n.logNotificationJobError(job, err, "failed to preserve notification destination generation")
		} else {
			job.ReceiptEpoch = epoch
			job.ReceiptEpochBound = true
		}
		configJSON, err := configJSONForNotificationDeliveryJob(job)
		if err != nil {
			n.logNotificationJobError(job, err, "failed to preserve buffered notifications at shutdown")
			handedOver = false
			continue
		}
		buckets := []notificationQueueBucket{{job: job}}
		if !checkAtDelivery {
			buckets = notificationQueueBucketsForJob(job, time.Now(), nil)
		}
		for _, bucket := range buckets {
			due := deadline
			enqueue := queue.Enqueue
			if bucket.nextRetryAt != nil && bucket.nextRetryAt.After(due) {
				due = *bucket.nextRetryAt
				enqueue = queue.enqueueHeldFiring
			}
			due = queueDeadline(due)
			row := &QueuedNotification{Type: queueTypeForNotificationDeliveryJob(bucket.job),
				DestinationID: notificationDestinationIDForJob(bucket.job), Alerts: bucket.job.Alerts,
				Config: configJSON, NextRetryAt: &due, ReceiptEpoch: deliveryJobEpoch(job)}
			if checkAtDelivery {
				// A reminder in this group can already have a firing
				// waiting for quiet hours at the same destination.
				row.Method = firingGroupMethod
				enqueue = queue.enqueueHeldFiring
			}
			if err := enqueue(row); err != nil {
				n.logNotificationJobError(bucket.job, err, "failed to preserve buffered notifications at shutdown; no early direct send")
				handedOver = false
			}
		}
	}
	if handedOver {
		queue.forgetPendingFiring(n.pendingAlerts, queue.lastPendingFiring())
	}
	queue.rehearsalRouting(n.pendingAlerts, n.emailConfig, n.webhooks, n.appriseConfig, n.initialTarget, jobs, admittedJobs, "firing")
}
