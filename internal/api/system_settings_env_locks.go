package api

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// environmentSetting is a system setting that an environment variable can
// decide. The variable wins over system.json for as long as Pulse runs with it.
type environmentSetting struct {
	key string
	// overrides are the names config.Load records for it in EnvOverrides.
	overrides []string
	variable  string
	show      func(*config.SystemSettings, *config.Config)
}

// Allowed origins, telemetry, automatic updates and the guest Docker inventory
// have locks of their own in the handlers.
var environmentSettings = []environmentSetting{
	{"pvePollingInterval", []string{"PVE_POLLING_INTERVAL"}, "PVE_POLLING_INTERVAL", func(s *config.SystemSettings, c *config.Config) {
		s.PVEPollingInterval = wholeSeconds(c.PVEPollingInterval)
	}},
	{"pbsPollingInterval", []string{"PBS_POLLING_INTERVAL"}, "PBS_POLLING_INTERVAL", func(s *config.SystemSettings, c *config.Config) {
		s.PBSPollingInterval = wholeSeconds(c.PBSPollingInterval)
	}},
	{"pmgPollingInterval", []string{"PMG_POLLING_INTERVAL"}, "PMG_POLLING_INTERVAL", func(s *config.SystemSettings, c *config.Config) {
		s.PMGPollingInterval = wholeSeconds(c.PMGPollingInterval)
	}},
	{"backupPollingInterval", []string{"BACKUP_POLLING_INTERVAL"}, "BACKUP_POLLING_INTERVAL", func(s *config.SystemSettings, c *config.Config) {
		s.BackupPollingInterval = wholeSeconds(c.BackupPollingInterval)
	}},
	{"backupPollingEnabled", []string{"ENABLE_BACKUP_POLLING"}, "ENABLE_BACKUP_POLLING", func(s *config.SystemSettings, c *config.Config) {
		enabled := c.EnableBackupPolling
		s.BackupPollingEnabled = &enabled
	}},
	{"connectionTimeout", []string{"connectionTimeout"}, "CONNECTION_TIMEOUT", func(s *config.SystemSettings, c *config.Config) {
		s.ConnectionTimeout = wholeSeconds(c.ConnectionTimeout)
	}},
	{"discoveryEnabled", []string{"discoveryEnabled"}, "DISCOVERY_ENABLED", func(s *config.SystemSettings, c *config.Config) { s.DiscoveryEnabled = c.DiscoveryEnabled }},
	{"discoverySubnet", []string{"discoverySubnet"}, "DISCOVERY_SUBNET", func(s *config.SystemSettings, c *config.Config) { s.DiscoverySubnet = c.DiscoverySubnet }},
	{"temperatureMonitoringEnabled", []string{"temperatureMonitoringEnabled"}, "ENABLE_TEMPERATURE_MONITORING", func(s *config.SystemSettings, c *config.Config) {
		s.TemperatureMonitoringEnabled = c.TemperatureMonitoringEnabled
	}},
	{"hideLocalLogin", []string{"PULSE_AUTH_HIDE_LOCAL_LOGIN", "hideLocalLogin"}, "PULSE_AUTH_HIDE_LOCAL_LOGIN", func(s *config.SystemSettings, c *config.Config) { s.HideLocalLogin = c.HideLocalLogin }},
	{"disableDockerUpdateActions", []string{"disableDockerUpdateActions", "PULSE_DISABLE_DOCKER_UPDATE_ACTIONS"}, "PULSE_DISABLE_DOCKER_UPDATE_ACTIONS", func(s *config.SystemSettings, c *config.Config) {
		s.DisableDockerUpdateActions = c.DisableDockerUpdateActions
	}},
	{"publicURL", []string{"publicURL"}, "PULSE_PUBLIC_URL", func(s *config.SystemSettings, c *config.Config) { s.PublicURL = c.PublicURL }},
	{"frontendPort", []string{"FRONTEND_PORT"}, "FRONTEND_PORT", func(s *config.SystemSettings, c *config.Config) { s.FrontendPort = c.FrontendPort }},
	{"logLevel", []string{"logLevel"}, "LOG_LEVEL", func(s *config.SystemSettings, c *config.Config) { s.LogLevel = c.LogLevel }},
	{"dnsCacheTimeout", []string{"DNS_CACHE_TIMEOUT"}, "DNS_CACHE_TIMEOUT", func(s *config.SystemSettings, c *config.Config) { s.DNSCacheTimeout = wholeSeconds(c.DNSCacheTimeout) }},
	{"sshPort", []string{"SSH_PORT"}, "SSH_PORT", func(s *config.SystemSettings, c *config.Config) { s.SSHPort = c.SSHPort }},
	{"adaptivePollingEnabled", []string{"ADAPTIVE_POLLING_ENABLED"}, "ADAPTIVE_POLLING_ENABLED", func(s *config.SystemSettings, c *config.Config) {
		enabled := c.AdaptivePollingEnabled
		s.AdaptivePollingEnabled = &enabled
	}},
	{"adaptivePollingBaseInterval", []string{"ADAPTIVE_POLLING_BASE_INTERVAL"}, "ADAPTIVE_POLLING_BASE_INTERVAL", func(s *config.SystemSettings, c *config.Config) {
		s.AdaptivePollingBaseInterval = wholeSeconds(c.AdaptivePollingBaseInterval)
	}},
	{"adaptivePollingMinInterval", []string{"ADAPTIVE_POLLING_MIN_INTERVAL"}, "ADAPTIVE_POLLING_MIN_INTERVAL", func(s *config.SystemSettings, c *config.Config) {
		s.AdaptivePollingMinInterval = wholeSeconds(c.AdaptivePollingMinInterval)
	}},
	{"adaptivePollingMaxInterval", []string{"ADAPTIVE_POLLING_MAX_INTERVAL"}, "ADAPTIVE_POLLING_MAX_INTERVAL", func(s *config.SystemSettings, c *config.Config) {
		s.AdaptivePollingMaxInterval = wholeSeconds(c.AdaptivePollingMaxInterval)
	}},
}

