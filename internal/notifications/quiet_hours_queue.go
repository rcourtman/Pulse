package notifications

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rs/zerolog/log"
)

// quietHoursReplayMethod marks a row that waits for the end of quiet hours or
// of a hold on its alert. It is scheduling metadata, not the HTTP method.
const quietHoursReplayMethod = "quiet-hours-replay"

// resumedMethod marks a row that waited while delivery was off and now gives a
// fresh message about the same alert time to replace it.
const resumedMethod = "resumed"

// alertHoldRecheck is how often the queue asks whether a hold has ended.
const alertHoldRecheck = time.Minute

// Check the alert owner's holds before taking the queue or delivery locks.
// A recovery that left once must not wait for a window that began later.
func (nq *NotificationQueue) withAlertHold(notif *QueuedNotification, snapshot *quietHoursSnapshot) {
	nq.mu.RLock()
	hold := nq.alertHold
	nq.mu.RUnlock()
	_, event := normalizeQueueType(notif.Type)
	if hold == nil || notif.ProviderAcceptedAt != nil || (event == eventResolved && notif.Attempts > 0) {
		return
	}
	for _, alert := range notif.Alerts {
		key, known := pendingFiringKey(alert)
		if !known {
			continue
		}
		if state := hold(alert, event == eventResolved); state.Held {
			if snapshot.holds == nil {
				snapshot.holds = make(map[pendingFiringOccurrence]alerts.NotificationHold)
			}
			snapshot.holds[key] = state
		}
	}
}

// A fresh reading, Resume or a change of deadline can rearm a held
// row before the timer runs out. The processor checks on its usual
// tick without starting goroutines or acquiring alert locks.
type holdWatch struct {
	deadline int64
	signals  []<-chan struct{}
}

func (nq *NotificationQueue) watchHoldsLocked(id string, deadline time.Time, signals []<-chan struct{}) {
	if len(signals) == 0 {
		delete(nq.holdWatches, id)
		return
	}
	if nq.holdWatches == nil {
		nq.holdWatches = make(map[string]holdWatch)
	}
	nq.holdWatches[id] = holdWatch{deadline: deadline.Unix(), signals: signals}
}

func (nq *NotificationQueue) recheckChangedHolds(now time.Time) {
	nq.mu.Lock()
	defer nq.mu.Unlock()
	var ready []string
	for id, watch := range nq.holdWatches {
		if watch.deadline <= now.Unix() {
			delete(nq.holdWatches, id)
			continue
		}
		for _, changed := range watch.signals {
			select {
			case <-changed:
				ready = append(ready, id)
			default:
				continue
			}
			break
		}
	}
	if len(ready) == 0 {
		return
	}
	// One change can affect a whole group across many destinations.
	// Save the changes together, keeping failed rows for the next tick.
	tx, err := nq.db.Begin()
	if err != nil {
		log.Error().Err(err).Msg("Could not start rechecking held notifications")
		return
	}
	defer func() { _ = tx.Rollback() }()
	saved := ready[:0]
	for _, id := range ready {
		// Cancellation, a retry or a new deadline may own the row now.
		// Making it due only requests another full policy check.
		if _, err := tx.Exec(`UPDATE notification_queue SET next_retry_at = ?
  WHERE id = ? AND status = 'pending' AND method = ? AND next_retry_at = ?`,
			now.Unix(), id, quietHoursReplayMethod, nq.holdWatches[id].deadline); err != nil {
			log.Error().Err(err).Msg("Failed to recheck a held notification")
			continue
		}
		saved = append(saved, id)
	}
	if err := tx.Commit(); err != nil {
		log.Error().Err(err).Msg("Could not save held notification checks")
		return
	}
	for _, id := range saved {
		delete(nq.holdWatches, id)
	}
}

