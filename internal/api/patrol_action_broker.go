package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/actionlifecycle"
	"github.com/rcourtman/pulse-go-rewrite/internal/actionplanner"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/tools"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/system"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/aicontracts"
)

// patrolActionBrokerActor is the fixed requestedBy identity for every
// Patrol-proposed action. Enterprise code cannot influence it.
const patrolActionBrokerActor = "pulse_patrol"

// patrolActionOriginSurface tags Patrol-proposed action audits so later
// decisions and terminal outcomes can be reconciled onto the finding.
const patrolActionOriginSurface = "patrol"

const patrolActionPolicyActor = "pulse_patrol_policy"

// PatrolActionPolicySnapshot is core-owned authorization posture. Enterprise
// code and model output cannot populate it.
type PatrolActionPolicySnapshot struct {
	EffectiveAutonomyLevel string
	FullModeUnlocked       bool
	EmergencyStop          bool
	PolicyVersion          string
}

type PatrolActionPolicyProvider func(ctx context.Context, orgID string) (PatrolActionPolicySnapshot, error)

type patrolActionPolicyInputs struct {
	snapshot      PatrolActionPolicySnapshot
	tenantLoaded  bool
	tenantErr     error
	capability    *unified.ResourceCapability
	capabilityErr error
	resourceState unified.ResourceOperatorState
	resourceFound bool
	resourceErr   error
	// needsPerson withholds automatic authority whatever the mode allows.
	needsPerson bool
}

type patrolActionPolicyEvaluation struct {
	factors        []unified.ActionPolicyAuthorityFactor
	autoAuthorized bool
	reason         string
	err            error
}

// patrolActionBroker is the org-bound core adapter behind
// aicontracts.OrchestratorActionBroker. It routes every Patrol proposal
// through the shared action lifecycle service: identical registry lookup,
// capability validation, availability checks, plan hashing, and audit
// persistence as the REST plan endpoint. Core may authorize and execute an
// eligible proposal under stored tenant/resource policy; the enterprise
// investigation side stays a proposer, never a dispatcher.
type patrolActionBroker struct {
	orgID string
	// lifecycle resolves the shared service per call so late-bound
	// executor and publisher wiring on ResourceHandlers stays current.
	lifecycle func() *actionlifecycle.Service
	// readState resolves the tenant's resources for the catalog's command
	// access fact. Nil leaves that fact unset.
	readState func(orgID string) (unified.ReadState, error)
	policy    PatrolActionPolicyProvider
	now       func() time.Time
	// proposalNote adds what Pulse knows and the proposal's author may not
	// have said. Nil adds nothing.
	proposalNote PatrolProposalNoteProvider
	// findingSeverity reads the finding a proposal answers from Patrol's own
	// store, never from the proposal. Nil applies no severity limit.
	findingSeverity PatrolFindingSeverityProvider
}

// PatrolFindingSeverityProvider returns the severity of a stored finding, or ""
// when Pulse has no such finding.
type PatrolFindingSeverityProvider func(ctx context.Context, orgID, findingID string) string

// PatrolProposalNoteProvider returns a sentence Pulse adds to a proposal's
// reason before it is planned, or "" for none. The reason is what the person
// approving reads, so a fact that should stop them approving blind belongs
// there whatever the model wrote.
type PatrolProposalNoteProvider func(ctx context.Context, orgID string, proposal aicontracts.ActionProposal) string

// NewPatrolActionBrokerWithProposalNote builds the Patrol proposal broker
// with a note provider.
func NewPatrolActionBrokerWithProposalNote(orgID string, resources *ResourceHandlers, note PatrolProposalNoteProvider, policy ...PatrolActionPolicyProvider) aicontracts.OrchestratorActionBroker {
	broker := NewPatrolActionBroker(orgID, resources, policy...)
	if typed, ok := broker.(*patrolActionBroker); ok {
		typed.proposalNote = note
	}
	return broker
}

