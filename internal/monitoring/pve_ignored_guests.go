package monitoring

import (
	"maps"
	"slices"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// pveIgnoredGuest identifies a guest within one cluster.
type pveIgnoredGuest struct {
	guestType string
	vmid      int
}

type pveIgnoredGuestSet map[pveIgnoredGuest]struct{}

// ignoredPVEGuests lists the guests, templates included, that are on nodes the
// connection ignores.
func ignoredPVEGuests(instanceCfg *config.PVEInstance, resources []proxmox.ClusterResource) pveIgnoredGuestSet {
	if !instanceCfg.HasNodeFilter() {
		return nil
	}
	ignored := make(pveIgnoredGuestSet)
	for i := range resources {
		if !instanceCfg.AllowsNode(resources[i].Node) {
			ignored[pveIgnoredGuest{strings.TrimSpace(resources[i].Type), resources[i].VMID}] = struct{}{}
		}
	}
	return ignored
}

func (m *Monitor) setIgnoredPVEGuests(instanceName string, ignored pveIgnoredGuestSet) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(ignored) == 0 {
		delete(m.pveIgnoredGuests, instanceName)
		return
	}
	if m.pveIgnoredGuests == nil {
		m.pveIgnoredGuests = make(map[string]pveIgnoredGuestSet)
	}
	m.pveIgnoredGuests[instanceName] = ignored
}

// ignoresPVEGuest reports whether a guest is on a node its connection ignores,
// going by the node when it is known and by the last cluster inventory.
func (m *Monitor) ignoresPVEGuest(instanceName, node, guestType string, vmid int) bool {
	if node != "" {
		if instanceCfg := m.getInstanceConfig(instanceName); instanceCfg != nil && !instanceCfg.AllowsNode(node) {
			return true
		}
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ignored := m.pveIgnoredGuests[instanceName][pveIgnoredGuest{guestType, vmid}]
	return ignored
}

// ignoredPVEGuestLookupLocked returns the same answer from a copy, because
// alerting asks while it holds its own lock. An empty instance, as for a backup
// only PBS knows, asks about any connection. Caller holds mu.
func (m *Monitor) ignoredPVEGuestLookupLocked() func(instance, node, guestType string, vmid int) bool {
	ignoredByInstance := maps.Clone(m.pveIgnoredGuests) // The sets are replaced, never changed.
	filters := make(map[string]config.PVEInstance)
	if m.config != nil {
		for _, instance := range m.config.PVEInstances {
			if instance.HasNodeFilter() {
				filters[instance.Name] = config.PVEInstance{
					IncludeNodes: slices.Clone(instance.IncludeNodes),
					ExcludeNodes: slices.Clone(instance.ExcludeNodes),
				}
			}
		}
	}
	return func(instanceName, node, guestType string, vmid int) bool {
		guest := pveIgnoredGuest{guestType, vmid}
		if instanceName == "" {
			for _, guests := range ignoredByInstance {
				if _, ignored := guests[guest]; ignored {
					return true
				}
			}
			return false
		}
		if filter, filtered := filters[instanceName]; filtered && node != "" && !filter.AllowsNode(node) {
			return true
		}
		_, ignored := ignoredByInstance[instanceName][guest]
		return ignored
	}
}
