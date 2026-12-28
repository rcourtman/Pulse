package notifications

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

func TestQueuedWebhooksHoldLocalRateLimitWithoutRecordingFailures(t *testing.T) {
	for _, service := range []string{"discord", "slack", "ntfy", "generic"} {
		t.Run(service, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var received atomic.Int32
				endpoint := newResolvedContractServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					received.Add(1)
					w.WriteHeader(http.StatusOK)
				}))
				defer endpoint.Close()

				m := NewNotificationManagerWithDeferredQueue("", t.TempDir())
				defer m.Stop()
				m.webhookClient = endpoint.Client()
				require.NoError(t, m.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
				m.SetGroupingConfig(false, 0, false, false)
				m.SetNotifyOnResolve(true)
				m.AddWebhook(WebhookConfig{
					ID:      "hook-" + service,
					Name:    "Hook " + service,
					Service: service,
					URL:     endpoint.URL + "/" + service,
					Enabled: true,
				})
				require.NoError(t, m.StartQueueProcessing())

				start := time.Now().Add(-time.Minute)
				firstAlerts := make([]*alerts.Alert, WebhookRateLimitMax)
				for i := range WebhookRateLimitMax {
					firstAlerts[i] = quietReplayAlert(fmt.Sprintf("%s-initial-%d", service, i), alerts.AlertLevelWarning, start)
					m.SendAlert(firstAlerts[i])
				}
				time.Sleep(2 * time.Second)
				synctest.Wait()
				require.Equal(t, int32(WebhookRateLimitMax), received.Load())

				// Two extra firings and one recovery exceed the local 10/min window.
				// They must wait cleanly without spending attempts, writing failure
				// audits, or degrading delivery health.
				extra1 := quietReplayAlert(service+"-extra-1", alerts.AlertLevelWarning, start)
				extra2 := quietReplayAlert(service+"-extra-2", alerts.AlertLevelCritical, start)
				m.SendAlert(extra1)
				m.SendAlert(extra2)
				m.CancelResolvedAlert(firstAlerts[0])
				m.SendResolvedAlert(&alerts.ResolvedAlert{Alert: firstAlerts[0], ResolvedTime: time.Now()})
				time.Sleep(2 * time.Second)
				synctest.Wait()

				require.Equal(t, int32(WebhookRateLimitMax), received.Load(), "local rate limit must hold excess queued webhooks")

				q := m.GetQueue()
				var held int
				for _, row := range quietReplayRows(t, q) {
					if row.Status != QueueStatusPending {
						continue
					}
					held++
					require.Zero(t, row.Attempts, "local rate hold must not spend attempts")
					require.Nil(t, row.LastAttempt, "local rate hold must not record an attempt time")
					require.NotNil(t, row.LastError)
					require.Equal(t, webhookRateHoldMessage, *row.LastError)
					require.NotNil(t, row.NextRetryAt)
					require.True(t, row.NextRetryAt.After(time.Now()))
				}
				require.Equal(t, 3, held)

				entries, err := q.GetDeliveryLog(time.Now().Add(-time.Hour), 100)
				require.NoError(t, err)
				for _, entry := range entries {
					require.True(t, entry.Success, "local pacing must not record failed or retrying audit rows")
				}
				telemetry, err := q.GetTelemetryStats(time.Now().Add(-time.Hour))
				require.NoError(t, err)
				require.Equal(t, WebhookRateLimitMax, telemetry.Attempts)
				require.Zero(t, telemetry.FailureClasses.RateLimited, "local pacing must not inflate rate_limited failure telemetry")
				require.Zero(t, telemetry.Failures)
				health := m.DeliveryHealth()
				require.Equal(t, DeliveryHealthy, health.Status)
				require.True(t, health.Healthy)

				// Once the local minute window resets, all three held rows deliver.
				time.Sleep(WebhookRateLimitWindow + 10*time.Second)
				synctest.Wait()
				require.Equal(t, int32(WebhookRateLimitMax+3), received.Load())
				stats, err := q.GetQueueStats()
				require.NoError(t, err)
				require.Equal(t, WebhookRateLimitMax+3, stats[string(QueueStatusSent)])
				require.Zero(t, stats[string(QueueStatusPending)])
				require.Zero(t, stats[string(QueueStatusDLQ)])
			})
		})
	}
}

