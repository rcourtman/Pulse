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

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationreceipt"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// A schedule for a guest updates it through the agent inside, which is another
// resource. Somebody who locks either one means the machine.
func TestGapPatrolUpdateRespectsALockOnTheGuestOrItsAgent(t *testing.T) {
	for name, locked := range map[string]string{"nothing locked": "", "guest locked": "vm:100", "agent locked": "agent:host-1"} {
		t.Run(name, func(t *testing.T) {
			f := gapGuestWithAgentsFixture(t, "agent:host-1")
			if locked != "" {
				if err := f.store.SetResourceOperatorState(unified.ResourceOperatorState{CanonicalID: locked, NeverAutoRemediate: true, SetAt: time.Now()}); err != nil {
					t.Fatal(err)
				}
			}
			status := f.installer.UpdateStatus(t.Context(), "vm:100")
			run, _ := f.install(true)
			if locked == "" {
				if status.Gap != "" || status.Blocked != "" || run.State != ai.PatrolUpdateInstalled {
					t.Fatalf("status %+v, run %+v", status, run)
				}
				return
			}
			if status.Blocked == "" || run.State != ai.PatrolUpdateSkipped || len(f.agent.requests) != 0 {
				t.Fatalf("status %+v, run %+v, %d requests", status, run, len(f.agent.requests))
			}
		})
	}
}

// Pulse links agents to a guest by name. With two of them, one may be another
// machine, and Patrol must not pick.
func TestGapPatrolDoesNotChooseBetweenTwoAgentsInAGuest(t *testing.T) {
	f := gapGuestWithAgentsFixture(t, "agent:host-1", "agent:host-2")
	if status := f.installer.UpdateStatus(t.Context(), "vm:100"); status.Gap == "" {
		t.Fatalf("status = %+v", status)
	}
	if run, _ := f.install(true); run.State != ai.PatrolUpdateSkipped || len(f.agent.requests) != 0 {
		t.Fatalf("run = %+v, %d requests", run, len(f.agent.requests))
	}
}

func gapGuestWithAgentsFixture(t *testing.T, agentIDs ...string) *updateInstallerFixture {
	t.Helper()
	f := newUpdateInstallerFixture(t, nil)
	now := time.Now().UTC()
	resources := []unified.Resource{{
		ID: "vm:100", Type: unified.ResourceTypeVM, Name: "web", Status: unified.StatusOnline, LastSeen: now, UpdatedAt: now,
		Sources: []unified.DataSource{unified.SourceProxmox}, SourceStatus: map[unified.DataSource]unified.SourceStatus{unified.SourceProxmox: {Status: "online", LastSeen: now}},
		Proxmox: &unified.ProxmoxData{SourceID: "pve:100", VMID: 100, NodeName: "node", Instance: "pve"},
	}}
	for i, id := range agentIDs {
		agent := hostUpdateActionResource(now)
		agent.ID, agent.Agent.LinkedVMID = id, "pve:100"
		if i > 0 {
			agent.Name, agent.Agent.AgentID = "host-2", "agent-2"
		}
		resources = append(resources, agent)
	}
	f.installer.resources.SetStateProvider(resourceUnifiedSeedProvider{snapshot: models.StateSnapshot{LastUpdate: now}, resources: resources})
	f.plan.ResourceID = "vm:100"
	return f
}

// Somebody may have stopped all changes. While Pulse can't read that, it must
// not install as if nobody had.
func TestGapPatrolUpdateWaitsWhenTheActionSettingsCannotBeRead(t *testing.T) {
	f := newUpdateInstallerFixture(t, nil)
	f.installer.policy = func(context.Context, string) (PatrolActionPolicySnapshot, error) {
		return PatrolActionPolicySnapshot{}, errors.New("disk error")
	}
	if status := f.installer.UpdateStatus(t.Context(), "agent:host-1"); status.Blocked == "" {
		t.Fatalf("status = %+v", status)
	}
	if run, _ := f.install(true); run.State == ai.PatrolUpdateInstalled || len(f.agent.requests) != 0 {
		t.Fatalf("run = %+v, %d requests", run, len(f.agent.requests))
	}
}

// The package manager can say that all went well while the updates are still
// waiting afterwards. That is not an installed update.
func TestGapPatrolUpdateThatChangedNothingIsNotInstalled(t *testing.T) {
	f := newUpdateInstallerFixture(t, nil)
	f.agent.result.Verification = agentexec.HostUpdateVerificationFailed
	f.agent.result.After = f.agent.result.Before
	f.agent.result.After.CheckedAt = f.agent.result.Before.CheckedAt.Add(time.Second)
	if run, _ := f.install(true); run.State != ai.PatrolUpdateFailed || len(f.agent.requests) != 1 {
		t.Fatalf("run = %+v, %d requests", run, len(f.agent.requests))
	}
}

