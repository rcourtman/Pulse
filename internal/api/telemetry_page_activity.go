package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rcourtman/pulse-go-rewrite/internal/telemetry"
	"github.com/rs/zerolog/log"
)

type pageActivityRequest struct {
	Activity string `json:"activity"`
}

// pageActivity names the closed milestones of one page and the tally that
// counts them.
type pageActivity struct {
	page   string
	known  func(activity string) bool
	record func(c, root *config.ConfigPersistence, activity string, now time.Time, expectedConsentGen uint64) (bool, error)
}

// handlePageActivity accepts one closed, content-free page milestone. The
// browser deduplicates each value per session; this boundary rejects everything
// outside the declared set and persists only counts. Demo data and an install
// that has not agreed to usage data record nothing.
func (r *Router) handlePageActivity(w http.ResponseWriter, req *http.Request, spec pageActivity) {
	if req.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var payload pageActivityRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, req.Body, 1024))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&payload); err != nil {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return
	}
	var discard json.RawMessage
	if err := dec.Decode(&discard); err != io.EOF {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return
	}

	activity := strings.TrimSpace(payload.Activity)
	if !spec.known(activity) {
		http.Error(w, "Unknown "+spec.page+" activity", http.StatusBadRequest)
		return
	}

	if mock.IsMockEnabled() {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	consentGen, enabled, indeterminate := r.topologyConsentSnapshotDetailed()
	if !enabled || indeterminate {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	persistence := r.persistenceForOrgReadOnly(req.Context())
	if persistence != nil {
		if _, err := spec.record(persistence, r.persistence, activity, time.Now().UTC(), consentGen); err != nil {
			log.Debug().Err(err).Str("page", spec.page).Str("activity", activity).Msg("Failed to record page activity")
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// eachOrgPersistenceForTelemetry visits every local organization's settings
// directory without creating anything in it.
func (r *Router) eachOrgPersistenceForTelemetry(visit func(*config.ConfigPersistence)) {
	orgIDs, err := r.pulseIntelligenceTelemetryOrgIDs()
	if err != nil {
		return
	}
	for _, orgID := range orgIDs {
		persistence := r.persistence
		if orgID != "default" && r.multiTenant != nil {
			if persistence, err = r.multiTenant.GetPersistenceReadOnly(orgID); err != nil {
				continue
			}
		}
		if persistence != nil {
			visit(persistence)
		}
	}
}

// HandleSummaryActivity accepts the one milestone counted about Summary: the
// page was opened. Nothing it lists is ever part of the request.
func (r *Router) HandleSummaryActivity(w http.ResponseWriter, req *http.Request) {
	r.handlePageActivity(w, req, pageActivity{
		page:   "summary",
		known:  config.IsSummaryActivity,
		record: (*config.ConfigPersistence).RecordSummaryActivityWithRootConsent,
	})
}

// ApplySummaryTelemetrySnapshot adds how many browser sessions opened Summary
// in the last 30 days, across local organizations.
func (r *Router) ApplySummaryTelemetrySnapshot(s *telemetry.Snapshot, now time.Time) {
	if r == nil || s == nil {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	since := now.UTC().Add(-telemetry.PulseIntelligenceTelemetryWindow)
	r.eachOrgPersistenceForTelemetry(func(persistence *config.ConfigPersistence) {
		tally, err := persistence.LoadSummaryActivityTally()
		if err != nil || tally == nil {
			return
		}
		s.SummaryOpenSessions30d += tally.CountSince(config.SummaryActivityOpen, since)
	})
}
