package server

import (
	"context"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/api"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rcourtman/pulse-go-rewrite/internal/telemetry"
	"github.com/rs/zerolog/log"
)

// telemetryChoicePollInterval is how often a server that is not set up yet
// checks whether setup has finished.
const telemetryChoicePollInterval = 15 * time.Second

type failureCaptureState int

const (
	failureCaptureNone failureCaptureState = iota
	failureCaptureReady
	failureCaptureSuppressed
)

type capturedFailureState struct {
	snapshot   telemetry.Snapshot
	consentGen uint64
}

// telemetryRuntimeController serializes access to the active telemetry.Config
// and lifecycle transitions across the periodic sender, failure health
// reporter, live settings toggle, monitor reload reconciliation, preview
// endpoint, and install-ID reset. All disk I/O (consent reads, install-ID
// rotation, snapshot preview, and runner startup) executes outside controller
// mutexes and is fenced by stopGen + runnerCtx/failureCtx cancellation so a
// stalled filesystem never blocks Toggle(false) or shutdown.
// ToggleOutcome reports the distinct preference, staleness, and runner-start
// outcome of a live telemetry consent toggle.
type ToggleOutcome struct {
	PreferenceEnabled bool
	RunnerStarted     bool
	Stale             bool
}

type telemetryRuntimeController struct {
	mu                  sync.Mutex
	cfg                 telemetry.Config
	consent             func() bool
	consentStatus       func() (enabled bool, transientFence bool)
	consentGenFn        func() uint64
	lastConsentGen      uint64
	running             bool
	stopGen             uint64
	nextStartID         uint64
	activeStartID       uint64
	activeRunnerToken   uint64
	runnerCtx           context.Context
	runnerCancel        context.CancelFunc
	failureMockBlocked  bool
	failureCaptureState failureCaptureState
	capturedFailure     *capturedFailureState
	failureCtx          context.Context
	failureCancel       context.CancelFunc
	failureWG           sync.WaitGroup
	captureSlots        chan struct{}
	startTokenFn        func(context.Context, telemetry.Config) uint64
	stopTokenFn         func(uint64)
	startFn             func(context.Context, telemetry.Config) bool // optional test hook
	stopFn              func()                                       // optional test hook
	sendFn              func(context.Context, telemetry.Config, string, telemetry.ServiceHealthObservation) error
	previewFn           func(telemetry.Config) (telemetry.Ping, error)
	resetIDFn           func(string) (string, error)
}

func resolveControllerConsentWithContext(ctx context.Context, consent func() bool, fallback bool) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if consent == nil {
		return fallback, nil
	}
	ch := make(chan bool, 1)
	go func() {
		ch <- consent()
	}()
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case enabled := <-ch:
		return enabled, nil
	}
}

func newTelemetryRuntimeController(initial telemetry.Config, consent func() bool) *telemetryRuntimeController {
	// Use the already-loaded initial.Enabled without synchronous disk I/O so
	// stalled system.json storage never blocks server startup; live consent is
	// re-evaluated off the serving path before any send or runner start.
	initial.IsEnabled = consent
	fCtx, fCancel := context.WithCancel(context.Background())
	rCtx, rCancel := context.WithCancel(context.Background())
	return &telemetryRuntimeController{
		cfg:           initial,
		consent:       consent,
		consentGenFn:  config.TelemetryConsentGeneration,
		runnerCtx:     rCtx,
		runnerCancel:  rCancel,
		failureCtx:    fCtx,
		failureCancel: fCancel,
		captureSlots:  make(chan struct{}, 1),
		startTokenFn:  telemetry.StartWithToken,
		stopTokenFn:   telemetry.StopRunner,
		sendFn:        telemetry.SendServiceHealthEvent,
		previewFn:     telemetry.BuildPreview,
		resetIDFn:     telemetry.ResetInstallID,
	}
}

func (c *telemetryRuntimeController) Configure(cfg telemetry.Config, consent func() bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg = cfg
	if consent != nil {
		c.consent = consent
	}
	c.cfg.IsEnabled = c.consent
}

func (c *telemetryRuntimeController) SetConsentStatusResolver(fn func() (enabled bool, transientFence bool)) {
	c.mu.Lock()
	c.consentStatus = fn
	c.mu.Unlock()
}

