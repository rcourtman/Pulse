package alerts

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/reducer"
	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestSendHeldNotificationsPreservesHoldAndRateLimitDuringTemporarySuppression(t *testing.T) {
	t.Parallel()

	t.Run("operator maintenance keeps NotificationHeld without burning hourly rate limit", func(t *testing.T) {
		m := newTestManager(t)
		now := time.Date(2026, 12, 29, 5, 0, 0, 0, time.UTC)
		m.mu.Lock()
		m.now = func() time.Time { return now }
		m.mu.Unlock()

		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.ActivationState = ActivationActive
		cfg.Schedule.MaxAlertsHour = 1
		m.UpdateConfig(cfg)

		var inMaintenance atomic.Bool
		inMaintenance.Store(true)
		m.SetOperatorIntentContextResolver(func(resourceID string, at time.Time) (OperatorIntentContext, bool) {
			if resourceID != "node-maint" || !inMaintenance.Load() {
				return OperatorIntentContext{}, false
			}
			start := now.Add(-time.Minute)
			end := now.Add(time.Hour)
			return OperatorIntentContext{
				MaintenanceStartAt: &start,
				MaintenanceEndAt:   &end,
				MaintenanceReason:  "planned maintenance",
			}, true
		})

		var delivered atomic.Int32
		m.SetAlertCallback(func(*Alert) { delivered.Add(1) })

		storageKey, alert := testNewCanonicalAlert("node-maint", canonicalConnectivitySpecID("node-maint"), string(alertspecs.AlertSpecKindConnectivity), "connectivity")
		alert.StartTime = now.Add(-2 * time.Minute)
		alert.LastSeen = now
		alert.NotificationHeld = true
		m.mu.Lock()
		m.activeAlerts[storageKey] = alert
		m.mu.Unlock()

		trackingKey := canonicalTrackingKeyForAlert(alert)
		m.sendHeldNotifications()
		m.sendHeldNotifications()
		m.callbackWG.Wait()

		if delivered.Load() != 0 {
			t.Fatalf("delivered during maintenance = %d, want 0", delivered.Load())
		}
		m.mu.RLock()
		stillHeld := m.activeAlerts[storageKey].NotificationHeld
		usedSlots := m.rateLimitCountLocked(trackingKey, now)
		m.mu.RUnlock()
		if !stillHeld {
			t.Fatal("expected NotificationHeld to stay true while maintenance suppresses delivery")
		}
		if usedSlots != 0 {
			t.Fatalf("hourly rate-limit slots consumed during maintenance = %d, want 0", usedSlots)
		}

		inMaintenance.Store(false)
		m.sendHeldNotifications()
		m.callbackWG.Wait()

		if delivered.Load() != 1 {
			t.Fatalf("delivered after maintenance ended = %d, want 1", delivered.Load())
		}
		m.mu.RLock()
		heldAfter := m.activeAlerts[storageKey].NotificationHeld
		m.mu.RUnlock()
		if heldAfter {
			t.Fatal("expected NotificationHeld to clear once held alert dispatched")
		}
	})

	t.Run("backup revalidation keeps NotificationHeld without burning hourly rate limit", func(t *testing.T) {
		m := newTestManager(t)
		now := time.Date(2026, 12, 29, 5, 0, 0, 0, time.UTC)
		m.mu.Lock()
		m.now = func() time.Time { return now }
		m.mu.Unlock()

		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.ActivationState = ActivationActive
		cfg.Schedule.MaxAlertsHour = 1
		m.UpdateConfig(cfg)

		var delivered atomic.Int32
		m.SetAlertCallback(func(*Alert) { delivered.Add(1) })

		alert := &Alert{
			ID:               "backup-age-vm-100",
			Type:             "backup-age",
			Level:            AlertLevelCritical,
			ResourceID:       "pve1:node1:100",
			ResourceName:     "vm-100",
			StartTime:        now.Add(-time.Hour),
			LastSeen:         now,
			NotificationHeld: true,
		}
		trackingKey := canonicalTrackingKeyForAlert(alert)
		m.mu.Lock()
		m.activeAlerts[alert.ID] = alert
		if m.restoredBackupNotifications == nil {
			m.restoredBackupNotifications = make(map[string]time.Time)
		}
		m.restoredBackupNotifications[trackingKey] = alert.StartTime
		m.mu.Unlock()

		m.sendHeldNotifications()
		m.callbackWG.Wait()

		if delivered.Load() != 0 {
			t.Fatalf("delivered while awaiting backup revalidation = %d, want 0", delivered.Load())
		}
		m.mu.RLock()
		stillHeld := m.activeAlerts[alert.ID].NotificationHeld
		usedSlots := m.rateLimitCountLocked(trackingKey, now)
		m.mu.RUnlock()
		if !stillHeld || usedSlots != 0 {
			t.Fatalf("got held=%v usedSlots=%d, want held=true usedSlots=0", stillHeld, usedSlots)
		}

		m.mu.Lock()
		delete(m.restoredBackupNotifications, trackingKey)
		m.mu.Unlock()

		m.sendHeldNotifications()
		m.callbackWG.Wait()
		if delivered.Load() != 1 {
			t.Fatalf("delivered after backup revalidation cleared = %d, want 1", delivered.Load())
		}
	})

	t.Run("terminal silence clears NotificationHeld without burning hourly rate limit", func(t *testing.T) {
		m := newTestManager(t)
		now := time.Date(2026, 12, 29, 5, 0, 0, 0, time.UTC)
		m.mu.Lock()
		m.now = func() time.Time { return now }
		m.mu.Unlock()

		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.ActivationState = ActivationActive
		cfg.Schedule.MaxAlertsHour = 1
		m.UpdateConfig(cfg)

		m.SetOperatorIntentContextResolver(func(resourceID string, at time.Time) (OperatorIntentContext, bool) {
			if resourceID == "node-muted" {
				return OperatorIntentContext{MonitoringMode: "muted"}, true
			}
			return OperatorIntentContext{}, false
		})

		var delivered atomic.Int32
		m.SetAlertCallback(func(*Alert) { delivered.Add(1) })

		mutedKey, mutedAlert := testNewCanonicalAlert("node-muted", canonicalConnectivitySpecID("node-muted"), string(alertspecs.AlertSpecKindConnectivity), "connectivity")
		mutedAlert.StartTime = now
		mutedAlert.LastSeen = now
		mutedAlert.NotificationHeld = true

		monitorOnlyKey, monitorOnlyAlert := testNewCanonicalAlert("node-mo", canonicalConnectivitySpecID("node-mo"), string(alertspecs.AlertSpecKindConnectivity), "connectivity")
		monitorOnlyAlert.StartTime = now
		monitorOnlyAlert.LastSeen = now
		monitorOnlyAlert.NotificationHeld = true
		monitorOnlyAlert.Metadata = map[string]interface{}{"monitorOnly": true}

		m.mu.Lock()
		m.activeAlerts[mutedKey] = mutedAlert
		m.activeAlerts[monitorOnlyKey] = monitorOnlyAlert
		m.mu.Unlock()

		m.sendHeldNotifications()
		m.callbackWG.Wait()

		if delivered.Load() != 0 {
			t.Fatalf("delivered for muted/monitor-only alerts = %d, want 0", delivered.Load())
		}
		m.mu.RLock()
		defer m.mu.RUnlock()
		if m.activeAlerts[mutedKey].NotificationHeld || m.activeAlerts[monitorOnlyKey].NotificationHeld {
			t.Fatal("expected NotificationHeld to clear for terminal muted/monitor-only alerts")
		}
		if got := m.rateLimitCountLocked(canonicalTrackingKeyForAlert(mutedAlert), now); got != 0 {
			t.Fatalf("muted alert consumed %d rate-limit slots, want 0", got)
		}
		if got := m.rateLimitCountLocked(canonicalTrackingKeyForAlert(monitorOnlyAlert), now); got != 0 {
			t.Fatalf("monitor-only alert consumed %d rate-limit slots, want 0", got)
		}
	})

	t.Run("flapping transition during held dispatch refunds hourly rate-limit slot and preserves hold", func(t *testing.T) {
		m := newTestManager(t)
		now := time.Date(2026, 12, 29, 5, 0, 0, 0, time.UTC)
		m.mu.Lock()
		m.now = func() time.Time { return now }
		m.mu.Unlock()

		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.ActivationState = ActivationActive
		cfg.Schedule.MaxAlertsHour = 1
		cfg.FlappingEnabled = true
		cfg.FlappingThreshold = 1
		cfg.FlappingWindowSeconds = 300
		cfg.FlappingCooldownMinutes = 10
		m.UpdateConfig(cfg)

		var delivered atomic.Int32
		m.SetAlertCallback(func(*Alert) { delivered.Add(1) })

		storageKey, alert := testNewCanonicalAlert("node-flap", canonicalConnectivitySpecID("node-flap"), string(alertspecs.AlertSpecKindConnectivity), "connectivity")
		alert.StartTime = now
		alert.LastSeen = now
		alert.NotificationHeld = true
		m.mu.Lock()
		m.activeAlerts[storageKey] = alert
		m.mu.Unlock()

		trackingKey := canonicalTrackingKeyForAlert(alert)
		m.sendHeldNotifications()
		m.callbackWG.Wait()

		if delivered.Load() != 0 {
			t.Fatalf("delivered when flapping threshold hit = %d, want 0", delivered.Load())
		}
		m.mu.RLock()
		stillHeld := m.activeAlerts[storageKey].NotificationHeld
		usedSlots := m.rateLimitCountLocked(trackingKey, now)
		m.mu.RUnlock()
		if !stillHeld {
			t.Fatal("expected NotificationHeld to stay true after flapping suppression")
		}
		if usedSlots != 0 {
			t.Fatalf("hourly rate-limit slots consumed after flapping suppression = %d, want 0", usedSlots)
		}
	})
}

