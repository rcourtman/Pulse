package config

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/rs/zerolog/log"
)

// MaxHostSensorHistory bounds how many sensors of one host keep history, so
// the metrics store grows by a fixed number of series per machine.
const MaxHostSensorHistory = 6

// HostSensorPreference is what an operator chose for one native sensor.
type HostSensorPreference struct {
	Name    string `json:"name,omitempty"`    // Operator-chosen name; display only, never used to identify the sensor
	History bool   `json:"history,omitempty"` // Record the sensor's readings in metrics history
}

// HostMetadata holds additional metadata for a host
type HostMetadata struct {
	ID                             string                          `json:"id"`                                       // Host ID
	CustomDisplayName              string                          `json:"customDisplayName,omitempty"`              // Operator-chosen name; display only, never used to identify the host
	CustomURL                      string                          `json:"customUrl"`                                // Custom URL for the host
	Description                    string                          `json:"description"`                              // Optional description
	Tags                           []string                        `json:"tags"`                                     // Optional tags for categorization
	Notes                          []string                        `json:"notes"`                                    // User annotations for AI context
	SensorPreferences              map[string]HostSensorPreference `json:"sensorPreferences,omitempty"`              // Keyed by native sensor ID ("<chip>/<channel>")
	CommandsEnabled                *bool                           `json:"commandsEnabled"`                          // Remote override for AI command execution (nil = use agent default)
	CommandsEnablePendingAuth      bool                            `json:"commandsEnablePendingAuth,omitempty"`      // True while one-shot install-token authorization is in-flight; always withheld until cleared
	CommandsEnablePendingTokenID   string                          `json:"commandsEnablePendingTokenId,omitempty"`   // Token ID bound to the pending install-token enable
	CommandsEnablePendingTokenHash string                          `json:"commandsEnablePendingTokenHash,omitempty"` // Token Hash bound to the pending install-token enable
	SupersededInstallTokenPins     []string                        `json:"supersededInstallTokenPins,omitempty"`     // Credential pins (id:hash) explicitly superseded by an operator policy override
}

// PublicView returns a copy containing ONLY public host metadata fields,
// stripping all internal pending-auth credential verifiers and supersede pins
// before serializing HTTP monitoring responses.
func (m *HostMetadata) PublicView() *HostMetadata {
	if m == nil {
		return nil
	}
	view := &HostMetadata{
		ID:                m.ID,
		CustomDisplayName: m.CustomDisplayName,
		CustomURL:         m.CustomURL,
		Description:       m.Description,
		SensorPreferences: maps.Clone(m.SensorPreferences),
	}
	if m.Tags != nil {
		view.Tags = append([]string{}, m.Tags...)
	}
	if m.Notes != nil {
		view.Notes = append([]string{}, m.Notes...)
	}
	if m.CommandsEnabled != nil {
		if m.CommandsEnablePendingAuth {
			disabled := false
			view.CommandsEnabled = &disabled
		} else {
			val := *m.CommandsEnabled
			view.CommandsEnabled = &val
		}
	}
	return view
}

func cloneHostMetadata(meta *HostMetadata) *HostMetadata {
	if meta == nil {
		return nil
	}

	clone := *meta
	if meta.Tags != nil {
		clone.Tags = append([]string{}, meta.Tags...)
	}
	if meta.Notes != nil {
		clone.Notes = append([]string{}, meta.Notes...)
	}
	clone.SensorPreferences = maps.Clone(meta.SensorPreferences)
	if meta.CommandsEnabled != nil {
		commandsEnabled := *meta.CommandsEnabled
		clone.CommandsEnabled = &commandsEnabled
	}
	if meta.SupersededInstallTokenPins != nil {
		clone.SupersededInstallTokenPins = append([]string{}, meta.SupersededInstallTokenPins...)
	}
	return &clone
}

type hostMetadataDirState struct {
	mu      sync.RWMutex
	version uint64
}

var (
	hostMetadataDirsMu sync.Mutex
	hostMetadataDirs   = make(map[string]*hostMetadataDirState)
)

func getHostMetadataDirState(dataPath string, fs FileSystem) *hostMetadataDirState {
	if _, isDefault := fs.(defaultFileSystem); !isDefault {
		return nil
	}
	clean := registerCanonicalDirKey(dataPath)
	if clean == "" {
		return nil
	}
	hostMetadataDirsMu.Lock()
	defer hostMetadataDirsMu.Unlock()
	st := hostMetadataDirs[clean]
	if st == nil {
		st = &hostMetadataDirState{}
		hostMetadataDirs[clean] = st
	}
	return st
}

