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
	version      atomic.Uint64
	// loadErr is set while the file on disk could not be read into the maps
	// above. The next save moves that file aside first. Guarded by mu.
	loadErr error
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
	s.loadErr = s.loadLocked()
	return s.loadErr
}

func (s *DockerMetadataStore) loadLocked() error {
	filePath := filepath.Join(s.dataPath, "docker_metadata.json")

	log.Debug().Str("path", filePath).Msg("Loading Docker metadata from disk")

	data, err := readLimitedRegularFileFS(s.fs, filePath, maxDockerMetadataFileSizeBytes)
	if err != nil {
		if os.IsNotExist(err) {
			// File doesn't exist yet, not an error
			log.Debug().Str("path", filePath).Msg("Docker metadata file does not exist yet")
			return nil
		}
		return fmt.Errorf("failed to read metadata file: %w", err)
	}

	// Try to load as versioned format first
	var fileData dockerMetadataFile
	if err := json.Unmarshal(data, &fileData); err != nil {
		return fmt.Errorf("failed to unmarshal metadata: %w", err)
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
		if err := json.Unmarshal(data, &s.metadata); err != nil {
			return fmt.Errorf("failed to unmarshal legacy metadata: %w", err)
		}
		s.hostMetadata = make(map[string]*DockerHostMetadata)
		log.Info().
			Int("containerCount", len(s.metadata)).
			Msg("Loaded Docker metadata (legacy format)")
	}

	s.version.Add(1)
	return nil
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

	// The unread file may still hold the links and notes the operator saved.
	if s.loadErr != nil {
		if err := preserveUnreadableFile(s.fs, filePath); err != nil {
			return fmt.Errorf("preserve unreadable Docker metadata: %w", err)
		}
		s.loadErr = nil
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

	delete(s.metadata, resourceID)

	// Save to disk
	return s.save()
}

// ReplaceAll replaces all metadata entries and persists them to disk.
func (s *DockerMetadataStore) ReplaceAll(metadata map[string]*DockerMetadata) error {
	s.mu.Lock()
	defer s.mu.Unlock()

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
