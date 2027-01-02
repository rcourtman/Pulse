package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agenthelper"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentupdate"
	internalSecurityutil "github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
)

func TestHelperUpdatePreviousVersionRequiresActivatedBinary(t *testing.T) {
	t.Parallel()
	activeSHA := strings.Repeat("a", 64)
	rollbackSHA := strings.Repeat("b", 64)
	pending := &agentupdate.PendingPrivilegedUpdate{
		Activation: agenthelper.UpdateResult{
			Action:         "pending",
			ActivationID:   "pulse-agent-0123456789abcdef0123456789abcdef:0123456789abcdef",
			ActiveSHA256:   activeSHA,
			RollbackSHA256: rollbackSHA,
		},
		PreviousVersion: "1.0.0",
	}
	cases := []struct {
		name    string
		helper  bool
		pending *agentupdate.PendingPrivilegedUpdate
		running string
		want    string
	}{
		{"LocalUpdateUsesLegacyEvidence", false, nil, "", ""},
		{"HelperWithoutHandoffOverridesLegacyEvidence", true, nil, activeSHA, ""},
		{"ActivatedBinaryRunning", true, pending, activeSHA, "1.0.0"},
		{"ActivatedBinaryRunningCaseAndSpace", true, pending, " " + strings.ToUpper(activeSHA) + "\n", "1.0.0"},
		{"RollbackBinaryRunning", true, pending, rollbackSHA, ""},
		{"UnknownBinaryRunning", true, pending, strings.Repeat("c", 64), ""},
		{"RunningIdentityUnavailable", true, pending, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := helperUpdatePreviousVersion(tc.helper, tc.pending, tc.running)
			if !tc.helper {
				if got != nil {
					t.Fatal("local update lost its legacy evidence source")
				}
				return
			}
			if got == nil || *got != tc.want {
				t.Fatalf("helper evidence = %v, want explicit %q", got, tc.want)
			}
		})
	}
}

// Power can fail between the helper's commit and clearing the handoff. The
// helper then refuses a rollback, and the agent must not stop over it.
func TestPendingPrivilegedUpdateAcceptsACommitFoundAfterTheDeadline(t *testing.T) {
	t.Parallel()
	stateDir := t.TempDir()
	if err := internalSecurityutil.HardenPrivatePath(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	pending := testPendingUpdate(t, stateDir)
	pending.Activation.RollbackDeadline = time.Now().Add(-time.Minute)
	stub := &pendingUpdateSupervisorStub{
		commitResult:  agenthelper.UpdateResult{Action: "committed", ActivationID: pending.Activation.ActivationID, ActiveSHA256: pending.Activation.ActiveSHA256},
		rollbackErr:   errors.New("rollback identity does not match the pending activation"),
		commitCalls:   make(chan agenthelper.UpdateResult, 1),
		rollbackCalls: make(chan agenthelper.UpdateResult, 1),
	}
	if err := supervisePendingPrivilegedUpdate(context.Background(), stub, pending, stateDir, pending.Activation.ActiveSHA256,
		func() bool { return true }, make(chan struct{}), time.Millisecond, nil); err != nil {
		t.Fatal(err)
	}
	if loaded, err := agentupdate.LoadPendingPrivilegedUpdate(stateDir); err != nil || loaded != nil {
		t.Fatalf("handoff = %#v, %v", loaded, err)
	}
	if failedUpdateRecorded(t, stateDir) {
		t.Fatal("a committed update was held back as failed")
	}
}
