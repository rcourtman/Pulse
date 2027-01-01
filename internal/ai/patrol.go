// patrol.go defines the core types, interfaces, and struct for the PatrolService.
//
// Architecture:
//
//	Scheduled/Event Trigger
//	        │
//	        ▼
//	buildTriageSeedContextState()  ── patrol runtime state
//	        │
//	        ▼
//	runAIAnalysisState() ── agentic LLM loop with tools
//	        │
//	        ▼
//	recordFinding()     ── dedup, threshold validation
//	        │
//	        └──▶ MaybeInvestigateFinding()  ── autonomous investigation
//	        │         │
//	        │         ▼
//	        │    parseInvestigationSummary() ── extract PROPOSED_FIX
//	        │         │
//	        │         ▼
//	        │    approval / execution / verification
//
// Safety: All command execution goes through internal/ai/safety for
// blocked command detection. Investigation guardrails and remediation
// engine both delegate to the shared safety package.
//
// The patrol system is split across these files:
//   - patrol.go: types, interfaces, PatrolService struct, constructor
//   - patrol_init.go: configuration, setters, getters, dependency injection
//   - patrol_run.go: lifecycle, scheduling, streaming, alert resolution
//   - patrol_ai.go: LLM interaction, seed context, prompt construction
//   - patrol_findings.go: finding lifecycle, remediation planning, investigation
//   - patrol_signals.go: deterministic signal detection from tool call outputs
//   - patrol_metrics.go: metrics collection for patrol operations
package ai

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/baseline"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/circuit"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/knowledge"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/memory"
	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/relay"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/aicontracts"
)

// ThresholdProvider provides user-configured alert thresholds for patrol to use
type ThresholdProvider interface {
	// GetNodeCPUThreshold returns the CPU alert trigger threshold for nodes (0-100%)
	GetNodeCPUThreshold() float64
	// GetNodeMemoryThreshold returns the memory alert trigger threshold for nodes (0-100%)
	GetNodeMemoryThreshold() float64
	// GetGuestMemoryThreshold returns the memory alert trigger threshold for guests (0-100%)
	GetGuestMemoryThreshold() float64
	// GetGuestDiskThreshold returns the disk alert trigger threshold for guests (0-100%)
	GetGuestDiskThreshold() float64
	// GetStorageThreshold returns the usage alert trigger threshold for storage (0-100%)
	GetStorageThreshold() float64
	// GetDiskTemperatureThreshold returns the disk temperature alert trigger
	// and clear values (°C) for a disk of the given type that the given host
	// agent reports. A host with no ID means no agent reports the disk. A zero
	// trigger means disk temperature alerting is off for it.
	GetDiskTemperatureThreshold(host alerts.DiskTemperatureHost, diskType string) (trigger, clear float64)
	// GetTrueNASDiskTemperatureThreshold returns the disk temperature alert
	// trigger and clear values (°C) for one TrueNAS disk, given its resource
	// ID and type: the disk's own override, then the TrueNAS-wide value, then
	// the per-type policy, as its temperature alert resolves them. A zero
	// trigger means disk temperature alerting is off for it.
	GetTrueNASDiskTemperatureThreshold(resourceID, diskType string) (trigger, clear float64)
}

// AlertResolver provides the ability to review and resolve alerts
type AlertResolver interface {
	// GetActiveAlerts returns all currently active alerts
	GetActiveAlerts() []AlertInfo
	// ResolveAlert clears an active alert, returns true if successful
	ResolveAlert(alertID string) bool
}

// PatrolStatus represents the current state of the patrol service
type PatrolRuntimeState string

const (
	PatrolRuntimeStateUnavailable PatrolRuntimeState = "unavailable"
	PatrolRuntimeStateDisabled    PatrolRuntimeState = "disabled"
	PatrolRuntimeStateRunning     PatrolRuntimeState = "running"
	PatrolRuntimeStateBlocked     PatrolRuntimeState = "blocked"
	PatrolRuntimeStateActive      PatrolRuntimeState = "active"
)

type PatrolStatus struct {
	RuntimeState        PatrolRuntimeState `json:"runtime_state"`
	Running             bool               `json:"running"`
	CurrentRunID        string             `json:"current_run_id,omitempty"`
	CurrentRunStartedAt *time.Time         `json:"current_run_started_at,omitempty"`
	Enabled             bool               `json:"enabled"`
	LastPatrolAt        *time.Time         `json:"last_patrol_at,omitempty"`   // Last completed full patrol
	LastActivityAt      *time.Time         `json:"last_activity_at,omitempty"` // Last completed Patrol activity of any kind
	TriggerStatus       *TriggerStatus     `json:"trigger_status,omitempty"`
	NextPatrolAt        *time.Time         `json:"next_patrol_at,omitempty"`
	LastDuration        time.Duration      `json:"last_duration_ms"`
	ResourcesChecked    int                `json:"resources_checked"`
	FindingsCount       int                `json:"findings_count"`
	ErrorCount          int                `json:"error_count"`
	Healthy             bool               `json:"healthy"`
	IntervalMs          int64              `json:"interval_ms"` // Patrol interval in milliseconds; 0 when manual only
	BlockedReason       string             `json:"blocked_reason,omitempty"`
	BlockedCause        PatrolFailureCause `json:"blocked_cause,omitempty"`
	BlockedAt           *time.Time         `json:"blocked_at,omitempty"`
}

