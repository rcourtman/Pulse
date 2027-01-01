package config

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/rs/zerolog/log"
	"golang.org/x/crypto/pbkdf2"
)

const (
	currentExportPBKDF2Iterations = 600000
	legacyExportPBKDF2Iterations  = 100000
	minTestExportPBKDF2Iterations = 1000
)

// ExportData contains all configuration data for export
type ExportData struct {
	Version       string                            `json:"version"`
	ExportedAt    time.Time                         `json:"exportedAt"`
	Nodes         NodesConfig                       `json:"nodes"`
	Alerts        alerts.AlertConfig                `json:"alerts"`
	AlertIntent   *alerts.AlertIntentPolicyDocument `json:"alertIntentPolicies,omitempty"`
	Email         notifications.EmailConfig         `json:"email"`
	Webhooks      []notifications.WebhookConfig     `json:"webhooks"`
	Apprise       notifications.AppriseConfig       `json:"apprise"`
	DeadMan       notifications.DeadManConfig       `json:"deadMan"`
	System        SystemSettings                    `json:"system"`
	GuestMetadata map[string]*GuestMetadata         `json:"guestMetadata,omitempty"`
	SSO           *SSOConfig                        `json:"sso,omitempty"`
	APITokens     []APITokenRecord                  `json:"apiTokens,omitempty"`
}

// ExportConfig exports all configuration with passphrase-based encryption
func (c *ConfigPersistence) ExportConfig(passphrase string) (string, error) {
	if passphrase == "" {
		return "", fmt.Errorf("passphrase is required for export")
	}

	// Each Load function handles its own locking. Do NOT hold an outer lock
	// here: LoadNodesConfig may need to acquire a write lock to persist
	// migrations, which would deadlock against an outer read lock.
	nodes, err := c.LoadNodesConfig()
	if err != nil {
		return "", fmt.Errorf("failed to load nodes config: %w", err)
	}

	alertConfig, err := c.LoadAlertConfig()
	if err != nil {
		return "", fmt.Errorf("failed to load alert config: %w", err)
	}
	alertIntent, err := c.LoadAlertIntentPolicies()
	if err != nil {
		return "", fmt.Errorf("failed to load alert intent policies: %w", err)
	}

	emailConfig, err := c.LoadEmailConfig()
	if err != nil {
		return "", fmt.Errorf("failed to load email config: %w", err)
	}

	appriseConfig, err := c.LoadAppriseConfig()
	if err != nil {
		return "", fmt.Errorf("failed to load Apprise config: %w", err)
	}
	deadManConfig, err := c.LoadDeadManConfig()
	if err != nil {
		return "", fmt.Errorf("failed to load dead-man config: %w", err)
	}

	webhooks, err := c.LoadWebhooks()
	if err != nil {
		return "", fmt.Errorf("failed to load webhooks: %w", err)
	}

	systemSettings, err := c.LoadSystemSettings()
	if err != nil {
		return "", fmt.Errorf("failed to load system settings: %w", err)
	}
	if systemSettings == nil {
		systemSettings = DefaultSystemSettings()
	}

	ssoConfig, err := c.LoadSSOConfig()
	if err != nil {
		return "", fmt.Errorf("failed to load sso configuration: %w", err)
	}

	apiTokens, err := c.LoadAPITokens()
	if err != nil {
		return "", fmt.Errorf("failed to load api tokens: %w", err)
	}
	if apiTokens == nil {
		apiTokens = []APITokenRecord{}
	}

	// Load guest metadata from the active persistence scope.
	guestMetadata := c.GetGuestMetadataStore().GetAll()

	// Create export data
	exportData := ExportData{
		Version:       "4.4",
		ExportedAt:    time.Now(),
		Nodes:         *nodes,
		Alerts:        *alertConfig,
		AlertIntent:   alertIntent,
		Email:         *emailConfig,
		Webhooks:      webhooks,
		Apprise:       *appriseConfig,
		DeadMan:       *deadManConfig,
		System:        *systemSettings,
		GuestMetadata: guestMetadata,
		SSO:           ssoConfig,
		APITokens:     apiTokens,
	}

	// Marshal to JSON
	jsonData, err := json.Marshal(exportData)
	if err != nil {
		return "", fmt.Errorf("failed to marshal export data: %w", err)
	}

	// Encrypt with passphrase
	encrypted, err := encryptWithPassphrase(jsonData, passphrase)
	if err != nil {
		return "", fmt.Errorf("failed to encrypt export data: %w", err)
	}

	// Return base64 encoded
	return base64.StdEncoding.EncodeToString(encrypted), nil
}

