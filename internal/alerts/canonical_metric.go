package alerts

import (
	"fmt"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/eventlog"
	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/reducer"
	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rs/zerolog/log"
)

func metricClearThreshold(spec *alertspecs.MetricThresholdSpec, threshold *HysteresisThreshold) float64 {
	if threshold != nil && threshold.Clear > 0 {
		return threshold.Clear
	}
	if spec != nil && spec.Recovery != nil {
		return *spec.Recovery
	}
	if spec != nil {
		return spec.Trigger
	}
	return 0
}

func resourceTypeLabel(resourceType string) string {
	switch strings.TrimSpace(resourceType) {
	case "vm":
		return "VM"
	case "system-container":
		return "System container"
	case "app-container", "oci-container":
		return "Application container"
	case "agent-disk":
		return "Disk"
	case "agent-sensor":
		return "Sensor"
	case "agent-gpu":
		return "GPU"
	case "agent":
		return "Agent"
	case "node":
		return "Node"
	case "guest":
		return "Guest"
	case "storage":
		return "Storage"
	case "pbs":
		return "PBS"
	case "pmg":
		return "PMG"
	case "":
		return "Resource"
	default:
		return resourceType
	}
}

// metricNameAndUnit names a metric as a person would write it mid-sentence.
func metricNameAndUnit(metricType string) (string, string) {
	switch metricType {
	case "cpu":
		return "CPU", "%"
	case hostGPUUtilizationMetric:
		return "utilization", "%"
	case "diskRead":
		return "disk read", " MB/s"
	case "diskWrite":
		return "disk write", " MB/s"
	case "networkIn":
		return "network in", " MB/s"
	case "networkOut":
		return "network out", " MB/s"
	case "disk_temperature", "diskTemperature":
		return "disk temperature", "°C"
	case "temperature":
		return "temperature", "°C"
	default:
		return metricType, "%"
	}
}

func metricAlertMessage(resourceType, metricType string, value float64, opts *metricOptions) (string, string) {
	if opts != nil && opts.Message != "" {
		return opts.Message, ""
	}

	label := resourceTypeLabel(resourceType)
	name, suffix := metricNameAndUnit(metricType)
	switch metricType {
	case "usage", "disk":
		// Storage and disks are used. A machine has a disk that is used.
		name = "usage"
		if metricType == "disk" && hasOwnDisk(resourceType) {
			name = "disk"
		}
		return label + " " + name + " at " + formatMetricValue(value, "%"), "%"
	case "diskRead", "diskWrite", "networkIn", "networkOut":
		return label + " " + name + " at " + formatMetricValue(value, suffix), "MB/s"
	case "temperature", "disk_temperature", "diskTemperature":
		return label + " " + name + " at " + formatMetricValue(value, suffix), "°C"
	default:
		return label + " " + name + " at " + formatMetricValue(value, suffix), ""
	}
}

// DefaultMetricReading returns the reading when the whole message is the
// standard metric sentence. A custom message, an average or a previous
// breach can carry more information. Never infer its contents from a prefix.
func (a *Alert) DefaultMetricReading(resolved bool) string {
	if a == nil || a.Type == "" || a.Resolution.Outcome() != "" {
		return ""
	}
	resourceType, _ := a.Metadata["resourceType"].(string)
	if resourceType == "" {
		return ""
	}
	reading, _ := metricAlertMessage(resourceType, a.Type, a.Value, nil)
	expected := reading
	if resolved {
		expected = resolvedMetricPrefix + reading
	}
	if a.Message != expected {
		return ""
	}
	return reading
}

const resolvedMetricPrefix = "Resolved: "

func hasOwnDisk(resourceType string) bool {
	switch strings.ToLower(strings.TrimSpace(resourceType)) {
	case "node", "agent", "pbs", "pmg":
		return true
	default:
		return isGuestAlertResourceType(resourceType)
	}
}

func formatMetricValue(value float64, suffix string) string {
	return fmt.Sprintf("%.1f%s", value, suffix)
}

