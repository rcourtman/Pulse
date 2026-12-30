package notifications

import (
	"errors"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationaltrust"
)

// A health callback can resolve an incident and cancel its queued work.
// Every send-failure transition must give up the row and finish its audit
// before calling the owner, just like policy cancellation already does.
func TestQueuedFailureCallbackSeesCommittedAuditAndReleasedDelivery(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		err      error
		attempts int
		max      int
		status   NotificationQueueStatus
		failures int
	}{
		{"configuration", errors.New("invalid configuration: synthetic blocked destination"), 0, 3, QueueStatusDLQ, 1},
		{"transient", errors.New("connection refused: synthetic unavailable destination"), 0, 3, QueueStatusPending, 0},
		{"exhausted", errors.New("connection refused: synthetic unavailable destination"), 2, 3, QueueStatusDLQ, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now()
			q := newQuietReplayQueue(t, t.TempDir(), &now)
			n := &QueuedNotification{
				ID: "callback-order", Type: "webhook", Status: QueueStatusPending,
				Config: []byte(`{}`), Attempts: tc.attempts, MaxAttempts: tc.max,
				Alerts: []*alerts.Alert{{ID: "incident"}},
				Links: []operationaltrust.NotificationLink{{DestinationID: "ops", OperationalRecordID: "incident",
					TransitionID: "firing", LifecycleState: operationaltrust.OperationalOpen, CauseKey: "cpu"}},
			}
			if err := q.Enqueue(n); err != nil {
				t.Fatal(err)
			}
			q.SetProcessor(func(*QueuedNotification) error { return tc.err })
			callbacks := 0
			q.SetDeliveryHealthChangedCallback(func() {
				callbacks++
				stats, err := q.GetTelemetryStats(time.Time{})
				if err != nil {
					t.Error(err)
					return
				}
				if stats.Attempts != 1 || stats.Deliveries != 0 || stats.Failures != tc.failures {
					t.Errorf("callback saw incomplete audit: %+v", stats)
				}
				if tc.name == "configuration" && stats.FailureClasses.Configuration != 1 ||
					tc.name == "exhausted" && stats.FailureClasses.Connectivity != 1 {
					t.Errorf("callback lost the terminal failure class: %+v", stats)
				}
				q.mu.RLock()
				_, owned := q.processingNotifications[n.ID]
				q.mu.RUnlock()
				if owned {
					t.Error("callback ran before the worker gave up the row")
				}
				rows, err := q.GetQueueStats()
				if err != nil || rows[string(tc.status)] != 1 {
					t.Errorf("callback did not see committed %s: %v, %v", tc.status, rows, err)
				}
				links, err := q.getNotificationLinks(n.ID)
				if err != nil || len(links) != 1 {
					t.Errorf("callback lost operational links: %v, %v", links, err)
					return
				}
				wantState := operationaltrust.NotificationDeadLetter
				if tc.status == QueueStatusPending {
					wantState = operationaltrust.NotificationRetrying
				}
				if links[0].DeliveryState != wantState || links[0].AttemptedAt == nil {
					t.Errorf("callback saw incomplete attempt linkage: %+v", links[0])
				}
			})
			q.processNotification(n)
			if callbacks != 1 {
				t.Fatalf("health callbacks=%d, want 1", callbacks)
			}
			if n.Status != tc.status || n.Attempts != tc.attempts+1 {
				t.Fatalf("status=%s attempts=%d, want %s/%d", n.Status, n.Attempts, tc.status, tc.attempts+1)
			}
		})
	}
}

