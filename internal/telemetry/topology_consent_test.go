package telemetry

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
)

func TestSendServiceHealthEventAndSendEventHonorLiveConsentHook(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	mock.SetEnabled(false)
	t.Cleanup(func() { mock.SetEnabled(prevMock) })

	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	prevEndpoint := pingEndpoint
	pingEndpoint = srv.URL
	t.Cleanup(func() { pingEndpoint = prevEndpoint })

	var consented atomic.Bool
	consented.Store(true)

	var snapshotCalls atomic.Int32
	cfg := Config{
		Version:   "5.1.0",
		DataDir:   t.TempDir(),
		Enabled:   true,
		IsEnabled: consented.Load,
		GetSnapshot: func() Snapshot {
			snapshotCalls.Add(1)
			return Snapshot{
				InfrastructureMapTopologyTelemetryAvailable: true,
				InfrastructureMapTopologyReadDays30d:        1,
				InfrastructureMapTopologyCLIDays30d:         1,
			}
		},
	}

	// Flip consent to false even though the copied cfg.Enabled boolean is still true.
	consented.Store(false)

	obs := ServiceHealthObservation{
		Observed:        true,
		FailureCategory: ServiceHealthFailureStartup,
	}
	if err := SendServiceHealthEvent(context.Background(), cfg, "startup", obs); err != nil {
		t.Fatalf("SendServiceHealthEvent returned error after opt-out: %v", err)
	}
	sendEvent(context.Background(), cfg, "heartbeat")

	if requests.Load() != 0 {
		t.Fatalf("expected 0 outbound HTTP requests after opt-out, got %d", requests.Load())
	}
	if snapshotCalls.Load() != 0 {
		t.Fatalf("expected 0 snapshot calls after opt-out, got %d", snapshotCalls.Load())
	}

	// Re-enable consent and confirm outbound delivery works against the test receiver.
	consented.Store(true)
	if err := SendServiceHealthEvent(context.Background(), cfg, "startup", obs); err != nil {
		t.Fatalf("SendServiceHealthEvent after re-enable: %v", err)
	}
	if requests.Load() != 1 || snapshotCalls.Load() != 1 {
		t.Fatalf("expected 1 outbound request and 1 snapshot after re-enable, got requests=%d snapshots=%d", requests.Load(), snapshotCalls.Load())
	}
}

// High #4 deterministic regression: pause snapshot collection inside
// SendServiceHealthEvent, revoke consent while collection is in flight, resume
// collection, and assert zero outbound HTTP requests reach the receiver.
func TestSendServiceHealthEventSuppressesDispatchWhenConsentRevokedDuringSnapshot(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	mock.SetEnabled(false)
	t.Cleanup(func() { mock.SetEnabled(prevMock) })

	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	prevEndpoint := pingEndpoint
	pingEndpoint = srv.URL
	t.Cleanup(func() { pingEndpoint = prevEndpoint })

	var consented atomic.Bool
	consented.Store(true)

	snapEntered := make(chan struct{})
	snapRelease := make(chan struct{})
	cfg := Config{
		Version:   "5.1.0",
		DataDir:   t.TempDir(),
		Enabled:   true,
		IsEnabled: consented.Load,
		GetSnapshot: func() Snapshot {
			close(snapEntered)
			<-snapRelease
			return Snapshot{
				InfrastructureMapTopologyTelemetryAvailable: true,
				InfrastructureMapTopologyReadDays30d:        2,
			}
		},
	}

	done := make(chan error, 1)
	go func() {
		done <- SendServiceHealthEvent(context.Background(), cfg, "startup", ServiceHealthObservation{
			Observed:        true,
			FailureCategory: ServiceHealthFailureStartup,
		})
	}()

	<-snapEntered
	consented.Store(false)
	close(snapRelease)

	if err := <-done; err != nil {
		t.Fatalf("SendServiceHealthEvent returned unexpected error: %v", err)
	}
	if requests.Load() != 0 {
		t.Fatalf("expected 0 outbound HTTP requests when consent revoked during snapshot, got %d", requests.Load())
	}
}

// Medium #6 + Low #2 regression: concurrent install-ID rotation, preview
// builds, and concurrent Start/Stop must join all workers cleanly and never
// race or fail.
func TestTelemetryInstallIDResetAndLifecycleConcurrent(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	mock.SetEnabled(false)
	t.Cleanup(func() { mock.SetEnabled(prevMock) })

	dataDir := t.TempDir()
	cfg := Config{
		Version: "5.1.0",
		DataDir: dataDir,
		Enabled: true,
	}

	stopCh := make(chan struct{})
	errCh := make(chan error, 32)
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stopCh:
				return
			default:
				if _, err := ResetInstallID(dataDir); err != nil {
					errCh <- err
					return
				}
			}
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 16; i++ {
			Stop()
		}
	}()

	for i := 0; i < 16; i++ {
		ping, err := BuildPreview(cfg)
		if err != nil || ping.InstallID == "" {
			close(stopCh)
			wg.Wait()
			t.Fatalf("BuildPreview failed during concurrent reset: ping=%+v err=%v", ping, err)
		}
		Start(context.Background(), cfg)
	}
	close(stopCh)
	wg.Wait()
	Stop()

	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent ResetInstallID error: %v", err)
	}
}

