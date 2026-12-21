package alerts

import (
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func TestEscalationPublishesWhileDiagnosticIsBlocked(t *testing.T) {
	for _, tc := range []struct {
		name    string
		message string
		repeat  bool
	}{
		{"initial", "Alert escalated", false},
		{"repeat", "Critical alert escalation repeated", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestManager(t)
			now := time.Now()
			m.now = func() time.Time { return now }
			m.mu.Lock()
			m.config.Enabled = true
			m.config.ActivationState = ActivationActive
			m.config.Schedule.Escalation = EscalationConfig{
				Enabled: true, RepeatCritical: true, RepeatEvery: 10,
				Levels: []EscalationLevel{{After: 5, Notify: "webhook", DestinationIDs: []string{"webhook:pager"}}},
			}
			wantTimes := 1
			for _, id := range []string{"first", "second"} {
				alert := &Alert{
					ID: id, Level: AlertLevelCritical, StartTime: now.Add(-30 * time.Minute), LastSeen: now,
				}
				if tc.repeat {
					alert.LastEscalation = 1
					alert.EscalationTimes = []time.Time{now.Add(-20 * time.Minute)}
					wantTimes = 2
				}
				m.setActiveAlertNoLock(id, alert)
			}
			m.mu.Unlock()

			type admission struct {
				target string
				ok     bool
			}
			callbacks := make(chan admission, 2)
			m.SetEscalateCallback(func(alert *Alert, level int) {
				_, target, ok := m.PrepareEscalationNotification(alert, level)
				result := admission{ok: ok && len(target.DestinationIDs) == 1}
				if result.ok {
					result.target = target.DestinationIDs[0]
				}
				callbacks <- result
			})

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

			done := make(chan struct{})
			go func() {
				defer close(done)
				m.checkEscalations()
			}()
			defer func() {
				close(release)
				<-done
				testLogCapture.mu.Lock()
				testLogCapture.hook = nil
				testLogCapture.mu.Unlock()
				if got := count(zerolog.InfoLevel, tc.message); got != 2 {
					t.Errorf("diagnostic count = %d, want 2", got)
				}
			}()

			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("escalation did not reach the diagnostic sink")
			}

			readDone := make(chan []Alert, 1)
			go func() { readDone <- m.GetActiveAlerts() }()
			select {
			case snapshot := <-readDone:
				if len(snapshot) != 2 {
					t.Fatalf("active alerts = %d, want 2", len(snapshot))
				}
				for _, alert := range snapshot {
					if alert.LastEscalation != 1 || len(alert.EscalationTimes) != wantTimes ||
						!alert.EscalationTimes[wantTimes-1].Equal(now) {
						t.Errorf("incomplete escalation for %s: level=%d times=%v", alert.ID, alert.LastEscalation, alert.EscalationTimes)
					}
				}
			case <-time.After(time.Second):
				t.Fatal("alert snapshot blocked behind the escalation diagnostic")
			}

			for range 2 {
				select {
				case got := <-callbacks:
					if !got.ok || got.target != "webhook:pager" {
						t.Errorf("notification admission = %+v, want selected destination", got)
					}
				case <-time.After(time.Second):
					t.Fatal("escalation callback blocked behind the diagnostic")
				}
			}
		})
	}
}
