package actionlifecycle

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func gapPlan(t *testing.T, service *Service, requestID string) unified.ActionPlan {
	t.Helper()
	request := restartRequest()
	request.RequestID = requestID
	plan, err := service.Plan(context.Background(), "default", request, testActionActor("requester", "default"))
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	return plan
}

func gapDecide(t *testing.T, service *Service, actionID, who string, outcome unified.ApprovalOutcome) (unified.ActionAuditRecord, error) {
	t.Helper()
	return service.Decide(context.Background(), "default", actionID, testActionDecision(t, service, "default", actionID, unified.ActionApprovalRecord{
		Actor: who, Method: unified.MethodAPI, Outcome: outcome,
	}))
}

func gapApprove(t *testing.T, service *Service, actionID, who string) {
	t.Helper()
	if _, err := gapDecide(t, service, actionID, who, unified.OutcomeApproved); err != nil {
		t.Fatalf("approve as %s: %v", who, err)
	}
}

func gapExecute(service *Service, actionID string) (unified.ActionAuditRecord, error) {
	return service.Execute(context.Background(), "default", actionID, testActionActor("operator", "default"), "")
}

func gapExecuteUnderPolicy(service *Service, actionID string) (unified.ActionAuditRecord, error) {
	return service.ExecuteUnderPolicy(context.Background(), "default", actionID, "pulse_patrol_policy", func(_ context.Context, record unified.ActionAuditRecord, at time.Time) (unified.ActionPolicyAuthorizationLease, string, error) {
		return policyTestLease(record, at), "policy", nil
	})
}

// Somebody said no. Neither a run request, a second person's approval nor
// Patrol's automatic policy may turn that into a restart.
func TestRejectedActionCannotBeApprovedOrRunAfterwards(t *testing.T) {
	t.Parallel()
	env := newServiceEnv(t, testResource(time.Now().UTC(), unified.ApprovalAdmin))
	plan := gapPlan(t, env.service, "rejected")
	if _, err := gapDecide(t, env.service, plan.ActionID, "operator", unified.OutcomeRejected); err != nil {
		t.Fatalf("reject: %v", err)
	}

	if _, err := gapDecide(t, env.service, plan.ActionID, "second-operator", unified.OutcomeApproved); err == nil {
		t.Error("a rejected action was approved by somebody else")
	}
	if _, err := gapExecute(env.service, plan.ActionID); err == nil {
		t.Error("a rejected action was accepted for execution")
	}
	if _, err := gapExecuteUnderPolicy(env.service, plan.ActionID); err == nil {
		t.Error("automatic policy accepted a rejected action")
	}
	if env.executor.calls != 0 {
		t.Fatalf("a rejected action ran %d times", env.executor.calls)
	}
	if record := mustActionRecord(t, env.service, plan.ActionID); record.State != unified.ActionStateRejected {
		t.Fatalf("the rejection was replaced by state %q", record.State)
	}
}

// A plan that needs two people must not run on the first one's approval.
func TestActionNeedingTwoApprovalsDoesNotRunOnOne(t *testing.T) {
	t.Parallel()
	env := newServiceEnv(t, testResource(time.Now().UTC(), unified.ApprovalAdmin))
	requirement := unified.ApprovalRequirementForFloor(unified.ApprovalAdmin)
	requirement.Quorum = 2
	plan, err := env.service.PlanWithOptions(context.Background(), "default", restartRequest(), PlanOptions{
		Actor: testActionActor("requester", "default"), ApprovalRequirement: &requirement,
	})
	if err != nil {
		t.Fatal(err)
	}
	gapApprove(t, env.service, plan.ActionID, "admin-one")
	if _, err := gapExecute(env.service, plan.ActionID); !errors.Is(err, unified.ErrActionNotApproved) || env.executor.calls != 0 {
		t.Fatalf("ran on one of two approvals: calls=%d err=%v", env.executor.calls, err)
	}
	gapApprove(t, env.service, plan.ActionID, "admin-two")
	if record, err := gapExecute(env.service, plan.ActionID); err != nil || record.State != unified.ActionStateCompleted || env.executor.calls != 1 {
		t.Fatalf("both approvals given: state=%q calls=%d err=%v", record.State, env.executor.calls, err)
	}
}