// High #3 regression: pause AFTER post-build check and request creation (right
// before http.DefaultClient.Do), revoke consent, resume, and assert zero HTTP
// requests hit the receiver.
func TestSendServiceHealthEventSuppressesDispatchWhenConsentRevokedBeforeTransport(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	mock.SetEnabled(false)
	t.Cleanup(func() { mock.SetEnabled(prevMock) })

	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	prevEndpoint := pingEndpoint
	pingEndpoint = srv.URL
	t.Cleanup(func() { pingEndpoint = prevEndpoint })

	var consented atomic.Bool
	consented.Store(true)

	entered := make(chan struct{})
	release := make(chan struct{})
	prevHook := beforeHTTPDispatchFn
	beforeHTTPDispatchFn = func() {
		close(entered)
		<-release
	}
	t.Cleanup(func() { beforeHTTPDispatchFn = prevHook })

	cfg := Config{
		Version:   "5.1.0",
		DataDir:   t.TempDir(),
		Enabled:   true,
		IsEnabled: consented.Load,
	}
	done := make(chan error, 1)
	go func() {
		done <- SendServiceHealthEvent(context.Background(), cfg, "startup", ServiceHealthObservation{
			Observed:        true,
			FailureCategory: ServiceHealthFailureStartup,
		})
	}()

	<-entered
	consented.Store(false)
	close(release)

	if err := <-done; err != nil {
		t.Fatalf("SendServiceHealthEvent returned error: %v", err)
	}
	if requests.Load() != 0 {
		t.Fatalf("expected 0 HTTP requests after pre-transport revocation, got %d", requests.Load())
	}
}

// useCompactMockConfigForTest configures a minimal mock estate while mock mode
// is disabled so tests that only toggle mock.SetEnabled(true) do not rebuild
// the full 50-node DefaultConfig estate on every transition.
func useCompactMockConfigForTest(t *testing.T) {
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
	t.Cleanup(func() {
		_ = mock.SetEnabled(false)
		mock.SetMockConfig(prevCfg)
		if prevMock {
			_ = mock.SetEnabled(true)
		}
	})
}

// Medium #4 regression: a complete live -> mock -> live transition during
// outbound snapshot collection must discard the ping and make 0 HTTP requests.
func TestSendEventAndFailureSuppressFullMockToggleDuringSnapshot(t *testing.T) {
	useCompactMockConfigForTest(t)

	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	prevEndpoint := pingEndpoint
	pingEndpoint = srv.URL
	t.Cleanup(func() { pingEndpoint = prevEndpoint })

	cfg := Config{
		Version: "5.1.0",
		DataDir: t.TempDir(),
		Enabled: true,
		GetSnapshot: func() Snapshot {
			_ = mock.SetEnabled(true)
			_ = mock.SetEnabled(false)
			return Snapshot{
				InfrastructureMapTopologyTelemetryAvailable: true,
				InfrastructureMapTopologyReadDays30d:        5,
			}
		},
	}

	sendEvent(context.Background(), cfg, "heartbeat")
	if err := SendServiceHealthEvent(context.Background(), cfg, "startup", ServiceHealthObservation{
		Observed:        true,
		FailureCategory: ServiceHealthFailureStartup,
	}); err != nil {
		t.Fatalf("SendServiceHealthEvent returned error: %v", err)
	}
	if requests.Load() != 0 {
		t.Fatalf("expected 0 HTTP requests for snapshot spanning live->mock->live, got %d", requests.Load())
	}
}

// Medium #7 + Low #2 regression: deterministically synchronize BuildPreview
// right before acquiring installIDMu (no sleep), perform ResetInstallID while
// holding installIDMu, and assert BuildPreview preserves the freshly reset ID.
func TestBuildPreviewPreservesFreshlyResetInstallID(t *testing.T) {
	dataDir := t.TempDir()
	cfg := Config{Version: "5.1.0", DataDir: dataDir, Enabled: true}

	readerAtLock := make(chan struct{})
	prevHook := beforeInstallIDLockFn
	beforeInstallIDLockFn = func() {
		select {
		case <-readerAtLock:
		default:
			close(readerAtLock)
		}
	}
	t.Cleanup(func() { beforeInstallIDLockFn = prevHook })

	installIDMu.Lock()
	previewIDCh := make(chan string, 1)
	go func() {
		ping, err := BuildPreview(cfg)
		if err != nil {
			previewIDCh <- ""
			return
		}
		previewIDCh <- ping.InstallID
	}()
	<-readerAtLock
	resetID, err := resetInstallIDLocked(dataDir, time.Now().UTC())
	installIDMu.Unlock()
	if err != nil || resetID == "" {
		t.Fatalf("resetInstallIDLocked: id=%q err=%v", resetID, err)
	}

	gotPreviewID := <-previewIDCh
	if gotPreviewID != resetID {
		t.Fatalf("waiting BuildPreview rotated reset ID: got %q, want preserved %q", gotPreviewID, resetID)
	}
	if onDisk := getOrCreateInstallID(dataDir); onDisk != resetID {
		t.Fatalf("install ID on disk changed after BuildPreview: got %q, want %q", onDisk, resetID)
	}
}

