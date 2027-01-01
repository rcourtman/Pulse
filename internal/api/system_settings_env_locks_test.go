package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// environmentLockedConfig has a value from the environment for every setting
// an update can take, each different from the one saved in system.json.
func environmentLockedConfig(t *testing.T) (*config.Config, config.SystemSettings) {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{
		DataPath: dir, ConfigPath: dir,
		PVEPollingInterval: 20 * time.Second, PBSPollingInterval: 90 * time.Second, PMGPollingInterval: 2 * time.Minute,
		BackupPollingInterval: 2 * time.Hour, EnableBackupPolling: false, ConnectionTimeout: 42 * time.Second,
		DiscoveryEnabled: true, DiscoverySubnet: "10.9.0.0/24", Discovery: config.DefaultDiscoveryConfig(),
		TemperatureMonitoringEnabled: false, HideLocalLogin: true, DisableDockerUpdateActions: true,
		PublicURL: "https://deploy.example", LogLevel: "warn", FrontendPort: 7777,
		EnvOverrides: map[string]bool{
			"discoveryMaxConcurrent": true, "discoverySubnetBlocklist": true,
		},
	}
	cfg.Discovery.MaxConcurrent = 7
	cfg.Discovery.SubnetBlocklist = []string{"10.8.0.0/24"}
	for _, setting := range environmentSettings {
		cfg.EnvOverrides[setting.overrides[0]] = true
	}
	saved := *config.DefaultSystemSettings()
	enabled := true
	saved.PVEPollingInterval, saved.PBSPollingInterval, saved.PMGPollingInterval = 10, 60, 60
	saved.BackupPollingInterval, saved.BackupPollingEnabled, saved.ConnectionTimeout = 600, &enabled, 60
	saved.DiscoveryEnabled, saved.DiscoverySubnet = false, "192.168.1.0/24"
	saved.TemperatureMonitoringEnabled, saved.PublicURL = true, "https://saved.example"
	return cfg, saved
}

func TestSystemSettingsShowAndProtectEnvironmentValues(t *testing.T) {
	cfg, saved := environmentLockedConfig(t)
	h, persistence, token := setupTelemetryTest(t, cfg)
	if err := persistence.SaveSystemSettings(saved); err != nil {
		t.Fatal(err)
	}
	do := func(method, body string) (int, map[string]interface{}) {
		t.Helper()
		req := httptest.NewRequest(method, "/api/system/settings", strings.NewReader(body))
		req.Header.Set("X-API-Token", token)
		rec := httptest.NewRecorder()
		if method == http.MethodGet {
			h.HandleGetSystemSettings(rec, req)
		} else {
			h.HandleUpdateSystemSettings(rec, req)
		}
		answer := map[string]interface{}{}
		if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
			t.Fatalf("%s: %v: %s", method, err, rec.Body)
		}
		return rec.Code, answer
	}

	_, shown := do(http.MethodGet, "")
	for key, want := range map[string]interface{}{
		"pvePollingInterval": 20.0, "pbsPollingInterval": 90.0, "pmgPollingInterval": 120.0, "backupPollingInterval": 7200.0,
		"backupPollingEnabled": false, "connectionTimeout": 42.0, "discoveryEnabled": true, "discoverySubnet": "10.9.0.0/24",
		"temperatureMonitoringEnabled": false, "hideLocalLogin": true, "disableDockerUpdateActions": true,
		"publicURL": "https://deploy.example", "logLevel": "warn", "frontendPort": 7777.0,
	} {
		if !reflect.DeepEqual(shown[key], want) {
			t.Errorf("%s shows %v, want %v", key, shown[key], want)
		}
	}
	before, err := persistence.LoadSystemSettings()
	if err != nil {
		t.Fatal(err)
	}

	for key, value := range map[string]string{
		"pvePollingInterval": "30", "pbsPollingInterval": "30", "pmgPollingInterval": "30", "backupPollingInterval": "600",
		"backupPollingEnabled": "true", "connectionTimeout": "60", "discoveryEnabled": "false", "discoverySubnet": `"auto"`,
		"temperatureMonitoringEnabled": "true", "hideLocalLogin": "false", "disableDockerUpdateActions": "false", "publicURL": `"https://other.example"`,
		"discoveryConfig": `{"maxConcurrent":9}`,
	} {
		status, answer := do(http.MethodPost, `{"theme":"dark","`+key+`":`+value+`}`)
		if status != http.StatusConflict || answer["code"] != "env_locked" || !strings.Contains(answer["error"].(string), key) {
			t.Errorf("changing %s: %d %v", key, status, answer)
		}
	}
	if status, answer := do(http.MethodPost, `{"pbsPollingInterval":"soon"}`); status != http.StatusBadRequest {
		t.Errorf("malformed locked value: %d %v", status, answer)
	}

	// What was read can be sent back with one other setting changed, and the
	// environment's values stay out of system.json.
	delete(shown, "telemetryEnabled")
	shown["theme"] = "dark"
	shown["discoveryConfig"].(map[string]interface{})["max_hosts_per_scan"] = 55
	body, err := json.Marshal(shown)
	if err != nil {
		t.Fatal(err)
	}
	if status, answer := do(http.MethodPost, string(body)); status != http.StatusOK {
		t.Fatalf("sending the settings back: %d %v", status, answer)
	}
	after, err := persistence.LoadSystemSettings()
	if err != nil {
		t.Fatal(err)
	}
	if after.Theme != "dark" || after.DiscoveryConfig.MaxHostsPerScan != 55 {
		t.Fatalf("the change was not saved: %+v", after)
	}
	after.Theme, after.DiscoveryConfig.MaxHostsPerScan = before.Theme, before.DiscoveryConfig.MaxHostsPerScan
	after.UpdateChannel = before.UpdateChannel
	if was, is := systemSettingsFields(*before), systemSettingsFields(*after); !reflect.DeepEqual(was, is) {
		t.Errorf("saved settings changed:\n%v\n%v", was, is)
	}
	if cfg.PBSPollingInterval != 90*time.Second || cfg.DiscoverySubnet != "10.9.0.0/24" || cfg.PublicURL != "https://deploy.example" ||
		cfg.Discovery.MaxConcurrent != 7 || len(cfg.Discovery.SubnetBlocklist) != 1 || cfg.Discovery.MaxHostsPerScan != 55 {
		t.Errorf("values in effect changed: %+v", cfg.Discovery)
	}
}
