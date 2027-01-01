package notifications

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/textproto"
	"slices"
	"strings"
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

func installInMemorySMTPFixture(t *testing.T, expectedAddr string, received *atomic.Int32) func() {
	t.Helper()
	var servers sync.WaitGroup
	originalDial := smtpDialTimeout
	smtpDialTimeout = func(_, addr string, _ time.Duration) (net.Conn, error) {
		if addr != expectedAddr {
			return nil, fmt.Errorf("unexpected SMTP address %q", addr)
		}
		client, server := net.Pipe()
		servers.Add(1)
		go func() {
			defer servers.Done()
			defer server.Close()
			conn := textproto.NewConn(server)
			if err := conn.PrintfLine("220 fixture ESMTP"); err != nil {
				return
			}
			for {
				line, err := conn.ReadLine()
				if err != nil {
					return
				}
				fields := strings.Fields(line)
				if len(fields) == 0 {
					return
				}
				switch strings.ToUpper(fields[0]) {
				case "EHLO", "HELO", "MAIL", "RCPT":
					if err := conn.PrintfLine("250 OK"); err != nil {
						return
					}
				case "DATA":
					if err := conn.PrintfLine("354 Send message"); err != nil {
						return
					}
					if _, err := conn.ReadDotBytes(); err != nil {
						return
					}
					received.Add(1)
					if err := conn.PrintfLine("250 Accepted"); err != nil {
						return
					}
				case "QUIT":
					_ = conn.PrintfLine("221 Bye")
					return
				default:
					_ = conn.PrintfLine("500 Unknown command")
					return
				}
			}
		}()
		return client, nil
	}
	return func() {
		smtpDialTimeout = originalDial
		servers.Wait()
	}
}

func TestQueuedEmailsHoldLocalRateLimitWithoutRecordingFailures(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var received atomic.Int32
		cleanupSMTP := installInMemorySMTPFixture(t, "smtp.example.test:25", &received)
		defer cleanupSMTP()

		m := NewNotificationManagerWithDeferredQueue("", t.TempDir())
		defer func() {
			m.Stop()
			// Drain in-flight SMTP QUIT goroutines inside the synctest bubble.
			cleanupSMTP()
		}()
		m.SetGroupingConfig(false, 0, false, false)
		m.SetNotifyOnResolve(true)
		require.NoError(t, m.SetEmailConfig(EmailConfig{
			Enabled:   true,
			SMTPHost:  "smtp.example.test",
			SMTPPort:  25,
			From:      "pulse@example.test",
			To:        []string{"ops@example.test"},
			RateLimit: 2,
		}))
		require.NoError(t, m.StartQueueProcessing())

		// 10 firing alerts at 2/min span 5 full windows (> 2 minutes and > 4
		// pacing cycles), which previously tripped stuckDeliveriesLocked and
		// recorded false rate_limited audit failures.
		start := time.Now().Add(-time.Minute)
		sentAlerts := make([]*alerts.Alert, 10)
		for i := range sentAlerts {
			sentAlerts[i] = quietReplayAlert(fmt.Sprintf("email-burst-%d", i), alerts.AlertLevelWarning, start)
			m.SendAlert(sentAlerts[i])
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		require.Equal(t, int32(2), received.Load())

		// Resolve the first delivered alert while the local email window is full.
		m.CancelResolvedAlert(sentAlerts[0])
		m.SendResolvedAlert(&alerts.ResolvedAlert{Alert: sentAlerts[0], ResolvedTime: time.Now()})
		time.Sleep(2 * time.Second)
		synctest.Wait()
		require.Equal(t, int32(2), received.Load(), "local email rate limit must hold excess queued rows")

		q := m.GetQueue()
		var held int
		for _, row := range quietReplayRows(t, q) {
			if row.Status != QueueStatusPending {
				continue
			}
			held++
			require.Zero(t, row.Attempts, "local email rate hold must not spend attempts")
			require.Nil(t, row.LastAttempt, "local email rate hold must not record an attempt time")
			require.NotNil(t, row.LastError)
			require.Equal(t, webhookRateHoldMessage, *row.LastError)
			require.NotNil(t, row.NextRetryAt)
			require.True(t, row.NextRetryAt.After(time.Now()))
			require.False(t, q.destinationRateLimited(destinationWorkerKey(row)), "local email pacing must not persist a provider-429 wait")
		}
		require.Equal(t, 9, held)

		// Advance through every remaining minute window; DeliveryHealth must stay
		// healthy throughout and zero rate_limited failures may be recorded.
		for window := 1; window <= 5; window++ {
			entries, err := q.GetDeliveryLog(time.Now().Add(-time.Hour), 100)
			require.NoError(t, err)
			for _, entry := range entries {
				require.True(t, entry.Success, "local email pacing must not record failed audit rows")
			}
			telemetry, err := q.GetTelemetryStats(time.Now().Add(-time.Hour))
			require.NoError(t, err)
			require.Zero(t, telemetry.Failures)
			require.Zero(t, telemetry.FailureClasses.RateLimited)
			health := m.DeliveryHealth()
			require.Equal(t, DeliveryHealthy, health.Status)
			require.True(t, health.Healthy)
			require.Zero(t, health.AttentionRequired)

			time.Sleep(65 * time.Second)
			synctest.Wait()
		}

		require.Equal(t, int32(11), received.Load())
		stats, err := q.GetQueueStats()
		require.NoError(t, err)
		require.Equal(t, 11, stats[string(QueueStatusSent)])
		require.Zero(t, stats[string(QueueStatusPending)])
		require.Zero(t, stats[string(QueueStatusDLQ)])

		telemetry, err := q.GetTelemetryStats(time.Now().Add(-time.Hour))
		require.NoError(t, err)
		require.Equal(t, 11, telemetry.Attempts)
		require.Equal(t, 11, telemetry.Deliveries)
		require.Zero(t, telemetry.Failures)
		require.Zero(t, telemetry.FailureClasses.RateLimited)
	})
}

