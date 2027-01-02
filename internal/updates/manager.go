package updates

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentidentity"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/memlimit"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	"github.com/rcourtman/pulse-go-rewrite/internal/utils"
	"github.com/rcourtman/pulse-go-rewrite/pkg/edition"
	"github.com/rs/zerolog/log"
	godisk "github.com/shirou/gopsutil/v4/disk"
	gomem "github.com/shirou/gopsutil/v4/mem"
)

// UpdateStatus represents the current status of an update
type UpdateStatus struct {
	Status    string `json:"status"`
	Progress  int    `json:"progress"`
	Message   string `json:"message"`
	Error     string `json:"error,omitempty"`
	UpdatedAt string `json:"updatedAt"`
}

// ReleaseAsset represents one downloadable artifact attached to a release.
type ReleaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

// ReleaseInfo represents a GitHub release
type ReleaseInfo struct {
	TagName     string         `json:"tag_name"`
	Name        string         `json:"name"`
	Body        string         `json:"body"`
	Prerelease  bool           `json:"prerelease"`
	Draft       bool           `json:"draft"`
	PublishedAt time.Time      `json:"published_at"`
	Assets      []ReleaseAsset `json:"assets"`
}

// UpdateAvailability separates a completed release comparison from an
// installable offer. A published version can precede delivery to this runtime.
type UpdateAvailability string

const (
	UpdateAvailable   UpdateAvailability = "available"
	UpdateUpToDate    UpdateAvailability = "up_to_date"
	UpdatePreparing   UpdateAvailability = "preparing"
	UpdateUnavailable UpdateAvailability = "unavailable"
)

// UpdateInfo represents available update information.
type UpdateInfo struct {
	Availability     UpdateAvailability `json:"availability"`
	PreparingVersion string             `json:"preparingVersion,omitempty"`
	Available        bool               `json:"available"`
	CurrentVersion   string             `json:"currentVersion"`
	LatestVersion    string             `json:"latestVersion"`
	ReleaseNotes     string             `json:"releaseNotes"`
	ReleaseDate      time.Time          `json:"releaseDate,omitzero"`
	DownloadURL      string             `json:"downloadUrl"`
	IsPrerelease     bool               `json:"isPrerelease"`
	IsMajorUpgrade   bool               `json:"isMajorUpgrade"`
	Warning          string             `json:"warning,omitempty"`
	// DockerUpdate carries digest-pinned image update commands from the
	// license server download broker. Only set for Docker deployments of the
	// compiled Pro binary, which cannot self-update in a container and must
	// never be pointed at the community rcourtman/pulse image.
	DockerUpdate *DockerUpdateCommands `json:"dockerUpdate,omitempty"`
	// checkOutcome is only for the content-free observation. It distinguishes a
	// check that could not run from a completed check with no update; it is not
	// part of the update API response.
	checkOutcome string
}

var (
	errGitHubRateLimited  = errors.New("GitHub API rate limit exceeded")
	stageDelayOnce        sync.Once
	stageDelayValue       time.Duration
	updateHTTPAttempts    = 3
	updateHTTPBackoff     = 300 * time.Millisecond
	updateHTTPMaxBackoff  = 2 * time.Second
	staleUpdateTempDirAge = time.Hour
	updateDiskUsage       = godisk.UsageWithContext
	updateMemoryUsage     = gomem.VirtualMemoryWithContext
	updateCgroupAvailable = memlimit.CgroupAvailable
	// A download attempt ends when nothing arrives for the stall timeout, not
	// while a slow connection is still making progress. The attempt timeout
	// only stops one that would never finish.
	updateDownloadStallTimeout   = time.Minute
	updateDownloadAttemptTimeout = time.Hour
)

const (
	defaultUpdateReleaseRepo string = "rcourtman/Pulse"
	defaultUpdateAPIBaseURL  string = "https://api.github.com"
	maxReleaseFeedBytes      int64  = 1 << 20   // 1 MiB
	maxReleaseMetadataBytes  int64  = 64 << 20  // 64 MiB, streamed (release_metadata.go)
	maxReleaseFeedCandidates int    = 20        // Bound asset probes from a feed.
	maxChecksumFileBytes     int64  = 1 << 20   // 1 MiB
	maxUpdateDownloadBytes   int64  = 512 << 20 // 512 MiB
	minUpdateTempFreeBytes   int64  = 128 << 20 // 128 MiB
	updateBackupSafetyBytes  int64  = 32 << 20  // 32 MiB
	updateExtractSafetyBytes int64  = 32 << 20  // 32 MiB
	updateMemoryReserveBytes int64  = 256 << 20 // 256 MiB
	maxRetainedUpdateBackups int    = 3
)

func updateReleaseRepo() string {
	repo := strings.TrimSpace(os.Getenv("PULSE_GITHUB_REPO"))
	if repo == "" {
		return defaultUpdateReleaseRepo
	}
	return repo
}

func updateReleaseDownloadPrefix() string {
	return fmt.Sprintf("https://github.com/%s/releases/download/", updateReleaseRepo())
}

func updateReleaseAssetForRuntime(tagName string) (ReleaseAsset, bool) {
	target, err := agentidentity.CurrentTarget()
	if err != nil || !strings.HasPrefix(target, "linux-") {
		return ReleaseAsset{}, false
	}
	targetArch := strings.TrimPrefix(target, "linux-")

	assetName := fmt.Sprintf("pulse-%s-linux-%s.tar.gz", tagName, targetArch)
	downloadURL := fmt.Sprintf(
		"%s%s/%s",
		updateReleaseDownloadPrefix(),
		url.PathEscape(tagName),
		url.PathEscape(assetName),
	)
	return ReleaseAsset{Name: assetName, BrowserDownloadURL: downloadURL}, true
}

func updateReleaseArchitecture(goarch, goarm string) (string, bool) {
	target, err := agentidentity.TargetForSettings("linux", goarch, goarm)
	if err != nil {
		return "", false
	}
	return strings.TrimPrefix(target, "linux-"), true
}

func updateReleaseAPIPath() string {
	return fmt.Sprintf("/repos/%s/releases", updateReleaseRepo())
}

func updateReleaseAPIBaseURL() string {
	baseURL := strings.TrimSpace(os.Getenv("PULSE_UPDATE_SERVER"))
	if baseURL == "" {
		return defaultUpdateAPIBaseURL
	}
	return baseURL
}

func resolveUpdateReleaseAPIURL() (*url.URL, error) {
	baseURL, err := securityutil.NormalizeHTTPBaseURL(updateReleaseAPIBaseURL(), "https")
	if err != nil {
		return nil, fmt.Errorf("invalid update server base URL: %w", err)
	}

	target, err := securityutil.ResolveRelativeURL(baseURL, updateReleaseAPIPath())
	if err != nil {
		return nil, fmt.Errorf("build update release URL: %w", err)
	}

	return target, nil
}

func updateReleaseFeedURL() string {
	return fmt.Sprintf("https://github.com/%s/releases.atom", updateReleaseRepo())
}

func resolveUpdateReleaseFeedURL() (*url.URL, error) {
	target, err := securityutil.NormalizeAbsoluteHTTPURL(updateReleaseFeedURL())
	if err != nil {
		return nil, fmt.Errorf("invalid update release feed URL: %w", err)
	}
	return target, nil
}

func validateApplyDownloadURL(rawURL string) (*url.URL, error) {
	downloadURL, err := securityutil.NormalizeAbsoluteHTTPURL(rawURL)
	if err != nil {
		return nil, fmt.Errorf("invalid download URL: %w", err)
	}
	if strings.TrimSpace(os.Getenv("PULSE_UPDATE_SERVER")) != "" {
		return downloadURL, nil
	}

	allowedPrefix, err := securityutil.NormalizeHTTPBaseURL(updateReleaseDownloadPrefix(), "")
	if err != nil {
		return nil, fmt.Errorf("invalid download URL: %w", err)
	}

	if downloadURL.Scheme != allowedPrefix.Scheme || !strings.EqualFold(downloadURL.Host, allowedPrefix.Host) {
		return nil, fmt.Errorf("invalid download URL")
	}

	allowedPathPrefix := allowedPrefix.Path
	if downloadURL.Path != allowedPathPrefix && !strings.HasPrefix(downloadURL.Path, allowedPathPrefix+"/") {
		return nil, fmt.Errorf("invalid download URL")
	}

	return downloadURL, nil
}

func updateReleaseMigrationURL() string {
	return fmt.Sprintf("https://github.com/%s/releases/v4.0.0", updateReleaseRepo())
}

// Manager handles update operations
type Manager struct {
	config         *config.Config
	history        *UpdateHistory
	status         UpdateStatus
	statusMu       sync.RWMutex
	progressMu     sync.RWMutex
	updateMu       sync.Mutex
	updateInFlight bool
	checkCache     map[string]*UpdateInfo // keyed by channel
	cacheTime      map[string]time.Time   // keyed by channel
	cacheDuration  time.Duration
	notesCache     *ReleaseNotesInfo // release notes for notesCacheTag (nil when notesCacheMiss)
	notesCacheTag  string
	notesCacheMiss bool
	notesCacheTime time.Time
	progressChan   chan UpdateStatus
	sseBroadcast   *SSEBroadcaster
	lifecycleMu    sync.RWMutex
	shutdownCh     chan struct{}
	closeOnce      sync.Once
	heartbeatWg    sync.WaitGroup
	closed         bool
	lastCheck      UpdateCheckObservation // most recent effective-channel check
	// proCredentialSource lazily supplies download-broker credentials for the
	// compiled Pro binary (SetProUpdateCredentialSource, wired at startup).
	// Nil on the community binary.
	proCredentialSource func() (ProUpdateCredentials, bool)
	restartHook         func()
	installLockDirFn    func() string
	serverBinaryPathFn  func() (string, error)
	proSchedulerStopMu  sync.Mutex
	proSchedulerStarted bool

	// operationGeneration advances, under updateMu, each time an apply or
	// rollback is admitted. An update check may publish statuses only while
	// the generation it captured at start is still current, and only if no
	// operation was in flight then (see beginUpdateCheckStatus).
	operationGeneration uint64

	// ephemeralDataWarningFn overrides runtime Docker mountinfo probing in tests.
	ephemeralDataWarningFn func() string
}

func (m *Manager) dockerEphemeralDataWarning() string {
	if m != nil && m.ephemeralDataWarningFn != nil {
		return m.ephemeralDataWarningFn()
	}
	dataDir := ""
	if m != nil && m.config != nil {
		dataDir = strings.TrimSpace(m.config.DataPath)
		if dataDir == "" {
			dataDir = strings.TrimSpace(m.config.ConfigPath)
		}
	}
	return DockerEphemeralDataWarning(dataDir)
}

// ApplyUpdateRequest describes an update request initiated via the API/UI.
type ApplyUpdateRequest struct {
	DownloadURL  string
	Channel      string
	InitiatedBy  InitiatedBy
	InitiatedVia InitiatedVia
	Notes        string
	// AllowDowngrade permits installing a target at or below the running
	// version. The normal apply path rejects those so a valid-but-older
	// release asset URL cannot silently downgrade; sanctioned rollbacks go
	// through RollbackToBackup instead.
	AllowDowngrade bool
	// SwitchToProRuntime installs the Pulse Pro runtime from the license
	// server download broker over this community binary (see
	// ApplyProRuntimeSwitch). DownloadURL is not used.
	SwitchToProRuntime bool
	// ExpectedVersion pins apply-time broker resolution to the checked version.
	// If the broker now points at a different release, ApplyUpdate aborts.
	ExpectedVersion string
	// RejectMajorUpgrade refuses an apply when the freshly resolved artifact
	// crosses a major version boundary (used by unattended updates).
	RejectMajorUpgrade bool
	// PreApplyCheck runs after download, signature verification, and binary
	// self-test, immediately before backup and replacement, while the install
	// directory flock is held. Returning an error aborts with zero mutation.
	PreApplyCheck func(ctx context.Context, resolvedVersion string) error
}

// RollbackRequest describes a rollback of a recorded update, restoring the
// retained backup captured before that update was applied.
type RollbackRequest struct {
	EventID      string
	InitiatedBy  InitiatedBy
	InitiatedVia InitiatedVia
}

// NewManager creates a new update manager
func NewManager(cfg *config.Config) *Manager {
	m := &Manager{
		config:        cfg,
		checkCache:    make(map[string]*UpdateInfo),
		cacheTime:     make(map[string]time.Time),
		cacheDuration: 5 * time.Minute, // Cache update checks for 5 minutes
		progressChan:  make(chan UpdateStatus, 100),
		sseBroadcast:  NewSSEBroadcaster(),
		shutdownCh:    make(chan struct{}),
		status: UpdateStatus{
			Status:    "idle",
			UpdatedAt: time.Now().Format(time.RFC3339),
		},
	}

	// Clean up what previous runs left. The staged files go first and not in the
	// background: that takes the installation lock, and a rollback or update
	// asked for meanwhile would be refused as if another one were running.
	processStart := time.Now()
	binaryPath, lockDir := m.installedServerPaths()
	cleanupInterruptedFileReplacements(processStart, binaryPath, lockDir)
	go m.cleanupOldUpdateArtifacts(processStart)

	// Start heartbeat for SSE connections (see sseHeartbeatInterval)
	m.heartbeatWg.Add(1)
	go m.sseHeartbeatLoop()

	return m
}

// SetHistory wires an update history sink for recording update progress.
func (m *Manager) SetHistory(history *UpdateHistory) {
	m.history = history
}

// SetRestartHook wires a graceful process-shutdown trigger used after binary
// replacement instead of an abrupt os.Exit(0).
func (m *Manager) SetRestartHook(fn func()) {
	m.lifecycleMu.Lock()
	defer m.lifecycleMu.Unlock()
	m.restartHook = fn
}

// gracefulRestartFn returns the shutdown trigger with the progress streams
// closed first. An open stream never goes idle, so the server would otherwise
// wait out its whole 30-second shutdown limit with Pulse unreachable. Nil means
// no trigger is wired and the process exits directly.
func (m *Manager) gracefulRestartFn() func() {
	m.lifecycleMu.RLock()
	defer m.lifecycleMu.RUnlock()
	restart, broadcaster := m.restartHook, m.sseBroadcast
	if restart == nil {
		return nil
	}
	return func() {
		if broadcaster != nil {
			broadcaster.Close()
		}
		restart()
	}
}

// HasProUpdateCredentials reports whether usable Pulse Pro activation
// credentials are currently available for the private download broker.
func (m *Manager) HasProUpdateCredentials() bool {
	_, ok := m.proUpdateCredentials()
	return ok
}

// GetProgressChannel returns the channel for update progress
func (m *Manager) GetProgressChannel() <-chan UpdateStatus {
	return m.progressChan
}

// Close closes the progress channel and cleans up resources.
//
// closed is written under lifecycleMu, the boundary publishStatus reads it
// under, and under progressMu, which guards the channel close. Both are
// released before Close waits for the broadcaster's loops and the heartbeat
// loop; none of those waits depends on a client's network write. The status
// snapshot keeps updating after Close; nothing more is delivered.
func (m *Manager) Close() {
	m.closeOnce.Do(func() {
		m.lifecycleMu.Lock()
		m.progressMu.Lock()
		m.closed = true
		close(m.progressChan)
		m.progressMu.Unlock()
		broadcaster := m.sseBroadcast
		m.lifecycleMu.Unlock()

		close(m.shutdownCh)

		if broadcaster != nil {
			broadcaster.Close()
		}

		m.heartbeatWg.Wait()
	})
}

// GetSSEBroadcaster returns the SSE broadcaster
func (m *Manager) GetSSEBroadcaster() *SSEBroadcaster {
	m.lifecycleMu.RLock()
	defer m.lifecycleMu.RUnlock()
	return m.sseBroadcast
}

// AddSSEClient adds a new SSE client for update progress streaming. The
// connection preamble is a network write, so it runs outside lifecycleMu.
func (m *Manager) AddSSEClient(w http.ResponseWriter, clientID string) *SSEClient {
	broadcaster := m.GetSSEBroadcaster()
	if broadcaster == nil {
		return nil
	}
	return broadcaster.AddClient(w, clientID)
}

