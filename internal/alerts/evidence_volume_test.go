package alerts

import (
	"encoding/json"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationaltrust"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// An open alert is saved with its evidence every minute, so evidence that grew
// with every check wrote hundreds of megabytes a day for a problem that stood
// still. The opening and the newest observation are what a reader needs.
func TestSteadyAlertKeepsOpeningAndNewestEvidenceOnly(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	configureUnifiedEvalManager(t, m, unifiedEvalBaseConfig())
	check := unifiedresources.AvailabilityData{LastChecked: &time.Time{}, ConsecutiveFailures: 9, AggregateState: "unavailable"}
	incident := unifiedresources.ResourceIncident{
		Provider: "availability", NativeID: "printer", Code: "availability_unreachable",
		Severity: storagehealth.RiskCritical, Summary: "Printer is down", StartedAt: time.Now(),
	}
	observe := func() {
		m.checkStorageOffline(models.Storage{ID: "s1", Name: "s1", Node: "n1", Status: "offline"})
		m.checkPBSOffline(models.PBSInstance{ID: "pbs1", Name: "pbs1", Status: "offline"})
		m.SyncUnifiedResourceIncidents([]unifiedresources.Resource{availabilityCheckResource(check, incident)})
	}
	for range 4 {
		observe()
	}
	opening := map[string]time.Time{}
	size := map[string]int{}
	for _, alert := range m.GetActiveAlerts() {
		opening[alert.ID] = slices.MinFunc(alert.Evidence, evidenceByTime).ObservedAt
		data, _ := json.Marshal(alert)
		size[alert.ID] = len(data)
	}
	if len(opening) != 3 {
		t.Fatalf("alerts = %d, want 3", len(opening))
	}
	for range 60 {
		observe()
	}
	// An alert saved by an earlier version holds a long trail.
	m.mu.Lock()
	for _, alert := range m.activeAlerts {
		for i := range 40 {
			old := alert.Evidence[0].Clone()
			old.ID += "-" + strconv.Itoa(i)
			alert.Evidence = slices.Insert(alert.Evidence, 1, old)
		}
	}
	m.mu.Unlock()
	observe()
	for _, alert := range m.GetActiveAlerts() {
		if len(alert.Evidence) != 2 {
			t.Errorf("%s keeps %d observations, want 2", alert.ID, len(alert.Evidence))
			continue
		}
		oldest, newest := slices.MinFunc(alert.Evidence, evidenceByTime), slices.MaxFunc(alert.Evidence, evidenceByTime)
		if !oldest.ObservedAt.Equal(opening[alert.ID]) || newest.ObservedAt.Before(alert.LastSeen.Add(-time.Second)) || !newest.ObservedAt.After(oldest.ObservedAt) {
			t.Errorf("%s keeps %s and %s, want the opening %s and the newest %s", alert.ID, oldest.ObservedAt, newest.ObservedAt, opening[alert.ID], alert.LastSeen)
		}
		if data, _ := json.Marshal(alert); len(data) > size[alert.ID]+200 {
			t.Errorf("%s grew from %d to %d bytes", alert.ID, size[alert.ID], len(data))
		}
	}
}

func evidenceByTime(a, b operationaltrust.EvidenceEnvelope) int {
	return a.ObservedAt.Compare(b.ObservedAt)
}
