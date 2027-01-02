package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/actionlifecycle"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationreceipt"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

type fakeImageAgent struct {
	*fakeDockerActionAgentCommander
	version    int
	refusal    string
	result     agentexec.DockerImageRemoveResultPayload
	preflights []agentexec.DockerImageRemovePayload
	removals   []agentexec.DockerImageRemovePayload
}

func (f *fakeImageAgent) DockerImageRemovalVersionForOrganization(string, string) int {
	return f.version
}

func (f *fakeImageAgent) PreflightAction(_ context.Context, _ string, req agentexec.ActionPreflightPayload) (*agentexec.ActionPreflightResultPayload, error) {
	f.preflights = append(f.preflights, *req.DockerImage)
	return &agentexec.ActionPreflightResultPayload{Feasible: f.refusal == "", ReasonCode: f.refusal}, nil
}

func (f *fakeImageAgent) ExecuteDockerImageRemove(_ context.Context, _ string, req agentexec.DockerImageRemovePayload) (*agentexec.DockerImageRemoveResultPayload, error) {
	f.removals = append(f.removals, req)
	result := f.result
	result.RequestID, result.ActionID, result.Operation = req.RequestID, req.ActionID, req.Operation
	result.OperationVersion, result.RequestDigest, result.ImageID = req.OperationVersion, req.RequestDigest, req.ImageID
	return &result, nil
}

const removableImageID = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// The image comes from a real host report, so the capability is the one the
// server builds and not one the test made up.
func imageRemovalHandlers(t *testing.T, agents *fakeImageAgent) (*ResourceHandlers, string) {
	t.Helper()
	agents.fakeDockerActionAgentCommander = &fakeDockerActionAgentCommander{connected: map[string]bool{"agent-1": true}}
	now := time.Now().UTC()
	registry := unified.NewRegistry(nil)
	registry.IngestSnapshot(models.StateSnapshot{LastUpdate: now, DockerHosts: []models.DockerHost{{
		ID: "host-1", AgentID: "agent-1", Hostname: "docker-1", Runtime: "docker", Status: "online", LastSeen: now, IntervalSeconds: 30,
		Images: []models.DockerImage{{ID: removableImageID, RepoTags: []string{"nginx:1.27"}, SizeBytes: 1 << 20}},
	}}})
	h := newActionTestResourceHandlers(t, &config.Config{DataPath: t.TempDir()})
	h.SetStateProvider(resourceUnifiedSeedProvider{snapshot: models.StateSnapshot{LastUpdate: now}, resources: registry.List()})
	h.SetActionExecutor(newRoutedActionExecutor(h, newDockerImageActionExecutor(h, agents)))
	for _, resource := range registry.List() {
		if resource.Type == unified.ResourceTypeDockerImage {
			return h, resource.ID
		}
	}
	t.Fatal("no image resource")
	return nil, ""
}

func planImageRemoval(h *ResourceHandlers, resourceID, imageID string, as func(*http.Request) *http.Request) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]any{"requestId": "req-image", "resourceId": resourceID, "capabilityName": "remove_image", "params": map[string]any{"imageId": imageID}, "reason": "unused"})
	rec := httptest.NewRecorder()
	h.HandlePlanAction(rec, as(httptest.NewRequest(http.MethodPost, "/api/actions/plan", bytes.NewReader(body))))
	return rec
}

func asPerson(r *http.Request) *http.Request { return actionHandlerTestRequest(r, "") }

func asAPIToken(r *http.Request) *http.Request {
	r = actionHandlerTestRequest(r, "")
	return r.WithContext(withTrustedActionActor(r.Context(), unified.ActionActor{SubjectID: "mcp", Kind: unified.ActionActorAPIToken, CredentialID: "api-token:1", OrgID: "default"}))
}

func TestPlanImageRemovalAsksTheAgentAboutTheExactImage(t *testing.T) {
	t.Parallel()
	agents := &fakeImageAgent{version: agentexec.DockerImageRemovalProtocolVersion}
	h, resourceID := imageRemovalHandlers(t, agents)

	if rec := planImageRemoval(h, resourceID, "sha256:"+strings.Repeat("b", 64), asPerson); rec.Code == http.StatusOK {
		t.Fatalf("planned the removal of an image the person did not see: %s", rec.Body)
	}
	if rec := planImageRemoval(h, resourceID, removableImageID, asAPIToken); rec.Code == http.StatusOK {
		t.Fatalf("an API token planned an image removal: %s", rec.Body)
	}
	if len(agents.preflights) != 0 {
		t.Fatalf("refused plans reached the agent: %+v", agents.preflights)
	}
	rec := planImageRemoval(h, resourceID, removableImageID, asPerson)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Remove the image nginx:1.27 (aaaaaaaaaaaa) from docker-1. This frees up to 1.00 MB") {
		t.Fatalf("plan = %d %s", rec.Code, rec.Body)
	}
	if len(agents.preflights) != 1 || agents.preflights[0].ImageID != removableImageID || agents.preflights[0].ExpectedTag != "nginx:1.27" || len(agents.removals) != 0 {
		t.Fatalf("preflights = %+v removals = %+v", agents.preflights, agents.removals)
	}
}

func TestPlanImageRemovalRefusals(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		agents *fakeImageAgent
		want   string
	}{
		"older agent":   {&fakeImageAgent{}, "cannot remove images. Update the agent."},
		"rollback copy": {&fakeImageAgent{version: 1, refusal: agentexec.ActionRefusalDockerImageKeptForRollback}, "undo a recent container update"},
		"in use":        {&fakeImageAgent{version: 1, refusal: agentexec.ActionRefusalDockerImageInUse}, "A container on this host uses this image."},
	} {
		h, resourceID := imageRemovalHandlers(t, test.agents)
		if rec := planImageRemoval(h, resourceID, removableImageID, asPerson); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), test.want) {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
}

