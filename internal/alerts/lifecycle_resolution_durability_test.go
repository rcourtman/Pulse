package alerts

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func waitForPersistedActiveAlertAbsence(t *testing.T, m *Manager, forbiddenID string) {
	t.Helper()
	path := filepath.Join(m.getAlertsDir(), "active-alerts.json")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		raw, err := os.ReadFile(path)
		if err == nil {
			var persisted []*Alert
			if json.Unmarshal(raw, &persisted) == nil {
				found := false
				for _, alert := range persisted {
					if alert != nil && (alert.ID == forbiddenID || alert.CanonicalState == forbiddenID) {
						found = true
						break
					}
				}
				if !found {
					return
				}
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	raw, _ := os.ReadFile(path)
	t.Fatalf("expected active-alerts.json to persist removal of %q, file contents: %s", forbiddenID, string(raw))
}

func TestResolveGuestPoweredOffAlertPersistsResolutionBeforeStop(t *testing.T) {
	dir := t.TempDir()
	m := NewManagerWithDataDir(dir)
	defer m.Stop()

	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	cfg.GuestDefaults.DisableConnectivity = false
	cfg.GuestDefaults.PoweredOffSeverity = AlertLevelWarning
	m.UpdateConfig(cfg)

	guest := models.VM{
		ID:       "pve1:node1:101",
		VMID:     101,
		Name:     "app-vm",
		Node:     "node1",
		Instance: "pve1",
		Status:   "stopped",
	}
	m.CheckGuest(guest, "pve1")
	m.CheckGuest(guest, "pve1")

	alertID := canonicalPoweredStateStateID(guest.ID)
	testRequireActiveAlert(t, m, alertID)
	if err := m.SaveActiveAlerts(); err != nil {
		t.Fatalf("SaveActiveAlerts: %v", err)
	}

	// Power the guest back on on the same node (no node migration).
	guest.Status = "running"
	m.CheckGuest(guest, "pve1")

	if testHasActiveAlert(t, m, alertID) {
		t.Fatalf("expected powered-off alert %q to be cleared", alertID)
	}
	waitForPersistedActiveAlertAbsence(t, m, alertID)
}

func TestCleanupRetirementForgetsReducerAndPersistsActiveAlerts(t *testing.T) {
	dir := t.TempDir()
	m := NewManagerWithDataDir(dir)
	defer m.Stop()

	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	cfg.MaxAlertAgeDays = 1
	m.UpdateConfig(cfg)

	resourceID := "storage:retire-test"
	spec, err := buildCanonicalHealthAssessmentSpec(
		"retire-test-health",
		resourceID,
		"Retire test",
		unifiedresources.ResourceTypeStorage,
		"pool-health",
		[]string{"degraded"},
		false,
	)
	if err != nil {
		t.Fatal(err)
	}
	spec.ConfirmationsRequired = 2

	now := time.Now()
	staleAt := now.Add(-48 * time.Hour)
	params := canonicalStatefulAlertParams{
		Spec: spec,
		Evidence: alertspecs.AlertEvidence{
			ObservedAt: staleAt,
			HealthAssessment: &alertspecs.HealthAssessmentEvidence{
				Signal:   "pool-health",
				Severity: alertspecs.AlertSeverityWarning,
				Codes:    []string{"degraded"},
			},
		},
		AlertID:      "retire-test-health",
		AlertType:    "storage-health",
		ResourceID:   resourceID,
		ResourceName: "Retire test",
		Instance:     "pve1",
		Message:      "pool degraded",
		Metadata:     map[string]interface{}{"resourceType": string(unifiedresources.ResourceTypeStorage)},
	}
	m.evaluateCanonicalStatefulAlert(params)
	params.Evidence.ObservedAt = staleAt.Add(time.Second)
	res, _ := m.evaluateCanonicalStatefulAlert(params)
	if res.State.State != alertspecs.AlertStateFiring {
		t.Fatalf("expected firing state, got %q", res.State.State)
	}

	stateID := canonicalTrackingKeyForSpec(spec, params.AlertID)
	m.mu.Lock()
	if alert, ok := m.getActiveAlertNoLock(stateID); ok {
		alert.StartTime = staleAt
		alert.LastSeen = staleAt
		if alert.OperationalRecord != nil {
			alert.OperationalRecord.LastObservedAt = staleAt
		}
	}
	m.mu.Unlock()
	if err := m.SaveActiveAlerts(); err != nil {
		t.Fatalf("SaveActiveAlerts: %v", err)
	}

	m.Cleanup(24 * time.Hour)

	if testHasActiveAlert(t, m, stateID) {
		t.Fatalf("expected stale alert %q to be retired by Cleanup", stateID)
	}
	m.mu.RLock()
	_, coreStillFiring := m.core.Incident(resourceID, spec.ID)
	m.mu.RUnlock()
	if coreStillFiring {
		t.Fatalf("expected reducer incident for %s/%s to be forgotten after retirement", resourceID, spec.ID)
	}

	waitForPersistedActiveAlertAbsence(t, m, stateID)

	// Re-observing once must stay pending (ConfirmationsRequired=2), not fire immediately
	// from a stranded reducer incident.
	params.Evidence.ObservedAt = now.Add(10 * time.Minute)
	next, _ := m.evaluateCanonicalStatefulAlert(params)
	if next.State.State != alertspecs.AlertStatePending {
		t.Fatalf("expected first observation after retirement to be pending, got %q", next.State.State)
	}
}

func TestNodeCleanupRetirementForgetsReducerIncident(t *testing.T) {
	m := NewManagerWithDataDir(t.TempDir())
	defer m.Stop()

	resourceID := "pve1:old-node:202"
	spec, err := buildCanonicalConnectivitySpec(
		resourceID,
		"Old node guest",
		unifiedresources.ResourceTypeVM,
		AlertLevelWarning,
		2,
		false,
	)
	if err != nil {
		t.Fatal(err)
	}
	params := canonicalLifecycleAlertParams{
		Spec: spec,
		Evidence: alertspecs.AlertEvidence{
			ObservedAt:   time.Now(),
			Connectivity: &alertspecs.ConnectivityEvidence{Signal: "status", Connected: false},
		},
		AlertID:      "old-node-connectivity",
		AlertType:    "connectivity",
		ResourceID:   resourceID,
		ResourceName: "old-guest",
		Node:         "old-node",
		Instance:     "pve1",
		Message:      "offline",
	}
	m.evaluateCanonicalLifecycleAlert(params)
	params.Evidence.ObservedAt = params.Evidence.ObservedAt.Add(time.Second)
	res, _ := m.evaluateCanonicalLifecycleAlert(params)
	if res.State.State != alertspecs.AlertStateFiring {
		t.Fatalf("expected firing state, got %q", res.State.State)
	}

	m.CleanupAlertsForNodes(map[string]bool{"other-node": true})

	m.mu.RLock()
	_, coreStillFiring := m.core.Incident(resourceID, spec.ID)
	m.mu.RUnlock()
	if coreStillFiring {
		t.Fatalf("expected node cleanup retirement to forget reducer incident for %s/%s", resourceID, spec.ID)
	}
}

func TestResolveRemovedAlertsHoldsPrimaryLockAcrossActiveMapIteration(t *testing.T) {
	m := NewManagerWithDataDir(t.TempDir())
	defer m.Stop()

	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	cfg.GuestDefaults.DisableConnectivity = false
	cfg.GuestDefaults.PoweredOffSeverity = AlertLevelWarning
	m.UpdateConfig(cfg)

	const totalGuests = 40
	for i := 1; i <= totalGuests; i++ {
		guest := models.VM{
			ID:       fmt.Sprintf("pve1:node1:%d", 100+i),
			VMID:     100 + i,
			Name:     fmt.Sprintf("vm-%d", i),
			Node:     "node1",
			Instance: "pve1",
			Status:   "stopped",
		}
		m.CheckGuest(guest, "pve1")
		m.CheckGuest(guest, "pve1")
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(3)

	// Concurrently resolve removed guests while iterating m.activeAlerts.
	go func() {
		defer wg.Done()
		<-start
		m.ResolveRemovedGuestAlerts("pve1", map[int]struct{}{}, map[string]struct{}{"node1": {}})
	}()

	// Concurrently mutate m.activeAlerts from another node.
	go func() {
		defer wg.Done()
		<-start
		for i := 1; i <= totalGuests; i++ {
			guest := models.VM{
				ID:       fmt.Sprintf("pve1:node2:%d", 500+i),
				VMID:     500 + i,
				Name:     fmt.Sprintf("other-vm-%d", i),
				Node:     "node2",
				Instance: "pve1",
				Status:   "stopped",
			}
			m.CheckGuest(guest, "pve1")
			m.CheckGuest(guest, "pve1")
		}
	}()

	// Concurrently read recently resolved alerts.
	go func() {
		defer wg.Done()
		<-start
		for i := 0; i < 200; i++ {
			_ = m.GetRecentlyResolved()
		}
	}()

	close(start)
	wg.Wait()

	for i := 1; i <= totalGuests; i++ {
		alertID := canonicalPoweredStateStateID(fmt.Sprintf("pve1:node1:%d", 100+i))
		if testHasActiveAlert(t, m, alertID) {
			t.Fatalf("expected removed guest alert %q to be resolved", alertID)
		}
	}
}

func TestMetricHooksRecordCanonicalRecoveryGuestPowerOnAndManualAcknowledge(t *testing.T) {
	// NOT parallel - modifies package-level metric hooks.
	oldFired := recordAlertFired
	oldResolved := recordAlertResolved
	oldSuppressed := recordAlertSuppressed
	oldAcknowledged := recordAlertAcknowledged
	t.Cleanup(func() {
		recordAlertFired = oldFired
		recordAlertResolved = oldResolved
		recordAlertSuppressed = oldSuppressed
		recordAlertAcknowledged = oldAcknowledged
	})

	var resolvedCount atomic.Int32
	var ackCount atomic.Int32
	SetMetricHooks(
		nil,
		func(a *Alert) {
			if a != nil {
				resolvedCount.Add(1)
			}
		},
		nil,
		func() {
			ackCount.Add(1)
		},
	)

	m := NewManagerWithDataDir(t.TempDir())
	defer m.Stop()

	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	cfg.GuestDefaults.DisableConnectivity = false
	cfg.GuestDefaults.PoweredOffSeverity = AlertLevelWarning
	m.UpdateConfig(cfg)

	// 1. Canonical stateful fire, manual acknowledge, and recovery.
	resourceID := "storage:metrics-test"
	spec, err := buildCanonicalHealthAssessmentSpec(
		"metrics-test-health",
		resourceID,
		"Metrics test",
		unifiedresources.ResourceTypeStorage,
		"pool-health",
		[]string{"degraded"},
		false,
	)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	params := canonicalStatefulAlertParams{
		Spec: spec,
		Evidence: alertspecs.AlertEvidence{
			ObservedAt: now,
			HealthAssessment: &alertspecs.HealthAssessmentEvidence{
				Signal:   "pool-health",
				Severity: alertspecs.AlertSeverityWarning,
				Codes:    []string{"degraded"},
			},
		},
		AlertID:      "metrics-test-health",
		AlertType:    "storage-health",
		ResourceID:   resourceID,
		ResourceName: "Metrics test",
		Instance:     "pve1",
		Message:      "pool degraded",
	}
	res, _ := m.evaluateCanonicalStatefulAlert(params)
	if res.State.State != alertspecs.AlertStateFiring {
		t.Fatalf("expected firing state, got %q", res.State.State)
	}
	stateID := canonicalTrackingKeyForSpec(spec, params.AlertID)

	if err := m.AcknowledgeAlert(stateID, "operator"); err != nil {
		t.Fatalf("AcknowledgeAlert: %v", err)
	}
	if got := ackCount.Load(); got != 1 {
		t.Fatalf("manual AcknowledgeAlert hook count = %d, want 1", got)
	}

	params.Evidence = alertspecs.AlertEvidence{
		ObservedAt:       now.Add(time.Second),
		HealthAssessment: &alertspecs.HealthAssessmentEvidence{Signal: "pool-health"},
	}
	res, _ = m.evaluateCanonicalStatefulAlert(params)
	if res.State.State != alertspecs.AlertStateClear {
		t.Fatalf("expected clear state, got %q", res.State.State)
	}
	if got := resolvedCount.Load(); got != 1 {
		t.Fatalf("canonical recovery resolved hook count = %d, want 1", got)
	}

	// 2. Guest power-on recovery.
	guest := models.VM{
		ID:       "pve1:node1:303",
		VMID:     303,
		Name:     "metric-vm",
		Node:     "node1",
		Instance: "pve1",
		Status:   "stopped",
	}
	m.CheckGuest(guest, "pve1")
	m.CheckGuest(guest, "pve1")
	testRequireActiveAlert(t, m, canonicalPoweredStateStateID(guest.ID))
	guest.Status = "running"
	m.CheckGuest(guest, "pve1")
	if got := resolvedCount.Load(); got != 2 {
		t.Fatalf("guest power-on resolved hook count = %d, want 2", got)
	}

	// 3. clearAlertWithResolution (e.g. handover to agent).
	params.Evidence = alertspecs.AlertEvidence{
		ObservedAt: now.Add(10 * time.Minute),
		HealthAssessment: &alertspecs.HealthAssessmentEvidence{
			Signal:   "pool-health",
			Severity: alertspecs.AlertSeverityWarning,
			Codes:    []string{"degraded"},
		},
	}
	res, _ = m.evaluateCanonicalStatefulAlert(params)
	if res.State.State != alertspecs.AlertStateFiring {
		t.Fatalf("expected firing state before clearAlertWithResolution, got %q", res.State.State)
	}
	m.clearAlertWithResolution(stateID, &AlertResolution{Reason: AlertResolutionMovedToAgent})
	if got := resolvedCount.Load(); got != 3 {
		t.Fatalf("clearAlertWithResolution resolved hook count = %d, want 3", got)
	}
}

func TestClearAlertWithResolutionAndClearActiveAlertsConcurrency(t *testing.T) {
	m := NewManagerWithDataDir(t.TempDir())
	defer m.Stop()

	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	cfg.GuestDefaults.DisableConnectivity = false
	cfg.GuestDefaults.PoweredOffSeverity = AlertLevelWarning
	m.UpdateConfig(cfg)

	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(4)

	go func() {
		defer wg.Done()
		<-start
		for i := 0; i < 60; i++ {
			guest := models.VM{
				ID:       fmt.Sprintf("pve1:node1:%d", 700+i%10),
				VMID:     700 + i%10,
				Name:     fmt.Sprintf("race-vm-%d", i%10),
				Node:     "node1",
				Instance: "pve1",
				Status:   "stopped",
			}
			m.CheckGuest(guest, "pve1")
			m.CheckGuest(guest, "pve1")
		}
	}()

	go func() {
		defer wg.Done()
		<-start
		for i := 0; i < 60; i++ {
			id := canonicalPoweredStateStateID(fmt.Sprintf("pve1:node1:%d", 700+i%10))
			m.clearAlertWithResolution(id, &AlertResolution{Reason: AlertResolutionMovedToAgent})
		}
	}()

	go func() {
		defer wg.Done()
		<-start
		for i := 0; i < 15; i++ {
			m.ClearActiveAlerts()
		}
	}()

	go func() {
		defer wg.Done()
		<-start
		for i := 0; i < 100; i++ {
			id := canonicalPoweredStateStateID(fmt.Sprintf("pve1:node1:%d", 700+i%10))
			_, _ = m.GetResolvedAlert(id)
			_ = m.GetRecentlyResolved()
		}
	}()

	close(start)
	wg.Wait()
}
