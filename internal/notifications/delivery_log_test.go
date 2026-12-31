package notifications

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"syscall"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationaltrust"
	"github.com/stretchr/testify/require"
)

func TestGetDeliveryLogKeepsTheConnectionIssueAfterRestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	now := time.Now()
	q := newQuietReplayQueue(t, dir, &now)
	row := &QueuedNotification{
		ID: "network", Type: "webhook", Config: []byte(`{}`),
		Alerts: []*alerts.Alert{{ID: "cpu"}},
	}
	require.NoError(t, q.Enqueue(row))
	row.Status = QueueStatusPending
	attempts := []struct {
		err   error
		class NotificationFailureClass
		issue string
	}{
		{&net.DNSError{Err: "connection refused", IsTimeout: true}, NotificationFailureConnectivity, "dns"},
		{&net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, NotificationFailureConnectivity, "refused"},
		{context.DeadlineExceeded, NotificationFailureConnectivity, "timeout"},
		{io.EOF, NotificationFailureConnectivity, "interrupted"},
		{&webhookResponseReadError{status: 200, cause: io.ErrUnexpectedEOF}, NotificationFailureConnectivity, "interrupted"},
		{safeAppriseError("read response", io.ErrUnexpectedEOF), NotificationFailureConnectivity, "interrupted"},
		{FailWithClassAndHTTPStatus(ClassFromHTTPStatus(408), 408, 0, io.ErrUnexpectedEOF), NotificationFailureConnectivity, ""},
		{FailWithClassAndHTTPStatus(ClassFromHTTPStatus(421), 421, 0, io.ErrUnexpectedEOF), NotificationFailureConnectivity, ""},
		{FailWithClass(NotificationFailureConnectivity, errors.New("dns timeout: connection refused")), NotificationFailureConnectivity, ""},
		{FailWithClass(NotificationFailureAuthentication, io.ErrUnexpectedEOF), NotificationFailureAuthentication, ""},
		{&EmailAcceptanceUnconfirmedError{Err: io.EOF}, NotificationFailureUnknown, ""},
	}
	for i, attempt := range attempts {
		row.Attempts = i + 1
		require.NoError(t, q.RecordAuditError(row, false, fmt.Errorf("wrapped: %w", attempt.err)))
	}
	row.Status = QueueStatusSent
	row.Attempts++
	require.NoError(t, q.RecordAuditError(row, true, nil))
	require.NoError(t, q.db.Close())

	reopened := newQuietReplayQueue(t, dir, &now)
	entries, err := reopened.GetDeliveryLog(now.Add(-time.Hour), 20)
	require.NoError(t, err)
	require.Len(t, entries, len(attempts)+1)
	require.True(t, entries[0].Success)
	require.Empty(t, entries[0].ConnectionIssue)
	for _, entry := range entries[1:] {
		want := attempts[entry.Attempts-1]
		require.Equal(t, string(want.class), entry.FailureClass)
		require.Equal(t, want.issue, entry.ConnectionIssue, "attempt %d", entry.Attempts)
		require.Equal(t, "sent", entry.FollowUp)
	}
}

