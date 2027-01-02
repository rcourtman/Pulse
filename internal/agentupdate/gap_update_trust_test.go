package agentupdate

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agenthelper"
)

// gapSignedClient serves an update whose checksum is right and whose signature
// header is the given one.
func gapSignedClient(binary []byte, signature string) *http.Client {
	served := recoveryUpdateClient("1.1.0", binary, http.StatusOK, "")
	return &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		resp, err := served.Transport.RoundTrip(r)
		if err == nil {
			resp.Header.Set(signatureHeader, signature)
		}
		return resp, err
	})}
}

// gapBadSignatures returns well-formed signatures that do not vouch for binary.
func gapBadSignatures(t *testing.T, binary []byte) map[string]string {
	t.Helper()
	trusted := configureTrustedUpdateSigningKey(t)
	_, stranger, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{
		"signed by someone else":     signedUpdateHeader(t, binary, stranger),
		"signature of another build": signedUpdateHeader(t, append([]byte("other"), binary...), trusted),
	}
}

// A Pulse server that was taken over can send any binary with a matching
// checksum. Only the release signature keeps it off every monitored machine.
func TestGapUpdateWithWrongSignatureIsNotInstalled(t *testing.T) {
	isolateRecoveryPlatformProbes(t)
	binary := useRecoveryPlatform(t, goOSLinux)
	for name, signature := range gapBadSignatures(t, binary) {
		t.Run(name, func(t *testing.T) {
			dir, execPath := writeTempExec(t)
			stubRecoveryProcess(t, execPath, nil)
			restarted := false
			restartProcessFn = func(string) error { restarted = true; return nil }
			u := newUpdaterForTest("https://pulse.example.com")
			u.client = gapSignedClient(binary, signature)
			ran := false
			u.verifyIdentityFn = func(context.Context, string, string, string) error { ran = true; return nil }
			u.selfTestFn = func(context.Context, string) error { ran = true; return nil }

			u.CheckAndUpdate(context.Background())

			if status := u.Snapshot(); status.State != UpdateStateError || status.LastSuccessAt != nil {
				t.Errorf("status = %+v, want the refusal reported", status)
			}
			if ran || restarted {
				t.Errorf("unverified binary executed = %v, agent restarted = %v", ran, restarted)
			}
			requireFile(t, execPath, "old-binary")
			requireMissing(t, execPath+".backup", filepath.Join(dir, updateTrialFile))
		})
	}
}

// The same holds for agents that update through the root helper: nothing
// unverified may be run or handed to it.
func TestGapHelperUpdateWithWrongSignatureIsNeverStaged(t *testing.T) {
	binary := useRecoveryPlatform(t, goOSLinux)
	for name, signature := range gapBadSignatures(t, binary) {
		t.Run(name, func(t *testing.T) {
			helper, u, _ := newHelperRecoveryUpdater(t, nil)
			u.client = gapSignedClient(binary, signature)
			ran := false
			u.verifyIdentityFn = func(context.Context, string, string, string) error { ran = true; return nil }
			u.selfTestFn = func(context.Context, string) error { ran = true; return nil }

			u.CheckAndUpdate(context.Background())

			if status := u.Snapshot(); status.State != UpdateStateError {
				t.Errorf("status = %+v, want the refusal reported", status)
			}
			if ran || slices.Contains(helper.events, "stage") || slices.Contains(helper.events, "activate") {
				t.Errorf("unverified binary executed = %v, helper events = %v", ran, helper.events)
			}
		})
	}
}

// gapHelper lets a test change what the root helper answers.
type gapHelper struct {
	*fakePrivilegedUpdate
	stage    func(*agenthelper.UpdateStageResult)
	activate func(*agenthelper.UpdateResult)
}

func (h *gapHelper) Stage(ctx context.Context, id, digest, version string) (agenthelper.UpdateStageResult, error) {
	result, err := h.fakePrivilegedUpdate.Stage(ctx, id, digest, version)
	if h.stage != nil {
		h.stage(&result)
	}
	return result, err
}

func (h *gapHelper) Activate(ctx context.Context, id, digest, version string) (agenthelper.UpdateResult, error) {
	result, err := h.fakePrivilegedUpdate.Activate(ctx, id, digest, version)
	if h.activate != nil {
		h.activate(&result)
		h.activation = result
	}
	return result, err
}

