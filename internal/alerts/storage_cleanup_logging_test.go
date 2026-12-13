package alerts

import (
	"maps"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rs/zerolog"
)

func TestStorageInventoryCleanupDoesNotHoldAlertLockWhileLogging(t *testing.T) {
	const (
		instance = "test-pve"
		gone     = "retired-store"
		kept     = "live-store"
		message  = "Alert cleared"
	)
	for _, tc := range []struct {
		name  string
		clear func(*Manager)
	}{
		{"removed storage", func(m *Manager) {
			m.SyncStorageAlertsForInstance(instance, []models.Storage{{ID: kept, Instance: instance}})
		}},
		{"detached pool", func(m *Manager) {
			m.CheckStorage(models.Storage{ID: gone, Name: gone, Instance: instance, Status: "active"})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestManager(t)
			m.mu.Lock()
			for _, resource := range []string{gone, kept} {
				for _, item := range []struct{ suffix, kind string }{
					{"-state", "zfs-pool-state"},
					{"-device", "zfs-device"},
				} {
					id := resource + item.suffix
					m.setActiveAlertNoLock(id, &Alert{
						ID: id, ResourceID: resource + "/zfs-pool:rpool", Type: item.kind, Instance: instance,
					})
				}
			}
			m.mu.Unlock()

			callbacks := make(chan string, 4)
			m.SetResolvedAlertCallback(func(alert *ResolvedAlert) { callbacks <- alert.Alert.ID })
			peer := platformConnectionSnapshot("peer", "Unrelated connection", ConnectionStateStale)
			for range 2 {
				m.CheckConnection(peer)
			}

			count := captureTestLogs(t)
			entered, release, cleanupDone := make(chan struct{}, 1), make(chan struct{}), make(chan struct{})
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

			go func() {
				defer close(cleanupDone)
				tc.clear(m)
			}()
			defer func() {
				close(release)
				<-cleanupDone
				testLogCapture.mu.Lock()
				testLogCapture.hook = nil
				testLogCapture.mu.Unlock()
				if got := count(zerolog.InfoLevel, message); got != 2 {
					t.Errorf("clear diagnostics = %d, want 2", got)
				}
			}()

			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("cleanup did not reach the diagnostic sink")
			}

			type snapshot struct {
				activeResources, resolvedIDs map[string]bool
			}
			readback := make(chan snapshot, 1)
			probeDone := make(chan struct{})
			go func() {
				defer close(probeDone)
				m.CheckConnection(peer)
				result := snapshot{map[string]bool{}, map[string]bool{}}
				for _, alert := range m.GetActiveAlerts() {
					result.activeResources[alert.ResourceID] = true
				}
				for _, alert := range m.GetRecentlyResolved() {
					result.resolvedIDs[alert.Alert.ID] = true
				}
				readback <- result
			}()
			t.Cleanup(func() { <-probeDone })

			wantResolved := map[string]bool{gone + "-state": true, gone + "-device": true}
			select {
			case got := <-readback:
				wantActive := map[string]bool{kept + "/zfs-pool:rpool": true, peer.ID: true}
				if !maps.Equal(got.activeResources, wantActive) || !maps.Equal(got.resolvedIDs, wantResolved) {
					t.Errorf("snapshot during slow diagnostic = %+v, want active %v and resolved %v", got, wantActive, wantResolved)
				}
			case <-time.After(time.Second):
				t.Fatal("unrelated alert evaluation or reads blocked behind storage cleanup diagnostics")
			}

			seen := map[string]bool{}
			for range wantResolved {
				select {
				case id := <-callbacks:
					seen[id] = true
				case <-time.After(time.Second):
					t.Fatal("cleanup callback blocked behind the diagnostic")
				}
			}
			if !maps.Equal(seen, wantResolved) {
				t.Errorf("resolved callback IDs = %v, want %v", seen, wantResolved)
			}
		})
	}
}
