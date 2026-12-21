package notifications

import (
	"encoding/json"
	"net/http"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

func TestOriginalAlertDeliveredAfterTwoMinuteOutage(t *testing.T) {
	for _, path := range []string{"ordinary", "buffered across restart"} {
		t.Run(path, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				verifyAlertOutageRecovery(t, path == "buffered across restart")
			})
		})
	}
}

// Only the destination transport is replaced. The manager, SQLite queue,
// worker ticker and retry timers run normally on the test clock.
func verifyAlertOutageRecovery(t *testing.T, buffered bool) {
	dir := t.TempDir()
	start := time.Now()
	recoverAt := start.Add(2 * time.Minute)
	alert := quietReplayAlert("single-outage-alert", alerts.AlertLevelWarning, start)
	accepted := make(chan quietReplayReceipt, 8)
	endpoint := newResolvedContractServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload quietReplayReceipt
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		accepted <- payload
		w.WriteHeader(http.StatusOK)
	}))
	transport := continuityRoundTripper(func(r *http.Request) (*http.Response, error) {
		if time.Now().Before(recoverAt) {
			return nil, syscall.ECONNREFUSED
		}
		return endpoint.Client().Transport.RoundTrip(r)
	})
	open := func() *NotificationManager {
		m := NewNotificationManagerWithDeferredQueue("", dir)
		m.webhookClient = &http.Client{Transport: transport}
		require.NoError(t, m.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
		m.AddWebhook(WebhookConfig{ID: "ops", Name: "ops", URL: endpoint.URL, Enabled: true})
		m.SetGroupingConfig(buffered, 1, false, false)
		return m
	}
	m := open()
	defer m.Stop()
	m.SendAlert(alert)
	if buffered {
		m.Stop() // Persist the still-open firing group before its deadline.
		m = open()
		defer m.Stop()
	}
	rows := quietReplayRows(t, m.queue)
	require.Len(t, rows, 1)
	id := rows[0].ID
	require.NoError(t, m.StartQueueProcessing())
	time.Sleep(time.Until(recoverAt))
	rows = quietReplayRows(t, m.queue)
	require.Len(t, rows, 1)
	require.Equal(t, QueueStatusPending, rows[0].Status)
	require.Greater(t, rows[0].Attempts, 2)
	require.Empty(t, accepted)

	require.Eventually(t, func() bool {
		stats, err := m.queue.GetQueueStats()
		return err == nil && stats["sent"] == 1
	}, 3*time.Minute, time.Second)
	rows = quietReplayRows(t, m.queue)
	require.Len(t, rows, 1)
	require.Equal(t, id, rows[0].ID)
	require.Equal(t, defaultQueueMaxAttempts, rows[0].MaxAttempts)
	require.Len(t, accepted, 1)
	payload := <-accepted
	require.Len(t, payload.Alerts, 1)
	require.Equal(t, alert.ID, payload.Alerts[0].ID)
	require.True(t, alert.StartTime.Equal(payload.Alerts[0].StartTime))
	t.Logf("original alert delivered after %s on queue attempt %d", time.Since(start), rows[0].Attempts)
}
