package notifications

import (
	"encoding/json"
	"errors"
	"net/http"
	"sync"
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

func TestRecoveryRepeatedWhileWaitingForReply(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		direct  bool
		retry   bool
		burst   bool
		backoff bool
	}{
		{name: "queued"},
		{name: "direct", direct: true},
		{name: "retry", retry: true},
		{name: "simultaneous queued", burst: true},
		{name: "simultaneous direct", direct: true, burst: true},
		{name: "retry pending", backoff: true},
		{name: "retry pending with queue unavailable", backoff: true, direct: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			counts := map[string]int{}
			release := make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Event string `json:"event"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					w.WriteHeader(400)
					return
				}
				label := r.URL.Path + " " + body.Event
				mu.Lock()
				counts[label]++
				n := counts[label]
				mu.Unlock()
				if label == "/slow resolved" && n == 1 {
					<-release
					if tc.retry || tc.backoff {
						w.WriteHeader(http.StatusServiceUnavailable)
						return
					}
				}
				w.WriteHeader(200)
			}))
			m := continuityManager(t, t.TempDir(),
				WebhookConfig{ID: "slow", Name: "slow", URL: server.URL + "/slow", Enabled: true, Service: "generic"},
				WebhookConfig{ID: "peer", Name: "peer", URL: server.URL + "/peer", Enabled: true, Service: "generic"})
			defer unblock()
			m.SetNotifyOnResolve(true)
			// A pending job must match the ID after JSON escaping.
			a := isolationLinkedAlert(`disk "A" <&> Σ\cpu`, "Disk full", time.Now())
			m.SendAlert(a)
			awaitQueueIdle(t, m.GetQueue())
			rejectInserts := func() {
				t.Helper()
				_, err := m.GetQueue().db.Exec(`CREATE TRIGGER reject_recovery_job BEFORE INSERT ON notification_queue WHEN NEW.type = 'webhook_resolved'
					BEGIN SELECT RAISE(ABORT,'synthetic queue failure'); END`)
				require.NoError(t, err)
			}
			if tc.direct && !tc.backoff {
				rejectInserts()
			}
			m.CancelResolvedAlert(a)
			clear := &alerts.ResolvedAlert{Alert: a, ResolvedTime: time.Now()}
			if tc.burst {
				// A burst of identical clears can all see the same receipt before any request starts.
				var arrivals, ready sync.WaitGroup
				start := make(chan struct{})
				for range 12 {
					ready.Add(1)
					arrivals.Go(func() {
						ready.Done()
						<-start
						m.SendResolvedAlert(clear)
					})
				}
				ready.Wait()
				close(start)
				within(t, 3*time.Second, "overlapping clears", arrivals.Wait)
			} else {
				m.SendResolvedAlert(clear)
			}
			require.Eventually(t, func() bool {
				mu.Lock()
				defer mu.Unlock()
				return counts["/slow resolved"] >= 1 && counts["/peer resolved"] >= 1
			}, 8*time.Second, 5*time.Millisecond)
			if !tc.burst && !tc.backoff {
				// Wait for local settlement at the peer so this only overlaps the slow reply.
				require.Eventually(t, func() bool {
					q := m.GetQueue()
					q.mu.RLock()
					defer q.mu.RUnlock()
					return len(q.processingNotifications) == 1
				}, 5*time.Second, 5*time.Millisecond)
				within(t, 2*time.Second, "repeated clear", func() { m.SendResolvedAlert(clear) })
			}
			unblock()
			if tc.backoff {
				// Wait for the 503 to schedule a retry. A repeated clear must
				// not get another queue row or fall back to an immediate send.
				q := m.GetQueue()
				require.Eventually(t, func() bool {
					q.mu.RLock()
					defer q.mu.RUnlock()
					var id string
					return len(q.processingNotifications) == 0 && q.db.QueryRow(
						`SELECT id FROM notification_queue WHERE type='webhook_resolved' AND status='pending' AND attempts=1`,
					).Scan(&id) == nil
				}, 3*time.Second, 5*time.Millisecond)
				if tc.direct {
					rejectInserts()
				}
				within(t, time.Second, "clear during backoff", func() { m.SendResolvedAlert(clear) })
				var count int
				require.NoError(t, q.db.QueryRow(`SELECT COUNT(*) FROM notification_queue WHERE type='webhook_resolved'`).Scan(&count))
				require.Equal(t, 2, count, "one recovery per destination")
			} else {
				awaitQueueIdle(t, m.GetQueue())
			}
			m.Stop()
			mu.Lock()
			defer mu.Unlock()
			want := 1
			if tc.retry {
				want = 2
			}
			require.Equal(t, map[string]int{"/peer alert": 1, "/slow alert": 1, "/peer resolved": 1, "/slow resolved": want}, counts)
		})
	}
}

func TestRecoveryAcceptedBeforeAnotherGroupIsClaimed(t *testing.T) {
	t.Parallel()
	now := time.Now()
	dir := t.TempDir()
	q := newQuietReplayQueue(t, dir, &now)
	hook := WebhookConfig{ID: "ops", Name: "ops", URL: "https://ops.example.test/hook", Enabled: true, Service: "generic"}
	config, err := json.Marshal(hook)
	require.NoError(t, err)
	key := flightDestination("webhook_resolved", config)
	epoch, err := q.activateDeliveryDestination(key, "original")
	require.NoError(t, err)
	a := isolationLinkedAlert("disk", "Disk full", now.Add(-time.Minute))
	b := isolationLinkedAlert("cpu", "Overloaded", a.StartTime)
	next := isolationLinkedAlert(a.ID, a.Message, now)
	next.LatestTransition.ID = "transition-disk-next"
	enqueue := func(id string, batch ...*alerts.Alert) *QueuedNotification {
		t.Helper()
		row := &QueuedNotification{
			ID: id, Type: "webhook_resolved", Config: config, Alerts: batch, ReceiptEpoch: &epoch,
		}
		require.NoError(t, q.Enqueue(row))
		return row
	}

	first := enqueue("first", a)
	// Both clears passed admission. The first was already sending when
	// the second, with two other recoveries, reached the queue.
	claimed, err := q.claimPendingForDelivery(first)
	require.NoError(t, err)
	require.True(t, claimed)
	group := enqueue("group", a, b, next)
	require.NoError(t, q.acknowledgeProvider(first, now))
	require.NoError(t, q.db.Close())
	q = newQuietReplayQueue(t, dir, &now)
	group = loadQuietReplay(t, q, group.ID)
	ready, err := q.dropSupersededRecoveries(group)
	require.NoError(t, err)
	require.True(t, ready)
	kept := loadQuietReplay(t, q, group.ID).Alerts
	require.Len(t, kept, 2)
	require.Equal(t, b.ID, kept[0].ID)
	require.Equal(t, a.ID, kept[1].ID)
	require.True(t, kept[1].StartTime.Equal(next.StartTime))

	// A fresh direct alert has no audit row. Its own recovery is still owed.
	require.NoError(t, q.saveDeliveryReceipt(a.ID, a.StartTime, key, now, 2, epoch, "", ""))
	ready, err = q.dropSupersededRecoveries(enqueue("new-direct", a))
	require.NoError(t, err)
	require.True(t, ready)

	// A direct recovery has no audit row either. It consumes the firing.
	other := isolationLinkedAlert("memory", "Memory high", now)
	firing := &QueuedNotification{
		ID: "another-firing", Type: "webhook", Config: config, Alerts: []*alerts.Alert{other}, ReceiptEpoch: &epoch,
	}
	require.NoError(t, q.Enqueue(firing))
	claimed, err = q.claimPendingForDelivery(firing)
	require.NoError(t, err)
	require.True(t, claimed)
	require.NoError(t, q.acknowledgeProvider(firing, now))
	require.NoError(t, q.deleteDeliveryReceiptEpoch(other.ID, other.StartTime, key, epoch))
	ready, err = q.dropSupersededRecoveries(enqueue("directly-recovered", other))
	require.NoError(t, err)
	require.False(t, ready)

	// The same address under a replacement configuration has separate receipts.
	epoch, err = q.activateDeliveryDestination(key, "replacement")
	require.NoError(t, err)
	ready, err = q.dropSupersededRecoveries(enqueue("other-generation", a))
	require.NoError(t, err)
	require.True(t, ready)
}

func TestRepeatedRecoveryInTheSameBatchKeepsItsNeighbors(t *testing.T) {
	t.Parallel()
	m := deferredContinuityManager(t, t.TempDir())
	cfg, _ := partialSMTPReceiver(t)
	cfg.To = []string{"ops@example.test"}
	require.NoError(t, m.SetEmailConfig(cfg))
	cfg = m.GetEmailConfig()
	a := isolationLinkedAlert("disk", "Disk full", time.Now())
	b := isolationLinkedAlert("cpu", "CPU busy", a.StartTime)
	jobs := m.bindDeliveryEpochs([]notificationDeliveryJob{{
		Type: "email", Event: eventAlert, EmailConfig: &cfg, Alerts: []*alerts.Alert{a, b},
	}})
	require.NoError(t, m.recordSuccessfulDelivery(jobs[0], time.Now()))
	m.SetNotifyOnResolve(true)
	m.dispatchResolvedAlerts([]*alerts.Alert{a, a.ForDelivery(), b})
	m.dispatchResolvedAlerts([]*alerts.Alert{b, a})
	rows := quietReplayRows(t, m.GetQueue())
	require.Len(t, rows, 1)
	require.Len(t, rows[0].Alerts, 2)
	require.Equal(t, a.ID, rows[0].Alerts[0].ID)
	require.Equal(t, b.ID, rows[0].Alerts[1].ID)
}

func TestPendingRecoveryKeepsNewestResolutionAcrossDefaults(t *testing.T) {
	t.Parallel()
	now := time.Now()
	q := newQuietReplayQueue(t, t.TempDir(), &now)
	hook := WebhookConfig{ID: "ops", URL: "https://ops.example.test/hook", Service: "generic", Enabled: true}
	saved, err := json.Marshal(hook)
	require.NoError(t, err)
	hook.MinimumSeverity = "all"
	current, err := json.Marshal(hook)
	require.NoError(t, err)
	key := flightDestination("webhook_resolved", saved)
	require.Equal(t, key, flightDestination("webhook_resolved", current))
	epoch, err := q.activateDeliveryDestination(key, "original")
	require.NoError(t, err)

	first := isolationLinkedAlert("disk", "Disk space restored", now.Add(-time.Minute))
	other := isolationLinkedAlert("cpu", "CPU normal", first.StartTime)
	newest := first.Clone()
	newest.Message = "Disk space restored again"
	// Admission order decides which resolution is current, even if the
	// clock moves backwards while the first one waits in a group.
	annotateResolvedMetadata(first, now)
	annotateResolvedMetadata(newest, now.Add(-time.Hour))
	group := &QueuedNotification{
		ID: "group", Type: "webhook_resolved", Config: current, ReceiptEpoch: &epoch,
		Alerts: []*alerts.Alert{first, other},
	}
	later := &QueuedNotification{
		ID: "latest", Type: "webhook_resolved", Config: saved, ReceiptEpoch: &epoch,
		Alerts: []*alerts.Alert{newest},
	}
	require.NoError(t, q.Enqueue(group))
	require.NoError(t, q.Enqueue(later))
	ready, err := q.dropSupersededRecoveries(group)
	require.NoError(t, err)
	require.True(t, ready)
	kept := loadQuietReplay(t, q, group.ID).Alerts
	require.Len(t, kept, 1)
	require.Equal(t, other.ID, kept[0].ID)
	ready, err = q.dropSupersededRecoveries(later)
	require.NoError(t, err)
	require.True(t, ready)
	require.Equal(t, newest.Message, loadQuietReplay(t, q, later.ID).Alerts[0].Message)
}