// HostMetadataStore manages host metadata. Instances targeting the same data
// directory on the default filesystem share a process-wide directory lock and
// version counter so a retired monitor can never overwrite or undo command
// policy updates persisted by its replacement monitor.
type HostMetadataStore struct {
	mu            sync.RWMutex
	dirState      *hostMetadataDirState
	syncedVersion uint64
	loadErr       error
	metadata      map[string]*HostMetadata // keyed by host ID
	dataPath      string
	fs            FileSystem
	version       atomic.Uint64
}

func decodeHostMetadataJSON(data []byte) (map[string]*HostMetadata, error) {
	var loaded map[string]*HostMetadata
	if err := json.Unmarshal(data, &loaded); err != nil {
		return nil, err
	}
	if loaded == nil {
		return nil, fmt.Errorf("host metadata must be a JSON object")
	}
	for hostID, meta := range loaded {
		if meta == nil {
			return nil, fmt.Errorf("host metadata entry %q must be a JSON object", hostID)
		}
	}
	return loaded, nil
}

func (s *HostMetadataStore) lockWrite() {
	if s.dirState != nil {
		s.dirState.mu.Lock()
	} else {
		s.mu.Lock()
	}
}

func (s *HostMetadataStore) unlockWrite() {
	if s.dirState != nil {
		s.dirState.mu.Unlock()
	} else {
		s.mu.Unlock()
	}
}

// refreshFromDiskLocked reloads host_metadata.json whenever another
// HostMetadataStore instance targeting the same dataPath has persisted a newer
// version. Caller holds lockWrite().
func (s *HostMetadataStore) refreshFromDiskLocked() error {
	if s.loadErr == nil && (s.dirState == nil || s.syncedVersion == s.dirState.version) {
		return nil
	}
	filePath := filepath.Join(s.dataPath, "host_metadata.json")
	data, err := readLimitedRegularFileFS(s.fs, filePath, maxHostMetadataFileSizeBytes)
	if err != nil {
		if os.IsNotExist(err) {
			s.metadata = make(map[string]*HostMetadata)
			s.loadErr = nil
			if s.dirState != nil {
				s.syncedVersion = s.dirState.version
			}
			s.version.Add(1)
			return nil
		}
		s.loadErr = fmt.Errorf("failed to refresh metadata file: %w", err)
		return s.loadErr
	}
	loaded, err := decodeHostMetadataJSON(data)
	if err != nil {
		s.loadErr = fmt.Errorf("failed to unmarshal refreshed metadata: %w", err)
		return s.loadErr
	}
	s.metadata = loaded
	s.loadErr = nil
	if s.dirState != nil {
		s.syncedVersion = s.dirState.version
	}
	s.version.Add(1)
	return nil
}

// NewHostMetadataStore creates a new host metadata store
func NewHostMetadataStore(dataPath string, fs FileSystem) *HostMetadataStore {
	store := &HostMetadataStore{
		metadata: make(map[string]*HostMetadata),
		dataPath: dataPath,
		fs:       fs,
	}

	if store.fs == nil {
		store.fs = defaultFileSystem{}
	}
	store.dirState = getHostMetadataDirState(dataPath, store.fs)

	// Load existing metadata
	if err := store.Load(); err != nil {
		log.Warn().Err(err).Msg("Failed to load host metadata")
	}

	return store
}

// ... Get/Set/Delete/ReplaceAll ... (unchanged except struct definition)

// Load reads metadata from disk
func (s *HostMetadataStore) Load() error {
	s.lockWrite()
	defer s.unlockWrite()

	filePath := filepath.Join(s.dataPath, "host_metadata.json")

	log.Debug().Str("path", filePath).Msg("Loading host metadata from disk")

	// Use configured FS
	data, err := readLimitedRegularFileFS(s.fs, filePath, maxHostMetadataFileSizeBytes)
	if err != nil {
		if os.IsNotExist(err) {
			// File doesn't exist yet, not an error
			s.metadata = make(map[string]*HostMetadata)
			s.loadErr = nil
			if s.dirState != nil {
				s.syncedVersion = s.dirState.version
			}
			s.version.Add(1)
			log.Debug().Str("path", filePath).Msg("Host metadata file does not exist yet")
			return nil
		}
		s.loadErr = fmt.Errorf("failed to read metadata file: %w", err)
		return s.loadErr
	}

	loaded, err := decodeHostMetadataJSON(data)
	if err != nil {
		s.loadErr = fmt.Errorf("failed to unmarshal metadata: %w", err)
		return s.loadErr
	}
	s.metadata = loaded
	s.loadErr = nil
	if s.dirState != nil {
		s.syncedVersion = s.dirState.version
	}
	s.version.Add(1)

	log.Info().
		Int("hostCount", len(s.metadata)).
		Msg("Loaded host metadata")

	return nil
}

