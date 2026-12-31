package notifications

import (
	"slices"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

func TestEmailReceiptMatchesReorderedRecipients(t *testing.T) {
	t.Parallel()
	recipient := []string{"Z@example.test", "a@example.test", "b@example.test"}
	set := acceptedMailboxes(recipient, []string{"a@example.test"})
	require.Equal(t, emailRecipientSet("011"), set)
	manager := newEmailDeliveryManager(EmailConfig{From: "sender@example.test"},
		[]string{"On call <b@example.test>", "A@example.test", "z@example.test"})
	manager.recoveryRecipients = set
	addresses, err := manager.resolveEmailAddresses()
	require.NoError(t, err)
	require.Equal(t, []string{"b@example.test", "z@example.test"}, envelopeRecipients(addresses.to))
	require.Contains(t, formatHeaderAddresses(addresses.to), "On call")
	require.NotContains(t, formatHeaderAddresses(addresses.to), "A@example.test")
	for _, broken := range []emailRecipientSet{"10", "000", "0x1", "0001", set.including("01", true)} {
		manager.recoveryRecipients = broken
		_, err := manager.resolveEmailAddresses()
		require.Error(t, err)
		require.Equal(t, NotificationFailureConfiguration, ClassifyNotificationFailureError(err))
	}
}

func TestEmailReceiptCombinesRemindersWithinOneOccurrence(t *testing.T) {
	t.Parallel()
	for _, db := range []bool{false, true} {
		cfg := EmailConfig{Enabled: true, From: "pulse@example.test", SMTPHost: "localhost", SMTPPort: 25,
			To: []string{"c@example.test", "a@example.test", "b@example.test"}}
		m := &NotificationManager{enabled: true, emailConfig: cfg}
		if db {
			m = deferredContinuityManager(t, t.TempDir())
			require.NoError(t, m.SetEmailConfig(cfg))
		}
		cfg = m.GetEmailConfig()
		a := isolationLinkedAlert("disk", "Disk full", time.Now())
		firing := m.bindDeliveryEpochs([]notificationDeliveryJob{{
			Type: "email", Event: eventAlert, Alerts: []*alerts.Alert{a}, EmailConfig: &cfg,
		}})[0]
		recovery := notificationDeliveryJob{Type: "email", Event: eventResolved, Alerts: firing.Alerts, EmailConfig: &cfg}
		check := func(accepted, want emailRecipientSet) {
			t.Helper()
			firing.emailRecipients = accepted
			require.NoError(t, m.recordSuccessfulDelivery(firing, time.Now()))
			jobs := m.filterResolvedJobsByDeliveryReceipt([]notificationDeliveryJob{recovery})
			require.Len(t, jobs, 1)
			require.Equal(t, want, jobs[0].emailRecipients)
			require.Equal(t, firing.ReceiptEpoch, jobs[0].ReceiptEpoch)
		}
		check("001", "001")
		check("010", "011")
		check("001", "011")
		check("100", "")
		check("010", "")
		firing.Alerts[0] = isolationLinkedAlert("disk", "Disk full again", a.StartTime.Add(time.Minute))
		check("100", "100")
		check("", "")
	}
}

func TestEmailReceiptKeepsGroupedRecoveriesSeparateAfterRestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg, _ := partialSMTPReceiver(t)
	cfg.To = []string{"a@example.test", "b@example.test"}
	open := func() *NotificationManager {
		m := deferredContinuityManager(t, dir)
		require.NoError(t, m.SetEmailConfig(cfg))
		m.SetGroupingConfig(true, 120, false, false)
		return m
	}
	m := open()
	cfg = m.GetEmailConfig()
	now := time.Now()
	var list []*alerts.Alert
	for i, id := range []string{"one", "two", "three"} {
		alert := isolationLinkedAlert(id, "Disk full", now)
		list = append(list, alert)
		job := m.bindDeliveryEpochs([]notificationDeliveryJob{{
			Type: "email", Event: eventAlert, Alerts: []*alerts.Alert{alert}, EmailConfig: &cfg,
			emailRecipients: []emailRecipientSet{"10", "01", "10"}[i],
		}})[0]
		require.NoError(t, m.recordSuccessfulDelivery(job, now))
	}
	slices.Reverse(cfg.To)
	require.NoError(t, m.SetEmailConfig(cfg))
	recovery := notificationDeliveryJob{Type: "email", Event: eventResolved, Alerts: list, EmailConfig: &cfg, ResolvedAt: time.Now()}
	jobs := m.filterResolvedJobsByDeliveryReceipt([]notificationDeliveryJob{recovery})
	require.Len(t, jobs, 2)
	require.Equal(t, emailRecipientSet("10"), jobs[0].emailRecipients)
	require.Equal(t, []*alerts.Alert{list[0], list[2]}, jobs[0].Alerts)
	require.Equal(t, emailRecipientSet("01"), jobs[1].emailRecipients)
	require.Equal(t, []*alerts.Alert{list[1]}, jobs[1].Alerts)

	// Admit each occurrence separately to exercise the durable group window.
	for _, a := range list {
		recovery.Alerts = []*alerts.Alert{a}
		m.enqueueNotificationJobs(m.GetQueue(), m.filterResolvedJobsByDeliveryReceipt([]notificationDeliveryJob{recovery}))
	}
	m.Stop()
	m = open()
	q := m.GetQueue()
	rows := quietReplayRows(t, q)
	require.Len(t, rows, 2)
	for _, row := range rows {
		if row.recoveryRecipients == "01" {
			require.Len(t, row.Alerts, 1)
			require.Equal(t, list[1].ID, row.Alerts[0].ID)
			continue
		}
		require.Equal(t, emailRecipientSet("10"), row.recoveryRecipients)
		require.Len(t, row.Alerts, 2)
		_, err := q.db.Exec("UPDATE notification_queue SET status='sending' WHERE id=?", row.ID)
		require.NoError(t, err)
		split, err := q.isolateRejectedGroup(row, "too large")
		require.NoError(t, err)
		require.True(t, split)
	}
	got := make(map[string]emailRecipientSet)
	for _, row := range quietReplayRows(t, q) {
		if row.Status == QueueStatusPending {
			require.Len(t, row.Alerts, 1)
			got[row.Alerts[0].ID] = row.recoveryRecipients
		}
	}
	require.Equal(t, map[string]emailRecipientSet{list[0].ID: "10", list[1].ID: "01", list[2].ID: "10"}, got)
}

