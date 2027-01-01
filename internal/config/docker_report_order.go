package config

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/logging"
	"github.com/rs/zerolog/log"
)

const (
	dockerReportOrderFileName         = "docker_report_order.json"
	kubernetesReportOwnerFileName     = "kubernetes_report_owners.json"
	maxDockerReportOrderFileSizeBytes = 4 * 1024 * 1024
)

// DockerReportOrderEntry is the compact durable source-order watermark for one
// Docker/Podman reporting host. It is deliberately separate from potentially
// large operator-managed Docker metadata because it is updated every report.
type DockerReportOrderEntry struct {
	HostID           string    `json:"hostId"`
	ObservedAt       time.Time `json:"observedAt,omitempty"`
	LastReceivedAt   time.Time `json:"lastReceivedAt,omitempty"`
	StreamID         string    `json:"streamId,omitempty"`
	Sequence         uint64    `json:"sequence,omitempty"`
	RetiredStreamIDs []string  `json:"retiredStreamIds,omitempty"`
	// The API token that made the last report. It keeps the record after a restart.
	TokenID         string    `json:"tokenId,omitempty"`
	TokenCreatedAt  time.Time `json:"tokenCreatedAt,omitempty"`
	IntervalSeconds int       `json:"intervalSeconds,omitempty"`
	// NetworkCards tell a cloned machine from the one that owns the record.
	NetworkCards []string `json:"networkCards,omitempty"`
	// Name and HostAgents are kept for Kubernetes clusters, so one that is silent
	// since a restart can still alert. HostAgents holds the IDs of the agents on
	// its machines. Without a name Pulse doesn't wait for the cluster.
	Name       string   `json:"name,omitempty"`
	HostAgents []string `json:"hostAgents,omitempty"`
}

// SetOwner records the token behind a report. A report without one has no owner.
func (e *DockerReportOrderEntry) SetOwner(token *APITokenRecord) {
	e.TokenID, e.TokenCreatedAt = "", time.Time{}
	if token != nil {
		e.TokenID, e.TokenCreatedAt = strings.TrimSpace(token.ID), token.CreatedAt.UTC()
	}
}

// DockerReportOrderStore persists Docker report ordering independently from
// telemetry state so delayed buffered reports stay rejected after restart.
type DockerReportOrderStore struct {
	mu       sync.RWMutex
	entries  map[string]DockerReportOrderEntry
	dataPath string
	fileName string
	fs       FileSystem
	loadErr  error
	latest   time.Time
	copy     journalCopy
}

func NewDockerReportOrderStore(dataPath string, fs FileSystem) *DockerReportOrderStore {
	return newReportOrderStore(dataPath, dockerReportOrderFileName, fs)
}

// NewKubernetesReportOwnerStore remembers which token reported each cluster. It
// has its own file because agents choose the IDs of both kinds of record.
func NewKubernetesReportOwnerStore(dataPath string, fs FileSystem) *DockerReportOrderStore {
	return newReportOrderStore(dataPath, kubernetesReportOwnerFileName, fs)
}

func newReportOrderStore(dataPath, fileName string, fs FileSystem) *DockerReportOrderStore {
	store := &DockerReportOrderStore{
		entries:  make(map[string]DockerReportOrderEntry),
		dataPath: dataPath,
		fileName: fileName,
		fs:       fs,
	}
	if store.fs == nil {
		store.fs = defaultFileSystem{}
	}
	if err := store.Load(); err != nil {
		store.loadErr = err
		if logging.FirstWithin(repeatedLoadFailureInterval, filepath.Join(dataPath, fileName)+err.Error()) {
			log.Warn().Err(err).Str("file", fileName).Msg("Failed to load the saved report order")
		}
	}
	return store
}

func normalizeDockerReportOrderEntry(entry DockerReportOrderEntry) (DockerReportOrderEntry, bool) {
	entry.HostID = strings.TrimSpace(entry.HostID)
	if entry.HostID == "" {
		return DockerReportOrderEntry{}, false
	}
	entry.StreamID = strings.TrimSpace(entry.StreamID)
	entry.RetiredStreamIDs = uniqueTrimmedStrings(entry.RetiredStreamIDs...)
	if len(entry.RetiredStreamIDs) > 8 {
		entry.RetiredStreamIDs = append([]string(nil), entry.RetiredStreamIDs[len(entry.RetiredStreamIDs)-8:]...)
	}
	entry.NetworkCards = slices.DeleteFunc(append([]string(nil), entry.NetworkCards...), func(card string) bool { return len(card) > 64 })
	entry.NetworkCards = entry.NetworkCards[:min(len(entry.NetworkCards), 32)]
	if entry.StreamID == "" {
		entry.Sequence = 0
	}
	if !entry.ObservedAt.IsZero() {
		entry.ObservedAt = entry.ObservedAt.UTC()
	}
	if !entry.LastReceivedAt.IsZero() {
		entry.LastReceivedAt = entry.LastReceivedAt.UTC()
	}
	return entry, true
}

