package config

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/crypto"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	"github.com/rcourtman/pulse-go-rewrite/pkg/aicontracts"
	"github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	"github.com/rs/zerolog/log"
)

// ConfigPersistence handles saving and loading configuration
type ConfigPersistence struct {
	mu                         persistenceMutex
	patrolHistoryMu            sync.Mutex // Serializes history/schedule read-modify-write updates.
	tx                         *importTransaction
	configDir                  string
	alertFile                  string
	alertIntentFile            string
	emailFile                  string
	webhookFile                string
	appriseFile                string
	deadManFile                string
	reportSchedulesFile        string
	nodesFile                  string
	trueNASFile                string
	vmwareFile                 string
	availabilityFile           string
	systemFile                 string
	ssoFile                    string
	oidcFile                   string
	apiTokensFile              string
	aiFile                     string
	aiFindingsFile             string
	aiPatrolRunsFile           string
	aiUsageHistoryFile         string
	externalAgentActivityFile  string
	workflowPromptActivityFile string
	auditReadActivityFile      string
	agentProfilesFile          string
	agentAssignmentsFile       string
	aiChatSessionsFile         string
	orgFile                    string
	relayFile                  string
	crypto                     *crypto.CryptoManager
	fs                         FileSystem

	// Lazy loaded metadata stores
	guestMetadataStore  *GuestMetadataStore
	dockerMetadataStore *DockerMetadataStore
	hostMetadataStore   *HostMetadataStore
	metadataMu          sync.Mutex
}

// FileSystem interface for mocking file operations
type FileSystem interface {
	ReadFile(name string) ([]byte, error)
	WriteFile(name string, data []byte, perm os.FileMode) error
	CreateTemp(dir, pattern string) (TemporaryFile, error)
	Rename(oldpath, newpath string) error
	Remove(name string) error
	Stat(name string) (os.FileInfo, error)
	MkdirAll(path string, perm os.FileMode) error
}

type defaultFileSystem struct{}

func (dfs defaultFileSystem) ReadFile(name string) ([]byte, error) { return os.ReadFile(name) }
func (dfs defaultFileSystem) WriteFile(name string, data []byte, perm os.FileMode) error {
	return os.WriteFile(name, data, perm)
}
func (dfs defaultFileSystem) Rename(oldpath, newpath string) error {
	return os.Rename(oldpath, newpath)
}
func (dfs defaultFileSystem) Remove(name string) error              { return os.Remove(name) }
func (dfs defaultFileSystem) Stat(name string) (os.FileInfo, error) { return os.Stat(name) }
func (dfs defaultFileSystem) MkdirAll(path string, perm os.FileMode) error {
	return os.MkdirAll(path, perm)
}

type alertSchedulePresence struct {
	Schedule                     *alertScheduleFieldPresence `json:"schedule"`
	FlappingEnabled              *bool                       `json:"flappingEnabled"`
	MaxAlertAgeDays              *int                        `json:"maxAlertAgeDays"`
	MaxAcknowledgedAgeDays       *int                        `json:"maxAcknowledgedAgeDays"`
	AutoAcknowledgeAfterHours    *int                        `json:"autoAcknowledgeAfterHours"`
	AlertHygieneDefaultsMigrated *bool                       `json:"alertHygieneDefaultsMigrated"`
}

type alertScheduleFieldPresence struct {
	Cooldown        *int                           `json:"cooldown"`
	MaxAlertsHour   *int                           `json:"maxAlertsHour"`
	InitialNotify   *string                        `json:"initialNotify"`
	NotifyOnResolve *bool                          `json:"notifyOnResolve"`
	Grouping        *alertScheduleGroupingPresence `json:"grouping"`
}

type alertScheduleGroupingPresence struct {
	Enabled *bool `json:"enabled"`
	Window  *int  `json:"window"`
	ByNode  *bool `json:"byNode"`
	ByGuest *bool `json:"byGuest"`
}

type resolvedConfigPersistencePaths struct {
	alertFile                  string
	alertIntentFile            string
	emailFile                  string
	webhookFile                string
	appriseFile                string
	deadManFile                string
	reportSchedulesFile        string
	nodesFile                  string
	trueNASFile                string
	vmwareFile                 string
	availabilityFile           string
	systemFile                 string
	ssoFile                    string
	oidcFile                   string
	apiTokensFile              string
	aiFile                     string
	aiFindingsFile             string
	aiPatrolRunsFile           string
	aiUsageHistoryFile         string
	externalAgentActivityFile  string
	workflowPromptActivityFile string
	auditReadActivityFile      string
	agentProfilesFile          string
	agentAssignmentsFile       string
	aiChatSessionsFile         string
	orgFile                    string
	relayFile                  string
}

func resolveConfigPersistencePaths(configDir string) (string, resolvedConfigPersistencePaths, error) {
	normalizedConfigDir, err := securityutil.NormalizeStorageDir(ResolveRuntimeDataDir(configDir))
	if err != nil {
		return "", resolvedConfigPersistencePaths{}, fmt.Errorf("resolve config directory: %w", err)
	}

	resolveLeaf := func(leaf string) (string, error) {
		return securityutil.JoinStorageLeaf(normalizedConfigDir, leaf)
	}

	alertFile, err := resolveLeaf("alerts.json")
	if err != nil {
		return "", resolvedConfigPersistencePaths{}, fmt.Errorf("resolve alerts.json: %w", err)
	}
	alertIntentFile, err := resolveLeaf("alert_intent_policies.json")
	if err != nil {
		return "", resolvedConfigPersistencePaths{}, fmt.Errorf("resolve alert_intent_policies.json: %w", err)
	}
	emailFile, err := resolveLeaf("email.enc")
	if err != nil {
		return "", resolvedConfigPersistencePaths{}, fmt.Errorf("resolve email.enc: %w", err)
	}
	webhookFile, err := resolveLeaf("webhooks.enc")
	if err != nil {
		return "", resolvedConfigPersistencePaths{}, fmt.Errorf("resolve webhooks.enc: %w", err)
	}
	appriseFile, err := resolveLeaf("apprise.enc")
	if err != nil {
		return "", resolvedConfigPersistencePaths{}, fmt.Errorf("resolve apprise.enc: %w", err)
	}
	deadManFile, err := resolveLeaf("deadman.enc")
	if err != nil {
		return "", resolvedConfigPersistencePaths{}, fmt.Errorf("resolve deadman.enc: %w", err)
	}
	reportSchedulesFile, err := resolveLeaf("report_schedules.json")
	if err != nil {
		return "", resolvedConfigPersistencePaths{}, fmt.Errorf("resolve report_schedules.json: %w", err)
	}
	nodesFile, err := resolveLeaf("nodes.enc")
	if err != nil {
		return "", resolvedConfigPersistencePaths{}, fmt.Errorf("resolve nodes.enc: %w", err)
	}
	trueNASFile, err := resolveLeaf("truenas.enc")
	if err != nil {
		return "", resolvedConfigPersistencePaths{}, fmt.Errorf("resolve truenas.enc: %w", err)
	}
	vmwareFile, err := resolveLeaf("vmware.enc")
	if err != nil {
		return "", resolvedConfigPersistencePaths{}, fmt.Errorf("resolve vmware.enc: %w", err)
	}
	availabilityFile, err := resolveLeaf("availability_targets.enc")
	if err != nil {
		return "", resolvedConfigPersistencePaths{}, fmt.Errorf("resolve availability_targets.enc: %w", err)
	}
	systemFile, err := resolveLeaf("system.json")
	if err != nil {
		return "", resolvedConfigPersistencePaths{}, fmt.Errorf("resolve system.json: %w", err)
	}
	ssoFile, err := resolveLeaf("sso.enc")
	if err != nil {
		return "", resolvedConfigPersistencePaths{}, fmt.Errorf("resolve sso.enc: %w", err)
	}
	oidcFile, err := resolveLeaf("oidc.enc")
	if err != nil {
		return "", resolvedConfigPersistencePaths{}, fmt.Errorf("resolve oidc.enc: %w", err)
	}
	apiTokensFile, err := resolveLeaf("api_tokens.json")
	if err != nil {
		return "", resolvedConfigPersistencePaths{}, fmt.Errorf("resolve api_tokens.json: %w", err)
	}
	aiFile, err := resolveLeaf("ai.enc")
	if err != nil {
		return "", resolvedConfigPersistencePaths{}, fmt.Errorf("resolve ai.enc: %w", err)
	}
	aiFindingsFile, err := resolveLeaf("ai_findings.json")
	if err != nil {
		return "", resolvedConfigPersistencePaths{}, fmt.Errorf("resolve ai_findings.json: %w", err)
	}
	aiPatrolRunsFile, err := resolveLeaf("ai_patrol_runs.json")
	if err != nil {
		return "", resolvedConfigPersistencePaths{}, fmt.Errorf("resolve ai_patrol_runs.json: %w", err)
	}
	aiUsageHistoryFile, err := resolveLeaf("ai_usage_history.json")
	if err != nil {
		return "", resolvedConfigPersistencePaths{}, fmt.Errorf("resolve ai_usage_history.json: %w", err)
	}
	externalAgentActivityFile, err := resolveLeaf("external_agent_activity.json")
	if err != nil {
		return "", resolvedConfigPersistencePaths{}, fmt.Errorf("resolve external_agent_activity.json: %w", err)
	}
	workflowPromptActivityFile, err := resolveLeaf("workflow_prompt_activity.json")
	if err != nil {
		return "", resolvedConfigPersistencePaths{}, fmt.Errorf("resolve workflow_prompt_activity.json: %w", err)
	}
	auditReadActivityFile, err := resolveLeaf("audit_read_activity.json")
	if err != nil {
		return "", resolvedConfigPersistencePaths{}, fmt.Errorf("resolve audit_read_activity.json: %w", err)
	}
	agentProfilesFile, err := resolveLeaf("agent_profiles.json")
	if err != nil {
		return "", resolvedConfigPersistencePaths{}, fmt.Errorf("resolve agent_profiles.json: %w", err)
	}
	agentAssignmentsFile, err := resolveLeaf("agent_profile_assignments.json")
	if err != nil {
		return "", resolvedConfigPersistencePaths{}, fmt.Errorf("resolve agent_profile_assignments.json: %w", err)
	}
	aiChatSessionsFile, err := resolveLeaf("ai_chat_sessions.json")
	if err != nil {
		return "", resolvedConfigPersistencePaths{}, fmt.Errorf("resolve ai_chat_sessions.json: %w", err)
	}
	orgFile, err := resolveLeaf("org.json")
	if err != nil {
		return "", resolvedConfigPersistencePaths{}, fmt.Errorf("resolve org.json: %w", err)
	}
	relayFile, err := resolveLeaf("relay.enc")
	if err != nil {
		return "", resolvedConfigPersistencePaths{}, fmt.Errorf("resolve relay.enc: %w", err)
	}

	return normalizedConfigDir, resolvedConfigPersistencePaths{
		alertFile:                  alertFile,
		alertIntentFile:            alertIntentFile,
		emailFile:                  emailFile,
		webhookFile:                webhookFile,
		appriseFile:                appriseFile,
		deadManFile:                deadManFile,
		reportSchedulesFile:        reportSchedulesFile,
		nodesFile:                  nodesFile,
		trueNASFile:                trueNASFile,
		vmwareFile:                 vmwareFile,
		availabilityFile:           availabilityFile,
		systemFile:                 systemFile,
		ssoFile:                    ssoFile,
		oidcFile:                   oidcFile,
		apiTokensFile:              apiTokensFile,
		aiFile:                     aiFile,
		aiFindingsFile:             aiFindingsFile,
		aiPatrolRunsFile:           aiPatrolRunsFile,
		aiUsageHistoryFile:         aiUsageHistoryFile,
		externalAgentActivityFile:  externalAgentActivityFile,
		workflowPromptActivityFile: workflowPromptActivityFile,
		auditReadActivityFile:      auditReadActivityFile,
		agentProfilesFile:          agentProfilesFile,
		agentAssignmentsFile:       agentAssignmentsFile,
		aiChatSessionsFile:         aiChatSessionsFile,
		orgFile:                    orgFile,
		relayFile:                  relayFile,
	}, nil
}

// NewConfigPersistence creates a new config persistence manager.
// The process terminates if encryption cannot be initialized to avoid
// writing secrets to disk in plaintext.
func NewConfigPersistence(configDir string) *ConfigPersistence {
	cp, err := newConfigPersistence(configDir)
	if err != nil {
		log.Fatal().
			Str("configDir", configDir).
			Err(err).
			Msg("Failed to initialize config persistence")
	}
	return cp
}

func newConfigPersistence(configDir string) (*ConfigPersistence, error) {
	resolvedConfigDir, resolvedPaths, err := resolveConfigPersistencePaths(configDir)
	if err != nil {
		return nil, err
	}

	// Initialize crypto manager
	cryptoMgr, err := crypto.NewCryptoManagerAt(resolvedConfigDir)
	if err != nil {
		return nil, err
	}

	cp := &ConfigPersistence{
		mu:                         persistenceMutex{directory: resolvedConfigDir},
		configDir:                  resolvedConfigDir,
		alertFile:                  resolvedPaths.alertFile,
		alertIntentFile:            resolvedPaths.alertIntentFile,
		emailFile:                  resolvedPaths.emailFile,
		webhookFile:                resolvedPaths.webhookFile,
		appriseFile:                resolvedPaths.appriseFile,
		deadManFile:                resolvedPaths.deadManFile,
		reportSchedulesFile:        resolvedPaths.reportSchedulesFile,
		nodesFile:                  resolvedPaths.nodesFile,
		trueNASFile:                resolvedPaths.trueNASFile,
		vmwareFile:                 resolvedPaths.vmwareFile,
		availabilityFile:           resolvedPaths.availabilityFile,
		systemFile:                 resolvedPaths.systemFile,
		ssoFile:                    resolvedPaths.ssoFile,
		oidcFile:                   resolvedPaths.oidcFile,
		apiTokensFile:              resolvedPaths.apiTokensFile,
		aiFile:                     resolvedPaths.aiFile,
		aiFindingsFile:             resolvedPaths.aiFindingsFile,
		aiPatrolRunsFile:           resolvedPaths.aiPatrolRunsFile,
		aiUsageHistoryFile:         resolvedPaths.aiUsageHistoryFile,
		externalAgentActivityFile:  resolvedPaths.externalAgentActivityFile,
		workflowPromptActivityFile: resolvedPaths.workflowPromptActivityFile,
		auditReadActivityFile:      resolvedPaths.auditReadActivityFile,
		agentProfilesFile:          resolvedPaths.agentProfilesFile,
		agentAssignmentsFile:       resolvedPaths.agentAssignmentsFile,
		aiChatSessionsFile:         resolvedPaths.aiChatSessionsFile,
		orgFile:                    resolvedPaths.orgFile,
		relayFile:                  resolvedPaths.relayFile,
		crypto:                     cryptoMgr,
		fs:                         defaultFileSystem{},
	}

	log.Debug().
		Str("configDir", resolvedConfigDir).
		Str("systemFile", cp.systemFile).
		Str("nodesFile", cp.nodesFile).
		Bool("encryptionEnabled", cryptoMgr != nil).
		Msg("Config persistence initialized")

	return cp, nil
}

// DataDir returns the configuration directory path
func (c *ConfigPersistence) DataDir() string {
	return c.configDir
}

// SharedInstallationDataDir returns the installation-scoped config directory
// that owns activation and licensing identity. Tenant config directories live
// under <base>/orgs/<org>, but activation remains rooted at <base>.
func (c *ConfigPersistence) SharedInstallationDataDir() string {
	if c == nil {
		return ""
	}
	sharedDir, err := resolveSharedInstallationDataDir(c.configDir)
	if err != nil {
		return c.configDir
	}
	return sharedDir
}

// GetConfigDir returns the configuration directory path (alias for DataDir to match interface expectations)
func (c *ConfigPersistence) GetConfigDir() string {
	return c.configDir
}

// readOrganizationFile checks the resolved target before ReadFile: a
// misplaced pipe could wait for a writer while holding the organization
// lock. Stat follows links, keeping existing regular-file restores readable.
// This checks file type, not the availability of the underlying filesystem.
func (c *ConfigPersistence) readOrganizationFile() ([]byte, error) {
	info, err := c.fs.Stat(c.orgFile)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("organization metadata is not a regular file: %s", c.orgFile)
	}
	return c.fs.ReadFile(c.orgFile)
}

// LoadOrganization loads the organization metadata from org.json.
func (c *ConfigPersistence) LoadOrganization() (*models.Organization, error) {
	unlock := lockOrganizationFile(c.orgFile)
	defer unlock()
	c.mu.RLock()
	defer c.mu.RUnlock()

	data, err := c.readOrganizationFile()
	if err != nil {
		if os.IsNotExist(err) {
			return nil, err
		}
		return nil, fmt.Errorf("failed to read org file: %w", err)
	}

	var org models.Organization
	if err := json.Unmarshal(data, &org); err != nil {
		return nil, fmt.Errorf("failed to parse org file: %w", err)
	}
	org.PersistenceVersion = organizationVersion(c.orgFile, data)

	return &org, nil
}

// SaveOrganization publishes organization metadata only if the snapshot it
// loaded is still current. New objects create metadata, never overwrite it.
func (c *ConfigPersistence) SaveOrganization(org *models.Organization) error {
	unlock := lockOrganizationFile(c.orgFile)
	defer unlock()
	return c.saveOrganization(org)
}

// saveOrganization requires the shared organization-file lock. Multi-tenant
// saves acquire it before resolving persistence, so a late save cannot recreate
// an organization deleted after the caller loaded its snapshot.
func (c *ConfigPersistence) saveOrganization(org *models.Organization) error {
	if org == nil {
		return fmt.Errorf("organization is required")
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	current, err := c.readOrganizationFile()
	switch {
	case err == nil:
		if org.PersistenceVersion != organizationVersion(c.orgFile, current) {
			return ErrOrganizationChanged
		}
	case os.IsNotExist(err):
		if org.PersistenceVersion != "" {
			return ErrOrganizationChanged
		}
	default:
		return fmt.Errorf("read current organization: %w", err)
	}

	data, err := json.MarshalIndent(org, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to serialize org: %w", err)
	}

	if err := writeConfigFileAtomic(c.fs, c.orgFile, data, 0600); err != nil {
		return fmt.Errorf("failed to write org file: %w", err)
	}
	org.PersistenceVersion = organizationVersion(c.orgFile, data)

	log.Debug().Str("org_id", org.ID).Msg("Saved organization metadata")
	return nil
}

// EnsureConfigDir ensures the configuration directory exists
func (c *ConfigPersistence) EnsureConfigDir() error {
	if err := c.fs.MkdirAll(c.configDir, 0700); err != nil {
		return fmt.Errorf("ensure config directory %s: %w", c.configDir, err)
	}
	return nil
}

func (c *ConfigPersistence) beginTransaction(tx *importTransaction) {
	c.mu.Lock()
	c.tx = tx
	c.mu.Unlock()
}

func (c *ConfigPersistence) endTransaction(tx *importTransaction) {
	c.mu.Lock()
	if c.tx == tx {
		c.tx = nil
	}
	c.mu.Unlock()
}

// writeConfigFileLocked writes a config file, staging it in a transaction if one is active.
// NOTE: Caller MUST hold c.mu lock (despite reading c.tx, which has separate synchronization)
func (c *ConfigPersistence) writeConfigFileLocked(path string, data []byte, perm os.FileMode) error {
	// Read transaction pointer - safe because caller holds c.mu
	// Transaction field is only modified while holding c.mu in begin/endTransaction
	tx := c.tx

	if tx != nil {
		if err := tx.StageFile(path, data, perm); err != nil {
			return fmt.Errorf("stage config file %s: %w", path, err)
		}
		return nil
	}

	return writeConfigFileAtomic(c.fs, path, data, perm)
}

// writeConfigBackupLocked preserves ordinary backup writes, but makes them
// part of an active import instead of changing recovery files before commit.
// Caller must hold c.mu.
func (c *ConfigPersistence) writeConfigBackupLocked(path string, data []byte, perm os.FileMode) error {
	return c.writeConfigFileLocked(path, data, perm)
}

// preserveCorruptConfigFileLocked moves a config file that failed to parse or
// decrypt aside to <path>.corrupt-<timestamp>. Loaders return empty data with
// a nil error for such files, so read-modify-write savers would otherwise
// treat them as safe to rewrite and permanently destroy whatever they still
// hold. A missing file means a concurrent loader already moved it aside; that
// counts as preserved.
func (c *ConfigPersistence) preserveCorruptConfigFileLocked(path string) error {
	preservedPath := path + ".corrupt-" + time.Now().UTC().Format("20060102-150405")
	if err := c.fs.Rename(path, preservedPath); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	log.Warn().
		Str("file", path).
		Str("preserved", preservedPath).
		Msg("Unparseable config file preserved for recovery; continuing with empty data")
	return nil
}

// saveJSON is a generic helper that marshals data to JSON, optionally encrypts,
// and writes to file. Caller must NOT already hold c.mu.
func saveJSON[T any](c *ConfigPersistence, filePath string, data T, encrypt bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	jsonData, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config data for %s: %w", filePath, err)
	}

	if encrypt && c.crypto != nil {
		encrypted, err := c.crypto.Encrypt(jsonData)
		if err != nil {
			return fmt.Errorf("encrypt config data for %s: %w", filePath, err)
		}
		jsonData = encrypted
	}

	if err := c.EnsureConfigDir(); err != nil {
		return fmt.Errorf("prepare config directory for %s: %w", filePath, err)
	}

	if err := c.writeConfigFileLocked(filePath, jsonData, 0600); err != nil {
		return fmt.Errorf("persist config file %s: %w", filePath, err)
	}
	return nil
}

