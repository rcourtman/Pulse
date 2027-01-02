package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPatrolManualOnlySurvivesReloadAndRollback(t *testing.T) {
	dir := t.TempDir()
	persistence := NewConfigPersistence(dir)
	cfg := NewDefaultAIConfig()
	cfg.Enabled = true
	cfg.SetPatrolInterval(0)
	require.NoError(t, persistence.SaveAIConfig(*cfg))

	loaded, err := persistence.LoadAIConfig()
	require.NoError(t, err)
	require.True(t, loaded.IsPatrolEnabled())
	require.True(t, loaded.IsPatrolManualOnly())
	require.Zero(t, loaded.PatrolIntervalMinutes)
	require.False(t, loaded.IsPatrolAlertTriggersEnabled())
	require.False(t, loaded.IsPatrolAnomalyTriggersEnabled())
	require.False(t, loaded.AlertTriggersInvestigation("cpu", "critical"))
	// The choices themselves are kept for when a schedule comes back.
	require.True(t, loaded.GetPatrolEventTriggerSettings().AlertTriggersEnabled)

	// A version without manual only reads patrol_enabled alone, and must not
	// find an "on, no interval" file that it would run every 6 hours.
	data, err := os.ReadFile(filepath.Join(dir, "ai.enc"))
	require.NoError(t, err)
	if persistence.crypto != nil {
		data, err = persistence.crypto.Decrypt(data)
		require.NoError(t, err)
	}
	var disk struct {
		PatrolEnabled bool `json:"patrol_enabled"`
	}
	require.NoError(t, json.Unmarshal(data, &disk))
	require.False(t, disk.PatrolEnabled)

	// Off stays off, and remembers manual only.
	loaded.PatrolEnabled = false
	require.NoError(t, persistence.SaveAIConfig(*loaded))
	loaded, err = persistence.LoadAIConfig()
	require.NoError(t, err)
	require.False(t, loaded.IsPatrolEnabled())
	require.True(t, loaded.PatrolManualOnly)

	loaded.SetPatrolInterval(60)
	require.NoError(t, persistence.SaveAIConfig(*loaded))
	loaded, err = persistence.LoadAIConfig()
	require.NoError(t, err)
	require.True(t, loaded.IsPatrolEnabled())
	require.False(t, loaded.IsPatrolManualOnly())
	require.Equal(t, 60, loaded.PatrolIntervalMinutes)
}

// Files written before manual only worked can't tell it from off, so they stay off.
func TestPatrolOffBeforeManualOnlyStaysOff(t *testing.T) {
	dir := t.TempDir()
	persistence := NewConfigPersistence(dir)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ai.enc"),
		[]byte(`{"enabled":true,"patrol_enabled":false,"patrol_interval_minutes":0}`), 0o600))
	loaded, err := persistence.LoadAIConfig()
	require.NoError(t, err)
	require.False(t, loaded.IsPatrolEnabled())
	require.False(t, loaded.IsPatrolManualOnly())
}
