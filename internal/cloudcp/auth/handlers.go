package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/auditlog"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/email"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/registry"
	"github.com/rcourtman/pulse-go-rewrite/pkg/cloudauth"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

const handoffTTL = 60 * time.Second

// WorkspaceAccessSyncer propagates accepted account memberships into existing
// workspaces so invited teammates can open workspaces created before they first
// signed in. Implemented by internal/cloudcp/stripe.Provisioner.
type WorkspaceAccessSyncer interface {
	SyncWorkspaceAccess(ctx context.Context, accountID, userID string, role registry.MemberRole) error
}

// errAccountMembershipRequired is returned when a sign-in link is bound to an
// account that already has members and the link's email is not one of them.
var errAccountMembershipRequired = errors.New("account membership required")

type adminGenerateMagicLinkRequest struct {
	Email     string `json:"email"`
	TenantID  string `json:"tenant_id"`
	SendEmail bool   `json:"send_email"`
}

// HandleMagicLinkVerify returns an http.HandlerFunc that validates a control-plane
// magic link token, generates a short-lived handoff token, and redirects the user
// to the tenant container.
func HandleMagicLinkVerify(svc *Service, reg *registry.TenantRegistry, tenantsDir, baseDomain, portalPath string, workspaces ...WorkspaceAccessSyncer) http.HandlerFunc {
	var syncer WorkspaceAccessSyncer
	if len(workspaces) > 0 {
		syncer = workspaces[0]
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed")
			return
		}

		tokenStr := strings.TrimSpace(r.URL.Query().Get("token"))
		if tokenStr == "" {
			failMagicLinkVerify(w, r, http.StatusBadRequest, "missing_token", "Token parameter is required", "missing_token", "", "", nil)
			return
		}

		token, err := svc.ValidateToken(tokenStr)
		if err != nil {
			auditEvent(r, "cp_magic_link_verify", "failure").
				Err(err).
				Str("reason", "invalid_or_expired_token").
				Msg("Magic link verification failed")
			// Browser redirect on failure with explicit expired-link signal.
			if !strings.Contains(r.Header.Get("Accept"), "application/json") {
				redirectPath := normalizePortalRedirectPath(portalPath)
				sep := "?"
				if strings.Contains(redirectPath, "?") {
					sep = "&"
				}
				http.Redirect(w, r, redirectPath+sep+"auth=expired", http.StatusTemporaryRedirect)
				return
			}
			writeError(w, http.StatusBadRequest, "invalid_token", "Invalid or expired magic link")
			return
		}

		if token.Target == MagicLinkTargetPortal {
			redirectPath := normalizePortalRedirectPath(portalPath)
			userID, err := ensurePortalUserAndMembership(r.Context(), reg, token.TenantID, token.Email, syncer)
			if errors.Is(err, errAccountMembershipRequired) {
				failMagicLinkVerify(w, r, http.StatusForbidden, "forbidden", "Account membership required", "account_membership_required", token.TenantID, token.Email, nil)
				return
			}
			if err != nil {
				failMagicLinkVerify(w, r, http.StatusInternalServerError, "session_error", "Unable to establish portal session", "portal_session_identity_failed", token.TenantID, "", err)
				return
			}
			sessionVersion, err := reg.GetUserSessionVersion(userID)
			if err != nil {
				failMagicLinkVerify(w, r, http.StatusInternalServerError, "session_error", "Unable to establish portal session", "session_version_lookup_failed", "", "", err)
				return
			}
			sessionToken, err := svc.GenerateSessionTokenWithVersion(userID, token.Email, sessionVersion, svc.SessionTTLOrDefault())
			if err != nil {
				failMagicLinkVerify(w, r, http.StatusInternalServerError, "session_error", "Unable to establish portal session", "session_issue_failed", "", "", err)
				return
			}

			setSessionCookie(w, sessionToken, svc.SessionTTLOrDefault())

			auditEvent(r, "cp_magic_link_verify", "success").
				Str("tenant_id", token.TenantID).
				Str("email", token.Email).
				Str("target", string(token.Target)).
				Msg("Magic link verified, redirecting to portal")

			http.Redirect(w, r, redirectPath, http.StatusTemporaryRedirect)
			return
		}

		// Look up tenant to confirm it exists and is active.
		tenant, err := reg.Get(token.TenantID)
		if err != nil || tenant == nil {
			failMagicLinkVerify(w, r, http.StatusNotFound, "tenant_not_found", "Tenant not found", "tenant_not_found", token.TenantID, "", err)
			return
		}

		// Read the per-tenant handoff key.
		tenantDataDir := filepath.Join(tenantsDir, tenant.ID)
		handoffKeyPath := filepath.Join(tenantDataDir, cloudauth.HandoffKeyFile)
		handoffKey, err := os.ReadFile(handoffKeyPath)
		if err != nil {
			failMagicLinkVerify(w, r, http.StatusInternalServerError, "handoff_error", "Unable to generate handoff", "handoff_key_read_failed", tenant.ID, "", err)
			return
		}

		userID, memberRole, err := ensureAccountUserAndMembership(r.Context(), reg, tenant, token.Email, syncer)
		if errors.Is(err, errAccountMembershipRequired) {
			failMagicLinkVerify(w, r, http.StatusForbidden, "forbidden", "Account membership required", "account_membership_required", tenant.ID, token.Email, nil)
			return
		}
		if err != nil || userID == "" || strings.Contains(userID, "@") {
			auditEvent(r, "cp_magic_link_verify", "failure").
				Err(err).
				Str("tenant_id", tenant.ID).
				Str("email", token.Email).
				Bool("email_shaped_user_id", strings.Contains(userID, "@")).
				Str("reason", "handoff_identity_failed").
				Msg("Magic link verification failed")
			writeError(w, http.StatusInternalServerError, "handoff_error", "Unable to establish hosted handoff identity")
			return
		}

		claims := cloudauth.Claims{
			Email:     token.Email,
			TenantID:  tenant.ID,
			AccountID: strings.TrimSpace(tenant.AccountID),
			UserID:    userID,
			Role:      string(memberRole),
		}

		// Sign a short-lived handoff token.
		handoffToken, err := cloudauth.SignWithClaims(handoffKey, claims, handoffTTL)
		if err != nil {
			failMagicLinkVerify(w, r, http.StatusInternalServerError, "handoff_error", "Unable to generate handoff", "handoff_sign_failed", tenant.ID, "", err)
			return
		}

		// Build redirect URL: https://<tenant-id>.<baseDomain>/auth/cloud-handoff?token=Y
		redirectURL := fmt.Sprintf("https://%s.%s/auth/cloud-handoff?token=%s",
			tenant.ID, baseDomain, handoffToken)

		if sessionVersion, err := reg.GetUserSessionVersion(userID); err != nil {
			log.Warn().Err(err).Str("tenant_id", tenant.ID).Str("email", token.Email).Str("user_id", userID).Msg("Failed to read user session version")
		} else if sessionToken, err := svc.GenerateSessionTokenWithVersion(userID, token.Email, sessionVersion, svc.SessionTTLOrDefault()); err != nil {
			log.Warn().Err(err).Str("tenant_id", tenant.ID).Str("email", token.Email).Msg("Failed to issue control-plane session")
		} else {
			setSessionCookie(w, sessionToken, svc.SessionTTLOrDefault())
		}

		auditEvent(r, "cp_magic_link_verify", "success").
			Str("tenant_id", tenant.ID).
			Str("email", token.Email).
			Str("role", string(memberRole)).
			Msg("Magic link verified, redirecting to tenant handoff")

		http.Redirect(w, r, redirectURL, http.StatusTemporaryRedirect)
	}
}