func TestDiagnoseAlertDeliveryHonorsSuppressionWindowWhenFlappingDisabled(t *testing.T) {
	t.Parallel()

	m := newTestManager(t)
	now := time.Date(2026, 12, 29, 5, 0, 0, 0, time.UTC)
	m.mu.Lock()
	m.now = func() time.Time { return now }
	m.mu.Unlock()

	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	cfg.FlappingEnabled = false
	m.UpdateConfig(cfg)

	storageKey, alert := testNewCanonicalAlert("node-win", canonicalMetricSpecID("node-win", "cpu"), string(alertspecs.AlertSpecKindMetricThreshold), "cpu")
	alert.StartTime = now.Add(-time.Minute)
	alert.LastSeen = now
	trackingKey := canonicalTrackingKeyForAlert(alert)
	until := now.Add(10 * time.Minute)

	m.mu.Lock()
	m.activeAlerts[storageKey] = alert
	m.suppressedUntil[trackingKey] = until
	m.mu.Unlock()

	diag, ok := m.DiagnoseAlertDelivery(alert.ID)
	if !ok {
		t.Fatal("expected alert diagnosis to be found")
	}
	if diag.Status != AlertDeliveryStatusSuppressed || diag.Reason != AlertDeliveryReasonSuppressionWindow {
		t.Fatalf("non-flapping suppression diagnosis = (%s, %s), want (%s, %s)",
			diag.Status, diag.Reason, AlertDeliveryStatusSuppressed, AlertDeliveryReasonSuppressionWindow)
	}
	if diag.FlappingActive || diag.SuppressedUntil == nil || !diag.SuppressedUntil.Equal(until) {
		t.Fatalf("unexpected flapping/deadline fields: flapping=%v suppressedUntil=%v want %v", diag.FlappingActive, diag.SuppressedUntil, until)
	}

	// When the deadline belongs to flapping and FlappingEnabled is off, it is inactive.
	m.mu.Lock()
	m.flappingActive[trackingKey] = true
	m.mu.Unlock()

	diag, ok = m.DiagnoseAlertDelivery(alert.ID)
	if !ok {
		t.Fatal("expected alert diagnosis to be found")
	}
	if diag.Status != AlertDeliveryStatusWouldSend || diag.Reason != AlertDeliveryReasonReady || diag.SuppressedUntil != nil {
		t.Fatalf("disabled flapping pause diagnosis = (%s, %s, %v), want (%s, %s, nil)",
			diag.Status, diag.Reason, diag.SuppressedUntil, AlertDeliveryStatusWouldSend, AlertDeliveryReasonReady)
	}
}

