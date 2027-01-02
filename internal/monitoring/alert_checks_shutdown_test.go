package monitoring

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func configureAlertShutdownFixture(t *testing.T) {
	t.Helper()
	t.Setenv("PULSE_DEV", "true")
	t.Setenv("HOME", t.TempDir())
	t.Setenv(mockKeepRealPollingEnv, "false")
	t.Setenv("PULSE_MOCK_TRENDS_SEED_DURATION", "5m")
	t.Setenv("PULSE_MOCK_TRENDS_SAMPLE_INTERVAL", "1m")
	t.Setenv("PULSE_MOCK_SEED_METRICS_STORE", "false")
	previousEnabled, previousConfig := mock.IsMockEnabled(), mock.GetConfig()
	t.Cleanup(func() {
		if err := mock.SetEnabled(false); err != nil {
			t.Error(err)
		}
		mock.SetMockConfig(previousConfig)
		if err := mock.SetEnabled(previousEnabled); err != nil {
			t.Error(err)
		}
	})
	if err := mock.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	fixture := mock.DefaultConfig
	fixture.NodeCount = 1
	fixture.VMsPerNode, fixture.LXCsPerNode = 0, 0
	fixture.DockerHostCount, fixture.GenericHostCount, fixture.K8sClusterCount = 0, 0, 0
	fixture.RandomMetrics = false
	mock.SetMockConfig(fixture)
	if err := mock.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
}

// A synchronous lifecycle consumer holds an actual mock alert pass in flight.
// No sleeps choose the overlap; the channel proves the pass has reached the
// writer boundary before cancellation or deletion starts.
func blockFirstShutdownAlert(t *testing.T, monitor *Monitor) (<-chan struct{}, func()) {
	t.Helper()
	manager := monitor.GetAlertManager()
	cfg := manager.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = alerts.ActivationPending
	cfg.TimeThresholds = map[string]int{}
	cfg.MetricTimeThresholds = nil
	cfg.NodeDefaults.Memory = &alerts.HysteresisThreshold{Trigger: 1, Clear: 0.5}
	// Canonical fixtures link a host agent to the node, so the agent can own
	// the memory alert instead of CheckNode. Admit either normal attribution.
	cfg.AgentDefaults.Memory = &alerts.HysteresisThreshold{Trigger: 1, Clear: 0.5}
	manager.UpdateConfig(cfg)
	entered, release := make(chan struct{}), make(chan struct{})
	var enterOnce, releaseOnce sync.Once
	unsubscribe := manager.SubscribeLifecycleCallback(func(alerts.LifecycleEvent) {
		enterOnce.Do(func() {
			close(entered)
			<-release
		})
	})
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unsubscribe)
	t.Cleanup(unblock)
	return entered, unblock
}

// Retain only fixed frame counts, never raw stacks, arguments or paths. These
// are process-wide observations at the failed boundary, not proof that a
// particular goroutine owns the tenant or caused the timeout.
var alertShutdownFrames = []string{
	"(*Monitor).Start(",
	"(*Monitor).checkMockAlerts(",
	"blockFirstShutdownAlert.func",
	"(*Monitor).runPeriodicNotificationDeliveryChecks(",
	"(*Monitor).runPeriodicConnectionAlertChecks(",
	"(*Monitor).startMockMetricsSampler.func",
	"(*Monitor).stopMockMetricsSampler(",
	"(*Monitor).stopAlertProjectionCatchUp(",
	"(*mockModeFence).advance(",
}

func alertShutdownDiagnostics() string {
	const stackBudget = 1 << 20
	buf := make([]byte, stackBudget)
	n := runtime.Stack(buf, true)
	return formatAlertShutdownDiagnostics(buf[:n], n == len(buf))
}

func formatAlertShutdownDiagnostics(stacks []byte, truncated bool) string {
	var result strings.Builder
	fmt.Fprintf(&result, "shutdown frame observations (process-wide, not ownership/causation): truncated=%t", truncated)
	for _, frame := range alertShutdownFrames {
		count := 0
		for _, stack := range strings.Split(string(stacks), "\n\n") {
			if strings.Contains(stack, frame) {
				count++
			}
		}
		fmt.Fprintf(&result, "; %s=%d", frame, count)
	}
	return result.String()
}

func awaitAlertShutdown(t *testing.T, done <-chan struct{}, boundary string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s: %s", boundary, alertShutdownDiagnostics())
	}
}

func awaitTenantRuntimeShutdown(t *testing.T, manager *MultiTenantMonitor, orgID string) {
	t.Helper()
	manager.mu.RLock()
	done := manager.tenantDone[orgID]
	manager.mu.RUnlock()
	if done == nil {
		t.Fatal("tenant has no owned runtime completion signal")
	}
	awaitAlertShutdown(t, done, "tenant runtime did not join its released writer")
}

