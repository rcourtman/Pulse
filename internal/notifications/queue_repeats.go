package notifications

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationaltrust"
)

type firingOccurrence struct {
	id    string
	start int64
}

func occurrenceOf(alert *alerts.Alert) (firingOccurrence, bool) {
	if alert == nil || alert.ID == "" || alert.StartTime.IsZero() {
		return firingOccurrence{}, false
	}
	return firingOccurrence{alert.ID, alert.StartTime.UnixNano()}, true
}

// announcedFiring is the message that speaks for an alert at one destination.
type announcedFiring struct {
	row   string
	alert *alerts.Alert
}

// covers reports whether a failed message has nothing left to say. A rise in
// level that the destination has not heard about is still worth sending.
func (a announcedFiring) covers(row string, alert *alerts.Alert) bool {
	return a.alert != nil && a.row != row &&
		(alert.LastSeen.Before(a.alert.LastSeen) || notificationSeverityRank(alert.Level) <= notificationSeverityRank(a.alert.Level))
}

func announce(announced map[firingOccurrence]announcedFiring, row string, batch []*alerts.Alert) {
	for _, alert := range batch {
		if key, ok := occurrenceOf(alert); ok {
			if other, found := announced[key]; !found || other.alert.LastSeen.Before(alert.LastSeen) {
				announced[key] = announcedFiring{row, alert}
			}
		}
	}
}

// withoutFirings removes only the links owned by the omitted members. Both
// slices belong to a decoded queue row and can be shortened in place.
func withoutFirings(batch []*alerts.Alert, links []operationaltrust.NotificationLink, omit func(*alerts.Alert) bool) ([]*alerts.Alert, []operationaltrust.NotificationLink) {
	kept := slices.DeleteFunc(batch, func(alert *alerts.Alert) bool {
		if alert == nil || !omit(alert) {
			return false
		}
		if alert.OperationalRecord != nil && alert.LatestTransition != nil {
			links = slices.DeleteFunc(links, func(link operationaltrust.NotificationLink) bool {
				return link.OperationalRecordID == alert.OperationalRecord.ID && link.TransitionID == alert.LatestTransition.ID
			})
		}
		return true
	})
	return kept, links
}

// A new delivery to this exact destination makes a stopped warning about
// the queue's earlier trouble obsolete, even when automatic replay is off.
// The standing alert in Pulse still describes any remaining failures.
func isDeliveryWarning(alert *alerts.Alert) bool {
	return alert.ID == alerts.SystemAlertID(alerts.NotificationDeliveryAlertType) && alert.Type == alerts.NotificationDeliveryAlertType
}

// retireObsoleteFiringsNoLock removes failed firings that a new message
// covers. A stopped delivery warning can also keep itself open after a
// real delivery, hiding the next outage. Retire it before applying replay
// limits. Preserve untried work, active retries of that warning, and any
// recovery owed. Call with nq.mu held. Count only rows dropped entirely.
func (nq *NotificationQueue) retireObsoleteFiringsNoLock(baseType, rawConfig string, announced map[firingOccurrence]announcedFiring) (int, error) {
	rows, err := nq.db.Query(`SELECT id, status, alerts, operational_links FROM notification_queue
  WHERE type = ? AND config = ? AND status IN ('failed', 'dlq', 'pending')
   AND (attempts > 0 OR EXISTS (SELECT 1 FROM notification_audit a WHERE a.notification_id = notification_queue.id))
   AND NOT EXISTS (SELECT 1 FROM notification_audit a WHERE a.notification_id = notification_queue.id AND a.success = 1)
   AND NOT EXISTS (SELECT 1 FROM notification_rehearsal_jobs j WHERE j.notification_id = notification_queue.id)`,
		baseType, rawConfig)
	if err != nil {
		return 0, fmt.Errorf("read failed notifications: %w", err)
	}
	type repeat struct {
		id     string
		reason string
		kept   []*alerts.Alert
		links  []operationaltrust.NotificationLink
	}
	var repeats []repeat
	for rows.Next() {
		var id string
		var status NotificationQueueStatus
		var raw, rawLinks []byte
		if err := rows.Scan(&id, &status, &raw, &rawLinks); err != nil {
			_ = rows.Close()
			return 0, fmt.Errorf("scan failed notification: %w", err)
		}
		var batch []*alerts.Alert
		var links []operationaltrust.NotificationLink
		if json.Unmarshal(raw, &batch) != nil || json.Unmarshal(rawLinks, &links) != nil || nq.processingNotifications[id] != nil {
			continue
		}
		reason := "A newer message about this alert was sent"
		kept, links := withoutFirings(batch, links, func(alert *alerts.Alert) bool {
			if status != QueueStatusPending && isDeliveryWarning(alert) {
				reason = "Delivery to this destination resumed"
				return true
			}
			key, ok := occurrenceOf(alert)
			return ok && announced[key].covers(id, alert)
		})
		if len(kept) < len(batch) {
			repeats = append(repeats, repeat{id, reason, kept, links})
		}
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("iterate failed notifications: %w", err)
	}
	dropped := 0
	for _, row := range repeats {
		if len(row.kept) > 0 {
			err = nq.rewriteAlertsLocked(row.id, row.kept, row.links)
		} else {
			err = nq.updateNotificationStatusNoLock(row.id, QueueStatusCancelled, row.reason, nq.currentTime())
			if err == nil {
				dropped++
			}
		}
		if err != nil {
			return dropped, fmt.Errorf("retire obsolete notification %s: %w", row.id, err)
		}
	}
	return dropped, nil
}