// RemoveSSEClient removes the calling handler's SSE client and returns only
// once the broadcaster will never write to that client's ResponseWriter
// again. It may wait for an in-flight write, so it runs outside lifecycleMu.
func (m *Manager) RemoveSSEClient(clientID string) {
	if broadcaster := m.GetSSEBroadcaster(); broadcaster != nil {
		broadcaster.RemoveClient(clientID)
	}
}

// GetCachedStatus returns the last broadcasted status
func (m *Manager) GetSSECachedStatus() (UpdateStatus, time.Time) {
	m.lifecycleMu.RLock()
	defer m.lifecycleMu.RUnlock()
	if m.sseBroadcast == nil {
		return UpdateStatus{}, time.Time{}
	}
	return m.sseBroadcast.GetCachedStatus()
}

// CheckForUpdates checks GitHub for available updates using saved config channel
func (m *Manager) CheckForUpdates(ctx context.Context) (*UpdateInfo, error) {
	return m.CheckForUpdatesWithChannel(ctx, "")
}

// CheckForUpdatesWithChannel checks GitHub for available updates with optional channel override
func (m *Manager) CheckForUpdatesWithChannel(ctx context.Context, channel string) (*UpdateInfo, error) {
	return m.CheckForUpdatesWithOptions(ctx, UpdateCheckOptions{Channel: channel})
}

// UpdateCheckOptions controls channel selection and explicit freshness requests.
type UpdateCheckOptions struct {
	Channel string
	Force   bool
}

// CheckForUpdatesWithOptions refreshes the saved-channel cache after a forced check.
func (m *Manager) CheckForUpdatesWithOptions(ctx context.Context, options UpdateCheckOptions) (*UpdateInfo, error) {
	// Capture status eligibility before any work: a check that is running when
	// an apply or rollback is admitted must never publish over that operation.
	statusTicket := m.beginUpdateCheckStatus()
	channel := options.Channel
	// Get current version first to auto-detect channel if needed
	currentInfo, err := GetCurrentVersion()
	if err != nil {
		m.recordUpdateCheck(m.resolveChannel("", nil), strings.TrimSpace(channel) == "", UpdateCheckOutcomeError, false)
		m.publishCheckStatus(statusTicket, "error", 0, "Failed to get current version")
		return nil, fmt.Errorf("failed to get current version: %w", err)
	}

	// Track whether an explicit channel override was provided.
	explicitChannelProvided := strings.TrimSpace(channel) != ""
	channel = m.resolveChannel(channel, currentInfo)
	// Only checks on the install's own channel describe what it is offered;
	// an explicit override that happens to match still counts.
	effectiveChannel := !explicitChannelProvided || channel == m.resolveChannel("", currentInfo)

	// Don't use cache when channel is explicitly provided (UI might have changed it)
	// But DO use cache for auto-detected or default channels
	useCache := !explicitChannelProvided

	// Check cache first (only if using saved channel)
	if useCache && !options.Force {
		m.statusMu.RLock()
		cachedInfo, hasCached := m.checkCache[channel]
		cachedTime, hasTime := m.cacheTime[channel]
		if hasCached && hasTime && time.Since(cachedTime) < m.cacheDuration {
			m.statusMu.RUnlock()
			return cachedInfo, nil
		}
		m.statusMu.RUnlock()
	}

	m.publishCheckStatus(statusTicket, "checking", 0, "Checking for updates...")

	// Skip update check for source builds
	if currentInfo.IsSourceBuild {
		info := &UpdateInfo{
			Availability:   UpdateUnavailable,
			Available:      false,
			CurrentVersion: currentInfo.Version,
			LatestVersion:  currentInfo.Version,
		}
		if useCache {
			m.statusMu.Lock()
			m.checkCache[channel] = info
			m.cacheTime[channel] = time.Now()
			m.statusMu.Unlock()
		}
		m.recordUpdateCheck(channel, effectiveChannel, UpdateCheckOutcomeSkipped, false)
		m.publishCheckStatus(statusTicket, "idle", 0, "Updates not available for source builds")
		return info, nil
	}

	// Parse current version first
	currentVer, err := ParseVersion(currentInfo.Version)
	if err != nil {
		m.recordUpdateCheck(channel, effectiveChannel, UpdateCheckOutcomeError, false)
		m.publishCheckStatus(statusTicket, "error", 0, "Invalid current version")
		return nil, fmt.Errorf("failed to parse current version: %w", err)
	}

	// Pro offers and applies only broker artifacts. Public metadata is read
	// separately to distinguish pending delivery from an up-to-date install.
	if edition.IsPro() {
		info, proErr := m.checkProUpdates(ctx, channel, currentInfo, currentVer)
		if proErr != nil {
			m.recordUpdateCheck(channel, effectiveChannel, updateCheckErrorOutcome(proErr), false)
			m.publishCheckStatus(statusTicket, "error", 0, "Failed to check for Pulse Pro updates", proErr)
			return nil, proErr
		}
		outcome := availabilityOutcome(info.Available)
		if info.checkOutcome != "" {
			outcome = info.checkOutcome
		}
		m.recordUpdateCheck(channel, effectiveChannel, outcome, info.Available)
		// Activation and publication checks can recover without restarting.
		// Do not retain an unavailable result across the next check.
		if useCache && info.Availability != UpdateUnavailable {
			m.statusMu.Lock()
			m.checkCache[channel] = info
			m.cacheTime[channel] = time.Now()
			m.statusMu.Unlock()
		}
		status := "idle"
		message := "No updates available"
		if info.Available {
			status = "available"
			message = fmt.Sprintf("Update available: %s", info.LatestVersion)
		} else if info.Availability == UpdatePreparing {
			message = fmt.Sprintf("Update %s is still being prepared", info.PreparingVersion)
		} else if info.Availability == UpdateUnavailable {
			message = "Could not confirm update status"
		}
		m.publishCheckStatus(statusTicket, status, 100, message)
		return info, nil
	}

	// Get latest release from GitHub with specified channel and current version
	release, err := m.getLatestReleaseForChannel(ctx, channel, currentVer)
	if err != nil {
		if errors.Is(err, errGitHubRateLimited) {
			log.Warn().Err(err).Str("channel", channel).Msg("GitHub rate limit encountered while checking for updates")
			m.recordUpdateCheck(channel, effectiveChannel, UpdateCheckOutcomeRateLimited, false)

			if options.Force {
				m.publishCheckStatus(statusTicket, "error", 0, "Fresh update check unavailable", err)
				return nil, fmt.Errorf("fresh update check unavailable: %w", err)
			}
			if useCache {
				m.statusMu.RLock()
				cachedInfo, hasCached := m.checkCache[channel]
				m.statusMu.RUnlock()
				if hasCached && cachedInfo != nil {
					m.publishCheckStatus(statusTicket, "idle", 0, "Using cached update info (GitHub rate limit)")
					retained := *cachedInfo
					if !retained.Available {
						retained.Availability = UpdateUnavailable
					}
					retained.Warning = strings.TrimSpace(retained.Warning + " Could not refresh update status because the release service is rate limited. Try Check Now again shortly.")
					return &retained, nil
				}
			}

			info := &UpdateInfo{
				Availability:   UpdateUnavailable,
				Available:      false,
				CurrentVersion: currentInfo.Version,
				LatestVersion:  currentInfo.Version,
				DownloadURL:    "",
				IsPrerelease:   currentVer.IsPrerelease(),
				Warning:        gitHubRateLimitMessage,
			}
			m.publishCheckStatus(statusTicket, "idle", 0, "GitHub rate limit reached during update check")
			return info, nil
		}

		// Check if this is a "no releases found" error - handle gracefully
		if strings.Contains(err.Error(), "no releases found") {
			// No releases available for this channel - return "no update available"
			m.recordUpdateCheck(channel, effectiveChannel, UpdateCheckOutcomeNoRelease, false)
			info := &UpdateInfo{
				Availability:   UpdateUnavailable,
				Warning:        "No published release could be found for this update channel. Try Check Now again later.",
				Available:      false,
				CurrentVersion: currentInfo.Version,
				LatestVersion:  currentInfo.Version,
			}
			if useCache {
				m.statusMu.Lock()
				m.checkCache[channel] = info
				m.cacheTime[channel] = time.Now()
				m.statusMu.Unlock()
			}
			m.publishCheckStatus(statusTicket, "idle", 0, fmt.Sprintf("No releases available for %s channel", channel))
			return info, nil
		}
		// For other errors, return the error
		m.recordUpdateCheck(channel, effectiveChannel, updateCheckErrorOutcome(err), false)
		m.publishCheckStatus(statusTicket, "error", 0, "Failed to check for updates", err)
		return nil, err
	}

	latestVer, err := ParseVersion(release.TagName)
	if err != nil {
		parseErr := fmt.Errorf("failed to parse latest version: %w", err)
		m.recordUpdateCheck(channel, effectiveChannel, UpdateCheckOutcomeMetadataError, false)
		m.publishCheckStatus(statusTicket, "error", 0, "Invalid latest version", parseErr)
		return nil, parseErr
	}

	// Find download URL for current architecture
	downloadURL := ""
	if targetAsset, ok := updateReleaseAssetForRuntime(release.TagName); ok {
		for _, asset := range release.Assets {
			if asset.Name == targetAsset.Name {
				downloadURL = asset.BrowserDownloadURL
				break
			}
		}
	}
	// A missing archive must not fall back to another architecture or to an
	// agent/MCP tarball, nor advertise an update that cannot be applied.
	available := latestVer.IsNewerThan(currentVer) && downloadURL != ""

	isMajorUpgrade := latestVer.Major > currentVer.Major
	// Derive prerelease from the parsed version tag (not GitHub metadata) so the
	// warning is correct even if the release was published with prerelease=false.
	isPrerelease := release.Prerelease || latestVer.IsPrerelease()

	info := &UpdateInfo{
		Availability:   UpdateUpToDate,
		Available:      available,
		CurrentVersion: currentInfo.Version,
		LatestVersion:  strings.TrimPrefix(release.TagName, "v"),
		ReleaseNotes:   release.Body,
		ReleaseDate:    release.PublishedAt,
		DownloadURL:    downloadURL,
		IsPrerelease:   isPrerelease,
		IsMajorUpgrade: isMajorUpgrade,
	}

	info.Warning = updateWarning(info.Available, isMajorUpgrade, isPrerelease, currentVer.Major, latestVer.Major)
	if info.Available {
		info.Availability = UpdateAvailable
		info.Warning = combineUpdateWarnings(info.Warning, m.dockerEphemeralDataWarning())
	}
	checkOutcome := availabilityOutcome(info.Available)
	if latestVer.IsNewerThan(currentVer) && downloadURL == "" {
		// Metadata for a newer release without this binary's exact archive is
		// not an offer and is not evidence that the install is up to date.
		checkOutcome = UpdateCheckOutcomeMetadataError
		if _, supported := updateReleaseAssetForRuntime(release.TagName); supported {
			info.Availability = UpdatePreparing
			info.PreparingVersion = info.LatestVersion
		} else {
			info.Availability = UpdateUnavailable
			info.Warning = "Release updates are not available for this server platform."
		}
	}
	m.recordUpdateCheck(channel, effectiveChannel, checkOutcome, info.Available)

	// Cache the result (only if using saved channel)
	if useCache {
		m.statusMu.Lock()
		m.checkCache[channel] = info
		m.cacheTime[channel] = time.Now()
		m.statusMu.Unlock()
	}

	status := "idle"
	message := "No updates available"
	if info.Available {
		status = "available"
		message = fmt.Sprintf("Update available: %s", info.LatestVersion)
	} else if info.Availability == UpdatePreparing {
		message = fmt.Sprintf("Update %s is still being prepared", info.PreparingVersion)
	}
	m.publishCheckStatus(statusTicket, status, 100, message)

	return info, nil
}

// updateWarning derives the user-facing caution attached to an available
// update. Shared by the community (GitHub) and Pro (download broker) checks.
func updateWarning(available, isMajorUpgrade, isPrerelease bool, currentMajor, latestMajor int) string {
	switch {
	case available && isMajorUpgrade && isPrerelease:
		return fmt.Sprintf(
			"This is a major version upgrade (v%d → v%d) and a pre-release build. "+
				"We strongly recommend installing this as a separate instance rather than upgrading your production installation. "+
				"Pre-release builds may contain bugs and are intended for testing.",
			currentMajor, latestMajor,
		)
	case available && isMajorUpgrade:
		return fmt.Sprintf(
			"This is a major version upgrade (v%d → v%d). Please review the release notes carefully before updating.",
			currentMajor, latestMajor,
		)
	case available && isPrerelease:
		return "This is a pre-release build. Pre-release builds are tested but may have rough edges."
	default:
		return ""
	}
}