// withProposalNote appends Pulse's own sentence to a proposal's reason. It
// runs on every plan and submit of the same proposal and adds the sentence
// once, so the planned action and a later submit carry the same reason.
func (b *patrolActionBroker) withProposalNote(ctx context.Context, proposal aicontracts.ActionProposal) aicontracts.ActionProposal {
	if b == nil || b.proposalNote == nil {
		return proposal
	}
	note := strings.TrimSpace(b.proposalNote(ctx, b.orgID, proposal))
	if note == "" || strings.Contains(proposal.Reason, note) {
		return proposal
	}
	reason := strings.TrimSpace(proposal.Reason)
	if reason != "" && !strings.ContainsAny(reason[len(reason)-1:], ".!?") {
		reason += "."
	}
	proposal.Reason = strings.TrimSpace(reason + " " + note)
	return proposal
}

// NewPatrolActionBroker builds the tenant-bound Patrol proposal broker over
// the shared action lifecycle service.
func NewPatrolActionBroker(orgID string, resources *ResourceHandlers, policy ...PatrolActionPolicyProvider) aicontracts.OrchestratorActionBroker {
	broker := &patrolActionBroker{
		orgID:     strings.TrimSpace(orgID),
		lifecycle: resources.ActionLifecycle,
		readState: func(orgID string) (unified.ReadState, error) {
			registry, err := resources.buildRegistry(orgID)
			if err != nil || registry == nil {
				return nil, err
			}
			return registry, nil
		},
	}
	if len(policy) > 0 {
		broker.policy = policy[0]
	}
	return broker
}

// NewActionRefreshPlanner reconstructs trusted planning inputs for both
// operator-originated and broker-originated replacement plans. Patrol plans
// are rebound to the service actor and freshly evaluated policy authorities;
// the authenticated operator only requests the refresh and cannot author
// those fields.
func NewActionRefreshPlanner(resources *ResourceHandlers, policy PatrolActionPolicyProvider) actionlifecycle.RefreshPlanner {
	return func(ctx context.Context, orgID string, previous unified.ActionAuditRecord, actor unified.ActionActor, requestID string) (unified.ActionRequest, actionlifecycle.PlanOptions, error) {
		req := previous.Request
		req.RequestID = requestID
		req.Actor = unified.ActionActor{}
		req.RequestedBy = ""
		opts := actionlifecycle.PlanOptions{Actor: actor, Origin: previous.Origin}
		if !isPatrolActionOrigin(previous.Origin) {
			return req, opts, nil
		}
		proposal := aicontracts.ActionProposal{
			ProposalID:      requestID,
			FindingID:       previous.Origin.FindingID,
			InvestigationID: previous.Origin.InvestigationID,
			ResourceID:      previous.Request.ResourceID,
			CapabilityName:  previous.Request.CapabilityName,
			Params:          previous.Request.Params,
			Reason:          previous.Request.Reason,
			EvidenceIDs:     append([]string(nil), previous.Origin.EvidenceIDs...),
		}
		broker := &patrolActionBroker{orgID: orgID, lifecycle: resources.ActionLifecycle, policy: policy}

		opts.RequireOperatorSensitiveParams = true
		factors, _ := broker.planPolicyFactors(ctx, proposal, broker.currentTime())
		req.RequestedBy = patrolActionBrokerActor
		opts.Actor = unified.ActionActor{
			SubjectID:    patrolActionBrokerActor,
			Kind:         unified.ActionActorService,
			CredentialID: "service:patrol-action-broker",
			OrgID:        orgID,
		}
		opts.PolicyFactors = factors
		opts.TTL = actionplanner.DefaultPatrolPlanTTL
		return req, opts, nil
	}
}

