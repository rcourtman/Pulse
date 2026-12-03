package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/pkg/aicontracts"
)

const patrolInvestigationTelemetryFile = "patrol_investigation_telemetry.json"
const patrolInvestigationTelemetryLimit = 100000

// Only these fields reach the independent local ledger. Keys are SHA-256 of
// tenant + run identity, used locally for replay and lifecycle reconciliation.
// Neither keys nor timestamps are exported. There is no customer text here.
type PatrolInvestigationMeasurement struct {
	CompletedAt time.Time                              `json:"completed_at"`
	Outcome     string                                 `json:"outcome"`
	Handoff     aicontracts.InvestigationHandoffReason `json:"handoff,omitempty"`
}

type patrolInvestigationLedger struct {
	Version                int                                       `json:"version"`
	ObservedSince          time.Time                                 `json:"observed_since"`
	ReplayFloor            time.Time                                 `json:"replay_floor,omitempty"`
	CoverageUncertainUntil time.Time                                 `json:"coverage_uncertain_until,omitempty"`
	Runs                   map[string]PatrolInvestigationMeasurement `json:"runs"`
}

type PatrolInvestigationTelemetrySummary struct {
	Available       bool
	ObservationDays int
	Runs            int
	Outcomes        map[string]int
	Handoffs        map[aicontracts.InvestigationHandoffReason]int
}

// All ConfigPersistence instances for this installation share serialization
// and failed writes. A failed observation stays pending and makes coverage
// unavailable until all pending observations have been durably written.
type pendingPatrolInvestigationMeasurement struct {
	measurement PatrolInvestigationMeasurement
	fromReplay  bool
}

type patrolInvestigationLedgerState struct {
	sync.Mutex
	pending             map[string]pendingPatrolInvestigationMeasurement
	writeFailed         bool
	initFailed          bool
	startupFloorEnsured bool
	minReplayFloor      time.Time
}

var patrolInvestigationLedgerStates sync.Map

func (c *ConfigPersistence) patrolInvestigationLedgerPath() string {
	return filepath.Join(c.SharedInstallationDataDir(), patrolInvestigationTelemetryFile)
}

func (c *ConfigPersistence) patrolInvestigationLedgerState() *patrolInvestigationLedgerState {
	state, _ := patrolInvestigationLedgerStates.LoadOrStore(c.patrolInvestigationLedgerPath(), &patrolInvestigationLedgerState{pending: map[string]pendingPatrolInvestigationMeasurement{}})
	return state.(*patrolInvestigationLedgerState)
}

func canonicalInvestigationMeasurementOutcome(outcome aicontracts.InvestigationOutcome, status aicontracts.InvestigationStatus) string {
	switch outcome {
	case aicontracts.OutcomeResolved, aicontracts.OutcomeFixQueued, aicontracts.OutcomeFixExecuted,
		aicontracts.OutcomeFixFailed, aicontracts.OutcomeFixRejected, aicontracts.OutcomeFixVerified,
		aicontracts.OutcomeFixVerificationFailed, aicontracts.OutcomeFixVerificationUnknown,
		aicontracts.OutcomeNeedsAttention, aicontracts.OutcomeCannotFix, aicontracts.OutcomeTimedOut,
		aicontracts.OutcomeUnclassified, aicontracts.OutcomeInterrupted:
		return string(outcome)
	default:
		if status == aicontracts.InvestigationStatusFailed {
			return "failed"
		}
		return string(aicontracts.OutcomeUnclassified)
	}
}

var maxPatrolInvestigationLedgerBytes int64 = 32 << 20

