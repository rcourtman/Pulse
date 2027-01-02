package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/joho/godotenv"
	"github.com/rs/zerolog/log"
)

var (
	watcherOsStat   = os.Stat
	watcherOsGetenv = os.Getenv
)

// Debounce durations for fsnotify events. Package vars so tests can override to avoid real sleeps.
var (
	debounceEnvWrite       = 500 * time.Millisecond
	debounceAPITokensWrite = 250 * time.Millisecond
)

// ConfigWatcher monitors runtime config files for changes and updates runtime config.
type ConfigWatcher struct {
	config                     *Config
	envPath                    string
	apiTokensPath              string
	persistence                *ConfigPersistence
	watcher                    *fsnotify.Watcher
	stopChan                   chan struct{}
	stopOnce                   sync.Once // Ensures Stop() can only close channel once
	wg                         sync.WaitGroup
	lastModTime                time.Time
	lastEnvHash                string
	apiTokensLastHash          string // Guarded by mu; exact successfully consumed file bytes.
	apiTokensLastInventoryHash string // Guarded by mu; corresponding inventory, excluding request-local usage.
	mu                         sync.RWMutex
	onMockReload               func() // Callback to trigger backend restart when PULSE_MOCK_* changes
	onAPITokenReload           func() // Callback when API tokens are reloaded from disk
	pollInterval               time.Duration
	apiTokensRetryDelay        time.Duration // Defaults to 50ms when <= 0; tests may override per-watcher.
	mockEnvOwned               map[string]struct{}
	mockEnvFallbacks           map[string]mockEnvFallback
	authUserFromEnvironment    bool // The process environment supplied the user at startup.
	authPassFromEnvironment    bool // The process environment supplied the password at startup.
	authUserSeenInEnvFile      bool // Guarded by mu; the watched .env has held a user.
	authPassSeenInEnvFile      bool // Guarded by mu; the watched .env has held a password.
}

type mockEnvFallback struct {
	value   string
	present bool
}

// NewConfigWatcher creates a new config watcher
func NewConfigWatcher(config *Config) (*ConfigWatcher, error) {
	persistentDataDir := resolveWatcherDataDir(config)
	dataDir := strings.TrimSpace(watcherOsGetenv("PULSE_DATA_DIR"))
	configPath := ""
	dataPath := ""
	if config != nil {
		configPath = config.ConfigPath
		dataPath = config.DataPath
	}

	envPath := filepath.Join(persistentDataDir, ".env")

	logEvent := log.Info().
		Str("watchingPath", envPath).
		Str("authConfigDir", persistentDataDir).
		Str("pulseDataDir", dataDir).
		Str("configPathFromConfig", configPath).
		Str("dataPathFromConfig", dataPath)
	if authDir := strings.TrimSpace(watcherOsGetenv("PULSE_AUTH_CONFIG_DIR")); authDir != "" {
		logEvent = logEvent.Str("pathAuthority", "PULSE_AUTH_CONFIG_DIR")
	} else if strings.TrimSpace(configPath) != "" {
		logEvent = logEvent.Str("pathAuthority", "config.ConfigPath")
	} else if strings.TrimSpace(dataPath) != "" {
		logEvent = logEvent.Str("pathAuthority", "config.DataPath")
	} else if dataDir != "" {
		logEvent = logEvent.Str("pathAuthority", "PULSE_DATA_DIR")
	} else {
		logEvent = logEvent.Str("pathAuthority", "defaultDataDir")
	}
	logEvent.Msg("Config watcher initialized")

	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}

	apiTokensPath := filepath.Join(filepath.Dir(envPath), "api_tokens.json")
	persistence, persistenceErr := newConfigPersistence(persistentDataDir)
	if persistenceErr != nil {
		log.Warn().
			Err(persistenceErr).
			Str("configDir", persistentDataDir).
			Msg("Config watcher persistence unavailable; API token reloads will be disabled")
	}

	cw := &ConfigWatcher{
		config:           config,
		envPath:          envPath,
		apiTokensPath:    apiTokensPath,
		persistence:      persistence,
		watcher:          watcher,
		stopChan:         make(chan struct{}),
		pollInterval:     5 * time.Second,
		mockEnvOwned:     make(map[string]struct{}),
		mockEnvFallbacks: make(map[string]mockEnvFallback),
	}

	if config != nil {
		cw.authUserFromEnvironment = config.authUserFromEnvironment
		cw.authPassFromEnvironment = config.authPassFromEnvironment
	}

	// Get initial mod times and hash using bounded non-blocking regular-file read
	// so a FIFO or oversized file at .env cannot hang or exhaust memory in constructor.
	if stat, err := watcherOsStat(envPath); err == nil {
		cw.lastModTime = stat.ModTime()
		if content, err := ReadLimitedRegularFile(envPath, maxWatcherEnvFileSizeBytes); err == nil {
			hash := sha256.Sum256(content)
			cw.lastEnvHash = hex.EncodeToString(hash[:])
			if envMap, parseErr := godotenv.UnmarshalBytes(content); parseErr == nil {
				for key := range extractMockEnv(envMap) {
					cw.mockEnvOwned[key] = struct{}{}
				}
				cw.authUserSeenInEnvFile = strings.Trim(envMap["PULSE_AUTH_USER"], "'\"") != ""
				cw.authPassSeenInEnvFile = strings.Trim(envMap["PULSE_AUTH_PASS"], "'\"") != ""
			}
		}
	}

	return cw, nil
}

