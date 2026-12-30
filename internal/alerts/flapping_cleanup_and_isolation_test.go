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

func TestCleanupPreservesInWindowFlappingHistoryAndUnexpiredSuppression(t *testing.T) {
	t.Parallel()

	m := newTestManager(t)
	now := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	m.mu.Lock()
	m.now = func() time.Time { return now }
	m.mu.Unlock()

	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	cfg.AutoAcknowledgeAfterHours = 0
	cfg.Schedule.Cooldown = 0
	cfg.Schedule.QuietHours.Enabled = false
	cfg.FlappingEnabled = true
	cfg.FlappingThreshold = 4
	cfg.FlappingWindowSeconds = 300
	cfg.FlappingCooldownMinutes = 36 * 60 // Exceeds 24h StaleTrackingThreshold to test hourly sweep coherence.
	m.UpdateConfig(cfg)

	var delivered atomic.Int32
	m.SetAlertCallback(func(*Alert) { delivered.Add(1) })

	storageKey, alert := testNewCanonicalAlert("pve1:node1:100", canonicalMetricSpecID("pve1:node1:100", "cpu"), string(alertspecs.AlertSpecKindMetricThreshold), "cpu")
	alert.Level = AlertLevelWarning
	trackingKey := canonicalTrackingKeyForAlert(alert)

	fireAndResolve := func(at time.Time) bool {
		t.Helper()
		now = at
		occ := alert.Clone()
		occ.StartTime = at
		occ.LastSeen = at
		occ.flappingCounted = false
		m.mu.Lock()
		m.activeAlerts[storageKey] = occ
		sent := m.dispatchAlert(occ, false)
		delete(m.activeAlerts, storageKey)
		m.mu.Unlock()
		return sent
	}

	// Three flaps inside the 5-minute window, leaving the alert inactive between flaps.
	for i := range 3 {
		if !fireAndResolve(now.Add(30 * time.Second)) {
			t.Fatalf("flap %d should have delivered before threshold", i+1)
		}
	}

	// A periodic 10-minute Cleanup tick while the alert is briefly resolved must
	// not wipe in-window flapping history before the 4th flap arrives.
	now = now.Add(30 * time.Second)
	m.Cleanup(time.Hour)

	m.mu.RLock()
	historyAfterCleanup := len(m.flappingHistory[trackingKey])
	m.mu.RUnlock()
	if historyAfterCleanup != 3 {
		t.Fatalf("flappingHistory len after in-window Cleanup = %d, want 3", historyAfterCleanup)
	}

	// 4th flap inside the window must now trigger flapping suppression.
	if fireAndResolve(now.Add(30 * time.Second)) {
		t.Fatal("4th flap inside window was not suppressed after periodic Cleanup")
	}
	if delivered.Load() != 3 {
		t.Fatalf("delivered = %d, want 3", delivered.Load())
	}

	// Advance past the 24h stale threshold while the 36h flapping cooldown is
	// still active: hourly cleanupStaleMaps must not tear flappingActive away
	// from the unexpired suppressedUntil deadline.
	now = now.Add(25 * time.Hour)
	m.cleanupStaleMaps()

	m.mu.RLock()
	activeDuringCooldown := m.flappingActive[trackingKey]
	until, hasUntil := m.suppressedUntil[trackingKey]
	m.mu.RUnlock()
	if !activeDuringCooldown || !hasUntil || !until.After(now) {
		t.Fatalf("hourly cleanup broke unexpired flapping cooldown: active=%v hasUntil=%v until=%v now=%v",
			activeDuringCooldown, hasUntil, until, now)
	}

	// Once the cooldown expires and a stale inactive burst ages past the
	// flapping window, Cleanup retires both history and active state.
	now = until.Add(time.Minute)
	m.Cleanup(time.Hour)

	m.mu.RLock()
	_, hasHist := m.flappingHistory[trackingKey]
	_, hasFlag := m.flappingActive[trackingKey]
	_, hasSup := m.suppressedUntil[trackingKey]
	m.mu.RUnlock()
	if hasHist || hasFlag || hasSup {
		t.Fatalf("expired flapping episode leaked after Cleanup: hist=%v flag=%v sup=%v", hasHist, hasFlag, hasSup)
	}

	// Separate stale inactive history outside FlappingWindowSeconds is pruned.
	m.mu.Lock()
	m.flappingHistory["stale-inactive"] = []time.Time{now.Add(-10 * time.Minute)}
	m.flappingActive["stale-inactive"] = true
	m.mu.Unlock()
	m.Cleanup(time.Hour)
	m.mu.RLock()
	_, staleHist := m.flappingHistory["stale-inactive"]
	_, staleFlag := m.flappingActive["stale-inactive"]
	m.mu.RUnlock()
	if staleHist || staleFlag {
		t.Fatalf("stale inactive flapping entry not pruned: hist=%v flag=%v", staleHist, staleFlag)
	}
}