// ImportOptions narrows what an import replaces and validates decoded archives
// before staging.
type ImportOptions struct {
	// KeepAccessCredentials leaves the destination's API token inventory and
	// SSO configuration as saved instead of replacing them from the archive.
	// Restoring either section issues every credential in the file, so it is
	// set for a caller that could not have issued those credentials directly.
	KeepAccessCredentials bool

	// Validate sees the decoded archive before anything is staged and before
	// the import takes the persistence lock, so it may read saved configuration.
	// When it returns an error that error is returned as it is and no persisted
	// file changes.
	Validate func(*ExportData) error
}

// ImportConfig imports configuration from encrypted export
func (c *ConfigPersistence) ImportConfig(encryptedData string, passphrase string) error {
	return c.ImportConfigWithOptions(encryptedData, passphrase, ImportOptions{})
}

// ImportConfigWithCheck is ImportConfig for a caller that must hold the
// archive's content to limits of its own before staging.
func (c *ConfigPersistence) ImportConfigWithCheck(encryptedData string, passphrase string, check func(*ExportData) error) error {
	return c.ImportConfigWithOptions(encryptedData, passphrase, ImportOptions{Validate: check})
}

// ErrImportRollbackIncomplete means a failed import may have left some of the
// archive in place, so callers must not report that nothing was imported.
var ErrImportRollbackIncomplete = errors.New("import failed and could not be fully rolled back")