// PatrolFindingAssessment is the model's explicit evidence-grounded verdict
// for an existing finding during a specific Patrol run.
type PatrolFindingAssessment struct {
	FindingID  string    `json:"finding_id"`
	Verdict    string    `json:"verdict"`
	Evidence   string    `json:"evidence"`
	Reason     string    `json:"reason"`
	AssessedAt time.Time `json:"assessed_at"`
}

// PatrolRunRecord represents a single patrol check run
type PatrolRunRecord struct {
	ID                        string                              `json:"id"`
	Source                    string                              `json:"source,omitempty"`
	StartedAt                 time.Time                           `json:"started_at"`
	CompletedAt               time.Time                           `json:"completed_at"`
	Duration                  time.Duration                       `json:"-"`
	DurationMs                int64                               `json:"duration_ms"`
	Type                      string                              `json:"type"` // Always "patrol" now (kept for backwards compat)
	TriggerReason             string                              `json:"trigger_reason,omitempty"`
	ScopeResourceIDs          []string                            `json:"scope_resource_ids,omitempty"`
	EffectiveScopeResourceIDs []string                            `json:"effective_scope_resource_ids,omitempty"`
	ScopeResourceTypes        []string                            `json:"scope_resource_types,omitempty"`
	ScopeContext              string                              `json:"scope_context,omitempty"`
	ObjectiveContext          *aicontracts.PatrolObjectiveContext `json:"objective_context,omitempty"`
	AlertIdentifier           string                              `json:"alert_identifier,omitempty"`
	FindingID                 string                              `json:"finding_id,omitempty"`
	ResourcesChecked          int                                 `json:"resources_checked"`
	// Breakdown by resource type
	NodesChecked      int `json:"nodes_checked"`
	GuestsChecked     int `json:"guests_checked"`
	DockerChecked     int `json:"docker_checked"`
	StorageChecked    int `json:"storage_checked"`
	HostsChecked      int `json:"hosts_checked"`
	TrueNASChecked    int `json:"truenas_checked"`
	PBSChecked        int `json:"pbs_checked"`
	PMGChecked        int `json:"pmg_checked"`
	KubernetesChecked int `json:"kubernetes_checked"`
	// Findings from this run
	NewFindings        int                       `json:"new_findings"`
	ExistingFindings   int                       `json:"existing_findings"`
	RejectedFindings   int                       `json:"rejected_findings"`
	ResolvedFindings   int                       `json:"resolved_findings"`
	FindingsSummary    string                    `json:"findings_summary"` // e.g., "All healthy" or "2 warnings, 1 critical"
	FindingIDs         []string                  `json:"finding_ids"`      // IDs of findings from this run
	FindingAssessments []PatrolFindingAssessment `json:"finding_assessments,omitempty"`
	ErrorCount         int                       `json:"error_count"`
	Status             string                    `json:"status"` // "healthy", "issues_found", "error"
	ErrorCode          string                    `json:"error_code,omitempty"`
	ErrorSummary       string                    `json:"error_summary,omitempty"`
	ErrorDetail        string                    `json:"error_detail,omitempty"`
	// Triage stats
	TriageFlags      int  `json:"triage_flags"`                 // Number of deterministic flags found
	TriageSkippedLLM bool `json:"triage_skipped_llm,omitempty"` // Legacy: true for older quiet-triage runs
	// AI Analysis details
	AIAnalysis               string `json:"ai_analysis,omitempty"`                 // Display-safe AI run analysis summary
	InputTokens              int    `json:"input_tokens,omitempty"`                // Tokens sent to AI
	OutputTokens             int    `json:"output_tokens,omitempty"`               // Tokens received from AI
	CacheCreationInputTokens int    `json:"cache_creation_input_tokens,omitempty"` // Prompt-cache writes, disjoint from InputTokens
	CacheReadInputTokens     int    `json:"cache_read_input_tokens,omitempty"`     // Prompt-cache reads, disjoint from InputTokens
	// Tool call traces
	ToolCalls     []ToolCallRecord `json:"tool_calls,omitempty"`
	ToolCallCount int              `json:"tool_call_count"`
}

