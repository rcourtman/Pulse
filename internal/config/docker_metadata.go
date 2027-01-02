package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/rs/zerolog/log"
)

// DockerMetadata holds additional metadata for a Docker resource (container/service)
type DockerMetadata struct {
	ID          string   `json:"id"`          // Resource ID (e.g., "hostid:container:containerid" or "hostid:service:serviceid")
	CustomURL   string   `json:"customUrl"`   // Custom URL for the resource
	Description string   `json:"description"` // Optional description
	Tags        []string `json:"tags"`        // Optional tags for categorization
	Notes       []string `json:"notes"`       // User annotations for AI context
}

// DockerHostMetadata holds additional metadata for a Docker host
type DockerHostMetadata struct {
	CustomDisplayName string   `json:"customDisplayName,omitempty"` // User-defined custom display name
	CustomURL         string   `json:"customUrl,omitempty"`         // Custom URL for administration (e.g., Portainer)
	Notes             []string `json:"notes,omitempty"`             // User annotations for AI context
}

func cloneDockerMetadata(meta *DockerMetadata) *DockerMetadata {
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
	return &clone
}

func cloneDockerHostMetadata(meta *DockerHostMetadata) *DockerHostMetadata {
	if meta == nil {
		return nil
	}
	clone := *meta
	if meta.Notes != nil {
		clone.Notes = append([]string{}, meta.Notes...)
	}
	return &clone
}

// dockerMetadataFile represents the on-disk format for Docker metadata
type dockerMetadataFile struct {
	Containers map[string]*DockerMetadata     `json:"containers,omitempty"` // Container/service metadata (legacy: may be top-level)
	Hosts      map[string]*DockerHostMetadata `json:"hosts,omitempty"`      // Host-level metadata
}

// DockerMetadataStore manages Docker resource metadata
type DockerMetadataStore struct {
	mu           sync.RWMutex
	metadata     map[string]*DockerMetadata     // keyed by resource ID (containers/services)
	hostMetadata map[string]*DockerHostMetadata // keyed by host ID
	dataPath     string
	fs           FileSystem
	loadErr      error // the saved file could not be loaded, so nothing may simply replace it
	damaged      bool  // the saved file was read but does not parse
	version      atomic.Uint64
}

// NewDockerMetadataStore creates a new metadata store
func NewDockerMetadataStore(dataPath string, fs FileSystem) *DockerMetadataStore {
	store := &DockerMetadataStore{
		metadata:     make(map[string]*DockerMetadata),
		hostMetadata: make(map[string]*DockerHostMetadata),
		dataPath:     dataPath,
		fs:           fs,
	}

	if store.fs == nil {
		store.fs = defaultFileSystem{}
	}

	// Load existing metadata
	if err := store.Load(); err != nil {
		log.Warn().Err(err).Msg("Failed to load Docker metadata")
	}

	return store
}

// ... Get/GetAll/GetHostMetadata/GetAllHostMetadata/SetHostMetadata/Set/Delete/ReplaceAll ... (unchanged)

// Load reads metadata from disk
func (s *DockerMetadataStore) Load() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadLocked()
}

// ensureLoadedLocked deals with a file that could not be loaded before anything
// is saved over it. It reads the file again in case the cause is gone. One that
// still does not parse is moved aside, because it may hold the links and notes
// people entered. Caller must hold s.mu.
func (s *DockerMetadataStore) ensureLoadedLocked() error {
	if s.loadErr == nil {
		return nil
	}
	err := s.loadLocked()
	if err == nil || !s.damaged {
		return err
	}
	if err := preserveCorruptFile(s.fs, filepath.Join(s.dataPath, "docker_metadata.json")); err != nil {
		return err
	}
	s.loadErr = nil
	return nil
}