// A retrying delivery that succeeds without any DLQ rows to replay must
// reconcile delivery health immediately instead of waiting for the periodic
// 5-minute notification-delivery health sweep, while normal first-attempt
// deliveries stay quiet.
func TestQueuedRetryRecoveryNotifiesDeliveryHealthImmediately(t *testing.T) {
	t.Parallel()

	t.Run("retrying_recovery_clears_degraded_health_immediately", func(t *testing.T) {
		now := time.Now()
		q := newQuietReplayQueue(t, t.TempDir(), &now)
		n := &QueuedNotification{
			ID:          "retry-recovery-1",
			Type:        "webhook",
			Status:      QueueStatusPending,
			Config:      []byte(`{"url":"https://hooks.example.test/ops"}`),
			Attempts:    retryingAttentionAttempts - 1,
			MaxAttempts: retryingAttentionAttempts + 2,
			Alerts:      []*alerts.Alert{{ID: "incident-retry"}},
			Links: []operationaltrust.NotificationLink{{
				DestinationID:       "ops",
				OperationalRecordID: "incident-retry",
				TransitionID:        "firing",
				LifecycleState:      operationaltrust.OperationalOpen,
				CauseKey:            "cpu",
			}},
		}
		if err := q.Enqueue(n); err != nil {
			t.Fatal(err)
		}
		// Drive the row through a real transient send failure so SQLite holds
		// attempts == retryingAttentionAttempts with a persisted last_error and
		// ClassifyQueueHealth reports DeliveryDegraded.
		q.SetProcessor(func(*QueuedNotification) error {
			return errors.New("connection refused: temporary receiver outage")
		})
		q.processNotification(n)

		beforeStats, err := q.GetQueueStats()
		if err != nil {
			t.Fatal(err)
		}
		if before := ClassifyQueueHealth(beforeStats); before.Status != DeliveryDegraded {
			t.Fatalf("before recovery health = %+v, want degraded (stats=%+v)", before, beforeStats)
		}

		q.SetProcessor(func(*QueuedNotification) error { return nil })
		callbacks := 0
		q.SetDeliveryHealthChangedCallback(func() {
			callbacks++
			q.mu.RLock()
			_, owned := q.processingNotifications[n.ID]
			q.mu.RUnlock()
			if owned {
				t.Error("callback ran before worker released row")
			}
			rows, err := q.GetQueueStats()
			if err != nil {
				t.Error(err)
				return
			}
			if rows[string(QueueStatusSent)] != 1 {
				t.Errorf("callback did not see sent status: %+v", rows)
			}
			if health := ClassifyQueueHealth(rows); !health.Healthy || health.Status != DeliveryHealthy {
				t.Errorf("callback health = %+v, want healthy", health)
			}
			stats, err := q.GetTelemetryStats(time.Time{})
			if err != nil {
				t.Error(err)
				return
			}
			if stats.Attempts != 2 || stats.Deliveries != 1 || stats.Failures != 0 {
				t.Errorf("callback saw incomplete success audit: %+v", stats)
			}
		})

		q.processNotification(n)
		if callbacks != 1 {
			t.Fatalf("health callbacks = %d, want 1", callbacks)
		}
		if n.Status != QueueStatusSent {
			t.Fatalf("status = %s, want sent", n.Status)
		}
	})

	t.Run("first_attempt_success_does_not_churn_health_callback", func(t *testing.T) {
		now := time.Now()
		q := newQuietReplayQueue(t, t.TempDir(), &now)
		n := &QueuedNotification{
			ID:          "first-attempt-ok",
			Type:        "webhook",
			Status:      QueueStatusPending,
			Config:      []byte(`{"url":"https://hooks.example.test/ops"}`),
			Attempts:    0,
			MaxAttempts: 3,
			Alerts:      []*alerts.Alert{{ID: "incident-clean"}},
		}
		if err := q.Enqueue(n); err != nil {
			t.Fatal(err)
		}
		q.SetProcessor(func(*QueuedNotification) error { return nil })
		callbacks := 0
		q.SetDeliveryHealthChangedCallback(func() { callbacks++ })

		q.processNotification(n)
		if callbacks != 0 {
			t.Fatalf("health callbacks = %d, want 0 for clean first-attempt delivery", callbacks)
		}
		if n.Status != QueueStatusSent {
			t.Fatalf("status = %s, want sent", n.Status)
		}
	})
}
