package config

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type blockingTokenReadFileSystem struct {
	FileSystem
	target      string
	readStarted chan struct{}
	releaseRead chan struct{}
	once        sync.Once
}

func (fs *blockingTokenReadFileSystem) ReadFile(name string) ([]byte, error) {
	data, err := fs.FileSystem.ReadFile(name)
	if name == fs.target {
		fs.once.Do(func() { close(fs.readStarted) })
		<-fs.releaseRead
	}
	return data, err
}

func restoreEnvVarsForTest(t *testing.T, keys ...string) {
	t.Helper()
	type savedEnv struct {
		key string
		val string
		ok  bool
	}
	saved := make([]savedEnv, 0, len(keys))
	for _, key := range keys {
		val, ok := os.LookupEnv(key)
		saved = append(saved, savedEnv{key: key, val: val, ok: ok})
		require.NoError(t, os.Unsetenv(key))
	}
	t.Cleanup(func() {
		for _, entry := range saved {
			if entry.ok {
				_ = os.Setenv(entry.key, entry.val)
			} else {
				_ = os.Unsetenv(entry.key)
			}
		}
	})
}

func TestNewConfigWatcher_DirectoryPriority(t *testing.T) {
	tempDir := t.TempDir()
	dir1 := filepath.Join(tempDir, "dir1")
	dir2 := filepath.Join(tempDir, "dir2")

	require.NoError(t, os.MkdirAll(dir1, 0755))
	require.NoError(t, os.MkdirAll(dir2, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(dir1, ".env"), []byte(""), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(dir2, ".env"), []byte(""), 0644))

	tests := []struct {
		name          string
		cfg           *Config
		authConfigDir string
		dataDir       string
		expectedPath  string
	}{
		{
			name:          "Prefer PULSE_AUTH_CONFIG_DIR",
			cfg:           &Config{ConfigPath: dir2},
			authConfigDir: dir1,
			dataDir:       dir2,
			expectedPath:  filepath.Join(dir1, ".env"),
		},
		{
			name:         "Prefer ConfigPath over PULSE_DATA_DIR",
			cfg:          &Config{ConfigPath: dir1},
			dataDir:      dir2,
			expectedPath: filepath.Join(dir1, ".env"),
		},
		{
			name:         "Prefer DataPath when ConfigPath empty",
			cfg:          &Config{DataPath: dir1},
			dataDir:      dir2,
			expectedPath: filepath.Join(dir1, ".env"),
		},
		{
			name:         "Fallback to PULSE_DATA_DIR",
			cfg:          &Config{},
			dataDir:      dir2,
			expectedPath: filepath.Join(dir2, ".env"),
		},
		{
			name:         "Default fallback uses defaultDataDir",
			cfg:          &Config{},
			expectedPath: filepath.Join(defaultDataDir, ".env"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.authConfigDir != "" {
				t.Setenv("PULSE_AUTH_CONFIG_DIR", tt.authConfigDir)
			} else {
				restoreEnvVarsForTest(t, "PULSE_AUTH_CONFIG_DIR")
			}

			if tt.dataDir != "" {
				t.Setenv("PULSE_DATA_DIR", tt.dataDir)
			} else {
				restoreEnvVarsForTest(t, "PULSE_DATA_DIR")
			}

			cw, err := NewConfigWatcher(tt.cfg)
			require.NoError(t, err)
			defer cw.Stop()

			assert.Equal(t, tt.expectedPath, cw.envPath)
		})
	}
}

func TestConfigWatcher_StopWaitsForBackgroundWorker(t *testing.T) {
	t.Parallel()
	cw := &ConfigWatcher{
		stopChan: make(chan struct{}),
	}

	workerDone := make(chan struct{})
	cw.wg.Add(1)
	go func() {
		defer cw.wg.Done()
		<-cw.stopChan
		time.Sleep(25 * time.Millisecond)
		close(workerDone)
	}()

	cw.Stop()

	select {
	case <-workerDone:
	default:
		t.Fatal("Stop returned before watcher worker exited")
	}
}

