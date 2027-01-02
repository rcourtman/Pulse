package approval

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rs/zerolog/log"
)

// ApprovalStatus represents the state of an approval request.
type ApprovalStatus string

const (
	StatusPending  ApprovalStatus = "pending"
	StatusApproved ApprovalStatus = "approved"
	StatusDenied   ApprovalStatus = "denied"
	StatusExpired  ApprovalStatus = "expired"
)

const (
	DefaultOrgID = "default"

	// RequesterPulseAssistant identifies approvals proposed from the interactive
	// Assistant control surface.
	RequesterPulseAssistant = "pulse_assistant"
	// RequesterPulsePatrol identifies approvals produced by Patrol's structured
	// investigation loop.
	RequesterPulsePatrol = "pulse_patrol"
)

// RiskLevel indicates the potential impact of a command.
type RiskLevel string

const (
	RiskLow    RiskLevel = "low"
	RiskMedium RiskLevel = "medium"
	RiskHigh   RiskLevel = "high"
)

// ContextConfidenceLevel describes how strong the resolved action context is
// before a user approves execution.
type ContextConfidenceLevel string

const (
	ContextConfidenceVerified ContextConfidenceLevel = "verified"
	ContextConfidencePartial  ContextConfidenceLevel = "partial"
	ContextConfidenceInferred ContextConfidenceLevel = "inferred"
	ContextConfidenceUnknown  ContextConfidenceLevel = "unknown"
)

// ContextConfidence captures the evidence Pulse Assistant used to bind an
// approval to a concrete target. It is persisted with the approval so the
// same context can be shown in chat and later audit views.
type ContextConfidence struct {
	Level    ContextConfidenceLevel `json:"level,omitempty"`
	Summary  string                 `json:"summary,omitempty"`
	Evidence []string               `json:"evidence,omitempty"`
}

// ActionPreflight is the unified action-governance preflight readout re-exported
// here so existing approval API payloads keep their package-level type.
type ActionPreflight = unifiedresources.ActionPreflight

// ApprovalRequest represents a pending command awaiting user approval.
type ApprovalRequest struct {
	ID          string         `json:"id"`
	OrgID       string         `json:"orgId,omitempty"` // Tenant/org scope for multi-tenant isolation
	ExecutionID string         `json:"executionId"`     // Groups related approvals
	ToolID      string         `json:"toolId"`          // From LLM tool call
	Command     string         `json:"command"`
	TargetType  string         `json:"targetType"` // agent, container, vm, node
	TargetID    string         `json:"targetId"`
	TargetName  string         `json:"targetName"`
	Context     string         `json:"context"` // Why AI wants to run this
	RequestedBy string         `json:"requestedBy,omitempty"`
	RiskLevel   RiskLevel      `json:"riskLevel"` // low, medium, high
	Status      ApprovalStatus `json:"status"`
	RequestedAt time.Time      `json:"requestedAt"`
	ExpiresAt   time.Time      `json:"expiresAt"`
	DecidedAt   *time.Time     `json:"decidedAt,omitempty"`
	DecidedBy   string         `json:"decidedBy,omitempty"`
	DenyReason  string         `json:"denyReason,omitempty"`
	// CommandHash is a SHA256 hash of command+targetType+targetID for replay protection
	CommandHash string `json:"commandHash,omitempty"`
	// Consumed marks whether this approval has been used (single-use protection)
	Consumed bool `json:"consumed,omitempty"`
	// Plan is the governed action plan the user approved or denied.
	Plan *unifiedresources.ActionPlan `json:"plan,omitempty"`
	// ContextConfidence records how strongly the action target was resolved.
	ContextConfidence *ContextConfidence `json:"contextConfidence,omitempty"`
	// Preflight records the pre-execution dry-run boundary and safety checks.
	Preflight *ActionPreflight `json:"preflight,omitempty"`
}

// NormalizeOrgID normalizes tenant IDs used in approval records.
func NormalizeOrgID(orgID string) string {
	normalized := strings.TrimSpace(orgID)
	if normalized == "" {
		return DefaultOrgID
	}
	return normalized
}

// BelongsToOrg returns true when an approval request belongs to the provided org.
// Legacy approvals without OrgID are treated as default-org only.
func BelongsToOrg(req *ApprovalRequest, orgID string) bool {
	if req == nil {
		return false
	}
	requestOrg := strings.TrimSpace(req.OrgID)
	normalizedOrg := NormalizeOrgID(orgID)
	if requestOrg == "" {
		return normalizedOrg == DefaultOrgID
	}
	return requestOrg == normalizedOrg
}

// RequesterForRequest returns the canonical producer identity for an approval.
func RequesterForRequest(req *ApprovalRequest) string {
	if req == nil {
		return RequesterPulseAssistant
	}
	if requester := strings.TrimSpace(req.RequestedBy); requester != "" {
		return requester
	}
	if strings.TrimSpace(req.ToolID) == "investigation_fix" ||
		strings.TrimSpace(req.TargetType) == "investigation" {
		return RequesterPulsePatrol
	}
	return RequesterPulseAssistant
}

