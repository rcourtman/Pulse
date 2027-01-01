package api

import (
	"context"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
)

// defaultLegacyExchangeRetrySchedule backs off quickly at first (a DNS blip
// at boot usually clears in seconds) and settles at the final interval for
// the lifetime of the process.
var defaultLegacyExchangeRetrySchedule = []time.Duration{
	30 * time.Second,
	time.Minute,
	2 * time.Minute,
	5 * time.Minute,
	10 * time.Minute,
	30 * time.Minute,
}

type legacyExchangeRetry struct {
	stop chan struct{}
	done chan struct{} // closed when the goroutine exits
}

// scheduleLegacyExchangeRetry retries a failed startup v5→v6 license exchange
// in the background. The startup exchange runs once per process; without a
// retry loop, a transient license-server failure at first boot left a paying
// v5 customer on Community until they manually restarted or retried from the
// license panel. Only retryable (pending) failures schedule a loop; terminal
// classifications keep their persisted migration state for the UI.
func (h *LicenseHandlers) scheduleLegacyExchangeRetry(orgID, legacyJWT string) {
	if h == nil || strings.TrimSpace(legacyJWT) == "" {
		return
	}
	retry := &legacyExchangeRetry{stop: make(chan struct{}), done: make(chan struct{})}
	if _, alreadyRunning := h.legacyExchangeRetries.LoadOrStore(orgID, retry); alreadyRunning {
		return
	}

	schedule := h.legacyExchangeRetrySchedule
	if len(schedule) == 0 {
		schedule = defaultLegacyExchangeRetrySchedule
	}

	go func() {
		defer close(retry.done)
		defer h.legacyExchangeRetries.CompareAndDelete(orgID, retry)

		for attempt := 0; ; attempt++ {
			timer := time.NewTimer(schedule[min(attempt, len(schedule)-1)])
			select {
			case <-retry.stop:
				timer.Stop()
				return
			case <-timer.C:
			}

			v, ok := h.services.Load(orgID)
			if !ok {
				// Tenant evicted; the next getTenantComponents call re-runs
				// the startup exchange itself.
				return
			}
			service := v.(*licenseService)
			if service.IsActivated() || service.Current() != nil {
				// Resolved through another path (manual activation).
				return
			}

			if err := service.MigrateLegacyLicense(legacyJWT); err != nil {
				migrationStatus := classifyLegacyExchangeErrorFromLicensing(err)
				if persistErr := h.setCommercialMigrationState(orgID, migrationStatus); persistErr != nil {
					log.Warn().Str("org_id", orgID).Err(persistErr).Msg("Failed to persist commercial migration state during background legacy exchange retry")
				}
				if service.IsActivated() {
					// A key was entered meanwhile. Its own clearing of the
					// migration notice may have come before the save above.
					if clearErr := h.setCommercialMigrationState(orgID, nil); clearErr != nil {
						log.Warn().Str("org_id", orgID).Err(clearErr).Msg("Failed to clear commercial migration state after another license was activated")
					}
					return
				}
				if migrationStatus == nil || migrationStatus.State != commercialMigrationStatePendingValue {
					log.Warn().Str("org_id", orgID).Err(err).Msg("Legacy license migration failed terminally; stopping background retries")
					return
				}
				log.Info().Str("org_id", orgID).Int("attempt", attempt+1).Err(err).Msg("Legacy license migration still pending; will retry in background")
				continue
			}

			if !service.IsActivated() {
				// Exchange "succeeded" without producing an activation; a
				// retry cannot improve on that, so leave state for the UI.
				return
			}

			if clearErr := h.setCommercialMigrationState(orgID, nil); clearErr != nil {
				log.Warn().Str("org_id", orgID).Err(clearErr).Msg("Failed to clear commercial migration state after background legacy exchange")
			}
			service.StartGrantRefresh(context.Background())
			service.StartInstallationStatusPoll(context.Background())
			h.syncReleaseDemoFixtureRuntime(orgID, service)
			if current := service.Current(); current != nil {
				log.Info().
					Str("org_id", orgID).
					Str("license_id", current.Claims.LicenseID).
					Int("attempts", attempt+1).
					Msg("Background retry completed v5 legacy license migration")
			}
			return
		}
	}()
}

// stopLegacyExchangeRetry cancels a pending background exchange retry loop. An
// exchange that is already in flight still completes, but does not replace a
// license that is active by then.
func (h *LicenseHandlers) stopLegacyExchangeRetry(orgID string) *legacyExchangeRetry {
	if h == nil {
		return nil
	}
	v, ok := h.legacyExchangeRetries.LoadAndDelete(orgID)
	if !ok {
		return nil
	}
	retry, ok := v.(*legacyExchangeRetry)
	if !ok {
		return nil
	}
	close(retry.stop)
	return retry
}

// stopLegacyExchangeRetryAndWait also waits for an exchange in flight, which
// the license-server client limits in time.
func (h *LicenseHandlers) stopLegacyExchangeRetryAndWait(orgID string) {
	if retry := h.stopLegacyExchangeRetry(orgID); retry != nil {
		<-retry.done
	}
}