func TestSuppressGuestAlertsDoesNotCollideOnNumericPrefixOrDropIndependentState(t *testing.T) {
	t.Parallel()

	m := newTestManager(t)
	now := time.Date(2026, 12, 29, 9, 10, 0, 0, time.UTC)
	m.mu.Lock()
	m.now = func() time.Time { return now }
	m.mu.Unlock()

	guest100 := "pve1:node1:100"
	guest1000 := "pve1:node1:1000"

	g100CPUKey, g100CPU := testNewCanonicalAlert(guest100, canonicalMetricSpecID(guest100, "cpu"), string(alertspecs.AlertSpecKindMetricThreshold), "cpu")
	g1000CPUKey, g1000CPU := testNewCanonicalAlert(guest1000, canonicalMetricSpecID(guest1000, "cpu"), string(alertspecs.AlertSpecKindMetricThreshold), "cpu")
	g1000LegacyKey := guest1000 + "-memory"
	g1000Legacy := &Alert{ID: g1000LegacyKey, ResourceID: guest1000, Type: "memory", Level: AlertLevelWarning, StartTime: now, LastSeen: now}

	reqSpec := canonicalDiscreteStateSpecID(guest100, requestedAlertStateKey("req-1"))
	reqKey := requestedAlertStateID("req-1", guest100)
	reqAlert := &Alert{
		ID: reqKey, ResourceID: guest100, Type: RequestedDownAlertType, Level: AlertLevelWarning,
		StartTime: now, LastSeen: now, CanonicalSpecID: reqSpec, CanonicalState: reqKey,
		CanonicalKind: string(alertspecs.AlertSpecKindDiscreteState),
	}
	pkgSpec := guest100 + packageUpdateSpec
	pkgKey := buildCanonicalStateID(guest100, pkgSpec)
	pkgAlert := &Alert{
		ID: pkgKey, ResourceID: guest100, Type: packageUpdateAlert, Level: AlertLevelWarning,
		StartTime: now, LastSeen: now, CanonicalSpecID: pkgSpec, CanonicalState: pkgKey,
	}
	availKey := guest100 + "::provider-incident:avail-1"
	availAlert := &Alert{
		ID: availKey, ResourceID: guest100, Type: "resource-incident", Level: AlertLevelCritical,
		StartTime: now, LastSeen: now, CanonicalKind: string(alertspecs.AlertSpecKindProviderIncident),
		Metadata: map[string]interface{}{
			"incidentProvider": string(unifiedresources.SourceAvailability),
			"incidentNativeID": "avail-1",
		},
	}
	backupSpec := guest100 + "-backup-age"
	backupKey := buildCanonicalStateID(guest100, backupSpec)
	backupAlert := &Alert{
		ID: backupKey, ResourceID: guest100, Type: "backup-age", Level: AlertLevelWarning,
		StartTime: now, LastSeen: now, CanonicalSpecID: backupSpec, CanonicalState: backupKey,
	}
	snapResource := guest100 + "/snapshot:pre-upgrade"
	snapSpec := snapResource + "-age"
	snapKey := buildCanonicalStateID(snapResource, snapSpec)
	snapAlert := &Alert{
		ID: snapKey, ResourceID: snapResource, Type: "snapshot-age", Level: AlertLevelWarning,
		StartTime: now, LastSeen: now, CanonicalSpecID: snapSpec, CanonicalState: snapKey,
	}

	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.DisableAllGuests = true
	cfg.BackupDefaults = BackupAlertConfig{Enabled: true, WarningDays: 7, CriticalDays: 14}
	cfg.SnapshotDefaults = SnapshotAlertConfig{Enabled: true, WarningDays: 7, CriticalDays: 14}
	cfg.PackageUpdateMinimum = 1
	m.UpdateConfig(cfg)

	m.mu.Lock()
	for k, a := range map[string]*Alert{
		g100CPUKey:     g100CPU,
		g1000CPUKey:    g1000CPU,
		g1000LegacyKey: g1000Legacy,
		reqKey:         reqAlert,
		pkgKey:         pkgAlert,
		availKey:       availAlert,
		backupKey:      backupAlert,
		snapKey:        snapAlert,
	} {
		m.activeAlerts[k] = a
	}
	// Pending runs in m.core for guest100 (metric + independent + backup + snapshot) and guest1000.
	rule := reducer.DiscreteRule{Confirmations: 3}
	m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: guest100, Key: canonicalMetricSpecID(guest100, "memory"), Matched: true, Severity: reducer.SeverityWarning, ObservedAt: now}, rule)
	m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: guest100, Key: reqSpec, Matched: true, Severity: reducer.SeverityWarning, ObservedAt: now}, rule)
	m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: guest100, Key: pkgSpec, Matched: true, Severity: reducer.SeverityWarning, ObservedAt: now}, rule)
	m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: guest100, Key: backupSpec, Matched: true, Severity: reducer.SeverityWarning, ObservedAt: now}, rule)
	m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: snapResource, Key: snapSpec, Matched: true, Severity: reducer.SeverityWarning, ObservedAt: now}, rule)
	m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: guest1000, Key: canonicalMetricSpecID(guest1000, "memory"), Matched: true, Severity: reducer.SeverityWarning, ObservedAt: now}, rule)

	for _, k := range []string{g100CPUKey, g1000CPUKey, g1000LegacyKey, reqKey, pkgKey, availKey, backupKey} {
		m.recentAlerts[k] = &Alert{ID: k, StartTime: now, LastSeen: now}
		m.suppressedUntil[k] = now.Add(time.Hour)
		m.alertRateLimit[k] = []time.Time{now}
	}
	m.mu.Unlock()

	// Step 1: DisableAllGuests suppresses guest100 via CheckGuest (includeRecovery=false).
	m.CheckGuest(models.VM{ID: guest100, Name: "vm-100", Node: "node1", Instance: "pve1", VMID: 100, Status: "running", CPU: 0.95}, "pve1")

	m.mu.RLock()
	if m.hasActiveAlertNoLock(g100CPUKey) {
		t.Error("guest100 CPU alert should be cleared")
	}
	if testCoreIsPending(m, guest100, canonicalMetricSpecID(guest100, "memory")) {
		t.Error("guest100 pending memory run should be cleared")
	}
	for name, key := range map[string]string{
		"guest1000 canonical CPU": g1000CPUKey,
		"guest1000 legacy memory": g1000LegacyKey,
		"guest100 requested":      reqKey,
		"guest100 package update": pkgKey,
		"guest100 availability":   availKey,
		"guest100 backup-age":     backupKey,
		"guest100 snapshot-age":   snapKey,
	} {
		if !m.hasActiveAlertNoLock(key) {
			t.Errorf("%s alert was wrongly cleared when suppressing %s", name, guest100)
		}
	}
	for name, check := range map[string]bool{
		"guest1000 pending memory":    testCoreIsPending(m, guest1000, canonicalMetricSpecID(guest1000, "memory")),
		"guest100 pending requested":  testCoreIsPending(m, guest100, reqSpec),
		"guest100 pending package":    testCoreIsPending(m, guest100, pkgSpec),
		"guest100 pending backup-age": testCoreIsPending(m, guest100, backupSpec),
		"guest100 pending snapshot":   testCoreIsPending(m, snapResource, snapSpec),
	} {
		if !check {
			t.Errorf("%s was wrongly dropped", name)
		}
	}
	for _, preservedKey := range []string{g1000CPUKey, g1000LegacyKey, reqKey, pkgKey, availKey, backupKey} {
		if _, ok := m.alertRateLimit[preservedKey]; !ok {
			t.Errorf("alertRateLimit[%q] was wrongly deleted", preservedKey)
		}
		if _, ok := m.suppressedUntil[preservedKey]; !ok {
			t.Errorf("suppressedUntil[%q] was wrongly deleted", preservedKey)
		}
	}
	m.mu.RUnlock()

	// Step 2: Per-guest disable (includeRecovery=true) clears guest100 backup/snapshot
	// alerts and pending runs while STILL preserving guest1000 and independent alerts.
	if !m.suppressGuestAlerts(guest100) {
		t.Fatal("expected guest100 backup/snapshot alerts to clear on per-guest suppression")
	}

	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.hasActiveAlertNoLock(backupKey) || m.hasActiveAlertNoLock(snapKey) {
		t.Error("guest100 backup/snapshot alerts should clear on per-guest suppression")
	}
	if testCoreIsPending(m, guest100, backupSpec) || testCoreIsPending(m, snapResource, snapSpec) {
		t.Error("guest100 pending backup/snapshot runs should clear on per-guest suppression")
	}
	for _, preservedKey := range []string{g1000CPUKey, g1000LegacyKey, reqKey, pkgKey, availKey} {
		if !m.hasActiveAlertNoLock(preservedKey) {
			t.Errorf("active alert %q was wrongly cleared on per-guest suppression of %s", preservedKey, guest100)
		}
	}
	if !testCoreIsPending(m, guest100, reqSpec) || !testCoreIsPending(m, guest100, pkgSpec) {
		t.Error("independent pending runs on guest100 were wrongly dropped on per-guest suppression")
	}
}

