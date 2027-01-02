package notifications

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

// gapReceivers stands in for webhook receivers. Only the transport is replaced:
// the manager, the saved queue, its workers and its retry timers are the real
// ones, and synctest lets hours of outage pass at once.
type gapReceivers struct {
	mu     sync.Mutex
	status map[string]int // HTTP status by receiver, 0 for refused connections.
	heard  map[string][]string
	hold   chan struct{} // If set, requests have arrived but get no answer until it is closed.
}

func newGapReceivers() *gapReceivers {
	return &gapReceivers{status: map[string]int{}, heard: map[string][]string{}}
}

func (r *gapReceivers) answer(name string, status int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.status[name] = status
}

// stall makes every receiver hang until the returned function is called.
func (r *gapReceivers) stall() (answer func()) {
	hold := make(chan struct{})
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hold = hold
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.hold = nil
		close(hold)
	}
}

// messages lists what a receiver accepted, as "new disk" or "resolved disk".
func (r *gapReceivers) messages(name string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.heard[name])
}

func (r *gapReceivers) RoundTrip(req *http.Request) (*http.Response, error) {
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	var message quietReplayReceipt
	if err := json.Unmarshal(raw, &message); err != nil {
		return nil, err
	}
	name := strings.TrimPrefix(req.URL.Path, "/")
	r.mu.Lock()
	hold := r.hold
	r.mu.Unlock()
	if hold != nil {
		<-hold
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	status, known := r.status[name]
	if !known {
		status = http.StatusOK
	}
	if status == 0 {
		return nil, syscall.ECONNREFUSED
	}
	if status < 300 {
		event := "new "
		if message.Event == "resolved" {
			event = "resolved "
		}
		for _, alert := range message.Alerts {
			r.heard[name] = append(r.heard[name], event+alert.ID)
		}
	}
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Header: http.Header{},
		Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
}

// open starts Pulse's notification manager on the saved queue in dir.
func (r *gapReceivers) open(t *testing.T, dir string, names ...string) *NotificationManager {
	t.Helper()
	m := NewNotificationManagerWithDeferredQueue("", dir)
	t.Cleanup(m.Stop)
	m.webhookClient = &http.Client{Transport: r}
	require.NoError(t, m.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
	m.SetGroupingConfig(false, 0, false, false)
	m.SetNotifyOnResolve(true)
	for _, name := range names {
		m.AddWebhook(WebhookConfig{ID: name, Name: name, URL: "http://127.0.0.1:9/" + name, Enabled: true, Service: "generic"})
	}
	require.NoError(t, m.StartQueueProcessing())
	return m
}

// gapPass lets the queue work for a while.
func gapPass(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

func gapResolve(m *NotificationManager, a *alerts.Alert) {
	if !m.CancelResolvedAlert(a) {
		m.SendResolvedAlert(&alerts.ResolvedAlert{Alert: a, ResolvedTime: time.Now()})
	}
}

func gapAlert(id string) *alerts.Alert {
	a := quietReplayAlert(id, alerts.AlertLevelWarning, time.Now())
	a.LastSeen = time.Now()
	return a
}

// One of three receivers is down when the alert fires, and Pulse is restarted
// during the outage. Nobody may miss the alert, and the receivers that already
// have it may not get it again.
func TestAlertReachesEachReceiverOnceThroughOutageAndRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, dir := newGapReceivers(), t.TempDir()
		r.answer("down", 0)
		r.answer("refuses", http.StatusBadRequest)
		m := r.open(t, dir, "fine", "down", "refuses")
		disk := gapAlert("disk")
		m.SendAlert(disk)
		gapPass(20 * time.Second)
		require.Equal(t, []string{"new disk"}, r.messages("fine"))
		require.Empty(t, r.messages("down"))

		m.Stop()
		r.answer("down", http.StatusOK)
		m = r.open(t, dir, "fine", "down", "refuses")
		gapPass(10 * time.Minute)
		require.Equal(t, []string{"new disk"}, r.messages("fine"), "a receiver that has the alert got it again")
		require.Equal(t, []string{"new disk"}, r.messages("down"), "the receiver that was down lost the alert")

		// Only receivers that know about the alert are told that it ended.
		r.answer("refuses", http.StatusOK)
		gapResolve(m, disk)
		gapPass(10 * time.Minute)
		require.Equal(t, []string{"new disk", "resolved disk"}, r.messages("fine"))
		require.Equal(t, []string{"new disk", "resolved disk"}, r.messages("down"))
		require.Empty(t, r.messages("refuses"), "a receiver heard the end of an alert it never got")
	})
}