// HandleLogout revokes all existing sessions for the authenticated user and clears
// the session cookie.
func HandleLogout(reg *registry.TenantRegistry) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed")
			return
		}
		if reg == nil {
			writeError(w, http.StatusServiceUnavailable, "registry_unavailable", "Logout unavailable")
			return
		}

		userID := strings.TrimSpace(r.Header.Get("X-User-ID"))
		if userID == "" {
			writeError(w, http.StatusUnauthorized, "missing_user_identity", "Missing authenticated user")
			return
		}

		newVersion, err := reg.RevokeUserSessions(userID)
		if err != nil {
			auditEvent(r, "cp_session_logout", "failure").
				Err(err).
				Str("user_id", userID).
				Msg("Session logout failed")
			writeError(w, http.StatusInternalServerError, "logout_failed", "Failed to revoke session")
			return
		}

		clearSessionCookie(w)

		auditEvent(r, "cp_session_logout", "success").
			Str("user_id", userID).
			Int64("new_session_version", newVersion).
			Msg("Session revoked via logout")

		writeJSON(w, 0, map[string]any{"ok": true}, "cloudcp.auth: encode logout response")
	}
}

// HandleAdminGenerateMagicLink returns an admin-only handler that generates a magic
// link for a given email + tenant_id. The caller is responsible for wrapping this
// with AdminKeyMiddleware.
//
// If send_email is true in the request, the magic link is also emailed to the user.
func HandleAdminGenerateMagicLink(svc *Service, baseURL string, emailSender email.Sender, emailFrom string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed")
			return
		}

		var req adminGenerateMagicLinkRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			failAudit(w, r, "cp_magic_link_admin_generate", "Admin magic link generation failed", http.StatusBadRequest, "bad_request", "Invalid JSON body", "bad_request", "", "", nil)
			return
		}
		if req.Email == "" || req.TenantID == "" {
			failAudit(w, r, "cp_magic_link_admin_generate", "Admin magic link generation failed", http.StatusBadRequest, "bad_request", "email and tenant_id are required", "missing_email_or_tenant_id", "", "", nil)
			return
		}

		token, err := svc.GenerateToken(req.Email, req.TenantID)
		if err != nil {
			failAudit(w, r, "cp_magic_link_admin_generate", "Admin magic link generation failed", http.StatusInternalServerError, "generate_error", "Failed to generate magic link", "token_generation_failed", req.TenantID, req.Email, err)
			return
		}

		magicURL := BuildVerifyURL(baseURL, token)
		emailSent := false

		if req.SendEmail && emailSender != nil && emailFrom != "" {
			html, text, renderErr := email.RenderMagicLinkEmail(email.MagicLinkData{MagicLinkURL: magicURL})
			if renderErr != nil {
				log.Error().
					Err(renderErr).
					Str("tenant_id", req.TenantID).
					Str("email", req.Email).
					Msg("Failed to render magic link email")
			} else if sendErr := emailSender.Send(r.Context(), email.Message{
				From:    emailFrom,
				To:      req.Email,
				Subject: "Sign in to Pulse",
				HTML:    html,
				Text:    text,
			}); sendErr != nil {
				log.Error().
					Err(sendErr).
					Str("tenant_id", req.TenantID).
					Str("email", req.Email).
					Msg("Failed to send magic link email")
			} else {
				emailSent = true
			}
		}

		auditEvent(r, "cp_magic_link_admin_generate", "success").
			Str("email", req.Email).
			Str("tenant_id", req.TenantID).
			Bool("email_sent", emailSent).
			Msg("Admin generated magic link")

		writeJSON(w, 0, map[string]any{
			"url":        magicURL,
			"email":      req.Email,
			"tenant_id":  req.TenantID,
			"email_sent": emailSent,
		}, "cloudcp.auth: encode admin magic link response")
	}
}

