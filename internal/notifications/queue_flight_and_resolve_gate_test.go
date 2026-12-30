package notifications

import (
	"encoding/json"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestClaimPendingForDeliveryUpdatesFlightAlerts(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC().Truncate(time.Second)
	q := newQuietReplayQueue(t, t.TempDir(), &now)

	hook := WebhookConfig{ID: "ops", Name: "Ops", URL: "https://ops.example.test/hook", Enabled: true, Service: "generic"}
	cfg, err := json.Marshal(hook)
	require.NoError(t, err)

	alertA := quietReplayAlert("alert-a", alerts.AlertLevelWarning, now.Add(-2*time.Minute))
	alertB := quietReplayAlert("alert-b", alerts.AlertLevelWarning, now.Add(-time.Minute))

	row := &QueuedNotification{
		ID:            "flight-refresh-row",
		Type:          "webhook",
		DestinationID: "webhook:ops",
		Alerts:        []*alerts.Alert{alertA},
		Config:        cfg,
		MaxAttempts:   3,
	}
	require.NoError(t, q.Enqueue(row))

	snapshot := loadQuietReplay(t, q, row.ID)
	flight := q.beginDelivery(snapshot)
	require.NotNil(t, flight)

	// Simulate another alert joining the pending row before claim.
	q.mu.Lock()
	require.NoError(t, q.rewritePendingAlertsLocked(row.ID, row.DestinationID, []*alerts.Alert{alertA, alertB}))
	q.mu.Unlock()

	claimed, err := q.claimPendingForDelivery(snapshot)
	require.NoError(t, err)
	require.True(t, claimed)
	require.Len(t, snapshot.Alerts, 2)

	// Recoveries for alertB must see the in-flight firing instead of racing ahead.
	jobB := notificationDeliveryJob{Type: "webhook", Event: eventResolved, Alerts: []*alerts.Alert{alertB}, WebhookConfig: &hook}
	require.Len(t, q.firingsInFlight(jobB), 1, "firingsInFlight must include alerts appended before claim")

	// Resolving alertB mid-flight must record an ended cancellation on the flight
	// so finishDelivery strips alertB after a failed send instead of retrying it.
	_, err = q.CancelByAlertOccurrence(alertB.ID, alertB.StartTime)
	require.NoError(t, err)

	// Simulate the attempt failing and scheduling a retry while still in-flight.
	require.NoError(t, q.scheduleRetryAt(row.ID, snapshot.Attempts, now.Add(time.Minute), "temporary error", false))
	q.finishDelivery(flight)

	after := loadQuietReplay(t, q, row.ID)
	require.Equal(t, QueueStatusPending, after.Status)
	require.Len(t, after.Alerts, 1, "resolved alertB must be removed from the retry row")
	require.Equal(t, alertA.ID, after.Alerts[0].ID)
}

func TestPrepareQuietHoursDeliveryTransfersFlightOwnershipToChild(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC().Truncate(time.Second)
	q := newQuietReplayQueue(t, t.TempDir(), &now)

	hook := WebhookConfig{ID: "ops", Name: "Ops", URL: "https://ops.example.test/hook", Enabled: true, Service: "generic"}
	cfg, err := json.Marshal(hook)
	require.NoError(t, err)

	readyAlert := quietReplayAlert("ready-alert", alerts.AlertLevelCritical, now.Add(-2*time.Minute))
	heldAlert := quietReplayAlert("held-alert", alerts.AlertLevelWarning, now.Add(-time.Minute))

	parent := &QueuedNotification{
		ID:            "mixed-quiet-parent",
		Type:          "webhook",
		DestinationID: "webhook:ops",
		Alerts:        []*alerts.Alert{readyAlert, heldAlert},
		Config:        cfg,
		MaxAttempts:   3,
	}
	require.NoError(t, q.Enqueue(parent))

	snapshot := loadQuietReplay(t, q, parent.ID)
	flight := q.beginDelivery(snapshot)
	require.NotNil(t, flight)
	defer q.finishDelivery(flight)

	holdUntil := now.Add(10 * time.Minute)
	policy := quietHoursSnapshot{
		policy: func(a *alerts.Alert, _ time.Time) *time.Time {
			if a != nil && a.ID == heldAlert.ID {
				return &holdUntil
			}
			return nil
		},
	}

	ready, err := q.prepareQuietHoursDelivery(snapshot, policy)
	require.NoError(t, err)
	require.True(t, ready)
	require.NotEqual(t, parent.ID, snapshot.ID)

	q.mu.RLock()
	_, parentStillOwned := q.processingNotifications[parent.ID]
	childFlight := q.processingNotifications[snapshot.ID]
	flightID := flight.id
	flightAlerts := append([]*alerts.Alert(nil), flight.alerts...)
	q.mu.RUnlock()

	require.False(t, parentStillOwned, "held parent row must no longer remain in processingNotifications")
	require.Equal(t, flight, childFlight)
	require.Equal(t, snapshot.ID, flightID)
	require.Len(t, flightAlerts, 1)
	require.Equal(t, readyAlert.ID, flightAlerts[0].ID)

	jobHeld := notificationDeliveryJob{Type: "webhook", Event: eventResolved, Alerts: []*alerts.Alert{heldAlert}, WebhookConfig: &hook}
	jobReady := notificationDeliveryJob{Type: "webhook", Event: eventResolved, Alerts: []*alerts.Alert{readyAlert}, WebhookConfig: &hook}
	require.Empty(t, q.firingsInFlight(jobHeld), "held alert is not being sent in this flight")
	require.Len(t, q.firingsInFlight(jobReady), 1, "ready alert must remain tracked in-flight")
}

func TestDropSupersededRecoveriesUpdatesFlightAlerts(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC().Truncate(time.Second)
	q := newQuietReplayQueue(t, t.TempDir(), &now)

	hook := WebhookConfig{ID: "ops", Name: "Ops", URL: "https://ops.example.test/hook", Enabled: true, Service: "generic"}
	cfg, err := json.Marshal(hook)
	require.NoError(t, err)
	epoch := "11111111-1111-4111-8111-111111111111"

	alert1 := quietReplayAlert("rec-1", alerts.AlertLevelWarning, now.Add(-3*time.Minute))
	alert2 := quietReplayAlert("rec-2", alerts.AlertLevelWarning, now.Add(-2*time.Minute))

	first := &QueuedNotification{
		ID:            "rec-first",
		Type:          "webhook_resolved",
		DestinationID: "webhook:ops",
		Alerts:        []*alerts.Alert{alert1, alert2},
		Config:        cfg,
		ReceiptEpoch:  &epoch,
	}
	second := &QueuedNotification{
		ID:            "rec-second",
		Type:          "webhook_resolved",
		DestinationID: "webhook:ops",
		Alerts:        []*alerts.Alert{alert1},
		Config:        cfg,
		ReceiptEpoch:  &epoch,
	}
	require.NoError(t, q.Enqueue(first))
	require.NoError(t, q.Enqueue(second))

	snapshot := loadQuietReplay(t, q, first.ID)
	flight := q.beginDelivery(snapshot)
	require.NotNil(t, flight)
	defer q.finishDelivery(flight)

	ready, err := q.dropSupersededRecoveries(snapshot)
	require.NoError(t, err)
	require.True(t, ready)
	require.Len(t, snapshot.Alerts, 1)
	require.Equal(t, alert2.ID, snapshot.Alerts[0].ID)

	q.mu.RLock()
	flightAlerts := append([]*alerts.Alert(nil), flight.alerts...)
	q.mu.RUnlock()
	require.Len(t, flightAlerts, 1)
	require.Equal(t, alert2.ID, flightAlerts[0].ID)
}

func TestQueuedAndDirectRecoveryRespectNotifyOnResolveDisabled(t *testing.T) {
	t.Run("queued recovery skipped and cancelled when notifyOnResolve is false", func(t *testing.T) {
		var attempts atomic.Int32
		m := NewNotificationManagerWithDeferredQueue("", t.TempDir())
		t.Cleanup(m.Stop)
		m.webhookClient = &http.Client{
			Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				attempts.Add(1)
				return nil, errors.New("unexpected webhook request")
			}),
		}
		hook := WebhookConfig{ID: "ops", Name: "Ops", URL: "https://ops.example.test/hook", Enabled: true, Service: "generic"}
		m.AddWebhook(hook)
		m.SetNotifyOnResolve(false)

		cfg, err := json.Marshal(hook)
		require.NoError(t, err)
		row := &QueuedNotification{
			ID:            "persisted-recovery",
			Type:          "webhook_resolved",
			DestinationID: "webhook:ops",
			Alerts:        []*alerts.Alert{quietReplayAlert("resolved-1", alerts.AlertLevelWarning, time.Now().Add(-time.Minute))},
			Config:        cfg,
			MaxAttempts:   3,
		}
		q := m.GetQueue()
		require.NotNil(t, q)
		require.NoError(t, q.Enqueue(row))

		// Direct call to ProcessQueuedNotification must report skip.
		require.ErrorIs(t, m.ProcessQueuedNotification(loadQuietReplay(t, q, row.ID)), ErrNotificationDeliverySkipped)

		// Full queue processing must cancel the row with zero provider requests or audits.
		q.installProcessor(m.ProcessQueuedNotification)
		q.processNotification(loadQuietReplay(t, q, row.ID))

		after := loadQuietReplay(t, q, row.ID)
		require.Equal(t, QueueStatusCancelled, after.Status)
		require.Zero(t, attempts.Load())
		var audits int
		require.NoError(t, q.db.QueryRow(`SELECT COUNT(*) FROM notification_audit WHERE notification_id = ?`, row.ID).Scan(&audits))
		require.Zero(t, audits)
	})

	t.Run("direct fallback recovery skipped when notifyOnResolve is false", func(t *testing.T) {
		origSpawn := spawnAsync
		spawnAsync = func(f func()) { f() }
		t.Cleanup(func() { spawnAsync = origSpawn })

		var attempts atomic.Int32
		m := NewNotificationManagerWithDeferredQueue("", t.TempDir())
		t.Cleanup(m.Stop)
		m.webhookClient = &http.Client{
			Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				attempts.Add(1)
				return nil, errors.New("unexpected webhook request")
			}),
		}
		hook := WebhookConfig{ID: "ops", Name: "Ops", URL: "https://ops.example.test/hook", Enabled: true, Service: "generic"}
		m.AddWebhook(hook)
		m.SetNotifyOnResolve(false)

		job := notificationDeliveryJob{
			Type:          "webhook",
			Event:         eventResolved,
			Alerts:        []*alerts.Alert{quietReplayAlert("direct-resolved", alerts.AlertLevelWarning, time.Now().Add(-time.Minute))},
			ResolvedAt:    time.Now(),
			WebhookConfig: &hook,
		}
		m.dispatchNotificationJobAsync(job, "direct fallback failed")
		require.Zero(t, attempts.Load())
	})
}