func (b *patrolActionBroker) Capabilities(ctx context.Context, resourceID string) (aicontracts.ActionCapabilityCatalog, error) {
	resourceID = unified.CanonicalResourceID(resourceID)
	// The catalog lists what planning would accept now. A capability the
	// resource declares but cannot run goes to Unavailable with its reason,
	// so an investigation is not invited to propose what will be refused.
	// Executors judge availability for the organization in the context, and
	// an investigation's context is not a request's, so bind the broker's own.
	if b.orgID != "" {
		ctx = context.WithValue(ctx, OrgIDContextKey, b.orgID)
	}
	lifecycleCatalog, err := b.lifecycle().CapabilityCatalog(ctx, b.orgID, resourceID)
	if err != nil {
		return aicontracts.ActionCapabilityCatalog{}, err
	}
	catalog := aicontracts.ActionCapabilityCatalog{
		ResourceID:       resourceID,
		Capabilities:     make([]aicontracts.ActionCapabilityInfo, 0, len(lifecycleCatalog.Runnable)),
		CommandsDisabled: b.commandsDisabledHost(resourceID),
	}
	for _, refusal := range lifecycleCatalog.Refused {
		catalog.Unavailable = append(catalog.Unavailable, aicontracts.ActionCapabilityRefusal{
			Name:       refusal.Name,
			ReasonCode: refusal.ReasonCode,
			Reason:     refusal.Reason,
		})
	}
	catalog.GuestActionsUnavailable = b.guestActionsUnavailable(resourceID, lifecycleCatalog.Refused)
	if catalog.CommandsDisabled == nil {
		catalog.Reads = b.commandReadHost(resourceID)
	}
	for _, capability := range lifecycleCatalog.Runnable {
		info := aicontracts.ActionCapabilityInfo{
			Name:                 capability.Name,
			Description:          capability.Description,
			MinimumApprovalLevel: string(capability.MinimumApprovalLevel),
			AutoAuthorization:    string(unified.NormalizeActionAutoAuthorizationClass(capability.AutoAuthorization)),
			Platform:             capability.Platform,
			Params:               make([]aicontracts.ActionCapabilityParamInfo, 0, len(capability.Params)),
		}
		for _, param := range capability.Params {
			info.Params = append(info.Params, aicontracts.ActionCapabilityParamInfo{
				Name:        param.Name,
				Type:        param.Type,
				Required:    param.Required,
				Enum:        append([]string(nil), param.Enum...),
				Pattern:     param.Pattern,
				Description: param.Description,
				Sensitive:   param.IsSensitive,
			})
		}
		catalog.Capabilities = append(catalog.Capabilities, info)
	}
	return catalog, nil
}

// commandsDisabledHost reports the host whose agent serves the resource when
// that agent says commands are off. It is the answer the AI read tools give
// for the same resource, so the prompt and a refused read cannot disagree.
func (b *patrolActionBroker) commandsDisabledHost(resourceID string) *aicontracts.CommandsDisabledHost {
	if b.readState == nil {
		return nil
	}
	readState, err := b.readState(b.orgID)
	if err != nil || readState == nil {
		return nil
	}
	host, disabled := tools.CommandsDisabledHostForTarget(readState, resourceID)
	if !disabled {
		return nil
	}
	return &aicontracts.CommandsDisabledHost{
		HostResourceID: host.ResourceID,
		HostName:       host.Name,
		Reason:         actionlifecycle.HostCommandsDisabledReason(host.Name),
		Step:           actionlifecycle.HostCommandsDisabledStep(host.Name),
	}
}

// commandReadHost reports the host whose agent takes reads for the resource
// when that agent says commands are on. It asks the AI read tools' own
// routing, so the prompt cannot say a read works where pulse_read would go
// somewhere else.
func (b *patrolActionBroker) commandReadHost(resourceID string) *aicontracts.CommandReadHost {
	if b.readState == nil {
		return nil
	}
	readState, err := b.readState(b.orgID)
	if err != nil || readState == nil {
		return nil
	}
	host, ok := tools.CommandReadHostForTarget(readState, resourceID)
	if !ok {
		return nil
	}
	return &aicontracts.CommandReadHost{HostResourceID: host.ResourceID, HostName: host.Name, Guest: host.Guest}
}