// ApplyUpdate downloads and applies an update
func (m *Manager) ApplyUpdate(ctx context.Context, req ApplyUpdateRequest) error {
	switchToPro := req.SwitchToProRuntime
	if switchToPro && edition.IsPro() {
		return fmt.Errorf("this install already runs the Pulse Pro runtime")
	}
	if req.DownloadURL == "" && !switchToPro {
		return fmt.Errorf("download URL is required")
	}

	// The separately compiled Pulse Pro binary must never install the public
	// community build (it would silently strip Audit, RBAC, Reporting, and
	// SSO), so it updates through the license server download broker instead.
	// This keys off the compiled edition, not license state: a community
	// binary with an active license is still community and updates normally,
	// unless the request explicitly switches it to the Pro runtime.
	useBroker := edition.IsPro() || switchToPro
	var validatedDownloadURL *url.URL
	if useBroker {
		creds, ok := m.proUpdateCredentials()
		if !ok {
			return errProUpdateNotActivated()
		}
		// A switch carries no download URL: the broker is the only source.
		if !switchToPro {
			if err := validateProApplyRequestURL(req.DownloadURL, creds.LicenseServerURL); err != nil {
				return err
			}
		}
	} else {
		var validationErr error
		validatedDownloadURL, validationErr = validateApplyDownloadURL(req.DownloadURL)
		if validationErr != nil {
			return validationErr
		}
		req.DownloadURL = validatedDownloadURL.String()
	}

	// Check if Docker
	currentInfo, _ := GetCurrentVersion()
	if currentInfo.IsDocker {
		return fmt.Errorf("updates cannot be applied in Docker environment")
	}
	if switchToPro && (currentInfo.IsSourceBuild || proRuntimeSwitchMode(currentInfo) != proRuntimeSwitchModeInPlace) {
		return fmt.Errorf("the Pulse Pro runtime cannot be installed in place on a %s deployment; use https://pulserelay.pro/download.html", currentInfo.DeploymentType)
	}

	// Check for pre-v4 installation
	if isPreV4Installation() {
		return fmt.Errorf("manual migration required: Pulse v4 is a complete rewrite. Please create a fresh installation. See %s", updateReleaseMigrationURL())
	}

	// Ensure only one update runs at a time. When binary replacement succeeds
	// and restart is scheduled, keep admission closed through process shutdown.
	if !m.admitUpdateOperation() {
		return fmt.Errorf("update already in progress")
	}
	keepOperationLocked := false
	defer func() {
		if !keepOperationLocked {
			m.releaseUpdateOperation()
		}
	}()

	m.updateStatus("downloading", 10, "Downloading update...")

	channel := m.resolveChannel(req.Channel, currentInfo)
	var artifact resolvedUpdateArtifact
	if useBroker {
		// Resolve fresh signed URLs from the broker at apply time: the URLs it
		// hands out expire in minutes, so the check-time response is never
		// reused here.
		var resolveErr error
		artifact, resolveErr = m.resolveProUpdateArtifact(ctx, channel)
		if resolveErr != nil {
			m.updateStatus("error", 10, "Failed to resolve Pulse Pro update", resolveErr)
			return resolveErr
		}
	} else {
		targetVersion, validationErr := ValidateApplyTargetVersion(channel, req.DownloadURL)
		if validationErr != nil {
			m.updateStatus("error", 10, "Update rejected", validationErr)
			return validationErr
		}
		artifact = resolvedUpdateArtifact{downloadURL: req.DownloadURL, version: targetVersion}
	}

	if err := CheckDataCompatibility(artifact.version); err != nil {
		m.updateStatus("error", 10, "The earlier version needs its matching data", err)
		return err
	}

	// A valid release asset URL can still point at an older release than the
	// running binary; without this guard the "update" would silently install a
	// downgrade. Sanctioned downgrades either restore a retained backup via
	// RollbackToBackup or set AllowDowngrade explicitly on the request. A
	// runtime switch accepts the same version but never an older one.
	if switchToPro {
		if err := ensureSwitchTargetIsNotOlder(currentInfo.Version, artifact.version); err != nil {
			m.updateStatus("error", 10, "Switch rejected", err)
			return err
		}
	} else if !req.AllowDowngrade {
		if err := ensureApplyTargetIsNewer(currentInfo.Version, artifact.version); err != nil {
			m.updateStatus("error", 10, "Update rejected", err)
			return err
		}
	}
	if expected := strings.TrimPrefix(strings.TrimSpace(req.ExpectedVersion), "v"); expected != "" {
		resolved := strings.TrimPrefix(strings.TrimSpace(artifact.version), "v")
		if resolved != expected {
			driftErr := fmt.Errorf("resolved update target %s does not match approved version %s", artifact.version, req.ExpectedVersion)
			m.updateStatus("error", 10, "Update target changed before apply", driftErr)
			return driftErr
		}
	}
	if req.RejectMajorUpgrade {
		curVer, curErr := ParseVersion(currentInfo.Version)
		tgtVer, tgtErr := ParseVersion(artifact.version)
		if curErr != nil || tgtErr != nil {
			majorErr := fmt.Errorf("cannot verify major version boundary for %s -> %s", currentInfo.Version, artifact.version)
			m.updateStatus("error", 10, "Update rejected", majorErr)
			return majorErr
		}
		if tgtVer.Major > curVer.Major {
			majorErr := fmt.Errorf("major version upgrade (%s -> %s) requires manual approval", currentInfo.Version, artifact.version)
			m.updateStatus("error", 10, "Major upgrade skipped", majorErr)
			return majorErr
		}
	}

	initiatedBy := req.InitiatedBy
	if initiatedBy == "" {
		initiatedBy = InitiatedByUser
	}
	initiatedVia := req.InitiatedVia
	if initiatedVia == "" {
		initiatedVia = InitiatedViaAPI
	}

	start := time.Now()
	eventID := m.createHistoryEntry(ctx, UpdateHistoryEntry{
		Action:         "update",
		Channel:        channel,
		VersionFrom:    currentInfo.Version,
		VersionTo:      artifact.version,
		DeploymentType: currentInfo.DeploymentType,
		InitiatedBy:    initiatedBy,
		InitiatedVia:   initiatedVia,
		Status:         StatusInProgress,
		Notes:          req.Notes,
	})

	var runErr error
	defer func() {
		if runErr != nil {
			m.completeHistoryEntry(ctx, eventID, StatusFailed, start, runErr)
		}
	}()

	cleanupStaleUpdateTempDirs(time.Now())
	if err := m.pruneRetainedUpdateBackups(ctx); err != nil {
		log.Warn().Err(err).Msg("Failed to prune retained update backups before starting update")
	}

	tempDir, err := m.createUpdateTempDir(ctx, minUpdateTempFreeBytes)
	if err != nil {
		tempErr := withUnusedAgentsHint(err)
		if !errors.Is(tempErr, errNotEnoughUpdateSpace) {
			tempErr = fmt.Errorf("failed to create temp directory: %w", tempErr)
		}
		m.updateStatus("error", 10, "Failed to create temp directory", tempErr)
		runErr = tempErr
		return tempErr
	}
	defer os.RemoveAll(tempDir)

	// Download update
	tarballPath := filepath.Join(tempDir, "update.tar.gz")
	signaturePath := ""
	if artifact.sshsigURL != "" {
		// The broker's signed URLs expire in minutes and the archive can take
		// far longer, so fetch its signature while the URL is still valid.
		signaturePath = tarballPath + ".sshsig"
		if err := m.downloadSignatureFromURL(ctx, artifact.sshsigURL, signaturePath); err != nil {
			downloadErr := fmt.Errorf("failed to download update: %w", err)
			m.updateStatus("error", 10, "Failed to download update signature", downloadErr)
			runErr = downloadErr
			return runErr
		}
	}
	downloadBytes, err := m.downloadFile(ctx, artifact.downloadURL, tarballPath)
	if err != nil {
		downloadErr := fmt.Errorf("failed to download update: %w", err)
		m.updateStatus("error", 20, "Failed to download update", downloadErr)
		runErr = downloadErr
		return runErr
	}
	if downloadBytes > 0 {
		m.updateHistoryEntry(ctx, eventID, func(entry *UpdateHistoryEntry) {
			entry.DownloadBytes = downloadBytes
		})
	}

	// Verify SSHSIG signature against the pinned pulse-installer key. This is
	// the same trust root scripts/pulse-auto-update.sh and scripts/install.sh
	// already enforce; the in-app updater must not run at a lower bar. The Pro
	// broker hands out an explicit signed sidecar URL; the community path
	// derives it from the asset URL.
	m.updateStatus("verifying", 25, "Verifying signature...")
	if signaturePath != "" {
		err = verifySavedSignature(ctx, tarballPath, signaturePath)
	} else {
		err = m.downloadAndVerifyReleaseSignature(ctx, validatedDownloadURL, tarballPath)
	}
	if err != nil {
		sigErr := fmt.Errorf("signature verification failed: %w", err)
		m.updateStatus("error", 25, "Failed to verify update signature", sigErr)
		runErr = sigErr
		return runErr
	}
	log.Info().Msg("Signature verification passed")

	// Verify checksum: the Pro broker manifest carries the expected sha256
	// inline; the community path discovers a SHA256SUMS manifest next to the
	// release asset.
	m.updateStatus("verifying", 30, "Verifying download...")
	if artifact.sha256 != "" {
		err = verifyFileSHA256(tarballPath, artifact.sha256)
	} else {
		err = m.verifyChecksum(ctx, artifact.downloadURL, tarballPath)
	}
	if err != nil {
		checksumErr := fmt.Errorf("checksum verification failed: %w", err)
		m.updateStatus("error", 30, "Failed to verify update checksum", checksumErr)
		runErr = checksumErr
		return runErr
	}
	log.Info().Msg("Checksum verification passed")

	m.updateStatus("extracting", 40, "Extracting update...")

	extractBytes, err := estimateTarballExtractBytes(tarballPath)
	if err != nil {
		extractErr := fmt.Errorf("failed to size update archive: %w", err)
		m.updateStatus("error", 40, "Failed to prepare update extraction", extractErr)
		runErr = extractErr
		return runErr
	}
	extractRequiredBytes := extractBytes + updateExtractSafetyBytes
	extractDir, fallbackExtractRoot, err := m.prepareUpdateExtractionDir(ctx, tempDir, extractRequiredBytes)
	if err != nil {
		err = withUnusedAgentsHint(err)
		m.updateStatus("error", 40, "Not enough disk space to extract update", err)
		runErr = err
		return runErr
	}
	if fallbackExtractRoot != "" {
		defer os.RemoveAll(fallbackExtractRoot)
	}

	// Extract tarball
	if err := m.extractTarball(tarballPath, extractDir); err != nil {
		extractErr := fmt.Errorf("failed to extract update: %w", err)
		m.updateStatus("error", 40, "Failed to extract update", extractErr)
		runErr = extractErr
		return runErr
	}
	// Reclaim archive space immediately after extraction so pre-update backup
	// creation has maximum headroom on small single-disk and LXC installs.
	_ = os.Remove(tarballPath)

	m.updateStatus("verifying", 50, "Validating new binary...")

	// Checksum and signature prove download integrity, not that the binary can
	// run on this host or is the approved version. Probe it before anything is
	// backed up or replaced, so a bad artifact fails with zero changes applied.
	newBinary, err := locateExtractedPulseBinary(extractDir)
	if err != nil {
		m.updateStatus("error", 50, "Update package is missing the pulse binary", err)
		runErr = err
		return runErr
	}

	// Coordinate with scripts/pulse-auto-update.sh and manual installer runs via
	// the shared installation directory inode flock before mutating files.
	lockDirFn := m.installLockDirFn
	if lockDirFn == nil {
		lockDirFn = resolveInstallLockDir
	}
	unlockInstallDir, lockErr := acquireInstallDirLock(lockDirFn())
	if lockErr != nil {
		m.updateStatus("error", 50, "Another update is already in progress", lockErr)
		runErr = lockErr
		return runErr
	}
	defer func() {
		if !keepOperationLocked {
			unlockInstallDir()
		}
	}()

	server, err := m.stageServerUpdate(ctx, newBinary, extractDir, artifact.version, useBroker)
	if err != nil {
		selfTestErr := fmt.Errorf("new binary failed pre-install validation: %w", err)
		m.updateStatus("error", 50, "New binary failed pre-install validation", selfTestErr)
		runErr = selfTestErr
		return runErr
	}
	defer server.discard()
	log.Info().Str("version", artifact.version).Bool("proEdition", useBroker).Msg("New binary passed pre-install self-test")

	if req.PreApplyCheck != nil {
		if err := req.PreApplyCheck(ctx, artifact.version); err != nil {
			m.updateStatus("error", 58, "Update cancelled before installation", err)
			runErr = err
			return runErr
		}
	}

	m.updateStatus("backing-up", 60, "Creating backup...")

	// Create backup
	backupPath, err := m.createBackup(ctx)
	if err != nil {
		backupErr := withUnusedAgentsHint(fmt.Errorf("failed to create backup: %w", err))
		m.updateStatus("error", 60, "Failed to create backup", backupErr)
		runErr = backupErr
		return runErr
	}
	log.Info().Str("backup", backupPath).Msg("Created backup")
	m.updateHistoryEntry(ctx, eventID, func(entry *UpdateHistoryEntry) {
		entry.BackupPath = backupPath
	})

	m.updateStatus("applying", 80, "Applying update...")

	// Apply the update files
	log.Info().Msg("Applying update files")

	if err := applyUpdateFiles(extractDir, server); err != nil {
		applyErr := fmt.Errorf("failed to apply update: %w", err)
		m.updateStatus("error", 80, "Failed to apply update", applyErr)
		runErr = applyErr
		// The server binary is replaced last and in one step, so the version
		// that is running is still the installed one and needs no restore.
		m.discardUnusedBackup(ctx, eventID, backupPath)
		return runErr
	}
	// Only now: a failed attempt must not push out an earlier version's backup.
	if err := m.pruneRetainedUpdateBackups(ctx); err != nil {
		log.Warn().Err(err).Msg("Failed to prune retained update backups after installing an update")
	}

	// Keep operation admission and the install-directory flock closed through
	// shutdown when a restart is coming.
	keepOperationLocked = !dockerUpdatesAllowed()
	m.settleAndRestart(ctx, eventID, start, "update", m.gracefulRestartFn())

	m.updateStatus("completed", 100, "Update completed, restarting...")
	return nil
}

// GetStatus returns the current update status
func (m *Manager) GetStatus() UpdateStatus {
	m.statusMu.RLock()
	defer m.statusMu.RUnlock()
	return m.status
}

// GetCachedUpdateInfo returns the cached update info without making a network request
// Returns nil if no cached info is available
// Uses the configured or auto-detected channel
func (m *Manager) GetCachedUpdateInfo() *UpdateInfo {
	currentInfo, _ := GetCurrentVersion()
	channel := m.resolveChannel("", currentInfo)

	m.statusMu.RLock()
	defer m.statusMu.RUnlock()
	return m.checkCache[channel]
}

// getLatestReleaseForChannel fetches the latest release from GitHub for a specific channel
func (m *Manager) getLatestReleaseForChannel(ctx context.Context, channel string, currentVer *Version) (*ReleaseInfo, error) {
	if channel == "" {
		channel = "stable"
	}

	log.Info().
		Str("channel", channel).
		Str("currentVersion", currentVer.String()).
		Bool("isPrerelease", currentVer.IsPrerelease()).
		Msg("Checking for updates")

	releasesURL, err := resolveUpdateReleaseAPIURL()
	if err != nil {
		return nil, fmt.Errorf("resolve releases request for channel %q: %w", channel, err)
	}

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := m.getWithRetry(ctx, client, releasesURL, map[string]string{
		"Accept":     "application/vnd.github.v3+json",
		"User-Agent": "Pulse-Update-Checker",
	}, "fetch GitHub releases")
	if err != nil {
		return nil, withUpdateCheckOutcome(UpdateCheckOutcomeNetworkError, fmt.Errorf("failed to fetch releases: %w", err))
	}
	defer resp.Body.Close()

	// GitHub documents both statuses for a rate-limited request.
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		detail := strings.TrimSpace(string(body))
		if detail == "" {
			detail = resp.Status
		}
		if strings.TrimSpace(os.Getenv("PULSE_UPDATE_SERVER")) != "" {
			return nil, withUpdateCheckOutcome(UpdateCheckOutcomeNetworkError, fmt.Errorf("update server returned status %d: %s", resp.StatusCode, detail))
		}

		log.Warn().
			Str("channel", channel).
			Str("rateLimitRemaining", resp.Header.Get("X-RateLimit-Remaining")).
			Str("rateLimitReset", resp.Header.Get("X-RateLimit-Reset")).
			Msg("GitHub API rate limit encountered, trying RSS fallback")

		// Try RSS/Atom feed as fallback - doesn't count against rate limits
		if feedRelease, err := m.getLatestReleaseFromFeed(ctx, channel); err == nil {
			log.Info().Str("version", feedRelease.TagName).Msg("Got release info from RSS feed fallback")
			return feedRelease, nil
		}

		return nil, fmt.Errorf("%w: %s", errGitHubRateLimited, detail)
	}

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		detail := strings.TrimSpace(string(body))
		if detail == "" {
			detail = resp.Status
		}
		return nil, withUpdateCheckOutcome(UpdateCheckOutcomeNetworkError, fmt.Errorf("GitHub API returned status %d: %s", resp.StatusCode, detail))
	}

	releases, err := decodeReleaseList(resp)
	if err != nil {
		// The list is streamed, so the byte bound only trips on a response far
		// larger than GitHub's current release pages. Keep GitHub's separately
		// bounded Atom feed as the last resort for that typed condition only;
		// the feed holds ten entries and cannot be the primary source. A custom
		// update server must not be silently replaced by github.com, and
		// malformed metadata remains a hard failure.
		if securityutil.IsResponseBodyTooLarge(err) && strings.TrimSpace(os.Getenv("PULSE_UPDATE_SERVER")) == "" {
			log.Warn().
				Str("channel", channel).
				Int64("limitBytes", maxReleaseMetadataBytes).
				Msg("GitHub release metadata exceeds safety limit, trying Atom fallback")
			feedRelease, feedErr := m.getLatestReleaseFromFeed(ctx, channel)
			if feedErr == nil {
				log.Info().
					Str("version", feedRelease.TagName).
					Msg("Got release info from Atom fallback")
				return feedRelease, nil
			}
			return nil, withUpdateCheckOutcome(UpdateCheckOutcomeMetadataError, fmt.Errorf("failed to decode releases: %w; release feed fallback failed: %v", err, feedErr))
		}
		return nil, withUpdateCheckOutcome(UpdateCheckOutcomeMetadataError, fmt.Errorf("failed to decode releases: %w", err))
	}

	// Find latest release based on channel, selecting by version rather than
	// list position: GitHub returns releases sorted by created_at, and v5-line
	// maintenance releases interleave with v6 releases in the same repo, so
	// the most recently published stable is not necessarily the highest one.
	// Preview channel: newest published alpha, beta, RC, or stable release, even
	// if not newer than current. The historical "rc" value remains the wire key.
	// Stable channel: newest stable release, even if not newer than current
	// The caller will determine if it's actually an update by comparing versions
	var newestRC, newestStable *ReleaseInfo
	var newestRCVer, newestStableVer *Version

	for i := range releases {
		// Skip draft releases
		if releases[i].Draft {
			log.Debug().Str("tag", releases[i].TagName).Msg("Skipping draft release")
			continue
		}

		releaseVer, err := ParseVersion(releases[i].TagName)
		if err != nil {
			log.Debug().Str("tag", releases[i].TagName).Err(err).Msg("Failed to parse release version")
			continue
		}

		// A release counts as prerelease when either GitHub metadata or the
		// version tag itself says so (guards against metadata set incorrectly)
		if releases[i].Prerelease || releaseVer.IsPrerelease() {
			if newestRC == nil || releaseVer.IsNewerThan(newestRCVer) {
				newestRC = &releases[i]
				newestRCVer = releaseVer
			}
		} else {
			if newestStable == nil || releaseVer.IsNewerThan(newestStableVer) {
				newestStable = &releases[i]
				newestStableVer = releaseVer
			}
		}
	}

	if channel == "rc" {
		// For the preview channel: return the highest version among both
		// candidates, so preview users are moved forward onto stable once the
		// prerelease line lands (6.0.5 > 6.0.0-rc.7).
		if newestStable != nil && (newestRC == nil || newestStableVer.IsNewerThan(newestRCVer)) {
			if newestStableVer.IsNewerThan(currentVer) {
				log.Info().Str("version", newestStable.TagName).Msg("Found stable update for prerelease user")
			} else {
				log.Info().Str("version", newestStable.TagName).Msg("On latest stable version")
			}
			return newestStable, nil
		}
		if newestRC != nil {
			if newestRCVer.IsNewerThan(currentVer) {
				log.Info().Str("version", newestRC.TagName).Msg("Found prerelease update")
			} else {
				log.Info().Str("version", newestRC.TagName).Msg("On latest prerelease version")
			}
			return newestRC, nil
		}
	} else if newestStable != nil {
		if newestStableVer.IsNewerThan(currentVer) {
			log.Info().Str("version", newestStable.TagName).Msg("Found stable update")
		} else {
			log.Info().Str("version", newestStable.TagName).Msg("On latest stable version")
		}
		return newestStable, nil
	}

	// No releases found at all for this channel
	log.Warn().Str("channel", channel).Msg("No releases found for channel")
	return nil, fmt.Errorf("no releases found for channel %s", channel)
}

