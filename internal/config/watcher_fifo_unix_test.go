//go:build unix

package config

import (
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"
)

// Round 47 Medium #7: ConfigWatcher must reject a FIFO at .env in both
// calculateFileHash and reloadConfig without blocking or holding authEnvMu.
func TestRound47_ConfigWatcherRejectsFIFOWithoutBlocking(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	if err := syscall.Mkfifo(envPath, 0600); err != nil {
		t.Fatalf("Mkfifo: %v", err)
	}

	cw := &ConfigWatcher{
		config:  &Config{DataPath: dir, ConfigPath: dir},
		envPath: envPath,
	}

	hashDone := make(chan error, 1)
	go func() {
		_, err := cw.calculateFileHash(envPath)
		hashDone <- err
	}()
	select {
	case err := <-hashDone:
		if err == nil {
			t.Fatal("expected error hashing FIFO .env, got nil")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ConfigWatcher.calculateFileHash blocked on FIFO .env")
	}

	reloadDone := make(chan struct{})
	go func() {
		cw.reloadConfig()
		close(reloadDone)
	}()
	select {
	case <-reloadDone:
	case <-time.After(2 * time.Second):
		t.Fatal("ConfigWatcher.reloadConfig blocked on FIFO .env")
	}
}

func TestRound48_M4_M5_NewConfigWatcherAndUpdateEnvFileDoNotBlockOnFIFOAndSyncFingerprint(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	if err := syscall.Mkfifo(envPath, 0600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}

	// Medium #4a: NewConfigWatcher constructor must not block on FIFO .env.
	ctorDone := make(chan *ConfigWatcher, 1)
	go func() {
		cw, _ := NewConfigWatcher(&Config{ConfigPath: dir, DataPath: dir})
		ctorDone <- cw
	}()
	select {
	case cw := <-ctorDone:
		if cw != nil {
			cw.Stop()
		}
	case <-time.After(2 * time.Second):
		t.Fatal("NewConfigWatcher blocked on FIFO .env")
	}

	// Medium #4b: ConfigPersistence.updateEnvFile must not block on FIFO .env.
	p := NewConfigPersistence(dir)
	updDone := make(chan error, 1)
	go func() {
		updDone <- p.updateEnvFile(envPath, SystemSettings{})
	}()
	select {
	case err := <-updDone:
		if err == nil {
			t.Fatal("expected error from updateEnvFile on FIFO .env, got nil")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ConfigPersistence.updateEnvFile blocked on FIFO .env")
	}

	// Medium #5: Concurrent recordEnvFingerprintIfChanged and recordEnvModTime are race-free.
	cw := &ConfigWatcher{envPath: filepath.Join(t.TempDir(), ".env")}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			base := time.Now().UTC()
			for j := 0; j < 50; j++ {
				cw.recordEnvFingerprintIfChanged("hash-a", base.Add(time.Duration(j)*time.Millisecond))
				cw.recordEnvModTime(base.Add(time.Duration(j+id) * time.Millisecond))
			}
		}(i)
	}
	wg.Wait()
}
