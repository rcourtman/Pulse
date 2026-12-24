package alerts

import (
	"testing"

	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
)

// Only the two alerts a server raises about its own availability may end with
// it. Everything else that carries its ID has another owner.
func TestOnlyConnectionAvailabilityAlertsEndWithAServer(t *testing.T) {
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
		{"PBS CPU", alert("cpu", "pbs-old", "old", "pbs", nil), false},
		{"PBS datastore usage", alert("usage", "pbs-old-backups", "pbs-old", "storage", nil), false},
		{"PBS datastore offline", alert("offline", "pbs-old-backups", "pbs-old", "storage", nil), false},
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
			m.ResolveRemovedConnectionAlerts(map[string]struct{}{"pbs-kept": {}, "pbs:kept": {}})
			if ended := len(m.GetActiveAlerts()) == 0; ended != tc.ends {
				t.Fatalf("alert ended = %t, want %t", ended, tc.ends)
			}
		})
	}
}
