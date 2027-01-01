// Package agentupdate provides self-update functionality for Pulse agents.
// It handles checking for new versions, downloading binaries, and performing
// atomic binary replacement with rollback support.
package agentupdate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentidentity"
	"github.com/rcourtman/pulse-go-rewrite/internal/agenttls"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	"github.com/rcourtman/pulse-go-rewrite/internal/updatesignature"
	"github.com/rcourtman/pulse-go-rewrite/internal/utils"
	"github.com/rs/zerolog"
)

const (
	// maxBinarySize is the maximum allowed size for downloaded binaries (100 MB)
	maxBinarySize = 100 * 1024 * 1024

	// maxVersionResponseSize is the maximum allowed size for version endpoint responses.
	maxVersionResponseSize = 16 * 1024

	// downloadTimeout is the maximum time allowed for downloading a binary
	downloadTimeout = 5 * time.Minute

	developmentVersion = "dev"

	apiTokenHeader       = "X-API-Token"
	authorizationHeader  = "Authorization"
	bearerTokenPrefix    = "Bearer "
	checksumSHA256Header = "X-Checksum-Sha256"
	signatureHeader      = "X-Signature-Ed25519"

	// updateRequestMaxAttempts is the number of attempts for transient update HTTP failures.
	updateRequestMaxAttempts = 3

	// updateRetryBaseDelay is the initial retry backoff delay for update HTTP failures.
	updateRetryBaseDelay = 1 * time.Second

	// updateRetryMaxDelay caps exponential backoff for update HTTP retries.
	updateRetryMaxDelay = 30 * time.Second
)

type goOS string

const (
	goOSLinux   goOS = "linux"
	goOSDarwin  goOS = "darwin"
	goOSWindows goOS = "windows"
	goOSFreeBSD goOS = "freebsd"
)

// Set by the server's download endpoints (internal/api/unified_agent.go) when it
// has no copy of the requested file and could not get it from GitHub.
const (
	serverAgentUnavailableHeader = "X-Pulse-Agent-Unavailable"
	serverAgentFetchFailed       = "release-fetch-failed"
)

type serverVersionResponse struct {
	Version string `json:"version"`
}

const (
	UpdateStateIdle            = "idle"
	UpdateStateChecking        = "checking"
	UpdateStateUpdateAvailable = "update-available"
	UpdateStateUpdating        = "updating"
	UpdateStateWaitingForSpace = "waiting-for-space"
	UpdateStateError           = "error"
	UpdateStateDisabled        = "disabled"
)

// Status is a non-secret snapshot of the self-update loop suitable for agent
// reports and fleet diagnostics.
type Status struct {
	State            string
	AutoUpdate       bool
	AvailableVersion string
	LastCheckedAt    *time.Time
	LastAttemptAt    *time.Time
	LastSuccessAt    *time.Time
	LastError        string
}

var (
	maxBinarySizeBytes     int64 = maxBinarySize
	runtimeGOOS                  = goOS(runtime.GOOS)
	readBuildInfoFn              = debug.ReadBuildInfo
	unraidVersionPath            = "/etc/unraid-version"
	qnapGetcfgPath               = "/sbin/getcfg"
	qnapQpkgConfPath             = "/etc/config/qpkg.conf"
	unraidPersistentPathFn       = unraidPersistentPath
	qnapPersistentPathFn         = qnapPersistentPath
	restartProcessFn             = restartProcess
	execCommandContextFn         = exec.CommandContext
	osExecutableFn               = os.Executable
	osArgsFn                     = func() []string { return os.Args }
	evalSymlinksFn               = filepath.EvalSymlinks
	createTempFn                 = os.CreateTemp
	chmodFn                      = os.Chmod
	renameFn                     = renameExecutable
	closeFileFn                  = func(f *os.File) error { return f.Close() }
	syncOpenFileFn               = (*os.File).Sync
	syncFileFn                   = syncUpdateFile
	syncDirFn                    = syncUpdateDirectory
	removeFileFn                 = os.Remove
	clearPendingUpdateFn         = ClearPendingPrivilegedUpdate
	exitFn                       = os.Exit
	readFileFn                   = os.ReadFile
	writeFileFn                  = os.WriteFile
	retrySleepFn                 = sleepWithContext
	updateRequestNowFn           = time.Now
	proxyFromEnvironmentFn       = http.ProxyFromEnvironment
)

// Config holds the configuration for the updater.
type Config struct {
	// PulseURL is the base URL of the Pulse server (e.g., "https://pulse.example.com:7655")
	PulseURL string

	// APIToken is the authentication token for the Pulse server
	APIToken string

	// AgentName is the name of the agent binary to download (for example, "pulse-agent")
	AgentName string

	// CurrentVersion is the version currently running
	CurrentVersion string

	// StateDir is the persistent state directory used by the runtime installer.
	StateDir string

	// CheckInterval is how often to check for updates (default: 1 hour)
	CheckInterval time.Duration

	// InitialCheckDelay overrides the short delay before the first update
	// check after RunLoop starts (default: 5 seconds). Zero keeps the default.
	InitialCheckDelay time.Duration

	// InsecureSkipVerify skips TLS certificate verification
	InsecureSkipVerify bool

	// CACertPath adds a custom CA bundle for agent transport
	CACertPath string

	// ServerFingerprint pins the Pulse server TLS certificate when CA validation is unavailable.
	ServerFingerprint string

	// Logger is the zerolog logger instance
	Logger *zerolog.Logger

	// Disabled skips all update checks when true
	Disabled bool

	// PrivilegedUpdate selects the typed helper-backed Linux activation path.
	// When configured, update installation never falls back to local executable
	// replacement.
	PrivilegedUpdate PrivilegedUpdate

	// Maintenance is held for reading by the agent while it does something a
	// restart would break off. An update that finds it held waits for the next
	// check.
	Maintenance *sync.RWMutex
}

// Updater handles automatic updates for Pulse agents.
type Updater struct {
	cfg       Config
	client    *http.Client
	logger    zerolog.Logger
	configErr error

	checkMu         sync.Mutex
	checkInProgress bool
	statusMu        sync.RWMutex
	status          Status

	performUpdateFn  func(context.Context, string) error
	selfTestFn       func(context.Context, string) error
	verifyIdentityFn func(context.Context, string, string, string) error
	initialDelay     time.Duration
	newTicker        func(time.Duration) *time.Ticker

	nudgeCh           chan struct{}
	nudgeMu           sync.Mutex
	lastNudgedVersion string
}

