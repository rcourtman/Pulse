package api

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/actionlifecycle"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// The connection to a machine drops while its agent still waits for another
// package operation to finish. The agent then gives up before it looks at any
// package, and keeps that answer. Pulse has to take it: otherwise the action
// says "running" for good, although nothing was ever changed.
func TestGapRefusalWithoutAnyObservationEndsTheAction(t *testing.T) {
	at := time.Now().UTC()
	type subject struct {
		executor ActionExecutor
		record   unified.ActionAuditRecord
		attempt  unified.ActionDispatchAttempt
	}
	encode := func(payload any) []byte {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	updateAttempt := hostUpdateDispatchAttempt(t, "act_packages", at.Add(-5*time.Second))
	updateIdentity := agentexec.HostUpdateOperationIdentity("agent-1", agentexec.HostUpdatePayload{
		RequestID: updateAttempt.ID, ActionID: updateAttempt.ActionID, Operation: updateAttempt.OperationKind, OperationVersion: updateAttempt.OperationVersion, RequestDigest: updateAttempt.RequestDigest,
	})
	cleanupAttempt := hostCleanupDispatchAttempt(t, "act_cleanup", at.Add(-5*time.Second))
	cleanupIdentity := agentexec.HostStorageCleanupOperationIdentity("agent-1", agentexec.HostStorageCleanupPayload{
		RequestID: cleanupAttempt.ID, ActionID: cleanupAttempt.ActionID, Operation: cleanupAttempt.OperationKind, OperationVersion: cleanupAttempt.OperationVersion, RequestDigest: cleanupAttempt.RequestDigest,
	})
	for name, test := range map[string]subject{
		"machine update": {
			executor: hostUpdateActionExecutor{agents: &fakeHostUpdateAgent{queryResult: terminalAPTQuery(updateIdentity, agentexec.HostUpdateReceiptKind, encode(agentexec.HostUpdateResultPayload{
				RequestID: updateAttempt.ID, ActionID: updateAttempt.ActionID, ExecutionPhase: agentexec.HostUpdatePhasePreflight,
				Verification: agentexec.HostUpdateVerificationInconclusive, ReasonCode: agentexec.ActionRefusalPackageManagerBusy, Error: "typed host update did not complete",
			}), at)}},
			record: hostUpdateActionRecord("act_packages"), attempt: updateAttempt,
		},
		"package cache cleanup": {
			executor: hostStorageCleanupActionExecutor{agents: &fakeHostStorageCleanupAgent{queryResult: terminalAPTQuery(cleanupIdentity, agentexec.HostStorageCleanupReceiptKind, encode(agentexec.HostStorageCleanupResultPayload{
				RequestID: cleanupAttempt.ID, ActionID: cleanupAttempt.ActionID, ExecutionPhase: agentexec.HostStorageCleanupPhasePreflight,
				Verification: agentexec.HostStorageCleanupVerificationInconclusive, ReasonCode: agentexec.ActionRefusalPackageManagerBusy, Error: "typed host cleanup did not complete",
			}), at)}},
			record: hostStorageCleanupActionRecord("act_cleanup"), attempt: cleanupAttempt,
		},
	} {
		t.Run(name, func(t *testing.T) {
			result, _, found, err := test.executor.(actionlifecycle.DispatchReconciler).ReconcileActionDispatch(t.Context(), test.record, test.attempt)
			if err != nil || !found {
				t.Fatalf("found %v, error %v", found, err)
			}
			execution := result.ActionResultV2.Execution
			if result.Success || execution.Status != unified.ActionExecutionNotRun || execution.ReasonCode != agentexec.ActionRefusalPackageManagerBusy {
				t.Fatalf("success %v, execution %+v", result.Success, execution)
			}
		})
	}
}