func rewriteEncryptedJSONLocked(c *ConfigPersistence, filePath string, jsonData []byte, context string) error {
	if c.crypto != nil {
		encrypted, err := c.crypto.Encrypt(jsonData)
		if err != nil {
			return fmt.Errorf("encrypt %s: %w", context, err)
		}
		jsonData = encrypted
	}

	if err := c.writeConfigFileLocked(filePath, jsonData, 0600); err != nil {
		return fmt.Errorf("persist %s: %w", context, err)
	}
	return nil
}

func rewriteEncryptedSliceLocked[T any](c *ConfigPersistence, filePath string, data []T, context string) error {
	jsonData, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("marshal %s: %w", context, err)
	}
	return rewriteEncryptedJSONLocked(c, filePath, jsonData, context)
}

func loadEncryptedJSONLocked[T any](c *ConfigPersistence, filePath string, target *T, context string) (bool, []byte, error) {
	data, err := c.fs.ReadFile(filePath)
	if err != nil {
		return false, nil, err
	}

	migratedPlaintext := false
	if c.crypto != nil {
		if decrypted, decErr := c.crypto.Decrypt(data); decErr == nil {
			data = decrypted
		} else {
			log.Warn().Err(decErr).Str("file", filePath).Msg("Failed to decrypt config - falling back to plaintext")
			migratedPlaintext = true
		}
	}

	if err := json.Unmarshal(data, target); err != nil {
		return false, nil, fmt.Errorf("decode %s %s: %w", context, filePath, err)
	}

	return migratedPlaintext, data, nil
}

// loadSlice is a generic helper that reads a JSON file, optionally decrypts,
// and unmarshals into a slice of T. Returns an empty slice if the file doesn't
// exist or is empty. Caller must NOT already hold c.mu.
func loadSlice[T any](c *ConfigPersistence, filePath string, decrypt bool) ([]T, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	data, err := c.fs.ReadFile(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return []T{}, nil
		}
		return nil, fmt.Errorf("read config file %s: %w", filePath, err)
	}

	if len(data) == 0 {
		return []T{}, nil
	}

	migratedPlaintext := false
	if decrypt && c.crypto != nil {
		if decrypted, err := c.crypto.Decrypt(data); err == nil {
			data = decrypted
		} else {
			log.Warn().Err(err).Str("file", filePath).Msg("Failed to decrypt config - falling back to plaintext")
			migratedPlaintext = true
		}
	}

	var result []T
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("decode config file %s: %w", filePath, err)
	}

	if migratedPlaintext {
		if err := rewriteEncryptedSliceLocked(c, filePath, result, "config slice migration rewrite"); err != nil {
			return nil, err
		}
	}

	return result, nil
}

// loadJSON is a generic helper that reads a JSON file, optionally decrypts,
// and unmarshals into the provided target value. Caller must NOT already hold c.mu.
func loadJSON[T any](c *ConfigPersistence, filePath string, decrypt bool, target *T) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	data, err := c.fs.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("read config file %s: %w", filePath, err)
	}

	migratedPlaintext := false
	if decrypt && c.crypto != nil {
		if decrypted, decErr := c.crypto.Decrypt(data); decErr == nil {
			data = decrypted
		} else {
			log.Warn().Err(decErr).Str("file", filePath).Msg("Failed to decrypt config - falling back to plaintext")
			migratedPlaintext = true
		}
	}

	if err := json.Unmarshal(data, target); err != nil {
		return fmt.Errorf("decode config file %s: %w", filePath, err)
	}

	if migratedPlaintext {
		if err := rewriteEncryptedJSONLocked(c, filePath, data, "config object migration rewrite"); err != nil {
			return err
		}
	}
	return nil
}

// persistMetadata writes metadata to disk atomically (temp file + rename).
// Caller must hold the lock. The data should already be marshaled to JSON.
// This is used by both GuestMetadataStore and HostMetadataStore to avoid code duplication.
func persistMetadata(fs FileSystem, dataPath, fileName string, data []byte) error {
	filePath := filepath.Join(dataPath, fileName)

	log.Debug().Str("path", filePath).Msg("Saving metadata to disk")

	if err := fs.MkdirAll(dataPath, 0o700); err != nil {
		return fmt.Errorf("failed to create data directory: %w", err)
	}

	tempFile := filePath + ".tmp"
	if err := fs.WriteFile(tempFile, data, 0o600); err != nil {
		return fmt.Errorf("failed to write metadata file: %w", err)
	}

	if err := fs.Rename(tempFile, filePath); err != nil {
		return fmt.Errorf("failed to rename metadata file: %w", err)
	}

	return nil
}

// LoadAPITokens loads API token metadata from disk. Only a first load may
// interpret a missing file as an unconfigured installation. A present file must
// contain complete JSON; a zero-byte/truncated write is not an empty inventory.
func (c *ConfigPersistence) LoadAPITokens() ([]APITokenRecord, error) {
	tokens, _, err := c.loadAPITokenSnapshot(true)
	return tokens, err
}

// A hot reload needs positive saved authority, including for an empty inventory.
// Do not Stat before reading: losing a file between the two observations would
// otherwise turn a replacement window into a successful empty snapshot.
// The fingerprint belongs to the exact bytes decoded below, never a later
// read/stat that could observe an external replacement after this snapshot.
// A canonical migration may rewrite the file; polling will observe that new
// encoding on its next pass without overlooking any intervening withdrawal.
func (c *ConfigPersistence) loadAPITokenSnapshot(allowMissing bool) ([]APITokenRecord, string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	data, err := c.fs.ReadFile(c.apiTokensFile)
	if err != nil {
		if allowMissing && os.IsNotExist(err) {
			return []APITokenRecord{}, "", nil
		}
		return nil, "", fmt.Errorf("read api tokens file %s: %w", c.apiTokensFile, err)
	}
	digest := sha256.Sum256(data)

	migratedPlaintext := false
	// Attempt decryption; fall back to plaintext for migration from unencrypted files.
	if c.crypto != nil {
		if decrypted, decErr := c.crypto.Decrypt(data); decErr == nil {
			data = decrypted
		} else {
			migratedPlaintext = true
		}
	}

	var tokens []APITokenRecord
	if err := json.Unmarshal(data, &tokens); err != nil {
		return nil, "", fmt.Errorf("decode api tokens file %s: %w", c.apiTokensFile, err)
	}

	migrations, err := canonicalizeAPITokens(tokens)
	if err != nil {
		return nil, "", fmt.Errorf("validate api token authority in %s: %w", c.apiTokensFile, err)
	}
	if migratedPlaintext || migrations.changed() {
		if err := c.persistAPITokensLocked(tokens); err != nil {
			return nil, "", fmt.Errorf("persist canonical api tokens file %s: %w", c.apiTokensFile, err)
		}
		log.Warn().
			Bool("encrypted_plaintext", migratedPlaintext && c.crypto != nil).
			Int("missing_ids", migrations.missingIDs).
			Int("legacy_scopes", migrations.legacyScopes).
			Int("legacy_org_bindings", migrations.legacyOrgBindings).
			Int("role_scope_reductions", migrations.roleScopeReductions).
			Msg("Migrated API token metadata before loading")
	}

	return tokens, hex.EncodeToString(digest[:]), nil
}

// SaveTrueNASConfig persists TrueNAS instance configuration to encrypted storage.
func (c *ConfigPersistence) SaveTrueNASConfig(instances []TrueNASInstance) error {
	var stored []storedTrueNASInstance
	if instances != nil {
		stored = make([]storedTrueNASInstance, len(instances))
		for i, instance := range instances {
			stored[i] = storedTrueNASInstance{TrueNASInstance: instance, ScopeConfigured: true}
		}
	}
	return saveJSON(c, c.trueNASFile, stored, true)
}

// LoadTrueNASConfig loads TrueNAS instance configuration from encrypted storage.
func (c *ConfigPersistence) LoadTrueNASConfig() ([]TrueNASInstance, error) {
	stored, err := loadSlice[storedTrueNASInstance](c, c.trueNASFile, true)
	if err != nil || stored == nil {
		return nil, err
	}
	instances := make([]TrueNASInstance, len(stored))
	for i, record := range stored {
		instance := record.TrueNASInstance
		// Old saves could write all three fields as false without a choice
		// being made. Apply the legacy default only at this storage boundary.
		if !record.ScopeConfigured && !instance.MonitorDatasets && !instance.MonitorPools && !instance.MonitorReplication {
			instance.MonitorDatasets = true
			instance.MonitorPools = true
			instance.MonitorReplication = true
		}
		instances[i] = instance
	}
	return instances, nil
}

// SaveVMwareConfig persists VMware vCenter instance configuration to encrypted
// storage.
func (c *ConfigPersistence) SaveVMwareConfig(instances []VMwareVCenterInstance) error {
	return saveJSON(c, c.vmwareFile, instances, true)
}

// LoadVMwareConfig loads VMware vCenter instance configuration from encrypted
// storage.
func (c *ConfigPersistence) LoadVMwareConfig() ([]VMwareVCenterInstance, error) {
	return loadSlice[VMwareVCenterInstance](c, c.vmwareFile, true)
}

// SaveAvailabilityTargets persists agentless availability target configuration
// to encrypted storage.
func (c *ConfigPersistence) SaveAvailabilityTargets(targets []AvailabilityTarget) error {
	normalized := make([]AvailabilityTarget, 0, len(targets))
	for _, target := range targets {
		normalized = append(normalized, NormalizeAvailabilityTarget(target))
	}
	return saveJSON(c, c.availabilityFile, normalized, true)
}

// LoadAvailabilityTargets loads agentless availability target configuration
// from encrypted storage.
func (c *ConfigPersistence) LoadAvailabilityTargets() ([]AvailabilityTarget, error) {
	targets, err := loadSlice[AvailabilityTarget](c, c.availabilityFile, true)
	if err != nil {
		return nil, err
	}
	for i := range targets {
		targets[i] = NormalizeAvailabilityTarget(targets[i])
	}
	return targets, nil
}

// SaveAPITokens persists API token metadata to disk.
func (c *ConfigPersistence) SaveAPITokens(tokens []APITokenRecord) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.persistAPITokensLocked(tokens)
}

func (c *ConfigPersistence) persistAPITokensLocked(tokens []APITokenRecord) error {
	// Invalid input must not replace either the canonical inventory or its
	// last backup, even when it is syntactically complete JSON.
	if err := validateAPITokenCredentials(tokens); err != nil {
		return err
	}

	sanitized := make([]APITokenRecord, len(tokens))
	for i := range tokens {
		record := tokens[i]
		record.ensureID()
		record.ensureScopes()
		role := strings.TrimSpace(record.Metadata[auth.RuntimeRoleMetadataKey])
		if err := auth.ValidateRoleScopes(role, record.Scopes); err != nil {
			return fmt.Errorf("validate api token %q authority before persistence: %w", record.ID, err)
		}
		sanitized[i] = record
	}

	data, err := json.Marshal(sanitized)
	if err != nil {
		return fmt.Errorf("marshal api token records: %w", err)
	}

	if c.crypto != nil {
		if encrypted, encErr := c.crypto.Encrypt(data); encErr == nil {
			data = encrypted
		} else {
			return fmt.Errorf("encrypt api tokens: %w", encErr)
		}
	}

	if err := c.EnsureConfigDir(); err != nil {
		return fmt.Errorf("prepare config directory for api tokens: %w", err)
	}

	// Capture the exact previous encoding before publication, but do not
	// replace a distinct recovery point until the primary write succeeds.
	// Validation, encoding, encryption and primary-write failures must leave
	// the backup untouched, especially when the primary is itself incomplete.
	existing, readErr := c.fs.ReadFile(c.apiTokensFile)
	if err := c.writeConfigFileLocked(c.apiTokensFile, data, 0600); err != nil {
		return fmt.Errorf("persist api tokens file %s: %w", c.apiTokensFile, err)
	}
	// The backup remains best effort: once the primary commits, a backup
	// failure must not make callers roll back live credentials to old state.
	// During import both writes remain staged in the existing transaction.
	if readErr == nil && len(existing) > 0 {
		if err := c.writeConfigBackupLocked(c.apiTokensFile+".backup", existing, 0600); err != nil {
			log.Warn().Err(err).Msg("Failed to create API token backup file")
		}
	}
	return nil
}

// normalizeAlertDefaults applies shared normalization logic to an AlertConfig.
// Called by both SaveAlertConfig and LoadAlertConfig to avoid duplicating the
// same validation and defaulting code.
func normalizeAlertDefaults(config *alerts.AlertConfig) {
	alerts.NormalizeAlertConfigAliases(config)

	// Storage threshold
	config.StorageDefault = *alerts.NormalizeHysteresisThreshold(&config.StorageDefault, 85, 80, "storage")

	if config.MinimumDelta <= 0 {
		config.MinimumDelta = 2.0
	}
	if config.SuppressionWindow <= 0 {
		config.SuppressionWindow = 5
	}
	if config.HysteresisMargin <= 0 {
		config.HysteresisMargin = 5.0
	}

	// Agent defaults
	config.AgentDefaults.CPU = alerts.NormalizeHysteresisThreshold(config.AgentDefaults.CPU, 80, 75, "agent.cpu")
	config.AgentDefaults.Memory = alerts.NormalizeHysteresisThreshold(config.AgentDefaults.Memory, 85, 80, "agent.memory")
	config.AgentDefaults.Disk = alerts.NormalizeHysteresisThreshold(config.AgentDefaults.Disk, 90, 85, "agent.disk")

	// Time thresholds
	config.MetricTimeThresholds = alerts.NormalizeMetricTimeThresholds(config.MetricTimeThresholds)
	config.MetricEvaluationWindows = alerts.NormalizeMetricEvaluationWindows(config.MetricEvaluationWindows)
	if config.TimeThresholds == nil {
		config.TimeThresholds = make(map[string]int)
	}
	defaultDelay := 5
	// Zero means no delay, as the alert manager reads it
	// (alerts.Manager.UpdateConfig keeps it); only a missing or negative
	// delay takes the default.
	ensureDelay := func(key string) {
		if delay, ok := config.TimeThresholds[key]; !ok || delay < 0 {
			config.TimeThresholds[key] = defaultDelay
		}
	}
	ensureDelay("guest")
	ensureDelay("node")
	ensureDelay("agent")
	ensureDelay("storage")
	ensureDelay("pbs")
	if delay, ok := config.TimeThresholds["all"]; ok && delay < 0 {
		config.TimeThresholds["all"] = defaultDelay
	}

	// Docker and PMG count thresholds decode unset when the JSON omits them
	// (an import or an alerts.json older than the field); resolve that marker
	// here so it never reaches disk, where it would read back as Off.
	alerts.NormalizeDockerDefaults(config)
	alerts.NormalizePMGDefaults(config)

	// Snapshot defaults
	if config.SnapshotDefaults.WarningDays < 0 {
		config.SnapshotDefaults.WarningDays = 0
	}
	if config.SnapshotDefaults.CriticalDays < 0 {
		config.SnapshotDefaults.CriticalDays = 0
	}
	if config.SnapshotDefaults.CriticalDays > 0 && config.SnapshotDefaults.WarningDays > config.SnapshotDefaults.CriticalDays {
		config.SnapshotDefaults.WarningDays = config.SnapshotDefaults.CriticalDays
	}
	if config.SnapshotDefaults.CriticalSizeGiB < 0 {
		config.SnapshotDefaults.CriticalSizeGiB = 0
	}
	if config.SnapshotDefaults.WarningSizeGiB < 0 {
		config.SnapshotDefaults.WarningSizeGiB = 0
	}
	if config.SnapshotDefaults.CriticalSizeGiB > 0 && config.SnapshotDefaults.WarningSizeGiB > config.SnapshotDefaults.CriticalSizeGiB {
		config.SnapshotDefaults.WarningSizeGiB = config.SnapshotDefaults.CriticalSizeGiB
	}
	if config.SnapshotDefaults.CriticalSizeGiB == 0 && config.SnapshotDefaults.WarningSizeGiB > 0 {
		config.SnapshotDefaults.CriticalSizeGiB = config.SnapshotDefaults.WarningSizeGiB
	}

	// Backup defaults
	if config.BackupDefaults.WarningDays < 0 {
		config.BackupDefaults.WarningDays = 0
	}
	if config.BackupDefaults.CriticalDays < 0 {
		config.BackupDefaults.CriticalDays = 0
	}
	if config.BackupDefaults.CriticalDays > 0 && config.BackupDefaults.WarningDays > config.BackupDefaults.CriticalDays {
		config.BackupDefaults.WarningDays = config.BackupDefaults.CriticalDays
	}
	if config.BackupDefaults.AlertOrphaned == nil {
		alertOrphaned := true
		config.BackupDefaults.AlertOrphaned = &alertOrphaned
	}

	// Deduplicate IgnoreVMIDs
	if len(config.BackupDefaults.IgnoreVMIDs) > 0 {
		seen := make(map[string]struct{}, len(config.BackupDefaults.IgnoreVMIDs))
		normalized := make([]string, 0, len(config.BackupDefaults.IgnoreVMIDs))
		for _, entry := range config.BackupDefaults.IgnoreVMIDs {
			value := strings.TrimSpace(entry)
			if value == "" {
				continue
			}
			if _, exists := seen[value]; exists {
				continue
			}
			seen[value] = struct{}{}
			normalized = append(normalized, value)
		}
		config.BackupDefaults.IgnoreVMIDs = normalized
	}

	config.DockerIgnoredContainerPrefixes = alerts.NormalizeDockerIgnoredPrefixes(config.DockerIgnoredContainerPrefixes)

	alerts.NormalizeRecoveryOverrides(config)
}

// SaveAlertConfig saves alert configuration to file
func (c *ConfigPersistence) SaveAlertConfig(config alerts.AlertConfig) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	// Normalize a copy. Callers hand in alerts.Manager.GetConfig() snapshots
	// and configs they have just applied to the manager, so normalizing their
	// maps and threshold pointers in place wrote into the running config.
	config = config.Clone()

	// Save-specific: normalize override clear values before shared defaults run
	if config.MinimumDelta <= 0 {
		margin := config.HysteresisMargin
		if margin <= 0 {
			margin = 5.0
		}
		for id, override := range config.Overrides {
			if override.Usage != nil {
				if override.Usage.Clear <= 0 {
					override.Usage.Clear = override.Usage.Trigger - margin
					if override.Usage.Clear < 0 {
						override.Usage.Clear = 0
					}
				}
				config.Overrides[id] = override
			}
		}
	}

	normalizeAlertDefaults(&config)
	config.AlertHygieneDefaultsMigrated = true

	data, err := json.Marshal(config)
	if err != nil {
		return fmt.Errorf("marshal alert config: %w", err)
	}

	if err := c.EnsureConfigDir(); err != nil {
		return fmt.Errorf("prepare config directory for alert config: %w", err)
	}

	if err := c.writeConfigFileLocked(c.alertFile, data, 0600); err != nil {
		return fmt.Errorf("persist alert config: %w", err)
	}

	log.Info().Str("file", c.alertFile).Msg("Alert configuration saved")
	return nil
}