func availabilityOutcome(available bool) string {
	if available {
		return UpdateCheckOutcomeAvailable
	}
	return UpdateCheckOutcomeUpToDate
}

func (m *Manager) resolveChannel(requested string, currentInfo *VersionInfo) string {
	if canonical, ok := config.CanonicalUpdateChannel(requested); ok {
		return canonical
	}
	// Reload refreshes the shared config under config.Mu, independently of
	// update checks. Snapshot only the channel under that same boundary;
	// never hold it during provider I/O or while choosing a version fallback.
	channel := ""
	config.Mu.RLock()
	if m.config != nil {
		channel = m.config.UpdateChannel
	}
	config.Mu.RUnlock()
	if canonical, ok := config.CanonicalUpdateChannel(channel); ok {
		return canonical
	}
	if currentInfo != nil {
		if canonical, ok := config.CanonicalUpdateChannel(currentInfo.Channel); ok {
			return canonical
		}
	}
	return "stable"
}

// getLatestReleaseFromFeed fetches the latest release from GitHub's Atom feed
// This is used as a fallback when the API is rate-limited, as the Atom feed
// doesn't count against API rate limits.
func (m *Manager) getLatestReleaseFromFeed(ctx context.Context, channel string) (*ReleaseInfo, error) {
	feedURL, err := resolveUpdateReleaseFeedURL()
	if err != nil {
		return nil, fmt.Errorf("resolve release feed URL: %w", err)
	}

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := m.getWithRetry(ctx, client, feedURL, map[string]string{
		"User-Agent": "Pulse-Update-Checker",
	}, "fetch GitHub release feed")
	if err != nil {
		return nil, fmt.Errorf("failed to fetch feed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("feed returned status %d", resp.StatusCode)
	}

	if resp.ContentLength > maxReleaseFeedBytes {
		return nil, fmt.Errorf("feed response exceeds %d bytes", maxReleaseFeedBytes)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReleaseFeedBytes+1))
	if err != nil {
		return nil, fmt.Errorf("failed to read feed: %w", err)
	}
	if int64(len(body)) > maxReleaseFeedBytes {
		return nil, fmt.Errorf("feed response exceeds %d bytes", maxReleaseFeedBytes)
	}

	type atomEntry struct {
		Title     string `xml:"title"`
		Published string `xml:"published"`
		Updated   string `xml:"updated"`
	}
	type atomFeed struct {
		Entries []atomEntry `xml:"entry"`
	}

	var feed atomFeed
	if err := xml.Unmarshal(body, &feed); err != nil {
		return nil, fmt.Errorf("failed to decode release feed: %w", err)
	}
	if len(feed.Entries) == 0 {
		return nil, fmt.Errorf("no version tags found in feed")
	}
	// GitHub uses the release name when present ("Pulse v6.4.1") and otherwise
	// falls back to the bare tag ("v6.4.2") for Atom entry titles.
	versionTitleRegex := regexp.MustCompile(`^(?:Pulse )?(v\d+\.\d+\.\d+(?:-[a-zA-Z0-9.]+)?)$`)

	// Pick by version rather than feed order: v5-line maintenance releases
	// interleave with v6 releases in the same repo. Keep candidates until their
	// runtime asset has been checked. GitHub's feed can retain an entry for a
	// deleted release tag, so synthesising a URL from the first matching title
	// alone can advertise a retracted build whose download now returns 404.
	type feedCandidate struct {
		release ReleaseInfo
		version *Version
	}
	candidates := make([]feedCandidate, 0, len(feed.Entries))
	for _, entry := range feed.Entries {
		match := versionTitleRegex.FindStringSubmatch(strings.TrimSpace(entry.Title))
		if len(match) < 2 {
			continue
		}
		tagName := match[1]

		// Parse the version to check if it's a prerelease
		ver, err := ParseVersion(tagName)
		if err != nil {
			continue
		}

		isPrerelease := ver.IsPrerelease()

		// For stable channel, skip prereleases
		if channel == "stable" && isPrerelease {
			continue
		}

		publishedAt := time.Time{}
		for _, rawTimestamp := range []string{entry.Published, entry.Updated} {
			if parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(rawTimestamp)); err == nil {
				publishedAt = parsed
				break
			}
		}
		candidates = append(candidates, feedCandidate{release: ReleaseInfo{
			TagName:     tagName,
			Name:        "Pulse " + tagName,
			Prerelease:  isPrerelease,
			PublishedAt: publishedAt,
		}, version: ver})
	}

	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].version.IsNewerThan(candidates[j].version)
	})
	if len(candidates) > maxReleaseFeedCandidates {
		candidates = candidates[:maxReleaseFeedCandidates]
	}

	for i := range candidates {
		candidate := &candidates[i].release
		asset, ok := updateReleaseAssetForRuntime(candidate.TagName)
		if !ok {
			continue
		}
		available, err := m.releaseAssetAvailable(ctx, asset)
		if err != nil {
			return nil, fmt.Errorf("verify feed release %s: %w", candidate.TagName, err)
		}
		if !available {
			log.Warn().
				Str("tag", candidate.TagName).
				Msg("Skipping release feed entry without a published runtime asset")
			continue
		}

		// Atom does not list release assets. Published Pulse versions have a
		// deterministic runtime archive name; expose only the exact asset just
		// proven to exist. ApplyUpdate still verifies its SSHSIG and checksum.
		candidate.Assets = []ReleaseAsset{asset}
		log.Debug().
			Str("tag", candidate.TagName).
			Bool("prerelease", candidate.Prerelease).
			Str("channel", channel).
			Msg("Found release from feed")
		return candidate, nil
	}

	return nil, fmt.Errorf("no suitable release found for channel %s", channel)
}

// releaseAssetAvailable verifies a deterministic GitHub release URL without
// downloading the archive. Redirects are deliberately not followed: GitHub's
// release route returns a redirect only after resolving a published asset,
// whereas stale feed entries return 404.
func (m *Manager) releaseAssetAvailable(ctx context.Context, asset ReleaseAsset) (bool, error) {
	target, err := validateApplyDownloadURL(asset.BrowserDownloadURL)
	if err != nil {
		return false, err
	}

	client := &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := m.requestWithRetry(ctx, client, http.MethodHead, target, map[string]string{
		"User-Agent": "Pulse-Update-Checker",
	}, "verify GitHub release asset")
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK, http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true, nil
	case http.StatusNotFound, http.StatusGone:
		return false, nil
	default:
		return false, fmt.Errorf("release asset returned status %d", resp.StatusCode)
	}
}

func (m *Manager) createHistoryEntry(ctx context.Context, entry UpdateHistoryEntry) string {
	if m.history == nil {
		return ""
	}
	eventID, err := m.history.CreateEntry(ctx, entry)
	if err != nil {
		log.Error().Err(err).Msg("Failed to create update history entry")
		return ""
	}
	return eventID
}

func (m *Manager) updateHistoryEntry(ctx context.Context, eventID string, updateFn func(entry *UpdateHistoryEntry)) {
	if m.history == nil || eventID == "" {
		return
	}
	if err := m.history.UpdateEntry(ctx, eventID, func(e *UpdateHistoryEntry) error {
		updateFn(e)
		return nil
	}); err != nil {
		log.Error().Err(err).Str("event_id", eventID).Msg("Failed to update history entry")
	}
}

func (m *Manager) completeHistoryEntry(ctx context.Context, eventID string, status UpdateStatusType, start time.Time, runErr error) {
	if m.history == nil || eventID == "" {
		return
	}
	if err := m.history.UpdateEntry(ctx, eventID, func(e *UpdateHistoryEntry) error {
		e.Status = status
		e.DurationMs = time.Since(start).Milliseconds()
		if runErr != nil {
			e.Error = &UpdateError{
				Message: runErr.Error(),
				Code:    "update_failed",
			}
		} else {
			e.Error = nil
		}
		return nil
	}); err != nil {
		log.Error().Err(err).Str("event_id", eventID).Msg("Failed to finalize history entry")
	}
}

// settleAndRestart records a finished update or rollback as successful and only
// then schedules the restart. The next process reports any entry still in
// progress as failed, so the restart must not be able to overtake this write,
// however slow the disk is. The short delay lets SSE clients observe
// completion; without a graceful restartFn the process exits for systemd.
func (m *Manager) settleAndRestart(ctx context.Context, eventID string, start time.Time, operation string, restartFn func()) {
	m.completeHistoryEntry(ctx, eventID, StatusSuccess, start, nil)
	m.updateStatus("restarting", 95, "Restarting service...")

	if dockerUpdatesAllowed() {
		log.Info().Str("operation", operation).Msg("Skipping process exit (mock/CI mode)")
		return
	}
	go func() {
		time.Sleep(2 * time.Second)
		if restartFn != nil {
			log.Info().Str("operation", operation).Msg("Triggering graceful shutdown for restart")
			restartFn()
			return
		}
		log.Info().Str("operation", operation).Msg("Exiting for restart")
		os.Exit(0)
	}()
}

var versionInURLRegex = regexp.MustCompile(`v\d+\.\d+\.\d+(?:-[A-Za-z0-9\.]*\d[A-Za-z0-9\.]*)?`)

func inferVersionFromDownloadURL(downloadURL string) string {
	if downloadURL == "" {
		return ""
	}
	if parsed, err := securityutil.NormalizeAbsoluteHTTPURL(downloadURL); err == nil {
		if match := versionInURLRegex.FindString(parsed.Path); match != "" {
			return match
		}
		if match := versionInURLRegex.FindString(filepath.Base(parsed.Path)); match != "" {
			return match
		}
	}
	if match := versionInURLRegex.FindString(downloadURL); match != "" {
		return match
	}
	if match := versionInURLRegex.FindString(filepath.Base(downloadURL)); match != "" {
		return match
	}
	return ""
}

// ValidateApplyTargetVersion extracts and validates the target release from an
// update download URL using the same channel rules enforced by the updater.
func ValidateApplyTargetVersion(channel string, downloadURL string) (string, error) {
	targetVersion := inferVersionFromDownloadURL(downloadURL)
	if targetVersion == "" {
		return "", fmt.Errorf("invalid download URL")
	}

	targetVer, err := ParseVersion(targetVersion)
	if err != nil {
		return "", fmt.Errorf("invalid download URL")
	}
	if channel == "stable" && targetVer.IsPrerelease() {
		return "", fmt.Errorf("stable channel cannot install prerelease builds")
	}

	return targetVersion, nil
}

func isRetryableUpdateStatusCode(statusCode int) bool {
	return statusCode == http.StatusRequestTimeout ||
		statusCode == http.StatusTooManyRequests ||
		statusCode >= http.StatusInternalServerError
}

func isRetryableUpdateRequestError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}

	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}

	msg := strings.ToLower(err.Error())
	retryableFragments := []string{
		"connection reset",
		"connection refused",
		"connection aborted",
		"broken pipe",
		"temporary failure",
		"timeout",
		"tls handshake timeout",
		"http2: server sent goaway",
	}
	for _, fragment := range retryableFragments {
		if strings.Contains(msg, fragment) {
			return true
		}
	}
	return false
}

func retryDelayForAttempt(attempt int) time.Duration {
	if attempt <= 0 {
		return updateHTTPBackoff
	}

	delay := updateHTTPBackoff
	for i := 1; i < attempt; i++ {
		delay *= 2
		if delay >= updateHTTPMaxBackoff {
			return updateHTTPMaxBackoff
		}
	}
	if delay > updateHTTPMaxBackoff {
		return updateHTTPMaxBackoff
	}
	return delay
}

