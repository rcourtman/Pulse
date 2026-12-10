package alerts

import (
	"maps"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
	"github.com/rs/zerolog"
)

func TestRecoveryCleanupDoesNotHoldAlertLockWhileLogging(t *testing.T) {
	for _, tc := range []struct {
		name      string
		cleanup   func(*Manager, recovery.ProtectionRollup, map[string]GuestLookup, map[string][]GuestLookup)
		isCleared func(Alert) bool
	}{
		{
			name: "removed snapshot",
			cleanup: func(m *Manager, _ recovery.ProtectionRollup, _ map[string]GuestLookup, _ map[string][]GuestLookup) {
				m.CheckSnapshotsForInstance("east", nil, nil)
			},
			isCleared: func(a Alert) bool { return a.Type == "snapshot-age" && a.Instance == "east" },
		},
		{
			name: "removed backup subject",
			cleanup: func(m *Manager, keep recovery.ProtectionRollup, guests map[string]GuestLookup, byVMID map[string][]GuestLookup) {
				m.CheckBackups([]recovery.ProtectionRollup{keep}, guests, byVMID)
			},
			isCleared: func(a Alert) bool { return a.Type == "backup-age" && a.Instance == "east" },
		},
		{
			name: "empty backup roster",
			cleanup: func(m *Manager, _ recovery.ProtectionRollup, _ map[string]GuestLookup, _ map[string][]GuestLookup) {
				m.CheckBackups(nil, nil, nil)
			},
			isCleared: func(a Alert) bool { return a.Type == "backup-age" },
		},
		{
			name: "disable both policies on save",
			cleanup: func(m *Manager, _ recovery.ProtectionRollup, _ map[string]GuestLookup, _ map[string][]GuestLookup) {
				cfg := m.GetConfig()
				cfg.BackupDefaults.Enabled = false
				cfg.SnapshotDefaults.Enabled = false
				m.UpdateConfig(cfg)
			},
			isCleared: func(Alert) bool { return true },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := backupDateManager(t)
			cfg := m.GetConfig()
			cfg.SnapshotDefaults = SnapshotAlertConfig{Enabled: true, WarningDays: 7, CriticalDays: 14}
			m.UpdateConfig(cfg)

			east, guests, byVMID := backupDateFixture("pve")
			west := east
			west.RollupID = "res:west"
			west.SubjectRef = &recovery.ExternalRef{Type: "proxmox-vm", ID: "west:pve:101", Namespace: "west", Name: "western-db", Class: "pve"}
			g := guests["east:pve:101"]
			g.ResourceID, g.Instance, g.Name = "west:pve:101", "west", "western-db"
			guests[g.ResourceID] = g
			byVMID["101"] = append(byVMID["101"], g)
			m.CheckBackups([]recovery.ProtectionRollup{east, west}, guests, byVMID)

			snapshot, _ := snapshotDateFixture("qemu")
			m.CheckSnapshotsForInstance("east", []models.GuestSnapshot{snapshot}, guests)
			snapshot.ID, snapshot.Instance = "west-pve-101-weekly", "west"
			m.CheckSnapshotsForInstance("west", []models.GuestSnapshot{snapshot}, guests)

			initial := m.GetActiveAlerts()
			if len(initial) != 4 {
				t.Fatalf("fixture needs two backups and two snapshots, got %d alerts: %+v", len(initial), initial)
			}
			wantActive, wantResolved := map[string]bool{}, map[string]bool{}
			for _, a := range initial {
				if tc.isCleared(a) {
					wantResolved[a.ID] = true
				} else {
					wantActive[a.ID] = true
				}
			}
			if len(wantResolved) == 0 {
				t.Fatal("fixture needs an occurrence to resolve")
			}

			callbacks := make(chan string, len(initial))
			m.SetResolvedAlertCallback(func(alert *ResolvedAlert) { callbacks <- alert.Alert.ID })
			peer := platformConnectionSnapshot("independent", "Independent connection", ConnectionStateStale)
			for range 2 {
				m.CheckConnection(peer)
			}
			const message = "Alert cleared"
			count := captureTestLogs(t)
			entered, release, cleanupDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var gate sync.Once
			testLogCapture.mu.Lock()
			testLogCapture.hook = func(level zerolog.Level, msg string) {
				if level == zerolog.InfoLevel && msg == message {
					gate.Do(func() { close(entered) })
					<-release
				}
			}
			testLogCapture.mu.Unlock()
			go func() {
				defer close(cleanupDone)
				tc.cleanup(m, west, guests, byVMID)
			}()
			var probeDone chan struct{}
			defer func() {
				close(release)
				<-cleanupDone
				if probeDone != nil {
					<-probeDone
				}
				testLogCapture.mu.Lock()
				testLogCapture.hook = nil
				testLogCapture.mu.Unlock()
				if got := count(zerolog.InfoLevel, message); got != len(wantResolved) {
					t.Errorf("clear diagnostics = %d, want %d", got, len(wantResolved))
				}
			}()

			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("recovery cleanup did not reach its synchronous diagnostic")
			}

			type readback struct {
				peer             bool
				active, resolved map[string]bool
				resolvedCount    int
			}
			progress := make(chan readback, 1)
			probeDone = make(chan struct{})
			go func() {
				defer close(probeDone)
				m.CheckConnection(peer)
				got := readback{active: map[string]bool{}, resolved: map[string]bool{}}
				for _, a := range m.GetActiveAlerts() {
					if a.ResourceID == peer.ID {
						got.peer = true
					} else {
						got.active[a.ID] = true
					}
				}
				resolved := m.GetRecentlyResolved()
				got.resolvedCount = len(resolved)
				for _, a := range resolved {
					got.resolved[a.ID] = true
				}
				progress <- got
			}()
			select {
			case got := <-progress:
				if !got.peer || !maps.Equal(got.active, wantActive) || !maps.Equal(got.resolved, wantResolved) || got.resolvedCount != len(wantResolved) {
					t.Fatalf("readback while log held = %+v; want peer and active %v, resolved once %v", got, wantActive, wantResolved)
				}
			case <-time.After(time.Second):
				t.Fatal("unrelated connection alert evaluation and active reads blocked behind recovery cleanup diagnostic")
			}
			seen := map[string]bool{}
			for range wantResolved {
				select {
				case id := <-callbacks:
					seen[id] = true
				case <-time.After(time.Second):
					t.Fatal("recovery resolution callback did not arrive while the diagnostic was held")
				}
			}
			if !maps.Equal(seen, wantResolved) {
				t.Errorf("resolved callback IDs = %v, want %v", seen, wantResolved)
			}
			t.Logf("resolved %d occurrence(s), kept %d recovery alert(s), and evaluated an unrelated connection with the log held", len(wantResolved), len(wantActive))
		})
	}
}
