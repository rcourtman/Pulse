package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	internalauth "github.com/rcourtman/pulse-go-rewrite/pkg/auth"
)

func gapSettingsHandler(cfg *config.Config) (*SystemSettingsHandler, *config.ConfigPersistence, string) {
	const token = "gap-settings-token-0123456789abcdef"
	cfg.APITokens = []config.APITokenRecord{{ID: "gap", Name: "gap", Hash: internalauth.HashAPIToken(token)}}
	persistence := config.NewConfigPersistence(cfg.DataPath)
	handler := NewSystemSettingsHandler(cfg, persistence, nil, nil, nil, func() {}, func() error { return nil })
	handler.mtMonitor = nil // a nil *MultiTenantMonitor is not a nil interface
	return handler, persistence, token
}

func gapPostSettings(t *testing.T, handler *SystemSettingsHandler, token string, payload any) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/system/settings/update", bytes.NewReader(body))
	req.Header.Set("X-API-Token", token)
	rec := httptest.NewRecorder()
	handler.HandleUpdateSystemSettings(rec, req)
	return rec
}

// gapSavedSettings returns the options on disk as the JSON fields a user edits.
func gapSavedSettings(t *testing.T, dir string) map[string]any {
	t.Helper()
	saved, err := config.NewConfigPersistence(dir).LoadSystemSettings()
	if err != nil || saved == nil {
		t.Fatalf("read saved settings: %v", err)
	}
	data, err := json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	return fields
}

// gapCustomisedSettings is an install where every option differs from its
// default, so an update that resets any other option shows up.
func gapCustomisedSettings() config.SystemSettings {
	on, off := true, false
	return config.SystemSettings{
		PVEPollingInterval: 41, PBSPollingInterval: 42, PMGPollingInterval: 43,
		BackupPollingInterval: 7200, BackupPollingEnabled: &off,
		AdaptivePollingEnabled: &on, AdaptivePollingBaseInterval: 31, AdaptivePollingMinInterval: 21, AdaptivePollingMaxInterval: 61,
		AllowedOrigins: "https://dash.invalid", ConnectionTimeout: 27, UpdateChannel: "rc",
		LogLevel: "warn", DiscoveryEnabled: true, DiscoverySubnet: "10.9.0.0/24",
		DiscoveryConfig: config.DiscoveryConfig{
			EnvironmentOverride: "native", SubnetAllowlist: []string{"10.9.0.0/24"}, SubnetBlocklist: []string{"10.8.0.0/24"},
			MaxHostsPerScan: 77, MaxConcurrent: 7, DialTimeout: 1234, HTTPTimeout: 4321,
		},
		Theme: "dark", FullWidthMode: true, AllowEmbedding: true, AllowedEmbedOrigins: "https://embed.invalid",
		DNSCacheTimeout: 90, SSHPort: 2222, WebhookAllowedPrivateCIDRs: "192.168.7.0/24",
		HideLocalLogin: true, PublicURL: "https://pulse.invalid",
		ReportBranding:           &config.ReportBrandSettings{DisplayName: "Acme"},
		MetricsRetentionRawHours: 5, MetricsRetentionMinuteHours: 48, MetricsRetentionHourlyDays: 14, MetricsRetentionDailyDays: 365,
		DisableDockerUpdateActions: true, EnableProxmoxGuestDockerInventory: true, ReduceProUpsellNoise: true, TelemetryEnabled: &off,
	}
}

// Changing one option in Settings must save that option and nothing else.
func TestSystemSettingsUpdateChangesOnlyTheOptionSent(t *testing.T) {
	changes := map[string]any{
		"pvePollingInterval": 51.0, "pbsPollingInterval": 52.0, "pmgPollingInterval": 53.0,
		"backupPollingInterval": 3600.0, "backupPollingEnabled": true, "allowedOrigins": "https://other.invalid",
		"connectionTimeout": 28.0, "discoveryEnabled": false, "discoverySubnet": "10.6.0.0/24",
		"theme": "light", "fullWidthMode": false, "allowEmbedding": false, "allowedEmbedOrigins": "",
		"webhookAllowedPrivateCIDRs": "", "hideLocalLogin": false, "publicURL": "https://new.invalid",
		"reportBranding":             map[string]any{"displayName": "Other"},
		"disableDockerUpdateActions": false, "enableProxmoxGuestDockerInventory": false,
		"temperatureMonitoringEnabled": true, "telemetryEnabled": true, "updateChannel": "stable",
	}
	for field, value := range changes {
		t.Run(field, func(t *testing.T) {
			dir := t.TempDir()
			cfg := &config.Config{DataPath: dir, ConfigPath: dir, UpdateChannel: "rc", EnvOverrides: map[string]bool{}}
			handler, persistence, token := gapSettingsHandler(cfg)
			if err := persistence.SaveSystemSettings(gapCustomisedSettings()); err != nil {
				t.Fatal(err)
			}
			want := gapSavedSettings(t, dir)
			if reflect.DeepEqual(want[field], value) {
				t.Fatalf("fixture already has %s=%v", field, value)
			}
			if value == "" {
				delete(want, field) // cleared text options are omitted from the file
			} else {
				want[field] = value
			}

			if rec := gapPostSettings(t, handler, token, map[string]any{field: value}); rec.Code != http.StatusOK {
				t.Fatalf("update = %d: %s", rec.Code, rec.Body)
			}
			got := gapSavedSettings(t, dir)
			for key := range want {
				if !reflect.DeepEqual(got[key], want[key]) {
					t.Errorf("after changing only %s, %s = %v, want %v", field, key, got[key], want[key])
				}
			}
			for key := range got {
				if _, ok := want[key]; !ok {
					t.Errorf("after changing only %s, unexpected %s = %v", field, key, got[key])
				}
			}
		})
	}
}

