package monitoring

import (
	"database/sql"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/stretchr/testify/require"
)

// recoveryRig runs observations through the alert manager, the monitor's
// callbacks and the delivery queue to a webhook.
type recoveryRig struct {
	t        *testing.T
	mgr      *alerts.Manager
	nm       *notifications.NotificationManager
	monitor  *Monitor
	received chan string
	url      string
	dataDir  string
}

func newRecoveryRig(t *testing.T) *recoveryRig {
	t.Helper()
	rig := &recoveryRig{t: t, received: make(chan string, 20), dataDir: t.TempDir()}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got struct{ Event, Level, Name string }
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		rig.received <- got.Event + " " + got.Level + " " + got.Name
	}))
	t.Cleanup(server.Close)
	rig.url = server.URL
	rig.nm = notifications.NewNotificationManagerWithDataDir("", rig.dataDir)
	t.Cleanup(rig.nm.Stop)
	rig.nm.SetGroupingWindow(0)
	require.NoError(t, rig.nm.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
	rig.nm.AddWebhook(notifications.WebhookConfig{ID: "hook", Name: "hook", URL: server.URL, Enabled: true,
		Template: `{"event":"{{.Event}}","level":"{{.Level}}","name":"{{.ResourceName}}"}`})
	rig.mgr = alerts.NewManagerWithDataDir(t.TempDir(), alerts.WithDurableAlertStore())
	t.Cleanup(rig.mgr.Stop)
	cfg := alerts.DefaultAlertConfig()
	cfg.ActivationState = alerts.ActivationActive
	cfg.TimeThresholds = map[string]int{"storage": 0, "guest": 0}
	cfg.Schedule.MaxAlertsHour = 100
	rig.mgr.UpdateConfig(cfg)
	rig.nm.SetQuietHoursPolicyProvider(rig.mgr.QuietHoursNotificationPolicy)
	rig.nm.SetAlertHoldProvider(rig.mgr.HoldNotification)
	rig.nm.SetOccurrenceLifecycleProvider(rig.mgr.NotificationOccurrenceLifecycle)
	rig.monitor = &Monitor{alertManager: rig.mgr, notificationMgr: rig.nm}
	rig.monitor.wireExternalAlertCallbacks(nil)
	return rig
}

func (r *recoveryRig) startQuietHours() {
	cfg := r.mgr.GetConfig()
	quiet := &cfg.Schedule.QuietHours
	quiet.Enabled, quiet.Start, quiet.End, quiet.Timezone = true, "00:00", "23:59", "UTC"
	for day := range quiet.Days {
		quiet.Days[day] = true
	}
	r.mgr.UpdateConfig(cfg)
}

// endQuietHours turns quiet hours off and makes held deliveries due, as the
// clock does in the morning.
func (r *recoveryRig) endQuietHours() {
	db, err := sql.Open("sqlite", filepath.Join(r.dataDir, "notification_queue.db")+"?_pragma=busy_timeout(5000)")
	require.NoError(r.t, err)
	defer db.Close()
	require.Eventually(r.t, func() bool {
		var due int
		err := db.QueryRow(`SELECT COUNT(*) FROM notification_queue WHERE status = 'sending' OR
			(status = 'pending' AND COALESCE(next_retry_at, 0) <= ?)`, time.Now().Unix()).Scan(&due)
		return err == nil && due == 0
	}, 5*time.Second, 10*time.Millisecond)
	cfg := r.mgr.GetConfig()
	cfg.Schedule.QuietHours.Enabled = false
	r.mgr.UpdateConfig(cfg)
	_, err = db.Exec(`UPDATE notification_queue SET next_retry_at = 1 WHERE status = 'pending'`)
	require.NoError(r.t, err)
}

func (r *recoveryRig) expectQuiet() {
	r.t.Helper()
	r.waitPending(0)
	time.Sleep(500 * time.Millisecond)
	select {
	case got := <-r.received:
		r.t.Fatalf("unexpected %q", got)
	default:
	}
}

func (r *recoveryRig) storage(name string, usage float64) {
	r.mgr.CheckStorage(models.Storage{ID: name, Name: name, Node: "pve1", Instance: "home", Status: "available",
		Total: 1000, Used: int64(usage * 10), Free: int64(1000 - usage*10), Usage: usage})
}

func (r *recoveryRig) guest(status string) {
	for range 3 {
		r.mgr.CheckGuest(models.VM{ID: "home:pve1:101", VMID: 101, Name: "nas", Node: "pve1", Instance: "home", Type: "qemu",
			Status: status, CPUs: 1, Memory: models.Memory{Total: 100, Used: 10, Usage: 10}}, "home")
	}
}

func (r *recoveryRig) expect(want string) {
	r.t.Helper()
	select {
	case got := <-r.received:
		require.Equal(r.t, want, got)
	case <-time.After(10 * time.Second):
		r.t.Fatalf("missing %q", want)
	}
	// The delivery receipt is written after the request returns.
	r.waitPending(0)
}

