package alerts

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/eventlog"
	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/reducer"
	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationaltrust"
	"github.com/rcourtman/pulse-go-rewrite/internal/utils"
	"github.com/rs/zerolog/log"
)

func (m *Manager) saveActiveAlertsAsync(context string) {
	if m.queueActiveAlertsSave(context) {
		go m.runActiveAlertsSaveWorker(m.SaveActiveAlerts)
	}
}

// queueActiveAlertsSave reserves at most one worker and one follow-up snapshot.
// Callers may hold m.mu; never wait for a checkpoint under stopMu.
func (m *Manager) queueActiveAlertsSave(context string) bool {
	m.stopMu.Lock()
	defer m.stopMu.Unlock()
	if m.stopping {
		return false
	}
	m.activeSavePending = true
	m.activeSaveContext = context
	if m.activeSaveRunning {
		return false
	}
	m.activeSaveRunning = true
	// Add under the shutdown admission lock, before Stop can begin waiting.
	m.workerWG.Add(1)
	return true
}

// Each pass takes a fresh snapshot. Requests arriving during a pass mark
// one follow-up, not another goroutine/full snapshot per mutation. No timer
// delays alert persistence, and lifecycle events remain independently durable.
func (m *Manager) runActiveAlertsSaveWorker(save func() error) {
	defer m.workerWG.Done()
	for {
		m.stopMu.Lock()
		if m.stopping || !m.activeSavePending {
			m.activeSaveRunning = false
			m.activeSavePending = false
			m.activeSaveContext = ""
			m.stopMu.Unlock()
			// Stop drains this in-flight worker and owns the final synchronous
			// checkpoint; do not drain redundant queued snapshots at shutdown.
			return
		}
		context := m.activeSaveContext
		m.activeSavePending = false
		m.activeSaveContext = ""
		m.stopMu.Unlock()

		// Recover per pass so a failed checkpoint cannot strand later requests
		// or leave worker admission permanently occupied. Retry only on another
		// request (or the existing periodic/shutdown save), never in a busy loop.
		func() {
			defer func() {
				if r := recover(); r != nil {
					log.Error().
						Interface("panic", r).
						Str("context", context).
						Msg("Panic in SaveActiveAlerts goroutine")
				}
			}()
			if err := save(); err != nil {
				log.Error().
					Err(err).
					Str("context", context).
					Msg("Failed to save active alerts")
			}
		}()
	}
}

// SaveActiveAlerts persists active alerts to disk.
func (m *Manager) SaveActiveAlerts() error {
	return m.saveActiveAlerts(false)
}

func (m *Manager) saveActiveAlerts(forceMirror bool) error {
	// Serialize snapshots and writes so concurrent async saves cannot
	// overwrite newer state with an older snapshot.
	var savedMessage string
	var savedCount int
	var diagnostics notificationPolicyDiagnostics
	m.saveMu.Lock()
	defer func() {
		m.saveMu.Unlock()
		diagnostics.emit()
		// The checkpoint is already complete. Do not make another save
		// (for example the periodic checkpoint) wait for its diagnostic.
		if savedMessage != "" {
			log.Debug().Int("count", savedCount).Msg(savedMessage)
		}
	}()

	const maxCheckpointAttempts = 8
	for attempt := 0; attempt < maxCheckpointAttempts; attempt++ {
		failureEpoch := m.activeStateFailureEpoch.Load()
		store := m.eventLogStore()
		if store != nil && (m.activeStateDegraded() || m.activeRecoveryIncomplete()) {
			boundary := store.JournalBoundary()
			alerts := m.snapshotActiveAlerts()
			markerErr, mirrorErr := m.writeDegradedActiveStateWithDiagnostics(alerts, errors.New("SQLite active alert state remains degraded"), &diagnostics, boundary)
			intentErr := m.saveIntentPendingSnapshot()
			if err := errors.Join(markerErr, mirrorErr, intentErr); err != nil {
				return fmt.Errorf("failed to checkpoint degraded active alert recovery state: %w", err)
			}
			return nil
		}
		revision := int64(0)
		if store != nil {
			var err error
			revision, err = store.ActiveStateRevision()
			if err != nil {
				boundary := store.JournalBoundary()
				alerts := m.snapshotActiveAlerts()
				markerErr, mirrorErr := m.writeDegradedActiveStateWithDiagnostics(alerts, err, &diagnostics, boundary)
				if recoveryErr := errors.Join(markerErr, mirrorErr); recoveryErr != nil {
					return errors.Join(err, recoveryErr)
				}
				return fmt.Errorf("failed to read SQLite active alert revision: %w", err)
			}
		}

		boundary := store.JournalBoundary()
		alerts := m.snapshotActiveAlerts()
		if store == nil {
			mirrorErr := m.writeActiveAlertsRecoveryMirrorWithDiagnostics(alerts, &diagnostics, boundary)
			intentErr := m.saveIntentPendingSnapshot()
			if err := errors.Join(mirrorErr, intentErr); err != nil {
				return err
			}
			savedMessage, savedCount = "saved active alert recovery mirror", len(alerts)
			return nil
		}

		snapshots, err := activeStateSnapshots(alerts)
		if err != nil {
			markerErr, degradedMirrorErr := m.writeDegradedActiveStateWithDiagnostics(alerts, err, &diagnostics, boundary)
			if recoveryErr := errors.Join(markerErr, degradedMirrorErr); recoveryErr != nil {
				return errors.Join(err, recoveryErr)
			}
			return err
		}
		replaced, err := store.ReplaceActiveStateIfRevision(snapshots, revision)
		if err != nil {
			markerErr, degradedMirrorErr := m.writeDegradedActiveStateWithDiagnostics(alerts, err, &diagnostics, boundary)
			if recoveryErr := errors.Join(markerErr, degradedMirrorErr); recoveryErr != nil {
				return errors.Join(err, recoveryErr)
			}
			return fmt.Errorf("failed to checkpoint active alerts in SQLite: %w", err)
		}
		if !replaced {
			// A lifecycle event committed after this snapshot began. Retry from
			// the manager's current state instead of overwriting that newer event.
			continue
		}
		if m.activeStateFailureEpoch.Load() != failureEpoch {
			// A lifecycle append failed while this checkpoint was in flight.
			// Retry from current manager state so a stale snapshot cannot clear
			// the degradation marker or replace the recovery projection.
			continue
		}
		m.activeStateAuthoritative.Store(true)
		var mirrorErr error
		if forceMirror || !m.canSkipHealthyRecoveryMirror(alerts, boundary) {
			mirrorErr = m.writeActiveAlertsRecoveryMirrorWithDiagnostics(alerts, &diagnostics, boundary)
		}
		intentErr := m.saveIntentPendingSnapshot()
		if err := errors.Join(mirrorErr, intentErr); err != nil {
			return fmt.Errorf("SQLite active alert checkpoint succeeded but recovery persistence failed: %w", err)
		}
		savedMessage, savedCount = "saved active alerts to durable state and recovery mirror", len(alerts)
		return nil
	}

	return fmt.Errorf("active alert checkpoint changed during %d consecutive attempts", maxCheckpointAttempts)
}

