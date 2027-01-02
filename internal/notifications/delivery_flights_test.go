package notifications

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

// hangingReceiver answers every path at once except /hang, which holds each
// request until release is called.
type hangingReceiver struct {
	url     string
	client  *http.Client
	release func()
	mu      sync.Mutex
	got     map[string][]string
}

func newHangingReceiver(t *testing.T) *hangingReceiver {
	t.Helper()
	r := &hangingReceiver{got: map[string][]string{}}
	held := make(chan struct{})
	r.release = sync.OnceFunc(func() { close(held) })
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		var msg struct {
			Event  string `json:"event"`
			Alerts []struct {
				ID string `json:"id"`
			} `json:"alerts"`
		}
		_ = json.Unmarshal(body, &msg)
		event := "new"
		if msg.Event == "resolved" {
			event = "resolved"
		}
		r.mu.Lock()
		for _, a := range msg.Alerts {
			r.got[req.URL.Path] = append(r.got[req.URL.Path], event+" "+a.ID)
		}
		r.mu.Unlock()
		if req.URL.Path == "/hang" {
			<-held
		}
	}))
	t.Cleanup(server.Close)
	r.url, r.client = server.URL, server.Client()
	return r
}

func (r *hangingReceiver) messages(path string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.got[path])
}

func (r *hangingReceiver) open(t *testing.T, dir string, hooks ...WebhookConfig) *NotificationManager {
	t.Helper()
	m := NewNotificationManagerWithDeferredQueue("", dir)
	t.Cleanup(m.Stop)
	t.Cleanup(r.release)
	m.webhookClient = r.client
	require.NoError(t, m.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
	m.SetGroupingConfig(false, 0, false, false)
	m.SetNotifyOnResolve(true)
	for _, hook := range hooks {
		m.AddWebhook(hook)
	}
	require.NoError(t, m.StartQueueProcessing())
	return m
}

func (r *hangingReceiver) hook(name string) WebhookConfig {
	return WebhookConfig{ID: name, Name: name, URL: r.url + "/" + name, Enabled: true, Service: "generic"}
}

func within(t *testing.T, limit time.Duration, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		f()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(limit):
		t.Fatalf("%s waited for the hanging receiver", what)
	}
}

func resolveLikeMonitor(m *NotificationManager, a *alerts.Alert) {
	m.CancelResolvedAlert(a)
	go m.SendResolvedAlert(&alerts.ResolvedAlert{Alert: a, ResolvedTime: time.Now()})
}

// One receiver accepts a connection and never answers. Everybody else must get
// new alerts and recoveries at once, the agent's report must not wait, and the
// slow receiver must still get its messages in order when it answers.
func TestHangingReceiverDelaysOnlyItself(t *testing.T) {
	t.Parallel()
	r := newHangingReceiver(t)
	m := r.open(t, t.TempDir(), r.hook("hang"), r.hook("fine"))
	start := time.Now().Add(-time.Minute)
	first, second := quietReplayAlert("first", alerts.AlertLevelWarning, start), quietReplayAlert("second", alerts.AlertLevelWarning, start)

	m.SendAlert(first)
	require.Eventually(t, func() bool { return len(r.messages("/hang")) == 1 && len(r.messages("/fine")) == 1 }, 5*time.Second, 5*time.Millisecond)
	m.SendAlert(second)
	require.Eventually(t, func() bool { return len(r.messages("/fine")) == 2 }, 3*time.Second, 5*time.Millisecond, "a new alert waited for the hanging receiver")
	within(t, 3*time.Second, "resolving an alert", func() { resolveLikeMonitor(m, first) })
	require.Eventually(t, func() bool { return len(r.messages("/fine")) == 3 }, 3*time.Second, 5*time.Millisecond, "a recovery waited for the hanging receiver")
	require.Equal(t, []string{"new first", "new second", "resolved first"}, r.messages("/fine"))
	require.Equal(t, []string{"new first"}, r.messages("/hang"))

	r.release()
	require.Eventually(t, func() bool { return len(r.messages("/hang")) == 3 }, 10*time.Second, 5*time.Millisecond, "the slow receiver lost a message")
	require.Equal(t, []string{"new first", "new second", "resolved first"}, r.messages("/hang"))
	require.Len(t, r.messages("/fine"), 3, "a healthy receiver got a repeat")
}