func sleepWithContext(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (m *Manager) getWithRetry(ctx context.Context, client *http.Client, target *url.URL, headers map[string]string, operation string) (*http.Response, error) {
	return m.requestWithRetry(ctx, client, http.MethodGet, target, headers, operation)
}

func (m *Manager) requestWithRetry(ctx context.Context, client *http.Client, method string, target *url.URL, headers map[string]string, operation string) (*http.Response, error) {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	if target == nil {
		return nil, fmt.Errorf("target URL is required")
	}

	if updateHTTPAttempts < 1 {
		updateHTTPAttempts = 1
	}

	targetURL := displayURL(target.String())
	for attempt := 1; attempt <= updateHTTPAttempts; attempt++ {
		req, err := securityutil.NewValidatedRequestWithContext(ctx, method, target, nil)
		if err != nil {
			return nil, err
		}
		for key, value := range headers {
			req.Header.Set(key, value)
		}

		resp, err := client.Do(req)
		if err != nil {
			if !isRetryableUpdateRequestError(err) || attempt == updateHTTPAttempts {
				return nil, withDisplayURL(err)
			}
			delay := retryDelayForAttempt(attempt)
			log.Warn().
				Err(withDisplayURL(err)).
				Int("attempt", attempt).
				Int("maxAttempts", updateHTTPAttempts).
				Dur("retryIn", delay).
				Str("operation", operation).
				Str("url", targetURL).
				Msg("Transient update request error; retrying")
			if err := sleepWithContext(ctx, delay); err != nil {
				return nil, err
			}
			continue
		}

		if isRetryableUpdateStatusCode(resp.StatusCode) && attempt < updateHTTPAttempts {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()

			delay := retryDelayForAttempt(attempt)
			log.Warn().
				Int("statusCode", resp.StatusCode).
				Int("attempt", attempt).
				Int("maxAttempts", updateHTTPAttempts).
				Dur("retryIn", delay).
				Str("operation", operation).
				Str("url", targetURL).
				Msg("Transient update HTTP status; retrying")

			if err := sleepWithContext(ctx, delay); err != nil {
				return nil, err
			}
			continue
		}

		return resp, nil
	}

	return nil, fmt.Errorf("%s failed after retries", operation)
}

func isRetryableDownloadError(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	if ctx != nil && ctx.Err() != nil {
		return false
	}
	if isRetryableUpdateRequestError(err) {
		return true
	}
	// An http.Client per-attempt timeout wraps context.DeadlineExceeded while
	// the caller's context is still active; retry those transient stalls.
	return errors.Is(err, context.DeadlineExceeded)
}

// progressReader calls onProgress whenever data arrives.
type progressReader struct {
	reader     io.Reader
	onProgress func()
}

func (r *progressReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	if n > 0 {
		r.onProgress()
	}
	return n, err
}

// copyUpdateDownload checks the live budget after opening the destination.
// The initial staging check only requires a minimum. The archive may be larger,
// and a streaming response need not announce its size.
func copyUpdateDownload(ctx context.Context, out *os.File, src io.Reader, size int64) (int64, error) {
	free, inMemory, err := updatePathStorage(ctx, filepath.Dir(out.Name()))
	if err != nil {
		return 0, err
	}
	limit := min(free, maxUpdateDownloadBytes)
	tooLarge := func() error {
		if limit == maxUpdateDownloadBytes {
			return fmt.Errorf("download exceeds maximum size of %d bytes", maxUpdateDownloadBytes)
		}
		if inMemory {
			return fmt.Errorf("%w: only %s of temporary storage can be used without exhausting memory", errNotEnoughUpdateSpace, formatUpdateBytes(limit))
		}
		return fmt.Errorf("%w: only %s available for the update download", errNotEnoughUpdateSpace, formatUpdateBytes(limit))
	}
	if size > limit || limit <= 0 {
		return 0, tooLarge()
	}

	n, err := io.Copy(out, io.LimitReader(src, limit))
	if err != nil || n < limit {
		return n, err
	}
	// Read at most one extra byte without writing it. An exact fit succeeds.
	var extra [1]byte
	if _, err = io.ReadFull(src, extra[:]); err == io.EOF {
		return n, nil
	}
	if err != nil {
		return n, err
	}
	return n, tooLarge()
}

// downloadFile downloads a file from URL to dest, retrying transient transport,
// HTTP status, and mid-stream body transfer failures.
func (m *Manager) downloadFile(ctx context.Context, rawURL, dest string) (int64, error) {
	// Errors and log lines name the artifact by host and path only: a Pulse
	// Pro download URL carries its signature in the query string.
	shownURL := displayURL(rawURL)
	downloadURL, err := securityutil.NormalizeAbsoluteHTTPURL(rawURL)
	if err != nil {
		return 0, fmt.Errorf("download %q: %w", shownURL, withDisplayURL(err))
	}

	maxAttempts := updateHTTPAttempts
	if maxAttempts < 1 {
		maxAttempts = 1
	}

	client := &http.Client{Timeout: updateDownloadAttemptTimeout}

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		attemptCtx, cancelAttempt := context.WithCancel(ctx)
		defer cancelAttempt()
		var stalled atomic.Bool
		stallTimer := time.AfterFunc(updateDownloadStallTimeout, func() {
			stalled.Store(true)
			cancelAttempt()
		})
		defer stallTimer.Stop()
		stallErr := func(err error) error {
			if err != nil && stalled.Load() {
				return fmt.Errorf("no data received for %s: %w", updateDownloadStallTimeout, context.DeadlineExceeded)
			}
			return err
		}

		req, err := securityutil.NewValidatedRequestWithContext(attemptCtx, http.MethodGet, downloadURL, nil)
		if err != nil {
			return 0, fmt.Errorf("download %q: %w", shownURL, withDisplayURL(err))
		}

		resp, err := client.Do(req)
		if err = stallErr(err); err != nil {
			if isRetryableDownloadError(ctx, err) && attempt < maxAttempts {
				delay := retryDelayForAttempt(attempt)
				log.Warn().
					Err(withDisplayURL(err)).
					Int("attempt", attempt).
					Int("maxAttempts", maxAttempts).
					Dur("retryIn", delay).
					Str("url", shownURL).
					Msg("Transient update download request error; retrying")
				if sleepErr := sleepWithContext(ctx, delay); sleepErr != nil {
					return 0, fmt.Errorf("download %q: %w", shownURL, sleepErr)
				}
				continue
			}
			return 0, fmt.Errorf("download %q: %w", shownURL, withDisplayURL(err))
		}

		if isRetryableUpdateStatusCode(resp.StatusCode) && attempt < maxAttempts {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			delay := retryDelayForAttempt(attempt)
			log.Warn().
				Int("statusCode", resp.StatusCode).
				Int("attempt", attempt).
				Int("maxAttempts", maxAttempts).
				Dur("retryIn", delay).
				Str("url", shownURL).
				Msg("Transient update download HTTP status; retrying")
			if sleepErr := sleepWithContext(ctx, delay); sleepErr != nil {
				return 0, fmt.Errorf("download %q: %w", shownURL, sleepErr)
			}
			continue
		}

		if resp.StatusCode != http.StatusOK {
			_ = resp.Body.Close()
			return 0, fmt.Errorf("download %q: status %d", shownURL, resp.StatusCode)
		}
		if resp.ContentLength > maxUpdateDownloadBytes {
			_ = resp.Body.Close()
			return 0, fmt.Errorf("download exceeds maximum size of %d bytes", maxUpdateDownloadBytes)
		}

		out, err := os.Create(dest)
		if err != nil {
			_ = resp.Body.Close()
			return 0, fmt.Errorf("create download destination %q: %w", dest, err)
		}

		written, copyErr := copyUpdateDownload(ctx, out, &progressReader{
			reader:     resp.Body,
			onProgress: func() { stallTimer.Reset(updateDownloadStallTimeout) },
		}, resp.ContentLength)
		stallTimer.Stop()
		copyErr = stallErr(copyErr)
		closeErr := out.Close()
		if bodyCloseErr := resp.Body.Close(); bodyCloseErr != nil {
			log.Warn().Err(bodyCloseErr).Str("url", shownURL).Msg("Failed to close download response body")
		}

		if copyErr != nil {
			_ = os.Remove(dest)
			if isRetryableDownloadError(ctx, copyErr) && attempt < maxAttempts {
				delay := retryDelayForAttempt(attempt)
				log.Warn().
					Err(copyErr).
					Int64("bytesWritten", written).
					Int("attempt", attempt).
					Int("maxAttempts", maxAttempts).
					Dur("retryIn", delay).
					Str("url", shownURL).
					Msg("Transient update download stream error; retrying")
				if sleepErr := sleepWithContext(ctx, delay); sleepErr != nil {
					return 0, fmt.Errorf("copy download response to %q: %w", dest, sleepErr)
				}
				continue
			}
			return 0, fmt.Errorf("copy download response to %q: %w", dest, copyErr)
		}

		if resp.ContentLength > 0 && written != resp.ContentLength {
			_ = os.Remove(dest)
			truncErr := fmt.Errorf("%w: got %d of %d bytes", io.ErrUnexpectedEOF, written, resp.ContentLength)
			if (ctx == nil || ctx.Err() == nil) && attempt < maxAttempts {
				delay := retryDelayForAttempt(attempt)
				log.Warn().
					Err(truncErr).
					Int("attempt", attempt).
					Int("maxAttempts", maxAttempts).
					Dur("retryIn", delay).
					Str("url", shownURL).
					Msg("Truncated update download stream; retrying")
				if sleepErr := sleepWithContext(ctx, delay); sleepErr != nil {
					return 0, fmt.Errorf("copy download response to %q: %w", dest, sleepErr)
				}
				continue
			}
			return 0, fmt.Errorf("copy download response to %q: %w", dest, truncErr)
		}

		if closeErr != nil {
			_ = os.Remove(dest)
			return 0, fmt.Errorf("close downloaded file %q: %w", dest, closeErr)
		}

		return written, nil
	}

	return 0, fmt.Errorf("download %q: failed after retries", shownURL)
}

// verifyChecksum downloads and verifies the SHA256 checksum of a file
func (m *Manager) verifyChecksum(ctx context.Context, tarballURL, tarballPath string) error {
	tarballTarget, err := securityutil.NormalizeAbsoluteHTTPURL(tarballURL)
	if err != nil {
		return fmt.Errorf("invalid tarball URL %q: %w", tarballURL, err)
	}

	// Common checksum file names used in GitHub releases
	checksumNames := []string{"SHA256SUMS", "checksums.txt", "SHA256SUMS.txt"}

	var checksumContent string
	var checksumErr error

	client := &http.Client{Timeout: 30 * time.Second}

	// Try each checksum filename
	for _, name := range checksumNames {
		checksumURL := tarballTarget.ResolveReference(&url.URL{Path: name})

		resp, err := m.getWithRetry(ctx, client, checksumURL, nil, "download checksum manifest")
		if err != nil {
			log.Debug().Err(err).Str("url", checksumURL.String()).Msg("Failed to create checksum request")
			continue
		}
		defer resp.Body.Close()

		if resp.StatusCode == http.StatusOK {
			if resp.ContentLength > maxChecksumFileBytes {
				checksumErr = fmt.Errorf("checksum file %s exceeds %d bytes", name, maxChecksumFileBytes)
				continue
			}

			body, err := io.ReadAll(io.LimitReader(resp.Body, maxChecksumFileBytes+1))
			if err != nil {
				checksumErr = fmt.Errorf("failed to read checksum file %s: %w", name, err)
				continue
			}
			if int64(len(body)) > maxChecksumFileBytes {
				checksumErr = fmt.Errorf("checksum file %s exceeds %d bytes", name, maxChecksumFileBytes)
				continue
			}

			checksumContent = string(body)
			log.Info().Str("file", name).Msg("Found checksum file")
			break
		}

		log.Debug().Int("status", resp.StatusCode).Str("url", checksumURL.String()).Msg("Non-OK checksum response, trying next")
		resp.Body.Close()
	}

	if checksumContent == "" {
		if checksumErr != nil {
			return checksumErr
		}
		return fmt.Errorf("no checksum file found")
	}

	// Parse checksum file to find the hash for our tarball
	tarballName := filepath.Base(tarballURL)
	expectedHash := ""

	for _, line := range strings.Split(checksumContent, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		// Format: "hash  filename" or "hash *filename"
		parts := strings.Fields(line)
		if len(parts) >= 2 {
			hash := parts[0]
			filename := parts[1]
			// Remove leading * if present (indicates binary mode)
			filename = strings.TrimPrefix(filename, "*")

			if filename == tarballName {
				expectedHash = strings.ToLower(hash)
				break
			}
		}
	}

	if expectedHash == "" {
		return fmt.Errorf("checksum not found for %s in checksum file", tarballName)
	}

	// Compute SHA256 of downloaded file
	file, err := os.Open(tarballPath)
	if err != nil {
		return fmt.Errorf("failed to open tarball for checksum: %w", err)
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			log.Warn().Err(closeErr).Str("path", tarballPath).Msg("Failed to close tarball after checksum verification")
		}
	}()

	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return fmt.Errorf("failed to compute checksum: %w", err)
	}

	actualHash := hex.EncodeToString(hash.Sum(nil))

	// Compare hashes
	if actualHash != expectedHash {
		checksumErr = fmt.Errorf("checksum mismatch: expected %s, got %s", expectedHash, actualHash)
		log.Error().
			Str("expected", expectedHash).
			Str("actual", actualHash).
			Msg("Checksum verification failed")
		return checksumErr
	}

	log.Info().
		Str("hash", actualHash).
		Msg("Checksum verified successfully")

	return nil
}

// extractTarball extracts a gzipped tarball
func (m *Manager) extractTarball(src, dest string) error {
	file, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("open tarball %q: %w", src, err)
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			log.Warn().Err(closeErr).Str("path", src).Msg("Failed to close tarball file")
		}
	}()

	gzr, err := gzip.NewReader(file)
	if err != nil {
		return fmt.Errorf("open gzip reader for %q: %w", src, err)
	}
	defer func() {
		if closeErr := gzr.Close(); closeErr != nil {
			log.Warn().Err(closeErr).Str("path", src).Msg("Failed to close gzip reader")
		}
	}()

	tr := tar.NewReader(gzr)

	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read tarball entry from %q: %w", src, err)
		}

		// Sanitize the path to prevent directory traversal attacks
		cleanName := filepath.Clean(header.Name)

		// Check for path traversal attempts
		if strings.Contains(cleanName, "..") || filepath.IsAbs(cleanName) {
			return fmt.Errorf("unsafe path in archive: %s", header.Name)
		}

		// Ensure the target path is within the destination directory
		target := filepath.Join(dest, cleanName)
		if !strings.HasPrefix(target, filepath.Clean(dest)+string(os.PathSeparator)) && target != filepath.Clean(dest) {
			return fmt.Errorf("path escapes destination directory: %s", header.Name)
		}

		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0755); err != nil {
				return fmt.Errorf("create archive directory %q: %w", target, err)
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				return fmt.Errorf("create parent directory for archive file %q: %w", target, err)
			}

			out, err := os.OpenFile(target, os.O_CREATE|os.O_RDWR, os.FileMode(header.Mode))
			if err != nil {
				return fmt.Errorf("open archive target file %q: %w", target, err)
			}

			if _, err := io.Copy(out, tr); err != nil {
				if closeErr := out.Close(); closeErr != nil {
					return errors.Join(
						fmt.Errorf("write archive file %q: %w", target, err),
						fmt.Errorf("close archive file %q after write failure: %w", target, closeErr),
					)
				}
				return fmt.Errorf("write archive file %q: %w", target, err)
			}
			if closeErr := out.Close(); closeErr != nil {
				return fmt.Errorf("close archive file %q: %w", target, closeErr)
			}
		}
	}

	return nil
}

// serverBinaryPath is the installed server binary that updates and rollbacks
// replace.
func (m *Manager) serverBinaryPath() (string, error) {
	if m.serverBinaryPathFn != nil {
		return m.serverBinaryPathFn()
	}
	return os.Executable()
}

// installedServerPaths returns the installed server binary, empty when it cannot
// be determined, and the directory whose lock guards replacing it.
func (m *Manager) installedServerPaths() (binaryPath, lockDir string) {
	binaryPath, err := m.serverBinaryPath()
	if err != nil {
		binaryPath = ""
	}
	lockDirFn := m.installLockDirFn
	if lockDirFn == nil {
		lockDirFn = resolveInstallLockDir
	}
	return binaryPath, lockDirFn()
}

