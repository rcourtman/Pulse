package notifications

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

func TestReceiptFailureLogsPublicDestinationWithoutReceiverDigest(t *testing.T) {
	manager := NewNotificationManagerWithDeferredQueue("", t.TempDir())
	defer manager.Stop()
	hook := WebhookConfig{
		ID: "receipt-log-ops", URL: "https://example.test/notify", Enabled: true,
		Headers: map[string]string{"Authorization": "synthetic-log-credential"},
	}
	manager.AddWebhook(hook)
	job := manager.bindDeliveryEpochs([]notificationDeliveryJob{{
		Type: "webhook", Event: eventAlert, WebhookConfig: &hook,
		Alerts: []*alerts.Alert{{ID: "receipt-log", StartTime: time.Now(), Level: alerts.AlertLevelCritical}},
	}})[0]
	if !job.ReceiptEpochBound {
		t.Fatal("fixture did not admit the receiver generation")
	}
	if _, err := manager.GetQueue().db.Exec(`CREATE TRIGGER reject_receipt_log BEFORE INSERT ON notification_delivery_receipts BEGIN SELECT RAISE(ABORT,'synthetic receipt projection fault'); END`); err != nil {
		t.Fatal(err)
	}
	logs := captureAppriseLogs(t)
	if err := manager.recordSuccessfulDelivery(job, time.Now()); err == nil || !strings.Contains(err.Error(), "synthetic receipt projection fault") {
		t.Fatalf("receipt storage fault was not observed: %v", err)
	}
	diagnostic := logs.String()
	if !strings.Contains(diagnostic, `"destination":"webhook:receipt-log-ops"`) {
		t.Fatal("receipt diagnostic lost the public destination identity")
	}
	for _, private := range []string{
		notificationDeliveryDestinationKey(job), notificationDeliveryConfigurationFingerprint(job),
		hook.Headers["Authorization"],
	} {
		if strings.Contains(diagnostic, private) {
			t.Error("receipt diagnostic exposed an internal receiver digest or credential")
		}
	}
}

func TestReceiptFailureLogsDiagnosticAliasForEmail(t *testing.T) {
	manager := NewNotificationManagerWithDeferredQueue("", t.TempDir())
	t.Cleanup(manager.Stop)
	q := manager.GetQueue()
	require.NotNil(t, q)
	job := notificationDeliveryJob{
		Type: "email", Event: eventAlert, EmailConfig: &EmailConfig{To: []string{"ops@example.invalid"}},
		Alerts: []*alerts.Alert{{ID: "receipt-log-email", StartTime: time.Now(), Level: alerts.AlertLevelCritical}},
	}
	raw := notificationDestinationIDForJob(job)
	alias := q.diagnosticDestinationID(raw)
	require.Contains(t, alias, destinationAliasPrefix)
	_, err := q.db.Exec(`CREATE TRIGGER reject_email_receipt_log BEFORE INSERT ON notification_delivery_receipts BEGIN SELECT RAISE(ABORT,'synthetic receipt write fault'); END`)
	require.NoError(t, err)
	logs := captureAppriseLogs(t)
	require.ErrorContains(t, recordFixtureSuccessfulDelivery(manager, job, time.Now()), "synthetic receipt write fault")
	require.Contains(t, logs.String(), `"destination":"`+alias+`"`)
	require.NotContains(t, logs.String(), raw)
	require.NotContains(t, logs.String(), "ops@example.invalid")
}

func TestResolvedJobsRequireReceiptForSameOccurrenceAndDestination(t *testing.T) {
	t.Parallel()
	manager := NewNotificationManagerWithDataDir("", t.TempDir())
	defer manager.Stop()
	start := time.Date(2026, 7, 13, 9, 0, 0, 0, time.UTC)
	alert := &alerts.Alert{ID: "vm-offline-101", StartTime: start}
	first := WebhookConfig{ID: "first", URL: "https://first.example.test", Enabled: true}
	second := WebhookConfig{ID: "second", URL: "https://second.example.test", Enabled: true}
	firingJob := notificationDeliveryJob{Type: "webhook", Event: eventAlert, Alerts: []*alerts.Alert{alert}, WebhookConfig: &first}
	recordFixtureSuccessfulDelivery(manager, firingJob, start.Add(time.Second))

	resolvedJobs := buildNotificationDeliveryJobs(EmailConfig{}, []WebhookConfig{first, second}, AppriseConfig{}, []*alerts.Alert{alert}, eventResolved, start.Add(time.Minute))
	filtered := manager.filterResolvedJobsByDeliveryReceipt(resolvedJobs)
	if len(filtered) != 1 || filtered[0].WebhookConfig == nil || filtered[0].WebhookConfig.ID != "first" {
		t.Fatalf("filtered jobs = %+v", filtered)
	}

	newOccurrence := alert.Clone()
	newOccurrence.StartTime = start.Add(2 * time.Hour)
	resolvedJobs = buildNotificationDeliveryJobs(EmailConfig{}, []WebhookConfig{first}, AppriseConfig{}, []*alerts.Alert{newOccurrence}, eventResolved, start.Add(3*time.Hour))
	if got := manager.filterResolvedJobsByDeliveryReceipt(resolvedJobs); len(got) != 0 {
		t.Fatalf("new occurrence inherited old receipt: %+v", got)
	}
}