// High #2 regression: mock mode enabled right before http.DefaultClient.Do
// must suppress dispatch even when the process started at generation 0 (or any
// even live generation).
func TestSendGuardedBlocksMockEnableImmediatelyBeforeTransportEvenAtGenZero(t *testing.T) {
	useCompactMockConfigForTest(t)

	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	prevEndpoint := pingEndpoint
	pingEndpoint = srv.URL
	t.Cleanup(func() { pingEndpoint = prevEndpoint })

	entered := make(chan struct{})
	release := make(chan struct{})
	prevHook := beforeHTTPDispatchFn
	beforeHTTPDispatchFn = func() {
		close(entered)
		<-release
	}
	t.Cleanup(func() { beforeHTTPDispatchFn = prevHook })

	// Explicitly pass expectedMockGen=0 with checkMockGen=true to prove gen 0
	// is enforced rather than treated as "skip guard".
	done := make(chan error, 1)
	go func() {
		done <- sendGuarded(context.Background(), Ping{SchemaVersion: TelemetrySchemaVersion, InstallID: "test-id"}, nil, false, 0, true, 0, nil)
	}()

	<-entered
	_ = mock.SetEnabled(true)
	close(release)

	if err := <-done; err != nil {
		t.Fatalf("sendGuarded returned error: %v", err)
	}
	if requests.Load() != 0 {
		t.Fatalf("expected 0 HTTP requests when mock enabled before transport at gen 0, got %d", requests.Load())
	}
}

// Medium #2 regression: a discarded mock-transitioning ping and a mock-mode
// preview must NOT persist fixture-derived lifecycle milestones that pollute
// the next live ping.
func TestDiscardedMockPingAndPreviewDoNotPolluteNextLivePingLifecycle(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	mock.SetEnabled(false)
	t.Cleanup(func() { mock.SetEnabled(prevMock) })

	var gotPings []Ping
	var pingMu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p Ping
		if err := json.NewDecoder(r.Body).Decode(&p); err == nil {
			pingMu.Lock()
			gotPings = append(gotPings, p)
			pingMu.Unlock()
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	prevEndpoint := pingEndpoint
	pingEndpoint = srv.URL
	t.Cleanup(func() { pingEndpoint = prevEndpoint })

	dataDir := t.TempDir()

	// 1. Preview with fixture resources must not persist lifecycle milestones.
	previewCfg := Config{
		Version: "5.1.0",
		DataDir: dataDir,
		Enabled: true,
		GetSnapshot: func() Snapshot {
			return Snapshot{PVENodes: 10, VMs: 25}
		},
	}
	if _, err := BuildPreview(previewCfg); err != nil {
		t.Fatalf("BuildPreview: %v", err)
	}

	// 2. Discarded sendEvent spanning a mock transition with fixture resources must not persist.
	discardedCfg := Config{
		Version: "5.1.0",
		DataDir: dataDir,
		Enabled: true,
		GetSnapshot: func() Snapshot {
			return Snapshot{
				SuppressForMockOrTransition: true,
				PVENodes:                    10,
				VMs:                         25,
			}
		},
	}
	sendEvent(context.Background(), discardedCfg, "heartbeat")

	// 3. Real live ping with 0 monitored resources must still report started / not_observed.
	liveCfg := Config{
		Version:     "5.1.0",
		DataDir:     dataDir,
		Enabled:     true,
		GetSnapshot: func() Snapshot { return Snapshot{} },
	}
	sendEvent(context.Background(), liveCfg, "heartbeat")

	pingMu.Lock()
	defer pingMu.Unlock()
	if len(gotPings) != 1 {
		t.Fatalf("expected exactly 1 live ping, got %d", len(gotPings))
	}
	if gotPings[0].ActivationStage != "started" || gotPings[0].TimeToFirstMonitoredResourceBucket != "not_observed" {
		t.Fatalf("discarded/preview mock snapshots polluted live lifecycle: stage=%q ttf=%q",
			gotPings[0].ActivationStage, gotPings[0].TimeToFirstMonitoredResourceBucket)
	}
}

// Medium #4 regression: a blocked GetSnapshot in SendServiceHealthEvent must
// honor ctx deadline/cancellation promptly and send 0 HTTP requests even if it
// later unblocks.
func TestSendServiceHealthEventRespectsDeadlineWhenSnapshotBlocks(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	mock.SetEnabled(false)
	t.Cleanup(func() { mock.SetEnabled(prevMock) })

	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	prevEndpoint := pingEndpoint
	pingEndpoint = srv.URL
	t.Cleanup(func() { pingEndpoint = prevEndpoint })

	release := make(chan struct{})
	defer close(release)
	cfg := Config{
		Version: "5.1.0",
		DataDir: t.TempDir(),
		Enabled: true,
		GetSnapshot: func() Snapshot {
			<-release
			return Snapshot{PVENodes: 1}
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := SendServiceHealthEvent(ctx, cfg, "startup", ServiceHealthObservation{
		Observed:        true,
		FailureCategory: ServiceHealthFailureStartup,
	})
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected deadline error from blocked snapshot")
	}
	if elapsed > time.Second {
		t.Fatalf("SendServiceHealthEvent did not honor deadline: took %v", elapsed)
	}
	if requests.Load() != 0 {
		t.Fatalf("expected 0 HTTP requests on timed-out snapshot, got %d", requests.Load())
	}
}

// High #4 regression: a persisted off->on consent cycle during snapshot build
// leaves the boolean resolver true before and after, yet both sendEvent and
// SendServiceHealthEvent must suppress dispatch because TelemetryConsentGeneration changed.
func TestSendEventAndSendServiceHealthEventSuppressOffOnConsentCycleDuringBuild(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	mock.SetEnabled(false)
	t.Cleanup(func() { mock.SetEnabled(prevMock) })

	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	prevEndpoint := pingEndpoint
	pingEndpoint = srv.URL
	t.Cleanup(func() { pingEndpoint = prevEndpoint })

	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	tr, fa := true, false
	if err := p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &tr}); err != nil {
		t.Fatalf("seed enabled: %v", err)
	}

	cycleConsent := func() Snapshot {
		_ = p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &fa})
		_ = p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &tr})
		return Snapshot{PVENodes: 2}
	}
	liveConsent := func() bool {
		s, err := p.LoadSystemSettingsQuiet()
		return err == nil && s != nil && s.TelemetryEnabled != nil && *s.TelemetryEnabled
	}

	cfg := Config{
		Version:     "6.0.0-beta.1",
		DataDir:     dir,
		Enabled:     true,
		IsEnabled:   liveConsent,
		GetSnapshot: cycleConsent,
	}

	sendEvent(context.Background(), cfg, "heartbeat")
	if err := SendServiceHealthEvent(context.Background(), cfg, "startup", ServiceHealthObservation{
		Observed:        true,
		FailureCategory: ServiceHealthFailureStartup,
	}); err != nil {
		t.Fatalf("SendServiceHealthEvent returned unexpected error: %v", err)
	}
	if requests.Load() != 0 {
		t.Fatalf("off->on consent cycle during build still dispatched %d pings, want 0", requests.Load())
	}
}

