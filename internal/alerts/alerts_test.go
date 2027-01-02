package alerts

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"runtime/pprof"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/eventlog"
	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/reducer"
	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/proxmoxidentity"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	unifiedresources "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

func ptrTime(t time.Time) *time.Time {
	tt := t
	return &tt
}

func TestAlertEventLogDoesNotInventFiringFromActiveStorage(t *testing.T) {
	t.Parallel()
	manager := newEventLogManager(t)
	addEventLogAlert(manager, &Alert{
		ID:           "restored-alert",
		Type:         "cpu",
		Level:        AlertLevelWarning,
		ResourceID:   "node-1",
		ResourceName: "node-1",
		StartTime:    time.Now().Add(-10 * time.Minute),
	})

	events := queryAlertEvents(t, manager, eventlog.Filter{AlertID: "restored-alert"})
	if len(events) != 0 {
		t.Fatalf("active-storage insertion recorded events = %+v, want none", events)
	}
}

func TestAlertEventLogBoundsRequestDerivedLimit(t *testing.T) {
	t.Parallel()
	manager := newEventLogManager(t)
	manager.recordAlertEvent(eventlog.TypeResolved, nil, "bounded-event", "resolved", "resolved", nil)

	events := queryAlertEvents(t, manager, eventlog.Filter{Limit: math.MaxInt})
	if len(events) != 1 || events[0].AlertID != "bounded-event" {
		t.Fatalf("oversized-limit query = %+v, want the bounded event", events)
	}
}

func TestGuestAlertIncludesTagsForNotificationRouting(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	m.mu.Lock()
	m.config.GuestDefaults = ThresholdConfig{
		CPU: &HysteresisThreshold{Trigger: 80, Clear: 70},
	}
	m.config.TimeThresholds = map[string]int{}
	m.mu.Unlock()

	guest := models.VM{
		ID:     "qemu/route-100",
		Name:   "customer-alpha",
		Status: "running",
		CPU:    0.95,
		Tags:   []string{"customer:alpha", "critical"},
	}
	m.CheckGuest(guest, "pve-prod")

	m.mu.RLock()
	alert := testRequireActiveAlert(t, m, canonicalMetricStateID(guest.ID, "cpu"))
	m.mu.RUnlock()
	tags, ok := alert.Metadata["tags"].([]string)
	if !ok || len(tags) != 2 || tags[0] != "customer:alpha" || tags[1] != "critical" {
		t.Fatalf("guest routing tags = %#v", alert.Metadata["tags"])
	}
}

func TestPBSOfflineNormalizesStatusAndConnectionHealth(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		pbs  models.PBSInstance
		want bool
	}{
		{
			name: "status offline",
			pbs:  models.PBSInstance{Status: " OFFLINE "},
			want: true,
		},
		{
			name: "connection health error",
			pbs:  models.PBSInstance{Status: "online", ConnectionHealth: " Error "},
			want: true,
		},
		{
			name: "connection health failed",
			pbs:  models.PBSInstance{Status: "online", ConnectionHealth: "FAILED"},
			want: true,
		},
		{
			name: "connection health unhealthy",
			pbs:  models.PBSInstance{Status: "online", ConnectionHealth: " unhealthy "},
			want: true,
		},
		{
			name: "online and healthy",
			pbs:  models.PBSInstance{Status: "online", ConnectionHealth: "healthy"},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isPBSOffline(tt.pbs); got != tt.want {
				t.Fatalf("isPBSOffline() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestFormatZFSDeviceResourceNamePreservesDevicePath(t *testing.T) {
	t.Parallel()
	got := formatZFSDeviceResourceName("local-zfs", "data", "/dev/sda4")
	if got != "local-zfs (data, /dev/sda4)" {
		t.Fatalf("formatZFSDeviceResourceName() = %q, want %q", got, "local-zfs (data, /dev/sda4)")
	}
	if strings.Contains(got, "//") {
		t.Fatalf("expected formatted resource name not to contain doubled slash, got %q", got)
	}
}

// newTestManager creates a Manager with an isolated temp directory for testing.
// Using NewManagerWithDataDir avoids mutating process-wide PULSE_DATA_DIR so
// parallel tests can construct and run managers concurrently.
func newTestManager(t *testing.T) *Manager {
	t.Helper()

	m := NewManagerWithDataDir(t.TempDir())
	t.Cleanup(m.Stop)
	return m
}

// testLogCapture collects log events for captureTestLogs. TestMain installs
// its hook before any test runs: writing log.Logger inside a test would race
// with goroutines of managers that earlier tests left running.
var testLogCapture struct {
	mu     sync.Mutex
	active bool
	lines  []capturedLogLine
	hook   func(zerolog.Level, string)
}

type capturedLogLine struct {
	level   zerolog.Level
	message string
}

func TestMain(m *testing.M) {
	log.Logger = log.Logger.Hook(zerolog.HookFunc(func(_ *zerolog.Event, level zerolog.Level, message string) {
		testLogCapture.mu.Lock()
		if testLogCapture.active {
			testLogCapture.lines = append(testLogCapture.lines, capturedLogLine{level: level, message: message})
		}
		hook := testLogCapture.hook
		testLogCapture.mu.Unlock()
		if hook != nil {
			hook(level, message)
		}
	}))
	os.Exit(m.Run())
}

// captureTestLogs records log events, debug included, until the test ends.
// The returned func counts the events seen so far with a level and message.
func captureTestLogs(t *testing.T) func(zerolog.Level, string) int {
	t.Helper()
	originalLevel := zerolog.GlobalLevel()
	zerolog.SetGlobalLevel(zerolog.DebugLevel)
	testLogCapture.mu.Lock()
	testLogCapture.active = true
	testLogCapture.lines = nil
	testLogCapture.mu.Unlock()
	t.Cleanup(func() {
		testLogCapture.mu.Lock()
		testLogCapture.active = false
		testLogCapture.lines = nil
		testLogCapture.mu.Unlock()
		zerolog.SetGlobalLevel(originalLevel)
	})
	return func(level zerolog.Level, message string) int {
		testLogCapture.mu.Lock()
		defer testLogCapture.mu.Unlock()
		n := 0
		for _, line := range testLogCapture.lines {
			if line.level == level && line.message == message {
				n++
			}
		}
		return n
	}
}

func TestAcknowledgePersistsThroughCheckMetric(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()
	// Set config fields directly to bypass UpdateConfig's default value enforcement
	m.mu.Lock()
	m.config.TimeThresholds = map[string]int{}
	m.config.SuppressionWindow = 0
	m.config.MinimumDelta = 0
	m.mu.Unlock()

	threshold := &HysteresisThreshold{Trigger: 80, Clear: 70}
	m.checkMetric("res1", "Resource", "node1", "inst1", "guest", "usage", 90, threshold, nil)
	canonicalState := buildCanonicalStateID("res1", "metric-threshold:usage")
	if !testHasActiveAlert(t, m, canonicalState) {
		t.Fatalf("expected alert to be created")
	}

	if err := m.AcknowledgeAlert(canonicalState, "tester"); err != nil {
		t.Fatalf("ack failed: %v", err)
	}

	if !m.activeAlerts[canonicalState].Acknowledged {
		t.Fatalf("acknowledged flag not set")
	}

	alerts := m.GetActiveAlerts()
	if len(alerts) != 1 || !alerts[0].Acknowledged {
		t.Fatalf("GetActiveAlerts lost acknowledgement")
	}

	m.checkMetric("res1", "Resource", "node1", "inst1", "guest", "usage", 85, threshold, nil)
	if !m.activeAlerts[canonicalState].Acknowledged {
		t.Fatalf("acknowledged flag lost after update")
	}
}

func TestMetricRuntimeStoresOptionsOnCanonicalAlert(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()
	m.mu.Lock()
	m.config.TimeThresholds = map[string]int{}
	m.config.SuppressionWindow = 0
	m.config.MinimumDelta = 0
	m.mu.Unlock()

	threshold := &HysteresisThreshold{Trigger: 80, Clear: 70}
	m.checkMetric("metric-runtime-res", "Runtime Resource", "node1", "inst1", "guest", "cpu", 95, threshold, &metricOptions{
		Message:     "custom metric runtime message",
		MonitorOnly: true,
		Metadata: map[string]interface{}{
			"source": "metric-runtime-test",
		},
	})

	alert := testRequireActiveAlert(t, m, buildCanonicalStateID("metric-runtime-res", "metric-threshold:cpu"))
	if alert.Message != "custom metric runtime message" {
		t.Fatalf("alert message = %q, want custom metric runtime message", alert.Message)
	}
	if got, ok := alert.Metadata["monitorOnly"].(bool); !ok || !got {
		t.Fatalf("monitorOnly metadata = %#v, want true", alert.Metadata["monitorOnly"])
	}
	if got := alert.Metadata["source"]; got != "metric-runtime-test" {
		t.Fatalf("source metadata = %#v, want metric-runtime-test", got)
	}
}

func TestCheckMetricUsesCanonicalTrackingKeyForExistingAlertState(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()
	m.mu.Lock()
	m.config.TimeThresholds = map[string]int{}
	m.config.SuppressionWindow = 5
	m.config.MinimumDelta = 0
	m.mu.Unlock()

	resourceID := "res1"
	alertID := resourceID + "-cpu"
	canonicalState := buildCanonicalStateID(resourceID, "metric-threshold:cpu")
	lastSeen := time.Now().Add(-time.Minute)
	alert := &Alert{
		ID:              alertID,
		Type:            "cpu",
		Level:           AlertLevelWarning,
		ResourceID:      resourceID,
		ResourceName:    "Resource",
		CanonicalSpecID: "metric-threshold:cpu",
		CanonicalKind:   "metric_threshold",
		CanonicalState:  canonicalState,
		StartTime:       lastSeen,
		LastSeen:        lastSeen,
		Value:           81,
		Threshold:       80,
	}

	m.mu.Lock()
	m.setActiveAlertNoLock(canonicalState, alert)
	m.suppressedUntil[canonicalState] = time.Now().Add(time.Hour)
	m.mu.Unlock()

	threshold := &HysteresisThreshold{Trigger: 80, Clear: 70}
	m.checkMetric(resourceID, "Resource", "node1", "inst1", "guest", "cpu", 95, threshold, nil)

	m.mu.RLock()
	updated, exists := testLookupActiveAlert(t, m, canonicalState)
	_, hasLegacySuppression := m.suppressedUntil[alertID]
	m.mu.RUnlock()

	if !exists {
		t.Fatalf("expected existing alert to remain active")
	}
	if !updated.LastSeen.Equal(lastSeen) {
		t.Fatalf("expected canonical suppression to prevent update, lastSeen changed from %v to %v", lastSeen, updated.LastSeen)
	}
	if hasLegacySuppression {
		t.Fatalf("expected suppression to remain keyed by canonical state, not legacy alert ID")
	}
}

func TestCheckMetricClearsAlertWhenThresholdDisabled(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()
	m.mu.Lock()
	m.config.TimeThresholds = map[string]int{}
	m.config.SuppressionWindow = 0
	m.config.MinimumDelta = 0
	m.mu.Unlock()

	// First, create an active alert with an enabled threshold
	threshold := &HysteresisThreshold{Trigger: 80, Clear: 70}
	m.checkMetric("res1", "Resource", "node1", "inst1", "guest", "memory", 90, threshold, nil)
	canonicalState := buildCanonicalStateID("res1", "metric-threshold:memory")

	m.mu.RLock()
	_, exists := testLookupActiveAlert(t, m, canonicalState)
	m.mu.RUnlock()
	if !exists {
		t.Fatalf("expected alert to be created")
	}

	// Now call checkMetric with a disabled threshold (Trigger=0) — should clear the alert
	disabledThreshold := &HysteresisThreshold{Trigger: 0, Clear: 0}
	m.checkMetric("res1", "Resource", "node1", "inst1", "guest", "memory", 90, disabledThreshold, nil)

	m.mu.RLock()
	_, stillExists := testLookupActiveAlert(t, m, canonicalState)
	m.mu.RUnlock()
	if stillExists {
		t.Errorf("expected alert to be cleared when threshold is disabled (Trigger=0)")
	}

	// Also test with nil threshold
	// Re-create the alert
	m.checkMetric("res1", "Resource", "node1", "inst1", "guest", "memory", 90, threshold, nil)
	m.mu.RLock()
	_, exists = m.activeAlerts[canonicalState]
	m.mu.RUnlock()
	if !exists {
		t.Fatalf("expected alert to be re-created")
	}

	// Call with nil threshold — should also clear
	m.checkMetric("res1", "Resource", "node1", "inst1", "guest", "memory", 90, nil, nil)

	m.mu.RLock()
	_, stillExists = m.activeAlerts[canonicalState]
	m.mu.RUnlock()
	if stillExists {
		t.Errorf("expected alert to be cleared when threshold is nil")
	}
}

func TestGetActiveAlertsKeepsInstanceScopedNodeDisplayNames(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()
	m.mu.Lock()
	m.config.TimeThresholds = map[string]int{}
	m.config.SuppressionWindow = 0
	m.config.MinimumDelta = 0
	m.mu.Unlock()

	threshold := &HysteresisThreshold{Trigger: 80, Clear: 70}

	m.UpdateNodeDisplayName("cluster-a", "pve", "Alpha")
	m.UpdateNodeDisplayName("cluster-b", "pve", "Beta")

	m.checkMetric("guest-a", "vm-a", "pve", "cluster-a", "guest", "cpu", 90, threshold, nil)
	m.checkMetric("guest-b", "vm-b", "pve", "cluster-b", "guest", "cpu", 91, threshold, nil)

	m.UpdateNodeDisplayName("cluster-a", "pve", "Alpha Updated")
	m.checkMetric("guest-a", "vm-a", "pve", "cluster-a", "guest", "cpu", 92, threshold, nil)
	m.checkMetric("guest-b", "vm-b", "pve", "cluster-b", "guest", "cpu", 93, threshold, nil)

	gotByResourceID := make(map[string]Alert)
	for _, alert := range m.GetActiveAlerts() {
		gotByResourceID[alert.ResourceID] = alert
	}

	if gotByResourceID["guest-a"].NodeDisplayName != "Alpha Updated" {
		t.Fatalf("guest-a node display name = %q, want %q", gotByResourceID["guest-a"].NodeDisplayName, "Alpha Updated")
	}
	if gotByResourceID["guest-b"].NodeDisplayName != "Beta" {
		t.Fatalf("guest-b node display name = %q, want %q", gotByResourceID["guest-b"].NodeDisplayName, "Beta")
	}
}

func TestNodeDisplayNameCacheKeyTrimsParts(t *testing.T) {
	t.Parallel()
	got := nodeDisplayNameCacheKey(" cluster-a ", " pve ")
	if got != "cluster-a\x00pve" {
		t.Fatalf("nodeDisplayNameCacheKey() = %q, want %q", got, "cluster-a\x00pve")
	}
}

func TestAlertHistoryUsesDisplayNameForPriorNativeAlias(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	node := models.Node{
		ID: "production-pve-old", NodeIdentity: "production-pve-old",
		Name: "pve-new", NativeNameAliases: []string{"pve-old"},
		DisplayName: "Render East", Instance: "cluster-api",
	}
	m.CheckNode(node)

	history := m.applyCurrentNodeDisplayNames([]Alert{{
		Node: "pve-old", Instance: "cluster-api", NodeDisplayName: "Old label",
	}})
	if history[0].NodeDisplayName != "Render East" {
		t.Fatalf("historical alias display name = %q, want Render East", history[0].NodeDisplayName)
	}
	if history[0].Node != "pve-old" {
		t.Fatalf("history diagnostic native name changed: %+v", history[0])
	}
}

func TestHostResourceIDTrimsID(t *testing.T) {
	t.Parallel()
	if got := hostResourceID(" host-1 "); got != "agent:host-1" {
		t.Fatalf("hostResourceID() = %q, want %q", got, "agent:host-1")
	}
	if got := hostResourceID(" \t "); got != "agent:unknown" {
		t.Fatalf("blank hostResourceID() = %q, want %q", got, "agent:unknown")
	}
}

func TestBuildBackupPVETemplateSubjectKeyTrimsParts(t *testing.T) {
	t.Parallel()
	got := BuildBackupPVETemplateSubjectKey(" inst ", " VM ", " node ", 702)
	if got != "inst\x00qemu\x00node\x00702" {
		t.Fatalf("BuildBackupPVETemplateSubjectKey() = %q, want %q", got, "inst\x00qemu\x00node\x00702")
	}
}

func TestProxmoxDiskCanonicalResourceIDTrimsIdentity(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, instance, node, path, want string
	}{
		{"trimmed source identity", " inst ", " node ", "/dev/sda", "inst:node:disk:dev-sda"},
		{"nested device path", "inst", "node", "/dev/disk/by-id/ATA_DISK", "inst:node:disk:dev-disk-by-id-ata-disk"},
		{"root path", "inst", "node", "/", "inst:node:disk:root"},
		{"missing path keeps legacy identity", "inst", "node", "", "inst:node:disk:"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := proxmoxDiskCanonicalResourceID(tt.instance, tt.node, tt.path); got != tt.want {
				t.Fatalf("proxmoxDiskCanonicalResourceID() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestQuietHoursCategoryForResourceIncidentUsesIncidentCategoryMetadata(t *testing.T) {
	t.Parallel()
	availability := &Alert{
		Type: "resource-incident",
		Metadata: map[string]interface{}{
			"incidentCategory": unifiedresources.IncidentCategoryAvailability,
		},
	}
	if got := quietHoursCategoryForAlert(availability); got != "offline" {
		t.Fatalf("availability resource incident category = %q, want offline", got)
	}

	health := &Alert{
		Type: "resource-incident",
		Metadata: map[string]interface{}{
			"incidentCategory": unifiedresources.IncidentCategoryHealth,
		},
	}
	if got := quietHoursCategoryForAlert(health); got != "performance" {
		t.Fatalf("health resource incident category = %q, want performance", got)
	}
}

func TestShouldSuppressNotificationTreatsQuietHoursEndMinuteAsInclusive(t *testing.T) {
	t.Parallel()
	m := fixedQuietHoursTestManager(
		t,
		time.Date(2026, time.April, 12, 23, 59, 31, 0, time.UTC),
		QuietHours{
			Enabled:  true,
			Start:    "00:00",
			End:      "23:59",
			Timezone: "UTC",
			Days: map[string]bool{
				"monday": true, "tuesday": true, "wednesday": true,
				"thursday": true, "friday": true, "saturday": true, "sunday": true,
			},
		},
	)

	suppressed, reason := m.shouldSuppressNotificationWithDiagnostics(&Alert{
		ID:    "warn",
		Type:  "cpu",
		Level: AlertLevelWarning,
	}, nil)
	if !suppressed || reason != "non-critical" {
		t.Fatalf("expected warning alert to stay inside quiet hours through 23:59, got suppressed=%t reason=%q", suppressed, reason)
	}
}

func TestCheckGuestSkipsAlertsWhenMetricDisabled(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	vmID := "instance-node-101"
	instanceName := "instance"

	// Start with default configuration to allow CPU alerts.
	initialConfig := AlertConfig{
		Enabled: true,
		GuestDefaults: ThresholdConfig{
			CPU: &HysteresisThreshold{Trigger: 80, Clear: 75},
		},
		TimeThresholds: map[string]int{},
		NodeDefaults: ThresholdConfig{
			CPU:    &HysteresisThreshold{Trigger: 80, Clear: 75},
			Memory: &HysteresisThreshold{Trigger: 85, Clear: 80},
			Disk:   &HysteresisThreshold{Trigger: 90, Clear: 85},
		},
		StorageDefault: HysteresisThreshold{Trigger: 85, Clear: 80},
		Overrides:      make(map[string]ThresholdConfig),
	}
	m.UpdateConfig(initialConfig)
	m.mu.Lock()
	m.config.TimeThresholds = map[string]int{}
	m.config.ActivationState = ActivationActive
	m.mu.Unlock()

	var dispatched []*Alert
	done := make(chan struct{}, 1)
	var resolved []string
	resolvedDone := make(chan struct{}, 1)
	m.SetAlertCallback(func(alert *Alert) {
		dispatched = append(dispatched, alert)
		select {
		case done <- struct{}{}:
		default:
		}
	})
	m.SetResolvedCallback(func(alertID string) {
		resolved = append(resolved, alertID)
		select {
		case resolvedDone <- struct{}{}:
		default:
		}
	})

	vm := models.VM{
		ID:       vmID,
		Name:     "test-vm",
		Node:     "node",
		Instance: instanceName,
		Status:   "running",
		CPU:      1.0, // 100% once multiplied by 100 inside CheckGuest
		Memory: models.Memory{
			Usage: 65,
		},
		Disk: models.Disk{
			Usage: 40,
		},
	}

	// Initial check should trigger an alert with default thresholds.
	m.CheckGuest(vm, instanceName)
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("did not receive initial alert dispatch")
	}
	if len(dispatched) != 1 {
		t.Fatalf("expected 1 alert before disabling metric, got %d", len(dispatched))
	}

	// Apply override disabling CPU alerts for this VM.
	disabledConfig := initialConfig
	disabledConfig.Overrides = map[string]ThresholdConfig{
		vmID: {
			CPU: &HysteresisThreshold{Trigger: -1, Clear: 0},
		},
	}
	disabledConfig.TimeThresholds = map[string]int{}
	m.UpdateConfig(disabledConfig)
	m.mu.Lock()
	m.config.TimeThresholds = map[string]int{}
	m.config.ActivationState = ActivationActive
	m.mu.Unlock()

	// Clear dispatched slice to capture only post-disable notifications.
	dispatched = dispatched[:0]
	done = make(chan struct{}, 1)

	// Re-run evaluation with high CPU; no alert should be dispatched.
	m.CheckGuest(vm, instanceName)
	select {
	case <-done:
		t.Fatalf("expected no alerts after disabling CPU metric, but callback fired")
	case <-time.After(100 * time.Millisecond):
		// No callback fired as expected.
	}

	// Active alerts should be cleared by the config update.
	m.mu.RLock()
	activeCount := len(m.activeAlerts)
	m.mu.RUnlock()
	if activeCount != 0 {
		t.Fatalf("expected active alerts to be cleared after disabling metric, got %d", activeCount)
	}

	select {
	case <-resolvedDone:
	case <-time.After(10 * time.Second):
		t.Fatalf("expected resolved callback to fire after disabling metric")
	}
	expectedResolvedID := canonicalMetricStateID(vmID, "cpu")
	if len(resolved) != 1 || resolved[0] != expectedResolvedID {
		t.Fatalf("expected resolved callback for %s, got %v", expectedResolvedID, resolved)
	}

	m.mu.RLock()
	isPending := testCoreIsPending(m, vmID, canonicalMetricSpecID(vmID, "cpu"))
	m.mu.RUnlock()
	if isPending {
		t.Fatalf("expected pending alert entry to be cleared after disabling metric")
	}
}

func TestPulseNoAlertsSuppressesGuestAlerts(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()
	m.mu.Lock()
	m.config.TimeThresholds = map[string]int{}
	m.config.ActivationState = ActivationActive
	m.mu.Unlock()

	var dispatched int
	m.SetAlertCallback(func(alert *Alert) {
		dispatched++
	})

	vm := models.VM{
		ID:       "inst/qemu/101",
		Name:     "test-vm",
		Node:     "node1",
		Instance: "inst",
		Status:   "running",
		CPU:      1.0,
		Memory: models.Memory{
			Usage: 95,
		},
		Disk: models.Disk{
			Usage: 95,
		},
		Tags: []string{"pulse-no-alerts"},
	}

	m.CheckGuest(vm, "inst")

	if dispatched != 0 {
		t.Fatalf("expected no alert dispatch, got %d", dispatched)
	}

	if alerts := m.GetActiveAlerts(); len(alerts) != 0 {
		t.Fatalf("expected no active alerts, got %d", len(alerts))
	}
}

func TestPulseMonitorOnlySkipsDispatchButRetainsAlert(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()
	m.mu.Lock()
	m.config.TimeThresholds = map[string]int{}
	m.config.ActivationState = ActivationActive
	m.mu.Unlock()

	var dispatched int
	m.SetAlertCallback(func(alert *Alert) {
		dispatched++
	})

	vm := models.VM{
		ID:       "inst/qemu/102",
		Name:     "monitor-vm",
		Node:     "node1",
		Instance: "inst",
		Status:   "running",
		CPU:      1.0,
		Memory:   models.Memory{Usage: 90},
		Disk:     models.Disk{Usage: 50},
		Tags:     []string{"pulse-monitor-only"},
	}

	m.CheckGuest(vm, "inst")

	if dispatched != 0 {
		t.Fatalf("expected monitor-only alert to skip dispatch, got %d callbacks", dispatched)
	}

	alerts := m.GetActiveAlerts()
	if len(alerts) == 0 {
		t.Fatalf("expected monitor-only alert to remain active")
	}

	if alerts[0].Metadata == nil || alerts[0].Metadata["monitorOnly"] != true {
		t.Fatalf("expected alert metadata to mark monitorOnly, got %+v", alerts[0].Metadata)
	}
}

func TestPulseRelaxedThresholdsIncreaseCpuTrigger(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()
	m.mu.Lock()
	m.config.TimeThresholds = map[string]int{}
	m.mu.Unlock()

	vm := models.VM{
		ID:       "inst/qemu/103",
		Name:     "relaxed-vm",
		Node:     "node1",
		Instance: "inst",
		Status:   "running",
		CPU:      0.9, // 90%
		Memory:   models.Memory{Usage: 60},
		Disk:     models.Disk{Usage: 40},
		Tags:     []string{"pulse-relaxed"},
	}

	m.CheckGuest(vm, "inst")

	if alerts := m.GetActiveAlerts(); len(alerts) != 0 {
		t.Fatalf("expected no alerts at 90%% CPU with relaxed thresholds, got %d", len(alerts))
	}

	vm.CPU = 1.0
	m.CheckGuest(vm, "inst")

	if alerts := m.GetActiveAlerts(); len(alerts) == 0 {
		t.Fatalf("expected alert once CPU exceeds relaxed threshold")
	}
}

// pulse-relaxed lifted an Off trigger to its floor like any low trigger, so a
// relaxed guest with disk alerts off raised one at 96%. A config save then
// re-judged it by the Off threshold and resolved it, and the next poll raised
// it again. Relaxing a guest must not raise an alert its config turned off.
func TestPulseRelaxedKeepsOffGuestThresholdOff(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.mu.Lock()
	m.config.Enabled = true
	m.config.TimeThresholds = map[string]int{}
	m.config.GuestDefaults = ThresholdConfig{
		CPU:    &HysteresisThreshold{Trigger: 80, Clear: 75},
		Memory: &HysteresisThreshold{Trigger: 85, Clear: 80},
		Disk:   &HysteresisThreshold{Trigger: 0, Clear: 0},
	}
	m.mu.Unlock()

	vm := models.VM{
		ID:       "inst/qemu/105",
		Name:     "relaxed-vm",
		Node:     "node1",
		Instance: "inst",
		Status:   "running",
		Memory:   models.Memory{Usage: 40},
		Disk:     models.Disk{Usage: 96},
		Tags:     []string{"pulse-relaxed"},
	}

	m.CheckGuest(vm, "inst")
	if testHasActiveAlert(t, m, canonicalMetricStateID(vm.ID, "disk")) {
		t.Fatalf("expected no disk alert on a relaxed guest whose disk threshold is off")
	}
}

// A config save re-judges a relaxed guest's alert by the thresholds CheckGuest
// raised it under. Reevaluation rebuilt the guest from alert metadata without
// its tags, so an unset memory threshold, which pulse-relaxed sets to 92, read
// as no threshold there: the save resolved the alert with a recovery
// notification and the next poll raised it again. The tags are read back in
// the shape a restart restores them.
func TestConfigSaveJudgesRelaxedGuestAlertByRelaxedThresholds(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.mu.Lock()
	m.config.Enabled = true
	m.config.TimeThresholds = map[string]int{}
	m.config.GuestDefaults = ThresholdConfig{}
	m.mu.Unlock()

	vm := models.VM{
		ID:       "inst/qemu/106",
		Name:     "relaxed-vm",
		Node:     "node1",
		Instance: "inst",
		Status:   "running",
		Memory:   models.Memory{Usage: 95},
		Tags:     []string{"pulse-relaxed"},
	}
	memoryAlertID := canonicalMetricStateID(vm.ID, "memory")

	m.CheckGuest(vm, "inst")
	alert := testRequireActiveAlert(t, m, memoryAlertID)
	if alert.Threshold != 92 {
		t.Fatalf("memory alert threshold = %v, want the relaxed 92", alert.Threshold)
	}

	m.mu.Lock()
	raw, err := json.Marshal(alert.Metadata)
	if err != nil {
		m.mu.Unlock()
		t.Fatalf("marshal metadata: %v", err)
	}
	var restored map[string]interface{}
	if err := json.Unmarshal(raw, &restored); err != nil {
		m.mu.Unlock()
		t.Fatalf("unmarshal metadata: %v", err)
	}
	alert.Metadata = restored
	m.mu.Unlock()
	if _, ok := restored["tags"].([]interface{}); !ok {
		t.Fatalf("restored tags = %T, want []interface{}", restored["tags"])
	}

	m.UpdateConfig(m.GetConfig())
	if !testHasActiveAlert(t, m, memoryAlertID) {
		t.Fatalf("expected a config save to keep a relaxed guest's memory alert over its relaxed trigger")
	}
}

// pulse-relaxed lifts a guest's disk threshold, but a filesystem's own
// override still decides that filesystem, while polling and on a config save.
// Judged by the guest's relaxed floor on save, a filesystem alert over its
// lower override resolved and the next poll raised it again.
func TestConfigSaveKeepsRelaxedGuestFilesystemOverride(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	guestID := BuildGuestKey("pve1", "node1", 108)
	m.mu.Lock()
	m.config.Enabled = true
	m.config.TimeThresholds = map[string]int{}
	m.config.GuestDefaults = ThresholdConfig{
		Disk: &HysteresisThreshold{Trigger: 90, Clear: 85},
	}
	m.config.Overrides = map[string]ThresholdConfig{
		"guest-disk:guest:pve1:108/disk:boot-dev-vda1": {
			Disk: &HysteresisThreshold{Trigger: 85, Clear: 80},
		},
	}
	m.mu.Unlock()

	vm := models.VM{
		ID:       guestID,
		VMID:     108,
		Name:     "relaxed-fs",
		Node:     "node1",
		Instance: "pve1",
		Status:   "running",
		Disks: []models.Disk{
			{Mountpoint: "/boot", Device: "/dev/vda1", Usage: 92, Total: 100, Used: 92, Free: 8},
		},
		Tags: []string{"pulse-relaxed"},
	}
	bootAlertID := canonicalMetricStateID(guestID+"-disk-boot-dev-vda1", "disk")

	m.CheckGuest(vm, "pve1")
	if !testHasActiveAlert(t, m, bootAlertID) {
		t.Fatalf("expected a /boot alert over its 85%% override on a relaxed guest")
	}
	m.UpdateConfig(m.GetConfig())
	if !testHasActiveAlert(t, m, bootAlertID) {
		t.Fatalf("expected a config save to keep a relaxed guest's /boot alert over its own 85%% override")
	}
}

func TestClearAlertMarksResolutionAndReturnsStatus(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()
	m.mu.Lock()
	m.config.TimeThresholds = map[string]int{}
	m.mu.Unlock()

	vm := models.VM{
		ID:       "inst/qemu/104",
		Name:     "clear-vm",
		Node:     "node1",
		Instance: "inst",
		Status:   "running",
		CPU:      1.0,
		Memory:   models.Memory{Usage: 80},
		Disk:     models.Disk{Usage: 80},
	}

	m.CheckGuest(vm, "inst")
	alerts := m.GetActiveAlerts()
	if len(alerts) == 0 {
		t.Fatalf("expected alert to be active before clearing")
	}

	alertID := alerts[0].ID
	if ok := m.ClearAlert(alertID); !ok {
		t.Fatalf("expected manual clear to succeed")
	}

	if remaining := m.GetActiveAlerts(); len(remaining) != 0 {
		t.Fatalf("expected no active alerts after clear, found %d", len(remaining))
	}

	resolved := m.GetRecentlyResolved()
	if len(resolved) == 0 || resolved[0].Alert.ID != alertID {
		t.Fatalf("expected alert %s to be tracked as recently resolved", alertID)
	}

	if ok := m.ClearAlert(alertID); ok {
		t.Fatalf("expected second clear to report missing alert")
	}
}

func TestClearAlertByCanonicalAliasRemovesActiveState(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	resourceID := "guest-200"
	canonicalState := buildCanonicalStateID(resourceID, "metric-threshold:cpu")
	now := time.Now()
	alert := &Alert{
		ID:              "guest-200-cpu",
		Type:            "cpu",
		Level:           AlertLevelWarning,
		ResourceID:      resourceID,
		CanonicalSpecID: "metric-threshold:cpu",
		CanonicalKind:   "metric_threshold",
		CanonicalState:  canonicalState,
		ResourceName:    "guest-200",
		StartTime:       now.Add(-time.Minute),
		LastSeen:        now,
	}

	m.mu.Lock()
	m.setActiveAlertNoLock(alert.ID, alert)
	m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: resourceID, Key: "metric-threshold:cpu", Matched: true, Severity: reducer.SeverityWarning, ObservedAt: now}, reducer.DiscreteRule{Confirmations: 3})
	m.suppressedUntil[canonicalState] = now.Add(time.Minute)
	m.alertRateLimit[canonicalState] = []time.Time{now}
	m.mu.Unlock()

	if ok := m.ClearAlert(canonicalState); !ok {
		t.Fatalf("expected manual clear by canonical alias to succeed")
	}

	m.mu.RLock()
	_, active := m.getActiveAlertNoLock(canonicalState)
	pending := testCoreIsPending(m, resourceID, "metric-threshold:cpu")
	_, suppressed := m.suppressedUntil[canonicalState]
	_, rateLimited := m.alertRateLimit[canonicalState]
	m.mu.RUnlock()

	if active {
		t.Fatal("expected canonical alias clear to remove active alert")
	}
	if pending || suppressed || rateLimited {
		t.Fatalf("expected canonical alias clear to remove tracking state: pending=%v suppressed=%v rateLimited=%v", pending, suppressed, rateLimited)
	}
}

func TestAddRecentlyResolvedUsesCanonicalStorageKey(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	resourceID := "res1"
	alertID := "res1-cpu"
	canonicalState := buildCanonicalStateID(resourceID, "metric-threshold:cpu")
	resolved := &ResolvedAlert{
		Alert: &Alert{
			ID:              alertID,
			Type:            "cpu",
			ResourceID:      resourceID,
			CanonicalSpecID: "metric-threshold:cpu",
			CanonicalKind:   "metric_threshold",
			CanonicalState:  canonicalState,
		},
		ResolvedTime: time.Now(),
	}

	m.addRecentlyResolvedUnlocked(resolved)

	m.resolvedMutex.RLock()
	_, storedByCanonicalState := m.recentlyResolved[canonicalState]
	_, storedByPublicID := m.recentlyResolved[alertID]
	m.resolvedMutex.RUnlock()
	if !storedByCanonicalState {
		t.Fatalf("expected recently resolved alert to be stored by canonical state")
	}
	if storedByPublicID {
		t.Fatalf("expected recently resolved alert not to be stored by public ID")
	}

	if got := m.GetResolvedAlert(canonicalState); got == nil || got.Alert == nil || got.Alert.ID != canonicalState {
		t.Fatalf("expected resolved lookup by canonical state")
	}
	if got := m.GetResolvedAlert(canonicalState); got == nil || got.Alert == nil || got.Alert.CanonicalState != canonicalState {
		t.Fatalf("expected resolved lookup by canonical state")
	}
}

func TestHandleDockerHostRemovedClearsAlertsAndTracking(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	host := models.DockerHost{ID: "host1", DisplayName: "Host One", Hostname: "host-one"}
	containerResourceID := "docker:host1/container1"
	containerAlertID := "docker-container-state-" + containerResourceID
	hostAlertID := "docker-host-offline-host1"
	hostResourceID := "docker:host1"

	m.mu.Lock()
	hostStorageKey, hostAlert := testNewCanonicalAlert(hostResourceID, canonicalConnectivitySpecID(hostResourceID), "connectivity", "docker-host-offline")
	m.setActiveAlertNoLock(hostStorageKey, hostAlert)
	containerStorageKey, containerAlert := testNewCanonicalAlert(containerResourceID, canonicalDiscreteStateSpecID(containerResourceID, "runtime-state"), "discrete-state", "docker-container-state")
	m.setActiveAlertNoLock(containerStorageKey, containerAlert)
	m.dockerRestartTracking[containerResourceID] = &dockerRestartRecord{}
	m.mu.Unlock()

	m.HandleDockerHostRemoved(host)

	m.mu.RLock()
	defer m.mu.RUnlock()

	if testHasActiveAlert(t, m, containerAlertID) {
		t.Fatalf("expected container alerts to be cleared")
	}
	if testHasActiveAlert(t, m, hostAlertID) {
		t.Fatalf("expected host offline alert to be cleared")
	}
	if testCoreHasIncident(m, "docker:"+host.ID, canonicalConnectivitySpecID("docker:"+host.ID)) {
		t.Fatalf("expected offline tracking to be cleared")
	}
	if testCoreHasIncident(m, containerResourceID, canonicalDiscreteStateSpecID(containerResourceID, "runtime-state")) {
		t.Fatalf("expected state confirmation to be cleared")
	}
	if _, exists := m.dockerRestartTracking[containerResourceID]; exists {
		t.Fatalf("expected restart tracking to be cleared")
	}
}

func TestCheckHostGeneratesMetricAlerts(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()
	m.mu.Lock()
	m.config.TimeThresholds = map[string]int{}
	m.mu.Unlock()

	host := models.Host{
		ID:          "host-1",
		DisplayName: "Test Host",
		Hostname:    "host-1.example",
		Platform:    "linux",
		OSName:      "ubuntu",
		CPUUsage:    95,
		CPUCount:    8,
		Memory: models.Memory{
			Usage: 92,
			Total: 16384,
			Used:  15000,
			Free:  1384,
		},
		Disks: []models.Disk{
			{
				Mountpoint: "/",
				Usage:      93,
				Total:      100,
				Used:       93,
				Free:       7,
			},
		},
		Status:          "online",
		IntervalSeconds: 30,
		LastSeen:        time.Now(),
		Tags:            []string{"prod"},
	}

	m.CheckHost(host)

	m.mu.RLock()
	defer m.mu.RUnlock()

	cpuResourceID := hostResourceID(host.ID)
	cpuAlertID := canonicalMetricStateID(cpuResourceID, "cpu")
	cpuAlert, exists := testLookupActiveAlert(t, m, cpuAlertID)
	if !exists {
		t.Fatalf("expected CPU alert %q to be active", cpuAlertID)
	}
	if got := cpuAlert.Metadata["canonicalAlertKind"]; got != string(alertspecs.AlertSpecKindMetricThreshold) {
		t.Fatalf("cpu canonicalAlertKind = %v, want %s", got, alertspecs.AlertSpecKindMetricThreshold)
	}
	if got := cpuAlert.Metadata["canonicalSpecID"]; got != canonicalMetricSpecID(cpuResourceID, "cpu") {
		t.Fatalf("cpu canonicalSpecID = %v, want %s", got, canonicalMetricSpecID(cpuResourceID, "cpu"))
	}

	memAlertID := canonicalMetricStateID(cpuResourceID, "memory")
	memAlert, exists := testLookupActiveAlert(t, m, memAlertID)
	if !exists {
		t.Fatalf("expected memory alert %q to be active", memAlertID)
	}
	if got := memAlert.Metadata["canonicalAlertKind"]; got != string(alertspecs.AlertSpecKindMetricThreshold) {
		t.Fatalf("memory canonicalAlertKind = %v, want %s", got, alertspecs.AlertSpecKindMetricThreshold)
	}
	if got := memAlert.Metadata["canonicalSpecID"]; got != canonicalMetricSpecID(cpuResourceID, "memory") {
		t.Fatalf("memory canonicalSpecID = %v, want %s", got, canonicalMetricSpecID(cpuResourceID, "memory"))
	}

	diskResourceID, _ := hostDiskResourceID(host, host.Disks[0])
	diskAlertID := canonicalMetricStateID(diskResourceID, "disk")
	diskAlert, exists := testLookupActiveAlert(t, m, diskAlertID)
	if !exists {
		t.Fatalf("expected disk alert %q to be active", diskAlertID)
	}
	if got := diskAlert.Metadata["canonicalAlertKind"]; got != string(alertspecs.AlertSpecKindMetricThreshold) {
		t.Fatalf("disk canonicalAlertKind = %v, want %s", got, alertspecs.AlertSpecKindMetricThreshold)
	}
	if got := diskAlert.Metadata["canonicalSpecID"]; got != canonicalMetricSpecID(diskResourceID, "disk") {
		t.Fatalf("disk canonicalSpecID = %v, want %s", got, canonicalMetricSpecID(diskResourceID, "disk"))
	}
}

func TestCheckHostDiskTemperatureAnnotatesCanonicalSpecMetadata(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()
	m.mu.Lock()
	m.config.TimeThresholds = map[string]int{}
	m.config.AgentDefaults = ThresholdConfig{
		DiskTemperature: &HysteresisThreshold{Trigger: 50.0, Clear: 45.0},
	}
	m.mu.Unlock()

	host := models.Host{
		ID:          "host-temp",
		DisplayName: "Temp Host",
		Hostname:    "host-temp.example",
		Sensors: models.HostSensorSummary{
			SMART: []models.HostDiskSMART{
				{
					Device:      "/dev/sda",
					Model:       "Samsung",
					Temperature: 55,
				},
			},
		},
		Status:          "online",
		IntervalSeconds: 30,
		LastSeen:        time.Now(),
	}

	m.CheckHost(host)

	resourceID := fmt.Sprintf("%s/disk_temp:%s", hostResourceID(host.ID), sanitizeHostComponent("/dev/sda"))
	alertID := canonicalMetricStateID(resourceID, "diskTemperature")
	m.mu.RLock()
	alert := testRequireActiveAlert(t, m, alertID)
	m.mu.RUnlock()
	if alert == nil {
		t.Fatalf("expected disk temperature alert %q", alertID)
	}
	if got := alert.Metadata["canonicalAlertKind"]; got != string(alertspecs.AlertSpecKindMetricThreshold) {
		t.Fatalf("canonicalAlertKind = %v, want %s", got, alertspecs.AlertSpecKindMetricThreshold)
	}
	if got := alert.Metadata["canonicalSpecID"]; got != canonicalMetricSpecID(resourceID, "diskTemperature") {
		t.Fatalf("canonicalSpecID = %v, want %s", got, canonicalMetricSpecID(resourceID, "diskTemperature"))
	}
}

func TestHandleHostOfflineRequiresConfirmations(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()
	host := models.Host{ID: "host-2", DisplayName: "Second Host", Hostname: "host-two"}
	alertID := fmt.Sprintf("host-offline-%s", host.ID)
	resourceKey := hostResourceID(host.ID)

	m.HandleHostOffline(host)
	m.mu.RLock()
	if testHasActiveAlert(t, m, alertID) {
		t.Fatalf("expected no alert after first offline detection")
	}
	if count := testCoreConfirmations(m, resourceKey, canonicalConnectivitySpecID(resourceKey)); count != 1 {
		t.Fatalf("expected confirmation count to be 1, got %d", count)
	}
	m.mu.RUnlock()

	m.HandleHostOffline(host)
	m.mu.RLock()
	if testHasActiveAlert(t, m, alertID) {
		t.Fatalf("expected no alert after second offline detection")
	}
	if count := testCoreConfirmations(m, resourceKey, canonicalConnectivitySpecID(resourceKey)); count != 2 {
		t.Fatalf("expected confirmation count to be 2, got %d", count)
	}
	m.mu.RUnlock()

	m.HandleHostOffline(host)
	m.mu.RLock()
	if !testHasActiveAlert(t, m, alertID) {
		t.Fatalf("expected alert %q after third offline detection", alertID)
	}
	m.mu.RUnlock()

	m.HandleHostOnline(host)
	m.mu.RLock()
	if testHasActiveAlert(t, m, alertID) {
		t.Fatalf("expected offline alert %q to be cleared after host online", alertID)
	}
	if testCoreHasIncident(m, resourceKey, canonicalConnectivitySpecID(resourceKey)) {
		t.Fatalf("expected offline confirmations to be cleared when host online")
	}
	m.mu.RUnlock()
}

func TestHandleHostOfflineNamesSilentAgentNotHostOutage(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()
	// A Proxmox node keeps reporting through its API while its linked agent
	// is silent, so the alert must not claim the host itself is offline.
	host := models.Host{ID: "host-linked", Hostname: "delly", LinkedNodeID: "homelab-delly"}
	alertID := canonicalConnectivityStateID(hostResourceID(host.ID))

	for i := 0; i < 3; i++ {
		m.HandleHostOffline(host)
	}

	m.mu.RLock()
	defer m.mu.RUnlock()
	alert, ok := testLookupActiveAlert(t, m, alertID)
	if !ok {
		t.Fatalf("expected alert %q after three offline detections", alertID)
	}
	if want := "Pulse agent on 'delly' stopped reporting"; alert.Message != want {
		t.Fatalf("message = %q, want %q", alert.Message, want)
	}
	if want := "Pulse agent stopped reporting"; alert.Summary != want {
		t.Fatalf("summary = %q, want %q", alert.Summary, want)
	}
	if want := "delly (Host Agent)"; alert.ResourceName != want {
		t.Fatalf("resource name = %q, want %q", alert.ResourceName, want)
	}
}

func TestHandleHostOfflineWithCorrelationPreservesHostLifecycleIdentity(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	host := models.Host{ID: "host-correlated", Hostname: "pve-1"}
	correlation := NewSharedSystemAlertCorrelation(
		"pve:delly",
		AlertCorrelationRoleSupporting,
		"verified-proxmox-node-agent-link",
	)

	for range 3 {
		m.HandleHostOfflineWithCorrelation(host, correlation)
	}

	alert := testRequireActiveAlert(t, m, canonicalConnectivityStateID(hostResourceID(host.ID)))
	if alert.ResourceID != hostResourceID(host.ID) {
		t.Fatalf("host lifecycle resource = %q, want %q", alert.ResourceID, hostResourceID(host.ID))
	}
	if alert.Correlation == nil || alert.Correlation.Key != "pve:delly" {
		t.Fatalf("host alert missing correlation: %+v", alert.Correlation)
	}
}

func TestCheckHostDisabledOverrideClearsAlerts(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()
	m.mu.Lock()
	m.config.TimeThresholds = map[string]int{}
	m.mu.Unlock()

	host := models.Host{
		ID:          "host-3",
		DisplayName: "Override Host",
		Hostname:    "override.example",
		CPUUsage:    90,
		Memory: models.Memory{
			Usage: 91,
			Total: 16000,
			Used:  14560,
			Free:  1440,
		},
		Disks: []models.Disk{
			{Mountpoint: "/data", Usage: 92, Total: 200, Used: 184, Free: 16},
		},
		Status:          "online",
		IntervalSeconds: 30,
		LastSeen:        time.Now(),
	}

	m.CheckHost(host)

	m.mu.RLock()
	if len(m.activeAlerts) == 0 {
		m.mu.RUnlock()
		t.Fatalf("expected active alerts prior to disabling host overrides")
	}
	m.mu.RUnlock()

	cfg := m.GetConfig()
	cfg.Overrides = map[string]ThresholdConfig{
		host.ID: {
			Disabled: true,
		},
	}
	m.UpdateConfig(cfg)
	m.mu.Lock()
	m.config.TimeThresholds = map[string]int{}
	m.mu.Unlock()

	m.CheckHost(host)

	m.mu.RLock()
	defer m.mu.RUnlock()
	if len(m.activeAlerts) != 0 {
		t.Fatalf("expected all host alerts to be cleared after disabling override, got %d", len(m.activeAlerts))
	}
}

func TestCheckSnapshotsForInstanceCreatesAndClearsAlerts(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	cfg := AlertConfig{
		Enabled:        true,
		StorageDefault: HysteresisThreshold{Trigger: 85, Clear: 80},
		SnapshotDefaults: SnapshotAlertConfig{
			Enabled:         true,
			WarningDays:     7,
			CriticalDays:    14,
			WarningSizeGiB:  0,
			CriticalSizeGiB: 0,
		},
		Overrides: make(map[string]ThresholdConfig),
	}
	m.UpdateConfig(cfg)
	m.mu.Lock()
	m.config.TimeThresholds = map[string]int{}
	m.mu.Unlock()

	now := time.Now()
	snapshots := []models.GuestSnapshot{
		{
			ID:        "inst-node-100-weekly",
			Name:      "weekly",
			Node:      "node",
			Instance:  "inst",
			Type:      "qemu",
			VMID:      100,
			Time:      now.Add(-15 * 24 * time.Hour),
			SizeBytes: 60 << 30,
		},
	}
	guestLookups := map[string]GuestLookup{
		"inst:node:100": {Name: "app-server"},
	}

	m.CheckSnapshotsForInstance("inst", snapshots, guestLookups)

	m.mu.RLock()
	snapshotSpecID := "inst:node:100/snapshot:inst-node-100-weekly"
	alert, exists := testLookupActiveAlert(t, m, buildCanonicalStateID("inst:node:100", snapshotSpecID))
	m.mu.RUnlock()
	if !exists {
		t.Fatalf("expected snapshot age alert to be created")
	}
	if alert.Level != AlertLevelCritical {
		t.Fatalf("expected critical level for old snapshot, got %s", alert.Level)
	}
	if alert.ResourceName != "app-server snapshot 'weekly'" {
		t.Fatalf("unexpected resource name: %s", alert.ResourceName)
	}
	if got := alert.Metadata["canonicalAlertKind"]; got != "posture-threshold" {
		t.Fatalf("canonicalAlertKind = %v, want posture-threshold", got)
	}
	if got := alert.Metadata["canonicalSpecID"]; got != "inst:node:100/snapshot:inst-node-100-weekly" {
		t.Fatalf("canonicalSpecID = %v, want inst:node:100/snapshot:inst-node-100-weekly", got)
	}

	lookup := guestLookups["inst:node:100"]
	lookup.Tags = []string{"pulse-no-alerts"}
	guestLookups["inst:node:100"] = lookup
	m.CheckSnapshotsForInstance("inst", snapshots, guestLookups)

	m.mu.RLock()
	_, exists = testLookupActiveAlert(t, m, buildCanonicalStateID("inst:node:100", snapshotSpecID))
	m.mu.RUnlock()
	if exists {
		t.Fatalf("expected pulse-no-alerts to clear the snapshot alert")
	}

	lookup.Tags = nil
	guestLookups["inst:node:100"] = lookup
	m.CheckSnapshotsForInstance("inst", snapshots, guestLookups)
	m.mu.RLock()
	_, exists = testLookupActiveAlert(t, m, buildCanonicalStateID("inst:node:100", snapshotSpecID))
	m.mu.RUnlock()
	if !exists {
		t.Fatalf("expected snapshot alert to return after suppression is removed")
	}

	m.CheckSnapshotsForInstance("inst", nil, guestLookups)

	m.mu.RLock()
	_, exists = m.activeAlerts[buildCanonicalStateID("inst:node:100", snapshotSpecID)]
	m.mu.RUnlock()
	if exists {
		t.Fatalf("expected snapshot alert to be cleared when snapshot missing")
	}
}

func TestCheckSnapshotsRespectsConfiguredGuestTagBlacklist(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	cfg := AlertConfig{
		Enabled: true,
		SnapshotDefaults: SnapshotAlertConfig{
			Enabled:      true,
			WarningDays:  7,
			CriticalDays: 14,
		},
		GuestTagBlacklist: []string{"maintenance"},
	}
	m.UpdateConfig(cfg)

	snapshot := models.GuestSnapshot{
		ID:       "inst-node-100-weekly",
		Name:     "weekly",
		Node:     "node",
		Instance: "inst",
		Type:     "qemu",
		VMID:     100,
		Time:     time.Now().Add(-10 * 24 * time.Hour),
	}
	guestLookups := map[string]GuestLookup{
		"inst:node:100": {
			Name:     "app-server",
			Instance: "inst",
			Node:     "node",
			Type:     "qemu",
			VMID:     100,
			Tags:     []string{"production", "maintenance"},
		},
	}

	m.CheckSnapshotsForInstance("inst", []models.GuestSnapshot{snapshot}, guestLookups)

	m.mu.RLock()
	_, exists := testLookupActiveAlert(t, m, buildCanonicalStateID("inst:node:100", "inst:node:100/snapshot:inst-node-100-weekly"))
	m.mu.RUnlock()
	if exists {
		t.Fatalf("expected configured ignored tag to suppress snapshot alert")
	}
}

func TestCheckSnapshotsRespectsOverrides(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	cfg := AlertConfig{
		Enabled: true,
		SnapshotDefaults: SnapshotAlertConfig{
			Enabled:      true,
			WarningDays:  7,
			CriticalDays: 14,
		},
	}
	m.UpdateConfig(cfg)
	m.mu.Lock()
	m.mu.Unlock()

	now := time.Now()
	snapshots := []models.GuestSnapshot{
		{
			ID:       "inst:node:100:weekly",
			Name:     "weekly",
			Node:     "node",
			Instance: "inst",
			Type:     "qemu",
			VMID:     100,
			Time:     now.Add(-10 * 24 * time.Hour), // Triggers Warning (10 > 7)
		},
	}
	resourceKey := "inst:node:100"
	guestLookups := map[string]GuestLookup{
		resourceKey: {Name: "app-server"},
	}

	// 1. Verify warning alert is created
	m.CheckSnapshotsForInstance("inst", snapshots, guestLookups)
	m.mu.RLock()
	alert, exists := testLookupActiveAlert(t, m, "snapshot-age-inst:node:100:weekly")
	m.mu.RUnlock()
	if !exists {
		t.Fatalf("expected snapshot warning alert")
	}
	if alert.Level != AlertLevelWarning {
		t.Fatalf("expected warning alert, got %s", alert.Level)
	}

	// 2. Disable via override
	cfg = m.GetConfig()
	cfg.Overrides = map[string]ThresholdConfig{
		"inst:node:100": {
			Snapshot: &SnapshotAlertConfig{Enabled: false},
		},
	}
	m.UpdateConfig(cfg)
	m.CheckSnapshotsForInstance("inst", snapshots, guestLookups)
	m.mu.RLock()
	_, exists = m.activeAlerts["snapshot-age-inst:node:100:weekly"]
	m.mu.RUnlock()
	if exists {
		t.Fatalf("expected snapshot alert to be suppressed by override")
	}
}

func TestCheckSnapshotsForInstanceTriggersOnSnapshotSize(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	cfg := AlertConfig{
		Enabled:        true,
		StorageDefault: HysteresisThreshold{Trigger: 85, Clear: 80},
		SnapshotDefaults: SnapshotAlertConfig{
			Enabled:         true,
			WarningDays:     0,
			CriticalDays:    0,
			WarningSizeGiB:  50,
			CriticalSizeGiB: 100,
		},
		Overrides: make(map[string]ThresholdConfig),
	}
	m.UpdateConfig(cfg)
	m.mu.Lock()
	m.config.TimeThresholds = map[string]int{}
	m.mu.Unlock()

	now := time.Now()
	snapshots := []models.GuestSnapshot{
		{
			ID:        "inst-node-200-sizey",
			Name:      "pre-maintenance",
			Node:      "node",
			Instance:  "inst",
			Type:      "qemu",
			VMID:      200,
			Time:      now.Add(-2 * time.Hour),
			SizeBytes: int64(120) << 30,
		},
	}
	guestLookups := map[string]GuestLookup{
		"inst:node:200": {Name: "db-server"},
	}

	m.CheckSnapshotsForInstance("inst", snapshots, guestLookups)

	m.mu.RLock()
	alert, exists := testLookupActiveAlert(t, m, "snapshot-age-inst-node-200-sizey")
	m.mu.RUnlock()
	if !exists {
		t.Fatalf("expected snapshot size alert to be created")
	}
	if alert.Level != AlertLevelCritical {
		t.Fatalf("expected critical level for large snapshot, got %s", alert.Level)
	}
	if alert.Value < 119.5 || alert.Value > 120.5 {
		t.Fatalf("expected alert value near 120 GiB, got %.2f", alert.Value)
	}
	if alert.Threshold != 100 {
		t.Fatalf("expected threshold 100 GiB, got %.2f", alert.Threshold)
	}
	if alert.Metadata == nil {
		t.Fatalf("expected metadata for snapshot alert")
	}
	if metric, ok := alert.Metadata["primaryMetric"].(string); !ok || metric != "size" {
		t.Fatalf("expected primary metric size, got %#v", alert.Metadata["primaryMetric"])
	}
	if sizeBytes, ok := alert.Metadata["snapshotSizeBytes"].(int64); !ok || sizeBytes == 0 {
		t.Fatalf("expected snapshotSizeBytes in metadata")
	}
	metrics, ok := alert.Metadata["triggeredMetrics"].([]string)
	if !ok {
		t.Fatalf("expected triggeredMetrics slice, got %#v", alert.Metadata["triggeredMetrics"])
	}
	foundSize := false
	for _, metric := range metrics {
		if metric == "size" {
			foundSize = true
			break
		}
	}
	if !foundSize {
		t.Fatalf("expected size metric recorded in metadata")
	}
}

func TestCheckSnapshotsForInstanceIncludesAgeAndSizeReasons(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	cfg := AlertConfig{
		Enabled:        true,
		StorageDefault: HysteresisThreshold{Trigger: 85, Clear: 80},
		SnapshotDefaults: SnapshotAlertConfig{
			Enabled:         true,
			WarningDays:     5,
			CriticalDays:    10,
			WarningSizeGiB:  40,
			CriticalSizeGiB: 80,
		},
		Overrides: make(map[string]ThresholdConfig),
	}
	m.UpdateConfig(cfg)
	m.mu.Lock()
	m.config.TimeThresholds = map[string]int{}
	m.mu.Unlock()

	now := time.Now()
	snapshots := []models.GuestSnapshot{
		{
			ID:        "inst-node-300-combined",
			Name:      "long-running",
			Node:      "node",
			Instance:  "inst",
			Type:      "qemu",
			VMID:      300,
			Time:      now.Add(-15 * 24 * time.Hour),
			SizeBytes: int64(90) << 30,
		},
	}
	guestLookups := map[string]GuestLookup{
		"inst:node:300": {Name: "app-server"},
	}

	m.CheckSnapshotsForInstance("inst", snapshots, guestLookups)

	m.mu.RLock()
	alert, exists := testLookupActiveAlert(t, m, "snapshot-age-inst-node-300-combined")
	m.mu.RUnlock()
	if !exists {
		t.Fatalf("expected combined snapshot alert to be created")
	}
	if alert.Level != AlertLevelCritical {
		t.Fatalf("expected critical level, got %s", alert.Level)
	}
	if !strings.Contains(alert.Message, "days old") || !strings.Contains(strings.ToLower(alert.Message), "gib") {
		t.Fatalf("expected alert message to reference age and size, got %q", alert.Message)
	}
	if alert.Metadata == nil {
		t.Fatalf("expected metadata for combined alert")
	}
	metrics, ok := alert.Metadata["triggeredMetrics"].([]string)
	if !ok {
		t.Fatalf("expected triggeredMetrics slice, got %#v", alert.Metadata["triggeredMetrics"])
	}
	if len(metrics) < 2 {
		t.Fatalf("expected both age and size metrics recorded, got %v", metrics)
	}
	if metric, ok := alert.Metadata["primaryMetric"].(string); !ok || metric != "age" {
		t.Fatalf("expected primary metric age, got %#v", alert.Metadata["primaryMetric"])
	}
}

func TestCheckBackupsRequiresObservedSuccessDates(t *testing.T) {
	t.Parallel()
	testBackupDateObservations(t)
}

func TestCheckBackupsCreatesAndClearsAlerts(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	m.mu.Lock()
	m.config.Enabled = true
	m.config.BackupDefaults = BackupAlertConfig{
		Enabled:      true,
		WarningDays:  7,
		CriticalDays: 14,
	}
	m.config.TimeThresholds = map[string]int{}
	m.mu.Unlock()

	now := time.Now()
	rollups := []recovery.ProtectionRollup{
		{
			RollupID: "res:vm:proxmox:inst:node:100",
			SubjectRef: &recovery.ExternalRef{
				Type:      "proxmox-vm",
				Namespace: "inst",
				Name:      "app-server",
				ID:        "inst:node:100",
				Class:     "node",
			},
			LastSuccessAt: ptrTime(now.Add(-15 * 24 * time.Hour)),
			LastOutcome:   recovery.OutcomeSuccess,
			Providers:     []recovery.Provider{recovery.ProviderProxmoxPVE},
		},
	}

	key := BuildGuestKey("inst", "node", 100)
	guestsByKey := map[string]GuestLookup{
		key: {
			Name:     "app-server",
			Instance: "inst",
			Node:     "node",
			Type:     "qemu",
			VMID:     100,
		},
	}
	guestsByVMID := map[string][]GuestLookup{
		"100": {guestsByKey[key]},
	}

	m.CheckBackups(rollups, guestsByKey, guestsByVMID)

	m.mu.RLock()
	backupSpecID := "inst:node:100-backup-age"
	alert, exists := testLookupActiveAlert(t, m, buildCanonicalStateID("inst:node:100", backupSpecID))
	m.mu.RUnlock()
	if !exists {
		t.Fatalf("expected backup age alert to be created")
	}
	if alert.Level != AlertLevelCritical {
		t.Fatalf("expected critical backup alert, got %s", alert.Level)
	}
	if got := alert.Metadata["canonicalAlertKind"]; got != "posture-threshold" {
		t.Fatalf("canonicalAlertKind = %v, want posture-threshold", got)
	}
	if got := alert.Metadata["canonicalSpecID"]; got != "inst:node:100-backup-age" {
		t.Fatalf("canonicalSpecID = %v, want inst:node:100-backup-age", got)
	}

	lookup := guestsByKey[key]
	lookup.Tags = []string{"pulse-no-alerts"}
	guestsByKey[key] = lookup
	guestsByVMID["100"] = []GuestLookup{lookup}
	m.CheckBackups(rollups, guestsByKey, guestsByVMID)

	m.mu.RLock()
	_, exists = testLookupActiveAlert(t, m, buildCanonicalStateID("inst:node:100", backupSpecID))
	m.mu.RUnlock()
	if exists {
		t.Fatalf("expected pulse-no-alerts to clear the backup alert")
	}

	lookup.Tags = nil
	guestsByKey[key] = lookup
	guestsByVMID["100"] = []GuestLookup{lookup}
	m.CheckBackups(rollups, guestsByKey, guestsByVMID)
	m.mu.RLock()
	_, exists = testLookupActiveAlert(t, m, buildCanonicalStateID("inst:node:100", backupSpecID))
	m.mu.RUnlock()
	if !exists {
		t.Fatalf("expected backup alert to return after suppression is removed")
	}

	// Recent backup clears alert
	rollups[0].LastSuccessAt = ptrTime(now)
	m.CheckBackups(rollups, guestsByKey, guestsByVMID)

	m.mu.RLock()
	_, exists = m.activeAlerts["backup-age-"+sanitizeAlertKey(key)]
	m.mu.RUnlock()
	if exists {
		t.Fatalf("expected backup-age alert to clear after fresh backup")
	}
}

func TestCheckBackupsRespectsOverrides(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	m.mu.Lock()
	m.config.Enabled = true
	m.config.BackupDefaults = BackupAlertConfig{
		Enabled:      true,
		WarningDays:  7,
		CriticalDays: 14,
	}
	m.mu.Unlock()

	now := time.Now()
	rollups := []recovery.ProtectionRollup{
		{
			RollupID: "res:vm:proxmox:inst:node:100",
			SubjectRef: &recovery.ExternalRef{
				Type:      "proxmox-vm",
				Namespace: "inst",
				Name:      "app-server",
				ID:        "inst:node:100",
				Class:     "node",
			},
			LastSuccessAt: ptrTime(now.Add(-10 * 24 * time.Hour)), // Triggers Warning (10 > 7)
			LastOutcome:   recovery.OutcomeSuccess,
			Providers:     []recovery.Provider{recovery.ProviderProxmoxPVE},
		},
	}

	key := BuildGuestKey("inst", "node", 100)
	resourceID := "inst:node:100"
	guestsByKey := map[string]GuestLookup{
		key: {
			ResourceID: resourceID,
			Name:       "app-server",
			Instance:   "inst",
			Node:       "node",
			Type:       "qemu",
			VMID:       100,
		},
	}
	guestsByVMID := map[string][]GuestLookup{
		"100": {guestsByKey[key]},
	}

	// 1. Verify warning alert is created with defaults
	m.CheckBackups(rollups, guestsByKey, guestsByVMID)
	m.mu.RLock()
	alert, exists := testLookupActiveAlert(t, m, "backup-age-"+sanitizeAlertKey(key))
	m.mu.RUnlock()
	if !exists {
		t.Fatalf("expected backup warning alert")
	}
	if alert.Level != AlertLevelWarning {
		t.Fatalf("expected warning alert, got %s", alert.Level)
	}

	// 2. Apply override to disable backup alerts for this guest
	cfg := m.GetConfig()
	cfg.Overrides = map[string]ThresholdConfig{
		resourceID: {
			Backup: &BackupAlertConfig{Enabled: false},
		},
	}
	m.UpdateConfig(cfg)

	m.CheckBackups(rollups, guestsByKey, guestsByVMID)
	m.mu.RLock()
	_, exists = m.activeAlerts["backup-age-"+sanitizeAlertKey(key)]
	m.mu.RUnlock()
	if exists {
		t.Fatalf("expected backup alert to be cleared/suppressed by override")
	}

	// 3. Apply override to change thresholds
	cfg.Overrides[resourceID] = ThresholdConfig{
		Backup: &BackupAlertConfig{
			Enabled:      true,
			WarningDays:  15, // 10 < 15, so no alert
			CriticalDays: 20,
		},
	}
	m.UpdateConfig(cfg)
	m.CheckBackups(rollups, guestsByKey, guestsByVMID)
	m.mu.RLock()
	_, exists = m.activeAlerts["backup-age-"+sanitizeAlertKey(key)]
	m.mu.RUnlock()
	if exists {
		t.Fatalf("expected no backup alert with increased thresholds in override")
	}

	// 4. Test global guest disable
	cfg.Overrides[resourceID] = ThresholdConfig{
		Disabled: true,
	}
	m.UpdateConfig(cfg)
	rollups[0].LastSuccessAt = ptrTime(now.Add(-30 * 24 * time.Hour)) // Way past defaults
	m.CheckBackups(rollups, guestsByKey, guestsByVMID)
	m.mu.RLock()
	_, exists = m.activeAlerts["backup-age-"+sanitizeAlertKey(key)]
	m.mu.RUnlock()
	if exists {
		t.Fatalf("expected no backup alert for globally disabled guest")
	}
}

func TestCheckBackupsHandlesPbsOnlyGuests(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	m.mu.Lock()
	m.config.Enabled = true
	m.config.BackupDefaults = BackupAlertConfig{
		Enabled:      true,
		WarningDays:  3,
		CriticalDays: 5,
	}
	m.mu.Unlock()

	now := time.Now()
	rollups := []recovery.ProtectionRollup{
		{
			RollupID: "ext:pbs-only-999",
			SubjectRef: &recovery.ExternalRef{
				Type:      "proxmox-vm",
				Namespace: "pbs-ns",
				Name:      "999",
				ID:        "999",
			},
			LastSuccessAt: ptrTime(now.Add(-6 * 24 * time.Hour)),
			LastOutcome:   recovery.OutcomeSuccess,
			Providers:     []recovery.Provider{recovery.ProviderProxmoxPBS},
		},
	}

	m.CheckBackups(rollups, map[string]GuestLookup{}, map[string][]GuestLookup{})

	m.mu.RLock()
	alert, found := testLookupActiveAlert(t, m, buildCanonicalStateID("backup-subject:ext-pbs-only-999", "backup-subject:ext-pbs-only-999-backup-age"))
	m.mu.RUnlock()
	if !found {
		t.Fatalf("expected PBS backup alert to be created")
	}
	if alert.Level != AlertLevelCritical {
		t.Fatalf("expected PBS backup alert to be critical")
	}
}

func TestCheckBackupsDisambiguatesWithNamespace(t *testing.T) {
	t.Parallel()
	// Test that when multiple guests have the same VMID from different instances,
	// the subject ref's connection label is used to match the backup to the
	// correct guest. This addresses issue #1095 where users have multiple PVE
	// instances with overlapping VMIDs and separate PBS instances backing
	// them up. The label must match a guest's instance or node exactly:
	// suffix matching let a PBS instance name cross-attribute clusters that
	// share a VMID (#1639), so "nat" no longer matches "pve-nat".
	m := newTestManager(t)
	m.ClearActiveAlerts()

	m.mu.Lock()
	m.config.Enabled = true
	m.config.BackupDefaults = BackupAlertConfig{
		Enabled:      true,
		WarningDays:  3,
		CriticalDays: 5,
	}
	m.mu.Unlock()

	now := time.Now()

	// Two guests with the same VMID (100) but on different instances
	guestsByKey := map[string]GuestLookup{
		"pve-node1-100": {
			ResourceID: "qemu/100",
			Name:       "webserver-pve",
			Instance:   "pve",
			Node:       "node1",
			Type:       "qemu",
			VMID:       100,
		},
		"pve-nat-node2-100": {
			ResourceID: "qemu/100",
			Name:       "webserver-nat",
			Instance:   "pve-nat",
			Node:       "node2",
			Type:       "qemu",
			VMID:       100,
		},
	}

	// Both guests have VMID "100"
	guestsByVMID := map[string][]GuestLookup{
		"100": {
			guestsByKey["pve-node1-100"],
			guestsByKey["pve-nat-node2-100"],
		},
	}

	// A subject ref labeled with the exact connection name matches the
	// "pve-nat" instance.
	rollups := []recovery.ProtectionRollup{
		{
			RollupID: "ext:pbs-nat-100",
			SubjectRef: &recovery.ExternalRef{
				Type:      "proxmox-vm",
				Namespace: "pve-nat", // exact connection label for the pve-nat location
				Name:      "100",
				ID:        "100",
			},
			LastSuccessAt: ptrTime(now.Add(-6 * 24 * time.Hour)), // Critical
			LastOutcome:   recovery.OutcomeSuccess,
			Providers:     []recovery.Provider{recovery.ProviderProxmoxPBS},
		},
	}

	m.CheckBackups(rollups, guestsByKey, guestsByVMID)

	m.mu.RLock()
	defer m.mu.RUnlock()

	// Should find an alert keyed to the pve-nat instance (node2), not pve (node1)
	expectedKey := "backup-age-pve-nat-node2-100"
	alert, exists := testLookupActiveAlert(t, m, expectedKey)
	if !exists {
		// List what keys we do have for debugging
		var keys []string
		for storageKey, active := range m.activeAlerts {
			keys = append(keys, effectiveAlertID(active, storageKey))
		}
		t.Fatalf("expected alert with key %q not found; found keys: %v", expectedKey, keys)
	}

	if alert.ResourceName != "webserver-nat backup" {
		t.Errorf("expected ResourceName 'webserver-nat backup', got %q", alert.ResourceName)
	}
	if alert.Instance != "pve-nat" {
		t.Errorf("expected Instance 'pve-nat', got %q", alert.Instance)
	}
}

func TestCheckBackupsRemapsStaleSubjectRefToUniqueLiveGuest(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	m.mu.Lock()
	m.config.Enabled = true
	m.config.BackupDefaults = BackupAlertConfig{
		Enabled:      true,
		WarningDays:  3,
		CriticalDays: 5,
	}
	m.mu.Unlock()

	now := time.Now()
	current := GuestLookup{
		ResourceID: "pve-current:node-a:100",
		Name:       "web-current",
		Instance:   "pve-current",
		Node:       "node-a",
		Type:       "qemu",
		VMID:       100,
	}
	staleMetadata := GuestLookup{
		Name:     "web-old",
		Instance: "pve-retired",
		Node:     "node-b",
		Type:     "qemu",
		VMID:     100,
	}

	rollups := []recovery.ProtectionRollup{
		{
			RollupID: "res:vm-web",
			SubjectRef: &recovery.ExternalRef{
				Type:      "proxmox-vm",
				Namespace: "pve-retired",
				Name:      "web-old",
				ID:        "pve-retired:node-b:100",
				Class:     "node-b",
			},
			LastSuccessAt: ptrTime(now.Add(-6 * 24 * time.Hour)),
			LastOutcome:   recovery.OutcomeSuccess,
			Providers:     []recovery.Provider{recovery.ProviderProxmoxPBS},
		},
	}
	guestsByKey := map[string]GuestLookup{
		BuildGuestKey(current.Instance, current.Node, current.VMID): current,
	}
	guestsByVMID := map[string][]GuestLookup{
		"100": {current, staleMetadata},
	}

	m.CheckBackups(rollups, guestsByKey, guestsByVMID)

	m.mu.RLock()
	defer m.mu.RUnlock()
	expectedKey := "backup-age-" + sanitizeAlertKey(BuildGuestKey(current.Instance, current.Node, current.VMID))
	alert, exists := testLookupActiveAlert(t, m, expectedKey)
	if !exists {
		var keys []string
		for storageKey, active := range m.activeAlerts {
			keys = append(keys, effectiveAlertID(active, storageKey))
		}
		t.Fatalf("expected alert remapped to current guest %q, found %v", expectedKey, keys)
	}
	if alert.Instance != current.Instance || alert.Node != current.Node {
		t.Fatalf("alert location = %q/%q, want current guest %q/%q", alert.Instance, alert.Node, current.Instance, current.Node)
	}
	if alert.ResourceName != current.Name+" backup" {
		t.Fatalf("alert resource name = %q, want %q", alert.ResourceName, current.Name+" backup")
	}
}

// TestCheckBackupsVMIDCollisionNonMatchingNamespace verifies that when multiple guests
// share a VMID and the PBS backup namespace matches none of them, the alert uses the
// generic PBS key rather than falsely attributing to a specific guest.
func TestCheckBackupsVMIDCollisionNonMatchingNamespace(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	m.mu.Lock()
	m.config.Enabled = true
	m.config.BackupDefaults = BackupAlertConfig{
		Enabled:      true,
		WarningDays:  3,
		CriticalDays: 5,
	}
	m.mu.Unlock()

	now := time.Now()

	guestsByKey := map[string]GuestLookup{
		"pve1-node1-100": {
			ResourceID: "qemu/100",
			Name:       "vm-pve1",
			Instance:   "pve1",
			Node:       "node1",
			Type:       "qemu",
			VMID:       100,
		},
		"pve2-node2-100": {
			ResourceID: "qemu/100",
			Name:       "vm-pve2",
			Instance:   "pve2",
			Node:       "node2",
			Type:       "qemu",
			VMID:       100,
		},
	}

	guestsByVMID := map[string][]GuestLookup{
		"100": {
			guestsByKey["pve1-node1-100"],
			guestsByKey["pve2-node2-100"],
		},
	}

	// PBS backup with namespace "staging" — matches neither pve1 nor pve2
	rollups := []recovery.ProtectionRollup{
		{
			RollupID: "ext:pbs-staging-100",
			SubjectRef: &recovery.ExternalRef{
				Type:      "proxmox-vm",
				Namespace: "staging",
				Name:      "100",
				ID:        "100",
			},
			LastSuccessAt: ptrTime(now.Add(-6 * 24 * time.Hour)),
			LastOutcome:   recovery.OutcomeSuccess,
			Providers:     []recovery.Provider{recovery.ProviderProxmoxPBS},
		},
	}

	m.CheckBackups(rollups, guestsByKey, guestsByVMID)

	m.mu.RLock()
	defer m.mu.RUnlock()

	// Should NOT have a guest-specific alert key
	for storageKey, alert := range m.activeAlerts {
		key := effectiveAlertID(alert, storageKey)
		if key == "backup-age-pve1-node1-100" || key == "backup-age-pve2-node2-100" {
			t.Errorf("should not attribute ambiguous backup to a specific guest, but found key %q", key)
		}
	}

	found := false
	alert, exists := testLookupActiveAlert(t, m, buildCanonicalStateID("backup-subject:ext-pbs-staging-100", "backup-subject:ext-pbs-staging-100-backup-age"))
	if exists {
		found = true
		if alert.Metadata == nil || alert.Metadata["rollupId"] != "ext:pbs-staging-100" {
			t.Fatalf("expected rollupId metadata ext:pbs-staging-100, got %#v", alert.Metadata)
		}
	}
	if !found {
		t.Fatalf("expected a backup-age alert for the orphaned PBS rollup")
	}
}

func TestCheckBackupsDisambiguatesClusterEntrypointByNodeNamespace(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	m.mu.Lock()
	m.config.Enabled = true
	m.config.BackupDefaults = BackupAlertConfig{
		Enabled:      true,
		WarningDays:  3,
		CriticalDays: 5,
	}
	m.mu.Unlock()

	now := time.Now()

	guestsByKey := map[string]GuestLookup{
		"delly-delly-112": {
			ResourceID: "lxc/112",
			Name:       "old-debian-go",
			Instance:   "delly",
			Node:       "delly",
			Type:       "lxc",
			VMID:       112,
		},
		"delly-minipc-112": {
			ResourceID: "lxc/112",
			Name:       "debian-go",
			Instance:   "delly",
			Node:       "minipc",
			Type:       "lxc",
			VMID:       112,
		},
	}
	guestsByVMID := map[string][]GuestLookup{
		"112": {
			guestsByKey["delly-delly-112"],
			guestsByKey["delly-minipc-112"],
		},
	}

	rollups := []recovery.ProtectionRollup{
		{
			RollupID: "ext:pbs-minipc-112",
			SubjectRef: &recovery.ExternalRef{
				Type:      "proxmox-lxc",
				Namespace: "minipc",
				Name:      "debian-go",
				ID:        "112",
			},
			LastSuccessAt: ptrTime(now.Add(-6 * 24 * time.Hour)),
			LastOutcome:   recovery.OutcomeSuccess,
			Providers:     []recovery.Provider{recovery.ProviderProxmoxPBS},
		},
	}

	m.CheckBackups(rollups, guestsByKey, guestsByVMID)

	m.mu.RLock()
	defer m.mu.RUnlock()

	alert, exists := testLookupActiveAlert(t, m, "backup-age-delly-minipc-112")
	if !exists {
		var keys []string
		for storageKey, active := range m.activeAlerts {
			keys = append(keys, effectiveAlertID(active, storageKey))
		}
		t.Fatalf("expected minipc backup alert; found keys: %v", keys)
	}
	if alert.ResourceName != "debian-go backup" {
		t.Errorf("ResourceName = %q, want %q", alert.ResourceName, "debian-go backup")
	}
	if alert.Instance != "delly" {
		t.Errorf("Instance = %q, want %q", alert.Instance, "delly")
	}
	if alert.Node != "minipc" {
		t.Errorf("Node = %q, want %q", alert.Node, "minipc")
	}
}

// TestCheckBackupsVMIDCollisionNoNamespace verifies that when multiple guests
// share a VMID and the PBS backup has no namespace, the alert uses the generic PBS key.
func TestCheckBackupsVMIDCollisionNoNamespace(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	m.mu.Lock()
	m.config.Enabled = true
	m.config.BackupDefaults = BackupAlertConfig{
		Enabled:      true,
		WarningDays:  3,
		CriticalDays: 5,
	}
	m.mu.Unlock()

	now := time.Now()

	guestsByKey := map[string]GuestLookup{
		"pve1-node1-100": {
			ResourceID: "qemu/100",
			Name:       "vm-pve1",
			Instance:   "pve1",
			Node:       "node1",
			Type:       "qemu",
			VMID:       100,
		},
		"pve2-node2-100": {
			ResourceID: "qemu/100",
			Name:       "vm-pve2",
			Instance:   "pve2",
			Node:       "node2",
			Type:       "qemu",
			VMID:       100,
		},
	}

	guestsByVMID := map[string][]GuestLookup{
		"100": {
			guestsByKey["pve1-node1-100"],
			guestsByKey["pve2-node2-100"],
		},
	}

	// PBS backup with NO namespace
	rollups := []recovery.ProtectionRollup{
		{
			RollupID: "ext:pbs-nons-100",
			SubjectRef: &recovery.ExternalRef{
				Type: "proxmox-vm",
				Name: "100",
				ID:   "100",
			},
			LastSuccessAt: ptrTime(now.Add(-6 * 24 * time.Hour)),
			LastOutcome:   recovery.OutcomeSuccess,
			Providers:     []recovery.Provider{recovery.ProviderProxmoxPBS},
		},
	}

	m.CheckBackups(rollups, guestsByKey, guestsByVMID)

	m.mu.RLock()
	defer m.mu.RUnlock()

	// Should NOT have a guest-specific alert key
	for storageKey, alert := range m.activeAlerts {
		key := effectiveAlertID(alert, storageKey)
		if key == "backup-age-pve1-node1-100" || key == "backup-age-pve2-node2-100" {
			t.Errorf("should not attribute ambiguous backup to a specific guest, but found key %q", key)
		}
	}

	if !testHasActiveAlert(t, m, buildCanonicalStateID("backup-subject:ext-pbs-nons-100", "backup-subject:ext-pbs-nons-100-backup-age")) {
		var keys []string
		for storageKey, active := range m.activeAlerts {
			keys = append(keys, effectiveAlertID(active, storageKey))
		}
		t.Fatalf("expected canonical rollup-backed alert, found keys: %v", keys)
	}
}

// TestCheckBackupsIssue1639PBSInstanceLabelDoesNotCrossAttribute verifies
// that a PBS connection name that merely suffix-matches one guest's
// instance name does not attribute the backup to that guest. The subject
// ref of an unlinked PBS rollup carries the PBS instance name in Namespace,
// and loose matching let it cross-attribute clusters sharing a VMID.
func TestCheckBackupsIssue1639PBSInstanceLabelDoesNotCrossAttribute(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	m.mu.Lock()
	m.config.Enabled = true
	m.config.BackupDefaults = BackupAlertConfig{
		Enabled:      true,
		WarningDays:  3,
		CriticalDays: 5,
	}
	m.mu.Unlock()

	now := time.Now()

	guestsByKey := map[string]GuestLookup{
		"pve-nat-node2-100": {
			ResourceID: "qemu/100",
			Name:       "webserver-nat",
			Instance:   "pve-nat",
			Node:       "node2",
			Type:       "qemu",
			VMID:       100,
		},
		"pve-main-node1-100": {
			ResourceID: "qemu/100",
			Name:       "webserver-main",
			Instance:   "pve-main",
			Node:       "node1",
			Type:       "qemu",
			VMID:       100,
		},
	}
	guestsByVMID := map[string][]GuestLookup{
		"100": {
			guestsByKey["pve-nat-node2-100"],
			guestsByKey["pve-main-node1-100"],
		},
	}

	// "nat" is the PBS connection name, not a namespace. It suffix-matches
	// "pve-nat" but identifies neither guest; the alert must stay on the
	// generic rollup key instead of guessing.
	rollups := []recovery.ProtectionRollup{
		{
			RollupID: "ext:pbs-nat-100",
			SubjectRef: &recovery.ExternalRef{
				Type:      "proxmox-vm",
				Namespace: "nat",
				Name:      "100",
				ID:        "100",
			},
			LastSuccessAt: ptrTime(now.Add(-6 * 24 * time.Hour)),
			LastOutcome:   recovery.OutcomeSuccess,
			Providers:     []recovery.Provider{recovery.ProviderProxmoxPBS},
		},
	}

	m.CheckBackups(rollups, guestsByKey, guestsByVMID)

	m.mu.RLock()
	defer m.mu.RUnlock()

	if _, exists := testLookupActiveAlert(t, m, "backup-age-pve-nat-node2-100"); exists {
		t.Fatal("PBS connection label cross-attributed the backup to pve-nat")
	}
	var keys []string
	for storageKey, active := range m.activeAlerts {
		keys = append(keys, effectiveAlertID(active, storageKey))
	}
	if len(keys) != 1 || !strings.Contains(keys[0], "ext-pbs-nat-100") {
		t.Fatalf("expected a single generic rollup-keyed alert, found keys: %v", keys)
	}
}

func TestCheckBackupsTypeMismatchDoesNotAttributeToWrongGuest(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	m.mu.Lock()
	m.config.Enabled = true
	m.config.BackupDefaults = BackupAlertConfig{
		Enabled:      true,
		WarningDays:  3,
		CriticalDays: 5,
	}
	m.mu.Unlock()

	now := time.Now()

	// Only an LXC container exists with vmid 101...
	guestsByKey := map[string]GuestLookup{
		"pve1-node1-101": {
			ResourceID: "lxc/101",
			Name:       "ct-101",
			Instance:   "pve1",
			Node:       "node1",
			Type:       "lxc",
			VMID:       101,
		},
	}
	guestsByVMID := map[string][]GuestLookup{
		"101": {guestsByKey["pve1-node1-101"]},
	}

	// ...but the backup is for a VM with the same vmid (no namespace -> VMID path).
	rollups := []recovery.ProtectionRollup{
		{
			RollupID: "ext:pbs-typed-101",
			SubjectRef: &recovery.ExternalRef{
				Type: "proxmox-vm",
				Name: "101",
				ID:   "101",
			},
			LastSuccessAt: ptrTime(now.Add(-30 * 24 * time.Hour)),
			LastOutcome:   recovery.OutcomeSuccess,
			Providers:     []recovery.Provider{recovery.ProviderProxmoxPBS},
		},
	}

	m.CheckBackups(rollups, guestsByKey, guestsByVMID)

	m.mu.RLock()
	defer m.mu.RUnlock()

	// The vm backup must not be attributed to the lxc container.
	for storageKey, alert := range m.activeAlerts {
		key := effectiveAlertID(alert, storageKey)
		if strings.Contains(key, "pve1-node1-101") {
			t.Errorf("vm backup must not be attributed to lxc guest, found key %q", key)
		}
	}

	// It should still surface as the canonical rollup-backed (orphaned) alert.
	if !testHasActiveAlert(t, m, buildCanonicalStateID("backup-subject:ext-pbs-typed-101", "backup-subject:ext-pbs-typed-101-backup-age")) {
		var keys []string
		for storageKey, active := range m.activeAlerts {
			keys = append(keys, effectiveAlertID(active, storageKey))
		}
		t.Fatalf("expected canonical rollup-backed alert, found keys: %v", keys)
	}
}

func TestCheckBackupsHandlesPmgBackups(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	m.mu.Lock()
	m.config.Enabled = true
	m.config.BackupDefaults = BackupAlertConfig{
		Enabled:      true,
		WarningDays:  5,
		CriticalDays: 7,
	}
	m.mu.Unlock()

	now := time.Now()
	rollups := []recovery.ProtectionRollup{
		{
			RollupID: "ext:pmg-mail-gateway",
			SubjectRef: &recovery.ExternalRef{
				Type:      "proxmox-pmg-node",
				Namespace: "mail",
				Name:      "mail-gateway",
				ID:        "mail-gateway",
			},
			LastSuccessAt: ptrTime(now.Add(-8 * 24 * time.Hour)),
			LastOutcome:   recovery.OutcomeSuccess,
			Providers:     []recovery.Provider{recovery.ProviderProxmoxPMG},
		},
	}

	m.CheckBackups(rollups, map[string]GuestLookup{}, map[string][]GuestLookup{})

	m.mu.RLock()
	alert, found := testLookupActiveAlert(t, m, buildCanonicalStateID("backup-subject:ext-pmg-mail-gateway", "backup-subject:ext-pmg-mail-gateway-backup-age"))
	m.mu.RUnlock()
	if !found {
		t.Fatalf("expected PMG backup alert to be created")
	}
	if alert.Level != AlertLevelCritical {
		t.Fatalf("expected PMG backup alert to be critical")
	}
}

// TestCheckBackupsKeepsNonProxmoxSubjectsOffGuests guards guest attribution:
// the subject ID of a Kubernetes or TrueNAS rollup is whatever the reporting
// system chose, so one that looks like a VMID or a guest source ID must not
// pass its fresh success time to a Proxmox guest whose own backup is stale.
func TestCheckBackupsKeepsNonProxmoxSubjectsOffGuests(t *testing.T) {
	t.Parallel()
	now := time.Now()
	key := BuildGuestKey("inst", "node", 100)
	guestsByKey := map[string]GuestLookup{
		key: {
			ResourceID: "qemu/100",
			Name:       "app-server",
			Instance:   "inst",
			Node:       "node",
			Type:       "qemu",
			VMID:       100,
		},
	}
	guestsByVMID := map[string][]GuestLookup{
		"100": {guestsByKey[key]},
	}
	guestRollup := recovery.ProtectionRollup{
		RollupID: "res:vm:proxmox:inst:node:100",
		SubjectRef: &recovery.ExternalRef{
			Type:      "proxmox-vm",
			Namespace: "inst",
			Name:      "app-server",
			ID:        "inst:node:100",
			Class:     "node",
		},
		LastSuccessAt: ptrTime(now.Add(-15 * 24 * time.Hour)),
		LastOutcome:   recovery.OutcomeSuccess,
		Providers:     []recovery.Provider{recovery.ProviderProxmoxPVE},
	}

	cases := []struct {
		name     string
		provider recovery.Provider
		ref      recovery.ExternalRef
	}{
		{"kubernetes cluster id is a vmid", recovery.ProviderKubernetes, recovery.ExternalRef{Type: "k8s-cluster", ID: "100", Name: "k3s"}},
		{"kubernetes cluster id is a guest source id", recovery.ProviderKubernetes, recovery.ExternalRef{Type: "k8s-cluster", ID: "inst:node:100", Name: "k3s"}},
		{"kubernetes cluster name is a vmid", recovery.ProviderKubernetes, recovery.ExternalRef{Type: "k8s-cluster", Name: "100"}},
		{"truenas replication task id is a vmid", recovery.ProviderTrueNAS, recovery.ExternalRef{Type: "truenas-replication-task", ID: "100", Name: "offsite"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestManager(t)
			m.ClearActiveAlerts()

			m.mu.Lock()
			m.config.Enabled = true
			m.config.BackupDefaults = BackupAlertConfig{
				Enabled:      true,
				WarningDays:  7,
				CriticalDays: 14,
			}
			m.mu.Unlock()

			guestAlert := buildCanonicalStateID("inst:node:100", "inst:node:100-backup-age")
			m.CheckBackups([]recovery.ProtectionRollup{guestRollup}, guestsByKey, guestsByVMID)
			if !testHasActiveAlert(t, m, guestAlert) {
				t.Fatalf("expected backup age alert for the guest's stale backup")
			}

			ref := tc.ref
			other := recovery.ProtectionRollup{
				RollupID:      "ext:other-provider",
				SubjectRef:    &ref,
				LastSuccessAt: ptrTime(now.Add(-time.Minute)),
				LastOutcome:   recovery.OutcomeSuccess,
				Providers:     []recovery.Provider{tc.provider},
			}
			m.CheckBackups([]recovery.ProtectionRollup{guestRollup, other}, guestsByKey, guestsByVMID)
			if !testHasActiveAlert(t, m, guestAlert) {
				t.Fatalf("fresh %s rollup cleared the guest's backup age alert", tc.provider)
			}

			// The other provider's subject keeps its own rollup-backed alert.
			other.LastSuccessAt = ptrTime(now.Add(-15 * 24 * time.Hour))
			m.CheckBackups([]recovery.ProtectionRollup{guestRollup, other}, guestsByKey, guestsByVMID)
			if !testHasActiveAlert(t, m, guestAlert) {
				t.Fatalf("stale %s rollup replaced the guest's backup age alert", tc.provider)
			}
			if !testHasActiveAlert(t, m, buildCanonicalStateID("backup-subject:ext-other-provider", "backup-subject:ext-other-provider-backup-age")) {
				t.Fatalf("expected %s rollup to keep its own backup age alert", tc.provider)
			}
		})
	}
}

// TestCheckBackupsIgnoresPBSHostBackupSubject covers #2136: a PBS host config
// backup (backup-type "host") is keyed by the node name, not a VMID, and must
// not raise a guest backup-age alert. The node name subject ("nas backup")
// otherwise looks like a stale guest and notifies forever even though the
// node's guests are backed up.
func TestCheckBackupsIgnoresPBSHostBackupSubject(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	m.mu.Lock()
	m.config.Enabled = true
	m.config.BackupDefaults = BackupAlertConfig{
		Enabled:      true,
		WarningDays:  7,
		CriticalDays: 14,
	}
	m.mu.Unlock()

	now := time.Now()
	rollups := []recovery.ProtectionRollup{
		{
			RollupID: "ext:pbs-host-nas",
			SubjectRef: &recovery.ExternalRef{
				Type:      "proxmox-guest",
				Namespace: "pbs",
				Name:      "nas",
				ID:        "nas",
			},
			LastSuccessAt: ptrTime(now.Add(-43.5 * 24 * time.Hour)),
			LastOutcome:   recovery.OutcomeSuccess,
			Providers:     []recovery.Provider{recovery.ProviderProxmoxPBS},
		},
	}

	m.CheckBackups(rollups, map[string]GuestLookup{}, map[string][]GuestLookup{})

	m.mu.RLock()
	defer m.mu.RUnlock()
	for storageKey, alert := range m.activeAlerts {
		if alert != nil && alert.Type == "backup-age" {
			t.Fatalf("expected PBS host config backup to be excluded from guest backup-age alerts, found %s", effectiveAlertID(alert, storageKey))
		}
	}
}

// TestCheckBackupsStillAlertsOnOrphanedGuestPBSBackup is the companion guard:
// a genuinely orphaned PBS guest backup (numeric VMID, no live guest) must keep
// alerting, so the host-backup exclusion above does not silence real staleness.
func TestCheckBackupsStillAlertsOnOrphanedGuestPBSBackup(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	m.mu.Lock()
	m.config.Enabled = true
	m.config.BackupDefaults = BackupAlertConfig{
		Enabled:      true,
		WarningDays:  7,
		CriticalDays: 14,
	}
	m.mu.Unlock()

	now := time.Now()
	rollups := []recovery.ProtectionRollup{
		{
			RollupID: "ext:pbs-orphan-102",
			SubjectRef: &recovery.ExternalRef{
				Type:      "proxmox-vm",
				Namespace: "pbs",
				Name:      "102",
				ID:        "102",
			},
			LastSuccessAt: ptrTime(now.Add(-43.5 * 24 * time.Hour)),
			LastOutcome:   recovery.OutcomeSuccess,
			Providers:     []recovery.Provider{recovery.ProviderProxmoxPBS},
		},
	}

	m.CheckBackups(rollups, map[string]GuestLookup{}, map[string][]GuestLookup{})

	m.mu.RLock()
	defer m.mu.RUnlock()
	if !testHasActiveAlert(t, m, buildCanonicalStateID("backup-subject:ext-pbs-orphan-102", "backup-subject:ext-pbs-orphan-102-backup-age")) {
		var keys []string
		for storageKey, active := range m.activeAlerts {
			keys = append(keys, effectiveAlertID(active, storageKey))
		}
		t.Fatalf("expected orphaned PBS guest backup alert, found keys: %v", keys)
	}
}

func TestCheckBackupsSkipsOrphanedWhenDisabled(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	alertOrphaned := true
	m.mu.Lock()
	m.config.Enabled = true
	m.config.BackupDefaults = BackupAlertConfig{
		Enabled:       true,
		WarningDays:   3,
		CriticalDays:  5,
		AlertOrphaned: &alertOrphaned,
		IgnoreVMIDs:   []string{},
	}
	m.mu.Unlock()

	now := time.Now()
	rollups := []recovery.ProtectionRollup{
		{
			RollupID: "res:vm:proxmox:inst:node:200",
			SubjectRef: &recovery.ExternalRef{
				Type:      "proxmox-vm",
				Namespace: "inst",
				Name:      "200",
				ID:        "inst:node:200",
				Class:     "node",
			},
			LastSuccessAt: ptrTime(now.Add(-6 * 24 * time.Hour)),
			LastOutcome:   recovery.OutcomeSuccess,
			Providers:     []recovery.Provider{recovery.ProviderProxmoxPVE},
		},
	}

	m.CheckBackups(rollups, map[string]GuestLookup{}, map[string][]GuestLookup{})

	m.mu.RLock()
	var activeOrphan bool
	for _, alert := range m.activeAlerts {
		if alert != nil && alert.Type == "backup-age" && metadataBoolValue(alert.Metadata, "orphaned") {
			activeOrphan = true
		}
	}
	m.mu.RUnlock()
	if !activeOrphan {
		t.Fatal("expected an orphaned backup-age alert before disabling orphaned alerts")
	}

	disabled := false
	m.mu.Lock()
	m.config.BackupDefaults.AlertOrphaned = &disabled
	m.mu.Unlock()
	m.CheckBackups(rollups, map[string]GuestLookup{}, map[string][]GuestLookup{})

	m.mu.RLock()
	defer m.mu.RUnlock()
	for storageKey, alert := range m.activeAlerts {
		if alert != nil && alert.Type == "backup-age" {
			t.Fatalf("expected orphaned backup alert to clear after disabling it, found %s", effectiveAlertID(alert, storageKey))
		}
	}
}

func TestCheckBackupsSkipsPVEOrphanUntilInventoryReady(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	alertOrphaned := true
	m.mu.Lock()
	m.config.Enabled = true
	m.config.BackupDefaults = BackupAlertConfig{
		Enabled:       true,
		WarningDays:   3,
		CriticalDays:  5,
		AlertOrphaned: &alertOrphaned,
	}
	m.mu.Unlock()

	now := time.Now()
	rollups := []recovery.ProtectionRollup{
		{
			RollupID: "res:vm:proxmox:inst:node:700",
			SubjectRef: &recovery.ExternalRef{
				Type:      "proxmox-vm",
				Namespace: "inst",
				Name:      "700",
				ID:        "inst:node:700",
				Class:     "node",
			},
			LastSuccessAt: ptrTime(now.Add(-6 * 24 * time.Hour)),
			LastOutcome:   recovery.OutcomeSuccess,
			Providers:     []recovery.Provider{recovery.ProviderProxmoxPVE},
		},
	}

	m.CheckBackupsWithInventory(rollups, map[string]GuestLookup{}, map[string][]GuestLookup{}, &BackupInventoryScope{
		PVEOrphanInventoryReady: map[string]map[string]bool{},
	})

	m.mu.RLock()
	defer m.mu.RUnlock()
	for storageKey, alert := range m.activeAlerts {
		if strings.HasPrefix(effectiveAlertID(alert, storageKey), "backup-age-") {
			t.Fatalf("expected no PVE orphan alert before inventory readiness, found %s", effectiveAlertID(alert, storageKey))
		}
	}
}

func TestCheckBackupsSkipsGuestsOfIgnoredNodes(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()
	m.mu.Lock()
	m.config.Enabled = true
	m.config.BackupDefaults = BackupAlertConfig{Enabled: true, WarningDays: 3, CriticalDays: 5}
	m.mu.Unlock()

	rollup := func(id, vmid string, provider recovery.Provider) recovery.ProtectionRollup {
		return recovery.ProtectionRollup{
			RollupID:      id,
			SubjectRef:    &recovery.ExternalRef{Type: "proxmox-vm", Name: vmid, ID: vmid},
			LastSuccessAt: ptrTime(time.Now().Add(-6 * 24 * time.Hour)),
			LastOutcome:   recovery.OutcomeSuccess,
			Providers:     []recovery.Provider{provider},
		}
	}
	rollups := []recovery.ProtectionRollup{
		rollup("pbs-ignored", "102", recovery.ProviderProxmoxPBS),
		rollup("pbs-removed", "999", recovery.ProviderProxmoxPBS),
	}
	m.CheckBackupsWithInventory(rollups, nil, nil, &BackupInventoryScope{
		IgnoredPVEGuest: func(_, _, guestType string, vmid int) bool { return guestType == "qemu" && vmid == 102 },
	})
	active := m.GetActiveAlerts()
	if len(active) != 1 || !strings.Contains(active[0].ID, "pbs-removed") {
		t.Fatalf("alerts = %+v, want only the removed guest's", active)
	}
}

func TestCheckBackupsCreatesPVEOrphanWhenInventoryReady(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	alertOrphaned := true
	m.mu.Lock()
	m.config.Enabled = true
	m.config.BackupDefaults = BackupAlertConfig{
		Enabled:       true,
		WarningDays:   3,
		CriticalDays:  5,
		AlertOrphaned: &alertOrphaned,
	}
	m.mu.Unlock()

	now := time.Now()
	rollups := []recovery.ProtectionRollup{
		{
			RollupID: "res:vm:proxmox:inst:node:701",
			SubjectRef: &recovery.ExternalRef{
				Type:      "proxmox-vm",
				Namespace: "inst",
				Name:      "701",
				ID:        "inst:node:701",
				Class:     "node",
			},
			LastSuccessAt: ptrTime(now.Add(-6 * 24 * time.Hour)),
			LastOutcome:   recovery.OutcomeSuccess,
			Providers:     []recovery.Provider{recovery.ProviderProxmoxPVE},
		},
	}

	m.CheckBackupsWithInventory(rollups, map[string]GuestLookup{}, map[string][]GuestLookup{}, &BackupInventoryScope{
		PVEOrphanInventoryReady: map[string]map[string]bool{
			"inst": {"qemu": true},
		},
	})

	m.mu.RLock()
	defer m.mu.RUnlock()
	if !testHasActiveAlert(t, m, buildCanonicalStateID("inst:node:701", "inst:node:701-backup-age")) {
		t.Fatalf("expected PVE orphan backup alert after qemu inventory is ready")
	}
}

func TestCheckBackupsSkipsKnownPVETemplateBackupSubject(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	alertOrphaned := true
	m.mu.Lock()
	m.config.Enabled = true
	m.config.BackupDefaults = BackupAlertConfig{
		Enabled:       true,
		WarningDays:   3,
		CriticalDays:  5,
		AlertOrphaned: &alertOrphaned,
	}
	m.mu.Unlock()

	now := time.Now()
	rollups := []recovery.ProtectionRollup{
		{
			RollupID: "res:vm:proxmox:inst:node:702",
			SubjectRef: &recovery.ExternalRef{
				Type:      "proxmox-vm",
				Namespace: "inst",
				Name:      "template-702",
				ID:        "inst:node:702",
				Class:     "node",
			},
			LastSuccessAt: ptrTime(now.Add(-6 * 24 * time.Hour)),
			LastOutcome:   recovery.OutcomeSuccess,
			Providers:     []recovery.Provider{recovery.ProviderProxmoxPVE},
		},
	}

	templateKey := BuildBackupPVETemplateSubjectKey("inst", "qemu", "node", 702)
	m.CheckBackupsWithInventory(rollups, map[string]GuestLookup{}, map[string][]GuestLookup{}, &BackupInventoryScope{
		PVEOrphanInventoryReady: map[string]map[string]bool{
			"inst": {"qemu": true},
		},
		PVETemplateSubjects: map[string]struct{}{
			templateKey: {},
		},
	})

	m.mu.RLock()
	defer m.mu.RUnlock()
	for storageKey, alert := range m.activeAlerts {
		if strings.HasPrefix(effectiveAlertID(alert, storageKey), "backup-age-") {
			t.Fatalf("expected known template backup subject to be skipped, found %s", effectiveAlertID(alert, storageKey))
		}
	}
}

func TestCheckBackupsIgnoresVMIDs(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	alertOrphaned := true
	m.mu.Lock()
	m.config.Enabled = true
	m.config.BackupDefaults = BackupAlertConfig{
		Enabled:       true,
		WarningDays:   1,
		CriticalDays:  2,
		AlertOrphaned: &alertOrphaned,
		IgnoreVMIDs:   []string{"10*"},
	}
	m.mu.Unlock()

	now := time.Now()
	rollups := []recovery.ProtectionRollup{
		{
			RollupID: "res:vm:proxmox:inst:node:101",
			SubjectRef: &recovery.ExternalRef{
				Type:      "proxmox-vm",
				Namespace: "inst",
				Name:      "ignored-vm",
				ID:        "inst:node:101",
				Class:     "node",
			},
			LastSuccessAt: ptrTime(now.Add(-3 * 24 * time.Hour)),
			LastOutcome:   recovery.OutcomeSuccess,
			Providers:     []recovery.Provider{recovery.ProviderProxmoxPVE},
		},
		{
			RollupID: "res:vm:proxmox:inst:node:200",
			SubjectRef: &recovery.ExternalRef{
				Type:      "proxmox-vm",
				Namespace: "inst",
				Name:      "allowed-vm",
				ID:        "inst:node:200",
				Class:     "node",
			},
			LastSuccessAt: ptrTime(now.Add(-3 * 24 * time.Hour)),
			LastOutcome:   recovery.OutcomeSuccess,
			Providers:     []recovery.Provider{recovery.ProviderProxmoxPVE},
		},
	}

	keyIgnored := BuildGuestKey("inst", "node", 101)
	keyAllowed := BuildGuestKey("inst", "node", 200)
	guestsByKey := map[string]GuestLookup{
		keyIgnored: {Name: "ignored-vm", Instance: "inst", Node: "node", Type: "qemu", VMID: 101},
		keyAllowed: {Name: "allowed-vm", Instance: "inst", Node: "node", Type: "qemu", VMID: 200},
	}
	guestsByVMID := map[string][]GuestLookup{
		"101": {guestsByKey[keyIgnored]},
		"200": {guestsByKey[keyAllowed]},
	}

	m.CheckBackups(rollups, guestsByKey, guestsByVMID)

	m.mu.RLock()
	_, ignoredExists := testLookupActiveAlert(t, m, "backup-age-"+sanitizeAlertKey(keyIgnored))
	_, allowedExists := testLookupActiveAlert(t, m, "backup-age-"+sanitizeAlertKey(keyAllowed))
	m.mu.RUnlock()

	if ignoredExists {
		t.Fatalf("expected backup alert for ignored VMID to be suppressed")
	}
	if !allowedExists {
		t.Fatalf("expected backup alert for non-ignored VMID")
	}
}

// Host and guest evaluation used to fill in the Clear of a disk override's
// threshold after dropping m.mu, writing through the live config's pointer
// while GetConfig cloned it under the read lock, and Docker evaluation read
// m.config.DockerDefaults with no lock while UpdateConfig replaced m.config.
// Evaluation now copies what it needs under m.mu. Run with -race.
func TestAlertEvaluationLeavesTheLiveConfigToTheLock(t *testing.T) {
	originalLogLevel := zerolog.GlobalLevel()
	zerolog.SetGlobalLevel(zerolog.Disabled)
	t.Cleanup(func() {
		zerolog.SetGlobalLevel(originalLogLevel)
	})

	m := newTestManager(t)

	host := models.Host{
		ID:       "eval-lock",
		Hostname: "eval-lock",
		Status:   "online",
		Disks:    []models.Disk{{Mountpoint: "/", Device: "/dev/sda1", Usage: 50, Total: 100, Used: 50, Free: 50}},
	}
	hostDiskOverrideID, _ := hostDiskResourceID(host, host.Disks[0])
	vm := models.VM{
		ID:       BuildGuestKey("pve1", "node1", 101),
		VMID:     101,
		Name:     "eval-lock",
		Node:     "node1",
		Instance: "pve1",
		Status:   "running",
		Disks:    []models.Disk{{Mountpoint: "/boot", Device: "/dev/vda1", Usage: 50, Total: 100, Used: 50, Free: 50}},
	}
	guestDiskOverrideID := "guest-disk:guest:pve1:101/disk:boot-dev-vda1"
	dockerHost := models.DockerHost{
		ID:          "eval-lock-docker",
		Hostname:    "eval-lock-docker",
		DisplayName: "eval-lock-docker",
		Containers: []models.DockerContainer{{
			ID:            "abcdef123456",
			Name:          "web",
			State:         "running",
			CPUPercent:    10,
			MemoryPercent: 10,
			MemoryUsage:   100 << 20,
			MemoryLimit:   1 << 30,
		}},
	}

	// A disk override saved with only a trigger leaves Clear for evaluation
	// to default.
	withTriggerOnlyDiskOverrides := func(cfg AlertConfig) AlertConfig {
		cfg.Enabled = true
		cfg.ActivationState = ActivationActive
		cfg.Overrides = map[string]ThresholdConfig{
			hostDiskOverrideID:  {Disk: &HysteresisThreshold{Trigger: 90}},
			guestDiskOverrideID: {Disk: &HysteresisThreshold{Trigger: 90}},
		}
		return cfg
	}
	m.UpdateConfig(withTriggerOnlyDiskOverrides(m.GetConfig()))

	m.CheckHost(host)
	m.CheckGuest(vm, "pve1")
	live := m.GetConfig()
	for _, id := range []string{hostDiskOverrideID, guestDiskOverrideID} {
		if got := live.Overrides[id].Disk.Clear; got != 0 {
			t.Fatalf("evaluating %s wrote clear %v into the live override", id, got)
		}
	}

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			// Resetting the overrides gives evaluation a Clear to fill again.
			m.UpdateConfig(withTriggerOnlyDiskOverrides(m.GetConfig()))
			m.UpdateConfig(m.GetConfig())
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			_ = m.GetConfig()
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			m.CheckHost(host)
			m.CheckGuest(vm, "pve1")
			m.CheckDockerHost(dockerHost)
		}
	}()
	wg.Wait()
}

func TestCheckDockerHostIgnoresContainersByPrefix(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	m.mu.Lock()
	m.config.DockerIgnoredContainerPrefixes = []string{"runner-"}
	m.mu.Unlock()

	container := models.DockerContainer{
		ID:     "1234567890ab",
		Name:   "runner-auto-1",
		State:  "exited",
		Status: "Exited (0) 3 seconds ago",
	}

	host := models.DockerHost{
		ID:          "host-ephemeral",
		Hostname:    "ci-host",
		DisplayName: "CI Host",
		Containers:  []models.DockerContainer{container},
	}

	resourceID := DockerContainerResourceID(host.ID, container.ID, "")
	alertID := fmt.Sprintf("docker-container-state-%s", resourceID)

	// Run twice to satisfy the confirmation threshold when not ignored
	m.CheckDockerHost(host)
	m.CheckDockerHost(host)

	if testHasActiveAlert(t, m, alertID) {
		t.Fatalf("expected no state alert for ignored container")
	}
	if testCoreHasIncident(m, resourceID, canonicalDiscreteStateSpecID(resourceID, "runtime-state")) {
		t.Fatalf("expected no state confirmation tracking for ignored container")
	}
}

func TestCheckDockerHostContainerCPUUsesCapacityNormalizedPercent(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.DockerDefaults.CPU = HysteresisThreshold{Trigger: 80, Clear: 70}
	m.UpdateConfig(cfg)
	m.mu.Lock()
	m.config.TimeThresholds = map[string]int{}
	m.config.MetricTimeThresholds = nil
	m.mu.Unlock()

	host := models.DockerHost{
		ID:          "docker-host",
		Hostname:    "docker-host",
		DisplayName: "Docker Host",
		CPUs:        4,
		Containers: []models.DockerContainer{{
			ID:         "container-1",
			Name:       "transcoder",
			State:      "running",
			Status:     "running",
			CPUPercent: 240,
		}},
	}
	alertID := canonicalMetricStateID(DockerContainerResourceID(host.ID, "container-1", ""), "cpu")

	m.CheckDockerHost(host)
	m.mu.RLock()
	_, exists := testLookupActiveAlert(t, m, alertID)
	m.mu.RUnlock()
	if exists {
		t.Fatal("240% raw Docker CPU on a 4-core host should be 60% capacity and stay below the 80% threshold")
	}

	host.Containers[0].CPUPercent = 360
	m.CheckDockerHost(host)
	m.mu.RLock()
	alert, exists := testLookupActiveAlert(t, m, alertID)
	m.mu.RUnlock()
	if !exists {
		t.Fatal("360% raw Docker CPU on a 4-core host should be 90% capacity and trigger the 80% threshold")
	}
	if alert.Value != 90 {
		t.Fatalf("alert value = %v, want normalized capacity percent 90", alert.Value)
	}
	if got := alert.Metadata["cpuRawPercent"]; got != float64(360) {
		t.Fatalf("alert raw CPU metadata = %#v, want 360", got)
	}
	if got := alert.Metadata["cpuCapacityCores"]; got != 4 {
		t.Fatalf("alert CPU capacity cores metadata = %#v, want 4", got)
	}
}

func TestDockerServiceReplicaAlerts(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	m.mu.RLock()
	cfg := m.config
	m.mu.RUnlock()
	cfg.Enabled = true
	m.UpdateConfig(cfg)

	host := models.DockerHost{
		ID:          "host-1",
		DisplayName: "Prod Swarm",
		Hostname:    "swarm-prod",
		Services: []models.DockerService{
			{
				ID:           "svc-1",
				Name:         "web",
				DesiredTasks: 4,
				RunningTasks: 2,
				Mode:         "replicated",
			},
		},
	}

	m.CheckDockerHost(host)

	resourceID := DockerServiceResourceID(host.ID, "svc-1", "web")
	alertID := fmt.Sprintf("docker-service-health-%s", resourceID)
	alert, exists := testLookupActiveAlert(t, m, alertID)
	if !exists {
		t.Fatalf("expected service alert %s to be raised", alertID)
	}
	if alert.Level != AlertLevelCritical {
		t.Fatalf("expected critical severity, got %s", alert.Level)
	}
	if missing, ok := alert.Metadata["missingTasks"].(int); !ok || missing != 2 {
		t.Fatalf("expected missingTasks metadata to be 2, got %v", alert.Metadata["missingTasks"])
	}
	// The message names the service for notifications; the summary is the
	// condition alone for rows whose Resource cell already names it.
	if want := "Docker service 'web' is running 2 of 4 desired tasks"; alert.Message != want {
		t.Fatalf("message = %q, want %q", alert.Message, want)
	}
	if want := "Running 2 of 4 desired tasks"; alert.Summary != want {
		t.Fatalf("summary = %q, want %q", alert.Summary, want)
	}

	// Resolve by restoring replicas
	host.Services[0].RunningTasks = 4
	m.CheckDockerHost(host)

	if testHasActiveAlert(t, m, alertID) {
		t.Fatalf("expected service alert %s to be cleared when replicas restored", alertID)
	}
	// The resolved read model carries the summary to the history table.
	foundResolved := false
	for _, resolved := range m.GetRecentlyResolved() {
		if resolved.Alert.ResourceID != resourceID {
			continue
		}
		foundResolved = true
		if want := "Running 2 of 4 desired tasks"; resolved.Alert.Summary != want {
			t.Fatalf("resolved summary = %q, want %q", resolved.Alert.Summary, want)
		}
	}
	if !foundResolved {
		t.Fatalf("expected service alert %s in recently resolved", alertID)
	}
}

func TestDockerServiceAlertDoesNotRenotifyWhenUnchanged(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	cfg.Schedule.MaxAlertsHour = 100
	m.UpdateConfig(cfg)

	dispatched := make(chan string, 4)
	m.SetAlertCallback(func(alert *Alert) {
		dispatched <- alert.ID
	})

	host := models.DockerHost{
		ID:          "host-1",
		DisplayName: "Prod Swarm",
		Hostname:    "swarm-prod",
		Services: []models.DockerService{
			{
				ID:           "svc-1",
				Name:         "web",
				DesiredTasks: 4,
				RunningTasks: 2,
				Mode:         "replicated",
			},
		},
	}

	m.CheckDockerHost(host)

	select {
	case <-dispatched:
	case <-time.After(1 * time.Second):
		t.Fatal("expected initial docker service alert notification")
	}

	// Same degraded state should update LastSeen/value but not re-notify every poll.
	m.CheckDockerHost(host)

	select {
	case id := <-dispatched:
		t.Fatalf("expected no second notification for unchanged service alert, got %s", id)
	case <-time.After(250 * time.Millisecond):
	}
}

func TestDockerServiceAlertPreservesLastNotifiedWhenUnchanged(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	cfg.Schedule.MaxAlertsHour = 100
	m.UpdateConfig(cfg)

	host := models.DockerHost{
		ID:          "host-1",
		DisplayName: "Prod Swarm",
		Hostname:    "swarm-prod",
		Services: []models.DockerService{
			{
				ID:           "svc-1",
				Name:         "web",
				DesiredTasks: 4,
				RunningTasks: 2,
				Mode:         "replicated",
			},
		},
	}

	m.CheckDockerHost(host)

	resourceID := DockerServiceResourceID(host.ID, "svc-1", "web")
	alertID := fmt.Sprintf("docker-service-health-%s", resourceID)
	alert, exists := testLookupActiveAlert(t, m, alertID)
	if !exists {
		t.Fatalf("expected service alert %s to be raised", alertID)
	}

	notifiedAt := time.Now().Add(-2 * time.Minute).UTC()
	m.mu.Lock()
	alert.LastNotified = &notifiedAt
	m.mu.Unlock()

	// Same degraded state should keep LastNotified while refreshing state.
	m.CheckDockerHost(host)

	updated, exists := testLookupActiveAlert(t, m, alertID)
	if !exists {
		t.Fatalf("expected service alert %s to remain active", alertID)
	}
	m.mu.RLock()
	gotNotified := updated.LastNotified
	m.mu.RUnlock()
	if gotNotified == nil {
		t.Fatal("expected LastNotified to be preserved, got nil")
	}
	if !gotNotified.Equal(notifiedAt) {
		t.Fatalf("expected LastNotified %s, got %s", notifiedAt, gotNotified)
	}
}

func TestDockerServiceAlertRenotifiesOnEscalationToCritical(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	cfg.Schedule.MaxAlertsHour = 100
	cfg.DockerDefaults.ServiceWarnGapPct = 10
	cfg.DockerDefaults.ServiceCritGapPct = 50
	m.UpdateConfig(cfg)

	dispatched := make(chan AlertLevel, 4)
	m.SetAlertCallback(func(alert *Alert) {
		dispatched <- alert.Level
	})

	host := models.DockerHost{
		ID:          "host-1",
		DisplayName: "Prod Swarm",
		Hostname:    "swarm-prod",
		Services: []models.DockerService{
			{
				ID:           "svc-1",
				Name:         "web",
				DesiredTasks: 4,
				RunningTasks: 3, // 25% missing -> warning
				Mode:         "replicated",
			},
		},
	}

	m.CheckDockerHost(host)

	select {
	case level := <-dispatched:
		if level != AlertLevelWarning {
			t.Fatalf("expected warning notification first, got %s", level)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("expected initial warning notification")
	}

	// Escalate from warning to critical: should notify again.
	host.Services[0].RunningTasks = 1 // 75% missing -> critical
	m.CheckDockerHost(host)

	select {
	case level := <-dispatched:
		if level != AlertLevelCritical {
			t.Fatalf("expected critical escalation notification, got %s", level)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("expected escalation notification")
	}
}

func TestDockerServiceUpdateStateAlert(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	cfg := m.GetConfig()
	cfg.Enabled = true
	m.UpdateConfig(cfg)

	now := time.Now()
	host := models.DockerHost{
		ID:          "host-update",
		DisplayName: "Swarm",
		Hostname:    "swarm.local",
		Services: []models.DockerService{
			{
				ID:           "svc-update",
				Name:         "api",
				DesiredTasks: 1,
				RunningTasks: 1,
				UpdateStatus: &models.DockerServiceUpdate{
					State:       "rollback_failed",
					Message:     "Rollback failed",
					CompletedAt: &now,
				},
			},
		},
	}

	m.CheckDockerHost(host)

	resourceID := DockerServiceResourceID(host.ID, "svc-update", "api")
	alertID := fmt.Sprintf("docker-service-health-%s", resourceID)
	alert, exists := testLookupActiveAlert(t, m, alertID)
	if !exists {
		t.Fatalf("expected docker service alert %s to be raised", alertID)
	}
	if alert.Level != AlertLevelCritical {
		t.Fatalf("expected critical severity for rollback failure, got %s", alert.Level)
	}
	if state, ok := alert.Metadata["updateState"].(string); !ok || state != "rollback_failed" {
		t.Fatalf("expected updateState metadata to be rollback_failed, got %v", alert.Metadata["updateState"])
	}
	if want := "Rollback failed (Rollback failed)"; alert.Summary != want {
		t.Fatalf("summary = %q, want %q", alert.Summary, want)
	}
}

func TestDockerContainerStateUsesDockerDefaults(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	cfg := m.GetConfig()
	cfg.DockerDefaults.StatePoweredOffSeverity = AlertLevelCritical
	m.UpdateConfig(cfg)

	container := models.DockerContainer{
		ID:     "container-1",
		Name:   "web",
		State:  "exited",
		Status: "Exited (1) seconds ago",
	}
	host := models.DockerHost{
		ID:          "host-1",
		DisplayName: "Docker Host",
		Hostname:    "docker.local",
		Containers:  []models.DockerContainer{container},
	}

	m.CheckDockerHost(host)
	m.CheckDockerHost(host)

	resourceID := DockerContainerResourceID(host.ID, container.ID, "")
	alertID := fmt.Sprintf("docker-container-state-%s", resourceID)
	alert, exists := testLookupActiveAlert(t, m, alertID)
	if !exists {
		t.Fatalf("expected docker container state alert %s to be raised", alertID)
	}
	if alert.Level != AlertLevelCritical {
		t.Fatalf("expected critical severity from docker defaults, got %s", alert.Level)
	}
}

func TestDockerContainerStateRespectsDisableDefault(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	cfg := m.GetConfig()
	cfg.DockerDefaults.StateDisableConnectivity = true
	m.UpdateConfig(cfg)

	container := models.DockerContainer{
		ID:     "container-2",
		Name:   "batch",
		State:  "exited",
		Status: "Exited (0) seconds ago",
	}
	host := models.DockerHost{
		ID:          "host-2",
		DisplayName: "Docker Host",
		Hostname:    "docker.example",
		Containers:  []models.DockerContainer{container},
	}

	m.CheckDockerHost(host)
	m.CheckDockerHost(host)

	resourceID := DockerContainerResourceID(host.ID, container.ID, "")
	alertID := fmt.Sprintf("docker-container-state-%s", resourceID)
	if testHasActiveAlert(t, m, alertID) {
		t.Fatalf("did not expect docker container state alert when defaults disable connectivity")
	}
}

func TestDockerContainerMemoryLimitHysteresis(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	hostID := "host-mem"
	containerID := "container-mem"
	hostHigh := models.DockerHost{
		ID:          hostID,
		DisplayName: "Docker Host",
		Hostname:    "docker.mem",
		Containers: []models.DockerContainer{
			{
				ID:          containerID,
				Name:        "memory-hog",
				State:       "running",
				Status:      "Up 10 minutes",
				MemoryUsage: 96 * 1024 * 1024,
				MemoryLimit: 100 * 1024 * 1024,
			},
		},
	}

	m.CheckDockerHost(hostHigh)

	resourceID := DockerContainerResourceID(hostID, containerID, "")
	alertID := fmt.Sprintf("docker-container-memory-limit-%s", resourceID)
	alert, exists := testLookupActiveAlert(t, m, alertID)
	if !exists {
		t.Fatalf("expected memory limit alert to be raised")
	}
	if got := alert.Metadata["canonicalAlertKind"]; got != "severity-threshold" {
		t.Fatalf("canonicalAlertKind = %v, want severity-threshold", got)
	}
	if got := alert.Metadata["canonicalSpecID"]; got != resourceID+"-memory-limit" {
		t.Fatalf("canonicalSpecID = %v, want %s", got, resourceID+"-memory-limit")
	}

	hostLow := models.DockerHost{
		ID:          hostID,
		DisplayName: "Docker Host",
		Hostname:    "docker.mem",
		Containers: []models.DockerContainer{
			{
				ID:          containerID,
				Name:        "memory-hog",
				State:       "running",
				Status:      "Up 12 minutes",
				MemoryUsage: 80 * 1024 * 1024,
				MemoryLimit: 100 * 1024 * 1024,
			},
		},
	}

	m.CheckDockerHost(hostLow)

	if testHasActiveAlert(t, m, alertID) {
		t.Fatalf("expected memory limit alert to clear after usage dropped below hysteresis threshold")
	}
}

func TestDockerContainerDiskUsageAlert(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	cfg := m.GetConfig()
	cfg.Enabled = true
	if cfg.TimeThresholds == nil {
		cfg.TimeThresholds = make(map[string]int)
	}
	cfg.TimeThresholds["docker"] = 0
	cfg.TimeThresholds["guest"] = 0
	cfg.DockerDefaults.Disk = HysteresisThreshold{Trigger: 75, Clear: 65}
	m.UpdateConfig(cfg)

	const gib = 1024 * 1024 * 1024

	host := models.DockerHost{
		ID:          "host-disk",
		DisplayName: "Docker Host",
		Hostname:    "docker.disk",
		Containers: []models.DockerContainer{
			{
				ID:                  "container-disk",
				Name:                "disk-hog",
				State:               "running",
				Status:              "Up 5 minutes",
				WritableLayerBytes:  int64(8 * gib),
				RootFilesystemBytes: int64(10 * gib),
			},
		},
	}

	m.CheckDockerHost(host)

	resourceID := DockerContainerResourceID(host.ID, host.Containers[0].ID, "")
	alertID := canonicalMetricStateID(resourceID, "disk")
	alert, exists := testLookupActiveAlert(t, m, alertID)
	if !exists {
		t.Fatalf("expected docker container disk alert %s to be raised", alertID)
	}
	if alert.Level != AlertLevelWarning {
		t.Fatalf("expected warning severity for disk usage alert, got %s", alert.Level)
	}
	if alert.Metadata == nil {
		t.Fatalf("expected disk alert metadata to be populated")
	}
	if percent, ok := alert.Metadata["diskPercent"].(float64); !ok || percent < 79.5 || percent > 80.5 {
		t.Fatalf("expected diskPercent metadata to be ~80%%, got %v", alert.Metadata["diskPercent"])
	}
	if used, ok := alert.Metadata["writableLayerBytes"].(int64); !ok || used != int64(8*gib) {
		t.Fatalf("expected writableLayerBytes metadata to be %d, got %v", int64(8*gib), alert.Metadata["writableLayerBytes"])
	}
	if got := alert.Metadata["canonicalAlertKind"]; got != string(alertspecs.AlertSpecKindMetricThreshold) {
		t.Fatalf("canonicalAlertKind = %v, want %s", got, alertspecs.AlertSpecKindMetricThreshold)
	}
	if got := alert.Metadata["canonicalSpecID"]; got != canonicalMetricSpecID(resourceID, "disk") {
		t.Fatalf("canonicalSpecID = %v, want %s", got, canonicalMetricSpecID(resourceID, "disk"))
	}

	// Drop usage below the clear threshold and ensure the alert resolves.
	host.Containers[0].WritableLayerBytes = int64(4 * gib)
	m.CheckDockerHost(host)

	if testHasActiveAlert(t, m, alertID) {
		t.Fatalf("expected docker container disk alert %s to clear after usage dropped", alertID)
	}
}

func TestUpdateConfigClampsDockerServiceCriticalGap(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	m := newTestManager(t)

	cfg := AlertConfig{
		Enabled:        true,
		GuestDefaults:  ThresholdConfig{},
		NodeDefaults:   ThresholdConfig{},
		AgentDefaults:  ThresholdConfig{},
		StorageDefault: HysteresisThreshold{},
		DockerDefaults: DockerThresholdConfig{
			ServiceWarnGapPct: 35,
			ServiceCritGapPct: 20,
		},
		PMGDefaults:      PMGThresholdConfig{},
		SnapshotDefaults: SnapshotAlertConfig{},
		BackupDefaults:   BackupAlertConfig{},
		Overrides:        make(map[string]ThresholdConfig),
		Schedule:         ScheduleConfig{},
	}

	m.UpdateConfig(cfg)

	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.config.DockerDefaults.ServiceWarnGapPct != 35 {
		t.Fatalf("expected warning gap to remain 35, got %d", m.config.DockerDefaults.ServiceWarnGapPct)
	}
	if m.config.DockerDefaults.ServiceCritGapPct != 35 {
		t.Fatalf("expected critical gap to be clamped to 35, got %d", m.config.DockerDefaults.ServiceCritGapPct)
	}
}

func TestDockerServiceAlertUsesClampedCriticalGap(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	cfg := AlertConfig{
		Enabled:        true,
		GuestDefaults:  ThresholdConfig{},
		NodeDefaults:   ThresholdConfig{},
		AgentDefaults:  ThresholdConfig{},
		StorageDefault: HysteresisThreshold{},
		DockerDefaults: DockerThresholdConfig{
			ServiceWarnGapPct: 20,
			ServiceCritGapPct: 5,
		},
		PMGDefaults:      PMGThresholdConfig{},
		SnapshotDefaults: SnapshotAlertConfig{},
		BackupDefaults:   BackupAlertConfig{},
		Overrides:        make(map[string]ThresholdConfig),
		Schedule:         ScheduleConfig{},
	}

	m.UpdateConfig(cfg)

	host := models.DockerHost{
		ID:          "docker-host-1",
		DisplayName: "Docker Host",
		Hostname:    "docker-host.local",
		Services: []models.DockerService{
			{
				ID:           "svc-123",
				Name:         "api",
				DesiredTasks: 10,
				RunningTasks: 7,
			},
		},
	}

	m.CheckDockerHost(host)

	resourceID := DockerServiceResourceID(host.ID, "svc-123", "api")
	alertID := fmt.Sprintf("docker-service-health-%s", resourceID)

	alert, exists := testLookupActiveAlert(t, m, alertID)
	if !exists {
		t.Fatalf("expected docker service alert %s to be raised", alertID)
	}
	if alert.Level != AlertLevelCritical {
		t.Fatalf("expected critical severity when replicas 7/10, got %s", alert.Level)
	}
	if pct, ok := alert.Metadata["percentMissing"].(float64); !ok || math.Abs(pct-30.0) > 0.01 {
		t.Fatalf("expected percentMissing metadata ~30, got %v", alert.Metadata["percentMissing"])
	}
}

// TestNormalizeAgentDefaultsPreservesZeroTrigger verifies that setting
// Host Agent thresholds to 0 is preserved (fixes GitHub issue #864).
// Setting a threshold to 0 should disable alerting for that metric.
func TestNormalizeAgentDefaultsPreservesZeroTrigger(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("nil AgentDefaults get factory defaults", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		cfg := AlertConfig{
			Enabled:       true,
			AgentDefaults: ThresholdConfig{}, // Empty - needs defaults
		}

		m.UpdateConfig(cfg)

		m.mu.RLock()
		defer m.mu.RUnlock()

		if m.config.AgentDefaults.CPU == nil {
			t.Fatal("CPU defaults should be set")
		}
		if m.config.AgentDefaults.CPU.Trigger != 80 {
			t.Errorf("CPU trigger = %v, want 80", m.config.AgentDefaults.CPU.Trigger)
		}
		if m.config.AgentDefaults.Memory == nil {
			t.Fatal("Memory defaults should be set")
		}
		if m.config.AgentDefaults.Memory.Trigger != 85 {
			t.Errorf("Memory trigger = %v, want 85", m.config.AgentDefaults.Memory.Trigger)
		}
		if m.config.AgentDefaults.Disk == nil {
			t.Fatal("Disk defaults should be set")
		}
		if m.config.AgentDefaults.Disk.Trigger != 90 {
			t.Errorf("Disk trigger = %v, want 90", m.config.AgentDefaults.Disk.Trigger)
		}
	})

	t.Run("Trigger=0 preserved to disable alerting", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Set Memory to 0 to disable memory alerting for host agents
		cfg := AlertConfig{
			Enabled: true,
			AgentDefaults: ThresholdConfig{
				CPU:    &HysteresisThreshold{Trigger: 80, Clear: 75},
				Memory: &HysteresisThreshold{Trigger: 0, Clear: 0}, // Disabled
				Disk:   &HysteresisThreshold{Trigger: 90, Clear: 85},
			},
		}

		m.UpdateConfig(cfg)

		m.mu.RLock()
		defer m.mu.RUnlock()

		// Memory threshold should remain at 0 (disabled), not reset to default
		if m.config.AgentDefaults.Memory == nil {
			t.Fatal("Memory defaults should be preserved (not nil)")
		}
		if m.config.AgentDefaults.Memory.Trigger != 0 {
			t.Errorf("Memory trigger = %v, want 0 (disabled)", m.config.AgentDefaults.Memory.Trigger)
		}
		if m.config.AgentDefaults.Memory.Clear != 0 {
			t.Errorf("Memory clear = %v, want 0 (disabled)", m.config.AgentDefaults.Memory.Clear)
		}

		// CPU and Disk should still have their values
		if m.config.AgentDefaults.CPU.Trigger != 80 {
			t.Errorf("CPU trigger = %v, want 80", m.config.AgentDefaults.CPU.Trigger)
		}
		if m.config.AgentDefaults.Disk.Trigger != 90 {
			t.Errorf("Disk trigger = %v, want 90", m.config.AgentDefaults.Disk.Trigger)
		}
	})

	t.Run("Trigger=0 sets Clear=0 automatically", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Set CPU to 0 with a non-zero Clear - Clear should be normalized to 0
		cfg := AlertConfig{
			Enabled: true,
			AgentDefaults: ThresholdConfig{
				CPU:    &HysteresisThreshold{Trigger: 0, Clear: 50}, // Clear should become 0
				Memory: &HysteresisThreshold{Trigger: 85, Clear: 80},
				Disk:   &HysteresisThreshold{Trigger: 0, Clear: 75}, // Clear should become 0
			},
		}

		m.UpdateConfig(cfg)

		m.mu.RLock()
		defer m.mu.RUnlock()

		if m.config.AgentDefaults.CPU.Clear != 0 {
			t.Errorf("CPU clear = %v, want 0 when trigger is 0", m.config.AgentDefaults.CPU.Clear)
		}
		if m.config.AgentDefaults.Disk.Clear != 0 {
			t.Errorf("Disk clear = %v, want 0 when trigger is 0", m.config.AgentDefaults.Disk.Clear)
		}
	})

	t.Run("missing Clear computed from Trigger", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		cfg := AlertConfig{
			Enabled: true,
			AgentDefaults: ThresholdConfig{
				CPU:    &HysteresisThreshold{Trigger: 90, Clear: 0}, // Clear should be computed
				Memory: &HysteresisThreshold{Trigger: 95, Clear: 0}, // Clear should be computed
				Disk:   &HysteresisThreshold{Trigger: 92, Clear: 0}, // Clear should be computed
			},
		}

		m.UpdateConfig(cfg)

		m.mu.RLock()
		defer m.mu.RUnlock()

		// Clear should be Trigger - 5
		if m.config.AgentDefaults.CPU.Clear != 85 {
			t.Errorf("CPU clear = %v, want 85", m.config.AgentDefaults.CPU.Clear)
		}
		if m.config.AgentDefaults.Memory.Clear != 90 {
			t.Errorf("Memory clear = %v, want 90", m.config.AgentDefaults.Memory.Clear)
		}
		if m.config.AgentDefaults.Disk.Clear != 87 {
			t.Errorf("Disk clear = %v, want 87", m.config.AgentDefaults.Disk.Clear)
		}
	})
}

// TestNormalizeStorageDefaultsPreservesZeroTrigger verifies that setting
// StorageDefault threshold to 0 is preserved to disable storage alerting.
func TestNormalizeStorageDefaultsPreservesZeroTrigger(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("negative trigger gets factory defaults", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		cfg := AlertConfig{
			Enabled:        true,
			StorageDefault: HysteresisThreshold{Trigger: -1, Clear: 0},
		}

		m.UpdateConfig(cfg)

		m.mu.RLock()
		defer m.mu.RUnlock()

		if m.config.StorageDefault.Trigger != 85 {
			t.Errorf("StorageDefault trigger = %v, want 85", m.config.StorageDefault.Trigger)
		}
		if m.config.StorageDefault.Clear != 80 {
			t.Errorf("StorageDefault clear = %v, want 80", m.config.StorageDefault.Clear)
		}
	})

	t.Run("Trigger=0 preserved to disable storage alerting", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		cfg := AlertConfig{
			Enabled:        true,
			StorageDefault: HysteresisThreshold{Trigger: 0, Clear: 0},
		}

		m.UpdateConfig(cfg)

		m.mu.RLock()
		defer m.mu.RUnlock()

		if m.config.StorageDefault.Trigger != 0 {
			t.Errorf("StorageDefault trigger = %v, want 0 (disabled)", m.config.StorageDefault.Trigger)
		}
		if m.config.StorageDefault.Clear != 0 {
			t.Errorf("StorageDefault clear = %v, want 0 (disabled)", m.config.StorageDefault.Clear)
		}
	})

	t.Run("missing Clear computed from Trigger", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		cfg := AlertConfig{
			Enabled:        true,
			StorageDefault: HysteresisThreshold{Trigger: 90, Clear: 0},
		}

		m.UpdateConfig(cfg)

		m.mu.RLock()
		defer m.mu.RUnlock()

		if m.config.StorageDefault.Trigger != 90 {
			t.Errorf("StorageDefault trigger = %v, want 90", m.config.StorageDefault.Trigger)
		}
		if m.config.StorageDefault.Clear != 85 {
			t.Errorf("StorageDefault clear = %v, want 85 (trigger - 5)", m.config.StorageDefault.Clear)
		}
	})
}

// TestNormalizeNodeDefaultsTemperaturePreservesZeroTrigger verifies that setting
// NodeDefaults.Temperature threshold to 0 is preserved to disable temperature alerting.
func TestNormalizePBSDefaultsPreservesZeroTrigger(t *testing.T) {
	t.Parallel()
	t.Run("nil PBSDefaults get factory defaults", func(t *testing.T) {
		m := newTestManager(t)

		cfg := AlertConfig{
			Enabled:     true,
			PBSDefaults: ThresholdConfig{},
		}

		m.UpdateConfig(cfg)

		m.mu.RLock()
		defer m.mu.RUnlock()

		if m.config.PBSDefaults.CPU == nil {
			t.Fatal("CPU defaults should be set")
		}
		if m.config.PBSDefaults.CPU.Trigger != 80 {
			t.Errorf("CPU trigger = %v, want 80", m.config.PBSDefaults.CPU.Trigger)
		}
		if m.config.PBSDefaults.Memory == nil {
			t.Fatal("Memory defaults should be set")
		}
		if m.config.PBSDefaults.Memory.Trigger != 85 {
			t.Errorf("Memory trigger = %v, want 85", m.config.PBSDefaults.Memory.Trigger)
		}
	})

	t.Run("Trigger=0 preserved to disable alerting", func(t *testing.T) {
		m := newTestManager(t)

		cfg := AlertConfig{
			Enabled: true,
			PBSDefaults: ThresholdConfig{
				CPU:    &HysteresisThreshold{Trigger: 99, Clear: 94},
				Memory: &HysteresisThreshold{Trigger: 0, Clear: 50},
			},
		}

		m.UpdateConfig(cfg)

		m.mu.RLock()
		defer m.mu.RUnlock()

		if m.config.PBSDefaults.CPU.Trigger != 99 {
			t.Errorf("CPU trigger = %v, want 99", m.config.PBSDefaults.CPU.Trigger)
		}
		if m.config.PBSDefaults.Memory == nil {
			t.Fatal("Memory threshold should be preserved")
		}
		if m.config.PBSDefaults.Memory.Trigger != 0 {
			t.Errorf("Memory trigger = %v, want 0", m.config.PBSDefaults.Memory.Trigger)
		}
		if m.config.PBSDefaults.Memory.Clear != 0 {
			t.Errorf("Memory clear = %v, want 0", m.config.PBSDefaults.Memory.Clear)
		}
	})
}

func TestNormalizeNodeDefaultsTemperaturePreservesZeroTrigger(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("nil Temperature gets factory defaults", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		cfg := AlertConfig{
			Enabled:      true,
			NodeDefaults: ThresholdConfig{}, // Empty - Temperature needs defaults
		}

		m.UpdateConfig(cfg)

		m.mu.RLock()
		defer m.mu.RUnlock()

		if m.config.NodeDefaults.Temperature == nil {
			t.Fatal("Temperature defaults should be set")
		}
		if m.config.NodeDefaults.Temperature.Trigger != 80 {
			t.Errorf("Temperature trigger = %v, want 80", m.config.NodeDefaults.Temperature.Trigger)
		}
		if m.config.NodeDefaults.Temperature.Clear != 75 {
			t.Errorf("Temperature clear = %v, want 75", m.config.NodeDefaults.Temperature.Clear)
		}
	})

	t.Run("Trigger=0 preserved to disable temperature alerting", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		cfg := AlertConfig{
			Enabled: true,
			NodeDefaults: ThresholdConfig{
				Temperature: &HysteresisThreshold{Trigger: 0, Clear: 0},
			},
		}

		m.UpdateConfig(cfg)

		m.mu.RLock()
		defer m.mu.RUnlock()

		if m.config.NodeDefaults.Temperature == nil {
			t.Fatal("Temperature should be preserved (not nil)")
		}
		if m.config.NodeDefaults.Temperature.Trigger != 0 {
			t.Errorf("Temperature trigger = %v, want 0 (disabled)", m.config.NodeDefaults.Temperature.Trigger)
		}
		if m.config.NodeDefaults.Temperature.Clear != 0 {
			t.Errorf("Temperature clear = %v, want 0 (disabled)", m.config.NodeDefaults.Temperature.Clear)
		}
	})

	t.Run("missing Clear computed from Trigger", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		cfg := AlertConfig{
			Enabled: true,
			NodeDefaults: ThresholdConfig{
				Temperature: &HysteresisThreshold{Trigger: 85, Clear: 0},
			},
		}

		m.UpdateConfig(cfg)

		m.mu.RLock()
		defer m.mu.RUnlock()

		if m.config.NodeDefaults.Temperature.Trigger != 85 {
			t.Errorf("Temperature trigger = %v, want 85", m.config.NodeDefaults.Temperature.Trigger)
		}
		if m.config.NodeDefaults.Temperature.Clear != 80 {
			t.Errorf("Temperature clear = %v, want 80 (trigger - 5)", m.config.NodeDefaults.Temperature.Clear)
		}
	})
}

// TestNormalizeDockerThresholdPreservesZeroTrigger verifies that Docker
// container thresholds can be set to 0 to disable alerting.
func TestNormalizeDockerThresholdPreservesZeroTrigger(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("Trigger=0 disables Docker CPU alerting", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		cfg := AlertConfig{
			Enabled: true,
			DockerDefaults: DockerThresholdConfig{
				CPU:    HysteresisThreshold{Trigger: 0, Clear: 0},
				Memory: HysteresisThreshold{Trigger: 85, Clear: 80},
				Disk:   HysteresisThreshold{Trigger: 85, Clear: 80},
			},
		}

		m.UpdateConfig(cfg)

		m.mu.RLock()
		defer m.mu.RUnlock()

		if m.config.DockerDefaults.CPU.Trigger != 0 {
			t.Errorf("Docker CPU trigger = %v, want 0 (disabled)", m.config.DockerDefaults.CPU.Trigger)
		}
		if m.config.DockerDefaults.Memory.Trigger != 85 {
			t.Errorf("Docker Memory trigger = %v, want 85", m.config.DockerDefaults.Memory.Trigger)
		}
	})

	t.Run("negative trigger replaced with defaults", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		cfg := AlertConfig{
			Enabled: true,
			DockerDefaults: DockerThresholdConfig{
				CPU:    HysteresisThreshold{Trigger: -5, Clear: 0},
				Memory: HysteresisThreshold{Trigger: -10, Clear: 0},
				Disk:   HysteresisThreshold{Trigger: -1, Clear: 0},
			},
		}

		m.UpdateConfig(cfg)

		m.mu.RLock()
		defer m.mu.RUnlock()

		if m.config.DockerDefaults.CPU.Trigger != 80 {
			t.Errorf("Docker CPU trigger = %v, want 80 (default)", m.config.DockerDefaults.CPU.Trigger)
		}
		if m.config.DockerDefaults.Memory.Trigger != 85 {
			t.Errorf("Docker Memory trigger = %v, want 85 (default)", m.config.DockerDefaults.Memory.Trigger)
		}
		if m.config.DockerDefaults.Disk.Trigger != 85 {
			t.Errorf("Docker Disk trigger = %v, want 85 (default)", m.config.DockerDefaults.Disk.Trigger)
		}
	})
}

func TestNormalizeDockerIgnoredPrefixes(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	tests := []struct {
		name     string
		input    []string
		expected []string
	}{
		{
			name:     "nil input",
			input:    nil,
			expected: nil,
		},
		{
			name:     "blank entries removed",
			input:    []string{"", "   ", "\t"},
			expected: nil,
		},
		{
			name:     "trims and deduplicates preserving first occurrence casing",
			input:    []string{"  Foo ", "foo", "Bar", " bar ", "Baz"},
			expected: []string{"Foo", "Bar", "Baz"},
		},
		{
			name:     "already normalized list remains unchanged",
			input:    []string{"alpha", "beta"},
			expected: []string{"alpha", "beta"},
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			// t.Parallel()

			got := NormalizeDockerIgnoredPrefixes(tc.input)
			if !reflect.DeepEqual(got, tc.expected) {
				t.Fatalf("expected %v, got %v", tc.expected, got)
			}
		})
	}
}

func TestCheckDockerHostIgnoredPrefixClearsExistingAlerts(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	container := models.DockerContainer{
		ID:     "abc123456789",
		Name:   "runner-job-1",
		State:  "exited",
		Status: "Exited (1) 10 seconds ago",
	}
	host := models.DockerHost{
		ID:          "docker-host",
		DisplayName: "Docker Host",
		Hostname:    "docker-host.local",
		Containers:  []models.DockerContainer{container},
	}
	resourceID := DockerContainerResourceID(host.ID, container.ID, "")
	stateAlertID := fmt.Sprintf("docker-container-state-%s", resourceID)
	healthAlertID := fmt.Sprintf("docker-container-health-%s", resourceID)
	restartAlertID := fmt.Sprintf("docker-container-restart-loop-%s", resourceID)

	m.mu.Lock()
	m.config.Enabled = true
	m.config.DockerIgnoredContainerPrefixes = []string{"runner-"}
	m.activeAlerts[stateAlertID] = &Alert{ID: stateAlertID, ResourceID: resourceID}
	m.activeAlerts[healthAlertID] = &Alert{ID: healthAlertID, ResourceID: resourceID}
	m.activeAlerts[restartAlertID] = &Alert{ID: restartAlertID, ResourceID: resourceID}
	m.dockerRestartTracking[resourceID] = &dockerRestartRecord{}
	m.mu.Unlock()

	m.CheckDockerHost(host)

	m.mu.RLock()
	defer m.mu.RUnlock()

	if testHasActiveAlert(t, m, stateAlertID) {
		t.Fatalf("expected state alert cleared for ignored container")
	}
	if testHasActiveAlert(t, m, healthAlertID) {
		t.Fatalf("expected health alert cleared for ignored container")
	}
	if testHasActiveAlert(t, m, restartAlertID) {
		t.Fatalf("expected restart alert cleared for ignored container")
	}
	if testCoreHasIncident(m, resourceID, canonicalDiscreteStateSpecID(resourceID, "runtime-state")) {
		t.Fatalf("expected state confirmation tracking cleared")
	}
	if _, exists := m.dockerRestartTracking[resourceID]; exists {
		t.Fatalf("expected restart tracking cleared")
	}
}

func TestUpdateConfigNormalizesDockerIgnoredPrefixes(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("nil input remains nil", func(t *testing.T) {
		// t.Parallel()

		m := newTestManager(t)
		m.UpdateConfig(AlertConfig{})

		m.mu.RLock()
		defer m.mu.RUnlock()

		if m.config.DockerIgnoredContainerPrefixes != nil {
			t.Fatalf("expected nil prefixes, got %v", m.config.DockerIgnoredContainerPrefixes)
		}
	})

	t.Run("duplicates trimmed and deduplicated", func(t *testing.T) {
		// t.Parallel()

		m := newTestManager(t)
		cfg := AlertConfig{
			DockerIgnoredContainerPrefixes: []string{
				"  Foo ",
				"foo",
				"Bar",
			},
		}

		m.UpdateConfig(cfg)

		m.mu.RLock()
		defer m.mu.RUnlock()

		expected := []string{"Foo", "Bar"}
		if !reflect.DeepEqual(m.config.DockerIgnoredContainerPrefixes, expected) {
			t.Fatalf("expected normalized prefixes %v, got %v", expected, m.config.DockerIgnoredContainerPrefixes)
		}
	})
}

func TestMatchesDockerIgnoredPrefix(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	tests := []struct {
		name          string
		containerName string
		containerID   string
		prefixes      []string
		want          bool
	}{
		{name: "empty prefixes", containerName: "runner-123", containerID: "abc", prefixes: nil, want: false},
		{name: "match with name", containerName: "runner-123", containerID: "abc", prefixes: []string{"runner-"}, want: true},
		{name: "match with id", containerName: "app", containerID: "abc123", prefixes: []string{"abc"}, want: true},
		{name: "trimmed comparison", containerName: "runner-job", containerID: "abc", prefixes: []string{"  runner- "}, want: true},
		{name: "case insensitive", containerName: "Runner-Job", containerID: "abc", prefixes: []string{"runner-"}, want: true},
		{name: "no match", containerName: "service", containerID: "xyz", prefixes: []string{"runner-"}, want: false},
		{name: "skips empty prefix in list", containerName: "runner-job", containerID: "abc", prefixes: []string{"", "runner-"}, want: true},
		{name: "all empty prefixes returns false", containerName: "runner-job", containerID: "abc", prefixes: []string{"", "  ", ""}, want: false},
		{name: "empty name matches id", containerName: "", containerID: "runner-123", prefixes: []string{"runner-"}, want: true},
		{name: "empty id matches name", containerName: "runner-job", containerID: "", prefixes: []string{"runner-"}, want: true},
		{name: "both empty no match", containerName: "", containerID: "", prefixes: []string{"runner-"}, want: false},
		{name: "suffix wildcard matches name", containerName: "worker-dev", containerID: "abc", prefixes: []string{"*-dev"}, want: true},
		{name: "suffix wildcard rejects prefix position", containerName: "dev-worker", containerID: "abc", prefixes: []string{"*-dev"}, want: false},
		{name: "suffix wildcard case insensitive", containerName: "Worker-DEV", containerID: "abc", prefixes: []string{"*-dev"}, want: true},
		{name: "contains wildcard matches middle", containerName: "app-staging-eu", containerID: "abc", prefixes: []string{"*staging*"}, want: true},
		{name: "contains wildcard no match", containerName: "app-prod-eu", containerID: "abc", prefixes: []string{"*staging*"}, want: false},
		{name: "explicit prefix wildcard", containerName: "runner-job", containerID: "abc", prefixes: []string{"runner-*"}, want: true},
		{name: "bare token still prefix only", containerName: "job-runner", containerID: "abc", prefixes: []string{"runner"}, want: false},
		{name: "suffix wildcard matches id", containerName: "app", containerID: "abc123-dev", prefixes: []string{"*-dev"}, want: true},
		{name: "lone star ignored", containerName: "anything", containerID: "abc", prefixes: []string{"*"}, want: false},
		{name: "double star ignored", containerName: "anything", containerID: "abc", prefixes: []string{"**"}, want: false},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			// t.Parallel()

			if got := matchesDockerIgnoredPrefix(tc.containerName, tc.containerID, tc.prefixes); got != tc.want {
				t.Fatalf("matchesDockerIgnoredPrefix(%q, %q, %v) = %v, want %v", tc.containerName, tc.containerID, tc.prefixes, got, tc.want)
			}
		})
	}
}

func TestDockerInstanceName(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	tests := []struct {
		name string
		host models.DockerHost
		want string
	}{
		{name: "uses display name", host: models.DockerHost{DisplayName: "Prod Host"}, want: "Docker:Prod Host"},
		{name: "falls back to hostname", host: models.DockerHost{Hostname: "docker.local"}, want: "Docker:docker.local"},
		{name: "defaults when empty", host: models.DockerHost{}, want: "Docker"},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			// t.Parallel()

			if got := dockerInstanceName(tc.host); got != tc.want {
				t.Fatalf("dockerInstanceName(%+v) = %q, want %q", tc.host, got, tc.want)
			}
		})
	}
}

func TestDockerContainerDisplayName(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	tests := []struct {
		name      string
		container models.DockerContainer
		want      string
	}{
		{name: "trims whitespace", container: models.DockerContainer{Name: "  app  "}, want: "app"},
		{name: "strips leading slash", container: models.DockerContainer{Name: "/runner"}, want: "runner"},
		{name: "falls back to id truncated", container: models.DockerContainer{ID: "0123456789abcdef"}, want: "0123456789ab"},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			// t.Parallel()

			if got := dockerContainerDisplayName(tc.container); got != tc.want {
				t.Fatalf("dockerContainerDisplayName(%+v) = %q, want %q", tc.container, got, tc.want)
			}
		})
	}
}

func TestDockerContainerResourceID(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	tests := []struct {
		name          string
		hostID        string
		containerID   string
		containerName string
		want          string
	}{
		{name: "both ids present", hostID: "host1", containerID: "abc", containerName: "web", want: "docker:host1/abc"},
		{name: "trims ids", hostID: " host1 ", containerID: " abc ", want: "docker:host1/abc"},
		{name: "missing host id", hostID: "", containerID: "abc", want: "docker:container/abc"},
		// A container without an ID never takes its host's reference.
		{name: "missing container id uses the marked name", hostID: "host1", containerID: "", containerName: " /web ", want: "docker:host1/name:web"},
		{name: "a name never equals an ID reference", hostID: "host1", containerID: "", containerName: "abc", want: "docker:host1/name:abc"},
		{name: "no id and no name", hostID: "host1", containerID: "", containerName: " / ", want: ""},
		{name: "a name without a host identifies nothing", hostID: "", containerID: "", containerName: "web", want: ""},
		{name: "all missing", want: ""},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			// t.Parallel()

			if got := DockerContainerResourceID(tc.hostID, tc.containerID, tc.containerName); got != tc.want {
				t.Fatalf("DockerContainerResourceID(%q, %q, %q) = %q, want %q", tc.hostID, tc.containerID, tc.containerName, got, tc.want)
			}
		})
	}
	if got := DockerHostResourceID(" host1 "); got != "docker:host1" {
		t.Fatalf("DockerHostResourceID = %q, want docker:host1", got)
	}
	if got := DockerHostResourceID(" "); got != "" {
		t.Fatalf("DockerHostResourceID without a host = %q, want empty", got)
	}
}

// Containers and Swarm services reported without an ID alert under their own
// marked name, never under the host's reference or another service's ID
// reference, so cleanup, removal and the policy switches reach them like any
// other container or service.
func TestDockerAlertsWithoutIDsUseTheirOwnReferences(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	config := m.GetConfig()
	config.Enabled = true
	config.TimeThresholds = map[string]int{"all": 0}
	config.SuppressionWindow = 0
	m.UpdateConfig(config)

	containerID := strings.Repeat("c", 64)
	serviceID := "x7k2m9q4w1e8r5t3y6u0i2o4p"
	host := models.DockerHost{ID: "h1", Hostname: "tower", DisplayName: "tower", Status: "online", LastSeen: time.Now(),
		Containers: []models.DockerContainer{
			{ID: containerID, Name: "web", State: "running", Health: "unhealthy"},
			{Name: "/sidecar", State: "running", Health: "unhealthy"},
			// Docker forbids slashes in names, but a report can carry anything.
			{Name: "jobs/service/runner", State: "running", Health: "unhealthy"},
			{State: "running", Health: "unhealthy"}, // no identity at all
		},
		Services: []models.DockerService{
			{ID: serviceID, Name: "api", DesiredTasks: 2},
			{Name: strings.ToUpper(serviceID), DesiredTasks: 2},
			{DesiredTasks: 2},
		}}
	refs := func() map[string]bool {
		got := map[string]bool{}
		for _, alert := range m.GetActiveAlerts() {
			got[alert.ResourceID] = true
		}
		return got
	}
	var firedMu sync.Mutex
	fired := map[string]bool{}
	m.SubscribeLifecycleCallback(func(event LifecycleEvent) {
		if event.Type == eventlog.TypeFired && event.Alert != nil {
			firedMu.Lock()
			fired[event.Alert.ResourceID] = true
			firedMu.Unlock()
		}
	})
	m.CheckDockerHost(host)
	want := map[string]bool{
		"docker:h1/" + containerID:            true,
		"docker:h1/name:sidecar":              true,
		"docker:h1/name:jobs/service/runner":  true,
		"docker:h1/service/" + serviceID:      true,
		"docker:h1/service/name:" + serviceID: true,
	}
	if got := refs(); !reflect.DeepEqual(got, want) {
		t.Fatalf("alert references = %v, want %v", got, want)
	}
	firedMu.Lock()
	if !reflect.DeepEqual(fired, want) {
		t.Fatalf("fired alert references = %v, want %v", fired, want)
	}
	firedMu.Unlock()

	// A container that leaves the report clears under its own reference.
	reported := host
	reported.Containers = host.Containers[:1]
	m.CheckDockerHost(reported)
	if got := refs(); got["docker:h1/name:sidecar"] || got["docker:h1/name:jobs/service/runner"] {
		t.Fatalf("alerts of removed containers without an ID survived the report: %v", got)
	}

	// Before this reference existed such a container alerted under its host's.
	// No producer refreshes those, so the next report clears them.
	legacy := func() {
		m.mu.Lock()
		m.activeAlerts["legacy"] = &Alert{ID: "legacy", Type: "docker-container-health", ResourceID: "docker:h1", StartTime: time.Now(), LastSeen: time.Now(),
			Metadata: map[string]interface{}{"hostId": "h1", "containerId": "", "containerName": "sidecar"}}
		m.mu.Unlock()
	}
	legacy()
	m.CheckDockerHost(host)
	if refs()["docker:h1"] {
		t.Fatal("a pre-upgrade container alert on the host's reference survived the host's report")
	}
	// A silent host says nothing about its containers, so going offline keeps
	// it open beside the host's own alert until the host reports again.
	legacy()
	for range 3 {
		m.HandleDockerHostOffline(host)
	}
	types := make(map[string]int)
	for _, alert := range m.GetActiveAlerts() {
		if alert.ResourceID == "docker:h1" {
			types[alert.Type]++
		}
	}
	if want := map[string]int{"docker-host-offline": 1, "docker-container-health": 1}; !reflect.DeepEqual(types, want) {
		t.Fatalf("alerts on the silent host's reference = %v, want %v", types, want)
	}
	m.CheckDockerHost(host)
	if refs()["docker:h1"] {
		t.Fatal("the host's next report left an alert on its reference")
	}

	// The policy switches classify the name references by kind.
	m.CheckDockerHost(host)
	config = m.GetConfig()
	config.DisableAllDockerContainers = true
	m.UpdateConfig(config)
	if got := refs(); len(got) != 2 || !got["docker:h1/service/"+serviceID] || !got["docker:h1/service/name:"+serviceID] {
		t.Fatalf("after disabling containers, alert references = %v", got)
	}
	config.DisableAllDockerServices = true
	m.UpdateConfig(config)
	if got := refs(); len(got) != 0 {
		t.Fatalf("after disabling services, alert references = %v", got)
	}
}

// A Docker host disambiguated as "<base>::<suffix>" carries the canonical
// state separator in its ID. Its alerts keep their full reference, so they
// never take the reference of the host named "<base>", and a restored alert
// whose reference was cut short there is not that host's to clear.
func TestDockerHostIDWithSeparatorKeepsItsAlertReferences(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	config := m.GetConfig()
	config.Enabled = true
	config.TimeThresholds = map[string]int{"all": 0}
	m.UpdateConfig(config)
	containerID := strings.Repeat("d", 64)
	report := func(hostID string) models.DockerHost {
		return models.DockerHost{ID: hostID, Hostname: "clone", LastSeen: time.Now(),
			Containers: []models.DockerContainer{{ID: containerID, Name: "web", State: "running", Health: "unhealthy"}}}
	}
	m.CheckDockerHost(report("base::suffix"))
	m.CheckDockerHost(report("base"))
	got := map[string]string{}
	for _, alert := range m.GetActiveAlerts() {
		got[alert.Metadata["hostId"].(string)] = alert.ResourceID
	}
	want := map[string]string{"base": "docker:base/" + containerID, "base::suffix": "docker:base::suffix/" + containerID}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("alert references by host = %v, want %v", got, want)
	}

	restored := &Alert{ID: "docker:base::suffix/x::docker:base::suffix/x-health", Type: "docker-container-health", ResourceID: "docker:base",
		StartTime: time.Now(), LastSeen: time.Now(), Metadata: map[string]interface{}{"hostId": "base::suffix", "containerId": "x"}}
	m.mu.Lock()
	m.activeAlerts[restored.ID] = restored
	m.mu.Unlock()
	m.CheckDockerHost(report("base"))
	m.mu.RLock()
	_, kept := m.activeAlerts[restored.ID]
	m.mu.RUnlock()
	if !kept {
		t.Fatal("host base cleared another host's restored alert as its own pre-upgrade container alert")
	}
}

// Alerts saved before state IDs split after their own spec carry a resource
// ID cut short at the first "::" of a host ID like "<base>::<suffix>". They
// recover their reference on restore, so the owning host's report clears them
// and carries the age of a pending update.
func TestDockerAlertsRestoredWithCutShortReferencesRecover(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	config := m.GetConfig()
	config.Enabled = true
	config.TimeThresholds = map[string]int{"all": 0}
	config.DockerDefaults.UpdateAlertDelayHours = 24
	m.UpdateConfig(config)
	hostRef := "docker:base::suffix"
	containerRef := hostRef + "/" + strings.Repeat("e", 64)
	startedAt := time.Now().Add(-72 * time.Hour).Truncate(time.Second)
	saved := []*Alert{
		{ID: buildCanonicalStateID(hostRef, hostRef+"-image-update"), CanonicalSpecID: hostRef + "-image-update", Type: "docker-container-update",
			ResourceID: "docker:base", Level: AlertLevelWarning, StartTime: startedAt, LastSeen: time.Now(),
			Metadata: map[string]interface{}{"hostId": "base::suffix", "containerId": "", "containerName": "sidecar"}},
		{ID: buildCanonicalStateID(containerRef, containerRef+"-health"), CanonicalSpecID: containerRef + "-health", Type: "docker-container-health",
			ResourceID: "docker:base", Level: AlertLevelCritical, StartTime: startedAt, LastSeen: time.Now(),
			Metadata: map[string]interface{}{"hostId": "base::suffix", "containerId": strings.Repeat("e", 64), "containerName": "gone"}},
	}
	data, err := json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(m.getAlertsDir(), alertsDirPerm); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.getAlertsDir(), "active-alerts.json"), data, alertsFilePerm); err != nil {
		t.Fatal(err)
	}
	if err := m.LoadActiveAlerts(); err != nil {
		t.Fatalf("LoadActiveAlerts() error = %v", err)
	}
	restored := map[string]bool{}
	for _, alert := range m.GetActiveAlerts() {
		restored[alert.ResourceID] = true
	}
	if want := map[string]bool{hostRef: true, containerRef: true}; !reflect.DeepEqual(restored, want) {
		t.Fatalf("restored references = %v, want %v", restored, want)
	}

	m.CheckDockerHost(models.DockerHost{ID: "base::suffix", Hostname: "clone", LastSeen: time.Now(), Containers: []models.DockerContainer{{
		Name: "sidecar", State: "running",
		UpdateStatus: &models.DockerContainerUpdateStatus{UpdateAvailable: true, CurrentDigest: "sha256:a", LatestDigest: "sha256:b", LastChecked: time.Now()},
	}}})
	active := m.GetActiveAlerts()
	if len(active) != 1 || active[0].ResourceID != hostRef+"/name:sidecar" || !active[0].StartTime.Equal(startedAt) {
		t.Fatalf("active alerts = %+v, want only the update on %s/name:sidecar started %s", active, hostRef, startedAt)
	}
}

// Before a container without an ID had a reference of its own, its pending
// image update was recorded under its host's reference. The first report
// after the upgrade keeps that age instead of restarting the delay.
func TestDockerContainerWithoutIDKeepsPendingUpdateAgeAcrossUpgrade(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	config := m.GetConfig()
	config.Enabled = true
	config.DockerDefaults.UpdateAlertDelayHours = 24
	m.UpdateConfig(config)
	startedAt := time.Now().Add(-72 * time.Hour).Truncate(time.Second)
	legacyID := buildCanonicalStateID("docker:h1", "docker:h1-image-update")
	m.mu.Lock()
	m.activeAlerts[legacyID] = &Alert{ID: legacyID, Type: "docker-container-update", ResourceID: "docker:h1", StartTime: startedAt, LastSeen: time.Now(),
		Metadata: map[string]interface{}{"hostId": "h1", "containerId": "", "containerName": "sidecar"}}
	m.mu.Unlock()

	m.CheckDockerHost(models.DockerHost{ID: "h1", Hostname: "tower", LastSeen: time.Now(), Containers: []models.DockerContainer{{
		Name: "sidecar", State: "running", Image: "nginx:latest",
		UpdateStatus: &models.DockerContainerUpdateStatus{UpdateAvailable: true, CurrentDigest: "sha256:a", LatestDigest: "sha256:b", LastChecked: time.Now()},
	}}})
	var updates []Alert
	for _, alert := range m.GetActiveAlerts() {
		if alert.Type == "docker-container-update" {
			updates = append(updates, alert)
		}
	}
	if len(updates) != 1 || updates[0].ResourceID != "docker:h1/name:sidecar" || !updates[0].StartTime.Equal(startedAt) {
		t.Fatalf("update alerts = %+v, want one on docker:h1/name:sidecar started %s", updates, startedAt)
	}
}

func TestHasKnownFirmwareBug(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	tests := []struct {
		name  string
		model string
		want  bool
	}{
		{name: "Samsung 980 with SSD prefix", model: "Samsung SSD 980 1TB", want: true},
		{name: "Samsung 980 without SSD prefix", model: "Samsung 980 PRO 2TB", want: true},
		{name: "Samsung 990 with SSD prefix", model: "Samsung SSD 990 PRO 2TB", want: true},
		{name: "Samsung 990 without SSD prefix", model: "Samsung 990 EVO 1TB", want: true},
		{name: "Samsung 980 lowercase", model: "samsung ssd 980 1tb", want: true},
		{name: "Samsung 990 mixed case", model: "SAMSUNG 990 PRO", want: true},
		{name: "Samsung 970 (not affected)", model: "Samsung SSD 970 EVO Plus", want: false},
		{name: "Samsung 870 (not affected)", model: "Samsung 870 QVO", want: false},
		{name: "Other manufacturer", model: "WD Blue SN570", want: false},
		{name: "Empty model", model: "", want: false},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			// t.Parallel()

			if got := storagehealth.HasKnownFirmwareBug(tc.model); got != tc.want {
				t.Fatalf("HasKnownFirmwareBug(%q) = %v, want %v", tc.model, got, tc.want)
			}
		})
	}
}

func TestCheckDiskHealthSkipsSamsung980FalseAlerts(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	// Samsung 980 reporting FAILED health (firmware bug) but actually healthy
	disk := proxmox.Disk{
		DevPath: "/dev/nvme0n1",
		Model:   "Samsung SSD 980 1TB",
		Serial:  "S649NF0R123456",
		Type:    "nvme",
		Health:  "FAILED", // False report due to firmware bug
		Wearout: 99,       // Drive is actually healthy with 99% life remaining
		Size:    1000204886016,
	}

	// Should not create an alert for health status
	m.CheckDiskHealth("test-instance", "pve-node1", disk)

	m.mu.RLock()
	healthAlertID := "disk-health-test-instance-pve-node1-/dev/nvme0n1"
	if testHasActiveAlert(t, m, healthAlertID) {
		m.mu.RUnlock()
		t.Fatalf("expected no health alert for Samsung 980 with known firmware bug")
	}
	m.mu.RUnlock()

	// Now test that wearout alerts still work for these drives
	disk.Wearout = 5 // Low wearout should still trigger alert
	m.CheckDiskHealth("test-instance", "pve-node1", disk)

	m.mu.RLock()
	wearoutAlertID := "disk-wearout-test-instance-pve-node1-/dev/nvme0n1"
	if !testHasActiveAlert(t, m, wearoutAlertID) {
		m.mu.RUnlock()
		t.Fatalf("expected wearout alert to still work for Samsung 980")
	}
	m.mu.RUnlock()
}

func TestCheckDiskHealthClearsExistingSamsung980Alerts(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	disk := proxmox.Disk{
		DevPath: "/dev/nvme0n1",
		Model:   "Samsung SSD 990 PRO 2TB",
		Serial:  "S6Z0NF0R654321",
		Type:    "nvme",
		Health:  "FAILED",
		Wearout: 98,
		Size:    2000398934016,
	}

	alertID := "disk-health-test-instance-pve-node1-/dev/nvme0n1"

	// Manually create an existing alert (simulating alert from before the fix)
	m.mu.Lock()
	m.activeAlerts[alertID] = &Alert{
		ID:           alertID,
		Type:         "disk-health",
		Level:        AlertLevelCritical,
		ResourceID:   "pve-node1-/dev/nvme0n1",
		ResourceName: "Samsung SSD 990 PRO 2TB (/dev/nvme0n1)",
		Node:         "pve-node1",
		Instance:     "test-instance",
		Message:      "Disk health check failed: FAILED",
	}
	m.mu.Unlock()

	// Check disk health - should clear the existing false alert
	m.CheckDiskHealth("test-instance", "pve-node1", disk)

	m.mu.RLock()
	defer m.mu.RUnlock()
	if testHasActiveAlert(t, m, alertID) {
		t.Fatalf("expected existing Samsung 990 health alert to be cleared")
	}
}

func TestCheckDiskHealthHealthyDiskNoAlert(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	// Non-Samsung disk with PASSED health should not create alert
	disk := proxmox.Disk{
		DevPath: "/dev/sda",
		Model:   "Western Digital WD40EFZX",
		Serial:  "WD-WCC4E0123456",
		Type:    "hdd",
		Health:  "PASSED",
		Wearout: 0, // N/A for HDD
		Size:    4000787030016,
	}

	m.CheckDiskHealth("test-instance", "pve-node1", disk)

	m.mu.RLock()
	healthAlertID := "disk-health-test-instance-pve-node1-/dev/sda"
	if testHasActiveAlert(t, m, healthAlertID) {
		m.mu.RUnlock()
		t.Fatalf("expected no health alert for healthy disk with PASSED status")
	}
	m.mu.RUnlock()

	// Also test with "OK" status
	disk.Health = "OK"
	m.CheckDiskHealth("test-instance", "pve-node1", disk)

	m.mu.RLock()
	defer m.mu.RUnlock()
	if testHasActiveAlert(t, m, healthAlertID) {
		t.Fatalf("expected no health alert for healthy disk with OK status")
	}
}

func TestCheckDiskHealthFailedDiskCreatesAlert(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	// Non-Samsung disk with FAILED health should create alert
	disk := proxmox.Disk{
		DevPath: "/dev/sdb",
		Model:   "Seagate ST2000DM008",
		Serial:  "ZA123456",
		Type:    "hdd",
		Health:  "FAILED",
		Wearout: 0,
		Size:    2000398934016,
	}

	m.CheckDiskHealth("test-instance", "pve-node1", disk)

	m.mu.RLock()
	defer m.mu.RUnlock()

	healthAlertID := "disk-health-test-instance-pve-node1-/dev/sdb"
	alert, exists := testLookupActiveAlert(t, m, healthAlertID)
	if !exists {
		t.Fatalf("expected health alert to be created for failed disk")
	}

	if alert.Level != AlertLevelCritical {
		t.Errorf("expected critical alert level, got %s", alert.Level)
	}
	if alert.Type != "disk-health" {
		t.Errorf("expected type disk-health, got %s", alert.Type)
	}
	if alert.Node != "pve-node1" {
		t.Errorf("expected node pve-node1, got %s", alert.Node)
	}
	if alert.Instance != "test-instance" {
		t.Errorf("expected instance test-instance, got %s", alert.Instance)
	}
	if got := alert.Metadata["canonicalAlertKind"]; got != "health-assessment" {
		t.Fatalf("canonicalAlertKind = %v, want health-assessment", got)
	}
	if got := alert.Metadata["canonicalSpecID"]; got != "test-instance:pve-node1:disk:dev-sdb-health" {
		t.Fatalf("canonicalSpecID = %v, want test-instance:pve-node1:disk:dev-sdb-health", got)
	}
}

func TestCheckDiskHealthRecoveryAlertCleared(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	disk := proxmox.Disk{
		DevPath: "/dev/sdc",
		Model:   "Intel SSDSC2BB480G4",
		Serial:  "BTWL123456789",
		Type:    "ssd",
		Health:  "FAILED",
		Wearout: 50,
		Size:    480103981056,
	}

	// First check creates alert
	m.CheckDiskHealth("test-instance", "pve-node1", disk)

	healthAlertID := "disk-health-test-instance-pve-node1-/dev/sdc"
	m.mu.RLock()
	if !testHasActiveAlert(t, m, healthAlertID) {
		m.mu.RUnlock()
		t.Fatalf("expected health alert to be created")
	}
	m.mu.RUnlock()

	// Disk health recovers
	disk.Health = "PASSED"
	m.CheckDiskHealth("test-instance", "pve-node1", disk)

	m.mu.RLock()
	defer m.mu.RUnlock()
	if testHasActiveAlert(t, m, healthAlertID) {
		t.Fatalf("expected health alert to be cleared after recovery")
	}
}

func TestCheckDiskHealthLowWearoutCreatesAlert(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	// SSD with low wearout (less than 10% life remaining)
	disk := proxmox.Disk{
		DevPath: "/dev/nvme1n1",
		Model:   "Crucial CT1000MX500",
		Serial:  "12345678ABCD",
		Type:    "nvme",
		Health:  "PASSED",
		Wearout: 5, // Only 5% life remaining
		Size:    1000204886016,
	}

	m.CheckDiskHealth("test-instance", "pve-node1", disk)

	m.mu.RLock()
	defer m.mu.RUnlock()

	wearoutAlertID := "disk-wearout-test-instance-pve-node1-/dev/nvme1n1"
	alert, exists := testLookupActiveAlert(t, m, wearoutAlertID)
	if !exists {
		t.Fatalf("expected wearout alert to be created for disk with low life remaining")
	}

	if alert.Level != AlertLevelWarning {
		t.Errorf("expected warning alert level, got %s", alert.Level)
	}
	if alert.Type != "disk-wearout" {
		t.Errorf("expected type disk-wearout, got %s", alert.Type)
	}
	if alert.Value != 5 {
		t.Errorf("expected value 5, got %f", alert.Value)
	}
	if alert.Threshold != 10.0 {
		t.Errorf("expected threshold 10.0, got %f", alert.Threshold)
	}
	// Wearout is life remaining: the message must not read as 5% worn.
	if want := "SSD life remaining is 5%"; alert.Message != want {
		t.Errorf("message = %q, want %q", alert.Message, want)
	}
	if got := alert.Metadata["canonicalAlertKind"]; got != "severity-threshold" {
		t.Fatalf("canonicalAlertKind = %v, want severity-threshold", got)
	}
	if got := alert.Metadata["canonicalSpecID"]; got != "test-instance:pve-node1:disk:dev-nvme1n1-wearout" {
		t.Fatalf("canonicalSpecID = %v, want test-instance:pve-node1:disk:dev-nvme1n1-wearout", got)
	}
}

func TestCheckDiskHealthWearoutAlertUpdatesOnSubsequentChecks(t *testing.T) {
	m := newTestManager(t)
	m.ClearActiveAlerts()

	disk := proxmox.Disk{
		DevPath: "/dev/nvme2n1",
		Model:   "Kingston SA2000M8",
		Serial:  "50026B768A123456",
		Type:    "nvme",
		Health:  "PASSED",
		Wearout: 8,
		Size:    500107862016,
	}

	// First check creates alert
	m.CheckDiskHealth("test-instance", "pve-node1", disk)

	wearoutAlertID := "disk-wearout-test-instance-pve-node1-/dev/nvme2n1"
	m.mu.RLock()
	alert, exists := testLookupActiveAlert(t, m, wearoutAlertID)
	if !exists {
		m.mu.RUnlock()
		t.Fatalf("expected wearout alert to be created")
	}
	firstLastSeen := alert.LastSeen
	m.mu.RUnlock()

	// Wait a moment to ensure time difference
	time.Sleep(10 * time.Millisecond)

	// Wearout decreases further
	disk.Wearout = 6
	m.CheckDiskHealth("test-instance", "pve-node1", disk)

	m.mu.RLock()
	defer m.mu.RUnlock()

	alert, exists = testLookupActiveAlert(t, m, wearoutAlertID)
	if !exists {
		t.Fatalf("expected wearout alert to still exist")
	}

	if !alert.LastSeen.After(firstLastSeen) {
		t.Errorf("expected LastSeen to be updated, got %v (original: %v)", alert.LastSeen, firstLastSeen)
	}
	if alert.Value != 6 {
		t.Errorf("expected value to be updated to 6, got %f", alert.Value)
	}
	if want := "SSD life remaining is 6%"; alert.Message != want {
		t.Errorf("message = %q, want %q", alert.Message, want)
	}
}

// The physical-disk poller re-evaluates every disk each cycle (and mock mode
// on every alert tick), so a failed or worn disk must log at error/warn once,
// when its alert opens, and at debug on every later poll.
func TestCheckDiskHealthLogsAlertOpeningOnce(t *testing.T) {
	count := captureTestLogs(t)
	m := newTestManager(t)
	m.ClearActiveAlerts()

	// Exactly at the wearout threshold, which still alerts.
	disk := proxmox.Disk{
		DevPath: "/dev/sdf",
		Model:   "Crucial CT500MX500SSD1",
		Serial:  "2034E4A1B2C3",
		Type:    "ssd",
		Health:  "FAILED",
		Wearout: 10,
		Size:    500107862016,
	}
	const polls = 3
	for i := 0; i < polls; i++ {
		m.CheckDiskHealth("test-instance", "pve-node1", disk)
	}

	if got := count(zerolog.ErrorLevel, "Disk health alert created"); got != 1 {
		t.Errorf("error-level health log count after %d polls = %d, want 1", polls, got)
	}
	if got := count(zerolog.DebugLevel, "Disk health check still failing"); got != polls-1 {
		t.Errorf("debug-level health log count after %d polls = %d, want %d", polls, got, polls-1)
	}
	if got := count(zerolog.WarnLevel, "Disk wearout alert created"); got != 1 {
		t.Errorf("warn-level wearout log count after %d polls = %d, want 1", polls, got)
	}
	if got := count(zerolog.DebugLevel, "Disk life remaining still at or below wearout threshold"); got != polls-1 {
		t.Errorf("debug-level wearout log count after %d polls = %d, want %d", polls, got, polls-1)
	}

	// A disk that passes and then fails again opens a new alert, which logs
	// at error again.
	disk.Health = "PASSED"
	m.CheckDiskHealth("test-instance", "pve-node1", disk)
	disk.Health = "FAILED"
	m.CheckDiskHealth("test-instance", "pve-node1", disk)
	if got := count(zerolog.ErrorLevel, "Disk health alert created"); got != 2 {
		t.Errorf("error-level health log count after the disk failed again = %d, want 2", got)
	}
}

func TestCheckDiskHealthWearoutRecoveryAlertCleared(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	disk := proxmox.Disk{
		DevPath: "/dev/sdd",
		Model:   "ADATA SU800",
		Serial:  "2J012345678",
		Type:    "ssd",
		Health:  "PASSED",
		Wearout: 5,
		Size:    256060514304,
	}

	// First check creates wearout alert
	m.CheckDiskHealth("test-instance", "pve-node1", disk)

	wearoutAlertID := "disk-wearout-test-instance-pve-node1-/dev/sdd"
	m.mu.RLock()
	if !testHasActiveAlert(t, m, wearoutAlertID) {
		m.mu.RUnlock()
		t.Fatalf("expected wearout alert to be created")
	}
	m.mu.RUnlock()

	// Wearout recovers (replaced drive, or misread corrected)
	disk.Wearout = 95
	for range 2 {
		m.CheckDiskHealth("test-instance", "pve-node1", disk)
		if !testHasActiveAlert(t, m, wearoutAlertID) {
			t.Fatal("wearout alert resolved on an unconfirmed recovery reading")
		}
	}
	m.CheckDiskHealth("test-instance", "pve-node1", disk)

	m.mu.RLock()
	defer m.mu.RUnlock()
	if testHasActiveAlert(t, m, wearoutAlertID) {
		t.Fatalf("expected wearout alert to be cleared after recovery")
	}
}

func TestCheckDiskHealthEmptyOrUnknownHealthNoAlert(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	disk := proxmox.Disk{
		DevPath: "/dev/sde",
		Model:   "Generic USB Storage",
		Serial:  "USB123456",
		Type:    "hdd",
		Health:  "", // Empty health - SMART not supported
		Wearout: 0,
		Size:    128043712512,
	}

	healthAlertID := "disk-health-test-instance-pve-node1-/dev/sde"

	// Empty health should not create alert
	m.CheckDiskHealth("test-instance", "pve-node1", disk)

	m.mu.RLock()
	if testHasActiveAlert(t, m, healthAlertID) {
		m.mu.RUnlock()
		t.Fatalf("expected no health alert for disk with empty health status")
	}
	m.mu.RUnlock()

	// UNKNOWN health should not create alert
	disk.Health = "UNKNOWN"
	m.CheckDiskHealth("test-instance", "pve-node1", disk)

	m.mu.RLock()
	if testHasActiveAlert(t, m, healthAlertID) {
		m.mu.RUnlock()
		t.Fatalf("expected no health alert for disk with UNKNOWN health status")
	}
	m.mu.RUnlock()

	// Lowercase "unknown" should also not create alert (normalized to uppercase)
	disk.Health = "unknown"
	m.CheckDiskHealth("test-instance", "pve-node1", disk)

	m.mu.RLock()
	defer m.mu.RUnlock()
	if testHasActiveAlert(t, m, healthAlertID) {
		t.Fatalf("expected no health alert for disk with lowercase unknown health status")
	}
}

func TestCheckHostCreatesSMARTDiskHealthAlertForAgentOnlyHost(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()
	pending := int64(2)

	host := models.Host{
		ID:       "tower-host",
		Hostname: "tower",
		Sensors: models.HostSensorSummary{
			SMART: []models.HostDiskSMART{
				{
					Device: "/dev/sda",
					Model:  "Seagate IronWolf",
					Serial: "SERIAL-TOWER-1",
					Health: "PASSED",
					Attributes: &models.SMARTAttributes{
						PendingSectors: &pending,
					},
				},
			},
		},
	}

	m.CheckHost(host)

	m.mu.RLock()
	defer m.mu.RUnlock()

	alert, exists := testLookupActiveAlert(t, m, buildCanonicalStateID("agent:tower-host/disk:sda", "agent:tower-host/disk:sda-disk-health"))
	if !exists {
		t.Fatalf("expected SMART disk-health alert")
	}
	if alert.Type != "disk-health" {
		t.Fatalf("Type = %q, want disk-health", alert.Type)
	}
	if alert.Level != AlertLevelCritical {
		t.Fatalf("Level = %q, want %q", alert.Level, AlertLevelCritical)
	}
}

func TestCheckHostCreatesSMARTDiskWearoutAlertForAgentOnlyHost(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()
	used := 96

	host := models.Host{
		ID:       "tower-host",
		Hostname: "tower",
		Sensors: models.HostSensorSummary{
			SMART: []models.HostDiskSMART{
				{
					Device: "/dev/nvme0n1",
					Model:  "Samsung 970 EVO",
					Serial: "SERIAL-TOWER-2",
					Health: "PASSED",
					Attributes: &models.SMARTAttributes{
						PercentageUsed: &used,
					},
				},
			},
		},
	}

	m.CheckHost(host)

	m.mu.RLock()
	defer m.mu.RUnlock()

	alert, exists := testLookupActiveAlert(t, m, buildCanonicalStateID("agent:tower-host/disk:nvme0n1", "agent:tower-host/disk:nvme0n1-disk-wearout"))
	if !exists {
		t.Fatalf("expected SMART disk-wearout alert")
	}
	if alert.Type != "disk-wearout" {
		t.Fatalf("Type = %q, want disk-wearout", alert.Type)
	}
	if alert.Level != AlertLevelCritical {
		t.Fatalf("Level = %q, want %q", alert.Level, AlertLevelCritical)
	}
}

func TestCheckHostSMARTDiskHealthAnnotatesCanonicalSpecMetadata(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()
	pending := int64(2)

	host := models.Host{
		ID:       "tower-host",
		Hostname: "tower",
		Sensors: models.HostSensorSummary{
			SMART: []models.HostDiskSMART{
				{
					Device: "/dev/sda",
					Model:  "Seagate IronWolf",
					Serial: "SERIAL-TOWER-1",
					Health: "PASSED",
					Attributes: &models.SMARTAttributes{
						PendingSectors: &pending,
					},
				},
			},
		},
	}

	m.CheckHost(host)

	m.mu.RLock()
	alert := testRequireActiveAlert(t, m, buildCanonicalStateID("agent:tower-host/disk:sda", "agent:tower-host/disk:sda-disk-health"))
	m.mu.RUnlock()

	if alert == nil {
		t.Fatal("expected SMART disk-health alert")
	}
	if got := alert.Metadata["canonicalAlertKind"]; got != "health-assessment" {
		t.Fatalf("canonicalAlertKind = %v, want health-assessment", got)
	}
	if got := alert.Metadata["canonicalSpecID"]; got != "agent:tower-host/disk:sda-disk-health" {
		t.Fatalf("canonicalSpecID = %v, want agent:tower-host/disk:sda-disk-health", got)
	}
}

func TestCheckHostSMARTDiskAlertRequiresRelevantRecoveryEvidence(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	reallocated := int64(16)
	host := models.Host{
		ID:       "tower-host",
		Hostname: "tower",
		Sensors: models.HostSensorSummary{SMART: []models.HostDiskSMART{{
			Device: "/dev/sdc",
			Model:  "Seagate IronWolf",
			Serial: "SERIAL-TOWER-SDC",
			Health: "PASSED",
			Attributes: &models.SMARTAttributes{
				ReallocatedSectors: &reallocated,
			},
		}}},
	}
	alertID := buildCanonicalStateID("agent:tower-host/disk:sdc", "agent:tower-host/disk:sdc-disk-health")

	m.CheckHost(host)
	fired := testRequireActiveAlert(t, m, alertID)
	originalStart := fired.StartTime
	if codes, ok := fired.Metadata["riskCodes"].([]string); !ok || !reflect.DeepEqual(codes, []string{"reallocated_sectors"}) {
		t.Fatalf("riskCodes = %#v, want reallocated_sectors", fired.Metadata["riskCodes"])
	}
	if got := len(m.historyManager.GetAllHistory(1000)); got != 1 {
		t.Fatalf("history entries after fire = %d, want 1", got)
	}

	host.Sensors.SMART[0].Standby = true
	host.Sensors.SMART[0].Health = "UNKNOWN"
	host.Sensors.SMART[0].Attributes = nil
	m.CheckHost(host)

	held := testRequireActiveAlert(t, m, alertID)
	if !held.StartTime.Equal(originalStart) {
		t.Fatalf("standby report changed alert start from %v to %v", originalStart, held.StartTime)
	}
	if _, resolved := testLookupResolvedAlert(t, m, alertID); resolved {
		t.Fatal("standby report must not resolve the SMART alert")
	}

	// Waking the disk but omitting the counter that raised the alert is still
	// insufficient recovery evidence for that specific rule.
	host.Sensors.SMART[0].Standby = false
	host.Sensors.SMART[0].Health = "PASSED"
	host.Sensors.SMART[0].Attributes = &models.SMARTAttributes{}
	m.CheckHost(host)
	if !testHasActiveAlert(t, m, alertID) {
		t.Fatal("missing reallocated-sector evidence must hold the SMART alert")
	}

	zero := int64(0)
	host.Sensors.SMART[0].Attributes.ReallocatedSectors = &zero
	m.CheckHost(host)
	if testHasActiveAlert(t, m, alertID) {
		t.Fatal("authoritative zero reallocated sectors should resolve the SMART alert")
	}
	if _, resolved := testLookupResolvedAlert(t, m, alertID); !resolved {
		t.Fatal("expected resolved SMART alert after authoritative healthy evidence")
	}
	if got := len(m.historyManager.GetAllHistory(1000)); got != 1 {
		t.Fatalf("history entries after recovery = %d, want one occurrence", got)
	}
}

func TestCheckHostSkipsSMARTDiskRiskAlertsWhenLinkedToProxmoxNode(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()
	pending := int64(2)

	host := models.Host{
		ID:           "tower-host",
		Hostname:     "tower",
		LinkedNodeID: "pve-node-1",
		Sensors: models.HostSensorSummary{
			SMART: []models.HostDiskSMART{
				{
					Device: "/dev/sda",
					Model:  "Seagate IronWolf",
					Serial: "SERIAL-TOWER-1",
					Health: "PASSED",
					Attributes: &models.SMARTAttributes{
						PendingSectors: &pending,
					},
				},
			},
		},
	}

	m.CheckHost(host)

	m.mu.RLock()
	defer m.mu.RUnlock()
	if testHasActiveAlert(t, m, "host-tower-host-disk-health-sda") {
		t.Fatalf("expected no SMART disk-health alert for linked Proxmox host")
	}
}

// With disk monitoring off on the Proxmox connection no disk poll evaluates the
// node's disks, so the linked agent's SMART report has to raise the alert that
// matches the risk shown for the disk.
func TestCheckHostAlertsOnLinkedNodeDisksProxmoxDoesNotPoll(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()
	unpolled := true
	m.SetNodeDisksUnpolledResolver(func(nodeID string) bool { return unpolled && nodeID == "pve-node-1" })
	used := 113

	host := models.Host{
		ID:           "tower-host",
		Hostname:     "tower",
		LinkedNodeID: "pve-node-1",
		Sensors: models.HostSensorSummary{SMART: []models.HostDiskSMART{{
			Device:     "/dev/nvme0n1",
			Type:       "nvme",
			Serial:     "SERIAL-1",
			Health:     "PASSED",
			Attributes: &models.SMARTAttributes{PercentageUsed: &used},
		}}},
	}
	wearAlerts := func() []Alert {
		var found []Alert
		for _, alert := range m.GetActiveAlerts() {
			if alert.Type == "disk-wearout" {
				found = append(found, alert)
			}
		}
		return found
	}

	m.CheckHost(host)
	m.CheckHost(host)
	if got := wearAlerts(); len(got) != 1 || got[0].Level != AlertLevelCritical {
		t.Fatalf("wear alerts = %+v, want one critical alert that stays open", got)
	}

	// Switched back on, the disk poll owns the disk and the agent's goes.
	unpolled = false
	m.CheckHost(host)
	if got := wearAlerts(); len(got) != 0 {
		t.Fatalf("wear alerts = %+v, want none once Proxmox polls the disk", got)
	}
}

func TestCheckHostCreatesUnraidStorageTopologyAlert(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	host := models.Host{
		ID:       "tower-host",
		Hostname: "tower",
		Unraid: &models.HostUnraidStorage{
			ArrayStarted: true,
			Disks: []models.HostUnraidDisk{
				{Name: "parity", Role: "parity", Status: "disabled"},
				{Name: "disk1", Role: "data", Status: "online"},
			},
		},
	}

	m.CheckHost(host)

	m.mu.RLock()
	defer m.mu.RUnlock()

	alert, exists := testLookupActiveAlert(t, m, buildCanonicalStateID("agent:tower-host/storage:unraid-array", "agent:tower-host/storage:unraid-array-health"))
	if !exists {
		t.Fatalf("expected unraid storage-topology alert")
	}
	if alert.Type != "storage-topology" {
		t.Fatalf("Type = %q, want storage-topology", alert.Type)
	}
	if alert.Level != AlertLevelCritical {
		t.Fatalf("Level = %q, want %q", alert.Level, AlertLevelCritical)
	}
}

func TestCheckHostClearsUnraidStorageTopologyAlertOnRecovery(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	host := models.Host{
		ID:       "tower-host",
		Hostname: "tower",
		Unraid: &models.HostUnraidStorage{
			ArrayStarted: true,
			Disks: []models.HostUnraidDisk{
				{Name: "parity", Role: "parity", Status: "disabled"},
				{Name: "disk1", Role: "data", Status: "online"},
			},
		},
	}
	m.CheckHost(host)

	host.Unraid.Disks[0].Status = "online"
	m.CheckHost(host)

	m.mu.RLock()
	defer m.mu.RUnlock()
	if testHasActiveAlert(t, m, buildCanonicalStateID("agent:tower-host/storage:unraid-array", "agent:tower-host/storage:unraid-array-health")) {
		t.Fatalf("expected unraid storage-topology alert to clear on recovery")
	}
}

func TestCheckHostUnraidStorageAnnotatesCanonicalSpecMetadata(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	host := models.Host{
		ID:       "tower-host",
		Hostname: "tower",
		Unraid: &models.HostUnraidStorage{
			ArrayStarted: true,
			Disks: []models.HostUnraidDisk{
				{Name: "parity", Role: "parity", Status: "disabled"},
				{Name: "disk1", Role: "data", Status: "online"},
			},
		},
	}

	m.CheckHost(host)

	m.mu.RLock()
	alert := testRequireActiveAlert(t, m, buildCanonicalStateID("agent:tower-host/storage:unraid-array", "agent:tower-host/storage:unraid-array-health"))
	m.mu.RUnlock()

	if alert == nil {
		t.Fatal("expected unraid storage-topology alert")
	}
	if got := alert.Metadata["canonicalAlertKind"]; got != "health-assessment" {
		t.Fatalf("canonicalAlertKind = %v, want health-assessment", got)
	}
	if got := alert.Metadata["canonicalSpecID"]; got != "agent:tower-host/storage:unraid-array-health" {
		t.Fatalf("canonicalSpecID = %v, want agent:tower-host/storage:unraid-array-health", got)
	}
}

func TestDisableAllStorageClearsExistingAlerts(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	storageID := "local-lvm"

	// Start with configuration that allows storage alerts
	initialConfig := AlertConfig{
		Enabled:           true,
		DisableAllStorage: false,
		StorageDefault:    HysteresisThreshold{Trigger: 80, Clear: 75},
		TimeThresholds:    map[string]int{},
		NodeDefaults: ThresholdConfig{
			CPU:    &HysteresisThreshold{Trigger: 80, Clear: 75},
			Memory: &HysteresisThreshold{Trigger: 85, Clear: 80},
			Disk:   &HysteresisThreshold{Trigger: 90, Clear: 85},
		},
		GuestDefaults: ThresholdConfig{
			CPU: &HysteresisThreshold{Trigger: 80, Clear: 75},
		},
		Overrides: make(map[string]ThresholdConfig),
	}
	m.UpdateConfig(initialConfig)
	m.mu.Lock()
	m.config.TimeThresholds = map[string]int{}
	m.config.ActivationState = ActivationActive
	m.mu.Unlock()

	var dispatched []*Alert
	done := make(chan struct{}, 1)
	var resolved []string
	resolvedDone := make(chan struct{}, 1)
	m.SetAlertCallback(func(alert *Alert) {
		dispatched = append(dispatched, alert)
		select {
		case done <- struct{}{}:
		default:
		}
	})
	m.SetResolvedCallback(func(alertID string) {
		resolved = append(resolved, alertID)
		select {
		case resolvedDone <- struct{}{}:
		default:
		}
	})

	storage := models.Storage{
		Total:  1000,
		Used:   900,
		Free:   100,
		ID:     storageID,
		Name:   "local-lvm",
		Usage:  90.0,
		Status: "available",
	}

	// Initial check should trigger an alert
	m.CheckStorage(storage)
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("did not receive initial alert dispatch")
	}
	if len(dispatched) != 1 {
		t.Fatalf("expected 1 alert before disabling storage, got %d", len(dispatched))
	}

	// Apply config with DisableAllStorage enabled
	disabledConfig := initialConfig
	disabledConfig.DisableAllStorage = true
	m.UpdateConfig(disabledConfig)
	m.mu.Lock()
	m.config.TimeThresholds = map[string]int{}
	m.config.ActivationState = ActivationActive
	m.mu.Unlock()

	// Clear dispatched slice to capture only post-disable notifications
	dispatched = dispatched[:0]
	done = make(chan struct{}, 1)

	// Re-run CheckStorage with high usage; no alert should be dispatched
	m.CheckStorage(storage)
	select {
	case <-done:
		t.Fatalf("expected no alerts after disabling all storage, but callback fired")
	case <-time.After(100 * time.Millisecond):
		// No callback fired as expected
	}

	// Active alerts should be cleared by reevaluateActiveAlertsLocked
	m.mu.RLock()
	activeCount := len(m.activeAlerts)
	m.mu.RUnlock()
	if activeCount != 0 {
		t.Fatalf("expected active alerts to be cleared after disabling all storage, got %d", activeCount)
	}

	// Resolved callback should have fired
	select {
	case <-resolvedDone:
	case <-time.After(10 * time.Second):
		t.Fatalf("expected resolved callback to fire after disabling all storage")
	}
	expectedResolvedID := canonicalMetricStateID(storageID, "usage")
	if len(resolved) != 1 || resolved[0] != expectedResolvedID {
		t.Fatalf("expected resolved callback for %s, got %v", expectedResolvedID, resolved)
	}

	// Pending alert should be cleared
	m.mu.RLock()
	isPending := testCoreIsPending(m, storageID, canonicalMetricSpecID(storageID, "usage"))
	m.mu.RUnlock()
	if isPending {
		t.Fatalf("expected pending alert entry to be cleared after disabling all storage")
	}
}

func TestUpdateConfigPreservesZeroDockerThresholds(t *testing.T) {
	t.Parallel()
	t.Helper()

	m := newTestManager(t)
	config := m.GetConfig()
	config.DockerDefaults.Memory = HysteresisThreshold{Trigger: 0, Clear: 0}

	m.UpdateConfig(config)

	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.config.DockerDefaults.Memory.Trigger != 0 {
		t.Fatalf("expected docker memory trigger to remain 0 when disabled, got %.1f", m.config.DockerDefaults.Memory.Trigger)
	}
	if m.config.DockerDefaults.Memory.Clear != 0 {
		t.Fatalf("expected docker memory clear to remain 0 when disabled, got %.1f", m.config.DockerDefaults.Memory.Clear)
	}
}

func TestReevaluateClearsDockerContainerAlertWhenOverrideDisabled(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	resourceID := "docker:host-1/container-1"
	alertID := canonicalMetricStateID(resourceID, "memory")

	resolved := make(chan string, 1)
	m.SetResolvedCallback(func(id string) {
		resolved <- id
	})

	m.mu.Lock()
	_, alert := testNewCanonicalAlert(resourceID, canonicalMetricSpecID(resourceID, "memory"), string(alertspecs.AlertSpecKindMetricThreshold), "memory")
	alert.ResourceName = "qbittorrent"
	alert.Instance = "Docker"
	alert.Metadata = map[string]interface{}{"resourceType": "app-container"}
	alert.Threshold = 80
	alert.Value = 90
	m.setActiveAlertNoLock(alertID, alert)
	m.mu.Unlock()

	config := m.GetConfig()
	config.Overrides = map[string]ThresholdConfig{
		resourceID: {
			Disabled: true,
		},
	}
	config.ActivationState = ActivationActive

	m.UpdateConfig(config)

	select {
	case got := <-resolved:
		if got != alertID {
			t.Fatalf("resolved callback fired for unexpected alert %s", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("expected alert to be resolved when docker container override is disabled")
	}

	m.mu.RLock()
	_, exists := testLookupActiveAlert(t, m, alertID)
	m.mu.RUnlock()
	if exists {
		t.Fatalf("expected docker container alert to be cleared when override is disabled")
	}
}

func TestUpdateConfigPreservesAcknowledgedProviderIncident(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	resourceID := "truenas:system-1:app-container:plex"
	alertID := resourceID + "::resource-incident"
	ackTime := time.Now().Add(-time.Minute).UTC()
	alert := &Alert{
		ID:           alertID,
		Type:         "resource-incident",
		Level:        AlertLevelCritical,
		ResourceID:   resourceID,
		ResourceName: "plex",
		Node:         "truenas-1",
		Instance:     "TrueNAS",
		Message:      "Container permissions need attention",
		StartTime:    time.Now().Add(-10 * time.Minute),
		LastSeen:     time.Now(),
		Acknowledged: true,
		AckTime:      &ackTime,
		AckUser:      "operator",
		Metadata: map[string]interface{}{
			"resourceType": "app-container",
			"provider":     "truenas",
		},
	}

	resolved := make(chan string, 1)
	m.SetResolvedCallback(func(id string) {
		resolved <- id
	})

	m.mu.Lock()
	m.setActiveAlertNoLock(alertID, alert)
	m.mu.Unlock()

	config := m.GetConfig()
	config.Schedule.Cooldown++
	m.UpdateConfig(config)

	m.mu.RLock()
	_, retained := testLookupActiveAlert(t, m, alertID)
	retainedAlert := m.activeAlerts[alertID]
	m.mu.RUnlock()

	if !retained {
		t.Fatalf("provider incident was resolved by an unrelated config save")
	}
	if retainedAlert == nil || !retainedAlert.Acknowledged || retainedAlert.AckUser != "operator" || retainedAlert.AckTime == nil || !retainedAlert.AckTime.Equal(ackTime) {
		t.Fatalf("acknowledgement state was not preserved: %#v", retainedAlert)
	}

	select {
	case id := <-resolved:
		t.Fatalf("resolved callback fired for retained provider incident %q", id)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestReevaluateClearsDockerContainerAlertWhenIgnoredPrefixAdded(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	resourceID := "docker:host-2/container-abc123"
	alertID := canonicalMetricStateID(resourceID, "cpu")

	resolved := make(chan string, 1)
	m.SetResolvedCallback(func(id string) {
		resolved <- id
	})

	m.mu.Lock()
	_, alert := testNewCanonicalAlert(resourceID, canonicalMetricSpecID(resourceID, "cpu"), string(alertspecs.AlertSpecKindMetricThreshold), "cpu")
	alert.ResourceName = "qbittorrentvpn"
	alert.Instance = "Docker"
	alert.Metadata = map[string]interface{}{
		"resourceType":  "app-container",
		"containerId":   "abc123",
		"containerName": "qbittorrentvpn",
	}
	alert.Threshold = 80
	alert.Value = 95
	m.setActiveAlertNoLock(alertID, alert)
	m.mu.Unlock()

	config := m.GetConfig()
	config.DockerIgnoredContainerPrefixes = []string{"qbit"}
	config.ActivationState = ActivationActive

	m.UpdateConfig(config)

	select {
	case got := <-resolved:
		if got != alertID {
			t.Fatalf("resolved callback fired for unexpected alert %s", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("expected alert to be resolved after adding ignored prefix")
	}

	m.mu.RLock()
	_, exists := testLookupActiveAlert(t, m, alertID)
	m.mu.RUnlock()
	if exists {
		t.Fatalf("expected docker container alert to be cleared when ignored prefix is configured")
	}
}

func TestBuildGuestKey(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	tests := []struct {
		name     string
		instance string
		node     string
		vmID     int
		want     string
	}{
		{
			name:     "different instance and node",
			instance: "cluster-1",
			node:     "pve-node",
			vmID:     100,
			want:     "cluster-1:pve-node:100",
		},
		{
			name:     "same instance and node",
			instance: "pve-node",
			node:     "pve-node",
			vmID:     200,
			want:     "pve-node:pve-node:200",
		},
		{
			name:     "empty instance uses node",
			instance: "",
			node:     "pve-node",
			vmID:     300,
			want:     "pve-node:pve-node:300",
		},
		{
			name:     "whitespace instance uses node",
			instance: "   ",
			node:     "pve-node",
			vmID:     400,
			want:     "pve-node:pve-node:400",
		},
		{
			name:     "instance with whitespace trimmed",
			instance: "  cluster-1  ",
			node:     "pve-node",
			vmID:     500,
			want:     "cluster-1:pve-node:500",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// t.Parallel()
			got := BuildGuestKey(tt.instance, tt.node, tt.vmID)
			if got != tt.want {
				t.Errorf("BuildGuestKey(%q, %q, %d) = %q, want %q", tt.instance, tt.node, tt.vmID, got, tt.want)
			}
		})
	}
}

func TestCheckFlapping(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	tests := []struct {
		name              string
		flappingEnabled   bool
		threshold         int
		windowSeconds     int
		cooldownMinutes   int
		historyEntries    int // number of state changes to simulate before the test call
		expectFlapping    bool
		expectNewFlapping bool // should this trigger a new flapping detection (vs already flapping)
	}{
		{
			name:            "disabled returns false",
			flappingEnabled: false,
			threshold:       5,
			windowSeconds:   300,
			historyEntries:  10, // way over threshold
			expectFlapping:  false,
		},
		{
			name:            "below threshold returns false",
			flappingEnabled: true,
			threshold:       5,
			windowSeconds:   300,
			historyEntries:  2, // only 2 + 1 (test call) = 3 < 5
			expectFlapping:  false,
		},
		{
			name:              "at threshold triggers new flapping",
			flappingEnabled:   true,
			threshold:         5,
			windowSeconds:     300,
			cooldownMinutes:   15,
			historyEntries:    4, // 4 + 1 (test call) = 5 == threshold
			expectFlapping:    true,
			expectNewFlapping: true,
		},
		{
			name:              "above threshold triggers flapping",
			flappingEnabled:   true,
			threshold:         5,
			windowSeconds:     300,
			cooldownMinutes:   15,
			historyEntries:    6, // 6 + 1 = 7 > 5
			expectFlapping:    true,
			expectNewFlapping: true,
		},
		{
			name:            "single state change below threshold",
			flappingEnabled: true,
			threshold:       5,
			windowSeconds:   300,
			historyEntries:  0, // only the test call = 1 < 5
			expectFlapping:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// t.Parallel()

			m := newTestManager(t)

			// Configure flapping settings
			m.mu.Lock()
			m.config.FlappingEnabled = tt.flappingEnabled
			m.config.FlappingThreshold = tt.threshold
			m.config.FlappingWindowSeconds = tt.windowSeconds
			m.config.FlappingCooldownMinutes = tt.cooldownMinutes

			alertID := "test-alert-" + tt.name

			// Add history entries within the time window
			now := time.Now()
			for i := 0; i < tt.historyEntries; i++ {
				m.flappingHistory[alertID] = append(m.flappingHistory[alertID], now.Add(-time.Duration(i)*time.Second))
			}
			m.mu.Unlock()

			// Call checkFlappingLocked
			m.mu.Lock()
			result, _ := m.checkFlappingLocked(alertID)
			m.mu.Unlock()

			if result != tt.expectFlapping {
				t.Errorf("checkFlappingLocked() = %v, want %v", result, tt.expectFlapping)
			}

			// Check if flapping was newly detected
			m.mu.RLock()
			isFlappingActive := m.flappingActive[alertID]
			_, hasSuppression := m.suppressedUntil[alertID]
			m.mu.RUnlock()

			if tt.expectNewFlapping {
				if !isFlappingActive {
					t.Errorf("expected flappingActive[%s] to be true", alertID)
				}
				if !hasSuppression {
					t.Errorf("expected suppressedUntil[%s] to be set", alertID)
				}
			}
		})
	}
}

func TestCheckFlappingAlreadyFlapping(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	m := newTestManager(t)

	alertID := "already-flapping-alert"

	m.mu.Lock()
	m.config.FlappingEnabled = true
	m.config.FlappingThreshold = 3
	m.config.FlappingWindowSeconds = 300
	m.config.FlappingCooldownMinutes = 15

	// Pre-set flapping state
	m.flappingActive[alertID] = true
	existingSuppression := time.Now().Add(10 * time.Minute)
	m.suppressedUntil[alertID] = existingSuppression

	// Add history to exceed threshold
	now := time.Now()
	m.flappingHistory[alertID] = []time.Time{
		now.Add(-10 * time.Second),
		now.Add(-5 * time.Second),
	}
	m.mu.Unlock()

	// Call checkFlappingLocked - should return true but NOT update suppression
	m.mu.Lock()
	result, _ := m.checkFlappingLocked(alertID)
	m.mu.Unlock()

	if !result {
		t.Errorf("checkFlappingLocked() = false, want true for already flapping alert")
	}

	// Verify suppression time was NOT updated (existing suppression should remain)
	m.mu.RLock()
	currentSuppression := m.suppressedUntil[alertID]
	m.mu.RUnlock()

	if !currentSuppression.Equal(existingSuppression) {
		t.Errorf("suppressedUntil was updated from %v to %v; should remain unchanged for already-flapping alert",
			existingSuppression, currentSuppression)
	}
}

func TestCheckFlappingWindowExpiry(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	m := newTestManager(t)

	alertID := "window-expiry-alert"

	m.mu.Lock()
	m.config.FlappingEnabled = true
	m.config.FlappingThreshold = 3
	m.config.FlappingWindowSeconds = 60 // 1 minute window

	// Add old history entries outside the window
	now := time.Now()
	m.flappingHistory[alertID] = []time.Time{
		now.Add(-5 * time.Minute), // outside 1 minute window
		now.Add(-4 * time.Minute), // outside 1 minute window
		now.Add(-3 * time.Minute), // outside 1 minute window
		now.Add(-2 * time.Minute), // outside 1 minute window
	}
	m.mu.Unlock()

	// Call checkFlappingLocked - old entries should be pruned
	m.mu.Lock()
	result, _ := m.checkFlappingLocked(alertID)
	historyLen := len(m.flappingHistory[alertID])
	m.mu.Unlock()

	if result {
		t.Errorf("checkFlappingLocked() = true, want false (old entries should be pruned)")
	}

	// Only the current call should remain in history
	if historyLen != 1 {
		t.Errorf("history length = %d, want 1 (old entries should be pruned)", historyLen)
	}
}

func TestGetGlobalMetricTimeThreshold(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	tests := []struct {
		name                 string
		metricTimeThresholds map[string]map[string]int
		metricType           string
		wantDelay            int
		wantFound            bool
	}{
		{
			name:                 "empty MetricTimeThresholds returns false",
			metricTimeThresholds: nil,
			metricType:           "cpu",
			wantDelay:            0,
			wantFound:            false,
		},
		{
			name:                 "no all key returns false",
			metricTimeThresholds: map[string]map[string]int{"specific": {"cpu": 60}},
			metricType:           "cpu",
			wantDelay:            0,
			wantFound:            false,
		},
		{
			name:                 "empty all map returns false",
			metricTimeThresholds: map[string]map[string]int{"all": {}},
			metricType:           "cpu",
			wantDelay:            0,
			wantFound:            false,
		},
		{
			name:                 "empty metricType returns false",
			metricTimeThresholds: map[string]map[string]int{"all": {"cpu": 60}},
			metricType:           "",
			wantDelay:            0,
			wantFound:            false,
		},
		{
			name:                 "whitespace metricType returns false",
			metricTimeThresholds: map[string]map[string]int{"all": {"cpu": 60}},
			metricType:           "   ",
			wantDelay:            0,
			wantFound:            false,
		},
		{
			name:                 "direct metric match",
			metricTimeThresholds: map[string]map[string]int{"all": {"cpu": 120, "memory": 90}},
			metricType:           "cpu",
			wantDelay:            120,
			wantFound:            true,
		},
		{
			name:                 "metric match case insensitive",
			metricTimeThresholds: map[string]map[string]int{"all": {"cpu": 120}},
			metricType:           "CPU",
			wantDelay:            120,
			wantFound:            true,
		},
		{
			name:                 "metric match with whitespace",
			metricTimeThresholds: map[string]map[string]int{"all": {"cpu": 120}},
			metricType:           "  cpu  ",
			wantDelay:            120,
			wantFound:            true,
		},
		{
			name:                 "default fallback",
			metricTimeThresholds: map[string]map[string]int{"all": {"default": 30}},
			metricType:           "unknown",
			wantDelay:            30,
			wantFound:            true,
		},
		{
			name:                 "_default fallback",
			metricTimeThresholds: map[string]map[string]int{"all": {"_default": 45}},
			metricType:           "unknown",
			wantDelay:            45,
			wantFound:            true,
		},
		{
			name:                 "wildcard fallback",
			metricTimeThresholds: map[string]map[string]int{"all": {"*": 15}},
			metricType:           "unknown",
			wantDelay:            15,
			wantFound:            true,
		},
		{
			name:                 "direct match takes precedence over default",
			metricTimeThresholds: map[string]map[string]int{"all": {"cpu": 120, "default": 30}},
			metricType:           "cpu",
			wantDelay:            120,
			wantFound:            true,
		},
		{
			name:                 "no match and no fallback returns false",
			metricTimeThresholds: map[string]map[string]int{"all": {"cpu": 120, "memory": 90}},
			metricType:           "disk",
			wantDelay:            0,
			wantFound:            false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// t.Parallel()

			m := newTestManager(t)
			m.mu.Lock()
			m.config.MetricTimeThresholds = tt.metricTimeThresholds
			m.mu.Unlock()

			m.mu.RLock()
			gotDelay, gotFound := m.getGlobalMetricTimeThreshold(tt.metricType)
			m.mu.RUnlock()

			if gotDelay != tt.wantDelay {
				t.Errorf("getGlobalMetricTimeThreshold() delay = %d, want %d", gotDelay, tt.wantDelay)
			}
			if gotFound != tt.wantFound {
				t.Errorf("getGlobalMetricTimeThreshold() found = %v, want %v", gotFound, tt.wantFound)
			}
		})
	}
}

func TestGetBaseTimeThreshold(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	tests := []struct {
		name           string
		timeThresholds map[string]int
		resourceType   string
		wantDelay      int
		wantFound      bool
	}{
		{
			name:           "nil TimeThresholds returns no fallback delay",
			timeThresholds: nil,
			resourceType:   "guest",
			wantDelay:      0,
			wantFound:      false,
		},
		{
			name:           "direct resource type match",
			timeThresholds: map[string]int{"guest": 120, "node": 90},
			resourceType:   "guest",
			wantDelay:      120,
			wantFound:      true,
		},
		{
			name:           "canonical key match for vm",
			timeThresholds: map[string]int{"guest": 120},
			resourceType:   "vm",
			wantDelay:      120,
			wantFound:      true,
		},
		{
			name:           "canonical key match for system-container",
			timeThresholds: map[string]int{"guest": 120},
			resourceType:   "system-container",
			wantDelay:      120,
			wantFound:      true,
		},
		{
			name:           "legacy container type no longer aliases to guest",
			timeThresholds: map[string]int{"guest": 120},
			resourceType:   "container",
			wantDelay:      0,
			wantFound:      false,
		},
		{
			name:           "all fallback when no specific match",
			timeThresholds: map[string]int{"all": 45},
			resourceType:   "storage",
			wantDelay:      45,
			wantFound:      false, // "all" returns found=false
		},
		{
			name:           "specific match takes precedence over all",
			timeThresholds: map[string]int{"storage": 30, "all": 45},
			resourceType:   "storage",
			wantDelay:      30,
			wantFound:      true,
		},
		{
			name:           "no match and no all returns no fallback delay",
			timeThresholds: map[string]int{"guest": 120},
			resourceType:   "storage",
			wantDelay:      0,
			wantFound:      false,
		},
		{
			name:           "empty TimeThresholds returns no fallback delay",
			timeThresholds: map[string]int{},
			resourceType:   "guest",
			wantDelay:      0,
			wantFound:      false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// t.Parallel()

			m := newTestManager(t)
			m.mu.Lock()
			m.config.TimeThresholds = tt.timeThresholds
			m.mu.Unlock()

			m.mu.RLock()
			gotDelay, gotFound := m.getBaseTimeThreshold(tt.resourceType)
			m.mu.RUnlock()

			if gotDelay != tt.wantDelay {
				t.Errorf("getBaseTimeThreshold() delay = %d, want %d", gotDelay, tt.wantDelay)
			}
			if gotFound != tt.wantFound {
				t.Errorf("getBaseTimeThreshold() found = %v, want %v", gotFound, tt.wantFound)
			}
		})
	}
}

func TestGetMetricTimeThreshold(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	tests := []struct {
		name                 string
		metricTimeThresholds map[string]map[string]int
		resourceType         string
		metricType           string
		wantDelay            int
		wantFound            bool
	}{
		{
			name:                 "empty MetricTimeThresholds returns false",
			metricTimeThresholds: nil,
			resourceType:         "guest",
			metricType:           "cpu",
			wantDelay:            0,
			wantFound:            false,
		},
		{
			name:                 "empty metricType returns false",
			metricTimeThresholds: map[string]map[string]int{"guest": {"cpu": 60}},
			resourceType:         "guest",
			metricType:           "",
			wantDelay:            0,
			wantFound:            false,
		},
		{
			name:                 "whitespace metricType returns false",
			metricTimeThresholds: map[string]map[string]int{"guest": {"cpu": 60}},
			resourceType:         "guest",
			metricType:           "   ",
			wantDelay:            0,
			wantFound:            false,
		},
		{
			name:                 "direct match on resourceType and metricType",
			metricTimeThresholds: map[string]map[string]int{"guest": {"cpu": 120, "memory": 90}},
			resourceType:         "guest",
			metricType:           "cpu",
			wantDelay:            120,
			wantFound:            true,
		},
		{
			name:                 "canonical key match vm to guest",
			metricTimeThresholds: map[string]map[string]int{"guest": {"cpu": 120}},
			resourceType:         "vm",
			metricType:           "cpu",
			wantDelay:            120,
			wantFound:            true,
		},
		{
			name:                 "canonical key match system-container to guest",
			metricTimeThresholds: map[string]map[string]int{"guest": {"memory": 90}},
			resourceType:         "system-container",
			metricType:           "memory",
			wantDelay:            90,
			wantFound:            true,
		},
		{
			name:                 "legacy container type no longer aliases to guest",
			metricTimeThresholds: map[string]map[string]int{"guest": {"memory": 90}},
			resourceType:         "container",
			metricType:           "memory",
			wantDelay:            0,
			wantFound:            false,
		},
		{
			name:                 "default fallback within resourceType",
			metricTimeThresholds: map[string]map[string]int{"guest": {"default": 30}},
			resourceType:         "guest",
			metricType:           "unknown",
			wantDelay:            30,
			wantFound:            true,
		},
		{
			name:                 "_default fallback within resourceType",
			metricTimeThresholds: map[string]map[string]int{"guest": {"_default": 45}},
			resourceType:         "guest",
			metricType:           "unknown",
			wantDelay:            45,
			wantFound:            true,
		},
		{
			name:                 "wildcard fallback within resourceType",
			metricTimeThresholds: map[string]map[string]int{"guest": {"*": 15}},
			resourceType:         "guest",
			metricType:           "unknown",
			wantDelay:            15,
			wantFound:            true,
		},
		{
			name:                 "direct match takes precedence over default",
			metricTimeThresholds: map[string]map[string]int{"guest": {"cpu": 120, "default": 30}},
			resourceType:         "guest",
			metricType:           "cpu",
			wantDelay:            120,
			wantFound:            true,
		},
		{
			name:                 "no match for resourceType returns false",
			metricTimeThresholds: map[string]map[string]int{"node": {"cpu": 60}},
			resourceType:         "guest",
			metricType:           "cpu",
			wantDelay:            0,
			wantFound:            false,
		},
		{
			name:                 "empty perType map skipped",
			metricTimeThresholds: map[string]map[string]int{"guest": {}},
			resourceType:         "guest",
			metricType:           "cpu",
			wantDelay:            0,
			wantFound:            false,
		},
		{
			name:                 "metricType case insensitive",
			metricTimeThresholds: map[string]map[string]int{"guest": {"cpu": 120}},
			resourceType:         "guest",
			metricType:           "CPU",
			wantDelay:            120,
			wantFound:            true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// t.Parallel()

			m := newTestManager(t)
			m.mu.Lock()
			m.config.MetricTimeThresholds = tt.metricTimeThresholds
			m.mu.Unlock()

			m.mu.RLock()
			gotDelay, gotFound := m.getMetricTimeThreshold(tt.resourceType, tt.metricType)
			m.mu.RUnlock()

			if gotDelay != tt.wantDelay {
				t.Errorf("getMetricTimeThreshold() delay = %d, want %d", gotDelay, tt.wantDelay)
			}
			if gotFound != tt.wantFound {
				t.Errorf("getMetricTimeThreshold() found = %v, want %v", gotFound, tt.wantFound)
			}
		})
	}
}

func TestCheckRateLimit(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("no rate limit when MaxAlertsHour is zero", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.ActivationState = ActivationActive
		m.config.Schedule.MaxAlertsHour = 0
		m.mu.Unlock()

		m.mu.Lock()
		result := m.checkRateLimit("test-alert")
		m.mu.Unlock()

		if !result {
			t.Errorf("checkRateLimit() = false, want true when MaxAlertsHour is 0")
		}
	})

	t.Run("no rate limit when MaxAlertsHour is negative", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.ActivationState = ActivationActive
		m.config.Schedule.MaxAlertsHour = -1
		m.mu.Unlock()

		m.mu.Lock()
		result := m.checkRateLimit("test-alert")
		m.mu.Unlock()

		if !result {
			t.Errorf("checkRateLimit() = false, want true when MaxAlertsHour is negative")
		}
	})

	t.Run("allows alerts under rate limit", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.ActivationState = ActivationActive
		m.config.Schedule.MaxAlertsHour = 5
		m.mu.Unlock()

		// First 5 alerts should be allowed
		for i := 0; i < 5; i++ {
			m.mu.Lock()
			result := m.checkRateLimit("test-alert")
			m.mu.Unlock()

			if !result {
				t.Errorf("checkRateLimit() call %d = false, want true (under limit)", i+1)
			}
		}
	})

	t.Run("blocks alerts at rate limit", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.ActivationState = ActivationActive
		m.config.Schedule.MaxAlertsHour = 3
		m.mu.Unlock()

		// Use up the rate limit
		for i := 0; i < 3; i++ {
			m.mu.Lock()
			_ = m.checkRateLimit("test-alert")
			m.mu.Unlock()
		}

		// Fourth alert should be blocked
		m.mu.Lock()
		result := m.checkRateLimit("test-alert")
		m.mu.Unlock()

		if result {
			t.Errorf("checkRateLimit() = true, want false (at rate limit)")
		}
	})

	t.Run("different alert IDs have separate limits", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.ActivationState = ActivationActive
		m.config.Schedule.MaxAlertsHour = 2
		m.mu.Unlock()

		// Use up limit for alert-1
		for i := 0; i < 2; i++ {
			m.mu.Lock()
			_ = m.checkRateLimit("alert-1")
			m.mu.Unlock()
		}

		// alert-2 should still be allowed
		m.mu.Lock()
		result := m.checkRateLimit("alert-2")
		m.mu.Unlock()

		if !result {
			t.Errorf("checkRateLimit(alert-2) = false, want true (separate limit)")
		}
	})

	t.Run("old entries are cleaned up", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.ActivationState = ActivationActive
		m.config.Schedule.MaxAlertsHour = 2

		// Pre-populate with old entries (more than 1 hour ago)
		oldTime := time.Now().Add(-2 * time.Hour)
		m.alertRateLimit["test-alert"] = []time.Time{oldTime, oldTime}
		m.mu.Unlock()

		// Should be allowed because old entries are cleaned up
		m.mu.Lock()
		result := m.checkRateLimit("test-alert")
		m.mu.Unlock()

		if !result {
			t.Errorf("checkRateLimit() = false, want true (old entries should be cleaned)")
		}
	})

	t.Run("mixed old and recent entries", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.ActivationState = ActivationActive
		m.config.Schedule.MaxAlertsHour = 2

		// Pre-populate with 1 old and 1 recent entry
		oldTime := time.Now().Add(-2 * time.Hour)
		recentTime := time.Now().Add(-30 * time.Minute)
		m.alertRateLimit["test-alert"] = []time.Time{oldTime, recentTime}
		m.mu.Unlock()

		// First call should be allowed (1 recent + 1 new = 2)
		m.mu.Lock()
		result1 := m.checkRateLimit("test-alert")
		m.mu.Unlock()

		if !result1 {
			t.Errorf("checkRateLimit() call 1 = false, want true")
		}

		// Second call should be blocked (2 recent + 1 new would exceed 2)
		m.mu.Lock()
		result2 := m.checkRateLimit("test-alert")
		m.mu.Unlock()

		if result2 {
			t.Errorf("checkRateLimit() call 2 = true, want false (at limit)")
		}
	})
}

func TestApplyRelaxedGuestThresholds(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("nil thresholds get defaults", func(t *testing.T) {
		// t.Parallel()
		cfg := ThresholdConfig{
			CPU:    nil,
			Memory: nil,
			Disk:   nil,
		}

		result := applyRelaxedGuestThresholds(cfg)

		if result.CPU == nil {
			t.Fatal("expected CPU threshold to be set")
		}
		if result.CPU.Trigger != 95 {
			t.Errorf("CPU.Trigger = %v, want 95", result.CPU.Trigger)
		}
		if result.CPU.Clear != 90 {
			t.Errorf("CPU.Clear = %v, want 90", result.CPU.Clear)
		}

		if result.Memory == nil {
			t.Fatal("expected Memory threshold to be set")
		}
		if result.Memory.Trigger != 92 {
			t.Errorf("Memory.Trigger = %v, want 92", result.Memory.Trigger)
		}

		if result.Disk == nil {
			t.Fatal("expected Disk threshold to be set")
		}
		if result.Disk.Trigger != 95 {
			t.Errorf("Disk.Trigger = %v, want 95", result.Disk.Trigger)
		}
	})

	t.Run("low thresholds raised to minimum", func(t *testing.T) {
		// t.Parallel()
		cfg := ThresholdConfig{
			CPU:    &HysteresisThreshold{Trigger: 50, Clear: 45},
			Memory: &HysteresisThreshold{Trigger: 60, Clear: 55},
			Disk:   &HysteresisThreshold{Trigger: 70, Clear: 65},
		}

		result := applyRelaxedGuestThresholds(cfg)

		if result.CPU.Trigger != 95 {
			t.Errorf("CPU.Trigger = %v, want 95 (raised to minimum)", result.CPU.Trigger)
		}
		if result.Memory.Trigger != 92 {
			t.Errorf("Memory.Trigger = %v, want 92 (raised to minimum)", result.Memory.Trigger)
		}
		if result.Disk.Trigger != 95 {
			t.Errorf("Disk.Trigger = %v, want 95 (raised to minimum)", result.Disk.Trigger)
		}
	})

	t.Run("high thresholds unchanged", func(t *testing.T) {
		// t.Parallel()
		cfg := ThresholdConfig{
			CPU:    &HysteresisThreshold{Trigger: 98, Clear: 93},
			Memory: &HysteresisThreshold{Trigger: 95, Clear: 90},
			Disk:   &HysteresisThreshold{Trigger: 99, Clear: 94},
		}

		result := applyRelaxedGuestThresholds(cfg)

		if result.CPU.Trigger != 98 {
			t.Errorf("CPU.Trigger = %v, want 98 (unchanged)", result.CPU.Trigger)
		}
		if result.Memory.Trigger != 95 {
			t.Errorf("Memory.Trigger = %v, want 95 (unchanged)", result.Memory.Trigger)
		}
		if result.Disk.Trigger != 99 {
			t.Errorf("Disk.Trigger = %v, want 99 (unchanged)", result.Disk.Trigger)
		}
	})

	t.Run("clear adjusted when too close to trigger", func(t *testing.T) {
		// t.Parallel()
		cfg := ThresholdConfig{
			CPU: &HysteresisThreshold{Trigger: 95, Clear: 96}, // Clear >= Trigger
		}

		result := applyRelaxedGuestThresholds(cfg)

		if result.CPU.Clear >= result.CPU.Trigger {
			t.Errorf("CPU.Clear = %v should be less than Trigger = %v", result.CPU.Clear, result.CPU.Trigger)
		}
		if result.CPU.Clear != 90 {
			t.Errorf("CPU.Clear = %v, want 90 (Trigger - 5)", result.CPU.Clear)
		}
	})

	t.Run("clear clamped at zero when it would go negative", func(t *testing.T) {
		// t.Parallel()
		// Create a threshold where Trigger is above min but Clear would go negative
		// The adjust function sets Clear = Trigger - 5 if Clear >= Trigger
		// Then clamps to 0 if Clear < 0
		// Since all triggers get raised to 95/92/95, the negative clamp path
		// won't be hit in normal use. Test the logic directly with a config
		// that has Trigger exactly at minimum and Clear at minimum
		cfg := ThresholdConfig{
			CPU: &HysteresisThreshold{Trigger: 95, Clear: 3},
		}

		result := applyRelaxedGuestThresholds(cfg)

		// Clear at 3 is valid (less than Trigger 95), should stay at 3
		if result.CPU.Trigger != 95 {
			t.Errorf("CPU.Trigger = %v, want 95", result.CPU.Trigger)
		}
		if result.CPU.Clear != 3 {
			t.Errorf("CPU.Clear = %v, want 3 (unchanged since < Trigger)", result.CPU.Clear)
		}
	})

	t.Run("off thresholds stay off", func(t *testing.T) {
		cfg := ThresholdConfig{
			CPU:    &HysteresisThreshold{Trigger: 0, Clear: 0},
			Memory: &HysteresisThreshold{Trigger: -1, Clear: -1},
			Disk:   &HysteresisThreshold{Trigger: 0, Clear: 0},
		}

		result := applyRelaxedGuestThresholds(cfg)

		for name, th := range map[string]*HysteresisThreshold{"CPU": result.CPU, "Memory": result.Memory, "Disk": result.Disk} {
			if th == nil || th.Trigger > 0 {
				t.Errorf("%s = %+v, want it to stay off", name, th)
			}
		}
	})

	t.Run("original config unchanged", func(t *testing.T) {
		// t.Parallel()
		original := ThresholdConfig{
			CPU: &HysteresisThreshold{Trigger: 50, Clear: 45},
		}

		_ = applyRelaxedGuestThresholds(original)

		// Original should be unchanged
		if original.CPU.Trigger != 50 {
			t.Errorf("original CPU.Trigger = %v, want 50 (should be unchanged)", original.CPU.Trigger)
		}
	})
}

func TestShouldNotifyAfterCooldown(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("cooldown disabled allows first-time notification", func(t *testing.T) {
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Schedule.Cooldown = 0
		m.mu.Unlock()

		alert := &Alert{
			ID:           "test-alert",
			LastNotified: nil,
		}

		if !m.shouldNotifyAfterCooldown(alert) {
			t.Error("expected true for first-time alert when cooldown is 0")
		}
	})

	t.Run("cooldown disabled suppresses re-notification", func(t *testing.T) {
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Schedule.Cooldown = 0
		m.mu.Unlock()

		now := time.Now()
		alert := &Alert{
			ID:           "test-alert",
			LastNotified: &now,
		}

		if m.shouldNotifyAfterCooldown(alert) {
			t.Error("expected false: cooldown=0 must not allow re-notification spam (#1444)")
		}
	})

	t.Run("negative cooldown suppresses re-notification", func(t *testing.T) {
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Schedule.Cooldown = -5
		m.mu.Unlock()

		now := time.Now()
		alert := &Alert{
			ID:           "test-alert",
			LastNotified: &now,
		}

		if m.shouldNotifyAfterCooldown(alert) {
			t.Error("expected false: negative cooldown is treated the same as disabled cooldown")
		}
	})

	t.Run("first notification allowed when never notified", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Schedule.Cooldown = 30 // 30 minutes
		m.mu.Unlock()

		alert := &Alert{
			ID:           "test-alert",
			LastNotified: nil,
		}

		if !m.shouldNotifyAfterCooldown(alert) {
			t.Error("expected true when alert has never been notified")
		}
	})

	t.Run("notification blocked during cooldown period", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Schedule.Cooldown = 30 // 30 minutes
		m.mu.Unlock()

		lastNotified := time.Now().Add(-10 * time.Minute) // Notified 10 minutes ago
		alert := &Alert{
			ID:           "test-alert",
			LastNotified: &lastNotified,
		}

		if m.shouldNotifyAfterCooldown(alert) {
			t.Error("expected false when still in cooldown period")
		}
	})

	t.Run("notification allowed after cooldown expires", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Schedule.Cooldown = 30 // 30 minutes
		m.mu.Unlock()

		lastNotified := time.Now().Add(-45 * time.Minute) // Notified 45 minutes ago
		alert := &Alert{
			ID:           "test-alert",
			LastNotified: &lastNotified,
		}

		if !m.shouldNotifyAfterCooldown(alert) {
			t.Error("expected true after cooldown period expires")
		}
	})

	t.Run("notification allowed at exact cooldown boundary", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Schedule.Cooldown = 30 // 30 minutes
		m.mu.Unlock()

		lastNotified := time.Now().Add(-30 * time.Minute) // Exactly 30 minutes ago
		alert := &Alert{
			ID:           "test-alert",
			LastNotified: &lastNotified,
		}

		if !m.shouldNotifyAfterCooldown(alert) {
			t.Error("expected true at exact cooldown boundary (>=)")
		}
	})
}

func TestDockerServiceDisplayName(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	tests := []struct {
		name     string
		service  models.DockerService
		expected string
	}{
		{
			name:     "returns name when present",
			service:  models.DockerService{Name: "my-service", ID: "abc123456789xyz"},
			expected: "my-service",
		},
		{
			name:     "returns trimmed name",
			service:  models.DockerService{Name: "  my-service  ", ID: "abc123456789xyz"},
			expected: "my-service",
		},
		{
			name:     "returns truncated ID when name is empty",
			service:  models.DockerService{Name: "", ID: "abc123456789xyz"},
			expected: "abc123456789",
		},
		{
			name:     "returns full short ID when less than 12 chars",
			service:  models.DockerService{Name: "", ID: "abc123"},
			expected: "abc123",
		},
		{
			name:     "returns trimmed ID",
			service:  models.DockerService{Name: "", ID: "  abc123456789xyz  "},
			expected: "abc123456789",
		},
		{
			name:     "returns 'service' when both name and ID empty",
			service:  models.DockerService{Name: "", ID: ""},
			expected: "service",
		},
		{
			name:     "returns 'service' when both whitespace only",
			service:  models.DockerService{Name: "   ", ID: "   "},
			expected: "service",
		},
		{
			name:     "prefers name over ID",
			service:  models.DockerService{Name: "preferred", ID: "not-this-id"},
			expected: "preferred",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// t.Parallel()
			result := dockerServiceDisplayName(tt.service)
			if result != tt.expected {
				t.Errorf("dockerServiceDisplayName(%+v) = %q, want %q", tt.service, result, tt.expected)
			}
		})
	}
}

func TestDockerServiceResourceID(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	tests := []struct {
		name        string
		hostID      string
		serviceID   string
		serviceName string
		expected    string
	}{
		{
			name:        "with host and service ID",
			hostID:      "host-1",
			serviceID:   "svc-123",
			serviceName: "my-service",
			expected:    "docker:host-1/service/svc-123",
		},
		{
			name:        "without host ID uses service prefix only",
			hostID:      "",
			serviceID:   "svc-123",
			serviceName: "my-service",
			expected:    "docker-service:svc-123",
		},
		{
			name:        "whitespace host ID treated as empty",
			hostID:      "   ",
			serviceID:   "svc-123",
			serviceName: "my-service",
			expected:    "docker-service:svc-123",
		},
		{
			name:        "marks the derived name when ID empty",
			hostID:      "host-1",
			serviceID:   "",
			serviceName: "My Service",
			expected:    "docker:host-1/service/name:my-service",
		},
		{
			name:        "special chars in name replaced with dash",
			hostID:      "host-1",
			serviceID:   "",
			serviceName: "my/service:v1.0",
			expected:    "docker:host-1/service/name:my-service-v1-0",
		},
		{
			name:        "backslash and colon replaced",
			hostID:      "host-1",
			serviceID:   "",
			serviceName: "path\\to:service",
			expected:    "docker:host-1/service/name:path-to-service",
		},
		{
			name:        "preserves alphanumeric and underscore",
			hostID:      "host-1",
			serviceID:   "",
			serviceName: "my_service_123",
			expected:    "docker:host-1/service/name:my_service_123",
		},
		{
			name:        "preserves hyphens",
			hostID:      "host-1",
			serviceID:   "",
			serviceName: "my-service-name",
			expected:    "docker:host-1/service/name:my-service-name",
		},
		{
			name:        "trims leading/trailing dashes and underscores",
			hostID:      "host-1",
			serviceID:   "",
			serviceName: "---my-service___",
			expected:    "docker:host-1/service/name:my-service",
		},
		{
			name:        "truncates long derived ID to 32 chars",
			hostID:      "host-1",
			serviceID:   "",
			serviceName: "this-is-a-very-long-service-name-that-exceeds-the-limit",
			expected:    "docker:host-1/service/name:this-is-a-very-long-service-name",
		},
		{
			name:        "no identity when name is all special chars",
			hostID:      "host-1",
			serviceID:   "",
			serviceName: "!!!@@@###",
			expected:    "",
		},
		{
			name:        "no identity when both ID and name empty",
			hostID:      "host-1",
			serviceID:   "",
			serviceName: "",
			expected:    "",
		},
		{
			name:        "no identity when both ID and name whitespace",
			hostID:      "host-1",
			serviceID:   "   ",
			serviceName: "   ",
			expected:    "",
		},
		{
			name:        "no host and derived name",
			hostID:      "",
			serviceID:   "",
			serviceName: "webserver",
			expected:    "docker-service:name:webserver",
		},
		{
			// A service named like another service's Swarm ID keeps its own reference.
			name:        "a name never equals an ID reference",
			hostID:      "host-1",
			serviceID:   "",
			serviceName: "X7K2M9Q4W1E8R5T3Y6U0I2O4P",
			expected:    "docker:host-1/service/name:x7k2m9q4w1e8r5t3y6u0i2o4p",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// t.Parallel()
			result := DockerServiceResourceID(tt.hostID, tt.serviceID, tt.serviceName)
			if result != tt.expected {
				t.Errorf("DockerServiceResourceID(%q, %q, %q) = %q, want %q",
					tt.hostID, tt.serviceID, tt.serviceName, result, tt.expected)
			}
		})
	}
}

func TestClearStorageOfflineAlert(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("clears existing offline alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		storage := models.Storage{
			ID:   "storage-1",
			Name: "local-lvm",
			Node: "pve1",
		}

		alertID := fmt.Sprintf("storage-offline-%s", storage.ID)

		// Create an existing offline alert
		m.mu.Lock()
		m.activeAlerts[alertID] = &Alert{
			ID:        alertID,
			Type:      "storage-offline",
			Level:     "critical",
			StartTime: time.Now().Add(-10 * time.Minute),
		}
		m.mu.Unlock()

		resolvedCh := make(chan string, 1)
		m.SetResolvedCallback(func(id string) {
			resolvedCh <- id
		})

		m.clearStorageOfflineAlert(storage)
		m.mu.RLock()
		_, existsAfterFirst := testLookupActiveAlert(t, m, alertID)
		recoveryCountAfterFirst := testCoreRecoveryCount(m, storage.ID, canonicalConnectivitySpecID(storage.ID))
		m.mu.RUnlock()
		if !existsAfterFirst {
			t.Fatal("expected storage alert to remain active until recovery confirmations are satisfied")
		}
		if recoveryCountAfterFirst != 1 {
			t.Fatalf("expected first storage recovery confirmation to be tracked, got %d", recoveryCountAfterFirst)
		}

		m.clearStorageOfflineAlert(storage)

		m.mu.RLock()
		_, alertExists := testLookupActiveAlert(t, m, alertID)
		confirmExists := testCoreHasIncident(m, storage.ID, canonicalConnectivitySpecID(storage.ID))
		m.mu.RUnlock()

		if alertExists {
			t.Error("expected alert to be cleared")
		}
		if confirmExists {
			t.Error("expected offline confirmation to be cleared")
		}
		select {
		case resolvedID := <-resolvedCh:
			canonicalAlertID := canonicalConnectivityStateID(storage.ID)
			if resolvedID != canonicalAlertID {
				t.Errorf("expected resolved callback with %q, got %q", canonicalAlertID, resolvedID)
			}
		case <-time.After(2 * time.Second):
			t.Error("expected resolved callback to be called")
		}
	})

	t.Run("noop when no alert exists", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		storage := models.Storage{
			ID:   "storage-2",
			Name: "local-zfs",
			Node: "pve1",
		}

		var callbackCalled bool
		m.SetResolvedCallback(func(id string) {
			callbackCalled = true
		})

		m.clearStorageOfflineAlert(storage)

		if callbackCalled {
			t.Error("expected no callback when no alert exists")
		}
	})

	t.Run("clears offline confirmation even when no alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		storage := models.Storage{
			ID:   "storage-3",
			Name: "ceph-pool",
			Node: "pve2",
		}

		// Set confirmation without alert
		m.mu.Lock()
		m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: storage.ID, Key: canonicalConnectivitySpecID(storage.ID), Matched: true, Severity: reducer.SeverityCritical, ObservedAt: time.Now()}, reducer.DiscreteRule{Confirmations: 3})
		m.mu.Unlock()

		m.clearStorageOfflineAlert(storage)

		m.mu.RLock()
		confirmExists := testCoreHasIncident(m, storage.ID, canonicalConnectivitySpecID(storage.ID))
		m.mu.RUnlock()

		if confirmExists {
			t.Error("expected offline confirmation to be cleared")
		}
	})
}

func TestClearHostMetricAlerts(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("clears specified metrics", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		hostID := "my-host"
		resourceID := fmt.Sprintf("agent:%s", hostID)

		// Create alerts for cpu and memory
		m.mu.Lock()
		for _, metric := range []string{"cpu", "memory", "disk"} {
			storageKey, alert := testNewCanonicalAlert(resourceID, canonicalMetricSpecID(resourceID, metric), "metric-threshold", metric)
			m.setActiveAlertNoLock(storageKey, alert)
		}
		m.mu.Unlock()

		m.clearHostMetricAlerts(hostID, "cpu", "disk")

		m.mu.RLock()
		_, cpuExists := testLookupActiveAlert(t, m, canonicalMetricStateID(resourceID, "cpu"))
		_, memExists := testLookupActiveAlert(t, m, canonicalMetricStateID(resourceID, "memory"))
		_, diskExists := testLookupActiveAlert(t, m, canonicalMetricStateID(resourceID, "disk"))
		m.mu.RUnlock()

		if cpuExists {
			t.Error("expected cpu alert to be cleared")
		}
		if !memExists {
			t.Error("expected memory alert to remain (not specified)")
		}
		if diskExists {
			t.Error("expected disk alert to be cleared")
		}
	})

	t.Run("defaults to cpu and memory when no metrics specified", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		hostID := "default-host"
		resourceID := fmt.Sprintf("agent:%s", hostID)

		// Create alerts
		m.mu.Lock()
		for _, metric := range []string{"cpu", "memory", "disk"} {
			storageKey, alert := testNewCanonicalAlert(resourceID, canonicalMetricSpecID(resourceID, metric), "metric-threshold", metric)
			m.setActiveAlertNoLock(storageKey, alert)
		}
		m.mu.Unlock()

		m.clearHostMetricAlerts(hostID) // No metrics specified

		m.mu.RLock()
		_, cpuExists := testLookupActiveAlert(t, m, canonicalMetricStateID(resourceID, "cpu"))
		_, memExists := testLookupActiveAlert(t, m, canonicalMetricStateID(resourceID, "memory"))
		_, diskExists := testLookupActiveAlert(t, m, canonicalMetricStateID(resourceID, "disk"))
		m.mu.RUnlock()

		if cpuExists {
			t.Error("expected cpu alert to be cleared (default)")
		}
		if memExists {
			t.Error("expected memory alert to be cleared (default)")
		}
		if !diskExists {
			t.Error("expected disk alert to remain (not in defaults)")
		}
	})

	t.Run("empty hostID is noop", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Create an alert that should not be touched
		m.mu.Lock()
		m.activeAlerts["agent:unknown-cpu"] = &Alert{ID: "agent:unknown-cpu"}
		m.mu.Unlock()

		m.clearHostMetricAlerts("", "cpu")

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "agent:unknown-cpu")
		m.mu.RUnlock()

		if !exists {
			t.Error("expected alert to remain when hostID is empty")
		}
	})
}

func TestClearHostDiskAlerts(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("clears all disk alerts for host", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		hostID := "disk-host"
		resourceID := fmt.Sprintf("agent:%s", hostID)

		// Create disk alerts with the expected ResourceID format
		m.mu.Lock()
		m.activeAlerts["disk1-alert"] = &Alert{
			ID:         "disk1-alert",
			ResourceID: fmt.Sprintf("%s/disk:sda", resourceID),
		}
		m.activeAlerts["disk2-alert"] = &Alert{
			ID:         "disk2-alert",
			ResourceID: fmt.Sprintf("%s/disk:sdb", resourceID),
		}
		m.activeAlerts["cpu-alert"] = &Alert{
			ID:         "cpu-alert",
			ResourceID: fmt.Sprintf("%s-cpu", resourceID),
		}
		m.mu.Unlock()

		m.clearHostDiskAlerts(hostID)

		m.mu.RLock()
		_, disk1Exists := testLookupActiveAlert(t, m, "disk1-alert")
		_, disk2Exists := testLookupActiveAlert(t, m, "disk2-alert")
		_, cpuExists := testLookupActiveAlert(t, m, "cpu-alert")
		m.mu.RUnlock()

		if disk1Exists {
			t.Error("expected disk1 alert to be cleared")
		}
		if disk2Exists {
			t.Error("expected disk2 alert to be cleared")
		}
		if !cpuExists {
			t.Error("expected cpu alert to remain (not a disk alert)")
		}
	})

	t.Run("empty hostID is noop", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Create an alert
		m.mu.Lock()
		m.activeAlerts["disk-alert"] = &Alert{
			ID:         "disk-alert",
			ResourceID: "agent:unknown/disk:sda",
		}
		m.mu.Unlock()

		m.clearHostDiskAlerts("")

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "disk-alert")
		m.mu.RUnlock()

		if !exists {
			t.Error("expected alert to remain when hostID is empty")
		}
	})

	t.Run("skips nil alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		hostID := "nil-test"
		resourceID := fmt.Sprintf("agent:%s", hostID)

		m.mu.Lock()
		m.activeAlerts["nil-alert"] = nil
		m.activeAlerts["real-alert"] = &Alert{
			ID:         "real-alert",
			ResourceID: fmt.Sprintf("%s/disk:sda", resourceID),
		}
		m.mu.Unlock()

		// Should not panic
		m.clearHostDiskAlerts(hostID)

		m.mu.RLock()
		_, realExists := testLookupActiveAlert(t, m, "real-alert")
		m.mu.RUnlock()

		if realExists {
			t.Error("expected real alert to be cleared")
		}
	})

	t.Run("noop when no matching alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts["other-alert"] = &Alert{
			ID:         "other-alert",
			ResourceID: "agent:other-host/disk:sda",
		}
		m.mu.Unlock()

		m.clearHostDiskAlerts("my-host")

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "other-alert")
		m.mu.RUnlock()

		if !exists {
			t.Error("expected other host's alert to remain")
		}
	})
}

func TestCleanupHostDiskAlerts(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("clears alerts not in seen set", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		host := models.Host{ID: "host-1"}
		resourceID := fmt.Sprintf("agent:%s", host.ID)

		// Create disk alerts
		m.mu.Lock()
		m.activeAlerts["disk-sda"] = &Alert{
			ID:         "disk-sda",
			ResourceID: fmt.Sprintf("%s/disk:sda", resourceID),
		}
		m.activeAlerts["disk-sdb"] = &Alert{
			ID:         "disk-sdb",
			ResourceID: fmt.Sprintf("%s/disk:sdb", resourceID),
		}
		m.activeAlerts["disk-sdc"] = &Alert{
			ID:         "disk-sdc",
			ResourceID: fmt.Sprintf("%s/disk:sdc", resourceID),
		}
		m.mu.Unlock()

		// Only sda and sdb are in the seen set
		seen := map[string]struct{}{
			fmt.Sprintf("%s/disk:sda", resourceID): {},
			fmt.Sprintf("%s/disk:sdb", resourceID): {},
		}

		m.cleanupHostDiskAlerts(host, seen)

		m.mu.RLock()
		_, sdaExists := testLookupActiveAlert(t, m, "disk-sda")
		_, sdbExists := testLookupActiveAlert(t, m, "disk-sdb")
		_, sdcExists := testLookupActiveAlert(t, m, "disk-sdc")
		m.mu.RUnlock()

		if !sdaExists {
			t.Error("expected sda alert to remain (in seen set)")
		}
		if !sdbExists {
			t.Error("expected sdb alert to remain (in seen set)")
		}
		if sdcExists {
			t.Error("expected sdc alert to be cleared (not in seen set)")
		}
	})

	t.Run("empty host ID is noop", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts["disk-alert"] = &Alert{
			ID:         "disk-alert",
			ResourceID: "agent:unknown/disk:sda",
		}
		m.mu.Unlock()

		host := models.Host{ID: ""}
		m.cleanupHostDiskAlerts(host, nil)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "disk-alert")
		m.mu.RUnlock()

		if !exists {
			t.Error("expected alert to remain when host ID is empty")
		}
	})

	t.Run("skips nil alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		host := models.Host{ID: "host-2"}
		resourceID := fmt.Sprintf("agent:%s", host.ID)

		m.mu.Lock()
		m.activeAlerts["nil-alert"] = nil
		m.activeAlerts["real-alert"] = &Alert{
			ID:         "real-alert",
			ResourceID: fmt.Sprintf("%s/disk:sda", resourceID),
		}
		m.mu.Unlock()

		seen := map[string]struct{}{} // Empty seen set

		// Should not panic
		m.cleanupHostDiskAlerts(host, seen)

		m.mu.RLock()
		_, realExists := testLookupActiveAlert(t, m, "real-alert")
		m.mu.RUnlock()

		if realExists {
			t.Error("expected real alert to be cleared (not in seen set)")
		}
	})

	t.Run("skips non-matching prefix", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		host := models.Host{ID: "host-3"}
		resourceID := fmt.Sprintf("agent:%s", host.ID)

		m.mu.Lock()
		m.activeAlerts["cpu-alert"] = &Alert{
			ID:         "cpu-alert",
			ResourceID: fmt.Sprintf("%s-cpu", resourceID), // Not a disk alert
		}
		m.activeAlerts["disk-alert"] = &Alert{
			ID:         "disk-alert",
			ResourceID: fmt.Sprintf("%s/disk:sda", resourceID),
		}
		m.mu.Unlock()

		seen := map[string]struct{}{} // Empty seen set

		m.cleanupHostDiskAlerts(host, seen)

		m.mu.RLock()
		_, cpuExists := testLookupActiveAlert(t, m, "cpu-alert")
		_, diskExists := testLookupActiveAlert(t, m, "disk-alert")
		m.mu.RUnlock()

		if !cpuExists {
			t.Error("expected cpu alert to remain (not a disk alert)")
		}
		if diskExists {
			t.Error("expected disk alert to be cleared")
		}
	})
}

func TestHandleDockerHostRemovedEmptyID(t *testing.T) {
	t.Parallel()
	// t.Parallel()
	m := newTestManager(t)

	// Create some alerts that should not be touched
	m.mu.Lock()
	m.activeAlerts["docker-host-offline-host1"] = &Alert{ID: "docker-host-offline-host1"}
	m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: "docker:host1", Key: canonicalConnectivitySpecID("docker:host1"), Matched: true, Severity: reducer.SeverityCritical, ObservedAt: time.Now()}, reducer.DiscreteRule{Confirmations: 3})
	m.mu.Unlock()

	// Call with empty ID - should be noop
	host := models.DockerHost{ID: ""}
	m.HandleDockerHostRemoved(host)

	m.mu.RLock()
	_, alertExists := testLookupActiveAlert(t, m, "docker-host-offline-host1")
	countExists := testCoreHasIncident(m, "docker:host1", canonicalConnectivitySpecID("docker:host1"))
	m.mu.RUnlock()

	if !alertExists {
		t.Error("expected alert to remain when host ID is empty")
	}
	if !countExists {
		t.Error("expected offline count to remain when host ID is empty")
	}
}

func TestHandleDockerHostOnline(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("clears offline alert and tracking", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		host := models.DockerHost{ID: "docker-host-1", DisplayName: "My Host"}
		alertID := fmt.Sprintf("docker-host-offline-%s", host.ID)

		// Set up offline alert and tracking
		m.mu.Lock()
		m.activeAlerts[alertID] = &Alert{ID: alertID, ResourceID: fmt.Sprintf("docker:%s", host.ID)}
		m.mu.Unlock()

		m.HandleDockerHostOnline(host)

		m.mu.RLock()
		_, alertExists := testLookupActiveAlert(t, m, alertID)
		countExists := testCoreHasIncident(m, "docker:"+host.ID, canonicalConnectivitySpecID("docker:"+host.ID))
		m.mu.RUnlock()

		if alertExists {
			t.Error("expected offline alert to be cleared")
		}
		if countExists {
			t.Error("expected offline count to be cleared")
		}
	})

	t.Run("noop when no offline alert exists", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		host := models.DockerHost{ID: "docker-host-2"}

		// Set up only tracking, no alert
		m.mu.Lock()
		m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: "docker:" + host.ID, Key: canonicalConnectivitySpecID("docker:" + host.ID), Matched: true, Severity: reducer.SeverityCritical, ObservedAt: time.Now()}, reducer.DiscreteRule{Confirmations: 3})
		m.mu.Unlock()

		m.HandleDockerHostOnline(host)

		m.mu.RLock()
		countExists := testCoreHasIncident(m, "docker:"+host.ID, canonicalConnectivitySpecID("docker:"+host.ID))
		m.mu.RUnlock()

		if countExists {
			t.Error("expected offline count to be cleared even without alert")
		}
	})

	t.Run("empty host ID is noop", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Create some data that should not be touched
		m.mu.Lock()
		m.activeAlerts["docker-host-offline-other"] = &Alert{ID: "docker-host-offline-other"}
		m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: "docker:other", Key: canonicalConnectivitySpecID("docker:other"), Matched: true, Severity: reducer.SeverityCritical, ObservedAt: time.Now()}, reducer.DiscreteRule{Confirmations: 3})
		m.mu.Unlock()

		host := models.DockerHost{ID: ""}
		m.HandleDockerHostOnline(host)

		m.mu.RLock()
		_, alertExists := testLookupActiveAlert(t, m, "docker-host-offline-other")
		countExists := testCoreHasIncident(m, "docker:other", canonicalConnectivitySpecID("docker:other"))
		m.mu.RUnlock()

		if !alertExists {
			t.Error("expected other alert to remain when host ID is empty")
		}
		if !countExists {
			t.Error("expected other count to remain when host ID is empty")
		}
	})
}

func TestCleanupDockerContainerAlerts(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("clears alerts not in seen set", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		host := models.DockerHost{ID: "docker-host-1"}
		prefix := fmt.Sprintf("docker:%s/", host.ID)

		// Create container alerts
		m.mu.Lock()
		m.activeAlerts["container1-alert"] = &Alert{
			ID:         "container1-alert",
			ResourceID: prefix + "container1",
		}
		m.activeAlerts["container2-alert"] = &Alert{
			ID:         "container2-alert",
			ResourceID: prefix + "container2",
		}
		m.activeAlerts["container3-alert"] = &Alert{
			ID:         "container3-alert",
			ResourceID: prefix + "container3",
		}
		m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: prefix + "container1", Key: canonicalDiscreteStateSpecID(prefix+"container1", "runtime-state"), Matched: true, Severity: reducer.SeverityWarning, ObservedAt: time.Now()}, reducer.DiscreteRule{Confirmations: 3})
		m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: prefix + "container2", Key: canonicalDiscreteStateSpecID(prefix+"container2", "runtime-state"), Matched: true, Severity: reducer.SeverityWarning, ObservedAt: time.Now()}, reducer.DiscreteRule{Confirmations: 3})
		m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: prefix + "container3", Key: canonicalDiscreteStateSpecID(prefix+"container3", "runtime-state"), Matched: true, Severity: reducer.SeverityWarning, ObservedAt: time.Now()}, reducer.DiscreteRule{Confirmations: 3})
		m.mu.Unlock()

		// Only container1 and container2 are in seen set
		seen := map[string]struct{}{
			prefix + "container1": {},
			prefix + "container2": {},
		}

		m.cleanupDockerContainerAlertsWithTracking(host, seen, nil, nil)

		m.mu.RLock()
		_, c1Exists := testLookupActiveAlert(t, m, "container1-alert")
		_, c2Exists := testLookupActiveAlert(t, m, "container2-alert")
		_, c3Exists := testLookupActiveAlert(t, m, "container3-alert")
		s1Exists := testCoreHasIncident(m, prefix+"container1", canonicalDiscreteStateSpecID(prefix+"container1", "runtime-state"))
		s2Exists := testCoreHasIncident(m, prefix+"container2", canonicalDiscreteStateSpecID(prefix+"container2", "runtime-state"))
		s3Exists := testCoreHasIncident(m, prefix+"container3", canonicalDiscreteStateSpecID(prefix+"container3", "runtime-state"))
		m.mu.RUnlock()

		if !c1Exists {
			t.Error("expected container1 alert to remain (in seen set)")
		}
		if !c2Exists {
			t.Error("expected container2 alert to remain (in seen set)")
		}
		if c3Exists {
			t.Error("expected container3 alert to be cleared (not in seen set)")
		}
		if !s1Exists {
			t.Error("expected container1 state confirm to remain (in seen set)")
		}
		if !s2Exists {
			t.Error("expected container2 state confirm to remain (in seen set)")
		}
		if s3Exists {
			t.Error("expected container3 state confirm to be cleared (not in seen set)")
		}
	})

	t.Run("skips alerts from other hosts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		host := models.DockerHost{ID: "host-a"}

		// Create alert for a different host
		m.mu.Lock()
		m.activeAlerts["other-host-alert"] = &Alert{
			ID:         "other-host-alert",
			ResourceID: "docker:host-b/container1",
		}
		m.mu.Unlock()

		seen := map[string]struct{}{} // Empty seen set

		m.cleanupDockerContainerAlertsWithTracking(host, seen, nil, nil)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "other-host-alert")
		m.mu.RUnlock()

		if !exists {
			t.Error("expected other host's alert to remain")
		}
	})

	t.Run("handles empty seen set", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		host := models.DockerHost{ID: "host-c"}
		prefix := fmt.Sprintf("docker:%s/", host.ID)

		m.mu.Lock()
		m.activeAlerts["to-clear"] = &Alert{
			ID:         "to-clear",
			ResourceID: prefix + "container1",
		}
		m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: prefix + "container1", Key: canonicalDiscreteStateSpecID(prefix+"container1", "runtime-state"), Matched: true, Severity: reducer.SeverityWarning, ObservedAt: time.Now()}, reducer.DiscreteRule{Confirmations: 3})
		m.mu.Unlock()

		m.cleanupDockerContainerAlertsWithTracking(host, map[string]struct{}{}, nil, nil)

		m.mu.RLock()
		_, alertExists := testLookupActiveAlert(t, m, "to-clear")
		stateExists := testCoreHasIncident(m, prefix+"container1", canonicalDiscreteStateSpecID(prefix+"container1", "runtime-state"))
		m.mu.RUnlock()

		if alertExists {
			t.Error("expected alert to be cleared with empty seen set")
		}
		if stateExists {
			t.Error("expected state confirm to be cleared with empty seen set")
		}
	})
}

// A Docker host ID may contain "/", so the references of a host
// "<manager ID>/service" share the prefix of the manager's service references.
// Its reports and its removal must leave the manager's service alerts alone.
func TestDockerHostCleanupLeavesAlertsRecordedForAnotherHost(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	cfg := m.GetConfig()
	cfg.Enabled = true
	m.UpdateConfig(cfg)

	manager := models.DockerHost{
		ID:       "manager-id",
		Hostname: "manager-1",
		Services: []models.DockerService{{ID: "svc-shop", Name: "shop", DesiredTasks: 3, RunningTasks: 0}},
	}
	serviceAlertID := "docker-service-health-" + DockerServiceResourceID(manager.ID, "svc-shop", "shop")
	other := models.DockerHost{ID: manager.ID + "/service", Hostname: "web-a"}

	m.CheckDockerHost(manager)
	if !testHasActiveAlert(t, m, serviceAlertID) {
		t.Fatalf("expected the manager's service alert to be raised")
	}

	m.CheckDockerHost(other)
	if !testHasActiveAlert(t, m, serviceAlertID) {
		t.Fatalf("another host's report cleared the manager's service alert")
	}

	m.HandleDockerHostRemoved(other)
	if !testHasActiveAlert(t, m, serviceAlertID) {
		t.Fatalf("another host's removal cleared the manager's service alert")
	}

	manager.Services = nil
	m.CheckDockerHost(manager)
	if testHasActiveAlert(t, m, serviceAlertID) {
		t.Fatalf("expected the manager's own report to clear the alert of its removed service")
	}
}

func TestSafeCallEscalateCallback(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("calls callback with alert and level", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		var receivedAlert *Alert
		var receivedLevel int
		done := make(chan struct{})

		m.SetEscalateCallback(func(alert *Alert, level int) {
			receivedAlert = alert
			receivedLevel = level
			close(done)
		})

		alert := &Alert{
			ID:           "test-alert",
			Type:         "test",
			ResourceName: "resource-1",
		}

		m.safeCallEscalateCallback(alert, 2)

		select {
		case <-done:
			if receivedAlert == nil {
				t.Fatal("expected alert to be received")
			}
			if receivedAlert.ID != "test-alert" {
				t.Errorf("expected alert ID 'test-alert', got %q", receivedAlert.ID)
			}
			if receivedLevel != 2 {
				t.Errorf("expected level 2, got %d", receivedLevel)
			}
		case <-time.After(1 * time.Second):
			t.Fatal("callback not called within timeout")
		}
	})

	t.Run("noop when callback is nil", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		// No callback set

		alert := &Alert{ID: "test-alert"}

		// Should not panic
		m.safeCallEscalateCallback(alert, 1)
	})

	t.Run("recovers from panic in callback", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		done := make(chan struct{})
		m.SetEscalateCallback(func(alert *Alert, level int) {
			defer close(done)
			panic("test panic")
		})

		alert := &Alert{ID: "panic-test"}

		// Should not panic the caller
		m.safeCallEscalateCallback(alert, 1)

		select {
		case <-done:
			// Callback ran (and panicked, but recovered)
		case <-time.After(1 * time.Second):
			t.Fatal("callback not called within timeout")
		}
	})

	t.Run("clones alert to prevent modification", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		var receivedAlert *Alert
		done := make(chan struct{})

		m.SetEscalateCallback(func(alert *Alert, level int) {
			receivedAlert = alert
			close(done)
		})

		original := &Alert{
			ID:           "original-alert",
			ResourceName: "original-resource",
		}

		m.safeCallEscalateCallback(original, 1)

		select {
		case <-done:
			// Modify original after callback started
			original.ResourceName = "modified"

			// Received alert should be a clone, not affected by modification
			if receivedAlert.ID != "original-alert" {
				t.Errorf("expected cloned alert ID")
			}
		case <-time.After(1 * time.Second):
			t.Fatal("callback not called within timeout")
		}
	})
}

func TestSafeCallResolvedAlertCallback(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("calls callback with alert ID synchronously", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		var receivedID string
		m.SetResolvedCallback(func(alertID string) {
			receivedID = alertID
		})

		m.safeCallResolvedAlertCallback(&ResolvedAlert{Alert: &Alert{ID: "test-alert-123"}}, "test-alert-123", false)

		if receivedID != "test-alert-123" {
			t.Errorf("expected alert ID 'test-alert-123', got %q", receivedID)
		}
	})

	t.Run("calls callback asynchronously", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		var receivedID string
		done := make(chan struct{})

		m.SetResolvedCallback(func(alertID string) {
			receivedID = alertID
			close(done)
		})

		m.safeCallResolvedAlertCallback(&ResolvedAlert{Alert: &Alert{ID: "async-alert"}}, "async-alert", true)

		select {
		case <-done:
			if receivedID != "async-alert" {
				t.Errorf("expected alert ID 'async-alert', got %q", receivedID)
			}
		case <-time.After(1 * time.Second):
			t.Fatal("async callback not called within timeout")
		}
	})

	t.Run("uses canonical alert ID when resolving a canonical alert object", func(t *testing.T) {
		m := newTestManager(t)

		var receivedID string
		m.SetResolvedCallback(func(alertID string) {
			receivedID = alertID
		})

		alert := &Alert{
			ID:              "guest-powered-off-pve1:node1:101",
			ResourceID:      "pve1:node1:101",
			CanonicalSpecID: "powered-state:powered-off",
			CanonicalState:  buildCanonicalStateID("pve1:node1:101", "powered-state:powered-off"),
		}

		m.safeCallResolvedAlertCallback(&ResolvedAlert{Alert: alert}, alert.CanonicalState, false)

		if receivedID != alert.CanonicalState {
			t.Errorf("expected canonical alert ID %q, got %q", alert.CanonicalState, receivedID)
		}
	})

	t.Run("noop when callback is nil", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		// No callback set

		// Should not panic
		m.safeCallResolvedAlertCallback(&ResolvedAlert{Alert: &Alert{ID: "test-alert"}}, "test-alert", false)
		m.safeCallResolvedAlertCallback(&ResolvedAlert{Alert: &Alert{ID: "test-alert"}}, "test-alert", true)
	})

	t.Run("recovers from panic in sync callback", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.SetResolvedCallback(func(alertID string) {
			panic("test panic")
		})

		// Should not panic the caller
		m.safeCallResolvedAlertCallback(&ResolvedAlert{Alert: &Alert{ID: "panic-test"}}, "panic-test", false)
	})

	t.Run("recovers from panic in async callback", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		done := make(chan struct{})
		m.SetResolvedCallback(func(alertID string) {
			defer close(done)
			panic("async panic")
		})

		m.safeCallResolvedAlertCallback(&ResolvedAlert{Alert: &Alert{ID: "async-panic"}}, "async-panic", true)

		select {
		case <-done:
			// Callback ran (and panicked, but recovered)
		case <-time.After(1 * time.Second):
			t.Fatal("async callback not called within timeout")
		}
	})
}

func TestHandleHostOnline(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("clears offline alert and confirmation tracking", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		host := models.Host{ID: "host-1", Hostname: "my-host"}
		alertID := fmt.Sprintf("host-offline-%s", host.ID)
		resourceKey := hostResourceID(host.ID)

		// Set up offline alert and tracking
		m.mu.Lock()
		m.activeAlerts[alertID] = &Alert{ID: alertID, ResourceID: resourceKey}
		m.mu.Unlock()

		m.HandleHostOnline(host)

		m.mu.RLock()
		_, alertExists := testLookupActiveAlert(t, m, alertID)
		confirmExists := testCoreHasIncident(m, resourceKey, canonicalConnectivitySpecID(resourceKey))
		m.mu.RUnlock()

		if alertExists {
			t.Error("expected offline alert to be cleared")
		}
		if confirmExists {
			t.Error("expected offline confirmation to be cleared")
		}
	})

	t.Run("clears confirmation even without alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		host := models.Host{ID: "host-2"}
		resourceKey := hostResourceID(host.ID)

		// Only tracking, no alert
		m.mu.Lock()
		m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: resourceKey, Key: canonicalConnectivitySpecID(resourceKey), Matched: true, Severity: reducer.SeverityCritical, ObservedAt: time.Now()}, reducer.DiscreteRule{Confirmations: 3})
		m.mu.Unlock()

		m.HandleHostOnline(host)

		m.mu.RLock()
		exists := testCoreHasIncident(m, resourceKey, canonicalConnectivitySpecID(resourceKey))
		m.mu.RUnlock()

		if exists {
			t.Error("expected offline confirmation to be cleared")
		}
	})

	t.Run("empty host ID is noop", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Create data that should not be touched
		m.mu.Lock()
		m.activeAlerts["host-offline-other"] = &Alert{ID: "host-offline-other"}
		m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: hostResourceID("other"), Key: canonicalConnectivitySpecID(hostResourceID("other")), Matched: true, Severity: reducer.SeverityCritical, ObservedAt: time.Now()}, reducer.DiscreteRule{Confirmations: 3})
		m.mu.Unlock()

		host := models.Host{ID: ""}
		m.HandleHostOnline(host)

		m.mu.RLock()
		_, alertExists := testLookupActiveAlert(t, m, "host-offline-other")
		confirmExists := testCoreHasIncident(m, hostResourceID("other"), canonicalConnectivitySpecID(hostResourceID("other")))
		m.mu.RUnlock()

		if !alertExists {
			t.Error("expected other alert to remain when host ID is empty")
		}
		if !confirmExists {
			t.Error("expected other confirmation to remain when host ID is empty")
		}
	})
}

func TestAcknowledgeAlertNotFound(t *testing.T) {
	t.Parallel()
	// t.Parallel()
	m := newTestManager(t)

	err := m.AcknowledgeAlert("nonexistent-alert", "user1")

	if err == nil {
		t.Fatal("expected error when acknowledging nonexistent alert")
	}
	if !strings.Contains(err.Error(), "alert not found") {
		t.Errorf("expected 'alert not found' error, got: %v", err)
	}
}

func TestUnacknowledgeAlertNotFound(t *testing.T) {
	t.Parallel()
	// t.Parallel()
	m := newTestManager(t)

	err := m.UnacknowledgeAlert("nonexistent-alert")

	if err == nil {
		t.Fatal("expected error when unacknowledging nonexistent alert")
	}
	if !strings.Contains(err.Error(), "alert not found") {
		t.Errorf("expected 'alert not found' error, got: %v", err)
	}
}

func TestUnacknowledgeAlertSuccess(t *testing.T) {
	t.Parallel()
	// t.Parallel()
	m := newTestManager(t)

	// Create and acknowledge an alert first
	alertID := "test-alert-123"
	now := time.Now()
	m.activeAlerts[alertID] = &Alert{
		ID:           alertID,
		Acknowledged: true,
		AckTime:      &now,
		AckUser:      "user1",
	}
	m.ackState[alertID] = ackRecord{acknowledged: true, user: "user1", time: now}

	// Unacknowledge the alert
	err := m.UnacknowledgeAlert(alertID)

	if err != nil {
		t.Fatalf("unexpected error unacknowledging alert: %v", err)
	}

	// Verify alert state was updated
	alert := testRequireActiveAlert(t, m, alertID)
	if alert.Acknowledged {
		t.Error("expected Acknowledged to be false")
	}
	if alert.AckTime != nil {
		t.Error("expected AckTime to be nil")
	}
	if alert.AckUser != "" {
		t.Errorf("expected AckUser to be empty, got: %s", alert.AckUser)
	}

	// Verify ackState was removed
	if _, exists := m.ackState[alertID]; exists {
		t.Error("expected ackState entry to be deleted")
	}
}

func TestUnacknowledgeAlertByCanonicalAlias(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	resourceID := "res1"
	alertID := resourceID + "-cpu"
	canonicalState := buildCanonicalStateID(resourceID, "metric-threshold:cpu")
	now := time.Now()
	alert := &Alert{
		ID:              alertID,
		Type:            "cpu",
		ResourceID:      resourceID,
		CanonicalSpecID: "metric-threshold:cpu",
		CanonicalKind:   "metric_threshold",
		CanonicalState:  canonicalState,
		Acknowledged:    true,
		AckTime:         &now,
		AckUser:         "alice",
	}

	m.mu.Lock()
	m.setActiveAlertNoLock(canonicalState, alert)
	m.setAckRecordNoLock(alert, canonicalState, ackRecord{
		acknowledged: true,
		user:         "alice",
		time:         now,
	})
	m.mu.Unlock()

	if err := m.UnacknowledgeAlert(canonicalState); err != nil {
		t.Fatalf("UnacknowledgeAlert(%q) returned error: %v", canonicalState, err)
	}

	m.mu.RLock()
	updated := testRequireActiveAlert(t, m, alertID)
	m.mu.RUnlock()
	if updated.Acknowledged {
		t.Fatalf("expected alert to be unacknowledged")
	}
}

func TestClearActiveAlertsEmptyMaps(t *testing.T) {
	t.Parallel()
	// t.Parallel()
	m := newTestManager(t)

	// Ensure maps are empty initially
	if len(m.activeAlerts) != 0 {
		t.Fatalf("expected activeAlerts to be empty, got %d", len(m.activeAlerts))
	}
	if m.core.PendingCount() != 0 {
		t.Fatalf("expected no pending core incidents, got %d", m.core.PendingCount())
	}

	// Call ClearActiveAlerts on empty manager - should return early without panic
	m.ClearActiveAlerts()

	// Verify maps are still empty (function returned early)
	if len(m.activeAlerts) != 0 {
		t.Errorf("expected activeAlerts to remain empty, got %d", len(m.activeAlerts))
	}
}

func TestClearActiveAlertsWithExistingAlerts(t *testing.T) {
	// t.Parallel()
	m := newTestManager(t)

	// Populate various maps with test data
	m.mu.Lock()
	m.activeAlerts["test-alert-1"] = &Alert{ID: "test-alert-1", Type: "cpu-usage"}
	m.activeAlerts["test-alert-2"] = &Alert{ID: "test-alert-2", Type: "memory-usage"}
	m.activeAlertAlias["canonical-test-alert-1"] = "test-alert-1"
	m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: "pending-1", Key: "pending-1-spec", Matched: true, Severity: reducer.SeverityWarning, ObservedAt: time.Now()}, reducer.DiscreteRule{Confirmations: 3})
	m.recentAlerts["recent-1"] = &Alert{ID: "recent-1", Type: "disk-usage"}
	m.suppressedUntil["suppressed-1"] = time.Now().Add(time.Hour)
	m.alertRateLimit["rate-1"] = []time.Time{time.Now()}
	m.dockerRestartTracking["docker-1"] = &dockerRestartRecord{}
	m.dockerUpdateFirstSeen["docker-1"] = time.Now()
	m.dockerUpdateFirstSeenByIdentity["docker-1"] = time.Now()
	m.ackState["test-alert-1"] = ackRecord{acknowledged: true, user: "testuser", time: time.Now()}
	m.ackStateByCanonical["canonical-test-alert-1"] = ackRecord{acknowledged: true, user: "testuser", time: time.Now()}
	m.mu.Unlock()

	m.resolvedMutex.Lock()
	m.recentlyResolved["resolved-1"] = &ResolvedAlert{Alert: &Alert{ID: "resolved-1"}, ResolvedTime: time.Now()}
	m.resolvedMutex.Unlock()

	// Call ClearActiveAlerts
	m.ClearActiveAlerts()

	// Give goroutine time to run SaveActiveAlerts
	time.Sleep(50 * time.Millisecond)

	// Verify all maps are cleared
	m.mu.RLock()
	if len(m.activeAlerts) != 0 {
		t.Errorf("expected activeAlerts to be empty, got %d", len(m.activeAlerts))
	}
	if len(m.activeAlertAlias) != 0 {
		t.Errorf("expected activeAlertAlias to be empty, got %d", len(m.activeAlertAlias))
	}
	if m.core.PendingCount() != 0 {
		t.Errorf("expected no pending core incidents, got %d", m.core.PendingCount())
	}
	if len(m.recentAlerts) != 0 {
		t.Errorf("expected recentAlerts to be empty, got %d", len(m.recentAlerts))
	}
	if len(m.suppressedUntil) != 0 {
		t.Errorf("expected suppressedUntil to be empty, got %d", len(m.suppressedUntil))
	}
	if len(m.alertRateLimit) != 0 {
		t.Errorf("expected alertRateLimit to be empty, got %d", len(m.alertRateLimit))
	}
	if n := m.core.FiringCount(); n != 0 {
		t.Errorf("expected no firing core incidents, got %d", n)
	}
	if len(m.dockerRestartTracking) != 0 {
		t.Errorf("expected dockerRestartTracking to be empty, got %d", len(m.dockerRestartTracking))
	}
	if len(m.dockerUpdateFirstSeen) != 0 {
		t.Errorf("expected dockerUpdateFirstSeen to be empty, got %d", len(m.dockerUpdateFirstSeen))
	}
	if len(m.dockerUpdateFirstSeenByIdentity) != 0 {
		t.Errorf("expected dockerUpdateFirstSeenByIdentity to be empty, got %d", len(m.dockerUpdateFirstSeenByIdentity))
	}
	if len(m.ackState) != 0 {
		t.Errorf("expected ackState to be empty, got %d", len(m.ackState))
	}
	if len(m.ackStateByCanonical) != 0 {
		t.Errorf("expected ackStateByCanonical to be empty, got %d", len(m.ackStateByCanonical))
	}
	m.mu.RUnlock()

	m.resolvedMutex.RLock()
	if len(m.recentlyResolved) != 0 {
		t.Errorf("expected recentlyResolved to be empty, got %d", len(m.recentlyResolved))
	}
	m.resolvedMutex.RUnlock()
}

func TestClearBackupAlertsLocked(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("clears backup-age alerts only", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Add a backup-age alert
		m.activeAlerts["backup-alert-1"] = &Alert{
			ID:   "backup-alert-1",
			Type: "backup-age",
		}
		// Add a non-backup alert
		m.activeAlerts["cpu-alert-1"] = &Alert{
			ID:   "cpu-alert-1",
			Type: "cpu",
		}
		// Add another backup-age alert
		m.activeAlerts["backup-alert-2"] = &Alert{
			ID:   "backup-alert-2",
			Type: "backup-age",
		}

		if len(m.activeAlerts) != 3 {
			t.Fatalf("expected 3 alerts, got %d", len(m.activeAlerts))
		}

		m.mu.Lock()
		m.clearUnretainedRecoveryAlertsLocked("backup-age", "", nil)
		m.mu.Unlock()

		// Should have removed backup-age alerts, keeping cpu alert
		if len(m.activeAlerts) != 1 {
			t.Errorf("expected 1 alert remaining, got %d", len(m.activeAlerts))
		}
		if !testHasActiveAlert(t, m, "cpu-alert-1") {
			t.Error("expected cpu-alert-1 to remain")
		}
		if testHasActiveAlert(t, m, "backup-alert-1") {
			t.Error("expected backup-alert-1 to be cleared")
		}
		if testHasActiveAlert(t, m, "backup-alert-2") {
			t.Error("expected backup-alert-2 to be cleared")
		}
	})

	t.Run("handles nil alert in map", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Add a nil alert entry
		m.activeAlerts["nil-alert"] = nil
		// Add a valid backup-age alert
		m.activeAlerts["backup-alert"] = &Alert{
			ID:   "backup-alert",
			Type: "backup-age",
		}

		m.mu.Lock()
		m.clearUnretainedRecoveryAlertsLocked("backup-age", "", nil)
		m.mu.Unlock()

		if len(m.activeAlerts) != 1 {
			t.Errorf("expected 1 alert remaining, got %d", len(m.activeAlerts))
		}
		if _, exists := m.activeAlerts["nil-alert"]; !exists {
			t.Error("expected nil-alert map entry to remain")
		}
	})

	t.Run("empty alerts map is no-op", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.clearUnretainedRecoveryAlertsLocked("backup-age", "", nil)
		m.mu.Unlock()

		if len(m.activeAlerts) != 0 {
			t.Errorf("expected 0 alerts, got %d", len(m.activeAlerts))
		}
	})
}

func TestClearBackupAlerts(t *testing.T) {
	t.Parallel()
	// t.Parallel()
	m := newTestManager(t)

	// Add a backup-age alert
	m.activeAlerts["backup-alert"] = &Alert{
		ID:   "backup-alert",
		Type: "backup-age",
	}
	// Add a non-backup alert
	m.activeAlerts["cpu-alert"] = &Alert{
		ID:   "cpu-alert",
		Type: "cpu",
	}

	// Call the public method (handles locking internally)
	m.clearBackupAlerts()

	// Only cpu alert should remain
	if len(m.activeAlerts) != 1 {
		t.Errorf("expected 1 alert remaining, got %d", len(m.activeAlerts))
	}
	if !testHasActiveAlert(t, m, "cpu-alert") {
		t.Error("expected cpu-alert to remain")
	}
}

func TestClearSnapshotAlertsForInstanceLocked(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("clears snapshot alerts for specific instance", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Add snapshot alerts for different instances
		m.activeAlerts["snap-inst1"] = &Alert{
			ID:       "snap-inst1",
			Type:     "snapshot-age",
			Instance: "instance1",
		}
		m.activeAlerts["snap-inst2"] = &Alert{
			ID:       "snap-inst2",
			Type:     "snapshot-age",
			Instance: "instance2",
		}
		// Add a non-snapshot alert
		m.activeAlerts["cpu-alert"] = &Alert{
			ID:   "cpu-alert",
			Type: "cpu",
		}

		m.mu.Lock()
		m.clearUnretainedRecoveryAlertsLocked("snapshot-age", "instance1", nil)
		m.mu.Unlock()

		// Should keep instance2 snapshot and cpu alert
		if len(m.activeAlerts) != 2 {
			t.Errorf("expected 2 alerts remaining, got %d", len(m.activeAlerts))
		}
		if testHasActiveAlert(t, m, "snap-inst1") {
			t.Error("expected snap-inst1 to be cleared")
		}
		if !testHasActiveAlert(t, m, "snap-inst2") {
			t.Error("expected snap-inst2 to remain")
		}
	})

	t.Run("clears all snapshot alerts when instance is empty", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Add snapshot alerts for different instances
		m.activeAlerts["snap-inst1"] = &Alert{
			ID:       "snap-inst1",
			Type:     "snapshot-age",
			Instance: "instance1",
		}
		m.activeAlerts["snap-inst2"] = &Alert{
			ID:       "snap-inst2",
			Type:     "snapshot-age",
			Instance: "instance2",
		}
		// Add a non-snapshot alert
		m.activeAlerts["cpu-alert"] = &Alert{
			ID:   "cpu-alert",
			Type: "cpu",
		}

		m.mu.Lock()
		m.clearUnretainedRecoveryAlertsLocked("snapshot-age", "", nil)
		m.mu.Unlock()

		// Should keep only cpu alert
		if len(m.activeAlerts) != 1 {
			t.Errorf("expected 1 alert remaining, got %d", len(m.activeAlerts))
		}
		if !testHasActiveAlert(t, m, "cpu-alert") {
			t.Error("expected cpu-alert to remain")
		}
	})

	t.Run("handles nil alert in map", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Add nil entry and valid snapshot alert
		m.activeAlerts["nil-alert"] = nil
		m.activeAlerts["snap-alert"] = &Alert{
			ID:       "snap-alert",
			Type:     "snapshot-age",
			Instance: "inst1",
		}

		m.mu.Lock()
		m.clearUnretainedRecoveryAlertsLocked("snapshot-age", "inst1", nil)
		m.mu.Unlock()

		if len(m.activeAlerts) != 1 {
			t.Errorf("expected 1 alert remaining, got %d", len(m.activeAlerts))
		}
		if _, exists := m.activeAlerts["nil-alert"]; !exists {
			t.Error("expected nil-alert map entry to remain")
		}
	})
}

func TestClearSnapshotAlertsForInstance(t *testing.T) {
	t.Parallel()
	// t.Parallel()
	m := newTestManager(t)

	// Add a snapshot alert
	m.activeAlerts["snap-alert"] = &Alert{
		ID:       "snap-alert",
		Type:     "snapshot-age",
		Instance: "instance1",
	}

	// Call the public method (handles locking internally)
	m.clearSnapshotAlertsForInstance("instance1")

	if len(m.activeAlerts) != 0 {
		t.Errorf("expected 0 alerts remaining, got %d", len(m.activeAlerts))
	}
}

func TestApplyGlobalOfflineSettingsLocked(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("DisableAllNodesOffline clears node offline alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Add node offline alerts
		node1State, node1Alert := testNewCanonicalAlert("node1", canonicalConnectivitySpecID("node1"), string(alertspecs.AlertSpecKindConnectivity), "offline")
		node1Alert.Metadata = map[string]interface{}{"resourceType": "node"}
		node2State, node2Alert := testNewCanonicalAlert("node2", canonicalConnectivitySpecID("node2"), string(alertspecs.AlertSpecKindConnectivity), "offline")
		node2Alert.Metadata = map[string]interface{}{"resourceType": "node"}
		m.setActiveAlertNoLock(node1State, node1Alert)
		m.setActiveAlertNoLock(node2State, node2Alert)
		// Add non-node alert
		m.activeAlerts["cpu-alert"] = &Alert{ID: "cpu-alert", Type: "cpu"}

		m.config.DisableAllNodesOffline = true

		m.mu.Lock()
		m.applyGlobalOfflineSettingsLocked()
		m.mu.Unlock()

		// Node alerts should be cleared
		if testHasActiveAlert(t, m, node1State) {
			t.Error("expected canonical node1 connectivity alert to be cleared")
		}
		if testHasActiveAlert(t, m, node2State) {
			t.Error("expected canonical node2 connectivity alert to be cleared")
		}
		// Non-node alert should remain
		if !testHasActiveAlert(t, m, "cpu-alert") {
			t.Error("expected cpu-alert to remain")
		}
	})

	t.Run("DisableAllPBSOffline clears PBS offline alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Add PBS offline alerts
		pbsState, pbsAlert := testNewCanonicalAlert("pbs1", canonicalConnectivitySpecID("pbs1"), string(alertspecs.AlertSpecKindConnectivity), "offline")
		pbsAlert.Metadata = map[string]interface{}{"resourceType": "pbs"}
		m.setActiveAlertNoLock(pbsState, pbsAlert)
		// Add non-PBS alert
		m.activeAlerts["cpu-alert"] = &Alert{ID: "cpu-alert", Type: "cpu"}

		m.config.DisableAllPBSOffline = true

		m.mu.Lock()
		m.applyGlobalOfflineSettingsLocked()
		m.mu.Unlock()

		// PBS alert should be cleared
		if testHasActiveAlert(t, m, pbsState) {
			t.Error("expected canonical PBS connectivity alert to be cleared")
		}
		// Non-PBS alert should remain
		if !testHasActiveAlert(t, m, "cpu-alert") {
			t.Error("expected cpu-alert to remain")
		}
	})

	t.Run("DisableAllGuestsOffline clears guest powered off alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Add guest powered off alerts
		guestState, guestAlert := testNewCanonicalAlert("vm1", canonicalPoweredStateSpecID("vm1"), string(alertspecs.AlertSpecKindPoweredState), "powered-off")
		m.setActiveAlertNoLock(guestState, guestAlert)
		// Add non-guest alert
		m.activeAlerts["cpu-alert"] = &Alert{ID: "cpu-alert", Type: "cpu"}

		m.config.DisableAllGuestsOffline = true

		m.mu.Lock()
		m.applyGlobalOfflineSettingsLocked()
		m.mu.Unlock()

		// Guest alert should be cleared
		if testHasActiveAlert(t, m, guestState) {
			t.Error("expected canonical guest powered-state alert to be cleared")
		}
		// Non-guest alert should remain
		if !testHasActiveAlert(t, m, "cpu-alert") {
			t.Error("expected cpu-alert to remain")
		}
	})

	t.Run("DisableAllDockerHostsOffline clears docker host alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Add docker host offline alerts
		dockerState, dockerAlert := testNewCanonicalAlert("docker:host1", canonicalConnectivitySpecID("docker:host1"), string(alertspecs.AlertSpecKindConnectivity), "offline")
		dockerAlert.Metadata = map[string]interface{}{"resourceType": "docker-host"}
		m.setActiveAlertNoLock(dockerState, dockerAlert)
		// Add non-docker host alert
		m.activeAlerts["cpu-alert"] = &Alert{ID: "cpu-alert", Type: "cpu"}

		m.config.DisableAllDockerHostsOffline = true

		m.mu.Lock()
		m.applyGlobalOfflineSettingsLocked()
		m.mu.Unlock()

		// Docker host alert should be cleared
		if testHasActiveAlert(t, m, dockerState) {
			t.Error("expected canonical docker host connectivity alert to be cleared")
		}
		// Non-docker host alert should remain
		if !testHasActiveAlert(t, m, "cpu-alert") {
			t.Error("expected cpu-alert to remain")
		}
	})

	t.Run("DisableAllDockerContainers clears docker container alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Add docker container alerts
		m.activeAlerts["docker-container-unhealthy-c1"] = &Alert{ID: "docker-container-unhealthy-c1", Type: "unhealthy"}
		m.activeAlerts["docker-container-exited-c2"] = &Alert{ID: "docker-container-exited-c2", Type: "exited"}
		// Add non-container alert
		m.activeAlerts["cpu-alert"] = &Alert{ID: "cpu-alert", Type: "cpu"}
		// Add tracking state
		m.dockerRestartTracking["c1"] = &dockerRestartRecord{count: 5}

		m.config.DisableAllDockerContainers = true

		m.mu.Lock()
		m.applyGlobalOfflineSettingsLocked()
		m.mu.Unlock()

		// Docker container alerts should be cleared
		if testHasActiveAlert(t, m, "docker-container-unhealthy-c1") {
			t.Error("expected docker-container-unhealthy-c1 to be cleared")
		}
		if testHasActiveAlert(t, m, "docker-container-exited-c2") {
			t.Error("expected docker-container-exited-c2 to be cleared")
		}
		// Non-container alert should remain
		if !testHasActiveAlert(t, m, "cpu-alert") {
			t.Error("expected cpu-alert to remain")
		}
		// Tracking state should be reset
		if len(m.dockerRestartTracking) != 0 {
			t.Errorf("expected dockerRestartTracking to be empty, got %d entries", len(m.dockerRestartTracking))
		}
	})

	t.Run("DisableAllDockerServices clears docker service alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Add docker service alerts
		m.activeAlerts["docker-service-unhealthy-svc1"] = &Alert{ID: "docker-service-unhealthy-svc1", Type: "unhealthy"}
		// Add non-service alert
		m.activeAlerts["cpu-alert"] = &Alert{ID: "cpu-alert", Type: "cpu"}

		m.config.DisableAllDockerServices = true

		m.mu.Lock()
		m.applyGlobalOfflineSettingsLocked()
		m.mu.Unlock()

		// Docker service alert should be cleared
		if testHasActiveAlert(t, m, "docker-service-unhealthy-svc1") {
			t.Error("expected docker-service-unhealthy-svc1 to be cleared")
		}
		// Non-service alert should remain
		if !testHasActiveAlert(t, m, "cpu-alert") {
			t.Error("expected cpu-alert to remain")
		}
	})

	t.Run("no settings enabled does nothing", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Add various alerts
		m.activeAlerts["node-offline-node1"] = &Alert{ID: "node-offline-node1", Type: "offline"}
		m.activeAlerts["pbs-offline-pbs1"] = &Alert{ID: "pbs-offline-pbs1", Type: "offline"}
		m.activeAlerts["docker-container-unhealthy-c1"] = &Alert{ID: "docker-container-unhealthy-c1", Type: "unhealthy"}

		// All disable settings are false by default

		m.mu.Lock()
		m.applyGlobalOfflineSettingsLocked()
		m.mu.Unlock()

		// All alerts should remain
		if len(m.activeAlerts) != 3 {
			t.Errorf("expected 3 alerts to remain, got %d", len(m.activeAlerts))
		}
	})
}

func TestHandleHostOffline(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("empty host ID returns early", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.config.Enabled = true

		host := models.Host{ID: "", Hostname: "test-host"}
		m.HandleHostOffline(host)

		// No alert should be created
		if len(m.activeAlerts) != 0 {
			t.Errorf("expected 0 alerts, got %d", len(m.activeAlerts))
		}
	})

	t.Run("alerts disabled returns early", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.config.Enabled = false

		host := models.Host{ID: "host1", Hostname: "test-host"}
		m.HandleHostOffline(host)

		// No alert should be created
		if len(m.activeAlerts) != 0 {
			t.Errorf("expected 0 alerts, got %d", len(m.activeAlerts))
		}
	})

	t.Run("DisableAllAgentsOffline clears alert and returns", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.config.Enabled = true
		m.config.DisableAllAgentsOffline = true

		// Pre-create an alert and confirmation
		alertID := "host-offline-host1"
		m.activeAlerts[alertID] = &Alert{ID: alertID, Type: "host-offline"}

		host := models.Host{ID: "host1", Hostname: "test-host"}
		m.HandleHostOffline(host)

		// Alert should be cleared and confirmations removed
		if testHasActiveAlert(t, m, alertID) {
			t.Error("expected alert to be cleared")
		}
		if testCoreHasIncident(m, hostResourceID("host1"), canonicalConnectivitySpecID(hostResourceID("host1"))) {
			t.Error("expected offlineConfirmations to be cleared")
		}
	})

	t.Run("override DisableConnectivity clears alert and returns", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.config.Enabled = true
		m.config.Overrides = map[string]ThresholdConfig{
			"host1": {DisableConnectivity: true},
		}

		// Pre-create an alert and confirmation
		alertID := "host-offline-host1"
		m.activeAlerts[alertID] = &Alert{ID: alertID, Type: "host-offline"}

		host := models.Host{ID: "host1", Hostname: "test-host"}
		m.HandleHostOffline(host)

		// Alert should be cleared and confirmations removed
		if testHasActiveAlert(t, m, alertID) {
			t.Error("expected alert to be cleared")
		}
		if testCoreHasIncident(m, hostResourceID("host1"), canonicalConnectivitySpecID(hostResourceID("host1"))) {
			t.Error("expected offlineConfirmations to be cleared")
		}
	})

	t.Run("linked node override DisableConnectivity clears alert and returns", func(t *testing.T) {
		m := newTestManager(t)
		m.config.Enabled = true
		m.config.Overrides = map[string]ThresholdConfig{
			"cluster-node1": {DisableConnectivity: true},
		}

		alertID := canonicalConnectivityStateID(hostResourceID("host1"))
		m.activeAlerts[alertID] = &Alert{ID: alertID, Type: "host-offline"}

		host := models.Host{ID: "host1", Hostname: "test-host", LinkedNodeID: "cluster-node1"}
		m.HandleHostOffline(host)

		if testHasActiveAlert(t, m, alertID) {
			t.Error("expected alert to be cleared")
		}
		if testCoreHasIncident(m, hostResourceID("host1"), canonicalConnectivitySpecID(hostResourceID("host1"))) {
			t.Error("expected offlineConfirmations to be cleared")
		}
	})

	t.Run("override Disabled clears alert and returns", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.config.Enabled = true
		m.config.Overrides = map[string]ThresholdConfig{
			"host1": {Disabled: true},
		}

		host := models.Host{ID: "host1", Hostname: "test-host"}
		m.HandleHostOffline(host)

		// No alert should be created
		if len(m.activeAlerts) != 0 {
			t.Errorf("expected 0 alerts, got %d", len(m.activeAlerts))
		}
	})

	t.Run("existing alert updates LastSeen", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.config.Enabled = true

		alertID := canonicalConnectivityStateID(hostResourceID("host1"))
		oldTime := time.Now().Add(-1 * time.Hour)
		_, existing := testNewCanonicalAlert(hostResourceID("host1"), canonicalConnectivitySpecID(hostResourceID("host1")), string(alertspecs.AlertSpecKindConnectivity), "host-offline")
		existing.LastSeen = oldTime
		m.setActiveAlertNoLock(alertID, existing)

		host := models.Host{ID: "host1", Hostname: "test-host"}
		m.HandleHostOffline(host)

		// LastSeen should be updated
		active := testRequireActiveAlert(t, m, alertID)
		if active.LastSeen.Before(time.Now().Add(-1 * time.Minute)) {
			t.Errorf("expected LastSeen to be updated to recent time, got %v", active.LastSeen)
		}
	})

	t.Run("insufficient confirmations waits", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.config.Enabled = true

		host := models.Host{ID: "host1", Hostname: "test-host"}
		resourceKey := hostResourceID(host.ID)

		// First two calls should not create alert
		m.HandleHostOffline(host)
		if len(m.activeAlerts) != 0 {
			t.Errorf("expected 0 alerts after 1st call, got %d", len(m.activeAlerts))
		}
		if testCoreConfirmations(m, resourceKey, canonicalConnectivitySpecID(resourceKey)) != 1 {
			t.Errorf("expected 1 confirmation, got %d", testCoreConfirmations(m, resourceKey, canonicalConnectivitySpecID(resourceKey)))
		}

		m.HandleHostOffline(host)
		if len(m.activeAlerts) != 0 {
			t.Errorf("expected 0 alerts after 2nd call, got %d", len(m.activeAlerts))
		}
		if testCoreConfirmations(m, resourceKey, canonicalConnectivitySpecID(resourceKey)) != 2 {
			t.Errorf("expected 2 confirmations, got %d", testCoreConfirmations(m, resourceKey, canonicalConnectivitySpecID(resourceKey)))
		}
	})

	t.Run("sufficient confirmations creates alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.config.Enabled = true

		host := models.Host{
			ID:          "host1",
			Hostname:    "test-host",
			DisplayName: "Test Host",
			Platform:    "linux",
			OSName:      "Ubuntu",
			OSVersion:   "22.04",
		}

		// Make 3 calls to reach required confirmations
		m.HandleHostOffline(host)
		m.HandleHostOffline(host)
		m.HandleHostOffline(host)

		// Alert should now be created
		alertID := "host-offline-host1"
		alert, exists := testLookupActiveAlert(t, m, alertID)
		if !exists {
			t.Fatal("expected alert to be created after 3 confirmations")
		}
		if alert.Type != "host-offline" {
			t.Errorf("expected type 'host-offline', got '%s'", alert.Type)
		}
		if alert.Level != AlertLevelCritical {
			t.Errorf("expected level Critical, got '%s'", alert.Level)
		}
		if alert.ResourceName == "" {
			t.Error("expected ResourceName to be set")
		}
		if got := alert.Metadata["canonicalAlertKind"]; got != "connectivity" {
			t.Fatalf("canonicalAlertKind = %v, want connectivity", got)
		}
		if got := alert.Metadata["canonicalSpecID"]; got != hostResourceID(host.ID)+"-connectivity" {
			t.Fatalf("canonicalSpecID = %v, want %s", got, hostResourceID(host.ID)+"-connectivity")
		}
	})
}

func TestReevaluateActiveAlertsLocked(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("empty alerts map is no-op", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.reevaluateActiveAlertsLocked()
		m.mu.Unlock()

		if len(m.activeAlerts) != 0 {
			t.Errorf("expected 0 alerts, got %d", len(m.activeAlerts))
		}
	})

	t.Run("alert with insufficient ID parts is skipped", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Identifier without a parseable metric suffix
		m.activeAlerts["singlepart"] = &Alert{ID: "singlepart", Type: "cpu", Value: 90}

		m.mu.Lock()
		m.reevaluateActiveAlertsLocked()
		m.mu.Unlock()

		// Alert should remain (skipped due to ID format)
		if !testHasActiveAlert(t, m, "singlepart") {
			t.Error("expected singlepart alert to remain")
		}
	})

	t.Run("DisableAllPMG resolves PMG queue alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Add PMG queue alert
		m.activeAlerts["pmg-queue-cpu"] = &Alert{
			ID:   "pmg-queue-cpu",
			Type: "queue-depth",
		}

		m.config.DisableAllPMG = true

		m.mu.Lock()
		m.reevaluateActiveAlertsLocked()
		m.mu.Unlock()

		// PMG alert should be resolved
		if testHasActiveAlert(t, m, "pmg-queue-cpu") {
			t.Error("expected PMG alert to be resolved")
		}
	})

	t.Run("DisableAllAgents resolves Agent alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Add agent alert with resourceType metadata
		m.activeAlerts["host-1-cpu"] = &Alert{
			ID:    "host-1-cpu",
			Type:  "cpu",
			Value: 90,
			Metadata: map[string]interface{}{
				"resourceType": "Agent",
			},
		}

		m.config.DisableAllAgents = true

		m.mu.Lock()
		m.reevaluateActiveAlertsLocked()
		m.mu.Unlock()

		// Agent alert should be resolved
		if testHasActiveAlert(t, m, "host-1-cpu") {
			t.Error("expected Agent alert to be resolved")
		}
	})

	t.Run("Docker host offline alerts are skipped", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Add docker host offline alert
		m.activeAlerts["docker-host-1-offline"] = &Alert{
			ID:   "docker-host-1-offline",
			Type: "docker-host-offline",
		}

		m.mu.Lock()
		m.reevaluateActiveAlertsLocked()
		m.mu.Unlock()

		// Docker host offline alert should remain (skipped)
		if !testHasActiveAlert(t, m, "docker-host-1-offline") {
			t.Error("expected docker-host-offline alert to remain")
		}
	})

	t.Run("DisableAllDockerHosts resolves dockerhost alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Add docker-host metric alert
		m.activeAlerts["docker-host-1-cpu"] = &Alert{
			ID:    "docker-host-1-cpu",
			Type:  "cpu",
			Value: 90,
			Metadata: map[string]interface{}{
				"resourceType": "docker-host",
			},
		}

		m.config.DisableAllDockerHosts = true

		m.mu.Lock()
		m.reevaluateActiveAlertsLocked()
		m.mu.Unlock()

		// Dockerhost alert should be resolved
		if testHasActiveAlert(t, m, "docker-host-1-cpu") {
			t.Error("expected dockerhost alert to be resolved")
		}
	})

	t.Run("DisableAllNodes resolves Node alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Add node alert with Instance = "Node"
		state, alert := testNewCanonicalAlert("node1", canonicalMetricSpecID("node1", "cpu"), string(alertspecs.AlertSpecKindMetricThreshold), "cpu")
		alert.Value = 90
		alert.Instance = "Node"
		m.setActiveAlertNoLock(state, alert)

		m.config.DisableAllNodes = true

		m.mu.Lock()
		m.reevaluateActiveAlertsLocked()
		m.mu.Unlock()

		// Node alert should be resolved
		if testHasActiveAlert(t, m, state) {
			t.Error("expected Node alert to be resolved")
		}
	})

	t.Run("DisableAllStorage resolves Storage alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Add storage alert with Instance = "Storage"
		m.activeAlerts["storage1-usage"] = &Alert{
			ID:       "storage1-usage",
			Type:     "usage",
			Value:    90,
			Instance: "Storage",
		}

		m.config.DisableAllStorage = true

		m.mu.Lock()
		m.reevaluateActiveAlertsLocked()
		m.mu.Unlock()

		// Storage alert should be resolved
		if testHasActiveAlert(t, m, "storage1-usage") {
			t.Error("expected Storage alert to be resolved")
		}
	})

	t.Run("DisableAllPBS resolves PBS alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Add PBS alert with Instance = "PBS"
		m.activeAlerts["pbs1-cpu"] = &Alert{
			ID:       "pbs1-cpu",
			Type:     "cpu",
			Value:    90,
			Instance: "PBS",
		}

		m.config.DisableAllPBS = true

		m.mu.Lock()
		m.reevaluateActiveAlertsLocked()
		m.mu.Unlock()

		// PBS alert should be resolved
		if testHasActiveAlert(t, m, "pbs1-cpu") {
			t.Error("expected PBS alert to be resolved")
		}
	})

	t.Run("DisableAllGuests resolves Guest alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Add guest alert with Instance set to something other than "Node"/"Storage"/"PBS"
		// Note: If both Instance and Node are empty, it matches the node branch
		m.activeAlerts["guest1-cpu"] = &Alert{
			ID:       "guest1-cpu",
			Type:     "cpu",
			Value:    90,
			Instance: "qemu/100", // Guest instance
			Node:     "pve1",     // Different from Instance, so doesn't match node branch
		}

		m.config.DisableAllGuests = true

		m.mu.Lock()
		m.reevaluateActiveAlertsLocked()
		m.mu.Unlock()

		// Guest alert should be resolved
		if testHasActiveAlert(t, m, "guest1-cpu") {
			t.Error("expected Guest alert to be resolved")
		}
	})

	t.Run("alert with disabled override is resolved", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Add guest alert with override
		state, alert := testNewCanonicalAlert("guest1", canonicalMetricSpecID("guest1", "cpu"), string(alertspecs.AlertSpecKindMetricThreshold), "cpu")
		alert.Value = 90
		alert.Instance = "qemu/100"
		alert.Node = "pve1"
		m.setActiveAlertNoLock(state, alert)
		m.config.Overrides = map[string]ThresholdConfig{
			"guest1": {Disabled: true},
		}

		m.mu.Lock()
		m.reevaluateActiveAlertsLocked()
		m.mu.Unlock()

		// Alert should be resolved due to disabled override
		if testHasActiveAlert(t, m, state) {
			t.Error("expected alert with disabled override to be resolved")
		}
	})

	t.Run("alert below clear threshold is resolved", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Add guest alert below new clear threshold
		m.activeAlerts["guest1-cpu"] = &Alert{
			ID:        "guest1-cpu",
			Type:      "cpu",
			Value:     70, // Below clear threshold
			Threshold: 80,
			Instance:  "qemu/100",
			Node:      "pve1",
		}
		m.config.GuestDefaults.CPU = &HysteresisThreshold{Trigger: 80, Clear: 75}

		m.mu.Lock()
		m.reevaluateActiveAlertsLocked()
		m.mu.Unlock()

		// Alert should be resolved (value 70 < clear 75)
		if testHasActiveAlert(t, m, "guest1-cpu") {
			t.Error("expected alert below clear threshold to be resolved")
		}
	})

	t.Run("alert between clear and trigger is resolved on config change", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Add guest alert between clear and new higher trigger
		m.activeAlerts["guest1-cpu"] = &Alert{
			ID:        "guest1-cpu",
			Type:      "cpu",
			Value:     85, // Between clear (75) and new trigger (90)
			Threshold: 80,
			Instance:  "qemu/100",
			Node:      "pve1",
		}
		m.config.GuestDefaults.CPU = &HysteresisThreshold{Trigger: 90, Clear: 75}

		m.mu.Lock()
		m.reevaluateActiveAlertsLocked()
		m.mu.Unlock()

		// Alert should be resolved (value 85 < trigger 90)
		if testHasActiveAlert(t, m, "guest1-cpu") {
			t.Error("expected alert between thresholds to be resolved")
		}
	})
}

func TestHandleHostRemoved(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("empty host ID is no-op", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.activeAlerts["host-offline-host1"] = &Alert{ID: "host-offline-host1"}
		m.mu.Unlock()

		// Empty ID host
		m.HandleHostRemoved(models.Host{ID: ""})

		// Alert should still exist
		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "host-offline-host1")
		m.mu.RUnlock()
		if !exists {
			t.Error("expected alert to remain when empty host ID passed")
		}
	})

	t.Run("clears host offline alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Enabled = true
		m.activeAlerts["host-offline-host1"] = &Alert{
			ID:         "host-offline-host1",
			ResourceID: hostResourceID("host1"),
		}
		m.mu.Unlock()

		m.HandleHostRemoved(models.Host{ID: "host1", Hostname: "testhost"})

		m.mu.RLock()
		_, alertExists := testLookupActiveAlert(t, m, "host-offline-host1")
		confirmExists := testCoreHasIncident(m, hostResourceID("host1"), canonicalConnectivitySpecID(hostResourceID("host1")))
		m.mu.RUnlock()

		if alertExists {
			t.Error("expected host offline alert to be cleared")
		}
		if confirmExists {
			t.Error("expected offline confirmations to be cleared")
		}
	})

	t.Run("clears host metric alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Enabled = true
		cpuState, cpuAlert := testNewCanonicalAlert(hostResourceID("host1"), canonicalMetricSpecID(hostResourceID("host1"), "cpu"), string(alertspecs.AlertSpecKindMetricThreshold), "cpu")
		memState, memAlert := testNewCanonicalAlert(hostResourceID("host1"), canonicalMetricSpecID(hostResourceID("host1"), "memory"), string(alertspecs.AlertSpecKindMetricThreshold), "memory")
		m.setActiveAlertNoLock(cpuState, cpuAlert)
		m.setActiveAlertNoLock(memState, memAlert)
		m.mu.Unlock()

		m.HandleHostRemoved(models.Host{ID: "host1", Hostname: "testhost"})

		m.mu.RLock()
		_, cpuExists := testLookupActiveAlert(t, m, cpuState)
		_, memExists := testLookupActiveAlert(t, m, memState)
		m.mu.RUnlock()

		if cpuExists {
			t.Error("expected host CPU alert to be cleared")
		}
		if memExists {
			t.Error("expected host memory alert to be cleared")
		}
	})

	t.Run("clears host disk alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Enabled = true
		// Add disk alerts for host
		m.activeAlerts["agent:host1/disk:sda-usage"] = &Alert{
			ID:         "agent:host1/disk:sda-usage",
			ResourceID: fmt.Sprintf("%s/disk:sda", hostResourceID("host1")),
		}
		m.activeAlerts["agent:host1/disk:sdb-usage"] = &Alert{
			ID:         "agent:host1/disk:sdb-usage",
			ResourceID: fmt.Sprintf("%s/disk:sdb", hostResourceID("host1")),
		}
		m.mu.Unlock()

		m.HandleHostRemoved(models.Host{ID: "host1", Hostname: "testhost"})

		m.mu.RLock()
		_, sda := testLookupActiveAlert(t, m, "agent:host1/disk:sda-usage")
		_, sdb := testLookupActiveAlert(t, m, "agent:host1/disk:sdb-usage")
		m.mu.RUnlock()

		if sda {
			t.Error("expected host disk sda alert to be cleared")
		}
		if sdb {
			t.Error("expected host disk sdb alert to be cleared")
		}
	})

	t.Run("clears all alert types together", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Enabled = true
		// Add multiple alert types
		offlineState, offlineAlert := testNewCanonicalAlert(hostResourceID("host1"), canonicalConnectivitySpecID(hostResourceID("host1")), string(alertspecs.AlertSpecKindConnectivity), "host-offline")
		cpuState, cpuAlert := testNewCanonicalAlert(hostResourceID("host1"), canonicalMetricSpecID(hostResourceID("host1"), "cpu"), string(alertspecs.AlertSpecKindMetricThreshold), "cpu")
		memState, memAlert := testNewCanonicalAlert(hostResourceID("host1"), canonicalMetricSpecID(hostResourceID("host1"), "memory"), string(alertspecs.AlertSpecKindMetricThreshold), "memory")
		m.setActiveAlertNoLock(offlineState, offlineAlert)
		m.setActiveAlertNoLock(cpuState, cpuAlert)
		m.setActiveAlertNoLock(memState, memAlert)
		m.activeAlerts["agent:host1/disk:sda-usage"] = &Alert{ID: "agent:host1/disk:sda-usage", ResourceID: fmt.Sprintf("%s/disk:sda", hostResourceID("host1"))}
		m.mu.Unlock()

		m.HandleHostRemoved(models.Host{ID: "host1", Hostname: "testhost"})

		m.mu.RLock()
		alertCount := 0
		for id := range m.activeAlerts {
			if strings.Contains(id, "host1") {
				alertCount++
			}
		}
		confirmExists := testCoreHasIncident(m, hostResourceID("host1"), canonicalConnectivitySpecID(hostResourceID("host1")))
		m.mu.RUnlock()

		if alertCount > 0 {
			t.Errorf("expected all host1 alerts to be cleared, got %d remaining", alertCount)
		}
		if confirmExists {
			t.Error("expected offline confirmations to be cleared")
		}
	})
}

func TestReevaluateGuestAlert(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("no active alerts is no-op", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Enabled = true
		m.config.GuestDefaults.CPU = &HysteresisThreshold{Trigger: 80, Clear: 70}
		m.mu.Unlock()

		// No alerts exist - should not panic
		m.ReevaluateGuestAlert(nil, "guest1")

		m.mu.RLock()
		count := len(m.activeAlerts)
		m.mu.RUnlock()
		if count != 0 {
			t.Errorf("expected 0 alerts, got %d", count)
		}
	})

	t.Run("clears alert when threshold disabled (nil)", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Enabled = true
		m.activeAlerts["guest1-cpu"] = &Alert{
			ID:    "guest1-cpu",
			Type:  "cpu",
			Value: 90,
		}
		m.config.GuestDefaults.CPU = nil // Disabled
		m.mu.Unlock()

		m.ReevaluateGuestAlert(nil, "guest1")

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "guest1-cpu")
		m.mu.RUnlock()
		if exists {
			t.Error("expected alert to be cleared when threshold is nil")
		}
	})

	t.Run("clears alert when trigger is zero", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Enabled = true
		m.activeAlerts["guest1-memory"] = &Alert{
			ID:    "guest1-memory",
			Type:  "memory",
			Value: 85,
		}
		m.config.GuestDefaults.Memory = &HysteresisThreshold{Trigger: 0, Clear: 0}
		m.mu.Unlock()

		m.ReevaluateGuestAlert(nil, "guest1")

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "guest1-memory")
		m.mu.RUnlock()
		if exists {
			t.Error("expected alert to be cleared when trigger is 0")
		}
	})

	t.Run("clears alert when value below clear threshold", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Enabled = true
		m.activeAlerts["guest1-cpu"] = &Alert{
			ID:    "guest1-cpu",
			Type:  "cpu",
			Value: 65, // Below clear threshold of 70
		}
		m.config.GuestDefaults.CPU = &HysteresisThreshold{Trigger: 80, Clear: 70}
		m.mu.Unlock()

		m.ReevaluateGuestAlert(nil, "guest1")

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "guest1-cpu")
		m.mu.RUnlock()
		if exists {
			t.Error("expected alert to be cleared when value below clear threshold")
		}
	})

	t.Run("clears alert when value below trigger threshold", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Enabled = true
		m.activeAlerts["guest1-disk"] = &Alert{
			ID:    "guest1-disk",
			Type:  "disk",
			Value: 75, // Below trigger of 80
		}
		m.config.GuestDefaults.Disk = &HysteresisThreshold{Trigger: 80, Clear: 70}
		m.mu.Unlock()

		m.ReevaluateGuestAlert(nil, "guest1")

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "guest1-disk")
		m.mu.RUnlock()
		if exists {
			t.Error("expected alert to be cleared when value below trigger")
		}
	})

	t.Run("keeps alert when value above both thresholds", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Enabled = true
		m.activeAlerts["guest1-cpu"] = &Alert{
			ID:    "guest1-cpu",
			Type:  "cpu",
			Value: 90, // Above both trigger (80) and clear (70)
		}
		m.config.GuestDefaults.CPU = &HysteresisThreshold{Trigger: 80, Clear: 70}
		m.mu.Unlock()

		m.ReevaluateGuestAlert(nil, "guest1")

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "guest1-cpu")
		m.mu.RUnlock()
		if !exists {
			t.Error("expected alert to remain when value above thresholds")
		}
	})

	t.Run("processes all metric types", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Enabled = true
		// Add alerts for all metric types with values below threshold
		metrics := []string{"cpu", "memory", "disk", "diskRead", "diskWrite", "networkIn", "networkOut"}
		for _, metric := range metrics {
			m.activeAlerts[fmt.Sprintf("guest1-%s", metric)] = &Alert{
				ID:    fmt.Sprintf("guest1-%s", metric),
				Type:  metric,
				Value: 50, // Below threshold
			}
		}
		threshold := &HysteresisThreshold{Trigger: 80, Clear: 70}
		m.config.GuestDefaults.CPU = threshold
		m.config.GuestDefaults.Memory = threshold
		m.config.GuestDefaults.Disk = threshold
		m.config.GuestDefaults.DiskRead = threshold
		m.config.GuestDefaults.DiskWrite = threshold
		m.config.GuestDefaults.NetworkIn = threshold
		m.config.GuestDefaults.NetworkOut = threshold
		m.mu.Unlock()

		m.ReevaluateGuestAlert(nil, "guest1")

		m.mu.RLock()
		remaining := len(m.activeAlerts)
		m.mu.RUnlock()
		if remaining != 0 {
			t.Errorf("expected all alerts to be cleared, got %d remaining", remaining)
		}
	})

	t.Run("clears pending alert when threshold disabled", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Enabled = true
		state, alert := testNewCanonicalAlert("guest1", canonicalMetricSpecID("guest1", "cpu"), string(alertspecs.AlertSpecKindMetricThreshold), "cpu")
		alert.Value = 90
		m.setActiveAlertNoLock(state, alert)
		m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: "guest1", Key: canonicalMetricSpecID("guest1", "cpu"), Matched: true, Severity: reducer.SeverityWarning, ObservedAt: time.Now()}, reducer.DiscreteRule{Confirmations: 3})
		m.config.GuestDefaults.CPU = nil // Disabled
		m.mu.Unlock()

		m.ReevaluateGuestAlert(nil, "guest1")

		m.mu.RLock()
		_, alertExists := testLookupActiveAlert(t, m, state)
		pendingExists := testCoreIsPending(m, "guest1", canonicalMetricSpecID("guest1", "cpu"))
		m.mu.RUnlock()
		if alertExists {
			t.Error("expected active alert to be cleared")
		}
		if pendingExists {
			t.Error("expected pending alert to be cleared")
		}
	})

	t.Run("uses clear equals trigger when clear is zero", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Enabled = true
		m.activeAlerts["guest1-cpu"] = &Alert{
			ID:    "guest1-cpu",
			Type:  "cpu",
			Value: 75, // Below trigger of 80
		}
		// Clear is 0, so it should use trigger (80) as clear threshold
		m.config.GuestDefaults.CPU = &HysteresisThreshold{Trigger: 80, Clear: 0}
		m.mu.Unlock()

		m.ReevaluateGuestAlert(nil, "guest1")

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "guest1-cpu")
		m.mu.RUnlock()
		if exists {
			t.Error("expected alert to be cleared when value below trigger (used as clear)")
		}
	})

	t.Run("ignores alerts for different guests", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Enabled = true
		m.activeAlerts["guest1-cpu"] = &Alert{
			ID:    "guest1-cpu",
			Type:  "cpu",
			Value: 50, // Below threshold
		}
		m.activeAlerts["guest2-cpu"] = &Alert{
			ID:    "guest2-cpu",
			Type:  "cpu",
			Value: 50, // Below threshold
		}
		m.config.GuestDefaults.CPU = &HysteresisThreshold{Trigger: 80, Clear: 70}
		m.mu.Unlock()

		// Only reevaluate guest1
		m.ReevaluateGuestAlert(nil, "guest1")

		m.mu.RLock()
		_, guest1Exists := testLookupActiveAlert(t, m, "guest1-cpu")
		_, guest2Exists := testLookupActiveAlert(t, m, "guest2-cpu")
		m.mu.RUnlock()

		if guest1Exists {
			t.Error("expected guest1 alert to be cleared")
		}
		if !guest2Exists {
			t.Error("expected guest2 alert to remain (not reevaluated)")
		}
	})
}

func TestHandleDockerHostOffline(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("empty host ID is no-op", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Enabled = true
		initialCount := len(m.activeAlerts)
		m.mu.Unlock()

		m.HandleDockerHostOffline(models.DockerHost{ID: ""})

		m.mu.RLock()
		finalCount := len(m.activeAlerts)
		m.mu.RUnlock()
		if finalCount != initialCount {
			t.Error("expected no change when empty host ID passed")
		}
	})

	t.Run("disabled alerts is no-op", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Enabled = false
		m.mu.Unlock()

		m.HandleDockerHostOffline(models.DockerHost{ID: "docker1", DisplayName: "Docker Host 1"})

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "docker-host-offline-docker1")
		m.mu.RUnlock()
		if exists {
			t.Error("expected no alert when alerts are disabled")
		}
	})

	t.Run("DisableAllDockerHostsOffline clears tracking and alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Enabled = true
		m.config.DisableAllDockerHostsOffline = true
		state, alert := testNewCanonicalAlert("docker:docker1", canonicalConnectivitySpecID("docker:docker1"), string(alertspecs.AlertSpecKindConnectivity), "docker-host-offline")
		m.setActiveAlertNoLock(state, alert)
		m.mu.Unlock()

		m.HandleDockerHostOffline(models.DockerHost{ID: "docker1", DisplayName: "Docker Host 1"})

		m.mu.RLock()
		_, alertExists := testLookupActiveAlert(t, m, state)
		countExists := testCoreHasIncident(m, "docker:docker1", canonicalConnectivitySpecID("docker:docker1"))
		m.mu.RUnlock()
		if alertExists {
			t.Error("expected alert to be cleared")
		}
		if countExists {
			t.Error("expected offline count to be cleared")
		}
	})

	t.Run("override DisableConnectivity clears tracking and alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Enabled = true
		m.config.Overrides = map[string]ThresholdConfig{
			"docker1": {DisableConnectivity: true},
		}
		state, alert := testNewCanonicalAlert("docker:docker1", canonicalConnectivitySpecID("docker:docker1"), string(alertspecs.AlertSpecKindConnectivity), "docker-host-offline")
		m.setActiveAlertNoLock(state, alert)
		m.mu.Unlock()

		m.HandleDockerHostOffline(models.DockerHost{ID: "docker1", DisplayName: "Docker Host 1"})

		m.mu.RLock()
		_, alertExists := testLookupActiveAlert(t, m, state)
		countExists := testCoreHasIncident(m, "docker:docker1", canonicalConnectivitySpecID("docker:docker1"))
		m.mu.RUnlock()
		if alertExists {
			t.Error("expected alert to be cleared with override")
		}
		if countExists {
			t.Error("expected offline count to be cleared with override")
		}
	})

	t.Run("existing alert updates LastSeen", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		oldTime := time.Now().Add(-1 * time.Hour)
		m.mu.Lock()
		m.config.Enabled = true
		state, existing := testNewCanonicalAlert("docker:docker1", canonicalConnectivitySpecID("docker:docker1"), string(alertspecs.AlertSpecKindConnectivity), "docker-host-offline")
		existing.LastSeen = oldTime
		m.setActiveAlertNoLock(state, existing)
		m.mu.Unlock()

		m.HandleDockerHostOffline(models.DockerHost{ID: "docker1", DisplayName: "Docker Host 1"})

		m.mu.RLock()
		active := testRequireActiveAlert(t, m, state)
		m.mu.RUnlock()
		if active == nil {
			t.Fatal("expected alert to exist")
		}
		if !active.LastSeen.After(oldTime) {
			t.Error("expected LastSeen to be updated")
		}
	})

	t.Run("requires 3 confirmations before alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Enabled = true
		m.mu.Unlock()

		host := models.DockerHost{ID: "docker1", DisplayName: "Docker Host 1", Hostname: "docker-server"}

		// First call - confirmation 1
		m.HandleDockerHostOffline(host)
		m.mu.RLock()
		count1 := testCoreConfirmations(m, "docker:docker1", canonicalConnectivitySpecID("docker:docker1"))
		alert1, _ := testLookupActiveAlert(t, m, "docker-host-offline-docker1")
		m.mu.RUnlock()
		if count1 != 1 {
			t.Errorf("expected count 1, got %d", count1)
		}
		if alert1 != nil {
			t.Error("expected no alert after 1 confirmation")
		}

		// Second call - confirmation 2
		m.HandleDockerHostOffline(host)
		m.mu.RLock()
		count2 := testCoreConfirmations(m, "docker:docker1", canonicalConnectivitySpecID("docker:docker1"))
		alert2, _ := testLookupActiveAlert(t, m, "docker-host-offline-docker1")
		m.mu.RUnlock()
		if count2 != 2 {
			t.Errorf("expected count 2, got %d", count2)
		}
		if alert2 != nil {
			t.Error("expected no alert after 2 confirmations")
		}

		// Third call - confirmation 3 - should create alert
		m.HandleDockerHostOffline(host)
		m.mu.RLock()
		count3 := testCoreConfirmations(m, "docker:docker1", canonicalConnectivitySpecID("docker:docker1"))
		alert3 := testRequireActiveAlert(t, m, "docker-host-offline-docker1")
		m.mu.RUnlock()
		if count3 != 3 {
			t.Errorf("expected count 3, got %d", count3)
		}
		if alert3 == nil {
			t.Fatal("expected alert after 3 confirmations")
		}
		if alert3.Type != "docker-host-offline" {
			t.Errorf("expected type docker-host-offline, got %s", alert3.Type)
		}
		if alert3.Level != AlertLevelCritical {
			t.Errorf("expected critical level, got %s", alert3.Level)
		}
	})

	t.Run("alert has correct metadata", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Enabled = true
		m.mu.Unlock()

		host := models.DockerHost{
			ID:          "docker1",
			DisplayName: "My Docker Host",
			Hostname:    "docker-server.local",
			AgentID:     "agent-123",
		}

		// Confirmation runs live in the reducer core: drive the
		// preceding observations for real instead of seeding maps.
		m.HandleDockerHostOffline(host)
		m.HandleDockerHostOffline(host)
		m.HandleDockerHostOffline(host)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "docker-host-offline-docker1")
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected alert to be created")
		}
		if alert.ResourceID != "docker:docker1" {
			t.Errorf("expected resourceID docker:docker1, got %s", alert.ResourceID)
		}
		if alert.ResourceName != "My Docker Host" {
			t.Errorf("expected resourceName 'My Docker Host', got %s", alert.ResourceName)
		}
		if alert.Node != "docker-server.local" {
			t.Errorf("expected node docker-server.local, got %s", alert.Node)
		}
		if alert.Metadata["resourceType"] != "docker-host" {
			t.Errorf("expected metadata resourceType docker-host, got %v", alert.Metadata["resourceType"])
		}
		if alert.Metadata["hostId"] != "docker1" {
			t.Errorf("expected metadata hostId docker1, got %v", alert.Metadata["hostId"])
		}
		if alert.Metadata["agentId"] != "agent-123" {
			t.Errorf("expected metadata agentId agent-123, got %v", alert.Metadata["agentId"])
		}
	})
}

func TestSetMetricHooks(t *testing.T) {
	// NOT parallel - modifies package-level state
	// Save existing state and restore after test
	oldFired := recordAlertFired
	oldResolved := recordAlertResolved
	oldSuppressed := recordAlertSuppressed
	oldAcknowledged := recordAlertAcknowledged
	defer func() {
		recordAlertFired = oldFired
		recordAlertResolved = oldResolved
		recordAlertSuppressed = oldSuppressed
		recordAlertAcknowledged = oldAcknowledged
	}()

	t.Run("sets all hooks", func(t *testing.T) {
		var firedCalled, resolvedCalled, suppressedCalled, acknowledgedCalled bool

		SetMetricHooks(
			func(a *Alert) { firedCalled = true },
			func(a *Alert) { resolvedCalled = true },
			func(s string) { suppressedCalled = true },
			func() { acknowledgedCalled = true },
		)

		// Verify hooks are set by calling them (if they were nil, this would panic)
		if recordAlertFired != nil {
			recordAlertFired(&Alert{})
		}
		if recordAlertResolved != nil {
			recordAlertResolved(&Alert{})
		}
		if recordAlertSuppressed != nil {
			recordAlertSuppressed("test")
		}
		if recordAlertAcknowledged != nil {
			recordAlertAcknowledged()
		}

		if !firedCalled {
			t.Error("expected fired hook to be called")
		}
		if !resolvedCalled {
			t.Error("expected resolved hook to be called")
		}
		if !suppressedCalled {
			t.Error("expected suppressed hook to be called")
		}
		if !acknowledgedCalled {
			t.Error("expected acknowledged hook to be called")
		}
	})

	t.Run("nil hooks are safe", func(t *testing.T) {
		SetMetricHooks(nil, nil, nil, nil)

		// Should not panic
		if recordAlertFired != nil {
			t.Error("expected fired hook to be nil")
		}
		if recordAlertResolved != nil {
			t.Error("expected resolved hook to be nil")
		}
	})
}

func TestNotifyExistingAlert(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("non-existent alert is no-op", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Should not panic
		m.NotifyExistingAlert("non-existent-alert")
	})

	t.Run("existing alert dispatches notification", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		dispatchedCh := make(chan bool, 1)
		m.SetAlertCallback(func(a *Alert) {
			dispatchedCh <- true
		})

		m.mu.Lock()
		m.config.Enabled = true
		m.config.ActivationState = ActivationActive // Must be active to dispatch
		m.activeAlerts["test-alert"] = &Alert{
			ID:    "test-alert",
			Type:  "test",
			Level: AlertLevelWarning,
		}
		m.mu.Unlock()

		m.NotifyExistingAlert("test-alert")

		// Wait for async dispatch with timeout
		select {
		case <-dispatchedCh:
			// Success
		case <-time.After(1 * time.Second):
			t.Error("expected alert callback to be called (timeout)")
		}
	})
}

func TestGetResolvedAlert(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("returns nil for non-existent alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		result := m.GetResolvedAlert("non-existent")
		if result != nil {
			t.Error("expected nil for non-existent alert")
		}
	})

	t.Run("returns nil for nil resolved entry", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.resolvedMutex.Lock()
		m.recentlyResolved["test"] = nil
		m.resolvedMutex.Unlock()

		result := m.GetResolvedAlert("test")
		if result != nil {
			t.Error("expected nil for nil resolved entry")
		}
	})

	t.Run("returns nil when Alert is nil", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.resolvedMutex.Lock()
		m.recentlyResolved["test"] = &ResolvedAlert{Alert: nil}
		m.resolvedMutex.Unlock()

		result := m.GetResolvedAlert("test")
		if result != nil {
			t.Error("expected nil when Alert is nil")
		}
	})

	t.Run("returns cloned alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		resolvedTime := time.Now()
		m.resolvedMutex.Lock()
		m.recentlyResolved["test"] = &ResolvedAlert{
			Alert: &Alert{
				ID:           "test",
				Type:         "cpu",
				Level:        AlertLevelWarning,
				ResourceID:   "res1",
				ResourceName: "Resource 1",
			},
			ResolvedTime: resolvedTime,
		}
		stored := m.recentlyResolved["test"].Alert
		m.resolvedMutex.Unlock()

		result := m.GetResolvedAlert("test")
		if result == nil {
			t.Fatal("expected non-nil result")
		}
		if result.Alert.ID != "test" {
			t.Errorf("expected ID test, got %s", result.Alert.ID)
		}
		if result.ResolvedTime != resolvedTime {
			t.Error("expected resolved time to match")
		}
		if result.Alert == stored {
			t.Fatal("expected resolved alert output to clone the stored alert")
		}
		result.Alert.Message = "mutated"
		if stored.Message == "mutated" {
			t.Fatal("mutating returned alert changed stored resolved alert")
		}
	})

	t.Run("canonicalizes legacy output without mutating stored alert", func(t *testing.T) {
		m := newTestManager(t)
		stored := &Alert{
			ID:         "res1-cpu",
			Type:       "cpu",
			ResourceID: "res1",
		}
		m.resolvedMutex.Lock()
		m.recentlyResolved["legacy-storage-key"] = &ResolvedAlert{
			Alert:        stored,
			ResolvedTime: time.Now(),
		}
		m.resolvedMutex.Unlock()

		canonicalState := buildCanonicalStateID("res1", "metric-threshold:cpu")
		result := m.GetResolvedAlert(canonicalState)
		if result == nil || result.Alert == nil {
			t.Fatal("expected canonical lookup of legacy resolved alert")
		}
		if result.Alert.ID != canonicalState || result.Alert.CanonicalState != canonicalState {
			t.Fatalf("canonical output identity = (%q, %q), want %q", result.Alert.ID, result.Alert.CanonicalState, canonicalState)
		}
		if stored.CanonicalSpecID != "" || stored.CanonicalKind != "" || stored.CanonicalState != "" {
			t.Fatalf("lookup mutated stored legacy alert identity: %+v", stored)
		}
	})
}

func TestGetAlertHistory(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("returns history from history manager", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Add some alerts to history
		m.historyManager.AddAlert(Alert{ID: "alert1", Type: "cpu"})
		m.historyManager.AddAlert(Alert{ID: "alert2", Type: "memory"})

		history := m.GetAlertHistory(10)
		if len(history) < 2 {
			t.Errorf("expected at least 2 history entries, got %d", len(history))
		}
	})

	t.Run("respects limit", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Add alerts
		for i := 0; i < 5; i++ {
			m.historyManager.AddAlert(Alert{ID: fmt.Sprintf("alert%d", i), Type: "test"})
		}

		history := m.GetAlertHistory(2)
		if len(history) > 2 {
			t.Errorf("expected max 2 entries, got %d", len(history))
		}
	})
}

func TestGetAlertHistorySince(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("zero time returns all history", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.historyManager.AddAlert(Alert{ID: "alert1", Type: "cpu"})

		history := m.GetAlertHistorySince(time.Time{}, 10)
		if len(history) == 0 {
			t.Error("expected history entries for zero time")
		}
	})

	t.Run("filters by time", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Add an alert
		m.historyManager.AddAlert(Alert{ID: "alert1", Type: "cpu", StartTime: time.Now()})

		// Query for alerts after now + 1 hour (should return none)
		future := time.Now().Add(1 * time.Hour)
		history := m.GetAlertHistorySince(future, 10)
		if len(history) != 0 {
			t.Errorf("expected 0 entries for future time, got %d", len(history))
		}
	})
}

func TestClearAlertHistory(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("clears all history", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Add some alerts
		m.historyManager.AddAlert(Alert{ID: "alert1", Type: "cpu"})
		m.historyManager.AddAlert(Alert{ID: "alert2", Type: "memory"})

		err := m.ClearAlertHistory()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		history := m.GetAlertHistory(10)
		if len(history) != 0 {
			t.Errorf("expected 0 entries after clear, got %d", len(history))
		}
	})
}

func TestClearNodeOfflineAlert(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("no alert and no count is no-op", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		node := models.Node{ID: "node1", Name: "Node 1"}
		m.clearNodeOfflineAlert(node)

		m.mu.RLock()
		alertCount := len(m.activeAlerts)
		m.mu.RUnlock()
		if alertCount != 0 {
			t.Errorf("expected 0 alerts, got %d", alertCount)
		}
	})

	t.Run("resets offline count when node comes online", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: "node1", Key: canonicalConnectivitySpecID("node1"), Matched: true, Severity: reducer.SeverityCritical, ObservedAt: time.Now()}, reducer.DiscreteRule{Confirmations: 3})
		m.mu.Unlock()

		node := models.Node{ID: "node1", Name: "Node 1"}
		m.clearNodeOfflineAlert(node)

		m.mu.RLock()
		exists := testCoreHasIncident(m, "node1", canonicalConnectivitySpecID("node1"))
		m.mu.RUnlock()
		if exists {
			t.Error("expected offline count to be cleared")
		}
	})

	t.Run("clears existing alert and adds to resolved", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		resolvedCh := make(chan struct{}, 1)
		m.SetResolvedCallback(func(alertID string) {
			resolvedCh <- struct{}{}
		})

		m.mu.Lock()
		state, alert := testNewCanonicalAlert("node1", canonicalConnectivitySpecID("node1"), string(alertspecs.AlertSpecKindConnectivity), "offline")
		alert.StartTime = time.Now().Add(-10 * time.Minute)
		m.setActiveAlertNoLock(state, alert)
		m.mu.Unlock()

		node := models.Node{ID: "node1", Name: "Node 1", Instance: "pve1"}
		m.clearNodeOfflineAlert(node)
		m.mu.RLock()
		_, existsAfterFirst := testLookupActiveAlert(t, m, state)
		recoveryCountAfterFirst := testCoreRecoveryCount(m, "node1", canonicalConnectivitySpecID("node1"))
		m.mu.RUnlock()
		if !existsAfterFirst {
			t.Fatal("expected node alert to remain active until recovery confirmations are satisfied")
		}
		if recoveryCountAfterFirst != 1 {
			t.Fatalf("expected first node recovery confirmation to be tracked, got %d", recoveryCountAfterFirst)
		}

		m.clearNodeOfflineAlert(node)
		m.mu.RLock()
		_, existsAfterSecond := testLookupActiveAlert(t, m, state)
		recoveryCountAfterSecond := testCoreRecoveryCount(m, "node1", canonicalConnectivitySpecID("node1"))
		m.mu.RUnlock()
		if !existsAfterSecond {
			t.Fatal("expected node alert to remain active after second recovery confirmation")
		}
		if recoveryCountAfterSecond != 2 {
			t.Fatalf("expected second node recovery confirmation to be tracked, got %d", recoveryCountAfterSecond)
		}

		m.clearNodeOfflineAlert(node)

		m.mu.RLock()
		_, alertExists := testLookupActiveAlert(t, m, state)
		countExists := testCoreHasIncident(m, "node1", canonicalConnectivitySpecID("node1"))
		m.mu.RUnlock()

		if alertExists {
			t.Error("expected alert to be cleared")
		}
		if countExists {
			t.Error("expected offline count to be cleared")
		}

		// Check resolved
		m.resolvedMutex.RLock()
		resolved := m.recentlyResolved[state]
		m.resolvedMutex.RUnlock()
		if resolved == nil {
			t.Error("expected alert to be added to recently resolved")
		}
		select {
		case <-resolvedCh:
		case <-time.After(2 * time.Second):
			t.Error("expected resolved callback to be called")
		}
	})
}

// TestClearOfflineAlertNoDeadlock is a regression test for a deadlock introduced
// by commit 07b4765b. The resolved callback (handleAlertResolved) calls
// ShouldSuppressResolvedNotification which acquires m.mu.RLock(). If the
// clear*OfflineAlert functions call the callback synchronously while holding
// m.mu.Lock(), Go's non-reentrant RWMutex deadlocks.
func TestClearOfflineAlertNoDeadlock(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	type testCase struct {
		name    string
		setupFn func(m *Manager)
		clearFn func(m *Manager)
	}

	cases := []testCase{
		{
			name: "clearNodeOfflineAlert",
			setupFn: func(m *Manager) {
				m.mu.Lock()
				m.activeAlerts["node-offline-node1"] = &Alert{
					ID:        "node-offline-node1",
					Type:      "offline",
					StartTime: time.Now().Add(-5 * time.Minute),
				}
				m.mu.Unlock()
			},
			clearFn: func(m *Manager) {
				node := models.Node{ID: "node1", Name: "Node 1", Instance: "pve1"}
				m.clearNodeOfflineAlert(node)
				m.clearNodeOfflineAlert(node)
				m.clearNodeOfflineAlert(node)
			},
		},
		{
			name: "clearPBSOfflineAlert",
			setupFn: func(m *Manager) {
				m.mu.Lock()
				m.activeAlerts["pbs-offline-pbs1"] = &Alert{
					ID:        "pbs-offline-pbs1",
					Type:      "offline",
					StartTime: time.Now().Add(-5 * time.Minute),
				}
				m.mu.Unlock()
			},
			clearFn: func(m *Manager) {
				pbs := models.PBSInstance{ID: "pbs1", Name: "PBS 1", Host: "host1"}
				m.clearPBSOfflineAlert(pbs)
				m.clearPBSOfflineAlert(pbs)
				m.clearPBSOfflineAlert(pbs)
			},
		},
		{
			name: "clearPMGOfflineAlert",
			setupFn: func(m *Manager) {
				m.mu.Lock()
				m.activeAlerts["pmg-offline-pmg1"] = &Alert{
					ID:        "pmg-offline-pmg1",
					Type:      "offline",
					StartTime: time.Now().Add(-5 * time.Minute),
				}
				m.mu.Unlock()
			},
			clearFn: func(m *Manager) {
				pmg := models.PMGInstance{ID: "pmg1", Name: "PMG 1", Host: "host1"}
				m.clearPMGOfflineAlert(pmg)
				m.clearPMGOfflineAlert(pmg)
				m.clearPMGOfflineAlert(pmg)
			},
		},
		{
			name: "clearStorageOfflineAlert",
			setupFn: func(m *Manager) {
				m.mu.Lock()
				m.activeAlerts["storage-offline-stor1"] = &Alert{
					ID:        "storage-offline-stor1",
					Type:      "offline",
					StartTime: time.Now().Add(-5 * time.Minute),
				}
				m.mu.Unlock()
			},
			clearFn: func(m *Manager) {
				storage := models.Storage{ID: "stor1", Name: "Storage 1", Node: "node1"}
				m.clearStorageOfflineAlert(storage)
				m.clearStorageOfflineAlert(storage)
			},
		},
		{
			name: "clearGuestPoweredOffAlert",
			setupFn: func(m *Manager) {
				m.mu.Lock()
				m.activeAlerts["guest-powered-off-vm100"] = &Alert{
					ID:        "guest-powered-off-vm100",
					Type:      "powered-off",
					StartTime: time.Now().Add(-5 * time.Minute),
				}
				m.mu.Unlock()
			},
			clearFn: func(m *Manager) {
				m.clearGuestPoweredOffAlert("vm100", "TestVM")
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestManager(t)

			// Simulate what handleAlertResolved does in production:
			// it calls ShouldSuppressResolvedNotification which acquires m.mu.RLock().
			// Before the fix, this deadlocked because the caller held m.mu.Lock().
			done := make(chan struct{})
			m.SetResolvedCallback(func(alertID string) {
				_ = m.ShouldSuppressResolvedNotification(&Alert{ID: alertID})
				close(done)
			})

			tc.setupFn(m)
			tc.clearFn(m)

			select {
			case <-done:
				// Callback completed without deadlock
			case <-time.After(3 * time.Second):
				t.Fatal("deadlock: resolved callback did not complete within 3 seconds")
			}
		})
	}
}

func TestClearPBSOfflineAlert(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("no alert and no count is no-op", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		pbs := models.PBSInstance{ID: "pbs1", Name: "PBS 1"}
		m.clearPBSOfflineAlert(pbs)

		m.mu.RLock()
		alertCount := len(m.activeAlerts)
		m.mu.RUnlock()
		if alertCount != 0 {
			t.Errorf("expected 0 alerts, got %d", alertCount)
		}
	})

	t.Run("resets offline confirmation count", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: "pbs1", Key: canonicalConnectivitySpecID("pbs1"), Matched: true, Severity: reducer.SeverityCritical, ObservedAt: time.Now()}, reducer.DiscreteRule{Confirmations: 3})
		m.mu.Unlock()

		pbs := models.PBSInstance{ID: "pbs1", Name: "PBS 1"}
		m.clearPBSOfflineAlert(pbs)

		m.mu.RLock()
		exists := testCoreHasIncident(m, "pbs1", canonicalConnectivitySpecID("pbs1"))
		m.mu.RUnlock()
		if exists {
			t.Error("expected offline confirmation count to be cleared")
		}
	})

	t.Run("clears existing alert and adds to resolved", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		resolvedCh := make(chan struct{}, 1)
		m.SetResolvedCallback(func(alertID string) {
			resolvedCh <- struct{}{}
		})

		m.mu.Lock()
		m.activeAlerts["pbs-offline-pbs1"] = &Alert{
			ID:        "pbs-offline-pbs1",
			Type:      "offline",
			StartTime: time.Now().Add(-5 * time.Minute),
		}
		m.mu.Unlock()

		pbs := models.PBSInstance{ID: "pbs1", Name: "PBS 1", Host: "pbs.local"}
		m.clearPBSOfflineAlert(pbs)
		m.mu.RLock()
		_, existsAfterFirst := testLookupActiveAlert(t, m, "pbs-offline-pbs1")
		recoveryCountAfterFirst := testCoreRecoveryCount(m, "pbs1", canonicalConnectivitySpecID("pbs1"))
		m.mu.RUnlock()
		if !existsAfterFirst {
			t.Fatal("expected PBS alert to remain active until recovery confirmations are satisfied")
		}
		if recoveryCountAfterFirst != 1 {
			t.Fatalf("expected first PBS recovery confirmation to be tracked, got %d", recoveryCountAfterFirst)
		}

		m.clearPBSOfflineAlert(pbs)
		m.mu.RLock()
		_, existsAfterSecond := testLookupActiveAlert(t, m, "pbs-offline-pbs1")
		recoveryCountAfterSecond := testCoreRecoveryCount(m, "pbs1", canonicalConnectivitySpecID("pbs1"))
		m.mu.RUnlock()
		if !existsAfterSecond {
			t.Fatal("expected PBS alert to remain active after second recovery confirmation")
		}
		if recoveryCountAfterSecond != 2 {
			t.Fatalf("expected second PBS recovery confirmation to be tracked, got %d", recoveryCountAfterSecond)
		}

		m.clearPBSOfflineAlert(pbs)

		m.mu.RLock()
		_, alertExists := testLookupActiveAlert(t, m, "pbs-offline-pbs1")
		countExists := testCoreHasIncident(m, "pbs1", canonicalConnectivitySpecID("pbs1"))
		m.mu.RUnlock()

		if alertExists {
			t.Error("expected alert to be cleared")
		}
		if countExists {
			t.Error("expected offline confirmation count to be cleared")
		}

		// Check resolved
		m.resolvedMutex.RLock()
		resolved := m.recentlyResolved[canonicalConnectivityStateID("pbs1")]
		m.resolvedMutex.RUnlock()
		if resolved == nil {
			t.Error("expected alert to be added to recently resolved")
		}
		select {
		case <-resolvedCh:
		case <-time.After(2 * time.Second):
			t.Error("expected resolved callback to be called")
		}
	})
}

func TestClearPMGOfflineAlert(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("no alert and no count is no-op", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		pmg := models.PMGInstance{ID: "pmg1", Name: "PMG 1"}
		m.clearPMGOfflineAlert(pmg)

		m.mu.RLock()
		alertCount := len(m.activeAlerts)
		m.mu.RUnlock()
		if alertCount != 0 {
			t.Errorf("expected 0 alerts, got %d", alertCount)
		}
	})

	t.Run("resets offline confirmation count", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: "pmg1", Key: canonicalConnectivitySpecID("pmg1"), Matched: true, Severity: reducer.SeverityCritical, ObservedAt: time.Now()}, reducer.DiscreteRule{Confirmations: 3})
		m.mu.Unlock()

		pmg := models.PMGInstance{ID: "pmg1", Name: "PMG 1"}
		m.clearPMGOfflineAlert(pmg)

		m.mu.RLock()
		exists := testCoreHasIncident(m, "pmg1", canonicalConnectivitySpecID("pmg1"))
		m.mu.RUnlock()
		if exists {
			t.Error("expected offline confirmation count to be cleared")
		}
	})

	t.Run("clears existing alert and adds to resolved", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		resolvedCh := make(chan struct{}, 1)
		m.SetResolvedCallback(func(alertID string) {
			resolvedCh <- struct{}{}
		})

		m.mu.Lock()
		m.activeAlerts["pmg-offline-pmg1"] = &Alert{
			ID:        "pmg-offline-pmg1",
			Type:      "offline",
			StartTime: time.Now().Add(-5 * time.Minute),
		}
		m.mu.Unlock()

		pmg := models.PMGInstance{ID: "pmg1", Name: "PMG 1", Host: "pmg.local"}
		m.clearPMGOfflineAlert(pmg)
		m.mu.RLock()
		_, existsAfterFirst := testLookupActiveAlert(t, m, "pmg-offline-pmg1")
		recoveryCountAfterFirst := testCoreRecoveryCount(m, "pmg1", canonicalConnectivitySpecID("pmg1"))
		m.mu.RUnlock()
		if !existsAfterFirst {
			t.Fatal("expected PMG alert to remain active until recovery confirmations are satisfied")
		}
		if recoveryCountAfterFirst != 1 {
			t.Fatalf("expected first PMG recovery confirmation to be tracked, got %d", recoveryCountAfterFirst)
		}

		m.clearPMGOfflineAlert(pmg)
		m.mu.RLock()
		_, existsAfterSecond := testLookupActiveAlert(t, m, "pmg-offline-pmg1")
		recoveryCountAfterSecond := testCoreRecoveryCount(m, "pmg1", canonicalConnectivitySpecID("pmg1"))
		m.mu.RUnlock()
		if !existsAfterSecond {
			t.Fatal("expected PMG alert to remain active after second recovery confirmation")
		}
		if recoveryCountAfterSecond != 2 {
			t.Fatalf("expected second PMG recovery confirmation to be tracked, got %d", recoveryCountAfterSecond)
		}

		m.clearPMGOfflineAlert(pmg)

		m.mu.RLock()
		_, alertExists := testLookupActiveAlert(t, m, "pmg-offline-pmg1")
		countExists := testCoreHasIncident(m, "pmg1", canonicalConnectivitySpecID("pmg1"))
		m.mu.RUnlock()

		if alertExists {
			t.Error("expected alert to be cleared")
		}
		if countExists {
			t.Error("expected offline confirmation count to be cleared")
		}

		// Check resolved
		m.resolvedMutex.RLock()
		resolved := m.recentlyResolved[canonicalConnectivityStateID("pmg1")]
		m.resolvedMutex.RUnlock()
		if resolved == nil {
			t.Error("expected alert to be added to recently resolved")
		}
		select {
		case <-resolvedCh:
		case <-time.After(2 * time.Second):
			t.Error("expected resolved callback to be called")
		}
	})
}

func TestCheckNodeOffline(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("override DisableConnectivity clears alert and returns", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Overrides = map[string]ThresholdConfig{
			"node1": {DisableConnectivity: true},
		}
		state, alert := testNewCanonicalAlert("node1", canonicalConnectivitySpecID("node1"), string(alertspecs.AlertSpecKindConnectivity), "offline")
		m.setActiveAlertNoLock(state, alert)
		m.mu.Unlock()

		node := models.Node{ID: "node1", Name: "Node 1"}
		m.checkNodeOffline(node)

		m.mu.RLock()
		_, alertExists := testLookupActiveAlert(t, m, state)
		countExists := testCoreHasIncident(m, "node1", canonicalConnectivitySpecID("node1"))
		m.mu.RUnlock()

		if alertExists {
			t.Error("expected alert to be cleared when connectivity disabled")
		}
		if countExists {
			t.Error("expected offline count to be cleared")
		}
	})

	t.Run("existing alert updates LastSeen", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		oldTime := time.Now().Add(-1 * time.Hour)
		m.mu.Lock()
		state, existing := testNewCanonicalAlert("node1", canonicalConnectivitySpecID("node1"), string(alertspecs.AlertSpecKindConnectivity), "offline")
		existing.StartTime = oldTime
		existing.LastSeen = oldTime
		m.setActiveAlertNoLock(state, existing)
		m.mu.Unlock()

		node := models.Node{ID: "node1", Name: "Node 1"}
		m.checkNodeOffline(node)

		m.mu.RLock()
		active := testRequireActiveAlert(t, m, state)
		m.mu.RUnlock()

		if active == nil {
			t.Fatal("expected alert to exist")
		}
		if !active.LastSeen.After(oldTime) {
			t.Error("expected LastSeen to be updated")
		}
		if !active.StartTime.Equal(oldTime) {
			t.Error("expected StartTime to remain unchanged")
		}
	})

	t.Run("insufficient confirmations waits", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		node := models.Node{ID: "node1", Name: "Node 1", Instance: "pve1"}

		// First call - count 1
		m.checkNodeOffline(node)
		m.mu.RLock()
		count1 := testCoreConfirmations(m, "node1", canonicalConnectivitySpecID("node1"))
		alert1, _ := testLookupActiveAlert(t, m, "node-offline-node1")
		m.mu.RUnlock()
		if count1 != 1 {
			t.Errorf("expected count 1, got %d", count1)
		}
		if alert1 != nil {
			t.Error("expected no alert after 1 confirmation")
		}

		// Second call - count 2
		m.checkNodeOffline(node)
		m.mu.RLock()
		count2 := testCoreConfirmations(m, "node1", canonicalConnectivitySpecID("node1"))
		alert2, _ := testLookupActiveAlert(t, m, "node-offline-node1")
		m.mu.RUnlock()
		if count2 != 2 {
			t.Errorf("expected count 2, got %d", count2)
		}
		if alert2 != nil {
			t.Error("expected no alert after 2 confirmations")
		}
	})

	t.Run("creates alert after 3 confirmations", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.mu.Unlock()

		node := models.Node{
			ID:               "node1",
			Name:             "Node 1",
			Instance:         "pve1",
			Status:           "offline",
			ConnectionHealth: "disconnected",
		}

		// Confirmation runs live in the reducer core: drive the
		// preceding observations for real instead of seeding maps.
		m.checkNodeOffline(node)
		m.checkNodeOffline(node)
		m.checkNodeOffline(node)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "node-offline-node1")
		count := testCoreConfirmations(m, "node1", canonicalConnectivitySpecID("node1"))
		m.mu.RUnlock()

		if count != 3 {
			t.Errorf("expected count 3, got %d", count)
		}
		if alert == nil {
			t.Fatal("expected alert after 3 confirmations")
		}
		if alert.Type != "connectivity" {
			t.Errorf("expected type connectivity, got %s", alert.Type)
		}
		if alert.Level != AlertLevelCritical {
			t.Errorf("expected critical level, got %s", alert.Level)
		}
		if alert.ResourceID != "node1" {
			t.Errorf("expected resourceID node1, got %s", alert.ResourceID)
		}
	})

	t.Run("alert added to history", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.mu.Unlock()

		node := models.Node{ID: "node1", Name: "Node 1", Instance: "pve1"}
		// Confirmation runs live in the reducer core: drive the
		// preceding observations for real instead of seeding maps.
		m.checkNodeOffline(node)
		m.checkNodeOffline(node)
		m.checkNodeOffline(node)

		// Check history
		history := m.GetAlertHistory(10)
		found := false
		for _, h := range history {
			if h.ID == canonicalConnectivityStateID("node1") {
				found = true
				break
			}
		}
		if !found {
			t.Error("expected alert to be added to history")
		}
	})
}

func TestCheckPBSOffline(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("override Disabled clears alert and returns", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Overrides = map[string]ThresholdConfig{
			"pbs1": {Disabled: true},
		}
		state, alert := testNewCanonicalAlert("pbs1", canonicalConnectivitySpecID("pbs1"), string(alertspecs.AlertSpecKindConnectivity), "offline")
		m.setActiveAlertNoLock(state, alert)
		m.mu.Unlock()

		pbs := models.PBSInstance{ID: "pbs1", Name: "PBS 1"}
		m.checkPBSOffline(pbs)

		m.mu.RLock()
		_, alertExists := testLookupActiveAlert(t, m, state)
		m.mu.RUnlock()

		if alertExists {
			t.Error("expected alert to be cleared when disabled")
		}
	})

	t.Run("override DisableConnectivity clears alert and returns", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Overrides = map[string]ThresholdConfig{
			"pbs1": {DisableConnectivity: true},
		}
		state, alert := testNewCanonicalAlert("pbs1", canonicalConnectivitySpecID("pbs1"), string(alertspecs.AlertSpecKindConnectivity), "offline")
		m.setActiveAlertNoLock(state, alert)
		m.mu.Unlock()

		pbs := models.PBSInstance{ID: "pbs1", Name: "PBS 1"}
		m.checkPBSOffline(pbs)

		m.mu.RLock()
		_, alertExists := testLookupActiveAlert(t, m, state)
		m.mu.RUnlock()

		if alertExists {
			t.Error("expected alert to be cleared when connectivity disabled")
		}
	})

	t.Run("insufficient confirmations waits", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		pbs := models.PBSInstance{ID: "pbs1", Name: "PBS 1"}

		// First two calls - not enough confirmations
		m.checkPBSOffline(pbs)
		m.checkPBSOffline(pbs)

		m.mu.RLock()
		count := testCoreConfirmations(m, "pbs1", canonicalConnectivitySpecID("pbs1"))
		_, alertExists := testLookupActiveAlert(t, m, "pbs-offline-pbs1")
		m.mu.RUnlock()

		if count != 2 {
			t.Errorf("expected count 2, got %d", count)
		}
		if alertExists {
			t.Error("expected no alert after 2 confirmations")
		}
	})

	t.Run("creates alert after 3 confirmations", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.mu.Unlock()

		pbs := models.PBSInstance{ID: "pbs1", Name: "PBS 1", Host: "pbs.local"}
		// Confirmation runs live in the reducer core: drive the
		// preceding observations for real instead of seeding maps.
		m.checkPBSOffline(pbs)
		m.checkPBSOffline(pbs)
		m.checkPBSOffline(pbs)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "pbs-offline-pbs1")
		count := testCoreConfirmations(m, "pbs1", canonicalConnectivitySpecID("pbs1"))
		m.mu.RUnlock()

		if count != 3 {
			t.Errorf("expected count 3, got %d", count)
		}
		if alert == nil {
			t.Fatal("expected alert after 3 confirmations")
		}
		if alert.Type != "offline" {
			t.Errorf("expected type offline, got %s", alert.Type)
		}
		if alert.Level != AlertLevelCritical {
			t.Errorf("expected critical level, got %s", alert.Level)
		}
	})

	t.Run("existing alert updates LastSeen", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		oldTime := time.Now().Add(-1 * time.Hour)
		m.mu.Lock()
		state, existing := testNewCanonicalAlert("pbs1", canonicalConnectivitySpecID("pbs1"), string(alertspecs.AlertSpecKindConnectivity), "offline")
		existing.LastSeen = oldTime
		m.setActiveAlertNoLock(state, existing)
		m.mu.Unlock()

		pbs := models.PBSInstance{ID: "pbs1", Name: "PBS 1"}
		m.checkPBSOffline(pbs)

		m.mu.RLock()
		active := testRequireActiveAlert(t, m, state)
		m.mu.RUnlock()

		if active == nil {
			t.Fatal("expected alert to exist")
		}
		if !active.LastSeen.After(oldTime) {
			t.Error("expected LastSeen to be updated")
		}
	})
}

func TestCheckPMGOffline(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("override Disabled clears alert and returns", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Overrides = map[string]ThresholdConfig{
			"pmg1": {Disabled: true},
		}
		m.activeAlerts["pmg-offline-pmg1"] = &Alert{ID: "pmg-offline-pmg1"}
		m.mu.Unlock()

		pmg := models.PMGInstance{ID: "pmg1", Name: "PMG 1"}
		m.checkPMGOffline(pmg)

		m.mu.RLock()
		_, alertExists := testLookupActiveAlert(t, m, "pmg-offline-pmg1")
		m.mu.RUnlock()

		if alertExists {
			t.Error("expected alert to be cleared when disabled")
		}
	})

	t.Run("override DisableConnectivity clears alert and returns", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Overrides = map[string]ThresholdConfig{
			"pmg1": {DisableConnectivity: true},
		}
		m.activeAlerts["pmg-offline-pmg1"] = &Alert{ID: "pmg-offline-pmg1"}
		m.mu.Unlock()

		pmg := models.PMGInstance{ID: "pmg1", Name: "PMG 1"}
		m.checkPMGOffline(pmg)

		m.mu.RLock()
		_, alertExists := testLookupActiveAlert(t, m, "pmg-offline-pmg1")
		m.mu.RUnlock()

		if alertExists {
			t.Error("expected alert to be cleared when connectivity disabled")
		}
	})

	t.Run("insufficient confirmations waits", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		pmg := models.PMGInstance{ID: "pmg1", Name: "PMG 1"}

		// First two calls - not enough confirmations
		m.checkPMGOffline(pmg)
		m.checkPMGOffline(pmg)

		m.mu.RLock()
		count := testCoreConfirmations(m, "pmg1", canonicalConnectivitySpecID("pmg1"))
		_, alertExists := testLookupActiveAlert(t, m, "pmg-offline-pmg1")
		m.mu.RUnlock()

		if count != 2 {
			t.Errorf("expected count 2, got %d", count)
		}
		if alertExists {
			t.Error("expected no alert after 2 confirmations")
		}
	})

	t.Run("creates alert after 3 confirmations", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.mu.Unlock()

		pmg := models.PMGInstance{ID: "pmg1", Name: "PMG 1", Host: "pmg.local"}
		// Confirmation runs live in the reducer core: drive the
		// preceding observations for real instead of seeding maps.
		m.checkPMGOffline(pmg)
		m.checkPMGOffline(pmg)
		m.checkPMGOffline(pmg)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "pmg-offline-pmg1")
		count := testCoreConfirmations(m, "pmg1", canonicalConnectivitySpecID("pmg1"))
		m.mu.RUnlock()

		if count != 3 {
			t.Errorf("expected count 3, got %d", count)
		}
		if alert == nil {
			t.Fatal("expected alert after 3 confirmations")
		}
		if alert.Type != "offline" {
			t.Errorf("expected type offline, got %s", alert.Type)
		}
		if alert.Level != AlertLevelCritical {
			t.Errorf("expected critical level, got %s", alert.Level)
		}
	})

	t.Run("existing alert updates LastSeen", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		oldTime := time.Now().Add(-1 * time.Hour)
		m.mu.Lock()
		state, existing := testNewCanonicalAlert("pmg1", canonicalConnectivitySpecID("pmg1"), string(alertspecs.AlertSpecKindConnectivity), "offline")
		existing.LastSeen = oldTime
		m.setActiveAlertNoLock(state, existing)
		m.mu.Unlock()

		pmg := models.PMGInstance{ID: "pmg1", Name: "PMG 1"}
		m.checkPMGOffline(pmg)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, state)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected alert to exist")
		}
		if !alert.LastSeen.After(oldTime) {
			t.Error("expected LastSeen to be updated")
		}
	})
}

func TestCalculateTrimmedBaseline(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("less than 12 samples returns untrustworthy", func(t *testing.T) {
		// t.Parallel()
		samples := []float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}
		baseline, trustworthy := calculateTrimmedBaseline(samples)
		if trustworthy {
			t.Error("expected untrustworthy with less than 12 samples")
		}
		if baseline != 0 {
			t.Errorf("expected baseline 0, got %f", baseline)
		}
	})

	t.Run("empty samples returns untrustworthy", func(t *testing.T) {
		// t.Parallel()
		samples := []float64{}
		baseline, trustworthy := calculateTrimmedBaseline(samples)
		if trustworthy {
			t.Error("expected untrustworthy with empty samples")
		}
		if baseline != 0 {
			t.Errorf("expected baseline 0, got %f", baseline)
		}
	})

	t.Run("12-23 samples uses simple mean", func(t *testing.T) {
		// t.Parallel()
		// 12 samples summing to 78
		samples := []float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
		baseline, trustworthy := calculateTrimmedBaseline(samples)
		if !trustworthy {
			t.Error("expected trustworthy with 12 samples")
		}
		// Mean of 1-12 is (1+2+...+12)/12 = 78/12 = 6.5
		if baseline != 6.5 {
			t.Errorf("expected baseline 6.5, got %f", baseline)
		}
	})

	t.Run("24+ samples uses trimmed mean", func(t *testing.T) {
		// t.Parallel()
		// 24 identical values - trimmed mean should equal value
		samples := make([]float64, 24)
		for i := range samples {
			samples[i] = 10.0
		}
		baseline, trustworthy := calculateTrimmedBaseline(samples)
		if !trustworthy {
			t.Error("expected trustworthy with 24 samples")
		}
		if baseline != 10.0 {
			t.Errorf("expected baseline 10.0, got %f", baseline)
		}
	})

	t.Run("24+ samples falls back to median when diff > 40%", func(t *testing.T) {
		// t.Parallel()
		// Create samples where trimmed mean differs significantly from median
		// Mostly 10s with some extreme outliers that survive trimming
		samples := make([]float64, 24)
		for i := range samples {
			if i < 4 {
				samples[i] = 100.0 // Extreme high values
			} else {
				samples[i] = 10.0 // Normal values
			}
		}
		// After sorting: 10,10,...,10,100,100,100,100
		// Median is 10 (middle values are 10s)
		// Trimmed mean (drop 2 highest and 2 lowest): still has 2 100s
		// So trimmed mean > median * 1.4, should fall back to median
		baseline, trustworthy := calculateTrimmedBaseline(samples)
		if !trustworthy {
			t.Error("expected trustworthy")
		}
		// Should use median (10) due to large diff
		if baseline != 10.0 {
			t.Errorf("expected baseline 10.0 (median fallback), got %f", baseline)
		}
	})

	t.Run("24+ samples uses trimmed mean when diff <= 40%", func(t *testing.T) {
		// t.Parallel()
		// Sequential values with minimal outlier effect
		samples := make([]float64, 24)
		for i := range samples {
			samples[i] = float64(i + 1) // 1,2,3,...,24
		}
		baseline, trustworthy := calculateTrimmedBaseline(samples)
		if !trustworthy {
			t.Error("expected trustworthy")
		}
		// Median of 1-24 is (12+13)/2 = 12.5
		// Trimmed mean of 3-22 is (3+4+...+22)/20 = 250/20 = 12.5
		// Both are close, should use trimmed mean
		if baseline != 12.5 {
			t.Errorf("expected baseline 12.5, got %f", baseline)
		}
	})

	t.Run("odd length array uses middle element for median", func(t *testing.T) {
		// t.Parallel()
		// 25 samples: an odd-length array
		samples := make([]float64, 25)
		for i := range samples {
			samples[i] = float64(i + 1) // 1,2,3,...,25
		}
		baseline, trustworthy := calculateTrimmedBaseline(samples)
		if !trustworthy {
			t.Error("expected trustworthy")
		}
		// Median of sorted 1-25 is the 13th element = 13
		// Trimmed mean excludes top/bottom 2: 3..23 = 21 elements, sum = (3+23)*21/2 = 273, mean = 13
		// Both are 13, diff is 0%, should use trimmed mean = 13
		if baseline != 13.0 {
			t.Errorf("expected baseline 13.0, got %f", baseline)
		}
	})

	t.Run("trimmed mean less than median triggers diff calculation", func(t *testing.T) {
		// t.Parallel()
		// Create samples where trimmed mean < median but within 40%
		// High outliers at top (excluded by trim), low values in middle
		samples := make([]float64, 24)
		// First 2 (will be trimmed): very low
		samples[0], samples[1] = 1, 2
		// Middle 20: mostly 50 but some variance
		for i := 2; i < 22; i++ {
			samples[i] = 50.0
		}
		// Last 2 (will be trimmed): very high
		samples[22], samples[23] = 100, 200

		baseline, trustworthy := calculateTrimmedBaseline(samples)
		if !trustworthy {
			t.Error("expected trustworthy")
		}
		// After sorting: 1, 2, 50x20, 100, 200
		// Median of even array: (50+50)/2 = 50
		// Trimmed mean: 50x20/20 = 50
		// Should return 50
		if baseline != 50.0 {
			t.Errorf("expected baseline 50.0, got %f", baseline)
		}
	})
}

func TestCheckPMGQueueDepths(t *testing.T) {
	t.Parallel()
	// t.Parallel()
	totalQueueState := buildCanonicalStateID("pmg1", "pmg1-queue-total")
	deferredQueueState := buildCanonicalStateID("pmg1", "pmg1-queue-deferred")
	holdQueueState := buildCanonicalStateID("pmg1", "pmg1-queue-hold")

	t.Run("no thresholds configured does not create alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: &models.PMGQueueStatus{Total: 1000, Deferred: 500, Hold: 300}},
			},
		}

		// No thresholds configured (all 0)
		defaults := PMGThresholdConfig{}
		m.checkPMGQueueDepths(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		totalAlerts := len(m.activeAlerts)
		m.mu.RUnlock()

		if totalAlerts != 0 {
			t.Errorf("expected no alerts when no thresholds configured, got %d", totalAlerts)
		}
	})

	t.Run("total queue warning alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Host: "pmg-server",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: &models.PMGQueueStatus{Total: 300}},
				{Name: "node2", QueueStatus: &models.PMGQueueStatus{Total: 250}},
			},
		}

		defaults := PMGThresholdConfig{
			QueueTotalWarning:  500,
			QueueTotalCritical: 1000,
		}
		m.checkPMGQueueDepths(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, totalQueueState)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected warning alert to be created")
		}
		if alert.Level != AlertLevelWarning {
			t.Errorf("expected warning level, got %s", alert.Level)
		}
		if alert.Value != 550 {
			t.Errorf("expected value 550, got %f", alert.Value)
		}
	})

	t.Run("total queue critical alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: &models.PMGQueueStatus{Total: 600}},
				{Name: "node2", QueueStatus: &models.PMGQueueStatus{Total: 500}},
			},
		}

		defaults := PMGThresholdConfig{
			QueueTotalWarning:  500,
			QueueTotalCritical: 1000,
		}
		m.checkPMGQueueDepths(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, totalQueueState)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected critical alert to be created")
		}
		if alert.Level != AlertLevelCritical {
			t.Errorf("expected critical level, got %s", alert.Level)
		}
		if alert.Value != 1100 {
			t.Errorf("expected value 1100, got %f", alert.Value)
		}
	})

	t.Run("deferred queue warning alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: &models.PMGQueueStatus{Deferred: 150}},
				{Name: "node2", QueueStatus: &models.PMGQueueStatus{Deferred: 100}},
			},
		}

		defaults := PMGThresholdConfig{
			DeferredQueueWarn:     200,
			DeferredQueueCritical: 500,
		}
		m.checkPMGQueueDepths(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, deferredQueueState)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected deferred alert to be created")
		}
		if alert.Level != AlertLevelWarning {
			t.Errorf("expected warning level, got %s", alert.Level)
		}
		if alert.Value != 250 {
			t.Errorf("expected value 250, got %f", alert.Value)
		}
	})

	t.Run("deferred queue critical alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: &models.PMGQueueStatus{Deferred: 300}},
				{Name: "node2", QueueStatus: &models.PMGQueueStatus{Deferred: 250}},
			},
		}

		defaults := PMGThresholdConfig{
			DeferredQueueWarn:     200,
			DeferredQueueCritical: 500,
		}
		m.checkPMGQueueDepths(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, deferredQueueState)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected critical alert to be created")
		}
		if alert.Level != AlertLevelCritical {
			t.Errorf("expected critical level, got %s", alert.Level)
		}
	})

	t.Run("hold queue warning alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: &models.PMGQueueStatus{Hold: 75}},
				{Name: "node2", QueueStatus: &models.PMGQueueStatus{Hold: 50}},
			},
		}

		defaults := PMGThresholdConfig{
			HoldQueueWarn:     100,
			HoldQueueCritical: 300,
		}
		m.checkPMGQueueDepths(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, holdQueueState)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected hold alert to be created")
		}
		if alert.Level != AlertLevelWarning {
			t.Errorf("expected warning level, got %s", alert.Level)
		}
		if alert.Value != 125 {
			t.Errorf("expected value 125, got %f", alert.Value)
		}
	})

	t.Run("hold queue critical alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: &models.PMGQueueStatus{Hold: 200}},
				{Name: "node2", QueueStatus: &models.PMGQueueStatus{Hold: 150}},
			},
		}

		defaults := PMGThresholdConfig{
			HoldQueueWarn:     100,
			HoldQueueCritical: 300,
		}
		m.checkPMGQueueDepths(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, holdQueueState)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected critical alert to be created")
		}
		if alert.Level != AlertLevelCritical {
			t.Errorf("expected critical level, got %s", alert.Level)
		}
	})

	t.Run("updates existing alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		oldTime := time.Now().Add(-1 * time.Hour)
		m.mu.Lock()
		m.activeAlerts[totalQueueState] = &Alert{
			ID:       totalQueueState,
			Value:    400,
			Level:    AlertLevelWarning,
			LastSeen: oldTime,
		}
		m.mu.Unlock()

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: &models.PMGQueueStatus{Total: 1200}},
			},
		}

		defaults := PMGThresholdConfig{
			QueueTotalWarning:  500,
			QueueTotalCritical: 1000,
		}
		m.checkPMGQueueDepths(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, totalQueueState)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected alert to exist")
		}
		if alert.Value != 1200 {
			t.Errorf("expected value 1200, got %f", alert.Value)
		}
		if alert.Level != AlertLevelCritical {
			t.Errorf("expected critical level, got %s", alert.Level)
		}
		if !alert.LastSeen.After(oldTime) {
			t.Error("expected LastSeen to be updated")
		}
	})

	t.Run("below threshold clears alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts[totalQueueState] = &Alert{ID: totalQueueState}
		m.mu.Unlock()

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: &models.PMGQueueStatus{Total: 100}},
			},
		}

		defaults := PMGThresholdConfig{
			QueueTotalWarning:  500,
			QueueTotalCritical: 1000,
		}
		m.checkPMGQueueDepths(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, totalQueueState)
		m.mu.RUnlock()

		if exists {
			t.Error("expected alert to be cleared when below threshold")
		}
	})

	t.Run("nil QueueStatus is handled", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: nil},
				{Name: "node2", QueueStatus: &models.PMGQueueStatus{Total: 100}},
			},
		}

		defaults := PMGThresholdConfig{
			QueueTotalWarning: 500,
		}
		// Should not panic
		m.checkPMGQueueDepths(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, totalQueueState)
		m.mu.RUnlock()

		if exists {
			t.Error("expected no alert with total below threshold")
		}
	})
}

func TestCheckPMGOldestMessage(t *testing.T) {
	t.Parallel()
	// t.Parallel()
	oldestMessageState := buildCanonicalStateID("pmg1", "pmg1-oldest-message")

	t.Run("no thresholds configured returns early", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: &models.PMGQueueStatus{OldestAge: 7200}}, // 2 hours
			},
		}

		defaults := PMGThresholdConfig{} // No thresholds
		m.checkPMGOldestMessage(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, oldestMessageState)
		m.mu.RUnlock()

		if exists {
			t.Error("expected no alert when no thresholds configured")
		}
	})

	t.Run("no messages clears existing alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts[oldestMessageState] = &Alert{ID: oldestMessageState}
		m.mu.Unlock()

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: &models.PMGQueueStatus{OldestAge: 0}},
			},
		}

		defaults := PMGThresholdConfig{
			OldestMessageWarnMins: 30,
			OldestMessageCritMins: 60,
		}
		m.checkPMGOldestMessage(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, oldestMessageState)
		m.mu.RUnlock()

		if exists {
			t.Error("expected alert to be cleared when no messages in queue")
		}
	})

	t.Run("warning alert when message age exceeds warning threshold", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Host: "pmg-server",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: &models.PMGQueueStatus{OldestAge: 2400}}, // 40 minutes
			},
		}

		defaults := PMGThresholdConfig{
			OldestMessageWarnMins: 30,
			OldestMessageCritMins: 60,
		}
		m.checkPMGOldestMessage(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, oldestMessageState)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected warning alert to be created")
		}
		if alert.Level != AlertLevelWarning {
			t.Errorf("expected warning level, got %s", alert.Level)
		}
		if alert.Value != 40 {
			t.Errorf("expected value 40 minutes, got %f", alert.Value)
		}
		if alert.Threshold != 30 {
			t.Errorf("expected threshold 30, got %f", alert.Threshold)
		}
	})

	t.Run("critical alert when message age exceeds critical threshold", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: &models.PMGQueueStatus{OldestAge: 4200}}, // 70 minutes
			},
		}

		defaults := PMGThresholdConfig{
			OldestMessageWarnMins: 30,
			OldestMessageCritMins: 60,
		}
		m.checkPMGOldestMessage(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, oldestMessageState)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected critical alert to be created")
		}
		if alert.Level != AlertLevelCritical {
			t.Errorf("expected critical level, got %s", alert.Level)
		}
		if alert.Threshold != 60 {
			t.Errorf("expected threshold 60, got %f", alert.Threshold)
		}
	})

	t.Run("below threshold clears alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts[oldestMessageState] = &Alert{ID: oldestMessageState}
		m.mu.Unlock()

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: &models.PMGQueueStatus{OldestAge: 900}}, // 15 minutes
			},
		}

		defaults := PMGThresholdConfig{
			OldestMessageWarnMins: 30,
			OldestMessageCritMins: 60,
		}
		m.checkPMGOldestMessage(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, oldestMessageState)
		m.mu.RUnlock()

		if exists {
			t.Error("expected alert to be cleared when below threshold")
		}
	})

	t.Run("finds oldest across multiple nodes", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: &models.PMGQueueStatus{OldestAge: 1200}}, // 20 minutes
				{Name: "node2", QueueStatus: &models.PMGQueueStatus{OldestAge: 3000}}, // 50 minutes (oldest)
				{Name: "node3", QueueStatus: &models.PMGQueueStatus{OldestAge: 600}},  // 10 minutes
			},
		}

		defaults := PMGThresholdConfig{
			OldestMessageWarnMins: 30,
			OldestMessageCritMins: 60,
		}
		m.checkPMGOldestMessage(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, oldestMessageState)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected alert to be created")
		}
		if alert.Value != 50 {
			t.Errorf("expected value 50 (oldest across nodes), got %f", alert.Value)
		}
	})

	t.Run("updates existing alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		oldTime := time.Now().Add(-1 * time.Hour)
		m.mu.Lock()
		m.activeAlerts["pmg1-oldest-message"] = &Alert{
			ID:       "pmg1-oldest-message",
			Value:    40,
			Level:    AlertLevelWarning,
			LastSeen: oldTime,
		}
		m.mu.Unlock()

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: &models.PMGQueueStatus{OldestAge: 4800}}, // 80 minutes
			},
		}

		defaults := PMGThresholdConfig{
			OldestMessageWarnMins: 30,
			OldestMessageCritMins: 60,
		}
		m.checkPMGOldestMessage(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, oldestMessageState)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected alert to exist")
		}
		if alert.Value != 80 {
			t.Errorf("expected value 80, got %f", alert.Value)
		}
		if alert.Level != AlertLevelCritical {
			t.Errorf("expected critical level, got %s", alert.Level)
		}
		if !alert.LastSeen.After(oldTime) {
			t.Error("expected LastSeen to be updated")
		}
	})

	t.Run("nil QueueStatus is handled", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: nil},
				{Name: "node2", QueueStatus: &models.PMGQueueStatus{OldestAge: 2400}}, // 40 minutes
			},
		}

		defaults := PMGThresholdConfig{
			OldestMessageWarnMins: 30,
		}
		// Should not panic and should use the valid node's data
		m.checkPMGOldestMessage(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "pmg1-oldest-message")
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected alert to be created from valid node data")
		}
		if alert.Value != 40 {
			t.Errorf("expected value 40, got %f", alert.Value)
		}
	})
}

func TestCheckStorageOffline(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("first poll increments confirmation but does not create alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		storage := models.Storage{
			ID:   "local-lvm",
			Name: "Local LVM",
			Node: "pve-node1",
		}

		m.checkStorageOffline(storage)

		m.mu.RLock()
		confirmCount := testCoreConfirmations(m, "local-lvm", canonicalConnectivitySpecID("local-lvm"))
		_, alertExists := testLookupActiveAlert(t, m, "storage-offline-local-lvm")
		m.mu.RUnlock()

		if confirmCount != 1 {
			t.Errorf("expected confirmation count 1, got %d", confirmCount)
		}
		if alertExists {
			t.Error("expected no alert on first poll")
		}
	})

	t.Run("second poll creates alert after confirmation", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		storage := models.Storage{
			ID:       "local-lvm",
			Name:     "Local LVM",
			Node:     "pve-node1",
			Instance: "pve-instance",
		}

		// First poll - confirmation
		m.checkStorageOffline(storage)
		// Second poll - should create alert
		m.checkStorageOffline(storage)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "storage-offline-local-lvm")
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected alert to be created after second poll")
		}
		if alert.Type != "offline" {
			t.Errorf("expected type 'offline', got %s", alert.Type)
		}
		if alert.Level != AlertLevelWarning {
			t.Errorf("expected warning level, got %s", alert.Level)
		}
		if alert.ResourceID != "local-lvm" {
			t.Errorf("expected resource ID 'local-lvm', got %s", alert.ResourceID)
		}
		if alert.Node != "pve-node1" {
			t.Errorf("expected node 'pve-node1', got %s", alert.Node)
		}
	})

	t.Run("existing alert updates LastSeen", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		oldTime := time.Now().Add(-1 * time.Hour)
		m.mu.Lock()
		state, alert := testNewCanonicalAlert("local-lvm", canonicalConnectivitySpecID("local-lvm"), string(alertspecs.AlertSpecKindConnectivity), "offline")
		alert.LastSeen = oldTime
		m.setActiveAlertNoLock(state, alert)
		m.mu.Unlock()

		storage := models.Storage{
			ID:   "local-lvm",
			Name: "Local LVM",
			Node: "pve-node1",
		}

		m.checkStorageOffline(storage)

		m.mu.RLock()
		active := testRequireActiveAlert(t, m, state)
		m.mu.RUnlock()

		if !active.LastSeen.After(oldTime) {
			t.Error("expected LastSeen to be updated")
		}
	})

	t.Run("disabled storage clears existing alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Pre-create an alert
		m.mu.Lock()
		m.activeAlerts["storage-offline-local-lvm"] = &Alert{ID: "storage-offline-local-lvm"}
		m.config.Overrides = map[string]ThresholdConfig{
			"local-lvm": {Disabled: true},
		}
		m.mu.Unlock()

		storage := models.Storage{
			ID:   "local-lvm",
			Name: "Local LVM",
			Node: "pve-node1",
		}

		m.checkStorageOffline(storage)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "storage-offline-local-lvm")
		m.mu.RUnlock()

		if exists {
			t.Error("expected alert to be cleared when storage is disabled")
		}
	})

	t.Run("disabled storage does not create alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.config.Overrides = map[string]ThresholdConfig{
			"local-lvm": {Disabled: true},
		}
		m.mu.Unlock()

		storage := models.Storage{
			ID:   "local-lvm",
			Name: "Local LVM",
			Node: "pve-node1",
		}

		// Multiple polls should not create alert
		m.checkStorageOffline(storage)
		m.checkStorageOffline(storage)
		m.checkStorageOffline(storage)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "storage-offline-local-lvm")
		m.mu.RUnlock()

		if exists {
			t.Error("expected no alert when storage is disabled")
		}
	})
}

func TestCheckGuestPoweredOff(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("first poll increments confirmation but does not create alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.checkGuestPoweredOff("vm100", "TestVM", "pve-node1", "pve-instance", "VM", false)

		m.mu.RLock()
		confirmCount := testCoreConfirmations(m, "vm100", canonicalPoweredStateSpecID("vm100"))
		_, alertExists := testLookupActiveAlert(t, m, "guest-powered-off-vm100")
		m.mu.RUnlock()

		if confirmCount != 1 {
			t.Errorf("expected confirmation count 1, got %d", confirmCount)
		}
		if alertExists {
			t.Error("expected no alert on first poll")
		}
	})

	t.Run("second poll creates alert after confirmation", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// First poll - confirmation
		m.checkGuestPoweredOff("vm100", "TestVM", "pve-node1", "pve-instance", "VM", false)
		// Second poll - should create alert
		m.checkGuestPoweredOff("vm100", "TestVM", "pve-node1", "pve-instance", "VM", false)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "guest-powered-off-vm100")
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected alert to be created after second poll")
		}
		if alert.Type != "powered-off" {
			t.Errorf("expected type 'powered-off', got %s", alert.Type)
		}
		if alert.Level != AlertLevelWarning {
			t.Errorf("expected warning level (default severity), got %s", alert.Level)
		}
		if alert.ResourceID != "vm100" {
			t.Errorf("expected resource ID 'vm100', got %s", alert.ResourceID)
		}
	})

	t.Run("existing alert updates LastSeen and level", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		oldTime := time.Now().Add(-1 * time.Hour)
		m.mu.Lock()
		state, existing := testNewCanonicalAlert("vm100", canonicalPoweredStateSpecID("vm100"), string(alertspecs.AlertSpecKindPoweredState), "powered-off")
		existing.LastSeen = oldTime
		existing.Level = AlertLevelWarning
		m.setActiveAlertNoLock(state, existing)
		m.mu.Unlock()

		m.checkGuestPoweredOff("vm100", "TestVM", "pve-node1", "pve-instance", "VM", false)

		m.mu.RLock()
		active := testRequireActiveAlert(t, m, state)
		m.mu.RUnlock()

		if !active.LastSeen.After(oldTime) {
			t.Error("expected LastSeen to be updated")
		}
	})

	t.Run("monitorOnly flag is set in metadata", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// First poll
		m.checkGuestPoweredOff("vm100", "TestVM", "pve-node1", "pve-instance", "VM", true)
		// Second poll - creates alert
		m.checkGuestPoweredOff("vm100", "TestVM", "pve-node1", "pve-instance", "VM", true)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "guest-powered-off-vm100")
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected alert to be created")
		}
		if alert.Metadata == nil {
			t.Fatal("expected metadata to be set")
		}
		if monitorOnly, ok := alert.Metadata["monitorOnly"].(bool); !ok || !monitorOnly {
			t.Error("expected monitorOnly to be true")
		}
	})

	t.Run("disabled guest clears existing alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Pre-create an alert and confirmation count
		m.mu.Lock()
		m.activeAlerts["guest-powered-off-vm100"] = &Alert{ID: "guest-powered-off-vm100"}
		m.config.Overrides = map[string]ThresholdConfig{
			"vm100": {Disabled: true},
		}
		m.mu.Unlock()

		m.checkGuestPoweredOff("vm100", "TestVM", "pve-node1", "pve-instance", "VM", false)

		m.mu.RLock()
		_, alertExists := testLookupActiveAlert(t, m, "guest-powered-off-vm100")
		confirmExists := testCoreHasIncident(m, "vm100", canonicalPoweredStateSpecID("vm100"))
		m.mu.RUnlock()

		if alertExists {
			t.Error("expected alert to be cleared when guest is disabled")
		}
		if confirmExists {
			t.Error("expected confirmation count to be cleared")
		}
	})

	t.Run("disableConnectivity clears existing alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Pre-create an alert
		m.mu.Lock()
		m.activeAlerts["guest-powered-off-vm100"] = &Alert{ID: "guest-powered-off-vm100"}
		m.config.Overrides = map[string]ThresholdConfig{
			"vm100": {DisableConnectivity: true},
		}
		m.mu.Unlock()

		m.checkGuestPoweredOff("vm100", "TestVM", "pve-node1", "pve-instance", "VM", false)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "guest-powered-off-vm100")
		m.mu.RUnlock()

		if exists {
			t.Error("expected alert to be cleared when connectivity is disabled")
		}
	})

	t.Run("uses override severity when configured", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.config.Overrides = map[string]ThresholdConfig{
			"vm100": {PoweredOffSeverity: AlertLevelCritical},
		}
		m.mu.Unlock()

		// First poll
		m.checkGuestPoweredOff("vm100", "TestVM", "pve-node1", "pve-instance", "VM", false)
		// Second poll
		m.checkGuestPoweredOff("vm100", "TestVM", "pve-node1", "pve-instance", "VM", false)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "guest-powered-off-vm100")
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected alert to be created")
		}
		if alert.Level != AlertLevelCritical {
			t.Errorf("expected critical level from override, got %s", alert.Level)
		}
	})

	t.Run("uses default severity when no override", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.config.GuestDefaults.PoweredOffSeverity = AlertLevelCritical
		m.mu.Unlock()

		// First poll
		m.checkGuestPoweredOff("vm100", "TestVM", "pve-node1", "pve-instance", "VM", false)
		// Second poll
		m.checkGuestPoweredOff("vm100", "TestVM", "pve-node1", "pve-instance", "VM", false)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "guest-powered-off-vm100")
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected alert to be created")
		}
		if alert.Level != AlertLevelCritical {
			t.Errorf("expected critical level from defaults, got %s", alert.Level)
		}
	})

	t.Run("container type in message", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// First poll
		m.checkGuestPoweredOff("ct200", "TestContainer", "pve-node1", "pve-instance", "Container", false)
		// Second poll
		m.checkGuestPoweredOff("ct200", "TestContainer", "pve-node1", "pve-instance", "Container", false)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "guest-powered-off-ct200")
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected alert to be created")
		}
		if !strings.Contains(alert.Message, "Container") {
			t.Errorf("expected message to contain 'Container', got %s", alert.Message)
		}
		if !strings.Contains(alert.Message, "TestContainer") {
			t.Errorf("expected message to contain 'TestContainer', got %s", alert.Message)
		}
	})
}

func TestCleanup(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("auto-acknowledges old alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		oldTime := time.Now().Add(-3 * time.Hour)
		m.mu.Lock()
		m.config.AutoAcknowledgeAfterHours = 2
		m.activeAlerts["old-alert"] = &Alert{
			ID:           "old-alert",
			StartTime:    oldTime,
			Acknowledged: false,
		}
		m.mu.Unlock()

		m.Cleanup(1 * time.Hour)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "old-alert")
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected alert to exist")
		}
		if !alert.Acknowledged {
			t.Error("expected alert to be auto-acknowledged")
		}
		if alert.AckUser != "system-auto" {
			t.Errorf("expected AckUser 'system-auto', got %s", alert.AckUser)
		}
	})

	t.Run("removes old acknowledged alerts by TTL", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		oldAckTime := time.Now().Add(-10 * 24 * time.Hour) // 10 days ago
		m.mu.Lock()
		m.config.MaxAcknowledgedAgeDays = 7
		m.activeAlerts["ack-alert"] = &Alert{
			ID:           "ack-alert",
			Acknowledged: true,
			AckTime:      &oldAckTime,
		}
		m.mu.Unlock()

		m.Cleanup(1 * time.Hour)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "ack-alert")
		m.mu.RUnlock()

		if exists {
			t.Error("expected acknowledged alert to be removed by TTL")
		}
	})

	t.Run("removes old unacknowledged alerts by TTL", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		oldTime := time.Now().Add(-40 * 24 * time.Hour) // 40 days ago
		m.mu.Lock()
		m.config.MaxAlertAgeDays = 30
		m.config.AutoAcknowledgeAfterHours = 0 // Disable auto-acknowledge to test TTL
		m.activeAlerts["old-unack-alert"] = &Alert{
			ID:           "old-unack-alert",
			StartTime:    oldTime,
			Acknowledged: false,
		}
		m.mu.Unlock()

		m.Cleanup(1 * time.Hour)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "old-unack-alert")
		m.mu.RUnlock()

		if exists {
			t.Error("expected old unacknowledged alert to be removed by TTL")
		}
	})

	t.Run("removes acknowledged alerts by maxAge fallback", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		oldAckTime := time.Now().Add(-2 * time.Hour)
		m.mu.Lock()
		m.activeAlerts["ack-fallback"] = &Alert{
			ID:           "ack-fallback",
			Acknowledged: true,
			AckTime:      &oldAckTime,
		}
		m.mu.Unlock()

		m.Cleanup(1 * time.Hour)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "ack-fallback")
		m.mu.RUnlock()

		if exists {
			t.Error("expected acknowledged alert to be removed by maxAge fallback")
		}
	})

	t.Run("keeps acknowledged alerts that are still active", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		oldAckTime := time.Now().Add(-2 * time.Hour)
		recentSeen := time.Now().Add(-5 * time.Minute)
		m.mu.Lock()
		m.activeAlerts["ack-active"] = &Alert{
			ID:           "ack-active",
			Acknowledged: true,
			AckTime:      &oldAckTime,
			LastSeen:     recentSeen,
			StartTime:    recentSeen,
		}
		m.mu.Unlock()

		m.Cleanup(1 * time.Hour)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "ack-active")
		m.mu.RUnlock()

		if !exists {
			t.Error("expected acknowledged active alert to remain")
		}
	})

	t.Run("cleans up old recent alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		oldTime := time.Now().Add(-10 * time.Minute)
		m.mu.Lock()
		m.recentAlerts["recent-old"] = &Alert{
			ID:        "recent-old",
			StartTime: oldTime,
		}
		m.mu.Unlock()

		m.Cleanup(1 * time.Hour)

		m.mu.RLock()
		_, exists := m.recentAlerts["recent-old"]
		m.mu.RUnlock()

		if exists {
			t.Error("expected old recent alert to be cleaned up")
		}
	})

	t.Run("cleans up expired suppressions", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.suppressedUntil["suppressed-alert"] = time.Now().Add(-1 * time.Hour)
		m.mu.Unlock()

		m.Cleanup(1 * time.Hour)

		m.mu.RLock()
		_, exists := m.suppressedUntil["suppressed-alert"]
		m.mu.RUnlock()

		if exists {
			t.Error("expected expired suppression to be cleaned up")
		}
	})

	t.Run("cleans up old rate limit entries", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.alertRateLimit["rate-limited"] = []time.Time{
			time.Now().Add(-2 * time.Hour),    // Old, should be removed
			time.Now().Add(-30 * time.Minute), // Recent, should remain
		}
		m.mu.Unlock()

		m.Cleanup(1 * time.Hour)

		m.mu.RLock()
		times := m.alertRateLimit["rate-limited"]
		m.mu.RUnlock()

		if len(times) != 1 {
			t.Errorf("expected 1 recent time, got %d", len(times))
		}
	})

	t.Run("removes empty rate limit entries", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.alertRateLimit["all-old"] = []time.Time{
			time.Now().Add(-2 * time.Hour),
		}
		m.mu.Unlock()

		m.Cleanup(1 * time.Hour)

		m.mu.RLock()
		_, exists := m.alertRateLimit["all-old"]
		m.mu.RUnlock()

		if exists {
			t.Error("expected empty rate limit entry to be removed")
		}
	})

	t.Run("cleans up old recently resolved alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.resolvedMutex.Lock()
		m.recentlyResolved["old-resolved"] = &ResolvedAlert{
			Alert:        &Alert{ID: "old-resolved"},
			ResolvedTime: time.Now().Add(-10 * time.Minute),
		}
		m.resolvedMutex.Unlock()

		m.Cleanup(1 * time.Hour)

		m.resolvedMutex.Lock()
		_, exists := m.recentlyResolved["old-resolved"]
		m.resolvedMutex.Unlock()

		if exists {
			t.Error("expected old recently resolved alert to be cleaned up")
		}
	})

	t.Run("cleans up resolved aliases for old canonical alerts", func(t *testing.T) {
		m := newTestManager(t)

		resourceID := "res1"
		alertID := "res1-cpu"
		canonicalState := buildCanonicalStateID(resourceID, "metric-threshold:cpu")
		resolved := &ResolvedAlert{
			Alert: &Alert{
				ID:              alertID,
				ResourceID:      resourceID,
				CanonicalSpecID: "metric-threshold:cpu",
				CanonicalKind:   "metric_threshold",
				CanonicalState:  canonicalState,
			},
			ResolvedTime: time.Now().Add(-10 * time.Minute),
		}

		m.resolvedMutex.Lock()
		m.recentlyResolved[canonicalState] = resolved
		m.registerResolvedAliasUnlocked(canonicalState, resolved)
		m.resolvedMutex.Unlock()

		m.Cleanup(1 * time.Hour)

		m.resolvedMutex.RLock()
		_, byPublicID := m.resolvedAlias[alertID]
		_, byCanonicalState := m.resolvedAlias[canonicalState]
		m.resolvedMutex.RUnlock()
		if byPublicID || byCanonicalState {
			t.Fatalf("expected resolved aliases to be cleaned up, got public=%t canonical=%t", byPublicID, byCanonicalState)
		}
	})

	t.Run("cleans up stale pending alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: "stale-pending", Key: "stale-pending-spec", Matched: true, Severity: reducer.SeverityWarning, ObservedAt: time.Now().Add(-15 * time.Minute)}, reducer.DiscreteRule{Confirmations: 3})
		m.mu.Unlock()

		m.Cleanup(1 * time.Hour)

		m.mu.RLock()
		exists := testCoreIsPending(m, "stale-pending", "stale-pending-spec")
		m.mu.RUnlock()

		if exists {
			t.Error("expected stale pending alert to be cleaned up")
		}
	})

	t.Run("cleans up flapping history for inactive alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.flappingHistory["inactive-alert"] = []time.Time{
			time.Now().Add(-30 * time.Minute),
		}
		m.flappingActive["inactive-alert"] = true
		// No active alert, no suppression
		m.mu.Unlock()

		m.Cleanup(1 * time.Hour)

		m.mu.RLock()
		_, historyExists := m.flappingHistory["inactive-alert"]
		_, activeExists := m.flappingActive["inactive-alert"]
		m.mu.RUnlock()

		if historyExists {
			t.Error("expected flapping history to be cleaned up")
		}
		if activeExists {
			t.Error("expected flapping active flag to be cleaned up")
		}
	})

	t.Run("cleans up stale Docker restart tracking", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.dockerRestartTracking["stale-container"] = &dockerRestartRecord{
			lastChecked: time.Now().Add(-25 * time.Hour),
		}
		m.mu.Unlock()

		m.Cleanup(1 * time.Hour)

		m.mu.RLock()
		_, exists := m.dockerRestartTracking["stale-container"]
		m.mu.RUnlock()

		if exists {
			t.Error("expected stale Docker restart tracking to be cleaned up")
		}
	})

	t.Run("cleans up stale PMG anomaly trackers", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.pmgAnomalyTrackers["stale-pmg"] = &pmgAnomalyTracker{
			LastSampleTime: time.Now().Add(-25 * time.Hour),
		}
		m.mu.Unlock()

		m.Cleanup(1 * time.Hour)

		m.mu.RLock()
		_, exists := m.pmgAnomalyTrackers["stale-pmg"]
		m.mu.RUnlock()

		if exists {
			t.Error("expected stale PMG anomaly tracker to be cleaned up")
		}
	})

	t.Run("cleans up empty PMG quarantine history", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.pmgQuarantineHistory["empty-pmg"] = []pmgQuarantineSnapshot{}
		m.mu.Unlock()

		m.Cleanup(1 * time.Hour)

		m.mu.RLock()
		_, exists := m.pmgQuarantineHistory["empty-pmg"]
		m.mu.RUnlock()

		if exists {
			t.Error("expected empty PMG quarantine history to be cleaned up")
		}
	})

	t.Run("cleans up stale PMG quarantine history", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.pmgQuarantineHistory["stale-pmg"] = []pmgQuarantineSnapshot{
			{Timestamp: time.Now().Add(-8 * 24 * time.Hour)},
		}
		m.mu.Unlock()

		m.Cleanup(1 * time.Hour)

		m.mu.RLock()
		_, exists := m.pmgQuarantineHistory["stale-pmg"]
		m.mu.RUnlock()

		if exists {
			t.Error("expected stale PMG quarantine history to be cleaned up")
		}
	})
}

func TestCheckEscalations(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("does nothing when escalation is disabled", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		oldTime := time.Now().Add(-2 * time.Hour)
		m.mu.Lock()
		m.config.ActivationState = ActivationActive
		m.config.Schedule.Escalation.Enabled = false
		m.config.Schedule.Escalation.Levels = []EscalationLevel{
			{After: 30, Notify: "email"},
		}
		m.activeAlerts["test-alert"] = &Alert{
			ID:             "test-alert",
			StartTime:      oldTime,
			LastEscalation: 0,
		}
		m.mu.Unlock()

		m.checkEscalations()

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "test-alert")
		m.mu.RUnlock()

		if alert.LastEscalation != 0 {
			t.Errorf("expected no escalation when disabled, got %d", alert.LastEscalation)
		}
	})

	t.Run("does nothing when alerts are globally disabled", func(t *testing.T) {
		m := newTestManager(t)

		oldTime := time.Now().Add(-2 * time.Hour)
		m.mu.Lock()
		m.config.Enabled = false
		m.config.ActivationState = ActivationActive
		m.config.Schedule.Escalation.Enabled = true
		m.config.Schedule.Escalation.Levels = []EscalationLevel{
			{After: 30, Notify: "email"},
		}
		m.activeAlerts["global-disabled-alert"] = &Alert{
			ID:             "global-disabled-alert",
			StartTime:      oldTime,
			LastEscalation: 0,
		}
		m.mu.Unlock()

		m.checkEscalations()

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "global-disabled-alert")
		m.mu.RUnlock()

		if alert.LastEscalation != 0 {
			t.Errorf("expected no escalation when alerts are globally disabled, got %d", alert.LastEscalation)
		}
	})

	t.Run("does nothing when activation state is pending", func(t *testing.T) {
		m := newTestManager(t)

		oldTime := time.Now().Add(-2 * time.Hour)
		m.mu.Lock()
		m.config.Enabled = true
		m.config.ActivationState = ActivationPending
		m.config.Schedule.Escalation.Enabled = true
		m.config.Schedule.Escalation.Levels = []EscalationLevel{
			{After: 30, Notify: "email"},
		}
		m.activeAlerts["pending-alert"] = &Alert{
			ID:             "pending-alert",
			StartTime:      oldTime,
			LastEscalation: 0,
		}
		m.mu.Unlock()

		m.checkEscalations()

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "pending-alert")
		m.mu.RUnlock()

		if alert.LastEscalation != 0 {
			t.Errorf("expected no escalation when activation is pending, got %d", alert.LastEscalation)
		}
	})

	t.Run("does nothing when activation state is snoozed", func(t *testing.T) {
		m := newTestManager(t)

		oldTime := time.Now().Add(-2 * time.Hour)
		m.mu.Lock()
		m.config.Enabled = true
		m.config.ActivationState = ActivationSnoozed
		m.config.Schedule.Escalation.Enabled = true
		m.config.Schedule.Escalation.Levels = []EscalationLevel{
			{After: 30, Notify: "email"},
		}
		m.activeAlerts["snoozed-alert"] = &Alert{
			ID:             "snoozed-alert",
			StartTime:      oldTime,
			LastEscalation: 0,
		}
		m.mu.Unlock()

		m.checkEscalations()

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "snoozed-alert")
		m.mu.RUnlock()

		if alert.LastEscalation != 0 {
			t.Errorf("expected no escalation when activation is snoozed, got %d", alert.LastEscalation)
		}
	})

	t.Run("skips acknowledged alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		oldTime := time.Now().Add(-2 * time.Hour)
		m.mu.Lock()
		m.config.ActivationState = ActivationActive
		m.config.Schedule.Escalation.Enabled = true
		m.config.Schedule.Escalation.Levels = []EscalationLevel{
			{After: 30, Notify: "email"},
		}
		m.activeAlerts["ack-alert"] = &Alert{
			ID:             "ack-alert",
			StartTime:      oldTime,
			LastEscalation: 0,
			Acknowledged:   true,
		}
		m.mu.Unlock()

		m.checkEscalations()

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "ack-alert")
		m.mu.RUnlock()

		if alert.LastEscalation != 0 {
			t.Error("expected no escalation for acknowledged alert")
		}
	})

	t.Run("escalates alert after threshold time", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		oldTime := time.Now().Add(-45 * time.Minute) // 45 minutes ago
		m.mu.Lock()
		m.config.ActivationState = ActivationActive
		m.config.Schedule.Escalation.Enabled = true
		m.config.Schedule.Escalation.Levels = []EscalationLevel{
			{After: 30, Notify: "email"},   // 30 minutes
			{After: 60, Notify: "webhook"}, // 60 minutes
		}
		m.activeAlerts["escalate-alert"] = &Alert{
			ID:             "escalate-alert",
			StartTime:      oldTime,
			LastEscalation: 0,
		}
		m.mu.Unlock()

		m.checkEscalations()

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "escalate-alert")
		m.mu.RUnlock()

		if alert.LastEscalation != 1 {
			t.Errorf("expected escalation to level 1, got %d", alert.LastEscalation)
		}
		if len(alert.EscalationTimes) != 1 {
			t.Errorf("expected 1 escalation time, got %d", len(alert.EscalationTimes))
		}
	})

	t.Run("escalates to multiple levels", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		oldTime := time.Now().Add(-90 * time.Minute) // 90 minutes ago
		m.mu.Lock()
		m.config.ActivationState = ActivationActive
		m.config.Schedule.Escalation.Enabled = true
		m.config.Schedule.Escalation.Levels = []EscalationLevel{
			{After: 30, Notify: "email"},   // 30 minutes
			{After: 60, Notify: "webhook"}, // 60 minutes
		}
		m.activeAlerts["multi-escalate"] = &Alert{
			ID:             "multi-escalate",
			StartTime:      oldTime,
			LastEscalation: 0,
		}
		m.mu.Unlock()

		m.checkEscalations()

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "multi-escalate")
		m.mu.RUnlock()

		if alert.LastEscalation != 2 {
			t.Errorf("expected escalation to level 2, got %d", alert.LastEscalation)
		}
		if len(alert.EscalationTimes) != 2 {
			t.Errorf("expected 2 escalation times, got %d", len(alert.EscalationTimes))
		}
	})

	t.Run("does not re-escalate already escalated level", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		oldTime := time.Now().Add(-45 * time.Minute)
		m.mu.Lock()
		m.config.ActivationState = ActivationActive
		m.config.Schedule.Escalation.Enabled = true
		m.config.Schedule.Escalation.Levels = []EscalationLevel{
			{After: 30, Notify: "email"},
		}
		m.activeAlerts["already-escalated"] = &Alert{
			ID:              "already-escalated",
			StartTime:       oldTime,
			LastEscalation:  1,
			EscalationTimes: []time.Time{time.Now().Add(-10 * time.Minute)},
		}
		m.mu.Unlock()

		m.checkEscalations()

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "already-escalated")
		m.mu.RUnlock()

		if alert.LastEscalation != 1 {
			t.Errorf("expected escalation to remain at 1, got %d", alert.LastEscalation)
		}
		if len(alert.EscalationTimes) != 1 {
			t.Errorf("expected 1 escalation time (unchanged), got %d", len(alert.EscalationTimes))
		}
	})

	t.Run("does not escalate before threshold time", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		recentTime := time.Now().Add(-10 * time.Minute) // Only 10 minutes ago
		m.mu.Lock()
		m.config.ActivationState = ActivationActive
		m.config.Schedule.Escalation.Enabled = true
		m.config.Schedule.Escalation.Levels = []EscalationLevel{
			{After: 30, Notify: "email"}, // 30 minutes threshold
		}
		m.activeAlerts["recent-alert"] = &Alert{
			ID:             "recent-alert",
			StartTime:      recentTime,
			LastEscalation: 0,
		}
		m.mu.Unlock()

		m.checkEscalations()

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "recent-alert")
		m.mu.RUnlock()

		if alert.LastEscalation != 0 {
			t.Error("expected no escalation for recent alert")
		}
	})
}

// A config save re-judges open TrueNAS disk temperature alerts against the
// threshold the next evaluation applies to each disk's type.
func TestTrueNASDiskTemperatureAlertsReevaluatePerDiskType(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	cfg := unifiedEvalBaseConfig()
	cfg.TrueNASDiskDefaults = ThresholdConfig{}
	configureUnifiedEvalManager(t, m, cfg)

	nvme := trueNASTemperatureDisk("nvme0n1", "nvme", 72)
	sata := trueNASTemperatureDisk("sda", "sata", 57)
	checkTrueNASTemperatureDisk(t, m, nvme)
	checkTrueNASTemperatureDisk(t, m, sata)
	for _, disk := range []unifiedresources.Resource{nvme, sata} {
		if _, firing := trueNASDiskTemperatureAlert(t, m, disk); !firing {
			t.Fatalf("%s did not fire before the save: %v", disk.ID, alertKeys(m))
		}
	}

	// Raising only the NVMe trigger resolves the NVMe alert and leaves the
	// SATA alert, still over its own trigger, open.
	m.mu.Lock()
	m.config.DiskTempByType["nvme"] = HysteresisThreshold{Trigger: 75, Clear: 70}
	m.reevaluateActiveAlertsLocked()
	m.mu.Unlock()
	if _, firing := trueNASDiskTemperatureAlert(t, m, nvme); firing {
		t.Fatalf("NVMe alert at 72C stayed open under a 75C NVMe trigger")
	}
	if _, firing := trueNASDiskTemperatureAlert(t, m, sata); !firing {
		t.Fatalf("SATA alert at 57C resolved under its unchanged 55C trigger")
	}
}

// An alert raised before it recorded its disk type is held to the lowest
// per-type trigger, so a save never resolves an alert the next evaluation
// raises again.
func TestTrueNASDiskTemperatureAlertWithoutDiskTypeHeldAtLowestTrigger(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	cfg := unifiedEvalBaseConfig()
	cfg.TrueNASDiskDefaults = ThresholdConfig{}
	cfg.AgentDefaults.DiskTemperature = &HysteresisThreshold{Trigger: 70, Clear: 65}
	cfg.DiskTempByType = map[string]HysteresisThreshold{"nvme": {Trigger: 60, Clear: 55}}
	configureUnifiedEvalManager(t, m, cfg)

	nvme := trueNASTemperatureDisk("nvme0n1", "nvme", 66)
	checkTrueNASTemperatureDisk(t, m, nvme)
	alert, firing := trueNASDiskTemperatureAlert(t, m, nvme)
	if !firing {
		t.Fatalf("NVMe at 66C did not fire under a 60C NVMe trigger: %v", alertKeys(m))
	}

	m.mu.Lock()
	delete(alert.Metadata, "diskType")
	m.reevaluateActiveAlertsLocked()
	m.mu.Unlock()
	if _, firing := trueNASDiskTemperatureAlert(t, m, nvme); !firing {
		t.Fatalf("an alert without a disk type was resolved by the 70C agent default although its NVMe trigger is 60C")
	}
}

func TestCleanupAlertsForNodes(t *testing.T) {
	// t.Parallel()

	t.Run("removes alerts for non-existent nodes", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts["alert-old-node"] = &Alert{
			ID:   "alert-old-node",
			Node: "old-node",
		}
		m.activeAlerts["alert-valid-node"] = &Alert{
			ID:   "alert-valid-node",
			Node: "valid-node",
		}
		m.mu.Unlock()

		existingNodes := map[string]bool{
			"valid-node": true,
		}

		m.CleanupAlertsForNodes(existingNodes)

		// Give async save goroutine time to complete
		time.Sleep(50 * time.Millisecond)

		m.mu.RLock()
		_, oldExists := testLookupActiveAlert(t, m, "alert-old-node")
		_, validExists := testLookupActiveAlert(t, m, "alert-valid-node")
		m.mu.RUnlock()

		if oldExists {
			t.Error("expected alert for old node to be removed")
		}
		if !validExists {
			t.Error("expected alert for valid node to remain")
		}
	})

	t.Run("skips Docker alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts["docker-container-state"] = &Alert{
			ID:         "docker-container-state",
			ResourceID: "docker:host1:container1",
			Node:       "non-existent-node",
		}
		m.activeAlerts["alert-with-docker-resource"] = &Alert{
			ID:         "alert-with-docker-resource",
			ResourceID: "docker:host2:container2",
			Node:       "non-existent-node",
		}
		m.mu.Unlock()

		existingNodes := map[string]bool{}

		m.CleanupAlertsForNodes(existingNodes)

		m.mu.RLock()
		_, dockerExists := testLookupActiveAlert(t, m, "docker-container-state")
		_, dockerResourceExists := testLookupActiveAlert(t, m, "alert-with-docker-resource")
		m.mu.RUnlock()

		if !dockerExists {
			t.Error("expected docker alert to be preserved")
		}
		if !dockerResourceExists {
			t.Error("expected alert with docker resource to be preserved")
		}
	})

	t.Run("skips PBS alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		pbsState := canonicalConnectivityStateID("pbs1")
		m.activeAlerts[pbsState] = &Alert{
			ID:         pbsState,
			ResourceID: "pbs1",
			Node:       "non-existent-node",
			Metadata:   map[string]interface{}{"resourceType": "pbs"},
		}
		m.activeAlerts["pbs-backup-alert"] = &Alert{
			ID:   "pbs-backup-alert",
			Type: "pbs-offline",
			Node: "non-existent-node",
		}
		m.mu.Unlock()

		existingNodes := map[string]bool{}

		m.CleanupAlertsForNodes(existingNodes)

		m.mu.RLock()
		_, pbsExists := testLookupActiveAlert(t, m, pbsState)
		_, pbsTypeExists := testLookupActiveAlert(t, m, "pbs-backup-alert")
		m.mu.RUnlock()

		if !pbsExists {
			t.Error("expected pbs-prefixed alert to be preserved")
		}
		if !pbsTypeExists {
			t.Error("expected pbs-offline type alert to be preserved")
		}
	})

	t.Run("removes alerts with empty node", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts["empty-node-alert"] = &Alert{
			ID:   "empty-node-alert",
			Node: "",
		}
		m.mu.Unlock()

		existingNodes := map[string]bool{
			"valid-node": true,
		}

		m.CleanupAlertsForNodes(existingNodes)

		time.Sleep(50 * time.Millisecond)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "empty-node-alert")
		m.mu.RUnlock()

		if exists {
			t.Error("expected alert with empty node to be removed")
		}
	})

	t.Run("handles nil alert in map", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts["nil-alert"] = nil
		m.activeAlerts["valid-alert"] = &Alert{
			ID:   "valid-alert",
			Node: "valid-node",
		}
		m.mu.Unlock()

		existingNodes := map[string]bool{
			"valid-node": true,
		}

		// Should not panic
		m.CleanupAlertsForNodes(existingNodes)

		m.mu.RLock()
		_, validExists := testLookupActiveAlert(t, m, "valid-alert")
		m.mu.RUnlock()

		if !validExists {
			t.Error("expected valid alert to remain")
		}
	})

	t.Run("no cleanup needed logs correctly", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts["valid-alert"] = &Alert{
			ID:   "valid-alert",
			Node: "valid-node",
		}
		m.mu.Unlock()

		existingNodes := map[string]bool{
			"valid-node": true,
		}

		// Should not panic and should not remove any alerts
		m.CleanupAlertsForNodes(existingNodes)

		m.mu.RLock()
		count := len(m.activeAlerts)
		m.mu.RUnlock()

		if count != 1 {
			t.Errorf("expected 1 alert, got %d", count)
		}
	})

	t.Run("preserves agent-sourced alerts even when node not in existingNodes map", func(t *testing.T) {
		// Agent-sourced resources (Unraid, standalone Linux hosts, TrueNAS,
		// anything reached via Pulse Agent) do not appear in existingNodes
		// — that map is built from Proxmox nodes and PBS instances.
		// Without the agent: ResourceID carve-out, the cleanup pass
		// removes the alert every cycle and the next poll re-creates it
		// as new, calling AddAlert and appending a duplicate history row.
		// The 30-second cycle produces ~3,980 history entries in 7 days
		// for what should be a handful of persistent issues. This test
		// locks in the carve-out.
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts["agent-unraid-array"] = &Alert{
			ID:         "agent-unraid-array",
			ResourceID: "agent:de6d3fee-2595-6c2b-6b08-43db6b0ab427/storage:unraid-array",
			Type:       "storage-topology",
			Node:       "", // Agent alerts often have no Proxmox-style node.
		}
		m.activeAlerts["agent-cpu"] = &Alert{
			ID:         "agent-cpu",
			ResourceID: "agent:de6d3fee-2595-6c2b-6b08-43db6b0ab427",
			Type:       "cpu",
			Node:       "",
		}
		m.activeAlerts["proxmox-stale"] = &Alert{
			ID:   "proxmox-stale",
			Node: "decommissioned-pve",
		}
		m.mu.Unlock()

		// Only the legitimate Proxmox nodes are in the map — neither agent
		// resource appears here, mirroring production behaviour where
		// existingNodes is sourced from state.Nodes + state.PBSInstances.
		existingNodes := map[string]bool{"pve1": true}

		m.CleanupAlertsForNodes(existingNodes)
		time.Sleep(50 * time.Millisecond)

		m.mu.RLock()
		_, unraidStays := testLookupActiveAlert(t, m, "agent-unraid-array")
		_, agentCPUStays := testLookupActiveAlert(t, m, "agent-cpu")
		_, staleStays := testLookupActiveAlert(t, m, "proxmox-stale")
		m.mu.RUnlock()

		if !unraidStays {
			t.Error("agent-sourced Unraid alert must survive cleanup; carve-out missing")
		}
		if !agentCPUStays {
			t.Error("agent-sourced CPU alert must survive cleanup; carve-out missing")
		}
		if staleStays {
			t.Error("non-agent alert with stale node must still be removed (control case)")
		}
	})

	t.Run("preserves non-node canonical infrastructure alerts", func(t *testing.T) {
		m := newTestManager(t)

		storageProviderID := buildCanonicalStateID("storage-1", "alertspec:provider-incident:test")
		pmgQueueID := buildCanonicalStateID("pmg-main", "pmg-main-oldest-message")

		m.mu.Lock()
		m.activeAlerts[storageProviderID] = &Alert{
			ID:            storageProviderID,
			ResourceID:    "storage-1",
			Type:          "storage-incident",
			CanonicalKind: string(alertspecs.AlertSpecKindProviderIncident),
			Node:          "",
		}
		m.activeAlerts[pmgQueueID] = &Alert{
			ID:         pmgQueueID,
			ResourceID: "pmg-main",
			Type:       "message-age",
			Node:       "",
			Metadata:   map[string]interface{}{"resourceType": "pmg"},
		}
		m.activeAlerts["proxmox-empty-node"] = &Alert{
			ID:   "proxmox-empty-node",
			Node: "",
		}
		m.mu.Unlock()

		m.CleanupAlertsForNodes(map[string]bool{"pve1": true})
		time.Sleep(50 * time.Millisecond)

		m.mu.RLock()
		_, storageStays := testLookupActiveAlert(t, m, storageProviderID)
		_, pmgStays := testLookupActiveAlert(t, m, pmgQueueID)
		_, proxmoxStays := testLookupActiveAlert(t, m, "proxmox-empty-node")
		m.mu.RUnlock()

		if !storageStays {
			t.Error("canonical provider incident must survive node cleanup")
		}
		if !pmgStays {
			t.Error("PMG alert must survive node cleanup")
		}
		if proxmoxStays {
			t.Error("plain node-scoped alert with empty node should still be removed")
		}
	})

	t.Run("preserves PMG alerts created by canonical stateful evaluator", func(t *testing.T) {
		m := newTestManager(t)
		pmgState := buildCanonicalStateID("pmg1", "pmg1-oldest-message")

		m.checkPMGOldestMessage(models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Host: "https://pmg.mock.lan:8006",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: &models.PMGQueueStatus{OldestAge: 2400}},
			},
		}, PMGThresholdConfig{
			OldestMessageWarnMins: 30,
			OldestMessageCritMins: 60,
		}, exactPMGNodeQueueObservation)

		m.CleanupAlertsForNodes(map[string]bool{"pve1": true})
		time.Sleep(50 * time.Millisecond)

		m.mu.RLock()
		alert, pmgStays := testLookupActiveAlert(t, m, pmgState)
		m.mu.RUnlock()

		if !pmgStays {
			t.Fatal("PMG alert created by canonical stateful evaluator must survive node cleanup")
		}
		if got := alert.Metadata["resourceType"]; got != string(unifiedresources.ResourceTypePMG) {
			t.Fatalf("resourceType = %v, want pmg", got)
		}
	})
}

// TestCleanupAlertsForNodesKeepsPlatformMetricAlerts pins that the Proxmox
// node cleanup, which runs on every Proxmox poll, leaves Kubernetes, TrueNAS
// and vSphere metric alerts alone. Their Node is a cluster or platform host,
// never a Proxmox node, and their resourceType is a display label.
func TestCleanupAlertsForNodesKeepsPlatformMetricAlerts(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	configureUnifiedEvalManager(t, m, unifiedEvalBaseConfig())

	inputs := []*UnifiedResourceInput{
		{ID: "physical-disk:truenas-main/sda", Type: "truenas-disk", Name: "sda", Node: "truenas-main", Instance: "TrueNAS", Temperature: &UnifiedResourceMetric{Value: 80, Percent: 80}},
		{ID: "storage:truenas-main/pool:tank", Type: "truenas-pool", Name: "tank", Node: "truenas-main", Instance: "TrueNAS", Disk: &UnifiedResourceMetric{Percent: 95}},
		{ID: "k8s:prod:pod:api", Type: "pod", Name: "api", Node: "k8s-node-1", Instance: "prod", CPU: &UnifiedResourceMetric{Percent: 99}},
		{ID: "vmware:vc:vm:app-01", Type: "vmware-vm", Name: "app-01", Node: "esxi-01", Instance: "vc", CPU: &UnifiedResourceMetric{Percent: 99}},
	}
	for _, input := range inputs {
		m.CheckUnifiedResource(input)
	}
	platformAlerts := alertKeys(m)
	if len(platformAlerts) != len(inputs) {
		t.Fatalf("expected one alert per platform resource, got %v", platformAlerts)
	}

	m.CleanupAlertsForNodes(map[string]bool{"pve1": true})

	for _, alertID := range platformAlerts {
		if _, exists := testLookupActiveAlert(t, m, alertID); !exists {
			t.Fatalf("Proxmox node cleanup removed platform alert %q; remaining %v", alertID, alertKeys(m))
		}
	}

	// The platform id alone keeps an alert whose label is not recognised.
	m.mu.Lock()
	labels := make(map[*Alert]interface{}, len(m.activeAlerts))
	for _, alert := range m.activeAlerts {
		labels[alert] = alert.Metadata["resourceType"]
		alert.Metadata["resourceType"] = "Unrecognised"
	}
	m.mu.Unlock()
	m.CleanupAlertsForNodes(map[string]bool{"pve1": true})
	if got := alertKeys(m); len(got) != len(platformAlerts) {
		t.Fatalf("platform alerts removed despite their platformType: %v", got)
	}
	m.mu.Lock()
	for alert, label := range labels {
		alert.Metadata["resourceType"] = label
	}
	m.mu.Unlock()

	// A legacy-shaped alert whose metadata predates platformType is still kept
	// by its display label.
	m.mu.Lock()
	for _, alert := range m.activeAlerts {
		delete(alert.Metadata, alertPlatformTypeKey)
	}
	m.mu.Unlock()
	m.CleanupAlertsForNodes(map[string]bool{"pve1": true})
	if got := alertKeys(m); len(got) != len(platformAlerts) {
		t.Fatalf("display-label platform alerts removed without platformType: %v", got)
	}
}

// The cleanup still removes a Proxmox guest alert whose node left the estate.
func TestCleanupAlertsForNodesStillRemovesMissingProxmoxNodeAlerts(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	configureUnifiedEvalManager(t, m, unifiedEvalBaseConfig())

	m.CheckUnifiedResource(&UnifiedResourceInput{ID: "pve-gone:node-gone:101", Type: "vm", Name: "vm-101", Node: "node-gone", Instance: "pve-gone", CPU: &UnifiedResourceMetric{Percent: 99}})
	if len(alertKeys(m)) != 1 {
		t.Fatalf("expected the guest CPU alert, got %v", alertKeys(m))
	}
	m.CleanupAlertsForNodes(map[string]bool{"pve1": true})
	if got := alertKeys(m); len(got) != 0 {
		t.Fatalf("guest alert on a removed node survived cleanup: %v", got)
	}
}

// The alerts of a node that left its cluster end with a message to whoever was
// told. Another connection's alerts wait for that connection's own poll.
func TestCleanupAlertsForPolledNodesResolvesRemovedNodeAlerts(t *testing.T) {
	m := newTestManager(t)
	configureUnifiedEvalManager(t, m, unifiedEvalBaseConfig())
	var mu sync.Mutex
	closed := map[string]AlertResolutionReason{}
	m.SetResolvedAlertCallback(func(alert *ResolvedAlert) {
		mu.Lock()
		defer mu.Unlock()
		if alert.Resolution != nil {
			closed[alert.ResourceID] = alert.Resolution.Reason
		} else {
			closed[alert.ResourceID] = ""
		}
	})
	guest := func(instance, node, vmid string) {
		m.CheckUnifiedResource(&UnifiedResourceInput{ID: instance + ":" + node + ":" + vmid, Type: "vm", Name: "vm-" + vmid, Node: node, Instance: instance, CPU: &UnifiedResourceMetric{Percent: 99}})
	}
	guest("lab", "pve1", "100")
	guest("lab", "gone", "101")
	guest("other", "remote", "102")

	// Nothing was listed, so nothing is known to be gone.
	m.CleanupAlertsForPolledNodes("lab", nil, map[string]bool{})
	if got := alertKeys(m); len(got) != 3 {
		t.Fatalf("alerts after an empty inventory = %v, want all three", got)
	}
	// Right after a restart only lab's nodes are in the state.
	lab := map[string]bool{"pve1": true}
	m.CleanupAlertsForPolledNodes("lab", lab, lab)
	if got := alertKeys(m); len(got) != 2 {
		t.Fatalf("alerts = %v, want pve1's and the other connection's", got)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		reason, told := closed["lab:gone:101"]
		count := len(closed)
		mu.Unlock()
		if told {
			if reason != AlertResolutionNoLongerMonitored || count != 1 {
				t.Fatalf("closed = %v", closed)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the removed node's alert ended without a message")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestCheckZFSPoolHealth(t *testing.T) {
	t.Parallel()
	// t.Parallel()
	poolStateAlertID := buildCanonicalStateID("local-zfs/zfs-pool:rpool", "local-zfs/zfs-pool:rpool-state")
	poolErrorsAlertID := buildCanonicalStateID("local-zfs/zfs-pool:rpool", "local-zfs/zfs-pool:rpool-errors")
	deviceAlertID := buildCanonicalStateID("local-zfs/zfs-pool:rpool/device:sda", "local-zfs/zfs-pool:rpool/device:sda-health")

	t.Run("nil ZFSPool returns early", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		storage := models.Storage{
			ID:      "local-zfs",
			Name:    "Local ZFS",
			Node:    "pve-node1",
			ZFSPool: nil,
		}

		// Should not panic
		m.checkZFSPoolHealth(storage)

		m.mu.RLock()
		count := len(m.activeAlerts)
		m.mu.RUnlock()

		if count != 0 {
			t.Errorf("expected no alerts for nil pool, got %d", count)
		}
	})

	t.Run("ONLINE pool does not create state alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		storage := models.Storage{
			ID:   "local-zfs",
			Name: "Local ZFS",
			Node: "pve-node1",
			ZFSPool: &models.ZFSPool{
				Name:  "rpool",
				State: "ONLINE",
			},
		}

		m.checkZFSPoolHealth(storage)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, poolStateAlertID)
		m.mu.RUnlock()

		if exists {
			t.Error("expected no state alert for ONLINE pool")
		}
	})

	t.Run("DEGRADED pool creates warning alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		storage := models.Storage{
			ID:       "local-zfs",
			Name:     "Local ZFS",
			Node:     "pve-node1",
			Instance: "pve-instance",
			ZFSPool: &models.ZFSPool{
				Name:  "rpool",
				State: "DEGRADED",
			},
		}

		m.checkZFSPoolHealth(storage)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, poolStateAlertID)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected state alert for DEGRADED pool")
		}
		if alert.Level != AlertLevelWarning {
			t.Errorf("expected warning level, got %s", alert.Level)
		}
		if alert.Type != "zfs-pool-state" {
			t.Errorf("expected type 'zfs-pool-state', got %s", alert.Type)
		}
	})

	t.Run("FAULTED pool creates critical alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		storage := models.Storage{
			ID:   "local-zfs",
			Name: "Local ZFS",
			Node: "pve-node1",
			ZFSPool: &models.ZFSPool{
				Name:  "rpool",
				State: "FAULTED",
			},
		}

		m.checkZFSPoolHealth(storage)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, poolStateAlertID)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected state alert for FAULTED pool")
		}
		if alert.Level != AlertLevelCritical {
			t.Errorf("expected critical level, got %s", alert.Level)
		}
		if got := alert.Metadata["canonicalAlertKind"]; got != "health-assessment" {
			t.Fatalf("canonicalAlertKind = %v, want health-assessment", got)
		}
		if got := alert.Metadata["canonicalSpecID"]; got != "local-zfs/zfs-pool:rpool-state" {
			t.Fatalf("canonicalSpecID = %v, want local-zfs/zfs-pool:rpool-state", got)
		}
	})

	t.Run("UNAVAIL pool creates critical alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		storage := models.Storage{
			ID:   "local-zfs",
			Name: "Local ZFS",
			Node: "pve-node1",
			ZFSPool: &models.ZFSPool{
				Name:  "rpool",
				State: "UNAVAIL",
			},
		}

		m.checkZFSPoolHealth(storage)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, poolStateAlertID)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected state alert for UNAVAIL pool")
		}
		if alert.Level != AlertLevelCritical {
			t.Errorf("expected critical level, got %s", alert.Level)
		}
	})

	t.Run("pool coming back ONLINE clears state alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Pre-create a state alert
		m.mu.Lock()
		m.activeAlerts[poolStateAlertID] = &Alert{
			ID:    poolStateAlertID,
			Level: AlertLevelWarning,
		}
		m.mu.Unlock()

		storage := models.Storage{
			ID:   "local-zfs",
			Name: "Local ZFS",
			Node: "pve-node1",
			ZFSPool: &models.ZFSPool{
				Name:  "rpool",
				State: "ONLINE",
			},
		}

		m.checkZFSPoolHealth(storage)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, poolStateAlertID)
		m.mu.RUnlock()

		if exists {
			t.Error("expected state alert to be cleared when pool is ONLINE")
		}
	})

	t.Run("pool with errors creates error alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		storage := models.Storage{
			ID:   "local-zfs",
			Name: "Local ZFS",
			Node: "pve-node1",
			ZFSPool: &models.ZFSPool{
				Name:           "rpool",
				State:          "ONLINE",
				ReadErrors:     5,
				WriteErrors:    2,
				ChecksumErrors: 1,
			},
		}

		m.checkZFSPoolHealth(storage)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, poolErrorsAlertID)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected errors alert for pool with errors")
		}
		if alert.Type != "zfs-pool-errors" {
			t.Errorf("expected type 'zfs-pool-errors', got %s", alert.Type)
		}
		if alert.Value != 8 { // 5 + 2 + 1
			t.Errorf("expected value 8, got %f", alert.Value)
		}
		if got := alert.Metadata["canonicalAlertKind"]; got != "health-assessment" {
			t.Fatalf("canonicalAlertKind = %v, want health-assessment", got)
		}
		if got := alert.Metadata["canonicalSpecID"]; got != "local-zfs/zfs-pool:rpool-errors" {
			t.Fatalf("canonicalSpecID = %v, want local-zfs/zfs-pool:rpool-errors", got)
		}
	})

	t.Run("pool error count increase updates alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		oldTime := time.Now().Add(-1 * time.Hour)
		m.mu.Lock()
		m.activeAlerts[poolErrorsAlertID] = &Alert{
			ID:        poolErrorsAlertID,
			Value:     5,
			StartTime: oldTime,
		}
		m.mu.Unlock()

		storage := models.Storage{
			ID:   "local-zfs",
			Name: "Local ZFS",
			Node: "pve-node1",
			ZFSPool: &models.ZFSPool{
				Name:           "rpool",
				State:          "ONLINE",
				ReadErrors:     10,
				WriteErrors:    0,
				ChecksumErrors: 0,
			},
		}

		m.checkZFSPoolHealth(storage)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, poolErrorsAlertID)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected errors alert to exist")
		}
		if alert.Value != 10 {
			t.Errorf("expected value 10, got %f", alert.Value)
		}
		// Start time should be preserved
		if !alert.StartTime.Equal(oldTime) {
			t.Error("expected StartTime to be preserved on update")
		}
	})

	t.Run("pool error count decrease does not overwrite existing alert", func(t *testing.T) {
		m := newTestManager(t)

		oldTime := time.Now().Add(-1 * time.Hour)
		m.mu.Lock()
		m.activeAlerts[poolErrorsAlertID] = &Alert{
			ID:        poolErrorsAlertID,
			Type:      "zfs-pool-errors",
			Level:     AlertLevelWarning,
			Value:     10,
			StartTime: oldTime,
			LastSeen:  oldTime,
			Metadata: map[string]interface{}{
				"pool_name":       "rpool",
				"read_errors":     int64(10),
				"write_errors":    int64(0),
				"checksum_errors": int64(0),
			},
		}
		m.mu.Unlock()

		storage := models.Storage{
			ID:   "local-zfs",
			Name: "Local ZFS",
			Node: "pve-node1",
			ZFSPool: &models.ZFSPool{
				Name:           "rpool",
				State:          "ONLINE",
				ReadErrors:     5,
				WriteErrors:    0,
				ChecksumErrors: 0,
			},
		}

		m.checkZFSPoolHealth(storage)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, poolErrorsAlertID)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected errors alert to exist")
		}
		if alert.Value != 10 {
			t.Fatalf("expected existing higher value to be preserved, got %f", alert.Value)
		}
		if !alert.StartTime.Equal(oldTime) {
			t.Error("expected StartTime to remain unchanged")
		}
	})

	t.Run("pool with no errors clears error alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts[poolErrorsAlertID] = &Alert{
			ID: poolErrorsAlertID,
		}
		m.mu.Unlock()

		storage := models.Storage{
			ID:   "local-zfs",
			Name: "Local ZFS",
			Node: "pve-node1",
			ZFSPool: &models.ZFSPool{
				Name:           "rpool",
				State:          "ONLINE",
				Scan:           "none requested",
				ReadErrors:     0,
				WriteErrors:    0,
				ChecksumErrors: 0,
			},
		}

		m.checkZFSPoolHealth(storage)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, poolErrorsAlertID)
		m.mu.RUnlock()

		if exists {
			t.Error("expected errors alert to be cleared when no errors")
		}
	})

	t.Run("device with errors creates device alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		storage := models.Storage{
			ID:   "local-zfs",
			Name: "Local ZFS",
			Node: "pve-node1",
			ZFSPool: &models.ZFSPool{
				Name:  "rpool",
				State: "ONLINE",
				Devices: []models.ZFSDevice{
					{Name: "sda", State: "ONLINE", ReadErrors: 3, WriteErrors: 0, ChecksumErrors: 0},
				},
			},
		}

		m.checkZFSPoolHealth(storage)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, deviceAlertID)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected device alert for device with errors")
		}
		if alert.Type != "zfs-device" {
			t.Errorf("expected type 'zfs-device', got %s", alert.Type)
		}
	})

	t.Run("device path resource name separates pool and device", func(t *testing.T) {
		m := newTestManager(t)

		storage := models.Storage{
			ID:   "local-zfs",
			Name: "local-zfs",
			Node: "pve-node1",
			ZFSPool: &models.ZFSPool{
				Name:  "data",
				State: "ONLINE",
				Devices: []models.ZFSDevice{
					{Name: "/dev/sda4", State: "ONLINE", ReadErrors: 3, WriteErrors: 0, ChecksumErrors: 5},
				},
			},
		}

		m.checkZFSPoolHealth(storage)

		devicePathAlertID := buildCanonicalStateID(
			"local-zfs/zfs-pool:data/device:dev-sda4",
			"local-zfs/zfs-pool:data/device:dev-sda4-health",
		)
		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, devicePathAlertID)
		m.mu.RUnlock()

		if alert.ResourceName != "local-zfs (data, /dev/sda4)" {
			t.Fatalf("expected resource name to preserve device path without path-joining labels, got %q", alert.ResourceName)
		}
		if strings.Contains(alert.ResourceName, "//") {
			t.Fatalf("expected resource name not to contain doubled slash, got %q", alert.ResourceName)
		}
	})

	t.Run("device in FAULTED state creates critical alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		storage := models.Storage{
			ID:   "local-zfs",
			Name: "Local ZFS",
			Node: "pve-node1",
			ZFSPool: &models.ZFSPool{
				Name:  "rpool",
				State: "DEGRADED",
				Devices: []models.ZFSDevice{
					{Name: "sda", State: "FAULTED"},
				},
			},
		}

		m.checkZFSPoolHealth(storage)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, deviceAlertID)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected device alert for FAULTED device")
		}
		if alert.Level != AlertLevelCritical {
			t.Errorf("expected critical level for FAULTED device, got %s", alert.Level)
		}
		if got := alert.Metadata["canonicalAlertKind"]; got != "health-assessment" {
			t.Fatalf("canonicalAlertKind = %v, want health-assessment", got)
		}
		if got := alert.Metadata["canonicalSpecID"]; got != "local-zfs/zfs-pool:rpool/device:sda-health" {
			t.Fatalf("canonicalSpecID = %v, want local-zfs/zfs-pool:rpool/device:sda-health", got)
		}
	})

	t.Run("healthy device clears device alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts[deviceAlertID] = &Alert{
			ID: deviceAlertID,
		}
		m.mu.Unlock()

		storage := models.Storage{
			ID:   "local-zfs",
			Name: "Local ZFS",
			Node: "pve-node1",
			ZFSPool: &models.ZFSPool{
				Name:  "rpool",
				State: "ONLINE",
				Devices: []models.ZFSDevice{
					{Name: "sda", State: "ONLINE", ReadErrors: 0, WriteErrors: 0, ChecksumErrors: 0},
				},
			},
		}

		m.checkZFSPoolHealth(storage)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, deviceAlertID)
		m.mu.RUnlock()

		if exists {
			t.Error("expected device alert to be cleared for healthy device")
		}
	})

	t.Run("SPARE device in normal state does not create alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		storage := models.Storage{
			ID:   "local-zfs",
			Name: "Local ZFS",
			Node: "pve-node1",
			ZFSPool: &models.ZFSPool{
				Name:  "rpool",
				State: "ONLINE",
				Devices: []models.ZFSDevice{
					{Name: "sdb", State: "SPARE", ReadErrors: 0, WriteErrors: 0, ChecksumErrors: 0},
				},
			},
		}

		m.checkZFSPoolHealth(storage)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "zfs-device-local-zfs-sdb")
		m.mu.RUnlock()

		if exists {
			t.Error("expected no alert for SPARE device without errors")
		}
	})
}

func TestZFSDeviceAlertsClearWhenThePoolRecovers(t *testing.T) {
	m := newTestManager(t)
	check := func(pool models.ZFSPool) bool {
		pool.Name = "tank"
		m.checkZFSPoolHealth(models.Storage{ID: "pve1-tank", Name: "tank", Node: "pve1", ZFSPool: &pool})
		return testHasActiveAlert(t, m, buildCanonicalStateID("pve1-tank/zfs-pool:tank/device:sdb", "pve1-tank/zfs-pool:tank/device:sdb-health"))
	}
	if !check(models.ZFSPool{State: "DEGRADED", Scan: "none requested", Devices: []models.ZFSDevice{{Name: "sdb", State: "FAULTED"}}}) {
		t.Fatal("a faulted device raised no alert")
	}
	if !check(models.ZFSPool{State: "ONLINE"}) {
		t.Fatal("cleared although the pool's details could not be read")
	}
	if check(models.ZFSPool{State: "ONLINE", DetailsRead: true}) {
		t.Fatal("the alert stayed open after the pool recovered, for lack of a status line")
	}
	check(models.ZFSPool{State: "DEGRADED", Scan: "none requested", Devices: []models.ZFSDevice{{Name: "sdb", State: "FAULTED"}}})
	if check(models.ZFSPool{State: "ONLINE", Scan: "resilvered 1.2T with 0 errors"}) {
		t.Fatal("the alert stayed open after the pool recovered")
	}
}

func TestCheckPMGNodeQueues(t *testing.T) {
	t.Parallel()
	// t.Parallel()
	totalQueueState := buildCanonicalStateID("pmg1", "pmg1-node1-queue-total")

	t.Run("empty nodes returns early", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		pmg := models.PMGInstance{
			ID:    "pmg1",
			Name:  "PMG 1",
			Nodes: []models.PMGNodeStatus{},
		}

		defaults := PMGThresholdConfig{
			QueueTotalWarning: 100,
		}

		// Should not panic
		m.checkPMGNodeQueues(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		count := len(m.activeAlerts)
		m.mu.RUnlock()

		if count != 0 {
			t.Errorf("expected no alerts for empty nodes, got %d", count)
		}
	})

	t.Run("nil QueueStatus is skipped", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: nil},
			},
		}

		defaults := PMGThresholdConfig{
			QueueTotalWarning: 100,
		}

		m.checkPMGNodeQueues(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		count := len(m.activeAlerts)
		m.mu.RUnlock()

		if count != 0 {
			t.Errorf("expected no alerts for nil QueueStatus, got %d", count)
		}
	})

	t.Run("total queue warning alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: &models.PMGQueueStatus{Total: 80}},
			},
		}

		defaults := PMGThresholdConfig{
			QueueTotalWarning:  100, // 60% scaled = 60
			QueueTotalCritical: 200, // 80% scaled = 160
		}

		m.checkPMGNodeQueues(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, totalQueueState)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected total queue warning alert")
		}
		if alert.Level != AlertLevelWarning {
			t.Errorf("expected warning level, got %s", alert.Level)
		}
		if alert.Value != 80 {
			t.Errorf("expected value 80, got %f", alert.Value)
		}
	})

	t.Run("total queue critical alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: &models.PMGQueueStatus{Total: 200}},
			},
		}

		defaults := PMGThresholdConfig{
			QueueTotalWarning:  100, // 60% scaled = 60
			QueueTotalCritical: 200, // 80% scaled = 160
		}

		m.checkPMGNodeQueues(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, totalQueueState)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected total queue critical alert")
		}
		if alert.Level != AlertLevelCritical {
			t.Errorf("expected critical level, got %s", alert.Level)
		}
	})

	t.Run("deferred queue warning alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: &models.PMGQueueStatus{Deferred: 40}},
			},
		}

		defaults := PMGThresholdConfig{
			DeferredQueueWarn:     50, // 60% scaled = 30
			DeferredQueueCritical: 100,
		}

		m.checkPMGNodeQueues(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "pmg1-node1-queue-deferred")
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected deferred queue warning alert")
		}
		if alert.Level != AlertLevelWarning {
			t.Errorf("expected warning level, got %s", alert.Level)
		}
	})

	t.Run("hold queue warning alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: &models.PMGQueueStatus{Hold: 25}},
			},
		}

		defaults := PMGThresholdConfig{
			HoldQueueWarn:     30, // 60% scaled = 18
			HoldQueueCritical: 60,
		}

		m.checkPMGNodeQueues(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "pmg1-node1-queue-hold")
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected hold queue warning alert")
		}
		if alert.Level != AlertLevelWarning {
			t.Errorf("expected warning level, got %s", alert.Level)
		}
	})

	t.Run("oldest message age warning alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: &models.PMGQueueStatus{OldestAge: 2400}}, // 40 minutes
			},
		}

		defaults := PMGThresholdConfig{
			OldestMessageWarnMins: 50, // 60% scaled = 30 minutes
			OldestMessageCritMins: 90,
		}

		m.checkPMGNodeQueues(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "pmg1-node1-oldest-message")
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected oldest message warning alert")
		}
		if alert.Level != AlertLevelWarning {
			t.Errorf("expected warning level, got %s", alert.Level)
		}
		if alert.Value != 40 { // 2400 seconds / 60 = 40 minutes
			t.Errorf("expected value 40, got %f", alert.Value)
		}
	})

	t.Run("below threshold clears alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Pre-create an alert
		m.mu.Lock()
		m.activeAlerts[totalQueueState] = &Alert{ID: totalQueueState}
		m.mu.Unlock()

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: &models.PMGQueueStatus{Total: 10}},
			},
		}

		defaults := PMGThresholdConfig{
			QueueTotalWarning:  100, // 60% scaled = 60
			QueueTotalCritical: 200,
		}

		m.checkPMGNodeQueues(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, totalQueueState)
		m.mu.RUnlock()

		if exists {
			t.Error("expected alert to be cleared when below threshold")
		}
	})

	t.Run("outlier detection adds note to message", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: &models.PMGQueueStatus{Total: 10}},
				{Name: "node2", QueueStatus: &models.PMGQueueStatus{Total: 10}},
				{Name: "node3", QueueStatus: &models.PMGQueueStatus{Total: 100}}, // outlier
			},
		}

		defaults := PMGThresholdConfig{
			QueueTotalWarning:  100, // 60% scaled = 60
			QueueTotalCritical: 200,
		}

		m.checkPMGNodeQueues(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "pmg1-node3-queue-total")
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected alert for outlier node")
		}
		if !strings.Contains(alert.Message, "outlier") {
			t.Errorf("expected message to contain 'outlier', got %s", alert.Message)
		}
	})

	t.Run("no thresholds configured does not create alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: &models.PMGQueueStatus{Total: 1000, Deferred: 500, Hold: 300}},
			},
		}

		defaults := PMGThresholdConfig{} // All zero

		m.checkPMGNodeQueues(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		count := len(m.activeAlerts)
		m.mu.RUnlock()

		if count != 0 {
			t.Errorf("expected no alerts when no thresholds configured, got %d", count)
		}
	})

	t.Run("updates existing alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		oldTime := time.Now().Add(-1 * time.Hour)
		m.mu.Lock()
		m.activeAlerts[totalQueueState] = &Alert{
			ID:        totalQueueState,
			Value:     60,
			Level:     AlertLevelWarning,
			LastSeen:  oldTime,
			StartTime: oldTime,
		}
		m.mu.Unlock()

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "PMG 1",
			Nodes: []models.PMGNodeStatus{
				{Name: "node1", QueueStatus: &models.PMGQueueStatus{Total: 200}},
			},
		}

		defaults := PMGThresholdConfig{
			QueueTotalWarning:  100, // 60% scaled = 60
			QueueTotalCritical: 200, // 80% scaled = 160
		}

		m.checkPMGNodeQueues(pmg, defaults, exactPMGNodeQueueObservation)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, totalQueueState)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected alert to exist")
		}
		if alert.Value != 200 {
			t.Errorf("expected value 200, got %f", alert.Value)
		}
		if alert.Level != AlertLevelCritical {
			t.Errorf("expected critical level, got %s", alert.Level)
		}
		if !alert.LastSeen.After(oldTime) {
			t.Error("expected LastSeen to be updated")
		}
	})
}

func TestDockerContainerHealthAlert(t *testing.T) {
	t.Parallel()
	t.Run("healthy container - no alert", func(t *testing.T) {
		m := newTestManager(t)

		host := models.DockerHost{
			ID:          "host-health-1",
			DisplayName: "Docker Host",
			Hostname:    "docker.local",
			Containers: []models.DockerContainer{
				{
					ID:     "container-1",
					Name:   "healthy-app",
					State:  "running",
					Status: "Up 10 minutes",
					Health: "healthy",
				},
			},
		}

		m.CheckDockerHost(host)

		resourceID := DockerContainerResourceID(host.ID, host.Containers[0].ID, "")
		alertID := fmt.Sprintf("docker-container-health-%s", resourceID)
		if testHasActiveAlert(t, m, alertID) {
			t.Fatal("expected no health alert for healthy container")
		}
	})

	t.Run("container with empty health - no alert", func(t *testing.T) {
		m := newTestManager(t)

		host := models.DockerHost{
			ID:          "host-health-2",
			DisplayName: "Docker Host",
			Hostname:    "docker.local",
			Containers: []models.DockerContainer{
				{
					ID:     "container-2",
					Name:   "no-health-check",
					State:  "running",
					Status: "Up 10 minutes",
					Health: "",
				},
			},
		}

		m.CheckDockerHost(host)

		resourceID := DockerContainerResourceID(host.ID, host.Containers[0].ID, "")
		alertID := fmt.Sprintf("docker-container-health-%s", resourceID)
		if testHasActiveAlert(t, m, alertID) {
			t.Fatal("expected no health alert for container with empty health")
		}
	})

	t.Run("container with none health - no alert", func(t *testing.T) {
		m := newTestManager(t)

		host := models.DockerHost{
			ID:          "host-health-3",
			DisplayName: "Docker Host",
			Hostname:    "docker.local",
			Containers: []models.DockerContainer{
				{
					ID:     "container-3",
					Name:   "no-health-check",
					State:  "running",
					Status: "Up 10 minutes",
					Health: "none",
				},
			},
		}

		m.CheckDockerHost(host)

		resourceID := DockerContainerResourceID(host.ID, host.Containers[0].ID, "")
		alertID := fmt.Sprintf("docker-container-health-%s", resourceID)
		if testHasActiveAlert(t, m, alertID) {
			t.Fatal("expected no health alert for container with none health")
		}
	})

	t.Run("container starting - no alert", func(t *testing.T) {
		m := newTestManager(t)

		host := models.DockerHost{
			ID:          "host-health-4",
			DisplayName: "Docker Host",
			Hostname:    "docker.local",
			Containers: []models.DockerContainer{
				{
					ID:     "container-4",
					Name:   "starting-app",
					State:  "running",
					Status: "Up 5 seconds",
					Health: "starting",
				},
			},
		}

		m.CheckDockerHost(host)

		resourceID := DockerContainerResourceID(host.ID, host.Containers[0].ID, "")
		alertID := fmt.Sprintf("docker-container-health-%s", resourceID)
		if testHasActiveAlert(t, m, alertID) {
			t.Fatal("expected no health alert for starting container")
		}
	})

	t.Run("unhealthy container - critical alert", func(t *testing.T) {
		m := newTestManager(t)

		host := models.DockerHost{
			ID:          "host-health-5",
			DisplayName: "Docker Host",
			Hostname:    "docker.local",
			Containers: []models.DockerContainer{
				{
					ID:     "container-5",
					Name:   "unhealthy-app",
					State:  "running",
					Status: "Up 10 minutes (unhealthy)",
					Health: "unhealthy",
				},
			},
		}

		m.CheckDockerHost(host)

		resourceID := DockerContainerResourceID(host.ID, host.Containers[0].ID, "")
		alertID := fmt.Sprintf("docker-container-health-%s", resourceID)
		alert, exists := testLookupActiveAlert(t, m, alertID)
		if !exists {
			t.Fatal("expected health alert for unhealthy container")
		}
		if alert.Level != AlertLevelCritical {
			t.Fatalf("expected critical alert for unhealthy container, got %s", alert.Level)
		}
		if alert.Type != "docker-container-health" {
			t.Fatalf("expected alert type docker-container-health, got %s", alert.Type)
		}
		if got := alert.Metadata["canonicalAlertKind"]; got != "health-assessment" {
			t.Fatalf("canonicalAlertKind = %v, want health-assessment", got)
		}
		if got := alert.Metadata["canonicalSpecID"]; got != resourceID+"-health" {
			t.Fatalf("canonicalSpecID = %v, want %s", got, resourceID+"-health")
		}
	})

	t.Run("container with other health status - warning alert", func(t *testing.T) {
		m := newTestManager(t)

		host := models.DockerHost{
			ID:          "host-health-6",
			DisplayName: "Docker Host",
			Hostname:    "docker.local",
			Containers: []models.DockerContainer{
				{
					ID:     "container-6",
					Name:   "degraded-app",
					State:  "running",
					Status: "Up 10 minutes",
					Health: "degraded",
				},
			},
		}

		m.CheckDockerHost(host)

		resourceID := DockerContainerResourceID(host.ID, host.Containers[0].ID, "")
		alertID := fmt.Sprintf("docker-container-health-%s", resourceID)
		alert, exists := testLookupActiveAlert(t, m, alertID)
		if !exists {
			t.Fatal("expected health alert for degraded container")
		}
		if alert.Level != AlertLevelWarning {
			t.Fatalf("expected warning alert for non-unhealthy bad status, got %s", alert.Level)
		}
	})

	t.Run("stopped container clears persisted unhealthy health", func(t *testing.T) {
		m := newTestManager(t)

		host := models.DockerHost{
			ID:          "host-health-stopped",
			DisplayName: "Docker Host",
			Hostname:    "docker.local",
			Containers: []models.DockerContainer{
				{
					ID:     "container-stopped",
					Name:   "stopped-app",
					State:  "running",
					Status: "Up 10 minutes (unhealthy)",
					Health: "unhealthy",
				},
			},
		}

		m.CheckDockerHost(host)

		resourceID := DockerContainerResourceID(host.ID, host.Containers[0].ID, "")
		alertID := fmt.Sprintf("docker-container-health-%s", resourceID)
		if !testHasActiveAlert(t, m, alertID) {
			t.Fatal("expected running unhealthy container to raise a health alert")
		}

		// Docker keeps the final health value after exit. It is stale once the
		// health check is no longer running and must not keep or re-open a health
		// alert alongside the runtime-state lifecycle.
		host.Containers[0].State = "exited"
		host.Containers[0].Status = "Exited (0) 1 minute ago"
		m.CheckDockerHost(host)
		m.CheckDockerHost(host)

		if testHasActiveAlert(t, m, alertID) {
			t.Fatal("expected persisted unhealthy health to stay cleared after container exit")
		}
	})

	t.Run("alert cleared when container becomes healthy", func(t *testing.T) {
		m := newTestManager(t)

		hostID := "host-health-7"
		containerID := "container-7"

		// First check with unhealthy container
		hostUnhealthy := models.DockerHost{
			ID:          hostID,
			DisplayName: "Docker Host",
			Hostname:    "docker.local",
			Containers: []models.DockerContainer{
				{
					ID:     containerID,
					Name:   "recovering-app",
					State:  "running",
					Status: "Up 10 minutes (unhealthy)",
					Health: "unhealthy",
				},
			},
		}

		m.CheckDockerHost(hostUnhealthy)

		resourceID := DockerContainerResourceID(hostID, containerID, "")
		alertID := fmt.Sprintf("docker-container-health-%s", resourceID)
		if !testHasActiveAlert(t, m, alertID) {
			t.Fatal("expected health alert to be raised")
		}

		// Now container becomes healthy
		hostHealthy := models.DockerHost{
			ID:          hostID,
			DisplayName: "Docker Host",
			Hostname:    "docker.local",
			Containers: []models.DockerContainer{
				{
					ID:     containerID,
					Name:   "recovering-app",
					State:  "running",
					Status: "Up 15 minutes",
					Health: "healthy",
				},
			},
		}

		m.CheckDockerHost(hostHealthy)

		if testHasActiveAlert(t, m, alertID) {
			t.Fatal("expected health alert to be cleared when container became healthy")
		}
	})
}

func TestDockerContainerOOMKillAlert(t *testing.T) {
	t.Parallel()
	t.Run("running container - no alert", func(t *testing.T) {
		m := newTestManager(t)

		host := models.DockerHost{
			ID:          "host-oom-1",
			DisplayName: "Docker Host",
			Hostname:    "docker.local",
			Containers: []models.DockerContainer{
				{
					ID:       "container-1",
					Name:     "running-app",
					State:    "running",
					Status:   "Up 10 minutes",
					ExitCode: 0,
				},
			},
		}

		m.CheckDockerHost(host)

		resourceID := DockerContainerResourceID(host.ID, host.Containers[0].ID, "")
		alertID := fmt.Sprintf("docker-container-oom-%s", resourceID)
		if testHasActiveAlert(t, m, alertID) {
			t.Fatal("expected no OOM alert for running container")
		}
	})

	t.Run("exited container with non-137 exit code - no alert", func(t *testing.T) {
		m := newTestManager(t)

		host := models.DockerHost{
			ID:          "host-oom-2",
			DisplayName: "Docker Host",
			Hostname:    "docker.local",
			Containers: []models.DockerContainer{
				{
					ID:       "container-2",
					Name:     "normal-exit-app",
					State:    "exited",
					Status:   "Exited (1) 5 minutes ago",
					ExitCode: 1,
				},
			},
		}

		m.CheckDockerHost(host)

		resourceID := DockerContainerResourceID(host.ID, host.Containers[0].ID, "")
		alertID := fmt.Sprintf("docker-container-oom-%s", resourceID)
		if testHasActiveAlert(t, m, alertID) {
			t.Fatal("expected no OOM alert for container with exit code 1")
		}
	})

	for _, tc := range []struct {
		name      string
		oomKilled *bool
	}{
		{name: "explicitly not OOM killed", oomKilled: boolPtr(false)},
		{name: "OOM state unavailable from older agent", oomKilled: nil},
	} {
		t.Run("exit code 137 without authoritative OOM evidence - "+tc.name, func(t *testing.T) {
			m := newTestManager(t)
			host := models.DockerHost{
				ID: "host-sigkill", Containers: []models.DockerContainer{{
					ID: "container-sigkill", Name: "sigkill-app", State: "exited", ExitCode: 137, OOMKilled: tc.oomKilled,
				}},
			}

			m.CheckDockerHost(host)

			resourceID := DockerContainerResourceID(host.ID, host.Containers[0].ID, "")
			if testHasActiveAlert(t, m, fmt.Sprintf("docker-container-oom-%s", resourceID)) {
				t.Fatal("exit code 137 alone must not create an OOM alert")
			}
		})
	}

	t.Run("runtime-confirmed OOM kill - critical alert", func(t *testing.T) {
		m := newTestManager(t)

		host := models.DockerHost{
			ID:          "host-oom-3",
			DisplayName: "Docker Host",
			Hostname:    "docker.local",
			Containers: []models.DockerContainer{
				{
					ID:          "container-3",
					Name:        "oom-killed-app",
					State:       "exited",
					Status:      "Exited (137) 1 minute ago",
					ExitCode:    137,
					OOMKilled:   boolPtr(true),
					MemoryUsage: 512 * 1024 * 1024,
					MemoryLimit: 512 * 1024 * 1024,
				},
			},
		}

		m.CheckDockerHost(host)

		resourceID := DockerContainerResourceID(host.ID, host.Containers[0].ID, "")
		alertID := fmt.Sprintf("docker-container-oom-%s", resourceID)
		alert, exists := testLookupActiveAlert(t, m, alertID)
		if !exists {
			t.Fatal("expected OOM alert for runtime-confirmed OOM kill")
		}
		if alert.Level != AlertLevelCritical {
			t.Fatalf("expected critical OOM alert, got %s", alert.Level)
		}
		if alert.Type != "docker-container-oom-kill" {
			t.Fatalf("expected alert type docker-container-oom-kill, got %s", alert.Type)
		}
		if got := alert.Metadata["canonicalAlertKind"]; got != "health-assessment" {
			t.Fatalf("canonicalAlertKind = %v, want health-assessment", got)
		}
		if got := alert.Metadata["canonicalSpecID"]; got != resourceID+"-oom-kill" {
			t.Fatalf("canonicalSpecID = %v, want %s", got, resourceID+"-oom-kill")
		}
		if got := alert.Metadata["oomKilled"]; got != true {
			t.Fatalf("oomKilled metadata = %v, want true", got)
		}
	})

	t.Run("dead container with runtime-confirmed OOM kill - critical alert", func(t *testing.T) {
		m := newTestManager(t)

		host := models.DockerHost{
			ID:          "host-oom-dead",
			DisplayName: "Docker Host",
			Hostname:    "docker.local",
			Containers: []models.DockerContainer{
				{
					ID:        "container-dead",
					Name:      "dead-oom-app",
					State:     "dead",
					Status:    "Dead",
					ExitCode:  137,
					OOMKilled: boolPtr(true),
				},
			},
		}

		m.CheckDockerHost(host)

		resourceID := DockerContainerResourceID(host.ID, host.Containers[0].ID, "")
		alertID := fmt.Sprintf("docker-container-oom-%s", resourceID)
		alert, exists := testLookupActiveAlert(t, m, alertID)
		if !exists {
			t.Fatal("expected OOM alert for dead container with exit code 137")
		}
		if alert.Level != AlertLevelCritical {
			t.Fatalf("expected critical OOM alert, got %s", alert.Level)
		}
	})

	t.Run("repeated runtime-confirmed OOM state - no new alert", func(t *testing.T) {
		m := newTestManager(t)

		hostID := "host-oom-4"
		containerID := "container-4"

		host := models.DockerHost{
			ID:          hostID,
			DisplayName: "Docker Host",
			Hostname:    "docker.local",
			Containers: []models.DockerContainer{
				{
					ID:        containerID,
					Name:      "oom-killed-app",
					State:     "exited",
					Status:    "Exited (137) 1 minute ago",
					ExitCode:  137,
					OOMKilled: boolPtr(true),
				},
			},
		}

		// First check - should create alert
		m.CheckDockerHost(host)

		resourceID := DockerContainerResourceID(hostID, containerID, "")
		alertID := fmt.Sprintf("docker-container-oom-%s", resourceID)
		alert1, exists := testLookupActiveAlert(t, m, alertID)
		if !exists {
			t.Fatal("expected OOM alert on first check")
		}
		startTime := alert1.StartTime

		// Second check with same exit code - should not create new alert
		m.CheckDockerHost(host)

		alert2, exists := testLookupActiveAlert(t, m, alertID)
		if !exists {
			t.Fatal("expected OOM alert to still exist on second check")
		}
		if alert2.StartTime != startTime {
			t.Fatal("expected alert start time to be preserved (not a new alert)")
		}
	})

	t.Run("container recovers - alert cleared", func(t *testing.T) {
		m := newTestManager(t)

		hostID := "host-oom-5"
		containerID := "container-5"

		// First check with OOM killed container
		hostOOM := models.DockerHost{
			ID:          hostID,
			DisplayName: "Docker Host",
			Hostname:    "docker.local",
			Containers: []models.DockerContainer{
				{
					ID:        containerID,
					Name:      "recovering-app",
					State:     "exited",
					Status:    "Exited (137) 1 minute ago",
					ExitCode:  137,
					OOMKilled: boolPtr(true),
				},
			},
		}

		m.CheckDockerHost(hostOOM)

		resourceID := DockerContainerResourceID(hostID, containerID, "")
		alertID := fmt.Sprintf("docker-container-oom-%s", resourceID)
		if !testHasActiveAlert(t, m, alertID) {
			t.Fatal("expected OOM alert to be raised")
		}

		// Container is restarted and running again
		hostRunning := models.DockerHost{
			ID:          hostID,
			DisplayName: "Docker Host",
			Hostname:    "docker.local",
			Containers: []models.DockerContainer{
				{
					ID:       containerID,
					Name:     "recovering-app",
					State:    "running",
					Status:   "Up 30 seconds",
					ExitCode: 0,
				},
			},
		}

		m.CheckDockerHost(hostRunning)

		if testHasActiveAlert(t, m, alertID) {
			t.Fatal("expected OOM alert to be cleared when container started running")
		}
	})

	t.Run("container exits with different code - alert cleared", func(t *testing.T) {
		m := newTestManager(t)

		hostID := "host-oom-6"
		containerID := "container-6"

		// First check with OOM killed container
		hostOOM := models.DockerHost{
			ID:          hostID,
			DisplayName: "Docker Host",
			Hostname:    "docker.local",
			Containers: []models.DockerContainer{
				{
					ID:        containerID,
					Name:      "multi-exit-app",
					State:     "exited",
					Status:    "Exited (137) 1 minute ago",
					ExitCode:  137,
					OOMKilled: boolPtr(true),
				},
			},
		}

		m.CheckDockerHost(hostOOM)

		resourceID := DockerContainerResourceID(hostID, containerID, "")
		alertID := fmt.Sprintf("docker-container-oom-%s", resourceID)
		if !testHasActiveAlert(t, m, alertID) {
			t.Fatal("expected OOM alert to be raised")
		}

		// Container exits with different exit code (normal error)
		hostNormalExit := models.DockerHost{
			ID:          hostID,
			DisplayName: "Docker Host",
			Hostname:    "docker.local",
			Containers: []models.DockerContainer{
				{
					ID:       containerID,
					Name:     "multi-exit-app",
					State:    "exited",
					Status:   "Exited (1) 30 seconds ago",
					ExitCode: 1,
				},
			},
		}

		m.CheckDockerHost(hostNormalExit)

		if testHasActiveAlert(t, m, alertID) {
			t.Fatal("expected OOM alert to be cleared when container exited with different code")
		}
	})
}

func TestDockerContainerRestartLoopAlert(t *testing.T) {
	t.Run("first check - no alert", func(t *testing.T) {
		m := newTestManager(t)

		host := models.DockerHost{
			ID:          "host-restart-1",
			DisplayName: "Docker Host",
			Hostname:    "docker.local",
			Containers: []models.DockerContainer{
				{
					ID:           "container-1",
					Name:         "first-check-app",
					State:        "running",
					Status:       "Up 10 minutes",
					RestartCount: 5, // Even with high restart count, first check just initializes
				},
			},
		}

		m.CheckDockerHost(host)

		resourceID := DockerContainerResourceID(host.ID, host.Containers[0].ID, "")
		alertID := fmt.Sprintf("docker-container-restart-loop-%s", resourceID)
		if testHasActiveAlert(t, m, alertID) {
			t.Fatal("expected no restart loop alert on first check (just initializes tracking)")
		}

		// Verify tracking was initialized
		m.mu.Lock()
		record, exists := m.dockerRestartTracking[resourceID]
		m.mu.Unlock()
		if !exists {
			t.Fatal("expected tracking record to be initialized")
		}
		if record.lastCount != 5 {
			t.Fatalf("expected lastCount=5, got %d", record.lastCount)
		}
	})

	t.Run("stable restart count - no alert", func(t *testing.T) {
		m := newTestManager(t)

		hostID := "host-restart-2"
		containerID := "container-2"

		host := models.DockerHost{
			ID:          hostID,
			DisplayName: "Docker Host",
			Hostname:    "docker.local",
			Containers: []models.DockerContainer{
				{
					ID:           containerID,
					Name:         "stable-app",
					State:        "running",
					Status:       "Up 10 minutes",
					RestartCount: 2,
				},
			},
		}

		// First check - initializes tracking
		m.CheckDockerHost(host)

		// Second check - same restart count
		m.CheckDockerHost(host)

		// Third check - still same restart count
		m.CheckDockerHost(host)

		resourceID := DockerContainerResourceID(hostID, containerID, "")
		alertID := fmt.Sprintf("docker-container-restart-loop-%s", resourceID)
		if testHasActiveAlert(t, m, alertID) {
			t.Fatal("expected no restart loop alert for stable container")
		}
	})

	t.Run("restarts under threshold - no alert", func(t *testing.T) {
		m := newTestManager(t)
		// Configure threshold to 3 (default)
		m.config.DockerDefaults.RestartCount = 3
		m.config.DockerDefaults.RestartWindow = 300

		hostID := "host-restart-3"
		containerID := "container-3"

		// First check - initializes with RestartCount=0
		host := models.DockerHost{
			ID:          hostID,
			DisplayName: "Docker Host",
			Hostname:    "docker.local",
			Containers: []models.DockerContainer{
				{
					ID:           containerID,
					Name:         "under-threshold-app",
					State:        "running",
					Status:       "Up 10 minutes",
					RestartCount: 0,
				},
			},
		}
		m.CheckDockerHost(host)

		// Container restarts twice (under threshold of 3)
		host.Containers[0].RestartCount = 2
		m.CheckDockerHost(host)

		// One more restart (now at 3, threshold is >3 so still no alert)
		host.Containers[0].RestartCount = 3
		m.CheckDockerHost(host)

		resourceID := DockerContainerResourceID(hostID, containerID, "")
		alertID := fmt.Sprintf("docker-container-restart-loop-%s", resourceID)
		if testHasActiveAlert(t, m, alertID) {
			t.Fatal("expected no restart loop alert when restarts <= threshold")
		}

		// Verify we tracked 3 restarts
		m.mu.Lock()
		record := m.dockerRestartTracking[resourceID]
		recentCount := 0
		for _, increase := range record.increases {
			recentCount += increase.count
		}
		m.mu.Unlock()
		if recentCount != 3 {
			t.Fatalf("expected 3 tracked restarts, got %d", recentCount)
		}
	})

	t.Run("hits restart loop threshold - alert raised", func(t *testing.T) {
		m := newTestManager(t)
		// Configure threshold to 3 (alert when >3)
		m.config.DockerDefaults.RestartCount = 3
		m.config.DockerDefaults.RestartWindow = 300

		hostID := "host-restart-4"
		containerID := "container-4"

		// First check - initializes with RestartCount=0
		host := models.DockerHost{
			ID:          hostID,
			DisplayName: "Docker Host",
			Hostname:    "docker.local",
			Containers: []models.DockerContainer{
				{
					ID:           containerID,
					Name:         "restart-loop-app",
					State:        "running",
					Status:       "Up 1 minute",
					RestartCount: 0,
				},
			},
		}
		m.CheckDockerHost(host)

		// Container restarts 4 times (exceeds threshold of 3)
		host.Containers[0].RestartCount = 4
		m.CheckDockerHost(host)

		resourceID := DockerContainerResourceID(hostID, containerID, "")
		alertID := fmt.Sprintf("docker-container-restart-loop-%s", resourceID)
		alert, exists := testLookupActiveAlert(t, m, alertID)
		if !exists {
			t.Fatal("expected restart loop alert when restarts > threshold")
		}
		if alert.Level != AlertLevelCritical {
			t.Fatalf("expected critical alert, got %s", alert.Level)
		}
		if alert.Type != "docker-container-restart-loop" {
			t.Fatalf("expected alert type docker-container-restart-loop, got %s", alert.Type)
		}

		// Verify metadata
		if alert.Metadata["restartCount"] != 4 {
			t.Fatalf("expected restartCount=4 in metadata, got %v", alert.Metadata["restartCount"])
		}
		if alert.Metadata["recentRestarts"] != 4 {
			t.Fatalf("expected recentRestarts=4 in metadata, got %v", alert.Metadata["recentRestarts"])
		}
		if got := alert.Metadata["canonicalAlertKind"]; got != "severity-threshold" {
			t.Fatalf("canonicalAlertKind = %v, want severity-threshold", got)
		}
		if got := alert.Metadata["canonicalSpecID"]; got != resourceID+"-restart-loop" {
			t.Fatalf("canonicalSpecID = %v, want %s", got, resourceID+"-restart-loop")
		}
	})

	t.Run("restart loop recovery - alert cleared", func(t *testing.T) {
		m := newTestManager(t)
		// Configure short window for testing
		m.config.DockerDefaults.RestartCount = 3
		m.config.DockerDefaults.RestartWindow = 1 // 1 second window for testing

		hostID := "host-restart-5"
		containerID := "container-5"
		resourceID := DockerContainerResourceID(hostID, containerID, "")

		// Manually set up a restart loop state
		m.mu.Lock()
		now := time.Now()
		m.dockerRestartTracking[resourceID] = &dockerRestartRecord{
			count:       5,
			lastCount:   5,
			increases:   []dockerRestartIncrease{{at: now, count: 4}}, // 4 recent restarts
			lastChecked: now,
		}
		m.mu.Unlock()

		// Create initial alert
		host := models.DockerHost{
			ID:          hostID,
			DisplayName: "Docker Host",
			Hostname:    "docker.local",
			Containers: []models.DockerContainer{
				{
					ID:           containerID,
					Name:         "recovering-app",
					State:        "running",
					Status:       "Up 1 minute",
					RestartCount: 5,
				},
			},
		}
		m.CheckDockerHost(host)

		alertID := fmt.Sprintf("docker-container-restart-loop-%s", resourceID)
		if !testHasActiveAlert(t, m, alertID) {
			t.Fatal("expected restart loop alert to be raised initially")
		}

		// Simulate time passing by shifting tracked restarts outside the configured window.
		m.mu.Lock()
		if rec, ok := m.dockerRestartTracking[resourceID]; ok {
			past := time.Now().Add(-2 * time.Second)
			for i := range rec.increases {
				rec.increases[i].at = past
			}
			rec.lastChecked = past
		}
		m.mu.Unlock()

		// Check again with same restart count - old restarts should be cleaned up
		m.CheckDockerHost(host)

		if testHasActiveAlert(t, m, alertID) {
			t.Fatal("expected restart loop alert to be cleared after window passes")
		}
	})

	t.Run("incremental restarts trigger alert", func(t *testing.T) {
		m := newTestManager(t)
		m.config.DockerDefaults.RestartCount = 2
		m.config.DockerDefaults.RestartWindow = 300

		hostID := "host-restart-6"
		containerID := "container-6"

		host := models.DockerHost{
			ID:          hostID,
			DisplayName: "Docker Host",
			Hostname:    "docker.local",
			Containers: []models.DockerContainer{
				{
					ID:           containerID,
					Name:         "incremental-restart-app",
					State:        "running",
					Status:       "Up 1 minute",
					RestartCount: 0,
				},
			},
		}

		// First check - initializes
		m.CheckDockerHost(host)

		resourceID := DockerContainerResourceID(hostID, containerID, "")
		alertID := fmt.Sprintf("docker-container-restart-loop-%s", resourceID)

		// Restart 1
		host.Containers[0].RestartCount = 1
		m.CheckDockerHost(host)
		if testHasActiveAlert(t, m, alertID) {
			t.Fatal("expected no alert after 1 restart")
		}

		// Restart 2
		host.Containers[0].RestartCount = 2
		m.CheckDockerHost(host)
		if testHasActiveAlert(t, m, alertID) {
			t.Fatal("expected no alert after 2 restarts (threshold is >2)")
		}

		// Restart 3 - exceeds threshold
		host.Containers[0].RestartCount = 3
		m.CheckDockerHost(host)
		if !testHasActiveAlert(t, m, alertID) {
			t.Fatal("expected alert after 3 restarts (>2 threshold)")
		}
	})

	t.Run("reported restart jump does not size the tracking record", func(t *testing.T) {
		m := newTestManager(t)
		m.config.DockerDefaults.RestartCount = 3
		m.config.DockerDefaults.RestartWindow = 300

		hostID := "host-restart-jump"
		containerID := "container-jump"

		host := models.DockerHost{
			ID:          hostID,
			DisplayName: "Docker Host",
			Hostname:    "docker.local",
			Containers: []models.DockerContainer{
				{
					ID:           containerID,
					Name:         "jump-app",
					State:        "running",
					Status:       "Up 1 minute",
					RestartCount: 0,
				},
			},
		}
		m.CheckDockerHost(host)

		// The count comes straight from the agent report.
		host.Containers[0].RestartCount = math.MaxInt - 1
		m.CheckDockerHost(host)
		host.Containers[0].RestartCount = math.MaxInt
		m.CheckDockerHost(host)

		resourceID := DockerContainerResourceID(hostID, containerID, "")
		m.mu.Lock()
		record := m.dockerRestartTracking[resourceID]
		tracked, lastCount := len(record.increases), record.lastCount
		m.mu.Unlock()
		if tracked != 2 {
			t.Fatalf("expected one tracked increase per report, got %d", tracked)
		}
		if lastCount != math.MaxInt {
			t.Fatalf("expected lastCount to follow the report, got %d", lastCount)
		}

		alertID := fmt.Sprintf("docker-container-restart-loop-%s", resourceID)
		alert, exists := testLookupActiveAlert(t, m, alertID)
		if !exists {
			t.Fatal("expected restart loop alert when restarts > threshold")
		}
		if alert.Metadata["recentRestarts"] != math.MaxInt {
			t.Fatalf("expected recentRestarts to add up the reported increases, got %v", alert.Metadata["recentRestarts"])
		}
	})

	t.Run("negative restart count reads as zero", func(t *testing.T) {
		m := newTestManager(t)
		m.config.DockerDefaults.RestartCount = 3
		m.config.DockerDefaults.RestartWindow = 300

		hostID := "host-restart-negative"
		containerID := "container-negative"

		host := models.DockerHost{
			ID:          hostID,
			DisplayName: "Docker Host",
			Hostname:    "docker.local",
			Containers: []models.DockerContainer{
				{
					ID:           containerID,
					Name:         "negative-app",
					State:        "running",
					Status:       "Up 1 minute",
					RestartCount: math.MinInt,
				},
			},
		}
		m.CheckDockerHost(host)

		// Counted from the stored floor, the difference to the first report
		// would not fit an int.
		host.Containers[0].RestartCount = 2
		m.CheckDockerHost(host)

		resourceID := DockerContainerResourceID(hostID, containerID, "")
		m.mu.Lock()
		record := m.dockerRestartTracking[resourceID]
		increases := append([]dockerRestartIncrease(nil), record.increases...)
		m.mu.Unlock()
		if len(increases) != 1 || increases[0].count != 2 {
			t.Fatalf("expected one increase of 2, got %+v", increases)
		}

		alertID := fmt.Sprintf("docker-container-restart-loop-%s", resourceID)
		if testHasActiveAlert(t, m, alertID) {
			t.Fatal("expected no restart loop alert when restarts <= threshold")
		}
	})

	t.Run("alert preserves start time on updates", func(t *testing.T) {
		m := newTestManager(t)
		m.config.DockerDefaults.RestartCount = 2
		m.config.DockerDefaults.RestartWindow = 300

		hostID := "host-restart-7"
		containerID := "container-7"

		host := models.DockerHost{
			ID:          hostID,
			DisplayName: "Docker Host",
			Hostname:    "docker.local",
			Containers: []models.DockerContainer{
				{
					ID:           containerID,
					Name:         "preserve-time-app",
					State:        "running",
					Status:       "Up 1 minute",
					RestartCount: 0,
				},
			},
		}

		// Initialize and trigger alert
		m.CheckDockerHost(host)
		host.Containers[0].RestartCount = 5
		m.CheckDockerHost(host)

		resourceID := DockerContainerResourceID(hostID, containerID, "")
		alertID := fmt.Sprintf("docker-container-restart-loop-%s", resourceID)
		alert1, exists := testLookupActiveAlert(t, m, alertID)
		if !exists {
			t.Fatal("expected alert to be raised")
		}
		startTime1 := alert1.StartTime

		// More restarts - alert should update but preserve start time
		time.Sleep(10 * time.Millisecond)
		host.Containers[0].RestartCount = 7
		m.CheckDockerHost(host)

		alert2, exists := testLookupActiveAlert(t, m, alertID)
		if !exists {
			t.Fatal("expected alert to still exist")
		}
		if !alert2.StartTime.Equal(startTime1) {
			t.Fatalf("expected start time to be preserved, got %v vs %v", alert2.StartTime, startTime1)
		}
	})
}

func TestApplyThresholdOverride(t *testing.T) {
	t.Parallel()
	t.Run("empty override returns base unchanged", func(t *testing.T) {
		m := newTestManager(t)
		base := ThresholdConfig{
			CPU:    &HysteresisThreshold{Trigger: 80, Clear: 75},
			Memory: &HysteresisThreshold{Trigger: 90, Clear: 85},
		}
		override := ThresholdConfig{}
		result := m.applyThresholdOverride(base, override)

		if result.CPU == nil || result.CPU.Trigger != 80 || result.CPU.Clear != 75 {
			t.Errorf("expected CPU to match base, got %+v", result.CPU)
		}
		if result.Memory == nil || result.Memory.Trigger != 90 || result.Memory.Clear != 85 {
			t.Errorf("expected Memory to match base, got %+v", result.Memory)
		}
		if result.Disabled {
			t.Error("expected Disabled to remain false")
		}
	})

	t.Run("Disabled flag override", func(t *testing.T) {
		m := newTestManager(t)
		base := ThresholdConfig{Disabled: false}
		override := ThresholdConfig{Disabled: true}
		result := m.applyThresholdOverride(base, override)

		if !result.Disabled {
			t.Error("expected Disabled to be true after override")
		}
	})

	t.Run("DisableConnectivity override", func(t *testing.T) {
		m := newTestManager(t)
		base := ThresholdConfig{DisableConnectivity: false}
		override := ThresholdConfig{DisableConnectivity: true}
		result := m.applyThresholdOverride(base, override)

		if !result.DisableConnectivity {
			t.Error("expected DisableConnectivity to be true after override")
		}
	})

	t.Run("CPU threshold override", func(t *testing.T) {
		m := newTestManager(t)
		base := ThresholdConfig{
			CPU: &HysteresisThreshold{Trigger: 80, Clear: 75},
		}
		override := ThresholdConfig{
			CPU: &HysteresisThreshold{Trigger: 95, Clear: 90},
		}
		result := m.applyThresholdOverride(base, override)

		if result.CPU == nil {
			t.Fatal("expected CPU to be set")
		}
		if result.CPU.Trigger != 95 || result.CPU.Clear != 90 {
			t.Errorf("expected CPU override values, got Trigger=%v Clear=%v", result.CPU.Trigger, result.CPU.Clear)
		}
	})

	t.Run("multiple metrics override", func(t *testing.T) {
		m := newTestManager(t)
		base := ThresholdConfig{
			CPU:    &HysteresisThreshold{Trigger: 80, Clear: 75},
			Memory: &HysteresisThreshold{Trigger: 80, Clear: 75},
			Disk:   &HysteresisThreshold{Trigger: 80, Clear: 75},
		}
		override := ThresholdConfig{
			CPU:        &HysteresisThreshold{Trigger: 90, Clear: 85},
			Memory:     &HysteresisThreshold{Trigger: 95, Clear: 90},
			NetworkIn:  &HysteresisThreshold{Trigger: 100, Clear: 95},
			NetworkOut: &HysteresisThreshold{Trigger: 200, Clear: 190},
		}
		result := m.applyThresholdOverride(base, override)

		if result.CPU.Trigger != 90 {
			t.Errorf("expected CPU override, got %v", result.CPU.Trigger)
		}
		if result.Memory.Trigger != 95 {
			t.Errorf("expected Memory override, got %v", result.Memory.Trigger)
		}
		// Disk should remain unchanged (not in override)
		if result.Disk.Trigger != 80 {
			t.Errorf("expected Disk unchanged, got %v", result.Disk.Trigger)
		}
		if result.NetworkIn == nil || result.NetworkIn.Trigger != 100 {
			t.Errorf("expected NetworkIn to be added, got %+v", result.NetworkIn)
		}
		if result.NetworkOut == nil || result.NetworkOut.Trigger != 200 {
			t.Errorf("expected NetworkOut to be added, got %+v", result.NetworkOut)
		}
	})

	t.Run("Note override", func(t *testing.T) {
		m := newTestManager(t)
		base := ThresholdConfig{}
		note := "test note"
		override := ThresholdConfig{Note: &note}
		result := m.applyThresholdOverride(base, override)

		if result.Note == nil || *result.Note != "test note" {
			t.Errorf("expected Note to be set, got %v", result.Note)
		}
	})

	t.Run("Note cleared when empty string", func(t *testing.T) {
		m := newTestManager(t)
		existingNote := "existing note"
		base := ThresholdConfig{Note: &existingNote}
		emptyNote := ""
		override := ThresholdConfig{Note: &emptyNote}
		result := m.applyThresholdOverride(base, override)

		if result.Note != nil {
			t.Errorf("expected Note to be nil when empty string override, got %v", *result.Note)
		}
	})

	t.Run("Note trimmed of whitespace", func(t *testing.T) {
		m := newTestManager(t)
		base := ThresholdConfig{}
		note := "  trimmed note  "
		override := ThresholdConfig{Note: &note}
		result := m.applyThresholdOverride(base, override)

		if result.Note == nil || *result.Note != "trimmed note" {
			t.Errorf("expected Note to be trimmed, got %v", result.Note)
		}
	})

	t.Run("whitespace-only Note becomes nil", func(t *testing.T) {
		m := newTestManager(t)
		existingNote := "existing"
		base := ThresholdConfig{Note: &existingNote}
		whitespaceNote := "   "
		override := ThresholdConfig{Note: &whitespaceNote}
		result := m.applyThresholdOverride(base, override)

		if result.Note != nil {
			t.Errorf("expected whitespace-only Note to become nil, got %v", *result.Note)
		}
	})

	t.Run("Temperature and Usage override", func(t *testing.T) {
		m := newTestManager(t)
		base := ThresholdConfig{}
		override := ThresholdConfig{
			Temperature: &HysteresisThreshold{Trigger: 85, Clear: 80},
			Usage:       &HysteresisThreshold{Trigger: 90, Clear: 85},
		}
		result := m.applyThresholdOverride(base, override)

		if result.Temperature == nil || result.Temperature.Trigger != 85 {
			t.Errorf("expected Temperature override, got %+v", result.Temperature)
		}
		if result.Usage == nil || result.Usage.Trigger != 90 {
			t.Errorf("expected Usage override, got %+v", result.Usage)
		}
	})

	t.Run("ensureHysteresisThreshold fills missing Clear", func(t *testing.T) {
		m := newTestManager(t)
		base := ThresholdConfig{}
		override := ThresholdConfig{
			CPU: &HysteresisThreshold{Trigger: 80, Clear: 0}, // Clear not set
		}
		result := m.applyThresholdOverride(base, override)

		if result.CPU == nil {
			t.Fatal("expected CPU to be set")
		}
		// ensureHysteresisThreshold sets Clear to Trigger - 5 when Clear <= 0
		if result.CPU.Clear != 75 {
			t.Errorf("expected Clear to be 75 (80-5 default), got %v", result.CPU.Clear)
		}
	})
}

func TestSuppressGuestAlerts(t *testing.T) {
	t.Parallel()
	t.Run("no alerts for guest returns false", func(t *testing.T) {
		m := newTestManager(t)

		result := m.suppressGuestAlerts("vm100")
		if result {
			t.Error("expected false when no alerts exist for guest")
		}
	})

	t.Run("active alert with exact ResourceID match clears and returns true", func(t *testing.T) {
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts["vm100-cpu"] = &Alert{
			ID:         "vm100-cpu",
			ResourceID: "vm100",
			Type:       "cpu",
		}
		m.mu.Unlock()

		result := m.suppressGuestAlerts("vm100")
		if !result {
			t.Error("expected true when active alert was cleared")
		}

		m.mu.RLock()
		if testHasActiveAlert(t, m, "vm100-cpu") {
			t.Error("expected alert to be cleared from activeAlerts")
		}
		m.mu.RUnlock()
	})

	t.Run("active alert with prefix match clears", func(t *testing.T) {
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts["vm100/disk1-disk"] = &Alert{
			ID:         "vm100/disk1-disk",
			ResourceID: "vm100/disk1",
			Type:       "disk",
		}
		m.mu.Unlock()

		result := m.suppressGuestAlerts("vm100")
		if !result {
			t.Error("expected true when active alert was cleared")
		}

		m.mu.RLock()
		if testHasActiveAlert(t, m, "vm100/disk1-disk") {
			t.Error("expected alert with prefix match to be cleared")
		}
		m.mu.RUnlock()
	})

	t.Run("clears from all auxiliary maps", func(t *testing.T) {
		m := newTestManager(t)

		now := time.Now()
		m.mu.Lock()
		m.activeAlerts["vm100-cpu"] = &Alert{
			ID:         "vm100-cpu",
			ResourceID: "vm100",
			Type:       "cpu",
		}
		m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: "vm100", Key: canonicalMetricSpecID("vm100", "memory"), Matched: true, Severity: reducer.SeverityWarning, ObservedAt: now}, reducer.DiscreteRule{Confirmations: 3})
		m.recentAlerts["vm100-disk"] = &Alert{ID: "vm100-disk", ResourceID: "vm100"}
		m.suppressedUntil["vm100-network"] = now.Add(time.Hour)
		m.alertRateLimit["vm100-io"] = []time.Time{now}
		m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: "vm100", Key: canonicalPoweredStateSpecID("vm100"), Matched: true, Severity: reducer.SeverityWarning, ObservedAt: now}, reducer.DiscreteRule{Confirmations: 3})
		m.mu.Unlock()

		result := m.suppressGuestAlerts("vm100")
		if !result {
			t.Error("expected true when active alert was cleared")
		}

		m.mu.RLock()
		defer m.mu.RUnlock()

		if testHasActiveAlert(t, m, "vm100-cpu") {
			t.Error("expected activeAlerts to be cleared")
		}
		if testCoreIsPending(m, "vm100", canonicalMetricSpecID("vm100", "memory")) {
			t.Error("expected pendingAlerts to be cleared")
		}
		if _, exists := m.recentAlerts["vm100-disk"]; exists {
			t.Error("expected recentAlerts to be cleared")
		}
		if _, exists := m.suppressedUntil["vm100-network"]; exists {
			t.Error("expected suppressedUntil to be cleared")
		}
		if _, exists := m.alertRateLimit["vm100-io"]; exists {
			t.Error("expected alertRateLimit to be cleared")
		}
		if testCoreHasIncident(m, "vm100", canonicalPoweredStateSpecID("vm100")) {
			t.Error("expected offlineConfirmations to be cleared")
		}
	})

	t.Run("multiple alerts cleared", func(t *testing.T) {
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts["vm100-cpu"] = &Alert{
			ID:         "vm100-cpu",
			ResourceID: "vm100",
			Type:       "cpu",
		}
		m.activeAlerts["vm100-memory"] = &Alert{
			ID:         "vm100-memory",
			ResourceID: "vm100",
			Type:       "memory",
		}
		m.activeAlerts["vm100/disk0-disk"] = &Alert{
			ID:         "vm100/disk0-disk",
			ResourceID: "vm100/disk0",
			Type:       "disk",
		}
		// Also add an alert for a different guest that should NOT be cleared
		m.activeAlerts["vm200-cpu"] = &Alert{
			ID:         "vm200-cpu",
			ResourceID: "vm200",
			Type:       "cpu",
		}
		m.mu.Unlock()

		result := m.suppressGuestAlerts("vm100")
		if !result {
			t.Error("expected true when alerts were cleared")
		}

		m.mu.RLock()
		defer m.mu.RUnlock()

		if testHasActiveAlert(t, m, "vm100-cpu") {
			t.Error("expected vm100-cpu to be cleared")
		}
		if testHasActiveAlert(t, m, "vm100-memory") {
			t.Error("expected vm100-memory to be cleared")
		}
		if testHasActiveAlert(t, m, "vm100/disk0-disk") {
			t.Error("expected vm100/disk0-disk to be cleared")
		}
		if !testHasActiveAlert(t, m, "vm200-cpu") {
			t.Error("expected vm200-cpu to NOT be cleared")
		}
	})

	t.Run("clears auxiliary maps even without active alerts", func(t *testing.T) {
		m := newTestManager(t)

		now := time.Now()
		m.mu.Lock()
		// No active alerts, but has entries in auxiliary maps
		m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: "vm100", Key: canonicalMetricSpecID("vm100", "memory"), Matched: true, Severity: reducer.SeverityWarning, ObservedAt: now}, reducer.DiscreteRule{Confirmations: 3})
		m.recentAlerts["vm100-disk"] = &Alert{ID: "vm100-disk", ResourceID: "vm100"}
		m.suppressedUntil["vm100-network"] = now.Add(time.Hour)
		m.alertRateLimit["vm100-io"] = []time.Time{now}
		m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: "vm100", Key: canonicalPoweredStateSpecID("vm100"), Matched: true, Severity: reducer.SeverityWarning, ObservedAt: now}, reducer.DiscreteRule{Confirmations: 3})
		m.mu.Unlock()

		result := m.suppressGuestAlerts("vm100")
		// Returns false because no active alerts were cleared
		if result {
			t.Error("expected false when no active alerts were cleared")
		}

		m.mu.RLock()
		defer m.mu.RUnlock()

		// But auxiliary maps should still be cleared
		if testCoreIsPending(m, "vm100", canonicalMetricSpecID("vm100", "memory")) {
			t.Error("expected pendingAlerts to be cleared")
		}
		if _, exists := m.recentAlerts["vm100-disk"]; exists {
			t.Error("expected recentAlerts to be cleared")
		}
		if _, exists := m.suppressedUntil["vm100-network"]; exists {
			t.Error("expected suppressedUntil to be cleared")
		}
		if _, exists := m.alertRateLimit["vm100-io"]; exists {
			t.Error("expected alertRateLimit to be cleared")
		}
		if testCoreHasIncident(m, "vm100", canonicalPoweredStateSpecID("vm100")) {
			t.Error("expected offlineConfirmations to be cleared")
		}
	})
}

func TestGuestHasMonitorOnlyAlerts(t *testing.T) {
	t.Parallel()
	t.Run("no alerts returns false", func(t *testing.T) {
		m := newTestManager(t)

		result := m.guestHasMonitorOnlyAlerts("vm100")
		if result {
			t.Error("expected false when no alerts exist")
		}
	})

	t.Run("has non-monitor-only alert returns false", func(t *testing.T) {
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts["vm100-cpu"] = &Alert{
			ID:         "vm100-cpu",
			ResourceID: "vm100",
			Type:       "cpu",
			Metadata:   nil, // No metadata means not monitor-only
		}
		m.mu.Unlock()

		result := m.guestHasMonitorOnlyAlerts("vm100")
		if result {
			t.Error("expected false when alert is not monitor-only")
		}
	})

	t.Run("has monitor-only alert with bool metadata returns true", func(t *testing.T) {
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts["vm100-cpu"] = &Alert{
			ID:         "vm100-cpu",
			ResourceID: "vm100",
			Type:       "cpu",
			Metadata: map[string]interface{}{
				"monitorOnly": true,
			},
		}
		m.mu.Unlock()

		result := m.guestHasMonitorOnlyAlerts("vm100")
		if !result {
			t.Error("expected true when monitor-only alert exists")
		}
	})

	t.Run("has monitor-only alert with string metadata returns true", func(t *testing.T) {
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts["vm100-cpu"] = &Alert{
			ID:         "vm100-cpu",
			ResourceID: "vm100",
			Type:       "cpu",
			Metadata: map[string]interface{}{
				"monitorOnly": "true",
			},
		}
		m.mu.Unlock()

		result := m.guestHasMonitorOnlyAlerts("vm100")
		if !result {
			t.Error("expected true when monitor-only alert exists (string metadata)")
		}
	})

	t.Run("alert for different guest not matched", func(t *testing.T) {
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts["vm200-cpu"] = &Alert{
			ID:         "vm200-cpu",
			ResourceID: "vm200",
			Type:       "cpu",
			Metadata: map[string]interface{}{
				"monitorOnly": true,
			},
		}
		m.mu.Unlock()

		result := m.guestHasMonitorOnlyAlerts("vm100")
		if result {
			t.Error("expected false when monitor-only alert is for different guest")
		}
	})

	t.Run("monitorOnly false returns false", func(t *testing.T) {
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts["vm100-cpu"] = &Alert{
			ID:         "vm100-cpu",
			ResourceID: "vm100",
			Type:       "cpu",
			Metadata: map[string]interface{}{
				"monitorOnly": false,
			},
		}
		m.mu.Unlock()

		result := m.guestHasMonitorOnlyAlerts("vm100")
		if result {
			t.Error("expected false when monitorOnly is explicitly false")
		}
	})
}

func TestCheckNode(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("returns early when alerts disabled", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Enabled = false
		m.mu.Unlock()

		node := models.Node{
			ID:     "node1",
			Name:   "Node 1",
			CPU:    0.95, // Would trigger alert if enabled
			Status: "online",
		}

		m.CheckNode(node)

		m.mu.RLock()
		alertCount := len(m.activeAlerts)
		m.mu.RUnlock()

		if alertCount != 0 {
			t.Errorf("expected no alerts when disabled, got %d", alertCount)
		}
	})

	t.Run("DisableAllNodes clears existing alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Pre-create alerts that should be cleared
		m.mu.Lock()
		m.activeAlerts["node1-cpu"] = &Alert{ID: "node1-cpu", ResourceID: "node1", Type: "cpu"}
		m.activeAlerts["node1-memory"] = &Alert{ID: "node1-memory", ResourceID: "node1", Type: "memory"}
		m.activeAlerts["node1-disk"] = &Alert{ID: "node1-disk", ResourceID: "node1", Type: "disk"}
		m.activeAlerts["node1-temperature"] = &Alert{ID: "node1-temperature", ResourceID: "node1", Type: "temperature"}
		m.activeAlerts["node-offline-node1"] = &Alert{ID: "node-offline-node1", ResourceID: "node1", Type: "connectivity"}
		m.config.DisableAllNodes = true
		m.mu.Unlock()

		node := models.Node{ID: "node1", Name: "Node 1", Status: "online"}
		m.CheckNode(node)

		m.mu.RLock()
		_, cpuExists := testLookupActiveAlert(t, m, "node1-cpu")
		_, memExists := testLookupActiveAlert(t, m, "node1-memory")
		_, diskExists := testLookupActiveAlert(t, m, "node1-disk")
		_, tempExists := testLookupActiveAlert(t, m, "node1-temperature")
		_, offlineExists := testLookupActiveAlert(t, m, "node-offline-node1")
		countExists := testCoreHasIncident(m, "node1", canonicalConnectivitySpecID("node1"))
		m.mu.RUnlock()

		if cpuExists {
			t.Error("expected cpu alert to be cleared")
		}
		if memExists {
			t.Error("expected memory alert to be cleared")
		}
		if diskExists {
			t.Error("expected disk alert to be cleared")
		}
		if tempExists {
			t.Error("expected temperature alert to be cleared")
		}
		if offlineExists {
			t.Error("expected offline alert to be cleared")
		}
		if countExists {
			t.Error("expected offline count to be cleared")
		}
	})

	t.Run("DisableNodesOffline clears tracking and offline alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Pre-create offline alert and tracking
		m.mu.Lock()
		m.activeAlerts["node-offline-node1"] = &Alert{ID: "node-offline-node1", ResourceID: "node1", Type: "connectivity"}
		m.config.DisableAllNodesOffline = true
		m.mu.Unlock()

		node := models.Node{ID: "node1", Name: "Node 1", Status: "offline"}
		m.CheckNode(node)

		m.mu.RLock()
		_, alertExists := testLookupActiveAlert(t, m, "node-offline-node1")
		countExists := testCoreHasIncident(m, "node1", canonicalConnectivitySpecID("node1"))
		m.mu.RUnlock()

		if alertExists {
			t.Error("expected offline alert to be cleared")
		}
		if countExists {
			t.Error("expected offline count to be cleared")
		}
	})

	t.Run("offline node triggers offline check", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Pre-set count to trigger alert on this call
		m.mu.Lock()
		m.mu.Unlock()

		node := models.Node{
			ID:       "node1",
			Name:     "Node 1",
			Instance: "pve1",
			Status:   "offline",
		}
		// Confirmation runs live in the reducer core: drive the
		// preceding observations for real instead of seeding maps.
		m.CheckNode(node)
		m.CheckNode(node)
		m.CheckNode(node)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "node-offline-node1")
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected offline alert to be created")
		}
		if alert.Type != "connectivity" {
			t.Errorf("expected type connectivity, got %s", alert.Type)
		}
	})

	t.Run("node with connection error triggers offline check", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.mu.Unlock()

		node := models.Node{
			ID:               "node1",
			Name:             "Node 1",
			Instance:         "pve1",
			Status:           "online",
			ConnectionHealth: "error",
		}
		// Confirmation runs live in the reducer core: drive the
		// preceding observations for real instead of seeding maps.
		m.CheckNode(node)
		m.CheckNode(node)
		m.CheckNode(node)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "node-offline-node1")
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected offline alert for connection error")
		}
	})

	t.Run("node with connection failed triggers offline check", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.mu.Unlock()

		node := models.Node{
			ID:               "node1",
			Name:             "Node 1",
			Instance:         "pve1",
			Status:           "online",
			ConnectionHealth: "failed",
		}
		// Confirmation runs live in the reducer core: drive the
		// preceding observations for real instead of seeding maps.
		m.CheckNode(node)
		m.CheckNode(node)
		m.CheckNode(node)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "node-offline-node1")
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected offline alert for connection failed")
		}
	})

	t.Run("online node clears offline alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Pre-create offline alert
		m.mu.Lock()
		m.activeAlerts["node-offline-node1"] = &Alert{
			ID:         "node-offline-node1",
			ResourceID: "node1",
			Type:       "connectivity",
		}
		m.mu.Unlock()

		node := models.Node{
			ID:               "node1",
			Name:             "Node 1",
			Instance:         "pve1",
			Status:           "online",
			ConnectionHealth: "connected",
		}
		m.CheckNode(node)
		m.mu.RLock()
		_, alertExistsAfterFirst := testLookupActiveAlert(t, m, "node-offline-node1")
		recoveryCountAfterFirst := testCoreRecoveryCount(m, "node1", canonicalConnectivitySpecID("node1"))
		m.mu.RUnlock()
		if !alertExistsAfterFirst {
			t.Fatal("expected offline alert to remain active until recovery confirmations are satisfied")
		}
		if recoveryCountAfterFirst != 1 {
			t.Fatalf("expected first recovery confirmation to be tracked, got %d", recoveryCountAfterFirst)
		}

		m.CheckNode(node)
		m.mu.RLock()
		_, alertExistsAfterSecond := testLookupActiveAlert(t, m, "node-offline-node1")
		recoveryCountAfterSecond := testCoreRecoveryCount(m, "node1", canonicalConnectivitySpecID("node1"))
		m.mu.RUnlock()
		if !alertExistsAfterSecond {
			t.Fatal("expected offline alert to remain active after second recovery confirmation")
		}
		if recoveryCountAfterSecond != 2 {
			t.Fatalf("expected second recovery confirmation to be tracked, got %d", recoveryCountAfterSecond)
		}

		m.CheckNode(node)

		m.mu.RLock()
		_, alertExists := testLookupActiveAlert(t, m, "node-offline-node1")
		countExists := testCoreHasIncident(m, "node1", canonicalConnectivitySpecID("node1"))
		recoveryExists := testCoreRecoveryCount(m, "node1", canonicalConnectivitySpecID("node1")) != 0
		m.mu.RUnlock()

		if alertExists {
			t.Error("expected offline alert to be cleared")
		}
		if countExists {
			t.Error("expected offline count to be cleared")
		}
		if recoveryExists {
			t.Error("expected offline recovery confirmations to be cleared")
		}
	})

	t.Run("online node triggers metric checks", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Set thresholds that will trigger and disable time threshold
		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.NodeDefaults = ThresholdConfig{
			CPU: &HysteresisThreshold{Trigger: 80.0, Clear: 70.0},
		}
		m.mu.Unlock()

		node := models.Node{
			ID:       "node1",
			Name:     "Node 1",
			Instance: "pve1",
			Status:   "online",
			CPU:      0.95, // 95% - above trigger
		}
		m.CheckNode(node)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, canonicalMetricStateID("node1", "cpu"))
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected cpu alert to be created")
		}
		if alert.Type != "cpu" {
			t.Errorf("expected type cpu, got %s", alert.Type)
		}
	})

	t.Run("offline node skips metric checks", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.config.NodeDefaults = ThresholdConfig{
			CPU: &HysteresisThreshold{Trigger: 80.0, Clear: 70.0},
		}
		m.mu.Unlock()

		node := models.Node{
			ID:     "node1",
			Name:   "Node 1",
			Status: "offline",
			CPU:    0.95, // Would trigger if checked
		}
		m.CheckNode(node)

		m.mu.RLock()
		_, cpuExists := testLookupActiveAlert(t, m, canonicalMetricStateID("node1", "cpu"))
		m.mu.RUnlock()

		if cpuExists {
			t.Error("expected no cpu alert for offline node")
		}
	})

	t.Run("applies override thresholds", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.config.NodeDefaults = ThresholdConfig{
			CPU: &HysteresisThreshold{Trigger: 80.0, Clear: 70.0},
		}
		m.config.Overrides = map[string]ThresholdConfig{
			"node1": {
				CPU: &HysteresisThreshold{Trigger: 99.0, Clear: 90.0}, // Higher threshold
			},
		}
		m.mu.Unlock()

		node := models.Node{
			ID:       "node1",
			Name:     "Node 1",
			Instance: "pve1",
			Status:   "online",
			CPU:      0.95, // 95% - below override trigger of 99%
		}
		m.CheckNode(node)

		m.mu.RLock()
		_, cpuExists := testLookupActiveAlert(t, m, canonicalMetricStateID("node1", "cpu"))
		m.mu.RUnlock()

		if cpuExists {
			t.Error("expected no alert due to higher override threshold")
		}
	})

	t.Run("checks temperature with package temp", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.NodeDefaults = ThresholdConfig{
			Temperature: &HysteresisThreshold{Trigger: 80.0, Clear: 70.0},
		}
		m.mu.Unlock()

		node := models.Node{
			ID:       "node1",
			Name:     "Node 1",
			Instance: "pve1",
			Status:   "online",
			Temperature: &models.Temperature{
				Available:  true,
				CPUPackage: 90.0, // Above trigger
				CPUMax:     85.0,
			},
		}
		m.CheckNode(node)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, canonicalMetricStateID("node1", "temperature"))
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected temperature alert")
		}
	})

	t.Run("checks temperature with max temp fallback", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.NodeDefaults = ThresholdConfig{
			Temperature: &HysteresisThreshold{Trigger: 80.0, Clear: 70.0},
		}
		m.mu.Unlock()

		node := models.Node{
			ID:       "node1",
			Name:     "Node 1",
			Instance: "pve1",
			Status:   "online",
			Temperature: &models.Temperature{
				Available:  true,
				CPUPackage: 0,    // Zero - will use max
				CPUMax:     90.0, // Above trigger
			},
		}
		m.CheckNode(node)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, canonicalMetricStateID("node1", "temperature"))
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected temperature alert using max temp fallback")
		}
	})

	t.Run("skips temperature when not available", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.config.NodeDefaults = ThresholdConfig{
			Temperature: &HysteresisThreshold{Trigger: 80.0, Clear: 70.0},
		}
		m.mu.Unlock()

		node := models.Node{
			ID:       "node1",
			Name:     "Node 1",
			Instance: "pve1",
			Status:   "online",
			Temperature: &models.Temperature{
				Available:  false, // Not available
				CPUPackage: 90.0,
			},
		}
		m.CheckNode(node)

		m.mu.RLock()
		_, tempExists := testLookupActiveAlert(t, m, canonicalMetricStateID("node1", "temperature"))
		m.mu.RUnlock()

		if tempExists {
			t.Error("expected no temperature alert when not available")
		}
	})

	t.Run("skips temperature when nil", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.config.NodeDefaults = ThresholdConfig{
			Temperature: &HysteresisThreshold{Trigger: 80.0, Clear: 70.0},
		}
		m.mu.Unlock()

		node := models.Node{
			ID:          "node1",
			Name:        "Node 1",
			Instance:    "pve1",
			Status:      "online",
			Temperature: nil, // Nil temperature
		}
		m.CheckNode(node)

		m.mu.RLock()
		_, tempExists := testLookupActiveAlert(t, m, canonicalMetricStateID("node1", "temperature"))
		m.mu.RUnlock()

		if tempExists {
			t.Error("expected no temperature alert when temp is nil")
		}
	})

	t.Run("skips temperature when threshold nil", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// No temperature threshold set
		m.mu.Lock()
		m.config.NodeDefaults = ThresholdConfig{
			Temperature: nil,
		}
		m.mu.Unlock()

		node := models.Node{
			ID:       "node1",
			Name:     "Node 1",
			Instance: "pve1",
			Status:   "online",
			Temperature: &models.Temperature{
				Available:  true,
				CPUPackage: 90.0,
			},
		}
		m.CheckNode(node)

		m.mu.RLock()
		_, tempExists := testLookupActiveAlert(t, m, "node1-temperature")
		m.mu.RUnlock()

		if tempExists {
			t.Error("expected no temperature alert when threshold nil")
		}
	})

	t.Run("checks memory metric", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.NodeDefaults = ThresholdConfig{
			Memory: &HysteresisThreshold{Trigger: 80.0, Clear: 70.0},
		}
		m.mu.Unlock()

		node := models.Node{
			ID:       "node1",
			Name:     "Node 1",
			Instance: "pve1",
			Status:   "online",
			Memory: models.Memory{
				Usage: 95.0, // Above trigger
			},
		}
		m.CheckNode(node)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, canonicalMetricStateID("node1", "memory"))
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected memory alert")
		}
	})

	t.Run("checks disk metric", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.NodeDefaults = ThresholdConfig{
			Disk: &HysteresisThreshold{Trigger: 80.0, Clear: 70.0},
		}
		m.mu.Unlock()

		node := models.Node{
			ID:       "node1",
			Name:     "Node 1",
			Instance: "pve1",
			Status:   "online",
			Disk: models.Disk{
				Total: 100,
				Used:  95,
				Usage: 95.0, // Above trigger
			},
		}
		m.CheckNode(node)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, canonicalMetricStateID("node1", "disk"))
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected disk alert")
		}
	})
}

func TestCheckGuest(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("returns early when alerts disabled", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Enabled = false
		m.mu.Unlock()

		vm := models.VM{
			ID:     "vm100",
			Name:   "TestVM",
			Node:   "node1",
			Status: "running",
			CPU:    0.95,
		}

		m.CheckGuest(vm, "pve1")

		m.mu.RLock()
		alertCount := len(m.activeAlerts)
		m.mu.RUnlock()

		if alertCount != 0 {
			t.Errorf("expected no alerts when disabled, got %d", alertCount)
		}
	})

	t.Run("returns early when all guests disabled", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.DisableAllGuests = true
		m.mu.Unlock()

		vm := models.VM{
			ID:     "vm100",
			Name:   "TestVM",
			Node:   "node1",
			Status: "running",
			CPU:    0.95,
		}

		m.CheckGuest(vm, "pve1")

		m.mu.RLock()
		alertCount := len(m.activeAlerts)
		m.mu.RUnlock()

		if alertCount != 0 {
			t.Errorf("expected no alerts when all guests disabled, got %d", alertCount)
		}
	})

	t.Run("handles VM type correctly", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.GuestDefaults = ThresholdConfig{
			CPU: &HysteresisThreshold{Trigger: 80.0, Clear: 70.0},
		}
		m.mu.Unlock()

		vm := models.VM{
			ID:     "vm100",
			Name:   "TestVM",
			Node:   "node1",
			Status: "running",
			CPU:    0.95, // 95%
		}

		m.CheckGuest(vm, "pve1")

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, canonicalMetricStateID("vm100", "cpu"))
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected cpu alert for VM")
		}
	})

	t.Run("handles Container type correctly", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.GuestDefaults = ThresholdConfig{
			CPU: &HysteresisThreshold{Trigger: 80.0, Clear: 70.0},
		}
		m.mu.Unlock()

		ct := models.Container{
			ID:     "ct101",
			Name:   "TestCT",
			Node:   "node1",
			Status: "running",
			CPU:    0.95, // 95%
		}

		m.CheckGuest(ct, "pve1")

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, canonicalMetricStateID("ct101", "cpu"))
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected cpu alert for Container")
		}
	})

	t.Run("returns for unsupported guest type", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Pass a string which is unsupported
		m.CheckGuest("invalid", "pve1")

		m.mu.RLock()
		alertCount := len(m.activeAlerts)
		m.mu.RUnlock()

		if alertCount != 0 {
			t.Errorf("expected no alerts for unsupported type, got %d", alertCount)
		}
	})

	t.Run("suppresses alerts with pulse-no-alerts tag", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Pre-create an alert
		m.mu.Lock()
		canonicalCPUState := canonicalMetricStateID("vm100", "cpu")
		m.activeAlerts[canonicalCPUState] = &Alert{
			ID:         canonicalCPUState,
			ResourceID: "vm100",
			Type:       "cpu",
		}
		m.mu.Unlock()

		vm := models.VM{
			ID:     "vm100",
			Name:   "TestVM",
			Node:   "node1",
			Status: "running",
			CPU:    0.95,
			Tags:   []string{"pulse-no-alerts"},
		}

		m.CheckGuest(vm, "pve1")

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, canonicalCPUState)
		m.mu.RUnlock()

		if exists {
			t.Error("expected alert to be suppressed with pulse-no-alerts tag")
		}
	})

	t.Run("stopped guest triggers powered-off check", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Pre-set confirmation count to trigger alert
		m.mu.Lock()
		m.mu.Unlock()

		vm := models.VM{
			ID:     "vm100",
			Name:   "TestVM",
			Node:   "node1",
			Status: "stopped",
		}

		// Confirmation runs live in the reducer core: drive the
		// preceding observations for real instead of seeding maps.
		m.CheckGuest(vm, "pve1")
		m.CheckGuest(vm, "pve1")
		m.CheckGuest(vm, "pve1")

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "guest-powered-off-vm100")
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected powered-off alert for stopped guest")
		}
	})

	t.Run("stopped guest with DisableAllGuestsOffline clears tracking", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.config.DisableAllGuestsOffline = true
		m.activeAlerts["guest-powered-off-vm100"] = &Alert{
			ID:         "guest-powered-off-vm100",
			ResourceID: "vm100",
			Type:       "powered-off",
		}
		m.mu.Unlock()

		vm := models.VM{
			ID:     "vm100",
			Name:   "TestVM",
			Node:   "node1",
			Status: "stopped",
		}

		m.CheckGuest(vm, "pve1")

		m.mu.RLock()
		_, alertExists := testLookupActiveAlert(t, m, "guest-powered-off-vm100")
		countExists := testCoreHasIncident(m, "vm100", canonicalPoweredStateSpecID("vm100"))
		m.mu.RUnlock()

		if alertExists {
			t.Error("expected powered-off alert to be cleared")
		}
		if countExists {
			t.Error("expected offline count to be cleared")
		}
	})

	t.Run("paused guest clears powered-off alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts["guest-powered-off-vm100"] = &Alert{
			ID:         "guest-powered-off-vm100",
			ResourceID: "vm100",
			Type:       "powered-off",
		}
		m.mu.Unlock()

		vm := models.VM{
			ID:     "vm100",
			Name:   "TestVM",
			Node:   "node1",
			Status: "paused",
		}

		m.CheckGuest(vm, "pve1")

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "guest-powered-off-vm100")
		m.mu.RUnlock()

		if exists {
			t.Error("expected powered-off alert to be cleared for paused guest")
		}
	})

	t.Run("non-running guest clears metric alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts[canonicalMetricStateID("vm100", "cpu")] = &Alert{
			ID:         canonicalMetricStateID("vm100", "cpu"),
			ResourceID: "vm100",
			Type:       "cpu",
		}
		m.activeAlerts[canonicalMetricStateID("vm100", "memory")] = &Alert{
			ID:         canonicalMetricStateID("vm100", "memory"),
			ResourceID: "vm100",
			Type:       "memory",
		}
		m.mu.Unlock()

		vm := models.VM{
			ID:     "vm100",
			Name:   "TestVM",
			Node:   "node1",
			Status: "stopped",
		}

		m.CheckGuest(vm, "pve1")

		m.mu.RLock()
		_, cpuExists := testLookupActiveAlert(t, m, canonicalMetricStateID("vm100", "cpu"))
		_, memExists := testLookupActiveAlert(t, m, canonicalMetricStateID("vm100", "memory"))
		m.mu.RUnlock()

		if cpuExists {
			t.Error("expected cpu alert to be cleared for non-running guest")
		}
		if memExists {
			t.Error("expected memory alert to be cleared for non-running guest")
		}
	})

	t.Run("non-running guest preserves posture alerts", func(t *testing.T) {
		m := newTestManager(t)

		backupStateID := buildCanonicalStateID("vm100", "vm100-backup-age")
		snapshotStateID := buildCanonicalStateID("vm100", "vm100/snapshot:snap1")
		cpuStateID := canonicalMetricStateID("vm100", "cpu")
		resolvedIDs := make(chan string, 3)
		m.SetResolvedCallback(func(alertID string) {
			resolvedIDs <- alertID
		})

		m.mu.Lock()
		m.activeAlerts[backupStateID] = &Alert{
			ID:              backupStateID,
			ResourceID:      "vm100",
			Type:            "backup-age",
			CanonicalKind:   string(alertspecs.AlertSpecKindPostureThreshold),
			CanonicalSpecID: "vm100-backup-age",
			CanonicalState:  backupStateID,
		}
		m.activeAlerts[snapshotStateID] = &Alert{
			ID:              snapshotStateID,
			ResourceID:      "vm100",
			Type:            "snapshot-age",
			CanonicalKind:   string(alertspecs.AlertSpecKindPostureThreshold),
			CanonicalSpecID: "vm100/snapshot:snap1",
			CanonicalState:  snapshotStateID,
		}
		m.activeAlerts[cpuStateID] = &Alert{
			ID:         cpuStateID,
			ResourceID: "vm100",
			Type:       "cpu",
		}
		m.mu.Unlock()

		vm := models.VM{
			ID:     "vm100",
			Name:   "TestVM",
			Node:   "node1",
			Status: "stopped",
		}

		m.CheckGuest(vm, "pve1")

		select {
		case resolvedID := <-resolvedIDs:
			if resolvedID != cpuStateID {
				t.Fatalf("expected only the CPU metric alert to resolve, got %q", resolvedID)
			}
		case <-time.After(time.Second):
			t.Fatal("expected the CPU metric alert to emit a resolution callback")
		}
		select {
		case resolvedID := <-resolvedIDs:
			t.Fatalf("unexpected posture-alert resolution callback %q", resolvedID)
		case <-time.After(100 * time.Millisecond):
		}

		m.mu.RLock()
		_, backupExists := testLookupActiveAlert(t, m, backupStateID)
		_, snapshotExists := testLookupActiveAlert(t, m, snapshotStateID)
		_, cpuExists := testLookupActiveAlert(t, m, cpuStateID)
		m.mu.RUnlock()

		if !backupExists {
			t.Error("expected backup-age alert to remain active for a non-running guest")
		}
		if !snapshotExists {
			t.Error("expected snapshot-age alert to remain active for a non-running guest")
		}
		if cpuExists {
			t.Error("expected CPU metric alert to resolve for a non-running guest")
		}
	})

	t.Run("running guest clears powered-off alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts["guest-powered-off-vm100"] = &Alert{
			ID:         "guest-powered-off-vm100",
			ResourceID: "vm100",
			Type:       "powered-off",
		}
		m.mu.Unlock()

		vm := models.VM{
			ID:     "vm100",
			Name:   "TestVM",
			Node:   "node1",
			Status: "running",
		}

		m.CheckGuest(vm, "pve1")

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "guest-powered-off-vm100")
		m.mu.RUnlock()

		if exists {
			t.Error("expected powered-off alert to be cleared for running guest")
		}
	})

	t.Run("disabled thresholds clear existing alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts[canonicalMetricStateID("vm100", "cpu")] = &Alert{
			ID:         canonicalMetricStateID("vm100", "cpu"),
			ResourceID: "vm100",
			Type:       "cpu",
		}
		m.config.Overrides = map[string]ThresholdConfig{
			"vm100": {Disabled: true},
		}
		m.mu.Unlock()

		vm := models.VM{
			ID:     "vm100",
			Name:   "TestVM",
			Node:   "node1",
			Status: "running",
		}

		m.CheckGuest(vm, "pve1")

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, canonicalMetricStateID("vm100", "cpu"))
		m.mu.RUnlock()

		if exists {
			t.Error("expected alert to be cleared when guest has alerts disabled")
		}
	})

	t.Run("checks memory metric", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.GuestDefaults = ThresholdConfig{
			Memory: &HysteresisThreshold{Trigger: 80.0, Clear: 70.0},
		}
		m.mu.Unlock()

		vm := models.VM{
			ID:     "vm100",
			Name:   "TestVM",
			Node:   "node1",
			Status: "running",
			Memory: models.Memory{Usage: 95.0},
		}

		m.CheckGuest(vm, "pve1")

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, canonicalMetricStateID("vm100", "memory"))
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected memory alert")
		}
	})

	t.Run("checks disk metric", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.GuestDefaults = ThresholdConfig{
			Disk: &HysteresisThreshold{Trigger: 80.0, Clear: 70.0},
		}
		m.mu.Unlock()

		vm := models.VM{
			ID:     "vm100",
			Name:   "TestVM",
			Node:   "node1",
			Status: "running",
			Disk:   models.Disk{Usage: 95.0},
		}

		m.CheckGuest(vm, "pve1")

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, canonicalMetricStateID("vm100", "disk"))
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected disk alert")
		}
	})

	t.Run("checks individual disks", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.GuestDefaults = ThresholdConfig{
			Disk: &HysteresisThreshold{Trigger: 80.0, Clear: 70.0},
		}
		m.mu.Unlock()

		vm := models.VM{
			ID:     "vm100",
			Name:   "TestVM",
			Node:   "node1",
			Status: "running",
			Disks: []models.Disk{
				{Mountpoint: "/", Usage: 95.0, Total: 100},
				{Mountpoint: "/data", Usage: 50.0, Total: 100},
			},
		}

		m.CheckGuest(vm, "pve1")

		m.mu.RLock()
		// Check that alert for high disk was created
		var foundDiskAlert bool
		for alertID := range m.activeAlerts {
			if strings.Contains(alertID, "vm100-disk-") {
				foundDiskAlert = true
				break
			}
		}
		m.mu.RUnlock()

		if !foundDiskAlert {
			t.Fatal("expected individual disk alert")
		}
	})

	t.Run("skips disk with zero total", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.GuestDefaults = ThresholdConfig{
			Disk: &HysteresisThreshold{Trigger: 80.0, Clear: 70.0},
		}
		m.mu.Unlock()

		vm := models.VM{
			ID:     "vm100",
			Name:   "TestVM",
			Node:   "node1",
			Status: "running",
			Disks: []models.Disk{
				{Mountpoint: "/", Usage: 95.0, Total: 0}, // Zero total - should skip
			},
		}

		m.CheckGuest(vm, "pve1")

		m.mu.RLock()
		var foundDiskAlert bool
		for alertID := range m.activeAlerts {
			if strings.Contains(alertID, "vm100-disk-") {
				foundDiskAlert = true
				break
			}
		}
		m.mu.RUnlock()

		if foundDiskAlert {
			t.Error("expected no disk alert for disk with zero total")
		}
	})

	t.Run("skips disk with negative usage", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.GuestDefaults = ThresholdConfig{
			Disk: &HysteresisThreshold{Trigger: 80.0, Clear: 70.0},
		}
		m.mu.Unlock()

		vm := models.VM{
			ID:     "vm100",
			Name:   "TestVM",
			Node:   "node1",
			Status: "running",
			Disks: []models.Disk{
				{Mountpoint: "/", Usage: -1.0, Total: 100}, // Negative usage - should skip
			},
		}

		m.CheckGuest(vm, "pve1")

		m.mu.RLock()
		var foundDiskAlert bool
		for alertID := range m.activeAlerts {
			if strings.Contains(alertID, "vm100-disk-") {
				foundDiskAlert = true
				break
			}
		}
		m.mu.RUnlock()

		if foundDiskAlert {
			t.Error("expected no disk alert for disk with negative usage")
		}
	})

	t.Run("checks diskRead metric", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.GuestDefaults = ThresholdConfig{
			DiskRead: &HysteresisThreshold{Trigger: 100.0, Clear: 80.0}, // MB/s
		}
		m.mu.Unlock()

		vm := models.VM{
			ID:       "vm100",
			Name:     "TestVM",
			Node:     "node1",
			Status:   "running",
			DiskRead: 200 * 1024 * 1024, // 200 MB/s in bytes
		}

		m.CheckGuest(vm, "pve1")

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, canonicalMetricStateID("vm100", "diskRead"))
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected diskRead alert")
		}
	})

	t.Run("checks diskWrite metric", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.GuestDefaults = ThresholdConfig{
			DiskWrite: &HysteresisThreshold{Trigger: 100.0, Clear: 80.0}, // MB/s
		}
		m.mu.Unlock()

		vm := models.VM{
			ID:        "vm100",
			Name:      "TestVM",
			Node:      "node1",
			Status:    "running",
			DiskWrite: 200 * 1024 * 1024, // 200 MB/s in bytes
		}

		m.CheckGuest(vm, "pve1")

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, canonicalMetricStateID("vm100", "diskWrite"))
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected diskWrite alert")
		}
	})

	t.Run("checks networkIn metric", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.GuestDefaults = ThresholdConfig{
			NetworkIn: &HysteresisThreshold{Trigger: 100.0, Clear: 80.0}, // MB/s
		}
		m.mu.Unlock()

		vm := models.VM{
			ID:        "vm100",
			Name:      "TestVM",
			Node:      "node1",
			Status:    "running",
			NetworkIn: 200 * 1024 * 1024, // 200 MB/s in bytes
		}

		m.CheckGuest(vm, "pve1")

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, canonicalMetricStateID("vm100", "networkIn"))
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected networkIn alert")
		}
	})

	t.Run("checks networkOut metric", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.GuestDefaults = ThresholdConfig{
			NetworkOut: &HysteresisThreshold{Trigger: 100.0, Clear: 80.0}, // MB/s
		}
		m.mu.Unlock()

		vm := models.VM{
			ID:         "vm100",
			Name:       "TestVM",
			Node:       "node1",
			Status:     "running",
			NetworkOut: 200 * 1024 * 1024, // 200 MB/s in bytes
		}

		m.CheckGuest(vm, "pve1")

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, canonicalMetricStateID("vm100", "networkOut"))
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected networkOut alert")
		}
	})

	t.Run("applies relaxed thresholds with pulse-relaxed tag", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.GuestDefaults = ThresholdConfig{
			CPU: &HysteresisThreshold{Trigger: 80.0, Clear: 70.0},
		}
		m.mu.Unlock()

		// CPU at 90% - would trigger normally but relaxed threshold is 95%
		vm := models.VM{
			ID:     "vm100",
			Name:   "TestVM",
			Node:   "node1",
			Status: "running",
			CPU:    0.90, // 90%
			Tags:   []string{"pulse-relaxed"},
		}

		m.CheckGuest(vm, "pve1")

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, canonicalMetricStateID("vm100", "cpu"))
		m.mu.RUnlock()

		if exists {
			t.Error("expected no alert due to relaxed thresholds")
		}
	})

	t.Run("disk uses device as label fallback", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.GuestDefaults = ThresholdConfig{
			Disk: &HysteresisThreshold{Trigger: 80.0, Clear: 70.0},
		}
		m.mu.Unlock()

		vm := models.VM{
			ID:     "vm100",
			Name:   "TestVM",
			Node:   "node1",
			Status: "running",
			Disks: []models.Disk{
				{Device: "sda1", Usage: 95.0, Total: 100}, // No mountpoint, has device
			},
		}

		m.CheckGuest(vm, "pve1")

		m.mu.RLock()
		var foundDiskAlert bool
		for alertID := range m.activeAlerts {
			if strings.Contains(alertID, "vm100-disk-") {
				foundDiskAlert = true
				break
			}
		}
		m.mu.RUnlock()

		if !foundDiskAlert {
			t.Fatal("expected disk alert using device as label")
		}
	})

	t.Run("disk uses index as label when no mountpoint or device", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.GuestDefaults = ThresholdConfig{
			Disk: &HysteresisThreshold{Trigger: 80.0, Clear: 70.0},
		}
		m.mu.Unlock()

		vm := models.VM{
			ID:     "vm100",
			Name:   "TestVM",
			Node:   "node1",
			Status: "running",
			Disks: []models.Disk{
				{Usage: 95.0, Total: 100}, // No mountpoint or device
			},
		}

		m.CheckGuest(vm, "pve1")

		m.mu.RLock()
		var foundDiskAlert bool
		for alertID := range m.activeAlerts {
			if strings.Contains(alertID, "vm100-disk-") {
				foundDiskAlert = true
				break
			}
		}
		m.mu.RUnlock()

		if !foundDiskAlert {
			t.Fatal("expected disk alert using index as label")
		}
	})
}

func TestCheckHostComprehensive(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("returns early for empty host ID", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.AgentDefaults = ThresholdConfig{
			CPU: &HysteresisThreshold{Trigger: 80.0, Clear: 70.0},
		}
		m.mu.Unlock()

		host := models.Host{
			ID:       "",
			CPUUsage: 95.0,
		}

		m.CheckHost(host)

		m.mu.RLock()
		alertCount := len(m.activeAlerts)
		m.mu.RUnlock()

		if alertCount != 0 {
			t.Errorf("expected no alerts for empty host ID, got %d", alertCount)
		}
	})

	t.Run("returns early when alerts disabled", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Enabled = false
		m.mu.Unlock()

		host := models.Host{
			ID:       "host1",
			CPUUsage: 95.0,
		}

		m.CheckHost(host)

		m.mu.RLock()
		alertCount := len(m.activeAlerts)
		m.mu.RUnlock()

		if alertCount != 0 {
			t.Errorf("expected no alerts when disabled, got %d", alertCount)
		}
	})

	t.Run("DisableAllAgents clears existing alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts[canonicalMetricStateID("agent:host1", "cpu")] = &Alert{ID: canonicalMetricStateID("agent:host1", "cpu"), ResourceID: "agent:host1", Type: "cpu"}
		m.activeAlerts[canonicalMetricStateID("agent:host1", "memory")] = &Alert{ID: canonicalMetricStateID("agent:host1", "memory"), ResourceID: "agent:host1", Type: "memory"}
		m.config.DisableAllAgents = true
		m.mu.Unlock()

		host := models.Host{
			ID:       "host1",
			CPUUsage: 95.0,
		}

		m.CheckHost(host)

		m.mu.RLock()
		_, cpuExists := testLookupActiveAlert(t, m, canonicalMetricStateID("agent:host1", "cpu"))
		_, memExists := testLookupActiveAlert(t, m, canonicalMetricStateID("agent:host1", "memory"))
		m.mu.RUnlock()

		if cpuExists {
			t.Error("expected cpu alert to be cleared")
		}
		if memExists {
			t.Error("expected memory alert to be cleared")
		}
	})

	t.Run("override with Disabled clears alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts[canonicalMetricStateID("agent:host1", "cpu")] = &Alert{ID: canonicalMetricStateID("agent:host1", "cpu"), ResourceID: "agent:host1", Type: "cpu"}
		m.config.Overrides = map[string]ThresholdConfig{
			"host1": {Disabled: true},
		}
		m.mu.Unlock()

		host := models.Host{
			ID:       "host1",
			CPUUsage: 95.0,
		}

		m.CheckHost(host)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, canonicalMetricStateID("agent:host1", "cpu"))
		m.mu.RUnlock()

		if exists {
			t.Error("expected alert to be cleared when host has alerts disabled")
		}
	})

	t.Run("clears CPU alerts when threshold nil", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts[canonicalMetricStateID("agent:host1", "cpu")] = &Alert{ID: canonicalMetricStateID("agent:host1", "cpu"), ResourceID: "agent:host1", Type: "cpu"}
		m.config.AgentDefaults = ThresholdConfig{
			CPU: nil, // No CPU threshold
		}
		m.mu.Unlock()

		host := models.Host{
			ID:       "host1",
			CPUUsage: 95.0,
		}

		m.CheckHost(host)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, canonicalMetricStateID("agent:host1", "cpu"))
		m.mu.RUnlock()

		if exists {
			t.Error("expected CPU alert to be cleared when threshold is nil")
		}
	})

	t.Run("clears memory alerts when threshold nil", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts[canonicalMetricStateID("agent:host1", "memory")] = &Alert{ID: canonicalMetricStateID("agent:host1", "memory"), ResourceID: "agent:host1", Type: "memory"}
		m.config.AgentDefaults = ThresholdConfig{
			Memory: nil, // No memory threshold
		}
		m.mu.Unlock()

		host := models.Host{
			ID: "host1",
			Memory: models.Memory{
				Usage: 95.0,
			},
		}

		m.CheckHost(host)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, canonicalMetricStateID("agent:host1", "memory"))
		m.mu.RUnlock()

		if exists {
			t.Error("expected memory alert to be cleared when threshold is nil")
		}
	})

	t.Run("clears disk alerts when threshold nil", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		// Disk alert ID format: {resourceID}-disk where resourceID is agent:hostID/disk:mountpoint
		alertID := canonicalMetricStateID("agent:host1/disk:unknown", "disk")
		m.mu.Lock()
		m.activeAlerts[alertID] = &Alert{ID: alertID, ResourceID: "agent:host1/disk:unknown", Type: "disk"}
		m.config.AgentDefaults = ThresholdConfig{
			Disk: nil, // No disk threshold
		}
		m.mu.Unlock()

		host := models.Host{
			ID: "host1",
			Disks: []models.Disk{
				{Mountpoint: "/", Usage: 95.0, Total: 100},
			},
		}

		m.CheckHost(host)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, alertID)
		m.mu.RUnlock()

		if exists {
			t.Error("expected disk alert to be cleared when threshold is nil")
		}
	})

	t.Run("RAID degraded creates critical alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		host := models.Host{
			ID:       "host1",
			Hostname: "testhost",
			RAID: []models.HostRAIDArray{
				{
					Device:        "/dev/md2", // Note: md0/md1 are skipped for Synology compatibility
					Level:         "raid1",
					State:         "degraded",
					TotalDevices:  2,
					ActiveDevices: 1,
					FailedDevices: 1,
				},
			},
		}

		m.CheckHost(host)

		m.mu.RLock()
		alertID := buildCanonicalStateID("agent:host1/raid:md2", "agent:host1/raid:md2-health")
		alert := testRequireActiveAlert(t, m, alertID)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected RAID degraded alert")
		}
		if alert.Level != AlertLevelCritical {
			t.Errorf("expected critical level, got %s", alert.Level)
		}
	})

	t.Run("RAID rebuilding creates warning alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		host := models.Host{
			ID:       "host1",
			Hostname: "testhost",
			RAID: []models.HostRAIDArray{
				{
					Device:         "/dev/md2", // Note: md0/md1 are skipped for Synology compatibility
					Level:          "raid1",
					State:          "recovering",
					TotalDevices:   2,
					ActiveDevices:  2,
					FailedDevices:  0,
					RebuildPercent: 50.0,
				},
			},
		}

		m.CheckHost(host)

		m.mu.RLock()
		alertID := buildCanonicalStateID("agent:host1/raid:md2", "agent:host1/raid:md2-health")
		alert := testRequireActiveAlert(t, m, alertID)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected RAID rebuilding alert")
		}
		if alert.Level != AlertLevelWarning {
			t.Errorf("expected warning level, got %s", alert.Level)
		}
	})

	t.Run("RAID healthy clears alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		alertID := buildCanonicalStateID("agent:host1/raid:md2", "agent:host1/raid:md2-health")
		m.activeAlerts[alertID] = &Alert{
			ID:    alertID,
			Type:  "raid",
			Level: AlertLevelCritical,
		}
		m.mu.Unlock()

		host := models.Host{
			ID:       "host1",
			Hostname: "testhost",
			RAID: []models.HostRAIDArray{
				{
					Device:        "/dev/md2", // Note: md0/md1 are skipped for Synology compatibility
					Level:         "raid1",
					State:         "active",
					TotalDevices:  2,
					ActiveDevices: 2,
					FailedDevices: 0,
				},
			},
		}

		m.CheckHost(host)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, alertID)
		m.mu.RUnlock()

		if exists {
			t.Error("expected RAID alert to be cleared for healthy array")
		}
	})

	t.Run("RAID with failed devices triggers degraded", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		host := models.Host{
			ID:       "host1",
			Hostname: "testhost",
			RAID: []models.HostRAIDArray{
				{
					Device:        "/dev/md2", // Note: md0/md1 are skipped for Synology compatibility
					Level:         "raid1",
					State:         "active", // State might say active but with failed devices
					TotalDevices:  2,
					ActiveDevices: 1,
					FailedDevices: 1, // This triggers degraded alert
				},
			},
		}

		m.CheckHost(host)

		m.mu.RLock()
		alertID := buildCanonicalStateID("agent:host1/raid:md2", "agent:host1/raid:md2-health")
		alert := testRequireActiveAlert(t, m, alertID)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected RAID alert for failed devices")
		}
		if alert.Level != AlertLevelCritical {
			t.Errorf("expected critical level for failed devices, got %s", alert.Level)
		}
	})

	t.Run("RAID recovery operation triggers rebuilding alert", func(t *testing.T) {
		m := newTestManager(t)

		host := models.Host{
			ID:       "host1",
			Hostname: "testhost",
			RAID: []models.HostRAIDArray{
				{
					Device:         "/dev/md2",
					Level:          "raid1",
					State:          "active, recovering",
					Operation:      "recovery",
					TotalDevices:   2,
					ActiveDevices:  2,
					FailedDevices:  0,
					RebuildPercent: 12.6,
				},
			},
		}

		m.CheckHost(host)

		m.mu.RLock()
		alertID := buildCanonicalStateID("agent:host1/raid:md2", "agent:host1/raid:md2-health")
		alert := testRequireActiveAlert(t, m, alertID)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected RAID rebuilding alert for recovery")
		}
		if alert.Level != AlertLevelWarning {
			t.Errorf("expected warning level for recovery, got %s", alert.Level)
		}
	})

	t.Run("RAID check operation does not trigger rebuilding alert", func(t *testing.T) {
		m := newTestManager(t)

		host := models.Host{
			ID:       "host1",
			Hostname: "testhost",
			RAID: []models.HostRAIDArray{
				{
					Device:         "/dev/md2",
					Level:          "raid5",
					State:          "active",
					Operation:      "check",
					TotalDevices:   3,
					ActiveDevices:  3,
					FailedDevices:  0,
					RebuildPercent: 12.6,
				},
			},
		}

		m.CheckHost(host)

		m.mu.RLock()
		alertID := buildCanonicalStateID("agent:host1/raid:md2", "agent:host1/raid:md2-health")
		_, exists := testLookupActiveAlert(t, m, alertID)
		m.mu.RUnlock()

		if exists {
			t.Fatal("expected no RAID rebuilding alert for scrub check operation")
		}
	})

	t.Run("RAID resync operation does not trigger rebuilding alert", func(t *testing.T) {
		m := newTestManager(t)

		host := models.Host{
			ID:       "host1",
			Hostname: "testhost",
			RAID: []models.HostRAIDArray{
				{
					Device:         "/dev/md2",
					Level:          "raid1",
					State:          "active, resyncing",
					Operation:      "resync",
					TotalDevices:   2,
					ActiveDevices:  2,
					FailedDevices:  0,
					RebuildPercent: 12.6,
				},
			},
		}

		m.CheckHost(host)

		m.mu.RLock()
		alertID := buildCanonicalStateID("agent:host1/raid:md2", "agent:host1/raid:md2-health")
		_, exists := testLookupActiveAlert(t, m, alertID)
		m.mu.RUnlock()

		if exists {
			t.Fatal("expected no RAID rebuilding alert for maintenance resync operation")
		}
	})

	t.Run("existing RAID alert not duplicated", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		originalTime := time.Now().Add(-1 * time.Hour)
		m.mu.Lock()
		alertID := buildCanonicalStateID("agent:host1/raid:md2", "agent:host1/raid:md2-health")
		m.activeAlerts[alertID] = &Alert{
			ID:        alertID,
			Type:      "raid",
			Level:     AlertLevelCritical,
			StartTime: originalTime,
		}
		m.mu.Unlock()

		host := models.Host{
			ID:       "host1",
			Hostname: "testhost",
			RAID: []models.HostRAIDArray{
				{
					Device:        "/dev/md2", // Note: md0/md1 are skipped for Synology compatibility
					Level:         "raid1",
					State:         "degraded",
					TotalDevices:  2,
					ActiveDevices: 1,
					FailedDevices: 1,
				},
			},
		}

		m.CheckHost(host)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, alertID)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected RAID alert to still exist")
		}
		// The alert should preserve its original start time
		if !alert.StartTime.Equal(originalTime) {
			t.Error("expected alert start time to be preserved")
		}
	})

	t.Run("RAID annotates canonical spec metadata", func(t *testing.T) {
		m := newTestManager(t)

		host := models.Host{
			ID:       "host1",
			Hostname: "testhost",
			RAID: []models.HostRAIDArray{
				{
					Device:         "/dev/md2",
					Level:          "raid1",
					State:          "recovering",
					Operation:      "recovery",
					TotalDevices:   2,
					ActiveDevices:  2,
					FailedDevices:  0,
					RebuildPercent: 50.0,
				},
			},
		}

		m.CheckHost(host)

		m.mu.RLock()
		alertID := buildCanonicalStateID("agent:host1/raid:md2", "agent:host1/raid:md2-health")
		alert := testRequireActiveAlert(t, m, alertID)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected RAID alert")
		}
		if got := alert.Metadata["canonicalAlertKind"]; got != "health-assessment" {
			t.Fatalf("canonicalAlertKind = %v, want health-assessment", got)
		}
		if got := alert.Metadata["canonicalSpecID"]; got != "agent:host1/raid:md2-health" {
			t.Fatalf("canonicalSpecID = %v, want agent:host1/raid:md2-health", got)
		}
		if got := alert.Metadata["raidOperation"]; got != "recovery" {
			t.Fatalf("raidOperation = %v, want recovery", got)
		}
	})

	t.Run("applies override thresholds", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.AgentDefaults = ThresholdConfig{
			CPU: &HysteresisThreshold{Trigger: 80.0, Clear: 70.0},
		}
		m.config.Overrides = map[string]ThresholdConfig{
			"host1": {
				CPU: &HysteresisThreshold{Trigger: 99.0, Clear: 95.0}, // Higher threshold
			},
		}
		m.mu.Unlock()

		host := models.Host{
			ID:       "host1",
			Hostname: "testhost",
			CPUUsage: 95.0, // Below override trigger
		}

		m.CheckHost(host)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, canonicalMetricStateID("agent:host1", "cpu"))
		m.mu.RUnlock()

		if exists {
			t.Error("expected no alert due to higher override threshold")
		}
	})

	t.Run("checks multiple disks", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.AgentDefaults = ThresholdConfig{
			Disk: &HysteresisThreshold{Trigger: 80.0, Clear: 70.0},
		}
		m.mu.Unlock()

		host := models.Host{
			ID:       "host1",
			Hostname: "testhost",
			Disks: []models.Disk{
				{Mountpoint: "/", Usage: 95.0, Total: 100},
				{Mountpoint: "/data", Usage: 50.0, Total: 100}, // Below threshold
			},
		}

		m.CheckHost(host)

		m.mu.RLock()
		var diskAlertCount int
		for alertID := range m.activeAlerts {
			if strings.Contains(alertID, "agent:host1/disk:") {
				diskAlertCount++
			}
		}
		m.mu.RUnlock()

		if diskAlertCount != 1 {
			t.Errorf("expected 1 disk alert, got %d", diskAlertCount)
		}
	})

	t.Run("clears offline alert when host comes online", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		resourceKey := hostResourceID("host1")
		m.mu.Lock()
		m.activeAlerts["host-offline-host1"] = &Alert{
			ID:   "host-offline-host1",
			Type: "connectivity",
		}
		m.mu.Unlock()

		host := models.Host{
			ID:       "host1",
			Hostname: "testhost",
		}

		m.CheckHost(host)

		m.mu.RLock()
		_, alertExists := testLookupActiveAlert(t, m, "host-offline-host1")
		countExists := testCoreHasIncident(m, resourceKey, canonicalConnectivitySpecID(resourceKey))
		m.mu.RUnlock()

		if alertExists {
			t.Error("expected offline alert to be cleared")
		}
		if countExists {
			t.Error("expected offline count to be cleared")
		}
	})

	t.Run("includes tags in metadata", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.AgentDefaults = ThresholdConfig{
			CPU: &HysteresisThreshold{Trigger: 80.0, Clear: 70.0},
		}
		m.mu.Unlock()

		host := models.Host{
			ID:       "host1",
			Hostname: "testhost",
			CPUUsage: 95.0,
			Tags:     []string{"production", "critical"},
		}

		m.CheckHost(host)

		cpuAlertID := canonicalMetricStateID(hostResourceID(host.ID), "cpu")
		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, cpuAlertID)
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected CPU alert")
		}
		if alert.Metadata == nil {
			t.Fatal("expected metadata in alert")
		}
		tags, ok := alert.Metadata["tags"].([]string)
		if !ok || len(tags) != 2 {
			t.Error("expected tags in metadata")
		}
	})

	t.Run("inherits linked node overrides for host agent metrics", func(t *testing.T) {
		m := newTestManager(t)
		m.ClearActiveAlerts()

		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.AgentDefaults = ThresholdConfig{
			Memory: &HysteresisThreshold{Trigger: 85.0, Clear: 80.0},
		}
		m.config.Overrides = map[string]ThresholdConfig{
			"cluster-node1": {
				Memory: &HysteresisThreshold{Trigger: 97.0, Clear: 92.0},
			},
		}
		m.mu.Unlock()

		host := models.Host{
			ID:           "host-node1",
			DisplayName:  "node1",
			Hostname:     "node1",
			LinkedNodeID: "cluster-node1",
			Memory: models.Memory{
				Usage: 90.6,
				Total: 1024,
				Used:  928,
				Free:  96,
			},
			Status:   "online",
			LastSeen: time.Now(),
		}

		m.CheckHost(host)

		m.mu.RLock()
		_, exists := m.activeAlerts[canonicalMetricStateID(hostResourceID(host.ID), "memory")]
		m.mu.RUnlock()

		if exists {
			t.Fatal("expected linked node override to suppress host-agent memory alert")
		}
	})

	t.Run("inherits linked guest overrides for host agent metrics", func(t *testing.T) {
		m := newTestManager(t)
		m.ClearActiveAlerts()

		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.AgentDefaults = ThresholdConfig{
			CPU: &HysteresisThreshold{Trigger: 80.0, Clear: 75.0},
		}
		m.config.Overrides = map[string]ThresholdConfig{
			"guest:Main:101": {
				CPU: &HysteresisThreshold{Trigger: 105.0, Clear: 100.0},
			},
		}
		m.mu.Unlock()

		host := models.Host{
			ID:          "host-vm101",
			DisplayName: "vm101",
			Hostname:    "vm101.local",
			LinkedVMID:  "Main:node3:101",
			CPUUsage:    97.5,
			Status:      "online",
			LastSeen:    time.Now(),
		}

		m.CheckHost(host)

		m.mu.RLock()
		_, exists := m.activeAlerts[canonicalMetricStateID(hostResourceID(host.ID), "cpu")]
		m.mu.RUnlock()

		if exists {
			t.Fatal("expected linked guest override to suppress host-agent cpu alert")
		}
	})

	t.Run("prefers explicit host overrides over linked resource overrides", func(t *testing.T) {
		m := newTestManager(t)
		m.ClearActiveAlerts()

		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.AgentDefaults = ThresholdConfig{
			CPU: &HysteresisThreshold{Trigger: 80.0, Clear: 75.0},
		}
		m.config.Overrides = map[string]ThresholdConfig{
			"guest:Main:101": {
				CPU: &HysteresisThreshold{Trigger: 105.0, Clear: 100.0},
			},
			"host-vm101": {
				CPU: &HysteresisThreshold{Trigger: 90.0, Clear: 85.0},
			},
		}
		m.mu.Unlock()

		host := models.Host{
			ID:          "host-vm101",
			DisplayName: "vm101",
			Hostname:    "vm101.local",
			LinkedVMID:  "Main:node3:101",
			CPUUsage:    97.5,
			Status:      "online",
			LastSeen:    time.Now(),
		}

		m.CheckHost(host)

		m.mu.RLock()
		alert := m.activeAlerts[canonicalMetricStateID(hostResourceID(host.ID), "cpu")]
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected explicit host override to take precedence and trigger alert")
		}
	})
}

func TestCheckPBSComprehensive(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("returns early when alerts disabled", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.config.Enabled = false
		m.mu.Unlock()

		pbs := models.PBSInstance{
			ID:   "pbs1",
			Name: "testpbs",
			CPU:  95.0,
		}

		m.CheckPBS(pbs)

		m.mu.RLock()
		alertCount := len(m.activeAlerts)
		m.mu.RUnlock()

		if alertCount != 0 {
			t.Errorf("expected no alerts when disabled, got %d", alertCount)
		}
	})

	t.Run("DisableAllPBS clears existing alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts[canonicalMetricStateID("pbs1", "cpu")] = &Alert{ID: canonicalMetricStateID("pbs1", "cpu"), Type: "cpu"}
		m.activeAlerts[canonicalMetricStateID("pbs1", "memory")] = &Alert{ID: canonicalMetricStateID("pbs1", "memory"), Type: "memory"}
		m.activeAlerts["pbs-offline-pbs1"] = &Alert{ID: "pbs-offline-pbs1", Type: "connectivity"}
		m.config.DisableAllPBS = true
		m.mu.Unlock()

		pbs := models.PBSInstance{
			ID:   "pbs1",
			Name: "testpbs",
		}

		m.CheckPBS(pbs)

		m.mu.RLock()
		_, cpuExists := testLookupActiveAlert(t, m, canonicalMetricStateID("pbs1", "cpu"))
		_, memExists := testLookupActiveAlert(t, m, canonicalMetricStateID("pbs1", "memory"))
		_, offlineExists := testLookupActiveAlert(t, m, "pbs-offline-pbs1")
		confirmExists := testCoreHasIncident(m, "pbs1", canonicalConnectivitySpecID("pbs1"))
		m.mu.RUnlock()

		if cpuExists {
			t.Error("expected CPU alert to be cleared")
		}
		if memExists {
			t.Error("expected memory alert to be cleared")
		}
		if offlineExists {
			t.Error("expected offline alert to be cleared")
		}
		if confirmExists {
			t.Error("expected offline confirmation to be cleared")
		}
	})

	t.Run("DisableAllPBS clears canonical-keyed existing alerts", func(t *testing.T) {
		m := newTestManager(t)

		cpuAlertID := "pbs1-cpu"
		canonicalState := buildCanonicalStateID("pbs1", "metric-threshold:cpu")

		m.mu.Lock()
		m.config.DisableAllPBS = true
		m.setActiveAlertNoLock(canonicalState, &Alert{
			ID:              cpuAlertID,
			Type:            "cpu",
			ResourceID:      "pbs1",
			CanonicalSpecID: "metric-threshold:cpu",
			CanonicalKind:   "metric_threshold",
			CanonicalState:  canonicalState,
		})
		m.mu.Unlock()

		m.CheckPBS(models.PBSInstance{ID: "pbs1", Name: "testpbs"})

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, cpuAlertID)
		m.mu.RUnlock()
		if exists {
			t.Fatal("expected canonical-keyed PBS alert to be cleared")
		}
	})

	t.Run("override with Disabled clears alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts[canonicalMetricStateID("pbs1", "cpu")] = &Alert{ID: canonicalMetricStateID("pbs1", "cpu"), Type: "cpu"}
		m.activeAlerts[canonicalMetricStateID("pbs1", "memory")] = &Alert{ID: canonicalMetricStateID("pbs1", "memory"), Type: "memory"}
		m.activeAlerts["pbs-offline-pbs1"] = &Alert{ID: "pbs-offline-pbs1", Type: "connectivity"}
		m.config.Overrides = map[string]ThresholdConfig{
			"pbs1": {Disabled: true},
		}
		m.mu.Unlock()

		pbs := models.PBSInstance{
			ID:   "pbs1",
			Name: "testpbs",
		}

		m.CheckPBS(pbs)

		m.mu.RLock()
		_, cpuExists := testLookupActiveAlert(t, m, canonicalMetricStateID("pbs1", "cpu"))
		_, memExists := testLookupActiveAlert(t, m, canonicalMetricStateID("pbs1", "memory"))
		_, offlineExists := testLookupActiveAlert(t, m, "pbs-offline-pbs1")
		confirmExists := testCoreHasIncident(m, "pbs1", canonicalConnectivitySpecID("pbs1"))
		m.mu.RUnlock()

		if cpuExists {
			t.Error("expected CPU alert to be cleared")
		}
		if memExists {
			t.Error("expected memory alert to be cleared")
		}
		if offlineExists {
			t.Error("expected offline alert to be cleared")
		}
		if confirmExists {
			t.Error("expected offline confirmation to be cleared")
		}
	})

	t.Run("DisableAllPBSOffline clears offline alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts["pbs-offline-pbs1"] = &Alert{ID: "pbs-offline-pbs1", Type: "connectivity"}
		m.config.DisableAllPBSOffline = true
		m.mu.Unlock()

		pbs := models.PBSInstance{
			ID:     "pbs1",
			Name:   "testpbs",
			Status: "offline",
		}

		m.CheckPBS(pbs)

		m.mu.RLock()
		_, offlineExists := testLookupActiveAlert(t, m, "pbs-offline-pbs1")
		confirmExists := testCoreHasIncident(m, "pbs1", canonicalConnectivitySpecID("pbs1"))
		m.mu.RUnlock()

		if offlineExists {
			t.Error("expected offline alert to be cleared when DisableAllPBSOffline is true")
		}
		if confirmExists {
			t.Error("expected offline confirmation to be cleared")
		}
	})

	t.Run("checks CPU threshold when online", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.NodeDefaults = ThresholdConfig{
			CPU: &HysteresisThreshold{Trigger: 80.0, Clear: 70.0},
		}
		m.mu.Unlock()

		pbs := models.PBSInstance{
			ID:     "pbs1",
			Name:   "testpbs",
			Host:   "pbshost",
			Status: "online",
			CPU:    95.0,
		}

		m.CheckPBS(pbs)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, canonicalMetricStateID("pbs1", "cpu"))
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected CPU alert")
		}
	})

	t.Run("checks memory threshold when online", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.NodeDefaults = ThresholdConfig{
			Memory: &HysteresisThreshold{Trigger: 80.0, Clear: 70.0},
		}
		m.mu.Unlock()

		pbs := models.PBSInstance{
			ID:     "pbs1",
			Name:   "testpbs",
			Host:   "pbshost",
			Status: "online",
			Memory: 95.0,
		}

		m.CheckPBS(pbs)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, canonicalMetricStateID("pbs1", "memory"))
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected memory alert")
		}
	})

	t.Run("skips metrics when PBS is offline", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.NodeDefaults = ThresholdConfig{
			CPU:    &HysteresisThreshold{Trigger: 80.0, Clear: 70.0},
			Memory: &HysteresisThreshold{Trigger: 80.0, Clear: 70.0},
		}
		m.mu.Unlock()

		pbs := models.PBSInstance{
			ID:     "pbs1",
			Name:   "testpbs",
			Status: "offline",
			CPU:    95.0,
			Memory: 95.0,
		}

		m.CheckPBS(pbs)

		m.mu.RLock()
		_, cpuExists := testLookupActiveAlert(t, m, "pbs1-cpu")
		_, memExists := testLookupActiveAlert(t, m, "pbs1-memory")
		m.mu.RUnlock()

		if cpuExists {
			t.Error("expected no CPU alert when offline")
		}
		if memExists {
			t.Error("expected no memory alert when offline")
		}
	})

	t.Run("applies override thresholds", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.NodeDefaults = ThresholdConfig{
			CPU: &HysteresisThreshold{Trigger: 80.0, Clear: 70.0},
		}
		m.config.Overrides = map[string]ThresholdConfig{
			"pbs1": {
				CPU: &HysteresisThreshold{Trigger: 99.0, Clear: 95.0}, // Higher threshold
			},
		}
		m.mu.Unlock()

		pbs := models.PBSInstance{
			ID:     "pbs1",
			Name:   "testpbs",
			Status: "online",
			CPU:    95.0, // Below override trigger
		}

		m.CheckPBS(pbs)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "pbs1-cpu")
		m.mu.RUnlock()

		if exists {
			t.Error("expected no alert due to higher override threshold")
		}
	})

	t.Run("checks offline status", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		// Pre-populate confirmation count to bypass waiting period
		m.mu.Unlock()

		pbs := models.PBSInstance{
			ID:     "pbs1",
			Name:   "testpbs",
			Status: "offline",
		}

		// Confirmation runs live in the reducer core: drive the
		// preceding observations for real instead of seeding maps.
		m.CheckPBS(pbs)
		m.CheckPBS(pbs)
		m.CheckPBS(pbs)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "pbs-offline-pbs1")
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected offline alert")
		}
		if alert.Type != "offline" {
			t.Errorf("expected offline type, got %s", alert.Type)
		}
	})

	t.Run("checks connection health error", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		// Pre-populate confirmation count to bypass waiting period
		m.mu.Unlock()

		pbs := models.PBSInstance{
			ID:               "pbs1",
			Name:             "testpbs",
			Status:           "online",
			ConnectionHealth: "error",
		}

		// Confirmation runs live in the reducer core: drive the
		// preceding observations for real instead of seeding maps.
		m.CheckPBS(pbs)
		m.CheckPBS(pbs)
		m.CheckPBS(pbs)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "pbs-offline-pbs1")
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected offline alert for connection health error")
		}
	})

	t.Run("checks connection health unhealthy", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		// Pre-populate confirmation count to bypass waiting period
		m.mu.Unlock()

		pbs := models.PBSInstance{
			ID:               "pbs1",
			Name:             "testpbs",
			Status:           "online",
			ConnectionHealth: "unhealthy",
		}

		// Confirmation runs live in the reducer core: drive the
		// preceding observations for real instead of seeding maps.
		m.CheckPBS(pbs)
		m.CheckPBS(pbs)
		m.CheckPBS(pbs)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "pbs-offline-pbs1")
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected offline alert for connection health unhealthy")
		}
	})

	t.Run("clears stale metric alerts when connection health is unhealthy", func(t *testing.T) {
		m := newTestManager(t)
		m.ClearActiveAlerts()

		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.activeAlerts["pbs1-cpu"] = &Alert{ID: "pbs1-cpu", Type: "cpu"}
		m.activeAlerts["pbs1-memory"] = &Alert{ID: "pbs1-memory", Type: "memory"}
		m.mu.Unlock()

		pbs := models.PBSInstance{
			ID:               "pbs1",
			Name:             "testpbs",
			Status:           "online",
			ConnectionHealth: "unhealthy",
			CPU:              99,
			Memory:           99,
		}

		// Confirmation runs live in the reducer core: drive the
		// preceding observations for real instead of seeding maps.
		m.CheckPBS(pbs)
		m.CheckPBS(pbs)
		m.CheckPBS(pbs)

		m.mu.RLock()
		_, cpuExists := testLookupActiveAlert(t, m, "pbs1-cpu")
		_, memExists := testLookupActiveAlert(t, m, "pbs1-memory")
		offline := testRequireActiveAlert(t, m, "pbs-offline-pbs1")
		m.mu.RUnlock()

		if cpuExists {
			t.Fatal("expected stale CPU alert to be cleared while PBS is unhealthy")
		}
		if memExists {
			t.Fatal("expected stale memory alert to be cleared while PBS is unhealthy")
		}
		if offline == nil {
			t.Fatal("expected offline alert for unhealthy PBS connection")
		}
	})

	t.Run("clears offline alert when back online", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts["pbs-offline-pbs1"] = &Alert{ID: "pbs-offline-pbs1", Type: "connectivity"}
		m.mu.Unlock()

		pbs := models.PBSInstance{
			ID:               "pbs1",
			Name:             "testpbs",
			Status:           "online",
			ConnectionHealth: "healthy",
		}

		m.CheckPBS(pbs)
		m.mu.RLock()
		_, offlineExistsAfterFirst := testLookupActiveAlert(t, m, "pbs-offline-pbs1")
		recoveryCountAfterFirst := testCoreRecoveryCount(m, "pbs1", canonicalConnectivitySpecID("pbs1"))
		m.mu.RUnlock()
		if !offlineExistsAfterFirst {
			t.Fatal("expected offline alert to remain active until recovery confirmations are satisfied")
		}
		if recoveryCountAfterFirst != 1 {
			t.Fatalf("expected first PBS recovery confirmation to be tracked, got %d", recoveryCountAfterFirst)
		}

		m.CheckPBS(pbs)
		m.mu.RLock()
		_, offlineExistsAfterSecond := testLookupActiveAlert(t, m, "pbs-offline-pbs1")
		recoveryCountAfterSecond := testCoreRecoveryCount(m, "pbs1", canonicalConnectivitySpecID("pbs1"))
		m.mu.RUnlock()
		if !offlineExistsAfterSecond {
			t.Fatal("expected offline alert to remain active after second recovery confirmation")
		}
		if recoveryCountAfterSecond != 2 {
			t.Fatalf("expected second PBS recovery confirmation to be tracked, got %d", recoveryCountAfterSecond)
		}

		m.CheckPBS(pbs)

		m.mu.RLock()
		_, offlineExists := testLookupActiveAlert(t, m, "pbs-offline-pbs1")
		confirmExists := testCoreHasIncident(m, "pbs1", canonicalConnectivitySpecID("pbs1"))
		recoveryExists := testCoreRecoveryCount(m, "pbs1", canonicalConnectivitySpecID("pbs1")) != 0
		m.mu.RUnlock()

		if offlineExists {
			t.Error("expected offline alert to be cleared when back online")
		}
		if confirmExists {
			t.Error("expected offline confirmation to be cleared")
		}
		if recoveryExists {
			t.Error("expected offline recovery confirmations to be cleared")
		}
	})
}

func TestCheckPMGComprehensive(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("returns early when alerts disabled", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.config.Enabled = false
		m.mu.Unlock()

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "testpmg",
		}

		m.CheckPMG(pmg)

		m.mu.RLock()
		alertCount := len(m.activeAlerts)
		m.mu.RUnlock()

		if alertCount != 0 {
			t.Errorf("expected no alerts when disabled, got %d", alertCount)
		}
	})

	t.Run("DisableAllPMG clears existing alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		queueTotalState := buildCanonicalStateID("pmg1", "pmg1-queue-total")
		queueDeferredState := buildCanonicalStateID("pmg1", "pmg1-queue-deferred")
		queueHoldState := buildCanonicalStateID("pmg1", "pmg1-queue-hold")
		oldestMessageState := buildCanonicalStateID("pmg1", "pmg1-oldest-message")
		offlineState, offlineAlert := testNewCanonicalAlert("pmg1", canonicalConnectivitySpecID("pmg1"), string(alertspecs.AlertSpecKindConnectivity), "offline")
		queueTotalStorageKey, queueTotalAlert := testNewCanonicalAlert("pmg1", "pmg1-queue-total", string(alertspecs.AlertSpecKindSeverityThreshold), "queue-total")
		queueDeferredStorageKey, queueDeferredAlert := testNewCanonicalAlert("pmg1", "pmg1-queue-deferred", string(alertspecs.AlertSpecKindSeverityThreshold), "queue-deferred")
		queueHoldStorageKey, queueHoldAlert := testNewCanonicalAlert("pmg1", "pmg1-queue-hold", string(alertspecs.AlertSpecKindSeverityThreshold), "queue-hold")
		oldestMessageStorageKey, oldestMessageAlert := testNewCanonicalAlert("pmg1", "pmg1-oldest-message", string(alertspecs.AlertSpecKindSeverityThreshold), "oldest-message")

		m.mu.Lock()
		m.setActiveAlertNoLock(queueTotalStorageKey, queueTotalAlert)
		m.setActiveAlertNoLock(queueDeferredStorageKey, queueDeferredAlert)
		m.setActiveAlertNoLock(queueHoldStorageKey, queueHoldAlert)
		m.setActiveAlertNoLock(oldestMessageStorageKey, oldestMessageAlert)
		m.setActiveAlertNoLock(offlineState, offlineAlert)
		m.config.DisableAllPMG = true
		m.mu.Unlock()

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "testpmg",
		}

		m.CheckPMG(pmg)

		m.mu.RLock()
		_, queueTotalExists := testLookupActiveAlert(t, m, queueTotalState)
		_, queueDeferredExists := testLookupActiveAlert(t, m, queueDeferredState)
		_, queueHoldExists := testLookupActiveAlert(t, m, queueHoldState)
		_, oldestMsgExists := testLookupActiveAlert(t, m, oldestMessageState)
		_, offlineExists := testLookupActiveAlert(t, m, offlineState)
		confirmExists := testCoreHasIncident(m, "pmg1", canonicalConnectivitySpecID("pmg1"))
		m.mu.RUnlock()

		if queueTotalExists {
			t.Error("expected queue-total alert to be cleared")
		}
		if queueDeferredExists {
			t.Error("expected queue-deferred alert to be cleared")
		}
		if queueHoldExists {
			t.Error("expected queue-hold alert to be cleared")
		}
		if oldestMsgExists {
			t.Error("expected oldest-message alert to be cleared")
		}
		if offlineExists {
			t.Error("expected offline alert to be cleared")
		}
		if confirmExists {
			t.Error("expected offline confirmation to be cleared")
		}
	})

	t.Run("override with Disabled clears alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)
		queueTotalState := buildCanonicalStateID("pmg1", "pmg1-queue-total")
		oldestMessageState := buildCanonicalStateID("pmg1", "pmg1-oldest-message")
		offlineState, offlineAlert := testNewCanonicalAlert("pmg1", canonicalConnectivitySpecID("pmg1"), string(alertspecs.AlertSpecKindConnectivity), "offline")
		queueTotalStorageKey, queueTotalAlert := testNewCanonicalAlert("pmg1", "pmg1-queue-total", string(alertspecs.AlertSpecKindSeverityThreshold), "queue-total")
		oldestMessageStorageKey, oldestMessageAlert := testNewCanonicalAlert("pmg1", "pmg1-oldest-message", string(alertspecs.AlertSpecKindSeverityThreshold), "oldest-message")

		m.mu.Lock()
		m.setActiveAlertNoLock(queueTotalStorageKey, queueTotalAlert)
		m.setActiveAlertNoLock(oldestMessageStorageKey, oldestMessageAlert)
		m.setActiveAlertNoLock(offlineState, offlineAlert)
		m.config.Overrides = map[string]ThresholdConfig{
			"pmg1": {Disabled: true},
		}
		m.mu.Unlock()

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "testpmg",
		}

		m.CheckPMG(pmg)

		m.mu.RLock()
		_, queueExists := testLookupActiveAlert(t, m, queueTotalState)
		_, oldestExists := testLookupActiveAlert(t, m, oldestMessageState)
		_, offlineExists := testLookupActiveAlert(t, m, offlineState)
		confirmExists := testCoreHasIncident(m, "pmg1", canonicalConnectivitySpecID("pmg1"))
		m.mu.RUnlock()

		if queueExists {
			t.Error("expected queue alert to be cleared")
		}
		if oldestExists {
			t.Error("expected oldest-message alert to be cleared")
		}
		if offlineExists {
			t.Error("expected offline alert to be cleared")
		}
		if confirmExists {
			t.Error("expected offline confirmation to be cleared")
		}
	})

	t.Run("DisableAllPMGOffline clears offline alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts["pmg-offline-pmg1"] = &Alert{ID: "pmg-offline-pmg1", Type: "connectivity"}
		m.config.DisableAllPMGOffline = true
		m.mu.Unlock()

		pmg := models.PMGInstance{
			ID:     "pmg1",
			Name:   "testpmg",
			Status: "offline",
		}

		m.CheckPMG(pmg)

		m.mu.RLock()
		_, offlineExists := testLookupActiveAlert(t, m, "pmg-offline-pmg1")
		confirmExists := testCoreHasIncident(m, "pmg1", canonicalConnectivitySpecID("pmg1"))
		m.mu.RUnlock()

		if offlineExists {
			t.Error("expected offline alert to be cleared when DisableAllPMGOffline is true")
		}
		if confirmExists {
			t.Error("expected offline confirmation to be cleared")
		}
	})

	t.Run("checks offline status", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		// Pre-populate confirmation count to bypass waiting period (3 required)
		m.mu.Unlock()

		pmg := models.PMGInstance{
			ID:     "pmg1",
			Name:   "testpmg",
			Status: "offline",
		}

		// Confirmation runs live in the reducer core: drive the
		// preceding observations for real instead of seeding maps.
		m.CheckPMG(pmg)
		m.CheckPMG(pmg)
		m.CheckPMG(pmg)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "pmg-offline-pmg1")
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected offline alert")
		}
		if alert.Type != "offline" {
			t.Errorf("expected offline type, got %s", alert.Type)
		}
	})

	t.Run("checks connection health error", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		// Pre-populate confirmation count to bypass waiting period
		m.mu.Unlock()

		pmg := models.PMGInstance{
			ID:               "pmg1",
			Name:             "testpmg",
			Status:           "online",
			ConnectionHealth: "error",
		}

		// Confirmation runs live in the reducer core: drive the
		// preceding observations for real instead of seeding maps.
		m.CheckPMG(pmg)
		m.CheckPMG(pmg)
		m.CheckPMG(pmg)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "pmg-offline-pmg1")
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected offline alert for connection health error")
		}
	})

	t.Run("checks connection health unhealthy", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		// Pre-populate confirmation count to bypass waiting period
		m.mu.Unlock()

		pmg := models.PMGInstance{
			ID:               "pmg1",
			Name:             "testpmg",
			Status:           "online",
			ConnectionHealth: "unhealthy",
		}

		// Confirmation runs live in the reducer core: drive the
		// preceding observations for real instead of seeding maps.
		m.CheckPMG(pmg)
		m.CheckPMG(pmg)
		m.CheckPMG(pmg)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "pmg-offline-pmg1")
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected offline alert for connection health unhealthy")
		}
	})

	t.Run("normalizes PMG connection health before offline check", func(t *testing.T) {
		m := newTestManager(t)

		m.mu.Lock()
		m.mu.Unlock()

		pmg := models.PMGInstance{
			ID:               "pmg1",
			Name:             "testpmg",
			Status:           "online",
			ConnectionHealth: " UNHEALTHY ",
		}

		// Confirmation runs live in the reducer core: drive the
		// preceding observations for real instead of seeding maps.
		m.CheckPMG(pmg)
		m.CheckPMG(pmg)
		m.CheckPMG(pmg)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "pmg-offline-pmg1")
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected offline alert for normalized PMG connection health")
		}
	})

	t.Run("clears stale PMG metric alerts when connection health is unhealthy", func(t *testing.T) {
		m := newTestManager(t)
		m.ClearActiveAlerts()

		m.mu.Lock()
		m.activeAlerts["pmg1-queue-total"] = &Alert{
			ID:         "pmg1-queue-total",
			Type:       "queue-depth",
			ResourceID: "pmg1",
		}
		m.activeAlerts["pmg1-anomaly-spamIn"] = &Alert{
			ID:         "pmg1-anomaly-spamIn",
			Type:       "anomaly-spamIn",
			ResourceID: "pmg1",
		}
		m.activeAlerts["pmg1-node1-queue-hold"] = &Alert{
			ID:         "pmg1-node1-queue-hold",
			Type:       "queue-hold",
			ResourceID: "pmg1",
		}
		m.mu.Unlock()

		pmg := models.PMGInstance{
			ID:               "pmg1",
			Name:             "testpmg",
			Status:           "online",
			ConnectionHealth: "unhealthy",
		}

		// Confirmation runs live in the reducer core: drive the
		// preceding observations for real instead of seeding maps.
		m.CheckPMG(pmg)
		m.CheckPMG(pmg)
		m.CheckPMG(pmg)

		m.mu.RLock()
		_, queueExists := testLookupActiveAlert(t, m, "pmg1-queue-total")
		_, anomalyExists := testLookupActiveAlert(t, m, "pmg1-anomaly-spamIn")
		_, nodeQueueExists := testLookupActiveAlert(t, m, "pmg1-node1-queue-hold")
		offline := testRequireActiveAlert(t, m, "pmg-offline-pmg1")
		m.mu.RUnlock()

		if queueExists {
			t.Fatal("expected stale queue alert to be cleared while PMG is unhealthy")
		}
		if anomalyExists {
			t.Fatal("expected stale anomaly alert to be cleared while PMG is unhealthy")
		}
		if nodeQueueExists {
			t.Fatal("expected stale per-node queue alert to be cleared while PMG is unhealthy")
		}
		if offline == nil {
			t.Fatal("expected offline alert for unhealthy PMG connection")
		}
	})

	t.Run("clears offline alert when back online", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts["pmg-offline-pmg1"] = &Alert{ID: "pmg-offline-pmg1", Type: "connectivity"}
		m.mu.Unlock()

		pmg := models.PMGInstance{
			ID:               "pmg1",
			Name:             "testpmg",
			Status:           "online",
			ConnectionHealth: "healthy",
		}

		m.CheckPMG(pmg)
		m.mu.RLock()
		_, offlineExistsAfterFirst := testLookupActiveAlert(t, m, "pmg-offline-pmg1")
		recoveryCountAfterFirst := testCoreRecoveryCount(m, "pmg1", canonicalConnectivitySpecID("pmg1"))
		m.mu.RUnlock()
		if !offlineExistsAfterFirst {
			t.Fatal("expected offline alert to remain active until recovery confirmations are satisfied")
		}
		if recoveryCountAfterFirst != 1 {
			t.Fatalf("expected first PMG recovery confirmation to be tracked, got %d", recoveryCountAfterFirst)
		}

		m.CheckPMG(pmg)
		m.mu.RLock()
		_, offlineExistsAfterSecond := testLookupActiveAlert(t, m, "pmg-offline-pmg1")
		recoveryCountAfterSecond := testCoreRecoveryCount(m, "pmg1", canonicalConnectivitySpecID("pmg1"))
		m.mu.RUnlock()
		if !offlineExistsAfterSecond {
			t.Fatal("expected offline alert to remain active after second recovery confirmation")
		}
		if recoveryCountAfterSecond != 2 {
			t.Fatalf("expected second PMG recovery confirmation to be tracked, got %d", recoveryCountAfterSecond)
		}

		m.CheckPMG(pmg)

		m.mu.RLock()
		_, offlineExists := testLookupActiveAlert(t, m, "pmg-offline-pmg1")
		confirmExists := testCoreHasIncident(m, "pmg1", canonicalConnectivitySpecID("pmg1"))
		recoveryExists := testCoreRecoveryCount(m, "pmg1", canonicalConnectivitySpecID("pmg1")) != 0
		m.mu.RUnlock()

		if offlineExists {
			t.Error("expected offline alert to be cleared when back online")
		}
		if confirmExists {
			t.Error("expected offline confirmation to be cleared")
		}
		if recoveryExists {
			t.Error("expected offline recovery confirmations to be cleared")
		}
	})

	t.Run("skips metrics when PMG is offline", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		pmg := models.PMGInstance{
			ID:     "pmg1",
			Name:   "testpmg",
			Status: "offline",
		}

		m.CheckPMG(pmg)

		m.mu.RLock()
		var queueAlertCount int
		for alertID := range m.activeAlerts {
			if strings.Contains(alertID, "pmg1-queue") || strings.Contains(alertID, "pmg1-oldest") {
				queueAlertCount++
			}
		}
		m.mu.RUnlock()

		if queueAlertCount != 0 {
			t.Error("expected no queue alerts when offline")
		}
	})
}

func TestCheckStorageComprehensive(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("returns early when alerts disabled", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.config.Enabled = false
		m.mu.Unlock()

		storage := models.Storage{
			Total:  1000,
			Used:   950,
			Free:   50,
			ID:     "storage1",
			Name:   "teststorage",
			Status: "active",
			Usage:  95.0,
		}

		m.CheckStorage(storage)

		m.mu.RLock()
		alertCount := len(m.activeAlerts)
		m.mu.RUnlock()

		if alertCount != 0 {
			t.Errorf("expected no alerts when disabled, got %d", alertCount)
		}
	})

	t.Run("DisableAllStorage clears existing alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts[canonicalMetricStateID("storage1", "usage")] = &Alert{ID: canonicalMetricStateID("storage1", "usage"), Type: "usage"}
		m.activeAlerts["storage-offline-storage1"] = &Alert{ID: "storage-offline-storage1", Type: "connectivity"}
		m.config.DisableAllStorage = true
		m.mu.Unlock()

		storage := models.Storage{
			ID:     "storage1",
			Name:   "teststorage",
			Status: "active",
		}

		m.CheckStorage(storage)

		m.mu.RLock()
		_, usageExists := testLookupActiveAlert(t, m, canonicalMetricStateID("storage1", "usage"))
		_, offlineExists := testLookupActiveAlert(t, m, "storage-offline-storage1")
		m.mu.RUnlock()

		if usageExists {
			t.Error("expected usage alert to be cleared")
		}
		if offlineExists {
			t.Error("expected offline alert to be cleared")
		}
	})

	t.Run("DisableAllStorage clears canonical-keyed existing alerts", func(t *testing.T) {
		m := newTestManager(t)

		usageAlertID := "storage1-usage"
		canonicalState := buildCanonicalStateID("storage1", "metric-threshold:usage")

		m.mu.Lock()
		m.config.DisableAllStorage = true
		m.setActiveAlertNoLock(canonicalState, &Alert{
			ID:              usageAlertID,
			Type:            "usage",
			ResourceID:      "storage1",
			CanonicalSpecID: "metric-threshold:usage",
			CanonicalKind:   "metric_threshold",
			CanonicalState:  canonicalState,
		})
		m.mu.Unlock()

		m.CheckStorage(models.Storage{ID: "storage1", Name: "teststorage"})

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, usageAlertID)
		m.mu.RUnlock()
		if exists {
			t.Fatal("expected canonical-keyed storage alert to be cleared")
		}
	})

	t.Run("override with Disabled clears alerts", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts[canonicalMetricStateID("storage1", "usage")] = &Alert{ID: canonicalMetricStateID("storage1", "usage"), Type: "usage"}
		m.activeAlerts["storage-offline-storage1"] = &Alert{ID: "storage-offline-storage1", Type: "connectivity"}
		m.config.Overrides = map[string]ThresholdConfig{
			"storage1": {Disabled: true},
		}
		m.mu.Unlock()

		storage := models.Storage{
			ID:     "storage1",
			Name:   "teststorage",
			Status: "active",
		}

		m.CheckStorage(storage)

		m.mu.RLock()
		_, usageExists := testLookupActiveAlert(t, m, canonicalMetricStateID("storage1", "usage"))
		_, offlineExists := testLookupActiveAlert(t, m, "storage-offline-storage1")
		m.mu.RUnlock()

		if usageExists {
			t.Error("expected usage alert to be cleared")
		}
		if offlineExists {
			t.Error("expected offline alert to be cleared")
		}
	})

	t.Run("checks usage threshold", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.StorageDefault = HysteresisThreshold{Trigger: 80.0, Clear: 70.0}
		m.mu.Unlock()

		storage := models.Storage{
			Total:  1000,
			Used:   950,
			Free:   50,
			ID:     "storage1",
			Name:   "teststorage",
			Node:   "node1",
			Status: "active",
			Usage:  95.0,
		}

		m.CheckStorage(storage)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, canonicalMetricStateID("storage1", "usage"))
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected usage alert")
		}
	})

	t.Run("applies override threshold", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.StorageDefault = HysteresisThreshold{Trigger: 80.0, Clear: 70.0}
		overrideThreshold := HysteresisThreshold{Trigger: 99.0, Clear: 95.0}
		m.config.Overrides = map[string]ThresholdConfig{
			"storage1": {Usage: &overrideThreshold},
		}
		m.mu.Unlock()

		storage := models.Storage{
			Total:  1000,
			Used:   950,
			Free:   50,
			ID:     "storage1",
			Name:   "teststorage",
			Status: "active",
			Usage:  95.0, // Below override threshold
		}

		m.CheckStorage(storage)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "storage1-usage")
		m.mu.RUnlock()

		if exists {
			t.Error("expected no alert due to higher override threshold")
		}
	})

	t.Run("skips usage check when offline", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.StorageDefault = HysteresisThreshold{Trigger: 80.0, Clear: 70.0}
		m.mu.Unlock()

		storage := models.Storage{
			Total:  1000,
			Used:   950,
			Free:   50,
			ID:     "storage1",
			Name:   "teststorage",
			Status: "offline",
			Usage:  95.0,
		}

		m.CheckStorage(storage)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "storage1-usage")
		m.mu.RUnlock()

		if exists {
			t.Error("expected no usage alert when offline")
		}
	})

	t.Run("skips usage check when unavailable", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.StorageDefault = HysteresisThreshold{Trigger: 80.0, Clear: 70.0}
		m.mu.Unlock()

		storage := models.Storage{
			Total:  1000,
			Used:   950,
			Free:   50,
			ID:     "storage1",
			Name:   "teststorage",
			Status: "unavailable",
			Usage:  95.0,
		}

		m.CheckStorage(storage)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "storage1-usage")
		m.mu.RUnlock()

		if exists {
			t.Error("expected no usage alert when unavailable")
		}
	})

	t.Run("checks offline status", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		// Pre-populate confirmation count (requires 2)
		m.mu.Unlock()

		storage := models.Storage{
			ID:     "storage1",
			Name:   "teststorage",
			Status: "offline",
		}

		// Confirmation runs live in the reducer core: drive the
		// preceding observations for real instead of seeding maps.
		m.CheckStorage(storage)
		m.CheckStorage(storage)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "storage-offline-storage1")
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected offline alert")
		}
	})

	t.Run("checks unavailable status", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		// Pre-populate confirmation count (requires 2)
		m.mu.Unlock()

		storage := models.Storage{
			ID:     "storage1",
			Name:   "teststorage",
			Status: "unavailable",
		}

		// Confirmation runs live in the reducer core: drive the
		// preceding observations for real instead of seeding maps.
		m.CheckStorage(storage)
		m.CheckStorage(storage)

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "storage-offline-storage1")
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected offline alert for unavailable status")
		}
	})

	t.Run("clears offline alert when back online", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts["storage-offline-storage1"] = &Alert{ID: "storage-offline-storage1", Type: "connectivity"}
		m.mu.Unlock()

		storage := models.Storage{
			ID:     "storage1",
			Name:   "teststorage",
			Status: "active",
		}

		m.CheckStorage(storage)
		m.mu.RLock()
		_, offlineExistsAfterFirst := testLookupActiveAlert(t, m, "storage-offline-storage1")
		recoveryCountAfterFirst := testCoreRecoveryCount(m, "storage1", canonicalConnectivitySpecID("storage1"))
		m.mu.RUnlock()
		if !offlineExistsAfterFirst {
			t.Fatal("expected offline alert to remain active until recovery confirmations are satisfied")
		}
		if recoveryCountAfterFirst != 1 {
			t.Fatalf("expected first storage recovery confirmation to be tracked, got %d", recoveryCountAfterFirst)
		}

		m.CheckStorage(storage)

		m.mu.RLock()
		_, offlineExists := testLookupActiveAlert(t, m, "storage-offline-storage1")
		confirmExists := testCoreHasIncident(m, "storage1", canonicalConnectivitySpecID("storage1"))
		recoveryExists := testCoreRecoveryCount(m, "storage1", canonicalConnectivitySpecID("storage1")) != 0
		m.mu.RUnlock()

		if offlineExists {
			t.Error("expected offline alert to be cleared when back online")
		}
		if confirmExists {
			t.Error("expected offline confirmation to be cleared")
		}
		if recoveryExists {
			t.Error("expected offline recovery confirmations to be cleared")
		}
	})

	t.Run("skips usage check when usage is zero", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		m.mu.Lock()
		m.config.TimeThresholds = map[string]int{}
		m.config.StorageDefault = HysteresisThreshold{Trigger: 80.0, Clear: 70.0}
		m.mu.Unlock()

		storage := models.Storage{
			ID:     "storage1",
			Name:   "teststorage",
			Status: "active",
			Usage:  0, // No usage data
		}

		m.CheckStorage(storage)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "storage1-usage")
		m.mu.RUnlock()

		if exists {
			t.Error("expected no usage alert when usage is zero")
		}
	})
}

func TestSyncStorageAlertsForInstance(t *testing.T) {
	t.Parallel()
	t.Run("clears missing storage alerts while preserving other alert types", func(t *testing.T) {
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts["inst1-node1-old-usage"] = &Alert{
			ID:         "inst1-node1-old-usage",
			Type:       "usage",
			ResourceID: "inst1-node1-old",
			Instance:   "inst1",
			Metadata: map[string]interface{}{
				"resourceType": "Storage",
			},
		}
		m.activeAlerts["storage-offline-inst1-node1-old"] = &Alert{
			ID:         "storage-offline-inst1-node1-old",
			Type:       "offline",
			ResourceID: "inst1-node1-old",
			Instance:   "inst1",
			Metadata: map[string]interface{}{
				"resourceType": "storage",
			},
		}
		m.activeAlerts["zfs-device-inst1-node1-old-sda"] = &Alert{
			ID:         "zfs-device-inst1-node1-old-sda",
			Type:       "zfs-device",
			ResourceID: "inst1-node1-old",
			Instance:   "inst1",
		}
		m.activeAlerts["inst1:vm:100-cpu"] = &Alert{
			ID:         "inst1:vm:100-cpu",
			Type:       "cpu",
			ResourceID: "inst1:vm:100",
			Instance:   "inst1",
			Metadata: map[string]interface{}{
				"resourceType": "VM",
			},
		}
		m.mu.Unlock()

		m.SyncStorageAlertsForInstance("inst1", []models.Storage{
			{
				ID:       "inst1-node1-new",
				Name:     "new-storage",
				Instance: "inst1",
			},
		})

		m.mu.RLock()
		defer m.mu.RUnlock()

		if _, exists := m.activeAlerts["inst1-node1-old-usage"]; exists {
			t.Fatal("expected stale storage usage alert to be cleared")
		}
		if _, exists := m.activeAlerts["storage-offline-inst1-node1-old"]; exists {
			t.Fatal("expected stale storage offline alert to be cleared")
		}
		if _, exists := m.activeAlerts["zfs-device-inst1-node1-old-sda"]; exists {
			t.Fatal("expected stale zfs device alert to be cleared")
		}
		if _, exists := m.activeAlerts["inst1:vm:100-cpu"]; !exists {
			t.Fatal("expected non-storage alert to be preserved")
		}
	})

	t.Run("preserves current storage and zfs device alerts", func(t *testing.T) {
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts["inst1-node1-rpool-usage"] = &Alert{
			ID:         "inst1-node1-rpool-usage",
			Type:       "usage",
			ResourceID: "inst1-node1-rpool",
			Instance:   "inst1",
			Metadata: map[string]interface{}{
				"resourceType": "Storage",
			},
		}
		m.activeAlerts["storage-offline-inst1-node1-rpool"] = &Alert{
			ID:         "storage-offline-inst1-node1-rpool",
			Type:       "offline",
			ResourceID: "inst1-node1-rpool",
			Instance:   "inst1",
			Metadata: map[string]interface{}{
				"resourceType": "storage",
			},
		}
		m.activeAlerts["zfs-device-inst1-node1-rpool-sda"] = &Alert{
			ID:         "zfs-device-inst1-node1-rpool-sda",
			Type:       "zfs-device",
			ResourceID: "inst1-node1-rpool",
			Instance:   "inst1",
		}
		m.mu.Unlock()

		m.SyncStorageAlertsForInstance("inst1", []models.Storage{
			{
				ID:       "inst1-node1-rpool",
				Name:     "rpool",
				Instance: "inst1",
				ZFSPool: &models.ZFSPool{
					Name: "rpool",
					Devices: []models.ZFSDevice{
						{Name: "sda", State: "ONLINE"},
					},
				},
			},
		})

		m.mu.RLock()
		defer m.mu.RUnlock()

		if _, exists := m.activeAlerts["inst1-node1-rpool-usage"]; !exists {
			t.Fatal("expected current storage usage alert to remain active")
		}
		if _, exists := m.activeAlerts["storage-offline-inst1-node1-rpool"]; !exists {
			t.Fatal("expected current storage offline alert to remain active")
		}
		if _, exists := m.activeAlerts["zfs-device-inst1-node1-rpool-sda"]; !exists {
			t.Fatal("expected current zfs device alert to remain active")
		}
	})

	t.Run("preserves alerts keyed under ceph alias ids", func(t *testing.T) {
		m := newTestManager(t)

		m.mu.Lock()
		m.activeAlerts["agent:pve1-ceph-pool-data-usage"] = &Alert{
			ID:         "agent:pve1-ceph-pool-data-usage",
			Type:       "usage",
			ResourceID: "agent:pve1-ceph-pool-data",
			Instance:   "pve1",
			Metadata: map[string]interface{}{
				"resourceType": "Storage",
			},
		}
		m.mu.Unlock()

		// The current inventory lists the pool under its canonical id but
		// carries the agent-sourced id as an alias.
		m.SyncStorageAlertsForInstance("pve1", []models.Storage{
			{
				ID:       "pve1-ceph-pool-data",
				Name:     "ceph-pool-data",
				Instance: "pve1",
				AliasIDs: []string{"agent:pve1-ceph-pool-data"},
			},
		})

		m.mu.RLock()
		defer m.mu.RUnlock()

		if _, exists := m.activeAlerts["agent:pve1-ceph-pool-data-usage"]; !exists {
			t.Fatal("expected alias-keyed ceph storage alert to be preserved")
		}
	})

	t.Run("never clears ceph pool alerts absent from the storage inventory", func(t *testing.T) {
		m := newTestManager(t)

		m.mu.Lock()
		// A ceph pool usage alert (raised by the separate Ceph poll path). Ceph
		// pools are not part of the storage inventory passed to the sweep, so
		// without the guard this would be cleared here and re-raised by the Ceph
		// poll every cycle (flapping).
		m.activeAlerts["pve1-ceph-pool-data-usage"] = &Alert{
			ID:         "pve1-ceph-pool-data-usage",
			Type:       "usage",
			ResourceID: "pve1-ceph-pool-data",
			Instance:   "pve1",
			Metadata: map[string]interface{}{
				"resourceType": "storage",
			},
		}
		m.mu.Unlock()

		// Inventory has a different, unrelated storage; the ceph pool is absent.
		m.SyncStorageAlertsForInstance("pve1", []models.Storage{
			{ID: "pve1-node1-local", Name: "local", Instance: "pve1"},
		})

		m.mu.RLock()
		defer m.mu.RUnlock()

		if _, exists := m.activeAlerts["pve1-ceph-pool-data-usage"]; !exists {
			t.Fatal("expected ceph pool alert to be preserved (managed by the ceph poll path, not this sweep)")
		}
	})

	t.Run("preserves zfs alerts with composite spec resource ids", func(t *testing.T) {
		m := newTestManager(t)

		m.mu.Lock()
		// ZFS health assessment alerts carry a composite spec resource ID
		// (storage.ID + "/zfs-pool:<name>") because the alert's ResourceID
		// is set from params.Spec.ResourceID, not the plain storage.ID.
		// Without prefix matching these would be cleared every poll cycle,
		// causing alert flapping.
		poolStateKey := "inst1-node1-rpool/zfs-pool:rpool::inst1-node1-rpool/zfs-pool:rpool-state"
		m.activeAlerts[poolStateKey] = &Alert{
			ID:             poolStateKey,
			Type:           "zfs-pool-state",
			ResourceID:     "inst1-node1-rpool/zfs-pool:rpool",
			Instance:       "inst1",
			CanonicalState: poolStateKey,
		}
		poolErrorsKey := "inst1-node1-rpool/zfs-pool:rpool::inst1-node1-rpool/zfs-pool:rpool-errors"
		m.activeAlerts[poolErrorsKey] = &Alert{
			ID:             poolErrorsKey,
			Type:           "zfs-pool-errors",
			ResourceID:     "inst1-node1-rpool/zfs-pool:rpool",
			Instance:       "inst1",
			CanonicalState: poolErrorsKey,
		}
		deviceKey := "inst1-node1-rpool/zfs-pool:rpool/device:sda::inst1-node1-rpool/zfs-pool:rpool/device:sda-health"
		m.activeAlerts[deviceKey] = &Alert{
			ID:             deviceKey,
			Type:           "zfs-device",
			ResourceID:     "inst1-node1-rpool/zfs-pool:rpool/device:sda",
			Instance:       "inst1",
			CanonicalState: deviceKey,
		}
		m.mu.Unlock()

		m.SyncStorageAlertsForInstance("inst1", []models.Storage{
			{
				ID:       "inst1-node1-rpool",
				Name:     "rpool",
				Instance: "inst1",
				ZFSPool: &models.ZFSPool{
					Name: "rpool",
					Devices: []models.ZFSDevice{
						{Name: "sda", State: "ONLINE"},
					},
				},
			},
		})

		m.mu.RLock()
		defer m.mu.RUnlock()

		if _, exists := m.activeAlerts[poolStateKey]; !exists {
			t.Fatal("expected zfs-pool-state alert with composite resource ID to be preserved")
		}
		if _, exists := m.activeAlerts[poolErrorsKey]; !exists {
			t.Fatal("expected zfs-pool-errors alert with composite resource ID to be preserved")
		}
		if _, exists := m.activeAlerts[deviceKey]; !exists {
			t.Fatal("expected zfs-device alert with composite resource ID to be preserved")
		}
	})

	t.Run("clears zfs alerts when storage is removed", func(t *testing.T) {
		m := newTestManager(t)

		m.mu.Lock()
		poolErrorsKey := "inst1-node1-gonepool/zfs-pool:gone::inst1-node1-gonepool/zfs-pool:gone-errors"
		m.activeAlerts[poolErrorsKey] = &Alert{
			ID:             poolErrorsKey,
			Type:           "zfs-pool-errors",
			ResourceID:     "inst1-node1-gonepool/zfs-pool:gone",
			Instance:       "inst1",
			CanonicalState: poolErrorsKey,
		}
		m.mu.Unlock()

		m.SyncStorageAlertsForInstance("inst1", []models.Storage{
			{ID: "inst1-node1-rpool", Name: "rpool", Instance: "inst1"},
		})

		m.mu.RLock()
		defer m.mu.RUnlock()

		if _, exists := m.activeAlerts[poolErrorsKey]; exists {
			t.Fatal("expected zfs-pool-errors alert for removed storage to be cleared")
		}
	})
}

func TestDispatchAlert(t *testing.T) {
	t.Parallel()
	// t.Parallel()

	t.Run("returns false when onAlert is nil", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		alert := &Alert{
			ID:   "test-alert",
			Type: "cpu",
		}

		result := m.dispatchAlert(alert, false)

		if result {
			t.Error("expected false when onAlert callback is nil")
		}
	})

	t.Run("returns false when alert is nil", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		called := false
		m.SetAlertCallback(func(a *Alert) {
			called = true
		})

		result := m.dispatchAlert(nil, false)

		if result {
			t.Error("expected false when alert is nil")
		}
		if called {
			t.Error("callback should not be called for nil alert")
		}
	})

	t.Run("returns false when activation state is pending", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		called := false
		m.SetAlertCallback(func(a *Alert) {
			called = true
		})

		m.mu.Lock()
		m.config.ActivationState = ActivationPending
		m.mu.Unlock()

		alert := &Alert{
			ID:   "test-alert",
			Type: "cpu",
		}

		result := m.dispatchAlert(alert, false)

		if result {
			t.Error("expected false when activation is pending")
		}
		if called {
			t.Error("callback should not be called when pending")
		}
	})

	t.Run("returns false when activation state is snoozed", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		called := false
		m.SetAlertCallback(func(a *Alert) {
			called = true
		})

		m.mu.Lock()
		m.config.ActivationState = ActivationSnoozed
		m.mu.Unlock()

		alert := &Alert{
			ID:   "test-alert",
			Type: "cpu",
		}

		result := m.dispatchAlert(alert, false)

		if result {
			t.Error("expected false when activation is snoozed")
		}
		if called {
			t.Error("callback should not be called when snoozed")
		}
	})

	t.Run("returns false for monitor-only alert", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		called := false
		m.SetAlertCallback(func(a *Alert) {
			called = true
		})

		m.mu.Lock()
		m.config.ActivationState = ActivationActive
		m.mu.Unlock()

		alert := &Alert{
			ID:       "test-alert",
			Type:     "cpu",
			Metadata: map[string]interface{}{"monitorOnly": true},
		}

		result := m.dispatchAlert(alert, false)

		if result {
			t.Error("expected false for monitor-only alert")
		}
		if called {
			t.Error("callback should not be called for monitor-only alert")
		}
	})

	t.Run("dispatches synchronously when async is false", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		var receivedAlert *Alert
		m.SetAlertCallback(func(a *Alert) {
			receivedAlert = a
		})

		m.mu.Lock()
		m.config.ActivationState = ActivationActive
		m.mu.Unlock()

		alert := &Alert{
			ID:           "test-alert",
			Type:         "cpu",
			ResourceName: "testvm",
		}

		result := m.dispatchAlert(alert, false)

		if !result {
			t.Error("expected true for successful dispatch")
		}
		if receivedAlert == nil {
			t.Fatal("callback should have been called")
		}
		if receivedAlert.ID != alert.ID {
			t.Error("alert ID should match")
		}
	})

	t.Run("records last notified when dispatch succeeds", func(t *testing.T) {
		m := newTestManager(t)

		var receivedAlert *Alert
		m.SetAlertCallback(func(a *Alert) {
			receivedAlert = a
		})

		m.mu.Lock()
		m.config.ActivationState = ActivationActive
		m.mu.Unlock()

		alert := &Alert{
			ID:           "test-alert",
			Type:         "powered-off",
			ResourceName: "testvm",
		}

		if !m.dispatchAlert(alert, false) {
			t.Fatal("expected dispatch to succeed")
		}
		if alert.LastNotified == nil {
			t.Fatal("expected dispatched alert to record LastNotified")
		}
		if receivedAlert == nil || receivedAlert.LastNotified == nil {
			t.Fatal("expected dispatched clone to include LastNotified")
		}
		if !receivedAlert.LastNotified.Equal(*alert.LastNotified) {
			t.Fatalf("clone LastNotified = %v, want %v", receivedAlert.LastNotified, alert.LastNotified)
		}
	})

	t.Run("records last notified on active alert when dispatched clone succeeds", func(t *testing.T) {
		m := newTestManager(t)

		m.SetAlertCallback(func(a *Alert) {})

		m.mu.Lock()
		m.config.ActivationState = ActivationActive
		active := &Alert{
			ID:           "test-alert",
			Type:         "cpu",
			ResourceName: "testvm",
		}
		m.setActiveAlertNoLock(active.ID, active)
		m.mu.Unlock()

		dispatched := active.Clone()
		if dispatched == nil {
			t.Fatal("expected alert clone")
		}

		if !m.dispatchAlert(dispatched, false) {
			t.Fatal("expected dispatch to succeed")
		}
		if dispatched.LastNotified == nil {
			t.Fatal("expected dispatched clone to record LastNotified")
		}

		m.mu.RLock()
		stored, exists := m.getActiveAlertNoLock(active.ID)
		m.mu.RUnlock()
		if !exists || stored == nil {
			t.Fatalf("expected active alert %s to remain stored", active.ID)
		}
		if stored.LastNotified == nil {
			t.Fatal("expected active alert to record LastNotified")
		}
		if !stored.LastNotified.Equal(*dispatched.LastNotified) {
			t.Fatalf("active LastNotified = %v, want %v", stored.LastNotified, dispatched.LastNotified)
		}
	})

	t.Run("dispatches asynchronously when async is true", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		var receivedAlert *Alert
		done := make(chan struct{})
		m.SetAlertCallback(func(a *Alert) {
			receivedAlert = a
			close(done)
		})

		m.mu.Lock()
		m.config.ActivationState = ActivationActive
		m.mu.Unlock()

		alert := &Alert{
			ID:           "test-alert",
			Type:         "cpu",
			ResourceName: "testvm",
		}

		result := m.dispatchAlert(alert, true)

		if !result {
			t.Error("expected true for successful dispatch")
		}

		// Wait for async callback
		select {
		case <-done:
			// Success
		case <-time.After(time.Second):
			t.Fatal("async callback not called within timeout")
		}

		if receivedAlert == nil {
			t.Fatal("callback should have been called")
		}
		if receivedAlert.ID != alert.ID {
			t.Error("alert ID should match")
		}
	})

	t.Run("clones alert before dispatch", func(t *testing.T) {
		// t.Parallel()
		m := newTestManager(t)

		var receivedAlert *Alert
		m.SetAlertCallback(func(a *Alert) {
			receivedAlert = a
		})

		m.mu.Lock()
		m.config.ActivationState = ActivationActive
		m.mu.Unlock()

		alert := &Alert{
			ID:           "test-alert",
			Type:         "cpu",
			ResourceName: "testvm",
		}

		m.dispatchAlert(alert, false)

		if receivedAlert == alert {
			t.Error("alert should be cloned, not passed directly")
		}
	})
}

func TestPreserveAlertState(t *testing.T) {
	t.Parallel()
	t.Run("nil updated alert is handled", func(t *testing.T) {
		m := newTestManager(t)
		// Should not panic
		m.preserveAlertState("test-id", nil)
	})

	t.Run("preserves state from existing alert", func(t *testing.T) {
		m := newTestManager(t)

		ackTime := time.Now().Add(-30 * time.Minute)
		existing := &Alert{
			ID:              "test-alert",
			Type:            "cpu",
			StartTime:       time.Now().Add(-1 * time.Hour),
			Acknowledged:    true,
			AckUser:         "testuser",
			AckTime:         &ackTime,
			LastEscalation:  2,
			EscalationTimes: []time.Time{time.Now().Add(-25 * time.Minute)},
		}

		m.mu.Lock()
		m.activeAlerts["test-alert"] = existing
		m.mu.Unlock()

		updated := &Alert{
			ID:        "test-alert",
			Type:      "cpu",
			StartTime: time.Now(), // Different start time
		}

		m.preserveAlertState("test-alert", updated)

		if !updated.StartTime.Equal(existing.StartTime) {
			t.Error("StartTime should be preserved from existing alert")
		}
		if !updated.Acknowledged {
			t.Error("Acknowledged should be preserved")
		}
		if updated.AckUser != "testuser" {
			t.Errorf("AckUser should be preserved, got %s", updated.AckUser)
		}
		if updated.AckTime == nil || !updated.AckTime.Equal(ackTime) {
			t.Error("AckTime should be preserved")
		}
		if updated.LastEscalation != 2 {
			t.Error("LastEscalation should be preserved")
		}
		if len(updated.EscalationTimes) != 1 {
			t.Error("EscalationTimes should be preserved")
		}
	})

	t.Run("falls back to ackState for new alert", func(t *testing.T) {
		m := newTestManager(t)

		ackTime := time.Now().Add(-15 * time.Minute)
		m.mu.Lock()
		m.ackState["test-alert"] = ackRecord{
			acknowledged: true,
			user:         "fallbackuser",
			time:         ackTime,
		}
		m.mu.Unlock()

		updated := &Alert{
			ID:        "test-alert",
			Type:      "cpu",
			StartTime: time.Now(),
		}

		m.preserveAlertState("test-alert", updated)

		if !updated.Acknowledged {
			t.Error("Acknowledged should be set from ackState")
		}
		if updated.AckUser != "fallbackuser" {
			t.Errorf("AckUser should be from ackState, got %s", updated.AckUser)
		}
		if updated.AckTime == nil || !updated.AckTime.Equal(ackTime) {
			t.Error("AckTime should be from ackState")
		}
	})

	t.Run("no state to preserve for new alert", func(t *testing.T) {
		m := newTestManager(t)

		startTime := time.Now()
		updated := &Alert{
			ID:        "new-alert",
			Type:      "cpu",
			StartTime: startTime,
		}

		m.preserveAlertState("new-alert", updated)

		if !updated.StartTime.Equal(startTime) {
			t.Error("StartTime should remain unchanged for new alert")
		}
		if updated.Acknowledged {
			t.Error("Acknowledged should remain false for new alert")
		}
	})
}

func TestCheckPMGQuarantineBacklog(t *testing.T) {
	t.Parallel()
	spamQuarantineState := buildCanonicalStateID("pmg1", "pmg1-quarantine-spam")
	virusQuarantineState := buildCanonicalStateID("pmg1", "pmg1-quarantine-virus")

	t.Run("nil quarantine preserves alerts", func(t *testing.T) {
		m := newTestManager(t)

		// Create an existing quarantine alert
		m.mu.Lock()
		m.activeAlerts[spamQuarantineState] = &Alert{
			ID:   spamQuarantineState,
			Type: "quarantine-spam",
		}
		m.activeAlerts[virusQuarantineState] = &Alert{
			ID:   virusQuarantineState,
			Type: "quarantine-virus",
		}
		m.mu.Unlock()

		pmg := models.PMGInstance{
			ID:         "pmg1",
			Name:       "pmg-server",
			Host:       "pmg.example.com",
			Quarantine: nil,
		}

		m.checkPMGQuarantineBacklog(pmg, PMGThresholdConfig{})

		m.mu.RLock()
		_, spamExists := testLookupActiveAlert(t, m, spamQuarantineState)
		_, virusExists := testLookupActiveAlert(t, m, virusQuarantineState)
		m.mu.RUnlock()

		if !spamExists {
			t.Error("spam alert must be preserved when quarantine is nil")
		}
		if !virusExists {
			t.Error("virus alert must be preserved when quarantine is nil")
		}
	})

	t.Run("warning threshold triggers alert", func(t *testing.T) {
		m := newTestManager(t)
		m.ClearActiveAlerts()
		m.mu.Lock()
		m.pmgQuarantineHistory = make(map[string][]pmgQuarantineSnapshot)
		m.config.ActivationState = ActivationActive
		m.mu.Unlock()

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "pmg-server",
			Host: "pmg.example.com",
			Quarantine: &models.PMGQuarantineTotals{
				Spam:  2500, // Above warning threshold
				Virus: 100,
			},
		}

		thresholds := PMGThresholdConfig{
			QuarantineSpamWarn:      2000,
			QuarantineSpamCritical:  5000,
			QuarantineVirusWarn:     2000,
			QuarantineVirusCritical: 5000,
		}

		m.checkPMGQuarantineBacklog(pmg, thresholds)

		m.mu.RLock()
		alert, exists := testLookupActiveAlert(t, m, spamQuarantineState)
		m.mu.RUnlock()

		if !exists {
			t.Fatal("spam quarantine warning alert should be created")
		}
		if alert.Level != AlertLevelWarning {
			t.Errorf("alert level should be warning, got %s", alert.Level)
		}
	})

	t.Run("critical threshold triggers alert", func(t *testing.T) {
		m := newTestManager(t)
		m.ClearActiveAlerts()
		m.mu.Lock()
		m.pmgQuarantineHistory = make(map[string][]pmgQuarantineSnapshot)
		m.config.ActivationState = ActivationActive
		m.mu.Unlock()

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "pmg-server",
			Host: "pmg.example.com",
			Quarantine: &models.PMGQuarantineTotals{
				Spam:  6000, // Above critical threshold
				Virus: 100,
			},
		}

		thresholds := PMGThresholdConfig{
			QuarantineSpamWarn:      2000,
			QuarantineSpamCritical:  5000,
			QuarantineVirusWarn:     2000,
			QuarantineVirusCritical: 5000,
		}

		m.checkPMGQuarantineBacklog(pmg, thresholds)

		m.mu.RLock()
		alert, exists := testLookupActiveAlert(t, m, spamQuarantineState)
		m.mu.RUnlock()

		if !exists {
			t.Fatal("spam quarantine critical alert should be created")
		}
		if alert.Level != AlertLevelCritical {
			t.Errorf("alert level should be critical, got %s", alert.Level)
		}
	})

	t.Run("below threshold clears alert", func(t *testing.T) {
		m := newTestManager(t)
		m.ClearActiveAlerts()
		m.mu.Lock()
		m.pmgQuarantineHistory = make(map[string][]pmgQuarantineSnapshot)
		m.activeAlerts[spamQuarantineState] = &Alert{
			ID:    spamQuarantineState,
			Type:  "quarantine-spam",
			Level: AlertLevelWarning,
		}
		m.mu.Unlock()

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "pmg-server",
			Host: "pmg.example.com",
			Quarantine: &models.PMGQuarantineTotals{
				Spam:  500, // Below warning threshold
				Virus: 100,
			},
		}

		thresholds := PMGThresholdConfig{
			QuarantineSpamWarn:     2000,
			QuarantineSpamCritical: 5000,
		}

		m.checkPMGQuarantineBacklog(pmg, thresholds)

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, spamQuarantineState)
		m.mu.RUnlock()

		if exists {
			t.Error("spam quarantine alert should be cleared when below threshold")
		}
	})

	t.Run("growth rate triggers warning alert", func(t *testing.T) {
		m := newTestManager(t)
		m.ClearActiveAlerts()
		m.mu.Lock()
		m.config.ActivationState = ActivationActive
		// Set up history from ~2 hours ago
		m.pmgQuarantineHistory = map[string][]pmgQuarantineSnapshot{
			"pmg1": {
				{
					Spam:      1000,
					Virus:     100,
					Timestamp: time.Now().Add(-2 * time.Hour),
				},
			},
		}
		m.mu.Unlock()

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "pmg-server",
			Host: "pmg.example.com",
			Quarantine: &models.PMGQuarantineTotals{
				Spam:  1500, // 50% growth (500 messages)
				Virus: 100,
			},
		}

		thresholds := PMGThresholdConfig{
			QuarantineSpamWarn:      10000, // High absolute threshold (won't trigger)
			QuarantineSpamCritical:  20000,
			QuarantineGrowthWarnPct: 25,  // 25% growth warning
			QuarantineGrowthWarnMin: 250, // Minimum 250 messages
			QuarantineGrowthCritPct: 50,  // 50% growth critical
			QuarantineGrowthCritMin: 500, // Minimum 500 messages
		}

		m.checkPMGQuarantineBacklog(pmg, thresholds)

		m.mu.RLock()
		alert, exists := testLookupActiveAlert(t, m, spamQuarantineState)
		m.mu.RUnlock()

		if !exists {
			t.Fatal("spam quarantine growth alert should be created")
		}
		if alert.Level != AlertLevelCritical {
			t.Errorf("alert level should be critical due to 50%% growth + 500 messages, got %s", alert.Level)
		}
	})

	t.Run("updates existing alert", func(t *testing.T) {
		m := newTestManager(t)
		m.ClearActiveAlerts()
		m.mu.Lock()
		m.pmgQuarantineHistory = make(map[string][]pmgQuarantineSnapshot)
		m.config.ActivationState = ActivationActive
		m.activeAlerts[spamQuarantineState] = &Alert{
			ID:        spamQuarantineState,
			Type:      "quarantine-spam",
			Level:     AlertLevelWarning,
			Value:     2500,
			Threshold: 2000,
			LastSeen:  time.Now().Add(-5 * time.Minute),
		}
		m.mu.Unlock()

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "pmg-server",
			Host: "pmg.example.com",
			Quarantine: &models.PMGQuarantineTotals{
				Spam:  3000, // Higher spam count
				Virus: 100,
			},
		}

		thresholds := PMGThresholdConfig{
			QuarantineSpamWarn:     2000,
			QuarantineSpamCritical: 5000,
		}

		m.checkPMGQuarantineBacklog(pmg, thresholds)

		m.mu.RLock()
		alert, exists := testLookupActiveAlert(t, m, spamQuarantineState)
		m.mu.RUnlock()

		if !exists {
			t.Fatal("spam quarantine alert should still exist")
		}
		if alert.Value != 3000 {
			t.Errorf("alert value should be updated to 3000, got %.0f", alert.Value)
		}
	})

	t.Run("virus quarantine alert", func(t *testing.T) {
		m := newTestManager(t)
		m.ClearActiveAlerts()
		m.mu.Lock()
		m.pmgQuarantineHistory = make(map[string][]pmgQuarantineSnapshot)
		m.config.ActivationState = ActivationActive
		m.mu.Unlock()

		pmg := models.PMGInstance{
			ID:   "pmg1",
			Name: "pmg-server",
			Host: "pmg.example.com",
			Quarantine: &models.PMGQuarantineTotals{
				Spam:  100,
				Virus: 3000, // Above virus warning threshold
			},
		}

		thresholds := PMGThresholdConfig{
			QuarantineSpamWarn:      2000,
			QuarantineSpamCritical:  5000,
			QuarantineVirusWarn:     2000,
			QuarantineVirusCritical: 5000,
		}

		m.checkPMGQuarantineBacklog(pmg, thresholds)

		m.mu.RLock()
		alert, exists := testLookupActiveAlert(t, m, virusQuarantineState)
		m.mu.RUnlock()

		if !exists {
			t.Fatal("virus quarantine warning alert should be created")
		}
		if alert.Level != AlertLevelWarning {
			t.Errorf("alert level should be warning, got %s", alert.Level)
		}
	})
}

func TestCheckPMGAnomalies(t *testing.T) {
	t.Parallel()
	buildTracker := func(start time.Time, samples int, spamIn float64) *pmgAnomalyTracker {
		tracker := &pmgAnomalyTracker{
			Samples:        make([]pmgMailMetricSample, 0, samples),
			LastSampleTime: start.Add(time.Duration(samples-1) * time.Hour),
			SampleCount:    samples,
		}
		for i := 0; i < samples; i++ {
			tracker.Samples = append(tracker.Samples, pmgMailMetricSample{
				SpamIn:    spamIn,
				SpamOut:   10,
				VirusIn:   1,
				VirusOut:  1,
				Timestamp: start.Add(time.Duration(i) * time.Hour),
			})
		}
		return tracker
	}

	t.Run("requires second anomalous sample before alerting", func(t *testing.T) {
		m := newTestManager(t)
		base := time.Now().Add(-13 * time.Hour)

		m.mu.Lock()
		m.pmgAnomalyTrackers["pmg1"] = buildTracker(base, 12, 100)
		m.mu.Unlock()

		first := models.PMGInstance{
			ID:   "pmg1",
			Name: "pmg-server",
			Host: "pmg.example.com",
			MailCount: []models.PMGMailCountPoint{
				{Timestamp: base.Add(12 * time.Hour), SpamIn: 420},
			},
		}
		m.checkPMGAnomalies(first, PMGThresholdConfig{})

		m.mu.RLock()
		_, alertExists := testLookupActiveAlert(t, m, "pmg1-anomaly-spamIn")
		pendingExists := testCoreIsPending(m, "pmg1", "pmg1-anomaly-spamIn")
		m.mu.RUnlock()

		if alertExists {
			t.Fatal("expected no anomaly alert on first anomalous sample")
		}
		if !pendingExists {
			t.Fatal("expected pending anomaly confirmation after first anomalous sample")
		}

		second := models.PMGInstance{
			ID:   "pmg1",
			Name: "pmg-server",
			Host: "pmg.example.com",
			MailCount: []models.PMGMailCountPoint{
				{Timestamp: base.Add(13 * time.Hour), SpamIn: 430},
			},
		}
		m.checkPMGAnomalies(second, PMGThresholdConfig{})

		m.mu.RLock()
		alert := testRequireActiveAlert(t, m, "pmg1-anomaly-spamIn")
		pendingExists = testCoreIsPending(m, "pmg1", "pmg1-anomaly-spamIn")
		m.mu.RUnlock()

		if alert == nil {
			t.Fatal("expected anomaly alert after second anomalous sample")
		}
		if alert.Level != AlertLevelCritical {
			t.Fatalf("expected critical anomaly alert, got %s", alert.Level)
		}
		if pendingExists {
			t.Fatal("expected pending anomaly confirmation to be cleared after alert activation")
		}
	})

	t.Run("normal sample clears pending confirmation", func(t *testing.T) {
		m := newTestManager(t)
		base := time.Now().Add(-13 * time.Hour)

		m.mu.Lock()
		m.pmgAnomalyTrackers["pmg1"] = buildTracker(base, 12, 100)
		m.mu.Unlock()

		m.checkPMGAnomalies(models.PMGInstance{
			ID:   "pmg1",
			Name: "pmg-server",
			Host: "pmg.example.com",
			MailCount: []models.PMGMailCountPoint{
				{Timestamp: base.Add(12 * time.Hour), SpamIn: 420},
			},
		}, PMGThresholdConfig{})

		m.checkPMGAnomalies(models.PMGInstance{
			ID:   "pmg1",
			Name: "pmg-server",
			Host: "pmg.example.com",
			MailCount: []models.PMGMailCountPoint{
				{Timestamp: base.Add(13 * time.Hour), SpamIn: 100},
			},
		}, PMGThresholdConfig{})

		m.mu.RLock()
		_, alertExists := testLookupActiveAlert(t, m, "pmg1-anomaly-spamIn")
		pendingExists := testCoreIsPending(m, "pmg1", "pmg1-anomaly-spamIn")
		m.mu.RUnlock()

		if alertExists {
			t.Fatal("expected no anomaly alert after a normal second sample")
		}
		if pendingExists {
			t.Fatal("expected pending anomaly confirmation to be cleared by a normal sample")
		}
	})

	t.Run("data gap resets anomaly warmup history", func(t *testing.T) {
		m := newTestManager(t)
		base := time.Now().Add(-16 * time.Hour)

		m.mu.Lock()
		m.pmgAnomalyTrackers["pmg1"] = buildTracker(base, 12, 100)
		m.mu.Unlock()

		m.checkPMGAnomalies(models.PMGInstance{
			ID:   "pmg1",
			Name: "pmg-server",
			Host: "pmg.example.com",
			MailCount: []models.PMGMailCountPoint{
				{Timestamp: base.Add(15 * time.Hour), SpamIn: 420},
			},
		}, PMGThresholdConfig{})

		m.mu.RLock()
		tracker := m.pmgAnomalyTrackers["pmg1"]
		_, alertExists := testLookupActiveAlert(t, m, "pmg1-anomaly-spamIn")
		pendingExists := testCoreIsPending(m, "pmg1", "pmg1-anomaly-spamIn")
		m.mu.RUnlock()

		if tracker == nil || len(tracker.Samples) != 1 {
			t.Fatalf("expected anomaly tracker history to reset to one sample after data gap, got %+v", tracker)
		}
		if alertExists {
			t.Fatal("expected no anomaly alert after data gap reset")
		}
		if pendingExists {
			t.Fatal("expected no pending anomaly confirmation after data gap reset")
		}
	})
}

func TestLoadActiveAlerts(t *testing.T) {
	t.Parallel()
	t.Run("no file returns nil error", func(t *testing.T) {
		m := newTestManager(t)
		m.ClearActiveAlerts()

		err := m.LoadActiveAlerts()
		if err != nil {
			t.Errorf("expected no error when file doesn't exist, got %v", err)
		}
	})

	t.Run("loads alerts from valid file", func(t *testing.T) {
		m := newTestManager(t)

		// Create an alert and save it
		startTime := time.Now().Add(-30 * time.Minute)
		alert := &Alert{
			ID:           "test-load-alert",
			Type:         "cpu",
			Level:        AlertLevelWarning,
			ResourceID:   "test-resource",
			ResourceName: "test-vm",
			Node:         "node1",
			Instance:     "pve1",
			Message:      "Test alert",
			Value:        85.0,
			Threshold:    80.0,
			StartTime:    startTime,
			LastSeen:     time.Now(),
		}

		m.mu.Lock()
		m.activeAlerts[alert.ID] = alert
		m.mu.Unlock()

		// Save to disk
		_ = m.SaveActiveAlerts()

		// Clear in-memory map only (don't use ClearActiveAlerts which triggers async save)
		m.mu.Lock()
		m.activeAlerts = make(map[string]*Alert)
		m.mu.Unlock()

		err := m.LoadActiveAlerts()
		if err != nil {
			t.Fatalf("failed to load alerts: %v", err)
		}

		m.mu.RLock()
		loaded, exists := testLookupActiveAlert(t, m, "test-load-alert")
		m.mu.RUnlock()

		if !exists {
			t.Fatal("alert should be loaded from file")
		}
		if loaded.Type != "cpu" {
			t.Errorf("loaded alert type should be cpu, got %s", loaded.Type)
		}
		if loaded.Value != 85.0 {
			t.Errorf("loaded alert value should be 85.0, got %.1f", loaded.Value)
		}
	})

	t.Run("migrates legacy guest alert IDs on load", func(t *testing.T) {
		m := newTestManager(t)
		m.ClearActiveAlerts()

		now := time.Now()
		alerts := []Alert{
			{
				ID:           "pve1-node1-100-cpu",
				Type:         "cpu",
				Level:        AlertLevelWarning,
				ResourceID:   "pve1-node1-100",
				ResourceName: "legacy-vm",
				Node:         "node1",
				Instance:     "pve1",
				StartTime:    now.Add(-10 * time.Minute),
				LastSeen:     now,
			},
		}

		alertsDir := m.alertsDir
		if err := os.MkdirAll(alertsDir, 0755); err != nil {
			t.Fatalf("failed to create alerts dir: %v", err)
		}

		data, err := json.Marshal(alerts)
		if err != nil {
			t.Fatalf("failed to marshal legacy alert: %v", err)
		}
		alertsFile := filepath.Join(alertsDir, "active-alerts.json")
		if err := os.WriteFile(alertsFile, data, 0644); err != nil {
			t.Fatalf("failed to write alerts json: %v", err)
		}

		if err := m.LoadActiveAlerts(); err != nil {
			t.Fatalf("failed to load alerts: %v", err)
		}

		m.mu.RLock()
		_, oldExists := testLookupActiveAlert(t, m, "pve1-node1-100-cpu")
		migrated, migratedExists := testLookupActiveAlert(t, m, "pve1-100-cpu")
		m.mu.RUnlock()

		if oldExists {
			t.Fatal("legacy alert key should be migrated to canonical format")
		}
		if !migratedExists {
			t.Fatal("migrated alert key should exist")
		}
		if migrated.ResourceID != "pve1-100" {
			t.Fatalf("expected migrated ResourceID pve1-100, got %q", migrated.ResourceID)
		}
	})

	t.Run("restores long-running alerts until fresh evidence resolves them", func(t *testing.T) {
		m := newTestManager(t)

		// Create an old alert (>24 hours)
		startTime := time.Now().Add(-25 * time.Hour)
		alert := &Alert{
			ID:           "old-alert",
			Type:         "cpu",
			Level:        AlertLevelWarning,
			ResourceID:   "test-resource",
			ResourceName: "test-vm",
			StartTime:    startTime,
			LastSeen:     startTime,
		}

		m.mu.Lock()
		m.activeAlerts[alert.ID] = alert
		m.mu.Unlock()

		// Save to disk
		_ = m.SaveActiveAlerts()

		// Clear in-memory map only (don't use ClearActiveAlerts which triggers async save)
		m.mu.Lock()
		m.activeAlerts = make(map[string]*Alert)
		m.mu.Unlock()

		err := m.LoadActiveAlerts()
		if err != nil {
			t.Fatalf("failed to load alerts: %v", err)
		}

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "old-alert")
		m.mu.RUnlock()

		if !exists {
			t.Error("long-running alert should remain active across restart")
		}
	})

	t.Run("restores long-running acknowledged alerts", func(t *testing.T) {
		m := newTestManager(t)

		// Create an alert acknowledged >1 hour ago
		startTime := time.Now().Add(-30 * time.Minute)
		ackTime := time.Now().Add(-2 * time.Hour)
		alert := &Alert{
			ID:           "old-ack-alert",
			Type:         "cpu",
			Level:        AlertLevelWarning,
			ResourceID:   "test-resource",
			ResourceName: "test-vm",
			StartTime:    startTime,
			LastSeen:     time.Now(),
			Acknowledged: true,
			AckTime:      &ackTime,
			AckUser:      "testuser",
		}

		m.mu.Lock()
		m.activeAlerts[alert.ID] = alert
		m.mu.Unlock()

		// Save to disk
		_ = m.SaveActiveAlerts()

		// Clear in-memory map only (don't use ClearActiveAlerts which triggers async save)
		m.mu.Lock()
		m.activeAlerts = make(map[string]*Alert)
		m.mu.Unlock()

		err := m.LoadActiveAlerts()
		if err != nil {
			t.Fatalf("failed to load alerts: %v", err)
		}

		m.mu.RLock()
		_, exists := testLookupActiveAlert(t, m, "old-ack-alert")
		ackRecord, ackExists := m.ackState["old-ack-alert"]
		m.mu.RUnlock()

		if !exists {
			t.Error("acknowledgement must not make an unresolved alert disappear after restart")
		}

		// But ackState should be preserved so the alert doesn't retrigger if it reappears
		if !ackExists {
			t.Error("ackState should be preserved for old acknowledged alerts to prevent retriggering")
		}
		if ackExists && !ackRecord.acknowledged {
			t.Error("ackState.acknowledged should be true")
		}
		if ackExists && ackRecord.user != "testuser" {
			t.Errorf("ackState.user should be 'testuser', got %q", ackRecord.user)
		}
	})

	t.Run("restores acknowledgment state", func(t *testing.T) {
		m := newTestManager(t)

		// Create an acknowledged alert
		startTime := time.Now().Add(-10 * time.Minute)
		ackTime := time.Now().Add(-5 * time.Minute)
		alert := &Alert{
			ID:           "ack-alert",
			Type:         "cpu",
			Level:        AlertLevelWarning,
			ResourceID:   "test-resource",
			ResourceName: "test-vm",
			StartTime:    startTime,
			LastSeen:     time.Now(),
			Acknowledged: true,
			AckTime:      &ackTime,
			AckUser:      "testuser",
		}

		m.mu.Lock()
		m.activeAlerts[alert.ID] = alert
		m.mu.Unlock()

		// Save to disk
		_ = m.SaveActiveAlerts()

		// Clear in-memory maps only (don't use ClearActiveAlerts which triggers async save)
		m.mu.Lock()
		m.activeAlerts = make(map[string]*Alert)
		m.ackState = make(map[string]ackRecord)
		m.mu.Unlock()

		err := m.LoadActiveAlerts()
		if err != nil {
			t.Fatalf("failed to load alerts: %v", err)
		}

		m.mu.RLock()
		loaded, exists := testLookupActiveAlert(t, m, "ack-alert")
		ackRecord, hasAckRecord := m.ackState["ack-alert"]
		m.mu.RUnlock()

		if !exists {
			t.Fatal("acknowledged alert should be loaded")
		}
		if !loaded.Acknowledged {
			t.Error("loaded alert should be acknowledged")
		}
		if loaded.AckUser != "testuser" {
			t.Errorf("loaded alert AckUser should be testuser, got %s", loaded.AckUser)
		}
		if !hasAckRecord {
			t.Error("ackState should be restored for acknowledged alert")
		}
		if !ackRecord.acknowledged {
			t.Error("ackState should show acknowledged=true")
		}
	})

	t.Run("invalid JSON returns error", func(t *testing.T) {
		m := newTestManager(t)
		m.ClearActiveAlerts()

		// Write invalid JSON to the alerts file
		alertsDir := m.alertsDir
		if err := os.MkdirAll(alertsDir, 0755); err != nil {
			t.Fatalf("failed to create alerts dir: %v", err)
		}

		alertsFile := filepath.Join(alertsDir, "active-alerts.json")
		if err := os.WriteFile(alertsFile, []byte("invalid json"), 0644); err != nil {
			t.Fatalf("failed to write invalid json: %v", err)
		}

		err := m.LoadActiveAlerts()
		if err == nil {
			t.Error("expected error for invalid JSON")
		}
	})

	t.Run("oversized file returns error", func(t *testing.T) {
		m := newTestManager(t)
		m.ClearActiveAlerts()

		alertsDir := m.alertsDir
		if err := os.MkdirAll(alertsDir, 0o755); err != nil {
			t.Fatalf("failed to create alerts dir: %v", err)
		}

		alertsFile := filepath.Join(alertsDir, "active-alerts.json")
		f, err := os.Create(alertsFile)
		if err != nil {
			t.Fatalf("failed to create oversized alerts file: %v", err)
		}
		if err := f.Close(); err != nil {
			t.Fatalf("failed to close oversized alerts file: %v", err)
		}
		if err := os.Truncate(alertsFile, maxActiveAlertsFileSizeBytes+1); err != nil {
			t.Fatalf("failed to expand oversized alerts file: %v", err)
		}

		err = m.LoadActiveAlerts()
		if err == nil {
			t.Fatal("expected error for oversized active alerts file")
		}
		if !strings.Contains(err.Error(), "exceeds max size") {
			t.Fatalf("expected max-size error, got: %v", err)
		}
	})

	t.Run("skips duplicate alerts", func(t *testing.T) {
		m := newTestManager(t)
		m.ClearActiveAlerts()

		// Write JSON with duplicate alert IDs
		alertsDir := m.alertsDir
		if err := os.MkdirAll(alertsDir, 0755); err != nil {
			t.Fatalf("failed to create alerts dir: %v", err)
		}

		startTime := time.Now().Add(-10 * time.Minute)
		alerts := []Alert{
			{ID: "dup-alert", Type: "cpu", StartTime: startTime, LastSeen: time.Now()},
			{ID: "dup-alert", Type: "memory", StartTime: startTime, LastSeen: time.Now()},
		}

		data, _ := json.Marshal(alerts)
		alertsFile := filepath.Join(alertsDir, "active-alerts.json")
		if err := os.WriteFile(alertsFile, data, 0644); err != nil {
			t.Fatalf("failed to write alerts json: %v", err)
		}

		err := m.LoadActiveAlerts()
		if err != nil {
			t.Fatalf("failed to load alerts: %v", err)
		}

		m.mu.RLock()
		alert, exists := testLookupActiveAlert(t, m, "dup-alert")
		m.mu.RUnlock()

		if !exists {
			t.Fatal("alert should exist after load")
		}
		// First one wins
		if alert.Type != "cpu" {
			t.Errorf("first alert should win, got type %s", alert.Type)
		}
	})
}

func TestSaveAndLoadActiveAlerts_UsesManagerDataDirAndSecurePermissions(t *testing.T) {
	globalDataDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", globalDataDir)

	tenantDataDir := t.TempDir()
	m := NewManagerWithDataDir(tenantDataDir)
	t.Cleanup(func() {
		m.historyManager.Stop()
		select {
		case <-m.escalationStop:
		default:
			close(m.escalationStop)
		}
		select {
		case <-m.cleanupStop:
		default:
			close(m.cleanupStop)
		}
		time.Sleep(10 * time.Millisecond)
	})

	now := time.Now()
	m.mu.Lock()
	m.activeAlerts = map[string]*Alert{
		"tenant-alert": {
			ID:           "tenant-alert",
			Type:         "cpu",
			Level:        AlertLevelWarning,
			ResourceID:   "tenant-res",
			ResourceName: "tenant-resource",
			StartTime:    now.Add(-1 * time.Minute),
			LastSeen:     now,
		},
	}
	m.mu.Unlock()

	if err := m.SaveActiveAlerts(); err != nil {
		t.Fatalf("SaveActiveAlerts failed: %v", err)
	}

	tenantAlertsDir := filepath.Join(tenantDataDir, "alerts")
	tenantAlertsFile := filepath.Join(tenantAlertsDir, "active-alerts.json")

	dirInfo, err := os.Stat(tenantAlertsDir)
	if err != nil {
		t.Fatalf("failed to stat tenant alerts dir: %v", err)
	}
	if dirInfo.Mode().Perm() != alertsDirPerm {
		t.Fatalf("tenant alerts dir permissions = %o, want %o", dirInfo.Mode().Perm(), alertsDirPerm)
	}

	fileInfo, err := os.Stat(tenantAlertsFile)
	if err != nil {
		t.Fatalf("failed to stat tenant alerts file: %v", err)
	}
	if fileInfo.Mode().Perm() != alertsFilePerm {
		t.Fatalf("tenant alerts file permissions = %o, want %o", fileInfo.Mode().Perm(), alertsFilePerm)
	}

	// Seed a conflicting global file to ensure manager-scoped paths are respected.
	globalAlertsDir := filepath.Join(globalDataDir, "alerts")
	if err := os.MkdirAll(globalAlertsDir, 0o755); err != nil {
		t.Fatalf("failed to create global alerts dir: %v", err)
	}
	globalPayload, err := json.Marshal([]Alert{
		{
			ID:           "global-alert",
			Type:         "memory",
			Level:        AlertLevelWarning,
			ResourceID:   "global-res",
			ResourceName: "global-resource",
			StartTime:    now.Add(-1 * time.Minute),
			LastSeen:     now,
		},
	})
	if err != nil {
		t.Fatalf("failed to marshal global payload: %v", err)
	}
	if err := os.WriteFile(filepath.Join(globalAlertsDir, "active-alerts.json"), globalPayload, 0o644); err != nil {
		t.Fatalf("failed to seed global alerts file: %v", err)
	}

	m.mu.Lock()
	m.activeAlerts = make(map[string]*Alert)
	m.mu.Unlock()

	if err := m.LoadActiveAlerts(); err != nil {
		t.Fatalf("LoadActiveAlerts failed: %v", err)
	}

	m.mu.RLock()
	_, tenantLoaded := testLookupActiveAlert(t, m, "tenant-alert")
	_, globalLoaded := testLookupActiveAlert(t, m, "global-alert")
	m.mu.RUnlock()

	if !tenantLoaded {
		t.Fatal("expected tenant alert to be loaded from tenant data directory")
	}
	if globalLoaded {
		t.Fatal("global alert should not be loaded when manager uses custom data directory")
	}
}

func TestLoadActiveAlertsHardensExistingFilePermissions(t *testing.T) {
	t.Parallel()
	alertsDir := filepath.Join(t.TempDir(), "alerts")
	if err := os.MkdirAll(alertsDir, 0o755); err != nil {
		t.Fatalf("failed to create alerts dir: %v", err)
	}

	now := time.Now()
	payload, err := json.Marshal([]*Alert{
		{
			ID:           "loose-permission-alert",
			Type:         "cpu",
			Level:        AlertLevelWarning,
			ResourceID:   "guest-100",
			ResourceName: "guest-100",
			StartTime:    now.Add(-1 * time.Minute),
			LastSeen:     now,
		},
	})
	if err != nil {
		t.Fatalf("failed to marshal active alerts: %v", err)
	}

	alertsFile := filepath.Join(alertsDir, "active-alerts.json")
	if err := os.WriteFile(alertsFile, payload, 0o644); err != nil {
		t.Fatalf("failed to write active alerts file: %v", err)
	}

	m := &Manager{
		alertsDir:           alertsDir,
		activeAlerts:        make(map[string]*Alert),
		activeAlertAlias:    make(map[string]string),
		ackState:            make(map[string]ackRecord),
		ackStateByCanonical: make(map[string]ackRecord),
		escalationStop:      make(chan struct{}),
		recentlyResolved:    make(map[string]*ResolvedAlert),
		resolvedAlias:       make(map[string]string),
		core:                reducer.NewState(),
	}

	if err := m.LoadActiveAlerts(); err != nil {
		t.Fatalf("LoadActiveAlerts failed: %v", err)
	}

	info, err := os.Stat(alertsFile)
	if err != nil {
		t.Fatalf("failed to stat active alerts file: %v", err)
	}
	if info.Mode().Perm() != alertsFilePerm {
		t.Fatalf("active alerts file permissions = %o, want %o", info.Mode().Perm(), alertsFilePerm)
	}

	m.mu.RLock()
	_, loaded := testLookupActiveAlert(t, m, "loose-permission-alert")
	m.mu.RUnlock()
	if !loaded {
		t.Fatal("expected alert to load from existing active alerts file")
	}
}

func TestNamespaceMatchesLocation(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		namespace string
		location  string
		expected  bool
	}{
		// Exact matches
		{"exact match", "pve", "pve", true},
		{"exact match with numbers", "pve1", "pve1", true},

		// Suffix matches (namespace is suffix of location)
		{"namespace suffix of location", "nat", "pve-nat", true},
		{"namespace suffix of location no dash", "nat", "pvenat", true},

		// Suffix matches (location is suffix of namespace)
		{"instance suffix of namespace", "pvebackups", "pve", false},  // "pve" is not suffix of "pvebackups"
		{"instance suffix of namespace 2", "backupspve", "pve", true}, // "pve" IS suffix of "backupspve"

		// Case insensitive
		{"case insensitive exact", "PVE", "pve", true},
		{"case insensitive suffix", "NAT", "pve-nat", true},

		// Special characters ignored
		{"special chars in namespace", "pve_nat", "pvenat", true},
		{"special chars in instance", "pvenat", "pve-nat", true},
		{"both have special chars", "pve-1", "pve_1", true},

		// No matches - substring but not suffix
		{"no match substring not suffix", "production", "my-production-server", false}, // "production" is not suffix of "myproductionserver"
		{"no match pve not suffix of pvenat", "pve", "pve-nat", false},                 // "pve" is not suffix of "pvenat"

		// No matches
		{"no match", "production", "staging", false},
		{"no match different names", "pve1", "pve2", false},
		{"no match partial mismatch", "abc", "xyz", false},

		// Empty values
		{"empty namespace", "", "pve", false},
		{"empty instance", "pve", "", false},
		{"both empty", "", "", false},

		// Real-world scenarios from issue #1095
		{"pve namespace with pve instance", "pve", "pve", true},
		{"nat namespace with pve-nat instance", "nat", "pve-nat", true},
		{"pve1 namespace with pve1 instance", "pve1", "pve1", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := proxmoxidentity.NamespaceMatchesLocation(tt.namespace, tt.location)
			if result != tt.expected {
				t.Errorf("NamespaceMatchesLocation(%q, %q) = %v, want %v",
					tt.namespace, tt.location, result, tt.expected)
			}
		})
	}
}

func TestSaveActiveAlertsBackfillsCanonicalIdentityOnDiskWithoutMutatingLiveAlert(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	liveAlert := &Alert{
		ID:        "node-offline-pve-a",
		Type:      "connectivity",
		Level:     AlertLevelWarning,
		Node:      "pve-a",
		Message:   "node offline",
		StartTime: time.Now().Add(-time.Minute),
		LastSeen:  time.Now(),
	}

	m.mu.Lock()
	m.activeAlerts[liveAlert.ID] = liveAlert
	m.mu.Unlock()

	if err := m.SaveActiveAlerts(); err != nil {
		t.Fatalf("SaveActiveAlerts() error = %v", err)
	}

	if liveAlert.ResourceID != "" || liveAlert.CanonicalSpecID != "" || liveAlert.CanonicalState != "" || liveAlert.CanonicalKind != "" {
		t.Fatalf("SaveActiveAlerts mutated the live alert: %+v", liveAlert)
	}

	data, err := os.ReadFile(filepath.Join(m.getAlertsDir(), "active-alerts.json"))
	if err != nil {
		t.Fatalf("ReadFile(active-alerts.json) error = %v", err)
	}

	var persisted []*Alert
	if err := json.Unmarshal(data, &persisted); err != nil {
		t.Fatalf("unmarshal persisted alerts: %v", err)
	}
	if len(persisted) != 1 {
		t.Fatalf("persisted alerts length = %d, want 1", len(persisted))
	}

	wantState := "pve-a::pve-a-connectivity"
	if persisted[0].ResourceID != "pve-a" {
		t.Fatalf("persisted ResourceID = %q, want %q", persisted[0].ResourceID, "pve-a")
	}
	if persisted[0].CanonicalSpecID != "pve-a-connectivity" {
		t.Fatalf("persisted CanonicalSpecID = %q, want %q", persisted[0].CanonicalSpecID, "pve-a-connectivity")
	}
	if persisted[0].CanonicalState != wantState {
		t.Fatalf("persisted CanonicalState = %q, want %q", persisted[0].CanonicalState, wantState)
	}
	if persisted[0].CanonicalKind != "connectivity" {
		t.Fatalf("persisted CanonicalKind = %q, want %q", persisted[0].CanonicalKind, "connectivity")
	}
}

func TestSetAckRecordUsesCanonicalKeyWithoutMutatingLiveAlert(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	alert := &Alert{
		ID:        "node-offline-pve-a",
		Type:      "connectivity",
		Level:     AlertLevelWarning,
		Node:      "pve-a",
		Message:   "node offline",
		StartTime: time.Now().Add(-time.Minute),
		LastSeen:  time.Now(),
	}

	m.mu.Lock()
	m.setAckRecordNoLock(alert, alert.ID, ackRecord{
		acknowledged: true,
		user:         "tester",
		time:         time.Now(),
	})
	m.mu.Unlock()

	if alert.ResourceID != "" || alert.CanonicalSpecID != "" || alert.CanonicalKind != "" || alert.CanonicalState != "" {
		t.Fatalf("setAckRecordNoLock mutated the live alert: %+v", alert)
	}

	canonicalKey := "pve-a::pve-a-connectivity"

	m.mu.RLock()
	defer m.mu.RUnlock()
	if _, ok := m.ackStateByCanonical[canonicalKey]; !ok {
		t.Fatalf("expected canonical ack record for %q", canonicalKey)
	}
	if _, ok := m.ackState[alert.ID]; ok {
		t.Fatalf("legacy ack record for %q should have been removed in favor of canonical state", alert.ID)
	}
}

func TestDefaultAlertConfigUsesIndependentBackupAlertOrphanedPointer(t *testing.T) {
	t.Parallel()
	first := DefaultAlertConfig()
	second := DefaultAlertConfig()

	if first.BackupDefaults.AlertOrphaned == nil {
		t.Fatal("first default backup AlertOrphaned is nil")
	}
	if second.BackupDefaults.AlertOrphaned == nil {
		t.Fatal("second default backup AlertOrphaned is nil")
	}

	if first.BackupDefaults.AlertOrphaned == second.BackupDefaults.AlertOrphaned {
		t.Fatal("default configs must not share the backup AlertOrphaned pointer")
	}

	*first.BackupDefaults.AlertOrphaned = false
	if !*second.BackupDefaults.AlertOrphaned {
		t.Fatal("mutating one default config changed another default config")
	}
}

// A fresh install runs the factory configuration, and the settings page has no
// auto-acknowledge control, so the factory must never acknowledge a firing
// alert on the user's behalf.
func TestDefaultAlertConfigLeavesFiringAlertsUnacknowledged(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	now := time.Now()
	m.mu.Lock()
	m.activeAlerts["firing-alert"] = &Alert{
		ID:        "firing-alert",
		StartTime: now.Add(-72 * time.Hour),
		LastSeen:  now,
	}
	m.mu.Unlock()

	m.Cleanup(time.Hour)

	m.mu.RLock()
	alert := testRequireActiveAlert(t, m, "firing-alert")
	m.mu.RUnlock()
	if alert.Acknowledged {
		t.Fatalf("factory config acknowledged a firing alert as %q", alert.AckUser)
	}
}

// The settings page offers the viewer's browser zone only while the stored
// quiet-hours timezone is empty; a factory zone would replace it with one
// fixed city for every fresh install.
func TestDefaultAlertConfigLeavesQuietHoursTimezoneUnset(t *testing.T) {
	t.Parallel()
	cfg := DefaultAlertConfig()
	if cfg.Schedule.QuietHours.Timezone != "" {
		t.Fatalf("factory quiet-hours timezone = %q, want unset", cfg.Schedule.QuietHours.Timezone)
	}
}

func TestUpdateConfigNormalizesNotificationDeliveryTargets(t *testing.T) {
	t.Parallel()
	manager := newTestManager(t)

	config := manager.GetConfig()
	config.Schedule.InitialNotify = " APPRISE "
	config.Schedule.Escalation.Levels = []EscalationLevel{
		{After: 15, Notify: "WEBHOOKS"},
		{After: 30, Notify: "unsupported"},
	}
	manager.UpdateConfig(config)

	updated := manager.GetConfig()
	if updated.Schedule.InitialNotify != "apprise" {
		t.Fatalf("initial notify = %q, want apprise", updated.Schedule.InitialNotify)
	}
	if updated.Schedule.Escalation.Levels[0].Notify != "webhook" {
		t.Fatalf("first escalation target = %q, want webhook", updated.Schedule.Escalation.Levels[0].Notify)
	}
	if updated.Schedule.Escalation.Levels[1].Notify != "all" {
		t.Fatalf("invalid escalation target = %q, want all", updated.Schedule.Escalation.Levels[1].Notify)
	}
}

func TestDiagnoseAlertDeliveryReady(t *testing.T) {
	t.Parallel()
	manager, now := newDeliveryDiagnosisManager(t)
	alert := addDeliveryDiagnosisAlert(manager, &Alert{
		ID:           "alert-ready",
		Type:         "cpu",
		Level:        AlertLevelWarning,
		ResourceID:   "node-1",
		ResourceName: "node-1",
		StartTime:    now.Add(-10 * time.Minute),
	})

	diagnosis, ok := manager.DiagnoseAlertDelivery(alert.ID)
	if !ok {
		t.Fatal("expected active alert diagnosis")
	}
	if diagnosis.Status != AlertDeliveryStatusWouldSend {
		t.Fatalf("Status = %q, want %q", diagnosis.Status, AlertDeliveryStatusWouldSend)
	}
	if diagnosis.Reason != AlertDeliveryReasonReady {
		t.Fatalf("Reason = %q, want %q", diagnosis.Reason, AlertDeliveryReasonReady)
	}
	if diagnosis.TrackingKey == "" {
		t.Fatal("expected tracking key")
	}
	if diagnosis.RecentAlertsInHour != 0 {
		t.Fatalf("RecentAlertsInHour = %d, want 0", diagnosis.RecentAlertsInHour)
	}
}

func TestDiagnoseAlertDeliverySuppressesAcknowledged(t *testing.T) {
	t.Parallel()
	manager, now := newDeliveryDiagnosisManager(t)
	alert := addDeliveryDiagnosisAlert(manager, &Alert{
		ID:           "alert-acked",
		Type:         "memory",
		Level:        AlertLevelCritical,
		ResourceID:   "node-1",
		ResourceName: "node-1",
		StartTime:    now.Add(-10 * time.Minute),
		Acknowledged: true,
	})

	diagnosis, ok := manager.DiagnoseAlertDelivery(alert.ID)
	if !ok {
		t.Fatal("expected active alert diagnosis")
	}
	if diagnosis.Status != AlertDeliveryStatusSuppressed {
		t.Fatalf("Status = %q, want %q", diagnosis.Status, AlertDeliveryStatusSuppressed)
	}
	if diagnosis.Reason != AlertDeliveryReasonAcknowledged {
		t.Fatalf("Reason = %q, want %q", diagnosis.Reason, AlertDeliveryReasonAcknowledged)
	}
}

func TestDiagnoseAlertDeliveryDefersQuietHours(t *testing.T) {
	t.Parallel()
	manager, now := newDeliveryDiagnosisManager(t)
	cfg := manager.GetConfig()
	cfg.Schedule.QuietHours.Enabled = true
	cfg.Schedule.QuietHours.Timezone = "UTC"
	cfg.Schedule.QuietHours.Start = "00:00"
	cfg.Schedule.QuietHours.End = "23:59"
	cfg.Schedule.QuietHours.Days = map[string]bool{"monday": true}
	cfg.Schedule.QuietHours.Suppress.Performance = true
	manager.UpdateConfig(cfg)
	manager.now = func() time.Time { return now }

	alert := addDeliveryDiagnosisAlert(manager, &Alert{
		ID:           "alert-quiet",
		Type:         "cpu",
		Level:        AlertLevelCritical,
		ResourceID:   "node-1",
		ResourceName: "node-1",
		StartTime:    now.Add(-10 * time.Minute),
	})

	diagnosis, ok := manager.DiagnoseAlertDelivery(alert.ID)
	if !ok {
		t.Fatal("expected active alert diagnosis")
	}
	if diagnosis.Status != AlertDeliveryStatusDeferred {
		t.Fatalf("Status = %q, want %q", diagnosis.Status, AlertDeliveryStatusDeferred)
	}
	wantReason := AlertDeliveryReasonQuietHours + ":performance"
	if diagnosis.Reason != wantReason {
		t.Fatalf("Reason = %q, want %q", diagnosis.Reason, wantReason)
	}
	if diagnosis.QuietHoursReplayAt == nil {
		t.Fatal("expected quiet-hours replay time")
	}
}

func TestDiagnoseAlertDeliverySuppressesCooldown(t *testing.T) {
	t.Parallel()
	manager, now := newDeliveryDiagnosisManager(t)
	lastNotified := now.Add(-2 * time.Minute)
	alert := addDeliveryDiagnosisAlert(manager, &Alert{
		ID:           "alert-cooldown",
		Type:         "cpu",
		Level:        AlertLevelWarning,
		ResourceID:   "node-1",
		ResourceName: "node-1",
		StartTime:    now.Add(-10 * time.Minute),
		LastNotified: &lastNotified,
	})

	diagnosis, ok := manager.DiagnoseAlertDelivery(alert.ID)
	if !ok {
		t.Fatal("expected active alert diagnosis")
	}
	if diagnosis.Status != AlertDeliveryStatusSuppressed {
		t.Fatalf("Status = %q, want %q", diagnosis.Status, AlertDeliveryStatusSuppressed)
	}
	if diagnosis.Reason != AlertDeliveryReasonCooldown {
		t.Fatalf("Reason = %q, want %q", diagnosis.Reason, AlertDeliveryReasonCooldown)
	}
	if diagnosis.NextEligibleAt == nil || !diagnosis.NextEligibleAt.Equal(lastNotified.Add(5*time.Minute)) {
		t.Fatalf("NextEligibleAt = %v, want %v", diagnosis.NextEligibleAt, lastNotified.Add(5*time.Minute))
	}
}

func TestDiagnoseActiveAlertDeliveriesCoversEveryActiveAlert(t *testing.T) {
	t.Parallel()
	manager, now := newDeliveryDiagnosisManager(t)
	ready := addDeliveryDiagnosisAlert(manager, &Alert{
		ID:           "alert-bulk-ready",
		Type:         "cpu",
		Level:        AlertLevelWarning,
		ResourceID:   "node-1",
		ResourceName: "node-1",
		StartTime:    now.Add(-10 * time.Minute),
	})
	acked := addDeliveryDiagnosisAlert(manager, &Alert{
		ID:           "alert-bulk-acked",
		Type:         "memory",
		Level:        AlertLevelCritical,
		ResourceID:   "node-2",
		ResourceName: "node-2",
		StartTime:    now.Add(-10 * time.Minute),
		Acknowledged: true,
	})

	diagnoses := manager.DiagnoseActiveAlertDeliveries()
	if len(diagnoses) != 2 {
		t.Fatalf("len(diagnoses) = %d, want 2", len(diagnoses))
	}

	byID := make(map[string]AlertDeliveryDiagnosis, len(diagnoses))
	for _, diagnosis := range diagnoses {
		if diagnosis.AlertIdentifier != diagnosis.AlertID {
			t.Fatalf("AlertIdentifier = %q, want canonical alert ID %q", diagnosis.AlertIdentifier, diagnosis.AlertID)
		}
		byID[diagnosis.AlertID] = diagnosis
	}
	if got := byID[ready.ID]; got.Status != AlertDeliveryStatusWouldSend || got.Reason != AlertDeliveryReasonReady {
		t.Fatalf("ready alert diagnosis = %q/%q, want %q/%q", got.Status, got.Reason, AlertDeliveryStatusWouldSend, AlertDeliveryReasonReady)
	}
	if got := byID[acked.ID]; got.Status != AlertDeliveryStatusSuppressed || got.Reason != AlertDeliveryReasonAcknowledged {
		t.Fatalf("acked alert diagnosis = %q/%q, want %q/%q", got.Status, got.Reason, AlertDeliveryStatusSuppressed, AlertDeliveryReasonAcknowledged)
	}

	single, ok := manager.DiagnoseAlertDelivery(ready.ID)
	if !ok {
		t.Fatal("expected single-alert diagnosis to keep working")
	}
	if single.Status != byID[ready.ID].Status || single.Reason != byID[ready.ID].Reason {
		t.Fatalf("single diagnosis %q/%q diverged from bulk %q/%q", single.Status, single.Reason, byID[ready.ID].Status, byID[ready.ID].Reason)
	}
}

func TestDiagnoseAlertDeliverySuppressesRateLimitWithoutMutating(t *testing.T) {
	t.Parallel()
	manager, now := newDeliveryDiagnosisManager(t)
	cfg := manager.GetConfig()
	cfg.Schedule.MaxAlertsHour = 1
	manager.UpdateConfig(cfg)
	manager.now = func() time.Time { return now }

	alert := addDeliveryDiagnosisAlert(manager, &Alert{
		ID:           "alert-rate-limit",
		Type:         "cpu",
		Level:        AlertLevelWarning,
		ResourceID:   "node-1",
		ResourceName: "node-1",
		StartTime:    now.Add(-10 * time.Minute),
	})
	trackingKey := canonicalTrackingKeyForAlert(alert)
	manager.mu.Lock()
	manager.alertRateLimit[trackingKey] = []time.Time{now.Add(-30 * time.Minute)}
	manager.mu.Unlock()

	diagnosis, ok := manager.DiagnoseAlertDelivery(alert.ID)
	if !ok {
		t.Fatal("expected active alert diagnosis")
	}
	if diagnosis.Status != AlertDeliveryStatusSuppressed {
		t.Fatalf("Status = %q, want %q", diagnosis.Status, AlertDeliveryStatusSuppressed)
	}
	if diagnosis.Reason != AlertDeliveryReasonRateLimited {
		t.Fatalf("Reason = %q, want %q", diagnosis.Reason, AlertDeliveryReasonRateLimited)
	}
	if diagnosis.RecentAlertsInHour != 1 {
		t.Fatalf("RecentAlertsInHour = %d, want 1", diagnosis.RecentAlertsInHour)
	}

	manager.mu.Lock()
	defer manager.mu.Unlock()
	if got := len(manager.alertRateLimit[trackingKey]); got != 1 {
		t.Fatalf("diagnosis mutated alertRateLimit length to %d, want 1", got)
	}
}

func TestDiagnoseAlertDeliverySuppressesFlappingWithoutMutatingRateLimit(t *testing.T) {
	t.Parallel()
	manager, now := newDeliveryDiagnosisManager(t)
	alert := addDeliveryDiagnosisAlert(manager, &Alert{
		ID:           "alert-flapping",
		Type:         "cpu",
		Level:        AlertLevelWarning,
		ResourceID:   "node-1",
		ResourceName: "node-1",
		StartTime:    now.Add(-10 * time.Minute),
	})
	trackingKey := canonicalTrackingKeyForAlert(alert)
	suppressedUntil := now.Add(15 * time.Minute)
	manager.mu.Lock()
	manager.flappingHistory[trackingKey] = []time.Time{now.Add(-2 * time.Minute), now.Add(-time.Minute)}
	manager.flappingActive[trackingKey] = true
	manager.suppressedUntil[trackingKey] = suppressedUntil
	manager.alertRateLimit[trackingKey] = []time.Time{now.Add(-30 * time.Minute)}
	manager.mu.Unlock()

	diagnosis, ok := manager.DiagnoseAlertDelivery(alert.ID)
	if !ok {
		t.Fatal("expected active alert diagnosis")
	}
	if diagnosis.Status != AlertDeliveryStatusSuppressed {
		t.Fatalf("Status = %q, want %q", diagnosis.Status, AlertDeliveryStatusSuppressed)
	}
	if diagnosis.Reason != AlertDeliveryReasonFlapping {
		t.Fatalf("Reason = %q, want %q", diagnosis.Reason, AlertDeliveryReasonFlapping)
	}
	if diagnosis.SuppressedUntil == nil || !diagnosis.SuppressedUntil.Equal(suppressedUntil) {
		t.Fatalf("SuppressedUntil = %v, want %v", diagnosis.SuppressedUntil, suppressedUntil)
	}
	if diagnosis.RecentAlertsInHour != 1 {
		t.Fatalf("RecentAlertsInHour = %d, want 1", diagnosis.RecentAlertsInHour)
	}

	manager.mu.Lock()
	defer manager.mu.Unlock()
	if got := len(manager.alertRateLimit[trackingKey]); got != 1 {
		t.Fatalf("diagnosis mutated alertRateLimit length to %d, want 1", got)
	}
}

func TestDeliveryDiagnosisFixtureIgnoresSharedAlertState(t *testing.T) {
	// CI gives multiple packages the same PULSE_DATA_DIR. Simulate a sibling
	// package having already checkpointed an alert there.
	sharedDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", sharedDir)
	writeActiveAlertsFixture(t, sharedDir)

	manager, _ := newDeliveryDiagnosisManager(t)
	if got := manager.DiagnoseActiveAlertDeliveries(); len(got) != 0 {
		t.Fatalf("delivery diagnosis fixture restored shared alerts: got %d, want 0", len(got))
	}
}

func newDeliveryDiagnosisManager(t *testing.T) (*Manager, time.Time) {
	t.Helper()

	manager := newTestManager(t)

	now := time.Date(2026, 6, 29, 12, 0, 0, 0, time.UTC)
	manager.now = func() time.Time { return now }

	cfg := manager.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	cfg.Schedule.Cooldown = 5
	cfg.Schedule.MaxAlertsHour = 10
	cfg.FlappingEnabled = true
	cfg.FlappingThreshold = 3
	cfg.FlappingWindowSeconds = 300
	cfg.FlappingCooldownMinutes = 15
	manager.UpdateConfig(cfg)
	manager.now = func() time.Time { return now }

	return manager, now
}

func addDeliveryDiagnosisAlert(manager *Manager, alert *Alert) *Alert {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	manager.activeAlerts[alert.ID] = alert
	return alert
}

func TestRecentlyResolvedPrunesExpiredEntriesOnInsert(t *testing.T) {
	t.Parallel()
	manager := newTestManager(t)

	manager.addRecentlyResolvedUnlocked(&ResolvedAlert{
		Alert:        &Alert{ID: "expired-alert"},
		ResolvedTime: time.Now().Add(-recentlyResolvedRetention - time.Minute),
	})

	if resolved := manager.GetResolvedAlert("expired-alert"); resolved != nil {
		t.Fatalf("expired recently resolved alert was retained: %#v", resolved)
	}
}

func TestRecentlyResolvedCapsNewestEntries(t *testing.T) {
	t.Parallel()
	manager := newTestManager(t)

	start := time.Now().Add(-time.Minute)
	for i := 0; i < maxRecentlyResolvedAlerts+3; i++ {
		manager.addRecentlyResolvedUnlocked(&ResolvedAlert{
			Alert:        &Alert{ID: fmt.Sprintf("resolved-%04d", i)},
			ResolvedTime: start.Add(time.Duration(i) * time.Millisecond),
		})
	}

	resolved := manager.GetRecentlyResolved()
	if len(resolved) != maxRecentlyResolvedAlerts {
		t.Fatalf("recently resolved count = %d, want %d", len(resolved), maxRecentlyResolvedAlerts)
	}

	if manager.GetResolvedAlert("resolved-0000") != nil {
		t.Fatal("oldest overflow entry was retained")
	}
	if manager.GetResolvedAlert(fmt.Sprintf("resolved-%04d", maxRecentlyResolvedAlerts+2)) == nil {
		t.Fatal("newest recently resolved entry was pruned")
	}
}

// A disk reporting 0% endurance remaining is the worst reading the field can
// carry, and it used to be the one reading that never alerted: the wearout arm
// required Wearout > 0, so a spent SSD fell through as if it had reported
// nothing while the Physical Disks view showed it critical. Alerting now gates
// on the same storagehealth.WearoutReported predicate the risk projection uses.
func TestCheckDiskHealthAlertsOnSpentSSD(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	disk := proxmox.Disk{
		DevPath: "/dev/nvme0n1",
		Model:   "Generic NVMe 1TB",
		Serial:  "SPENT0000001",
		Type:    "nvme",
		Health:  "PASSED",
		Wearout: 0,
		Size:    1000204886016,
	}

	m.CheckDiskHealth("test-instance", "pve-node1", disk)

	m.mu.RLock()
	defer m.mu.RUnlock()
	if !testHasActiveAlert(t, m, "disk-wearout-test-instance-pve-node1-/dev/nvme0n1") {
		t.Fatal("an SSD reporting 0% life remaining must raise a wearout alert")
	}
}

// -1 is the unreported sentinel and a rotational 0 means the device reports no
// endurance at all. Neither is evidence, so neither may raise an alert.
func TestCheckDiskHealthDoesNotAlertOnAbsentWearoutEvidence(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		diskType string
		wearout  int
	}{
		{"unreported sentinel on an nvme", "nvme", -1},
		{"unreported sentinel on a rotational disk", "hdd", -1},
		{"rotational disk reporting zero", "hdd", 0},
		{"untyped disk reporting zero", "", 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newTestManager(t)
			m.ClearActiveAlerts()

			m.CheckDiskHealth("test-instance", "pve-node1", proxmox.Disk{
				DevPath: "/dev/sda",
				Model:   "Generic Disk",
				Serial:  "ABSENT000001",
				Type:    tt.diskType,
				Health:  "PASSED",
				Wearout: tt.wearout,
			})

			m.mu.RLock()
			defer m.mu.RUnlock()
			if testHasActiveAlert(t, m, "disk-wearout-test-instance-pve-node1-/dev/sda") {
				t.Fatalf("absent wearout evidence (%s) must not raise a wearout alert", tt.name)
			}
		})
	}
}

// writeActiveAlertsFixture seeds an active-alerts.json holding one alert raised
// against real infrastructure, the shape a demo data directory inherits when a
// real agent reported before mock mode was enabled.
func writeActiveAlertsFixture(t *testing.T, dataDir string) {
	t.Helper()

	alertsDir := filepath.Join(dataDir, "alerts")
	if err := os.MkdirAll(alertsDir, 0o755); err != nil {
		t.Fatalf("create alerts dir: %v", err)
	}
	payload, err := json.Marshal([]*Alert{{
		ID:           "agent:real-host/storage:unraid-array",
		Type:         "storage-topology",
		Level:        AlertLevelWarning,
		ResourceID:   "agent:real-host/storage:unraid-array",
		ResourceName: "Tower - Unraid Array",
		Node:         "Tower",
		StartTime:    time.Now().Add(-time.Hour),
	}})
	if err != nil {
		t.Fatalf("marshal alert fixture: %v", err)
	}
	if err := os.WriteFile(filepath.Join(alertsDir, "active-alerts.json"), payload, 0o600); err != nil {
		t.Fatalf("write alert fixture: %v", err)
	}
}

func TestManagerRestoresPersistedAlertsByDefault(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	writeActiveAlertsFixture(t, dataDir)

	m := NewManagerWithDataDir(dataDir)
	t.Cleanup(m.Stop)

	if got := len(m.GetActiveAlerts()); got != 1 {
		t.Fatalf("default manager must restore persisted alerts, got %d", got)
	}
}

func TestManagerSkipsPersistedAlertRestoreForMockMode(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	writeActiveAlertsFixture(t, dataDir)

	m := NewManagerWithDataDir(dataDir, WithoutPersistedAlertRestore())
	t.Cleanup(m.Stop)

	for _, alert := range m.GetActiveAlerts() {
		t.Fatalf("mock mode must not resurface real persisted alerts, got %+v", alert)
	}
}

func TestDockerContainerOverrideSurvivesContainerRecreate(t *testing.T) {
	t.Parallel()
	// #1601: the disable toggle must key on host+name, not the container ID,
	// because the ID changes on every recreate (image update, compose up).
	exitedContainer := func(id string) models.DockerContainer {
		return models.DockerContainer{
			ID:     id,
			Name:   "media-server",
			State:  "exited",
			Status: "Exited (1) seconds ago",
		}
	}
	hostWith := func(ct models.DockerContainer) models.DockerHost {
		return models.DockerHost{
			ID:          "host-1",
			DisplayName: "Docker Host",
			Hostname:    "docker.local",
			Containers:  []models.DockerContainer{ct},
		}
	}
	stateAlertID := func(hostID, containerID string) string {
		return fmt.Sprintf("docker-container-state-%s", DockerContainerResourceID(hostID, containerID, ""))
	}

	// Subtests keep the two managers in separate lifetimes: newTestManager
	// holds a process-wide env mutex until its test cleanup runs.
	t.Run("control alert without override", func(t *testing.T) {
		control := newTestManager(t)
		control.CheckDockerHost(hostWith(exitedContainer("aaaaaaaaaaaa")))
		control.CheckDockerHost(hostWith(exitedContainer("aaaaaaaaaaaa")))
		if !testHasActiveAlert(t, control, stateAlertID("host-1", "aaaaaaaaaaaa")) {
			t.Fatalf("control: expected state alert for exited container without override")
		}
	})

	t.Run("name-keyed override survives recreate", func(t *testing.T) {
		m := newTestManager(t)
		m.mu.Lock()
		m.config.Overrides[dockerContainerOverrideKey("host-1", "media-server")] = ThresholdConfig{Disabled: true}
		m.mu.Unlock()

		m.CheckDockerHost(hostWith(exitedContainer("aaaaaaaaaaaa")))
		m.CheckDockerHost(hostWith(exitedContainer("aaaaaaaaaaaa")))
		if testHasActiveAlert(t, m, stateAlertID("host-1", "aaaaaaaaaaaa")) {
			t.Fatalf("expected name-keyed override to disable alerts for the original container")
		}

		// Recreate: same name, new container ID.
		m.CheckDockerHost(hostWith(exitedContainer("bbbbbbbbbbbb")))
		m.CheckDockerHost(hostWith(exitedContainer("bbbbbbbbbbbb")))
		if testHasActiveAlert(t, m, stateAlertID("host-1", "bbbbbbbbbbbb")) {
			t.Fatalf("expected name-keyed override to survive the container recreate")
		}
	})
}

func TestDockerContainerOverrideLegacyIDKeyStillHonoured(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	container := models.DockerContainer{
		ID:     "cccccccccccc",
		Name:   "batch-worker",
		State:  "exited",
		Status: "Exited (0) seconds ago",
	}
	host := models.DockerHost{
		ID:          "host-legacy",
		DisplayName: "Docker Host",
		Hostname:    "docker.legacy",
		Containers:  []models.DockerContainer{container},
	}

	m.mu.Lock()
	m.config.Overrides[DockerContainerResourceID(host.ID, container.ID, "")] = ThresholdConfig{Disabled: true}
	m.mu.Unlock()

	m.CheckDockerHost(host)
	m.CheckDockerHost(host)

	alertID := fmt.Sprintf("docker-container-state-%s", DockerContainerResourceID(host.ID, container.ID, ""))
	if testHasActiveAlert(t, m, alertID) {
		t.Fatalf("expected legacy ID-keyed override to still disable container alerts")
	}
}

func backupTestFixtures(now time.Time, ageDays int) (
	[]recovery.ProtectionRollup,
	map[string]GuestLookup,
	map[string][]GuestLookup,
	string,
) {
	rollups := []recovery.ProtectionRollup{
		{
			RollupID: "res:vm:proxmox:inst:node:100",
			SubjectRef: &recovery.ExternalRef{
				Type:      "proxmox-vm",
				Namespace: "inst",
				Name:      "app-server",
				ID:        "inst:node:100",
				Class:     "node",
			},
			LastSuccessAt: ptrTime(now.Add(-time.Duration(ageDays) * 24 * time.Hour)),
			LastOutcome:   recovery.OutcomeSuccess,
			Providers:     []recovery.Provider{recovery.ProviderProxmoxPVE},
		},
	}
	key := BuildGuestKey("inst", "node", 100)
	guestsByKey := map[string]GuestLookup{
		key: {
			ResourceID: "inst:node:100",
			Name:       "app-server",
			Instance:   "inst",
			Node:       "node",
			Type:       "qemu",
			VMID:       100,
		},
	}
	guestsByVMID := map[string][]GuestLookup{"100": {guestsByKey[key]}}
	return rollups, guestsByKey, guestsByVMID, key
}

// A sparse enabled-only override must inherit the global thresholds instead of
// zeroing them out (#1126).
func TestGuestBackupOverrideInheritsGlobalThresholds(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.BackupDefaults = BackupAlertConfig{
		Enabled:      true,
		WarningDays:  32,
		CriticalDays: 45,
	}
	cfg.Overrides = map[string]ThresholdConfig{
		"inst:node:100": {Backup: &BackupAlertConfig{Enabled: true}},
	}
	m.UpdateConfig(cfg)

	now := time.Now()
	rollups, guestsByKey, guestsByVMID, key := backupTestFixtures(now, 10)

	m.CheckBackups(rollups, guestsByKey, guestsByVMID)
	m.mu.RLock()
	_, exists := m.activeAlerts["backup-age-"+sanitizeAlertKey(key)]
	m.mu.RUnlock()
	if exists {
		t.Fatalf("10-day-old backup alerted despite inherited 32-day warning threshold")
	}

	rollups, guestsByKey, guestsByVMID, key = backupTestFixtures(now, 33)
	m.CheckBackups(rollups, guestsByKey, guestsByVMID)
	m.mu.RLock()
	alert, exists := testLookupActiveAlert(t, m, "backup-age-"+sanitizeAlertKey(key))
	m.mu.RUnlock()
	if !exists {
		t.Fatalf("expected warning alert at inherited 32-day threshold")
	}
	if alert.Level != AlertLevelWarning {
		t.Fatalf("expected warning alert, got %s", alert.Level)
	}
}

// findBackupOverride returns the single backup override in the config,
// regardless of the storage key normalizeOverrides settled on.
func findBackupOverride(t *testing.T, m *Manager) BackupAlertConfig {
	t.Helper()
	for _, override := range m.GetConfig().Overrides {
		if override.Backup != nil {
			return *override.Backup
		}
	}
	t.Fatalf("no backup override found in config")
	return BackupAlertConfig{}
}

// An override that is an exact threshold copy of the current globals is a
// frozen artifact of the legacy toggle. It must be rewritten to sparse so a
// later global threshold change applies to the guest (#1126).
func TestFrozenBackupOverrideMigratesToSparse(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.BackupDefaults = BackupAlertConfig{
		Enabled:      true,
		WarningDays:  7,
		CriticalDays: 14,
		FreshHours:   24,
		StaleHours:   72,
	}
	cfg.Overrides = map[string]ThresholdConfig{
		"inst:node:100": {
			Backup: &BackupAlertConfig{
				Enabled:      true,
				WarningDays:  7,
				CriticalDays: 14,
				FreshHours:   24,
				StaleHours:   72,
			},
		},
	}
	m.UpdateConfig(cfg)

	migrated := findBackupOverride(t, m)
	if !migrated.Enabled {
		t.Fatalf("expected enabled sparse backup override, got %+v", migrated)
	}
	if migrated.WarningDays != 0 || migrated.CriticalDays != 0 {
		t.Fatalf("frozen copy not migrated to sparse: %+v", migrated)
	}

	// Raising the global warning threshold must now take effect for the guest.
	cfg = m.GetConfig()
	cfg.BackupDefaults.WarningDays = 32
	cfg.BackupDefaults.CriticalDays = 45
	m.UpdateConfig(cfg)

	rollups, guestsByKey, guestsByVMID, key := backupTestFixtures(time.Now(), 10)
	m.CheckBackups(rollups, guestsByKey, guestsByVMID)
	m.mu.RLock()
	_, exists := m.activeAlerts["backup-age-"+sanitizeAlertKey(key)]
	m.mu.RUnlock()
	if exists {
		t.Fatalf("10-day-old backup alerted at stale frozen 7-day threshold after global raised to 32")
	}
}

// Overrides whose thresholds differ from the globals are deliberate and must
// survive migration and win at evaluation.
func TestDeliberateBackupOverridePreserved(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.BackupDefaults = BackupAlertConfig{
		Enabled:      true,
		WarningDays:  32,
		CriticalDays: 45,
	}
	cfg.Overrides = map[string]ThresholdConfig{
		"inst:node:100": {
			Backup: &BackupAlertConfig{
				Enabled:      true,
				WarningDays:  7,
				CriticalDays: 10,
			},
		},
	}
	m.UpdateConfig(cfg)

	kept := findBackupOverride(t, m)
	if kept.WarningDays != 7 || kept.CriticalDays != 10 {
		t.Fatalf("deliberate override rewritten: %+v", kept)
	}

	rollups, guestsByKey, guestsByVMID, key := backupTestFixtures(time.Now(), 11)
	m.CheckBackups(rollups, guestsByKey, guestsByVMID)
	m.mu.RLock()
	alert, exists := testLookupActiveAlert(t, m, "backup-age-"+sanitizeAlertKey(key))
	m.mu.RUnlock()
	if !exists {
		t.Fatalf("expected critical alert at deliberate 10-day override threshold")
	}
	if alert.Level != AlertLevelCritical {
		t.Fatalf("expected critical alert, got %s", alert.Level)
	}
}

func TestMergeSnapshotOverrideInheritsZeroFields(t *testing.T) {
	t.Parallel()
	defaults := SnapshotAlertConfig{
		Enabled:         true,
		WarningDays:     20,
		CriticalDays:    30,
		WarningSizeGiB:  50,
		CriticalSizeGiB: 100,
	}
	merged := mergeSnapshotOverride(defaults, SnapshotAlertConfig{Enabled: true})
	if merged.WarningDays != 20 || merged.CriticalDays != 30 {
		t.Fatalf("sparse snapshot override did not inherit day thresholds: %+v", merged)
	}
	if merged.WarningSizeGiB != 50 || merged.CriticalSizeGiB != 100 {
		t.Fatalf("sparse snapshot override did not inherit size thresholds: %+v", merged)
	}

	explicit := mergeSnapshotOverride(defaults, SnapshotAlertConfig{Enabled: true, WarningDays: 5})
	if explicit.WarningDays != 5 || explicit.CriticalDays != 30 {
		t.Fatalf("explicit snapshot override field lost: %+v", explicit)
	}
}

// A storage that stops carrying an attached ZFS pool must shed its ZFS alerts
// on the next check instead of keeping them until the multi-day cleanup. This
// is the recovery path for shared storages that were wrongly matched to a
// node-local pool before the matcher gained its shared-type gate (#1731).
func TestCheckStorageClearsZFSAlertsWhenPoolDetaches(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	degraded := &models.ZFSPool{
		Name:  "rpool",
		State: "DEGRADED",
		Devices: []models.ZFSDevice{
			{Name: "sda", State: "ONLINE", ReadErrors: 3},
		},
	}
	storage := models.Storage{
		ID:       "nfs-share",
		Name:     "NFS Share",
		Node:     "pve-node1",
		Instance: "pve-instance",
		ZFSPool:  degraded,
	}
	m.checkZFSPoolHealth(storage)

	stateAlertID := buildCanonicalStateID("nfs-share/zfs-pool:rpool", "nfs-share/zfs-pool:rpool-state")
	deviceAlertID := buildCanonicalStateID("nfs-share/zfs-pool:rpool/device:sda", "nfs-share/zfs-pool:rpool/device:sda-health")

	m.mu.RLock()
	testRequireActiveAlert(t, m, stateAlertID)
	testRequireActiveAlert(t, m, deviceAlertID)
	m.mu.RUnlock()

	// An unrelated storage keeps its ZFS alerts.
	other := storage
	other.ID = "other-zfs"
	other.Name = "Other ZFS"
	m.checkZFSPoolHealth(other)

	storage.ZFSPool = nil
	m.clearStorageZFSAlerts(storage)

	m.mu.RLock()
	_, stateExists := testLookupActiveAlert(t, m, stateAlertID)
	_, deviceExists := testLookupActiveAlert(t, m, deviceAlertID)
	otherStateID := buildCanonicalStateID("other-zfs/zfs-pool:rpool", "other-zfs/zfs-pool:rpool-state")
	_, otherExists := testLookupActiveAlert(t, m, otherStateID)
	m.mu.RUnlock()

	if stateExists {
		t.Error("expected pool state alert cleared after pool detached")
	}
	if deviceExists {
		t.Error("expected device alert cleared after pool detached")
	}
	if !otherExists {
		t.Error("expected unrelated storage to keep its ZFS alerts")
	}
}

// The flapping cooldown is a promise Pulse makes to the operator: the flapping
// postmortem finding tells them notifications were suppressed for
// FlappingCooldownMinutes and suggests raising it. These tests pin that the
// cooldown actually gates dispatch, rather than being recorded and ignored.

func TestFlappingCooldownSuppressesAfterWindowDrains(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	const trackingKey = "cooldown-holds"

	m.mu.Lock()
	m.config.FlappingEnabled = true
	m.config.FlappingThreshold = 5
	m.config.FlappingWindowSeconds = 300
	m.config.FlappingCooldownMinutes = 15

	// Four prior state changes inside the window; this call is the fifth and
	// trips the threshold.
	now := time.Now()
	for i := 1; i <= 4; i++ {
		m.flappingHistory[trackingKey] = append(
			m.flappingHistory[trackingKey],
			now.Add(-time.Duration(i)*time.Second),
		)
	}
	suppress, justTransitioned := m.checkFlappingLocked(trackingKey)
	m.mu.Unlock()

	if !suppress || !justTransitioned {
		t.Fatalf("expected the threshold breach to suppress and transition, got suppress=%v justTransitioned=%v", suppress, justTransitioned)
	}

	// Drain the sliding window so the count alone would no longer suppress.
	// The cooldown is still running, so dispatch must stay suppressed.
	m.mu.Lock()
	m.flappingHistory[trackingKey] = nil
	suppressDuringCooldown, transitionedAgain := m.checkFlappingLocked(trackingKey)
	cooldownEnd, stillRecorded := m.suppressedUntil[trackingKey]
	m.mu.Unlock()

	if !suppressDuringCooldown {
		t.Error("expected the cooldown to keep suppressing once the sliding window drained")
	}
	if transitionedAgain {
		t.Error("expected no second transition while the same cooldown is running")
	}
	if !stillRecorded || !cooldownEnd.After(time.Now()) {
		t.Error("expected the cooldown deadline to remain in the future")
	}
}

func TestFlappingCooldownReleasesAndCanReArm(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	const trackingKey = "cooldown-releases"

	m.mu.Lock()
	m.config.FlappingEnabled = true
	m.config.FlappingThreshold = 3
	m.config.FlappingWindowSeconds = 300
	m.config.FlappingCooldownMinutes = 15

	// An episode whose cooldown has already elapsed.
	m.flappingActive[trackingKey] = true
	m.suppressedUntil[trackingKey] = time.Now().Add(-time.Minute)

	// A lone state change after the cooldown expires must get through.
	suppress, _ := m.checkFlappingLocked(trackingKey)
	latchCleared := !m.flappingActive[trackingKey]
	m.mu.Unlock()

	if suppress {
		t.Error("expected dispatch once the cooldown has been served and the resource is quiet")
	}
	if !latchCleared {
		t.Error("expected the flapping latch to clear so a later episode can open a fresh cooldown")
	}

	// A fresh episode must be able to arm a new cooldown, which the permanently
	// latched flappingActive flag previously prevented.
	m.mu.Lock()
	now := time.Now()
	for i := 1; i <= 3; i++ {
		m.flappingHistory[trackingKey] = append(
			m.flappingHistory[trackingKey],
			now.Add(-time.Duration(i)*time.Second),
		)
	}
	suppressAgain, transitionedAgain := m.checkFlappingLocked(trackingKey)
	_, rearmed := m.suppressedUntil[trackingKey]
	m.mu.Unlock()

	if !suppressAgain || !transitionedAgain {
		t.Errorf("expected a later episode to suppress and transition again, got suppress=%v justTransitioned=%v", suppressAgain, transitionedAgain)
	}
	if !rearmed {
		t.Error("expected a fresh cooldown deadline for the later episode")
	}
}

func TestFlappingDisabledIgnoresCooldown(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	const trackingKey = "flapping-off"

	m.mu.Lock()
	m.config.FlappingEnabled = false
	m.suppressedUntil[trackingKey] = time.Now().Add(15 * time.Minute)
	suppress, justTransitioned := m.checkFlappingLocked(trackingKey)
	m.mu.Unlock()

	if suppress || justTransitioned {
		t.Errorf("expected disabled flapping detection to suppress nothing, got suppress=%v justTransitioned=%v", suppress, justTransitioned)
	}
}

// System-scoped alerts report on Pulse itself. The point of routing them
// through the alert pipeline is that they reach the alert list and badge even
// when notification delivery is the thing that is broken, so these pin the
// identity, the idempotence that keeps a timer-driven raise from storming, and
// the clear path.

func TestRaiseSystemAlertIsIdempotentForAnUnchangedCondition(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	input := SystemAlertInput{
		Type:    NotificationDeliveryAlertType,
		Level:   AlertLevelWarning,
		Message: "Notifications are not being delivered.",
	}

	if raised := m.RaiseSystemAlert(input); !raised {
		t.Fatal("expected the first raise to report a new system alert")
	}
	// A condition re-evaluated on a timer must not notify again.
	if raised := m.RaiseSystemAlert(input); raised {
		t.Error("expected an unchanged re-raise to report no change")
	}

	active := m.GetActiveAlerts()
	var found *Alert
	for i := range active {
		if active[i].ID == SystemAlertID(NotificationDeliveryAlertType) {
			if found != nil {
				t.Fatal("expected exactly one system alert, found a duplicate")
			}
			alert := active[i]
			found = &alert
		}
	}
	if found == nil {
		t.Fatal("expected the system alert to be standing")
	}
	if found.ResourceName != SystemAlertResourceName {
		t.Errorf("ResourceName = %q, want %q", found.ResourceName, SystemAlertResourceName)
	}
	if found.ResourceID != "" {
		t.Errorf("expected no resource id on a system alert, got %q", found.ResourceID)
	}
	if !IsSystemAlert(found) {
		t.Error("expected IsSystemAlert to recognise the alert")
	}
	if marker, _ := found.Metadata["systemAlert"].(bool); !marker {
		t.Error("expected the systemAlert metadata marker to be set")
	}
}

func TestRaiseSystemAlertFingerprintKeepsCountDriftSilent(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	if raised := m.RaiseSystemAlert(SystemAlertInput{
		Type:        NotificationDeliveryAlertType,
		Level:       AlertLevelWarning,
		Message:     "11 dead-lettered deliveries gave up.",
		Fingerprint: "degraded|retained_dead_letter_deliveries",
	}); !raised {
		t.Fatal("expected the first raise to report a new system alert")
	}

	// A moving counter in the message is not new information while the
	// fingerprint holds: the standing alert must refresh silently.
	if raised := m.RaiseSystemAlert(SystemAlertInput{
		Type:        NotificationDeliveryAlertType,
		Level:       AlertLevelWarning,
		Message:     "14 dead-lettered deliveries gave up.",
		Fingerprint: "degraded|retained_dead_letter_deliveries",
	}); raised {
		t.Error("expected a count-only drift under an unchanged fingerprint to stay silent")
	}

	alertID := SystemAlertID(NotificationDeliveryAlertType)
	var standing *Alert
	for _, alert := range m.GetActiveAlerts() {
		if alert.ID == alertID {
			clone := alert
			standing = &clone
		}
	}
	if standing == nil {
		t.Fatal("expected the system alert to be standing")
	}
	if standing.Message != "14 dead-lettered deliveries gave up." {
		t.Errorf("Message = %q, want the refreshed counter text", standing.Message)
	}

	// A fingerprint change is new information and must notify again.
	if raised := m.RaiseSystemAlert(SystemAlertInput{
		Type:        NotificationDeliveryAlertType,
		Level:       AlertLevelWarning,
		Message:     "Pulse cannot read the notification queue.",
		Fingerprint: "unavailable|queue_stats_unavailable",
	}); !raised {
		t.Error("expected a fingerprint change to report a change")
	}
}

func TestCleanupAlertsForNodesPreservesSystemAlerts(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	m.RaiseSystemAlert(SystemAlertInput{
		Type:    NotificationDeliveryAlertType,
		Level:   AlertLevelWarning,
		Message: "Notifications are not being delivered.",
	})

	// A system alert has no node, so the empty-node sweep used to delete it
	// every cycle and the next evaluation re-raised and re-notified (#1721).
	m.CleanupAlertsForNodes(map[string]bool{"pve1": true})

	alertID := SystemAlertID(NotificationDeliveryAlertType)
	found := false
	for _, alert := range m.GetActiveAlerts() {
		if alert.ID == alertID {
			found = true
		}
	}
	if !found {
		t.Fatal("expected the system alert to survive node cleanup")
	}
}

func TestRaiseSystemAlertReportsAChangedCondition(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	m.RaiseSystemAlert(SystemAlertInput{
		Type:    NotificationDeliveryAlertType,
		Level:   AlertLevelWarning,
		Message: "Notifications are not being delivered.",
	})

	changed := m.RaiseSystemAlert(SystemAlertInput{
		Type:    NotificationDeliveryAlertType,
		Level:   AlertLevelCritical,
		Message: "Notifications are not being delivered.",
	})
	if !changed {
		t.Error("expected an escalation in level to report a change")
	}

	active := m.GetActiveAlerts()
	count := 0
	for i := range active {
		if active[i].ID == SystemAlertID(NotificationDeliveryAlertType) {
			count++
			if active[i].Level != AlertLevelCritical {
				t.Errorf("Level = %q, want %q", active[i].Level, AlertLevelCritical)
			}
		}
	}
	if count != 1 {
		t.Errorf("expected the escalation to update one alert, found %d", count)
	}
}

func TestClearSystemAlertRemovesItAndIsSafeWhenAbsent(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	if cleared := m.ClearSystemAlert(NotificationDeliveryAlertType); cleared {
		t.Error("expected clearing an absent system alert to be a no-op")
	}

	m.RaiseSystemAlert(SystemAlertInput{
		Type:    NotificationDeliveryAlertType,
		Level:   AlertLevelWarning,
		Message: "Notifications are not being delivered.",
	})
	if cleared := m.ClearSystemAlert(NotificationDeliveryAlertType); !cleared {
		t.Fatal("expected the standing system alert to clear")
	}

	for _, alert := range m.GetActiveAlerts() {
		if alert.ID == SystemAlertID(NotificationDeliveryAlertType) {
			t.Fatal("expected the system alert to be gone from active alerts")
		}
	}
}

func TestSystemAlertIDRejectsAnEmptyType(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)

	if id := SystemAlertID("  "); id != "" {
		t.Errorf("SystemAlertID(blank) = %q, want empty", id)
	}
	if raised := m.RaiseSystemAlert(SystemAlertInput{Type: " "}); raised {
		t.Error("expected a blank system alert type to raise nothing")
	}
}

func TestCheckHostAlertsWhenSMARTCRCCountIncreases(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	crcErrors := int64(7)
	host := models.Host{
		ID:       "crc-host",
		Hostname: "crc-host",
		Sensors: models.HostSensorSummary{
			SMART: []models.HostDiskSMART{{
				Device: "/dev/sda",
				Health: "PASSED",
				Attributes: &models.SMARTAttributes{
					UDMACRCErrors: &crcErrors,
				},
			}},
		},
	}

	alertKey := buildCanonicalStateID("agent:crc-host/disk:sda", "agent:crc-host/disk:sda-disk-health")
	m.CheckHost(host)

	m.mu.RLock()
	_, exists := testLookupActiveAlert(t, m, alertKey)
	m.mu.RUnlock()
	if exists {
		t.Fatal("historical CRC errors must not alert on the first observation")
	}

	crcErrors = 8
	m.CheckHost(host)

	m.mu.RLock()
	alert := testRequireActiveAlert(t, m, alertKey)
	m.mu.RUnlock()
	if alert.Level != AlertLevelWarning {
		t.Fatalf("Level = %q, want %q", alert.Level, AlertLevelWarning)
	}
	if codes, ok := alert.Metadata["riskCodes"].([]string); !ok || !reflect.DeepEqual(codes, []string{"crc_errors_increased"}) {
		t.Fatalf("riskCodes = %#v, want crc_errors_increased", alert.Metadata["riskCodes"])
	}
	summaries, ok := alert.Metadata["riskSummaries"].([]string)
	if !ok || len(summaries) != 1 || !strings.Contains(summaries[0], "increased from 7 to 8") {
		t.Fatalf("riskSummaries = %#v, want counter delta", alert.Metadata["riskSummaries"])
	}

	// Growth is an event, not a warning on the historical non-zero value. Once
	// the next sample is stable, the active alert resolves while history keeps it.
	m.CheckHost(host)
	m.mu.RLock()
	_, exists = testLookupActiveAlert(t, m, alertKey)
	m.mu.RUnlock()
	if exists {
		t.Fatal("stable CRC counter should resolve the growth alert")
	}
}

func TestCheckHostUsesConfiguredSMARTCounterThresholds(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()
	config := m.GetConfig()
	pendingThreshold := int64(3)
	crcDelta := int64(2)
	config.AgentDefaults.SMARTPending = &pendingThreshold
	config.AgentDefaults.SMARTCRCErrorDelta = &crcDelta
	m.UpdateConfig(config)

	pending := int64(2)
	crcErrors := int64(10)
	host := models.Host{
		ID: "tuned-smart-host",
		Sensors: models.HostSensorSummary{SMART: []models.HostDiskSMART{{
			Device: "/dev/sda",
			Health: "PASSED",
			Attributes: &models.SMARTAttributes{
				PendingSectors: &pending,
				UDMACRCErrors:  &crcErrors,
			},
		}}},
	}
	alertKey := buildCanonicalStateID("agent:tuned-smart-host/disk:sda", "agent:tuned-smart-host/disk:sda-disk-health")

	m.CheckHost(host)
	crcErrors = 11
	m.CheckHost(host)
	if testHasActiveAlert(t, m, alertKey) {
		t.Fatal("values below configured SMART thresholds must not alert")
	}

	pending = 3
	crcErrors = 12
	m.CheckHost(host)
	alert := testRequireActiveAlert(t, m, alertKey)
	codes, ok := alert.Metadata["riskCodes"].([]string)
	if !ok || !reflect.DeepEqual(codes, []string{"pending_sectors"}) {
		t.Fatalf("riskCodes = %#v, want pending_sectors at configured boundary", alert.Metadata["riskCodes"])
	}
}

func TestCheckHostSMARTCRCCountFollowsTheDiskNotItsName(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		a, b models.HostDiskSMART
	}{
		{"serial", models.HostDiskSMART{Serial: "A"}, models.HostDiskSMART{Serial: "B"}},
		{"wwn", models.HostDiskSMART{WWN: "0x1"}, models.HostDiskSMART{WWN: "0x2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestManager(t)
			report := func(first, second models.HostDiskSMART, firstCRC, secondCRC int64) {
				first.Device, second.Device = "/dev/sda", "/dev/sdb"
				first.Health, second.Health = "PASSED", "PASSED"
				first.Attributes = &models.SMARTAttributes{UDMACRCErrors: &firstCRC}
				second.Attributes = &models.SMARTAttributes{UDMACRCErrors: &secondCRC}
				m.CheckHost(models.Host{ID: "swap", Sensors: models.HostSensorSummary{SMART: []models.HostDiskSMART{first, second}}})
			}
			sda := buildCanonicalStateID("agent:swap/disk:sda", "agent:swap/disk:sda-disk-health")

			report(tc.a, tc.b, 0, 312)
			report(tc.b, tc.a, 312, 0) // a reboot swapped the names
			if testHasActiveAlert(t, m, sda) {
				t.Fatalf("swapped disk names raised: %s", testRequireActiveAlert(t, m, sda).Message)
			}
			report(tc.b, tc.a, 313, 0)
			if !testHasActiveAlert(t, m, sda) {
				t.Fatal("a real increase after the swap must alert")
			}
		})
	}
}

func TestCheckHostSMARTCRCCounterResetEstablishesNewBaseline(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()

	crcErrors := int64(10)
	host := models.Host{
		ID: "reset-host",
		Sensors: models.HostSensorSummary{SMART: []models.HostDiskSMART{{
			Device:     "/dev/sdb",
			Attributes: &models.SMARTAttributes{UDMACRCErrors: &crcErrors},
		}}},
	}

	alertKey := buildCanonicalStateID("agent:reset-host/disk:sdb", "agent:reset-host/disk:sdb-disk-health")
	m.CheckHost(host)
	crcErrors = 1
	m.CheckHost(host)

	m.mu.RLock()
	_, exists := testLookupActiveAlert(t, m, alertKey)
	m.mu.RUnlock()
	if exists {
		t.Fatal("counter reset must not be treated as growth")
	}

	crcErrors = 2
	m.CheckHost(host)
	m.mu.RLock()
	alert := testRequireActiveAlert(t, m, alertKey)
	m.mu.RUnlock()
	if alert.Level != AlertLevelWarning {
		t.Fatalf("Level = %q, want %q", alert.Level, AlertLevelWarning)
	}
}

func TestCleanupRemovesOnlyStaleSMARTCounterSnapshots(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	now := time.Now()

	m.mu.Lock()
	m.smartCounterSnapshots["agent:old/disk:sda"] = smartCounterSnapshot{
		UDMACRCErrors: 3,
		LastObserved:  now.Add(-25 * time.Hour),
	}
	m.smartCounterSnapshots["agent:current/disk:sdb"] = smartCounterSnapshot{
		UDMACRCErrors: 4,
		LastObserved:  now.Add(-time.Hour),
	}
	m.mu.Unlock()

	m.Cleanup(time.Hour)

	m.mu.RLock()
	_, oldExists := m.smartCounterSnapshots["agent:old/disk:sda"]
	_, currentExists := m.smartCounterSnapshots["agent:current/disk:sdb"]
	m.mu.RUnlock()
	if oldExists {
		t.Fatal("stale SMART counter snapshot was not removed")
	}
	if !currentExists {
		t.Fatal("current SMART counter snapshot was removed")
	}
}

func TestCheckStorageForecastUsesCanonicalUsageAlertIdentity(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.mu.Lock()
	m.config.TimeThresholds = map[string]int{}
	m.config.StorageDefault = HysteresisThreshold{Trigger: 80, Clear: 70}
	m.mu.Unlock()

	storage := models.Storage{Total: 1000, Used: 720, Free: 280, ID: "forecast-proof", Name: "archive", Status: "active", Usage: 72}
	trend := CapacityTrendObservation{
		Ready: true, Reason: "increasing", ObservedAt: time.Now(), DailyChange: 5,
		Confidence: 0.99, SampleCount: 300, BucketCount: 48, CoverageSpan: 48 * time.Hour,
	}
	m.CheckStorageWithCapacityTrend(storage, trend)
	m.CheckStorageWithCapacityTrend(storage, trend)

	alert := testRequireActiveAlert(t, m, canonicalMetricStateID(storage.ID, "usage"))
	if alert.CanonicalSpecID != canonicalMetricSpecID(storage.ID, "usage") {
		t.Fatalf("CanonicalSpecID = %q, want canonical usage spec", alert.CanonicalSpecID)
	}
	if got := alert.Metadata[capacityAlertOriginKey]; got != capacityAlertOriginForecast {
		t.Fatalf("capacity origin = %v, want forecast", got)
	}
}

// Empty capacity requires consistent byte evidence, not a default zero usage.
func TestStorageEmptyCapacityRecovery(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name              string
		total, used, free int64
		status            string
		recover           bool
	}{
		{"confirmed empty", 1000, 0, 1000, "online", true},
		{"missing capacity", 0, 0, 0, "online", false},
		{"missing free", 1000, 0, 0, "online", false},
		{"inconsistent used", 1000, 100, 1000, "online", false},
		{"offline", 1000, 0, 1000, "offline", false},
		{"unavailable", 1000, 0, 1000, "unavailable", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := NewManagerWithDataDir(t.TempDir())
			defer m.Stop()
			m.UpdateConfig(AlertConfig{Enabled: true, ActivationState: ActivationActive,
				TimeThresholds: map[string]int{"storage": 0}, StorageDefault: HysteresisThreshold{Trigger: 80, Clear: 70}})
			s := models.Storage{ID: "pbs-test-backups", Name: "backups", Type: "pbs", Status: "online", Total: 1000, Used: 850, Free: 150, Usage: 85}
			for range 5 {
				m.CheckStorage(s)
			}
			id := canonicalMetricStateID(s.ID, "usage")
			original := testRequireActiveAlert(t, m, id)
			s.Usage, s.Total, s.Used, s.Free, s.Status = 0, tc.total, tc.used, tc.free, tc.status
			for range 5 {
				m.CheckStorage(s)
			}
			if !tc.recover {
				if !testHasActiveAlert(t, m, id) {
					t.Fatal("unknown or offline capacity cleared usage incident")
				}
				if m.GetResolvedAlert(id) != nil {
					t.Fatal("fabricated recovery history")
				}
				return
			}
			if testHasActiveAlert(t, m, id) {
				t.Fatal("confirmed empty storage retained usage incident")
			}
			resolved := m.GetResolvedAlert(id)
			if resolved == nil || resolved.Value != 0 || !resolved.StartTime.Equal(original.StartTime) {
				t.Fatalf("wrong clearing observation or incident: %+v", resolved)
			}
		})
	}
}

func TestStorageUnknownConnectivityDoesNotRecover(t *testing.T) {
	t.Parallel()
	for _, status := range []string{"", "unknown", " UNKNOWN "} {
		t.Run(status, func(t *testing.T) {
			m := newTestManager(t)
			disableTestTimeThresholds(m)
			s := models.Storage{ID: "storage-observation", Name: "backups", Status: "unavailable"}
			id := canonicalConnectivityStateID(s.ID)
			for range 3 {
				m.CheckStorage(s)
			}
			original := *testRequireActiveAlert(t, m, id)
			s.Status = status
			s.Total, s.Used, s.Free, s.Usage = 1000, 990, 10, 99
			for range 5 {
				m.CheckStorage(s)
			}
			active := testRequireActiveAlert(t, m, id)
			if !active.StartTime.Equal(original.StartTime) || m.GetResolvedAlert(id) != nil {
				t.Fatal("unknown connectivity changed the incident")
			}
			testRequireActiveAlert(t, m, canonicalMetricStateID(s.ID, "usage"))
			s.Status = "available"
			for range offlineRecoveryConfirmationsStorage {
				m.CheckStorage(s)
			}
			if testHasActiveAlert(t, m, id) || m.GetResolvedAlert(id) == nil {
				t.Fatal("confirmed available storage did not recover")
			}
		})
	}
}

func TestStorageKnownConnectivityRecoveryCompatibility(t *testing.T) {
	t.Parallel()
	// Inactive shared storage and disabled storage are intentionally not
	// connectivity failures; retain the existing treatment of these statuses.
	for _, status := range []string{"available", "online", "active", "inactive", "disabled"} {
		t.Run(status, func(t *testing.T) {
			m := newTestManager(t)
			s := models.Storage{ID: "storage-known", Name: "backups", Status: " OFFLINE "}
			id := canonicalConnectivityStateID(s.ID)
			for range 3 {
				m.CheckStorage(s)
			}
			testRequireActiveAlert(t, m, id)
			s.Status = status
			for range offlineRecoveryConfirmationsStorage {
				m.CheckStorage(s)
			}
			if testHasActiveAlert(t, m, id) || m.GetResolvedAlert(id) == nil {
				t.Fatal("known non-failing status did not recover")
			}
		})
	}
}

func TestStorageNormalizedOfflineSkipsCapacityEvaluation(t *testing.T) {
	t.Parallel()
	for _, status := range []string{" OFFLINE ", " UnAvAiLaBlE "} {
		t.Run(status, func(t *testing.T) {
			m := newTestManager(t)
			disableTestTimeThresholds(m)
			m.mu.Lock()
			m.config.StorageDefault = HysteresisThreshold{Trigger: 80, Clear: 70}
			m.mu.Unlock()

			s := models.Storage{Total: 1000, Used: 990, Free: 10, ID: "storage-normalized-offline", Name: "backups", Status: status, Usage: 99}
			for range 3 {
				m.CheckStorage(s)
			}

			testRequireActiveAlert(t, m, canonicalConnectivityStateID(s.ID))
			if testHasActiveAlert(t, m, canonicalMetricStateID(s.ID, "usage")) {
				t.Fatal("offline storage produced a capacity alert")
			}
		})
	}
}

// Exercise only the JSON recovery writer: no database or background workers.
func TestActiveMirrorUnchangedCheckpoint(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("unchanged fast path requires POSIX 0600 mode; Windows retains write-through replacement")
	}
	dir := t.TempDir()
	m := &Manager{alertsDir: dir}
	a := &Alert{ID: "a", ResourceID: "host-a", Message: "offline", StartTime: time.Now().UTC()}
	b := &Alert{ID: "b", ResourceID: "host-b", Message: "offline", StartTime: a.StartTime}
	path := filepath.Join(dir, "active-alerts.json")
	save := func(alerts []*Alert) os.FileInfo {
		t.Helper()
		if err := m.writeActiveAlertsRecoveryMirror(alerts); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info
	}
	first := save([]*Alert{a, b})
	for i := 0; i < 20; i++ {
		after := save([]*Alert{b, a})
		if !os.SameFile(first, after) {
			t.Fatal("unchanged snapshot replaced JSON recovery file")
		}
	}
	// A fresh manager must also recognise the existing checkpoint.
	m = &Manager{alertsDir: dir}
	if !os.SameFile(first, save([]*Alert{a, b})) {
		t.Fatal("fresh manager rewrote unchanged mirror")
	}
	a.Acknowledged, a.AckUser = true, "operator"
	save([]*Alert{a, b})
	check := func(want int, ack bool) {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var got []*Alert
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatal(err)
		}
		if len(got) != want {
			t.Fatalf("alerts = %d, want %d", len(got), want)
		}
		for _, alert := range got {
			if alert.ID == "a" && (alert.Acknowledged != ack || (ack && alert.AckUser != "operator")) {
				t.Fatal("acknowledgement not persisted")
			}
		}
	}
	check(2, true)
	save([]*Alert{a})
	check(1, true)
	// File loss and corruption cannot be hidden by an in-memory cache.
	if err := os.Rename(path, path+".previous"); err != nil {
		t.Fatal(err)
	}
	save([]*Alert{a})
	check(1, true)
	if err := os.WriteFile(path, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	save([]*Alert{a})
	check(1, true)
	empty := save([]*Alert{})
	check(0, false)
	if !os.SameFile(empty, save([]*Alert{})) {
		t.Fatal("empty checkpoint rewritten")
	}
}

func TestActiveMirrorFailedWriteRetries(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "active-alerts.json")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "sentinel"), []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	m := &Manager{alertsDir: dir}
	alerts := []*Alert{{ID: "a"}}
	if err := m.writeActiveAlertsRecoveryMirror(alerts); err == nil {
		t.Fatal("expected obstructed rename failure")
	}
	if err := os.Rename(path, path+".obstruction"); err != nil {
		t.Fatal(err)
	}
	if err := m.writeActiveAlertsRecoveryMirror(alerts); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got []*Alert
	if err := json.Unmarshal(data, &got); err != nil || len(got) != 1 || got[0].ID != "a" {
		t.Fatalf("retry lost state: %s, %v", data, err)
	}
	temps, err := filepath.Glob(filepath.Join(dir, "active-alerts-*.json.tmp"))
	if err != nil || len(temps) != 0 {
		t.Fatalf("temporary files: %v, %v", temps, err)
	}
}

// #1126: a globals screenshot alone cannot establish effective guest thresholds.
// A legacy copy already divergent on load is indistinguishable from an explicit
// override. Do not erase intentional settings to guess at their provenance.
func TestBackupDivergentDefaultsOnLoad(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		override  *BackupAlertConfig
		wantAlert bool
	}{
		{name: "no override"},
		{name: "sparse toggle", override: &BackupAlertConfig{Enabled: true}},
		{name: "preexisting seven day values", override: &BackupAlertConfig{
			Enabled: true, WarningDays: 7, CriticalDays: 14, FreshHours: 24, StaleHours: 72,
		}, wantAlert: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestManager(t)
			m.ClearActiveAlerts()
			cfg := m.GetConfig()
			cfg.Enabled = true
			cfg.BackupDefaults = BackupAlertConfig{
				Enabled: true, WarningDays: 33, CriticalDays: 34, FreshHours: 745, StaleHours: 746,
			}
			cfg.CustomRules = nil
			cfg.Overrides = map[string]ThresholdConfig{}
			if tc.override != nil {
				cfg.Overrides["inst:node:100"] = ThresholdConfig{Backup: tc.override}
			}
			data, err := json.Marshal(cfg)
			if err != nil {
				t.Fatal(err)
			}
			var loaded AlertConfig
			if err := json.Unmarshal(data, &loaded); err != nil {
				t.Fatal(err)
			}
			m.UpdateConfig(loaded)
			rollups, byKey, byVMID, key := backupTestFixtures(time.Now(), 8)
			m.CheckBackups(rollups, byKey, byVMID)
			m.mu.RLock()
			alert, exists := testLookupActiveAlert(t, m, "backup-age-"+sanitizeAlertKey(key))
			m.mu.RUnlock()
			if exists != tc.wantAlert {
				t.Fatalf("alert present = %v, want %v", exists, tc.wantAlert)
			}
			if exists && (alert.Level != AlertLevelWarning || alert.Threshold != 7) {
				t.Fatalf("expected seven-day warning, got level=%s threshold=%v", alert.Level, alert.Threshold)
			}
		})
	}
}

// The unchanged-content fast path must not accept unsafe directory permissions.
func TestActiveMirrorUnchangedRepairsDirectoryPermissions(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX directory permissions")
	}
	for _, mode := range []os.FileMode{0755, 0700 | os.ModeSticky, 0700 | os.ModeSetgid} {
		t.Run(mode.String(), func(t *testing.T) {
			dir := t.TempDir()
			m := &Manager{alertsDir: dir}
			alerts := []*Alert{{ID: "a"}}
			if err := m.writeActiveAlertsRecoveryMirror(alerts); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "active-alerts.json")
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, mode); err != nil {
				t.Fatal(err)
			}
			if err := m.writeActiveAlertsRecoveryMirror(alerts); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(dir)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != alertsDirPerm || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
				t.Fatalf("unsafe directory mode survived: %v", info.Mode())
			}
			after, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if !os.SameFile(before, after) {
				t.Fatal("directory permission repair replaced unchanged JSON")
			}
		})
	}
}

// Use the complete JSON-only checkpoint, not just the active-alert mirror:
// unchanged pending-policy state must not undo the mirror's write reduction.
func TestIntentCheckpointUnchanged(t *testing.T) {
	t.Parallel()
	m := &Manager{alertsDir: t.TempDir()}
	save := func() {
		t.Helper()
		if err := m.SaveActiveAlerts(); err != nil {
			t.Fatal(err)
		}
	}
	save()
	path := filepath.Join(m.alertsDir, intentPendingFileName)
	first, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		save()
		after, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if !os.SameFile(first, after) {
			t.Fatal("unchanged empty pending state was replaced")
		}
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(first, after) {
		t.Fatal("unchanged empty pending state was replaced")
	}
	now := time.Now().UTC()
	m.intentPending = map[string]IntentPendingState{"a": {TrackingKey: "a", ResourceID: "r", Signal: "offline", FirstMatchedAt: now, LastObservedAt: now}}
	save()
	restored := &Manager{alertsDir: m.alertsDir}
	if err := restored.loadIntentPendingNoLock(); err != nil {
		t.Fatal(err)
	}
	if len(restored.intentPending) != 1 {
		t.Fatal("changed pending state was not persisted")
	}
	first, err = os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	save()
	after, err = os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(first, after) {
		t.Fatal("unchanged nonempty pending state was replaced")
	}
	// Compare actual bytes, not cached metadata: same-size stale state is repaired.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	stale := append([]byte(nil), data...)
	stale[0] = ' '
	if err := os.WriteFile(path, stale, alertsFilePerm); err != nil {
		t.Fatal(err)
	}
	save()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(data) {
		t.Fatal("stale state survived checkpoint")
	}
	if err := os.Rename(path, path+".saved"); err != nil {
		t.Fatal(err)
	}
	save()
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	m.intentPending = nil
	save()
	got, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "[]" {
		t.Fatal("cleared pending state was not persisted")
	}
}

func TestIntentCheckpointRetriesFailedWrite(t *testing.T) {
	t.Parallel()
	m := &Manager{alertsDir: t.TempDir()}
	path := filepath.Join(m.alertsDir, intentPendingFileName)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := m.SaveActiveAlerts(); err == nil {
		t.Fatal("expected obstructed checkpoint failure")
	}
	if err := os.Rename(path, path+".obstruction"); err != nil {
		t.Fatal(err)
	}
	if err := m.SaveActiveAlerts(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "[]" {
		t.Fatalf("retry wrote %q", got)
	}
}

// A slow checkpoint must not turn an alert burst into one blocked worker per
// mutation. Exercise the real asynchronous entry point and real JSON writer.
func TestAsyncActiveCheckpointBurstIsBounded(t *testing.T) {
	// The goroutine profile below includes workers from other managers.
	// Keep this test serial so parallel checkpoint tests cannot inflate it.
	dir := t.TempDir()
	id, alert := testNewCanonicalAlert("checkpoint-host", "metric-threshold:cpu", "host", "cpu")
	now := time.Now().UTC()
	alert.Level, alert.StartTime, alert.LastSeen = AlertLevelWarning, now.Add(-time.Hour), now
	m := &Manager{
		alertsDir:     filepath.Join(dir, "alerts"),
		activeAlerts:  map[string]*Alert{id: alert},
		intentPending: make(map[string]IntentPendingState),
	}
	m.saveMu.Lock()
	locked := true
	defer func() {
		if locked {
			m.saveMu.Unlock()
		}
		m.workerWG.Wait()
	}()
	const requests = 512
	for range requests {
		m.saveActiveAlertsAsync("burst checkpoint")
	}
	var stacks bytes.Buffer
	if err := pprof.Lookup("goroutine").WriteTo(&stacks, 2); err != nil {
		t.Fatal(err)
	}
	workers := strings.Count(stacks.String(), "created by github.com/rcourtman/pulse-go-rewrite/internal/alerts.(*Manager).saveActiveAlertsAsync")
	t.Logf("blocked asynchronous checkpoint workers: %d for %d requests", workers, requests)
	if workers != 1 {
		t.Errorf("burst started %d checkpoint workers, want one", workers)
	}

	// State changed while the first checkpoint was blocked must reach both
	// restart files, not the snapshot that existed at request admission.
	m.mu.Lock()
	alert.Acknowledged, alert.AckUser, alert.AckTime = true, "checkpoint-operator", &now
	alert.LastSeen = now.Add(time.Second)
	alert.Metadata["checkpoint"] = "latest"
	m.intentPending["pending-cpu"] = IntentPendingState{
		TrackingKey: "pending-cpu", ResourceID: "checkpoint-host", Signal: "cpu",
		FirstMatchedAt: now.Add(-time.Minute), LastObservedAt: now, ElapsedNanos: int64(time.Minute),
	}
	m.mu.Unlock()
	m.saveActiveAlertsAsync("latest state")
	m.saveMu.Unlock()
	locked = false
	m.workerWG.Wait()

	data, err := os.ReadFile(filepath.Join(m.alertsDir, "active-alerts.json"))
	if err != nil {
		t.Fatal(err)
	}
	var persisted []*Alert
	if err := json.Unmarshal(data, &persisted); err != nil {
		t.Fatal(err)
	}
	if len(persisted) != 1 || !persisted[0].Acknowledged || persisted[0].AckUser != "checkpoint-operator" ||
		!persisted[0].StartTime.Equal(alert.StartTime) || !persisted[0].LastSeen.Equal(alert.LastSeen) ||
		persisted[0].Metadata["checkpoint"] != "latest" {
		t.Fatalf("checkpoint lost latest incident state: %s", data)
	}
	restarted := NewManagerWithDataDir(dir)
	t.Cleanup(restarted.Stop)
	restored := testRequireActiveAlert(t, restarted, id)
	if !restored.Acknowledged || restored.AckUser != "checkpoint-operator" || !restored.StartTime.Equal(alert.StartTime) {
		t.Fatalf("restart lost acknowledgement or incident age: %+v", restored)
	}
	restarted.mu.RLock()
	pending := restarted.intentPending["pending-cpu"]
	restarted.mu.RUnlock()
	if pending.ElapsedNanos != int64(time.Minute) || pending.ResourceID != "checkpoint-host" {
		t.Fatalf("restart lost latest pending intent: %+v", pending)
	}
}

func TestCleanupRetentionRequiresObservationInactivity(t *testing.T) {
	t.Parallel()
	now := time.Now()
	old := now.Add(-48 * time.Hour)
	recent := now.Add(-5 * time.Minute)
	for _, tc := range []struct {
		name         string
		start, seen  time.Time
		acknowledged bool
		ttl          int
		keep         bool
	}{
		{name: "continuing unacknowledged condition", start: old, seen: recent, ttl: 1, keep: true},
		{name: "inactive unacknowledged condition", start: old, seen: old, ttl: 1},
		{name: "legacy inactive without last seen", start: old, ttl: 1},
		{name: "legacy recent without last seen", start: recent, ttl: 1, keep: true},
		{name: "recent occurrence with inconsistent old last seen", start: recent, seen: old, ttl: 1, keep: true},
		{name: "disabled unacknowledged retention", start: old, seen: old, keep: true},
		{name: "continuing acknowledged condition", start: old, seen: recent, acknowledged: true, ttl: 1, keep: true},
		{name: "inactive acknowledged condition", start: old, seen: old, acknowledged: true, ttl: 1},
		{name: "legacy without either timestamp", ttl: 1},
		{name: "future observation does not expire", start: old, seen: now.Add(time.Hour), ttl: 1, keep: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newCleanupRetentionManager(t, t.TempDir(), false)
			alert := &Alert{
				ID: "retention-resource::metric-threshold:usage", ResourceID: "retention-resource",
				CanonicalSpecID: "metric-threshold:usage", Type: "usage", Level: AlertLevelWarning,
				StartTime: tc.start, LastSeen: tc.seen, Acknowledged: tc.acknowledged,
			}
			if tc.acknowledged {
				ackTime := old
				alert.AckTime = &ackTime
				alert.AckUser = "operator"
			}
			m.mu.Lock()
			m.config.MaxAlertAgeDays = tc.ttl
			m.setActiveAlertNoLock(alert.ID, alert)
			m.mu.Unlock()
			m.Cleanup(time.Hour)
			active := m.GetActiveAlerts()
			if kept := len(active) == 1; kept != tc.keep {
				t.Fatalf("cleanup kept = %v, want %v (start %s, last seen %s)", kept, tc.keep, tc.start, tc.seen)
			}
			if tc.keep && (!active[0].StartTime.Equal(tc.start) || !active[0].LastSeen.Equal(tc.seen) || active[0].Acknowledged != tc.acknowledged) {
				t.Fatalf("cleanup changed the retained occurrence: %+v", active[0])
			}
		})
	}
}

func TestMetricStatusStaysOutOfDurableAlertSnapshots(t *testing.T) {
	t.Parallel()
	m, clock := newMetricStatusTestManager(t)
	fired := fireNodeTemperatureAlert(t, m, clock, 85)
	clock.advance(30 * time.Second)
	checkMetricStatusNode(m, 78)

	live := m.GetActiveAlerts()
	if len(live) != 1 || live[0].MetricStatus == nil || live[0].MetricStatus.Value != 78 {
		t.Fatalf("live alerts do not carry the current reading: %+v", live)
	}
	if got := metricBreachTime(t, live[0].MetricStatus); !got.Equal(fired.LastSeen) {
		t.Fatalf("live status lost the breach's date: %v, want %v", got, fired.LastSeen)
	}
	for _, snapshot := range []struct {
		name   string
		alerts []*Alert
	}{
		{"checkpoint", m.snapshotActiveAlerts()},
		{"recovery projection", m.activeRecoverySnapshot()},
	} {
		t.Run(snapshot.name, func(t *testing.T) {
			if len(snapshot.alerts) != 1 {
				t.Fatalf("got %d durable alerts, want one", len(snapshot.alerts))
			}
			alert := snapshot.alerts[0]
			if alert.ID != live[0].ID || !alert.StartTime.Equal(live[0].StartTime) {
				t.Fatalf("durable snapshot lost the live occurrence: id=%q start=%v", alert.ID, alert.StartTime)
			}
			raw, err := json.Marshal(alert)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(raw, &fields); err != nil {
				t.Fatal(err)
			}
			if _, present := fields["metricStatus"]; present {
				t.Fatal("durable JSON contains the volatile metricStatus field")
			}
		})
	}
}

func TestStaleCleanupKeepsThresholdAlertStillBeingEvaluated(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	now := time.Now()
	breachedLongAgo := now.Add(-StaleTrackingThreshold - time.Hour)

	held := &Alert{
		ID: "held::metric-threshold:usage", Type: "usage", ResourceID: "held",
		StartTime: breachedLongAgo, LastSeen: breachedLongAgo,
		MetricStatus: &models.MetricAlertStatus{Phase: models.MetricAlertPhaseLatched, ObservedAt: now},
	}
	abandoned := &Alert{
		ID: "gone::metric-threshold:usage", Type: "usage", ResourceID: "gone",
		StartTime: breachedLongAgo, LastSeen: breachedLongAgo,
		MetricStatus: &models.MetricAlertStatus{Phase: models.MetricAlertPhaseLatched, ObservedAt: breachedLongAgo},
	}
	m.mu.Lock()
	m.activeAlerts[held.ID] = held
	m.activeAlerts[abandoned.ID] = abandoned
	m.mu.Unlock()

	m.cleanupStaleMaps()

	m.mu.RLock()
	defer m.mu.RUnlock()
	if _, ok := m.activeAlerts[held.ID]; !ok {
		t.Fatal("cleanup resolved a held alert whose condition is still being evaluated")
	}
	if _, ok := m.activeAlerts[abandoned.ID]; ok {
		t.Fatal("cleanup kept an alert nobody has evaluated for over a day")
	}
}

// Resource history owns each PVE disk alert row by the hardware identity the
// alert records, and reads by the path reference find those rows by alert
// identifier. Both must match what CheckDiskHealth and
// CheckProxmoxDiskTemperature produce.
func TestCheckDiskHealthAlertsCarryHistoryOwnershipIdentity(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()
	m.mu.Lock()
	m.config.TimeThresholds = map[string]int{}
	m.config.MetricTimeThresholds = nil
	m.mu.Unlock()
	disk := proxmox.Disk{DevPath: "/dev/sdb", Model: "Crucial MX500", Serial: "2117E59AB123", WWN: "0x5002538f12345678",
		Type: "ssd", Health: "FAILED", Wearout: 3}
	for i := 0; i < 3; i++ {
		m.CheckDiskHealth("lab", "pve1", disk)
		m.CheckProxmoxDiskTemperature("lab", "pve1", ProxmoxDiskTemperatureReading{Disk: disk, Celsius: 80})
	}

	ref := unifiedresources.ProxmoxPhysicalDiskAlertResourceID("lab", "pve1", disk.DevPath)
	want := map[string]bool{}
	for _, identifier := range unifiedresources.ProxmoxPhysicalDiskAlertIdentifiers(ref) {
		want[identifier] = true
	}
	active := m.GetActiveAlerts()
	if len(active) != len(want) {
		t.Fatalf("active alerts = %d, want %d", len(active), len(want))
	}
	for _, alert := range active {
		if !want[alert.ID] || alert.ResourceID != ref {
			t.Fatalf("alert %q on %q is not a history identifier of %q", alert.ID, alert.ResourceID, ref)
		}
		if alert.Metadata[unifiedresources.MetadataDiskSerial] != disk.Serial || alert.Metadata[unifiedresources.MetadataDiskWWN] != disk.WWN {
			t.Fatalf("alert %q records serial %v and WWN %v", alert.ID, alert.Metadata[unifiedresources.MetadataDiskSerial], alert.Metadata[unifiedresources.MetadataDiskWWN])
		}
	}
}

func proxmoxTemperatureDisk(devPath, diskType string) proxmox.Disk {
	return proxmox.Disk{DevPath: devPath, Model: "Test Disk", Serial: "SER-" + devPath, Type: diskType, Health: "PASSED"}
}

func proxmoxDiskTemperatureAlert(t *testing.T, m *Manager, devPath string) (*Alert, bool) {
	t.Helper()
	ref := unifiedresources.ProxmoxPhysicalDiskAlertResourceID("lab", "pve1", devPath)
	return testLookupActiveAlert(t, m, canonicalMetricStateID(ref, proxmoxDiskTemperatureMetric))
}

func proxmoxDiskTemperatureResolution(m *Manager, devPath string) (*models.AlertResolution, bool) {
	ref := unifiedresources.ProxmoxPhysicalDiskAlertResourceID("lab", "pve1", devPath)
	id := canonicalMetricStateID(ref, proxmoxDiskTemperatureMetric)
	for _, resolved := range m.GetRecentlyResolved() {
		if resolved.ID == id {
			return resolved.Resolution, true
		}
	}
	return nil, false
}

// TestProxmoxDiskTemperatureAlertsFollowDiskTemperaturePolicy pins Proxmox disk
// temperature alerts to the disk temperature policy that judges an agent's
// disks, TrueNAS disks and the Physical Disks verdict.
func TestProxmoxDiskTemperatureAlertsFollowDiskTemperaturePolicy(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	configureUnifiedEvalManager(t, m, unifiedEvalBaseConfig())

	check := func(devPath, diskType string, celsius int) {
		m.CheckProxmoxDiskTemperature("lab", "pve1", ProxmoxDiskTemperatureReading{Disk: proxmoxTemperatureDisk(devPath, diskType), Celsius: celsius})
	}
	check("/dev/nvme0n1", "nvme", 63)
	check("/dev/nvme1n1", "nvme", 72)
	check("/dev/sda", "sata", 56)
	check("/dev/sdb", "sas", 63)

	if _, firing := proxmoxDiskTemperatureAlert(t, m, "/dev/nvme0n1"); firing {
		t.Fatalf("NVMe at 63C fired under its 70C trigger: %v", alertKeys(m))
	}
	if _, firing := proxmoxDiskTemperatureAlert(t, m, "/dev/sdb"); firing {
		t.Fatalf("SAS at 63C fired under its 65C trigger: %v", alertKeys(m))
	}
	for devPath, trigger := range map[string]float64{"/dev/nvme1n1": 70, "/dev/sda": 55} {
		alert, firing := proxmoxDiskTemperatureAlert(t, m, devPath)
		if !firing {
			t.Fatalf("%s did not fire: %v", devPath, alertKeys(m))
		}
		if alert.Threshold != trigger {
			t.Fatalf("%s trigger = %v, want %v", devPath, alert.Threshold, trigger)
		}
		if alert.Type != proxmoxDiskTemperatureMetric || alert.Metadata["resourceType"] != proxmoxDiskResourceType {
			t.Fatalf("%s alert type %q, resourceType %v", devPath, alert.Type, alert.Metadata["resourceType"])
		}
		if alert.Metadata["diskType"] == nil || alert.Metadata[unifiedresources.MetadataDiskSerial] != "SER-"+devPath {
			t.Fatalf("%s metadata = %v", devPath, alert.Metadata)
		}
	}
	if alert, _ := proxmoxDiskTemperatureAlert(t, m, "/dev/sda"); alert.Message != "Disk temperature at 56.0°C" {
		t.Fatalf("message = %q", alert.Message)
	}

	// A raised NVMe trigger moves NVMe disks with it.
	m.mu.Lock()
	m.config.DiskTempByType["nvme"] = HysteresisThreshold{Trigger: 75, Clear: 70}
	m.mu.Unlock()
	check("/dev/nvme2n1", "nvme", 72)
	if _, firing := proxmoxDiskTemperatureAlert(t, m, "/dev/nvme2n1"); firing {
		t.Fatalf("NVMe at 72C fired under a 75C trigger")
	}
}

// A disk the linked agent reports is the agent's: its open alert closes as
// moved to the agent, and the disk never alerts twice. An excluded disk, or a
// policy the agent Disk Temp default switched off, closes it as a plain clear.
// A disk with no current reading keeps its alert.
func TestProxmoxDiskTemperatureAlertOwnershipAndHolds(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	configureUnifiedEvalManager(t, m, unifiedEvalBaseConfig())
	disk := proxmoxTemperatureDisk("/dev/sda", "sata")
	read := func(reading ProxmoxDiskTemperatureReading) {
		reading.Disk = disk
		m.CheckProxmoxDiskTemperature("lab", "pve1", reading)
	}
	firing := func() bool {
		_, ok := proxmoxDiskTemperatureAlert(t, m, "/dev/sda")
		return ok
	}

	read(ProxmoxDiskTemperatureReading{Celsius: 60})
	if !firing() {
		t.Fatalf("SATA at 60C did not fire: %v", alertKeys(m))
	}
	read(ProxmoxDiskTemperatureReading{Celsius: 0})
	if !firing() {
		t.Fatalf("a poll without a current reading resolved the alert")
	}

	read(ProxmoxDiskTemperatureReading{Celsius: 60, AgentOwned: true})
	if firing() {
		t.Fatalf("an agent-owned disk kept its Proxmox temperature alert")
	}
	if resolution, ok := proxmoxDiskTemperatureResolution(m, "/dev/sda"); !ok || resolution == nil || resolution.Reason != string(AlertResolutionMovedToAgent) {
		t.Fatalf("handover resolution = %+v (resolved %v), want moved_to_agent", resolution, ok)
	}
	read(ProxmoxDiskTemperatureReading{Celsius: 80, AgentOwned: true})
	if firing() {
		t.Fatalf("an agent-owned disk raised a Proxmox temperature alert")
	}

	read(ProxmoxDiskTemperatureReading{Celsius: 60})
	if !firing() {
		t.Fatalf("the disk did not alert again once the agent stopped listing it")
	}
	read(ProxmoxDiskTemperatureReading{Celsius: 60, Excluded: true})
	if firing() {
		t.Fatalf("an excluded disk kept its temperature alert")
	}

	read(ProxmoxDiskTemperatureReading{Celsius: 60})
	m.mu.Lock()
	m.config.AgentDefaults.DiskTemperature = &HysteresisThreshold{Trigger: 0, Clear: 0}
	m.mu.Unlock()
	read(ProxmoxDiskTemperatureReading{Celsius: 60})
	if firing() {
		t.Fatalf("a switched-off agent Disk Temp default kept the Proxmox disk alert")
	}
}

// A Proxmox disk temperature alert waits out the factory stability window for
// a noisy gauge, as agent and TrueNAS disk temperature alerts do, whether the
// reading is at the warning or the critical level.
func TestProxmoxDiskTemperatureWaitsOutStabilityWindow(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	cfg := unifiedEvalBaseConfig()
	m.UpdateConfig(cfg)
	if delay := m.GetConfig().TimeThresholds[proxmoxDiskResourceType]; delay != 5 {
		t.Fatalf("proxmox-disk delay = %d, want the 5s factory default", delay)
	}
	m.mu.RLock()
	grace := m.getTimeThreshold("lab:pve1:disk:dev-sda", proxmoxDiskResourceType, proxmoxDiskTemperatureMetric)
	m.mu.RUnlock()
	if grace != defaultNoisyGaugeStabilitySeconds {
		t.Fatalf("Proxmox disk temperature delay = %ds, want the %ds stability window", grace, defaultNoisyGaugeStabilitySeconds)
	}

	m.CheckProxmoxDiskTemperature("lab", "pve1", ProxmoxDiskTemperatureReading{Disk: proxmoxTemperatureDisk("/dev/sda", "sata"), Celsius: 57})
	if _, firing := proxmoxDiskTemperatureAlert(t, m, "/dev/sda"); firing {
		t.Fatalf("a 57C SATA warning fired before its stability window")
	}
	m.CheckProxmoxDiskTemperature("lab", "pve1", ProxmoxDiskTemperatureReading{Disk: proxmoxTemperatureDisk("/dev/sdb", "sata"), Celsius: 70})
	if _, firing := proxmoxDiskTemperatureAlert(t, m, "/dev/sdb"); firing {
		t.Fatalf("a 70C SATA critical reading fired before its stability window")
	}
}

// A poll with no collected temperature (standby, missing sensor, or normalized
// last-known reading) or a globally disabled alert manager interrupts any
// pending activation or recovery run for a Proxmox physical disk without
// clearing an already-firing alert, so a gap never completes the stability window.
func TestProxmoxDiskTemperatureObservationGapAndDisablementInterruptRuns(t *testing.T) {
	t.Parallel()
	newClockManager := func(t *testing.T) (*Manager, *atomic.Int64) {
		t.Helper()
		m := newTestManager(t)
		cfg := unifiedEvalBaseConfig()
		m.UpdateConfig(cfg)
		epoch := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Hour)
		var elapsed atomic.Int64
		m.mu.Lock()
		m.now = func() time.Time { return epoch.Add(time.Duration(elapsed.Load())) }
		m.intentClock = func() time.Duration { return time.Duration(elapsed.Load()) }
		m.mu.Unlock()
		return m, &elapsed
	}

	for _, cause := range []string{"missing-reading", "global-disabled"} {
		t.Run("activation/"+cause, func(t *testing.T) {
			t.Parallel()
			m, elapsed := newClockManager(t)
			disk := proxmoxTemperatureDisk("/dev/sda", "sata")

			// Start pending 5-minute stability run at T=0.
			m.CheckProxmoxDiskTemperature("lab", "pve1", ProxmoxDiskTemperatureReading{Disk: disk, Celsius: 60})
			if _, firing := proxmoxDiskTemperatureAlert(t, m, "/dev/sda"); firing {
				t.Fatal("SATA at 60C fired before stability window")
			}

			// Gap occurs at T=2m; interrupts pending run.
			elapsed.Store(int64(2 * time.Minute))
			if cause == "missing-reading" {
				m.CheckProxmoxDiskTemperature("lab", "pve1", ProxmoxDiskTemperatureReading{Disk: disk, Celsius: 0})
			} else {
				m.mu.Lock()
				m.config.Enabled = false
				m.mu.Unlock()
				m.CheckProxmoxDiskTemperature("lab", "pve1", ProxmoxDiskTemperatureReading{Disk: disk, Celsius: 60})
				m.mu.Lock()
				m.config.Enabled = true
				m.mu.Unlock()
			}

			// First hot reading after gap at T=6m (>5m since T=0) must NOT fire across the gap.
			elapsed.Store(int64(6 * time.Minute))
			m.CheckProxmoxDiskTemperature("lab", "pve1", ProxmoxDiskTemperatureReading{Disk: disk, Celsius: 60})
			if _, firing := proxmoxDiskTemperatureAlert(t, m, "/dev/sda"); firing {
				t.Fatalf("%s failed to interrupt pending Proxmox disk temperature run", cause)
			}

			// Just shy of fresh 5-minute window must still not fire.
			elapsed.Store(int64(10*time.Minute + 59*time.Second))
			m.CheckProxmoxDiskTemperature("lab", "pve1", ProxmoxDiskTemperatureReading{Disk: disk, Celsius: 60})
			if _, firing := proxmoxDiskTemperatureAlert(t, m, "/dev/sda"); firing {
				t.Fatal("fresh stability run fired early")
			}

			// Full fresh 5-minute continuous run fires once.
			elapsed.Store(int64(11 * time.Minute))
			m.CheckProxmoxDiskTemperature("lab", "pve1", ProxmoxDiskTemperatureReading{Disk: disk, Celsius: 60})
			if _, firing := proxmoxDiskTemperatureAlert(t, m, "/dev/sda"); !firing {
				t.Fatal("fresh 5-minute continuous hot run did not fire")
			}
		})
	}

	t.Run("recovery/missing-reading-preserves-alert-and-restarts-window", func(t *testing.T) {
		t.Parallel()
		m, elapsed := newClockManager(t)
		disk := proxmoxTemperatureDisk("/dev/sda", "sata")

		// Fire alert after full 5-minute window.
		m.CheckProxmoxDiskTemperature("lab", "pve1", ProxmoxDiskTemperatureReading{Disk: disk, Celsius: 60})
		elapsed.Store(int64(5 * time.Minute))
		m.CheckProxmoxDiskTemperature("lab", "pve1", ProxmoxDiskTemperatureReading{Disk: disk, Celsius: 60})
		if _, firing := proxmoxDiskTemperatureAlert(t, m, "/dev/sda"); !firing {
			t.Fatal("control alert did not fire after 5-minute window")
		}

		// Begin 5-minute recovery window with cool reading at T=6m.
		elapsed.Store(int64(6 * time.Minute))
		m.CheckProxmoxDiskTemperature("lab", "pve1", ProxmoxDiskTemperatureReading{Disk: disk, Celsius: 40})
		if _, firing := proxmoxDiskTemperatureAlert(t, m, "/dev/sda"); !firing {
			t.Fatal("alert cleared before 5-minute recovery window")
		}

		// Standby/missing reading at T=8m keeps active alert open and interrupts recovery run.
		elapsed.Store(int64(8 * time.Minute))
		m.CheckProxmoxDiskTemperature("lab", "pve1", ProxmoxDiskTemperatureReading{Disk: disk, Celsius: 0})
		if _, firing := proxmoxDiskTemperatureAlert(t, m, "/dev/sda"); !firing {
			t.Fatal("missing reading cleared active Proxmox disk temperature alert")
		}

		// First cool reading after gap at T=12m (>5m since T=6m) must NOT clear across gap.
		elapsed.Store(int64(12 * time.Minute))
		m.CheckProxmoxDiskTemperature("lab", "pve1", ProxmoxDiskTemperatureReading{Disk: disk, Celsius: 40})
		if _, firing := proxmoxDiskTemperatureAlert(t, m, "/dev/sda"); !firing {
			t.Fatal("recovery completed across missing-reading gap")
		}

		// Full fresh 5-minute continuous cool run resolves the alert.
		elapsed.Store(int64(17 * time.Minute))
		m.CheckProxmoxDiskTemperature("lab", "pve1", ProxmoxDiskTemperatureReading{Disk: disk, Celsius: 40})
		if _, firing := proxmoxDiskTemperatureAlert(t, m, "/dev/sda"); firing {
			t.Fatal("fresh 5-minute continuous cool run did not resolve alert")
		}
	})
}

// A config save re-judges an open Proxmox disk temperature alert against its
// disk type's trigger, as the next poll does; one without a recorded disk type
// is held to the lowest per-type trigger.
func TestProxmoxDiskTemperatureAlertsReevaluatePerDiskType(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	cfg := unifiedEvalBaseConfig()
	cfg.AgentDefaults.DiskTemperature = &HysteresisThreshold{Trigger: 70, Clear: 65}
	configureUnifiedEvalManager(t, m, cfg)
	m.CheckProxmoxDiskTemperature("lab", "pve1", ProxmoxDiskTemperatureReading{Disk: proxmoxTemperatureDisk("/dev/nvme0n1", "nvme"), Celsius: 72})
	m.CheckProxmoxDiskTemperature("lab", "pve1", ProxmoxDiskTemperatureReading{Disk: proxmoxTemperatureDisk("/dev/sda", "sata"), Celsius: 57})
	sata, ok := proxmoxDiskTemperatureAlert(t, m, "/dev/sda")
	if !ok {
		t.Fatalf("SATA at 57C did not fire: %v", alertKeys(m))
	}

	m.mu.Lock()
	m.config.DiskTempByType["nvme"] = HysteresisThreshold{Trigger: 75, Clear: 70}
	delete(sata.Metadata, "diskType")
	m.reevaluateActiveAlertsLocked()
	m.mu.Unlock()

	if _, firing := proxmoxDiskTemperatureAlert(t, m, "/dev/nvme0n1"); firing {
		t.Fatalf("NVMe alert at 72C survived a save raising its trigger to 75C")
	}
	if _, firing := proxmoxDiskTemperatureAlert(t, m, "/dev/sda"); !firing {
		t.Fatalf("a SATA alert without a disk type was resolved by the 70C agent default although its trigger is 55C")
	}
}

func exitedDockerHost(hostID, containerID, name string) models.DockerHost {
	return models.DockerHost{
		ID:          hostID,
		DisplayName: "Docker Host",
		Hostname:    "docker.local",
		Containers: []models.DockerContainer{{
			ID:     containerID,
			Name:   name,
			State:  "exited",
			Status: "Exited (1) seconds ago",
		}},
	}
}

// An override saved for a container's CPU threshold alone carries no
// DisableConnectivity, and used to turn that container's state alerts back
// on although the operator had turned them off for every container.
func TestDockerContainerThresholdOverrideKeepsDisabledStateDefault(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	cfg := m.GetConfig()
	cfg.DockerDefaults.StateDisableConnectivity = true
	cfg.Overrides = map[string]ThresholdConfig{
		dockerContainerOverrideKey("host-off", "web"): {CPU: &HysteresisThreshold{Trigger: 95, Clear: 90}},
	}
	m.UpdateConfig(cfg)

	host := exitedDockerHost("host-off", "container-off", "web")
	m.CheckDockerHost(host)
	m.CheckDockerHost(host)

	resourceID := DockerContainerResourceID(host.ID, "container-off", "")
	if testHasActiveAlert(t, m, fmt.Sprintf("docker-container-state-%s", resourceID)) {
		t.Fatal("a CPU-only override re-enabled container state alerts that the Docker default turns off")
	}
}

// The row's own offline control stores a severity, and that alone turns
// state alerts back on over a disabled default.
func TestDockerContainerSeverityOverrideReenablesStateAlerts(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	cfg := m.GetConfig()
	cfg.DockerDefaults.StateDisableConnectivity = true
	cfg.Overrides = map[string]ThresholdConfig{
		dockerContainerOverrideKey("host-on", "db"): {PoweredOffSeverity: AlertLevelCritical},
	}
	m.UpdateConfig(cfg)

	host := exitedDockerHost("host-on", "container-on", "db")
	m.CheckDockerHost(host)
	m.CheckDockerHost(host)

	resourceID := DockerContainerResourceID(host.ID, "container-on", "")
	alert, exists := testLookupActiveAlert(t, m, fmt.Sprintf("docker-container-state-%s", resourceID))
	if !exists {
		t.Fatal("an override with its own severity should re-enable container state alerts")
	}
	if alert.Level != AlertLevelCritical {
		t.Fatalf("alert level = %s, want critical from the override", alert.Level)
	}
}

func restartingDockerHost(hostID, containerID string, restarts int) models.DockerHost {
	return models.DockerHost{
		ID:          hostID,
		DisplayName: "Docker Host",
		Hostname:    "docker.local",
		Containers: []models.DockerContainer{{
			ID:           containerID,
			Name:         "flappy",
			State:        "running",
			Status:       "Up 1 second",
			RestartCount: restarts,
		}},
	}
}

func TestDockerRestartLoopOffAtZero(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name          string
		count, window int
		wantAlert     bool
	}{
		{name: "on", count: 3, window: 300, wantAlert: true},
		{name: "count off", count: 0, window: 300},
		{name: "window off", count: 3, window: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestManager(t)
			cfg := m.GetConfig()
			cfg.DockerDefaults.RestartCount = tc.count
			cfg.DockerDefaults.RestartWindow = tc.window
			m.UpdateConfig(cfg)

			hostID, containerID := "host-restart-off", "container-restart-off"
			m.CheckDockerHost(restartingDockerHost(hostID, containerID, 0))
			m.CheckDockerHost(restartingDockerHost(hostID, containerID, 5))

			resourceID := DockerContainerResourceID(hostID, containerID, "")
			got := testHasActiveAlert(t, m, fmt.Sprintf("docker-container-restart-loop-%s", resourceID))
			if got != tc.wantAlert {
				t.Fatalf("restart loop alert = %v, want %v (count %d, window %d)", got, tc.wantAlert, tc.count, tc.window)
			}
		})
	}
}

func memoryLimitDockerHost(hostID, containerID string, usedPct int64) models.DockerHost {
	return models.DockerHost{
		ID:          hostID,
		DisplayName: "Docker Host",
		Hostname:    "docker.local",
		Containers: []models.DockerContainer{{
			ID:          containerID,
			Name:        "memory-hog",
			State:       "running",
			Status:      "Up 10 minutes",
			MemoryUsage: usedPct * 1024 * 1024,
			MemoryLimit: 100 * 1024 * 1024,
		}},
	}
}

func TestDockerMemoryLimitLevelsOffAtZero(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		warn, crit int
		usedPct    int64
		wantLevel  AlertLevel // empty means no alert
	}{
		{name: "warning off, below critical", warn: 0, crit: 95, usedPct: 92},
		{name: "warning off, above critical", warn: 0, crit: 95, usedPct: 97, wantLevel: AlertLevelCritical},
		{name: "critical off, above both", warn: 90, crit: 0, usedPct: 97, wantLevel: AlertLevelWarning},
		{name: "both off", warn: 0, crit: 0, usedPct: 99},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestManager(t)
			cfg := m.GetConfig()
			cfg.DockerDefaults.MemoryWarnPct = tc.warn
			cfg.DockerDefaults.MemoryCriticalPct = tc.crit
			m.UpdateConfig(cfg)

			hostID, containerID := "host-memlimit-off", "container-memlimit-off"
			m.CheckDockerHost(memoryLimitDockerHost(hostID, containerID, tc.usedPct))

			resourceID := DockerContainerResourceID(hostID, containerID, "")
			alert, exists := testLookupActiveAlert(t, m, fmt.Sprintf("docker-container-memory-limit-%s", resourceID))
			if tc.wantLevel == "" {
				if exists {
					t.Fatalf("unexpected %s memory limit alert at %d%% (warn %d, crit %d)", alert.Level, tc.usedPct, tc.warn, tc.crit)
				}
				return
			}
			if !exists {
				t.Fatalf("expected %s memory limit alert at %d%% (warn %d, crit %d)", tc.wantLevel, tc.usedPct, tc.warn, tc.crit)
			}
			if alert.Level != tc.wantLevel {
				t.Fatalf("alert level = %s, want %s", alert.Level, tc.wantLevel)
			}
		})
	}
}

// The settings Off toggle sends -1. The normalizer used to turn it, and 0,
// back into the factory value, so Off never stuck for these thresholds.
func TestConfigUpdateKeepsDockerAndPMGThresholdsOff(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	update := []byte(`{
		"dockerDefaults": {"cpu": {"trigger": 80, "clear": 75}, "restartCount": -1, "restartWindow": 300, "memoryWarnPct": 0, "memoryCriticalPct": 95},
		"pmgDefaults": {"queueTotalWarning": -1, "queueTotalCritical": 0, "holdQueueWarn": 150}
	}`)
	if _, err := m.ApplyConfigUpdate(update); err != nil {
		t.Fatalf("ApplyConfigUpdate: %v", err)
	}
	cfg := m.GetConfig()

	docker := cfg.DockerDefaults
	if docker.RestartCount != 0 || docker.MemoryWarnPct != 0 {
		t.Fatalf("docker Off thresholds = restartCount %d, memoryWarnPct %d; want 0, 0", docker.RestartCount, docker.MemoryWarnPct)
	}
	if docker.RestartWindow != 300 || docker.MemoryCriticalPct != 95 {
		t.Fatalf("docker set thresholds = restartWindow %d, memoryCriticalPct %d; want 300, 95", docker.RestartWindow, docker.MemoryCriticalPct)
	}

	pmg := cfg.PMGDefaults
	if pmg.QueueTotalWarning != 0 || pmg.QueueTotalCritical != 0 {
		t.Fatalf("PMG Off thresholds = queueTotalWarning %d, queueTotalCritical %d; want 0, 0", pmg.QueueTotalWarning, pmg.QueueTotalCritical)
	}
	if pmg.HoldQueueWarn != 150 {
		t.Fatalf("PMG holdQueueWarn = %d, want the sent 150", pmg.HoldQueueWarn)
	}
	// A key the section omits is unset, not Off: it takes the factory value.
	if pmg.HoldQueueCritical != 300 || pmg.OldestMessageWarnMins != 30 {
		t.Fatalf("PMG omitted thresholds = holdQueueCritical %d, oldestMessageWarnMins %d; want factory 300, 30", pmg.HoldQueueCritical, pmg.OldestMessageWarnMins)
	}
}

// One half of a quarantine growth level set to Off used to make the spec
// invalid, which skipped the whole check, absolute thresholds included.
func TestPMGQuarantineGrowthHalfOffKeepsAbsoluteCheck(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	defaults := m.GetConfig().PMGDefaults
	defaults.QuarantineGrowthWarnMin = 0 // Off; QuarantineGrowthWarnPct stays 25
	pmg := models.PMGInstance{ID: "pmg-half-off", Name: "mail"}

	m.checkQuarantineMetric(pmg, "spam", defaults.QuarantineSpamWarn+500, nil, defaults)

	if !testHasActiveAlert(t, m, fmt.Sprintf("%s-quarantine-spam", pmg.ID)) {
		t.Fatal("spam quarantine above its absolute warning raised no alert while a growth level was half off")
	}
}

// The node temperature alert judges the primary CPU reading, the value the
// node's table, drawer headline and history show: a core above the package wins.
func TestCheckNodeTemperatureJudgesPrimaryCPUReading(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	configureUnifiedEvalManager(t, m, unifiedEvalBaseConfig())

	node := models.Node{
		ID:       "node/pve-hot-core",
		Name:     "pve-hot-core",
		Instance: "pve-hot-core",
		Status:   "online",
		CPU:      0.20,
		Memory:   models.Memory{Usage: 40},
		Disk:     models.Disk{Usage: 40},
		Temperature: &models.Temperature{
			Available:  true,
			HasCPU:     true,
			CPUPackage: 60,
			Cores:      []models.CoreTemp{{Core: 0, Temp: 58}, {Core: 1, Temp: 92}},
		},
	}
	m.CheckNode(node)

	m.mu.RLock()
	alert := testRequireActiveAlert(t, m, canonicalMetricStateID(node.ID, "temperature"))
	m.mu.RUnlock()
	if alert == nil {
		t.Fatal("expected node temperature alert from the hot core")
	}
	if want := *models.PrimaryCPUTemperatureCelsius(node.Temperature); alert.Value != want || want != 92 {
		t.Fatalf("alert value = %v, want the primary reading 92 (rule gave %v)", alert.Value, want)
	}
}

// ZFS pool and device alerts are raised under "<storage>/zfs-pool:..." ids
// that the resource registry cannot open; each names its storage so the
// Alerts overview can open the pool on the Storage page.
func TestZFSAlertsNameTheirStorage(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	storage := models.Storage{
		ID:       "pve1-local-zfs",
		Name:     "Local ZFS",
		Node:     "pve1",
		Instance: "lab",
		ZFSPool: &models.ZFSPool{
			Name:       "rpool",
			State:      "DEGRADED",
			ReadErrors: 3,
			Devices: []models.ZFSDevice{
				{Name: "sda", State: "FAULTED", ReadErrors: 3},
			},
		},
	}

	m.checkZFSPoolHealth(storage)

	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, id := range []string{
		buildCanonicalStateID("pve1-local-zfs/zfs-pool:rpool", "pve1-local-zfs/zfs-pool:rpool-state"),
		buildCanonicalStateID("pve1-local-zfs/zfs-pool:rpool", "pve1-local-zfs/zfs-pool:rpool-errors"),
		buildCanonicalStateID("pve1-local-zfs/zfs-pool:rpool/device:sda", "pve1-local-zfs/zfs-pool:rpool/device:sda-health"),
	} {
		alert := testRequireActiveAlert(t, m, id)
		if got := alert.Metadata["storageResourceId"]; got != "pve1-local-zfs" {
			t.Errorf("%s: storageResourceId = %v, want pve1-local-zfs", id, got)
		}
	}
}

func TestCapitalizeFirstMakesAStandaloneSummary(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"":             "",
		"paused":       "Paused",
		"Exited (137)": "Exited (137)",
		"unreachable":  "Unreachable",
		"élan":         "Élan",
	} {
		if got := capitalizeFirst(in); got != want {
			t.Fatalf("capitalizeFirst(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGuestBackupDisplayEditsFollowDefaultAfterReload(t *testing.T) {
	t.Parallel()
	for _, inherit := range []bool{true, false} {
		for _, initial := range []bool{true, false} {
			t.Run(fmt.Sprintf("inherit=%t/initial=%t", inherit, initial), func(t *testing.T) {
				m := newTestManager(t)
				cfg := m.GetConfig()
				cfg.Enabled = true
				cfg.BackupDefaults = BackupAlertConfig{Enabled: initial, WarningDays: 7, CriticalDays: 14}
				cfg.Overrides = map[string]ThresholdConfig{
					"guest:inst:100": {Backup: &BackupAlertConfig{
						Enabled: initial, InheritEnabled: inherit,
						ExcludeFromCoverage: true, FreshHours: 36, StaleHours: 72,
					}},
				}
				m.UpdateConfig(cfg)
				rollups, guests, byID, key := backupTestFixtures(time.Now(), 10)
				for _, enabled := range []bool{initial, !initial, initial} {
					data, err := json.Marshal(m.GetConfig())
					if err != nil {
						t.Fatal(err)
					}
					var reloaded AlertConfig
					if err := json.Unmarshal(data, &reloaded); err != nil {
						t.Fatal(err)
					}
					reloaded.BackupDefaults.Enabled = enabled
					m.UpdateConfig(reloaded)
					want := initial
					if inherit {
						want = enabled
					}
					got := findBackupOverride(t, m)
					if got.Enabled != want || got.InheritEnabled != inherit || !got.ExcludeFromCoverage || got.FreshHours != 36 {
						t.Fatalf("default=%t, unexpected override: %+v", enabled, got)
					}
					m.CheckBackups(rollups, guests, byID)
					active := testHasActiveAlert(t, m, "backup-age-"+sanitizeAlertKey(key))
					if active != want {
						t.Fatalf("default=%t, active=%t, want %t", enabled, active, want)
					}
				}
			})
		}
	}
}

func TestGuestBackupInheritEnabledPartialUpdateAndDefaults(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.BackupDefaults = BackupAlertConfig{
		InheritEnabled: true,
		Enabled:        true,
		WarningDays:    7,
		CriticalDays:   14,
	}
	cfg.Overrides = map[string]ThresholdConfig{
		"guest:inst:100": {Backup: &BackupAlertConfig{
			InheritEnabled:      true,
			Enabled:             false,
			ExcludeFromCoverage: true,
			FreshHours:          36,
			StaleHours:          72,
		}},
		"guest:inst:101": {Backup: &BackupAlertConfig{
			Enabled:             true,
			ExcludeFromCoverage: true,
		}},
	}
	m.UpdateConfig(cfg)

	saved := m.GetConfig()
	if saved.BackupDefaults.InheritEnabled {
		t.Fatalf("expected global BackupDefaults.InheritEnabled to be cleared")
	}
	if !saved.Overrides["guest:inst:100"].Backup.Enabled || !saved.Overrides["guest:inst:100"].Backup.InheritEnabled {
		t.Fatalf("expected inheriting override to resolve Enabled=true, got %+v", saved.Overrides["guest:inst:100"].Backup)
	}

	// Partial update toggling backupDefaults.enabled without sending overrides (#7621).
	afterOff, err := m.ApplyConfigUpdate([]byte(`{"backupDefaults":{"enabled":false}}`))
	if err != nil {
		t.Fatalf("ApplyConfigUpdate failed: %v", err)
	}
	if afterOff.Overrides["guest:inst:100"].Backup.Enabled {
		t.Fatalf("expected inheriting override to follow partial default-off update, got %+v", afterOff.Overrides["guest:inst:100"].Backup)
	}
	if !afterOff.Overrides["guest:inst:100"].Backup.InheritEnabled || afterOff.Overrides["guest:inst:100"].Backup.FreshHours != 36 {
		t.Fatalf("expected inheriting override display fields to survive partial update, got %+v", afterOff.Overrides["guest:inst:100"].Backup)
	}
	if !afterOff.Overrides["guest:inst:101"].Backup.Enabled || afterOff.Overrides["guest:inst:101"].Backup.InheritEnabled {
		t.Fatalf("expected explicit unmarked override to remain enabled, got %+v", afterOff.Overrides["guest:inst:101"].Backup)
	}
	if !afterOff.BackupAlertsEnabled() {
		t.Fatalf("expected BackupAlertsEnabled=true while explicit override remains enabled")
	}

	// Removing the explicit override leaves only the inheriting override, so BackupAlertsEnabled must be false.
	delete(afterOff.Overrides, "guest:inst:101")
	m.UpdateConfig(afterOff)
	afterDelete := m.GetConfig()
	if afterDelete.BackupAlertsEnabled() {
		t.Fatalf("expected BackupAlertsEnabled=false when default is off and only inheritEnabled override exists")
	}
}

func TestGuestBackupInheritEnabledPreviewDraft(t *testing.T) {
	t.Parallel()
	m := newTestManager(t)
	m.ClearActiveAlerts()
	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.BackupDefaults = BackupAlertConfig{Enabled: true, WarningDays: 7, CriticalDays: 14}
	cfg.Overrides = map[string]ThresholdConfig{
		"guest:inst:100": {Backup: &BackupAlertConfig{
			InheritEnabled:      true,
			Enabled:             true,
			ExcludeFromCoverage: true,
			FreshHours:          36,
			StaleHours:          72,
		}},
	}
	m.UpdateConfig(cfg)

	rollups, guests, byID, _ := backupTestFixtures(time.Now(), 10)

	// Draft turns global backup alerts off: stored inheritEnabled override must neither
	// keep PreviewAlertsEnabled true nor count a new alert in preview.
	offDraft := BackupAlertPreviewDraft{
		BackupDefaults: BackupAlertConfig{Enabled: false, WarningDays: 7, CriticalDays: 14},
	}
	if backupsEnabled, _ := m.PreviewAlertsEnabled(offDraft); backupsEnabled {
		t.Fatalf("expected PreviewAlertsEnabled=false when draft default is off and override has inheritEnabled=true")
	}
	if count := m.PreviewBackupAlertsDraft(offDraft, rollups, guests, byID, nil); count != 0 {
		t.Fatalf("expected 0 preview backup alerts when draft default is off, got %d", count)
	}

	// Draft turns global backup alerts on with a draft inheritEnabled override carrying stale Enabled=false:
	// preview must follow draft.BackupDefaults.Enabled=true and report 1 alert.
	onDraft := BackupAlertPreviewDraft{
		BackupDefaults: BackupAlertConfig{Enabled: true, WarningDays: 7, CriticalDays: 14},
		Overrides: map[string]ThresholdConfig{
			"guest:inst:100": {Backup: &BackupAlertConfig{
				InheritEnabled:      true,
				Enabled:             false,
				ExcludeFromCoverage: true,
				FreshHours:          36,
				StaleHours:          72,
			}},
		},
	}
	if backupsEnabled, _ := m.PreviewAlertsEnabled(onDraft); !backupsEnabled {
		t.Fatalf("expected PreviewAlertsEnabled=true when draft default is on")
	}
	if count := m.PreviewBackupAlertsDraft(onDraft, rollups, guests, byID, nil); count != 1 {
		t.Fatalf("expected 1 preview backup alert when draft default is on with inheritEnabled override, got %d", count)
	}
}