// guestActionsUnavailable reports the guest actions the executor refused
// because of how the guest's node is set up: no action runner for stop,
// shutdown or reboot, or no agent that can start a guest. It reads the
// executor's own refusals and repeats their words, so it cannot claim
// something is missing when planning would accept the action. A start
// refused because the node's agent has commands off is not reported here: the
// catalog's commands fact carries that, with its step. A stop or reboot
// refused for want of a runner still is, on any node.
func (b *patrolActionBroker) guestActionsUnavailable(resourceID string, refused []unified.ResourceActionReadiness) *aicontracts.GuestActionsUnavailable {
	var actions []string
	reason, startReason := "", ""
	for _, refusal := range refused {
		name := strings.TrimSpace(refusal.Name)
		if name == "" || !actionlifecycle.IsProxmoxGuestActionUnavailableReasonCode(refusal.ReasonCode) {
			continue
		}
		actions = append(actions, name)
		if reason == "" {
			reason = strings.TrimSpace(refusal.Reason)
		}
		if name == "start" {
			startReason = strings.TrimSpace(refusal.Reason)
		}
	}
	if len(actions) == 0 {
		return nil
	}
	sort.Strings(actions)
	// A refused start is why a run on a dead guest hands back, so its
	// sentence is the one the fact carries.
	fact := &aicontracts.GuestActionsUnavailable{Actions: actions, Reason: firstNonEmpty(startReason, reason)}
	if b.readState != nil {
		if readState, err := b.readState(b.orgID); err == nil && readState != nil {
			if resource := unified.ResolveResourceContext(readState, resourceID).Resource; resource != nil {
				fact.GuestName = strings.TrimSpace(resource.Name)
				fact.NodeName = proxmoxGuestNodeLabel(*resource)
			}
		}
	}
	return fact
}

// Plan persists the canonical plan without requesting approval or execution.
// It lets an investigation observe real planning acceptance or refusal during
// its model turn. Only the core caller may separately request policy progression.
func (b *patrolActionBroker) Plan(ctx context.Context, proposal aicontracts.ActionProposal) (aicontracts.ActionDisposition, error) {
	return b.submit(ctx, proposal, false)
}

func (b *patrolActionBroker) Submit(ctx context.Context, proposal aicontracts.ActionProposal) (aicontracts.ActionDisposition, error) {
	return b.submit(ctx, proposal, true)
}

func (b *patrolActionBroker) submit(ctx context.Context, proposal aicontracts.ActionProposal, progressPolicy bool) (aicontracts.ActionDisposition, error) {
	proposal.ProposalID = strings.TrimSpace(proposal.ProposalID)
	if proposal.ProposalID == "" {
		return aicontracts.ActionDisposition{}, fmt.Errorf("action proposal requires a request identity")
	}
	proposal.FindingID = strings.TrimSpace(proposal.FindingID)
	proposal.InvestigationID = strings.TrimSpace(proposal.InvestigationID)
	proposal.ResourceID = unified.CanonicalResourceID(proposal.ResourceID)
	proposal.CapabilityName = strings.TrimSpace(proposal.CapabilityName)
	proposal.Reason = strings.TrimSpace(proposal.Reason)
	if proposal.ResourceID == "" {
		return aicontracts.ActionDisposition{}, fmt.Errorf("action proposal requires a resource id")
	}
	if proposal.CapabilityName == "" {
		return aicontracts.ActionDisposition{}, fmt.Errorf("action proposal requires a capability name")
	}
	if proposal.Reason == "" {
		return aicontracts.ActionDisposition{}, fmt.Errorf("action proposal requires a reason")
	}
	// Finding and investigation identity are required before persistence:
	// without them the planned action cannot be deterministically
	// reconciled back onto its Patrol finding at decision or terminal
	// time, which would orphan a valid governed action.
	if proposal.FindingID == "" {
		return aicontracts.ActionDisposition{}, fmt.Errorf("action proposal requires a finding id")
	}
	if proposal.InvestigationID == "" {
		return aicontracts.ActionDisposition{}, fmt.Errorf("action proposal requires an investigation id")
	}
	// As in Capabilities: executors plan and dispatch for the organization in
	// the context, so bind the broker's own before the lifecycle sees it.
	if b.orgID != "" {
		ctx = context.WithValue(ctx, OrgIDContextKey, b.orgID)
	}
	proposal = b.withProposalNote(ctx, proposal)

	policyFactors, planningAutoAuthorized := b.planPolicyFactors(ctx, proposal, b.currentTime())

	plan, err := b.lifecycle().PlanWithOptions(ctx, b.orgID, unified.ActionRequest{
		RequestID:      proposal.ProposalID,
		ResourceID:     proposal.ResourceID,
		CapabilityName: proposal.CapabilityName,
		Params:         proposal.Params,
		Reason:         proposal.Reason,
		RequestedBy:    patrolActionBrokerActor,
	}, actionlifecycle.PlanOptions{
		RequireOperatorSensitiveParams: true,
		Actor: unified.ActionActor{
			SubjectID:    patrolActionBrokerActor,
			Kind:         unified.ActionActorService,
			CredentialID: "service:patrol-action-broker",
			OrgID:        b.orgID,
		},
		Origin: &unified.ActionOrigin{
			Surface:         patrolActionOriginSurface,
			FindingID:       proposal.FindingID,
			InvestigationID: proposal.InvestigationID,
			ProposalID:      proposal.ProposalID,
			EvidenceIDs:     append([]string(nil), proposal.EvidenceIDs...),
		},
		PolicyFactors: policyFactors,
		TTL:           actionplanner.DefaultPatrolPlanTTL,
	})
	if err != nil {
		return aicontracts.ActionDisposition{}, err
	}

	record, found, err := b.lifecycle().Get(b.orgID, plan.ActionID)
	if err != nil || !found {
		// Planning already returned a durable identity. Do not turn a later read
		// failure into the false claim that no action exists.
		return aicontracts.ActionDisposition{ActionID: plan.ActionID}, fmt.Errorf("planned action %q could not be read", plan.ActionID)
	}
	if record.State == unified.ActionStateCompleted || record.State == unified.ActionStateFailed || record.State == unified.ActionStateRejected {
		return dispositionFromRecord(record), nil
	}

	if progressPolicy && planningAutoAuthorized {
		record, err = b.lifecycle().ExecuteUnderPolicy(ctx, b.orgID, plan.ActionID, patrolActionPolicyActor, func(ctx context.Context, current unified.ActionAuditRecord, now time.Time) (unified.ActionPolicyAuthorizationLease, string, error) {
			return b.policyAuthorizationLease(ctx, proposal, current, now)
		})
		if err != nil {
			if record.State == unified.ActionStateFailed {
				return dispositionFromRecord(record), nil
			}
			return dispositionFromRecord(record), err
		}
	}

	return dispositionFromRecord(record), nil
}