// When Pulse cannot tell whether the emergency stop is on, it must behave as
// if it were: nobody can approve, run or resume an action.
func TestUnreadableEmergencyStopSendsNothing(t *testing.T) {
	t.Parallel()
	unreadable := func(string) (bool, error) { return false, errors.New("settings unreadable") }
	for name, attempt := range map[string]func(*testing.T, *serviceEnv, string) error{
		"approval": func(t *testing.T, env *serviceEnv, id string) error {
			env.service.EmergencyStop = unreadable
			_, err := gapDecide(t, env.service, id, "operator", unified.OutcomeApproved)
			if record := mustActionRecord(t, env.service, id); record.State != unified.ActionStatePending {
				t.Errorf("approval was recorded: state=%q", record.State)
			}
			return err
		},
		"person": func(t *testing.T, env *serviceEnv, id string) error {
			gapApprove(t, env.service, id, "operator")
			env.service.EmergencyStop = unreadable
			_, err := gapExecute(env.service, id)
			return err
		},
		"policy": func(_ *testing.T, env *serviceEnv, id string) error {
			env.service.EmergencyStop = unreadable
			_, err := gapExecuteUnderPolicy(env.service, id)
			return err
		},
		"policy, lost while the agent answers": func(_ *testing.T, env *serviceEnv, id string) error {
			reads := 0
			env.service.EmergencyStop = func(org string) (bool, error) {
				if reads++; reads > 1 {
					return unreadable(org)
				}
				return false, nil
			}
			_, err := gapExecuteUnderPolicy(env.service, id)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			env := newServiceEnv(t, testResource(time.Now().UTC(), unified.ApprovalAdmin))
			plan := gapPlan(t, env.service, "unreadable-stop")
			if err := attempt(t, env, plan.ActionID); err == nil {
				t.Error("accepted while the emergency stop could not be read")
			}
			if env.executor.calls != 0 {
				t.Fatalf("executor calls=%d, want 0", env.executor.calls)
			}
			// Nor may it look as if it were running, which nothing would end.
			if record := mustActionRecord(t, env.service, plan.ActionID); record.State == unified.ActionStateExecuting {
				t.Error("the refused action is shown as running")
			}
		})
	}

	// An action admitted just before a restart, not yet sent.
	t.Run("recovery after a restart", func(t *testing.T) {
		env := newServiceEnv(t, testResource(time.Now().UTC(), unified.ApprovalNone))
		id := gapQueueExecuting(t, env, "queued")
		env.service.EmergencyStop = unreadable
		if _, err := env.service.RecoverExecutingActions(context.Background(), "default", "system:recovery", 10); err != nil {
			t.Fatal(err)
		}
		if env.executor.calls != 0 {
			t.Fatalf("recovery sent action %s while the stop could not be read", id)
		}
	})
}

