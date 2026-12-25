package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// restartedManager returns a manager on dataDir, so a second call is Pulse after
// a restart.
func restartedManager(t *testing.T, dataDir string) *Manager {
	t.Helper()
	m := NewManagerWithDataDir(dataDir)
	t.Cleanup(m.Stop)
	m.UpdateConfig(unifiedEvalBaseConfig())
	return m
}

func availabilityCheckResource(check unifiedresources.AvailabilityData, incidents ...unifiedresources.ResourceIncident) unifiedresources.Resource {
	check.TargetID = "printer"
	check.Enabled = true
	check.FailureThreshold = 2
	return unifiedresources.Resource{
		ID: "network-endpoint:printer", Type: unifiedresources.ResourceTypeNetworkEndpoint, Name: "Printer",
		Sources:      []unifiedresources.DataSource{unifiedresources.SourceAvailability},
		Availability: &check, Incidents: incidents,
	}
}

func TestAvailabilityAlertStaysOpenAcrossRestart(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	incident := func(code string) unifiedresources.ResourceIncident {
		return unifiedresources.ResourceIncident{
			Provider: "availability", NativeID: "printer", Code: code, Severity: storagehealth.RiskCritical,
			Source: "availability", Summary: "Printer " + code, StartedAt: now.Add(-time.Hour),
		}
	}
	failing := func(failures int, more ...unifiedresources.AvailabilityObservationLocation) unifiedresources.AvailabilityData {
		location := unifiedresources.AvailabilityObservationLocation{LastChecked: &now, ConsecutiveFailures: failures}
		return unifiedresources.AvailabilityData{
			LastChecked: &now, ConsecutiveFailures: failures, AggregateState: "unavailable", ProbeOutcome: "unreachable",
			TransportOutcome: "unreachable", CertificateMonitoring: true,
			Locations: append([]unifiedresources.AvailabilityObservationLocation{location}, more...),
		}
	}
	passing := unifiedresources.AvailabilityData{
		LastChecked: &now, Available: true, AggregateState: "healthy", ProbeOutcome: "reachable",
		TransportOutcome: "reachable", CertificateMonitoring: true,
	}

	for name, test := range map[string]struct {
		code  string
		after unifiedresources.AvailabilityData
		open  bool
	}{
		"not checked yet":            {"availability_unreachable", unifiedresources.AvailabilityData{Locations: make([]unifiedresources.AvailabilityObservationLocation, 1)}, true},
		"one failure of two":         {"availability_unreachable", failing(1), true},
		"other location not back":    {"availability_unreachable", failing(1, unifiedresources.AvailabilityObservationLocation{}), true},
		"other location not failing": {"availability_unreachable", failing(1, unifiedresources.AvailabilityObservationLocation{LastChecked: &now}), false},
		"passes":                     {"availability_unreachable", passing, false},
		"certificate not read":       {"certificate_expired", failing(1), true},
		"certificate read":           {"certificate_expired", passing, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dataDir := t.TempDir()
			first := restartedManager(t, dataDir)
			first.SyncUnifiedResourceIncidents([]unifiedresources.Resource{availabilityCheckResource(failing(2), incident(test.code))})
			before := first.GetActiveAlerts()
			if len(before) != 1 {
				t.Fatalf("alerts before restart = %+v", before)
			}
			if err := first.AcknowledgeAlert(before[0].ID, "admin"); err != nil {
				t.Fatal(err)
			}
			first.Stop()

			second := restartedManager(t, dataDir)
			for range 3 {
				second.SyncUnifiedResourceIncidents([]unifiedresources.Resource{availabilityCheckResource(test.after)})
			}
			after := second.GetActiveAlerts()
			if !test.open {
				if len(after) != 0 {
					t.Fatalf("a passing check kept its alert: %+v", after)
				}
				return
			}
			if len(after) != 1 || !after[0].Acknowledged || !after[0].StartTime.Equal(before[0].StartTime) {
				t.Fatalf("alert after restart = %+v, want the acknowledged one of before", after)
			}
			// The check fails often enough again: the same alert goes on.
			second.SyncUnifiedResourceIncidents([]unifiedresources.Resource{availabilityCheckResource(failing(2), incident(test.code))})
			after = second.GetActiveAlerts()
			if len(after) != 1 || !after[0].Acknowledged || !after[0].StartTime.Equal(before[0].StartTime) {
				t.Fatalf("alert after the check failed again = %+v", after)
			}
			second.SyncUnifiedResourceIncidents(nil)
			if left := second.GetActiveAlerts(); len(left) != 0 {
				t.Fatalf("a deleted check kept its alert: %+v", left)
			}
		})
	}
}