// releaseCanonicalMetricAlert stops evaluating a metric spec the way a
// disabled threshold does: any pending run is dropped and any open alert is
// resolved. A non-nil resolution says why the close was not a recovery, and
// travels with the resolved alert to every consumer.
func (m *Manager) releaseCanonicalMetricAlert(spec alertspecs.ResourceAlertSpec, resourceName, node, instance, resourceType string, value float64, resolution *AlertResolution) {
	if spec.MetricThreshold == nil {
		return
	}
	storageKey := canonicalTrackingKeyForSpec(spec, spec.ID)
	m.mu.Lock()
	if m.core != nil {
		m.core.ApplyMetric(reducer.MetricSignal{
			ResourceID: spec.ResourceID,
			Key:        spec.ID,
			Metric:     spec.MetricThreshold.Metric,
			Value:      value,
			ObservedAt: m.policyNow(),
		}, reducer.MetricRule{})
	}
	intentChanged := m.clearIntentPendingNoLock(storageKey)
	m.mu.Unlock()
	if intentChanged {
		m.saveActiveAlertsAsync("canonical metric intent pending state")
	}
	// A guest that moved nodes may hold this alert under its old node-scoped
	// identity; re-home it first so the clear below can resolve it.
	migrationLog := m.rehomeStrandedGuestAlert(storageKey, spec.ID, string(spec.Kind), spec.ResourceID, resourceName, node, instance, resourceType)
	m.clearAlertWithResolution(storageKey, resolution)
	migrationLog.emit()
}

