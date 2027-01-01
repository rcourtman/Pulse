package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentcapabilities"
	"github.com/rcourtman/pulse-go-rewrite/internal/api/apicontext"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	"github.com/rs/zerolog/log"
)

type OrganizationContextKey = apicontext.OrganizationContextKey

const (
	OrgIDContextKey        = apicontext.OrgIDContextKey
	OrgContextKey          = apicontext.OrgContextKey
	subStateActive  string = "active"
	subStateGrace   string = "grace"
	subStateTrial   string = "trial"
)

// TenantMiddleware extracts the organization ID from the request and
// sets up the context for multi-tenant isolation.
type TenantMiddleware struct {
	persistence *config.MultiTenantPersistence
	authChecker AuthorizationChecker
	hostedMode  bool
	portalURL   string
}

// TenantMiddlewareConfig holds configuration for the tenant middleware.
type TenantMiddlewareConfig struct {
	Persistence *config.MultiTenantPersistence
	AuthChecker AuthorizationChecker
	HostedMode  bool
	// PortalURL is the hosted workspace's sign-in portal, when it has one.
	PortalURL string
}

// resolveTenantOrgID returns the request's organization. Once TenantMiddleware
// has authorized an organization, that decision wins: it may have chosen a
// landing organization for a request that named none, and handlers must act on
// the organization that was authorized, not re-derive one from the request.
func resolveTenantOrgID(r *http.Request) string {
	if r != nil {
		// Read the context value directly: GetOrgID reports "default" when
		// TenantMiddleware has not run, which must not mask the request's own
		// selection or its org-bound token.
		if authorized, ok := r.Context().Value(OrgIDContextKey).(string); ok && strings.TrimSpace(authorized) != "" {
			return strings.TrimSpace(authorized)
		}
	}
	return requestedTenantOrgID(r)
}

// requestNamesTenantOrg reports whether the request selected an organization
// with the X-Pulse-Org-ID header or the organization cookie.
func requestNamesTenantOrg(r *http.Request) bool {
	if r == nil {
		return false
	}
	if strings.TrimSpace(r.Header.Get("X-Pulse-Org-ID")) != "" {
		return true
	}
	cookie, err := r.Cookie(CookieNameOrgID)
	return err == nil && strings.TrimSpace(cookie.Value) != ""
}

func requestedTenantOrgID(r *http.Request) string {
	orgID := ""
	explicitOrg := false

	if r != nil {
		orgID = strings.TrimSpace(r.Header.Get("X-Pulse-Org-ID"))
		explicitOrg = orgID != ""
		if orgID == "" {
			if cookie, err := r.Cookie(CookieNameOrgID); err == nil {
				orgID = strings.TrimSpace(cookie.Value)
				explicitOrg = orgID != ""
			}
		}
	}

	if orgID == "" {
		orgID = "default"
	}

	// Cloud/agent UX: if no org was explicitly selected, prefer an org-bound token.
	// This enables tenant-scoped install commands that only need --token.
	if !explicitOrg && orgID == "default" && r != nil {
		if tokenVal := auth.GetAPIToken(r.Context()); tokenVal != nil {
			if t, ok := tokenVal.(*config.APITokenRecord); ok && t != nil {
				if strings.TrimSpace(t.OrgID) != "" {
					orgID = strings.TrimSpace(t.OrgID)
				} else if len(t.OrgIDs) == 1 && strings.TrimSpace(t.OrgIDs[0]) != "" {
					orgID = strings.TrimSpace(t.OrgIDs[0])
				}
			}
		}
	}

	return orgID
}

func NewTenantMiddleware(p *config.MultiTenantPersistence) *TenantMiddleware {
	return &TenantMiddleware{persistence: p}
}

// NewTenantMiddlewareWithConfig creates a new TenantMiddleware with full configuration.
func NewTenantMiddlewareWithConfig(cfg TenantMiddlewareConfig) *TenantMiddleware {
	return &TenantMiddleware{
		persistence: cfg.Persistence,
		authChecker: cfg.AuthChecker,
		hostedMode:  cfg.HostedMode,
		portalURL:   cfg.PortalURL,
	}
}