func (c *ConfigPersistence) loadPatrolInvestigationLedgerLocked() (*patrolInvestigationLedger, error) {
	raw, err := readLimitedRegularFileFS(c.fs, c.patrolInvestigationLedgerPath(), maxPatrolInvestigationLedgerBytes)
	if err != nil {
		return nil, err
	}
	var ledger patrolInvestigationLedger
	if err := json.Unmarshal(raw, &ledger); err != nil {
		return nil, err
	}
	if ledger.Version != 1 || ledger.ObservedSince.IsZero() || ledger.Runs == nil || len(ledger.Runs) > patrolInvestigationTelemetryLimit {
		return nil, fmt.Errorf("invalid investigation telemetry ledger")
	}
	if !ledger.ReplayFloor.IsZero() && ledger.ReplayFloor.Before(ledger.ObservedSince) {
		return nil, fmt.Errorf("invalid investigation telemetry ledger replay floor")
	}
	for key, run := range ledger.Runs {
		decoded, err := hex.DecodeString(key)
		handoff := run.Outcome == string(aicontracts.OutcomeNeedsAttention) || run.Outcome == string(aicontracts.OutcomeCannotFix)
		if err != nil || len(decoded) != sha256.Size || run.CompletedAt.IsZero() ||
			run.CompletedAt.Before(ledger.ObservedSince) ||
			(run.Outcome != "failed" && canonicalInvestigationMeasurementOutcome(aicontracts.InvestigationOutcome(run.Outcome), "") != run.Outcome) ||
			(handoff && !run.Handoff.Valid()) || (!handoff && run.Handoff != "") {
			return nil, fmt.Errorf("invalid investigation measurement")
		}
	}
	return &ledger, nil
}

func (c *ConfigPersistence) savePatrolInvestigationLedgerLocked(ledger *patrolInvestigationLedger) error {
	return c.savePatrolInvestigationLedgerWithSyncLocked(ledger, false)
}

func (c *ConfigPersistence) savePatrolInvestigationLedgerWithSyncLocked(ledger *patrolInvestigationLedger, durable bool) error {
	raw, err := json.Marshal(ledger)
	if err != nil {
		return err
	}
	if int64(len(raw)) > maxPatrolInvestigationLedgerBytes {
		return fmt.Errorf("%w: investigation telemetry ledger is %d bytes (limit %d)", ErrFileTooLarge, len(raw), maxPatrolInvestigationLedgerBytes)
	}
	// Measurements are independent runtime history, not importable settings.
	// An unrelated configuration rollback must not discard observations.
	if durable {
		return writeConfigFileAtomicDurable(c.fs, c.patrolInvestigationLedgerPath(), raw, 0600)
	}
	return writeConfigFileAtomic(c.fs, c.patrolInvestigationLedgerPath(), raw, 0600)
}

// EnsurePatrolInvestigationTelemetry begins a new, explicitly partial window.
// It never backfills pre-upgrade sessions from a capped history or findings.
// Existing corrupt/unavailable history must not become a healthy empty ledger.
func (c *ConfigPersistence) EnsurePatrolInvestigationTelemetry(now time.Time) error {
	_, err := c.ensurePatrolInvestigationTelemetry(nil, now, false, 0)
	return err
}

// EnsurePatrolInvestigationTelemetryWithRootConsent initializes the ledger ONLY
// inside AcquireRootActivityConsentBarrier after confirming root telemetry
// consent at expectedConsentGen.
func (c *ConfigPersistence) EnsurePatrolInvestigationTelemetryWithRootConsent(root *ConfigPersistence, now time.Time, expectedConsentGen uint64) (bool, error) {
	if root == nil {
		root = c
	}
	return c.ensurePatrolInvestigationTelemetry(root, now, true, expectedConsentGen)
}

