package monitoring

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// Every inventory round may rewrite the overrides after a container was
// recreated. It must not put back the settings from before a save in progress.
func TestAlertIdentityMigrationLeavesASettingsSaveAlone(t *testing.T) {
	dataDir := t.TempDir()
	persistence := config.NewConfigPersistence(dataDir)
	manager := alerts.NewManagerWithDataDir(dataDir)
	t.Cleanup(manager.Stop)
	alertConfig := manager.GetConfig()
	alertConfig.Overrides = map[string]alerts.ThresholdConfig{"docker:host-1/aaaaaaaaaaaa": {Disabled: true}}
	manager.UpdateConfig(alertConfig)
	if err := persistence.SaveAlertConfig(manager.GetConfig()); err != nil {
		t.Fatal(err)
	}
	monitor := &Monitor{alertManager: manager, configPersist: persistence, state: models.NewState()}
	resources := []unifiedresources.Resource{{
		ID: "app-container-1", Type: unifiedresources.ResourceTypeAppContainer, Name: "web",
		Docker: &unifiedresources.DockerData{HostSourceID: "host-1", ContainerID: "aaaaaaaaaaaa"},
	}}

	// A settings save has saved its change and not applied it yet, as an import
	// does.
	unlock := manager.LockConfigEdits()
	edited := manager.GetConfig()
	edited.Overrides["node-1"] = alerts.ThresholdConfig{Disabled: true}
	if err := persistence.SaveAlertConfig(edited); err != nil {
		t.Fatal(err)
	}
	monitor.migrateAlertIdentities(resources)
	saved, err := persistence.LoadAlertConfig()
	if err != nil {
		t.Fatal(err)
	}
	if !saved.Overrides["node-1"].Disabled {
		t.Fatalf("the migration undid the saved change: %+v", saved.Overrides)
	}
	manager.UpdateConfig(*saved)
	unlock()

	monitor.migrateAlertIdentities(resources)
	saved, err = persistence.LoadAlertConfig()
	if err != nil {
		t.Fatal(err)
	}
	for name, overrides := range map[string]map[string]alerts.ThresholdConfig{"saved": saved.Overrides, "live": manager.GetConfig().Overrides} {
		if !overrides["node-1"].Disabled || !overrides["docker:host-1/web"].Disabled || len(overrides) != 2 {
			t.Errorf("%s overrides = %+v, want the change and the migrated container", name, overrides)
		}
	}
}