// gapQueueExecuting stores an action as a crash leaves it between admission
// and dispatch.
func gapQueueExecuting(t *testing.T, env *serviceEnv, requestID string) string {
	t.Helper()
	plan := gapPlan(t, env.service, requestID)
	now := time.Now().UTC()
	started, event, err := unified.BeginActionExecution(mustActionRecord(t, env.service, plan.ActionID), "operator", now)
	if err != nil {
		t.Fatal(err)
	}
	attempt, err := unified.NewActionDispatchAttempt(started.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := env.store.RecordActionExecutionAdmission(started, event, attempt); err != nil {
		t.Fatal(err)
	}
	return started.ID
}

// An approval belongs to the plan the person read. After that plan expires,
// its refreshed replacement must be approved again before anything runs.
func TestRefreshedPlanDoesNotInheritTheExpiredPlansApproval(t *testing.T) {
	t.Parallel()
	env := newServiceEnv(t, testResource(time.Now().UTC(), unified.ApprovalAdmin))
	plan := gapPlan(t, env.service, "approved-then-expired")
	gapApprove(t, env.service, plan.ActionID, "operator")

	env.service.Now = func() time.Time { return plan.ExpiresAt }
	if _, err := gapExecute(env.service, plan.ActionID); !errors.Is(err, unified.ErrActionPlanExpired) {
		t.Fatalf("expired approval: err=%v", err)
	}
	if _, err := gapExecuteUnderPolicy(env.service, plan.ActionID); !errors.Is(err, unified.ErrActionPlanExpired) {
		t.Fatalf("expired approval under policy: err=%v", err)
	}
	env.service.Now = nil

	replacement, err := env.service.Refresh(context.Background(), "default", plan.ActionID, testActionActor("operator", "default"))
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if replacement.State != unified.ActionStatePending || len(replacement.Approvals) != 0 {
		t.Fatalf("replacement starts as %q with %d approvals", replacement.State, len(replacement.Approvals))
	}
	if _, err := gapExecute(env.service, replacement.ID); !errors.Is(err, unified.ErrActionNotApproved) || env.executor.calls != 0 {
		t.Fatalf("replacement ran unapproved: calls=%d err=%v", env.executor.calls, err)
	}
}

// Refreshing a plan that is still good would leave two live copies of the same
// action, each able to restart the machine.
func TestRefreshRefusesAPlanThatIsStillValid(t *testing.T) {
	t.Parallel()
	env := newServiceEnv(t, testResource(time.Now().UTC(), unified.ApprovalAdmin))
	plan := gapPlan(t, env.service, "still-valid")
	gapApprove(t, env.service, plan.ActionID, "operator")
	if _, err := env.service.Refresh(context.Background(), "default", plan.ActionID, testActionActor("operator", "default")); !errors.Is(err, ErrActionRefreshNotAllowed) {
		t.Fatalf("Refresh err=%v", err)
	}
	records, err := env.service.List("default", ActionListPending, 10)
	if err != nil || len(records) != 1 || records[0].ID != plan.ActionID {
		t.Fatalf("open actions=%d err=%v, want only the approved plan", len(records), err)
	}
}

// rewrittenStore hands back an approved action whose stored request no longer
// says what was approved.
type rewrittenStore struct {
	unified.ResourceStore
	rewrite func(*unified.ActionAuditRecord)
}

func (s *rewrittenStore) GetActionAudit(id string) (unified.ActionAuditRecord, bool, error) {
	record, found, err := s.ResourceStore.GetActionAudit(id)
	if found && s.rewrite != nil {
		s.rewrite(&record)
	}
	return record, found, err
}

// What runs is what was approved. A graceful restart that was approved must
// not run as a forced one, on another machine, or with a longer life.
func TestApprovedPlanChangedAfterwardsDoesNotRun(t *testing.T) {
	t.Parallel()
	for name, rewrite := range map[string]func(*unified.ActionAuditRecord){
		"nothing":    nil,
		"parameters": func(r *unified.ActionAuditRecord) { r.Request.Params = map[string]any{"mode": "force"} },
		"machine":    func(r *unified.ActionAuditRecord) { r.Request.ResourceID = "vm:43" },
		"plan hash":  func(r *unified.ActionAuditRecord) { r.Plan.PlanHash = "sha256:other" },
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Now().UTC()
			env := newServiceEnv(t, testResource(now, unified.ApprovalAdmin))
			other := testResource(now, unified.ApprovalAdmin)
			other.ID, other.Name = "vm:43", "db-43"
			env.registry.IngestResources([]unified.Resource{other})
			store := &rewrittenStore{ResourceStore: env.store}
			env.service.Store = func(string) (Store, error) { return store, nil }
			plan := gapPlan(t, env.service, "changed")
			gapApprove(t, env.service, plan.ActionID, "operator")
			store.rewrite = rewrite

			_, err := gapExecute(env.service, plan.ActionID)
			if rewrite == nil {
				if err != nil || env.executor.calls != 1 || env.executor.received.Request.Params["mode"] != "graceful" {
					t.Fatalf("unchanged plan: calls=%d err=%v", env.executor.calls, err)
				}
				return
			}
			if err == nil || env.executor.calls != 0 {
				t.Fatalf("a changed plan ran: calls=%d err=%v", env.executor.calls, err)
			}
		})
	}
}

