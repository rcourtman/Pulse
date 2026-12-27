package db

import (
	"errors"
	"fmt"
	"os"
)

const privateFilePerm = 0o600

// RejectUnsafeSQLitePath refuses a database path that is a symlink or anything
// other than a regular file. A missing path returns an error matching
// os.ErrNotExist, so callers decide whether the database may be created.
func RejectUnsafeSQLitePath(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("unsafe sqlite path %q: symlink is not allowed", path)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("unsafe sqlite path %q: non-regular file is not allowed", path)
	}
	return nil
}

// SecureSQLiteFiles restricts a database and its WAL and shared-memory files to
// their owner. Files that do not exist are skipped, because SQLite removes the
// side files at a checkpoint or close.
func SecureSQLiteFiles(dbPath string) error {
	for _, path := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
		err := RejectUnsafeSQLitePath(path)
		if err == nil {
			err = os.Chmod(path, privateFilePerm)
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