func TestEmailReceiptRestoresAcceptedAddressesBeforeSettlement(t *testing.T) {
	t.Parallel()
	cfg, accepted := partialSMTPReceiver(t)
	cfg.To = []string{"ops@example.test", "gone@example.test"}
	dir := t.TempDir()
	m := deferredContinuityManager(t, dir)
	require.NoError(t, m.SetEmailConfig(cfg))
	q := m.GetQueue()
	_, err := q.db.Exec(`CREATE TRIGGER reject_receipt BEFORE INSERT ON notification_delivery_receipts
		BEGIN SELECT RAISE(ABORT,'synthetic projection failure'); END`)
	require.NoError(t, err)
	a := isolationLinkedAlert("waiting", "Disk full", time.Now())
	m.SendAlert(a)
	require.NoError(t, m.StartQueueProcessing())
	require.Eventually(t, func() bool {
		stats, err := q.GetQueueStats()
		return err == nil && stats["settlement_pending"] == 1 && stats["sending"] == 0
	}, 10*time.Second, 5*time.Millisecond)
	require.Len(t, accepted, 1)
	m.Stop()

	m = deferredContinuityManager(t, dir)
	require.NoError(t, m.SetEmailConfig(cfg))
	cfg = m.GetEmailConfig()
	jobs := m.filterResolvedJobsByDeliveryReceipt([]notificationDeliveryJob{{
		Type: "email", Event: eventResolved, EmailConfig: &cfg, Alerts: []*alerts.Alert{a},
	}})
	require.Len(t, jobs, 1)
	require.Equal(t, emailRecipientSet("01"), jobs[0].emailRecipients)
	q = m.GetQueue()
	_, err = q.db.Exec("DROP TRIGGER reject_receipt")
	require.NoError(t, err)
	require.NoError(t, m.StartQueueProcessing())
	retryContinuitySettlementNow(t, q)
	drainContinuity(t, m)
	m.CancelResolvedAlert(a)
	m.SendResolvedAlert(&alerts.ResolvedAlert{Alert: a, ResolvedTime: time.Now()})
	awaitQueueIdle(t, q)
	require.Len(t, accepted, 2)
	log, err := m.GetDeliveryLog(time.Time{}, 10)
	require.NoError(t, err)
	require.Len(t, log, 2)
	require.Equal(t, "email_resolved", log[0].Type)
	require.Empty(t, log[0].FailureClass)
	require.Equal(t, "rejected", log[1].FailureClass)
}

