package notifications

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rs/zerolog/log"
)

// restoredGroupDelay is the least time a restored group waits, so an alert that
// recovered while Pulse was down can clear on the first poll instead of sending.
const restoredGroupDelay = 10 * time.Second

// An accepted alert waits in memory for its group. The alert manager already
// counts it as sent, so a killed process would lose it for good. This table
// keeps a copy until the group is handed to the delivery queue.
const pendingFiringSchema = `
	CREATE TABLE IF NOT EXISTS notification_pending_firing (
		alert_id TEXT NOT NULL,
		alert_start_nanos INTEGER NOT NULL,
		alert TEXT NOT NULL,
		reminder BOOLEAN NOT NULL,
		deadline_nanos INTEGER NOT NULL,
		saved_seq INTEGER NOT NULL,
		PRIMARY KEY (alert_id, alert_start_nanos)
	);
`

func (nq *NotificationQueue) savePendingFiring(alert *alerts.Alert, deadline time.Time) error {
	if _, known := pendingFiringKey(alert); !known || rehearsalID(alert) != "" {
		return nil
	}
	snapshot, err := json.Marshal(alert)
	if err != nil {
		return fmt.Errorf("marshal pending alert: %w", err)
	}
	nq.mu.Lock()
	defer nq.mu.Unlock()
	_, err = nq.db.Exec(`
		INSERT INTO notification_pending_firing (alert_id, alert_start_nanos, alert, reminder, deadline_nanos, saved_seq)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(alert_id, alert_start_nanos) DO UPDATE SET
			alert = excluded.alert,
			reminder = reminder OR excluded.reminder,
			saved_seq = excluded.saved_seq`,
		alert.ID, alert.StartTime.UnixNano(), string(snapshot), alert.Reminder, deadline.UnixNano(), nq.pendingFiringSeq.Add(1))
	return err
}

// loadPendingFiringSeq continues the numbering of copies a killed process left.
func (nq *NotificationQueue) loadPendingFiringSeq() error {
	var last int64
	if err := nq.db.QueryRow(`SELECT COALESCE(MAX(saved_seq), 0) FROM notification_pending_firing`).Scan(&last); err != nil {
		return err
	}
	nq.pendingFiringSeq.Store(last)
	return nil
}

// lastPendingFiring numbers the newest copy. Read it when a group leaves the
// buffer, then pass it to forgetPendingFiring.
func (nq *NotificationQueue) lastPendingFiring() int64 {
	if nq == nil {
		return 0
	}
	return nq.pendingFiringSeq.Load()
}

// forgetPendingFiring drops the copies of alerts that left the buffer. A copy
// saved after last belongs to the next group and stays.
func (nq *NotificationQueue) forgetPendingFiring(taken []*alerts.Alert, last int64) {
	if nq == nil {
		return
	}
	nq.mu.Lock()
	defer nq.mu.Unlock()
	for _, alert := range taken {
		if _, known := pendingFiringKey(alert); !known {
			continue
		}
		if _, err := nq.db.Exec(`DELETE FROM notification_pending_firing WHERE alert_id = ? AND alert_start_nanos = ? AND saved_seq <= ?`,
			alert.ID, alert.StartTime.UnixNano(), last); err != nil {
			log.Error().Err(err).Str("alertID", alert.ID).Msg("Failed to drop the saved copy of a grouped alert; it may be sent again after a restart")
		}
	}
}

// cancelPendingFiring drops the copies of one alert, or of one occurrence of it.
func (nq *NotificationQueue) cancelPendingFiring(alertID string, start *time.Time) error {
	nq.mu.Lock()
	defer nq.mu.Unlock()
	if start == nil {
		_, err := nq.db.Exec(`DELETE FROM notification_pending_firing WHERE alert_id = ?`, alertID)
		return err
	}
	_, err := nq.db.Exec(`DELETE FROM notification_pending_firing WHERE alert_id = ? AND alert_start_nanos = ?`, alertID, start.UnixNano())
	return err
}

