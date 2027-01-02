package alerts

import (
	"testing"

	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
)

// The alerts read from a removed Proxmox connection end with it. Anything else
// that carries its name or an ID like it has another owner.
func TestOnlyItsOwnAlertsEndWithAProxmoxConnection(t *testing.T) {
	t.Parallel()
	alert := func(alertType, resourceID, instance, resourceType string, more map[string]any) *Alert {
		metadata := map[string]any{"resourceType": resourceType}
		for key, value := range more {
			metadata[key] = value
		}
		return &Alert{ID: alertType + "|" + resourceID, Type: alertType, ResourceID: resourceID, Instance: instance, Metadata: metadata}
	}
	incident := alert("backup-posture-incident", "pbs-f611797ee465f279", "", "pbs", nil)
	incident.CanonicalKind = string(alertspecs.AlertSpecKindProviderIncident)

	for _, tc := range []struct {
		name  string
		alert *Alert
		ends  bool
	}{
		{"PBS offline", alert("offline", "pbs-old", "old", "pbs", nil), true},
		{"PMG offline", alert("offline", "pmg-old", "old", "pmg", nil), true},
		{"PVE connection", alert(connectionDegradedAlertType, "pve:old", "", "connection", map[string]any{"connectionType": "pve"}), true},
		{"PBS connection", alert(connectionDegradedAlertType, "pbs:old", "", "connection", map[string]any{"connectionType": "pbs"}), true},
		{"configured PBS offline", alert("offline", "pbs-kept", "kept", "pbs", nil), false},
		{"TrueNAS connection", alert(connectionDegradedAlertType, "truenas:old", "", "connection", map[string]any{"connectionType": "truenas"}), false},
		{"PBS CPU", alert("cpu", "pbs-old", "old", "pbs", nil), true},
		{"PBS datastore usage", alert("usage", "pbs-old-backups", "pbs-old", "storage", nil), true},
		{"PBS datastore offline", alert("offline", "pbs-old-backups", "pbs-old", "storage", nil), true},
		{"PMG queue", alert("queue-depth", "pmg-old", "old", "pmg", nil), true},
		{"PVE node", alert("connectivity", "old-pve1", "old", "node", nil), true},
		{"PVE VM", alert("powered-off", "old:pve1:100", "old", "vm", nil), true},
		{"PVE container", alert("memory", "old:pve1:101", "old", "Container", nil), true},
		{"PVE snapshot", alert("snapshot-age", "old:pve1:101", "old", "system-container", nil), true},
		{"PVE storage", alert("usage", "old-pve1-local", "old", "storage", nil), true},
		{"Ceph pool read from PVE", alert("usage", "old-ceph-pool-rbd", "old", "storage", map[string]any{"cephSource": "proxmox-api"}), true},
		{"Ceph pool read by an agent", alert("usage", "cephbox-ceph-pool-rbd", "cephbox", "storage", map[string]any{"cephSource": "host-agent"}), false},
		{"Ceph pool saved by an older version", alert("usage", "cephbox-ceph-pool-rbd", "cephbox", "storage", nil), false},
		{"PVE disk", alert("disk-health", "old-pve1-sda", "old", "proxmox-disk", nil), true},
		{"PVE storage named by its cluster", alert("usage", "kept-pve1-local", "homelab", "storage", nil), false},
		{"storage of a PVE connection named like a PBS server", alert("usage", "pbs-lab-pve1-local", "pbs-lab", "storage", nil), false},
		{"PBS server named like a kept PVE connection", alert("offline", "pbs-homelab", "homelab", "pbs", nil), true},
		{"PVE guest of a kept connection", alert("memory", "kept:pve1:101", "kept", "vm", nil), false},
		{"datastore of a kept server", alert("usage", "pbs-kept-backups", "pbs-kept", "storage", nil), false},
		{"TrueNAS pool", alert("usage", "pool-tank", "nas", "storage", map[string]any{"platformType": "truenas"}), false},
		{"TrueNAS pool saved by an older version", alert("usage", "pool-tank", "nas", "storage", map[string]any{"resourceSources": []any{"truenas"}}), false},
		{"agent disk", alert("disk", "agent:nas/disk", "nas", "storage", nil), false},
		{"backup age", alert("backup-age", "old:pve1:100", "old", "vm", map[string]any{"source": "PVE"}), true},
		{"backup age in PBS of a guest of a removed connection", alert("backup-age", "old:pve1:100", "old", "vm", map[string]any{"source": "PBS"}), false},
		{"backup age of a kept guest", alert("backup-age", "kept:pve1:100", "kept", "vm", nil), false},
		{"backup age of an unknown guest", alert("backup-age", "backup:100", "", "vm", nil), false},
		{"without an instance", alert("usage", "somewhere", "", "storage", nil), false},
		{"datastore with a server-like ID", alert("offline", "pbs-f611797ee465f279", "old", "pbs", nil), false},
		{"provider incident", incident, false},
		{"package updates", alert(packageUpdateAlert, "pbs-old", "old", "pbs", nil), false},
		{"requested from Patrol", alert(RequestedDownAlertType, "pbs-old", "old", "pbs", nil), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestManager(t)
			m.mu.Lock()
			m.activeAlerts[tc.alert.ID] = tc.alert
			m.mu.Unlock()
			m.ResolveRemovedConnectionAlerts(map[string]struct{}{
				"pbs-kept": {}, "pbs:kept": {}, PVEInstanceKey("kept"): {}, PVEInstanceKey("homelab"): {}, PVEInstanceKey("pbs-lab"): {},
			})
			if ended := len(m.GetActiveAlerts()) == 0; ended != tc.ends {
				t.Fatalf("alert ended = %t, want %t", ended, tc.ends)
			}
		})
	}
}

// Only PVE and PBS polls check the age of backups. Without either, nothing
// would ever close such an alert.
func TestBackupAgeAlertsEndWithTheLastConnectionThatReadsBackups(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		left map[string]struct{}
		open int
	}{
		"none":     {nil, 0},
		"PMG only": {map[string]struct{}{"pmg:mail": {}, "pmg-mail": {}}, 0},
		"PBS":      {map[string]struct{}{"pbs:kept": {}, "pbs-kept": {}}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			m := newTestManager(t)
			m.mu.Lock()
			m.activeAlerts["orphan"] = &Alert{ID: "orphan", Type: "backup-age", ResourceID: "backup:100"}
			m.activeAlerts["guest"] = &Alert{ID: "guest", Type: "backup-age", ResourceID: "old:pve1:100", Instance: "old", Metadata: map[string]any{"source": "PVE"}}
			m.mu.Unlock()
			m.ResolveRemovedConnectionAlerts(tc.left)
			if open := m.GetActiveAlerts(); len(open) != tc.open {
				t.Fatalf("%d alerts open, want %d: %+v", len(open), tc.open, open)
			}
		})
	}
}