// A second restart drops any in-memory watches while their timer is
// still pending. Recheck untouched quiet firings once the owner and the
// live schedule are both present. Retries and grouping keep their clocks.
func (nq *NotificationQueue) restoreHoldWatches() {
	nq.mu.Lock()
	defer nq.mu.Unlock()
	if nq.alertHold == nil || nq.quietHoursPolicy == nil {
		return
	}
	now := nq.currentTime()
	// A watch can wait for at most one hold interval, rounded
	// up to whole seconds for storage. Leave longer quiet periods alone.
	latest := queueDeadline(now.Add(alertHoldRecheck))
	if _, err := nq.db.Exec(`UPDATE notification_queue SET next_retry_at = ?
  WHERE status = 'pending' AND method = ? AND next_retry_at > ? AND next_retry_at <= ?
    AND attempts = 0
    AND last_attempt IS NULL AND COALESCE(last_error, '') = '' AND type NOT LIKE '%' || ?`,
		now.Unix(), quietHoursReplayMethod, now.Unix(), latest.Unix(), queueTypeSuffixResolved); err != nil {
		log.Error().Err(err).Msg("Could not restore held notification checks")
	}
}

// setPaused holds or releases the whole queue, for the global delivery switch.
func (nq *NotificationQueue) setPaused(paused bool) {
	if nq.paused.Swap(paused) && !paused {
		nq.wake()
	}
}

func (nq *NotificationQueue) wake() {
	select {
	case nq.notifyChan <- struct{}{}:
	default:
	}
}

// postponeUntriedFirings keeps firings that nobody tried to send back until at.
func (nq *NotificationQueue) postponeUntriedFirings(at time.Time) error {
	nq.mu.Lock()
	defer nq.mu.Unlock()
	_, err := nq.db.Exec(`UPDATE notification_queue SET next_retry_at = ?, method = ?, last_error = NULLIF(last_error, ?)
  WHERE status = 'pending' AND attempts = 0 AND last_attempt IS NULL AND type NOT LIKE '%'||?
   AND COALESCE(next_retry_at, 0) < ?`, at.Unix(), resumedMethod, webhookRateHoldMessage, queueTypeSuffixResolved, at.Unix())
	return err
}

// untriedFirings returns the occurrences that have a firing nobody tried to send.
func (nq *NotificationQueue) untriedFirings() (map[pendingFiringOccurrence]struct{}, error) {
	waiting := make(map[pendingFiringOccurrence]struct{})
	if nq == nil {
		return waiting, nil
	}
	nq.mu.RLock()
	defer nq.mu.RUnlock()
	rows, err := nq.db.Query(`SELECT alerts FROM notification_queue
  WHERE status = 'pending' AND attempts = 0 AND last_attempt IS NULL AND type NOT LIKE '%'||?`, queueTypeSuffixResolved)
	if err != nil {
		return waiting, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return waiting, err
		}
		var batch []*alerts.Alert
		if err := json.Unmarshal(raw, &batch); err != nil {
			continue // Reported when the row is processed.
		}
		for _, alert := range batch {
			if key, known := pendingFiringKey(alert); known {
				waiting[key] = struct{}{}
			}
		}
	}
	return waiting, rows.Err()
}

type quietHoursSnapshot struct {
	holds    map[pendingFiringOccurrence]alerts.NotificationHold
	policy   func(*alerts.Alert, time.Time) *time.Time
	revision uint64
}

// Take the alert owner's snapshot without any notification lock. One snapshot
// covers every destination in a batch. If a save wakes the queue between this
// read and the last write, the writer must also wake rows the save missed.
func (nq *NotificationQueue) quietHoursSnapshot() quietHoursSnapshot {
	nq.mu.RLock()
	provider := nq.quietHoursPolicy
	snapshot := quietHoursSnapshot{revision: nq.quietHoursRevision}
	nq.mu.RUnlock()
	if provider != nil {
		snapshot.policy = provider()
	}
	return snapshot
}

func (nq *NotificationQueue) recheckIfScheduleChanged(revision uint64) {
	nq.mu.Lock()
	defer nq.mu.Unlock()
	if nq.quietHoursRevision == revision {
		return
	}
	if err := nq.wakeHeldLocked(); err != nil {
		log.Error().Err(err).Msg("Failed to recheck notifications queued during a schedule change")
	}
}

// recheckHeld makes held rows due, so the next pass applies the current rule. A
// row that was queued during quiet hours has no mark yet, only the time in its
// alerts, and so has every row that a version before v6.12.0 held.
func (nq *NotificationQueue) recheckHeld() error {
	if nq == nil {
		return nil
	}
	nq.mu.Lock()
	defer nq.mu.Unlock()
	nq.quietHoursRevision++
	return nq.wakeHeldLocked()
}

