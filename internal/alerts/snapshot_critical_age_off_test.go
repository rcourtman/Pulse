package alerts

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestSnapshotCriticalAgeOffSurvivesConfigUpdate(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		sizeGiB  int64
		override *SnapshotAlertConfig
		want     AlertLevel
	}{
		{name: "old snapshot still warns", sizeGiB: 1, want: AlertLevelWarning},
		{name: "toggle-only override inherits off", sizeGiB: 1, override: &SnapshotAlertConfig{Enabled: true}, want: AlertLevelWarning},
		{name: "explicit guest critical age still applies", sizeGiB: 1, override: &SnapshotAlertConfig{Enabled: true, CriticalDays: 14}, want: AlertLevelCritical},
		{name: "critical size still applies", sizeGiB: 120, want: AlertLevelCritical},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m := snapshotDateManager(t)
			snapshot, guests := snapshotDateFixture("qemu") // 16 days old
			snapshot.SizeBytes = tc.sizeGiB << 30
			if tc.override != nil {
				cfg := m.GetConfig()
				cfg.Overrides = map[string]ThresholdConfig{
					BuildGuestKey(snapshot.Instance, snapshot.Node, snapshot.VMID): {Snapshot: tc.override},
				}
				m.UpdateConfig(cfg)
			}

			saved, err := m.ApplyConfigUpdate([]byte(`{"snapshotDefaults":{"enabled":true,"warningDays":7,"criticalDays":0,"warningSizeGiB":50,"criticalSizeGiB":100}}`))
			if err != nil {
				t.Fatal(err)
			}
			for _, cfg := range []SnapshotAlertConfig{saved.SnapshotDefaults, m.GetConfig().SnapshotDefaults} {
				if cfg.WarningDays != 7 || cfg.CriticalDays != 0 || cfg.CriticalSizeGiB != 100 {
					t.Fatalf("snapshot defaults = %+v; want warning age 7, critical age Off, critical size 100", cfg)
				}
			}
			m.CheckSnapshotsForInstance(snapshot.Instance, []models.GuestSnapshot{snapshot}, guests)
			active := m.GetActiveAlerts()
			if len(active) != 1 || active[0].Level != tc.want {
				t.Fatalf("active = %+v, want one %s snapshot alert", active, tc.want)
			}
		})
	}
}
