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

type retryFaultTokenFileSystem struct {
	FileSystem
	target          string
	failUntil       int32
	reads           atomic.Int32
	attempt1Failed  chan struct{}
	attempt2Started chan struct{}
	once1           sync.Once
	once2           sync.Once
}

func (fs *retryFaultTokenFileSystem) ReadFile(name string) ([]byte, error) {
	if name == fs.target {
		n := fs.reads.Add(1)
		if n == 2 && fs.attempt2Started != nil {
			fs.once2.Do(func() { close(fs.attempt2Started) })
		}
		if n <= fs.failUntil {
			if n == 1 && fs.attempt1Failed != nil {
				fs.once1.Do(func() { close(fs.attempt1Failed) })
			}
			return nil, errors.New("transient api tokens snapshot read failure")
		}
	}
	return fs.FileSystem.ReadFile(name)
}

func TestConfigWatcher_ReloadConfigHashesPasswordOutsideSharedLocks(t *testing.T) {
	tempDir := t.TempDir()
	envPath := filepath.Join(tempDir, ".env")
	t.Setenv("PULSE_AUTH_CONFIG_DIR", tempDir)
	restoreEnvVarsForTest(t, "PULSE_AUTH_USER", "PULSE_AUTH_PASS")

	expectedHash, err := hashPasswordFn("synthetic-slow-hash-password")
	require.NoError(t, err)

	require.NoError(t, os.WriteFile(envPath, []byte("PULSE_AUTH_USER=updated-admin\nPULSE_AUTH_PASS=synthetic-slow-hash-password\n"), 0o600))

	cfg := &Config{
		AuthUser: "initial-admin",
		AuthPass: "$2a$10$aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	}
	cw, err := NewConfigWatcher(cfg)
	require.NoError(t, err)
	t.Cleanup(cw.Stop)

	hashStarted := make(chan struct{})
	releaseHash := make(chan struct{})
	origHashPasswordFn := hashPasswordFn
	hashPasswordFn = func(password string) (string, error) {
		if password != "synthetic-slow-hash-password" {
			return origHashPasswordFn(password)
		}
		close(hashStarted)
		<-releaseHash
		return expectedHash, nil
	}
	t.Cleanup(func() {
		hashPasswordFn = origHashPasswordFn
	})

	reloadDone := make(chan struct{})
	go func() {
		defer close(reloadDone)
		cw.reloadConfig()
	}()

	select {
	case <-hashStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("reloadConfig did not reach password hasher")
	}

	// Shared runtime locks must remain free while password hashing runs.
	require.True(t, cw.mu.TryLock(), "reloadConfig held cw.mu across password hashing")
	cw.mu.Unlock()
	require.True(t, Mu.TryLock(), "reloadConfig held config.Mu across password hashing")
	Mu.Unlock()

	// authEnvMu must remain held across reading .env and publishing the snapshot
	// so concurrent .env writers stay ordered behind this reload.
	envLockAcquired := make(chan struct{})
	envLockDone := make(chan struct{})
	go func() {
		defer close(envLockDone)
		unlock := LockAuthEnvFile(envPath)
		close(envLockAcquired)
		unlock()
	}()
	select {
	case <-envLockAcquired:
		t.Fatal("reloadConfig released authEnvMu before finishing password hashing and publication")
	case <-time.After(40 * time.Millisecond):
	}

	close(releaseHash)

	select {
	case <-reloadDone:
	case <-time.After(2 * time.Second):
		t.Fatal("reloadConfig did not finish after releasing password hasher")
	}
	select {
	case <-envLockDone:
	case <-time.After(2 * time.Second):
		t.Fatal("authEnvMu was not released after reloadConfig finished")
	}

	Mu.RLock()
	assert.Equal(t, "updated-admin", cfg.AuthUser)
	assert.Equal(t, expectedHash, cfg.AuthPass)
	Mu.RUnlock()
}

func TestConfigWatcher_ReloadConfigHashErrorOutsideSharedLocksPreservesPassword(t *testing.T) {
	tempDir := t.TempDir()
	envPath := filepath.Join(tempDir, ".env")
	t.Setenv("PULSE_AUTH_CONFIG_DIR", tempDir)
	restoreEnvVarsForTest(t, "PULSE_AUTH_USER", "PULSE_AUTH_PASS")

	existingHash, err := hashPasswordFn("existing-password")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(envPath, []byte("PULSE_AUTH_USER=renamed-admin\nPULSE_AUTH_PASS=broken-plaintext\n"), 0o600))

	cfg := &Config{
		AuthUser: "initial-admin",
		AuthPass: existingHash,
	}
	cw, err := NewConfigWatcher(cfg)
	require.NoError(t, err)
	t.Cleanup(cw.Stop)

	hashStarted := make(chan struct{})
	releaseHash := make(chan struct{})
	origHashPasswordFn := hashPasswordFn
	hashPasswordFn = func(string) (string, error) {
		close(hashStarted)
		<-releaseHash
		return "", errors.New("synthetic hash failure")
	}
	t.Cleanup(func() {
		hashPasswordFn = origHashPasswordFn
	})

	reloadDone := make(chan struct{})
	go func() {
		defer close(reloadDone)
		cw.reloadConfig()
	}()

	select {
	case <-hashStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("reloadConfig did not reach password hasher")
	}

	require.True(t, cw.mu.TryLock(), "reloadConfig held cw.mu across failing password hashing")
	cw.mu.Unlock()
	require.True(t, Mu.TryLock(), "reloadConfig held config.Mu across failing password hashing")
	Mu.Unlock()

	close(releaseHash)

	select {
	case <-reloadDone:
	case <-time.After(2 * time.Second):
		t.Fatal("reloadConfig did not finish after hash failure")
	}

	Mu.RLock()
	assert.Equal(t, "renamed-admin", cfg.AuthUser)
	assert.Equal(t, existingHash, cfg.AuthPass)
	Mu.RUnlock()
}