// New creates a new Updater with the given configuration.
func New(cfg Config) *Updater {
	originalCheckInterval := cfg.CheckInterval
	if cfg.CheckInterval <= 0 {
		cfg.CheckInterval = 1 * time.Hour
	}

	logger := zerolog.Nop()
	if cfg.Logger != nil {
		logger = *cfg.Logger
	}
	if originalCheckInterval < 0 {
		logger.Warn().
			Dur("check_interval", originalCheckInterval).
			Dur("default_check_interval", cfg.CheckInterval).
			Msg("Invalid agent update check interval; using default")
	}

	var (
		client    *http.Client
		configErr error
	)
	tlsConfig, err := agenttls.NewClientTLSConfig(cfg.CACertPath, cfg.InsecureSkipVerify, cfg.ServerFingerprint)
	if err != nil {
		configErr = fmt.Errorf("invalid TLS configuration: %w", err)
		logger.Error().
			Err(err).
			Str("ca_cert_path", strings.TrimSpace(cfg.CACertPath)).
			Msg("Invalid agent TLS configuration; refusing to create update client")
	} else {
		transport := &http.Transport{
			Proxy:           updateProxy,
			TLSClientConfig: tlsConfig,
		}
		client = &http.Client{
			Transport: transport,
			Timeout:   downloadTimeout,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				// Prevent credential leakage (X-API-Token / Authorization) on redirects.
				return fmt.Errorf("server returned redirect to %s", req.URL.Redacted())
			},
		}
	}

	u := &Updater{
		cfg:       cfg,
		client:    client,
		logger:    logger,
		configErr: configErr,
		status: Status{
			State:      UpdateStateIdle,
			AutoUpdate: !cfg.Disabled,
		},
	}
	if cfg.Disabled {
		u.status.State = UpdateStateDisabled
	}
	if configErr != nil {
		u.status.State = UpdateStateError
		u.status.LastError = configErr.Error()
	}
	u.performUpdateFn = u.performUpdateForVersion
	u.selfTestFn = u.runDownloadedBinarySelfTest
	u.verifyIdentityFn = u.verifyDownloadedIdentity
	u.initialDelay = 5 * time.Second
	if cfg.InitialCheckDelay > 0 {
		u.initialDelay = cfg.InitialCheckDelay
	}
	u.newTicker = time.NewTicker
	u.nudgeCh = make(chan struct{}, 1)
	return u
}

// updateProxy reaches Pulse the way the agent's reports do: through the
// operator's proxy for HTTPS, and directly for plain HTTP so that no proxy sees
// the token.
func updateProxy(request *http.Request) (*url.URL, error) {
	if strings.EqualFold(request.URL.Scheme, "http") {
		return nil, nil
	}
	return proxyFromEnvironmentFn(request)
}

// Snapshot returns a concurrency-safe copy of the current update state.
func (u *Updater) Snapshot() Status {
	if u == nil {
		return Status{State: UpdateStateDisabled, AutoUpdate: false}
	}
	u.statusMu.RLock()
	defer u.statusMu.RUnlock()
	return cloneStatus(u.status)
}

func cloneStatus(status Status) Status {
	status.LastCheckedAt = cloneTime(status.LastCheckedAt)
	status.LastAttemptAt = cloneTime(status.LastAttemptAt)
	status.LastSuccessAt = cloneTime(status.LastSuccessAt)
	return status
}

func cloneTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func (u *Updater) updateStatus(mutator func(*Status)) {
	u.statusMu.Lock()
	defer u.statusMu.Unlock()
	mutator(&u.status)
}

// RunLoop starts the update check loop. It blocks until the context is cancelled.
func (u *Updater) RunLoop(ctx context.Context) {
	settled := make(chan struct{})
	go func() {
		defer close(settled)
		u.confirmUpdateAfter(ctx, updateTrialPeriod)
	}()
	defer func() {
		// Let a stopping process take back its counted start before it exits.
		if ctx.Err() != nil {
			<-settled
		}
	}()

	if u.cfg.Disabled {
		u.updateStatus(func(status *Status) {
			status.State = UpdateStateDisabled
			status.AutoUpdate = false
		})
		u.logger.Info().Msg("auto-update disabled")
		return
	}

	if u.configErr != nil {
		u.updateStatus(func(status *Status) {
			status.State = UpdateStateError
			status.LastError = u.configErr.Error()
		})
		u.logger.Error().Err(u.configErr).Msg("auto-update disabled due to invalid TLS client configuration")
		return
	}

	if u.cfg.CurrentVersion == developmentVersion {
		u.logger.Debug().Msg("Auto-update disabled in development mode")
		return
	}

	if u.cfg.PrivilegedUpdate != nil {
		// The closed helper protocol replaces the collector, not the root
		// helper itself. State this once per loop, before any update check,
		// without treating an unmeasured helper version as a health failure.
		u.logger.Info().
			Str("update_scope", "collector-only").
			Str("helper_update_guide", "https://github.com/rcourtman/Pulse/blob/b87c182407ef54a0503c19c06a1157a49e20b65e/docs/UNIFIED_AGENT.md#updating-the-typed-helper").
			Msg("Automatic updates replace pulse-agent only, not the typed privilege helper; use the agent installer --update for a separate helper update")
	}

	// Initial check after a short delay (5s to quickly update outdated agents)
	initialDelayTimer := time.NewTimer(u.initialDelay)
	defer func() {
		if !initialDelayTimer.Stop() {
			select {
			case <-initialDelayTimer.C:
			default:
			}
		}
	}()

	select {
	case <-ctx.Done():
		return
	case <-initialDelayTimer.C:
	case <-u.nudgeCh:
	}

	shortage := u.checkAndUpdate(ctx)
	capacityWait := stagingCheckInterval
	ticker := u.newTicker(u.cfg.CheckInterval)
	defer ticker.Stop()

	for {
		// A full disk is a local condition. While it lasts, inspect only
		// the staging volume. Release the maintenance lock and HTTP body
		// between checks, then ask the server for the current version again.
		var capacityCheck <-chan time.Time
		if shortage != nil {
			capacityCheck = time.After(capacityWait)
		}
		spaceReturned := false
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-u.nudgeCh:
		case <-capacityCheck:
			if !shortage.resolved(ctx) {
				continue
			}
			spaceReturned = true
		}
		shortage = u.checkAndUpdate(ctx)
		if spaceReturned && shortage != nil && shortage.cause != nil {
			// The volume reported room and was still full, as with a quota or
			// btrfs metadata. Its free space changes all the time, so do not
			// download the whole agent again at every change.
			capacityWait = min(2*capacityWait, max(u.cfg.CheckInterval, stagingCheckInterval))
		} else {
			capacityWait = stagingCheckInterval
		}
	}
}

// NudgeVersion asks the update loop to run a check now, outside the hourly
// cadence. Callers pass the version the server just reported (for example on a
// report acknowledgement); the nudge is dropped unless that version is
// strictly newer than the running agent, so steady-state report traffic never
// wakes the loop. Each distinct server version nudges at most once — if the
// resulting check fails, the hourly loop remains the retry path — and the
// nudged check re-validates against the server before updating, so a stale or
// spoofed version string can trigger nothing beyond one extra check.
func (u *Updater) NudgeVersion(serverVersion string) {
	serverVersion = strings.TrimSpace(serverVersion)
	if serverVersion == "" || u.cfg.Disabled || u.configErr != nil {
		return
	}
	if u.cfg.CurrentVersion == developmentVersion || serverVersion == developmentVersion {
		return
	}
	if utils.CompareVersions(utils.NormalizeVersion(serverVersion), utils.NormalizeVersion(u.cfg.CurrentVersion)) <= 0 {
		return
	}

	u.nudgeMu.Lock()
	alreadyNudged := u.lastNudgedVersion == serverVersion
	if !alreadyNudged {
		u.lastNudgedVersion = serverVersion
	}
	u.nudgeMu.Unlock()
	if alreadyNudged {
		return
	}

	select {
	case u.nudgeCh <- struct{}{}:
		u.logger.Info().
			Str("currentVersion", u.cfg.CurrentVersion).
			Str("serverVersion", serverVersion).
			Msg("server reported a newer version; scheduling immediate update check")
	default:
	}
}

