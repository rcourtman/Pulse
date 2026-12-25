package notifications

import (
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// On a full disk alerts are sent directly. The receiver must still hear that
// such an alert ended, before and after there is space again, and Pulse must
// not call its delivery healthy meanwhile.
func TestAlertSentWhileNothingCanBeSavedStillGetsItsRecovery(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var got []string
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Event  string          `json:"event"`
			Alert  *alerts.Alert   `json:"alert"`
			Alerts []*alerts.Alert `json:"alerts"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		defer mu.Unlock()
		for _, alert := range append(body.Alerts, body.Alert) {
			if alert != nil {
				kind := "new "
				if body.Event == "resolved" {
					kind = "resolved "
				}
				got = append(got, kind+alert.ID)
			}
		}
	}))
	dir := t.TempDir()
	hook := WebhookConfig{ID: "hook", Name: "hook", URL: server.URL, Enabled: true, Service: "generic"}
	n := continuityManager(t, dir, hook)
	n.SetNotifyOnResolve(true)
	writable := func(on bool) {
		mode := "ON"
		if on {
			mode = "OFF"
		}
		_, err := n.GetQueue().db.Exec(`PRAGMA query_only = ` + mode)
		require.NoError(t, err)
	}
	arrives := func(want ...string) {
		t.Helper()
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			mu.Lock()
			defer mu.Unlock()
			require.Equal(c, want, got)
		}, 10*time.Second, 10*time.Millisecond)
	}
	alert := func(id string) *alerts.Alert {
		return &alerts.Alert{ID: id, Type: "raid", Level: alerts.AlertLevelCritical, ResourceName: id, Message: "Bad", StartTime: time.Now()}
	}
	resolve := func(alert *alerts.Alert) {
		n.CancelResolvedAlert(alert)
		n.SendResolvedAlert(&alerts.ResolvedAlert{Alert: alert, ResolvedTime: time.Now()})
	}
	require.True(t, n.DeliveryHealth().Healthy)

	writable(false)
	first, second, third := alert("first"), alert("second"), alert("third")
	n.SendAlert(first)
	arrives("new first")
	n.SendAlert(second)
	arrives("new first", "new second")
	n.SendAlert(third)
	arrives("new first", "new second", "new third")
	health := n.DeliveryHealth()
	require.Equal(t, DeliveryUnavailable, health.Status)
	require.Equal(t, []string{"notification_storage_unsettled"}, health.ReasonCodes)
	resolve(first)
	arrives("new first", "new second", "new third", "resolved first")

	writable(true)
	resolve(second)
	arrives("new first", "new second", "new third", "resolved first", "resolved second")
	require.Eventually(t, func() bool { return n.DeliveryHealth().Healthy }, 10*time.Second, 10*time.Millisecond)

	// The receipt is saved by now, so a restart does not lose the recovery.
	n.Stop()
	n = continuityManager(t, dir, hook)
	n.SetNotifyOnResolve(true)
	resolve(third)
	arrives("new first", "new second", "new third", "resolved first", "resolved second", "resolved third")
}
