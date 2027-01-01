package alerting

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/stretchr/testify/require"
)

// savedAlertRig is a running Pulse with one webhook, whose alert settings are
// changed through the API while an alert is open.
type savedAlertRig struct {
	t        *testing.T
	dir      string
	monitor  *monitoring.Monitor
	handlers *AlertHandlers
	received chan string
}

func newSavedAlertRig(t *testing.T, change func(*alerts.AlertConfig)) *savedAlertRig {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dir)
	rig := &savedAlertRig{t: t, dir: dir, received: make(chan string, 20)}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got struct{ Event, Level, Name string }
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		rig.received <- got.Event + " " + got.Level + " " + got.Name
	}))
	t.Cleanup(server.Close)

	saved := config.NewConfigPersistence(dir)
	settings := config.DefaultSystemSettings()
	settings.WebhookAllowedPrivateCIDRs = "127.0.0.1/32"
	require.NoError(t, saved.SaveSystemSettings(*settings))
	policy := alerts.DefaultAlertConfig()
	policy.ActivationState = alerts.ActivationActive
	policy.TimeThresholds = map[string]int{"storage": 0}
	policy.Schedule.InitialNotify = "all"
	policy.Schedule.NotifyOnResolve = true
	policy.Schedule.Grouping.Enabled = false
	change(&policy)
	require.NoError(t, saved.SaveAlertConfig(policy))
	require.NoError(t, saved.SaveWebhooks([]notifications.WebhookConfig{{ID: "hook", Name: "hook", URL: server.URL, Enabled: true,
		Template: `{"event":"{{.Event}}","level":"{{.Level}}","name":"{{.ResourceName}}"}`}}))

	monitor, err := monitoring.New(&config.Config{DataPath: dir})
	require.NoError(t, err)
	t.Cleanup(monitor.Stop)
	rig.monitor = monitor
	rig.handlers = NewAlertHandlers(nil, NewAlertMonitorWrapper(monitor), nil)
	return rig
}

func (r *savedAlertRig) request(method, path, body string) {
	r.t.Helper()
	w := httptest.NewRecorder()
	r.handlers.HandleAlerts(w, httptest.NewRequest(method, "/api/alerts/"+path, strings.NewReader(body)))
	require.Equal(r.t, http.StatusOK, w.Code, w.Body.String())
}

func (r *savedAlertRig) save(body string) {
	r.t.Helper()
	r.request(http.MethodPut, "config", body)
}

func (r *savedAlertRig) poll(usage float64) {
	r.monitor.GetAlertManager().CheckStorage(models.Storage{ID: "tank", Name: "tank", Node: "pve1", Instance: "home", Status: "available",
		Total: 1000, Used: int64(usage * 10), Free: int64(1000 - usage*10), Usage: usage})
}

func (r *savedAlertRig) expect(want string) {
	r.t.Helper()
	select {
	case got := <-r.received:
		require.Equal(r.t, want, got)
	case <-time.After(15 * time.Second):
		r.t.Fatalf("missing %q", want)
	}
	// The delivery receipt is written after the request returns.
	r.waitQueue("sending", 0)
}

func (r *savedAlertRig) waitQueue(status string, want int) {
	r.t.Helper()
	require.Eventually(r.t, func() bool {
		stats, err := r.monitor.GetNotificationManager().GetQueueStats()
		return err == nil && stats[status] == want
	}, 10*time.Second, 5*time.Millisecond, "%d %s", want, status)
}

// waitGrouped waits until an alert is in the grouping window. The alert manager
// hands it over in the background.
func (r *savedAlertRig) waitGrouped() {
	r.t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(r.dir, "notification_queue.db")+"?_pragma=busy_timeout(5000)")
	require.NoError(r.t, err)
	defer db.Close()
	require.Eventually(r.t, func() bool {
		var waiting int
		err := db.QueryRow(`SELECT COUNT(*) FROM notification_pending_firing`).Scan(&waiting)
		return err == nil && waiting == 1
	}, 10*time.Second, 5*time.Millisecond)
}

