package notifications

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationaltrust"
	"github.com/stretchr/testify/require"
)

func isolationLinkedAlert(id, message string, start time.Time) *alerts.Alert {
	return &alerts.Alert{
		ID:           id,
		Type:         "cpu",
		Level:        alerts.AlertLevelWarning,
		ResourceID:   "vm:" + id,
		ResourceName: "host-" + id,
		Node:         "pve1",
		Message:      message,
		Value:        91.5,
		Threshold:    80,
		StartTime:    start,
		LastSeen:     start,
		OperationalRecord: &operationaltrust.OperationalRecord{
			ID: "record-" + id,
		},
		LatestTransition: &operationaltrust.LifecycleTransition{
			ID:       "transition-" + id,
			To:       operationaltrust.OperationalOpen,
			CauseKey: "cpu-high",
			At:       start,
		},
	}
}

func awaitQueueIdle(t *testing.T, q *NotificationQueue) {
	t.Helper()
	require.Eventually(t, func() bool {
		stats, err := q.GetQueueStats()
		return err == nil &&
			stats[string(QueueStatusPending)] == 0 &&
			stats[string(QueueStatusSending)] == 0 &&
			continuityQueueIdle(q)
	}, 30*time.Second, 5*time.Millisecond, "notification queue did not reach idle state")
}