type patrolRunRecordJSON struct {
	ID                        string                              `json:"id"`
	Source                    string                              `json:"source,omitempty"`
	StartedAt                 time.Time                           `json:"started_at"`
	CompletedAt               time.Time                           `json:"completed_at"`
	DurationMs                int64                               `json:"duration_ms"`
	Type                      string                              `json:"type"`
	TriggerReason             string                              `json:"trigger_reason,omitempty"`
	ScopeResourceIDs          *[]string                           `json:"scope_resource_ids,omitempty"`
	EffectiveScopeResourceIDs *[]string                           `json:"effective_scope_resource_ids,omitempty"`
	ScopeResourceTypes        *[]string                           `json:"scope_resource_types,omitempty"`
	ScopeContext              string                              `json:"scope_context,omitempty"`
	ObjectiveContext          *aicontracts.PatrolObjectiveContext `json:"objective_context,omitempty"`
	AlertIdentifier           string                              `json:"alert_identifier,omitempty"`
	FindingID                 string                              `json:"finding_id,omitempty"`
	ResourcesChecked          int                                 `json:"resources_checked"`
	NodesChecked              int                                 `json:"nodes_checked"`
	GuestsChecked             int                                 `json:"guests_checked"`
	DockerChecked             int                                 `json:"docker_checked"`
	StorageChecked            int                                 `json:"storage_checked"`
	HostsChecked              int                                 `json:"hosts_checked"`
	TrueNASChecked            int                                 `json:"truenas_checked"`
	PBSChecked                int                                 `json:"pbs_checked"`
	PMGChecked                int                                 `json:"pmg_checked"`
	KubernetesChecked         int                                 `json:"kubernetes_checked"`
	NewFindings               int                                 `json:"new_findings"`
	ExistingFindings          int                                 `json:"existing_findings"`
	RejectedFindings          int                                 `json:"rejected_findings"`
	ResolvedFindings          int                                 `json:"resolved_findings"`
	FindingsSummary           string                              `json:"findings_summary"`
	FindingIDs                []string                            `json:"finding_ids"`
	FindingAssessments        []PatrolFindingAssessment           `json:"finding_assessments,omitempty"`
	ErrorCount                int                                 `json:"error_count"`
	Status                    string                              `json:"status"`
	ErrorCode                 string                              `json:"error_code,omitempty"`
	ErrorSummary              string                              `json:"error_summary,omitempty"`
	ErrorDetail               string                              `json:"error_detail,omitempty"`
	TriageFlags               int                                 `json:"triage_flags"`
	TriageSkippedLLM          bool                                `json:"triage_skipped_llm,omitempty"`
	AIAnalysis                string                              `json:"ai_analysis,omitempty"`
	InputTokens               int                                 `json:"input_tokens,omitempty"`
	OutputTokens              int                                 `json:"output_tokens,omitempty"`
	CacheCreationInputTokens  int                                 `json:"cache_creation_input_tokens,omitempty"` // Prompt-cache writes, disjoint from InputTokens
	CacheReadInputTokens      int                                 `json:"cache_read_input_tokens,omitempty"`     // Prompt-cache reads, disjoint from InputTokens
	ToolCalls                 []ToolCallRecord                    `json:"tool_calls,omitempty"`
	ToolCallCount             int                                 `json:"tool_call_count"`
}

func canonicalPatrolAlertIdentifier(alertIdentifier string) string {
	return strings.TrimSpace(alertIdentifier)
}

func marshalOptionalPatrolStringSlice(values []string) *[]string {
	if values == nil {
		return nil
	}
	cloned := append([]string{}, values...)
	return &cloned
}

func unmarshalOptionalPatrolStringSlice(values *[]string) []string {
	if values == nil {
		return nil
	}
	return append([]string{}, (*values)...)
}

func canonicalPatrolFindingIDs(ids []string) []string {
	if ids == nil {
		return []string{}
	}
	return append([]string{}, ids...)
}

func normalizePatrolRunRecord(record PatrolRunRecord) PatrolRunRecord {
	record.Source = normalizePatrolRunSource(record.Source)
	record.AlertIdentifier = canonicalPatrolAlertIdentifier(record.AlertIdentifier)
	record.FindingIDs = canonicalPatrolFindingIDs(record.FindingIDs)
	record.FindingAssessments = append([]PatrolFindingAssessment(nil), record.FindingAssessments...)
	record.ObjectiveContext = clonePatrolObjectiveContext(record.ObjectiveContext)
	record.ErrorSummary = strings.TrimSpace(redactPatrolRuntimeFailureDetail(record.ErrorSummary))
	if strings.TrimSpace(record.ErrorDetail) != "" {
		record.ErrorDetail = truncateString(summarizePatrolRuntimeFailureDetail(record.ErrorDetail, false), patrolRuntimeFailureDetailLimit)
	}
	return record
}

const PatrolRunSourceDemo = "demo"

func normalizePatrolRunSource(source string) string {
	return strings.ToLower(strings.TrimSpace(source))
}