func (b *patrolActionBroker) planPolicyFactors(ctx context.Context, proposal aicontracts.ActionProposal, now time.Time) ([]unified.ActionPolicyAuthorityFactor, bool) {
	evaluation := evaluatePatrolActionPolicy(b.loadPatrolActionPolicyInputs(ctx, proposal), b.orgID, proposal, now)
	return evaluation.factors, evaluation.autoAuthorized
}

func (b *patrolActionBroker) loadPatrolActionPolicyInputs(ctx context.Context, proposal aicontracts.ActionProposal) patrolActionPolicyInputs {
	inputs := patrolActionPolicyInputs{}
	if b.policy != nil {
		inputs.snapshot, inputs.tenantErr = b.policy(ctx, b.orgID)
		inputs.tenantLoaded = inputs.tenantErr == nil
	}
	capabilities, err := b.lifecycle().DeclaredCapabilities(ctx, b.orgID, proposal.ResourceID)
	if err != nil {
		inputs.capabilityErr = err
	} else {
		for i := range capabilities {
			if strings.TrimSpace(capabilities[i].Name) == proposal.CapabilityName {
				capability := capabilities[i]
				inputs.capability = &capability
				break
			}
		}
	}
	inputs.resourceState, inputs.resourceFound, inputs.resourceErr = b.lifecycle().ResourceOperatorState(b.orgID, proposal.ResourceID)
	inputs.resourceState = unified.NormalizeResourceOperatorState(inputs.resourceState)
	inputs.needsPerson = b.criticalFindingNeedsPerson(ctx, inputs.snapshot, proposal) || b.runsPulse(proposal.ResourceID)
	return inputs
}

