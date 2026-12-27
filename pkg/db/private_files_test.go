package db

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestRejectUnsafeSQLitePath(t *testing.T) {
	dir := t.TempDir()
	regular := filepath.Join(dir, "store.db")
	if err := os.WriteFile(regular, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RejectUnsafeSQLitePath(regular); err != nil {
		t.Errorf("regular file refused: %v", err)
	}
	if err := RejectUnsafeSQLitePath(filepath.Join(dir, "missing.db")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file error = %v, want os.ErrNotExist", err)
	}
	if err := RejectUnsafeSQLitePath(dir); err == nil {
		t.Error("directory accepted")
	}
	link := filepath.Join(dir, "link.db")
	if err := os.Symlink(regular, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := RejectUnsafeSQLitePath(link); err == nil {
		t.Error("symlink accepted")
	}
}

func TestSecureSQLiteFiles(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "store.db")
	for _, path := range []string{dbPath, dbPath + "-wal"} {
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// No -shm file: a missing side file must not fail the store.
	if err := SecureSQLiteFiles(dbPath); err != nil {
		t.Fatalf("SecureSQLiteFiles: %v", err)
	}
	if runtime.GOOS != "windows" {
		for _, path := range []string{dbPath, dbPath + "-wal"} {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != 0o600 {
				t.Errorf("%s mode = %o, want 600", filepath.Base(path), got)
			}
		}
	}

	if err := os.Mkdir(dbPath+"-shm", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := SecureSQLiteFiles(dbPath); err == nil {
		t.Error("non-regular side file accepted")
	}
}
