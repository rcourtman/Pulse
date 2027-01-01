package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// gapSetting ties one option in system.json to the environment variable that
// may override it and to the value the running server then uses.
type gapSetting struct {
	name    string
	saved   any
	env     string // empty when the option has no override
	envSet  string
	envWant any
	invalid string // rejected by the server, empty when every value is accepted
	read    func(*Config) any
}

// gapSettings matches the values in filledSystemSettings-style fixture below.
func gapSettings() []gapSetting {
	return []gapSetting{
		{"PVE polling", 45 * time.Second, "PVE_POLLING_INTERVAL", "33s", 33 * time.Second, "2s", func(c *Config) any { return c.PVEPollingInterval }},
		{"PBS polling", 95 * time.Second, "PBS_POLLING_INTERVAL", "34s", 34 * time.Second, "often", func(c *Config) any { return c.PBSPollingInterval }},
		{"PMG polling", 96 * time.Second, "PMG_POLLING_INTERVAL", "35s", 35 * time.Second, "-5s", func(c *Config) any { return c.PMGPollingInterval }},
		{"backup polling interval", time.Hour, "BACKUP_POLLING_INTERVAL", "7200", 2 * time.Hour, "-1h", func(c *Config) any { return c.BackupPollingInterval }},
		{"backup polling enabled", false, "ENABLE_BACKUP_POLLING", "true", true, "", func(c *Config) any { return c.EnableBackupPolling }},
		{"adaptive polling enabled", true, "ADAPTIVE_POLLING_ENABLED", "false", false, "", func(c *Config) any { return c.AdaptivePollingEnabled }},
		{"adaptive base interval", 42 * time.Second, "ADAPTIVE_POLLING_BASE_INTERVAL", "43s", 43 * time.Second, "0s", func(c *Config) any { return c.AdaptivePollingBaseInterval }},
		{"adaptive min interval", 21 * time.Second, "ADAPTIVE_POLLING_MIN_INTERVAL", "22s", 22 * time.Second, "0s", func(c *Config) any { return c.AdaptivePollingMinInterval }},
		{"adaptive max interval", 84 * time.Second, "ADAPTIVE_POLLING_MAX_INTERVAL", "85s", 85 * time.Second, "0s", func(c *Config) any { return c.AdaptivePollingMaxInterval }},
		{"allowed origins", "https://dash.invalid", "ALLOWED_ORIGINS", "https://env.invalid", "https://env.invalid", "", func(c *Config) any { return c.AllowedOrigins }},
		{"connection timeout", 25 * time.Second, "CONNECTION_TIMEOUT", "26", 26 * time.Second, "0", func(c *Config) any { return c.ConnectionTimeout }},
		{"log level", "warn", "LOG_LEVEL", "error", "error", "", func(c *Config) any { return c.LogLevel }},
		{"discovery enabled", true, "DISCOVERY_ENABLED", "false", false, "", func(c *Config) any { return c.DiscoveryEnabled }},
		{"discovery subnet", "10.9.0.0/24", "DISCOVERY_SUBNET", "10.7.0.0/24", "10.7.0.0/24", "", func(c *Config) any { return c.DiscoverySubnet }},
		{"discovery environment", "native", "DISCOVERY_ENVIRONMENT_OVERRIDE", "docker-host", "docker-host", "moon", func(c *Config) any { return c.Discovery.EnvironmentOverride }},
		{"discovery allowlist", []string{"10.9.0.0/24"}, "DISCOVERY_SUBNET_ALLOWLIST", "10.1.0.0/24, 10.2.0.0/24", []string{"10.1.0.0/24", "10.2.0.0/24"}, "", func(c *Config) any { return c.Discovery.SubnetAllowlist }},
		{"discovery blocklist", []string{"10.8.0.0/24"}, "DISCOVERY_SUBNET_BLOCKLIST", "10.3.0.0/24", []string{"10.3.0.0/24"}, "", func(c *Config) any { return c.Discovery.SubnetBlocklist }},
		{"discovery max hosts", 77, "DISCOVERY_MAX_HOSTS_PER_SCAN", "78", 78, "0", func(c *Config) any { return c.Discovery.MaxHostsPerScan }},
		{"discovery concurrency", 7, "DISCOVERY_MAX_CONCURRENT", "8", 8, "many", func(c *Config) any { return c.Discovery.MaxConcurrent }},
		{"discovery reverse DNS", false, "DISCOVERY_ENABLE_REVERSE_DNS", "true", true, "", func(c *Config) any { return c.Discovery.EnableReverseDNS }},
		{"discovery gateways", false, "DISCOVERY_SCAN_GATEWAYS", "yes", true, "", func(c *Config) any { return c.Discovery.ScanGateways }},
		{"discovery dial timeout", 1234, "DISCOVERY_DIAL_TIMEOUT_MS", "1235", 1235, "-1", func(c *Config) any { return c.Discovery.DialTimeout }},
		{"discovery HTTP timeout", 4321, "DISCOVERY_HTTP_TIMEOUT_MS", "4322", 4322, "x", func(c *Config) any { return c.Discovery.HTTPTimeout }},
		{"temperature monitoring", false, "ENABLE_TEMPERATURE_MONITORING", "true", true, "maybe", func(c *Config) any { return c.TemperatureMonitoringEnabled }},
		{"DNS cache", 90 * time.Second, "DNS_CACHE_TIMEOUT", "91s", 91 * time.Second, "never", func(c *Config) any { return c.DNSCacheTimeout }},
		{"SSH port", 2222, "SSH_PORT", "2223", 2223, "70000", func(c *Config) any { return c.SSHPort }},
		{"hide local login", true, "PULSE_AUTH_HIDE_LOCAL_LOGIN", "false", false, "maybe", func(c *Config) any { return c.HideLocalLogin }},
		{"Docker update actions off", true, "PULSE_DISABLE_DOCKER_UPDATE_ACTIONS", "false", false, "maybe", func(c *Config) any { return c.DisableDockerUpdateActions }},
		{"guest Docker inventory", true, "PULSE_ENABLE_PROXMOX_GUEST_DOCKER_INVENTORY", "false", false, "maybe", func(c *Config) any { return c.EnableProxmoxGuestDockerInventory }},
		{"telemetry opt-out", false, "PULSE_TELEMETRY", "true", true, "maybe", func(c *Config) any { return c.TelemetryEnabled }},
		{"public URL", "https://pulse.saved.invalid", "PULSE_PUBLIC_URL", "https://pulse.env.invalid", "https://pulse.env.invalid", "", func(c *Config) any { return c.PublicURL }},
		{"raw metrics retention", 11, "", "", nil, "", func(c *Config) any { return c.MetricsRetentionRawHours }},
		{"minute metrics retention", 12, "", "", nil, "", func(c *Config) any { return c.MetricsRetentionMinuteHours }},
		{"hourly metrics retention", 13, "", "", nil, "", func(c *Config) any { return c.MetricsRetentionHourlyDays }},
		{"daily metrics retention", 14, "", "", nil, "", func(c *Config) any { return c.MetricsRetentionDailyDays }},
	}
}

