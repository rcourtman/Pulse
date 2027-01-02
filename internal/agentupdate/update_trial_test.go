package agentupdate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/testutil/execfile"
)

// installOnTrial runs a real local update into a temporary directory and
// returns the executable's path, the new bytes and the restarts it asked for.
func installOnTrial(t *testing.T, goos goOS) (dir, execPath string, binary []byte, rec *fsRecorder, u *Updater) {
	t.Helper()
	isolateRecoveryPlatformProbes(t)
	binary = useRecoveryPlatform(t, goos)
	dir, execPath = writeTempExec(t)
	stubRecoveryProcess(t, execPath, nil)
	rec = recordUpdateFS(t, execPath)
	u = newUpdaterForTest("https://pulse.example.com")
	u.client = recoveryUpdateClient("1.1.0", binary, http.StatusOK, "")
	if err := u.performUpdateWithExecPathForVersion(context.Background(), execPath, "6.0.0"); err != nil {
		t.Fatalf("update: %v", err)
	}
	return dir, execPath, binary, rec, u
}

// A new version that passes its self-test but stops whenever it really starts
// must be replaced by the version it came from, and must not come straight back.
func TestCrashingUpdateGoesBackByItself(t *testing.T) {
	for _, goos := range []goOS{goOSLinux, goOSWindows} {
		t.Run(string(goos), func(t *testing.T) {
			dir, execPath, binary, rec, u := installOnTrial(t, goos)
			persistPath := filepath.Join(t.TempDir(), "pulse-agent")
			if err := execfile.Write(persistPath, []byte("old-binary"), 0o755); err != nil {
				t.Fatal(err)
			}
			u.syncPersistentBinaryCopy(execPath, persistPath, "test")
			requireFile(t, persistPath, string(binary))
			rec.steps = nil

			var log bytes.Buffer
			for start := 1; start <= maxTrialStarts(); start++ {
				RecoverCrashedUpdate([]string{"--url", "http://pulse"}, &log)
				requireFile(t, execPath, string(binary))
			}
			if len(rec.steps) != 0 {
				t.Fatalf("a version still on trial was touched: %+v", rec.steps)
			}
			RecoverCrashedUpdate([]string{"--url", "http://pulse"}, &log)

			requireFile(t, execPath, "old-binary")
			requireFile(t, persistPath, "old-binary")
			requireMissing(t, filepath.Join(dir, updateTrialFile), filepath.Join(dir, ".pulse-update-info"), execPath+".backup")
			// Windows does not restart a service that stops before it has connected
			// to the service manager, so there the process must carry on.
			ops := rec.ops()
			if restarted := ops[len(ops)-1] == "restart"; restarted != (goos != goOSWindows) {
				t.Fatalf("steps = %v, restarted = %v", ops, restarted)
			}
			if !strings.Contains(log.String(), "went back to 1.0.0") {
				t.Fatalf("log = %q", log.String())
			}

			rec.steps = nil
			err := u.performUpdateWithExecPathForVersion(context.Background(), execPath, "6.0.0")
			if err == nil || !strings.Contains(err.Error(), "previous version was put back") {
				t.Fatalf("the rolled-back version was offered again: %v", err)
			}
			if len(rec.steps) != 0 {
				t.Fatalf("a refused version was staged: %v", rec.ops())
			}
		})
	}
}

func TestUpdateTrialIgnoresProbesAndReplacedExecutables(t *testing.T) {
	dir, execPath, binary, _, _ := installOnTrial(t, goOSLinux)
	trialPath := filepath.Join(dir, updateTrialFile)
	for _, args := range [][]string{{"--version"}, {"--self-test", "--token-file", "x"}, {"--release-identity"}, {"--url", "x", "--validate-url=true"}, {"collector-lookup"}} {
		for range updateTrialMaxStarts + 2 {
			RecoverCrashedUpdate(args, &bytes.Buffer{})
		}
	}
	requireFile(t, execPath, string(binary))
	var trial updateTrial
	if err := readUpdateRecord(trialPath, &trial); err != nil || trial.Starts != 0 {
		t.Fatalf("trial after probes = %+v, %v", trial, err)
	}

	// An installer put something else there: neither count it nor undo it.
	if err := execfile.Write(execPath, []byte("installed by hand"), 0o755); err != nil {
		t.Fatal(err)
	}
	RecoverCrashedUpdate(nil, &bytes.Buffer{})
	requireFile(t, execPath, "installed by hand")
	requireMissing(t, trialPath, execPath+".backup")
}

func TestUpdateTrialEndsOnceTheNewVersionStaysUp(t *testing.T) {
	dir, execPath, binary, _, u := installOnTrial(t, goOSLinux)
	requireFile(t, execPath+".backup", "old-binary")
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	u.confirmUpdateAfter(cancelled, time.Hour)
	requireFile(t, execPath+".backup", "old-binary")

	u.confirmUpdateAfter(context.Background(), time.Millisecond)
	requireMissing(t, execPath+".backup", filepath.Join(dir, updateTrialFile))
	requireFile(t, execPath, string(binary))
}

