package alerts

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/eventlog"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// GetActiveAlerts returns all active alerts
func (m *Manager) GetActiveAlerts() []Alert {
	return sortActiveAlerts(m.collectActiveAlertReadCopies(nil))
}

// HasActiveAlertOccurrence checks the exported ID and occurrence start used
// by history replay. A missing start time on either side retains the legacy
// ID-only match. Unlike GetActiveAlerts, this does not copy or sort payloads.
func (m *Manager) HasActiveAlertOccurrence(id string, startedAt time.Time) bool {
	if m == nil {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()

	// Most entries are already keyed by their exported identity. Still scan
	// on a miss: restored entries can be keyed differently or share an ID.
	if matchesActiveAlertOccurrence(m.activeAlerts[id], id, startedAt) {
		return true
	}
	for key, alert := range m.activeAlerts {
		if key != id && matchesActiveAlertOccurrence(alert, id, startedAt) {
			return true
		}
	}
	return false
}

func matchesActiveAlertOccurrence(alert *Alert, id string, startedAt time.Time) bool {
	if alert == nil || (!startedAt.IsZero() && !alert.StartTime.IsZero() && !startedAt.Equal(alert.StartTime)) {
		return false
	}
	if alert.CanonicalState != "" {
		return alert.CanonicalState == id
	}
	// Backfill writes only scalar fields. Do it on a local value so legacy
	// identity matches the output projection without mutating shared state
	// or cloning metadata, evidence, or the rest of the payload.
	legacy := *alert
	backfillCanonicalIdentity(&legacy)
	return exportedAlertID(&legacy, legacy.ID) == id
}

// collectActiveAlertReadCopies applies keep under the read lock, before cloning.
// It never returns pointers to manager-owned alerts.
func (m *Manager) collectActiveAlertReadCopies(keep func(*Alert) bool) []Alert {
	if m == nil {
		return nil
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	var alerts []Alert
	if keep == nil {
		alerts = make([]Alert, 0, len(m.activeAlerts))
	}
	for _, alert := range m.activeAlerts {
		if keep != nil && !keep(alert) {
			continue
		}
		a := alert.cloneValue()
		normalizeOwnedAlertForOutput(&a)
		// Ensure display name is current (handles upgrades, renames, and
		// alerts created before the cache was populated).
		if dn := m.resolveNodeDisplayName(a.Instance, a.Node); dn != "" {
			a.NodeDisplayName = dn
		}
		alerts = append(alerts, a)
	}
	return alerts
}

// activeAlertOrderKey keeps the sort's working set compact: comparison never
// reinterprets metadata, and sort swaps do not have to move whole alert rows.
type activeAlertOrderKey struct {
	index, impact                        int
	severity, protection, recoverability int8
	kind                                 int8
}

func sortActiveAlerts(alerts []Alert) []Alert {
	if len(alerts) < 2 {
		return alerts
	}

	var small [32]activeAlertOrderKey
	var order []activeAlertOrderKey
	if len(alerts) <= len(small) {
		order = small[:len(alerts)]
	} else {
		order = make([]activeAlertOrderKey, len(alerts))
	}
	for i, alert := range alerts {
		order[i] = activeAlertOrderKey{
			index:          i,
			severity:       int8(alertSeveritySortRank(alert)),
			protection:     int8(alertProtectionSortRank(alert)),
			recoverability: int8(alertRecoverabilitySortRank(alert)),
			impact:         alertImpactSortRank(alert),
			kind:           int8(alertTypeSortRank(alert)),
		}
	}
	slices.SortFunc(order, func(left, right activeAlertOrderKey) int {
		if rank := cmp.Compare(right.severity, left.severity); rank != 0 {
			return rank
		}
		if rank := cmp.Compare(right.protection, left.protection); rank != 0 {
			return rank
		}
		if rank := cmp.Compare(right.recoverability, left.recoverability); rank != 0 {
			return rank
		}
		if rank := cmp.Compare(right.impact, left.impact); rank != 0 {
			return rank
		}
		if rank := cmp.Compare(right.kind, left.kind); rank != 0 {
			return rank
		}
		a, b := &alerts[left.index], &alerts[right.index]
		if byTime := a.StartTime.Compare(b.StartTime); byTime != 0 {
			return byTime
		}
		if byNode := cmp.Compare(a.Node, b.Node); byNode != 0 {
			return byNode
		}
		return cmp.Compare(a.ID, b.ID)
	})

	// Each key now maps a destination to its original row. Follow each
	// cycle in place, marking completed positions, so a row moves at most
	// once and the caller still owns the same snapshot slice.
	for i := range order {
		if order[i].index == i {
			continue
		}
		saved := alerts[i]
		j := i
		for order[j].index != i {
			src := order[j].index
			alerts[j] = alerts[src]
			order[j].index = j
			j = src
		}
		alerts[j] = saved
		order[j].index = j
	}
	return alerts
}

func alertProtectionSortRank(alert Alert) int {
	switch {
	case metadataBoolValue(alert.Metadata, "protectionReduced"):
		return 2
	case metadataBoolValue(alert.Metadata, "rebuildInProgress"):
		return 1
	default:
		return 0
	}
}

func alertSeveritySortRank(alert Alert) int {
	switch alert.Level {
	case AlertLevelCritical:
		return 2
	case AlertLevelWarning:
		return 1
	case AlertLevelInfo:
		return 0
	default:
		return -1
	}
}

func alertImpactSortRank(alert Alert) int {
	if alert.Metadata == nil {
		return 0
	}
	return metadataIntValue(alert.Metadata["consumerCount"])
}

func alertRecoverabilitySortRank(alert Alert) int {
	switch {
	case metadataBoolValue(alert.Metadata, "backupTarget") && metadataIntValue(alert.Metadata["protectedWorkloadCount"]) > 0:
		return 2
	case metadataBoolValue(alert.Metadata, "backupServer") && metadataIntValue(alert.Metadata["protectedWorkloadCount"]) > 0:
		return 2
	case metadataBoolValue(alert.Metadata, "backupTarget"):
		return 1
	case metadataBoolValue(alert.Metadata, "backupServer") && metadataIntValue(alert.Metadata["affectedDatastoreCount"]) > 0:
		return 1
	case metadataBoolValue(alert.Metadata, "backupServer"):
		return 1
	default:
		return 0
	}
}

func alertTypeSortRank(alert Alert) int {
	switch alert.Type {
	case "backup-posture-incident":
		return 6
	case "backup-storage-incident":
		return 5
	case "storage-incident", "zfs-pool-state", "zfs-pool-errors":
		return 4
	case "resource-incident":
		return 4
	case "disk-health", "disk-wearout", "zfs-device":
		return 3
	case "offline", "connectivity", "powered-off", "docker-host-offline", RequestedDownAlertType:
		return 2
	default:
		return 1
	}
}

func metadataIntValue(value interface{}) int {
	switch v := value.(type) {
	case int:
		return v
	case int8:
		return int(v)
	case int16:
		return int(v)
	case int32:
		return int(v)
	case int64:
		return int(v)
	case uint:
		return int(v)
	case uint8:
		return int(v)
	case uint16:
		return int(v)
	case uint32:
		return int(v)
	case uint64:
		return int(v)
	case float32:
		return int(v)
	case float64:
		return int(v)
	case json.Number:
		if parsed, err := v.Int64(); err == nil {
			return int(parsed)
		}
	case string:
		if parsed, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return parsed
		}
	}
	return 0
}

func metadataFloatValue(metadata map[string]interface{}, key string) (float64, bool) {
	if metadata == nil {
		return 0, false
	}
	value, ok := metadata[key]
	if !ok {
		return 0, false
	}
	return numericConditionValue(value)
}

func metadataStringValue(metadata map[string]interface{}, key string) string {
	if metadata == nil {
		return ""
	}
	value, ok := metadata[key]
	if !ok {
		return ""
	}
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v)
	case []byte:
		return strings.TrimSpace(string(v))
	case json.Number:
		return strings.TrimSpace(v.String())
	default:
		return strings.TrimSpace(fmt.Sprint(v))
	}
}

