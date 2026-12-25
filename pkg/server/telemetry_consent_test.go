package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/api"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/internal/telemetry"
)

// High #1 regression: start enabled -> record a topology day -> user opts out
// -> subsequent runtime failure event must produce zero outbound requests and
// zero snapshot reads, while an opted-in failure event does send.
func TestTelemetryRuntimeController_OptOutSuppressesFailureReport(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	mock.SetEnabled(false)
	t.Cleanup(func() { mock.SetEnabled(prevMock) })

	dir := t.TempDir()
	persistence := config.NewConfigPersistence(dir)
	enabled := true
	if err := persistence.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("save enabled system settings: %v", err)
	}
	now := time.Now().UTC()
	if err := persistence.EnsureInfrastructureMapTopologyTally(now); err != nil {
		t.Fatalf("ensure topology tally: %v", err)
	}
	if err := persistence.RecordInfrastructureMapTopologyReadDay(now, true, false, true); err != nil {
		t.Fatalf("record topology read day: %v", err)
	}

	tok, err := config.NewAPITokenRecord("srv-optout-settings.12345678", "Settings", []string{config.ScopeSettingsWrite})
	if err != nil {
		t.Fatalf("new settings token: %v", err)
	}
	cfg := &config.Config{
		DataPath:         dir,
		ConfigPath:       dir,
		TelemetryEnabled: true,
		EnvOverrides:     make(map[string]bool),
		APITokens:        []config.APITokenRecord{*tok},
	}
	mtm := monitoring.NewMultiTenantMonitor(cfg, config.NewMultiTenantPersistence(dir), nil)
	t.Cleanup(mtm.Stop)
	router := api.NewRouter(cfg, nil, mtm, nil, nil, "1.0.0")

	var startCalls atomic.Int32
	var stopCalls atomic.Int32
	var sendCalls atomic.Int32
	var snapshotCalls atomic.Int32

	ctrl := newTelemetryRuntimeController(telemetry.Config{
		Version: "1.0.0",
		DataDir: dir,
		Enabled: cfg.TelemetryEnabled,
	}, func() bool {
		return api.ResolveEffectiveTelemetryEnabled(cfg, persistence)
	})
	ctrl.startFn = func(context.Context, telemetry.Config) bool {
		startCalls.Add(1)
		return true
	}
	ctrl.stopFn = func() { stopCalls.Add(1) }
	ctrl.sendFn = func(ctx context.Context, sendCfg telemetry.Config, event string, obs telemetry.ServiceHealthObservation) error {
		sendCalls.Add(1)
		if sendCfg.GetSnapshot != nil {
			_ = sendCfg.GetSnapshot()
		}
		return nil
	}

	fullCfg := telemetry.Config{
		Version: "1.0.0",
		DataDir: dir,
		Enabled: cfg.TelemetryEnabled,
		GetSnapshot: func() telemetry.Snapshot {
			snapshotCalls.Add(1)
			var snap telemetry.Snapshot
			router.ApplyInfrastructureMapTelemetrySnapshot(&snap, now)
			return snap
		},
	}
	ctrl.Configure(fullCfg, router.EffectiveTelemetryEnabled)
	ctrl.Start(context.Background())
	if startCalls.Load() != 1 {
		t.Fatalf("expected 1 start call while enabled, got %d", startCalls.Load())
	}

	router.SetTelemetryToggleFunc(func(next bool) {
		ctrl.Toggle(context.Background(), next)
	})

	// Opt out through the real HTTP settings endpoint.
	req := httptest.NewRequest(http.MethodPost, "/api/system/settings/update", strings.NewReader(`{"telemetryEnabled":false}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Token", "srv-optout-settings.12345678")
	rec := httptest.NewRecorder()
	router.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("opt-out POST /api/system/settings/update status = %d: %s", rec.Code, rec.Body.String())
	}
	if stopCalls.Load() != 1 {
		t.Fatalf("expected 1 stop call on opt-out, got %d", stopCalls.Load())
	}

	// Trigger a subsequent server failure report after opt-out.
	obs := telemetry.ServiceHealthObservation{
		Observed:        true,
		FailureCategory: telemetry.ServiceHealthFailureStartup,
	}
	if err := ctrl.SendFailureEvent(context.Background(), "startup", obs); err != nil {
		t.Fatalf("SendFailureEvent after opt-out returned error: %v", err)
	}
	if sendCalls.Load() != 0 {
		t.Fatalf("expected 0 outbound failure send calls after opt-out, got %d", sendCalls.Load())
	}
	if snapshotCalls.Load() != 0 {
		t.Fatalf("expected 0 snapshot calls after opt-out, got %d", snapshotCalls.Load())
	}

	// Re-enable through settings and verify failure reporting resumes.
	reReq := httptest.NewRequest(http.MethodPost, "/api/system/settings/update", strings.NewReader(`{"telemetryEnabled":true}`))
	reReq.Header.Set("Content-Type", "application/json")
	reReq.Header.Set("X-API-Token", "srv-optout-settings.12345678")
	reRec := httptest.NewRecorder()
	router.Handler().ServeHTTP(reRec, reReq)
	if reRec.Code != http.StatusOK {
		t.Fatalf("re-enable POST /api/system/settings/update status = %d: %s", reRec.Code, reRec.Body.String())
	}
	if err := ctrl.SendFailureEvent(context.Background(), "startup", obs); err != nil {
		t.Fatalf("SendFailureEvent after re-enable returned error: %v", err)
	}
	if sendCalls.Load() != 1 || snapshotCalls.Load() != 1 {
		t.Fatalf("expected 1 send and 1 snapshot call after re-enable, got sends=%d snapshots=%d", sendCalls.Load(), snapshotCalls.Load())
	}
}

func enableCompactMockForTest(t *testing.T) {
	t.Helper()
	prevMock := mock.IsMockEnabled()
	prevCfg := mock.GetConfig()
	if err := mock.SetEnabled(false); err != nil {
		t.Fatalf("disable mock mode: %v", err)
	}
	cfg := mock.DefaultConfig
	cfg.NodeCount = 1
	cfg.VMsPerNode = 1
	cfg.LXCsPerNode = 1
	cfg.DockerHostCount = 1
	cfg.DockerContainersPerHost = 1
	cfg.K8sClusterCount = 0
	cfg.K8sNodesPerCluster = 0
	cfg.K8sPodsPerCluster = 0
	cfg.K8sDeploymentsPerCluster = 0
	cfg.GenericHostCount = 1
	mock.SetMockConfig(cfg)
	if err := mock.SetEnabled(true); err != nil {
		mock.SetMockConfig(prevCfg)
		if prevMock {
			_ = mock.SetEnabled(true)
		}
		t.Fatalf("enable mock mode: %v", err)
	}
	t.Cleanup(func() {
		_ = mock.SetEnabled(false)
		mock.SetMockConfig(prevCfg)
		if prevMock {
			_ = mock.SetEnabled(true)
		}
	})
}

// High #1 regression: mock-mode server failure -> shutdown clears mock mode
// via mock.SetEnabled(false) -> deferred SendFailureEvent must still produce
// zero outbound requests even when telemetry is enabled.
func TestTelemetryRuntimeController_MockShutdownSuppressesDeferredFailureReport(t *testing.T) {
	enableCompactMockForTest(t)

	var sendCalls atomic.Int32
	ctrl := newTelemetryRuntimeController(telemetry.Config{
		Version: "1.0.0",
		DataDir: t.TempDir(),
		Enabled: true,
	}, func() bool { return true })
	ctrl.sendFn = func(context.Context, telemetry.Config, string, telemetry.ServiceHealthObservation) error {
		sendCalls.Add(1)
		return nil
	}

	// Capture mock eligibility at failure and teardown, then disable mock mode
	// just as Run() shutdown does before returning into the deferred reporter.
	ctrl.NoteMockModeObserved()
	if err := mock.SetEnabled(false); err != nil {
		t.Fatalf("disable mock mode during simulated shutdown: %v", err)
	}
	if mock.IsMockEnabled() {
		t.Fatal("expected mock mode disabled before deferred reporter runs")
	}

	obs := telemetry.ServiceHealthObservation{
		Observed:        true,
		FailureCategory: telemetry.ServiceHealthFailureStartup,
	}
	if err := ctrl.SendFailureEvent(context.Background(), "startup", obs); err != nil {
		t.Fatalf("SendFailureEvent returned error: %v", err)
	}
	if sendCalls.Load() != 0 {
		t.Fatalf("mock-mode shutdown sent %d failure reports, want 0", sendCalls.Load())
	}
}

// Medium #8 regression: Reconcile starts the periodic runner when starting
// disabled and later becoming enabled via reload/import, and stops it when
// disabled via reload.
func TestTelemetryRuntimeController_ReconcileAlignsRunnerWithReloadedConsent(t *testing.T) {
	t.Parallel()

	var consented atomic.Bool
	consented.Store(false)

	var startCalls atomic.Int32
	var stopCalls atomic.Int32
	ctrl := newTelemetryRuntimeController(telemetry.Config{
		Version: "1.0.0",
		DataDir: t.TempDir(),
		Enabled: false,
	}, consented.Load)
	ctrl.startFn = func(context.Context, telemetry.Config) bool {
		startCalls.Add(1)
		return true
	}
	ctrl.stopFn = func() { stopCalls.Add(1) }

	ctrl.Start(context.Background())
	if startCalls.Load() != 0 {
		t.Fatalf("expected 0 starts while disabled, got %d", startCalls.Load())
	}

	// Simulate import/reload enabling telemetry.
	consented.Store(true)
	ctrl.Reconcile(context.Background())
	if startCalls.Load() != 1 {
		t.Fatalf("expected Reconcile to start runner once consent flipped true, got %d", startCalls.Load())
	}

	// Simulate reload disabling telemetry.
	consented.Store(false)
	ctrl.Reconcile(context.Background())
	if stopCalls.Load() != 1 {
		t.Fatalf("expected Reconcile to stop runner once consent flipped false, got %d", stopCalls.Load())
	}
}

// Medium #3 + #4 regression: CaptureFailureSnapshot captures live counts before
// monitors stop, and Toggle(false) cancels and returns promptly even when an
// in-flight SendFailureEvent's snapshot is blocked.
func TestTelemetryRuntimeController_CaptureFailureSnapshotAndBoundedRevocation(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	mock.SetEnabled(false)
	t.Cleanup(func() { mock.SetEnabled(prevMock) })

	// Part A: CaptureFailureSnapshot preserves live monitor counts after monitor stops.
	var liveMonitors atomic.Bool
	liveMonitors.Store(true)
	var capturedNodes atomic.Int32
	ctrl := newTelemetryRuntimeController(telemetry.Config{
		Version: "1.0.0",
		DataDir: t.TempDir(),
		Enabled: true,
		GetSnapshot: func() telemetry.Snapshot {
			if !liveMonitors.Load() {
				return telemetry.Snapshot{PVENodes: 0}
			}
			return telemetry.Snapshot{PVENodes: 4}
		},
	}, func() bool { return true })
	ctrl.sendFn = func(ctx context.Context, cfg telemetry.Config, event string, obs telemetry.ServiceHealthObservation) error {
		s := cfg.GetSnapshot()
		capturedNodes.Store(int32(s.PVENodes))
		return nil
	}
	ctrl.CaptureFailureSnapshot(context.Background())
	liveMonitors.Store(false) // simulate reloadableMonitor.Stop()
	if err := ctrl.SendFailureEvent(context.Background(), "startup", telemetry.ServiceHealthObservation{Observed: true, FailureCategory: telemetry.ServiceHealthFailureStartup}); err != nil {
		t.Fatalf("SendFailureEvent: %v", err)
	}
	if capturedNodes.Load() != 4 {
		t.Fatalf("captured failure snapshot PVENodes = %d, want 4 (pre-stop counts)", capturedNodes.Load())
	}

	// Part B: Toggle(false) returns promptly when SendFailureEvent's snapshot blocks.
	entered := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	var consented atomic.Bool
	consented.Store(true)

	blockedCtrl := newTelemetryRuntimeController(telemetry.Config{
		Version: "1.0.0",
		DataDir: t.TempDir(),
		Enabled: true,
		GetSnapshot: func() telemetry.Snapshot {
			close(entered)
			<-release
			return telemetry.Snapshot{PVENodes: 1}
		},
	}, consented.Load)
	blockedCtrl.stopFn = func() {}

	sendDone := make(chan error, 1)
	go func() {
		sendDone <- blockedCtrl.SendFailureEvent(context.Background(), "startup", telemetry.ServiceHealthObservation{Observed: true, FailureCategory: telemetry.ServiceHealthFailureStartup})
	}()

	<-entered
	consented.Store(false)
	start := time.Now()
	blockedCtrl.Toggle(context.Background(), false)
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Toggle(false) hung waiting on blocked snapshot: took %v", elapsed)
	}
	select {
	case <-sendDone:
	case <-time.After(time.Second):
		t.Fatal("SendFailureEvent did not return promptly after Toggle(false) cancellation")
	}
}

// High #3 regression: a stalled consent read must neither block
// CaptureFailureSnapshot / SendFailureEvent past their context deadline nor
// block Toggle(false) from cancelling and returning immediately.
func TestControllerBlockedConsentRespectsDeadlinesAndAllowsImmediateToggleFalse(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	mock.SetEnabled(false)
	t.Cleanup(func() { mock.SetEnabled(prevMock) })

	consentRelease := make(chan struct{})
	defer close(consentRelease)
	var consentCalls atomic.Int32
	blockedConsent := func() bool {
		if consentCalls.Add(1) == 1 {
			return true // initial construction
		}
		<-consentRelease
		return true
	}

	var sendCalls atomic.Int32
	ctrl := newTelemetryRuntimeController(telemetry.Config{
		Version:     "6.0.0-beta.1",
		DataDir:     t.TempDir(),
		Enabled:     true,
		GetSnapshot: func() telemetry.Snapshot { return telemetry.Snapshot{PVENodes: 1} },
	}, blockedConsent)
	ctrl.sendFn = func(ctx context.Context, cfg telemetry.Config, event string, obs telemetry.ServiceHealthObservation) error {
		sendCalls.Add(1)
		return nil
	}
	ctrl.startFn = func(context.Context, telemetry.Config) bool { return true }
	ctrl.stopFn = func() {}

	// 1. CaptureFailureSnapshot honors deadline even when consent blocks.
	capCtx, capCancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer capCancel()
	start := time.Now()
	ctrl.CaptureFailureSnapshot(capCtx)
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("CaptureFailureSnapshot hung on blocked consent: took %v", elapsed)
	}

	// Reset capture state to test SendFailureEvent + Toggle(false) concurrently.
	ctrl.mu.Lock()
	ctrl.failureCaptureState = failureCaptureNone
	ctrl.mu.Unlock()

	sendDone := make(chan error, 1)
	go func() {
		sendDone <- ctrl.SendFailureEvent(context.Background(), "startup", telemetry.ServiceHealthObservation{
			Observed:        true,
			FailureCategory: telemetry.ServiceHealthFailureStartup,
		})
	}()
	time.Sleep(30 * time.Millisecond)

	// Toggle(false) must acquire the mutex immediately and cancel SendFailureEvent.
	toggleStart := time.Now()
	ctrl.Toggle(context.Background(), false)
	if elapsed := time.Since(toggleStart); elapsed > time.Second {
		t.Fatalf("Toggle(false) hung waiting on blocked consent read: took %v", elapsed)
	}
	select {
	case err := <-sendDone:
		if err != nil {
			t.Fatalf("expected clean suppression nil on Toggle(false), got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("SendFailureEvent did not unblock after Toggle(false)")
	}
	if sendCalls.Load() != 0 {
		t.Fatalf("expected 0 sends when cancelled on blocked consent, got %d", sendCalls.Load())
	}
}

// Medium #1 regression: when CaptureFailureSnapshot times out, deferred
// SendFailureEvent must NOT fall back to calling GetSnapshot against stopped
// tenants (which would report zero resources and monitoring_active=false).
func TestCaptureFailureSnapshotTimeoutSuppressesPostShutdownFallback(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	mock.SetEnabled(false)
	t.Cleanup(func() { mock.SetEnabled(prevMock) })

	snapRelease := make(chan struct{})
	defer close(snapRelease)
	var snapCalls atomic.Int32
	var sendCalls atomic.Int32

	ctrl := newTelemetryRuntimeController(telemetry.Config{
		Version: "6.0.0-beta.1",
		DataDir: t.TempDir(),
		Enabled: true,
		GetSnapshot: func() telemetry.Snapshot {
			if snapCalls.Add(1) == 1 {
				<-snapRelease
			}
			return telemetry.Snapshot{PVENodes: 0}
		},
	}, func() bool { return true })
	ctrl.sendFn = func(ctx context.Context, cfg telemetry.Config, event string, obs telemetry.ServiceHealthObservation) error {
		sendCalls.Add(1)
		if cfg.GetSnapshot != nil {
			_ = cfg.GetSnapshot()
		}
		return nil
	}

	capCtx, capCancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer capCancel()
	ctrl.CaptureFailureSnapshot(capCtx)

	if err := ctrl.SendFailureEvent(context.Background(), "startup", telemetry.ServiceHealthObservation{
		Observed:        true,
		FailureCategory: telemetry.ServiceHealthFailureRuntime,
	}); err != nil {
		t.Fatalf("SendFailureEvent error: %v", err)
	}
	if sendCalls.Load() != 0 || snapCalls.Load() != 1 {
		t.Fatalf("timeout fallback unexpectedly ran: sendCalls=%d snapCalls=%d, want 0 and 1", sendCalls.Load(), snapCalls.Load())
	}
}

// High #4 regression: revoking consent must invalidate any captured failure
// snapshot so a subsequent re-enable cannot transmit pre-revocation data.
func TestRevocationInvalidatesCapturedFailureSnapshotEvenAfterReenable(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	mock.SetEnabled(false)
	t.Cleanup(func() { mock.SetEnabled(prevMock) })

	var consented atomic.Bool
	consented.Store(true)
	var sendCalls atomic.Int32

	ctrl := newTelemetryRuntimeController(telemetry.Config{
		Version:     "6.0.0-beta.1",
		DataDir:     t.TempDir(),
		Enabled:     true,
		GetSnapshot: func() telemetry.Snapshot { return telemetry.Snapshot{PVENodes: 5} },
	}, consented.Load)
	ctrl.startFn = func(context.Context, telemetry.Config) bool { return true }
	ctrl.stopFn = func() {}
	ctrl.sendFn = func(ctx context.Context, cfg telemetry.Config, event string, obs telemetry.ServiceHealthObservation) error {
		sendCalls.Add(1)
		return nil
	}

	ctrl.CaptureFailureSnapshot(context.Background())

	// Revoke consent and re-enable (advancing consent generation as real saves do).
	consented.Store(false)
	config.AdvanceTelemetryConsentGeneration()
	ctrl.Toggle(context.Background(), false)

	consented.Store(true)
	config.AdvanceTelemetryConsentGeneration()
	ctrl.Toggle(context.Background(), true)

	if err := ctrl.SendFailureEvent(context.Background(), "startup", telemetry.ServiceHealthObservation{
		Observed:        true,
		FailureCategory: telemetry.ServiceHealthFailureRuntime,
	}); err != nil {
		t.Fatalf("SendFailureEvent error: %v", err)
	}
	if sendCalls.Load() != 0 {
		t.Fatalf("revoked captured failure snapshot was reused after re-enable: sendCalls=%d, want 0", sendCalls.Load())
	}
}

// High #3 & Low #1 regression (real stop path): StopPeriodicRunner using the
// real telemetry runner must synchronize on GetSnapshot entry and return
// promptly even when the periodic worker's GetSnapshot blocks indefinitely.
func TestStopPeriodicRunnerReturnsPromptlyWhenRealPeriodicSnapshotBlocks(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	mock.SetEnabled(false)
	t.Cleanup(func() { mock.SetEnabled(prevMock) })

	entered := make(chan struct{})
	release := make(chan struct{})
	defer close(release)

	ctrl := newTelemetryRuntimeController(telemetry.Config{
		Version: "6.0.0-beta.1",
		DataDir: t.TempDir(),
		Enabled: true,
		GetSnapshot: func() telemetry.Snapshot {
			select {
			case <-entered:
			default:
				close(entered)
			}
			<-release
			return telemetry.Snapshot{}
		},
	}, func() bool { return true })
	ctrl.startTokenFn = func(ctx context.Context, cfg telemetry.Config) uint64 {
		return telemetry.StartWithDelayForTest(ctx, cfg, time.Millisecond)
	}

	ctrl.Start(context.Background())
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("periodic runner did not enter GetSnapshot")
	}
	start := time.Now()
	ctrl.StopPeriodicRunner()
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("StopPeriodicRunner hung on real periodic runner: took %v", elapsed)
	}
}

// High #3 regression: a stalled preview snapshot in ResetInstallID must not
// hold lifecycleMu or block Toggle(false) / StopPeriodicRunner.
func TestResetInstallIDReleasesLifecycleLockBeforePreview(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	mock.SetEnabled(false)
	t.Cleanup(func() { mock.SetEnabled(prevMock) })

	previewEntered := make(chan struct{})
	previewRelease := make(chan struct{})
	defer close(previewRelease)

	ctrl := newTelemetryRuntimeController(telemetry.Config{
		Version: "6.0.0-beta.1",
		DataDir: t.TempDir(),
		Enabled: true,
	}, func() bool { return true })
	ctrl.startFn = func(context.Context, telemetry.Config) bool { return true }
	ctrl.stopFn = func() {}
	ctrl.resetIDFn = func(string) (string, error) { return "11111111-2222-3333-4444-555555555555", nil }
	ctrl.previewFn = func(telemetry.Config) (telemetry.Ping, error) {
		close(previewEntered)
		<-previewRelease
		return telemetry.Ping{}, nil
	}

	resetDone := make(chan error, 1)
	go func() {
		_, err := ctrl.ResetInstallID(context.Background())
		resetDone <- err
	}()

	<-previewEntered
	start := time.Now()
	ctrl.Toggle(context.Background(), false)
	ctrl.StopPeriodicRunner()
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Toggle(false) or StopPeriodicRunner blocked on ResetInstallID preview: took %v", elapsed)
	}
}

// Medium #4 regression: markFailureMockBlocked must suppress subsequent
// SendFailureEvent unconditionally even after mock mode returns to disabled.
func TestCaptureFailureSnapshotMockObservationRecordsUnconditionalSuppression(t *testing.T) {
	enableCompactMockForTest(t)

	var sendCalls atomic.Int32
	ctrl := newTelemetryRuntimeController(telemetry.Config{
		Version:     "6.0.0-beta.1",
		DataDir:     t.TempDir(),
		Enabled:     true,
		GetSnapshot: func() telemetry.Snapshot { return telemetry.Snapshot{PVENodes: 1} },
	}, func() bool { return true })
	ctrl.sendFn = func(ctx context.Context, cfg telemetry.Config, event string, obs telemetry.ServiceHealthObservation) error {
		sendCalls.Add(1)
		return nil
	}

	ctrl.CaptureFailureSnapshot(context.Background())
	mock.SetEnabled(false)
	if err := ctrl.SendFailureEvent(context.Background(), "startup", telemetry.ServiceHealthObservation{
		Observed:        true,
		FailureCategory: telemetry.ServiceHealthFailureRuntime,
	}); err != nil {
		t.Fatalf("SendFailureEvent error: %v", err)
	}
	if sendCalls.Load() != 0 {
		t.Fatalf("SendFailureEvent ran after mock-suppressed capture: sendCalls=%d, want 0", sendCalls.Load())
	}
}

// High #1 regression: a stalled ResetInstallID (blocked inside resetIDFn) must
// never block Toggle(false) or StopPeriodicRunner, and once resetIDFn unblocks
// it must not restart the runner after opt-out/shutdown.
func TestResetInstallIDBlockedWriteDoesNotBlockToggleFalseOrShutdown(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	mock.SetEnabled(false)
	t.Cleanup(func() { mock.SetEnabled(prevMock) })

	resetEntered := make(chan struct{})
	resetRelease := make(chan struct{})
	var startCalls atomic.Int32

	ctrl := newTelemetryRuntimeController(telemetry.Config{
		Version: "6.0.0-beta.1",
		DataDir: t.TempDir(),
		Enabled: true,
	}, func() bool { return true })
	ctrl.startFn = func(context.Context, telemetry.Config) bool {
		startCalls.Add(1)
		return true
	}
	ctrl.stopFn = func() {}
	ctrl.previewFn = func(telemetry.Config) (telemetry.Ping, error) { return telemetry.Ping{}, nil }
	ctrl.resetIDFn = func(string) (string, error) {
		close(resetEntered)
		<-resetRelease
		return "11111111-2222-3333-4444-555555555555", nil
	}

	resetDone := make(chan error, 1)
	go func() {
		_, err := ctrl.ResetInstallID(context.Background())
		resetDone <- err
	}()

	<-resetEntered
	start := time.Now()
	ctrl.Toggle(context.Background(), false)
	ctrl.StopPeriodicRunner()
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Toggle(false) or StopPeriodicRunner blocked on stalled ResetInstallID write: took %v", elapsed)
	}
	close(resetRelease)
	if err := <-resetDone; err != nil {
		t.Fatalf("ResetInstallID returned error: %v", err)
	}
	if startCalls.Load() != 0 {
		t.Fatalf("late ResetInstallID restarted runner after Toggle(false): startCalls=%d, want 0", startCalls.Load())
	}
}

// Medium #6 regression: if Start fails to launch the periodic runner (e.g.
// install-ID storage is temporarily unwritable), Reconcile must retry once
// startup succeeds instead of permanently seeing running=true.
func TestReconcileRetriesStartAfterTransientRunnerStartFailure(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	mock.SetEnabled(false)
	t.Cleanup(func() { mock.SetEnabled(prevMock) })

	var attempts atomic.Int32
	ctrl := newTelemetryRuntimeController(telemetry.Config{
		Version: "6.0.0-beta.1",
		DataDir: t.TempDir(),
		Enabled: true,
	}, func() bool { return true })
	ctrl.startFn = func(context.Context, telemetry.Config) bool {
		return attempts.Add(1) >= 2
	}
	ctrl.stopFn = func() {}

	ctrl.Start(context.Background())
	if attempts.Load() != 1 {
		t.Fatalf("expected 1 start attempt, got %d", attempts.Load())
	}
	ctrl.Reconcile(context.Background())
	if attempts.Load() != 2 {
		t.Fatalf("Reconcile did not retry after failed initial start: attempts=%d, want 2", attempts.Load())
	}
	// Once started, a subsequent Reconcile does not restart unnecessarily.
	ctrl.Reconcile(context.Background())
	if attempts.Load() != 2 {
		t.Fatalf("Reconcile restarted already-running worker: attempts=%d, want 2", attempts.Load())
	}
}

// Medium #5 regression: CaptureFailureSnapshot passes ctx to GetSnapshotContext
// so timeout cancels the collector directly rather than leaking background work.
func TestCaptureFailureSnapshotCancelsContextAwareCollectorOnTimeout(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	mock.SetEnabled(false)
	t.Cleanup(func() { mock.SetEnabled(prevMock) })

	collectorCanceled := make(chan struct{})
	ctrl := newTelemetryRuntimeController(telemetry.Config{
		Version: "6.0.0-beta.1",
		DataDir: t.TempDir(),
		Enabled: true,
		GetSnapshotContext: func(ctx context.Context) telemetry.Snapshot {
			<-ctx.Done()
			close(collectorCanceled)
			return telemetry.Snapshot{}
		},
	}, func() bool { return true })

	capCtx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	ctrl.CaptureFailureSnapshot(capCtx)

	select {
	case <-collectorCanceled:
	case <-time.After(time.Second):
		t.Fatal("GetSnapshotContext did not observe cancellation on CaptureFailureSnapshot timeout")
	}
}

// Medium #3 regression: an obsolete pending Start returning after an opt-out
// and re-enable must not stop the replacement runner or clear running=true.
func TestObsoleteRunnerStartDoesNotStopReplacementRunner(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	mock.SetEnabled(false)
	t.Cleanup(func() { mock.SetEnabled(prevMock) })

	firstStartEntered := make(chan struct{})
	firstStartRelease := make(chan struct{})
	var startCount atomic.Int32
	var stopCount atomic.Int32

	ctrl := newTelemetryRuntimeController(telemetry.Config{
		Version: "6.0.0-beta.1",
		DataDir: t.TempDir(),
		Enabled: true,
	}, func() bool { return true })
	ctrl.startFn = func(ctx context.Context, cfg telemetry.Config) bool {
		if startCount.Add(1) == 1 {
			close(firstStartEntered)
			<-firstStartRelease
			return true
		}
		return true
	}
	ctrl.stopFn = func() {
		stopCount.Add(1)
	}

	start1Done := make(chan struct{})
	go func() {
		ctrl.Start(context.Background())
		close(start1Done)
	}()

	<-firstStartEntered
	// Opt out (stop #1), then re-enable (start #2).
	ctrl.Toggle(context.Background(), false)
	stopsAfterOptOut := stopCount.Load()
	ctrl.Toggle(context.Background(), true)
	if startCount.Load() != 2 {
		t.Fatalf("expected replacement start #2, got %d", startCount.Load())
	}

	// Now let the obsolete start #1 finish: it must NOT call stopFn or clear running.
	close(firstStartRelease)
	<-start1Done

	if stopCount.Load() != stopsAfterOptOut {
		t.Fatalf("obsolete start #1 stopped replacement runner: stops=%d, want %d", stopCount.Load(), stopsAfterOptOut)
	}
	ctrl.mu.Lock()
	stillRunning := ctrl.running
	ctrl.mu.Unlock()
	if !stillRunning {
		t.Fatal("obsolete start #1 cleared running=true of replacement runner")
	}
}

// Medium #3 regression: a delayed Toggle(false) whose stopTokenFn executes
// after a concurrent opt-in has already started a replacement runner must NOT
// stop the replacement runner (token mismatch leaves the new runner running).
func TestDelayedToggleFalseDoesNotStopReplacementRunner(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	mock.SetEnabled(false)
	t.Cleanup(func() { mock.SetEnabled(prevMock) })

	var stoppedTokens []uint64
	stopEntered := make(chan struct{})
	stopRelease := make(chan struct{})
	var nextTok atomic.Uint64

	ctrl := newTelemetryRuntimeController(telemetry.Config{
		Version: "6.0.0-beta.1",
		DataDir: t.TempDir(),
		Enabled: true,
	}, func() bool { return true })
	ctrl.startTokenFn = func(ctx context.Context, cfg telemetry.Config) uint64 {
		return nextTok.Add(1)
	}
	ctrl.stopTokenFn = func(tok uint64) {
		if tok == 1 {
			close(stopEntered)
			<-stopRelease
		}
		stoppedTokens = append(stoppedTokens, tok)
	}

	ctrl.Start(context.Background())

	// Launch Toggle(false) which captures token=1 and pauses inside stopTokenFn.
	optOutDone := make(chan struct{})
	go func() {
		ctrl.Toggle(context.Background(), false)
		close(optOutDone)
	}()
	<-stopEntered

	// While Toggle(false) is paused, opt-in starts replacement runner token=2.
	ctrl.Toggle(context.Background(), true)
	ctrl.mu.Lock()
	activeTok := ctrl.activeRunnerToken
	running := ctrl.running
	ctrl.mu.Unlock()
	if activeTok != 2 || !running {
		t.Fatalf("replacement runner not active: token=%d running=%v", activeTok, running)
	}

	// Release delayed Toggle(false): it only passes token=1 (never token=2), and
	// leaves replacement runner token=2 active.
	close(stopRelease)
	<-optOutDone
	if len(stoppedTokens) != 1 || stoppedTokens[0] != 1 {
		t.Fatalf("delayed Toggle(false) stopped unexpected tokens: %v, want [1]", stoppedTokens)
	}
	ctrl.mu.Lock()
	stillTok := ctrl.activeRunnerToken
	stillRunning := ctrl.running
	ctrl.mu.Unlock()
	if stillTok != 2 || !stillRunning {
		t.Fatalf("delayed Toggle(false) disrupted replacement runner: token=%d running=%v", stillTok, stillRunning)
	}
}

// Medium #1 regression: an older opt-out that pauses BEFORE entering
// ToggleAtGeneration must be rejected as stale once a newer opt-in advances
// consent generation, leaving the newer runner running untouched.
func TestStaleToggleFalseBeforeLockDoesNotCancelNewerOptInRunner(t *testing.T) {
	t.Parallel()

	var (
		consentMu  sync.Mutex
		consentOn         = true
		consentGen uint64 = 10
	)
	ctrl := newTelemetryRuntimeController(telemetry.Config{
		Version: "6.0.0-beta.1",
		DataDir: t.TempDir(),
		Enabled: true,
	}, func() bool {
		consentMu.Lock()
		defer consentMu.Unlock()
		return consentOn
	})
	ctrl.consentGenFn = func() uint64 {
		consentMu.Lock()
		defer consentMu.Unlock()
		return consentGen
	}

	var (
		mu         sync.Mutex
		nextToken  uint64
		runningTok = make(map[uint64]bool)
	)
	ctrl.startTokenFn = func(ctx context.Context, cfg telemetry.Config) uint64 {
		mu.Lock()
		defer mu.Unlock()
		nextToken++
		runningTok[nextToken] = true
		return nextToken
	}
	ctrl.stopTokenFn = func(tok uint64) {
		mu.Lock()
		defer mu.Unlock()
		delete(runningTok, tok)
	}

	// Start runner at gen 10.
	ctrl.Start(context.Background())

	// Older opt-out was committed at gen 11, then paused before calling ToggleAtGeneration.
	// Meanwhile a newer opt-in committed at gen 12 and ran ToggleAtGeneration first.
	consentMu.Lock()
	consentOn = true
	consentGen = 12
	consentMu.Unlock()

	outOptIn := ctrl.ToggleAtGeneration(context.Background(), true, 12)
	if !outOptIn.RunnerStarted || outOptIn.Stale {
		t.Fatalf("opt-in outcome = %+v, want RunnerStarted=true Stale=false", outOptIn)
	}

	// Now the delayed older opt-out (gen 11) finally arrives.
	outOptOut := ctrl.ToggleAtGeneration(context.Background(), false, 11)
	if !outOptOut.Stale {
		t.Fatalf("stale opt-out outcome = %+v, want Stale=true", outOptOut)
	}

	mu.Lock()
	defer mu.Unlock()
	if !runningTok[nextToken] {
		t.Fatalf("stale opt-out cancelled newer opt-in runner token %d", nextToken)
	}
}

// Low #2 regression: ToggleAtGeneration(true, ...) reports PreferenceEnabled=true
// and RunnerStarted=false when runner startup fails (e.g. install-ID storage error).
func TestToggleTrueReportsFailedRunnerStartHonestly(t *testing.T) {
	t.Parallel()

	ctrl := newTelemetryRuntimeController(telemetry.Config{
		Version: "6.0.0-beta.1",
		DataDir: t.TempDir(),
		Enabled: true,
	}, func() bool { return true })
	gen := config.TelemetryConsentGeneration()
	ctrl.startTokenFn = func(context.Context, telemetry.Config) uint64 {
		return 0 // Simulate install-ID storage failure
	}
	out := ctrl.ToggleAtGeneration(context.Background(), true, gen)
	if !out.PreferenceEnabled || out.RunnerStarted || out.Stale {
		t.Fatalf("failed start outcome = %+v, want PreferenceEnabled=true RunnerStarted=false Stale=false", out)
	}
}

// Medium #9 + Low #1 regression: a replacement opt-in superseded mid-launch by
// a consent generation advance must return Stale=true (not startup failure),
// clear running=false while owning activeStartID, and let Reconcile recover.
func TestSupersededReplacementStartClearsRunningAndReportsStale(t *testing.T) {
	t.Parallel()

	var (
		consentMu  sync.Mutex
		consentOn         = true
		consentGen uint64 = 1
	)
	ctrl := newTelemetryRuntimeController(telemetry.Config{
		Version: "6.0.0-beta.1",
		DataDir: t.TempDir(),
		Enabled: true,
	}, func() bool {
		consentMu.Lock()
		defer consentMu.Unlock()
		return consentOn
	})
	ctrl.consentGenFn = func() uint64 {
		consentMu.Lock()
		defer consentMu.Unlock()
		return consentGen
	}

	var (
		mu         sync.Mutex
		nextToken  uint64
		runningTok = make(map[uint64]bool)
	)
	startEntered := make(chan struct{})
	releaseStart := make(chan struct{})
	var calls atomic.Int32
	ctrl.startTokenFn = func(ctx context.Context, cfg telemetry.Config) uint64 {
		call := calls.Add(1)
		if call == 2 {
			close(startEntered)
			<-releaseStart
		}
		mu.Lock()
		defer mu.Unlock()
		nextToken++
		runningTok[nextToken] = true
		return nextToken
	}
	ctrl.stopTokenFn = func(tok uint64) {
		mu.Lock()
		defer mu.Unlock()
		delete(runningTok, tok)
	}

	// Launch initial worker at gen 1.
	ctrl.Start(context.Background())

	// Launch replacement at gen 2; advance consentGen to 3 while it is launching.
	consentMu.Lock()
	consentGen = 2
	consentMu.Unlock()
	outCh := make(chan ToggleOutcome, 1)
	go func() {
		outCh <- ctrl.ToggleAtGeneration(context.Background(), true, 2)
	}()
	<-startEntered
	consentMu.Lock()
	consentGen = 3
	consentMu.Unlock()
	close(releaseStart)

	out := <-outCh
	if !out.Stale || out.RunnerStarted {
		t.Fatalf("superseded start outcome = %+v, want Stale=true RunnerStarted=false", out)
	}

	// Subsequent Reconcile must see running==false and recover a live worker.
	ctrl.Reconcile(context.Background())
	mu.Lock()
	defer mu.Unlock()
	if len(runningTok) != 1 {
		t.Fatalf("expected 1 live worker after Reconcile recovery, got %d (%+v)", len(runningTok), runningTok)
	}
}

// Medium #4 regression: Reconcile encountering a transient root-import fence
// must retry briefly and keep the periodic runner alive instead of stopping it.
func TestReconcileKeepsRunnerAliveAcrossTransientRootImportFence(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	mock.SetEnabled(false)
	t.Cleanup(func() { mock.SetEnabled(prevMock) })

	var fenceActive atomic.Bool
	fenceActive.Store(false)

	var nextTok atomic.Uint64
	var stops atomic.Int32

	ctrl := newTelemetryRuntimeController(telemetry.Config{
		Version: "6.0.0-beta.1",
		DataDir: t.TempDir(),
		Enabled: true,
	}, func() bool {
		return !fenceActive.Load()
	})
	ctrl.startTokenFn = func(ctx context.Context, cfg telemetry.Config) uint64 {
		return nextTok.Add(1)
	}
	ctrl.stopTokenFn = func(token uint64) {
		stops.Add(1)
	}
	ctrl.SetConsentStatusResolver(func() (bool, bool) {
		if fenceActive.Load() {
			return false, true
		}
		return true, false
	})

	// Start the runner normally, then activate a transient root-import fence.
	ctrl.Start(context.Background())
	fenceActive.Store(true)

	// Release the fence shortly after Reconcile begins.
	go func() {
		time.Sleep(40 * time.Millisecond)
		fenceActive.Store(false)
	}()

	ctrl.Reconcile(context.Background())

	if got := stops.Load(); got != 0 {
		t.Fatalf("expected Reconcile not to stop runner during transient import fence, got %d stops", got)
	}
	ctrl.mu.Lock()
	stillRunning := ctrl.running
	ctrl.mu.Unlock()
	if !stillRunning {
		t.Fatal("expected periodic runner to remain running after transient import fence cleared")
	}
}

// Medium #6 regression: Start and ToggleAtGeneration(true) must respect the
// transient root-import fence so a rolled-back import never skips startup or
// stops an opted-in runner.
func TestStartAndToggleTrueRespectTransientRootImportFence(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	mock.SetEnabled(false)
	t.Cleanup(func() { mock.SetEnabled(prevMock) })

	var fenceActive atomic.Bool
	fenceActive.Store(true)

	var starts atomic.Int32
	var stops atomic.Int32
	var nextTok atomic.Uint64

	ctrl := newTelemetryRuntimeController(telemetry.Config{
		Version: "6.0.0-beta.1",
		DataDir: t.TempDir(),
		Enabled: true,
	}, func() bool {
		return !fenceActive.Load()
	})
	ctrl.startTokenFn = func(ctx context.Context, cfg telemetry.Config) uint64 {
		starts.Add(1)
		return nextTok.Add(1)
	}
	ctrl.stopTokenFn = func(token uint64) {
		stops.Add(1)
	}
	ctrl.consentGenFn = func() uint64 { return 1 }
	ctrl.SetConsentStatusResolver(func() (bool, bool) {
		if fenceActive.Load() {
			return false, true
		}
		return true, false
	})

	go func() {
		time.Sleep(40 * time.Millisecond)
		fenceActive.Store(false)
	}()

	ctrl.Start(context.Background())
	if starts.Load() != 1 {
		t.Fatalf("expected Start to launch runner once transient fence cleared, got starts=%d", starts.Load())
	}

	// Re-activate fence while ToggleAtGeneration(true) runs with a context that
	// expires before the fence clears: runner must NOT be stopped.
	fenceActive.Store(true)
	shortCtx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	outcome := ctrl.ToggleAtGeneration(shortCtx, true, 1)
	if !outcome.PreferenceEnabled || stops.Load() != 0 {
		t.Fatalf("ToggleAtGeneration(true) while still fenced unexpectedly stopped runner: outcome=%+v stops=%d", outcome, stops.Load())
	}
	// When the fence clears mid-retry, ToggleAtGeneration(true) succeeds and keeps runner running.
	go func() {
		time.Sleep(40 * time.Millisecond)
		fenceActive.Store(false)
	}()
	outcome2 := ctrl.ToggleAtGeneration(context.Background(), true, 1)
	if !outcome2.PreferenceEnabled || !outcome2.RunnerStarted {
		t.Fatalf("ToggleAtGeneration(true) after fence cleared did not keep runner active: outcome=%+v", outcome2)
	}
}

func TestRound36_SettingsPreviewKeepsDormantTenantDormantAndUnchanged(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	mock.SetEnabled(false)
	t.Cleanup(func() { mock.SetEnabled(prevMock) })

	dir := t.TempDir()
	rootP := config.NewConfigPersistence(dir)
	disabled := false
	if err := rootP.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &disabled}); err != nil {
		t.Fatalf("save opted-out system settings: %v", err)
	}

	// Seed a .license-key with mode 0644 to verify preview does not chmod it.
	keyPath := filepath.Join(dir, ".license-key")
	keyBytes := make([]byte, 32)
	for i := range keyBytes {
		keyBytes[i] = byte(i + 7)
	}
	if err := os.WriteFile(keyPath, keyBytes, 0o644); err != nil {
		t.Fatalf("seed .license-key: %v", err)
	}
	if err := os.Chmod(keyPath, 0o644); err != nil {
		t.Fatalf("chmod .license-key: %v", err)
	}

	tok, err := config.NewAPITokenRecord("srv-r36-preview.12345678", "SettingsRead", []string{config.ScopeSettingsRead})
	if err != nil {
		t.Fatalf("new settings token: %v", err)
	}
	cfg := &config.Config{
		DataPath:           dir,
		ConfigPath:         dir,
		TelemetryEnabled:   false,
		MultiTenantEnabled: true,
		EnvOverrides:       make(map[string]bool),
		APITokens:          []config.APITokenRecord{*tok},
	}
	mtp := config.NewMultiTenantPersistence(dir)
	rm, err := monitoring.NewReloadableMonitor(cfg, mtp, nil)
	if err != nil {
		t.Fatalf("NewReloadableMonitor: %v", err)
	}
	t.Cleanup(rm.Stop)
	mtm := rm.GetMultiTenantMonitor()

	router := api.NewRouter(cfg, nil, mtm, nil, nil, "1.0.0")
	t.Cleanup(func() {
		if lh := router.GetLicenseHandlers(); lh != nil {
			lh.StopAllBackgroundLoops()
		}
	})

	collector := buildServerTelemetrySnapshotCollector(cfg, dir, mtp, rm, router)
	ctrl := newTelemetryRuntimeController(telemetry.Config{
		Version:            "1.0.0",
		DataDir:            dir,
		Enabled:            false,
		GetSnapshot:        func() telemetry.Snapshot { return collector(context.Background()) },
		GetSnapshotContext: collector,
	}, router.EffectiveTelemetryEnabled)
	router.SetTelemetryPreviewFunc(ctrl.BuildPreview)

	// Seed a genuinely dormant tenant directory right before the Settings preview
	// request (zero files, no .encryption.key, never loaded by server startup).
	dormantDir := filepath.Join(dir, "orgs", "dormant-preview")
	if err := os.MkdirAll(dormantDir, 0o700); err != nil {
		t.Fatalf("mkdir dormant tenant: %v", err)
	}
	if err := os.Chmod(keyPath, 0o644); err != nil {
		t.Fatalf("reset .license-key mode before preview: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/system/settings/telemetry-preview", nil)
	req.Header.Set("X-API-Token", "srv-r36-preview.12345678")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview status=%d body=%s", rec.Code, rec.Body.String())
	}
	var envelope struct {
		Payload map[string]any `json:"payload"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode preview payload: %v", err)
	}
	if v, ok := envelope.Payload["schema_version"].(float64); !ok || int(v) != 27 {
		t.Fatalf("unexpected schema_version=%v want %d (body=%s)", envelope.Payload["schema_version"], 27, rec.Body.String())
	}

	if mon, running := mtm.PeekMonitor("dormant-preview"); running || mon != nil {
		t.Fatalf("opted-out preview started dormant tenant monitor: running=%v mon=%v", running, mon)
	}
	entries, err := os.ReadDir(dormantDir)
	if err != nil {
		t.Fatalf("ReadDir dormant tenant: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("opted-out preview created files in dormant tenant dir: %v", entries)
	}
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("stat .license-key: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o644 {
		t.Fatalf("opted-out preview modified .license-key permissions: got %o want 0644", perm)
	}
}

// High #5 regression: even when telemetry is enabled, snapshot collection must
// stay strictly read-only and never wake dormant tenants or create tenant keys.
func TestRound37_EnabledSnapshotCollectorKeepsDormantTenantDormant(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	mock.SetEnabled(false)
	t.Cleanup(func() { mock.SetEnabled(prevMock) })

	baseDir := t.TempDir()
	mtp := config.NewMultiTenantPersistence(baseDir)
	rootP, err := mtp.GetPersistence("default")
	if err != nil {
		t.Fatalf("root persistence: %v", err)
	}
	enabled := true
	if err := rootP.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("save enabled system settings: %v", err)
	}

	cfg := &config.Config{
		DataPath:         baseDir,
		ConfigPath:       baseDir,
		TelemetryEnabled: true,
	}
	rm, err := monitoring.NewReloadableMonitor(cfg, mtp, nil)
	if err != nil {
		t.Fatalf("NewReloadableMonitor: %v", err)
	}
	t.Cleanup(func() { rm.Stop() })

	// Seed a dormant tenant directory AFTER startup.
	dormantDir := filepath.Join(baseDir, "orgs", "dormant-live-snap")
	if err := os.MkdirAll(dormantDir, 0o700); err != nil {
		t.Fatalf("mkdir dormant tenant: %v", err)
	}

	collector := buildServerTelemetrySnapshotCollector(cfg, "test-version", mtp, rm, nil)
	snap := collector(context.Background())
	_ = snap

	if mtm := rm.GetMultiTenantMonitor(); mtm != nil {
		if mon, running := mtm.PeekMonitor("dormant-live-snap"); running || mon != nil {
			t.Fatalf("enabled snapshot collector woke dormant tenant monitor: running=%v mon=%v", running, mon)
		}
	}
	entries, err := os.ReadDir(dormantDir)
	if err != nil {
		t.Fatalf("ReadDir dormant tenant: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("enabled snapshot collector created files in dormant tenant dir: %v", entries)
	}
}

// Medium #3 regression: even when telemetry is enabled, snapshot collection
// reads only LoadedService and never lazily initializes an unloaded license service.
func TestRound38_EnabledSnapshotCollectorNeverInitializesUnloadedLicenseService(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	mock.SetEnabled(false)
	t.Cleanup(func() { mock.SetEnabled(prevMock) })

	baseDir := t.TempDir()
	mtp := config.NewMultiTenantPersistence(baseDir)
	rootP, err := mtp.GetPersistence("default")
	if err != nil {
		t.Fatalf("root persistence: %v", err)
	}
	enabled := true
	if err := rootP.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("save enabled settings: %v", err)
	}
	cfg := &config.Config{
		DataPath:         baseDir,
		ConfigPath:       baseDir,
		TelemetryEnabled: true,
	}
	lh := api.NewLicenseHandlers(mtp, false, cfg)

	snap := telemetry.Snapshot{}
	applyLicenseTelemetrySnapshot(&snap, context.Background(), lh, false)
	if svc := lh.LoadedService(context.Background()); svc != nil {
		t.Fatal("telemetry snapshot collection lazily initialized an unloaded license service")
	}
}