// LoadAlertConfig loads alert configuration from file
func (c *ConfigPersistence) LoadAlertConfig() (*alerts.AlertConfig, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	data, err := c.fs.ReadFile(c.alertFile)
	if err != nil {
		if os.IsNotExist(err) {
			// A fresh install has no alerts.json yet. It starts from the alert
			// manager's factory configuration; a second literal here left out
			// Docker container thresholds, so they loaded as Off. Activation
			// is a stored decision, not a factory value: leaving it unset lets
			// UpdateConfig keep a running manager's state.
			config := alerts.DefaultAlertConfig()
			config.ActivationState = ""
			return &config, nil
		}
		return nil, err
	}

	var config alerts.AlertConfig
	if err := json.Unmarshal(data, &config); err != nil {
		return nil, err
	}

	// For empty config files ({}), enable alerts by default
	// This handles the case where the file exists but is empty
	if string(data) == "{}" {
		config.Enabled = true
	}

	// Load-specific: back-fill legacy alert schedule defaults for configs saved
	// before these fields existed (pre-5.1.12). Because Go unmarshals a missing
	// field to its zero value, we probe the raw JSON to distinguish "field
	// absent" (apply default) from "explicitly set to 0/false" (preserve it).
	defaultSchedule := alerts.ScheduleConfig{
		Cooldown:        5,
		MaxAlertsHour:   10,
		InitialNotify:   "all",
		NotifyOnResolve: true,
		Grouping: alerts.GroupingConfig{
			Enabled: true,
			Window:  30,
			ByNode:  true,
			ByGuest: false,
		},
	}
	var presence alertSchedulePresence
	// Ignore error here as we've already unmarshaled successfully above.
	if json.Unmarshal(data, &presence) == nil {
		sched := presence.Schedule
		if sched == nil || sched.Cooldown == nil {
			config.Schedule.Cooldown = defaultSchedule.Cooldown
		}
		if sched == nil || sched.MaxAlertsHour == nil {
			config.Schedule.MaxAlertsHour = defaultSchedule.MaxAlertsHour
		}
		if sched == nil || sched.InitialNotify == nil {
			config.Schedule.InitialNotify = defaultSchedule.InitialNotify
		}
		if sched == nil || sched.NotifyOnResolve == nil {
			config.Schedule.NotifyOnResolve = defaultSchedule.NotifyOnResolve
		}
		if sched == nil || sched.Grouping == nil {
			config.Schedule.Grouping = defaultSchedule.Grouping
		} else {
			if sched.Grouping.Enabled == nil {
				config.Schedule.Grouping.Enabled = defaultSchedule.Grouping.Enabled
			}
			if sched.Grouping.Window == nil {
				config.Schedule.Grouping.Window = defaultSchedule.Grouping.Window
			}
			if sched.Grouping.ByNode == nil {
				config.Schedule.Grouping.ByNode = defaultSchedule.Grouping.ByNode
			}
			if sched.Grouping.ByGuest == nil {
				config.Schedule.Grouping.ByGuest = defaultSchedule.Grouping.ByGuest
			}
		}

		// Load-specific one-time recovery for flapping detection and alert TTL
		// cleanup. Before f7ac26b573, every Thresholds-page save omitted these
		// fields (the UI has no controls for them) and persisted false/0/0/0 to
		// alerts.json. Recover factory noise-protection defaults once for
		// configs written before AlertHygieneDefaultsMigrated existed; once the
		// marker is true, explicit false/0 settings are preserved verbatim.
		if presence.AlertHygieneDefaultsMigrated == nil || !*presence.AlertHygieneDefaultsMigrated {
			defaults := alerts.DefaultAlertConfig()
			allZeroedByLegacySave := !config.FlappingEnabled &&
				config.MaxAlertAgeDays == 0 &&
				config.MaxAcknowledgedAgeDays == 0 &&
				config.AutoAcknowledgeAfterHours == 0
			if presence.FlappingEnabled == nil || allZeroedByLegacySave {
				config.FlappingEnabled = defaults.FlappingEnabled
			}
			if presence.MaxAlertAgeDays == nil || allZeroedByLegacySave {
				config.MaxAlertAgeDays = defaults.MaxAlertAgeDays
			}
			if presence.MaxAcknowledgedAgeDays == nil || allZeroedByLegacySave {
				config.MaxAcknowledgedAgeDays = defaults.MaxAcknowledgedAgeDays
			}
			config.AlertHygieneDefaultsMigrated = true
		}
	}

	// Load-specific: NodeDefaults.Temperature normalization
	config.NodeDefaults.Temperature = alerts.NormalizeHysteresisThreshold(config.NodeDefaults.Temperature, 80, 75, "node.temperature")

	// Shared normalization (storage, host defaults, time thresholds, snapshots, backups, etc.)
	normalizeAlertDefaults(&config)

	// Load-specific: Default indicator thresholds for dashboard
	if config.BackupDefaults.FreshHours <= 0 {
		config.BackupDefaults.FreshHours = 24
	}
	if config.BackupDefaults.StaleHours <= 0 {
		config.BackupDefaults.StaleHours = 72
	}
	if config.BackupDefaults.StaleHours < config.BackupDefaults.FreshHours {
		config.BackupDefaults.StaleHours = config.BackupDefaults.FreshHours
	}

	// Load-specific migration: Set I/O metrics to Off (0) if they have old default values
	if config.GuestDefaults.DiskRead != nil && config.GuestDefaults.DiskRead.Trigger == 150 {
		config.GuestDefaults.DiskRead = &alerts.HysteresisThreshold{Trigger: 0, Clear: 0}
	}
	if config.GuestDefaults.DiskWrite != nil && config.GuestDefaults.DiskWrite.Trigger == 150 {
		config.GuestDefaults.DiskWrite = &alerts.HysteresisThreshold{Trigger: 0, Clear: 0}
	}
	if config.GuestDefaults.NetworkIn != nil && config.GuestDefaults.NetworkIn.Trigger == 200 {
		config.GuestDefaults.NetworkIn = &alerts.HysteresisThreshold{Trigger: 0, Clear: 0}
	}
	if config.GuestDefaults.NetworkOut != nil && config.GuestDefaults.NetworkOut.Trigger == 200 {
		config.GuestDefaults.NetworkOut = &alerts.HysteresisThreshold{Trigger: 0, Clear: 0}
	}

	log.Info().
		Str("file", c.alertFile).
		Bool("enabled", config.Enabled).
		Msg("Alert configuration loaded")
	return &config, nil
}

// SaveEmailConfig saves email configuration to file (encrypted)
func (c *ConfigPersistence) SaveEmailConfig(config notifications.EmailConfig) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	// Marshal to JSON first
	data, err := json.Marshal(config)
	if err != nil {
		return fmt.Errorf("marshal email config: %w", err)
	}

	if err := c.EnsureConfigDir(); err != nil {
		return fmt.Errorf("prepare config directory for email config: %w", err)
	}

	// Encrypt if crypto manager is available
	if c.crypto != nil {
		encrypted, err := c.crypto.Encrypt(data)
		if err != nil {
			return fmt.Errorf("encrypt email config: %w", err)
		}
		data = encrypted
	}

	// Save with restricted permissions (owner read/write only)
	if err := c.writeConfigFileLocked(c.emailFile, data, 0600); err != nil {
		return fmt.Errorf("persist email config: %w", err)
	}

	log.Info().
		Str("file", c.emailFile).
		Bool("encrypted", c.crypto != nil).
		Msg("Email configuration saved")
	return nil
}

// LoadEmailConfig loads email configuration from file (decrypts if encrypted)
func (c *ConfigPersistence) LoadEmailConfig() (*notifications.EmailConfig, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	var config notifications.EmailConfig
	migratedPlaintext, _, err := loadEncryptedJSONLocked(c, c.emailFile, &config, "email config")
	if err != nil {
		if os.IsNotExist(err) {
			// Return empty config if encrypted file doesn't exist
			return &notifications.EmailConfig{
				Enabled:  false,
				SMTPPort: 587,
				TLS:      true,
				To:       []string{},
			}, nil
		}
		return nil, err
	}

	if migratedPlaintext {
		jsonData, err := json.Marshal(config)
		if err != nil {
			return nil, fmt.Errorf("marshal email config migration rewrite: %w", err)
		}
		if err := rewriteEncryptedJSONLocked(c, c.emailFile, jsonData, "email config migration rewrite"); err != nil {
			return nil, err
		}
	}

	log.Info().
		Str("file", c.emailFile).
		Bool("encrypted", c.crypto != nil).
		Msg("Email configuration loaded")
	return &config, nil
}

// SaveAppriseConfig saves Apprise configuration to file (encrypted if available)
func (c *ConfigPersistence) SaveAppriseConfig(config notifications.AppriseConfig) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	config = notifications.NormalizeAppriseConfig(config)

	data, err := json.Marshal(config)
	if err != nil {
		return fmt.Errorf("marshal apprise config: %w", err)
	}

	if err := c.EnsureConfigDir(); err != nil {
		return fmt.Errorf("prepare config directory for apprise config: %w", err)
	}

	if c.crypto != nil {
		encrypted, err := c.crypto.Encrypt(data)
		if err != nil {
			return fmt.Errorf("encrypt apprise config: %w", err)
		}
		data = encrypted
	}

	if err := c.writeConfigFileLocked(c.appriseFile, data, 0600); err != nil {
		return fmt.Errorf("persist apprise config: %w", err)
	}

	log.Info().
		Str("file", c.appriseFile).
		Bool("encrypted", c.crypto != nil).
		Msg("Apprise configuration saved")
	return nil
}

// LoadAppriseConfig loads Apprise configuration from file (decrypts if encrypted)
func (c *ConfigPersistence) LoadAppriseConfig() (*notifications.AppriseConfig, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	var config notifications.AppriseConfig
	migratedPlaintext, _, err := loadEncryptedJSONLocked(c, c.appriseFile, &config, "apprise config")
	if err != nil {
		if os.IsNotExist(err) {
			defaultCfg := notifications.AppriseConfig{
				Enabled:        false,
				Mode:           notifications.AppriseModeCLI,
				Targets:        []string{},
				CLIPath:        "apprise",
				TimeoutSeconds: 15,
				APIKeyHeader:   "X-API-KEY",
			}
			return &defaultCfg, nil
		}
		return nil, err
	}

	if migratedPlaintext {
		jsonData, err := json.Marshal(config)
		if err != nil {
			return nil, fmt.Errorf("marshal apprise config migration rewrite: %w", err)
		}
		if err := rewriteEncryptedJSONLocked(c, c.appriseFile, jsonData, "apprise config migration rewrite"); err != nil {
			return nil, err
		}
	}

	normalized := notifications.NormalizeAppriseConfig(config)

	log.Info().
		Str("file", c.appriseFile).
		Bool("encrypted", c.crypto != nil).
		Msg("Apprise configuration loaded")
	return &normalized, nil
}

// SaveDeadManConfig stores the credential-bearing external watchdog URL in
// the same encrypted destination boundary as email, Apprise, and webhooks.
func (c *ConfigPersistence) SaveDeadManConfig(config notifications.DeadManConfig) error {
	config = notifications.NormalizeDeadManConfig(config)
	if err := notifications.ValidateDeadManPingURL(config.PingURL); err != nil {
		return err
	}
	if err := saveJSON(c, c.deadManFile, config, true); err != nil {
		return err
	}
	log.Info().Str("file", c.deadManFile).Bool("configured", config.PingURL != "").Msg("Dead-man configuration saved")
	return nil
}

// LoadDeadManConfig loads and, when necessary, migrates the encrypted
// external watchdog configuration.
func (c *ConfigPersistence) LoadDeadManConfig() (*notifications.DeadManConfig, error) {
	var config notifications.DeadManConfig
	if err := loadJSON(c, c.deadManFile, true, &config); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &notifications.DeadManConfig{}, nil
		}
		return nil, err
	}
	config = notifications.NormalizeDeadManConfig(config)
	if err := notifications.ValidateDeadManPingURL(config.PingURL); err != nil {
		return nil, err
	}
	log.Info().Str("file", c.deadManFile).Bool("configured", config.PingURL != "").Msg("Dead-man configuration loaded")
	return &config, nil
}

// SaveWebhooks saves webhook configurations to file
func (c *ConfigPersistence) SaveWebhooks(webhooks []notifications.WebhookConfig) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	webhooks = normalizeWebhookConfigs(webhooks)

	data, err := json.Marshal(webhooks)
	if err != nil {
		return fmt.Errorf("marshal webhooks config: %w", err)
	}

	if err := c.EnsureConfigDir(); err != nil {
		return fmt.Errorf("prepare config directory for webhooks: %w", err)
	}

	// Encrypt if crypto manager is available
	if c.crypto != nil {
		encrypted, err := c.crypto.Encrypt(data)
		if err != nil {
			return fmt.Errorf("encrypt webhooks config: %w", err)
		}
		data = encrypted
	}

	if err := c.writeConfigFileLocked(c.webhookFile, data, 0600); err != nil {
		return fmt.Errorf("persist webhooks config: %w", err)
	}

	log.Info().Str("file", c.webhookFile).
		Int("count", len(webhooks)).
		Bool("encrypted", c.crypto != nil).
		Msg("Webhooks saved")
	return nil
}

// LoadWebhooks loads webhook configurations from file (decrypts if encrypted)
func (c *ConfigPersistence) LoadWebhooks() ([]notifications.WebhookConfig, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	// First try to load from encrypted file
	data, err := c.fs.ReadFile(c.webhookFile)
	if err != nil {
		if os.IsNotExist(err) {
			// Check for legacy unencrypted file
			legacyFile := filepath.Join(c.configDir, "webhooks.json")
			legacyData, legacyErr := c.fs.ReadFile(legacyFile)
			if legacyErr == nil {
				// Legacy file exists, parse it
				var webhooks []notifications.WebhookConfig
				if err := json.Unmarshal(legacyData, &webhooks); err == nil {
					webhooks = normalizeWebhookConfigs(webhooks)
					log.Info().
						Str("file", legacyFile).
						Int("count", len(webhooks)).
						Msg("Found unencrypted webhooks - migrating to encrypted storage")

					if err := rewriteEncryptedSliceLocked(c, c.webhookFile, webhooks, "legacy webhook migration rewrite"); err != nil {
						return nil, err
					}
					backupFile := legacyFile + ".backup"
					if err := c.fs.Rename(legacyFile, backupFile); err != nil {
						log.Warn().Err(err).Str("file", legacyFile).Msg("Failed to back up legacy webhooks file after migration")
					}
					return webhooks, nil
				}
			}
			// No webhooks file exists
			return []notifications.WebhookConfig{}, nil
		}
		return nil, err
	}

	// Decrypt if crypto manager is available
	if c.crypto != nil {
		decrypted, err := c.crypto.Decrypt(data)
		if err != nil {
			// Try parsing as plain JSON (migration case)
			var webhooks []notifications.WebhookConfig
			if jsonErr := json.Unmarshal(data, &webhooks); jsonErr == nil {
				webhooks = normalizeWebhookConfigs(webhooks)
				log.Info().
					Str("file", c.webhookFile).
					Int("count", len(webhooks)).
					Msg("Loaded unencrypted webhooks - rewriting encrypted storage")
				if err := rewriteEncryptedSliceLocked(c, c.webhookFile, webhooks, "webhook migration rewrite"); err != nil {
					return nil, err
				}
				return webhooks, nil
			}
			return nil, fmt.Errorf("failed to decrypt webhooks: %w", err)
		}
		data = decrypted
	}

	var webhooks []notifications.WebhookConfig
	if err := json.Unmarshal(data, &webhooks); err != nil {
		return nil, err
	}
	webhooks = normalizeWebhookConfigs(webhooks)

	log.Info().
		Str("file", c.webhookFile).
		Int("count", len(webhooks)).
		Bool("encrypted", c.crypto != nil).
		Msg("Webhooks loaded")
	return webhooks, nil
}

func normalizeWebhookConfigs(webhooks []notifications.WebhookConfig) []notifications.WebhookConfig {
	if len(webhooks) == 0 {
		return []notifications.WebhookConfig{}
	}

	normalized := make([]notifications.WebhookConfig, 0, len(webhooks))
	for _, webhook := range webhooks {
		normalized = append(normalized, notifications.NormalizeWebhookConfig(webhook))
	}
	return normalized
}

// MigrateWebhooksIfNeeded checks for legacy webhooks.json and migrates to encrypted format
func (c *ConfigPersistence) MigrateWebhooksIfNeeded() error {
	// Check if encrypted file already exists
	if _, err := c.fs.Stat(c.webhookFile); err == nil {
		// Encrypted file exists, no migration needed
		return nil
	}

	// Check for legacy unencrypted file
	legacyFile := filepath.Join(c.configDir, "webhooks.json")
	legacyData, err := c.fs.ReadFile(legacyFile)
	if err != nil {
		if os.IsNotExist(err) {
			// No legacy file, nothing to migrate
			return nil
		}
		return fmt.Errorf("failed to read legacy webhooks file: %w", err)
	}

	// Parse legacy webhooks
	var webhooks []notifications.WebhookConfig
	if err := json.Unmarshal(legacyData, &webhooks); err != nil {
		return fmt.Errorf("failed to parse legacy webhooks: %w", err)
	}

	log.Info().
		Str("from", legacyFile).
		Str("to", c.webhookFile).
		Int("count", len(webhooks)).
		Msg("Migrating webhooks to encrypted format")

	// Save to encrypted file
	if err := c.SaveWebhooks(webhooks); err != nil {
		return fmt.Errorf("failed to save encrypted webhooks: %w", err)
	}

	// Create backup of original file
	backupFile := legacyFile + ".backup"
	if err := c.fs.Rename(legacyFile, backupFile); err != nil {
		log.Warn().Err(err).Msg("Failed to rename legacy webhooks file to backup")
	} else {
		log.Info().Str("backup", backupFile).Msg("Legacy webhooks file backed up")
	}

	return nil
}

// NodesConfig represents the saved nodes configuration
type NodesConfig struct {
	PVEInstances []PVEInstance `json:"pveInstances"`
	PBSInstances []PBSInstance `json:"pbsInstances"`
	PMGInstances []PMGInstance `json:"pmgInstances"`
}

func nodeConfigFieldPresent(instances []map[string]json.RawMessage, index int, field string) bool {
	if index < 0 || index >= len(instances) {
		return false
	}
	for key := range instances[index] {
		if strings.EqualFold(key, field) {
			return true
		}
	}
	return false
}

// SystemSettings represents system configuration settings
type SystemSettings struct {
	PVEPollingInterval           int                  `json:"pvePollingInterval"` // PVE polling interval in seconds
	PBSPollingInterval           int                  `json:"pbsPollingInterval"` // PBS polling interval in seconds
	PMGPollingInterval           int                  `json:"pmgPollingInterval"` // PMG polling interval in seconds
	BackupPollingInterval        int                  `json:"backupPollingInterval,omitempty"`
	BackupPollingEnabled         *bool                `json:"backupPollingEnabled,omitempty"`
	AdaptivePollingEnabled       *bool                `json:"adaptivePollingEnabled,omitempty"`
	AdaptivePollingBaseInterval  int                  `json:"adaptivePollingBaseInterval,omitempty"`
	AdaptivePollingMinInterval   int                  `json:"adaptivePollingMinInterval,omitempty"`
	AdaptivePollingMaxInterval   int                  `json:"adaptivePollingMaxInterval,omitempty"`
	FrontendPort                 int                  `json:"frontendPort,omitempty"`
	AllowedOrigins               string               `json:"allowedOrigins,omitempty"`
	ConnectionTimeout            int                  `json:"connectionTimeout,omitempty"`
	UpdateChannel                string               `json:"updateChannel,omitempty"`
	AutoUpdateEnabled            bool                 `json:"autoUpdateEnabled"` // Removed omitempty so false is saved
	AutoUpdatePreviewConsent     bool                 `json:"autoUpdatePreviewConsent,omitempty"`
	AutoUpdateProConsent         bool                 `json:"autoUpdateProConsent,omitempty"`
	LogLevel                     string               `json:"logLevel,omitempty"`
	DiscoveryEnabled             bool                 `json:"discoveryEnabled"`
	DiscoverySubnet              string               `json:"discoverySubnet,omitempty"`
	DiscoveryConfig              DiscoveryConfig      `json:"discoveryConfig"`
	Theme                        string               `json:"theme,omitempty"`               // User theme preference: "light", "dark", or empty for system default
	FullWidthMode                bool                 `json:"fullWidthMode"`                 // Full-width layout mode preference
	AllowEmbedding               bool                 `json:"allowEmbedding"`                // Allow iframe embedding
	AllowedEmbedOrigins          string               `json:"allowedEmbedOrigins,omitempty"` // Comma-separated list of allowed origins for embedding
	TemperatureMonitoringEnabled bool                 `json:"temperatureMonitoringEnabled"`
	DNSCacheTimeout              int                  `json:"dnsCacheTimeout,omitempty"`            // DNS cache timeout in seconds (0 = default 5 minutes)
	SSHPort                      int                  `json:"sshPort,omitempty"`                    // Default SSH port for temperature monitoring (0 = use 22)
	WebhookAllowedPrivateCIDRs   string               `json:"webhookAllowedPrivateCIDRs,omitempty"` // Comma-separated list of private CIDR ranges allowed for webhooks (e.g., "192.168.1.0/24,10.0.0.0/8")
	HideLocalLogin               bool                 `json:"hideLocalLogin"`                       // Hide local login form (username/password)
	PublicURL                    string               `json:"publicURL,omitempty"`                  // Public URL for email notifications (e.g., http://198.51.100.100:8080)
	ReportBranding               *ReportBrandSettings `json:"reportBranding,omitempty"`             // Optional per-workspace report branding override

	// Metrics retention configuration (in hours)
	// These control how long historical metrics are stored at each aggregation tier.
	// Longer retention enables trend analysis but increases storage usage.
	MetricsRetentionRawHours    int `json:"metricsRetentionRawHours,omitempty"`    // Raw data (~5s intervals), default: 2 hours
	MetricsRetentionMinuteHours int `json:"metricsRetentionMinuteHours,omitempty"` // Minute averages, default: 24 hours
	MetricsRetentionHourlyDays  int `json:"metricsRetentionHourlyDays,omitempty"`  // Hourly averages, default: 7 days
	MetricsRetentionDailyDays   int `json:"metricsRetentionDailyDays,omitempty"`   // Daily averages, default: 90 days

	// Docker update control - server-wide settings
	// These allow admins to control Docker update features globally, addressing concerns
	// about Pulse being a "monitoring-first" tool vs an orchestration tool.
	DisableDockerUpdateActions bool `json:"disableDockerUpdateActions"` // Hide update buttons while still detecting updates

	// Proxmox guest Docker inventory - server-wide opt-in for discovering Docker
	// inside LXC guests through a node agent's bounded pct exec probes. Default
	// off; the PULSE_ENABLE_PROXMOX_GUEST_DOCKER_INVENTORY environment variable
	// overrides and locks this setting when set.
	EnableProxmoxGuestDockerInventory bool `json:"enableProxmoxGuestDockerInventory"`

	// UX + privacy knobs (server-wide)
	ReduceProUpsellNoise bool `json:"reduceProUpsellNoise,omitempty"` // Legacy compatibility preference for proactive commercial prompts

	// Telemetry (enabled by default, opt-out)
	TelemetryEnabled *bool `json:"telemetryEnabled,omitempty"` // Send outbound usage telemetry (rotating pseudonymous install ID, version, resource counts, feature flags)

	// APIToken is not persisted in system settings; API tokens are managed in api_tokens.json.
}

// ReportBrandSettings stores optional report-brand override material for this
// Pulse runtime. In provider-hosted MSP each runtime is one client workspace,
// so this is naturally per-client without special reporting plumbing.
type ReportBrandSettings struct {
	DisplayName string `json:"displayName,omitempty"`
	LogoPath    string `json:"logoPath,omitempty"`
	LogoBase64  string `json:"logoBase64,omitempty"`
	LogoFormat  string `json:"logoFormat,omitempty"`
}

// DefaultSystemSettings returns a SystemSettings struct populated with sane defaults.
func DefaultSystemSettings() *SystemSettings {
	defaultDiscovery := DefaultDiscoveryConfig()
	return &SystemSettings{
		PVEPollingInterval:           10,
		PBSPollingInterval:           60,
		PMGPollingInterval:           60,
		AutoUpdateEnabled:            false,
		DiscoveryEnabled:             false,
		DiscoverySubnet:              "auto",
		DiscoveryConfig:              defaultDiscovery,
		AllowEmbedding:               false,
		TemperatureMonitoringEnabled: true,
		DNSCacheTimeout:              300, // Default: 5 minutes (300 seconds)
	}
}

// SaveNodesConfig saves nodes configuration to file (encrypted)
func (c *ConfigPersistence) SaveNodesConfig(pveInstances []PVEInstance, pbsInstances []PBSInstance, pmgInstances []PMGInstance) error {
	return c.saveNodesConfig(pveInstances, pbsInstances, pmgInstances, false)
}