// metadataStringsValue reads a string list from alert metadata. A live alert
// holds a []string; one reloaded from disk holds a []interface{}.
func metadataStringsValue(metadata map[string]interface{}, key string) ([]string, bool) {
	switch values := metadata[key].(type) {
	case []string:
		return append([]string(nil), values...), true
	case []interface{}:
		result := make([]string, 0, len(values))
		for _, value := range values {
			if s, ok := value.(string); ok {
				result = append(result, s)
			}
		}
		return result, true
	}
	return nil, false
}

func metadataBoolValue(metadata map[string]interface{}, key string) bool {
	if metadata == nil {
		return false
	}
	value, ok := metadata[key]
	if !ok {
		return false
	}
	switch v := value.(type) {
	case bool:
		return v
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "1", "true", "yes", "on":
			return true
		}
	case int:
		return v != 0
	case int8:
		return v != 0
	case int16:
		return v != 0
	case int32:
		return v != 0
	case int64:
		return v != 0
	case uint:
		return v != 0
	case uint8:
		return v != 0
	case uint16:
		return v != 0
	case uint32:
		return v != 0
	case uint64:
		return v != 0
	case float32:
		return v != 0
	case float64:
		return v != 0
	case json.Number:
		if parsed, err := v.Int64(); err == nil {
			return parsed != 0
		}
	}
	return false
}