// NoteMockModeObserved records that mock mode was active when a failure
// occurred or before shutdown disabled mock mode, so the deferred failure
// reporter never transmits a synthetic fixture installation after teardown.
func (c *telemetryRuntimeController) NoteMockModeObserved() {
	if mock.IsMockEnabled() || mock.ModeGeneration()&1 != 0 {
		c.markFailureMockBlocked()
	}
}

func (c *telemetryRuntimeController) markFailureMockBlocked() {
	c.mu.Lock()
	c.failureMockBlocked = true
	c.capturedFailure = nil
	c.failureCaptureState = failureCaptureSuppressed
	c.mu.Unlock()
}

// CaptureFailureSnapshot collects a bounded snapshot while subsystems and
// tenant monitors are still running so a runtime failure ping does not report
// zero monitored resources or zero RBAC adoption. Context-aware collectors
// receive ctx directly so timeout stops further collection work; on timeout,
// mock mode, or consent failure, the controller records explicit suppression so
// deferred SendFailureEvent never falls back to stopped tenants.
func (c *telemetryRuntimeController) CaptureFailureSnapshot(ctx context.Context) {
	mockGenBefore := mock.ModeGeneration()
	consentGenBefore := config.TelemetryConsentGeneration()
	if mock.IsMockEnabled() || mockGenBefore&1 != 0 {
		c.markFailureMockBlocked()
		return
	}

	c.mu.Lock()
	if c.failureMockBlocked {
		c.capturedFailure = nil
		c.failureCaptureState = failureCaptureSuppressed
		c.mu.Unlock()
		return
	}
	snapCtxFn := c.cfg.GetSnapshotContext
	snapFn := c.cfg.GetSnapshot
	consentFn := c.consent
	staticEnabled := c.cfg.Enabled
	slots := c.captureSlots
	c.mu.Unlock()
	if snapCtxFn == nil && snapFn == nil {
		return
	}

	enabled, err := resolveControllerConsentWithContext(ctx, consentFn, staticEnabled)
	if err != nil || !enabled || config.TelemetryConsentGeneration() != consentGenBefore {
		c.mu.Lock()
		c.capturedFailure = nil
		c.failureCaptureState = failureCaptureSuppressed
		c.mu.Unlock()
		return
	}

	if slots != nil {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			c.mu.Lock()
			c.capturedFailure = nil
			c.failureCaptureState = failureCaptureSuppressed
			c.mu.Unlock()
			return
		}
	}

	snapCh := make(chan telemetry.Snapshot, 1)
	go func() {
		if slots != nil {
			defer func() { <-slots }()
		}
		if snapCtxFn != nil {
			snapCh <- snapCtxFn(ctx)
			return
		}
		snapCh <- snapFn()
	}()

	var snap telemetry.Snapshot
	select {
	case <-ctx.Done():
		c.mu.Lock()
		c.capturedFailure = nil
		c.failureCaptureState = failureCaptureSuppressed
		c.mu.Unlock()
		return
	case snap = <-snapCh:
	}

	mockGenAfter := mock.ModeGeneration()
	consentGenAfter := config.TelemetryConsentGeneration()
	if snap.SuppressForMockOrTransition || mock.IsMockEnabled() || mockGenAfter&1 != 0 || mockGenBefore != mockGenAfter {
		c.markFailureMockBlocked()
		return
	}
	if consentGenAfter != consentGenBefore {
		c.mu.Lock()
		c.capturedFailure = nil
		c.failureCaptureState = failureCaptureSuppressed
		c.mu.Unlock()
		return
	}
	enabledAfter, err := resolveControllerConsentWithContext(ctx, consentFn, staticEnabled)
	if err != nil || !enabledAfter || config.TelemetryConsentGeneration() != consentGenBefore {
		c.mu.Lock()
		c.capturedFailure = nil
		c.failureCaptureState = failureCaptureSuppressed
		c.mu.Unlock()
		return
	}

	c.mu.Lock()
	if c.failureMockBlocked || config.TelemetryConsentGeneration() != consentGenBefore {
		c.capturedFailure = nil
		c.failureCaptureState = failureCaptureSuppressed
	} else {
		c.capturedFailure = &capturedFailureState{
			snapshot:   snap,
			consentGen: consentGenBefore,
		}
		c.failureCaptureState = failureCaptureReady
	}
	c.mu.Unlock()
}

func (c *telemetryRuntimeController) invalidateCapturedFailureLocked() {
	c.capturedFailure = nil
	if c.failureCaptureState == failureCaptureReady {
		c.failureCaptureState = failureCaptureSuppressed
	}
}

