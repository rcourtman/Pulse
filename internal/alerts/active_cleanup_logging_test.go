package alerts

import (
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func TestPeriodicAlertCleanupPublishesWhileDiagnosticIsBlocked(t *testing.T) {
	const ackMessage = "Auto-acknowledging old alert"
	const ttlMessage = "Cleaning up old acknowledged alert (TTL)"
	const debugMessage = "Cleaned up stale Docker restart tracking entry"
	for _, tc := range []struct {
		name    string
		level   zerolog.Level
		message string
	}{
		{"info", zerolog.InfoLevel, ackMessage},
		{"debug", zerolog.DebugLevel, debugMessage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestManager(t)
			now := time.Now()
			stale := now.Add(-48 * time.Hour)
			ackCallback := make(chan string, 1)
			m.SetAcknowledgedCallback(func(alert *Alert, user string) {
				ackCallback <- alert.ID + ":" + user
			})
			m.mu.Lock()
			m.config.AutoAcknowledgeAfterHours = 1
			m.config.MaxAcknowledgedAgeDays = 1
			m.activeAlerts["auto"] = &Alert{ID: "auto", StartTime: now.Add(-2 * time.Hour), LastSeen: now}
			m.activeAlerts["expired"] = &Alert{ID: "expired", StartTime: stale, LastSeen: stale, Acknowledged: true, AckTime: &stale}
			m.dockerRestartTracking["old-container"] = &dockerRestartRecord{lastChecked: stale}
			m.mu.Unlock()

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
			done := make(chan struct{})
			go func() {
				defer close(done)
				m.Cleanup(24 * time.Hour)
			}()
			defer func() {
				close(release)
				<-done
				testLogCapture.mu.Lock()
				testLogCapture.hook = nil
				testLogCapture.mu.Unlock()
				for _, message := range []string{ackMessage, ttlMessage} {
					if got := count(zerolog.InfoLevel, message); got != 1 {
						t.Errorf("info diagnostic %q count = %d, want 1", message, got)
					}
				}
				if got := count(zerolog.DebugLevel, debugMessage); got != 1 {
					t.Errorf("debug diagnostic count = %d, want 1", got)
				}
			}()

			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("cleanup did not reach the diagnostic sink")
			}

			readDone := make(chan []Alert, 1)
			go func() { readDone <- m.GetActiveAlerts() }()
			select {
			case snapshot := <-readDone:
				if len(snapshot) != 1 || snapshot[0].ID != "auto" || !snapshot[0].Acknowledged ||
					snapshot[0].AckUser != "system-auto" || snapshot[0].AckTime == nil {
					t.Errorf("want only the auto-acknowledged alert, got %+v", snapshot)
				}
			case <-time.After(time.Second):
				t.Fatal("alert snapshot blocked behind the cleanup diagnostic")
			}
			select {
			case got := <-ackCallback:
				if got != "auto:system-auto" {
					t.Errorf("acknowledgement callback = %q, want auto:system-auto", got)
				}
			case <-time.After(time.Second):
				t.Fatal("acknowledgement callback blocked behind the cleanup diagnostic")
			}
		})
	}
}
