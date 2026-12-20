//go:build !windows

package alerts

import (
	"bytes"
	"os"
	"testing"
	"time"
)

func TestSaveHistorySkipsUnchangedFileAndRepairsUnsafeOrBackupState(t *testing.T) {
	t.Parallel()
	hm := newTestHistoryManager(t)
	hm.history = []HistoryEntry{
		{
			Alert:     Alert{ID: "alert-1", Type: "cpu", Message: "high cpu"},
			Timestamp: time.Date(2026, 12, 19, 19, 0, 0, 0, time.UTC),
		},
	}

	if err := hm.saveHistory(); err != nil {
		t.Fatalf("initial saveHistory: %v", err)
	}
	firstInfo, err := os.Stat(hm.historyFile)
	if err != nil {
		t.Fatalf("stat history file: %v", err)
	}
	if firstInfo.Mode().Perm() != alertsFilePerm {
		t.Fatalf("history file perm = %o, want %o", firstInfo.Mode().Perm(), alertsFilePerm)
	}
	wantBytes, err := os.ReadFile(hm.historyFile)
	if err != nil {
		t.Fatalf("read history file: %v", err)
	}

	// Unchanged save must keep the exact same file inode intact.
	if err := hm.saveHistory(); err != nil {
		t.Fatalf("unchanged saveHistory: %v", err)
	}
	secondInfo, err := os.Stat(hm.historyFile)
	if err != nil {
		t.Fatalf("stat history file after unchanged save: %v", err)
	}
	if !os.SameFile(firstInfo, secondInfo) {
		t.Fatal("unchanged saveHistory replaced intact alert-history.json")
	}

	// Same-size stale content must be repaired.
	stale := bytes.Replace(wantBytes, []byte("high cpu"), []byte("low  cpu"), 1)
	if bytes.Equal(stale, wantBytes) || len(stale) != len(wantBytes) {
		t.Fatal("fixture must change content without changing size")
	}
	if err := os.WriteFile(hm.historyFile, stale, alertsFilePerm); err != nil {
		t.Fatalf("write stale history: %v", err)
	}
	if err := hm.saveHistory(); err != nil {
		t.Fatalf("saveHistory after stale write: %v", err)
	}
	gotBytes, err := os.ReadFile(hm.historyFile)
	if err != nil {
		t.Fatalf("read repaired history: %v", err)
	}
	if !bytes.Equal(gotBytes, wantBytes) {
		t.Fatal("same-size stale history content survived saveHistory")
	}

	// Unsafe permissions (0644) must be repaired back to 0600.
	if err := os.Chmod(hm.historyFile, 0644); err != nil {
		t.Fatalf("chmod 0644: %v", err)
	}
	if err := hm.saveHistory(); err != nil {
		t.Fatalf("saveHistory after chmod: %v", err)
	}
	permInfo, err := os.Lstat(hm.historyFile)
	if err != nil {
		t.Fatalf("lstat after perm repair: %v", err)
	}
	if permInfo.Mode().Perm() != alertsFilePerm {
		t.Fatalf("history perm after repair = %o, want %o", permInfo.Mode().Perm(), alertsFilePerm)
	}

	// A symlink destination must be replaced with a regular 0600 file.
	target := hm.historyFile + ".target"
	if err := os.Rename(hm.historyFile, target); err != nil {
		t.Fatalf("rename to target: %v", err)
	}
	if err := os.Symlink(target, hm.historyFile); err != nil {
		t.Fatalf("symlink history file: %v", err)
	}
	if err := hm.saveHistory(); err != nil {
		t.Fatalf("saveHistory over symlink: %v", err)
	}
	symInfo, err := os.Lstat(hm.historyFile)
	if err != nil {
		t.Fatalf("lstat after symlink repair: %v", err)
	}
	if !symInfo.Mode().IsRegular() || symInfo.Mode().Perm() != alertsFilePerm {
		t.Fatalf("symlink destination was not replaced with regular 0600 file: %v", symInfo.Mode())
	}

	// A leftover backup file from an interrupted save must still be cleaned up.
	if err := os.WriteFile(hm.backupFile, []byte("[]"), alertsFilePerm); err != nil {
		t.Fatalf("write leftover backup: %v", err)
	}
	if err := hm.saveHistory(); err != nil {
		t.Fatalf("saveHistory with leftover backup: %v", err)
	}
	if _, err := os.Stat(hm.backupFile); !os.IsNotExist(err) {
		t.Fatalf("leftover backup file survived saveHistory: %v", err)
	}
}
