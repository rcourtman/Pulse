package notifications

import (
	"errors"
	"testing"
	"time"
)

func TestClassifyQueueHealthCountsOnlyTerminalOutcomes(t *testing.T) {
	t.Parallel()
	// Pending and sending entries are work in progress, and first retries are
	// expected. Treating them as unhealthy would fire on every transient blip.
	health := ClassifyQueueHealth(map[string]int{
		string(QueueStatusPending): 12,
		string(QueueStatusSending): 3,
		string(QueueStatusSent):    100,
	})

	if !health.Healthy {
		t.Error("expected in-flight work alone to stay healthy")
	}
	if health.Status != DeliveryHealthy {
		t.Errorf("Status = %q, want %q", health.Status, DeliveryHealthy)
	}
	if health.AttentionRequired != 0 {
		t.Errorf("AttentionRequired = %d, want 0", health.AttentionRequired)
	}
	if len(health.ReasonCodes) != 0 {
		t.Errorf("ReasonCodes = %v, want none", health.ReasonCodes)
	}
}

func TestClassifyQueueHealthFlagsRetainedFailures(t *testing.T) {
	t.Parallel()
	health := ClassifyQueueHealth(map[string]int{
		string(QueueStatusFailed): 7,
		string(QueueStatusDLQ):    2,
		string(QueueStatusSent):   1,
	})

	if health.Healthy {
		t.Error("expected retained terminal failures to be unhealthy")
	}
	if health.Status != DeliveryDegraded {
		t.Errorf("Status = %q, want %q", health.Status, DeliveryDegraded)
	}
	if health.AttentionRequired != 9 {
		t.Errorf("AttentionRequired = %d, want 9", health.AttentionRequired)
	}
	if health.Failed != 7 || health.DeadLetter != 2 {
		t.Errorf("Failed/DeadLetter = %d/%d, want 7/2", health.Failed, health.DeadLetter)
	}
	if len(health.ReasonCodes) != 2 {
		t.Errorf("ReasonCodes = %v, want both retained-failure reasons", health.ReasonCodes)
	}
}

func TestUnavailableDeliveryHealthIsNotHealthy(t *testing.T) {
	t.Parallel()
	// A queue that cannot be read must not read as success. The entire point of
	// this signal is that silence is the failure mode being guarded against.
	health := UnavailableDeliveryHealth()

	if health.Healthy {
		t.Error("expected an unreadable queue to be treated as not healthy")
	}
	if health.Status != DeliveryUnavailable {
		t.Errorf("Status = %q, want %q", health.Status, DeliveryUnavailable)
	}
	if len(health.ReasonCodes) != 1 || health.ReasonCodes[0] != reasonQueueStatsUnavailable {
		t.Errorf("ReasonCodes = %v, want %q", health.ReasonCodes, reasonQueueStatsUnavailable)
	}
}

func TestDeliveryHealthOnNilManagerIsUnavailable(t *testing.T) {
	t.Parallel()
	var manager *NotificationManager

	if health := manager.DeliveryHealth(); health.Status != DeliveryUnavailable {
		t.Errorf("Status = %q, want %q", health.Status, DeliveryUnavailable)
	}
}

