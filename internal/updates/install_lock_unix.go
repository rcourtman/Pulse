//go:build unix

package updates

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/rcourtman/pulse-go-rewrite/internal/utils"
)

// resolveInstallLockDir returns the installation directory inode shared with
// scripts/pulse-auto-update.sh so Go-managed updates and host script updates
// serialize on the same directory flock.
func resolveInstallLockDir() string {
	if root, managed := utils.ResolveInstallDir(); managed {
		// Opening an invalid configured directory must fail the operation.
		// Locking a different installation would not exclude the installer.
		return root
	}
	exePath, err := os.Executable()
	if err != nil || strings.TrimSpace(exePath) == "" {
		return ""
	}
	dir := filepath.Dir(exePath)
	// Default /opt/pulse/bin/pulse lives under /opt/pulse; lock the install root
	// so it matches scripts/pulse-auto-update.sh's INSTALL_DIR (/opt/pulse).
	if filepath.Base(dir) == "bin" {
		parent := filepath.Dir(dir)
		if info, err := os.Stat(parent); err == nil && info.IsDir() {
			return parent
		}
	}
	if info, err := os.Stat(dir); err == nil && info.IsDir() {
		return dir
	}
	return ""
}

// acquireInstallDirLock acquires a non-blocking exclusive flock on dir with
// O_CLOEXEC so child processes (such as selfTestNewBinary) never inherit it.
func acquireInstallDirLock(dir string) (func(), error) {
	if strings.TrimSpace(dir) == "" {
		return func() {}, nil
	}
	fd, err := syscall.Open(dir, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("cannot open installation directory %q for locking: %w", dir, err)
	}
	if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = syscall.Close(fd)
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, fmt.Errorf("another update transaction holds the installation directory lock (%s)", dir)
		}
		return nil, fmt.Errorf("failed to acquire installation directory lock (%s): %w", dir, err)
	}
	return func() {
		_ = syscall.Flock(fd, syscall.LOCK_UN)
		_ = syscall.Close(fd)
	}, nil
}
