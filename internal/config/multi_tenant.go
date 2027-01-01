package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	"github.com/rs/zerolog/log"
)

var orgIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// MultiTenantPersistence manages a collection of TenantPersistence instances,
// one for each organization.
type MultiTenantPersistence struct {
	baseDataDir string
	mu          sync.RWMutex
	tenants     map[string]*ConfigPersistence
}

func resolveMultiTenantBaseDataDir(baseDataDir string) (string, error) {
	normalized, err := securityutil.NormalizeStorageDir(ResolveRuntimeDataDir(baseDataDir))
	if err != nil {
		return "", fmt.Errorf("resolve multi-tenant base data directory: %w", err)
	}
	return normalized, nil
}

func resolveTenantOrgDir(baseDataDir, orgID string) (string, error) {
	normalizedBaseDir, err := resolveMultiTenantBaseDataDir(baseDataDir)
	if err != nil {
		return "", err
	}

	if orgID == "default" {
		return normalizedBaseDir, nil
	}
	if !isValidOrgID(orgID) {
		return "", fmt.Errorf("invalid organization ID: %s", orgID)
	}

	orgsDir, err := securityutil.JoinStorageLeaf(normalizedBaseDir, "orgs")
	if err != nil {
		return "", fmt.Errorf("resolve orgs directory: %w", err)
	}
	orgDir, err := securityutil.JoinStorageLeaf(orgsDir, orgID)
	if err != nil {
		return "", fmt.Errorf("resolve organization directory: %w", err)
	}
	return orgDir, nil
}

// NewMultiTenantPersistence creates a new multi-tenant persistence manager.
func NewMultiTenantPersistence(baseDataDir string) *MultiTenantPersistence {
	resolvedBaseDir, err := resolveMultiTenantBaseDataDir(baseDataDir)
	if err != nil {
		log.Fatal().
			Str("baseDataDir", baseDataDir).
			Err(err).
			Msg("Failed to initialize multi-tenant persistence")
	}
	return &MultiTenantPersistence{
		baseDataDir: resolvedBaseDir,
		tenants:     make(map[string]*ConfigPersistence),
	}
}

// BaseDataDir returns the base data directory used by multi-tenant persistence.
func (mtp *MultiTenantPersistence) BaseDataDir() string {
	return mtp.baseDataDir
}

func isValidOrgID(orgID string) bool {
	if orgID == "" || orgID == "." || orgID == ".." {
		return false
	}
	if filepath.Base(orgID) != orgID {
		return false
	}
	return orgIDPattern.MatchString(orgID)
}

// GetPersistence returns the persistence instance for a specific organization.
// It initializes the persistence if it hasn't been loaded yet.
func (mtp *MultiTenantPersistence) GetPersistence(orgID string) (*ConfigPersistence, error) {
	mtp.mu.RLock()
	persistence, exists := mtp.tenants[orgID]
	mtp.mu.RUnlock()

	if exists {
		return persistence, nil
	}

	mtp.mu.Lock()
	defer mtp.mu.Unlock()

	// Double-check locking pattern
	if persistence, exists = mtp.tenants[orgID]; exists {
		return persistence, nil
	}

	// Validate OrgID (prevent directory traversal)
	if !isValidOrgID(orgID) {
		return nil, fmt.Errorf("invalid organization ID: %s", orgID)
	}

	orgDir, err := resolveTenantOrgDir(mtp.baseDataDir, orgID)
	if err != nil {
		return nil, err
	}

	log.Info().Str("org_id", orgID).Str("dir", orgDir).Msg("Initializing tenant persistence")

	cp, err := newConfigPersistence(orgDir)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize persistence for org %s: %w", orgID, err)
	}
	if orgID != "default" {
		cp.tenantScoped = true
	}

	// Ensure the directory exists
	if err := cp.EnsureConfigDir(); err != nil {
		return nil, fmt.Errorf("ensure config directory for org %s: %w", orgID, err)
	}

	mtp.tenants[orgID] = cp
	return cp, nil
}