func TestIsolationLeavesRoomForANewWebhook(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		requests := make(chan string, 10)
		endpoint := newResolvedContractServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Alerts []*alerts.Alert `json:"alerts"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Alerts) == 0 {
				t.Errorf("invalid webhook: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if len(body.Alerts) > 1 || body.Alerts[0].ID == "refused" {
				requests <- "rejected"
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			requests <- body.Alerts[0].ID
			w.WriteHeader(http.StatusOK)
		}))
		defer endpoint.Close()
		m := NewNotificationManagerWithDeferredQueue("", t.TempDir())
		defer m.Stop()
		m.webhookClient = endpoint.Client()
		require.NoError(t, m.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
		m.AddWebhook(WebhookConfig{ID: "ops", Name: "Ops", Service: "generic", URL: endpoint.URL, Enabled: true})
		m.SetGroupingConfig(true, 60, false, false)
		for range WebhookRateLimitMax - 2 {
			require.True(t, m.checkWebhookRateLimit(endpoint.URL))
		}
		m.SendAlert(isolationLinkedAlert("refused", "bad", start))
		m.SendAlert(isolationLinkedAlert("sibling", "good", start))
		m.sendGroupedAlerts()
		require.NoError(t, m.StartQueueProcessing())
		time.Sleep(8 * time.Second)
		require.Len(t, requests, 1, "split retries used the slot for new alerts")
		require.Equal(t, "rejected", <-requests)
		held := 0
		for _, row := range quietReplayRows(t, m.queue) {
			if row.Status == QueueStatusPending {
				held++
				require.Zero(t, row.Attempts)
				require.Nil(t, row.LastAttempt)
				require.NotNil(t, row.NextRetryAt)
				require.True(t, row.NextRetryAt.After(start.Add(WebhookRateLimitWindow)))
			}
		}
		require.Equal(t, 2, held)
		m.SendAlert(isolationLinkedAlert("fresh", "new problem", time.Now()))
		m.sendGroupedAlerts()
		time.Sleep(8 * time.Second)
		require.Len(t, requests, 1)
		require.Equal(t, "fresh", <-requests)
		require.False(t, m.checkWebhookRateLimit(endpoint.URL), "the ordinary per-URL limit still applies")
		time.Sleep(WebhookRateLimitWindow)
		require.Len(t, requests, 2)
		require.ElementsMatch(t, []string{"sibling", "rejected"}, []string{<-requests, <-requests})
		dlq, err := m.queue.GetDLQ(10)
		require.NoError(t, err)
		require.Len(t, dlq, 1)
		require.Equal(t, "refused", dlq[0].Alerts[0].ID)
		require.Equal(t, 1, dlq[0].Attempts)
	})
}

func TestWebhookIsolationRateHoldIncludesRecoveries(t *testing.T) {
	for _, service := range []string{"generic", "ntfy"} {
		t.Run(service, func(t *testing.T) {
			var requests atomic.Int32
			server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				w.WriteHeader(http.StatusOK)
			}))
			defer server.Close()
			m := NewNotificationManagerWithDeferredQueue("", t.TempDir())
			defer m.Stop()
			require.NoError(t, m.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
			for range WebhookRateLimitMax - 1 {
				require.True(t, m.checkWebhookRateLimit(server.URL))
			}
			job := notificationDeliveryJob{
				Type:          "webhook",
				Event:         eventResolved,
				QueueID:       "original" + groupIsolationIDMarker + "child",
				WebhookConfig: &WebhookConfig{Service: service, URL: server.URL, Enabled: true},
				ResolvedAt:    time.Now(),
				Alerts:        []*alerts.Alert{isolationLinkedAlert("one", "recovered", time.Now().Add(-time.Minute))},
			}
			var hold *webhookRateHold
			require.ErrorAs(t, m.deliverNotificationJob(job), &hold)
			require.True(t, hold.retryAt.After(time.Now()))
			require.Zero(t, requests.Load())
			job.QueueID = "other-recovery"
			require.NoError(t, m.deliverNotificationJob(job))
			require.Equal(t, int32(1), requests.Load())
		})
	}
}

func TestGroupedWebhookPayloadRejectionIsolatesToxicAlertAndDeliversHealthySiblings(t *testing.T) {
	t.Parallel()
	for _, status := range []int{
		http.StatusBadRequest,
		http.StatusRequestEntityTooLarge,
		http.StatusUnprocessableEntity,
	} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()
			var rejectToxic atomic.Bool
			rejectToxic.Store(true)

			var mu sync.Mutex
			var deliveredIDs []string
			var attempts int

			server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Alerts []*alerts.Alert `json:"alerts"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				mu.Lock()
				attempts++
				hasToxic := false
				batchIDs := make([]string, 0, len(body.Alerts))
				for _, a := range body.Alerts {
					if a == nil {
						continue
					}
					batchIDs = append(batchIDs, a.ID)
					if a.ID == "alert-toxic" {
						hasToxic = true
					}
				}
				if hasToxic && rejectToxic.Load() {
					mu.Unlock()
					w.WriteHeader(status)
					return
				}
				deliveredIDs = append(deliveredIDs, batchIDs...)
				mu.Unlock()
				w.WriteHeader(http.StatusOK)
			}))
			t.Cleanup(server.Close)

			dir := t.TempDir()
			m := NewNotificationManagerWithDeferredQueue("https://pulse.example.test", dir)
			t.Cleanup(m.Stop)
			require.NoError(t, m.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
			hook := WebhookConfig{
				ID:      "ops-generic",
				Name:    "Ops Generic",
				Service: "generic",
				Enabled: true,
				URL:     server.URL + "/hook",
			}
			m.AddWebhook(hook)
			m.SetGroupingConfig(true, 60, false, false)

			start := time.Now().UTC().Add(-2 * time.Minute).Truncate(time.Second)
			batch := []*alerts.Alert{
				isolationLinkedAlert("alert-1", "healthy one", start),
				isolationLinkedAlert("alert-2", "healthy two", start),
				isolationLinkedAlert("alert-toxic", "triggers provider rejection", start),
				isolationLinkedAlert("alert-3", "healthy three", start),
			}
			for _, a := range batch {
				m.SendAlert(a)
			}
			m.sendGroupedAlerts()

			require.NoError(t, m.StartQueueProcessing())
			awaitQueueIdle(t, m.queue)

			mu.Lock()
			gotDelivered := append([]string(nil), deliveredIDs...)
			gotAttempts := attempts
			mu.Unlock()

			slices.Sort(gotDelivered)
			require.Equal(t, []string{"alert-1", "alert-2", "alert-3"}, gotDelivered, "all healthy sibling alerts must deliver")
			require.Equal(t, 5, gotAttempts, "binary bisection: [1,2,toxic,3]->4xx, [1,2]->200, [toxic,3]->4xx, [toxic]->4xx, [3]->200")

			// Verify per-member receipts: healthy siblings have receipts; toxic alert does not.
			destKey := notificationDeliveryDestinationKey(notificationDeliveryJob{Type: "webhook", WebhookConfig: &hook})
			for _, a := range batch {
				found, err := m.queue.HasDeliveryReceipt(a.ID, a.StartTime, destKey)
				require.NoError(t, err)
				require.Equal(t, a.ID != "alert-toxic", found, "receipt presence mismatch for %s", a.ID)
			}

			// Reopen persistent queue to verify durability of DLQ, links, health, and telemetry.
			m.Stop()
			reopened := NewNotificationManagerWithDeferredQueue("https://pulse.example.test", dir)
			t.Cleanup(reopened.Stop)
			require.NoError(t, reopened.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
			reopened.AddWebhook(hook)

			dlq, err := reopened.queue.GetDLQ(20)
			require.NoError(t, err)
			require.Len(t, dlq, 1, "only the rejected alert must enter DLQ")
			require.Equal(t, "webhook-isolated", dlq[0].Method)
			require.Equal(t, []string{"alert-toxic"}, alertIdentifiersFromAlerts(dlq[0].Alerts))
			require.Len(t, dlq[0].Links, 1)
			require.Equal(t, dlq[0].ID, dlq[0].Links[0].NotificationID)
			require.Equal(t, "record-alert-toxic", dlq[0].Links[0].OperationalRecordID)
			require.Equal(t, operationaltrust.NotificationDeadLetter, dlq[0].Links[0].DeliveryState)

			// Verify delivered child rows carry delivered operational links for only their members.
			allRows := quietReplayRows(t, reopened.queue)
			deliveredLinkRecords := make(map[string]string)
			for _, row := range allRows {
				if row.Status == QueueStatusSent {
					require.Equal(t, "webhook-isolated", row.Method)
					require.Len(t, row.Links, len(row.Alerts))
					for _, link := range row.Links {
						require.Equal(t, row.ID, link.NotificationID)
						require.Equal(t, operationaltrust.NotificationDelivered, link.DeliveryState)
						deliveredLinkRecords[link.OperationalRecordID] = row.ID
					}
				}
			}
			require.Contains(t, deliveredLinkRecords, "record-alert-1")
			require.Contains(t, deliveredLinkRecords, "record-alert-2")
			require.Contains(t, deliveredLinkRecords, "record-alert-3")
			require.NotContains(t, deliveredLinkRecords, "record-alert-toxic")

			health := reopened.DeliveryHealth()
			require.False(t, health.Healthy)
			require.Equal(t, 1, health.DeadLetter)

			stats, err := reopened.queue.GetTelemetryStats(time.Now().Add(-time.Hour))
			require.NoError(t, err)
			require.Equal(t, 1, stats.Failures, "only the dead-lettered singleton counts as a terminal failure")
			require.Equal(t, 1, stats.FailureClasses.Rejected)

			// Operator retry must replay only the isolated DLQ singleton, never duplicating healthy siblings.
			rejectToxic.Store(false)
			retried, err := reopened.queue.RetryTerminalFailures()
			require.NoError(t, err)
			require.Equal(t, 1, retried)
			require.NoError(t, reopened.StartQueueProcessing())
			awaitQueueIdle(t, reopened.queue)

			mu.Lock()
			finalDelivered := append([]string(nil), deliveredIDs...)
			mu.Unlock()
			slices.Sort(finalDelivered)
			require.Equal(t, []string{"alert-1", "alert-2", "alert-3", "alert-toxic"}, finalDelivered, "operator retry must deliver only the isolated alert once")
			require.True(t, reopened.DeliveryHealth().Healthy)
		})
	}
}