// CheckAndUpdate performs one check and records the outcome in Status.
// Only RunLoop uses the staging shortage to schedule another check.
func (u *Updater) CheckAndUpdate(ctx context.Context) {
	_ = u.checkAndUpdate(ctx)
}

func (u *Updater) checkAndUpdate(ctx context.Context) (shortage *stagingShortage) {
	if !u.startCheck() {
		u.logger.Debug().Msg("Skipping update check - another check is already in progress")
		return
	}
	defer u.finishCheck()

	if u.cfg.Disabled {
		return
	}

	if u.cfg.CurrentVersion == developmentVersion {
		u.logger.Debug().Msg("Skipping update check - running in development mode")
		return
	}

	if u.configErr != nil {
		u.logger.Error().Err(u.configErr).Msg("Skipping update check - invalid TLS client configuration")
		return
	}

	if u.cfg.PulseURL == "" {
		u.logger.Debug().Msg("skipping update check - no pulse URL configured")
		return
	}
	if err := u.validatePulseURL(); err != nil {
		u.updateStatus(func(status *Status) {
			status.State = UpdateStateError
			status.LastError = err.Error()
		})
		u.logger.Warn().Err(err).Msg("Skipping update check - insecure or invalid Pulse URL")
		return
	}

	u.updateStatus(func(status *Status) {
		status.State = UpdateStateChecking
		status.LastError = ""
	})
	u.logger.Debug().Msg("checking for agent updates")

	serverVersion, err := u.getServerVersion(ctx)
	checkedAt := time.Now().UTC()
	if err != nil {
		u.updateStatus(func(status *Status) {
			status.State = UpdateStateError
			status.LastCheckedAt = &checkedAt
			status.LastError = err.Error()
		})
		u.logger.Warn().Err(err).Msg("failed to check for updates")
		return
	}
	u.updateStatus(func(status *Status) {
		status.LastCheckedAt = &checkedAt
		status.AvailableVersion = strings.TrimSpace(serverVersion)
	})

	if serverVersion == developmentVersion {
		u.updateStatus(func(status *Status) {
			status.State = UpdateStateIdle
			status.AvailableVersion = ""
		})
		u.logger.Debug().Msg("Skipping update - server is in development mode")
		return
	}

	// Compare versions using semver comparison to only update to newer versions.
	// This prevents accidental downgrades if the server temporarily has an older version.
	currentNorm := utils.NormalizeVersion(u.cfg.CurrentVersion)
	serverNorm := utils.NormalizeVersion(serverVersion)

	cmp := utils.CompareVersions(serverNorm, currentNorm)
	if cmp == 0 {
		u.updateStatus(func(status *Status) {
			status.State = UpdateStateIdle
			status.AvailableVersion = ""
			status.LastError = ""
		})
		u.logger.Debug().Str("version", u.cfg.CurrentVersion).Msg("agent is up to date")
		return
	}
	if cmp < 0 {
		u.updateStatus(func(status *Status) {
			status.State = UpdateStateIdle
			status.AvailableVersion = ""
			status.LastError = ""
		})
		u.logger.Debug().
			Str("currentVersion", currentNorm).
			Str("serverVersion", serverNorm).
			Msg("server has older version, skipping downgrade")
		return
	}

	if u.cfg.Maintenance != nil {
		if !u.cfg.Maintenance.TryLock() {
			u.updateStatus(func(status *Status) { status.State = UpdateStateIdle })
			u.logger.Info().
				Str("availableVersion", serverVersion).
				Msg("Agent update postponed until the next check: this agent is installing updates")
			return
		}
		defer u.cfg.Maintenance.Unlock()
	}

	u.logger.Info().
		Str("currentVersion", u.cfg.CurrentVersion).
		Str("availableVersion", serverVersion).
		Msg("new agent version available, performing self-update")
	attemptedAt := time.Now().UTC()
	u.updateStatus(func(status *Status) {
		status.State = UpdateStateUpdating
		status.AvailableVersion = strings.TrimSpace(serverVersion)
		status.LastAttemptAt = &attemptedAt
		status.LastError = ""
	})

	if err := u.performUpdateFn(ctx, serverVersion); err != nil {
		state := UpdateStateError
		if errors.As(err, &shortage) {
			state = UpdateStateWaitingForSpace
		}
		u.updateStatus(func(status *Status) {
			status.State = state
			status.LastError = err.Error()
		})
		if shortage != nil {
			u.logger.Warn().Err(err).Str("targetVersion", serverVersion).
				Msg("Agent update waiting for disk space. The updater will retry automatically")
		} else {
			u.logger.Error().
				Err(err).
				Str("currentVersion", u.cfg.CurrentVersion).
				Str("targetVersion", serverVersion).
				Msg("failed to self-update agent")
		}
		// If the binary was replaced but exec failed, the old process is still
		// running with a stale binary. Exit so systemd restarts us with the
		// new binary. Only the replacement paths mark that condition: a helper
		// update that rolled back has already restored the running binary, and
		// error text (which can carry server-supplied status) proves nothing.
		var restartErr *restartAfterReplaceError
		if errors.As(err, &restartErr) {
			u.logger.Error().Msg("Binary replaced but exec failed - exiting so service manager restarts with new binary")
			exitFn(1)
		}
		if shortage != nil && shortage.cause != nil {
			// Cleanup has now reclaimed any partial download. Do not
			// mistake those same freed bytes for newly available space.
			if usage, usageErr := stagingUsage(ctx, shortage.dir); usageErr == nil {
				shortage.available = usage.Free
			} else {
				return nil // No usable volume probe. The hourly check still runs.
			}
		}
		return
	}
	succeededAt := time.Now().UTC()
	u.updateStatus(func(status *Status) {
		status.State = UpdateStateIdle
		status.AvailableVersion = ""
		status.LastSuccessAt = &succeededAt
		status.LastError = ""
	})

	u.logger.Info().Msg("agent updated successfully, restarting")
	return nil
}

func (u *Updater) startCheck() bool {
	u.checkMu.Lock()
	defer u.checkMu.Unlock()

	if u.checkInProgress {
		return false
	}

	u.checkInProgress = true
	return true
}

func (u *Updater) finishCheck() {
	u.checkMu.Lock()
	u.checkInProgress = false
	u.checkMu.Unlock()
}