// High #3 regression: Stop() must return promptly even when the periodic worker
// is blocked inside GetSnapshot() or IsEnabled().
func TestStopReturnsPromptlyWhenPeriodicSnapshotOrConsentBlocks(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	mock.SetEnabled(false)
	t.Cleanup(func() { mock.SetEnabled(prevMock) })

	t.Run("blocked_snapshot", func(t *testing.T) {
		entered := make(chan struct{})
		release := make(chan struct{})
		defer close(release)

		startWithDelay(context.Background(), Config{
			Version: "6.0.0-beta.1",
			DataDir: t.TempDir(),
			Enabled: true,
			GetSnapshot: func() Snapshot {
				select {
				case <-entered:
				default:
					close(entered)
				}
				<-release
				return Snapshot{}
			},
		}, time.Millisecond)
		<-entered
		start := time.Now()
		Stop()
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("Stop() hung waiting on blocked periodic GetSnapshot: took %v", elapsed)
		}
	})

	t.Run("blocked_consent", func(t *testing.T) {
		entered := make(chan struct{})
		release := make(chan struct{})
		defer close(release)
		var calls atomic.Int32

		startWithDelay(context.Background(), Config{
			Version: "6.0.0-beta.1",
			DataDir: t.TempDir(),
			Enabled: true,
			IsEnabled: func() bool {
				if calls.Add(1) == 1 {
					return true // initial Start() gate
				}
				select {
				case <-entered:
				default:
					close(entered)
				}
				<-release
				return true
			},
		}, time.Millisecond)
		<-entered
		start := time.Now()
		Stop()
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("Stop() hung waiting on blocked periodic IsEnabled: took %v", elapsed)
		}
	})
}

