package installtests

import (
	"fmt"
	"os"
	"syscall"
	"testing"
)

// TestMain keeps the system temp cleaner away from every fixture.
//
// systemd-tmpfiles --clean briefly takes an exclusive lock on each directory it
// visits under /tmp. The updater locks its install directory without waiting,
// so a fixture visited at that moment reports the lock as busy. The cleaner
// skips a directory that is already locked and everything below it, so hold
// the one that all fixtures, and the scripts they start, are created in.
func TestMain(m *testing.M) {
	os.Exit(runShielded(m))
}

func runShielded(m *testing.M) int {
	dir, err := os.MkdirTemp("", "it-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "create the fixture directory:", err)
		return 1
	}
	defer os.RemoveAll(dir)
	held, err := os.Open(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open the fixture directory:", err)
		return 1
	}
	defer held.Close()
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_SH); err != nil {
		fmt.Fprintln(os.Stderr, "lock the fixture directory:", err)
		return 1
	}
	if err := os.Setenv("TMPDIR", dir); err != nil {
		fmt.Fprintln(os.Stderr, "set TMPDIR:", err)
		return 1
	}
	return m.Run()
}
