//go:build !windows

package config

import (
	"os"
	"syscall"
	"time"

	"github.com/rs/zerolog/log"
)

func lockOrganizationDirectory(dir string, wait time.Duration) func() {
	// In the control plane this path belongs to a workspace, whose user could put a
	// pipe there. Opening one would hang.
	f, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		// A new organization has no directory yet, and nobody else can be writing it.
		return func() {}
	}
	for deadline := time.Now().Add(wait); ; time.Sleep(5 * time.Millisecond) {
		if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
			return func() { _ = f.Close() }
		}
		if (err != syscall.EWOULDBLOCK && err != syscall.EINTR) || time.Now().After(deadline) {
			log.Warn().Err(err).Str("dir", dir).Msg("Could not lock organization directory, saving without the lock")
			_ = f.Close()
			return func() {}
		}
	}
}