// Between Patrol planning a fix and running it by itself, the machine may have
// gone, changed, or been locked by the operator.
func TestAutomaticRunRechecksTheMachineAndItsLock(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		change func(*testing.T, *serviceEnv)
		want   error
	}{
		"machine removed": {func(_ *testing.T, env *serviceEnv) { env.registry = unified.NewRegistry(env.store) }, unified.ErrActionPlanDrift},
		"capability changed": {func(_ *testing.T, env *serviceEnv) {
			changed := testResource(time.Now().UTC(), unified.ApprovalAdmin)
			changed.Capabilities[0].InternalHandler = "proxmox.vm.reset"
			changed.Capabilities[0].Description = "Reset the VM"
			env.registry = unified.NewRegistry(env.store)
			env.registry.IngestResources([]unified.Resource{changed})
		}, unified.ErrActionPlanDrift},
		"operator lock": {func(t *testing.T, env *serviceEnv) {
			if err := saveRemediationLock(env.store); err != nil {
				t.Fatal(err)
			}
		}, unified.ErrResourceRemediationLocked},
	} {
		t.Run(name, func(t *testing.T) {
			env := newServiceEnv(t, testResource(time.Now().UTC(), unified.ApprovalAdmin))
			plan := gapPlan(t, env.service, "automatic")
			test.change(t, env)
			record, err := gapExecuteUnderPolicy(env.service, plan.ActionID)
			if !errors.Is(err, test.want) || env.executor.calls != 0 || record.State != unified.ActionStateFailed {
				t.Fatalf("state=%q calls=%d err=%v, want a recorded refusal: %v", record.State, env.executor.calls, err, test.want)
			}
		})
	}
}

// An operator closed a stuck action by hand. The agent's answer arriving after
// that must not reopen it, rewrite the outcome or announce a second one.
func TestLateAgentAnswerDoesNotOverwriteAForceFailedAction(t *testing.T) {
	t.Parallel()
	executor := &blockingExecutor{entered: make(chan struct{}), release: make(chan struct{})}
	store := unified.NewMemoryStore()
	service := serviceForStore(t, store, testResource(time.Now().UTC(), unified.ApprovalNone), executor)
	var announced atomic.Int32
	service.OnActionCompleted = func(string, unified.ActionAuditRecord) { announced.Add(1) }
	plan := gapPlan(t, service, "slow-agent")

	type outcome struct {
		record unified.ActionAuditRecord
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		record, err := gapExecute(service, plan.ActionID)
		done <- outcome{record, err}
	}()
	<-executor.entered
	_, forceErr := service.ForceFail("default", plan.ActionID, "operator", "checked by hand")
	close(executor.release)
	late := <-done
	if forceErr != nil {
		t.Fatalf("ForceFail: %v", forceErr)
	}
	if late.err != nil || late.record.State != unified.ActionStateFailed {
		t.Fatalf("late answer returned state=%q err=%v, want the operator's outcome", late.record.State, late.err)
	}
	record := mustActionRecord(t, service, plan.ActionID)
	if truth := unified.CanonicalActionResultV2(record); record.State != unified.ActionStateFailed || truth.Execution.ReasonCode != ForceFailReasonCode {
		t.Fatalf("stored state=%q reason=%q", record.State, truth.Execution.ReasonCode)
	}
	if got := announced.Load(); got != 1 {
		t.Fatalf("completion announced %d times, want once", got)
	}
}