func (c *ConfigPersistence) ensurePatrolInvestigationTelemetry(root *ConfigPersistence, now time.Time, checkConsent bool, expectedConsentGen uint64) (bool, error) {
	// Strict lock order: c.systemSettingsMu -> authEnvMu -> c.mu -> patrolState -> root.activityConsentMu.
	c.mu.Lock()
	defer c.mu.Unlock()
	state := c.patrolInvestigationLedgerState()
	state.Lock()
	defer state.Unlock()
	if checkConsent {
		consentOwner := root
		if consentOwner == nil {
			consentOwner = c
		}
		releaseActivityBarrier := AcquireRootActivityConsentBarrier(consentOwner.configDir)
		defer releaseActivityBarrier()
		if consentOwner.confirmTopologyDiskConsentAtGenLocked(expectedConsentGen) != topologyConsentConfirmed {
			return false, nil
		}
	}
	if existing, err := c.loadPatrolInvestigationLedgerLocked(); !os.IsNotExist(err) {
		if err != nil {
			state.initFailed = true
			return false, err
		}
		// On consented startup initialization, advance ReplayFloor to at least now
		// durably so runs completed during a prior PULSE_TELEMETRY=false process
		// run (where zero telemetry files may be written) or before an interrupted
		// opt-in can never be backfilled into the ledger by startup replay.
		floor := existing.ReplayFloor
		if checkConsent && !state.startupFloorEnsured {
			if now.UTC().After(state.minReplayFloor) {
				state.minReplayFloor = now.UTC()
			}
			if now.UTC().After(floor) {
				floor = now.UTC()
			}
		}
		if state.minReplayFloor.After(floor) {
			floor = state.minReplayFloor
		}
		if floor.Before(existing.ObservedSince) {
			floor = existing.ObservedSince
		}
		if floor.After(existing.ReplayFloor) {
			existing.ReplayFloor = floor
			if saveErr := c.savePatrolInvestigationLedgerWithSyncLocked(existing, true); saveErr != nil {
				state.initFailed = true
				return false, saveErr
			}
		}
		state.initFailed = false
		state.startupFloorEnsured = true
		return true, nil
	}
	replayFloor := now.UTC()
	if state.minReplayFloor.After(replayFloor) {
		replayFloor = state.minReplayFloor
	}
	if err := c.savePatrolInvestigationLedgerLocked(&patrolInvestigationLedger{Version: 1, ObservedSince: now.UTC(), ReplayFloor: replayFloor, Runs: map[string]PatrolInvestigationMeasurement{}}); err != nil {
		state.initFailed = true
		return false, err
	}
	state.initFailed = false
	state.startupFloorEnsured = true
	return true, nil
}

// ClearPendingPatrolInvestigationMeasurements discards in-memory pending
// investigation measurements on telemetry opt-out without touching disk.
func (c *ConfigPersistence) ClearPendingPatrolInvestigationMeasurements() {
	if c == nil {
		return
	}
	state := c.patrolInvestigationLedgerState()
	state.Lock()
	clear(state.pending)
	state.writeFailed = false
	state.startupFloorEnsured = false
	state.Unlock()
}

// AdvancePatrolInvestigationReplayFloorIfConsented advances the durable replay
// boundary for an existing ledger when telemetry consent is re-enabled so
// subsequent startup replays never ingest investigations completed during opt-out.
func (c *ConfigPersistence) AdvancePatrolInvestigationReplayFloorIfConsented(now time.Time) error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.advancePatrolInvestigationReplayFloorIfConsentedLocked(now)
}

// advancePatrolInvestigationReplayFloorIfConsentedLocked advances the durable
// replay floor while the caller already holds c.mu.Lock().
func (c *ConfigPersistence) advancePatrolInvestigationReplayFloorIfConsentedLocked(now time.Time) error {
	if c == nil {
		return nil
	}
	floor := now.UTC()
	state := c.patrolInvestigationLedgerState()
	state.Lock()
	defer state.Unlock()
	if floor.After(state.minReplayFloor) {
		state.minReplayFloor = floor
	}
	releaseActivityBarrier := AcquireRootActivityConsentBarrier(c.configDir)
	defer releaseActivityBarrier()
	if c.confirmTopologyDiskConsentAtGenLocked(TelemetryConsentGeneration()) != topologyConsentConfirmed {
		return nil
	}
	ledger, err := c.loadPatrolInvestigationLedgerLocked()
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if !floor.After(ledger.ReplayFloor) && !floor.After(ledger.ObservedSince) {
		return nil
	}
	if floor.Before(ledger.ObservedSince) {
		floor = ledger.ObservedSince
	}
	if floor.After(ledger.ReplayFloor) {
		ledger.ReplayFloor = floor
		return c.savePatrolInvestigationLedgerWithSyncLocked(ledger, true)
	}
	return nil
}