func isDemoPatrolRunRecord(record PatrolRunRecord) bool {
	if normalizePatrolRunSource(record.Source) == PatrolRunSourceDemo {
		return true
	}
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(record.ID)), "demo-run-")
}

func filterPatrolRunRecordsForRuntimeEvidence(records []PatrolRunRecord) []PatrolRunRecord {
	if len(records) == 0 {
		return records
	}

	// Symmetric evidence filtering: real runtimes hide demo records, and demo
	// runtimes hide real records. Runs recorded against the pre-demo real
	// runtime (typically provider errors from before mock fixtures enabled)
	// are meaningless against the mock dataset.
	demoMode := IsDemoMode()
	filtered := make([]PatrolRunRecord, 0, len(records))
	for _, record := range records {
		if isDemoPatrolRunRecord(record) != demoMode {
			continue
		}
		filtered = append(filtered, record)
	}
	return filtered
}

func limitPatrolRunRecords(records []PatrolRunRecord, limit int) []PatrolRunRecord {
	if limit <= 0 || len(records) == 0 {
		return records
	}
	if limit > MaxPatrolRunHistory {
		limit = MaxPatrolRunHistory
	}
	if limit > len(records) {
		limit = len(records)
	}
	return records[:limit]
}

func (r PatrolRunRecord) MarshalJSON() ([]byte, error) {
	normalized := normalizePatrolRunRecord(r)
	return json.Marshal(patrolRunRecordJSON{
		ID:                        normalized.ID,
		Source:                    normalized.Source,
		StartedAt:                 normalized.StartedAt,
		CompletedAt:               normalized.CompletedAt,
		DurationMs:                normalized.DurationMs,
		Type:                      normalized.Type,
		TriggerReason:             normalized.TriggerReason,
		ScopeResourceIDs:          marshalOptionalPatrolStringSlice(normalized.ScopeResourceIDs),
		EffectiveScopeResourceIDs: marshalOptionalPatrolStringSlice(normalized.EffectiveScopeResourceIDs),
		ScopeResourceTypes:        marshalOptionalPatrolStringSlice(normalized.ScopeResourceTypes),
		ScopeContext:              normalized.ScopeContext,
		ObjectiveContext:          normalized.ObjectiveContext,
		AlertIdentifier:           normalized.AlertIdentifier,
		FindingID:                 normalized.FindingID,
		ResourcesChecked:          normalized.ResourcesChecked,
		NodesChecked:              normalized.NodesChecked,
		GuestsChecked:             normalized.GuestsChecked,
		DockerChecked:             normalized.DockerChecked,
		StorageChecked:            normalized.StorageChecked,
		HostsChecked:              normalized.HostsChecked,
		TrueNASChecked:            normalized.TrueNASChecked,
		PBSChecked:                normalized.PBSChecked,
		PMGChecked:                normalized.PMGChecked,
		KubernetesChecked:         normalized.KubernetesChecked,
		NewFindings:               normalized.NewFindings,
		ExistingFindings:          normalized.ExistingFindings,
		RejectedFindings:          normalized.RejectedFindings,
		ResolvedFindings:          normalized.ResolvedFindings,
		FindingsSummary:           normalized.FindingsSummary,
		FindingIDs:                normalized.FindingIDs,
		FindingAssessments:        normalized.FindingAssessments,
		ErrorCount:                normalized.ErrorCount,
		Status:                    normalized.Status,
		ErrorCode:                 normalized.ErrorCode,
		ErrorSummary:              normalized.ErrorSummary,
		ErrorDetail:               normalized.ErrorDetail,
		TriageFlags:               normalized.TriageFlags,
		TriageSkippedLLM:          normalized.TriageSkippedLLM,
		AIAnalysis:                normalized.AIAnalysis,
		InputTokens:               normalized.InputTokens,
		OutputTokens:              normalized.OutputTokens,
		CacheCreationInputTokens:  normalized.CacheCreationInputTokens,
		CacheReadInputTokens:      normalized.CacheReadInputTokens,
		ToolCalls:                 normalized.ToolCalls,
		ToolCallCount:             normalized.ToolCallCount,
	})
}