// High #2 regression: milestone persistence runs only after transport succeeds
// (never between final admission and http.DefaultClient.Do), so neither a mock
// transition during persistence nor a failed/cancelled transport can leak a
// ping or write milestones for a discarded request.
func TestSendGuardedNoMilestoneIOBetweenAdmissionAndTransport(t *testing.T) {
	useCompactMockConfigForTest(t)

	t.Run("failed_transport_does_not_persist_milestones", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer srv.Close()
		prevEndpoint := pingEndpoint
		pingEndpoint = srv.URL
		t.Cleanup(func() { pingEndpoint = prevEndpoint })

		dir := t.TempDir()
		err := SendServiceHealthEvent(context.Background(), Config{
			Version: "6.0.0-beta.1",
			DataDir: dir,
			Enabled: true,
		}, "startup", ServiceHealthObservation{Observed: true, FailureCategory: ServiceHealthFailureStartup})
		if err == nil {
			t.Fatal("expected HTTP 500 error")
		}
		if _, statErr := os.Stat(filepath.Join(dir, lifecycleStateFile)); !os.IsNotExist(statErr) {
			t.Fatalf("lifecycle file persisted on failed transport: err=%v", statErr)
		}
		if _, statErr := os.Stat(filepath.Join(dir, serviceHealthStateFile)); !os.IsNotExist(statErr) {
			t.Fatalf("service health file persisted on failed transport: err=%v", statErr)
		}
	})

	t.Run("mock_transition_while_milestone_commit_paused_does_not_write_milestones", func(t *testing.T) {
		var requests atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()
		prevEndpoint := pingEndpoint
		pingEndpoint = srv.URL
		t.Cleanup(func() { pingEndpoint = prevEndpoint })

		entered := make(chan struct{})
		release := make(chan struct{})
		prevCommitHook := beforeMilestoneCommitFn
		beforeMilestoneCommitFn = func() {
			close(entered)
			<-release
		}
		t.Cleanup(func() { beforeMilestoneCommitFn = prevCommitHook })

		dir := t.TempDir()
		done := make(chan error, 1)
		go func() {
			done <- SendServiceHealthEvent(context.Background(), Config{
				Version: "6.0.0-beta.1",
				DataDir: dir,
				Enabled: true,
			}, "startup", ServiceHealthObservation{Observed: true, FailureCategory: ServiceHealthFailureStartup})
		}()

		<-entered
		// Transport already ran under valid admission; turning mock mode on now
		// while persistence is paused suppresses late milestone persistence.
		mock.SetEnabled(true)
		close(release)

		if err := <-done; err != nil {
			t.Fatalf("SendServiceHealthEvent error: %v", err)
		}
		if requests.Load() != 1 {
			t.Fatalf("expected 1 admitted HTTP request before commit pause, got %d", requests.Load())
		}
		if _, statErr := os.Stat(filepath.Join(dir, lifecycleStateFile)); !os.IsNotExist(statErr) {
			t.Fatalf("lifecycle file persisted after mock transition during commit pause: err=%v", statErr)
		}
		if _, statErr := os.Stat(filepath.Join(dir, serviceHealthStateFile)); !os.IsNotExist(statErr) {
			t.Fatalf("service health file persisted after mock transition during commit pause: err=%v", statErr)
		}
		mock.SetEnabled(false)
	})
}

// Medium #6 regression: overlapping deferred milestone commits must merge
// monotonically rather than letting a slower earlier send erase
// FirstMonitoredResourceAt, lower HighestObservedActivation, or overwrite a
// newer service-health observation.
func TestDeferredMilestoneCommitsMergeMonotonicallyAcrossOverlappingSends(t *testing.T) {
	dir := t.TempDir()
	t1 := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 11, 20, 10, 5, 0, 0, time.UTC)

	// Earlier send A: no monitored resources ("started"), unhealthy startup failure.
	pingA := Ping{Version: "6.0.0"}
	commitLifeA := applyLifecycleWithPersist(&pingA, dir, t1, false)
	commitHealthA := applyServiceHealthWithPersist(&pingA, dir, func() ServiceHealthObservation {
		return ServiceHealthObservation{Observed: true, Healthy: false, FailureCategory: ServiceHealthFailureStartup}
	}, false)

	// Later send B: active monitored resources + alerts ("outcome_observed"), healthy.
	pingB := Ping{Version: "6.0.0", PVENodes: 3, ActiveAlerts: 1}
	commitLifeB := applyLifecycleWithPersist(&pingB, dir, t2, false)
	commitHealthB := applyServiceHealthWithPersist(&pingB, dir, func() ServiceHealthObservation {
		return ServiceHealthObservation{Observed: true, Healthy: true}
	}, false)

	// Send B commits first, then slower earlier send A commits second.
	commitLifeB()
	commitHealthB()
	commitLifeA()
	commitHealthA()

	life := readLifecycleRecord(dir)
	if !life.FirstObservedAt.Equal(t1) {
		t.Fatalf("FirstObservedAt = %v, want earliest %v", life.FirstObservedAt, t1)
	}
	if life.HighestObservedActivation != "outcome_observed" {
		t.Fatalf("HighestObservedActivation = %q, want outcome_observed", life.HighestObservedActivation)
	}
	if life.FirstMonitoredResourceAt == nil || !life.FirstMonitoredResourceAt.Equal(t2) {
		t.Fatalf("FirstMonitoredResourceAt = %v, want %v (must not be erased by slower send A)", life.FirstMonitoredResourceAt, t2)
	}

	health := readServiceHealthRecord(dir)
	if !health.CurrentObserved || !health.CurrentHealthy || health.CurrentFailureCategory != "" {
		t.Fatalf("slower send A overwrote newer healthy observation: %+v", health)
	}
}

