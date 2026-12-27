package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// A setup key is an API token whose only scope is setup:assist. Somebody makes
// one so that their own AI assistant can set Pulse up for them.
//
// The scope satisfies no scope check, so a route this file does not name
// refuses the key even if admitSetupKeyRequest never sees the request. On a
// route it does name, the request's copy of the record carries the scopes that
// route needs. The stored record never changes.
//
// Left out on purpose: reading back saved credentials (settings:write unmasks
// webhook addresses, so reads are lent only settings:read), exporting settings,
// changing or removing anything already connected, tokens and accounts, agent
// commands, AI settings, and updates. /api/setup-script-url is out because the
// one-time token it returns works without the key, and can replace or remove
// the connection saved for a host.

const (
	maxSetupKeyLifetime = 24 * time.Hour
	maxSetupKeyBody     = 64 * 1024
)

type setupKeyRoute struct {
	method string
	// pattern is a full path. {id} stands for one segment, and a final /...
	// for anything below.
	pattern string
	// fields, when set, are the only top-level JSON fields the request may carry.
	fields []string
}

var setupKeyRoutes = []setupKeyRoute{
	// The guides, which anyone can read, also with a key attached.
	{method: http.MethodGet, pattern: "/docs/..."},

	// What Pulse is and what it sees.
	{method: http.MethodGet, pattern: "/api/health"},
	{method: http.MethodGet, pattern: "/api/version"},
	{method: http.MethodGet, pattern: "/api/state/summary"},
	{method: http.MethodGet, pattern: "/api/agent/capabilities"},
	{method: http.MethodGet, pattern: "/api/agent/fleet-context"},
	{method: http.MethodGet, pattern: "/api/agent/resource-context/{id}"},
	{method: http.MethodGet, pattern: "/api/agent/topology"},
	{method: http.MethodGet, pattern: "/api/agent/changes"},
	{method: http.MethodGet, pattern: "/api/agent/metric-history"},
	{method: http.MethodGet, pattern: "/api/resources"},
	{method: http.MethodGet, pattern: "/api/resources/..."},
	{method: http.MethodGet, pattern: "/api/recovery/points"},
	{method: http.MethodGet, pattern: "/api/recovery/postures"},
	{method: http.MethodGet, pattern: "/api/recovery/rollups"},
	{method: http.MethodGet, pattern: "/api/backups/jobs"},

	// How it is set up now.
	{method: http.MethodGet, pattern: "/api/connections"},
	{method: http.MethodGet, pattern: "/api/config/nodes"},
	{method: http.MethodGet, pattern: "/api/truenas/connections"},
	{method: http.MethodGet, pattern: "/api/vmware/connections"},
	{method: http.MethodGet, pattern: "/api/system/settings"},
	{method: http.MethodGet, pattern: "/api/availability-targets"},
	{method: http.MethodGet, pattern: "/api/availability-targets/docker-suggestions"},
	{method: http.MethodGet, pattern: "/api/alerts/config"},
	{method: http.MethodGet, pattern: "/api/alerts/active"},
	{method: http.MethodGet, pattern: "/api/alerts/history"},
	{method: http.MethodGet, pattern: "/api/notifications/webhooks"},
	{method: http.MethodGet, pattern: "/api/notifications/webhook-templates"},
	{method: http.MethodGet, pattern: "/api/notifications/email"},
	{method: http.MethodGet, pattern: "/api/notifications/apprise"},
	{method: http.MethodGet, pattern: "/api/notifications/health"},

	// Connect systems.
	{method: http.MethodPost, pattern: "/api/connections/probe"},
	{method: http.MethodPost, pattern: "/api/config/nodes"},
	{method: http.MethodPost, pattern: "/api/config/nodes/test-config"},
	{method: http.MethodPost, pattern: "/api/config/nodes/test-connection"},
	{method: http.MethodPost, pattern: "/api/truenas/connections"},
	{method: http.MethodPost, pattern: "/api/truenas/connections/test"},
	{method: http.MethodPost, pattern: "/api/vmware/connections"},
	{method: http.MethodPost, pattern: "/api/vmware/connections/test"},
	// Without enableCommands, and without repairAgentId, which would replace
	// the token of an agent already in use.
	{method: http.MethodPost, pattern: "/api/agent-install-command", fields: []string{"type", "name"}},

	// Add service checks.
	{method: http.MethodPost, pattern: "/api/availability-targets"},
	{method: http.MethodPost, pattern: "/api/availability-targets/test"},
	{method: http.MethodPost, pattern: "/api/availability-targets/docker-suggestions"},

	// Set alert levels and where alerts go.
	{method: http.MethodPut, pattern: "/api/alerts/config"},
	{method: http.MethodPost, pattern: "/api/alerts/activate"},
	{method: http.MethodPost, pattern: "/api/notifications/webhooks"},
	{method: http.MethodPost, pattern: "/api/notifications/webhooks/test"},
	{method: http.MethodPost, pattern: "/api/notifications/test", fields: []string{"method", "webhookId"}},
	// Only the setting a webhook on the home network needs.
	{method: http.MethodPost, pattern: "/api/system/settings/update", fields: []string{"webhookAllowedPrivateCIDRs"}},
}

