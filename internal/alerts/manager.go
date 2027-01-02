package alerts

import (
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/eventlog"
	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/reducer"
	"github.com/rcourtman/pulse-go-rewrite/internal/utils"
	"github.com/rs/zerolog/log"
)

// Manager handles alert monitoring and state
//
// Lock Ordering Documentation:
// The Manager uses two mutexes to prevent deadlocks:
//  1. m.mu (primary lock) - protects most manager state
//  2. m.resolvedMutex - protects only the recentlyResolved and resolvedAlias maps
//
// Lock Ordering Rules:
//   - resolvedMutex is subordinate to m.mu: it MAY be acquired while holding
//     m.mu (the cleanup and canonical-eval paths do), but NEVER acquire m.mu
//     while holding resolvedMutex
//   - keep resolvedMutex critical sections to map access only; never call
//     dispatch, history, or notification code while holding it
//   - every access to recentlyResolved or resolvedAlias must hold
//     resolvedMutex, and writers need the write lock: getResolvedAlertNoLock
//     can backfill resolvedAlias, so even lookups are potential writes
//
// This ordering prevents deadlock scenarios where different goroutines acquire locks in different orders.
type Manager struct {
	// Protected by recoveryMirrorMu. A failed bootstrap must not claim that an
	// older live restore has incorporated a newer journal admission prefix.
	activeRecoveryJournalFloor   *eventlog.JournalBoundary
	activeRecoveryMirrorSynced   bool
	activeRecoveryMirrorDir      string
	activeRecoveryMirrorSize     int64
	activeRecoveryMirrorDigest   [32]byte
	activeRecoveryMirrorBoundary eventlog.JournalBoundary
	mu                           sync.RWMutex
	saveMu                       sync.Mutex
	configEditMu                 sync.Mutex
	recoveryMirrorMu             sync.Mutex
	activeRecoveryDirSyncMu      sync.Mutex
	activeRecoveryDirDirtyGen    uint64
	activeRecoverySyncedDir      string
	activeRecoveryDirSync        func(string) error
	activeRecoveryMu             sync.RWMutex
	callbacks                    callbackBus
	alertsDir                    string
	config                       AlertConfig
	activeAlerts                 map[string]*Alert
	// Complete package generations must not interleave their reconciliation.
	packageSyncMu      sync.Mutex
	packageChecks      map[string]packageCheck // protected by mu, never persisted
	packageSyncStarted time.Time               // protected by packageSyncMu
	activeAlertAlias   map[string]string
	// activeRecoveryState is a lock-independent projection of activeAlerts.
	// Lifecycle emission can run while m.mu is held, so durable-store failure
	// recovery must never reacquire m.mu to produce the JSON recovery mirror.
	activeRecoveryState map[string]*Alert
	historyManager      *HistoryManager
	escalationStop      chan struct{}
	alertRateLimit      map[string][]time.Time // Track alert times for rate limiting
	// New fields for deduplication and suppression
	recentAlerts    map[string]*Alert    // Track recent alerts for deduplication
	suppressedUntil map[string]time.Time // Track suppression windows
	// Recently resolved alerts (kept for 5 minutes)
	recentlyResolved map[string]*ResolvedAlert
	resolvedAlias    map[string]string
	resolvedMutex    sync.RWMutex // Secondary lock - see Lock Ordering Documentation above
	// Intent-policy pending state retains server timestamps, accumulated
	// monotonic elapsed time, and transient-context evidence for policy-enabled
	// candidates. It is keyed by canonical alert tracking key and persisted
	// with the alert manager's transition state.
	intentPending          map[string]IntentPendingState
	intentRuntimeTicks     map[string]time.Duration
	intentClock            func() time.Duration
	intentPolicies         AlertIntentPolicyDocument
	operatorIntentResolver OperatorIntentContextResolver
	backupIntentResolver   BackupIntentContextResolver
	resourceIntentResolver ResourceIntentIdentityResolver
	resourceIntentAwaited  bool // Start-up: the resolver is not installed yet, so overrides stored under registry IDs cannot be matched
	metricWindowProvider   MetricWindowProvider
	nodeDisksUnpolled      func(nodeID string) bool
	// Offline confirmation tracking
	// core is the authoritative transition state for the canonical
	// lifecycle (match-spec) family: the deterministic reducer owns
	// confirmations, pending runs, first-matched anchoring, recovery
	// gates, re-fire retention, and ack restoration for alerts that flow
	// through evaluateCanonicalLifecycleAlert and the poll-driven recovery
	// paths (docs/ALERT_ENGINE_EVOLUTION.md, Phase 2). Access under m.mu.
	core *reducer.State
	unifiedIncidentTracker
	hostTracker
	dockerTracker
	pmgTracker
	// Persistent acknowledgement state so quick alert rebuilds keep user acknowledgements
	ackState map[string]ackRecord
	// Canonical acknowledgement state is keyed by resource_id + spec_id so later
	// alert-ID migration can preserve user state across storage-key changes.
	ackStateByCanonical map[string]ackRecord
	// When HoldNotification last saw a recovery from a maintenance window that
	// could not be confirmed yet, by alert ID and start.
	maintenanceRecoveries map[string]time.Time
	// Flapping detection tracking
	flappingHistory map[string][]time.Time // Track state change times for flapping detection
	flappingActive  map[string]bool        // Track which alerts are currently in flapping state
	// Cleanup control
	cleanupStop chan struct{} // Signal to stop cleanup goroutine
	// Node display name caches. Proxmox nodes can share the same raw node name
	// across multiple configured instances, so keep instance-scoped entries in
	// addition to the legacy raw-name cache used by instance-less resources.
	nodeDisplayNames         map[string]string
	instanceNodeDisplayNames map[string]string
	// License checking for Pro-only alert features
	hasProFeature func(feature string) bool

	// Append-only alert event log (transitions + notification decisions).
	// Nil until EnableEventLog/SetEventLog; recording is then a no-op.
	eventLog atomic.Pointer[eventlog.Store]
	// eventHistoryAuthoritative becomes true only after legacy JSON history is
	// absent or has been durably imported. Reads keep using JSON while migration
	// is incomplete or the event store reports a write failure.
	eventHistoryAuthoritative atomic.Bool
	// One derived history fold per event store. Readers share catch-up work,
	// while live alert overlays remain fresh and outside this mutex.
	historyProjectionMu sync.Mutex
	historyProjection   *historyProjection
	// activeStateAuthoritative is true only when events.db owns restart state.
	// active-alerts.json remains an atomic recovery mirror, never a competing
	// source while the SQLite projection is healthy.
	activeStateAuthoritative atomic.Bool
	activeStateFailureEpoch  atomic.Uint64
	skipPersistedRestore     bool
	activeRecoveryReadable   atomic.Bool
	activeRecoveryWriteBlock atomic.Bool
	restoredAlertEpoch       atomic.Uint64
	// Restored backup occurrences stay visible, but cannot notify until a
	// successful backup evaluation confirms they are still overdue. Under mu.
	restoredBackupNotifications map[string]time.Time
	// One signal per occurrence waiting for a reading or a pause to end. Under mu.
	firingWaits map[string]firingWait

	// Cached timezone for quiet hours
	quietHoursLoc *time.Location
	now           func() time.Time
	stopOnce      sync.Once
	stopMu        sync.RWMutex
	stopping      bool
	workerWG      sync.WaitGroup
	// Callback admission is separate from checkpoint/worker admission: workers
	// finishing during Stop can still hand their last notification to the
	// delivery pipeline. Both admissions are protected by stopMu.
	callbacksClosed bool
	callbackWG      sync.WaitGroup
	// stopMu protects checkpoint worker admission and its coalesced request.
	// The worker releases stopMu before taking saveMu or the manager state lock.
	activeSaveRunning bool
	activeSavePending bool
	activeSaveContext string
}