func TestGetDeliveryLogKeepsTheEmailRefusalAfterRestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	now := time.Now()
	q := newQuietReplayQueue(t, dir, &now)
	cfg, accepted := partialSMTPReceiver(t)
	cases := []struct {
		from, to string
		class    NotificationFailureClass
		refusal  string
	}{
		{"refused", "ops", NotificationFailureRejected, "sender"},
		{"pulse", "gone", NotificationFailureRejected, "recipient"},
		{"pulse", "banned", NotificationFailureRejected, "recipient"},
		{"pulse", "nodata", NotificationFailureRejected, "message"},
		{"pulse", "oversize", NotificationFailureRejected, "message"},
		{"pulse", "busy", NotificationFailureServerError, ""},
		{"login", "ops", NotificationFailureAuthentication, ""},
	}
	expected := make(map[string]string)
	for _, test := range cases {
		cfg.From = test.from + "@example.test"
		cfg.To = []string{test.to + "@example.test"}
		err := newEmailDeliveryManager(cfg, cfg.To).sendEmailOnceWithOptions("test", "<p>test</p>", "test", nil, "")
		require.Error(t, err)
		require.Equal(t, test.class, ClassifyNotificationFailureError(err))
		id := test.from + "-" + test.to
		expected[id] = test.refusal
		row := &QueuedNotification{
			ID: id, Type: "email", Config: []byte(`{}`),
			Alerts: []*alerts.Alert{{ID: "cpu"}},
		}
		require.NoError(t, q.Enqueue(row))
		row.Status = QueueStatusDLQ
		row.Attempts = 1
		require.NoError(t, q.RecordAuditError(row, false, fmt.Errorf("wrapped: %w", err)))
	}
	plain := &QueuedNotification{ID: "text", Type: "email", Config: []byte(`{}`)}
	require.NoError(t, q.Enqueue(plain))
	require.NoError(t, q.RecordAuditError(plain, false, FailfWithClass(NotificationFailureRejected, "MAIL FROM failed: 550")))
	require.Empty(t, accepted)
	require.NoError(t, q.db.Close())

	reopened := newQuietReplayQueue(t, dir, &now)
	entries, err := reopened.GetDeliveryLog(now.Add(-time.Hour), 20)
	require.NoError(t, err)
	require.Len(t, entries, len(cases)+1)
	for _, entry := range entries {
		body, err := json.Marshal(entry)
		require.NoError(t, err)
		var result map[string]any
		require.NoError(t, json.Unmarshal(body, &result))
		if want := expected[entry.NotificationID]; want != "" {
			require.Equal(t, want, result["emailRefusal"], "row %s", entry.NotificationID)
			require.NotContains(t, entry.ErrorMessage, "wrapped:")
			require.Regexp(t, "55[02]", entry.ErrorMessage)
		} else {
			require.NotContains(t, result, "emailRefusal")
		}
	}
}

func TestGetDeliveryLogUpgradesWithoutGuessingAtOldErrors(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	now := time.Now()
	q := newQuietReplayQueue(t, dir, &now)
	row := &QueuedNotification{ID: "old", Type: "email", Config: []byte(`{}`)}
	require.NoError(t, q.Enqueue(row))
	require.NoError(t, q.RecordAudit(row, false, "connection refused"))
	_, err := q.db.Exec("ALTER TABLE notification_audit DROP COLUMN connection_issue")
	require.NoError(t, err)
	_, err = q.db.Exec("ALTER TABLE notification_audit DROP COLUMN email_refusal")
	require.NoError(t, err)
	require.NoError(t, q.db.Close())

	reopened := newQuietReplayQueue(t, dir, &now)
	entries, err := reopened.GetDeliveryLog(now.Add(-time.Hour), 10)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.Equal(t, "connectivity", entries[0].FailureClass)
	data, err := json.Marshal(entries[0])
	require.NoError(t, err)
	require.NotContains(t, string(data), "connectionIssue")
	require.NotContains(t, string(data), "emailRefusal")
}

func TestGetDeliveryLogKeepsFailuresWithTheirLaterDisposition(t *testing.T) {
	t.Parallel()
	now := time.Now()
	q := newQuietReplayQueue(t, t.TempDir(), &now)
	read := func() []DeliveryLogEntry {
		t.Helper()
		entries, err := q.GetDeliveryLog(now.Add(-time.Hour), 20)
		require.NoError(t, err)
		return entries
	}
	row := &QueuedNotification{
		ID: "batch", Type: "webhook", Config: []byte(`{}`),
		Alerts: []*alerts.Alert{{ID: "first"}, {ID: "second"}},
	}
	require.NoError(t, q.Enqueue(row))
	row.Status, row.Attempts = QueueStatusPending, 1
	require.NoError(t, q.RecordAudit(row, false, "HTTP 503"))
	require.Empty(t, read()[0].FollowUp)
	row.Status, row.Attempts = QueueStatusDLQ, 2
	require.NoError(t, q.UpdateStatus(row.ID, QueueStatusDLQ, "HTTP 401"))
	require.NoError(t, q.RecordAudit(row, false, "HTTP 401"))
	entries := read()
	require.Equal(t, DeliveryOutcomeDeadLetter, entries[0].Outcome)
	require.Empty(t, entries[0].FollowUp)
	require.Equal(t, DeliveryOutcomeRetry, entries[1].Outcome)
	require.Equal(t, "retried", entries[1].FollowUp)

	// An operator retry can reset the attempt count before a new attempt is
	// recorded. A subsequent success does not erase either failure.
	count, err := q.RetryTerminalFailures()
	require.NoError(t, err)
	require.Equal(t, 1, count)
	require.Equal(t, "requeued", read()[0].FollowUp)
	row.Status, row.Attempts = QueueStatusSent, 1
	require.NoError(t, q.RecordAudit(row, true, ""))
	_, err = q.db.Exec("UPDATE notification_audit SET timestamp = ?", now.Unix())
	require.NoError(t, err)
	entries = read()
	require.Len(t, entries, 3)
	require.Empty(t, entries[0].FollowUp)
	require.Equal(t, "sent", entries[1].FollowUp)
	require.Equal(t, "sent", entries[2].FollowUp)
	require.Equal(t, "HTTP 401", entries[1].ErrorMessage)
	require.Equal(t, DeliveryOutcomeDeadLetter, entries[1].Outcome)
	require.Equal(t, DeliveryOutcomeRetry, entries[2].Outcome)
}