// Pulse lost the agent during an update and asks it later how that ended. The
// answer decides what people read, and the update is never sent again.
func TestGapPatrolUpdateReportsHowALostUpdateEnded(t *testing.T) {
	for name, test := range map[string]struct {
		success bool
		want    ai.PatrolUpdateState
	}{"it went in": {true, ai.PatrolUpdateInstalled}, "it stopped halfway": {false, ai.PatrolUpdateFailed}} {
		t.Run(name, func(t *testing.T) {
			f := newUpdateInstallerFixture(t, nil)
			result := *f.agent.result
			f.agent.result, f.agent.err = nil, errors.New("connection reset")
			run, planned := f.install(true)
			if run.State != ai.PatrolUpdateRunning || len(f.agent.requests) != 1 {
				t.Fatalf("lost: %+v, %d requests", run, len(f.agent.requests))
			}
			sent := f.agent.requests[0]
			result.RequestID, result.ActionID, result.Success = sent.RequestID, sent.ActionID, test.success
			if !test.success {
				result.ExecutionPhase, result.Verification = agentexec.HostUpdatePhaseInstall, agentexec.HostUpdateVerificationInconclusive
				result.RecoveryRequired = true
			}
			raw, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			at := time.Now().UTC()
			f.agent.queryResult = operationreceipt.QueryResult{Version: operationreceipt.ProtocolVersion, Status: operationreceipt.QueryFoundTerminal, Record: &operationreceipt.Record{
				Identity: agentexec.HostUpdateOperationIdentity("agent-1", sent), State: operationreceipt.StateTerminal,
				AcceptedAt: at.Add(-4 * time.Second), StartedAt: at.Add(-3 * time.Second), TerminalAt: at,
				ResultKind: agentexec.HostUpdateReceiptKind, ResultVersion: agentexec.HostAPTReceiptVersion, Result: raw,
			}}
			run = f.installer.InstallUpdates(t.Context(), f.plan, ai.PatrolUpdateRequest{
				ID: "patrol-update:test", ActionID: planned, Allowed: func(time.Time) bool { return false },
			})
			if run.State != test.want || run.ActionID != planned || len(f.agent.requests) != 1 {
				t.Fatalf("run = %+v, %d requests", run, len(f.agent.requests))
			}
		})
	}
}

// Accepting a problem quiets the count people look at, and taking that back
// brings it back. The problem itself stays listed either way.
func TestGapPatrolRoundsCountAnAcceptedProblemAsKnown(t *testing.T) {
	handler, _ := newWatchHandler(t)
	handler.SetUnifiedResourceProvider(guestWithAgentProvider{})
	ask := func(body string) (patrolRoundsView, patrolRoundCheckTotals) {
		t.Helper()
		response := httptest.NewRecorder()
		handler.HandlePatrolRounds(response, httptest.NewRequest(http.MethodPost, "/api/ai/patrol/rounds", strings.NewReader(body)))
		var view patrolRoundsView
		if err := json.Unmarshal(response.Body.Bytes(), &view); err != nil || response.Code != http.StatusOK {
			t.Fatalf("%d, %v, body %s", response.Code, err, response.Body)
		}
		for _, totals := range view.Checks {
			if totals.ID == ai.PatrolRoundSupport {
				return view, totals
			}
		}
		t.Fatalf("no support check in %s", response.Body)
		return view, patrolRoundCheckTotals{}
	}
	listed := func(view patrolRoundsView) bool {
		for _, looked := range view.Resources {
			for _, issue := range looked.Issues {
				if looked.ResourceID == "vm" && issue.ID == ai.PatrolRoundSupport {
					return true
				}
			}
		}
		return false
	}

	view, support := ask(`{"now":true}`)
	if view.Attention != 1 || support.Attention != 1 || support.OK != 0 || !listed(view) {
		t.Fatalf("an unsupported system: %+v, %+v", view, support)
	}
	view, support = ask(`{"resource_id":"vm","check":"` + string(ai.PatrolRoundSupport) + `","accepted":true}`)
	if view.Attention != 0 || support.Attention != 0 || support.Notes != 1 || support.OK != 0 || !listed(view) {
		t.Fatalf("accepted: %+v, %+v", view, support)
	}
	view, support = ask(`{"resource_id":"vm","check":"` + string(ai.PatrolRoundSupport) + `","accepted":false}`)
	if view.Attention != 1 || support.Attention != 1 || support.Notes != 0 {
		t.Fatalf("taken back: %+v, %+v", view, support)
	}
}
