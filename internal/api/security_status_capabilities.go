package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	internalauth "github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	"github.com/rcourtman/pulse-go-rewrite/pkg/edition"
)

type securityStatusSettingsCapabilities struct {
	// InfrastructureRead mirrors the RequireAdmin + settings:read gate that
	// every data source behind Settings → Infrastructure enforces
	// (/api/connections, /api/config/nodes, /api/system/settings,
	// /api/truenas/connections, /api/vmware/connections, and /api/discover,
	// which needs settings:write on top). Serving it lets the nav hide a page
	// that would otherwise mount 15s and 30s pollers whose every request is
	// refused and logged at warn level.
	InfrastructureRead bool `json:"infrastructureRead"`
	// AvailabilityRead, DiagnosticsRead, and SystemLogsRead mirror the
	// RequireAdmin + settings:read guards on the read routes mounted by those
	// Settings panels.
	AvailabilityRead bool `json:"availabilityRead"`
	DiagnosticsRead  bool `json:"diagnosticsRead"`
	SystemLogsRead   bool `json:"systemLogsRead"`
	// PulseIntelligenceRead also includes read:settings authorization because
	// /api/settings/ai applies RequirePermission before its handler repeats the
	// settings:read admin/scope check.
	PulseIntelligenceRead bool `json:"pulseIntelligenceRead"`
	// ReportingRead includes read:nodes authorization as well as the explicit
	// admin session and settings:read checks on the reporting catalog route.
	// The advanced_reporting feature gate remains a separate UI concern.
	ReportingRead bool `json:"reportingRead"`
	// SystemSettingsRead mirrors the same RequireAdmin + settings:read gate for
	// the System → Network, Pulse server updates, and Recovery tabs, whose
	// panels read and write the public URL and CORS boundaries, the server
	// update channel, and backup polling plus config export/import. It is a
	// sibling of InfrastructureRead rather than a reuse of it: they happen to
	// share a derivation today, but each names the surface it describes, so
	// tightening one gate cannot silently hide the other's tabs. System →
	// General stays ungated - theme, language, and unit preferences there are
	// user-scoped, not instance administration.
	SystemSettingsRead bool `json:"systemSettingsRead"`
	// PatrolRun answers the RequireAdmin + ai:execute gate on
	// POST /api/ai/patrol/run from this snapshot (securityStatusCanRunPatrol),
	// so a surface that starts a Patrol run (alert Investigate) is offered to
	// the sessions the route accepts.
	PatrolRun bool `json:"patrolRun"`
	// DiscoveryRead mirrors the RequireAdmin + settings:write gate on
	// GET/POST /api/discover so org-scoped managers do not poll host LAN
	// discovery inside isolated workspaces.
	DiscoveryRead bool `json:"discoveryRead"`
	// ActionApprove mirrors requireActionCapability(..., ActionApprove) on
	// /api/ai/approvals and /api/actions/pending so sessions without approval
	// authority do not poll those queues.
	ActionApprove bool `json:"actionApprove"`
	// AlertPolicyWrite mirrors requireAlertPolicyManager + ScopeMonitoringWrite
	// on /api/alerts/config (PUT), /api/alerts/deadman/config (PUT),
	// /api/alerts/intent-policies (PUT), /api/alerts/activate (POST), and
	// /api/alerts/history (DELETE). It admits instance administrators,
	// organization owners/admins, browser/proxy users holding an explicit RBAC
	// write grant on alerts (such as the built-in operator role), and API
	// tokens carrying monitoring:write, allowing Alerts to gate threshold and
	// schedule editing separately from notification-destination management.
	AlertPolicyWrite    bool `json:"alertPolicyWrite"`
	APIAccessRead       bool `json:"apiAccessRead"`
	APIAccessWrite      bool `json:"apiAccessWrite"`
	AuthenticationRead  bool `json:"authenticationRead"`
	AuthenticationWrite bool `json:"authenticationWrite"`
	SingleSignOnRead    bool `json:"singleSignOnRead"`
	SingleSignOnWrite   bool `json:"singleSignOnWrite"`
	Roles               bool `json:"roles"`
	Users               bool `json:"users"`
	AuditLog            bool `json:"auditLog"`
	AuditWebhooksRead   bool `json:"auditWebhooksRead"`
	AuditWebhooksWrite  bool `json:"auditWebhooksWrite"`
	RelayRead           bool `json:"relayRead"`
	RelayWrite          bool `json:"relayWrite"`
	BillingAdmin        bool `json:"billingAdmin"`
}

