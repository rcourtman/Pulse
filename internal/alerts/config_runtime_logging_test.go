package alerts

import (
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func TestConfigUpdateDiagnosticsDoNotHoldAlertEvaluation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		message string
		partial bool
		value   float64
		migrate bool
	}{
		{"legacy activation", "migrating existing installation to active alert state", false, 91, true},
		{"update summary", "Alert configuration updated", false, 91, false},
		{"raise clear", "Resolving alert due to threshold change", true, 89, false},
		{"raise trigger", "Resolving alert - value now below trigger threshold after config change", false, 91, false},
		{"auto resolution", "Alert auto-resolved after configuration change", true, 89, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newCharacterizationManager(t, characterizationBaseConfig())
			const guest = "fixture-pve-fixture-node-101"
			m.checkMetric(guest, "fixture guest", "fixture-node", "fixture-pve", "vm", "cpu",
				tc.value, &HysteresisThreshold{Trigger: 80, Clear: 75}, nil)
			alertID := canonicalMetricStateID(guest, "cpu")
			original := activeAlert(t, m, alertID)
			peer := platformConnectionSnapshot("peer", "Peer connection", ConnectionStateStale)
			for range 2 {
				m.CheckConnection(peer)
			}

			resolved := make(chan string, 1)
			m.SetResolvedCallback(func(id string) {
				select {
				case resolved <- id:
				default:
				}
			})
			if tc.migrate {
				m.mu.Lock()
				m.config.ActivationState = ""
				m.mu.Unlock()
			}
			replacement := m.GetConfig()
			replacement.GuestDefaults.CPU = &HysteresisThreshold{Trigger: 95, Clear: 90}

			count := captureTestLogs(t)
			entered, release := make(chan struct{}, 1), make(chan struct{})
			testLogCapture.mu.Lock()
			testLogCapture.hook = func(level zerolog.Level, message string) {
				if level == zerolog.InfoLevel && message == tc.message {
					select {
					case entered <- struct{}{}:
					default:
					}
					<-release
				}
			}
			testLogCapture.mu.Unlock()

			saved := make(chan error, 1)
			go func() {
				if tc.partial {
					config, err := m.ApplyConfigUpdate([]byte(`{"guestDefaults":{"cpu":{"trigger":95,"clear":90}}}`))
					if err == nil && (config.GuestDefaults.CPU == nil || config.GuestDefaults.CPU.Trigger != 95) {
						t.Error("partial update did not return the applied threshold")
					}
					saved <- err
				} else {
					m.UpdateConfig(replacement)
					saved <- nil
				}
			}()
			peerDone := make(chan bool, 1)
			peerStarted := false
			defer func() {
				close(release)
				if err := <-saved; err != nil {
					t.Errorf("apply config: %v", err)
				}
				if peerStarted {
					<-peerDone
				}
				testLogCapture.mu.Lock()
				testLogCapture.hook = nil
				testLogCapture.mu.Unlock()
				if got := count(zerolog.InfoLevel, tc.message); got != 1 {
					t.Errorf("diagnostic count = %d, want 1", got)
				}
			}()

			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("config update did not reach the diagnostic")
			}

			peerStarted = true
			go func() {
				m.CheckConnection(peer)
				for _, alert := range m.GetActiveAlerts() {
					if alert.ResourceID == peer.ID {
						peerDone <- true
						return
					}
				}
				peerDone <- false
			}()
			select {
			case fired := <-peerDone:
				peerStarted = false
				if !fired {
					t.Fatal("unrelated connection alert did not fire")
				}
			case <-time.After(time.Second):
				t.Fatal("unrelated connection alert evaluation blocked behind the config diagnostic")
			}

			if got := m.GetResolvedAlert(alertID); got == nil || !got.Alert.StartTime.Equal(original.StartTime) {
				t.Fatalf("original alert occurrence not resolved before logging: %+v", got)
			}
			for _, alert := range m.GetActiveAlerts() {
				if alert.ResourceID == guest {
					t.Fatal("resolved guest alert still active")
				}
			}
			select {
			case id := <-resolved:
				if id != original.ID {
					t.Fatalf("resolution callback = %q, want %q", id, original.ID)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("resolution callback did not run while the diagnostic was held")
			}
		})
	}
}