// GetPersistenceReadOnly returns an existing cached tenant persistence or opens
// a non-mutating read-only persistence view for an existing tenant directory
// without creating directories, generating .encryption.key, or caching a
// read-only handle. Used by telemetry snapshots and previews.
func (mtp *MultiTenantPersistence) GetPersistenceReadOnly(orgID string) (*ConfigPersistence, error) {
	if orgID == "" {
		orgID = "default"
	}
	mtp.mu.RLock()
	persistence, exists := mtp.tenants[orgID]
	mtp.mu.RUnlock()
	if exists {
		return persistence, nil
	}
	if !isValidOrgID(orgID) {
		return nil, fmt.Errorf("invalid organization ID: %s", orgID)
	}
	orgDir, err := resolveTenantOrgDir(mtp.baseDataDir, orgID)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(orgDir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, os.ErrNotExist
	}
	cp, err := newConfigPersistenceReadOnly(orgDir)
	if err != nil {
		return nil, err
	}
	if orgID != "default" {
		cp.tenantScoped = true
	}
	return cp, nil
}

// OrgDataDir returns where an organization keeps its data, whether or not it exists.
func (mtp *MultiTenantPersistence) OrgDataDir(orgID string) (string, error) {
	return resolveTenantOrgDir(mtp.baseDataDir, orgID)
}

// OrgExists checks if an organization exists (directory exists) without creating it.
func (mtp *MultiTenantPersistence) OrgExists(orgID string) bool {
	if orgID == "default" {
		return true
	}

	// Validate to prevent traversal
	if !isValidOrgID(orgID) {
		return false
	}

	orgDir, err := resolveTenantOrgDir(mtp.baseDataDir, orgID)
	if err != nil {
		return false
	}
	stat, err := os.Stat(orgDir)
	return err == nil && stat.IsDir()
}

// LoadOrganizationReadOnlyNoLock reads <orgDir>/org.json directly without
// acquiring organization or persistence directory locks and without creating
// keys or directories. Safe to call while holding config.Mu or c.mu because
// SaveOrganization publishes org.json via atomic rename.
func (mtp *MultiTenantPersistence) LoadOrganizationReadOnlyNoLock(orgID string) (*models.Organization, error) {
	if mtp == nil {
		return nil, os.ErrNotExist
	}
	if !isValidOrgID(orgID) {
		return nil, fmt.Errorf("invalid organization ID: %s", orgID)
	}
	orgDir, err := resolveTenantOrgDir(mtp.baseDataDir, orgID)
	if err != nil {
		return nil, err
	}
	orgFile := filepath.Join(orgDir, "org.json")
	data, err := readLimitedRegularFileFS(defaultFileSystem{}, orgFile, 4<<20)
	if err != nil {
		return nil, err
	}
	var org models.Organization
	if err := json.Unmarshal(data, &org); err != nil {
		return nil, fmt.Errorf("failed to parse org file: %w", err)
	}
	return &org, nil
}

// LoadOrganization permits a default or legacy directory without org.json.
// A named organization that disappeared since discovery must stay gone.
func (mtp *MultiTenantPersistence) LoadOrganization(orgID string) (*models.Organization, error) {
	org, err := mtp.LoadOrganizationStrict(orgID)
	if errors.Is(err, os.ErrNotExist) && mtp != nil && mtp.OrgExists(orgID) {
		return &models.Organization{ID: orgID, DisplayName: orgID}, nil
	}
	return org, err
}

// LoadOrganizationStrict requires saved metadata. Never provision storage on a
// read: deletion can evict a tenant after a request or list selected its ID.
func (mtp *MultiTenantPersistence) LoadOrganizationStrict(orgID string) (*models.Organization, error) {
	if mtp == nil {
		return nil, fmt.Errorf("no persistence configured")
	}
	if !isValidOrgID(orgID) {
		return nil, fmt.Errorf("invalid organization ID: %s", orgID)
	}
	persistence, err := mtp.GetPersistenceReadOnly(orgID)
	if err != nil {
		return nil, fmt.Errorf("get persistence for org %s: %w", orgID, err)
	}
	org, err := persistence.LoadOrganization()
	if err != nil {
		return nil, fmt.Errorf("load organization %s: %w", orgID, err)
	}
	return org, nil
}