func TestResolvedJobsDoNotReuseReceiptAfterWebhookURLChanges(t *testing.T) {
	t.Parallel()
	manager := NewNotificationManagerWithDataDir("", t.TempDir())
	defer manager.Stop()
	start := time.Date(2026, 7, 13, 9, 0, 0, 0, time.UTC)
	alert := &alerts.Alert{ID: "vm-offline-102", StartTime: start}
	original := WebhookConfig{ID: "ops", URL: "https://first.example.test", Enabled: true}
	reconfigured := WebhookConfig{ID: "ops", URL: "https://second.example.test", Enabled: true}
	recordFixtureSuccessfulDelivery(manager, notificationDeliveryJob{
		Type: "webhook", Event: eventAlert, Alerts: []*alerts.Alert{alert}, WebhookConfig: &original,
	}, start.Add(time.Second))

	resolvedJobs := buildNotificationDeliveryJobs(
		EmailConfig{}, []WebhookConfig{reconfigured}, AppriseConfig{}, []*alerts.Alert{alert}, eventResolved, start.Add(time.Minute),
	)
	if got := manager.filterResolvedJobsByDeliveryReceipt(resolvedJobs); len(got) != 0 {
		t.Fatalf("reconfigured webhook inherited receipt for old URL: %+v", got)
	}
}

func TestDeliveryReceiptPersistsAndIsClearedAfterRecovery(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	start := time.Date(2026, 7, 13, 9, 0, 0, 0, time.UTC)
	alert := &alerts.Alert{ID: "disk-critical-1", StartTime: start}
	webhook := WebhookConfig{ID: "ops", URL: "https://ops.example.test", Enabled: true}

	first := NewNotificationManagerWithDataDir("", dataDir)
	recordFixtureSuccessfulDelivery(first, notificationDeliveryJob{Type: "webhook", Event: eventAlert, Alerts: []*alerts.Alert{alert}, WebhookConfig: &webhook}, start.Add(time.Second))
	first.Stop()

	second := NewNotificationManagerWithDataDir("", dataDir)
	defer second.Stop()
	resolved := notificationDeliveryJob{Type: "webhook", Event: eventResolved, Alerts: []*alerts.Alert{alert}, WebhookConfig: &webhook}
	if got := second.filterResolvedJobsByDeliveryReceipt([]notificationDeliveryJob{resolved}); len(got) != 1 {
		t.Fatalf("persisted receipt not found: %+v", got)
	}
	recordFixtureSuccessfulDelivery(second, resolved, start.Add(time.Minute))
	if got := second.filterResolvedJobsByDeliveryReceipt([]notificationDeliveryJob{resolved}); len(got) != 0 {
		t.Fatalf("receipt remained after recovery delivery: %+v", got)
	}
}

