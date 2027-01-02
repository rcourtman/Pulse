package config

import (
	"encoding/json"
	"testing"
)

const legacyImportPassphrase = "synthetic-import-validation-passphrase"

func importLegacyArchive(t *testing.T, sections map[string]any) *ConfigPersistence {
	t.Helper()
	data := map[string]any{"version": "4.1", "nodes": map[string]any{}, "alerts": map[string]any{"enabled": true}, "email": map[string]any{}, "system": map[string]any{}, "webhooks": nil}
	for name, section := range sections {
		data[name] = section
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	cp := NewConfigPersistence(t.TempDir())
	if err := cp.ImportConfig(encryptImportValidationData(t, encoded), legacyImportPassphrase); err != nil {
		t.Fatalf("ImportConfig: %v", err)
	}
	return cp
}

func TestImportConfigBackfillsAlertFieldsOlderReleasesLacked(t *testing.T) {
	cp := importLegacyArchive(t, map[string]any{"alerts": map[string]any{
		"enabled": true, "flappingEnabled": false, "maxAlertAgeDays": 0,
		"maxAcknowledgedAgeDays": 0, "autoAcknowledgeAfterHours": 0,
		"schedule": map[string]any{"cooldown": 42, "maxAlertsHour": 7, "grouping": map[string]any{"enabled": false, "window": 90}},
	}})
	config, err := cp.LoadAlertConfig()
	if err != nil {
		t.Fatal(err)
	}
	if !config.Schedule.NotifyOnResolve {
		t.Error("importing a backup without notifyOnResolve turned recovery notices off")
	}
	if config.Schedule.InitialNotify != "all" {
		t.Errorf("InitialNotify = %q, want all", config.Schedule.InitialNotify)
	}
	if !config.FlappingEnabled || config.MaxAlertAgeDays == 0 {
		t.Error("alert hygiene settings zeroed by an old release were imported as a choice")
	}
	if config.Schedule.Cooldown != 42 || config.Schedule.MaxAlertsHour != 7 || config.Schedule.Grouping.Enabled || config.Schedule.Grouping.Window != 90 {
		t.Errorf("saved schedule was replaced: %+v", config.Schedule)
	}
}

func TestImportConfigKeepsExplicitlyDisabledRecoveryNotices(t *testing.T) {
	cp := importLegacyArchive(t, map[string]any{"alerts": map[string]any{
		"enabled": true, "schedule": map[string]any{"notifyOnResolve": false},
	}})
	config, err := cp.LoadAlertConfig()
	if err != nil {
		t.Fatal(err)
	}
	if config.Schedule.NotifyOnResolve {
		t.Error("import turned on recovery notices the backup had switched off")
	}
}

// Backups come with the marker once they are written by v6. What they hold is
// the user's choice, including values that were factory settings long ago.
func TestImportConfigKeepsAlertChoicesFromCurrentBackup(t *testing.T) {
	cp := importLegacyArchive(t, map[string]any{"alerts": map[string]any{
		"enabled": true, "alertHygieneDefaultsMigrated": true, "flappingEnabled": false, "maxAlertAgeDays": 0,
		"guestDefaults": map[string]any{"diskRead": map[string]any{"trigger": 150, "clear": 140}},
		"schedule":      map[string]any{"cooldown": 0, "notifyOnResolve": false},
	}})
	for start := 1; start <= 2; start++ {
		config, err := cp.LoadAlertConfig()
		if err != nil {
			t.Fatal(err)
		}
		if config.FlappingEnabled || config.MaxAlertAgeDays != 0 || config.Schedule.NotifyOnResolve {
			t.Errorf("start %d: explicit choices were replaced: %+v", start, config.Schedule)
		}
		if config.GuestDefaults.DiskRead == nil || config.GuestDefaults.DiskRead.Trigger != 150 {
			t.Errorf("start %d: DiskRead = %+v, want 150", start, config.GuestDefaults.DiskRead)
		}
		if err := cp.SaveAlertConfig(*config); err != nil {
			t.Fatal(err)
		}
	}
}

// The same numbers in a backup without the marker are the old factory values.
func TestImportConfigTurnsOffOldFactoryIOThresholds(t *testing.T) {
	cp := importLegacyArchive(t, map[string]any{"alerts": map[string]any{
		"enabled": true, "guestDefaults": map[string]any{"diskRead": map[string]any{"trigger": 150, "clear": 140}},
	}})
	config, err := cp.LoadAlertConfig()
	if err != nil {
		t.Fatal(err)
	}
	if config.GuestDefaults.DiskRead == nil || config.GuestDefaults.DiskRead.Trigger != 0 {
		t.Errorf("DiskRead = %+v, want off", config.GuestDefaults.DiskRead)
	}
}