func (r *PatrolRunRecord) UnmarshalJSON(data []byte) error {
	var payload patrolRunRecordJSON
	if err := json.Unmarshal(data, &payload); err != nil {
		return err
	}

	*r = normalizePatrolRunRecord(PatrolRunRecord{
		ID:                        payload.ID,
		Source:                    payload.Source,
		StartedAt:                 payload.StartedAt,
		CompletedAt:               payload.CompletedAt,
		Duration:                  time.Duration(payload.DurationMs) * time.Millisecond,
		DurationMs:                payload.DurationMs,
		Type:                      payload.Type,
		TriggerReason:             payload.TriggerReason,
		ScopeResourceIDs:          unmarshalOptionalPatrolStringSlice(payload.ScopeResourceIDs),
		EffectiveScopeResourceIDs: unmarshalOptionalPatrolStringSlice(payload.EffectiveScopeResourceIDs),
		ScopeResourceTypes:        unmarshalOptionalPatrolStringSlice(payload.ScopeResourceTypes),
		ScopeContext:              payload.ScopeContext,
		ObjectiveContext:          payload.ObjectiveContext,
		AlertIdentifier:           canonicalPatrolAlertIdentifier(payload.AlertIdentifier),
		FindingID:                 payload.FindingID,
		ResourcesChecked:          payload.ResourcesChecked,
		NodesChecked:              payload.NodesChecked,
		GuestsChecked:             payload.GuestsChecked,
		DockerChecked:             payload.DockerChecked,
		StorageChecked:            payload.StorageChecked,
		HostsChecked:              payload.HostsChecked,
		TrueNASChecked:            payload.TrueNASChecked,
		PBSChecked:                payload.PBSChecked,
		PMGChecked:                payload.PMGChecked,
		KubernetesChecked:         payload.KubernetesChecked,
		NewFindings:               payload.NewFindings,
		ExistingFindings:          payload.ExistingFindings,
		RejectedFindings:          payload.RejectedFindings,
		ResolvedFindings:          payload.ResolvedFindings,
		FindingsSummary:           payload.FindingsSummary,
		FindingIDs:                payload.FindingIDs,
		FindingAssessments:        payload.FindingAssessments,
		ErrorCount:                payload.ErrorCount,
		Status:                    payload.Status,
		ErrorCode:                 payload.ErrorCode,
		ErrorSummary:              payload.ErrorSummary,
		ErrorDetail:               payload.ErrorDetail,
		TriageFlags:               payload.TriageFlags,
		TriageSkippedLLM:          payload.TriageSkippedLLM,
		AIAnalysis:                payload.AIAnalysis,
		InputTokens:               payload.InputTokens,
		OutputTokens:              payload.OutputTokens,
		CacheCreationInputTokens:  payload.CacheCreationInputTokens,
		CacheReadInputTokens:      payload.CacheReadInputTokens,
		ToolCalls:                 payload.ToolCalls,
		ToolCallCount:             payload.ToolCallCount,
	})
	return nil
}

// MaxPatrolRunHistory is the maximum number of patrol runs to keep in history
const MaxPatrolRunHistory = 100

const (
	// Finding reports routinely carry several independently grounded prose fields.
	// Keep the persisted input bounded, but large enough to preserve the complete
	// structured call for qualification replay instead of cutting JSON mid-token.
	MaxToolInputSize   = 16 * 1024 // max chars for tool input in persisted record
	MaxToolOutputSize  = 2048      // max chars for tool output in persisted record
	MaxToolCallsPerRun = 100       // max tool calls stored per run (oldest dropped)
)

// LearningProvider provides learned preferences for patrol context
type LearningProvider interface {
	// FormatForContext returns learned preferences formatted for AI prompt injection
	FormatForContext() string
}

// ProxmoxEventProvider provides recent Proxmox events for patrol context
type ProxmoxEventProvider interface {
	// FormatForPatrol formats recent events for AI patrol context
	FormatForPatrol(duration time.Duration) string
}

// ForecastProvider provides trend forecasts for patrol context
type ForecastProvider interface {
	// FormatKeyForecasts returns formatted forecasts for resources with concerning trends
	FormatKeyForecasts() string
}

// UnifiedFindingCallback is called when patrol creates a new finding
// It allows the unified store to receive patrol findings in addition to alerts
type UnifiedFindingCallback func(f *Finding) bool

// PushNotifyCallback is called to send a push notification through the relay.
type PushNotifyCallback func(notification relay.PushNotificationPayload)

// FindingNotifyCallback delivers a newly stored finding to the operator's
// alert notification channels (email, webhooks). The API layer owns config
// gating and the projection into the notification payload shape.
type FindingNotifyCallback func(f *Finding)

// FindingResolvedCallback tells the destinations that got a finding that it is
// resolved.
type FindingResolvedCallback func(f *Finding)

// InvestigationOrchestrator is the interface for autonomous investigation of findings.
// Re-exported from pkg/aicontracts for backwards compatibility.
type InvestigationOrchestrator = aicontracts.InvestigationOrchestrator

// InvestigationStoreMaintainer is an optional interface for orchestrators that
// expose their investigation store for periodic maintenance.
// Re-exported from pkg/aicontracts for backwards compatibility.
type InvestigationStoreMaintainer = aicontracts.InvestigationStoreMaintainer

// InvestigationFinding is the shared type used by patrol and investigation orchestration.
type InvestigationFinding = aicontracts.Finding

// InvestigationSession represents the result of an investigation.
// Re-exported from pkg/aicontracts for backwards compatibility.
type InvestigationSession = aicontracts.InvestigationSession

