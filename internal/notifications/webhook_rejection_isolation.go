package notifications

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationaltrust"
)

const (
	// webhookIsolationIDMarker separates the root notification ID from its
	// isolation child suffix so every split stays scoped to one root batch.
	webhookIsolationIDMarker = ":iso:"
	// webhookIsolationIDRangeUpper is the exclusive upper bound for prefix
	// range scans over webhookIsolationIDMarker (';' is ASCII 59, ':' is 58).
	webhookIsolationIDRangeUpper = ":iso;"

	// maxWebhookIsolationSplits caps binary bisections per root grouped webhook
	// notification (at most 2*8 = 16 child rows). This isolates a single
	// rejected alert in batches up to 256 alerts (or splits oversized payloads
	// up to 8-way) while strictly bounding fan-out when a destination rejects
	// every payload with HTTP 400/413/422.
	maxWebhookIsolationSplits   = 8
	maxWebhookIsolationChildren = maxWebhookIsolationSplits * 2

	webhookIsolatedMethod = "webhook-isolated"
)

func webhookIsolationRootID(id string) string {
	if idx := strings.Index(id, webhookIsolationIDMarker); idx >= 0 {
		return id[:idx]
	}
	return id
}

func compactAlerts(list []*alerts.Alert) []*alerts.Alert {
	result := make([]*alerts.Alert, 0, len(list))
	for _, alert := range list {
		if alert != nil {
			result = append(result, alert)
		}
	}
	return result
}

func hasRehearsalAlert(list []*alerts.Alert) bool {
	for _, alert := range list {
		if rehearsalID(alert) != "" {
			return true
		}
	}
	return false
}

func splitAlertBatch(list []*alerts.Alert) ([][]*alerts.Alert, bool) {
	if len(list) < 2 {
		return nil, false
	}
	mid := len(list) / 2
	left := append([]*alerts.Alert(nil), list[:mid]...)
	right := append([]*alerts.Alert(nil), list[mid:]...)
	return [][]*alerts.Alert{left, right}, true
}

func partitionIsolatedWebhookLinks(
	links []operationaltrust.NotificationLink,
	batches [][]*alerts.Alert,
	ids []string,
) ([][]operationaltrust.NotificationLink, error) {
	result := make([][]operationaltrust.NotificationLink, len(batches))
	if len(links) == 0 {
		return result, nil
	}
	type key struct{ record, transition string }
	owners := make(map[key]int, len(links))
	for i, batch := range batches {
		for _, alert := range batch {
			if alert == nil || alert.OperationalRecord == nil || alert.LatestTransition == nil {
				continue
			}
			k := key{alert.OperationalRecord.ID, alert.LatestTransition.ID}
			if prior, ok := owners[k]; ok && prior != i {
				owners[k] = -1
			} else {
				owners[k] = i
			}
		}
	}
	for _, link := range links {
		i, ok := owners[key{link.OperationalRecordID, link.TransitionID}]
		if !ok || i < 0 {
			return nil, fmt.Errorf("webhook isolation partition has an ambiguous operational link")
		}
		link = link.Clone()
		link.NotificationID = ids[i]
		link.DeliveryState = operationaltrust.NotificationQueued
		link.AttemptedAt = nil
		link.CompletedAt = nil
		result[i] = append(result[i], link)
	}
	return result, nil
}

// isolateRejectedGroupedWebhook atomically bisects a grouped webhook queue row
// rejected with a payload-rejection HTTP status (400/413/422) into two fresh
// pending child rows and marks the rejected parent row cancelled. Each child
// inherits the parent's snapshotted config, retry budget, created_at ordering,
// and receipt epoch, and carries only its own alerts and operational links.
// Splitting stops cleanly once a batch is a singleton or the per-root split cap
// (maxWebhookIsolationChildren) is reached, so globally broken endpoints cannot
// fan out unboundedly.
func (nq *NotificationQueue) isolateRejectedGroupedWebhook(notif *QueuedNotification, errorMsg string) (bool, error) {
	if nq == nil || nq.db == nil || notif == nil || notif.ProviderAcceptedAt != nil {
		return false, nil
	}
	baseType, _ := normalizeQueueType(notif.Type)
	if baseType != "webhook" {
		return false, nil
	}
	compacted := compactAlerts(notif.Alerts)
	if len(compacted) < 2 || hasRehearsalAlert(compacted) {
		return false, nil
	}
	batches, ok := splitAlertBatch(compacted)
	if !ok {
		return false, nil
	}

	rootID := webhookIsolationRootID(notif.ID)
	prefix := rootID + webhookIsolationIDMarker
	upper := rootID + webhookIsolationIDRangeUpper

	nq.mu.Lock()
	isolated, err := nq.isolateRejectedGroupedWebhookLocked(notif, batches, prefix, upper, errorMsg)
	nq.mu.Unlock()
	if err != nil || !isolated {
		return false, err
	}

	select {
	case nq.notifyChan <- struct{}{}:
	default:
	}
	return true, nil
}