func TestDirectWebhookStillReturnsLocalRateLimitErrorWhenWindowFull(t *testing.T) {
	t.Parallel()
	endpoint := newResolvedContractServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer endpoint.Close()

	m := NewNotificationManagerWithDeferredQueue("", t.TempDir())
	defer m.Stop()
	m.webhookClient = endpoint.Client()
	require.NoError(t, m.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))

	alert := quietReplayAlert("direct-limit", alerts.AlertLevelWarning, time.Now().Add(-time.Minute))
	cases := []struct {
		name    string
		service string
		url     string
		event   notificationEvent
	}{
		{name: "generic firing", service: "generic", url: endpoint.URL + "/generic", event: eventAlert},
		{name: "discord firing", service: "discord", url: endpoint.URL + "/discord", event: eventAlert},
		{name: "telegram firing", service: "telegram", url: endpoint.URL + "/bot123/sendMessage?chat_id=12345", event: eventAlert},
		{name: "pagerduty firing", service: "pagerduty", url: endpoint.URL + "/pagerduty", event: eventAlert},
		{name: "ntfy resolved", service: "ntfy", url: endpoint.URL + "/ntfy", event: eventResolved},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for range WebhookRateLimitMax {
				require.True(t, m.checkWebhookRateLimit(tc.url))
			}
			err := m.deliverNotificationJob(notificationDeliveryJob{
				Type:       "webhook",
				Event:      tc.event,
				ResolvedAt: time.Now(),
				Alerts:     []*alerts.Alert{alert},
				WebhookConfig: &WebhookConfig{
					ID:      tc.service,
					Name:    tc.service,
					Service: tc.service,
					URL:     tc.url,
					Enabled: true,
				},
			})
			require.Error(t, err)
			var hold *webhookRateHold
			require.False(t, errors.As(err, &hold), "direct sends have no queue row to hold")
			require.Equal(t, NotificationFailureRateLimited, ClassifyNotificationFailureError(err))
			retryAfter, ok := RetryAfterFromError(err)
			require.True(t, ok)
			require.Greater(t, retryAfter, time.Duration(0))
		})
	}
}