// The same holds inside the discovery block, for every option in it.
func TestDiscoveryConfigUpdateKeepsItsOtherOptions(t *testing.T) {
	base := gapCustomisedSettings().DiscoveryConfig
	for field, change := range map[string]struct {
		value any
		apply func(*config.DiscoveryConfig)
	}{
		"environmentOverride": {"docker-host", func(c *config.DiscoveryConfig) { c.EnvironmentOverride = "docker-host" }},
		"subnetAllowlist":     {[]string{"10.1.0.0/24"}, func(c *config.DiscoveryConfig) { c.SubnetAllowlist = []string{"10.1.0.0/24"} }},
		"subnetBlocklist":     {[]string{"10.3.0.0/24"}, func(c *config.DiscoveryConfig) { c.SubnetBlocklist = []string{"10.3.0.0/24"} }},
		"maxHostsPerScan":     {99, func(c *config.DiscoveryConfig) { c.MaxHostsPerScan = 99 }},
		"maxConcurrent":       {9, func(c *config.DiscoveryConfig) { c.MaxConcurrent = 9 }},
		"enableReverseDns":    {true, func(c *config.DiscoveryConfig) { c.EnableReverseDNS = true }},
		"scanGateways":        {true, func(c *config.DiscoveryConfig) { c.ScanGateways = true }},
		"dialTimeoutMs":       {555, func(c *config.DiscoveryConfig) { c.DialTimeout = 555 }},
		"httpTimeoutMs":       {666, func(c *config.DiscoveryConfig) { c.HTTPTimeout = 666 }},
	} {
		t.Run(field, func(t *testing.T) {
			dir := t.TempDir()
			cfg := &config.Config{DataPath: dir, ConfigPath: dir, EnvOverrides: map[string]bool{}}
			handler, persistence, token := gapSettingsHandler(cfg)
			if err := persistence.SaveSystemSettings(gapCustomisedSettings()); err != nil {
				t.Fatal(err)
			}
			want := config.CloneDiscoveryConfig(base)
			change.apply(&want)

			rec := gapPostSettings(t, handler, token, map[string]any{"discoveryConfig": map[string]any{field: change.value}})
			if rec.Code != http.StatusOK {
				t.Fatalf("update = %d: %s", rec.Code, rec.Body)
			}
			// Compare after a second read, as the next start would see it.
			saved, err := config.NewConfigPersistence(dir).LoadSystemSettings()
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(saved.DiscoveryConfig, want) {
				t.Errorf("saved discovery options = %+v, want %+v", saved.DiscoveryConfig, want)
			}
			if !reflect.DeepEqual(cfg.Discovery, want) {
				t.Errorf("running discovery options = %+v, want %+v", cfg.Discovery, want)
			}
		})
	}
}

// One bad value refuses the whole form. Saving the valid half would leave the
// administrator with an error message and changed settings.
func TestSystemSettingsUpdateWithOneInvalidValueSavesNothing(t *testing.T) {
	for name, bad := range map[string]map[string]any{
		"polling too fast":      {"pvePollingInterval": 5},
		"null polling":          {"pbsPollingInterval": nil},
		"text for a number":     {"pmgPollingInterval": "60"},
		"negative backup":       {"backupPollingInterval": -1},
		"unknown theme":         {"theme": "sepia"},
		"relative public URL":   {"publicURL": "pulse.local"},
		"bad webhook range":     {"webhookAllowedPrivateCIDRs": "not-a-range"},
		"bad discovery options": {"discoveryConfig": map[string]any{"maxConcurrent": -3}},
		"text for a switch":     {"allowEmbedding": "yes"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			cfg := &config.Config{DataPath: dir, ConfigPath: dir, ConnectionTimeout: 27 * time.Second, EnvOverrides: map[string]bool{}}
			handler, persistence, token := gapSettingsHandler(cfg)
			if err := persistence.SaveSystemSettings(gapCustomisedSettings()); err != nil {
				t.Fatal(err)
			}
			before := gapSavedSettings(t, dir)
			payload := map[string]any{"connectionTimeout": 35, "allowedOrigins": "https://half-saved.invalid"}
			for key, value := range bad {
				payload[key] = value
			}
			rec := gapPostSettings(t, handler, token, payload)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("update = %d, want 400: %s", rec.Code, rec.Body)
			}
			if after := gapSavedSettings(t, dir); !reflect.DeepEqual(before, after) {
				t.Errorf("rejected update changed saved settings:\nbefore %v\nafter  %v", before, after)
			}
			if cfg.ConnectionTimeout != 27*time.Second || cfg.AllowedOrigins != "" {
				t.Errorf("rejected update changed the running server: timeout %v, origins %q", cfg.ConnectionTimeout, cfg.AllowedOrigins)
			}
		})
	}
}
