package notifications

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

const legacySnakeAlertIdentifierField = "alert_id"

func TestAlertListThreadID(t *testing.T) {
	t.Parallel()
	start := time.Unix(1711711711, 0).UTC()
	alert := &alerts.Alert{ID: "alert-1", StartTime: start}

	// Firing and resolved emails for the same incident derive the same
	// thread ID, which is what makes clients thread them together.
	got := alertListThreadID([]*alerts.Alert{alert})
	if want := alertThreadMessageID("alert-1", start); got != want {
		t.Fatalf("single-alert thread ID = %q, want %q", got, want)
	}

	if got := alertListThreadID(nil); got != "" {
		t.Fatalf("empty list thread ID = %q, want empty", got)
	}
	if got := alertListThreadID([]*alerts.Alert{nil}); got != "" {
		t.Fatalf("nil alert thread ID = %q, want empty", got)
	}
	grouped := []*alerts.Alert{alert, {ID: "alert-2", StartTime: start}}
	if got := alertListThreadID(grouped); got != "" {
		t.Fatalf("grouped email thread ID = %q, want empty (groups do not thread)", got)
	}
}

func flushPending(n *NotificationManager) {
	n.mu.Lock()
	if n.queue != nil {
		// Tests don't rely on the persistent queue; shutting it down ensures sends happen synchronously.
		_ = n.queue.Stop()
		n.queue = nil
	}
	if n.groupTimer != nil {
		n.groupTimer.Stop()
		n.groupTimer = nil
	}
	n.mu.Unlock()
	n.sendGroupedAlerts()
}

func TestNotificationDestinationIDIgnoresCredentialsAndTracksRouting(t *testing.T) {
	t.Parallel()
	base := notificationDeliveryJob{
		Type: "email",
		EmailConfig: &EmailConfig{
			Provider: "smtp",
			SMTPHost: "mail.example.test",
			SMTPPort: 587,
			From:     "pulse@example.test",
			To:       []string{"ops-b@example.test", "ops-a@example.test"},
			Username: "operator",
			Password: "secret-a",
		},
	}
	first := notificationDestinationIDForJob(base)

	credentialsChanged := base
	credentials := *base.EmailConfig
	credentials.Username = "other-operator"
	credentials.Password = "secret-b"
	credentialsChanged.EmailConfig = &credentials
	if got := notificationDestinationIDForJob(credentialsChanged); got != first {
		t.Fatalf("credential-only destination id = %q, want %q", got, first)
	}

	orderChanged := base
	reordered := *base.EmailConfig
	reordered.To = []string{"ops-a@example.test", "ops-b@example.test"}
	orderChanged.EmailConfig = &reordered
	if got := notificationDestinationIDForJob(orderChanged); got != first {
		t.Fatalf("recipient-order destination id = %q, want %q", got, first)
	}

	routeChanged := base
	differentRoute := *base.EmailConfig
	differentRoute.To = []string{"security@example.test"}
	routeChanged.EmailConfig = &differentRoute
	if got := notificationDestinationIDForJob(routeChanged); got == first {
		t.Fatalf("routing change kept destination id %q", got)
	}
}

func TestNormalizeAppriseConfig(t *testing.T) {
	t.Parallel()
	original := AppriseConfig{
		Enabled:        true,
		Targets:        []string{"  discord://token  ", "", "DISCORD://TOKEN"},
		CLIPath:        " ",
		TimeoutSeconds: -5,
		APIKeyHeader:   "",
	}

	normalized := NormalizeAppriseConfig(original)

	if normalized.Mode != AppriseModeCLI {
		t.Fatalf("expected default mode cli, got %q", normalized.Mode)
	}

	if normalized.CLIPath != "apprise" {
		t.Fatalf("expected default CLI path 'apprise', got %q", normalized.CLIPath)
	}

	if normalized.TimeoutSeconds != 15 {
		t.Fatalf("expected timeout of 15 seconds, got %d", normalized.TimeoutSeconds)
	}

	if !normalized.Enabled {
		t.Fatalf("expected config to remain enabled when targets exist")
	}

	if len(normalized.Targets) != 1 || normalized.Targets[0] != "discord://token" {
		t.Fatalf("unexpected targets normalization result: %#v", normalized.Targets)
	}

	if normalized.APIKeyHeader != "X-API-KEY" {
		t.Fatalf("expected default API key header, got %q", normalized.APIKeyHeader)
	}

	// When all targets removed, enabled should reset to false
	empty := NormalizeAppriseConfig(AppriseConfig{Enabled: true})
	if empty.Enabled {
		t.Fatalf("expected enabled to be false when no targets configured")
	}

	httpConfig := NormalizeAppriseConfig(AppriseConfig{
		Enabled:        true,
		Mode:           AppriseModeHTTP,
		ServerURL:      "https://apprise.example.com/api/",
		APIKey:         "  secret ",
		APIKeyHeader:   "  X-Token ",
		TimeoutSeconds: 200,
	})

	if httpConfig.Mode != AppriseModeHTTP {
		t.Fatalf("expected HTTP mode, got %q", httpConfig.Mode)
	}
	if httpConfig.ServerURL != "https://apprise.example.com/api" {
		t.Fatalf("expected server URL to be trimmed, got %q", httpConfig.ServerURL)
	}
	if httpConfig.APIKey != "secret" {
		t.Fatalf("expected API key to be trimmed, got %q", httpConfig.APIKey)
	}
	if httpConfig.APIKeyHeader != "X-Token" {
		t.Fatalf("expected API key header to be trimmed, got %q", httpConfig.APIKeyHeader)
	}
	if httpConfig.TimeoutSeconds != 120 {
		t.Fatalf("expected timeout to clamp to 120, got %d", httpConfig.TimeoutSeconds)
	}
	if !httpConfig.Enabled {
		t.Fatalf("expected HTTP config with server URL to remain enabled")
	}

	disabledHTTP := NormalizeAppriseConfig(AppriseConfig{
		Enabled: true,
		Mode:    AppriseModeHTTP,
	})
	if disabledHTTP.Enabled {
		t.Fatalf("expected HTTP config without server URL to disable notifications")
	}

	// Test timeout below minimum (1-4 seconds should clamp to 5)
	lowTimeout := NormalizeAppriseConfig(AppriseConfig{
		Enabled:        true,
		Mode:           AppriseModeHTTP,
		ServerURL:      "https://apprise.example.com",
		TimeoutSeconds: 3,
	})
	if lowTimeout.TimeoutSeconds != 5 {
		t.Fatalf("expected timeout to clamp to 5 for values 1-4, got %d", lowTimeout.TimeoutSeconds)
	}
}

func TestNormalizeAppriseConfig_ForcesCLIPath(t *testing.T) {
	t.Parallel()
	normalized := NormalizeAppriseConfig(AppriseConfig{
		Enabled: true,
		Targets: []string{"discord://token"},
		CLIPath: "/bin/sh",
	})

	if normalized.CLIPath != "apprise" {
		t.Fatalf("expected CLI path to be forced to 'apprise', got %q", normalized.CLIPath)
	}
}

func TestSetCooldownClampsNegativeValues(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManager("")
	nm.SetCooldown(-10)

	nm.mu.RLock()
	if nm.cooldown != 0 {
		nm.mu.RUnlock()
		t.Fatalf("expected cooldown to clamp to zero, got %s", nm.cooldown)
	}
	nm.mu.RUnlock()

	nm.SetCooldown(5)
	nm.mu.RLock()
	if nm.cooldown != 5*time.Minute {
		nm.mu.RUnlock()
		t.Fatalf("expected cooldown of five minutes, got %s", nm.cooldown)
	}
	nm.mu.RUnlock()
}

func TestSetGroupingWindowClampsNegativeValues(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManager("")
	nm.SetGroupingWindow(-60)

	nm.mu.RLock()
	if nm.groupWindow != 0 {
		nm.mu.RUnlock()
		t.Fatalf("expected grouping window to clamp to zero, got %s", nm.groupWindow)
	}
	nm.mu.RUnlock()

	nm.SetGroupingWindow(120)
	nm.mu.RLock()
	if nm.groupWindow != 120*time.Second {
		nm.mu.RUnlock()
		t.Fatalf("expected grouping window of 120 seconds, got %s", nm.groupWindow)
	}
	nm.mu.RUnlock()
}

func TestGroupingDisabledFlushesPendingAndDeliversIndividually(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())

	originalSpawn := spawnAsync
	spawnAsync = func(f func()) { f() }
	t.Cleanup(func() { spawnAsync = originalSpawn })

	var requestMu sync.Mutex
	requestCount := 0
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestMu.Lock()
		requestCount++
		requestMu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	nm := NewNotificationManager("")
	defer nm.Stop()
	nm.webhookClient = server.Client()
	if err := nm.UpdateAllowedPrivateCIDRs("127.0.0.1/32"); err != nil {
		t.Fatalf("allowlist: %v", err)
	}
	nm.mu.Lock()
	if nm.queue != nil {
		_ = nm.queue.Stop()
		nm.queue = nil
	}
	nm.mu.Unlock()
	nm.AddWebhook(WebhookConfig{Name: "capture", URL: server.URL, Enabled: true})
	nm.SetGroupingConfig(true, 3600, true, false)

	newAlert := func(id string) *alerts.Alert {
		return &alerts.Alert{
			ID:           id,
			Type:         "cpu",
			Level:        alerts.AlertLevelWarning,
			ResourceID:   id,
			ResourceName: id,
			Message:      "CPU is high",
			Value:        90,
			Threshold:    80,
			StartTime:    time.Now(),
		}
	}

	nm.SendAlert(newAlert("vm-1"))
	nm.SendAlert(newAlert("vm-2"))
	requestMu.Lock()
	if requestCount != 0 {
		requestMu.Unlock()
		t.Fatalf("grouped alerts delivered before the grouping window elapsed: %d", requestCount)
	}
	requestMu.Unlock()

	nm.SetGroupingConfig(false, 30, true, false)
	requestMu.Lock()
	if requestCount != 2 {
		requestMu.Unlock()
		t.Fatalf("disabling grouping delivered %d requests, want 2 individual requests", requestCount)
	}
	requestMu.Unlock()

	nm.mu.RLock()
	pendingCount := len(nm.pendingAlerts)
	nm.mu.RUnlock()
	if pendingCount != 0 {
		t.Fatalf("pending alerts after disabling grouping = %d, want 0", pendingCount)
	}

	nm.SendAlert(newAlert("vm-3"))
	requestMu.Lock()
	defer requestMu.Unlock()
	if requestCount != 3 {
		t.Fatalf("alert sent with grouping disabled produced %d total requests, want 3", requestCount)
	}
}

func TestSendGroupedAppriseInvokesExecutor(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	nm := NewNotificationManager("")
	nm.SetGroupingWindow(0)
	nm.SetEmailConfig(EmailConfig{Enabled: false})

	done := make(chan struct{}, 1)
	var capturedArgs []string

	nm.appriseExec = func(ctx context.Context, args []string, _ string) (int64, error) {
		capturedArgs = append([]string(nil), args...)
		select {
		case done <- struct{}{}:
		default:
		}
		return int64(len("success")), nil
	}

	nm.SetAppriseConfig(AppriseConfig{
		Enabled:        true,
		Targets:        []string{"discord://token"},
		TimeoutSeconds: 10,
	})

	alert := &alerts.Alert{
		ID:           "test",
		Type:         "cpu",
		Level:        alerts.AlertLevelCritical,
		ResourceID:   "vm-100",
		ResourceName: "vm-100",
		Message:      "CPU usage high",
		Value:        95,
		Threshold:    90,
		StartTime:    time.Now().Add(-time.Minute),
		LastSeen:     time.Now(),
	}

	nm.mu.Lock()
	nm.pendingAlerts = append(nm.pendingAlerts, alert)
	nm.mu.Unlock()

	nm.sendGroupedAlerts()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for Apprise executor to run")
	}

	if len(capturedArgs) == 0 {
		t.Fatalf("expected Apprise executor to receive arguments")
	}

	if capturedArgs[len(capturedArgs)-1] != "discord://token" {
		t.Fatalf("expected target URL as last argument, got %v", capturedArgs)
	}
}

func TestSendGroupedAppriseHTTP(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())

	nm := NewNotificationManager("https://pulse.local")
	defer nm.Stop()
	nm.SetGroupingWindow(0)
	nm.SetEmailConfig(EmailConfig{Enabled: false})

	type apprisePayload struct {
		Body  string   `json:"body"`
		Title string   `json:"title"`
		Type  string   `json:"type"`
		URLs  []string `json:"urls"`
	}

	type capturedRequest struct {
		Method      string
		Path        string
		ContentType string
		APIKey      string
		Payload     apprisePayload
	}

	requests := make(chan capturedRequest, 1)
	errs := make(chan error, 1)

	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()

		body, err := io.ReadAll(r.Body)
		if err != nil {
			errs <- err
			w.WriteHeader(http.StatusInternalServerError)
			return
		}

		var payload apprisePayload
		if err := json.Unmarshal(body, &payload); err != nil {
			errs <- err
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		requests <- capturedRequest{
			Method:      r.Method,
			Path:        r.URL.Path,
			ContentType: r.Header.Get("Content-Type"),
			APIKey:      r.Header.Get("X-Test-Key"),
			Payload:     payload,
		}

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()

	// Allow localhost for test server (SSRF protection normally blocks this)
	if err := nm.UpdateAllowedPrivateCIDRs("127.0.0.1"); err != nil {
		t.Fatalf("failed to configure allowlist: %v", err)
	}

	nm.SetAppriseConfig(AppriseConfig{
		Enabled:        true,
		Mode:           AppriseModeHTTP,
		ServerURL:      server.URL,
		ConfigKey:      "primary",
		APIKey:         "secret",
		APIKeyHeader:   "X-Test-Key",
		Targets:        []string{"discord://token"},
		TimeoutSeconds: 10,
	})

	alert := &alerts.Alert{
		ID:           "test",
		Type:         "cpu",
		Level:        alerts.AlertLevelCritical,
		ResourceID:   "vm-100",
		ResourceName: "vm-100",
		Message:      "CPU usage high",
		Value:        95,
		Threshold:    90,
		StartTime:    time.Now().Add(-time.Minute),
		LastSeen:     time.Now(),
	}

	nm.mu.Lock()
	nm.pendingAlerts = append(nm.pendingAlerts, alert)
	nm.mu.Unlock()

	nm.sendGroupedAlerts()

	var req capturedRequest
	select {
	case req = <-requests:
	case err := <-errs:
		t.Fatalf("server error: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for Apprise API request")
	}

	if req.Method != http.MethodPost {
		t.Fatalf("expected POST request, got %s", req.Method)
	}
	if req.Path != "/notify/primary" {
		t.Fatalf("expected notify path with config key, got %s", req.Path)
	}
	if req.ContentType != "application/json" {
		t.Fatalf("expected JSON content type, got %s", req.ContentType)
	}
	if req.APIKey != "secret" {
		t.Fatalf("expected API key header to be set, got %q", req.APIKey)
	}
	if req.Payload.Title != "Pulse alert: vm-100" {
		t.Fatalf("unexpected title: %s", req.Payload.Title)
	}
	if req.Payload.Type != "failure" {
		t.Fatalf("expected failure notification type, got %s", req.Payload.Type)
	}
	if len(req.Payload.URLs) != 1 || req.Payload.URLs[0] != "discord://token" {
		t.Fatalf("unexpected URLs in payload: %#v", req.Payload.URLs)
	}
	if !strings.Contains(req.Payload.Body, "CPU usage high") {
		t.Fatalf("expected alert message in payload body, got %s", req.Payload.Body)
	}
	if !strings.Contains(req.Payload.Body, "Dashboard: https://pulse.local") {
		t.Fatalf("expected dashboard link in payload body, got %s", req.Payload.Body)
	}
}

func TestNotificationCooldownAllowsNewAlertInstance(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	deliveries := 0
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		deliveries++
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	nm := continuityManager(t, t.TempDir(), WebhookConfig{ID: "ops", URL: server.URL, Enabled: true, Service: "generic"})
	alert := &alerts.Alert{ID: "vm-100-memory", Type: "memory", Level: alerts.AlertLevelWarning, StartTime: time.Now().Add(-time.Minute)}
	nm.SendAlert(alert)
	drainContinuity(t, nm)
	nm.SendAlert(alert)
	drainContinuity(t, nm)
	mu.Lock()
	count := deliveries
	mu.Unlock()
	if count != 1 {
		t.Fatalf("repeat deliveries = %d, want 1", count)
	}
	alert.StartTime = alert.StartTime.Add(time.Minute)
	nm.SendAlert(alert)
	drainContinuity(t, nm)
	mu.Lock()
	defer mu.Unlock()
	if deliveries != 2 {
		t.Fatalf("new occurrence deliveries = %d, want 2", deliveries)
	}
}

func TestNotificationCooldownDisabledSuppressesDuplicateActiveAlert(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	deliveries := 0
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		deliveries++
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	nm := continuityManager(t, t.TempDir(), WebhookConfig{ID: "ops", URL: server.URL, Enabled: true, Service: "generic"})
	nm.SetCooldown(0)
	alert := &alerts.Alert{ID: "vm-100-cpu", Type: "cpu", Level: alerts.AlertLevelWarning, StartTime: time.Now().Add(-time.Minute)}
	nm.SendAlert(alert)
	drainContinuity(t, nm)
	nm.SendAlert(alert)
	drainContinuity(t, nm)
	mu.Lock()
	defer mu.Unlock()
	if deliveries != 1 {
		t.Fatalf("repeat deliveries = %d, want 1", deliveries)
	}
}