func failMagicLinkVerify(w http.ResponseWriter, r *http.Request, status int, code, message, reason, tenantID, email string, err error) {
	failAudit(w, r, "cp_magic_link_verify", "Magic link verification failed", status, code, message, reason, tenantID, email, err)
}

func failAudit(w http.ResponseWriter, r *http.Request, eventName, logMessage string, status int, code, message, reason, tenantID, email string, err error) {
	ev := auditEvent(r, eventName, "failure")
	if err != nil {
		ev = ev.Err(err)
	}
	if tenantID != "" {
		ev = ev.Str("tenant_id", tenantID)
	}
	if email != "" {
		ev = ev.Str("email", email)
	}
	ev.Str("reason", reason).Msg(logMessage)
	writeError(w, status, code, message)
}

func normalizePortalRedirectPath(portalPath string) string {
	if p := strings.TrimSpace(portalPath); p != "" {
		return p
	}
	return "/portal"
}

func auditEvent(r *http.Request, eventName, outcome string) *zerolog.Event {
	e := log.Info()
	if outcome != "success" {
		e = log.Warn()
	}

	return e.
		Str("audit_event", eventName).
		Str("outcome", outcome).
		Str("actor_id", auditlog.ActorID(r)).
		Str("client_ip", auditlog.ClientIP(r)).
		Str("method", r.Method).
		Str("path", auditlog.RequestPath(r))
}