func TestQueuedEmailResolvedGroupLeavesGroupingMethodOnLocalRateHold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var received atomic.Int32
		cleanupSMTP := installInMemorySMTPFixture(t, "smtp.example.test:25", &received)
		defer cleanupSMTP()

		m := NewNotificationManagerWithDeferredQueue("", t.TempDir())
		defer func() {
			m.Stop()
			cleanupSMTP()
		}()
		m.SetGroupingConfig(false, 0, false, false)
		m.SetNotifyOnResolve(true)
		cfg := EmailConfig{
			Enabled:   true,
			SMTPHost:  "smtp.example.test",
			SMTPPort:  25,
			From:      "pulse@example.test",
			To:        []string{"ops@example.test"},
			RateLimit: 2,
		}
		require.NoError(t, m.SetEmailConfig(cfg))
		require.NoError(t, m.StartQueueProcessing())

		// Fill the 2/min local email window with two delivered firings.
		start := time.Now().Add(-time.Minute)
		first := quietReplayAlert("email-rg-1", alerts.AlertLevelWarning, start)
		second := quietReplayAlert("email-rg-2", alerts.AlertLevelWarning, start)
		m.SendAlert(first)
		m.SendAlert(second)
		time.Sleep(2 * time.Second)
		synctest.Wait()
		require.Equal(t, int32(2), received.Load())

		// Enable a 5s grouping window and resolve the first alert; its
		// resolved-group row becomes due while the 2/min window is still full.
		m.SetGroupingConfig(true, 5, false, false)
		m.CancelResolvedAlert(first)
		m.SendResolvedAlert(&alerts.ResolvedAlert{Alert: first, ResolvedTime: time.Now()})
		time.Sleep(10 * time.Second)
		synctest.Wait()
		require.Equal(t, int32(2), received.Load())

		q := m.GetQueue()
		var held *QueuedNotification
		for _, row := range quietReplayRows(t, q) {
			if row.Status == QueueStatusPending {
				require.Nil(t, held)
				held = row
			}
		}
		require.NotNil(t, held)
		require.Zero(t, held.Attempts)
		require.Nil(t, held.LastAttempt)
		require.NotNil(t, held.LastError)
		require.Equal(t, webhookRateHoldMessage, *held.LastError)
		require.Equal(t, "rate-held", held.Method, "a rate-held email recovery group must leave resolved-group so new recoveries do not merge into it")

		// A fresh recovery arriving while the first batch waits for a send slot
		// must open its own row instead of mutating the already-due batch.
		m.CancelResolvedAlert(second)
		m.SendResolvedAlert(&alerts.ResolvedAlert{Alert: second, ResolvedTime: time.Now()})
		synctest.Wait()
		heldAfter := loadQuietReplay(t, q, held.ID)
		require.Len(t, heldAfter.Alerts, 1)

		// Once the 1-minute window resets, both recoveries deliver cleanly.
		time.Sleep(65 * time.Second)
		synctest.Wait()
		require.Equal(t, int32(4), received.Load())
		stats, err := q.GetQueueStats()
		require.NoError(t, err)
		require.Equal(t, 4, stats[string(QueueStatusSent)])
		require.Zero(t, stats[string(QueueStatusPending)])
		require.Zero(t, stats[string(QueueStatusDLQ)])
	})
}

