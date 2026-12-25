package monitoring

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
)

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

// resolveRemovedConnectionAlerts resolves the restored alerts of Proxmox
// servers that are no longer configured. Removing or renaming a server rebuilds
// the monitor, and nothing checks what that server reported again.
func (m *Monitor) resolveRemovedConnectionAlerts(cfg *config.Config) {
	if mock.IsMockEnabled() {
		return // Demo alerts name connections that are never configured.
	}
	if len(cfg.PVEInstances)+len(cfg.PBSInstances)+len(cfg.PMGInstances) == 0 && !m.savedServerListIsEmpty() {
		return
	}
	configured := make(map[string]struct{})
	for i := range cfg.PVEInstances {
		instance := &cfg.PVEInstances[i]
		configured["pve:"+instance.Name] = struct{}{}
		// PVE alerts carry the connection's name or its cluster's.
		for _, name := range []string{instance.Name, strings.TrimSpace(instance.Name), strings.TrimSpace(instance.ClusterName)} {
			configured[alerts.PVEInstanceKey(name)] = struct{}{}
		}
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

// savedServerListIsEmpty reports whether the last server was really removed. A
// list that is missing or cannot be read also loads as empty, and reading a
// damaged one moves it aside and saves an empty list in its place.
func (m *Monitor) savedServerListIsEmpty() bool {
	if m.configPersist == nil {
		return false
	}
	saved, err := m.configPersist.LoadNodesConfig()
	if err != nil || len(saved.PVEInstances)+len(saved.PBSInstances)+len(saved.PMGInstances) != 0 {
		return false
	}
	file := filepath.Join(m.configPersist.DataDir(), "nodes.enc")
	if _, err := os.Stat(file); err != nil {
		return false
	}
	damaged, err := filepath.Glob(file + ".corrupted-*")
	return err == nil && len(damaged) == 0
}
