package updates

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	"github.com/rs/zerolog/log"
)

// UpdateStatus represents the outcome of an update
type UpdateStatusType string

const (
	StatusInProgress            UpdateStatusType = "in_progress"
	StatusSuccess               UpdateStatusType = "success"
	StatusFailed                UpdateStatusType = "failed"
	StatusRolledBack            UpdateStatusType = "rolled_back"
	StatusCancelled             UpdateStatusType = "cancelled"
	defaultUpdateHistoryDataDir                  = "/var/lib/pulse"
	updateHistoryFileName                        = "update-history.jsonl"
)

// InitiatedBy represents who triggered the update
type InitiatedBy string

const (
	InitiatedByUser InitiatedBy = "user"
	InitiatedByAuto InitiatedBy = "auto"
	InitiatedByAPI  InitiatedBy = "api"
)

// InitiatedVia represents the interface used to trigger the update
type InitiatedVia string

const (
	InitiatedViaUI           InitiatedVia = "ui"
	InitiatedViaAPI          InitiatedVia = "api"
	InitiatedViaCLI          InitiatedVia = "cli"
	InitiatedViaScript       InitiatedVia = "script"
	InitiatedViaWebhook      InitiatedVia = "webhook"
	InitiatedViaProScheduler InitiatedVia = "pro_scheduler"
)

// UpdateHistoryEntry represents a single update event
type UpdateHistoryEntry struct {
	EventID        string           `json:"event_id"`
	Timestamp      time.Time        `json:"timestamp"`
	Action         string           `json:"action"`
	Channel        string           `json:"channel"`
	VersionFrom    string           `json:"version_from"`
	VersionTo      string           `json:"version_to"`
	DeploymentType string           `json:"deployment_type"`
	InitiatedBy    InitiatedBy      `json:"initiated_by"`
	InitiatedVia   InitiatedVia     `json:"initiated_via"`
	Status         UpdateStatusType `json:"status"`
	DurationMs     int64            `json:"duration_ms"`
	BackupPath     string           `json:"backup_path,omitempty"`
	LogPath        string           `json:"log_path,omitempty"`
	Error          *UpdateError     `json:"error,omitempty"`
	DownloadBytes  int64            `json:"download_bytes,omitempty"`
	RelatedEventID string           `json:"related_event_id,omitempty"`
	Notes          string           `json:"notes,omitempty"`
}

// UpdateError represents error information
type UpdateError struct {
	Message string `json:"message"`
	Code    string `json:"code,omitempty"`
	Details string `json:"details,omitempty"`
}

// HistoryFilter represents filters for querying update history
type HistoryFilter struct {
	Status         UpdateStatusType
	Action         string
	DeploymentType string
	Limit          int
}

// UpdateHistory manages the update history log
type UpdateHistory struct {
	logPath  string
	mu       sync.RWMutex
	cache    []UpdateHistoryEntry
	maxCache int
}

func resolveUpdateHistoryLogPath(dataDir string) (string, string, error) {
	normalizedDir := strings.TrimSpace(dataDir)
	if normalizedDir == "" {
		normalizedDir = defaultUpdateHistoryDataDir
	}

	normalizedDir, err := securityutil.NormalizeStorageDir(normalizedDir)
	if err != nil {
		return "", "", fmt.Errorf("normalize update history directory: %w", err)
	}

	logPath, err := securityutil.JoinStorageLeaf(normalizedDir, updateHistoryFileName)
	if err != nil {
		return "", "", fmt.Errorf("resolve update history log path: %w", err)
	}

	return normalizedDir, logPath, nil
}

// NewUpdateHistory creates a new update history manager
func NewUpdateHistory(dataDir string) (*UpdateHistory, error) {
	resolvedDataDir, logPath, err := resolveUpdateHistoryLogPath(dataDir)
	if err != nil {
		return nil, err
	}

	// Ensure directory exists
	if err := os.MkdirAll(resolvedDataDir, 0755); err != nil {
		return nil, fmt.Errorf("create update history data directory %q: %w", resolvedDataDir, err)
	}

	h := &UpdateHistory{
		logPath:  logPath,
		cache:    make([]UpdateHistoryEntry, 0, 100),
		maxCache: 100,
	}

	// Load existing entries into cache
	if err := h.loadCache(); err != nil {
		log.Warn().Err(err).Msg("Failed to load update history cache")
	}

	return h, nil
}