func writeJSON(w http.ResponseWriter, status int, payload any, errMsg string) {
	w.Header().Set("Content-Type", "application/json")
	if status != 0 {
		w.WriteHeader(status)
	}
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		log.Error().Err(err).Msg(errMsg)
	}
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{
		"error":   code,
		"message": message,
	}, "cloudcp.auth: encode error response")
}

func setSessionCookie(w http.ResponseWriter, token string, ttl time.Duration) {
	writeSessionCookie(w, token, int(ttl.Seconds()), time.Time{})
}

func clearSessionCookie(w http.ResponseWriter) {
	writeSessionCookie(w, "", -1, time.Unix(0, 0).UTC())
}

func writeSessionCookie(w http.ResponseWriter, token string, maxAge int, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAge,
		Expires:  expires,
	})
}

func ensurePortalUserAndMembership(ctx context.Context, reg *registry.TenantRegistry, tenantID, email string, syncer WorkspaceAccessSyncer) (string, error) {
	if reg == nil {
		return "", fmt.Errorf("registry unavailable")
	}
	email = strings.ToLower(strings.TrimSpace(email))
	tenantID = strings.TrimSpace(tenantID)
	if tenantID != "" {
		tenant, err := reg.Get(tenantID)
		if err != nil {
			return "", fmt.Errorf("lookup tenant: %w", err)
		}
		if tenant != nil {
			userID, _, err := ensureAccountUserAndMembership(ctx, reg, tenant, email, syncer)
			return userID, err
		}
	}
	return ensurePortalUser(ctx, reg, email, syncer)
}

func ensurePortalUser(ctx context.Context, reg *registry.TenantRegistry, email string, syncer WorkspaceAccessSyncer) (string, error) {
	if reg == nil {
		return "", fmt.Errorf("registry unavailable")
	}
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return "", fmt.Errorf("email is required")
	}

	user, err := reg.GetUserByEmail(email)
	if err != nil {
		return "", fmt.Errorf("lookup user by email: %w", err)
	}
	if user == nil {
		userID, genErr := registry.GenerateUserID()
		if genErr != nil {
			return "", fmt.Errorf("generate user id: %w", genErr)
		}
		candidate := &registry.User{
			ID:    userID,
			Email: email,
		}
		if createErr := reg.CreateUser(candidate); createErr != nil {
			reloaded, reloadErr := reg.GetUserByEmail(email)
			if reloadErr != nil || reloaded == nil {
				return "", fmt.Errorf("create user: %w", createErr)
			}
			user = reloaded
		} else {
			user = candidate
		}
	}
	userID := strings.TrimSpace(user.ID)
	if userID == "" {
		return "", fmt.Errorf("user resolution failed")
	}
	if strings.Contains(userID, "@") {
		return "", fmt.Errorf("resolved user id must be stable")
	}
	if err := acceptAndSyncInvitations(ctx, reg, email, userID, syncer); err != nil {
		return "", err
	}
	_ = reg.UpdateUserLastLogin(userID)
	return userID, nil
}