// A saved setting has to reach the running delivery side too. Otherwise the
// page shows the new choice while Pulse keeps the old one until it restarts.
func TestSavedAlertSettingsApplyToDeliveryWithoutRestart(t *testing.T) {
	const firing, recovery = "alert warning tank", "resolved warning tank"
	for _, tc := range []struct {
		name   string
		before func(*alerts.AlertConfig)
		run    func(*savedAlertRig)
	}{
		{"first notification goes to webhooks", func(c *alerts.AlertConfig) { c.Schedule.InitialNotify = "email" }, func(r *savedAlertRig) {
			r.save(`{"schedule":{"initialNotify":"webhook"}}`)
			r.poll(88)
			r.expect(firing)
		}},
		{"all-clears turned on", func(c *alerts.AlertConfig) { c.Schedule.NotifyOnResolve = false }, func(r *savedAlertRig) {
			r.poll(88)
			r.expect(firing)
			r.save(`{"schedule":{"notifyOnResolve":true}}`)
			r.poll(10)
			r.expect(recovery)
		}},
		{"grouping turned off while an alert waits", func(c *alerts.AlertConfig) {
			c.Schedule.Grouping = alerts.GroupingConfig{Enabled: true, Window: 600}
		}, func(r *savedAlertRig) {
			r.poll(88)
			r.waitGrouped()
			r.save(`{"schedule":{"grouping":{"enabled":false}}}`)
			r.expect(firing)
		}},
		{"quiet hours turned off while an alert waits", func(c *alerts.AlertConfig) {
			quiet := &c.Schedule.QuietHours
			quiet.Enabled, quiet.Start, quiet.End, quiet.Timezone = true, "00:00", "23:59", "UTC"
			quiet.Days = map[string]bool{"monday": true, "tuesday": true, "wednesday": true, "thursday": true,
				"friday": true, "saturday": true, "sunday": true}
		}, func(r *savedAlertRig) {
			r.poll(88)
			r.waitQueue("pending", 1)
			r.save(`{"schedule":{"quietHours":{"enabled":false}}}`)
			r.expect(firing)
		}},
		{"reminders turned on", func(c *alerts.AlertConfig) { c.Schedule.Cooldown = 0 }, func(r *savedAlertRig) {
			r.poll(88)
			r.expect(firing)
			r.save(`{"schedule":{"cooldown":30}}`)
			// The alert manager asks for a reminder once the cooldown has passed.
			active := r.monitor.GetAlertManager().GetActiveAlerts()
			require.Len(r.t, active, 1)
			reminder := active[0].Clone()
			reminder.Reminder = true
			r.monitor.GetNotificationManager().SendAlert(reminder)
			r.expect(firing)
		}},
		{"alerts activated with one open", func(c *alerts.AlertConfig) { c.ActivationState = alerts.ActivationPending }, func(r *savedAlertRig) {
			r.poll(88)
			r.request(http.MethodPost, "activate", "")
			r.expect(firing)
			r.poll(10)
			r.expect(recovery)
		}},
		{"alerts turned off and on while one waits", func(c *alerts.AlertConfig) {
			c.Schedule.Grouping = alerts.GroupingConfig{Enabled: true, Window: 600}
		}, func(r *savedAlertRig) {
			r.poll(88)
			r.waitGrouped()
			r.save(`{"enabled":false}`)
			r.save(`{"enabled":true,"schedule":{"grouping":{"enabled":false}}}`)
			r.expect(firing)
			r.poll(10)
			r.expect(recovery)
		}},
		{"recovery while alerts are off", func(*alerts.AlertConfig) {}, func(r *savedAlertRig) {
			r.poll(88)
			r.expect(firing)
			r.save(`{"activationState":"snoozed"}`)
			r.poll(10)
			r.waitQueue("pending", 1)
			r.save(`{"activationState":"active"}`)
			r.expect(recovery)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newSavedAlertRig(t, tc.before)
			tc.run(rig)
			rig.waitQueue("pending", 0)
			require.Empty(t, rig.received)
		})
	}
}