func (c *telemetryRuntimeController) cancelAndJoinFailureSendsLocked() {
	if c.failureCancel != nil {
		c.failureCancel()
	}
	c.mu.Unlock()
	c.failureWG.Wait()
	c.mu.Lock()
}

func (c *telemetryRuntimeController) resetContextsLocked(parent context.Context) context.Context {
	if c.failureCancel != nil {
		c.failureCancel()
	}
	c.failureCtx, c.failureCancel = context.WithCancel(context.Background())
	if c.runnerCancel != nil {
		c.runnerCancel()
	}
	if parent == nil {
		parent = context.Background()
	}
	c.runnerCtx, c.runnerCancel = context.WithCancel(parent)
	return c.runnerCtx
}

func (c *telemetryRuntimeController) resolveConfigWithoutLock() telemetry.Config {
	c.mu.Lock()
	cfg := c.cfg
	consentFn := c.consent
	c.mu.Unlock()
	if consentFn != nil {
		cfg.Enabled = consentFn()
		cfg.IsEnabled = consentFn
	}
	return cfg
}

func (c *telemetryRuntimeController) invokeStopLocked(token uint64, stopGenAtCall uint64, stopTokenFn func(uint64), stopFn func()) {
	// Called AFTER unlocking c.mu. Generation-scoped stopTokenFn only stops
	// the exact runner token (never a newer replacement); custom test stopFn
	// only fires when no newer start has superseded stopGenAtCall.
	if stopFn != nil {
		c.mu.Lock()
		stillStopped := c.stopGen == stopGenAtCall && c.activeStartID == 0
		c.mu.Unlock()
		if stillStopped {
			stopFn()
		}
		return
	}
	if stopTokenFn != nil && token != 0 {
		stopTokenFn(token)
	}
}

func (c *telemetryRuntimeController) currentConsentGen() uint64 {
	if c.consentGenFn != nil {
		return c.consentGenFn()
	}
	return config.TelemetryConsentGeneration()
}

func (c *telemetryRuntimeController) isConsentGenStaleLocked(consentGen uint64, enforceExact bool) bool {
	if consentGen < c.lastConsentGen {
		return true
	}
	if enforceExact && c.currentConsentGen() != consentGen {
		return true
	}
	return false
}

func (c *telemetryRuntimeController) startRunnerIfUnchanged(parent context.Context, cfg telemetry.Config, expectedStopGen uint64, consentGen uint64, enforceConsentGen bool) (started bool, stale bool) {
	c.mu.Lock()
	if c.stopGen != expectedStopGen || (enforceConsentGen && c.isConsentGenStaleLocked(consentGen, true)) {
		c.mu.Unlock()
		return false, true
	}
	if consentGen > c.lastConsentGen {
		c.lastConsentGen = consentGen
	}
	c.nextStartID++
	startID := c.nextStartID
	c.activeStartID = startID
	// Canceling the prior runnerCtx stops the previous runner; clear running
	// and activeRunnerToken until this launch confirms a live replacement.
	prevToken := c.activeRunnerToken
	c.activeRunnerToken = 0
	c.running = false
	runnerCtx := c.resetContextsLocked(parent)
	startTokenFn := c.startTokenFn
	stopTokenFn := c.stopTokenFn
	startFn := c.startFn
	stopFn := c.stopFn
	c.mu.Unlock()

	if prevToken != 0 && stopTokenFn != nil {
		stopTokenFn(prevToken)
	}

	var token uint64
	if startFn != nil {
		started = startFn(runnerCtx, cfg)
	} else if startTokenFn != nil {
		token = startTokenFn(runnerCtx, cfg)
		started = token != 0
	}

	c.mu.Lock()
	if c.activeStartID == startID && c.stopGen == expectedStopGen && (!enforceConsentGen || !c.isConsentGenStaleLocked(consentGen, true)) {
		c.running = started
		c.activeRunnerToken = token
		if !started {
			c.activeStartID = 0
		}
		c.mu.Unlock()
		return started, false
	}
	// Superseded by a stop, newer replacement start, or consent generation
	// advance. If this start still owns activeStartID, clear it and running so
	// Reconcile can recover cleanly; never clear a newer replacement start.
	if c.activeStartID == startID {
		c.activeStartID = 0
		c.running = false
		c.activeRunnerToken = 0
	}
	curStopGen := c.stopGen
	shouldStopCustom := started && c.activeStartID == 0 && stopFn != nil
	c.mu.Unlock()
	if token != 0 && stopTokenFn != nil {
		stopTokenFn(token)
	} else if shouldStopCustom {
		c.invokeStopLocked(0, curStopGen, nil, stopFn)
	}
	return false, true
}

