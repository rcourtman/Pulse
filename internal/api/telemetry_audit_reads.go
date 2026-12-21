package api

import (
	"net/http"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rs/zerolog/log"
)

// withAuditReadActivity records that an entitled operator reached a
// license-gated audit read or export surface, then runs the handler.
//
// This wrapper belongs INSIDE RequireLicenseFeature so it only fires for
// requests that cleared the licence gate. Recording the read, rather than the
// presence of an audit store, is the point: the SQLite audit logger is
// installed unconditionally for defense in depth, so store presence is true on
// every install and distinguishes nothing.
//
// The record carries a timestamp and a coarse activity class. Query filters,
// the actor, the requested range, and every audit row read stay on the install.
func (r *Router) withAuditReadActivity(activity string, handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		r.recordAuditReadActivity(req, activity)
		handler(w, req)
	}
}

func (r *Router) recordAuditReadActivity(req *http.Request, activity string) {
	if r == nil || req == nil || mock.IsMockEnabled() {
		return
	}
	var consentGen uint64
	if r.config != nil {
		if !r.isTopologyConsentFastPermitted() {
			return
		}
		gen, enabled, indet, timedOut := sampleTopologyConsentDetailedBounded(
			req.Context(), defaultTopologyConsentLookupTimeout, r.topologyConsentSnapshotDetailed, r.topologyConsentSnapshot,
		)
		if timedOut || indet || !enabled {
			return
		}
		consentGen = gen
	} else {
		consentGen = config.TelemetryConsentGeneration()
	}
	persistence := r.persistenceForOrgReadOnly(req.Context())
	if persistence == nil {
		return
	}
	rootPersistence := r.persistence
	if rootPersistence == nil {
		rootPersistence = persistence
	}
	if _, err := persistence.RecordAuditReadActivityWithRootConsent(rootPersistence, config.AuditReadActivityRecord{
		Timestamp: time.Now().UTC(),
		Activity:  activity,
	}, consentGen); err != nil {
		log.Debug().Err(err).Str("activity", activity).Msg("Failed to record audit read activity")
	}
}