// advancePatrolInvestigationReplayFloorBeforeOptIn durably advances an existing
// valid ledger's ReplayFloor BEFORE enabled consent is committed on disk (or a
// durable consent import fence is cleared). If the ledger is absent or already
// corrupt (so startup replay will refuse it anyway), it returns nil. If saving
// a valid existing ledger fails, the error is returned so the caller can abort
// opt-in publication rather than exposing opted-out runs to replay.
func (c *ConfigPersistence) advancePatrolInvestigationReplayFloorBeforeOptIn(now time.Time) error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.advancePatrolInvestigationReplayFloorBeforeOptInLocked(now)
}

func (c *ConfigPersistence) advancePatrolInvestigationReplayFloorBeforeOptInLocked(now time.Time) error {
	if c == nil || c.isTelemetryEnvForcedOff() {
		return nil
	}
	floor := now.UTC()
	state := c.patrolInvestigationLedgerState()
	state.Lock()
	defer state.Unlock()
	ledger, err := c.loadPatrolInvestigationLedgerLocked()
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		// A corrupt/unreadable ledger already fails closed in loadPatrolInvestigationLedgerLocked
		// and cannot replay investigations; do not block settings saves on corrupt history.
		return nil
	}
	if floor.Before(ledger.ObservedSince) {
		floor = ledger.ObservedSince
	}
	if floor.After(ledger.ReplayFloor) {
		ledger.ReplayFloor = floor
		if err := c.savePatrolInvestigationLedgerWithSyncLocked(ledger, true); err != nil {
			return err
		}
	}
	if floor.After(state.minReplayFloor) {
		state.minReplayFloor = floor
	}
	return nil
}

// RecordPatrolInvestigationMeasurement upserts one closed run, regardless of
// whether its finding still exists. Replays and later action verification
// replace its current outcome rather than incrementing a second counter.
func (c *ConfigPersistence) RecordPatrolInvestigationMeasurement(orgID string, session *aicontracts.InvestigationSession, now time.Time) error {
	return c.RecordPatrolInvestigationMeasurements(orgID, []*aicontracts.InvestigationSession{session}, now)
}

// RecordPatrolInvestigationMeasurementWithRootConsent records one closed run
// ONLY when root telemetry consent is confirmed through completion of the write.
func (c *ConfigPersistence) RecordPatrolInvestigationMeasurementWithRootConsent(root *ConfigPersistence, orgID string, session *aicontracts.InvestigationSession, now time.Time, expectedConsentGen uint64) (bool, error) {
	if root == nil {
		root = c
	}
	return c.recordPatrolInvestigationMeasurements(root, orgID, []*aicontracts.InvestigationSession{session}, now, true, expectedConsentGen, false)
}

// RecordPatrolInvestigationMeasurements replays startup history with one read
// and atomic write, rather than rewriting the full ledger for every session.
func (c *ConfigPersistence) RecordPatrolInvestigationMeasurements(orgID string, sessions []*aicontracts.InvestigationSession, now time.Time) error {
	_, err := c.recordPatrolInvestigationMeasurements(nil, orgID, sessions, now, false, 0, false)
	return err
}

// RecordPatrolInvestigationMeasurementsWithRootConsent replays startup closed
// investigation runs ONLY inside AcquireRootActivityConsentBarrier after
// confirming root telemetry consent at expectedConsentGen (opted-out runs
// neither write to disk nor buffer into pending memory). Startup replay never
// imports pre-floor runs or mutates pre-floor outcomes, and marks 30-day
// coverage uncertain when an unrecorded run falls inside [ObservedSince, ReplayFloor).
func (c *ConfigPersistence) RecordPatrolInvestigationMeasurementsWithRootConsent(root *ConfigPersistence, orgID string, sessions []*aicontracts.InvestigationSession, now time.Time, expectedConsentGen uint64) (bool, error) {
	if root == nil {
		root = c
	}
	return c.recordPatrolInvestigationMeasurements(root, orgID, sessions, now, true, expectedConsentGen, true)
}

