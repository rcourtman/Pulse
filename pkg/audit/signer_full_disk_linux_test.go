package audit

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

// The first start can happen on a full disk. That must not leave an empty key
// file, which would keep the audit log off after space has returned. A file
// size limit of zero fails the write at the same point a full disk does.
func TestNewSignerRecoversAfterFullDisk(t *testing.T) {
	const dirVariable = "PULSE_TEST_FULL_DISK_DIR"
	if dir := os.Getenv(dirVariable); dir != "" {
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: 0, Max: 0}); err != nil {
			os.Exit(3)
		}
		if _, err := NewSigner(dir, taggedMockCryptoManager{}); err == nil {
			os.Exit(4)
		}
		os.Exit(0)
	}

	dir := t.TempDir()
	child := exec.Command(os.Args[0], "-test.run=^TestNewSignerRecoversAfterFullDisk$")
	child.Env = append(os.Environ(), dirVariable+"="+dir)
	if output, err := child.CombinedOutput(); err != nil {
		t.Fatalf("start without space: %v\n%s", err, output)
	}
	if _, err := os.Stat(filepath.Join(dir, ".audit-signing.key")); !os.IsNotExist(err) {
		t.Fatalf("a partial key file was left behind: %v", err)
	}
	if _, err := NewSigner(dir, taggedMockCryptoManager{}); err != nil {
		t.Fatalf("start after space returned: %v", err)
	}
}
