package mock

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

var mockEnvKeys = []string{
	"PULSE_MOCK_MODE",
	"PULSE_MOCK_NODES",
	"PULSE_MOCK_VMS_PER_NODE",
	"PULSE_MOCK_LXCS_PER_NODE",
	"PULSE_MOCK_DOCKER_HOSTS",
	"PULSE_MOCK_DOCKER_CONTAINERS",
	"PULSE_MOCK_GENERIC_HOSTS",
	"PULSE_MOCK_K8S_CLUSTERS",
	"PULSE_MOCK_K8S_NODES",
	"PULSE_MOCK_K8S_PODS",
	"PULSE_MOCK_K8S_DEPLOYMENTS",
	"PULSE_MOCK_RANDOM_METRICS",
	"PULSE_MOCK_STOPPED_PERCENT",
	"PULSE_MOCK_UPDATE_INTERVAL",
}

func resetMockIntegrationState(t *testing.T) {
	t.Helper()

	stopUpdateLoopLocked()
	dataMu.Lock()
	mockGraph = emptyFixtureGraph()
	mockConfig = DefaultConfig
	dataMu.Unlock()
	setMockUpdateInterval(DefaultConfig.UpdateInterval)
	metricCohort.Store(0)
	enabled.Store(false)

	for _, key := range mockEnvKeys {
		_ = os.Unsetenv(key)
	}

	t.Cleanup(func() {
		stopUpdateLoopLocked()
		dataMu.Lock()
		mockGraph = emptyFixtureGraph()
		mockConfig = DefaultConfig
		dataMu.Unlock()
		setMockUpdateInterval(DefaultConfig.UpdateInterval)
		metricCohort.Store(0)
		enabled.Store(false)
		for _, key := range mockEnvKeys {
			_ = os.Unsetenv(key)
		}
	})
}

func TestLoadMockConfigAppliesValidEnvironmentOverrides(t *testing.T) {
	resetMockIntegrationState(t)

	t.Setenv("PULSE_MOCK_NODES", "12")
	t.Setenv("PULSE_MOCK_VMS_PER_NODE", "3")
	t.Setenv("PULSE_MOCK_LXCS_PER_NODE", "4")
	t.Setenv("PULSE_MOCK_DOCKER_HOSTS", "5")
	t.Setenv("PULSE_MOCK_DOCKER_CONTAINERS", "6")
	t.Setenv("PULSE_MOCK_GENERIC_HOSTS", "7")
	t.Setenv("PULSE_MOCK_K8S_CLUSTERS", "2")
	t.Setenv("PULSE_MOCK_K8S_NODES", "8")
	t.Setenv("PULSE_MOCK_K8S_PODS", "30")
	t.Setenv("PULSE_MOCK_K8S_DEPLOYMENTS", "9")
	t.Setenv("PULSE_MOCK_RANDOM_METRICS", "false")
	t.Setenv("PULSE_MOCK_STOPPED_PERCENT", "35")
	t.Setenv("PULSE_MOCK_UPDATE_INTERVAL", "15s")

	cfg := LoadMockConfig()

	if cfg.NodeCount != 12 {
		t.Fatalf("expected node count override, got %d", cfg.NodeCount)
	}
	if cfg.VMsPerNode != 3 {
		t.Fatalf("expected vm count override, got %d", cfg.VMsPerNode)
	}
	if cfg.LXCsPerNode != 4 {
		t.Fatalf("expected lxc count override, got %d", cfg.LXCsPerNode)
	}
	if cfg.DockerHostCount != 5 {
		t.Fatalf("expected docker host override, got %d", cfg.DockerHostCount)
	}
	if cfg.DockerContainersPerHost != 6 {
		t.Fatalf("expected docker container override, got %d", cfg.DockerContainersPerHost)
	}
	if cfg.GenericHostCount != 7 {
		t.Fatalf("expected generic host override, got %d", cfg.GenericHostCount)
	}
	if cfg.K8sClusterCount != 2 {
		t.Fatalf("expected k8s cluster override, got %d", cfg.K8sClusterCount)
	}
	if cfg.K8sNodesPerCluster != 8 {
		t.Fatalf("expected k8s node override, got %d", cfg.K8sNodesPerCluster)
	}
	if cfg.K8sPodsPerCluster != 30 {
		t.Fatalf("expected k8s pod override, got %d", cfg.K8sPodsPerCluster)
	}
	if cfg.K8sDeploymentsPerCluster != 9 {
		t.Fatalf("expected k8s deployment override, got %d", cfg.K8sDeploymentsPerCluster)
	}
	if cfg.RandomMetrics {
		t.Fatalf("expected random metrics to be false")
	}
	if cfg.StoppedPercent != 0.35 {
		t.Fatalf("expected stopped percent 0.35, got %f", cfg.StoppedPercent)
	}
	if cfg.UpdateInterval != 15*time.Second {
		t.Fatalf("expected update interval 15s, got %s", cfg.UpdateInterval)
	}
}