// The alert starts and ends while a receiver is down. When it returns there is
// nothing left to say, also after a restart, but what is still wrong arrives.
func TestAlertThatEndedDuringOutageIsNotSentAfterwards(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, dir := newGapReceivers(), t.TempDir()
		r.answer("down", 0)
		m := r.open(t, dir, "fine", "down")
		over, stays := gapAlert("over"), gapAlert("stays")
		m.SendAlert(over)
		gapPass(time.Second)
		m.SendAlert(stays)
		gapPass(20 * time.Second)
		gapResolve(m, over)
		gapPass(time.Second)
		m.Stop()

		r.answer("down", http.StatusOK)
		r.open(t, dir, "fine", "down")
		gapPass(10 * time.Minute)
		require.Equal(t, []string{"new over", "new stays", "resolved over"}, r.messages("fine"))
		require.Equal(t, []string{"new stays"}, r.messages("down"))
	})
}

// The outage lasts longer than all retries. The next message that gets through
// must bring both what the receiver missed and the end of what it knew, or its
// open incident stays open for ever.
func TestRecoveryThatFailedDuringLongOutageArrivesAfterIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newGapReceivers()
		m := r.open(t, t.TempDir(), "ops")
		known, missed := gapAlert("known"), gapAlert("missed")
		m.SendAlert(known)
		gapPass(time.Second)
		r.answer("ops", http.StatusServiceUnavailable)
		m.SendAlert(missed)
		gapPass(time.Second)
		gapResolve(m, known)
		gapPass(40 * time.Minute)
		dead, err := m.GetQueue().GetDLQ(10)
		require.NoError(t, err)
		require.Len(t, dead, 2, "both messages have used up their retries")

		r.answer("ops", http.StatusOK)
		m.SendAlert(gapAlert("next"))
		gapPass(time.Minute)
		heard := r.messages("ops")
		require.Equal(t, []string{"new known", "new next"}, heard[:2])
		require.ElementsMatch(t, []string{"resolved known", "new missed"}, heard[2:])
	})
}

// A receiver refused a recovery, then the same alert fired again and got
// through. The operator now retries the failed messages. "Resolved" would close
// an incident that is still open.
func TestOperatorRetryDoesNotResolveAnAlertThatFiredAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newGapReceivers()
		m := r.open(t, t.TempDir(), "ops")
		disk, cpu := gapAlert("disk"), gapAlert("cpu")
		m.SendAlert(disk)
		gapPass(time.Second)
		m.SendAlert(cpu)
		gapPass(time.Second)
		r.answer("ops", http.StatusNotFound)
		gapResolve(m, disk)
		gapPass(time.Second)
		gapResolve(m, cpu)
		gapPass(time.Minute)
		r.answer("ops", http.StatusOK)
		m.SendAlert(gapAlert("disk"))
		gapPass(time.Minute)
		require.Equal(t, []string{"new disk", "new cpu", "new disk"}, r.messages("ops"))

		retried, err := m.GetQueue().RetryTerminalFailures()
		require.NoError(t, err)
		require.Equal(t, 2, retried)
		gapPass(time.Minute)
		require.Equal(t, []string{"new disk", "new cpu", "new disk", "resolved cpu"}, r.messages("ops"))
	})
}

// Every reminder of one alert failed on its own. An operator who fixes the
// receiver and retries must cause one message, not one for each reminder.
func TestOperatorRetrySendsOneMessagePerAlert(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newGapReceivers()
		m := r.open(t, t.TempDir(), "ops")
		r.answer("ops", http.StatusNotFound)
		disk := gapAlert("disk")
		for range 3 {
			reminder := disk.Clone()
			reminder.LastSeen, reminder.Reminder = time.Now(), true
			m.SendAlert(reminder)
			gapPass(10 * time.Minute)
		}
		m.SendAlert(gapAlert("cpu"))
		gapPass(time.Minute)
		require.Empty(t, r.messages("ops"))

		r.answer("ops", http.StatusOK)
		retried, err := m.GetQueue().RetryTerminalFailures()
		require.NoError(t, err)
		require.Equal(t, 4, retried)
		gapPass(10 * time.Minute)
		require.Equal(t, []string{"new disk", "new cpu"}, r.messages("ops"))
	})
}