// ExecutionState stores the AI conversation state for resumption after approval.
type ExecutionState struct {
	ID              string                   `json:"id"`
	OriginalRequest map[string]interface{}   `json:"originalRequest"` // Serialized ExecuteRequest
	Messages        []map[string]interface{} `json:"messages"`        // Conversation history
	PendingToolCall map[string]interface{}   `json:"pendingToolCall"` // Tool call awaiting approval
	CreatedAt       time.Time                `json:"createdAt"`
	ExpiresAt       time.Time                `json:"expiresAt"`
}

func emptyExecutionState() *ExecutionState {
	state := &ExecutionState{}
	state.normalizeCollections()
	return state
}

func (s *ExecutionState) normalizeCollections() {
	if s == nil {
		return
	}
	if s.OriginalRequest == nil {
		s.OriginalRequest = map[string]interface{}{}
	}
	if s.Messages == nil {
		s.Messages = []map[string]interface{}{}
	}
	if s.PendingToolCall == nil {
		s.PendingToolCall = map[string]interface{}{}
	}
}

// Store manages approval requests and execution states.
type Store struct {
	// Serialize each snapshot through publication so an older save cannot
	// overwrite a newer decision. Acquire before mu, never while holding mu.
	saveMu         sync.Mutex
	mu             sync.RWMutex
	approvals      map[string]*ApprovalRequest
	executions     map[string]*ExecutionState
	dataDir        string
	defaultTimeout time.Duration
	maxApprovals   int
	persist        bool
	saveTimer      *time.Timer
	savePending    bool
	// onApprovalCreated fires after a successful CreateApproval, with
	// the approval already in StatusPending. Wired by the API layer
	// at startup so the agent SSE stream can publish approval.pending
	// events. nil is safe — the callback is fire-and-forget. Callers
	// must not block on it; the store dispatches it on its own
	// goroutine to keep the approval hot path off any consumer's
	// slowness.
	onApprovalCreated func(*ApprovalRequest)
}

// SetOnApprovalCreated installs a fire-and-forget callback that
// runs after CreateApproval places the approval in StatusPending.
// Pass nil to disable. Used by the API layer to bridge approval
// creation into the agent event stream without coupling the
// approval store to the api package.
func (s *Store) SetOnApprovalCreated(cb func(*ApprovalRequest)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onApprovalCreated = cb
}

// StoreConfig configures the approval store.
type StoreConfig struct {
	DataDir        string
	DefaultTimeout time.Duration // Default 5 minutes
	MaxApprovals   int           // Maximum pending approvals (default 100)
	// DisablePersistence skips load/save for in-memory use (tests, ephemeral flows).
	DisablePersistence bool
}

// NewStore creates a new approval store.
func NewStore(cfg StoreConfig) (*Store, error) {
	if cfg.DataDir == "" {
		return nil, fmt.Errorf("data directory is required")
	}

	if cfg.DefaultTimeout <= 0 {
		cfg.DefaultTimeout = 5 * time.Minute
	}

	if cfg.MaxApprovals <= 0 {
		cfg.MaxApprovals = 100
	}

	s := &Store{
		approvals:      make(map[string]*ApprovalRequest),
		executions:     make(map[string]*ExecutionState),
		dataDir:        cfg.DataDir,
		defaultTimeout: cfg.DefaultTimeout,
		maxApprovals:   cfg.MaxApprovals,
		persist:        !cfg.DisablePersistence,
	}

	// Load existing data
	if s.persist {
		if err := s.load(); err != nil {
			return nil, fmt.Errorf("load approval data: %w", err)
		}
	}

	// Note: Call StartCleanup(ctx) after creating the store to begin cleanup goroutine

	return s, nil
}