func TestDirectEmailStillReturnsLocalRateLimitErrorWhenWindowFull(t *testing.T) {
	var received atomic.Int32
	cleanupSMTP := installInMemorySMTPFixture(t, "smtp.example.test:25", &received)
	defer cleanupSMTP()

	m := NewNotificationManagerWithDeferredQueue("", t.TempDir())
	defer m.Stop()
	cfg := EmailConfig{
		Enabled:   true,
		SMTPHost:  "smtp.example.test",
		SMTPPort:  25,
		From:      "pulse@example.test",
		To:        []string{"ops@example.test"},
		RateLimit: 1,
	}
	require.NoError(t, m.SetEmailConfig(cfg))

	alert := quietReplayAlert("direct-email-limit", alerts.AlertLevelWarning, time.Now().Add(-time.Minute))
	job := notificationDeliveryJob{
		Type:        "email",
		Event:       eventAlert,
		Alerts:      []*alerts.Alert{alert},
		EmailConfig: &cfg,
	}
	require.NoError(t, m.deliverNotificationJob(job))
	require.Equal(t, int32(1), received.Load())

	err := m.deliverNotificationJob(job)
	require.Error(t, err)
	var hold *webhookRateHold
	require.False(t, errors.As(err, &hold), "direct email sends have no queue row to hold")
	require.Equal(t, NotificationFailureRateLimited, ClassifyNotificationFailureError(err))
	retryAfter, ok := RetryAfterFromError(err)
	require.True(t, ok)
	require.Greater(t, retryAfter, time.Duration(0))
	require.Equal(t, int32(1), received.Load(), "rate-limited direct email must not dial SMTP")
}

func TestPushoverDirectRetryInterval(t *testing.T) {
	for _, tc := range []struct {
		name, service, hint string
		want                time.Duration
	}{
		{"server error", "pushover", "", 5 * time.Second},
		{"short hint", "pushover", "1", 5 * time.Second},
		{"long hint", "pushover", "9", 9 * time.Second},
		{"other service", "generic", "1", time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var times []time.Time
				n := responseFixtureManager(t, func(*http.Request) (*http.Response, error) {
					times = append(times, time.Now())
					resp := &http.Response{StatusCode: 200, Header: make(http.Header), Body: http.NoBody}
					if len(times) == 1 {
						resp.StatusCode = 503
						resp.Header.Set("Retry-After", tc.hint)
					}
					return resp, nil
				})
				hook := WebhookConfig{URL: "http://127.0.0.1/fixture", Service: tc.service}
				err := n.sendWebhookWithRetry(EnhancedWebhookConfig{WebhookConfig: hook, RetryCount: 1}, []byte(`{}`), "cpu:alert")
				require.NoError(t, err)
				require.Len(t, times, 2)
				require.Equal(t, tc.want, times[1].Sub(times[0]))
			})
		})
	}
}

func TestPushoverQueueRetryInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q, err := NewNotificationQueue(t.TempDir())
		require.NoError(t, err)
		defer func() { require.NoError(t, q.Stop()) }()
		time.Sleep(300 * time.Millisecond)
		start := time.Now()
		for _, name := range []string{"early", "longer", "other"} {
			service := "pushover"
			if name == "other" {
				service = "generic"
			}
			hook := &WebhookConfig{ID: name, Enabled: true, Service: service, URL: "http://127.0.0.1/" + name}
			cfg, err := configJSONForNotificationDeliveryJob(notificationDeliveryJob{Type: "webhook", WebhookConfig: hook})
			require.NoError(t, err)
			require.NoError(t, q.Enqueue(&QueuedNotification{
				ID: name, Type: "webhook", Config: cfg, MaxAttempts: 3,
				Alerts: []*alerts.Alert{quietReplayAlert(name, alerts.AlertLevelWarning, start)},
			}))
		}
		q.SetProcessor(func(row *QueuedNotification) error {
			if row.ID == "longer" {
				return FailfWithClassAndRetryAfter(NotificationFailureServerError, 9*time.Second, "HTTP 503")
			}
			return FailfWithClass(NotificationFailureConnectivity, "no reply")
		})
		synctest.Wait()
		for name, delay := range map[string]time.Duration{"other": 2 * time.Second, "longer": 9 * time.Second, "early": 5 * time.Second} {
			row := loadQuietReplay(t, q, name)
			require.Equal(t, QueueStatusPending, row.Status)
			require.Equal(t, 1, row.Attempts)
			require.NotNil(t, row.NextRetryAt)
			require.Equal(t, queueDeadline(start.Add(delay)).Unix(), row.NextRetryAt.Unix(), name)
		}
	})
}

func TestPushoverInterruptedRetryInterval(t *testing.T) {
	for _, kind := range []string{"webhook", "webhook_resolved"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dir := t.TempDir()
				q, err := NewNotificationQueue(dir)
				require.NoError(t, err)
				defer func() { require.NoError(t, q.Stop()) }()
				cfg := []byte(`{"id":"ops","service":"pushover","url":"http://127.0.0.1/send","enabled":true}`)
				add := func(name string) {
					t.Helper()
					require.NoError(t, q.Enqueue(&QueuedNotification{
						ID: name, Type: kind, Config: cfg, MaxAttempts: 3,
						Alerts: []*alerts.Alert{quietReplayAlert(name, alerts.AlertLevelCritical, time.Now().Add(-time.Minute))},
					}))
				}
				add("interrupted")
				time.Sleep(600 * time.Millisecond)
				sent := time.Now()
				claimed, err := q.claimPendingForDelivery(loadQuietReplay(t, q, "interrupted"))
				require.NoError(t, err)
				require.True(t, claimed)
				require.NoError(t, q.Stop())

				q, err = NewNotificationQueue(dir)
				require.NoError(t, err)
				add("fresh")
				ready, err := q.GetPending(10)
				require.NoError(t, err)
				require.Len(t, ready, 1, "only the new message may go immediately")
				require.Equal(t, "fresh", ready[0].ID)
				retry := loadQuietReplay(t, q, "interrupted")
				require.Equal(t, QueueStatusPending, retry.Status)
				require.Equal(t, 1, retry.Attempts)
				require.NotNil(t, retry.NextRetryAt)
				require.Equal(t, queueDeadline(sent.Add(5*time.Second)).Unix(), retry.NextRetryAt.Unix())
				time.Sleep(time.Until(*retry.NextRetryAt))
				ready, err = q.GetPending(10)
				require.NoError(t, err)
				require.Len(t, ready, 2)
			})
		})
	}
}
