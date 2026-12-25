package updates

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func mountForTest(t *testing.T, source, target, fstype string, flags uintptr) {
	t.Helper()
	if err := syscall.Mount(source, target, fstype, flags, ""); err != nil {
		t.Skipf("mounting needs root: %v", err)
	}
	t.Cleanup(func() { _ = syscall.Unmount(target, syscall.MNT_DETACH) })
}

// A directory on its own mount cannot be swapped out. The restore used to
// empty it before finding that out.
func TestRestoreBackupKeepsFilesOfASeparateMount(t *testing.T) {
	installDir := t.TempDir()
	t.Setenv("PULSE_INSTALL_DIR", installDir)
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	mounted := filepath.Join(installDir, "data")
	if err := os.Mkdir(mounted, 0755); err != nil {
		t.Fatal(err)
	}
	mountForTest(t, "tmpfs", mounted, "tmpfs", 0)
	writeTestFile(t, filepath.Join(mounted, "new.txt"), "added after the update")

	backupDir := t.TempDir()
	writeTestFile(t, filepath.Join(backupDir, "data", "old.txt"), "x")
	manager := &Manager{}
	useFakeServerBinary(t, manager, backupDir, "6.0.4")
	if err := manager.restoreBackup(backupDir, "", ""); err == nil {
		t.Fatal("expected the restore to report that the mount cannot be replaced")
	}
	if got := readTestFile(t, filepath.Join(mounted, "new.txt")); got != "added after the update" {
		t.Fatalf("file on the mount = %q", got)
	}
	if entries, _ := os.ReadDir(installDir); len(entries) != 1 {
		t.Fatalf("failed restore left %v", entries)
	}
}

// The data directory can be a bind mount of a directory under the install
// directory, which no symlink reveals.
func TestRestoreBackupKeepsBindMountedLiveData(t *testing.T) {
	installDir, dataDir := t.TempDir(), t.TempDir()
	live := filepath.Join(installDir, "data")
	writeTestFile(t, filepath.Join(live, "nodes.enc"), "before update")
	mountForTest(t, live, dataDir, "", syscall.MS_BIND)
	t.Setenv("PULSE_INSTALL_DIR", installDir)
	t.Setenv("PULSE_DATA_DIR", dataDir)

	if !holdsRuntimeData(live) {
		t.Fatal("snapshot would copy the live data into itself")
	}
	backupDir := filepath.Join(dataDir, "backup-20260710-060606")
	writeTestFile(t, filepath.Join(backupDir, "data", "nodes.enc"), "before update")
	writeTestFile(t, filepath.Join(live, "nodes.enc"), "after update")
	manager := &Manager{}
	useFakeServerBinary(t, manager, backupDir, "6.0.4")
	if err := manager.restoreBackup(backupDir, "", ""); err != nil {
		t.Fatalf("restoreBackup: %v", err)
	}
	if got := readTestFile(t, filepath.Join(live, "nodes.enc")); got != "after update" {
		t.Fatalf("live data = %q, want it kept", got)
	}
	if _, err := manager.createBackup(context.Background()); err != nil {
		t.Fatalf("createBackup: %v", err)
	}
}

// The backup lives in the data directory, which can be mounted noexec. That
// says nothing about the backup, so it must not be called damaged.
func TestVerifyBackupBinaryWorksFromNoexecDataDir(t *testing.T) {
	backupDir := t.TempDir()
	mountForTest(t, "tmpfs", backupDir, "tmpfs", syscall.MS_NOEXEC)
	manager := &Manager{}
	installed := useFakeServerBinary(t, manager, backupDir, "6.0.4")
	if err := manager.verifyBackupBinary(context.Background(), backupDir, "6.0.4"); err != nil {
		t.Fatalf("verifyBackupBinary: %v", err)
	}
	if entries, _ := os.ReadDir(filepath.Dir(installed)); len(entries) != 1 {
		t.Fatalf("check left files beside the server: %v", entries)
	}
}
