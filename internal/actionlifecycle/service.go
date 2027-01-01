// Package actionlifecycle is the transport-independent action lifecycle
// service: planning, approval decisions, and execution for typed resource
// actions. The REST handlers in internal/api and any in-process broker
// (e.g. Patrol investigation proposals) must route through this one
// service so every caller gets identical resource lookup, availability
// checks, plan hashing, audit persistence, remediation locks, plan-drift
// detection, execution, and terminal verification. No caller may dispatch
// a resource mutation around it.
package actionlifecycle

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/actionplanner"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationaltrust"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/aicontracts"
	"github.com/rs/zerolog/log"
)

// Executor runs a previously planned and approved action through the
// canonical execution contract.
type Executor interface {
	ExecuteAction(ctx context.Context, record unified.ActionAuditRecord) (*unified.ExecutionResult, error)
}

// DispatchReconciler queries a transport by durable attempt identity. It must
// never send or re-send the mutation. found is true only for an authenticated,
// correlated transport response.
type DispatchReconciler interface {
	ReconcileActionDispatch(ctx context.Context, record unified.ActionAuditRecord, attempt unified.ActionDispatchAttempt) (result *unified.ExecutionResult, receipt unified.ActionDispatchReceipt, found bool, err error)
}

type DispatchBinder interface {
	BindActionDispatch(ctx context.Context, record unified.ActionAuditRecord, attempt unified.ActionDispatchAttempt) (unified.ActionDispatchAttempt, error)
}

// AvailabilityChecker lets an executor contribute read-only live readiness
// checks before Pulse persists a plan and again immediately before dispatch
// admission. It must not mutate the target or its agent connection.
type AvailabilityChecker interface {
	CheckActionAvailable(ctx context.Context, req unified.ActionRequest, resource unified.Resource) unified.ResourceActionReadiness
}

// FeasibilityChecker is the trust-critical, operation-specific counterpart to
// AvailabilityChecker. Availability is cheap enough for resource projection;
// feasibility may perform bounded remote reads and is called only while
// planning, approving, or dispatching a concrete action. Before dispatch it
// runs only for callers the LiveCheckAuthorizer admits; dispatch always runs
// it.
type FeasibilityChecker interface {
	CheckActionFeasible(ctx context.Context, actionID string, req unified.ActionRequest, resource unified.Resource) unified.ResourceActionReadiness
}

// LiveCheckAuthorizer decides whether actor may have Pulse ask the agent to
// check an action before dispatch. A FeasibilityChecker runs on the agent, so
// the lifecycle treats it as agent work: it needs the execute capability, not
// only the plan or approve capability of the stage that asks. Without it the
// stage still applies every Pulse-side gate (including AvailabilityChecker),
// and dispatch always runs the agent check under the executor's authority.
type LiveCheckAuthorizer interface {
	AuthorizeLiveCheck(ctx context.Context, orgID string, actor unified.ActionActor) error
}

type LiveCheckAuthorizerFunc func(context.Context, string, unified.ActionActor) error

func (f LiveCheckAuthorizerFunc) AuthorizeLiveCheck(ctx context.Context, orgID string, actor unified.ActionActor) error {
	return f(ctx, orgID, actor)
}

type liveCheckAuthorityContextKey struct{}

// WithLiveCheckAuthority binds, for an in-process broker that plans on a
// person's behalf under its own service identity, whether that person may
// have the agent check the action. A bound false withholds agent checks
// whatever the actor; an absent binding leaves the decision to the
// LiveCheckAuthorizer.
func WithLiveCheckAuthority(ctx context.Context, allowed bool) context.Context {
	return context.WithValue(ctx, liveCheckAuthorityContextKey{}, allowed)
}

// liveCheckAllowed reports whether a stage before dispatch may run the
// executor's agent check for actor. It fails closed.
func (s *Service) liveCheckAllowed(ctx context.Context, orgID string, actor unified.ActionActor) bool {
	if allowed, bound := ctx.Value(liveCheckAuthorityContextKey{}).(bool); bound && !allowed {
		return false
	}
	if s.LiveCheckAuthorizer == nil {
		return false
	}
	return s.LiveCheckAuthorizer.AuthorizeLiveCheck(ctx, strings.TrimSpace(orgID), unified.NormalizeActionActor(actor)) == nil
}

// RefreshPlanner reconstructs broker-owned planning inputs for a replacement
// plan. Public/operator actions use the lifecycle default; first-party
// brokers use this hook to re-evaluate current policy factors without letting
// the HTTP caller forge origin or authority metadata.
type RefreshPlanner func(ctx context.Context, orgID string, previous unified.ActionAuditRecord, actor unified.ActionActor, requestID string) (unified.ActionRequest, PlanOptions, error)

// Store is the narrow persistence surface the lifecycle needs. It is a
// structural subset of unified.ResourceStore so the canonical store
// satisfies it without adaptation.
type Store interface {
	CreateActionAudit(record unified.ActionAuditRecord, initialEvents []unified.ActionLifecycleEvent) (unified.ActionAuditRecord, bool, error)
	GetActionAudit(actionID string) (unified.ActionAuditRecord, bool, error)
	GetActionAuditByRequest(req unified.ActionRequest, origin *unified.ActionOrigin) (unified.ActionAuditRecord, bool, error)
	RecordActionDecision(record unified.ActionAuditRecord, event unified.ActionLifecycleEvent) error
	RecordActionExpiry(record unified.ActionAuditRecord, event unified.ActionLifecycleEvent) error
	RecordActionExecutionStart(record unified.ActionAuditRecord, event unified.ActionLifecycleEvent) error
	RecordActionPolicyExecutionStart(record unified.ActionAuditRecord, approvalEvent, executionEvent unified.ActionLifecycleEvent) error
	RecordActionExecutionAdmission(record unified.ActionAuditRecord, event unified.ActionLifecycleEvent, attempt unified.ActionDispatchAttempt) error
	RecordActionPolicyExecutionAdmission(record unified.ActionAuditRecord, approvalEvent, executionEvent unified.ActionLifecycleEvent, attempt unified.ActionDispatchAttempt) error
	RecordActionExecutionResult(record unified.ActionAuditRecord, event unified.ActionLifecycleEvent) error
	RecordActionExecutionRefusal(record unified.ActionAuditRecord, event unified.ActionLifecycleEvent) error
	RecordActionLifecycleEvent(event unified.ActionLifecycleEvent) error
	GetActionLifecycleEvents(actionID string, since time.Time, limit int) ([]unified.ActionLifecycleEvent, error)
	GetActionDispatchAttempt(actionID string) (unified.ActionDispatchAttempt, bool, error)
	GetActionDispatchReceipt(attemptID string) (unified.ActionDispatchReceipt, bool, error)
	ClaimActionDispatch(actionID, owner string, now time.Time, lease time.Duration) (unified.ActionDispatchAttempt, bool, error)
	MarkActionDispatchStarted(attemptID, owner string, now time.Time) (unified.ActionDispatchAttempt, error)
	RecordActionDispatchReceipt(receipt unified.ActionDispatchReceipt) (unified.ActionDispatchAttempt, error)
	RecordActionDispatchCompletion(receipt unified.ActionDispatchReceipt, record unified.ActionAuditRecord, event unified.ActionLifecycleEvent) error
	RecoverActionDispatch(actionID string, now time.Time) (unified.ActionDispatchAttempt, bool, error)
	ExpireActionAudits(now time.Time, limit int) ([]unified.ActionAuditRecord, error)
	GetActionAuditsByStates(states []unified.ActionState, limit int) ([]unified.ActionAuditRecord, error)
	GetPendingActionAudits(limit int) ([]unified.ActionAuditRecord, error)
	GetResourceOperatorState(canonicalID string) (unified.ResourceOperatorState, bool, error)
}

// Service wires the lifecycle over per-org registry and store lookups. All
// dependencies are resolved per call so late-bound wiring (executors and
// publishers set after construction) stays current.
type Service struct {
	Registry            func(orgID string) (*unified.ResourceRegistry, error)
	Store               func(orgID string) (Store, error)
	Executor            Executor
	EmergencyStop       func(orgID string) (bool, error)
	DecisionAuthorizer  DecisionAuthorizer
	ExecutionAuthorizer ExecutionAuthorizer
	// LiveCheckAuthorizer decides whether a caller who plans, refreshes,
	// reviews or approves an action may have the agent check it
	// (FeasibilityChecker). Nil means no agent checks before dispatch.
	LiveCheckAuthorizer LiveCheckAuthorizer
	StepUpVerifier      StepUpVerifier
	RefreshPlanner      RefreshPlanner
	// OnActionCompleted receives the org ID and every terminal
	// (completed/failed) audit record, including refused-before-dispatch
	// failures, so SSE bridges and reconcilers observe the full lifecycle
	// regardless of transport. The org ID scopes the resulting agent event
	// to the organization whose store holds the action.
	OnActionCompleted func(orgID string, record unified.ActionAuditRecord)
	// OnActionTransition receives the org ID and audit record after every
	// successfully persisted state transition: plan creation, approval
	// decisions, and terminal execution outcomes (including refusals).
	// Persistence always happens before publication, so a subscriber that
	// reconciles origin surfaces (e.g. Patrol finding outcomes) never
	// observes a state the store could still lose. The org ID keys the
	// subscriber's per-tenant stores; without it a multi-tenant
	// reconciler could apply a transition to the wrong tenant. Terminal
	// records additionally flow through OnActionCompleted after this hook.
	OnActionTransition func(orgID string, record unified.ActionAuditRecord)
	Now                func() time.Time
	PolicyAdmission    *PolicyAdmissionCoordinator
	policyAdmissionMu  sync.Mutex
}

type ActionDetail struct {
	Audit   unified.ActionAuditRecord      `json:"audit"`
	Events  []unified.ActionLifecycleEvent `json:"events"`
	Attempt *unified.ActionDispatchAttempt `json:"attempt,omitempty"`
	Receipt *unified.ActionDispatchReceipt `json:"receipt,omitempty"`
}

// ActionReadiness is the current, server-computed admission posture for an
// action. It is deliberately separate from the immutable plan preflight: the
// plan records what was true when it was created, while readiness reports
// whether the same action can safely cross approval and dispatch now.
type ActionReadiness struct {
	Ready       bool      `json:"ready"`
	Code        string    `json:"code"`
	Message     string    `json:"message"`
	Remediation string    `json:"remediation,omitempty"`
	Refreshable bool      `json:"refreshable"`
	CheckedAt   time.Time `json:"checkedAt"`
}

type ActionListView string

const (
	ActionListPending ActionListView = "pending"
	ActionListSettled ActionListView = "settled"
)

type PolicyAdmissionCoordinator struct{ mu sync.RWMutex }

var dispatchWorkerSequence atomic.Uint64

func (s *Service) admissionCoordinator() *PolicyAdmissionCoordinator {
	s.policyAdmissionMu.Lock()
	defer s.policyAdmissionMu.Unlock()
	if s.PolicyAdmission == nil {
		s.PolicyAdmission = &PolicyAdmissionCoordinator{}
	}
	return s.PolicyAdmission
}

// PolicyAuthorizer resolves complete, current automatic authority while the
// lifecycle holds the admission read lock.
type PolicyAuthorizer func(ctx context.Context, record unified.ActionAuditRecord, now time.Time) (unified.ActionPolicyAuthorizationLease, string, error)

// WithPolicyMutation serializes a policy write against dispatch admission,
// automatic and human alike. Both hold the read side while they revalidate and
// commit the executing transition, and fire the admission transition hook (and
// the completion hook for an admission refusal) before releasing it. A write
// must therefore never be requested from inside those hooks, and a hook must
// not re-enter Execute or ExecuteUnderPolicy: a second read lock behind a
// pending writer would deadlock. Writers must persist their change before
// returning.
func (s *Service) WithPolicyMutation(write func() error) error {
	if s == nil || write == nil {
		return errors.New("policy mutation unavailable")
	}
	coordinator := s.admissionCoordinator()
	coordinator.mu.Lock()
	defer coordinator.mu.Unlock()
	return write()
}