func loadWithSavedSettings(t *testing.T) (string, func() *Config) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dir)
	for _, s := range gapSettings() {
		if s.env != "" {
			t.Setenv(s.env, "")
		}
	}
	t.Setenv("DO_NOT_TRACK", "")

	off, on := false, true
	settings := filledSystemSettings()
	settings.PVEPollingInterval, settings.PBSPollingInterval, settings.PMGPollingInterval = 45, 95, 96
	settings.BackupPollingInterval, settings.BackupPollingEnabled = 3600, &off
	settings.AdaptivePollingEnabled = &on
	settings.ConnectionTimeout, settings.DNSCacheTimeout, settings.SSHPort = 25, 90, 2222
	settings.PublicURL = "https://pulse.saved.invalid"
	settings.MetricsRetentionRawHours, settings.MetricsRetentionMinuteHours = 11, 12
	settings.MetricsRetentionHourlyDays, settings.MetricsRetentionDailyDays = 13, 14
	if err := NewConfigPersistence(dir).SaveSystemSettings(settings); err != nil {
		t.Fatal(err)
	}
	return dir, func() *Config {
		t.Helper()
		cfg, err := LoadWithoutLoggingInit()
		if err != nil {
			t.Fatalf("load: %v", err)
		}
		return cfg
	}
}

// Every option saved in Settings must be the one in use after a restart. An
// option the loader forgets silently returns to its default.
func TestSavedSystemSettingsAreInEffectAfterRestart(t *testing.T) {
	_, load := loadWithSavedSettings(t)
	cfg := load()
	for _, s := range gapSettings() {
		if got := s.read(cfg); !reflect.DeepEqual(got, s.saved) {
			t.Errorf("%s = %v after restart, want the saved %v", s.name, got, s.saved)
		}
	}
}

// The documented order is environment first, then system.json. An override must
// win while it is set, and removing it must bring the saved choice back rather
// than leave the override, or a default, written into system.json.
func TestEnvironmentOverridesSavedSettingsWithoutReplacingThem(t *testing.T) {
	dir, load := loadWithSavedSettings(t)
	file := filepath.Join(dir, "system.json")
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}

	for _, s := range gapSettings() {
		if s.env != "" {
			t.Setenv(s.env, s.envSet)
		}
	}
	cfg := load()
	for _, s := range gapSettings() {
		if s.env != "" && !reflect.DeepEqual(s.read(cfg), s.envWant) {
			t.Errorf("%s = %v with %s=%q over a saved value, want %v", s.name, s.read(cfg), s.env, s.envSet, s.envWant)
		}
	}
	if after, err := os.ReadFile(file); err != nil || string(after) != string(before) {
		t.Errorf("starting with overrides rewrote system.json (err %v):\nbefore %s\nafter  %s", err, before, after)
	}

	for _, s := range gapSettings() {
		if s.env != "" {
			t.Setenv(s.env, "")
		}
	}
	cfg = load()
	for _, s := range gapSettings() {
		if got := s.read(cfg); !reflect.DeepEqual(got, s.saved) {
			t.Errorf("%s = %v once %s was removed, want the saved %v", s.name, got, s.env, s.saved)
		}
	}
}