type unifiedIncidentPendingMeta struct {
	resourceID     string
	typeKey        string
	isAvailability bool
}

// unifiedIncidentTracker holds batch-reconciliation confirmation and recovery
// state for provider-native unified resource incidents. Access under m.mu.
type unifiedIncidentTracker struct {
	unifiedIncidentConfirmations map[string]int                        // Track consecutive provider-incident observations before activation
	unifiedIncidentFirstSeen     map[string]time.Time                  // Preserve the first confirmed observation as lifecycle start
	unifiedIncidentPendingMeta   map[string]unifiedIncidentPendingMeta // Policy identity for pending provider-incident confirmations
	unifiedIncidentRecoveries    map[string]int                        // Track consecutive healthy observations before provider-incident recovery
	unifiedIncidentTrackingSince time.Time                             // Alerts last seen before this were restored and not read again yet
}

func newUnifiedIncidentTracker() unifiedIncidentTracker {
	return unifiedIncidentTracker{
		unifiedIncidentConfirmations: make(map[string]int),
		unifiedIncidentFirstSeen:     make(map[string]time.Time),
		unifiedIncidentPendingMeta:   make(map[string]unifiedIncidentPendingMeta),
		unifiedIncidentRecoveries:    make(map[string]int),
		unifiedIncidentTrackingSince: time.Now(),
	}
}