func (nq *NotificationQueue) wakeHeldLocked() error {
	now := nq.currentTime()
	rows, err := nq.db.Query(`SELECT id, COALESCE(method, ''), alerts FROM notification_queue
  WHERE status = 'pending' AND next_retry_at > ? AND attempts = 0 AND COALESCE(last_error, '') = ''
     OR status = 'pending' AND next_retry_at > ? AND method = ?`, now.Unix(), now.Unix(), quietHoursReplayMethod)
	if err != nil {
		return err
	}
	defer rows.Close()
	var held []string
	for rows.Next() {
		var id, method, raw string
		if err := rows.Scan(&id, &method, &raw); err != nil {
			return err
		}
		waits := method == quietHoursReplayMethod
		// A timer still owns a group even when its alerts carry an old
		// replay hint. Earlier quiet-held groups included the replay
		// timestamp in their method, so they still get the legacy check.
		grouping := method == firingGroupMethod || strings.HasPrefix(method, recoveryWindowMethod)
		if !waits && method != resumedMethod && !grouping {
			var batch []*alerts.Alert
			if json.Unmarshal([]byte(raw), &batch) == nil {
				waits = slices.ContainsFunc(batch, func(alert *alerts.Alert) bool { return alert.QuietHoursReplayAfter(now) != nil })
			}
		}
		if waits {
			held = append(held, id)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, id := range held {
		if _, err := nq.db.Exec(`UPDATE notification_queue SET next_retry_at = ? WHERE id = ? AND status = 'pending'`, now.Unix(), id); err != nil {
			return err
		}
	}
	if len(held) > 0 {
		nq.wake()
	}
	return nil
}

// prepareQuietHoursDelivery runs while the worker owns the original batch,
// before claiming a provider attempt. Reloading the row preserves cancellation
// rewrites made after GetPending. Held work keeps the original row; a mixed
// batch gets one ready child, committed atomically with the held remainder.
// A hold is scheduling, not an attempt, failure, receipt or lifecycle change.
func (nq *NotificationQueue) prepareQuietHoursDelivery(
	notif *QueuedNotification,
	snapshot quietHoursSnapshot,
) (bool, error) {
	nq.mu.Lock()
	defer nq.mu.Unlock()
	if snapshot.revision != nq.quietHoursRevision {
		// The rule changed before claim. Leave the row due and let a
		// worker take a fresh snapshot without holding the queue lock.
		nq.wake()
		return false, nil
	}
	now := nq.currentTime()
	current, err := nq.scanNotification(nq.db.QueryRow(`
  SELECT id, type, method, status, alerts, config, attempts, max_attempts,
         last_attempt, last_error, created_at, next_retry_at, completed_at,
         payload_bytes, operational_links, receipt_epoch, email_recipients
  FROM notification_queue WHERE id = ? AND status = 'pending'`, notif.ID))
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("reload quiet-hours notification: %w", err)
	}
	ack, ackErr := nq.providerAcknowledgedAtLocked(current.ID)
	if ackErr != nil {
		return false, ackErr
	}
	if ack != nil {
		current.ProviderAcceptedAt = ack
		*notif = *current
		return true, nil
	}
	// Another worker may already have postponed this row since GetPending.
	if current.NextRetryAt != nil && current.NextRetryAt.After(now) {
		return false, nil
	}
	delete(nq.holdWatches, current.ID)
	var ready, held []*alerts.Alert
	var replayAt *time.Time
	var changes []<-chan struct{}
	for _, alert := range current.Alerts {
		var at *time.Time
		key, known := pendingFiringKey(alert)
		if hold, heldNow := snapshot.holds[key]; known && heldNow {
			recheck := now.Add(alertHoldRecheck)
			if !hold.CheckBy.IsZero() && hold.CheckBy.Before(recheck) {
				if !hold.CheckBy.After(now) {
					// The deadline elapsed while the worker checked the alert.
					nq.wake()
					return false, nil
				}
				recheck = hold.CheckBy
			}
			if hold.Changed != nil {
				changes = append(changes, hold.Changed)
			}
			at = &recheck
		} else if snapshot.policy != nil {
			at = snapshot.policy(alert, now)
		}
		if at == nil || !at.After(now) {
			ready = append(ready, alert)
			continue
		}
		held = append(held, alert)
		if replayAt == nil || at.Before(*replayAt) {
			value := at.UTC()
			replayAt = &value
		}
	}
	if len(held) == 0 {
		*notif = *current
		return true, nil
	}
	deadline := queueDeadline(*replayAt)
	// A recovery group has reached its admitted grouping deadline. It must not
	// reopen that window and absorb later recoveries while quiet-held. The mark
	// also tells dropSupersededRecoveries and recheckHeld that this one waited.
	method := quietHoursReplayMethod
	if len(ready) == 0 {
		_, err := nq.db.Exec(`UPDATE notification_queue
  SET next_retry_at = ?, method = ?, last_error = NULLIF(last_error, ?) WHERE id = ? AND status = 'pending'`, deadline.Unix(), method, webhookRateHoldMessage, current.ID)
		if err != nil {
			return false, fmt.Errorf("postpone quiet-hours notification: %w", err)
		}
		nq.watchHoldsLocked(current.ID, deadline, changes)
		current.NextRetryAt = &deadline
		current.Method = method
		*notif = *current
		return false, nil
	}

	readyJSON, err := json.Marshal(ready)
	if err != nil {
		return false, fmt.Errorf("encode ready quiet-hours alerts: %w", err)
	}
	heldJSON, err := json.Marshal(held)
	if err != nil {
		return false, fmt.Errorf("encode held quiet-hours alerts: %w", err)
	}
	// Include the parent identity and exact ready payload. Restarts and duplicate
	// worker snapshots cannot generate a second child for the same partition.
	sum := sha256.Sum256(append([]byte(current.ID+"\x00"), readyJSON...))
	childID := current.ID + ":quiet:" + hex.EncodeToString(sum[:8])
	parts, err := partitionBatchLinks(current.Links, [][]*alerts.Alert{ready, held}, []string{childID, ""})
	if err != nil {
		return false, err
	}
	readyLinks, heldLinks := parts[0], parts[1]
	readyLinksJSON, err := json.Marshal(readyLinks)
	if err != nil {
		return false, fmt.Errorf("encode ready quiet-hours links: %w", err)
	}
	heldLinksJSON, err := json.Marshal(heldLinks)
	if err != nil {
		return false, fmt.Errorf("encode held quiet-hours links: %w", err)
	}

	tx, err := nq.db.Begin()
	if err != nil {
		return false, fmt.Errorf("begin quiet-hours partition: %w", err)
	}
	defer tx.Rollback()
	// Copy the admitted destination bytes and attempt budget, not the current
	// destination configuration. Previous attempts remain in the original audit
	// trail; splitting never resets the retry budget or fabricates a new audit.
	_, err = tx.Exec(`INSERT INTO notification_queue
  (id, type, method, status, alerts, operational_links, config, attempts,
   max_attempts, last_attempt, last_error, created_at, next_retry_at,
	   completed_at, payload_bytes, receipt_epoch, email_recipients)
  SELECT ?, type, method, status, ?, ?, config, attempts, max_attempts,
	       last_attempt, last_error, created_at, NULL, completed_at, payload_bytes, receipt_epoch, email_recipients
  FROM notification_queue WHERE id = ? AND status = 'pending'`, childID, string(readyJSON), string(readyLinksJSON), current.ID)
	if err != nil {
		return false, fmt.Errorf("persist ready quiet-hours partition: %w", err)
	}
	_, err = tx.Exec(`UPDATE notification_queue
  SET alerts = ?, operational_links = ?, next_retry_at = ?, method = ?, last_error = NULLIF(last_error, ?)
  WHERE id = ? AND status = 'pending'`, string(heldJSON), string(heldLinksJSON), deadline.Unix(), method, webhookRateHoldMessage, current.ID)
	if err != nil {
		return false, fmt.Errorf("persist held quiet-hours partition: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit quiet-hours partition: %w", err)
	}
	nq.watchHoldsLocked(current.ID, deadline, changes)
	if flight, owned := nq.processingNotifications[current.ID]; owned {
		delete(nq.processingNotifications, current.ID)
		nq.processingNotifications[childID] = flight
		flight.id = childID
		flight.alerts = ready
	}
	current.ID = childID
	current.Alerts = ready
	current.Links = readyLinks
	current.NextRetryAt = nil
	*notif = *current
	return true, nil
}

// enqueueHeldFiring queues a firing held by quiet hours. Reminders and
// escalations keep coming due while the hold lasts, so an occurrence already
// waiting for this destination is brought up to date in place rather than
// queued again. Otherwise the end of quiet hours would send all of them at once.
func (nq *NotificationQueue) enqueueHeldFiring(notif *QueuedNotification) error {
	nq.mu.Lock()
	var logEnqueued func()
	defer func() {
		nq.mu.Unlock()
		if logEnqueued != nil {
			logEnqueued()
		}
	}()
	reason := ""
	if notif.NextRetryAt == nil {
		reason = webhookRateHoldMessage
	}
	waiting, err := nq.waitingFiringsLocked(notif, reason)
	if err != nil {
		return err
	}
	var added []*alerts.Alert
	for _, incoming := range notif.Alerts {
		found := false
		for id, batch := range waiting {
			for i, held := range batch {
				if incoming == nil || held == nil || incoming.StartTime.IsZero() ||
					held.ID != incoming.ID || !held.StartTime.Equal(incoming.StartTime) {
					continue
				}
				found = true
				if incoming.LastSeen.Before(held.LastSeen) {
					continue
				}
				// The held message may still owe an escalation. Other
				// destinations share incoming, so only a copy may say so.
				current := *incoming
				if held.NotificationReason != "" && incoming.NotificationReason != reasonEscalation {
					current.NotificationReason = held.NotificationReason
				}
				if held.Level == incoming.Level {
					current.BackToCritical = held.BackToCritical || incoming.BackToCritical
				}
				batch[i] = &current
				if err := nq.rewritePendingAlertsLocked(id, notif.DestinationID, batch); err != nil {
					return fmt.Errorf("refresh held notification: %w", err)
				}
				// Quiet hours may have been shortened since this row was held.
				if notif.NextRetryAt != nil {
					if _, err := nq.db.Exec(`UPDATE notification_queue SET next_retry_at = MIN(next_retry_at, ?)
  WHERE id = ? AND COALESCE(method, '') != ?`, notif.NextRetryAt.Unix(), id, firingGroupMethod); err != nil {
						return fmt.Errorf("bring held notification forward: %w", err)
					}
				}
			}
		}
		if !found {
			added = append(added, incoming)
		}
	}
	if len(added) == 0 {
		return nil
	}
	notif.Alerts = added
	if notif.NextRetryAt != nil && notif.Method != firingGroupMethod {
		notif.Method = quietHoursReplayMethod
	}
	logEnqueued, err = nq.enqueueLocked(notif)
	return err
}

// waitingFiringsLocked reads the alerts of every untried, not yet due row for
// the same destination as notif, by row ID. The reason is empty for rows that
// quiet hours hold and webhookRateHoldMessage for rows that wait for a send
// slot. Call with nq.mu held.
func (nq *NotificationQueue) waitingFiringsLocked(notif *QueuedNotification, reason string) (map[string][]*alerts.Alert, error) {
	rows, err := nq.db.Query(`SELECT id, alerts FROM notification_queue
  WHERE type = ? AND config = ? AND receipt_epoch IS ? AND status = 'pending'
   AND attempts = 0 AND last_attempt IS NULL AND next_retry_at > ?
   AND COALESCE(last_error, '') = ?`,
		notif.Type, string(notif.Config), notif.ReceiptEpoch, nq.currentTime().Unix(),
		reason)
	if err != nil {
		return nil, fmt.Errorf("read held notifications: %w", err)
	}
	defer rows.Close()
	waiting := make(map[string][]*alerts.Alert)
	for rows.Next() {
		var id string
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, fmt.Errorf("scan held notification: %w", err)
		}
		var batch []*alerts.Alert
		if err := json.Unmarshal(raw, &batch); err != nil {
			return nil, fmt.Errorf("decode held notification: %w", err)
		}
		waiting[id] = batch
	}
	return waiting, rows.Err()
}

