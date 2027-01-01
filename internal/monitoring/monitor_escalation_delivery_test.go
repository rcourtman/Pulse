package monitoring

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/stretchr/testify/require"
)

// Grouping is on by default. An escalation that joined the group would wait for
// the window, and would then go to the people who were already told instead of
// the ones the level names.
func TestEscalationReachesOnlyItsDestinationsWithoutWaitingForTheGroup(t *testing.T) {
	for _, tc := range []struct {
		name  string
		level alerts.EscalationLevel
		want  []string
	}{
		{"chosen destination", alerts.EscalationLevel{After: 1, Notify: "all", DestinationIDs: []string{"webhook:oncall"}}, []string{"oncall"}},
		{"chosen destination of another channel", alerts.EscalationLevel{After: 1, Notify: "email", DestinationIDs: []string{"webhook:oncall"}}, []string{"oncall"}},
		{"every destination", alerts.EscalationLevel{After: 1, Notify: "all"}, []string{"chat", "oncall"}},
		{"deleted destination", alerts.EscalationLevel{After: 1, Notify: "all", DestinationIDs: []string{"webhook:gone"}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			received := make(chan string, 10)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var got struct{ Reason string }
				if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
					t.Error(err)
				}
				received <- r.URL.Path[1:] + " " + got.Reason
			}))
			defer server.Close()
			nm := notifications.NewNotificationManagerWithDataDir("", t.TempDir())
			defer nm.Stop()
			require.NoError(t, nm.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
			for _, id := range []string{"chat", "oncall"} {
				nm.AddWebhook(notifications.WebhookConfig{ID: id, Name: id, URL: server.URL + "/" + id, Enabled: true})
			}
			nm.SetGroupingConfig(true, 600, true, false)

			mgr := alerts.NewManagerWithDataDir(t.TempDir())
			defer mgr.Stop()
			cfg := alerts.DefaultAlertConfig()
			cfg.ActivationState = alerts.ActivationActive
			cfg.TimeThresholds = map[string]int{"storage": 0}
			cfg.Schedule.Escalation = alerts.EscalationConfig{Enabled: true, Levels: []alerts.EscalationLevel{tc.level}}
			mgr.UpdateConfig(cfg)
			mgr.CheckStorage(models.Storage{ID: "tank", Name: "tank", Node: "pve1", Instance: "home", Status: "available",
				Total: 1000, Used: 990, Free: 10, Usage: 99})
			active := mgr.GetActiveAlerts()
			require.Len(t, active, 1)

			(&Monitor{alertManager: mgr, notificationMgr: nm}).handleAlertEscalated(nil, active[0].Clone(), 1)

			got := []string{}
			for range tc.want {
				select {
				case message := <-received:
					got = append(got, message)
				case <-time.After(10 * time.Second):
					t.Fatalf("escalation is missing, got %q", got)
				}
			}
			want := []string{}
			for _, destination := range tc.want {
				want = append(want, destination+" escalation")
			}
			require.ElementsMatch(t, want, got)
			// The queue holds every message of this escalation from the moment
			// it is handled, so nothing else can still be on its way.
			require.Eventually(t, func() bool {
				stats, err := nm.GetQueueStats()
				return err == nil && stats["sent"] == len(tc.want) && stats["pending"]+stats["sending"] == 0
			}, 10*time.Second, 5*time.Millisecond)
			require.Empty(t, received)
		})
	}
}