// SaveNodesConfigAllowEmpty saves nodes configuration even when all nodes are removed.
// Use sparingly for explicit administrative actions (e.g. deleting the final node).
func (c *ConfigPersistence) SaveNodesConfigAllowEmpty(pveInstances []PVEInstance, pbsInstances []PBSInstance, pmgInstances []PMGInstance) error {
	return c.saveNodesConfig(pveInstances, pbsInstances, pmgInstances, true)
}

func (c *ConfigPersistence) saveNodesConfig(pveInstances []PVEInstance, pbsInstances []PBSInstance, pmgInstances []PMGInstance, allowEmpty bool) error {
	// CRITICAL: Prevent saving empty nodes when in mock mode
	// Mock mode should NEVER modify real node configuration
	if mock.IsMockEnabled() {
		log.Warn().Msg("Skipping nodes save - mock mode is enabled")
		return nil // Silently succeed to prevent errors but don't save
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	// CRITICAL: Never save empty nodes configuration
	// This prevents data loss from accidental wipes
	if !allowEmpty && len(pveInstances) == 0 && len(pbsInstances) == 0 && len(pmgInstances) == 0 {
		// If we're replacing an existing non-empty config, block the wipe.
		// We must not call LoadNodesConfig here because it acquires c.mu again.
		if _, err := c.fs.Stat(c.nodesFile); err == nil {
			data, err := c.fs.ReadFile(c.nodesFile)
			if err != nil {
				return fmt.Errorf("refusing to save empty nodes config: failed to read existing nodes config: %w", err)
			}
			if c.crypto != nil {
				decrypted, err := c.crypto.Decrypt(data)
				if err != nil {
					return fmt.Errorf("refusing to save empty nodes config: existing nodes config is not decryptable: %w", err)
				}
				data = decrypted
			}

			var existing NodesConfig
			if err := json.Unmarshal(data, &existing); err != nil {
				return fmt.Errorf("refusing to save empty nodes config: existing nodes config is not parseable: %w", err)
			}

			if len(existing.PVEInstances) > 0 || len(existing.PBSInstances) > 0 || len(existing.PMGInstances) > 0 {
				log.Error().
					Int("existing_pve", len(existing.PVEInstances)).
					Int("existing_pbs", len(existing.PBSInstances)).
					Int("existing_pmg", len(existing.PMGInstances)).
					Msg("BLOCKED attempt to save empty nodes config - would delete existing nodes!")
				return fmt.Errorf("refusing to save empty nodes config when %d nodes exist",
					len(existing.PVEInstances)+len(existing.PBSInstances)+len(existing.PMGInstances))
			}
		}
	}

	config := NodesConfig{
		PVEInstances: pveInstances,
		PBSInstances: pbsInstances,
		PMGInstances: pmgInstances,
	}

	data, err := json.Marshal(config)
	if err != nil {
		return fmt.Errorf("marshal nodes config: %w", err)
	}

	if err := c.EnsureConfigDir(); err != nil {
		return fmt.Errorf("prepare config directory for nodes config: %w", err)
	}

	// Create TIMESTAMPED backup of existing file before overwriting (if it exists and has content)
	// This ensures we keep multiple backups and can recover from disasters
	if info, err := c.fs.Stat(c.nodesFile); err == nil && info.Size() > 0 {
		// Create timestamped backup
		timestampedBackup := fmt.Sprintf("%s.backup-%s", c.nodesFile, time.Now().Format("20060102-150405"))
		if backupData, err := c.fs.ReadFile(c.nodesFile); err == nil {
			if err := c.writeConfigBackupLocked(timestampedBackup, backupData, 0600); err != nil {
				log.Warn().Err(err).Msg("Failed to create timestamped backup of nodes config")
			} else {
				log.Info().Str("backup", timestampedBackup).Msg("Created timestamped backup of nodes config")
			}
		}

		// Also maintain a "latest" backup for quick recovery
		latestBackup := c.nodesFile + ".backup"
		if backupData, err := c.fs.ReadFile(c.nodesFile); err == nil {
			if err := c.writeConfigBackupLocked(latestBackup, backupData, 0600); err != nil {
				log.Warn().Err(err).Msg("Failed to create latest backup of nodes config")
			}
		}

		// Imports prune only after the entire archive commits. A failed
		// recovery must not delete an older, still usable backup.
		if c.tx == nil {
			c.cleanupOldBackups(c.nodesFile + ".backup-*")
		}
	}

	// Encrypt if crypto manager is available
	if c.crypto != nil {
		encrypted, err := c.crypto.Encrypt(data)
		if err != nil {
			return fmt.Errorf("encrypt nodes config: %w", err)
		}
		data = encrypted
	}

	if err := c.writeConfigFileLocked(c.nodesFile, data, 0600); err != nil {
		return fmt.Errorf("persist nodes config: %w", err)
	}

	log.Info().Str("file", c.nodesFile).
		Int("pve", len(pveInstances)).
		Int("pbs", len(pbsInstances)).
		Int("pmg", len(pmgInstances)).
		Bool("encrypted", c.crypto != nil).
		Msg("Nodes configuration saved")
	return nil
}

// persistEmptyRecoveryConfig writes an empty NodesConfig to the nodes file.
// Used during recovery scenarios when the existing config is corrupted.
func (c *ConfigPersistence) persistEmptyRecoveryConfig(config *NodesConfig) {
	emptyData, marshalErr := json.Marshal(config)
	if marshalErr != nil {
		log.Error().Err(marshalErr).Msg("Failed to marshal empty recovery nodes config")
		return
	}

	if c.crypto != nil {
		encryptedData, encryptErr := c.crypto.Encrypt(emptyData)
		if encryptErr != nil {
			log.Error().Err(encryptErr).Msg("Failed to encrypt empty recovery nodes config")
			return
		}
		emptyData = encryptedData
	}

	if writeErr := c.fs.WriteFile(c.nodesFile, emptyData, 0600); writeErr != nil {
		log.Error().Err(writeErr).Str("file", c.nodesFile).Msg("Failed to persist empty recovery nodes config")
	}
}

// LoadNodesConfig loads nodes configuration from file (decrypts if encrypted)
func (c *ConfigPersistence) LoadNodesConfig() (*NodesConfig, error) {
	c.mu.RLock()
	unlocked := false
	defer func() {
		if !unlocked {
			c.mu.RUnlock()
		}
	}()

	data, err := c.fs.ReadFile(c.nodesFile)
	if err != nil {
		if os.IsNotExist(err) {
			// Return empty config if encrypted file doesn't exist
			log.Info().Msg("No encrypted nodes configuration found, returning empty config")
			return &NodesConfig{
				PVEInstances: []PVEInstance{},
				PBSInstances: []PBSInstance{},
				PMGInstances: []PMGInstance{},
			}, nil
		}
		return nil, fmt.Errorf("read nodes config: %w", err)
	}

	plaintextMigrated := false
	// Decrypt if crypto manager is available
	if c.crypto != nil {
		decrypted, err := c.crypto.Decrypt(data)
		if err != nil {
			// Accept plaintext nodes.enc only as migration input. If the payload still
			// parses, keep it in memory and let the canonical save path rewrite
			// encrypted storage below. Otherwise continue into corruption recovery.
			var plaintext NodesConfig
			if jsonErr := json.Unmarshal(data, &plaintext); jsonErr == nil {
				log.Warn().
					Err(err).
					Str("file", c.nodesFile).
					Msg("Failed to decrypt nodes config - treating plaintext file as migration input")
				plaintextMigrated = true
			} else {
				// Decryption failed - file may be corrupted
				log.Error().Err(err).Str("file", c.nodesFile).Msg("Failed to decrypt nodes config - file may be corrupted")

				// Try to restore from backup
				backupFile := c.nodesFile + ".backup"
				if backupData, backupErr := c.fs.ReadFile(backupFile); backupErr == nil {
					log.Info().Str("backup", backupFile).Msg("Attempting to restore nodes config from backup")
					if decryptedBackup, decryptErr := c.crypto.Decrypt(backupData); decryptErr == nil {
						log.Info().Msg("Successfully decrypted backup file")
						data = decryptedBackup

						// Move corrupted file out of the way with timestamp
						corruptedFile := fmt.Sprintf("%s.corrupted-%s", c.nodesFile, time.Now().Format("20060102-150405"))
						if renameErr := c.fs.Rename(c.nodesFile, corruptedFile); renameErr != nil {
							log.Warn().Err(renameErr).Msg("Failed to rename corrupted file")
						} else {
							log.Warn().Str("corruptedFile", corruptedFile).Msg("Moved corrupted nodes config")
						}

						// Restore backup as current file
						if writeErr := c.fs.WriteFile(c.nodesFile, backupData, 0600); writeErr != nil {
							log.Error().Err(writeErr).Msg("Failed to restore backup as current file")
						} else {
							log.Info().Msg("Successfully restored nodes config from backup")
						}
					} else {
						log.Error().Err(decryptErr).Msg("Backup file is also corrupted or encrypted with different key")

						// CRITICAL: Don't delete the corrupted file - leave it for manual recovery
						// Create an empty config so startup can continue, but log prominently
						log.Error().
							Str("corruptedFile", c.nodesFile).
							Str("backupFile", backupFile).
							Msg("CRITICAL: Both nodes.enc and backup are corrupted/unreadable. Encryption key may have been regenerated. Manual recovery required. Starting with empty config.")

						// Move corrupted file with timestamp for forensics
						corruptedFile := fmt.Sprintf("%s.corrupted-%s", c.nodesFile, time.Now().Format("20060102-150405"))
						if renameErr := c.fs.Rename(c.nodesFile, corruptedFile); renameErr != nil {
							log.Warn().Err(renameErr).Msg("Failed to rename corrupted nodes config during recovery")
						} else {
							log.Warn().Str("corruptedFile", corruptedFile).Msg("Moved corrupted nodes config")
						}

						// Create empty but valid config so system can start
						emptyConfig := NodesConfig{PVEInstances: []PVEInstance{}, PBSInstances: []PBSInstance{}, PMGInstances: []PMGInstance{}}
						c.persistEmptyRecoveryConfig(&emptyConfig)

						return &emptyConfig, nil
					}
				} else {
					log.Error().Err(backupErr).Msg("No backup file available for recovery")

					// CRITICAL: Don't delete the corrupted file - leave it for manual recovery
					log.Error().
						Str("corruptedFile", c.nodesFile).
						Msg("CRITICAL: nodes.enc is corrupted and no backup exists. Encryption key may have been regenerated. Manual recovery required. Starting with empty config.")

					// Move corrupted file with timestamp for forensics
					corruptedFile := fmt.Sprintf("%s.corrupted-%s", c.nodesFile, time.Now().Format("20060102-150405"))
					if renameErr := c.fs.Rename(c.nodesFile, corruptedFile); renameErr != nil {
						log.Warn().Err(renameErr).Msg("Failed to rename corrupted nodes config during recovery")
					} else {
						log.Warn().Str("corruptedFile", corruptedFile).Msg("Moved corrupted nodes config")
					}

					// Create empty but valid config so system can start
					emptyConfig := NodesConfig{PVEInstances: []PVEInstance{}, PBSInstances: []PBSInstance{}, PMGInstances: []PMGInstance{}}
					c.persistEmptyRecoveryConfig(&emptyConfig)

					return &emptyConfig, nil
				}
			}
		} else {
			data = decrypted
		}
	}

	var config NodesConfig
	if err := json.Unmarshal(data, &config); err != nil {
		return nil, fmt.Errorf("parse nodes config: %w", err)
	}
	// Boolean collector settings predate an explicit schema version. Keep a
	// parallel view of the saved object keys so a legacy missing field can
	// still receive its default without treating an explicit false as missing.
	// Decoding straight into bool loses that distinction and used to re-enable
	// collectors every time the configuration was loaded.
	var persistedFields struct {
		PVEInstances []map[string]json.RawMessage `json:"pveInstances"`
		PBSInstances []map[string]json.RawMessage `json:"pbsInstances"`
	}
	if err := json.Unmarshal(data, &persistedFields); err != nil {
		return nil, fmt.Errorf("parse nodes config field presence: %w", err)
	}

	if config.PVEInstances == nil {
		config.PVEInstances = []PVEInstance{}
	}
	if config.PBSInstances == nil {
		config.PBSInstances = []PBSInstance{}
	}
	if config.PMGInstances == nil {
		config.PMGInstances = []PMGInstance{}
	}

	// Track if any migrations were applied
	migrationApplied := plaintextMigrated

	normalizeHostWithDefault := func(host, defaultPort string) (string, bool) {
		normalized := normalizeHostPort(host, defaultPort)
		if normalized == "" || normalized == host {
			return host, false
		}
		return normalized, true
	}

	// Normalize PVE hosts (and cluster endpoints) to restore default ports for configs
	// saved during the 4.32.0 regression that skipped default port injection.
	for i := range config.PVEInstances {
		if normalized, changed := normalizeHostWithDefault(config.PVEInstances[i].Host, defaultPVEPort); changed {
			log.Info().
				Str("instance", config.PVEInstances[i].Name).
				Str("oldHost", config.PVEInstances[i].Host).
				Str("newHost", normalized).
				Msg("Normalized PVE host to include default port")
			config.PVEInstances[i].Host = normalized
			migrationApplied = true
		}

		for j := range config.PVEInstances[i].ClusterEndpoints {
			if normalized, changed := normalizeHostWithDefault(config.PVEInstances[i].ClusterEndpoints[j].Host, defaultPVEPort); changed {
				log.Info().
					Str("instance", config.PVEInstances[i].Name).
					Str("node", config.PVEInstances[i].ClusterEndpoints[j].NodeName).
					Str("oldHost", config.PVEInstances[i].ClusterEndpoints[j].Host).
					Str("newHost", normalized).
					Msg("Normalized PVE cluster endpoint host to include default port")
				config.PVEInstances[i].ClusterEndpoints[j].Host = normalized
				migrationApplied = true
			}
		}

		// Legacy records omitted MonitorBackups before backup collection became
		// the default. Default only an absent field; false is an operator choice.
		if !nodeConfigFieldPresent(persistedFields.PVEInstances, i, "MonitorBackups") {
			log.Info().
				Str("instance", config.PVEInstances[i].Name).
				Msg("Enabling MonitorBackups for legacy PVE instance (field was absent)")
			config.PVEInstances[i].MonitorBackups = true
			migrationApplied = true
		}
	}

	if consolidated, changed := ConsolidatePVEInstances(config.PVEInstances); changed {
		config.PVEInstances = consolidated
		migrationApplied = true
	}
	if EnsurePVEClusterNodeIdentities(config.PVEInstances) {
		migrationApplied = true
	}

	// Fix for bug where TokenName was incorrectly set when using password auth
	// If a PBS instance has both Password and TokenName, clear the TokenName
	for i := range config.PBSInstances {
		if config.PBSInstances[i].Password != "" && config.PBSInstances[i].TokenName != "" {
			log.Info().
				Str("instance", config.PBSInstances[i].Name).
				Msg("Fixing PBS config: clearing TokenName since Password is set")
			config.PBSInstances[i].TokenName = ""
			config.PBSInstances[i].TokenValue = ""
			migrationApplied = true
		}

		if normalized, changed := normalizeHostWithDefault(config.PBSInstances[i].Host, defaultPBSPort); changed {
			log.Info().
				Str("instance", config.PBSInstances[i].Name).
				Str("oldHost", config.PBSInstances[i].Host).
				Str("newHost", normalized).
				Msg("Normalized PBS host to include default port")
			config.PBSInstances[i].Host = normalized
			migrationApplied = true
		}

		// As above, preserve explicit collection-scope choices while retaining
		// the default for records written before these fields existed.
		if !nodeConfigFieldPresent(persistedFields.PBSInstances, i, "MonitorBackups") {
			log.Info().
				Str("instance", config.PBSInstances[i].Name).
				Msg("Enabling MonitorBackups for legacy PBS instance (field was absent)")
			config.PBSInstances[i].MonitorBackups = true
			migrationApplied = true
		}

		// Migration: Ensure MonitorDatastores is enabled for PBS instances
		// Without this, PBS datastores aren't polled, which means backup data
		// from the direct PBS connection is never fetched — and PVE-side backup
		// polling skips PBS storages when a direct connection exists.
		if !nodeConfigFieldPresent(persistedFields.PBSInstances, i, "MonitorDatastores") {
			log.Info().
				Str("instance", config.PBSInstances[i].Name).
				Msg("Enabling MonitorDatastores for legacy PBS instance (field was absent)")
			config.PBSInstances[i].MonitorDatastores = true
			migrationApplied = true
		}
	}

	for i := range config.PMGInstances {
		if config.PMGInstances[i].Password != "" && config.PMGInstances[i].TokenName != "" {
			log.Info().
				Str("instance", config.PMGInstances[i].Name).
				Msg("Fixing PMG config: clearing TokenName since Password is set")
			config.PMGInstances[i].TokenName = ""
			config.PMGInstances[i].TokenValue = ""
			migrationApplied = true
		}

		if normalized, changed := normalizeHostWithDefault(config.PMGInstances[i].Host, defaultPVEPort); changed {
			log.Info().
				Str("instance", config.PMGInstances[i].Name).
				Str("oldHost", config.PMGInstances[i].Host).
				Str("newHost", normalized).
				Msg("Normalized PMG host to include default port")
			config.PMGInstances[i].Host = normalized
			migrationApplied = true
		}
	}

	log.Info().Str("file", c.nodesFile).
		Int("pve", len(config.PVEInstances)).
		Int("pbs", len(config.PBSInstances)).
		Int("pmg", len(config.PMGInstances)).
		Bool("encrypted", c.crypto != nil).
		Msg("Nodes configuration loaded")

	// If any migrations were applied, save the updated configuration after releasing the read lock
	// This prevents unlock/relock race condition where another goroutine could modify config
	// between unlock and relock, causing migrated data to be lost
	if migrationApplied {
		// Make copies while still holding read lock to ensure consistency
		pveCopy := clonePVEInstances(config.PVEInstances)
		pbsCopy := make([]PBSInstance, len(config.PBSInstances))
		copy(pbsCopy, config.PBSInstances)
		pmgCopy := make([]PMGInstance, len(config.PMGInstances))
		copy(pmgCopy, config.PMGInstances)

		// Release read lock before saving (SaveNodesConfig acquires write lock)
		unlocked = true
		c.mu.RUnlock()

		log.Info().Msg("Migrations applied, saving updated configuration")
		if err := c.SaveNodesConfig(pveCopy, pbsCopy, pmgCopy); err != nil {
			log.Error().Err(err).Msg("Failed to save configuration after migration")
		}

		// Don't reacquire lock - we're returning
		return &config, nil
	}

	return &config, nil
}

// InitializeSystemSettings creates first-run settings without replacing existing
// bytes, including unknown fields or malformed data that needs recovery. The
// shared lock makes the existence check atomic with ordinary settings saves.
func (c *ConfigPersistence) InitializeSystemSettings(settings SystemSettings) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, err := c.fs.ReadFile(c.systemFile); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect existing system settings: %w", err)
	}
	return c.saveSystemSettingsLocked(settings)
}

// SaveSystemSettings saves system settings to file.
func (c *ConfigPersistence) SaveSystemSettings(settings SystemSettings) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.saveSystemSettingsLocked(settings)
}

func (c *ConfigPersistence) saveSystemSettingsLocked(settings SystemSettings) error {
	data, err := json.Marshal(settings)
	if err != nil {
		return fmt.Errorf("marshal system settings: %w", err)
	}

	if err := c.EnsureConfigDir(); err != nil {
		return fmt.Errorf("prepare config directory for system settings: %w", err)
	}

	if err := c.writeConfigFileLocked(c.systemFile, data, 0600); err != nil {
		return fmt.Errorf("persist system settings: %w", err)
	}

	// Also update the .env file if it exists
	envFile := filepath.Join(c.configDir, ".env")
	if err := c.updateEnvFile(envFile, settings); err != nil {
		if c.tx != nil {
			return fmt.Errorf("stage imported environment settings: %w", err)
		}
		log.Warn().Err(err).Msg("Failed to update .env file")
		// Don't fail the operation if .env update fails
	}

	log.Info().Str("file", c.systemFile).Msg("System settings saved")
	return nil
}

// SaveSSOConfig stores SSO settings, encrypting them when a crypto manager is available.
func (c *ConfigPersistence) SaveSSOConfig(settings *SSOConfig) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.EnsureConfigDir(); err != nil {
		return fmt.Errorf("prepare config directory for sso config: %w", err)
	}

	if settings == nil {
		settings = NewSSOConfig()
	}

	// Clone to avoid modifying the original
	clone := settings.Clone()

	persistedProviders := clone.Providers[:0]
	for _, provider := range clone.Providers {
		if provider.RuntimeManaged {
			continue
		}
		if provider.OIDC != nil {
			provider.OIDC.EnvOverrides = nil
		}
		persistedProviders = append(persistedProviders, provider)
	}
	clone.Providers = persistedProviders
	if clone.DefaultProviderID != "" && clone.GetProvider(clone.DefaultProviderID) == nil {
		clone.DefaultProviderID = ""
	}

	data, err := json.Marshal(clone)
	if err != nil {
		return fmt.Errorf("marshal sso config: %w", err)
	}

	if c.crypto != nil {
		encrypted, err := c.crypto.Encrypt(data)
		if err != nil {
			return fmt.Errorf("encrypt sso config: %w", err)
		}
		data = encrypted
	}

	if err := c.writeConfigFileLocked(c.ssoFile, data, 0600); err != nil {
		return fmt.Errorf("persist sso config: %w", err)
	}

	log.Info().Str("file", c.ssoFile).Int("providers", len(clone.Providers)).Msg("SSO configuration saved")
	return nil
}

