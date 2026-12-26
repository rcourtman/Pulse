package hostagent

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/rs/zerolog"
)

func TestAcknowledgedAgentIDRetainsMatchingFileAndRepairsChanges(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "agent-id")
	a := &Agent{stateDir: dir, collector: NewDefaultCollector(), logger: zerolog.Nop()}
	for _, saved := range []string{"installed-id", "installed-id\n"} {
		if err := os.WriteFile(path, []byte(saved), 0600); err != nil {
			t.Fatal(err)
		}
		a.persistAcknowledgedAgentID("installed-id")
		assertPrivateStateFile(t, path, "installed-id")
		before, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		a.persistAcknowledgedAgentID("installed-id")
		after, err := os.Stat(path)
		if err != nil || !os.SameFile(before, after) {
			t.Fatal("report replaced an unchanged identity")
		}
		assertPrivateStateFile(t, path, "installed-id")
	}
	a.persistAcknowledgedAgentID("canonical-id")
	assertPrivateStateFile(t, path, "canonical-id")
	if runtime.GOOS != "windows" {
		if err := os.Chmod(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0644); err != nil {
			t.Fatal(err)
		}
		a.persistAcknowledgedAgentID("canonical-id")
		assertPrivateStateFile(t, path, "canonical-id")
		if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0700 {
			t.Fatal("matching identity left its directory exposed")
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	a.persistAcknowledgedAgentID("canonical-id")
	assertPrivateStateFile(t, path, "canonical-id")
	target := filepath.Join(t.TempDir(), "unrelated")
	if err := os.WriteFile(target, []byte("canonical-id"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		if runtime.GOOS == "windows" {
			t.Logf("no symlink privilege: %v", err)
			return
		}
		t.Fatal(err)
	}
	a.persistAcknowledgedAgentID("canonical-id")
	assertPrivateStateFile(t, path, "canonical-id")
	assertPrivateStateFile(t, target, "canonical-id")
}

func TestPersistAgentID_WritesFile(t *testing.T) {
	t.Parallel()
	mc := &mockCollector{}
	var writtenPath string
	var writtenData []byte

	mc.mkdirAllFn = func(path string, perm os.FileMode) error { return nil }
	mc.writeFileFn = func(filename string, data []byte, perm os.FileMode) error {
		writtenPath = filename
		writtenData = data
		if perm != 0600 {
			t.Fatalf("expected perm 0600, got %o", perm)
		}
		return nil
	}

	a := &Agent{
		logger:    zerolog.Nop(),
		stateDir:  "/tmp/test-state",
		collector: mc,
	}

	a.persistAgentID("abc-123")

	expected := filepath.Join("/tmp/test-state", "agent-id")
	if writtenPath != expected {
		t.Fatalf("wrote to %q, want %q", writtenPath, expected)
	}
	if string(writtenData) != "abc-123" {
		t.Fatalf("wrote %q, want %q", string(writtenData), "abc-123")
	}
}

func TestPersistAgentID_EmptyAgentID(t *testing.T) {
	t.Parallel()
	mc := &mockCollector{}

	a := &Agent{
		logger:    zerolog.Nop(),
		stateDir:  "/tmp/test-state",
		collector: mc,
	}

	// persistAgentID is only called when agentID != "" (guard is in sendReport).
	// Calling directly with empty string is safe — mkdirAll + write of empty content.
	a.persistAgentID("")
}

func TestPersistAgentID_EmptyStateDir(t *testing.T) {
	t.Parallel()
	mc := &mockCollector{}
	mkdirCalled := false
	mc.mkdirAllFn = func(path string, perm os.FileMode) error {
		mkdirCalled = true
		return nil
	}

	a := &Agent{
		logger:    zerolog.Nop(),
		stateDir:  "",
		collector: mc,
	}

	a.persistAgentID("abc-123")

	if mkdirCalled {
		t.Fatal("expected no MkdirAll call when stateDir is empty")
	}
}

func TestPersistAgentID_MkdirFails(t *testing.T) {
	t.Parallel()
	mc := &mockCollector{}
	writeCalled := false

	mc.mkdirAllFn = func(path string, perm os.FileMode) error {
		return fmt.Errorf("permission denied")
	}
	mc.writeFileFn = func(filename string, data []byte, perm os.FileMode) error {
		writeCalled = true
		return nil
	}

	a := &Agent{
		logger:    zerolog.Nop(),
		stateDir:  "/tmp/test-state",
		collector: mc,
	}

	// Should not panic, just debug-log and return
	a.persistAgentID("abc-123")

	if writeCalled {
		t.Fatal("expected WriteFile not called when MkdirAll fails")
	}
}

func TestPersistAgentID_WriteFileFails(t *testing.T) {
	t.Parallel()
	mc := &mockCollector{}

	mc.mkdirAllFn = func(path string, perm os.FileMode) error { return nil }
	mc.writeFileFn = func(filename string, data []byte, perm os.FileMode) error {
		return fmt.Errorf("disk full")
	}

	a := &Agent{
		logger:    zerolog.Nop(),
		stateDir:  "/tmp/test-state",
		collector: mc,
	}

	// Should not panic, just debug-log
	a.persistAgentID("abc-123")
}

func TestPersistAgentID_MkdirAllPermissions(t *testing.T) {
	t.Parallel()
	mc := &mockCollector{}
	var gotPerm os.FileMode

	mc.mkdirAllFn = func(path string, perm os.FileMode) error {
		gotPerm = perm
		return nil
	}
	mc.writeFileFn = func(filename string, data []byte, perm os.FileMode) error { return nil }

	a := &Agent{
		logger:    zerolog.Nop(),
		stateDir:  "/tmp/test-state",
		collector: mc,
	}

	a.persistAgentID("abc-123")

	if gotPerm != 0700 {
		t.Fatalf("MkdirAll perm = %o, want %o", gotPerm, 0700)
	}
}

func TestWarnCanonicalIDMismatch_WarnsOncePerResolvedIdentity(t *testing.T) {
	t.Parallel()
	var logs []string
	sink := zerolog.New(writerFunc(func(p []byte) (int, error) {
		logs = append(logs, string(p))
		return len(p), nil
	}))

	a := &Agent{
		logger:  sink,
		agentID: "custom-id",
	}

	a.warnCanonicalIDMismatch("machine-id-1")
	a.warnCanonicalIDMismatch("machine-id-1")
	if len(logs) != 1 {
		t.Fatalf("expected 1 warning for repeated identical mismatch, got %d", len(logs))
	}

	a.warnCanonicalIDMismatch("machine-id-2")
	if len(logs) != 2 {
		t.Fatalf("expected a new warning for a different resolved identity, got %d", len(logs))
	}

	// Matching identity never warns and resets nothing.
	a.agentID = "machine-id-2"
	a.warnCanonicalIDMismatch("machine-id-2")
	if len(logs) != 2 {
		t.Fatalf("expected no warning when acknowledged ID matches, got %d", len(logs))
	}
}

type writerFunc func(p []byte) (int, error)

func (w writerFunc) Write(p []byte) (int, error) { return w(p) }
