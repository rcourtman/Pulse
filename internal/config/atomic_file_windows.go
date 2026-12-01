//go:build windows

package config

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

const (
	moveFileReplaceExisting = 0x1
	moveFileWriteThrough    = 0x8
)

var (
	kernel32DLL    = syscall.NewLazyDLL("kernel32.dll")
	procMoveFileEx = kernel32DLL.NewProc("MoveFileExW")
)

func moveFileExWriteThrough(src, dst string) error {
	srcPtr, err := syscall.UTF16PtrFromString(src)
	if err != nil {
		return err
	}
	dstPtr, err := syscall.UTF16PtrFromString(dst)
	if err != nil {
		return err
	}
	r1, _, callErr := procMoveFileEx.Call(
		uintptr(unsafe.Pointer(srcPtr)),
		uintptr(unsafe.Pointer(dstPtr)),
		uintptr(moveFileReplaceExisting|moveFileWriteThrough),
	)
	if r1 == 0 {
		return callErr
	}
	return nil
}

// syncDirPlatform is only invoked by custom/fallback callers on Windows;
// durable file publication uses MoveFileExW(MOVEFILE_REPLACE_EXISTING|MOVEFILE_WRITE_THROUGH).
func syncDirPlatform(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("stat directory %s for sync: %w", dir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("sync directory %s: not a directory", dir)
	}
	return nil
}

// syncFilePathPlatform opens path with read-write access because Windows
// FlushFileBuffers requires GENERIC_WRITE on the handle.
func syncFilePathPlatform(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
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

// renameFileDurablePlatform atomically replaces path on Windows using
// MoveFileExW with MOVEFILE_REPLACE_EXISTING|MOVEFILE_WRITE_THROUGH so the
// replacement does not return until committed to disk.
func renameFileDurablePlatform(fs FileSystem, tmp, path, dir string) (bool, error) {
	if _, isDefault := fs.(defaultFileSystem); isDefault {
		if hook := testHookSyncDir; hook != nil {
			if err := moveFileExWriteThrough(tmp, path); err != nil {
				return false, fmt.Errorf("rename temp config file %s to %s: %w", tmp, path, err)
			}
			if err := hook(dir); err != nil {
				return true, &DurablePublishSyncError{Path: path, Err: err}
			}
			return true, nil
		}
		if err := moveFileExWriteThrough(tmp, path); err != nil {
			return false, fmt.Errorf("rename temp config file %s to %s: %w", tmp, path, err)
		}
		return true, nil
	}
	if err := fs.Rename(tmp, path); err != nil {
		return false, fmt.Errorf("rename temp config file %s to %s: %w", tmp, path, err)
	}
	if dirSyncer, ok := fs.(interface{ SyncDir(string) error }); ok {
		if err := dirSyncer.SyncDir(dir); err != nil {
			return true, &DurablePublishSyncError{Path: path, Err: err}
		}
	}
	return true, nil
}

// removeFileDurablePlatform durably clears a recovery fence on Windows by first
// atomically replacing the marker file with durableFenceClearedMarkerContent
// via FlushFileBuffers + MoveFileExW(MOVEFILE_REPLACE_EXISTING|MOVEFILE_WRITE_THROUGH),
// and then removing the cleared marker best-effort. Even if power fails before
// or after os.Remove, restart reads either a missing file or "cleared\n".
func removeFileDurablePlatform(path string) error {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return nil
	}
	if err := writeConfigFileAtomicDurable(defaultFileSystem{}, path, []byte(durableFenceClearedMarkerContent), 0o600); err != nil {
		return err
	}
	_ = os.Remove(path)
	return nil
}

const (
	winDeleteAccess          = 0x00010000
	winFileShareDelete       = 0x00000004
	winFileFlagDeleteOnClose = 0x04000000
	winFileFlagWriteThrough  = 0x80000000
)

// replaceImportFileDurablePlatform atomically replaces dst with src using
// MoveFileExW(MOVEFILE_REPLACE_EXISTING|MOVEFILE_WRITE_THROUGH) so committed
// and restored import targets are durable before clearing import fences.
func replaceImportFileDurablePlatform(src, dst string) error {
	return moveFileExWriteThrough(src, dst)
}

// removeImportFileDurablePlatform deletes a newly created import target during
// rollback with write-through semantics on Windows.
func removeImportFileDurablePlatform(path string) error {
	pathPtr, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	h, err := syscall.CreateFile(
		pathPtr,
		winDeleteAccess,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|winFileShareDelete,
		nil,
		syscall.OPEN_EXISTING,
		winFileFlagDeleteOnClose|winFileFlagWriteThrough,
		0,
	)
	if err != nil {
		if err == syscall.ERROR_FILE_NOT_FOUND || err == syscall.ERROR_PATH_NOT_FOUND {
			return nil
		}
		return err
	}
	return syscall.CloseHandle(h)
}