func (c *telemetryRuntimeController) resolveConfigWithImportFenceRetry(ctx context.Context) (observedConsentGen uint64, resolved telemetry.Config, stillFenced bool) {
	c.mu.Lock()
	statusFn := c.consentStatus
	c.mu.Unlock()
	if statusFn == nil {
		return c.currentConsentGen(), c.resolveConfigWithoutLock(), false
	}
	var (
		enabled        bool
		transientFence bool
	)
	for attempt := 0; attempt < 20; attempt++ {
		observedConsentGen = c.currentConsentGen()
		enabled, transientFence = statusFn()
		if !transientFence {
			break
		}
		select {
		case <-ctx.Done():
			return observedConsentGen, telemetry.Config{}, true
		case <-time.After(25 * time.Millisecond):
		}
	}
	if transientFence {
		return observedConsentGen, telemetry.Config{}, true
	}
	c.mu.Lock()
	resolved = c.cfg
	resolved.Enabled = enabled
	resolved.IsEnabled = c.consent
	c.mu.Unlock()
	return observedConsentGen, resolved, false
}

func (c *telemetryRuntimeController) Start(ctx context.Context) {
	c.mu.Lock()
	genBefore := c.stopGen
	c.mu.Unlock()

	observedConsentGen, cfg, stillFenced := c.resolveConfigWithImportFenceRetry(ctx)
	if stillFenced {
		return
	}

	c.mu.Lock()
	if c.stopGen != genBefore || c.isConsentGenStaleLocked(observedConsentGen, true) {
		c.mu.Unlock()
		return
	}
	if observedConsentGen > c.lastConsentGen {
		c.lastConsentGen = observedConsentGen
	}
	c.cfg.Enabled = cfg.Enabled
	cfg = c.cfg
	cfg.IsEnabled = c.consent
	c.mu.Unlock()

	if cfg.Enabled {
		_, _ = c.startRunnerIfUnchanged(ctx, cfg, genBefore, observedConsentGen, true)
	}
}

// ConfigureFor installs the running server's configuration and makes every
// send, failure reports included, depend on someone having had the choice.
func (c *telemetryRuntimeController) ConfigureFor(cfg telemetry.Config, router *api.Router) {
	c.Configure(cfg, func() bool {
		return router.TelemetryChoiceOffered() && router.EffectiveTelemetryEnabled()
	})
	c.SetConsentStatusResolver(func() (bool, bool) {
		if !router.TelemetryChoiceOffered() {
			return false, false
		}
		return router.EffectiveTelemetryEnabledStatus()
	})
}