func TestConfigWatcher_ReloadAPITokensReleasesLocksDuringRetryBackoff(t *testing.T) {
	tempDir := t.TempDir()
	p := NewConfigPersistence(tempDir)
	const rawToken = "synthetic-retry-backoff-token"
	saved := []APITokenRecord{
		{
			ID:        "reloaded-token",
			Name:      "Reloaded After Retry",
			Hash:      auth.HashAPIToken(rawToken),
			Scopes:    []string{ScopeMonitoringRead},
			OrgID:     "default",
			CreatedAt: time.Now().UTC(),
		},
	}
	require.NoError(t, p.SaveAPITokens(saved))

	fs := &retryFaultTokenFileSystem{
		FileSystem:      p.fs,
		target:          p.apiTokensFile,
		failUntil:       1,
		attempt1Failed:  make(chan struct{}),
		attempt2Started: make(chan struct{}),
	}
	p.fs = fs

	cfg := &Config{}
	cw := &ConfigWatcher{
		config:              cfg,
		apiTokensPath:       p.apiTokensFile,
		persistence:         p,
		stopChan:            make(chan struct{}),
		apiTokensRetryDelay: 250 * time.Millisecond,
	}
	t.Cleanup(cw.Stop)

	callbackFired := make(chan struct{}, 1)
	cw.SetAPITokenReloadCallback(func() {
		select {
		case callbackFired <- struct{}{}:
		default:
		}
	})

	reloadDone := make(chan struct{})
	go func() {
		defer close(reloadDone)
		cw.reloadAPITokens()
	}()

	select {
	case <-fs.attempt1Failed:
	case <-time.After(2 * time.Second):
		t.Fatal("attempt 1 did not run")
	}

	// Acquire both watcher and config locks during retry backoff. If reloadAPITokens
	// held either lock across waitForDuration, this would block until attempt 2 and
	// the entire reload had already completed.
	cw.mu.Lock()
	Mu.Lock()
	select {
	case <-fs.attempt2Started:
		Mu.Unlock()
		cw.mu.Unlock()
		t.Fatal("attempt 2 started before cw.mu and config.Mu were released during retry backoff")
	case <-reloadDone:
		Mu.Unlock()
		cw.mu.Unlock()
		t.Fatal("reloadAPITokens completed before cw.mu and config.Mu were released during retry backoff")
	default:
	}
	Mu.Unlock()
	cw.mu.Unlock()

	select {
	case <-reloadDone:
	case <-time.After(2 * time.Second):
		t.Fatal("reloadAPITokens did not complete after retry backoff")
	}

	require.Equal(t, int32(2), fs.reads.Load())
	Mu.RLock()
	require.Len(t, cfg.APITokens, 1)
	assert.Equal(t, "reloaded-token", cfg.APITokens[0].ID)
	assert.True(t, cfg.IsValidAPIToken(rawToken))
	Mu.RUnlock()

	select {
	case <-callbackFired:
	case <-time.After(2 * time.Second):
		t.Fatal("API token reload callback did not fire after retry recovery")
	}
}

