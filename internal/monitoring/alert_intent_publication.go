package monitoring

import (
	"slices"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// alertIntentPublicationStore returns the active resource store when alert
// evaluation may consult canonical operator intent (for example, maintenance
// windows and mutes).
func (m *Monitor) alertIntentPublicationStore() (ResourceStoreInterface, bool) {
	if m == nil || m.state == nil || m.alertManager == nil {
		return nil, false
	}
	store := m.captureResourceStoreBinding().store
	if store == nil {
		return nil, false
	}
	return store, true
}

func resourceStoreNeedsColdPublish(store ResourceStoreInterface) bool {
	timed, ok := store.(interface{ LastRebuiltAt() time.Time })
	return ok && timed.LastRebuiltAt().IsZero()
}

// ensurePVEGuestsPublishedForAlerts catches the unified resource registry up
// before staged guest alert checks run when the registry has not published yet,
// does not contain a newly observed guest, or still parents a migrated guest
// under a different node. Steady-state polls perform only O(guests) read
// lookups and trigger no rebuild.
func (m *Monitor) ensurePVEGuestsPublishedForAlerts(instance string, vms []models.VM, containers []models.Container) {
	if len(vms) == 0 && len(containers) == 0 {
		return
	}
	store, ok := m.alertIntentPublicationStore()
	if !ok {
		return
	}
	if resourceStoreNeedsColdPublish(store) {
		m.updateResourceStore(m.currentStateWithScope())
		return
	}
	resolver, hasResolver := store.(resourceIntentIdentityReader)
	if !hasResolver {
		return
	}
	ancestors, hasAncestors := store.(resourceIntentAncestorReader)
	trimmedInstance := strings.TrimSpace(instance)
	guestNeedsPublish := func(guestID, node string) bool {
		guestID = strings.TrimSpace(guestID)
		if guestID == "" {
			return false
		}
		canonicalID, found := resolver.ResolveCanonicalResourceID(guestID)
		if !found {
			return true
		}
		node = strings.TrimSpace(node)
		if !hasAncestors || node == "" {
			return false
		}
		nodeSourceID := node
		if trimmedInstance != "" {
			nodeSourceID = trimmedInstance + "-" + node
		}
		nodeID, nodeFound := resolver.ResolveCanonicalResourceID(nodeSourceID)
		if !nodeFound {
			_, inState := m.state.GetNode(nodeSourceID)
			return inState
		}
		parents := ancestors.ResolveCanonicalResourceAncestors(canonicalID)
		return !slices.Contains(parents, nodeID)
	}

	for _, vm := range vms {
		if guestNeedsPublish(vm.ID, vm.Node) {
			m.updateResourceStore(m.currentStateWithScope())
			return
		}
	}
	for _, ct := range containers {
		if guestNeedsPublish(ct.ID, ct.Node) {
			m.updateResourceStore(m.currentStateWithScope())
			return
		}
	}
}

// ensurePVENodesPublishedForAlerts catches the unified resource registry up
// before node alert checks run when the registry is cold or missing a polled
// node, so node and connection-degraded alerts honor persisted maintenance
// windows on the first poll after startup.
func (m *Monitor) ensurePVENodesPublishedForAlerts(nodes []models.Node) {
	if len(nodes) == 0 {
		return
	}
	store, ok := m.alertIntentPublicationStore()
	if !ok {
		return
	}
	if resourceStoreNeedsColdPublish(store) {
		m.updateResourceStore(m.currentStateWithScope())
		return
	}
	resolver, hasResolver := store.(resourceIntentIdentityReader)
	if !hasResolver {
		return
	}
	for _, node := range nodes {
		id := strings.TrimSpace(node.ID)
		if id == "" {
			continue
		}
		if _, found := resolver.ResolveCanonicalResourceID(id); !found {
			m.updateResourceStore(m.currentStateWithScope())
			return
		}
	}
}

// ensurePBSInstancePublishedForAlerts catches the unified resource registry up
// before PBS alert checks run when the registry is cold or missing the polled
// PBS instance or any of its datastores.
func (m *Monitor) ensurePBSInstancePublishedForAlerts(instance models.PBSInstance) {
	store, ok := m.alertIntentPublicationStore()
	if !ok {
		return
	}
	instanceID := strings.TrimSpace(instance.ID)
	if instanceID == "" {
		instanceID = strings.TrimSpace(instance.Name)
	}
	if instanceID == "" {
		return
	}
	if resourceStoreNeedsColdPublish(store) {
		m.updateResourceStore(m.currentStateWithScope())
		return
	}
	resolver, hasResolver := store.(resourceIntentIdentityReader)
	if !hasResolver {
		return
	}
	if _, found := resolver.ResolveCanonicalResourceID(instanceID); !found {
		m.updateResourceStore(m.currentStateWithScope())
		return
	}
	for _, ds := range instance.Datastores {
		dsName := strings.TrimSpace(ds.Name)
		if dsName == "" {
			continue
		}
		if _, found := resolver.ResolveCanonicalResourceID(instanceID + "/" + dsName); !found {
			m.updateResourceStore(m.currentStateWithScope())
			return
		}
	}
}