// ImportConfigWithOptions imports configuration from encrypted export, running
// any pre-stage validation and leaving the sections opts excludes untouched
// within the same import transaction.
func (c *ConfigPersistence) ImportConfigWithOptions(encryptedData string, passphrase string, opts ImportOptions) error {
	if passphrase == "" {
		return fmt.Errorf("passphrase is required for import")
	}

	// Decode from base64
	encrypted, err := base64.StdEncoding.DecodeString(encryptedData)
	if err != nil {
		return fmt.Errorf("failed to decode import data: %w", err)
	}

	// Decrypt with passphrase
	decrypted, err := decryptWithPassphrase(encrypted, passphrase)
	if err != nil {
		return fmt.Errorf("failed to decrypt import data: %w", err)
	}

	// Validate the archive envelope before zero-value decoding can turn a
	// malformed backup into replacement settings, credentials or metadata.
	if err := validateImportSections(decrypted); err != nil {
		return err
	}

	// Unmarshal JSON
	var exportData ExportData
	if err := json.Unmarshal(decrypted, &exportData); err != nil {
		return fmt.Errorf("failed to unmarshal import data: %w", err)
	}
	// A v4 or v5 backup keeps its machine alert settings under host names.
	var stored struct {
		Alerts json.RawMessage `json:"alerts"`
	}
	if err := json.Unmarshal(decrypted, &stored); err != nil {
		return fmt.Errorf("failed to unmarshal import data: %w", err)
	}
	if err := json.Unmarshal(alerts.MigrateLegacyHostKeys(stored.Alerts), &exportData.Alerts); err != nil {
		return fmt.Errorf("failed to unmarshal imported alert config: %w", err)
	}
	backfillLegacyAlertFields(stored.Alerts, &exportData.Alerts)
	if err := notifications.ValidateWebhookInventory(exportData.Webhooks); err != nil {
		return fmt.Errorf("invalid imported webhook inventory: %w", err)
	}
	if err := adoptLegacyImportedOIDC(decrypted, &exportData); err != nil {
		return err
	}
	if opts.Validate != nil {
		if err := opts.Validate(&exportData); err != nil {
			return err
		}
	}

	// Check version compatibility (warn but don't fail)
	switch exportData.Version {
	case "4.4", "":
		// current version, nothing to do
	case "4.3":
		log.Info().Msg("Config was exported from version 4.3. External watchdog settings were not included in that format.")
	case "4.2":
		log.Info().Msg("Config was exported from version 4.2. Alert intent policies were not included in that format.")
	case "4.1":
		log.Info().Msg("Config was exported from version 4.1. Only single OIDC sign-in settings were included in that format.")
	case "4.0":
		log.Info().Msg("Config was exported from version 4.0. API tokens were not included in that format.")
	default:
		log.Warn().Str("version", exportData.Version).Msg("Config was exported from unsupported version. Proceeding with best effort.")
	}

	if hook := loadBeforeImportLockHook(); hook != nil {
		hook()
	}
	// Strict lock order: c.systemSettingsMu -> authEnvMu -> c.mu.
	// Holding authEnvMu across staging, commit, and rollback prevents a
	// concurrent password change from being overwritten by a staged .env file,
	// while waiting on systemSettingsMu BEFORE taking c.mu prevents stalled
	// settings saves from blocking API token reloads or CheckAuth.
	c.systemSettingsMu.Lock()
	defer c.systemSettingsMu.Unlock()
	unlockEnv := LockAuthEnvFile(filepath.Join(c.configDir, ".env"))
	defer unlockEnv()
	c.mu.Lock()
	defer c.mu.Unlock()
	// "pulse config import" can run again after a killed import, before any
	// server start. Settle that one first: this import replaces its journal.
	if err := recoverInterruptedImport(c.configDir); err != nil {
		return fmt.Errorf("failed to settle an earlier interrupted import: %w", err)
	}
	var (
		prevSystemSettings *SystemSettings
		prevSystemErr      error
	)
	if !c.tenantScoped {
		prevHadFence := c.HasDurableRootConsentImportFence()
		prevSystemSettings, prevSystemErr = c.loadSystemSettingsLocked(false)
		if prevHadFence && prevSystemErr == nil {
			// While a previous durable consent import fence was active,
			// effective consent was fail-closed regardless of system.json.
			prevSystemErr = ErrRootImportActive
		}
	}
	tx, err := newImportTransaction(c.configDir)
	if err != nil {
		return fmt.Errorf("failed to start import transaction: %w", err)
	}
	defer tx.Cleanup()
	defer tx.EndJournal()

	writer := c.importWriterLocked(tx)

	committed := false
	defer func() {
		if !committed {
			tx.Rollback()
		}
	}()

	// Import all configurations
	if err := writer.SaveNodesConfig(exportData.Nodes.PVEInstances, exportData.Nodes.PBSInstances, exportData.Nodes.PMGInstances); err != nil {
		return fmt.Errorf("failed to import nodes config: %w", err)
	}

	if err := writer.SaveAlertConfig(exportData.Alerts); err != nil {
		return fmt.Errorf("failed to import alert config: %w", err)
	}
	intentPolicies := exportData.AlertIntent
	if intentPolicies == nil {
		defaults := alerts.NewAlertIntentPolicyDocument()
		intentPolicies = &defaults
	}
	if err := writer.SaveAlertIntentPolicies(*intentPolicies); err != nil {
		return fmt.Errorf("failed to import alert intent policies: %w", err)
	}

	if err := writer.SaveEmailConfig(exportData.Email); err != nil {
		return fmt.Errorf("failed to import email config: %w", err)
	}

	if err := writer.SaveAppriseConfig(exportData.Apprise); err != nil {
		return fmt.Errorf("failed to import Apprise config: %w", err)
	}

	if err := writer.SaveDeadManConfig(exportData.DeadMan); err != nil {
		return fmt.Errorf("failed to import dead-man config: %w", err)
	}

	if err := writer.SaveWebhooks(exportData.Webhooks); err != nil {
		return fmt.Errorf("failed to import webhooks: %w", err)
	}

	if err := writer.SaveSystemSettings(exportData.System); err != nil {
		return fmt.Errorf("failed to import system settings: %w", err)
	}

	// Import API tokens for export versions that include them.
	importedAPITokens := exportData.Version != "4.0" && !opts.KeepAccessCredentials
	if importedAPITokens {
		if exportData.APITokens == nil {
			exportData.APITokens = []APITokenRecord{}
		}
		if err := writer.SaveAPITokens(exportData.APITokens); err != nil {
			return fmt.Errorf("failed to import api tokens: %w", err)
		}
	}

	// Import SSO configuration
	if !opts.KeepAccessCredentials {
		if exportData.SSO != nil {
			if err := writer.SaveSSOConfig(exportData.SSO); err != nil {
				return fmt.Errorf("failed to import sso configuration: %w", err)
			}
		} else {
			if err := writer.SaveSSOConfig(NewSSOConfig()); err != nil {
				return fmt.Errorf("failed to reset sso configuration: %w", err)
			}
		}
	}

	var (
		endConsentFence     func()
		consentHadPrevFence bool
		tokImportGen        uint64
		tokImportHadPrev    bool
		tokImportPrevFailed bool
	)
	if err := tx.BeginJournal(
		!c.tenantScoped && !c.HasDurableRootConsentImportFence(),
		importedAPITokens && !c.HasRootTokensImportRollbackFailed(),
	); err != nil {
		return fmt.Errorf("failed to start import transaction: %w", err)
	}
	if !c.tenantScoped {
		// High #2: Persist and confirm the durable consent import fence BEFORE
		// commitImport touches any live file so a crash or failed rollback
		// cannot undo an opt-out on restart.
		var fenceErr error
		consentHadPrevFence, fenceErr = c.beginDurableRootConsentImportFence()
		if fenceErr != nil {
			return fenceErr
		}
		endConsentFence = BeginRootImportConsentFence()
		defer func() {
			if endConsentFence != nil {
				endConsentFence()
			}
		}()
	}
	if importedAPITokens {
		// Persist and confirm the durable token import fence for BOTH root and
		// tenant imports BEFORE commitImport touches any live file so a crash,
		// pre-reload interval, or failed runtime reload stays fail-closed.
		var tokFenceErr error
		tokImportGen, tokImportHadPrev, tokImportPrevFailed, tokFenceErr = c.beginRootTokensImportPublication()
		if tokFenceErr != nil {
			if !c.tenantScoped && !consentHadPrevFence {
				_ = c.clearDurableRootConsentImportFence()
			}
			return tokFenceErr
		}
	}
	if err := c.GetGuestMetadataStore().commitImport(tx, exportData.GuestMetadata); err != nil {
		// Ensure rollback finishes BEFORE releasing the fences. Keep durable
		// consent and token fences on disk whenever rollback was incomplete.
		restoredAll := tx.Rollback()
		committed = true
		if tokImportGen != 0 {
			if restoredAll {
				c.rollbackRootTokensImportPublication(tokImportGen, tokImportHadPrev, tokImportPrevFailed)
			} else {
				c.markRootTokensImportRollbackFailed(tokImportGen)
			}
		}
		if !c.tenantScoped {
			fenceCleared := false
			if restoredAll && !consentHadPrevFence {
				if clearErr := c.clearDurableRootConsentImportFence(); clearErr == nil {
					fenceCleared = true
				}
			}
			if !fenceCleared {
				// Durable fence remains active: invalidate and drain any sender
				// that sampled disk consent before this failed import began.
				AdvanceTelemetryConsentGeneration()
				DrainTelemetrySendBarrier(c.configDir)
			}
		}
		if !restoredAll {
			return fmt.Errorf("%w: %w", ErrImportRollbackIncomplete, err)
		}
		return fmt.Errorf("failed to commit import transaction: %w", err)
	}
	committed = true
	importedOptIn := !c.tenantScoped &&
		!c.isTelemetryEnvForcedOff() &&
		systemSettingsTelemetryConsentChanged(prevSystemSettings, prevSystemErr, exportData.System.TelemetryEnabled) &&
		effectivePersistedTelemetryEnabled(exportData.System.TelemetryEnabled)
	replayFloorBlocked := false
	if importedOptIn {
		// High #5: Durably advance any existing patrol investigation ledger
		// replay floor BEFORE clearing the durable root consent import fence.
		// If advancing fails, leave the durable fence active so telemetry and
		// startup replay remain fail-closed across process restarts.
		if err := c.advancePatrolInvestigationReplayFloorBeforeOptInLocked(time.Now().UTC()); err != nil {
			replayFloorBlocked = true
			AdvanceTelemetryConsentGeneration()
			DrainTelemetrySendBarrier(c.configDir)
			log.Warn().Err(err).Msg("Failed to advance patrol investigation replay floor after import, leaving durable consent fence active")
		}
	}
	if !c.tenantScoped && !replayFloorBlocked {
		if err := c.clearDurableRootConsentImportFence(); err != nil {
			AdvanceTelemetryConsentGeneration()
			DrainTelemetrySendBarrier(c.configDir)
			log.Warn().Err(err).Msg("Failed to clear durable root consent import fence after commit, telemetry remains fail-closed")
		}
	}
	if importedAPITokens {
		c.advanceAPITokensDirRevision()
		if err := c.completeRootTokensImportPublication(tokImportGen); err != nil {
			log.Warn().Err(err).Msg("Failed to clear durable token import fence after commit, tokens remain fenced")
		}
		if !c.tenantScoped {
			AdvanceAPITokensGeneration()
		}
	}
	consentChanged := !c.tenantScoped && systemSettingsTelemetryConsentChanged(prevSystemSettings, prevSystemErr, exportData.System.TelemetryEnabled)
	if consentChanged {
		AdvanceTelemetryConsentGeneration()
	}
	// Medium #1: Release the root import consent fence right after files commit
	// and consent generation advances so an imported opt-in can read the newly
	// committed system.json and initialize its v1 topology tally cleanly.
	if endConsentFence != nil {
		endConsentFence()
		endConsentFence = nil
	}
	if consentChanged {
		if !effectivePersistedTelemetryEnabled(exportData.System.TelemetryEnabled) {
			// Opt-out commit barrier (c.systemSettingsMu -> ... -> c.mu ->
			// root.activityConsentMu -> root.telemetryWriteMu -> c.topologyMu):
			// ensure every admitted root/tenant activity writer, telemetry disk writer,
			// and topology drainer finishes or aborts before ImportConfig returns.
			DrainRootActivityConsentBarrier(c.configDir)
			DrainTelemetryDiskWriteBarrier(c.configDir)
			DrainTelemetrySendBarrier(c.configDir)
			c.topologyMu.Lock()
			c.topologyMu.Unlock()
			c.ClearPendingPatrolInvestigationMeasurements()
		} else if !c.HasDurableRootConsentImportFence() && !c.isTelemetryEnvForcedOff() {
			optInAt := time.Now().UTC()
			if err := c.EnsureInfrastructureMapTopologyTallyIfConsented(optInAt); err != nil {
				log.Warn().Err(err).Msg("Failed to initialize infrastructure map topology tally after imported telemetry opt-in")
			}
			if err := c.advancePatrolInvestigationReplayFloorIfConsentedLocked(optInAt); err != nil {
				log.Warn().Err(err).Msg("Failed to advance patrol investigation telemetry replay floor after imported telemetry opt-in")
			}
		}
	}
	c.cleanupOldBackups(c.nodesFile + ".backup-*")

	return nil
}

