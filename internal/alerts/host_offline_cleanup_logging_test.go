package alerts

import (
	"maps"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rs/zerolog"
)

func TestHostOfflineCleanupDoesNotHoldAlertLockWhileLogging(t *testing.T) {
	for _, phase := range []string{"confirmed disconnect", "custom sensor expiry", "RAID expiry", "disabled native sensor expiry"} {
		t.Run(phase, func(t *testing.T) {
			m := newTestManager(t)
			host := models.Host{ID: "silent-agent", Hostname: "silent-agent"}
			resourceID := hostResourceID(host.ID)
			peer := platformConnectionSnapshot("independent-pve", "Independent PVE", ConnectionStateStale)
			for range 2 {
				m.CheckConnection(peer)
				if phase == "confirmed disconnect" {
					m.HandleHostOffline(host)
				}
			}

			m.mu.Lock()
			var retired []*Alert
			switch phase {
			case "confirmed disconnect":
				_, cpu := testNewCanonicalAlert(resourceID, canonicalMetricSpecID(resourceID, "cpu"), "metric-threshold", "cpu")
				retired = []*Alert{cpu, {ID: "disk-alert", ResourceID: resourceID + "/disk:root", Type: "disk"}}
			case "custom sensor expiry":
				retired = []*Alert{
					{ID: "custom-sensor-a", ResourceID: resourceID + "/custom:a"},
					{ID: "custom-sensor-b", ResourceID: resourceID + "/custom:b"},
				}
			case "RAID expiry":
				retired = []*Alert{
					{ID: "raid-a", ResourceID: resourceID + "/raid:a", Type: "raid"},
					{ID: "raid-b", ResourceID: resourceID + "/raid:b", Type: "raid"},
				}
			case "disabled native sensor expiry":
				m.config.DisableAllAgents = true
				retired = []*Alert{
					{ID: "native-sensor-a", ResourceID: HostNativeSensorResourceID(host.ID, "a")},
					{ID: "native-sensor-b", ResourceID: HostNativeSensorResourceID(host.ID, "b")},
				}
			}
			wantResolved := make(map[string]bool, len(retired))
			for _, alert := range retired {
				m.setActiveAlertNoLock(alert.ID, alert)
				wantResolved[alert.ID] = true
			}
			m.mu.Unlock()
			callbacks := make(chan string, len(retired))
			m.SetResolvedAlertCallback(func(alert *ResolvedAlert) { callbacks <- alert.Alert.ID })

			const diagnostic = "Alert cleared"
			count := captureTestLogs(t)
			entered, release, offlineDone := make(chan struct{}, 1), make(chan struct{}), make(chan struct{})
			testLogCapture.mu.Lock()
			testLogCapture.hook = func(level zerolog.Level, message string) {
				if level == zerolog.InfoLevel && message == diagnostic {
					select {
					case entered <- struct{}{}:
					default:
					}
					<-release
				}
			}
			testLogCapture.mu.Unlock()
			go func() {
				defer close(offlineDone)
				m.HandleHostOffline(host)
			}()
			defer func() {
				close(release)
				<-offlineDone
				testLogCapture.mu.Lock()
				testLogCapture.hook = nil
				testLogCapture.mu.Unlock()
				if got := count(zerolog.InfoLevel, diagnostic); got != len(retired) {
					t.Errorf("clear diagnostics = %d, want %d", got, len(retired))
				}
			}()
			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("host cleanup did not reach a clear diagnostic")
			}

			type snapshot struct {
				peerFiring, agentOffline, retiredStillActive bool
				resolved                                     map[string]bool
			}
			progress := make(chan snapshot, 1)
			done := make(chan struct{})
			go func() {
				defer close(done)
				m.CheckConnection(peer)
				got := snapshot{resolved: make(map[string]bool)}
				for _, alert := range m.GetActiveAlerts() {
					got.peerFiring = got.peerFiring || alert.ResourceID == peer.ID
					got.agentOffline = got.agentOffline || (alert.ResourceID == resourceID && alert.Type == HostOfflineAlertType)
					got.retiredStillActive = got.retiredStillActive || wantResolved[alert.ID]
				}
				for _, alert := range m.GetRecentlyResolved() {
					got.resolved[alert.Alert.ID] = true
				}
				progress <- got
			}()
			t.Cleanup(func() { <-done })
			select {
			case got := <-progress:
				if !got.peerFiring || got.agentOffline != (phase == "confirmed disconnect") ||
					got.retiredStillActive || !maps.Equal(got.resolved, wantResolved) {
					t.Errorf("while diagnostic blocked: %+v, want peer firing and exactly %v resolved", got, wantResolved)
				}
			case <-time.After(time.Second):
				t.Fatal("host clear diagnostic blocked unrelated connection evaluation or alert reads")
			}

			notified := make(map[string]bool, len(retired))
			for range retired {
				select {
				case id := <-callbacks:
					notified[id] = true
				case <-time.After(time.Second):
					t.Fatal("resolution callback blocked behind the diagnostic")
				}
			}
			if !maps.Equal(notified, wantResolved) {
				t.Errorf("callback IDs = %v, want %v", notified, wantResolved)
			}
		})
	}
}
