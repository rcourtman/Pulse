package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rs/zerolog"
)

func TestUnifiedIncidentClearLoggingDoesNotBlockPeerEvaluation(t *testing.T) {
	m := newTestManager(t)
	configureUnifiedEvalManager(t, m, unifiedEvalBaseConfig())

	pool := func(id string) unifiedresources.Resource {
		return unifiedresources.Resource{
			ID:         "storage:" + id,
			Type:       unifiedresources.ResourceTypeStorage,
			Name:       id,
			ParentName: "truenas-main",
			Sources:    []unifiedresources.DataSource{unifiedresources.SourceTrueNAS},
			Storage:    &unifiedresources.StorageMeta{Platform: "truenas", Topology: "pool", IsZFS: true},
			Incidents: []unifiedresources.ResourceIncident{{
				Provider: "truenas", NativeID: id, Code: "truenas_volume_status",
				Severity: storagehealth.RiskWarning, Summary: "Pool is degraded",
			}},
		}
	}
	recovered, stillDegraded := pool("recovered"), pool("still-degraded")
	duplicate := unifiedresources.Resource{
		ID:           "disk:sda",
		Name:         "sda",
		Type:         unifiedresources.ResourceTypePhysicalDisk,
		PhysicalDisk: &unifiedresources.PhysicalDiskMeta{DevPath: "/dev/sda"},
		Incidents:    stillDegraded.Incidents,
	}
	m.SyncUnifiedResourceIncidents([]unifiedresources.Resource{recovered, duplicate, stillDegraded})
	original := make(map[string]Alert)
	for _, alert := range m.GetActiveAlerts() {
		original[alert.ResourceID] = alert
	}
	if len(original) != 3 || original[recovered.ID].ID == "" || original[duplicate.ID].ID == "" || original[stillDegraded.ID].ID == "" {
		t.Fatalf("expected three active provider incidents, got %v", alertKeys(m))
	}

	// Once the disk is linked to its pool, only the pool's copy of the
	// incident stays eligible. Both readings still report degradation.
	duplicate.ParentID = &stillDegraded.ID
	recovered.Incidents = nil
	next := []unifiedresources.Resource{recovered, duplicate, stillDegraded}

	peer := platformConnectionSnapshot("peer-pbs", "Peer PBS", ConnectionStateStale)
	peer.Type = ConnectionTypePBS
	for range 2 {
		m.CheckConnection(peer)
	}
	peerID := canonicalDiscreteStateStateID(peer.ID, connectionDegradedStateKey)
	if testHasActiveAlert(t, m, peerID) {
		t.Fatal("peer must still need one observation")
	}
	resolutions := make(chan *ResolvedAlert, 3)
	m.SetResolvedAlertCallback(func(alert *ResolvedAlert) { resolutions <- alert })

	count := captureTestLogs(t)
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	testLogCapture.mu.Lock()
	testLogCapture.hook = func(level zerolog.Level, message string) {
		if level == zerolog.InfoLevel && message == "Alert cleared" {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-release
		}
	}
	testLogCapture.mu.Unlock()

	syncDone := make(chan struct{})
	var peerDone chan struct{}
	go func() {
		defer close(syncDone)
		m.SyncUnifiedResourceIncidents(next)
	}()
	defer func() {
		close(release)
		<-syncDone
		if peerDone != nil {
			<-peerDone
		}
		testLogCapture.mu.Lock()
		testLogCapture.hook = nil
		testLogCapture.mu.Unlock()
		if got := count(zerolog.InfoLevel, "Alert cleared"); got != 2 {
			t.Errorf("clear diagnostics = %d, want 2", got)
		}
		m.SyncUnifiedResourceIncidents(next)
		if got := count(zerolog.InfoLevel, "Alert cleared"); got != 2 {
			t.Errorf("repeat reconciliation emitted another clear diagnostic: %d", got)
		}
	}()

	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("reconciliation never reached the clear diagnostic")
	}
	type state struct {
		active   []Alert
		resolved []models.ResolvedAlert
	}
	result := make(chan state, 1)
	peerDone = make(chan struct{})
	go func() {
		defer close(peerDone)
		m.CheckConnection(peer)
		result <- state{m.GetActiveAlerts(), m.GetRecentlyResolved()}
	}()

	select {
	case got := <-result:
		active := make(map[string]time.Time)
		for _, alert := range got.active {
			active[alert.ID] = alert.StartTime
		}
		originalDegraded := original[stillDegraded.ID]
		if len(active) != 2 || active[peerID].IsZero() || !active[originalDegraded.ID].Equal(originalDegraded.StartTime) {
			t.Errorf("active state = %v, want the new PBS peer and the unchanged degraded pool occurrence", active)
		}
		resolved := make(map[string]time.Time)
		for _, alert := range got.resolved {
			resolved[alert.ID] = alert.StartTime
		}
		if len(resolved) != 2 || !resolved[original[recovered.ID].ID].Equal(original[recovered.ID].StartTime) ||
			!resolved[original[duplicate.ID].ID].Equal(original[duplicate.ID].StartTime) {
			t.Errorf("recent resolutions = %v, want the original recovered and duplicate occurrences", resolved)
		}
	case <-time.After(time.Second):
		t.Fatal("peer evaluation and alert readback stalled behind provider-incident clear logging")
	}

	delivered := make(map[string]time.Time)
	deadline := time.After(time.Second)
	for range 2 {
		select {
		case alert := <-resolutions:
			delivered[alert.ID] = alert.StartTime
		case <-deadline:
			t.Fatal("resolution callbacks did not finish while clear logging was held")
		}
	}
	if !delivered[original[recovered.ID].ID].Equal(original[recovered.ID].StartTime) ||
		!delivered[original[duplicate.ID].ID].Equal(original[duplicate.ID].StartTime) {
		t.Errorf("resolution callbacks = %v, want the original recovered and duplicate occurrences", delivered)
	}
}