// CreateEntry creates a new update history entry and returns the event ID
func (h *UpdateHistory) CreateEntry(ctx context.Context, entry UpdateHistoryEntry) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	// Generate event ID if not provided
	if entry.EventID == "" {
		entry.EventID = ulid.Make().String()
	}

	// Set timestamp if not provided
	if entry.Timestamp.IsZero() {
		entry.Timestamp = time.Now()
	}

	// Write to file
	if err := h.appendToFile(entry); err != nil {
		return "", fmt.Errorf("failed to write to history file: %w", err)
	}

	// Add to cache
	h.addToCache(entry)

	log.Info().
		Str("event_id", entry.EventID).
		Str("action", string(entry.Action)).
		Str("version_from", entry.VersionFrom).
		Str("version_to", entry.VersionTo).
		Msg("Created update history entry")

	return entry.EventID, nil
}

// UpdateEntry updates an existing entry (used to update status after completion)
func (h *UpdateHistory) UpdateEntry(ctx context.Context, eventID string, updateFn func(*UpdateHistoryEntry) error) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	// Find entry in cache
	var entry *UpdateHistoryEntry
	for i := range h.cache {
		if h.cache[i].EventID == eventID {
			entry = &h.cache[i]
			break
		}
	}

	if entry == nil {
		return fmt.Errorf("entry not found: %s", eventID)
	}

	// Apply update
	if err := updateFn(entry); err != nil {
		return fmt.Errorf("apply update function for history entry %q: %w", eventID, err)
	}

	// Rewrite the entire file (JSONL doesn't support in-place updates)
	// For small files this is acceptable; for large files we'd need a database
	if err := h.rewriteFile(); err != nil {
		return fmt.Errorf("failed to update history file: %w", err)
	}

	log.Info().
		Str("event_id", eventID).
		Str("status", string(entry.Status)).
		Msg("Updated update history entry")

	return nil
}

// GetEntry retrieves a specific entry by ID
func (h *UpdateHistory) GetEntry(eventID string) (*UpdateHistoryEntry, error) {
	h.mu.RLock()
	defer h.mu.RUnlock()

	for i := range h.cache {
		if h.cache[i].EventID == eventID {
			return cloneHistoryEntry(h.cache[i]), nil
		}
	}

	return nil, fmt.Errorf("entry not found: %s", eventID)
}

// ListEntries returns entries matching the filter
func (h *UpdateHistory) ListEntries(filter HistoryFilter) []UpdateHistoryEntry {
	h.mu.RLock()
	defer h.mu.RUnlock()

	result := make([]UpdateHistoryEntry, 0)

	for i := len(h.cache) - 1; i >= 0; i-- {
		entry := h.cache[i]

		// Apply filters
		if filter.Status != "" && entry.Status != filter.Status {
			continue
		}
		if filter.Action != "" && entry.Action != filter.Action {
			continue
		}
		if filter.DeploymentType != "" && entry.DeploymentType != filter.DeploymentType {
			continue
		}

		result = append(result, entry)

		// Check limit
		if filter.Limit > 0 && len(result) >= filter.Limit {
			break
		}
	}

	return result
}

// GetLatestSuccessful returns the most recent successful update
func (h *UpdateHistory) GetLatestSuccessful() (*UpdateHistoryEntry, error) {
	h.mu.RLock()
	defer h.mu.RUnlock()

	for i := len(h.cache) - 1; i >= 0; i-- {
		if h.cache[i].Status == StatusSuccess {
			return cloneHistoryEntry(h.cache[i]), nil
		}
	}

	return nil, fmt.Errorf("no successful updates found")
}