// waitPending allows for the queue only looking for due messages every five
// seconds, on top of the grouping window that holds a message back.
func (r *recoveryRig) waitPending(want int) {
	r.t.Helper()
	require.Eventually(r.t, func() bool {
		stats, err := r.nm.GetQueueStats()
		return err == nil && stats["pending"] == want && stats["sending"] == 0
	}, 20*time.Second, 10*time.Millisecond)
}

func TestRecoveryDuringQuietHoursIsNotLost(t *testing.T) {
	t.Run("a warning sent before quiet hours is cleared when they end", func(t *testing.T) {
		t.Parallel()
		rig := newRecoveryRig(t)
		rig.storage("backups", 88)
		rig.expect("alert warning backups")
		rig.startQuietHours()
		rig.storage("backups", 50)
		rig.waitPending(1)
		time.Sleep(1500 * time.Millisecond)
		require.Empty(t, rig.received, "a warning's recovery must wait for quiet hours to end")
		rig.waitPending(1)
		rig.endQuietHours()
		rig.expect("resolved warning backups")
		rig.expectQuiet()
	})

	t.Run("only where the alert was sent", func(t *testing.T) {
		t.Parallel()
		rig := newRecoveryRig(t)
		rig.nm.AddWebhook(notifications.WebhookConfig{ID: "pager", Name: "pager", URL: rig.url + "/pager", Enabled: true,
			MinimumSeverity: "critical", Template: `{"event":"pager {{.Event}}","level":"{{.Level}}","name":"{{.ResourceName}}"}`})
		rig.storage("backups", 88)
		rig.expect("alert warning backups")
		rig.startQuietHours()
		rig.storage("backups", 50)
		rig.waitPending(1)
		rig.endQuietHours()
		rig.expect("resolved warning backups")
		rig.expectQuiet()
	})

	// "Resolved" must not be the last word on a problem that is still there.
	t.Run("a problem that is back when quiet hours end", func(t *testing.T) {
		t.Parallel()
		rig := newRecoveryRig(t)
		rig.storage("backups", 88)
		rig.expect("alert warning backups")
		rig.startQuietHours()
		rig.storage("backups", 50)
		rig.waitPending(1)
		rig.storage("backups", 92)
		rig.waitPending(2)
		rig.endQuietHours()
		require.Equal(t, "resolved warning backups", <-rig.received)
		rig.expect("alert warning backups")
		rig.expectQuiet()
	})

	t.Run("a warning that came back as critical while its recovery was held", func(t *testing.T) {
		t.Parallel()
		rig := newRecoveryRig(t)
		rig.storage("backups", 88)
		rig.expect("alert warning backups")
		rig.storage("media", 88)
		rig.expect("alert warning media")
		rig.startQuietHours()
		rig.storage("backups", 50)
		rig.storage("media", 50)
		rig.waitPending(2)
		rig.storage("backups", 97)
		require.Equal(t, "alert critical backups", <-rig.received)
		rig.waitPending(2)
		rig.endQuietHours()
		rig.expect("resolved warning media")
		rig.expectQuiet()
		rig.storage("backups", 50)
		rig.expect("resolved critical backups")
	})

	t.Run("a held warning that turns critical reaches PagerDuty at once", func(t *testing.T) {
		t.Parallel()
		rig := newRecoveryRig(t)
		severity := make(chan string, 5)
		pager := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var got struct{ Payload struct{ Severity string } }
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
				t.Error(err)
			}
			severity <- got.Payload.Severity
			w.WriteHeader(http.StatusAccepted)
		}))
		t.Cleanup(pager.Close)
		rig.nm.AddWebhook(notifications.WebhookConfig{ID: "pd", Name: "pd", URL: pager.URL, Enabled: true, Service: "pagerduty",
			CustomFields: map[string]string{"routing_key": "key"}})
		rig.startQuietHours()
		rig.storage("backups", 88)
		rig.waitPending(2)
		rig.storage("backups", 97)
		select {
		case got := <-severity:
			require.Equal(t, "critical", got)
		case <-time.After(10 * time.Second):
			t.Fatal("the critical alert waited for quiet hours to end")
		}
		rig.expect("alert critical backups")
		rig.endQuietHours()
		rig.expectQuiet()
		require.Empty(t, severity, "the held warning followed the critical alert")
	})

	t.Run("a critical alert that eases off before it clears", func(t *testing.T) {
		t.Parallel()
		rig := newRecoveryRig(t)
		rig.startQuietHours()
		rig.storage("backups", 97)
		rig.expect("alert critical backups")
		rig.storage("backups", 88)
		rig.storage("backups", 50)
		rig.expect("resolved critical backups")
	})

	// Issue 1068: nothing was sent for these, so nothing recovers in the morning.
	t.Run("a warning that comes and goes inside quiet hours", func(t *testing.T) {
		t.Parallel()
		rig := newRecoveryRig(t)
		rig.startQuietHours()
		rig.storage("backups", 88)
		rig.waitPending(1)
		rig.storage("backups", 50)
		rig.expectQuiet()
	})
}