func TestGroupedWebhookPayloadRejectionSplitsOversizedPayloadWithZeroDLQ(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var delivered []string
	var attempts int

	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Alerts []*alerts.Alert `json:"alerts"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		mu.Lock()
		attempts++
		if len(body.Alerts) > 4 {
			mu.Unlock()
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		for _, a := range body.Alerts {
			delivered = append(delivered, a.ID)
		}
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	m := NewNotificationManagerWithDeferredQueue("https://pulse.example.test", t.TempDir())
	t.Cleanup(m.Stop)
	require.NoError(t, m.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
	hook := WebhookConfig{ID: "size-capped", Name: "Size Capped", Service: "generic", Enabled: true, URL: server.URL}
	m.AddWebhook(hook)
	m.SetGroupingConfig(true, 60, false, false)

	start := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
	var expected []string
	for i := 0; i < 8; i++ {
		id := fmt.Sprintf("oversized-%d", i)
		expected = append(expected, id)
		m.SendAlert(isolationLinkedAlert(id, "alert payload", start))
	}
	m.sendGroupedAlerts()

	require.NoError(t, m.StartQueueProcessing())
	awaitQueueIdle(t, m.queue)

	mu.Lock()
	gotDelivered := append([]string(nil), delivered...)
	gotAttempts := attempts
	mu.Unlock()

	slices.Sort(gotDelivered)
	require.Equal(t, expected, gotDelivered)
	require.Equal(t, 3, gotAttempts, "one rejected 8-alert batch splits into two accepted 4-alert halves")

	dlq, err := m.queue.GetDLQ(10)
	require.NoError(t, err)
	require.Empty(t, dlq)
	require.True(t, m.DeliveryHealth().Healthy)

	stats, err := m.queue.GetTelemetryStats(time.Now().Add(-time.Hour))
	require.NoError(t, err)
	require.Zero(t, stats.Failures)
	require.Equal(t, 2, stats.Deliveries)
}

func TestGroupedResolvedWebhookPayloadRejectionIsolatesWithoutRejoiningResolvedGroup(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var deliveredResolved []string
	var rejectToxic atomic.Bool
	rejectToxic.Store(true)

	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Event  string          `json:"event"`
			Alerts []*alerts.Alert `json:"alerts"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		if body.Event == "resolved" {
			mu.Lock()
			for _, a := range body.Alerts {
				if a != nil && a.ID == "rec-toxic" && rejectToxic.Load() {
					mu.Unlock()
					w.WriteHeader(http.StatusBadRequest)
					return
				}
			}
			for _, a := range body.Alerts {
				if a != nil {
					deliveredResolved = append(deliveredResolved, a.ID)
				}
			}
			mu.Unlock()
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	m := NewNotificationManagerWithDeferredQueue("https://pulse.example.test", t.TempDir())
	t.Cleanup(m.Stop)
	require.NoError(t, m.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
	hook := WebhookConfig{ID: "ops-rec", Name: "Ops Rec", Service: "generic", Enabled: true, URL: server.URL}
	m.AddWebhook(hook)
	m.SetGroupingConfig(true, 60, false, false)

	start := time.Now().UTC().Add(-2 * time.Minute).Truncate(time.Second)
	batch := []*alerts.Alert{
		isolationLinkedAlert("rec-1", "healthy rec 1", start),
		isolationLinkedAlert("rec-toxic", "toxic rec", start),
		isolationLinkedAlert("rec-2", "healthy rec 2", start),
		isolationLinkedAlert("rec-3", "healthy rec 3", start),
	}
	for _, a := range batch {
		m.SendAlert(a)
	}
	m.sendGroupedAlerts()
	require.NoError(t, m.StartQueueProcessing())
	awaitQueueIdle(t, m.queue)

	resolvedAt := time.Now().UTC()
	for _, a := range batch {
		m.SendResolvedAlert(&alerts.ResolvedAlert{Alert: a.Clone(), ResolvedTime: resolvedAt})
	}

	// Make the resolved-group row immediately due and wait for the queue worker to drain it.
	_, err := m.queue.db.Exec(`UPDATE notification_queue SET next_retry_at = 0 WHERE type = 'webhook_resolved' AND status = 'pending'`)
	require.NoError(t, err)
	select {
	case m.queue.notifyChan <- struct{}{}:
	default:
	}
	awaitQueueIdle(t, m.queue)

	mu.Lock()
	gotResolved := append([]string(nil), deliveredResolved...)
	mu.Unlock()
	slices.Sort(gotResolved)
	require.Equal(t, []string{"rec-1", "rec-2", "rec-3"}, gotResolved)

	destKey := notificationDeliveryDestinationKey(notificationDeliveryJob{Type: "webhook", WebhookConfig: &hook})
	for _, a := range batch {
		found, err := m.queue.HasDeliveryReceipt(a.ID, a.StartTime, destKey)
		require.NoError(t, err)
		require.Equal(t, a.ID == "rec-toxic", found, "only accepted recoveries consume firing receipts (%s)", a.ID)
	}

	// Every isolated recovery child must carry webhook-isolated (not resolved-group),
	// preventing later recoveries from merging into split children.
	dlq, err := m.queue.GetDLQ(10)
	require.NoError(t, err)
	require.Len(t, dlq, 1)
	require.Equal(t, []string{"rec-toxic"}, alertIdentifiersFromAlerts(dlq[0].Alerts))
	require.Equal(t, "webhook-isolated", dlq[0].Method)
	for _, row := range quietReplayRows(t, m.queue) {
		if row.Type == "webhook_resolved" && row.Status == QueueStatusSent {
			require.Equal(t, "webhook-isolated", row.Method)
		}
	}
}

func TestGroupedWebhookNonPayload4xxDeadLettersWithoutSplitting(t *testing.T) {
	t.Parallel()
	for _, status := range []int{
		http.StatusUnauthorized,
		http.StatusNotFound,
		http.StatusMethodNotAllowed,
		http.StatusGone,
	} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()
			var hits atomic.Int32
			server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				w.WriteHeader(status)
			}))
			t.Cleanup(server.Close)

			m := NewNotificationManagerWithDeferredQueue("https://pulse.example.test", t.TempDir())
			t.Cleanup(m.Stop)
			require.NoError(t, m.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
			m.AddWebhook(WebhookConfig{ID: "bad-url", Name: "Bad URL", Service: "generic", Enabled: true, URL: server.URL})
			m.SetGroupingConfig(true, 60, false, false)

			start := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
			for i := 0; i < 4; i++ {
				m.SendAlert(isolationLinkedAlert(fmt.Sprintf("np-%d", i), "msg", start))
			}
			m.sendGroupedAlerts()

			require.NoError(t, m.StartQueueProcessing())
			awaitQueueIdle(t, m.queue)

			require.Equal(t, int32(1), hits.Load(), "endpoint/auth 4xx must never fan out split requests")
			rows := quietReplayRows(t, m.queue)
			require.Len(t, rows, 1)
			require.Equal(t, QueueStatusDLQ, rows[0].Status)
			require.Len(t, rows[0].Alerts, 4)
			require.False(t, m.DeliveryHealth().Healthy)
		})
	}
}