func resolveWatcherDataDir(config *Config) string {
	if authDir := strings.TrimSpace(watcherOsGetenv("PULSE_AUTH_CONFIG_DIR")); authDir != "" {
		log.Info().Str("authConfigDir", authDir).Msg("Using PULSE_AUTH_CONFIG_DIR for auth config")
		return authDir
	}
	if config != nil {
		if configPath := strings.TrimSpace(config.ConfigPath); configPath != "" {
			return configPath
		}
		if dataPath := strings.TrimSpace(config.DataPath); dataPath != "" {
			return dataPath
		}
	}
	return ResolveRuntimeDataDir(watcherOsGetenv("PULSE_DATA_DIR"))
}

// SetMockReloadCallback sets the callback function to trigger when PULSE_MOCK_* settings change.
func (cw *ConfigWatcher) SetMockReloadCallback(callback func()) {
	cw.mu.Lock()
	defer cw.mu.Unlock()
	cw.onMockReload = callback
}

// SetAPITokenReloadCallback sets the callback function to trigger when API tokens are reloaded.
// This allows the Monitor to rebuild token-to-agent bindings after tokens change on disk.
func (cw *ConfigWatcher) SetAPITokenReloadCallback(callback func()) {
	cw.mu.Lock()
	defer cw.mu.Unlock()
	cw.onAPITokenReload = callback
}

// Start begins watching the config files.
func (cw *ConfigWatcher) Start() error {
	watched := 0
	for _, path := range []string{cw.envPath, cw.apiTokensPath} {
		ok, err := cw.addFileWatchIfPresent(path)
		if err != nil {
			log.Warn().Err(err).Str("path", path).Msg("Failed to watch config file")
			continue
		}
		if ok {
			watched++
		}
	}

	if watched > 0 {
		cw.wg.Add(1)
		go func() {
			defer cw.wg.Done()
			cw.watchForChanges()
		}()
		log.Info().
			Str("env_path", cw.envPath).
			Str("api_tokens_path", cw.apiTokensPath).
			Dur("poll_interval", cw.pollInterval).
			Msg("Started watching config files for changes")
	} else {
		log.Info().
			Str("env_path", cw.envPath).
			Str("api_tokens_path", cw.apiTokensPath).
			Dur("poll_interval", cw.pollInterval).
			Msg("Config files not present yet; polling for config changes")
	}

	cw.wg.Add(1)
	go func() {
		defer cw.wg.Done()
		cw.pollForChanges()
	}()
	return nil
}

func (cw *ConfigWatcher) addFileWatchIfPresent(path string) (bool, error) {
	if cw == nil || cw.watcher == nil || strings.TrimSpace(path) == "" {
		return false, nil
	}
	stat, err := watcherOsStat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if stat.IsDir() {
		return false, nil
	}
	if err := cw.watcher.Add(path); err != nil {
		return false, err
	}
	return true, nil
}

