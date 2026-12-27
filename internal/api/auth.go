package api

import (
	"context"
	cryptorand "crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/api/apihttp"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	internalauth "github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	"github.com/rs/zerolog/log"
)

// Global session store instance
var (
	sessionStore         *SessionStore
	sessionStoreDataPath string
	sessionStoreMu       sync.Mutex
	adminBypassState     struct {
		once     sync.Once
		enabled  bool
		declined bool
	}
)

const privilegedBrowserSessionMaxAge = 5 * time.Minute

const (
	oidcMaxRefreshLead      = 5 * time.Minute
	oidcFallbackRefreshLead = time.Minute
	oidcRefreshLifetimePart = 5
)

type authRequirementFailure struct {
	Status  int
	Code    string
	Message string
}

type ssoOIDCProviderAuthSnapshot struct {
	ProviderID    string
	IssuerURL     string
	ClientID      string
	ClientSecret  string
	RedirectURL   string
	Scopes        []string
	UsernameClaim string
	EmailClaim    string
	CABundle      string
}

type ssoAuthSnapshot struct {
	HasEnabledProviders bool
	OIDCProviders       []ssoOIDCProviderAuthSnapshot
}

func emptySSOAuthSnapshot() ssoAuthSnapshot {
	snapshot := ssoAuthSnapshot{}
	snapshot.normalizeCollections()
	return snapshot
}

func (s *ssoAuthSnapshot) normalizeCollections() {
	if s.OIDCProviders == nil {
		s.OIDCProviders = []ssoOIDCProviderAuthSnapshot{}
	}
}

var authSSOState = struct {
	mu         sync.RWMutex
	byConfigID map[string]ssoAuthSnapshot
	// loadFailed names the configs whose saved SSO providers could not be
	// read, so it is unknown whether sign-in was required.
	loadFailed map[string]bool
}{
	byConfigID: make(map[string]ssoAuthSnapshot),
	loadFailed: make(map[string]bool),
}

func authConfigID(cfg *config.Config) string {
	if cfg == nil {
		return ""
	}
	if id := strings.TrimSpace(cfg.DataPath); id != "" {
		return id
	}
	return strings.TrimSpace(cfg.ConfigPath)
}

func buildSSOAuthSnapshot(ssoCfg *config.SSOConfig) ssoAuthSnapshot {
	if ssoCfg == nil {
		return emptySSOAuthSnapshot()
	}

	enabledProviders := ssoCfg.GetEnabledProviders()
	snapshot := ssoAuthSnapshot{HasEnabledProviders: len(enabledProviders) > 0}
	for _, provider := range enabledProviders {
		if provider.Type != config.SSOProviderTypeOIDC || provider.OIDC == nil {
			continue
		}
		scopes := append([]string{}, provider.OIDC.Scopes...)
		if len(scopes) == 0 {
			scopes = []string{"openid", "profile", "email"}
		}
		snapshot.OIDCProviders = append(snapshot.OIDCProviders, ssoOIDCProviderAuthSnapshot{
			ProviderID:    provider.ID,
			IssuerURL:     provider.OIDC.IssuerURL,
			ClientID:      provider.OIDC.ClientID,
			ClientSecret:  provider.OIDC.ClientSecret,
			RedirectURL:   provider.OIDC.RedirectURL,
			Scopes:        scopes,
			UsernameClaim: provider.OIDC.UsernameClaim,
			EmailClaim:    provider.OIDC.EmailClaim,
			CABundle:      provider.OIDC.CABundle,
		})
	}

	snapshot.normalizeCollections()
	return snapshot
}

func setSSOAuthSnapshot(cfg *config.Config, ssoCfg *config.SSOConfig) {
	configID := authConfigID(cfg)
	if configID == "" {
		return
	}

	authSSOState.mu.Lock()
	authSSOState.byConfigID[configID] = buildSSOAuthSnapshot(ssoCfg)
	authSSOState.mu.Unlock()
}

func setSSOAuthLoadFailed(cfg *config.Config, failed bool) {
	configID := authConfigID(cfg)
	if configID == "" {
		return
	}

	authSSOState.mu.Lock()
	defer authSSOState.mu.Unlock()
	if failed {
		authSSOState.loadFailed[configID] = true
	} else {
		delete(authSSOState.loadFailed, configID)
	}
}

func ssoLoadFailedForAuth(cfg *config.Config) bool {
	authSSOState.mu.RLock()
	defer authSSOState.mu.RUnlock()
	return authSSOState.loadFailed[authConfigID(cfg)]
}

func getSSOAuthSnapshot(cfg *config.Config) ssoAuthSnapshot {
	configID := authConfigID(cfg)
	if configID == "" {
		return emptySSOAuthSnapshot()
	}

	authSSOState.mu.RLock()
	snapshot := authSSOState.byConfigID[configID]
	authSSOState.mu.RUnlock()
	snapshot.normalizeCollections()
	return snapshot
}

func hasEnabledSSOProvidersForAuth(cfg *config.Config) bool {
	return getSSOAuthSnapshot(cfg).HasEnabledProviders
}

func resolveOIDCRefreshConfig(cfg *config.Config, session *SessionData) (*config.OIDCConfig, string) {
	if session == nil {
		return nil, ""
	}

	issuer := strings.TrimSpace(session.OIDCIssuer)
	if issuer == "" {
		return nil, ""
	}

	sessionClientID := strings.TrimSpace(session.OIDCClientID)
	snapshot := getSSOAuthSnapshot(cfg)
	if !snapshot.HasEnabledProviders {
		return nil, ""
	}

	for _, provider := range snapshot.OIDCProviders {
		if strings.TrimSpace(provider.IssuerURL) != issuer {
			continue
		}
		if sessionClientID != "" && strings.TrimSpace(provider.ClientID) != sessionClientID {
			continue
		}
		return &config.OIDCConfig{
			Enabled:       true,
			IssuerURL:     provider.IssuerURL,
			ClientID:      provider.ClientID,
			ClientSecret:  provider.ClientSecret,
			RedirectURL:   provider.RedirectURL,
			Scopes:        append([]string{}, provider.Scopes...),
			UsernameClaim: provider.UsernameClaim,
			EmailClaim:    provider.EmailClaim,
			CABundle:      provider.CABundle,
		}, provider.ProviderID
	}

	return nil, ""
}

type authContextKey string

const (
	adminBypassContextKey       authContextKey = "admin_bypass"
	tenantTokenSourceContextKey authContextKey = "tenant_token_source"
)

// tenantTokenSource is installed only by AuthContextMiddleware after validating
// a tenant credential. It identifies the live inventory, not an authentication
// grant: route auth must revalidate the presented token against that inventory.
type tenantTokenSource struct {
	manager           *monitoring.MultiTenantMonitor
	resolveManager    func() *monitoring.MultiTenantMonitor
	tryResolveManager func() (*monitoring.MultiTenantMonitor, bool)
	orgID             string
}

func tenantTokenConfigForRequest(r *http.Request) *config.Config {
	source, ok := r.Context().Value(tenantTokenSourceContextKey).(tenantTokenSource)
	if !ok || source.orgID == "" || source.orgID == "default" {
		return nil
	}
	manager := source.manager
	if source.resolveManager != nil {
		manager = source.resolveManager()
	}
	if manager == nil {
		return nil
	}
	orgID := strings.TrimSpace(GetOrgID(r.Context()))
	if orgID == "" {
		orgID = resolveTenantOrgID(r)
	}
	if orgID != source.orgID {
		return nil
	}
	// Do not start a cold tenant during a second auth check. Resolve the live
	// cached owner again, so import/replacement or revocation between middleware
	// and route enforcement cannot authenticate through a stale config pointer.
	monitor, exists := manager.PeekMonitor(orgID)
	if !exists || monitor == nil {
		return nil
	}
	return monitor.GetConfig()
}