type securityStatusSessionCapabilities struct {
	DemoMode         bool `json:"demoMode"`
	AssistantEnabled bool `json:"assistantEnabled"`
}

type securityStatusPresentationPolicy struct {
	DemoMode       bool `json:"demoMode"`
	ReadOnly       bool `json:"readOnly"`
	HideCommercial bool `json:"hideCommercial"`
	HideUpgrade    bool `json:"hideUpgrade"`
}

type securityStatusAuthSnapshot struct {
	request       *http.Request
	authenticated bool
	authMethod    string
	username      string
	proxyIsAdmin  bool
	// proxyPassesAdminCheck is what ensureAdminSession answers for a proxy
	// user: the admin role, or an RBAC administrator grant.
	proxyPassesAdminCheck bool
	sessionIsAdmin        bool
	// sessionManagesOrg is set for an org-scoped session that
	// ensureOrgAdminSession admits: an owner or admin of the request's
	// organization, or the configured admin. It widens only the org-bound
	// settings surfaces, never sessionIsAdmin, so instance administration and
	// the privileged status fields stay closed to org-scoped sessions.
	sessionManagesOrg bool
	sessionIsRecovery bool
	tokenRecord       *config.APITokenRecord
}

func (s securityStatusAuthSnapshot) tokenScopes() []string {
	if s.tokenRecord == nil {
		return nil
	}
	return append([]string{}, s.tokenRecord.Scopes...)
}

func (s securityStatusAuthSnapshot) hasScopes(scopes ...string) bool {
	if s.tokenRecord == nil {
		return true
	}
	for _, scope := range scopes {
		if scope == "" {
			continue
		}
		if !s.tokenRecord.HasScope(scope) {
			return false
		}
	}
	return true
}

func (s securityStatusAuthSnapshot) passesPrivilegedSessionGate() bool {
	if !s.authenticated {
		return false
	}
	switch s.authMethod {
	case "session":
		return s.sessionIsAdmin
	case "proxy":
		return s.proxyPassesAdminCheck
	}
	return true
}

func (s securityStatusAuthSnapshot) canAccessAdminSurface(scopes ...string) bool {
	if !s.authenticated {
		return false
	}

	switch s.authMethod {
	case "proxy":
		if !s.proxyIsAdmin {
			return false
		}
	case "session":
		if !s.sessionIsAdmin {
			return false
		}
	}

	return s.hasScopes(scopes...)
}

func (r *Router) buildSecurityStatusAuthSnapshot(req *http.Request) securityStatusAuthSnapshot {
	if r == nil || req == nil || r.config == nil {
		return securityStatusAuthSnapshot{}
	}

	if adminBypassEnabled() {
		snapshotReq := attachAdminBypassContext(attachUserContext(req, "admin"))
		return securityStatusAuthSnapshot{
			request:        snapshotReq,
			authenticated:  true,
			authMethod:     "bypass",
			username:       "admin",
			sessionIsAdmin: true,
		}
	}

	if r.config.ProxyAuthSecret != "" {
		if valid, username, isAdmin := CheckProxyAuth(r.config, req); valid {
			snapshotReq := req
			if username != "" {
				snapshotReq = attachUserContext(req, username)
			}
			return securityStatusAuthSnapshot{
				request:               snapshotReq,
				authenticated:         true,
				authMethod:            "proxy",
				username:              username,
				proxyIsAdmin:          isAdmin,
				proxyPassesAdminCheck: isAdmin || sessionUserHasRBACAdminGrant(username),
			}
		}
	}

	if token := strings.TrimSpace(req.Header.Get("X-API-Token")); token != "" {
		// Validation updates token metadata. Share the normal auth path's
		// exclusive writer and detached record before deriving capabilities.
		config.Mu.RLock()
		record, ok := validateAPITokenLocked(r.config, token)
		config.Mu.RUnlock()
		if ok {
			snapshotReq := req
			attachAPITokenRecord(snapshotReq, record)
			tokenUsername := apiTokenAuthenticatedUser(record)
			snapshotReq = attachUserContext(snapshotReq, tokenUsername)
			recordClone := record.Clone()
			return securityStatusAuthSnapshot{
				request:       snapshotReq,
				authenticated: true,
				authMethod:    "api_token",
				username:      tokenUsername,
				tokenRecord:   &recordClone,
			}
		}
	}

	if cookie, err := readSessionCookie(req); err == nil && cookie.Value != "" && ValidateSession(cookie.Value) {
		username := strings.TrimSpace(GetSessionUsername(cookie.Value))
		snapshotReq := attachUserContext(req, username)
		// Same privilege rule as ensureAdminSession: the configured admin
		// identity or an explicit RBAC admin grant (including SSO group role
		// mappings). Org-scoped sessions keep their own management rules.
		sessionIsAdmin := false
		sessionManagesOrg := false
		recovery := requestHoldsRecoverySession(req)
		if sessionIsOrgScoped(req) {
			sessionManagesOrg = sessionUserHasSettingsAdminPrivileges(r.config, req, username)
		} else {
			sessionIsAdmin = sessionUserCarriesAdminPrivileges(r.config, username) || recovery
		}
		return securityStatusAuthSnapshot{
			request:           snapshotReq,
			authenticated:     true,
			authMethod:        "session",
			username:          username,
			sessionIsAdmin:    sessionIsAdmin,
			sessionManagesOrg: sessionManagesOrg,
			sessionIsRecovery: recovery,
		}
	}

	return securityStatusAuthSnapshot{}
}