func TestConfigWatcher_StartWatchesFilesWithoutDirectoryFanout(t *testing.T) {
	tempDir := t.TempDir()
	envPath := filepath.Join(tempDir, ".env")
	apiTokensPath := filepath.Join(tempDir, "api_tokens.json")
	require.NoError(t, os.WriteFile(envPath, []byte("PULSE_AUTH_USER=admin\n"), 0644))
	require.NoError(t, os.WriteFile(apiTokensPath, []byte("[]"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(tempDir, ".env.tmp.123"), []byte("stale"), 0644))

	t.Setenv("PULSE_AUTH_CONFIG_DIR", tempDir)
	cw, err := NewConfigWatcher(&Config{ConfigPath: tempDir})
	require.NoError(t, err)
	cw.pollInterval = time.Hour

	require.NoError(t, cw.Start())
	defer cw.Stop()

	watched := cw.watcher.WatchList()
	assert.Contains(t, watched, envPath)
	assert.Contains(t, watched, apiTokensPath)
	assert.NotContains(t, watched, tempDir)
	assert.NotContains(t, watched, filepath.Join(tempDir, ".env.tmp.123"))
}

func TestConfigWatcher_ReloadConfig(t *testing.T) {
	// Setup
	tempDir := t.TempDir()
	envPath := filepath.Join(tempDir, ".env")

	// Ensure temp dir is used
	t.Setenv("PULSE_AUTH_CONFIG_DIR", tempDir)
	restoreEnvVarsForTest(t, "PULSE_AUTH_USER", "PULSE_AUTH_PASS")

	cfg := &Config{}
	cw, err := NewConfigWatcher(cfg)
	require.NoError(t, err)

	// Create .env content
	envContent := `PULSE_AUTH_USER="admin"
PULSE_AUTH_PASS="secret"`
	require.NoError(t, os.WriteFile(envPath, []byte(envContent), 0644))

	// Reload
	cw.reloadConfig()

	// Assert
	assert.Equal(t, "admin", cfg.AuthUser)
	assert.NotEqual(t, "secret", cfg.AuthPass)
	assert.True(t, IsPasswordHashed(cfg.AuthPass))

	// Test update
	envContentUpdated := `PULSE_AUTH_USER="newadmin"
PULSE_AUTH_PASS="newsecret"`
	require.NoError(t, os.WriteFile(envPath, []byte(envContentUpdated), 0644))

	cw.reloadConfig()

	assert.Equal(t, "newadmin", cfg.AuthUser)
	assert.NotEqual(t, "newsecret", cfg.AuthPass)
	assert.True(t, IsPasswordHashed(cfg.AuthPass))
}

func TestConfigWatcher_ReloadConfig_MockSettings(t *testing.T) {
	tempDir := t.TempDir()
	envPath := filepath.Join(tempDir, ".env")
	t.Setenv("PULSE_AUTH_CONFIG_DIR", tempDir)
	restoreEnvVarsForTest(t, "PULSE_MOCK_TEST", "PULSE_AUTH_USER", "PULSE_AUTH_PASS")

	cfg := &Config{}
	cw, err := NewConfigWatcher(cfg)
	require.NoError(t, err)

	var callbackCalled atomic.Bool
	cw.SetMockReloadCallback(func() {
		callbackCalled.Store(true)
	})

	require.NoError(t, os.WriteFile(envPath, []byte(`PULSE_MOCK_TEST="true"`), 0644))
	cw.reloadConfig()
	assert.Equal(t, "true", os.Getenv("PULSE_MOCK_TEST"))

	require.Eventually(t, func() bool { return callbackCalled.Load() }, 10*time.Second, 10*time.Millisecond)
}

func TestConfigWatcher_ReloadAPITokens(t *testing.T) {
	// Setup persistence
	tempDir := t.TempDir()
	p := NewConfigPersistence(tempDir)

	// Setup Watcher
	apiTokensPath := filepath.Join(tempDir, "api_tokens.json")
	cfg := &Config{}
	cw := &ConfigWatcher{
		config:        cfg,
		apiTokensPath: apiTokensPath,
		persistence:   p,
	}

	var callbackCalled atomic.Bool
	cw.SetAPITokenReloadCallback(func() {
		callbackCalled.Store(true)
	})

	// Create API tokens file via persistence to ensure format matches
	tokens := []APITokenRecord{
		{
			ID:        "123",
			Name:      "Test Token",
			Hash:      "hash123",
			Prefix:    "pulse_",
			Suffix:    "123",
			Scopes:    []string{"read"},
			CreatedAt: time.Now(),
		},
	}
	require.NoError(t, p.SaveAPITokens(tokens))

	// Reload
	cw.reloadAPITokens()

	// Assert
	Mu.Lock() // config fields might be accessed under lock in real usage, but here we just read
	assert.Len(t, cfg.APITokens, 1)
	if len(cfg.APITokens) > 0 {
		assert.Equal(t, "Test Token", cfg.APITokens[0].Name)
		assert.Equal(t, "default", cfg.APITokens[0].OrgID)
	}
	Mu.Unlock()

	persisted, err := p.LoadAPITokens()
	require.NoError(t, err)
	require.Len(t, persisted, 1)
	assert.Equal(t, "default", persisted[0].OrgID)

	// Wait for callback
	require.Eventually(t, func() bool { return callbackCalled.Load() }, 10*time.Second, 10*time.Millisecond)
}

func TestConfigWatcher_ReloadAPITokensDoesNotOverwriteConcurrentMutation(t *testing.T) {
	oldTokens := []APITokenRecord{{
		ID:        "token-1",
		Name:      "Old name",
		Hash:      "hash-1",
		Scopes:    []string{ScopeWildcard},
		OrgID:     "default",
		CreatedAt: time.Now().UTC(),
	}}

	for _, tt := range []struct {
		name      string
		newTokens []APITokenRecord
	}{
		{
			name: "rename",
			newTokens: []APITokenRecord{{
				ID:        "token-1",
				Name:      "Renamed token",
				Hash:      "hash-1",
				Scopes:    []string{ScopeWildcard},
				OrgID:     "default",
				CreatedAt: oldTokens[0].CreatedAt,
			}},
		},
		{name: "revoke", newTokens: []APITokenRecord{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tempDir := t.TempDir()
			watcherPersistence := NewConfigPersistence(tempDir)
			require.NoError(t, watcherPersistence.SaveAPITokens(oldTokens))
			writerPersistence := NewConfigPersistence(tempDir)
			cfg := &Config{APITokens: append([]APITokenRecord(nil), oldTokens...)}
			readFS := &blockingTokenReadFileSystem{
				FileSystem:  watcherPersistence.fs,
				target:      watcherPersistence.apiTokensFile,
				readStarted: make(chan struct{}),
				releaseRead: make(chan struct{}),
			}
			watcherPersistence.fs = readFS
			cw := &ConfigWatcher{
				config:        cfg,
				apiTokensPath: watcherPersistence.apiTokensFile,
				persistence:   watcherPersistence,
				stopChan:      make(chan struct{}),
			}

			reloadDone := make(chan struct{})
			go func() {
				cw.reloadAPITokens()
				close(reloadDone)
			}()
			<-readFS.readStarted

			writerLocked := make(chan struct{})
			writerDone := make(chan error, 1)
			go func() {
				Mu.Lock()
				close(writerLocked)
				cfg.APITokens = append([]APITokenRecord(nil), tt.newTokens...)
				err := writerPersistence.SaveAPITokens(cfg.APITokens)
				Mu.Unlock()
				writerDone <- err
			}()

			// On the regressed implementation the writer acquires Mu while the watcher
			// is holding an old disk snapshot. On the fixed implementation it remains
			// queued until that snapshot has been applied, so its newer mutation wins.
			select {
			case <-writerLocked:
			case <-time.After(100 * time.Millisecond):
			}
			close(readFS.releaseRead)

			require.NoError(t, <-writerDone)
			<-reloadDone

			Mu.RLock()
			runtimeTokens := append([]APITokenRecord(nil), cfg.APITokens...)
			Mu.RUnlock()
			require.Len(t, runtimeTokens, len(tt.newTokens))
			if len(tt.newTokens) > 0 {
				assert.Equal(t, tt.newTokens, runtimeTokens)
			}

			persisted, err := writerPersistence.LoadAPITokens()
			require.NoError(t, err)
			require.Len(t, persisted, len(tt.newTokens))
			if len(tt.newTokens) > 0 {
				assert.Equal(t, tt.newTokens, persisted)
			}
		})
	}
}

func TestConfigWatcher_CalculateFileHash_Error(t *testing.T) {
	t.Parallel()
	cw := &ConfigWatcher{}
	_, err := cw.calculateFileHash("/non/existent/file")
	assert.Error(t, err)
}

func TestConfigWatcher_StartStop(t *testing.T) {
	tempDir := t.TempDir()
	envPath := filepath.Join(tempDir, ".env")
	require.NoError(t, os.WriteFile(envPath, []byte(""), 0644))

	t.Setenv("PULSE_AUTH_CONFIG_DIR", tempDir)

	cfg := &Config{}
	cw, err := NewConfigWatcher(cfg)
	require.NoError(t, err)

	// Start
	err = cw.Start()
	require.NoError(t, err)

	// Stop
	cw.Stop()

	// Verify stop channel closed
	select {
	case <-cw.stopChan:
		// Closed
	default:
		t.Error("Stop channel should be closed")
	}
}

func TestConfigWatcher_PollForChanges(t *testing.T) {
	// Setup
	tempDir := t.TempDir()
	envPath := filepath.Join(tempDir, ".env")
	apiTokensPath := filepath.Join(tempDir, "api_tokens.json")

	// Create initial files
	require.NoError(t, os.WriteFile(envPath, []byte("PULSE_AUTH_USER=\"initial\"\nPULSE_MOCK_TEST=\"1\""), 0644))
	require.NoError(t, os.WriteFile(apiTokensPath, []byte("[]"), 0644))

	// Ensure temp dir is used
	t.Setenv("PULSE_AUTH_CONFIG_DIR", tempDir)
	restoreEnvVarsForTest(t, "PULSE_MOCK_TEST", "PULSE_AUTH_USER", "PULSE_AUTH_PASS")

	cfg := &Config{}
	cw, err := NewConfigWatcher(cfg)
	require.NoError(t, err)
	cw.reloadAPITokens() // Seed the successful content snapshot before callbacks.

	// Set short poll interval
	cw.pollInterval = 10 * time.Millisecond

	// Hook up callbacks
	var mockCalled atomic.Bool
	var tokenCalled atomic.Bool

	cw.SetMockReloadCallback(func() { mockCalled.Store(true) })
	cw.SetAPITokenReloadCallback(func() { tokenCalled.Store(true) })

	require.NotNil(t, cw.persistence)

	// Run pollForChanges in background
	cw.wg.Add(1)
	go func() {
		defer cw.wg.Done()
		cw.pollForChanges()
	}()
	defer cw.Stop()

	// 1. Update .env
	require.NoError(t, os.WriteFile(envPath, []byte(`PULSE_AUTH_USER="updated"`), 0644))
	// Avoid relying on filesystem timestamp granularity.
	future := time.Now().Add(2 * time.Second)
	require.NoError(t, os.Chtimes(envPath, future, future))

	require.Eventually(t, func() bool {
		Mu.RLock()
		defer Mu.RUnlock()
		return cfg.AuthUser == "updated"
	}, 10*time.Second, 10*time.Millisecond)

	// 2. Update .env mock settings
	require.NoError(t, os.WriteFile(envPath, []byte("PULSE_AUTH_USER=\"updated\"\nPULSE_MOCK_TEST=\"2\""), 0644))
	future = future.Add(2 * time.Second)
	require.NoError(t, os.Chtimes(envPath, future, future))

	require.Eventually(t, func() bool { return mockCalled.Load() }, 10*time.Second, 10*time.Millisecond)
	assert.Equal(t, "2", os.Getenv("PULSE_MOCK_TEST"))

	// 3. Update api_tokens.json
	// Write valid JSON
	// Write to the watcher-owned persistence so reload reads the same installation scope.
	tokens := []APITokenRecord{{ID: "new", Hash: "hash", Name: "New"}}
	require.NoError(t, cw.persistence.SaveAPITokens(tokens))
	future = future.Add(2 * time.Second)
	require.NoError(t, os.Chtimes(apiTokensPath, future, future))

	// A canonical migration can produce an earlier reconciliation callback.
	// Wait for the intended inventory, not just any notification.
	require.Eventually(t, func() bool {
		Mu.RLock()
		defer Mu.RUnlock()
		return tokenCalled.Load() && len(cfg.APITokens) == 1 && cfg.APITokens[0].ID == "new"
	}, 10*time.Second, 10*time.Millisecond)

	Mu.RLock()
	defer Mu.RUnlock()
	assert.Len(t, cfg.APITokens, 1)
}

func TestConfigWatcher_ReloadConfig_APITokensIgnored(t *testing.T) {
	tempDir := t.TempDir()
	envPath := filepath.Join(tempDir, ".env")
	// Ensure temp dir is used
	t.Setenv("PULSE_AUTH_CONFIG_DIR", tempDir)
	restoreEnvVarsForTest(t, "PULSE_AUTH_USER", "PULSE_AUTH_PASS")

	cfg := &Config{
		APITokens: []APITokenRecord{{ID: "id", Hash: "hash"}},
	}
	cw, err := NewConfigWatcher(cfg)
	require.NoError(t, err)

	// API_TOKEN/API_TOKENS are ignored by watcher reloads in strict v6 mode.
	envContent := `API_TOKEN="token1"
API_TOKENS="token2,token3"`
	require.NoError(t, os.WriteFile(envPath, []byte(envContent), 0644))

	cw.reloadConfig()

	assert.Len(t, cfg.APITokens, 1)
	assert.Equal(t, "hash", cfg.APITokens[0].Hash)
}

func TestConfigWatcher_ReloadConfig_Auth(t *testing.T) {
	tempDir := t.TempDir()
	envPath := filepath.Join(tempDir, ".env")
	t.Setenv("PULSE_AUTH_CONFIG_DIR", tempDir)
	restoreEnvVarsForTest(t, "PULSE_AUTH_USER", "PULSE_AUTH_PASS")

	cfg := &Config{
		AuthUser: "oldUser",
	}
	cw, err := NewConfigWatcher(cfg)
	require.NoError(t, err)

	oldPass, err := hashPasswordFn("oldPass")
	require.NoError(t, err)
	cfg.AuthPass = oldPass

	// Update auth
	envContent := `PULSE_AUTH_USER="newUser"
PULSE_AUTH_PASS="newPass"`
	require.NoError(t, os.WriteFile(envPath, []byte(envContent), 0644))

	cw.reloadConfig()

	assert.Equal(t, "newUser", cfg.AuthUser)
	assert.NotEqual(t, "newPass", cfg.AuthPass)
	assert.True(t, IsPasswordHashed(cfg.AuthPass))

	// Remove auth
	require.NoError(t, os.WriteFile(envPath, []byte(""), 0644))
	cw.reloadConfig()

	assert.Equal(t, "", cfg.AuthUser)
	assert.Equal(t, "", cfg.AuthPass)
}

func TestConfigWatcher_ReloadConfig_HashFailureKeepsExistingPassword(t *testing.T) {
	tempDir := t.TempDir()
	envPath := filepath.Join(tempDir, ".env")
	t.Setenv("PULSE_AUTH_CONFIG_DIR", tempDir)
	restoreEnvVarsForTest(t, "PULSE_AUTH_USER", "PULSE_AUTH_PASS")

	existingPass, err := hashPasswordFn("existingPass")
	require.NoError(t, err)

	cfg := &Config{
		AuthUser: "admin",
		AuthPass: existingPass,
	}
	cw, err := NewConfigWatcher(cfg)
	require.NoError(t, err)

	originalHashPasswordFn := hashPasswordFn
	hashPasswordFn = func(string) (string, error) {
		return "", errors.New("boom")
	}
	t.Cleanup(func() {
		hashPasswordFn = originalHashPasswordFn
	})

	envContent := `PULSE_AUTH_USER="admin"
PULSE_AUTH_PASS="newPass"`
	require.NoError(t, os.WriteFile(envPath, []byte(envContent), 0644))

	cw.reloadConfig()

	assert.Equal(t, existingPass, cfg.AuthPass)
}

func TestConfigWatcher_ReloadConfig_Manual(t *testing.T) {
	tempDir := t.TempDir()
	envPath := filepath.Join(tempDir, ".env")
	t.Setenv("PULSE_AUTH_CONFIG_DIR", tempDir)
	restoreEnvVarsForTest(t, "PULSE_AUTH_USER", "PULSE_AUTH_PASS")
	require.NoError(t, os.WriteFile(envPath, []byte(`PULSE_AUTH_USER="initial"`), 0644))

	cfg := &Config{}
	cw, err := NewConfigWatcher(cfg)
	require.NoError(t, err)

	// Update file
	require.NoError(t, os.WriteFile(envPath, []byte(`PULSE_AUTH_USER="manual"`), 0644))

	// Manual Trigger
	cw.ReloadConfig()

	assert.Equal(t, "manual", cfg.AuthUser)
}

func TestConfigWatcher_ReloadConfig_RemovesMockSetting(t *testing.T) {
	tempDir := t.TempDir()
	envPath := filepath.Join(tempDir, ".env")
	t.Setenv("PULSE_AUTH_CONFIG_DIR", tempDir)
	restoreEnvVarsForTest(t, "PULSE_MOCK_TEST", "PULSE_AUTH_USER", "PULSE_AUTH_PASS")

	cfg := &Config{}
	cw, err := NewConfigWatcher(cfg)
	require.NoError(t, err)

	require.NoError(t, os.WriteFile(envPath, []byte(`PULSE_MOCK_TEST="base"`), 0644))
	cw.reloadConfig()
	require.Equal(t, "base", os.Getenv("PULSE_MOCK_TEST"))

	require.NoError(t, os.WriteFile(envPath, []byte(""), 0644))
	cw.reloadConfig()
	assert.Equal(t, "", os.Getenv("PULSE_MOCK_TEST"))
}

func TestConfigWatcher_ReloadConfig_MissingEnvPreservesProcessMockSetting(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("PULSE_AUTH_CONFIG_DIR", tempDir)
	t.Setenv("PULSE_MOCK_TEST", "deployment-owned")
	restoreEnvVarsForTest(t, "PULSE_AUTH_USER", "PULSE_AUTH_PASS")

	cw, err := NewConfigWatcher(&Config{})
	require.NoError(t, err)

	cw.reloadConfig()
	assert.Equal(t, "deployment-owned", os.Getenv("PULSE_MOCK_TEST"))
}

func TestConfigWatcher_ReloadConfig_RestoresProcessMockSettingAfterFileOverride(t *testing.T) {
	tempDir := t.TempDir()
	envPath := filepath.Join(tempDir, ".env")
	t.Setenv("PULSE_AUTH_CONFIG_DIR", tempDir)
	t.Setenv("PULSE_MOCK_TEST", "deployment-owned")
	restoreEnvVarsForTest(t, "PULSE_AUTH_USER", "PULSE_AUTH_PASS")

	cw, err := NewConfigWatcher(&Config{})
	require.NoError(t, err)

	require.NoError(t, os.WriteFile(envPath, []byte(`PULSE_MOCK_TEST="file-owned"`), 0644))
	cw.reloadConfig()
	require.Equal(t, "file-owned", os.Getenv("PULSE_MOCK_TEST"))

	require.NoError(t, os.WriteFile(envPath, []byte(""), 0644))
	cw.reloadConfig()
	assert.Equal(t, "deployment-owned", os.Getenv("PULSE_MOCK_TEST"))
}

func TestConfigWatcher_ReloadAPITokens_Retries(t *testing.T) {
	t.Parallel()
	tempDir := t.TempDir()
	p := NewConfigPersistence(tempDir)

	apiTokensPath := filepath.Join(tempDir, "api_tokens.json")
	require.NoError(t, os.WriteFile(apiTokensPath, []byte("{invalid-json"), 0644))

	cfg := &Config{}
	cw := &ConfigWatcher{
		config:        cfg,
		apiTokensPath: apiTokensPath,
		persistence:   p,
	}

	// Should attempt retries and log errors but continue
	cw.reloadAPITokens()
}

// A failed disk observation is not a saved revocation. In particular, both
// truncate-in-place and remove/replace writes have incomplete intermediate
// states; neither may publish an empty live inventory or rebuild bindings.
func TestConfigWatcher_ReloadAPITokensPreservesIncompleteInventory(t *testing.T) {
	t.Parallel()
	const raw = "synthetic-retained-monitoring-bearer"
	for _, state := range []string{"blank", "missing", "missing-directory", "whitespace", "malformed", "encrypted-blank", "encrypted-whitespace"} {
		t.Run(state, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "saved")
			p := NewConfigPersistence(dir)
			past := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
			saved := []APITokenRecord{
				{ID: "scoped-live", Hash: auth.HashAPIToken(raw), Name: "Night monitoring", Scopes: []string{ScopeMonitoringRead}, OrgID: "client-a", CreatedAt: past, Metadata: map[string]string{"owner_user_id": "alice"}},
				{ID: "expired-unrelated", Hash: auth.HashAPIToken("synthetic-expired-bearer"), Name: "Expired", Scopes: []string{ScopeSettingsRead}, OrgID: "client-b", CreatedAt: past, ExpiresAt: &past},
			}
			require.NoError(t, p.SaveAPITokens(saved))
			loaded, err := p.LoadAPITokens()
			require.NoError(t, err)
			original, err := os.ReadFile(p.apiTokensFile)
			require.NoError(t, err)
			cfg := &Config{APITokens: loaded}
			callbacks := make(chan struct{}, 4)
			cw := &ConfigWatcher{config: cfg, persistence: p, apiTokensPath: p.apiTokensFile, stopChan: make(chan struct{})}
			cw.SetAPITokenReloadCallback(func() { callbacks <- struct{}{} })
			var incomplete []byte
			switch state {
			case "blank":
				incomplete = []byte{}
			case "missing":
				require.NoError(t, os.Remove(p.apiTokensFile))
			case "missing-directory":
				require.NoError(t, os.Rename(dir, dir+"-retained"))
			case "whitespace":
				incomplete = []byte(" \t\n")
			case "malformed":
				incomplete = []byte("[")
			case "encrypted-blank", "encrypted-whitespace":
				require.NotNil(t, p.crypto)
				plain := []byte{}
				if state == "encrypted-whitespace" {
					plain = []byte(" \t\n")
				}
				incomplete, err = p.crypto.Encrypt(plain)
				require.NoError(t, err)
			}
			if incomplete != nil {
				require.NoError(t, os.WriteFile(p.apiTokensFile, incomplete, 0600))
			}
			before, readErr := os.ReadFile(p.apiTokensFile)
			infoBefore, statErr := os.Stat(p.apiTokensFile)
			cw.reloadAPITokens()
			require.Equal(t, loaded, cfg.APITokens, "failed observation replaced saved token IDs, scopes, expiry, owner or organization")
			require.True(t, cfg.HasAPITokens(), "incomplete inventory disabled token-only authentication")
			require.True(t, cfg.IsValidAPIToken(raw))
			require.False(t, cfg.IsValidAPIToken("synthetic-expired-bearer"))
			require.False(t, cfg.IsValidAPIToken("unissued-synthetic-bearer"))
			select {
			case <-callbacks:
				t.Fatal("incomplete inventory published a binding rebuild")
			case <-time.After(20 * time.Millisecond):
			}
			after, afterErr := os.ReadFile(p.apiTokensFile)
			if os.IsNotExist(readErr) {
				require.True(t, os.IsNotExist(afterErr), "reload created replacement storage")
			} else {
				require.NoError(t, readErr)
				require.NoError(t, afterErr)
				require.Equal(t, before, after, "reload rewrote incomplete storage")
				require.NoError(t, statErr)
				infoAfter, err := os.Stat(p.apiTokensFile)
				require.NoError(t, err)
				require.True(t, os.SameFile(infoBefore, infoAfter))
				require.Equal(t, infoBefore.Mode(), infoAfter.Mode())
				require.Equal(t, infoBefore.ModTime(), infoAfter.ModTime())
			}
			if state == "missing-directory" {
				require.NoError(t, os.Rename(dir+"-retained", dir))
			}
			require.NoError(t, os.WriteFile(p.apiTokensFile, original, 0600))
			cw.reloadAPITokens()
			require.Equal(t, loaded, cfg.APITokens)
			select {
			case <-callbacks:
			case <-time.After(time.Second):
				t.Fatal("restored exact inventory did not rebuild bindings")
			}
			// A later durable, explicit empty array is still a real revocation. Never
			// keep the previously accepted bearer just because it was once retained.
			require.NoError(t, p.SaveAPITokens(nil))
			cw.reloadAPITokens()
			require.Empty(t, cfg.APITokens)
			require.False(t, cfg.HasAPITokens())
			require.False(t, cfg.IsValidAPIToken(raw))
			select {
			case <-callbacks:
			case <-time.After(time.Second):
				t.Fatal("explicit empty inventory did not rebuild bindings")
			}
		})
	}
}

func TestConfigWatcher_ReloadAPITokensAcceptsCompleteEmptyInventories(t *testing.T) {
	t.Parallel()
	for _, payload := range []string{"[]", " \n[]\t", "null"} {
		t.Run(payload, func(t *testing.T) {
			p := NewConfigPersistence(t.TempDir())
			cfg := &Config{APITokens: []APITokenRecord{{ID: "old", Hash: auth.HashAPIToken("synthetic-old"), Scopes: []string{ScopeMonitoringRead}, OrgID: "default"}}}
			require.NoError(t, os.WriteFile(p.apiTokensFile, []byte(payload), 0600))
			callbacks := make(chan struct{}, 1)
			cw := &ConfigWatcher{config: cfg, persistence: p, stopChan: make(chan struct{})}
			cw.SetAPITokenReloadCallback(func() { callbacks <- struct{}{} })
			cw.reloadAPITokens()
			require.Empty(t, cfg.APITokens)
			require.False(t, cfg.IsValidAPIToken("synthetic-old"))
			select {
			case <-callbacks:
			case <-time.After(time.Second):
				t.Fatal("explicit empty inventory did not publish")
			}
		})
	}
}
