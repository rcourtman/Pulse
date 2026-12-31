package notifications

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationaltrust"
)

// A live schedule is checked after the window, even for a rehearsal.
const recoveryWindowMethod = "resolved-group:window"

// enqueueResolvedGroup persists the window on the first resolution and appends
// subsequent occurrences to that not-yet-due delivery. Only untouched pending
// groups with identical destination configuration and quiet-hours schedule can
// merge. Attempts/retries are immutable batches. The queue mutex also serializes
// claims, so no delivery can be claimed while its payload is being extended.
// Method is queue scheduling metadata, not the HTTP method in Config.
func (nq *NotificationQueue) enqueueResolvedGroup(notif *QueuedNotification, window time.Duration) error {
	if notif == nil || window <= 0 {
		return nq.Enqueue(notif)
	}
	nq.mu.Lock()
	var logEnqueued func()
	defer func() {
		nq.mu.Unlock()
		if logEnqueued != nil {
			logEnqueued()
		}
	}()
	if err := nq.bindQueuedRecoveryEpochLocked(notif); err != nil {
		return err
	}
	now := time.Now()
	method := "resolved-group"
	// With a live rule, only the grouping window is fixed. The worker
	// checks quiet hours at its end, including across a restart.
	if nq.quietHoursPolicy != nil {
		method = recoveryWindowMethod
		notif.NextRetryAt = nil
	}
	if len(notif.Alerts) > 0 {
		if id := rehearsalID(notif.Alerts[0]); id != "" {
			method += ":rehearsal:" + id
		}
	}
	if notif.NextRetryAt != nil {
		method += ":" + notif.NextRetryAt.UTC().Format(time.RFC3339Nano)
	}
	var id string
	var raw []byte
	err := nq.db.QueryRow(`SELECT id, alerts FROM notification_queue
  WHERE type = ? AND config = ? AND receipt_epoch IS ? AND email_recipients = ? AND method = ? AND status = 'pending'
   AND attempts = 0 AND last_attempt IS NULL AND next_retry_at > ? AND created_at >= ?
  ORDER BY created_at, id LIMIT 1`, notif.Type, string(notif.Config), notif.ReceiptEpoch, notif.recoveryRecipients, method, now.Unix(), now.Add(-window).Unix()).Scan(&id, &raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("read pending resolved group: %w", err)
	}
	if errors.Is(err, sql.ErrNoRows) {
		// Queue deadlines have second precision: round up rather than sending early.
		deadline := now.Add(window).Truncate(time.Second).Add(time.Second)
		if notif.NextRetryAt == nil || notif.NextRetryAt.Before(deadline) {
			notif.NextRetryAt = &deadline
		}
		notif.Method = method
		var enqueueErr error
		logEnqueued, enqueueErr = nq.enqueueLocked(notif)
		return enqueueErr
	}
	var batch []*alerts.Alert
	if err := json.Unmarshal(raw, &batch); err != nil {
		return fmt.Errorf("decode pending resolved group: %w", err)
	}
	for _, incoming := range notif.Alerts {
		if incoming == nil {
			continue
		}
		duplicate := false
		for _, existing := range batch {
			if existing != nil && existing.ID == incoming.ID && existing.StartTime.Equal(incoming.StartTime) {
				duplicate = true
				break
			}
		}
		if !duplicate {
			batch = append(batch, incoming)
		}
	}
	if err := nq.rewritePendingAlertsLocked(id, notif.DestinationID, batch); err != nil {
		return fmt.Errorf("extend pending resolved group: %w", err)
	}
	return nil
}

// rewritePendingAlertsLocked replaces the alerts of an untouched pending row,
// keeping its operational links in step. Call with nq.mu held.
func (nq *NotificationQueue) rewritePendingAlertsLocked(id, destinationID string, batch []*alerts.Alert) error {
	links, err := normalizeNotificationLinks(id, destinationID, notificationLinksForAlerts(batch, destinationID), notificationDeliveryStateForQueueStatus(QueueStatusPending), nil, nil)
	if err != nil {
		return err
	}
	return nq.rewriteAlertsLocked(id, batch, links)
}

func (nq *NotificationQueue) rewriteAlertsLocked(id string, batch []*alerts.Alert, links []operationaltrust.NotificationLink) error {
	encoded, err := json.Marshal(batch)
	if err != nil {
		return err
	}
	encodedLinks, err := json.Marshal(links)
	if err != nil {
		return err
	}
	_, err = nq.db.Exec(`UPDATE notification_queue SET alerts = ?, operational_links = ? WHERE id = ?`, string(encoded), string(encodedLinks), id)
	return err
}
