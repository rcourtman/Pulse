package notifications

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

// Exercise the shared destination across transitions: generated firing headers
// must not leak into the stored configuration and override recovery metadata.
func TestNtfySeverityRecoveryTransition(t *testing.T) {
	t.Parallel()
	for _, queued := range []bool{false, true} {
		name := "direct"
		if queued {
			name = "queued"
		}
		t.Run(name, func(t *testing.T) { testNtfySeverityRecoveryTransition(t, queued) })
	}
}

func testNtfySeverityRecoveryTransition(t *testing.T, queued bool) {
	type receipt struct {
		header http.Header
		body   string
	}
	receipts := make(chan receipt, 4)
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		receipts <- receipt{r.Header.Clone(), string(body)}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	manager := NewNotificationManagerWithDataDir("", t.TempDir())
	defer manager.Stop()
	manager.webhookClient = server.Client()
	if err := manager.UpdateAllowedPrivateCIDRs("127.0.0.1/32"); err != nil {
		t.Fatal(err)
	}
	webhook := WebhookConfig{Name: "transition", URL: server.URL + "/topic", Enabled: true, Service: "ntfy",
		Headers: map[string]string{"X-Static": "preserved"}}
	manager.AddWebhook(webhook)
	originalHeaders := map[string]string{"X-Static": "preserved"}
	alert := &alerts.Alert{ID: "transition", Type: "cpu", ResourceID: "vm-1", ResourceName: "database", Node: "node-a",
		Message: "CPU above threshold", Value: 99, Threshold: 90, StartTime: time.Now().Add(-time.Minute)}
	sequences := make(map[string]bool)
	for _, step := range []struct {
		name                  string
		level                 alerts.AlertLevel
		resolved              bool
		priority, title, tags string
	}{
		{"warning", alerts.AlertLevelWarning, false, "high", "WARNING: database on node-a", "warning,pulse,cpu"},
		{"critical", alerts.AlertLevelCritical, false, "urgent", "CRITICAL: database on node-a", "rotating_light,pulse,cpu"},
		{"resolved", alerts.AlertLevelCritical, true, "default", "RESOLVED: database", "white_check_mark,pulse,resolved"},
		{"warning again", alerts.AlertLevelWarning, false, "high", "WARNING: database on node-a", "warning,pulse,cpu"},
	} {
		t.Run(step.name, func(t *testing.T) {
			alert.Level = step.level
			before := *alert
			var err error
			if queued {
				config, marshalErr := json.Marshal(webhook)
				if marshalErr != nil {
					t.Fatal(marshalErr)
				}
				kind := "webhook"
				payload := alert.Clone()
				if step.resolved {
					kind += "_resolved"
					annotateResolvedMetadata(payload, time.Now())
				}
				if manager.queue == nil {
					t.Fatal("notification queue unavailable")
				}
				err = manager.queue.Enqueue(&QueuedNotification{
					ID: step.name, Type: kind, Status: QueueStatusPending,
					Config: config, Alerts: []*alerts.Alert{payload}, MaxAttempts: 1,
				})
			} else if step.resolved {
				err = manager.sendResolvedWebhook(webhook, []*alerts.Alert{alert}, time.Now())
			} else {
				err = manager.sendGroupedWebhook(webhook, []*alerts.Alert{alert})
			}
			if err != nil {
				t.Fatal(err)
			}
			var got receipt
			select {
			case got = <-receipts:
			case <-time.After(time.Second):
				t.Fatal("successful send produced no HTTP receipt")
			}
			for key, want := range map[string]string{"Priority": step.priority, "Title": step.title, "Tags": step.tags, "X-Static": "preserved", "Content-Type": "text/plain"} {
				if got.header.Get(key) != want {
					t.Errorf("%s = %q, want %q", key, got.header.Get(key), want)
				}
			}
			sequence := got.header.Get("X-Sequence-ID")
			if queued {
				if !strings.HasPrefix(sequence, "pulse-") || sequences[sequence] {
					t.Errorf("missing or reused sequence %q", sequence)
				}
				sequences[sequence] = true
			} else if sequence != "" {
				t.Error("direct send acquired a queue sequence")
			}
			if step.resolved {
				if !strings.Contains(got.body, "CPU alert for database on node-a has cleared") || strings.Contains(got.body, alert.Message) {
					t.Errorf("unexpected recovery body: %q", got.body)
				}
			} else if !strings.Contains(got.body, alert.Message) {
				t.Errorf("missing trigger context: %q", got.body)
			}
			if !reflect.DeepEqual(webhook.Headers, originalHeaders) {
				t.Error("destination headers mutated")
			}
			if !reflect.DeepEqual(*alert, before) {
				t.Error("source alert mutated")
			}
			if queued {
				// Receipt precedes the queue commit. Wait for completion before
				// advancing the same alert identity to its next lifecycle state.
				deadline := time.Now().Add(3 * time.Second)
				for {
					var status string
					if err := manager.queue.db.QueryRow("SELECT status FROM notification_queue WHERE id = ?", step.name).Scan(&status); err != nil {
						t.Fatal(err)
					}
					if status == string(QueueStatusSent) {
						break
					}
					if time.Now().After(deadline) {
						t.Fatalf("received HTTP request but queue status remained %s", status)
					}
					time.Sleep(time.Millisecond)
				}
			}
		})
	}
}

func TestQueuedNtfyKeepsConfiguredSequence(t *testing.T) {
	t.Parallel()
	requests := make(chan *http.Request, 1)
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.Clone(r.Context())
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	manager := createTestNotificationManager(t)
	manager.webhookClient = server.Client()
	if err := manager.UpdateAllowedPrivateCIDRs("127.0.0.1/32"); err != nil {
		t.Fatal(err)
	}
	alert := &alerts.Alert{ID: "cpu", Type: "cpu", Level: alerts.AlertLevelWarning, ResourceName: "database",
		Message: "CPU above threshold", StartTime: time.Now().Add(-time.Minute)}
	send := func(hook WebhookConfig, event notificationEvent) *http.Request {
		t.Helper()
		job := notificationDeliveryJob{QueueID: "row", Type: "webhook", Event: event,
			WebhookConfig: &hook, Alerts: []*alerts.Alert{alert}}
		if err := manager.deliverNotificationJob(job); err != nil {
			t.Fatal(err)
		}
		return <-requests
	}
	for _, event := range []notificationEvent{eventAlert, eventResolved} {
		for _, alias := range []string{"x-Sequence-iD", "Sequence-ID", "SiD"} {
			hook := WebhookConfig{URL: server.URL + "/topic", Service: "ntfy", Enabled: true,
				Headers: map[string]string{alias: "chosen"}}
			req := send(hook, event)
			if req.Header.Get(alias) != "chosen" || len(hook.Headers) != 1 ||
				(!strings.EqualFold(alias, "X-Sequence-ID") && req.Header.Get("X-Sequence-ID") != "") {
				t.Errorf("changed %s header on %s", alias, event)
			}

			hook.Headers = nil
			hook.URL += "?" + strings.ToLower(alias) + "={{.ResourceName}}"
			req = send(hook, event)
			if req.URL.Query().Get(strings.ToLower(alias)) != "database" || req.Header.Get("X-Sequence-ID") != "" {
				t.Errorf("overrode %s query parameter on %s", alias, event)
			}
		}

		hook := WebhookConfig{URL: server.URL + "/generic", Service: "generic", Enabled: true}
		if send(hook, event).Header.Get("X-Sequence-ID") != "" {
			t.Error("ntfy sequence leaked to a generic webhook")
		}
	}
}
