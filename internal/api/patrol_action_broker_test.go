package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/actionlifecycle"
	"github.com/rcourtman/pulse-go-rewrite/internal/actionplanner"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/relay"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/aicontracts"
	"github.com/rcourtman/pulse-go-rewrite/pkg/auth"
)

type barrierPatrolExecutor struct {
	calls   atomic.Int32
	entered chan struct{}
	release chan struct{}
}

func (e *barrierPatrolExecutor) ExecuteAction(_ context.Context, _ unified.ActionAuditRecord) (*unified.ExecutionResult, error) {
	if e.calls.Add(1) == 1 {
		close(e.entered)
	}
	<-e.release
	return &unified.ExecutionResult{Success: true}, nil
}

func configurePatrolAutoAuthorization(t *testing.T, h *ResourceHandlers) {
	t.Helper()
	store, err := h.getStore("default")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetResourceOperatorState(unified.ResourceOperatorState{CanonicalID: "vm:42", AutoRemediationPolicy: unified.AutoRemediationPolicy{Enabled: true, CapabilityNames: []string{"restart"}}, SetAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
}

func TestPatrolActionBrokerBarrierReplayAdmitsExecutorExactlyOnce(t *testing.T) {
	h, _ := newPatrolBrokerTestHandlers(t, unified.ApprovalAdmin)
	executor := &barrierPatrolExecutor{entered: make(chan struct{}), release: make(chan struct{})}
	h.SetActionExecutor(executor)
	configurePatrolAutoAuthorization(t, h)
	broker := NewPatrolActionBroker("default", h, func(context.Context, string) (PatrolActionPolicySnapshot, error) {
		return PatrolActionPolicySnapshot{EffectiveAutonomyLevel: "assisted"}, nil
	})
	first := make(chan error, 1)
	go func() { _, err := broker.Submit(context.Background(), patrolTestProposal()); first <- err }()
	<-executor.entered
	secondDisposition, secondErr := broker.Submit(context.Background(), patrolTestProposal())
	if secondErr != nil {
		t.Fatalf("second Submit: %v", secondErr)
	}
	if secondDisposition.State != string(unified.ActionStateExecuting) {
		t.Fatalf("second state=%q", secondDisposition.State)
	}
	close(executor.release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if executor.calls.Load() != 1 {
		t.Fatalf("executor calls=%d, want 1", executor.calls.Load())
	}
}

func TestPatrolActionBrokerReplayDuringExecutionReturnsCurrentDisposition(t *testing.T) {
	TestPatrolActionBrokerBarrierReplayAdmitsExecutorExactlyOnce(t)
}

func TestPatrolActionBrokerTerminalReplayPreservesAuditAndEvents(t *testing.T) {
	h, executor := newPatrolBrokerTestHandlers(t, unified.ApprovalAdmin)
	configurePatrolAutoAuthorization(t, h)
	broker := NewPatrolActionBroker("default", h, func(context.Context, string) (PatrolActionPolicySnapshot, error) {
		return PatrolActionPolicySnapshot{EffectiveAutonomyLevel: "assisted"}, nil
	})
	first, err := broker.Submit(context.Background(), patrolTestProposal())
	if err != nil {
		t.Fatal(err)
	}
	store, _ := h.getStore("default")
	before, err := store.GetActionLifecycleEvents(first.ActionID, time.Time{}, 100)
	if err != nil {
		t.Fatal(err)
	}
	second, err := broker.Submit(context.Background(), patrolTestProposal())
	if err != nil {
		t.Fatal(err)
	}
	after, err := store.GetActionLifecycleEvents(first.ActionID, time.Time{}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if second.State != string(unified.ActionStateCompleted) || len(after) != len(before) || executor.calls != 1 {
		t.Fatalf("second=%#v events=%d/%d calls=%d", second, len(before), len(after), executor.calls)
	}
}

func TestPatrolActionBrokerSnapshotsTenantResourceAndCapabilityPolicyAtPlanTime(t *testing.T) {
	h, executor := newPatrolBrokerTestHandlers(t, unified.ApprovalAdmin)
	store, err := h.getStore("default")
	if err != nil {
		t.Fatal(err)
	}
	state := unified.ResourceOperatorState{CanonicalID: "vm:42", NeverAutoRemediate: true, AutoRemediationPolicy: unified.AutoRemediationPolicy{Enabled: true, CapabilityNames: []string{"restart"}}, SetAt: time.Date(2026, 7, 11, 20, 0, 0, 0, time.UTC)}
	if err := store.SetResourceOperatorState(state); err != nil {
		t.Fatal(err)
	}
	broker := NewPatrolActionBroker("default", h, func(context.Context, string) (PatrolActionPolicySnapshot, error) {
		return PatrolActionPolicySnapshot{EffectiveAutonomyLevel: "monitor", EmergencyStop: true}, nil
	})
	disposition, err := broker.Submit(context.Background(), patrolTestProposal())
	if err != nil {
		t.Fatal(err)
	}
	record, found, err := store.GetActionAudit(disposition.ActionID)
	if err != nil || !found {
		t.Fatalf("record: found=%v err=%v", found, err)
	}
	provenance := record.Plan.PolicyDecision
	if provenance.Version != unified.ActionPolicyDecisionVersion || len(provenance.Authorities) != 3 {
		t.Fatalf("provenance=%#v", provenance)
	}
	if provenance.Authorities[0].Kind != unified.ActionPolicyAuthorityCapability || provenance.Authorities[1].Kind != unified.ActionPolicyAuthorityTenant || provenance.Authorities[2].Kind != unified.ActionPolicyAuthorityResource {
		t.Fatalf("authority order=%#v", provenance.Authorities)
	}
	if !containsPolicyReason(provenance.Authorities[1].ReasonCodes, unified.PolicyReasonTenantEmergencyStop) || !containsPolicyReason(provenance.Authorities[1].ReasonCodes, unified.PolicyReasonTenantModeMonitor) || !containsPolicyReason(provenance.Authorities[2].ReasonCodes, unified.PolicyReasonResourceNeverAuto) {
		t.Fatalf("policy reasons=%#v", provenance.Authorities)
	}
	if executor.calls != 0 {
		t.Fatalf("descriptive provenance authorized dispatch: calls=%d", executor.calls)
	}
}

func TestPatrolApprovalRefusesLostReadinessBeforeRecordingDecision(t *testing.T) {
	h, executor := newPatrolBrokerTestHandlers(t, unified.ApprovalAdmin)
	disposition, err := NewPatrolActionBroker("default", h).Submit(context.Background(), patrolTestProposal())
	if err != nil {
		t.Fatal(err)
	}
	executor.readiness = &unified.ResourceActionReadiness{
		Name:       "restart",
		Available:  false,
		ReasonCode: "command_agent_disconnected",
		Reason:     "Connect the command agent for web-42.",
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/actions/"+disposition.ActionID+"/decision", bytes.NewBufferString(`{"outcome":"approved"}`))
	request.SetPathValue("id", disposition.ActionID)
	h.HandleDecideAction(recorder, actionHandlerTestRequest(request, "operator@example.com"))
	if recorder.Code != http.StatusConflict {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var envelope struct {
		Error   string            `json:"error"`
		Details map[string]string `json:"details"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Error != "action_execution_unavailable" || envelope.Details["reasonCode"] != "command_agent_disconnected" || envelope.Details["reason"] != "Connect the command agent for web-42." {
		t.Fatalf("envelope=%#v", envelope)
	}
	record, found, err := h.ActionLifecycle().Get("default", disposition.ActionID)
	if err != nil || !found || record.State != unified.ActionStatePending || len(record.Approvals) != 0 || executor.calls != 0 {
		t.Fatalf("record=%#v found=%v err=%v calls=%d", record, found, err, executor.calls)
	}
}

func TestPatrolRefreshRebindsCurrentPolicyAndTrustedOrigin(t *testing.T) {
	h, _ := newPatrolBrokerTestHandlers(t, unified.ApprovalAdmin)
	policyVersion := "tenant-v1"
	policy := func(context.Context, string) (PatrolActionPolicySnapshot, error) {
		return PatrolActionPolicySnapshot{EffectiveAutonomyLevel: "monitor", PolicyVersion: policyVersion}, nil
	}
	disposition, err := NewPatrolActionBroker("default", h, policy).Submit(context.Background(), patrolTestProposal())
	if err != nil {
		t.Fatal(err)
	}
	previous, found, err := h.ActionLifecycle().Get("default", disposition.ActionID)
	if err != nil || !found {
		t.Fatalf("previous found=%v err=%v", found, err)
	}
	registry, err := h.buildRegistry("default")
	if err != nil {
		t.Fatal(err)
	}
	resource, found := registry.Get(previous.Request.ResourceID)
	if !found || resource == nil {
		t.Fatal("planned resource missing")
	}
	changed := *resource
	changed.UpdatedAt = changed.UpdatedAt.Add(time.Second)
	changed.Name = changed.Name + " refreshed"
	h.SetStateProvider(resourceUnifiedSeedProvider{
		snapshot:  models.StateSnapshot{LastUpdate: changed.UpdatedAt},
		resources: []unified.Resource{changed},
	})
	h.invalidateCache("default")
	policyVersion = "tenant-v2"
	h.SetActionRefreshPlanner(NewActionRefreshPlanner(h, policy))

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/actions/"+previous.ID+"/refresh", bytes.NewBufferString(`{"planHash":"`+previous.Plan.PlanHash+`"}`))
	request.SetPathValue("id", previous.ID)
	h.HandleRefreshAction(recorder, actionHandlerTestRequest(request, "operator@example.com"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var detail actionDetailResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	replacement := detail.Audit.ActionAuditRecord
	if replacement.ID == previous.ID || replacement.Request.RequestID != "refresh:"+previous.ID || replacement.Request.Actor.SubjectID != patrolActionBrokerActor {
		t.Fatalf("replacement=%#v", replacement)
	}
	if replacement.Origin == nil || replacement.Origin.FindingID != previous.Origin.FindingID || replacement.Origin.InvestigationID != previous.Origin.InvestigationID {
		t.Fatalf("origin=%#v", replacement.Origin)
	}
	if !detail.Readiness.Ready || len(replacement.Plan.PolicyDecision.Authorities) != 3 || replacement.Plan.PolicyDecision.Authorities[1].Revision == previous.Plan.PolicyDecision.Authorities[1].Revision {
		t.Fatalf("readiness=%#v policy=%#v", detail.Readiness, replacement.Plan.PolicyDecision)
	}
	if gotTTL := previous.Plan.ExpiresAt.Sub(previous.Plan.PlannedAt); gotTTL != actionplanner.DefaultPatrolPlanTTL {
		t.Fatalf("initial patrol plan TTL = %v, want %v", gotTTL, actionplanner.DefaultPatrolPlanTTL)
	}
	if gotTTL := replacement.Plan.ExpiresAt.Sub(replacement.Plan.PlannedAt); gotTTL != actionplanner.DefaultPatrolPlanTTL {
		t.Fatalf("refreshed patrol plan TTL = %v, want %v", gotTTL, actionplanner.DefaultPatrolPlanTTL)
	}
}

func TestPatrolActionBrokerUses24HourPlanTTLAndUpgradesLegacyRefreshTTL(t *testing.T) {
	h, _ := newPatrolBrokerTestHandlers(t, unified.ApprovalAdmin)
	broker, ok := NewPatrolActionBroker("default", h).(*patrolActionBroker)
	if !ok {
		t.Fatal("expected *patrolActionBroker")
	}

	planned, err := broker.Plan(context.Background(), patrolTestProposal())
	if err != nil {
		t.Fatal(err)
	}
	record, found, err := h.ActionLifecycle().Get("default", planned.ActionID)
	if err != nil || !found {
		t.Fatalf("planned action found=%v err=%v", found, err)
	}
	if gotTTL := record.Plan.ExpiresAt.Sub(record.Plan.PlannedAt); gotTTL != actionplanner.DefaultPatrolPlanTTL {
		t.Fatalf("Patrol Plan TTL = %v, want %v", gotTTL, actionplanner.DefaultPatrolPlanTTL)
	}

	// Plan a legacy 5-minute Patrol action and verify refresh upgrades it to 24h.
	legacyPlan, err := h.ActionLifecycle().PlanWithOptions(context.Background(), "default", unified.ActionRequest{
		RequestID:      "proposal-legacy-5m",
		ResourceID:     record.Request.ResourceID,
		CapabilityName: record.Request.CapabilityName,
		Params:         record.Request.Params,
		Reason:         record.Request.Reason,
		RequestedBy:    patrolActionBrokerActor,
	}, actionlifecycle.PlanOptions{
		Actor: record.Request.Actor,
		Origin: &unified.ActionOrigin{
			Surface:         patrolActionOriginSurface,
			FindingID:       "finding-legacy",
			InvestigationID: "inv-legacy",
			ProposalID:      "proposal-legacy-5m",
		},
		TTL: actionplanner.DefaultPlanTTL,
	})
	if err != nil {
		t.Fatal(err)
	}
	store, err := h.getStore("default")
	if err != nil {
		t.Fatal(err)
	}
	legacy, found, err := store.GetActionAudit(legacyPlan.ActionID)
	if err != nil || !found {
		t.Fatalf("legacy audit found=%v err=%v", found, err)
	}
	if gotTTL := legacy.Plan.ExpiresAt.Sub(legacy.Plan.PlannedAt); gotTTL != actionplanner.DefaultPlanTTL {
		t.Fatalf("legacy plan TTL = %v, want %v", gotTTL, actionplanner.DefaultPlanTTL)
	}
	registry, err := h.buildRegistry("default")
	if err != nil {
		t.Fatal(err)
	}
	resource, found := registry.Get(legacy.Request.ResourceID)
	if !found || resource == nil {
		t.Fatal("planned resource missing")
	}
	changed := *resource
	changed.UpdatedAt = changed.UpdatedAt.Add(time.Second)
	changed.Name = changed.Name + " drifted"
	h.SetStateProvider(resourceUnifiedSeedProvider{
		snapshot:  models.StateSnapshot{LastUpdate: changed.UpdatedAt},
		resources: []unified.Resource{changed},
	})
	h.invalidateCache("default")

	h.SetActionRefreshPlanner(NewActionRefreshPlanner(h, nil))
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/actions/"+legacy.ID+"/refresh", bytes.NewBufferString(`{"planHash":"`+legacy.Plan.PlanHash+`"}`))
	request.SetPathValue("id", legacy.ID)
	h.HandleRefreshAction(recorder, actionHandlerTestRequest(request, "operator@example.com"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("refresh status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var detail actionDetailResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if gotTTL := detail.Audit.Plan.ExpiresAt.Sub(detail.Audit.Plan.PlannedAt); gotTTL != actionplanner.DefaultPatrolPlanTTL {
		t.Fatalf("refreshed legacy patrol plan TTL = %v, want %v", gotTTL, actionplanner.DefaultPatrolPlanTTL)
	}
}

func containsPolicyReason(reasons []unified.ActionPolicyReasonCode, target unified.ActionPolicyReasonCode) bool {
	for _, reason := range reasons {
		if reason == target {
			return true
		}
	}
	return false
}

func TestPatrolActionBrokerConflictingOriginReplayFailsWithoutDispatch(t *testing.T) {
	h, executor := newPatrolBrokerTestHandlers(t, unified.ApprovalAdmin)
	broker := NewPatrolActionBroker("default", h)
	if _, err := broker.Submit(context.Background(), patrolTestProposal()); err != nil {
		t.Fatal(err)
	}
	conflict := patrolTestProposal()
	conflict.FindingID = "finding-2"
	conflict.InvestigationID = "inv-2"
	if _, err := broker.Submit(context.Background(), conflict); !errors.Is(err, unified.ErrActionIdentityConflict) {
		t.Fatalf("error=%v", err)
	}
	if executor.calls != 0 {
		t.Fatalf("executor calls=%d", executor.calls)
	}
}

func newPatrolBrokerTestHandlers(t *testing.T, minimumApproval unified.ActionApprovalLevel) (*ResourceHandlers, *stubActionExecutor) {
	return newPatrolBrokerTestHandlersWithEligibility(t, minimumApproval, unified.AutoAuthorizeLowRisk)
}

func newPatrolBrokerTestHandlersWithEligibility(t *testing.T, minimumApproval unified.ActionApprovalLevel, eligibility unified.ActionAutoAuthorizationClass) (*ResourceHandlers, *stubActionExecutor) {
	t.Helper()
	now := time.Now().UTC()
	h := newActionTestResourceHandlers(t, &config.Config{DataPath: t.TempDir()})
	h.SetStateProvider(resourceUnifiedSeedProvider{
		snapshot: models.StateSnapshot{LastUpdate: now},
		resources: []unified.Resource{
			{
				ID:        "vm:42",
				Type:      unified.ResourceTypeVM,
				Name:      "web-42",
				Status:    unified.StatusWarning,
				LastSeen:  now,
				UpdatedAt: now,
				Sources:   []unified.DataSource{unified.SourceProxmox},
				Capabilities: []unified.ResourceCapability{
					{
						Name:                 "restart",
						Type:                 unified.CapabilityTypeCommon,
						Description:          "Restart the VM",
						MinimumApprovalLevel: minimumApproval,
						AutoAuthorization:    eligibility,
						InternalHandler:      "proxmox.vm.restart",
						Params: []unified.CapabilityParam{
							{Name: "mode", Type: "string", Required: true, Enum: []string{"graceful", "force"}},
						},
					},
					{
						Name:                 "join_cluster",
						Type:                 unified.CapabilityTypeCommon,
						Description:          "Join an authenticated cluster",
						MinimumApprovalLevel: unified.ApprovalAdmin,
						InternalHandler:      "proxmox.vm.join",
						Params: []unified.CapabilityParam{
							{Name: "join_token", Type: "string", Required: true, IsSensitive: true},
						},
					},
				},
			},
		},
	})
	executor := &stubActionExecutor{result: &unified.ExecutionResult{Success: true}}
	h.SetActionExecutor(executor)
	return h, executor
}

func patrolTestProposal() aicontracts.ActionProposal {
	return aicontracts.ActionProposal{
		ProposalID:      "prop-1",
		FindingID:       "finding-1",
		InvestigationID: "inv-1",
		ResourceID:      "vm:42",
		CapabilityName:  "restart",
		Params:          map[string]any{"mode": "graceful"},
		Reason:          "Recover after confirmed outage",
	}
}

func TestPatrolActionBrokerSubmitPlansThroughCanonicalLifecycle(t *testing.T) {
	h, executor := newPatrolBrokerTestHandlers(t, unified.ApprovalAdmin)
	broker := NewPatrolActionBroker("default", h)

	proposal := patrolTestProposal()
	proposal.EvidenceIDs = []string{" evidence-2 ", "evidence-1", "evidence-1", ""}
	disposition, err := broker.Submit(context.Background(), proposal)
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if disposition.ActionID == "" {
		t.Fatal("disposition has no action id")
	}
	if disposition.State != string(unified.ActionStatePending) {
		t.Fatalf("state = %q, want pending_approval", disposition.State)
	}
	if !disposition.Plan.RequiresApproval || disposition.Plan.ApprovalPolicy != string(unified.ApprovalAdmin) {
		t.Fatalf("plan projection = %#v", disposition.Plan)
	}
	if executor.calls != 0 {
		t.Fatalf("submit without core policy must not execute, executor calls = %d", executor.calls)
	}

	store, err := h.getStore("default")
	if err != nil {
		t.Fatalf("getStore: %v", err)
	}
	record, ok, err := store.GetActionAudit(disposition.ActionID)
	if err != nil || !ok {
		t.Fatalf("GetActionAudit: ok=%v err=%v", ok, err)
	}
	if record.Request.RequestedBy != patrolActionBrokerActor {
		t.Fatalf("requestedBy = %q, want %q", record.Request.RequestedBy, patrolActionBrokerActor)
	}
	if record.Origin == nil ||
		record.Origin.Surface != patrolActionOriginSurface ||
		record.Origin.FindingID != "finding-1" ||
		record.Origin.InvestigationID != "inv-1" ||
		record.Origin.ProposalID != "prop-1" ||
		fmt.Sprint(record.Origin.EvidenceIDs) != "[evidence-1 evidence-2]" {
		t.Fatalf("audit origin = %#v", record.Origin)
	}
}

func TestPatrolActionBrokerApprovalNoneDoesNotExecuteWithoutCorePolicy(t *testing.T) {
	h, executor := newPatrolBrokerTestHandlers(t, unified.ApprovalNone)
	broker := NewPatrolActionBroker("default", h)

	disposition, err := broker.Submit(context.Background(), patrolTestProposal())
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if disposition.State != string(unified.ActionStatePlanned) {
		t.Fatalf("state = %q, want planned", disposition.State)
	}
	if disposition.Plan.RequiresApproval {
		t.Fatal("ApprovalNone capability should not require approval")
	}
	if executor.calls != 0 {
		t.Fatalf("submit without core policy must not execute, executor calls = %d", executor.calls)
	}
}

func TestPatrolActionBrokerRejectsSensitiveParams(t *testing.T) {
	h, executor := newPatrolBrokerTestHandlers(t, unified.ApprovalAdmin)
	broker := NewPatrolActionBroker("default", h)

	proposal := patrolTestProposal()
	proposal.CapabilityName = "join_cluster"
	proposal.Params = map[string]any{"join_token": "sekret-token-value"}
	_, err := broker.Submit(context.Background(), proposal)
	if !errors.Is(err, aicontracts.ErrSensitiveParamsRequireOperator) {
		t.Fatalf("error = %v, want ErrSensitiveParamsRequireOperator", err)
	}
	if executor.calls != 0 {
		t.Fatalf("executor calls = %d, want 0", executor.calls)
	}

	store, err := h.getStore("default")
	if err != nil {
		t.Fatalf("getStore: %v", err)
	}
	audits, err := store.GetActionAudits("vm:42", time.Time{}, 10)
	if err != nil {
		t.Fatalf("GetActionAudits: %v", err)
	}
	if len(audits) != 0 {
		t.Fatalf("sensitive-param proposals must not persist audits, got %d", len(audits))
	}
}

func TestPatrolActionBrokerCapabilitiesCatalog(t *testing.T) {
	h, _ := newPatrolBrokerTestHandlers(t, unified.ApprovalAdmin)
	broker := NewPatrolActionBroker("default", h)

	catalog, err := broker.Capabilities(context.Background(), "vm:42")
	if err != nil {
		t.Fatalf("Capabilities: %v", err)
	}
	if catalog.ResourceID != "vm:42" || len(catalog.Capabilities) != 2 {
		t.Fatalf("catalog = %#v", catalog)
	}
	byName := map[string]aicontracts.ActionCapabilityInfo{}
	for _, capability := range catalog.Capabilities {
		byName[capability.Name] = capability
	}
	restart := byName["restart"]
	if restart.MinimumApprovalLevel != string(unified.ApprovalAdmin) || restart.AutoAuthorization != string(unified.AutoAuthorizeLowRisk) || len(restart.Params) != 1 || restart.Params[0].Sensitive {
		t.Fatalf("restart capability = %#v", restart)
	}
	join := byName["join_cluster"]
	if len(join.Params) != 1 || !join.Params[0].Sensitive {
		t.Fatalf("join_cluster capability must mark its token sensitive: %#v", join)
	}

	if _, err := broker.Capabilities(context.Background(), "vm:404"); err == nil {
		t.Fatal("unknown resource must error")
	}
}

// availabilityOrgExecutor records the organization each availability check
// was asked about.
type availabilityOrgExecutor struct {
	stubActionExecutor
	orgs []string
}

func (e *availabilityOrgExecutor) CheckActionAvailable(ctx context.Context, _ unified.ActionRequest, _ unified.Resource) unified.ResourceActionReadiness {
	e.orgs = append(e.orgs, GetOrgID(ctx))
	return unified.ResourceActionReadiness{}
}

// An investigation's context names no organization, which executors read as
// the default one. The broker is bound to a tenant, so a proposal must be
// planned against that tenant's agents.
func TestPatrolActionBrokerSubmitPlansForTheBrokersOrganization(t *testing.T) {
	h, _ := newPatrolBrokerTestHandlers(t, unified.ApprovalAdmin)
	registry, err := h.buildRegistry("default")
	if err != nil {
		t.Fatal(err)
	}
	vm, ok := registry.Get("vm:42")
	if !ok {
		t.Fatal("seeded VM missing")
	}
	h.SetTenantStateProvider(assistantTenantSeedProvider{orgID: "acme", snapshot: models.StateSnapshot{LastUpdate: time.Now().UTC()}, vm: *vm})
	executor := &availabilityOrgExecutor{}
	h.SetActionExecutor(executor)

	if _, err := NewPatrolActionBroker("acme", h).Submit(context.Background(), patrolTestProposal()); err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if len(executor.orgs) == 0 {
		t.Fatal("planning did not check availability")
	}
	for _, orgID := range executor.orgs {
		if orgID != "acme" {
			t.Fatalf("availability checked in organizations %q, want only acme", executor.orgs)
		}
	}
}

func TestPatrolActionBrokerOptionalResourceScopeStillAuthorizesEligibleCapability(t *testing.T) {
	h, executor := newPatrolBrokerTestHandlers(t, unified.ApprovalAdmin)
	store, err := h.getStore("default")
	if err != nil {
		t.Fatalf("getStore: %v", err)
	}
	if err := store.SetResourceOperatorState(unified.ResourceOperatorState{
		CanonicalID: "vm:42",
		AutoRemediationPolicy: unified.AutoRemediationPolicy{
			Enabled:         true,
			CapabilityNames: []string{"restart"},
		},
		SetAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("SetResourceOperatorState: %v", err)
	}
	broker := NewPatrolActionBroker("default", h, func(context.Context, string) (PatrolActionPolicySnapshot, error) {
		return PatrolActionPolicySnapshot{EffectiveAutonomyLevel: "assisted"}, nil
	})

	disposition, err := broker.Submit(context.Background(), patrolTestProposal())
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if disposition.State != string(unified.ActionStateCompleted) {
		t.Fatalf("state = %q, want completed", disposition.State)
	}
	if executor.calls != 1 {
		t.Fatalf("executor calls = %d, want 1", executor.calls)
	}
	audit, found, err := store.GetActionAudit(disposition.ActionID)
	if err != nil || !found {
		t.Fatalf("GetActionAudit: found=%v err=%v", found, err)
	}
	if len(audit.Approvals) != 1 || audit.Approvals[0].Actor != patrolActionPolicyActor || audit.Approvals[0].Method != unified.MethodPolicy {
		t.Fatalf("policy approval = %#v", audit.Approvals)
	}

	// An idempotent proposal replay returns the terminal audit and cannot
	// rewind or execute the action a second time.
	replayed, err := broker.Submit(context.Background(), patrolTestProposal())
	if err != nil || replayed.State != string(unified.ActionStateCompleted) {
		t.Fatalf("replay disposition=%#v err=%v", replayed, err)
	}
	if executor.calls != 1 {
		t.Fatalf("replay executor calls = %d, want 1", executor.calls)
	}
}

func TestPatrolActionBrokerGlobalAutonomyDoesNotRequirePerResourceOptIn(t *testing.T) {
	tests := []struct {
		name        string
		eligibility unified.ActionAutoAuthorizationClass
		snapshot    PatrolActionPolicySnapshot
	}{
		{name: "assisted low risk", eligibility: unified.AutoAuthorizeLowRisk, snapshot: PatrolActionPolicySnapshot{EffectiveAutonomyLevel: "assisted"}},
		{name: "unlocked full elevated", eligibility: unified.AutoAuthorizeElevated, snapshot: PatrolActionPolicySnapshot{EffectiveAutonomyLevel: "full", FullModeUnlocked: true}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h, executor := newPatrolBrokerTestHandlersWithEligibility(t, unified.ApprovalAdmin, tc.eligibility)
			broker := NewPatrolActionBroker("default", h, func(context.Context, string) (PatrolActionPolicySnapshot, error) {
				return tc.snapshot, nil
			})

			disposition, err := broker.Submit(context.Background(), patrolTestProposal())
			if err != nil {
				t.Fatalf("Submit: %v", err)
			}
			if disposition.State != string(unified.ActionStateCompleted) || executor.calls != 1 {
				t.Fatalf("global autonomy did not execute without a resource override: disposition=%#v calls=%d", disposition, executor.calls)
			}
		})
	}
}

func TestPatrolActionBrokerPolicyScopeAndWindowFailClosed(t *testing.T) {
	h, executor := newPatrolBrokerTestHandlers(t, unified.ApprovalAdmin)
	store, err := h.getStore("default")
	if err != nil {
		t.Fatalf("getStore: %v", err)
	}
	if err := store.SetResourceOperatorState(unified.ResourceOperatorState{
		CanonicalID: "vm:42",
		AutoRemediationPolicy: unified.AutoRemediationPolicy{
			Enabled:         true,
			CapabilityNames: []string{"restart"},
			Window: &unified.AutoRemediationWindow{
				Timezone: "UTC", StartMinute: 60, EndMinute: 120,
			},
		},
		SetAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("SetResourceOperatorState: %v", err)
	}
	broker := NewPatrolActionBroker("default", h, func(context.Context, string) (PatrolActionPolicySnapshot, error) {
		return PatrolActionPolicySnapshot{EffectiveAutonomyLevel: "assisted"}, nil
	}).(*patrolActionBroker)
	broker.now = func() time.Time { return time.Date(2026, 7, 10, 3, 0, 0, 0, time.UTC) }

	disposition, err := broker.Submit(context.Background(), patrolTestProposal())
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if disposition.State != string(unified.ActionStatePending) || executor.calls != 0 {
		t.Fatalf("outside-window disposition=%#v calls=%d", disposition, executor.calls)
	}
}

func TestPatrolActionBrokerAutonomyModeIsAnUpperBound(t *testing.T) {
	tests := []struct {
		name        string
		eligibility unified.ActionAutoAuthorizationClass
		snapshot    PatrolActionPolicySnapshot
		wantCalls   int
	}{
		{name: "monitor denies low risk", eligibility: unified.AutoAuthorizeLowRisk, snapshot: PatrolActionPolicySnapshot{EffectiveAutonomyLevel: "monitor"}},
		{name: "approval denies low risk", eligibility: unified.AutoAuthorizeLowRisk, snapshot: PatrolActionPolicySnapshot{EffectiveAutonomyLevel: "approval"}},
		{name: "assisted denies elevated", eligibility: unified.AutoAuthorizeElevated, snapshot: PatrolActionPolicySnapshot{EffectiveAutonomyLevel: "assisted"}},
		{name: "locked full denies elevated", eligibility: unified.AutoAuthorizeElevated, snapshot: PatrolActionPolicySnapshot{EffectiveAutonomyLevel: "full"}},
		{name: "unlocked full admits elevated", eligibility: unified.AutoAuthorizeElevated, snapshot: PatrolActionPolicySnapshot{EffectiveAutonomyLevel: "full", FullModeUnlocked: true}, wantCalls: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h, executor := newPatrolBrokerTestHandlersWithEligibility(t, unified.ApprovalAdmin, tc.eligibility)
			store, err := h.getStore("default")
			if err != nil {
				t.Fatalf("getStore: %v", err)
			}
			if err := store.SetResourceOperatorState(unified.ResourceOperatorState{
				CanonicalID: "vm:42",
				AutoRemediationPolicy: unified.AutoRemediationPolicy{
					Enabled:         true,
					CapabilityNames: []string{"restart"},
				},
				SetAt: time.Now().UTC(),
			}); err != nil {
				t.Fatalf("SetResourceOperatorState: %v", err)
			}
			broker := NewPatrolActionBroker("default", h, func(context.Context, string) (PatrolActionPolicySnapshot, error) {
				return tc.snapshot, nil
			})
			disposition, err := broker.Submit(context.Background(), patrolTestProposal())
			if err != nil {
				t.Fatalf("Submit: %v", err)
			}
			if executor.calls != tc.wantCalls {
				t.Fatalf("executor calls = %d, want %d (disposition=%#v)", executor.calls, tc.wantCalls, disposition)
			}
			if tc.wantCalls == 0 && disposition.State != string(unified.ActionStatePending) {
				t.Fatalf("denied state = %q, want pending_approval", disposition.State)
			}
			if tc.wantCalls == 1 && disposition.State != string(unified.ActionStateCompleted) {
				t.Fatalf("authorized state = %q, want completed", disposition.State)
			}
		})
	}
}

// Safe auto-fix handles warnings by itself and asks about critical findings.
func TestPatrolActionBrokerSafeAutoFixAsksAboutCriticalFindings(t *testing.T) {
	for _, tc := range []struct {
		mode, severity string
		wantCalls      int
	}{
		{"assisted", "warning", 1},
		{"assisted", "critical", 0},
		{"assisted", "", 0},
		{"full", "critical", 1},
	} {
		t.Run(tc.mode+" "+tc.severity, func(t *testing.T) {
			h, executor := newPatrolBrokerTestHandlers(t, unified.ApprovalAdmin)
			broker := NewPatrolActionBroker("default", h, func(context.Context, string) (PatrolActionPolicySnapshot, error) {
				return PatrolActionPolicySnapshot{EffectiveAutonomyLevel: tc.mode, FullModeUnlocked: tc.mode == "full"}, nil
			}).(*patrolActionBroker)
			broker.findingSeverity = func(_ context.Context, orgID, findingID string) string {
				if orgID != "default" || findingID != "finding-1" {
					t.Errorf("asked about %s/%s", orgID, findingID)
				}
				return tc.severity
			}
			disposition, err := broker.Submit(context.Background(), patrolTestProposal())
			if err != nil {
				t.Fatal(err)
			}
			if executor.calls != tc.wantCalls {
				t.Fatalf("executor calls = %d, want %d (state %s)", executor.calls, tc.wantCalls, disposition.State)
			}
			if tc.wantCalls == 0 && disposition.State != string(unified.ActionStatePending) {
				t.Fatalf("state = %s, want it to wait for approval", disposition.State)
			}
		})
	}
}

func TestRouterPatrolBrokerReadsSeverityFromPatrolsOwnFindings(t *testing.T) {
	router := newTestRouter(t, &config.Config{DataPath: t.TempDir()}, nil, nil, nil, nil, "test")
	broker, ok := router.aiSettingsHandler.actionBrokerFor("default").(*patrolActionBroker)
	if !ok || broker.findingSeverity == nil {
		t.Fatal("the router's Patrol broker does not check a finding's severity")
	}
	ctx := context.WithValue(context.Background(), OrgIDContextKey, "default")
	router.aiSettingsHandler.GetAIService(ctx).GetPatrolService().GetFindings().Add(&ai.Finding{
		ID: "finding-1", Key: "disk-high", Severity: ai.FindingSeverityCritical, Category: ai.FindingCategoryCapacity,
		ResourceID: "vm:42", ResourceName: "web-42", ResourceType: "vm", Title: "Disk nearly full",
	})
	if got := broker.findingSeverity(context.Background(), "default", "finding-1"); got != "critical" {
		t.Errorf("severity = %q, want critical", got)
	}
	if got := broker.findingSeverity(context.Background(), "default", "made-up"); got != "" {
		t.Errorf("severity of an unknown finding = %q", got)
	}
}

// Restarting the container Pulse runs in would stop Pulse halfway through the
// action, so Patrol asks first even in Autopilot.
func TestPatrolActionBrokerAsksBeforeRestartingPulseItself(t *testing.T) {
	own := strings.Repeat("ab", 32)
	previous := patrolOwnContainerID
	patrolOwnContainerID = func() string { return own }
	t.Cleanup(func() { patrolOwnContainerID = previous })
	for _, mode := range []string{"assisted", "full"} {
		for containerID, wantCalls := range map[string]int{own: 0, strings.Repeat("cd", 32): 1} {
			h, executor := newPatrolBrokerTestHandlers(t, unified.ApprovalAdmin)
			now := time.Now().UTC()
			h.SetStateProvider(resourceUnifiedSeedProvider{
				snapshot: models.StateSnapshot{LastUpdate: now},
				resources: []unified.Resource{{
					ID: "app-container:one", Type: unified.ResourceTypeAppContainer, Name: "pulse", Status: unified.StatusOnline,
					LastSeen: now, UpdatedAt: now, Sources: []unified.DataSource{unified.SourceDocker},
					Docker: &unified.DockerData{ContainerID: containerID, Hostname: "docker1"},
					Capabilities: []unified.ResourceCapability{{
						Name: "restart", Type: unified.CapabilityTypeCommon, Description: "Restart this container",
						MinimumApprovalLevel: unified.ApprovalAdmin, AutoAuthorization: unified.AutoAuthorizeLowRisk, InternalHandler: "docker.container.lifecycle",
					}},
				}},
			})
			broker := NewPatrolActionBroker("default", h, func(context.Context, string) (PatrolActionPolicySnapshot, error) {
				return PatrolActionPolicySnapshot{EffectiveAutonomyLevel: mode, FullModeUnlocked: mode == "full"}, nil
			})
			proposal := patrolTestProposal()
			proposal.ResourceID, proposal.Params = "app-container:one", nil
			disposition, err := broker.Submit(context.Background(), proposal)
			if err != nil {
				t.Fatal(err)
			}
			if executor.calls != wantCalls {
				t.Errorf("%s, container %.4s: executor calls = %d, want %d (state %s)", mode, containerID, executor.calls, wantCalls, disposition.State)
			}
		}
	}
}

func TestPatrolActionBrokerDispatchTimePolicyRevocation(t *testing.T) {
	h, executor := newPatrolBrokerTestHandlers(t, unified.ApprovalAdmin)
	store, err := h.getStore("default")
	if err != nil {
		t.Fatalf("getStore: %v", err)
	}
	if err := store.SetResourceOperatorState(unified.ResourceOperatorState{
		CanonicalID: "vm:42",
		AutoRemediationPolicy: unified.AutoRemediationPolicy{
			Enabled:         true,
			CapabilityNames: []string{"restart"},
		},
		SetAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("SetResourceOperatorState: %v", err)
	}
	policyReads := 0
	broker := NewPatrolActionBroker("default", h, func(context.Context, string) (PatrolActionPolicySnapshot, error) {
		policyReads++
		if policyReads == 1 {
			return PatrolActionPolicySnapshot{EffectiveAutonomyLevel: "assisted"}, nil
		}
		return PatrolActionPolicySnapshot{EffectiveAutonomyLevel: "approval"}, nil
	})

	disposition, err := broker.Submit(context.Background(), patrolTestProposal())
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if disposition.State != string(unified.ActionStateFailed) || executor.calls != 0 {
		t.Fatalf("revoked disposition=%#v calls=%d", disposition, executor.calls)
	}
	record, found, err := store.GetActionAudit(disposition.ActionID)
	if err != nil || !found {
		t.Fatalf("GetActionAudit: found=%v err=%v", found, err)
	}
	if len(record.Approvals) != 0 || record.Result == nil || !strings.HasPrefix(record.Result.ErrorMessage, "policy_authorization_revoked:") {
		t.Fatalf("revoked policy left reusable authority: approvals=%#v result=%#v", record.Approvals, record.Result)
	}
}

func TestPatrolActionBrokerRequiresCorrelationIdentity(t *testing.T) {
	h, _ := newPatrolBrokerTestHandlers(t, unified.ApprovalAdmin)
	broker := NewPatrolActionBroker("default", h)

	missingFinding := patrolTestProposal()
	missingFinding.FindingID = " "
	if _, err := broker.Submit(context.Background(), missingFinding); err == nil {
		t.Fatal("proposal without finding id must be refused")
	}

	missingInvestigation := patrolTestProposal()
	missingInvestigation.InvestigationID = ""
	if _, err := broker.Submit(context.Background(), missingInvestigation); err == nil {
		t.Fatal("proposal without investigation id must be refused")
	}

	store, err := h.getStore("default")
	if err != nil {
		t.Fatalf("getStore: %v", err)
	}
	audits, err := store.GetActionAudits("vm:42", time.Time{}, 10)
	if err != nil {
		t.Fatalf("GetActionAudits: %v", err)
	}
	if len(audits) != 0 {
		t.Fatalf("identity-less proposals must not persist audits, got %d", len(audits))
	}
}

func TestPatrolActionBrokerSubmitPublishesOrgScopedTransition(t *testing.T) {
	h, _ := newPatrolBrokerTestHandlers(t, unified.ApprovalAdmin)
	var gotOrg string
	var gotState unified.ActionState
	var gotOrigin *unified.ActionOrigin
	h.SetActionTransitionPublisher(func(orgID string, record unified.ActionAuditRecord) {
		gotOrg = orgID
		gotState = record.State
		gotOrigin = record.Origin
	})
	broker := NewPatrolActionBroker("default", h)

	if _, err := broker.Submit(context.Background(), patrolTestProposal()); err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if gotOrg != "default" {
		t.Fatalf("transition org = %q, want default", gotOrg)
	}
	if gotState != unified.ActionStatePending {
		t.Fatalf("transition state = %q, want pending_approval", gotState)
	}
	if gotOrigin == nil || gotOrigin.FindingID != "finding-1" {
		t.Fatalf("transition origin = %#v", gotOrigin)
	}
}

func TestPatrolTypedActionJourneyDetectPlanApproveExecuteVerifyAndReconcile(t *testing.T) {
	resources, executor := newPatrolBrokerTestHandlers(t, unified.ApprovalAdmin)
	executor.result = &unified.ExecutionResult{
		Success: true,
		Output:  "restart dispatched",
		Verification: &unified.ActionVerificationResult{
			Ran: true, Success: true, RanAt: time.Now().UTC(), Note: "workload health confirmed",
		},
	}
	aiHandler, patrol, _, _ := setupAIHandlerWithPatrol(t)
	pushes := make(chan relay.PushNotificationPayload, 1)
	patrol.SetPushNotifyCallback(func(payload relay.PushNotificationPayload) { pushes <- payload })
	finding := addPatrolFindingForResource(t, patrol, "finding-1", time.Now().UTC(), "vm:42", "Unhealthy workload")
	investigations := newTestInvestigationStore()
	investigation := investigations.Create(finding.ID, "session-1")
	if investigation.ID != "inv-1" {
		t.Fatalf("investigation id = %q, journey proposal expects inv-1", investigation.ID)
	}
	aiHandler.investigationStores = map[string]aicontracts.InvestigationStore{"default": investigations}
	aiHandler.SetResourceStoreProvider(resources.getStore)
	resources.SetActionTransitionPublisher(aiHandler.ReconcilePatrolActionTransition)

	disposition, err := NewPatrolActionBroker("default", resources).Submit(context.Background(), patrolTestProposal())
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	planned := investigations.Get(investigation.ID)
	if planned.Action == nil || planned.Action.ActionID != disposition.ActionID || planned.Action.State != string(unified.ActionStatePending) {
		t.Fatalf("planned investigation action = %#v", planned.Action)
	}
	if planned.Outcome != aicontracts.OutcomeFixQueued {
		t.Fatalf("planned outcome = %q", planned.Outcome)
	}

	decisionRec := httptest.NewRecorder()
	decisionReq := httptest.NewRequest(http.MethodPost, "/api/actions/"+disposition.ActionID+"/decision", bytes.NewBufferString(`{"outcome":"approved","reason":"maintenance window"}`))
	decisionReq.SetPathValue("id", disposition.ActionID)
	decisionReq = decisionReq.WithContext(auth.WithUser(decisionReq.Context(), "operator@example.com"))
	resources.HandleDecideAction(decisionRec, actionHandlerTestRequest(decisionReq, ""))
	if decisionRec.Code != http.StatusOK {
		t.Fatalf("decision status = %d body=%s", decisionRec.Code, decisionRec.Body.String())
	}

	executionRec := httptest.NewRecorder()
	executionReq := httptest.NewRequest(http.MethodPost, "/api/actions/"+disposition.ActionID+"/execute", bytes.NewBufferString(`{"reason":"approved maintenance window"}`))
	executionReq.SetPathValue("id", disposition.ActionID)
	executionReq = executionReq.WithContext(auth.WithUser(executionReq.Context(), "operator@example.com"))
	resources.HandleExecuteAction(executionRec, actionHandlerTestRequest(executionReq, ""))
	if executionRec.Code != http.StatusOK {
		t.Fatalf("execution status = %d body=%s", executionRec.Code, executionRec.Body.String())
	}

	completed := investigations.Get(investigation.ID)
	if completed.Action == nil || completed.Action.State != string(unified.ActionStateCompleted) {
		t.Fatalf("completed investigation action = %#v", completed.Action)
	}
	if completed.Outcome != aicontracts.OutcomeFixVerificationUnknown {
		t.Fatalf("completed outcome = %q, want verification unknown", completed.Outcome)
	}
	updatedFinding := patrol.GetFindings().Get(finding.ID)
	if updatedFinding == nil || updatedFinding.InvestigationOutcome != string(aicontracts.OutcomeFixVerificationUnknown) || updatedFinding.ResolvedAt != nil {
		t.Fatalf("reconciled finding = %#v", updatedFinding)
	}
	store, err := resources.getStore("default")
	if err != nil {
		t.Fatalf("getStore: %v", err)
	}
	audit, found, err := store.GetActionAudit(disposition.ActionID)
	if err != nil || !found || audit.VerificationOutcome.Status != unified.VerificationVerified {
		t.Fatalf("terminal audit: found=%v err=%v audit=%#v", found, err, audit)
	}
	if executor.calls != 1 {
		t.Fatalf("executor calls = %d, want exactly one", executor.calls)
	}
	select {
	case push := <-pushes:
		if push.ActionType != relay.PushActionViewFixResult || push.ActionID != finding.ID || push.Body != "Action completed; verification was inconclusive" {
			t.Fatalf("terminal push = %#v", push)
		}
	default:
		t.Fatal("agent-attested lifecycle did not publish an honest terminal mobile notification")
	}
}

func TestPatrolActionBrokerPlanDoesNotProgressAutomaticPolicy(t *testing.T) {
	h, executor := newPatrolBrokerTestHandlers(t, unified.ApprovalAdmin)
	configurePatrolAutoAuthorization(t, h)
	broker := NewPatrolActionBroker("default", h, func(context.Context, string) (PatrolActionPolicySnapshot, error) {
		return PatrolActionPolicySnapshot{EffectiveAutonomyLevel: "assisted"}, nil
	}).(*patrolActionBroker)
	disposition, err := broker.Plan(context.Background(), patrolTestProposal())
	if err != nil {
		t.Fatal(err)
	}
	if disposition.State != string(unified.ActionStatePending) || executor.calls != 0 {
		t.Fatalf("plan progressed action: state=%s calls=%d", disposition.State, executor.calls)
	}
	record, found, err := broker.lifecycle().Get("default", disposition.ActionID)
	if err != nil || !found || len(record.Approvals) != 0 || record.Result != nil {
		t.Fatalf("plan carried execution authority: found=%v err=%v record=%#v", found, err, record)
	}
	accepted, err := broker.Submit(context.Background(), patrolTestProposal())
	if err != nil || accepted.ActionID != disposition.ActionID || executor.calls != 1 {
		t.Fatalf("core policy continuation: disposition=%#v calls=%d err=%v", accepted, executor.calls, err)
	}
}

func TestPatrolActionBrokerPlanningReplaySurvivesLostRegistry(t *testing.T) {
	h, executor := newPatrolBrokerTestHandlers(t, unified.ApprovalAdmin)
	broker := NewPatrolActionBroker("default", h).(*patrolActionBroker)
	lifecycle := broker.lifecycle()
	broker.lifecycle = func() *actionlifecycle.Service { return lifecycle }
	first, err := broker.Plan(context.Background(), patrolTestProposal())
	if err != nil {
		t.Fatal(err)
	}
	lifecycle.Registry = func(string) (*unified.ResourceRegistry, error) { return nil, errors.New("registry unavailable") }
	again, err := broker.Plan(context.Background(), patrolTestProposal())
	if err != nil || again.ActionID != first.ActionID || again.Plan.PlanHash != first.Plan.PlanHash {
		t.Fatalf("replay lost existing plan: %+v %v", again, err)
	}
	if executor.calls != 0 {
		t.Fatal("planning replay executed infrastructure")
	}
}

// A default agent install reports for monitoring with commands off. On real
// monitor state, Patrol's catalog for a container on that host must offer no
// action, name the host as commands-off, and refuse a proposal with that
// reason. It must not read as a disconnected agent, which is a different
// state with a different fix.
func TestPatrolCatalogSeparatesCommandsOffFromDisconnected(t *testing.T) {
	const containerID = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	now := time.Now().UTC()
	setup := func(t *testing.T, commandsEnabled, sessionConnected bool) (aicontracts.OrchestratorActionBroker, string) {
		t.Helper()
		h := newActionTestResourceHandlers(t, &config.Config{DataPath: t.TempDir()})
		h.SetStateProvider(resourceStateProvider{snapshot: models.StateSnapshot{
			LastUpdate: now,
			Hosts: []models.Host{{
				ID: "agent-docker01", Hostname: "docker01", MachineID: "machine-docker01",
				Status: "online", LastSeen: now, CommandsEnabled: commandsEnabled,
			}},
			DockerHosts: []models.DockerHost{{
				ID: "agent-docker01", AgentID: "agent-docker01", Hostname: "docker01", MachineID: "machine-docker01",
				Status: "online", LastSeen: now, Runtime: "docker",
				Containers: []models.DockerContainer{{ID: containerID, Name: "web", Image: "nginx:1.27", State: "running", Status: "Up 2 hours"}},
			}},
		}})
		agents := &fakeDockerActionAgentCommander{connected: map[string]bool{"agent-docker01": sessionConnected}}
		h.SetActionExecutor(newRoutedActionExecutor(h, newDockerContainerActionExecutor(h, agents)))
		registry, err := h.buildRegistry("default")
		if err != nil {
			t.Fatalf("buildRegistry: %v", err)
		}
		for _, container := range registry.DockerContainers() {
			if container != nil && container.Name() == "web" {
				return NewPatrolActionBroker("default", h), container.ID()
			}
		}
		t.Fatal("the web container is not in the registry")
		return nil, ""
	}
	proposal := func(resourceID string) aicontracts.ActionProposal {
		return aicontracts.ActionProposal{
			ProposalID: "proposal-1", FindingID: "finding-1", InvestigationID: "investigation-1",
			ResourceID: resourceID, CapabilityName: "restart", Reason: "the web worker died",
		}
	}

	t.Run("commands off", func(t *testing.T) {
		broker, resourceID := setup(t, false, false)
		catalog, err := broker.Capabilities(context.Background(), resourceID)
		if err != nil {
			t.Fatalf("Capabilities: %v", err)
		}
		if len(catalog.Capabilities) != 0 {
			t.Fatalf("a commands-off host must offer no runnable action, got %#v", catalog.Capabilities)
		}
		if len(catalog.Unavailable) == 0 {
			t.Fatal("the declared container actions must be listed as unavailable")
		}
		for _, refusal := range catalog.Unavailable {
			if refusal.ReasonCode != actionlifecycle.ReasonCodeHostCommandsDisabled {
				t.Fatalf("refusal %q code = %q, want %q", refusal.Name, refusal.ReasonCode, actionlifecycle.ReasonCodeHostCommandsDisabled)
			}
			if !strings.Contains(refusal.Reason, "Commands are not enabled on the Pulse agent on docker01.") || strings.Contains(refusal.Reason, "not connected") {
				t.Fatalf("refusal %q reason = %q", refusal.Name, refusal.Reason)
			}
		}
		host := catalog.CommandsDisabled
		if host == nil || host.HostName != "docker01" || host.HostResourceID == "" {
			t.Fatalf("CommandsDisabled = %#v, want docker01", host)
		}
		if host.Reason != "Commands are not enabled on the Pulse agent on docker01." ||
			host.Step != `To allow them, run the Pulse install command on docker01 again with "Allow Pulse to run commands on this host" ticked.` {
			t.Fatalf("CommandsDisabled copy = %#v", host)
		}

		_, err = broker.Submit(context.Background(), proposal(resourceID))
		if !errors.Is(err, unified.ErrActionExecutionUnavailable) {
			t.Fatalf("Submit error = %v, want execution unavailable", err)
		}
		if !strings.Contains(err.Error(), "Commands are not enabled on the Pulse agent on docker01.") || strings.Contains(err.Error(), "not connected") {
			t.Fatalf("Submit refusal = %q", err.Error())
		}
		var refused *actionlifecycle.AvailabilityRefusedError
		if !errors.As(err, &refused) || refused.Readiness.ReasonCode != actionlifecycle.ReasonCodeHostCommandsDisabled {
			t.Fatalf("Submit refusal readiness = %#v", refused)
		}
	})

	t.Run("commands on, session down", func(t *testing.T) {
		broker, resourceID := setup(t, true, false)
		catalog, err := broker.Capabilities(context.Background(), resourceID)
		if err != nil {
			t.Fatalf("Capabilities: %v", err)
		}
		if len(catalog.Capabilities) != 0 || len(catalog.Unavailable) == 0 {
			t.Fatalf("catalog = %#v, want every action unavailable", catalog)
		}
		for _, refusal := range catalog.Unavailable {
			if refusal.ReasonCode != actionlifecycle.ReasonCodeCommandAgentDisconnected || strings.Contains(refusal.Reason, "not enabled") {
				t.Fatalf("refusal = %#v, want disconnected", refusal)
			}
		}
		if catalog.CommandsDisabled != nil {
			t.Fatalf("CommandsDisabled = %#v, want unset when commands are enabled", catalog.CommandsDisabled)
		}
		if _, err := broker.Submit(context.Background(), proposal(resourceID)); err == nil || strings.Contains(err.Error(), "not enabled") {
			t.Fatalf("Submit refusal = %v, want the disconnected reason", err)
		}
	})

	t.Run("commands on, session up", func(t *testing.T) {
		broker, resourceID := setup(t, true, true)
		catalog, err := broker.Capabilities(context.Background(), resourceID)
		if err != nil {
			t.Fatalf("Capabilities: %v", err)
		}
		if len(catalog.Capabilities) == 0 || len(catalog.Unavailable) != 0 || catalog.CommandsDisabled != nil {
			t.Fatalf("catalog = %#v, want runnable actions and no refusal", catalog)
		}
	})
}

// A crashed container whose image has a newer build offers both start and
// update. The agent leaves a stopped container stopped when it updates it, so
// the catalog Patrol reads must not let update pass for the way to bring the
// service back.
func TestPatrolCatalogForACrashedContainerSaysUpdateLeavesItStopped(t *testing.T) {
	const containerID = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	now := time.Now().UTC()
	h := newActionTestResourceHandlers(t, &config.Config{DataPath: t.TempDir()})
	h.SetStateProvider(resourceStateProvider{snapshot: models.StateSnapshot{
		LastUpdate: now,
		Hosts: []models.Host{{
			ID: "agent-docker01", Hostname: "docker01", MachineID: "machine-docker01",
			Status: "online", LastSeen: now, CommandsEnabled: true,
		}},
		DockerHosts: []models.DockerHost{{
			ID: "agent-docker01", AgentID: "agent-docker01", Hostname: "docker01", MachineID: "machine-docker01",
			Status: "online", LastSeen: now, Runtime: "docker",
			Containers: []models.DockerContainer{{
				ID: containerID, Name: "worker", Image: "example/worker:v1", State: "exited", Status: "Exited (139) 4 minutes ago", ExitCode: 139,
				UpdateStatus: &models.DockerContainerUpdateStatus{
					UpdateAvailable: true,
					CurrentDigest:   "sha256:" + strings.Repeat("1", 64),
					LatestDigest:    "sha256:" + strings.Repeat("2", 64),
				},
			}},
		}},
	}})
	agents := &fakeDockerActionAgentCommander{connected: map[string]bool{"agent-docker01": true}}
	h.SetActionExecutor(newRoutedActionExecutor(h, newDockerContainerActionExecutor(h, agents)))
	registry, err := h.buildRegistry("default")
	if err != nil {
		t.Fatalf("buildRegistry: %v", err)
	}
	resourceID := ""
	for _, container := range registry.DockerContainers() {
		if container != nil && container.Name() == "worker" {
			resourceID = container.ID()
		}
	}
	if resourceID == "" {
		t.Fatal("the worker container is not in the registry")
	}

	catalog, err := NewPatrolActionBroker("default", h).Capabilities(context.Background(), resourceID)
	if err != nil {
		t.Fatalf("Capabilities: %v", err)
	}
	descriptions := map[string]string{}
	for _, capability := range catalog.Capabilities {
		descriptions[capability.Name] = capability.Description
	}
	if len(descriptions) != 2 || descriptions["start"] == "" || descriptions["update"] == "" {
		t.Fatalf("catalog = %#v, want start and update", catalog.Capabilities)
	}
	if update := descriptions["update"]; !strings.Contains(update, "stays stopped") || !strings.Contains(update, "does not start it") || strings.Contains(update, "rollback") {
		t.Fatalf("update description = %q, want it to say the container stays stopped", update)
	}
	if start := descriptions["start"]; !strings.Contains(start, "Start this Docker container") {
		t.Fatalf("start description = %q", start)
	}
}