func TestGetDeliveryLogNeverClaimsAShrunkenBatchWasFullySent(t *testing.T) {
	t.Parallel()
	now := time.Now()
	q := newQuietReplayQueue(t, t.TempDir(), &now)
	row := &QueuedNotification{
		ID: "group", Type: "webhook", Config: []byte(`{}`),
		Alerts: []*alerts.Alert{{ID: "cleared"}, {ID: "still-active"}},
	}
	require.NoError(t, q.Enqueue(row))
	row.Status, row.Attempts = QueueStatusPending, 1
	require.NoError(t, q.RecordAudit(row, false, "HTTP 503"))
	_, err := q.CancelByAlertIdentifiers([]string{"cleared"})
	require.NoError(t, err)
	row.Alerts = row.Alerts[1:]
	row.Status, row.Attempts = QueueStatusSent, 2
	require.NoError(t, q.RecordAudit(row, true, ""))
	entries, err := q.GetDeliveryLog(now.Add(-time.Hour), 10)
	require.NoError(t, err)
	require.Equal(t, "retried", entries[1].FollowUp)
	require.Equal(t, []string{"cleared", "still-active"}, entries[1].AlertIDs)

	// A different notification for the same alert cannot inherit that send.
	row.ID = "other-destination"
	row.Status, row.Attempts = QueueStatusPending, 1
	require.NoError(t, q.Enqueue(row))
	require.NoError(t, q.RecordAudit(row, false, "HTTP 503"))
	_, err = q.CancelByAlertIdentifiers([]string{"still-active"})
	require.NoError(t, err)
	entries, err = q.GetDeliveryLog(now.Add(-time.Hour), 10)
	require.NoError(t, err)
	require.Equal(t, "cancelled", entries[0].FollowUp)
}