// createBackup creates a backup of the current installation. The backup only
// gets its final name once it is complete, so an attempt that is stopped or
// runs out of space can neither be offered for rollback nor push an older
// usable backup out of retention. The caller prunes once the update is installed.
func (m *Manager) createBackup(ctx context.Context) (string, error) {
	timestamp := time.Now().Format(updateBackupTimestampLayout)
	if err := m.pruneRetainedUpdateBackups(ctx); err != nil {
		log.Warn().Err(err).Msg("Failed to prune retained update backups before creating a new backup")
	}

	backupBytes, err := m.estimateUpdateBackupBytes()
	if err != nil {
		return "", fmt.Errorf("estimate backup size: %w", err)
	}
	requiredBytes := backupBytes + updateBackupSafetyBytes

	backupRoot, err := selectUpdateRootWithSpace(ctx, managedUpdateBackupRoots(), requiredBytes)
	if err != nil {
		return "", fmt.Errorf("select backup directory: %w", err)
	}

	backupDir := managedUpdateBackupPath(backupRoot, timestamp)
	stagedDir, err := os.MkdirTemp(backupRoot, updateTempDirPrefix+"backup-*")
	if err != nil {
		return "", fmt.Errorf("create backup directory in %q: %w", backupRoot, err)
	}
	defer os.RemoveAll(stagedDir)
	if err := os.Chmod(stagedDir, 0755); err != nil {
		return "", fmt.Errorf("set backup directory permissions: %w", err)
	}

	// Backup important directories
	dirsToBackup := []string{"data", "config"}
	pulseDir := utils.GetInstallDir()

	for _, dir := range dirsToBackup {
		src := filepath.Join(pulseDir, dir)
		dest := filepath.Join(stagedDir, dir)

		if holdsRuntimeData(src) {
			continue
		}
		if _, err := os.Stat(src); err == nil {
			if err := m.copyDirSafe(src, dest); err != nil {
				log.Warn().Str("dir", dir).Err(err).Msg("Failed to backup directory")
				// A restore replaces the whole directory, so a partial copy
				// would delete the files that are missing from it.
				_ = os.RemoveAll(dest)
			}
		}
	}

	// Backup .env file
	envSrc := filepath.Join(pulseDir, ".env")
	if _, err := os.Stat(envSrc); err == nil {
		envDest := filepath.Join(stagedDir, ".env")
		if err := m.copyFileSafe(envSrc, envDest); err != nil {
			log.Warn().Err(err).Msg("Failed to backup .env file")
			_ = os.Remove(envDest)
		}
	}

	if err := backupAgentScripts(pulseDir, stagedDir); err != nil {
		log.Warn().Err(err).Msg("Failed to backup agent scripts")
		_ = os.RemoveAll(filepath.Join(stagedDir, "scripts"))
	}

	// Backup the pulse binary itself. Without it there is nothing to roll back
	// to, so the update must not go ahead.
	binaryPath, err := m.serverBinaryPath()
	if err != nil {
		return "", fmt.Errorf("locate pulse binary: %w", err)
	}
	if err := replaceInstalledFile(binaryPath, filepath.Join(stagedDir, "pulse"), 0755); err != nil {
		return "", fmt.Errorf("back up pulse binary: %w", err)
	}
	log.Info().Str("binary", binaryPath).Msg("Backed up pulse binary")

	// Backup VERSION file if it exists
	versionSrc := filepath.Join(pulseDir, "VERSION")
	if _, err := os.Stat(versionSrc); err == nil {
		versionDest := filepath.Join(stagedDir, "VERSION")
		if err := m.copyFileSafe(versionSrc, versionDest); err != nil {
			log.Warn().Err(err).Msg("Failed to backup VERSION file")
		}
	}

	if err := os.Rename(stagedDir, backupDir); err != nil {
		return "", fmt.Errorf("finish backup %q: %w", backupDir, err)
	}

	return backupDir, nil
}

// discardUnusedBackup removes the backup of an update that was not installed.
// It holds the version that still runs, and repeated attempts would otherwise
// push the backups of earlier versions out of retention. The attempt can have
// replaced agent scripts; while those cannot be put back, the backup stays.
func (m *Manager) discardUnusedBackup(ctx context.Context, eventID, backupDir string) {
	if err := restoreAgentScripts(backupDir, utils.GetInstallDir()); err != nil {
		log.Warn().Err(err).Str("backup", backupDir).Msg("Keeping the backup of an update that was not installed, because its agent scripts could not be put back")
		return
	}
	if err := os.RemoveAll(backupDir); err != nil {
		log.Warn().Err(err).Str("backup", backupDir).Msg("Failed to remove the backup of an update that was not installed")
		return
	}
	m.updateHistoryEntry(ctx, eventID, func(entry *UpdateHistoryEntry) {
		entry.BackupPath = ""
	})
}

// ensureApplyTargetIsNewer rejects update targets at or below the running
// version so a valid-but-older release asset URL cannot silently downgrade.
// Versions that do not parse as semver (development builds) are left to the
// existing URL and channel validation.
func ensureApplyTargetIsNewer(currentVersion, targetVersion string) error {
	current, err := ParseVersion(currentVersion)
	if err != nil {
		return nil
	}
	target, err := ParseVersion(targetVersion)
	if err != nil {
		return nil
	}
	if target.Compare(current) <= 0 {
		return fmt.Errorf("target version %s is not newer than the running version %s; use the update history rollback to return to an earlier version", target.String(), current.String())
	}
	return nil
}

// validateRetainedBackupDir confirms a history-recorded backup path still
// points at an existing managed update backup directory before anything is
// restored from it. The history file is server-owned state, but the path is
// re-checked against the managed backup roots so a corrupted or hand-edited
// history entry cannot direct a restore from an arbitrary filesystem location.
func validateRetainedBackupDir(raw string) (string, error) {
	cleaned := filepath.Clean(strings.TrimSpace(raw))
	managed := false
	for _, root := range managedUpdateBackupRoots() {
		if filepath.Dir(cleaned) != root {
			continue
		}
		if strings.HasPrefix(filepath.Base(cleaned), managedUpdateBackupPrefix(root)) {
			managed = true
			break
		}
	}
	if !managed {
		return "", fmt.Errorf("backup path is not a managed update backup: %s", cleaned)
	}

	info, err := os.Stat(cleaned)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("backup no longer exists on disk: %s", cleaned)
		}
		return "", fmt.Errorf("stat backup directory %q: %w", cleaned, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("backup path is not a directory: %s", cleaned)
	}
	return cleaned, nil
}

// CheckRetainedBackup reports why the backup recorded in Update History cannot
// be restored, for example because it was kept in /tmp and the host restarted.
func CheckRetainedBackup(backupPath string) error {
	_, err := validateRetainedBackupDir(backupPath)
	return err
}

// ErrIncompatibleRollback is returned before a download or restore can put an
// older reader on the active stores. An installation backup is not a snapshot
// of the credentials, encryption keys and history from before data migration.
var ErrIncompatibleRollback = errors.New("Pulse versions before v6 cannot read the current agent tokens or metric history. Restore the earlier installation with its matching data and keys.")

// CheckDataCompatibility covers both retained backups and explicitly requested
// downloads. The version comparison alone permits a downgrade. The data
// boundary does not move with the release currently running.
func CheckDataCompatibility(target string) error {
	version, err := ParseVersion(strings.TrimSpace(target))
	if err == nil && version.Major < 6 {
		return ErrIncompatibleRollback
	}
	return nil
}

// RollbackToBackup restores the retained backup recorded on an update history
// entry, records the rollback as its own history entry, and restarts through
// the same exit-for-systemd path as ApplyUpdate. It is a purely local
// restore: no release download, broker call, or edition gate is involved, so
// it behaves identically on community and Pro binaries.
func (m *Manager) RollbackToBackup(ctx context.Context, req RollbackRequest) error {
	if m.history == nil {
		return fmt.Errorf("update history is not available")
	}
	eventID := strings.TrimSpace(req.EventID)
	if eventID == "" {
		return fmt.Errorf("event ID is required")
	}

	source, err := m.history.GetEntry(eventID)
	if err != nil {
		return fmt.Errorf("update history entry not found: %s", eventID)
	}
	if strings.TrimSpace(source.BackupPath) == "" {
		return fmt.Errorf("no retained backup for this update; it may have been pruned by backup retention")
	}
	if err := CheckDataCompatibility(source.VersionFrom); err != nil {
		return err
	}
	backupDir, err := validateRetainedBackupDir(source.BackupPath)
	if err != nil {
		return err
	}

	// Older releases could finish an update whose backup had no server binary.
	// Restoring one would report success and leave the version unchanged.
	if info, err := os.Stat(filepath.Join(backupDir, "pulse")); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("no retained backup can be used for this update: %s does not contain the Pulse server", backupDir)
	}

	currentInfo, _ := GetCurrentVersion()
	if currentInfo.IsDocker {
		return fmt.Errorf("rollback cannot be applied in Docker environment")
	}

	// Rollback and update share the single in-flight slot: restoring a backup
	// while an update is replacing the same files would corrupt both.
	if !m.admitUpdateOperation() {
		return fmt.Errorf("update already in progress")
	}
	// As in ApplyUpdate, stay closed through the shutdown once a restart is
	// coming, or a second rollback could start in the seconds before it.
	keepOperationLocked := false
	defer func() {
		if !keepOperationLocked {
			m.releaseUpdateOperation()
		}
	}()
	restartFn := m.gracefulRestartFn()

	lockDirFn := m.installLockDirFn
	if lockDirFn == nil {
		lockDirFn = resolveInstallLockDir
	}
	unlockInstallDir, lockErr := acquireInstallDirLock(lockDirFn())
	if lockErr != nil {
		return lockErr
	}
	defer func() {
		if !keepOperationLocked {
			unlockInstallDir()
		}
	}()

	initiatedBy := req.InitiatedBy
	if initiatedBy == "" {
		initiatedBy = InitiatedByUser
	}
	initiatedVia := req.InitiatedVia
	if initiatedVia == "" {
		initiatedVia = InitiatedViaAPI
	}

	m.updateStatus("restoring", 20, fmt.Sprintf("Restoring Pulse %s from backup...", source.VersionFrom))

	start := time.Now()
	rollbackEventID := m.createHistoryEntry(ctx, UpdateHistoryEntry{
		Action:         "rollback",
		Channel:        source.Channel,
		VersionFrom:    currentInfo.Version,
		VersionTo:      source.VersionFrom,
		DeploymentType: currentInfo.DeploymentType,
		InitiatedBy:    initiatedBy,
		InitiatedVia:   initiatedVia,
		Status:         StatusInProgress,
		BackupPath:     backupDir,
		RelatedEventID: source.EventID,
	})

	var runErr error
	defer func() {
		if runErr != nil {
			m.completeHistoryEntry(ctx, rollbackEventID, StatusFailed, start, runErr)
		}
	}()

	if err := m.verifyBackupBinary(ctx, backupDir, source.VersionFrom); err != nil {
		m.updateStatus("error", 20, "Backup cannot be restored", err)
		runErr = err
		return err
	}

	if err := m.restoreBackup(backupDir, currentInfo.Version, source.VersionFrom); err != nil {
		restoreErr := fmt.Errorf("failed to restore backup: %w", err)
		m.updateStatus("error", 40, "Failed to restore backup", restoreErr)
		runErr = restoreErr
		return restoreErr
	}

	// The update this backup predates is no longer the running install.
	m.updateHistoryEntry(ctx, eventID, func(entry *UpdateHistoryEntry) {
		entry.Status = StatusRolledBack
	})

	keepOperationLocked = !dockerUpdatesAllowed()
	m.settleAndRestart(ctx, rollbackEventID, start, "rollback", restartFn)

	m.updateStatus("completed", 100, "Rollback completed, restarting...")
	return nil
}

// verifyBackupBinary confirms that a backup can actually return the install to
// the version it is offered for, before any installed file is touched. It runs a
// copy beside the installed server: the data directory holding the backup can
// be mounted noexec.
func (m *Manager) verifyBackupBinary(ctx context.Context, backupDir, version string) error {
	expected, _, _ := strings.Cut(version, "+")
	if _, err := ParseVersion(expected); err != nil {
		expected = "" // Still check the data format the executable reports.
	}
	binaryPath, err := m.serverBinaryPath()
	if err != nil {
		return fmt.Errorf("locate pulse binary: %w", err)
	}
	// A copy left by a killed process is removed at the next start.
	probe := binaryPath + ".restored"
	defer os.Remove(probe)
	if err := replaceInstalledFile(filepath.Join(backupDir, "pulse"), probe, 0755); err != nil {
		return fmt.Errorf("the backup of Pulse %s could not be checked, so nothing was changed: %w", version, err)
	}
	if err := selfTestNewBinary(ctx, probe, backupDir, expected); err != nil {
		if errors.Is(err, ErrIncompatibleRollback) {
			return err
		}
		return fmt.Errorf("the backup of Pulse %s is damaged, so nothing was changed: %w", version, err)
	}
	return nil
}

// restoreBackup replaces the installed server, which is at leavingVersion, with
// the one in backupDir, which is at restoredVersion.
func (m *Manager) restoreBackup(backupDir, leavingVersion, restoredVersion string) (err error) {
	pulseDir := utils.GetInstallDir()

	// Restore directories. Everything is copied before the first one is
	// touched, and each replaced directory is kept until the server itself is
	// restored: the running version stays installed when a rollback fails, so
	// it must get all of its own files back.
	type stagedDir struct{ name, dest, staged, previous string }
	var dirs []stagedDir
	for _, dir := range []string{"data", "config"} {
		src := filepath.Join(backupDir, dir)
		dest := filepath.Join(pulseDir, dir)

		if holdsRuntimeData(dest) {
			log.Info().Str("dir", dest).Msg("Keeping current Pulse data; only the program is restored")
			continue
		}
		if _, err := os.Stat(src); err != nil {
			continue
		}
		staged := dest + updateStagedFileSuffix
		if err := os.RemoveAll(staged); err != nil {
			return fmt.Errorf("failed to clear staged %s: %w", dir, err)
		}
		defer os.RemoveAll(staged)
		if err := m.copyDirSafe(src, staged); err != nil {
			return fmt.Errorf("failed to restore %s: %w", dir, err)
		}
		dirs = append(dirs, stagedDir{name: dir, dest: dest, staged: staged, previous: dest + ".old"})
	}
	var undo []func()
	defer func() {
		if err != nil {
			for _, putBack := range slices.Backward(undo) {
				putBack()
			}
		}
	}()
	for _, dir := range dirs {
		// Move the existing directory aside instead of emptying it first:
		// a separate mount cannot be moved, and must keep its files.
		if err := os.RemoveAll(dir.previous); err != nil {
			return fmt.Errorf("failed to clear previous %s: %w", dir.name, err)
		}
		if err := os.Rename(dir.dest, dir.previous); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("failed to replace existing %s: %w", dir.name, err)
		}
		undo = append(undo, func() {
			err := os.RemoveAll(dir.dest)
			if err == nil {
				err = os.Rename(dir.previous, dir.dest)
			}
			if err != nil && !os.IsNotExist(err) {
				log.Error().Err(err).Str("path", dir.dest).Str("saved", dir.previous).Msg("Failed to put back directory after a failed restore")
			}
		})
		if err := os.Rename(dir.staged, dir.dest); err != nil {
			return fmt.Errorf("failed to restore %s: %w", dir.name, err)
		}
	}

	// Restore .env
	envSrc := filepath.Join(backupDir, ".env")
	if info, err := os.Stat(envSrc); err == nil {
		if err := replaceInstalledFile(envSrc, filepath.Join(pulseDir, ".env"), info.Mode().Perm()); err != nil {
			return fmt.Errorf("failed to restore .env: %w", err)
		}
	}

	// Restore the pulse binary
	binaryPath, err := m.serverBinaryPath()
	if err != nil {
		return fmt.Errorf("locate pulse binary: %w", err)
	}
	if err := replaceInstalledFile(filepath.Join(backupDir, "pulse"), binaryPath, 0755); err != nil {
		return fmt.Errorf("failed to restore pulse binary: %w", err)
	}
	syncDirectory(filepath.Dir(binaryPath))
	log.Info().Str("binary", binaryPath).Msg("Restored pulse binary")
	for _, dir := range dirs {
		if err := os.RemoveAll(dir.previous); err != nil {
			log.Warn().Err(err).Str("path", dir.previous).Msg("Failed to remove replaced directory")
		}
	}

	// Restore VERSION file if it exists in backup
	versionSrc := filepath.Join(backupDir, "VERSION")
	if _, err := os.Stat(versionSrc); err == nil {
		versionDest := filepath.Join(pulseDir, "VERSION")
		if err := replaceInstalledFile(versionSrc, versionDest, 0644); err != nil {
			log.Warn().Err(err).Msg("Failed to restore VERSION file")
		}
	}

	// Last, so that a server which could not be restored keeps its own agents.
	restoreAgentFiles(backupDir, pulseDir, leavingVersion, restoredVersion)

	return nil
}

// locateExtractedPulseBinary finds the pulse binary inside an extracted
// update, checking both the legacy root layout and the bin/ layout.
func locateExtractedPulseBinary(extractDir string) (string, error) {
	pulseBinary := filepath.Join(extractDir, "pulse")
	if _, err := os.Stat(pulseBinary); err == nil {
		return pulseBinary, nil
	}
	pulseBinary = filepath.Join(extractDir, "bin", "pulse")
	if _, err := os.Stat(pulseBinary); err != nil {
		return "", fmt.Errorf("pulse binary not found in extract (checked both / and /bin/): %w", err)
	}
	return pulseBinary, nil
}