func TestEmailReceiptSurvivesDirectFallback(t *testing.T) {
	t.Parallel()
	cfg, accepted := partialSMTPReceiver(t)
	cfg.To = []string{"ops@example.test", "gone@example.test"}
	m := deferredContinuityManager(t, t.TempDir())
	require.NoError(t, m.SetEmailConfig(cfg))
	cfg = m.GetEmailConfig()
	q := m.GetQueue()
	_, err := q.db.Exec(`CREATE TRIGGER reject_job BEFORE INSERT ON notification_queue
		BEGIN SELECT RAISE(ABORT,'synthetic queue failure'); END;
		CREATE TRIGGER reject_receipt BEFORE INSERT ON notification_delivery_receipts
		BEGIN SELECT RAISE(ABORT,'synthetic projection failure'); END`)
	require.NoError(t, err)
	a := isolationLinkedAlert("direct", "Disk full", time.Now())
	m.SendAlert(a)
	job := notificationDeliveryJob{Type: "email", Event: eventResolved, EmailConfig: &cfg, Alerts: []*alerts.Alert{a}}
	key := notificationDeliveryDestinationKey(job)
	require.Eventually(t, func() bool {
		_, ok := m.unsavedReceiptFor(a, key)
		return ok
	}, 10*time.Second, 5*time.Millisecond)
	require.Len(t, accepted, 1)
	check := func(want emailRecipientSet) {
		t.Helper()
		jobs := m.filterResolvedJobsByDeliveryReceipt([]notificationDeliveryJob{job})
		require.Len(t, jobs, 1)
		require.Equal(t, want, jobs[0].emailRecipients)
	}
	check("01")
	// A health check takes a snapshot just before a reminder reaches
	// the other address. Finishing that write must not erase the reminder.
	snapshot, found := m.unsavedReceiptFor(a, key)
	require.True(t, found)
	m.keepUnsavedReceipt(a, key, snapshot.epoch, time.Now(), "10")
	_, err = q.db.Exec("DROP TRIGGER reject_job; DROP TRIGGER reject_receipt")
	require.NoError(t, err)
	require.NoError(t, m.saveUnsavedReceipt(q, snapshot))
	check("")
	require.True(t, m.saveUnsavedReceipts(q))
	_, found = m.unsavedReceiptFor(a, key)
	require.False(t, found)
	check("")
}

func TestEmailReceiptUpgradesWithoutChangingEarlierDelivery(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg, _ := partialSMTPReceiver(t)
	cfg.To = []string{"ops@example.test", "gone@example.test"}
	m := deferredContinuityManager(t, dir)
	require.NoError(t, m.SetEmailConfig(cfg))
	cfg = m.GetEmailConfig()
	a := isolationLinkedAlert("old", "Disk full", time.Now())
	job := m.bindDeliveryEpochs([]notificationDeliveryJob{{
		Type: "email", Event: eventAlert, EmailConfig: &cfg, Alerts: []*alerts.Alert{a},
	}})[0]
	require.NoError(t, m.recordSuccessfulDelivery(job, time.Now()))
	job.Event = eventResolved
	m.enqueueNotificationJobs(m.GetQueue(), []notificationDeliveryJob{job})
	for _, table := range []string{"notification_delivery_facts", "notification_queue", "notification_delivery_receipts"} {
		_, err := m.GetQueue().db.Exec("ALTER TABLE " + table + " DROP COLUMN email_recipients")
		require.NoError(t, err)
	}
	m.Stop()
	m = deferredContinuityManager(t, dir)
	require.NoError(t, m.SetEmailConfig(cfg))
	rows := quietReplayRows(t, m.GetQueue())
	require.Len(t, rows, 1)
	require.Empty(t, rows[0].recoveryRecipients)
	jobs := m.filterResolvedJobsByDeliveryReceipt([]notificationDeliveryJob{job})
	require.Len(t, jobs, 1)
	require.Empty(t, jobs[0].emailRecipients)
}