func (m *Manager) snapshotActiveAlerts() []*Alert {
	m.mu.RLock()
	alerts := make([]*Alert, 0, len(m.activeAlerts))
	for _, alert := range m.activeAlerts {
		if alert == nil {
			continue
		}
		alerts = append(alerts, cloneDurableActiveAlert(alert))
	}
	m.mu.RUnlock()
	return alerts
}

// cloneDurableActiveAlert owns the recovery fields without copying the live
// metric status. That status changes with every observation; it belongs only
// in the live projection and must not make an unchanged checkpoint differ.
func cloneDurableActiveAlert(alert *Alert) *Alert {
	durable := *alert
	durable.MetricStatus = nil
	clone := durable.Clone()
	backfillCanonicalIdentity(clone)
	clone.ID = exportedAlertID(clone, clone.ID)
	return clone
}

func (m *Manager) writeActiveAlertsRecoveryMirror(alerts []*Alert, boundaries ...eventlog.JournalBoundary) error {
	return m.writeActiveAlertsRecoveryMirrorWithDiagnostics(alerts, nil, boundaries...)
}

func (m *Manager) writeActiveAlertsRecoveryMirrorWithDiagnostics(alerts []*Alert, diagnostics *notificationPolicyDiagnostics, boundaries ...eventlog.JournalBoundary) error {
	var localDiagnostics notificationPolicyDiagnostics
	target := diagnostics
	if target == nil {
		target = &localDiagnostics
	}
	m.recoveryMirrorMu.Lock()
	err := m.writeActiveAlertsRecoveryMirrorLocked(alerts, target, boundaries...)
	m.recoveryMirrorMu.Unlock()
	if diagnostics == nil {
		localDiagnostics.emit()
	}
	return err
}

// activeAlertsWithinRecoveryFileLimit returns the alerts a recovery file can
// carry, given the encoded size of the file that holds all of them. Startup
// refuses a marker or mirror above maxActiveAlertsFileSizeBytes, so a writer
// must never produce one. The largest records are left out until the rest fits.
func activeAlertsWithinRecoveryFileLimit(alerts []*Alert, encoded int, diagnostics *notificationPolicyDiagnostics) []*Alert {
	excess := int64(encoded) - maxActiveAlertsFileSizeBytes
	if excess <= 0 || len(alerts) == 0 {
		return alerts
	}
	records := make([][]byte, len(alerts))
	largestFirst := make([]int, len(alerts))
	for i, alert := range alerts {
		largestFirst[i] = i
		records[i], _ = json.Marshal(alert)
	}
	// Equal sizes fall back to the record bytes so the same alert set always
	// yields the same file, whatever order the snapshot arrived in.
	sort.Slice(largestFirst, func(i, j int) bool {
		a, b := records[largestFirst[i]], records[largestFirst[j]]
		if len(a) != len(b) {
			return len(a) > len(b)
		}
		return bytes.Compare(a, b) < 0
	})
	omitted := make([]bool, len(alerts))
	omittedCount := 0
	for _, i := range largestFirst {
		if excess <= 0 {
			break
		}
		omitted[i] = true
		omittedCount++
		excess -= int64(len(records[i])) + 1 // the record and its separator
	}
	kept := make([]*Alert, 0, len(alerts)-omittedCount)
	for i, alert := range alerts {
		if !omitted[i] {
			kept = append(kept, alert)
		}
	}
	diagnostics.add("Active alerts exceed the recovery file size limit; largest alerts left out of the recovery checkpoint",
		log.Warn().
			Int("omitted", omittedCount).
			Int("kept", len(kept)).
			Int64("maxBytes", maxActiveAlertsFileSizeBytes))
	return kept
}