// save writes metadata to disk (must be called with lock held). It refuses a
// file above maxBytes, which is never more than Load accepts.
func (s *HostMetadataStore) save(maxBytes int64) error {
	filePath := filepath.Join(s.dataPath, "host_metadata.json")

	log.Debug().Str("path", filePath).Msg("Saving host metadata to disk")

	data, err := json.Marshal(s.metadata)
	if err != nil {
		return fmt.Errorf("failed to marshal metadata: %w", err)
	}

	if err := checkMetadataFileSize("host_metadata.json", data, maxBytes); err != nil {
		return err
	}

	if err := persistMetadataDurable(s.fs, s.dataPath, "host_metadata.json", data); err != nil {
		var syncErr *DurablePublishSyncError
		if errors.As(err, &syncErr) {
			// Rename already published the new file on disk: keep in-memory state
			// aligned with the published file and advance the shared directory
			// version so every other handle refreshes instead of splitting policy.
			s.loadErr = nil
			if s.dirState != nil {
				s.dirState.version++
				s.syncedVersion = s.dirState.version
			}
			s.version.Add(1)
		}
		return err
	}
	s.loadErr = nil
	if s.dirState != nil {
		s.dirState.version++
		s.syncedVersion = s.dirState.version
	}
	s.version.Add(1)

	log.Debug().Str("path", filePath).Int("hosts", len(s.metadata)).Msg("Host metadata saved successfully")

	return nil
}

// Version returns a monotonically increasing mutation counter for cache validation.
func (s *HostMetadataStore) Version() uint64 {
	if s == nil {
		return 0
	}
	return s.version.Load()
}

// Get retrieves metadata for a host
func (s *HostMetadataStore) Get(hostID string) *HostMetadata {
	meta, _ := s.GetChecked(hostID)
	return meta
}

// GetChecked retrieves metadata for a host and returns any disk refresh error
// when another store instance updated host_metadata.json so security-sensitive
// policy callers can fail closed instead of reading stale in-memory state.
func (s *HostMetadataStore) GetChecked(hostID string) (*HostMetadata, error) {
	s.lockWrite()
	defer s.unlockWrite()
	if err := s.refreshFromDiskLocked(); err != nil {
		return nil, err
	}

	if meta, exists := s.metadata[hostID]; exists {
		return cloneHostMetadata(meta), nil
	}
	return nil, nil
}

// GetAll retrieves all host metadata
func (s *HostMetadataStore) GetAll() map[string]*HostMetadata {
	s.lockWrite()
	defer s.unlockWrite()
	_ = s.refreshFromDiskLocked()

	// Return a copy to prevent external modifications
	result := make(map[string]*HostMetadata)
	for k, v := range s.metadata {
		result[k] = cloneHostMetadata(v)
	}
	return result
}

// Set updates or creates metadata for a host. The metadata routes, open to
// every signed-in user, write through it, so it is refused once the file
// would pass maxHostAnnotationsFileSizeBytes. The room above that is kept for
// SetCommandsEnabled.
func (s *HostMetadataStore) Set(hostID string, meta *HostMetadata) error {
	s.lockWrite()
	defer s.unlockWrite()

	if meta == nil {
		return fmt.Errorf("metadata cannot be nil")
	}
	if err := s.refreshFromDiskLocked(); err != nil {
		return err
	}

	clone := cloneHostMetadata(meta)
	clone.ID = hostID
	// Never let an ordinary metadata/annotations save clear an in-flight
	// install-token pending-auth gate or superseded token pins.
	if existing := s.metadata[hostID]; existing != nil {
		if existing.CommandsEnablePendingAuth {
			clone.CommandsEnablePendingAuth = true
			clone.CommandsEnablePendingTokenID = existing.CommandsEnablePendingTokenID
			clone.CommandsEnablePendingTokenHash = existing.CommandsEnablePendingTokenHash
		}
		if len(existing.SupersededInstallTokenPins) > 0 {
			clone.SupersededInstallTokenPins = append([]string{}, existing.SupersededInstallTokenPins...)
		}
	}

	return s.setAndSave(hostID, clone, maxHostAnnotationsFileSizeBytes)
}