func (r *Router) canAccessPermissionSurface(snapshot securityStatusAuthSnapshot, action, resource string, scopes ...string) bool {
	if !snapshot.authenticated || snapshot.request == nil {
		return false
	}

	// Every route behind these surfaces also applies ensureAdminSession, so an
	// RBAC grant on the resource alone does not open one to a proxy user.
	if snapshot.authMethod == "proxy" && !snapshot.proxyPassesAdminCheck {
		return false
	}

	// Without a real RBAC authorizer, Authorize allows every action, so it
	// cannot be the sole input to a capability. The routes these capabilities
	// describe are still gated, by ensureSettingsScope and in turn
	// ensureAdminSession, so reporting the capability from the authorizer alone
	// advertises a surface the caller will be refused: the tab renders and its
	// first request comes back 403. Fall back to the same admin identity the
	// routes enforce, which snapshot.sessionIsAdmin already derives from
	// sessionUserCarriesAdminPrivileges. Only the proxy half of this rule was
	// ever written, so session and SSO callers were told they could reach API
	// token management and SSO provider configuration when they could not.
	if _, isDefaultAuthorizer := r.authorizer.(*internalauth.DefaultAuthorizer); isDefaultAuthorizer {
		switch snapshot.authMethod {
		case "proxy":
			if !snapshot.proxyIsAdmin {
				return false
			}
		case "session":
			if !snapshot.sessionIsAdmin {
				return false
			}
		}
	}

	if snapshot.sessionIsRecovery && snapshot.sessionIsAdmin {
		return true
	}

	allowed, err := r.authorizer.Authorize(snapshot.request.Context(), action, resource)
	if err != nil || !allowed {
		return false
	}

	return snapshot.hasScopes(scopes...)
}

func (r *Router) canAccessPlatformAdminSurface(snapshot securityStatusAuthSnapshot) bool {
	if !snapshot.authenticated {
		return false
	}

	switch snapshot.authMethod {
	case "bypass":
		return true
	case "session":
		// RequirePlatformAdmin does not admit a recovery session.
		return snapshot.sessionIsAdmin && !snapshot.sessionIsRecovery
	case "proxy":
		return snapshot.proxyIsAdmin
	case "api_token":
		return false
	default:
		return false
	}
}