// The last version that kept running stays the fallback when a second update
// arrives before the first has proven itself.
func TestUpdateDuringTrialKeepsProvenBackup(t *testing.T) {
	dir, execPath, binary, _, u := installOnTrial(t, goOSLinux)
	undo, err := u.beginUpdateTrial(execPath, execPath+".backup", "6.0.1", strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	requireFile(t, execPath+".backup", "old-binary")
	undo()
	var trial updateTrial
	if err := readUpdateRecord(filepath.Join(dir, updateTrialFile), &trial); err != nil || trial.SHA256 != checksum(binary) {
		t.Fatalf("lost earlier trial after failed second replacement: %+v, %v", trial, err)
	}
	requireFile(t, execPath+".backup", "old-binary")
}

func TestUpdateTrialKeepsRecoveryCopyIfExecutableCannotBeRead(t *testing.T) {
	dir, execPath, _, _, _ := installOnTrial(t, goOSLinux)
	if err := os.Rename(execPath, execPath+".saved"); err != nil {
		t.Fatal(err)
	}
	RecoverCrashedUpdate(nil, &bytes.Buffer{})
	requireFile(t, execPath+".backup", "old-binary")
	var trial updateTrial
	if err := readUpdateRecord(filepath.Join(dir, updateTrialFile), &trial); err != nil || trial.Starts != 0 {
		t.Fatalf("lost trial without evidence that the binary changed: %+v, %v", trial, err)
	}
}

func TestUpdateTrialSurvivesPowerLossBeforeSecondRename(t *testing.T) {
	dir, execPath, binary, _, u := installOnTrial(t, goOSLinux)
	// The new service has started once but has not yet proved healthy.
	RecoverCrashedUpdate(nil, &bytes.Buffer{})
	// The second journal reached disk. Simulate losing power before
	// renaming the next binary, so there is no opportunity to undo it.
	if _, err := u.beginUpdateTrial(execPath, execPath+".backup", "6.0.1", strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	RecoverCrashedUpdate(nil, &bytes.Buffer{})
	var trial updateTrial
	if err := readUpdateRecord(filepath.Join(dir, updateTrialFile), &trial); err != nil ||
		trial.SHA256 != checksum(binary) || trial.Starts != 2 || trial.Version != "6.0.0" {
		t.Fatalf("lost previous trial on reboot: %+v, %v", trial, err)
	}
	requireFile(t, execPath+".backup", "old-binary")
	for start := trial.Starts; start <= maxTrialStarts(); start++ {
		RecoverCrashedUpdate(nil, &bytes.Buffer{})
	}
	requireFile(t, execPath, "old-binary")
	requireMissing(t, filepath.Join(dir, updateTrialFile), execPath+".backup")
}

// A disk error can leave the record empty or full of zeros.
func TestDamagedTrialRecordDoesNotStopUpdates(t *testing.T) {
	for name, damaged := range map[string]string{"empty": "", "zeros": "\x00\x00\x00\x00"} {
		t.Run(name, func(t *testing.T) {
			dir, execPath, binary, _, u := installOnTrial(t, goOSLinux)
			trialPath := filepath.Join(dir, updateTrialFile)
			if err := os.WriteFile(trialPath, []byte(damaged), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := u.beginUpdateTrial(execPath, execPath+".backup", "6.0.1", strings.Repeat("a", 64)); err != nil {
				t.Fatal(err)
			}
			var trial updateTrial
			if err := readUpdateRecord(trialPath, &trial); err != nil || trial.Version != "6.0.1" {
				t.Fatalf("trial = %+v, %v", trial, err)
			}
			// The agent that runs now is the one known to work.
			requireFile(t, execPath+".backup", string(binary))
		})
	}
}

func TestUnixRollbackWithoutHardLinks(t *testing.T) {
	original := linkFn
	t.Cleanup(func() { linkFn = original })
	linkFn = func(string, string) error { return os.ErrPermission }
	_, execPath, binary, _, _ := installOnTrial(t, goOSLinux)
	requireFile(t, execPath+".backup", "old-binary")
	requireFile(t, execPath, string(binary))
	if err := restorePreviousExecutable(execPath, execPath+".backup"); err != nil {
		t.Fatal(err)
	}
	requireFile(t, execPath, "old-binary")
}

func TestWindowsSecondUpdateDoesNotDiscardAnActiveTrial(t *testing.T) {
	dir, execPath, binary, _, u := installOnTrial(t, goOSWindows)
	if _, err := u.beginUpdateTrial(execPath, execPath+".backup", "6.0.1", strings.Repeat("a", 64)); err == nil {
		t.Fatal("started another update before the running agent passed its trial")
	}
	var trial updateTrial
	if err := readUpdateRecord(filepath.Join(dir, updateTrialFile), &trial); err != nil || trial.SHA256 != checksum(binary) {
		t.Fatalf("original trial = %+v, %v", trial, err)
	}
	requireFile(t, execPath, string(binary))
	requireFile(t, execPath+".backup", "old-binary")
}

func TestWindowsRollbackFailureKeepsBothVersions(t *testing.T) {
	_, execPath, binary, rec, _ := installOnTrial(t, goOSWindows)
	rec.failRename = func(from, to string) bool { return to == execPath }
	if err := restorePreviousExecutable(execPath, execPath+".backup"); err == nil {
		t.Fatal("expected rollback to be refused")
	}
	requireFile(t, execPath, string(binary))
	requireFile(t, execPath+".backup", "old-binary")
	rec.failRename = nil
	if err := restorePreviousExecutable(execPath, execPath+".backup"); err != nil {
		t.Fatal(err)
	}
	requireFile(t, execPath, "old-binary")
	requireFile(t, execPath+".failed", string(binary))
}

func TestFailedUpdateIsTriedAgainLater(t *testing.T) {
	dir := t.TempDir()
	sum := strings.Repeat("a", 64)
	recordFailedUpdate(dir, sum)
	if err := checkFailedUpdate(dir, strings.ToUpper(sum), "v1"); err == nil {
		t.Fatal("a version that just failed was accepted")
	}
	if err := checkFailedUpdate(dir, strings.Repeat("b", 64), "v2"); err != nil {
		t.Fatalf("a different build was refused: %v", err)
	}
	var failed failedUpdate
	path := filepath.Join(dir, failedUpdateFile)
	for want := 2; want <= 12; want++ {
		recordFailedUpdate(dir, sum)
		if err := readUpdateRecord(path, &failed); err != nil || failed.Failures != want {
			t.Fatalf("failure %d = %+v, %v", want, failed, err)
		}
	}
	if wait := time.Until(failed.RetryAt); wait > failedUpdateMaxDelay || wait < failedUpdateMaxDelay-time.Minute {
		t.Fatalf("wait after many failures = %v", wait)
	}
	for _, retryAt := range []time.Time{time.Now().Add(-time.Second), time.Now().Add(72 * time.Hour)} {
		failed.RetryAt = retryAt
		if err := writeUpdateRecord(path, failed); err != nil {
			t.Fatal(err)
		}
		if err := checkFailedUpdate(dir, sum, "v1"); err != nil {
			t.Fatalf("retry at %v refused: %v", retryAt, err)
		}
	}
}

func TestTrialRecordsTheDownloadedExecutable(t *testing.T) {
	dir, _, binary, _, _ := installOnTrial(t, goOSLinux)
	sum := sha256.Sum256(binary)
	var trial updateTrial
	if err := readUpdateRecord(filepath.Join(dir, updateTrialFile), &trial); err != nil || trial.SHA256 != hex.EncodeToString(sum[:]) || trial.Version != "6.0.0" {
		t.Fatalf("trial = %+v, %v", trial, err)
	}
}

// Reboots and service restarts soon after an update say nothing against it.
func TestCleanStopsDoNotUseUpTheTrial(t *testing.T) {
	dir, execPath, binary, _, u := installOnTrial(t, goOSLinux)
	u.cfg.Disabled = false
	starts := func() int {
		var trial updateTrial
		if err := readUpdateRecord(filepath.Join(dir, updateTrialFile), &trial); err != nil {
			t.Fatal(err)
		}
		return trial.Starts
	}
	for range updateTrialMaxStarts + 2 {
		RecoverCrashedUpdate(nil, &bytes.Buffer{})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		u.RunLoop(ctx)
	}
	requireFile(t, execPath, string(binary))
	if got := starts(); got != 0 {
		t.Fatalf("starts after clean stops = %d", got)
	}

	RecoverCrashedUpdate(nil, &bytes.Buffer{})
	failed, fail := context.WithCancelCause(context.Background())
	fail(errors.New("host module stopped"))
	u.RunLoop(failed)
	if got := starts(); got != 1 {
		t.Fatalf("starts after a failed module = %d", got)
	}
}

// A process that updates itself just as its own two minutes end must not
// confirm the version it has only just written.
func TestReplacedProcessDoesNotConfirmItsReplacement(t *testing.T) {
	dir, execPath, _, _, u := installOnTrial(t, goOSLinux)
	trialPath := filepath.Join(dir, updateTrialFile)
	record, err := os.ReadFile(trialPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(trialPath); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		u.confirmUpdateAfter(context.Background(), 300*time.Millisecond)
	}()
	time.Sleep(100 * time.Millisecond)
	if err := os.WriteFile(trialPath, record, 0o600); err != nil {
		t.Fatal(err)
	}
	<-done
	requireFile(t, execPath+".backup", "old-binary")
}
