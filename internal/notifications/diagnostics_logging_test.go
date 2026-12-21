package notifications

import (
	"bytes"
	"encoding/json"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

type blockingNotificationLogSink struct {
	mu      sync.Mutex
	match   string
	entered chan struct{}
	release chan struct{}
	blocked atomic.Bool
	count   atomic.Int32
}

func newBlockingNotificationLogSink(t *testing.T, match string) *blockingNotificationLogSink {
	t.Helper()
	sink := &blockingNotificationLogSink{
		match:   match,
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	origLogger := log.Logger
	origLevel := zerolog.GlobalLevel()
	zerolog.SetGlobalLevel(zerolog.DebugLevel)
	log.Logger = zerolog.New(sink).Level(zerolog.DebugLevel)
	t.Cleanup(func() {
		sink.unblock()
		log.Logger = origLogger
		zerolog.SetGlobalLevel(origLevel)
	})
	return sink
}

func (s *blockingNotificationLogSink) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte(s.match)) {
		s.count.Add(1)
		if s.blocked.CompareAndSwap(false, true) {
			close(s.entered)
			<-s.release
		}
	}
	return len(p), nil
}

func (s *blockingNotificationLogSink) unblock() {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.release:
	default:
		close(s.release)
	}
}

func testQueuedWebhookNotification(id, alertID string, start time.Time) *QueuedNotification {
	cfg, _ := json.Marshal(WebhookConfig{
		ID:      "wh-1",
		Name:    "Primary",
		URL:     "https://hooks.example.com/alert",
		Enabled: true,
	})
	return &QueuedNotification{
		ID:            id,
		Type:          "webhook",
		Method:        "POST",
		DestinationID: "wh-1",
		Alerts: []*alerts.Alert{
			{
				ID:           alertID,
				ResourceID:   "res-1",
				ResourceName: "node-1",
				Type:         "cpu",
				Level:        alerts.AlertLevelCritical,
				StartTime:    start,
			},
		},
		Config:      cfg,
		MaxAttempts: 3,
	}
}

func stopNotificationQueue(t *testing.T, q *NotificationQueue) {
	t.Helper()
	if err := q.Stop(); err != nil {
		t.Errorf("NotificationQueue.Stop: %v", err)
	}
}

