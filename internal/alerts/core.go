package alerts

// Authoritative reducer-core plumbing (docs/ALERT_ENGINE_EVOLUTION.md,
// Phase 2). The core owns transition state for the canonical lifecycle,
// metric, and stateful families; manager mutations that originate outside
// evaluation — user acknowledgements, manual clears, persisted-alert restore —
// are mirrored into it so the reducer tracks the same reality. All methods are
// NoLock: callers hold m.mu.

import (
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/reducer"
	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
)

func reducerSeverityForLevel(level AlertLevel) reducer.Severity {
	if level == AlertLevelCritical {
		return reducer.SeverityCritical
	}
	return reducer.SeverityWarning
}

func specConfirmationsRequired(spec alertspecs.ResourceAlertSpec) int {
	if spec.ConfirmationsRequired > 0 {
		return spec.ConfirmationsRequired
	}
	switch spec.Kind {
	case alertspecs.AlertSpecKindConnectivity:
		return 3
	case alertspecs.AlertSpecKindPoweredState:
		return 2
	default:
		return 1
	}
}

// seedReducerIncidentNoLock installs an alert into the reducer core.
func (m *Manager) seedReducerIncidentNoLock(resourceID, specID string, alert *Alert) {
	if m == nil || m.core == nil || alert == nil || resourceID == "" || specID == "" {
		return
	}
	var ackAt time.Time
	if alert.AckTime != nil {
		ackAt = *alert.AckTime
	}
	m.core.SeedFiringIncident(resourceID, specID, reducerSeverityForLevel(alert.Level), alert.StartTime, alert.Acknowledged, alert.AckUser, ackAt)
}

// ensureReducerIncidentSeededNoLock adopts an already-active alert that the
// reducer core does not yet track (for example after migration or direct injection).
func (m *Manager) ensureReducerIncidentSeededNoLock(resourceID, specID string, existing *Alert) {
	if m == nil || m.core == nil || existing == nil {
		return
	}
	if _, known := m.core.Incident(resourceID, specID); !known {
		m.seedReducerIncidentNoLock(resourceID, specID, existing)
	}
}

// applyReducerIncidentAuthority enforces the reducer core's authoritative
// occurrence start and acknowledgement state after preserveAlertState.
func applyReducerIncidentAuthority(alert *Alert, incident reducer.Incident) {
	alert.StartTime = incident.StartedAt
	alert.Acknowledged = incident.Acknowledged
	alert.AckUser = incident.AckUser
	if incident.Acknowledged && !incident.AckAt.IsZero() {
		ackAt := incident.AckAt
		alert.AckTime = &ackAt
	} else if !incident.Acknowledged {
		alert.AckTime = nil
		alert.AckUser = ""
	}
}

// seedReducerCoreNoLock installs the currently active canonical alerts as
// firing incidents so a restart resumes them instead of re-running their
// confirmations.
func (m *Manager) seedReducerCoreNoLock() {
	if m == nil || m.core == nil {
		return
	}
	for _, alert := range m.activeAlerts {
		if alert == nil {
			continue
		}
		backfillCanonicalIdentity(alert)
		m.seedReducerIncidentNoLock(alert.ResourceID, alert.CanonicalSpecID, alert)
	}
}

// mirrorAcknowledgeNoLock mirrors a user acknowledgement.
func (m *Manager) mirrorAcknowledgeNoLock(alert *Alert, user string, at time.Time) {
	if m == nil || alert == nil || m.core == nil {
		return
	}
	backfillCanonicalIdentity(alert)
	if alert.ResourceID == "" || alert.CanonicalSpecID == "" {
		return
	}
	m.core.Acknowledge(alert.ResourceID, alert.CanonicalSpecID, user, at)
}

// mirrorUnacknowledgeNoLock mirrors an acknowledgement removal.
func (m *Manager) mirrorUnacknowledgeNoLock(alert *Alert) {
	if m == nil || alert == nil || m.core == nil {
		return
	}
	backfillCanonicalIdentity(alert)
	if alert.ResourceID == "" || alert.CanonicalSpecID == "" {
		return
	}
	m.core.Unacknowledge(alert.ResourceID, alert.CanonicalSpecID)
}

// mirrorForgetAlertNoLock mirrors a manual clear: the reducer drops the
// incident without treating it as an evaluated recovery.
func (m *Manager) mirrorForgetAlertNoLock(alert *Alert) {
	if m == nil || alert == nil || m.core == nil {
		return
	}
	backfillCanonicalIdentity(alert)
	if alert.ResourceID == "" || alert.CanonicalSpecID == "" {
		return
	}
	m.core.Forget(alert.ResourceID, alert.CanonicalSpecID, m.policyNow())
}