func TestLoadMockConfigIgnoresInvalidOrOutOfRangeValues(t *testing.T) {
	resetMockIntegrationState(t)

	t.Setenv("PULSE_MOCK_NODES", "0")
	t.Setenv("PULSE_MOCK_VMS_PER_NODE", "-1")
	t.Setenv("PULSE_MOCK_LXCS_PER_NODE", "invalid")
	t.Setenv("PULSE_MOCK_DOCKER_HOSTS", "-2")
	t.Setenv("PULSE_MOCK_DOCKER_CONTAINERS", "bad")
	t.Setenv("PULSE_MOCK_GENERIC_HOSTS", "-3")
	t.Setenv("PULSE_MOCK_K8S_CLUSTERS", "bad")
	t.Setenv("PULSE_MOCK_K8S_NODES", "-4")
	t.Setenv("PULSE_MOCK_K8S_PODS", "bad")
	t.Setenv("PULSE_MOCK_K8S_DEPLOYMENTS", "-5")
	t.Setenv("PULSE_MOCK_STOPPED_PERCENT", "not-a-number")
	t.Setenv("PULSE_MOCK_UPDATE_INTERVAL", "bad")

	cfg := LoadMockConfig()

	if cfg.NodeCount != DefaultConfig.NodeCount {
		t.Fatalf("expected default node count, got %d", cfg.NodeCount)
	}
	if cfg.VMsPerNode != DefaultConfig.VMsPerNode {
		t.Fatalf("expected default vm count, got %d", cfg.VMsPerNode)
	}
	if cfg.LXCsPerNode != DefaultConfig.LXCsPerNode {
		t.Fatalf("expected default lxc count, got %d", cfg.LXCsPerNode)
	}
	if cfg.DockerHostCount != DefaultConfig.DockerHostCount {
		t.Fatalf("expected default docker host count, got %d", cfg.DockerHostCount)
	}
	if cfg.DockerContainersPerHost != DefaultConfig.DockerContainersPerHost {
		t.Fatalf("expected default docker container count, got %d", cfg.DockerContainersPerHost)
	}
	if cfg.GenericHostCount != DefaultConfig.GenericHostCount {
		t.Fatalf("expected default generic host count, got %d", cfg.GenericHostCount)
	}
	if cfg.K8sClusterCount != DefaultConfig.K8sClusterCount {
		t.Fatalf("expected default k8s cluster count, got %d", cfg.K8sClusterCount)
	}
	if cfg.K8sNodesPerCluster != DefaultConfig.K8sNodesPerCluster {
		t.Fatalf("expected default k8s nodes count, got %d", cfg.K8sNodesPerCluster)
	}
	if cfg.K8sPodsPerCluster != DefaultConfig.K8sPodsPerCluster {
		t.Fatalf("expected default k8s pods count, got %d", cfg.K8sPodsPerCluster)
	}
	if cfg.K8sDeploymentsPerCluster != DefaultConfig.K8sDeploymentsPerCluster {
		t.Fatalf("expected default k8s deployments count, got %d", cfg.K8sDeploymentsPerCluster)
	}
	if cfg.StoppedPercent != DefaultConfig.StoppedPercent {
		t.Fatalf("expected default stopped percent, got %f", cfg.StoppedPercent)
	}
	if cfg.UpdateInterval != DefaultConfig.UpdateInterval {
		t.Fatalf("expected default update interval %s, got %s", DefaultConfig.UpdateInterval, cfg.UpdateInterval)
	}
}