// retireStaleOrgSelection handles a browser opening a page while its
// organization cookie still names an organization that was deleted or
// suspended, or that the user has left. Refusing the page would show raw JSON
// and leave no way to reach another organization, so it forgets the selection
// and sends the browser to the start page, where the normal landing and access
// rules apply. Only page loads qualify: data requests keep their refusal, and
// nothing is served from the refused organization.
func (m *TenantMiddleware) retireStaleOrgSelection(w http.ResponseWriter, r *http.Request) bool {
	if m.hostedMode || r.Method != http.MethodGet || !orgNeutralBootstrapRequest(r) ||
		strings.HasPrefix(r.URL.Path, "/api/") ||
		!strings.Contains(r.Header.Get("Accept"), "text/html") ||
		strings.TrimSpace(r.Header.Get("X-Pulse-Org-ID")) != "" ||
		getAPITokenRecordFromRequest(r) != nil || !requestNamesTenantOrg(r) {
		return false
	}
	http.SetCookie(w, &http.Cookie{
		Name:     CookieNameOrgID,
		Path:     "/",
		MaxAge:   -1,
		SameSite: http.SameSiteLaxMode,
		Secure:   isConnectionSecure(r),
	})
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, "/", http.StatusFound)
	return true
}

func (m *TenantMiddleware) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 1. Extract Org ID
		// Priority:
		// 1. Header: X-Pulse-Org-ID (for API clients/agents)
		// 2. Cookie: pulse_org_id (for browser session)
		// 3. Fallback: "default" (for backward compatibility)

		orgID := requestedTenantOrgID(r)

		// A signed-in user who did not name an organization lands in the
		// organization the access policy picks: a hosted runtime's own
		// workspace, or, where shared-process multi-organization mode limits
		// the default organization, the first organization they belong to. The
		// app shell and bootstrap reads then load in their own organization
		// instead of an empty or forbidden default.
		policy, _ := m.authChecker.(contextAuthorizationChecker)
		namedOrg := requestNamesTenantOrg(r)
		if policy != nil && !namedOrg && orgID == "default" && !isAdminBypassRequest(r.Context()) &&
			getAPITokenRecordFromRequest(r) == nil {
			if userID := auth.GetUser(r.Context()); userID != "" {
				if landing := policy.LandingOrgID(r.Context(), userID); landing != "" {
					orgID = landing
				}
			}
		}

		// The cookie outlives the organization it names. The app shell must
		// still load once that organization is deleted, or a browser shows an
		// error body with no way to select another one.
		if orgID != "default" && strings.TrimSpace(r.Header.Get("X-Pulse-Org-ID")) == "" &&
			getAPITokenRecordFromRequest(r) == nil && orgNeutralBootstrapRequest(r) &&
			m.persistence != nil && !m.persistence.OrgExists(orgID) {
			if m.retireStaleOrgSelection(w, r) {
				return
			}
			orgID = "default"
		}

		var loadedOrg *models.Organization

		// 2. Validate Organization Exists (only for non-default orgs)
		// This must check existence WITHOUT creating directories to prevent DoS.
		// It also must run BEFORE feature checks to ensure invalid org IDs return 400 (Bad Request)
		// rather than 501/402 (feature disabled/unlicensed).
		if orgID != "default" && m.persistence != nil {
			if !m.persistence.OrgExists(orgID) {
				writeJSONError(w, http.StatusBadRequest, "invalid_org", "Invalid Organization ID")
				return
			}
		}

		// 2b. Load org metadata and enforce lifecycle status for non-default orgs.
		// If loading fails, keep backward-compatible behavior by falling back later.
		if orgID != "default" && m.persistence != nil {
			org, loadErr := m.persistence.LoadOrganization(orgID)
			if loadErr == nil && org != nil {
				loadedOrg = org
				if orgRefusesRequests(org) {
					// A hosted workspace holds one client, so there is no other
					// organization to open and the page says who can help.
					if m.hostedMode && wantsHTMLPage(r) {
						writeOrganizationSuspendedPage(w, models.NormalizeOrgStatus(org.Status) == models.OrgStatusPendingDeletion, m.hostedMode, m.portalURL)
						return
					}
					if m.retireStaleOrgSelection(w, r) {
						return
					}
					// The browser sends the last organization it used with every
					// request. Signing in, the app shell and the list of a
					// user's organizations read nothing from that organization,
					// so serve them outside it, or a user of several
					// organizations could not leave the suspended one. An open
					// page still learns from the health check that it is cut off.
					if r.URL.Path == "/api/health" || !orgNeutralBootstrapRequest(r) || getAPITokenRecordFromRequest(r) != nil {
						writeJSONError(w, http.StatusForbidden, "org_suspended", "Organization is suspended")
						return
					}
					orgID, loadedOrg = "default", nil
				}
			}
		}

		// 3. Tenant access gating for non-default orgs.
		// Hosted mode: tenant routing is infrastructure — check subscription lifecycle instead of FeatureMultiTenant.
		// Self-hosted mode: non-default orgs require PULSE_MULTI_TENANT_ENABLED=true AND FeatureMultiTenant (Enterprise/MSP).
		if orgID != "default" {
			if m.hostedMode {
				// Hosted mode: verify the org has a valid subscription or bounded trial.
				checkCtx := context.WithValue(r.Context(), OrgIDContextKey, orgID)
				if !isHostedWorkspaceOpen(checkCtx, orgID) {
					writeHostedSubscriptionRequiredError(w)
					return
				}
			} else {
				// Self-hosted mode: multi-tenant requires feature flag + Enterprise license.
				if !IsMultiTenantEnabled() {
					writeMultiTenantDisabledError(w)
					return
				}
				checkCtx := context.WithValue(r.Context(), OrgIDContextKey, orgID)
				if !hasMultiTenantFeatureForContext(checkCtx) {
					writeMultiTenantRequiredError(w)
					return
				}
			}
		}

		// 4. Authorization Check
		// Check if the authenticated user/token is allowed to access this organization.
		// Note: This runs AFTER AuthContextMiddleware, so auth context is available.
		if m.authChecker != nil {
			// Dev-only emergency bypass should skip tenant membership checks too.
			// Use request context marker to avoid leaking global bypass state across tests.
			if isAdminBypassRequest(r.Context()) {
				ctx := context.WithValue(r.Context(), OrgIDContextKey, orgID)
				org := loadedOrg
				if org == nil {
					org = &models.Organization{ID: orgID, DisplayName: orgID}
				}
				ctx = context.WithValue(ctx, OrgContextKey, org)
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}

			// Get API token from context (set by AuthContextMiddleware)
			var token *config.APITokenRecord
			if tokenVal := auth.GetAPIToken(r.Context()); tokenVal != nil {
				if t, ok := tokenVal.(*config.APITokenRecord); ok {
					token = t
				}
			}

			// Get user ID from context (set by AuthContextMiddleware)
			userID := auth.GetUser(r.Context())

			// Only perform authorization check if we have auth context
			// If no auth context, the route's RequireAuth will handle authentication errors
			if token != nil || userID != "" {
				// Perform authorization check using the interface method
				var result AuthorizationResult
				if policy != nil {
					result = policy.CheckAccessContext(r.Context(), token, userID, orgID)
				} else {
					result = m.authChecker.CheckAccess(token, userID, orgID)
				}
				// A signed-in user who cannot use the default organization may
				// still load the app shell, see their sign-in state, list their
				// organizations, handle invitations and sign out, including
				// with a stale default selection. Those routes do not read
				// default-org data.
				if !result.Allowed && policy != nil && orgID == "default" && token == nil && orgNeutralBootstrapRequest(r) {
					result = AuthorizationResult{Allowed: true, Reason: "Organization-neutral route"}
				}
				if !result.Allowed {
					if orgID != "default" && m.retireStaleOrgSelection(w, r) {
						return
					}
					log.Warn().
						Str("org_id", orgID).
						Str("user_id", userID).
						Str("reason", result.Reason).
						Msg("Unauthorized access attempt to organization")
					code := "access_denied"
					if orgID == "default" && token == nil {
						// An unbound app-bootstrap read may clear a stale
						// default selection and land in the user's own org.
						// Established reads must retain their selected org.
						code = "default_org_access_denied"
					}
					writeJSONError(w, http.StatusForbidden, code, result.Reason)
					return
				}
			}
		}

		// 5. Inject into Context
		ctx := context.WithValue(r.Context(), OrgIDContextKey, orgID)
		ctx = withOrgAccessChecker(ctx, policy)

		org := loadedOrg
		if org == nil {
			org = &models.Organization{ID: orgID, DisplayName: orgID}
		}
		ctx = context.WithValue(ctx, OrgContextKey, org)

		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// writeJSONError writes the agent-stable error envelope.
