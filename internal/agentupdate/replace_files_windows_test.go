//go:build windows

package agentupdate

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Go opens files without FILE_SHARE_DELETE, so an open handle refuses a rename
// with the sharing violation an antivirus scan causes.
func TestNativeRenameWaitsForAnOpenHandle(t *testing.T) {
	dir := t.TempDir()
	staged, service := filepath.Join(dir, "pulse-agent-1.exe"), filepath.Join(dir, "pulse-agent.exe")
	if err := os.WriteFile(staged, []byte("new"), 0o755); err != nil {
		t.Fatal(err)
	}
	held, err := os.Open(staged)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(staged, service); !isWindowsFileContention(err) {
		_ = held.Close()
		t.Fatalf("rename of an open file = %v, want a sharing violation", err)
	}
	released := time.AfterFunc(700*time.Millisecond, func() { _ = held.Close() })
	defer released.Stop()
	if err := renameReplacement(staged, service); err != nil {
		t.Fatalf("rename after the handle closed: %v", err)
	}
	requireFile(t, service, "new")
}

// A rollback runs from the executable it replaces.
func TestNativeRollbackReplacesARunningExecutableInPlace(t *testing.T) {
	if os.Getenv("PULSE_TEST_ROLLBACK_CHILD") == "1" {
		time.Sleep(time.Minute)
		return
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	service := filepath.Join(t.TempDir(), "pulse agent 日本語.exe")
	if err := os.WriteFile(service, body, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(service+".backup", []byte("previous"), 0o755); err != nil {
		t.Fatal(err)
	}
	child := exec.Command(service, "-test.run=^TestNativeRollbackReplacesARunningExecutableInPlace$")
	child.Env = append(os.Environ(), "PULSE_TEST_ROLLBACK_CHILD=1")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
	if err := os.Remove(service); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a running executable could be deleted: %v", err)
	}
	original := renameFn
	t.Cleanup(func() { renameFn = original })
	attempts := 0
	renameFn = func(from, to string) error {
		attempts++
		if from != service+".backup" || to != service {
			t.Fatalf("unexpected intermediate rename: %s to %s", from, to)
		}
		return original(from, to)
	}
	if err := restorePreviousExecutable(service, service+".backup"); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if attempts != 1 {
		t.Fatalf("renames = %d, want one", attempts)
	}
	requireFile(t, service, "previous")
	requireMissing(t, service+".backup")
	if _, err := os.Stat(service + ".failed"); err != nil {
		t.Fatalf("the replaced version is not beside it: %v", err)
	}
}