// A restored alert of a machine that has not been polled yet waits for its
// first reading, but not for ever.
func TestRestoredIncidentWaitsForItsMachine(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	vm := unifiedresources.Resource{
		ID: "vm:101", Type: unifiedresources.ResourceTypeVM, Name: "web",
		Incidents: []unifiedresources.ResourceIncident{{
			Provider: "vmware", NativeID: "alarm-1", Code: "alarm", Severity: storagehealth.RiskCritical,
			Summary: "VM alarm", StartedAt: time.Now().Add(-time.Hour),
		}},
	}
	first := restartedManager(t, dataDir)
	first.SyncUnifiedResourceIncidents([]unifiedresources.Resource{vm})
	first.Stop()

	second := restartedManager(t, dataDir)
	second.SyncUnifiedResourceIncidents(nil)
	if got := second.GetActiveAlerts(); len(got) != 1 {
		t.Fatalf("alert closed before its machine was read: %+v", got)
	}
	second.mu.Lock()
	second.unifiedIncidentTrackingSince = time.Now().Add(-unifiedIncidentRestoreGrace)
	second.mu.Unlock()
	second.SyncUnifiedResourceIncidents(nil)
	if got := second.GetActiveAlerts(); len(got) != 0 {
		t.Fatalf("alert of a machine that is gone stayed open: %+v", got)
	}
}

// Every other check that waits for several failures must also keep its alert
// when the first failure after a restart is below that number.
func TestOfflineAlertsStayOpenOnFirstFailureAfterRestart(t *testing.T) {
	t.Parallel()
	for name, fail := range map[string]func(*Manager){
		"node": func(m *Manager) {
			m.checkNodeOffline(models.Node{ID: "n1", Name: "n1", Instance: "pve", Status: "offline"})
		},
		"pbs": func(m *Manager) { m.checkPBSOffline(models.PBSInstance{ID: "pbs1", Name: "pbs1", Status: "offline"}) },
		"pmg": func(m *Manager) { m.checkPMGOffline(models.PMGInstance{ID: "pmg1", Name: "pmg1", Status: "offline"}) },
		"docker host": func(m *Manager) {
			m.HandleDockerHostOffline(models.DockerHost{ID: "d1", Hostname: "d1", DisplayName: "d1"})
		},
		"machine": func(m *Manager) { m.HandleHostOffline(models.Host{ID: "h1", Hostname: "h1", DisplayName: "h1"}) },
		"connection": func(m *Manager) {
			m.CheckConnection(ConnectionSnapshot{ID: "pve:a", Name: "a", Type: ConnectionTypePVE, State: ConnectionStateUnreachable, Enabled: true})
		},
		"storage": func(m *Manager) {
			m.checkStorageOffline(models.Storage{ID: "s1", Name: "s1", Node: "n1", Status: "offline"})
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dataDir := t.TempDir()
			first := restartedManager(t, dataDir)
			for range 4 {
				fail(first)
			}
			before := first.GetActiveAlerts()
			if len(before) != 1 {
				t.Fatalf("alerts before restart = %+v", before)
			}
			first.Stop()
			second := restartedManager(t, dataDir)
			fail(second)
			after := second.GetActiveAlerts()
			if len(after) != 1 || after[0].ID != before[0].ID || !after[0].StartTime.Equal(before[0].StartTime) || len(second.GetRecentlyResolved()) != 0 {
				t.Fatalf("alert after one failure = %+v, want the one of before %+v", after, before)
			}
		})
	}
}