func TestDestinationRateLimitCooldownPacesBacklogAndIsolatesHealthyPeers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var limitedHits int
		var healthyHits int
		rateLimitActive := true

		endpoint := newResolvedContractServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			if r.URL.Path == "/limited" {
				limitedHits++
				if rateLimitActive {
					w.Header().Set("Retry-After", "20")
					w.WriteHeader(http.StatusTooManyRequests)
					return
				}
				w.WriteHeader(http.StatusOK)
				return
			}
			healthyHits++
			w.WriteHeader(http.StatusOK)
		}))
		defer endpoint.Close()

		m := NewNotificationManagerWithDeferredQueue("", t.TempDir())
		defer m.Stop()
		m.webhookClient = endpoint.Client()
		require.NoError(t, m.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
		m.SetGroupingConfig(false, 0, false, false)
		m.AddWebhook(WebhookConfig{ID: "limited", Name: "Limited", Service: "generic", URL: endpoint.URL + "/limited", Enabled: true})
		m.AddWebhook(WebhookConfig{ID: "healthy", Name: "Healthy", Service: "generic", URL: endpoint.URL + "/healthy", Enabled: true})

		start := time.Now().Add(-time.Minute)
		for i := range 5 {
			m.SendAlert(quietReplayAlert(fmt.Sprintf("burst-%d", i), alerts.AlertLevelWarning, start))
		}
		require.NoError(t, m.StartQueueProcessing())
		time.Sleep(2 * time.Second)
		synctest.Wait()

		// Healthy peer receives all 5 immediately; rate-limited peer receives only
		// the single 429 probe instead of slamming all 5 rows into the 429 wall.
		mu.Lock()
		require.Equal(t, 5, healthyHits, "healthy destination must not wait for a rate-limited peer")
		require.Equal(t, 1, limitedHits, "backlog rows must not hammer a destination during Retry-After")
		mu.Unlock()

		// A fresh alert arriving mid-cooldown must also wait on the limited destination
		// while still reaching the healthy peer immediately.
		time.Sleep(5 * time.Second)
		m.SendAlert(quietReplayAlert("burst-mid-cooldown", alerts.AlertLevelCritical, start))
		time.Sleep(5 * time.Second)
		synctest.Wait()

		mu.Lock()
		require.Equal(t, 6, healthyHits)
		require.Equal(t, 1, limitedHits, "new alerts during Retry-After must not hit the rate-limited destination")
		mu.Unlock()

		q := m.GetQueue()
		var untouchedPending int
		for _, row := range quietReplayRows(t, q) {
			if row.Status == QueueStatusPending && row.Attempts == 0 {
				untouchedPending++
			}
		}
		require.Equal(t, 5, untouchedPending, "sibling rows must keep their full attempt budget")

		entries, err := q.GetDeliveryLog(time.Now().Add(-time.Hour), 100)
		require.NoError(t, err)
		var rateLimitedRetries int
		for _, entry := range entries {
			if !entry.Success && entry.FailureClass == string(NotificationFailureRateLimited) {
				rateLimitedRetries++
			}
		}
		require.Equal(t, 1, rateLimitedRetries, "only the initial 429 attempt should be recorded in the delivery log")
		require.Equal(t, DeliveryHealthy, m.DeliveryHealth().Status)

		// Once Retry-After elapses, the provider accepts requests and all 6 rows drain.
		mu.Lock()
		rateLimitActive = false
		mu.Unlock()

		time.Sleep(15 * time.Second)
		synctest.Wait()

		mu.Lock()
		require.Equal(t, 6, healthyHits)
		require.Equal(t, 7, limitedHits, "1 initial 429 plus 6 delivered rows after cooldown")
		mu.Unlock()

		stats, err := q.GetQueueStats()
		require.NoError(t, err)
		require.Equal(t, 12, stats[string(QueueStatusSent)])
		require.Zero(t, stats[string(QueueStatusPending)])
		require.Zero(t, stats[string(QueueStatusDLQ)])
	})
}

func TestDestinationRateLimitSurvivesRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		open := func() *NotificationQueue {
			t.Helper()
			q, err := NewNotificationQueue(dir)
			require.NoError(t, err)
			return q
		}
		q := open()
		defer func() { require.NoError(t, q.Stop()) }()
		add := func(id, destination string, attempts int) *QueuedNotification {
			t.Helper()
			hook := &WebhookConfig{ID: destination, Service: "generic", URL: "https://example.invalid/" + destination, Enabled: true}
			raw, err := configJSONForNotificationDeliveryJob(notificationDeliveryJob{Type: "webhook", WebhookConfig: hook})
			require.NoError(t, err)
			row := &QueuedNotification{
				ID: id, Type: "webhook", Config: raw, MaxAttempts: attempts,
				Alerts: []*alerts.Alert{quietReplayAlert(id, alerts.AlertLevelWarning, time.Now().Add(-time.Minute))},
			}
			require.NoError(t, q.Enqueue(row))
			return row
		}
		first := add("first", "limited", 5)
		terminal := add("last", "retained", 1)
		q.SetProcessor(func(*QueuedNotification) error {
			return FailfWithClassAndRetryAfter(NotificationFailureRateLimited, 20*time.Second, "HTTP 429")
		})
		synctest.Wait()
		require.True(t, q.destinationRateLimited(destinationWorkerKey(first)))
		require.True(t, q.destinationRateLimited(destinationWorkerKey(terminal)))
		require.NoError(t, q.Stop())

		// Both destinations asked us to wait, even though one exhausted its
		// attempts. The new alert has no retry time of its own.
		time.Sleep(6 * time.Second)
		q = open()
		add("fresh", "limited", 5)
		add("peer", "healthy", 5)
		var mu sync.Mutex
		var sent []string
		deliveries := func() []string {
			mu.Lock()
			defer mu.Unlock()
			return slices.Clone(sent)
		}
		accept := func(row *QueuedNotification) error {
			mu.Lock()
			defer mu.Unlock()
			sent = append(sent, row.ID)
			return nil
		}
		q.SetProcessor(accept)
		synctest.Wait()
		require.Equal(t, []string{"peer"}, deliveries())
		require.True(t, q.destinationRateLimited(destinationWorkerKey(terminal)))
		require.NoError(t, q.Stop())

		// A manual retry releases only the retained destination. Reopen
		// before it sends to check that the override also survives a restart.
		q = open()
		_, err := q.db.Exec(`CREATE TRIGGER block_retry BEFORE DELETE ON notification_rate_limits
			BEGIN SELECT RAISE(ABORT, 'retry write failed'); END`)
		require.NoError(t, err)
		_, err = q.RetryTerminalFailures()
		require.ErrorContains(t, err, "retry write failed")
		require.True(t, q.destinationRateLimited(destinationWorkerKey(terminal)))
		_, err = q.db.Exec("DROP TRIGGER block_retry")
		require.NoError(t, err)
		count, err := q.RetryTerminalFailures()
		require.NoError(t, err)
		require.Equal(t, 1, count)
		require.NoError(t, q.Stop())
		q = open()
		q.SetProcessor(accept)
		time.Sleep(13 * time.Second)
		synctest.Wait()
		require.Equal(t, []string{"peer", "last"}, deliveries())
		// A restart must not start a fresh twenty-second wait.
		time.Sleep(3 * time.Second)
		synctest.Wait()
		require.ElementsMatch(t, []string{"first", "fresh", "peer", "last"}, deliveries())
		for _, row := range quietReplayRows(t, q) {
			require.Equal(t, QueueStatusSent, row.Status)
			if row.ID == "fresh" {
				require.Equal(t, 1, row.Attempts)
			}
		}
		require.NoError(t, q.cleanupDestinationRateLimits())
		var remaining int
		require.NoError(t, q.db.QueryRow("SELECT count(*) FROM notification_rate_limits").Scan(&remaining))
		require.Zero(t, remaining)
	})
}

func TestRetryTerminalFailuresClearsDestinationRateLimitCooldown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var reject atomic.Bool
		reject.Store(true)
		var hits atomic.Int32

		endpoint := newResolvedContractServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			if reject.Load() {
				w.Header().Set("Retry-After", "600")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			w.WriteHeader(http.StatusOK)
		}))
		defer endpoint.Close()

		m := NewNotificationManagerWithDeferredQueue("", t.TempDir())
		defer m.Stop()
		m.webhookClient = endpoint.Client()
		require.NoError(t, m.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
		m.SetGroupingConfig(false, 0, false, false)
		hook := WebhookConfig{ID: "dlq-429", Name: "DLQ 429", Service: "generic", URL: endpoint.URL + "/dlq", Enabled: true}
		m.AddWebhook(hook)
		require.NoError(t, m.StartQueueProcessing())

		q := m.GetQueue()
		rawConfig, err := configJSONForNotificationDeliveryJob(notificationDeliveryJob{Type: "webhook", WebhookConfig: &hook})
		require.NoError(t, err)
		row := &QueuedNotification{
			ID:          "single-attempt-429",
			Type:        "webhook",
			Alerts:      []*alerts.Alert{quietReplayAlert("dlq-alert", alerts.AlertLevelWarning, time.Now().Add(-time.Minute))},
			Config:      rawConfig,
			MaxAttempts: 1,
		}
		require.NoError(t, q.Enqueue(row))
		time.Sleep(2 * time.Second)
		synctest.Wait()

		require.Equal(t, int32(1), hits.Load())
		require.True(t, q.destinationRateLimited(destinationWorkerKey(row)))

		// Operator explicitly retries terminal failures: the old 10-minute cooldown
		// must clear so the retry sends immediately.
		reject.Store(false)
		retried, err := q.RetryTerminalFailures()
		require.NoError(t, err)
		require.Equal(t, 1, retried)
		require.False(t, q.destinationRateLimited(destinationWorkerKey(row)))

		time.Sleep(2 * time.Second)
		synctest.Wait()
		require.Equal(t, int32(2), hits.Load())
		stats, err := q.GetQueueStats()
		require.NoError(t, err)
		require.Equal(t, 1, stats[string(QueueStatusSent)])
		require.Zero(t, stats[string(QueueStatusDLQ)])
	})
}