// getServerVersion fetches the current version from the Pulse server.
func (u *Updater) getServerVersion(ctx context.Context) (string, error) {
	if u.configErr != nil {
		return "", fmt.Errorf("invalid updater configuration: %w", u.configErr)
	}
	if err := u.validatePulseURL(); err != nil {
		return "", fmt.Errorf("invalid Pulse URL: %w", err)
	}

	versionURL, err := withUpdateQuery(
		fmt.Sprintf("%s/api/agent/version", strings.TrimRight(u.cfg.PulseURL, "/")),
		map[string]string{
			"agentVersion": strings.TrimSpace(u.cfg.CurrentVersion),
			"check":        fmt.Sprintf("%d", updateRequestNowFn().UTC().UnixNano()),
		},
	)
	if err != nil {
		return "", fmt.Errorf("failed to build version check URL: %w", err)
	}

	var versionResp serverVersionResponse
	err = u.getWithRetry(ctx, versionURL, "version check", func(resp *http.Response) error {
		if err := json.NewDecoder(io.LimitReader(resp.Body, maxVersionResponseSize)).Decode(&versionResp); err != nil {
			return fmt.Errorf("failed to decode response: %w", err)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return versionResp.Version, nil
}

func withUpdateQuery(rawURL string, values map[string]string) (string, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}

	query := parsed.Query()
	for key, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			query.Set(key, value)
		}
	}
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func retryBackoffDelay(attempt int) time.Duration {
	if attempt <= 0 {
		return updateRetryBaseDelay
	}

	delay := updateRetryBaseDelay * time.Duration(1<<(attempt-1))
	if delay > updateRetryMaxDelay {
		return updateRetryMaxDelay
	}
	return delay
}

func isRetryableHTTPStatus(code int) bool {
	switch code {
	case http.StatusRequestTimeout,
		http.StatusTooManyRequests,
		http.StatusInternalServerError,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

func (u *Updater) newAuthedGetRequest(ctx context.Context, requestURL string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, err
	}

	if u.cfg.APIToken != "" {
		req.Header.Set("X-API-Token", u.cfg.APIToken)
		req.Header.Set("Authorization", "Bearer "+u.cfg.APIToken)
	}

	return req, nil
}

// updateResponseBody distinguishes a broken connection from a local write
// failure. Both surface through io.Copy, but only a read can be retried.
type updateResponseBody struct {
	io.ReadCloser
	readErr error
}

func (b *updateResponseBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil && err != io.EOF {
		b.readErr = err
	}
	return n, err
}

// getWithRetry owns the response through the last byte. A new attempt must
// repeat the authenticated request and stage a fresh file. Never replay a
// completed transfer after a verification, storage or activation failure.
func (u *Updater) getWithRetry(ctx context.Context, requestURL, operation string, receive func(*http.Response) error) error {
	if u.configErr != nil {
		return fmt.Errorf("invalid updater configuration: %w", u.configErr)
	}
	if u.client == nil {
		return fmt.Errorf("%s client is not configured", operation)
	}

	for attempt := 1; ; attempt++ {
		req, err := u.newAuthedGetRequest(ctx, requestURL)
		if err != nil {
			return fmt.Errorf("failed to create %s request: %w", operation, err)
		}

		resp, err := u.client.Do(req)
		switch {
		case err != nil:
			err = fmt.Errorf("%s request failed: %w", operation, err)
		case resp.StatusCode == http.StatusOK:
			body := &updateResponseBody{ReadCloser: resp.Body}
			resp.Body = body
			err = receive(resp)
			_ = body.Close()
			// A second failure, such as a delayed write error on close,
			// means the connection is not the only thing that broke.
			var combined interface{ Unwrap() []error }
			if body.readErr == nil || !errors.Is(err, body.readErr) || errors.As(err, &combined) {
				return err
			}
			err = fmt.Errorf("%s interrupted: %w", operation, body.readErr)
		default:
			_ = resp.Body.Close()
			err = fmt.Errorf("%s failed with status: %s", operation, resp.Status)
			if resp.Header.Get(serverAgentUnavailableHeader) == serverAgentFetchFailed {
				err = fmt.Errorf("%w. The Pulse server has no usable agent for this machine's platform and could not get it from GitHub. Let the Pulse server reach github.com and release-assets.githubusercontent.com, or add the agents for every platform to it by hand: see /docs/UNIFIED_AGENT on the Pulse server", err)
			}
			if !isRetryableHTTPStatus(resp.StatusCode) {
				return err
			}
		}
		if attempt >= updateRequestMaxAttempts || ctx.Err() != nil {
			return err
		}

		delay := retryBackoffDelay(attempt)
		u.logger.Warn().Err(err).
			Str("operation", operation).
			Str("url", requestURL).
			Int("attempt", attempt).
			Int("maxAttempts", updateRequestMaxAttempts).
			Dur("retryIn", delay).
			Msg("Transient update request failure, retrying")
		if err := retrySleepFn(ctx, delay); err != nil {
			return fmt.Errorf("%s request canceled while waiting to retry: %w", operation, err)
		}
	}
}

// isUnraid checks if we're running on Unraid by looking for /etc/unraid-version
func isUnraid() bool {
	_, err := os.Stat(unraidVersionPath)
	return err == nil
}

func isQNAP() bool {
	if _, err := os.Stat(qnapGetcfgPath); err == nil {
		return true
	}
	_, err := os.Stat(qnapQpkgConfPath)
	return err == nil
}

// verifyBinaryMagic checks that the file is a valid executable for the current platform
func verifyBinaryMagic(path string) (retErr error) {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	defer func() {
		if closeErr := f.Close(); closeErr != nil {
			closeWrapped := fmt.Errorf("verifyBinaryMagic: close %s: %w", path, closeErr)
			if retErr != nil {
				retErr = errors.Join(retErr, closeWrapped)
				return
			}
			retErr = closeWrapped
		}
	}()

	magic := make([]byte, 4)
	if _, err := io.ReadFull(f, magic); err != nil {
		return fmt.Errorf("verifyBinaryMagic: read magic bytes from %s: %w", path, err)
	}

	switch runtimeGOOS {
	case goOSLinux, goOSFreeBSD:
		// ELF magic: 0x7f 'E' 'L' 'F'
		if magic[0] == 0x7f && magic[1] == 'E' && magic[2] == 'L' && magic[3] == 'F' {
			return nil
		}
		return fmt.Errorf("verifyBinaryMagic: %s is not a valid ELF binary", path)

	case goOSDarwin:
		// Mach-O magic bytes (little-endian):
		// - 0xfeedface (32-bit)
		// - 0xfeedfacf (64-bit)
		// - 0xcafebabe (universal/fat binary)
		// Note: bytes are reversed due to little-endian
		if (magic[0] == 0xcf && magic[1] == 0xfa && magic[2] == 0xed && magic[3] == 0xfe) || // 64-bit
			(magic[0] == 0xce && magic[1] == 0xfa && magic[2] == 0xed && magic[3] == 0xfe) || // 32-bit
			(magic[0] == 0xca && magic[1] == 0xfe && magic[2] == 0xba && magic[3] == 0xbe) { // universal
			return nil
		}
		return fmt.Errorf("verifyBinaryMagic: %s is not a valid Mach-O binary", path)

	case goOSWindows:
		// PE magic: 'M' 'Z'
		if magic[0] == 'M' && magic[1] == 'Z' {
			return nil
		}
		return fmt.Errorf("verifyBinaryMagic: %s is not a valid PE binary", path)

	default:
		return fmt.Errorf("verifyBinaryMagic: executable validation is unsupported on %s", runtimeGOOS)
	}
}

// unraidPersistentPath returns the path where the binary should be persisted on Unraid
func unraidPersistentPath(agentName string) string {
	return fmt.Sprintf("/boot/config/plugins/%s/%s", agentName, agentName)
}

func qnapPersistentPath(stateDir, agentName string) string {
	name, err := normalizeAgentName(agentName)
	if err != nil {
		return ""
	}
	stateDir = strings.TrimSpace(stateDir)
	if stateDir == "" {
		return ""
	}
	return path.Join(stateDir, name)
}

// The TrueNAS installer writes these names independently of the agent name.
const (
	truenasBootstrapScriptName = "bootstrap-pulse-agent.sh"
	truenasStoredBinaryName    = "pulse-agent"
)

// truenasPersistentPath returns the stored binary that the TrueNAS boot task
// restores, or "" when this state directory has no such boot task.
func truenasPersistentPath(stateDir string) string {
	stateDir = strings.TrimSpace(stateDir)
	if stateDir == "" {
		return ""
	}
	if info, err := os.Stat(filepath.Join(stateDir, truenasBootstrapScriptName)); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	persistPath := filepath.Join(stateDir, truenasStoredBinaryName)
	if info, err := os.Stat(persistPath); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return persistPath
}

func normalizeAgentName(agentName string) (string, error) {
	name := strings.TrimSpace(agentName)
	if name == "" {
		return "", fmt.Errorf("agent name is required")
	}
	if strings.Contains(name, "..") {
		return "", fmt.Errorf("agent name must not contain path traversal")
	}
	for _, r := range name {
		if (r >= 'a' && r <= 'z') ||
			(r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') ||
			r == '-' || r == '_' || r == '.' {
			continue
		}
		return "", fmt.Errorf("agent name contains invalid character %q", r)
	}
	return name, nil
}

func (u *Updater) validatePulseURL() error {
	pulseURL := strings.TrimSpace(u.cfg.PulseURL)
	if pulseURL == "" {
		return fmt.Errorf("Pulse URL is empty")
	}

	parsed, err := securityutil.NormalizePulseHTTPBaseURLWithOptions(pulseURL, securityutil.PulseURLValidationOptions{
		AllowLocalNetworkHTTP: true,
	})
	if err != nil {
		return fmt.Errorf("invalid Pulse URL: %w", err)
	}

	u.cfg.PulseURL = parsed.String()
	return nil
}

// restartAfterReplaceError reports a failed in-place restart while the binary
// on disk is no longer the one this process is running, so the process must
// exit for the service manager to start the replacement.
type restartAfterReplaceError struct {
	err error
}

func (e *restartAfterReplaceError) Error() string { return e.err.Error() }

func (e *restartAfterReplaceError) Unwrap() error { return e.err }

// performUpdateForVersion downloads and installs the new agent binary.

func (u *Updater) performUpdateForVersion(ctx context.Context, targetVersion string) error {
	execPath, err := resolveExecutablePath()
	if err != nil {
		return err
	}
	return u.performUpdateWithExecPathForVersion(ctx, execPath, targetVersion)
}

// resolveExecutablePath returns the running binary's path, falling back to an
// absolute os.Args[0] when os.Executable() fails or returns empty. This happens
// on FreeBSD/OPNsense, where without the fallback the agent cannot self-update
// (#1457).
func resolveExecutablePath() (string, error) {
	execPath, err := osExecutableFn()
	if err == nil && strings.TrimSpace(execPath) != "" {
		return execPath, nil
	}

	args := osArgsFn()
	if len(args) > 0 {
		candidate := strings.TrimSpace(args[0])
		if filepath.IsAbs(candidate) {
			if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
				return candidate, nil
			}
		}
	}

	if err == nil {
		err = errors.New("empty executable path")
	}
	return "", fmt.Errorf("failed to get executable path: %w", err)
}

func (u *Updater) performUpdateWithExecPathForVersion(ctx context.Context, execPath, targetVersion string) error {
	agentName, err := normalizeAgentName(u.cfg.AgentName)
	if err != nil {
		return fmt.Errorf("invalid agent name: %w", err)
	}
	if err := u.validatePulseURL(); err != nil {
		return fmt.Errorf("invalid Pulse URL: %w", err)
	}

	if _, err := agentidentity.Version(targetVersion); err != nil {
		return fmt.Errorf("invalid advertised executable version: %w", err)
	}

	// Resolve symlinks to get the real path for atomic rename
	realExecPath, err := evalSymlinksFn(execPath)
	if err != nil {
		// Fall back to original path if symlink resolution fails
		realExecPath = execPath
	}
	if err := u.restoreMissingExecutable(realExecPath); err != nil {
		return err
	}

	// Build download URL
	downloadBase := fmt.Sprintf("%s/download/%s", strings.TrimRight(u.cfg.PulseURL, "/"), agentName)
	archParam := determineArch()
	if archParam == "" {
		return errors.New("cannot determine supported executable release target from Go build metadata")
	}

	// Try architecture-specific binary first, then fall back to default
	candidates := []string{}
	if archParam != "" {
		candidateURL, err := withUpdateQuery(downloadBase, map[string]string{
			"arch":          archParam,
			"serverVersion": targetVersion,
		})
		if err != nil {
			return fmt.Errorf("failed to build architecture-specific download URL: %w", err)
		}
		candidates = append(candidates, candidateURL)
	}
	fallbackURL, err := withUpdateQuery(downloadBase, map[string]string{
		"serverVersion": targetVersion,
	})
	if err != nil {
		return fmt.Errorf("failed to build fallback download URL: %w", err)
	}
	candidates = append(candidates, fallbackURL)

	var downloadErrors []error
	for _, candidateURL := range candidates {
		received := false
		err := u.getWithRetry(ctx, candidateURL, "binary download", func(resp *http.Response) error {
			received = true
			return u.installResponse(ctx, resp, execPath, realExecPath, agentName, targetVersion, archParam)
		})
		// Only a failure to obtain a response permits the generic endpoint.
		// Once this platform is served, its content checks are authoritative.
		if received || ctx.Err() != nil {
			return err
		}
		downloadErrors = append(downloadErrors, err)
	}
	return fmt.Errorf("failed to download binary from all candidate URLs: %w", errors.Join(downloadErrors...))
}

// A delayed local write failure must not turn into another download
// just because the connection also failed in the same attempt.
func closeFailedDownload(file *os.File, writeErr error) error {
	if err := closeFileFn(file); err != nil {
		return errors.Join(writeErr, fmt.Errorf("failed to close temp file after write failure: %w", err))
	}
	return writeErr
}

func (u *Updater) installResponse(ctx context.Context, resp *http.Response, execPath, realExecPath, agentName, targetVersion, archParam string) error {
	if resp.ContentLength > maxBinarySizeBytes {
		return fmt.Errorf("downloaded binary exceeds maximum size (%d bytes)", maxBinarySizeBytes)
	}

	// Verify checksum if provided
	checksumHeader := strings.TrimSpace(resp.Header.Get(checksumSHA256Header))
	signatureHeaderValue := strings.TrimSpace(resp.Header.Get(signatureHeader))
	if u.cfg.PrivilegedUpdate != nil {
		if err := checkFailedUpdate(u.cfg.StateDir, checksumHeader, targetVersion); err != nil {
			return err
		}
		return u.performPrivilegedUpdate(ctx, execPath, resp.Body, resp.ContentLength, checksumHeader, signatureHeaderValue, targetVersion, archParam)
	}

	// Create temporary file in the same directory as the target binary
	// to ensure atomic rename works (os.Rename fails across filesystems)
	targetDir := filepath.Dir(realExecPath)
	if err := checkFailedUpdate(targetDir, checksumHeader, targetVersion); err != nil {
		return err
	}
	u.removeStaleStaging(targetDir, agentName)
	if err := checkStagingSpace(ctx, targetDir, resp.ContentLength); err != nil {
		return err
	}
	stagingPattern := agentName + "-*.tmp"
	if runtimeGOOS == goOSWindows {
		// Match the Windows installer: the staged binary is launched for
		// identity and self-tests, after verification and before replacement.
		stagingPattern = agentName + "-*.exe"
	}
	tmpFile, err := createTempFn(targetDir, stagingPattern)
	if err != nil {
		return stagingWriteError(targetDir, fmt.Errorf("failed to create temp file: %w", err))
	}
	tmpPath := tmpFile.Name()
	defer func() {
		if removeErr := os.Remove(tmpPath); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			u.logger.Warn().Err(removeErr).Str("path", tmpPath).Msg("agentupdate.performUpdateWithExecPath: failed to remove temp file")
		}
	}() // Clean up on failure

	// Write downloaded binary with checksum calculation and size limit
	hasher := sha256.New()
	limitedReader := io.LimitReader(resp.Body, maxBinarySizeBytes+1) // +1 to detect overflow
	written, err := io.Copy(tmpFile, io.TeeReader(limitedReader, hasher))
	if err != nil {
		return stagingWriteError(targetDir, closeFailedDownload(tmpFile, fmt.Errorf("failed to write binary: %w", err)))
	}
	if written > maxBinarySizeBytes {
		sizeErr := fmt.Errorf("downloaded binary exceeds maximum size (%d bytes)", maxBinarySizeBytes)
		if closeErr := closeFileFn(tmpFile); closeErr != nil {
			return errors.Join(sizeErr, fmt.Errorf("failed to close temp file after size validation failure: %w", closeErr))
		}
		return sizeErr
	}
	var syncErr error
	if runtimeGOOS == goOSWindows {
		// Windows has no execute mode bit to flush later. Use the original
		// writable handle: reopening for write after the staged checks can
		// fail with a sharing violation even though the download succeeded.
		if err := syncOpenFileFn(tmpFile); err != nil {
			syncErr = fmt.Errorf("failed to sync staged binary: %w", err)
		}
	}
	if err := closeFileFn(tmpFile); err != nil {
		return stagingWriteError(targetDir, errors.Join(syncErr, fmt.Errorf("failed to close temp file: %w", err)))
	}
	if syncErr != nil {
		return stagingWriteError(targetDir, syncErr)
	}

	// Verify it's a valid executable (basic sanity check)
	if err := verifyBinaryMagic(tmpPath); err != nil {
		return fmt.Errorf("downloaded file is not a valid executable: %w", err)
	}

	// Verify checksum (mandatory for security)
	downloadChecksum := hex.EncodeToString(hasher.Sum(nil))
	if checksumHeader == "" {
		return fmt.Errorf("server did not provide checksum header (%s); refusing update for security", checksumSHA256Header)
	}

	expected := strings.ToLower(strings.TrimSpace(checksumHeader))
	actual := strings.ToLower(downloadChecksum)
	if expected != actual {
		return fmt.Errorf("checksum mismatch: expected %s, got %s", expected, actual)
	}
	u.logger.Debug().Str("checksum", downloadChecksum).Msg("checksum verified")

	if updatesignature.HasTrustedPublicKeys() {
		if signatureHeaderValue == "" {
			return fmt.Errorf("server did not provide signature header (%s); refusing update for security", signatureHeader)
		}
		if err := verifyStagedSignature(tmpPath, signatureHeaderValue, written); err != nil {
			return fmt.Errorf("signature verification failed: %w", err)
		}
		u.logger.Debug().Msg("signature verified")
	}

	// Make executable
	if err := chmodFn(tmpPath, 0755); err != nil {
		return stagingWriteError(targetDir, fmt.Errorf("failed to chmod: %w", err))
	}

	if err := u.verifyIdentityFn(ctx, tmpPath, targetVersion, archParam); err != nil {
		return err
	}

	if err := u.selfTestFn(ctx, tmpPath); err != nil {
		return err
	}

	if runtimeGOOS != goOSWindows {
		// Persist the final executable mode along with the staged bytes before
		// a rename can expose them at the service path.
		if err := syncFileFn(tmpPath); err != nil {
			return stagingWriteError(targetDir, fmt.Errorf("failed to sync staged binary: %w", err))
		}
	}

	// Use realExecPath for rename operations. The version being replaced stays
	// at backupPath until the new one has kept running for a while.
	backupPath := realExecPath + ".backup"
	undoTrial, err := u.beginUpdateTrial(realExecPath, backupPath, targetVersion, downloadChecksum)
	if err != nil {
		return stagingWriteError(targetDir, err)
	}
	// The service path must name a complete executable even when power fails.
	if err := renameReplacement(tmpPath, realExecPath); err != nil {
		undoTrial()
		return stagingWriteError(targetDir, fmt.Errorf("failed to replace binary: %w", err))
	}

	// Any backup stays until the directory entry is durable. A failed sync
	// leaves the replacement, and the record written below, without any
	// crash-durability guarantee.
	if err := syncDirFn(targetDir); err != nil {
		u.logger.Warn().Err(err).Str("path", targetDir).Msg("agentupdate.performUpdateWithExecPath: failed to sync binary directory; replacement durability unconfirmed, keeping backup")
	}

	// Write previous version to a file so the agent can report "updated from X"
	// on next start. It is written even after a failed sync: the visible
	// replacement is complete, and skipping it would leave any earlier,
	// unconsumed record to misattribute this update.
	updateInfoPath := filepath.Join(targetDir, ".pulse-update-info")
	if err := writeFileFn(updateInfoPath, []byte(u.cfg.CurrentVersion), 0644); err != nil {
		u.logger.Warn().Err(err).Str("path", updateInfoPath).Msg("agentupdate.performUpdateWithExecPath: failed to write update info")
	}

	// On Unraid, also update the persistent copy on the flash drive
	// This ensures the update survives reboots
	if isUnraid() {
		persistPath := unraidPersistentPathFn(agentName)
		if _, err := os.Stat(persistPath); err == nil {
			u.syncPersistentBinaryCopy(realExecPath, persistPath, "unraid")
		}
	}

	if isQNAP() {
		persistPath := qnapPersistentPathFn(u.cfg.StateDir, agentName)
		if persistPath != "" {
			if _, err := os.Stat(filepath.Dir(persistPath)); err == nil {
				u.syncPersistentBinaryCopy(realExecPath, persistPath, "qnap")
			}
		}
	}

	// TrueNAS runs a runtime copy (for example /root/bin) when its state
	// directory is noexec, and the boot task copies the stored binary over it.
	if persistPath := truenasPersistentPath(u.cfg.StateDir); persistPath != "" {
		u.syncPersistentBinaryCopy(realExecPath, persistPath, "truenas")
	}

	// Restart the process using platform-specific implementation
	if err := restartProcessFn(execPath); err != nil {
		return &restartAfterReplaceError{err: err}
	}
	return nil
}

func (u *Updater) performPrivilegedUpdate(ctx context.Context, execPath string, body io.Reader, contentLength int64, checksumHeader, signature, targetVersion, target string) error {
	if target == "" {
		return errors.New("missing expected executable release target")
	}
	if runtimeGOOS != goOSLinux {
		return errors.New("typed privilege-helper updates are supported only on Linux")
	}
	if checksumHeader == "" {
		return fmt.Errorf("server did not provide checksum header (%s); refusing helper-backed update", checksumSHA256Header)
	}
	if signature == "" {
		return fmt.Errorf("server did not provide signature header (%s); refusing helper-backed update", signatureHeader)
	}
	if contentLength > maxBinarySizeBytes {
		return fmt.Errorf("downloaded binary exceeds maximum size (%d bytes)", maxBinarySizeBytes)
	}

	artifactID, file, cleanup, err := u.cfg.PrivilegedUpdate.CreateQuarantinedArtifact()
	if err != nil {
		return stagingWriteError(privilegedUpdateQuarantineDir, fmt.Errorf("prepare fixed update quarantine: %w", err))
	}
	cleaned := false
	defer func() {
		if !cleaned {
			if cleanupErr := cleanup(); cleanupErr != nil {
				u.logger.Warn().Err(cleanupErr).Msg("failed to remove quarantined helper update artifact")
			}
		}
	}()
	artifactPath := file.Name()
	// The per-attempt directory is removed during cleanup. Monitor the
	// fixed quarantine root that will also hold the next attempt.
	quarantineDir := filepath.Dir(filepath.Dir(artifactPath))
	if err := checkStagingSpace(ctx, quarantineDir, contentLength); err != nil {
		_ = file.Close()
		return err
	}
	hasher := sha256.New()
	written, copyErr := io.Copy(file, io.TeeReader(io.LimitReader(body, maxBinarySizeBytes+1), hasher))
	if copyErr != nil {
		return stagingWriteError(quarantineDir, closeFailedDownload(file, fmt.Errorf("write quarantined agent binary: %w", copyErr)))
	}
	if written > maxBinarySizeBytes {
		_ = file.Close()
		return fmt.Errorf("downloaded binary exceeds maximum size (%d bytes)", maxBinarySizeBytes)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return stagingWriteError(quarantineDir, fmt.Errorf("sync quarantined agent binary: %w", err))
	}
	if err := file.Close(); err != nil {
		return stagingWriteError(quarantineDir, fmt.Errorf("close quarantined agent binary: %w", err))
	}
	digest := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(strings.TrimSpace(checksumHeader), digest) {
		return fmt.Errorf("checksum mismatch: expected %s, got %s", strings.ToLower(strings.TrimSpace(checksumHeader)), digest)
	}
	if err := verifyBinaryMagic(artifactPath); err != nil {
		return fmt.Errorf("downloaded file is not a valid executable: %w", err)
	}
	if updatesignature.HasTrustedPublicKeys() {
		if err := verifyStagedSignature(artifactPath, signature, written); err != nil {
			return fmt.Errorf("signature verification failed: %w", err)
		}
	}
	if err := chmodFn(artifactPath, 0o700); err != nil {
		return stagingWriteError(quarantineDir, fmt.Errorf("make quarantined binary executable for self-test: %w", err))
	}
	if err := u.verifyIdentityFn(ctx, artifactPath, targetVersion, target); err != nil {
		return err
	}
	if err := u.selfTestFn(ctx, artifactPath); err != nil {
		return err
	}
	if err := chmodFn(artifactPath, 0o600); err != nil {
		return stagingWriteError(quarantineDir, fmt.Errorf("restore quarantined binary mode: %w", err))
	}
	if err := u.cfg.PrivilegedUpdate.WriteQuarantinedSignature(artifactID, signature); err != nil {
		return stagingWriteError(quarantineDir, err)
	}
	staged, err := u.cfg.PrivilegedUpdate.Stage(ctx, artifactID, digest, targetVersion)
	if err != nil {
		return fmt.Errorf("stage signed update through typed helper: %w", err)
	}
	if staged.Action != "staged" || staged.ArtifactID != artifactID || !strings.EqualFold(staged.SHA256, digest) {
		return errors.New("typed helper returned an invalid staging result")
	}
	activation, err := u.cfg.PrivilegedUpdate.Activate(ctx, artifactID, digest, targetVersion)
	if err != nil {
		return fmt.Errorf("activate signed update through typed helper: %w", err)
	}
	binaryRestored := false
	rollbackActivation := func(cause error) error {
		rollbackCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		rolledBack, rollbackErr := u.cfg.PrivilegedUpdate.Rollback(rollbackCtx, activation)
		if rollbackErr != nil {
			return errors.Join(cause, fmt.Errorf("typed helper rollback failed: %w", rollbackErr))
		}
		if rolledBack.Action != "rolled_back" || !strings.EqualFold(rolledBack.ActiveSHA256, activation.RollbackSHA256) {
			return errors.Join(cause, errors.New("typed helper returned an invalid rollback result"))
		}
		// The helper has put the previous binary back on disk. Clearing the
		// local handoff is a separate step: if it fails, the handoff is stale
		// rather than settled, and the returned error names that failure.
		binaryRestored = true
		if clearErr := clearPendingUpdateFn(u.cfg.StateDir); clearErr != nil {
			return errors.Join(fmt.Errorf("%w; update rolled back", cause), fmt.Errorf("clear pending update handoff: %w", clearErr))
		}
		return fmt.Errorf("%w; update rolled back", cause)
	}
	if activation.Action != "pending" || !strings.EqualFold(activation.ActiveSHA256, digest) || activation.ActivationID == "" ||
		activation.RollbackSHA256 == "" || activation.RollbackDeadline.IsZero() || !time.Now().Before(activation.RollbackDeadline) {
		return rollbackActivation(errors.New("typed helper returned an invalid pending activation result"))
	}
	if err := PersistPendingPrivilegedUpdate(u.cfg.StateDir, u.cfg.CurrentVersion, activation); err != nil {
		return rollbackActivation(fmt.Errorf("persist pending update handoff: %w", err))
	}
	if err := cleanup(); err != nil {
		return rollbackActivation(fmt.Errorf("remove quarantined update after helper staging: %w", err))
	}
	cleaned = true
	if err := restartProcessFn(execPath); err != nil {
		restartErr := rollbackActivation(fmt.Errorf("failed to restart after helper activation: %w", err))
		if !binaryRestored {
			// The activated binary stays on disk with its pending handoff
			// persisted while this process still runs the previous binary.
			return &restartAfterReplaceError{err: restartErr}
		}
		// The running binary is the one on disk again, so exiting would only
		// discard this error, including any stale handoff it names.
		return restartErr
	}
	return rollbackActivation(errors.New("restart returned without replacing the current process"))
}

func (u *Updater) syncPersistentBinaryCopy(execPath, persistPath, platform string) {
	// QNAP normally runs directly from its persistent data volume. The main
	// replacement has already installed the verified, executable binary there.
	// Compare file identity, not path spelling, to include symlinked mounts.
	if execInfo, err := os.Stat(execPath); err == nil {
		if persistInfo, err := os.Stat(persistPath); err == nil && os.SameFile(execInfo, persistInfo) {
			return
		}
	}

	u.logger.Debug().Str("path", persistPath).Str("platform", platform).Msg("updating persistent binary")

	newBinary, err := readFileFn(execPath)
	if err != nil {
		u.logger.Warn().Err(err).Str("path", execPath).Str("platform", platform).Msg("failed to read new binary for persistent update")
		return
	}

	u.removeStaleStaging(filepath.Dir(persistPath), filepath.Base(persistPath)+"-persist")

	// Use an owned, exclusive temporary in the destination directory. A fixed
	// .tmp path can retain old permissions or follow a leftover symlink.
	tmpFile, err := createTempFn(filepath.Dir(persistPath), filepath.Base(persistPath)+"-persist-*.tmp")
	if err != nil {
		u.logger.Warn().Err(err).Str("path", persistPath).Str("platform", platform).Msg("failed to create temporary persistent binary")
		return
	}
	tmpPersist := tmpFile.Name()
	defer func() {
		if removeErr := os.Remove(tmpPersist); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			u.logger.Warn().Err(removeErr).Str("path", tmpPersist).Str("platform", platform).Msg("failed to remove temporary persistent binary")
		}
	}()

	if _, err := tmpFile.Write(newBinary); err != nil {
		if closeErr := closeFileFn(tmpFile); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
		u.logger.Warn().Err(err).Str("path", tmpPersist).Str("platform", platform).Msg("failed to write persistent binary")
		return
	}
	if err := closeFileFn(tmpFile); err != nil {
		u.logger.Warn().Err(err).Str("path", tmpPersist).Str("platform", platform).Msg("failed to close persistent binary")
		return
	}
	// WriteFile's mode does not repair an existing file, and a restrictive
	// umask can remove execute bits. Establish them before the atomic rename.
	if err := chmodFn(tmpPersist, 0755); err != nil {
		u.logger.Warn().Err(err).Str("path", tmpPersist).Str("platform", platform).Msg("failed to chmod persistent binary")
		return
	}
	// The persistent copy is what a reboot restores, so its bytes and final
	// mode must be durable before the rename replaces the previous copy.
	if err := syncFileFn(tmpPersist); err != nil {
		u.logger.Warn().Err(err).Str("path", tmpPersist).Str("platform", platform).Msg("failed to sync persistent binary")
		return
	}
	if err := renameFn(tmpPersist, persistPath); err != nil {
		u.logger.Warn().Err(err).Str("path", persistPath).Str("platform", platform).Msg("failed to replace persistent binary")
		return
	}
	if err := syncDirFn(filepath.Dir(persistPath)); err != nil {
		u.logger.Warn().Err(err).Str("path", persistPath).Str("platform", platform).Msg("failed to sync persistent binary directory")
	}

	u.notePersistentCopy(execPath, persistPath)
	u.logger.Info().Str("path", persistPath).Str("platform", platform).Msg("updated persistent binary")
}

