package api

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/auth"
)

type basicReadAdmissionKey struct{}

// basicReadAdmission records which local credentials admitted a request that
// signed in with a username and password. It keeps the stored password hash,
// never the password. Never log or serialize it.
type basicReadAdmission struct {
	username string
	passHash string
}

func attachBasicReadAdmission(req *http.Request, username, passHash string) {
	*req = *req.WithContext(context.WithValue(req.Context(), basicReadAdmissionKey{},
		&basicReadAdmission{username: username, passHash: passHash}))
}

// basicReadRevalidator reports whether the username and password that admitted
// this request are still the configured ones, so changing the password ends
// live reads opened with the old one. A nil callback means the request was not
// admitted by a username and password.
func basicReadRevalidator(cfg *config.Config, req *http.Request) func() bool {
	admission, _ := req.Context().Value(basicReadAdmissionKey{}).(*basicReadAdmission)
	if admission == nil || cfg == nil {
		return nil
	}
	return func() bool {
		config.Mu.RLock()
		defer config.Mu.RUnlock()
		username, passHash := snapshotLocalAuthCredentialsLocked(cfg)
		return constantTimeStringEqual(username, admission.username) &&
			constantTimeStringEqual(passHash, admission.passHash)
	}
}

// signedInReadRevalidator combines the credential checks for a live read that
// a person opened: the session or password that admitted it.
func signedInReadRevalidator(cfg *config.Config, req *http.Request) func() bool {
	return combineAuthorization(sessionReadRevalidator(req), basicReadRevalidator(cfg, req))
}

// streamAdminRule names the administrator rule of a live stream's route. The
// stream applies it again while it is open, so losing the role ends the stream
// as it already refuses new requests.
type streamAdminRule int

const (
	// streamForSignedIn is a RequireAuth route: any signed-in user.
	streamForSignedIn streamAdminRule = iota
	// streamForOrgAdmin is a RequireOrgAdmin route (ensureOrgAdminSession).
	streamForOrgAdmin
	// streamForInstanceAdmin is a RequireAdmin route (ensureAdminSession). A
	// token must also act for the whole instance.
	streamForInstanceAdmin
)

// streamAuthorityRecheckInterval bounds how long a live stream with nothing to
// write stays open after its token, sign-in or role was withdrawn.
var streamAuthorityRecheckInterval = 15 * time.Second

// adminRoleRecheckInterval bounds how long a live stream keeps writing after
// its user loses the administrator role. Streams check before every write, so
// a granted decision is reused for this long instead of reading the saved
// roles for each line.
var adminRoleRecheckInterval = 10 * time.Second

// adminRoleRevalidator applies a route's administrator rule again for a person
// reading a live stream. It returns nil for API tokens, which have their own
// recheck, and for routes without an administrator rule. It never logs: a log
// stream would otherwise deliver its own refusals.
func adminRoleRevalidator(cfg *config.Config, req *http.Request, rule streamAdminRule) func() bool {
	if rule == streamForSignedIn || getAPITokenRecordFromRequest(req) != nil || adminBypassAppliesToRequest(req) {
		return nil
	}
	// The recheck runs beside the handler. Give it a request nothing changes.
	req = req.Clone(req.Context())
	// The proxy's identity and role came with the request and cannot change
	// while it is open. The roles saved in Pulse can.
	proxyUser, limitedProxyUser := requestLimitedProxyUser(cfg, req)

	check := func() bool {
		current := signInConfigSnapshot(cfg)
		var org *models.Organization
		if rule == streamForOrgAdmin && sessionIsOrgScoped(req) {
			org = currentRequestOrganization(req)
		}
		if limitedProxyUser {
			return sessionUserHasRBACAdminGrant(proxyUser) || org != nil && org.CanUserIDManage(proxyUser)
		}
		sessionUser, bySession := requestSessionUser(req)
		return !bySession ||
			sessionUserCarriesAdminPrivileges(current, sessionUser) ||
			requestHoldsRecoverySession(req) ||
			org != nil && org.CanUserIDManage(sessionUser)
	}

	var (
		mu        sync.Mutex
		checkedAt time.Time
		denied    bool
	)
	return func() bool {
		mu.Lock()
		defer mu.Unlock()
		if denied {
			return false
		}
		if !checkedAt.IsZero() && time.Since(checkedAt) < adminRoleRecheckInterval {
			return true
		}
		if !check() {
			denied = true
			return false
		}
		checkedAt = time.Now()
		return true
	}
}

// signInConfigSnapshot holds only the settings that decide a person's role, read
// under the configuration lock. Rechecks run while those settings can change.
func signInConfigSnapshot(cfg *config.Config) *config.Config {
	if cfg == nil {
		return nil
	}
	config.Mu.RLock()
	defer config.Mu.RUnlock()
	return &config.Config{
		AuthUser:               strings.TrimSpace(cfg.AuthUser),
		ProxyAuthSecret:        cfg.ProxyAuthSecret,
		ProxyAuthUserHeader:    cfg.ProxyAuthUserHeader,
		ProxyAuthRoleHeader:    cfg.ProxyAuthRoleHeader,
		ProxyAuthRoleSeparator: cfg.ProxyAuthRoleSeparator,
		ProxyAuthAdminRole:     cfg.ProxyAuthAdminRole,
	}
}

// currentRequestOrganization reads the request's organization again, so a
// changed role counts. It returns nil when the organization is gone or cannot
// be read. Without a saved copy to read, the admitted one stands.
func currentRequestOrganization(req *http.Request) *models.Organization {
	admitted := GetOrganization(req.Context())
	if admitted == nil {
		return nil
	}
	checker, ok := req.Context().Value(orgAccessCheckerContextKey{}).(*DefaultAuthorizationChecker)
	if !ok || checker == nil || checker.orgLoader == nil {
		return admitted
	}
	org, err := checker.loadOrganizationForAccess(admitted.ID)
	if err != nil {
		return nil
	}
	return org
}

type patrolToolOutputRecheckKey struct{}

// withPatrolToolOutputRecheck lets the live Patrol stream ask again, for each
// event, whether its reader may still see tool output. The answer
// withAssistantActionAuthority binds is only true when the stream opens.
func withPatrolToolOutputRecheck(cfg *config.Config, authorizer auth.Authorizer, handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		request := r.Clone(r.Context())
		currentToken := tokenStreamSnapshotRevalidator(cfg, request, config.ScopeAIExecute)
		recheck := func() bool {
			current := request
			if currentToken != nil {
				token, ok := currentToken()
				if !ok {
					return false
				}
				current = request.Clone(request.Context())
				attachAPITokenRecord(current, token)
			}
			return requestHasActionCapability(signInConfigSnapshot(cfg), authorizer, current, auth.ActionExecute)
		}
		handler(w, r.WithContext(context.WithValue(r.Context(), patrolToolOutputRecheckKey{}, recheck)))
	}
}

// patrolStreamToolOutputCheck returns the check for one live Patrol stream.
// Permission missing when the stream opened is not gained while it is open.
func patrolStreamToolOutputCheck(ctx context.Context) func() bool {
	if !patrolToolOutputAllowed(ctx) {
		return func() bool { return false }
	}
	if recheck, ok := ctx.Value(patrolToolOutputRecheckKey{}).(func() bool); ok {
		return recheck
	}
	return func() bool { return true }
}
