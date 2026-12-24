package monitoring

import (
	"strings"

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
// nothing, so each alert remembers the connection its resource is read from.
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

	saved := make(map[unifiedresources.DataSource]func(string) bool)
	record := make(map[string]string)
	removed := make(map[alerts.PlatformAlertOwner]struct{})
	for owner := range owners {
		if _, ok := inventory[owner.ResourceID]; ok {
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