func TestTelegramFloodControlCoolsDownDestinationBatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var telegramHits int
		var peerHits int
		floodActive := true

		endpoint := newResolvedContractServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			if r.URL.Path == "/telegram" {
				telegramHits++
				if floodActive {
					w.WriteHeader(http.StatusTooManyRequests)
					fmt.Fprint(w, `{"ok":false,"error_code":429,"description":"private flood text","parameters":{"retry_after":75}}`)
					return
				}
				w.WriteHeader(http.StatusOK)
				fmt.Fprint(w, `{"ok":true}`)
				return
			}
			peerHits++
			w.WriteHeader(http.StatusOK)
		}))
		defer endpoint.Close()

		m := NewNotificationManagerWithDeferredQueue("", t.TempDir())
		defer m.Stop()
		m.webhookClient = endpoint.Client()
		require.NoError(t, m.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
		m.SetGroupingConfig(false, 0, false, false)
		m.AddWebhook(WebhookConfig{ID: "tg", Name: "Telegram", Service: "telegram", URL: endpoint.URL + "/telegram?chat_id=12345", Enabled: true})
		m.AddWebhook(WebhookConfig{ID: "peer", Name: "Peer", Service: "generic", URL: endpoint.URL + "/peer", Enabled: true})

		start := time.Now().Add(-time.Minute)
		for i := range 3 {
			m.SendAlert(quietReplayAlert(fmt.Sprintf("tg-burst-%d", i), alerts.AlertLevelWarning, start))
		}
		require.NoError(t, m.StartQueueProcessing())
		time.Sleep(2 * time.Second)
		synctest.Wait()

		// Healthy peer drains immediately; Telegram stops after the first 429 and
		// keeps sibling rows untouched through the 75-second JSON retry_after window.
		mu.Lock()
		require.Equal(t, 3, peerHits)
		require.Equal(t, 1, telegramHits)
		mu.Unlock()

		time.Sleep(60 * time.Second)
		synctest.Wait()

		mu.Lock()
		require.Equal(t, 1, telegramHits, "Telegram batch must stay cooled down through the 75s parameters.retry_after window")
		mu.Unlock()

		q := m.GetQueue()
		var untouched int
		for _, row := range quietReplayRows(t, q) {
			if row.LastError != nil {
				require.NotContains(t, *row.LastError, "private flood text")
			}
			if row.Status == QueueStatusPending && row.Attempts == 0 {
				untouched++
			}
		}
		require.Equal(t, 2, untouched, "sibling Telegram rows must preserve their full attempt budget")

		entries, err := q.GetDeliveryLog(time.Now().Add(-time.Hour), 100)
		require.NoError(t, err)
		var rateLimited int
		for _, entry := range entries {
			require.NotContains(t, entry.ErrorMessage, "private flood text")
			if !entry.Success && entry.FailureClass == string(NotificationFailureRateLimited) {
				rateLimited++
			}
		}
		require.Equal(t, 1, rateLimited)

		// Once the 75s flood window passes and Telegram accepts, all 3 alerts deliver.
		mu.Lock()
		floodActive = false
		mu.Unlock()

		time.Sleep(25 * time.Second)
		synctest.Wait()

		mu.Lock()
		require.Equal(t, 3, peerHits)
		require.Equal(t, 4, telegramHits, "1 initial 429 plus 3 delivered rows after flood window")
		mu.Unlock()

		stats, err := q.GetQueueStats()
		require.NoError(t, err)
		require.Equal(t, 6, stats[string(QueueStatusSent)])
		require.Zero(t, stats[string(QueueStatusPending)])
		require.Zero(t, stats[string(QueueStatusDLQ)])
	})
}