func (cw *ConfigWatcher) rewatchFileIfPresent(path string) {
	if cw == nil || cw.watcher == nil || strings.TrimSpace(path) == "" {
		return
	}
	if _, err := watcherOsStat(path); err != nil {
		return
	}
	_ = cw.watcher.Remove(path)
	if err := cw.watcher.Add(path); err != nil {
		log.Debug().Err(err).Str("path", path).Msg("Failed to re-arm config file watch")
	}
}

// Stop stops the config watcher
func (cw *ConfigWatcher) Stop() {
	// Use sync.Once to prevent double-close panic
	cw.stopOnce.Do(func() {
		close(cw.stopChan)
		if cw.watcher != nil {
			_ = cw.watcher.Close()
		}
		cw.wg.Wait()
	})
}

// ReloadConfig manually triggers a config reload (e.g., from SIGHUP)
func (cw *ConfigWatcher) ReloadConfig() {
	cw.reloadConfig()
}

// watchForChanges handles fsnotify events
func (cw *ConfigWatcher) watchForChanges() {
	cw.handleEvents(cw.watcher.Events, cw.watcher.Errors)
}

// handleEvents processes events from the watcher channels
func (cw *ConfigWatcher) handleEvents(events <-chan fsnotify.Event, errors <-chan error) {
	for {
		select {
		case event, ok := <-events:
			if !ok {
				return
			}

			// Check if the event is for our .env file
			if configWatcherEventMatchesPath(event, cw.envPath) {
				// Debounce - wait a bit for write to complete
				if !cw.waitForDuration(debounceEnvWrite) {
					return
				}

				if event.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Rename|fsnotify.Remove) != 0 {
					cw.rewatchFileIfPresent(cw.envPath)
					// Check if content actually changed to prevent restart loops on touch
					newHash, err := cw.calculateFileHash(cw.envPath)
					if err == nil {
						var modTime time.Time
						if stat, statErr := watcherOsStat(cw.envPath); statErr == nil {
							modTime = stat.ModTime()
						}
						if !cw.recordEnvFingerprintIfChanged(newHash, modTime) {
							log.Debug().Msg("Detected .env file touch but content unchanged, skipping reload")
							continue
						}
					}

					log.Info().Str("event", event.Op.String()).Msg("Detected .env file change")
					cw.reloadConfig()
				}
			}

			if configWatcherEventMatchesPath(event, cw.apiTokensPath) {
				// Debounce - wait longer for atomic file operations to complete
				// (write to .tmp, rename to final file)
				if !cw.waitForDuration(debounceAPITokensWrite) {
					return
				}

				if event.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Rename|fsnotify.Remove) != 0 {
					cw.rewatchFileIfPresent(cw.apiTokensPath)
					log.Info().Str("event", event.Op.String()).Msg("Detected API token file change")
					cw.reloadAPITokens()
				}
			}

		case err, ok := <-errors:
			if !ok {
				return
			}
			log.Error().
				Err(err).
				Str("env_path", cw.envPath).
				Str("api_tokens_path", cw.apiTokensPath).
				Msg("Config watcher error")

		case <-cw.stopChan:
			return
		}
	}
}

func configWatcherEventMatchesPath(event fsnotify.Event, path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	return event.Name == path || filepath.Base(event.Name) == filepath.Base(path)
}

// waitForDuration blocks for d unless shutdown is requested first.
func (cw *ConfigWatcher) waitForDuration(d time.Duration) bool {
	if d <= 0 {
		select {
		case <-cw.stopChan:
			return false
		default:
			return true
		}
	}

	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-timer.C:
		return true
	case <-cw.stopChan:
		return false
	}
}