// dropSupersededRecoveries removes from a pending recovery the alerts that a later
// waiting message also reports as resolved. From a recovery that waited for quiet
// hours or a retry it also removes those whose destination has since been told
// that the same alert fired again: "resolved" would close a problem that is still
// there, and the newer firing gets its own recovery. It reports whether any alert
// is left.
func (nq *NotificationQueue) dropSupersededRecoveries(notif *QueuedNotification) (bool, error) {
	if notif.ReceiptEpoch == nil || *notif.ReceiptEpoch == "" {
		return true, nil
	}
	nq.mu.Lock()
	defer nq.mu.Unlock()
	destination := flightDestination(notif.Type, notif.Config)
	reason := "The same alert fired again before this recovery was sent"
	waited := notif.Attempts > 0 || notif.Method == quietHoursReplayMethod || (notif.LastError != nil && *notif.LastError == webhookRateHoldMessage)
	if !waited {
		// A retry of a failed message counts attempts from zero again, but the
		// audit keeps the failed ones.
		if err := nq.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM notification_audit WHERE notification_id = ?)`, notif.ID).Scan(&waited); err != nil {
			return false, fmt.Errorf("read earlier recovery attempts: %w", err)
		}
	}
	kept := make([]*alerts.Alert, 0, len(notif.Alerts))
	for _, alert := range notif.Alerts {
		if alert != nil && !alert.StartTime.IsZero() {
			accepted, err := nq.recoveryAcceptedLocked(alert, destination, *notif.ReceiptEpoch)
			if err != nil {
				return false, fmt.Errorf("check accepted recovery: %w", err)
			}
			if accepted {
				reason = "The destination already accepted this recovery"
				continue
			}
			repeated, err := nq.laterRecoveryWaitsLocked(notif, alert, destination)
			if err != nil {
				return false, fmt.Errorf("read later recoveries: %w", err)
			}
			if repeated {
				reason = "A later message says the same"
				continue
			}
			if !waited && alert.QuietHoursReplayAfter(time.Time{}) == nil {
				kept = append(kept, alert) // It did not wait.
				continue
			}
			// A receipt generation belongs to one destination.
			var superseded bool
			if err := nq.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM notification_delivery_receipts
  WHERE alert_id = ? AND alert_start_nanos > ? AND delivery_epoch = ? AND retired_at = 0)`,
				alert.ID, alert.StartTime.UnixNano(), *notif.ReceiptEpoch).Scan(&superseded); err != nil {
				return false, fmt.Errorf("read newer alert deliveries: %w", err)
			}
			if superseded {
				continue
			}
		}
		kept = append(kept, alert)
	}
	if len(kept) == len(notif.Alerts) {
		return true, nil
	}
	if len(kept) == 0 {
		return false, nq.updateNotificationStatusNoLock(notif.ID, QueueStatusCancelled, reason, time.Now())
	}
	if err := nq.rewritePendingAlertsLocked(notif.ID, notif.DestinationID, kept); err != nil {
		return false, fmt.Errorf("drop outdated recovery: %w", err)
	}
	notif.Alerts = kept
	if flight := nq.processingNotifications[notif.ID]; flight != nil {
		flight.alerts = kept
	}
	return true, nil
}

