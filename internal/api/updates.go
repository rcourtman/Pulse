package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/mockmode"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/updates"
	"github.com/rs/zerolog/log"
)

const applyUpdateStartAckTimeout = 250 * time.Millisecond

// UpdateHandlers handles update-related API requests
type UpdateHandlers struct {
	manager           UpdateManager
	history           *updates.UpdateHistory
	registry          *updates.UpdaterRegistry
	statusRateLimits  map[string]time.Time // IP -> last request time
	statusMu          sync.RWMutex
	getConfig         func(context.Context) *config.Config
	getHostsSnapshot  func(context.Context) []models.Host
	getCurrentVersion func() (*updates.VersionInfo, error)
	now               func() time.Time
}

// UpdateManager defines the interface for update management operations
type UpdateManager interface {
	CheckForUpdatesWithOptions(ctx context.Context, options updates.UpdateCheckOptions) (*updates.UpdateInfo, error)
	ApplyUpdate(ctx context.Context, req updates.ApplyUpdateRequest) error
	RollbackToBackup(ctx context.Context, req updates.RollbackRequest) error
	GetStatus() updates.UpdateStatus
	GetSSECachedStatus() (updates.UpdateStatus, time.Time)
	AddSSEClient(w http.ResponseWriter, clientID string) *updates.SSEClient
	RemoveSSEClient(clientID string)
}

// NewUpdateHandlers creates new update handlers
func NewUpdateHandlers(manager UpdateManager, history *updates.UpdateHistory) *UpdateHandlers {
	return NewUpdateHandlersWithContext(manager, history, context.Background())
}

// NewUpdateHandlersWithContext creates update handlers with a stoppable cleanup loop.
func NewUpdateHandlersWithContext(manager UpdateManager, history *updates.UpdateHistory, cleanupCtx context.Context) *UpdateHandlers {
	if cleanupCtx == nil {
		cleanupCtx = context.Background()
	}

	// Initialize updater registry
	registry := updates.NewUpdaterRegistry()

	// Register adapters
	registry.Register("systemd", updates.NewInstallShAdapter())
	registry.Register("proxmoxve", updates.NewInstallShAdapter())
	registry.Register("docker", updates.NewDockerUpdater())
	registry.Register("aur", updates.NewAURUpdater())
	if mockmode.IsEnabled() || strings.EqualFold(os.Getenv("PULSE_ALLOW_DOCKER_UPDATES"), "true") {
		registry.Register("mock", updates.NewMockUpdater())
	}

	h := &UpdateHandlers{
		manager:           manager,
		history:           history,
		registry:          registry,
		statusRateLimits:  make(map[string]time.Time),
		getCurrentVersion: updates.GetCurrentVersion,
		now:               time.Now,
	}

	// Start periodic cleanup of rate limit map
	go h.cleanupRateLimits(cleanupCtx)

	return h
}

// SetUpdateReadinessSources wires runtime state used to attach an upgrade
// readiness verdict to update plans. Nil callbacks leave plans unchanged.
func (h *UpdateHandlers) SetUpdateReadinessSources(
	getConfig func(context.Context) *config.Config,
	getHostsSnapshot func(context.Context) []models.Host,
) {
	if h == nil {
		return
	}
	h.getConfig = getConfig
	h.getHostsSnapshot = getHostsSnapshot
}