// tryTenantTokenConfigForRequest resolves the live cached tenant config without
// blocking on the manager resolver, mtm.mu, or monitor.mu. Reports contended=true
// whenever any of those locks is held so the caller defers off the HTTP path.
func tryTenantTokenConfigForRequest(r *http.Request) (*config.Config, bool) {
	if r == nil {
		return nil, false
	}
	source, ok := r.Context().Value(tenantTokenSourceContextKey).(tenantTokenSource)
	if !ok || source.orgID == "" {
		return nil, false
	}
	manager := source.manager
	if source.tryResolveManager != nil {
		resolved, contended := source.tryResolveManager()
		if contended {
			return nil, true
		}
		manager = resolved
	} else if source.resolveManager != nil {
		// Cannot safely call a potentially blocking resolver while holding config.Mu.RLock.
		return nil, true
	}
	if manager == nil {
		return nil, false
	}
	orgID := strings.TrimSpace(GetOrgID(r.Context()))
	if orgID == "" {
		orgID = resolveTenantOrgID(r)
	}
	if orgID != source.orgID {
		return nil, false
	}
	monitor, exists, contended := manager.TryPeekMonitor(orgID)
	if contended {
		return nil, true
	}
	if !exists || monitor == nil {
		return nil, false
	}
	return monitor.TryGetConfig()
}

// InitSessionStore initializes the persistent session store
func InitSessionStore(dataPath string) {
	_ = ensureSessionStore(dataPath)
}

func ensureSessionStore(dataPath string) *SessionStore {
	newDataPath := strings.TrimSpace(dataPath)
	if newDataPath == "" {
		return nil
	}

	sessionStoreMu.Lock()
	defer sessionStoreMu.Unlock()

	if sessionStore != nil && sessionStoreDataPath == newDataPath {
		return sessionStore
	}

	oldStore := sessionStore
	sessionStore = NewSessionStore(newDataPath)
	sessionStoreDataPath = newDataPath
	if oldStore != nil {
		oldStore.Shutdown()
	}
	return sessionStore
}

func InitPersistentAuthStores(dataPath string) {
	InitSessionStore(dataPath)
	InitCSRFStore(dataPath)
}

// GetSessionStore returns the global session store instance
func GetSessionStore() *SessionStore {
	sessionStoreMu.Lock()
	store := sessionStore
	sessionStoreMu.Unlock()
	if store == nil {
		panic("session store not initialized; call InitSessionStore with the configured data path first")
	}
	return store
}

func resetSessionStoreForTests() {
	sessionStoreMu.Lock()
	oldStore := sessionStore
	sessionStore = nil
	sessionStoreDataPath = ""
	sessionStoreMu.Unlock()
	if oldStore != nil {
		oldStore.Shutdown()
	}
}

// detectProxy checks if the request is coming through a reverse proxy.
// Only trusts proxy-set headers when the direct peer is a known trusted proxy
// to prevent attackers from injecting these headers on direct connections.
func detectProxy(r *http.Request) bool {
	peerIP := extractRemoteIP(r.RemoteAddr)
	if !isTrustedProxyIP(peerIP) {
		return false
	}
	return r.Header.Get("X-Forwarded-For") != "" ||
		r.Header.Get("X-Real-IP") != "" ||
		r.Header.Get("X-Forwarded-Proto") != "" ||
		r.Header.Get("X-Forwarded-Host") != "" ||
		r.Header.Get("Forwarded") != "" || // RFC 7239
		r.Header.Get("CF-Ray") != "" || // Cloudflare
		r.Header.Get("CF-Connecting-IP") != "" || // Cloudflare
		r.Header.Get("X-Forwarded-Server") != "" || // Some proxies
		r.Header.Get("X-Forwarded-Port") != "" // Some proxies
}

// isConnectionSecure checks if the connection is over HTTPS.
// Forwarded-proto headers are only trusted when the direct peer is a known
// trusted proxy, preventing attackers from injecting X-Forwarded-Proto: https
// on plain HTTP connections to influence cookie security attributes.
func isConnectionSecure(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	peerIP := extractRemoteIP(r.RemoteAddr)
	if !isTrustedProxyIP(peerIP) {
		return false
	}
	return r.Header.Get("X-Forwarded-Proto") == "https" ||
		strings.Contains(r.Header.Get("Forwarded"), "proto=https")
}

// isWebSocketUpgrade reports whether the request is a WebSocket upgrade handshake.
// Query-string tokens are only accepted for WebSocket connections because those
// can't set custom headers during the upgrade. Accepting tokens in the URL for
// regular HTTP requests would expose them in logs, referrers, and browser history.
func isWebSocketUpgrade(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
}

// getCookieSettings returns the appropriate cookie settings based on proxy detection.
//
// SameSite defaults to Lax for ALL requests, regardless of proxy mode. The
// previous behaviour auto-escalated to SameSite=None whenever the request
// arrived via a trusted proxy on https — intended to "be more permissive"
// for proxied deployments, but in practice that disabled the browser-side
// CSRF defence for every deployment behind a reverse proxy (which is nearly
// all of them). SameSite=None tells the browser to send the cookie on
// arbitrary cross-site requests, which is only required for cross-origin
// iframe embedding scenarios Pulse does not document or support. Lax
// continues to send cookies on top-level navigations (the OIDC/SAML
// callback case), so the proxied-login flow is unaffected.
//
// Secure is still set automatically based on the actual connection state
// (TLS, or X-Forwarded-Proto: https from a trusted proxy).
func getCookieSettings(r *http.Request) (secure bool, sameSite http.SameSite) {
	policy := getBrowserCookiePolicy(r)
	return policy.secure, policy.sameSite
}

type browserCookiePolicy struct {
	secure   bool
	sameSite http.SameSite
}

func getBrowserCookiePolicy(r *http.Request) browserCookiePolicy {
	if r == nil {
		return browserCookiePolicy{}
	}

	isProxied := detectProxy(r)
	isSecure := isConnectionSecure(r)

	// Debug logging for Cloudflare tunnel issues
	if isProxied {
		log.Debug().
			Bool("proxied", isProxied).
			Bool("secure", isSecure).
			Str("cf_ray", r.Header.Get("CF-Ray")).
			Str("cf_connecting_ip", r.Header.Get("CF-Connecting-IP")).
			Str("x_forwarded_for", r.Header.Get("X-Forwarded-For")).
			Str("x_forwarded_proto", r.Header.Get("X-Forwarded-Proto")).
			Msg("Proxy/tunnel detected - cookies use Lax SameSite")
	}

	return browserCookiePolicy{
		secure:   isSecure,
		sameSite: http.SameSiteLaxMode,
	}
}

// setClientReadable writes a browser cookie that the frontend must read.
// Plain HTTP remains limited to the supported loopback/self-hosted boundary;
// public deployments receive Secure cookies.
func (p browserCookiePolicy) setClientReadable(w http.ResponseWriter, cookie *http.Cookie) {
	if w == nil || cookie == nil {
		return
	}
	cookie.HttpOnly = false
	cookie.Secure = p.secure
	cookie.SameSite = p.sameSite
	http.SetCookie(w, cookie)
}

// setHTTPOnly writes an authentication cookie that must never be available to
// browser scripts. Keeping this as a distinct sink makes the security contract
// independent of each caller's cookie literal.
func (p browserCookiePolicy) setHTTPOnly(w http.ResponseWriter, cookie *http.Cookie) {
	if w == nil || cookie == nil {
		return
	}
	cookie.HttpOnly = true
	cookie.Secure = p.secure
	cookie.SameSite = p.sameSite
	http.SetCookie(w, cookie)
}

// Cookie name constants. The session cookie uses the __Host- prefix when served
// over HTTPS, which instructs browsers to reject the cookie unless Secure is set,
// Path is "/", and no Domain attribute is present — preventing cookie injection via
// related subdomains. The CSRF and org cookies do not use the prefix: the CSRF
// cookie must be JS-readable for AJAX headers, and the org cookie must be
// JS-readable for WebSocket org context synchronization.
const (
	cookieNameSession       = "pulse_session"
	cookieNameSessionSecure = "__Host-pulse_session"
	CookieNameCSRF          = "pulse_csrf"
	CookieNameOrgID         = "pulse_org_id"
)