func (m *Manager) writeActiveAlertsRecoveryMirrorLocked(alerts []*Alert, diagnostics *notificationPolicyDiagnostics, boundaries ...eventlog.JournalBoundary) error {
	return m.writeActiveAlertsRecoveryMirrorInnerLocked(alerts, diagnostics, true, boundaries...)
}

func (m *Manager) writeActiveAlertsRecoveryMirrorInnerLocked(alerts []*Alert, diagnostics *notificationPolicyDiagnostics, cacheResult bool, boundaries ...eventlog.JournalBoundary) error {
	m.activeRecoveryMirrorSynced = false
	if m.activeRecoveryWriteBlock.Load() {
		return fmt.Errorf("active alert recovery mirror is write-blocked because its startup source was unreadable")
	}
	alertsDir := m.getAlertsDir()
	if err := os.MkdirAll(alertsDir, alertsDirPerm); err != nil {
		return fmt.Errorf("failed to create alerts directory: %w", err)
	}
	// Even chmod to the existing mode dirties directory metadata on Linux.
	// Preserve the no-change checkpoint path while still repairing permissions.
	info, err := os.Stat(alertsDir)
	if err != nil {
		return fmt.Errorf("failed to stat alerts directory: %w", err)
	}
	if info.Mode().Perm() != alertsDirPerm || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		if err := os.Chmod(alertsDir, alertsDirPerm); err != nil {
			return fmt.Errorf("failed to set alerts directory permissions: %w", err)
		}
	}

	// Snapshots originate from maps. Canonicalise the complete records rather
	// than relying on iteration order or assuming legacy IDs are unique.
	var records []json.RawMessage
	if alerts != nil {
		records = make([]json.RawMessage, 0, len(alerts))
	}
	for _, alert := range alerts {
		record, err := json.Marshal(alert)
		if err != nil {
			return fmt.Errorf("failed to marshal active alerts: %w", err)
		}
		records = append(records, record)
	}
	sort.Slice(records, func(i, j int) bool { return bytes.Compare(records[i], records[j]) < 0 })
	data, err := json.Marshal(records)
	if err != nil {
		return fmt.Errorf("failed to marshal active alerts: %w", err)
	}
	if int64(len(data)) > maxActiveAlertsFileSizeBytes {
		kept := activeAlertsWithinRecoveryFileLimit(alerts, len(data), diagnostics)
		if len(kept) == len(alerts) {
			kept = []*Alert{}
		}
		return m.writeActiveAlertsRecoveryMirrorInnerLocked(kept, diagnostics, false, boundaries...)
	}

	finalFile := filepath.Join(alertsDir, "active-alerts.json")
	// Compare the actual file, not a cached hash: missing/corrupt files and
	// failed writes must be retried. Never accept a symlink or insecure mode
	// as a completed checkpoint. Bound reads by the expected snapshot size.
	if info, err := os.Lstat(finalFile); err == nil && info.Mode().IsRegular() &&
		info.Mode().Perm() == alertsFilePerm && info.Size() == int64(len(data)) {
		if file, err := os.Open(finalFile); err == nil {
			existing, readErr := io.ReadAll(io.LimitReader(file, int64(len(data))+1))
			closeErr := file.Close()
			if readErr == nil && closeErr == nil && bytes.Equal(existing, data) {
				// Retry a directory sync that failed after an earlier rename,
				// without calling fsync on every unchanged periodic checkpoint.
				if err := m.syncActiveRecoveryDir(alertsDir, false); err != nil {
					return err
				}
				if err := m.writeActiveRecoveryCapture(data, boundaries...); err != nil {
					return err
				}
				if cacheResult {
					m.recordSyncedRecoveryMirrorLocked(alertsDir, alerts, int64(len(data)), boundaries...)
				}
				return nil
			}
		}
	}

	// Write to temporary file first, then rename. Use a unique temp file so
	// periodic saves, explicit saves, and shutdown saves cannot race on a name.
	tmpFile, err := os.CreateTemp(alertsDir, "active-alerts-*.json.tmp")
	if err != nil {
		return fmt.Errorf("failed to create temp file: %w", err)
	}
	tmpName := tmpFile.Name()
	cleanupTemp := true

	defer func() {
		if !cleanupTemp {
			return
		}
		if err := os.Remove(tmpName); err != nil && !os.IsNotExist(err) {
			diagnostics.add("Failed to remove temp active alerts file", log.Warn().Err(err).Str("file", tmpName))
		}
	}()

	if _, err := tmpFile.Write(data); err != nil {
		writeErr := fmt.Errorf("failed to write active alerts temp file %s: %w", tmpName, err)
		if closeErr := tmpFile.Close(); closeErr != nil {
			closeErr = fmt.Errorf("failed to close temp file %s after write failure: %w", tmpName, closeErr)
			return fmt.Errorf("failed to persist active alerts: %w", errors.Join(writeErr, closeErr))
		}
		return writeErr
	}
	if err := tmpFile.Chmod(alertsFilePerm); err != nil {
		if closeErr := tmpFile.Close(); closeErr != nil {
			diagnostics.add("Failed to close temp file after chmod error", log.Warn().Err(closeErr).Str("file", tmpName))
		}
		return fmt.Errorf("failed to set active alerts temp file permissions: %w", err)
	}
	if err := tmpFile.Sync(); err != nil {
		if closeErr := tmpFile.Close(); closeErr != nil {
			return fmt.Errorf("failed to sync and close active alerts temp file %s: %w", tmpName, errors.Join(err, closeErr))
		}
		return fmt.Errorf("failed to sync active alerts temp file %s: %w", tmpName, err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("failed to close active alerts temp file %s: %w", tmpName, err)
	}

	m.markActiveRecoveryDirDirty()
	if err := replaceActiveAlertsFile(tmpName, finalFile); err != nil {
		return fmt.Errorf("failed to rename active alerts file from %s to %s: %w", tmpName, finalFile, err)
	}
	if err := os.Chmod(finalFile, alertsFilePerm); err != nil {
		return fmt.Errorf("failed to set active alerts file permissions: %w", err)
	}
	if err := m.syncActiveRecoveryDir(alertsDir, true); err != nil {
		return err
	}
	if err := m.writeActiveRecoveryCapture(data, boundaries...); err != nil {
		return err
	}
	if cacheResult {
		m.recordSyncedRecoveryMirrorLocked(alertsDir, alerts, int64(len(data)), boundaries...)
	}
	return nil
}

