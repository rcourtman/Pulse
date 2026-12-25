package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
)

func watchNotifiedLevels(m *Manager) func() []AlertLevel {
	notified := make(chan AlertLevel, 16)
	m.SetAlertCallback(func(alert *Alert) { notified <- alert.Level })
	return func() []AlertLevel {
		var levels []AlertLevel
		for {
			select {
			case level := <-notified:
				levels = append(levels, level)
			case <-time.After(150 * time.Millisecond):
				return levels
			}
		}
	}
}

func requireNotifiedLevels(t *testing.T, step string, got []AlertLevel, want ...AlertLevel) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: notified %v, want %v", step, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s: notified %v, want %v", step, got, want)
		}
	}
}

// A backup always passes the warning age before the critical one, so without a
// notification at the change a critical-only destination never hears of it.
func TestBackupAgeNotifiesWhenWarningTurnsCritical(t *testing.T) {
	m := newTestManager(t)
	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	cfg.BackupDefaults = BackupAlertConfig{Enabled: true, WarningDays: 7, CriticalDays: 14}
	m.UpdateConfig(cfg)
	notified := watchNotifiedLevels(m)

	guest := GuestLookup{ResourceID: "pve1:node1:100", Name: "vm-100", Instance: "pve1", Node: "node1", Type: "qemu", VMID: 100}
	check := func(ageDays int) {
		last := time.Now().Add(-time.Duration(ageDays)*24*time.Hour - time.Hour)
		m.CheckBackups([]recovery.ProtectionRollup{{
			RollupID:      "guest-100",
			SubjectRef:    &recovery.ExternalRef{Type: "proxmox-vm", ID: guest.ResourceID, Name: guest.Name},
			LastSuccessAt: &last,
			Providers:     []recovery.Provider{recovery.ProviderProxmoxPBS},
		}}, map[string]GuestLookup{guest.ResourceID: guest}, map[string][]GuestLookup{"100": {guest}})
	}

	check(8)
	requireNotifiedLevels(t, "warning age", notified(), AlertLevelWarning)
	check(9)
	requireNotifiedLevels(t, "still warning", notified())
	check(14)
	requireNotifiedLevels(t, "critical age", notified(), AlertLevelCritical)
	check(15)
	requireNotifiedLevels(t, "still critical", notified())
}

func TestDockerMemoryLimitNotifiesWhenWarningTurnsCritical(t *testing.T) {
	m := newTestManager(t)
	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	m.UpdateConfig(cfg)
	notified := watchNotifiedLevels(m)

	report := func(usedMB int64) {
		m.CheckDockerHost(models.DockerHost{ID: "host-1", DisplayName: "nas", Hostname: "nas",
			Containers: []models.DockerContainer{{
				ID: "c1", Name: "db", State: "running", Status: "Up 1 hour",
				MemoryUsage: usedMB << 20, MemoryLimit: 1000 << 20,
			}}})
	}

	report(920)
	requireNotifiedLevels(t, "warning", notified(), AlertLevelWarning)
	report(970)
	requireNotifiedLevels(t, "critical", notified(), AlertLevelCritical)
	report(920)
	requireNotifiedLevels(t, "back to warning", notified())
}

func TestConnectionNotifiesWhenStaleTurnsUnreachable(t *testing.T) {
	m := newTestManager(t)
	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	m.UpdateConfig(cfg)
	notified := watchNotifiedLevels(m)

	report := func(state ConnectionState, times int) {
		for range times {
			m.CheckConnection(ConnectionSnapshot{ID: "pve:home", Name: "home", Type: ConnectionTypePVE, Enabled: true, State: state})
		}
	}

	report(ConnectionStateStale, 4)
	requireNotifiedLevels(t, "stale", notified(), AlertLevelWarning)
	report(ConnectionStateUnreachable, 2)
	requireNotifiedLevels(t, "unreachable", notified(), AlertLevelCritical)
	report(ConnectionStateStale, 1)
	requireNotifiedLevels(t, "stale again", notified())
}
