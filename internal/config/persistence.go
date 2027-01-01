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
	"sync/atomic"
	"time"
	"unicode"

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
	mu                           persistenceMutex
	systemSettingsMu             persistenceMutex // Dedicated per-directory lock isolating system.json from c.mu (API tokens/auth).
	topologyMu                   persistenceMutex // Dedicated per-directory lock isolating topology tally files from c.mu and systemSettingsMu.
	topologyFailedDays           map[string]uint8
	topologyHistoryLostDay       string
	topologyPrunedBefore         string
	topologyHighWaterMu          sync.Mutex // Fast in-memory lock (no disk I/O) for pending writes and dropped/timeout failures.
	localTopologyHW              topologyDirHighWaterState
	topologyPendingWriteDays     map[string]int
	topologyInMemoryMaxFailedDay string
	// Local fallback only for literal test fixtures with empty configDir.
	topologyEnvLocalForcedEnabled        atomic.Bool
	topologyEnvLocalForcedDisabled       atomic.Bool
	topologyInMemoryRequestLossDay       string
	topologyInMemoryRequestLossGen       uint64
	topologyDirtyUncertaintyDay          string
	topologyDirtyMaintenanceCheckConsent bool
	topologyDirtyMaintenanceConsentGen   uint64
	topologyDirtyRequestLossDay          string
	topologyDirtyRequestLossGen          uint64
	topologyDirtyPrunedBefore            string
	topologyDirtyMissingDay              string
	topologyDirtyMarkMissing             bool
	topologyDirtyClearMissing            bool
	topologyDirtyReappearedBeforeMissing bool
	topologyDirtyFailedDays              map[string]topologyFailedDayRetry
	topologyRetryUncertaintyDay          string
	topologyRetryMaintenanceCheckConsent bool
	topologyRetryMaintenanceConsentGen   uint64
	topologyRetryRequestLossDay          string
	topologyRetryRequestLossGen          uint64
	topologyRetryPrunedBefore            string
	topologyRetryMissingDay              string
	topologyRetryMarkMissing             bool
	topologyRetryClearMissing            bool
	topologyRetryReappearedBeforeMissing bool
	topologyRetryFailedDays              map[string]topologyFailedDayRetry
	topologyInFlightFailedDays           map[string]topologyFailedDayRetry
	topologyInFlightMarkMissing          bool
	topologyInFlightUncertaintyDay       string
	topologyInFlightPrunedBefore         string
	topologyDirtyLossWorkerRunning       bool
	topologyInitPending                  bool
	topologyInitDone                     chan struct{}
	topologyClosed                       bool
	topologyUncertaintyWG                sync.WaitGroup
	// topologyTallyMissing and topologyMissingClearedInMemory live on topologyHW() so multiple handles share them.
	tenantScoped               bool       // Non-default org persistence never governs root telemetry consent.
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
	fsMu                       sync.RWMutex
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
	return newConfigPersistenceWithMode(configDir, false)
}

func newConfigPersistenceReadOnly(configDir string) (*ConfigPersistence, error) {
	return newConfigPersistenceWithMode(configDir, true)
}