// LoadSSOConfig retrieves the persisted SSO settings. It returns nil when no configuration exists yet.
func (c *ConfigPersistence) LoadSSOConfig() (*SSOConfig, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.loadSSOConfigLocked(true)
}

// LoadPersistedSSOConfig reads only the saved multi-provider configuration.
// Recovery after a failed load must not treat a missing file as permission to
// migrate older OIDC authority over a temporarily unavailable configuration.
// Initial startup migration remains the responsibility of LoadSSOConfig.
func (c *ConfigPersistence) LoadPersistedSSOConfig() (*SSOConfig, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.loadSSOConfigLocked(false)
}

func (c *ConfigPersistence) loadSSOConfigLocked(allowLegacy bool) (*SSOConfig, error) {
	// A present file must contain a settings object. Decoding JSON null into a
	// struct succeeds with a zero value, which would look like known-empty
	// authority and could even be rewritten by the plaintext migration below.
	var settings *SSOConfig
	migratedPlaintext, _, err := loadEncryptedJSONLocked(c, c.ssoFile, &settings, "sso config")
	if err != nil {
		if os.IsNotExist(err) {
			if allowLegacy {
				return c.loadLegacyOIDCConfigAsSSOLocked()
			}
			return nil, nil
		}
		return nil, err
	}
	if settings == nil {
		return nil, errors.New("decode sso config: expected a settings object")
	}

	if migratedPlaintext {
		jsonData, err := json.Marshal(settings)
		if err != nil {
			return nil, fmt.Errorf("marshal sso config migration rewrite: %w", err)
		}
		if err := rewriteEncryptedJSONLocked(c, c.ssoFile, jsonData, "sso config migration rewrite"); err != nil {
			return nil, err
		}
	}

	log.Info().Str("file", c.ssoFile).Int("providers", len(settings.Providers)).Msg("SSO configuration loaded")
	return settings, nil
}

func (c *ConfigPersistence) loadLegacyOIDCConfigAsSSOLocked() (*SSOConfig, error) {
	var legacy *OIDCConfig
	_, _, err := loadEncryptedJSONLocked(c, c.oidcFile, &legacy, "legacy oidc config")
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	if legacy == nil {
		return nil, errors.New("decode legacy oidc config: expected a settings object")
	}

	settings, ok := LegacyOIDCConfigToSSOConfig(legacy, "")
	if !ok {
		if legacy.Enabled {
			log.Warn().Str("file", c.oidcFile).Msg("Legacy OIDC config is enabled but incomplete; skipping SSO migration")
		}
		return nil, nil
	}

	jsonData, err := json.Marshal(settings)
	if err != nil {
		return nil, fmt.Errorf("marshal legacy oidc migration: %w", err)
	}
	if err := rewriteEncryptedJSONLocked(c, c.ssoFile, jsonData, "legacy oidc migration to sso config"); err != nil {
		return nil, err
	}

	log.Info().
		Str("from", c.oidcFile).
		Str("to", c.ssoFile).
		Int("providers", len(settings.Providers)).
		Msg("Migrated legacy OIDC configuration to SSO configuration")
	return settings, nil
}

// SaveAIConfig stores AI settings, encrypting them when a crypto manager is available.
func (c *ConfigPersistence) SaveAIConfig(settings AIConfig) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	var previous AIConfig
	if existingData, readErr := c.fs.ReadFile(c.aiFile); readErr == nil {
		if c.crypto != nil {
			if decrypted, decryptErr := c.crypto.Decrypt(existingData); decryptErr == nil {
				existingData = decrypted
			}
		}
		if unmarshalErr := json.Unmarshal(existingData, &previous); unmarshalErr != nil {
			return fmt.Errorf("load existing ai config for patrol autopilot history validation: %w", unmarshalErr)
		}
	} else if !os.IsNotExist(readErr) {
		return fmt.Errorf("load existing ai config for patrol autopilot history validation: %w", readErr)
	}
	if err := validatePatrolAutopilotHistoryRewrite(previous, settings); err != nil {
		return err
	}

	settings.NormalizePatrolEventTriggerSettings()
	settings.NormalizeQuickstartModelAliases()
	ollamaKeepAlive, err := NormalizeOllamaKeepAlive(settings.OllamaKeepAlive)
	if err != nil {
		return fmt.Errorf("invalid Ollama keep-alive setting: %w", err)
	}
	settings.OllamaKeepAlive = ollamaKeepAlive

	if err := c.EnsureConfigDir(); err != nil {
		return fmt.Errorf("prepare config directory for ai config: %w", err)
	}

	data, err := json.Marshal(settings)
	if err != nil {
		return fmt.Errorf("marshal ai config: %w", err)
	}

	if c.crypto != nil {
		encrypted, err := c.crypto.Encrypt(data)
		if err != nil {
			return fmt.Errorf("encrypt ai config: %w", err)
		}
		data = encrypted
	}

	if err := c.writeConfigFileLocked(c.aiFile, data, 0600); err != nil {
		return fmt.Errorf("persist ai config: %w", err)
	}

	log.Info().Str("file", c.aiFile).Bool("enabled", settings.Enabled).Msg("AI configuration saved")
	return nil
}

// LoadAIConfig retrieves the persisted AI settings. It returns default config when no configuration exists yet.
func (c *ConfigPersistence) LoadAIConfig() (*AIConfig, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	data, err := c.fs.ReadFile(c.aiFile)
	if err != nil {
		if os.IsNotExist(err) {
			// Return default config if file doesn't exist
			return NewDefaultAIConfig(), nil
		}
		return nil, err
	}

	migratedPlaintext := false
	if c.crypto != nil {
		decrypted, err := c.crypto.Decrypt(data)
		if err != nil {
			migratedPlaintext = true
		} else {
			data = decrypted
		}
	}

	var legacyRaw map[string]json.RawMessage
	_ = json.Unmarshal(data, &legacyRaw)

	// Start with defaults so new fields get proper values
	settings := NewDefaultAIConfig()
	if err := json.Unmarshal(data, settings); err != nil {
		return nil, err
	}

	// Migration: Ensure patrol settings have sensible defaults for existing configs
	// PatrolIntervalMinutes=0 means it was never set - use default
	if settings.PatrolIntervalMinutes <= 0 {
		if !settings.PatrolEnabled {
			settings.PatrolIntervalMinutes = 0
		} else {
			settings.PatrolIntervalMinutes = 360
		}
	}

	_, alertTriggerFieldPresent := legacyRaw["patrol_alert_triggers_enabled"]
	_, anomalyTriggerFieldPresent := legacyRaw["patrol_anomaly_triggers_enabled"]
	legacyEventTriggerFieldRaw, legacyEventTriggerFieldPresent := legacyRaw["patrol_event_triggers_enabled"]
	migratedPatrolTriggerFields := false
	if alertTriggerFieldPresent || anomalyTriggerFieldPresent {
		// Transitional configs could persist only the enabled split flag when false
		// values were omitted from disk. Once either canonical split field exists,
		// treat any missing sibling as an explicit false rather than inheriting the
		// legacy aggregate toggle back into the split model.
		if !alertTriggerFieldPresent {
			settings.PatrolAlertTriggersEnabled = false
			migratedPatrolTriggerFields = true
		}
		if !anomalyTriggerFieldPresent {
			settings.PatrolAnomalyTriggersEnabled = false
			migratedPatrolTriggerFields = true
		}
	} else if legacyEventTriggerFieldPresent {
		legacyEnabled, _ := decodeOptionalJSONBool(legacyEventTriggerFieldRaw)
		settings.PatrolAlertTriggersEnabled = legacyEnabled
		settings.PatrolAnomalyTriggersEnabled = legacyEnabled
		migratedPatrolTriggerFields = true
	}
	if alertTriggerFieldPresent || anomalyTriggerFieldPresent || legacyEventTriggerFieldPresent {
		if settings.NormalizePatrolEventTriggerSettings() {
			migratedPatrolTriggerFields = true
		}
	}

	migratedLegacyFields := applyLegacyAIConfigFields(settings, legacyRaw)
	migratedControlLevel := false
	if settings.ControlLevel == "suggest" {
		settings.ControlLevel = ControlLevelControlled
		migratedControlLevel = true
	}
	migratedQuickstartAliases := settings.NormalizeQuickstartModelAliases()

	if migratedPlaintext || migratedLegacyFields || migratedControlLevel || migratedPatrolTriggerFields || migratedQuickstartAliases {
		jsonData, err := json.Marshal(*settings)
		if err != nil {
			return nil, fmt.Errorf("marshal ai config migration rewrite: %w", err)
		}
		if err := rewriteEncryptedJSONLocked(c, c.aiFile, jsonData, "ai config migration rewrite"); err != nil {
			return nil, err
		}
		log.Info().
			Str("control_level", settings.ControlLevel).
			Bool("legacy_fields_migrated", migratedLegacyFields).
			Bool("patrol_trigger_fields_migrated", migratedPatrolTriggerFields).
			Bool("quickstart_aliases_migrated", migratedQuickstartAliases).
			Bool("plaintext_migrated", migratedPlaintext).
			Msg("Migrated AI configuration")
	}

	log.Info().Str("file", c.aiFile).Bool("enabled", settings.Enabled).Bool("patrol_enabled", settings.PatrolEnabled).Bool("alert_triggered_analysis", settings.AlertTriggeredAnalysis).Msg("AI configuration loaded")
	return settings, nil
}

// HasAIConfig reports whether ai.enc exists on disk, which distinguishes
// explicit operator configuration from synthesized defaults returned by
// LoadAIConfig when the file is absent.
func (c *ConfigPersistence) HasAIConfig() bool {
	if c == nil || c.fs == nil {
		return false
	}
	_, err := c.fs.Stat(c.aiFile)
	return err == nil
}

func applyLegacyAIConfigFields(settings *AIConfig, raw map[string]json.RawMessage) bool {
	if settings == nil || len(raw) == 0 {
		return false
	}

	legacyProvider := decodeOptionalJSONString(raw["provider"])
	legacyAPIKey := decodeOptionalJSONString(raw["api_key"])
	legacyBaseURL := decodeOptionalJSONString(raw["base_url"])
	legacyAutonomousMode, hasLegacyAutonomous := decodeOptionalJSONBool(raw["autonomous_mode"])

	migrated := false

	if legacyAPIKey != "" {
		switch {
		case settings.AnthropicAPIKey == "" && shouldUseLegacyProviderCredential(settings, legacyProvider, AIProviderAnthropic):
			settings.AnthropicAPIKey = legacyAPIKey
			migrated = true
		case settings.OpenAIAPIKey == "" && shouldUseLegacyProviderCredential(settings, legacyProvider, AIProviderOpenAI):
			settings.OpenAIAPIKey = legacyAPIKey
			migrated = true
		case settings.OpenRouterAPIKey == "" && shouldUseLegacyProviderCredential(settings, legacyProvider, AIProviderOpenRouter):
			settings.OpenRouterAPIKey = legacyAPIKey
			migrated = true
		case settings.DeepSeekAPIKey == "" && shouldUseLegacyProviderCredential(settings, legacyProvider, AIProviderDeepSeek):
			settings.DeepSeekAPIKey = legacyAPIKey
			migrated = true
		case settings.GeminiAPIKey == "" && shouldUseLegacyProviderCredential(settings, legacyProvider, AIProviderGemini):
			settings.GeminiAPIKey = legacyAPIKey
			migrated = true
		}
	}

	if legacyBaseURL != "" {
		switch {
		case settings.OpenAIBaseURL == "" && shouldUseLegacyProviderCredential(settings, legacyProvider, AIProviderOpenAI):
			settings.OpenAIBaseURL = legacyBaseURL
			migrated = true
		case settings.OllamaBaseURL == "" && shouldUseLegacyProviderCredential(settings, legacyProvider, AIProviderOllama):
			settings.OllamaBaseURL = legacyBaseURL
			migrated = true
		}
	}

	if hasLegacyAutonomous && legacyAutonomousMode && settings.ControlLevel == "" {
		settings.ControlLevel = ControlLevelAutonomous
		migrated = true
	}

	return migrated
}

func shouldUseLegacyProviderCredential(settings *AIConfig, legacyProvider, targetProvider string) bool {
	if settings == nil {
		return false
	}
	if strings.TrimSpace(legacyProvider) != "" {
		return strings.EqualFold(strings.TrimSpace(legacyProvider), targetProvider)
	}
	modelProvider, _ := ParseModelString(settings.Model)
	return modelProvider == targetProvider
}

func decodeOptionalJSONString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return ""
	}
	return strings.TrimSpace(value)
}

func decodeOptionalJSONBool(raw json.RawMessage) (bool, bool) {
	if len(raw) == 0 {
		return false, false
	}
	var value bool
	if err := json.Unmarshal(raw, &value); err != nil {
		return false, false
	}
	return value, true
}

const aiFindingsDataVersion = 4

// AIFindingsData represents persisted AI findings with metadata
type AIFindingsData struct {
	// LoadIncomplete distinguishes recovery's operational empty fallback from
	// an authoritative empty inventory. It is read metadata, never persisted.
	LoadIncomplete bool `json:"-"`
	// Version for future migrations
	Version int `json:"version"`
	// LastSaved for debugging/diagnostics
	LastSaved time.Time `json:"last_saved"`
	// Findings is a map of finding ID to finding data
	Findings map[string]*AIFindingRecord `json:"findings"`
	// SuppressionRules stores explicit suppression rules created by the user (or derived from a "suppress" action).
	// These must persist across restarts; they are distinct from dismissed findings.
	SuppressionRules map[string]*AISuppressionRuleRecord `json:"suppression_rules,omitempty"`
}

// AISuppressionRuleRecord is a persisted suppression rule.
type AISuppressionRuleRecord struct {
	ID              string    `json:"id"`
	ResourceID      string    `json:"resource_id,omitempty"`      // Empty means "any resource"
	ResourceName    string    `json:"resource_name,omitempty"`    // Human-readable name for display
	Category        string    `json:"category,omitempty"`         // Empty means "any category"
	Description     string    `json:"description"`                // User's reason
	DismissedReason string    `json:"dismissed_reason,omitempty"` // Optional
	CreatedAt       time.Time `json:"created_at"`
	CreatedFrom     string    `json:"created_from,omitempty"` // "finding"/"dismissed"/"manual"/"suppress"
	FindingID       string    `json:"finding_id,omitempty"`   // Original finding ID (if derived)
}

// AIFindingRecord is a persisted finding with full history
type AIFindingRecord struct {
	ID                  string     `json:"id"`
	Key                 string     `json:"key,omitempty"`
	Severity            string     `json:"severity"`
	Category            string     `json:"category"`
	ResourceID          string     `json:"resource_id"`
	ResourceName        string     `json:"resource_name"`
	ResourceType        string     `json:"resource_type"`
	ResourceCriticality string     `json:"resource_criticality,omitempty"`
	Node                string     `json:"node,omitempty"`
	Title               string     `json:"title"`
	Description         string     `json:"description"`
	Recommendation      string     `json:"recommendation,omitempty"`
	Evidence            string     `json:"evidence,omitempty"`
	FailureCause        string     `json:"failure_cause,omitempty"`
	Source              string     `json:"source,omitempty"`
	DetectedAt          time.Time  `json:"detected_at"`
	LastSeenAt          time.Time  `json:"last_seen_at"`
	ResolvedAt          *time.Time `json:"resolved_at,omitempty"`
	AutoResolved        bool       `json:"auto_resolved"`
	ResolveReason       string     `json:"resolve_reason,omitempty"`
	AcknowledgedAt      *time.Time `json:"acknowledged_at,omitempty"`
	SnoozedUntil        *time.Time `json:"snoozed_until,omitempty"`
	AlertIdentifier     string     `json:"-"`
	// User feedback fields - enables persistence of dismissal state
	DismissedReason string     `json:"dismissed_reason,omitempty"`
	UserNote        string     `json:"user_note,omitempty"`
	TimesRaised     int        `json:"times_raised"`
	Suppressed      bool       `json:"suppressed"`
	RemindAt        *time.Time `json:"remind_at,omitempty"`
	RemindCount     int        `json:"remind_count,omitempty"`

	// Investigation fields - tracks autonomous AI investigation of findings
	InvestigationSessionID string                           `json:"investigation_session_id,omitempty"`
	InvestigationStatus    string                           `json:"investigation_status,omitempty"`
	InvestigationOutcome   string                           `json:"investigation_outcome,omitempty"`
	LastInvestigatedAt     *time.Time                       `json:"last_investigated_at,omitempty"`
	InvestigationAttempts  int                              `json:"investigation_attempts"`
	InvestigationRecord    *aicontracts.InvestigationRecord `json:"investigation_record,omitempty"`
	LoopState              string                           `json:"loop_state,omitempty"`
	Lifecycle              []struct {
		At       time.Time         `json:"at"`
		Type     string            `json:"type"`
		Message  string            `json:"message,omitempty"`
		From     string            `json:"from,omitempty"`
		To       string            `json:"to,omitempty"`
		Metadata map[string]string `json:"metadata,omitempty"`
	} `json:"lifecycle,omitempty"`
	RegressionCount  int        `json:"regression_count,omitempty"`
	LastRegressionAt *time.Time `json:"last_regression_at,omitempty"`
}

type aiFindingRecordAlias AIFindingRecord

type aiFindingRecordJSON struct {
	aiFindingRecordAlias
	AlertIdentifier string `json:"alert_identifier,omitempty"`
}

func (r AIFindingRecord) MarshalJSON() ([]byte, error) {
	return json.Marshal(aiFindingRecordJSON{
		aiFindingRecordAlias: aiFindingRecordAlias(r),
		AlertIdentifier:      strings.TrimSpace(r.AlertIdentifier),
	})
}

func (r *AIFindingRecord) UnmarshalJSON(data []byte) error {
	var payload aiFindingRecordJSON
	if err := json.Unmarshal(data, &payload); err != nil {
		return err
	}

	*r = AIFindingRecord(payload.aiFindingRecordAlias)
	r.AlertIdentifier = strings.TrimSpace(payload.AlertIdentifier)
	return nil
}

// SaveAIFindings persists AI findings to disk, preserving any existing suppression rules.
func (c *ConfigPersistence) SaveAIFindings(findings map[string]*AIFindingRecord) error {
	return c.SaveAIFindingsWithSuppression(findings, nil)
}

// SaveAIFindingsWithSuppression persists AI findings + explicit suppression rules to disk.
// If suppressionRules is nil, existing suppression rules (if any) are preserved.
func (c *ConfigPersistence) SaveAIFindingsWithSuppression(findings map[string]*AIFindingRecord, suppressionRules map[string]*AISuppressionRuleRecord) error {
	// Preserve suppression rules if caller didn't provide them. A missing file
	// loads as empty data with no error, so a load error here is a real read
	// failure: abort rather than rewrite the file without the user-authored
	// rules it still holds.
	if suppressionRules == nil {
		existing, err := c.LoadAIFindings()
		if err != nil {
			return fmt.Errorf("load existing AI findings to preserve suppression rules: %w", err)
		}
		if existing != nil && existing.SuppressionRules != nil {
			suppressionRules = existing.SuppressionRules
		}
	}
	if findings == nil {
		findings = make(map[string]*AIFindingRecord)
	}

	data := AIFindingsData{
		Version:          aiFindingsDataVersion, // v4 persists structured investigation records alongside findings.
		LastSaved:        time.Now(),
		Findings:         findings,
		SuppressionRules: suppressionRules,
	}

	if err := saveJSON(c, c.aiFindingsFile, data, true); err != nil {
		return err
	}

	log.Debug().
		Str("file", c.aiFindingsFile).
		Int("count", len(findings)).
		Int("suppression_rules", len(suppressionRules)).
		Msg("AI findings saved")
	return nil
}

// SetFileSystem allows injecting a mock file system for testing
func (c *ConfigPersistence) SetFileSystem(fs FileSystem) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.fs = fs
}