// pollForChanges is a fallback that polls for changes
func (cw *ConfigWatcher) pollForChanges() {
	ticker := time.NewTicker(cw.pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			// A removed/replaced inode loses its file watch. Restored files can
			// preserve (or predate) the old mtime, so metadata is not a reliable
			// discovery cursor. Check tokens before any .env touch can skip this tick.
			cw.reloadAPITokensIfChanged()

			// Check .env
			if stat, err := os.Stat(cw.envPath); err == nil {
				modTime := stat.ModTime()
				cw.mu.RLock()
				modAfter := modTime.After(cw.lastModTime)
				cw.mu.RUnlock()
				if modAfter {
					// Check if content actually changed to prevent restart loops on touch
					newHash, err := cw.calculateFileHash(cw.envPath)
					if err == nil {
						if !cw.recordEnvFingerprintIfChanged(newHash, modTime) {
							log.Debug().Msg("Detected .env file touch but content unchanged (polling), skipping reload")
							continue
						}
					} else {
						cw.recordEnvModTime(modTime)
					}
					log.Info().Msg("Detected .env file change via polling")
					cw.reloadConfig()
				}
			}

		case <-cw.stopChan:
			return
		}
	}
}

func (cw *ConfigWatcher) reloadAPITokensIfChanged() {
	if cw.apiTokensPath == "" {
		return
	}
	hash, err := cw.calculateFileHash(cw.apiTokensPath)
	if err != nil {
		// Absence/unreadable storage is not an explicit saved revocation.
		return
	}
	cw.mu.RLock()
	unchanged := hash == cw.apiTokensLastHash
	if unchanged {
		// A local create/rename/rotate/revoke can change live authority and
		// storage without this watcher consuming the intermediate file. Exact
		// restoration of the old bytes is only unchanged if the corresponding
		// inventory is still live. Keep the same lock order as reloadAPITokens.
		Mu.RLock()
		inventoryHash, hashErr := apiTokenInventoryHash(cw.config.APITokens)
		unchanged = hashErr == nil && inventoryHash == cw.apiTokensLastInventoryHash
		Mu.RUnlock()
	}
	cw.mu.RUnlock()
	if unchanged {
		return
	}
	log.Info().Msg("Detected API token file change via polling")
	cw.reloadAPITokens()
}

// apiTokenInventoryHash binds a consumed file snapshot to the live inventory.
// Include all record fields, including nested authority and display metadata,
// without keeping mutable aliases or requiring mutation hooks at every caller.
// LastUsedAt is request-local telemetry: authentication must not cause a reload
// of unchanged storage that rolls usage back or repeatedly rebuilds bindings.
// The caller holds Mu while reading live records.
func apiTokenInventoryHash(tokens []APITokenRecord) (string, error) {
	inventory := make([]APITokenRecord, len(tokens))
	copy(inventory, tokens)
	for i := range inventory {
		inventory[i].LastUsedAt = nil
	}
	data, err := json.Marshal(inventory)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]), nil
}

const maxWatcherEnvFileSizeBytes int64 = 1 << 20

func (cw *ConfigWatcher) recordEnvFingerprintIfChanged(newHash string, modTime time.Time) bool {
	cw.mu.Lock()
	defer cw.mu.Unlock()
	if !modTime.IsZero() && modTime.After(cw.lastModTime) {
		cw.lastModTime = modTime
	}
	if newHash == cw.lastEnvHash {
		return false
	}
	cw.lastEnvHash = newHash
	return true
}

func (cw *ConfigWatcher) recordEnvModTime(modTime time.Time) {
	if modTime.IsZero() {
		return
	}
	cw.mu.Lock()
	if modTime.After(cw.lastModTime) {
		cw.lastModTime = modTime
	}
	cw.mu.Unlock()
}

func readEnvMapLimited(path string) (map[string]string, error) {
	raw, err := ReadLimitedRegularFile(path, maxWatcherEnvFileSizeBytes)
	if err != nil {
		return nil, err
	}
	return godotenv.UnmarshalBytes(raw)
}

// calculateFileHash returns the SHA256 hash of a regular file within its size limit.
func (cw *ConfigWatcher) calculateFileHash(path string) (string, error) {
	maxBytes := maxWatcherEnvFileSizeBytes
	if cw != nil && path == cw.apiTokensPath {
		maxBytes = maxAPITokensFileSizeBytes
	}
	content, err := ReadLimitedRegularFile(path, maxBytes)
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(content)
	return hex.EncodeToString(hash[:]), nil
}