// runsPulse reports the container this Pulse server runs in. Restarting or
// updating it by itself would stop Pulse before it could check the result.
func (b *patrolActionBroker) runsPulse(resourceID string) bool {
	own := patrolOwnContainerID()
	if own == "" || b.readState == nil {
		return false
	}
	readState, err := b.readState(b.orgID)
	if err != nil || readState == nil {
		return true
	}
	resource := unified.ResolveResourceContext(readState, resourceID).Resource
	return resource != nil && resource.Docker != nil && strings.EqualFold(strings.TrimSpace(resource.Docker.ContainerID), own)
}

var patrolOwnContainerID = system.OwnContainerID

// criticalFindingNeedsPerson holds the promise of Safe auto-fix: it fixes
// warnings by itself and asks about critical findings. A finding Pulse cannot
// find counts as critical.
func (b *patrolActionBroker) criticalFindingNeedsPerson(ctx context.Context, snapshot PatrolActionPolicySnapshot, proposal aicontracts.ActionProposal) bool {
	if b.findingSeverity == nil || strings.TrimSpace(snapshot.EffectiveAutonomyLevel) != config.PatrolAutonomyAssisted {
		return false
	}
	severity := strings.TrimSpace(b.findingSeverity(ctx, b.orgID, proposal.FindingID))
	return severity == "" || strings.EqualFold(severity, string(ai.FindingSeverityCritical))
}

func evaluatePatrolActionPolicy(inputs patrolActionPolicyInputs, orgID string, proposal aicontracts.ActionProposal, now time.Time) patrolActionPolicyEvaluation {
	scope := unified.ActionPolicyDecisionScope{OrgID: orgID, ResourceID: proposal.ResourceID, CapabilityName: proposal.CapabilityName}
	tenant := unified.ActionPolicyAuthorityFactor{
		Kind: unified.ActionPolicyAuthorityTenant, SourceID: "patrol-tenant-policy", Scope: scope,
		Status: unified.ActionPolicyAuthorityUnavailable, ReasonCodes: []unified.ActionPolicyReasonCode{unified.PolicyReasonTenantUnavailable},
	}
	if inputs.tenantLoaded {
		tenant.Status = unified.ActionPolicyAuthorityConsulted
		tenant.Revision = policySnapshotVersion(inputs.snapshot)
		tenant.ReasonCodes = tenantPolicyReasonCodes(inputs.snapshot)
	}
	resource := unified.ActionPolicyAuthorityFactor{
		Kind: unified.ActionPolicyAuthorityResource, SourceID: "resource-operator-policy:" + proposal.ResourceID, Scope: scope,
		Status: unified.ActionPolicyAuthorityUnavailable, ReasonCodes: []unified.ActionPolicyReasonCode{unified.PolicyReasonResourceUnavailable},
	}
	if inputs.resourceErr == nil {
		if !inputs.resourceFound {
			resource.Status = unified.ActionPolicyAuthorityNotFound
			resource.ReasonCodes = []unified.ActionPolicyReasonCode{unified.PolicyReasonResourceMissing}
		} else {
			resource.Status = unified.ActionPolicyAuthorityConsulted
			resource.Revision = resourcePolicyVersion(inputs.resourceState)
			resource.ReasonCodes = resourcePolicyReasonCodes(inputs.resourceState, proposal.CapabilityName, now)
		}
	}
	evaluation := patrolActionPolicyEvaluation{factors: []unified.ActionPolicyAuthorityFactor{tenant, resource}}
	if inputs.tenantErr != nil {
		evaluation.err = inputs.tenantErr
		return evaluation
	}
	if inputs.capabilityErr != nil {
		evaluation.err = inputs.capabilityErr
		return evaluation
	}
	if inputs.resourceErr != nil {
		evaluation.err = inputs.resourceErr
		return evaluation
	}
	if !inputs.tenantLoaded || inputs.capability == nil || inputs.snapshot.EmergencyStop || inputs.needsPerson {
		return evaluation
	}
	capability := *inputs.capability
	class := unified.NormalizeActionAutoAuthorizationClass(capability.AutoAuthorization)
	eligible := class != unified.AutoAuthorizeNever && capability.MinimumApprovalLevel != unified.ApprovalDryRun && capability.MinimumApprovalLevel != unified.ApprovalMultiFactor
	switch strings.TrimSpace(inputs.snapshot.EffectiveAutonomyLevel) {
	case "assisted":
		eligible = eligible && class == unified.AutoAuthorizeLowRisk
	case "full":
		eligible = eligible && inputs.snapshot.FullModeUnlocked
	default:
		eligible = false
	}
	evaluation.autoAuthorized = eligible && inputs.resourceState.AllowsAutoRemediationAt(proposal.CapabilityName, now)
	if evaluation.autoAuthorized {
		evaluation.reason = fmt.Sprintf("Patrol %s policy authorized %s capability %s for resource %s", inputs.snapshot.EffectiveAutonomyLevel, class, proposal.CapabilityName, proposal.ResourceID)
	}
	return evaluation
}

