package agentupdate

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestStaleStagedDownloadsAreRemoved(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-2 * stagingMaxAge)
	for name, modified := range map[string]time.Time{
		"pulse-agent-123.tmp":           old,
		"pulse-agent-456.exe":           old,
		"pulse-agent-789.tmp":           time.Now(),
		".pulse-rollback-123":           old,
		".pulse-rollback-456":           time.Now(),
		".pulse-update-trial.json-123":  old,
		".pulse-update-trial.json":      old,
		"pulse-agent-windows-amd64.exe": old,
		"pulse-agent":                   old,
		"other-123.tmp":                 old,
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	New(Config{}).removeStaleStaging(dir, "pulse-agent")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	want := []string{".pulse-rollback-456", ".pulse-update-trial.json", "other-123.tmp", "pulse-agent", "pulse-agent-789.tmp", "pulse-agent-windows-amd64.exe"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("left = %v, want %v", names, want)
	}
}

func TestInterruptedPersistentCopiesAreRemoved(t *testing.T) {
	dir := t.TempDir()
	execPath, persistPath := filepath.Join(dir, "pulse-agent"), filepath.Join(dir, "flash", "pulse-agent-linux-amd64")
	leftover := persistPath + "-persist-123.tmp"
	if err := os.Mkdir(filepath.Dir(persistPath), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{execPath, persistPath, leftover} {
		if err := os.WriteFile(path, []byte("agent"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-2 * stagingMaxAge)
	if err := os.Chtimes(leftover, old, old); err != nil {
		t.Fatal(err)
	}
	New(Config{}).syncPersistentBinaryCopy(execPath, persistPath, "unraid")
	requireMissing(t, leftover)
	requireFile(t, persistPath, "agent")
}