func TestSendEscalatedAlertBypassesCooldownAndTargetsWebhook(t *testing.T) {
	t.Parallel()
	queue, err := NewNotificationQueue(t.TempDir())
	if err != nil {
		t.Fatalf("failed to create queue: %v", err)
	}
	defer func() { _ = queue.Stop() }()

	alertStart := time.Now().Add(-10 * time.Minute)
	alert := &alerts.Alert{
		ID:           "vm-100-memory",
		Type:         "memory",
		Level:        alerts.AlertLevelWarning,
		ResourceName: "vm-100",
		Message:      "memory threshold crossed",
		StartTime:    alertStart,
	}
	nm := &NotificationManager{
		enabled:  true,
		cooldown: 30 * time.Minute,
		emailConfig: EmailConfig{
			Enabled:  true,
			SMTPHost: "smtp.example.test",
			SMTPPort: 587,
			From:     "pulse@example.test",
			To:       []string{"ops@example.test"},
		},
		webhooks: []WebhookConfig{{
			ID:      "hook-1",
			Name:    "Webhook",
			URL:     "https://hooks.example.test/pulse",
			Enabled: true,
		}},
		appriseConfig: AppriseConfig{
			Enabled: true,
			Mode:    AppriseModeCLI,
			Targets: []string{"mailto://ops@example.test"},
		},
		lastNotified: map[string]notificationRecord{
			alert.ID: {
				lastSent:   time.Now(),
				alertStart: alertStart,
			},
		},
		queue: queue,
	}

	// Ordinary cooldown is evidence per destination, rather than a reusable-ID
	// marker. Seed each delivered destination for this schedule-selection unit.
	for _, job := range buildNotificationDeliveryJobsForTarget(nm.emailConfig, nm.webhooks, nm.appriseConfig, []*alerts.Alert{alert}, eventAlert, time.Time{}, notificationDeliveryTargetAll) {
		if err := recordFixtureSuccessfulDelivery(nm, job, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	nm.SendAlert(alert)
	nm.mu.RLock()
	pendingAfterNormalSend := len(nm.pendingAlerts)
	nm.mu.RUnlock()
	if pendingAfterNormalSend != 0 {
		t.Fatalf("normal send should be suppressed by cooldown, found %d pending", pendingAfterNormalSend)
	}

	nm.SendEscalatedAlert(alert, "webhook")

	rows, err := queue.db.Query(`SELECT type FROM notification_queue ORDER BY created_at`)
	if err != nil {
		t.Fatalf("failed to read queued notifications: %v", err)
	}
	defer rows.Close()

	var queuedTypes []string
	for rows.Next() {
		var queuedType string
		if err := rows.Scan(&queuedType); err != nil {
			t.Fatalf("failed to scan queued notification: %v", err)
		}
		queuedTypes = append(queuedTypes, queuedType)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("failed to iterate queued notifications: %v", err)
	}

	if len(queuedTypes) != 1 || queuedTypes[0] != "webhook" {
		t.Fatalf("expected only one webhook escalation notification, got %#v", queuedTypes)
	}
}

func TestCancelAlertClearsCooldownAndQueueWithoutPendingGroup(t *testing.T) {
	t.Parallel()
	queue, err := NewNotificationQueue(t.TempDir())
	if err != nil {
		t.Fatalf("failed to create queue: %v", err)
	}
	defer func() { _ = queue.Stop() }()

	alert := &alerts.Alert{
		ID:        "alert-without-pending-group",
		Type:      "cpu",
		Level:     alerts.AlertLevelWarning,
		StartTime: time.Now().Add(-time.Minute),
	}
	if err := queue.Enqueue(&QueuedNotification{
		Type:        "webhook",
		Status:      QueueStatusPending,
		Alerts:      []*alerts.Alert{alert},
		Config:      json.RawMessage(`{"enabled":true,"url":"https://hooks.example.test/pulse"}`),
		MaxAttempts: 3,
	}); err != nil {
		t.Fatalf("failed to enqueue notification: %v", err)
	}

	nm := &NotificationManager{
		lastNotified: map[string]notificationRecord{
			alert.ID: {
				lastSent:   time.Now(),
				alertStart: alert.StartTime,
			},
		},
		pendingAlerts: []*alerts.Alert{},
		queue:         queue,
	}

	if nm.CancelAlert(alert.ID) {
		t.Fatal("expected CancelAlert to report the firing as delivered because a delivery record exists")
	}

	nm.mu.RLock()
	_, hasCooldownRecord := nm.lastNotified[alert.ID]
	nm.mu.RUnlock()
	if hasCooldownRecord {
		t.Fatal("expected resolved alert cooldown record to be cleared")
	}

	var status string
	if err := queue.db.QueryRow(`SELECT status FROM notification_queue WHERE type = ?`, "webhook").Scan(&status); err != nil {
		t.Fatalf("failed to read queued notification status: %v", err)
	}
	if status != string(QueueStatusCancelled) {
		t.Fatalf("expected queued firing notification to be cancelled, got %q", status)
	}
}

func TestCancelAlertReportsUndeliveredQueuedFiring(t *testing.T) {
	t.Parallel()
	queue, err := NewNotificationQueue(t.TempDir())
	if err != nil {
		t.Fatalf("failed to create queue: %v", err)
	}
	defer func() { _ = queue.Stop() }()

	alert := &alerts.Alert{
		ID:        "alert-undelivered-firing",
		Type:      "cpu",
		Level:     alerts.AlertLevelWarning,
		StartTime: time.Now().Add(-time.Minute),
	}
	// Far-future NextRetryAt keeps the background processor from delivering
	// the firing notification before CancelAlert runs.
	futureRetry := time.Now().Add(time.Hour)
	if err := queue.Enqueue(&QueuedNotification{
		Type:        "webhook",
		Status:      QueueStatusPending,
		Alerts:      []*alerts.Alert{alert},
		Config:      json.RawMessage(`{"enabled":true,"url":"https://hooks.example.test/pulse"}`),
		MaxAttempts: 3,
		NextRetryAt: &futureRetry,
	}); err != nil {
		t.Fatalf("failed to enqueue notification: %v", err)
	}

	nm := &NotificationManager{
		pendingAlerts: []*alerts.Alert{},
		queue:         queue,
	}

	if !nm.CancelAlert(alert.ID) {
		t.Fatal("expected CancelAlert to report the queued firing notification was never delivered")
	}

	var status string
	if err := queue.db.QueryRow(`SELECT status FROM notification_queue WHERE type = ?`, "webhook").Scan(&status); err != nil {
		t.Fatalf("failed to read queued notification status: %v", err)
	}
	if status != string(QueueStatusCancelled) {
		t.Fatalf("expected queued firing notification to be cancelled, got %q", status)
	}
}

func TestCancelAlertNothingPendingReportsDelivered(t *testing.T) {
	t.Parallel()
	queue, err := NewNotificationQueue(t.TempDir())
	if err != nil {
		t.Fatalf("failed to create queue: %v", err)
	}
	defer func() { _ = queue.Stop() }()

	nm := &NotificationManager{
		pendingAlerts: []*alerts.Alert{},
		queue:         queue,
	}

	if nm.CancelAlert("alert-with-nothing-in-flight") {
		t.Fatal("expected CancelAlert to leave the recovery decision to the notification policy when nothing was cancelled")
	}
}

func TestCancelAlertRemovesPending(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	nm := NewNotificationManager("")
	nm.SetGroupingWindow(120)

	alertA := &alerts.Alert{
		ID:        "vm-100-disk",
		Type:      "disk",
		Level:     alerts.AlertLevelWarning,
		StartTime: time.Now(),
	}
	alertB := &alerts.Alert{
		ID:        "vm-101-disk",
		Type:      "disk",
		Level:     alerts.AlertLevelWarning,
		StartTime: time.Now(),
	}

	nm.SendAlert(alertA)
	nm.SendAlert(alertB)

	if !nm.CancelAlert(alertA.ID) {
		t.Fatal("expected CancelAlert to report the firing was never delivered while still in the grouping window")
	}

	nm.mu.RLock()
	remaining := make([]string, 0, len(nm.pendingAlerts))
	for _, pending := range nm.pendingAlerts {
		if pending != nil {
			remaining = append(remaining, pending.ID)
		}
	}
	groupTimerActive := nm.groupTimer != nil
	nm.mu.RUnlock()

	if len(remaining) != 1 || remaining[0] != alertB.ID {
		t.Fatalf("expected only %s to remain pending, got %v", alertB.ID, remaining)
	}
	if !groupTimerActive {
		t.Fatalf("expected grouping timer to remain active while other alerts pending")
	}

	nm.CancelAlert(alertB.ID)

	nm.mu.RLock()
	if len(nm.pendingAlerts) != 0 {
		nm.mu.RUnlock()
		t.Fatalf("expected no pending alerts after cancelling all, found %d", len(nm.pendingAlerts))
	}
	timerStopped := nm.groupTimer == nil
	nm.mu.RUnlock()

	if !timerStopped {
		t.Fatalf("expected grouping timer to be cleared when no alerts remain")
	}
}

func TestConvertWebhookCustomFields(t *testing.T) {
	t.Parallel()
	if result := convertWebhookCustomFields(nil); result != nil {
		t.Fatalf("expected nil for empty input, got %#v", result)
	}

	original := map[string]string{
		"token": "abc123",
		"user":  "user456",
	}

	converted := convertWebhookCustomFields(original)
	if len(converted) != len(original) {
		t.Fatalf("expected %d keys, got %d", len(original), len(converted))
	}

	for key, value := range original {
		if got, ok := converted[key]; !ok || got != value {
			t.Fatalf("expected %s=%s, got %v (present=%v)", key, value, got, ok)
		}
	}

	// Mutate original map and ensure converted copy remains unchanged
	original["extra"] = "new-value"
	if _, ok := converted["extra"]; ok {
		t.Fatalf("expected converted map to be independent of original mutations")
	}
}

func TestRenderWebhookURL_PathEncoding(t *testing.T) {
	t.Parallel()
	data := WebhookPayloadData{
		Message: "CPU spike detected",
	}

	result, err := renderWebhookURL("https://example.com/alerts/{{.Message}}", data)
	if err != nil {
		t.Fatalf("expected no error rendering URL template, got %v", err)
	}

	expected := "https://example.com/alerts/CPU%20spike%20detected"
	if result != expected {
		t.Fatalf("expected %s, got %s", expected, result)
	}
}

func TestRenderWebhookURL_QueryEncoding(t *testing.T) {
	t.Parallel()
	data := WebhookPayloadData{
		Message: "CPU & Memory > 90%",
	}

	result, err := renderWebhookURL("https://hooks.example.com?msg={{urlquery .Message}}", data)
	if err != nil {
		t.Fatalf("expected no error rendering URL template, got %v", err)
	}

	expected := "https://hooks.example.com?msg=CPU+%26+Memory+%3E+90%25"
	if result != expected {
		t.Fatalf("expected %s, got %s", expected, result)
	}
}

func TestRenderWebhookURL_InvalidTemplate(t *testing.T) {
	t.Parallel()
	_, err := renderWebhookURL("https://example.com/{{.Missing", WebhookPayloadData{})
	if err == nil {
		t.Fatalf("expected error for invalid URL template, got nil")
	}
}

func TestRenderWebhookURL_ErrorPaths(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		urlTemplate string
		data        WebhookPayloadData
		wantErr     string
	}{
		{
			name:        "empty URL template",
			urlTemplate: "",
			data:        WebhookPayloadData{},
			wantErr:     "webhook URL cannot be empty",
		},
		{
			name:        "whitespace-only URL template",
			urlTemplate: "   \t\n  ",
			data:        WebhookPayloadData{},
			wantErr:     "webhook URL cannot be empty",
		},
		{
			name:        "invalid template syntax",
			urlTemplate: "https://example.com/{{.Unclosed",
			data:        WebhookPayloadData{},
			wantErr:     "invalid webhook URL template",
		},
		{
			name:        "template execution error - undefined function",
			urlTemplate: "https://example.com/{{undefined_func .Message}}",
			data:        WebhookPayloadData{Message: "test"},
			wantErr:     "invalid webhook URL template",
		},
		{
			name:        "template produces empty URL",
			urlTemplate: "{{if false}}https://example.com{{end}}",
			data:        WebhookPayloadData{},
			wantErr:     "webhook URL template produced empty URL",
		},
		{
			name:        "template renders to missing scheme",
			urlTemplate: "{{.Message}}/path",
			data:        WebhookPayloadData{Message: "example.com"},
			wantErr:     "missing scheme or host",
		},
		{
			name:        "template renders to missing host",
			urlTemplate: "{{.Message}}://",
			data:        WebhookPayloadData{Message: "https"},
			wantErr:     "missing scheme or host",
		},
		{
			name:        "template renders to relative path",
			urlTemplate: "/{{.Message}}/webhook",
			data:        WebhookPayloadData{Message: "api"},
			wantErr:     "missing scheme or host",
		},
		{
			name:        "template renders to unparseable URL - malformed IPv6",
			urlTemplate: "http://[{{.Message}}",
			data:        WebhookPayloadData{Message: "::1"},
			wantErr:     "invalid URL",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := renderWebhookURL(tt.urlTemplate, tt.data)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil (result: %q)", tt.wantErr, result)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("expected error containing %q, got: %v", tt.wantErr, err)
			}
		})
	}
}

func TestRenderWebhookURL_SuccessCases(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		urlTemplate string
		data        WebhookPayloadData
		want        string
	}{
		{
			name:        "static URL - no template",
			urlTemplate: "https://example.com/webhook",
			data:        WebhookPayloadData{},
			want:        "https://example.com/webhook",
		},
		{
			name:        "URL with whitespace trimmed",
			urlTemplate: "  https://example.com/webhook  ",
			data:        WebhookPayloadData{},
			want:        "https://example.com/webhook",
		},
		{
			name:        "URL with template variable in path",
			urlTemplate: "https://example.com/{{.ResourceType}}/alert",
			data:        WebhookPayloadData{ResourceType: "vm"},
			want:        "https://example.com/vm/alert",
		},
		{
			name:        "URL with urlquery encoding",
			urlTemplate: "https://example.com?msg={{urlquery .Message}}",
			data:        WebhookPayloadData{Message: "hello world"},
			want:        "https://example.com?msg=hello+world",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := renderWebhookURL(tt.urlTemplate, tt.data)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if result != tt.want {
				t.Fatalf("expected %q, got %q", tt.want, result)
			}
		})
	}
}

func TestSendTestNotificationApprise(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	nm := NewNotificationManager("")
	defer nm.Stop() // Clean up background queue to prevent lingering callbacks
	nm.SetEmailConfig(EmailConfig{Enabled: false})

	// Test 1: Apprise not enabled should return error
	nm.SetAppriseConfig(AppriseConfig{
		Enabled: false,
		Targets: []string{"discord://token"},
	})

	err := nm.SendTestNotification("apprise")
	if err == nil {
		t.Fatalf("expected error when Apprise is disabled, got nil")
	}
	if !strings.Contains(err.Error(), "not enabled") {
		t.Fatalf("expected 'not enabled' error, got: %v", err)
	}

	// Test 2: Apprise enabled with CLI mode should invoke executor
	done := make(chan struct{})
	var once sync.Once
	var capturedArgs []string

	nm.appriseExec = func(ctx context.Context, args []string, _ string) (int64, error) {
		capturedArgs = append([]string(nil), args...)
		// Use sync.Once to safely close channel even if callback is invoked multiple times
		once.Do(func() { close(done) })
		return int64(len("success")), nil
	}

	nm.SetAppriseConfig(AppriseConfig{
		Enabled:        true,
		Targets:        []string{"discord://token"},
		TimeoutSeconds: 10,
	})

	err = nm.SendTestNotification("apprise")
	if err != nil {
		t.Fatalf("expected no error when testing Apprise, got: %v", err)
	}

	// Wait for the executor to be called
	select {
	case <-done:
		// Success - executor was called
	case <-time.After(2 * time.Second):
		t.Fatalf("timeout waiting for Apprise executor to be called")
	}

	// Verify the arguments contain the target
	foundTarget := false
	for _, arg := range capturedArgs {
		if arg == "discord://token" {
			foundTarget = true
			break
		}
	}
	if !foundTarget {
		t.Fatalf("expected target 'discord://token' in args, got: %v", capturedArgs)
	}
}

func TestSendTestAppriseWithConfig(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	nm := NewNotificationManager("")
	defer nm.Stop()

	// Disabled config should fail
	err := nm.SendTestAppriseWithConfig(AppriseConfig{
		Enabled: false,
		Targets: []string{"discord://token"},
	})
	if err == nil || !strings.Contains(err.Error(), "not enabled") {
		t.Fatalf("expected not enabled error, got %v", err)
	}

	done := make(chan struct{})
	var once sync.Once
	var called bool

	nm.appriseExec = func(ctx context.Context, args []string, _ string) (int64, error) {
		called = true
		// Use sync.Once to safely close channel even if callback is invoked multiple times
		once.Do(func() { close(done) })
		return int64(len("ok")), nil
	}

	err = nm.SendTestAppriseWithConfig(AppriseConfig{
		Enabled: true,
		Mode:    AppriseModeCLI,
		Targets: []string{"discord://token"},
	})
	if err != nil {
		t.Fatalf("expected no error for valid Apprise config, got %v", err)
	}

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("timeout waiting for Apprise test execution")
	}

	if !called {
		t.Fatalf("expected Apprise executor to run")
	}
}