// A delayed recovery for an earlier occurrence must consume only its own
// destination receipt, even when a recurrence has already fired before restart.
func TestDelayedRecoveryPreservesRecurringAndOtherDestinationReceipts(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	start := time.Date(2026, 9, 8, 1, 0, 0, 123, time.UTC)
	old := &alerts.Alert{ID: "cpu-critical-1", StartTime: start}
	current := old.Clone()
	current.StartTime = start.Add(time.Nanosecond)
	destinations := []WebhookConfig{
		{ID: "ops", URL: "https://ops.example.test", Enabled: true},
		{ID: "backup", URL: "https://backup.example.test", Enabled: true},
	}
	job := func(a *alerts.Alert, destination int, event notificationEvent) notificationDeliveryJob {
		return notificationDeliveryJob{Type: "webhook", Event: event,
			Alerts: []*alerts.Alert{a}, WebhookConfig: &destinations[destination]}
	}
	open := func() *NotificationManager {
		m := NewNotificationManagerWithDataDir("", dir)
		t.Cleanup(m.Stop)
		return m
	}
	m := open()
	for _, a := range []*alerts.Alert{old, current} {
		for destination := range destinations {
			recordFixtureSuccessfulDelivery(m, job(a, destination, eventAlert), start.Add(time.Minute))
		}
	}
	m.Stop()
	m = open()
	assertReceipt := func(a *alerts.Alert, destination int, want bool) {
		t.Helper()
		got := m.filterResolvedJobsByDeliveryReceipt([]notificationDeliveryJob{job(a, destination, eventResolved)})
		if (len(got) == 1) != want {
			t.Fatalf("occurrence %s destination %d: eligible jobs=%d, want receipt=%t", a.StartTime, destination, len(got), want)
		}
	}
	for _, a := range []*alerts.Alert{old, current} {
		for destination := range destinations {
			assertReceipt(a, destination, true)
		}
	}
	// Duplicate completion must be harmless as well as the first completion.
	for range 2 {
		recordFixtureSuccessfulDelivery(m, job(old, 0, eventResolved), start.Add(2*time.Minute))
	}
	m.Stop()
	m = open()
	assertReceipt(old, 0, false)
	assertReceipt(old, 1, true)
	assertReceipt(current, 0, true)
	assertReceipt(current, 1, true)
	// The newer incident can still complete independently at either endpoint.
	recordFixtureSuccessfulDelivery(m, job(current, 0, eventResolved), start.Add(3*time.Minute))
	assertReceipt(current, 0, false)
	assertReceipt(current, 1, true)
	assertReceipt(old, 1, true)
}

func TestSavedWebhookTestPreservesRecoveryReceipt(t *testing.T) {
	t.Parallel()
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			t.Errorf("missing JSON content type on the test request")
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	manager := NewNotificationManagerWithDeferredQueue("", t.TempDir())
	defer manager.Stop()
	require.NoError(t, manager.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
	manager.AddWebhook(WebhookConfig{
		ID: "ops", Name: "Ops", URL: server.URL, Method: "POST", Service: "generic",
		Enabled: true, Headers: map[string]string{},
	})
	start := time.Now().Add(-time.Minute)
	alert := &alerts.Alert{ID: "offline", StartTime: start, Level: alerts.AlertLevelCritical}
	original := manager.GetWebhooks()[0]
	firing := notificationDeliveryJob{
		Type: "webhook", Event: eventAlert, WebhookConfig: &original,
		Alerts: []*alerts.Alert{alert},
	}
	require.NoError(t, recordFixtureSuccessfulDelivery(manager, firing, start.Add(time.Second)))

	// The test needs the template's headers only on its own request. A
	// change in the saved headers would identify a different recipient.
	require.NoError(t, manager.SendTestWebhook(manager.GetWebhooks()[0]))
	saved := manager.GetWebhooks()
	resolved := buildNotificationDeliveryJobs(EmailConfig{}, saved, AppriseConfig{}, firing.Alerts, eventResolved, time.Now())
	require.Len(t, manager.filterResolvedJobsByDeliveryReceipt(resolved), 1)
	require.Empty(t, saved[0].Headers)

	saved[0].Headers["X-Tenant"] = "another-recipient"
	changed := buildNotificationDeliveryJobs(EmailConfig{}, saved, AppriseConfig{}, firing.Alerts, eventResolved, time.Now())
	require.Empty(t, manager.filterResolvedJobsByDeliveryReceipt(changed))
	require.Empty(t, manager.GetWebhooks()[0].Headers)
}

func TestWebhookSnapshotOwnsEmptyFields(t *testing.T) {
	t.Parallel()
	original := WebhookConfig{
		Headers: map[string]string{}, CustomFields: map[string]string{},
		TagFilter: make([]string, 0, 1),
	}
	snapshot := copyWebhookConfigs([]WebhookConfig{original})[0]
	require.Equal(t, original, snapshot)
	snapshot.Headers["Content-Type"] = "application/json"
	snapshot.CustomFields["channel"] = "ops"
	snapshot.TagFilter = append(snapshot.TagFilter, "lab")
	original.TagFilter = append(original.TagFilter, "production")
	require.Empty(t, original.Headers)
	require.Empty(t, original.CustomFields)
	require.Equal(t, []string{"lab"}, snapshot.TagFilter)
	require.Equal(t, WebhookConfig{}, copyWebhookConfig(WebhookConfig{}))
}