// LoadAIFindings loads AI findings from disk
func (c *ConfigPersistence) LoadAIFindings() (*AIFindingsData, error) {
	// Read file under read lock
	c.mu.RLock()
	data, err := c.fs.ReadFile(c.aiFindingsFile)
	c.mu.RUnlock()

	if err != nil {
		if os.IsNotExist(err) {
			// Return empty data if file doesn't exist
			return &AIFindingsData{
				Version:          aiFindingsDataVersion,
				Findings:         make(map[string]*AIFindingRecord),
				SuppressionRules: make(map[string]*AISuppressionRuleRecord),
			}, nil
		}
		return nil, err
	}

	migratedPlaintext := false
	// Attempt decryption; fall back to plaintext for migration from unencrypted files.
	if c.crypto != nil {
		if decrypted, decErr := c.crypto.Decrypt(data); decErr == nil {
			data = decrypted
		} else {
			migratedPlaintext = true
		}
	}

	var findingsData AIFindingsData
	if err := json.Unmarshal(data, &findingsData); err != nil {
		log.Error().Err(err).Str("file", c.aiFindingsFile).Msg("Failed to parse AI findings file")
		// Move the file aside before reporting empty data: read-modify-write
		// savers treat "empty, no error" as safe to rewrite, which would
		// permanently destroy the user-authored suppression rules the file
		// still holds. An undecryptable file lands here too — a failed
		// Decrypt falls back to parsing the raw ciphertext as JSON. If the
		// file cannot be moved aside, fail the load so those savers abort
		// instead of clobbering it.
		c.mu.Lock()
		preserveErr := c.preserveCorruptConfigFileLocked(c.aiFindingsFile)
		c.mu.Unlock()
		if preserveErr != nil {
			return nil, fmt.Errorf("preserve unparseable AI findings file %s: %w", c.aiFindingsFile, preserveErr)
		}
		return &AIFindingsData{
			LoadIncomplete:   true,
			Version:          aiFindingsDataVersion,
			Findings:         make(map[string]*AIFindingRecord),
			SuppressionRules: make(map[string]*AISuppressionRuleRecord),
		}, nil
	}

	if findingsData.Findings == nil {
		findingsData.Findings = make(map[string]*AIFindingRecord)
	}
	if findingsData.SuppressionRules == nil {
		findingsData.SuppressionRules = make(map[string]*AISuppressionRuleRecord)
	}

	// Version 2 changed finding ID format to include issue key.
	// Clear old findings since IDs are incompatible, and persist immediately.
	if findingsData.Version < 2 {
		oldCount := len(findingsData.Findings)
		findingsData.LoadIncomplete = oldCount > 0
		findingsData.Findings = make(map[string]*AIFindingRecord)
		findingsData.SuppressionRules = make(map[string]*AISuppressionRuleRecord)
		findingsData.Version = aiFindingsDataVersion
		findingsData.LastSaved = time.Now()

		if oldCount > 0 {
			log.Info().
				Int("cleared_count", oldCount).
				Msg("AI findings cleared due to schema upgrade (v1 -> v4)")
		}

		// Persist the migrated (empty) file immediately to avoid re-migrating on restart
		c.mu.Lock()
		if jsonData, err := json.Marshal(findingsData); err == nil {
			if c.crypto != nil {
				encrypted, encErr := c.crypto.Encrypt(jsonData)
				if encErr != nil {
					log.Warn().Err(encErr).Msg("Failed to encrypt migrated AI findings — skipping write to avoid plaintext storage")
					c.mu.Unlock()
					return &findingsData, nil
				}
				jsonData = encrypted
			}
			if err := c.writeConfigFileLocked(c.aiFindingsFile, jsonData, 0600); err != nil {
				log.Warn().Err(err).Msg("Failed to persist migrated AI findings file")
			}
		}
		c.mu.Unlock()
	} else if findingsData.Version < 3 {
		// v2 -> v4: keep findings; start persisting explicit suppression rules and investigation records.
		findingsData.Version = aiFindingsDataVersion
		findingsData.LastSaved = time.Now()
		c.mu.Lock()
		if jsonData, err := json.Marshal(findingsData); err == nil {
			if c.crypto != nil {
				encrypted, encErr := c.crypto.Encrypt(jsonData)
				if encErr != nil {
					log.Warn().Err(encErr).Msg("Failed to encrypt migrated AI findings — skipping write to avoid plaintext storage")
					c.mu.Unlock()
					return &findingsData, nil
				}
				jsonData = encrypted
			}
			if err := c.writeConfigFileLocked(c.aiFindingsFile, jsonData, 0600); err != nil {
				log.Warn().Err(err).Msg("Failed to persist migrated AI findings file")
			}
		}
		c.mu.Unlock()
	} else if findingsData.Version < aiFindingsDataVersion {
		// v3 -> v4: keep findings and start writing structured investigation records.
		findingsData.Version = aiFindingsDataVersion
		findingsData.LastSaved = time.Now()
		c.mu.Lock()
		if jsonData, err := json.Marshal(findingsData); err == nil {
			if c.crypto != nil {
				encrypted, encErr := c.crypto.Encrypt(jsonData)
				if encErr != nil {
					log.Warn().Err(encErr).Msg("Failed to encrypt migrated AI findings — skipping write to avoid plaintext storage")
					c.mu.Unlock()
					return &findingsData, nil
				}
				jsonData = encrypted
			}
			if err := c.writeConfigFileLocked(c.aiFindingsFile, jsonData, 0600); err != nil {
				log.Warn().Err(err).Msg("Failed to persist migrated AI findings file")
			}
		}
		c.mu.Unlock()
	} else if migratedPlaintext {
		c.mu.Lock()
		if jsonData, err := json.Marshal(findingsData); err == nil {
			if err := rewriteEncryptedJSONLocked(c, c.aiFindingsFile, jsonData, "ai findings migration rewrite"); err != nil {
				log.Warn().Err(err).Msg("Failed to persist encrypted AI findings migration rewrite")
			}
		}
		c.mu.Unlock()
	}

	log.Info().
		Str("file", c.aiFindingsFile).
		Int("count", len(findingsData.Findings)).
		Int("suppression_rules", len(findingsData.SuppressionRules)).
		Time("last_saved", findingsData.LastSaved).
		Msg("AI findings loaded")
	return &findingsData, nil
}

// PatrolRunHistoryData represents persisted patrol run history with metadata
type PatrolRunHistoryData struct {
	Version   int               `json:"version"`
	LastSaved time.Time         `json:"last_saved"`
	Runs      []PatrolRunRecord `json:"runs"`
	// The timer deadline is independent of capped run history and scoped work.
	NextScheduledAt  time.Time     `json:"next_scheduled_at,omitzero"`
	ScheduleInterval time.Duration `json:"schedule_interval_ns,omitempty"`

	// DailyRuns counts completed patrol runs per UTC day. Runs is deliberately
	// capped for the operator-facing history, so on any install patrolling on a
	// normal schedule it saturates hours into a thirty-day reporting window and
	// cannot answer "how often did Patrol actually run". This tally is the
	// uncapped answer and costs one small integer per retained day.
	DailyRuns map[string]int `json:"daily_runs,omitempty"`
	// DailyNewFindings retains finding volume after its source runs leave the
	// operator-facing history. Its separate cursor backfills retained history
	// when upgrading an installation that already has a run tally.
	DailyNewFindings        map[string]int `json:"daily_new_findings,omitempty"`
	NewFindingsTallyThrough time.Time      `json:"new_findings_tally_through,omitempty"`
	// RunTallyThrough is the newest run observation already folded into
	// DailyRuns. History is persisted as a full newest-first list on every
	// debounced save, so the tally advances from this high-water mark rather
	// than re-counting runs it has already seen.
	RunTallyThrough time.Time `json:"run_tally_through,omitempty"`
}

// patrolRunTallyRetentionDays bounds DailyRuns. It exceeds the thirty-day
// telemetry window by a day so the day the window opens on is still present
// when the tally is read.
const patrolRunTallyRetentionDays = 31

// PatrolRunTallyDayKey renders the UTC day key used by PatrolRunHistoryData.DailyRuns.
func PatrolRunTallyDayKey(at time.Time) string {
	return at.UTC().Format("2006-01-02")
}

// patrolRunObservedAt reports when a run should be counted, preferring the
// completion time and falling back to the start time for runs that never
// recorded one.
func patrolRunObservedAt(run PatrolRunRecord) time.Time {
	if !run.CompletedAt.IsZero() {
		return run.CompletedAt
	}
	return run.StartedAt
}

// advancePatrolRunTally folds runs newer than the existing high-water mark into
// the daily tally and prunes days outside the retention window.
func advancePatrolRunTally(data *PatrolRunHistoryData, runs []PatrolRunRecord, now time.Time) {
	if data == nil {
		return
	}
	if data.DailyRuns == nil {
		data.DailyRuns = make(map[string]int, patrolRunTallyRetentionDays)
	}
	if data.DailyNewFindings == nil {
		data.DailyNewFindings = make(map[string]int, patrolRunTallyRetentionDays)
	}
	newest := data.RunTallyThrough
	newestFindings := data.NewFindingsTallyThrough
	for _, run := range runs {
		observedAt := patrolRunObservedAt(run)
		if observedAt.IsZero() {
			continue
		}
		if observedAt.After(data.RunTallyThrough) {
			data.DailyRuns[PatrolRunTallyDayKey(observedAt)]++
		}
		if observedAt.After(data.NewFindingsTallyThrough) && run.NewFindings > 0 {
			data.DailyNewFindings[PatrolRunTallyDayKey(observedAt)] += run.NewFindings
		}
		if observedAt.After(newest) {
			newest = observedAt
		}
		if observedAt.After(newestFindings) {
			newestFindings = observedAt
		}
	}
	data.RunTallyThrough = newest
	data.NewFindingsTallyThrough = newestFindings

	cutoff := PatrolRunTallyDayKey(now.UTC().AddDate(0, 0, -patrolRunTallyRetentionDays))
	for day := range data.DailyRuns {
		if day < cutoff {
			delete(data.DailyRuns, day)
		}
	}
	for day := range data.DailyNewFindings {
		if day < cutoff {
			delete(data.DailyNewFindings, day)
		}
	}
}

// PatrolRunsSince counts patrol runs observed at or after since. It prefers the
// uncapped daily tally and falls back to the capped run list, taking whichever
// is larger so an install that has not yet accumulated a tally never reports
// fewer runs than it did before the tally existed. The tally is day-granular,
// so the day containing since is counted whole.
func (data *PatrolRunHistoryData) PatrolRunsSince(since time.Time) int {
	if data == nil {
		return 0
	}
	return data.patrolActivitySince(since, data.DailyRuns, func(PatrolRunRecord) int { return 1 })
}

// PatrolNewFindingsSince has the same UTC-day window and retained-history
// fallback as PatrolRunsSince. It cannot recover findings from runs that were
// trimmed before the first finding tally was saved.
func (data *PatrolRunHistoryData) PatrolNewFindingsSince(since time.Time) int {
	if data == nil {
		return 0
	}
	return data.patrolActivitySince(since, data.DailyNewFindings, func(run PatrolRunRecord) int {
		return max(0, run.NewFindings)
	})
}

func (data *PatrolRunHistoryData) patrolActivitySince(since time.Time, daily map[string]int, countRun func(PatrolRunRecord) int) int {
	fromHistory := 0
	for _, run := range data.Runs {
		observedAt := patrolRunObservedAt(run)
		if observedAt.IsZero() || observedAt.Before(since) {
			continue
		}
		fromHistory += countRun(run)
	}
	fromTally := 0
	sinceDay := PatrolRunTallyDayKey(since)
	for day, count := range daily {
		if day >= sinceDay {
			fromTally += count
		}
	}
	if fromTally > fromHistory {
		return fromTally
	}
	return fromHistory
}

// PatrolRunRecord represents a single patrol check run
type PatrolRunRecord struct {
	ID                        string                              `json:"id"`
	Source                    string                              `json:"source,omitempty"`
	StartedAt                 time.Time                           `json:"started_at"`
	CompletedAt               time.Time                           `json:"completed_at"`
	DurationMs                int64                               `json:"duration_ms"`
	Type                      string                              `json:"type"` // "quick" or "deep"
	TriggerReason             string                              `json:"trigger_reason,omitempty"`
	ScopeResourceIDs          []string                            `json:"scope_resource_ids,omitempty"`
	EffectiveScopeResourceIDs []string                            `json:"effective_scope_resource_ids,omitempty"`
	ScopeResourceTypes        []string                            `json:"scope_resource_types,omitempty"`
	ScopeContext              string                              `json:"scope_context,omitempty"`
	ObjectiveContext          *aicontracts.PatrolObjectiveContext `json:"objective_context,omitempty"`
	AlertIdentifier           string                              `json:"alert_identifier,omitempty"`
	FindingID                 string                              `json:"finding_id,omitempty"`
	ResourcesChecked          int                                 `json:"resources_checked"`
	// Breakdown by resource type
	NodesChecked      int `json:"nodes_checked"`
	GuestsChecked     int `json:"guests_checked"`
	DockerChecked     int `json:"docker_checked"`
	StorageChecked    int `json:"storage_checked"`
	HostsChecked      int `json:"hosts_checked"`
	TrueNASChecked    int `json:"truenas_checked"`
	PBSChecked        int `json:"pbs_checked"`
	PMGChecked        int `json:"pmg_checked"`
	KubernetesChecked int `json:"kubernetes_checked"`
	// Findings from this run
	NewFindings      int      `json:"new_findings"`
	ExistingFindings int      `json:"existing_findings"`
	RejectedFindings int      `json:"rejected_findings"`
	ResolvedFindings int      `json:"resolved_findings"`
	FindingsSummary  string   `json:"findings_summary"`
	FindingIDs       []string `json:"finding_ids"`
	ErrorCount       int      `json:"error_count"`
	Status           string   `json:"status"` // "healthy", "issues_found", "critical", "error"
	ErrorSummary     string   `json:"error_summary,omitempty"`
	ErrorDetail      string   `json:"error_detail,omitempty"`
	// Triage stats
	TriageFlags      int  `json:"triage_flags"`
	TriageSkippedLLM bool `json:"triage_skipped_llm,omitempty"`
	// AI Analysis details
	AIAnalysis               string `json:"ai_analysis,omitempty"`                 // The AI's raw response/analysis
	InputTokens              int    `json:"input_tokens,omitempty"`                // Tokens sent to AI
	OutputTokens             int    `json:"output_tokens,omitempty"`               // Tokens received from AI
	CacheCreationInputTokens int    `json:"cache_creation_input_tokens,omitempty"` // Prompt-cache writes, disjoint from InputTokens
	CacheReadInputTokens     int    `json:"cache_read_input_tokens,omitempty"`     // Prompt-cache reads, disjoint from InputTokens
	// Tool call traces
	ToolCalls     []ToolCallRecord `json:"tool_calls,omitempty"`
	ToolCallCount int              `json:"tool_call_count"`
}

type patrolRunRecordJSON struct {
	ID                        string                              `json:"id"`
	Source                    string                              `json:"source,omitempty"`
	StartedAt                 time.Time                           `json:"started_at"`
	CompletedAt               time.Time                           `json:"completed_at"`
	DurationMs                int64                               `json:"duration_ms"`
	Type                      string                              `json:"type"`
	TriggerReason             string                              `json:"trigger_reason,omitempty"`
	ScopeResourceIDs          *[]string                           `json:"scope_resource_ids,omitempty"`
	EffectiveScopeResourceIDs *[]string                           `json:"effective_scope_resource_ids,omitempty"`
	ScopeResourceTypes        *[]string                           `json:"scope_resource_types,omitempty"`
	ScopeContext              string                              `json:"scope_context,omitempty"`
	ObjectiveContext          *aicontracts.PatrolObjectiveContext `json:"objective_context,omitempty"`
	AlertIdentifier           string                              `json:"alert_identifier,omitempty"`
	FindingID                 string                              `json:"finding_id,omitempty"`
	ResourcesChecked          int                                 `json:"resources_checked"`
	NodesChecked              int                                 `json:"nodes_checked"`
	GuestsChecked             int                                 `json:"guests_checked"`
	DockerChecked             int                                 `json:"docker_checked"`
	StorageChecked            int                                 `json:"storage_checked"`
	HostsChecked              int                                 `json:"hosts_checked"`
	TrueNASChecked            int                                 `json:"truenas_checked"`
	PBSChecked                int                                 `json:"pbs_checked"`
	PMGChecked                int                                 `json:"pmg_checked"`
	KubernetesChecked         int                                 `json:"kubernetes_checked"`
	NewFindings               int                                 `json:"new_findings"`
	ExistingFindings          int                                 `json:"existing_findings"`
	RejectedFindings          int                                 `json:"rejected_findings"`
	ResolvedFindings          int                                 `json:"resolved_findings"`
	FindingsSummary           string                              `json:"findings_summary"`
	FindingIDs                []string                            `json:"finding_ids"`
	ErrorCount                int                                 `json:"error_count"`
	Status                    string                              `json:"status"`
	ErrorSummary              string                              `json:"error_summary,omitempty"`
	ErrorDetail               string                              `json:"error_detail,omitempty"`
	TriageFlags               int                                 `json:"triage_flags"`
	TriageSkippedLLM          bool                                `json:"triage_skipped_llm,omitempty"`
	AIAnalysis                string                              `json:"ai_analysis,omitempty"`
	InputTokens               int                                 `json:"input_tokens,omitempty"`
	OutputTokens              int                                 `json:"output_tokens,omitempty"`
	CacheCreationInputTokens  int                                 `json:"cache_creation_input_tokens,omitempty"` // Prompt-cache writes, disjoint from InputTokens
	CacheReadInputTokens      int                                 `json:"cache_read_input_tokens,omitempty"`     // Prompt-cache reads, disjoint from InputTokens
	ToolCalls                 []ToolCallRecord                    `json:"tool_calls,omitempty"`
	ToolCallCount             int                                 `json:"tool_call_count"`
}

func canonicalPatrolAlertIdentifier(alertIdentifier string) string {
	return strings.TrimSpace(alertIdentifier)
}

func marshalOptionalPatrolStringSlice(values []string) *[]string {
	if values == nil {
		return nil
	}
	cloned := append([]string{}, values...)
	return &cloned
}

func unmarshalOptionalPatrolStringSlice(values *[]string) []string {
	if values == nil {
		return nil
	}
	return append([]string{}, (*values)...)
}

func canonicalPatrolFindingIDs(ids []string) []string {
	if ids == nil {
		return []string{}
	}
	return append([]string{}, ids...)
}

func normalizePatrolRunRecord(record PatrolRunRecord) PatrolRunRecord {
	record.Source = strings.ToLower(strings.TrimSpace(record.Source))
	alertIdentifier := canonicalPatrolAlertIdentifier(record.AlertIdentifier)
	record.AlertIdentifier = alertIdentifier
	record.FindingIDs = canonicalPatrolFindingIDs(record.FindingIDs)
	record.ObjectiveContext = clonePatrolRunObjectiveContext(record.ObjectiveContext)
	return record
}

func clonePatrolRunObjectiveContext(value *aicontracts.PatrolObjectiveContext) *aicontracts.PatrolObjectiveContext {
	if value == nil {
		return nil
	}
	clone := *value
	clone.ObservedResourceIDs = append([]string(nil), value.ObservedResourceIDs...)
	return &clone
}

func (r PatrolRunRecord) MarshalJSON() ([]byte, error) {
	normalized := normalizePatrolRunRecord(r)
	alertIdentifier := strings.TrimSpace(normalized.AlertIdentifier)
	return json.Marshal(patrolRunRecordJSON{
		ID:                        normalized.ID,
		Source:                    normalized.Source,
		StartedAt:                 normalized.StartedAt,
		CompletedAt:               normalized.CompletedAt,
		DurationMs:                normalized.DurationMs,
		Type:                      normalized.Type,
		TriggerReason:             normalized.TriggerReason,
		ScopeResourceIDs:          marshalOptionalPatrolStringSlice(normalized.ScopeResourceIDs),
		EffectiveScopeResourceIDs: marshalOptionalPatrolStringSlice(normalized.EffectiveScopeResourceIDs),
		ScopeResourceTypes:        marshalOptionalPatrolStringSlice(normalized.ScopeResourceTypes),
		ScopeContext:              normalized.ScopeContext,
		ObjectiveContext:          normalized.ObjectiveContext,
		AlertIdentifier:           alertIdentifier,
		FindingID:                 normalized.FindingID,
		ResourcesChecked:          normalized.ResourcesChecked,
		NodesChecked:              normalized.NodesChecked,
		GuestsChecked:             normalized.GuestsChecked,
		DockerChecked:             normalized.DockerChecked,
		StorageChecked:            normalized.StorageChecked,
		HostsChecked:              normalized.HostsChecked,
		TrueNASChecked:            normalized.TrueNASChecked,
		PBSChecked:                normalized.PBSChecked,
		PMGChecked:                normalized.PMGChecked,
		KubernetesChecked:         normalized.KubernetesChecked,
		NewFindings:               normalized.NewFindings,
		ExistingFindings:          normalized.ExistingFindings,
		RejectedFindings:          normalized.RejectedFindings,
		ResolvedFindings:          normalized.ResolvedFindings,
		FindingsSummary:           normalized.FindingsSummary,
		FindingIDs:                normalized.FindingIDs,
		ErrorCount:                normalized.ErrorCount,
		Status:                    normalized.Status,
		ErrorSummary:              normalized.ErrorSummary,
		ErrorDetail:               normalized.ErrorDetail,
		TriageFlags:               normalized.TriageFlags,
		TriageSkippedLLM:          normalized.TriageSkippedLLM,
		AIAnalysis:                normalized.AIAnalysis,
		InputTokens:               normalized.InputTokens,
		OutputTokens:              normalized.OutputTokens,
		CacheCreationInputTokens:  normalized.CacheCreationInputTokens,
		CacheReadInputTokens:      normalized.CacheReadInputTokens,
		ToolCalls:                 normalized.ToolCalls,
		ToolCallCount:             normalized.ToolCallCount,
	})
}

func (r *PatrolRunRecord) UnmarshalJSON(data []byte) error {
	var payload patrolRunRecordJSON
	if err := json.Unmarshal(data, &payload); err != nil {
		return err
	}

	alertIdentifier := canonicalPatrolAlertIdentifier(payload.AlertIdentifier)
	*r = PatrolRunRecord{
		ID:                        payload.ID,
		Source:                    strings.ToLower(strings.TrimSpace(payload.Source)),
		StartedAt:                 payload.StartedAt,
		CompletedAt:               payload.CompletedAt,
		DurationMs:                payload.DurationMs,
		Type:                      payload.Type,
		TriggerReason:             payload.TriggerReason,
		ScopeResourceIDs:          unmarshalOptionalPatrolStringSlice(payload.ScopeResourceIDs),
		EffectiveScopeResourceIDs: unmarshalOptionalPatrolStringSlice(payload.EffectiveScopeResourceIDs),
		ScopeResourceTypes:        unmarshalOptionalPatrolStringSlice(payload.ScopeResourceTypes),
		ScopeContext:              payload.ScopeContext,
		ObjectiveContext:          clonePatrolRunObjectiveContext(payload.ObjectiveContext),
		AlertIdentifier:           alertIdentifier,
		FindingID:                 payload.FindingID,
		ResourcesChecked:          payload.ResourcesChecked,
		NodesChecked:              payload.NodesChecked,
		GuestsChecked:             payload.GuestsChecked,
		DockerChecked:             payload.DockerChecked,
		StorageChecked:            payload.StorageChecked,
		HostsChecked:              payload.HostsChecked,
		TrueNASChecked:            payload.TrueNASChecked,
		PBSChecked:                payload.PBSChecked,
		PMGChecked:                payload.PMGChecked,
		KubernetesChecked:         payload.KubernetesChecked,
		NewFindings:               payload.NewFindings,
		ExistingFindings:          payload.ExistingFindings,
		RejectedFindings:          payload.RejectedFindings,
		ResolvedFindings:          payload.ResolvedFindings,
		FindingsSummary:           payload.FindingsSummary,
		FindingIDs:                payload.FindingIDs,
		ErrorCount:                payload.ErrorCount,
		Status:                    payload.Status,
		ErrorSummary:              payload.ErrorSummary,
		ErrorDetail:               payload.ErrorDetail,
		TriageFlags:               payload.TriageFlags,
		TriageSkippedLLM:          payload.TriageSkippedLLM,
		AIAnalysis:                payload.AIAnalysis,
		InputTokens:               payload.InputTokens,
		OutputTokens:              payload.OutputTokens,
		CacheCreationInputTokens:  payload.CacheCreationInputTokens,
		CacheReadInputTokens:      payload.CacheReadInputTokens,
		ToolCalls:                 payload.ToolCalls,
		ToolCallCount:             payload.ToolCallCount,
	}
	return nil
}

