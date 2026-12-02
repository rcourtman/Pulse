package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// TemporaryFile is the owned descriptor used to prepare a configuration write.
// FileSystem implementations must create it exclusively with owner-only access.
type TemporaryFile interface {
	Name() string
	Write([]byte) (int, error)
	Chmod(os.FileMode) error
	Close() error
}

func (dfs defaultFileSystem) CreateTemp(dir, pattern string) (TemporaryFile, error) {
	return os.CreateTemp(dir, pattern)
}

// writeConfigFileAtomic publishes only a complete, closed file in the same
// directory. It never reopens the temporary pathname or follows an existing
// destination link. The caller owns directory admission and serialization.
func writeConfigFileAtomic(fs FileSystem, path string, data []byte, perm os.FileMode) (retErr error) {
	f, err := fs.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return fmt.Errorf("create temp config file for %s: %w", path, err)
	}
	tmp := f.Name()
	closed, published := false, false
	defer func() {
		if !closed {
			if err := f.Close(); err != nil {
				retErr = errors.Join(retErr, fmt.Errorf("close temp config file %s: %w", tmp, err))
			}
		}
		if !published {
			if err := fs.Remove(tmp); err != nil && !os.IsNotExist(err) {
				retErr = errors.Join(retErr, fmt.Errorf("cleanup temp config file %s: %w", tmp, err))
			}
		}
	}()

	if err := f.Chmod(perm); err != nil {
		return fmt.Errorf("chmod temp config file %s: %w", tmp, err)
	}
	n, err := f.Write(data)
	if err != nil {
		return fmt.Errorf("write temp config file %s: %w", tmp, err)
	}
	if n != len(data) {
		return fmt.Errorf("write temp config file %s: %w", tmp, io.ErrShortWrite)
	}
	closed = true
	if err := f.Close(); err != nil {
		return fmt.Errorf("close temp config file %s: %w", tmp, err)
	}
	if err := fs.Rename(tmp, path); err != nil {
		return fmt.Errorf("rename temp config file %s to %s: %w", tmp, path, err)
	}
	published = true
	return nil
}

// DurablePublishSyncError indicates that an atomic rename published the new
// file contents on disk, but the subsequent parent-directory fsync failed.
// Callers must treat the on-disk file as published (advancing shared versions
// and revisions so handles do not split) while still surfacing the durability
// error.
// durableFenceClearedMarkerContent marks a fence file as durably cleared via
// write-through atomic replacement on platforms (Windows) where DeleteFileW has
// no directory-sync primitive for non-admin handles.
const durableFenceClearedMarkerContent = "cleared\n"

type DurablePublishSyncError struct {
	Path string
	Err  error
}

func (e *DurablePublishSyncError) Error() string {
	return fmt.Sprintf("sync directory after publishing %s: %v", e.Path, e.Err)
}

func (e *DurablePublishSyncError) Unwrap() error { return e.Err }

// IsDurablePublishSyncError reports whether err indicates that an atomic rename
// already published the file on disk and only the trailing parent-directory
// fsync failed. Callers must keep in-memory state aligned with the published
// disk file while surfacing the durability error.
func IsDurablePublishSyncError(err error) bool {
	var syncErr *DurablePublishSyncError
	return errors.As(err, &syncErr)
}

var testHookSyncDir func(dir string) error

func syncDir(dir string) error {
	if hook := testHookSyncDir; hook != nil {
		if err := hook(dir); err != nil {
			return err
		}
	}
	if dir == "" {
		return nil
	}
	return syncDirPlatform(dir)
}

func syncFilePath(path string) error {
	if path == "" {
		return nil
	}
	return syncFilePathPlatform(path)
}

// writeConfigFileAtomicDurable publishes a complete file atomically and fsyncs
// both the file contents and its parent directory before returning so power
// loss cannot reorder fence or target visibility.
func writeConfigFileAtomicDurable(fs FileSystem, path string, data []byte, perm os.FileMode) (retErr error) {
	dir := filepath.Dir(path)
	f, err := fs.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return fmt.Errorf("create temp config file for %s: %w", path, err)
	}
	tmp := f.Name()
	closed, published := false, false
	defer func() {
		if !closed {
			if err := f.Close(); err != nil {
				retErr = errors.Join(retErr, fmt.Errorf("close temp config file %s: %w", tmp, err))
			}
		}
		if !published {
			if err := fs.Remove(tmp); err != nil && !os.IsNotExist(err) {
				retErr = errors.Join(retErr, fmt.Errorf("cleanup temp config file %s: %w", tmp, err))
			}
		}
	}()

	if err := f.Chmod(perm); err != nil {
		return fmt.Errorf("chmod temp config file %s: %w", tmp, err)
	}
	n, err := f.Write(data)
	if err != nil {
		return fmt.Errorf("write temp config file %s: %w", tmp, err)
	}
	if n != len(data) {
		return fmt.Errorf("write temp config file %s: %w", tmp, io.ErrShortWrite)
	}
	if syncer, ok := f.(interface{ Sync() error }); ok {
		if err := syncer.Sync(); err != nil {
			return fmt.Errorf("sync temp config file %s: %w", tmp, err)
		}
	}
	closed = true
	if err := f.Close(); err != nil {
		return fmt.Errorf("close temp config file %s: %w", tmp, err)
	}
	pub, err := renameFileDurablePlatform(fs, tmp, path, dir)
	if pub {
		published = true
	}
	if err != nil {
		return err
	}
	return nil
}

var replaceImportFileDurable = replaceImportFileDurablePlatform
var removeImportFileDurable = removeImportFileDurablePlatform

func removeFileDurable(path string) error {
	if path == "" {
		return nil
	}
	return removeFileDurablePlatform(path)
}