func tenantPolicyReasonCodes(snapshot PatrolActionPolicySnapshot) []unified.ActionPolicyReasonCode {
	reasons := make([]unified.ActionPolicyReasonCode, 0, 3)
	if snapshot.EmergencyStop {
		reasons = append(reasons, unified.PolicyReasonTenantEmergencyStop)
	}
	switch strings.TrimSpace(snapshot.EffectiveAutonomyLevel) {
	case "monitor":
		reasons = append(reasons, unified.PolicyReasonTenantModeMonitor)
	case "assisted":
		reasons = append(reasons, unified.PolicyReasonTenantModeAssisted)
	case "full":
		reasons = append(reasons, unified.PolicyReasonTenantModeFull)
	default:
		reasons = append(reasons, unified.PolicyReasonTenantModeUnknown)
	}
	if snapshot.FullModeUnlocked {
		reasons = append(reasons, unified.PolicyReasonTenantFullUnlocked)
	} else {
		reasons = append(reasons, unified.PolicyReasonTenantFullLocked)
	}
	return reasons
}

func resourcePolicyReasonCodes(state unified.ResourceOperatorState, capabilityName string, now time.Time) []unified.ActionPolicyReasonCode {
	reasons := make([]unified.ActionPolicyReasonCode, 0, 3)
	if state.BlocksRemediation() {
		reasons = append(reasons, unified.PolicyReasonResourceNeverAuto)
	}
	policy := unified.NormalizeAutoRemediationPolicy(state.AutoRemediationPolicy)
	allowed := !policy.Enabled && len(policy.CapabilityNames) == 0 && policy.Window == nil
	for _, name := range policy.CapabilityNames {
		if name == strings.TrimSpace(capabilityName) {
			allowed = policy.Enabled
			break
		}
	}
	if allowed {
		reasons = append(reasons, unified.PolicyReasonResourceCapabilityAllow)
	} else {
		reasons = append(reasons, unified.PolicyReasonResourceCapabilityDeny)
	}
	if policy.Window != nil && allowed {
		windowState := state
		windowState.NeverAutoRemediate = false
		if allowed && windowState.AllowsAutoRemediationAt(capabilityName, now) {
			reasons = append(reasons, unified.PolicyReasonResourceWindowOpen)
		} else {
			reasons = append(reasons, unified.PolicyReasonResourceWindowClosed)
		}
	}
	return reasons
}

func resourcePolicyVersion(state unified.ResourceOperatorState) string {
	payload, _ := json.Marshal(unified.NormalizeResourceOperatorState(state))
	sum := sha256.Sum256(payload)
	return fmt.Sprintf("resource-policy:sha256:%x", sum[:12])
}