// PlanOptions carries broker-owned planning metadata that must never be
// accepted from a public transport request body.
type PlanOptions struct {
	// RequireOperatorSensitiveParams prevents model-originated secrets from
	// entering a new action. Existing request replay is resolved first.
	RequireOperatorSensitiveParams bool
	// Actor is trusted server context. Public transports derive it from the
	// authenticated request and internal brokers stamp their fixed identity.
	Actor unified.ActionActor
	// ApprovalRequirement is an optional trusted, policy-resolved
	// strengthening of the capability floor. Public transports cannot set it.
	ApprovalRequirement *unified.ApprovalRequirement
	// Origin identifies the internal proposing surface and its
	// correlation IDs. Nil for operator/API-initiated plans.
	Origin *unified.ActionOrigin
	// PolicyFactors are trusted, bounded plan-time authorities consulted by
	// an internal broker in addition to the capability registry.
	PolicyFactors []unified.ActionPolicyAuthorityFactor
	// TTL overrides the planner's default plan expiration window when positive.
	TTL time.Duration
}

type DecisionAuthorizer interface {
	AuthorizeDecision(ctx context.Context, orgID string, record unified.ActionAuditRecord, decision unified.ActionDecision) error
}

type DecisionAuthorizerFunc func(context.Context, string, unified.ActionAuditRecord, unified.ActionDecision) error

func (f DecisionAuthorizerFunc) AuthorizeDecision(ctx context.Context, orgID string, record unified.ActionAuditRecord, decision unified.ActionDecision) error {
	return f(ctx, orgID, record, decision)
}

type ExecutionAuthorizer interface {
	AuthorizeExecution(ctx context.Context, orgID string, record unified.ActionAuditRecord, actor unified.ActionActor) error
}

type ExecutionAuthorizerFunc func(context.Context, string, unified.ActionAuditRecord, unified.ActionActor) error

func (f ExecutionAuthorizerFunc) AuthorizeExecution(ctx context.Context, orgID string, record unified.ActionAuditRecord, actor unified.ActionActor) error {
	return f(ctx, orgID, record, actor)
}

// StepUpVerifier verifies and atomically consumes a cryptographic challenge.
// No default verifier exists: MFA approvals fail closed until a durable
// server-owned verifier is installed.
type StepUpVerifier interface {
	VerifyAndConsume(ctx context.Context, record unified.ActionAuditRecord, decision unified.ActionDecision) error
}

type StepUpVerifierFunc func(context.Context, unified.ActionAuditRecord, unified.ActionDecision) error

func (f StepUpVerifierFunc) VerifyAndConsume(ctx context.Context, record unified.ActionAuditRecord, decision unified.ActionDecision) error {
	return f(ctx, record, decision)
}

// Sentinel errors for dependency failures. Callers map these to their
// transport's unavailability semantics.
var (
	ErrRegistryUnavailable               = errors.New("resource registry unavailable")
	ErrStoreUnavailable                  = errors.New("action audit store unavailable")
	ErrExecutorUnavailable               = errors.New("no action executor is configured")
	ErrDecisionAuthorizationUnavailable  = errors.New("action decision authorization unavailable")
	ErrExecutionAuthorizationUnavailable = errors.New("action execution authorization unavailable")
	ErrActionAuthorizationDenied         = errors.New("action authorization denied")
	ErrApprovalEvidenceInvalid           = errors.New("approval evidence is not bound to this actor, organization, action, plan, and outcome")
	ErrApprovalStepUpUnavailable         = errors.New("cryptographic step-up approval is unavailable")
	ErrApprovalActorNotHuman             = errors.New("detached or service actors cannot satisfy human approval")
	ErrApprovalSeparationRequired        = errors.New("requester cannot approve this action")
	ErrDecisionReplayConflict            = errors.New("action decision replay conflicts with the persisted decision")
	ErrActionRefreshNotAllowed           = errors.New("action plan is current or no longer refreshable")
)

// ResourceNotFoundError reports that the requested resource is not present
// in the org's registry.
type ResourceNotFoundError struct{ ResourceID string }

func (e *ResourceNotFoundError) Error() string {
	return fmt.Sprintf("resource %q not found", e.ResourceID)
}

// ActionNotFoundError reports that no audit record exists for the action ID.
type ActionNotFoundError struct{ ActionID string }

func (e *ActionNotFoundError) Error() string {
	return fmt.Sprintf("action %q not found", e.ActionID)
}

// lifecycleCapabilitySynonym maps interchangeable lifecycle verbs. Proxmox
// guests advertise "reboot" while container platforms advertise "restart";
// proposers (and Assistant models) use the words interchangeably.
func lifecycleCapabilitySynonym(name string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "restart":
		return "reboot", true
	case "reboot":
		return "restart", true
	}
	return "", false
}

// resolveAdvertisedCapabilityName follows the resource's own vocabulary when
// the requested capability is not advertised but a lifecycle synonym of it
// is. The rewritten name flows into the plan, the audit record, and the
// executor, so every later stage sees the advertised verb.
func resolveAdvertisedCapabilityName(capabilities []unified.ResourceCapability, requested string) string {
	if _, found := actionplanner.FindCapability(capabilities, requested); found {
		return requested
	}
	synonym, hasSynonym := lifecycleCapabilitySynonym(requested)
	if !hasSynonym {
		return requested
	}
	if _, found := actionplanner.FindCapability(capabilities, synonym); found {
		return synonym
	}
	return requested
}

// CapabilityNotFoundError reports that the resource does not advertise the
// requested capability. It unwraps to actionplanner.ErrCapabilityNotFound.
type CapabilityNotFoundError struct {
	ResourceID     string
	CapabilityName string
}

func (e *CapabilityNotFoundError) Error() string {
	return fmt.Sprintf("capability %q not found on resource %q", e.CapabilityName, e.ResourceID)
}

func (e *CapabilityNotFoundError) Unwrap() error { return actionplanner.ErrCapabilityNotFound }

// AvailabilityRefusedError reports that an executor-owned live readiness
// check explicitly refused the action. During planning no audit is persisted;
// during execution the refusal is a permanent terminal no-effect result.
type AvailabilityRefusedError struct {
	ResourceID     string
	CapabilityName string
	Readiness      unified.ResourceActionReadiness
}

func (e *AvailabilityRefusedError) Error() string {
	reason := strings.TrimSpace(e.Readiness.Reason)
	if reason == "" {
		reason = "action execution is unavailable"
	}
	return fmt.Sprintf("%s: %s", unified.ErrActionExecutionUnavailable, reason)
}

func (e *AvailabilityRefusedError) Unwrap() error { return unified.ErrActionExecutionUnavailable }

// AvailabilityCheckError wraps an infrastructure failure while obtaining the
// live resource or executor readiness. Explicit unavailability is represented
// by AvailabilityRefusedError and must not be wrapped as transient.
type AvailabilityCheckError struct{ Err error }

func (e *AvailabilityCheckError) Error() string {
	return fmt.Sprintf("action execution availability check: %v", e.Err)
}
func (e *AvailabilityCheckError) Unwrap() error { return e.Err }

// PersistError wraps a storage write failure at a named lifecycle stage.
type PersistError struct {
	Op  string
	Err error
}

func (e *PersistError) Error() string { return fmt.Sprintf("persist %s: %v", e.Op, e.Err) }
func (e *PersistError) Unwrap() error { return e.Err }

// QueryError wraps a storage read failure.
type QueryError struct {
	Op  string
	Err error
}

func (e *QueryError) Error() string { return fmt.Sprintf("query %s: %v", e.Op, e.Err) }
func (e *QueryError) Unwrap() error { return e.Err }

// FreshnessCheckError wraps an infrastructure failure while revalidating
// plan freshness. Plan drift itself is reported as unified.ErrActionPlanDrift.
type FreshnessCheckError struct{ Err error }

func (e *FreshnessCheckError) Error() string { return fmt.Sprintf("plan freshness check: %v", e.Err) }
func (e *FreshnessCheckError) Unwrap() error { return e.Err }

// PolicyCheckError wraps an infrastructure failure while evaluating
// execution policy. A remediation lock itself is reported as
// unified.ErrResourceRemediationLocked.
type PolicyCheckError struct{ Err error }

func (e *PolicyCheckError) Error() string { return fmt.Sprintf("execution policy check: %v", e.Err) }
func (e *PolicyCheckError) Unwrap() error { return e.Err }

func (s *Service) now() time.Time {
	if s != nil && s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) registry(orgID string) (*unified.ResourceRegistry, error) {
	if s == nil || s.Registry == nil {
		return nil, ErrRegistryUnavailable
	}
	registry, err := s.Registry(orgID)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRegistryUnavailable, err)
	}
	if registry == nil {
		return nil, ErrRegistryUnavailable
	}
	return registry, nil
}

func (s *Service) store(orgID string) (Store, error) {
	if s == nil || s.Store == nil {
		return nil, ErrStoreUnavailable
	}
	store, err := s.Store(orgID)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrStoreUnavailable, err)
	}
	if store == nil {
		return nil, ErrStoreUnavailable
	}
	return store, nil
}

// NormalizeRequest trims and canonicalizes an action request before audit
// persistence so persisted requests hash and replan deterministically.
func NormalizeRequest(req unified.ActionRequest) unified.ActionRequest {
	req.RequestID = strings.TrimSpace(req.RequestID)
	req.ResourceID = unified.CanonicalResourceID(req.ResourceID)
	req.CapabilityName = strings.TrimSpace(req.CapabilityName)
	req.Reason = strings.TrimSpace(req.Reason)
	req.RequestedBy = strings.TrimSpace(req.RequestedBy)
	if req.Params == nil {
		req.Params = map[string]any{}
	}
	return req
}

// Plan validates the request against the org's live resource registry,
// produces a typed plan through the canonical planner, runs the executor's
// availability check, and persists the plan-stage audit trail. Approval
// requirements come from the capability's declared policy, never from the
// caller.
func (s *Service) Plan(ctx context.Context, orgID string, req unified.ActionRequest, actor unified.ActionActor) (unified.ActionPlan, error) {
	return s.PlanWithOptions(ctx, orgID, req, PlanOptions{Actor: actor})
}

