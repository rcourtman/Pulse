package ai

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/crypto"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
)

const (
	patrolAppDocumentVersion = 1
	maxPatrolApps            = 200
)

// PatrolAppConnection is how Patrol reads one app that runs in a resource.
type PatrolAppConnection struct {
	ResourceID string    `json:"resource_id"`
	App        PatrolApp `json:"app"`
	URL        string    `json:"url"`
	Username   string    `json:"username,omitempty"`
	// Secret is an API key or a password. It never leaves Pulse except in
	// requests to URL.
	Secret string `json:"secret,omitempty"`
	// Fingerprint pins the certificate of an app that signs its own.
	Fingerprint string `json:"fingerprint,omitempty"`
	// AnswersDNS records that the app answered a DNS question when it was
	// connected. Without that, silence says nothing about its DNS.
	AnswersDNS bool `json:"answers_dns,omitempty"`
	// OutboundPolicy limits where URL may lead, by who connected the app.
	OutboundPolicy securityutil.ConnectionOutboundPolicy `json:"outbound_policy,omitempty"`
	UpdatedAt      time.Time                             `json:"updated_at"`
}

type patrolAppDocument struct {
	Version int                   `json:"version"`
	Apps    []PatrolAppConnection `json:"apps"`
}

// PatrolAppStore keeps app connections, one per resource, encrypted on disk.
type PatrolAppStore struct {
	mu       sync.RWMutex
	apps     map[string]PatrolAppConnection
	filePath string
	crypto   *crypto.CryptoManager
}

func NewInMemoryPatrolAppStore() *PatrolAppStore {
	return &PatrolAppStore{apps: make(map[string]PatrolAppConnection)}
}

func NewPatrolAppStore(dataDir string) (*PatrolAppStore, error) {
	dir, err := securityutil.NormalizeStorageDir(dataDir)
	if err != nil {
		return nil, fmt.Errorf("resolve patrol app storage: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("prepare patrol app storage: %w", err)
	}
	filePath, err := securityutil.JoinStorageLeaf(dir, "ai_patrol_apps.enc")
	if err != nil {
		return nil, fmt.Errorf("resolve patrol app file: %w", err)
	}
	manager, err := crypto.NewCryptoManagerAt(dir)
	if err != nil {
		return nil, fmt.Errorf("initialize patrol app encryption: %w", err)
	}
	store := &PatrolAppStore{apps: make(map[string]PatrolAppConnection), filePath: filePath, crypto: manager}
	data, err := os.ReadFile(filePath)
	if errors.Is(err, os.ErrNotExist) {
		return store, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read patrol apps: %w", err)
	}
	if data, err = manager.Decrypt(data); err != nil {
		return nil, fmt.Errorf("decrypt patrol apps: %w", err)
	}
	var document patrolAppDocument
	if err := json.Unmarshal(data, &document); err != nil {
		return nil, fmt.Errorf("decode patrol apps: %w", err)
	}
	if document.Version != patrolAppDocumentVersion {
		return nil, fmt.Errorf("unsupported patrol app document version %d", document.Version)
	}
	for _, connection := range document.Apps {
		store.apps[canonicalPatrolScopeToken(connection.ResourceID)] = connection
	}
	return store, nil
}

func (s *PatrolAppStore) Get(resourceID string) (PatrolAppConnection, bool) {
	if s == nil {
		return PatrolAppConnection{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	connection, found := s.apps[canonicalPatrolScopeToken(resourceID)]
	return connection, found
}

func (s *PatrolAppStore) Save(connection PatrolAppConnection) error {
	key := canonicalPatrolScopeToken(connection.ResourceID)
	if s == nil || strings.TrimSpace(key) == "" {
		return errors.New("patrol app storage is unavailable")
	}
	return s.change(func(apps map[string]PatrolAppConnection) error {
		if _, exists := apps[key]; !exists && len(apps) >= maxPatrolApps {
			return fmt.Errorf("patrol can connect to at most %d apps", maxPatrolApps)
		}
		apps[key] = connection
		return nil
	})
}

func (s *PatrolAppStore) Delete(resourceID string) error {
	if s == nil {
		return errors.New("patrol app storage is unavailable")
	}
	return s.change(func(apps map[string]PatrolAppConnection) error {
		delete(apps, canonicalPatrolScopeToken(resourceID))
		return nil
	})
}

// change saves first, so memory never holds something the disk does not.
func (s *PatrolAppStore) change(apply func(map[string]PatrolAppConnection) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := make(map[string]PatrolAppConnection, len(s.apps)+1)
	for key, connection := range s.apps {
		next[key] = connection
	}
	if err := apply(next); err != nil {
		return err
	}
	if err := s.persist(next); err != nil {
		return err
	}
	s.apps = next
	return nil
}

func (s *PatrolAppStore) persist(apps map[string]PatrolAppConnection) error {
	if s.filePath == "" {
		return nil
	}
	document := patrolAppDocument{Version: patrolAppDocumentVersion, Apps: make([]PatrolAppConnection, 0, len(apps))}
	for _, connection := range apps {
		document.Apps = append(document.Apps, connection)
	}
	sort.Slice(document.Apps, func(i, j int) bool { return document.Apps[i].ResourceID < document.Apps[j].ResourceID })
	data, err := json.Marshal(document)
	if err != nil {
		return fmt.Errorf("encode patrol apps: %w", err)
	}
	if data, err = s.crypto.Encrypt(data); err != nil {
		return fmt.Errorf("encrypt patrol apps: %w", err)
	}
	temp, err := os.CreateTemp(filepath.Dir(s.filePath), ".ai_patrol_apps-*.tmp")
	if err != nil {
		return fmt.Errorf("create patrol app transaction: %w", err)
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	if err := temp.Chmod(0o600); err != nil {
		return fmt.Errorf("protect patrol apps: %w", err)
	}
	if _, err := temp.Write(data); err != nil {
		return fmt.Errorf("write patrol apps: %w", err)
	}
	if err := temp.Sync(); err != nil {
		return fmt.Errorf("sync patrol apps: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close patrol apps: %w", err)
	}
	if err := os.Rename(temp.Name(), s.filePath); err != nil {
		return fmt.Errorf("replace patrol apps: %w", err)
	}
	return nil
}