func (m *Manager) recordSyncedRecoveryMirrorLocked(alertsDir string, alerts []*Alert, size int64, boundaries ...eventlog.JournalBoundary) {
	if m == nil || m.activeRecoveryJournalFloor != nil {
		return
	}
	digest, ok := activeAlertsMirrorStructuralDigest(alerts)
	if !ok {
		return
	}
	var boundary eventlog.JournalBoundary
	if len(boundaries) > 0 {
		boundary = boundaries[0]
	}
	m.activeRecoveryMirrorSynced = true
	m.activeRecoveryMirrorDir = alertsDir
	m.activeRecoveryMirrorSize = size
	m.activeRecoveryMirrorDigest = digest
	m.activeRecoveryMirrorBoundary = boundary
}

// canSkipHealthyRecoveryMirror reports whether the on-disk active-alerts.json
// compatibility mirror already covers the current durable alert state when
// SQLite is healthy and authoritative. Steady observation refreshes (LastSeen,
// HeldAt, and latest steady-run evidence timestamps) are persisted sparsely in
// SQLite and flushed to the mirror on structural changes, SQLite failures, or
// clean shutdown without rewriting the whole mirror on every poll (#1966).
func (m *Manager) canSkipHealthyRecoveryMirror(alerts []*Alert, boundary eventlog.JournalBoundary) bool {
	if m == nil {
		return false
	}
	m.recoveryMirrorMu.Lock()
	defer m.recoveryMirrorMu.Unlock()
	if m.activeRecoveryWriteBlock.Load() || !m.activeRecoveryMirrorSynced || m.activeRecoveryJournalFloor != nil {
		return false
	}
	alertsDir := m.getAlertsDir()
	if alertsDir == "" || m.activeRecoveryMirrorDir != alertsDir || m.activeRecoveryMirrorBoundary != boundary {
		return false
	}
	if !m.activeRecoveryDirIsSynced(alertsDir) {
		return false
	}
	dirInfo, err := os.Stat(alertsDir)
	if err != nil || dirInfo.Mode().Perm() != alertsDirPerm || dirInfo.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return false
	}
	mirrorInfo, err := os.Lstat(filepath.Join(alertsDir, "active-alerts.json"))
	if err != nil || !mirrorInfo.Mode().IsRegular() || mirrorInfo.Mode().Perm() != alertsFilePerm || mirrorInfo.Size() != m.activeRecoveryMirrorSize {
		return false
	}
	if boundary.ID != "" {
		captureInfo, err := os.Lstat(filepath.Join(alertsDir, "active-alerts.capture.json"))
		if err != nil || !captureInfo.Mode().IsRegular() || captureInfo.Mode().Perm() != alertsFilePerm {
			return false
		}
	}
	digest, ok := activeAlertsMirrorStructuralDigest(alerts)
	return ok && digest == m.activeRecoveryMirrorDigest
}

func (m *Manager) activeRecoveryDirIsSynced(alertsDir string) bool {
	if m == nil || alertsDir == "" {
		return false
	}
	m.activeRecoveryDirSyncMu.Lock()
	synced := m.activeRecoverySyncedDir == alertsDir
	m.activeRecoveryDirSyncMu.Unlock()
	return synced
}

// activeAlertsMirrorStructuralDigest hashes the durable active-alert set with
// volatile steady-poll refresh timestamps stripped. Any alert addition,
// removal, severity/message/value/metadata change, acknowledgement, snooze,
// notification, escalation, operational state transition, or new evidence
// shape changes the digest and triggers an atomic mirror rewrite.
func activeAlertsMirrorStructuralDigest(alerts []*Alert) ([32]byte, bool) {
	records := make([][]byte, 0, len(alerts))
	for _, alert := range alerts {
		if alert == nil {
			continue
		}
		record, err := json.Marshal(normalizeAlertForMirrorDigest(alert))
		if err != nil {
			return [32]byte{}, false
		}
		records = append(records, record)
	}
	sort.Slice(records, func(i, j int) bool { return bytes.Compare(records[i], records[j]) < 0 })
	h := sha256.New()
	for _, record := range records {
		_, _ = h.Write(record)
		_, _ = h.Write([]byte{0})
	}
	var sum [32]byte
	h.Sum(sum[:0])
	return sum, true
}

