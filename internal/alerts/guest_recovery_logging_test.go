package alerts

import (
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func TestGuestPoweredOffRecoveryDoesNotHoldAlertLockWhileLogging(t *testing.T) {
	const instance, guest, message = "pve", "fixture-vm", "Guest is now running"
	for _, node := range []string{"node1", "node2"} {
		t.Run(node, func(t *testing.T) {
			m := newCharacterizationManager(t, characterizationBaseConfig())
			stoppedID := BuildGuestKey(instance, "node1", 101)
			recoveredID := BuildGuestKey(instance, node, 101)
			stopped := testVM(stoppedID, 101, guest, "node1", instance, "stopped", 0)
			m.CheckGuest(stopped, instance)
			m.CheckGuest(stopped, instance)
			stoppedAlertID := canonicalPoweredStateStateID(stoppedID)
			assertAlertPresent(t, m, stoppedAlertID)

			peer := platformConnectionSnapshot("peer", "Peer connection", ConnectionStateStale)
			for range 2 {
				m.CheckConnection(peer)
			}
			resolved := make(chan string, 2)
			m.SetResolvedAlertCallback(func(alert *ResolvedAlert) {
				resolved <- alert.Alert.ResourceID
			})

			count := captureTestLogs(t)
			entered, release := make(chan struct{}, 1), make(chan struct{})
			testLogCapture.mu.Lock()
			testLogCapture.hook = func(level zerolog.Level, msg string) {
				if level == zerolog.InfoLevel && msg == message {
					entered <- struct{}{}
					<-release
				}
			}
			testLogCapture.mu.Unlock()

			recoveryDone := make(chan struct{})
			go func() {
				defer close(recoveryDone)
				m.CheckGuest(testVM(recoveredID, 101, guest, node, instance, "running", 0), instance)
			}()
			defer func() {
				close(release)
				<-recoveryDone
				testLogCapture.mu.Lock()
				testLogCapture.hook = nil
				testLogCapture.mu.Unlock()
				if got := count(zerolog.InfoLevel, message); got != 1 {
					t.Errorf("guest recovery diagnostic count = %d, want 1", got)
				}
			}()
			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("guest recovery did not reach the diagnostic sink")
			}

			type readback struct {
				activeIDs []string
				resolved  *ResolvedAlert
			}
			probe := make(chan readback, 1)
			recoveredAlertID := canonicalPoweredStateStateID(recoveredID)
			go func() {
				m.CheckConnection(peer)
				got := readback{resolved: m.GetResolvedAlert(recoveredAlertID)}
				for _, alert := range m.GetActiveAlerts() {
					got.activeIDs = append(got.activeIDs, alert.ResourceID)
				}
				probe <- got
			}()
			select {
			case got := <-probe:
				if len(got.activeIDs) != 1 || got.activeIDs[0] != peer.ID {
					t.Errorf("active resources while guest diagnostic blocked = %v, want only peer", got.activeIDs)
				}
				if got.resolved == nil || got.resolved.Alert == nil || got.resolved.Alert.ResourceID != recoveredID {
					t.Errorf("expected guest resolution under %q while diagnostic blocked, got %+v", recoveredID, got.resolved)
				}
			case <-time.After(time.Second):
				// Cleanup follows the deferred release even on the uncorrected implementation.
				t.Cleanup(func() { <-probe })
				t.Fatal("unrelated alert evaluation or readback blocked behind the guest recovery diagnostic")
			}
			select {
			case id := <-resolved:
				if id != recoveredID {
					t.Errorf("resolved callback resource = %q, want %q", id, recoveredID)
				}
			case <-time.After(time.Second):
				t.Error("resolved callback blocked behind the guest recovery diagnostic")
			}
		})
	}
}
