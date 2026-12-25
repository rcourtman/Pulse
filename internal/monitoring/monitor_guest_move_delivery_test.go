package monitoring

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/stretchr/testify/require"
)

// Receivers close an incident by the ID it was opened with, so a guest that
// changes nodes must not change the ID its messages carry.
func TestRecoveryOfAGuestThatMovedNodesIsSent(t *testing.T) {
	observe := func(rig *recoveryRig, node, status string, memory float64) {
		for range 3 {
			rig.mgr.CheckGuest(models.VM{ID: "home:" + node + ":101", VMID: 101, Name: "nas", Node: node, Instance: "home", Type: "qemu",
				Status: status, CPUs: 1, Memory: models.Memory{Total: 1000, Used: int64(memory * 10), Free: int64(1000 - memory*10), Usage: memory}}, "home")
		}
	}
	for name, problem := range map[string]struct {
		status string
		memory float64
	}{"powered off": {"stopped", 0}, "memory": {"running", 90}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rig := newRecoveryRig(t)
			keys := make(chan string, 5)
			pager := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var got struct {
					Action string `json:"event_action"`
					Key    string `json:"dedup_key"`
				}
				if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
					t.Error(err)
				}
				keys <- got.Action + " " + got.Key
				w.WriteHeader(http.StatusAccepted)
			}))
			t.Cleanup(pager.Close)
			rig.nm.AddWebhook(notifications.WebhookConfig{ID: "pd", Name: "pd", URL: pager.URL, Enabled: true, Service: "pagerduty",
				CustomFields: map[string]string{"routing_key": "key"}})
			pagerKey := func(action string) string {
				select {
				case got := <-keys:
					require.Contains(t, got, action+" ")
					return got[len(action)+1:]
				case <-time.After(10 * time.Second):
					t.Fatalf("PagerDuty got no %s", action)
					return ""
				}
			}

			observe(rig, "pve1", problem.status, problem.memory)
			rig.expect("alert warning nas")
			opened := pagerKey("trigger")

			observe(rig, "pve2", problem.status, problem.memory)
			observe(rig, "pve3", problem.status, problem.memory)
			active := rig.mgr.GetActiveAlerts()
			require.Len(t, active, 1)
			require.Equal(t, "pve3", active[0].Node)
			rig.expectQuiet()

			observe(rig, "pve3", "running", 20)
			rig.expect("resolved warning nas")
			require.Equal(t, opened, pagerKey("resolve"))
			rig.expectQuiet()
		})
	}

	// The message still waiting carries the ID from before the move.
	t.Run("while its message waits", func(t *testing.T) {
		t.Parallel()
		rig := newRecoveryRig(t)
		rig.nm.SetGroupingWindow(3)
		observe(rig, "pve1", "stopped", 0)
		observe(rig, "pve2", "stopped", 0)
		rig.expect("alert warning nas")
		observe(rig, "pve2", "running", 20)
		rig.expect("resolved warning nas")
	})
}
