// Package execfile writes scripts and programs that a test then runs.
package execfile

import (
	"os"
	"syscall"
)

// Write is os.WriteFile for a file the test, or a process it starts, will run.
//
// A parallel test that forks while the file is open for writing hands the write
// descriptor to its child until that child execs. Running the file in that
// window fails with ETXTBSY ("text file busy"). Holding ForkLock keeps every
// fork in this test process out of the open-write-close sequence.
func Write(path string, data []byte, mode os.FileMode) error {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	return os.WriteFile(path, data, mode)
}