// InvestigationFix represents a proposed remediation action.
// Re-exported from pkg/aicontracts for backwards compatibility.
type InvestigationFix = aicontracts.Fix

// PatrolService runs background AI analysis of infrastructure
type PatrolService struct {
	mu sync.RWMutex

	// unalertedStopsJudged holds the container exits no alert covers that a
	// completed run has already judged as job or service (patrol_triage.go).
	unalertedStopsMu     sync.Mutex
	unalertedStopsJudged map[string]struct{}

	aiService           *Service
	stateProvider       StateProvider
	thresholdProvider   ThresholdProvider
	config              PatrolConfig
	findings            *FindingsStore
	objectiveStore      *PatrolObjectiveStore
	observerRuntime     *patrolObserverRuntime
	watchRuntime        *patrolWatchRuntime
	appStore            *PatrolAppStore
	appRuntime          *patrolAppRuntime
	containerFollower   *patrolContainerFollower
	changeLocks         PatrolChangeLocks
	updatePlans         *PatrolUpdatePlanStore
	rounds              *patrolRounds
	roundRunning        atomic.Bool
	updateInstaller     PatrolUpdateInstaller
	backupPostures      PatrolBackupPostures
	updatesFrom         time.Time
	updatesRunning      atomic.Bool
	watchHistory        PatrolWatchHistory
	watchAlerts         PatrolAlerts
	watchStop           chan struct{}          // Non-nil while watches are being checked
	knowledgeStore      *knowledge.Store       // For per-resource notes in patrol context
	guestProber         GuestProber            // For pre-patrol guest reachability checks
	metricsHistory      MetricsHistoryProvider // For trend analysis and predictions
	baselineStore       *baseline.Store        // For anomaly detection via learned baselines
	changeDetector      *ChangeDetector        // For tracking infrastructure changes
	remediationLog      *RemediationLog        // For tracking remediation actions
	patternDetector     *PatternDetector       // For failure prediction from historical patterns
	correlationDetector *CorrelationDetector   // For multi-resource correlation
	incidentStore       *memory.IncidentStore  // For incident timeline capture
	alertResolver       AlertResolver          // For AI-based alert resolution

	// verifyFixResolvedFn is the deterministic-verification seam used by the
	// stale-finding reconcile pass. Tests inject a stub; nil means use the
	// real VerifyFixResolved.
	verifyFixResolvedFn func(ctx context.Context, resourceID, resourceType, findingKey, findingID string) (bool, error)

	// Unified resource provider — reads physical disks, Ceph, etc. from canonical model
	unifiedResourceProvider UnifiedResourceProvider

	// Finding-storm throttler — clusters multi-symptom emissions on the
	// same resource so a noisy host surfaces as one storm finding rather
	// than several concurrent per-symptom rows. Owned for the service
	// lifetime; in-memory only, no goroutine.
	stormThrottler               *findingStormThrottler
	updateSafetyWatcher          *UpdateSafetyWatcher
	aptWorkflowWatcher           *aptWorkflowWatcher
	proxmoxGuestLifecycleWatcher *proxmoxGuestLifecycleWatcher
	// PDM alert bridge -- polls the PDM resource list on each patrol cycle
	// and emits reliability findings for offline nodes and failed guests.
	// Nil source makes Observe a no-op when PDM env configuration is absent.
	pdmAlertBridge *pdmAlertBridge
	// ReadState provides typed read-only views over resource state (VMs, nodes, hosts, etc.).
	// This is injected separately from stateProvider since stateProvider also contains
	// non-resource telemetry (alerts, backups, connection health) that isn't modeled as resources yet.
	readState unifiedresources.ReadState

	// New AI intelligence providers (Phase 6)
	learningProvider     LearningProvider     // For learned preferences from user feedback
	proxmoxEventProvider ProxmoxEventProvider // For recent Proxmox operations
	forecastProvider     ForecastProvider     // For trend forecasts

	// Event-driven patrol triggers (Phase 7)
	triggerManager     *TriggerManager          // For event-driven patrol scheduling
	eventTriggerConfig PatrolEventTriggerConfig // Canonical scoped patrol trigger preferences
	eventTriggerBlock  PatrolEventTriggerBlock  // Runtime policy that pauses event triggers without changing preferences

	// Unified intelligence facade - aggregates all subsystems for unified view
	intelligence *Intelligence

	// Circuit breaker for resilient AI API calls
	circuitBreaker *circuit.Breaker

	// Remediation engine for generating fix plans from findings
	remediationEngine aicontracts.RemediationEngine

	// Investigation orchestrator for autonomous investigation of findings
	investigationOrchestrator InvestigationOrchestrator
	investigationWg           sync.WaitGroup // Tracks in-flight investigation goroutines
	// investigationRunCloser finalizes a closed run; see SetInvestigationRunCloser.
	investigationRunCloser func(findingID string, session *InvestigationSession)
	// approvalRequests holds when each action's approval was last requested,
	// so a run finalized twice does not ask twice; see claimApprovalRequest.
	approvalRequests map[string]time.Time

	// Unified findings callback - pushes findings to unified store
	unifiedFindingCallback UnifiedFindingCallback
	// Unified resolver callback - marks findings resolved in unified store
	unifiedFindingResolver func(findingID string)

	// actionCapabilityLookup answers which actions can run for a resource now
	// (the action broker's catalog). Nil when no broker is wired.
	actionCapabilityLookup ActionCapabilityLookup

	// Push notification callback - sends push via relay to mobile devices
	pushNotifyCallback PushNotifyCallback

	// Finding notification callback - routes new warning+ findings to the
	// operator's alert notification channels (email, webhooks)
	findingNotifyCallback FindingNotifyCallback
	// findingResolvedCallback tells the same destinations that it is over.
	findingResolvedCallback FindingResolvedCallback
	// noticeMu keeps one finding from being announced twice at the same time.
	noticeMu sync.Mutex

	// Cached thresholds (recalculated when thresholdProvider changes)
	thresholds    PatrolThresholds
	proactiveMode bool // When true, warn before thresholds; when false, use exact thresholds

	// Runtime state
	running           bool
	runInProgress     bool
	currentRunID      string
	runStartedAt      time.Time
	stopCh            chan struct{}
	configChanged     chan struct{} // Signal when config changes to reset ticker
	lastFullPatrol    time.Time
	lastActivity      time.Time
	lastDuration      time.Duration
	resourcesChecked  int
	lastRunStatus     string
	errorCount        int
	lastBlockedReason string
	lastBlockedCause  PatrolFailureCause
	lastBlockedAt     time.Time
	nextScheduledAt   time.Time // Live timer projection; enabled deadlines are checkpointed in runHistoryStore.

	// Patrol run history with persistence support
	runHistoryStore *PatrolRunHistoryStore

	// Ad-hoc trigger channel for event-driven patrols (alert driven)
	adHocTrigger chan *alerts.Alert

	// Live streaming support
	streamMu          sync.RWMutex
	streamSubscribers map[chan PatrolStreamEvent]*streamSubscriber
	currentOutput     streamOutputBuffer // Tail buffer for current streaming output
	streamPhase       string             // "idle", "analyzing", "complete"
	streamRunID       string             // Identifies the current streamed run (best-effort)
	streamSeq         int64              // Monotonic sequence for SSE events within streamRunID
	streamCurrentTool string             // Last observed tool name (best-effort)
	streamEvents      []PatrolStreamEvent
}