func (nq *NotificationQueue) clearPendingFiring() error {
	nq.mu.Lock()
	defer nq.mu.Unlock()
	_, err := nq.db.Exec(`DELETE FROM notification_pending_firing`)
	return err
}

func (nq *NotificationQueue) pendingFiring() ([]*alerts.Alert, time.Time, error) {
	nq.mu.Lock()
	defer nq.mu.Unlock()
	rows, err := nq.db.Query(`SELECT alert, reminder, deadline_nanos FROM notification_pending_firing ORDER BY saved_seq`)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer rows.Close()
	var pending []*alerts.Alert
	var deadline time.Time
	for rows.Next() {
		var snapshot string
		var reminder bool
		var deadlineNanos int64
		if err := rows.Scan(&snapshot, &reminder, &deadlineNanos); err != nil {
			return nil, time.Time{}, err
		}
		var alert alerts.Alert
		if err := json.Unmarshal([]byte(snapshot), &alert); err != nil {
			log.Error().Err(err).Msg("Skipping an unreadable saved alert")
			continue
		}
		alert.Reminder = reminder
		pending = append(pending, &alert)
		if at := time.Unix(0, deadlineNanos); deadline.IsZero() || at.Before(deadline) {
			deadline = at
		}
	}
	return pending, deadline, rows.Err()
}

// restorePendingFiring puts back the group a killed process never sent. An
// ordinary stop hands its group to the queue instead and leaves nothing here.
func (n *NotificationManager) restorePendingFiring() {
	n.mu.RLock()
	queue, lifecycle := n.queue, n.occurrenceLifecycle
	n.mu.RUnlock()
	if queue == nil {
		return
	}
	last := queue.lastPendingFiring()
	pending, deadline, err := queue.pendingFiring()
	if err != nil {
		log.Error().Err(err).Msg("Failed to read the alerts Pulse had accepted before it stopped")
		return
	}
	if lifecycle != nil {
		// The recovery was saved, but the kill came before it reached this copy.
		recovered := func(alert *alerts.Alert) bool {
			return lifecycle(alert.ID, alert.StartTime).State == alerts.NotificationOccurrenceResolved
		}
		for _, alert := range pending {
			if recovered(alert) {
				queue.forgetPendingFiring([]*alerts.Alert{alert}, last)
			}
		}
		pending = slices.DeleteFunc(pending, recovered)
	}
	if len(pending) == 0 {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.enabled || !n.lifecycle.accepting() {
		return
	}
	// New alerts join this group, so a clock that was wrong when the deadline
	// was saved may not hold it back longer than an ordinary group.
	now := time.Now()
	if latest := now.Add(n.groupWindow); deadline.After(latest) {
		deadline = latest
	}
	if earliest := now.Add(restoredGroupDelay); deadline.Before(earliest) {
		deadline = earliest
	}
	for _, alert := range pending {
		n.addPendingFiringAlertLocked(alert)
	}
	if n.groupTimer == nil {
		n.startGroupTimerLocked(deadline)
	}
	log.Info().Int("alertCount", len(pending)).Msg("Restored alerts that were waiting to be sent when Pulse stopped")
}

// savePendingFiring saves an alert that is about to join a group. A failure
// only costs the protection against a killed process, so delivery continues.
func (n *NotificationManager) savePendingFiring(queue *NotificationQueue, alert *alerts.Alert, options alertSendOptions) bool {
	n.mu.RLock()
	grouped := !options.immediate && n.enabled && n.groupingEnabled && n.groupWindow > 0
	deadline := n.groupDeadline
	if deadline.IsZero() {
		deadline = time.Now().Add(n.groupWindow)
	}
	n.mu.RUnlock()
	if !grouped {
		return false
	}
	if err := queue.savePendingFiring(alert, deadline); err != nil {
		log.Error().Err(err).Str("alertID", alert.ID).Msg("Failed to save a grouped alert; it would be lost if Pulse were killed before sending it")
		return false
	}
	return true
}

func (n *NotificationManager) startGroupTimerLocked(deadline time.Time) {
	n.groupDeadline = deadline
	n.groupTimer = time.AfterFunc(time.Until(deadline), n.sendGroupedAlerts)
}
