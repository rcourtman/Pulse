package alerts

import (
	"testing"
	"time"

	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rs/zerolog"
)

func TestConfigPolicyClearsDoNotHoldAlertEvaluationWhileLogging(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*Manager, AlertConfig) error
		seed func(*testing.T, *Manager) string
	}{
		{
			name: "disable guest offline alerts in a partial save",
			edit: func(m *Manager, _ AlertConfig) error {
				_, err := m.ApplyConfigUpdate([]byte(`{"disableAllGuestsOffline":true}`))
				return err
			},
			seed: func(t *testing.T, m *Manager) string {
				const guest = "fixture-pve-fixture-node-101"
				key, alert := testNewCanonicalAlert(guest, canonicalPoweredStateSpecID(guest), string(alertspecs.AlertSpecKindPoweredState), "powered-off")
				alert.StartTime = time.Now().Add(-time.Minute)
				m.mu.Lock()
				m.setActiveAlertNoLock(key, alert)
				m.mu.Unlock()
				return key
			},
		},
		{
			name: "mute a Docker runtime",
			edit: func(m *Manager, cfg AlertConfig) error {
				cfg.DockerMutedContainerHosts = map[string]bool{"fixture-docker": true}
				m.UpdateConfig(cfg)
				return nil
			},
			seed: seedConfigPolicyDockerUpdateAlert,
		},
		{
			name: "disable Docker update alerts",
			edit: func(m *Manager, cfg AlertConfig) error {
				cfg.DockerDefaults.UpdateAlertDelayHours = -1
				m.UpdateConfig(cfg)
				return nil
			},
			seed: seedConfigPolicyDockerUpdateAlert,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newCharacterizationManager(t, characterizationBaseConfig())
			key := tc.seed(t, m)
			original := activeAlert(t, m, key)
			peer := platformConnectionSnapshot("independent-pve", "Independent PVE", ConnectionStateStale)
			for range 2 {
				m.CheckConnection(peer)
			}

			const message = "Alert cleared"
			count := captureTestLogs(t)
			entered, release := make(chan struct{}, 1), make(chan struct{})
			testLogCapture.mu.Lock()
			testLogCapture.hook = func(level zerolog.Level, msg string) {
				if level == zerolog.InfoLevel && msg == message {
					select {
					case entered <- struct{}{}:
					default:
					}
					<-release
				}
			}
			testLogCapture.mu.Unlock()

			config := m.GetConfig()
			saved := make(chan error, 1)
			go func() { saved <- tc.edit(m, config) }()
			defer func() {
				close(release)
				if err := <-saved; err != nil {
					t.Errorf("apply alert configuration: %v", err)
				}
				testLogCapture.mu.Lock()
				testLogCapture.hook = nil
				testLogCapture.mu.Unlock()
				if got := count(zerolog.InfoLevel, message); got != 1 {
					t.Errorf("clear diagnostics = %d, want 1", got)
				}
			}()

			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("policy save did not reach its clear diagnostic")
			}
			// The log hook is reached only after the reconciliation's clear.
			// Prove no shared lock is held without depending on a timing race.
			if !m.mu.TryRLock() {
				t.Fatal("policy clear diagnostic held the shared alert lock")
			}
			m.mu.RUnlock()

			m.CheckConnection(peer)
			var peerFired bool
			for _, alert := range m.GetActiveAlerts() {
				if alert.ResourceID == original.ResourceID {
					t.Fatal("policy-cleared alert still active")
				}
				peerFired = peerFired || alert.ResourceID == peer.ID
			}
			if !peerFired {
				t.Fatal("eligible peer connection alert did not fire while logging was blocked")
			}
			if got := m.GetResolvedAlert(key); got == nil || !got.Alert.StartTime.Equal(original.StartTime) {
				t.Fatalf("original alert occurrence was not resolved before its diagnostic: %+v", got)
			}
		})
	}
}

func seedConfigPolicyDockerUpdateAlert(t *testing.T, m *Manager) string {
	host := models.DockerHost{ID: "fixture-docker", Hostname: "fixture-docker"}
	container := models.DockerContainer{ID: "fixture-container", Name: "fixture", Image: "fixture:1"}
	id := DockerContainerResourceID(host.ID, container.ID, container.Name)
	_, key, _ := seedDockerUpdateAlert(t, m, host, container, id, time.Now().Add(-48*time.Hour))
	return key
}
