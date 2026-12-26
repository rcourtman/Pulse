package agentupdate

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
	"time"
)

func requireFile(t *testing.T, path, want string) {
	t.Helper()
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Fatalf("%s = %q, %v; want %q", filepath.Base(path), got, err, want)
	}
}

func requireMissing(t *testing.T, paths ...string) {
	t.Helper()
	for _, path := range paths {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s is still there: %v", filepath.Base(path), err)
		}
	}
}

func contention(op string) error {
	return &os.LinkError{Op: op, Old: "a", New: "b", Err: syscall.Errno(32)}
}

// Antivirus opens an executable that has just been written or renamed, and
// Windows then refuses to rename it for a moment.
func TestWindowsReplacementWaitsForHeldFiles(t *testing.T) {
	isolateRecoveryPlatformProbes(t)
	binary := useRecoveryPlatform(t, goOSWindows)
	_, execPath := writeTempExec(t)
	stubRecoveryProcess(t, execPath, nil)
	recordUpdateFS(t, execPath)
	held := map[string]int{}
	rename := renameFn
	renameFn = func(from, to string) error {
		if held[to]++; held[to] <= 2 {
			return contention("rename")
		}
		return rename(from, to)
	}
	oldSleep := retrySleepFn
	t.Cleanup(func() { retrySleepFn = oldSleep })
	retrySleepFn = func(context.Context, time.Duration) error { return nil }
	u := newUpdaterForTest("https://pulse.example.com")
	u.client = recoveryUpdateClient("1.1.0", binary, http.StatusOK, "")
	if err := u.performUpdateWithExecPathForVersion(context.Background(), execPath, "6.0.0"); err != nil {
		t.Fatalf("update with briefly held files: %v", err)
	}
	requireFile(t, execPath, string(binary))
	requireFile(t, execPath+".backup", "old-binary")
}

func TestWindowsSelfTestWaitsForHeldExecutable(t *testing.T) {
	useRecoveryPlatform(t, goOSWindows)
	oldCommand, oldSleep := execCommandContextFn, retrySleepFn
	t.Cleanup(func() { execCommandContextFn, retrySleepFn = oldCommand, oldSleep })
	retrySleepFn = func(context.Context, time.Duration) error { return nil }
	refusals, calls := 3, 0
	execCommandContextFn = func(_ context.Context, name string, _ ...string) *exec.Cmd {
		calls++
		cmd := selfTestHelperCommand("0")
		if calls <= refusals {
			cmd.Err = &os.PathError{Op: "fork/exec", Path: name, Err: syscall.Errno(5)}
		}
		return cmd
	}
	if err := New(Config{}).runDownloadedBinarySelfTest(context.Background(), "pulse-agent-1.exe"); err != nil || calls != 4 {
		t.Fatalf("self-test after three refused launches = %v in %d calls", err, calls)
	}
	refusals, calls = 100, 0
	if err := New(Config{}).runDownloadedBinarySelfTest(context.Background(), "pulse-agent-1.exe"); !errors.Is(err, syscall.Errno(5)) || calls != 9 {
		t.Fatalf("self-test that is always refused = %v in %d calls", err, calls)
	}
}

// When neither the new nor the old executable can be renamed into place, the
// running agent is the only thing left that can repair the service.
func TestWindowsMissingServiceExecutableIsPutBack(t *testing.T) {
	isolateRecoveryPlatformProbes(t)
	useRecoveryPlatform(t, goOSWindows)
	_, execPath := writeTempExec(t)
	stubRecoveryProcess(t, execPath, nil)
	rec := recordUpdateFS(t, execPath)
	if err := os.Rename(execPath, execPath+".backup"); err != nil {
		t.Fatal(err)
	}
	u := newUpdaterForTest("https://pulse.example.com")
	u.client = recoveryUpdateClient("1.1.0", nil, http.StatusNotFound, "")
	if err := u.performUpdateWithExecPathForVersion(context.Background(), execPath, "6.0.0"); err == nil {
		t.Fatal("download fixture succeeded")
	}
	requireFile(t, execPath, "old-binary")
	if got := rec.ops(); !reflect.DeepEqual(got, []string{"rename"}) {
		t.Fatalf("steps = %v", got)
	}
}