// A mistyped override must be ignored in favour of the administrator's saved
// value, not reset the option to a default or lock its control in Settings.
func TestInvalidEnvironmentOverrideKeepsSavedSetting(t *testing.T) {
	_, load := loadWithSavedSettings(t)
	for _, s := range gapSettings() {
		if s.invalid != "" {
			t.Setenv(s.env, s.invalid)
		}
	}
	cfg := load()
	for _, s := range gapSettings() {
		if s.invalid == "" {
			continue
		}
		if got := s.read(cfg); !reflect.DeepEqual(got, s.saved) {
			t.Errorf("%s = %v with invalid %s=%q, want the saved %v", s.name, got, s.env, s.invalid, s.saved)
		}
	}
	if len(cfg.EnvOverrides) != 0 {
		t.Errorf("ignored overrides are reported as in force: %v", cfg.EnvOverrides)
	}
}

// On a first start with overrides, the generated system.json must be the one a
// start without them writes: saving the overrides would make them permanent.
func TestFirstStartDoesNotSaveEnvironmentOverrides(t *testing.T) {
	_, load := loadWithSavedSettings(t)
	firstStart := func() *SystemSettings {
		t.Helper()
		dir := t.TempDir()
		t.Setenv("PULSE_DATA_DIR", dir)
		load()
		saved, err := NewConfigPersistence(dir).LoadSystemSettings()
		if err != nil || saved == nil {
			t.Fatalf("no settings file after first start: %v", err)
		}
		return saved
	}
	want := firstStart()
	for _, s := range gapSettings() {
		if s.env != "" {
			t.Setenv(s.env, s.envSet)
		}
	}
	if got := firstStart(); !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.Marshal(got)
		wantJSON, _ := json.Marshal(want)
		t.Errorf("first start saved the overrides:\n got %s\nwant %s", gotJSON, wantJSON)
	}
}

// A value the service manager or container sets for Pulse outranks the same
// name in the data folder's .env file, or a deployment could not correct it.
func TestProcessEnvironmentOutranksDotEnvFile(t *testing.T) {
	dir, load := loadWithSavedSettings(t)
	t.Setenv("PULSE_AUTH_USER", "from-process")
	t.Setenv("PULSE_AGENT_CONNECT_URL", "")
	if err := os.Unsetenv("PULSE_AGENT_CONNECT_URL"); err != nil { // restored by the t.Setenv above
		t.Fatal(err)
	}
	env := "PULSE_AUTH_USER=from-file\nPULSE_AGENT_CONNECT_URL=https://agents.invalid\n"
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := load()
	if cfg.AuthUser != "from-process" {
		t.Errorf("AuthUser = %q, want the process environment's value", cfg.AuthUser)
	}
	if cfg.AgentConnectURL != "https://agents.invalid" {
		t.Errorf("AgentConnectURL = %q, want the .env value that nothing outranks", cfg.AgentConnectURL)
	}
}

// Audit read activity is kept for 90 days. Old entries must go as new ones
// arrive, recent ones must survive a restart, and an entry exactly at the
// start of the requested period still counts.
func TestAuditReadActivityKeepsOnlyRecentReadsAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	for _, at := range []time.Time{now.Add(-91 * day), now.Add(-89 * day), now.Add(-30 * day), now} {
		// A fresh handle for every read is what a restart in between looks like.
		if err := NewConfigPersistence(dir).RecordAuditReadActivity(AuditReadActivityRecord{Timestamp: at, Activity: AuditReadActivityExport}); err != nil {
			t.Fatal(err)
		}
	}
	if err := NewConfigPersistence(dir).RecordAuditReadActivity(AuditReadActivityRecord{Timestamp: now, Activity: "something-else"}); err != nil {
		t.Fatal(err)
	}
	c := NewConfigPersistence(dir)
	if got := c.CountAuditReadActivitySince(time.Time{}); got != 3 {
		t.Errorf("%d reads kept, want the 3 known ones from the last 90 days", got)
	}
	if got := c.CountAuditReadActivitySince(now.Add(-30 * day)); got != 2 {
		t.Errorf("%d reads in the last 30 days, want 2 including the one at the boundary", got)
	}
}