// A destination with a long backlog must not take the places of another's rows.
func TestBacklogDoesNotHideOtherDestinations(t *testing.T) {
	t.Parallel()
	r := newHangingReceiver(t)
	now := time.Now()
	q := newQuietReplayQueue(t, t.TempDir(), &now)
	add := func(id, hook string, at time.Time) {
		config, err := json.Marshal(r.hook(hook))
		require.NoError(t, err)
		require.NoError(t, q.Enqueue(&QueuedNotification{ID: id, Type: "webhook", Config: config, CreatedAt: at, Alerts: []*alerts.Alert{{ID: id}}}))
	}
	for i := range 3 * pendingPerDestination {
		add(fmt.Sprintf("backlog-%02d", i), "hang", now.Add(-time.Hour))
	}
	add("late", "fine", now)
	due, err := q.GetPending(pendingPerDestination)
	require.NoError(t, err)
	require.Len(t, due, pendingPerDestination+1)
	require.Equal(t, "backlog-00", due[0].ID, "rows of one second keep their order")
	require.Equal(t, "late", due[pendingPerDestination].ID)
}

// The firing is with the receiver when Pulse is killed. The next start sends it
// again, because nobody knows whether it arrived, and closes it when it ends.
func TestRecoveryDuringHeldSendSurvivesRestart(t *testing.T) {
	t.Parallel()
	r := newHangingReceiver(t)
	dir := t.TempDir()
	m := r.open(t, dir, r.hook("hang"))
	a := quietReplayAlert("held", alerts.AlertLevelWarning, time.Now().Add(-time.Minute))
	m.SendAlert(a)
	require.Eventually(t, func() bool { return len(r.messages("/hang")) == 1 }, 5*time.Second, 5*time.Millisecond)
	within(t, 3*time.Second, "resolving an alert", func() { resolveLikeMonitor(m, a) })
	var status string
	require.NoError(t, m.GetQueue().db.QueryRow(`SELECT status FROM notification_queue`).Scan(&status))
	require.Equal(t, "sending", status, "a kill now must find the unconfirmed send")

	// The monitor starts no stop before the manager has the recovery.
	leases := func() int {
		m.lifecycle.mu.Lock()
		defer m.lifecycle.mu.Unlock()
		return m.lifecycle.leases
	}
	require.Eventually(t, func() bool { return leases() == 1 }, 5*time.Second, time.Millisecond)

	// An orderly stop waits for the answer and records it. The recovery was not
	// queued by the kill point above, so it must be by the end of this stop.
	stopped := make(chan struct{})
	go func() { m.Stop(); close(stopped) }()
	require.Never(t, func() bool {
		select {
		case <-stopped:
			return true
		default:
			return false
		}
	}, 200*time.Millisecond, 20*time.Millisecond, "stop abandoned a send in progress")
	r.release()
	<-stopped
	r.open(t, dir, r.hook("hang"))
	require.Eventually(t, func() bool { return len(r.messages("/hang")) == 2 }, 10*time.Second, 5*time.Millisecond)
	require.Equal(t, []string{"new held", "resolved held"}, r.messages("/hang"))
}

// The same alert comes back while the message about it is still being sent. A
// late cancellation must not silence it.
func TestAlertActiveAgainKeepsItsHeldMessage(t *testing.T) {
	t.Parallel()
	now := time.Now()
	q := newQuietReplayQueue(t, t.TempDir(), &now)
	a := quietReplayAlert("back", alerts.AlertLevelWarning, now.Add(-time.Minute))
	row := &QueuedNotification{ID: "row", Type: "webhook", Config: []byte(`{}`), MaxAttempts: 3, Alerts: []*alerts.Alert{a}}
	require.NoError(t, q.Enqueue(row))
	q.occurrenceLifecycle = func(string, time.Time) alerts.NotificationOccurrenceLifecycle {
		return alerts.NotificationOccurrenceLifecycle{State: alerts.NotificationOccurrenceActive}
	}
	q.SetProcessor(func(*QueuedNotification) error {
		_, err := q.CancelByAlertOccurrence(a.ID, a.StartTime)
		require.NoError(t, err)
		return fmt.Errorf("connection refused")
	})
	q.processBatch()
	var status string
	require.NoError(t, q.db.QueryRow(`SELECT status FROM notification_queue`).Scan(&status))
	require.Equal(t, "pending", status)
}

