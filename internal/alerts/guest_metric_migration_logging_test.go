package alerts

import (
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func TestGuestAlertMigrationDoesNotDelayPeerAlerts(t *testing.T) {
	const message = "Migrated guest alert to current node identity"
	const instance, name = "pve", "fixture-vm"
	oldID := BuildGuestKey(instance, "node1", 101)
	newID := BuildGuestKey(instance, "node2", 101)
	for _, tc := range []struct {
		name, before, after string
		metric, disabled    bool
		resolved            bool
	}{
		{name: "metric still firing", before: "running", after: "running", metric: true},
		{name: "metric threshold disabled", before: "running", after: "running", metric: true, disabled: true, resolved: true},
		{name: "guest still stopped", before: "stopped", after: "stopped"},
		{name: "guest recovered", before: "stopped", after: "running", resolved: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newCharacterizationManager(t, characterizationBaseConfig())
			oldKey, newKey := canonicalPoweredStateStateID(oldID), canonicalPoweredStateStateID(newID)
			cpu := 0.0
			if tc.metric {
				oldKey, newKey = canonicalMetricStateID(oldID, "cpu"), canonicalMetricStateID(newID, "cpu")
				cpu = 0.95
			}
			for range 2 {
				m.CheckGuest(testVM(oldID, 101, name, "node1", instance, tc.before, cpu), instance)
			}
			if err := m.AcknowledgeAlert(oldKey, "operator"); err != nil {
				t.Fatal(err)
			}
			startedAt := activeAlert(t, m, oldKey).StartTime

			peer := platformConnectionSnapshot("independent-pve", "Independent PVE", ConnectionStateStale)
			for range 2 {
				m.CheckConnection(peer)
			}
			fired := make(chan string, 2)
			m.SetAlertCallback(func(alert *Alert) { fired <- alert.ResourceID })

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

			moveDone := make(chan struct{})
			go func() {
				defer close(moveDone)
				if tc.disabled {
					m.checkMetric(newID, name, "node2", instance, "guest", "cpu", 95, nil, nil)
				} else {
					m.CheckGuest(testVM(newID, 101, name, "node2", instance, tc.after, cpu), instance)
				}
			}()
			var peerDone chan struct{}
			defer func() {
				close(release)
				<-moveDone
				if peerDone != nil {
					<-peerDone
				}
				testLogCapture.mu.Lock()
				testLogCapture.hook = nil
				testLogCapture.mu.Unlock()
				if got := count(zerolog.InfoLevel, message); got != 1 {
					t.Errorf("guest migration diagnostics = %d, want 1", got)
				}
			}()
			select {
			case <-entered:
			case <-moveDone:
				t.Fatal("guest move returned without its migration diagnostic")
			case <-time.After(3 * time.Second):
				t.Fatal("guest move did not reach its migration diagnostic")
			}

			type readback struct {
				active   []Alert
				resolved *ResolvedAlert
			}
			read := make(chan readback, 1)
			peerDone = make(chan struct{})
			go func() {
				defer close(peerDone)
				m.CheckConnection(peer)
				read <- readback{active: m.GetActiveAlerts(), resolved: m.GetResolvedAlert(newKey)}
			}()
			select {
			case got := <-read:
				var peerFired bool
				var moved *Alert
				for i, active := range got.active {
					peerFired = peerFired || active.ResourceID == peer.ID
					if active.ResourceID == oldID {
						t.Error("old guest identity still active")
					}
					if active.ID == newKey {
						moved = &got.active[i]
					}
				}
				if !peerFired {
					t.Error("eligible independent connection alert did not fire")
				}
				if tc.resolved {
					if moved != nil || got.resolved == nil {
						t.Fatalf("expected migrated occurrence to be resolved before logging: %+v", got)
					}
					moved = got.resolved.Alert
				}
				if moved == nil || moved.ResourceID != newID || !moved.StartTime.Equal(startedAt) ||
					!moved.Acknowledged || moved.AckUser != "operator" {
					t.Errorf("guest move did not preserve the original acknowledged occurrence under %q: %+v", newID, moved)
				}
			case <-time.After(time.Second):
				t.Fatal("independent connection alert blocked behind guest migration diagnostics")
			}
			select {
			case id := <-fired:
				if id != peer.ID {
					t.Errorf("alert callback fired for %q, want %q", id, peer.ID)
				}
			case <-time.After(time.Second):
				t.Fatal("independent alert callback did not run while the diagnostic was held")
			}
		})
	}
}
