//go:build linux

package dockeragent

import (
	"os"
	"syscall"
)

// An interrupted operation releases the kernel lock but retains the journal.
func lockNetworkJournal(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}
