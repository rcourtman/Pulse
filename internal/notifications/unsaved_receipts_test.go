package notifications

import (
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// On a full disk alerts are sent directly. The receiver must still hear that
// such an alert ended, before and after there is space again, and Pulse must
// not call its delivery healthy meanwhile.
func TestAlertSentWhileNothingCanBeSavedStillGetsItsRecovery(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var got []string
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Event  string          `json:"event"`
			Alert  *alerts.Alert   `json:"alert"`
			Alerts []*alerts.Alert `json:"alerts"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		defer mu.Unlock()
		for _, alert := range append(body.Alerts, body.Alert) {
			if alert != nil {
				kind := "new "
				if body.Event == "resolved" {
					kind = "resolved "
				}
				got = append(got, kind+alert.ID)
			}
		}
	}))
	dir := t.TempDir()
	hook := WebhookConfig{ID: "hook", Name: "hook", URL: server.URL, Enabled: true, Service: "generic"}
	n := continuityManager(t, dir, hook)
	n.SetNotifyOnResolve(true)
	writable := func(on bool) {
		mode := "ON"
		if on {
			mode = "OFF"
		}
		_, err := n.GetQueue().db.Exec(`PRAGMA query_only = ` + mode)
		require.NoError(t, err)
	}
	arrives := func(want ...string) {
		t.Helper()
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			mu.Lock()
			defer mu.Unlock()
			require.Equal(c, want, got)
		}, 10*time.Second, 10*time.Millisecond)
	}
	alert := func(id string) *alerts.Alert {
		return &alerts.Alert{ID: id, Type: "raid", Level: alerts.AlertLevelCritical, ResourceName: id, Message: "Bad", StartTime: time.Now()}
	}
	resolve := func(alert *alerts.Alert) {
		n.CancelResolvedAlert(alert)
		n.SendResolvedAlert(&alerts.ResolvedAlert{Alert: alert, ResolvedTime: time.Now()})
	}
	require.True(t, n.DeliveryHealth().Healthy)

	writable(false)
	first, second, third := alert("first"), alert("second"), alert("third")
	n.SendAlert(first)
	arrives("new first")
	n.SendAlert(second)
	arrives("new first", "new second")
	n.SendAlert(third)
	arrives("new first", "new second", "new third")
	health := n.DeliveryHealth()
	require.Equal(t, DeliveryUnavailable, health.Status)
	require.Equal(t, []string{"notification_storage_unsettled"}, health.ReasonCodes)
	resolve(first)
	arrives("new first", "new second", "new third", "resolved first")

	writable(true)
	resolve(second)
	arrives("new first", "new second", "new third", "resolved first", "resolved second")
	require.Eventually(t, func() bool { return n.DeliveryHealth().Healthy }, 10*time.Second, 10*time.Millisecond)

	// The receipt is saved by now, so a restart does not lose the recovery.
	n.Stop()
	n = continuityManager(t, dir, hook)
	n.SetNotifyOnResolve(true)
	resolve(third)
	arrives("new first", "new second", "new third", "resolved first", "resolved second", "resolved third")
	// The first two already recovered, one directly, the other via the queue.
	resolve(first)
	resolve(second)
	awaitQueueIdle(t, n.GetQueue())
	mu.Lock()
	defer mu.Unlock()
	require.Len(t, got, 6)
}

func TestEmailReceiptClosesOnceAfterDirectDelivery(t *testing.T) {
	t.Parallel()
	for _, flush := range []bool{false, true} {
		name := "without health check"
		if flush {
			name = "with health check and restart"
		}
		t.Run(name, func(t *testing.T) {
			cfg, accepted := partialSMTPReceiver(t)
			cfg.To = []string{"ops@example.test", "gone@example.test"}
			dir := t.TempDir()
			open := func() *NotificationManager {
				m := deferredContinuityManager(t, dir)
				require.NoError(t, m.SetEmailConfig(cfg))
				require.NoError(t, m.StartQueueProcessing())
				return m
			}
			m := open()
			q := m.GetQueue()
			_, err := q.db.Exec(`CREATE TRIGGER reject_job BEFORE INSERT ON notification_queue
				BEGIN SELECT RAISE(ABORT,'synthetic queue failure'); END;
				CREATE TRIGGER reject_receipt BEFORE INSERT ON notification_delivery_receipts
				BEGIN SELECT RAISE(ABORT,'synthetic projection failure'); END`)
			require.NoError(t, err)
			a := isolationLinkedAlert("direct", "Disk full", time.Now())
			configured := m.GetEmailConfig()
			key := notificationDeliveryDestinationKey(notificationDeliveryJob{Type: "email", EmailConfig: &configured})
			m.SendAlert(a)
			require.Eventually(t, func() bool {
				_, ok := m.unsavedReceiptFor(a, key)
				return ok
			}, 10*time.Second, 5*time.Millisecond)
			require.Len(t, accepted, 1)
			snapshot, found := m.unsavedReceiptFor(a, key)
			require.True(t, found)
			if flush {
				// Generic writes work, but the actual receipt is still blocked.
				health := m.DeliveryHealth()
				assert.Equal(t, DeliveryUnavailable, health.Status)
				assert.Equal(t, []string{"notification_storage_unsettled"}, health.ReasonCodes)
			}
			_, err = q.db.Exec("DROP TRIGGER reject_job; DROP TRIGGER reject_receipt")
			require.NoError(t, err)
			resolution := &alerts.ResolvedAlert{Alert: a, ResolvedTime: time.Now()}
			m.CancelResolvedAlert(a)
			m.SendResolvedAlert(resolution)
			awaitQueueIdle(t, q)
			require.Len(t, accepted, 2)
			if flush {
				// A health check that started before recovery must not recreate
				// the consumed receipt even after storage becomes writable.
				require.NoError(t, m.saveUnsavedReceipt(q, snapshot))
				require.True(t, m.DeliveryHealth().Healthy)
				m.Stop()
				m = open()
			}
			// Another reconciliation of the same clear cannot earn a second recovery.
			m.SendResolvedAlert(resolution)
			awaitQueueIdle(t, m.GetQueue())
			require.Len(t, accepted, 2)
			_, pending := m.unsavedReceiptFor(a, key)
			require.False(t, pending)
		})
	}
}

func TestDirectRecoveryLeavesOtherReceiptsAlone(t *testing.T) {
	t.Parallel()
	m := deferredContinuityManager(t, t.TempDir())
	cfg, _ := partialSMTPReceiver(t)
	cfg.To = []string{"ops@example.test"}
	require.NoError(t, m.SetEmailConfig(cfg))
	cfg = m.GetEmailConfig()
	a := isolationLinkedAlert("first", "Disk full", time.Now())
	b := isolationLinkedAlert("first", "Disk full", a.StartTime.Add(time.Second))
	job := m.bindDeliveryEpochs([]notificationDeliveryJob{{
		Type: "email", Event: eventAlert, EmailConfig: &cfg, Alerts: []*alerts.Alert{a},
	}})[0]
	key := notificationDeliveryDestinationKey(job)
	m.keepUnsavedReceipt(a, key, "replacement", time.Now(), "")
	m.keepUnsavedReceipt(b, key, job.ReceiptEpoch, time.Now(), "")
	job.Event = eventResolved
	require.NoError(t, m.recordSuccessfulDelivery(job, time.Now()))
	receipt, found := m.unsavedReceiptFor(a, key)
	require.True(t, found)
	require.Equal(t, "replacement", receipt.epoch)
	_, found = m.unsavedReceiptFor(b, key)
	require.True(t, found)
}

func TestDirectRecoveryPersistsOtherReceiptsWhenOneWriteFails(t *testing.T) {
	t.Parallel()
	m := deferredContinuityManager(t, t.TempDir())
	cfg, _ := partialSMTPReceiver(t)
	cfg.To = []string{"ops@example.test"}
	require.NoError(t, m.SetEmailConfig(cfg))
	cfg = m.GetEmailConfig()
	a := isolationLinkedAlert("blocked", "Disk full", time.Now())
	b := isolationLinkedAlert("peer", "CPU high", time.Now())
	job := m.bindDeliveryEpochs([]notificationDeliveryJob{{
		Type: "email", Event: eventAlert, EmailConfig: &cfg, Alerts: []*alerts.Alert{a, b},
	}})[0]
	key := notificationDeliveryDestinationKey(job)
	q := m.GetQueue()
	_, err := q.db.Exec(`CREATE TRIGGER block_one BEFORE INSERT ON notification_delivery_receipts
		WHEN NEW.alert_id = 'blocked' BEGIN SELECT RAISE(ABORT,'one receipt unavailable'); END`)
	require.NoError(t, err)
	for _, alert := range job.Alerts {
		m.keepUnsavedReceipt(alert, key, job.ReceiptEpoch, time.Now(), "")
	}
	require.Equal(t, DeliveryUnavailable, m.DeliveryHealth().Status)
	_, waiting := m.unsavedReceiptFor(a, key)
	require.True(t, waiting)
	_, waiting = m.unsavedReceiptFor(b, key)
	require.False(t, waiting)
	saved, err := q.HasDeliveryReceipt(b.ID, b.StartTime, key)
	require.NoError(t, err)
	require.True(t, saved)
	_, err = q.db.Exec("DROP TRIGGER block_one")
	require.NoError(t, err)
	require.True(t, m.DeliveryHealth().Healthy)
	saved, err = q.HasDeliveryReceipt(a.ID, a.StartTime, key)
	require.NoError(t, err)
	require.True(t, saved)
}

func TestDirectRecoveryRefreshUpdatesMonitoring(t *testing.T) {
	t.Parallel()
	for _, probe := range []bool{false, true} {
		name := "unsaved receipt"
		if probe {
			name = "storage probe"
		}
		t.Run(name, func(t *testing.T) {
			m := deferredContinuityManager(t, t.TempDir())
			q := m.GetQueue()
			a := isolationLinkedAlert("storage", "CPU high", time.Now())
			if probe {
				q.saveFailed.Store(true)
			} else {
				cfg, _ := partialSMTPReceiver(t)
				cfg.To = []string{"ops@example.test"}
				require.NoError(t, m.SetEmailConfig(cfg))
				cfg = m.GetEmailConfig()
				job := m.bindDeliveryEpochs([]notificationDeliveryJob{{
					Type: "email", Event: eventAlert, EmailConfig: &cfg, Alerts: []*alerts.Alert{a},
				}})[0]
				m.keepUnsavedReceipt(a, notificationDeliveryDestinationKey(job), job.ReceiptEpoch, time.Now(), "")
			}
			_, err := q.db.Exec("PRAGMA query_only = ON")
			require.NoError(t, err)
			var changes []DeliveryHealth
			q.SetDeliveryHealthChangedCallback(func() {
				changes = append(changes, m.DeliveryHealth())
			})
			stats, err := m.GetQueueStats()
			require.NoError(t, err)
			require.Positive(t, stats["settlement_pending"])
			require.Empty(t, changes)
			_, err = q.db.Exec("PRAGMA query_only = OFF")
			require.NoError(t, err)
			for range 2 {
				stats, err = m.GetQueueStats()
				require.NoError(t, err)
				require.Zero(t, stats["settlement_pending"])
			}
			require.Len(t, changes, 1)
			require.True(t, changes[0].Healthy)
			// A timer-driven monitoring read already projects the change.
			q.saveFailed.Store(true)
			require.True(t, m.DeliveryHealth().Healthy)
			require.Len(t, changes, 1)
		})
	}
}

func TestDirectRecoverySignalsFailedWriteWithoutOtherDestinations(t *testing.T) {
	t.Parallel()
	m := deferredContinuityManager(t, t.TempDir())
	cfg, _ := partialSMTPReceiver(t)
	cfg.To = []string{"ops@example.test"}
	require.NoError(t, m.SetEmailConfig(cfg))
	require.NoError(t, m.StartQueueProcessing())
	q := m.GetQueue()
	_, err := q.db.Exec("PRAGMA query_only = ON")
	require.NoError(t, err)
	updates := make(chan DeliveryHealth, 1)
	q.SetDeliveryHealthChangedCallback(func() {
		health := m.DeliveryHealth()
		select {
		case updates <- health:
		default:
		}
	})
	a := isolationLinkedAlert("only", "Disk full", time.Now())
	m.SendAlert(a)
	select {
	case health := <-updates:
		require.Equal(t, []string{"notification_storage_unsettled"}, health.ReasonCodes)
	case <-time.After(5 * time.Second):
		t.Fatal("no storage warning after direct delivery")
	}
	_, err = q.db.Exec("PRAGMA query_only = OFF")
	require.NoError(t, err)
	_, err = m.GetQueueStats()
	require.NoError(t, err)
	select {
	case health := <-updates:
		require.True(t, health.Healthy)
	default:
		t.Fatal("refresh left the storage warning active")
	}
}

func TestDirectRecoveryRemembersAcceptanceUntilWritesResume(t *testing.T) {
	t.Parallel()
	for _, reboot := range []bool{false, true} {
		name := "while writes are blocked"
		if reboot {
			name = "after writes resume and restart"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			cfg, accepted := partialSMTPReceiver(t)
			cfg.To = []string{"ops@example.test"}
			open := func() *NotificationManager {
				m := deferredContinuityManager(t, dir)
				require.NoError(t, m.SetEmailConfig(cfg))
				require.NoError(t, m.StartQueueProcessing())
				return m
			}
			m := open()
			q := m.GetQueue()
			a := isolationLinkedAlert("disk", "Disk full", time.Now())
			m.SendAlert(a)
			awaitQueueIdle(t, q)
			require.Len(t, accepted, 1)
			_, err := q.db.Exec("PRAGMA query_only = ON")
			require.NoError(t, err)
			clear := &alerts.ResolvedAlert{Alert: a, ResolvedTime: time.Now()}
			m.CancelResolvedAlert(a)
			m.SendResolvedAlert(clear)
			require.Eventually(t, func() bool {
				q.mu.RLock()
				defer q.mu.RUnlock()
				return len(accepted) >= 2 && len(q.processingNotifications) == 0
			}, 5*time.Second, 5*time.Millisecond)
			require.Len(t, accepted, 2)
			require.False(t, m.DeliveryHealth().Healthy)
			if !reboot {
				// Reconciliation must not send again while storage is still read-only.
				m.SendResolvedAlert(clear)
				m.Stop()
				require.Len(t, accepted, 2)
				return
			}
			_, err = q.db.Exec("PRAGMA query_only = OFF")
			require.NoError(t, err)
			require.True(t, m.DeliveryHealth().Healthy)
			m.Stop()
			m = open()
			m.SendResolvedAlert(clear)
			awaitQueueIdle(t, m.GetQueue())
			m.Stop()
			require.Len(t, accepted, 2)
		})
	}
}

func TestDirectRecoveryPreservesLaterSuccessOnStorageRepair(t *testing.T) {
	t.Parallel()
	m := deferredContinuityManager(t, t.TempDir())
	q := m.GetQueue()
	key := "webhook:test"
	epoch, err := q.activateDeliveryDestination(key, "first")
	require.NoError(t, err)
	a := isolationLinkedAlert("cpu", "High CPU", time.Now().Add(-time.Minute))
	b := isolationLinkedAlert("disk", "Full", a.StartTime)
	write := func(alert *alerts.Alert) {
		t.Helper()
		require.NoError(t, q.saveDeliveryReceipt(alert.ID, alert.StartTime, key, time.Now(), 2, epoch, "", ""))
	}
	found := func(alert *alerts.Alert) bool {
		t.Helper()
		_, _, ok, err := q.deliveryReceiptWithEpoch(alert, key)
		require.NoError(t, err)
		return ok
	}
	write(a)
	write(b)
	_, err = q.db.Exec(`CREATE TRIGGER block_deletion BEFORE DELETE ON notification_delivery_receipts
		BEGIN SELECT RAISE(ABORT,'cannot retire receipt'); END`)
	require.NoError(t, err)
	for _, alert := range []*alerts.Alert{a, b} {
		require.Error(t, q.deleteDeliveryReceiptEpoch(alert.ID, alert.StartTime, key, epoch))
		require.False(t, found(alert))
	}
	require.Equal(t, DeliveryUnavailable, m.DeliveryHealth().Status)
	// Pulse can write a new firing before the failed removal succeeds.
	write(b)
	require.True(t, found(b))
	_, err = q.db.Exec("DROP TRIGGER block_deletion")
	require.NoError(t, err)
	require.True(t, m.DeliveryHealth().Healthy)
	require.False(t, found(a))
	require.True(t, found(b))
	for alert, want := range map[*alerts.Alert]bool{a: false, b: true} {
		saved, err := q.HasDeliveryReceipt(alert.ID, alert.StartTime, key)
		require.NoError(t, err)
		require.Equal(t, want, saved)
	}
}