// SetCommandsEnabled sets the command policy of a host (nil = use agent
// default) and keeps the rest of its record. It may use the whole file,
// including the room Set leaves free.
func (s *HostMetadataStore) SetCommandsEnabled(hostID string, commandsEnabled *bool) error {
	return s.SetCommandsEnabledPendingAuth(hostID, commandsEnabled, false)
}

// SetCommandsEnabledPendingAuth durably persists CommandsEnabled along with
// whether an install-token enable is still awaiting one-shot authorization
// commit. GetHostAgentConfig withholds CommandsEnabled whenever pendingAuth is
// true, ensuring crash and restart safety in both directions.
func (s *HostMetadataStore) SetCommandsEnabledPendingAuth(hostID string, commandsEnabled *bool, pendingAuth bool) error {
	return s.SetCommandsEnabledPendingAuthForToken(hostID, commandsEnabled, pendingAuth, "", "")
}

// SetCommandsEnabledPendingAuthForToken binds a pending install-token enable to
// the exact credential (tokenID, tokenHash) that initiated it.
func formatInstallTokenPin(tokenID, tokenHash string) string {
	id := strings.TrimSpace(tokenID)
	hash := strings.TrimSpace(tokenHash)
	if id == "" || hash == "" {
		return ""
	}
	return id + ":" + hash
}

func hasSupersededInstallTokenPin(pins []string, pin string) bool {
	if pin == "" {
		return false
	}
	for _, existing := range pins {
		if subtle.ConstantTimeCompare([]byte(existing), []byte(pin)) == 1 {
			return true
		}
	}
	return false
}

func appendSupersededInstallTokenPin(pins []string, pin string) []string {
	if pin == "" || hasSupersededInstallTokenPin(pins, pin) {
		return pins
	}
	// Do not silently evict still-valid unapplied superseded pins; store size
	// is bounded by maxHostMetadataFileSizeBytes.
	return append(pins, pin)
}

func (s *HostMetadataStore) SetCommandsEnabledPendingAuthForToken(hostID string, commandsEnabled *bool, pendingAuth bool, tokenID, tokenHash string) error {
	s.lockWrite()
	defer s.unlockWrite()

	if err := s.refreshFromDiskLocked(); err != nil {
		return err
	}
	clone := cloneHostMetadata(s.metadata[hostID])
	if clone == nil {
		clone = &HostMetadata{}
	}
	clone.ID = hostID
	// High #4: If an operator overrides CommandsEnabled while an install-token
	// enable was pending (including after a crash between Phase 2 and Phase 3),
	// durably record that pending token's pin as superseded so a subsequent
	// report on the unapplied token cannot re-enable commands.
	if !pendingAuth && clone.CommandsEnablePendingAuth {
		if pin := formatInstallTokenPin(clone.CommandsEnablePendingTokenID, clone.CommandsEnablePendingTokenHash); pin != "" {
			clone.SupersededInstallTokenPins = appendSupersededInstallTokenPin(clone.SupersededInstallTokenPins, pin)
		}
	}
	clone.CommandsEnabled = nil
	if commandsEnabled != nil {
		enabled := *commandsEnabled
		clone.CommandsEnabled = &enabled
	}
	clone.CommandsEnablePendingAuth = pendingAuth
	if pendingAuth {
		clone.CommandsEnablePendingTokenID = strings.TrimSpace(tokenID)
		clone.CommandsEnablePendingTokenHash = strings.TrimSpace(tokenHash)
	} else {
		clone.CommandsEnablePendingTokenID = ""
		clone.CommandsEnablePendingTokenHash = ""
	}

	return s.setAndSave(hostID, clone, maxHostMetadataFileSizeBytes)
}

