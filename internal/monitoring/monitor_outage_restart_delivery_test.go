package monitoring

import (
	"database/sql"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/stretchr/testify/require"
)

// savedPulse starts Pulse from its saved settings, as a restart does, and lets
// the test decide when a failed delivery is tried again.
type savedPulse struct {
	t      *testing.T
	dir    string
	server *httptest.Server
	// down makes the oncall webhook refuse messages.
	down    atomic.Bool
	refused atomic.Int32

	mu       sync.Mutex
	received map[string][]string
}

func newSavedPulse(t *testing.T) *savedPulse {
	t.Helper()
	p := &savedPulse{t: t, dir: t.TempDir(), received: map[string][]string{}}
	t.Setenv("PULSE_DATA_DIR", p.dir)
	mustSetMockEnabled(t, false)
	p.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		destination := strings.Split(r.URL.Path, "/")[1]
		if destination == "oncall" && p.down.Load() {
			p.refused.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		p.record(destination, string(body))
	}))
	t.Cleanup(p.server.Close)

	saved := p.saved()
	settings := config.DefaultSystemSettings()
	settings.WebhookAllowedPrivateCIDRs = "127.0.0.1/32"
	require.NoError(t, saved.SaveSystemSettings(*settings))
	policy := alerts.DefaultAlertConfig()
	policy.ActivationState = alerts.ActivationActive
	policy.TimeThresholds = map[string]int{"storage": 0}
	policy.Schedule.NotifyOnResolve = true
	policy.Schedule.Grouping.Enabled = false
	require.NoError(t, saved.SaveAlertConfig(policy))
	return p
}

func (p *savedPulse) saved() *config.ConfigPersistence { return config.NewConfigPersistence(p.dir) }

func (p *savedPulse) saveWebhooks(ids ...string) {
	p.t.Helper()
	var hooks []notifications.WebhookConfig
	for _, id := range ids {
		hooks = append(hooks, notifications.WebhookConfig{ID: id, Name: id, URL: p.server.URL + "/" + id, Enabled: id != "off",
			Template: `{"event":"{{.Event}}","name":"{{.ResourceName}}"}`})
	}
	require.NoError(p.t, p.saved().SaveWebhooks(hooks))
}

func (p *savedPulse) record(destination, body string) {
	event := "firing"
	if strings.Contains(strings.ToLower(body), "resolved") {
		event = "all-clear"
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.received[destination] = append(p.received[destination], event)
}

func (p *savedPulse) expectReceived(want map[string][]string) {
	p.t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	require.Equal(p.t, want, p.received)
}

func (p *savedPulse) start() *Monitor {
	p.t.Helper()
	m, err := New(&config.Config{DataPath: p.dir})
	require.NoError(p.t, err)
	return m
}

func (p *savedPulse) poll(m *Monitor, usage float64) { p.pollStorage(m, "tank", usage) }

func (p *savedPulse) pollStorage(m *Monitor, name string, usage float64) {
	m.alertManager.CheckStorage(models.Storage{ID: name, Name: name, Node: "pve1", Instance: "home", Status: "available",
		Total: 1000, Used: int64(usage * 10), Free: int64(1000 - usage*10), Usage: usage})
}

func (p *savedPulse) queueDB() *sql.DB {
	p.t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(p.dir, "notification_queue.db")+"?_pragma=busy_timeout(5000)")
	require.NoError(p.t, err)
	return db
}

// retryIsDue stands in for the minutes until the next attempt. Call it while
// Pulse is stopped.
func (p *savedPulse) retryIsDue() {
	p.t.Helper()
	db := p.queueDB()
	defer db.Close()
	result, err := db.Exec(`UPDATE notification_queue SET next_retry_at = 1 WHERE status = 'pending'`)
	require.NoError(p.t, err)
	changed, err := result.RowsAffected()
	require.NoError(p.t, err)
	require.EqualValues(p.t, 1, changed)
}

// waitHeld waits until the due message was looked at and put off.
func (p *savedPulse) waitHeld() {
	p.t.Helper()
	db := p.queueDB()
	defer db.Close()
	require.Eventually(p.t, func() bool {
		var held int
		err := db.QueryRow(`SELECT COUNT(*) FROM notification_queue WHERE status = 'pending' AND next_retry_at > ?`,
			time.Now().Unix()).Scan(&held)
		return err == nil && held == 1
	}, 15*time.Second, 5*time.Millisecond)
}

func (p *savedPulse) waitQueue(m *Monitor, want map[string]int) {
	p.t.Helper()
	var got map[string]int
	require.Eventually(p.t, func() bool {
		stats, err := m.notificationMgr.GetQueueStats()
		if err != nil || stats["sending"] != 0 {
			return false
		}
		got = map[string]int{}
		for status := range want {
			got[status] = stats[status]
		}
		return maps.Equal(want, got)
	}, 15*time.Second, 5*time.Millisecond, "want %v", want)
}

