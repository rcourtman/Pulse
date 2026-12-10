package alerts

import (
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/eventlog"
	"github.com/rs/zerolog"
)

func TestDispatchDiagnosticDoesNotHoldSharedAlertLock(t *testing.T) {
	for _, tc := range []struct {
		name    string
		level   zerolog.Level
		message string
		reason  string
		prepare func(*testing.T, *Manager, SystemAlertInput) func()
	}{
		{
			name: "flapping warning", level: zerolog.WarnLevel,
			message: "Flapping detected - suppressing alert", reason: AlertDeliveryReasonFlapping,
			prepare: func(_ *testing.T, m *Manager, input SystemAlertInput) func() {
				m.mu.Lock()
				m.config.FlappingEnabled = true
				m.config.FlappingThreshold = 2
				m.config.FlappingWindowSeconds = 300
				m.config.FlappingCooldownMinutes = 15
				// A recent prior firing. The next firing crosses the threshold.
				m.flappingHistory[SystemAlertID(input.Type)] = []time.Time{time.Now()}
				m.mu.Unlock()
				return func() { m.RaiseSystemAlert(input) }
			},
		},
		{
			name: "not activated", level: zerolog.DebugLevel,
			message: "Alert notification suppressed - not activated", reason: AlertDeliveryReasonNotificationsInactive,
			prepare: func(_ *testing.T, m *Manager, input SystemAlertInput) func() {
				m.mu.Lock()
				m.config.ActivationState = ActivationPending
				m.mu.Unlock()
				return func() { m.RaiseSystemAlert(input) }
			},
		},
		{
			name: "acknowledged redispatch", level: zerolog.DebugLevel,
			message: "Alert notification suppressed - already acknowledged", reason: AlertDeliveryReasonAcknowledged,
			prepare: func(t *testing.T, m *Manager, input SystemAlertInput) func() {
				m.RaiseSystemAlert(input)
				id := SystemAlertID(input.Type)
				if err := m.AcknowledgeAlert(id, "operator"); err != nil {
					t.Fatal(err)
				}
				return func() { m.NotifyExistingAlert(id) }
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newEventLogManager(t)
			input := SystemAlertInput{Type: "synthetic-dispatch", Level: AlertLevelWarning, Message: "Fixture condition"}
			trigger := tc.prepare(t, m, input)
			peer := platformConnectionSnapshot("independent-pve", "Independent Proxmox", ConnectionStateStale)
			peerFired := make(chan struct{}, 1)
			m.SetAlertCallback(func(*Alert) {})
			m.SubscribeAlertFiringCallback(func(a *Alert) {
				if a.ResourceID == peer.ID {
					peerFired <- struct{}{}
				}
			})
			for range 2 {
				m.CheckConnection(peer)
			}
			count := captureTestLogs(t)
			entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once
			testLogCapture.mu.Lock()
			testLogCapture.hook = func(level zerolog.Level, message string) {
				if level != tc.level || message != tc.message {
					return
				}
				block := false
				once.Do(func() { block = true })
				if block {
					close(entered)
					<-release
				}
			}
			testLogCapture.mu.Unlock()

			go func() {
				defer close(done)
				trigger()
			}()
			var peerDone chan struct{}
			defer func() {
				close(release)
				<-done
				if peerDone != nil {
					<-peerDone
				}
				testLogCapture.mu.Lock()
				testLogCapture.hook = nil
				testLogCapture.mu.Unlock()
			}()
			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("dispatch did not reach the selected diagnostic")
			}
			if got := count(tc.level, tc.message); got != 1 {
				t.Errorf("selected diagnostics before peer dispatch = %d, want 1", got)
			}

			peerDone = make(chan struct{})
			peerVisible := make(chan bool, 1)
			go func() {
				defer close(peerDone)
				m.CheckConnection(peer)
				for _, a := range m.GetActiveAlerts() {
					if a.ResourceID == peer.ID {
						peerVisible <- true
						return
					}
				}
				peerVisible <- false
			}()
			select {
			case visible := <-peerVisible:
				if !visible {
					t.Error("unrelated Proxmox check did not publish its alert")
				}
			case <-time.After(3 * time.Second):
				t.Fatal("diagnostic blocked unrelated Proxmox alert evaluation and reads")
			}
			select {
			case <-peerFired:
			case <-time.After(3 * time.Second):
				t.Fatal("unrelated Proxmox firing callback did not advance")
			}
			events := queryAlertEvents(t, m, eventlog.Filter{
				AlertID: SystemAlertID(input.Type), Types: []string{eventlog.TypeNotificationSuppressed},
			})
			if len(events) != 1 || events[0].Reason != tc.reason {
				t.Errorf("suppression evidence before diagnostic completion = %+v, want %s", events, tc.reason)
			}
		})
	}
}

// dispatchAlert is the unit-test entry for policy tests that manage the lock
// themselves. Only the production entry points exercise post-unlock logging.
func (m *Manager) dispatchAlert(alert *Alert, async bool) bool {
	var diagnostics notificationPolicyDiagnostics
	defer diagnostics.emit()
	return m.dispatchAlertLocked(alert, async, &diagnostics)
}