func TestGetDeliveryLogReturnsWindowedAttemptsNewestFirst(t *testing.T) {
	t.Parallel()
	nq, err := NewNotificationQueue(t.TempDir())
	if err != nil {
		t.Fatalf("NewNotificationQueue: %v", err)
	}
	defer func() { _ = nq.Stop() }()

	now := time.Now().UTC()
	sent := &QueuedNotification{
		ID:            "email-sent",
		Type:          "email",
		DestinationID: "destination:aaaa",
		Status:        QueueStatusPending,
		Alerts:        []*alerts.Alert{{ID: "disk-critical-1", StartTime: now.Add(-time.Hour)}},
		Config:        []byte(`{}`),
		CreatedAt:     now.Add(-time.Hour),
	}
	failed := &QueuedNotification{
		ID:            "webhook-dlq",
		Type:          "webhook",
		DestinationID: "webhook:wh-ops",
		Status:        QueueStatusPending,
		Alerts:        []*alerts.Alert{{ID: "vm-offline-101", Type: "disk", ResourceName: "web1", StartTime: now.Add(-time.Hour)}},
		Config:        []byte(`{}`),
		CreatedAt:     now.Add(-time.Hour),
	}
	old := &QueuedNotification{
		ID:        "email-old",
		Type:      "email",
		Status:    QueueStatusPending,
		Config:    []byte(`{}`),
		CreatedAt: now.Add(-8 * 24 * time.Hour),
	}
	for _, notif := range []*QueuedNotification{sent, failed, old} {
		if err := nq.Enqueue(notif); err != nil {
			t.Fatalf("enqueue %s: %v", notif.ID, err)
		}
	}

	old.Attempts = 1
	old.Status = QueueStatusSent
	if err := nq.RecordAudit(old, true, ""); err != nil {
		t.Fatalf("record old delivery: %v", err)
	}
	sent.Attempts = 1
	sent.Status = QueueStatusSent
	if err := nq.RecordAudit(sent, true, ""); err != nil {
		t.Fatalf("record sent delivery: %v", err)
	}
	failed.Attempts = 1
	failed.Status = QueueStatusPending
	if err := nq.RecordAudit(failed, false, "HTTP 401 Unauthorized"); err != nil {
		t.Fatalf("record retry attempt: %v", err)
	}
	failed.Attempts = 3
	failed.Status = QueueStatusDLQ
	if err := nq.RecordAudit(failed, false, "HTTP 401 Unauthorized"); err != nil {
		t.Fatalf("record dead-letter attempt: %v", err)
	}
	if _, err := nq.db.Exec(
		`UPDATE notification_audit SET timestamp = ? WHERE notification_id = ?`,
		now.Add(-8*24*time.Hour).Unix(),
		"email-old",
	); err != nil {
		t.Fatalf("age old audit row: %v", err)
	}

	entries, err := nq.GetDeliveryLog(now.Add(-7*24*time.Hour), 0)
	if err != nil {
		t.Fatalf("GetDeliveryLog: %v", err)
	}
	named := DeliveryLogAlert{ID: "vm-offline-101", Type: "disk", ResourceName: "web1"}
	if got := entries[0].Alerts; len(got) != 1 || got[0] != named {
		t.Fatalf("alerts = %+v, want %+v", got, named)
	}
	if got := entries[len(entries)-1].Alerts; len(got) != 0 {
		t.Fatalf("an alert without a name was listed: %+v", got)
	}
	if len(entries) != 3 {
		t.Fatalf("entries = %d, want 3 (windowed rows only): %#v", len(entries), entries)
	}

	deadLetter := entries[0]
	if deadLetter.NotificationID != "webhook-dlq" ||
		deadLetter.Outcome != DeliveryOutcomeDeadLetter ||
		deadLetter.DestinationID != "webhook:wh-ops" ||
		deadLetter.Attempts != 3 ||
		deadLetter.Success ||
		deadLetter.FailureClass != "authentication" {
		t.Fatalf("dead-letter entry = %#v", deadLetter)
	}
	if len(deadLetter.AlertIDs) != 1 || deadLetter.AlertIDs[0] != "vm-offline-101" ||
		deadLetter.AlertCount != 1 {
		t.Fatalf("dead-letter alerts = %#v", deadLetter)
	}

	retry := entries[1]
	if retry.NotificationID != "webhook-dlq" || retry.Outcome != DeliveryOutcomeRetry {
		t.Fatalf("retry entry = %#v", retry)
	}

	delivered := entries[2]
	if delivered.NotificationID != "email-sent" ||
		delivered.Outcome != DeliveryOutcomeSent ||
		!delivered.Success ||
		delivered.DestinationID != "destination:aaaa" ||
		delivered.FailureClass != "" ||
		delivered.ErrorMessage != "" {
		t.Fatalf("delivered entry = %#v", delivered)
	}
	if delivered.Timestamp.IsZero() {
		t.Fatalf("delivered entry has no timestamp: %#v", delivered)
	}
}

func TestGetDeliveryLogHonorsLimitAndCap(t *testing.T) {
	t.Parallel()
	nq, err := NewNotificationQueue(t.TempDir())
	if err != nil {
		t.Fatalf("NewNotificationQueue: %v", err)
	}
	defer func() { _ = nq.Stop() }()

	now := time.Now().UTC()
	notif := &QueuedNotification{
		ID:        "email-1",
		Type:      "email",
		Status:    QueueStatusPending,
		Config:    []byte(`{}`),
		CreatedAt: now,
	}
	if err := nq.Enqueue(notif); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	notif.Status = QueueStatusSent
	for i := 0; i < 3; i++ {
		notif.Attempts = i + 1
		if err := nq.RecordAudit(notif, true, ""); err != nil {
			t.Fatalf("record delivery %d: %v", i, err)
		}
	}

	entries, err := nq.GetDeliveryLog(now.Add(-time.Hour), 2)
	if err != nil {
		t.Fatalf("GetDeliveryLog: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want limit of 2", len(entries))
	}
	if entries[0].Attempts != 3 {
		t.Fatalf("newest entry = %#v, want the latest attempt first", entries[0])
	}

	if capped, err := nq.GetDeliveryLog(now.Add(-time.Hour), maxDeliveryLogEntries*10); err != nil {
		t.Fatalf("GetDeliveryLog capped: %v", err)
	} else if len(capped) != 3 {
		t.Fatalf("capped entries = %d, want all 3", len(capped))
	}
}