func TestSetEnabledNoOpBehaviorForInitAndRuntime(t *testing.T) {
	resetMockIntegrationState(t)

	if err := os.Setenv("PULSE_MOCK_MODE", "preserve"); err != nil {
		t.Fatalf("failed to seed env: %v", err)
	}

	if err := setEnabled(false, true); err != nil {
		t.Fatalf("setEnabled: %v", err)
	}
	if got := os.Getenv("PULSE_MOCK_MODE"); got != "preserve" {
		t.Fatalf("expected init no-op to preserve env, got %q", got)
	}

	if err := setEnabled(false, false); err != nil {
		t.Fatalf("setEnabled: %v", err)
	}
	if got := os.Getenv("PULSE_MOCK_MODE"); got != "false" {
		t.Fatalf("expected runtime no-op to write false env, got %q", got)
	}
}

func TestDisableMockModeResetsToNormalizedEmptySnapshot(t *testing.T) {
	resetMockIntegrationState(t)

	enabled.Store(true)
	dataMu.Lock()
	mockGraph = FixtureGraph{
		State: models.StateSnapshot{
			Nodes: []models.Node{{ID: "node-1", Name: "node-1"}},
		},
		AlertHistory: []models.Alert{{ID: "alert-1"}},
	}
	dataMu.Unlock()

	disableMockMode()

	if enabled.Load() {
		t.Fatal("expected mock mode to be disabled")
	}

	dataMu.RLock()
	defer dataMu.RUnlock()

	if mockGraph.AlertHistory != nil {
		t.Fatalf("expected alert cache to be cleared, got %+v", mockGraph.AlertHistory)
	}
	if mockGraph.State.Nodes == nil {
		t.Fatal("expected nodes slice to be normalized")
	}
	if mockGraph.State.ConnectionHealth == nil {
		t.Fatal("expected connection health map to be normalized")
	}
	if len(mockGraph.State.Nodes) != 0 {
		t.Fatalf("expected mock data to reset to empty snapshot, got %d nodes", len(mockGraph.State.Nodes))
	}
}

func TestSetMockConfigOnlyRegeneratesWhenEnabled(t *testing.T) {
	resetMockIntegrationState(t)

	dataMu.Lock()
	mockGraph = FixtureGraph{
		State: models.StateSnapshot{Nodes: []models.Node{{ID: "node-existing", Name: "existing"}}},
	}
	dataMu.Unlock()

	cfg := DefaultConfig
	cfg.NodeCount = 2
	cfg.VMsPerNode = 1
	cfg.LXCsPerNode = 2

	enabled.Store(false)
	SetMockConfig(cfg)

	if got := GetConfig(); got.NodeCount != 2 || got.VMsPerNode != 1 || got.LXCsPerNode != 2 {
		t.Fatalf("config not updated while disabled: %+v", got)
	}

	dataMu.RLock()
	nodesWhenDisabled := len(mockGraph.State.Nodes)
	dataMu.RUnlock()
	if nodesWhenDisabled != 1 {
		t.Fatalf("expected data unchanged while disabled, got %d nodes", nodesWhenDisabled)
	}

	enabled.Store(true)
	cfg.NodeCount = 3
	SetMockConfig(cfg)

	dataMu.RLock()
	defer dataMu.RUnlock()

	if len(mockGraph.State.Nodes) != 3 {
		t.Fatalf("expected regenerated node count, got %d", len(mockGraph.State.Nodes))
	}
	if mockGraph.State.LastUpdate.IsZero() {
		t.Fatalf("expected regenerated state to update last-update timestamp")
	}
	if len(mockGraph.AlertHistory) == 0 {
		t.Fatalf("expected regenerated alert history when enabled")
	}
}

func TestSetEnabledUsesCurrentConfigInsteadOfReloadingEnv(t *testing.T) {
	resetMockConfigEnv(t)

	prevEnabled := IsMockEnabled()
	prevCfg := GetConfig()
	t.Cleanup(func() {
		SetMockConfig(prevCfg)
		mustSetEnabled(t, prevEnabled)
	})

	t.Setenv("PULSE_MOCK_NODES", "9")
	t.Setenv("PULSE_MOCK_VMS_PER_NODE", "7")
	t.Setenv("PULSE_MOCK_LXCS_PER_NODE", "6")

	mustSetEnabled(t, false)

	custom := DefaultConfig
	custom.NodeCount = 2
	custom.VMsPerNode = 1
	custom.LXCsPerNode = 1
	SetMockConfig(custom)
	mustSetEnabled(t, true)

	got := GetConfig()
	if got.NodeCount != custom.NodeCount || got.VMsPerNode != custom.VMsPerNode || got.LXCsPerNode != custom.LXCsPerNode {
		t.Fatalf("mock config after enable = %+v, want node/vm/lxc counts from current config %+v", got, custom)
	}
}