func TestPMGCleanupAndOverridesIsolateIndependentAlertsAndCanonicalIDs(t *testing.T) {
	t.Parallel()

	m := newTestManager(t)
	now := time.Date(2026, 12, 29, 5, 0, 0, 0, time.UTC)
	m.mu.Lock()
	m.now = func() time.Time { return now }
	m.mu.Unlock()
	m.SetResourceIntentIdentityResolver(func(ref string) (string, bool) {
		if ref == "pmg-1" {
			return "pmg:canonical-1", true
		}
		return "", false
	})

	pmgKey, pmgAlert := testNewCanonicalAlert("pmg-1", "pmg-1-queue-total", string(alertspecs.AlertSpecKindSeverityThreshold), "queue-total")
	availAlert := &Alert{
		ID:         "availability:check-pmg",
		Type:       "resource-incident",
		Level:      AlertLevelCritical,
		ResourceID: "pmg-1",
		Metadata: map[string]interface{}{
			"incidentProvider": string(unifiedresources.SourceAvailability),
			"incidentNativeID": "check-pmg",
			"incidentCategory": unifiedresources.IncidentCategoryAvailability,
			"incidentCode":     "availability_unreachable",
		},
	}
	reqAlert := &Alert{
		ID:         requestedAlertStateID("req-pmg", "pmg-1"),
		Type:       RequestedDownAlertType,
		Level:      AlertLevelWarning,
		ResourceID: "pmg-1",
		Metadata:   map[string]interface{}{"requestedAlertId": "req-pmg"},
	}
	pkgAlert := &Alert{
		ID:         buildCanonicalStateID("pmg-1", "pmg-1"+packageUpdateSpec),
		Type:       packageUpdateAlert,
		Level:      AlertLevelWarning,
		ResourceID: "pmg-1",
	}
	connDegradedAlert := &Alert{
		ID:         canonicalDiscreteStateStateID("pmg-1", connectionDegradedStateKey),
		Type:       connectionDegradedAlertType,
		Level:      AlertLevelWarning,
		ResourceID: "pmg-1",
	}

	reqSpec := canonicalDiscreteStateSpecID("pmg-1", requestedAlertStateKey("req-pmg"))
	pkgSpec := "pmg-1" + packageUpdateSpec
	pmgMetricSpec := "pmg-1-queue-deferred"

	m.mu.Lock()
	m.setActiveAlertNoLock(pmgKey, pmgAlert)
	m.activeAlerts[availAlert.ID] = availAlert
	m.activeAlerts[reqAlert.ID] = reqAlert
	m.activeAlerts[pkgAlert.ID] = pkgAlert
	m.activeAlerts[connDegradedAlert.ID] = connDegradedAlert

	m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: "pmg-1", Key: pmgMetricSpec, Matched: true, ObservedAt: now}, reducer.DiscreteRule{Confirmations: 3})
	m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: "pmg-1", Key: reqSpec, Matched: true, ObservedAt: now}, reducer.DiscreteRule{Confirmations: 3})
	m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: "pmg-1", Key: pkgSpec, Matched: true, ObservedAt: now}, reducer.DiscreteRule{Confirmations: 3})
	m.intentPending["pmg-1:metric"] = IntentPendingState{TrackingKey: "pmg-1:metric", ResourceID: "pmg-1", Signal: "metric.queue"}
	m.intentPending["avail:pmg-1"] = IntentPendingState{TrackingKey: "avail:pmg-1", ResourceID: "pmg-1", Signal: string(AlertIntentSignalAvailability)}
	m.mu.Unlock()

	// Offline poll clears PMG's own metric alerts and pending runs while preserving independent lifecycles.
	m.CheckPMG(models.PMGInstance{ID: "pmg-1", Name: "pmg1", Status: "offline"})

	m.mu.RLock()
	if _, exists := m.activeAlerts[pmgKey]; exists {
		m.mu.RUnlock()
		t.Fatal("expected PMG queue-total alert to clear when PMG is offline")
	}
	for _, keepID := range []string{availAlert.ID, reqAlert.ID, pkgAlert.ID, connDegradedAlert.ID} {
		if _, exists := m.activeAlerts[keepID]; !exists {
			m.mu.RUnlock()
			t.Fatalf("expected independent alert %q to survive PMG offline cleanup", keepID)
		}
	}
	if _, ok := m.core.Incident("pmg-1", pmgMetricSpec); ok {
		m.mu.RUnlock()
		t.Fatal("expected PMG metric pending run to be dropped on PMG offline")
	}
	if _, ok := m.core.Incident("pmg-1", reqSpec); !ok {
		m.mu.RUnlock()
		t.Fatal("expected requested pending run to survive PMG offline cleanup")
	}
	if _, ok := m.core.Incident("pmg-1", pkgSpec); !ok {
		m.mu.RUnlock()
		t.Fatal("expected package-update pending run to survive PMG offline cleanup")
	}
	if _, exists := m.intentPending["pmg-1:metric"]; exists {
		m.mu.RUnlock()
		t.Fatal("expected PMG metric pending intent to be cleared on PMG offline")
	}
	if _, exists := m.intentPending["avail:pmg-1"]; !exists {
		m.mu.RUnlock()
		t.Fatal("expected availability pending intent to survive PMG offline cleanup")
	}
	m.mu.RUnlock()

	// Canonical unified registry-ID override (Disabled: true) must suppress CheckPMG and preserve independent alerts.
	m.mu.Lock()
	if m.config.Overrides == nil {
		m.config.Overrides = make(map[string]ThresholdConfig)
	}
	m.config.Overrides["pmg:canonical-1"] = ThresholdConfig{Disabled: true}
	m.mu.Unlock()

	for range 4 {
		m.CheckPMG(models.PMGInstance{
			ID:     "pmg-1",
			Name:   "pmg1",
			Status: "offline",
		})
	}
	if testHasActiveAlert(t, m, canonicalConnectivityStateID("pmg-1")) {
		t.Fatal("expected canonical registry-ID Disabled override to suppress PMG offline alerts")
	}
	for _, keepID := range []string{availAlert.ID, reqAlert.ID, pkgAlert.ID, connDegradedAlert.ID} {
		if !testHasActiveAlert(t, m, keepID) {
			t.Fatalf("expected independent alert %q to survive canonical Disabled PMG override", keepID)
		}
	}

	// Canonical registry-ID DisableConnectivity override must suppress direct checkPMGOffline too.
	m.mu.Lock()
	m.config.Overrides["pmg:canonical-1"] = ThresholdConfig{DisableConnectivity: true}
	m.mu.Unlock()
	for range 4 {
		m.checkPMGOffline(models.PMGInstance{ID: "pmg-1", Name: "pmg1", Status: "offline"})
	}
	if testHasActiveAlert(t, m, canonicalConnectivityStateID("pmg-1")) {
		t.Fatal("expected canonical registry-ID DisableConnectivity override to suppress PMG offline alerts")
	}
}