// NotifyExistingAlert re-dispatches a notification for an existing active alert
// that the caller names. Turning delivery on uses NotifyOpenAlerts.
func (m *Manager) NotifyExistingAlert(alertID string) {
	var dispatchLogs notificationPolicyDiagnostics
	defer dispatchLogs.emit()
	m.mu.Lock()
	defer m.mu.Unlock()

	alert, exists := m.getActiveAlertNoLock(alertID)
	if !exists {
		return
	}

	m.dispatchAlertLocked(alert, true, &dispatchLogs)
}

// GetRecentlyResolved returns recently resolved alerts
func (m *Manager) GetRecentlyResolved() []models.ResolvedAlert {
	if m == nil {
		return nil
	}

	m.resolvedMutex.RLock()
	resolved := make([]models.ResolvedAlert, 0, len(m.recentlyResolved))
	for _, entry := range m.recentlyResolved {
		resolved = append(resolved, projectRecentlyResolvedAlert(entry))
	}
	m.resolvedMutex.RUnlock()

	// Node names and active-alert state are owned by the primary manager lock.
	// Take it only after releasing resolvedMutex; the rows already own their
	// payloads. Exclude alerts that are currently active so a re-fired metric
	// alert is not shown as both active and recently resolved while preserving
	// GetResolvedAlert for delayed ID-only recovery consumers.
	m.mu.RLock()
	defer m.mu.RUnlock()
	filtered := resolved[:0]
	for i := range resolved {
		row := resolved[i]
		if len(m.activeAlerts) > 0 && m.hasActiveAlertNoLock(row.ID) {
			continue
		}
		if current := m.resolveNodeDisplayName(row.Instance, row.Node); current != "" {
			row.NodeDisplayName = current
		}
		filtered = append(filtered, row)
	}
	return filtered
}

// projectRecentlyResolvedAlert reads a stored entry under resolvedMutex.
func projectRecentlyResolvedAlert(entry *ResolvedAlert) models.ResolvedAlert {
	// Normalize only the local value. The identity normalizer reads metadata
	// but writes scalar fields, and only the projected metadata needs a deep
	// copy. The live alert's internal evidence and transitions are not returned.
	exported := *entry.Alert
	normalizeOwnedAlertForOutput(&exported)
	// Keep the existing legacy resource backfill on the exported ID.
	normalizeOwnedAlertForOutput(&exported)
	return models.ResolvedAlert{
		Alert: models.Alert{
			ID:              exported.ID,
			Type:            exported.Type,
			Level:           string(exported.Level),
			ResourceID:      exported.ResourceID,
			ResourceName:    exported.ResourceName,
			Node:            exported.Node,
			NodeDisplayName: exported.NodeDisplayName,
			Instance:        exported.Instance,
			Message:         exported.Message,
			Summary:         exported.Summary,
			Value:           exported.Value,
			Threshold:       exported.Threshold,
			StartTime:       exported.StartTime,
			Acknowledged:    exported.Acknowledged,
			Metadata:        cloneMetadata(exported.Metadata),
			Resolution:      modelAlertResolution(exported.Resolution),
		},
		ResolvedTime: entry.ResolvedTime,
	}
}

// modelAlertResolution projects a non-recovery close into the state model, so
// snapshot and assistant readers can tell a handover from a recovery.
func modelAlertResolution(resolution *AlertResolution) *models.AlertResolution {
	if resolution == nil {
		return nil
	}
	return &models.AlertResolution{
		Reason:              string(resolution.Reason),
		SuccessorResourceID: resolution.SuccessorResourceID,
		SuccessorName:       resolution.SuccessorName,
		Summary:             resolution.Summary(),
	}
}