// adoptLegacyImportedOIDC turns the one OIDC provider that v4 and v5 exported as
// "oidc" into the SSO settings of this release. A backup that has SSO settings
// keeps them. Limits set through OIDC_* variables are not part of a backup, so
// those set here are applied as they are to a saved oidc.enc.
func adoptLegacyImportedOIDC(raw []byte, exportData *ExportData) error {
	if exportData.SSO != nil {
		return nil
	}
	var legacy struct {
		OIDC *OIDCConfig `json:"oidc"`
	}
	if err := json.Unmarshal(raw, &legacy); err != nil {
		return fmt.Errorf("failed to unmarshal imported OIDC config: %w", err)
	}
	if legacy.OIDC == nil {
		return nil
	}
	applyLegacyOIDCEnvOverrides(legacy.OIDC)
	if settings, ok := LegacyOIDCConfigToSSOConfig(legacy.OIDC, ""); ok {
		exportData.SSO = settings
	} else if legacy.OIDC.Enabled {
		log.Warn().Msg("OIDC settings in the imported backup are enabled but incomplete; skipping them")
	}
	return nil
}

func exportPBKDF2Iterations() int {
	return resolveExportPBKDF2Iterations(os.Args[0], os.Getenv("PULSE_TEST_EXPORT_PBKDF2_ITERATIONS"))
}

