package notifications

import (
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

// PagerDuty can accept an event and still answer too late. The incident is then
// open there, and only a resolve closes it, also after Pulse restarted.
func TestPagerDutyIncidentClosesWhenItsEventWentUnanswered(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		service string
		answers bool // false: too late, true: a refusal
		restart bool
		resolve bool
	}{
		"late answer":              {service: "pagerduty", resolve: true},
		"late answer then restart": {service: "pagerduty", restart: true, resolve: true},
		"refused event":            {service: "pagerduty", answers: true},
		"other receiver":           {service: "generic"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var fired, resolved int
			server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var event struct {
					Action string `json:"event_action"`
					Event  string `json:"event"`
				}
				_ = json.NewDecoder(r.Body).Decode(&event)
				mu.Lock()
				if event.Action == "resolve" || event.Event == "resolved" {
					resolved++
					mu.Unlock()
					w.WriteHeader(http.StatusAccepted)
					return
				}
				fired++
				mu.Unlock()
				if tc.answers {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				time.Sleep(600 * time.Millisecond)
			}))
			hook := WebhookConfig{ID: "hook", Name: "hook", URL: server.URL, Enabled: true, Service: tc.service,
				CustomFields: map[string]string{"routing_key": "key"}}
			dir := t.TempDir()
			open := func() *NotificationManager {
				n := deferredContinuityManager(t, dir, hook)
				n.webhookClient = &http.Client{Timeout: 200 * time.Millisecond}
				n.SetNotifyOnResolve(true)
				require.NoError(t, n.StartQueueProcessingWithConfiguration(true))
				return n
			}
			n := open()
			alert := &alerts.Alert{ID: "disk", Type: "disk", Level: alerts.AlertLevelCritical, ResourceName: "nas", Message: "Disk full", StartTime: time.Now()}
			n.SendAlert(alert)
			failed := func() bool {
				var audits int
				err := n.GetQueue().db.QueryRow(`SELECT COUNT(*) FROM notification_audit WHERE success = 0`).Scan(&audits)
				return err == nil && audits > 0
			}
			require.Eventually(t, failed, 10*time.Second, 10*time.Millisecond)
			if tc.restart {
				n.Stop()
				n = open()
			}
			n.CancelResolvedAlert(alert)
			n.SendResolvedAlert(&alerts.ResolvedAlert{Alert: alert, ResolvedTime: time.Now()})
			resolves := func() bool { mu.Lock(); defer mu.Unlock(); return resolved == 1 }
			if tc.resolve {
				require.Eventually(t, resolves, 10*time.Second, 10*time.Millisecond)
				return
			}
			time.Sleep(1500 * time.Millisecond)
			require.False(t, resolves(), "a receiver that never confirmed the alert got its recovery")
		})
	}
}