func (r *Router) securityStatusSettingsCapabilitiesFromSnapshot(snapshot securityStatusAuthSnapshot) securityStatusSettingsCapabilities {
	if !snapshot.authenticated {
		return securityStatusSettingsCapabilities{}
	}

	canAdminSettings := snapshot.canAccessAdminSurface(config.ScopeSettingsRead, config.ScopeSettingsWrite)
	canReadSettings := snapshot.canAccessAdminSurface(config.ScopeSettingsRead)
	canManageUsers := r.canAccessPermissionSurface(snapshot, internalauth.ActionAdmin, internalauth.ResourceUsers)
	canReadAudit := snapshot.passesPrivilegedSessionGate() &&
		r.canAccessPermissionSurface(snapshot, internalauth.ActionRead, internalauth.ResourceAuditLogs, config.ScopeAuditRead) ||
		snapshot.tokenRecord == nil && requestHoldsAuditReadGrant(r.config, r.authorizer, snapshot.request)
	canManageRoles := snapshot.passesPrivilegedSessionGate() && canManageUsers
	canReadPulseIntelligence := canReadSettings &&
		r.canAccessPermissionSurface(snapshot, internalauth.ActionRead, internalauth.ResourceSettings, config.ScopeSettingsRead)
	canReadReporting := canReadSettings &&
		r.canAccessPermissionSurface(snapshot, internalauth.ActionRead, internalauth.ResourceNodes, config.ScopeSettingsRead)

	// Infrastructure, availability, and reporting are org-bound: their routes
	// use RequireOrgAdmin / ensureOrgAdminSession, which admit an org manager
	// inside their own organization, and their handlers read that
	// organization's config, monitor state and metrics store. A provider
	// opening a client workspace lands there as the org owner, and without
	// these the settings navigation hides the pages that connect the client's
	// systems and build its reports. Reporting also needs read:nodes, which
	// RequirePermission checks before the session rule. Every other capability
	// stays instance administration.
	canReadOrgSettings := canReadSettings || snapshot.sessionManagesOrg
	if snapshot.sessionManagesOrg && !canReadReporting {
		allowed, err := r.authorizer.Authorize(snapshot.request.Context(), internalauth.ActionRead, internalauth.ResourceNodes)
		canReadReporting = err == nil && allowed
	}

	return securityStatusSettingsCapabilities{
		InfrastructureRead:    canReadOrgSettings,
		AvailabilityRead:      canReadOrgSettings,
		PulseIntelligenceRead: canReadPulseIntelligence,
		DiagnosticsRead:       canReadSettings,
		SystemLogsRead:        canReadSettings,
		ReportingRead:         canReadReporting,
		SystemSettingsRead:    canReadSettings,
		PatrolRun:             r.securityStatusCanRunPatrol(snapshot),
		DiscoveryRead:         canAdminSettings,
		ActionApprove:         r.securityStatusCanApproveActions(snapshot),
		AlertPolicyWrite:      r.securityStatusCanWriteAlertPolicy(snapshot),
		APIAccessRead:         r.canAccessPermissionSurface(snapshot, internalauth.ActionAdmin, internalauth.ResourceUsers, config.ScopeSettingsRead),
		APIAccessWrite:        r.canAccessPermissionSurface(snapshot, internalauth.ActionAdmin, internalauth.ResourceUsers, config.ScopeSettingsWrite),
		AuthenticationRead:    canReadSettings,
		AuthenticationWrite:   canAdminSettings,
		SingleSignOnRead:      r.canAccessPermissionSurface(snapshot, internalauth.ActionAdmin, internalauth.ResourceUsers, config.ScopeSettingsRead),
		SingleSignOnWrite:     r.canAccessPermissionSurface(snapshot, internalauth.ActionAdmin, internalauth.ResourceUsers, config.ScopeSettingsWrite),
		Roles:                 canManageRoles,
		Users:                 canManageRoles,
		AuditLog:              canReadAudit,
		AuditWebhooksRead: snapshot.passesPrivilegedSessionGate() &&
			r.canAccessPermissionSurface(snapshot, internalauth.ActionAdmin, internalauth.ResourceAuditLogs, config.ScopeSettingsRead) &&
			r.canAccessPermissionSurface(snapshot, internalauth.ActionAdmin, internalauth.ResourceAuditLogs, config.ScopeSettingsWrite),
		AuditWebhooksWrite: snapshot.passesPrivilegedSessionGate() && r.canAccessPermissionSurface(snapshot, internalauth.ActionAdmin, internalauth.ResourceAuditLogs, config.ScopeSettingsWrite),
		RelayRead:          canReadSettings,
		RelayWrite:         canAdminSettings,
		BillingAdmin:       r.canAccessPlatformAdminSurface(snapshot),
	}
}

// securityStatusCanRunPatrol answers the RequireAdmin + ai:execute gate on
// POST /api/ai/patrol/run from the security status snapshot, reading
// credentials the way every other admin capability does, so it validates no
// token and has no side effect. It departs from canAccessAdminSurface where
// ensureAdminSession disagrees with that helper in ways a browser meets: an
// instance administrator on an org-scoped session is admitted, an
// organization-bound token is refused whatever its scopes, and a session cookie
// riding along with a token must belong to an instance administrator. The
// snapshot's remaining gaps (recovery-session binding, proxy-over-token
// precedence, Bearer-only tokens, the dev bypass beside an explicit token) are
// shared with every settings capability.
func (r *Router) securityStatusCanRunPatrol(snapshot securityStatusAuthSnapshot) bool {
	if r == nil || r.config == nil || !snapshot.authenticated {
		return false
	}
	switch snapshot.authMethod {
	case "session":
		return snapshot.sessionIsAdmin || sessionUserCarriesAdminPrivileges(r.config, snapshot.username)
	case "api_token":
		if !tokenActsForInstance(snapshot.tokenRecord) || !snapshot.hasScopes(config.ScopeAIExecute) {
			return false
		}
		if snapshot.request != nil {
			if cookie, err := readSessionCookie(snapshot.request); err == nil && cookie.Value != "" && ValidateSession(cookie.Value) {
				return sessionUserCarriesAdminPrivileges(r.config, strings.TrimSpace(GetSessionUsername(cookie.Value)))
			}
		}
		return true
	}
	return snapshot.canAccessAdminSurface(config.ScopeAIExecute)
}

