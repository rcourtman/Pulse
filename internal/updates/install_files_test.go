package updates

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("mkdir for %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(body), 0644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// A kill or a full disk part way through "applying" used to leave the new
// server installed beside truncated agent downloads, with no way to retry
// because the version had already moved.
func TestApplyUpdateFilesKeepsServerBinaryWhenAnAgentFileFails(t *testing.T) {
	binaryPath, err := os.Executable()
	if err != nil {
		t.Fatalf("executable path: %v", err)
	}
	before, err := os.ReadFile(binaryPath)
	if err != nil {
		t.Fatalf("read executable: %v", err)
	}
	info, err := os.Stat(binaryPath)
	if err != nil {
		t.Fatalf("stat executable: %v", err)
	}
	t.Cleanup(func() {
		if now, err := os.ReadFile(binaryPath); err != nil || !bytes.Equal(now, before) {
			_ = os.Remove(binaryPath)
			if err := os.WriteFile(binaryPath, before, info.Mode()); err != nil {
				t.Fatalf("restore test binary: %v", err)
			}
		}
	})

	installRoot := t.TempDir()
	extractDir := t.TempDir()
	writeTestFile(t, filepath.Join(extractDir, "bin", "pulse"), "new server")
	writeTestFile(t, filepath.Join(extractDir, "bin", "pulse-agent-linux-amd64"), "new agent")
	writeTestFile(t, filepath.Join(extractDir, "VERSION"), "9.9.9")
	writeTestFile(t, filepath.Join(installRoot, "VERSION"), "1.0.0")
	// A directory in the way stands in for any write that cannot complete.
	writeTestFile(t, filepath.Join(installRoot, "bin", "pulse-agent-linux-amd64", "keep"), "x")

	if err := (&Manager{}).applyUpdateFilesTo(extractDir, installRoot); err == nil {
		t.Fatal("expected an agent file that cannot be installed to fail the update")
	}
	after, err := os.ReadFile(binaryPath)
	if err != nil {
		t.Fatalf("read executable after failure: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("server binary was replaced although the agent files were not installed")
	}
	if got := readTestFile(t, filepath.Join(installRoot, "VERSION")); got != "1.0.0" {
		t.Fatalf("VERSION = %q, want the installed version to stay", got)
	}
}

func TestReplaceInstalledFileNeverExposesAPartialFile(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "pulse-agent-linux-amd64")
	src := filepath.Join(dir, "src")
	writeTestFile(t, dest, "old agent")
	writeTestFile(t, src, "new agent")

	// A reader that opened the installed file keeps reading the old one: the
	// new content must arrive in a different file, not be written over it.
	open, err := os.Open(dest)
	if err != nil {
		t.Fatalf("open installed file: %v", err)
	}
	defer open.Close()
	// Left by an attempt that was killed while writing.
	writeTestFile(t, dest+updateStagedFileSuffix, "new ag")

	if err := replaceInstalledFile(src, dest, 0755); err != nil {
		t.Fatalf("replaceInstalledFile: %v", err)
	}
	if got := readTestFile(t, dest); got != "new agent" {
		t.Fatalf("installed file = %q", got)
	}
	held := make([]byte, 32)
	n, _ := open.Read(held)
	if string(held[:n]) != "old agent" {
		t.Fatalf("file was overwritten in place: open reader saw %q", held[:n])
	}
	if info, err := os.Stat(dest); err != nil || info.Mode().Perm() != 0755 {
		t.Fatalf("installed mode = %v, err %v", info, err)
	}

	if err := replaceInstalledFile(dir, dest, 0755); err == nil {
		t.Fatal("expected copying a directory to fail")
	}
	if got := readTestFile(t, dest); got != "new agent" {
		t.Fatalf("failed replacement changed the installed file to %q", got)
	}
	if _, err := os.Stat(dest + updateStagedFileSuffix); !os.IsNotExist(err) {
		t.Fatalf("failed replacement left its staged copy, stat err: %v", err)
	}
}

// Pulse killed during extraction left up to a gigabyte in the data directory
// until a start at least a day later, so a retry could run out of space.
func TestStartupRemovesWhatAnInterruptedUpdateLeft(t *testing.T) {
	dataDir := t.TempDir()
	workDir := t.TempDir()
	installDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dataDir)
	t.Chdir(workDir)
	binaryPath := filepath.Join(installDir, "pulse")
	writeTestFile(t, binaryPath, "server")
	writeTestFile(t, filepath.Join(installDir, "pulse-agent-linux-amd64"), "agent")

	abandoned := []string{
		filepath.Join(dataDir, "pulse-update-123", "update.tar.gz"),
		filepath.Join(dataDir, "pulse-update-backup-456", "pulse"),
		filepath.Join(workDir, "pulse-update-789", "extracted"),
		binaryPath + ".new",
		binaryPath + ".restored",
		filepath.Join(installDir, "pulse-agent-linux-amd64.new"),
	}
	for _, path := range abandoned {
		writeTestFile(t, path, "partial")
	}
	time.Sleep(10 * time.Millisecond)
	processStart := time.Now()
	time.Sleep(10 * time.Millisecond)
	// This process's own update may start before the cleanup gets to run.
	current := filepath.Join(dataDir, "pulse-update-current", "update.tar.gz")
	writeTestFile(t, current, "in use")

	manager := &Manager{
		serverBinaryPathFn: func() (string, error) { return binaryPath, nil },
		installLockDirFn:   func() string { return installDir },
	}
	manager.cleanupOldUpdateArtifacts(processStart)

	for _, path := range abandoned {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s was left behind, stat err: %v", path, err)
		}
	}
	for _, path := range []string{current, binaryPath, filepath.Join(installDir, "pulse-agent-linux-amd64")} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s should be kept: %v", path, err)
		}
	}
}

// The timer script and install.sh hold the same lock while they replace files.
func TestStartupKeepsStagedFilesWhileAnotherUpdaterHoldsTheLock(t *testing.T) {
	installDir := t.TempDir()
	binaryPath := filepath.Join(installDir, "pulse")
	writeTestFile(t, binaryPath+".new", "being written")
	unlock, err := acquireInstallDirLock(installDir)
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	manager := &Manager{
		serverBinaryPathFn: func() (string, error) { return binaryPath, nil },
		installLockDirFn:   func() string { return installDir },
	}
	manager.cleanupInterruptedFileReplacements(time.Now().Add(time.Second))
	if _, err := os.Stat(binaryPath + ".new"); err != nil {
		t.Fatalf("removed a file another updater was writing: %v", err)
	}
	unlock()
	manager.cleanupInterruptedFileReplacements(time.Now().Add(time.Second))
	if _, err := os.Stat(binaryPath + ".new"); !os.IsNotExist(err) {
		t.Fatalf("abandoned file was kept, stat err: %v", err)
	}
}
