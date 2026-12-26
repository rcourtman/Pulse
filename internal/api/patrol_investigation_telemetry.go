package api

import (
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rcourtman/pulse-go-rewrite/pkg/aicontracts"
	"github.com/rs/zerolog/log"
)

// Investigation measurements share the installation data root, like the
// heartbeat, so all organizations use the same observation window. Only the
// local digest namespaces runs; no organization or run identity is exported.
func (h *AISettingsHandler) initializeInvestigationMeasurements(orgID string, store aicontracts.InvestigationStore) {
	if h == nil || mock.IsMockEnabled() {
		return
	}
	_, _, _, persistence, _, _ := h.stateRefs()
	if persistence == nil {
		return
	}
	gen := config.TelemetryConsentGeneration()
	initialized, err := persistence.EnsurePatrolInvestigationTelemetryWithRootConsent(persistence, time.Now().UTC(), gen)
	if err != nil {
		log.Warn().Err(err).Msg("Investigation measurement history unavailable")
		return
	}
	if !initialized {
		return
	}
	// Recover a crash between the durable session close and its measurement.
	// Pre-observation sessions are ignored, never presented as complete history.
	// Avoid copying tools and action receipts when the store can project
	// just the fields used to classify outcomes and handoffs.
	read := store.GetAll
	if compact, ok := store.(interface {
		InvestigationMeasurementSessions() []*aicontracts.InvestigationSession
	}); ok {
		read = compact.InvestigationMeasurementSessions
	}
	if _, err := persistence.RecordPatrolInvestigationMeasurementsWithRootConsent(persistence, orgID, read(), time.Now().UTC(), gen); err != nil {
		log.Warn().Err(err).Msg("Investigation measurement replay incomplete; telemetry coverage unavailable")
	}
}

func (h *AISettingsHandler) recordInvestigationMeasurement(orgID string, session *aicontracts.InvestigationSession) {
	if h == nil || mock.IsMockEnabled() {
		return
	}
	_, _, _, persistence, _, _ := h.stateRefs()
	if persistence == nil {
		return
	}
	gen := config.TelemetryConsentGeneration()
	if _, err := persistence.RecordPatrolInvestigationMeasurementWithRootConsent(persistence, orgID, session, time.Now().UTC(), gen); err != nil {
		log.Warn().Err(err).Msg("Investigation measurement not persisted; telemetry coverage unavailable")
	}
}