func newConfigPersistenceWithMode(configDir string, readOnly bool) (*ConfigPersistence, error) {
	resolvedConfigDir, resolvedPaths, err := resolveConfigPersistencePaths(configDir)
	if err != nil {
		return nil, err
	}

	var cryptoMgr *crypto.CryptoManager
	if readOnly {
		cryptoMgr, err = crypto.LoadCryptoManagerReadOnlyAt(resolvedConfigDir)
		if err != nil {
			return nil, err
		}
	} else {
		// Initialize crypto manager
		cryptoMgr, err = crypto.NewCryptoManagerAt(resolvedConfigDir)
		if err != nil {
			return nil, err
		}
	}

	dirLockKey := registerCanonicalDirKey(resolvedConfigDir)
	var systemSettingsLockKey, topologyLockKey string
	if dirLockKey != "" {
		systemSettingsLockKey = dirLockKey + "\x00system-settings"
		topologyLockKey = dirLockKey + "\x00topology-tally"
	}
	cp := &ConfigPersistence{
		mu:                         persistenceMutex{directory: dirLockKey},
		systemSettingsMu:           persistenceMutex{directory: systemSettingsLockKey},
		topologyMu:                 persistenceMutex{directory: topologyLockKey},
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
	unlock := lockOrganizationFileForWrite(c.orgFile)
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
	AdvanceOrgMembershipGeneration()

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

// writeConfigFileDurableLocked writes a config file durably (fsync file +
// parent dir), or stages it in an active import transaction (whose Commit
// fsyncs file + parent dir). Caller MUST hold c.mu.
func (c *ConfigPersistence) writeConfigFileDurableLocked(path string, data []byte, perm os.FileMode) error {
	tx := c.tx
	if tx != nil {
		if err := tx.StageFile(path, data, perm); err != nil {
			return fmt.Errorf("stage config file %s: %w", path, err)
		}
		return nil
	}
	return writeConfigFileAtomicDurable(c.fs, path, data, perm)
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
	return saveJSONWithLimit(c, filePath, data, encrypt, maxConfigStateFileSizeBytes)
}

func saveJSONWithLimit[T any](c *ConfigPersistence, filePath string, data T, encrypt bool, maxBytes int64) error {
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

	if maxBytes > 0 && int64(len(jsonData)) > maxBytes {
		return fmt.Errorf("%w: encoded config data for %s is %d bytes (limit %d)", ErrFileTooLarge, filePath, len(jsonData), maxBytes)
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
	return rewriteEncryptedJSONWithLimitLocked(c, filePath, jsonData, context, maxConfigStateFileSizeBytes)
}

func rewriteEncryptedJSONWithLimitLocked(c *ConfigPersistence, filePath string, jsonData []byte, context string, maxBytes int64) error {
	if c.crypto != nil {
		encrypted, err := c.crypto.Encrypt(jsonData)
		if err != nil {
			return fmt.Errorf("encrypt %s: %w", context, err)
		}
		jsonData = encrypted
	}

	if maxBytes > 0 && int64(len(jsonData)) > maxBytes {
		return fmt.Errorf("%w: encoded %s is %d bytes (limit %d)", ErrFileTooLarge, context, len(jsonData), maxBytes)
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
	return rewriteEncryptedJSONWithLimitLocked(c, filePath, jsonData, context, maxConfigSliceFileSizeBytes)
}

func loadEncryptedJSONLocked[T any](c *ConfigPersistence, filePath string, target *T, context string) (bool, []byte, error) {
	data, err := readLimitedRegularFileFS(c.fs, filePath, maxConfigStateFileSizeBytes)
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
	return loadSliceWithMode[T](c, filePath, decrypt, false)
}

func loadSliceReadOnly[T any](c *ConfigPersistence, filePath string, decrypt bool) ([]T, error) {
	return loadSliceWithMode[T](c, filePath, decrypt, true)
}

func loadSliceWithMode[T any](c *ConfigPersistence, filePath string, decrypt bool, readOnly bool) ([]T, error) {
	if readOnly {
		c.mu.RLock()
		defer c.mu.RUnlock()
	} else {
		c.mu.Lock()
		defer c.mu.Unlock()
	}

	data, err := readLimitedRegularFileFS(c.fs, filePath, maxConfigSliceFileSizeBytes)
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

	if migratedPlaintext && !readOnly {
		if err := rewriteEncryptedSliceLocked(c, filePath, result, "config slice migration rewrite"); err != nil {
			return nil, err
		}
	}

	return result, nil
}

// loadJSON is a generic helper that reads a JSON file, optionally decrypts,
// and unmarshals into the provided target value. Caller must NOT already hold c.mu.
func loadJSON[T any](c *ConfigPersistence, filePath string, decrypt bool, target *T) error {
	return loadJSONWithMode(c, filePath, decrypt, target, false)
}

func loadJSONReadOnly[T any](c *ConfigPersistence, filePath string, decrypt bool, target *T) error {
	return loadJSONWithMode(c, filePath, decrypt, target, true)
}

func loadJSONWithMode[T any](c *ConfigPersistence, filePath string, decrypt bool, target *T, readOnly bool) error {
	if readOnly {
		c.mu.RLock()
		defer c.mu.RUnlock()
	} else {
		c.mu.Lock()
		defer c.mu.Unlock()
	}

	data, err := readLimitedRegularFileFS(c.fs, filePath, maxConfigStateFileSizeBytes)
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

	if migratedPlaintext && !readOnly {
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

// persistMetadataDurable writes metadata atomically and fsyncs both the file
// and its parent directory before returning so acknowledged security policy
// overrides survive power loss.
func persistMetadataDurable(fs FileSystem, dataPath, fileName string, data []byte) error {
	filePath := filepath.Join(dataPath, fileName)

	log.Debug().Str("path", filePath).Msg("Saving metadata durably to disk")

	if err := fs.MkdirAll(dataPath, 0o700); err != nil {
		return fmt.Errorf("failed to create data directory: %w", err)
	}

	if err := writeConfigFileAtomicDurable(fs, filePath, data, 0o600); err != nil {
		return fmt.Errorf("failed to durably persist metadata file: %w", err)
	}

	return nil
}

// LoadAPITokens loads API token metadata from disk. Only a first load may
// interpret a missing file as an unconfigured installation. A present file must
// contain complete JSON; a zero-byte/truncated write is not an empty inventory.
func (c *ConfigPersistence) LoadAPITokens() ([]APITokenRecord, error) {
	tokens, _, _, err := c.loadAPITokenSnapshotWithGen(true)
	return tokens, err
}

// LoadAPITokenSnapshotForReload loads the authoritative API token inventory
// for a running server hot reload (requiring an existing file so a replacement
// gap cannot wipe live tokens) and returns the post-migration token generation
// captured inside c.mu.Lock().
func (c *ConfigPersistence) LoadAPITokenSnapshotForReload() ([]APITokenRecord, uint64, error) {
	tokens, _, gen, err := c.loadAPITokenSnapshotWithGen(false)
	return tokens, gen, err
}

// A hot reload needs positive saved authority, including for an empty inventory.
// Do not Stat before reading: losing a file between the two observations would
// otherwise turn a replacement window into a successful empty snapshot.
// The fingerprint belongs to the exact bytes decoded below, never a later
// read/stat that could observe an external replacement after this snapshot.
// A canonical migration may rewrite the file; polling will observe that new
// encoding on its next pass without overlooking any intervening withdrawal.
func (c *ConfigPersistence) loadAPITokenSnapshot(allowMissing bool) ([]APITokenRecord, string, error) {
	tokens, hash, _, err := c.loadAPITokenSnapshotWithGen(allowMissing)
	return tokens, hash, err
}

func (c *ConfigPersistence) loadAPITokenSnapshotWithGen(allowMissing bool) ([]APITokenRecord, string, uint64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.loadAPITokenSnapshotLocked(allowMissing)
}

func (c *ConfigPersistence) loadAPITokenSnapshotLocked(allowMissing bool) ([]APITokenRecord, string, uint64, error) {
	data, err := readLimitedRegularFileFS(c.fs, c.apiTokensFile, maxAPITokensFileSizeBytes)
	if err != nil {
		if allowMissing && os.IsNotExist(err) {
			return []APITokenRecord{}, "", APITokensGeneration(), nil
		}
		return nil, "", 0, fmt.Errorf("read api tokens file %s: %w", c.apiTokensFile, err)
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
		return nil, "", 0, fmt.Errorf("decode api tokens file %s: %w", c.apiTokensFile, err)
	}
	// Legacy Pulse releases serialized a nil token slice as JSON null when the
	// last token was revoked (explicitly tested in watcher_test.go and
	// watcher_token_discovery_test.go). Normalize nil to an empty slice while
	// continuing to reject non-array/malformed payloads.
	if tokens == nil {
		tokens = []APITokenRecord{}
	}

	migrations, err := canonicalizeAPITokens(tokens)
	if err != nil {
		return nil, "", 0, fmt.Errorf("validate api token authority in %s: %w", c.apiTokensFile, err)
	}
	if migratedPlaintext || migrations.changed() {
		if err := c.persistAPITokensLockedWithGen(tokens, false); err != nil {
			return nil, "", 0, fmt.Errorf("persist canonical api tokens file %s: %w", c.apiTokensFile, err)
		}
		log.Warn().
			Bool("encrypted_plaintext", migratedPlaintext && c.crypto != nil).
			Int("missing_ids", migrations.missingIDs).
			Int("legacy_scopes", migrations.legacyScopes).
			Int("legacy_org_bindings", migrations.legacyOrgBindings).
			Int("role_scope_reductions", migrations.roleScopeReductions).
			Msg("Migrated API token metadata before loading")
	}

	return tokens, hex.EncodeToString(digest[:]), APITokensGeneration(), nil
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
	return saveJSONWithLimit(c, c.trueNASFile, stored, true, maxConfigSliceFileSizeBytes)
}

// LoadTrueNASConfig loads TrueNAS instance configuration from encrypted storage.
func (c *ConfigPersistence) LoadTrueNASConfig() ([]TrueNASInstance, error) {
	return c.loadTrueNASConfig(false)
}

// LoadTrueNASConfigReadOnly loads TrueNAS instance configuration without
// rewriting legacy plaintext files.
func (c *ConfigPersistence) LoadTrueNASConfigReadOnly() ([]TrueNASInstance, error) {
	return c.loadTrueNASConfig(true)
}

func (c *ConfigPersistence) loadTrueNASConfig(readOnly bool) ([]TrueNASInstance, error) {
	var (
		stored []storedTrueNASInstance
		err    error
	)
	if readOnly {
		stored, err = loadSliceReadOnly[storedTrueNASInstance](c, c.trueNASFile, true)
	} else {
		stored, err = loadSlice[storedTrueNASInstance](c, c.trueNASFile, true)
	}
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
	return saveJSONWithLimit(c, c.vmwareFile, instances, true, maxConfigSliceFileSizeBytes)
}

// LoadVMwareConfig loads VMware vCenter instance configuration from encrypted
// storage.
func (c *ConfigPersistence) LoadVMwareConfig() ([]VMwareVCenterInstance, error) {
	return loadSlice[VMwareVCenterInstance](c, c.vmwareFile, true)
}

// LoadVMwareConfigReadOnly loads VMware vCenter instance configuration without
// rewriting legacy plaintext files.
func (c *ConfigPersistence) LoadVMwareConfigReadOnly() ([]VMwareVCenterInstance, error) {
	return loadSliceReadOnly[VMwareVCenterInstance](c, c.vmwareFile, true)
}

// SaveAvailabilityTargets persists agentless availability target configuration
// to encrypted storage.
func (c *ConfigPersistence) SaveAvailabilityTargets(targets []AvailabilityTarget) error {
	normalized := make([]AvailabilityTarget, 0, len(targets))
	for _, target := range targets {
		normalized = append(normalized, NormalizeAvailabilityTarget(target))
	}
	return saveJSONWithLimit(c, c.availabilityFile, normalized, true, maxConfigSliceFileSizeBytes)
}

// LoadAvailabilityTargets loads agentless availability target configuration
// from encrypted storage.
func (c *ConfigPersistence) LoadAvailabilityTargets() ([]AvailabilityTarget, error) {
	return c.loadAvailabilityTargets(false)
}

// LoadAvailabilityTargetsReadOnly loads agentless availability target
// configuration without rewriting legacy plaintext files.
func (c *ConfigPersistence) LoadAvailabilityTargetsReadOnly() ([]AvailabilityTarget, error) {
	return c.loadAvailabilityTargets(true)
}

func (c *ConfigPersistence) loadAvailabilityTargets(readOnly bool) ([]AvailabilityTarget, error) {
	var (
		targets []AvailabilityTarget
		err     error
	)
	if readOnly {
		targets, err = loadSliceReadOnly[AvailabilityTarget](c, c.availabilityFile, true)
	} else {
		targets, err = loadSlice[AvailabilityTarget](c, c.availabilityFile, true)
	}
	if err != nil {
		return nil, err
	}
	for i := range targets {
		targets[i] = NormalizeAvailabilityTarget(targets[i])
	}
	return targets, nil
}

// SaveAvailabilityPushState persists what push checks last heard, so a restart
// does not forget which jobs are due.
func (c *ConfigPersistence) SaveAvailabilityPushState(state any) error {
	return saveJSONWithLimit(c, filepath.Join(c.configDir, "availability_push_state.enc"), state, true, maxConfigSliceFileSizeBytes)
}

// LoadAvailabilityPushState reads what SaveAvailabilityPushState wrote.
func (c *ConfigPersistence) LoadAvailabilityPushState(state any) error {
	return loadJSONReadOnly(c, filepath.Join(c.configDir, "availability_push_state.enc"), true, &state)
}

// SaveAPITokens persists API token metadata to disk.
func (c *ConfigPersistence) SaveAPITokens(tokens []APITokenRecord) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.persistAPITokensLocked(tokens)
}

// WithAPITokenWriteLock runs fn while holding this directory's persistence lock
// c.mu (caller holds config.Mu.Lock() for root inventories), keeping pending
// root-import refresh, caller revalidation, mutation, and save in one atomic
// transaction so ImportConfig cannot commit between check and save.
func (c *ConfigPersistence) WithAPITokenWriteLock(fn func() error) error {
	if c == nil {
		return fn()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return fn()
}

// SyncPendingRootImportTokensAlreadyLocked refreshes cfg.APITokens from disk
// when a committed root backup import has not yet been published into memory.
// Caller must hold both config.Mu.Lock() and c.mu.Lock() (via WithAPITokenWriteLock).
// Returns an error if the authoritative disk snapshot cannot be read so callers
// fail closed instead of mutating or authorizing against stale inventory.
// ErrRootTokensImportRollbackFailed is returned when a failed root import left
// on-disk token state partially restored; callers must fail closed instead of
// silently publishing the ambiguous on-disk file as a committed import.
var ErrRootTokensImportRollbackFailed = errors.New("root api token import rollback failed: manual repair or replacement required")
var ErrTenantTokensImportPending = errors.New("tenant api token import pending monitor reload")

func (c *ConfigPersistence) SyncPendingRootImportTokensAlreadyLocked(cfg *Config) error {
	if c == nil || cfg == nil {
		return nil
	}
	importGen, pending, rollbackFailed, _ := c.rootTokensImportStatus()
	if !pending {
		return nil
	}
	if rollbackFailed {
		return ErrRootTokensImportRollbackFailed
	}
	if c.tenantScoped {
		// Only MultiTenantMonitor.GetMonitor may clear a tenant directory's
		// pending import fence upon publishing the active tenant monitor.
		// A retired tenant monitor's Config must never clear the active fence.
		return ErrTenantTokensImportPending
	}
	tokens, _, _, err := c.loadAPITokenSnapshotLocked(false)
	if err != nil {
		return fmt.Errorf("refresh imported api tokens: %w", err)
	}
	cfg.APITokens = tokens
	cfg.SortAPITokens()
	c.ClearRootTokensImportPending(importGen)
	return nil
}

// SaveAPITokensAlreadyLocked persists tokens while caller already holds c.mu.Lock()
// via WithAPITokenWriteLock.
func (c *ConfigPersistence) SaveAPITokensAlreadyLocked(tokens []APITokenRecord) error {
	return c.persistAPITokensLocked(tokens)
}

// SaveAPITokensReplaceInventory intentionally replaces the full token inventory
// (used only by first-run security setup and factory reset), clearing any
// pending root-import reload flag ONLY AFTER durable persistence succeeds so a
// failed write never reopens stale pre-import token authority.
// LoadAPITokensAlreadyLocked reads the authoritative on-disk API token
// inventory while caller already holds c.mu.Lock() via WithAPITokenWriteLock.
// Fails closed if a root import rollback failed and requires repair.
// ConfigDir returns the cleaned configuration directory path for this store.
func (c *ConfigPersistence) ConfigDir() string {
	if c == nil {
		return ""
	}
	return c.configDir
}

// BindCanonicalDirKeys resolves ConfigPath and DataPath once at config binding
// time (outside hot locks) so hot-path checks such as
// HasPendingRootTokensImportForConfig never perform relative-path or symlink
// syscalls while holding config.Mu.
func (c *Config) BindCanonicalDirKeys() {
	if c == nil {
		return
	}
	if strings.TrimSpace(c.ConfigPath) != "" {
		c.canonicalConfigDirKey = registerCanonicalDirKey(ResolveRuntimeDataDir(c.ConfigPath))
	} else {
		c.canonicalConfigDirKey = ""
	}
	if strings.TrimSpace(c.DataPath) != "" {
		c.canonicalDataDirKey = registerCanonicalDirKey(ResolveRuntimeDataDir(c.DataPath))
	} else {
		c.canonicalDataDirKey = ""
	}
}

// LockKey returns the canonical directory lock identity shared by c.mu so
// multi-inventory callers can deduplicate and order persistence locks without
// double-locking handles that alias the same directory via relative or symlink paths.
func (c *ConfigPersistence) LockKey() string {
	if c == nil {
		return ""
	}
	if c.mu.directory != "" {
		return c.mu.directory
	}
	return normalizeDirStateKey(c.configDir)
}

func (c *ConfigPersistence) canonicalDirKey() string {
	if c == nil {
		return ""
	}
	if c.mu.directory != "" {
		return c.mu.directory
	}
	return resolveDirStateKeyForDiskOrBarrier(c.configDir)
}

func (c *ConfigPersistence) LoadAPITokensAlreadyLocked() ([]APITokenRecord, error) {
	tokens, _, err := c.LoadAPITokensWithExistsAlreadyLocked()
	return tokens, err
}

// LoadAPITokensWithExistsAlreadyLocked reads the authoritative on-disk API
// token inventory and reports whether api_tokens.json exists on disk.
// LoadAPITokensForTenantReload loads a tenant's authoritative API tokens and
// captures both the active import generation and the committed directory
// revision under c.mu.Lock(), failing closed if a previous token import
// rollback failed.
func (c *ConfigPersistence) LoadAPITokensForTenantReload() ([]APITokenRecord, uint64, uint64, error) {
	if c == nil {
		return nil, 0, 0, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	importGen, _, rollbackFailed, _ := c.rootTokensImportStatus()
	if rollbackFailed {
		return nil, 0, 0, ErrRootTokensImportRollbackFailed
	}
	tokens, _, _, err := c.loadAPITokenSnapshotLocked(true)
	if err != nil {
		return nil, 0, 0, err
	}
	return tokens, importGen, c.APITokensDirRevision(), nil
}

func (c *ConfigPersistence) LoadAPITokensWithExistsAlreadyLocked() ([]APITokenRecord, bool, error) {
	if c == nil {
		return nil, false, nil
	}
	if c.HasRootTokensImportRollbackFailed() {
		return nil, false, ErrRootTokensImportRollbackFailed
	}
	tokens, _, _, err := c.loadAPITokenSnapshotLocked(false)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return tokens, true, nil
}

func (c *ConfigPersistence) SaveAPITokensReplaceInventory(tokens []APITokenRecord) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	gen, pending, rollbackFailed, _ := c.rootTokensImportStatus()
	if err := c.persistAPITokensLocked(tokens); err != nil {
		return err
	}
	if rollbackFailed {
		if _, isDefault := c.fs.(defaultFileSystem); isDefault {
			if err := syncFilePath(c.apiTokensFile); err != nil {
				return fmt.Errorf("sync replacement api tokens before clearing rollback fence: %w", err)
			}
			if err := syncDir(filepath.Dir(c.apiTokensFile)); err != nil {
				return fmt.Errorf("sync api tokens directory before clearing rollback fence: %w", err)
			}
		}
		if err := c.clearRootTokensImportRollbackFailed(); err != nil {
			return fmt.Errorf("clear root token rollback fence after replacement: %w", err)
		}
	} else if pending {
		c.ClearRootTokensImportPending(gen)
	}
	return nil
}

func (c *ConfigPersistence) persistAPITokensLocked(tokens []APITokenRecord) error {
	return c.persistAPITokensLockedWithGen(tokens, true)
}

func (c *ConfigPersistence) persistAPITokensLockedWithGen(tokens []APITokenRecord, advanceGen bool) error {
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
	if int64(len(data)) > maxAPITokensFileSizeBytes {
		return fmt.Errorf("%w: encoded api tokens payload is %d bytes (limit %d)", ErrFileTooLarge, len(data), maxAPITokensFileSizeBytes)
	}
	existing, readErr := readLimitedRegularFileFS(c.fs, c.apiTokensFile, maxAPITokensFileSizeBytes)
	if err := c.writeConfigFileDurableLocked(c.apiTokensFile, data, 0600); err != nil {
		var syncErr *DurablePublishSyncError
		if errors.As(err, &syncErr) {
			// Rename already published the new api_tokens.json on disk: advance
			// directory revision and root token generation so watchers and
			// multi-inventory revocations observe the published disk state.
			if c.tx == nil {
				c.advanceAPITokensDirRevision()
			}
			if advanceGen && !c.tenantScoped {
				AdvanceAPITokensGeneration()
			}
		}
		return fmt.Errorf("persist api tokens file %s: %w", c.apiTokensFile, err)
	}
	if c.tx == nil {
		c.advanceAPITokensDirRevision()
	}
	if advanceGen && !c.tenantScoped {
		AdvanceAPITokensGeneration()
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

	if int64(len(data)) > maxConfigSliceFileSizeBytes {
		return fmt.Errorf("%w: encoded alert config is %d bytes (limit %d)", ErrFileTooLarge, len(data), maxConfigSliceFileSizeBytes)
	}
	if err := c.writeConfigFileLocked(c.alertFile, data, 0600); err != nil {
		return fmt.Errorf("persist alert config: %w", err)
	}

	log.Info().Str("file", c.alertFile).Msg("Alert configuration saved")
	return nil
}

// backfillLegacyAlertFields fills in alert settings that raw, the JSON config was
// decoded from, was written without. It applies to a saved alerts.json and to
// the alerts section of a configuration backup: both come from older releases,
// and saving a decoded copy turns every missing field into an explicit zero.
func backfillLegacyAlertFields(raw []byte, config *alerts.AlertConfig) {
	// Back-fill legacy alert schedule defaults for configs saved
	// before these fields existed (pre-5.1.12). Because Go unmarshals a missing
	// field to its zero value, we probe the raw JSON to distinguish "field
	// absent" (apply default) from "explicitly set to 0/false" (preserve it).
	// These are the values such a config has been running with, not the current
	// factory ones: new installs start with a longer cooldown.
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
	if json.Unmarshal(raw, &presence) == nil {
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

		// One-time recovery for flapping detection and alert TTL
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

	// One-time migration: Set I/O metrics to Off (0) if they have old default
	// values. Every save writes the marker, so in a marked file these numbers are
	// the user's own choice and must survive a restart.
	if presence.AlertHygieneDefaultsMigrated == nil || !*presence.AlertHygieneDefaultsMigrated {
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
	}
}

// LoadAlertConfig loads alert configuration from file
func (c *ConfigPersistence) LoadAlertConfig() (*alerts.AlertConfig, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	data, err := readLimitedRegularFileFS(c.fs, c.alertFile, maxConfigSliceFileSizeBytes)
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
	data = alerts.MigrateLegacyHostKeys(data)

	var config alerts.AlertConfig
	if err := json.Unmarshal(data, &config); err != nil {
		return nil, err
	}

	// For empty config files ({}), enable alerts by default
	// This handles the case where the file exists but is empty
	if string(data) == "{}" {
		config.Enabled = true
	}

	backfillLegacyAlertFields(data, &config)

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

	// A saved file without an activation state predates activation, when alerts
	// were always delivered. The running manager starts in pending review and
	// would lend this config that state, silencing an existing install. When it
	// was activated is unknown, so the time stays empty.
	if config.ActivationState == "" && string(data) != "{}" {
		config.ActivationState = alerts.ActivationActive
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

	if int64(len(data)) > maxConfigStateFileSizeBytes {
		return fmt.Errorf("%w: encoded email config is %d bytes (limit %d)", ErrFileTooLarge, len(data), maxConfigStateFileSizeBytes)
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
	return c.loadEmailConfig(false)
}

// LoadEmailConfigReadOnly loads email configuration without rewriting legacy plaintext files.
func (c *ConfigPersistence) LoadEmailConfigReadOnly() (*notifications.EmailConfig, error) {
	return c.loadEmailConfig(true)
}

func (c *ConfigPersistence) loadEmailConfig(readOnly bool) (*notifications.EmailConfig, error) {
	if readOnly {
		c.mu.RLock()
		defer c.mu.RUnlock()
	} else {
		c.mu.Lock()
		defer c.mu.Unlock()
	}

	var config notifications.EmailConfig
	migratedPlaintext, _, err := loadEncryptedJSONLocked(c, c.emailFile, &config, "email config")
	if err != nil {
		if os.IsNotExist(err) {
			// Return empty config if encrypted file doesn't exist
			return &notifications.EmailConfig{
				Enabled:  false,
				SMTPPort: 587,
				// Port 587 upgrades with STARTTLS. TLS selects implicit TLS, which
				// belongs to port 465 and fails the handshake here.
				StartTLS: true,
				To:       []string{},
			}, nil
		}
		return nil, err
	}

	if migratedPlaintext && !readOnly {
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

	if int64(len(data)) > maxConfigStateFileSizeBytes {
		return fmt.Errorf("%w: encoded apprise config is %d bytes (limit %d)", ErrFileTooLarge, len(data), maxConfigStateFileSizeBytes)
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
	return c.loadAppriseConfig(false)
}

// LoadAppriseConfigReadOnly loads Apprise configuration without rewriting legacy plaintext files.
func (c *ConfigPersistence) LoadAppriseConfigReadOnly() (*notifications.AppriseConfig, error) {
	return c.loadAppriseConfig(true)
}

func (c *ConfigPersistence) loadAppriseConfig(readOnly bool) (*notifications.AppriseConfig, error) {
	if readOnly {
		c.mu.RLock()
		defer c.mu.RUnlock()
	} else {
		c.mu.Lock()
		defer c.mu.Unlock()
	}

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

	if migratedPlaintext && !readOnly {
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

	if int64(len(data)) > maxConfigSliceFileSizeBytes {
		return fmt.Errorf("%w: encoded webhooks config is %d bytes (limit %d)", ErrFileTooLarge, len(data), maxConfigSliceFileSizeBytes)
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
	return c.loadWebhooks(false)
}

// LoadWebhooksReadOnly loads webhook configurations without migrating or rewriting legacy files.
func (c *ConfigPersistence) LoadWebhooksReadOnly() ([]notifications.WebhookConfig, error) {
	return c.loadWebhooks(true)
}

func (c *ConfigPersistence) loadWebhooks(readOnly bool) ([]notifications.WebhookConfig, error) {
	if readOnly {
		c.mu.RLock()
		defer c.mu.RUnlock()
	} else {
		c.mu.Lock()
		defer c.mu.Unlock()
	}

	// First try to load from encrypted file
	data, err := readLimitedRegularFileFS(c.fs, c.webhookFile, maxConfigSliceFileSizeBytes)
	if err != nil {
		if os.IsNotExist(err) {
			// Check for legacy unencrypted file
			legacyFile := filepath.Join(c.configDir, "webhooks.json")
			legacyData, legacyErr := readLimitedRegularFileFS(c.fs, legacyFile, maxConfigSliceFileSizeBytes)
			if legacyErr == nil {
				// Legacy file exists, parse it
				var webhooks []notifications.WebhookConfig
				if err := json.Unmarshal(legacyData, &webhooks); err == nil {
					webhooks = normalizeWebhookConfigs(webhooks)
					if !readOnly {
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
				if !readOnly {
					log.Info().
						Str("file", c.webhookFile).
						Int("count", len(webhooks)).
						Msg("Loaded unencrypted webhooks - rewriting encrypted storage")
					if err := rewriteEncryptedSliceLocked(c, c.webhookFile, webhooks, "webhook migration rewrite"); err != nil {
						return nil, err
					}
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

	// AddedPages says, on an install that started simple, which extra pages somebody
	// has added to the navigation. A page that is not listed always shows, so an
	// install without this setting keeps every page.
	AddedPages map[string]bool `json:"addedPages,omitempty"`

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
	return c.saveNodesConfigLocked(pveInstances, pbsInstances, pmgInstances, allowEmpty)
}

// UpdateNodesConfig changes the saved connections in one step. A poll holds an
// older copy of the list than the file does while a settings edit is being
// applied, so it changes the saved list instead of writing its own copy over it.
// change runs under the persistence lock, must not take config.Mu or a
// monitor's lock, and returns false when there is nothing to save.
func (c *ConfigPersistence) UpdateNodesConfig(change func(*NodesConfig) bool) error {
	if mock.IsMockEnabled() {
		return nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	saved, migrated, err := c.loadNodesConfigLocked()
	if err != nil {
		return err
	}
	if !change(saved) && !migrated {
		return nil
	}
	return c.saveNodesConfigLocked(saved.PVEInstances, saved.PBSInstances, saved.PMGInstances, false)
}

func (c *ConfigPersistence) saveNodesConfigLocked(pveInstances []PVEInstance, pbsInstances []PBSInstance, pmgInstances []PMGInstance, allowEmpty bool) error {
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

	if int64(len(data)) > maxConfigSliceFileSizeBytes {
		return fmt.Errorf("%w: encoded nodes config is %d bytes (limit %d)", ErrFileTooLarge, len(data), maxConfigSliceFileSizeBytes)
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

// newestReadableNodesBackupLocked picks the copy to recover nodes from. A start
// with the wrong encryption key sets the current file aside as .corrupted-*;
// once the right key is back that copy is newer than .backup, which is always
// one save behind.
func (c *ConfigPersistence) newestReadableNodesBackupLocked() string {
	backup := c.nodesFile + ".backup"
	candidates, err := filepath.Glob(c.nodesFile + ".corrupted-*")
	if err != nil {
		return backup
	}
	best, bestTime := backup, time.Time{}
	for _, candidate := range append([]string{backup}, candidates...) {
		info, err := c.fs.Stat(candidate)
		// One save writes .backup and then nodes.enc, often within one tick of
		// the filesystem clock, so on a tie the file that was set aside wins.
		if err != nil || info.ModTime().Before(bestTime) {
			continue
		}
		data, err := c.fs.ReadFile(candidate)
		if err != nil {
			continue
		}
		if _, err := c.crypto.Decrypt(data); err == nil {
			best, bestTime = candidate, info.ModTime()
		}
	}
	return best
}

// LoadNodesConfig loads nodes configuration from file (decrypts if encrypted)
func (c *ConfigPersistence) LoadNodesConfig() (*NodesConfig, error) {
	c.mu.RLock()
	config, migrated, err := c.loadNodesConfigLocked()
	c.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	if migrated {
		log.Info().Msg("Migrations applied, saving updated configuration")
		// Another save may have landed since the read. This migrates the list
		// as it is now rather than saving the copy read above over it.
		if err := c.UpdateNodesConfig(func(*NodesConfig) bool { return false }); err != nil {
			log.Error().Err(err).Msg("Failed to save configuration after migration")
		}
	}
	return config, nil
}

// loadNodesConfigLocked reads the saved connections and reports whether they
// were migrated and still need saving. Caller must hold c.mu.
func (c *ConfigPersistence) loadNodesConfigLocked() (*NodesConfig, bool, error) {
	data, err := c.fs.ReadFile(c.nodesFile)
	if err != nil {
		if os.IsNotExist(err) {
			// Return empty config if encrypted file doesn't exist
			log.Info().Msg("No encrypted nodes configuration found, returning empty config")
			return &NodesConfig{
				PVEInstances: []PVEInstance{},
				PBSInstances: []PBSInstance{},
				PMGInstances: []PMGInstance{},
			}, false, nil
		}
		return nil, false, fmt.Errorf("read nodes config: %w", err)
	}

	plaintextMigrated := false
	// Set while an unreadable file is still in place. It may be the only good
	// copy of the connections, so nothing here may write over it.
	unreadableInPlace := false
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
				backupFile := c.newestReadableNodesBackupLocked()
				if backupData, backupErr := c.fs.ReadFile(backupFile); backupErr == nil {
					log.Info().Str("backup", backupFile).Msg("Attempting to restore nodes config from backup")
					if decryptedBackup, decryptErr := c.crypto.Decrypt(backupData); decryptErr == nil {
						log.Info().Msg("Successfully decrypted backup file")
						data = decryptedBackup

						// Move corrupted file out of the way with timestamp
						corruptedFile := fmt.Sprintf("%s.corrupted-%s", c.nodesFile, time.Now().Format("20060102-150405"))
						if renameErr := c.fs.Rename(c.nodesFile, corruptedFile); renameErr != nil {
							log.Warn().Err(renameErr).Str("backup", backupFile).
								Msg("Failed to rename corrupted file. Leaving it in place and running from the backup")
							unreadableInPlace = true
						} else {
							log.Warn().Str("corruptedFile", corruptedFile).Msg("Moved corrupted nodes config")
						}

						// Restore backup as current file
						if unreadableInPlace {
							// Keep it: the right encryption key may still open it.
						} else if writeErr := c.fs.WriteFile(c.nodesFile, backupData, 0600); writeErr != nil {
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
						// Create empty but valid config so system can start. Save it only
						// once the unreadable file is out of the way.
						emptyConfig := NodesConfig{PVEInstances: []PVEInstance{}, PBSInstances: []PBSInstance{}, PMGInstances: []PMGInstance{}}
						if renameErr := c.fs.Rename(c.nodesFile, corruptedFile); renameErr != nil {
							log.Warn().Err(renameErr).Msg("Failed to rename corrupted nodes config during recovery. Leaving it in place")
						} else {
							log.Warn().Str("corruptedFile", corruptedFile).Msg("Moved corrupted nodes config")
							c.persistEmptyRecoveryConfig(&emptyConfig)
						}

						return &emptyConfig, false, nil
					}
				} else {
					log.Error().Err(backupErr).Msg("No backup file available for recovery")

					// CRITICAL: Don't delete the corrupted file - leave it for manual recovery
					log.Error().
						Str("corruptedFile", c.nodesFile).
						Msg("CRITICAL: nodes.enc is corrupted and no backup exists. Encryption key may have been regenerated. Manual recovery required. Starting with empty config.")

					// Move corrupted file with timestamp for forensics
					corruptedFile := fmt.Sprintf("%s.corrupted-%s", c.nodesFile, time.Now().Format("20060102-150405"))
					// Create empty but valid config so system can start. Save it only
					// once the unreadable file is out of the way.
					emptyConfig := NodesConfig{PVEInstances: []PVEInstance{}, PBSInstances: []PBSInstance{}, PMGInstances: []PMGInstance{}}
					if renameErr := c.fs.Rename(c.nodesFile, corruptedFile); renameErr != nil {
						log.Warn().Err(renameErr).Msg("Failed to rename corrupted nodes config during recovery. Leaving it in place")
					} else {
						log.Warn().Str("corruptedFile", corruptedFile).Msg("Moved corrupted nodes config")
						c.persistEmptyRecoveryConfig(&emptyConfig)
					}

					return &emptyConfig, false, nil
				}
			}
		} else {
			data = decrypted
		}
	}

	var config NodesConfig
	if err := json.Unmarshal(data, &config); err != nil {
		return nil, false, fmt.Errorf("parse nodes config: %w", err)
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
		return nil, false, fmt.Errorf("parse nodes config field presence: %w", err)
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

	return &config, migrationApplied && !unreadableInPlace, nil
}

// InitializeSystemSettings creates first-run settings without replacing existing
// bytes, including unknown fields or malformed data that needs recovery. The
// shared lock makes the existence check atomic with ordinary settings saves.
func (c *ConfigPersistence) InitializeSystemSettings(settings SystemSettings) error {
	c.systemSettingsMu.Lock()
	defer c.systemSettingsMu.Unlock()

	if _, err := readLimitedRegularFileFS(c.fs, c.systemFile, maxConfigStateFileSizeBytes); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect existing system settings: %w", err)
	}
	return c.saveSystemSettingsLocked(settings, false)
}

// SaveSystemSettings saves system settings to file and explicitly clears any
// pending durable root consent import fence.
func (c *ConfigPersistence) SaveSystemSettings(settings SystemSettings) error {
	c.systemSettingsMu.Lock()
	defer c.systemSettingsMu.Unlock()
	return c.saveSystemSettingsLocked(settings, true)
}

// UpdateSystemSettings atomically loads, transforms, and persists system.json
// under a single persistence write lock so concurrent field-level updates
// cannot overwrite each other's saved preferences. Unrelated field updates
// (such as changing log level) preserve any active durable root consent import
// fence so a failed import can never silently re-enable telemetry.
func (c *ConfigPersistence) UpdateSystemSettings(fn func(*SystemSettings) error) (SystemSettings, error) {
	updated, _, err := c.UpdateSystemSettingsWithConsentGenerationOptions(fn, false)
	return updated, err
}

// UpdateSystemSettingsWithConsentGeneration atomically updates system.json and
// returns the TelemetryConsentGeneration observed while still holding the lock
// so a concurrent backup import cannot commit between save and generation capture.
// Preserves any durable consent import fence unless clearConsentFence is passed
// via UpdateSystemSettingsWithConsentGenerationOptions.
func (c *ConfigPersistence) UpdateSystemSettingsWithConsentGeneration(fn func(*SystemSettings) error) (SystemSettings, uint64, error) {
	return c.UpdateSystemSettingsWithConsentGenerationOptions(fn, false)
}

// UpdateSystemSettingsWithConsentGenerationOptions atomically updates system.json
// and clears the durable root consent import fence ONLY when clearConsentFence
// is true (i.e. the caller explicitly submitted a telemetryEnabled preference).
func (c *ConfigPersistence) UpdateSystemSettingsWithConsentGenerationOptions(fn func(*SystemSettings) error, clearConsentFence bool) (SystemSettings, uint64, error) {
	c.systemSettingsMu.Lock()
	defer c.systemSettingsMu.Unlock()

	existing, err := c.loadSystemSettingsLocked(false)
	if err != nil {
		return SystemSettings{}, 0, err
	}
	if existing == nil {
		existing = DefaultSystemSettings()
		if existing == nil {
			existing = &SystemSettings{}
		}
	}
	updated := *existing
	if err := fn(&updated); err != nil {
		return SystemSettings{}, 0, err
	}
	if err := c.saveSystemSettingsLocked(updated, clearConsentFence); err != nil {
		return SystemSettings{}, 0, err
	}
	return updated, TelemetryConsentGeneration(), nil
}

// ValidateStrictSystemSettingsJSONObject verifies raw is a single JSON object
// with no duplicate or case-fold-conflicting keys (including telemetryEnabled
// and polling-interval aliases) so map validation and struct decoding always
// observe the exact same values.
const maxSystemSettingsFileSizeBytes int64 = 1 << 20

// canonicalCaseFoldKey maps every rune to the smallest rune in its
// unicode.SimpleFold orbit so two keys match under strings.EqualFold if and
// only if their canonical forms are identical, enabling O(n) conflict checks.
func canonicalCaseFoldKey(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r < 128 {
			if r >= 'a' && r <= 'z' {
				r -= 'a' - 'A'
			}
			b.WriteRune(r)
			continue
		}
		minRune := r
		for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
			if next < minRune {
				minRune = next
			}
		}
		b.WriteRune(minRune)
	}
	return b.String()
}

func ValidateStrictSystemSettingsJSONObject(raw []byte) (map[string]json.RawMessage, error) {
	fields, err := decodeStrictJSONObject(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid system settings JSON object: %w", err)
	}
	seenFolded := make(map[string]string, len(fields))
	for key := range fields {
		folded := canonicalCaseFoldKey(key)
		if prev, exists := seenFolded[folded]; exists {
			if strings.EqualFold(key, "telemetryEnabled") {
				return nil, errors.New("invalid system settings JSON object: conflicting telemetryEnabled keys")
			}
			return nil, fmt.Errorf("invalid system settings JSON object: conflicting keys %q and %q", prev, key)
		}
		seenFolded[folded] = key
	}
	return fields, nil
}

func effectivePersistedTelemetryEnabled(val *bool) bool {
	if val == nil {
		return true
	}
	return *val
}

func systemSettingsTelemetryConsentChanged(prev *SystemSettings, prevErr error, next *bool) bool {
	if prevErr != nil {
		// Previously unreadable or corrupt system.json failed closed (false).
		// Replacing it with a valid file transitions consent only when the new
		// effective persisted preference is enabled.
		return effectivePersistedTelemetryEnabled(next)
	}
	var prevVal *bool
	if prev != nil {
		prevVal = prev.TelemetryEnabled
	}
	return effectivePersistedTelemetryEnabled(prevVal) != effectivePersistedTelemetryEnabled(next)
}

func (c *ConfigPersistence) saveSystemSettingsLocked(settings SystemSettings, clearConsentFence bool) error {
	var (
		trackConsentTransition = !c.tenantScoped && c.tx == nil
		prevSettings           *SystemSettings
		prevErr                error
		prevHadFence           bool
	)
	if trackConsentTransition {
		prevHadFence = c.HasDurableRootConsentImportFence()
		prevSettings, prevErr = c.loadSystemSettingsLocked(false)
		if prevHadFence && prevErr == nil {
			// While the durable consent import fence was active, effective
			// consent was fail-closed (false) regardless of system.json contents.
			prevErr = ErrRootImportActive
		}
	}

	data, err := json.Marshal(settings)
	if err != nil {
		return fmt.Errorf("marshal system settings: %w", err)
	}
	if int64(len(data)) > maxSystemSettingsFileSizeBytes {
		return fmt.Errorf("system settings size %d bytes exceeds max size %d bytes", len(data), maxSystemSettingsFileSizeBytes)
	}

	if err := c.EnsureConfigDir(); err != nil {
		return fmt.Errorf("prepare config directory for system settings: %w", err)
	}

	// High #5: When opting back into telemetry (disabled/fenced -> enabled),
	// durably advance any existing patrol investigation ledger replay floor
	// BEFORE publishing enabled system.json or clearing the consent fence so a
	// crash or write error can never leave enabled consent paired with an old
	// replay cutoff.
	willOptIn := trackConsentTransition &&
		!c.isTelemetryEnvForcedOff() &&
		effectivePersistedTelemetryEnabled(settings.TelemetryEnabled) &&
		(!prevHadFence || clearConsentFence) &&
		systemSettingsTelemetryConsentChanged(prevSettings, prevErr, settings.TelemetryEnabled)
	if willOptIn {
		if err := c.advancePatrolInvestigationReplayFloorBeforeOptIn(time.Now().UTC()); err != nil {
			return fmt.Errorf("advance patrol investigation replay floor before telemetry opt-in: %w", err)
		}
	}

	drainPublishedOptOut := func() {
		if !trackConsentTransition || effectivePersistedTelemetryEnabled(settings.TelemetryEnabled) {
			return
		}
		AdvanceTelemetryConsentGeneration()
		DrainRootActivityConsentBarrier(c.configDir)
		DrainTelemetryDiskWriteBarrier(c.configDir)
		DrainTelemetrySendBarrier(c.configDir)
		c.topologyMu.Lock()
		c.topologyMu.Unlock()
		c.ClearPendingPatrolInvestigationMeasurements()
	}

	if trackConsentTransition && (!effectivePersistedTelemetryEnabled(settings.TelemetryEnabled) || (clearConsentFence && prevHadFence)) {
		// Durable ordering (High #8): sync system.json and its parent directory
		// BEFORE removing the durable consent import fence.
		if err := writeConfigFileAtomicDurable(c.fs, c.systemFile, data, 0600); err != nil {
			if IsDurablePublishSyncError(err) {
				drainPublishedOptOut()
			}
			return fmt.Errorf("persist system settings: %w", err)
		}
	} else {
		if err := c.writeConfigFileLocked(c.systemFile, data, 0600); err != nil {
			if IsDurablePublishSyncError(err) {
				drainPublishedOptOut()
			}
			return fmt.Errorf("persist system settings: %w", err)
		}
	}
	fenceStillActive := prevHadFence
	if trackConsentTransition && !c.tenantScoped && clearConsentFence {
		if fenceErr := c.clearDurableRootConsentImportFence(); fenceErr != nil {
			// system.json is already published on disk: invalidate and drain any
			// admitted opt-out sends even when fence cleanup fails.
			drainPublishedOptOut()
			return fmt.Errorf("clear root consent import fence: %w", fenceErr)
		}
		fenceStillActive = false
	}
	// If the durable consent import fence remains active (e.g. an unrelated
	// log-level or theme save), effective consent stayed fail-closed (false)
	// before and after this write, so do not trigger an opt-in transition.
	if trackConsentTransition && !fenceStillActive && systemSettingsTelemetryConsentChanged(prevSettings, prevErr, settings.TelemetryEnabled) {
		AdvanceTelemetryConsentGeneration()
		if !effectivePersistedTelemetryEnabled(settings.TelemetryEnabled) {
			// Opt-out commit barrier (c.systemSettingsMu -> root.activityConsentMu ->
			// root.telemetryWriteMu -> c.topologyMu): wait for every admitted root OR
			// tenant activity writer, telemetry disk writer, and topology drainer to
			// finish or abort before returning.
			DrainRootActivityConsentBarrier(c.configDir)
			DrainTelemetryDiskWriteBarrier(c.configDir)
			DrainTelemetrySendBarrier(c.configDir)
			c.topologyMu.Lock()
			c.topologyMu.Unlock()
			c.ClearPendingPatrolInvestigationMeasurements()
		} else if !c.isTelemetryEnvForcedOff() {
			optInAt := time.Now().UTC()
			if err := c.EnsureInfrastructureMapTopologyTallyIfConsented(optInAt); err != nil {
				log.Warn().Err(err).Msg("Failed to initialize infrastructure map topology tally after telemetry opt-in")
			}
			if err := c.AdvancePatrolInvestigationReplayFloorIfConsented(optInAt); err != nil {
				log.Warn().Err(err).Msg("Failed to advance patrol investigation telemetry replay floor after telemetry opt-in")
			}
		}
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

// savedSSOConfig is sso.enc as it is on disk. LegacyOIDCImported records that v6
// saved the file, so it is newer than any oidc.enc beside it, whatever the file
// times say. v5 drops the mark when it writes the file again. It belongs to the
// file alone, not to the settings that are exported or compared.
type savedSSOConfig struct {
	*SSOConfig
	LegacyOIDCImported bool `json:"legacyOidcImported,omitempty"`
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

	data, err := json.Marshal(savedSSOConfig{SSOConfig: clone, LegacyOIDCImported: true})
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

	if int64(len(data)) > maxConfigStateFileSizeBytes {
		return fmt.Errorf("%w: encoded sso config is %d bytes (limit %d)", ErrFileTooLarge, len(data), maxConfigStateFileSizeBytes)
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
	return c.loadSSOConfigLocked(true, false)
}

// LoadSSOConfigReadOnly reads SSO (or legacy OIDC) settings strictly without
// creating sso.enc or rewriting plaintext files on disk.
func (c *ConfigPersistence) LoadSSOConfigReadOnly() (*SSOConfig, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.loadSSOConfigLocked(true, true)
}

// LoadPersistedSSOConfig reads only the saved multi-provider configuration.
// Recovery after a failed load must not treat a missing file as permission to
// migrate older OIDC authority over a temporarily unavailable configuration.
// Initial startup migration remains the responsibility of LoadSSOConfig.
func (c *ConfigPersistence) LoadPersistedSSOConfig() (*SSOConfig, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.loadSSOConfigLocked(false, false)
}

func (c *ConfigPersistence) loadSSOConfigLocked(allowLegacy, readOnly bool) (*SSOConfig, error) {
	// A present file must contain a settings object. Decoding JSON null into a
	// struct succeeds with a zero value, which would look like known-empty
	// authority and could even be rewritten by the plaintext migration below.
	var saved *savedSSOConfig
	migratedPlaintext, _, err := loadEncryptedJSONLocked(c, c.ssoFile, &saved, "sso config")
	if err != nil {
		if os.IsNotExist(err) {
			if allowLegacy {
				return c.loadLegacyOIDCConfigAsSSOLocked(readOnly)
			}
			return nil, nil
		}
		return nil, err
	}
	if saved == nil {
		return nil, errors.New("decode sso config: expected a settings object")
	}
	settings := saved.SSOConfig
	if settings == nil {
		settings = &SSOConfig{}
		saved.SSOConfig = settings
	}

	if migratedPlaintext && !readOnly {
		jsonData, err := json.Marshal(saved)
		if err != nil {
			return nil, fmt.Errorf("marshal sso config migration rewrite: %w", err)
		}
		if err := rewriteEncryptedJSONLocked(c, c.ssoFile, jsonData, "sso config migration rewrite"); err != nil {
			return nil, err
		}
	}

	if allowLegacy && !saved.LegacyOIDCImported {
		settings = c.applyNewerLegacyOIDCConfigLocked(settings, readOnly)
	}

	log.Info().Str("file", c.ssoFile).Int("providers", len(settings.Providers)).Msg("SSO configuration loaded")
	return settings, nil
}

// applyNewerLegacyOIDCConfigLocked refreshes the saved legacy provider from
// oidc.enc when that file was written after sso.enc. Pulse v5.1 copied oidc.enc
// into sso.enc at startup but kept signing users in from, and saving OIDC
// changes to, oidc.enc alone, so its sso.enc can be out of date. v6
// never writes oidc.enc, so anything saved in v6 is newer and stays as it is.
// Every v6 save marks the file, because copying a data directory can reorder
// the file times; they only decide for a file without the mark.
func (c *ConfigPersistence) applyNewerLegacyOIDCConfigLocked(settings *SSOConfig, readOnly bool) *SSOConfig {
	oidcInfo, err := c.fs.Stat(c.oidcFile)
	if err != nil {
		return settings
	}
	ssoInfo, err := c.fs.Stat(c.ssoFile)
	if err != nil {
		return settings
	}
	if !oidcInfo.ModTime().After(ssoInfo.ModTime()) {
		return c.applyLegacyOIDCEnvLimitsLocked(settings, readOnly)
	}

	var legacy *OIDCConfig
	if _, _, err := loadEncryptedJSONLocked(c, c.oidcFile, &legacy, "legacy oidc config"); err != nil || legacy == nil {
		log.Warn().Err(err).Str("file", c.oidcFile).Msg("Legacy OIDC config is newer than the SSO configuration but could not be read; keeping the saved SSO configuration")
		return settings
	}
	applyLegacyOIDCEnvOverrides(legacy)

	updated := settings.Clone()
	existing := updated.GetProvider(LegacyOIDCProviderID)
	provider, ok := LegacyOIDCProviderFromConfig(legacy, "", false)
	switch {
	case ok && existing != nil:
		// Presentation fields have no v5 equivalent; keep the saved ones.
		provider.Name = existing.Name
		provider.DisplayName = existing.DisplayName
		provider.IconURL = existing.IconURL
		provider.Priority = existing.Priority
		*existing = *provider
	case ok:
		updated.Providers = append(updated.Providers, *provider)
		if updated.DefaultProviderID == "" {
			updated.DefaultProviderID = provider.ID
		}
	case existing != nil && existing.Enabled && !legacy.Enabled:
		existing.Enabled = false
	default:
		return settings
	}

	c.saveLegacyOIDCImportLocked(updated, readOnly)
	log.Info().Str("from", c.oidcFile).Str("to", c.ssoFile).Msg("Refreshed the SSO configuration from newer legacy OIDC settings")
	return updated
}

// applyLegacyOIDCEnvLimitsLocked restores the OIDC_ALLOWED_* limits that v5
// enforced from the environment and did not write to the copy it made in
// sso.enc. They apply only while that copy is still what oidc.enc holds: a
// provider that was changed in v6 keeps what was chosen there.
func (c *ConfigPersistence) applyLegacyOIDCEnvLimitsLocked(settings *SSOConfig, readOnly bool) *SSOConfig {
	existing := settings.GetProvider(LegacyOIDCProviderID)
	if existing == nil || !existing.Enabled || existing.OIDC == nil {
		return settings
	}
	var legacy *OIDCConfig
	if _, _, err := loadEncryptedJSONLocked(c, c.oidcFile, &legacy, "legacy oidc config"); err != nil || legacy == nil {
		log.Warn().Err(err).Str("file", c.oidcFile).Msg("Legacy OIDC config could not be read; limits set only by OIDC_ALLOWED_* variables are not applied")
		return settings
	}
	copied, ok := LegacyOIDCProviderFromConfig(legacy, "", false)
	if !ok || copied.OIDC.IssuerURL != strings.TrimSpace(existing.OIDC.IssuerURL) ||
		copied.OIDC.ClientID != strings.TrimSpace(existing.OIDC.ClientID) ||
		!slices.Equal(copied.AllowedGroups, existing.AllowedGroups) ||
		!slices.Equal(copied.AllowedDomains, existing.AllowedDomains) ||
		!slices.Equal(copied.AllowedEmails, existing.AllowedEmails) {
		return settings
	}
	applyLegacyOIDCEnvOverrides(legacy)
	if slices.Equal(legacy.AllowedGroups, copied.AllowedGroups) &&
		slices.Equal(legacy.AllowedDomains, copied.AllowedDomains) &&
		slices.Equal(legacy.AllowedEmails, copied.AllowedEmails) {
		return settings
	}

	updated := settings.Clone()
	provider := updated.GetProvider(LegacyOIDCProviderID)
	provider.AllowedGroups = append([]string{}, legacy.AllowedGroups...)
	provider.AllowedDomains = append([]string{}, legacy.AllowedDomains...)
	provider.AllowedEmails = append([]string{}, legacy.AllowedEmails...)
	c.saveLegacyOIDCImportLocked(updated, readOnly)
	log.Info().Str("file", c.ssoFile).Msg("Applied the OIDC_ALLOWED_* limits from the environment to the migrated single sign-on provider")
	return updated
}

func (c *ConfigPersistence) saveLegacyOIDCImportLocked(settings *SSOConfig, readOnly bool) {
	if readOnly {
		return
	}
	jsonData, err := json.Marshal(savedSSOConfig{SSOConfig: settings, LegacyOIDCImported: true})
	if err == nil {
		err = rewriteEncryptedJSONLocked(c, c.ssoFile, jsonData, "legacy oidc settings to sso config")
	}
	if err != nil {
		log.Warn().Err(err).Str("file", c.ssoFile).Msg("Failed to save legacy OIDC settings to the SSO configuration; using them for this run")
	}
}

func (c *ConfigPersistence) loadLegacyOIDCConfigAsSSOLocked(readOnly bool) (*SSOConfig, error) {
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

	applyLegacyOIDCEnvOverrides(legacy)
	settings, ok := LegacyOIDCConfigToSSOConfig(legacy, "")
	if !ok {
		if legacy.Enabled {
			log.Warn().Str("file", c.oidcFile).Msg("Legacy OIDC config is enabled but incomplete; skipping SSO migration")
		}
		return nil, nil
	}

	if !readOnly {
		jsonData, err := json.Marshal(savedSSOConfig{SSOConfig: settings, LegacyOIDCImported: true})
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
	}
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

	if int64(len(data)) > maxConfigSliceFileSizeBytes {
		return fmt.Errorf("%w: encoded ai config is %d bytes (limit %d)", ErrFileTooLarge, len(data), maxConfigSliceFileSizeBytes)
	}
	if err := c.writeConfigFileLocked(c.aiFile, data, 0600); err != nil {
		return fmt.Errorf("persist ai config: %w", err)
	}

	log.Info().Str("file", c.aiFile).Bool("enabled", settings.Enabled).Msg("AI configuration saved")
	return nil
}

// LoadAIConfig retrieves the persisted AI settings. It returns default config when no configuration exists yet.
func (c *ConfigPersistence) LoadAIConfig() (*AIConfig, error) {
	return c.loadAIConfig(false)
}

// LoadAIConfigReadOnly reads persisted AI settings without performing any
// on-disk legacy migration rewrites. Used by telemetry preview and opted-out
// snapshots so preview writes zero bytes even when legacy fields are present.
func (c *ConfigPersistence) LoadAIConfigReadOnly() (*AIConfig, error) {
	return c.loadAIConfig(true)
}

func (c *ConfigPersistence) loadAIConfig(readOnly bool) (*AIConfig, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	data, err := readLimitedRegularFileFS(c.fs, c.aiFile, maxConfigSliceFileSizeBytes)
	if err != nil {
		if os.IsNotExist(err) {
			// Return default config if file doesn't exist
			settings := NewDefaultAIConfig()
			settings.DataDir = c.configDir
			return settings, nil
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
	settings.DataDir = c.configDir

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

	if !readOnly && (migratedPlaintext || migratedLegacyFields || migratedControlLevel || migratedPatrolTriggerFields || migratedQuickstartAliases) {
		jsonData, err := json.Marshal(*settings)
		if err != nil {
			return nil, fmt.Errorf("marshal ai config migration rewrite: %w", err)
		}
		if err := rewriteEncryptedJSONWithLimitLocked(c, c.aiFile, jsonData, "ai config migration rewrite", maxConfigSliceFileSizeBytes); err != nil {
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
	// What people have been told about the finding (ai.FindingNotice).
	NoticeSeverity string    `json:"notice_severity,omitempty"`
	NoticeOwed     string    `json:"notice_owed,omitempty"`
	NoticeAt       time.Time `json:"notice_at,omitzero"`

	Impact                     string                              `json:"impact,omitempty"`
	PreviousResolvedFixSummary string                              `json:"previous_resolved_fix_summary,omitempty"`
	CapacityForecast           *CapacityForecastRecord             `json:"capacity_forecast,omitempty"`
	ObjectiveContext           *aicontracts.PatrolObjectiveContext `json:"objective_context,omitempty"`
}

// CapacityForecastRecord stores ai.CapacityForecast.
type CapacityForecastRecord struct {
	Metric      string  `json:"metric,omitempty"`
	CurrentPct  float64 `json:"current_pct"`
	DailyChange float64 `json:"daily_change"`
	DaysToFull  int     `json:"days_to_full"`
}

// PatrolFindingAssessmentRecord stores ai.PatrolFindingAssessment.
type PatrolFindingAssessmentRecord struct {
	FindingID  string    `json:"finding_id"`
	Verdict    string    `json:"verdict"`
	Evidence   string    `json:"evidence"`
	Reason     string    `json:"reason"`
	AssessedAt time.Time `json:"assessed_at"`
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

	if err := saveJSONWithLimit(c, c.aiFindingsFile, data, true, maxConfigSliceFileSizeBytes); err != nil {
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
	c.systemSettingsMu.Lock()
	c.mu.Lock()
	c.topologyMu.Lock()
	c.fsMu.Lock()
	c.fs = fs
	c.fsMu.Unlock()
	c.topologyMu.Unlock()
	c.mu.Unlock()
	c.systemSettingsMu.Unlock()
}

func (c *ConfigPersistence) currentFS() FileSystem {
	c.fsMu.RLock()
	fs := c.fs
	c.fsMu.RUnlock()
	if fs == nil {
		return defaultFileSystem{}
	}
	return fs
}

// FileSystemForTest returns the currently configured FileSystem for wrapping in tests.
func (c *ConfigPersistence) FileSystemForTest() FileSystem {
	return c.currentFS()
}

// LoadAIFindings loads AI findings from disk
func (c *ConfigPersistence) LoadAIFindings() (*AIFindingsData, error) {
	return c.loadAIFindings(false)
}

// LoadAIFindingsReadOnly reads AI findings strictly without corrupt-file moves,
// schema migration writes, or plaintext encryption rewrites on disk.
func (c *ConfigPersistence) LoadAIFindingsReadOnly() (*AIFindingsData, error) {
	return c.loadAIFindings(true)
}

func (c *ConfigPersistence) loadAIFindings(readOnly bool) (*AIFindingsData, error) {
	// Read file under read lock
	c.mu.RLock()
	data, err := readLimitedRegularFileFS(c.fs, c.aiFindingsFile, maxConfigSliceFileSizeBytes)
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
		if !readOnly {
			c.mu.Lock()
			preserveErr := c.preserveCorruptConfigFileLocked(c.aiFindingsFile)
			c.mu.Unlock()
			if preserveErr != nil {
				return nil, fmt.Errorf("preserve unparseable AI findings file %s: %w", c.aiFindingsFile, preserveErr)
			}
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
	// Clear old findings since IDs are incompatible, and persist immediately
	// unless called in strictly read-only telemetry mode.
	if findingsData.Version < 2 && readOnly {
		findingsData.Findings = make(map[string]*AIFindingRecord)
	} else if findingsData.Version < 2 {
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
	} else if findingsData.Version < 3 && !readOnly {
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
	} else if findingsData.Version < aiFindingsDataVersion && !readOnly {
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
	} else if migratedPlaintext && !readOnly {
		c.mu.Lock()
		if jsonData, err := json.Marshal(findingsData); err == nil {
			if err := rewriteEncryptedJSONWithLimitLocked(c, c.aiFindingsFile, jsonData, "ai findings migration rewrite", maxConfigSliceFileSizeBytes); err != nil {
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
	// What Patrol concluded about each finding it reviewed
	FindingAssessments []PatrolFindingAssessmentRecord `json:"finding_assessments,omitempty"`
	ErrorCount         int                             `json:"error_count"`
	Status             string                          `json:"status"` // "healthy", "issues_found", "critical", "error"
	ErrorCode          string                          `json:"error_code,omitempty"`
	ErrorSummary       string                          `json:"error_summary,omitempty"`
	ErrorDetail        string                          `json:"error_detail,omitempty"`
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
	FindingAssessments        []PatrolFindingAssessmentRecord     `json:"finding_assessments,omitempty"`
	ErrorCount                int                                 `json:"error_count"`
	Status                    string                              `json:"status"`
	ErrorCode                 string                              `json:"error_code,omitempty"`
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
		FindingAssessments:        normalized.FindingAssessments,
		ErrorCount:                normalized.ErrorCount,
		Status:                    normalized.Status,
		ErrorCode:                 normalized.ErrorCode,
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
		FindingAssessments:        payload.FindingAssessments,
		ErrorCount:                payload.ErrorCount,
		Status:                    payload.Status,
		ErrorCode:                 payload.ErrorCode,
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
	SessionID                string    `json:"session_id,omitempty"`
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
	_, err := c.recordExternalAgentActivity(nil, record, false, 0)
	return err
}

// RecordExternalAgentActivityWithConsentGen records one external-agent activity
// marker gated on this persistence's root consent state.
func (c *ConfigPersistence) RecordExternalAgentActivityWithConsentGen(record ExternalAgentActivityRecord, expectedConsentGen uint64) (bool, error) {
	return c.recordExternalAgentActivity(c, record, true, expectedConsentGen)
}

// RecordExternalAgentActivityWithRootConsent records one external-agent activity
// marker into destination c (root OR tenant persistence) while holding root's
// shared activityConsentMu read barrier and re-confirming ROOT disk consent at
// expectedConsentGen, so root opt-out drains every tenant and root writer before
// returning. Returns (true, nil) only when a durable marker was persisted.
func (c *ConfigPersistence) RecordExternalAgentActivityWithRootConsent(root *ConfigPersistence, record ExternalAgentActivityRecord, expectedConsentGen uint64) (bool, error) {
	if root == nil {
		root = c
	}
	return c.recordExternalAgentActivity(root, record, true, expectedConsentGen)
}

func (c *ConfigPersistence) recordExternalAgentActivity(root *ConfigPersistence, record ExternalAgentActivityRecord, checkConsent bool, expectedConsentGen uint64) (bool, error) {
	if c == nil {
		return false, nil
	}
	now := time.Now().UTC()
	if record.Timestamp.IsZero() {
		record.Timestamp = now
	}
	record, ok := normalizeExternalAgentActivityRecord(record)
	if !ok {
		return false, nil
	}
	var (
		consentOwner *ConfigPersistence
		confirm      func() bool
	)
	if checkConsent {
		consentOwner = root
		if consentOwner == nil {
			consentOwner = c
		}
		confirm = func() bool {
			return consentOwner.confirmTopologyDiskConsentAtGenLocked(expectedConsentGen) == topologyConsentConfirmed
		}
	}
	return recordActivityHistoryWithConfirmLocked(c, consentOwner, c.externalAgentActivityFile,
		"external agent activity history", "Resetting unreadable external agent activity history",
		confirm,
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

func recordActivityHistoryWithConfirmLocked[H any](
	c *ConfigPersistence,
	consentOwner *ConfigPersistence,
	file string,
	label string,
	resetMsg string,
	confirm func() bool,
	newEmpty func() *H,
	appendAndPrune func(*H),
) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	// Strict lock order: c.systemSettingsMu -> ... -> c.mu -> root.activityConsentMu -> root.telemetryWriteMu -> c.topologyMu -> c.fsMu.
	if consentOwner != nil {
		releaseActivityBarrier := AcquireRootActivityConsentBarrier(consentOwner.configDir)
		defer releaseActivityBarrier()
	}

	if confirm != nil && !confirm() {
		return false, nil
	}
	if c.tenantScoped && c.crypto == nil {
		return false, fmt.Errorf("refusing unencrypted %s write without tenant encryption key", label)
	}

	if err := c.EnsureConfigDir(); err != nil {
		return false, fmt.Errorf("prepare config directory for %s: %w", label, err)
	}

	history := newEmpty()
	const maxActivityHistoryFileSizeBytes int64 = 8 * 1024 * 1024
	data, err := readLimitedRegularFileFS(c.fs, file, maxActivityHistoryFileSizeBytes)
	if err != nil {
		if !os.IsNotExist(err) {
			return false, fmt.Errorf("read %s: %w", label, err)
		}
	} else {
		if c.crypto != nil {
			if decrypted, decErr := c.crypto.Decrypt(data); decErr == nil {
				data = decrypted
			}
		}
		if unmarshalErr := json.Unmarshal(data, history); unmarshalErr != nil {
			if c.crypto == nil {
				// Never overwrite potentially encrypted history with plaintext from
				// a keyless or read-only handle.
				return false, fmt.Errorf("unreadable %s without encryption key: %w", label, unmarshalErr)
			}
			log.Debug().Err(unmarshalErr).Str("file", file).Msg(resetMsg)
			history = newEmpty()
		}
	}

	appendAndPrune(history)

	jsonData, err := json.Marshal(history)
	if err != nil {
		return false, fmt.Errorf("marshal %s: %w", label, err)
	}
	if c.crypto != nil {
		encrypted, encErr := c.crypto.Encrypt(jsonData)
		if encErr != nil {
			return false, fmt.Errorf("encrypt %s: %w", label, encErr)
		}
		jsonData = encrypted
	}
	if confirm != nil && !confirm() {
		return false, nil
	}
	if err := c.writeConfigFileLocked(file, jsonData, 0600); err != nil {
		return false, fmt.Errorf("persist %s: %w", label, err)
	}
	return true, nil
}

// HasCrypto reports whether this persistence handle has an active encryption key.
func (c *ConfigPersistence) HasCrypto() bool {
	return c != nil && c.crypto != nil
}

// RecordWorkflowPromptActivity appends one content-free workflow prompt
// activity marker and prunes old records while holding the persistence lock,
// avoiding load-append-save races between concurrent Assistant and MCP
// requests.
func (c *ConfigPersistence) RecordWorkflowPromptActivity(record WorkflowPromptActivityRecord) error {
	_, err := c.recordWorkflowPromptActivity(c, record, false, 0)
	return err
}

// RecordWorkflowPromptActivityWithRootConsent appends one content-free workflow
// prompt activity marker only while root telemetry consent remains confirmed at
// expectedConsentGen under the shared root activity consent barrier.
func (c *ConfigPersistence) RecordWorkflowPromptActivityWithRootConsent(root *ConfigPersistence, record WorkflowPromptActivityRecord, expectedConsentGen uint64) (bool, error) {
	if root == nil {
		root = c
	}
	return c.recordWorkflowPromptActivity(root, record, true, expectedConsentGen)
}

func (c *ConfigPersistence) recordWorkflowPromptActivity(root *ConfigPersistence, record WorkflowPromptActivityRecord, checkConsent bool, expectedConsentGen uint64) (bool, error) {
	if c == nil {
		return false, nil
	}
	now := time.Now().UTC()
	if record.Timestamp.IsZero() {
		record.Timestamp = now
	}
	record, ok := normalizeWorkflowPromptActivityRecord(record)
	if !ok {
		return false, nil
	}
	var (
		consentOwner *ConfigPersistence
		confirm      func() bool
	)
	if checkConsent {
		consentOwner = root
		if consentOwner == nil {
			consentOwner = c
		}
		confirm = func() bool {
			return consentOwner.confirmTopologyDiskConsentAtGenLocked(expectedConsentGen) == topologyConsentConfirmed
		}
	}
	return recordActivityHistoryWithConfirmLocked(c, consentOwner, c.workflowPromptActivityFile,
		"workflow prompt activity history", "Resetting unreadable workflow prompt activity history",
		confirm,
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
	return c.loadAIUsageHistory(false)
}

// LoadAIUsageHistoryReadOnly loads AI usage events without rewriting legacy plaintext files.
func (c *ConfigPersistence) LoadAIUsageHistoryReadOnly() (*AIUsageHistoryData, error) {
	return c.loadAIUsageHistory(true)
}

func (c *ConfigPersistence) loadAIUsageHistory(readOnly bool) (*AIUsageHistoryData, error) {
	var rewrite func(*AIUsageHistoryData) error
	if !readOnly {
		rewrite = func(data *AIUsageHistoryData) error {
			jsonData, err := json.Marshal(data)
			if err != nil {
				return fmt.Errorf("marshal ai usage history migration rewrite: %w", err)
			}
			return rewriteEncryptedJSONLocked(c, c.aiUsageHistoryFile, jsonData, "ai usage history migration rewrite")
		}
	}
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
		rewrite,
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
	return c.loadExternalAgentActivityHistory(false)
}

// LoadExternalAgentActivityHistoryReadOnly loads external-agent activity markers
// without rewriting legacy plaintext files.
func (c *ConfigPersistence) LoadExternalAgentActivityHistoryReadOnly() (*ExternalAgentActivityHistoryData, error) {
	return c.loadExternalAgentActivityHistory(true)
}

func (c *ConfigPersistence) loadExternalAgentActivityHistory(readOnly bool) (*ExternalAgentActivityHistoryData, error) {
	var rewrite func(*ExternalAgentActivityHistoryData) error
	if !readOnly {
		rewrite = func(data *ExternalAgentActivityHistoryData) error {
			jsonData, err := json.Marshal(data)
			if err != nil {
				return fmt.Errorf("marshal external agent activity history migration rewrite: %w", err)
			}
			return rewriteEncryptedJSONLocked(c, c.externalAgentActivityFile, jsonData, "external agent activity history migration rewrite")
		}
	}
	return loadHistoryData(
		c.fs,
		&c.mu,
		c.externalAgentActivityFile,
		c.crypto,
		newEmptyExternalAgentActivityHistoryData,
		func(data *ExternalAgentActivityHistoryData) {
			data.Events = normalizeExternalAgentActivityRecords(data.Events)
		},
		rewrite,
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
	return c.loadWorkflowPromptActivityHistory(false)
}

// LoadWorkflowPromptActivityHistoryReadOnly loads workflow prompt activity
// markers without rewriting legacy plaintext files.
func (c *ConfigPersistence) LoadWorkflowPromptActivityHistoryReadOnly() (*WorkflowPromptActivityHistoryData, error) {
	return c.loadWorkflowPromptActivityHistory(true)
}

func (c *ConfigPersistence) loadWorkflowPromptActivityHistory(readOnly bool) (*WorkflowPromptActivityHistoryData, error) {
	var rewrite func(*WorkflowPromptActivityHistoryData) error
	if !readOnly {
		rewrite = func(data *WorkflowPromptActivityHistoryData) error {
			jsonData, err := json.Marshal(data)
			if err != nil {
				return fmt.Errorf("marshal workflow prompt activity history migration rewrite: %w", err)
			}
			return rewriteEncryptedJSONLocked(c, c.workflowPromptActivityFile, jsonData, "workflow prompt activity history migration rewrite")
		}
	}
	return loadHistoryData(
		c.fs,
		&c.mu,
		c.workflowPromptActivityFile,
		c.crypto,
		newEmptyWorkflowPromptActivityHistoryData,
		func(data *WorkflowPromptActivityHistoryData) {
			data.Events = normalizeWorkflowPromptActivityRecords(data.Events)
		},
		rewrite,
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
	return c.loadPatrolRunHistoryWithMode(false, false)
}

// LoadPatrolRunHistoryReadOnly loads patrol run history without rewriting legacy plaintext files.
func (c *ConfigPersistence) LoadPatrolRunHistoryReadOnly() (*PatrolRunHistoryData, error) {
	return c.loadPatrolRunHistoryWithMode(false, true)
}

func (c *ConfigPersistence) loadPatrolRunHistory(strictDecode bool) (*PatrolRunHistoryData, error) {
	return c.loadPatrolRunHistoryWithMode(strictDecode, false)
}

func (c *ConfigPersistence) loadPatrolRunHistoryWithMode(strictDecode, readOnly bool) (*PatrolRunHistoryData, error) {
	var rewrite func(*PatrolRunHistoryData) error
	if !readOnly {
		rewrite = func(data *PatrolRunHistoryData) error {
			jsonData, err := json.Marshal(data)
			if err != nil {
				return fmt.Errorf("marshal patrol run history migration rewrite: %w", err)
			}
			return rewriteEncryptedJSONLocked(c, c.aiPatrolRunsFile, jsonData, "patrol run history migration rewrite")
		}
	}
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
		rewrite,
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
	c.systemSettingsMu.RLock()
	defer c.systemSettingsMu.RUnlock()
	return c.loadSystemSettingsLocked(true)
}

// LoadSystemSettingsQuiet loads system.json using the same strict validation as
// LoadSystemSettings without emitting an info log on every high-frequency
// consent or reload read.
func (c *ConfigPersistence) LoadSystemSettingsQuiet() (*SystemSettings, error) {
	c.systemSettingsMu.RLock()
	defer c.systemSettingsMu.RUnlock()
	return c.loadSystemSettingsLocked(false)
}

var (
	rootImportInProgress atomic.Int32
	rootImportRevision   atomic.Uint64
	apiTokensGen         atomic.Uint64

	dirTokensImportMu    sync.Mutex
	dirTokensImportState = make(map[string]*rootTokensImportDirState)

	authEnvFileLocksMu     sync.Mutex
	authEnvFileLocks       = make(map[string]*sync.Mutex)
	authEnvRevision        atomic.Uint64
	allowedOriginsRevision atomic.Uint64

	// ErrRootImportActive signals that a root backup import is actively
	// committing or rolling back system.json (a transient fence, not corruption).
	ErrRootImportActive = errors.New("root configuration import in progress")

	// ErrRootImportTokensPending is returned by root SaveAPITokens callers if a
	// committed root backup import replaced api_tokens.json on disk and live config
	// has not yet refreshed from disk.
	ErrRootImportTokensPending = errors.New("root backup import api tokens pending live reload")
)

// IsRootImportInProgress reports whether a root backup import is actively
// committing or rolling back.
func IsRootImportInProgress() bool {
	return rootImportInProgress.Load() > 0
}

// BeginRootImportConsentFence marks a root backup import publication/rollback
// in progress and advances a monotonic import revision at both entry and exit
// so consent readers fail closed both during the import AND if their read
// spanned a completed or rolled-back import.
func BeginRootImportConsentFence() func() {
	rootImportRevision.Add(1)
	rootImportInProgress.Add(1)
	var once sync.Once
	return func() {
		once.Do(func() {
			rootImportRevision.Add(1)
			rootImportInProgress.Add(-1)
		})
	}
}

type rootTokensImportDirState struct {
	gen            uint64
	inFlightGen    uint64
	pending        bool
	rollbackFailed bool
}

const rootTokensImportRollbackFailedMarker = "api_tokens.import_rollback_failed"

var (
	canonicalDirAliasesMu sync.RWMutex
	canonicalDirAliases   = make(map[string]string)
)

// normalizeDirStateKeyPure resolves non-empty paths (including ".") without
// performing any filesystem symlink syscalls so dispatch and auth locks never
// block on storage.
func normalizeDirStateKeyPure(dir string) string {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return ""
	}
	return filepath.Clean(trimmed)
}

// registerCanonicalDirKey resolves relative paths and symlinks ONCE at
// persistence/directory binding time (outside hot locks) and caches absolute
// and canonical spellings in memory so hot-path normalizeDirStateKey executes
// zero filesystem or getwd syscalls. Relative spellings are never inserted into
// the process-global alias map because working directory changes would stale them.
func registerCanonicalDirKey(dir string) string {
	rawClean := normalizeDirStateKeyPure(dir)
	if rawClean == "" {
		return ""
	}
	absClean := rawClean
	if !filepath.IsAbs(absClean) {
		if abs, err := filepath.Abs(absClean); err == nil {
			absClean = filepath.Clean(abs)
		}
	}
	canon := resolveCanonicalDirKeyOnce(absClean)
	canonicalDirAliasesMu.Lock()
	if filepath.IsAbs(absClean) {
		canonicalDirAliases[absClean] = canon
	}
	if filepath.IsAbs(canon) {
		canonicalDirAliases[canon] = canon
	}
	canonicalDirAliasesMu.Unlock()
	return canon
}

func resolveCanonicalDirKeyOnce(clean string) string {
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return filepath.Clean(resolved)
	}
	cur := clean
	var tail []string
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return clean
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := make([]string, 0, 1+len(tail))
			parts = append(parts, resolved)
			for i := len(tail) - 1; i >= 0; i-- {
				parts = append(parts, tail[i])
			}
			return filepath.Clean(filepath.Join(parts...))
		}
	}
}

// normalizeDirStateKey returns the canonical directory key using ONLY pure
// string normalization plus the in-memory alias table populated at binding
// time (ZERO filesystem I/O inside dispatch or authentication locks).
func normalizeDirStateKey(dir string) string {
	pure := normalizeDirStateKeyPure(dir)
	if pure == "" {
		return ""
	}
	canonicalDirAliasesMu.RLock()
	if canon, ok := canonicalDirAliases[pure]; ok {
		canonicalDirAliasesMu.RUnlock()
		return canon
	}
	canonicalDirAliasesMu.RUnlock()
	return pure
}

// resolveDirStateKeyForDiskOrBarrier uses zero-syscall normalizeDirStateKey for
// absolute paths (registered at binding time) and resolves relative paths
// (such as ".") via registerCanonicalDirKey only on disk/barrier paths outside
// hot authentication locks.
func resolveDirStateKeyForDiskOrBarrier(dir string) string {
	pure := normalizeDirStateKeyPure(dir)
	if pure == "" {
		return ""
	}
	if filepath.IsAbs(pure) {
		return normalizeDirStateKey(pure)
	}
	return registerCanonicalDirKey(pure)
}

func rootTokensRollbackFailedMarkerPath(dir string) string {
	clean := resolveDirStateKeyForDiskOrBarrier(dir)
	if clean == "" {
		return ""
	}
	return filepath.Join(clean, rootTokensImportRollbackFailedMarker)
}

const rootConsentImportFenceMarker = "system.json.import_in_progress"

func rootConsentImportFenceMarkerPath(dir string) string {
	clean := resolveDirStateKeyForDiskOrBarrier(dir)
	if clean == "" {
		return ""
	}
	return filepath.Join(clean, rootConsentImportFenceMarker)
}

func durableFenceMarkerActiveOnDisk(path string) bool {
	if path == "" {
		return false
	}
	data, err := readLimitedRegularFileFS(defaultFileSystem{}, path, 4096)
	if err != nil {
		return !os.IsNotExist(err)
	}
	return string(data) != durableFenceClearedMarkerContent
}

// hasDurableRootConsentImportFence fails closed on ANY non-ENOENT stat/read
// error so an indeterminate directory read never treats a failed/interrupted
// import as clean opt-in consent.
func hasDurableRootConsentImportFence(dir string) bool {
	return durableFenceMarkerActiveOnDisk(rootConsentImportFenceMarkerPath(dir))
}

// HasDurableRootConsentImportFence reports whether a durable root consent
// import fence is active in memory (including after a failed post-unlink dir
// fsync) or on disk (failing closed on stat errors). Serialized under
// st.fenceMu so a concurrent reload can never re-latch a cleared fence.
func (c *ConfigPersistence) HasDurableRootConsentImportFence() bool {
	if c == nil || c.tenantScoped || c.configDir == "" {
		return false
	}
	st := getRootConsentDirState(c.configDir)
	if st == nil {
		return hasDurableRootConsentImportFence(c.configDir)
	}
	if st.durableImportFenceActive.Load() {
		return true
	}
	st.fenceMu.Lock()
	defer st.fenceMu.Unlock()
	if st.durableImportFenceActive.Load() {
		return true
	}
	if hasDurableRootConsentImportFence(c.configDir) {
		st.durableImportFenceActive.Store(true)
		return true
	}
	return false
}

func (c *ConfigPersistence) beginDurableRootConsentImportFence() (bool, error) {
	if c == nil || c.tenantScoped || c.configDir == "" {
		return false, nil
	}
	st := getRootConsentDirState(c.configDir)
	if st != nil {
		st.fenceMu.Lock()
	}
	prevHadFence := false
	if st != nil && st.durableImportFenceActive.Load() {
		prevHadFence = true
	} else if hasDurableRootConsentImportFence(c.configDir) {
		prevHadFence = true
		if st != nil {
			st.durableImportFenceActive.Store(true)
		}
	}
	marker := rootConsentImportFenceMarkerPath(c.configDir)
	err := writeConfigFileAtomicDurable(defaultFileSystem{}, marker, []byte("import_in_progress\n"), 0o600)
	needDrain := false
	if err != nil {
		if IsDurablePublishSyncError(err) {
			if st != nil {
				st.durableImportFenceActive.Store(true)
			}
			needDrain = true
		}
	} else if st != nil {
		st.durableImportFenceActive.Store(true)
	}
	if st != nil {
		st.fenceMu.Unlock()
	}
	if needDrain {
		AdvanceTelemetryConsentGeneration()
		DrainTelemetrySendBarrier(c.configDir)
	}
	if err != nil {
		return prevHadFence, fmt.Errorf("persist root consent import fence: %w", err)
	}
	return prevHadFence, nil
}

func (c *ConfigPersistence) clearDurableRootConsentImportFence() error {
	if c == nil || c.tenantScoped || c.configDir == "" {
		return nil
	}
	marker := rootConsentImportFenceMarkerPath(c.configDir)
	if marker == "" {
		return nil
	}
	st := getRootConsentDirState(c.configDir)
	if st != nil {
		st.fenceMu.Lock()
		defer st.fenceMu.Unlock()
	}
	// Latch any recovered on-disk fence BEFORE unlinking/replacing the marker so
	// a post-unlink parent-directory sync failure cannot leave both predicates false.
	if hasDurableRootConsentImportFence(c.configDir) && st != nil {
		st.durableImportFenceActive.Store(true)
	}
	if err := removeFileDurable(marker); err != nil {
		return err
	}
	if st != nil {
		st.durableImportFenceActive.Store(false)
	}
	return nil
}

// IsDurableRootConsentImportFenceActive reports whether dataDir currently has
// an active durable root consent import fence (zero disk I/O).
func IsDurableRootConsentImportFenceActive(dataDir string) bool {
	st := getRootConsentDirState(dataDir)
	if st == nil {
		return false
	}
	return st.durableImportFenceActive.Load()
}

// hasDurableRootTokensRollbackFailedMarker fails closed on ANY non-ENOENT stat
// error so storage errors never falsely report a clean token directory.
func hasDurableRootTokensRollbackFailedMarker(dir string) bool {
	if dir != "" {
		if info, err := os.Stat(dir); err == nil && !info.IsDir() {
			return false
		}
	}
	return durableFenceMarkerActiveOnDisk(rootTokensRollbackFailedMarkerPath(dir))
}

// HasRootTokensImportRollbackFailed reports whether a failed or interrupted
// root import left on-disk api_tokens.json in an ambiguous state (checked
// against both in-memory state and the durable pre-commit marker file).
// An active in-flight import transaction owned by this process does NOT latch
// rollbackFailed.
func (c *ConfigPersistence) HasRootTokensImportRollbackFailed() bool {
	_, _, failed, _ := c.rootTokensImportStatus()
	return failed
}

// RootTokensImportState reports whether a root token import is currently in
// flight in this process or left a failed/interrupted rollback marker on disk.
func (c *ConfigPersistence) RootTokensImportState() (rollbackFailed bool, inFlight bool) {
	_, _, failed, active := c.rootTokensImportStatus()
	return failed, active
}

// beginRootTokensImportPublication persists and confirms the durable token
// import fence BEFORE commitImport touches any live file so a crash mid-commit
// or storage failure leaves startup fenced. All disk I/O runs OUTSIDE
// dirTokensImportMu so stalled storage never blocks HasPendingRootTokensImportForConfig
// on other tenants, and inFlightGen is set BEFORE writing the marker so the
// file watcher never misclassifies an active transaction's marker as rollbackFailed.
func (c *ConfigPersistence) beginRootTokensImportPublication() (uint64, bool, bool, error) {
	if c == nil || c.configDir == "" {
		return 0, false, false, nil
	}
	hadDurableMarker := hasDurableRootTokensRollbackFailedMarker(c.configDir)

	dirTokensImportMu.Lock()
	st := dirTokensImportState[c.canonicalDirKey()]
	if st == nil {
		st = &rootTokensImportDirState{}
		dirTokensImportState[c.canonicalDirKey()] = st
	}
	if hadDurableMarker && st.inFlightGen == 0 {
		st.rollbackFailed = true
		st.pending = true
	}
	prevPending := st.pending
	prevRollbackFailed := st.rollbackFailed
	st.gen++
	gen := st.gen
	st.inFlightGen = gen
	st.pending = true
	dirTokensImportMu.Unlock()

	if marker := rootTokensRollbackFailedMarkerPath(c.configDir); marker != "" {
		if err := writeConfigFileAtomicDurable(defaultFileSystem{}, marker, []byte("import_in_progress\n"), 0o600); err != nil {
			dirTokensImportMu.Lock()
			if cur := dirTokensImportState[c.canonicalDirKey()]; cur != nil && cur.gen == gen {
				cur.inFlightGen = 0
				cur.pending = prevPending
				cur.rollbackFailed = prevRollbackFailed
			}
			dirTokensImportMu.Unlock()
			return 0, prevPending, prevRollbackFailed, fmt.Errorf("persist pre-commit root token import fence: %w", err)
		}
	}
	return gen, prevPending, prevRollbackFailed, nil
}

// completeRootTokensImportPublication removes the durable pre-commit fence
// after commitImport cleanly committed and fsynced a replacement api_tokens.json.
// Removes the marker BEFORE clearing inFlightGen so no observer sees an orphaned
// marker during cleanup.
func (c *ConfigPersistence) completeRootTokensImportPublication(gen uint64) error {
	if c == nil || c.configDir == "" || gen == 0 {
		return nil
	}
	var removeErr error
	if marker := rootTokensRollbackFailedMarkerPath(c.configDir); marker != "" {
		removeErr = removeFileDurable(marker)
	}
	dirTokensImportMu.Lock()
	if st := dirTokensImportState[c.canonicalDirKey()]; st != nil && st.gen == gen {
		st.inFlightGen = 0
		if removeErr != nil {
			st.pending = true
			st.rollbackFailed = true
		} else {
			st.rollbackFailed = false
		}
	}
	dirTokensImportMu.Unlock()
	return removeErr
}

var (
	dirTokensRevMu sync.Mutex
	dirTokensRev   = make(map[string]uint64)

	testHookAfterRootTokensMarkerStat func(dir string)
)

// APITokensDirRevision returns a process-local monotonic revision for this
// persistence directory's committed API token inventory (advanced on every
// committed token save and every root or tenant import commit).
func (c *ConfigPersistence) APITokensDirRevision() uint64 {
	if c == nil || c.configDir == "" {
		return 0
	}
	dirTokensRevMu.Lock()
	rev := dirTokensRev[c.canonicalDirKey()]
	dirTokensRevMu.Unlock()
	return rev
}

func (c *ConfigPersistence) advanceAPITokensDirRevision() uint64 {
	if c == nil || c.configDir == "" {
		return 0
	}
	dirTokensRevMu.Lock()
	dirTokensRev[c.canonicalDirKey()]++
	rev := dirTokensRev[c.canonicalDirKey()]
	dirTokensRevMu.Unlock()
	return rev
}

func (c *ConfigPersistence) clearRootTokensImportRollbackFailed() error {
	if c == nil || c.configDir == "" {
		return nil
	}
	if marker := rootTokensRollbackFailedMarkerPath(c.configDir); marker != "" {
		if err := removeFileDurable(marker); err != nil {
			return err
		}
	}
	dirTokensImportMu.Lock()
	st := dirTokensImportState[c.canonicalDirKey()]
	if st == nil {
		st = &rootTokensImportDirState{gen: 1}
		dirTokensImportState[c.canonicalDirKey()] = st
	} else {
		st.gen++
		st.inFlightGen = 0
		st.pending = false
		st.rollbackFailed = false
	}
	dirTokensImportMu.Unlock()
	return nil
}

// rollbackRootTokensImportPublication restores prior pending state and removes
// the pre-commit marker ONLY when rollback cleanly restored and fsynced every
// target AND no prior rollback failure was already latched.
func (c *ConfigPersistence) rollbackRootTokensImportPublication(gen uint64, prevPending, prevRollbackFailed bool) {
	if c == nil || c.configDir == "" || gen == 0 {
		return
	}
	dirTokensImportMu.Lock()
	st := dirTokensImportState[c.canonicalDirKey()]
	if st == nil || st.gen != gen {
		dirTokensImportMu.Unlock()
		return
	}
	if prevRollbackFailed || st.rollbackFailed {
		st.inFlightGen = 0
		st.pending = true
		st.rollbackFailed = true
		dirTokensImportMu.Unlock()
		return
	}
	dirTokensImportMu.Unlock()

	var removeErr error
	if marker := rootTokensRollbackFailedMarkerPath(c.configDir); marker != "" {
		removeErr = removeFileDurable(marker)
	}
	dirTokensImportMu.Lock()
	if cur := dirTokensImportState[c.canonicalDirKey()]; cur != nil && cur.gen == gen {
		cur.inFlightGen = 0
		if removeErr != nil {
			cur.pending = true
			cur.rollbackFailed = true
		} else {
			cur.pending = prevPending
		}
	}
	dirTokensImportMu.Unlock()
}

func (c *ConfigPersistence) markRootTokensImportRollbackFailed(gen uint64) {
	if c == nil || c.configDir == "" || gen == 0 {
		return
	}
	if marker := rootTokensRollbackFailedMarkerPath(c.configDir); marker != "" {
		_ = writeConfigFileAtomicDurable(defaultFileSystem{}, marker, []byte("rollback_failed\n"), 0o600)
	}
	dirTokensImportMu.Lock()
	st := dirTokensImportState[c.canonicalDirKey()]
	if st == nil {
		st = &rootTokensImportDirState{gen: gen}
		dirTokensImportState[c.canonicalDirKey()] = st
	}
	if st.gen == gen {
		st.inFlightGen = 0
		st.pending = true
		st.rollbackFailed = true
	}
	dirTokensImportMu.Unlock()
}

func (c *ConfigPersistence) rootTokensImportStatus() (uint64, bool, bool, bool) {
	if c == nil || c.configDir == "" {
		return 0, false, false, false
	}
	// High #6: Validate in-memory import generation and inFlightGen on BOTH
	// sides of the filesystem marker observation and retry if import state
	// changed concurrently, so a watcher observing a pre-commit marker right
	// before clean commit/rollback clears it can NEVER latch rollbackFailed.
	for attempt := 0; attempt < 8; attempt++ {
		dirTokensImportMu.Lock()
		st := dirTokensImportState[c.canonicalDirKey()]
		var (
			genBefore      uint64
			inFlightBefore uint64
			failedBefore   bool
		)
		if st != nil {
			genBefore = st.gen
			inFlightBefore = st.inFlightGen
			failedBefore = st.rollbackFailed
		}
		dirTokensImportMu.Unlock()

		if inFlightBefore != 0 {
			return genBefore, true, failedBefore, true
		}

		durableMarker := hasDurableRootTokensRollbackFailedMarker(c.configDir)
		if hook := testHookAfterRootTokensMarkerStat; hook != nil {
			hook(c.configDir)
		}

		dirTokensImportMu.Lock()
		st = dirTokensImportState[c.canonicalDirKey()]
		var (
			genAfter      uint64
			inFlightAfter uint64
		)
		if st != nil {
			genAfter = st.gen
			inFlightAfter = st.inFlightGen
		}
		if inFlightAfter != 0 {
			gen, failed := st.gen, st.rollbackFailed
			dirTokensImportMu.Unlock()
			return gen, true, failed, true
		}
		if genAfter != genBefore {
			// An import started, committed, or rolled back while we called os.Stat;
			// discard the stale marker observation and retry.
			dirTokensImportMu.Unlock()
			continue
		}
		if durableMarker {
			if st == nil {
				st = &rootTokensImportDirState{gen: 1, pending: true, rollbackFailed: true}
				dirTokensImportState[c.canonicalDirKey()] = st
			} else {
				st.pending = true
				st.rollbackFailed = true
			}
			gen := st.gen
			dirTokensImportMu.Unlock()
			return gen, true, true, false
		}
		if st == nil || !st.pending {
			dirTokensImportMu.Unlock()
			return 0, false, false, false
		}
		gen, failed := st.gen, st.rollbackFailed
		dirTokensImportMu.Unlock()
		return gen, true, failed, false
	}

	dirTokensImportMu.Lock()
	defer dirTokensImportMu.Unlock()
	st := dirTokensImportState[c.canonicalDirKey()]
	if st == nil {
		return 0, false, false, false
	}
	if st.inFlightGen != 0 {
		return st.gen, true, st.rollbackFailed, true
	}
	return st.gen, st.pending, st.rollbackFailed, false
}

// RootTokensImportPending reports whether a committed root backup import for
// this persistence directory still needs publication to live Config.APITokens.
func (c *ConfigPersistence) RootTokensImportPending() (uint64, bool) {
	gen, pending, _, _ := c.rootTokensImportStatus()
	return gen, pending
}

// HasPendingRootTokensImport reports whether this persistence directory has an
// in-flight, pending-reload, or rollback-failed token import using only the
// immutable configDir (safe to call without holding config.Mu).
func (c *ConfigPersistence) HasPendingRootTokensImport() bool {
	if c == nil || c.configDir == "" {
		return false
	}
	key := c.LockKey()
	if key == "" {
		key = c.canonicalDirKey()
	}
	dirTokensImportMu.Lock()
	st := dirTokensImportState[key]
	pending := st != nil && (st.pending || st.rollbackFailed || st.inFlightGen != 0)
	dirTokensImportMu.Unlock()
	return pending
}

// LockAuthEnvFile serializes read-modify-write and live-config publication
// operations on a specific .env path across password/setup/reset writers,
// settings .env updates, imports, and the config watcher.
func LockAuthEnvFile(envPath string) func() {
	return LockAuthEnvFiles(envPath)
}

// LockAuthEnvFiles acquires per-path .env locks in deterministic sorted path
// order (deduplicated) so multi-path writers (ConfigPath + DataPath fallback)
// never deadlock.
func LockAuthEnvFiles(envPaths ...string) func() {
	unique := make(map[string]struct{}, len(envPaths))
	ordered := make([]string, 0, len(envPaths))
	for _, p := range envPaths {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			continue
		}
		parentCanon := registerCanonicalDirKey(filepath.Dir(trimmed))
		clean := filepath.Join(parentCanon, filepath.Base(trimmed))
		if _, seen := unique[clean]; seen {
			continue
		}
		unique[clean] = struct{}{}
		ordered = append(ordered, clean)
	}
	sort.Strings(ordered)
	locks := make([]*sync.Mutex, 0, len(ordered))
	authEnvFileLocksMu.Lock()
	for _, clean := range ordered {
		mu := authEnvFileLocks[clean]
		if mu == nil {
			mu = &sync.Mutex{}
			authEnvFileLocks[clean] = mu
		}
		locks = append(locks, mu)
	}
	authEnvFileLocksMu.Unlock()
	for _, mu := range locks {
		mu.Lock()
	}
	return func() {
		for i := len(locks) - 1; i >= 0; i-- {
			locks[i].Unlock()
		}
	}
}

// HasPendingRootTokensImportForConfig reports whether a committed root backup
// import replaced api_tokens.json for cfg's config/data directory and live
// tokens have not yet been refreshed from disk (used to fail closed root token
// authentication during partial live-apply failures).
// HasPendingRootTokensImportForConfig checks ONLY in-memory dirTokensImportState
// (zero disk I/O / os.Stat on the auth and topology hot paths). Startup Load()
// and publication/reload paths check the durable marker on disk.
func HasPendingRootTokensImportForConfig(cfg *Config) bool {
	if cfg == nil {
		return false
	}
	dirTokensImportMu.Lock()
	defer dirTokensImportMu.Unlock()
	if len(dirTokensImportState) == 0 {
		return false
	}
	for _, boundKey := range []string{cfg.canonicalConfigDirKey, cfg.canonicalDataDirKey} {
		if boundKey == "" {
			continue
		}
		if st := dirTokensImportState[boundKey]; st != nil && (st.pending || st.rollbackFailed || st.inFlightGen != 0) {
			return true
		}
	}
	for _, rawDir := range []string{cfg.ConfigPath, cfg.DataPath} {
		if strings.TrimSpace(rawDir) == "" {
			continue
		}
		resolved := normalizeDirStateKey(ResolveRuntimeDataDir(rawDir))
		if st := dirTokensImportState[resolved]; st != nil && (st.pending || st.rollbackFailed || st.inFlightGen != 0) {
			return true
		}
		clean := normalizeDirStateKey(rawDir)
		if clean != resolved {
			if st := dirTokensImportState[clean]; st != nil && (st.pending || st.rollbackFailed || st.inFlightGen != 0) {
				return true
			}
		}
	}
	return false
}

// IsTenantScoped reports whether this persistence store belongs to a non-default tenant.
func (c *ConfigPersistence) IsTenantScoped() bool {
	return c != nil && c.tenantScoped
}

// ClearRootTokensImportPending clears the pending root-import token sync flag
// for this directory if no newer root backup import has committed since gen.
func (c *ConfigPersistence) ClearRootTokensImportPending(gen uint64) {
	if c == nil || c.configDir == "" || gen == 0 {
		return
	}
	if hasDurableRootTokensRollbackFailedMarker(c.configDir) {
		return
	}
	dirTokensImportMu.Lock()
	defer dirTokensImportMu.Unlock()
	st := dirTokensImportState[c.canonicalDirKey()]
	if st != nil && st.gen == gen && !st.rollbackFailed && st.inFlightGen == 0 {
		st.pending = false
	}
}

// rootConsentDirState holds process-wide consent barriers and environment
// overrides shared across EVERY ConfigPersistence handle (router, import
// handler, multi-tenant default org, telemetry runner) pointing at the same
// cleaned root directory.
type topologyDirHighWaterState struct {
	mu                     sync.Mutex
	highWaterDay           string
	knownPrunedBefore      string
	observedDays           map[string]uint8
	tallyMissing           bool
	missingClearedInMemory bool
}

type rootConsentDirState struct {
	fenceMu                  sync.Mutex
	activityConsentMu        sync.RWMutex
	telemetryWriteMu         sync.RWMutex
	telemetrySendMu          sync.RWMutex
	envForcedEnabled         atomic.Bool
	envForcedDisabled        atomic.Bool
	durableImportFenceActive atomic.Bool
	topologyHW               topologyDirHighWaterState
}

// ResetTopologyRuntimeStateForDir clears process-wide in-memory topology
// high-water and missing-file state for dir (for tests simulating a cold
// process restart in the same Go process).
func ResetTopologyRuntimeStateForDir(dir string) {
	st := getRootConsentDirState(dir)
	if st == nil {
		return
	}
	st.topologyHW.mu.Lock()
	st.topologyHW.highWaterDay = ""
	st.topologyHW.knownPrunedBefore = ""
	st.topologyHW.observedDays = nil
	st.topologyHW.tallyMissing = false
	st.topologyHW.missingClearedInMemory = false
	st.topologyHW.mu.Unlock()
}

var (
	rootConsentStateMu  sync.Mutex
	rootConsentStateMap = make(map[string]*rootConsentDirState)
)

func getRootConsentDirState(dir string) *rootConsentDirState {
	clean := resolveDirStateKeyForDiskOrBarrier(dir)
	if clean == "" {
		return nil
	}
	rootConsentStateMu.Lock()
	defer rootConsentStateMu.Unlock()
	st := rootConsentStateMap[clean]
	if st == nil {
		st = &rootConsentDirState{}
		rootConsentStateMap[clean] = st
	}
	return st
}

// AcquireRootActivityConsentBarrier enters the shared root directory read
// barrier for external-agent activity writes so any opt-out (via settings or
// backup import) drains both root and tenant writers before returning.
func AcquireRootActivityConsentBarrier(rootDir string) func() {
	st := getRootConsentDirState(rootDir)
	if st == nil {
		return func() {}
	}
	st.activityConsentMu.RLock()
	return st.activityConsentMu.RUnlock
}

// DrainRootActivityConsentBarrier waits for every admitted root or tenant
// activity writer targeting rootDir to finish or abort before opt-out returns.
func DrainRootActivityConsentBarrier(rootDir string) {
	st := getRootConsentDirState(rootDir)
	if st == nil {
		return
	}
	st.activityConsentMu.Lock()
	st.activityConsentMu.Unlock()
}

// AcquireTelemetryDiskWriteBarrier enters the shared per-directory read barrier
// for background telemetry disk writes (.install_id, lifecycle, service_health)
// so opt-out drains every already-admitted writer before returning.
func AcquireTelemetryDiskWriteBarrier(dataDir string) func() {
	st := getRootConsentDirState(dataDir)
	if st == nil {
		return func() {}
	}
	st.telemetryWriteMu.RLock()
	return st.telemetryWriteMu.RUnlock
}

// DrainTelemetryDiskWriteBarrier waits for every already-admitted telemetry
// disk writer (.install_id, lifecycle, service_health) in dataDir to finish or
// abort before opt-out returns.
func DrainTelemetryDiskWriteBarrier(dataDir string) {
	st := getRootConsentDirState(dataDir)
	if st == nil {
		return
	}
	st.telemetryWriteMu.Lock()
	st.telemetryWriteMu.Unlock()
}

// AcquireTelemetrySendBarrier enters the shared per-directory read barrier
// for outbound telemetry HTTP dispatches so root opt-out drains every
// already-admitted send before returning and prevents paused senders from
// starting requests after opt-out commits.
func AcquireTelemetrySendBarrier(dataDir string) func() {
	st := getRootConsentDirState(dataDir)
	if st == nil {
		return func() {}
	}
	st.telemetrySendMu.RLock()
	return st.telemetrySendMu.RUnlock
}

// DrainTelemetrySendBarrier waits for every already-admitted outbound
// telemetry HTTP dispatch in dataDir to finish or abort before opt-out returns.
func DrainTelemetrySendBarrier(dataDir string) {
	st := getRootConsentDirState(dataDir)
	if st == nil {
		return
	}
	st.telemetrySendMu.Lock()
	st.telemetrySendMu.Unlock()
}

// SetTopologyEnvOverrideForDir publishes reloaded PULSE_TELEMETRY environment
// override flags for dataDir so lock-free consent checks match reloaded config.
func SetTopologyEnvOverrideForDir(dataDir string, forcedOn, forcedOff bool) {
	st := getRootConsentDirState(dataDir)
	if st == nil {
		return
	}
	st.envForcedEnabled.Store(forcedOn)
	st.envForcedDisabled.Store(forcedOff)
}

// IsTelemetryEnvForcedDisabled reports whether PULSE_TELEMETRY=false is
// currently published for dataDir using only atomic state (zero disk I/O).
func IsTelemetryEnvForcedDisabled(dataDir string) bool {
	st := getRootConsentDirState(dataDir)
	if st == nil {
		return false
	}
	return st.envForcedDisabled.Load()
}

// ConfirmTelemetryDiskConsentAtGen confirms effective telemetry consent for
// dataDir at expectedConsentGen using only atomic state and a direct read-only
// os.ReadFile of system.json (NEVER acquiring systemSettingsMu or config.Mu,
// and NEVER initializing crypto/.encryption.key on disk).
// ConfirmTelemetryDiskConsentAtGen confirms effective telemetry consent for
// dataDir at expectedConsentGen using LoadSystemSettingsForConsentFromDir
// (strict JSON validation rejecting top-level null and duplicate keys plus
// root-import revision detection, without acquiring systemSettingsMu/config.Mu
// or creating .encryption.key).
func ConfirmTelemetryDiskConsentAtGen(dataDir string, expectedConsentGen uint64) bool {
	if TelemetryConsentGeneration() != expectedConsentGen || rootImportInProgress.Load() > 0 {
		return false
	}
	clean := resolveDirStateKeyForDiskOrBarrier(dataDir)
	if clean == "" {
		return true
	}
	if st := getRootConsentDirState(clean); st != nil {
		if st.envForcedDisabled.Load() {
			return false
		}
		if st.envForcedEnabled.Load() {
			return true
		}
	}
	settings, err := LoadSystemSettingsForConsentFromDir(clean)
	if err != nil {
		return false
	}
	if settings != nil && settings.TelemetryEnabled != nil && !*settings.TelemetryEnabled {
		return false
	}
	return TelemetryConsentGeneration() == expectedConsentGen && rootImportInProgress.Load() == 0
}

// APITokensGeneration returns the monotonic generation of committed API token
// mutations (creates, revocations, imports, monitor reloads, and watcher reloads).
func APITokensGeneration() uint64 {
	return apiTokensGen.Load()
}

// AdvanceAPITokensGeneration records an API token inventory mutation or
// publication so concurrent reload/watcher paths detect superseded snapshots.
func AdvanceAPITokensGeneration() uint64 {
	return apiTokensGen.Add(1)
}

// AuthEnvRevision returns the monotonic revision of live auth credential
// updates from the watched .env file.
func AuthEnvRevision() uint64 {
	return authEnvRevision.Load()
}

// AdvanceAuthEnvRevision records a live auth credential update.
func AdvanceAuthEnvRevision() uint64 {
	return authEnvRevision.Add(1)
}

// AllowedOriginsRevision returns the monotonic revision of live AllowedOrigins
// updates from system settings.
func AllowedOriginsRevision() uint64 {
	return allowedOriginsRevision.Load()
}

// AdvanceAllowedOriginsRevision records a live AllowedOrigins update.
func AdvanceAllowedOriginsRevision() uint64 {
	return allowedOriginsRevision.Add(1)
}

// LoadSystemSettingsForConsent reads and strictly validates system.json
// without holding c.mu so a stalled consent lookup can never block c.mu
// (such as LoadAPITokens during monitor reload / checkAuth across tenants).
// Safe because system.json is written via atomic temp-file rename.
func (c *ConfigPersistence) LoadSystemSettingsForConsent() (*SystemSettings, error) {
	if c == nil {
		return nil, nil
	}
	var revBefore uint64
	if !c.tenantScoped {
		revBefore = rootImportRevision.Load()
		if rootImportInProgress.Load() > 0 {
			return nil, ErrRootImportActive
		}
		// High #2: Fail closed when a failed or interrupted root import left
		// the durable consent fence on disk until an operator commits new settings.
		if c.systemFile != "" && (IsDurableRootConsentImportFenceActive(filepath.Dir(c.systemFile)) || hasDurableRootConsentImportFence(filepath.Dir(c.systemFile))) {
			return nil, ErrRootImportActive
		}
	}
	settings, err := c.loadSystemSettingsFromFS(c.currentFS(), false)
	if !c.tenantScoped && (rootImportInProgress.Load() > 0 || rootImportRevision.Load() != revBefore) {
		return nil, ErrRootImportActive
	}
	return settings, err
}

// LoadSystemSettingsForConsentFromDir reads and strictly validates system.json
// directly from dataDir without constructing a full ConfigPersistence (avoiding
// eager encryption-key initialization on the serving startup path).
func LoadSystemSettingsForConsentFromDir(dataDir string) (*SystemSettings, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, nil
	}
	lightweight := &ConfigPersistence{
		systemFile: filepath.Join(dataDir, "system.json"),
		fs:         defaultFileSystem{},
	}
	return lightweight.LoadSystemSettingsForConsent()
}

func (c *ConfigPersistence) loadSystemSettingsLocked(logLoad bool) (*SystemSettings, error) {
	return c.loadSystemSettingsFromFS(c.fs, logLoad)
}

func (c *ConfigPersistence) loadSystemSettingsFromFS(fs FileSystem, logLoad bool) (*SystemSettings, error) {
	data, err := readLimitedRegularFileFS(fs, c.systemFile, maxSystemSettingsFileSizeBytes)
	if err != nil {
		if os.IsNotExist(err) {
			// Return nil if file doesn't exist - let env vars take precedence
			return nil, nil
		}
		return nil, err
	}

	// Require a single JSON object and reject duplicate or conflicting
	// case-fold telemetryEnabled keys so top-level null, non-objects, or
	// ambiguous aliases fail closed rather than defaulting or flipping consent.
	if _, err := ValidateStrictSystemSettingsJSONObject(data); err != nil {
		return nil, err
	}

	settings := DefaultSystemSettings()
	if settings == nil {
		settings = &SystemSettings{}
	}
	if err := json.Unmarshal(data, settings); err != nil {
		return nil, err
	}

	if logLoad {
		log.Info().Str("file", c.systemFile).Msg("System settings loaded")
	}
	return settings, nil
}

// updateEnvFile updates the .env file with new system settings
func (c *ConfigPersistence) updateEnvFile(envFile string, settings SystemSettings) error {
	if c.tx == nil {
		unlockEnv := LockAuthEnvFile(envFile)
		defer unlockEnv()
	}

	// Read the existing .env file using bounded non-blocking regular-file read
	// so a FIFO or oversized file cannot block settings saves or password rotation.
	existingContent, err := readLimitedRegularFileFS(c.fs, envFile, maxWatcherEnvFileSizeBytes)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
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
	if int64(len(content)) > maxWatcherEnvFileSizeBytes {
		return fmt.Errorf("%w: updated env file %s is %d bytes (limit %d)", ErrFileTooLarge, envFile, len(content), maxWatcherEnvFileSizeBytes)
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

// LoadAgentProfilesReadOnly loads agent profiles without rewriting legacy plaintext files.
func (c *ConfigPersistence) LoadAgentProfilesReadOnly() ([]models.AgentProfile, error) {
	return loadSliceReadOnly[models.AgentProfile](c, c.agentProfilesFile, true)
}

// SaveAgentProfiles saves agent profiles to file
func (c *ConfigPersistence) SaveAgentProfiles(profiles []models.AgentProfile) error {
	return saveJSONWithLimit(c, c.agentProfilesFile, profiles, true, maxConfigSliceFileSizeBytes)
}

// LoadAgentProfileAssignments loads agent profile assignments from file
func (c *ConfigPersistence) LoadAgentProfileAssignments() ([]models.AgentProfileAssignment, error) {
	return loadSlice[models.AgentProfileAssignment](c, c.agentAssignmentsFile, true)
}

// SaveAgentProfileAssignments saves agent profile assignments to file
func (c *ConfigPersistence) SaveAgentProfileAssignments(assignments []models.AgentProfileAssignment) error {
	return saveJSONWithLimit(c, c.agentAssignmentsFile, assignments, true, maxConfigSliceFileSizeBytes)
}

// LoadAgentProfileVersions loads profile version history from file
func (c *ConfigPersistence) LoadAgentProfileVersions() ([]models.AgentProfileVersion, error) {
	return loadSlice[models.AgentProfileVersion](c, filepath.Join(c.configDir, "profile-versions.json"), true)
}

// SaveAgentProfileVersions saves profile version history to file
func (c *ConfigPersistence) SaveAgentProfileVersions(versions []models.AgentProfileVersion) error {
	return saveJSONWithLimit(c, filepath.Join(c.configDir, "profile-versions.json"), versions, true, maxConfigSliceFileSizeBytes)
}

// LoadProfileDeploymentStatus loads deployment status from file
func (c *ConfigPersistence) LoadProfileDeploymentStatus() ([]models.ProfileDeploymentStatus, error) {
	return loadSlice[models.ProfileDeploymentStatus](c, filepath.Join(c.configDir, "profile-deployments.json"), true)
}

// SaveProfileDeploymentStatus saves deployment status to file
func (c *ConfigPersistence) SaveProfileDeploymentStatus(status []models.ProfileDeploymentStatus) error {
	return saveJSONWithLimit(c, filepath.Join(c.configDir, "profile-deployments.json"), status, true, maxConfigSliceFileSizeBytes)
}

// LoadProfileChangeLogs loads change logs from file
func (c *ConfigPersistence) LoadProfileChangeLogs() ([]models.ProfileChangeLog, error) {
	return loadSlice[models.ProfileChangeLog](c, filepath.Join(c.configDir, "profile-changelog.json"), true)
}

// SaveProfileChangeLogs saves change logs to file
func (c *ConfigPersistence) SaveProfileChangeLogs(logs []models.ProfileChangeLog) error {
	return saveJSONWithLimit(c, filepath.Join(c.configDir, "profile-changelog.json"), logs, true, maxConfigSliceFileSizeBytes)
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

	if int64(len(jsonData)) > maxConfigSliceFileSizeBytes {
		return fmt.Errorf("%w: encoded ai chat sessions is %d bytes (limit %d)", ErrFileTooLarge, len(jsonData), maxConfigSliceFileSizeBytes)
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