// PlanWithOptions is Plan plus broker-owned metadata. In-process proposing
// surfaces use it to stamp the action's origin; the HTTP adapter always
// calls plain Plan so a public request can never claim a first-party origin.
func (s *Service) PlanWithOptions(ctx context.Context, orgID string, req unified.ActionRequest, opts PlanOptions) (unified.ActionPlan, error) {
	orgID = strings.TrimSpace(orgID)
	opts.Actor = unified.NormalizeActionActor(opts.Actor)
	if err := unified.ValidateActionActor(opts.Actor); err != nil {
		return unified.ActionPlan{}, &actionplanner.ValidationError{Field: "actor", Message: err.Error()}
	}
	if opts.Actor.OrgID != orgID {
		return unified.ActionPlan{}, &actionplanner.ValidationError{Field: "actor.orgId", Message: "actor organization does not match request organization"}
	}
	req.Actor = opts.Actor
	req.RequestedBy = opts.Actor.SubjectID
	req.ResourceID = unified.CanonicalResourceID(req.ResourceID)
	if req.ResourceID == "" {
		return unified.ActionPlan{}, &actionplanner.ValidationError{Field: "resourceId", Message: "resource id is required"}
	}

	req = NormalizeRequest(req)
	store, err := s.store(orgID)
	if err != nil {
		return unified.ActionPlan{}, err
	}
	current, found, replayErr := store.GetActionAuditByRequest(req, opts.Origin)
	if replayErr == nil && found {
		return current.Plan, nil
	}
	if replayErr != nil && !errors.Is(replayErr, unified.ErrActionIdentityConflict) {
		return unified.ActionPlan{}, &PersistError{Op: "action request identity", Err: replayErr}
	}

	if replayErr != nil {
		// Only a possible lifecycle alias needs live catalog resolution. Other
		// conflicts remain conflicts even when the registry is unavailable.
		synonym, isSynonym := lifecycleCapabilitySynonym(req.CapabilityName)
		canonicalCandidate := req
		canonicalCandidate.CapabilityName = current.Request.CapabilityName
		if !found || !isSynonym || synonym != current.Request.CapabilityName || !unified.ActionRequestReplayMatches(current, canonicalCandidate, opts.Origin) {
			return unified.ActionPlan{}, &PersistError{Op: "action request identity", Err: replayErr}
		}
	}

	registry, err := s.registry(orgID)
	if err != nil {
		return unified.ActionPlan{}, err
	}
	resource, ok := registry.Get(req.ResourceID)
	if !ok || resource == nil {
		return unified.ActionPlan{}, &ResourceNotFoundError{ResourceID: req.ResourceID}
	}
	req.CapabilityName = resolveAdvertisedCapabilityName(resource.Capabilities, req.CapabilityName)
	// An input alias may resolve to the stored canonical capability. Only the
	// resource's actual catalog can establish that equivalence.
	if replayErr != nil {
		current, found, replayErr = store.GetActionAuditByRequest(req, opts.Origin)
		if replayErr != nil {
			return unified.ActionPlan{}, &PersistError{Op: "action request identity", Err: replayErr}
		}
		if found {
			return current.Plan, nil
		}
	}

	if opts.RequireOperatorSensitiveParams {
		if capability, found := actionplanner.FindCapability(resource.Capabilities, req.CapabilityName); found {
			for _, param := range capability.Params {
				if value, present := req.Params[param.Name]; param.IsSensitive && present && value != nil {
					return unified.ActionPlan{}, fmt.Errorf("%w: parameter %q on capability %q", aicontracts.ErrSensitiveParamsRequireOperator, param.Name, req.CapabilityName)
				}
			}
		}
	}

	planner := actionplanner.Planner{TTL: opts.TTL}
	var plan unified.ActionPlan
	if opts.ApprovalRequirement != nil || len(opts.PolicyFactors) > 0 {
		requirement := unified.ApprovalRequirement{}
		if opts.ApprovalRequirement != nil {
			requirement = *opts.ApprovalRequirement
		}
		plan, err = planner.PlanWithPolicyFactors(req, *resource, requirement, opts.PolicyFactors)
	} else {
		plan, err = planner.Plan(req, *resource)
	}
	if err != nil {
		if errors.Is(err, actionplanner.ErrCapabilityNotFound) {
			return unified.ActionPlan{}, &CapabilityNotFoundError{
				ResourceID:     req.ResourceID,
				CapabilityName: strings.TrimSpace(req.CapabilityName),
			}
		}
		return unified.ActionPlan{}, err
	}

	req = NormalizeRequest(req)
	if checker, ok := s.Executor.(AvailabilityChecker); ok {
		if readiness := checker.CheckActionAvailable(ctx, req, *resource); readiness.Name != "" && !readiness.Available {
			return unified.ActionPlan{}, &AvailabilityRefusedError{
				ResourceID:     req.ResourceID,
				CapabilityName: req.CapabilityName,
				Readiness:      readiness,
			}
		}
	}
	if checker, ok := s.Executor.(FeasibilityChecker); ok && s.liveCheckAllowed(ctx, orgID, opts.Actor) {
		if readiness := checker.CheckActionFeasible(ctx, plan.ActionID, req, *resource); readiness.Name != "" && !readiness.Available {
			return unified.ActionPlan{}, &AvailabilityRefusedError{
				ResourceID: req.ResourceID, CapabilityName: req.CapabilityName, Readiness: readiness,
			}
		}
	}

	record, created, err := persistPlanAudit(store, req, plan, opts.Origin)
	if err != nil {
		return unified.ActionPlan{}, &PersistError{Op: "action plan audit", Err: err}
	}
	if !created {
		return record.Plan, nil
	}
	s.publishTransition(orgID, record)
	return plan, nil
}

// refreshRequestPrefix starts the request ID a refresh plans its replacement
// under; the replaced action's ID follows it.
const refreshRequestPrefix = "refresh:"

// RefreshedActionID returns the action that a refresh replaced with record,
// when record is such a replacement.
func RefreshedActionID(record unified.ActionAuditRecord) (string, bool) {
	replaced, ok := strings.CutPrefix(strings.TrimSpace(record.Request.RequestID), refreshRequestPrefix)
	return replaced, ok && replaced != ""
}

// Refresh creates a fresh immutable plan for an expired or drifted action.
// The previous record remains historical (and an unexpired drifted record
// naturally expires at its original short TTL); callers always receive the
// replacement action ID and must review that replacement before deciding.
func (s *Service) Refresh(ctx context.Context, orgID, actionID string, actor unified.ActionActor) (unified.ActionAuditRecord, error) {
	previous, found, err := s.Get(orgID, actionID)
	if err != nil {
		return unified.ActionAuditRecord{}, err
	}
	if !found {
		return unified.ActionAuditRecord{}, &ActionNotFoundError{ActionID: strings.TrimSpace(actionID)}
	}
	refreshable := previous.State == unified.ActionStateExpired || previous.Plan.ExpiresAt.IsZero() || !s.now().Before(previous.Plan.ExpiresAt)
	if !refreshable {
		freshnessErr := s.ValidatePlanFresh(orgID, previous)
		switch {
		case freshnessErr == nil:
		case errors.Is(freshnessErr, unified.ErrActionPlanDrift):
			refreshable = true
		default:
			return unified.ActionAuditRecord{}, &FreshnessCheckError{Err: freshnessErr}
		}
	}
	if !refreshable {
		return unified.ActionAuditRecord{}, ErrActionRefreshNotAllowed
	}
	requestID := refreshRequestPrefix + previous.ID
	req := previous.Request
	req.RequestID = requestID
	req.RequestedBy = ""
	req.Actor = unified.ActionActor{}
	opts := PlanOptions{Actor: actor, Origin: previous.Origin}
	// A refresh plans under the broker's identity when a broker proposed the
	// action, but the person asking for it decides whether the agent checks
	// the replacement.
	if !s.liveCheckAllowed(ctx, orgID, actor) {
		ctx = WithLiveCheckAuthority(ctx, false)
	}
	if s.RefreshPlanner != nil {
		req, opts, err = s.RefreshPlanner(ctx, strings.TrimSpace(orgID), previous, actor, requestID)
		if err != nil {
			return unified.ActionAuditRecord{}, err
		}
	}
	plan, err := s.PlanWithOptions(ctx, orgID, req, opts)
	if err != nil {
		return unified.ActionAuditRecord{}, err
	}
	if plan.ActionID == previous.ID {
		return unified.ActionAuditRecord{}, fmt.Errorf("%w: replacement action identity did not change", ErrActionRefreshNotAllowed)
	}
	replacement, found, err := s.Get(orgID, plan.ActionID)
	if err != nil {
		return unified.ActionAuditRecord{}, err
	}
	if !found {
		return unified.ActionAuditRecord{}, &QueryError{Op: "replacement action audit", Err: errors.New("persisted replacement is unavailable")}
	}
	return replacement, nil
}

// Get returns the authoritative audit record for an action.
func (s *Service) Get(orgID, actionID string) (unified.ActionAuditRecord, bool, error) {
	store, err := s.store(orgID)
	if err != nil {
		return unified.ActionAuditRecord{}, false, err
	}
	record, found, err := store.GetActionAudit(strings.TrimSpace(actionID))
	if err != nil {
		return unified.ActionAuditRecord{}, false, &QueryError{Op: "action audit", Err: err}
	}
	if !found {
		return record, false, nil
	}
	record, err = s.materializeExpiry(store, orgID, record)
	if err != nil {
		return unified.ActionAuditRecord{}, false, err
	}
	return record, true, nil
}

// Detail returns the authoritative lifecycle record together with its durable
// transport correlation. It never infers result truth from dispatch state.
func (s *Service) Detail(orgID, actionID string) (ActionDetail, bool, error) {
	record, found, err := s.Get(orgID, actionID)
	if err != nil || !found {
		return ActionDetail{}, found, err
	}
	store, err := s.store(orgID)
	if err != nil {
		return ActionDetail{}, false, err
	}
	events, err := store.GetActionLifecycleEvents(record.ID, time.Time{}, 500)
	if err != nil {
		return ActionDetail{}, false, &QueryError{Op: "action lifecycle events", Err: err}
	}
	detail := ActionDetail{Audit: record, Events: events}
	if attempt, ok, queryErr := store.GetActionDispatchAttempt(record.ID); queryErr != nil {
		return ActionDetail{}, false, &QueryError{Op: "action dispatch attempt", Err: queryErr}
	} else if ok {
		detail.Attempt = &attempt
		if receipt, receiptOK, receiptErr := store.GetActionDispatchReceipt(attempt.ID); receiptErr != nil {
			return ActionDetail{}, false, &QueryError{Op: "action dispatch receipt", Err: receiptErr}
		} else if receiptOK {
			detail.Receipt = &receipt
		}
	}
	return detail, true, nil
}

// List returns the canonical pending or settled inbox projection.
func (s *Service) List(orgID string, view ActionListView, limit int) ([]unified.ActionAuditRecord, error) {
	store, err := s.store(orgID)
	if err != nil {
		return nil, err
	}
	if err := s.sweepExpiry(orgID, store); err != nil {
		return nil, err
	}
	var states []unified.ActionState
	switch view {
	case ActionListPending:
		states = []unified.ActionState{unified.ActionStatePlanned, unified.ActionStatePending, unified.ActionStateApproved, unified.ActionStateExecuting}
	case ActionListSettled:
		states = []unified.ActionState{unified.ActionStateRejected, unified.ActionStateExpired, unified.ActionStateCompleted, unified.ActionStateFailed}
	default:
		return nil, fmt.Errorf("unsupported action list view %q", view)
	}
	records, err := store.GetActionAuditsByStates(states, limit)
	if err != nil {
		return nil, &QueryError{Op: "action inbox", Err: err}
	}
	return records, nil
}

// ComposeActions retains project history across service container replacement.
func (s *Service) ComposeActions(orgID, runtime, project string, limit int) ([]unified.ActionAuditRecord, error) {
	store, err := s.store(orgID)
	if err != nil {
		return nil, err
	}
	if err := s.sweepExpiry(orgID, store); err != nil {
		return nil, err
	}
	reader, ok := store.(interface {
		GetComposeActions(string, string, int) ([]unified.ActionAuditRecord, error)
	})
	if !ok {
		return nil, ErrStoreUnavailable
	}
	return reader.GetComposeActions(runtime, project, limit)
}

// DecisionQueue preserves the legacy oldest-first pending-approval projection
// while sharing the canonical expiry sweep.
func (s *Service) DecisionQueue(orgID string, limit int) ([]unified.ActionAuditRecord, error) {
	store, err := s.store(orgID)
	if err != nil {
		return nil, err
	}
	if err := s.sweepExpiry(orgID, store); err != nil {
		return nil, err
	}
	records, err := store.GetPendingActionAudits(limit)
	if err != nil {
		return nil, &QueryError{Op: "pending action queue", Err: err}
	}
	return records, nil
}

// sweepExpiry materializes every plan past its expiry and publishes each one,
// as a single action's expiry is published, so surfaces that project actions,
// such as the queued fix on a Patrol finding, learn of it. Plans the sweep
// expired before failing are published too.
func (s *Service) sweepExpiry(orgID string, store Store) error {
	expired, err := store.ExpireActionAudits(s.now(), 500)
	for _, record := range expired {
		s.publishTransition(orgID, record)
	}
	if err != nil {
		return &PersistError{Op: "action expiry sweep", Err: err}
	}
	return nil
}