// GetResolvedAlert returns a copy of a recently resolved alert by ID.
func (m *Manager) GetResolvedAlert(alertID string) *ResolvedAlert {
	// Write lock: getResolvedAlertNoLock backfills the resolvedAlias map on a
	// canonical-identity miss, so concurrent read-locked callers would race
	// each other on that write.
	m.resolvedMutex.Lock()
	resolved, ok := m.getResolvedAlertNoLock(alertID)
	if !ok || resolved == nil || resolved.Alert == nil {
		m.resolvedMutex.Unlock()
		return nil
	}
	result := &ResolvedAlert{
		Alert:        cloneAlertForOutput(resolved.Alert),
		ResolvedTime: resolved.ResolvedTime,
	}
	m.resolvedMutex.Unlock()
	m.mu.RLock()
	if current := m.resolveNodeDisplayName(result.Alert.Instance, result.Alert.Node); current != "" {
		result.Alert.NodeDisplayName = current
	}
	m.mu.RUnlock()
	return result
}

// GetAlertHistory returns alert history. With an event log enabled the
// list is projected from the log's lifecycle snapshots (the authority);
// the in-memory JSON-loaded history is the fallback for managers without
// a log.
func (m *Manager) GetAlertHistory(limit int) []Alert {
	if projected, ok := m.AlertHistoryFromEvents(time.Time{}, limit); ok {
		return projected
	}
	return m.applyCurrentNodeDisplayNames(canonicalizeAlertHistoryForOutput(m.historyManager.GetAllHistory(limit)))
}

// GetAlertHistorySince returns alert history entries created after the provided time.
func (m *Manager) GetAlertHistorySince(since time.Time, limit int) []Alert {
	if since.IsZero() {
		return m.GetAlertHistory(limit)
	}

	if projected, ok := m.AlertHistoryFromEvents(since, limit); ok {
		return projected
	}
	return m.applyCurrentNodeDisplayNames(canonicalizeAlertHistoryForOutput(m.historyManager.GetHistory(since, limit)))
}

// FindAlertHistory returns the newest history entries that match, up to limit.
// It checks every entry before the limit applies, so older matches are found,
// and copies only the entries it returns. A zero since covers all history.
// match sees the entry as it would be returned and must not change it.
func (m *Manager) FindAlertHistory(since time.Time, limit int, match func(Alert) bool) []Alert {
	if store := m.eventLogStore(); store != nil && m.eventHistoryAuthoritative.Load() {
		if projected, err := m.projectedHistory(store, since, limit, match); err == nil {
			return m.applyCurrentNodeDisplayNames(projected)
		}
	}
	return m.applyCurrentNodeDisplayNames(canonicalizeAlertHistoryForOutput(m.historyManager.findHistory(since, limit, match)))
}

// historyAlertMatches checks a stored entry against its output form. It
// normalizes a shallow copy, which writes scalar fields only.
func historyAlertMatches(alert Alert, match func(Alert) bool) bool {
	if match == nil {
		return true
	}
	normalizeOwnedAlertForOutput(&alert)
	return match(alert)
}

func (m *Manager) applyCurrentNodeDisplayNames(alerts []Alert) []Alert {
	if !packageAlertsAvailable {
		alerts = slices.DeleteFunc(alerts, func(a Alert) bool { return a.Type == packageUpdateAlert })
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for idx := range alerts {
		if displayName := m.resolveNodeDisplayName(alerts[idx].Instance, alerts[idx].Node); displayName != "" {
			alerts[idx].NodeDisplayName = displayName
		}
	}
	return alerts
}

// ClearAlertHistory clears all alert history. The event log stays
// append-only: the clear is a tombstone event, and the projection ignores
// lifecycle events that precede it.
func (m *Manager) ClearAlertHistory() error {
	if store := m.eventLogStore(); store != nil {
		if err := store.ImportEvents([]eventlog.Event{{
			Type:    eventlog.TypeHistoryCleared,
			AlertID: "history",
			Message: "Alert history cleared by the user.",
		}}); err != nil {
			return err
		}
	}
	return m.historyManager.ClearAllHistory()
}

// OnAlertHistory registers a callback to be called when alerts are added to history.
// This enables external systems like pattern detection to track alerts.
func (m *Manager) OnAlertHistory(cb AlertCallback) {
	if m.historyManager != nil {
		m.historyManager.OnAlert(cb)
	}
}