func TestSetMockConfigEquivalentEnabledConfigDoesNotRebuildGraph(t *testing.T) {
	resetMockIntegrationState(t)

	cfg := DefaultConfig
	cfg.NodeCount = 3
	cfg.DockerHostCount = 2
	cfg.DockerContainersPerHost = 5

	dataMu.Lock()
	mockConfig = cfg
	mockGraph = buildFixtureGraph(cfg, time.Unix(1700000000, 0).UTC())
	enabled.Store(true)
	dataMu.Unlock()

	before := CurrentFixtureGraph()
	SetMockConfig(cfg)
	after := CurrentFixtureGraph()

	if !after.State.LastUpdate.Equal(before.State.LastUpdate) {
		t.Fatalf("expected equivalent config update to preserve graph freshness, before=%s after=%s", before.State.LastUpdate, after.State.LastUpdate)
	}
	if len(after.State.DockerHosts) != len(before.State.DockerHosts) {
		t.Fatalf("expected equivalent config update to preserve docker host count, before=%d after=%d", len(before.State.DockerHosts), len(after.State.DockerHosts))
	}
	if len(after.State.PhysicalDisks) != len(before.State.PhysicalDisks) {
		t.Fatalf("expected equivalent config update to preserve physical disk count, before=%d after=%d", len(before.State.PhysicalDisks), len(after.State.PhysicalDisks))
	}
}

func TestUpdateMetricsGuardAndTimestamp(t *testing.T) {
	resetMockIntegrationState(t)

	cfg := DefaultConfig
	cfg.NodeCount = 1
	cfg.VMsPerNode = 0
	cfg.LXCsPerNode = 0
	cfg.DockerHostCount = 0
	cfg.GenericHostCount = 0
	cfg.K8sClusterCount = 0
	cfg.RandomMetrics = false

	dataMu.Lock()
	mockGraph = buildFixtureGraph(cfg, time.Time{})
	mockGraph.State.LastUpdate = time.Time{}
	dataMu.Unlock()

	enabled.Store(false)
	updateMetrics(cfg)

	dataMu.RLock()
	lastWhenDisabled := mockGraph.State.LastUpdate
	dataMu.RUnlock()
	if !lastWhenDisabled.IsZero() {
		t.Fatalf("expected no update while disabled")
	}

	enabled.Store(true)
	updateMetrics(cfg)

	dataMu.RLock()
	lastWhenEnabled := mockGraph.State.LastUpdate
	dataMu.RUnlock()
	if lastWhenEnabled.IsZero() {
		t.Fatalf("expected update timestamp while enabled")
	}
}

func TestUpdateMetricsRefreshesRuntimeFreshnessForPBSAndPlatformFixtures(t *testing.T) {
	resetMockIntegrationState(t)

	cfg := DefaultConfig
	cfg.NodeCount = 1
	cfg.VMsPerNode = 0
	cfg.LXCsPerNode = 0
	cfg.DockerHostCount = 0
	cfg.GenericHostCount = 0
	cfg.K8sClusterCount = 0
	cfg.RandomMetrics = false

	dataMu.Lock()
	mockGraph = buildFixtureGraph(cfg, time.Time{})
	for i := range mockGraph.State.PBSInstances {
		mockGraph.State.PBSInstances[i].LastSeen = time.Time{}
	}
	mockGraph.PlatformFixtures.TrueNAS.CollectedAt = time.Time{}
	mockGraph.PlatformFixtures.TrueNAS.System.CollectedAt = time.Time{}
	mockGraph.PlatformFixtures.VMware.CollectedAt = time.Time{}
	dataMu.Unlock()

	enabled.Store(true)
	updateMetrics(cfg)

	dataMu.RLock()
	defer dataMu.RUnlock()

	if len(mockGraph.State.PBSInstances) == 0 {
		t.Fatal("expected PBS fixtures in canonical mock state")
	}
	for _, inst := range mockGraph.State.PBSInstances {
		if inst.LastSeen.IsZero() {
			t.Fatalf("expected PBS instance %s to refresh lastSeen", inst.Name)
		}
	}
	if got := trueNASCollectedAt(mockGraph.PlatformFixtures.TrueNAS); got.IsZero() {
		t.Fatal("expected TrueNAS fixture freshness to refresh")
	}
	if got := mockGraph.PlatformFixtures.VMware.CollectedAt; got.IsZero() {
		t.Fatal("expected VMware fixture freshness to refresh")
	}
}