func TestConfigSaveAndDockerMutePreserveIndependentAlertsAndResolveCanonicalOverrides(t *testing.T) {
	t.Parallel()

	t.Run("global family disables preserve availability, requested, and package alerts", func(t *testing.T) {
		m := newTestManager(t)
		now := time.Date(2026, 12, 29, 9, 15, 0, 0, time.UTC)

		makeAlert := func(id, resID, typ, resType string, extra map[string]interface{}) *Alert {
			meta := map[string]interface{}{"resourceType": resType}
			for k, v := range extra {
				meta[k] = v
			}
			return &Alert{ID: id, ResourceID: resID, Type: typ, Level: AlertLevelWarning, StartTime: now, LastSeen: now, Metadata: meta}
		}

		// Native alerts that MUST resolve when their family switch disables them.
		nativeKeys := []string{
			"docker-container-cpu-c1",
			"docker-service-health-svc1",
			"k8s-pod-cpu-1",
			"truenas-sys-cpu-1",
			"vmware-vm-cpu-1",
		}
		// Independent alerts on the same resources that MUST survive family disables.
		independent := map[string]*Alert{
			"avail-docker-container": makeAlert("avail-docker-container", "docker:h1/c1", "resource-incident", "app-container", map[string]interface{}{
				"incidentProvider": string(unifiedresources.SourceAvailability), "incidentNativeID": "chk-c1",
			}),
			"req-docker-service": makeAlert("req-docker-service", "docker:h1/service/svc1", RequestedDownAlertType, "docker-service", nil),
			"avail-k8s-pod": makeAlert("avail-k8s-pod", "k8s:c1:pod:ns:p1", "resource-incident", "pod", map[string]interface{}{
				"incidentProvider": string(unifiedresources.SourceAvailability), "incidentNativeID": "chk-pod",
			}),
			"avail-truenas": makeAlert("avail-truenas", "truenas:tn1", "resource-incident", "truenas-system", map[string]interface{}{
				"incidentProvider": string(unifiedresources.SourceAvailability), "incidentNativeID": "chk-tn1",
			}),
			"req-vmware": makeAlert("req-vmware", "vmware:vc1:vm-1", RequestedCPUAlertType, "vmware-vm", nil),
		}

		m.mu.Lock()
		m.activeAlerts["docker-container-cpu-c1"] = makeAlert("docker-container-cpu-c1", "docker:h1/c1", "cpu", "app-container", nil)
		m.activeAlerts["docker-service-health-svc1"] = makeAlert("docker-service-health-svc1", "docker:h1/service/svc1", "docker-service-health", "docker-service", nil)
		m.activeAlerts["k8s-pod-cpu-1"] = makeAlert("k8s-pod-cpu-1", "k8s:c1:pod:ns:p1", "cpu", "pod", nil)
		m.activeAlerts["truenas-sys-cpu-1"] = makeAlert("truenas-sys-cpu-1", "truenas:tn1", "cpu", "truenas-system", nil)
		m.activeAlerts["vmware-vm-cpu-1"] = makeAlert("vmware-vm-cpu-1", "vmware:vc1:vm-1", "cpu", "vmware-vm", nil)
		for k, a := range independent {
			m.activeAlerts[k] = a
		}
		m.mu.Unlock()

		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.PackageUpdateMinimum = 1
		cfg.DisableAllDockerContainers = true
		cfg.DisableAllDockerServices = true
		cfg.DisableAllKubernetes = true
		cfg.DisableAllTrueNAS = true
		cfg.DisableAllVMware = true
		m.UpdateConfig(cfg)

		m.mu.RLock()
		defer m.mu.RUnlock()
		for _, k := range nativeKeys {
			if m.hasActiveAlertNoLock(k) {
				t.Errorf("native alert %q should have resolved on family disable", k)
			}
		}
		for k := range independent {
			if !m.hasActiveAlertNoLock(k) {
				t.Errorf("independent alert %q was wrongly resolved by family disable", k)
			}
		}
	})

	t.Run("DockerMutedContainerHosts preserves independent alerts, pending runs, and availability intent", func(t *testing.T) {
		m := newTestManager(t)
		now := time.Date(2026, 12, 29, 9, 20, 0, 0, time.UTC)
		containerRes := "docker:h1/c1"
		reqSpec := canonicalDiscreteStateSpecID(containerRes, requestedAlertStateKey("req-c1"))

		m.mu.Lock()
		m.activeAlerts["native-c1"] = &Alert{
			ID: "native-c1", ResourceID: containerRes, Type: "cpu", Level: AlertLevelWarning,
			StartTime: now, LastSeen: now, Metadata: map[string]interface{}{"resourceType": "app-container", "hostId": "h1"},
		}
		m.activeAlerts["avail-c1"] = &Alert{
			ID: "avail-c1", ResourceID: containerRes, Type: "resource-incident", Level: AlertLevelCritical,
			StartTime: now, LastSeen: now, Metadata: map[string]interface{}{
				"resourceType":     "app-container",
				"incidentProvider": string(unifiedresources.SourceAvailability),
				"incidentNativeID": "chk-c1",
			},
		}
		rule := reducer.DiscreteRule{Confirmations: 3}
		m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: containerRes, Key: canonicalMetricSpecID(containerRes, "memory"), Matched: true, Severity: reducer.SeverityWarning, ObservedAt: now}, rule)
		m.core.ApplyDiscrete(reducer.DiscreteSignal{ResourceID: containerRes, Key: reqSpec, Matched: true, Severity: reducer.SeverityWarning, ObservedAt: now}, rule)
		m.intentPending["metric-intent"] = IntentPendingState{ResourceID: containerRes, Signal: MetricAlertIntentSignal("cpu")}
		m.intentPending["avail-intent"] = IntentPendingState{ResourceID: containerRes, Signal: string(AlertIntentSignalAvailability)}
		m.mu.Unlock()

		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.DockerMutedContainerHosts = map[string]bool{"h1": true}
		m.UpdateConfig(cfg)

		m.mu.RLock()
		defer m.mu.RUnlock()
		if m.hasActiveAlertNoLock("native-c1") {
			t.Error("native Docker container alert should resolve when runtime is muted")
		}
		if !m.hasActiveAlertNoLock("avail-c1") {
			t.Error("availability check alert on muted Docker container was wrongly resolved")
		}
		if testCoreIsPending(m, containerRes, canonicalMetricSpecID(containerRes, "memory")) {
			t.Error("native pending metric run on muted Docker container should be dropped")
		}
		if !testCoreIsPending(m, containerRes, reqSpec) {
			t.Error("pending Patrol requested run on muted Docker container was wrongly dropped")
		}
		if _, ok := m.intentPending["metric-intent"]; ok {
			t.Error("native metric intent pending should be cleared when runtime is muted")
		}
		if _, ok := m.intentPending["avail-intent"]; !ok {
			t.Error("availability intent pending on muted Docker container was wrongly cleared")
		}
	})

	t.Run("UpdateConfig resolves PMG and Docker service alerts via canonical registry overrides", func(t *testing.T) {
		m := newTestManager(t)
		now := time.Date(2026, 12, 29, 9, 25, 0, 0, time.UTC)

		m.SetResourceIntentIdentityResolver(func(resourceID string) (string, bool) {
			switch resourceID {
			case "pmg-1":
				return "pmg:canonical-1", true
			case "docker:h1/service/svc1":
				return "docker-service:canonical-svc1", true
			default:
				return "", false
			}
		})

		pmgAlertKey := canonicalConnectivityStateID("pmg-1")
		svcAlertKey := "docker-service-health-docker:h1/service/svc1"
		m.mu.Lock()
		m.activeAlerts[pmgAlertKey] = &Alert{
			ID: pmgAlertKey, ResourceID: "pmg-1", Type: "offline", Level: AlertLevelCritical,
			CanonicalKind: string(alertspecs.AlertSpecKindConnectivity),
			StartTime:     now, LastSeen: now, Metadata: map[string]interface{}{"resourceType": "pmg"},
		}
		m.activeAlerts[svcAlertKey] = &Alert{
			ID: svcAlertKey, ResourceID: "docker:h1/service/svc1", Type: "docker-service-health", Level: AlertLevelWarning,
			StartTime: now, LastSeen: now, Metadata: map[string]interface{}{"resourceType": "docker-service"},
		}
		m.mu.Unlock()

		cfg := m.GetConfig()
		cfg.Enabled = true
		cfg.Overrides["pmg:canonical-1"] = ThresholdConfig{Disabled: true}
		cfg.Overrides["docker-service:canonical-svc1"] = ThresholdConfig{Disabled: true}
		m.UpdateConfig(cfg)

		m.mu.RLock()
		defer m.mu.RUnlock()
		if m.hasActiveAlertNoLock(pmgAlertKey) {
			t.Error("PMG alert should resolve immediately when disabled via canonical registry override")
		}
		if m.hasActiveAlertNoLock(svcAlertKey) {
			t.Error("Docker service alert should resolve immediately when disabled via canonical registry override")
		}
	})
}