// The last firing before a flapping hold is delivered, the next is held. When
// the guest then stays up, the firing people did see still needs its recovery.
func TestRecoveryIsSentWhenFlappingEndsUp(t *testing.T) {
	t.Parallel()
	rig := newRecoveryRig(t)
	cfg := rig.mgr.GetConfig()
	cfg.FlappingThreshold = 2
	rig.mgr.UpdateConfig(cfg)
	rig.nm.SetGroupingWindow(2)
	rig.nm.SetCooldown(30)

	rig.guest("stopped")
	rig.expect("alert warning nas")
	rig.guest("running")
	rig.waitPending(1)
	rig.guest("stopped")
	rig.waitPending(0)
	require.Empty(t, rig.received, "still down when that recovery came due")
	rig.guest("running")
	rig.expect("resolved warning nas")
}

// A guest that went down before quiet hours and came back during them owes a
// recovery to every kind of destination, not only to a plain webhook.
func TestGuestRecoveryAfterQuietHoursReachesEveryDestinationType(t *testing.T) {
	t.Parallel()
	rig := newRecoveryRig(t)
	require.NoError(t, rig.nm.DeleteWebhook("hook"))

	var mu sync.Mutex
	got := make(map[string][]string)
	record := func(destination, message string) {
		mu.Lock()
		defer mu.Unlock()
		got[destination] = append(got[destination], strings.ToLower(message))
	}
	messages := func(destination string) []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(got[destination])
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		destination := strings.Split(strings.Trim(r.URL.Path, "/"), "/")[0]
		record(destination, r.Header.Get("Title")+" "+string(body))
		w.Header().Set("Content-Type", "application/json")
		if destination == "pagerduty" {
			w.WriteHeader(http.StatusAccepted)
		}
		_, _ = io.WriteString(w, `{"ok":true,"status":1}`)
	}))
	t.Cleanup(server.Close)

	destinations := []string{"email", "apprise"}
	for _, template := range notifications.GetWebhookTemplates() {
		destinations = append(destinations, template.Service)
		rig.nm.AddWebhook(notifications.WebhookConfig{
			ID: template.Service, Name: template.Service, Service: template.Service, Enabled: true,
			URL:          server.URL + "/" + template.Service + "/hook?chat_id=1",
			Headers:      map[string]string{"routing_key": "key"},
			CustomFields: map[string]string{"app_token": "app", "user_token": "user"},
		})
	}
	require.NoError(t, rig.nm.SetAppriseConfig(notifications.AppriseConfig{
		Enabled: true, Mode: notifications.AppriseModeHTTP, ServerURL: server.URL + "/apprise", Targets: []string{"json://ops"},
	}))
	host, port := recoveryMailServer(t, func(message string) { record("email", message) })
	require.NoError(t, rig.nm.SetEmailConfig(notifications.EmailConfig{
		Enabled: true, SMTPHost: host, SMTPPort: port, From: "pulse@example.com", To: []string{"ops@example.com"},
	}))
	waitFor := func(want int) {
		t.Helper()
		for _, destination := range destinations {
			require.Eventually(t, func() bool { return len(messages(destination)) >= want }, 20*time.Second, 20*time.Millisecond,
				"%s received %d messages, want %d", destination, len(messages(destination)), want)
		}
		rig.waitPending(0)
	}

	rig.guest("stopped")
	waitFor(1)
	rig.startQuietHours()
	rig.guest("running")
	rig.waitPending(len(destinations))
	rig.endQuietHours()
	waitFor(2)
	for _, destination := range destinations {
		sent := messages(destination)
		require.Len(t, sent, 2, destination)
		require.Regexp(t, "resolve|recover", sent[1], destination)
	}
}

// recoveryMailServer accepts mail on localhost and reports each message.
func recoveryMailServer(t *testing.T, received func(string)) (string, int) {
	t.Helper()
	return refusingMailServer(t, func(string) bool { return false }, func(_ []string, message string) { received(message) })
}

// refusingMailServer tells the sender that the mailboxes picked by refuse do
// not exist.
func refusingMailServer(t *testing.T, refuse func(command string) bool, received func(accepted []string, message string)) (string, int) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				text := textproto.NewConn(conn)
				_ = text.PrintfLine("220 test")
				var accepted []string
				for {
					line, err := text.ReadLine()
					if err != nil {
						return
					}
					switch strings.ToUpper(strings.SplitN(line, " ", 2)[0]) {
					case "MAIL":
						accepted = nil
						_ = text.PrintfLine("250 ok")
					case "RCPT":
						if refuse(line) {
							_ = text.PrintfLine("550 5.1.1 no such user")
							continue
						}
						accepted = append(accepted, strings.Trim(strings.SplitN(line, ":", 2)[1], "<> "))
						_ = text.PrintfLine("250 ok")
					case "DATA":
						_ = text.PrintfLine("354 go on")
						message, err := text.ReadDotBytes()
						if err != nil {
							return
						}
						received(accepted, string(message))
						_ = text.PrintfLine("250 ok")
					case "QUIT":
						_ = text.PrintfLine("221 bye")
						return
					default:
						_ = text.PrintfLine("250 ok")
					}
				}
			}()
		}
	}()
	address := listener.Addr().(*net.TCPAddr)
	return address.IP.String(), address.Port
}