// reloadConfig reloads the config from the .env file
func (cw *ConfigWatcher) reloadConfig() {
	// Hold authEnvMu across reading .env and publishing AuthUser/AuthPass
	// under Mu.Lock() (order: authEnvMu -> cw.mu -> Mu) so the watcher cannot
	// publish a stale pre-change .env snapshot over a concurrent password
	// change, setup, or first-run reset.
	unlockEnv := LockAuthEnvFile(cw.envPath)
	envUnlocked := false
	releaseEnv := func() {
		if !envUnlocked {
			envUnlocked = true
			unlockEnv()
		}
	}
	defer releaseEnv()

	envMap, err := readEnvMapLimited(cw.envPath)
	if err != nil {
		// File might not exist, which is fine (no auth)
		if !os.IsNotExist(err) {
			releaseEnv()
			log.Error().Err(err).Str("env_path", cw.envPath).Msg("Failed to read .env file")
			return
		}
		envMap = make(map[string]string)
	}

	// Normalize (and potentially bcrypt-hash) PULSE_AUTH_PASS before taking
	// cw.mu or config.Mu so slow hashing cannot stall server-wide config
	// readers, while authEnvMu still serializes .env snapshots.
	newUser := strings.Trim(envMap["PULSE_AUTH_USER"], "'\"")
	newPass, passErr := normalizeEnvAuthPassword(envMap["PULSE_AUTH_PASS"])
	if passErr != nil {
		log.Error().Err(passErr).Msg("Failed to normalize PULSE_AUTH_PASS from watched env file; keeping existing runtime auth password")
	}
	newMockEnv := extractMockEnv(envMap)

	// Track what changed
	var changes []string

	cw.mu.Lock()
	callback := cw.onMockReload
	defer cw.mu.Unlock()

	// Compare and apply one configuration snapshot. The watcher mutex only
	// serializes reloads; other credential and token writers share Mu.
	Mu.Lock()
	oldAuthUser := cw.config.AuthUser
	oldAuthPass := cw.config.AuthPass

	// Absence from the watched .env means removal only for a login that came
	// from it. One supplied by the deployment, or by another .env, is still in
	// force, and dropping it would leave the running server without sign-in
	// until the next restart.
	if newUser != "" {
		cw.authUserSeenInEnvFile = true
	} else if cw.authUserFromEnvironment || !cw.authUserSeenInEnvFile {
		newUser = oldAuthUser
	}
	if newPass != "" {
		cw.authPassSeenInEnvFile = true
	} else if passErr == nil && (cw.authPassFromEnvironment || !cw.authPassSeenInEnvFile) {
		newPass = oldAuthPass
	}

	// Apply auth user
	if newUser != oldAuthUser {
		cw.config.AuthUser = newUser
		if newUser == "" {
			changes = append(changes, "auth user removed")
		} else if oldAuthUser == "" {
			changes = append(changes, "auth user added")
		} else {
			changes = append(changes, "auth user updated")
		}
	}

	// Apply auth password
	if passErr == nil && newPass != oldAuthPass {
		cw.config.AuthPass = newPass
		if newPass == "" {
			changes = append(changes, "auth password removed")
		} else if oldAuthPass == "" {
			changes = append(changes, "auth password added")
		} else {
			changes = append(changes, "auth password updated")
		}
	}
	if len(changes) > 0 {
		if cw.config.AuthUser == "" {
			_ = os.Unsetenv("PULSE_AUTH_USER")
		} else {
			_ = os.Setenv("PULSE_AUTH_USER", cw.config.AuthUser)
		}
		if cw.config.AuthPass == "" {
			_ = os.Unsetenv("PULSE_AUTH_PASS")
		} else {
			_ = os.Setenv("PULSE_AUTH_PASS", cw.config.AuthPass)
		}
		AdvanceAuthEnvRevision()
	}
	// Snapshot the later change log's flags so it neither reads live fields
	// after unlock nor needs Mu across its output.
	hasAuth := cw.config.AuthUser != "" && cw.config.AuthPass != ""
	hasToken := cw.config.HasAPITokens()
	Mu.Unlock()
	releaseEnv()

	mockChanged := cw.applyMockEnv(newMockEnv)
	if mockChanged {
		changes = append(changes, "mock runtime updated")
	}

	// REMOVED: POLLING_INTERVAL from .env - now ONLY in system.json
	// This prevents confusion and ensures single source of truth

	// Log changes
	if len(changes) > 0 {
		log.Info().
			Strs("changes", changes).
			Bool("has_auth", hasAuth).
			Bool("has_token", hasToken).
			Msg("Applied .env file changes to runtime config")
	} else {
		log.Debug().Msg("No relevant changes detected in .env file")
	}

	if mockChanged && callback != nil {
		log.Info().Str("env_path", cw.envPath).Msg("Triggering backend reload due to .env mock setting change")
		go func() {
			defer func() {
				if r := recover(); r != nil {
					log.Error().
						Interface("panic", r).
						Stack().
						Msg("Recovered from panic in .env mock reload callback")
				}
			}()
			callback()
		}()
	}
}