func resolveExportPBKDF2Iterations(executable, raw string) int {
	if !isGoTestExecutable(executable) {
		return currentExportPBKDF2Iterations
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return currentExportPBKDF2Iterations
	}
	iterations, err := strconv.Atoi(trimmed)
	if err != nil || iterations < minTestExportPBKDF2Iterations || iterations > currentExportPBKDF2Iterations {
		return currentExportPBKDF2Iterations
	}
	return iterations
}

func decryptExportPBKDF2Iterations() []int {
	iterations := exportPBKDF2Iterations()
	if iterations != currentExportPBKDF2Iterations {
		return []int{iterations}
	}
	return []int{currentExportPBKDF2Iterations, legacyExportPBKDF2Iterations}
}

func isGoTestExecutable(executable string) bool {
	return strings.HasSuffix(executable, ".test") || strings.HasSuffix(executable, ".test.exe")
}

// encryptWithPassphrase encrypts data using a passphrase-derived key
func encryptWithPassphrase(plaintext []byte, passphrase string) ([]byte, error) {
	// Generate salt
	salt := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, err
	}

	// Derive key from passphrase using PBKDF2
	key := pbkdf2.Key([]byte(passphrase), salt, exportPBKDF2Iterations(), 32, sha256.New)

	// Create cipher
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}

	// Use GCM mode
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	// Generate nonce
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}

	// Encrypt
	ciphertext := gcm.Seal(nonce, nonce, plaintext, nil)

	// Prepend salt to ciphertext
	result := make([]byte, len(salt)+len(ciphertext))
	copy(result, salt)
	copy(result[len(salt):], ciphertext)

	return result, nil
}

