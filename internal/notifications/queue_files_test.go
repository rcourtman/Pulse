package notifications

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestNotificationQueueFilesAreOwnerOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not use Unix file modes")
	}
	dir := t.TempDir()

	open := func() *NotificationQueue {
		t.Helper()
		q, err := NewNotificationQueue(dir)
		if err != nil {
			t.Fatal(err)
		}
		return q
	}
	check := func(when string) {
		t.Helper()
		found, err := filepath.Glob(filepath.Join(dir, notificationQueueFileName+"*"))
		if err != nil || len(found) == 0 {
			t.Fatalf("%s: no queue files (%v)", when, err)
		}
		for _, path := range found {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if mode := info.Mode().Perm(); mode != 0o600 {
				t.Errorf("%s: %s has mode %o, want 600", when, filepath.Base(path), mode)
			}
		}
	}

	q := open()
	check("new queue")
	if err := q.Stop(); err != nil {
		t.Fatal(err)
	}

	// A queue written by an earlier version.
	if err := os.Chmod(filepath.Join(dir, notificationQueueFileName), 0o644); err != nil {
		t.Fatal(err)
	}
	q = open()
	defer func() { _ = q.Stop() }()
	check("existing queue")
}

func TestSecureQueueFilesCoversLeftoverAndLinkedFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not use Unix file modes")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "real.db")
	files := []string{target, target + "-wal", target + "-shm"}
	for _, path := range files {
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(dir, notificationQueueFileName)
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	secureQueueFiles(link)
	for _, path := range files {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Errorf("%s has mode %o, want 600", filepath.Base(path), mode)
		}
	}
}