func normalizeAlertForMirrorDigest(alert *Alert) Alert {
	normalized := *alert
	normalized.LastSeen = time.Time{}
	normalized.HeldAt = time.Time{}
	normalized.EscalationFrom = time.Time{}
	if normalized.OperationalRecord != nil {
		record := *normalized.OperationalRecord
		record.LastObservedAt = time.Time{}
		record.EvidenceIDs = nil
		normalized.OperationalRecord = &record
	}
	if len(normalized.Evidence) > 0 {
		runs := make([]operationaltrust.EvidenceEnvelope, 0, len(normalized.Evidence))
		for _, env := range normalized.Evidence {
			if len(runs) > 0 && sameEvidenceRun(runs[len(runs)-1], env) {
				continue
			}
			runs = append(runs, operationaltrust.EvidenceEnvelope{
				Source:       env.Source,
				Subject:      env.Subject,
				Completeness: env.Completeness,
				Confidence:   env.Confidence,
				Reason:       env.Reason,
				Permissions:  env.Permissions,
				Correlation:  env.Correlation,
			})
		}
		normalized.Evidence = runs
	}
	return normalized
}

func (m *Manager) markActiveRecoveryDirDirty() {
	if m == nil {
		return
	}
	m.activeRecoveryDirSyncMu.Lock()
	m.activeRecoveryDirDirtyGen++
	m.activeRecoverySyncedDir = ""
	m.activeRecoveryDirSyncMu.Unlock()
}

func (m *Manager) syncActiveRecoveryDir(alertsDir string, force bool) error {
	var observedGen uint64
	syncFn := syncActiveAlertsDirectory
	if m != nil {
		m.activeRecoveryDirSyncMu.Lock()
		if !force && m.activeRecoverySyncedDir == alertsDir && alertsDir != "" {
			m.activeRecoveryDirSyncMu.Unlock()
			return nil
		}
		observedGen = m.activeRecoveryDirDirtyGen
		if m.activeRecoveryDirSync != nil {
			syncFn = m.activeRecoveryDirSync
		}
		m.activeRecoveryDirSyncMu.Unlock()
	}
	if err := syncFn(alertsDir); err != nil {
		m.markActiveRecoveryDirDirty()
		return err
	}
	if m != nil {
		m.activeRecoveryDirSyncMu.Lock()
		if m.activeRecoveryDirDirtyGen == observedGen {
			m.activeRecoverySyncedDir = alertsDir
		}
		m.activeRecoveryDirSyncMu.Unlock()
	}
	return nil
}

func (m *Manager) setActiveRecoveryAlert(alert *Alert, fallback string, control ...string) {
	if m == nil || alert == nil {
		return
	}
	clone := cloneDurableActiveAlert(alert)
	storageKey := activeAlertStorageKey(clone, fallback)
	if storageKey == "" {
		return
	}

	m.activeRecoveryMu.Lock()
	if len(control) > 0 {
		existing := m.activeRecoveryState[storageKey]
		if existing == nil || !existing.StartTime.Equal(clone.StartTime) {
			m.activeRecoveryMu.Unlock()
			return
		}
		merged := existing.Clone()
		switch control[0] {
		case eventlog.TypeAcknowledged, eventlog.TypeUnacknowledged:
			merged.Acknowledged, merged.AckTime, merged.AckUser = clone.Acknowledged, clone.AckTime, clone.AckUser
			merged.EscalationFrom = clone.EscalationFrom
		case eventlog.TypeSnoozed, eventlog.TypeUnsnoozed:
			merged.OperationalRecord, merged.LatestTransition, merged.Transitions = clone.OperationalRecord, clone.LatestTransition, clone.Transitions
		case eventlog.TypeEscalated:
			merged.LastEscalation, merged.EscalationTimes, merged.CriticalNotice = clone.LastEscalation, clone.EscalationTimes, clone.CriticalNotice
		}
		if clone.LastNotified != nil && (merged.LastNotified == nil || clone.LastNotified.After(*merged.LastNotified)) {
			merged.LastNotified, merged.CriticalNotice = clone.LastNotified, clone.CriticalNotice
		}
		clone = merged
	}
	if m.activeRecoveryState == nil {
		m.activeRecoveryState = make(map[string]*Alert)
	}
	identity := effectiveAlertID(clone, storageKey)
	for key, existing := range m.activeRecoveryState {
		if key == storageKey || key == fallback ||
			(existing != nil && effectiveAlertID(existing, key) == identity) {
			delete(m.activeRecoveryState, key)
		}
	}
	m.activeRecoveryState[storageKey] = clone
	m.activeRecoveryMu.Unlock()
}