// environmentDiscoverySettings are the same for the fields of discoveryConfig.
// The keys are the ones an update takes.
var environmentDiscoverySettings = []struct {
	key, override, variable string
	keep                    func(next *config.DiscoveryConfig, current config.DiscoveryConfig)
}{
	{"environmentOverride", "discoveryEnvironmentOverride", "DISCOVERY_ENVIRONMENT_OVERRIDE", func(n *config.DiscoveryConfig, c config.DiscoveryConfig) {
		n.EnvironmentOverride = c.EnvironmentOverride
	}},
	{"subnetAllowlist", "discoverySubnetAllowlist", "DISCOVERY_SUBNET_ALLOWLIST", func(n *config.DiscoveryConfig, c config.DiscoveryConfig) { n.SubnetAllowlist = c.SubnetAllowlist }},
	{"subnetBlocklist", "discoverySubnetBlocklist", "DISCOVERY_SUBNET_BLOCKLIST", func(n *config.DiscoveryConfig, c config.DiscoveryConfig) { n.SubnetBlocklist = c.SubnetBlocklist }},
	{"maxHostsPerScan", "discoveryMaxHostsPerScan", "DISCOVERY_MAX_HOSTS_PER_SCAN", func(n *config.DiscoveryConfig, c config.DiscoveryConfig) { n.MaxHostsPerScan = c.MaxHostsPerScan }},
	{"maxConcurrent", "discoveryMaxConcurrent", "DISCOVERY_MAX_CONCURRENT", func(n *config.DiscoveryConfig, c config.DiscoveryConfig) { n.MaxConcurrent = c.MaxConcurrent }},
	{"enableReverseDns", "discoveryEnableReverseDns", "DISCOVERY_ENABLE_REVERSE_DNS", func(n *config.DiscoveryConfig, c config.DiscoveryConfig) { n.EnableReverseDNS = c.EnableReverseDNS }},
	{"scanGateways", "discoveryScanGateways", "DISCOVERY_SCAN_GATEWAYS", func(n *config.DiscoveryConfig, c config.DiscoveryConfig) { n.ScanGateways = c.ScanGateways }},
	{"dialTimeoutMs", "discoveryDialTimeoutMs", "DISCOVERY_DIAL_TIMEOUT_MS", func(n *config.DiscoveryConfig, c config.DiscoveryConfig) { n.DialTimeout = c.DialTimeout }},
	{"httpTimeoutMs", "discoveryHttpTimeoutMs", "DISCOVERY_HTTP_TIMEOUT_MS", func(n *config.DiscoveryConfig, c config.DiscoveryConfig) { n.HTTPTimeout = c.HTTPTimeout }},
}