const patrolStreamMaxOutputBytes = 64 * 1024

// streamOutputBuffer retains only the most recent bytes written, to cap memory usage
// while still allowing late joiners to get a useful snapshot.
type streamOutputBuffer struct {
	buf       []byte
	truncated bool
}

func (b *streamOutputBuffer) Reset() {
	// Keep capacity bounded so long-running streams can't retain a large backing array.
	if cap(b.buf) > patrolStreamMaxOutputBytes {
		b.buf = make([]byte, 0, patrolStreamMaxOutputBytes)
	} else {
		b.buf = b.buf[:0]
	}
	b.truncated = false
}

func (b *streamOutputBuffer) Len() int             { return len(b.buf) }
func (b *streamOutputBuffer) String() string       { return string(b.buf) }
func (b *streamOutputBuffer) Truncated() bool      { return b.truncated }
func (b *streamOutputBuffer) WriteString(s string) { b.appendString(s) }

func (b *streamOutputBuffer) appendString(s string) {
	if len(s) == 0 {
		return
	}

	max := patrolStreamMaxOutputBytes
	if len(s) >= max {
		// Keep only the tail of the incoming chunk.
		b.buf = append(b.buf[:0], s[len(s)-max:]...)
		b.truncated = true
		b.normalizeUTF8Start()
		b.shrinkCapIfNeeded()
		return
	}

	// Keep as much of existing tail as possible.
	needKeep := max - len(s)
	if len(b.buf) > needKeep {
		b.buf = append(b.buf[:0], b.buf[len(b.buf)-needKeep:]...)
		b.truncated = true
	}
	b.buf = append(b.buf, s...)
	if len(b.buf) > max {
		b.buf = b.buf[len(b.buf)-max:]
		b.truncated = true
	}
	b.normalizeUTF8Start()
	b.shrinkCapIfNeeded()
}

func (b *streamOutputBuffer) normalizeUTF8Start() {
	// If we truncated by bytes, we may have cut in the middle of a UTF-8 rune.
	// Drop leading continuation bytes so the string starts on a rune boundary.
	for len(b.buf) > 0 && (b.buf[0]&0xC0) == 0x80 {
		b.buf = b.buf[1:]
		b.truncated = true
	}
}