// sessionCookieName returns the appropriate session cookie name based on whether
// the connection is secure. When secure, the __Host- prefix is used.
func sessionCookieName(secure bool) string {
	if secure {
		return cookieNameSessionSecure
	}
	return cookieNameSession
}

// readSessionCookie reads the session cookie from the request. Secure requests
// must present the __Host- prefixed cookie; insecure requests continue to use
// the legacy unprefixed name.
func readSessionCookie(r *http.Request) (*http.Cookie, error) {
	if r == nil {
		return nil, http.ErrNoCookie
	}
	if isConnectionSecure(r) {
		return r.Cookie(cookieNameSessionSecure)
	}
	if c, err := r.Cookie(cookieNameSession); err == nil {
		return c, nil
	}
	return r.Cookie(cookieNameSessionSecure)
}

// generateSessionToken creates a cryptographically secure session token
func generateSessionToken() string {
	b := make([]byte, 32)
	if _, err := cryptorand.Read(b); err != nil {
		log.Error().Err(err).Msg("Failed to generate secure session token")
		// Fallback - should never happen
		return ""
	}
	return hex.EncodeToString(b)
}

// ValidateSession checks if a session token is valid
func ValidateSession(token string) bool {
	return GetSessionStore().ValidateSession(token)
}

// ValidateAndExtendSession validates a session and extends its expiration (sliding window)
func ValidateAndExtendSession(token string) bool {
	return GetSessionStore().ValidateAndExtendSession(token)
}

func constantTimeStringEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func validateFreshBrowserSession(r *http.Request, username, action string, maxAge time.Duration) *authRequirementFailure {
	if maxAge <= 0 {
		maxAge = privilegedBrowserSessionMaxAge
	}
	action = strings.TrimSpace(action)
	if action == "" {
		action = "continue"
	}

	cookie, err := readSessionCookie(r)
	if err != nil || strings.TrimSpace(cookie.Value) == "" {
		return &authRequirementFailure{
			Status:  http.StatusUnauthorized,
			Code:    "fresh_session_required",
			Message: fmt.Sprintf("Sign in again to %s", action),
		}
	}
	if !ValidateSession(cookie.Value) {
		return &authRequirementFailure{
			Status:  http.StatusUnauthorized,
			Code:    "fresh_session_required",
			Message: fmt.Sprintf("Sign in again to %s", action),
		}
	}

	session := GetSessionStore().GetSession(cookie.Value)
	if session == nil || strings.TrimSpace(session.Username) == "" || !constantTimeStringEqual(session.Username, username) {
		return &authRequirementFailure{
			Status:  http.StatusUnauthorized,
			Code:    "fresh_session_required",
			Message: fmt.Sprintf("Sign in again to %s", action),
		}
	}
	if session.CreatedAt.IsZero() || time.Since(session.CreatedAt) > maxAge {
		return &authRequirementFailure{
			Status:  http.StatusUnauthorized,
			Code:    "fresh_session_required",
			Message: fmt.Sprintf("Sign in again to %s", action),
		}
	}

	return nil
}

func requestMatchesRecoverySession(r *http.Request, session *SessionData) bool {
	return session != nil && session.RecoveryBypass && requestMatchesRecoveryBinding(r, session.IP)
}

func requestMatchesRecoveryBinding(r *http.Request, boundIP string) bool {
	if !isDirectLoopbackRequest(r) {
		return false
	}
	expectedIP := normalizeRecoveryBindingIP(boundIP)
	actualIP := normalizeRecoveryBindingIP(GetClientIP(r))
	return expectedIP != "" && actualIP != "" && constantTimeStringEqual(expectedIP, actualIP)
}

func explicitAPITokenFromRequest(r *http.Request) (string, bool) {
	if r == nil {
		return "", false
	}

	if values := r.Header.Values("X-API-Token"); len(values) > 0 {
		return strings.TrimSpace(values[0]), true
	}

	if authHeader := r.Header.Get("Authorization"); authHeader != "" && strings.HasPrefix(strings.ToLower(authHeader), "bearer ") {
		return strings.TrimSpace(authHeader[7:]), true
	}

	if isWebSocketUpgrade(r) {
		if values, ok := r.URL.Query()["token"]; ok && len(values) > 0 {
			return strings.TrimSpace(values[0]), true
		}
	}

	return "", false
}

// validateAPITokenLocked requires config.Mu.RLock and returns with it still
// held. Both inventories need exclusive ownership to normalize token metadata
// and update LastUsedAt. Return a detached snapshot before dropping the writer.
func validateAPITokenLocked(cfg *config.Config, token string) (*config.APITokenRecord, bool) {
	if cfg == nil || token == "" || config.HasPendingRootTokensImportForConfig(cfg) || !cfg.IsValidAPIToken(token) {
		return nil, false
	}

	config.Mu.RUnlock()
	config.Mu.Lock()
	var (
		record *config.APITokenRecord
		ok     bool
	)
	if !config.HasPendingRootTokensImportForConfig(cfg) {
		record, ok = cfg.ValidateAPIToken(token)
		if ok {
			clone := record.Clone()
			record = &clone
		}
	}
	config.Mu.Unlock()
	config.Mu.RLock()

	if !ok {
		return nil, false
	}
	return record, true
}

func validateAPITokenAgainstConfigsLocked(globalCfg, targetCfg *config.Config, token string) (*config.APITokenRecord, bool) {
	if token == "" {
		return nil, false
	}

	if targetCfg != nil && targetCfg != globalCfg {
		if record, ok := validateAPITokenLocked(targetCfg, token); ok {
			return record, true
		}
	}

	// High #8: If a committed root backup import replaced api_tokens.json on
	// disk and live publication failed/is still pending, fail closed for root
	// token authentication so archived revocations cannot authorize requests.
	if config.HasPendingRootTokensImportForConfig(globalCfg) {
		return nil, false
	}

	return validateAPITokenLocked(globalCfg, token)
}

// tenantMonitorOutsideConfigLock requires config.Mu.RLock and returns with it
// held again. Resolving a cold tenant constructs its monitor, which waits for
// that tenant's connections and for the manager's settings lock. Holding
// config.Mu across that wait stalls every request behind the first queued
// token writer, and deadlocks against a settings save, which takes config.Mu
// while holding the settings lock. Callers must recheck the owner after
// validating against the returned monitor's config.
func tenantMonitorOutsideConfigLock(mtm *monitoring.MultiTenantMonitor, orgID string) (*monitoring.Monitor, error) {
	config.Mu.RUnlock()
	defer config.Mu.RLock()
	return mtm.GetMonitor(orgID)
}

// CheckProxyAuth validates proxy authentication headers
func CheckProxyAuth(cfg *config.Config, r *http.Request) (bool, string, bool) {
	// Check if proxy auth is configured
	if cfg.ProxyAuthSecret == "" {
		return false, "", false
	}

	// Validate proxy secret header
	proxySecret := r.Header.Get("X-Proxy-Secret")
	if subtle.ConstantTimeCompare([]byte(proxySecret), []byte(cfg.ProxyAuthSecret)) != 1 {
		log.Debug().
			Int("provided_secret_length", len(proxySecret)).
			Msg("Invalid proxy secret")
		return false, "", false
	}

	// Get username from header if configured
	username := ""
	if cfg.ProxyAuthUserHeader != "" {
		username = r.Header.Get(cfg.ProxyAuthUserHeader)
		if username == "" {
			log.Debug().Str("header", cfg.ProxyAuthUserHeader).Msg("Proxy auth user header not found")
			return false, "", false
		}
	}

	// Check admin role if configured. Configuring a role header is the operator's
	// signal that admin access is role-gated, so from that point admin must be
	// proven by an explicit role value. An unset admin role resolves to the
	// documented default rather than switching gating off — leaving it empty
	// would silently promote every proxy-authenticated user to administrator.
	isAdmin := true // Default to admin if no role checking configured
	if cfg.ProxyAuthRoleHeader != "" {
		adminRole := strings.TrimSpace(cfg.ProxyAuthAdminRole)
		if adminRole == "" {
			adminRole = config.DefaultProxyAuthAdminRole
		}
		roles := r.Header.Get(cfg.ProxyAuthRoleHeader)
		isAdmin = false
		if strings.TrimSpace(roles) == "" {
			log.Debug().
				Str("header", cfg.ProxyAuthRoleHeader).
				Msg("Proxy auth role header missing or empty")
		} else {
			// Split roles by separator
			separator := cfg.ProxyAuthRoleSeparator
			if separator == "" {
				separator = "|"
			}
			roleList := strings.Split(roles, separator)
			for _, role := range roleList {
				if strings.TrimSpace(role) == adminRole {
					isAdmin = true
					break
				}
			}
		}
		log.Debug().
			Str("roles", roles).
			Str("admin_role", adminRole).
			Bool("is_admin", isAdmin).
			Msg("Proxy auth roles checked")
	}

	log.Debug().
		Str("user", username).
		Bool("is_admin", isAdmin).
		Msg("Proxy authentication successful")

	return true, username, isAdmin
}