func TestDockerCleanupAndOverridesIsolateIndependentAlertsAndCanonicalIDs(t *testing.T) {
	t.Parallel()

	m := newTestManager(t)
	now := time.Date(2026, 12, 29, 5, 0, 0, 0, time.UTC)
	m.mu.Lock()
	m.now = func() time.Time { return now }
	m.mu.Unlock()

	containerID := DockerContainerResourceID("host-1", "cid-1", "ignored-web")
	serviceID := DockerServiceResourceID("host-1", "svc-1", "api")

	m.SetResourceIntentIdentityResolver(func(ref string) (string, bool) {
		switch ref {
		case containerID:
			return "container:canonical-1", true
		case serviceID:
			return "service:canonical-1", true
		default:
			return "", false
		}
	})

	stateKey, stateAlert := testNewCanonicalAlert(containerID, canonicalDiscreteStateSpecID(containerID, "runtime-state"), string(alertspecs.AlertSpecKindDiscreteState), "docker-container-state")
	stateAlert.Metadata = map[string]interface{}{"resourceType": "app-container", "hostId": "host-1"}

	availAlert := &Alert{
		ID:         "availability:check-docker",
		Type:       "resource-incident",
		Level:      AlertLevelCritical,
		ResourceID: containerID,
		Metadata: map[string]interface{}{
			"incidentProvider": string(unifiedresources.SourceAvailability),
			"incidentNativeID": "check-docker",
			"incidentCategory": unifiedresources.IncidentCategoryAvailability,
			"incidentCode":     "availability_unreachable",
		},
	}
	reqAlert := &Alert{
		ID:         requestedAlertStateID("req-docker", containerID),
		Type:       RequestedDownAlertType,
		Level:      AlertLevelWarning,
		ResourceID: containerID,
		Metadata:   map[string]interface{}{"requestedAlertId": "req-docker"},
	}
	pkgAlert := &Alert{
		ID:         buildCanonicalStateID(containerID, containerID+packageUpdateSpec),
		Type:       packageUpdateAlert,
		Level:      AlertLevelWarning,
		ResourceID: containerID,
	}

	reqSpec := canonicalDiscreteStateSpecID(containerID, requestedAlertStateKey("req-docker"))
	dockerStateSpec := canonicalDiscreteStateSpecID(containerID, "runtime-state")

	// Configure ignored prefix before seeding alerts so this test directly exercises
	// CheckDockerHost / cleanupDockerContainerAlertsWithTracking isolation in docker.go.
	cfg := m.GetConfig()
	cfg.DockerIgnoredContainerPrefixes = []string{"ignored-"}
	m.UpdateConfig(cfg)

	m.mu.Lock()
	m.setActiveAlertNoLock(stateKey, stateAlert)
	m.activeAlerts[availAlert.ID] = availAlert
	m.activeAlerts[reqAlert.ID] = reqAlert
	m.activeAlerts[pkgAlert.ID] = pkgAlert
	m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: containerID, Key: dockerStateSpec, Matched: true, ObservedAt: now}, reducer.DiscreteRule{Confirmations: 3})
	m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: containerID, Key: reqSpec, Matched: true, ObservedAt: now}, reducer.DiscreteRule{Confirmations: 3})
	m.intentPending["avail:docker"] = IntentPendingState{TrackingKey: "avail:docker", ResourceID: containerID, Signal: string(AlertIntentSignalAvailability)}
	m.intentPending["docker:metric"] = IntentPendingState{TrackingKey: "docker:metric", ResourceID: containerID, Signal: "metric.cpu"}
	m.mu.Unlock()

	m.CheckDockerHost(models.DockerHost{
		ID:          "host-1",
		DisplayName: "docker-1",
		Hostname:    "docker-1",
		Containers: []models.DockerContainer{
			{ID: "cid-1", Name: "/ignored-web", State: "exited", ExitCode: 1},
		},
	})

	if testHasActiveAlert(t, m, stateKey) {
		t.Fatal("expected Docker container state alert to clear for ignored prefix")
	}
	for _, keepID := range []string{availAlert.ID, reqAlert.ID, pkgAlert.ID} {
		if !testHasActiveAlert(t, m, keepID) {
			t.Fatalf("expected independent alert %q to survive Docker ignored-container cleanup", keepID)
		}
	}
	m.mu.RLock()
	if _, ok := m.core.Incident(containerID, dockerStateSpec); ok {
		m.mu.RUnlock()
		t.Fatal("expected Docker container pending run to drop for ignored container")
	}
	if _, ok := m.core.Incident(containerID, reqSpec); !ok {
		m.mu.RUnlock()
		t.Fatal("expected requested pending run to survive Docker container cleanup")
	}
	if _, exists := m.intentPending["docker:metric"]; exists {
		m.mu.RUnlock()
		t.Fatal("expected Docker metric pending intent to clear for ignored container")
	}
	if _, exists := m.intentPending["avail:docker"]; !exists {
		m.mu.RUnlock()
		t.Fatal("expected availability pending intent to survive Docker container cleanup")
	}
	m.mu.RUnlock()

	// HandleDockerHostOffline also preserves independent pending runs and availability intents.
	m.mu.Lock()
	m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: containerID, Key: dockerStateSpec, Matched: true, ObservedAt: now}, reducer.DiscreteRule{Confirmations: 3})
	m.mu.Unlock()
	for range 3 {
		m.HandleDockerHostOffline(models.DockerHost{ID: "host-1", DisplayName: "docker-1", Hostname: "docker-1"})
	}
	m.mu.RLock()
	if _, ok := m.core.Incident(containerID, dockerStateSpec); ok {
		m.mu.RUnlock()
		t.Fatal("expected Docker pending run to drop when Docker host goes offline")
	}
	if _, ok := m.core.Incident(containerID, reqSpec); !ok {
		m.mu.RUnlock()
		t.Fatal("expected requested pending run to survive Docker host offline")
	}
	if _, exists := m.intentPending["avail:docker"]; !exists {
		m.mu.RUnlock()
		t.Fatal("expected availability pending intent to survive Docker host offline")
	}
	m.mu.RUnlock()

	// Canonical unified registry-ID Disabled overrides apply to Docker containers and Swarm services.
	cfg = m.GetConfig()
	cfg.DockerIgnoredContainerPrefixes = nil
	cfg.Overrides["container:canonical-1"] = ThresholdConfig{Disabled: true}
	cfg.Overrides["service:canonical-1"] = ThresholdConfig{Disabled: true}
	m.UpdateConfig(cfg)

	for range 3 {
		m.CheckDockerHost(models.DockerHost{
			ID:          "host-1",
			DisplayName: "docker-1",
			Hostname:    "docker-1",
			Containers: []models.DockerContainer{
				{ID: "cid-1", Name: "/ignored-web", State: "exited", ExitCode: 1},
			},
			Services: []models.DockerService{
				{ID: "svc-1", Name: "api", DesiredTasks: 2, RunningTasks: 0},
			},
		})
	}

	if testHasActiveAlert(t, m, canonicalDiscreteStateStateID(containerID, "runtime-state")) {
		t.Fatal("expected canonical registry-ID Disabled override to suppress Docker container alerts")
	}
	if testHasActiveAlert(t, m, canonicalServiceGapStateID(serviceID)) {
		t.Fatal("expected canonical registry-ID Disabled override to suppress Docker service alerts")
	}
}