// One alert, every kind of destination, the way a saved installation runs it:
// one destination is down when the alert fires, Pulse restarts before that
// destination is back, and the resource recovers after the restart. Everyone
// gets the alert once and its all-clear once.
func TestSavedDestinationsGetAlertAndAllClearOnceAcrossOutageAndRestart(t *testing.T) {
	p := newSavedPulse(t)
	p.saveWebhooks("chat", "oncall", "off")
	mailHost, mailPort := recoveryMailServer(t, func(message string) { p.record("email", message) })
	require.NoError(t, p.saved().SaveEmailConfig(notifications.EmailConfig{Enabled: true, SMTPHost: mailHost, SMTPPort: mailPort,
		From: "pulse@example.com", To: []string{"ops@example.com"}}))
	require.NoError(t, p.saved().SaveAppriseConfig(notifications.AppriseConfig{Enabled: true, Mode: notifications.AppriseModeHTTP,
		ServerURL: p.server.URL + "/apprise", ConfigKey: "home", TimeoutSeconds: 10}))

	p.down.Store(true)
	m := p.start()
	p.poll(m, 99)
	p.waitQueue(m, map[string]int{"sent": 3, "pending": 1})
	m.Stop()
	require.EqualValues(t, 1, p.refused.Load())

	p.down.Store(false)
	p.retryIsDue()
	m = p.start()
	defer m.Stop()
	p.poll(m, 99)
	p.waitQueue(m, map[string]int{"sent": 4, "pending": 0})
	p.poll(m, 10)
	p.waitQueue(m, map[string]int{"sent": 8, "pending": 0})

	both := []string{"firing", "all-clear"}
	p.expectReceived(map[string][]string{"chat": both, "oncall": both, "email": both, "apprise": both})
}

// A message that waited for its destination can be out of date by the time the
// destination is back. Pulse asks the alert before it sends.
func TestRetryAfterRestartAsksTheAlertFirst(t *testing.T) {
	t.Run("acknowledged", func(t *testing.T) {
		p := newSavedPulse(t)
		p.saveWebhooks("oncall")
		p.down.Store(true)
		m := p.start()
		p.poll(m, 99)
		p.waitQueue(m, map[string]int{"pending": 1})
		active := m.alertManager.GetActiveAlerts()
		require.Len(t, active, 1)
		require.NoError(t, m.alertManager.AcknowledgeAlert(active[0].ID, "ops"))
		m.Stop()

		p.down.Store(false)
		p.retryIsDue()
		m = p.start()
		defer m.Stop()
		p.waitHeld()
		p.expectReceived(map[string][]string{})

		require.NoError(t, m.alertManager.UnacknowledgeAlert(active[0].ID))
		p.waitQueue(m, map[string]int{"sent": 1, "pending": 0})
		p.expectReceived(map[string][]string{"oncall": {"firing"}})
	})
	t.Run("resolved just before Pulse died", func(t *testing.T) {
		p := newSavedPulse(t)
		p.saveWebhooks("oncall")
		p.down.Store(true)
		m := p.start()
		p.poll(m, 99)
		p.waitQueue(m, map[string]int{"pending": 1})
		// The alert is recorded as resolved, but the queue never hears of it.
		m.alertManager.SetResolvedAlertCallback(nil)
		p.poll(m, 10)
		require.Empty(t, m.alertManager.GetActiveAlerts())
		m.Stop()

		p.down.Store(false)
		p.retryIsDue()
		m = p.start()
		defer m.Stop()
		p.waitQueue(m, map[string]int{"sent": 0, "pending": 0, "cancelled": 1})
		p.expectReceived(map[string][]string{})
	})
}

func TestSavedGroupingWindowSendsOneMessageForTwoAlerts(t *testing.T) {
	p := newSavedPulse(t)
	p.saveWebhooks("chat")
	policy, err := p.saved().LoadAlertConfig()
	require.NoError(t, err)
	policy.Schedule.Grouping = alerts.GroupingConfig{Enabled: true, Window: 2}
	require.NoError(t, p.saved().SaveAlertConfig(*policy))
	m := p.start()
	defer m.Stop()
	p.pollStorage(m, "tank", 99)
	p.pollStorage(m, "backup", 99)
	p.waitQueue(m, map[string]int{"sent": 1, "pending": 0})
	p.expectReceived(map[string][]string{"chat": {"firing"}})
}

// One address is refused when the alert fires and works again by the time the
// resource recovers. An all-clear for an alert it never saw would only confuse.
func TestAllClearGoesToTheAddressesThatGotTheAlert(t *testing.T) {
	p := newSavedPulse(t)
	var refused atomic.Bool
	refused.Store(true)
	host, port := refusingMailServer(t, func(command string) bool { return refused.Load() && strings.Contains(command, "moved@") },
		func(accepted []string, message string) {
			for _, address := range accepted {
				p.record(address, message)
			}
		})
	require.NoError(t, p.saved().SaveEmailConfig(notifications.EmailConfig{Enabled: true, SMTPHost: host, SMTPPort: port,
		From: "pulse@example.com", To: []string{"ops@example.com", "moved@example.com"}}))
	m := p.start()
	p.poll(m, 99)
	p.waitQueue(m, map[string]int{"sent": 1, "pending": 0})
	m.Stop()

	refused.Store(false)
	m = p.start()
	defer m.Stop()
	p.poll(m, 10)
	p.waitQueue(m, map[string]int{"sent": 2, "pending": 0})
	p.expectReceived(map[string][]string{"ops@example.com": {"firing", "all-clear"}})
}
