package alerts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/eventlog"
	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func newEventLogTestManager(t *testing.T) *Manager {
	t.Helper()
	manager := NewManagerWithDataDir(t.TempDir(), WithoutPersistedAlertRestore())
	t.Cleanup(manager.Stop)

	store, err := eventlog.OpenInMemory()
	if err != nil {
		t.Fatalf("open in-memory event log: %v", err)
	}
	manager.SetEventLog(store)

	manager.mu.Lock()
	manager.config.Enabled = true
	manager.config.FlappingEnabled = false
	manager.mu.Unlock()
	return manager
}

func TestConnectivityFullCycleWithEventLog(t *testing.T) {
	t.Parallel()
	manager := newEventLogTestManager(t)
	epoch := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Hour)
	resourceID := "cycle-pbs-1"

	observe := func(connected bool, at time.Time) {
		t.Helper()
		spec, err := buildCanonicalConnectivitySpec(
			resourceID, resourceID, unifiedresources.ResourceTypePBS,
			AlertLevelCritical, 3, false,
		)
		if err != nil {
			t.Fatalf("build spec: %v", err)
		}
		if _, ok := manager.evaluateCanonicalLifecycleAlert(canonicalLifecycleAlertParams{
			Spec: spec,
			Evidence: alertspecs.AlertEvidence{
				ObservedAt:   at,
				Connectivity: &alertspecs.ConnectivityEvidence{Signal: "status", Connected: connected},
			},
			AlertID:      canonicalConnectivityStateID(resourceID),
			AlertType:    "offline",
			ResourceID:   resourceID,
			ResourceName: resourceID,
			Message:      "connectivity cycle test offline",
		}); !ok {
			t.Fatal("evaluateCanonicalLifecycleAlert rejected the spec")
		}
	}

	observe(false, epoch)
	observe(false, epoch.Add(30*time.Second))
	observe(false, epoch.Add(time.Minute))

	alertID := canonicalConnectivityStateID(resourceID)
	testRequireActiveAlert(t, manager, alertID)
	if err := manager.AcknowledgeAlert(alertID, "richard"); err != nil {
		t.Fatalf("AcknowledgeAlert: %v", err)
	}
	if err := manager.UnacknowledgeAlert(alertID); err != nil {
		t.Fatalf("UnacknowledgeAlert: %v", err)
	}

	for i := 0; i < 3; i++ {
		manager.clearResourceOfflineAlert(resourceID, resourceID, "host", "PBS", offlineRecoveryConfirmationsDefault)
	}
	if testHasActiveAlert(t, manager, alertID) {
		t.Fatal("connectivity alert remained active after three healthy polls")
	}

	observe(false, epoch.Add(2*time.Minute))
	observe(false, epoch.Add(150*time.Second))
	observe(false, epoch.Add(3*time.Minute))
	testRequireActiveAlert(t, manager, alertID)
}

func interruptConnectionSnapshot(m *Manager, snap ConnectionSnapshot, gap string) {
	switch gap {
	case "pending":
		snap.State = ConnectionStatePending
	case "unknown":
		snap.State = ConnectionState("unknown")
	case "healthy":
		snap.State = ConnectionStateActive
	case "paused":
		snap.State = ConnectionStatePaused
	case "disabled":
		snap.Enabled = false
	case "offline-policy":
		m.mu.Lock()
		m.config.Overrides[snap.ID] = ThresholdConfig{DisableConnectivity: true}
		m.mu.Unlock()
	}
	m.CheckConnection(snap)
	if gap == "offline-policy" {
		m.mu.Lock()
		delete(m.config.Overrides, snap.ID)
		m.mu.Unlock()
	}
}

func TestConnectionConfirmationInterrupted(t *testing.T) {
	t.Parallel()
	for _, platform := range []ConnectionType{ConnectionTypePVE, ConnectionTypePBS, ConnectionTypePMG, ConnectionTypeVMware, ConnectionTypeTrueNAS} {
		for _, gap := range []string{"pending", "unknown", "healthy", "paused", "disabled", "offline-policy"} {
			t.Run(string(platform)+"/"+gap, func(t *testing.T) {
				m := newEventLogTestManager(t)
				snap := platformConnectionSnapshot("connection-a", "Test connection", ConnectionStateStale)
				snap.Type = platform
				other := snap
				other.ID = "connection-ab"
				key := canonicalDiscreteStateSpecID(snap.ID, connectionDegradedStateKey)
				alertID := canonicalDiscreteStateStateID(snap.ID, connectionDegradedStateKey)
				for range 2 {
					m.CheckConnection(snap)
					m.CheckConnection(other)
				}
				interruptConnectionSnapshot(m, snap, gap)
				m.mu.RLock()
				pending := testCoreHasIncident(m, snap.ID, key)
				otherCount := testCoreConfirmations(m, other.ID, canonicalDiscreteStateSpecID(other.ID, connectionDegradedStateKey))
				m.mu.RUnlock()
				if pending {
					t.Error("interrupted observation retained activation confirmations")
				}
				if otherCount != 2 {
					t.Errorf("interruption changed another connection's count to %d", otherCount)
				}
				for range 2 {
					m.CheckConnection(snap)
					if testHasActiveAlert(t, m, alertID) {
						t.Fatal("non-consecutive degraded observations fired an alert")
					}
				}
				m.CheckConnection(snap)
				testRequireActiveAlert(t, m, alertID)
				m.CheckConnection(other)
				testRequireActiveAlert(t, m, canonicalDiscreteStateStateID(other.ID, connectionDegradedStateKey))
			})
		}
	}
}

