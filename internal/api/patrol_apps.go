package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	"github.com/rs/zerolog/log"
)

type patrolAppRequest struct {
	ResourceID string       `json:"resource_id"`
	App        ai.PatrolApp `json:"app"`
	URL        string       `json:"url"`
	Username   string       `json:"username,omitempty"`
	// Secret is left out to keep the stored one.
	Secret      *string `json:"secret,omitempty"`
	Fingerprint string  `json:"fingerprint,omitempty"`
}

// HandlePatrolApp connects Patrol to the app that runs in a resource. A stored
// secret is never returned.
func (h *AISettingsHandler) HandlePatrolApp(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	// A stored app credential is a setting of the request's organization. Token
	// scopes alone do not limit signed-in users.
	scope := config.ScopeSettingsWrite
	if r.Method == http.MethodGet {
		scope = config.ScopeSettingsRead
	}
	if !ensureOrgSettingsScope(h.getConfig(r.Context()), w, r, scope) {
		return
	}
	patrol := h.patrolServiceForRequest(r)
	if patrol == nil || patrol.GetAppStore() == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "patrol_apps_unavailable", "Patrol is unavailable")
		return
	}
	switch r.Method {
	case http.MethodGet:
		h.writePatrolAppView(w, patrol, r.URL.Query().Get("resource_id"))
	case http.MethodPut:
		var request patrolAppRequest
		if err := decodePatrolObjectiveRequest(w, r, &request); err != nil {
			writeJSONError(w, http.StatusBadRequest, "patrol_app_invalid", "Invalid request")
			return
		}
		if refuseTenantOutboundDestination(w, r, request.URL) {
			return
		}
		err := patrol.ConnectApp(r.Context(), ai.PatrolAppInput{
			ResourceID: request.ResourceID, App: request.App, URL: request.URL,
			Username: request.Username, Secret: request.Secret, Fingerprint: request.Fingerprint,
		}, time.Now())
		LogAuditEventForTenant(GetOrgID(r.Context()), "patrol_app_connected", auth.GetUser(r.Context()), GetClientIP(r), r.URL.Path, err == nil, "Connect Patrol to an app in "+request.ResourceID)
		if err != nil {
			writePatrolAppError(w, err)
			return
		}
		h.writePatrolAppView(w, patrol, request.ResourceID)
	case http.MethodDelete:
		resourceID := strings.TrimSpace(r.URL.Query().Get("resource_id"))
		if resourceID == "" {
			writeJSONError(w, http.StatusBadRequest, "patrol_app_invalid", "A resource is required")
			return
		}
		err := patrol.DisconnectApp(resourceID)
		LogAuditEventForTenant(GetOrgID(r.Context()), "patrol_app_disconnected", auth.GetUser(r.Context()), GetClientIP(r), r.URL.Path, err == nil, "Disconnect Patrol from the app in "+resourceID)
		if err != nil {
			writePatrolAppError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("Allow", "GET, PUT, DELETE")
		writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed")
	}
}

func (h *AISettingsHandler) writePatrolAppView(w http.ResponseWriter, patrol *ai.PatrolService, resourceID string) {
	view, found := patrol.AppView(resourceID)
	if !found {
		writeJSONError(w, http.StatusNotFound, "patrol_app_resource_not_found", "Resource not found")
		return
	}
	writePatrolObjectiveJSON(w, http.StatusOK, view)
}

// writePatrolAppError passes on only messages Patrol wrote itself. What the app
// answered stays in Pulse, so this cannot be used to read other services.
func writePatrolAppError(w http.ResponseWriter, err error) {
	var appErr *ai.PatrolAppError
	if !errors.As(err, &appErr) {
		log.Error().Err(err).Msg("Patrol app connection could not be saved")
		writeJSONError(w, http.StatusInternalServerError, "patrol_app_not_saved", "Pulse could not save that. Try again.")
		return
	}
	var details map[string]string
	if appErr.Fingerprint != "" {
		details = map[string]string{"fingerprint": appErr.Fingerprint}
	}
	writeJSONErrorWithDetails(w, http.StatusUnprocessableEntity, "patrol_app_"+string(appErr.Code), appErr.Message, details)
}