// The alert came back and ended again while its first recovery was still with the
// receiver. That send fails, and the receiver must still hear that it is over.
func TestSecondRecoverySurvivesFailedFirstOne(t *testing.T) {
	t.Parallel()
	now := time.Now()
	q := newQuietReplayQueue(t, t.TempDir(), &now)
	a := quietReplayAlert("flapping", alerts.AlertLevelWarning, now.Add(-time.Minute))
	recovery := func(id string) *QueuedNotification {
		return &QueuedNotification{ID: id, Type: "webhook_resolved", Config: []byte(`{}`), MaxAttempts: 3, Alerts: []*alerts.Alert{a}}
	}
	require.NoError(t, q.Enqueue(recovery("first")))
	q.SetProcessor(func(notif *QueuedNotification) error {
		if notif.ID != "first" {
			return nil
		}
		_, err := q.cancelOccurrenceNotifications([]string{a.ID}, func(other *alerts.Alert) bool {
			return other.ID == a.ID && other.StartTime.Equal(a.StartTime)
		}, eventResolved)
		require.NoError(t, err)
		require.NoError(t, q.Enqueue(recovery("second")))
		return fmt.Errorf("connection refused")
	})
	q.processBatch()
	q.processBatch()
	status := func(id string) (status string) {
		require.NoError(t, q.db.QueryRow(`SELECT status FROM notification_queue WHERE id = ?`, id).Scan(&status))
		return status
	}
	require.Equal(t, "cancelled", status("first"))
	require.Equal(t, "sent", status("second"))
}

// Only the recovered alert leaves a group whose send failed.
func TestGroupKeepsActiveAlertsAfterHeldSendFails(t *testing.T) {
	t.Parallel()
	now := time.Now()
	q := newQuietReplayQueue(t, t.TempDir(), &now)
	over, stays := quietReplayAlert("over", alerts.AlertLevelWarning, now.Add(-time.Minute)), quietReplayAlert("stays", alerts.AlertLevelWarning, now.Add(-time.Minute))
	require.NoError(t, q.Enqueue(&QueuedNotification{ID: "row", DestinationID: "ops", Type: "webhook", Config: []byte(`{}`), MaxAttempts: 3, Alerts: []*alerts.Alert{over, stays}}))
	q.SetProcessor(func(*QueuedNotification) error {
		_, err := q.CancelByAlertOccurrence(over.ID, over.StartTime)
		require.NoError(t, err)
		return fmt.Errorf("connection refused")
	})
	q.processBatch()
	var status, saved, links string
	require.NoError(t, q.db.QueryRow(`SELECT status, alerts, operational_links FROM notification_queue`).Scan(&status, &saved, &links))
	require.Equal(t, "pending", status)
	require.NotContains(t, saved, `"over"`)
	require.Contains(t, saved, `"stays"`)
	require.False(t, strings.Contains(links, "record-over"), links)
}

// Retries to a receiver that hangs take half a minute each. A new alert must not
// stand behind all of them.
func TestNewAlertGoesAheadOfRepeats(t *testing.T) {
	t.Parallel()
	now := time.Now()
	q := newQuietReplayQueue(t, t.TempDir(), &now)
	add := func(id string, attempts int) {
		require.NoError(t, q.Enqueue(&QueuedNotification{ID: id, Type: "webhook", Config: []byte(`{}`), Attempts: attempts, CreatedAt: now, Alerts: []*alerts.Alert{{ID: id}}}))
	}
	for i := range pendingPerDestination + 5 {
		add(fmt.Sprintf("repeat-%02d", i), 1)
	}
	var sent []string
	q.SetProcessor(func(n *QueuedNotification) error {
		sent = append(sent, n.ID)
		if len(sent) == 1 {
			add("new", 0)
			time.Sleep(1100 * time.Millisecond)
			q.startDeliveries().Wait() // Finds the destination busy.
		}
		return nil
	})
	q.processBatch()
	q.processBatch()
	require.Equal(t, []string{"repeat-00", "new", "repeat-01"}, sent[:3])
}
