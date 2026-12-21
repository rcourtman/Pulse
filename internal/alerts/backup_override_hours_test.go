package alerts

import "testing"

// docs/PBS.md "Different backup cycles for different guests" tells people to
// add freshHours/staleHours inside a guest's existing backup override and to
// keep "enabled": true, because the override's enabled flag replaces the
// global one. Pin both halves of that guidance.
func TestBackupOverrideHoursKeepAlertDaysAndEnabledFlag(t *testing.T) {
	t.Parallel()
	defaults := BackupAlertConfig{Enabled: true, WarningDays: 7, CriticalDays: 14, FreshHours: 24, StaleHours: 72}

	documented := mergeBackupOverride(defaults, BackupAlertConfig{
		Enabled: true, WarningDays: 0, CriticalDays: 0, FreshHours: 192, StaleHours: 216,
	})
	if !documented.Enabled || documented.WarningDays != 7 || documented.CriticalDays != 14 {
		t.Fatalf("documented override changed alert policy: %+v", documented)
	}
	if documented.FreshHours != 192 || documented.StaleHours != 216 {
		t.Fatalf("documented override hours not applied: %+v", documented)
	}

	missingEnabled := mergeBackupOverride(defaults, BackupAlertConfig{FreshHours: 192, StaleHours: 216})
	if missingEnabled.Enabled {
		t.Fatalf("a backup override without enabled=true must switch backup-age alerts off, as the Help warns: %+v", missingEnabled)
	}
}
