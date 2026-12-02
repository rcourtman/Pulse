package monitoring

import "github.com/rcourtman/pulse-go-rewrite/internal/config"

// GetConfig returns the current configuration used by the monitor
func (m *Monitor) GetConfig() *config.Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config
}

// TryGetConfig returns the monitor's configuration without blocking if m.mu is
// write-locked, reporting contended=true when the caller must defer off-path.
func (m *Monitor) TryGetConfig() (*config.Config, bool) {
	if m == nil {
		return nil, false
	}
	if !m.mu.TryRLock() {
		return nil, true
	}
	defer m.mu.RUnlock()
	return m.config, false
}

// ConfiguredIntegrationSummary reports which infrastructure integrations are
// configured on this monitor, captured under the monitor read lock so callers
// never read live config slices concurrently with runtime discovery writes.
type ConfiguredIntegrationSummary struct {
	Proxmox bool
	PBS     bool
	PMG     bool
	Docker  bool
	Storage bool
}

// ConfiguredIntegrationSummary returns a synchronized value snapshot of the
// configured infrastructure integrations on this monitor.
func (m *Monitor) ConfiguredIntegrationSummary() ConfiguredIntegrationSummary {
	if m == nil {
		return ConfiguredIntegrationSummary{}
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.config == nil {
		return ConfiguredIntegrationSummary{}
	}
	hasProxmox := len(m.config.PVEInstances) > 0
	hasPBS := len(m.config.PBSInstances) > 0
	return ConfiguredIntegrationSummary{
		Proxmox: hasProxmox,
		PBS:     hasPBS,
		PMG:     len(m.config.PMGInstances) > 0,
		Docker:  m.config.EnableProxmoxGuestDockerDetection || m.config.EnableProxmoxGuestDockerInventory,
		Storage: hasProxmox || hasPBS,
	}
}