func isSetupKeyScopes(scopes []string) bool {
	return slices.Contains(scopes, config.ScopeSetupAssist)
}

func setupKeyRouteFor(req *http.Request) *setupKeyRoute {
	if req == nil || req.URL == nil || req.URL.Path != path.Clean(req.URL.Path) {
		return nil
	}
	for i := range setupKeyRoutes {
		if setupKeyRoutes[i].method == req.Method && setupKeyPatternMatches(setupKeyRoutes[i].pattern, req.URL.Path) {
			return &setupKeyRoutes[i]
		}
	}
	return nil
}

func setupKeyPatternMatches(pattern, requestPath string) bool {
	if prefix, ok := strings.CutSuffix(pattern, "..."); ok {
		return len(requestPath) > len(prefix) && strings.HasPrefix(requestPath, prefix)
	}
	want, got := strings.Split(pattern, "/"), strings.Split(requestPath, "/")
	if len(want) != len(got) {
		return false
	}
	for i := range want {
		if want[i] != got[i] && (want[i] != "{id}" || got[i] == "") {
			return false
		}
	}
	return true
}

// setupKeyRecordForRequest lends a setup key the scopes its request needs. Any
// other token, and a setup key anywhere else, is returned as it is.
func setupKeyRecordForRequest(req *http.Request, record config.APITokenRecord) config.APITokenRecord {
	if !isSetupKeyScopes(record.Scopes) {
		return record
	}
	// The marker stays, so that admitSetupKeyRequest still recognises the key.
	scopes := []string{config.ScopeSetupAssist}
	if route := setupKeyRouteFor(req); route != nil {
		scopes = append(scopes, config.ScopeMonitoringRead, config.ScopeSettingsRead)
		if route.method != http.MethodGet {
			scopes = append(scopes, config.ScopeMonitoringWrite, config.ScopeSettingsWrite)
		}
	}
	record.Scopes = scopes
	return record
}

// admitSetupKeyRequest refuses a setup key on every API route it was not made
// for, including routes that check a sign-in but no scope. Requests without a
// setup key pass.
func admitSetupKeyRequest(w http.ResponseWriter, req *http.Request) bool {
	record := getAPITokenRecordFromRequest(req)
	if record == nil || !isSetupKeyScopes(record.Scopes) {
		return true
	}
	route := setupKeyRouteFor(req)
	if route == nil {
		writeErrorResponse(w, http.StatusForbidden, "setup_key_not_allowed", "A setup key cannot do this. Ask the person who runs Pulse to do it in Pulse.", nil)
		return false
	}
	if route.fields == nil {
		return true
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, maxSetupKeyBody))
	if err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_request", "Invalid request body", nil)
		return false
	}
	var sent map[string]json.RawMessage
	if err := json.Unmarshal(body, &sent); err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_request", "Invalid request body", nil)
		return false
	}
	for field := range sent {
		if !slices.Contains(route.fields, field) {
			writeErrorResponse(w, http.StatusForbidden, "setup_key_not_allowed",
				fmt.Sprintf("A setup key can send only these fields here: %s.", strings.Join(route.fields, ", ")), nil)
			return false
		}
	}
	req.Body = io.NopCloser(bytes.NewReader(body))
	return true
}

// validateSetupKeyRequest holds a new setup key to its one scope and a short
// life. Token requests that do not ask for the scope pass.
func validateSetupKeyRequest(scopes []string, expiresIn *string) error {
	if !isSetupKeyScopes(scopes) {
		return nil
	}
	if len(scopes) != 1 {
		return fmt.Errorf("%s cannot be combined with other scopes", config.ScopeSetupAssist)
	}
	if expiresIn != nil {
		if lifetime, err := time.ParseDuration(*expiresIn); err == nil && lifetime <= maxSetupKeyLifetime {
			return nil
		}
	}
	return errors.New("a setup key needs an expiresIn of 24h or less")
}