// BeginInstallTokenCommandsEnablePendingAuth atomically verifies that
// (tokenID, tokenHash) has NOT been superseded by an operator override and
// installs the pending command policy under a single lockWrite() transaction
// so an intervening operator disable can never lose to Phase 2.
func (s *HostMetadataStore) BeginInstallTokenCommandsEnablePendingAuth(hostID string, enabled bool, tokenID, tokenHash string) (bool, error) {
	s.lockWrite()
	defer s.unlockWrite()

	if err := s.refreshFromDiskLocked(); err != nil {
		return false, err
	}
	clone := cloneHostMetadata(s.metadata[hostID])
	if clone == nil {
		clone = &HostMetadata{}
	}
	pin := formatInstallTokenPin(tokenID, tokenHash)
	if hasSupersededInstallTokenPin(clone.SupersededInstallTokenPins, pin) {
		return true, nil
	}
	clone.ID = hostID
	val := enabled
	clone.CommandsEnabled = &val
	clone.CommandsEnablePendingAuth = enabled
	if enabled {
		clone.CommandsEnablePendingTokenID = strings.TrimSpace(tokenID)
		clone.CommandsEnablePendingTokenHash = strings.TrimSpace(tokenHash)
	} else {
		clone.CommandsEnablePendingTokenID = ""
		clone.CommandsEnablePendingTokenHash = ""
	}
	if err := s.setAndSave(hostID, clone, maxHostMetadataFileSizeBytes); err != nil {
		return false, err
	}
	return false, nil
}

// IsInstallTokenSuperseded reports whether an operator explicitly superseded
// the given install token's pending command-policy enable for hostID.
func (s *HostMetadataStore) IsInstallTokenSuperseded(hostID, tokenID, tokenHash string) bool {
	pin := formatInstallTokenPin(tokenID, tokenHash)
	if pin == "" {
		return false
	}
	s.lockWrite()
	defer s.unlockWrite()
	if err := s.refreshFromDiskLocked(); err != nil {
		// Fail closed: if current host policy cannot be verified from disk after
		// another monitor updated it, never auto-enable commands from an install token.
		return true
	}
	existing := s.metadata[hostID]
	if existing == nil {
		return false
	}
	return hasSupersededInstallTokenPin(existing.SupersededInstallTokenPins, pin)
}

// FinalizeCommandsEnabledPendingAuth atomically promotes or reverts a pending
// install-token command policy ONLY IF the host still has the matching pending
// credential active. Both stored pins must be non-empty and positively match
// for promotion (enabled=true); an unbound legacy pending record can only be
// resolved fail-closed (enabled=false).
func (s *HostMetadataStore) FinalizeCommandsEnabledPendingAuth(hostID, tokenID, tokenHash string, enabled bool) (bool, error) {
	s.lockWrite()
	defer s.unlockWrite()

	if err := s.refreshFromDiskLocked(); err != nil {
		return false, err
	}
	existing := s.metadata[hostID]
	if existing == nil || !existing.CommandsEnablePendingAuth {
		return false, nil
	}
	storedID := strings.TrimSpace(existing.CommandsEnablePendingTokenID)
	storedHash := strings.TrimSpace(existing.CommandsEnablePendingTokenHash)
	if storedID == "" || storedHash == "" {
		// Medium #2: Unbound/legacy pending record can NEVER be promoted to
		// enabled=true; only fail-closed clearance (enabled=false) is allowed.
		if enabled {
			return false, nil
		}
	} else {
		if storedID != strings.TrimSpace(tokenID) ||
			subtle.ConstantTimeCompare([]byte(storedHash), []byte(strings.TrimSpace(tokenHash))) != 1 {
			return false, nil
		}
	}
	clone := cloneHostMetadata(existing)
	val := enabled
	clone.CommandsEnabled = &val
	clone.CommandsEnablePendingAuth = false
	clone.CommandsEnablePendingTokenID = ""
	clone.CommandsEnablePendingTokenHash = ""
	if err := s.setAndSave(hostID, clone, maxHostMetadataFileSizeBytes); err != nil {
		return false, err
	}
	return true, nil
}

// setAndSave stores one record and saves (must be called with lock held). A
// record the file has no room for is not kept in memory either, or every
// later save would be refused along with it.
func (s *HostMetadataStore) setAndSave(hostID string, meta *HostMetadata, maxBytes int64) error {
	if s.metadata == nil {
		s.metadata = make(map[string]*HostMetadata)
	}
	previous, existed := s.metadata[hostID]
	s.metadata[hostID] = meta

	// Save to disk; roll back in-memory state on any pre-publish save error so a
	// failed persistence write never leaves an unauthorized change active in memory.
	// If rename already published the file and only directory sync failed, keep
	// in-memory state aligned with the published on-disk policy while returning err.
	if err := s.save(maxBytes); err != nil {
		var syncErr *DurablePublishSyncError
		if !errors.As(err, &syncErr) {
			if existed {
				s.metadata[hostID] = previous
			} else {
				delete(s.metadata, hostID)
			}
		}
		return err
	}
	return nil
}