func TestMonitorStartJoinsMockAlertChecksBeforeReturning(t *testing.T) {
	configureAlertShutdownFixture(t)
	monitor, err := New(&config.Config{DataPath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	entered, unblock := blockFirstShutdownAlert(t, monitor)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		monitor.Start(ctx, nil)
	}()
	t.Cleanup(func() {
		cancel()
		unblock()
		select {
		case <-done:
			monitor.Stop()
		case <-time.After(5 * time.Second):
			t.Errorf("monitor did not finish after releasing the alert pass: %s", alertShutdownDiagnostics())
		}
	})
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("mock pass did not reach the lifecycle writer")
	}
	cancel()
	select {
	case <-done:
		t.Fatal("monitor reported completion while its alert pass could still write")
	case <-time.After(100 * time.Millisecond):
	}
	unblock()
	awaitAlertShutdown(t, done, "monitor failed to join its completed alert pass")
	if len(monitor.GetAlertManager().GetActiveAlerts()) == 0 {
		t.Fatal("shutdown silently dropped the admitted alert pass")
	}
}

func TestMonitorStartJoinsConnectionAlertChecksBeforeReturning(t *testing.T) {
	configureAlertShutdownFixture(t)
	const cadence = 200 * time.Millisecond
	t.Cleanup(SetPVEPollingFloorForTest(cadence))
	monitor, err := New(&config.Config{DataPath: t.TempDir(), PVEPollingInterval: cadence})
	if err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var enterOnce, releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	monitor.SetConnectionsSnapshotLister(func() []alerts.ConnectionSnapshot {
		enterOnce.Do(func() { close(entered) })
		<-release
		return nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		monitor.Start(ctx, nil)
	}()
	t.Cleanup(func() {
		cancel()
		unblock()
		select {
		case <-done:
			monitor.Stop()
		case <-time.After(5 * time.Second):
			t.Errorf("monitor did not finish after releasing the connection lister: %s", alertShutdownDiagnostics())
		}
	})
	select {
	case <-entered:
	case <-time.After(15 * time.Second):
		t.Fatal("connection check did not reach its registered lister")
	}
	cancel()
	select {
	case <-done:
		t.Fatal("monitor reported completion while a connection alert check remained in flight")
	case <-time.After(100 * time.Millisecond):
	}
	unblock()
	awaitAlertShutdown(t, done, "monitor failed to join its completed connection check")
}

func TestTenantDeletionRetainsBlockedAlertPassThenRemovesCompletedRuntime(t *testing.T) {
	configureAlertShutdownFixture(t)
	previousTimeout := tenantDeletionShutdownTimeout
	tenantDeletionShutdownTimeout = 100 * time.Millisecond
	t.Cleanup(func() { tenantDeletionShutdownTimeout = previousTimeout })
	root := t.TempDir()
	persistence := config.NewMultiTenantPersistence(root)
	if err := persistence.SaveOrganization(&models.Organization{ID: "alert-owner", DisplayName: "Alert owner"}); err != nil {
		t.Fatal(err)
	}
	manager := NewMultiTenantMonitor(&config.Config{DataPath: root}, persistence, nil)
	var entered <-chan struct{}
	var unblock func()
	manager.SetMonitorInitializer(func(monitor *Monitor) {
		entered, unblock = blockFirstShutdownAlert(t, monitor)
	})
	monitor, err := manager.GetMonitor("alert-owner")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { unblock(); manager.Stop() })
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("tenant mock pass did not reach the lifecycle writer")
	}
	// The deletion budget still refuses a live writer. A timeout must retain
	// its original owner and organization bytes, not close stores underneath it.
	if err := manager.BeginTenantDeletion("alert-owner"); err == nil {
		t.Fatal("deletion accepted an unfinished alert pass")
	}
	assertTenantCleanupOwner(t, manager, "alert-owner", monitor)
	manager.FinishTenantDeletion("alert-owner")
	if _, err := manager.GetMonitor("alert-owner"); err == nil {
		t.Fatal("deferred cleanup released the unfinished writer's guard")
	}
	orgPath := filepath.Join(root, "orgs", "alert-owner")
	if _, err := os.Stat(filepath.Join(orgPath, "org.json")); err != nil {
		t.Fatalf("blocked runtime lost its organization data: %v", err)
	}
	unblock()
	// Releasing the callback is not completion of the remaining alert pass,
	// sampler or Start. Observe the owned runtime signal, not a second race
	// against the deliberately short refusal budget (especially under -race).
	awaitTenantRuntimeShutdown(t, manager, "alert-owner")
	if err := manager.BeginTenantDeletion("alert-owner"); err != nil {
		t.Fatalf("completed alert pass prevented safe removal: %v", err)
	}
	if err := persistence.DeleteOrganization("alert-owner"); err != nil {
		t.Fatal(err)
	}
	manager.FinishTenantDeletion("alert-owner")
	if _, ok := manager.PeekMonitor("alert-owner"); ok {
		t.Fatal("completed tenant runtime was retained after deletion")
	}
	if _, err := manager.GetMonitor("alert-owner"); err == nil {
		t.Fatal("deleted organization can recreate a runtime")
	}
	if _, err := os.Stat(orgPath); !os.IsNotExist(err) {
		t.Fatalf("safe deletion left an organization directory: %v", err)
	}
}