func (m *Manager) removeActiveRecoveryAlert(alert *Alert, fallback string) {
	if m == nil {
		return
	}
	identity := effectiveAlertID(alert, fallback)
	canonicalState := ""
	if alert != nil {
		canonicalState = deriveCanonicalIdentity(alert).State
	}

	m.activeRecoveryMu.Lock()
	for key, existing := range m.activeRecoveryState {
		if alert != nil && existing != nil && !existing.StartTime.Equal(alert.StartTime) {
			continue
		}
		if key == fallback || key == identity || key == canonicalState ||
			(existing != nil && effectiveAlertID(existing, key) == identity) {
			delete(m.activeRecoveryState, key)
		}
	}
	m.activeRecoveryMu.Unlock()
}

func (m *Manager) activeRecoverySnapshot() []*Alert {
	m.activeRecoveryMu.RLock()
	keys := make([]string, 0, len(m.activeRecoveryState))
	for key := range m.activeRecoveryState {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	alerts := make([]*Alert, 0, len(keys))
	for _, key := range keys {
		if alert := m.activeRecoveryState[key]; alert != nil {
			alerts = append(alerts, alert.Clone())
		}
	}
	m.activeRecoveryMu.RUnlock()
	return alerts
}

func (m *Manager) resetActiveRecoveryState() {
	m.activeRecoveryMu.Lock()
	m.activeRecoveryState = make(map[string]*Alert)
	m.activeRecoveryMu.Unlock()
}

func (m *Manager) checkpointActiveRecoveryAfterDurableFailureWithDiagnostics(cause error, diagnostics *notificationPolicyDiagnostics) error {
	if m == nil {
		return nil
	}
	var localDiagnostics notificationPolicyDiagnostics
	target := diagnostics
	if target == nil {
		target = &localDiagnostics
	}
	m.recoveryMirrorMu.Lock()
	boundary := m.eventLogStore().JournalBoundary()
	alerts := m.activeRecoverySnapshot()
	markerErr := m.writeActiveStateDegradedRecoveryWithDiagnostics(alerts, cause, target, boundary)
	mirrorErr := m.writeActiveAlertsRecoveryMirrorInnerLocked(alerts, target, false, boundary)
	m.recoveryMirrorMu.Unlock()
	m.activeStateAuthoritative.Store(false)
	if diagnostics == nil {
		localDiagnostics.emit()
	}
	return errors.Join(markerErr, mirrorErr)
}

func (m *Manager) writeDegradedActiveState(alerts []*Alert, cause error, boundaries ...eventlog.JournalBoundary) (markerErr, mirrorErr error) {
	return m.writeDegradedActiveStateWithDiagnostics(alerts, cause, nil, boundaries...)
}

func (m *Manager) writeDegradedActiveStateWithDiagnostics(alerts []*Alert, cause error, diagnostics *notificationPolicyDiagnostics, boundaries ...eventlog.JournalBoundary) (markerErr, mirrorErr error) {
	if m == nil {
		return nil, nil
	}
	var localDiagnostics notificationPolicyDiagnostics
	target := diagnostics
	if target == nil {
		target = &localDiagnostics
	}
	m.activeStateAuthoritative.Store(false)
	m.recoveryMirrorMu.Lock()
	markerErr = m.writeActiveStateDegradedRecoveryWithDiagnostics(alerts, cause, target, boundaries...)
	mirrorErr = m.writeActiveAlertsRecoveryMirrorInnerLocked(alerts, target, false, boundaries...)
	m.recoveryMirrorMu.Unlock()
	if diagnostics == nil {
		localDiagnostics.emit()
	}
	return markerErr, mirrorErr
}

// LoadActiveAlerts restores active alerts from disk.
func (m *Manager) LoadActiveAlerts() error {
	m.activeRecoveryReadable.Store(false)
	m.activeRecoveryWriteBlock.Store(false)
	alertsFile := filepath.Join(m.getAlertsDir(), "active-alerts.json")
	data, err := readLimitedRegularFile(alertsFile, maxActiveAlertsFileSizeBytes)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			m.activeRecoveryReadable.Store(true)
			log.Info().Msg("No active alerts file found, starting fresh")
			m.mu.Lock()
			defer m.mu.Unlock()
			if err := m.loadIntentPendingNoLock(); err != nil {
				return err
			}
			m.seedReducerCoreNoLock()
			return nil
		}
		m.activeRecoveryWriteBlock.Store(true)
		return fmt.Errorf("failed to read active alerts: %w", err)
	}

	var alerts []*Alert
	if err := json.Unmarshal(data, &alerts); err != nil {
		m.activeRecoveryWriteBlock.Store(true)
		return fmt.Errorf("failed to unmarshal active alerts: %w", err)
	}
	if err := os.Chmod(alertsFile, alertsFilePerm); err != nil && !os.IsNotExist(err) {
		log.Warn().Err(err).Str("file", alertsFile).Msg("Failed to harden active alerts file permissions")
	}
	if err := m.restoreActiveAlertSnapshots(alerts, "JSON recovery mirror", false); err != nil {
		return err
	}
	m.activeRecoveryReadable.Store(true)
	return nil
}