func (nq *NotificationQueue) isolateRejectedGroupedWebhookLocked(
	notif *QueuedNotification,
	batches [][]*alerts.Alert,
	prefix, upper string,
	errorMsg string,
) (bool, error) {
	ack, err := nq.providerAcknowledgedAtLocked(notif.ID)
	if err != nil {
		return false, err
	}
	if ack != nil {
		return false, nil
	}

	tx, err := nq.db.Begin()
	if err != nil {
		return false, fmt.Errorf("begin webhook isolation partition: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var childCount int
	if err := tx.QueryRow(
		`SELECT COUNT(*) FROM notification_queue WHERE id >= ? AND id < ?`,
		prefix, upper,
	).Scan(&childCount); err != nil {
		return false, fmt.Errorf("count webhook isolation children: %w", err)
	}
	if childCount+len(batches) > maxWebhookIsolationChildren {
		return false, nil
	}

	var rawLinks string
	if err := tx.QueryRow(
		`SELECT operational_links FROM notification_queue WHERE id = ? AND status = 'sending'`,
		notif.ID,
	).Scan(&rawLinks); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("read webhook isolation parent links: %w", err)
	}
	var parentLinks []operationaltrust.NotificationLink
	if err := json.Unmarshal([]byte(rawLinks), &parentLinks); err != nil {
		return false, fmt.Errorf("decode webhook isolation parent links: %w", err)
	}

	childIDs := make([]string, len(batches))
	for i := range batches {
		childIDs[i] = prefix + uuid.NewString()
	}
	childLinks, err := partitionIsolatedWebhookLinks(parentLinks, batches, childIDs)
	if err != nil {
		return false, err
	}

	now := time.Now()
	if nq.now != nil {
		now = nq.now()
	}
	cancelledLinks := transitionNotificationLinks(parentLinks, operationaltrust.NotificationCancelled, now)
	cancelledLinksJSON, err := json.Marshal(cancelledLinks)
	if err != nil {
		return false, fmt.Errorf("encode cancelled webhook isolation links: %w", err)
	}

	nowUnix := now.Unix()
	result, err := tx.Exec(`
		UPDATE notification_queue
		SET status = 'cancelled',
		    last_attempt = ?,
		    last_error = ?,
		    completed_at = ?,
		    next_retry_at = NULL,
		    operational_links = ?
		WHERE id = ? AND status = 'sending'
	`, nowUnix, errorMsg, nowUnix, string(cancelledLinksJSON), notif.ID)
	if err != nil {
		return false, fmt.Errorf("cancel parent webhook isolation row: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("read parent webhook isolation update count: %w", err)
	}
	if affected == 0 {
		return false, nil
	}

	for i, batch := range batches {
		alertsJSON, err := json.Marshal(batch)
		if err != nil {
			return false, fmt.Errorf("encode webhook isolation child alerts: %w", err)
		}
		linksJSON, err := json.Marshal(childLinks[i])
		if err != nil {
			return false, fmt.Errorf("encode webhook isolation child links: %w", err)
		}
		if _, err := tx.Exec(`
			INSERT INTO notification_queue
				(id, type, method, status, alerts, operational_links, config, attempts,
				 max_attempts, last_attempt, last_error, created_at, next_retry_at,
				 completed_at, payload_bytes, receipt_epoch)
			SELECT ?, type, ?, 'pending', ?, ?, config, 0,
			       max_attempts, NULL, NULL, created_at, NULL,
			       NULL, payload_bytes, receipt_epoch
			FROM notification_queue WHERE id = ?
		`, childIDs[i], webhookIsolatedMethod, string(alertsJSON), string(linksJSON), notif.ID); err != nil {
			return false, fmt.Errorf("insert webhook isolation child row: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit webhook isolation partition: %w", err)
	}

	completedAt := now
	notif.Status = QueueStatusCancelled
	notif.CompletedAt = &completedAt
	notif.Links = cancelledLinks
	return true, nil
}
