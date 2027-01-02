package config

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

// The machine alert settings as Pulse v5.1.36 writes them to alerts.json.
const v5HostAlertConfig = `{
	"enabled": true,
	"activationState": "active",
	"hostDefaults": {
		"cpu": {"trigger": 0, "clear": 0},
		"memory": {"trigger": 95, "clear": 90},
		"disk": {"trigger": 97, "clear": 92},
		"diskTemperature": {"trigger": 65, "clear": 60}
	},
	"disableAllHosts": true,
	"disableAllHostsOffline": true,
	"timeThresholds": {"guest": 5, "host": 0, "node": 5, "pbs": 5, "storage": 5},
	"metricTimeThresholds": {"host": {"cpu": 600}},
	"overrides": {}
}`

func requireV5HostAlertSettings(t *testing.T, config alerts.AlertConfig) {
	t.Helper()
	require.Equal(t, &alerts.HysteresisThreshold{}, config.AgentDefaults.CPU)
	require.Equal(t, &alerts.HysteresisThreshold{Trigger: 95, Clear: 90}, config.AgentDefaults.Memory)
	require.Equal(t, &alerts.HysteresisThreshold{Trigger: 97, Clear: 92}, config.AgentDefaults.Disk)
	require.Equal(t, &alerts.HysteresisThreshold{Trigger: 65, Clear: 60}, config.AgentDefaults.DiskTemperature)
	require.True(t, config.DisableAllAgents)
	require.True(t, config.DisableAllAgentsOffline)
	require.Equal(t, 0, config.TimeThresholds["agent"])
	require.Equal(t, map[string]int{"cpu": 600}, config.MetricTimeThresholds["agent"])
}

func TestLoadAlertConfigKeepsV5HostSettings(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "alerts.json"), []byte(v5HostAlertConfig), 0o600))
	persistence := NewConfigPersistence(dir)

	loaded, err := persistence.LoadAlertConfig()
	require.NoError(t, err)
	requireV5HostAlertSettings(t, *loaded)

	manager := alerts.NewManagerWithDataDir(t.TempDir())
	defer manager.Stop()
	manager.UpdateConfig(*loaded)
	requireV5HostAlertSettings(t, manager.GetConfig())

	require.NoError(t, persistence.SaveAlertConfig(manager.GetConfig()))
	reloaded, err := persistence.LoadAlertConfig()
	require.NoError(t, err)
	requireV5HostAlertSettings(t, *reloaded)
}

func TestLoadAlertConfigPrefersAgentSettingsOverV5HostSettings(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "alerts.json"), []byte(`{
		"hostDefaults": {"memory": {"trigger": 95, "clear": 90}},
		"agentDefaults": {"memory": {"trigger": 70, "clear": 65}},
		"disableAllHosts": true,
		"disableAllAgents": false,
		"timeThresholds": {"host": 60, "agent": 10}
	}`), 0o600))

	loaded, err := NewConfigPersistence(dir).LoadAlertConfig()
	require.NoError(t, err)
	require.Equal(t, &alerts.HysteresisThreshold{Trigger: 70, Clear: 65}, loaded.AgentDefaults.Memory)
	require.False(t, loaded.DisableAllAgents)
	require.Equal(t, 10, loaded.TimeThresholds["agent"])
}

func TestImportConfigKeepsV5HostAlertSettings(t *testing.T) {
	t.Parallel()
	const passphrase = "a-long-enough-passphrase"
	persistence := NewConfigPersistence(t.TempDir())
	exported, err := persistence.ExportConfig(passphrase)
	require.NoError(t, err)

	encrypted, err := base64.StdEncoding.DecodeString(exported)
	require.NoError(t, err)
	plain, err := decryptWithPassphrase(encrypted, passphrase)
	require.NoError(t, err)
	var archive map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(plain, &archive))
	archive["version"] = json.RawMessage(`"4.1"`)
	archive["alerts"] = json.RawMessage(v5HostAlertConfig)
	plain, err = json.Marshal(archive)
	require.NoError(t, err)
	encrypted, err = encryptWithPassphrase(plain, passphrase)
	require.NoError(t, err)

	target := NewConfigPersistence(t.TempDir())
	require.NoError(t, target.ImportConfig(base64.StdEncoding.EncodeToString(encrypted), passphrase))
	loaded, err := target.LoadAlertConfig()
	require.NoError(t, err)
	requireV5HostAlertSettings(t, *loaded)
}

func TestLoadAlertConfigIgnoresHostSettingsOnceSavedByV6(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "alerts.json"), []byte(v5HostAlertConfig), 0o600))
	persistence := NewConfigPersistence(dir)
	loaded, err := persistence.LoadAlertConfig()
	require.NoError(t, err)

	// The user changes the carried-over settings in v6.
	loaded.AgentDefaults.Memory = &alerts.HysteresisThreshold{Trigger: 80, Clear: 75}
	loaded.DisableAllAgents = false
	loaded.TimeThresholds["agent"] = 30
	require.NoError(t, persistence.SaveAlertConfig(*loaded))

	for start := 1; start <= 2; start++ {
		again, err := NewConfigPersistence(dir).LoadAlertConfig()
		require.NoError(t, err)
		require.Equal(t, 80.0, again.AgentDefaults.Memory.Trigger)
		require.False(t, again.DisableAllAgents)
		require.True(t, again.DisableAllAgentsOffline)
		require.Equal(t, 30, again.TimeThresholds["agent"])
		require.NoError(t, persistence.SaveAlertConfig(*again))
	}
	raw, err := os.ReadFile(filepath.Join(dir, "alerts.json"))
	require.NoError(t, err)
	require.NotContains(t, string(raw), "hostDefaults")
	require.NotContains(t, string(raw), "disableAllHosts")
}