// HandleCheckUpdates handles update check requests
func (h *UpdateHandlers) HandleCheckUpdates(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	ctx := r.Context()

	// Get channel from query parameter if provided
	channel, err := normalizeRequestedUpdateChannel(r.URL.Query().Get("channel"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	force := false
	if raw, present := r.URL.Query()["force"]; present {
		if len(raw) != 1 {
			http.Error(w, "force must be a boolean", http.StatusBadRequest)
			return
		}
		force, err = strconv.ParseBool(raw[0])
		if err != nil {
			http.Error(w, "force must be a boolean", http.StatusBadRequest)
			return
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	info, err := h.manager.CheckForUpdatesWithOptions(ctx, updates.UpdateCheckOptions{Channel: channel, Force: force})
	if err != nil {
		log.Error().Err(err).Msg("Failed to check for updates")
		http.Error(w, updates.UpdateCheckFailureMessage(err), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(info); err != nil {
		log.Error().Err(err).Msg("Failed to encode update info")
	}
}

// releaseNotesProvider is implemented by update managers that can fetch
// release notes for a specific published version.
type releaseNotesProvider interface {
	GetReleaseNotes(ctx context.Context, version string) (*updates.ReleaseNotesInfo, error)
}

type releaseNoteImageProvider interface {
	GetReleaseNoteImage(ctx context.Context, version, name string) ([]byte, error)
}

// HandleGetReleaseNoteImage keeps published screenshots inside Pulse's normal
// authenticated image boundary and pins browser caching to the running version.
func (h *UpdateHandlers) HandleGetReleaseNoteImage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	provider, ok := h.manager.(releaseNoteImageProvider)
	if !ok {
		http.NotFound(w, r)
		return
	}
	version, err := h.getCurrentVersion()
	if err != nil {
		http.Error(w, "Failed to get version info", http.StatusInternalServerError)
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/updates/release-notes/assets/"), "/")
	if version.IsDevelopment || version.IsSourceBuild || len(parts) != 2 || parts[0] != "v"+strings.TrimPrefix(version.Version, "v") {
		http.NotFound(w, r)
		return
	}
	image, err := provider.GetReleaseNoteImage(r.Context(), version.Version, parts[1])
	if err != nil {
		if errors.Is(err, updates.ErrReleaseNotFound) {
			http.NotFound(w, r)
			return
		}
		log.Warn().Err(err).Msg("Failed to fetch release screenshot")
		http.Error(w, "Screenshot unavailable", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=86400, immutable")
	w.Header().Set("Content-Length", strconv.Itoa(len(image)))
	_, _ = w.Write(image)
}

// HandleGetReleaseNotes returns the GitHub release notes for the currently
// running version. Unlike the other update endpoints it is exposed to all
// authenticated users so the UI can show a post-update "What's New" card.
func (h *UpdateHandlers) HandleGetReleaseNotes(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	provider, ok := h.manager.(releaseNotesProvider)
	if !ok {
		http.Error(w, "Release notes not available", http.StatusNotFound)
		return
	}

	versionInfo, err := h.getCurrentVersion()
	if err != nil {
		log.Error().Err(err).Msg("Failed to get version info for release notes")
		http.Error(w, "Failed to get version info", http.StatusInternalServerError)
		return
	}
	if versionInfo.IsDevelopment || versionInfo.IsSourceBuild {
		http.Error(w, "Release notes not available for this build", http.StatusNotFound)
		return
	}

	notes, err := provider.GetReleaseNotes(r.Context(), versionInfo.Version)
	if err != nil {
		if errors.Is(err, updates.ErrReleaseNotFound) {
			http.Error(w, "Release not found", http.StatusNotFound)
			return
		}
		log.Warn().Err(err).Str("version", versionInfo.Version).Msg("Failed to fetch release notes")
		http.Error(w, "Failed to fetch release notes", http.StatusBadGateway)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(notes); err != nil {
		log.Error().Err(err).Msg("Failed to encode release notes")
	}
}

// HandleApplyUpdate handles update application requests
func (h *UpdateHandlers) HandleApplyUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Limit request body to 8KB to prevent memory exhaustion
	r.Body = http.MaxBytesReader(w, r.Body, 8*1024)
	defer r.Body.Close()

	var req struct {
		DownloadURL string `json:"downloadUrl"`
		// AllowDowngrade opts in to installing a target at or below the
		// running version; without it the manager rejects downgrades.
		AllowDowngrade bool `json:"allowDowngrade"`
	}

	if err := decodeStrictJSONBody(r.Body, &req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	req.DownloadURL = strings.TrimSpace(req.DownloadURL)

	if req.DownloadURL == "" {
		http.Error(w, "Download URL is required", http.StatusBadRequest)
		return
	}

	channel, err := normalizeRequestedUpdateChannel(r.URL.Query().Get("channel"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	if h.hasUpdateReadinessSources() {
		targetVersion, err := updates.ValidateApplyTargetVersion(channel, req.DownloadURL)
		if err != nil {
			statusCode, msg := classifyApplyUpdateStartError(err)
			log.Warn().Err(err).Str("download_url", req.DownloadURL).Str("channel", channel).Msg("Update request rejected")
			http.Error(w, msg, statusCode)
			return
		}

		plan, statusCode, msg, err := h.prepareUpdatePlan(r.Context(), targetVersion, channel)
		if err != nil {
			if statusCode >= http.StatusInternalServerError {
				log.Error().Err(err).Str("version", targetVersion).Str("channel", channel).Msg("Failed to prepare update readiness before apply")
			} else {
				log.Warn().Err(err).Str("version", targetVersion).Str("channel", channel).Msg("Update readiness request rejected")
			}
			http.Error(w, msg, statusCode)
			return
		}
		if plan.Readiness != nil && plan.Readiness.Status == updateReadinessBlocked {
			log.Warn().
				Str("version", targetVersion).
				Str("channel", channel).
				Str("summary", plan.Readiness.Summary).
				Msg("Update request blocked by readiness checks")
			http.Error(w, plan.Readiness.Summary, http.StatusConflict)
			return
		}
	}

	applyReq := updates.ApplyUpdateRequest{
		DownloadURL:    req.DownloadURL,
		Channel:        channel,
		InitiatedBy:    updates.InitiatedByUser,
		InitiatedVia:   updates.InitiatedViaUI,
		AllowDowngrade: req.AllowDowngrade,
	}
	result := make(chan error, 1)
	before := h.manager.GetStatus()

	// Start update in background with a new context (not request context which gets canceled)
	go func() {
		result <- h.manager.ApplyUpdate(context.Background(), applyReq)
	}()

	select {
	case err := <-result:
		if err != nil {
			statusCode, msg := classifyApplyUpdateStartError(err)
			if statusCode >= http.StatusInternalServerError {
				msg = applyUpdateFailureReason(before, h.manager.GetStatus(), msg)
				log.Error().Err(err).Str("download_url", req.DownloadURL).Str("channel", channel).Msg("Failed to start update")
			} else {
				log.Warn().Err(err).Str("download_url", req.DownloadURL).Str("channel", channel).Msg("Update request rejected")
			}
			http.Error(w, msg, statusCode)
			return
		}
	case <-time.After(applyUpdateStartAckTimeout):
	}

	// Return success immediately
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]string{
		"status":  "started",
		"message": "Update process started",
	}); err != nil {
		log.Error().Err(err).Msg("Failed to encode update start response")
	}
}

// proRuntimeSwitcher is implemented by update managers that can move a
// community install with a paid licence onto the Pulse Pro runtime.
type proRuntimeSwitcher interface {
	CheckProRuntimeSwitch(ctx context.Context, channel string) (*updates.ProRuntimeSwitch, error)
	ApplyProRuntimeSwitch(ctx context.Context, channel string, initiatedBy updates.InitiatedBy, initiatedVia updates.InitiatedVia) error
}

// HandleCheckProRuntimeSwitch reports whether this install can switch to the
// Pulse Pro runtime, and how (in place, or with Docker image commands).
func (h *UpdateHandlers) HandleCheckProRuntimeSwitch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	switcher, ok := h.manager.(proRuntimeSwitcher)
	if !ok {
		http.Error(w, "Pulse Pro runtime switch is not supported", http.StatusNotImplemented)
		return
	}
	channel, err := normalizeRequestedUpdateChannel(r.URL.Query().Get("channel"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	result, err := switcher.CheckProRuntimeSwitch(r.Context(), channel)
	if err != nil {
		log.Error().Err(err).Msg("Failed to check the Pulse Pro runtime switch")
		http.Error(w, "Failed to check the Pulse Pro runtime switch", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(result); err != nil {
		log.Error().Err(err).Msg("Failed to encode Pulse Pro runtime switch")
	}
}

// HandleApplyProRuntimeSwitch installs the Pulse Pro runtime over this
// community binary. It re-checks eligibility and runs the same readiness gate
// as an update before starting.
func (h *UpdateHandlers) HandleApplyProRuntimeSwitch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	switcher, ok := h.manager.(proRuntimeSwitcher)
	if !ok {
		http.Error(w, "Pulse Pro runtime switch is not supported", http.StatusNotImplemented)
		return
	}
	channel, err := normalizeRequestedUpdateChannel(r.URL.Query().Get("channel"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	check, err := switcher.CheckProRuntimeSwitch(r.Context(), channel)
	if err != nil {
		log.Error().Err(err).Msg("Failed to check the Pulse Pro runtime switch before apply")
		http.Error(w, "Failed to check the Pulse Pro runtime switch", http.StatusInternalServerError)
		return
	}
	if !check.Available || !check.InstallInPlace {
		log.Warn().Str("reason", check.Reason).Bool("available", check.Available).Msg("Pulse Pro runtime switch refused: no in-place switch offered")
		http.Error(w, "Switching to Pulse Pro is not available for this install right now. Reload the page to check again.", http.StatusConflict)
		return
	}

	if h.hasUpdateReadinessSources() {
		plan, statusCode, msg, err := h.prepareUpdatePlan(r.Context(), check.Version, channel)
		if err != nil {
			log.Warn().Err(err).Str("version", check.Version).Msg("Pulse Pro runtime switch readiness request rejected")
			http.Error(w, msg, statusCode)
			return
		}
		if plan.Readiness != nil && plan.Readiness.Status == updateReadinessBlocked {
			http.Error(w, plan.Readiness.Summary, http.StatusConflict)
			return
		}
	}

	result := make(chan error, 1)
	go func() {
		result <- switcher.ApplyProRuntimeSwitch(context.Background(), channel, updates.InitiatedByUser, updates.InitiatedViaUI)
	}()
	select {
	case err := <-result:
		if err != nil {
			statusCode, msg := classifyApplyUpdateStartError(err)
			log.Warn().Err(err).Str("channel", channel).Msg("Pulse Pro runtime switch rejected")
			http.Error(w, msg, statusCode)
			return
		}
	case <-time.After(applyUpdateStartAckTimeout):
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]string{
		"status":  "started",
		"message": "Pulse Pro runtime switch started",
	}); err != nil {
		log.Error().Err(err).Msg("Failed to encode Pulse Pro runtime switch start response")
	}
}

func decodeStrictJSONBody(body io.Reader, dst any) error {
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}

	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("request body must contain a single JSON object")
	}

	return nil
}

func normalizeRequestedUpdateChannel(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	canonical, ok := config.CanonicalUpdateChannel(trimmed)
	if !ok {
		return "", fmt.Errorf("update channel must be 'stable' or 'rc'")
	}
	return canonical, nil
}

func classifyApplyUpdateStartError(err error) (int, string) {
	errMsg := strings.ToLower(strings.TrimSpace(err.Error()))
	switch {
	case errors.Is(err, updates.ErrIncompatibleRollback):
		return http.StatusConflict, updates.ErrIncompatibleRollback.Error()
	case strings.Contains(errMsg, "already in progress"):
		return http.StatusConflict, "Update already in progress"
	case strings.Contains(errMsg, "download url is required"), strings.Contains(errMsg, "invalid download url"):
		return http.StatusBadRequest, "Invalid download URL"
	case strings.Contains(errMsg, "stable channel cannot install prerelease builds"),
		strings.Contains(errMsg, "not newer than the running version"):
		return http.StatusConflict, err.Error()
	case strings.Contains(errMsg, "cannot be applied in docker environment"),
		strings.Contains(errMsg, "manual migration required"),
		strings.Contains(errMsg, "pulse pro updates need an activated license"),
		strings.Contains(errMsg, "already runs the pulse pro runtime"),
		strings.Contains(errMsg, "cannot be installed in place"),
		strings.Contains(errMsg, "older than this install"):
		return http.StatusConflict, err.Error()
	default:
		return http.StatusInternalServerError, "Failed to start update"
	}
}

// applyUpdateFailureReason names the step an update stopped at, using the
// manager's own status message. That text is fixed and carries no path, URL or
// credential, unlike the error itself. A status the failed attempt did not
// write belongs to an earlier update, so it gives fallback instead.
func applyUpdateFailureReason(before, after updates.UpdateStatus, fallback string) string {
	reason := strings.TrimSpace(after.Message)
	if after == before || after.Status != "error" || reason == "" {
		return fallback
	}
	return reason + ". The Pulse server log has the details."
}

// HandleRollbackUpdate handles rollback requests: it restores the retained
// backup recorded on the selected update history entry.
func (h *UpdateHandlers) HandleRollbackUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Limit request body to 8KB to prevent memory exhaustion
	r.Body = http.MaxBytesReader(w, r.Body, 8*1024)
	defer r.Body.Close()

	var req struct {
		EventID string `json:"eventId"`
	}

	if err := decodeStrictJSONBody(r.Body, &req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	req.EventID = strings.TrimSpace(req.EventID)

	if req.EventID == "" {
		http.Error(w, "Event ID is required", http.StatusBadRequest)
		return
	}

	rollbackReq := updates.RollbackRequest{
		EventID:      req.EventID,
		InitiatedBy:  updates.InitiatedByUser,
		InitiatedVia: updates.InitiatedViaUI,
	}
	result := make(chan error, 1)

	// Start rollback in background with a new context (not request context which gets canceled)
	go func() {
		result <- h.manager.RollbackToBackup(context.Background(), rollbackReq)
	}()

	select {
	case err := <-result:
		if err != nil {
			statusCode, msg := classifyRollbackStartError(err)
			if statusCode >= http.StatusInternalServerError {
				log.Error().Err(err).Str("event_id", req.EventID).Msg("Failed to start rollback")
			} else {
				log.Warn().Err(err).Str("event_id", req.EventID).Msg("Rollback request rejected")
			}
			http.Error(w, msg, statusCode)
			return
		}
	case <-time.After(applyUpdateStartAckTimeout):
	}

	// Return success immediately
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]string{
		"status":  "started",
		"message": "Rollback process started",
	}); err != nil {
		log.Error().Err(err).Msg("Failed to encode rollback start response")
	}
}

func classifyRollbackStartError(err error) (int, string) {
	errMsg := strings.ToLower(strings.TrimSpace(err.Error()))
	switch {
	case errors.Is(err, updates.ErrIncompatibleRollback):
		return http.StatusConflict, updates.ErrIncompatibleRollback.Error()
	case strings.Contains(errMsg, "already in progress"):
		return http.StatusConflict, "Update already in progress"
	case strings.Contains(errMsg, "event id is required"):
		return http.StatusBadRequest, "Event ID is required"
	case strings.Contains(errMsg, "history entry not found"):
		return http.StatusNotFound, "Update history entry not found"
	case strings.Contains(errMsg, "no retained backup"),
		strings.Contains(errMsg, "backup no longer exists"),
		strings.Contains(errMsg, "not a managed update backup"),
		strings.Contains(errMsg, "cannot be applied in docker environment"):
		return http.StatusConflict, err.Error()
	default:
		return http.StatusInternalServerError, "Failed to start rollback"
	}
}

// HandleUpdateStatus handles update status requests with rate limiting
func (h *UpdateHandlers) HandleUpdateStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Extract client IP for rate limiting
	clientIP := GetClientIP(r)

	// Check rate limit (5 seconds minimum between requests per client)
	h.statusMu.Lock()
	lastRequest, exists := h.statusRateLimits[clientIP]
	now := time.Now()

	if exists && now.Sub(lastRequest) < 5*time.Second {
		// Rate limited - return cached status
		h.statusMu.Unlock()

		// Get cached status from SSE broadcaster (more recent than manager status)
		cachedStatus, cacheTime := h.manager.GetSSECachedStatus()

		// Add cache headers
		w.Header().Set("X-Cache", "HIT")
		w.Header().Set("X-Cache-Time", cacheTime.Format(time.RFC3339))
		w.Header().Set("Content-Type", "application/json")

		if err := json.NewEncoder(w).Encode(cachedStatus); err != nil {
			log.Error().Err(err).Msg("Failed to encode cached update status")
		}

		log.Debug().
			Str("client_ip", clientIP).
			Dur("time_since_last", now.Sub(lastRequest)).
			Msg("Update status request rate limited, returning cached status")

		return
	}

	// Update last request time
	h.statusRateLimits[clientIP] = now
	h.statusMu.Unlock()

	// Get fresh status
	status := h.manager.GetStatus()

	w.Header().Set("X-Cache", "MISS")
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(status); err != nil {
		log.Error().Err(err).Msg("Failed to encode update status")
	}
}

// HandleUpdateStream handles Server-Sent Events streaming of update progress
func (h *UpdateHandlers) HandleUpdateStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Set SSE headers. no-transform and X-Accel-Buffering keep reverse
	// proxies (nginx, Cloudflare, compressing ingresses) from buffering or
	// re-encoding the stream: a buffered stream looks exactly like an update
	// that stopped reporting progress. The gzip middleware already skips
	// text/event-stream, so this is the only encoding the stream ever has.
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Set("Access-Control-Allow-Origin", "*")

	// Generate client ID
	clientIP := GetClientIP(r)
	clientID := fmt.Sprintf("%s-%d", clientIP, time.Now().UnixNano())

	// Register client with SSE broadcaster
	client := h.manager.AddSSEClient(w, clientID)
	if client == nil {
		http.Error(w, "Streaming not supported", http.StatusInternalServerError)
		return
	}

	log.Info().
		Str("client_id", clientID).
		Str("client_ip", clientIP).
		Msg("Update progress SSE stream started")

	// AddSSEClient has already written the connection preamble and the
	// current status and flushed them. All further writes go through the
	// broadcaster under the client's lock; writing here as well would race
	// the broadcaster on a ResponseWriter that is not safe for concurrent use.

	// Wait for client disconnect or context cancellation
	select {
	case <-r.Context().Done():
		log.Info().
			Str("client_id", clientID).
			Msg("Update progress SSE stream closed by client")
	case <-client.Done:
		log.Info().
			Str("client_id", clientID).
			Msg("Update progress SSE stream closed by server")
	}

	// Clean up
	h.manager.RemoveSSEClient(clientID)
}

// cleanupRateLimits periodically cleans up old entries from the rate limit map
func (h *UpdateHandlers) cleanupRateLimits(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			h.doCleanupRateLimits(time.Now())
		}
	}
}

func (h *UpdateHandlers) doCleanupRateLimits(now time.Time) {
	h.statusMu.Lock()
	defer h.statusMu.Unlock()

	// Remove entries older than 10 minutes
	for ip, lastTime := range h.statusRateLimits {
		if now.Sub(lastTime) > 10*time.Minute {
			delete(h.statusRateLimits, ip)
		}
	}
}

// HandleGetUpdatePlan returns update plan for current deployment
func (h *UpdateHandlers) HandleGetUpdatePlan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Get version from query
	version := r.URL.Query().Get("version")
	if version == "" {
		http.Error(w, "version parameter required", http.StatusBadRequest)
		return
	}
	channel, err := normalizeRequestedUpdateChannel(r.URL.Query().Get("channel"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	plan, statusCode, msg, err := h.prepareUpdatePlan(r.Context(), version, channel)
	if err != nil {
		if statusCode >= http.StatusInternalServerError {
			log.Error().Err(err).Str("version", version).Str("channel", channel).Msg("Failed to prepare update plan")
		}
		http.Error(w, msg, statusCode)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(plan)
}

func (h *UpdateHandlers) prepareUpdatePlan(ctx context.Context, version string, channel string) (updates.UpdatePlan, int, string, error) {
	versionInfo, err := updates.GetCurrentVersion()
	if err != nil {
		return updates.UpdatePlan{}, http.StatusInternalServerError, "Failed to get version info", err
	}

	updater, err := h.registry.Get(versionInfo.DeploymentType)
	if err != nil {
		if plan, ok := fallbackManualUpdatePlan(versionInfo.DeploymentType, version); ok {
			normalizedPlan := h.attachUpdateReadiness(ctx, version, plan.NormalizeCollections())
			return normalizedPlan, 0, "", nil
		}

		return updates.UpdatePlan{}, http.StatusNotFound, "No updater for deployment type", err
	}

	plan, err := updater.PrepareUpdate(ctx, updates.UpdateRequest{
		Version: version,
		Channel: channel,
	})
	if err != nil {
		return updates.UpdatePlan{}, http.StatusInternalServerError, "Failed to prepare update plan", err
	}

	normalizedPlan := h.attachUpdateReadiness(ctx, version, plan.NormalizeCollections())
	return normalizedPlan, 0, "", nil
}

func (h *UpdateHandlers) attachUpdateReadiness(ctx context.Context, version string, plan updates.UpdatePlan) updates.UpdatePlan {
	if h == nil || h.getConfig == nil || h.getHostsSnapshot == nil {
		return plan
	}
	now := time.Now()
	if h.now != nil {
		now = h.now()
	}
	cfg := h.getConfig(ctx)
	dataDir := ""
	if cfg != nil {
		dataDir = strings.TrimSpace(cfg.DataPath)
		if dataDir == "" {
			dataDir = strings.TrimSpace(cfg.ConfigPath)
		}
	}
	return planWithReadiness(updateReadinessInputs{
		cfg:            cfg,
		hosts:          h.getHostsSnapshot(ctx),
		targetVersion:  version,
		plan:           plan,
		now:            now,
		dockerDataRisk: updates.DockerDataDirRisk(dataDir),
		dataDir:        dataDir,
	})
}

func (h *UpdateHandlers) hasUpdateReadinessSources() bool {
	return h != nil && h.getConfig != nil && h.getHostsSnapshot != nil
}

func fallbackManualUpdatePlan(deploymentType string, version string) (*updates.UpdatePlan, bool) {
	normalized := strings.ToLower(strings.TrimSpace(deploymentType))

	switch normalized {
	case "manual":
		return &updates.UpdatePlan{
			CanAutoUpdate:   false,
			RequiresRoot:    true,
			RollbackSupport: true,
			EstimatedTime:   "5-10 minutes",
			Instructions: []string{
				fmt.Sprintf("Keep Pulse running while you download the signed Pulse %s package for the same edition and architecture.", version),
				"Verify the signature and version before stopping Pulse. If verification fails, keep the current installation.",
				"Preserve the current installation with a consistent backup of its data and keys.",
				"Use the existing service and data paths. Restart Pulse and check the running version, history, alerts and connected agents.",
			},
			Prerequisites: []string{
				"Shell access to the host running Pulse",
				"Permission to replace the current Pulse binary",
				"A backup path for rollback if the upgrade must be reverted",
			},
		}, true
	case "development":
		return &updates.UpdatePlan{
			CanAutoUpdate:   false,
			RequiresRoot:    false,
			RollbackSupport: true,
			EstimatedTime:   "5-10 minutes",
			Instructions: []string{
				fmt.Sprintf("Check out or build Pulse %s in your development workspace.", version),
				"Stop the current development instance.",
				"Restart Pulse with the rebuilt binary or release artifact against the existing data directory.",
			},
			Prerequisites: []string{
				"A local development workspace for Pulse",
				"Build tooling for the target version",
				"A backup of the active data directory before replacing the binary",
			},
		}, true
	case "source":
		return &updates.UpdatePlan{
			CanAutoUpdate:   false,
			RequiresRoot:    false,
			RollbackSupport: true,
			EstimatedTime:   "5-15 minutes",
			Instructions: []string{
				fmt.Sprintf("Pull or check out the source for Pulse %s.", version),
				"Build a new Pulse binary from source.",
				"Stop the current instance, replace the binary, and restart Pulse against the existing data directory.",
			},
			Prerequisites: []string{
				"A clean source checkout of Pulse",
				"Go and frontend build tooling required for your environment",
				"A backup of the current binary and data directory for rollback",
			},
		}, true
	default:
		return nil, false
	}
}

// Eligibility depends on what this server can safely restore, not just what
// happened when the event was recorded. Never persist this view into history.
type updateHistoryResponse struct {
	updates.UpdateHistoryEntry
	RollbackBlockedReason string `json:"rollback_blocked_reason,omitempty"`
}

func describeUpdateHistory(entry updates.UpdateHistoryEntry) updateHistoryResponse {
	response := updateHistoryResponse{UpdateHistoryEntry: entry}
	if entry.Action == "update" && entry.Status == updates.StatusSuccess && entry.BackupPath != "" {
		if err := updates.CheckDataCompatibility(entry.VersionFrom); err != nil {
			response.RollbackBlockedReason = err.Error()
		} else if err := updates.CheckRetainedBackup(entry.BackupPath); err != nil {
			response.RollbackBlockedReason = "The backup for this update is no longer on this server, so it cannot be rolled back here."
		}
	}
	return response
}

// HandleListUpdateHistory returns update history
func (h *UpdateHandlers) HandleListUpdateHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if h.history == nil {
		http.Error(w, "Update history not available", http.StatusServiceUnavailable)
		return
	}

	// Parse query parameters
	filter := updates.HistoryFilter{
		Limit: 50, // Default limit
	}

	if limitStr := r.URL.Query().Get("limit"); limitStr != "" {
		var limit int
		if _, err := fmt.Sscanf(limitStr, "%d", &limit); err == nil && limit > 0 {
			filter.Limit = limit
		}
	}

	if status := r.URL.Query().Get("status"); status != "" {
		filter.Status = updates.UpdateStatusType(status)
	}

	entries := h.history.ListEntries(filter)
	response := make([]updateHistoryResponse, len(entries))
	for i := range entries {
		response[i] = describeUpdateHistory(entries[i])
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}

// HandleGetUpdateHistoryEntry returns a specific update history entry
func (h *UpdateHandlers) HandleGetUpdateHistoryEntry(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if h.history == nil {
		http.Error(w, "Update history not available", http.StatusServiceUnavailable)
		return
	}

	// Get event ID from URL path
	eventID := r.URL.Query().Get("id")
	if eventID == "" {
		http.Error(w, "event ID required", http.StatusBadRequest)
		return
	}

	entry, err := h.history.GetEntry(eventID)
	if err != nil {
		http.Error(w, "Entry not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(describeUpdateHistory(*entry))
}
