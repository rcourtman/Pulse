//go:build !windows

package config

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The control plane saves organizations in directories a workspace controls.
func TestLockOrganizationDirectoryDoesNotHangOnAPipe(t *testing.T) {
	path := filepath.Join(t.TempDir(), "org")
	require.NoError(t, syscall.Mkfifo(path, 0o600))
	done := make(chan struct{})
	go func() {
		lockOrganizationDirectory(path, time.Second)()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("opening a pipe hung")
	}
}

func TestLockOrganizationDirectoryGivesUpWaiting(t *testing.T) {
	dir := t.TempDir()
	release := lockOrganizationDirectory(dir, time.Second)
	started := time.Now()
	lockOrganizationDirectory(dir, 50*time.Millisecond)()
	require.GreaterOrEqual(t, time.Since(started), 50*time.Millisecond)
	release()
	started = time.Now()
	lockOrganizationDirectory(dir, 10*time.Second)()
	require.Less(t, time.Since(started), 5*time.Second)
}