// Delete removes metadata for a host
func (s *HostMetadataStore) Delete(hostID string) error {
	s.lockWrite()
	defer s.unlockWrite()
	if err := s.refreshFromDiskLocked(); err != nil {
		return err
	}

	previous, existed := s.metadata[hostID]
	delete(s.metadata, hostID)

	// Save to disk; roll back in-memory deletion on any pre-publish failure.
	if err := s.save(maxHostMetadataFileSizeBytes); err != nil {
		if !IsDurablePublishSyncError(err) && existed {
			s.metadata[hostID] = previous
		}
		return err
	}
	return nil
}

// SetUserMetadata merges only the user-authored fields (custom URL,
// description, tags, notes and sensor preferences) into a host's record. The command-execution
// override shares the record but belongs to SetCommandsEnabled: a metadata
// edit must never change it, nor restore an old value over a concurrent
// administrator change.
func (s *HostMetadataStore) SetUserMetadata(hostID string, meta *HostMetadata) error {
	s.lockWrite()
	defer s.unlockWrite()

	if meta == nil {
		return fmt.Errorf("metadata cannot be nil")
	}
	if err := s.refreshFromDiskLocked(); err != nil {
		return err
	}

	incoming := cloneHostMetadata(meta)
	stored := cloneHostMetadata(s.metadata[hostID])
	if stored == nil {
		stored = &HostMetadata{}
	}
	stored.ID = hostID
	stored.CustomDisplayName = incoming.CustomDisplayName
	stored.CustomURL = incoming.CustomURL
	stored.Description = incoming.Description
	stored.Tags = incoming.Tags
	stored.Notes = incoming.Notes
	stored.SensorPreferences = incoming.SensorPreferences

	return s.setAndSave(hostID, stored, maxHostAnnotationsFileSizeBytes)
}

// DeleteUserMetadata removes the user-authored metadata for a host. A
// command-execution override and any pending-auth credential binding stored in
// the same record are kept, and any save failure rolls back memory cleanly.
func (s *HostMetadataStore) DeleteUserMetadata(hostID string) error {
	s.lockWrite()
	defer s.unlockWrite()

	if err := s.refreshFromDiskLocked(); err != nil {
		return err
	}
	previous, existed := s.metadata[hostID]
	if stored := cloneHostMetadata(previous); stored != nil && (stored.CommandsEnabled != nil || stored.CommandsEnablePendingAuth || len(stored.SupersededInstallTokenPins) > 0) {
		s.metadata[hostID] = &HostMetadata{
			ID:                             hostID,
			CommandsEnabled:                stored.CommandsEnabled,
			CommandsEnablePendingAuth:      stored.CommandsEnablePendingAuth,
			CommandsEnablePendingTokenID:   stored.CommandsEnablePendingTokenID,
			CommandsEnablePendingTokenHash: stored.CommandsEnablePendingTokenHash,
			SupersededInstallTokenPins:     stored.SupersededInstallTokenPins,
		}
	} else {
		delete(s.metadata, hostID)
	}

	// Save to disk; roll back in-memory state on any pre-publish save error.
	if err := s.save(maxHostMetadataFileSizeBytes); err != nil {
		var syncErr *DurablePublishSyncError
		if !errors.As(err, &syncErr) {
			if existed {
				s.metadata[hostID] = previous
			} else {
				delete(s.metadata, hostID)
			}
		}
		return err
	}
	return nil
}

// ReplaceAll replaces all metadata entries and persists them to disk.
func (s *HostMetadataStore) ReplaceAll(metadata map[string]*HostMetadata) error {
	s.lockWrite()
	defer s.unlockWrite()

	previous := s.metadata
	s.metadata = make(map[string]*HostMetadata)

	for hostID, meta := range metadata {
		if meta == nil {
			continue
		}

		clone := cloneHostMetadata(meta)
		clone.ID = hostID
		// Ensure slice copy is not nil to allow JSON marshalling of empty tags
		if clone.Tags == nil {
			clone.Tags = []string{}
		}
		s.metadata[hostID] = clone
	}

	if err := s.save(maxHostMetadataFileSizeBytes); err != nil {
		if !IsDurablePublishSyncError(err) {
			s.metadata = previous
		}
		return err
	}
	return nil
}