// CreateApproval creates a new approval request.
func (s *Store) CreateApproval(req *ApprovalRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Check capacity
	pendingCount := 0
	for _, a := range s.approvals {
		if a.Status == StatusPending {
			pendingCount++
		}
	}
	if pendingCount >= s.maxApprovals {
		return fmt.Errorf("maximum pending approvals (%d) reached", s.maxApprovals)
	}

	// Generate ID if not set
	if req.ID == "" {
		req.ID = uuid.New().String()
	}

	// Set defaults
	req.OrgID = strings.TrimSpace(req.OrgID)
	req.TargetType = normalizeApprovalTargetType(req.TargetType)
	if isUnsupportedApprovalTargetType(req.TargetType) {
		return fmt.Errorf("unsupported targetType %q", req.TargetType)
	}
	req.Status = StatusPending
	req.RequestedAt = time.Now()
	if req.ExpiresAt.IsZero() {
		req.ExpiresAt = req.RequestedAt.Add(s.defaultTimeout)
	}
	req.RequestedBy = RequesterForRequest(req)
	if req.Plan != nil {
		if strings.TrimSpace(req.Plan.ActionID) == "" {
			req.Plan.ActionID = uuid.New().String()
		}
		if strings.TrimSpace(req.Plan.RequestID) == "" {
			req.Plan.RequestID = req.ID
		}
		if req.Plan.PlannedAt.IsZero() {
			req.Plan.PlannedAt = req.RequestedAt.UTC()
		}
		if req.Plan.ExpiresAt.IsZero() {
			req.Plan.ExpiresAt = req.ExpiresAt.UTC()
		}
		if req.Plan.ApprovalPolicy == "" && req.Plan.RequiresApproval {
			req.Plan.ApprovalPolicy = unifiedresources.ApprovalAdmin
		}
		if req.Plan.Preflight == nil && req.Preflight != nil {
			req.Plan.Preflight = req.Preflight
		}
		if req.Preflight == nil && req.Plan.Preflight != nil {
			req.Preflight = req.Plan.Preflight
		}
		req.Plan.Preflight = unifiedresources.NormalizeActionPreflight(req.Plan.Preflight, unifiedresources.ActionRequest{
			RequestID:      req.Plan.RequestID,
			ResourceID:     approvalResourceID(req.TargetType, req.TargetID, req.TargetName),
			CapabilityName: approvalCapabilityName(req.TargetType),
			Reason:         req.Context,
			RequestedBy:    RequesterForRequest(req),
		}, *req.Plan)
		req.Preflight = req.Plan.Preflight
	}

	// Assess risk if not set
	if req.RiskLevel == "" {
		req.RiskLevel = AssessRiskLevel(req.Command, req.TargetType)
	}

	// Compute command hash for replay protection if not already set
	if req.CommandHash == "" {
		req.CommandHash = ComputeCommandHash(req.Command, req.TargetType, req.TargetID)
	}

	// Keep filling in the caller's generated fields, but do not retain caller
	// ownership of the decision or its nested action context.
	s.approvals[req.ID] = snapshotApproval(req)

	// Persist asynchronously
	s.saveAsync()

	log.Info().
		Str("id", req.ID).
		Str("command", truncateCommand(req.Command, 50)).
		Str("risk", string(req.RiskLevel)).
		Msg("Created approval request")

	// Fire the post-create callback on its own goroutine. The
	// approval is already in the store at this point, so the callback
	// is fire-and-forget — a panic or stall on the consumer side
	// must not back up the approval hot path. Spawning a goroutine
	// also avoids any chance of the consumer reentering the store
	// under our held write lock.
	if cb := s.onApprovalCreated; cb != nil {
		// Callback consumers own their complete snapshot, including plan and
		// preflight slices; neither the store nor the creator shares it.
		go cb(snapshotApproval(req))
	}

	return nil
}

// GetApproval returns an approval request by ID.
func (s *Store) GetApproval(id string) (*ApprovalRequest, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	req, ok := s.approvals[id]
	if !ok {
		return nil, false
	}

	result := snapshotApproval(req)
	// Check expiration
	if result.Status == StatusPending && time.Now().After(result.ExpiresAt) {
		// Don't modify here, let cleanup handle it
		result.Status = StatusExpired
	}

	return result, true
}

// GetPendingApprovals returns all pending approval requests.
func (s *Store) GetPendingApprovals() []*ApprovalRequest {
	s.mu.RLock()
	defer s.mu.RUnlock()

	now := time.Now()
	pending := make([]*ApprovalRequest, 0)

	for _, req := range s.approvals {
		if req.Status == StatusPending && now.Before(req.ExpiresAt) {
			pending = append(pending, snapshotApproval(req))
		}
	}
	sortPendingApprovals(pending)

	return pending
}

// GetPendingApprovalsForOrg returns all pending approvals visible to an org.
func (s *Store) GetPendingApprovalsForOrg(orgID string) []*ApprovalRequest {
	s.mu.RLock()
	defer s.mu.RUnlock()

	now := time.Now()
	pending := make([]*ApprovalRequest, 0)

	for _, req := range s.approvals {
		if !BelongsToOrg(req, orgID) {
			continue
		}
		if req.Status == StatusPending && now.Before(req.ExpiresAt) {
			pending = append(pending, snapshotApproval(req))
		}
	}
	sortPendingApprovals(pending)

	return pending
}

func sortPendingApprovals(approvals []*ApprovalRequest) {
	sort.SliceStable(approvals, func(i, j int) bool {
		return pendingApprovalLess(approvals[i], approvals[j])
	})
}

func pendingApprovalLess(a, b *ApprovalRequest) bool {
	if a == nil || b == nil {
		return b != nil
	}
	if !a.ExpiresAt.Equal(b.ExpiresAt) {
		return a.ExpiresAt.Before(b.ExpiresAt)
	}
	if aRisk, bRisk := approvalRiskRank(a.RiskLevel), approvalRiskRank(b.RiskLevel); aRisk != bRisk {
		return aRisk < bRisk
	}
	if !a.RequestedAt.Equal(b.RequestedAt) {
		return a.RequestedAt.Before(b.RequestedAt)
	}
	return strings.TrimSpace(a.ID) < strings.TrimSpace(b.ID)
}