func (m *Manager) restoreActiveAlertSnapshots(alerts []*Alert, source string, replace bool) error {
	var diagnostics notificationPolicyDiagnostics
	m.mu.Lock()
	if replace {
		// The constructor can read the recovery mirror before the authoritative
		// store. A pause from a superseded firing must not survive that swap.
		for _, previous := range m.activeAlerts {
			if previous == nil || previous.FlappingUntil.IsZero() {
				continue
			}
			key := canonicalTrackingKeyForAlert(previous)
			delete(m.flappingActive, key)
			delete(m.suppressedUntil, key)
		}
		m.activeAlerts = make(map[string]*Alert)
		m.packageChecks = nil
		m.resetActiveRecoveryState()
		m.restoredBackupNotifications = nil
		m.closeAllFiringWaitsNoLock()
		m.activeAlertAlias = make(map[string]string)
		m.ackState = make(map[string]ackRecord)
		m.ackStateByCanonical = make(map[string]ackRecord)
		m.core = reducer.NewState()
	}

	now := time.Now()
	restoredCount := 0
	duplicateCount := 0
	identityMigrationCount := 0
	seen := make(map[string]bool)
	restoredCritical := make([]*Alert, 0)

	for _, alert := range alerts {
		if alert == nil || (alert.Type == packageUpdateAlert && !packageAlertsAvailable) {
			continue
		}
		alert.Level = NormalizeAlertLevel(alert.Level)

		// Migrate legacy guest alert IDs (instance-node-VMID -> instance-VMID).
		// Alerts of that age carry no canonical spec. One that does can still
		// look like a guest, as the node "pve-1" of "homelab" does.
		isGuestAlert := canonicalSpecIDHint(alert) == "" &&
			(strings.Contains(alert.Type, "cpu") || strings.Contains(alert.Type, "memory") ||
				strings.Contains(alert.Type, "disk") || strings.Contains(alert.Type, "network") ||
				alert.Type == "guest-offline")
		if isGuestAlert {
			parts := strings.Split(alert.ResourceID, "-")

			if alert.Node != "" && len(parts) >= 2 {
				var newResourceID string

				vmidStr := parts[len(parts)-1]
				if _, err := strconv.Atoi(vmidStr); err == nil {
					if len(parts) == 3 && alert.Instance != "" && alert.Instance != alert.Node {
						newResourceID = fmt.Sprintf("%s-%s", alert.Instance, vmidStr)
					} else if len(parts) == 2 && alert.Instance == alert.Node {
						newResourceID = fmt.Sprintf("%s-%s", alert.Instance, vmidStr)
					}

					if newResourceID != "" && newResourceID != alert.ResourceID {
						diagnostics.add("Migrating active alert from legacy guest ID format", log.Info().
							Str("oldID", alert.ResourceID).
							Str("newID", newResourceID).
							Str("alertType", alert.Type))

						oldResourceID := alert.ResourceID
						alert.ResourceID = newResourceID
						alert.ID = strings.Replace(alert.ID, oldResourceID, newResourceID, 1)
						alert.CanonicalSpecID = ""
						alert.CanonicalState = ""
						alert.CanonicalKind = ""
						if alert.Metadata != nil {
							delete(alert.Metadata, "canonicalSpecID")
							delete(alert.Metadata, "canonicalAlertKind")
						}
					}
				}
			}
		}

		legacyID := alert.ID
		backfillCanonicalIdentity(alert)
		alert.ID = exportedAlertID(alert, alert.ID)
		if alert.ID != legacyID {
			identityMigrationCount++
		}

		if seen[alert.ID] {
			duplicateCount++
			diagnostics.add("skipping duplicate alert during restore", log.Warn().Str("alertID", alert.ID))
			continue
		}
		seen[alert.ID] = true

		if !alert.FlappingUntil.After(now) {
			alert.FlappingUntil = time.Time{}
		}
		if !m.setActiveAlertNoLock(alert.ID, alert) {
			continue
		}
		if !alert.FlappingUntil.IsZero() {
			key := canonicalTrackingKeyForAlert(alert)
			m.flappingActive[key] = true
			m.suppressedUntil[key] = alert.FlappingUntil
		}
		if legacyID != alert.ID {
			if m.activeAlertAlias == nil {
				m.activeAlertAlias = make(map[string]string)
			}
			m.activeAlertAlias[legacyID] = activeAlertStorageKey(alert, alert.ID)
		}
		if alert.Acknowledged {
			ackTime := alert.StartTime
			if alert.AckTime != nil {
				ackTime = *alert.AckTime
			}
			m.setAckRecordNoLock(alert, alert.ID, ackRecord{
				acknowledged: true,
				user:         alert.AckUser,
				time:         ackTime,
			})
		}
		restoredCount++

		if alert.Level == AlertLevelCritical {
			if alert.Type == "backup-age" {
				if m.restoredBackupNotifications == nil {
					m.restoredBackupNotifications = make(map[string]time.Time)
				}
				m.restoredBackupNotifications[canonicalTrackingKeyForAlert(alert)] = alert.StartTime
			} else {
				restoredCritical = append(restoredCritical, alert.Clone())
			}
		}
	}
	if err := m.loadIntentPendingNoLock(); err != nil {
		m.mu.Unlock()
		diagnostics.emit()
		return err
	}
	// Rebuild the reducer from the exact restored active set. Active incidents
	// never expire merely because Pulse was restarted; only fresh healthy
	// evidence or an explicit operator action may resolve them.
	m.seedReducerCoreNoLock()
	m.mu.Unlock()

	diagnostics.emit()
	log.Info().
		Int("restored", restoredCount).
		Int("total", len(alerts)).
		Int("duplicates", duplicateCount).
		Int("identityMigrations", identityMigrationCount).
		Str("source", source).
		Msg("Restored active alerts")
	epoch := m.restoredAlertEpoch.Add(1)
	for _, alert := range restoredCritical {
		m.scheduleRestoredCriticalAlert(alert, epoch)
	}
	if identityMigrationCount > 0 {
		// The asynchronous save waits for the load lock, then atomically replaces
		// the legacy file with the canonical IDs just restored into memory.
		m.saveActiveAlertsAsync("canonical-identity-migration")
	}
	return nil
}

