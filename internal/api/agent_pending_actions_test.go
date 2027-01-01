package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

type linkedApprovalsProvider struct {
	staticApprovalsProvider
	actionIDs map[string]struct{}
}

func (p linkedApprovalsProvider) PendingApprovalActionIDs(string) map[string]struct{} {
	return p.actionIDs
}

func recordAgentTestAction(t *testing.T, store unified.ResourceStore, id, resourceID string, state unified.ActionState, expiresIn time.Duration) {
	t.Helper()
	now := time.Now().UTC()
	if err := store.RecordActionAudit(unified.ActionAuditRecord{
		ID:        id,
		CreatedAt: now,
		UpdatedAt: now,
		State:     state,
		Request: unified.ActionRequest{
			RequestID:      "req-" + id,
			ResourceID:     resourceID,
			CapabilityName: "restart",
			Reason:         "restart workload",
			RequestedBy:    "agent:test",
			Actor:          unified.ActionActor{SubjectID: "agent:test", Kind: unified.ActionActorService, CredentialID: "service:test", OrgID: "default"},
		},
		Plan: unified.ActionPlan{
			ActionID:         id,
			RequestID:        "req-" + id,
			RequiresApproval: true,
			ApprovalPolicy:   unified.ApprovalAdmin,
			PlannedAt:        now,
			ExpiresAt:        now.Add(expiresIn),
		},
	}); err != nil {
		t.Fatalf("RecordActionAudit(%s): %v", id, err)
	}
}

func getAgentJSON(t *testing.T, handler http.HandlerFunc, path string, out any) {
	t.Helper()
	rec := httptest.NewRecorder()
	serveWithAgentCommandDisclosure(handler, rec, httptest.NewRequest(http.MethodGet, path, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s: status %d, body=%s", path, rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
}

func TestAgentContextListsPlannedActionsWaitingForApproval(t *testing.T) {
	h, _ := agentContextFixtureHandlers(t, "vm:101")
	store, err := h.resources.getStore("default")
	if err != nil {
		t.Fatal(err)
	}
	recordAgentTestAction(t, store, "act-waiting", "vm:101", unified.ActionStatePending, time.Minute)
	recordAgentTestAction(t, store, "act-stale", "vm:101", unified.ActionStatePending, -time.Minute)
	recordAgentTestAction(t, store, "act-elsewhere", "vm:202", unified.ActionStatePending, time.Minute)
	recordAgentTestAction(t, store, "act-linked", "vm:101", unified.ActionStatePending, time.Minute)
	h.SetApprovalsProvider(linkedApprovalsProvider{
		staticApprovalsProvider: staticApprovalsProvider{byResource: map[string][]AgentResourceApprovalSummary{
			"vm:101": {{ID: "approval-1", RiskLevel: "low"}},
		}},
		actionIDs: map[string]struct{}{"act-linked": {}},
	})

	var bundle AgentResourceContext
	getAgentJSON(t, h.HandleResourceContext, "/api/agent/resource-context/vm:101", &bundle)
	if len(bundle.PendingApprovals) != 2 {
		t.Fatalf("pendingApprovals = %+v; want approval-1 and act-waiting", bundle.PendingApprovals)
	}
	got := bundle.PendingApprovals[1]
	if got.ID != "act-waiting" || got.RiskLevel != "medium" || got.RequestedBy != "agent:test" || got.ExpiresAt.IsZero() {
		t.Fatalf("planned action projected as %+v", got)
	}

	var fleet AgentFleetContext
	getAgentJSON(t, h.HandleFleetContext, "/api/agent/fleet-context", &fleet)
	if len(fleet.Resources) != 1 || fleet.Resources[0].PendingApprovalCount != 2 {
		t.Fatalf("fleet = %+v; want pendingApprovalCount 2", fleet.Resources)
	}

	var status AgentOperationsLoopStatus
	getAgentJSON(t, h.HandleOperationsLoopStatus, "/api/agent/patrol-control/status", &status)
	if status.PendingApprovalCount != 2 {
		t.Fatalf("patrol control pendingApprovalCount = %d; want 2", status.PendingApprovalCount)
	}
}

func TestAgentContextDoesNotReportUnrunActionsAsFailures(t *testing.T) {
	cases := map[unified.ActionState]struct {
		status unified.ActionExecutionStatus
		reason string
	}{
		unified.ActionStatePlanned:   {unified.ActionExecutionNotRun, "action_planned"},
		unified.ActionStatePending:   {unified.ActionExecutionNotRun, "awaiting_approval"},
		unified.ActionStateApproved:  {unified.ActionExecutionNotRun, "awaiting_execution"},
		unified.ActionStateRejected:  {unified.ActionExecutionNotRun, "action_rejected"},
		unified.ActionStateExpired:   {unified.ActionExecutionNotRun, "plan_expired"},
		unified.ActionStateExecuting: {unified.ActionExecutionInconclusive, "execution_in_progress"},
	}
	for state, want := range cases {
		got := projectAgentResourceActions([]unified.ActionAuditRecord{{ID: "act-1", State: state}})[0]
		if got.Success || got.ErrorMessage != "" {
			t.Errorf("%s: success=%v errorMessage=%q; want no outcome yet", state, got.Success, got.ErrorMessage)
		}
		if got.ActionResultV2 == nil || got.ActionResultV2.Execution.Status != want.status || got.ActionResultV2.Execution.ReasonCode != want.reason {
			t.Errorf("%s: execution = %+v; want %s/%s", state, got.ActionResultV2, want.status, want.reason)
		}
	}
	stale := projectAgentResourceActions([]unified.ActionAuditRecord{{
		ID: "act-1", State: unified.ActionStatePending, Plan: unified.ActionPlan{ExpiresAt: time.Now().Add(-time.Minute)},
	}})[0]
	if got := stale.ActionResultV2.Execution.ReasonCode; got != "plan_expired" {
		t.Errorf("pending action past its plan expiry: reason = %q; want plan_expired", got)
	}
	finished := projectAgentResourceActions([]unified.ActionAuditRecord{{ID: "act-1", State: unified.ActionStateCompleted}})[0]
	if finished.ErrorMessage == "" {
		t.Error("a finished action without a stored result must still say the result is missing")
	}
}
