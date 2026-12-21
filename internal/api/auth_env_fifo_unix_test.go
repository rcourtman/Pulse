//go:build unix

package api

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// Round 46 Medium #6: A FIFO at .env must fail closed immediately without
// blocking updateAuthEnvFile.
func TestRound46_UpdateAuthEnvFileRejectsFIFOWithoutBlocking(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	if err := syscall.Mkfifo(envPath, 0600); err != nil {
		t.Fatalf("Mkfifo: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := updateAuthEnvFile(dir, dir, func(existing []byte, exists bool) ([]byte, error) {
			return existing, nil
		})
		done <- err
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected error reading FIFO .env, got nil")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("updateAuthEnvFile blocked on FIFO .env")
	}
}
