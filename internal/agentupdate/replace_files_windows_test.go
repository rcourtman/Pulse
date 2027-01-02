//go:build windows

package agentupdate

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/testutil/execfile"
)

// Go opens files without FILE_SHARE_DELETE, so an open handle refuses a rename
// with the sharing violation an antivirus scan causes.
func TestNativeRenameWaitsForAnOpenHandle(t *testing.T) {
	dir := t.TempDir()
	staged, service := filepath.Join(dir, "pulse-agent-1.exe"), filepath.Join(dir, "pulse-agent.exe")
	if err := execfile.Write(staged, []byte("new"), 0o755); err != nil {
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

// Hold the same kind of open writer that prevents Windows from starting an
// image during a scan. The file remains locked beyond the old 750 ms wait.
func TestNativeProbeWaitsForAWriter(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "staged agent.exe")
	if err := execfile.Write(path, body, 0o755); err != nil {
		t.Fatal(err)
	}
	held, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Close() }()

	// Listing this one test gives a small, deterministic probe response.
	flag := "-test.list=^" + t.Name() + "$"
	if err := exec.Command(path, flag).Run(); !isWindowsFileContention(err) {
		t.Fatalf("launch with open writer = %v, want a sharing violation", err)
	}
	release := time.AfterFunc(1200*time.Millisecond, func() { _ = held.Close() })
	defer release.Stop()
	got, err := New(Config{}).runIdentityProbe(context.Background(), path, flag)
	if err != nil || got != t.Name() {
		t.Fatalf("identity after writer closed = %q, %v", got, err)
	}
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
	if err := execfile.Write(service, body, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := execfile.Write(service+".backup", []byte("previous"), 0o755); err != nil {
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
	renames := 0
	renameFn = func(from, to string) error {
		if from != service+".backup" || to != service {
			t.Fatalf("unexpected intermediate rename: %s to %s", from, to)
		}
		err := original(from, to)
		// A scanner can hold the new files for a moment. The rollback then
		// tries the same rename again, and nothing has moved.
		if err == nil {
			renames++
		} else if !isWindowsFileContention(err) {
			t.Errorf("rename refused: %v", err)
		}
		return err
	}
	if err := restorePreviousExecutable(service, service+".backup"); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if renames != 1 {
		t.Fatalf("renames = %d, want one", renames)
	}
	requireFile(t, service, "previous")
	requireMissing(t, service+".backup")
	if _, err := os.Stat(service + ".failed"); err != nil {
		t.Fatalf("the replaced version is not beside it: %v", err)
	}
}