func acceptAndSyncInvitations(ctx context.Context, reg *registry.TenantRegistry, email, userID string, syncer WorkspaceAccessSyncer) error {
	invitations, err := reg.ListInvitationsByEmail(email)
	if err != nil {
		return fmt.Errorf("list pending invitations: %w", err)
	}
	if len(invitations) == 0 {
		return nil
	}
	if syncer != nil {
		for _, inv := range invitations {
			if inv == nil {
				continue
			}
			existing, err := reg.GetMembership(inv.AccountID, userID)
			if err != nil {
				return fmt.Errorf("lookup membership before invitation sync: %w", err)
			}
			if existing != nil {
				continue
			}
			role := inv.Role
			if strings.TrimSpace(string(role)) == "" {
				role = registry.MemberRoleTech
			}
			if err := syncer.SyncWorkspaceAccess(ctx, inv.AccountID, userID, role); err != nil {
				return fmt.Errorf("sync workspace access for invited account %s: %w", inv.AccountID, err)
			}
		}
	}
	if err := reg.AcceptInvitationsForUser(email, userID); err != nil {
		return fmt.Errorf("accept account invitations: %w", err)
	}
	return nil
}

func ensureAccountUserAndMembership(ctx context.Context, reg *registry.TenantRegistry, tenant *registry.Tenant, email string, syncer WorkspaceAccessSyncer) (string, registry.MemberRole, error) {
	if reg == nil {
		return "", "", fmt.Errorf("registry unavailable")
	}
	if tenant == nil {
		return "", "", fmt.Errorf("tenant is required")
	}
	accountID := strings.TrimSpace(tenant.AccountID)
	if accountID == "" {
		return "", "", fmt.Errorf("tenant has no account id")
	}
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return "", "", fmt.Errorf("email is required")
	}

	userID, err := ensurePortalUser(ctx, reg, email, syncer)
	if err != nil {
		return "", "", err
	}

	m, err := reg.GetMembership(accountID, userID)
	if err != nil {
		return "", "", fmt.Errorf("lookup membership: %w", err)
	}
	if m == nil {
		// A sign-in link proves control of a mailbox, not authority over the
		// account. It may seed the first owner of an account nobody belongs to
		// yet; once the account has members, access comes only from an accepted
		// invitation, so a link mailed to stored contact email cannot undo a
		// member's removal.
		members, listErr := reg.ListMembersByAccount(accountID)
		if listErr != nil {
			return "", "", fmt.Errorf("list account members: %w", listErr)
		}
		if len(members) > 0 {
			return "", "", errAccountMembershipRequired
		}
		newMembership := &registry.AccountMembership{
			AccountID: accountID,
			UserID:    userID,
			Role:      registry.MemberRoleOwner,
		}
		if createErr := reg.CreateMembership(newMembership); createErr != nil {
			reloaded, reloadErr := reg.GetMembership(accountID, userID)
			if reloadErr != nil || reloaded == nil {
				return "", "", fmt.Errorf("create membership: %w", createErr)
			}
			m = reloaded
		} else {
			m = newMembership
		}
	}

	role := registry.MemberRole(strings.TrimSpace(string(m.Role)))
	switch role {
	case registry.MemberRoleOwner, registry.MemberRoleAdmin, registry.MemberRoleTech, registry.MemberRoleReadOnly:
		return userID, role, nil
	default:
		return "", "", fmt.Errorf("invalid account membership role %q", m.Role)
	}
}
