package agentupdate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

// isWindowsFileContention reports an error another process causes by holding a
// file open, as antivirus does with an executable that has just been written or
// renamed. Windows reports the same access-denied code for a lasting refusal.
func isWindowsFileContention(err error) bool {
	if runtimeGOOS != goOSWindows {
		return false
	}
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	const (
		errorAccessDenied     syscall.Errno = 5
		errorSharingViolation syscall.Errno = 32
		errorLockViolation    syscall.Errno = 33
	)
	return errno == errorAccessDenied || errno == errorSharingViolation || errno == errorLockViolation
}

// renameReplacement renames an executable, waiting up to about ten seconds for
// another Windows process to let go of it.
func renameReplacement(from, to string) error {
	return retryWindowsFileOperation(context.Background(), func() error {
		return renameFn(from, to)
	}, isWindowsFileContention)
}

// Launch and rename can both be refused while a scanner holds a newly
// downloaded executable. The caller's deadline still bounds the entire probe.
func retryWindowsFileOperation(ctx context.Context, operation func() error, isContention func(error) bool) error {
	for attempt := 1; ; attempt++ {
		err := operation()
		if err == nil || !isContention(err) || attempt == 9 {
			return err
		}
		if waitErr := retrySleepFn(ctx, time.Duration(attempt)*300*time.Millisecond); waitErr != nil {
			return errors.Join(err, waitErr)
		}
	}
}

// restoreMissingExecutable puts back a Windows service executable that an
// earlier replacement moved aside and could not return. The running process
// survives that, but the service could not start again.
func (u *Updater) restoreMissingExecutable(execPath string) error {
	if runtimeGOOS != goOSWindows {
		return nil
	}
	if _, err := os.Stat(execPath); !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	backupPath := execPath + ".backup"
	if _, err := os.Stat(backupPath); err != nil {
		return nil
	}
	if err := renameReplacement(backupPath, execPath); err != nil {
		return fmt.Errorf("the agent executable is missing and its backup could not be put back: %w", err)
	}
	u.logger.Warn().Str("path", execPath).Msg("Put the agent executable back after an interrupted update")
	return nil
}