// responseCapture tracks whether authentication selected an explicit HTTP
// status. Body writes flow through the embedded ResponseWriter unchanged; auth
// paths only emit fixed response bodies after selecting a status.
type responseCapture struct {
	http.ResponseWriter
	wrote bool
}

func (rc *responseCapture) WriteHeader(statusCode int) {
	if !rc.wrote {
		rc.wrote = true
		rc.ResponseWriter.WriteHeader(statusCode)
	}
}

func wantsJSONAuthResponse(r *http.Request) bool {
	if r == nil {
		return false
	}
	if r.URL != nil && strings.HasPrefix(r.URL.Path, "/api/") {
		return true
	}
	return strings.Contains(r.Header.Get("Accept"), "application/json")
}

func writeAuthenticationRequired(w http.ResponseWriter, r *http.Request) {
	if w == nil {
		return
	}
	if wantsJSONAuthResponse(r) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"Authentication required"}`))
		return
	}
	http.Error(w, "Unauthorized", http.StatusUnauthorized)
}

// CheckAuth checks both basic auth and API token.
func CheckAuth(cfg *config.Config, w http.ResponseWriter, r *http.Request) bool {
	return checkAuth(cfg, w, r, true)
}

// snapshotLocalAuthCredentialsLocked returns the local credentials while the
// caller holds config.Mu for reading or writing. It deliberately does not take
// the lock itself: checkAuth keeps a read lock across its authentication
// decision, and recursively taking an RWMutex read lock can deadlock once an
// API-token validation is waiting to upgrade to the write lock.
func snapshotLocalAuthCredentialsLocked(cfg *config.Config) (string, string) {
	return cfg.AuthUser, cfg.AuthPass
}

func checkAuth(cfg *config.Config, w http.ResponseWriter, r *http.Request, writeDefaultFailure bool) (allowed bool) {
	// Saved-SSO management must distinguish real credential admission from the
	// legacy loopback fallback, including across concurrent recovery. Annotate
	// only those routes; this does not change authentication on other routes.
	anonymous := false
	if admission, _ := r.Context().Value(ssoManagementAdmissionKey{}).(*ssoManagementAdmission); admission != nil {
		admission.authenticated = false
		defer func() { admission.authenticated = allowed && !anonymous }()
	}
	// Only the credential selected by this authentication attempt may own a
	// long-lived read. A later proxy/token/basic admission must not inherit an
	// earlier session marker if middleware checks this request again.
	*r = *r.WithContext(context.WithValue(r.Context(), sessionReadAdmissionKey{}, (*sessionReadAdmission)(nil)))
	// Admission sees only the headers. Bind the body, which may arrive much
	// later, to that same credential. Registered before config.Mu is taken, so
	// it runs after the read lock below has been released.
	defer func() {
		if allowed {
			retainRequestBodyAuthority(cfg, r)
		}
	}()

	// Dev mode bypass for all auth (disabled by default)
	if adminBypassAppliesToRequest(r) {
		if w != nil {
			// Set headers for standard admin user
			w.Header().Set("X-Authenticated-User", "admin")
			w.Header().Set("X-Auth-Method", "bypass")
		}
		return true
	}

	if cfg == nil {
		path := ""
		if r != nil && r.URL != nil {
			path = r.URL.Path
		}
		log.Error().
			Str("path", path).
			Msg("CheckAuth called without configuration")
		if w != nil {
			http.Error(w, "Authentication unavailable", http.StatusServiceUnavailable)
		}
		return false
	}

	config.Mu.RLock()
	defer config.Mu.RUnlock()

	// Check proxy auth first if configured
	if cfg.ProxyAuthSecret != "" {
		if valid, username, _ := CheckProxyAuth(cfg, r); valid {
			// Set username in response header for frontend
			if username != "" {
				w.Header().Set("X-Authenticated-User", username)
			}
			w.Header().Set("X-Auth-Method", "proxy")
			return true
		}
	}

	log.Debug().
		Str("configured_user", cfg.AuthUser).
		Bool("has_pass", cfg.AuthPass != "").
		Bool("has_token", cfg.HasAPITokens()).
		Str("url", loggablePath(r.URL.Path)).
		Msg("Checking authentication")

	authenticateToken := func(token string) bool {
		targetCfg := tenantTokenConfigForRequest(r)
		if record, ok := validateAPITokenAgainstConfigsLocked(cfg, targetCfg, token); ok {
			// Validation temporarily releases the read lock. A reload may have
			// replaced the selected owner during that transition; do not attach
			// authority from the old inventory. Resolve only cached owners, and
			// keep monitor locks outside the config writer's critical section.
			if targetCfg != nil && tenantTokenConfigForRequest(r) != targetCfg {
				return false
			}
			attachAPITokenRecord(r, record)
			if authenticatedUser := apiTokenAuthenticatedUser(record); authenticatedUser != "" {
				w.Header().Set("X-Authenticated-User", authenticatedUser)
			}
			w.Header().Set("X-Auth-Method", "api_token")
			return true
		}
		return false
	}

	// Explicit token credentials always take precedence over session/basic auth.
	if providedToken, provided := explicitAPITokenFromRequest(r); provided {
		if authenticateToken(providedToken) {
			return true
		}
		if w != nil {
			http.Error(w, "Invalid API token", http.StatusUnauthorized)
		}
		return false
	}

	// Check session cookie (for WebSocket and UI). Hosted cloud-handoff and
	// other browser-session flows must stay authoritative even when the runtime
	// also has API tokens configured.
	if cookie, err := readSessionCookie(r); err == nil && cookie.Value != "" {
		store := GetSessionStore()
		session := store.GetSession(cookie.Value)
		if session != nil && session.RecoveryBypass {
			if requestMatchesRecoverySession(r, session) && ValidateAndExtendSession(cookie.Value) {
				attachSessionReadAdmission(r, cookie.Value, session)
				if session.Username != "" {
					w.Header().Set("X-Authenticated-User", session.Username)
				}
				w.Header().Set("X-Auth-Method", "recovery_session")
				w.Header().Set("X-Auth-Recovery", "true")
				return true
			}
			log.Warn().
				Str("path", loggablePath(r.URL.Path)).
				Str("client_ip", GetClientIP(r)).
				Str("session_ip", session.IP).
				Msg("Rejected recovery session outside direct loopback binding")
		} else if ValidateAndExtendSession(cookie.Value) {
			attachSessionReadAdmission(r, cookie.Value, session)
			username := GetSessionUsername(cookie.Value)
			if session != nil && hasEnabledSSOProvidersForAuth(cfg) {
				if shouldRefreshOIDCSessionToken(time.Now(), session) {
					go store.refreshOIDCSessionTokens(cfg, cookie.Value, session)
				}
			}
			if username != "" {
				w.Header().Set("X-Authenticated-User", username)
			}
			if session != nil && strings.TrimSpace(session.OIDCIssuer) != "" {
				w.Header().Set("X-Auth-Method", "oidc")
			} else {
				w.Header().Set("X-Auth-Method", "session")
			}
			return true
		}
		// Debug logging for failed session validation
		log.Debug().
			Str("session_token", safePrefixForLog(cookie.Value, 8)+"...").
			Str("path", loggablePath(r.URL.Path)).
			Msg("Session validation failed - token not found or expired")
	} else if err != nil {
		// Debug logging when no session cookie found
		log.Debug().
			Err(err).
			Str("path", loggablePath(r.URL.Path)).
			Bool("has_cf_headers", r.Header.Get("CF-Ray") != "").
			Msg("No session cookie found")
	}

	// API-only mode: when only API tokens are configured (no password auth),
	// explicit token credentials still win above and a valid session still wins
	// above for hosted/cloud-handoff browser flows. If neither is present, fail
	// closed and require a token.
	if cfg.AuthUser == "" && cfg.AuthPass == "" && cfg.HasAPITokens() {
		if w != nil {
			w.Header().Set("WWW-Authenticate", `Bearer realm="API token required; supply via Authorization header or X-API-Token header"`)
			http.Error(w, "API token required via Authorization header or X-API-Token header", http.StatusUnauthorized)
		}
		return false
	}

	// If no auth is configured at all, allow access unless SSO is enabled.
	// A valid session still wins above, so hosted/cloud-handoff browser sessions
	// do not get flattened into anonymous access.
	if cfg.AuthUser == "" && cfg.AuthPass == "" && !cfg.HasAPITokens() && cfg.ProxyAuthSecret == "" {
		if hasEnabledSSOProvidersForAuth(cfg) {
			log.Debug().Msg("SSO enabled without local credentials, authentication required")
		} else if ssoLoadFailedForAuth(cfg) {
			// The unreadable file may hold the only sign-in method. The load
			// error already says how to restore it.
			log.Debug().Msg("Saved SSO configuration could not be read, authentication required")
		} else if hostedModeEnabledFromEnv() {
			// A hosted runtime always enforces authentication, as
			// configTransferAuthenticationConfigured already says. Its users
			// arrive through the control plane handoff, so it holds no local
			// credentials and never leaves this state through first-run setup.
			// Nobody sits at its console either: its loopback peers are the
			// requests this server sends for its tenants (webhooks, Apprise).
			log.Debug().Msg("Hosted runtime without local credentials, authentication required")
		} else {
			if isDirectLoopbackRequest(r) {
				anonymous = true
				log.Debug().Msg("No auth configured, allowing loopback access as 'anonymous'")
				if w != nil {
					w.Header().Set("X-Authenticated-User", "anonymous")
					w.Header().Set("X-Auth-Method", "none")
				}
				return true
			}
			log.Warn().
				Str("path", loggablePath(r.URL.Path)).
				Str("ip", GetClientIP(r)).
				Msg("Rejected non-loopback access before auth was configured")
		}
	}

	// Check basic auth
	if cfg.AuthUser != "" && cfg.AuthPass != "" {
		auth := r.Header.Get("Authorization")
		authScheme := "none"
		if auth != "" {
			if idx := strings.IndexByte(auth, ' '); idx != -1 {
				authScheme = strings.ToLower(auth[:idx])
			} else {
				authScheme = strings.ToLower(auth)
			}
		}
		log.Debug().Str("auth_scheme", authScheme).Str("url", loggablePath(r.URL.Path)).Msg("Checking Authorization header")
		if auth != "" {
			const prefix = "Basic "
			if strings.HasPrefix(auth, prefix) {
				decoded, err := base64.StdEncoding.DecodeString(auth[len(prefix):])
				if err == nil {
					parts := strings.SplitN(string(decoded), ":", 2)
					if len(parts) == 2 {
						clientIP := GetClientIP(r)

						// Only apply rate limiting for actual login attempts, not regular auth checks
						// Login attempts come to /api/login endpoint
						if r.URL.Path == "/api/login" {
							// Check rate limiting for auth attempts
							if !authLimiter.Allow(clientIP) {
								log.Warn().Str("ip", clientIP).Msg("Rate limit exceeded for auth")
								LogAuditEventForTenant(GetOrgID(r.Context()), "login", parts[0], clientIP, r.URL.Path, false, "Rate limited")
								if w != nil {
									http.Error(w, "Too many authentication attempts", http.StatusTooManyRequests)
								}
								return false
							}
						}

						// Check if account is locked out
						_, userLockedUntil, userLocked := GetLockoutInfo(parts[0])
						_, ipLockedUntil, ipLocked := GetLockoutInfo(clientIP)

						if userLocked || ipLocked {
							lockedUntil := userLockedUntil
							if ipLocked && ipLockedUntil.After(lockedUntil) {
								lockedUntil = ipLockedUntil
							}
							writeBasicAuthLockedOut(w, r, parts[0], clientIP, lockedUntil)
							return false
						}
						cfgAuthUser, cfgAuthPass := snapshotLocalAuthCredentialsLocked(cfg)
						userMatch := constantTimeStringEqual(parts[0], cfgAuthUser)
						passMatch := internalauth.CheckPasswordHash(parts[1], cfgAuthPass)

						log.Debug().
							Str("provided_user", parts[0]).
							Str("expected_user", cfgAuthUser).
							Bool("user_match", userMatch).
							Bool("pass_match", passMatch).
							Msg("Auth check")

						// The lockout check above ran before the password was
						// hashed, so attempts sent together all passed it. Count
						// this one in the same step that asks whether the limit
						// was reached meanwhile: if it was, the attempt is refused
						// whatever its result. A success clears the failed attempts.
						if lockedUntil, locked := RecordLoginAttempt(userMatch && passMatch, parts[0], clientIP); locked {
							writeBasicAuthLockedOut(w, r, parts[0], clientIP, lockedUntil)
							return false
						}

						if userMatch && passMatch {
							// TenantMiddleware admitted this request's organization
							// before these credentials were verified, so it could not
							// apply the organization access policy to this principal.
							// Apply it now, before the principal is attached or a
							// session is issued, so Basic auth obeys the same
							// membership rule as every other credential.
							if access := authorizeVerifiedUserForRequestOrganization(r, parts[0]); !access.Allowed {
								log.Warn().
									Str("org_id", GetOrgID(r.Context())).
									Str("user_id", parts[0]).
									Str("reason", access.Reason).
									Msg("Unauthorized access attempt to organization")
								if w != nil {
									writeJSONError(w, http.StatusForbidden, "access_denied", access.Reason)
								}
								return false
							}

							// Authentication response headers are presentation metadata, not
							// an identity channel. Persist the independently verified Basic
							// auth subject on the request itself so downstream RBAC and action
							// governance checks authorize the same principal that checkAuth
							// accepted. Mutating the request in place is required because
							// RequireAuth passes the original request pointer to its handler.
							*r = *attachUserContext(r, parts[0])
							attachBasicReadAdmission(r, cfgAuthUser, cfgAuthPass)

							if w != nil {
								// A session cookie that reaches this branch was rejected above:
								// expired, unknown, or a recovery session outside its binding.
								// Retire it, so a session issued below replaces it and nothing
								// reading the cookie can attribute this request to its old owner.
								InvalidateOldSessionFromRequest(r)

								// Basic credentials authenticate an API client for this request
								// alone, as an API token does. Only Pulse's own web client gets a
								// session, so polling with Basic credentials cannot evict the
								// user's browser at maxSessionsPerUser.
								if requestIsPulseWebClient(r) {
									if !issueBasicBrowserSession(w, r, parts[0]) {
										return false
									}
								} else if basicAuthAudits.due(GetOrgID(r.Context()), parts[0], clientIP, time.Now()) {
									LogAuditEventForTenant(GetOrgID(r.Context()), "login", parts[0], clientIP, r.URL.Path, true, "Basic auth login")
								}
							}
							w.Header().Set("X-Authenticated-User", parts[0])
							w.Header().Set("X-Auth-Method", "basic")
							return true
						} else {
							// Failed login, counted by RecordLoginAttempt above
							LogAuditEventForTenant(GetOrgID(r.Context()), "login", parts[0], clientIP, r.URL.Path, false, "Invalid credentials")

							// Get updated attempt counts
							newUserAttempts, _, _ := GetLockoutInfo(parts[0])
							newIPAttempts, _, _ := GetLockoutInfo(clientIP)

							// Use the higher count for warning
							attempts := newUserAttempts
							if newIPAttempts > attempts {
								attempts = newIPAttempts
							}

							if r.URL.Path == "/api/login" && w != nil {
								// For login endpoint, provide detailed error response
								w.Header().Set("Content-Type", "application/json")
								w.WriteHeader(http.StatusUnauthorized)
								remaining := maxFailedAttempts - attempts
								if remaining > 0 {
									w.Write([]byte(fmt.Sprintf(`{"error":"Invalid credentials","attempts":%d,"remaining":%d,"maxAttempts":%d}`,
										attempts, remaining, maxFailedAttempts)))
								} else {
									w.Write([]byte(`{"error":"Invalid credentials","locked":true,"message":"Account locked for 15 minutes"}`))
								}
								return false
							}
						}
					}
				}
			}
		}
	}

	if writeDefaultFailure {
		writeAuthenticationRequired(w, r)
	}
	return false
}

// writeBasicAuthLockedOut refuses a Basic sign-in for a username or address
// that has used up its failed attempts.
func writeBasicAuthLockedOut(w http.ResponseWriter, r *http.Request, username, clientIP string, lockedUntil time.Time) {
	remainingMinutes := int(time.Until(lockedUntil).Minutes())
	if remainingMinutes < 1 {
		remainingMinutes = 1
	}

	if lockoutRefusals.due(clientIP, lockedUntil, time.Now()) {
		log.Warn().Str("user", username).Str("ip", clientIP).Msg("Account locked out")
		LogAuditEventForTenant(GetOrgID(r.Context()), "login", username, clientIP, r.URL.Path, false, "Account locked")
	}
	if w != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(fmt.Sprintf(`{"error":"Account temporarily locked","message":"Too many failed attempts. Please try again in %d minutes.","lockedUntil":"%s"}`,
			remainingMinutes, lockedUntil.Format(time.RFC3339))))
	}
}

// RequireAuth middleware checks for authentication
func RequireAuth(cfg *config.Config, handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Dev mode bypass for all auth (disabled by default)
		if adminBypassAppliesToRequest(r) {
			log.Debug().
				Str("path", loggablePath(r.URL.Path)).
				Msg("Auth bypass enabled for dev mode")
			handler(w, r)
			return
		}

		authWriter := &responseCapture{ResponseWriter: w}
		if checkAuth(cfg, authWriter, r, false) {
			handler(w, r)
			return
		}

		// An unauthenticated caller on a protected route is the expected outcome
		// before login, not a fault. See logAuthDenial for the escalation rule.
		logAuthDenial(r, "", "Unauthorized access attempt", nil)

		if !authWriter.wrote {
			// Never send WWW-Authenticate header - we want to use our custom login page.
			// The frontend will detect 401 responses and show the login component.
			writeAuthenticationRequired(w, r)
		}
	}
}

// RequireAdmin middleware checks for authentication and instance admin
// privileges. Proxy-auth users must have the configured admin role. Session and
// OIDC users must be instance administrators (ensureAdminSession); an
// organization's owner or admin is refused, and so is an API token bound to a
// tenant organization, whatever scopes it holds.
func RequireAdmin(cfg *config.Config, handler http.HandlerFunc) http.HandlerFunc {
	return requireAdminSession(cfg, ensureAdminSession, handler)
}

// RequireOrgAdmin is RequireAdmin for routes whose handlers act only on the
// request organization's own config and monitor state. Session users who can
// manage that organization are admitted as well (ensureOrgAdminSession), and
// tokens bound to it are judged by the route's scope alone. Use it
// only after checking that the handler cannot reach instance-wide state or
// another organization's data. Callers without instance authority carry the
// tenant outbound policy (withTenantOutboundPolicy).
func RequireOrgAdmin(cfg *config.Config, handler http.HandlerFunc) http.HandlerFunc {
	return requireAdminSession(cfg, ensureOrgAdminSession, withTenantOutboundPolicy(cfg, handler))
}

// RequireOrgManager is RequireOrgAdmin for routes whose responses hold reusable
// secrets: the organization's managers are admitted in a session, and tokens
// bound to the organization stay refused whatever their scopes.
func RequireOrgManager(cfg *config.Config, handler http.HandlerFunc) http.HandlerFunc {
	return requireAdminSession(cfg, ensureOrgManagerSession, withTenantOutboundPolicy(cfg, handler))
}

func requireAdminSession(cfg *config.Config, sessionCheck func(*config.Config, http.ResponseWriter, *http.Request) bool, handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Dev mode bypass for admin endpoints (disabled by default)
		if adminBypassAppliesToRequest(r) {
			log.Debug().
				Str("path", loggablePath(r.URL.Path)).
				Msg("Admin bypass enabled for dev mode")
			handler(w, r)
			return
		}

		// First check if user is authenticated
		authWriter := &responseCapture{ResponseWriter: w}
		if !checkAuth(cfg, authWriter, r, false) {
			logAuthDenial(r, "", "Unauthorized access attempt", nil)

			if !authWriter.wrote {
				writeAuthenticationRequired(w, r)
			}
			return
		}

		// Check if using proxy auth and if so, verify admin status
		if cfg.ProxyAuthSecret != "" {
			if valid, username, isAdmin := CheckProxyAuth(cfg, r); valid {
				if !isAdmin {
					// Authenticated, just not an admin. Every settings surface a
					// non-admin UI still mounts lands here, so this must not warn
					// per request; the rate escalation carries the security signal.
					logAuthDenial(r, username, "Non-admin user attempted to access admin endpoint", nil)

					// Return forbidden error
					if strings.HasPrefix(r.URL.Path, "/api/") || strings.Contains(r.Header.Get("Accept"), "application/json") {
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(http.StatusForbidden)
						w.Write([]byte(`{"error":"Admin privileges required"}`))
					} else {
						http.Error(w, "Admin privileges required", http.StatusForbidden)
					}
					return
				}
			}
		}

		// Enforce the route's admin identity rule for session-based auth.
		if !sessionCheck(cfg, w, r) {
			return
		}

		// User is authenticated and has admin privileges.
		handler(w, r)
	}
}

// RequirePermission middleware checks for authentication and specific RBAC permissions
func RequirePermission(cfg *config.Config, authorizer auth.Authorizer, action, resource string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// First check if user is authenticated (using RequireAdmin logic as base)
		authWriter := &responseCapture{ResponseWriter: w}
		if !checkAuth(cfg, authWriter, r, false) {
			if !authWriter.wrote {
				if wantsJSONAuthResponse(r) {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusUnauthorized)
					w.Write([]byte(`{"error":"authentication_required","message":"Authentication required"}`))
				} else {
					http.Error(w, "Unauthorized", http.StatusUnauthorized)
				}
			}
			return
		}

		// Check if using proxy auth and if so, verify admin status.
		// When a real RBAC authorizer is active (non-DefaultAuthorizer), non-admin
		// proxy users are allowed through to the RBAC check below, which may grant
		// access based on their role assignments. Without RBAC, non-admin proxy
		// users are hard-rejected since there's no other authorization mechanism.
		if cfg.ProxyAuthSecret != "" {
			if valid, username, isAdmin := CheckProxyAuth(cfg, r); valid {
				if !isAdmin {
					// Check if a real RBAC authorizer is active
					_, isDefaultAuth := authorizer.(*internalauth.DefaultAuthorizer)
					if isDefaultAuth {
						// No RBAC: non-admin proxy users are rejected
						logAuthDenial(r, username,
							"Non-admin proxy user attempted to access permissioned endpoint (no RBAC active)",
							map[string]string{"action": action, "resource": resource})

						if strings.HasPrefix(r.URL.Path, "/api/") || strings.Contains(r.Header.Get("Accept"), "application/json") {
							w.Header().Set("Content-Type", "application/json")
							w.WriteHeader(http.StatusForbidden)
							w.Write([]byte(`{"error":"Admin privileges required"}`))
						} else {
							http.Error(w, "Admin privileges required", http.StatusForbidden)
						}
						return
					}
					// RBAC active: defer to authorizer check below
					log.Debug().
						Str("username", username).
						Str("action", action).
						Str("resource", resource).
						Msg("Non-admin proxy user deferred to RBAC authorizer")
				}
			}
		}

		// Take the authenticated identity from the REQUEST context, not the
		// response header. checkAuth above (and every other auth path
		// upstream) attaches the username via attachUserContext, which
		// stores it on the request context. Reading from w.Header() — a
		// mutable response header that any handler between checkAuth and
		// RequirePermission can overwrite — would let a downstream
		// middleware substitute an arbitrary username and have the RBAC
		// authorizer make its decision against that value. Response
		// headers are not an identity channel.
		ctx := r.Context()
		username := internalauth.GetUser(ctx)
		if username == "" {
			// Defensive fallback: if some upstream auth path set the
			// header but skipped attachUserContext, surface that here so
			// the authorizer still gets the right identity, but log it so
			// the gap can be plugged at the source.
			if headerUser := w.Header().Get("X-Authenticated-User"); headerUser != "" {
				log.Warn().
					Str("user", headerUser).
					Str("path", loggablePath(r.URL.Path)).
					Msg("Authenticated user found only in response header; upstream auth path should attachUserContext")
				username = headerUser
				ctx = internalauth.WithUser(ctx, username)
			}
		}

		// Roles cannot name the recovery session's user, and it has to work
		// when roles or sign-in are what is broken.
		if requestAdmittedByRecoverySession(r) {
			next(w, r.WithContext(ctx))
			return
		}

		// Check permission via authorizer
		allowed, err := authorizer.Authorize(ctx, action, resource)
		if err != nil {
			log.Error().Err(err).Str("user", username).Str("action", action).Str("resource", resource).Msg("RBAC authorization failed due to system error")
			if strings.HasPrefix(r.URL.Path, "/api/") || strings.Contains(r.Header.Get("Accept"), "application/json") {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusInternalServerError)
				w.Write([]byte(`{"error":"internal_error","message":"Failed to verify permissions"}`))
			} else {
				http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			}
			return
		}

		if !allowed {
			logAuthDenial(r, username, "Forbidden access attempt (RBAC)",
				map[string]string{"action": action, "resource": resource})

			if strings.HasPrefix(r.URL.Path, "/api/") || strings.Contains(r.Header.Get("Accept"), "application/json") {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				json.NewEncoder(w).Encode(map[string]interface{}{
					"error":    "forbidden",
					"message":  "You do not have permission to perform this action",
					"action":   action,
					"resource": resource,
				})
			} else {
				http.Error(w, "Forbidden", http.StatusForbidden)
			}
			return
		}

		next(w, r.WithContext(ctx))
	}
}

// RequireScope ensures that token-authenticated requests include the specified scope.
// Session-based (browser) requests bypass the scope check.
func RequireScope(scope string, handler http.HandlerFunc) http.HandlerFunc {
	return RequireAnyScope([]string{scope}, handler)
}

// RequireAnyScope ensures that token-authenticated requests include at least
// one of the specified scopes. Session-based (browser) requests bypass the
// scope check.
func RequireAnyScope(scopes []string, handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !ensureAnyScope(w, r, scopes...) {
			return
		}
		handler(w, r)
	}
}

func respondMissingScope(w http.ResponseWriter, scope string) {
	apihttp.RespondMissingScope(w, scope)
}

// ensureScope enforces that the request either originates from a session or a token
// possessing the specified scope. Returns true when access should continue.
func ensureScope(w http.ResponseWriter, r *http.Request, scope string) bool {
	return apihttp.EnsureScope(w, r, scope)
}

// ensureAnyScope enforces that the request either originates from a session or
// a token possessing at least one of the specified scopes.
func ensureAnyScope(w http.ResponseWriter, r *http.Request, scopes ...string) bool {
	return apihttp.EnsureAnyScope(w, r, scopes...)
}

func attachAPITokenRecord(r *http.Request, record *config.APITokenRecord) {
	if record == nil {
		return
	}
	clone := record.Clone()
	ctx := internalauth.WithAPIToken(r.Context(), &clone)
	*r = *r.WithContext(ctx)
}

// attachUserContext stores the authenticated username in the request context.
func attachUserContext(r *http.Request, username string) *http.Request {
	if username == "" {
		return r
	}
	ctx := internalauth.WithUser(r.Context(), username)
	return r.WithContext(ctx)
}

func attachAdminBypassContext(r *http.Request) *http.Request {
	ctx := context.WithValue(r.Context(), adminBypassContextKey, true)
	return r.WithContext(ctx)
}

func isAdminBypassRequest(ctx context.Context) bool {
	bypass, ok := ctx.Value(adminBypassContextKey).(bool)
	return ok && bypass
}

// AuthContextMiddleware creates a middleware that extracts auth info and stores it in context.
// This should run early in the middleware chain so subsequent middleware can access auth context.
// Note: This middleware does NOT enforce authentication - it only populates context.
// Use RequireAuth for enforcement.
// AuthContextMiddleware creates a middleware that extracts auth info and stores it in context.
// This should run early in the middleware chain so subsequent middleware can access auth context.
// Note: This middleware does NOT enforce authentication - it only populates context.
// Use RequireAuth for enforcement.
func AuthContextMiddleware(cfg *config.Config, mtm *monitoring.MultiTenantMonitor, next http.Handler) http.Handler {
	return authContextMiddlewareWithMonitorResolvers(
		cfg,
		func() *monitoring.MultiTenantMonitor { return mtm },
		func() (*monitoring.MultiTenantMonitor, bool) { return mtm, false },
		next,
	)
}

func authContextMiddlewareWithMonitorResolver(cfg *config.Config, resolve func() *monitoring.MultiTenantMonitor, next http.Handler) http.Handler {
	return authContextMiddlewareWithMonitorResolvers(cfg, resolve, nil, next)
}

func authContextMiddlewareWithMonitorResolvers(cfg *config.Config, resolve func() *monitoring.MultiTenantMonitor, tryResolve func() (*monitoring.MultiTenantMonitor, bool), next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The router's monitor manager can be replaced by an instance reload.
		// Resolve its current owner both here and during route revalidation.
		r = extractAndStoreAuthContext(cfg, resolve(), r)
		if source, ok := r.Context().Value(tenantTokenSourceContextKey).(tenantTokenSource); ok {
			source.resolveManager = resolve
			source.tryResolveManager = tryResolve
			r = r.WithContext(context.WithValue(r.Context(), tenantTokenSourceContextKey, source))
		}
		next.ServeHTTP(w, r)
	})
}

// extractAndStoreAuthContext extracts user/token info from the request and stores in context.
// Returns the request with updated context. Does not enforce auth.
func extractAndStoreAuthContext(cfg *config.Config, mtm *monitoring.MultiTenantMonitor, r *http.Request) *http.Request {
	// Use RLock for common case, upgrade to Lock only if we need to update token stats
	config.Mu.RLock()
	defer config.Mu.RUnlock()

	// Dev mode bypass
	if adminBypassAppliesToRequest(r) {
		return attachAdminBypassContext(attachUserContext(r, "admin"))
	}

	// Check proxy auth
	if cfg.ProxyAuthSecret != "" {
		if valid, username, isAdmin := CheckProxyAuth(cfg, r); valid && username != "" {
			return attachProxyPrincipal(attachUserContext(r, username), username, isAdmin)
		}
	}

	// Check API tokens
	// Check API tokens
	// We need to check if EITHER the global config has tokens OR if we have a tenant monitor (which might have tokens)
	if cfg.HasAPITokens() || mtm != nil {
		// Determine which config to use for validation (Global vs Tenant)
		targetConfig := cfg
		targetOrgID := ""
		providedToken, explicitTokenProvided := explicitAPITokenFromRequest(r)

		// Global tokens are the common control-plane credential. Authenticate
		// them before resolving the header-selected tenant monitor: resolving a
		// cold tenant can initialize its complete monitoring runtime, even when
		// the already-known global token is bound to another organization and
		// tenant authorization will reject the request. Besides wasting work on
		// an unauthorized request, that initialization can exceed an API client
		// timeout and leave cleanup queued behind the same cold start.
		if explicitTokenProvided {
			if record, ok := validateAPITokenLocked(cfg, providedToken); ok {
				attachAPITokenRecord(r, record)
				return attachUserContext(r, apiTokenAuthenticatedUser(record))
			}
		}

		// A tenant inventory is consulted only for an explicit token. A request
		// without one must not resolve, and so possibly start, the monitor of
		// whichever organization it names.
		if mtm != nil && explicitTokenProvided {
			// Check for Tenant ID in header or cookie
			orgID := "default"
			if headerOrgID := r.Header.Get("X-Pulse-Org-ID"); headerOrgID != "" {
				orgID = headerOrgID
			} else if cookie, err := r.Cookie(CookieNameOrgID); err == nil && cookie.Value != "" {
				orgID = cookie.Value
			}

			// If targeting a specific tenant, try to load that tenant's config
			if orgID != "default" {
				// Prevent DoS: Check if org exists before loading (which triggers directory creation)
				if mtm.OrgExists(orgID) {
					if m, err := tenantMonitorOutsideConfigLock(mtm, orgID); err == nil && m != nil {
						targetConfig = m.GetConfig()
						targetOrgID = strings.TrimSpace(orgID)
					}
				}
			}
		}

		validateToken := func(token string) (*http.Request, bool) {
			if record, ok := validateAPITokenAgainstConfigsLocked(cfg, targetConfig, token); ok {
				if targetOrgID != "" && targetConfig != cfg {
					owner, exists := mtm.PeekMonitor(targetOrgID)
					if !exists || owner == nil || owner.GetConfig() != targetConfig {
						return nil, false
					}
				}
				attachAPITokenRecord(r, record)
				if targetOrgID != "" && targetConfig != cfg {
					*r = *r.WithContext(context.WithValue(r.Context(), tenantTokenSourceContextKey, tenantTokenSource{manager: mtm, orgID: targetOrgID}))
				}
				return attachUserContext(r, apiTokenAuthenticatedUser(record)), true
			}
			return nil, false
		}

		if explicitTokenProvided {
			if req, ok := validateToken(providedToken); ok {
				return req
			}
			return r
		}
	}

	// Check session cookie
	if cookie, err := readSessionCookie(r); err == nil && cookie.Value != "" {
		if ValidateSession(cookie.Value) {
			if username := GetSessionUsername(cookie.Value); username != "" {
				recovery := requestMatchesRecoverySession(r, GetSessionStore().GetSession(cookie.Value))
				r = attachUserContext(r, username)
				if recovery {
					r = r.WithContext(context.WithValue(r.Context(), recoveryPrincipalContextKey{}, username))
				}
				return r
			}
		}
	}

	return r
}

type recoveryPrincipalContextKey struct{}

// recoveryPrincipalFromContext returns the user of the recovery session that
// identified this request, or "". A proxy identity or an explicit API token
// comes first, so a recovery cookie beside one of those is not recorded.
func recoveryPrincipalFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	username, _ := ctx.Value(recoveryPrincipalContextKey{}).(string)
	return username
}

func getAPITokenRecordFromRequest(r *http.Request) *config.APITokenRecord {
	val := internalauth.GetAPIToken(r.Context())
	if val == nil {
		return nil
	}
	record, ok := val.(*config.APITokenRecord)
	if !ok {
		return nil
	}
	clone := record.Clone()
	return &clone
}

// Explicit credentials retain their identity and scope even in development.
// The convenience bypass must not turn a runner into an unbound admin or let
// an invalid bearer credential fall back to ambient development authority.
func adminBypassAppliesToRequest(r *http.Request) bool {
	_, explicitToken := explicitAPITokenFromRequest(r)
	return !explicitToken && adminBypassEnabled()
}

func adminBypassEnabled() bool {
	adminBypassState.once.Do(func() {
		adminBypassState.enabled, adminBypassState.declined = resolveAdminBypassEnv()
		if adminBypassState.enabled {
			log.Warn().Msg("Admin authentication bypass ENABLED (development mode)")
			return
		}
		if adminBypassState.declined {
			log.Warn().Msg("Ignoring ALLOW_ADMIN_BYPASS outside development mode")
		}
	})
	return adminBypassState.enabled
}

func oidcRefreshLead(session *SessionData) time.Duration {
	if session == nil || session.OIDCAccessTokenExp.IsZero() {
		return 0
	}

	issuedAt := session.OIDCAccessTokenIssuedAt
	if issuedAt.IsZero() || !session.OIDCAccessTokenExp.After(issuedAt) {
		return oidcFallbackRefreshLead
	}

	lifetime := session.OIDCAccessTokenExp.Sub(issuedAt)
	lead := lifetime / oidcRefreshLifetimePart
	if lead > oidcMaxRefreshLead {
		return oidcMaxRefreshLead
	}
	return lead
}

func shouldRefreshOIDCSessionToken(now time.Time, session *SessionData) bool {
	if session == nil || session.OIDCRefreshToken == "" || session.OIDCTokenRefreshing {
		return false
	}
	if session.OIDCAccessTokenExp.IsZero() {
		return false
	}
	if !now.Before(session.OIDCAccessTokenExp) {
		return true
	}

	lead := oidcRefreshLead(session)
	if lead <= 0 {
		return false
	}
	return !now.Add(lead).Before(session.OIDCAccessTokenExp)
}

// refreshOIDCSessionTokens refreshes OIDC tokens for a session in the background
// If refresh fails, the session is invalidated and the user will need to re-login
func (store *SessionStore) refreshOIDCSessionTokens(cfg *config.Config, sessionToken string, session *SessionData) {
	// Keep one owner from claim through completion. A global-store replacement
	// during network I/O must not redirect this result into another store.
	if GetSessionStore() != store {
		return
	}
	attempt := store.beginOIDCRefresh(sessionToken, session)
	if attempt == nil {
		return
	}
	defer store.endOIDCRefresh(sessionToken, attempt)
	session = &attempt.snapshot

	log.Debug().
		Str("issuer", session.OIDCIssuer).
		Time("token_expiry", session.OIDCAccessTokenExp).
		Msg("Attempting OIDC token refresh")

	// Create a context with timeout for the refresh operation
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Resolve OIDC provider config from v6 enabled SSO providers.
	oidcCfg, providerID := resolveOIDCRefreshConfig(cfg, session)
	if oidcCfg == nil {
		// Session may belong to a disabled/removed provider. Skip refresh silently;
		// the session continues until natural expiry.
		log.Debug().Msg("No matching enabled SSO OIDC provider for session refresh")
		return
	}

	// Create a temporary OIDC service for refreshing
	service, err := NewOIDCService(ctx, oidcCfg)
	if err != nil {
		log.Error().Err(err).Msg("Failed to create OIDC service for token refresh")
		return
	}
	defer service.Stop()

	// Attempt to refresh the token
	result, err := service.RefreshToken(ctx, session.OIDCRefreshToken)
	if GetSessionStore() != store {
		return
	}
	if err != nil {
		if !store.completeOIDCRefresh(sessionToken, attempt, nil) {
			log.Debug().Msg("Ignoring OIDC refresh failure for an obsolete session")
			return
		}
		log.Warn().
			Err(err).
			Str("issuer", session.OIDCIssuer).
			Str("provider_id", providerID).
			Msg("OIDC token refresh failed - invalidating session")

		// Token refresh failed - this usually means the refresh token was revoked
		// or expired. Invalidate the session to force re-login.
		LogAuditEvent("oidc_token_refresh", "", "", "", false, "Token refresh failed: "+err.Error())
		return
	}

	// Update the session with new tokens
	if !store.completeOIDCRefresh(sessionToken, attempt, result) {
		log.Debug().Msg("Ignoring OIDC refresh success for an obsolete session")
		return
	}

	log.Info().
		Time("new_expiry", result.Expiry).
		Str("provider_id", providerID).
		Msg("OIDC token refresh successful - session extended")

	LogAuditEvent("oidc_token_refresh", "", "", "", true, "Token refreshed successfully")
}
