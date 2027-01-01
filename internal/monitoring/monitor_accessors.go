package monitoring

import (
	"sort"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

const (
	// BackupCollectionDisabledReasonBackups reports that MonitorBackups is false
	// on a PVE or PBS connection.
	BackupCollectionDisabledReasonBackups = "backups_disabled"
	// BackupCollectionDisabledReasonDatastores reports that MonitorDatastores is
	// false on a PBS connection, which also skips PBS backup snapshot polling.
	BackupCollectionDisabledReasonDatastores = "datastores_disabled"
)

// DisabledBackupCollectionConnection identifies a configured Proxmox connection
// whose backup inventory collection is disabled.
type DisabledBackupCollectionConnection struct {
	Instance string `json:"instance"`
	Reason   string `json:"reason"`
}

// BackupCollectionStatus reports whether global backup polling is enabled and
// names any configured connections in the requested source family (PVE or PBS)
// whose backup inventory collection is turned off.
type BackupCollectionStatus struct {
	PollingEnabled      bool                                 `json:"pollingEnabled"`
	DisabledConnections []DisabledBackupCollectionConnection `json:"disabledConnections,omitempty"`
}

// GetConfig returns the current configuration used by the monitor
func (m *Monitor) GetConfig() *config.Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config
}

// EditConfig runs edit while neither requests nor this monitor's polls can read
// the configuration. Requests read it under config.Mu and polls under m.mu, so
// a change a poll may see needs both, taken in the repository's lock order.
// edit must not do I/O, take either lock, or look up a monitor. A nil monitor
// has no polls, and edit then runs under config.Mu alone.
func (m *Monitor) EditConfig(edit func()) {
	config.Mu.Lock()
	defer config.Mu.Unlock()
	if m != nil {
		m.mu.Lock()
		defer m.mu.Unlock()
	}
	edit()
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

// PVEBackupCollectionStatus reports the effective global backup polling flag
// and any configured PVE connections with MonitorBackups disabled. Returns
// (status, false) when no configuration is attached to the monitor.
func (m *Monitor) PVEBackupCollectionStatus() (BackupCollectionStatus, bool) {
	return m.backupCollectionStatus(true)
}

// PBSBackupCollectionStatus reports the effective global backup polling flag
// and any configured PBS connections whose backup snapshot collection is
// skipped (MonitorBackups disabled or MonitorDatastores disabled). Returns
// (status, false) when no configuration is attached to the monitor.
func (m *Monitor) PBSBackupCollectionStatus() (BackupCollectionStatus, bool) {
	return m.backupCollectionStatus(false)
}

func (m *Monitor) backupCollectionStatus(pve bool) (BackupCollectionStatus, bool) {
	if m == nil {
		return BackupCollectionStatus{}, false
	}

	m.runtimePollingMu.RLock()
	var pollingOverride *bool
	if m.runtimePollingOverride.backupEnabled != nil {
		value := *m.runtimePollingOverride.backupEnabled
		pollingOverride = &value
	}
	m.runtimePollingMu.RUnlock()

	// Take config.Mu before m.mu to match the repository's lock ordering.
	config.Mu.RLock()
	m.mu.RLock()
	if m.config == nil {
		m.mu.RUnlock()
		config.Mu.RUnlock()
		return BackupCollectionStatus{}, false
	}

	pollingEnabled := m.config.EnableBackupPolling
	if pollingOverride != nil {
		pollingEnabled = *pollingOverride
	}

	var disabled []DisabledBackupCollectionConnection
	seen := make(map[string]struct{})
	if pve {
		for _, inst := range m.config.PVEInstances {
			if inst.MonitorBackups {
				continue
			}
			name := strings.TrimSpace(inst.Name)
			if name == "" {
				continue
			}
			key := strings.ToLower(name)
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}
			disabled = append(disabled, DisabledBackupCollectionConnection{
				Instance: name,
				Reason:   BackupCollectionDisabledReasonBackups,
			})
		}
	} else {
		for _, inst := range m.config.PBSInstances {
			var reason string
			switch {
			case !inst.MonitorBackups:
				reason = BackupCollectionDisabledReasonBackups
			case !inst.MonitorDatastores:
				reason = BackupCollectionDisabledReasonDatastores
			default:
				continue
			}
			name := strings.TrimSpace(inst.Name)
			if name == "" {
				continue
			}
			key := strings.ToLower(name)
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}
			disabled = append(disabled, DisabledBackupCollectionConnection{
				Instance: name,
				Reason:   reason,
			})
		}
	}
	m.mu.RUnlock()
	config.Mu.RUnlock()

	sort.Slice(disabled, func(i, j int) bool {
		left := strings.ToLower(disabled[i].Instance)
		right := strings.ToLower(disabled[j].Instance)
		if left != right {
			return left < right
		}
		return disabled[i].Instance < disabled[j].Instance
	})

	return BackupCollectionStatus{
		PollingEnabled:      pollingEnabled,
		DisabledConnections: disabled,
	}, true
}