// GetUpdatedFromVersion checks if the agent was recently updated and returns the previous version.
// Returns empty string if no update info exists. Clears the info file after reading.
func GetUpdatedFromVersion() string {
	execPath, err := osExecutableFn()
	if err != nil {
		return ""
	}

	// Resolve symlinks to get the real path
	realExecPath, err := evalSymlinksFn(execPath)
	if err != nil {
		realExecPath = execPath
	}

	updateInfoPath := filepath.Join(filepath.Dir(realExecPath), ".pulse-update-info")
	data, err := os.ReadFile(updateInfoPath)
	if err != nil {
		return ""
	}

	// Clear the file after reading (only report once)
	os.Remove(updateInfoPath)

	return strings.TrimSpace(string(data))
}

func writeSelfTestTokenFile(token string) (string, error) {
	trimmed := strings.TrimSpace(token)
	if trimmed == "" {
		return "", nil
	}

	file, err := createTempFn("", "pulse-agent-selftest-token-*")
	if err != nil {
		return "", fmt.Errorf("create self-test token file: %w", err)
	}
	path := file.Name()
	cleanupOnError := true
	defer func() {
		if cleanupOnError {
			_ = closeFileFn(file)
			_ = os.Remove(path)
		}
	}()

	if _, err := file.WriteString(trimmed); err != nil {
		return "", fmt.Errorf("write self-test token file: %w", err)
	}
	if err := closeFileFn(file); err != nil {
		return "", fmt.Errorf("close self-test token file: %w", err)
	}
	if err := chmodFn(path, 0o600); err != nil {
		return "", fmt.Errorf("chmod self-test token file: %w", err)
	}

	cleanupOnError = false
	return path, nil
}