func (r *Router) securityStatusCanApproveActions(snapshot securityStatusAuthSnapshot) bool {
	if r == nil || r.config == nil || !snapshot.authenticated || snapshot.request == nil {
		return false
	}
	return requestHasActionCapability(r.config, r.authorizer, snapshot.request, internalauth.ActionApprove)
}

func (r *Router) securityStatusCanWriteAlertPolicy(snapshot securityStatusAuthSnapshot) bool {
	if r == nil || r.config == nil || !snapshot.authenticated || snapshot.request == nil {
		return false
	}
	switch snapshot.authMethod {
	case "bypass":
		return true
	case "api_token":
		if !snapshot.hasScopes(config.ScopeMonitoringWrite) {
			return false
		}
		if sessionUser, bySession := requestSessionUser(snapshot.request); bySession {
			return sessionUserCarriesAdminPrivileges(r.config, sessionUser) ||
				sessionUserHasSettingsAdminPrivileges(r.config, snapshot.request, sessionUser)
		}
		return true
	case "session":
		if snapshot.sessionIsAdmin || snapshot.sessionManagesOrg {
			return true
		}
		return requestHoldsAlertWriteGrant(r.authorizer, snapshot.request)
	case "proxy":
		if snapshot.proxyIsAdmin {
			return true
		}
		return requestHoldsAlertWriteGrant(r.authorizer, snapshot.request)
	default:
		return false
	}
}

func (r *Router) securityStatusSessionCapabilities(ctx context.Context) securityStatusSessionCapabilities {
	demoMode := r != nil && r.config != nil && r.config.DemoMode
	assistantEnabled := false
	if r != nil && r.aiSettingsHandler != nil {
		assistantEnabled = r.aiSettingsHandler.AssistantEnabled(ctx)
	}
	return securityStatusSessionCapabilities{
		DemoMode:         demoMode,
		AssistantEnabled: assistantEnabled,
	}
}

// resolveSecurityStatusPresentationPolicy maps commercial suppression inputs
// to the served policy. Ordinary free self-hosted sessions stay opt-in and do
// not receive upgrade prompts. Hosted sessions and installs with existing paid
// or recovery context may expose the commercial navigation; a compiled
// Pro-edition binary counts as paid context because it is only distributed
// through the paid broker flow, and hiding Plans & Billing from it strands a
// customer with no way to find the activation form. Demo mode and white-label
// runtimes remain fully suppressed.
func resolveSecurityStatusPresentationPolicy(demoMode, whiteLabel, commercialContext bool) securityStatusPresentationPolicy {
	hideCommercial := demoMode || whiteLabel
	return securityStatusPresentationPolicy{
		DemoMode:       demoMode,
		ReadOnly:       demoMode,
		HideCommercial: hideCommercial,
		HideUpgrade:    hideCommercial || !commercialContext,
	}
}

func (r *Router) securityStatusPresentationPolicy(ctx context.Context) securityStatusPresentationPolicy {
	demoMode := r != nil && r.config != nil && r.config.DemoMode
	whiteLabel := false
	commercialContext := r != nil && r.hostedMode
	if edition.IsPro() {
		// The compiled Pro binary reaches an install only through the paid
		// broker flow, so the session was never an ordinary free self-hosted
		// one — even before its license activates. Without this, the only
		// navigation entry holding the activation form is hidden exactly
		// while the install is unlicensed. Community binaries with or
		// without a license key are unaffected.
		commercialContext = true
	}
	if r != nil && !demoMode {
		if svc := getLicenseServiceForContext(ctx); svc != nil {
			whiteLabel = svc.HasFeature(featureWhiteLabelValue)
			if lic := svc.Current(); lic != nil && lic.Claims.Tier != licenseTierFreeValue {
				commercialContext = true
			}
			switch strings.ToLower(strings.TrimSpace(svc.SubscriptionState())) {
			case "active", "grace", "canceled", "suspended", "trial":
				commercialContext = true
			}
		}
	}
	return resolveSecurityStatusPresentationPolicy(demoMode, whiteLabel, commercialContext)
}