// loadCache loads entries from the JSONL file into memory
func (h *UpdateHistory) loadCache() (err error) {
	file, err := os.Open(h.logPath)
	if err != nil {
		if os.IsNotExist(err) {
			// File doesn't exist yet, that's OK
			return nil
		}
		return fmt.Errorf("open update history file %q: %w", h.logPath, err)
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			wrappedCloseErr := fmt.Errorf("close update history file %q: %w", h.logPath, closeErr)
			if err != nil {
				err = errors.Join(err, wrappedCloseErr)
				return
			}
			err = wrappedCloseErr
		}
	}()

	// An entry may carry the whole output of a failed update, so a line has no
	// length limit: one refused line would lose the entire history.
	reader := bufio.NewReader(file)
	entries := make([]UpdateHistoryEntry, 0)

	for {
		line, readErr := reader.ReadBytes('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return fmt.Errorf("read update history file %q: %w", h.logPath, readErr)
		}
		if line = bytes.TrimSpace(line); len(line) > 0 {
			var entry UpdateHistoryEntry
			if err := json.Unmarshal(line, &entry); err != nil {
				log.Warn().Err(err).Int("bytes", len(line)).Msg("Failed to parse history entry")
			} else {
				entries = append(entries, entry)
			}
		}
		if readErr != nil {
			break
		}
	}

	// Keep only the most recent entries
	if len(entries) > h.maxCache {
		entries = entries[len(entries)-h.maxCache:]
	}

	interrupted := settleInterruptedEntries(entries)
	h.cache = entries

	log.Info().Int("count", len(h.cache)).Msg("Loaded update history cache")
	if interrupted > 0 {
		log.Warn().
			Int("count", interrupted).
			Msg("Update history recorded attempts that stopped before finishing; reporting them as failed")
	}

	return nil
}

// Interrupted attempts. ApplyUpdate and RollbackToBackup record a terminal
// status before they return and before the post-update restart, and this
// history is loaded once per Pulse process, before that process can start an
// attempt of its own. An entry still in_progress at load time was therefore
// left by an earlier process that stopped mid-attempt: an out-of-memory kill
// during extraction, a forced container restart or a host reboot (#5422).
// Reporting it as in progress would claim an updater is still running when
// none is, beside the later attempt that actually finished.
const (
	interruptedEntryErrorCode       = "interrupted"
	interruptedUpdateErrorMessage   = "Pulse stopped before this update finished, so no result was recorded. Check the version Pulse is running now and start the update again if it is still needed."
	interruptedRollbackErrorMessage = "Pulse stopped before this rollback finished, so no result was recorded. Check the version Pulse is running now before trying the rollback again."
)

// settleInterruptedEntries reports in_progress entries loaded from a previous
// process as failed with an interrupted reason, in place. The stored journal
// line is left as written; it is rewritten from the cache only when a later
// entry changes. Entries with any other status are untouched, except that an
// update the next version proves was installed is reported as successful.
func settleInterruptedEntries(entries []UpdateHistoryEntry) int {
	settled := 0
	for i := range entries {
		entry := &entries[i]
		interrupted := entry.Status == StatusFailed && entry.Error != nil && entry.Error.Code == interruptedEntryErrorCode
		if entry.Status != StatusInProgress && !interrupted {
			continue
		}
		if installedWithoutResult(entries, i) {
			entry.Status = StatusSuccess
			entry.Error = nil
			continue
		}
		if interrupted {
			continue
		}
		entry.Status = StatusFailed
		if entry.Error == nil {
			message := interruptedUpdateErrorMessage
			if entry.Action == "rollback" {
				message = interruptedRollbackErrorMessage
			}
			entry.Error = &UpdateError{
				Message: message,
				Code:    interruptedEntryErrorCode,
			}
		}
		settled++
	}
	return settled
}