func approvalRiskRank(risk RiskLevel) int {
	switch strings.ToLower(strings.TrimSpace(string(risk))) {
	case "critical":
		return 0
	case string(RiskHigh):
		return 1
	case string(RiskMedium):
		return 2
	case string(RiskLow):
		return 3
	default:
		return 4
	}
}

// GetApprovalsByExecution returns all approvals for an execution ID.
func (s *Store) GetApprovalsByExecution(executionID string) []*ApprovalRequest {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var results []*ApprovalRequest
	for _, req := range s.approvals {
		if req.ExecutionID == executionID {
			results = append(results, snapshotApproval(req))
		}
	}

	return results
}

// Approve marks an approval request as approved.
func (s *Store) Approve(id, username string) (*ApprovalRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	req, ok := s.approvals[id]
	if !ok {
		return nil, fmt.Errorf("approval request not found: %s", id)
	}

	// Idempotent: if already approved, return success (handles double-clicks, race conditions)
	if req.Status == StatusApproved {
		return snapshotApproval(req), nil
	}

	if req.Status != StatusPending {
		return nil, fmt.Errorf("approval request is not pending (status: %s)", req.Status)
	}

	if time.Now().After(req.ExpiresAt) {
		req.Status = StatusExpired
		s.saveAsync()
		return nil, fmt.Errorf("approval request %s has expired (expires_at: %v)", id, req.ExpiresAt)
	}

	now := time.Now()
	req.Status = StatusApproved
	req.DecidedAt = &now
	req.DecidedBy = username

	s.saveAsync()

	log.Info().
		Str("id", id).
		Str("by", username).
		Str("command", truncateCommand(req.Command, 50)).
		Msg("Approval request approved")

	return snapshotApproval(req), nil
}

// Deny marks an approval request as denied.
func (s *Store) Deny(id, username, reason string) (*ApprovalRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	req, ok := s.approvals[id]
	if !ok {
		return nil, fmt.Errorf("approval request not found: %s", id)
	}

	if req.Status != StatusPending {
		return nil, fmt.Errorf("approval request is not pending (status: %s)", req.Status)
	}

	now := time.Now()
	req.Status = StatusDenied
	req.DecidedAt = &now
	req.DecidedBy = username
	req.DenyReason = reason

	s.saveAsync()

	log.Info().
		Str("id", id).
		Str("by", username).
		Str("reason", reason).
		Msg("Approval request denied")

	return snapshotApproval(req), nil
}

// ConsumeApproval validates and consumes an approval for a specific command.
// A persistent store must publish consumption before returning authority to
// dispatch. A failed publication leaves the local decision spent, but returns
// no authority; callers must not retry the command on a persistence error.
func (s *Store) ConsumeApproval(id, command, targetType, targetID string) (*ApprovalRequest, error) {
	// Use the same lock order as save. Otherwise an older asynchronous snapshot
	// could publish after this barrier and revive the saved approval.
	s.saveMu.Lock()
	defer s.saveMu.Unlock()

	s.mu.Lock()
	req, err := s.consumeApprovalLocked(id, command, targetType, targetID)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	var data []byte
	if s.persist {
		data, err = s.marshalApprovalsLocked()
	}
	s.mu.Unlock()

	// Keep filesystem I/O off the decision/read lock. The spent local decision
	// prevents another consumer while publication runs or after it fails.
	if s.persist && err == nil {
		err = writeStoreFile(s.approvalsFile(), data)
	}
	if err != nil {
		log.Error().Err(err).Str("id", id).
			Msg("failed to persist approval consumption; command not authorized")
		// Do not expose filesystem paths or saved context to command callers.
		return nil, errors.New("approval consumption could not be saved; command not authorized")
	}
	if time.Now().After(req.ExpiresAt) {
		return nil, fmt.Errorf("approval request %s expired while consumption was being saved", id)
	}
	log.Info().Str("id", id).Str("command", truncateCommand(command, 50)).
		Msg("Approval consumed successfully")
	return req, nil
}

// consumeApprovalLocked changes only the store-owned in-memory decision.
// The caller holds mu and owns its publication barrier.
func (s *Store) consumeApprovalLocked(id, command, targetType, targetID string) (*ApprovalRequest, error) {
	req, ok := s.approvals[id]
	if !ok {
		return nil, fmt.Errorf("approval request not found: %s", id)
	}

	if req.Status != StatusApproved {
		return nil, fmt.Errorf("approval request is not approved (status: %s)", req.Status)
	}

	if req.Consumed {
		return nil, fmt.Errorf("approval request %s has already been consumed", id)
	}

	if time.Now().After(req.ExpiresAt) {
		req.Status = StatusExpired
		s.saveAsync()
		return nil, fmt.Errorf("approval request %s has expired (expires_at: %v)", id, req.ExpiresAt)
	}

	// Verify command hash matches
	targetType = normalizeApprovalTargetType(targetType)
	if isUnsupportedApprovalTargetType(targetType) {
		return nil, fmt.Errorf("unsupported targetType %q", targetType)
	}
	expectedHash := ComputeCommandHash(command, targetType, targetID)
	approvedHash := req.CommandHash
	if approvedHash == "" {
		// Legacy approvals created before CommandHash existed are still bound to their
		// original command+target tuple by deriving the canonical hash on consume.
		approvedHash = ComputeCommandHash(req.Command, normalizeApprovalTargetType(req.TargetType), req.TargetID)
	}
	if approvedHash != expectedHash {
		log.Warn().
			Str("id", id).
			Str("expected_hash", approvedHash).
			Str("actual_hash", expectedHash).
			Msg("Approval command hash mismatch - possible replay attack")
		return nil, fmt.Errorf("approval command mismatch - this approval is for a different command/target")
	}
	// Backfill missing hash for legacy approvals once validated.
	if req.CommandHash == "" {
		req.CommandHash = approvedHash
	}

	// Keep the decision spent even if its subsequent publication fails. No
	// command authority is returned until that publication succeeds.
	req.Consumed = true
	return snapshotApproval(req), nil
}