func (s *DockerReportOrderStore) LoadError() error {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.loadErr
}

func (s *DockerReportOrderStore) Load() error {
	var entries map[string]DockerReportOrderEntry
	if err := loadJournal(s.fs, s.dataPath, s.fileName, maxDockerReportOrderFileSizeBytes, func(data []byte) error {
		entries = nil
		return json.Unmarshal(data, &entries)
	}); err != nil {
		return err
	}
	normalized := make(map[string]DockerReportOrderEntry, len(entries))
	for hostID, entry := range entries {
		if strings.TrimSpace(entry.HostID) == "" {
			entry.HostID = hostID
		}
		if clean, ok := normalizeDockerReportOrderEntry(entry); ok {
			normalized[clean.HostID] = clean
		}
	}

	s.mu.Lock()
	s.entries = normalized
	s.loadErr = nil
	s.latest = time.Time{}
	for _, entry := range normalized {
		if entry.LastReceivedAt.After(s.latest) {
			s.latest = entry.LastReceivedAt
		}
	}
	s.mu.Unlock()
	return nil
}

// LatestAtLoad is when Pulse last heard any of these records before it started.
func (s *DockerReportOrderStore) LatestAtLoad() time.Time {
	if s == nil {
		return time.Time{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.latest
}

func (s *DockerReportOrderStore) save(changed bool) error {
	data, err := json.Marshal(s.entries)
	if err != nil {
		return fmt.Errorf("failed to marshal Docker report order journal: %w", err)
	}
	if err := checkMetadataFileSize(s.fileName, data, maxDockerReportOrderFileSizeBytes); err != nil {
		return err
	}
	if err := s.copy.save(s.fs, s.dataPath, s.fileName, data, changed); err != nil {
		return err
	}
	return persistMetadata(s.fs, s.dataPath, s.fileName, data)
}

// dockerReportOwnerChanged reports whether two entries differ in more than the
// fields every report advances.
func dockerReportOwnerChanged(previous, next DockerReportOrderEntry) bool {
	for _, entry := range []*DockerReportOrderEntry{&previous, &next} {
		entry.ObservedAt, entry.LastReceivedAt, entry.Sequence = time.Time{}, time.Time{}, 0
	}
	return !reflect.DeepEqual(previous, next)
}

func (s *DockerReportOrderStore) Get(hostID string) (DockerReportOrderEntry, bool) {
	hostID = strings.TrimSpace(hostID)
	if s == nil || hostID == "" {
		return DockerReportOrderEntry{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	entry, ok := s.entries[hostID]
	entry.RetiredStreamIDs = append([]string(nil), entry.RetiredStreamIDs...)
	entry.NetworkCards = append([]string(nil), entry.NetworkCards...)
	entry.HostAgents = append([]string(nil), entry.HostAgents...)
	return entry, ok
}

// Named returns the saved entries that have a name.
func (s *DockerReportOrderStore) Named() []DockerReportOrderEntry {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var named []DockerReportOrderEntry
	for _, entry := range s.entries {
		if entry.Name != "" {
			entry.HostAgents = append([]string(nil), entry.HostAgents...)
			named = append(named, entry)
		}
	}
	return named
}

func (s *DockerReportOrderStore) Upsert(entry DockerReportOrderEntry) error {
	normalized, ok := normalizeDockerReportOrderEntry(entry)
	if !ok {
		return fmt.Errorf("Docker report order entry requires host ID")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries == nil {
		s.entries = make(map[string]DockerReportOrderEntry)
	}
	previous, existed := s.entries[normalized.HostID]
	s.entries[normalized.HostID] = normalized
	if err := s.save(!existed || dockerReportOwnerChanged(previous, normalized)); err != nil {
		if existed {
			s.entries[normalized.HostID] = previous
		} else {
			delete(s.entries, normalized.HostID)
		}
		return err
	}
	return nil
}
