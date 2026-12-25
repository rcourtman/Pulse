package alerts

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// pbsPoll is what one poll of a PBS server hands to the alert checks while the
// status of the failed datastores cannot be read.
func pbsPoll(m *Manager, otherRead string, failed ...string) {
	names := []string{"main", "offsite"}
	resource := unifiedresources.Resource{ID: "pbs:b", Type: unifiedresources.ResourceTypePBS, Name: "b", PBS: &unifiedresources.PBSData{DatastoreCount: len(names)}}
	for _, name := range names {
		status, errText := "available", ""
		if slices.Contains(failed, name) {
			status, errText = "unavailable", "Failed to get status"
		}
		resource.PBS.Datastores = append(resource.PBS.Datastores, unifiedresources.PBSDatastoreMeta{Name: name, Status: status, Error: errText, Total: 100, Used: 10})
		m.CheckStorage(models.Storage{ID: "pbs-b-" + name, Name: name, Node: "b", Instance: "pbs-b", Type: "pbs", Status: status, Enabled: true, Total: 100, Used: 10, Free: 90, Usage: 10})
	}
	state, reason := ConnectionStateActive, ""
	if len(failed) > 0 {
		state, reason = ConnectionStateDegraded, "pbs_datastore_status failed on PBS: See Pulse logs for details."
		for _, code := range []string{pbsDatastoreStateIncident, pbsDatastoreErrorIncident} {
			resource.Incidents = append(resource.Incidents, unifiedresources.ResourceIncident{
				Provider: "pulse", NativeID: "pbs-instance:b:" + code, Code: code, Severity: storagehealth.RiskCritical, Summary: code,
			})
		}
	}
	if otherRead != "" {
		state, reason = ConnectionStateDegraded, reason+"\n"+otherRead+" failed on PBS: See Pulse logs for details."
	}
	m.CheckConnection(ConnectionSnapshot{ID: "pbs:b", Name: "b", Type: ConnectionTypePBS, Enabled: true, State: state, StateReason: reason})
	m.SyncUnifiedResourceIncidents([]unifiedresources.Resource{resource})
}

func activeMessages(m *Manager) []string {
	var messages []string
	for _, alert := range m.GetActiveAlerts() {
		messages = append(messages, alert.Message)
	}
	slices.Sort(messages)
	return messages
}

func TestOneFailingPBSDatastoreRaisesOneAlert(t *testing.T) {
	t.Parallel()
	const server = "Backup server b has degraded datastore availability. Affects 1 backup datastore: main"
	polls := func(m *Manager, otherRead string, failed ...string) {
		for range 6 {
			pbsPoll(m, otherRead, failed...)
		}
	}
	setup := func(t *testing.T) *Manager {
		m := newTestManager(t)
		configureUnifiedEvalManager(t, m, unifiedEvalBaseConfig())
		return m
	}
	expect := func(t *testing.T, m *Manager, when string, want ...string) {
		t.Helper()
		if got := activeMessages(m); !slices.Equal(got, want) {
			t.Fatalf("%s: alerts =\n%s\nwant\n%s", when, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}

	t.Run("fails and recovers", func(t *testing.T) {
		m := setup(t)
		polls(m, "", "main")
		expect(t, m, "main fails", server)
		polls(m, "")
		expect(t, m, "main is back")
	})
	t.Run("a second one fails later", func(t *testing.T) {
		m := setup(t)
		polls(m, "", "main")
		// The list is read back from the saved alerts after a restart.
		m.mu.Lock()
		for _, alert := range m.activeAlerts {
			raw, _ := json.Marshal(alert.Metadata)
			alert.Metadata = nil
			if err := json.Unmarshal(raw, &alert.Metadata); err != nil {
				t.Fatal(err)
			}
		}
		m.mu.Unlock()
		polls(m, "", "main", "offsite")
		expect(t, m, "offsite fails too",
			"Backup server b has degraded datastore availability. Affects 2 backup datastores: main, offsite",
			"Storage offsite on node b is unavailable")
	})
	t.Run("another read fails too", func(t *testing.T) {
		m := setup(t)
		polls(m, "pbs_node_metrics", "main")
		got := activeMessages(m)
		if len(got) != 2 || got[0] != server || !strings.HasPrefix(got[1], "Connection 'b' is degraded") {
			t.Fatalf("alerts = %q, want the server's and the connection's", got)
		}
	})
	t.Run("server alert switched off", func(t *testing.T) {
		m := setup(t)
		m.mu.Lock()
		m.config.Overrides = map[string]ThresholdConfig{"pbs:b": {Disabled: true}}
		m.mu.Unlock()
		polls(m, "", "main")
		expect(t, m, "main fails", "Storage main on node b is unavailable")
	})
}
