package ai

import (
	"errors"
	"fmt"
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
	mu   sync.RWMutex
	apps map[string]PatrolAppConnection
	file *crypto.SealedFile
}

func NewInMemoryPatrolAppStore() *PatrolAppStore {
	return &PatrolAppStore{apps: make(map[string]PatrolAppConnection)}
}

func NewPatrolAppStore(dataDir string) (*PatrolAppStore, error) {
	document := patrolAppDocument{Version: patrolAppDocumentVersion}
	file, err := crypto.OpenSealedFile(dataDir, "ai_patrol_apps.enc", &document)
	if err != nil {
		return nil, err
	}
	if document.Version != patrolAppDocumentVersion {
		return nil, fmt.Errorf("unsupported patrol app document version %d", document.Version)
	}
	store := &PatrolAppStore{apps: make(map[string]PatrolAppConnection), file: file}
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

func (s *PatrolAppStore) resourceIDs() []string {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	ids := make([]string, 0, len(s.apps))
	for _, connection := range s.apps {
		ids = append(ids, connection.ResourceID)
	}
	return ids
}

// move gives a connection to another resource, unless that has its own.
func (s *PatrolAppStore) move(from, to string) error {
	if _, found := s.Get(from); !found {
		return nil
	}
	return s.change(func(apps map[string]PatrolAppConnection) error {
		oldKey, newKey := canonicalPatrolScopeToken(from), canonicalPatrolScopeToken(to)
		if _, taken := apps[newKey]; !taken {
			connection := apps[oldKey]
			connection.ResourceID = to
			apps[newKey] = connection
		}
		delete(apps, oldKey)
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
	document := patrolAppDocument{Version: patrolAppDocumentVersion, Apps: make([]PatrolAppConnection, 0, len(apps))}
	for _, connection := range apps {
		document.Apps = append(document.Apps, connection)
	}
	sort.Slice(document.Apps, func(i, j int) bool { return document.Apps[i].ResourceID < document.Apps[j].ResourceID })
	return s.file.Save(document)
}