// High #2 regression: if storage stalls during post-2xx milestone persistence,
// SendServiceHealthEvent must return promptly when ctx expires instead of
// hanging shutdown or Toggle(false).
func TestSendServiceHealthEventRespectsDeadlineWhenMilestoneCommitStalls(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	mock.SetEnabled(false)
	t.Cleanup(func() { mock.SetEnabled(prevMock) })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	prevEndpoint := pingEndpoint
	pingEndpoint = srv.URL
	t.Cleanup(func() { pingEndpoint = prevEndpoint })

	commitEntered := make(chan struct{})
	commitRelease := make(chan struct{})
	defer close(commitRelease)
	prevHook := beforeMilestoneCommitFn
	beforeMilestoneCommitFn = func() {
		close(commitEntered)
		<-commitRelease
	}
	t.Cleanup(func() { beforeMilestoneCommitFn = prevHook })

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	start := time.Now()
	err := SendServiceHealthEvent(ctx, Config{
		Version: "6.0.0-beta.1",
		DataDir: t.TempDir(),
		Enabled: true,
	}, "startup", ServiceHealthObservation{Observed: true, FailureCategory: ServiceHealthFailureRuntime})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("expected HTTP 2xx to return nil on post-dispatch commit timeout, got %v", err)
	}
	if elapsed > time.Second {
		t.Fatalf("SendServiceHealthEvent hung past deadline on stalled milestone commit: took %v", elapsed)
	}
}

// Medium #3 regression: StopRunner(oldToken) must not stop a newer runner.
func TestStopRunnerOnlyStopsMatchingToken(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	mock.SetEnabled(false)
	t.Cleanup(func() { mock.SetEnabled(prevMock) })
	t.Cleanup(Stop)

	cfg := Config{
		Version: "6.0.0-beta.1",
		DataDir: t.TempDir(),
		Enabled: true,
	}
	tok1 := StartWithDelayForTest(context.Background(), cfg, time.Hour)
	if tok1 == 0 {
		t.Fatal("expected non-zero token for runner 1")
	}
	tok2 := StartWithDelayForTest(context.Background(), cfg, time.Hour)
	if tok2 == 0 || tok2 == tok1 {
		t.Fatalf("expected distinct non-zero token for runner 2, got %d (tok1=%d)", tok2, tok1)
	}

	// Delayed stop for tok1 must leave tok2 running.
	StopRunner(tok1)
	if !IsRunning() {
		t.Fatal("StopRunner(tok1) stopped replacement runner tok2")
	}
	StopRunner(tok2)
	if IsRunning() {
		t.Fatal("StopRunner(tok2) did not stop active runner tok2")
	}
}

// High #8 regression: opt-out drains background .install_id creation and
// milestone commit writers via AcquireTelemetryDiskWriteBarrier so neither can
// write bytes after opt-out completes.
func TestOptOutDrainsInstallIDAndMilestoneWriters(t *testing.T) {
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	tr := true
	if err := p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &tr}); err != nil {
		t.Fatalf("save opt-in: %v", err)
	}
	genBefore := config.TelemetryConsentGeneration()

	// 1. Pause inside beforeInstallIDLockFn while opt-out completes; verify zero .install_id written.
	entered := make(chan struct{})
	release := make(chan struct{})
	beforeInstallIDLockFn = func() {
		close(entered)
		<-release
	}
	defer func() { beforeInstallIDLockFn = nil }()

	done := make(chan string, 1)
	go func() {
		done <- getOrCreateInstallIDWithConsent(context.Background(), dir, func() bool { return false }, true, genBefore)
	}()
	<-entered
	fl := false
	if err := p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &fl}); err != nil {
		t.Fatalf("save opt-out: %v", err)
	}
	close(release)
	if id := <-done; id != "" {
		t.Fatalf("expected post-opt-out install ID creation to abort, got %q", id)
	}
	if _, err := os.Stat(filepath.Join(dir, installIDFile)); !os.IsNotExist(err) {
		t.Fatalf("post-opt-out install ID writer created %s (stat err=%v)", installIDFile, err)
	}

	// 2. Verify DrainTelemetryDiskWriteBarrier blocks opt-out while a milestone
	//    commit holds the barrier, ensuring zero post-opt-out disk writes.
	if err := p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &tr}); err != nil {
		t.Fatalf("re-opt-in: %v", err)
	}
	releaseBarrier := config.AcquireTelemetryDiskWriteBarrier(dir)
	optOutDone := make(chan error, 1)
	go func() {
		optOutDone <- p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &fl})
	}()
	select {
	case err := <-optOutDone:
		t.Fatalf("opt-out returned before telemetry write barrier drained (err=%v)", err)
	case <-time.After(40 * time.Millisecond):
	}
	releaseBarrier()
	if err := <-optOutDone; err != nil {
		t.Fatalf("opt-out after barrier release: %v", err)
	}
}