// ToolCallRecord captures a single tool invocation during a patrol run.
type ToolCallRecord struct {
	ID        string `json:"id"`
	ToolName  string `json:"tool_name"`
	Input     string `json:"input"`
	Output    string `json:"output"`
	Success   bool   `json:"success"`
	StartTime int64  `json:"start_time"`
	EndTime   int64  `json:"end_time"`
	Duration  int64  `json:"duration_ms"`
}

// AIUsageHistoryData represents persisted AI usage history with metadata
type AIUsageHistoryData struct {
	Version   int                  `json:"version"`
	LastSaved time.Time            `json:"last_saved"`
	Events    []AIUsageEventRecord `json:"events"`
}

// AIUsageEventRecord is a persisted usage event for an AI provider call.
// This intentionally excludes prompt/response content for privacy.
type AIUsageEventRecord struct {
	Timestamp                time.Time `json:"timestamp"`
	Provider                 string    `json:"provider"`
	RequestModel             string    `json:"request_model"`
	ResponseModel            string    `json:"response_model,omitempty"`
	UseCase                  string    `json:"use_case,omitempty"` // "chat" or "patrol"
	ContextScope             string    `json:"context_scope,omitempty"`
	ToolCallCount            int       `json:"tool_call_count,omitempty"`
	InputTokens              int       `json:"input_tokens,omitempty"`
	OutputTokens             int       `json:"output_tokens,omitempty"`
	CacheCreationInputTokens int       `json:"cache_creation_input_tokens,omitempty"` // Prompt-cache writes, disjoint from InputTokens
	CacheReadInputTokens     int       `json:"cache_read_input_tokens,omitempty"`     // Prompt-cache reads, disjoint from InputTokens
	TargetType               string    `json:"target_type,omitempty"`
	TargetID                 string    `json:"target_id,omitempty"`
	FindingID                string    `json:"finding_id,omitempty"`
}

const (
	ExternalAgentActivitySurfaceAgentAPI = "agent_api"
	ExternalAgentActivitySurfacePulseMCP = "pulse_mcp"

	ExternalAgentActivityResourceContext = "resource_context"
	ExternalAgentActivityFleetContext    = "fleet_context"
	ExternalAgentActivityEventStream     = "event_stream"
	ExternalAgentActivityProvisioning    = "provisioning"
	ExternalAgentActivityOperatorState   = "operator_state"
	ExternalAgentActivityFindingList     = "finding_list"
	ExternalAgentActivityFindingDecision = "finding_decision"
	ExternalAgentActivityActionPlan      = "action_plan"
	ExternalAgentActivityActionDecision  = "action_decision"
	ExternalAgentActivityActionExecute   = "action_execute"
	// ExternalAgentActivityHistoryRead is a day marker, at most one per UTC
	// day, written after a successful requested history read
	// (list_recent_changes, get_metric_history). The request itself is still
	// recorded under its own activity, so existing counters keep their meaning.
	ExternalAgentActivityHistoryRead = "history_read"

	maxExternalAgentActivityHistoryRecords = 500
	externalAgentActivityHistoryRetention  = 90 * 24 * time.Hour

	WorkflowPromptActivitySurfacePulseAssistant = "pulse_assistant"
	WorkflowPromptActivitySurfacePulsePatrol    = "pulse_patrol"
	WorkflowPromptActivitySurfacePatrolControl  = "patrol_control"
	WorkflowPromptActivitySurfacePatrolAutonomy = "patrol_autonomy"
	WorkflowPromptActivitySurfaceProActivation  = "pulse_pro_activation"
	WorkflowPromptActivitySurfaceAgentAPI       = "agent_api"
	WorkflowPromptActivitySurfacePulseMCP       = "pulse_mcp"

	maxWorkflowPromptActivityHistoryRecords = 500
	workflowPromptActivityHistoryRetention  = 90 * 24 * time.Hour

	// Audit-read activity classes. These mark that an operator reached one of
	// the license-gated audit read/export surfaces; the audit events they read
	// never enter this history.
	AuditReadActivityList    = "list"
	AuditReadActivityExport  = "export"
	AuditReadActivityVerify  = "verify"
	AuditReadActivitySummary = "summary"

	maxAuditReadActivityHistoryRecords = 500
	auditReadActivityHistoryRetention  = 90 * 24 * time.Hour
)

// ExternalAgentActivityHistoryData represents persisted external-agent surface
// activity with metadata. Events intentionally carry only coarse activity
// classes; token identity, route parameters, resource IDs, prompts, findings,
// command payloads, and outputs do not belong in this telemetry source.
type ExternalAgentActivityHistoryData struct {
	Version   int                           `json:"version"`
	LastSaved time.Time                     `json:"last_saved"`
	Events    []ExternalAgentActivityRecord `json:"events"`
}

// ExternalAgentActivityRecord is a content-free marker that an authenticated
// external-agent-capable caller reached one of the manifest-backed agent
// surfaces.
type ExternalAgentActivityRecord struct {
	Timestamp time.Time `json:"timestamp"`
	Surface   string    `json:"surface"`
	Activity  string    `json:"activity"`
}

// WorkflowPromptActivityHistoryData represents persisted workflow-starter
// activity with metadata. Events intentionally carry only the manifest prompt
// name and coarse surface; prompt arguments, rendered text, resource IDs,
// finding IDs, user text, model output, and token identity do not belong here.
type WorkflowPromptActivityHistoryData struct {
	Version   int                            `json:"version"`
	LastSaved time.Time                      `json:"last_saved"`
	Events    []WorkflowPromptActivityRecord `json:"events"`
}

// WorkflowPromptActivityRecord is a content-free marker that a Pulse workflow
// starter was rendered on a first-party or external-agent surface.
type WorkflowPromptActivityRecord struct {
	Timestamp  time.Time `json:"timestamp"`
	Surface    string    `json:"surface"`
	PromptName string    `json:"prompt_name"`
}

// AuditReadActivityHistoryData represents persisted audit-read activity with
// metadata. Events carry only a coarse activity class and a timestamp: the
// audit events that were read, the query filters, the actor, and the exported
// rows never belong in this telemetry source.
type AuditReadActivityHistoryData struct {
	Version   int                       `json:"version"`
	LastSaved time.Time                 `json:"last_saved"`
	Events    []AuditReadActivityRecord `json:"events"`
}

// AuditReadActivityRecord is a content-free marker that an entitled operator
// read or exported the audit log. Recording the read rather than the presence
// of an audit store is deliberate: the SQLite audit logger is installed on
// every install for defense in depth, so only a read distinguishes an install
// that uses audit logging from one that merely has it.
type AuditReadActivityRecord struct {
	Timestamp time.Time `json:"timestamp"`
	Activity  string    `json:"activity"`
}

func normalizeExternalAgentActivityRecord(record ExternalAgentActivityRecord) (ExternalAgentActivityRecord, bool) {
	if record.Timestamp.IsZero() {
		return ExternalAgentActivityRecord{}, false
	}
	record.Timestamp = record.Timestamp.UTC()
	record.Surface = strings.TrimSpace(record.Surface)
	if record.Surface == "" {
		record.Surface = ExternalAgentActivitySurfaceAgentAPI
	}
	record.Activity = strings.TrimSpace(record.Activity)
	if record.Activity == "" {
		return ExternalAgentActivityRecord{}, false
	}
	return record, true
}

func normalizeExternalAgentActivityRecords(records []ExternalAgentActivityRecord) []ExternalAgentActivityRecord {
	if records == nil {
		return make([]ExternalAgentActivityRecord, 0)
	}
	normalized := make([]ExternalAgentActivityRecord, 0, len(records))
	for _, record := range records {
		record, ok := normalizeExternalAgentActivityRecord(record)
		if !ok {
			continue
		}
		normalized = append(normalized, record)
	}
	return normalized
}

func pruneExternalAgentActivityRecords(records []ExternalAgentActivityRecord, cutoff time.Time, maxRecords int) []ExternalAgentActivityRecord {
	normalized := normalizeExternalAgentActivityRecords(records)
	if !cutoff.IsZero() {
		kept := normalized[:0]
		for _, record := range normalized {
			if record.Timestamp.Before(cutoff) {
				continue
			}
			kept = append(kept, record)
		}
		normalized = kept
	}
	if maxRecords > 0 && len(normalized) > maxRecords {
		// History-read day markers sit outside the cap: retention bounds them
		// to one per day, and a busy agent's per-request records must not push
		// out the days it read history on.
		kept := make([]ExternalAgentActivityRecord, 0, maxRecords)
		others := 0
		for i := len(normalized) - 1; i >= 0; i-- {
			if normalized[i].Activity == ExternalAgentActivityHistoryRead {
				kept = append(kept, normalized[i])
				continue
			}
			if others < maxRecords {
				kept = append(kept, normalized[i])
				others++
			}
		}
		slices.Reverse(kept)
		normalized = kept
	}
	return normalized
}

// externalAgentHistoryReadMarkerRecorded reports whether record is a history
// read day marker for a UTC day that already has one.
func externalAgentHistoryReadMarkerRecorded(events []ExternalAgentActivityRecord, record ExternalAgentActivityRecord) bool {
	if record.Activity != ExternalAgentActivityHistoryRead {
		return false
	}
	day := record.Timestamp.UTC().Format(time.DateOnly)
	for _, event := range events {
		if event.Activity == ExternalAgentActivityHistoryRead && event.Timestamp.UTC().Format(time.DateOnly) == day {
			return true
		}
	}
	return false
}

func normalizeWorkflowPromptActivityRecord(record WorkflowPromptActivityRecord) (WorkflowPromptActivityRecord, bool) {
	if record.Timestamp.IsZero() {
		return WorkflowPromptActivityRecord{}, false
	}
	record.Timestamp = record.Timestamp.UTC()
	record.Surface = strings.TrimSpace(record.Surface)
	if record.Surface == "" {
		record.Surface = WorkflowPromptActivitySurfacePulseAssistant
	}
	record.PromptName = strings.TrimSpace(record.PromptName)
	if record.PromptName == "" {
		return WorkflowPromptActivityRecord{}, false
	}
	return record, true
}

func normalizeWorkflowPromptActivityRecords(records []WorkflowPromptActivityRecord) []WorkflowPromptActivityRecord {
	if records == nil {
		return make([]WorkflowPromptActivityRecord, 0)
	}
	normalized := make([]WorkflowPromptActivityRecord, 0, len(records))
	for _, record := range records {
		record, ok := normalizeWorkflowPromptActivityRecord(record)
		if !ok {
			continue
		}
		normalized = append(normalized, record)
	}
	return normalized
}

func pruneWorkflowPromptActivityRecords(records []WorkflowPromptActivityRecord, cutoff time.Time, maxRecords int) []WorkflowPromptActivityRecord {
	normalized := normalizeWorkflowPromptActivityRecords(records)
	if !cutoff.IsZero() {
		kept := normalized[:0]
		for _, record := range normalized {
			if record.Timestamp.Before(cutoff) {
				continue
			}
			kept = append(kept, record)
		}
		normalized = kept
	}
	if maxRecords > 0 && len(normalized) > maxRecords {
		normalized = normalized[len(normalized)-maxRecords:]
	}
	return normalized
}

// saveHistoryData is the save-side counterpart of loadHistoryData: it
// marshals the payload, encrypts it when crypto is configured, and writes it
// under the persistence lock. errLabel is the lowercase error-wrapping label
// ("ai usage history"); logLabel is the display label ("AI usage history").
func saveHistoryData(c *ConfigPersistence, filePath string, payload any, count int, errLabel, logLabel string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.EnsureConfigDir(); err != nil {
		return fmt.Errorf("prepare config directory for %s: %w", errLabel, err)
	}

	jsonData, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal %s: %w", errLabel, err)
	}

	if c.crypto != nil {
		if encrypted, encErr := c.crypto.Encrypt(jsonData); encErr == nil {
			jsonData = encrypted
		} else {
			return fmt.Errorf("encrypt %s: %w", errLabel, encErr)
		}
	}

	if err := c.writeConfigFileLocked(filePath, jsonData, 0600); err != nil {
		return fmt.Errorf("persist %s: %w", errLabel, err)
	}

	log.Debug().
		Str("file", filePath).
		Int("count", count).
		Msg(logLabel + " saved")
	return nil
}

// SaveAIUsageHistory persists AI usage events to disk.
func (c *ConfigPersistence) SaveAIUsageHistory(events []AIUsageEventRecord) error {
	data := AIUsageHistoryData{
		Version:   1,
		LastSaved: time.Now(),
		Events:    events,
	}
	return saveHistoryData(c, c.aiUsageHistoryFile, data, len(events), "ai usage history", "AI usage history")
}

func newEmptyAIUsageHistoryData() *AIUsageHistoryData {
	return &AIUsageHistoryData{
		Version: 1,
		Events:  make([]AIUsageEventRecord, 0),
	}
}

// SaveExternalAgentActivityHistory persists external-agent activity markers to
// disk.
func (c *ConfigPersistence) SaveExternalAgentActivityHistory(events []ExternalAgentActivityRecord) error {
	normalized := normalizeExternalAgentActivityRecords(events)
	data := ExternalAgentActivityHistoryData{
		Version:   1,
		LastSaved: time.Now(),
		Events:    normalized,
	}
	return saveHistoryData(c, c.externalAgentActivityFile, data, len(normalized), "external agent activity history", "External agent activity history")
}

func newEmptyExternalAgentActivityHistoryData() *ExternalAgentActivityHistoryData {
	return &ExternalAgentActivityHistoryData{
		Version: 1,
		Events:  make([]ExternalAgentActivityRecord, 0),
	}
}

// SaveWorkflowPromptActivityHistory persists content-free workflow prompt
// activity markers to disk.
func (c *ConfigPersistence) SaveWorkflowPromptActivityHistory(events []WorkflowPromptActivityRecord) error {
	normalized := normalizeWorkflowPromptActivityRecords(events)
	data := WorkflowPromptActivityHistoryData{
		Version:   1,
		LastSaved: time.Now(),
		Events:    normalized,
	}
	return saveHistoryData(c, c.workflowPromptActivityFile, data, len(normalized), "workflow prompt activity history", "Workflow prompt activity history")
}

func newEmptyWorkflowPromptActivityHistoryData() *WorkflowPromptActivityHistoryData {
	return &WorkflowPromptActivityHistoryData{
		Version: 1,
		Events:  make([]WorkflowPromptActivityRecord, 0),
	}
}

// RecordExternalAgentActivity appends one content-free external-agent activity
// marker and prunes old records while holding the persistence lock, avoiding
// load-append-save races between concurrent agent requests.
func (c *ConfigPersistence) RecordExternalAgentActivity(record ExternalAgentActivityRecord) error {
	if c == nil {
		return nil
	}
	now := time.Now().UTC()
	if record.Timestamp.IsZero() {
		record.Timestamp = now
	}
	record, ok := normalizeExternalAgentActivityRecord(record)
	if !ok {
		return nil
	}
	return recordActivityHistoryLocked(c, c.externalAgentActivityFile,
		"external agent activity history", "Resetting unreadable external agent activity history",
		newEmptyExternalAgentActivityHistoryData,
		func(history *ExternalAgentActivityHistoryData) {
			if !externalAgentHistoryReadMarkerRecorded(history.Events, record) {
				history.Events = append(history.Events, record)
			}
			history.Events = pruneExternalAgentActivityRecords(
				history.Events,
				record.Timestamp.Add(-externalAgentActivityHistoryRetention),
				maxExternalAgentActivityHistoryRecords,
			)
			history.Version = 1
			history.LastSaved = now
		})
}

// recordActivityHistoryLocked is the shared load-append-save cycle behind the
// content-free activity Record* methods. It holds the persistence lock for the
// whole cycle so concurrent recorders cannot race, resets unreadable history
// files, and encrypts at rest when crypto is configured.
func recordActivityHistoryLocked[H any](
	c *ConfigPersistence,
	file string,
	label string,
	resetMsg string,
	newEmpty func() *H,
	appendAndPrune func(*H),
) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.EnsureConfigDir(); err != nil {
		return fmt.Errorf("prepare config directory for %s: %w", label, err)
	}

	history := newEmpty()
	data, err := c.fs.ReadFile(file)
	if err != nil {
		if !os.IsNotExist(err) {
			return fmt.Errorf("read %s: %w", label, err)
		}
	} else {
		if c.crypto != nil {
			if decrypted, decErr := c.crypto.Decrypt(data); decErr == nil {
				data = decrypted
			}
		}
		if unmarshalErr := json.Unmarshal(data, history); unmarshalErr != nil {
			log.Debug().Err(unmarshalErr).Str("file", file).Msg(resetMsg)
			history = newEmpty()
		}
	}

	appendAndPrune(history)

	jsonData, err := json.Marshal(history)
	if err != nil {
		return fmt.Errorf("marshal %s: %w", label, err)
	}
	if c.crypto != nil {
		encrypted, encErr := c.crypto.Encrypt(jsonData)
		if encErr != nil {
			return fmt.Errorf("encrypt %s: %w", label, encErr)
		}
		jsonData = encrypted
	}
	if err := c.writeConfigFileLocked(file, jsonData, 0600); err != nil {
		return fmt.Errorf("persist %s: %w", label, err)
	}
	return nil
}

// RecordWorkflowPromptActivity appends one content-free workflow prompt
// activity marker and prunes old records while holding the persistence lock,
// avoiding load-append-save races between concurrent Assistant and MCP
// requests.
func (c *ConfigPersistence) RecordWorkflowPromptActivity(record WorkflowPromptActivityRecord) error {
	if c == nil {
		return nil
	}
	now := time.Now().UTC()
	if record.Timestamp.IsZero() {
		record.Timestamp = now
	}
	record, ok := normalizeWorkflowPromptActivityRecord(record)
	if !ok {
		return nil
	}
	return recordActivityHistoryLocked(c, c.workflowPromptActivityFile,
		"workflow prompt activity history", "Resetting unreadable workflow prompt activity history",
		newEmptyWorkflowPromptActivityHistoryData,
		func(history *WorkflowPromptActivityHistoryData) {
			history.Events = append(history.Events, record)
			history.Events = pruneWorkflowPromptActivityRecords(
				history.Events,
				record.Timestamp.Add(-workflowPromptActivityHistoryRetention),
				maxWorkflowPromptActivityHistoryRecords,
			)
			history.Version = 1
			history.LastSaved = now
		})
}

// loadHistoryData generic helper for loading history data from disk.
// When crypto is non-nil, attempts to decrypt before parsing; falls back to
// plaintext on decryption failure (transparent migration from unencrypted files).
func loadHistoryData[T any](
	fs FileSystem,
	mu sync.Locker,
	filePath string,
	cryptoMgr *crypto.CryptoManager,
	emptyDataFactory func() *T,
	normalizeSlice func(*T),
	rewrite func(*T) error,
	getCount func(*T) int,
	getLastSaved func(*T) time.Time,
	logLabel string,
	strictDecode ...bool,
) (*T, error) {
	mu.Lock()
	defer mu.Unlock()

	data, err := fs.ReadFile(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return emptyDataFactory(), nil
		}
		return nil, err
	}

	migratedPlaintext := false
	// Attempt decryption; fall back to plaintext for migration from unencrypted files.
	if cryptoMgr != nil {
		if decrypted, decErr := cryptoMgr.Decrypt(data); decErr == nil {
			data = decrypted
		} else {
			log.Debug().Str("file", filePath).Msg("Failed to decrypt history data — falling back to plaintext")
			migratedPlaintext = true
		}
	}

	var historyData T
	if err := json.Unmarshal(data, &historyData); err != nil {
		log.Error().Err(err).Str("file", filePath).Msgf("Failed to parse %s file", logLabel)
		if len(strictDecode) > 0 && strictDecode[0] {
			return nil, fmt.Errorf("parse %s: %w", logLabel, err)
		}
		return emptyDataFactory(), nil
	}

	normalizeSlice(&historyData)

	if migratedPlaintext && rewrite != nil {
		if err := rewrite(&historyData); err != nil {
			return nil, err
		}
	}

	log.Info().
		Str("file", filePath).
		Int("count", getCount(&historyData)).
		Time("last_saved", getLastSaved(&historyData)).
		Msgf("%s loaded", logLabel)
	return &historyData, nil
}

// LoadAIUsageHistory loads AI usage events from disk.
func (c *ConfigPersistence) LoadAIUsageHistory() (*AIUsageHistoryData, error) {
	return loadHistoryData(
		c.fs,
		&c.mu,
		c.aiUsageHistoryFile,
		c.crypto,
		newEmptyAIUsageHistoryData,
		func(data *AIUsageHistoryData) {
			if data.Events == nil {
				data.Events = make([]AIUsageEventRecord, 0)
			}
		},
		func(data *AIUsageHistoryData) error {
			jsonData, err := json.Marshal(data)
			if err != nil {
				return fmt.Errorf("marshal ai usage history migration rewrite: %w", err)
			}
			return rewriteEncryptedJSONLocked(c, c.aiUsageHistoryFile, jsonData, "ai usage history migration rewrite")
		},
		func(data *AIUsageHistoryData) int {
			return len(data.Events)
		},
		func(data *AIUsageHistoryData) time.Time {
			return data.LastSaved
		},
		"AI usage history",
	)
}