// snapshotApproval detaches all mutable action context as well as decision
// fields. Call with mu held when req belongs to the store. Do not JSON-roundtrip:
// policy provenance has a custom marshaler and hashes distinguish nil/empty
// authority slices. Preserve shared preflight identity within a single request.
func snapshotApproval(req *ApprovalRequest) *ApprovalRequest {
	if req == nil {
		return nil
	}
	result := *req
	if req.DecidedAt != nil {
		decidedAt := *req.DecidedAt
		result.DecidedAt = &decidedAt
	}
	if req.ContextConfidence != nil {
		confidence := *req.ContextConfidence
		confidence.Evidence = slices.Clone(confidence.Evidence)
		result.ContextConfidence = &confidence
	}
	result.Preflight = snapshotPreflight(req.Preflight)
	if req.Plan != nil {
		plan := *req.Plan
		plan.PredictedBlastRadius = slices.Clone(plan.PredictedBlastRadius)
		plan.PolicyDecision.Authorities = slices.Clone(plan.PolicyDecision.Authorities)
		for i := range plan.PolicyDecision.Authorities {
			factor := &plan.PolicyDecision.Authorities[i]
			factor.ReasonCodes = slices.Clone(factor.ReasonCodes)
		}
		if req.Plan.Preflight == req.Preflight {
			plan.Preflight = result.Preflight
		} else {
			plan.Preflight = snapshotPreflight(req.Plan.Preflight)
		}
		result.Plan = &plan
	}
	return &result
}

func snapshotPreflight(preflight *ActionPreflight) *ActionPreflight {
	if preflight == nil {
		return nil
	}
	result := *preflight
	result.SafetyChecks = slices.Clone(result.SafetyChecks)
	result.VerificationSteps = slices.Clone(result.VerificationSteps)
	return &result
}

// StoreExecution saves an execution state for later resumption.
func (s *Store) StoreExecution(state *ExecutionState) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if state == nil {
		return fmt.Errorf("execution state is required")
	}
	if state.ID == "" {
		return fmt.Errorf("execution ID is required")
	}

	state.normalizeCollections()
	state.CreatedAt = time.Now()
	if state.ExpiresAt.IsZero() {
		state.ExpiresAt = state.CreatedAt.Add(s.defaultTimeout)
	}

	s.executions[state.ID] = state

	s.saveAsync()

	return nil
}

// GetExecution returns an execution state by ID.
func (s *Store) GetExecution(id string) (*ExecutionState, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	state, ok := s.executions[id]
	if !ok {
		return nil, false
	}

	// Check expiration
	if time.Now().After(state.ExpiresAt) {
		return nil, false
	}

	state.normalizeCollections()
	return state, true
}

// DeleteExecution removes an execution state.
func (s *Store) DeleteExecution(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.executions, id)
	s.saveAsync()
}

// CleanupExpired removes expired approvals and executions.
func (s *Store) CleanupExpired() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	cleaned := 0

	// Expire pending approvals
	for _, req := range s.approvals {
		if req.Status == StatusPending && now.After(req.ExpiresAt) {
			req.Status = StatusExpired
			cleaned++
		}
	}

	// Remove old completed approvals (keep for 24 hours)
	cutoff := now.Add(-24 * time.Hour)
	for id, req := range s.approvals {
		if req.Status == StatusPending {
			continue
		}
		// A request nobody answered has no decision time; it ended when it expired.
		endedAt := req.ExpiresAt
		if req.DecidedAt != nil {
			endedAt = *req.DecidedAt
		}
		if endedAt.Before(cutoff) {
			delete(s.approvals, id)
			cleaned++
		}
	}

	// Remove expired executions
	for id, state := range s.executions {
		if now.After(state.ExpiresAt) {
			delete(s.executions, id)
			cleaned++
		}
	}

	if cleaned > 0 {
		s.saveAsync()
	}

	return cleaned
}