// evaluateCanonicalMetricAlert reports whether this observation was usable:
// a live threshold, finite value and ready window, even if delivery is suppressed.
func (m *Manager) evaluateCanonicalMetricAlert(spec alertspecs.ResourceAlertSpec, resourceName, node, instance, resourceType string, value float64, threshold *HysteresisThreshold, opts *metricOptions) bool {
	if spec.MetricThreshold == nil {
		return false
	}

	alertID := spec.ID
	storageKey := canonicalTrackingKeyForSpec(spec, alertID)
	trackingKey := storageKey
	metricType := spec.MetricThreshold.Metric
	if spec.Disabled || spec.MetricThreshold.Trigger <= 0 {
		m.releaseCanonicalMetricAlert(spec, resourceName, node, instance, resourceType, value, nil)
		return false
	}

	observedAt := m.policyNow()
	historyID, historyType := spec.ResourceID, resourceType
	if opts != nil && opts.HistoryResourceID != "" {
		historyID, historyType = opts.HistoryResourceID, opts.HistoryResourceType
	}
	windowed := m.evaluateMetricWindow(historyID, historyType, metricType, value, observedAt)
	if !windowed.Ready {
		m.interruptMetricRun(spec)
		return false
	}
	value = windowed.Value
	opts = metricWindowOptions(opts, metricType, resourceType, windowed)

	m.mu.Lock()
	migratedAlertIdentity := false
	var migrationLog guestAlertMigrationDiagnostic
	var cooldownDeadline time.Time
	var historyLog alertHistoryWriteDiagnostic
	var dispatchLogs notificationPolicyDiagnostics
	var preservationLog alertStatePreservationDiagnostic
	defer func() {
		m.mu.Unlock()
		if migratedAlertIdentity {
			m.saveActiveAlertsAsync("canonical guest metric node move")
		}
		migrationLog.emit()
		dispatchLogs.emit()
		if !cooldownDeadline.IsZero() {
			// A cooling metric may hit this on every poll. A slow sink must
			// not keep other resources from evaluating or publishing alerts.
			log.Debug().
				Str("alertID", storageKey).
				Str("trackingKey", trackingKey).
				Time("suppressedUntil", cooldownDeadline).
				Msg("Canonical metric alert suppressed")
		}
		preservationLog.emit()
		historyLog.emit()
	}()
	if m.dockerContainerResourceMutedNoLock(spec.ResourceID) {
		return false
	}

	existingAlert, exists := m.getActiveAlertNoLock(storageKey)
	if !exists {
		if migrated := m.migrateGuestAlertNoLock(storageKey, spec.ID, string(spec.Kind), spec.ResourceID, resourceName, node, instance, resourceType, &migrationLog); migrated != nil {
			existingAlert = migrated
			exists = true
			migratedAlertIdentity = true
		}
	}
	monitorOnly := opts != nil && opts.MonitorOnly

	// Flapping pauses dispatch, not observation. The reducer must keep
	// seeing breaches and recoveries so the held-notification worker cannot
	// announce a problem that cleared during the pause. Other suppression
	// windows still gate evaluation.
	if suppressUntil, suppressed := m.suppressedUntil[trackingKey]; suppressed && !m.flappingActive[trackingKey] && observedAt.Before(suppressUntil) {
		cooldownDeadline = suppressUntil
		return true
	}

	triggered := alertspecsMetricTriggered(spec.MetricThreshold, value)

	// An existing alert the core does not know about (guest migration,
	// direct injection) means it was firing: adopt it.
	if exists {
		m.ensureReducerIncidentSeededNoLock(spec.ResourceID, spec.ID, existingAlert)
	}

	// Hold back a would-be new occurrence that says what the recent one
	// already said. Every reading is judged again, so an alert that comes back
	// worse, or turns critical, is announced at once.
	coreIncidentBefore, hadCoreIncident := m.core.Incident(spec.ResourceID, spec.ID)
	wouldBeNew := !hadCoreIncident || coreIncidentBefore.State != reducer.StateFiring
	if wouldBeNew && triggered {
		turnedCritical := spec.MetricThreshold.Critical != nil &&
			alertspecsMetricTriggered(&alertspecs.MetricThresholdSpec{Direction: spec.MetricThreshold.Direction, Trigger: *spec.MetricThreshold.Critical}, value)
		if recent, hasRecent := m.recentAlerts[trackingKey]; hasRecent &&
			m.config.MinimumDelta > 0 &&
			observedAt.Sub(recent.StartTime) < time.Duration(m.config.SuppressionWindow)*time.Minute &&
			abs(recent.Value-value) < m.config.MinimumDelta &&
			(!turnedCritical || recent.Level == AlertLevelCritical) {
			return true
		}
	}

	// Intent context: explicit metric policies replace the legacy delay.
	var intent *reducer.DiscreteIntent
	delaySeconds := 0
	effectiveIntent := m.resolveEffectiveIntentPolicyNoLock(spec.ResourceID, resourceType, MetricAlertIntentSignal(metricType))
	stability := metricStabilityPolicy{}
	if effectiveIntent.Explicit {
		decision := m.evaluateIntentNoLock(spec.ResourceID, resourceType, MetricAlertIntentSignal(metricType), trackingKey, observedAt, triggered, BackupIntentContext{})
		if decision.StateChanged {
			m.saveActiveAlertsAsync("canonical metric intent pending state")
		}
		intent = &reducer.DiscreteIntent{
			Explicit:           decision.Effective.Explicit,
			GraceSeconds:       decision.Effective.GraceSeconds,
			OperatorSuppressed: decision.Suppressed && strings.HasPrefix(decision.Reason, "operator_"),
			OperatorReason:     decision.Reason,
		}
	} else if triggered {
		delaySeconds = m.getTimeThreshold(spec.ResourceID, resourceType, metricType)
	}
	if !effectiveIntent.Explicit {
		stability = metricStabilityFor(metricType, effectiveIntent.GraceSeconds)
		if resourceType == hostGPUAlertResourceType {
			// Workloads fill GPU memory as normal behaviour and nothing kills
			// the machine for it, so it waits at every level.
			stability.CriticalBypassesDelay = false
		}
	}

	evidence := alertspecs.AlertEvidence{
		ObservedAt: observedAt,
		MetricThreshold: &alertspecs.MetricThresholdEvidence{
			Metric:    metricType,
			Direction: spec.MetricThreshold.Direction,
			Observed:  value,
			Trigger:   spec.MetricThreshold.Trigger,
			Recovery:  spec.MetricThreshold.Recovery,
			Critical:  spec.MetricThreshold.Critical,
		},
	}

	clearThreshold := 0.0
	if spec.MetricThreshold.Recovery != nil {
		clearThreshold = *spec.MetricThreshold.Recovery
	}
	signalResourceType := alertPolicyFamilySwitchKey(resourceType)
	if signalResourceType == "" {
		signalResourceType = alertPolicyFamilySwitchKey(string(spec.ResourceType))
	}
	events := m.core.ApplyMetric(reducer.MetricSignal{
		ResourceID:       spec.ResourceID,
		ResourceType:     signalResourceType,
		Key:              spec.ID,
		Metric:           metricType,
		Value:            value,
		RuntimeTick:      m.intentTickNoLock(),
		RuntimeTickValid: true,
		ObservedAt:       observedAt,
	}, reducer.MetricRule{
		Trigger:               spec.MetricThreshold.Trigger,
		Clear:                 clearThreshold,
		Critical:              spec.MetricThreshold.Critical,
		CriticalDisabled:      spec.MetricThreshold.Critical == nil,
		DelaySeconds:          delaySeconds,
		CriticalBypassesDelay: stability.CriticalBypassesDelay,
		RecoveryDelaySeconds:  stability.RecoveryDelaySeconds,
		Intent:                intent,
	})
	primary := reducer.EventType("")
	if len(events) > 0 {
		primary = events[0].Type
	}
	incident, hasIncident := m.core.Incident(spec.ResourceID, spec.ID)

	switch {
	case hasIncident && incident.State == reducer.StatePending:
		return true
	case hasIncident && incident.State == reducer.StateFiring:
		if intent != nil && (primary == reducer.EventFired || primary == reducer.EventRefired) {
			m.clearIntentPendingNoLock(trackingKey)
			m.saveActiveAlertsAsync("canonical metric intent activated")
		}
		level := AlertLevelWarning
		if incident.Severity == reducer.SeverityCritical {
			level = AlertLevelCritical
		}
		alertStartTime := incident.StartedAt

		message, unit := metricAlertMessage(resourceType, metricType, value, opts)
		alertMetadata := map[string]interface{}{
			"resourceType":   resourceType,
			"clearThreshold": metricClearThreshold(spec.MetricThreshold, threshold),
			"monitorOnly":    monitorOnly,
		}
		if stability.RecoveryDelaySeconds > 0 {
			alertMetadata["stabilityWindowSeconds"] = stability.RecoveryDelaySeconds
			alertMetadata["criticalBypassesStability"] = stability.CriticalBypassesDelay
		}
		if unit != "" {
			alertMetadata["unit"] = unit
		}
		if opts != nil && opts.Metadata != nil {
			for k, v := range opts.Metadata {
				alertMetadata[k] = v
			}
		}
		// Date the evaluated breach, not a newer hold/recovery observation.
		// A restored alert retains its breach's LastSeen; without that evidence
		// the date stays unknown rather than becoming the restart or poll time.
		var lastBreachAt time.Time
		if triggered {
			lastBreachAt = observedAt
		} else if exists && existingAlert != nil {
			lastBreachAt = existingAlert.LastSeen
		}
		metricStatus := buildMetricAlertStatus(metricStatusInput{
			value:                value,
			triggered:            triggered,
			trigger:              spec.MetricThreshold.Trigger,
			clear:                clearThreshold,
			recoveryDelaySeconds: stability.RecoveryDelaySeconds,
			unit:                 metricStatusUnit(metricType),
			window:               windowed,
			incident:             incident,
			observedAt:           observedAt,
			lastBreachAt:         lastBreachAt,
		})

		if !exists {
			alert := &Alert{
				ID:              storageKey,
				Type:            metricType,
				Level:           level,
				ResourceID:      spec.ResourceID,
				ResourceName:    resourceName,
				Node:            node,
				NodeDisplayName: m.resolveNodeDisplayName(instance, node),
				Instance:        instance,
				Message:         message,
				Value:           value,
				Threshold:       spec.MetricThreshold.Trigger,
				StartTime:       alertStartTime,
				LastSeen:        observedAt,
				Metadata:        alertMetadata,
				MetricStatus:    metricStatus,
			}

			applyCanonicalIdentity(alert, spec.ID, string(spec.Kind))
			applyCanonicalOperationalEvidence(alert, spec, evidence, time.Now())
			preservationLog = m.preserveAlertState(storageKey, alert)
			// The reducer core is authoritative for occurrence start and
			// acknowledgement restoration.
			applyReducerIncidentAuthority(alert, incident)
			if !m.setActiveAlertNoLock(storageKey, alert) {
				return true
			}
			m.recentAlerts[trackingKey] = alert
			historyLog = m.historyManager.addAlertWithDeferredLog(*alert, false)
			m.recordAlertEventWithDiagnostics(eventlog.TypeFired, alert, storageKey, "metric-threshold", message, nil, &dispatchLogs)

			m.saveActiveAlertsAsync("canonical metric create")

			if callbacks := m.getAlertForAICallbacks(); len(callbacks) > 0 {
				alertCopy := cloneAlertForOutput(alert)
				m.dispatchCallback(true, func() {
					defer func() {
						if r := recover(); r != nil {
							log.Error().Interface("panic", r).Str("alertID", alertCopy.ID).Msg("panic in AI alert callback")
						}
					}()
					for _, callback := range callbacks {
						callback(alertCopy)
					}
				})
			}

			if !m.checkRateLimit(trackingKey) {
				return true
			}

			m.dispatchRateLimitedNoLock(trackingKey, alert, &dispatchLogs)
			return true
		}

		// A hold keeps the last breach's value and message, but what the
		// alert is about is current: one restored from an older checkpoint,
		// or raised before its producer named a child type or platform,
		// must not link to the wrong page until it re-fires or clears.
		if refreshMetricAlertClassification(existingAlert, alertMetadata) {
			m.setActiveRecoveryAlert(existingAlert, storageKey)
			m.saveActiveAlertsAsync("canonical metric classification")
		}

		if !triggered && primary == "" {
			// Hysteresis hold or recovery run: Value, Message and LastSeen
			// keep the last breach, and nothing here may notify. Only the
			// volatile live status moves, so surfaces can say what the
			// reading is now and why the alert has not cleared.
			existingAlert.MetricStatus = metricStatus
			return true
		}

		oldLevel := existingAlert.Level
		existingAlert.MetricStatus = metricStatus
		existingAlert.LastSeen = observedAt
		existingAlert.Value = value
		existingAlert.Threshold = spec.MetricThreshold.Trigger
		existingAlert.Level = level
		if resourceType == "agent" && resourceName != "" {
			// The machine can have been renamed since the alert opened.
			existingAlert.ResourceName, existingAlert.Node = resourceName, node
		}
		if dn := m.resolveNodeDisplayName(existingAlert.Instance, existingAlert.Node); dn != "" {
			existingAlert.NodeDisplayName = dn
		}
		existingAlert.Message = message
		if opts != nil && opts.Message != "" {
			existingAlert.Message = opts.Message
		}
		if existingAlert.Metadata == nil {
			existingAlert.Metadata = map[string]interface{}{}
		}
		if opts != nil {
			for _, key := range opts.RemoveMetadata {
				delete(existingAlert.Metadata, key)
			}
		}
		for k, v := range alertMetadata {
			existingAlert.Metadata[k] = v
		}
		applyCanonicalIdentity(existingAlert, spec.ID, string(spec.Kind))
		applyCanonicalOperationalEvidence(existingAlert, spec, evidence, time.Now())

		if !m.setActiveAlertNoLock(storageKey, existingAlert) {
			return true
		}
		becameCritical := oldLevel != existingAlert.Level && existingAlert.Level == AlertLevelCritical
		if becameCritical {
			// Owed until it is sent, so a rise that comes while the alert is
			// acknowledged, or notifications are paused or held, is announced
			// as soon as that ends.
			m.holdNotificationNoLock(trackingKey)
		} else if oldLevel == AlertLevelCritical && existingAlert.Level != AlertLevelCritical && existingAlert.LastNotified != nil {
			// It eased again before the rise was sent, and the warning already was.
			existingAlert.NotificationHeld = false
		}
		_, snoozed := alertSnoozeUntil(existingAlert, m.policyNow())
		switch {
		case existingAlert.Acknowledged:
		case (snoozed || m.answeredByRequestNoLock(existingAlert)) && !becameCritical:
			// A reminder every poll would only use up the hourly limit, and
			// keep the alert quiet after the snooze or the request has ended.
		case m.shouldNotifyAfterCooldown(existingAlert):
			if m.allowNotificationByRateLimit(trackingKey, existingAlert, "cooldown", &dispatchLogs) {
				m.dispatchRateLimitedNoLock(trackingKey, existingAlert, &dispatchLogs)
			}
		case becameCritical:
			if m.allowNotificationByRateLimit(trackingKey, existingAlert, "critical-escalation", &dispatchLogs) {
				m.dispatchRateLimitedNoLock(trackingKey, existingAlert, &dispatchLogs)
			}
		}
	default:
		if !exists || existingAlert == nil {
			return true
		}

		// Publish the observation that cleared the incident, not the last
		// firing sample. Both history and resolved callbacks consume this snapshot.
		existingAlert = existingAlert.Clone()
		existingAlert.Value = value
		existingAlert.LastSeen = observedAt
		// A resolved record is history; the live status describes open alerts only.
		existingAlert.MetricStatus = nil
		message, _ := metricAlertMessage(resourceType, metricType, value, opts)
		existingAlert.Message = resolvedMetricPrefix + message
		m.completeCanonicalRecoveryNoLock(spec, evidence, existingAlert, storageKey, observedAt, "canonical metric resolution")
	}
	return true
}