// stageServerUpdate runs under the installation lock. Validation sees the
// archive's VERSION file but executes the copy on the installation mount.
func (m *Manager) stageServerUpdate(ctx context.Context, candidate, extractDir, expectedVersion string, requirePro bool) (*stagedFile, error) {
	binaryPath, err := m.serverBinaryPath()
	if err != nil {
		return nil, fmt.Errorf("locate pulse binary: %w", err)
	}
	file, err := stageInstalledFile(candidate, binaryPath, 0755)
	if err != nil {
		return nil, fmt.Errorf("stage pulse binary: %w", err)
	}
	if err := selfTestNewBinaryWithOptions(ctx, file.path, extractDir, expectedVersion, requirePro); err != nil {
		file.discard()
		return nil, err
	}
	return file, nil
}

// applyUpdateFiles publishes the verified copy last. Until then the old
// version is still installed, so an attempt that stops part way can be repeated.
func applyUpdateFiles(extractDir string, server *stagedFile) error {
	binaryPath := server.dest
	installRoot := utils.GetInstallDir()
	if err := deployAgentFiles(extractDir, installRoot); err != nil {
		return err
	}

	// The frontend is embedded in the binary, so nothing else has to change
	// together with it.
	if err := server.install(); err != nil {
		return fmt.Errorf("failed to replace pulse binary: %w", err)
	}
	syncDirectory(filepath.Dir(binaryPath))

	// Copy VERSION file if it exists (to both locations for compatibility)
	versionSrc := filepath.Join(extractDir, "VERSION")
	if _, err := os.Stat(versionSrc); err == nil {
		if err := replaceInstalledFile(versionSrc, filepath.Join(installRoot, "VERSION"), 0644); err != nil {
			log.Debug().Err(err).Str("installRoot", installRoot).Msg("Failed to copy VERSION to the install directory")
		}
		if err := replaceInstalledFile(versionSrc, filepath.Join(filepath.Dir(binaryPath), "VERSION"), 0644); err != nil {
			log.Warn().Err(err).Msg("Failed to copy VERSION file")
		}
	}

	return nil
}

// updateStatus updates the current status
//
// Only the admitted apply or rollback calls this. Update checks publish
// through publishCheckStatus so they can never overwrite an operation's
// progress or terminal status.
func (m *Manager) updateStatus(status string, progress int, message string, err ...error) {
	m.publishStatus(newUpdateStatus(status, progress, message, err...))

	if delay := statusDelayForStage(status); delay > 0 {
		time.Sleep(delay)
	}
}

func newUpdateStatus(status string, progress int, message string, err ...error) UpdateStatus {
	next := UpdateStatus{
		Status:    status,
		Progress:  progress,
		Message:   message,
		UpdatedAt: time.Now().Format(time.RFC3339),
	}
	// If error provided, sanitize and add to status
	if len(err) > 0 && err[0] != nil {
		next.Error = sanitizeError(err[0])
	}
	return next
}

// publishStatus stores next as the current status and hands it to the
// progress channel and the SSE broadcaster. Both hand-offs are non-blocking,
// so callers may hold updateMu across it. Lock order: updateMu (check
// publication only), then statusMu, then lifecycleMu, then progressMu, then
// the broadcaster's own locks. Nothing that holds any of the later locks
// acquires updateMu.
func (m *Manager) publishStatus(next UpdateStatus) {
	m.statusMu.Lock()
	m.status = next
	m.statusMu.Unlock()

	m.lifecycleMu.RLock()
	defer m.lifecycleMu.RUnlock()
	if m.closed {
		return
	}
	// Send to progress channel (non-blocking) for WebSocket compatibility
	m.progressMu.RLock()
	if !m.closed {
		select {
		case m.progressChan <- next:
		default:
		}
	}
	m.progressMu.RUnlock()

	// Broadcast to SSE clients
	if m.sseBroadcast != nil {
		m.sseBroadcast.Broadcast(next)
	}
}

// admitUpdateOperation claims the single apply/rollback slot. Advancing the
// operation generation in the same critical section revokes status
// publication for every update check already running, so none of them can
// replace this operation's progress or terminal status, including a check
// that returns after the operation has ended.
func (m *Manager) admitUpdateOperation() bool {
	m.updateMu.Lock()
	defer m.updateMu.Unlock()
	if m.updateInFlight {
		return false
	}
	m.updateInFlight = true
	m.operationGeneration++
	return true
}

func (m *Manager) releaseUpdateOperation() {
	m.updateMu.Lock()
	m.updateInFlight = false
	m.updateMu.Unlock()
}

// updateCheckStatusTicket records whether an update check may publish
// progress statuses. It is captured once, when the check starts.
type updateCheckStatusTicket struct {
	generation uint64
	eligible   bool
}

// beginUpdateCheckStatus captures the check's status eligibility. A check
// that starts while an apply or rollback is in flight is never eligible; a
// check that starts while idle stays eligible only until the next admission.
func (m *Manager) beginUpdateCheckStatus() updateCheckStatusTicket {
	m.updateMu.Lock()
	defer m.updateMu.Unlock()
	return updateCheckStatusTicket{
		generation: m.operationGeneration,
		eligible:   !m.updateInFlight,
	}
}

// publishCheckStatus publishes an update-check status only while the check is
// still eligible. The eligibility test, the status write and both
// non-blocking hand-offs happen under updateMu, so an admission either
// completes after the whole publication (and its own statuses follow it in
// every feed) or makes the check ineligible before anything is written.
// Check results, the check cache and check observations are unaffected.
func (m *Manager) publishCheckStatus(ticket updateCheckStatusTicket, status string, progress int, message string, err ...error) {
	m.updateMu.Lock()
	publish := ticket.eligible && ticket.generation == m.operationGeneration
	if publish {
		m.publishStatus(newUpdateStatus(status, progress, message, err...))
	}
	m.updateMu.Unlock()

	if !publish {
		return
	}
	if delay := statusDelayForStage(status); delay > 0 {
		time.Sleep(delay)
	}
}

// sseHeartbeatInterval keeps idle update streams under common reverse-proxy
// read timeouts (nginx defaults to 60s) during long download stages.
const sseHeartbeatInterval = 15 * time.Second

// sseHeartbeatLoop sends periodic heartbeats to SSE clients
func (m *Manager) sseHeartbeatLoop() {
	defer m.heartbeatWg.Done()

	ticker := time.NewTicker(sseHeartbeatInterval)
	defer ticker.Stop()

	for {
		select {
		case <-m.shutdownCh:
			return
		case <-ticker.C:
			m.lifecycleMu.RLock()
			broadcaster := m.sseBroadcast
			m.lifecycleMu.RUnlock()
			if broadcaster != nil {
				broadcaster.SendHeartbeat()
			}
		}
	}
}

// sanitizeError removes potentially sensitive information from error messages
func sanitizeError(err error) string {
	if err == nil {
		return ""
	}

	errMsg := err.Error()

	// Cap length to prevent extremely long error messages
	maxLen := 500
	if len(errMsg) > maxLen {
		errMsg = errMsg[:maxLen] + "..."
	}

	return errMsg
}

func statusDelayForStage(status string) time.Duration {
	delay := configuredStageDelay()
	if delay == 0 {
		return 0
	}

	switch status {
	case "downloading", "verifying", "extracting", "backing-up", "applying":
		return delay
	default:
		return 0
	}
}

func configuredStageDelay() time.Duration {
	stageDelayOnce.Do(func() {
		value := strings.TrimSpace(os.Getenv("PULSE_UPDATE_STAGE_DELAY_MS"))
		if value == "" {
			return
		}
		ms, err := strconv.Atoi(value)
		if err != nil || ms <= 0 {
			log.Warn().Str("value", value).Msg("Invalid PULSE_UPDATE_STAGE_DELAY_MS, ignoring")
			return
		}
		stageDelayValue = time.Duration(ms) * time.Millisecond
	})

	return stageDelayValue
}

func resolveUpdateDataDir() string {
	return config.ResolveRuntimeDataDir("")
}

// holdsRuntimeData reports whether dir is, contains, or is inside the data
// directory of the running server, or holds a metrics database kept elsewhere
// with PULSE_METRICS_DB_PATH. Such a directory is never part of an update
// snapshot: the snapshot itself is stored in the data directory, so copying it
// would recurse and replacing it would delete live settings, history and the
// snapshot being restored.
func holdsRuntimeData(dir string) bool {
	resolve := func(path string) string {
		if absolute, err := filepath.Abs(path); err == nil {
			path = absolute
		}
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			path = resolved
		}
		return path
	}
	// Compare the directories themselves as well as their names: a bind mount
	// shows the same data under two paths.
	contains := func(parent, child string) bool {
		parentInfo, parentErr := os.Stat(parent)
		for {
			if child == parent {
				return true
			}
			if info, err := os.Stat(child); err == nil && parentErr == nil && os.SameFile(parentInfo, info) {
				return true
			}
			up := filepath.Dir(child)
			if up == child {
				return false
			}
			child = up
		}
	}
	dir, dataDir := resolve(dir), resolve(resolveUpdateDataDir())
	if metricsDB := strings.TrimSpace(os.Getenv("PULSE_METRICS_DB_PATH")); metricsDB != "" &&
		contains(dir, resolve(filepath.Dir(metricsDB))) {
		return true
	}
	return contains(dir, dataDir) || contains(dataDir, dir)
}

// updateTempDirPrefix marks directories that belong to one update attempt and
// mean nothing once it has ended.
const updateTempDirPrefix = "pulse-update-"

type retainedUpdateBackup struct {
	Path    string
	ModTime time.Time
}

func managedUpdateBackupRoots() []string {
	seen := make(map[string]struct{}, 2)
	roots := make([]string, 0, 2)
	for _, root := range []string{resolveUpdateDataDir(), "/tmp"} {
		cleaned := strings.TrimSpace(filepath.Clean(root))
		if cleaned == "" {
			continue
		}
		if _, exists := seen[cleaned]; exists {
			continue
		}
		seen[cleaned] = struct{}{}
		roots = append(roots, cleaned)
	}
	return roots
}

// updateBackupTimestampLayout ends the name of every backup the updater makes.
const updateBackupTimestampLayout = "20060102-150405"

func managedUpdateBackupPath(root string, timestamp string) string {
	cleaned := filepath.Clean(strings.TrimSpace(root))
	if cleaned == "/tmp" {
		return filepath.Join(cleaned, fmt.Sprintf("pulse-backup-%s", timestamp))
	}
	return filepath.Join(cleaned, fmt.Sprintf("backup-%s", timestamp))
}

func managedUpdateBackupPrefix(root string) string {
	if filepath.Clean(strings.TrimSpace(root)) == "/tmp" {
		return "pulse-backup-"
	}
	return "backup-"
}

func managedUpdateTempRoots() []string {
	return []string{resolveUpdateDataDir(), "/tmp", "."}
}

func formatUpdateBytes(bytes int64) string {
	if bytes <= 0 {
		return "0 B"
	}
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	value := float64(bytes)
	unit := units[0]
	for i := 1; i < len(units) && value >= 1024; i++ {
		value /= 1024
		unit = units[i]
	}
	if unit == "B" {
		return fmt.Sprintf("%d %s", bytes, unit)
	}
	return fmt.Sprintf("%.1f %s", value, unit)
}

func resolveDiskUsagePath(path string) string {
	current := filepath.Clean(strings.TrimSpace(path))
	if current == "" {
		return "."
	}
	for {
		if _, err := os.Stat(current); err == nil {
			return current
		}
		parent := filepath.Dir(current)
		if parent == current {
			return current
		}
		current = parent
	}
}

func updatePathFreeBytes(ctx context.Context, path string) (int64, error) {
	freeBytes, _, err := updatePathStorage(ctx, path)
	return freeBytes, err
}

// updatePathStorage reports the free bytes at path and whether the filesystem
// holding it keeps its contents in memory (tmpfs or ramfs). Memory-backed
// space is limited to the memory that can be used without starving the running
// server: a Proxmox LXC's tmpfs reports far more than the container has, and
// filling it stops Pulse answering (#5422).
func updatePathStorage(ctx context.Context, path string) (int64, bool, error) {
	usagePath := resolveDiskUsagePath(path)
	usage, err := updateDiskUsage(ctx, usagePath)
	if err != nil {
		return 0, false, fmt.Errorf("inspect disk usage for %q: %w", usagePath, err)
	}
	freeBytes := int64(usage.Free)
	if !isMemoryBackedFilesystem(usage.Fstype) {
		return freeBytes, false, nil
	}
	memory, err := updateMemoryUsage(ctx)
	if err != nil {
		return 0, true, fmt.Errorf("inspect available memory for %q: %w", usagePath, err)
	}
	// MemAvailable can describe the whole host even under MemoryMax or a
	// container limit. Keep the reserve inside the tightest live budget.
	available := int64(memory.Available)
	if remaining, capped := updateCgroupAvailable(); capped {
		available = min(available, remaining)
	}
	return min(freeBytes, max(0, available-updateMemoryReserveBytes)), true, nil
}

// isMemoryBackedFilesystem reports whether a filesystem type stores file data
// in RAM. A Proxmox LXC's tmpfs /tmp reports the host's memory as free space,
// so staging a release there competes with the running server for the
// container's own memory (#5422).
func isMemoryBackedFilesystem(fstype string) bool {
	switch strings.ToLower(strings.TrimSpace(fstype)) {
	case "tmpfs", "ramfs":
		return true
	default:
		return false
	}
}

func ensureUpdatePathHasFreeSpace(ctx context.Context, path string, requiredBytes int64, activity string) error {
	if requiredBytes <= 0 {
		return nil
	}
	freeBytes, err := updatePathFreeBytes(ctx, path)
	if err != nil {
		return err
	}
	if freeBytes >= requiredBytes {
		return nil
	}
	return fmt.Errorf(
		"%s needs %s free at %s, only %s available",
		activity,
		formatUpdateBytes(requiredBytes),
		resolveDiskUsagePath(path),
		formatUpdateBytes(freeBytes),
	)
}

var errNotEnoughUpdateSpace = errors.New("not enough disk space")

// Only describe downloads belonging to this installation. A server running
// from a source tree must not direct the user to another server's files.
func withUnusedAgentsHint(err error) error {
	if !errors.Is(err, errNotEnoughUpdateSpace) {
		return err
	}
	root, managed := utils.ResolveInstallDir()
	if !managed {
		return err
	}
	current, versionErr := GetCurrentVersion()
	if versionErr != nil {
		return err
	}
	if hint := unusedAgentsHint(root, current.Version); hint != "" {
		return fmt.Errorf("%w. %s", err, hint)
	}
	return err
}

func selectUpdateRootWithSpace(ctx context.Context, candidates []string, requiredBytes int64) (string, error) {
	return selectUpdateRootWithSpaceStrategy(ctx, candidates, requiredBytes, false)
}

func selectLargestUpdateRootWithSpace(ctx context.Context, candidates []string, requiredBytes int64) (string, error) {
	return selectUpdateRootWithSpaceStrategy(ctx, candidates, requiredBytes, true)
}