// GetStats returns statistics about the approval store.
func (s *Store) GetStats() map[string]int {
	s.mu.RLock()
	defer s.mu.RUnlock()

	stats := map[string]int{
		"pending":    0,
		"approved":   0,
		"denied":     0,
		"expired":    0,
		"executions": len(s.executions),
	}

	for _, req := range s.approvals {
		switch req.Status {
		case StatusPending:
			stats["pending"]++
		case StatusApproved:
			stats["approved"]++
		case StatusDenied:
			stats["denied"]++
		case StatusExpired:
			stats["expired"]++
		}
	}

	return stats
}

// GetStatsForOrg returns statistics scoped to approvals visible to an org.
func (s *Store) GetStatsForOrg(orgID string) map[string]int {
	s.mu.RLock()
	defer s.mu.RUnlock()

	stats := map[string]int{
		"pending":    0,
		"approved":   0,
		"denied":     0,
		"expired":    0,
		"executions": 0,
	}

	for _, req := range s.approvals {
		if !BelongsToOrg(req, orgID) {
			continue
		}
		switch req.Status {
		case StatusPending:
			stats["pending"]++
		case StatusApproved:
			stats["approved"]++
		case StatusDenied:
			stats["denied"]++
		case StatusExpired:
			stats["expired"]++
		}
	}

	return stats
}

// Persistence

func (s *Store) approvalsFile() string {
	return filepath.Join(s.dataDir, "ai_approvals.json")
}

func (s *Store) executionsFile() string {
	return filepath.Join(s.dataDir, "ai_executions.json")
}

// readStoreJSON distinguishes a genuinely missing file from an unreadable saved
// source. In particular, a dangling symlink is not a new installation.
func readStoreJSON(path string, target any) error {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		if _, statErr := os.Lstat(path); os.IsNotExist(statErr) {
			return nil
		}
	}
	if err != nil {
		return fmt.Errorf("read %s: %w", filepath.Base(path), err)
	}
	if err := json.Unmarshal(data, target); err != nil {
		return fmt.Errorf("decode %s: %w", filepath.Base(path), err)
	}
	return nil
}

func (s *Store) load() error {
	// Stage both sources before publishing maps or running a migration save.
	// A read/decode error in either must not overwrite the other with partial or
	// empty state. This is not a cross-file generation/transaction guarantee.
	var approvalRecords []*ApprovalRequest
	if err := readStoreJSON(s.approvalsFile(), &approvalRecords); err != nil {
		return err
	}
	var executionRecords []*ExecutionState
	if err := readStoreJSON(s.executionsFile(), &executionRecords); err != nil {
		return err
	}
	for i, a := range approvalRecords {
		if a == nil {
			return fmt.Errorf("decode ai_approvals.json: null approval at index %d", i)
		}
	}

	shouldPersist := false
	approvals := make(map[string]*ApprovalRequest, len(approvalRecords))
	for _, a := range approvalRecords {
		if isUnsupportedApprovalTargetType(a.TargetType) {
			shouldPersist = true
			log.Warn().Str("id", a.ID).
				Str("target_type", normalizeApprovalTargetType(a.TargetType)).
				Msg("dropping approval with unsupported target type")
			continue
		}
		if canonicalizeApprovalRequest(a) {
			shouldPersist = true
		}
		approvals[a.ID] = a
	}
	executions := make(map[string]*ExecutionState, len(executionRecords))
	for _, e := range executionRecords {
		if e == nil {
			e = emptyExecutionState()
		} else {
			e.normalizeCollections()
		}
		executions[e.ID] = e
	}
	s.approvals = approvals
	s.executions = executions
	if shouldPersist {
		s.save()
	}
	return nil
}

func (s *Store) save() {
	if !s.persist {
		return
	}
	s.saveMu.Lock()
	defer s.saveMu.Unlock()

	// Encode under the store lock, but keep filesystem I/O off the decision
	// lock. saveMu covers both phases so snapshots cannot publish out of order.
	s.mu.RLock()

	approvalData, approvalErr := s.marshalApprovalsLocked()

	// Save executions
	executions := make([]*ExecutionState, 0, len(s.executions))
	for _, e := range s.executions {
		executions = append(executions, e)
	}
	executionData, executionErr := json.MarshalIndent(executions, "", "  ")
	s.mu.RUnlock()

	if approvalErr == nil {
		approvalErr = writeStoreFile(s.approvalsFile(), approvalData)
	}
	if approvalErr != nil {
		log.Error().Err(approvalErr).Msg("failed to save approvals")
	}
	if executionErr == nil {
		executionErr = writeStoreFile(s.executionsFile(), executionData)
	}
	if executionErr != nil {
		log.Error().Err(executionErr).Msg("failed to save executions")
	}
}

// marshalApprovalsLocked captures all decisions in the same format for normal
// saves and the dispatch barrier. The caller holds mu for reading or writing.
func (s *Store) marshalApprovalsLocked() ([]byte, error) {
	approvals := make([]*ApprovalRequest, 0, len(s.approvals))
	for _, a := range s.approvals {
		approvals = append(approvals, a)
	}
	return json.MarshalIndent(approvals, "", "  ")
}

