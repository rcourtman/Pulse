package notifications

import (
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rs/zerolog/log"
)

// unsavedReceipt remembers a direct send that the queue database could not
// record, for example on a full disk. Without it the alert would never get its
// recovery message. It lasts until it can be saved, or until Pulse stops.
type unsavedReceipt struct {
	alert       *alerts.Alert
	destination string
	epoch       string
	deliveredAt time.Time
	recipients  emailRecipientSet
}

func (n *NotificationManager) keepUnsavedReceipt(alert *alerts.Alert, destination, epoch string, deliveredAt time.Time, recipients emailRecipientSet) {
	key := notificationDeliveryReceiptKey(alert, destination)
	if key == "" {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.unsavedReceipts == nil {
		n.unsavedReceipts = make(map[string]unsavedReceipt)
	}
	known, found := n.unsavedReceipts[key]
	if found && known.epoch == epoch {
		recipients = recipients.including(known.recipients, true)
		if notificationSeverityRank(known.alert.Level) > notificationSeverityRank(alert.Level) {
			alert = known.alert
		}
	}
	n.unsavedReceipts[key] = unsavedReceipt{alert, destination, epoch, deliveredAt, recipients}
}

func (n *NotificationManager) unsavedReceiptFor(alert *alerts.Alert, destination string) (unsavedReceipt, bool) {
	n.mu.RLock()
	defer n.mu.RUnlock()
	receipt, found := n.unsavedReceipts[notificationDeliveryReceiptKey(alert, destination)]
	return receipt, found
}

func (n *NotificationManager) forgetUnsavedReceipt(alert *alerts.Alert, destination string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	delete(n.unsavedReceipts, notificationDeliveryReceiptKey(alert, destination))
}

// saveUnsavedReceipts writes them once the database accepts writes again, so
// that a restart does not lose them.
func (n *NotificationManager) saveUnsavedReceipts(queue *NotificationQueue) {
	n.mu.RLock()
	waiting := make([]unsavedReceipt, 0, len(n.unsavedReceipts))
	for _, receipt := range n.unsavedReceipts {
		waiting = append(waiting, receipt)
	}
	n.mu.RUnlock()
	for _, receipt := range waiting {
		if err := n.saveUnsavedReceipt(queue, receipt); err != nil {
			return
		}
	}
}

func (n *NotificationManager) saveUnsavedReceipt(queue *NotificationQueue, receipt unsavedReceipt) error {
	if err := queue.saveDeliveryReceipt(receipt.alert.ID, receipt.alert.StartTime, receipt.destination, receipt.deliveredAt,
		notificationSeverityRank(receipt.alert.Level), receipt.epoch, "", receipt.recipients); err != nil {
		return err
	}
	// A reminder may have reached more people while the write was in progress.
	key := notificationDeliveryReceiptKey(receipt.alert, receipt.destination)
	n.mu.Lock()
	if n.unsavedReceipts[key] == receipt {
		delete(n.unsavedReceipts, key)
	}
	n.mu.Unlock()
	return nil
}

func (n *NotificationManager) retireUnsavedReceiptsLocked(destination string) {
	for key := range n.unsavedReceipts {
		if strings.HasSuffix(key, "\x00"+destination) {
			delete(n.unsavedReceipts, key)
		}
	}
}

// canSave reports whether the database takes writes again after a message could
// not be queued. Only an actual write of a message's size can tell.
func (nq *NotificationQueue) canSave() bool {
	if !nq.saveFailed.Load() {
		return true
	}
	nq.mu.Lock()
	defer nq.mu.Unlock()
	tx, err := nq.db.Begin()
	if err != nil {
		return false
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS notification_write_check(data BLOB); INSERT INTO notification_write_check VALUES(randomblob(65536))`); err != nil {
		return false
	}
	if err := tx.Commit(); err != nil {
		return false
	}
	if _, err := nq.db.Exec(`DROP TABLE notification_write_check`); err != nil {
		log.Warn().Err(err).Msg("Could not remove the notification queue write check")
	}
	nq.saveFailed.Store(false)
	return true
}