func (s *DockerMetadataStore) loadLocked() error {
	s.loadErr, s.damaged = nil, false
	filePath := filepath.Join(s.dataPath, "docker_metadata.json")

	log.Debug().Str("path", filePath).Msg("Loading Docker metadata from disk")

	data, err := readLimitedRegularFileFS(s.fs, filePath, maxDockerMetadataFileSizeBytes)
	if err != nil {
		if os.IsNotExist(err) {
			// File doesn't exist yet, not an error
			log.Debug().Str("path", filePath).Msg("Docker metadata file does not exist yet")
			return nil
		}
		s.loadErr = fmt.Errorf("failed to read metadata file: %w", err)
		return s.loadErr
	}

	// Try to load as versioned format first
	var fileData dockerMetadataFile
	if err := json.Unmarshal(data, &fileData); err != nil {
		return s.damagedFileLocked(fmt.Errorf("failed to unmarshal metadata: %w", err))
	}

	// Check if this is the new format (has "hosts" or "containers" keys)
	if fileData.Hosts != nil || fileData.Containers != nil {
		// New versioned format
		if fileData.Containers != nil {
			s.metadata = fileData.Containers
		} else {
			s.metadata = make(map[string]*DockerMetadata)
		}
		if fileData.Hosts != nil {
			s.hostMetadata = fileData.Hosts
		} else {
			s.hostMetadata = make(map[string]*DockerHostMetadata)
		}
		log.Info().
			Int("containerCount", len(s.metadata)).
			Int("hostCount", len(s.hostMetadata)).
			Msg("Loaded Docker metadata (versioned format)")
	} else {
		// Legacy format: top-level map is container metadata
		var legacy map[string]*DockerMetadata
		if err := json.Unmarshal(data, &legacy); err != nil {
			return s.damagedFileLocked(fmt.Errorf("failed to unmarshal legacy metadata: %w", err))
		}
		if legacy == nil {
			legacy = make(map[string]*DockerMetadata)
		}
		s.metadata = legacy
		s.hostMetadata = make(map[string]*DockerHostMetadata)
		log.Info().
			Int("containerCount", len(s.metadata)).
			Msg("Loaded Docker metadata (legacy format)")
	}

	s.version.Add(1)
	return nil
}

func (s *DockerMetadataStore) damagedFileLocked(err error) error {
	s.loadErr = err
	s.damaged = true
	return err
}

// save writes metadata to disk (must be called with lock held)
func (s *DockerMetadataStore) save() error {
	filePath := filepath.Join(s.dataPath, "docker_metadata.json")

	log.Debug().Str("path", filePath).Msg("Saving Docker metadata to disk")

	// Use versioned format
	fileData := dockerMetadataFile{
		Containers: s.metadata,
		Hosts:      s.hostMetadata,
	}

	data, err := json.Marshal(fileData)
	if err != nil {
		return fmt.Errorf("failed to marshal metadata: %w", err)
	}

	if err := checkMetadataFileSize("docker_metadata.json", data, maxDockerMetadataFileSizeBytes); err != nil {
		return err
	}

	// Restrict metadata persistence to owner-only access.
	if err := s.fs.MkdirAll(s.dataPath, 0o700); err != nil {
		return fmt.Errorf("failed to create data directory: %w", err)
	}

	// Write to temp file first for atomic operation
	tempFile := filePath + ".tmp"
	if err := s.fs.WriteFile(tempFile, data, 0o600); err != nil {
		return fmt.Errorf("failed to write metadata file: %w", err)
	}

	// Rename temp file to actual file (atomic on most systems)
	if err := s.fs.Rename(tempFile, filePath); err != nil {
		return fmt.Errorf("failed to rename metadata file: %w", err)
	}

	s.version.Add(1)
	log.Debug().Str("path", filePath).Int("containers", len(s.metadata)).Int("hosts", len(s.hostMetadata)).Msg("Docker metadata saved successfully")

	return nil
}

// Version returns a monotonically increasing mutation counter for cache validation.
func (s *DockerMetadataStore) Version() uint64 {
	if s == nil {
		return 0
	}
	return s.version.Load()
}

// Get retrieves metadata for a Docker resource
func (s *DockerMetadataStore) Get(resourceID string) *DockerMetadata {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if meta, exists := s.metadata[resourceID]; exists {
		return cloneDockerMetadata(meta)
	}
	return nil
}

// GetAll retrieves all Docker resource metadata
func (s *DockerMetadataStore) GetAll() map[string]*DockerMetadata {
	s.mu.RLock()
	defer s.mu.RUnlock()

	// Return a copy to prevent external modifications
	result := make(map[string]*DockerMetadata)
	for k, v := range s.metadata {
		result[k] = cloneDockerMetadata(v)
	}
	return result
}

// GetHostMetadata retrieves metadata for a Docker host
func (s *DockerMetadataStore) GetHostMetadata(hostID string) *DockerHostMetadata {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if meta, exists := s.hostMetadata[hostID]; exists {
		return cloneDockerHostMetadata(meta)
	}
	return nil
}