//
// The shape is `{"error": "<stable_code>", "message": "<human>"}`,
// in contrast to the platform-wide APIError envelope written by
// writeErrorResponse (where the stable code lives under `code` and
// `error` carries the human message). Agent-surface endpoints emit
// this shape so external agents can branch on the `error` field
// without remembering which envelope a given capability uses.
func writeJSONError(w http.ResponseWriter, status int, code, message string) {
	writeJSONErrorWithDetails(w, status, code, message, nil)
}

// writeJSONErrorWithDetails extends writeJSONError with an optional
// `details` map for field-level failure reasons. When non-empty, the
// envelope grows a third top-level `details` field so agents see
// structured per-field reasons (e.g. which body field failed
// validation) without parsing the human message. Empty/nil details
// preserve the two-field shape so the contract for callers that
// don't pass details stays unchanged.
//
// Used by the action endpoints (actions.go) where the platform-wide
// writeErrorResponse calls historically passed a details map; the
// agent-stable envelope now carries the same information at the
// matching key. The pattern lets future agent-surface endpoints
// adopt structured field reasons without growing yet another
// envelope shape.
func writeJSONErrorWithDetails(w http.ResponseWriter, status int, code, message string, details map[string]string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	body := agentcapabilities.NewErrorEnvelope(code, message, details)
	_ = json.NewEncoder(w).Encode(body)
}