// LoadExternalAgentActivityHistory loads external-agent activity markers from
// disk.
func (c *ConfigPersistence) LoadExternalAgentActivityHistory() (*ExternalAgentActivityHistoryData, error) {
	return loadHistoryData(
		c.fs,
		&c.mu,
		c.externalAgentActivityFile,
		c.crypto,
		newEmptyExternalAgentActivityHistoryData,
		func(data *ExternalAgentActivityHistoryData) {
			data.Events = normalizeExternalAgentActivityRecords(data.Events)
		},
		func(data *ExternalAgentActivityHistoryData) error {
			jsonData, err := json.Marshal(data)
			if err != nil {
				return fmt.Errorf("marshal external agent activity history migration rewrite: %w", err)
			}
			return rewriteEncryptedJSONLocked(c, c.externalAgentActivityFile, jsonData, "external agent activity history migration rewrite")
		},
		func(data *ExternalAgentActivityHistoryData) int {
			return len(data.Events)
		},
		func(data *ExternalAgentActivityHistoryData) time.Time {
			return data.LastSaved
		},
		"External agent activity history",
	)
}

// LoadWorkflowPromptActivityHistory loads content-free workflow prompt activity
// markers from disk.
func (c *ConfigPersistence) LoadWorkflowPromptActivityHistory() (*WorkflowPromptActivityHistoryData, error) {
	return loadHistoryData(
		c.fs,
		&c.mu,
		c.workflowPromptActivityFile,
		c.crypto,
		newEmptyWorkflowPromptActivityHistoryData,
		func(data *WorkflowPromptActivityHistoryData) {
			data.Events = normalizeWorkflowPromptActivityRecords(data.Events)
		},
		func(data *WorkflowPromptActivityHistoryData) error {
			jsonData, err := json.Marshal(data)
			if err != nil {
				return fmt.Errorf("marshal workflow prompt activity history migration rewrite: %w", err)
			}
			return rewriteEncryptedJSONLocked(c, c.workflowPromptActivityFile, jsonData, "workflow prompt activity history migration rewrite")
		},
		func(data *WorkflowPromptActivityHistoryData) int {
			return len(data.Events)
		},
		func(data *WorkflowPromptActivityHistoryData) time.Time {
			return data.LastSaved
		},
		"Workflow prompt activity history",
	)
}

// SavePatrolRunHistory persists patrol run history to disk, carrying the
// daily run and finding tallies forward across the capped run list it replaces.
func (c *ConfigPersistence) SavePatrolRunHistory(runs []PatrolRunRecord) error {
	c.patrolHistoryMu.Lock()
	defer c.patrolHistoryMu.Unlock()
	now := time.Now()
	data := PatrolRunHistoryData{
		Version:   1,
		LastSaved: now,
		Runs:      runs,
	}
	// A missing file loads as empty data with no error, so a load error here is
	// a real read failure. The tally is telemetry, so keep the save — but say
	// the tally is restarting rather than resetting it silently.
	if existing, err := c.LoadPatrolRunHistory(); err != nil {
		log.Warn().Err(err).Str("file", c.aiPatrolRunsFile).Msg("Failed to read existing patrol run history; daily run and finding tallies restart from this save")
	} else if existing != nil {
		data.NextScheduledAt = existing.NextScheduledAt
		data.ScheduleInterval = existing.ScheduleInterval
		data.DailyRuns = existing.DailyRuns
		data.RunTallyThrough = existing.RunTallyThrough
		data.DailyNewFindings = existing.DailyNewFindings
		data.NewFindingsTallyThrough = existing.NewFindingsTallyThrough
	}
	advancePatrolRunTally(&data, runs, now)
	return saveHistoryData(c, c.aiPatrolRunsFile, data, len(runs), "patrol run history", "Patrol run history")
}

// SavePatrolSchedule retains the timer cursor in the existing history envelope.
// Serialize with history writes so neither writer can discard the other's data.
func (c *ConfigPersistence) SavePatrolSchedule(next time.Time, interval time.Duration) error {
	c.patrolHistoryMu.Lock()
	defer c.patrolHistoryMu.Unlock()
	data, err := c.loadPatrolRunHistory(true)
	if err != nil {
		return fmt.Errorf("load patrol history before saving schedule: %w", err)
	}
	data.NextScheduledAt = next
	data.ScheduleInterval = interval
	data.LastSaved = time.Now()
	return saveHistoryData(c, c.aiPatrolRunsFile, data, len(data.Runs), "patrol schedule", "Patrol schedule")
}

func newEmptyPatrolRunHistoryData() *PatrolRunHistoryData {
	return &PatrolRunHistoryData{
		Version: 1,
		Runs:    make([]PatrolRunRecord, 0),
	}
}

// LoadPatrolRunHistory loads patrol run history from disk
func (c *ConfigPersistence) LoadPatrolRunHistory() (*PatrolRunHistoryData, error) {
	return c.loadPatrolRunHistory(false)
}

func (c *ConfigPersistence) loadPatrolRunHistory(strictDecode bool) (*PatrolRunHistoryData, error) {
	return loadHistoryData(
		c.fs,
		&c.mu,
		c.aiPatrolRunsFile,
		c.crypto,
		newEmptyPatrolRunHistoryData,
		func(data *PatrolRunHistoryData) {
			if data.Runs == nil {
				data.Runs = make([]PatrolRunRecord, 0)
			}
			if data.DailyRuns == nil {
				data.DailyRuns = make(map[string]int)
			}
			if data.DailyNewFindings == nil {
				data.DailyNewFindings = make(map[string]int)
			}
		},
		func(data *PatrolRunHistoryData) error {
			jsonData, err := json.Marshal(data)
			if err != nil {
				return fmt.Errorf("marshal patrol run history migration rewrite: %w", err)
			}
			return rewriteEncryptedJSONLocked(c, c.aiPatrolRunsFile, jsonData, "patrol run history migration rewrite")
		},
		func(data *PatrolRunHistoryData) int {
			return len(data.Runs)
		},
		func(data *PatrolRunHistoryData) time.Time {
			return data.LastSaved
		},
		"Patrol run history",
		strictDecode,
	)
}

// LoadSystemSettings loads system settings from file
func (c *ConfigPersistence) LoadSystemSettings() (*SystemSettings, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	data, err := c.fs.ReadFile(c.systemFile)
	if err != nil {
		if os.IsNotExist(err) {
			// Return nil if file doesn't exist - let env vars take precedence
			return nil, nil
		}
		return nil, err
	}

	settings := DefaultSystemSettings()
	if settings == nil {
		settings = &SystemSettings{}
	}
	if err := json.Unmarshal(data, settings); err != nil {
		return nil, err
	}

	log.Info().Str("file", c.systemFile).Msg("System settings loaded")
	return settings, nil
}

// updateEnvFile updates the .env file with new system settings
func (c *ConfigPersistence) updateEnvFile(envFile string, settings SystemSettings) error {
	// Check if .env file exists
	if _, err := c.fs.Stat(envFile); os.IsNotExist(err) {
		// File doesn't exist, nothing to update
		return nil
	}

	// Read the existing .env file content
	existingContent, err := c.fs.ReadFile(envFile)
	if err != nil {
		return fmt.Errorf("read env file %s: %w", envFile, err)
	}

	// Every line of .env is a setting, and the channel may come from an
	// imported backup or a hand-edited system.json. Only a supported channel
	// is written; any other value leaves the legacy line as it is.
	updateChannel, knownChannel := CanonicalUpdateChannel(settings.UpdateChannel)

	var lines []string
	scanner := bufio.NewScanner(bytes.NewReader(existingContent))

	for scanner.Scan() {
		line := scanner.Text()

		// Skip legacy POLLING_INTERVAL lines - replaced by system.json PVE_POLLING_INTERVAL
		if strings.HasPrefix(line, "POLLING_INTERVAL=") {
			continue
		} else if strings.HasPrefix(line, "UPDATE_CHANNEL=") && knownChannel {
			lines = append(lines, fmt.Sprintf("UPDATE_CHANNEL=%s", updateChannel))
		} else if strings.HasPrefix(line, "AUTO_UPDATE_ENABLED=") {
			// Always update AUTO_UPDATE_ENABLED when the line exists
			lines = append(lines, fmt.Sprintf("AUTO_UPDATE_ENABLED=%t", settings.AutoUpdateEnabled))
		} else {
			lines = append(lines, line)
		}
	}

	if err := scanner.Err(); err != nil {
		return fmt.Errorf("scan env file %s: %w", envFile, err)
	}

	// Note: legacy POLLING_INTERVAL is deprecated and no longer written

	// Build the new content
	content := strings.Join(lines, "\n")
	if len(lines) > 0 && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}

	// Only write if content actually changed
	// This prevents unnecessary .env rewrites that trigger the config watcher,
	// which can cause API tokens to be overwritten (related to #685)
	if string(existingContent) == content {
		log.Debug().Str("file", envFile).Msg("Skipping .env update - content unchanged")
		return nil
	}

	// Preserve owner permissions, never group/other access to environment secrets.
	perm := os.FileMode(0600)
	if info, err := c.fs.Stat(envFile); err == nil {
		perm = info.Mode().Perm() & 0700
		if perm == 0 {
			perm = 0600
		}
	}
	return c.writeConfigFileLocked(envFile, []byte(content), perm)
}

// IsEncryptionEnabled returns whether the config persistence has encryption enabled
func (c *ConfigPersistence) IsEncryptionEnabled() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.crypto != nil
}

// cleanupOldBackups removes old backup files, keeping only the most recent N backups
func (c *ConfigPersistence) cleanupOldBackups(pattern string) {
	// Use filepath.Glob to find all backup files matching the pattern
	matches, err := filepath.Glob(pattern)
	if err != nil {
		log.Warn().Err(err).Str("pattern", pattern).Msg("Failed to find backup files for cleanup")
		return
	}

	// Keep only the last 10 backups
	const maxBackups = 10
	if len(matches) <= maxBackups {
		return
	}

	// Sort by modification time (oldest first)
	type fileInfo struct {
		path    string
		modTime time.Time
	}
	var files []fileInfo
	for _, match := range matches {
		info, err := c.fs.Stat(match)
		if err != nil {
			continue
		}
		files = append(files, fileInfo{path: match, modTime: info.ModTime()})
	}

	// Sort oldest first using efficient sort
	sort.Slice(files, func(i, j int) bool {
		return files[i].modTime.Before(files[j].modTime)
	})

	// Delete oldest backups (keep last 10)
	toDelete := len(files) - maxBackups
	for i := 0; i < toDelete; i++ {
		if err := c.fs.Remove(files[i].path); err != nil {
			log.Warn().Err(err).Str("file", files[i].path).Msg("Failed to delete old backup")
		} else {
			log.Debug().Str("file", files[i].path).Msg("Deleted old backup")
		}
	}
}

// LoadGuestMetadata loads guest metadata from disk
func (c *ConfigPersistence) LoadGuestMetadata() (*GuestMetadataStore, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	return NewGuestMetadataStore(c.configDir, c.fs), nil
}

// LoadDockerMetadata loads docker metadata from disk
func (c *ConfigPersistence) LoadDockerMetadata() (*DockerMetadataStore, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	return NewDockerMetadataStore(c.configDir, c.fs), nil
}

// LoadAgentProfiles loads agent profiles from file
func (c *ConfigPersistence) LoadAgentProfiles() ([]models.AgentProfile, error) {
	return loadSlice[models.AgentProfile](c, c.agentProfilesFile, true)
}

// SaveAgentProfiles saves agent profiles to file
func (c *ConfigPersistence) SaveAgentProfiles(profiles []models.AgentProfile) error {
	return saveJSON(c, c.agentProfilesFile, profiles, true)
}

// LoadAgentProfileAssignments loads agent profile assignments from file
func (c *ConfigPersistence) LoadAgentProfileAssignments() ([]models.AgentProfileAssignment, error) {
	return loadSlice[models.AgentProfileAssignment](c, c.agentAssignmentsFile, true)
}

// SaveAgentProfileAssignments saves agent profile assignments to file
func (c *ConfigPersistence) SaveAgentProfileAssignments(assignments []models.AgentProfileAssignment) error {
	return saveJSON(c, c.agentAssignmentsFile, assignments, true)
}

// LoadAgentProfileVersions loads profile version history from file
func (c *ConfigPersistence) LoadAgentProfileVersions() ([]models.AgentProfileVersion, error) {
	return loadSlice[models.AgentProfileVersion](c, filepath.Join(c.configDir, "profile-versions.json"), true)
}

// SaveAgentProfileVersions saves profile version history to file
func (c *ConfigPersistence) SaveAgentProfileVersions(versions []models.AgentProfileVersion) error {
	return saveJSON(c, filepath.Join(c.configDir, "profile-versions.json"), versions, true)
}

// LoadProfileDeploymentStatus loads deployment status from file
func (c *ConfigPersistence) LoadProfileDeploymentStatus() ([]models.ProfileDeploymentStatus, error) {
	return loadSlice[models.ProfileDeploymentStatus](c, filepath.Join(c.configDir, "profile-deployments.json"), true)
}

// SaveProfileDeploymentStatus saves deployment status to file
func (c *ConfigPersistence) SaveProfileDeploymentStatus(status []models.ProfileDeploymentStatus) error {
	return saveJSON(c, filepath.Join(c.configDir, "profile-deployments.json"), status, true)
}

// LoadProfileChangeLogs loads change logs from file
func (c *ConfigPersistence) LoadProfileChangeLogs() ([]models.ProfileChangeLog, error) {
	return loadSlice[models.ProfileChangeLog](c, filepath.Join(c.configDir, "profile-changelog.json"), true)
}

// SaveProfileChangeLogs saves change logs to file
func (c *ConfigPersistence) SaveProfileChangeLogs(logs []models.ProfileChangeLog) error {
	return saveJSON(c, filepath.Join(c.configDir, "profile-changelog.json"), logs, true)
}

// AppendProfileChangeLog adds a new entry to the change log
func (c *ConfigPersistence) AppendProfileChangeLog(entry models.ProfileChangeLog) error {
	logs, err := c.LoadProfileChangeLogs()
	if err != nil {
		return fmt.Errorf("load profile change logs: %w", err)
	}

	// Keep last 1000 entries
	if len(logs) >= 1000 {
		logs = logs[len(logs)-999:]
	}

	logs = append(logs, entry)
	return c.SaveProfileChangeLogs(logs)
}

// ============================================
// AI Chat Sessions Persistence
// ============================================

// AIChatSessionsData is the top-level container for chat sessions
type AIChatSessionsData struct {
	Version   int                       `json:"version"`
	LastSaved time.Time                 `json:"last_saved"`
	Sessions  map[string]*AIChatSession `json:"sessions"` // keyed by session ID
}

// AIChatSession represents a single chat conversation
type AIChatSession struct {
	ID        string          `json:"id"`
	Username  string          `json:"username"` // owner (from auth), empty for single-user
	Title     string          `json:"title"`    // auto-generated or user-set
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
	Messages  []AIChatMessage `json:"messages"`
}

// AIChatMessage represents a single message in a chat session
type AIChatMessage struct {
	ID        string               `json:"id"`
	Role      string               `json:"role"` // "user" or "assistant"
	Content   string               `json:"content"`
	Timestamp time.Time            `json:"timestamp"`
	Model     string               `json:"model,omitempty"`
	Tokens    *AIChatMessageTokens `json:"tokens,omitempty"`
	ToolCalls []AIChatToolCall     `json:"tool_calls,omitempty"`
}

// AIChatMessageTokens tracks token usage for a message
type AIChatMessageTokens struct {
	Input  int `json:"input"`
	Output int `json:"output"`
}

// AIChatToolCall represents a tool call made during a message
type AIChatToolCall struct {
	Name    string `json:"name"`
	Input   string `json:"input"`
	Output  string `json:"output"`
	Success bool   `json:"success"`
}

// SaveAIChatSessions persists all chat sessions to disk
func (c *ConfigPersistence) SaveAIChatSessions(sessions map[string]*AIChatSession) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.EnsureConfigDir(); err != nil {
		return fmt.Errorf("prepare config directory for ai chat sessions: %w", err)
	}

	data := AIChatSessionsData{
		Version:   1,
		LastSaved: time.Now(),
		Sessions:  sessions,
	}

	jsonData, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal ai chat sessions: %w", err)
	}

	if c.crypto != nil {
		if encrypted, encErr := c.crypto.Encrypt(jsonData); encErr == nil {
			jsonData = encrypted
		} else {
			return fmt.Errorf("encrypt ai chat sessions: %w", encErr)
		}
	}

	if err := c.writeConfigFileLocked(c.aiChatSessionsFile, jsonData, 0600); err != nil {
		return fmt.Errorf("persist ai chat sessions: %w", err)
	}

	log.Debug().
		Str("file", c.aiChatSessionsFile).
		Int("count", len(sessions)).
		Msg("AI chat sessions saved")
	return nil
}

// LoadAIChatSessions loads all chat sessions from disk
func (c *ConfigPersistence) LoadAIChatSessions() (*AIChatSessionsData, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	data, err := c.fs.ReadFile(c.aiChatSessionsFile)
	if err != nil {
		if os.IsNotExist(err) {
			return &AIChatSessionsData{
				Version:  1,
				Sessions: make(map[string]*AIChatSession),
			}, nil
		}
		return nil, err
	}

	migratedPlaintext := false
	// Attempt decryption; fall back to plaintext for migration from unencrypted files.
	if c.crypto != nil {
		if decrypted, decErr := c.crypto.Decrypt(data); decErr == nil {
			data = decrypted
		} else {
			migratedPlaintext = true
		}
	}

	var sessionsData AIChatSessionsData
	if err := json.Unmarshal(data, &sessionsData); err != nil {
		log.Error().Err(err).Str("file", c.aiChatSessionsFile).Msg("Failed to parse AI chat sessions file")
		// Move the file aside before reporting empty data: SaveAIChatSession,
		// DeleteAIChatSession, and CleanupOldAIChatSessions rewrite the file
		// from what this loader returns, which would permanently destroy the
		// user conversations it still holds. An undecryptable file lands here
		// too — a failed Decrypt falls back to parsing the raw ciphertext as
		// JSON. If the file cannot be moved aside, fail the load so those
		// savers abort instead of clobbering it.
		if preserveErr := c.preserveCorruptConfigFileLocked(c.aiChatSessionsFile); preserveErr != nil {
			return nil, fmt.Errorf("preserve unparseable AI chat sessions file %s: %w", c.aiChatSessionsFile, preserveErr)
		}
		return &AIChatSessionsData{
			Version:  1,
			Sessions: make(map[string]*AIChatSession),
		}, nil
	}

	if sessionsData.Sessions == nil {
		sessionsData.Sessions = make(map[string]*AIChatSession)
	}

	if migratedPlaintext {
		jsonData, err := json.MarshalIndent(sessionsData, "", "  ")
		if err != nil {
			return nil, fmt.Errorf("marshal ai chat sessions migration rewrite: %w", err)
		}
		if err := rewriteEncryptedJSONLocked(c, c.aiChatSessionsFile, jsonData, "ai chat sessions migration rewrite"); err != nil {
			return nil, err
		}
	}

	log.Debug().
		Str("file", c.aiChatSessionsFile).
		Int("count", len(sessionsData.Sessions)).
		Msg("AI chat sessions loaded")
	return &sessionsData, nil
}

// SaveAIChatSession saves or updates a single chat session
func (c *ConfigPersistence) SaveAIChatSession(session *AIChatSession) error {
	sessionsData, err := c.LoadAIChatSessions()
	if err != nil {
		return fmt.Errorf("load ai chat sessions: %w", err)
	}

	session.UpdatedAt = time.Now()
	sessionsData.Sessions[session.ID] = session

	return c.SaveAIChatSessions(sessionsData.Sessions)
}

// DeleteAIChatSession removes a chat session by ID
func (c *ConfigPersistence) DeleteAIChatSession(sessionID string) error {
	sessionsData, err := c.LoadAIChatSessions()
	if err != nil {
		return fmt.Errorf("load ai chat sessions: %w", err)
	}

	delete(sessionsData.Sessions, sessionID)
	return c.SaveAIChatSessions(sessionsData.Sessions)
}

// GetAIChatSessionsForUser returns all sessions for a specific user (or all if username is empty)
func (c *ConfigPersistence) GetAIChatSessionsForUser(username string) ([]*AIChatSession, error) {
	sessionsData, err := c.LoadAIChatSessions()
	if err != nil {
		return nil, err
	}

	var result []*AIChatSession
	for _, session := range sessionsData.Sessions {
		// If username filter is empty, return all; otherwise filter by username
		if username == "" || session.Username == username {
			result = append(result, session)
		}
	}

	// Sort by UpdatedAt descending (most recent first)
	sort.Slice(result, func(i, j int) bool {
		return result[i].UpdatedAt.After(result[j].UpdatedAt)
	})

	return result, nil
}

// CleanupOldAIChatSessions removes sessions older than maxAge
func (c *ConfigPersistence) CleanupOldAIChatSessions(maxAge time.Duration) (int, error) {
	sessionsData, err := c.LoadAIChatSessions()
	if err != nil {
		return 0, err
	}

	cutoff := time.Now().Add(-maxAge)
	removed := 0

	for id, session := range sessionsData.Sessions {
		if session.UpdatedAt.Before(cutoff) {
			delete(sessionsData.Sessions, id)
			removed++
		}
	}

	if removed > 0 {
		if err := c.SaveAIChatSessions(sessionsData.Sessions); err != nil {
			return 0, err
		}
		log.Info().
			Int("removed", removed).
			Dur("max_age", maxAge).
			Msg("Cleaned up old AI chat sessions")
	}

	return removed, nil
}