func wholeSeconds(d time.Duration) int {
	return int(d.Seconds())
}

func (e environmentSetting) locked(cfg *config.Config) bool {
	return slices.ContainsFunc(e.overrides, func(name string) bool { return cfg.EnvOverrides[name] })
}

// showEnvironmentSettings replaces saved values with the ones in effect where
// the environment decides. The caller holds config.Mu.
func showEnvironmentSettings(settings *config.SystemSettings, cfg *config.Config) {
	for _, setting := range environmentSettings {
		if setting.locked(cfg) {
			setting.show(settings, cfg)
		}
	}
}

// keepEnvironmentDiscovery stops an update of one discovery field from undoing
// the others that the environment decides. The caller holds config.Mu.
func keepEnvironmentDiscovery(next config.DiscoveryConfig, cfg *config.Config) config.DiscoveryConfig {
	for _, setting := range environmentDiscoverySettings {
		if cfg.EnvOverrides[setting.override] {
			setting.keep(&next, cfg.Discovery)
		}
	}
	return next
}

// dropUnchangedEnvironmentSettings removes locked settings that the request
// leaves as they are. Forms send every field back, and saving an unchanged one
// would copy the environment's value into system.json. Whatever stays locked
// in the request is an attempt to change it.
func (h *SystemSettingsHandler) dropUnchangedEnvironmentSettings(rawRequest map[string]interface{}) (dropped bool) {
	config.Mu.RLock()
	defer config.Mu.RUnlock()
	cfg := h.currentConfig()
	var shown config.SystemSettings
	showEnvironmentSettings(&shown, cfg)
	inEffect := systemSettingsFields(shown)

	for _, setting := range environmentSettings {
		value, sent := rawRequest[setting.key]
		if !sent || !setting.locked(cfg) || slices.Contains(readOnlySystemSettings, setting.key) {
			continue
		}
		if sameSettingValue(value, inEffect[setting.key]) {
			delete(rawRequest, setting.key)
			dropped = true
		}
	}

	discovery, _ := discoveryConfigMap(rawRequest)
	discoveryInEffect := discoverySettingFields(cfg.Discovery)
	for _, setting := range environmentDiscoverySettings {
		value, sent := discovery[setting.key]
		if sent && cfg.EnvOverrides[setting.override] && sameSettingValue(value, discoveryInEffect[setting.key]) {
			delete(discovery, setting.key)
			dropped = true
		}
	}
	return dropped
}

// lockedEnvironmentSetting names a setting the request would change although
// the environment decides it, and the variable that does.
func (h *SystemSettingsHandler) lockedEnvironmentSetting(rawRequest map[string]interface{}) (key, variable string) {
	config.Mu.RLock()
	defer config.Mu.RUnlock()
	cfg := h.currentConfig()
	for _, setting := range environmentSettings {
		if _, sent := rawRequest[setting.key]; sent && setting.locked(cfg) && !slices.Contains(readOnlySystemSettings, setting.key) {
			return setting.key, setting.variable
		}
	}
	discovery, _ := discoveryConfigMap(rawRequest)
	for _, setting := range environmentDiscoverySettings {
		if _, sent := discovery[setting.key]; sent && cfg.EnvOverrides[setting.override] {
			return "discoveryConfig." + setting.key, setting.variable
		}
	}
	return "", ""
}

func discoverySettingFields(discovery config.DiscoveryConfig) map[string]interface{} {
	shown := map[string]interface{}{}
	if raw, err := json.Marshal(discovery); err == nil {
		_ = json.Unmarshal(raw, &shown)
	}
	fields := make(map[string]interface{}, len(shown))
	for name, value := range shown {
		if key, ok := discoveryConfigKeys[name]; ok {
			fields[key] = value
		}
	}
	return fields
}

// sameSettingValue compares two JSON values. A setting at its zero value is
// left out of a response, so absent and zero are the same.
func sameSettingValue(sent, inEffect interface{}) bool {
	if inEffect == nil {
		list, isList := sent.([]interface{})
		return isList && len(list) == 0 || !isList && (sent == float64(0) || sent == "" || sent == false)
	}
	sentText, isText := sent.(string)
	shownText, wasText := inEffect.(string)
	if isText && wasText {
		return strings.TrimSpace(sentText) == strings.TrimSpace(shownText)
	}
	return reflect.DeepEqual(sent, inEffect)
}
