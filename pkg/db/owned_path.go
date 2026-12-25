package db

import (
	"os"
	"path/filepath"
	"strings"
)

// PathInOwnedDir returns where the database called name belongs under dataDir.
// Stores make the folder of their database private, which only its owner can
// do. Kubernetes mounts a volume owned by root and grants access through the
// group, so there the database gets a folder of its own (metrics.db goes in
// metrics/), which Pulse creates and owns. Pulse v5 kept its database directly
// on such a volume, where it can no longer be opened, so it is moved along
// with its history. In a folder Pulse owns, an existing database keeps its
// place.
func PathInOwnedDir(dataDir, name string) string {
	path := filepath.Join(dataDir, name)
	ownPath := filepath.Join(dataDir, strings.TrimSuffix(name, filepath.Ext(name)), name)
	info, err := os.Stat(dataDir)
	owned := err != nil || ownedByCurrentUser(info)
	if existing, err := os.Lstat(path); err == nil {
		if owned || !existing.Mode().IsRegular() || !moveDatabase(path, ownPath) {
			return path
		}
		return ownPath
	}
	if _, err := os.Lstat(ownPath); err == nil || !owned {
		return ownPath
	}
	return path
}

// moveDatabase moves a closed SQLite database and reports whether newPath
// holds one. The main file goes last: until then the next start finds it in
// the old place and finishes the move, so its write-ahead log is not lost.
func moveDatabase(oldPath, newPath string) bool {
	if _, err := os.Lstat(newPath); err == nil {
		return true
	}
	if err := os.MkdirAll(filepath.Dir(newPath), 0o700); err != nil {
		return false
	}
	for _, suffix := range []string{"-wal", "-shm", ""} {
		if err := os.Rename(oldPath+suffix, newPath+suffix); err != nil && (suffix == "" || !os.IsNotExist(err)) {
			return false
		}
	}
	return true
}