func TestUpdateLoopStartStopLifecycle(t *testing.T) {
	resetMockIntegrationState(t)

	startUpdateLoop()
	firstTicker := updateTicker
	startUpdateLoop()
	secondTicker := updateTicker
	stopUpdateLoopLocked()
	finalTicker := updateTicker
	finalStopCh := stopUpdatesCh

	if firstTicker == nil {
		t.Fatalf("expected ticker after first start")
	}
	if secondTicker == nil {
		t.Fatalf("expected ticker after restart")
	}
	if firstTicker == secondTicker {
		t.Fatalf("expected restart to replace ticker instance")
	}
	if finalTicker != nil || finalStopCh != nil {
		t.Fatalf("expected update loop globals to be cleared after stop")
	}
}

func TestUpdateAlertSnapshotsAndHistoryAccessors(t *testing.T) {
	resetMockIntegrationState(t)

	start := time.Now().Add(-2 * time.Minute).Truncate(time.Second)
	activeLastSeen := start.Add(time.Minute)
	resolvedTime := time.Now().Add(-1 * time.Minute).Truncate(time.Second)
	active := []alerts.Alert{
		{
			ID:           "a-1",
			Type:         "threshold",
			Level:        alerts.AlertLevelCritical,
			ResourceID:   "vm-100",
			ResourceName: "VM 100",
			Node:         "node-a",
			Instance:     "pve-a",
			Message:      "CPU critical",
			Summary:      "Critical",
			Value:        97,
			Threshold:    90,
			StartTime:    start,
			LastSeen:     activeLastSeen,
			Acknowledged: true,
		},
	}
	resolved := []models.ResolvedAlert{
		{
			Alert:        models.Alert{ID: "r-1", Message: "Recovered"},
			ResolvedTime: resolvedTime,
		},
	}

	UpdateAlertSnapshots(active, resolved)

	dataMu.RLock()
	if len(mockGraph.State.ActiveAlerts) != 1 {
		dataMu.RUnlock()
		t.Fatalf("expected one active alert snapshot, got %d", len(mockGraph.State.ActiveAlerts))
	}
	snapshot := mockGraph.State.ActiveAlerts[0]
	if snapshot.Level != "critical" {
		dataMu.RUnlock()
		t.Fatalf("expected level conversion to string, got %q", snapshot.Level)
	}
	if snapshot.Summary != "Critical" {
		dataMu.RUnlock()
		t.Fatalf("active alert summary = %q, want the engine summary", snapshot.Summary)
	}
	if snapshot.ResourceID != "vm-100" || snapshot.Instance != "pve-a" || !snapshot.Acknowledged {
		dataMu.RUnlock()
		t.Fatalf("unexpected converted active alert snapshot: %+v", snapshot)
	}
	if snapshot.LastSeen == nil || !snapshot.LastSeen.Equal(activeLastSeen) {
		dataMu.RUnlock()
		t.Fatalf("active alert lastSeen = %v, want %v", snapshot.LastSeen, activeLastSeen)
	}
	if len(mockGraph.State.RecentlyResolved) != 1 || mockGraph.State.RecentlyResolved[0].ID != "r-1" {
		dataMu.RUnlock()
		t.Fatalf("unexpected resolved snapshot data: %+v", mockGraph.State.RecentlyResolved)
	}
	dataMu.RUnlock()

	active[0].Message = "mutated"
	resolved[0].ID = "mutated"

	dataMu.RLock()
	if mockGraph.State.ActiveAlerts[0].Message != "CPU critical" {
		dataMu.RUnlock()
		t.Fatalf("expected active alert snapshot to be independent from source slice")
	}
	if mockGraph.State.RecentlyResolved[0].ID != "r-1" {
		dataMu.RUnlock()
		t.Fatalf("expected resolved alert snapshot to be copied")
	}
	dataMu.RUnlock()

	dataMu.Lock()
	lastSeen := time.Date(2026, time.August, 27, 12, 0, 0, 0, time.UTC)
	mockGraph.AlertHistory = []models.Alert{{ID: "h-1", LastSeen: &lastSeen}, {ID: "h-2"}, {ID: "h-3"}}
	dataMu.Unlock()

	enabled.Store(false)
	if got := GetMockAlertHistory(2); len(got) != 0 {
		t.Fatalf("expected disabled history call to return empty slice, got %d", len(got))
	}

	enabled.Store(true)
	if got := GetMockAlertHistory(2); len(got) != 2 || got[0].ID != "h-1" || got[1].ID != "h-2" {
		t.Fatalf("unexpected limited history result: %+v", got)
	}
	all := GetMockAlertHistory(0)
	if len(all) != 3 {
		t.Fatalf("expected full history result, got %d", len(all))
	}
	all[0].ID = "changed"
	*all[0].LastSeen = all[0].LastSeen.Add(time.Hour)

	dataMu.RLock()
	defer dataMu.RUnlock()
	if mockGraph.AlertHistory[0].ID != "h-1" {
		t.Fatalf("expected history accessor to return defensive copies")
	}
	if !mockGraph.AlertHistory[0].LastSeen.Equal(lastSeen) {
		t.Fatalf("history accessor exposed lastSeen pointer: %v", mockGraph.AlertHistory[0].LastSeen)
	}
}

