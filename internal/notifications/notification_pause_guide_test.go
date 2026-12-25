package notifications

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

// The guide must not equate a settings change with remote containment. Wait
// until the real receiver has the request before changing policy; a subsequent
// queued attempt must be skipped, but the original request can still succeed.
func TestQueuedWebhookPolicyChangeCannotRecallInFlight(t *testing.T) {
	t.Parallel()
	for _, policy := range []string{"global-pause", "destination-disable", "destination-remove"} {
		t.Run(policy, func(t *testing.T) {
			started, release := make(chan struct{}, 1), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			var requests atomic.Int32
			server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				started <- struct{}{}
				<-release
				w.WriteHeader(http.StatusOK)
			}))
			defer server.Close()
			defer unblock() // Also drain the receiver on an assertion failure.
			m := NewNotificationManagerWithDeferredQueue("", t.TempDir())
			defer m.Stop()
			if err := m.UpdateAllowedPrivateCIDRs("127.0.0.1/32"); err != nil {
				t.Fatal(err)
			}
			hook := WebhookConfig{ID: "guide-ops", Enabled: true, Service: "generic", URL: server.URL}
			m.AddWebhook(hook)
			config, err := json.Marshal(hook)
			if err != nil {
				t.Fatal(err)
			}
			job := &QueuedNotification{ID: "in-flight", Type: "webhook", Config: config,
				Alerts: []*alerts.Alert{{ID: "guide-incident", ResourceName: "synthetic-node", Type: "cpu",
					Level: alerts.AlertLevelWarning, StartTime: time.Now().Add(-time.Minute)}}}
			done := make(chan error, 1)
			go func() { done <- m.ProcessQueuedNotification(job) }()
			select {
			case <-started:
			case err := <-done:
				t.Fatalf("request ended before receiver admission: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("receiver did not observe request")
			}
			switch policy {
			case "global-pause":
				m.SetEnabled(false)
			case "destination-disable":
				hook.Enabled = false
				if err := m.UpdateWebhook(hook.ID, hook); err != nil {
					t.Fatal(err)
				}
			case "destination-remove":
				if err := m.DeleteWebhook(hook.ID); err != nil {
					t.Fatal(err)
				}
			}
			if err := m.ProcessQueuedNotification(job); !errors.Is(err, ErrNotificationDeliverySkipped) {
				t.Fatalf("later attempt = %v; want policy skip", err)
			}
			unblock()
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("original in-flight request did not complete: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("original request did not drain")
			}
			if got := requests.Load(); got != 1 {
				t.Fatalf("receiver requests = %d; want exactly the original request", got)
			}
			t.Log("policy blocks a later attempt, but receiver accepts the already in-flight request")
		})
	}
}

// Turning delivery off is a hold. Exercise real enqueue, buffered grouping,
// pause, resume and persistent reconstruction: work admitted before the pause
// survives once per destination, an alert that clears meanwhile does not, and
// alerts raised during the pause are left to their owner.
func TestGlobalNotificationPauseHoldsAdmittedWork(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	open := func() *NotificationManager {
		m := NewNotificationManagerWithDeferredQueue("", dir)
		m.AddWebhook(WebhookConfig{ID: "guide-ops", Enabled: true, Service: "generic", URL: "https://example.test/hook"})
		t.Cleanup(m.Stop)
		return m
	}
	pending := func(m *NotificationManager) map[string]int {
		counts := map[string]int{}
		for _, row := range quietReplayRows(t, m.queue) {
			if row.Status == QueueStatusPending {
				for _, alert := range row.Alerts {
					counts[alert.ID]++
				}
			}
		}
		return counts
	}
	raised := func(id string) *alerts.Alert {
		return &alerts.Alert{ID: id, ResourceName: "synthetic-node", Type: "cpu",
			Level: alerts.AlertLevelWarning, StartTime: time.Now().Add(-time.Minute)}
	}
	m := open()
	m.SetGroupingConfig(false, 0, false, false)
	queued, clears, buffered := raised("queued"), raised("clears"), raised("buffered")
	m.SendAlert(queued)
	m.SendAlert(clears)
	m.SetGroupingConfig(true, 3600, false, false)
	m.SendAlert(buffered)
	if len(m.pendingAlerts) != 1 {
		t.Fatal("fixture did not buffer one alert group")
	}
	m.SetEnabled(false)
	if len(m.pendingAlerts) != 0 || m.groupTimer != nil {
		t.Fatal("pause left a buffered group with a running timer")
	}
	m.SendAlert(raised("during-pause"))
	m.CancelResolvedAlert(clears)
	m.SendResolvedAlert(&alerts.ResolvedAlert{Alert: clears, ResolvedTime: time.Now()})
	want := map[string]int{"queued": 1, "buffered": 1}
	if got := pending(m); !maps.Equal(got, want) {
		t.Fatalf("waiting while paused = %v, want %v", got, want)
	}
	m.Stop()
	m = open()
	m.SetEnabled(false)
	waiting := m.WaitingFirings()
	if !waiting(queued.ID, queued.StartTime) || waiting(clears.ID, clears.StartTime) {
		t.Fatal("the alert owner is not told which alerts still wait")
	}
	m.SetEnabled(true)
	m.RecheckHeldNotifications() // Saving the alert settings does both.
	if due, err := m.queue.GetPending(pendingPerDestination); err != nil || len(due) != 0 {
		t.Fatalf("%d old messages go out before the current ones (%v)", len(due), err)
	}
	if got := pending(m); !maps.Equal(got, want) {
		t.Fatalf("waiting after restart and resume = %v, want %v", got, want)
	}
	// The owner sends the open alerts with a current reading. Each replaces the
	// copy that waited, so nobody gets both.
	m.SetGroupingConfig(false, 0, false, false)
	m.SendAlert(queued)
	if got := pending(m); !maps.Equal(got, want) {
		t.Fatalf("after the owner sent the alert again = %v, want %v", got, want)
	}
}