func TestGetDeliveryLogCanReadRetainedDeadLetterWindow(t *testing.T) {
	t.Parallel()
	nq, err := NewNotificationQueue(t.TempDir())
	if err != nil {
		t.Fatalf("NewNotificationQueue: %v", err)
	}
	defer func() { _ = nq.Stop() }()

	now := time.Now().UTC()
	notif := &QueuedNotification{
		ID:        "webhook-retained-dlq",
		Type:      "webhook",
		Status:    QueueStatusPending,
		Config:    []byte(`{}`),
		CreatedAt: now.Add(-20 * 24 * time.Hour),
	}
	if err := nq.Enqueue(notif); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	notif.Status = QueueStatusDLQ
	notif.Attempts = 3
	if err := nq.RecordAudit(notif, false, "destination unreachable"); err != nil {
		t.Fatalf("record delivery: %v", err)
	}
	if _, err := nq.db.Exec(
		`UPDATE notification_audit SET timestamp = ? WHERE notification_id = ?`,
		now.Add(-20*24*time.Hour).Unix(),
		notif.ID,
	); err != nil {
		t.Fatalf("age dead-letter audit row: %v", err)
	}

	sevenDayEntries, err := nq.GetDeliveryLog(now.Add(-7*24*time.Hour), 0)
	if err != nil {
		t.Fatalf("GetDeliveryLog seven-day window: %v", err)
	}
	if len(sevenDayEntries) != 0 {
		t.Fatalf("seven-day entries = %#v, want old dead-letter excluded", sevenDayEntries)
	}

	thirtyDayEntries, err := nq.GetDeliveryLog(now.Add(-30*24*time.Hour), 0)
	if err != nil {
		t.Fatalf("GetDeliveryLog thirty-day window: %v", err)
	}
	if len(thirtyDayEntries) != 1 ||
		thirtyDayEntries[0].NotificationID != notif.ID ||
		thirtyDayEntries[0].Outcome != DeliveryOutcomeDeadLetter {
		t.Fatalf("thirty-day entries = %#v, want retained dead-letter evidence", thirtyDayEntries)
	}
}

func TestGetDeliveryLogFallsBackToOperationalLinksForLegacyRows(t *testing.T) {
	t.Parallel()
	nq, err := NewNotificationQueue(t.TempDir())
	if err != nil {
		t.Fatalf("NewNotificationQueue: %v", err)
	}
	defer func() { _ = nq.Stop() }()

	now := time.Now().UTC()
	notif := &QueuedNotification{
		ID:        "webhook-legacy",
		Type:      "webhook",
		Status:    QueueStatusPending,
		Config:    []byte(`{}`),
		CreatedAt: now,
	}
	if err := nq.Enqueue(notif); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	notif.Status = QueueStatusSent
	notif.Attempts = 1
	notif.Links = []operationaltrust.NotificationLink{{DestinationID: "webhook:legacy"}}
	if err := nq.RecordAudit(notif, true, ""); err != nil {
		t.Fatalf("record delivery: %v", err)
	}
	// Simulate a row written before the destination_id column existed.
	if _, err := nq.db.Exec(
		`UPDATE notification_audit SET destination_id = '' WHERE notification_id = ?`,
		"webhook-legacy",
	); err != nil {
		t.Fatalf("clear destination column: %v", err)
	}

	entries, err := nq.GetDeliveryLog(now.Add(-time.Hour), 0)
	if err != nil {
		t.Fatalf("GetDeliveryLog: %v", err)
	}
	if len(entries) != 1 || entries[0].DestinationID != "webhook:legacy" {
		t.Fatalf("entries = %#v, want destination decoded from links", entries)
	}
}

func TestGetDeliveryLogFailsClosedWithoutQueue(t *testing.T) {
	t.Parallel()
	var nq *NotificationQueue
	if _, err := nq.GetDeliveryLog(time.Now().Add(-time.Hour), 0); err == nil {
		t.Fatal("nil queue returned a delivery log instead of an error")
	}
	var manager *NotificationManager
	if _, err := manager.GetDeliveryLog(time.Now().Add(-time.Hour), 0); err == nil {
		t.Fatal("nil manager returned a delivery log instead of an error")
	}
}