// decryptWithPassphrase decrypts data using a passphrase-derived key
func decryptWithPassphrase(ciphertext []byte, passphrase string) ([]byte, error) {
	if len(ciphertext) < 32 {
		return nil, fmt.Errorf("ciphertext too short")
	}

	// Extract salt
	salt := ciphertext[:32]
	ciphertext = ciphertext[32:]

	// Derive key from passphrase
	var lastErr error
	for _, iterations := range decryptExportPBKDF2Iterations() {
		key := pbkdf2.Key([]byte(passphrase), salt, iterations, 32, sha256.New)

		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, err
		}

		gcm, err := cipher.NewGCM(block)
		if err != nil {
			return nil, err
		}

		nonceSize := gcm.NonceSize()
		if len(ciphertext) < nonceSize {
			return nil, fmt.Errorf("ciphertext too short")
		}

		nonce, payload := ciphertext[:nonceSize], ciphertext[nonceSize:]
		plaintext, err := gcm.Open(nil, nonce, payload, nil)
		if err == nil {
			return plaintext, nil
		}
		lastErr = err
	}

	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("failed to decrypt export payload")
}

var beforeImportLockHook atomic.Value

// SetBeforeImportLockHookForTest installs an optional hook invoked in
// ImportConfigWithOptions right after archive decryption/validation and
// immediately before acquiring c.systemSettingsMu.Lock().
func SetBeforeImportLockHookForTest(fn func()) {
	if fn == nil {
		beforeImportLockHook.Store((func())(nil))
		return
	}
	beforeImportLockHook.Store(fn)
}

func loadBeforeImportLockHook() func() {
	if fn, ok := beforeImportLockHook.Load().(func()); ok {
		return fn
	}
	return nil
}