// receiptExecutor loses every answer, then reconciles from the receipts the
// test gives it, by action.
type receiptExecutor struct {
	executions int
	answers    map[string]func(unified.ActionDispatchAttempt) (unified.ActionDispatchReceipt, error)
}

func (e *receiptExecutor) ExecuteAction(context.Context, unified.ActionAuditRecord) (*unified.ExecutionResult, error) {
	e.executions++
	return nil, errors.New("connection lost")
}

func (e *receiptExecutor) ReconcileActionDispatch(_ context.Context, record unified.ActionAuditRecord, attempt unified.ActionDispatchAttempt) (*unified.ExecutionResult, unified.ActionDispatchReceipt, bool, error) {
	receipt, err := e.answers[record.ID](attempt)
	if err != nil {
		return nil, unified.ActionDispatchReceipt{}, false, err
	}
	return &unified.ExecutionResult{Success: true}, receipt, true, nil
}

// After a restart Pulse asks each agent what became of its action. An agent
// that cannot answer must not keep the others stuck in "running", and an
// answer about a different action must not mark this one as done.
func TestRecoverySettlesOnlyActionsWithTheirOwnReceipt(t *testing.T) {
	t.Parallel()
	store := unified.NewMemoryStore()
	executor := &receiptExecutor{answers: map[string]func(unified.ActionDispatchAttempt) (unified.ActionDispatchReceipt, error){}}
	service := serviceForStore(t, store, testResource(time.Now().UTC(), unified.ApprovalNone), executor)
	own := func(attempt unified.ActionDispatchAttempt) (unified.ActionDispatchReceipt, error) {
		return unified.ActionDispatchReceipt{AttemptID: attempt.ID, ActionID: attempt.ActionID, TransportRequestID: attempt.ID, ReceivedAt: time.Now().UTC()}, nil
	}
	want := map[string]unified.ActionState{}
	add := func(requestID string, state unified.ActionState, answer func(unified.ActionDispatchAttempt) (unified.ActionDispatchReceipt, error)) {
		plan := gapPlan(t, service, requestID)
		executor.answers[plan.ActionID] = answer
		want[plan.ActionID] = state
		if _, err := gapExecute(service, plan.ActionID); err == nil {
			t.Fatal("the lost answer was reported as success")
		}
	}
	unreachable := func(unified.ActionDispatchAttempt) (unified.ActionDispatchReceipt, error) {
		return unified.ActionDispatchReceipt{}, errors.New("agent offline")
	}
	// The good answers surround the bad ones, whichever way records are listed.
	add("first", unified.ActionStateCompleted, own)
	add("offline", unified.ActionStateExecuting, unreachable)
	add("wrong-action", unified.ActionStateExecuting, func(attempt unified.ActionDispatchAttempt) (unified.ActionDispatchReceipt, error) {
		receipt, _ := own(attempt)
		receipt.ActionID = "act_other"
		return receipt, nil
	})
	add("wrong-attempt", unified.ActionStateExecuting, func(attempt unified.ActionDispatchAttempt) (unified.ActionDispatchReceipt, error) {
		receipt, _ := own(attempt)
		receipt.AttemptID = "attempt_other"
		return receipt, nil
	})
	add("last", unified.ActionStateCompleted, own)

	if _, err := service.RecoverExecutingActions(context.Background(), "default", "system:recovery", 10); err != nil {
		t.Fatal(err)
	}
	for id, state := range want {
		if record := mustActionRecord(t, service, id); record.State != state {
			t.Errorf("%s: state=%q, want %q", record.Request.RequestID, record.State, state)
		}
	}
	if executor.executions != len(want) {
		t.Fatalf("executions=%d, want %d: recovery ran something again", executor.executions, len(want))
	}
}