// The operator dismissed the failed messages. They stay away when the receiver
// works again and after a restart.
func TestDismissedMessagesAreNeverSent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, dir := newGapReceivers(), t.TempDir()
		m := r.open(t, dir, "ops")
		r.answer("ops", http.StatusServiceUnavailable)
		m.SendAlert(gapAlert("dismissed"))
		gapPass(40 * time.Minute)
		count, err := m.GetQueue().DismissTerminalFailures()
		require.NoError(t, err)
		require.Equal(t, 1, count)
		m.Stop()

		r.answer("ops", http.StatusOK)
		m = r.open(t, dir, "ops")
		m.SendAlert(gapAlert("next"))
		gapPass(time.Minute)
		count, err = m.GetQueue().RetryTerminalFailures()
		require.NoError(t, err)
		require.Zero(t, count)
		gapPass(time.Minute)
		require.Equal(t, []string{"new next"}, r.messages("ops"))
	})
}

// Delivery is switched off while a message is on its way to the receiver, after
// the queue has handed it over. The message must wait for delivery to be on
// again, with all its retries, instead of being lost.
func TestMessageTakenWhileDeliveryIsSwitchedOffIsSentLater(t *testing.T) {
	now := time.Now()
	q := newQuietReplayQueue(t, t.TempDir(), &now)
	require.NoError(t, q.Enqueue(&QueuedNotification{ID: "taken", Type: "webhook", Config: []byte(`{}`), MaxAttempts: 2, Attempts: 1, Alerts: []*alerts.Alert{{ID: "disk"}}}))
	off := &NotificationManager{enabled: false}
	q.SetProcessor(func(n *QueuedNotification) error {
		q.setPaused(true)
		return off.ProcessQueuedNotification(n)
	})
	q.processBatch()
	q.processBatch()

	sent := 0
	q.SetProcessor(func(n *QueuedNotification) error {
		if sent++; sent == 1 {
			require.Equal(t, 2, n.Attempts, "waiting used up a retry")
		}
		return nil
	})
	q.processBatch()
	require.Zero(t, sent, "sent while delivery is off")
	q.setPaused(false)
	q.processBatch()
	require.Equal(t, 1, sent)
}

// The disk is full, so an alert goes out directly, to a slow receiver. It ends
// before the receiver answers. The receiver must still hear that it ended.
func TestDirectAlertThatEndsDuringItsSendGetsItsRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newGapReceivers()
		m := r.open(t, t.TempDir(), "ops")
		_, err := m.GetQueue().db.Exec(`PRAGMA query_only = ON`)
		require.NoError(t, err)
		answer := r.stall()
		disk := gapAlert("disk")
		m.SendAlert(disk)
		synctest.Wait()
		m.CancelResolvedAlert(disk)
		go m.SendResolvedAlert(&alerts.ResolvedAlert{Alert: disk, ResolvedTime: time.Now()})
		synctest.Wait()
		answer()
		gapPass(time.Second)
		require.Equal(t, []string{"new disk", "resolved disk"}, r.messages("ops"))
	})
}

// Recovery messages are switched off while some wait for a receiver that is
// down. They must not arrive later, but a waiting alert must.
func TestSwitchingRecoveriesOffDropsOnlyWaitingRecoveries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newGapReceivers()
		m := r.open(t, t.TempDir(), "ops")
		over := gapAlert("over")
		m.SendAlert(over)
		gapPass(time.Second)
		r.answer("ops", 0)
		gapResolve(m, over)
		gapPass(time.Second)
		m.SendAlert(gapAlert("stays"))
		gapPass(time.Second)
		m.SetNotifyOnResolve(false)
		r.answer("ops", http.StatusOK)
		gapPass(10 * time.Minute)
		require.Equal(t, []string{"new over", "new stays"}, r.messages("ops"))
	})
}

// Messages wait for a slow receiver. While the first is being sent, an alert in
// the others ends and one message is postponed. What the queue read before that
// send is out of date by the time it reaches them.
func TestAlertThatEndsBehindASlowSendIsNotSent(t *testing.T) {
	now := time.Now()
	q := newQuietReplayQueue(t, t.TempDir(), &now)
	add := func(id string, batch ...*alerts.Alert) {
		require.NoError(t, q.Enqueue(&QueuedNotification{ID: id, Type: "webhook", Config: []byte(`{}`), CreatedAt: now, Alerts: batch}))
	}
	alert := func(id string) *alerts.Alert { return &alerts.Alert{ID: id, StartTime: now} }
	ends := alert("ends")
	add("slow", alert("first"))
	add("ends", ends)
	add("group", ends, alert("stays"))
	var sent []string
	q.SetProcessor(func(n *QueuedNotification) error {
		if n.ID == "slow" {
			_, err := q.CancelByAlertOccurrence(ends.ID, ends.StartTime)
			require.NoError(t, err)
			_, err = q.db.Exec(`UPDATE notification_queue SET next_retry_at = ? WHERE id = 'group'`, now.Add(time.Hour).Unix())
			require.NoError(t, err)
		}
		for _, a := range n.Alerts {
			sent = append(sent, a.ID)
		}
		return nil
	})
	q.processBatch()
	require.Equal(t, []string{"first"}, sent)
	_, err := q.db.Exec(`UPDATE notification_queue SET next_retry_at = NULL WHERE id = 'group'`)
	require.NoError(t, err)
	q.processBatch()
	require.Equal(t, []string{"first", "stays"}, sent)
}