// Capability metadata describes the estate. It is a fallback only when the
// investigation did not record a specific reason for handing back the work.
func investigationMeasurementHandoff(session *aicontracts.InvestigationSession, outcome string) aicontracts.InvestigationHandoffReason {
	if outcome != string(aicontracts.OutcomeNeedsAttention) && outcome != string(aicontracts.OutcomeCannotFix) {
		return ""
	}
	if reason := session.HandoffReason; reason.Valid() && reason != aicontracts.HandoffUnspecified {
		return reason
	}
	switch {
	case session.Action != nil && session.Action.State == "expired":
		return aicontracts.HandoffActionExpired
	case session.CommandsDisabled != nil:
		return aicontracts.HandoffCommandsDisabled
	case session.GuestActionsUnavailable != nil:
		return aicontracts.HandoffGuestActionsUnavailable
	default:
		return aicontracts.HandoffUnspecified
	}
}

func (c *ConfigPersistence) recordPatrolInvestigationMeasurements(root *ConfigPersistence, orgID string, sessions []*aicontracts.InvestigationSession, now time.Time, checkConsent bool, expectedConsentGen uint64, isReplay bool) (recorded bool, retErr error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	state := c.patrolInvestigationLedgerState()
	state.Lock()
	defer state.Unlock()
	if checkConsent {
		consentOwner := root
		if consentOwner == nil {
			consentOwner = c
		}
		releaseActivityBarrier := AcquireRootActivityConsentBarrier(consentOwner.configDir)
		defer releaseActivityBarrier()
		if consentOwner.confirmTopologyDiskConsentAtGenLocked(expectedConsentGen) != topologyConsentConfirmed {
			return false, nil
		}
	}
	defer func() {
		if retErr != nil {
			state.writeFailed = true
		}
	}()
	for _, session := range sessions {
		if session == nil || session.ID == "" || session.CompletedAt == nil || session.CompletedAt.IsZero() ||
			(session.Status != aicontracts.InvestigationStatusCompleted && session.Status != aicontracts.InvestigationStatusFailed && session.Status != aicontracts.InvestigationStatusNeedsAttention) {
			continue
		}
		outcome := canonicalInvestigationMeasurementOutcome(session.Outcome, session.Status)
		reason := investigationMeasurementHandoff(session, outcome)
		key := sha256.Sum256([]byte(orgID + "\x00" + session.ID))
		keyHex := hex.EncodeToString(key[:])
		entryFromReplay := isReplay
		if existingPending, hasPending := state.pending[keyHex]; hasPending && !existingPending.fromReplay && isReplay {
			entryFromReplay = false
		}
		state.pending[keyHex] = pendingPatrolInvestigationMeasurement{
			measurement: PatrolInvestigationMeasurement{CompletedAt: session.CompletedAt.UTC(), Outcome: outcome, Handoff: reason},
			fromReplay:  entryFromReplay,
		}
	}
	if len(state.pending) == 0 {
		return false, nil
	}
	ledger, err := c.loadPatrolInvestigationLedgerLocked()
	if err != nil {
		return false, err
	}
	cutoff := now.UTC().Add(-30 * 24 * time.Hour)
	changed := false
	for key, run := range ledger.Runs {
		if run.CompletedAt.Before(cutoff) {
			delete(ledger.Runs, key)
			changed = true
		}
	}
	replayFloor := ledger.ObservedSince
	if ledger.ReplayFloor.After(replayFloor) {
		replayFloor = ledger.ReplayFloor
	}
	if state.minReplayFloor.After(replayFloor) {
		replayFloor = state.minReplayFloor
		if !replayFloor.Before(ledger.ObservedSince) && replayFloor.After(ledger.ReplayFloor) {
			ledger.ReplayFloor = replayFloor
			changed = true
		}
	}
	for key, pendingEntry := range state.pending {
		run := pendingEntry.measurement
		entryFromReplay := pendingEntry.fromReplay
		previous, exists := ledger.Runs[key]
		if exists {
			run.CompletedAt = previous.CompletedAt
			if entryFromReplay && previous.CompletedAt.Before(replayFloor) {
				// High #5/#6: Preserve per-entry replay provenance even across a
				// failed replay retried by a later live callback. Never import an
				// opted-out outcome/handoff mutation for a pre-floor run.
				continue
			}
		}
		minAllowed := ledger.ObservedSince
		if !exists && replayFloor.After(minAllowed) {
			minAllowed = replayFloor
		}
		if !exists && entryFromReplay && !run.CompletedAt.Before(ledger.ObservedSince) && run.CompletedAt.Before(minAllowed) && !run.CompletedAt.Before(cutoff) && !run.CompletedAt.After(now) {
			// Medium #4 / High #5: An unrecorded replay run falls inside
			// [ObservedSince, ReplayFloor). Refuse to import it AND mark
			// 30-day coverage unavailable until this run ages out.
			uncertainUntil := run.CompletedAt.UTC().Add(30 * 24 * time.Hour)
			if uncertainUntil.After(ledger.CoverageUncertainUntil) {
				ledger.CoverageUncertainUntil = uncertainUntil
				changed = true
			}
			continue
		}
		if !run.CompletedAt.Before(minAllowed) && !run.CompletedAt.Before(cutoff) && !run.CompletedAt.After(now) {
			changed = changed || !exists || !previous.CompletedAt.Equal(run.CompletedAt) || previous.Outcome != run.Outcome || previous.Handoff != run.Handoff
			ledger.Runs[key] = run
		}
	}
	if len(ledger.Runs) > patrolInvestigationTelemetryLimit {
		return false, fmt.Errorf("investigation measurement capacity exceeded")
	}
	if changed || state.writeFailed || state.initFailed {
		if err := c.savePatrolInvestigationLedgerWithSyncLocked(ledger, state.initFailed); err != nil {
			return false, err
		}
	}
	clear(state.pending)
	state.writeFailed = false
	state.initFailed = false
	return true, nil
}

