package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agenthelper"
	internalSecurityutil "github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
)

func TestFailingUpdateCommitIsNotRetriedOnEveryPoll(t *testing.T) {
	t.Parallel()
	stateDir := t.TempDir()
	if err := internalSecurityutil.HardenPrivatePath(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	pending := testPendingUpdate(t, stateDir)
	stub := &pendingUpdateSupervisorStub{
		commitErr:     errors.New("helper is not answering"),
		commitCalls:   make(chan agenthelper.UpdateResult, 1000),
		rollbackCalls: make(chan agenthelper.UpdateResult, 1),
	}
	accepted := make(chan struct{})
	close(accepted)
	const poll = 10 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 50*poll)
	defer cancel()
	_ = supervisePendingPrivilegedUpdate(ctx, stub, pending, stateDir, pending.Activation.ActiveSHA256,
		func() bool { return true }, accepted, poll, nil)
	// One try at once and one after each 20 polls.
	if got := len(stub.commitCalls); got < 2 || got > 4 {
		t.Errorf("commit was tried %d times in 50 polls, want 2 or 3", got)
	}
}