func TestRound36_RootOptOutImportDrainsAdmittedHTTPDispatch(t *testing.T) {
	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	enabled := true
	if err := p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("save enabled settings: %v", err)
	}

	optOutTemplateDir := t.TempDir()
	optOutTemplateP := config.NewConfigPersistence(optOutTemplateDir)
	disabled := false
	if err := optOutTemplateP.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &disabled}); err != nil {
		t.Fatalf("save opt-out template: %v", err)
	}
	optOutBundle, err := optOutTemplateP.ExportConfig("r36-optout-pass")
	if err != nil {
		t.Fatalf("export opt-out bundle: %v", err)
	}

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	prevEndpoint := pingEndpoint
	pingEndpoint = srv.URL
	t.Cleanup(func() { pingEndpoint = prevEndpoint })

	// Part 1: Sender admitted past final consent check (inside telemetrySendMu)
	// blocks root opt-out ImportConfig until the admitted HTTP dispatch completes.
	enteredAdmitted := make(chan struct{})
	releaseAdmitted := make(chan struct{})
	prevAdmittedHook := beforeAdmittedHTTPDoFn
	beforeAdmittedHTTPDoFn = func() {
		close(enteredAdmitted)
		<-releaseAdmitted
	}
	t.Cleanup(func() { beforeAdmittedHTTPDoFn = prevAdmittedHook })

	gen1 := config.TelemetryConsentGeneration()
	sendDone1 := make(chan error, 1)
	go func() {
		sendDone1 <- sendGuardedWithDir(context.Background(), dir, Ping{Event: "heartbeat"}, nil, true, gen1, false, 0, nil)
	}()

	select {
	case <-enteredAdmitted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for admitted sender to enter barrier")
	}

	importDone := make(chan error, 1)
	go func() {
		importDone <- p.ImportConfig(optOutBundle, "r36-optout-pass")
	}()

	// ImportConfig must NOT return while the admitted sender is paused inside the barrier.
	select {
	case err := <-importDone:
		t.Fatalf("ImportConfig returned before admitted HTTP dispatch completed (err=%v)", err)
	case <-time.After(150 * time.Millisecond):
	}

	// Release the admitted sender; both sender and ImportConfig finish cleanly.
	close(releaseAdmitted)
	if err := <-sendDone1; err != nil {
		t.Fatalf("admitted sender failed: %v", err)
	}
	if err := <-importDone; err != nil {
		t.Fatalf("opt-out ImportConfig failed: %v", err)
	}
	beforeAdmittedHTTPDoFn = nil
	hitsAfterImport := hits.Load()

	// Part 2: A sender paused before acquiring the send barrier when opt-out
	// commits must never start an HTTP request once resumed.
	if err := p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("re-enable telemetry: %v", err)
	}
	gen2 := config.TelemetryConsentGeneration()
	enteredPreBarrier := make(chan struct{})
	releasePreBarrier := make(chan struct{})
	prevPreHook := beforeHTTPDispatchFn
	beforeHTTPDispatchFn = func() {
		close(enteredPreBarrier)
		<-releasePreBarrier
	}
	t.Cleanup(func() { beforeHTTPDispatchFn = prevPreHook })

	sendDone2 := make(chan error, 1)
	go func() {
		sendDone2 <- sendGuardedWithDir(context.Background(), dir, Ping{Event: "heartbeat"}, nil, true, gen2, false, 0, nil)
	}()

	select {
	case <-enteredPreBarrier:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for pre-barrier sender")
	}

	if err := p.ImportConfig(optOutBundle, "r36-optout-pass"); err != nil {
		t.Fatalf("second opt-out ImportConfig failed: %v", err)
	}
	close(releasePreBarrier)
	if err := <-sendDone2; err != nil {
		t.Fatalf("aborted sender returned unexpected error: %v", err)
	}
	if got := hits.Load(); got != hitsAfterImport {
		t.Fatalf("sender started HTTP request after opt-out import committed: hits=%d want %d", got, hitsAfterImport)
	}
}

// Medium #2 regression: mock.SetEnabled(true) must drain any already-admitted
// telemetry HTTP dispatch before returning and block any paused sender from
// starting an HTTP request after mock mode becomes active.
func TestRound37_MockEnableDrainsAdmittedDispatchAndBlocksPausedSender(t *testing.T) {
	useCompactMockConfigForTest(t)

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	prevEndpoint := pingEndpoint
	pingEndpoint = srv.URL
	t.Cleanup(func() { pingEndpoint = prevEndpoint })

	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	enabled := true
	if err := p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("SaveSystemSettings: %v", err)
	}

	// Phase 1: An admitted sender paused inside beforeAdmittedHTTPDoFn must be
	// drained by mock.SetEnabled(true) before SetEnabled returns.
	enteredAdmitted := make(chan struct{})
	releaseAdmitted := make(chan struct{})
	prevAdmittedHook := beforeAdmittedHTTPDoFn
	beforeAdmittedHTTPDoFn = func() {
		close(enteredAdmitted)
		<-releaseAdmitted
	}
	t.Cleanup(func() { beforeAdmittedHTTPDoFn = prevAdmittedHook })

	gen1 := config.TelemetryConsentGeneration()
	mockGen1 := mock.ModeGeneration()
	sendDone1 := make(chan error, 1)
	go func() {
		sendDone1 <- sendGuardedWithDir(context.Background(), dir, Ping{Event: "heartbeat"}, nil, true, gen1, true, mockGen1, nil)
	}()

	select {
	case <-enteredAdmitted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for admitted sender")
	}

	enableDone := make(chan error, 1)
	go func() {
		enableDone <- mock.SetEnabled(true)
	}()

	select {
	case err := <-enableDone:
		t.Fatalf("mock.SetEnabled(true) returned before draining already-admitted HTTP dispatch: err=%v", err)
	case <-time.After(120 * time.Millisecond):
	}

	close(releaseAdmitted)
	if err := <-sendDone1; err != nil {
		t.Fatalf("admitted sender returned unexpected error: %v", err)
	}
	if err := <-enableDone; err != nil {
		t.Fatalf("mock.SetEnabled(true) failed: %v", err)
	}
	hitsAfterEnable := hits.Load()
	if hitsAfterEnable != 1 {
		t.Fatalf("expected admitted pre-mock dispatch to complete once, got %d", hitsAfterEnable)
	}

	// Phase 2: Reset mock mode off, pause a second sender before entering the
	// dispatch guard, enable mock mode, and verify zero HTTP requests start.
	if err := mock.SetEnabled(false); err != nil {
		t.Fatalf("mock.SetEnabled(false): %v", err)
	}
	beforeAdmittedHTTPDoFn = nil

	enteredPre := make(chan struct{})
	releasePre := make(chan struct{})
	prevPreHook := beforeHTTPDispatchFn
	beforeHTTPDispatchFn = func() {
		close(enteredPre)
		<-releasePre
	}
	t.Cleanup(func() { beforeHTTPDispatchFn = prevPreHook })

	gen2 := config.TelemetryConsentGeneration()
	mockGen2 := mock.ModeGeneration()
	sendDone2 := make(chan error, 1)
	go func() {
		sendDone2 <- sendGuardedWithDir(context.Background(), dir, Ping{Event: "heartbeat"}, nil, true, gen2, true, mockGen2, nil)
	}()

	select {
	case <-enteredPre:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for pre-barrier sender")
	}

	if err := mock.SetEnabled(true); err != nil {
		t.Fatalf("second mock.SetEnabled(true): %v", err)
	}
	close(releasePre)
	if err := <-sendDone2; err != nil {
		t.Fatalf("suppressed sender returned unexpected error: %v", err)
	}
	if got := hits.Load(); got != hitsAfterEnable {
		t.Fatalf("sender started HTTP request after mock.SetEnabled(true): hits=%d want %d", got, hitsAfterEnable)
	}
}