// If the helper activated something else, or an activation that can no longer
// be undone, the agent must go back instead of restarting into it.
func TestGapUnusableHelperActivationIsRolledBack(t *testing.T) {
	for name, change := range map[string]func(*agenthelper.UpdateResult){
		"another binary is active":    func(r *agenthelper.UpdateResult) { r.ActiveSHA256 = strings.Repeat("b", 64) },
		"rollback window has passed":  func(r *agenthelper.UpdateResult) { r.RollbackDeadline = time.Now().Add(-time.Second) },
		"no previous binary recorded": func(r *agenthelper.UpdateResult) { r.RollbackSHA256 = "" },
	} {
		t.Run(name, func(t *testing.T) {
			fake, u, exits := newHelperRecoveryUpdater(t, nil)
			u.cfg.PrivilegedUpdate = &gapHelper{fakePrivilegedUpdate: fake, activate: change}
			restarted := false
			restartProcessFn = func(string) error { restarted = true; return nil }

			u.CheckAndUpdate(context.Background())

			if restarted || len(*exits) != 0 {
				t.Errorf("restarted = %v, exits = %v, want the agent to keep running", restarted, *exits)
			}
			if !slices.Contains(fake.events, "rollback") {
				t.Errorf("helper events = %v, want a rollback", fake.events)
			}
			if pending, err := LoadPendingPrivilegedUpdate(fake.root); err != nil || pending != nil {
				t.Errorf("pending update = %+v, %v, want none", pending, err)
			}
			if status := u.Snapshot(); status.State != UpdateStateError || status.LastError == "" {
				t.Errorf("status = %+v, want the failure reported", status)
			}
		})
	}
}

// A helper that staged other bytes than the agent verified must not be told to
// activate them.
func TestGapHelperStagingOtherBytesIsNotActivated(t *testing.T) {
	fake, u, _ := newHelperRecoveryUpdater(t, nil)
	u.cfg.PrivilegedUpdate = &gapHelper{fakePrivilegedUpdate: fake, stage: func(r *agenthelper.UpdateStageResult) {
		r.SHA256 = strings.Repeat("b", 64)
	}}
	u.CheckAndUpdate(context.Background())
	if !slices.Contains(fake.events, "stage") || slices.Contains(fake.events, "activate") {
		t.Fatalf("helper events = %v, want staging without activation", fake.events)
	}
	if status := u.Snapshot(); status.State != UpdateStateError {
		t.Fatalf("status = %+v, want the failure reported", status)
	}
}

// A build the helper had to roll back must not be installed again an hour's
// worth of checks in a row, but the next release must still go in.
func TestGapHelperUpdateThatWasRolledBackIsHeldOff(t *testing.T) {
	helper, u, _ := newHelperRecoveryUpdater(t, nil)
	RecordFailedPrivilegedUpdate(helper.root, checksum(recoveryELFBinary))

	u.CheckAndUpdate(context.Background())
	if len(helper.events) != 0 {
		t.Fatalf("helper events = %v, want the failed build left alone", helper.events)
	}
	if status := u.Snapshot(); status.State != UpdateStateError || status.LastError == "" {
		t.Fatalf("status = %+v, want the reason shown", status)
	}

	u.client = recoveryUpdateClient("1.1.1", append(bytes.Clone(recoveryELFBinary), "fixed"...), http.StatusOK, "")
	u.CheckAndUpdate(context.Background())
	if !slices.Contains(helper.events, "activate") {
		t.Fatalf("helper events = %v, want the fixed build installed", helper.events)
	}
}

// If the previous version is gone there is nothing to go back to. The machine
// must keep the agent it has, not lose its only executable or stop trying.
func TestGapCrashingUpdateWithoutBackupKeepsTheExecutable(t *testing.T) {
	_, execPath, binary, rec, _ := installOnTrial(t, goOSLinux)
	if err := removeFileFn(execPath + ".backup"); err != nil {
		t.Fatal(err)
	}
	exited := false
	exitFn = func(int) { exited = true }
	rec.steps = nil
	for range maxTrialStarts() + 3 {
		RecoverCrashedUpdate(nil, &bytes.Buffer{})
	}
	requireFile(t, execPath, string(binary))
	if exited || slices.Contains(rec.ops(), "restart") {
		t.Fatalf("exited = %v, steps = %v, want the agent to carry on", exited, rec.ops())
	}
}