// StartOnceOffered starts the periodic runner after first-run setup, so the
// startup delay is counted from the moment the choice was offered. Sign-in can
// be configured by setup, single sign-on, an edited .env or an import, so this
// watches the result rather than each route to it.
func (c *telemetryRuntimeController) StartOnceOffered(ctx context.Context, offered func() bool, interval time.Duration) {
	if !offered() {
		log.Info().Msg("Outbound usage telemetry waits until first-run setup is complete")
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for !offered() {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}
	c.Start(ctx)
}

// Stop stops the periodic telemetry runner and cancels any in-flight failure
// reports (used for explicit consent revocation / full teardown).
func (c *telemetryRuntimeController) Stop() {
	c.mu.Lock()
	c.stopGen++
	stopGenNow := c.stopGen
	c.activeStartID = 0
	token := c.activeRunnerToken
	c.activeRunnerToken = 0
	c.running = false
	c.invalidateCapturedFailureLocked()
	if c.runnerCancel != nil {
		c.runnerCancel()
	}
	stopTokenFn := c.stopTokenFn
	stopFn := c.stopFn
	c.cancelAndJoinFailureSendsLocked()
	c.mu.Unlock()
	c.invokeStopLocked(token, stopGenNow, stopTokenFn, stopFn)
}

// StopPeriodicRunner shuts down the periodic heartbeat runner on process exit
// without cancelling a subsequent deferred failure report (which still checks
// live consent and mock eligibility before sending).
func (c *telemetryRuntimeController) StopPeriodicRunner() {
	c.mu.Lock()
	c.stopGen++
	stopGenNow := c.stopGen
	c.activeStartID = 0
	token := c.activeRunnerToken
	c.activeRunnerToken = 0
	c.running = false
	if c.runnerCancel != nil {
		c.runnerCancel()
	}
	stopTokenFn := c.stopTokenFn
	stopFn := c.stopFn
	c.mu.Unlock()
	c.invokeStopLocked(token, stopGenNow, stopTokenFn, stopFn)
}

func (c *telemetryRuntimeController) Toggle(ctx context.Context, enabled bool) bool {
	outcome := c.ToggleAtGeneration(ctx, enabled, c.currentConsentGen())
	return outcome.RunnerStarted
}

// ToggleAtGeneration applies a live telemetry consent toggle only if
// consentGen is still the latest committed consent generation when claiming
// the controller mutex, so an older opt-out that pauses before entering Toggle
// can never cancel a newer opt-in's runner.
func (c *telemetryRuntimeController) ToggleAtGeneration(ctx context.Context, enabled bool, consentGen uint64) ToggleOutcome {
	if !enabled {
		c.mu.Lock()
		if c.isConsentGenStaleLocked(consentGen, true) {
			c.mu.Unlock()
			return ToggleOutcome{Stale: true}
		}
		if consentGen > c.lastConsentGen {
			c.lastConsentGen = consentGen
		}
		c.stopGen++
		stopGenNow := c.stopGen
		c.activeStartID = 0
		token := c.activeRunnerToken
		c.activeRunnerToken = 0
		c.cfg.Enabled = false
		c.running = false
		c.invalidateCapturedFailureLocked()
		if c.runnerCancel != nil {
			c.runnerCancel()
		}
		stopTokenFn := c.stopTokenFn
		stopFn := c.stopFn
		c.cancelAndJoinFailureSendsLocked()
		c.mu.Unlock()
		c.invokeStopLocked(token, stopGenNow, stopTokenFn, stopFn)
		return ToggleOutcome{PreferenceEnabled: false, RunnerStarted: false}
	}

	c.mu.Lock()
	if c.isConsentGenStaleLocked(consentGen, true) {
		c.mu.Unlock()
		return ToggleOutcome{Stale: true}
	}
	genBefore := c.stopGen
	c.mu.Unlock()

	_, resolved, stillFenced := c.resolveConfigWithImportFenceRetry(ctx)
	if stillFenced {
		// Transient root-import fence remained active: do NOT stop an active
		// runner; the import completion/rollback hook will reconcile once the
		// fence clears.
		return ToggleOutcome{PreferenceEnabled: true, RunnerStarted: false}
	}
	c.mu.Lock()
	if c.stopGen != genBefore || c.isConsentGenStaleLocked(consentGen, true) {
		c.mu.Unlock()
		return ToggleOutcome{Stale: true}
	}
	if consentGen > c.lastConsentGen {
		c.lastConsentGen = consentGen
	}
	c.cfg.Enabled = resolved.Enabled
	c.cfg.IsEnabled = c.consent
	cfg := c.cfg
	if cfg.Enabled {
		c.mu.Unlock()
		started, stale := c.startRunnerIfUnchanged(ctx, cfg, genBefore, consentGen, true)
		if stale {
			return ToggleOutcome{Stale: true}
		}
		return ToggleOutcome{PreferenceEnabled: true, RunnerStarted: started}
	}
	c.stopGen++
	stopGenNow := c.stopGen
	c.activeStartID = 0
	token := c.activeRunnerToken
	c.activeRunnerToken = 0
	c.running = false
	c.invalidateCapturedFailureLocked()
	if c.runnerCancel != nil {
		c.runnerCancel()
	}
	stopTokenFn := c.stopTokenFn
	stopFn := c.stopFn
	c.cancelAndJoinFailureSendsLocked()
	c.mu.Unlock()
	c.invokeStopLocked(token, stopGenNow, stopTokenFn, stopFn)
	return ToggleOutcome{PreferenceEnabled: false, RunnerStarted: false}
}

// Reconcile aligns the periodic runner and failure-send lifetime with the
// latest committed consent after a configuration/monitor reload.
func (c *telemetryRuntimeController) Reconcile(ctx context.Context) {
	c.mu.Lock()
	genBefore := c.stopGen
	c.mu.Unlock()

	observedConsentGen, resolved, stillFenced := c.resolveConfigWithImportFenceRetry(ctx)
	if stillFenced {
		return
	}
	c.mu.Lock()
	if c.stopGen != genBefore || c.isConsentGenStaleLocked(observedConsentGen, true) {
		c.mu.Unlock()
		return
	}
	if observedConsentGen > c.lastConsentGen {
		c.lastConsentGen = observedConsentGen
	}
	c.cfg.Enabled = resolved.Enabled
	cfg := c.cfg
	cfg.IsEnabled = c.consent
	if cfg.Enabled && !c.running {
		c.mu.Unlock()
		_, _ = c.startRunnerIfUnchanged(ctx, cfg, genBefore, observedConsentGen, true)
		return
	}
	if !cfg.Enabled && c.running {
		c.stopGen++
		stopGenNow := c.stopGen
		c.activeStartID = 0
		token := c.activeRunnerToken
		c.activeRunnerToken = 0
		c.running = false
		c.invalidateCapturedFailureLocked()
		if c.runnerCancel != nil {
			c.runnerCancel()
		}
		stopTokenFn := c.stopTokenFn
		stopFn := c.stopFn
		c.cancelAndJoinFailureSendsLocked()
		c.mu.Unlock()
		c.invokeStopLocked(token, stopGenNow, stopTokenFn, stopFn)
		return
	}
	if !cfg.Enabled {
		c.stopGen++
		c.activeStartID = 0
		c.invalidateCapturedFailureLocked()
		if c.runnerCancel != nil {
			c.runnerCancel()
		}
		c.cancelAndJoinFailureSendsLocked()
	}
	c.mu.Unlock()
}

func (c *telemetryRuntimeController) BuildPreview() (telemetry.Ping, error) {
	cfg := c.resolveConfigWithoutLock()
	c.mu.Lock()
	previewFn := c.previewFn
	c.mu.Unlock()
	return previewFn(cfg)
}

func (c *telemetryRuntimeController) ResetInstallID(ctx context.Context) (telemetry.Ping, error) {
	c.mu.Lock()
	genBefore := c.stopGen
	dataDir := c.cfg.DataDir
	resetIDFn := c.resetIDFn
	previewFn := c.previewFn
	c.mu.Unlock()

	if _, err := resetIDFn(dataDir); err != nil {
		return telemetry.Ping{}, err
	}

	observedConsentGen := c.currentConsentGen()
	cfg := c.resolveConfigWithoutLock()
	if cfg.Enabled {
		_, _ = c.startRunnerIfUnchanged(ctx, cfg, genBefore, observedConsentGen, true)
	}
	return previewFn(cfg)
}

func (c *telemetryRuntimeController) SendFailureEvent(ctx context.Context, event string, observation telemetry.ServiceHealthObservation) error {
	c.mu.Lock()
	if c.failureMockBlocked || mock.IsMockEnabled() || mock.ModeGeneration()&1 != 0 {
		c.mu.Unlock()
		return nil
	}
	if c.failureCaptureState == failureCaptureSuppressed {
		c.mu.Unlock()
		return nil
	}
	cfg := c.cfg
	consentFn := c.consent
	if c.failureCaptureState == failureCaptureReady && c.capturedFailure != nil {
		captured := c.capturedFailure.snapshot
		capturedGen := c.capturedFailure.consentGen
		cfg.GetSnapshot = func() telemetry.Snapshot { return captured }
		cfg.GetSnapshotContext = nil
		cfg.ExpectedConsentGeneration = &capturedGen
	}
	fBase := c.failureCtx
	sendFn := c.sendFn
	c.failureWG.Add(1)
	c.mu.Unlock()
	defer c.failureWG.Done()

	if fBase == nil {
		fBase = context.Background()
	}
	sendCtx, cancel := context.WithCancel(fBase)
	defer cancel()
	stopParentWatch := context.AfterFunc(ctx, cancel)
	defer stopParentWatch()

	if cfg.ExpectedConsentGeneration != nil && config.TelemetryConsentGeneration() != *cfg.ExpectedConsentGeneration {
		return nil
	}
	enabled, err := resolveControllerConsentWithContext(sendCtx, consentFn, cfg.Enabled)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return nil
	}
	if !enabled {
		return nil
	}
	if cfg.ExpectedConsentGeneration != nil && config.TelemetryConsentGeneration() != *cfg.ExpectedConsentGeneration {
		return nil
	}
	cfg.Enabled = true
	cfg.IsEnabled = consentFn

	return sendFn(sendCtx, cfg, event, observation)
}
