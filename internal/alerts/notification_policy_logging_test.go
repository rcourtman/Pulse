package alerts

import (
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func TestNotificationPolicyDebugDoesNotHoldAlertLock(t *testing.T) {
	for _, tc := range []struct {
		name         string
		message      string
		recovery     bool
		acknowledged bool
		replay       bool
		suppress     bool
	}{
		{
			name: "firing defers into replay", message: "Notification deferred during quiet hours",
			replay: true,
		},
		{
			name: "recovery follows deferred firing", message: "Recovery notification allowed into quiet-hours replay queue",
			recovery: true, replay: true,
		},
		{
			name: "acknowledged recovery stays suppressed", message: "Recovery notification suppressed for acknowledged alert",
			recovery: true, acknowledged: true, suppress: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := characterizationBaseConfig()
			cfg.Schedule.QuietHours = QuietHours{
				Enabled: true, Start: "01:00", End: "02:00", Timezone: "UTC",
				Days: map[string]bool{"wednesday": true},
			}
			m := newCharacterizationManager(t, cfg)
			m.mu.Lock()
			m.now = func() time.Time { return time.Date(2026, 12, 2, 1, 30, 0, 0, time.UTC) }
			m.mu.Unlock()

			peer := platformConnectionSnapshot("unrelated", "Unrelated connection", ConnectionStateStale)
			for range 2 {
				m.CheckConnection(peer)
			}
			const replayAt = "2026-12-02T02:01:00Z"
			alert := &Alert{ID: "test-alert", Type: "cpu", Level: AlertLevelWarning, Acknowledged: tc.acknowledged}
			if tc.recovery && tc.replay {
				at, err := time.Parse(time.RFC3339, replayAt)
				if err != nil {
					t.Fatal(err)
				}
				markQuietHoursNotificationReplay(alert, "non-critical", at)
			}

			count := captureTestLogs(t)
			entered, release := make(chan struct{}, 1), make(chan struct{})
			testLogCapture.mu.Lock()
			testLogCapture.hook = func(level zerolog.Level, message string) {
				if level == zerolog.DebugLevel && message == tc.message {
					select {
					case entered <- struct{}{}:
					default:
					}
					<-release
				}
			}
			testLogCapture.mu.Unlock()

			done := make(chan bool, 1)
			go func() {
				if tc.recovery {
					done <- m.ShouldSuppressResolvedNotification(alert)
				} else {
					done <- m.ShouldSuppressNotification(alert)
				}
			}()
			defer func() {
				close(release)
				if got := <-done; got != tc.suppress {
					t.Errorf("suppress = %t, want %t", got, tc.suppress)
				}
				testLogCapture.mu.Lock()
				testLogCapture.hook = nil
				testLogCapture.mu.Unlock()
				if got := count(zerolog.DebugLevel, tc.message); got != 1 {
					t.Errorf("diagnostic count = %d, want 1", got)
				}
				if got := hasQuietHoursNotificationReplay(alert); got != tc.replay {
					t.Errorf("quiet-hours replay present = %t, want %t", got, tc.replay)
				}
				if tc.replay && (alert.Metadata[MetadataQuietHoursReplayAt] != replayAt ||
					alert.Metadata[MetadataQuietHoursSuppressionReason] != "non-critical") {
					t.Errorf("quiet-hours replay metadata = %#v, want non-critical deferred until %s", alert.Metadata, replayAt)
				}
			}()

			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("notification policy did not reach diagnostic sink")
			}

			peerEvaluated := make(chan bool, 1)
			go func() {
				m.CheckConnection(peer)
				for _, active := range m.GetActiveAlerts() {
					if active.ResourceID == peer.ID {
						peerEvaluated <- true
						return
					}
				}
				peerEvaluated <- false
			}()
			select {
			case fired := <-peerEvaluated:
				if !fired {
					t.Error("unrelated connection alert did not fire")
				}
			case <-time.After(time.Second):
				t.Cleanup(func() { <-peerEvaluated })
				t.Fatal("unrelated alert evaluation blocked behind the notification policy diagnostic")
			}
		})
	}
}