// GetAllHostMetadata retrieves all Docker host metadata
func (s *DockerMetadataStore) GetAllHostMetadata() map[string]*DockerHostMetadata {
	s.mu.RLock()
	defer s.mu.RUnlock()

	// Return a copy to prevent external modifications
	result := make(map[string]*DockerHostMetadata)
	for k, v := range s.hostMetadata {
		result[k] = cloneDockerHostMetadata(v)
	}
	return result
}

// SetHostMetadata updates or creates metadata for a Docker host
func (s *DockerMetadataStore) SetHostMetadata(hostID string, meta *DockerHostMetadata) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.ensureLoadedLocked(); err != nil {
		return err
	}
	previous, existed := s.hostMetadata[hostID]

	// If metadata is nil or all fields are empty, delete the entry
	if meta == nil || (meta.CustomDisplayName == "" && meta.CustomURL == "" && len(meta.Notes) == 0) {
		delete(s.hostMetadata, hostID)
	} else {
		s.hostMetadata[hostID] = cloneDockerHostMetadata(meta)
	}

	// Save to disk. A record the file has no room for is not kept in memory
	// either, or every later save would be refused along with it.
	if err := s.save(); err != nil {
		if errors.Is(err, ErrMetadataFileTooLarge) {
			if existed {
				s.hostMetadata[hostID] = previous
			} else {
				delete(s.hostMetadata, hostID)
			}
		}
		return err
	}
	return nil
}

// Set updates or creates metadata for a Docker resource
func (s *DockerMetadataStore) Set(resourceID string, meta *DockerMetadata) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if meta == nil {
		return fmt.Errorf("metadata cannot be nil")
	}

	if err := s.ensureLoadedLocked(); err != nil {
		return err
	}
	clone := cloneDockerMetadata(meta)
	clone.ID = resourceID
	previous, existed := s.metadata[resourceID]
	s.metadata[resourceID] = clone

	// Save to disk. A record the file has no room for is not kept in memory
	// either, or every later save would be refused along with it.
	if err := s.save(); err != nil {
		if errors.Is(err, ErrMetadataFileTooLarge) {
			if existed {
				s.metadata[resourceID] = previous
			} else {
				delete(s.metadata, resourceID)
			}
		}
		return err
	}
	return nil
}

// Delete removes metadata for a Docker resource
func (s *DockerMetadataStore) Delete(resourceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.ensureLoadedLocked(); err != nil {
		return err
	}
	delete(s.metadata, resourceID)

	// Save to disk
	return s.save()
}

// ReplaceAll replaces all metadata entries and persists them to disk.
func (s *DockerMetadataStore) ReplaceAll(metadata map[string]*DockerMetadata) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.ensureLoadedLocked(); err != nil {
		return err
	}
	previous := s.metadata
	s.metadata = make(map[string]*DockerMetadata)

	for resourceID, meta := range metadata {
		if meta == nil {
			continue
		}

		clone := cloneDockerMetadata(meta)
		clone.ID = resourceID
		// Ensure slice copy is not nil to allow JSON marshalling of empty tags
		if clone.Tags == nil {
			clone.Tags = []string{}
		}
		s.metadata[resourceID] = clone
	}

	if err := s.save(); err != nil {
		if errors.Is(err, ErrMetadataFileTooLarge) {
			s.metadata = previous
		}
		return err
	}
	return nil
}

// UpdateAll applies one atomic in-memory container-metadata mutation and
// persists it once while preserving host metadata. Concurrent Set/Delete
// calls cannot be lost between snapshot and replacement.
func (s *DockerMetadataStore) UpdateAll(
	update func(map[string]*DockerMetadata) bool,
) error {
	if update == nil {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.ensureLoadedLocked(); err != nil {
		return err
	}
	working := make(map[string]*DockerMetadata, len(s.metadata))
	for id, meta := range s.metadata {
		if meta == nil {
			continue
		}
		clone := *meta
		if len(meta.Tags) > 0 {
			clone.Tags = append([]string(nil), meta.Tags...)
		}
		if len(meta.Notes) > 0 {
			clone.Notes = append([]string(nil), meta.Notes...)
		}
		working[id] = &clone
	}
	if !update(working) {
		return nil
	}
	for id, meta := range working {
		if meta == nil {
			delete(working, id)
			continue
		}
		meta.ID = id
		if meta.Tags == nil {
			meta.Tags = []string{}
		}
	}

	previous := s.metadata
	s.metadata = working
	if err := s.save(); err != nil {
		s.metadata = previous
		return err
	}
	return nil
}