// Publish a complete owner-only file in the same directory. Failed writes keep
// the previous file and clean up the exclusively created temporary descriptor.
func writeStoreFile(path string, data []byte) (retErr error) {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	closed, published := false, false
	defer func() {
		if !closed {
			retErr = errors.Join(retErr, f.Close())
		}
		if !published {
			if err := os.Remove(tmp); err != nil && !os.IsNotExist(err) {
				retErr = errors.Join(retErr, err)
			}
		}
	}()
	n, err := f.Write(data)
	if err != nil {
		return err
	}
	if n != len(data) {
		return io.ErrShortWrite
	}
	if err := f.Sync(); err != nil {
		return err
	}
	closed = true
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	published = true
	return nil
}

// scheduleSave debounces save operations: at most one write per 5 seconds.
// Must be called while s.mu is exclusively held.
func (s *Store) scheduleSave() {
	if !s.persist || s.savePending {
		return
	}
	s.savePending = true
	s.saveTimer = time.AfterFunc(5*time.Second, func() {
		s.mu.Lock()
		s.savePending = false
		s.mu.Unlock()
		s.save()
	})
}

// Flush triggers an immediate save, cancelling any pending debounced save.
// Intended for shutdown paths.
func (s *Store) Flush() {
	s.mu.Lock()
	if s.saveTimer != nil {
		s.saveTimer.Stop()
	}
	s.savePending = false
	s.mu.Unlock()

	s.save()
}

// saveAsync is kept as a thin wrapper for backward compatibility.
func (s *Store) saveAsync() {
	if !s.persist {
		return
	}
	s.scheduleSave()
}

// StartCleanup begins periodic cleanup of expired approvals and executions.
// Call this with a context that cancels on shutdown.
func (s *Store) StartCleanup(ctx context.Context) {
	go s.cleanupLoop(ctx)
}

func (s *Store) cleanupLoop(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			log.Debug().Msg("approval store cleanup loop stopped")
			return
		case <-ticker.C:
			cleaned := s.CleanupExpired()
			if cleaned > 0 {
				log.Debug().Int("count", cleaned).Msg("cleaned up expired approval items")
			}
		}
	}
}

// Risk Assessment

// High risk patterns - destructive or system-wide impact
var highRiskPatterns = []*regexp.Regexp{
	// Recursive removal, whatever the order or number of rm's options.
	regexp.MustCompile(`(?i)\brm\s+(-\S+\s+)*(-[a-z]*r[a-z]*|--recursive)(\s|$)`),
	regexp.MustCompile(`(?i)\bdd\s+.*of=/dev/`),
	regexp.MustCompile(`(?i)\bmkfs\b`),
	regexp.MustCompile(`(?i)\bchmod\s+(-R\s+)?777\b`),
	regexp.MustCompile(`(?i)\bapt(-get)?\s+(-\S+\s+)*(remove|purge)\b`),
	regexp.MustCompile(`(?i)\byum\s+(remove|erase)\b`),
	regexp.MustCompile(`(?i)\bdnf\s+remove\b`),
	regexp.MustCompile(`(?i)\bpacman\s+-R`),
	regexp.MustCompile(`(?i)\biptables\s+-F\b`),
	regexp.MustCompile(`(?i)\bsystemctl\s+(disable|mask)\b`),
	regexp.MustCompile(`(?i)\bkill\s+-9\s`),
	regexp.MustCompile(`(?i)\bpkill\s+-9\b`),
	regexp.MustCompile(`(?i)\bdocker\s+rm\s+-f`),
	regexp.MustCompile(`(?i)\bdocker\s+system\s+prune`),
	regexp.MustCompile(`(?i)\bpct\s+destroy\b`),
	regexp.MustCompile(`(?i)\bqm\s+destroy\b`),
}

