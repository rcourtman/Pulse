package monitoring

import (
	"slices"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// resourceSourceIDStore tells under which IDs a source reports resources.
type resourceSourceIDStore interface {
	SourceIDs(source unifiedresources.DataSource, wanted map[string]struct{}) map[string][]string
}

// platformConnectionRoster lists the connections a platform poller reads.
type platformConnectionRoster interface {
	MonitoredConnectionIDs(orgID string, saved bool) (map[string]struct{}, bool)
}

// platformConnectionID returns the connection part of a TrueNAS source ID
// ("system:<id>/pool:tank") or a vSphere one ("<id>:vm:vm-1").
func platformConnectionID(source unifiedresources.DataSource, sourceID string) string {
	if source == unifiedresources.SourceTrueNAS {
		system, _, _ := strings.Cut(sourceID, "/")
		id, _ := strings.CutPrefix(system, "system:")
		return id
	}
	id, _, _ := strings.Cut(sourceID, ":")
	return id
}

// resolveRemovedPlatformConnectionAlerts resolves the alerts of TrueNAS and
// vSphere connections that were deleted or turned off. Nothing reads such a
// connection again, so neither its own alert nor its resources' alerts would
// ever be evaluated. A resource that is only missing from the inventory proves
// nothing by itself, so each alert remembers the connection its resource is read
// from. See trueNASResourceGone for what a working connection no longer lists.
func (m *Monitor) resolveRemovedPlatformConnectionAlerts(store resourceSourceIDStore, resources []unifiedresources.Resource, scope mockModeScope, providers supplementalProviderSet) {
	if m == nil || m.alertManager == nil || store == nil {
		return
	}
	rosters := make(map[unifiedresources.DataSource]platformConnectionRoster)
	for _, source := range []unifiedresources.DataSource{unifiedresources.SourceTrueNAS, unifiedresources.SourceVMware} {
		if roster, ok := providers.manual[source].(platformConnectionRoster); ok {
			rosters[source] = roster
		}
	}
	if len(rosters) == 0 {
		return
	}
	owners := m.alertManager.PlatformAlertOwners()
	if len(owners) == 0 {
		return
	}

	present := make(map[string]string, len(owners))
	for owner := range owners {
		present[owner.ResourceID] = ""
	}
	wanted := make(map[unifiedresources.DataSource]map[string]struct{})
	inventory := make(map[string]struct{}, len(owners))
	for i := range resources {
		id := resources[i].ID
		if _, alerting := present[id]; !alerting {
			continue
		}
		inventory[id] = struct{}{}
		// A resource with another source stays monitored without this one.
		if sources := resources[i].Sources; len(sources) == 1 && rosters[sources[0]] != nil {
			if wanted[sources[0]] == nil {
				wanted[sources[0]] = make(map[string]struct{})
			}
			wanted[sources[0]][id] = struct{}{}
		}
	}
	for source, ids := range wanted {
		read, _ := rosters[source].MonitoredConnectionIDs(providers.orgID, false)
		for resourceID, sourceIDs := range store.SourceIDs(source, ids) {
			connection := platformConnectionID(source, sourceIDs[0])
			shared := false
			for _, other := range sourceIDs[1:] {
				shared = shared || platformConnectionID(source, other) != connection
			}
			if shared {
				continue
			}
			if _, known := read[connection]; known {
				present[resourceID] = string(source) + ":" + connection
			} else {
				// The connection was deleted after this inventory was read, so
				// what the alert already remembers still holds.
				delete(present, resourceID)
			}
		}
	}

	trueNAS := trueNASInventories(store, resources)
	saved := make(map[unifiedresources.DataSource]func(string) bool)
	record := make(map[string]string)
	removed := make(map[alerts.PlatformAlertOwner]struct{})
	for owner := range owners {
		if _, ok := inventory[owner.ResourceID]; ok {
			m.forgetTrueNASAbsence(owner.ResourceID)
			if connection, settled := present[owner.ResourceID]; settled && connection != owner.Connection {
				record[owner.ResourceID] = connection
			}
			continue
		}
		platform, connection, _ := strings.Cut(owner.Connection, ":")
		if platform == "" {
			platform = string(owner.Platform)
		}
		source := unifiedresources.DataSource(platform)
		roster := rosters[source]
		if roster == nil {
			continue
		}
		if read, _ := roster.MonitoredConnectionIDs(providers.orgID, false); monitorsConnection(read, connection) {
			if source == unifiedresources.SourceTrueNAS && m.trueNASResourceGone(owner, trueNAS[connection]) {
				removed[owner] = struct{}{}
			}
			continue
		}
		// The poller may not have read the settings yet, so they decide.
		if saved[source] == nil {
			enabled, known := roster.MonitoredConnectionIDs(providers.orgID, true)
			saved[source] = func(id string) bool { return !known || monitorsConnection(enabled, id) }
		}
		if !saved[source](connection) {
			removed[owner] = struct{}{}
		}
	}
	scope.run(func() { m.alertManager.RecordAlertConnections(record) })
	if len(removed) > 0 {
		scope.run(func() { m.alertManager.ResolveRemovedPlatformAlerts(removed) })
		m.syncAlertsToState()
	}
}

// monitorsConnection reports whether connection is among ids. An alert that
// does not know its connection can belong to any of them.
func monitorsConnection(ids map[string]struct{}, connection string) bool {
	if connection == "" {
		return len(ids) > 0
	}
	_, ok := ids[connection]
	return ok
}

// trueNASAbsencePolls is how many polls in a row must leave a resource out
// before its alerts close.
const trueNASAbsencePolls = 3

// trueNASInventory is what one published poll of a TrueNAS connection listed.
type trueNASInventory struct {
	polledAt time.Time
	unread   []unifiedresources.TrueNASUnread
	hasApps  bool
	// poolDown means a listed pool is not imported, so its datasets are not listed.
	poolDown bool
}

type trueNASAbsence struct {
	polledAt time.Time
	polls    int
}

// trueNASInventories returns the published inventory of each TrueNAS
// connection, by connection ID.
func trueNASInventories(store resourceSourceIDStore, resources []unifiedresources.Resource) map[string]*trueNASInventory {
	systems := make(map[string]struct{})
	byResource := make(map[string]*trueNASInventory)
	for i := range resources {
		resource := &resources[i]
		if resource.Type != unifiedresources.ResourceTypeAgent || resource.TrueNAS == nil {
			continue
		}
		systems[resource.ID] = struct{}{}
		byResource[resource.ID] = &trueNASInventory{
			polledAt: resource.SourceStatus[unifiedresources.SourceTrueNAS].LastSeen,
			unread:   resource.TrueNAS.Unread,
		}
	}
	if len(systems) == 0 {
		return nil
	}
	for i := range resources {
		if resources[i].ParentID == nil {
			continue
		}
		system := byResource[*resources[i].ParentID]
		if system == nil {
			continue
		}
		switch resources[i].Type {
		case unifiedresources.ResourceTypeAppContainer:
			system.hasApps = system.hasApps || resources[i].TrueNAS != nil
		case unifiedresources.ResourceTypeStorage:
			system.poolDown = system.poolDown || resources[i].Status == unifiedresources.StatusOffline
		}
	}
	inventories := make(map[string]*trueNASInventory, len(systems))
	for resourceID, sourceIDs := range store.SourceIDs(unifiedresources.SourceTrueNAS, systems) {
		if len(sourceIDs) == 1 {
			inventories[platformConnectionID(unifiedresources.SourceTrueNAS, sourceIDs[0])] = byResource[resourceID]
		}
	}
	return inventories
}

// trueNASResourceGone reports whether TrueNAS itself no longer lists the subject
// of an alert: a deleted app or dataset, an exported pool, a pulled disk. It
// takes several polls that did read that list, and a failed read is not one.
func (m *Monitor) trueNASResourceGone(owner alerts.PlatformAlertOwner, inventory *trueNASInventory) bool {
	if inventory == nil || inventory.polledAt.IsZero() || owner.Connection == "" || !inventory.lists(owner.ResourceType) {
		return false
	}
	m.trueNASAbsencesMu.Lock()
	defer m.trueNASAbsencesMu.Unlock()
	absence := m.trueNASAbsences[owner.ResourceID]
	// One poll is published many times.
	if inventory.polledAt.After(absence.polledAt) {
		absence.polledAt = inventory.polledAt
		absence.polls++
		if m.trueNASAbsences == nil {
			m.trueNASAbsences = make(map[string]trueNASAbsence)
		}
		m.trueNASAbsences[owner.ResourceID] = absence
	}
	if absence.polls < trueNASAbsencePolls {
		return false
	}
	delete(m.trueNASAbsences, owner.ResourceID)
	return true
}

func (m *Monitor) forgetTrueNASAbsence(resourceID string) {
	m.trueNASAbsencesMu.Lock()
	defer m.trueNASAbsencesMu.Unlock()
	delete(m.trueNASAbsences, resourceID)
}

// lists reports whether this poll read the list that names resources of a type.
func (i *trueNASInventory) lists(resourceType string) bool {
	unread := func(kind string) bool {
		return slices.ContainsFunc(i.unread, func(item unifiedresources.TrueNASUnread) bool { return item.Kind == kind })
	}
	switch resourceType {
	case "physical_disk", "truenas disk":
		// A poll fails as a whole when it cannot read these.
		return true
	case "truenas dataset":
		return !i.poolDown
	case "storage", "truenas pool":
		// "storage" is a pool or a dataset.
		return !i.poolDown && !unread("boot-pool")
	case "app-container":
		// TrueNAS can answer with an empty list while its app service is down.
		return i.hasApps && !unread("apps")
	default:
		return false
	}
}
