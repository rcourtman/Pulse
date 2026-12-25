package api

import (
	"context"
	"net/http"
	"sync"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/approval"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	"github.com/rs/zerolog/log"
)

// patrolStops holds the emergency stops of this process, by organization. The
// saved setting cannot take effect while an action waits for its agent, nor
// when the disk is full. A stop that is only held here ends with the process.
type patrolStops struct {
	mu   sync.Mutex
	last uint64
	held map[string]uint64
}

func (s *patrolStops) hold(orgID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held == nil {
		s.held = make(map[string]uint64)
	}
	s.last++
	s.held[orgID] = s.last
}

// current identifies the stop that holds now, or is 0.
func (s *patrolStops) current(orgID string) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.held[orgID]
}

// release ends the given stop, but not one that somebody has asked for since.
func (s *patrolStops) release(orgID string, stop uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held[orgID] == stop {
		delete(s.held, orgID)
	}
}

// patrolChangesStopped says whether somebody stopped every change in the
// organization, and whether that ends when Pulse restarts. Settings that can't
// be read count as stopped, because nothing is carried out then either.
func (h *AISettingsHandler) patrolChangesStopped(orgID string) (stopped, untilRestart bool) {
	orgID = approval.NormalizeOrgID(orgID)
	held := h.patrolStops.current(orgID) != 0
	service := h.GetAIService(context.WithValue(context.Background(), OrgIDContextKey, orgID))
	if service == nil {
		return true, held
	}
	cfg := service.GetConfig()
	if cfg == nil {
		return true, held
	}
	return held || cfg.PatrolActionEmergencyStop, held && !cfg.PatrolActionEmergencyStop
}

// HandlePatrolStop turns the emergency stop on or off (PUT /api/ai/patrol/stop).
// While it is on, no action starts in this organization, whether a person, a
// schedule or Patrol asks for it. What has already begun is finished.
func (h *AISettingsHandler) HandlePatrolStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		w.Header().Set("Allow", http.MethodPut)
		writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Only PUT is allowed")
		return
	}
	var request struct {
		Stopped *bool `json:"stopped"`
	}
	if err := decodePatrolObjectiveRequest(w, r, &request); err != nil || request.Stopped == nil {
		writeJSONError(w, http.StatusBadRequest, "patrol_stop_invalid", "Invalid request")
		return
	}
	orgID, stop := approval.NormalizeOrgID(GetOrgID(r.Context())), *request.Stopped
	if stop {
		// Saving waits for an action that is about to start, and that action
		// looks at this once more before it does.
		h.patrolStops.hold(orgID)
	}
	held := h.patrolStops.current(orgID)
	err := h.mutatePatrolAutopilotConfig(r.Context(), func(current *config.AIConfig, _ unifiedresources.PatrolAutopilotServerPolicy) (bool, error) {
		changed := current.PatrolActionEmergencyStop != stop
		current.PatrolActionEmergencyStop = stop
		return changed, nil
	})
	if stop && err != nil {
		log.Error().Err(err).Str("org_id", orgID).Msg("Patrol: the emergency stop is on, but could not be saved")
	}
	// An "Update now" from before the stop must not start once it is over. One
	// that was being saved when the stop came is caught when it ends.
	if patrol := h.patrolServiceForRequest(r); patrol != nil && (stop || err == nil) {
		if forgetErr := patrol.ForgetAskedUpdates(); forgetErr != nil {
			log.Error().Err(forgetErr).Str("org_id", orgID).Msg("Patrol: could not withdraw the requested updates")
			if !stop {
				// Nothing starts while the stop is still held, so that
				// allowing changes can be tried again.
				h.patrolStops.hold(orgID)
				err = forgetErr
			}
		}
	}
	if !stop && err == nil {
		h.patrolStops.release(orgID, held)
	}
	stopped, untilRestart := h.patrolChangesStopped(orgID)

	event, detail := "patrol_changes_allowed", "Actions may start again"
	if stop {
		event, detail = "patrol_changes_stopped", "No action starts until somebody allows it again"
		if untilRestart {
			detail = "No action starts until somebody allows it again or Pulse restarts, because the setting could not be saved"
		}
	}
	LogAuditEventForTenant(GetOrgID(r.Context()), event, auth.GetUser(r.Context()), GetClientIP(r), r.URL.Path, stop || err == nil, detail)
	if !stop && err != nil {
		log.Error().Err(err).Str("org_id", orgID).Msg("Patrol: could not end the emergency stop")
		writeJSONError(w, http.StatusInternalServerError, "patrol_stop_failed", "Pulse could not save that, so changes are still stopped. Try again.")
		return
	}
	writePatrolObjectiveJSON(w, http.StatusOK, map[string]bool{"stopped": stopped, "until_restart": untilRestart})
}