// Nobody has seen the setup switch on a new install, so nothing may leave it
// until sign-in exists, including a failure report. Finishing setup then starts
// the runner without a restart, and an opt-out saved by the same setup step
// still prevents it.
func TestTelemetryWaitsForFirstRunSetup(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	if err := mock.SetEnabled(false); err != nil {
		t.Fatalf("disable mock mode: %v", err)
	}
	t.Cleanup(func() { _ = mock.SetEnabled(prevMock) })

	for _, tc := range []struct {
		name       string
		env        map[string]bool
		enabled    bool
		optOut     bool
		setup      bool
		wantStarts int32
	}{
		{name: "never set up", enabled: true},
		{name: "setup keeps the default", enabled: true, setup: true, wantStarts: 1},
		{name: "setup opts out", enabled: true, setup: true, optOut: true},
		{name: "environment opted in", enabled: true, env: map[string]bool{"PULSE_TELEMETRY": true}, wantStarts: 1},
		{name: "environment opted out", env: map[string]bool{"telemetryEnabled": true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			cfg := &config.Config{DataPath: dir, ConfigPath: dir, TelemetryEnabled: tc.enabled, EnvOverrides: tc.env}
			mtm := monitoring.NewMultiTenantMonitor(cfg, config.NewMultiTenantPersistence(dir), nil)
			t.Cleanup(mtm.Stop)
			router := api.NewRouter(cfg, nil, mtm, nil, nil, "1.0.0")

			var starts, sends atomic.Int32
			ctrl := newTelemetryRuntimeController(telemetry.Config{Enabled: tc.enabled}, func() bool {
				return api.TelemetryChoiceOffered(cfg)
			})
			ctrl.startTokenFn = func(context.Context, telemetry.Config) uint64 { return uint64(starts.Add(1)) }
			ctrl.stopTokenFn = func(uint64) {}
			ctrl.sendFn = func(_ context.Context, c telemetry.Config, _ string, _ telemetry.ServiceHealthObservation) error {
				if c.IsEnabled() {
					sends.Add(1)
				}
				return nil
			}
			fail := func() int32 {
				before := sends.Load()
				if err := ctrl.SendFailureEvent(context.Background(), "startup", telemetry.ServiceHealthObservation{Observed: true}); err != nil {
					t.Fatalf("SendFailureEvent: %v", err)
				}
				return sends.Load() - before
			}
			chosen := tc.env != nil
			if !chosen && fail() != 0 {
				t.Fatal("a failure before the server was ready was reported before setup")
			}

			ctrl.ConfigureFor(telemetry.Config{Enabled: tc.enabled}, router)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan struct{})
			go func() {
				defer close(done)
				ctrl.StartOnceOffered(ctx, router.TelemetryChoiceOffered, time.Millisecond)
			}()

			if !chosen {
				ctrl.Reconcile(ctx) // a monitor reload must not get round the wait
				time.Sleep(20 * time.Millisecond)
				if starts.Load() != 0 || fail() != 0 {
					t.Fatal("telemetry ran before setup was complete")
				}
			}
			if tc.setup {
				if tc.optOut {
					off := false
					if err := config.NewConfigPersistence(dir).SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &off}); err != nil {
						t.Fatalf("save opt-out: %v", err)
					}
				}
				config.Mu.Lock()
				cfg.AuthUser, cfg.AuthPass = "admin", "hash"
				config.Mu.Unlock()
			}
			if tc.setup || chosen {
				select {
				case <-done:
				case <-time.After(5 * time.Second):
					t.Fatal("telemetry did not notice that the choice had been made")
				}
			} else {
				cancel()
				<-done
			}
			if got := starts.Load(); got != tc.wantStarts {
				t.Fatalf("runner starts = %d, want %d", got, tc.wantStarts)
			}
			if got := fail(); got != tc.wantStarts {
				t.Fatalf("failure reports = %d, want %d", got, tc.wantStarts)
			}
		})
	}
}
