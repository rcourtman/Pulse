package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentcapabilities"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// Running an approved action while Stop is on must say it was stopped, not
// report a server failure.
func TestHandleExecuteActionSaysTheOperatorStoppedIt(t *testing.T) {
	now := time.Now().UTC()
	h := newActionTestResourceHandlers(t, &config.Config{DataPath: t.TempDir()})
	h.SetStateProvider(resourceUnifiedSeedProvider{
		snapshot: models.StateSnapshot{LastUpdate: now},
		resources: []unified.Resource{{
			ID: "vm:42", Type: unified.ResourceTypeVM, Name: "web-42", Status: unified.StatusWarning,
			LastSeen: now, UpdatedAt: now, Sources: []unified.DataSource{unified.SourceProxmox},
			Capabilities: []unified.ResourceCapability{{
				Name: "restart", Type: unified.CapabilityTypeCommon, Description: "Restart the VM",
				MinimumApprovalLevel: unified.ApprovalAdmin, InternalHandler: "proxmox.vm.restart",
			}},
		}},
	})
	executor := &stubActionExecutor{result: &unified.ExecutionResult{Success: true}}
	h.SetActionExecutor(executor)
	stopped := false
	h.actionEmergencyStop = func(string) (bool, error) { return stopped, nil }

	post := func(handler http.HandlerFunc, id, step, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/actions/"+step, strings.NewReader(body))
		if id != "" {
			req.SetPathValue("id", id)
		}
		rec := httptest.NewRecorder()
		handler(rec, actionHandlerTestRequest(req, "operator@example.com"))
		return rec
	}
	planned := post(h.HandlePlanAction, "", "plan", `{"requestId":"stop-1","resourceId":"vm:42","capabilityName":"restart","reason":"Recover","requestedBy":"agent:oncall-helper"}`)
	var plan unified.ActionPlan
	if err := json.Unmarshal(planned.Body.Bytes(), &plan); err != nil || planned.Code != http.StatusOK {
		t.Fatalf("plan = %d %s (%v)", planned.Code, planned.Body, err)
	}
	if rec := post(h.HandleDecideAction, plan.ActionID, "decision", `{"outcome":"approved"}`); rec.Code != http.StatusOK {
		t.Fatalf("decision = %d %s", rec.Code, rec.Body)
	}

	stopped = true
	rec := post(h.HandleExecuteAction, plan.ActionID, "execute", `{"reason":"go"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), agentcapabilities.AgentErrCodeActionEmergencyStop) {
		t.Fatalf("execute while stopped = %d %s, want 409 %s", rec.Code, rec.Body, agentcapabilities.AgentErrCodeActionEmergencyStop)
	}
	if executor.calls != 0 {
		t.Fatalf("a stopped action reached the executor %d times", executor.calls)
	}
}
