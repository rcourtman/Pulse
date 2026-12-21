package hostagent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
)

func TestScanAPTPackageCacheCountsOnlyRegularDebArchives(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	partial := filepath.Join(dir, "partial")
	if err := os.MkdirAll(partial, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "one.deb"), []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(partial, "two.DEB"), []byte("1234567"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lock"), []byte("not reclaimable"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "one.deb"), filepath.Join(dir, "alias.deb")); err != nil {
		t.Fatal(err)
	}

	snapshot, err := scanAPTPackageCacheAt(dir)
	if err != nil {
		t.Fatalf("scan cache: %v", err)
	}
	if snapshot.ReclaimableBytes != 12 {
		t.Fatalf("reclaimable bytes = %d, want 12", snapshot.ReclaimableBytes)
	}
	if !strings.HasPrefix(snapshot.Fingerprint, "sha256:") || len(snapshot.Fingerprint) != 71 {
		t.Fatalf("unexpected fingerprint %q", snapshot.Fingerprint)
	}
	again, err := scanAPTPackageCacheAt(dir)
	if err != nil || again.Fingerprint != snapshot.Fingerprint {
		t.Fatalf("cache fingerprint is not deterministic: first=%q second=%q err=%v", snapshot.Fingerprint, again.Fingerprint, err)
	}
}

func TestStorageCleanupSnapshotSupportsLinuxDistroIdentity(t *testing.T) {
	for _, platform := range []string{"debian", "ubuntu"} {
		t.Run(platform, func(t *testing.T) {
			manager := newStorageCleanupManager(platform, newPackageManagerLease())
			manager.lookPath = func(string) (string, error) { return "/usr/bin/apt-get", nil }
			manager.scan = func() (agentexec.HostStorageCleanupSnapshot, error) {
				return agentexec.HostStorageCleanupSnapshot{Fingerprint: "sha256:" + strings.Repeat("a", 64), ReclaimableBytes: 64 << 20}, nil
			}
			if snapshot := manager.Snapshot(context.Background(), true); !snapshot.Supported || snapshot.Provider != "apt-package-cache" || snapshot.ReclaimableBytes != 64<<20 {
				t.Fatalf("distro storage cleanup disabled: %#v", snapshot)
			}
		})
	}
}

func TestStorageCleanupManagerApplyUsesClosedAPTCatalogAndVerifiesBytes(t *testing.T) {
	before := agentexec.HostStorageCleanupSnapshot{Supported: true, Provider: "apt-package-cache", Fingerprint: "sha256:" + strings.Repeat("a", 64), ReclaimableBytes: 400, CheckedAt: time.Now().UTC()}
	after := agentexec.HostStorageCleanupSnapshot{Supported: true, Provider: "apt-package-cache", Fingerprint: "sha256:" + strings.Repeat("b", 64), ReclaimableBytes: 40, CheckedAt: time.Now().UTC()}
	snapshots := []agentexec.HostStorageCleanupSnapshot{before, after}
	var calls [][]string
	manager := newStorageCleanupManager("linux", newPackageManagerLease())
	manager.lookPath = func(string) (string, error) { return "/usr/bin/apt-get", nil }
	manager.scan = func() (agentexec.HostStorageCleanupSnapshot, error) {
		snapshot := snapshots[0]
		snapshots = snapshots[1:]
		return snapshot, nil
	}
	manager.run = func(_ context.Context, env []string, name string, args ...string) packageUpdateCommandResult {
		calls = append(calls, append([]string{name}, args...))
		if !reflect.DeepEqual(env, []string{"DEBIAN_FRONTEND=noninteractive"}) {
			t.Fatalf("unexpected environment: %#v", env)
		}
		return packageUpdateCommandResult{}
	}

	result := manager.Apply(context.Background(), agentexec.HostStorageCleanupPayload{
		RequestID:           "cleanup-1",
		Operation:           agentexec.HostStorageCleanupOperationPackageCache,
		ExpectedFingerprint: before.Fingerprint,
	})
	if !result.Success || result.Verification != agentexec.HostStorageCleanupVerificationVerified || result.ReclaimedBytes != 360 {
		t.Fatalf("unexpected result: %#v", result)
	}
	if !reflect.DeepEqual(calls, [][]string{{"apt-get", "clean"}}) {
		t.Fatalf("unexpected command catalog: %#v", calls)
	}
}