// ReloadAPITokensForTest triggers the watcher's reloadAPITokens path directly
// for deterministic concurrency tests.
func (cw *ConfigWatcher) ReloadAPITokensForTest() {
	cw.reloadAPITokens()
}

// SetPollIntervalForTest shortens the fallback poll. Call it before Start.
func (cw *ConfigWatcher) SetPollIntervalForTest(interval time.Duration) {
	cw.pollInterval = interval
}

type apiTokenReloadAttempt struct {
	done          bool
	published     bool
	err           error
	existingCount int
	tokenCount    int
	callback      func()
}

func (cw *ConfigWatcher) attemptReloadAPITokens() apiTokenReloadAttempt {
	cw.mu.Lock()
	defer cw.mu.Unlock()

	// Serialize the disk snapshot with every in-process API-token mutation.
	// system.json uses its own systemSettingsMu, so a stalled settings save
	// never contends with loadAPITokenSnapshot's c.mu.
	Mu.Lock()
	defer Mu.Unlock()

	if rollbackFailed, inFlight := cw.persistence.RootTokensImportState(); rollbackFailed {
		log.Error().
			Str("api_tokens_path", cw.apiTokensPath).
			Msg("Refusing to reload API tokens while a failed root import rollback requires repair")
		return apiTokenReloadAttempt{done: true}
	} else if inFlight {
		log.Debug().
			Str("api_tokens_path", cw.apiTokensPath).
			Msg("Skipping API token reload while a root import is in progress")
		return apiTokenReloadAttempt{done: true}
	}

	importGen, _ := cw.persistence.RootTokensImportPending()
	existingCount := len(cw.config.APITokens)
	tokens, snapshotHash, err := cw.persistence.loadAPITokenSnapshot(false)
	if err != nil {
		return apiTokenReloadAttempt{
			err:           err,
			existingCount: existingCount,
		}
	}

	if cw.persistence.HasRootTokensImportRollbackFailed() {
		log.Error().
			Str("api_tokens_path", cw.apiTokensPath).
			Msg("Refusing to publish API tokens after a failed root import rollback")
		return apiTokenReloadAttempt{done: true}
	}

	cw.config.APITokens = tokens
	cw.config.SortAPITokens()
	cw.persistence.ClearRootTokensImportPending(importGen)
	AdvanceAPITokensGeneration()

	cw.apiTokensLastHash = snapshotHash
	// Hash after canonical sorting, from the inventory actually published under
	// Mu. A failed fingerprint cannot authorize a later polling skip.
	cw.apiTokensLastInventoryHash, err = apiTokenInventoryHash(cw.config.APITokens)
	if err != nil {
		cw.apiTokensLastInventoryHash = ""
		log.Warn().Msg("Could not fingerprint the loaded API token inventory; polling will recheck it")
	}

	return apiTokenReloadAttempt{
		done:          true,
		published:     true,
		existingCount: existingCount,
		tokenCount:    len(tokens),
		callback:      cw.onAPITokenReload,
	}
}

