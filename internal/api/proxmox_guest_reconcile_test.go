package api

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/actionlifecycle"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationreceipt"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// The connection to a node drops while it runs a guest action. The agent keeps
// the outcome, and Pulse asks for it instead of leaving the action "executing".
type queriedProxmoxAgent struct {
	*fakeProxmoxActionAgentCommander
	query   func(operationreceipt.Identity) operationreceipt.QueryResult
	queries int
}

func (f *queriedProxmoxAgent) QueryAgentOperation(_ context.Context, _ string, identity operationreceipt.Identity) (operationreceipt.QueryResult, error) {
	f.queries++
	return f.query(identity), nil
}

func TestLostProxmoxGuestActionEndsWithWhatTheAgentRecorded(t *testing.T) {
	const long, short = 20 * time.Minute, 20 * time.Second
	for _, tc := range []struct {
		name, operation, guestNow string
		age                       time.Duration
		vmid                      int
		mutate                    func(*agentexec.ProxmoxGuestLifecycleResultPayload)
		status                    operationreceipt.QueryStatus
		found                     bool
		wantErr                   bool
		execution                 unified.ActionExecutionStatus
		verification              unified.ActionVerificationStatus
		class                     unified.ActionEvidenceClass
	}{
		{name: "Pulse sees the guest stopped", operation: "shutdown", guestNow: "stopped", age: long, found: true,
			execution: unified.ActionExecutionSucceeded, verification: unified.ActionVerificationConfirmed, class: unified.ActionEvidenceIndependent},
		{name: "confirmed without waiting", operation: "shutdown", guestNow: "stopped", age: short, found: true,
			execution: unified.ActionExecutionSucceeded, verification: unified.ActionVerificationConfirmed, class: unified.ActionEvidenceIndependent},
		{name: "only the agent saw it", operation: "shutdown", age: long, found: true,
			execution: unified.ActionExecutionSucceeded, verification: unified.ActionVerificationInconclusive, class: unified.ActionEvidenceAgentAttested},
		{name: "the guest runs again since", operation: "shutdown", guestNow: "running", age: long, found: true,
			execution: unified.ActionExecutionSucceeded, verification: unified.ActionVerificationInconclusive, class: unified.ActionEvidenceAgentAttested},
		{name: "the request may still be checking", operation: "shutdown", guestNow: "running", age: short},
		{name: "a status cannot prove a restart", operation: "reboot", guestNow: "running", age: long, found: true,
			execution: unified.ActionExecutionSucceeded, verification: unified.ActionVerificationInconclusive, class: unified.ActionEvidenceNone},
		{name: "interrupted halfway", operation: "shutdown", age: short, found: true, mutate: func(r *agentexec.ProxmoxGuestLifecycleResultPayload) {
			r.MutationCompleted, r.ReadbackRan, r.Error = false, false, "interrupted"
		}, execution: unified.ActionExecutionInconclusive, verification: unified.ActionVerificationNotAttempted, class: unified.ActionEvidenceNone},
		{name: "another guest", operation: "shutdown", guestNow: "stopped", age: long, vmid: 161, wantErr: true},
		{name: "no record yet", operation: "shutdown", age: short, status: operationreceipt.QueryNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now().UTC()
			h := newActionTestResourceHandlers(t, &config.Config{DataPath: t.TempDir()})
			h.SetStateProvider(resourceUnifiedSeedProvider{snapshot: models.StateSnapshot{LastUpdate: now}, resources: []unified.Resource{proxmoxGuestActionResource("vm:160", unified.ResourceTypeVM, "running", now)}})
			request := agentexec.ProxmoxGuestLifecyclePayload{ActionID: "act_vm", Operation: tc.operation, GuestKind: "vm", VMID: 160, ExpectedStatus: "running"}
			if err := agentexec.BindProxmoxGuestLifecyclePayload(&request); err != nil {
				t.Fatal(err)
			}
			attempt, err := unified.NewActionDispatchAttempt("act_vm", now.Add(-tc.age))
			if err != nil {
				t.Fatal(err)
			}
			attempt, err = unified.BindActionDispatchAttempt(attempt, unified.ActionDispatchBinding{OperationKind: request.Operation, OperationVersion: request.OperationVersion, RequestDigest: request.RequestDigest, AgentID: "node-agent-1"})
			if err != nil {
				t.Fatal(err)
			}
			request.RequestID = attempt.ID
			agents := &queriedProxmoxAgent{fakeProxmoxActionAgentCommander: &fakeProxmoxActionAgentCommander{}}
			agents.query = func(identity operationreceipt.Identity) operationreceipt.QueryResult {
				if tc.status != "" {
					return operationreceipt.QueryResult{Version: operationreceipt.ProtocolVersion, Status: tc.status}
				}
				done := attempt.CreatedAt.Add(10 * time.Second)
				after := "stopped"
				if tc.operation == "reboot" {
					after = "running"
				}
				facts := agentexec.ProxmoxGuestLifecycleResultPayload{
					RequestID: request.RequestID, ActionID: request.ActionID, Operation: request.Operation, OperationVersion: request.OperationVersion,
					RequestDigest: request.RequestDigest, GuestKind: "vm", VMID: 160, ExecutionPhase: agentexec.ProxmoxGuestPhaseComplete,
					MutationStarted: true, MutationCompleted: true, ReadbackRan: true,
					Before: agentexec.ProxmoxGuestLifecycleSnapshot{Status: "running", ObservedAt: done.Add(-5 * time.Second)},
					After:  agentexec.ProxmoxGuestLifecycleSnapshot{Status: after, ObservedAt: done},
				}
				if tc.vmid != 0 {
					facts.VMID = tc.vmid
				}
				if tc.mutate != nil {
					tc.mutate(&facts)
				}
				raw, err := json.Marshal(facts)
				if err != nil {
					t.Fatal(err)
				}
				result := terminalAPTQuery(identity, agentexec.ProxmoxGuestLifecycleReceiptKind, raw, done)
				result.Record.ResultVersion = agentexec.ProxmoxGuestLifecycleReceiptVersion
				return result
			}
			observer := &fakeProxmoxGuestPostconditionObserver{}
			if tc.guestNow != "" {
				observer.observations = append(observer.observations, proxmoxGuestActionObservation(now, tc.guestNow, 30, "proxmox-control-plane:default:homelab"))
			}

			reconciler := newRoutedActionExecutor(h, newProxmoxGuestActionExecutor(h, agents, observer)).(actionlifecycle.DispatchReconciler)
			result, receipt, found, err := reconciler.ReconcileActionDispatch(t.Context(), proxmoxGuestActionRecord("act_vm", "vm:160", tc.operation), attempt)
			if (err != nil) != tc.wantErr || found != tc.found {
				t.Fatalf("found %v, error %v", found, err)
			}
			if agents.queries != 1 || len(agents.calls) != 0 {
				t.Fatalf("queries %d, commands sent %d, want one query and no command", agents.queries, len(agents.calls))
			}
			if !tc.found {
				return
			}
			if receipt.AttemptID != attempt.ID || receipt.ActionID != "act_vm" {
				t.Fatalf("receipt = %+v", receipt)
			}
			truth := result.ActionResultV2
			if truth.Execution.Status != tc.execution || truth.Verification.Status != tc.verification || truth.Verification.EvidenceClass != tc.class {
				t.Fatalf("execution %+v, verification %+v", truth.Execution, truth.Verification)
			}
		})
	}
}