// ResourceOperatorState returns the authoritative per-resource policy used by
// execution and Patrol policy authorization.
func (s *Service) ResourceOperatorState(orgID, resourceID string) (unified.ResourceOperatorState, bool, error) {
	store, err := s.store(orgID)
	if err != nil {
		return unified.ResourceOperatorState{}, false, err
	}
	state, found, err := store.GetResourceOperatorState(unified.CanonicalResourceID(resourceID))
	if err != nil {
		return unified.ResourceOperatorState{}, false, &QueryError{Op: "resource operator state", Err: err}
	}
	return state, found, nil
}

// CapabilityCatalog splits a resource's declared capabilities by whether
// planning would accept them now. Refused holds the executor's own refusal
// for each capability that is declared but cannot run.
type CapabilityCatalog struct {
	Runnable []unified.ResourceCapability
	Refused  []unified.ResourceActionReadiness
}

// Capabilities returns the capabilities a proposal for the resource can use
// now: the declared ones the executor's availability check does not refuse.
// A proposing surface that lists a refused capability invites a proposal
// planning will reject, so it reads this and not the declarations.
func (s *Service) Capabilities(ctx context.Context, orgID, resourceID string) ([]unified.ResourceCapability, error) {
	catalog, err := s.CapabilityCatalog(ctx, orgID, resourceID)
	if err != nil {
		return nil, err
	}
	return catalog.Runnable, nil
}

// DeclaredCapabilities returns the resource's advertised capability
// declarations through the same registry resolution and typed errors as
// planning, whether or not they can run now. Policy evaluation reads a
// capability's declared approval and auto-authorization class from here.
func (s *Service) DeclaredCapabilities(ctx context.Context, orgID, resourceID string) ([]unified.ResourceCapability, error) {
	_ = ctx
	resource, err := s.catalogResource(orgID, resourceID)
	if err != nil {
		return nil, err
	}
	capabilities := make([]unified.ResourceCapability, len(resource.Capabilities))
	copy(capabilities, resource.Capabilities)
	return capabilities, nil
}

// CapabilityCatalog asks the executor's availability check, the one planning
// and the resource projections use, about each declared capability. It runs
// no agent preflight: that needs a planned action.
func (s *Service) CapabilityCatalog(ctx context.Context, orgID, resourceID string) (CapabilityCatalog, error) {
	resource, err := s.catalogResource(orgID, resourceID)
	if err != nil {
		return CapabilityCatalog{}, err
	}
	catalog := CapabilityCatalog{Runnable: make([]unified.ResourceCapability, 0, len(resource.Capabilities))}
	checker, _ := s.Executor.(AvailabilityChecker)
	if checker != nil {
		ctx = beginAvailabilityBatch(ctx, checker)
	}
	for _, capability := range unified.AutomationCapabilities(resource.Capabilities) {
		if checker != nil {
			if refusal, refused := checkCapability(ctx, checker, resource, capability.Name); refused {
				refusal.ReasonCode = boundedActionAvailabilityText(refusal.ReasonCode, actionAvailabilityReasonCodeMaxRunes)
				refusal.Reason = boundedActionAvailabilityText(refusal.Reason, actionAvailabilityReasonMaxRunes)
				catalog.Refused = append(catalog.Refused, refusal)
				continue
			}
		}
		catalog.Runnable = append(catalog.Runnable, capability)
	}
	return catalog, nil
}

func (s *Service) catalogResource(orgID, resourceID string) (*unified.Resource, error) {
	resourceID = unified.CanonicalResourceID(resourceID)
	if resourceID == "" {
		return nil, &actionplanner.ValidationError{Field: "resourceId", Message: "resource id is required"}
	}
	registry, err := s.registry(orgID)
	if err != nil {
		return nil, err
	}
	resource, ok := registry.Get(resourceID)
	if !ok || resource == nil {
		return nil, &ResourceNotFoundError{ResourceID: resourceID}
	}
	return resource, nil
}

// PersistPlanAudit records the planned action's audit record and its
// initial lifecycle events, deduplicating states that were already
// recorded for the same action ID (idempotent replans).
func PersistPlanAudit(store Store, req unified.ActionRequest, plan unified.ActionPlan) error {
	_, _, err := persistPlanAudit(store, req, plan, nil)
	return err
}

func persistPlanAudit(store Store, req unified.ActionRequest, plan unified.ActionPlan, origin *unified.ActionOrigin) (unified.ActionAuditRecord, bool, error) {
	state := PlannedActionState(plan)
	record := unified.ActionAuditRecord{
		ID:        plan.ActionID,
		CreatedAt: plan.PlannedAt,
		UpdatedAt: plan.PlannedAt,
		State:     state,
		Request:   req,
		Plan:      plan,
		Origin:    unified.NormalizeActionOrigin(origin),
	}
	events := []unified.ActionLifecycleEvent{
		{
			ActionID:  plan.ActionID,
			Timestamp: plan.PlannedAt,
			State:     unified.ActionStatePlanned,
			Actor:     req.RequestedBy,
			Message:   "Action plan created.",
		},
	}
	if state != unified.ActionStatePlanned {
		events = append(events, unified.ActionLifecycleEvent{
			ActionID:  plan.ActionID,
			Timestamp: plan.PlannedAt,
			State:     state,
			Actor:     req.RequestedBy,
			Message:   "Action is waiting for approval before execution.",
		})
	}
	return store.CreateActionAudit(record, events)
}

// PlannedActionState is the initial audit state for a fresh plan: pending
// when the capability policy requires approval, planned otherwise.
func PlannedActionState(plan unified.ActionPlan) unified.ActionState {
	if plan.RequiresApproval {
		return unified.ActionStatePending
	}
	return unified.ActionStatePlanned
}

// Decide is the single human decision boundary. Trusted adapters provide a
// server-derived actor and evidence binding; authorization and approval-floor
// enforcement happen here before the append-only decision is persisted.
func (s *Service) Decide(ctx context.Context, orgID, actionID string, decision unified.ActionDecision) (unified.ActionAuditRecord, error) {
	actionID = strings.TrimSpace(actionID)
	if actionID == "" {
		return unified.ActionAuditRecord{}, &ActionNotFoundError{ActionID: actionID}
	}
	store, err := s.store(orgID)
	if err != nil {
		return unified.ActionAuditRecord{}, err
	}
	record, ok, err := store.GetActionAudit(actionID)
	if err != nil {
		return unified.ActionAuditRecord{}, &QueryError{Op: "action audit", Err: err}
	}
	if !ok {
		return unified.ActionAuditRecord{}, &ActionNotFoundError{ActionID: actionID}
	}
	record, err = s.materializeExpiry(store, orgID, record)
	if err != nil {
		return unified.ActionAuditRecord{}, err
	}
	if record.State == unified.ActionStateExpired {
		return record, unified.ErrActionPlanExpired
	}
	decision.Actor = unified.NormalizeActionActor(decision.Actor)
	decision.Reason = strings.TrimSpace(decision.Reason)
	decision.Evidence.Actor = unified.NormalizeActionActor(decision.Evidence.Actor)
	if exact, conflict := decisionReplay(record, decision); exact {
		return record, nil
	} else if conflict {
		return unified.ActionAuditRecord{}, ErrDecisionReplayConflict
	}
	if err := unified.ValidateHumanActionBinding(record, orgID); err != nil {
		return unified.ActionAuditRecord{}, err
	}
	if err := validateDecisionBinding(record, orgID, decision); err != nil {
		return unified.ActionAuditRecord{}, err
	}
	if record.State != unified.ActionStatePending {
		return unified.ActionAuditRecord{}, unified.ErrActionNotPending
	}
	if s.DecisionAuthorizer == nil {
		return unified.ActionAuditRecord{}, ErrDecisionAuthorizationUnavailable
	}
	if err := s.DecisionAuthorizer.AuthorizeDecision(ctx, orgID, record, decision); err != nil {
		return unified.ActionAuditRecord{}, err
	}
	// Rejections must always remain possible, but an approval is only useful
	// when the exact reviewed plan can still pass the same live gates used at
	// dispatch. Checking here (inside the lifecycle boundary) prevents an
	// approval from being persisted during a resource/policy/readiness race.
	liveCheck := decision.Outcome == unified.OutcomeApproved && s.liveCheckAllowed(ctx, orgID, decision.Actor)
	if decision.Outcome == unified.OutcomeApproved {
		if err := s.validateCurrentReadiness(ctx, orgID, record, liveCheck); err != nil {
			return unified.ActionAuditRecord{}, err
		}
		// The agent's answer can outlive the reviewer's authority. Ask again
		// before the approval is persisted.
		if err := s.DecisionAuthorizer.AuthorizeDecision(ctx, orgID, record, decision); err != nil {
			return unified.ActionAuditRecord{}, err
		}
	}
	if err := s.validateApprovalFloor(ctx, record, decision, true); err != nil {
		return unified.ActionAuditRecord{}, err
	}
	approval := unified.ActionApprovalRecord{
		Actor:        decision.Actor.SubjectID,
		ActorBinding: decision.Actor,
		Method:       decision.Evidence.Method,
		Outcome:      decision.Outcome,
		Reason:       decision.Reason,
		Evidence:     &decision.Evidence,
	}
	now := s.now()
	if approval.Timestamp.IsZero() {
		approval.Timestamp = now
	}
	for attempt := 0; attempt < 16; attempt++ {
		updated, event, err := unified.ApplyActionDecision(record, approval, now)
		if err != nil {
			return unified.ActionAuditRecord{}, err
		}
		if err := store.RecordActionDecision(updated, event); err != nil {
			if errors.Is(err, unified.ErrActionDecisionRevisionConflict) {
				current, found, queryErr := store.GetActionAudit(actionID)
				if queryErr != nil {
					return unified.ActionAuditRecord{}, &QueryError{Op: "action decision retry", Err: queryErr}
				}
				if !found {
					return unified.ActionAuditRecord{}, &ActionNotFoundError{ActionID: actionID}
				}
				if exact, conflict := decisionReplay(current, decision); exact {
					return current, nil
				} else if conflict {
					return unified.ActionAuditRecord{}, ErrDecisionReplayConflict
				}
				if current.State != unified.ActionStatePending {
					return unified.ActionAuditRecord{}, unified.ErrActionNotPending
				}
				if err := unified.ValidateHumanActionBinding(current, orgID); err != nil {
					return unified.ActionAuditRecord{}, err
				}
				if err := validateDecisionBinding(current, orgID, decision); err != nil {
					return unified.ActionAuditRecord{}, err
				}
				if err := s.DecisionAuthorizer.AuthorizeDecision(ctx, orgID, current, decision); err != nil {
					return unified.ActionAuditRecord{}, err
				}
				if decision.Outcome == unified.OutcomeApproved {
					if err := s.validateCurrentReadiness(ctx, orgID, current, liveCheck); err != nil {
						return unified.ActionAuditRecord{}, err
					}
					if err := s.DecisionAuthorizer.AuthorizeDecision(ctx, orgID, current, decision); err != nil {
						return unified.ActionAuditRecord{}, err
					}
				}
				if err := s.validateApprovalFloor(ctx, current, decision, false); err != nil {
					return unified.ActionAuditRecord{}, err
				}
				record = current
				continue
			}
			if errors.Is(err, unified.ErrActionNotPending) {
				current, found, queryErr := store.GetActionAudit(actionID)
				if queryErr == nil && found {
					if exact, conflict := decisionReplay(current, decision); exact {
						return current, nil
					} else if conflict {
						return unified.ActionAuditRecord{}, ErrDecisionReplayConflict
					}
				}
				return unified.ActionAuditRecord{}, err
			}
			return unified.ActionAuditRecord{}, &PersistError{Op: "action decision", Err: err}
		}
		s.publishTransition(orgID, updated)
		return updated, nil
	}
	return unified.ActionAuditRecord{}, &PersistError{Op: "action decision", Err: unified.ErrActionDecisionRevisionConflict}
}