func (u *Updater) runDownloadedBinarySelfTest(ctx context.Context, binaryPath string) error {
	args := []string{"--self-test"}

	tokenFilePath, err := writeSelfTestTokenFile(u.cfg.APIToken)
	if err != nil {
		return fmt.Errorf("prepare self-test token file: %w", err)
	}
	if tokenFilePath != "" {
		defer func() {
			if removeErr := os.Remove(tokenFilePath); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
				u.logger.Warn().Err(removeErr).Str("path", tokenFilePath).Msg("agentupdate.selfTest: failed to remove token file")
			}
		}()
		args = append(args, "--token-file", tokenFilePath)
	}

	var output bytes.Buffer
	err = runStagedCommand(ctx, binaryPath, args, &output, &output)
	if err != nil {
		u.logger.Error().
			Err(err).
			Int("outputBytes", output.Len()).
			Msg("agentupdate.selfTest: downloaded binary failed self-test")
		return fmt.Errorf("new pulse-agent binary failed self-test: %w", err)
	}

	u.logger.Debug().Msg("downloaded pulse-agent binary passed self-test")
	return nil
}

// determineArch returns the architecture string for download URLs (e.g., "linux-amd64", "darwin-arm64").
func determineArch() string {
	info, ok := readBuildInfoFn()
	if !ok {
		return ""
	}
	target, err := agentidentity.Target(info)
	if err != nil {
		return ""
	}
	return target
}