func TestGroupedWebhookGlobalPayloadRejectionRespectsSplitCap(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	var m *NotificationManager
	var serverURL string
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		// Clear the local per-minute webhook limiter between synthetic 400
		// probes so this test directly proves the durable per-root split cap
		// without waiting through a 60-second rate window.
		if m != nil {
			m.webhookRateMu.Lock()
			delete(m.webhookRateLimits, serverURL)
			m.webhookRateMu.Unlock()
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(server.Close)
	serverURL = server.URL

	m = NewNotificationManagerWithDeferredQueue("https://pulse.example.test", t.TempDir())
	t.Cleanup(m.Stop)
	require.NoError(t, m.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
	m.AddWebhook(WebhookConfig{ID: "broken-endpoint", Name: "Broken Endpoint", Service: "generic", Enabled: true, URL: server.URL})
	m.SetGroupingConfig(true, 60, false, false)

	start := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
	for i := 0; i < 32; i++ {
		m.SendAlert(isolationLinkedAlert(fmt.Sprintf("cap-%02d", i), "msg", start))
	}
	m.sendGroupedAlerts()

	require.NoError(t, m.StartQueueProcessing())
	awaitQueueIdle(t, m.queue)

	// Root (1) + at most maxGroupIsolationChildren (16) = 17 requests total,
	// far below the unbounded 63 requests a 32-alert binary tree would send.
	require.Equal(t, int32(1+maxGroupIsolationChildren), hits.Load())

	dlq, err := m.queue.GetDLQ(50)
	require.NoError(t, err)
	require.NotEmpty(t, dlq)
	dlqAlertCount := 0
	for _, row := range dlq {
		dlqAlertCount += len(row.Alerts)
	}
	require.Equal(t, 32, dlqAlertCount, "every unaccepted alert must remain retained in DLQ when split cap stops fan-out")
	require.False(t, m.DeliveryHealth().Healthy)
}

func TestDirectDispatchGroupedWebhookPayloadRejectionIsolatesHealthySiblings(t *testing.T) {
	t.Parallel()
	t.Run("isolates HTTP 400 toxic alert", func(t *testing.T) {
		t.Parallel()
		var mu sync.Mutex
		var delivered []string
		var hits int

		server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Alerts []*alerts.Alert `json:"alerts"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			mu.Lock()
			hits++
			for _, a := range body.Alerts {
				if a != nil && a.ID == "direct-toxic" {
					mu.Unlock()
					w.WriteHeader(http.StatusBadRequest)
					return
				}
			}
			for _, a := range body.Alerts {
				if a != nil {
					delivered = append(delivered, a.ID)
				}
			}
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(server.Close)

		m := NewNotificationManager("https://pulse.example.test")
		t.Cleanup(m.Stop)
		require.NoError(t, m.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
		hook := WebhookConfig{ID: "direct-hook", Name: "Direct Hook", Service: "generic", Enabled: true, URL: server.URL}
		m.AddWebhook(hook)
		start := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
		batch := []*alerts.Alert{
			isolationLinkedAlert("direct-1", "ok 1", start),
			isolationLinkedAlert("direct-toxic", "bad", start),
			isolationLinkedAlert("direct-2", "ok 2", start),
			isolationLinkedAlert("direct-3", "ok 3", start),
		}

		job := m.bindDeliveryEpochs([]notificationDeliveryJob{{
			Type:          "webhook",
			Event:         eventAlert,
			Alerts:        batch,
			WebhookConfig: &hook,
		}})[0]
		m.dispatchNotificationJobAsync(job, "direct send failed")
		m.Stop()

		mu.Lock()
		gotDelivered := append([]string(nil), delivered...)
		gotHits := hits
		mu.Unlock()
		slices.Sort(gotDelivered)
		require.Equal(t, []string{"direct-1", "direct-2", "direct-3"}, gotDelivered)
		require.Equal(t, 5, gotHits)
	})

	t.Run("does not split HTTP 404 endpoint error", func(t *testing.T) {
		t.Parallel()
		var hits atomic.Int32
		server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusNotFound)
		}))
		t.Cleanup(server.Close)

		m := NewNotificationManager("https://pulse.example.test")
		t.Cleanup(m.Stop)
		require.NoError(t, m.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
		hook := WebhookConfig{ID: "direct-404", Name: "Direct 404", Service: "generic", Enabled: true, URL: server.URL}
		m.AddWebhook(hook)
		start := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
		batch := []*alerts.Alert{
			isolationLinkedAlert("direct-404-1", "ok 1", start),
			isolationLinkedAlert("direct-404-2", "ok 2", start),
		}

		job := m.bindDeliveryEpochs([]notificationDeliveryJob{{
			Type:          "webhook",
			Event:         eventAlert,
			Alerts:        batch,
			WebhookConfig: &hook,
		}})[0]
		m.dispatchNotificationJobAsync(job, "direct send failed")
		m.Stop()

		require.Equal(t, int32(1), hits.Load())
	})
}

func TestGroupedEmailDoesNotSplitOnAnHTTPError(t *testing.T) {
	t.Parallel()
	q, err := NewNotificationQueue(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { _ = q.Stop() })

	// Install before enqueueing: Enqueue wakes the worker, which delivers the
	// row itself. Processing it here as well would race the worker's claim.
	var calls atomic.Int32
	q.installProcessor(func(n *QueuedNotification) error {
		calls.Add(1)
		return FailfWithClassAndHTTPStatus(NotificationFailureRejected, http.StatusBadRequest, 0, "rejected")
	})

	start := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
	row := &QueuedNotification{
		ID:          "email-grouped-400",
		Type:        "email",
		Status:      QueueStatusPending,
		Config:      []byte(`{"enabled":true}`),
		MaxAttempts: 3,
		Alerts: []*alerts.Alert{
			isolationLinkedAlert("em-1", "a", start),
			isolationLinkedAlert("em-2", "b", start),
		},
	}
	require.NoError(t, q.Enqueue(row))

	deadline := time.Now().Add(10 * time.Second)
	for loadQuietReplay(t, q, row.ID).Status != QueueStatusDLQ && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	require.Equal(t, QueueStatusDLQ, loadQuietReplay(t, q, row.ID).Status)

	require.Equal(t, int32(1), calls.Load())
	require.Len(t, quietReplayRows(t, q), 1)
}