// Two clears can pass the receipt check before either begins delivery.
// Trust only an accepted event for this occurrence and destination. A later
// firing opens it again, including a direct delivery with no audit row.
// Both forms of delivery use the same durable success order.
func (nq *NotificationQueue) recoveryAcceptedLocked(alert *alerts.Alert, destination, epoch string) (bool, error) {
	var event string
	var consumed bool
	err := nq.db.QueryRow(`SELECT f.event, f.consumed FROM notification_delivery_facts f
 WHERE f.destination_key = ? AND f.delivery_epoch = ? AND f.alert_id = ? AND f.alert_start_nanos = ?
 AND NOT EXISTS (SELECT 1 FROM notification_delivery_receipts r
   WHERE r.destination_key = f.destination_key AND r.delivery_epoch = f.delivery_epoch
     AND r.alert_id = f.alert_id AND r.alert_start_nanos = f.alert_start_nanos
     AND r.success_order > f.audit_id)
 ORDER BY f.audit_id DESC LIMIT 1`, destination, epoch, alert.ID, alert.StartTime.UnixNano()).Scan(&event, &consumed)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return event == string(eventResolved) || consumed, err
}

// laterRecoveryWaitsLocked reports whether a later message for the same
// destination will also say that this occurrence is resolved.
func (nq *NotificationQueue) laterRecoveryWaitsLocked(notif *QueuedNotification, alert *alerts.Alert, destination string) (bool, error) {
	// Use the same encoding as enqueue to skip unrelated groups before
	// decoding. The exact occurrence and receiver checks below decide.
	id, err := json.Marshal(alert.ID)
	if err != nil {
		return false, err
	}
	rows, err := nq.db.Query(`SELECT alerts, config FROM notification_queue
  WHERE type = ? AND receipt_epoch = ? AND status = 'pending'
    AND rowid > (SELECT rowid FROM notification_queue WHERE id = ?)
    AND instr(alerts, ?) > 0`, notif.Type, *notif.ReceiptEpoch, notif.ID, string(id))
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw, config []byte
		if err := rows.Scan(&raw, &config); err != nil {
			return false, err
		}
		// Current and retained settings can encode defaults differently.
		// Compare the same destination the receipt belongs to.
		if flightDestination(notif.Type, config) != destination {
			continue
		}
		var batch []*alerts.Alert
		if json.Unmarshal(raw, &batch) != nil {
			continue
		}
		for _, later := range batch {
			if later != nil && later.ID == alert.ID && later.StartTime.Equal(alert.StartTime) {
				return true, nil
			}
		}
	}
	return false, rows.Err()
}