func activeStateSnapshots(alerts []*Alert) ([]eventlog.ActiveStateSnapshot, error) {
	snapshots := make([]eventlog.ActiveStateSnapshot, 0, len(alerts))
	for _, alert := range alerts {
		if alert == nil {
			continue
		}
		snapshot, err := json.Marshal(alert)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal active alert %q for SQLite: %w", alert.ID, err)
		}
		snapshots = append(snapshots, eventlog.ActiveStateSnapshot{
			AlertID:             alert.ID,
			OccurrenceStartedAt: alert.StartTime,
			UpdatedAt:           time.Now().UTC(),
			Snapshot:            snapshot,
		})
	}
	return snapshots, nil
}

// awaitsMetricReading reports a restored usage alert that no reading has reached
// since the restart. What it says may have passed, and the next reading over
// the limit sends it anyway.
func awaitsMetricReading(alert *Alert) bool {
	return alert.CanonicalKind == string(alertspecs.AlertSpecKindMetricThreshold) && alert.MetricStatus == nil
}

// scheduleRestoredCriticalAlert announces a restored critical alert nobody was
// told about before the restart. One that was sent keeps to its own reminders.
func (m *Manager) scheduleRestoredCriticalAlert(alert *Alert, epoch uint64) {
	if m == nil || alert == nil {
		return
	}
	a := alert.Clone()
	m.dispatchCallback(true, func() {
		delay := time.NewTimer(10 * time.Second)
		defer func() {
			if !delay.Stop() {
				select {
				case <-delay.C:
				default:
				}
			}
		}()

		select {
		case <-delay.C:
			if m.restoredAlertEpoch.Load() != epoch {
				return
			}
			var dispatchLogs notificationPolicyDiagnostics
			m.mu.Lock()
			if active, ok := m.getActiveAlertNoLock(a.ID); ok && active.StartTime.Equal(a.StartTime) {
				if active.Level == AlertLevelCritical && active.LastNotified == nil && !awaitsMetricReading(active) {
					if m.config.Enabled {
						m.dispatchAlertLocked(active, false, &dispatchLogs)
					} else {
						active.NotificationHeld = true
					}
				}
			}
			m.mu.Unlock()
			dispatchLogs.emit()
		case <-m.escalationStop:
			log.Debug().
				Str("alertID", a.ID).
				Msg("Cancelled startup notification due to shutdown")
		}
	})
}

func (m *Manager) getAlertsDir() string {
	if strings.TrimSpace(m.alertsDir) != "" {
		return m.alertsDir
	}

	return filepath.Join(utils.GetDataDir(), "alerts")
}

// periodicSaveAlerts saves active alerts to disk periodically.
func (m *Manager) periodicSaveAlerts() {
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			if err := m.SaveActiveAlerts(); err != nil {
				log.Error().Err(err).Msg("failed to save active alerts during periodic save")
			}
		case <-m.escalationStop:
			return
		}
	}
}

// This small sidecar binds a capture prefix to the exact compatibility mirror.
// The two atomic replacements may be interrupted; a hash mismatch never lends
// a newer boundary to an older snapshot.
type activeRecoveryCapture struct {
	Boundary eventlog.JournalBoundary `json:"boundary"`
	SHA256   string                   `json:"sha256"`
}

func (m *Manager) writeActiveRecoveryCapture(snapshot []byte, boundaries ...eventlog.JournalBoundary) error {
	if len(boundaries) == 0 || boundaries[0].ID == "" {
		return nil
	}
	boundary := boundaries[0]
	if floor := m.activeRecoveryJournalFloor; floor != nil && floor.ID == boundary.ID {
		boundary = *floor
	}
	digest := sha256.Sum256(snapshot)
	data, err := json.Marshal(activeRecoveryCapture{Boundary: boundary, SHA256: fmt.Sprintf("%x", digest[:])})
	if err != nil {
		return err
	}
	return m.writeActiveRecoveryMetadata("active-alerts.capture.json", data)
}

func (m *Manager) activeRecoveryCaptureBoundary() eventlog.JournalBoundary {
	data, err := readLimitedRegularFile(filepath.Join(m.getAlertsDir(), "active-alerts.capture.json"), 4096)
	if err != nil {
		return eventlog.JournalBoundary{}
	}
	var capture activeRecoveryCapture
	if json.Unmarshal(data, &capture) != nil {
		return eventlog.JournalBoundary{}
	}
	snapshot, err := readLimitedRegularFile(filepath.Join(m.getAlertsDir(), "active-alerts.json"), maxActiveAlertsFileSizeBytes)
	if err != nil {
		return eventlog.JournalBoundary{}
	}
	digest := sha256.Sum256(snapshot)
	if capture.SHA256 != fmt.Sprintf("%x", digest[:]) {
		return eventlog.JournalBoundary{}
	}
	return capture.Boundary
}
