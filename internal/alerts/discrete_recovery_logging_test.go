package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rs/zerolog"
)

func TestDiscreteRecoveryDoesNotHoldAlertLockWhileLogging(t *testing.T) {
	const recoveringID = "recovering"
	for _, resource := range []struct {
		kind  string
		check func(*Manager, bool)
	}{
		{"Node", func(m *Manager, healthy bool) {
			node := models.Node{ID: recoveringID, Name: "Test node", Instance: "test"}
			node.Status = "offline"
			if healthy {
				node.Status = "online"
			}
			m.CheckNode(node)
		}},
		{"Connection", func(m *Manager, healthy bool) {
			state := ConnectionStateStale
			if healthy {
				state = ConnectionStateActive
			}
			m.CheckConnection(platformConnectionSnapshot(recoveringID, "Test connection", state))
		}},
	} {
		pendingMessage := resource.kind + " appears back online, waiting for recovery confirmation"
		confirmedMessage := resource.kind + " instance is back online"
		for _, phase := range []struct {
			name     string
			level    zerolog.Level
			message  string
			resolves bool
		}{
			{"pending", zerolog.DebugLevel, pendingMessage, false},
			{"confirmed", zerolog.InfoLevel, confirmedMessage, true},
		} {
			t.Run(resource.kind+"/"+phase.name, func(t *testing.T) {
				m := newTestManager(t)
				for range 3 {
					resource.check(m, false)
				}
				active := m.GetActiveAlerts()
				if len(active) != 1 || active[0].ResourceID != recoveringID {
					t.Fatalf("expected one active outage, got %+v", active)
				}

				resolved := make(chan string, 2)
				m.SetResolvedAlertCallback(func(alert *ResolvedAlert) {
					resolved <- alert.Alert.ResourceID
				})
				count := captureTestLogs(t)
				if phase.resolves {
					for range offlineRecoveryConfirmationsDefault - 1 {
						resource.check(m, true)
					}
				}

				other := platformConnectionSnapshot("unrelated", "Unrelated connection", ConnectionStateStale)
				for range 2 {
					m.CheckConnection(other)
				}

				entered, release := make(chan struct{}, 1), make(chan struct{})
				testLogCapture.mu.Lock()
				testLogCapture.hook = func(level zerolog.Level, message string) {
					if level == phase.level && message == phase.message {
						select {
						case entered <- struct{}{}:
						default:
						}
						<-release
					}
				}
				testLogCapture.mu.Unlock()
				recoveryDone := make(chan struct{})
				go func() {
					defer close(recoveryDone)
					resource.check(m, true)
				}()
				defer func() {
					close(release)
					<-recoveryDone
					testLogCapture.mu.Lock()
					testLogCapture.hook = nil
					testLogCapture.mu.Unlock()
					if got := count(phase.level, phase.message); got != 1 {
						t.Errorf("diagnostic count = %d, want 1", got)
					}
				}()

				select {
				case <-entered:
				case <-time.After(3 * time.Second):
					t.Fatal("recovery did not reach the diagnostic sink")
				}

				type snapshot struct {
					outage, unrelated bool
					resolutions       int
				}
				readback := make(chan snapshot, 1)
				probeDone := make(chan struct{})
				go func() {
					defer close(probeDone)
					m.CheckConnection(other)
					result := snapshot{resolutions: len(m.GetRecentlyResolved())}
					for _, alert := range m.GetActiveAlerts() {
						result.outage = result.outage || alert.ResourceID == recoveringID
						result.unrelated = result.unrelated || alert.ResourceID == other.ID
					}
					readback <- result
				}()
				// Join the probe after releasing the sink, including on failure.
				t.Cleanup(func() { <-probeDone })

				select {
				case got := <-readback:
					want := snapshot{outage: !phase.resolves, unrelated: true}
					if phase.resolves {
						want.resolutions = 1
					}
					if got != want {
						t.Errorf("state while diagnostic blocked = %+v, want %+v", got, want)
					}
				case <-time.After(time.Second):
					t.Fatal("unrelated alert evaluation or snapshot blocked behind the recovery diagnostic")
				}

				if phase.resolves {
					select {
					case id := <-resolved:
						if id != recoveringID {
							t.Errorf("resolved callback resource = %q, want %q", id, recoveringID)
						}
					case <-time.After(time.Second):
						t.Error("resolved callback blocked behind the recovery diagnostic")
					}
				}
			})
		}
	}
}
