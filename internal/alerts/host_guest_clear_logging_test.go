package alerts

import (
	"testing"
	"time"

	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rs/zerolog"
)

func TestHostAndGuestClearsReleaseAlertLockBeforeLogging(t *testing.T) {
	const (
		hostID          = "fixture-host"
		guestID         = "fixture-pve-fixture-node-101"
		clearMessage    = "Alert cleared"
		disabledMessage = "Cleared alert - threshold disabled"
		retunedMessage  = "Cleared alert - value now below threshold after config change"
	)
	host := models.Host{ID: hostID}
	guest := models.VM{ID: guestID}
	filesystem := hostResourceID(hostID) + "/disk:fixture"
	temperature := hostDiskTemperatureResourceID(hostID, "/dev/sda")
	guestDisk := guestID + "-disk-fixture"
	for _, tc := range []struct {
		name, resourceID, metric string
		holdMessage              string
		clear                    func(*Manager)
	}{
		{"host disk cleanup", filesystem, "disk", clearMessage, func(m *Manager) {
			m.clearHostDiskAlerts(hostID)
		}},
		{"missing host filesystem", filesystem, "disk", clearMessage, func(m *Manager) {
			m.cleanupHostDiskAlerts(host, map[string]struct{}{})
		}},
		{"disabled filesystem threshold with empty inventory", filesystem, "disk", clearMessage, func(m *Manager) {
			m.mu.Lock()
			m.config.AgentDefaults.Disk = &HysteresisThreshold{}
			m.mu.Unlock()
			m.reconcileHostFilesystemObservationGaps(host, nil)
		}},
		{"departed host temperature sensor", temperature, "diskTemperature", clearMessage, func(m *Manager) {
			m.cleanupHostDiskTemperatureAlerts(hostID, nil)
		}},
		{"excluded host temperature sensor", temperature, "diskTemperature", clearMessage, func(m *Manager) {
			m.clearHostDiskTemperatureResources(map[string]struct{}{temperature: {}})
		}},
		{"guest metric cleanup", guestID, "cpu", clearMessage, func(m *Manager) {
			m.clearGuestMetricAlerts(guestID)
		}},
		{"missing guest filesystem", guestDisk, "disk", clearMessage, func(m *Manager) {
			m.cleanupGuestDiskAlerts(guestID, nil)
		}},
		{"suppressed guest", guestID, "cpu", clearMessage, func(m *Manager) {
			m.suppressGuestAlerts(guestID)
		}},
		{"disabled guest threshold", guestID, "cpu", disabledMessage, func(m *Manager) {
			m.mu.Lock()
			m.config.GuestDefaults.CPU = &HysteresisThreshold{}
			m.mu.Unlock()
			m.ReevaluateGuestAlert(guest, guestID)
		}},
		{"retuned guest threshold", guestID, "cpu", retunedMessage, func(m *Manager) {
			m.mu.Lock()
			m.config.GuestDefaults.CPU = &HysteresisThreshold{Trigger: 99, Clear: 98}
			m.mu.Unlock()
			m.ReevaluateGuestAlert(guest, guestID)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newCharacterizationManager(t, characterizationBaseConfig())
			key, alert := testNewCanonicalAlert(tc.resourceID, canonicalMetricSpecID(tc.resourceID, tc.metric), string(alertspecs.AlertSpecKindMetricThreshold), tc.metric)
			alert.StartTime = time.Now().Add(-time.Minute)
			alert.Value = 95
			m.mu.Lock()
			m.setActiveAlertNoLock(key, alert)
			m.mu.Unlock()

			peer := platformConnectionSnapshot("independent-pve", "Independent PVE", ConnectionStateStale)
			for range 2 {
				m.CheckConnection(peer)
			}
			count := captureTestLogs(t)
			entered, release, done := make(chan struct{}, 1), make(chan struct{}), make(chan struct{})
			testLogCapture.mu.Lock()
			testLogCapture.hook = func(level zerolog.Level, msg string) {
				if level == zerolog.InfoLevel && msg == tc.holdMessage {
					select {
					case entered <- struct{}{}:
					default:
					}
					<-release
				}
			}
			testLogCapture.mu.Unlock()
			go func() {
				defer close(done)
				tc.clear(m)
			}()
			defer func() {
				close(release)
				<-done
				testLogCapture.mu.Lock()
				testLogCapture.hook = nil
				testLogCapture.mu.Unlock()
				if got := count(zerolog.InfoLevel, clearMessage); got != 1 {
					t.Errorf("clear diagnostics = %d, want 1", got)
				}
				if tc.holdMessage != clearMessage {
					if got := count(zerolog.InfoLevel, tc.holdMessage); got != 1 {
						t.Errorf("reason diagnostics = %d, want 1", got)
					}
				}
			}()

			select {
			case <-entered:
			case <-done:
				t.Fatal("cleanup returned without writing its diagnostic")
			case <-time.After(3 * time.Second):
				t.Fatal("cleanup did not reach its diagnostic")
			}
			if !m.mu.TryRLock() {
				t.Fatal("cleanup diagnostic held the shared alert lock")
			}
			m.mu.RUnlock()

			m.CheckConnection(peer)
			var peerFired bool
			for _, active := range m.GetActiveAlerts() {
				if active.ID == alert.ID {
					t.Fatal("cleared alert is still active")
				}
				peerFired = peerFired || active.ResourceID == peer.ID
			}
			if !peerFired {
				t.Fatal("eligible peer connection alert did not fire while logging was blocked")
			}
			if got := m.GetResolvedAlert(key); got == nil || !got.Alert.StartTime.Equal(alert.StartTime) {
				t.Fatalf("original alert occurrence was not resolved before its diagnostic: %+v", got)
			}
		})
	}
}
