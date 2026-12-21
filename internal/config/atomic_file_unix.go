//go:build !windows

package config

import (
	"fmt"
	"os"
	"path/filepath"
)

func syncDirPlatform(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("open directory %s for sync: %w", dir, err)
	}
	syncErr := d.Sync()
	closeErr := d.Close()
	if syncErr != nil {
		return fmt.Errorf("sync directory %s: %w", dir, syncErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close directory %s after sync: %w", dir, closeErr)
	}
	return nil
}

func syncFilePathPlatform(path string) error {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("open file %s for sync: %w", path, err)
	}
	syncErr := f.Sync()
	closeErr := f.Close()
	if syncErr != nil {
		return fmt.Errorf("sync file %s: %w", path, syncErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close file %s after sync: %w", path, closeErr)
	}
	return nil
}

func renameFileDurablePlatform(fs FileSystem, tmp, path, dir string) (bool, error) {
	if err := fs.Rename(tmp, path); err != nil {
		return false, fmt.Errorf("rename temp config file %s to %s: %w", tmp, path, err)
	}
	if dirSyncer, ok := fs.(interface{ SyncDir(string) error }); ok {
		if err := dirSyncer.SyncDir(dir); err != nil {
			return true, &DurablePublishSyncError{Path: path, Err: err}
		}
	} else if _, isDefault := fs.(defaultFileSystem); isDefault {
		if err := syncDir(dir); err != nil {
			return true, &DurablePublishSyncError{Path: path, Err: err}
		}
	}
	return true, nil
}

func removeFileDurablePlatform(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return syncDir(filepath.Dir(path))
}

func replaceImportFileDurablePlatform(src, dst string) error {
	return os.Rename(src, dst)
}

func removeImportFileDurablePlatform(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