// enqueueFiring admits a firing that may go out now and drops the same alert
// from messages that quiet hours still hold for its destination. Otherwise the
// held warning would follow the critical alert it grew into.
func (nq *NotificationQueue) enqueueFiring(notif *QueuedNotification, refreshWaiting bool) error {
	enqueue := nq.Enqueue
	if refreshWaiting {
		enqueue = nq.enqueueHeldFiring
	}
	current := append([]*alerts.Alert(nil), notif.Alerts...)
	if err := enqueue(notif); err != nil {
		return err
	}
	// The new message is already queued, so a failure here must not send twice.
	err := nq.dropHeldFirings(notif, current, "")
	if err == nil && !refreshWaiting {
		// A warning that waits for a send slot can still run into quiet hours.
		// With refreshWaiting, the critical alert has already replaced it.
		var critical []*alerts.Alert
		for _, alert := range current {
			if alert != nil && alert.Level == alerts.AlertLevelCritical {
				critical = append(critical, alert)
			}
		}
		err = nq.dropHeldFirings(notif, critical, webhookRateHoldMessage)
	}
	if err != nil {
		log.Error().Err(err).Msg("Failed to drop an outdated notification held by quiet hours")
	}
	return nil
}

// dropHeldFirings removes the current alerts from rows that wait for the given
// reason (see waitingFiringsLocked). A reminder never replaces a message that
// waits for a send slot, or frequent reminders could keep pushing it back.
func (nq *NotificationQueue) dropHeldFirings(notif *QueuedNotification, current []*alerts.Alert, reason string) error {
	nq.mu.Lock()
	defer nq.mu.Unlock()
	held, err := nq.waitingFiringsLocked(notif, reason)
	if err != nil {
		return err
	}
	for id, batch := range held {
		kept := make([]*alerts.Alert, 0, len(batch))
		for _, alert := range batch {
			sentNow := slices.ContainsFunc(current, func(other *alerts.Alert) bool {
				return alert != nil && other != nil && !other.StartTime.IsZero() &&
					alert.ID == other.ID && alert.StartTime.Equal(other.StartTime) &&
					(reason == "" || alert.Level != other.Level)
			})
			if !sentNow {
				kept = append(kept, alert)
			}
		}
		switch len(kept) {
		case len(batch):
			continue
		case 0:
			err = nq.updateNotificationStatusNoLock(id, QueueStatusCancelled, "A newer message about this alert was sent", time.Now())
		default:
			err = nq.rewritePendingAlertsLocked(id, notif.DestinationID, kept)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