// A destination that cannot be reached is retried for about half an hour before
// Pulse gives up on the delivery. Health must not call that time healthy, and
// must not call a blip that the first retries get past a failure.
func TestDeliveryStillRetryingIsNotHealthy(t *testing.T) {
	t.Parallel()
	queue, err := NewNotificationQueue(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = queue.Stop() })
	next := time.Now().Add(time.Hour)
	if err := queue.Enqueue(&QueuedNotification{
		ID: "unreachable", Type: "webhook", Status: QueueStatusPending, NextRetryAt: &next, Config: []byte(`{}`),
	}); err != nil {
		t.Fatal(err)
	}
	health := func() DeliveryHealth {
		t.Helper()
		stats, err := queue.GetQueueStats()
		if err != nil {
			t.Fatal(err)
		}
		return ClassifyQueueHealth(stats)
	}
	fail := func() {
		t.Helper()
		if err := queue.IncrementAttemptAndSetStatus("unreachable", QueueStatusSending); err != nil {
			t.Fatal(err)
		}
	}
	settle := func(status NotificationQueueStatus) {
		t.Helper()
		if err := queue.UpdateStatus("unreachable", status, "connection refused"); err != nil {
			t.Fatal(err)
		}
	}

	for attempt := 1; attempt < retryingAttentionAttempts; attempt++ {
		fail()
		settle(QueueStatusPending)
		if got := health(); !got.Healthy {
			t.Fatalf("after %d failed attempts: %+v, want healthy", attempt, got)
		}
	}
	fail()
	if got := health(); !got.Healthy {
		t.Fatalf("while attempt %d runs: %+v, want healthy", retryingAttentionAttempts, got)
	}
	settle(QueueStatusPending)
	for _, when := range []string{"waiting for the next retry", "during the next retry"} {
		got := health()
		if got.Status != DeliveryDegraded || got.Retrying != 1 || got.AttentionRequired != 1 ||
			len(got.ReasonCodes) != 1 || got.ReasonCodes[0] != NotificationReasonDeliveriesRetrying {
			t.Fatalf("%s: %+v, want one delivery that needs attention", when, got)
		}
		fail()
	}
	settle(QueueStatusSent)
	if got := health(); !got.Healthy {
		t.Fatalf("after delivery: %+v, want healthy", got)
	}
}

// The real worker schedules the retries here. It once cleared the error with
// every retry, so a destination that was down for half an hour stayed healthy.
func TestDestinationThatKeepsFailingIsNotHealthy(t *testing.T) {
	t.Parallel()
	now := time.Now()
	queue := newQuietReplayQueue(t, t.TempDir(), &now)
	queue.SetProcessor(func(*QueuedNotification) error { return errors.New("connection refused") })
	if err := queue.Enqueue(&QueuedNotification{ID: "down", Type: "webhook", Config: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	for attempt := 1; attempt <= retryingAttentionAttempts; attempt++ {
		if _, err := queue.db.Exec(`UPDATE notification_queue SET next_retry_at = 0`); err != nil {
			t.Fatal(err)
		}
		queue.processBatch()
		stats, err := queue.GetQueueStats()
		if err != nil {
			t.Fatal(err)
		}
		if got := ClassifyQueueHealth(stats); got.Healthy != (attempt < retryingAttentionAttempts) {
			t.Fatalf("after %d failed attempts: %+v", attempt, got)
		}
	}
}

// A receiver that hangs gets one message at a time. With many waiting, each has
// failed only once after minutes, and that must not look healthy.
func TestDestinationStuckOnManyMessagesIsNotHealthy(t *testing.T) {
	t.Parallel()
	now := time.Now()
	queue := newQuietReplayQueue(t, t.TempDir(), &now)
	queue.SetProcessor(func(*QueuedNotification) error { return errors.New("connection refused") })
	healthy := func() bool {
		t.Helper()
		stats, err := queue.GetQueueStats()
		if err != nil {
			t.Fatal(err)
		}
		return ClassifyQueueHealth(stats).Healthy
	}
	for _, id := range []string{"a", "b", "c", "d"} {
		if err := queue.Enqueue(&QueuedNotification{ID: id, Type: "webhook", Config: []byte(`{}`)}); err != nil {
			t.Fatal(err)
		}
	}
	queue.processBatch()
	if !healthy() {
		t.Fatal("one failed attempt each, just now, is a blip")
	}
	if _, err := queue.db.Exec(`UPDATE notification_audit SET timestamp = timestamp - 130`); err != nil {
		t.Fatal(err)
	}
	if healthy() {
		t.Fatal("nothing reached the destination for two minutes")
	}
	if _, err := queue.db.Exec(`UPDATE notification_queue SET config = '{"n":' || rowid || '}'`); err != nil {
		t.Fatal(err)
	}
	if !healthy() {
		t.Fatal("failures of different destinations were added together")
	}
}