// PatrolInvestigationTelemetry reports only a complete successful ledger read.
// Observation days are elapsed age, not uptime; a new window may be zero days.
func (c *ConfigPersistence) PatrolInvestigationTelemetry(now time.Time) PatrolInvestigationTelemetrySummary {
	return c.patrolInvestigationTelemetry(now, false)
}

// PatrolInvestigationTelemetryReadOnly summarizes the investigation ledger
// without writing lazy-retention prunes back to disk. Used by Settings preview
// and opted-out snapshots so preview writes zero bytes even when expired runs
// exist in an existing ledger.
func (c *ConfigPersistence) PatrolInvestigationTelemetryReadOnly(now time.Time) PatrolInvestigationTelemetrySummary {
	return c.patrolInvestigationTelemetry(now, true)
}

func (c *ConfigPersistence) patrolInvestigationTelemetry(now time.Time, readOnly bool) PatrolInvestigationTelemetrySummary {
	result := PatrolInvestigationTelemetrySummary{}
	c.mu.Lock()
	defer c.mu.Unlock()
	state := c.patrolInvestigationLedgerState()
	state.Lock()
	defer state.Unlock()
	if len(state.pending) > 0 || state.initFailed || state.writeFailed {
		return result
	}
	ledger, err := c.loadPatrolInvestigationLedgerLocked()
	if err != nil || ledger.ObservedSince.After(now) {
		return result
	}
	// Lazy retention runs even on a read with no subsequent investigations,
	// except in read-only preview/opted-out mode where zero disk writes are allowed.
	cutoff := now.UTC().Add(-30 * 24 * time.Hour)
	pruned := false
	for key, run := range ledger.Runs {
		if run.CompletedAt.Before(cutoff) {
			delete(ledger.Runs, key)
			pruned = true
		}
	}
	if pruned && !readOnly {
		if err := c.savePatrolInvestigationLedgerLocked(ledger); err != nil {
			return result
		}
	}
	if !ledger.CoverageUncertainUntil.IsZero() && now.UTC().Before(ledger.CoverageUncertainUntil) {
		return result
	}
	result.Available = true
	result.ObservationDays = min(30, int(now.Sub(ledger.ObservedSince).Hours()/24))
	result.Outcomes = map[string]int{}
	result.Handoffs = map[aicontracts.InvestigationHandoffReason]int{}
	for _, run := range ledger.Runs {
		if run.CompletedAt.Before(cutoff) || run.CompletedAt.After(now) {
			continue
		}
		result.Runs++
		result.Outcomes[run.Outcome]++
		if run.Handoff != "" {
			result.Handoffs[run.Handoff]++
		}
	}
	return result
}