// Medium risk patterns - service impact but recoverable
var mediumRiskPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bsystemctl\s+(restart|stop|start)\b`),
	regexp.MustCompile(`(?i)\bservice\s+\S+\s+(restart|stop|start)\b`),
	regexp.MustCompile(`(?i)\bdocker\s+(restart|stop|start|kill)\b`),
	regexp.MustCompile(`(?i)\bapt(-get)?\s+(-\S+\s+)*(update|upgrade|install)\b`),
	regexp.MustCompile(`(?i)\byum\s+(update|install)\b`),
	regexp.MustCompile(`(?i)\bdnf\s+(update|install)\b`),
	regexp.MustCompile(`(?i)\bpct\s+(start|stop|reboot|resize)\b`),
	regexp.MustCompile(`(?i)\bqm\s+(start|stop|reboot|resize)\b`),
	regexp.MustCompile(`(?i)\bkill\b`),
	regexp.MustCompile(`(?i)\bpkill\b`),
	regexp.MustCompile(`(?i)\bchmod\b`),
	regexp.MustCompile(`(?i)\bchown\b`),
	regexp.MustCompile(`(?i)\bmv\s`),
	regexp.MustCompile(`(?i)\bcp\s+-r`),
}

// AssessRiskLevel determines the risk level of a command.
func AssessRiskLevel(command, targetType string) RiskLevel {
	// Check high risk patterns first
	for _, pattern := range highRiskPatterns {
		if pattern.MatchString(command) {
			return RiskHigh
		}
	}

	// Check medium risk patterns
	for _, pattern := range mediumRiskPatterns {
		if pattern.MatchString(command) {
			return RiskMedium
		}
	}

	// Production targets are higher risk
	if targetType == "node" {
		// Commands on nodes are generally higher risk
		for _, pattern := range mediumRiskPatterns {
			if pattern.MatchString(command) {
				return RiskHigh
			}
		}
	}

	return RiskLow
}

// Helper functions

func truncateCommand(cmd string, maxLen int) string {
	if len(cmd) <= maxLen {
		return cmd
	}
	return cmd[:maxLen] + "..."
}

// ComputeCommandHash computes a SHA256 hash of command+targetType+targetID for replay protection.
// This ensures an approved ID can only be used to execute the exact command it was approved for.
func ComputeCommandHash(command, targetType, targetID string) string {
	h := sha256.New()
	h.Write([]byte(command))
	h.Write([]byte("|"))
	h.Write([]byte(targetType))
	h.Write([]byte("|"))
	h.Write([]byte(targetID))
	return hex.EncodeToString(h.Sum(nil))
}

func normalizeApprovalTargetType(targetType string) string {
	return strings.ToLower(strings.TrimSpace(targetType))
}

func isUnsupportedApprovalTargetType(targetType string) bool {
	return unifiedresources.IsUnsupportedLegacyResourceTypeAlias(normalizeApprovalTargetType(targetType))
}

// CanonicalResourceID returns the canonical "type:id" resource
// identifier this approval targets, derived from the approval's
// (TargetType, TargetID, TargetName) tuple via the same rule the
// store uses internally when normalizing preflight context. Used by
// callers that need the resource id without depending on the plan
// being populated — notably the agent SSE bridge that publishes
// approval.pending events.
func (req *ApprovalRequest) CanonicalResourceID() string {
	if req == nil {
		return ""
	}
	return approvalResourceID(req.TargetType, req.TargetID, req.TargetName)
}

func approvalResourceID(targetType, targetID, targetName string) string {
	targetType = strings.TrimSpace(targetType)
	targetID = strings.TrimSpace(targetID)
	if targetID == "" {
		targetID = strings.TrimSpace(targetName)
	}
	if targetID == "" {
		return targetType
	}
	if targetType == "" || strings.Contains(targetID, ":") {
		return targetID
	}
	return targetType + ":" + targetID
}

func approvalCapabilityName(targetType string) string {
	switch normalizeApprovalTargetType(targetType) {
	case "docker":
		return "pulse_docker"
	case "file":
		return "pulse_file_edit"
	case "kubernetes":
		return "pulse_kubernetes"
	default:
		return "pulse_control"
	}
}

func canonicalizeApprovalRequest(req *ApprovalRequest) bool {
	if req == nil {
		return false
	}

	changed := false
	prevType := req.TargetType
	req.TargetType = normalizeApprovalTargetType(req.TargetType)
	if req.TargetType != prevType {
		changed = true
	}

	// Keep command hash aligned with canonical target tuple.
	canonicalHash := ComputeCommandHash(req.Command, req.TargetType, req.TargetID)
	if req.CommandHash == "" || changed {
		req.CommandHash = canonicalHash
		return true
	}

	return changed
}

// StoreStatus distinguishes an intentionally uninitialized workflow from a
// failed saved-state read. It is process-local readiness, not saved authority.
type StoreStatus string

const (
	StoreUninitialized StoreStatus = "uninitialized"
	StoreReady         StoreStatus = "ready"
	StoreUnavailable   StoreStatus = "unavailable"
)

// Global store instance and readiness are published together.
var (
	globalStore       *Store
	globalStoreStatus = StoreUninitialized
	storeMu           sync.RWMutex
)

// SetStore publishes a ready store, or explicitly clears it on workflow teardown.
func SetStore(s *Store) {
	storeMu.Lock()
	defer storeMu.Unlock()
	globalStore = s
	globalStoreStatus = StoreUninitialized
	if s != nil {
		globalStoreStatus = StoreReady
	}
}

// SetStoreUnavailable records failed initialization without publishing a partial
// writable store or the private filesystem/parser error to read consumers.
func SetStoreUnavailable() {
	storeMu.Lock()
	defer storeMu.Unlock()
	globalStore = nil
	globalStoreStatus = StoreUnavailable
}

// GetStoreWithStatus returns one atomic store/readiness snapshot.
func GetStoreWithStatus() (*Store, StoreStatus) {
	storeMu.RLock()
	defer storeMu.RUnlock()
	return globalStore, globalStoreStatus
}

// GetStore returns the global approval store. Failed initialization and explicit
// teardown both retain the existing nil-store command refusal boundary.
func GetStore() *Store {
	store, _ := GetStoreWithStatus()
	return store
}