func TestMockAlertHistoryMatchesProductionLifecycleContract(t *testing.T) {
	t.Parallel()
	fixtureNow := time.Date(2026, time.August, 27, 23, 40, 0, 0, time.FixedZone("fixture-local", 60*60))
	history := buildAlertHistoryAt(
		[]models.Node{{ID: "node-1", Name: "pve-1"}},
		[]models.VM{{ID: "vm-1", Name: "database", Node: "pve-1"}},
		[]models.Container{{ID: "ct-1", Name: "worker", Node: "pve-1"}},
		fixtureNow,
	)
	if len(history) == 0 {
		t.Fatal("mock history is empty")
	}
	for index, alert := range history {
		switch alert.Level {
		case "info", "warning", "critical":
		default:
			t.Fatalf("mock history row %q has non-canonical severity %q", alert.ID, alert.Level)
		}
		if strings.HasPrefix(alert.ID, "active-") {
			t.Fatalf("mock history contains synthetic open row %q", alert.ID)
		}
		if index > 0 && alert.StartTime.After(history[index-1].StartTime) {
			t.Fatalf("mock history is not newest-first at %d: %v after %v", index, alert.StartTime, history[index-1].StartTime)
		}
		if alert.StartTime.After(fixtureNow) {
			t.Fatalf("mock history row %q starts in the future: %v after %v", alert.ID, alert.StartTime, fixtureNow)
		}
	}

	enriched, incidents := buildAlertIncidentFixtures(history, fixtureNow)
	if len(enriched) != len(incidents) {
		t.Fatalf("enriched history rows = %d, incidents = %d", len(enriched), len(incidents))
	}
	for index, incident := range incidents {
		if incident.Status != "resolved" || incident.ClosedAt == nil {
			t.Fatalf("history incident %q status = %q, closedAt = %v", incident.ID, incident.Status, incident.ClosedAt)
		}
		if enriched[index].LastSeen == nil || !enriched[index].LastSeen.Equal(*incident.ClosedAt) {
			t.Fatalf("history row %q lastSeen = %v, closedAt = %v", enriched[index].ID, enriched[index].LastSeen, incident.ClosedAt)
		}
	}
}

func TestRandomAlertHistoryTimeRespectsLocalCalendarAndObservationClock(t *testing.T) {
	t.Parallel()
	location, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatalf("load fixture timezone: %v", err)
	}
	times := []time.Time{
		time.Date(2026, time.March, 29, 0, 30, 0, 0, location),
		time.Date(2026, time.October, 25, 23, 30, 0, 0, location),
		time.Date(2026, time.August, 27, 0, 0, 0, 0, location),
	}
	for _, now := range times {
		for daysAgo := 0; daysAgo <= 2; daysAgo++ {
			day := now.AddDate(0, 0, -daysAgo)
			dayStart := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, location)
			nextDay := dayStart.AddDate(0, 0, 1)
			for sample := 0; sample < 100; sample++ {
				got := randomAlertHistoryTime(now, daysAgo)
				if got.Before(dayStart) || !got.Before(nextDay) {
					t.Fatalf("random history time %v outside local day [%v, %v)", got, dayStart, nextDay)
				}
				if daysAgo == 0 && got.After(now) {
					t.Fatalf("random history time %v is after observation clock %v", got, now)
				}
			}
		}
	}
}
