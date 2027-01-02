package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/actionlifecycle"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// gapActionPost sends an operator's POST /api/actions/{id}/{step} to handler.
func gapActionPost(handler http.HandlerFunc, actionID, step, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/api/actions/"+actionID+"/"+step, strings.NewReader(body))
	request.SetPathValue("id", actionID)
	response := httptest.NewRecorder()
	handler(response, actionHandlerTestRequest(request, "operator@example.com"))
	return response
}

func gapActionState(t *testing.T, h *ResourceHandlers, actionID string) unified.ActionState {
	t.Helper()
	record, found, err := h.ActionLifecycle().Get("default", actionID)
	if err != nil || !found {
		t.Fatalf("action %q: found=%v err=%v", actionID, found, err)
	}
	return record.State
}

func gapPolicy(snapshot *PatrolActionPolicySnapshot, err *error) PatrolActionPolicyProvider {
	return func(context.Context, string) (PatrolActionPolicySnapshot, error) { return *snapshot, *err }
}

var (
	gapFullMode   = PatrolActionPolicySnapshot{EffectiveAutonomyLevel: "full", FullModeUnlocked: true}
	gapAskingMode = PatrolActionPolicySnapshot{EffectiveAutonomyLevel: "approval"}
)

// The operator rejected Patrol's fix. Patrol proposing the same fix again
// after its mode was raised must not carry it out.
func TestRejectedPatrolFixStaysRejectedWhenPatrolMayActAlone(t *testing.T) {
	h, executor := newPatrolBrokerTestHandlers(t, unified.ApprovalAdmin)
	mode, policyErr := gapAskingMode, error(nil)
	broker := NewPatrolActionBroker("default", h, gapPolicy(&mode, &policyErr))
	first, err := broker.Submit(context.Background(), patrolTestProposal())
	if err != nil {
		t.Fatal(err)
	}
	if response := gapActionPost(h.HandleDecideAction, first.ActionID, "decision", `{"outcome":"rejected","reason":"not now"}`); response.Code != http.StatusOK {
		t.Fatalf("reject: %d %s", response.Code, response.Body)
	}
	mode = gapFullMode
	again, err := broker.Submit(context.Background(), patrolTestProposal())
	if err != nil || again.ActionID != first.ActionID || again.State != string(unified.ActionStateRejected) {
		t.Fatalf("proposed again: action=%q state=%q err=%v", again.ActionID, again.State, err)
	}
	if executor.calls != 0 || gapActionState(t, h, first.ActionID) != unified.ActionStateRejected {
		t.Fatalf("a rejected fix ran: calls=%d", executor.calls)
	}
}

// When Pulse cannot read how much Patrol may do alone, Patrol asks.
func TestPatrolFixWaitsWhenItsPolicyCannotBeRead(t *testing.T) {
	for name, policy := range map[string]func() PatrolActionPolicyProvider{
		"while planning": func() PatrolActionPolicyProvider {
			mode, err := gapFullMode, errors.New("settings unreadable")
			return gapPolicy(&mode, &err)
		},
		"just before running": func() PatrolActionPolicyProvider {
			reads := 0
			return func(context.Context, string) (PatrolActionPolicySnapshot, error) {
				if reads++; reads > 1 {
					return gapFullMode, errors.New("settings unreadable")
				}
				return gapFullMode, nil
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, executor := newPatrolBrokerTestHandlers(t, unified.ApprovalAdmin)
			disposition, err := NewPatrolActionBroker("default", h, policy()).Submit(context.Background(), patrolTestProposal())
			if err != nil {
				t.Fatal(err)
			}
			if executor.calls != 0 || disposition.State == string(unified.ActionStateCompleted) {
				t.Fatalf("Patrol acted alone: state=%q calls=%d", disposition.State, executor.calls)
			}
		})
	}
}