func TestStorageCleanupManagerRefusesFingerprintDriftBeforeMutation(t *testing.T) {
	manager := newStorageCleanupManager("linux", newPackageManagerLease())
	manager.lookPath = func(string) (string, error) { return "/usr/bin/apt-get", nil }
	manager.scan = func() (agentexec.HostStorageCleanupSnapshot, error) {
		return agentexec.HostStorageCleanupSnapshot{Fingerprint: "sha256:" + strings.Repeat("b", 64), ReclaimableBytes: 400}, nil
	}
	manager.run = func(context.Context, []string, string, ...string) packageUpdateCommandResult {
		t.Fatal("cleanup command must not run after fingerprint drift")
		return packageUpdateCommandResult{}
	}

	result := manager.Apply(context.Background(), agentexec.HostStorageCleanupPayload{
		RequestID:           "cleanup-drift",
		Operation:           agentexec.HostStorageCleanupOperationPackageCache,
		ExpectedFingerprint: "sha256:" + strings.Repeat("a", 64),
	})
	if result.Success || result.Verification != agentexec.HostStorageCleanupVerificationInconclusive || !strings.Contains(result.Error, "replan") {
		t.Fatalf("unexpected drift result: %#v", result)
	}
}

func TestStorageCleanupPreflightRefusesFingerprintDriftWithoutClean(t *testing.T) {
	manager := newStorageCleanupManager("linux", newPackageManagerLease())
	manager.lookPath = func(string) (string, error) { return "/usr/bin/apt-get", nil }
	manager.scan = func() (agentexec.HostStorageCleanupSnapshot, error) {
		return agentexec.HostStorageCleanupSnapshot{Fingerprint: "sha256:" + strings.Repeat("b", 64), ReclaimableBytes: 400}, nil
	}
	manager.run = func(context.Context, []string, string, ...string) packageUpdateCommandResult {
		t.Fatal("read-only preflight must not invoke apt-get clean")
		return packageUpdateCommandResult{}
	}
	req := agentexec.HostStorageCleanupPayload{RequestID: "preflight-1", ActionID: "action-1", Operation: agentexec.HostStorageCleanupOperationPackageCache, ExpectedFingerprint: "sha256:" + strings.Repeat("a", 64)}
	if err := agentexec.BindHostStorageCleanupPayload(&req); err != nil {
		t.Fatal(err)
	}
	feasible, reason := manager.Preflight(context.Background(), req)
	if feasible || reason != agentexec.ActionRefusalCleanupInventoryChanged {
		t.Fatalf("feasible=%t reason=%q", feasible, reason)
	}
}

func TestStorageCleanupManagerFailurePhasesPreserveMeasuredEffect(t *testing.T) {
	before := agentexec.HostStorageCleanupSnapshot{Supported: true, Provider: "apt-package-cache", Fingerprint: "sha256:" + strings.Repeat("a", 64), ReclaimableBytes: 400, CheckedAt: time.Now().UTC().Add(-time.Second)}
	for _, tc := range []struct {
		name          string
		cleanFails    bool
		afterBytes    int64
		wantPhase     string
		wantSuccess   bool
		wantReclaimed int64
	}{
		{name: "clean failure", cleanFails: true, afterBytes: 400, wantPhase: agentexec.HostStorageCleanupPhaseClean},
		{name: "verify failure", afterBytes: 400, wantPhase: agentexec.HostStorageCleanupPhaseVerify, wantSuccess: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager := newStorageCleanupManager("linux", newPackageManagerLease())
			manager.lookPath = func(string) (string, error) { return "/fake/apt-get", nil }
			scans := 0
			manager.scan = func() (agentexec.HostStorageCleanupSnapshot, error) {
				scans++
				if scans == 1 {
					return before, nil
				}
				return agentexec.HostStorageCleanupSnapshot{Supported: true, Provider: "apt-package-cache", Fingerprint: "sha256:" + strings.Repeat("b", 64), ReclaimableBytes: tc.afterBytes, CheckedAt: time.Now().UTC()}, nil
			}
			manager.run = func(context.Context, []string, string, ...string) packageUpdateCommandResult {
				if tc.cleanFails {
					return packageUpdateCommandResult{exitCode: 100, err: errors.New("controlled clean failure")}
				}
				return packageUpdateCommandResult{}
			}
			result := manager.Apply(context.Background(), agentexec.HostStorageCleanupPayload{RequestID: "cleanup.dispatch.1", ActionID: "cleanup", Operation: agentexec.HostStorageCleanupOperationPackageCache, ExpectedFingerprint: before.Fingerprint})
			if result.ExecutionPhase != tc.wantPhase || result.Success != tc.wantSuccess || !result.MutationStarted || result.ReclaimedBytes != tc.wantReclaimed || result.Verification != agentexec.HostStorageCleanupVerificationFailed {
				t.Fatalf("cleanup truth=%#v", result)
			}
			if err := agentexec.ValidateHostStorageCleanupResultPayload(&result); err != nil {
				t.Fatalf("agent produced invalid cleanup truth: %v", err)
			}
		})
	}
}