// Helper to get OrgID from context
func GetOrgID(ctx context.Context) string {
	return apicontext.OrgID(ctx)
}

// Helper to get Organization from context
func GetOrganization(ctx context.Context) *models.Organization {
	return apicontext.Organization(ctx)
}

// isHostedSubscriptionValid checks whether a hosted Cloud tenant has a valid subscription
// or a bounded trial. This replaces the FeatureMultiTenant check for hosted mode, where
// tenant routing is infrastructure rather than a paid feature.
//
// Trial validity requires both that an end timestamp exists AND that the
// current time has not passed it. A non-nil TrialEndsAt alone is not enough —
// a stale "trial" subscription state with an expired timestamp on disk would
// otherwise grant indefinite access if lease refresh ever fails.
func isHostedSubscriptionValid(ctx context.Context) bool {
	svc := getLicenseServiceForContext(ctx)
	subState := strings.ToLower(strings.TrimSpace(svc.SubscriptionState()))
	eval := svc.Evaluator()
	switch subState {
	case subStateActive, subStateGrace:
		return true
	case subStateTrial:
		if eval == nil {
			return false
		}
		trialEnd := eval.TrialEndsAt()
		if trialEnd == nil {
			return false
		}
		return time.Now().Unix() < *trialEnd
	default:
		return false
	}
}

// isHostedWorkspaceOpen decides whether a hosted organization opens at all. A provider
// MSP client has no Pulse Cloud subscription to check: without a valid lease its own
// workspace falls back to Community behaviour, with no paid capabilities, so a lapsed
// licence or a failed renewal never takes monitoring away from the provider's clients.
// Everything else, including further organizations in that runtime, still needs a
// valid subscription or lease.
func isHostedWorkspaceOpen(ctx context.Context, orgID string) bool {
	return isProviderHostedWorkspaceFromLicensing(orgID) || isHostedSubscriptionValid(ctx)
}

// writeHostedSubscriptionRequiredError writes a 402 response for Cloud tenants
// whose subscription is not active (expired, canceled, or missing).
func writeHostedSubscriptionRequiredError(w http.ResponseWriter) {
	writePaymentRequired(w, map[string]interface{}{
		"error":   "subscription_required",
		"message": "Your Cloud subscription is not active. Please check your billing status.",
	})
}