// hostTracker holds host-agent disk/sensor/SMART tracking and Proxmox node
// deduplication link state. Access under m.mu.
type hostTracker struct {
	hostDiskTempPendingContexts map[string]hostDiskTempContext     // Only live pending temperature runs; config saves need link/type identity
	hostNativeSensorPendingCtx  map[string]hostNativeSensorContext // Only live pending native sensor runs; config saves need the host's link identity
	hostSMARTRiskAbsences       map[string]int                     // Consecutive non-empty reports omitting a SMART risk resource
	kubernetesAbsences          map[string]kubernetesAbsence       // Consecutive reports without the pod or node of an open alert
	hostUnraidAbsences          map[string]int                     // Consecutive reports without the Unraid section of a host with an open array alert
	hostRAIDAbsences            map[string]int                     // Consecutive complete RAID inventories omitting an alerting array
	hostDiskTempAbsences        map[string]int                     // Track consecutive SMART reports missing a disk that holds temperature alert state
	// SMART counter snapshots let alert evaluation distinguish historical
	// counters from new disk errors. They are keyed by the canonical disk
	// resource ID and intentionally retain only the latest observation.
	smartCounterSnapshots map[string]smartCounterSnapshot
	// storageActivity is what each storage's polls said about being active.
	storageActivity map[string]storageActivity
	// Host agent deduplication: the Proxmox node each reporting host agent is
	// linked to and the usage metrics the agent evaluates for it. The node
	// releases only those metrics and keeps evaluating the rest itself.
	hostAgentNodeLinks map[string]hostAgentNodeLink // Host agent ID -> node link
	// Membership only: coverage stays in hostAgentNodeLinks. Both maps change
	// under m.mu, so node checks need not scan agents linked to other nodes.
	hostAgentsByNode map[string]map[string]struct{} // Node ID -> host agent IDs
	silentHostAgents map[string]silentHostAgent     // Agent ID -> the Proxmox resource whose readings judge its alerts meanwhile
	// Ordering survives link removal so an older in-flight report cannot restore it.
	hostAgentReportSeq   map[string]uint64
	hostAgentLinkApplied map[string]uint64
}

func newHostTracker() hostTracker {
	return hostTracker{
		hostDiskTempAbsences:  make(map[string]int),
		smartCounterSnapshots: make(map[string]smartCounterSnapshot),
		storageActivity:       make(map[string]storageActivity),
		hostAgentNodeLinks:    make(map[string]hostAgentNodeLink),
		hostAgentsByNode:      make(map[string]map[string]struct{}),
		silentHostAgents:      make(map[string]silentHostAgent),
		hostAgentReportSeq:    make(map[string]uint64),
		hostAgentLinkApplied:  make(map[string]uint64),
	}
}

// dockerTracker holds Docker container restart-loop and image-update delay
// tracking state. Access under m.mu.
type dockerTracker struct {
	dockerRestartTracking map[string]*dockerRestartRecord // Track restart counts and times for restart loop detection
	dockerUpdateFirstSeen map[string]time.Time            // Track when image updates were first detected for alert delay
	// Stable identity tracking prevents update-delay resets when host IDs churn.
	dockerUpdateFirstSeenByIdentity map[string]time.Time
	dockerUpdateIdentityOwner       map[string]string    // last reporting runtime, for scoped policy changes
	dockerUpdateLastObserved        map[string]time.Time // Resource and stable identity keys; activity, not pending age.
}

func newDockerTracker() dockerTracker {
	return dockerTracker{
		dockerRestartTracking:           make(map[string]*dockerRestartRecord),
		dockerUpdateFirstSeen:           make(map[string]time.Time),
		dockerUpdateFirstSeenByIdentity: make(map[string]time.Time),
		dockerUpdateIdentityOwner:       make(map[string]string),
		dockerUpdateLastObserved:        make(map[string]time.Time),
	}
}

// pmgTracker holds Proxmox Mail Gateway quarantine growth and mail-metric
// anomaly tracking state. Access under m.mu.
type pmgTracker struct {
	pmgQuarantineHistory map[string][]pmgQuarantineSnapshot // Track quarantine snapshots for growth detection
	pmgAnomalyTrackers   map[string]*pmgAnomalyTracker      // Track mail metrics for anomaly detection per PMG instance
}

func newPMGTracker() pmgTracker {
	return pmgTracker{
		pmgQuarantineHistory: make(map[string][]pmgQuarantineSnapshot),
		pmgAnomalyTrackers:   make(map[string]*pmgAnomalyTracker),
	}
}