func alertspecsMetricTriggered(spec *alertspecs.MetricThresholdSpec, observed float64) bool {
	if spec == nil {
		return false
	}
	switch spec.Direction {
	case alertspecs.ThresholdDirectionAbove:
		return observed >= spec.Trigger
	case alertspecs.ThresholdDirectionBelow:
		return observed <= spec.Trigger
	default:
		return false
	}
}

// metricAlertClassificationKeys name what a metric alert is about and which
// platform owns it. They describe the resource, not the reading.
var metricAlertClassificationKeys = []string{"resourceType", alertPlatformTypeKey}

// refreshMetricAlertClassification copies the producer's current
// classification onto an open alert and reports whether anything changed.
func refreshMetricAlertClassification(alert *Alert, metadata map[string]interface{}) bool {
	if alert == nil {
		return false
	}
	changed := false
	for _, key := range metricAlertClassificationKeys {
		value, _ := metadata[key].(string)
		if value == "" {
			continue
		}
		if current, _ := alert.Metadata[key].(string); current == value {
			continue
		}
		if alert.Metadata == nil {
			alert.Metadata = make(map[string]interface{}, len(metricAlertClassificationKeys))
		}
		alert.Metadata[key] = value
		changed = true
	}
	// Only a host report supplies a complete link snapshot. A fallback
	// observation for a silent agent does not, and must not erase its link.
	// Refresh even during a hold: config saves re-evaluate the open occurrence
	// against these IDs, not the links in effect at the last breach.
	if metadata[alertPlatformTypeKey] == "agent" && metadataStringValue(metadata, "hostId") != "" {
		for _, key := range []string{"linkedNodeId", "linkedVmId", "linkedContainerId"} {
			value := metadataStringValue(metadata, key)
			if metadataStringValue(alert.Metadata, key) == value {
				continue
			}
			if value == "" {
				delete(alert.Metadata, key)
			} else {
				alert.Metadata[key] = value
			}
			changed = true
		}
	}
	return changed
}