// ValidateCurrentReadiness applies every non-mutating gate that must remain
// true from approval through dispatch. It intentionally does not validate the
// approval state itself, so pending actions can be checked before a human
// decision and approved actions can be checked again before execution.
func (s *Service) ValidateCurrentReadiness(ctx context.Context, orgID string, record unified.ActionAuditRecord) error {
	return s.validateCurrentReadiness(ctx, orgID, record, true)
}

// validateCurrentReadiness is ValidateCurrentReadiness with the agent check
// (FeasibilityChecker) run only when liveCheck is true.
func (s *Service) validateCurrentReadiness(ctx context.Context, orgID string, record unified.ActionAuditRecord, liveCheck bool) error {
	now := s.now()
	switch record.State {
	case unified.ActionStatePlanned, unified.ActionStatePending, unified.ActionStateApproved:
	case unified.ActionStateExpired:
		return unified.ErrActionPlanExpired
	default:
		return unified.ErrActionExecutionFinal
	}
	if record.Plan.ExpiresAt.IsZero() || !now.Before(record.Plan.ExpiresAt) || record.State == unified.ActionStateExpired {
		return unified.ErrActionPlanExpired
	}
	if unified.NormalizeApprovalRequirement(record.Plan.ApprovalRequirement, record.Plan.ApprovalPolicy).Floor == unified.ApprovalDryRun {
		return unified.ErrActionDryRunOnly
	}
	if stopped, err := s.emergencyStopped(orgID); err != nil {
		return &PolicyCheckError{Err: err}
	} else if stopped {
		return unified.ErrActionEmergencyStop
	}
	if s.Executor == nil {
		return ErrExecutorUnavailable
	}
	if err := s.ValidatePlanFresh(orgID, record); err != nil {
		if errors.Is(err, unified.ErrActionPlanDrift) {
			return err
		}
		return &FreshnessCheckError{Err: err}
	}
	store, err := s.store(orgID)
	if err != nil {
		return err
	}
	if err := validateExecutionPolicy(store, record); err != nil {
		if errors.Is(err, unified.ErrResourceRemediationLocked) {
			return err
		}
		return &PolicyCheckError{Err: err}
	}
	if err := s.validateExecutionAvailable(ctx, orgID, record, liveCheck); err != nil {
		var unavailable *AvailabilityRefusedError
		if errors.As(err, &unavailable) {
			return err
		}
		return &AvailabilityCheckError{Err: err}
	}
	return nil
}