func TestConfigWatcher_ReloadAPITokensRechecksRootImportStateOnRetry(t *testing.T) {
	for _, mode := range []string{"in-flight", "rollback-failed"} {
		t.Run(mode, func(t *testing.T) {
			tempDir := t.TempDir()
			p := NewConfigPersistence(tempDir)
			const existingRaw = "synthetic-existing-token"
			const diskRaw = "synthetic-disk-token"

			require.NoError(t, p.SaveAPITokens([]APITokenRecord{
				{
					ID:        "disk-token",
					Name:      "Disk Token",
					Hash:      auth.HashAPIToken(diskRaw),
					Scopes:    []string{ScopeMonitoringRead},
					OrgID:     "default",
					CreatedAt: time.Now().UTC(),
				},
			}))

			fs := &retryFaultTokenFileSystem{
				FileSystem:      p.fs,
				target:          p.apiTokensFile,
				failUntil:       1,
				attempt1Failed:  make(chan struct{}),
				attempt2Started: make(chan struct{}),
			}
			p.fs = fs

			existing := []APITokenRecord{
				{
					ID:        "existing-token",
					Name:      "Existing Token",
					Hash:      auth.HashAPIToken(existingRaw),
					Scopes:    []string{ScopeMonitoringRead},
					OrgID:     "default",
					CreatedAt: time.Now().UTC(),
				},
			}
			cfg := &Config{APITokens: append([]APITokenRecord(nil), existing...)}
			cw := &ConfigWatcher{
				config:              cfg,
				apiTokensPath:       p.apiTokensFile,
				persistence:         p,
				stopChan:            make(chan struct{}),
				apiTokensRetryDelay: 250 * time.Millisecond,
			}
			t.Cleanup(cw.Stop)

			var callbacks atomic.Int32
			cw.SetAPITokenReloadCallback(func() { callbacks.Add(1) })

			reloadDone := make(chan struct{})
			go func() {
				defer close(reloadDone)
				cw.reloadAPITokens()
			}()

			select {
			case <-fs.attempt1Failed:
			case <-time.After(2 * time.Second):
				t.Fatal("attempt 1 did not run")
			}

			// Wait until attempt 1 has released cw.mu and config.Mu before entering
			// backoff, then activate the root-import fence before attempt 2 runs.
			cw.mu.Lock()
			Mu.Lock()
			select {
			case <-fs.attempt2Started:
				Mu.Unlock()
				cw.mu.Unlock()
				t.Fatal("attempt 2 started before retry backoff")
			default:
			}
			Mu.Unlock()
			cw.mu.Unlock()

			gen, _, _, err := p.beginRootTokensImportPublication()
			require.NoError(t, err)
			t.Cleanup(func() {
				_ = p.completeRootTokensImportPublication(gen)
			})
			if mode == "rollback-failed" {
				p.markRootTokensImportRollbackFailed(gen)
			}

			select {
			case <-reloadDone:
			case <-time.After(2 * time.Second):
				t.Fatal("reloadAPITokens did not stop after root import state changed")
			}

			assert.Equal(t, int32(1), fs.reads.Load(), "attempt 2 should have stopped at RootTokensImportState check before reading disk")
			assert.Zero(t, callbacks.Load())
			Mu.RLock()
			assert.Equal(t, existing, cfg.APITokens)
			assert.True(t, cfg.IsValidAPIToken(existingRaw))
			assert.False(t, cfg.IsValidAPIToken(diskRaw))
			Mu.RUnlock()
		})
	}
}

func TestConfigWatcher_ReloadAPITokensStopDuringRetryBackoff(t *testing.T) {
	tempDir := t.TempDir()
	p := NewConfigPersistence(tempDir)
	require.NoError(t, p.SaveAPITokens([]APITokenRecord{}))

	fs := &retryFaultTokenFileSystem{
		FileSystem:     p.fs,
		target:         p.apiTokensFile,
		failUntil:      3,
		attempt1Failed: make(chan struct{}),
	}
	p.fs = fs

	existing := []APITokenRecord{
		{
			ID:        "retained-token",
			Name:      "Retained",
			Hash:      auth.HashAPIToken("synthetic-retained-stop-token"),
			Scopes:    []string{ScopeMonitoringRead},
			OrgID:     "default",
			CreatedAt: time.Now().UTC(),
		},
	}
	cfg := &Config{APITokens: append([]APITokenRecord(nil), existing...)}
	cw := &ConfigWatcher{
		config:              cfg,
		apiTokensPath:       p.apiTokensFile,
		persistence:         p,
		stopChan:            make(chan struct{}),
		apiTokensRetryDelay: 5 * time.Second,
	}

	reloadDone := make(chan struct{})
	go func() {
		defer close(reloadDone)
		cw.reloadAPITokens()
	}()

	select {
	case <-fs.attempt1Failed:
	case <-time.After(2 * time.Second):
		t.Fatal("attempt 1 did not run")
	}

	cw.mu.Lock()
	Mu.Lock()
	Mu.Unlock()
	cw.mu.Unlock()

	cw.Stop()

	select {
	case <-reloadDone:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("reloadAPITokens did not return promptly when stopped during retry backoff")
	}

	assert.Equal(t, int32(1), fs.reads.Load())
	Mu.RLock()
	assert.Equal(t, existing, cfg.APITokens)
	Mu.RUnlock()
}
