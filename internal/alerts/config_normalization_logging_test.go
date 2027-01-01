package alerts

import (
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func TestConfigNormalizationDoesNotBlockUnrelatedAlerts(t *testing.T) {
	cases := []struct {
		name, message string
		level         zerolog.Level
		update        func(*AlertConfig)
		partial       string
		repaired      func(AlertConfig) bool
	}{
		{
			name: "guest hysteresis", message: "Invalid hysteresis: clear >= trigger, auto-fixing", level: zerolog.WarnLevel,
			update:   func(c *AlertConfig) { c.GuestDefaults.CPU = &HysteresisThreshold{Trigger: 80, Clear: 90} },
			repaired: func(c AlertConfig) bool { return c.GuestDefaults.CPU.Trigger == 80 && c.GuestDefaults.CPU.Clear == 75 },
		},
		{
			name: "docker hysteresis", message: "Invalid hysteresis: clear >= trigger, auto-fixing", level: zerolog.WarnLevel,
			partial: `{"dockerDefaults":{"cpu":{"trigger":70,"clear":80}}}`,
			repaired: func(c AlertConfig) bool {
				return c.DockerDefaults.CPU.Trigger == 70 && c.DockerDefaults.CPU.Clear == 65
			},
		},
		{
			name: "agent hysteresis", message: "Invalid hysteresis: clear >= trigger, auto-fixing", level: zerolog.WarnLevel,
			update: func(c *AlertConfig) { c.AgentDefaults.Memory = &HysteresisThreshold{Trigger: 90, Clear: 95} },
			repaired: func(c AlertConfig) bool {
				return c.AgentDefaults.Memory.Trigger == 90 && c.AgentDefaults.Memory.Clear == 85
			},
		},
		{
			name: "docker replica gap", message: "Adjusting Docker service critical gap to match warning gap", level: zerolog.WarnLevel,
			update: func(c *AlertConfig) { c.DockerDefaults.ServiceWarnGapPct, c.DockerDefaults.ServiceCritGapPct = 30, 20 },
			repaired: func(c AlertConfig) bool {
				return c.DockerDefaults.ServiceWarnGapPct == 30 && c.DockerDefaults.ServiceCritGapPct == 30
			},
		},
		{
			name: "partial update", message: "Invalid hysteresis: clear >= trigger, auto-fixing", level: zerolog.WarnLevel,
			partial: `{"agentDefaults":{"memory":{"trigger":80,"clear":95}}}`,
			repaired: func(c AlertConfig) bool {
				return c.AgentDefaults.Memory.Trigger == 80 && c.AgentDefaults.Memory.Clear == 75
			},
		},
		{
			name: "quiet hours timezone", message: "Invalid timezone in quiet hours config, disabling quiet hours", level: zerolog.ErrorLevel,
			update: func(c *AlertConfig) {
				c.Schedule.QuietHours = QuietHours{Enabled: true, Start: "22:00", End: "06:00", Timezone: "Invalid/Fixture"}
			},
			repaired: func(c AlertConfig) bool {
				return !c.Schedule.QuietHours.Enabled && c.Schedule.QuietHours.Timezone == "Invalid/Fixture"
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newCharacterizationManager(t, characterizationBaseConfig())
			peer := platformConnectionSnapshot("peer", "Peer connection", ConnectionStateStale)
			for range 2 {
				m.CheckConnection(peer)
			}
			fired := make(chan struct{}, 1)
			defer m.SubscribeAlertFiringCallback(func(alert *Alert) {
				if alert.ResourceID == peer.ID {
					fired <- struct{}{}
				}
			})()

			replacement := m.GetConfig()
			if tc.update != nil {
				tc.update(&replacement)
			}
			count := captureTestLogs(t)
			entered, release := make(chan struct{}, 1), make(chan struct{})
			testLogCapture.mu.Lock()
			testLogCapture.hook = func(level zerolog.Level, message string) {
				if level == tc.level && message == tc.message {
					select {
					case entered <- struct{}{}:
					default:
					}
					<-release
				}
			}
			testLogCapture.mu.Unlock()

			saved := make(chan struct{})
			go func() {
				defer close(saved)
				if tc.partial != "" {
					applied, err := m.ApplyConfigUpdate([]byte(tc.partial))
					if err != nil || !tc.repaired(applied) {
						t.Errorf("partial update did not return the corrected policy: %v", err)
					}
				} else {
					m.UpdateConfig(replacement)
				}
			}()

			evaluated := make(chan bool, 1)
			peerStarted := false
			defer func() {
				close(release)
				<-saved
				if peerStarted {
					<-evaluated
				}
				testLogCapture.mu.Lock()
				testLogCapture.hook = nil
				testLogCapture.mu.Unlock()
				if got := count(tc.level, tc.message); got != 1 {
					t.Errorf("normalization diagnostic count = %d, want 1", got)
				}
			}()

			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("update did not reach the normalization diagnostic")
			}

			peerStarted = true
			go func() {
				m.CheckConnection(peer)
				evaluated <- tc.repaired(m.GetConfig())
			}()
			select {
			case repaired := <-evaluated:
				peerStarted = false
				if !repaired {
					t.Fatal("corrected policy was not published before logging")
				}
			case <-time.After(time.Second):
				t.Fatal("unrelated alert evaluation blocked on the normalization diagnostic")
			}
			select {
			case <-fired:
			case <-time.After(3 * time.Second):
				t.Fatal("unrelated connection alert did not reach the firing callback")
			}
		})
	}
}