// Runs the alert manager's own minute clock, so an escalation that never
// reaches the queue, is early, or loses its reason shows here.
func TestEscalationScheduleReachesTheDeliveryQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// No worker runs, so every message stays readable in the queue.
		nm := notifications.NewNotificationManagerWithDeferredQueue("", t.TempDir())
		defer nm.Stop()
		for _, id := range []string{"chat", "oncall", "boss"} {
			nm.AddWebhook(notifications.WebhookConfig{ID: id, Name: id, URL: "https://" + id + ".example.com", Enabled: true,
				MinimumSeverity: map[string]string{"oncall": "critical", "boss": "critical"}[id]})
		}
		nm.SetGroupingWindow(0)
		mgr := alerts.NewManagerWithDataDir(t.TempDir())
		defer mgr.Stop()
		cfg := alerts.DefaultAlertConfig()
		cfg.ActivationState = alerts.ActivationActive
		cfg.TimeThresholds = map[string]int{"storage": 0}
		cfg.Schedule.InitialNotify = "email"
		cfg.Schedule.Cooldown = 0
		cfg.Schedule.Escalation = alerts.EscalationConfig{Enabled: true, RepeatCritical: true, RepeatEvery: 30, Levels: []alerts.EscalationLevel{
			{After: 15, Notify: "all", DestinationIDs: []string{"webhook:oncall"}},
			{After: 45, Notify: "all", DestinationIDs: []string{"webhook:boss"}},
		}}
		mgr.UpdateConfig(cfg)
		nm.SetInitialNotifyTarget(cfg.Schedule.InitialNotify)
		(&Monitor{alertManager: mgr, notificationMgr: nm}).wireExternalAlertCallbacks(nil)

		queued := func() map[string][]string {
			t.Helper()
			rows, err := nm.GetQueue().GetPending(100)
			require.NoError(t, err)
			got := map[string][]string{}
			for _, row := range rows {
				require.Len(t, row.Alerts, 1)
				got[row.DestinationID] = append(got[row.DestinationID], row.Alerts[0].NotificationReason)
			}
			return got
		}
		mgr.CheckStorage(models.Storage{ID: "tank", Name: "tank", Node: "pve1", Instance: "home", Status: "available",
			Total: 1000, Used: 990, Free: 10, Usage: 99})

		time.Sleep(14 * time.Minute)
		synctest.Wait()
		require.Empty(t, queued())
		time.Sleep(3 * time.Minute)
		synctest.Wait()
		require.Equal(t, map[string][]string{"webhook:oncall": {"escalation"}}, queued())
		time.Sleep(30 * time.Minute)
		synctest.Wait()
		require.Equal(t, map[string][]string{"webhook:oncall": {"escalation"}, "webhook:boss": {"escalation"}}, queued())
		time.Sleep(32 * time.Minute)
		synctest.Wait()
		require.Equal(t, map[string][]string{"webhook:oncall": {"escalation"}, "webhook:boss": {"escalation", "escalation-repeat"}}, queued())
	})
}

// A powered-off guest's alert is built anew on every poll. What it remembers,
// that it still has to be sent and which level was already sent, has to move to
// the new one. Otherwise it is never announced, or escalates every minute.
func TestEscalationOfARepolledAlert(t *testing.T) {
	for _, tc := range []struct {
		name                             string
		maintenanceEnd, maintenanceStart time.Duration // from the moment the guest goes down
	}{
		{"plain", 0, 0},
		{"raised during maintenance", time.Hour, 0},
		{"maintenance after the first message", time.Hour, 5 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				nm := notifications.NewNotificationManagerWithDeferredQueue("", t.TempDir())
				defer nm.Stop()
				for _, id := range []string{"chat", "oncall"} {
					nm.AddWebhook(notifications.WebhookConfig{ID: id, Name: id, URL: "https://" + id + ".example.com", Enabled: true})
				}
				nm.SetGroupingWindow(0)
				mgr := alerts.NewManagerWithDataDir(t.TempDir())
				defer mgr.Stop()
				cfg := alerts.DefaultAlertConfig()
				cfg.ActivationState = alerts.ActivationActive
				cfg.TimeThresholds = map[string]int{"guest": 0}
				cfg.Schedule.Cooldown = 0
				cfg.Schedule.Escalation = alerts.EscalationConfig{Enabled: true, Levels: []alerts.EscalationLevel{
					{After: 15, Notify: "all", DestinationIDs: []string{"webhook:oncall"}},
				}}
				mgr.UpdateConfig(cfg)
				starts, ends := time.Now().Add(tc.maintenanceStart), time.Now().Add(tc.maintenanceEnd)
				mgr.SetOperatorIntentContextResolver(func(string, time.Time) (alerts.OperatorIntentContext, bool) {
					return alerts.OperatorIntentContext{MaintenanceStartAt: &starts, MaintenanceEndAt: &ends}, true
				})
				(&Monitor{alertManager: mgr, notificationMgr: nm}).wireExternalAlertCallbacks(nil)

				pollFor := func(d time.Duration) {
					for range int(d / time.Minute) {
						mgr.CheckGuest(models.VM{ID: "home:pve1:101", VMID: 101, Name: "nas", Node: "pve1", Instance: "home", Type: "qemu",
							Status: "stopped"}, "home")
						time.Sleep(time.Minute)
					}
					synctest.Wait()
				}
				messages := func() map[string]int {
					t.Helper()
					rows, err := nm.GetQueue().GetPending(100)
					require.NoError(t, err)
					got := map[string]int{}
					for _, row := range rows {
						got[strings.TrimSpace(row.DestinationID+" "+row.Alerts[0].NotificationReason)]++
					}
					return got
				}
				first := map[string]int{"webhook:chat": 1, "webhook:oncall": 1}
				pollFor(3 * time.Minute)
				if tc.maintenanceStart == 0 && tc.maintenanceEnd > 0 {
					require.Empty(t, messages())
				} else {
					require.Equal(t, first, messages())
				}
				// The level counts from the end of the maintenance.
				pollFor(tc.maintenanceEnd + 10*time.Minute)
				require.Equal(t, first, messages())
				pollFor(30 * time.Minute)
				require.Equal(t, map[string]int{"webhook:chat": 1, "webhook:oncall": 1, "webhook:oncall escalation": 1}, messages())
			})
		})
	}
}