// An alert ended and came back while its messages waited together. If "resolved"
// arrives last, the receiver closes a problem that is still there.
func TestWaitingRecoveryIsSentBeforeTheAlertThatCameBack(t *testing.T) {
	now := time.Now()
	q := newQuietReplayQueue(t, t.TempDir(), &now)
	add := func(kind string, id string, start time.Time) {
		require.NoError(t, q.Enqueue(&QueuedNotification{ID: kind + " " + id, Type: kind, Config: []byte(`{}`), CreatedAt: now,
			Alerts: []*alerts.Alert{{ID: id, StartTime: start}}}))
	}
	add("webhook", "other", now)
	add("webhook", "disk", now)
	add("webhook_resolved", "cpu", now.Add(-time.Hour))
	add("webhook_resolved", "disk", now.Add(-time.Hour))
	var sent []string
	q.SetProcessor(func(n *QueuedNotification) error {
		sent = append(sent, n.ID)
		return nil
	})
	q.processBatch()
	require.Len(t, sent, 4)
	require.Less(t, slices.Index(sent, "webhook_resolved disk"), slices.Index(sent, "webhook disk"))
	require.Equal(t, "webhook other", sent[0], "an unrelated alert lost its place")
}

// Alerts raised while a receiver is busy, and a backlog larger than one batch,
// follow at once. Waiting for the next poll each time would hold back a large
// outage's alerts for minutes.
func TestAlertsBehindABusyReceiverFollowWithoutAPoll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q, err := NewNotificationQueue(t.TempDir())
		require.NoError(t, err)
		defer func() { _ = q.Stop() }()
		add := func(id string) {
			require.NoError(t, q.Enqueue(&QueuedNotification{ID: id, Type: "webhook", Config: []byte(`{}`), Alerts: []*alerts.Alert{{ID: id}}}))
		}
		sent := make(chan string, 3*pendingPerDestination)
		busy := make(chan struct{})
		release := sync.OnceFunc(func() { close(busy) })
		defer release()
		q.installProcessor(func(n *QueuedNotification) error {
			if n.ID == "first" {
				<-busy
			}
			sent <- n.ID
			return nil
		})
		start := time.Now()
		add("first")
		synctest.Wait()
		add("raised meanwhile")
		synctest.Wait()
		release()
		synctest.Wait()
		require.Len(t, sent, 2)

		q.setPaused(true)
		for i := range 2*pendingPerDestination + 5 {
			add(string(rune('A' + i)))
		}
		q.setPaused(false)
		synctest.Wait()
		require.Len(t, sent, 2+2*pendingPerDestination+5)
		require.True(t, time.Now().Equal(start), "messages waited for a poll")
	})
}

// Mail that waits for a mail server that was replaced must not hold up mail for
// the new one, which goes to the same people.
func TestReplacedMailServerDoesNotHoldUpTheNewOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q, err := NewNotificationQueue(t.TempDir())
		require.NoError(t, err)
		defer func() { _ = q.Stop() }()
		add := func(host string) {
			config, err := json.Marshal(EmailConfig{Enabled: true, SMTPHost: host, SMTPPort: 25, From: "pulse@example.test", To: []string{"ops@example.test"}})
			require.NoError(t, err)
			require.NoError(t, q.Enqueue(&QueuedNotification{ID: host, Type: "email", Config: config, Alerts: []*alerts.Alert{{ID: host}}}))
		}
		sent := make(chan string, 2)
		hangs := make(chan struct{})
		release := sync.OnceFunc(func() { close(hangs) })
		defer release()
		q.installProcessor(func(n *QueuedNotification) error {
			if n.ID == "old.example.test" {
				<-hangs
			}
			sent <- n.ID
			return nil
		})
		add("old.example.test")
		synctest.Wait()
		add("new.example.test")
		synctest.Wait()
		require.Len(t, sent, 1)
		require.Equal(t, "new.example.test", <-sent)
		release()
		synctest.Wait()
		require.Equal(t, "old.example.test", <-sent)
	})
}