func (b *patrolActionBroker) policyAuthorizationLease(ctx context.Context, proposal aicontracts.ActionProposal, record unified.ActionAuditRecord, now time.Time) (unified.ActionPolicyAuthorizationLease, string, error) {
	inputs := b.loadPatrolActionPolicyInputs(ctx, proposal)
	evaluation := evaluatePatrolActionPolicy(inputs, b.orgID, proposal, now)
	if evaluation.err != nil {
		return unified.ActionPolicyAuthorizationLease{}, "", evaluation.err
	}
	if !evaluation.autoAuthorized {
		return unified.ActionPolicyAuthorizationLease{}, "", unified.ErrActionPolicyAuthorizationRevoked
	}
	if inputs.capability == nil {
		return unified.ActionPolicyAuthorizationLease{}, "", unified.ErrActionPolicyAuthorizationRevoked
	}
	capability := *inputs.capability
	state := inputs.resourceState
	tenantVersion := policySnapshotVersion(inputs.snapshot)
	expiresAt := record.Plan.ExpiresAt
	if expiresAt.IsZero() || expiresAt.After(now.Add(time.Minute)) {
		expiresAt = now.Add(time.Minute)
	}
	lease := unified.ActionPolicyAuthorizationLease{
		Version: 1, OrgID: b.orgID, ActionID: record.ID, ResourceID: proposal.ResourceID, CapabilityName: proposal.CapabilityName,
		PlanHash: record.Plan.PlanHash, CapabilityPolicyVersion: record.Plan.PolicyVersion,
		AutoAuthorization: unified.NormalizeActionAutoAuthorizationClass(capability.AutoAuthorization), ApprovalPolicy: capability.MinimumApprovalLevel,
		TenantPolicyVersion: tenantVersion, EffectiveAutonomyLevel: strings.TrimSpace(inputs.snapshot.EffectiveAutonomyLevel), LicenseAllowsAutoFix: true,
		FullModeUnlocked: inputs.snapshot.FullModeUnlocked, EmergencyStop: inputs.snapshot.EmergencyStop,
		ResourcePolicyVersion: resourcePolicyVersion(state), CapabilityNames: append([]string(nil), state.AutoRemediationPolicy.CapabilityNames...),
		Window: state.AutoRemediationPolicy.Window, NeverAutoRemediate: state.NeverAutoRemediate, IssuedAt: now.UTC(), ExpiresAt: expiresAt.UTC(),
	}
	lease.Digest = unified.ActionPolicyAuthorizationDigest(lease)
	return lease, evaluation.reason, nil
}

func policySnapshotVersion(snapshot PatrolActionPolicySnapshot) string {
	payload, _ := json.Marshal(snapshot)
	sum := sha256.Sum256(payload)
	return fmt.Sprintf("tenant-policy:sha256:%x", sum[:12])
}

func dispositionFromRecord(record unified.ActionAuditRecord) aicontracts.ActionDisposition {
	canonical := unified.CanonicalActionResultV2(record)
	resultJSON, _ := json.Marshal(canonical)
	_, legacyVerification, _ := unified.ApplyActionResultV2(nil, canonical)
	return aicontracts.ActionDisposition{
		ActionID:           record.ID,
		State:              string(record.State),
		ActionResultV2:     resultJSON,
		VerificationStatus: string(legacyVerification.Status),
		Plan:               *approvalPlanRequestToInfo(&record.Plan),
	}
}

func (b *patrolActionBroker) currentTime() time.Time {
	if b.now != nil {
		return b.now().UTC()
	}
	return time.Now().UTC()
}

// investigationPlannerFor exposes only plan persistence to the model tool.
// The concrete core broker remains tenant-bound and owns all policy inputs.
func investigationPlannerFor(broker aicontracts.OrchestratorActionBroker) tools.ProposalPlanner {
	b, ok := broker.(*patrolActionBroker)
	if !ok {
		return nil
	}
	return func(ctx context.Context, captured tools.CapturedProposal) (unified.ActionAuditRecord, error) {
		disposition, err := b.Plan(ctx, aicontracts.ActionProposal{ProposalID: captured.Identity.ProposalID, FindingID: captured.Identity.FindingID, InvestigationID: captured.Identity.InvestigationID, ResourceID: captured.ResourceID, CapabilityName: captured.CapabilityName, Params: captured.Params, Reason: captured.Reason, EvidenceIDs: captured.Identity.EvidenceIDs})
		if disposition.ActionID == "" {
			return unified.ActionAuditRecord{}, err
		}
		record, found, readErr := b.lifecycle().Get(b.orgID, disposition.ActionID)
		if readErr != nil || !found {
			// Preserve the known identity even if the follow-up read fails.
			return unified.ActionAuditRecord{ID: disposition.ActionID}, fmt.Errorf("action %s persisted but its audit is unavailable", disposition.ActionID)
		}
		return record, err
	}
}