func TestSendTestNotificationAppriseHTTP(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())

	nm := NewNotificationManager("")
	defer nm.Stop()
	nm.SetEmailConfig(EmailConfig{Enabled: false})

	type apprisePayload struct {
		Body  string   `json:"body"`
		Title string   `json:"title"`
		Type  string   `json:"type"`
		URLs  []string `json:"urls"`
	}

	requests := make(chan apprisePayload, 1)

	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()

		body, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}

		var payload apprisePayload
		if err := json.Unmarshal(body, &payload); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		requests <- payload
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"ok": true}`))
	}))
	defer server.Close()

	// Allow localhost for test server (SSRF protection normally blocks this)
	if err := nm.UpdateAllowedPrivateCIDRs("127.0.0.1"); err != nil {
		t.Fatalf("failed to configure allowlist: %v", err)
	}

	nm.SetAppriseConfig(AppriseConfig{
		Enabled:        true,
		Mode:           AppriseModeHTTP,
		ServerURL:      server.URL,
		ConfigKey:      "test-key",
		TimeoutSeconds: 10,
	})

	err := nm.SendTestNotification("apprise")
	if err != nil {
		t.Fatalf("expected no error when testing Apprise HTTP, got: %v", err)
	}

	// Wait for the HTTP request
	select {
	case payload := <-requests:
		// Verify the payload contains test alert information
		if payload.Title == "" {
			t.Fatalf("expected non-empty title in Apprise payload")
		}
		if payload.Body == "" {
			t.Fatalf("expected non-empty body in Apprise payload")
		}
		if !strings.Contains(payload.Body, "test alert") && !strings.Contains(payload.Body, "Test Resource") {
			t.Fatalf("expected test alert content in body, got: %s", payload.Body)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timeout waiting for Apprise HTTP request")
	}
}

func TestSendAppriseViaHTTPRejectsUnsafeServerURL(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManager("")
	defer nm.Stop()

	cfg := AppriseConfig{
		ServerURL:      "http://127.0.0.1:12345",
		TimeoutSeconds: 1,
	}

	err := nm.sendAppriseViaHTTP(cfg, "title", "body", "info")
	if err == nil {
		t.Fatalf("expected apprise server URL validation error, got nil")
	}
	if !strings.Contains(err.Error(), "apprise server URL validation failed") {
		t.Fatalf("expected validation error, got: %v", err)
	}
}

func TestPublicURL(t *testing.T) {
	t.Parallel()
	t.Run("set and get URL", func(t *testing.T) {
		nm := NewNotificationManager("")
		nm.SetPublicURL("https://pulse.example.com")

		got := nm.GetPublicURL()
		if got != "https://pulse.example.com" {
			t.Fatalf("expected https://pulse.example.com, got %q", got)
		}
	})

	t.Run("empty string is no-op", func(t *testing.T) {
		nm := NewNotificationManager("")
		nm.SetPublicURL("https://pulse.example.com")
		nm.SetPublicURL("")

		got := nm.GetPublicURL()
		if got != "https://pulse.example.com" {
			t.Fatalf("expected URL to remain unchanged, got %q", got)
		}
	})

	t.Run("trailing slash is trimmed", func(t *testing.T) {
		nm := NewNotificationManager("")
		nm.SetPublicURL("https://pulse.example.com/")

		got := nm.GetPublicURL()
		if got != "https://pulse.example.com" {
			t.Fatalf("expected trailing slash to be trimmed, got %q", got)
		}
	})

	t.Run("whitespace is trimmed", func(t *testing.T) {
		nm := NewNotificationManager("")
		nm.SetPublicURL("  https://pulse.example.com  ")

		got := nm.GetPublicURL()
		if got != "https://pulse.example.com" {
			t.Fatalf("expected whitespace to be trimmed, got %q", got)
		}
	})

	t.Run("same URL twice is no-op", func(t *testing.T) {
		nm := NewNotificationManager("")
		nm.SetPublicURL("https://pulse.example.com")

		nm.mu.RLock()
		urlBefore := nm.publicURL
		nm.mu.RUnlock()

		nm.SetPublicURL("https://pulse.example.com")

		nm.mu.RLock()
		urlAfter := nm.publicURL
		nm.mu.RUnlock()

		if urlBefore != urlAfter {
			t.Fatalf("expected URL to remain unchanged")
		}
	})

	t.Run("whitespace-only is no-op", func(t *testing.T) {
		nm := NewNotificationManager("")
		nm.SetPublicURL("https://pulse.example.com")
		nm.SetPublicURL("   ")

		got := nm.GetPublicURL()
		if got != "https://pulse.example.com" {
			t.Fatalf("expected URL to remain unchanged after whitespace-only set, got %q", got)
		}
	})
}

func TestGetAppriseConfigReturnsCopy(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManager("")
	nm.SetAppriseConfig(AppriseConfig{
		Enabled:        true,
		Targets:        []string{"discord://token1", "slack://token2"},
		TimeoutSeconds: 30,
	})

	// Get a copy of the config
	configCopy := nm.GetAppriseConfig()

	// Modify the returned copy
	configCopy.Targets = append(configCopy.Targets, "telegram://token3")
	configCopy.Enabled = false
	configCopy.TimeoutSeconds = 60

	// Get another copy and verify the internal state wasn't affected
	configAfter := nm.GetAppriseConfig()

	if !configAfter.Enabled {
		t.Fatalf("modifying returned copy should not affect internal enabled state")
	}
	if configAfter.TimeoutSeconds != 30 {
		t.Fatalf("expected timeout 30, got %d", configAfter.TimeoutSeconds)
	}
	if len(configAfter.Targets) != 2 {
		t.Fatalf("expected 2 targets, got %d", len(configAfter.Targets))
	}
	if configAfter.Targets[0] != "discord://token1" || configAfter.Targets[1] != "slack://token2" {
		t.Fatalf("internal targets were modified: %v", configAfter.Targets)
	}
}

func TestNotifyOnResolve(t *testing.T) {
	t.Parallel()
	t.Run("default value is true", func(t *testing.T) {
		nm := NewNotificationManager("")

		if !nm.GetNotifyOnResolve() {
			t.Fatalf("expected default notifyOnResolve to be true")
		}
	})

	t.Run("set true and get", func(t *testing.T) {
		nm := NewNotificationManager("")
		nm.SetNotifyOnResolve(true)

		if !nm.GetNotifyOnResolve() {
			t.Fatalf("expected notifyOnResolve to be true after setting")
		}
	})

	t.Run("set false and get", func(t *testing.T) {
		nm := NewNotificationManager("")
		nm.SetNotifyOnResolve(false)

		if nm.GetNotifyOnResolve() {
			t.Fatalf("expected notifyOnResolve to be false after setting")
		}
	})
}

func TestGroupingOptions(t *testing.T) {
	t.Parallel()
	t.Run("byNode=true, byGuest=false", func(t *testing.T) {
		nm := NewNotificationManager("")
		nm.SetGroupingOptions(true, false)

		nm.mu.RLock()
		byNode := nm.groupByNode
		byGuest := nm.groupByGuest
		nm.mu.RUnlock()

		if !byNode {
			t.Fatalf("expected groupByNode to be true")
		}
		if byGuest {
			t.Fatalf("expected groupByGuest to be false")
		}
	})

	t.Run("byNode=false, byGuest=true", func(t *testing.T) {
		nm := NewNotificationManager("")
		nm.SetGroupingOptions(false, true)

		nm.mu.RLock()
		byNode := nm.groupByNode
		byGuest := nm.groupByGuest
		nm.mu.RUnlock()

		if byNode {
			t.Fatalf("expected groupByNode to be false")
		}
		if !byGuest {
			t.Fatalf("expected groupByGuest to be true")
		}
	})

	t.Run("both true", func(t *testing.T) {
		nm := NewNotificationManager("")
		nm.SetGroupingOptions(true, true)

		nm.mu.RLock()
		byNode := nm.groupByNode
		byGuest := nm.groupByGuest
		nm.mu.RUnlock()

		if !byNode {
			t.Fatalf("expected groupByNode to be true")
		}
		if !byGuest {
			t.Fatalf("expected groupByGuest to be true")
		}
	})

	t.Run("both false", func(t *testing.T) {
		nm := NewNotificationManager("")
		nm.SetGroupingOptions(false, false)

		nm.mu.RLock()
		byNode := nm.groupByNode
		byGuest := nm.groupByGuest
		nm.mu.RUnlock()

		if byNode {
			t.Fatalf("expected groupByNode to be false")
		}
		if byGuest {
			t.Fatalf("expected groupByGuest to be false")
		}
	})
}

func TestWebhookAddAndGet(t *testing.T) {
	t.Parallel()
	t.Run("add webhook and retrieve", func(t *testing.T) {
		nm := NewNotificationManager("")

		webhook := WebhookConfig{
			ID:      "webhook-1",
			Name:    "Test Webhook",
			URL:     "https://example.com/hook",
			Method:  "POST",
			Enabled: true,
			Service: "generic",
		}
		nm.AddWebhook(webhook)

		webhooks := nm.GetWebhooks()
		if len(webhooks) != 1 {
			t.Fatalf("expected 1 webhook, got %d", len(webhooks))
		}
		if webhooks[0].ID != "webhook-1" {
			t.Fatalf("expected webhook ID 'webhook-1', got %q", webhooks[0].ID)
		}
		if webhooks[0].Name != "Test Webhook" {
			t.Fatalf("expected webhook name 'Test Webhook', got %q", webhooks[0].Name)
		}
	})

	t.Run("add multiple webhooks", func(t *testing.T) {
		nm := NewNotificationManager("")

		nm.AddWebhook(WebhookConfig{ID: "webhook-1", Name: "First", URL: "https://example.com/1"})
		nm.AddWebhook(WebhookConfig{ID: "webhook-2", Name: "Second", URL: "https://example.com/2"})
		nm.AddWebhook(WebhookConfig{ID: "webhook-3", Name: "Third", URL: "https://example.com/3"})

		webhooks := nm.GetWebhooks()
		if len(webhooks) != 3 {
			t.Fatalf("expected 3 webhooks, got %d", len(webhooks))
		}

		ids := make(map[string]bool)
		for _, wh := range webhooks {
			ids[wh.ID] = true
		}
		if !ids["webhook-1"] || !ids["webhook-2"] || !ids["webhook-3"] {
			t.Fatalf("missing expected webhook IDs: %v", ids)
		}
	})

	t.Run("get webhooks returns empty slice when none", func(t *testing.T) {
		nm := NewNotificationManager("")

		webhooks := nm.GetWebhooks()
		if webhooks == nil {
			t.Fatalf("expected empty slice, got nil")
		}
		if len(webhooks) != 0 {
			t.Fatalf("expected 0 webhooks, got %d", len(webhooks))
		}
	})
}

func TestWebhookUpdate(t *testing.T) {
	t.Parallel()
	t.Run("update existing webhook", func(t *testing.T) {
		nm := NewNotificationManager("")

		nm.AddWebhook(WebhookConfig{
			ID:      "webhook-1",
			Name:    "Original Name",
			URL:     "https://example.com/original",
			Enabled: true,
		})

		err := nm.UpdateWebhook("webhook-1", WebhookConfig{
			ID:      "webhook-1",
			Name:    "Updated Name",
			URL:     "https://example.com/updated",
			Enabled: false,
		})
		if err != nil {
			t.Fatalf("expected no error updating webhook, got %v", err)
		}

		webhooks := nm.GetWebhooks()
		if len(webhooks) != 1 {
			t.Fatalf("expected 1 webhook, got %d", len(webhooks))
		}
		if webhooks[0].Name != "Updated Name" {
			t.Fatalf("expected name 'Updated Name', got %q", webhooks[0].Name)
		}
		if webhooks[0].URL != "https://example.com/updated" {
			t.Fatalf("expected URL 'https://example.com/updated', got %q", webhooks[0].URL)
		}
		if webhooks[0].Enabled {
			t.Fatalf("expected enabled to be false")
		}
	})

	t.Run("update non-existent webhook returns error", func(t *testing.T) {
		nm := NewNotificationManager("")

		err := nm.UpdateWebhook("non-existent", WebhookConfig{
			ID:   "non-existent",
			Name: "Test",
		})
		if err == nil {
			t.Fatalf("expected error updating non-existent webhook, got nil")
		}
		if !strings.Contains(err.Error(), "webhook not found") {
			t.Fatalf("expected 'webhook not found' error, got: %v", err)
		}
	})
}

func TestWebhookDelete(t *testing.T) {
	t.Parallel()
	t.Run("delete existing webhook", func(t *testing.T) {
		nm := NewNotificationManager("")

		nm.AddWebhook(WebhookConfig{ID: "webhook-1", Name: "First"})
		nm.AddWebhook(WebhookConfig{ID: "webhook-2", Name: "Second"})

		err := nm.DeleteWebhook("webhook-1")
		if err != nil {
			t.Fatalf("expected no error deleting webhook, got %v", err)
		}

		webhooks := nm.GetWebhooks()
		if len(webhooks) != 1 {
			t.Fatalf("expected 1 webhook after delete, got %d", len(webhooks))
		}
		if webhooks[0].ID != "webhook-2" {
			t.Fatalf("expected remaining webhook ID 'webhook-2', got %q", webhooks[0].ID)
		}
	})

	t.Run("delete non-existent webhook returns error", func(t *testing.T) {
		nm := NewNotificationManager("")

		err := nm.DeleteWebhook("non-existent")
		if err == nil {
			t.Fatalf("expected error deleting non-existent webhook, got nil")
		}
		if !strings.Contains(err.Error(), "webhook not found") {
			t.Fatalf("expected 'webhook not found' error, got: %v", err)
		}
	})

	t.Run("delete from middle of list", func(t *testing.T) {
		nm := NewNotificationManager("")

		nm.AddWebhook(WebhookConfig{ID: "webhook-1", Name: "First"})
		nm.AddWebhook(WebhookConfig{ID: "webhook-2", Name: "Second"})
		nm.AddWebhook(WebhookConfig{ID: "webhook-3", Name: "Third"})

		err := nm.DeleteWebhook("webhook-2")
		if err != nil {
			t.Fatalf("expected no error deleting middle webhook, got %v", err)
		}

		webhooks := nm.GetWebhooks()
		if len(webhooks) != 2 {
			t.Fatalf("expected 2 webhooks after delete, got %d", len(webhooks))
		}

		ids := make(map[string]bool)
		for _, wh := range webhooks {
			ids[wh.ID] = true
		}
		if !ids["webhook-1"] || !ids["webhook-3"] {
			t.Fatalf("expected webhook-1 and webhook-3 to remain, got: %v", ids)
		}
		if ids["webhook-2"] {
			t.Fatalf("webhook-2 should have been deleted")
		}
	})
}

func TestTemplateFuncMap(t *testing.T) {
	t.Parallel()
	funcs := templateFuncMap()

	t.Run("title function", func(t *testing.T) {
		titleFn := funcs["title"].(func(string) string)

		// Empty string returns empty
		if got := titleFn(""); got != "" {
			t.Fatalf("expected empty string, got %q", got)
		}

		// Single character uppercased
		if got := titleFn("a"); got != "A" {
			t.Fatalf("expected 'A', got %q", got)
		}

		// Already uppercase single character
		if got := titleFn("Z"); got != "Z" {
			t.Fatalf("expected 'Z', got %q", got)
		}

		// Multi-character: first upper, rest lower
		if got := titleFn("HELLO"); got != "Hello" {
			t.Fatalf("expected 'Hello', got %q", got)
		}

		if got := titleFn("hello"); got != "Hello" {
			t.Fatalf("expected 'Hello', got %q", got)
		}

		if got := titleFn("hElLo"); got != "Hello" {
			t.Fatalf("expected 'Hello', got %q", got)
		}
	})

	t.Run("upper function", func(t *testing.T) {
		upperFn := funcs["upper"].(func(string) string)

		if got := upperFn("hello"); got != "HELLO" {
			t.Fatalf("expected 'HELLO', got %q", got)
		}

		if got := upperFn(""); got != "" {
			t.Fatalf("expected empty string, got %q", got)
		}

		if got := upperFn("Hello World"); got != "HELLO WORLD" {
			t.Fatalf("expected 'HELLO WORLD', got %q", got)
		}
	})

	t.Run("lower function", func(t *testing.T) {
		lowerFn := funcs["lower"].(func(string) string)

		if got := lowerFn("HELLO"); got != "hello" {
			t.Fatalf("expected 'hello', got %q", got)
		}

		if got := lowerFn(""); got != "" {
			t.Fatalf("expected empty string, got %q", got)
		}

		if got := lowerFn("Hello World"); got != "hello world" {
			t.Fatalf("expected 'hello world', got %q", got)
		}
	})

	t.Run("printf function", func(t *testing.T) {
		printfFn := funcs["printf"].(func(string, ...any) string)

		if got := printfFn("hello %s", "world"); got != "hello world" {
			t.Fatalf("expected 'hello world', got %q", got)
		}

		if got := printfFn("value: %d", 42); got != "value: 42" {
			t.Fatalf("expected 'value: 42', got %q", got)
		}

		if got := printfFn("%.2f%%", 95.5); got != "95.50%" {
			t.Fatalf("expected '95.50%%', got %q", got)
		}
	})

	t.Run("urlquery function", func(t *testing.T) {
		urlqueryFn := funcs["urlquery"].(func(...any) string)

		if got := urlqueryFn("hello world"); got != "hello+world" {
			t.Fatalf("expected 'hello+world', got %q", got)
		}

		if got := urlqueryFn("a=b&c=d"); got != "a%3Db%26c%3Dd" {
			t.Fatalf("expected 'a%%3Db%%26c%%3Dd', got %q", got)
		}

		if got := urlqueryFn("special: +/?#"); got != "special%3A+%2B%2F%3F%23" {
			t.Fatalf("expected 'special%%3A+%%2B%%2F%%3F%%23', got %q", got)
		}
	})

	t.Run("urlencode function (alias)", func(t *testing.T) {
		urlencodeFn := funcs["urlencode"].(func(...any) string)

		// Should behave identically to urlquery
		if got := urlencodeFn("hello world"); got != "hello+world" {
			t.Fatalf("expected 'hello+world', got %q", got)
		}

		if got := urlencodeFn("test@example.com"); got != "test%40example.com" {
			t.Fatalf("expected 'test%%40example.com', got %q", got)
		}
	})

	t.Run("urlpath function", func(t *testing.T) {
		urlpathFn := funcs["urlpath"].(func(string) string)

		// Spaces encoded as %20, not +
		if got := urlpathFn("hello world"); got != "hello%20world" {
			t.Fatalf("expected 'hello%%20world', got %q", got)
		}

		// Slashes encoded
		if got := urlpathFn("path/to/file"); got != "path%2Fto%2Ffile" {
			t.Fatalf("expected 'path%%2Fto%%2Ffile', got %q", got)
		}

		if got := urlpathFn(""); got != "" {
			t.Fatalf("expected empty string, got %q", got)
		}
	})

	t.Run("pathescape function", func(t *testing.T) {
		pathescapeFn := funcs["pathescape"].(func(string) string)

		// Should behave identically to urlpath
		if got := pathescapeFn("hello world"); got != "hello%20world" {
			t.Fatalf("expected 'hello%%20world', got %q", got)
		}

		if got := pathescapeFn("segment/with/slashes"); got != "segment%2Fwith%2Fslashes" {
			t.Fatalf("expected 'segment%%2Fwith%%2Fslashes', got %q", got)
		}

		// Special characters
		if got := pathescapeFn("test?query=1"); got != "test%3Fquery=1" {
			t.Fatalf("expected 'test%%3Fquery=1', got %q", got)
		}
	})
}

func TestGetEmailConfig(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManager("")

	config := EmailConfig{
		Enabled:  true,
		SMTPHost: "smtp.example.com",
		SMTPPort: 587,
		Username: "user@example.com",
		Password: "secret",
		From:     "alerts@example.com",
		To:       []string{"admin@example.com", "ops@example.com"},
		StartTLS: true,
	}
	nm.SetEmailConfig(config)

	got := nm.GetEmailConfig()

	if !got.Enabled {
		t.Fatalf("expected enabled to be true")
	}
	if got.SMTPHost != "smtp.example.com" {
		t.Fatalf("expected host 'smtp.example.com', got %q", got.SMTPHost)
	}
	if got.SMTPPort != 587 {
		t.Fatalf("expected port 587, got %d", got.SMTPPort)
	}
	if got.Username != "user@example.com" {
		t.Fatalf("expected username 'user@example.com', got %q", got.Username)
	}
	if got.From != "alerts@example.com" {
		t.Fatalf("expected from 'alerts@example.com', got %q", got.From)
	}
	if len(got.To) != 2 {
		t.Fatalf("expected 2 recipients, got %d", len(got.To))
	}
	if !got.StartTLS {
		t.Fatalf("expected startTLS to be true")
	}
}

func TestSetEmailConfig_NormalizesInvalidValues(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	nm := NewNotificationManager("")
	defer nm.Stop()

	nm.SetEmailConfig(EmailConfig{
		Enabled:   true,
		Provider:  "  Custom SMTP  ",
		SMTPHost:  " smtp.example.com ",
		SMTPPort:  70000,
		Username:  " user@example.com ",
		Password:  "secret",
		From:      " alerts@example.com ",
		To:        []string{" admin@example.com ", "", "ADMIN@example.com", "ops@example.com"},
		StartTLS:  true,
		RateLimit: -5,
	})

	got := nm.GetEmailConfig()
	if got.Provider != "Custom SMTP" {
		t.Fatalf("expected provider to be trimmed, got %q", got.Provider)
	}
	if got.SMTPHost != "smtp.example.com" {
		t.Fatalf("expected SMTP host to be trimmed, got %q", got.SMTPHost)
	}
	if got.SMTPPort != defaultSMTPPort {
		t.Fatalf("expected invalid SMTP port to default to %d, got %d", defaultSMTPPort, got.SMTPPort)
	}
	if got.Username != "user@example.com" {
		t.Fatalf("expected username to be trimmed, got %q", got.Username)
	}
	if got.From != "alerts@example.com" {
		t.Fatalf("expected from address to be trimmed, got %q", got.From)
	}
	if len(got.To) != 2 {
		t.Fatalf("expected deduplicated recipient list of length 2, got %d (%v)", len(got.To), got.To)
	}
	if got.To[0] != "admin@example.com" {
		t.Fatalf("expected first recipient to be normalized, got %q", got.To[0])
	}
	if got.To[1] != "ops@example.com" {
		t.Fatalf("expected second recipient to be preserved, got %q", got.To[1])
	}
	if got.RateLimit != 0 {
		t.Fatalf("expected invalid negative rate limit to normalize to default behavior (0), got %d", got.RateLimit)
	}

	if nm.emailManager == nil {
		t.Fatalf("expected email manager to be initialized")
	}
	if nm.emailManager.config.RateLimit != defaultEmailRateLimit {
		t.Fatalf("expected effective email rate limit to default to %d, got %d", defaultEmailRateLimit, nm.emailManager.config.RateLimit)
	}
}

func TestBuildApprisePayload(t *testing.T) {
	t.Parallel()
	t.Run("nil alerts filtered out", func(t *testing.T) {
		alertList := []*alerts.Alert{
			nil,
			{ID: "test-1", ResourceName: "VM1", Level: "warning", Message: "test", Value: 80, Threshold: 75},
			nil,
		}
		title, body, notifyType := buildApprisePayload(alertList, "")
		if title == "" || body == "" {
			t.Fatalf("expected non-empty title and body, got title=%q, body=%q", title, body)
		}
		if notifyType != "warning" {
			t.Fatalf("expected warning notify type, got %q", notifyType)
		}
	})

	t.Run("all nil alerts returns empty", func(t *testing.T) {
		alertList := []*alerts.Alert{nil, nil}
		title, body, notifyType := buildApprisePayload(alertList, "")
		if title != "" || body != "" {
			t.Fatalf("expected empty title and body for all-nil list")
		}
		if notifyType != "info" {
			t.Fatalf("expected info notify type for empty, got %q", notifyType)
		}
	})

	t.Run("multiple alerts changes title", func(t *testing.T) {
		alertList := []*alerts.Alert{
			{ID: "test-1", ResourceName: "VM1", Level: "warning", Message: "test1", Value: 80, Threshold: 75},
			{ID: "test-2", ResourceName: "VM2", Level: "critical", Message: "test2", Value: 95, Threshold: 90},
		}
		title, _, _ := buildApprisePayload(alertList, "")
		if !strings.Contains(title, "(2)") {
			t.Fatalf("expected title to contain count for multiple alerts, got %q", title)
		}
	})
}

func TestBuildResolvedNotificationContent(t *testing.T) {
	t.Parallel()
	t.Run("nil alert list returns empty strings", func(t *testing.T) {
		title, htmlBody, textBody := buildResolvedNotificationContent(nil, time.Now(), "")
		if title != "" || htmlBody != "" || textBody != "" {
			t.Fatalf("expected empty strings for nil list, got title=%q, htmlBody=%q, textBody=%q", title, htmlBody, textBody)
		}
	})

	t.Run("empty alert list returns empty strings", func(t *testing.T) {
		title, htmlBody, textBody := buildResolvedNotificationContent([]*alerts.Alert{}, time.Now(), "")
		if title != "" || htmlBody != "" || textBody != "" {
			t.Fatalf("expected empty strings for empty list, got title=%q, htmlBody=%q, textBody=%q", title, htmlBody, textBody)
		}
	})

	t.Run("list with only nil alerts returns empty strings", func(t *testing.T) {
		title, htmlBody, textBody := buildResolvedNotificationContent([]*alerts.Alert{nil, nil, nil}, time.Now(), "")
		if title != "" || htmlBody != "" || textBody != "" {
			t.Fatalf("expected empty strings for nil-only list, got title=%q, htmlBody=%q, textBody=%q", title, htmlBody, textBody)
		}
	})

	t.Run("single alert generates correct title and body", func(t *testing.T) {
		startTime := time.Date(2024, 1, 15, 10, 30, 0, 0, time.UTC)
		resolvedAt := time.Date(2024, 1, 15, 11, 0, 0, 0, time.UTC)

		alert := &alerts.Alert{
			ID:           "test-alert-1",
			Type:         "cpu",
			Level:        alerts.AlertLevelWarning,
			ResourceName: "vm-100",
			Message:      "CPU usage exceeded threshold",
			StartTime:    startTime,
			Node:         "pve1",
			Instance:     "vm-100",
			Threshold:    80,
			Value:        95.5,
		}

		title, htmlBody, textBody := buildResolvedNotificationContent([]*alerts.Alert{alert}, resolvedAt, "")

		expectedTitle := "Pulse alert resolved: vm-100"
		if title != expectedTitle {
			t.Fatalf("expected title %q, got %q", expectedTitle, title)
		}

		// Check text body contains expected elements
		if !strings.Contains(textBody, "Resolved at 2024-01-15T11:00:00Z") {
			t.Fatalf("expected resolved timestamp in body, got: %s", textBody)
		}
		if !strings.Contains(textBody, "[WARNING] vm-100") {
			t.Fatalf("expected alert level and resource name in body, got: %s", textBody)
		}
		if !strings.Contains(textBody, "CPU usage exceeded threshold") {
			t.Fatalf("expected message in body, got: %s", textBody)
		}
		if !strings.Contains(textBody, "Started: 2024-01-15T10:30:00Z") {
			t.Fatalf("expected start time in body, got: %s", textBody)
		}
		if !strings.Contains(textBody, "Cleared: 2024-01-15T11:00:00Z") {
			t.Fatalf("expected cleared time in body, got: %s", textBody)
		}
		if !strings.Contains(textBody, "Node: pve1") {
			t.Fatalf("expected node in body, got: %s", textBody)
		}
		if !strings.Contains(textBody, "Last value 95.50 (threshold 80.00)") {
			t.Fatalf("expected threshold/value in body, got: %s", textBody)
		}

		// Check HTML body wraps in pre tag
		if !strings.Contains(htmlBody, "<pre style=") {
			t.Fatalf("expected HTML body to start with <pre> tag, got: %s", htmlBody)
		}
		if !strings.Contains(htmlBody, "</pre>") {
			t.Fatalf("expected HTML body to end with </pre> tag, got: %s", htmlBody)
		}
	})

	t.Run("multiple alerts generate plural title", func(t *testing.T) {
		alert1 := &alerts.Alert{
			ID:           "alert-1",
			Level:        alerts.AlertLevelWarning,
			ResourceName: "vm-100",
		}
		alert2 := &alerts.Alert{
			ID:           "alert-2",
			Level:        alerts.AlertLevelCritical,
			ResourceName: "vm-101",
		}
		alert3 := &alerts.Alert{
			ID:           "alert-3",
			Level:        alerts.AlertLevelWarning,
			ResourceName: "vm-102",
		}

		title, _, textBody := buildResolvedNotificationContent([]*alerts.Alert{alert1, alert2, alert3}, time.Now(), "")

		expectedTitle := "Pulse alerts resolved (3)"
		if title != expectedTitle {
			t.Fatalf("expected title %q, got %q", expectedTitle, title)
		}

		// Verify all alerts are in the body
		if !strings.Contains(textBody, "[WARNING] vm-100") {
			t.Fatalf("expected alert1 in body, got: %s", textBody)
		}
		if !strings.Contains(textBody, "[CRITICAL] vm-101") {
			t.Fatalf("expected alert2 in body, got: %s", textBody)
		}
		if !strings.Contains(textBody, "[WARNING] vm-102") {
			t.Fatalf("expected alert3 in body, got: %s", textBody)
		}
	})

	t.Run("zero resolvedAt uses current time", func(t *testing.T) {
		alert := &alerts.Alert{
			ID:           "test-alert",
			Level:        alerts.AlertLevelWarning,
			ResourceName: "vm-100",
		}

		beforeCall := time.Now()
		_, _, textBody := buildResolvedNotificationContent([]*alerts.Alert{alert}, time.Time{}, "")
		afterCall := time.Now()

		// The resolved timestamp should be between beforeCall and afterCall
		if !strings.Contains(textBody, "Resolved at") {
			t.Fatalf("expected 'Resolved at' in body, got: %s", textBody)
		}

		// Extract the timestamp from the body and verify it's reasonable
		// The format is "Resolved at 2024-01-15T11:00:00Z" or similar
		lines := strings.Split(textBody, "\n")
		if len(lines) == 0 {
			t.Fatalf("expected at least one line in body")
		}
		firstLine := lines[0]
		if !strings.HasPrefix(firstLine, "Resolved at ") {
			t.Fatalf("expected first line to start with 'Resolved at ', got: %s", firstLine)
		}
		timestampStr := strings.TrimPrefix(firstLine, "Resolved at ")
		parsedTime, err := time.Parse(time.RFC3339, timestampStr)
		if err != nil {
			t.Fatalf("failed to parse timestamp %q: %v", timestampStr, err)
		}
		if parsedTime.Before(beforeCall.Add(-time.Second)) || parsedTime.After(afterCall.Add(time.Second)) {
			t.Fatalf("expected timestamp between %v and %v, got %v", beforeCall, afterCall, parsedTime)
		}
	})

	t.Run("public URL is appended when provided", func(t *testing.T) {
		alert := &alerts.Alert{
			ID:           "test-alert",
			Level:        alerts.AlertLevelWarning,
			ResourceName: "vm-100",
		}

		_, _, textBody := buildResolvedNotificationContent([]*alerts.Alert{alert}, time.Now(), "https://pulse.example.com")

		if !strings.Contains(textBody, "Dashboard: https://pulse.example.com") {
			t.Fatalf("expected dashboard URL in body, got: %s", textBody)
		}
	})

	t.Run("public URL is not appended when empty", func(t *testing.T) {
		alert := &alerts.Alert{
			ID:           "test-alert",
			Level:        alerts.AlertLevelWarning,
			ResourceName: "vm-100",
		}

		_, _, textBody := buildResolvedNotificationContent([]*alerts.Alert{alert}, time.Now(), "")

		if strings.Contains(textBody, "Dashboard:") {
			t.Fatalf("expected no dashboard URL in body, got: %s", textBody)
		}
	})

	t.Run("HTML body properly escapes content", func(t *testing.T) {
		alert := &alerts.Alert{
			ID:           "test-alert",
			Level:        alerts.AlertLevelWarning,
			ResourceName: "<script>alert('xss')</script>",
			Message:      "Value > threshold & alert triggered",
		}

		_, htmlBody, _ := buildResolvedNotificationContent([]*alerts.Alert{alert}, time.Now(), "")

		// Check that HTML special characters are escaped
		if strings.Contains(htmlBody, "<script>") {
			t.Fatalf("expected <script> to be escaped in HTML body, got: %s", htmlBody)
		}
		if !strings.Contains(htmlBody, "&lt;script&gt;") {
			t.Fatalf("expected &lt;script&gt; in HTML body, got: %s", htmlBody)
		}
		if strings.Contains(htmlBody, "& alert") {
			t.Fatalf("expected & to be escaped in HTML body, got: %s", htmlBody)
		}
		if !strings.Contains(htmlBody, "&amp; alert") {
			t.Fatalf("expected &amp; in HTML body, got: %s", htmlBody)
		}
		if strings.Contains(htmlBody, "> threshold") {
			t.Fatalf("expected > to be escaped in HTML body, got: %s", htmlBody)
		}
		if !strings.Contains(htmlBody, "&gt; threshold") {
			t.Fatalf("expected &gt; in HTML body, got: %s", htmlBody)
		}
	})

	t.Run("mixed nil and valid alerts filters correctly", func(t *testing.T) {
		alert1 := &alerts.Alert{
			ID:           "alert-1",
			Level:        alerts.AlertLevelWarning,
			ResourceName: "vm-100",
		}
		alert2 := &alerts.Alert{
			ID:           "alert-2",
			Level:        alerts.AlertLevelCritical,
			ResourceName: "vm-101",
		}

		title, _, textBody := buildResolvedNotificationContent([]*alerts.Alert{nil, alert1, nil, alert2, nil}, time.Now(), "")

		expectedTitle := "Pulse alerts resolved (2)"
		if title != expectedTitle {
			t.Fatalf("expected title %q, got %q", expectedTitle, title)
		}

		if !strings.Contains(textBody, "[WARNING] vm-100") {
			t.Fatalf("expected alert1 in body, got: %s", textBody)
		}
		if !strings.Contains(textBody, "[CRITICAL] vm-101") {
			t.Fatalf("expected alert2 in body, got: %s", textBody)
		}
	})

	t.Run("instance not shown when same as node", func(t *testing.T) {
		alert := &alerts.Alert{
			ID:           "test-alert",
			Level:        alerts.AlertLevelWarning,
			ResourceName: "pve1",
			Node:         "pve1",
			Instance:     "pve1", // Same as node
		}

		_, _, textBody := buildResolvedNotificationContent([]*alerts.Alert{alert}, time.Now(), "")

		if !strings.Contains(textBody, "Node: pve1") {
			t.Fatalf("expected node in body, got: %s", textBody)
		}
		// Instance line should not appear when same as node
		if strings.Contains(textBody, "Instance: pve1") {
			t.Fatalf("expected instance to be omitted when same as node, got: %s", textBody)
		}
	})

	t.Run("instance shown when different from node", func(t *testing.T) {
		alert := &alerts.Alert{
			ID:           "test-alert",
			Level:        alerts.AlertLevelWarning,
			ResourceName: "vm-100",
			Node:         "pve1",
			Instance:     "vm-100", // Different from node
		}

		_, _, textBody := buildResolvedNotificationContent([]*alerts.Alert{alert}, time.Now(), "")

		if !strings.Contains(textBody, "Node: pve1") {
			t.Fatalf("expected node in body, got: %s", textBody)
		}
		if !strings.Contains(textBody, "Instance: vm-100") {
			t.Fatalf("expected instance in body when different from node, got: %s", textBody)
		}
	})

	t.Run("threshold and value only shown when non-zero", func(t *testing.T) {
		alertWithValues := &alerts.Alert{
			ID:           "test-alert-1",
			Level:        alerts.AlertLevelWarning,
			ResourceName: "vm-100",
			Threshold:    80,
			Value:        95,
		}
		alertWithoutValues := &alerts.Alert{
			ID:           "test-alert-2",
			Level:        alerts.AlertLevelWarning,
			ResourceName: "vm-101",
			Threshold:    0,
			Value:        0,
		}

		_, _, textBodyWith := buildResolvedNotificationContent([]*alerts.Alert{alertWithValues}, time.Now(), "")
		_, _, textBodyWithout := buildResolvedNotificationContent([]*alerts.Alert{alertWithoutValues}, time.Now(), "")

		if !strings.Contains(textBodyWith, "Last value 95.00 (threshold 80.00)") {
			t.Fatalf("expected threshold/value in body with values, got: %s", textBodyWith)
		}
		if strings.Contains(textBodyWithout, "Last value") {
			t.Fatalf("expected no threshold/value in body without values, got: %s", textBodyWithout)
		}
	})
}

func TestPrepareWebhookData(t *testing.T) {
	t.Parallel()
	t.Run("uses publicURL as instance when set", func(t *testing.T) {
		nm := &NotificationManager{publicURL: "http://example.com"}
		alert := &alerts.Alert{
			ID:           "test-1",
			Level:        alerts.AlertLevelWarning,
			Type:         "cpu",
			ResourceName: "vm-100",
			ResourceID:   "100",
			Node:         "pve1",
			Instance:     "some-instance",
			Message:      "CPU high",
			Value:        85.0,
			Threshold:    80.0,
			StartTime:    time.Now().Add(-5 * time.Minute),
		}

		result := nm.prepareWebhookData(alert, nil)

		if result.Instance != "http://example.com" {
			t.Fatalf("expected instance to be publicURL 'http://example.com', got %q", result.Instance)
		}
	})

	t.Run("uses publicURL with trailing slash trimmed", func(t *testing.T) {
		nm := &NotificationManager{publicURL: "http://example.com/"}
		alert := &alerts.Alert{
			ID:        "test-1",
			StartTime: time.Now(),
		}

		result := nm.prepareWebhookData(alert, nil)

		if result.Instance != "http://example.com" {
			t.Fatalf("expected trailing slash to be trimmed, got %q", result.Instance)
		}
	})

	t.Run("uses alert.Instance when it is a URL and publicURL not set", func(t *testing.T) {
		nm := &NotificationManager{}
		alert := &alerts.Alert{
			ID:        "test-1",
			Instance:  "https://alert-instance.example.com",
			StartTime: time.Now(),
		}

		result := nm.prepareWebhookData(alert, nil)

		if result.Instance != "https://alert-instance.example.com" {
			t.Fatalf("expected instance to be alert.Instance URL, got %q", result.Instance)
		}
	})

	t.Run("uses alert.Instance with http prefix", func(t *testing.T) {
		nm := &NotificationManager{}
		alert := &alerts.Alert{
			ID:        "test-1",
			Instance:  "http://local-instance.example.com",
			StartTime: time.Now(),
		}

		result := nm.prepareWebhookData(alert, nil)

		if result.Instance != "http://local-instance.example.com" {
			t.Fatalf("expected instance to be alert.Instance URL, got %q", result.Instance)
		}
	})

	t.Run("instance is empty when no publicURL and alert.Instance is not a URL", func(t *testing.T) {
		nm := &NotificationManager{}
		alert := &alerts.Alert{
			ID:        "test-1",
			Instance:  "pve1",
			StartTime: time.Now(),
		}

		result := nm.prepareWebhookData(alert, nil)

		if result.Instance != "" {
			t.Fatalf("expected instance to be empty, got %q", result.Instance)
		}
	})

	t.Run("extracts resourceType from metadata", func(t *testing.T) {
		nm := &NotificationManager{}
		alert := &alerts.Alert{
			ID:        "test-1",
			StartTime: time.Now(),
			Metadata: map[string]interface{}{
				"resourceType": "qemu",
				"other":        "value",
			},
		}

		result := nm.prepareWebhookData(alert, nil)

		if result.ResourceType != "qemu" {
			t.Fatalf("expected resourceType 'qemu', got %q", result.ResourceType)
		}
	})

	t.Run("builds a language-neutral key from canonical alert identity", func(t *testing.T) {
		nm := &NotificationManager{}
		alert := &alerts.Alert{
			ID:        "test-1",
			Type:      "disk",
			StartTime: time.Now(),
			Metadata: map[string]interface{}{
				"canonicalAlertKind": "metric-threshold",
			},
		}

		result := nm.prepareWebhookData(alert, nil)

		if result.MessageKey != "metric-threshold.disk" {
			t.Fatalf("expected canonical message key, got %q", result.MessageKey)
		}
	})

	t.Run("uses alert type as the message key for legacy alert paths", func(t *testing.T) {
		nm := &NotificationManager{}
		alert := &alerts.Alert{ID: "test-1", Type: "connectivity", StartTime: time.Now()}

		result := nm.prepareWebhookData(alert, nil)

		if result.MessageKey != "connectivity" {
			t.Fatalf("expected legacy message key, got %q", result.MessageKey)
		}
	})

	t.Run("resourceType empty when not in metadata", func(t *testing.T) {
		nm := &NotificationManager{}
		alert := &alerts.Alert{
			ID:        "test-1",
			StartTime: time.Now(),
			Metadata: map[string]interface{}{
				"other": "value",
			},
		}

		result := nm.prepareWebhookData(alert, nil)

		if result.ResourceType != "" {
			t.Fatalf("expected resourceType to be empty, got %q", result.ResourceType)
		}
	})

	t.Run("handles nil metadata", func(t *testing.T) {
		nm := &NotificationManager{}
		alert := &alerts.Alert{
			ID:        "test-1",
			StartTime: time.Now(),
			Metadata:  nil,
		}

		result := nm.prepareWebhookData(alert, nil)

		if result.ResourceType != "" {
			t.Fatalf("expected resourceType to be empty with nil metadata, got %q", result.ResourceType)
		}
		if result.Metadata != nil {
			t.Fatalf("expected Metadata to be nil, got %v", result.Metadata)
		}
	})

	t.Run("copies metadata to avoid mutation", func(t *testing.T) {
		nm := &NotificationManager{}
		originalMetadata := map[string]interface{}{
			"key1": "value1",
			"key2": 123,
		}
		alert := &alerts.Alert{
			ID:        "test-1",
			StartTime: time.Now(),
			Metadata:  originalMetadata,
		}

		result := nm.prepareWebhookData(alert, nil)

		// Modify the result metadata
		result.Metadata["key1"] = "modified"
		result.Metadata["key3"] = "new"

		// Original should be unchanged
		if originalMetadata["key1"] != "value1" {
			t.Fatalf("expected original metadata to be unchanged, got key1=%v", originalMetadata["key1"])
		}
		if _, exists := originalMetadata["key3"]; exists {
			t.Fatalf("expected original metadata to not have key3")
		}
	})

	t.Run("rounds Value and Threshold to 1 decimal place", func(t *testing.T) {
		nm := &NotificationManager{}
		alert := &alerts.Alert{
			ID:        "test-1",
			StartTime: time.Now(),
			Value:     65.123,
			Threshold: 80.987,
		}

		result := nm.prepareWebhookData(alert, nil)

		if result.Value != 65.1 {
			t.Fatalf("expected Value to be 65.1, got %v", result.Value)
		}
		if result.Threshold != 81.0 {
			t.Fatalf("expected Threshold to be 81.0, got %v", result.Threshold)
		}
	})

	t.Run("rounds Value that needs rounding down", func(t *testing.T) {
		nm := &NotificationManager{}
		alert := &alerts.Alert{
			ID:        "test-1",
			StartTime: time.Now(),
			Value:     65.14,
			Threshold: 80.04,
		}

		result := nm.prepareWebhookData(alert, nil)

		if result.Value != 65.1 {
			t.Fatalf("expected Value to be 65.1, got %v", result.Value)
		}
		if result.Threshold != 80.0 {
			t.Fatalf("expected Threshold to be 80.0, got %v", result.Threshold)
		}
	})

	t.Run("AckTime is empty when alert.AckTime is nil", func(t *testing.T) {
		nm := &NotificationManager{}
		alert := &alerts.Alert{
			ID:        "test-1",
			StartTime: time.Now(),
			AckTime:   nil,
		}

		result := nm.prepareWebhookData(alert, nil)

		if result.AckTime != "" {
			t.Fatalf("expected AckTime to be empty, got %q", result.AckTime)
		}
	})

	t.Run("AckTime is formatted when alert.AckTime is set", func(t *testing.T) {
		nm := &NotificationManager{}
		ackTime := time.Date(2024, 6, 15, 10, 30, 0, 0, time.UTC)
		alert := &alerts.Alert{
			ID:        "test-1",
			StartTime: time.Now(),
			AckTime:   &ackTime,
		}

		result := nm.prepareWebhookData(alert, nil)

		expected := "2024-06-15T10:30:00Z"
		if result.AckTime != expected {
			t.Fatalf("expected AckTime to be %q, got %q", expected, result.AckTime)
		}
	})

	t.Run("custom fields are passed through", func(t *testing.T) {
		nm := &NotificationManager{}
		alert := &alerts.Alert{
			ID:        "test-1",
			StartTime: time.Now(),
		}
		customFields := map[string]interface{}{
			"token":      "token123",
			"user_key":   "user456",
			"priority":   1,
			"is_enabled": true,
		}

		result := nm.prepareWebhookData(alert, customFields)

		if result.CustomFields == nil {
			t.Fatalf("expected CustomFields to be set")
		}
		if result.CustomFields["token"] != "token123" {
			t.Fatalf("expected token to be 'token123', got %v", result.CustomFields["token"])
		}
		if result.CustomFields["user_key"] != "user456" {
			t.Fatalf("expected user_key to be 'user456', got %v", result.CustomFields["user_key"])
		}
		if result.CustomFields["priority"] != 1 {
			t.Fatalf("expected priority to be 1, got %v", result.CustomFields["priority"])
		}
		if result.CustomFields["is_enabled"] != true {
			t.Fatalf("expected is_enabled to be true, got %v", result.CustomFields["is_enabled"])
		}
	})

	t.Run("nil custom fields results in nil CustomFields", func(t *testing.T) {
		nm := &NotificationManager{}
		alert := &alerts.Alert{
			ID:        "test-1",
			StartTime: time.Now(),
		}

		result := nm.prepareWebhookData(alert, nil)

		if result.CustomFields != nil {
			t.Fatalf("expected CustomFields to be nil, got %v", result.CustomFields)
		}
	})

	t.Run("all alert fields are copied correctly", func(t *testing.T) {
		nm := &NotificationManager{publicURL: "http://pulse.local"}
		ackTime := time.Date(2024, 6, 15, 11, 0, 0, 0, time.UTC)
		startTime := time.Date(2024, 6, 15, 10, 0, 0, 0, time.UTC)
		alert := &alerts.Alert{
			ID:           "alert-123",
			Level:        alerts.AlertLevelCritical,
			Type:         "memory",
			ResourceName: "vm-200",
			ResourceID:   "200",
			Node:         "pve2",
			Instance:     "vm-200-instance",
			Message:      "Memory usage critical",
			Value:        95.5,
			Threshold:    90.0,
			StartTime:    startTime,
			Acknowledged: true,
			AckTime:      &ackTime,
			AckUser:      "admin",
			Metadata: map[string]interface{}{
				"resourceType": "lxc",
			},
		}

		result := nm.prepareWebhookData(alert, nil)

		if result.ID != "alert-123" {
			t.Fatalf("expected ID 'alert-123', got %q", result.ID)
		}
		if result.Level != "critical" {
			t.Fatalf("expected Level 'critical', got %q", result.Level)
		}
		if result.Type != "memory" {
			t.Fatalf("expected Type 'memory', got %q", result.Type)
		}
		if result.ResourceName != "vm-200" {
			t.Fatalf("expected ResourceName 'vm-200', got %q", result.ResourceName)
		}
		if result.ResourceID != "200" {
			t.Fatalf("expected ResourceID '200', got %q", result.ResourceID)
		}
		if result.Node != "pve2" {
			t.Fatalf("expected Node 'pve2', got %q", result.Node)
		}
		if result.Message != "Memory usage critical" {
			t.Fatalf("expected Message 'Memory usage critical', got %q", result.Message)
		}
		if result.Value != 95.5 {
			t.Fatalf("expected Value 95.5, got %v", result.Value)
		}
		if result.Threshold != 90.0 {
			t.Fatalf("expected Threshold 90.0, got %v", result.Threshold)
		}
		if result.StartTime != "2024-06-15T10:00:00Z" {
			t.Fatalf("expected StartTime '2024-06-15T10:00:00Z', got %q", result.StartTime)
		}
		if result.Acknowledged != true {
			t.Fatalf("expected Acknowledged true, got %v", result.Acknowledged)
		}
		if result.AckTime != "2024-06-15T11:00:00Z" {
			t.Fatalf("expected AckTime '2024-06-15T11:00:00Z', got %q", result.AckTime)
		}
		if result.AckUser != "admin" {
			t.Fatalf("expected AckUser 'admin', got %q", result.AckUser)
		}
		if result.ResourceType != "lxc" {
			t.Fatalf("expected ResourceType 'lxc', got %q", result.ResourceType)
		}
		if result.AlertCount != 1 {
			t.Fatalf("expected AlertCount 1, got %d", result.AlertCount)
		}
	})

	t.Run("duration is formatted", func(t *testing.T) {
		nm := &NotificationManager{}
		alert := &alerts.Alert{
			ID:        "test-1",
			StartTime: time.Now().Add(-65 * time.Minute),
		}

		result := nm.prepareWebhookData(alert, nil)

		// Duration should be approximately "1h5m" or similar
		if result.Duration == "" {
			t.Fatalf("expected Duration to be set, got empty string")
		}
		// Duration format is handled by formatWebhookDuration, just verify it's non-empty
		if !strings.Contains(result.Duration, "h") && !strings.Contains(result.Duration, "m") {
			t.Fatalf("expected Duration to contain time units, got %q", result.Duration)
		}
	})

	t.Run("timestamp is set to current time", func(t *testing.T) {
		nm := &NotificationManager{}
		alert := &alerts.Alert{
			ID:        "test-1",
			StartTime: time.Now(),
		}

		before := time.Now()
		result := nm.prepareWebhookData(alert, nil)
		after := time.Now()

		parsedTime, err := time.Parse(time.RFC3339, result.Timestamp)
		if err != nil {
			t.Fatalf("failed to parse Timestamp: %v", err)
		}

		if parsedTime.Before(before.Add(-time.Second)) || parsedTime.After(after.Add(time.Second)) {
			t.Fatalf("expected Timestamp to be between %v and %v, got %v", before, after, parsedTime)
		}
	})
}

func TestCheckWebhookRateLimit(t *testing.T) {
	t.Parallel()
	t.Run("first request to new URL returns true and creates entry", func(t *testing.T) {
		nm := NewNotificationManager("")

		result := nm.checkWebhookRateLimit("https://example.com/webhook1")
		if !result {
			t.Fatalf("expected first request to return true")
		}

		nm.webhookRateMu.Lock()
		entry, exists := nm.webhookRateLimits["https://example.com/webhook1"]
		nm.webhookRateMu.Unlock()

		if !exists {
			t.Fatalf("expected entry to be created for webhook URL")
		}
		if entry.sentCount != 1 {
			t.Fatalf("expected sentCount to be 1, got %d", entry.sentCount)
		}
	})

	t.Run("multiple requests within window and under limit return true", func(t *testing.T) {
		nm := NewNotificationManager("")

		url := "https://example.com/webhook2"

		// Make multiple requests, all under the limit
		for i := 1; i <= WebhookRateLimitMax-1; i++ {
			result := nm.checkWebhookRateLimit(url)
			if !result {
				t.Fatalf("request %d should return true (under limit)", i)
			}
		}

		nm.webhookRateMu.Lock()
		entry := nm.webhookRateLimits[url]
		count := entry.sentCount
		nm.webhookRateMu.Unlock()

		if count != WebhookRateLimitMax-1 {
			t.Fatalf("expected sentCount to be %d, got %d", WebhookRateLimitMax-1, count)
		}
	})

	t.Run("requests at limit return false", func(t *testing.T) {
		nm := NewNotificationManager("")

		url := "https://example.com/webhook3"

		// Use up all allowed requests
		for i := 1; i <= WebhookRateLimitMax; i++ {
			result := nm.checkWebhookRateLimit(url)
			if !result {
				t.Fatalf("request %d should return true (at or under limit)", i)
			}
		}

		// Next request should be rate limited
		result := nm.checkWebhookRateLimit(url)
		if result {
			t.Fatalf("expected request beyond limit to return false")
		}

		nm.webhookRateMu.Lock()
		entry := nm.webhookRateLimits[url]
		count := entry.sentCount
		nm.webhookRateMu.Unlock()

		// Count should remain at max since rate-limited requests don't increment
		if count != WebhookRateLimitMax {
			t.Fatalf("expected sentCount to remain at %d, got %d", WebhookRateLimitMax, count)
		}
	})

	t.Run("requests after window expiry reset counter and return true", func(t *testing.T) {
		nm := NewNotificationManager("")

		url := "https://example.com/webhook4"

		// Make first request to create entry
		nm.checkWebhookRateLimit(url)

		// Manually set lastSent to a time beyond the window
		nm.webhookRateMu.Lock()
		entry := nm.webhookRateLimits[url]
		entry.lastSent = time.Now().Add(-WebhookRateLimitWindow - time.Second)
		entry.sentCount = WebhookRateLimitMax // Simulate being at the limit
		nm.webhookRateMu.Unlock()

		// Request after window expiry should succeed and reset counter
		result := nm.checkWebhookRateLimit(url)
		if !result {
			t.Fatalf("expected request after window expiry to return true")
		}

		nm.webhookRateMu.Lock()
		count := nm.webhookRateLimits[url].sentCount
		nm.webhookRateMu.Unlock()

		if count != 1 {
			t.Fatalf("expected sentCount to reset to 1, got %d", count)
		}
	})

	t.Run("different URLs have independent rate limits", func(t *testing.T) {
		nm := NewNotificationManager("")

		url1 := "https://example.com/webhook-a"
		url2 := "https://example.com/webhook-b"

		// Exhaust rate limit for url1
		for i := 1; i <= WebhookRateLimitMax; i++ {
			nm.checkWebhookRateLimit(url1)
		}

		// url1 should be rate limited
		if nm.checkWebhookRateLimit(url1) {
			t.Fatalf("expected url1 to be rate limited")
		}

		// url2 should still work (independent limit)
		if !nm.checkWebhookRateLimit(url2) {
			t.Fatalf("expected url2 to not be rate limited")
		}

		nm.webhookRateMu.Lock()
		count1 := nm.webhookRateLimits[url1].sentCount
		count2 := nm.webhookRateLimits[url2].sentCount
		nm.webhookRateMu.Unlock()

		if count1 != WebhookRateLimitMax {
			t.Fatalf("expected url1 sentCount to be %d, got %d", WebhookRateLimitMax, count1)
		}
		if count2 != 1 {
			t.Fatalf("expected url2 sentCount to be 1, got %d", count2)
		}
	})

	t.Run("stale webhook rate limit entries are cleaned up", func(t *testing.T) {
		nm := NewNotificationManager("")
		staleURL := "https://example.com/stale"
		freshURL := "https://example.com/fresh"

		nm.webhookRateMu.Lock()
		now := time.Now()
		nm.webhookRateLimits[staleURL] = &webhookRateLimit{
			lastSent:  now.Add(-WebhookRateLimitWindow - time.Second),
			sentCount: WebhookRateLimitMax,
		}
		nm.webhookRateLimits[freshURL] = &webhookRateLimit{
			lastSent:  now.Add(-WebhookRateLimitWindow + 2*time.Second),
			sentCount: 1,
		}
		nm.webhookRateCleanup = now.Add(-WebhookRateLimitWindow - time.Second)
		nm.webhookRateMu.Unlock()

		if !nm.checkWebhookRateLimit("https://example.com/current") {
			t.Fatalf("expected current webhook request to pass rate limit check")
		}

		nm.webhookRateMu.Lock()
		_, staleExists := nm.webhookRateLimits[staleURL]
		_, freshExists := nm.webhookRateLimits[freshURL]
		nm.webhookRateMu.Unlock()

		if staleExists {
			t.Fatalf("expected stale webhook limiter entry to be cleaned up")
		}
		if !freshExists {
			t.Fatalf("expected fresh webhook limiter entry to remain")
		}
	})
}

func TestGeneratePayloadFromTemplateWithService(t *testing.T) {
	t.Parallel()
	t.Run("valid JSON template", func(t *testing.T) {
		nm := &NotificationManager{}
		data := WebhookPayloadData{
			ResourceName: "test-vm",
			Message:      "CPU usage high",
			Level:        "warning",
		}
		template := `{"resource": "{{.ResourceName}}", "message": "{{.Message}}", "level": "{{.Level}}"}`

		result, err := nm.generatePayloadFromTemplateWithService(template, data, "generic")
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}

		expected := `{"resource": "test-vm", "message": "CPU usage high", "level": "warning"}`
		if string(result) != expected {
			t.Fatalf("expected %q, got %q", expected, string(result))
		}
	})

	t.Run("invalid template syntax", func(t *testing.T) {
		nm := &NotificationManager{}
		data := WebhookPayloadData{ResourceName: "test"}
		// Missing closing brace in template
		template := `{"resource": "{{.ResourceName}"}`

		_, err := nm.generatePayloadFromTemplateWithService(template, data, "generic")
		if err == nil {
			t.Fatal("expected error for invalid template syntax")
		}
		if !strings.Contains(err.Error(), "invalid template") {
			t.Fatalf("expected 'invalid template' in error, got %v", err)
		}
	})

	t.Run("template execution error - missing method", func(t *testing.T) {
		nm := &NotificationManager{}
		data := WebhookPayloadData{ResourceName: "test"}
		// Reference a non-existent field/method
		template := `{"value": "{{.NonExistentMethod}}"}`

		_, err := nm.generatePayloadFromTemplateWithService(template, data, "generic")
		if err == nil {
			t.Fatal("expected error for non-existent method")
		}
		if !strings.Contains(err.Error(), "template execution failed") {
			t.Fatalf("expected 'template execution failed' in error, got %v", err)
		}
	})

	t.Run("ntfy service skips JSON validation", func(t *testing.T) {
		nm := &NotificationManager{}
		data := WebhookPayloadData{
			ResourceName: "server1",
			Message:      "Alert triggered",
		}
		// Plain text template (not valid JSON)
		template := `Alert: {{.ResourceName}} - {{.Message}}`

		result, err := nm.generatePayloadFromTemplateWithService(template, data, "ntfy")
		if err != nil {
			t.Fatalf("expected no error for ntfy plain text, got %v", err)
		}

		expected := "Alert: server1 - Alert triggered"
		if string(result) != expected {
			t.Fatalf("expected %q, got %q", expected, string(result))
		}
	})

	t.Run("non-ntfy service validates JSON", func(t *testing.T) {
		nm := &NotificationManager{}
		data := WebhookPayloadData{ResourceName: "test"}
		// Plain text (invalid JSON) for non-ntfy service
		template := `Plain text: {{.ResourceName}}`

		_, err := nm.generatePayloadFromTemplateWithService(template, data, "slack")
		if err == nil {
			t.Fatal("expected error for non-JSON output on slack service")
		}
		if !strings.Contains(err.Error(), "template produced invalid JSON") {
			t.Fatalf("expected 'template produced invalid JSON' in error, got %v", err)
		}
	})

	t.Run("discord service validates JSON", func(t *testing.T) {
		nm := &NotificationManager{}
		data := WebhookPayloadData{
			ResourceName: "vm-100",
			Message:      "Memory threshold exceeded",
		}
		template := `{"content": "{{.ResourceName}}: {{.Message}}"}`

		result, err := nm.generatePayloadFromTemplateWithService(template, data, "discord")
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}

		expected := `{"content": "vm-100: Memory threshold exceeded"}`
		if string(result) != expected {
			t.Fatalf("expected %q, got %q", expected, string(result))
		}
	})

	t.Run("template with jsonString helper escapes special characters", func(t *testing.T) {
		nm := &NotificationManager{}
		data := WebhookPayloadData{
			ResourceName: `db "primary"`,
			Message:      "Line1\nLine2 with \"quotes\" and C:\\temp",
		}
		template := `{"resource":"{{.ResourceName | jsonString}}","message":"{{.Message | jsonString}}"}`

		result, err := nm.generatePayloadFromTemplateWithService(template, data, "generic")
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}

		var parsed map[string]interface{}
		if err := json.Unmarshal(result, &parsed); err != nil {
			t.Fatalf("result is not valid JSON: %v", err)
		}
		if parsed["resource"] != data.ResourceName {
			t.Fatalf("expected resource %q, got %v", data.ResourceName, parsed["resource"])
		}
		if parsed["message"] != data.Message {
			t.Fatalf("expected message %q, got %v", data.Message, parsed["message"])
		}
	})

	t.Run("teams adaptive resolved template escapes resource name", func(t *testing.T) {
		nm := &NotificationManager{}
		var teamsAdaptive *WebhookTemplate
		for _, tmpl := range GetWebhookTemplates() {
			if tmpl.Service == "teams-adaptive" {
				teamsAdaptive = &tmpl
				break
			}
		}
		if teamsAdaptive == nil {
			t.Fatal("teams-adaptive template not found")
		}

		data := WebhookPayloadData{
			ID:           "alert-1",
			Type:         "cpu",
			ResourceName: "db \"primary\" \\\\ prod",
			Node:         "node-1",
			Message:      "Recovered after \"burst\"",
			Duration:     "5m",
			ResolvedAt:   "2026-07-01T08:30:00Z",
		}

		result, err := nm.generatePayloadFromTemplateWithService(teamsAdaptive.ResolvedPayloadTemplate, data, "teams-adaptive")
		if err != nil {
			t.Fatalf("expected valid JSON for escaped teams-adaptive resolved template, got %v", err)
		}

		var parsed map[string]interface{}
		if err := json.Unmarshal(result, &parsed); err != nil {
			t.Fatalf("result is not valid JSON: %v", err)
		}
		attachments := parsed["attachments"].([]interface{})
		content := attachments[0].(map[string]interface{})["content"].(map[string]interface{})
		body := content["body"].([]interface{})
		title := body[0].(map[string]interface{})["text"]
		wantTitle := "Resolved: " + data.ResourceName
		if title != wantTitle {
			t.Fatalf("expected title %q, got %v", wantTitle, title)
		}
	})

	t.Run("telegram service validates JSON", func(t *testing.T) {
		nm := &NotificationManager{}
		data := WebhookPayloadData{
			ChatID:  "12345",
			Message: "Alert notification",
		}
		template := `{"chat_id": "{{.ChatID}}", "text": "{{.Message}}"}`

		result, err := nm.generatePayloadFromTemplateWithService(template, data, "telegram")
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}

		expected := `{"chat_id": "12345", "text": "Alert notification"}`
		if string(result) != expected {
			t.Fatalf("expected %q, got %q", expected, string(result))
		}
	})

	t.Run("template with numeric values", func(t *testing.T) {
		nm := &NotificationManager{}
		data := WebhookPayloadData{
			ResourceName: "vm-100",
			Value:        85.5,
			Threshold:    80.0,
		}
		template := `{"resource": "{{.ResourceName}}", "value": {{.Value}}, "threshold": {{.Threshold}}}`

		result, err := nm.generatePayloadFromTemplateWithService(template, data, "generic")
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}

		// Verify it's valid JSON
		var parsed map[string]interface{}
		if err := json.Unmarshal(result, &parsed); err != nil {
			t.Fatalf("result is not valid JSON: %v", err)
		}
		if parsed["value"].(float64) != 85.5 {
			t.Fatalf("expected value 85.5, got %v", parsed["value"])
		}
	})

	t.Run("template with boolean values", func(t *testing.T) {
		nm := &NotificationManager{}
		data := WebhookPayloadData{
			ResourceName: "test",
			Acknowledged: true,
		}
		template := `{"resource": "{{.ResourceName}}", "acknowledged": {{.Acknowledged}}}`

		result, err := nm.generatePayloadFromTemplateWithService(template, data, "generic")
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}

		var parsed map[string]interface{}
		if err := json.Unmarshal(result, &parsed); err != nil {
			t.Fatalf("result is not valid JSON: %v", err)
		}
		if parsed["acknowledged"].(bool) != true {
			t.Fatalf("expected acknowledged true, got %v", parsed["acknowledged"])
		}
	})

	t.Run("template with special characters in strings", func(t *testing.T) {
		nm := &NotificationManager{}
		data := WebhookPayloadData{
			ResourceName: "test",
			Message:      `Line1\nLine2 with "quotes" and \t tabs`,
		}
		// Use printf to escape for JSON
		template := `{"message": "{{.Message}}"}`

		// This will produce invalid JSON because of unescaped characters
		_, err := nm.generatePayloadFromTemplateWithService(template, data, "generic")
		if err == nil {
			t.Fatal("expected error for unescaped special characters in JSON")
		}
		if !strings.Contains(err.Error(), "template produced invalid JSON") {
			t.Fatalf("expected 'template produced invalid JSON' in error, got %v", err)
		}
	})

	t.Run("empty template", func(t *testing.T) {
		nm := &NotificationManager{}
		data := WebhookPayloadData{}
		template := ""

		_, err := nm.generatePayloadFromTemplateWithService(template, data, "generic")
		if err == nil {
			t.Fatal("expected error for empty template producing invalid JSON")
		}
	})

	t.Run("template with template functions", func(t *testing.T) {
		nm := &NotificationManager{}
		data := WebhookPayloadData{
			ResourceName: "test-server",
			Level:        "warning",
		}
		template := `{"resource": "{{upper .ResourceName}}", "level": "{{title .Level}}"}`

		result, err := nm.generatePayloadFromTemplateWithService(template, data, "generic")
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}

		var parsed map[string]interface{}
		if err := json.Unmarshal(result, &parsed); err != nil {
			t.Fatalf("result is not valid JSON: %v", err)
		}
		if parsed["resource"] != "TEST-SERVER" {
			t.Fatalf("expected 'TEST-SERVER', got %v", parsed["resource"])
		}
		if parsed["level"] != "Warning" {
			t.Fatalf("expected 'Warning', got %v", parsed["level"])
		}
	})

	t.Run("pagerduty service validates JSON", func(t *testing.T) {
		nm := &NotificationManager{}
		data := WebhookPayloadData{
			ResourceName: "critical-service",
			Message:      "Service down",
			Level:        "critical",
		}
		template := `{"routing_key": "test", "event_action": "trigger", "payload": {"summary": "{{.Message}}"}}`

		result, err := nm.generatePayloadFromTemplateWithService(template, data, "pagerduty")
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}

		var parsed map[string]interface{}
		if err := json.Unmarshal(result, &parsed); err != nil {
			t.Fatalf("result is not valid JSON: %v", err)
		}
	})

	t.Run("generic service validates JSON", func(t *testing.T) {
		nm := &NotificationManager{}
		data := WebhookPayloadData{
			ResourceName: "test",
		}
		template := `not valid json at all`

		_, err := nm.generatePayloadFromTemplateWithService(template, data, "generic")
		if err == nil {
			t.Fatal("expected error for invalid JSON")
		}
	})

	t.Run("unknown service still validates JSON", func(t *testing.T) {
		nm := &NotificationManager{}
		data := WebhookPayloadData{
			ResourceName: "test",
		}
		// Valid JSON
		template := `{"test": "{{.ResourceName}}"}`

		result, err := nm.generatePayloadFromTemplateWithService(template, data, "unknown_service")
		if err != nil {
			t.Fatalf("expected no error for valid JSON on unknown service, got %v", err)
		}

		expected := `{"test": "test"}`
		if string(result) != expected {
			t.Fatalf("expected %q, got %q", expected, string(result))
		}
	})
}

func TestSendGroupedApprise_NoAlerts(t *testing.T) {
	t.Parallel()
	nm := &NotificationManager{}
	config := AppriseConfig{Enabled: true}

	err := nm.sendGroupedApprise(config, nil)
	if err == nil {
		t.Error("expected error for nil alerts")
	}
	if err != nil && !strings.Contains(err.Error(), "no alerts") {
		t.Errorf("expected 'no alerts' error, got: %v", err)
	}

	err = nm.sendGroupedApprise(config, []*alerts.Alert{})
	if err == nil {
		t.Error("expected error for empty alerts")
	}
}

func TestSendGroupedApprise_NotEnabled(t *testing.T) {
	t.Parallel()
	nm := &NotificationManager{}
	config := AppriseConfig{Enabled: false}
	alertList := []*alerts.Alert{
		{ID: "test-1", ResourceName: "VM1", Level: "warning", Message: "test"},
	}

	err := nm.sendGroupedApprise(config, alertList)
	if err == nil {
		t.Error("expected error when apprise not enabled")
	}
	if err != nil && !strings.Contains(err.Error(), "not enabled") {
		t.Errorf("expected 'not enabled' error, got: %v", err)
	}
}

func TestSendGroupedApprise_EmptyPayload(t *testing.T) {
	t.Parallel()
	nm := &NotificationManager{}
	// Provide targets so config stays enabled after normalization
	config := AppriseConfig{
		Enabled: true,
		Mode:    AppriseModeCLI,
		Targets: []string{"discord://token"},
	}
	// All nil alerts - will produce empty payload
	alertList := []*alerts.Alert{nil, nil}

	err := nm.sendGroupedApprise(config, alertList)
	if err == nil {
		t.Error("expected error for empty payload")
	}
	if err != nil && !strings.Contains(err.Error(), "failed to build apprise payload") {
		t.Errorf("expected 'failed to build apprise payload' error, got: %v", err)
	}
}

func withZeroEmailRetryDelay(nm *NotificationManager) *NotificationManager {
	zero := 0
	nm.testEmailRetryDelay = &zero
	return nm
}

func TestEmailDeliveryManagerProductionDefaultRetryDelay(t *testing.T) {
	t.Parallel()
	nm := &NotificationManager{}
	delivery, _ := nm.emailDeliveryManager(EmailConfig{
		From:     "sender@example.com",
		To:       []string{"recipient@example.com"},
		SMTPHost: "smtp.example.com",
		SMTPPort: 587,
	})
	if delivery.config.MaxRetries != 2 || delivery.config.RetryDelay != 3 {
		t.Fatalf("default email delivery retry policy = (MaxRetries=%d, RetryDelay=%d), want (2, 3)",
			delivery.config.MaxRetries, delivery.config.RetryDelay)
	}
}

func TestSendHTMLEmailWithError_EmptyToUsesFrom(t *testing.T) {
	t.Parallel()
	nm := withZeroEmailRetryDelay(&NotificationManager{})
	config := EmailConfig{
		From:     "sender@example.com",
		To:       []string{}, // Empty To
		SMTPHost: "invalid.localhost.test",
		SMTPPort: 25,
	}

	// Will fail at SMTP connection but exercises the "use From as recipient" path
	err := nm.sendHTMLEmailWithError("Test Subject", "<p>test</p>", "test", config)
	if err == nil {
		t.Error("expected error for invalid SMTP host")
	}
	// The key test is that it tried to send - error message should mention SMTP failure
	if err != nil && !strings.Contains(err.Error(), "failed to send email") {
		t.Errorf("expected 'failed to send email' error, got: %v", err)
	}
}

func TestSendHTMLEmailWithError_NilEmailManager(t *testing.T) {
	t.Parallel()
	nm := withZeroEmailRetryDelay(&NotificationManager{
		emailManager: nil, // Explicitly nil
	})
	config := EmailConfig{
		From:     "sender@example.com",
		To:       []string{"recipient@example.com"},
		SMTPHost: "invalid.localhost.test",
		SMTPPort: 587,
		Username: "user",
		Password: "pass",
	}

	// Will fail but exercises the nil emailManager path (creates a new one)
	err := nm.sendHTMLEmailWithError("Test Subject", "<p>test</p>", "test", config)
	if err == nil {
		t.Error("expected error for invalid SMTP host")
	}
}

func TestSendHTMLEmailWithError_ExistingEmailManager(t *testing.T) {
	receipts := make(chan isolatedSMTPReceipt, 1)
	stubSMTPDialSuccess(t, nil, func(receipt isolatedSMTPReceipt) { receipts <- receipt })
	// Create an email manager first
	existingManager := NewEnhancedEmailManager(EmailProviderConfig{
		EmailConfig: EmailConfig{
			From:     "old@example.com",
			To:       []string{"old-recipient@example.com"},
			SMTPHost: "invalid.localhost.test",
			SMTPPort: 25,
		},
	})

	nm := &NotificationManager{
		emailManager: existingManager,
	}

	config := EmailConfig{
		From:     "new@example.com",
		To:       []string{"new-recipient@example.com"},
		SMTPHost: "invalid.localhost.test",
		SMTPPort: 25,
	}

	// The submitted envelope shares the cached transport's rate budget without
	// changing another delivery's configuration.
	err := nm.sendHTMLEmailWithError("Test Subject", "<p>test</p>", "test", config)
	if err != nil {
		t.Fatalf("expected accepted SMTP message, got %v", err)
	}

	receipt := awaitIsolatedSMTPReceipt(t, receipts)
	if receipt.from != "FROM:<new@example.com>" || len(receipt.recipients) != 1 || receipt.recipients[0] != "TO:<new-recipient@example.com>" {
		t.Errorf("SMTP envelope did not use the submitted configuration: %+v", receipt)
	}
	if existingManager.config.EmailConfig.From != "old@example.com" {
		t.Errorf("delivery changed the cached sender: %q", existingManager.config.EmailConfig.From)
	}
}

func TestSendHTMLEmailWithError_DifferingConfigDoesNotMutateManager(t *testing.T) {
	t.Parallel()
	existingManager := NewEnhancedEmailManager(EmailProviderConfig{
		EmailConfig: EmailConfig{
			From:     "saved@example.com",
			To:       []string{"saved-recipient@example.com"},
			SMTPHost: "saved.localhost.test",
			SMTPPort: 587,
			Username: "saved-user",
			Password: "saved-pass",
		},
		AuthRequired: true,
	})

	nm := withZeroEmailRetryDelay(&NotificationManager{
		emailManager: existingManager,
	})

	config := EmailConfig{
		From:     "test@example.com",
		To:       []string{"test-recipient@example.com"},
		SMTPHost: "invalid.localhost.test",
		SMTPPort: 25,
	}

	err := nm.sendHTMLEmailWithError("Test Subject", "<p>test</p>", "test", config)
	if err == nil {
		t.Error("expected error for unreachable SMTP host")
	}

	if got := existingManager.config.EmailConfig.SMTPHost; got != "saved.localhost.test" {
		t.Errorf("shared manager SMTPHost was mutated: got %q, want %q", got, "saved.localhost.test")
	}
	if got := existingManager.config.EmailConfig.Username; got != "saved-user" {
		t.Errorf("shared manager Username was mutated: got %q, want %q", got, "saved-user")
	}
	if got := existingManager.config.EmailConfig.From; got != "saved@example.com" {
		t.Errorf("shared manager From was mutated: got %q, want %q", got, "saved@example.com")
	}
	if !existingManager.config.AuthRequired {
		t.Error("shared manager AuthRequired was cleared by a test send")
	}
}

func TestSendNotificationsDirect_MultipleWebhooks(t *testing.T) {
	origSpawn := spawnAsync
	spawnAsync = func(func()) {}
	t.Cleanup(func() { spawnAsync = origSpawn })

	nm := &NotificationManager{}

	emailConfig := EmailConfig{Enabled: false}
	webhooks := []WebhookConfig{
		{Name: "enabled", Enabled: true, URL: "http://invalid.localhost.test/hook1"},
		{Name: "disabled", Enabled: false, URL: "http://invalid.localhost.test/hook2"},
		{Name: "also-enabled", Enabled: true, URL: "http://invalid.localhost.test/hook3"},
	}
	appriseConfig := AppriseConfig{Enabled: false}
	alertList := []*alerts.Alert{}

	// Should iterate all webhooks, launching goroutines for enabled ones
	sendFixtureNotificationsDirect(nm, emailConfig, webhooks, appriseConfig, alertList)
}

func TestProcessQueuedNotification_InvalidEmailConfig(t *testing.T) {
	t.Parallel()
	nm := &NotificationManager{}
	notif := &QueuedNotification{
		ID:     "test-1",
		Type:   "email",
		Config: json.RawMessage(`{invalid json`),
		Alerts: []*alerts.Alert{},
	}

	err := nm.ProcessQueuedNotification(notif)
	if err == nil {
		t.Error("expected error for invalid email config JSON")
	}
	if !strings.Contains(err.Error(), "failed to unmarshal email config") {
		t.Errorf("expected 'failed to unmarshal email config' error, got: %v", err)
	}
}

func TestProcessQueuedNotification_SkipsDisabledEmailDelivery(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManagerWithDataDir("", t.TempDir())
	defer nm.Stop()

	nm.SetEmailConfig(EmailConfig{Enabled: false})

	configJSON, err := json.Marshal(EmailConfig{
		Enabled:  true,
		SMTPHost: "smtp.example.com",
		SMTPPort: 587,
		From:     "alerts@example.com",
		To:       []string{"admin@example.com"},
	})
	if err != nil {
		t.Fatalf("failed to marshal email config: %v", err)
	}

	notif := &QueuedNotification{
		ID:     "test-email-disabled",
		Type:   "email",
		Config: configJSON,
		Alerts: []*alerts.Alert{{ID: "alert-1"}},
	}

	if err := nm.ProcessQueuedNotification(notif); !errors.Is(err, ErrNotificationDeliverySkipped) {
		t.Fatalf("expected queued email notification to report a policy skip, got %v", err)
	}
}

func TestProcessQueuedNotification_InvalidWebhookConfig(t *testing.T) {
	t.Parallel()
	nm := &NotificationManager{}
	notif := &QueuedNotification{
		ID:     "test-2",
		Type:   "webhook",
		Config: json.RawMessage(`{not valid`),
		Alerts: []*alerts.Alert{},
	}

	err := nm.ProcessQueuedNotification(notif)
	if err == nil {
		t.Error("expected error for invalid webhook config JSON")
	}
	if !strings.Contains(err.Error(), "failed to unmarshal webhook config") {
		t.Errorf("expected 'failed to unmarshal webhook config' error, got: %v", err)
	}
}

func TestProcessQueuedNotification_SkipsWhenNotificationsDisabled(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManagerWithDataDir("", t.TempDir())
	defer nm.Stop()

	nm.SetEnabled(false)

	configJSON, err := json.Marshal(WebhookConfig{
		ID:      "webhook-1",
		Name:    "ops",
		URL:     "https://example.com/webhook",
		Method:  http.MethodPost,
		Enabled: true,
	})
	if err != nil {
		t.Fatalf("failed to marshal webhook config: %v", err)
	}

	notif := &QueuedNotification{
		ID:     "test-webhook-disabled",
		Type:   "webhook",
		Config: configJSON,
		Alerts: []*alerts.Alert{{ID: "alert-1"}},
	}

	if err := nm.ProcessQueuedNotification(notif); !errors.Is(err, ErrNotificationDeliverySkipped) {
		t.Fatalf("expected queued webhook notification to report a policy skip, got %v", err)
	}
}

func TestProcessQueuedNotification_InvalidAppriseConfig(t *testing.T) {
	t.Parallel()
	nm := &NotificationManager{}
	notif := &QueuedNotification{
		ID:     "test-3",
		Type:   "apprise",
		Config: json.RawMessage(`broken json`),
		Alerts: []*alerts.Alert{},
	}

	err := nm.ProcessQueuedNotification(notif)
	if err == nil {
		t.Error("expected error for invalid apprise config JSON")
	}
	if !strings.Contains(err.Error(), "failed to unmarshal apprise config") {
		t.Errorf("expected 'failed to unmarshal apprise config' error, got: %v", err)
	}
}

func TestProcessQueuedNotification_UnknownType(t *testing.T) {
	t.Parallel()
	nm := &NotificationManager{}
	notif := &QueuedNotification{
		ID:     "test-4",
		Type:   "unknown-type",
		Config: json.RawMessage(`{}`),
		Alerts: []*alerts.Alert{},
	}

	err := nm.ProcessQueuedNotification(notif)
	if err == nil {
		t.Error("expected error for unknown notification type")
	}
	if !strings.Contains(err.Error(), "unknown notification type") {
		t.Errorf("expected 'unknown notification type' error, got: %v", err)
	}
}

func TestProcessQueuedNotification_QuietHoursReplayUsesQueueRetryTime(t *testing.T) {
	t.Parallel()
	queue, err := NewNotificationQueue(t.TempDir())
	if err != nil {
		t.Fatalf("failed to create queue: %v", err)
	}
	defer func() { _ = queue.Stop() }()

	replayAt := time.Now().Add(time.Hour).UTC()
	alert := &alerts.Alert{
		ID:    "quiet-hours-alert",
		Type:  "cpu",
		Level: alerts.AlertLevelWarning,
		Metadata: map[string]interface{}{
			alerts.MetadataQuietHoursSuppressed:        true,
			alerts.MetadataQuietHoursSuppressionReason: "non-critical",
			alerts.MetadataQuietHoursReplayAt:          replayAt.Format(time.RFC3339),
		},
	}
	jobs := buildNotificationDeliveryJobs(
		EmailConfig{Enabled: true, SMTPHost: "smtp.example.com", SMTPPort: 587, From: "alerts@example.com", To: []string{"ops@example.com"}},
		nil,
		AppriseConfig{},
		[]*alerts.Alert{alert},
		eventAlert,
		time.Time{},
	)

	nm := &NotificationManager{}
	if failed := nm.enqueueNotificationJobs(queue, jobs); failed {
		t.Fatal("did not expect quiet-hours replay enqueue to fall back")
	}

	pending, err := queue.GetPending(10)
	if err != nil {
		t.Fatalf("GetPending failed: %v", err)
	}
	if len(pending) != 0 {
		t.Fatalf("expected quiet-hours replay notification to wait for retry time, got %d pending", len(pending))
	}

	var queuedType string
	var nextRetryAt int64
	if err := queue.db.QueryRow(`SELECT type, next_retry_at FROM notification_queue WHERE type = ?`, "email").Scan(&queuedType, &nextRetryAt); err != nil {
		t.Fatalf("failed to read queued quiet-hours notification: %v", err)
	}
	if queuedType != "email" {
		t.Fatalf("queued type = %q, want email", queuedType)
	}
	if nextRetryAt != replayAt.Unix() {
		t.Fatalf("next_retry_at = %d, want %d", nextRetryAt, replayAt.Unix())
	}

	readyAt := time.Now().Add(-time.Second).Unix()
	if _, err := queue.db.Exec(`UPDATE notification_queue SET next_retry_at = ? WHERE type = ?`, readyAt, "email"); err != nil {
		t.Fatalf("failed to move quiet-hours replay notification into retry window: %v", err)
	}
	pending, err = queue.GetPending(10)
	if err != nil {
		t.Fatalf("GetPending after replay window failed: %v", err)
	}
	if len(pending) != 1 || pending[0].ID == "" {
		t.Fatalf("expected quiet-hours replay notification to become pending, got %#v", pending)
	}
}

func TestEnqueueNotificationJobs_MixedQuietHoursGroupKeepsImmediateAlertsReady(t *testing.T) {
	t.Parallel()
	queue, err := NewNotificationQueue(t.TempDir())
	if err != nil {
		t.Fatalf("failed to create queue: %v", err)
	}
	defer func() { _ = queue.Stop() }()

	replayAt := time.Now().Add(time.Hour).UTC()
	immediate := &alerts.Alert{
		ID:           "immediate-critical",
		Type:         "cpu",
		Level:        alerts.AlertLevelCritical,
		ResourceName: "node-1",
		Message:      "critical alert should send now",
		StartTime:    time.Now().Add(-time.Minute),
	}
	deferred := &alerts.Alert{
		ID:           "quiet-hours-warning",
		Type:         "memory",
		Level:        alerts.AlertLevelWarning,
		ResourceName: "node-2",
		Message:      "warning alert should wait",
		StartTime:    time.Now().Add(-time.Minute),
		Metadata: map[string]interface{}{
			alerts.MetadataQuietHoursSuppressed:        true,
			alerts.MetadataQuietHoursSuppressionReason: "non-critical",
			alerts.MetadataQuietHoursReplayAt:          replayAt.Format(time.RFC3339),
		},
	}
	jobs := buildNotificationDeliveryJobs(
		EmailConfig{Enabled: true, SMTPHost: "smtp.example.com", SMTPPort: 587, From: "alerts@example.com", To: []string{"ops@example.com"}},
		nil,
		AppriseConfig{},
		[]*alerts.Alert{immediate, deferred},
		eventAlert,
		time.Time{},
	)

	nm := &NotificationManager{}
	if failed := nm.enqueueNotificationJobs(queue, jobs); failed {
		t.Fatal("did not expect mixed quiet-hours enqueue to fall back")
	}

	pending, err := queue.GetPending(10)
	if err != nil {
		t.Fatalf("GetPending failed: %v", err)
	}
	if len(pending) != 1 {
		t.Fatalf("expected one immediately pending notification, got %d", len(pending))
	}
	if pending[0].NextRetryAt != nil {
		t.Fatalf("immediate notification next retry = %v, want nil", pending[0].NextRetryAt)
	}
	if len(pending[0].Alerts) != 1 || pending[0].Alerts[0].ID != immediate.ID {
		t.Fatalf("pending alerts = %#v, want only %q", pending[0].Alerts, immediate.ID)
	}

	rows, err := queue.db.Query(`SELECT alerts, next_retry_at FROM notification_queue WHERE type = ? ORDER BY next_retry_at IS NOT NULL, next_retry_at`, "email")
	if err != nil {
		t.Fatalf("failed to read queued notifications: %v", err)
	}
	defer rows.Close()

	type queuedRow struct {
		alerts      []*alerts.Alert
		nextRetryAt sql.NullInt64
	}
	var queued []queuedRow
	for rows.Next() {
		var row queuedRow
		var alertsJSON string
		if err := rows.Scan(&alertsJSON, &row.nextRetryAt); err != nil {
			t.Fatalf("failed to scan queued notification: %v", err)
		}
		if err := json.Unmarshal([]byte(alertsJSON), &row.alerts); err != nil {
			t.Fatalf("failed to unmarshal queued alerts: %v", err)
		}
		queued = append(queued, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate queued notifications: %v", err)
	}
	if len(queued) != 2 {
		t.Fatalf("queued rows = %d, want 2", len(queued))
	}
	if queued[0].nextRetryAt.Valid {
		t.Fatalf("immediate row next_retry_at = %d, want NULL", queued[0].nextRetryAt.Int64)
	}
	if len(queued[0].alerts) != 1 || queued[0].alerts[0].ID != immediate.ID {
		t.Fatalf("immediate row alerts = %#v, want only %q", queued[0].alerts, immediate.ID)
	}
	if !queued[1].nextRetryAt.Valid || queued[1].nextRetryAt.Int64 != replayAt.Unix() {
		t.Fatalf("deferred row next_retry_at = %#v, want %d", queued[1].nextRetryAt, replayAt.Unix())
	}
	if len(queued[1].alerts) != 1 || queued[1].alerts[0].ID != deferred.ID {
		t.Fatalf("deferred row alerts = %#v, want only %q", queued[1].alerts, deferred.ID)
	}
}

func TestGetQueue_NilQueue(t *testing.T) {
	t.Parallel()
	nm := &NotificationManager{}

	queue := nm.GetQueue()
	if queue != nil {
		t.Error("expected nil queue for new NotificationManager")
	}
}

func TestGetQueue_WithQueue(t *testing.T) {
	t.Parallel()
	tempDir := t.TempDir()
	queue, err := NewNotificationQueue(tempDir)
	if err != nil {
		t.Fatalf("failed to create queue: %v", err)
	}
	defer func() { _ = queue.Stop() }()

	nm := &NotificationManager{queue: queue}

	got := nm.GetQueue()
	if got != queue {
		t.Error("GetQueue should return the assigned queue")
	}
}

func TestSetEnabled_CancelsQueuedNotifications(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManagerWithDataDir("", t.TempDir())
	defer nm.Stop()

	queue := nm.GetQueue()
	if queue == nil {
		t.Fatal("expected notification queue to be initialized")
	}

	futureRetry := time.Now().Add(1 * time.Hour)
	for _, notifType := range []string{"email", "webhook", "apprise"} {
		err := queue.Enqueue(&QueuedNotification{
			ID:          "queued-" + notifType,
			Type:        notifType,
			Status:      QueueStatusPending,
			MaxAttempts: 3,
			Config:      []byte(`{}`),
			NextRetryAt: &futureRetry,
			Alerts:      []*alerts.Alert{{ID: "alert-" + notifType}},
		})
		if err != nil {
			t.Fatalf("failed to enqueue %s notification: %v", notifType, err)
		}
	}

	nm.SetEnabled(false)

	stats, err := queue.GetQueueStats()
	if err != nil {
		t.Fatalf("failed to get queue stats: %v", err)
	}
	if stats["cancelled"] != 3 {
		t.Fatalf("expected 3 cancelled notifications, got %d (stats: %v)", stats["cancelled"], stats)
	}
	if stats["pending"] != 0 {
		t.Fatalf("expected 0 pending notifications after disable, got %d", stats["pending"])
	}
}

func TestSetEmailConfig_CancelsQueuedEmailNotifications(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManagerWithDataDir("", t.TempDir())
	defer nm.Stop()

	queue := nm.GetQueue()
	if queue == nil {
		t.Fatal("expected notification queue to be initialized")
	}

	futureRetry := time.Now().Add(1 * time.Hour)
	if err := queue.Enqueue(&QueuedNotification{
		ID:          "queued-email",
		Type:        "email",
		Status:      QueueStatusPending,
		MaxAttempts: 3,
		Config:      []byte(`{}`),
		NextRetryAt: &futureRetry,
		Alerts:      []*alerts.Alert{{ID: "alert-email"}},
	}); err != nil {
		t.Fatalf("failed to enqueue email notification: %v", err)
	}
	if err := queue.Enqueue(&QueuedNotification{
		ID:          "queued-webhook",
		Type:        "webhook",
		Status:      QueueStatusPending,
		MaxAttempts: 3,
		Config:      []byte(`{}`),
		NextRetryAt: &futureRetry,
		Alerts:      []*alerts.Alert{{ID: "alert-webhook"}},
	}); err != nil {
		t.Fatalf("failed to enqueue webhook notification: %v", err)
	}

	nm.SetEmailConfig(EmailConfig{Enabled: false})

	stats, err := queue.GetQueueStats()
	if err != nil {
		t.Fatalf("failed to get queue stats: %v", err)
	}
	if stats["cancelled"] != 1 {
		t.Fatalf("expected 1 cancelled notification, got %d (stats: %v)", stats["cancelled"], stats)
	}
	if stats["pending"] != 1 {
		t.Fatalf("expected 1 pending webhook notification to remain, got %d (stats: %v)", stats["pending"], stats)
	}
}

func TestAddWebhookDelivery(t *testing.T) {
	t.Parallel()
	nm := &NotificationManager{
		webhookHistory: make([]WebhookDelivery, 0),
	}

	delivery := WebhookDelivery{
		WebhookName: "test-webhook",
		WebhookURL:  "https://example.com/webhook",
		Timestamp:   time.Now(),
		Success:     true,
		StatusCode:  200,
	}

	nm.addWebhookDelivery(delivery)

	if len(nm.webhookHistory) != 1 {
		t.Fatalf("expected 1 delivery in history, got %d", len(nm.webhookHistory))
	}
	if nm.webhookHistory[0].WebhookName != "test-webhook" {
		t.Errorf("expected webhook name 'test-webhook', got %s", nm.webhookHistory[0].WebhookName)
	}
}

func TestAddWebhookDelivery_PreservesCanonicalAlertIdentifier(t *testing.T) {
	t.Parallel()
	nm := &NotificationManager{
		webhookHistory: make([]WebhookDelivery, 0),
	}

	delivery := WebhookDelivery{
		WebhookName:     "enhanced-webhook",
		WebhookURL:      "https://example.com/enhanced",
		AlertIdentifier: "resource:vm:100::service-gap",
		Timestamp:       time.Now(),
		Success:         true,
		StatusCode:      200,
	}

	nm.addWebhookDelivery(delivery)

	if len(nm.webhookHistory) != 1 {
		t.Fatalf("expected 1 delivery in history, got %d", len(nm.webhookHistory))
	}
	if nm.webhookHistory[0].AlertIdentifier != "resource:vm:100::service-gap" {
		t.Fatalf(
			"expected canonical alertIdentifier to be preserved, got %q",
			nm.webhookHistory[0].AlertIdentifier,
		)
	}
}

func TestAddWebhookDelivery_TrimsToMax100(t *testing.T) {
	t.Parallel()
	nm := &NotificationManager{
		webhookHistory: make([]WebhookDelivery, 0),
	}

	// Add 105 deliveries
	for i := 0; i < 105; i++ {
		nm.addWebhookDelivery(WebhookDelivery{
			WebhookName: "webhook",
			WebhookURL:  "https://example.com/webhook",
			Timestamp:   time.Now(),
			Success:     true,
			StatusCode:  i, // Use StatusCode to track order
		})
	}

	if len(nm.webhookHistory) != 100 {
		t.Errorf("expected 100 deliveries in history (trimmed), got %d", len(nm.webhookHistory))
	}

	// Oldest entries should be removed, so first entry should have StatusCode >= 5
	if nm.webhookHistory[0].StatusCode < 5 {
		t.Errorf("expected oldest entries to be trimmed, first StatusCode = %d", nm.webhookHistory[0].StatusCode)
	}
}

func TestGetWebhookHistory_EmptyHistory(t *testing.T) {
	t.Parallel()
	nm := &NotificationManager{
		webhookHistory: make([]WebhookDelivery, 0),
	}

	history := nm.GetWebhookHistory()

	if len(history) != 0 {
		t.Errorf("expected empty history, got %d entries", len(history))
	}
}

func TestGetWebhookHistory_ReturnsCopy(t *testing.T) {
	t.Parallel()
	nm := &NotificationManager{
		webhookHistory: []WebhookDelivery{
			{WebhookName: "webhook1", Success: true},
			{WebhookName: "webhook2", Success: false},
		},
	}

	history := nm.GetWebhookHistory()

	if len(history) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(history))
	}

	// Modify the returned copy
	history[0].WebhookName = "modified"

	// Original should be unchanged
	if nm.webhookHistory[0].WebhookName != "webhook1" {
		t.Error("modifying returned history should not affect original")
	}
}

func TestSendResolvedEmail_EmptyAlertList(t *testing.T) {
	t.Parallel()
	nm := &NotificationManager{}
	config := EmailConfig{
		From:     "sender@example.com",
		To:       []string{"recipient@example.com"},
		SMTPHost: "localhost",
		SMTPPort: 25,
	}

	err := nm.sendResolvedEmail(config, []*alerts.Alert{}, time.Now())
	if err == nil {
		t.Error("expected error for empty alert list")
	}
	if err != nil && !strings.Contains(err.Error(), "no alerts to send") {
		t.Errorf("expected 'no alerts to send' error, got: %v", err)
	}
}

func TestSendResolvedEmail_NilAlertList(t *testing.T) {
	t.Parallel()
	nm := &NotificationManager{}
	config := EmailConfig{
		From:     "sender@example.com",
		To:       []string{"recipient@example.com"},
		SMTPHost: "localhost",
		SMTPPort: 25,
	}

	err := nm.sendResolvedEmail(config, nil, time.Now())
	if err == nil {
		t.Error("expected error for nil alert list")
	}
	if err != nil && !strings.Contains(err.Error(), "no alerts to send") {
		t.Errorf("expected 'no alerts to send' error, got: %v", err)
	}
}

func TestSendResolvedEmail_AllNilAlerts(t *testing.T) {
	t.Parallel()
	nm := &NotificationManager{}
	config := EmailConfig{
		From:     "sender@example.com",
		To:       []string{"recipient@example.com"},
		SMTPHost: "localhost",
		SMTPPort: 25,
	}

	// All nil alerts should result in error from buildResolvedNotificationContent
	err := nm.sendResolvedEmail(config, []*alerts.Alert{nil, nil}, time.Now())
	if err == nil {
		t.Error("expected error for all nil alerts")
	}
	if err != nil && !strings.Contains(err.Error(), "failed to build resolved email content") {
		t.Errorf("expected 'failed to build resolved email content' error, got: %v", err)
	}
}

func TestSendResolvedEmail_SingleAlert(t *testing.T) {
	t.Parallel()
	nm := withZeroEmailRetryDelay(&NotificationManager{})
	config := EmailConfig{
		From:     "sender@example.com",
		To:       []string{"recipient@example.com"},
		SMTPHost: "invalid.localhost.test", // Will fail SMTP but exercise the code path
		SMTPPort: 25,
	}

	alert := &alerts.Alert{
		ID:           "test-alert-1",
		ResourceName: "test-vm",
		Level:        alerts.AlertLevelWarning,
		Message:      "CPU usage high",
		StartTime:    time.Now().Add(-1 * time.Hour),
	}

	err := nm.sendResolvedEmail(config, []*alerts.Alert{alert}, time.Now())
	// Should fail at SMTP connection but exercise the sendHTMLEmailWithError path
	if err == nil {
		t.Error("expected error for invalid SMTP host")
	}
	if err != nil && !strings.Contains(err.Error(), "failed to send email") {
		t.Errorf("expected 'failed to send email' error, got: %v", err)
	}
}

func TestSendResolvedEmail_MultipleAlerts(t *testing.T) {
	t.Parallel()
	nm := withZeroEmailRetryDelay(&NotificationManager{})
	config := EmailConfig{
		From:     "sender@example.com",
		To:       []string{"recipient@example.com"},
		SMTPHost: "invalid.localhost.test",
		SMTPPort: 25,
	}

	alertList := []*alerts.Alert{
		{
			ID:           "test-alert-1",
			ResourceName: "vm-1",
			Level:        alerts.AlertLevelWarning,
			Message:      "CPU usage high",
			StartTime:    time.Now().Add(-2 * time.Hour),
		},
		{
			ID:           "test-alert-2",
			ResourceName: "vm-2",
			Level:        alerts.AlertLevelCritical,
			Message:      "Memory exhausted",
			StartTime:    time.Now().Add(-1 * time.Hour),
		},
	}

	err := nm.sendResolvedEmail(config, alertList, time.Now())
	if err == nil {
		t.Error("expected error for invalid SMTP host")
	}
	if err != nil && !strings.Contains(err.Error(), "failed to send email") {
		t.Errorf("expected 'failed to send email' error, got: %v", err)
	}
}

func TestSendResolvedEmail_WithNilInMixedAlerts(t *testing.T) {
	t.Parallel()
	nm := withZeroEmailRetryDelay(&NotificationManager{})
	config := EmailConfig{
		From:     "sender@example.com",
		To:       []string{"recipient@example.com"},
		SMTPHost: "invalid.localhost.test",
		SMTPPort: 25,
	}

	// Mix of valid alert and nil should still work (nil filtered out)
	alertList := []*alerts.Alert{
		nil,
		{
			ID:           "test-alert-1",
			ResourceName: "test-vm",
			Level:        alerts.AlertLevelWarning,
			Message:      "Test message",
			StartTime:    time.Now().Add(-1 * time.Hour),
		},
		nil,
	}

	err := nm.sendResolvedEmail(config, alertList, time.Now())
	if err == nil {
		t.Error("expected error for invalid SMTP host")
	}
	if err != nil && !strings.Contains(err.Error(), "failed to send email") {
		t.Errorf("expected 'failed to send email' error, got: %v", err)
	}
}

func TestSendResolvedEmail_ZeroResolvedTime(t *testing.T) {
	t.Parallel()
	nm := withZeroEmailRetryDelay(&NotificationManager{})
	config := EmailConfig{
		From:     "sender@example.com",
		To:       []string{"recipient@example.com"},
		SMTPHost: "invalid.localhost.test",
		SMTPPort: 25,
	}

	alert := &alerts.Alert{
		ID:           "test-alert-1",
		ResourceName: "test-vm",
		Level:        alerts.AlertLevelWarning,
		Message:      "Test message",
	}

	// Zero time should still work (buildResolvedNotificationContent handles it)
	err := nm.sendResolvedEmail(config, []*alerts.Alert{alert}, time.Time{})
	if err == nil {
		t.Error("expected error for invalid SMTP host")
	}
	if err != nil && !strings.Contains(err.Error(), "failed to send email") {
		t.Errorf("expected 'failed to send email' error, got: %v", err)
	}
}
func TestSendResolvedAlert(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	nm := NewNotificationManager("https://pulse.local")
	defer nm.Stop()

	// Disable email to avoid retry delays blocking webhook processing
	nm.SetEmailConfig(EmailConfig{
		Enabled: false,
	})

	// Use a mock captured channel for webhooks
	webhookHits := make(chan string, 1)
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		webhookHits <- string(body)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	_ = nm.UpdateAllowedPrivateCIDRs("127.0.0.1")
	webhook := WebhookConfig{
		ID:      "test-webhook",
		Name:    "Test",
		URL:     server.URL,
		Enabled: true,
	}
	nm.AddWebhook(webhook)

	nm.SetNotifyOnResolve(true)
	nm.SetGroupingConfig(false, 0, false, false)

	alert := &alerts.Alert{
		ID:           "test-alert",
		ResourceName: "vm-100",
		Type:         "cpu",
		Level:        alerts.AlertLevelCritical,
		StartTime:    time.Now().Add(-10 * time.Minute),
	}

	resolved := &alerts.ResolvedAlert{
		Alert:        alert,
		ResolvedTime: time.Now(),
	}
	recordFixtureSuccessfulDelivery(nm, notificationDeliveryJob{
		Type: "webhook", Event: eventAlert, Alerts: []*alerts.Alert{alert}, WebhookConfig: &webhook,
	}, time.Now())

	// This should send immediately (no grouping)
	nm.SendResolvedAlert(resolved)

	// Check webhook
	select {
	case payload := <-webhookHits:
		if !strings.Contains(payload, "test-alert") {
			t.Errorf("expected alert ID in payload, got %s", payload)
		}
		if !strings.Contains(payload, "resolved") {
			t.Errorf("expected 'resolved' in payload, got %s", payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for resolved webhook")
	}
}

func TestSendResolvedWebhook(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManager("https://pulse.local")
	_ = nm.UpdateAllowedPrivateCIDRs("127.0.0.1")

	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	webhook := WebhookConfig{
		ID:      "w1",
		URL:     server.URL,
		Enabled: true,
	}

	alert := &alerts.Alert{
		ID: "a1",
	}

	err := nm.sendResolvedWebhook(webhook, []*alerts.Alert{alert}, time.Now())
	if err != nil {
		t.Fatalf("sendResolvedWebhook failed: %v", err)
	}
}

func TestSendResolvedWebhookServiceTemplates(t *testing.T) {
	t.Parallel()
	// Regression test for #1259: recovery webhook notifications must use
	// service-specific templates that each platform accepts.
	testAlert := &alerts.Alert{
		ID:           "resolve-1",
		Type:         "cpu",
		Level:        alerts.AlertLevelWarning,
		ResourceName: "web-vm-01",
		ResourceID:   "100",
		Node:         "pve1",
		Instance:     "https://pve.local:8006",
		Message:      "CPU high on web-vm-01",
		Value:        85.0,
		Threshold:    80.0,
		StartTime:    time.Now().Add(-10 * time.Minute),
	}
	resolvedAt := time.Now()

	t.Run("telegram resolved includes chat_id and text", func(t *testing.T) {
		var gotBody []byte
		server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			gotBody = body
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		nm := NewNotificationManager("https://pulse.local")
		_ = nm.UpdateAllowedPrivateCIDRs("127.0.0.1")

		webhook := WebhookConfig{
			Name:    "tg-test",
			URL:     server.URL + "/bot123/sendMessage?chat_id=-1001234",
			Enabled: true,
			Service: "telegram",
		}

		err := nm.sendResolvedWebhook(webhook, []*alerts.Alert{testAlert}, resolvedAt)
		if err != nil {
			t.Fatalf("sendResolvedWebhook telegram: %v", err)
		}

		var payload map[string]any
		if err := json.Unmarshal(gotBody, &payload); err != nil {
			t.Fatalf("unmarshal telegram payload: %v", err)
		}
		if payload["chat_id"] != "-1001234" {
			t.Errorf("expected chat_id '-1001234', got %v", payload["chat_id"])
		}
		text, _ := payload["text"].(string)
		if !strings.Contains(text, "Resolved") {
			t.Errorf("expected 'Resolved' in text, got %q", text)
		}
		if !strings.Contains(text, "web-vm-01 on pve1 is now healthy") || strings.Contains(text, testAlert.Message) {
			t.Errorf("recovery text must describe recovery, not the original breach: %q", text)
		}
		if testAlert.Message != "CPU high on web-vm-01" {
			t.Fatal("rendering recovery mutated the original alert message")
		}
	})

	t.Run("discord resolved uses green embed color", func(t *testing.T) {
		var gotBody []byte
		server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			gotBody = body
			w.WriteHeader(http.StatusNoContent)
		}))
		defer server.Close()

		nm := NewNotificationManager("https://pulse.local")
		_ = nm.UpdateAllowedPrivateCIDRs("127.0.0.1")

		webhook := WebhookConfig{
			Name:    "discord-test",
			URL:     server.URL + "/webhooks/123/token",
			Enabled: true,
			Service: "discord",
		}

		err := nm.sendResolvedWebhook(webhook, []*alerts.Alert{testAlert}, resolvedAt)
		if err != nil {
			t.Fatalf("sendResolvedWebhook discord: %v", err)
		}

		var payload map[string]any
		if err := json.Unmarshal(gotBody, &payload); err != nil {
			t.Fatalf("unmarshal discord payload: %v", err)
		}
		embeds, _ := payload["embeds"].([]any)
		if len(embeds) == 0 {
			t.Fatal("expected at least one embed")
		}
		embed := embeds[0].(map[string]any)
		description, _ := embed["description"].(string)
		if !strings.Contains(description, "web-vm-01 on pve1 is now healthy") || strings.Contains(description, testAlert.Message) {
			t.Errorf("recovery description must describe recovery, not the original breach: %q", description)
		}
		// Green color = 3066993
		if embed["color"] != float64(3066993) {
			t.Errorf("expected green embed color 3066993, got %v", embed["color"])
		}
		title, _ := embed["title"].(string)
		if !strings.Contains(title, "Resolved") {
			t.Errorf("expected 'Resolved' in title, got %q", title)
		}
	})

	t.Run("pagerduty resolved uses resolve action", func(t *testing.T) {
		var gotBody []byte
		server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			gotBody = body
			w.WriteHeader(http.StatusAccepted)
		}))
		defer server.Close()

		nm := NewNotificationManager("https://pulse.local")
		_ = nm.UpdateAllowedPrivateCIDRs("127.0.0.1")

		webhook := WebhookConfig{
			Name:    "pd-test",
			URL:     server.URL + "/v2/enqueue",
			Enabled: true,
			Service: "pagerduty",
			Headers: map[string]string{"routing_key": "test-routing-key"},
			CustomFields: map[string]string{
				"routing_key": "test-routing-key",
			},
		}

		err := nm.sendResolvedWebhook(webhook, []*alerts.Alert{testAlert}, resolvedAt)
		if err != nil {
			t.Fatalf("sendResolvedWebhook pagerduty: %v", err)
		}

		var payload map[string]any
		if err := json.Unmarshal(gotBody, &payload); err != nil {
			t.Fatalf("unmarshal pagerduty payload: %v", err)
		}
		if payload["event_action"] != "resolve" {
			t.Errorf("expected event_action 'resolve', got %v", payload["event_action"])
		}
		if payload["dedup_key"] != testAlert.ID {
			t.Errorf("expected dedup_key %q, got %v", testAlert.ID, payload["dedup_key"])
		}
	})

	t.Run("slack resolved uses header block", func(t *testing.T) {
		var gotBody []byte
		server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			gotBody = body
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		nm := NewNotificationManager("https://pulse.local")
		_ = nm.UpdateAllowedPrivateCIDRs("127.0.0.1")

		webhook := WebhookConfig{
			Name:    "slack-test",
			URL:     server.URL + "/services/T123/B456/xyz",
			Enabled: true,
			Service: "slack",
		}

		err := nm.sendResolvedWebhook(webhook, []*alerts.Alert{testAlert}, resolvedAt)
		if err != nil {
			t.Fatalf("sendResolvedWebhook slack: %v", err)
		}

		var payload map[string]any
		if err := json.Unmarshal(gotBody, &payload); err != nil {
			t.Fatalf("unmarshal slack payload: %v", err)
		}
		blocks, _ := payload["blocks"].([]any)
		if len(blocks) == 0 {
			t.Fatal("expected blocks in slack payload")
		}
		header := blocks[0].(map[string]any)
		if header["type"] != "header" {
			t.Errorf("expected first block to be header, got %v", header["type"])
		}
		text := header["text"].(map[string]any)["text"].(string)
		if !strings.Contains(text, "Resolved") {
			t.Errorf("expected 'Resolved' in header text, got %q", text)
		}
	})

	t.Run("generic fallback uses canonical alert identifier with no service", func(t *testing.T) {
		// When no service is set, the generic JSON fallback should still work.
		var gotBody []byte
		server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			gotBody = body
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		nm := NewNotificationManager("https://pulse.local")
		_ = nm.UpdateAllowedPrivateCIDRs("127.0.0.1")

		webhook := WebhookConfig{
			Name:    "generic-test",
			URL:     server.URL + "/hook",
			Enabled: true,
			// No service set — triggers generic fallback
		}

		err := nm.sendResolvedWebhook(webhook, []*alerts.Alert{testAlert}, resolvedAt)
		if err != nil {
			t.Fatalf("sendResolvedWebhook generic: %v", err)
		}

		var payload map[string]any
		if err := json.Unmarshal(gotBody, &payload); err != nil {
			t.Fatalf("unmarshal generic payload: %v", err)
		}
		if payload["event"] != "resolved" {
			t.Errorf("expected event 'resolved', got %v", payload["event"])
		}
		if payload["alertIdentifier"] != testAlert.ID {
			t.Errorf("expected alertIdentifier %q, got %v", testAlert.ID, payload["alertIdentifier"])
		}
		if _, ok := payload[legacyCamelAlertIdentifierField]; ok {
			t.Errorf(
				"did not expect legacy %s in generic payload, got %v",
				legacyCamelAlertIdentifierField,
				payload[legacyCamelAlertIdentifierField],
			)
		}
	})

	t.Run("generic service also uses canonical alert identifier fallback", func(t *testing.T) {
		// When service is explicitly "generic", it should use the same generic payload shape.
		var gotBody []byte
		server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			gotBody = body
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		nm := NewNotificationManager("https://pulse.local")
		_ = nm.UpdateAllowedPrivateCIDRs("127.0.0.1")

		webhook := WebhookConfig{
			Name:    "generic-explicit-test",
			URL:     server.URL + "/hook",
			Enabled: true,
			Service: "generic",
		}

		err := nm.sendResolvedWebhook(webhook, []*alerts.Alert{testAlert}, resolvedAt)
		if err != nil {
			t.Fatalf("sendResolvedWebhook generic explicit: %v", err)
		}

		var payload map[string]any
		if err := json.Unmarshal(gotBody, &payload); err != nil {
			t.Fatalf("unmarshal generic explicit payload: %v", err)
		}
		if payload["event"] != "resolved" {
			t.Errorf("expected event 'resolved', got %v", payload["event"])
		}
		if payload["alertIdentifier"] != testAlert.ID {
			t.Errorf("expected alertIdentifier %q, got %v", testAlert.ID, payload["alertIdentifier"])
		}
		if _, ok := payload[legacyCamelAlertIdentifierField]; ok {
			t.Errorf(
				"did not expect legacy %s in generic explicit payload, got %v",
				legacyCamelAlertIdentifierField,
				payload[legacyCamelAlertIdentifierField],
			)
		}
	})

	t.Run("custom template overrides service template", func(t *testing.T) {
		var gotBody []byte
		server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			gotBody = body
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		nm := NewNotificationManager("https://pulse.local")
		_ = nm.UpdateAllowedPrivateCIDRs("127.0.0.1")

		webhook := WebhookConfig{
			Name:     "custom-test",
			URL:      server.URL + "/custom",
			Enabled:  true,
			Service:  "discord",
			Template: `{"custom": true, "event": "{{.Event}}", "` + "alert_identifier" + `": "{{.ID}}"}`,
		}

		err := nm.sendResolvedWebhook(webhook, []*alerts.Alert{testAlert}, resolvedAt)
		if err != nil {
			t.Fatalf("sendResolvedWebhook custom template: %v", err)
		}

		var payload map[string]any
		if err := json.Unmarshal(gotBody, &payload); err != nil {
			t.Fatalf("unmarshal custom payload: %v", err)
		}
		if payload["custom"] != true {
			t.Errorf("expected custom=true, got %v", payload["custom"])
		}
		if payload["event"] != "resolved" {
			t.Errorf("expected event 'resolved', got %v", payload["event"])
		}
	})
}

func TestSendResolvedWebhookSkipsNilLeadingAlerts(t *testing.T) {
	t.Parallel()
	// Regression: sendResolvedWebhook should find the first non-nil alert
	// even if leading entries are nil.
	var gotBody []byte
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		gotBody = body
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	nm := NewNotificationManager("https://pulse.local")
	_ = nm.UpdateAllowedPrivateCIDRs("127.0.0.1")

	validAlert := &alerts.Alert{
		ID:        "sparse-1",
		Type:      "cpu",
		Level:     alerts.AlertLevelWarning,
		Node:      "pve1",
		StartTime: time.Now().Add(-5 * time.Minute),
	}

	webhook := WebhookConfig{
		Name:    "sparse-test",
		URL:     server.URL + "/hook",
		Enabled: true,
	}

	// Leading nil entries — should still work
	err := nm.sendResolvedWebhook(webhook, []*alerts.Alert{nil, nil, validAlert}, time.Now())
	if err != nil {
		t.Fatalf("sendResolvedWebhook with nil-leading list: %v", err)
	}

	var payload map[string]any
	if err := json.Unmarshal(gotBody, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if payload["event"] != "resolved" {
		t.Errorf("expected event 'resolved', got %v", payload["event"])
	}

	// All-nil list should return error
	err = nm.sendResolvedWebhook(webhook, []*alerts.Alert{nil, nil}, time.Now())
	if err == nil {
		t.Fatal("expected error for all-nil alert list")
	}
}

func TestPrepareWebhookDataSetsEventField(t *testing.T) {
	t.Parallel()
	nm := &NotificationManager{publicURL: "http://example.com"}
	alert := &alerts.Alert{
		ID:        "test-1",
		StartTime: time.Now(),
	}

	data := nm.prepareWebhookData(alert, nil)
	if data.Event != "alert" {
		t.Fatalf("expected Event to be 'alert', got %q", data.Event)
	}
}

func TestPrepareWebhookDeliveryContext_ServiceEnrichment(t *testing.T) {
	t.Parallel()
	nm := &NotificationManager{}

	t.Run("pagerduty copies routing key into custom fields", func(t *testing.T) {
		webhook := WebhookConfig{
			Name:    "pd",
			URL:     "https://example.com/hook",
			Service: "pagerduty",
			Headers: map[string]string{"routing_key": "route-123"},
		}
		data := WebhookPayloadData{}

		_, enriched, err := nm.prepareWebhookDeliveryContext(webhook, data)
		if err != nil {
			t.Fatalf("prepareWebhookDeliveryContext error = %v", err)
		}
		if enriched.CustomFields["routing_key"] != "route-123" {
			t.Fatalf("expected routing_key to be copied, got %#v", enriched.CustomFields)
		}
	})

	t.Run("pushover leaves canonical custom fields untouched at service boundary", func(t *testing.T) {
		webhook := WebhookConfig{
			Name:    "po",
			URL:     "https://example.com/hook",
			Service: "pushover",
		}
		data := WebhookPayloadData{
			CustomFields: map[string]interface{}{
				"token": "canonical-app",
				"user":  "canonical-user",
			},
		}

		_, enriched, err := nm.prepareWebhookDeliveryContext(webhook, data)
		if err != nil {
			t.Fatalf("prepareWebhookDeliveryContext error = %v", err)
		}
		if enriched.CustomFields["token"] != "canonical-app" {
			t.Fatalf("expected canonical token to be preserved, got %#v", enriched.CustomFields)
		}
		if enriched.CustomFields["user"] != "canonical-user" {
			t.Fatalf("expected canonical user to be preserved, got %#v", enriched.CustomFields)
		}
	})
}

func TestRenderWebhookPayloadJSON_UsesResolvedServiceTemplate(t *testing.T) {
	t.Parallel()
	nm := &NotificationManager{}
	webhook := WebhookConfig{
		Name:    "slack",
		URL:     "https://example.com/hook",
		Service: "slack",
	}
	data := WebhookPayloadData{
		ID:           "alert-1",
		Event:        "resolved",
		ResourceName: "vm-100",
		Node:         "pve-1",
		Type:         "cpu",
		Duration:     "5m",
		ResolvedAt:   time.Now().Format(time.RFC3339),
		Message:      "vm-100 on pve-1 is now healthy",
	}

	payload, err := nm.renderWebhookPayloadJSON(webhook, data, webhookRenderModeResolved, func() ([]byte, error) {
		t.Fatal("expected resolved service template before fallback")
		return nil, nil
	})
	if err != nil {
		t.Fatalf("renderWebhookPayloadJSON error = %v", err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if decoded["text"] == nil {
		t.Fatalf("expected slack resolved template payload, got %#v", decoded)
	}
}

func TestGetQueueStatsNotifications(t *testing.T) {
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	nm := NewNotificationManager("")
	defer nm.Stop()

	stats, err := nm.GetQueueStats()
	if err != nil {
		t.Fatalf("GetQueueStats failed: %v", err)
	}
	if stats == nil {
		t.Fatal("expected non-nil queue stats")
	}
}

func TestNewNotificationManagerWithDataDir_FallsBackToInMemoryQueue(t *testing.T) {
	t.Parallel()
	tempDir := t.TempDir()
	blockingFile := tempDir + "/blocked"
	if err := os.WriteFile(blockingFile, []byte("blocking"), 0644); err != nil {
		t.Fatalf("failed to create blocking file: %v", err)
	}

	nm := NewNotificationManagerWithDataDir("", blockingFile+"/subdir")
	defer nm.Stop()

	queue := nm.GetQueue()
	if queue == nil {
		t.Fatal("expected in-memory queue fallback, got nil queue")
	}
	if queue.dbPath != ":memory:" {
		t.Fatalf("expected in-memory queue dbPath, got %q", queue.dbPath)
	}

	stats, err := nm.GetQueueStats()
	if err != nil {
		t.Fatalf("GetQueueStats failed: %v", err)
	}
	if stats == nil {
		t.Fatal("expected non-nil queue stats from in-memory fallback")
	}
}

func TestSendTestWebhook(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManager("https://pulse.local")
	_ = nm.UpdateAllowedPrivateCIDRs("127.0.0.1")

	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	webhook := WebhookConfig{
		Name:    "Test",
		URL:     server.URL,
		Enabled: true,
	}

	err := nm.SendTestWebhook(webhook)
	if err != nil {
		t.Fatalf("SendTestWebhook failed: %v", err)
	}
}

func TestSendTestWebhook_UsesEnhancedWebhookTestOwnership(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManager("https://pulse.local")
	_ = nm.UpdateAllowedPrivateCIDRs("127.0.0.1")

	var (
		contentType string
		body        string
	)
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		contentType = r.Header.Get("Content-Type")
		payload, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("failed to read request body: %v", err)
		}
		body = string(payload)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	webhook := WebhookConfig{
		Name:    "Discord Test",
		URL:     server.URL,
		Service: "discord",
		Enabled: true,
	}

	if err := nm.SendTestWebhook(webhook); err != nil {
		t.Fatalf("SendTestWebhook failed: %v", err)
	}

	if contentType != "application/json" {
		t.Fatalf("expected content type application/json, got %q", contentType)
	}
	if !strings.Contains(body, `"username": "Pulse Monitoring"`) {
		t.Fatalf("expected discord service template payload, got %s", body)
	}
}

func TestSendTestWebhook_ReturnsDeliveryError(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManager("https://pulse.local")

	webhook := WebhookConfig{
		Name:    "Broken",
		URL:     "http://127.0.0.1/webhook",
		Enabled: true,
	}

	err := nm.SendTestWebhook(webhook)
	if err == nil {
		t.Fatal("expected webhook delivery error")
	}
	if !strings.Contains(err.Error(), "webhook URL validation failed") {
		t.Fatalf("expected validation failure, got %v", err)
	}
}

func TestSendTestNotificationWithConfig(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManager("")

	// Test email config
	err := nm.SendTestNotificationWithConfig("email", &EmailConfig{Enabled: false}, nil)
	if err == nil {
		t.Fatal("expected error for disabled email config")
	}
}

func TestSendTestNotification_EmailReturnsDeliveryError(t *testing.T) {
	t.Parallel()
	nm := withZeroEmailRetryDelay(&NotificationManager{
		emailConfig: EmailConfig{
			Enabled:  true,
			SMTPHost: "invalid.localhost.test",
			SMTPPort: 25,
			From:     "alerts@example.com",
			To:       []string{"ops@example.com"},
		},
	})

	err := nm.SendTestNotification("email")
	if err == nil {
		t.Fatal("expected email delivery error")
	}
	if !strings.Contains(err.Error(), "failed to send email") {
		t.Fatalf("expected delivery error, got %v", err)
	}
}

func TestSendTestNotification_WebhookReturnsDeliveryError(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManager("https://pulse.local")
	nm.webhooks = []WebhookConfig{
		{
			Name:    "Broken",
			URL:     "http://127.0.0.1/webhook",
			Enabled: true,
		},
	}

	err := nm.SendTestNotification("webhook")
	if err == nil {
		t.Fatal("expected webhook delivery error")
	}
	if !strings.Contains(err.Error(), "webhook URL validation failed") {
		t.Fatalf("expected validation failure, got %v", err)
	}
}

func TestSendTestNotification_WebhookUsesCanonicalTestExecutor(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManager("https://pulse.local")
	_ = nm.UpdateAllowedPrivateCIDRs("127.0.0.1")

	var (
		contentType string
		body        string
	)
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		contentType = r.Header.Get("Content-Type")
		payload, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("failed to read request body: %v", err)
		}
		body = string(payload)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	nm.webhooks = []WebhookConfig{
		{
			Name:    "Discord Saved",
			URL:     server.URL,
			Service: "discord",
			Enabled: true,
		},
	}

	if err := nm.SendTestNotification("webhook"); err != nil {
		t.Fatalf("SendTestNotification webhook failed: %v", err)
	}

	if contentType != "application/json" {
		t.Fatalf("expected content type application/json, got %q", contentType)
	}
	if !strings.Contains(body, `"username": "Pulse Monitoring"`) {
		t.Fatalf("expected discord service template payload, got %s", body)
	}
}

func TestGetEmailConfigReturnsDefensiveCopy(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManager("")
	defer nm.Stop()

	initial := EmailConfig{
		Enabled:  true,
		SMTPHost: "smtp.example.com",
		SMTPPort: 587,
		From:     "alerts@example.com",
		To:       []string{"ops@example.com", "admin@example.com"},
	}
	nm.SetEmailConfig(initial)

	initial.To[0] = "mutated@example.com"

	cfg := nm.GetEmailConfig()
	if cfg.To[0] != "ops@example.com" {
		t.Fatalf("expected manager to copy caller input, got %q", cfg.To[0])
	}

	cfg.To[0] = "another-change@example.com"
	cfgAgain := nm.GetEmailConfig()
	if cfgAgain.To[0] != "ops@example.com" {
		t.Fatalf("expected manager to return defensive copy, got %q", cfgAgain.To[0])
	}
}

func TestGetWebhooksReturnsDeepCopies(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManager("")
	defer nm.Stop()

	original := WebhookConfig{
		ID:      "hook-1",
		Name:    "Primary",
		URL:     "https://example.com/hook",
		Enabled: true,
		Headers: map[string]string{
			"X-Test": "value-1",
		},
		CustomFields: map[string]string{
			"severity": "critical",
		},
	}

	nm.AddWebhook(original)

	original.Headers["X-Test"] = "mutated"
	original.CustomFields["severity"] = "mutated"

	webhooks := nm.GetWebhooks()
	if webhooks[0].Headers["X-Test"] != "value-1" {
		t.Fatalf("expected AddWebhook to copy header map, got %q", webhooks[0].Headers["X-Test"])
	}
	if webhooks[0].CustomFields["severity"] != "critical" {
		t.Fatalf("expected AddWebhook to copy custom field map, got %q", webhooks[0].CustomFields["severity"])
	}

	webhooks[0].Headers["X-Test"] = "caller-changed"
	webhooks[0].CustomFields["severity"] = "caller-changed"

	again := nm.GetWebhooks()
	if again[0].Headers["X-Test"] != "value-1" {
		t.Fatalf("expected GetWebhooks to return defensive copies, got %q", again[0].Headers["X-Test"])
	}
	if again[0].CustomFields["severity"] != "critical" {
		t.Fatalf("expected GetWebhooks to return defensive copies, got %q", again[0].CustomFields["severity"])
	}
}

func TestSendGroupedAlertsQueueEnqueueFailureDoesNotDeadlock(t *testing.T) {
	// Hold the fallback rather than run it: the cooldown check below needs it
	// not to have delivered. Stop waits for direct delivery it owns, so the
	// held fallback completes against an in-memory SMTP server before Stop.
	var held []func()
	origSpawn := spawnAsync
	spawnAsync = func(f func()) { held = append(held, f) }
	t.Cleanup(func() { spawnAsync = origSpawn })

	nm := NewNotificationManager("")
	defer nm.Stop()
	nm.SetGroupingWindow(3600)
	nm.SetCooldown(0)
	nm.SetEmailConfig(EmailConfig{
		Enabled:  true,
		SMTPHost: "localhost",
		SMTPPort: 25,
		From:     "alerts@example.com",
		To:       []string{"ops@example.com"},
	})

	queue := nm.GetQueue()
	if queue == nil {
		t.Skip("queue unavailable in this environment")
	}
	_ = queue.Stop()

	alert := &alerts.Alert{
		ID:           "deadlock-check",
		Type:         "cpu",
		Level:        alerts.AlertLevelCritical,
		ResourceID:   "resource-1",
		ResourceName: "resource-1",
		Node:         "node-1",
		Instance:     "instance-1",
		Message:      "cpu threshold crossed",
		Value:        95,
		Threshold:    90,
		StartTime:    time.Now(),
	}
	nm.SendAlert(alert)

	done := make(chan struct{})
	go func() {
		nm.sendGroupedAlerts()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("sendGroupedAlerts deadlocked when queue enqueue failed")
	}

	nm.mu.RLock()
	_, notified := nm.lastNotified[alert.ID]
	nm.mu.RUnlock()
	if notified {
		t.Fatal("did not expect a cooldown record when fallback delivery never ran")
	}
	if len(held) == 0 {
		t.Fatal("enqueue failure did not hand the group to direct delivery")
	}
	stubSMTPDialSuccess(t, nil)
	for _, deliver := range held {
		deliver()
	}
}

func TestNormalizeWebhookConfig_CanonicalizesPushoverCustomFields(t *testing.T) {
	t.Parallel()
	webhook := NormalizeWebhookConfig(WebhookConfig{
		ID:      "hook-pushover",
		Name:    "Pushover",
		URL:     "https://api.pushover.net/1/messages.json",
		Service: "pushover",
		CustomFields: map[string]string{
			"app_token":  "legacy-app",
			"user_token": "legacy-user",
		},
	})
	if got := webhook.CustomFields["token"]; got != "legacy-app" {
		t.Fatalf("expected canonical token custom field, got %q", got)
	}
	if got := webhook.CustomFields["user"]; got != "legacy-user" {
		t.Fatalf("expected canonical user custom field, got %q", got)
	}
	if _, ok := webhook.CustomFields["app_token"]; ok {
		t.Fatalf("expected legacy app_token field to be removed")
	}
	if _, ok := webhook.CustomFields["user_token"]; ok {
		t.Fatalf("expected legacy user_token field to be removed")
	}
}

func TestSendResolvedAlertQueueEnqueueFailureFallsBackToSharedDeliveryExecutor(t *testing.T) {
	origSpawn := spawnAsync
	spawnAsync = func(f func()) { f() }
	t.Cleanup(func() { spawnAsync = origSpawn })

	requests := make(chan map[string]any, 1)
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload map[string]any
		_ = json.Unmarshal(body, &payload)
		requests <- payload
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	nm := NewNotificationManagerWithDataDir("https://pulse.local", t.TempDir())
	defer nm.Stop()
	_ = nm.UpdateAllowedPrivateCIDRs("127.0.0.1")
	webhook := WebhookConfig{
		ID:      "resolved-fallback-hook",
		Name:    "resolved-fallback",
		URL:     server.URL + "/hook",
		Enabled: true,
	}
	nm.AddWebhook(webhook)

	queue := nm.GetQueue()
	if queue == nil {
		t.Skip("queue unavailable in this environment")
	}

	alert := &alerts.Alert{
		ID:           "resolved-fallback-1",
		Type:         "cpu",
		Level:        alerts.AlertLevelWarning,
		ResourceID:   "resource-1",
		ResourceName: "resource-1",
		Node:         "node-1",
		Instance:     "instance-1",
		Message:      "cpu back to normal",
		StartTime:    time.Now().Add(-5 * time.Minute),
	}
	resolvedAt := time.Now()
	recordFixtureSuccessfulDelivery(nm, notificationDeliveryJob{
		Type: "webhook", Event: eventAlert, Alerts: []*alerts.Alert{alert}, WebhookConfig: &webhook,
	}, resolvedAt.Add(-time.Minute))
	// Keep the receipt store available while forcing only queue insertion to
	// fail. Recovery delivery must remain fail-closed if receipt lookup itself
	// is unavailable.
	if _, err := queue.db.Exec(`CREATE TRIGGER reject_recovery_enqueue BEFORE INSERT ON notification_queue BEGIN SELECT RAISE(ABORT,'synthetic queue insertion refusal'); END`); err != nil {
		t.Fatalf("force queue enqueue failure: %v", err)
	}

	nm.SendResolvedAlert(&alerts.ResolvedAlert{
		Alert:        alert,
		ResolvedTime: resolvedAt,
	})

	select {
	case payload := <-requests:
		if payload["event"] != "resolved" {
			t.Fatalf("expected resolved event, got %v", payload["event"])
		}
		if payload["alertIdentifier"] != alert.ID {
			t.Fatalf("expected canonical alertIdentifier %q, got %v", alert.ID, payload["alertIdentifier"])
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected resolved notification fallback delivery after queue enqueue failure")
	}
}

func TestNotificationManagerStopIdempotentConcurrent(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManager("")

	const callers = 16
	var wg sync.WaitGroup
	wg.Add(callers)

	panicCh := make(chan interface{}, callers)
	for i := 0; i < callers; i++ {
		go func() {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					panicCh <- r
				}
			}()
			nm.Stop()
		}()
	}

	wg.Wait()
	close(panicCh)

	if len(panicCh) > 0 {
		t.Fatalf("Stop panicked under concurrent calls: %v", <-panicCh)
	}
}