func TestImageRemovalIsHiddenFromAPIClientsAndForOlderAgents(t *testing.T) {
	t.Parallel()
	h, resourceID := imageRemovalHandlers(t, &fakeImageAgent{version: agentexec.DockerImageRemovalProtocolVersion})
	names := func(h *ResourceHandlers, resourceID string) []string {
		rec := httptest.NewRecorder()
		h.HandleGetResource(rec, httptest.NewRequest(http.MethodGet, "/api/resources/"+resourceID, nil))
		var resource unified.Resource
		if err := json.Unmarshal(rec.Body.Bytes(), &resource); err != nil {
			t.Fatal(err)
		}
		return dockerActionCapabilityNames(resource.Capabilities)
	}
	if got := names(h, resourceID); len(got) != 1 || got[0] != "remove_image" {
		t.Fatalf("the page sees %v", got)
	}
	old, oldID := imageRemovalHandlers(t, &fakeImageAgent{})
	if got := names(old, oldID); len(got) != 0 {
		t.Fatalf("an older agent offers %v", got)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/agent/resource-capabilities/"+resourceID, nil)
	req = req.WithContext(context.WithValue(req.Context(), OrgIDContextKey, "default"))
	(&AgentContextHandler{resources: h}).HandleResourceCapabilities(rec, req)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "remove_image") || !strings.Contains(rec.Body.String(), `"capabilities":[]`) {
		t.Fatalf("MCP capability list = %d %s", rec.Code, rec.Body)
	}
}

func TestImageRemovalResultIsSuccessOnlyWhenTheImageIsGone(t *testing.T) {
	t.Parallel()
	agents := &fakeImageAgent{version: agentexec.DockerImageRemovalProtocolVersion}
	h, resourceID := imageRemovalHandlers(t, agents)
	executor := newDockerImageActionExecutor(h, agents).(dockerImageActionExecutor)
	record := dockerContainerActionRecord("act_image", resourceID, "remove_image")
	record.Request.Params = map[string]any{"imageId": removableImageID}
	attempt, err := unified.NewActionDispatchAttempt(record.ID, time.Now().Add(-5*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	attempt, err = executor.BindActionDispatch(context.Background(), record, attempt)
	if err != nil {
		t.Fatal(err)
	}
	ctx := actionlifecycle.ContextWithCommittedDispatchAttempt(context.Background(), attempt)

	for name, test := range map[string]struct {
		facts        agentexec.DockerImageRemoveResultPayload
		execution    unified.ActionExecutionStatus
		verification unified.ActionVerificationStatus
	}{
		"removed":      {agentexec.DockerImageRemoveResultPayload{MutationStarted: true, ReadbackRan: true, Removed: true}, unified.ActionExecutionSucceeded, unified.ActionVerificationConfirmed},
		"refused":      {agentexec.DockerImageRemoveResultPayload{ReasonCode: agentexec.ActionRefusalDockerImageInUse}, unified.ActionExecutionNotRun, unified.ActionVerificationInconclusive},
		"still listed": {agentexec.DockerImageRemoveResultPayload{MutationStarted: true, ReadbackRan: true, Error: "Docker did not remove the image"}, unified.ActionExecutionInconclusive, unified.ActionVerificationContradicted},
		"unknown":      {agentexec.DockerImageRemoveResultPayload{MutationStarted: true, Error: "Pulse could not check whether Docker removed the image"}, unified.ActionExecutionInconclusive, unified.ActionVerificationInconclusive},
	} {
		agents.result = test.facts
		result, err := executor.ExecuteAction(ctx, record)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		truth := result.ActionResultV2
		if truth.Execution.Status != test.execution || truth.Verification.Status != test.verification || result.Success != (name == "removed") {
			t.Errorf("%s: success=%v truth=%+v", name, result.Success, truth)
		}
	}
	if last := agents.removals[len(agents.removals)-1]; last.ImageID != removableImageID || last.ExpectedTag != "nginx:1.27" {
		t.Fatalf("dispatched %+v", last)
	}

	// The answer was lost. The stored receipt settles it and nothing is sent again.
	sent := len(agents.removals)
	now := time.Now().UTC()
	identity := dockerImageAttemptIdentity(attempt)
	raw, _ := json.Marshal(agentexec.DockerImageRemoveResultPayload{RequestID: attempt.ID, ActionID: record.ID, Operation: attempt.OperationKind, OperationVersion: attempt.OperationVersion, RequestDigest: attempt.RequestDigest, ImageID: removableImageID, MutationStarted: true, ReadbackRan: true, Removed: true})
	agents.queryResult = operationreceipt.QueryResult{Version: operationreceipt.ProtocolVersion, Status: operationreceipt.QueryFoundTerminal, Record: &operationreceipt.Record{Identity: identity, State: operationreceipt.StateTerminal, AcceptedAt: now.Add(-3 * time.Second), StartedAt: now.Add(-2 * time.Second), TerminalAt: now.Add(-time.Second), ResultKind: agentexec.DockerImageRemoveReceiptKind, ResultVersion: agentexec.DockerImageRemoveReceiptVersion, Result: raw}}
	result, _, found, err := executor.ReconcileActionDispatch(context.Background(), record, attempt)
	if err != nil || !found || !result.Success || len(agents.removals) != sent {
		t.Fatalf("result=%+v found=%v err=%v removals=%d", result, found, err, len(agents.removals)-sent)
	}
}