func TestHeldFiringAndQuietHoursRespectQueueClock(t *testing.T) {
	t.Parallel()
	now := time.Unix(1700000000, 0).UTC()
	q := newQuietReplayQueue(t, t.TempDir(), &now)

	hook := WebhookConfig{ID: "ops", Name: "Ops", URL: "https://ops.example.test/hook", Enabled: true, Service: "generic"}
	cfg, err := json.Marshal(hook)
	require.NoError(t, err)

	alert := quietReplayAlert("clock-alert", alerts.AlertLevelWarning, now.Add(-time.Minute))
	alert.LastSeen = now
	holdUntil := now.Add(5 * time.Minute)

	first := &QueuedNotification{
		ID:            "clock-first",
		Type:          "webhook",
		DestinationID: "webhook:ops",
		Alerts:        []*alerts.Alert{alert},
		Config:        cfg,
		NextRetryAt:   &holdUntil,
	}
	require.NoError(t, q.enqueueHeldFiring(first))

	// A follow-up held firing while q.now is still before holdUntil (even though
	// wall time is years ahead of 1700000000) must refresh the row in place.
	updatedAlert := quietReplayAlert("clock-alert", alerts.AlertLevelCritical, now.Add(-time.Minute))
	updatedAlert.LastSeen = now.Add(30 * time.Second)
	shorterHold := now.Add(2 * time.Minute)
	second := &QueuedNotification{
		ID:            "clock-second",
		Type:          "webhook",
		DestinationID: "webhook:ops",
		Alerts:        []*alerts.Alert{updatedAlert},
		Config:        cfg,
		NextRetryAt:   &shorterHold,
	}
	require.NoError(t, q.enqueueHeldFiring(second))

	var count int
	require.NoError(t, q.db.QueryRow(`SELECT COUNT(*) FROM notification_queue WHERE status = 'pending'`).Scan(&count))
	require.Equal(t, 1, count, "waitingFiringsLocked must use queue clock and refresh the held row in place")
	refreshed := loadQuietReplay(t, q, first.ID)
	require.Len(t, refreshed.Alerts, 1)
	require.Equal(t, alerts.AlertLevelCritical, refreshed.Alerts[0].Level)
	require.NotNil(t, refreshed.NextRetryAt)
	require.Equal(t, shorterHold.Unix(), refreshed.NextRetryAt.Unix())

	// wakeHeldLocked must also use q.now rather than wall time.
	require.NoError(t, q.recheckHeld())
	woken := loadQuietReplay(t, q, first.ID)
	require.NotNil(t, woken.NextRetryAt)
	require.Equal(t, now.Unix(), woken.NextRetryAt.Unix())

	// Sub-second policy deadlines in prepareQuietHoursDelivery round up via queueDeadline.
	subsecPolicyEnd := now.Add(250 * time.Millisecond)
	ready, err := q.prepareQuietHoursDelivery(woken, quietHoursSnapshot{
		revision: q.quietHoursRevision,
		policy: func(*alerts.Alert, time.Time) *time.Time {
			return &subsecPolicyEnd
		},
	})
	require.NoError(t, err)
	require.False(t, ready)
	require.NotNil(t, woken.NextRetryAt)
	require.Equal(t, now.Unix()+1, woken.NextRetryAt.Unix())
}