// SaveOrganization saves the organization metadata.
func (mtp *MultiTenantPersistence) SaveOrganization(org *models.Organization) error {
	if org == nil {
		return fmt.Errorf("organization is required")
	}
	orgDir, err := resolveTenantOrgDir(mtp.baseDataDir, org.ID)
	if err != nil {
		return err
	}
	unlock := lockOrganizationFileForWrite(filepath.Join(orgDir, "org.json"))
	defer unlock()
	if org.PersistenceVersion != "" && !mtp.OrgExists(org.ID) {
		return ErrOrganizationChanged
	}

	persistence, err := mtp.GetPersistence(org.ID)
	if err != nil {
		return fmt.Errorf("get persistence for org %s: %w", org.ID, err)
	}

	if err := persistence.saveOrganization(org); err != nil {
		return fmt.Errorf("save organization %s: %w", org.ID, err)
	}

	return nil
}

// ListOrganizationIDs returns sorted persistence keys, including the default
// organization, without reading organization metadata. Background inventory
// readers use these keys so one malformed org.json cannot interrupt unrelated
// monitoring or redirect a connection into another tenant's storage.
// This is storage discovery, not a membership or authorization decision.
func (mtp *MultiTenantPersistence) ListOrganizationIDs() ([]string, error) {
	orgIDs := map[string]struct{}{
		"default": {},
	}

	orgsDir := filepath.Join(mtp.baseDataDir, "orgs")
	entries, err := os.ReadDir(orgsDir)
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("failed to read organizations directory: %w", err)
	}

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		orgID := entry.Name()
		if !isValidOrgID(orgID) {
			log.Warn().Str("org_id", orgID).Msg("Skipping invalid organization directory name")
			continue
		}
		orgIDs[orgID] = struct{}{}
	}

	sortedIDs := make([]string, 0, len(orgIDs))
	for orgID := range orgIDs {
		sortedIDs = append(sortedIDs, orgID)
	}
	sort.Strings(sortedIDs)
	return sortedIDs, nil
}

// ListOrganizations returns all known organizations (including the default org).
// Metadata-dependent consumers retain strict loading of every organization.
func (mtp *MultiTenantPersistence) ListOrganizations() ([]*models.Organization, error) {
	orgIDs, err := mtp.ListOrganizationIDs()
	if err != nil {
		return nil, err
	}
	orgs := make([]*models.Organization, 0, len(orgIDs))
	for _, orgID := range orgIDs {
		org, loadErr := mtp.LoadOrganization(orgID)
		if errors.Is(loadErr, os.ErrNotExist) {
			// Deleted between enumeration and the metadata read.
			continue
		}
		if loadErr != nil {
			return nil, fmt.Errorf("failed to load organization %s: %w", orgID, loadErr)
		}
		orgs = append(orgs, org)
	}

	return orgs, nil
}

// DeleteOrganization removes a non-default organization and its persisted directory.
func (mtp *MultiTenantPersistence) DeleteOrganization(orgID string) error {
	if orgID == "default" {
		return fmt.Errorf("default organization cannot be deleted")
	}
	if !isValidOrgID(orgID) {
		return fmt.Errorf("invalid organization ID: %s", orgID)
	}
	orgDir, err := resolveTenantOrgDir(mtp.baseDataDir, orgID)
	if err != nil {
		return err
	}
	unlock := lockOrganizationFileForWrite(filepath.Join(orgDir, "org.json"))
	defer unlock()
	if !mtp.OrgExists(orgID) {
		return os.ErrNotExist
	}

	mtp.mu.Lock()
	delete(mtp.tenants, orgID)
	mtp.mu.Unlock()

	if err := os.RemoveAll(orgDir); err != nil {
		return fmt.Errorf("failed to delete organization directory: %w", err)
	}
	AdvanceOrgMembershipGeneration()

	return nil
}
