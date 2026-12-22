//go:build !linux

package dockeragent

import "os"

// An interrupted operation releases the kernel lock but retains the journal.
func lockNetworkJournal(f *os.File) error { return os.ErrInvalid }