// AssessCurrentReadiness converts the canonical readiness gates into a stable
// UI/API projection while retaining exact executor-owned refusal detail. The
// agent check runs only when viewer may have the agent check the action.
func (s *Service) AssessCurrentReadiness(ctx context.Context, orgID string, record unified.ActionAuditRecord, viewer unified.ActionActor) ActionReadiness {
	checkedAt := s.now()
	_, agentCheck := s.Executor.(FeasibilityChecker)
	liveCheck := agentCheck && s.liveCheckAllowed(ctx, orgID, viewer)
	err := s.validateCurrentReadiness(ctx, orgID, record, liveCheck)
	readiness := ActionReadiness{Ready: err == nil, Code: "ready", Message: "Action is ready for approval and dispatch.", CheckedAt: checkedAt}
	if err == nil {
		if agentCheck && !liveCheck {
			readiness.Message = "Action passed Pulse's checks. The agent checks it again before it runs."
		}
		return readiness
	}
	readiness.Ready = false
	readiness.Code = "readiness_check_failed"
	readiness.Message = "Pulse could not confirm current action readiness."
	readiness.Remediation = "Retry the readiness check before approving or running this action."
	switch {
	case errors.Is(err, unified.ErrActionPlanExpired):
		readiness.Code = "action_plan_expired"
		readiness.Message = "This action plan has expired."
		readiness.Remediation = "Refresh the plan to re-check the current resource and policy state."
		readiness.Refreshable = true
	case errors.Is(err, unified.ErrActionPlanDrift):
		readiness.Code = "action_plan_drift"
		readiness.Message = "The resource or capability contract changed after this plan was created."
		readiness.Remediation = "Refresh the plan and review the replacement before approving it."
		readiness.Refreshable = true
	case errors.Is(err, unified.ErrActionDryRunOnly):
		readiness.Code = "action_dry_run_only"
		readiness.Message = "This plan is dry-run only."
		readiness.Remediation = "Create a plan for a capability that permits execution."
	case errors.Is(err, unified.ErrActionEmergencyStop):
		readiness.Code = "action_emergency_stop"
		readiness.Message = "Action dispatch is stopped by the operator."
		readiness.Remediation = "Turn off the Patrol emergency stop, then refresh readiness."
	case errors.Is(err, unified.ErrResourceRemediationLocked):
		readiness.Code = "resource_remediation_locked"
		readiness.Message = "This resource is locked against remediation."
		readiness.Remediation = "Remove the resource remediation lock, then refresh readiness."
	case errors.Is(err, ErrExecutorUnavailable):
		readiness.Code = "action_executor_unavailable"
		readiness.Message = "No action executor is available."
		readiness.Remediation = "Restore the action execution service before approving this action."
	case errors.Is(err, unified.ErrActionExecutionUnavailable):
		readiness.Code = "action_execution_unavailable"
		readiness.Message = "Action execution is currently unavailable."
		readiness.Remediation = "Restore target readiness, then refresh this check."
		var unavailable *AvailabilityRefusedError
		if errors.As(err, &unavailable) {
			readiness.Code = firstNonEmptyString(unavailable.Readiness.ReasonCode, readiness.Code)
			readiness.Message = firstNonEmptyString(unavailable.Readiness.Reason, readiness.Message)
		}
	case errors.Is(err, unified.ErrActionExecutionFinal):
		readiness.Code = "action_not_actionable"
		readiness.Message = "This action is no longer open for approval or dispatch."
		readiness.Remediation = "Review the recorded outcome."
	}
	return readiness
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

func decisionReplay(record unified.ActionAuditRecord, decision unified.ActionDecision) (exact, conflict bool) {
	for _, approval := range record.Approvals {
		actor := unified.NormalizeActionActor(approval.ActorBinding)
		if !unified.ActionActorsEqual(actor, decision.Actor) {
			continue
		}
		if approval.Outcome != decision.Outcome || strings.TrimSpace(approval.Reason) != strings.TrimSpace(decision.Reason) || approval.Evidence == nil {
			return false, true
		}
		persisted := *approval.Evidence
		persisted.Actor = unified.NormalizeActionActor(persisted.Actor)
		requested := decision.Evidence
		requested.Actor = unified.NormalizeActionActor(requested.Actor)
		if decisionEvidenceReplayEqual(persisted, requested) {
			return true, false
		}
		return false, true
	}
	return false, false
}

func decisionEvidenceReplayEqual(persisted, requested unified.ApprovalEvidence) bool {
	if persisted.Version != requested.Version || persisted.Method != requested.Method ||
		!unified.ActionActorsEqual(persisted.Actor, requested.Actor) || persisted.OrgID != requested.OrgID ||
		persisted.ActionID != requested.ActionID || persisted.PlanHash != requested.PlanHash || persisted.Outcome != requested.Outcome {
		return false
	}
	switch persisted.Method {
	case unified.MethodWebAuthnUV, unified.MethodDeviceKeyUV:
		return strings.TrimSpace(persisted.ChallengeID) != "" && persisted.ChallengeID == requested.ChallengeID
	case unified.MethodSession, unified.MethodAPIToken:
		return true
	default:
		return false
	}
}

func validateDecisionBinding(record unified.ActionAuditRecord, orgID string, decision unified.ActionDecision) error {
	if err := unified.ValidateActionActor(decision.Actor); err != nil ||
		(decision.Actor.Kind != unified.ActionActorUser && decision.Actor.Kind != unified.ActionActorAPIToken) ||
		decision.Actor.OrgID != strings.TrimSpace(orgID) {
		return ErrApprovalActorNotHuman
	}
	if unified.ActionRequiresPerson(record.Request.CapabilityName) && decision.Outcome != unified.OutcomeRejected && decision.Actor.Kind != unified.ActionActorUser {
		return ErrApprovalActorNotHuman
	}
	requirement := unified.NormalizeApprovalRequirement(record.Plan.ApprovalRequirement, record.Plan.ApprovalPolicy)
	if requirement.DisallowRequester && strings.EqualFold(decision.Actor.SubjectID, record.Request.Actor.SubjectID) {
		return ErrApprovalSeparationRequired
	}
	evidence := decision.Evidence
	evidence.Actor = unified.NormalizeActionActor(evidence.Actor)
	if evidence.Version != 1 || !unified.ActionActorsEqual(evidence.Actor, decision.Actor) || evidence.OrgID != strings.TrimSpace(orgID) ||
		evidence.ActionID != record.ID || evidence.PlanHash != record.Plan.PlanHash || evidence.Outcome != decision.Outcome || evidence.IssuedAt.IsZero() {
		return ErrApprovalEvidenceInvalid
	}
	return nil
}

func (s *Service) validateApprovalFloor(ctx context.Context, record unified.ActionAuditRecord, decision unified.ActionDecision, consumeStepUp bool) error {
	if decision.Outcome == unified.OutcomeRejected {
		return nil
	}
	requirement := unified.NormalizeApprovalRequirement(record.Plan.ApprovalRequirement, record.Plan.ApprovalPolicy)
	switch requirement.Floor {
	case unified.ApprovalDryRun:
		return unified.ErrActionDryRunOnly
	case unified.ApprovalMultiFactor:
		if decision.Actor.Kind == unified.ActionActorAPIToken {
			return ErrApprovalStepUpUnavailable
		}
		if decision.Evidence.Method != unified.MethodWebAuthnUV && decision.Evidence.Method != unified.MethodDeviceKeyUV {
			return ErrApprovalStepUpUnavailable
		}
		if strings.TrimSpace(decision.Evidence.ChallengeID) == "" || decision.Evidence.ExpiresAt.IsZero() || !s.now().Before(decision.Evidence.ExpiresAt) {
			return ErrApprovalEvidenceInvalid
		}
		if s.StepUpVerifier == nil {
			return ErrApprovalStepUpUnavailable
		}
		if !consumeStepUp {
			return nil
		}
		return s.StepUpVerifier.VerifyAndConsume(ctx, record, decision)
	case unified.ApprovalAdmin, unified.ApprovalNone:
		if decision.Evidence.Method != unified.MethodSession && decision.Evidence.Method != unified.MethodAPIToken {
			return ErrApprovalEvidenceInvalid
		}
		return nil
	default:
		return unified.ErrActionReplanRequired
	}
}

// Execute runs an approved action to a terminal audit state. Every refusal
// path fails closed: expired plans, unapproved or already-final actions,
// plan drift against the live resource contract, and operator remediation
// locks are all persisted as refused executions (never silently dropped)
// and published to the completion hook. There is no bypass that reaches
// the executor without passing every gate.
//
// The gates and the executing transition run under the same admission
// coordinator as ExecuteUnderPolicy, so the committed admission is the
// linearization point against an operator policy save: a lock saved before it
// refuses the dispatch, a lock saved after it queues behind it and does not
// recall a dispatch that is already admitted.
//
// A call that dispatches nothing (the action is already final, or another
// caller holds its dispatch) replays the stored record only to an actor who
// may also review the action. Execute authority alone gets
// ErrActionExecutionFinal or ErrActionAlreadyExecuting, so the record of an
// action the caller did not run is never the answer to running it again.
func (s *Service) Execute(ctx context.Context, orgID, actionID string, actor unified.ActionActor, reason string) (unified.ActionAuditRecord, error) {
	record, dispatched, err := s.execute(ctx, orgID, actionID, actor, reason)
	if err != nil || dispatched || s.recordReplayAllowed(ctx, orgID, record, actor) {
		return record, err
	}
	if record.State == unified.ActionStateExecuting {
		return unified.ActionAuditRecord{}, unified.ErrActionAlreadyExecuting
	}
	return unified.ActionAuditRecord{}, unified.ErrActionExecutionFinal
}

// recordReplayAllowed reports whether actor may be handed the stored record of
// an action this call did not dispatch. That is a read of what others planned,
// approved and ran, so it takes the review authority the DecisionAuthorizer
// holds, the same one the transports ask for before showing an action. It
// fails closed.
func (s *Service) recordReplayAllowed(ctx context.Context, orgID string, record unified.ActionAuditRecord, actor unified.ActionActor) bool {
	if s.DecisionAuthorizer == nil {
		return false
	}
	return s.DecisionAuthorizer.AuthorizeDecision(ctx, orgID, record, unified.ActionDecision{Actor: unified.NormalizeActionActor(actor)}) == nil
}

// execute is Execute before the replay rule. The bool reports whether this
// call handed the action to the executor.
func (s *Service) execute(ctx context.Context, orgID, actionID string, actor unified.ActionActor, reason string) (unified.ActionAuditRecord, bool, error) {
	actionID = strings.TrimSpace(actionID)
	if actionID == "" {
		return unified.ActionAuditRecord{}, false, &ActionNotFoundError{ActionID: actionID}
	}
	store, err := s.store(orgID)
	if err != nil {
		return unified.ActionAuditRecord{}, false, err
	}
	record, ok, err := store.GetActionAudit(actionID)
	if err != nil {
		return unified.ActionAuditRecord{}, false, &QueryError{Op: "action audit", Err: err}
	}
	if !ok {
		return unified.ActionAuditRecord{}, false, &ActionNotFoundError{ActionID: actionID}
	}
	actor = unified.NormalizeActionActor(actor)
	if err := unified.ValidateActionActor(actor); err != nil ||
		(actor.Kind != unified.ActionActorUser && actor.Kind != unified.ActionActorAPIToken) ||
		actor.OrgID != strings.TrimSpace(orgID) ||
		(unified.ActionRequiresPerson(record.Request.CapabilityName) && actor.Kind != unified.ActionActorUser) {
		return unified.ActionAuditRecord{}, false, ErrApprovalActorNotHuman
	}
	if err := unified.ValidateHumanActionBinding(record, orgID); err != nil {
		return unified.ActionAuditRecord{}, false, err
	}
	if s.ExecutionAuthorizer == nil {
		return unified.ActionAuditRecord{}, false, ErrExecutionAuthorizationUnavailable
	}
	if err := s.ExecutionAuthorizer.AuthorizeExecution(ctx, orgID, record, actor); err != nil {
		return unified.ActionAuditRecord{}, false, err
	}
	actorID := actor.SubjectID
	if record.State == unified.ActionStateExecuting {
		return s.dispatchCommitted(ctx, orgID, store, record, actorID)
	}
	if record.State == unified.ActionStateCompleted || record.State == unified.ActionStateFailed {
		return record, false, nil
	}

	// Human admission shares the automatic path's boundary: the operator
	// remediation lock is read and the executing transition committed under
	// the admission read lock, so a lock save (which takes the write side via
	// WithPolicyMutation) either lands before the readiness check below and
	// refuses the dispatch, or queues behind the committed admission. The lock
	// is released before the executor runs.
	coordinator := s.admissionCoordinator()
	coordinator.mu.RLock()
	started, admitted, admissionErr := s.beginHumanExecution(ctx, orgID, store, record, actor, reason)
	coordinator.mu.RUnlock()
	if !admitted {
		return started, false, admissionErr
	}
	return s.dispatchCommitted(ctx, orgID, store, started, actorID)
}

// beginHumanExecution revalidates every dispatch gate and commits the
// executing transition for a human-approved action. Callers must hold the
// admission read lock. A true result means the action is executing and its
// durable dispatch attempt may be driven, including when a concurrent caller
// won the admission.
func (s *Service) beginHumanExecution(ctx context.Context, orgID string, store Store, record unified.ActionAuditRecord, actor unified.ActionActor, reason string) (unified.ActionAuditRecord, bool, error) {
	actorID := actor.SubjectID
	now := s.now()
	record, err := s.materializeExpiry(store, orgID, record)
	if err != nil {
		return unified.ActionAuditRecord{}, false, err
	}
	if record.State == unified.ActionStateExpired {
		return record, false, unified.ErrActionPlanExpired
	}
	if err := unified.ValidateActionExecutionStart(record, now); err != nil {
		if unified.IsPermanentActionExecutionRefusal(err) {
			failed, persistErr := RecordRefusedExecution(store, record, actorID, now, err)
			if persistErr != nil {
				return unified.ActionAuditRecord{}, false, &PersistError{Op: "refused action execution", Err: persistErr}
			}
			s.publishTransition(orgID, failed)
			s.publishCompleted(orgID, failed)
			return failed, false, err
		}
		return unified.ActionAuditRecord{}, false, err
	}
	// Reuse the exact gate set applied before approval. This second check is
	// the dispatch-side half of the boundary: it closes the race between the
	// operator's decision and durable dispatch admission without maintaining a
	// second, subtly different readiness implementation.
	if err := s.ValidateCurrentReadiness(ctx, orgID, record); err != nil {
		if unified.IsPermanentActionExecutionRefusal(err) {
			failed, persistErr := RecordRefusedExecution(store, record, actorID, now, err)
			if persistErr != nil {
				return unified.ActionAuditRecord{}, false, &PersistError{Op: "refused action execution", Err: persistErr}
			}
			s.publishTransition(orgID, failed)
			s.publishCompleted(orgID, failed)
			return failed, false, err
		}
		return unified.ActionAuditRecord{}, false, err
	}
	// Waiting for the admission lock and for the agent's answer can outlive
	// the caller's authority. Ask again at the commit, so a credential
	// withdrawn during the wait does not start the dispatch. The action stays
	// approved for a caller who may still run it.
	if err := s.ExecutionAuthorizer.AuthorizeExecution(ctx, orgID, record, actor); err != nil {
		return unified.ActionAuditRecord{}, false, err
	}

	started, startEvent, err := unified.BeginActionExecution(record, actorID, now)
	if err != nil {
		return unified.ActionAuditRecord{}, false, err
	}
	if reason != "" {
		startEvent.Message = "Action execution started: " + reason
	}
	attempt, err := unified.NewActionDispatchAttempt(started.ID, now)
	if err != nil {
		return unified.ActionAuditRecord{}, false, err
	}
	if binder, ok := s.Executor.(DispatchBinder); ok {
		attempt, err = binder.BindActionDispatch(ctx, started, attempt)
		if err != nil {
			return unified.ActionAuditRecord{}, false, err
		}
	}
	if stopped, err := s.emergencyStopped(orgID); err != nil {
		return unified.ActionAuditRecord{}, false, &PolicyCheckError{Err: err}
	} else if stopped {
		// Somebody stopped everything while the agent was answering.
		failed, refuseErr := s.refusePolicyAdmission(store, orgID, record, actorID, now, unified.ErrActionEmergencyStop)
		return failed, false, refuseErr
	}
	if err := store.RecordActionExecutionAdmission(started, startEvent, attempt); err != nil {
		if errors.Is(err, unified.ErrActionAlreadyExecuting) || errors.Is(err, unified.ErrActionExecutionFinal) {
			current, found, queryErr := store.GetActionAudit(record.ID)
			if queryErr == nil && found {
				return current, current.State == unified.ActionStateExecuting, nil
			}
		}
		return unified.ActionAuditRecord{}, false, &PersistError{Op: "action execution start", Err: err}
	}
	s.publishTransition(orgID, started)
	return started, true, nil
}

// ExecuteUnderPolicy is the only automatic dispatch boundary. It revalidates
// the complete policy under the admission lock and commits policy approval and
// executing atomically before the executor can be called.
func (s *Service) ExecuteUnderPolicy(ctx context.Context, orgID, actionID, actor string, authorize PolicyAuthorizer) (unified.ActionAuditRecord, error) {
	coordinator := s.admissionCoordinator()
	coordinator.mu.RLock()
	started, store, admitted, admissionErr := s.beginPolicyExecution(ctx, orgID, actionID, actor, authorize)
	coordinator.mu.RUnlock()
	if !admitted {
		return started, admissionErr
	}
	completed, _, err := s.dispatchCommitted(ctx, orgID, store, started, actor)
	return completed, err
}

func (s *Service) beginPolicyExecution(ctx context.Context, orgID, actionID, actor string, authorize PolicyAuthorizer) (unified.ActionAuditRecord, Store, bool, error) {
	actionID = strings.TrimSpace(actionID)
	store, err := s.store(orgID)
	if err != nil {
		return unified.ActionAuditRecord{}, nil, false, err
	}
	record, found, err := store.GetActionAudit(actionID)
	if err != nil {
		return unified.ActionAuditRecord{}, store, false, &QueryError{Op: "action audit", Err: err}
	}
	if !found {
		return unified.ActionAuditRecord{}, store, false, &ActionNotFoundError{ActionID: actionID}
	}
	if unified.ActionRequiresPerson(record.Request.CapabilityName) {
		return unified.ActionAuditRecord{}, store, false, ErrApprovalActorNotHuman
	}
	if record.State == unified.ActionStateExecuting {
		return record, store, true, nil
	}
	if record.State == unified.ActionStateCompleted || record.State == unified.ActionStateFailed {
		return record, store, false, nil
	}
	now := s.now()
	record, err = s.materializeExpiry(store, orgID, record)
	if err != nil {
		return unified.ActionAuditRecord{}, store, false, err
	}
	if record.State == unified.ActionStateExpired {
		return record, store, false, unified.ErrActionPlanExpired
	}
	if record.State == unified.ActionStateApproved {
		for _, approval := range record.Approvals {
			if approval.Method == unified.MethodPolicy && approval.PolicyLease == nil {
				failed, refuseErr := s.refusePolicyAdmission(store, orgID, record, actor, now, unified.ErrActionPolicyAuthorizationInvalid)
				return failed, store, false, refuseErr
			}
		}
	}
	if stopped, stopErr := s.emergencyStopped(orgID); stopErr != nil || stopped {
		reason := error(unified.ErrActionEmergencyStop)
		if stopErr != nil {
			reason = fmt.Errorf("%w: %v", unified.ErrActionPolicyAuthorizationInvalid, stopErr)
		}
		failed, refuseErr := s.refusePolicyAdmission(store, orgID, record, actor, now, reason)
		return failed, store, false, refuseErr
	}
	if s.Executor == nil {
		return unified.ActionAuditRecord{}, store, false, ErrExecutorUnavailable
	}
	if err := s.ValidatePlanFresh(orgID, record); err != nil {
		failed, refuseErr := s.refusePolicyAdmission(store, orgID, record, actor, now, fmt.Errorf("%w: %v", unified.ErrActionPlanDrift, err))
		return failed, store, false, refuseErr
	}
	if err := validateExecutionPolicy(store, record); err != nil {
		if !unified.IsPermanentActionExecutionRefusal(err) {
			err = fmt.Errorf("%w: %v", unified.ErrActionPolicyAuthorizationInvalid, err)
		}
		failed, refuseErr := s.refusePolicyAdmission(store, orgID, record, actor, now, err)
		return failed, store, false, refuseErr
	}
	if authorize == nil {
		failed, refuseErr := s.refusePolicyAdmission(store, orgID, record, actor, now, unified.ErrActionPolicyAuthorizationInvalid)
		return failed, store, false, refuseErr
	}
	lease, reason, err := authorize(ctx, record, now)
	if err != nil {
		if !errors.Is(err, unified.ErrActionPolicyAuthorizationExpired) && !errors.Is(err, unified.ErrActionPolicyAuthorizationRevoked) {
			err = fmt.Errorf("%w: %v", unified.ErrActionPolicyAuthorizationInvalid, err)
		}
		failed, refuseErr := s.refusePolicyAdmission(store, orgID, record, actor, now, err)
		return failed, store, false, refuseErr
	}
	if strings.TrimSpace(lease.OrgID) != strings.TrimSpace(orgID) || lease.ApprovalPolicy != record.Plan.ApprovalPolicy || lease.AutoAuthorization == unified.AutoAuthorizeNever || lease.ApprovalPolicy == unified.ApprovalDryRun || lease.ApprovalPolicy == unified.ApprovalMultiFactor {
		failed, refuseErr := s.refusePolicyAdmission(store, orgID, record, actor, now, unified.ErrActionPolicyAuthorizationInvalid)
		return failed, store, false, refuseErr
	}
	if err := s.ValidateExecutionAvailable(ctx, orgID, record); err != nil {
		if unified.IsPermanentActionExecutionRefusal(err) {
			failed, refuseErr := s.refusePolicyAdmission(store, orgID, record, actor, now, err)
			return failed, store, false, refuseErr
		}
		return unified.ActionAuditRecord{}, store, false, &AvailabilityCheckError{Err: err}
	}
	started, approvedEvent, startEvent, err := unified.BeginPolicyActionExecution(record, unified.ActionApprovalRecord{Actor: actor, Reason: reason}, lease, now)
	if err != nil {
		failed, refuseErr := s.refusePolicyAdmission(store, orgID, record, actor, now, err)
		return failed, store, false, refuseErr
	}
	attempt, err := unified.NewActionDispatchAttempt(started.ID, now)
	if err != nil {
		return unified.ActionAuditRecord{}, store, false, err
	}
	if binder, ok := s.Executor.(DispatchBinder); ok {
		attempt, err = binder.BindActionDispatch(ctx, started, attempt)
		if err != nil {
			return unified.ActionAuditRecord{}, store, false, err
		}
	}
	if stopped, stopErr := s.emergencyStopped(orgID); stopErr != nil || stopped {
		reason := error(unified.ErrActionEmergencyStop)
		if stopErr != nil {
			reason = fmt.Errorf("%w: %v", unified.ErrActionPolicyAuthorizationInvalid, stopErr)
		}
		failed, refuseErr := s.refusePolicyAdmission(store, orgID, record, actor, now, reason)
		return failed, store, false, refuseErr
	}
	if err := store.RecordActionPolicyExecutionAdmission(started, approvedEvent, startEvent, attempt); err != nil {
		if errors.Is(err, unified.ErrActionAlreadyExecuting) || errors.Is(err, unified.ErrActionExecutionFinal) {
			current, ok, queryErr := store.GetActionAudit(actionID)
			if queryErr == nil && ok {
				return current, store, false, nil
			}
		}
		return unified.ActionAuditRecord{}, store, false, &PersistError{Op: "policy action execution start", Err: err}
	}
	s.publishTransition(orgID, started)
	return started, store, true, nil
}

func (s *Service) materializeExpiry(store Store, orgID string, record unified.ActionAuditRecord) (unified.ActionAuditRecord, error) {
	if record.State == unified.ActionStateExpired || record.State == unified.ActionStateExecuting || record.State == unified.ActionStateCompleted || record.State == unified.ActionStateFailed || record.State == unified.ActionStateRejected {
		return record, nil
	}
	now := s.now()
	if record.Plan.ExpiresAt.IsZero() || now.Before(record.Plan.ExpiresAt) {
		return record, nil
	}
	expired, event, err := unified.ExpireAction(record, "system:expiry", now)
	if err != nil {
		return unified.ActionAuditRecord{}, err
	}
	if err := store.RecordActionExpiry(expired, event); err != nil {
		current, found, queryErr := store.GetActionAudit(record.ID)
		if queryErr == nil && found {
			return current, nil
		}
		return unified.ActionAuditRecord{}, &PersistError{Op: "action expiry", Err: err}
	}
	s.publishTransition(orgID, expired)
	return expired, nil
}

// dispatchCommitted drives the durable dispatch attempt of an executing action.
// The bool reports whether this call won the claim and handed the action to
// the executor. It is false when the attempt belongs to another caller: a
// legacy row, a lost claim, or the reconciliation of a dispatch already sent.
func (s *Service) dispatchCommitted(ctx context.Context, orgID string, store Store, record unified.ActionAuditRecord, actor string) (unified.ActionAuditRecord, bool, error) {
	attempt, found, err := store.GetActionDispatchAttempt(record.ID)
	if err != nil {
		return unified.ActionAuditRecord{}, false, &QueryError{Op: "action dispatch attempt", Err: err}
	}
	if !found {
		// Legacy executing rows predate durable dispatch authority. They must
		// remain observable, but can never be readmitted or blindly resent.
		return record, false, nil
	}
	if attempt.State == unified.ActionDispatchReceiptPending || attempt.State == unified.ActionDispatchReceiptRecorded {
		reconciled, err := s.reconcileCommitted(ctx, orgID, store, record, attempt, actor)
		return reconciled, false, err
	}
	owner := fmt.Sprintf("action-lifecycle:%s:%d", attempt.ID, dispatchWorkerSequence.Add(1))
	attempt, claimed, err := store.ClaimActionDispatch(record.ID, owner, s.now(), 30*time.Second)
	if err != nil {
		return unified.ActionAuditRecord{}, false, &PersistError{Op: "action dispatch claim", Err: err}
	}
	if !claimed {
		return record, false, nil
	}
	// The last moment at which nothing has been sent. Recovery after a restart
	// comes through here too, with an action that was admitted before a stop.
	if stopped, err := s.emergencyStopped(orgID); err != nil {
		return unified.ActionAuditRecord{}, false, &PolicyCheckError{Err: err}
	} else if stopped {
		failed, err := s.refuseClaimedDispatch(orgID, store, record, actor)
		return failed, false, err
	}
	attempt, err = store.MarkActionDispatchStarted(attempt.ID, owner, s.now())
	if err != nil {
		return unified.ActionAuditRecord{}, false, &PersistError{Op: "action dispatch start", Err: err}
	}
	result, execErr := s.Executor.ExecuteAction(withDispatchAttempt(ctx, attempt), record)
	if execErr != nil {
		if result != nil {
			return record, true, fmt.Errorf("%w: executor returned both result and error", unified.ErrExecutorResultContract)
		}
		// A timeout, disconnect, cancellation, or generic executor error is not
		// proof that the transport answered. Preserve receipt_pending so a
		// reconciler can query by attempt ID without resending.
		return record, true, execErr
	}
	receipt := unified.ActionDispatchReceipt{
		AttemptID: attempt.ID, ActionID: record.ID, TransportRequestID: attempt.ID, ReceivedAt: s.now(),
	}
	completed, err := s.completeCorrelatedDispatch(orgID, store, record, receipt, result, actor)
	return completed, true, err
}

func (s *Service) reconcileCommitted(ctx context.Context, orgID string, store Store, record unified.ActionAuditRecord, attempt unified.ActionDispatchAttempt, actor string) (unified.ActionAuditRecord, error) {
	if _, bindingOwned := s.Executor.(DispatchBinder); bindingOwned && !attempt.HasOperationBinding() {
		return record, nil
	}
	reconciler, ok := s.Executor.(DispatchReconciler)
	if !ok {
		return record, nil
	}
	result, receipt, found, err := reconciler.ReconcileActionDispatch(ctx, record, attempt)
	if err != nil {
		if result != nil {
			return record, fmt.Errorf("%w: reconciler returned both result and error", unified.ErrExecutorResultContract)
		}
		return record, err
	}
	if !found {
		return record, err
	}
	if receipt.AttemptID == "" {
		receipt = unified.ActionDispatchReceipt{AttemptID: attempt.ID, ActionID: record.ID, TransportRequestID: attempt.ID, ReceivedAt: s.now()}
	}
	if receipt.AttemptID != attempt.ID || receipt.ActionID != record.ID {
		return unified.ActionAuditRecord{}, unified.ErrActionDispatchReceiptConflict
	}
	return s.completeCorrelatedDispatch(orgID, store, record, receipt, result, actor)
}

func (s *Service) completeCorrelatedDispatch(orgID string, store Store, record unified.ActionAuditRecord, receipt unified.ActionDispatchReceipt, result *unified.ExecutionResult, actor string) (unified.ActionAuditRecord, error) {
	completed, doneEvent, err := unified.CompleteActionExecution(record, result, actor, s.now())
	if err != nil {
		return unified.ActionAuditRecord{}, err
	}
	if err := store.RecordActionDispatchCompletion(receipt, completed, doneEvent); err != nil {
		if errors.Is(err, unified.ErrActionExecutionFinal) {
			if current, found, queryErr := store.GetActionAudit(record.ID); queryErr == nil && found {
				return current, nil
			}
		}
		return unified.ActionAuditRecord{}, &PersistError{Op: "correlated action dispatch completion", Err: err}
	}
	s.publishTransition(orgID, completed)
	s.publishCompleted(orgID, completed)
	truth := unified.CanonicalActionResultV2(completed)
	verificationOutcome := string(truth.Verification.Status)
	if truth.Verification.Status == unified.ActionVerificationInconclusive &&
		strings.Contains(strings.ToLower(truth.Verification.ReasonCode), "timeout") {
		verificationOutcome = "timed_out"
	}
	operationaltrust.GetMetrics().ObserveActionVerification(
		verificationOutcome,
	)
	return completed, nil
}

// RecordDispatchReceipt persists a late authenticated callback correlation.
// It does not infer or mutate terminal execution truth.
func (s *Service) RecordDispatchReceipt(orgID string, receipt unified.ActionDispatchReceipt) (unified.ActionDispatchAttempt, error) {
	store, err := s.store(orgID)
	if err != nil {
		return unified.ActionDispatchAttempt{}, err
	}
	attempt, err := store.RecordActionDispatchReceipt(receipt)
	if err != nil {
		return unified.ActionDispatchAttempt{}, &PersistError{Op: "late action dispatch receipt", Err: err}
	}
	return attempt, nil
}

// StrandedDispatchResult is the durable inconclusive truth for a committed
// dispatch whose agent can no longer produce completion evidence: the receipt
// was interrupted by an agent restart, was compacted away, or never existed
// and never arrived inside the bounded wait. The mutation may or may not have
// taken effect, so execution and verification are both inconclusive with no
// evidence; the audit row becomes failed rather than staying executing
// forever. Reconcilers use it to terminalize; it is never success truth.
func StrandedDispatchResult(reasonCode, summary string, rollbackAvailable bool) *unified.ExecutionResult {
	return unified.ExecutorContractViolationResult(reasonCode, summary, rollbackAvailable)
}

// ForceFailReasonCode is the canonical execution reason code recorded when an
// operator terminalizes a wedged action through the explicit override.
const ForceFailReasonCode = "operator_force_failed"

// ErrActionForceFailNotExecuting reports that the requested override target is
// not a dispatched, non-terminal action. Terminal rows unwrap to
// unified.ErrActionExecutionFinal instead so callers reuse the existing
// already-final transport mapping.
var ErrActionForceFailNotExecuting = fmt.Errorf("%w: only a dispatched action can be force-failed", unified.ErrActionNotExecuting)

// ForceFail is the operator escape hatch for an action wedged in executing:
// the agent never returned completion evidence and reconciliation cannot
// manufacture it. It records terminal inconclusive truth (the mutation may
// have taken effect) attributed to the operator, so the row leaves the
// executing state with a full audit trail instead of being edited out of band.
// It refuses terminal actions and never touches the transport.
func (s *Service) ForceFail(orgID, actionID, actor, reason string) (unified.ActionAuditRecord, error) {
	actionID = strings.TrimSpace(actionID)
	store, err := s.store(orgID)
	if err != nil {
		return unified.ActionAuditRecord{}, err
	}
	record, found, err := store.GetActionAudit(actionID)
	if err != nil {
		return unified.ActionAuditRecord{}, &QueryError{Op: "action audit", Err: err}
	}
	if !found {
		return unified.ActionAuditRecord{}, &ActionNotFoundError{ActionID: actionID}
	}
	switch record.State {
	case unified.ActionStateExecuting:
	case unified.ActionStateCompleted, unified.ActionStateFailed, unified.ActionStateRejected, unified.ActionStateExpired:
		return record, unified.ErrActionExecutionFinal
	default:
		return record, ErrActionForceFailNotExecuting
	}
	actor = strings.TrimSpace(actor)
	if actor == "" {
		actor = "api:authenticated"
	}
	summary := "Operator force-failed this action after it was left executing without agent completion evidence. Pulse cannot confirm whether the operation took effect; verify the resource directly before retrying."
	if reason = strings.TrimSpace(reason); reason != "" {
		summary += " Operator reason: " + reason
	}
	result := StrandedDispatchResult(ForceFailReasonCode, summary, record.Plan.RollbackAvailable)
	failed, doneEvent, err := unified.CompleteActionExecution(record, result, actor, s.now())
	if err != nil {
		return unified.ActionAuditRecord{}, err
	}
	if err := store.RecordActionExecutionResult(failed, doneEvent); err != nil {
		if errors.Is(err, unified.ErrActionNotExecuting) || errors.Is(err, unified.ErrActionExecutionFinal) {
			if current, ok, queryErr := store.GetActionAudit(actionID); queryErr == nil && ok {
				return current, unified.ErrActionExecutionFinal
			}
		}
		return unified.ActionAuditRecord{}, &PersistError{Op: "action force fail", Err: err}
	}
	s.publishTransition(orgID, failed)
	s.publishCompleted(orgID, failed)
	return failed, nil
}

// RecoverExecutingActions drives restart recovery without blind re-execution.
// Queued or pre-send expired claims may dispatch once; post-start attempts are
// reconciled by durable attempt identity only.
func (s *Service) RecoverExecutingActions(ctx context.Context, orgID, actor string, limit int) ([]unified.ActionAuditRecord, error) {
	store, err := s.store(orgID)
	if err != nil {
		return nil, err
	}
	records, err := store.GetActionAuditsByStates([]unified.ActionState{unified.ActionStateExecuting}, limit)
	if err != nil {
		return nil, &QueryError{Op: "executing action recovery", Err: err}
	}
	recovered := make([]unified.ActionAuditRecord, 0, len(records))
	for _, record := range records {
		current, _, recoverErr := s.dispatchCommitted(ctx, orgID, store, record, actor)
		if recoverErr != nil {
			log.Warn().Err(recoverErr).Str("org_id", orgID).Str("action_id", record.ID).Str("actor", actor).Msg("Executing-action recovery could not reconcile action")
			continue
		}
		recovered = append(recovered, current)
	}
	return recovered, nil
}

func (s *Service) emergencyStopped(orgID string) (bool, error) {
	if s == nil || s.EmergencyStop == nil {
		return false, nil
	}
	return s.EmergencyStop(orgID)
}

// refuseClaimedDispatch ends an admitted action that has not been sent. The
// caller holds its dispatch claim, so nobody else can send it.
func (s *Service) refuseClaimedDispatch(orgID string, store Store, record unified.ActionAuditRecord, actor string) (unified.ActionAuditRecord, error) {
	failed, event, err := unified.RefuseActionExecution(record, unified.ErrActionEmergencyStop, actor, s.now())
	if err != nil {
		return unified.ActionAuditRecord{}, err
	}
	if err := store.RecordActionExecutionResult(failed, event); err != nil {
		return unified.ActionAuditRecord{}, &PersistError{Op: "stopped action dispatch", Err: err}
	}
	s.publishTransition(orgID, failed)
	s.publishCompleted(orgID, failed)
	return failed, unified.ErrActionEmergencyStop
}

func (s *Service) refusePolicyAdmission(store Store, orgID string, record unified.ActionAuditRecord, actor string, now time.Time, reason error) (unified.ActionAuditRecord, error) {
	failed, persistErr := RecordRefusedExecution(store, record, actor, now, reason)
	if persistErr != nil {
		return unified.ActionAuditRecord{}, &PersistError{Op: "policy admission refusal", Err: persistErr}
	}
	s.publishTransition(orgID, failed)
	s.publishCompleted(orgID, failed)
	return failed, reason
}

// ValidatePlanFresh replans the persisted request against the live
// resource contract and refuses execution when the action identity, plan
// hash, resource version, or capability policy no longer match. Execute
// runs it before every dispatch; brokers may also call it as a standalone
// preflight before requesting a decision.
func (s *Service) ValidatePlanFresh(orgID string, record unified.ActionAuditRecord) error {
	normalized, err := unified.NormalizeActionAuditRecord(record)
	if err != nil {
		return fmt.Errorf("%w: %v", unified.ErrActionPlanDrift, err)
	}
	registry, err := s.registry(orgID)
	if err != nil {
		return err
	}
	resource, ok := registry.Get(normalized.Request.ResourceID)
	if !ok || resource == nil {
		return fmt.Errorf("%w: resource %q is no longer present", unified.ErrActionPlanDrift, normalized.Request.ResourceID)
	}
	additionalFactors := append([]unified.ActionPolicyAuthorityFactor(nil), normalized.Plan.PolicyDecision.Authorities...)
	if len(additionalFactors) > 0 && additionalFactors[0].Kind == unified.ActionPolicyAuthorityCapability {
		additionalFactors = additionalFactors[1:]
	}
	currentPlan, err := (actionplanner.Planner{Now: func() time.Time {
		return normalized.Plan.PlannedAt
	}}).PlanWithPolicyFactors(normalized.Request, *resource, normalized.Plan.ApprovalRequirement, additionalFactors)
	if err != nil {
		return fmt.Errorf("%w: %v", unified.ErrActionPlanDrift, err)
	}
	if currentPlan.ActionID != normalized.Plan.ActionID {
		return fmt.Errorf("%w: action identity changed", unified.ErrActionPlanDrift)
	}
	if currentPlan.PlanHash != normalized.Plan.PlanHash {
		return fmt.Errorf("%w: plan hash changed", unified.ErrActionPlanDrift)
	}
	if currentPlan.ResourceVersion != normalized.Plan.ResourceVersion {
		return fmt.Errorf("%w: resource version changed", unified.ErrActionPlanDrift)
	}
	if currentPlan.PolicyVersion != normalized.Plan.PolicyVersion {
		return fmt.Errorf("%w: capability policy changed", unified.ErrActionPlanDrift)
	}
	return nil
}

const (
	actionAvailabilityReasonCodeMaxRunes = 128
	actionAvailabilityReasonMaxRunes     = 512
)

// ValidateExecutionAvailable resolves the current canonical resource and asks
// the optional executor-owned readiness checker immediately before admission.
// An absent checker or an empty readiness result preserves compatibility.
func (s *Service) ValidateExecutionAvailable(ctx context.Context, orgID string, record unified.ActionAuditRecord) error {
	return s.validateExecutionAvailable(ctx, orgID, record, true)
}

func (s *Service) validateExecutionAvailable(ctx context.Context, orgID string, record unified.ActionAuditRecord, liveCheck bool) error {
	availability, hasAvailability := s.Executor.(AvailabilityChecker)
	feasibility, hasFeasibility := s.Executor.(FeasibilityChecker)
	hasFeasibility = hasFeasibility && liveCheck
	if !hasAvailability && !hasFeasibility {
		return nil
	}
	normalized, err := unified.NormalizeActionAuditRecord(record)
	if err != nil {
		return fmt.Errorf("%w: %v", unified.ErrActionPlanDrift, err)
	}
	registry, err := s.registry(orgID)
	if err != nil {
		return err
	}
	resource, ok := registry.Get(normalized.Request.ResourceID)
	if !ok || resource == nil {
		return fmt.Errorf("%w: resource %q is no longer present", unified.ErrActionPlanDrift, normalized.Request.ResourceID)
	}
	readiness := unified.ResourceActionReadiness{}
	if hasAvailability {
		readiness = availability.CheckActionAvailable(ctx, normalized.Request, *resource)
	}
	readiness.Name = strings.TrimSpace(readiness.Name)
	readiness.ReasonCode = boundedActionAvailabilityText(readiness.ReasonCode, actionAvailabilityReasonCodeMaxRunes)
	readiness.Reason = boundedActionAvailabilityText(readiness.Reason, actionAvailabilityReasonMaxRunes)
	if readiness.Name != "" && !readiness.Available {
		return &AvailabilityRefusedError{
			ResourceID: normalized.Request.ResourceID, CapabilityName: normalized.Request.CapabilityName, Readiness: readiness,
		}
	}
	if hasFeasibility {
		readiness = feasibility.CheckActionFeasible(ctx, normalized.ID, normalized.Request, *resource)
		readiness.Name = strings.TrimSpace(readiness.Name)
		readiness.ReasonCode = boundedActionAvailabilityText(readiness.ReasonCode, actionAvailabilityReasonCodeMaxRunes)
		readiness.Reason = boundedActionAvailabilityText(readiness.Reason, actionAvailabilityReasonMaxRunes)
		if readiness.Name != "" && !readiness.Available {
			return &AvailabilityRefusedError{
				ResourceID: normalized.Request.ResourceID, CapabilityName: normalized.Request.CapabilityName, Readiness: readiness,
			}
		}
	}
	return nil
}

func boundedActionAvailabilityText(value string, maxRunes int) string {
	value = strings.TrimSpace(value)
	runes := []rune(value)
	if maxRunes <= 0 || len(runes) <= maxRunes {
		return value
	}
	return strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
}

// validateExecutionPolicy enforces operator-set per-resource policy at the
// dispatch decision point, including explicit locks and retired lifecycle.
func validateExecutionPolicy(store Store, record unified.ActionAuditRecord) error {
	if store == nil {
		return errors.New("action audit store unavailable")
	}
	normalized, err := unified.NormalizeActionAuditRecord(record)
	if err != nil {
		return err
	}
	state, found, err := store.GetResourceOperatorState(normalized.Request.ResourceID)
	if err != nil || !found {
		return err
	}
	if state.BlocksRemediation() {
		return unified.ErrResourceRemediationLocked
	}
	return nil
}

// RecordRefusedExecution persists a refused-before-dispatch execution as a
// terminal failed audit record with its lifecycle event so refusals are
// never silently dropped from the action history.
func RecordRefusedExecution(store Store, record unified.ActionAuditRecord, actor string, now time.Time, reason error) (unified.ActionAuditRecord, error) {
	failed, event, err := unified.RefuseActionExecution(record, reason, actor, now)
	if err != nil {
		return unified.ActionAuditRecord{}, err
	}
	if store == nil {
		return unified.ActionAuditRecord{}, errors.New("action audit store unavailable")
	}
	if err := store.RecordActionExecutionRefusal(failed, event); err != nil {
		return unified.ActionAuditRecord{}, err
	}
	return failed, nil
}

func (s *Service) publishCompleted(orgID string, record unified.ActionAuditRecord) {
	if s == nil || s.OnActionCompleted == nil {
		return
	}
	if record.State != unified.ActionStateCompleted && record.State != unified.ActionStateFailed {
		return
	}
	s.OnActionCompleted(orgID, record)
}

// publishTransition notifies the persisted-state subscriber. Callers invoke
// it only after the corresponding store write succeeded.
func (s *Service) publishTransition(orgID string, record unified.ActionAuditRecord) {
	if s == nil || s.OnActionTransition == nil {
		return
	}
	s.OnActionTransition(orgID, record)
}