func (b *streamOutputBuffer) shrinkCapIfNeeded() {
	if cap(b.buf) <= patrolStreamMaxOutputBytes {
		return
	}
	tmp := make([]byte, len(b.buf), patrolStreamMaxOutputBytes)
	copy(tmp, b.buf)
	b.buf = tmp
}

// ToolCallRecord captures a single tool invocation during a patrol run.
type ToolCallRecord struct {
	ID        string `json:"id"`
	ToolName  string `json:"tool_name"`
	Input     string `json:"input"`
	Output    string `json:"output"`
	Success   bool   `json:"success"`
	StartTime int64  `json:"start_time"`
	EndTime   int64  `json:"end_time"`
	Duration  int64  `json:"duration_ms"`
}

// streamSubscriber wraps a stream channel with an atomic close flag
// to prevent double-close panics when both broadcast and unsubscribe race.
type streamSubscriber struct {
	ch     chan PatrolStreamEvent
	closed atomic.Bool
	// Consecutive times we couldn't deliver to this subscriber because its channel
	// was full. Used to tolerate short bursts without immediately disconnecting.
	fullCount int
}

// PatrolStreamEvent represents a streaming update from the patrol
type PatrolStreamEvent struct {
	// Meta
	// Seq is suitable to be used as an SSE "id:" for Last-Event-ID, but replay is best-effort.
	RunID string `json:"run_id,omitempty"`
	Seq   int64  `json:"seq,omitempty"`
	TsMs  int64  `json:"ts_ms,omitempty"`
	// If this is a synthetic snapshot/resync event, why it was emitted.
	// Examples: "late_joiner", "stale_last_event_id".
	ResyncReason string `json:"resync_reason,omitempty"`
	BufferStart  int64  `json:"buffer_start_seq,omitempty"`
	BufferEnd    int64  `json:"buffer_end_seq,omitempty"`
	// True when the snapshot content has been truncated due to the tail buffer.
	ContentTruncated *bool `json:"content_truncated,omitempty"`

	// Payload
	// Known types include: "snapshot", "start", "content", "phase", "thinking",
	// "complete", "error", "tool_start", "tool_end".
	Type    string `json:"type"`
	Content string `json:"content,omitempty"`
	Phase   string `json:"phase,omitempty"`  // Current phase description
	Tokens  int    `json:"tokens,omitempty"` // Token count so far
	// Tool event fields (present only for tool_start/tool_end)
	ToolID       string `json:"tool_id,omitempty"`
	ToolName     string `json:"tool_name,omitempty"`
	ToolInput    string `json:"tool_input,omitempty"`
	ToolRawInput string `json:"tool_raw_input,omitempty"`
	ToolOutput   string `json:"tool_output,omitempty"`
	ToolSuccess  *bool  `json:"tool_success,omitempty"` // pointer so omitempty works with false
}

// NewPatrolService creates a new patrol service
func NewPatrolService(aiService *Service, stateProvider StateProvider) *PatrolService {
	p := &PatrolService{
		aiService:     aiService,
		stateProvider: stateProvider,
		config:        DefaultPatrolConfig(),
		findings:      NewFindingsStore(),
		thresholds:    DefaultPatrolThresholds(),
		eventTriggerConfig: PatrolEventTriggerConfig{
			AlertTriggersEnabled:   true,
			AnomalyTriggersEnabled: true,
		},
		stopCh:            make(chan struct{}),
		runHistoryStore:   NewPatrolRunHistoryStore(MaxPatrolRunHistory),
		streamSubscribers: make(map[chan PatrolStreamEvent]*streamSubscriber),
		streamPhase:       "idle",
		adHocTrigger:      make(chan *alerts.Alert, 10), // Buffer triggers
	}
	// Wire the finding-storm throttler into the freshly-constructed
	// FindingsStore so every patrol emission flows through the
	// observer from first run. Constructor-internal wire-up keeps the
	// throttler intrinsic to the service and avoids a deployment-time
	// router seam.
	p.stormThrottler = newFindingStormThrottler()
	p.findings.SetStormThrottler(p.stormThrottler)
	p.updateSafetyWatcher = newUpdateSafetyWatcher()
	p.aptWorkflowWatcher = newAPTWorkflowWatcher()
	p.proxmoxGuestLifecycleWatcher = newProxmoxGuestLifecycleWatcher(p.loadProxmoxGuestActionAudits)
	p.pdmAlertBridge = newPDMAlertBridge(newPDMAlertSourceFromEnv())
	p.observerRuntime = newPatrolObserverRuntime()
	p.watchRuntime = newPatrolWatchRuntime()
	p.appRuntime = newPatrolAppRuntime()
	p.containerFollower = newPatrolContainerFollower()
	p.rounds = newPatrolRounds()
	return p
}
