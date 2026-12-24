package notifications

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

// PagerDuty keeps one incident per dedup_key. Two alerts that fire together
// must not share one, or the first to clear closes the other's incident.
func TestPagerDutyGroupedAlertStaysOpenWhenAnotherResolves(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	open := map[string]bool{}
	resolves := 0
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var event struct {
			Action string `json:"event_action"`
			Key    string `json:"dedup_key"`
		}
		_ = json.Unmarshal(body, &event)
		mu.Lock()
		defer mu.Unlock()
		if event.Action == "resolve" {
			delete(open, event.Key)
			resolves++
		} else {
			open[event.Key] = true
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()

	manager := NewNotificationManagerWithDataDir("", t.TempDir())
	t.Cleanup(manager.Stop)
	manager.webhookClient = server.Client()
	require.NoError(t, manager.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
	manager.SetNotifyOnResolve(true)
	manager.SetGroupingConfig(true, 1, false, false)
	manager.AddWebhook(WebhookConfig{ID: "pd", Name: "pd", URL: server.URL, Enabled: true, Service: "pagerduty",
		CustomFields: map[string]string{"routing_key": "key"}})

	start := time.Now()
	disk := &alerts.Alert{ID: "disk", Type: "disk", Level: alerts.AlertLevelCritical, ResourceName: "nas", Node: "pve1", Message: "Disk full", StartTime: start}
	cpu := &alerts.Alert{ID: "cpu", Type: "cpu", Level: alerts.AlertLevelCritical, ResourceName: "web", Node: "pve1", Message: "CPU high", StartTime: start}
	manager.SendAlert(cpu)
	manager.SendAlert(disk)
	delivered := func(alert *alerts.Alert) bool {
		manager.mu.RLock()
		defer manager.mu.RUnlock()
		_, ok := manager.lastNotified[alert.ID]
		return ok
	}
	require.Eventually(t, func() bool { return delivered(cpu) && delivered(disk) }, 15*time.Second, 20*time.Millisecond)

	require.False(t, manager.CancelResolvedAlert(cpu))
	manager.SendResolvedAlert(&alerts.ResolvedAlert{Alert: cpu, ResolvedTime: time.Now()})
	require.Eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return resolves == 1 }, 15*time.Second, 20*time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, map[string]bool{"disk": true}, open, "the disk alert is still firing")
}

// One event per alert means a large outage meets Pulse's own limit of 10
// requests a minute. Waiting for a slot must not use up the delivery attempts.
func TestPagerDutyBurstWaitsForSendLimitWithoutLosingAlerts(t *testing.T) {
	t.Parallel()
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	manager := NewNotificationManagerWithDataDir("", t.TempDir())
	t.Cleanup(manager.Stop)
	manager.webhookClient = server.Client()
	require.NoError(t, manager.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
	manager.SetGroupingConfig(true, 1, false, false)
	manager.AddWebhook(WebhookConfig{ID: "pd", Name: "pd", URL: server.URL, Enabled: true, Service: "pagerduty",
		CustomFields: map[string]string{"routing_key": "key"}})

	const burst = WebhookRateLimitMax + 4
	for i := range burst {
		id := fmt.Sprintf("vm-%d", i)
		manager.SendAlert(&alerts.Alert{ID: id, Type: "powered-off", Level: alerts.AlertLevelCritical, ResourceName: id, Message: "stopped", StartTime: time.Now()})
	}
	require.Eventually(t, func() bool {
		var held int
		err := manager.queue.db.QueryRow(`SELECT COUNT(*) FROM notification_queue
			WHERE status = 'pending' AND attempts = 0 AND next_retry_at > ? AND last_error <> ''`, time.Now().Unix()).Scan(&held)
		stats, statsErr := manager.GetQueueStats()
		return err == nil && statsErr == nil && held == burst-WebhookRateLimitMax && stats["sent"] == WebhookRateLimitMax
	}, 15*time.Second, 20*time.Millisecond)

	// Reminders for the alerts still waiting refresh them. They do not queue more.
	rows, err := manager.queue.db.Query(`SELECT alerts FROM notification_queue WHERE status = 'pending'`)
	require.NoError(t, err)
	var waiting []*alerts.Alert
	for rows.Next() {
		var raw []byte
		require.NoError(t, rows.Scan(&raw))
		var batch []*alerts.Alert
		require.NoError(t, json.Unmarshal(raw, &batch))
		waiting = append(waiting, batch...)
	}
	require.NoError(t, rows.Err())
	require.NoError(t, rows.Close())
	require.Len(t, waiting, burst-WebhookRateLimitMax)
	for _, alert := range waiting {
		alert.LastSeen = time.Now()
		alert.Message = "still stopped"
		manager.SendAlert(alert)
	}
	require.Eventually(t, func() bool {
		var refreshed int
		err := manager.queue.db.QueryRow(`SELECT COUNT(*) FROM notification_queue
			WHERE status = 'pending' AND alerts LIKE '%still stopped%'`).Scan(&refreshed)
		return err == nil && refreshed == len(waiting)
	}, 15*time.Second, 20*time.Millisecond)
	stats, err := manager.GetQueueStats()
	require.NoError(t, err)
	require.Equal(t, len(waiting), stats["pending"], "a reminder must not add to the backlog")
}
