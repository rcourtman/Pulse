package api

import (
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rs/zerolog/log"
)

func (r routerChartMonitorResolver) RecordSuccessfulExtendedHistoryRead() {
	if r.router == nil || r.router.persistence == nil || mock.IsMockEnabled() {
		return
	}
	if r.router.config != nil && !r.router.isTopologyConsentFastPermitted() {
		return
	}
	gen := config.TelemetryConsentGeneration()
	// This install-wide tally deliberately has no tenant or actor dimension.
	if _, err := r.router.persistence.RecordSuccessfulExtendedHistoryReadWithRootConsent(r.router.persistence, time.Now().UTC(), gen); err != nil {
		log.Debug().Msg("Unable to retain aggregate extended history read count")
	}
}