// An operator's refresh replaces only the plan they were looking at, only once
// it no longer holds, and the replacement waits for approval even where Patrol
// may otherwise act alone.
func TestRefreshOverHTTPNeverRunsOrDuplicatesAPatrolFix(t *testing.T) {
	h, executor := newPatrolBrokerTestHandlers(t, unified.ApprovalAdmin)
	mode, policyErr := gapAskingMode, error(nil)
	policy := gapPolicy(&mode, &policyErr)
	h.SetActionRefreshPlanner(NewActionRefreshPlanner(h, policy))
	first, err := NewPatrolActionBroker("default", h, policy).Submit(context.Background(), patrolTestProposal())
	if err != nil {
		t.Fatal(err)
	}
	mode = gapFullMode
	open := func() int {
		t.Helper()
		records, err := h.ActionLifecycle().List("default", actionlifecycle.ActionListPending, 10)
		if err != nil {
			t.Fatal(err)
		}
		return len(records)
	}
	reviewed := `{"planHash":"` + first.Plan.PlanHash + `"}`

	if response := gapActionPost(h.HandleRefreshAction, first.ActionID, "refresh", reviewed); response.Code != http.StatusConflict || open() != 1 {
		t.Fatalf("refresh of a valid plan: %d, %d open actions", response.Code, open())
	}

	// The machine changes, so the plan no longer holds.
	registry, err := h.buildRegistry("default")
	if err != nil {
		t.Fatal(err)
	}
	resources := registry.List()
	for i := range resources {
		resources[i].Name += " renamed"
	}
	h.SetStateProvider(resourceUnifiedSeedProvider{snapshot: gapSnapshot(), resources: resources})
	h.invalidateCache("default")
	for name, body := range map[string]string{"another plan": `{"planHash":"sha256:other"}`, "no plan": `{}`} {
		if response := gapActionPost(h.HandleRefreshAction, first.ActionID, "refresh", body); response.Code < 400 || open() != 1 {
			t.Fatalf("refresh naming %s: %d, %d open actions", name, response.Code, open())
		}
	}

	response := gapActionPost(h.HandleRefreshAction, first.ActionID, "refresh", reviewed)
	var replacement actionDetailResponse
	if err := json.Unmarshal(response.Body.Bytes(), &replacement); err != nil || response.Code != http.StatusOK {
		t.Fatalf("refresh: %d %s", response.Code, response.Body)
	}
	if replacement.Audit.ID == first.ActionID || replacement.Audit.State != unified.ActionStatePending {
		t.Fatalf("replacement %q starts as %q", replacement.Audit.ID, replacement.Audit.State)
	}
	if response := gapActionPost(h.HandleExecuteAction, replacement.Audit.ID, "execute", `{}`); response.Code < 400 || executor.calls != 0 {
		t.Fatalf("replacement ran without approval: %d, calls=%d", response.Code, executor.calls)
	}
}

// leavingExecutor has the browser go away while the action runs.
type leavingExecutor struct {
	leave  context.CancelFunc
	during error
}

func (e *leavingExecutor) ExecuteAction(ctx context.Context, _ unified.ActionAuditRecord) (*unified.ExecutionResult, error) {
	e.leave()
	if e.during = ctx.Err(); e.during != nil {
		return nil, e.during
	}
	return &unified.ExecutionResult{Success: true}, nil
}

// Closing the page, or a proxy timing out, during a long update must neither
// cancel the update nor leave the action "running" for ever.
func TestActionFinishesWhenTheBrowserGoesAway(t *testing.T) {
	h, _ := newPatrolBrokerTestHandlers(t, unified.ApprovalAdmin)
	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	executor := &leavingExecutor{leave: leave}
	h.SetActionExecutor(executor)
	planned, err := NewPatrolActionBroker("default", h).Submit(context.Background(), patrolTestProposal())
	if err != nil {
		t.Fatal(err)
	}
	if response := gapActionPost(h.HandleDecideAction, planned.ActionID, "decision", `{"outcome":"approved"}`); response.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", response.Code, response.Body)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/actions/"+planned.ActionID+"/execute", strings.NewReader(`{}`)).WithContext(ctx)
	request.SetPathValue("id", planned.ActionID)
	h.HandleExecuteAction(httptest.NewRecorder(), actionHandlerTestRequest(request, "operator@example.com"))
	if ctx.Err() == nil {
		t.Fatal("the action never started")
	}
	if state := gapActionState(t, h, planned.ActionID); executor.during != nil || state != unified.ActionStateCompleted {
		t.Fatalf("state=%q, executor saw %v", state, executor.during)
	}
}

func gapSnapshot() (snapshot models.StateSnapshot) {
	snapshot.LastUpdate = time.Now().UTC()
	return snapshot
}