func selectUpdateRootWithSpaceStrategy(ctx context.Context, candidates []string, requiredBytes int64, preferMostFree bool) (string, error) {
	type insufficientSpaceCandidate struct {
		Path         string
		Free         int64
		MemoryBacked bool
		Err          error
	}

	type fittingCandidate struct {
		Path string
		Free int64
	}

	seen := make(map[string]struct{}, len(candidates))
	failures := make([]insufficientSpaceCandidate, 0, len(candidates))
	// Disk-backed roots always win over memory-backed ones, whatever free
	// space a tmpfs or ramfs reports. A memory-backed root is used only when
	// no disk-backed candidate has room.
	var diskFit, memoryFit *fittingCandidate

	for _, candidate := range candidates {
		cleaned := strings.TrimSpace(filepath.Clean(candidate))
		if cleaned == "" {
			continue
		}
		if _, exists := seen[cleaned]; exists {
			continue
		}
		seen[cleaned] = struct{}{}

		if cleaned != "." {
			if err := os.MkdirAll(cleaned, 0755); err != nil {
				failures = append(failures, insufficientSpaceCandidate{Path: cleaned, Err: err})
				continue
			}
		}

		freeBytes, memoryBacked, err := updatePathStorage(ctx, cleaned)
		if err != nil {
			failures = append(failures, insufficientSpaceCandidate{Path: cleaned, Err: err})
			continue
		}
		if freeBytes >= requiredBytes {
			if !memoryBacked && !preferMostFree {
				return cleaned, nil
			}
			best := &diskFit
			if memoryBacked {
				best = &memoryFit
			}
			if *best == nil || (preferMostFree && freeBytes > (*best).Free) {
				*best = &fittingCandidate{Path: cleaned, Free: freeBytes}
			}
			continue
		}
		failures = append(failures, insufficientSpaceCandidate{Path: cleaned, Free: freeBytes, MemoryBacked: memoryBacked})
	}

	if diskFit != nil {
		return diskFit.Path, nil
	}
	if memoryFit != nil {
		log.Warn().
			Str("path", memoryFit.Path).
			Int64("requiredBytes", requiredBytes).
			Msg("No disk-backed update directory has enough free space; using memory-backed storage, which uses system RAM")
		return memoryFit.Path, nil
	}

	parts := make([]string, 0, len(failures))
	shortfall := false
	for _, failure := range failures {
		path := failure.Path
		if abs, err := filepath.Abs(path); err == nil {
			path = abs
		}
		if failure.Err != nil {
			parts = append(parts, fmt.Sprintf("%s unavailable (%v)", path, failure.Err))
			continue
		}
		shortfall = true
		if failure.MemoryBacked {
			parts = append(parts, fmt.Sprintf("%s uses memory and can spare %s for the update", path, formatUpdateBytes(failure.Free)))
		} else {
			parts = append(parts, fmt.Sprintf("%s has %s free", path, formatUpdateBytes(failure.Free)))
		}
	}
	if len(parts) == 0 {
		return "", fmt.Errorf("no writable update directories available")
	}
	if !shortfall {
		return "", fmt.Errorf("no writable update directories available. %s", strings.Join(parts, ". "))
	}
	return "", fmt.Errorf("Pulse has %w. You need %s free in one location for this step. %s. Free space or expand the server disk, then retry",
		errNotEnoughUpdateSpace, formatUpdateBytes(requiredBytes), strings.Join(parts, ". "))
}

func cleanupStaleUpdateTempDirs(now time.Time) {
	cleanupStaleUpdateTempDirsInRoots(managedUpdateTempRoots(), now, staleUpdateTempDirAge)
}

func cleanupStaleUpdateTempDirsInRoots(roots []string, now time.Time, maxAge time.Duration) {
	if maxAge <= 0 {
		maxAge = time.Hour
	}

	seen := make(map[string]struct{}, len(roots))
	for _, root := range roots {
		cleaned := strings.TrimSpace(filepath.Clean(root))
		if cleaned == "" {
			continue
		}
		if _, exists := seen[cleaned]; exists {
			continue
		}
		seen[cleaned] = struct{}{}

		entries, err := os.ReadDir(cleaned)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() || !strings.HasPrefix(entry.Name(), updateTempDirPrefix) {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				continue
			}
			if now.Sub(info.ModTime()) < maxAge {
				continue
			}
			stalePath := filepath.Join(cleaned, entry.Name())
			if err := os.RemoveAll(stalePath); err != nil {
				log.Warn().Err(err).Str("path", stalePath).Msg("Failed to remove stale update temp directory")
				continue
			}
			log.Info().Str("path", stalePath).Msg("Removed stale update temp directory")
		}
	}
}

func (m *Manager) createUpdateTempDir(ctx context.Context, requiredBytes int64) (string, error) {
	tempRoot, err := selectLargestUpdateRootWithSpace(ctx, managedUpdateTempRoots(), requiredBytes)
	if err != nil {
		return "", err
	}
	tempDir, err := os.MkdirTemp(tempRoot, updateTempDirPrefix+"*")
	if err != nil {
		return "", fmt.Errorf("create temp directory in %q: %w", tempRoot, err)
	}
	return tempDir, nil
}

func (m *Manager) prepareUpdateExtractionDir(ctx context.Context, tempDir string, requiredBytes int64) (string, string, error) {
	err := ensureUpdatePathHasFreeSpace(ctx, tempDir, requiredBytes, "extract update archive")
	if err == nil {
		return filepath.Join(tempDir, "extracted"), "", nil
	}
	fallbackExtractRoot, fallbackErr := m.createUpdateTempDir(ctx, requiredBytes)
	if fallbackErr != nil {
		return "", "", fmt.Errorf("insufficient disk space for update extraction: %w", fallbackErr)
	}
	log.Info().
		Str("downloadTempDir", tempDir).
		Str("extractTempDir", fallbackExtractRoot).
		Int64("requiredBytes", requiredBytes).
		Msg("Using alternate temp root with more free space for update extraction")
	return filepath.Join(fallbackExtractRoot, "extracted"), fallbackExtractRoot, nil
}

func estimatePathCopyBytes(path string) (int64, error) {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return 0, nil
	}
	if !info.IsDir() {
		return info.Size(), nil
	}

	var total int64
	err = filepath.Walk(path, func(current string, currentInfo os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if currentInfo.Mode()&os.ModeSymlink != 0 {
			if currentInfo.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if currentInfo.IsDir() {
			return nil
		}
		total += currentInfo.Size()
		return nil
	})
	if err != nil {
		return 0, err
	}
	return total, nil
}

func (m *Manager) estimateUpdateBackupBytes() (int64, error) {
	pulseDir := utils.GetInstallDir()

	paths := []string{
		filepath.Join(pulseDir, ".env"),
		filepath.Join(pulseDir, "VERSION"),
	}
	for _, script := range agentScripts {
		paths = append(paths, filepath.Join(pulseDir, "scripts", script))
	}
	for _, dir := range []string{"data", "config"} {
		if path := filepath.Join(pulseDir, dir); !holdsRuntimeData(path) {
			paths = append(paths, path)
		}
	}
	if binaryPath, err := m.serverBinaryPath(); err == nil && strings.TrimSpace(binaryPath) != "" {
		paths = append(paths, binaryPath)
	}

	var total int64
	for _, path := range paths {
		size, err := estimatePathCopyBytes(path)
		if err != nil {
			return 0, fmt.Errorf("measure %q: %w", path, err)
		}
		total += size
	}
	return total, nil
}

func estimateTarballExtractBytes(path string) (int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, fmt.Errorf("open tarball %q: %w", path, err)
	}
	defer file.Close()

	gzReader, err := gzip.NewReader(file)
	if err != nil {
		return 0, fmt.Errorf("open gzip reader for %q: %w", path, err)
	}
	defer gzReader.Close()

	tarReader := tar.NewReader(gzReader)
	var total int64
	for {
		header, err := tarReader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, fmt.Errorf("walk tarball %q: %w", path, err)
		}
		switch header.Typeflag {
		case tar.TypeReg, tar.TypeRegA, tar.TypeGNUSparse:
			if header.Size > 0 {
				total += header.Size
			}
		}
	}

	return total, nil
}

func (m *Manager) collectManagedUpdateBackups() ([]retainedUpdateBackup, error) {
	backups := make([]retainedUpdateBackup, 0)
	for _, root := range managedUpdateBackupRoots() {
		entries, err := os.ReadDir(root)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, fmt.Errorf("read backup root %q: %w", root, err)
		}
		prefix := managedUpdateBackupPrefix(root)
		for _, entry := range entries {
			// Only names this updater creates. Anything else in the data
			// directory called backup-something belongs to the user.
			stamp, managed := strings.CutPrefix(entry.Name(), prefix)
			if !entry.IsDir() || !managed {
				continue
			}
			if _, err := time.Parse(updateBackupTimestampLayout, stamp); err != nil {
				continue
			}
			fullPath, err := securityutil.JoinStorageLeaf(root, entry.Name())
			if err != nil {
				log.Debug().Err(err).Str("root", root).Str("entry", entry.Name()).Msg("Skipping invalid update backup leaf")
				continue
			}
			info, err := entry.Info()
			if err != nil {
				continue
			}
			backups = append(backups, retainedUpdateBackup{
				Path:    fullPath,
				ModTime: info.ModTime(),
			})
		}
	}

	sort.Slice(backups, func(i, j int) bool {
		if backups[i].ModTime.Equal(backups[j].ModTime) {
			return backups[i].Path > backups[j].Path
		}
		return backups[i].ModTime.After(backups[j].ModTime)
	})
	return backups, nil
}

func appendRetentionNote(notes string, prunedPath string) string {
	retentionNote := fmt.Sprintf("Rollback backup pruned by retention: %s", prunedPath)
	if strings.Contains(notes, retentionNote) {
		return notes
	}
	trimmed := strings.TrimSpace(notes)
	if trimmed == "" {
		return retentionNote
	}
	return trimmed + "\n" + retentionNote
}

func (m *Manager) clearPrunedBackupHistoryReference(ctx context.Context, prunedPath string) {
	if m.history == nil {
		return
	}

	for _, entry := range m.history.ListEntries(HistoryFilter{}) {
		if filepath.Clean(entry.BackupPath) != filepath.Clean(prunedPath) {
			continue
		}
		if err := m.history.UpdateEntry(ctx, entry.EventID, func(existing *UpdateHistoryEntry) error {
			existing.BackupPath = ""
			existing.Notes = appendRetentionNote(existing.Notes, prunedPath)
			return nil
		}); err != nil {
			log.Warn().
				Err(err).
				Str("event_id", entry.EventID).
				Str("backup", prunedPath).
				Msg("Failed to clear pruned backup reference from update history")
		}
	}
}

func (m *Manager) pruneRetainedUpdateBackups(ctx context.Context) error {
	backups, err := m.collectManagedUpdateBackups()
	if err != nil {
		return err
	}
	if len(backups) <= maxRetainedUpdateBackups {
		return nil
	}

	for _, backup := range backups[maxRetainedUpdateBackups:] {
		if err := os.RemoveAll(backup.Path); err != nil {
			return fmt.Errorf("remove retained backup %q: %w", backup.Path, err)
		}
		m.clearPrunedBackupHistoryReference(ctx, backup.Path)
		log.Info().Str("path", backup.Path).Msg("Pruned retained update backup")
	}
	return nil
}

func (m *Manager) cleanupOldUpdateArtifacts(processStart time.Time) {
	cleanupInterruptedUpdateDirs(processStart)
	if err := m.pruneRetainedUpdateBackups(context.Background()); err != nil {
		log.Debug().Err(err).Msg("Failed to prune retained update backups during startup cleanup")
	}
}

// cleanupInterruptedUpdateDirs removes the staging directories of an update
// that was still running when an earlier process stopped. They hold up to a
// gigabyte, enough to make the next attempt fail on a small disk. The data and
// working directories belong to this server alone, so whatever predates this
// process there is abandoned; /tmp can be shared and keeps the age limit.
func cleanupInterruptedUpdateDirs(processStart time.Time) {
	cleanupStaleUpdateTempDirsInRoots([]string{resolveUpdateDataDir(), "."}, processStart, time.Nanosecond)
	cleanupStaleUpdateTempDirsInRoots([]string{"/tmp"}, processStart, staleUpdateTempDirAge)
}

// cleanupInterruptedFileReplacements removes the staged copy of the one file
// that was being installed when an earlier process stopped.
func cleanupInterruptedFileReplacements(processStart time.Time, binaryPath, lockDir string) {
	if binaryPath == "" {
		return
	}
	unlock, err := acquireInstallDirLock(lockDir)
	if err != nil {
		return // Another updater is working on these files.
	}
	defer unlock()

	// A rollback checks the saved server as ".restored", and releases before
	// v6.12.0 restored through that name.
	stale := []string{binaryPath + updateStagedFileSuffix, binaryPath + ".restored"}
	agents, _ := filepath.Glob(filepath.Join(filepath.Dir(binaryPath), "pulse-agent-*"+updateStagedFileSuffix))
	for _, path := range append(stale, agents...) {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || !info.ModTime().Before(processStart) {
			continue
		}
		if err := os.Remove(path); err != nil {
			log.Debug().Err(err).Str("path", path).Msg("Failed to remove staged file from an interrupted update")
			continue
		}
		log.Info().Str("path", path).Msg("Removed staged file from an interrupted update")
	}
}

// copyFileSafe safely copies a file, skipping symlinks for security
func (m *Manager) copyFileSafe(src, dest string) error {
	// Get file info and check if it's a symlink
	info, err := os.Lstat(src)
	if err != nil {
		return fmt.Errorf("lstat source file %q: %w", src, err)
	}

	// Skip symlinks for security
	if info.Mode()&os.ModeSymlink != 0 {
		log.Warn().Str("file", src).Msg("Skipping symlink during backup/restore")
		return nil
	}

	// Open source file
	srcFile, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("open source file %q: %w", src, err)
	}
	defer func() {
		if closeErr := srcFile.Close(); closeErr != nil {
			log.Warn().Err(closeErr).Str("path", src).Msg("Failed to close source file after copy")
		}
	}()

	// Create destination file with same permissions
	destFile, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode())
	if err != nil {
		return fmt.Errorf("open destination file %q: %w", dest, err)
	}

	// Copy contents
	_, copyErr := io.Copy(destFile, srcFile)
	if err := errors.Join(copyErr, destFile.Close()); err != nil {
		return fmt.Errorf("copy %q to %q: %w", src, dest, err)
	}

	return nil
}

// copyDirSafe recursively copies a directory, skipping symlinks for security.
// It copies as much as it can and reports any file it could not copy.
func (m *Manager) copyDirSafe(src, dest string) error {
	// Get source directory info
	srcInfo, err := os.Stat(src)
	if err != nil {
		return fmt.Errorf("stat source directory %q: %w", src, err)
	}

	// Create destination directory
	if err := os.MkdirAll(dest, srcInfo.Mode()); err != nil {
		return fmt.Errorf("create destination directory %q: %w", dest, err)
	}

	// Read source directory entries
	entries, err := os.ReadDir(src)
	if err != nil {
		return fmt.Errorf("read source directory %q: %w", src, err)
	}

	var copyErr error
	for _, entry := range entries {
		srcPath, err := securityutil.JoinStorageLeaf(src, entry.Name())
		if err != nil {
			log.Warn().Err(err).Str("dir", src).Str("entry", entry.Name()).Msg("Skipping invalid source path during backup/restore")
			continue
		}
		destPath, err := securityutil.JoinStorageLeaf(dest, entry.Name())
		if err != nil {
			log.Warn().Err(err).Str("dir", dest).Str("entry", entry.Name()).Msg("Skipping invalid destination path during backup/restore")
			continue
		}

		// Get file info (using Lstat to detect symlinks)
		info, err := os.Lstat(srcPath)
		if err != nil {
			log.Warn().Str("path", srcPath).Err(err).Msg("Failed to stat file during copy")
			copyErr = errors.Join(copyErr, err)
			continue
		}

		// Skip symlinks for security
		if info.Mode()&os.ModeSymlink != 0 {
			log.Warn().Str("path", srcPath).Msg("Skipping symlink during backup/restore")
			continue
		}

		if entry.IsDir() {
			// Recursively copy subdirectory
			if err := m.copyDirSafe(srcPath, destPath); err != nil {
				return fmt.Errorf("copy subdirectory %q: %w", srcPath, err)
			}
		} else {
			// Copy file
			if err := m.copyFileSafe(srcPath, destPath); err != nil {
				log.Warn().Str("file", srcPath).Err(err).Msg("Failed to copy file")
				copyErr = errors.Join(copyErr, err)
				continue
			}
		}
	}

	return copyErr
}

// isPreV4Installation checks if this is a pre-v4 (Node.js based) installation
func isPreV4Installation() bool {
	// Pulse itself also reads .env files. Look for the legacy runtime
	// in this service's directory, never in a neighbouring installation.
	root := utils.GetInstallDir()
	for _, name := range []string{"package.json", "node_modules", "server.js", "backend", "frontend"} {
		if _, err := os.Stat(filepath.Join(root, name)); err == nil {
			return true
		}
	}
	return false
}