func TestNotificationQueueEnqueueReleasesLockBeforeDiagnostic(t *testing.T) {
	for _, mode := range []string{"enqueue", "resolved_group"} {
		t.Run(mode, func(t *testing.T) {
			q, err := NewNotificationQueue(t.TempDir())
			if err != nil {
				t.Fatalf("NewNotificationQueue: %v", err)
			}
			defer stopNotificationQueue(t, q)

			var processed chan string
			if mode == "enqueue" {
				processed = make(chan string, 2)
				q.installProcessor(func(n *QueuedNotification) error {
					select {
					case processed <- n.ID:
					default:
					}
					return nil
				})
			}

			sink := newBlockingNotificationLogSink(t, `"message":"notification enqueued"`)
			defer sink.unblock()
			start := time.Now().UTC().Truncate(time.Second)
			first := testQueuedWebhookNotification("notif-1", "alert-1", start)
			if mode == "resolved_group" {
				first.Type = "webhook_resolved"
			}

			done := make(chan error, 1)
			go func() {
				if mode == "resolved_group" {
					done <- q.enqueueResolvedGroup(first, 30*time.Second)
					return
				}
				done <- q.Enqueue(first)
			}()

			select {
			case <-sink.entered:
			case err := <-done:
				t.Fatalf("enqueue finished before reaching diagnostic: %v", err)
			case <-time.After(3 * time.Second):
				t.Fatal("enqueue did not reach diagnostic log write")
			}

			if processed != nil {
				// Verify processor wakeup and queue delivery proceed before diagnostic log write.
				select {
				case gotID := <-processed:
					if gotID != "notif-1" {
						t.Fatalf("processed notification = %q, want notif-1", gotID)
					}
				case <-time.After(2 * time.Second):
					t.Fatal("queue processor did not dispatch notification before enqueue diagnostic")
				}
			}

			// Verify queue mutex is already released for concurrent writers and stats readers.
			secondDone := make(chan error, 1)
			go func() {
				secondDone <- q.Enqueue(testQueuedWebhookNotification("notif-2", "alert-2", start))
			}()
			select {
			case err := <-secondDone:
				if err != nil {
					t.Fatalf("second enqueue failed while first diagnostic blocked: %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("second enqueue blocked behind first enqueue diagnostic")
			}

			statsDone := make(chan error, 1)
			go func() {
				_, statsErr := q.GetQueueStats()
				statsDone <- statsErr
			}()
			select {
			case err := <-statsDone:
				if err != nil {
					t.Fatalf("GetQueueStats failed while diagnostic blocked: %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("GetQueueStats blocked behind enqueue diagnostic")
			}

			sink.unblock()
			if err := <-done; err != nil {
				t.Fatalf("first enqueue returned error: %v", err)
			}
			if got := sink.count.Load(); got != 2 {
				t.Fatalf("enqueue diagnostic count = %d, want 2", got)
			}
		})
	}
}

func TestNotificationQueuePerformCleanupReleasesLockBeforeDiagnostic(t *testing.T) {
	q, err := NewNotificationQueue(t.TempDir())
	if err != nil {
		t.Fatalf("NewNotificationQueue: %v", err)
	}
	defer stopNotificationQueue(t, q)

	oldCompleted := time.Now().Add(-10 * 24 * time.Hour).Unix()
	if _, err := q.db.Exec(`
		INSERT INTO notification_queue (id, type, method, status, alerts, operational_links, config, attempts, max_attempts, created_at, completed_at)
		VALUES ('old-sent-1', 'webhook', 'POST', 'sent', '[]', '[]', '{}', 1, 3, ?, ?)
	`, oldCompleted, oldCompleted); err != nil {
		t.Fatalf("seed old notification: %v", err)
	}

	sink := newBlockingNotificationLogSink(t, `"message":"Cleaned up old completed notifications"`)
	defer sink.unblock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		q.performCleanup()
	}()

	select {
	case <-sink.entered:
	case <-done:
		t.Fatal("performCleanup returned before reaching info diagnostic")
	case <-time.After(3 * time.Second):
		t.Fatal("performCleanup did not reach info diagnostic")
	}

	enqueueDone := make(chan error, 1)
	go func() {
		enqueueDone <- q.Enqueue(testQueuedWebhookNotification("live-1", "alert-live", time.Now().UTC()))
	}()
	select {
	case err := <-enqueueDone:
		if err != nil {
			t.Fatalf("Enqueue failed while performCleanup diagnostic blocked: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Enqueue blocked behind performCleanup diagnostic")
	}

	statsDone := make(chan error, 1)
	go func() {
		_, statsErr := q.GetQueueStats()
		statsDone <- statsErr
	}()
	select {
	case err := <-statsDone:
		if err != nil {
			t.Fatalf("GetQueueStats failed while performCleanup diagnostic blocked: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("GetQueueStats blocked behind performCleanup diagnostic")
	}

	sink.unblock()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("performCleanup did not finish after unblocking sink")
	}
}

func TestNotificationQueueCancelOccurrenceReleasesLockAndGatesBeforeDiagnostic(t *testing.T) {
	q, err := NewNotificationQueue(t.TempDir())
	if err != nil {
		t.Fatalf("NewNotificationQueue: %v", err)
	}
	defer stopNotificationQueue(t, q)

	start := time.Now().UTC().Truncate(time.Second)
	if err := q.Enqueue(testQueuedWebhookNotification("cancel-1", "alert-cancel", start)); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}

	sink := newBlockingNotificationLogSink(t, `"message":"suppressed resolved alerts in queued notifications"`)
	defer sink.unblock()
	done := make(chan error, 1)
	go func() {
		_, cancelErr := q.cancelOccurrenceNotificationsGuarded(
			[]string{"alert-cancel"},
			func(a *alerts.Alert) bool { return a != nil && a.ID == "alert-cancel" },
			eventAlert,
			nil,
		)
		done <- cancelErr
	}()

	select {
	case <-sink.entered:
	case err := <-done:
		t.Fatalf("cancel finished before reaching diagnostic: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("cancel did not reach diagnostic log write")
	}

	// Both the queue mutex and the alert delivery gate must already be released.
	gateDone := make(chan struct{})
	go func() {
		release := q.acquireAlertDeliveryGates([]string{"alert-cancel"}, true)
		release()
		close(gateDone)
	}()
	select {
	case <-gateDone:
	case <-time.After(2 * time.Second):
		t.Fatal("alert delivery gate stayed locked behind cancel diagnostic")
	}

	enqueueDone := make(chan error, 1)
	go func() {
		enqueueDone <- q.Enqueue(testQueuedWebhookNotification("after-cancel", "alert-after", start))
	}()
	select {
	case err := <-enqueueDone:
		if err != nil {
			t.Fatalf("Enqueue failed while cancel diagnostic blocked: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Enqueue blocked behind cancel diagnostic")
	}

	sink.unblock()
	if err := <-done; err != nil {
		t.Fatalf("cancel returned error: %v", err)
	}
}

func TestNotificationQueueCancelByTypesReleasesLockBeforeDiagnostic(t *testing.T) {
	q, err := NewNotificationQueue(t.TempDir())
	if err != nil {
		t.Fatalf("NewNotificationQueue: %v", err)
	}
	defer stopNotificationQueue(t, q)

	start := time.Now().UTC().Truncate(time.Second)
	if err := q.Enqueue(testQueuedWebhookNotification("type-cancel-1", "alert-type", start)); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}

	sink := newBlockingNotificationLogSink(t, `"message":"cancelled queued notifications by type"`)
	defer sink.unblock()
	done := make(chan error, 1)
	go func() {
		done <- q.CancelByTypes([]string{"webhook"}, "disabled")
	}()

	select {
	case <-sink.entered:
	case err := <-done:
		t.Fatalf("CancelByTypes returned before reaching diagnostic: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("CancelByTypes did not reach diagnostic")
	}

	enqueueDone := make(chan error, 1)
	go func() {
		enqueueDone <- q.Enqueue(testQueuedWebhookNotification("type-cancel-2", "alert-other", start))
	}()
	select {
	case err := <-enqueueDone:
		if err != nil {
			t.Fatalf("Enqueue failed while CancelByTypes diagnostic blocked: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Enqueue blocked behind CancelByTypes diagnostic")
	}

	sink.unblock()
	if err := <-done; err != nil {
		t.Fatalf("CancelByTypes returned error: %v", err)
	}
}

func TestNotificationQueueScanErrorsReleaseReadLockBeforeDiagnostic(t *testing.T) {
	cases := []struct {
		name    string
		status  string
		message string
		run     func(*NotificationQueue) error
	}{
		{
			name:    "pending",
			status:  "pending",
			message: `"message":"Failed to scan notification row"`,
			run: func(q *NotificationQueue) error {
				_, err := q.GetPending(10)
				return err
			},
		},
		{
			name:    "dlq",
			status:  "dlq",
			message: `"message":"Failed to scan DLQ notification"`,
			run: func(q *NotificationQueue) error {
				_, err := q.GetDLQ(10)
				return err
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q, err := NewNotificationQueue(t.TempDir())
			if err != nil {
				t.Fatalf("NewNotificationQueue: %v", err)
			}
			defer stopNotificationQueue(t, q)

			now := time.Now().Unix()
			if _, err := q.db.Exec(`
				INSERT INTO notification_queue (id, type, method, status, alerts, operational_links, config, attempts, max_attempts, created_at)
				VALUES ('corrupt-1', 'webhook', 'POST', ?, '{not-json', '[]', '{}', 0, 3, ?)
			`, tc.status, now); err != nil {
				t.Fatalf("seed corrupt row: %v", err)
			}

			sink := newBlockingNotificationLogSink(t, tc.message)
			defer sink.unblock()
			done := make(chan error, 1)
			go func() {
				done <- tc.run(q)
			}()

			select {
			case <-sink.entered:
			case err := <-done:
				t.Fatalf("query returned before reaching scan error diagnostic: %v", err)
			case <-time.After(3 * time.Second):
				t.Fatal("query did not reach scan error diagnostic")
			}

			// A writer taking nq.mu.Lock() must not block behind the RLock reader's diagnostic.
			writeDone := make(chan error, 1)
			go func() {
				writeDone <- q.Enqueue(testQueuedWebhookNotification("after-corrupt", "alert-clean", time.Now().UTC()))
			}()
			select {
			case err := <-writeDone:
				if err != nil {
					t.Fatalf("Enqueue failed while scan error diagnostic blocked: %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("Enqueue blocked behind read-lock scan diagnostic")
			}

			sink.unblock()
			if err := <-done; err != nil {
				t.Fatalf("query returned error: %v", err)
			}
		})
	}
}

func TestNotificationQueueCleanupDeliveryReceiptsReleasesLockBeforeDiagnostic(t *testing.T) {
	q, err := NewNotificationQueue(t.TempDir())
	if err != nil {
		t.Fatalf("NewNotificationQueue: %v", err)
	}
	defer stopNotificationQueue(t, q)

	oldDelivered := time.Now().Add(-10 * 24 * time.Hour)
	if err := q.recordDeliveryReceipt("alert-old", oldDelivered.Add(-time.Minute), "webhook:wh-1", oldDelivered, 2, "epoch-1"); err != nil {
		t.Fatalf("recordDeliveryReceipt: %v", err)
	}
	if _, err := q.db.Exec(`UPDATE notification_delivery_receipts SET retired_at = ?`, oldDelivered.UnixNano()); err != nil {
		t.Fatalf("retire receipt: %v", err)
	}
	if _, err := q.db.Exec(`
		INSERT INTO notification_queue (id, type, method, status, alerts, operational_links, config, attempts, max_attempts, created_at)
		VALUES ('unknown-resolved-1', 'custom_resolved', 'POST', 'pending', '[]', '[]', '{}', 0, 3, ?)
	`, time.Now().Unix()); err != nil {
		t.Fatalf("seed unknown resolved provider: %v", err)
	}

	sink := newBlockingNotificationLogSink(t, `"message":"Unknown recovery provider retained for operator disposition"`)
	defer sink.unblock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		q.cleanupDeliveryReceipts()
	}()

	select {
	case <-sink.entered:
	case <-done:
		t.Fatal("cleanupDeliveryReceipts returned before reaching diagnostic")
	case <-time.After(3 * time.Second):
		t.Fatal("cleanupDeliveryReceipts did not reach diagnostic")
	}

	enqueueDone := make(chan error, 1)
	go func() {
		enqueueDone <- q.Enqueue(testQueuedWebhookNotification("after-receipt-cleanup", "alert-rc", time.Now().UTC()))
	}()
	select {
	case err := <-enqueueDone:
		if err != nil {
			t.Fatalf("Enqueue failed while cleanupDeliveryReceipts diagnostic blocked: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Enqueue blocked behind cleanupDeliveryReceipts diagnostic")
	}

	sink.unblock()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("cleanupDeliveryReceipts did not finish after unblocking sink")
	}
}

func TestNotificationManagerBindDeliveryEpochsReleasesDestinationLockBeforeDiagnostic(t *testing.T) {
	for _, mode := range []string{"bindDeliveryEpochs", "filterFiringJobsByCooldown"} {
		t.Run(mode, func(t *testing.T) {
			nm := NewNotificationManagerWithDataDir("", t.TempDir())
			defer nm.Stop()

			q := nm.GetQueue()
			if q == nil {
				t.Fatal("expected initialized notification queue")
			}
			hook := WebhookConfig{
				ID:      "wh-bind",
				Name:    "BindHook",
				URL:     "https://hooks.example.com/bind",
				Enabled: true,
			}
			nm.AddWebhook(hook)
			// Stop queue workers and close the underlying DB so activateDeliveryDestination fails deterministically without background DB races.
			_ = q.Stop()

			sink := newBlockingNotificationLogSink(t, `"message":"Failed to bind notification destination generation"`)
			defer sink.unblock()
			jobs := []notificationDeliveryJob{{
				Type:          "webhook",
				Event:         eventAlert,
				WebhookConfig: &hook,
				Alerts:        []*alerts.Alert{{ID: "a-1", StartTime: time.Now().UTC()}},
			}}
			done := make(chan struct{})
			go func() {
				defer close(done)
				if mode == "filterFiringJobsByCooldown" {
					_ = nm.filterFiringJobsByCooldown(jobs)
					return
				}
				_ = nm.bindDeliveryEpochs(jobs)
			}()

			select {
			case <-sink.entered:
			case <-done:
				t.Fatalf("%s returned before reaching diagnostic", mode)
			case <-time.After(3 * time.Second):
				t.Fatalf("%s did not reach diagnostic", mode)
			}

			// AddWebhook takes n.destinationMu.Lock() and must not block behind the diagnostic.
			addDone := make(chan struct{})
			go func() {
				nm.AddWebhook(WebhookConfig{ID: "wh-2", Name: "Second", URL: "https://hooks.example.com/2", Enabled: true})
				close(addDone)
			}()
			select {
			case <-addDone:
			case <-time.After(2 * time.Second):
				t.Fatalf("AddWebhook blocked on destinationMu behind %s diagnostic", mode)
			}

			sink.unblock()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatalf("%s did not finish after unblocking sink", mode)
			}
		})
	}
}

func TestNotificationManagerLocksReleaseBeforeDiagnostics(t *testing.T) {
	t.Run("SetCooldown", func(t *testing.T) {
		nm := NewNotificationManager("http://localhost:7655")
		defer nm.Stop()

		sink := newBlockingNotificationLogSink(t, `"message":"updated notification cooldown"`)
		defer sink.unblock()
		done := make(chan struct{})
		go func() {
			defer close(done)
			nm.SetCooldown(7)
		}()
		select {
		case <-sink.entered:
		case <-done:
			t.Fatal("SetCooldown returned before diagnostic")
		case <-time.After(3 * time.Second):
			t.Fatal("SetCooldown did not reach diagnostic")
		}

		readDone := make(chan struct{})
		go func() {
			_ = nm.GetNotifyOnResolve()
			close(readDone)
		}()
		select {
		case <-readDone:
		case <-time.After(2 * time.Second):
			t.Fatal("manager read blocked behind SetCooldown diagnostic")
		}
		sink.unblock()
		<-done
	})

	t.Run("SetGroupingWindow", func(t *testing.T) {
		nm := NewNotificationManager("http://localhost:7655")
		defer nm.Stop()

		sink := newBlockingNotificationLogSink(t, `"message":"updated notification grouping window"`)
		defer sink.unblock()
		done := make(chan struct{})
		go func() {
			defer close(done)
			nm.SetGroupingWindow(45)
		}()
		select {
		case <-sink.entered:
		case <-done:
			t.Fatal("SetGroupingWindow returned before diagnostic")
		case <-time.After(3 * time.Second):
			t.Fatal("SetGroupingWindow did not reach diagnostic")
		}

		readDone := make(chan struct{})
		go func() {
			_ = nm.GetNotifyOnResolve()
			close(readDone)
		}()
		select {
		case <-readDone:
		case <-time.After(2 * time.Second):
			t.Fatal("manager read blocked behind SetGroupingWindow diagnostic")
		}
		sink.unblock()
		<-done
	})

	t.Run("SetGroupingOptions", func(t *testing.T) {
		nm := NewNotificationManager("http://localhost:7655")
		defer nm.Stop()

		sink := newBlockingNotificationLogSink(t, `"message":"updated notification grouping options"`)
		defer sink.unblock()
		done := make(chan struct{})
		go func() {
			defer close(done)
			nm.SetGroupingOptions(true, false)
		}()
		select {
		case <-sink.entered:
		case <-done:
			t.Fatal("SetGroupingOptions returned before diagnostic")
		case <-time.After(3 * time.Second):
			t.Fatal("SetGroupingOptions did not reach diagnostic")
		}

		readDone := make(chan struct{})
		go func() {
			_ = nm.GetNotifyOnResolve()
			close(readDone)
		}()
		select {
		case <-readDone:
		case <-time.After(2 * time.Second):
			t.Fatal("manager read blocked behind SetGroupingOptions diagnostic")
		}
		sink.unblock()
		<-done
	})

	t.Run("takeWebhookRateSlot", func(t *testing.T) {
		nm := NewNotificationManager("http://localhost:7655")
		defer nm.Stop()

		urlA := "https://hooks.example.com/rate-a"
		urlB := "https://hooks.example.com/rate-b"
		for i := 0; i < WebhookRateLimitMax; i++ {
			if reset := nm.takeWebhookRateSlot(urlA); !reset.IsZero() {
				t.Fatalf("unexpected rate limit on slot %d", i)
			}
		}

		sink := newBlockingNotificationLogSink(t, `"message":"webhook rate limit exceeded"`)
		defer sink.unblock()
		done := make(chan time.Time, 1)
		go func() {
			done <- nm.takeWebhookRateSlot(urlA)
		}()
		select {
		case <-sink.entered:
		case <-done:
			t.Fatal("takeWebhookRateSlot returned before rate-limit diagnostic")
		case <-time.After(3 * time.Second):
			t.Fatal("takeWebhookRateSlot did not reach rate-limit diagnostic")
		}

		// Another webhook URL must still take its rate slot without blocking.
		peerDone := make(chan time.Time, 1)
		go func() {
			peerDone <- nm.takeWebhookRateSlot(urlB)
		}()
		select {
		case reset := <-peerDone:
			if !reset.IsZero() {
				t.Fatalf("peer webhook unexpectedly rate-limited: %v", reset)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("peer webhook blocked on webhookRateMu behind rate-limit diagnostic")
		}

		sink.unblock()
		if reset := <-done; reset.IsZero() {
			t.Fatal("expected non-zero reset time for rate-limited webhook")
		}
	})

	t.Run("cleanupOldNotificationRecords", func(t *testing.T) {
		nm := NewNotificationManager("http://localhost:7655")
		defer nm.Stop()

		now := time.Now()
		nm.mu.Lock()
		nm.lastNotified["stale-alert"] = notificationRecord{lastSent: now.Add(-48 * time.Hour)}
		nm.mu.Unlock()

		sink := newBlockingNotificationLogSink(t, `"message":"cleaned up old notification cooldown records"`)
		defer sink.unblock()
		done := make(chan struct{})
		go func() {
			defer close(done)
			nm.cleanupOldNotificationRecordsAndLog(now)
		}()
		select {
		case <-sink.entered:
		case <-done:
			t.Fatal("cleanupOldNotificationRecordsAndLog returned before diagnostic")
		case <-time.After(3 * time.Second):
			t.Fatal("cleanupOldNotificationRecordsAndLog did not reach diagnostic")
		}

		readDone := make(chan struct{})
		go func() {
			_ = nm.GetNotifyOnResolve()
			close(readDone)
		}()
		select {
		case <-readDone:
		case <-time.After(2 * time.Second):
			t.Fatal("manager read blocked behind cooldown cleanup diagnostic")
		}
		sink.unblock()
		<-done
	})

	t.Run("takeWebhookRateSlotStaleCleanup", func(t *testing.T) {
		nm := NewNotificationManager("http://localhost:7655")
		defer nm.Stop()

		nm.webhookRateMu.Lock()
		nm.webhookRateCleanup = time.Now().Add(-2 * WebhookRateLimitWindow)
		nm.webhookRateLimits["https://hooks.example.com/old"] = &webhookRateLimit{
			lastSent:  time.Now().Add(-2 * WebhookRateLimitWindow),
			sentCount: 1,
		}
		nm.webhookRateMu.Unlock()

		sink := newBlockingNotificationLogSink(t, `"message":"Cleaned up stale webhook rate limit entries"`)
		defer sink.unblock()
		done := make(chan time.Time, 1)
		go func() {
			done <- nm.takeWebhookRateSlot("https://hooks.example.com/fresh-a")
		}()
		select {
		case <-sink.entered:
		case <-done:
			t.Fatal("takeWebhookRateSlot returned before stale-cleanup diagnostic")
		case <-time.After(3 * time.Second):
			t.Fatal("takeWebhookRateSlot did not reach stale-cleanup diagnostic")
		}

		peerDone := make(chan time.Time, 1)
		go func() {
			peerDone <- nm.takeWebhookRateSlot("https://hooks.example.com/fresh-b")
		}()
		select {
		case reset := <-peerDone:
			if !reset.IsZero() {
				t.Fatalf("peer webhook unexpectedly rate-limited: %v", reset)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("peer webhook blocked on webhookRateMu behind stale-cleanup diagnostic")
		}

		sink.unblock()
		if reset := <-done; !reset.IsZero() {
			t.Fatalf("expected fresh webhook to acquire slot, got reset %v", reset)
		}
	})

	t.Run("ApplyAllowedPrivateCIDRs", func(t *testing.T) {
		nm := NewNotificationManager("http://localhost:7655")
		defer nm.Stop()

		_, ipNet, err := net.ParseCIDR("10.0.0.0/8")
		if err != nil {
			t.Fatalf("ParseCIDR: %v", err)
		}

		sink := newBlockingNotificationLogSink(t, `"message":"webhook private IP allowlist updated"`)
		defer sink.unblock()
		done := make(chan struct{})
		go func() {
			defer close(done)
			nm.ApplyAllowedPrivateCIDRs("10.0.0.0/8", []*net.IPNet{ipNet})
		}()
		select {
		case <-sink.entered:
		case <-done:
			t.Fatal("ApplyAllowedPrivateCIDRs returned before diagnostic")
		case <-time.After(3 * time.Second):
			t.Fatal("ApplyAllowedPrivateCIDRs did not reach diagnostic")
		}

		checkDone := make(chan bool, 1)
		go func() {
			checkDone <- nm.isIPInAllowlist(net.ParseIP("10.1.2.3"))
		}()
		select {
		case allowed := <-checkDone:
			if !allowed {
				t.Fatal("expected 10.1.2.3 to be allowed after ApplyAllowedPrivateCIDRs")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("private CIDR lookup blocked behind ApplyAllowedPrivateCIDRs diagnostic")
		}

		sink.unblock()
		<-done
	})
}
