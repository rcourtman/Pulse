package api

import (
	"net/http"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	"github.com/rs/zerolog/log"
)

// patrolChangesStopped says whether somebody stopped every change Pulse makes.
func (h *AISettingsHandler) patrolChangesStopped(r *http.Request) bool {
	service := h.GetAIService(r.Context())
	if service == nil {
		return false
	}
	cfg := service.GetConfig()
	return cfg != nil && cfg.PatrolActionEmergencyStop
}

// HandlePatrolStop turns the emergency stop on or off (PUT /api/ai/patrol/stop).
// While it is on, Pulse starts no action, whether a person, a schedule or Patrol
// asks for it. What has already begun is finished.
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
	event, detail := "patrol_changes_allowed", "Pulse may change things again"
	if *request.Stopped {
		event, detail = "patrol_changes_stopped", "Pulse changes nothing until somebody allows it again"
	}
	err := h.mutatePatrolAutopilotConfig(r.Context(), func(current *config.AIConfig, _ unifiedresources.PatrolAutopilotServerPolicy) (bool, error) {
		changed := current.PatrolActionEmergencyStop != *request.Stopped
		current.PatrolActionEmergencyStop = *request.Stopped
		return changed, nil
	})
	if err == nil && *request.Stopped {
		if patrol := h.patrolServiceForRequest(r); patrol != nil {
			err = patrol.ForgetAskedUpdates()
		}
	}
	LogAuditEventForTenant(GetOrgID(r.Context()), event, auth.GetUser(r.Context()), GetClientIP(r), r.URL.Path, err == nil, detail)
	if err != nil {
		log.Error().Err(err).Msg("Patrol: failed to save the emergency stop")
		writeJSONError(w, http.StatusInternalServerError, "patrol_stop_failed", "Pulse could not save that. Try again.")
		return
	}
	writePatrolObjectiveJSON(w, http.StatusOK, map[string]bool{"stopped": h.patrolChangesStopped(r)})
}