type ackRecord struct {
	acknowledged bool
	user         string
	time         time.Time // When the alert was acknowledged
	inactiveAt   time.Time // When the alert was removed (zero if still active)
}

// NewManager creates a new alert manager using the global data directory.
// For multi-tenant deployments, use NewManagerWithDataDir instead.
func NewManager() *Manager {
	return NewManagerWithDataDir(utils.GetDataDir())
}

// ManagerOption adjusts how a Manager is constructed.
type ManagerOption func(*managerOptions)

type managerOptions struct {
	skipPersistedAlertRestore bool
	enableDurableAlertStore   bool
}

// WithoutPersistedAlertRestore starts the manager with an empty active-alert
// set instead of restoring active-alerts.json from disk. Mock mode uses this so
// a demo session never resurfaces alerts raised against real infrastructure:
// SetMockMode already clears active alerts when the toggle flips, but a process
// that starts with mock mode already enabled never runs that path and would
// otherwise reload the persisted real alerts.
func WithoutPersistedAlertRestore() ManagerOption {
	return func(opts *managerOptions) {
		opts.skipPersistedAlertRestore = true
	}
}

// WithDurableAlertStore enables the SQLite lifecycle/event store during
// construction, before escalation and periodic persistence workers start.
// Production managers use this so restart authority is settled before any
// alert can be evaluated, escalated, or delivered.
func WithDurableAlertStore() ManagerOption {
	return func(opts *managerOptions) {
		opts.enableDurableAlertStore = true
	}
}

// NewManagerWithDataDir creates a new alert manager with a custom data directory.
// This enables tenant-scoped alert persistence in multi-tenant deployments.
func NewManagerWithDataDir(dataDir string, options ...ManagerOption) *Manager {
	opts := managerOptions{}
	for _, option := range options {
		if option != nil {
			option(&opts)
		}
	}

	if strings.TrimSpace(dataDir) == "" {
		dataDir = utils.GetDataDir()
	}

	alertsDir := filepath.Join(dataDir, "alerts")
	m := &Manager{
		alertsDir:                alertsDir,
		activeAlerts:             make(map[string]*Alert),
		activeAlertAlias:         make(map[string]string),
		activeRecoveryState:      make(map[string]*Alert),
		historyManager:           NewHistoryManager(alertsDir),
		callbacks:                newCallbackBus(),
		escalationStop:           make(chan struct{}),
		alertRateLimit:           make(map[string][]time.Time),
		recentAlerts:             make(map[string]*Alert),
		suppressedUntil:          make(map[string]time.Time),
		recentlyResolved:         make(map[string]*ResolvedAlert),
		resolvedAlias:            make(map[string]string),
		intentPending:            make(map[string]IntentPendingState),
		intentRuntimeTicks:       make(map[string]time.Duration),
		intentPolicies:           NewAlertIntentPolicyDocument(),
		core:                     reducer.NewState(),
		unifiedIncidentTracker:   newUnifiedIncidentTracker(),
		hostTracker:              newHostTracker(),
		dockerTracker:            newDockerTracker(),
		pmgTracker:               newPMGTracker(),
		ackState:                 make(map[string]ackRecord),
		ackStateByCanonical:      make(map[string]ackRecord),
		flappingHistory:          make(map[string][]time.Time),
		flappingActive:           make(map[string]bool),
		cleanupStop:              make(chan struct{}),
		nodeDisplayNames:         make(map[string]string),
		instanceNodeDisplayNames: make(map[string]string),
		now:                      time.Now,
		config:                   DefaultAlertConfig(),
		skipPersistedRestore:     opts.skipPersistedAlertRestore,
	}
	intentClockEpoch := time.Now()
	m.intentClock = func() time.Duration {
		return time.Since(intentClockEpoch)
	}

	// Load saved active alerts
	if opts.skipPersistedAlertRestore {
		log.Info().Msg("skipping persisted active alert restore")
	} else if err := m.LoadActiveAlerts(); err != nil {
		log.Error().Err(err).Msg("failed to load active alerts")
	}
	if opts.enableDurableAlertStore {
		m.EnableEventLog()
	}

	// Start background workers.
	m.workerWG.Add(3)
	go func() {
		defer m.workerWG.Done()
		m.escalationChecker()
	}()
	go func() {
		defer m.workerWG.Done()
		m.periodicSaveAlerts()
	}()
	go func() {
		defer m.workerWG.Done()
		m.trackingMapCleanup()
	}()

	return m
}

// SetLicenseChecker sets the function used to check Pro license features.
// This enables gating Pro-only alert features like update alerts.
func (m *Manager) SetLicenseChecker(checker func(feature string) bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hasProFeature = checker
}