func (cw *ConfigWatcher) reloadAPITokens() {
	if cw.persistence == nil {
		log.Warn().Str("api_tokens_path", cw.apiTokensPath).Msg("Config persistence unavailable; cannot reload API tokens")
		return
	}

	const maxRetries = 3
	retryDelay := cw.apiTokensRetryDelay
	if retryDelay <= 0 {
		retryDelay = 50 * time.Millisecond
	}

	var result apiTokenReloadAttempt
	for attempt := 1; attempt <= maxRetries; attempt++ {
		result = cw.attemptReloadAPITokens()
		if result.done {
			break
		}
		if attempt < maxRetries {
			log.Warn().
				Err(result.err).
				Int("attempt", attempt).
				Int("maxRetries", maxRetries).
				Dur("retryDelay", retryDelay).
				Str("api_tokens_path", cw.apiTokensPath).
				Msg("Failed to reload API tokens, retrying...")
			if !cw.waitForDuration(retryDelay) {
				return
			}
			retryDelay *= 2 // Exponential backoff
		}
	}

	if !result.published {
		if result.err != nil {
			log.Error().
				Err(result.err).
				Int("existingTokens", result.existingCount).
				Str("api_tokens_path", cw.apiTokensPath).
				Msg("Failed to reload API tokens after retries - preserving existing tokens")
		}
		return
	}

	log.Info().
		Int("count", result.tokenCount).
		Int("previousCount", result.existingCount).
		Msg("Reloaded API tokens from disk")

	// Notify Monitor to rebuild token bindings from current state.
	// This ensures agent bindings remain consistent after token list changes.
	if result.callback != nil {
		go func() {
			defer func() {
				if r := recover(); r != nil {
					log.Error().
						Interface("panic", r).
						Stack().
						Msg("Recovered from panic in API token reload callback")
				}
			}()
			result.callback()
		}()
	}
}

func currentMockEnv() map[string]string {
	mockEnv := make(map[string]string)
	for _, entry := range os.Environ() {
		key, value, ok := strings.Cut(entry, "=")
		if !ok || !strings.HasPrefix(key, "PULSE_MOCK_") {
			continue
		}
		mockEnv[key] = value
	}
	return mockEnv
}

func extractMockEnv(envMap map[string]string) map[string]string {
	mockEnv := make(map[string]string)
	for key, value := range envMap {
		if strings.HasPrefix(key, "PULSE_MOCK_") {
			mockEnv[key] = value
		}
	}
	return mockEnv
}

func (cw *ConfigWatcher) applyMockEnv(next map[string]string) bool {
	if cw.mockEnvOwned == nil {
		cw.mockEnvOwned = make(map[string]struct{})
	}
	if cw.mockEnvFallbacks == nil {
		cw.mockEnvFallbacks = make(map[string]mockEnvFallback)
	}

	current := currentMockEnv()
	changed := false
	seen := make(map[string]struct{}, len(next))
	for key, value := range next {
		seen[key] = struct{}{}
		if _, owned := cw.mockEnvOwned[key]; !owned {
			fallbackValue, fallbackPresent := current[key]
			cw.mockEnvFallbacks[key] = mockEnvFallback{
				value:   fallbackValue,
				present: fallbackPresent,
			}
			cw.mockEnvOwned[key] = struct{}{}
		}
		if currentValue, ok := current[key]; !ok || currentValue != value {
			_ = os.Setenv(key, value)
			changed = true
		}
	}
	for key := range cw.mockEnvOwned {
		if _, ok := seen[key]; ok {
			continue
		}
		fallback, hasFallback := cw.mockEnvFallbacks[key]
		currentValue, currentPresent := current[key]
		if hasFallback && fallback.present {
			if !currentPresent || currentValue != fallback.value {
				_ = os.Setenv(key, fallback.value)
				changed = true
			}
		} else if currentPresent {
			_ = os.Unsetenv(key)
			changed = true
		}
		delete(cw.mockEnvOwned, key)
		delete(cw.mockEnvFallbacks, key)
	}
	if changed {
		keys := make([]string, 0, len(next))
		for key := range next {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		log.Debug().Strs("variables", keys).Msg("Applied .env mock variables")
	}
	return changed
}