func TestConnectionUnknownInterruptsRecoveryWithoutResolving(t *testing.T) {
	t.Parallel()
	for _, gap := range []string{"pending", "unknown"} {
		t.Run(gap, func(t *testing.T) {
			m := newEventLogTestManager(t)
			var fires, resolutions atomic.Int32
			resolved := make(chan struct{}, 2)
			m.mu.Lock()
			m.config.ActivationState = ActivationActive
			m.mu.Unlock()
			m.SetAlertCallback(func(*Alert) { fires.Add(1) })
			m.SetResolvedCallback(func(string) {
				resolutions.Add(1)
				resolved <- struct{}{}
			})
			snap := platformConnectionSnapshot("connection-a", "Test connection", ConnectionStateStale)
			alertID := canonicalDiscreteStateStateID(snap.ID, connectionDegradedStateKey)
			for range 3 {
				m.CheckConnection(snap)
			}
			if err := m.AcknowledgeAlert(alertID, "test-operator"); err != nil {
				t.Fatal(err)
			}
			snap.State = ConnectionStateActive
			for range 2 {
				m.CheckConnection(snap)
			}
			before := testRequireActiveAlert(t, m, alertID).Clone()
			interruptConnectionSnapshot(m, snap, gap)
			after := testRequireActiveAlert(t, m, alertID).Clone()
			if !reflect.DeepEqual(before, after) {
				t.Fatal("unknown observation changed the acknowledged active occurrence")
			}
			for range 2 {
				m.CheckConnection(snap)
				if !testHasActiveAlert(t, m, alertID) {
					t.Fatal("non-consecutive healthy observations resolved the outage")
				}
			}
			if fires.Load() != 1 || resolutions.Load() != 0 {
				t.Fatalf("unexpected callbacks: fires=%d resolutions=%d", fires.Load(), resolutions.Load())
			}
			m.CheckConnection(snap)
			if testHasActiveAlert(t, m, alertID) {
				t.Fatal("three fresh healthy observations did not resolve")
			}
			select {
			case <-resolved:
			case <-time.After(2 * time.Second):
				t.Fatal("confirmed recovery did not dispatch its resolved callback")
			}
			if fires.Load() != 1 || resolutions.Load() != 1 {
				t.Fatalf("unexpected final callbacks: fires=%d resolutions=%d", fires.Load(), resolutions.Load())
			}
		})
	}
}

func TestConnectionInterruptionRestartsIntentGrace(t *testing.T) {
	t.Parallel()
	for _, gap := range []string{"pending", "unknown", "healthy", "paused", "disabled", "offline-policy"} {
		t.Run(gap, func(t *testing.T) {
			m := newEventLogTestManager(t)
			var tick time.Duration
			m.mu.Lock()
			m.intentClock = func() time.Duration { return tick }
			m.mu.Unlock()
			grace := 60
			document := NewAlertIntentPolicyDocument()
			document.Defaults[string(AlertIntentSignalOffline)] = AlertIntentRule{GraceSeconds: &grace}
			if err := m.LoadIntentPolicies(document); err != nil {
				t.Fatal(err)
			}
			snap := platformConnectionSnapshot("connection-a", "Test connection", ConnectionStateStale)
			alertID := canonicalDiscreteStateStateID(snap.ID, connectionDegradedStateKey)
			m.CheckConnection(snap)
			tick = 40 * time.Second
			m.CheckConnection(snap)
			if err := m.SaveActiveAlerts(); err != nil {
				t.Fatal(err)
			}
			interruptConnectionSnapshot(m, snap, gap)
			m.mu.RLock()
			_, pending := m.intentPending[alertID]
			_, ticking := m.intentRuntimeTicks[alertID]
			m.mu.RUnlock()
			if pending || ticking {
				t.Error("interrupted observation retained intent grace bookkeeping")
			}
			if err := m.SaveActiveAlerts(); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(m.getAlertsDir(), intentPendingFileName))
			if err != nil {
				t.Fatal(err)
			}
			var saved []IntentPendingState
			if err := json.Unmarshal(data, &saved); err != nil {
				t.Fatal(err)
			}
			if len(saved) != 0 {
				t.Fatal("checkpoint retained interrupted intent grace for restart")
			}
			for _, next := range []time.Duration{70, 90, 129} {
				tick = next * time.Second
				m.CheckConnection(snap)
				if testHasActiveAlert(t, m, alertID) {
					t.Fatal("intent grace accrued across an observation gap")
				}
			}
			tick = 130 * time.Second
			m.CheckConnection(snap)
			testRequireActiveAlert(t, m, alertID)
		})
	}
}