type r38SyncFailFS struct {
	config.FileSystem
	failSync atomic.Bool
}

func (f *r38SyncFailFS) SyncDir(dir string) error {
	if f.failSync.Load() {
		return os.ErrPermission
	}
	return nil
}

type r38BaseFS struct{}

func (r38BaseFS) ReadFile(name string) ([]byte, error) { return os.ReadFile(name) }
func (r38BaseFS) WriteFile(name string, data []byte, perm os.FileMode) error {
	return os.WriteFile(name, data, perm)
}
func (r38BaseFS) CreateTemp(dir, pattern string) (config.TemporaryFile, error) {
	return os.CreateTemp(dir, pattern)
}
func (r38BaseFS) MkdirAll(path string, perm os.FileMode) error { return os.MkdirAll(path, perm) }
func (r38BaseFS) Remove(name string) error                     { return os.Remove(name) }
func (r38BaseFS) Rename(oldpath, newpath string) error         { return os.Rename(oldpath, newpath) }
func (r38BaseFS) Stat(name string) (os.FileInfo, error)        { return os.Stat(name) }
func (r38BaseFS) Lstat(name string) (os.FileInfo, error)       { return os.Lstat(name) }

// High #5 regression: a published Settings opt-out whose trailing directory
// fsync fails (DurablePublishSyncError) must STILL advance consent generation
// and drain/block already-admitted or pre-barrier senders.
func TestRound38_PublishedOptOutWithDirSyncFailureStillInvalidatesSenders(t *testing.T) {
	prevMock := mock.IsMockEnabled()
	mock.SetEnabled(false)
	t.Cleanup(func() { mock.SetEnabled(prevMock) })

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)

	prevEndpoint := pingEndpoint
	pingEndpoint = srv.URL
	t.Cleanup(func() { pingEndpoint = prevEndpoint })

	dir := t.TempDir()
	p := config.NewConfigPersistence(dir)
	syncFS := &r38SyncFailFS{FileSystem: r38BaseFS{}}
	p.SetFileSystem(syncFS)

	enabled := true
	if err := p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &enabled}); err != nil {
		t.Fatalf("save enabled: %v", err)
	}

	enteredPre := make(chan struct{})
	releasePre := make(chan struct{})
	prevPreHook := beforeHTTPDispatchFn
	beforeHTTPDispatchFn = func() {
		close(enteredPre)
		<-releasePre
	}
	t.Cleanup(func() { beforeHTTPDispatchFn = prevPreHook })

	genBefore := config.TelemetryConsentGeneration()
	sendDone := make(chan error, 1)
	go func() {
		sendDone <- sendGuardedWithDir(context.Background(), dir, Ping{Event: "heartbeat"}, nil, true, genBefore, false, 0, nil)
	}()

	select {
	case <-enteredPre:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for pre-barrier sender")
	}

	// Trigger post-rename dir fsync failure during Settings opt-out save.
	syncFS.failSync.Store(true)
	disabled := false
	saveErr := p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &disabled})
	if saveErr == nil || !config.IsDurablePublishSyncError(saveErr) {
		t.Fatalf("expected DurablePublishSyncError on opt-out save, got %v", saveErr)
	}

	close(releasePre)
	if err := <-sendDone; err != nil {
		t.Fatalf("sender returned unexpected error: %v", err)
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("sender dispatched ping despite published opt-out with dir sync error: hits=%d", got)
	}
}