// installedWithoutResult reports whether the unfinished update at index i was
// installed anyway. Updaters before v6.12.0 scheduled the restart before they
// recorded the result, so a slow disk could lose it. The version that ran next,
// from the following entry or this process, is the evidence. The attempt must
// also have reached its backup, the last step recorded before files change:
// one that stopped earlier was finished by something else.
func installedWithoutResult(entries []UpdateHistoryEntry, i int) bool {
	entry := entries[i]
	if entry.Action != "update" || entry.BackupPath == "" {
		return false
	}
	var ranNext string
	if i+1 < len(entries) {
		ranNext = entries[i+1].VersionFrom
	} else if current, err := GetCurrentVersion(); err == nil {
		ranNext = current.Version
	}
	from, fromErr := ParseVersion(entry.VersionFrom)
	to, toErr := ParseVersion(entry.VersionTo)
	next, nextErr := ParseVersion(ranNext)
	return fromErr == nil && toErr == nil && nextErr == nil &&
		from.Compare(to) != 0 && next.Compare(to) == 0
}

// appendToFile appends an entry to the JSONL file
func (h *UpdateHistory) appendToFile(entry UpdateHistoryEntry) (err error) {
	file, err := os.OpenFile(h.logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return fmt.Errorf("open update history file %q for append: %w", h.logPath, err)
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			wrappedCloseErr := fmt.Errorf("close update history file %q after append: %w", h.logPath, closeErr)
			if err != nil {
				err = errors.Join(err, wrappedCloseErr)
				return
			}
			err = wrappedCloseErr
		}
	}()

	data, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("marshal history entry %q: %w", entry.EventID, err)
	}

	if _, err := file.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("append history entry %q to %q: %w", entry.EventID, h.logPath, err)
	}

	// Sync to disk
	if err := file.Sync(); err != nil {
		return fmt.Errorf("sync update history file %q: %w", h.logPath, err)
	}
	return nil
}

// rewriteFile rewrites the entire history file from cache
func (h *UpdateHistory) rewriteFile() (err error) {
	// Write to temp file first
	tempPath := h.logPath + ".tmp"
	file, err := os.Create(tempPath)
	if err != nil {
		return fmt.Errorf("create temp history file %q: %w", tempPath, err)
	}
	defer func() {
		if file == nil {
			return
		}
		if closeErr := file.Close(); closeErr != nil {
			wrappedCloseErr := fmt.Errorf("close temp history file %q: %w", tempPath, closeErr)
			if err != nil {
				err = errors.Join(err, wrappedCloseErr)
				return
			}
			err = wrappedCloseErr
		}
	}()
	defer func() {
		if err == nil {
			return
		}
		if removeErr := os.Remove(tempPath); removeErr != nil && !os.IsNotExist(removeErr) {
			err = errors.Join(err, fmt.Errorf("remove temp history file %q: %w", tempPath, removeErr))
		}
	}()

	for _, entry := range h.cache {
		data, err := json.Marshal(entry)
		if err != nil {
			return fmt.Errorf("marshal history entry %q: %w", entry.EventID, err)
		}

		if _, err := file.Write(append(data, '\n')); err != nil {
			return fmt.Errorf("write history entry %q to temp file %q: %w", entry.EventID, tempPath, err)
		}
	}

	if err := file.Sync(); err != nil {
		return fmt.Errorf("sync temp history file %q: %w", tempPath, err)
	}

	if closeErr := file.Close(); closeErr != nil {
		return fmt.Errorf("close temp history file %q: %w", tempPath, closeErr)
	}
	file = nil

	// Atomic rename
	if err := os.Rename(tempPath, h.logPath); err != nil {
		return fmt.Errorf("replace history file %q with %q: %w", h.logPath, tempPath, err)
	}
	return nil
}

// addToCache adds an entry to the in-memory cache
func (h *UpdateHistory) addToCache(entry UpdateHistoryEntry) {
	h.cache = append(h.cache, entry)

	// Trim cache if it exceeds max size
	if len(h.cache) > h.maxCache {
		h.cache = h.cache[len(h.cache)-h.maxCache:]
	}
}

func cloneHistoryEntry(entry UpdateHistoryEntry) *UpdateHistoryEntry {
	entryCopy := entry
	if entry.Error != nil {
		errCopy := *entry.Error
		entryCopy.Error = &errCopy
	}
	return &entryCopy
}
