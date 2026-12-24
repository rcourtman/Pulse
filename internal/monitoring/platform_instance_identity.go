package monitoring

import "github.com/rcourtman/pulse-go-rewrite/internal/config"

// PBSMonitorResourceID is the stable runtime identity used by PBS state,
// alerts, and canonical-resource alias resolution for one configured instance.
func PBSMonitorResourceID(instanceName string) string {
	return "pbs-" + instanceName
}

// PMGMonitorResourceID is the stable runtime identity used by PMG state,
// alerts, and canonical-resource alias resolution for one configured instance.
func PMGMonitorResourceID(instanceName string) string {
	return "pmg-" + instanceName
}

// resolveRemovedConnectionAlerts resolves restored availability alerts of
// Proxmox servers that are no longer configured. Removing a server rebuilds the
// monitor, and nothing polls that server again to close its alert.
func (m *Monitor) resolveRemovedConnectionAlerts(cfg *config.Config) {
	// A server list that cannot be read also loads as empty.
	if len(cfg.PVEInstances)+len(cfg.PBSInstances)+len(cfg.PMGInstances) == 0 {
		return
	}
	configured := make(map[string]struct{})
	for i := range cfg.PVEInstances {
		configured["pve:"+cfg.PVEInstances[i].Name] = struct{}{}
	}
	for i := range cfg.PBSInstances {
		name := cfg.PBSInstances[i].Name
		configured["pbs:"+name] = struct{}{}
		configured[PBSMonitorResourceID(name)] = struct{}{}
	}
	for i := range cfg.PMGInstances {
		name := cfg.PMGInstances[i].Name
		configured["pmg:"+name] = struct{}{}
		configured[PMGMonitorResourceID(name)] = struct{}{}
	}
	m.alertManager.ResolveRemovedConnectionAlerts(configured)
}
