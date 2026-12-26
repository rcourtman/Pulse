package cloudcp

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/api"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/auditlog"
	cpauth "github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/auth"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/portal"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/registry"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/cloudauth"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

func TestRegisterRoutes_StatusAuthModes(t *testing.T) {
	t.Parallel()

	t.Run("default requires admin key", func(t *testing.T) {
		dir := t.TempDir()
		reg, err := registry.NewTenantRegistry(dir)
		if err != nil {
			t.Fatalf("NewTenantRegistry: %v", err)
		}
		t.Cleanup(func() { _ = reg.Close() })

		mux := http.NewServeMux()
		RegisterRoutes(mux, &Deps{
			Config: &CPConfig{
				DataDir:             dir,
				AdminKey:            "test-admin-key",
				BaseURL:             "https://cloud.example.com",
				StripeWebhookSecret: "whsec_test",
			},
			Registry: reg,
			Version:  "test",
		})

		req := httptest.NewRequest(http.MethodGet, "/status", nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusUnauthorized, rec.Body.String())
		}
	})

	t.Run("public status enabled", func(t *testing.T) {
		dir := t.TempDir()
		reg, err := registry.NewTenantRegistry(dir)
		if err != nil {
			t.Fatalf("NewTenantRegistry: %v", err)
		}
		t.Cleanup(func() { _ = reg.Close() })

		mux := http.NewServeMux()
		RegisterRoutes(mux, &Deps{
			Config: &CPConfig{
				DataDir:             dir,
				AdminKey:            "test-admin-key",
				BaseURL:             "https://cloud.example.com",
				PublicStatus:        true,
				StripeWebhookSecret: "whsec_test",
			},
			Registry: reg,
			Version:  "test",
		})

		req := httptest.NewRequest(http.MethodGet, "/status", nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d (body=%q)", rec.Code, http.StatusOK, rec.Body.String())
		}
	})
}

func TestRegisterRoutes_AccountRoutesRequireSession(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	reg, err := registry.NewTenantRegistry(dir)
	if err != nil {
		t.Fatalf("NewTenantRegistry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatalf("GenerateAccountID: %v", err)
	}
	if err := reg.CreateAccount(&registry.Account{
		ID:          accountID,
		Kind:        registry.AccountKindMSP,
		DisplayName: "Acme MSP",
	}); err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}

	userID, err := registry.GenerateUserID()
	if err != nil {
		t.Fatalf("GenerateUserID: %v", err)
	}
	if err := reg.CreateUser(&registry.User{
		ID:    userID,
		Email: "owner@example.com",
	}); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if err := reg.CreateMembership(&registry.AccountMembership{
		AccountID: accountID,
		UserID:    userID,
		Role:      registry.MemberRoleOwner,
	}); err != nil {
		t.Fatalf("CreateMembership: %v", err)
	}

	magicSvc, err := cpauth.NewService(dir)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	t.Cleanup(magicSvc.Close)

	token, err := magicSvc.GenerateSessionToken(userID, "owner@example.com", cpauth.SessionTTL)
	if err != nil {
		t.Fatalf("GenerateSessionToken: %v", err)
	}

	mux := http.NewServeMux()
	RegisterRoutes(mux, &Deps{
		Config: &CPConfig{
			DataDir:             dir,
			AdminKey:            "test-admin-key",
			BaseURL:             "https://cloud.example.com",
			StripeWebhookSecret: "whsec_test",
		},
		Registry:   reg,
		MagicLinks: magicSvc,
		Version:    "test",
	})

	unauthReq := httptest.NewRequest(http.MethodGet, "/api/accounts/"+accountID+"/tenants", nil)
	unauthRec := httptest.NewRecorder()
	mux.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth status = %d, want %d (body=%q)", unauthRec.Code, http.StatusUnauthorized, unauthRec.Body.String())
	}

	authReq := httptest.NewRequest(http.MethodGet, "/api/accounts/"+accountID+"/tenants", nil)
	authReq.Header.Set("Authorization", "Bearer "+token)
	authRec := httptest.NewRecorder()
	mux.ServeHTTP(authRec, authReq)
	if authRec.Code != http.StatusOK {
		t.Fatalf("auth status = %d, want %d (body=%q)", authRec.Code, http.StatusOK, authRec.Body.String())
	}

	// Revoke sessions and verify the previously issued token is no longer valid.
	if _, err := reg.RevokeUserSessions(userID); err != nil {
		t.Fatalf("RevokeUserSessions: %v", err)
	}

	revokedReq := httptest.NewRequest(http.MethodGet, "/api/accounts/"+accountID+"/tenants", nil)
	revokedReq.Header.Set("Authorization", "Bearer "+token)
	revokedRec := httptest.NewRecorder()
	mux.ServeHTTP(revokedRec, revokedReq)
	if revokedRec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked status = %d, want %d (body=%q)", revokedRec.Code, http.StatusUnauthorized, revokedRec.Body.String())
	}
}

func TestRegisterRoutes_LogoutRevokesSession(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	reg, err := registry.NewTenantRegistry(dir)
	if err != nil {
		t.Fatalf("NewTenantRegistry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatalf("GenerateAccountID: %v", err)
	}
	if err := reg.CreateAccount(&registry.Account{
		ID:          accountID,
		Kind:        registry.AccountKindMSP,
		DisplayName: "Acme MSP",
	}); err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}

	userID, err := registry.GenerateUserID()
	if err != nil {
		t.Fatalf("GenerateUserID: %v", err)
	}
	if err := reg.CreateUser(&registry.User{
		ID:    userID,
		Email: "owner@example.com",
	}); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if err := reg.CreateMembership(&registry.AccountMembership{
		AccountID: accountID,
		UserID:    userID,
		Role:      registry.MemberRoleOwner,
	}); err != nil {
		t.Fatalf("CreateMembership: %v", err)
	}

	magicSvc, err := cpauth.NewService(dir)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	t.Cleanup(magicSvc.Close)

	sessionVersion, err := reg.GetUserSessionVersion(userID)
	if err != nil {
		t.Fatalf("GetUserSessionVersion: %v", err)
	}
	token, err := magicSvc.GenerateSessionTokenWithVersion(userID, "owner@example.com", sessionVersion, cpauth.SessionTTL)
	if err != nil {
		t.Fatalf("GenerateSessionTokenWithVersion: %v", err)
	}

	mux := http.NewServeMux()
	RegisterRoutes(mux, &Deps{
		Config: &CPConfig{
			DataDir:             dir,
			AdminKey:            "test-admin-key",
			BaseURL:             "https://cloud.example.com",
			StripeWebhookSecret: "whsec_test",
		},
		Registry:   reg,
		MagicLinks: magicSvc,
		Version:    "test",
	})

	logoutReq := httptest.NewRequest(http.MethodPost, portal.PortalLogoutPath, nil)
	logoutReq.Header.Set("Authorization", "Bearer "+token)
	logoutRec := httptest.NewRecorder()
	mux.ServeHTTP(logoutRec, logoutReq)
	if logoutRec.Code != http.StatusOK {
		t.Fatalf("logout status = %d, want %d (body=%q)", logoutRec.Code, http.StatusOK, logoutRec.Body.String())
	}

	afterReq := httptest.NewRequest(http.MethodGet, "/api/accounts/"+accountID+"/tenants", nil)
	afterReq.Header.Set("Authorization", "Bearer "+token)
	afterRec := httptest.NewRecorder()
	mux.ServeHTTP(afterRec, afterReq)
	if afterRec.Code != http.StatusUnauthorized {
		t.Fatalf("post-logout status = %d, want %d (body=%q)", afterRec.Code, http.StatusUnauthorized, afterRec.Body.String())
	}
}

func TestRegisterRoutes_AuditActorIgnoresClientHeaders(t *testing.T) {
	dir := t.TempDir()
	reg, err := registry.NewTenantRegistry(dir)
	if err != nil {
		t.Fatalf("NewTenantRegistry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatalf("GenerateAccountID: %v", err)
	}
	if err := reg.CreateAccount(&registry.Account{
		ID:          accountID,
		Kind:        registry.AccountKindMSP,
		DisplayName: "Acme MSP",
	}); err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}

	userID, err := registry.GenerateUserID()
	if err != nil {
		t.Fatalf("GenerateUserID: %v", err)
	}
	if err := reg.CreateUser(&registry.User{
		ID:    userID,
		Email: "admin@example.com",
	}); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if err := reg.CreateMembership(&registry.AccountMembership{
		AccountID: accountID,
		UserID:    userID,
		Role:      registry.MemberRoleAdmin,
	}); err != nil {
		t.Fatalf("CreateMembership: %v", err)
	}

	magicSvc, err := cpauth.NewService(dir)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	t.Cleanup(magicSvc.Close)

	token, err := magicSvc.GenerateSessionToken(userID, "admin@example.com", cpauth.SessionTTL)
	if err != nil {
		t.Fatalf("GenerateSessionToken: %v", err)
	}

	mux := http.NewServeMux()
	RegisterRoutes(mux, &Deps{
		Config: &CPConfig{
			DataDir:             dir,
			AdminKey:            "test-admin-key",
			BaseURL:             "https://cloud.example.com",
			StripeWebhookSecret: "whsec_test",
		},
		Registry:   reg,
		MagicLinks: magicSvc,
		Version:    "test",
	})

	tests := []struct {
		name       string
		method     string
		path       string
		body       string
		headers    map[string]string
		auditEvent string
		wantActor  string
	}{
		{
			name:   "session request claiming another user",
			method: http.MethodPost,
			path:   "/api/accounts/" + accountID + "/members",
			body:   `{"email":"tech@example.com","role":"tech"}`,
			headers: map[string]string{
				"Authorization": "Bearer " + token,
				"X-Actor-ID":    "u_SOMEONEELSE",
			},
			auditEvent: "cp_account_member_invite",
			wantActor:  userID,
		},
		{
			name:   "session request claiming the admin key",
			method: http.MethodPost,
			path:   "/api/accounts/" + accountID + "/members",
			body:   `{"email":"viewer@example.com","role":"read_only"}`,
			headers: map[string]string{
				"Authorization": "Bearer " + token,
				"X-Actor-ID":    auditlog.ActorAdminKey,
			},
			auditEvent: "cp_account_member_invite",
			wantActor:  userID,
		},
		{
			name:   "unauthenticated magic link verification",
			method: http.MethodGet,
			path:   "/auth/magic-link/verify?token=invalid",
			headers: map[string]string{
				"Accept":     "application/json",
				"X-Actor-ID": userID,
				"X-User-ID":  userID,
			},
			auditEvent: "cp_magic_link_verify",
			wantActor:  auditlog.ActorAnonymous,
		},
		{
			name:   "admin key request claiming a user",
			method: http.MethodPost,
			path:   "/admin/magic-link",
			body:   `{}`,
			headers: map[string]string{
				"X-Admin-Key": "test-admin-key",
				"X-Actor-ID":  userID,
				"X-User-ID":   userID,
			},
			auditEvent: "cp_magic_link_admin_generate",
			wantActor:  auditlog.ActorAdminKey,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var audit bytes.Buffer
			oldLogger := log.Logger
			log.Logger = zerolog.New(&audit)
			defer func() { log.Logger = oldLogger }()

			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			mux.ServeHTTP(httptest.NewRecorder(), req)

			actors := []string{}
			for _, line := range strings.Split(audit.String(), "\n") {
				var event map[string]any
				if json.Unmarshal([]byte(line), &event) == nil && event["audit_event"] == tc.auditEvent {
					actor, _ := event["actor_id"].(string)
					actors = append(actors, actor)
				}
			}
			if len(actors) == 0 {
				t.Fatalf("no %s audit event in %q", tc.auditEvent, audit.String())
			}
			for _, actor := range actors {
				if actor != tc.wantActor {
					t.Fatalf("%s actor_id = %q, want %q", tc.auditEvent, actor, tc.wantActor)
				}
			}
		})
	}
}

func TestRegisterRoutes_PortalBootstrapRequiresSession(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	reg, err := registry.NewTenantRegistry(dir)
	if err != nil {
		t.Fatalf("NewTenantRegistry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatalf("GenerateAccountID: %v", err)
	}
	if err := reg.CreateAccount(&registry.Account{
		ID:          accountID,
		Kind:        registry.AccountKindIndividual,
		DisplayName: "Hosted Account",
	}); err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}

	userID, err := registry.GenerateUserID()
	if err != nil {
		t.Fatalf("GenerateUserID: %v", err)
	}
	if err := reg.CreateUser(&registry.User{
		ID:    userID,
		Email: "owner@example.com",
	}); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if err := reg.CreateMembership(&registry.AccountMembership{
		AccountID: accountID,
		UserID:    userID,
		Role:      registry.MemberRoleOwner,
	}); err != nil {
		t.Fatalf("CreateMembership: %v", err)
	}

	magicSvc, err := cpauth.NewService(dir)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	t.Cleanup(magicSvc.Close)

	token, err := magicSvc.GenerateSessionToken(userID, "owner@example.com", cpauth.SessionTTL)
	if err != nil {
		t.Fatalf("GenerateSessionToken: %v", err)
	}

	mux := http.NewServeMux()
	RegisterRoutes(mux, &Deps{
		Config: &CPConfig{
			DataDir:             dir,
			AdminKey:            "test-admin-key",
			BaseURL:             "https://cloud.example.com",
			StripeWebhookSecret: "whsec_test",
		},
		Registry:   reg,
		MagicLinks: magicSvc,
		Version:    "test",
	})

	unauthReq := httptest.NewRequest(http.MethodGet, portal.PortalBootstrapPath, nil)
	unauthRec := httptest.NewRecorder()
	mux.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth status = %d, want %d (body=%q)", unauthRec.Code, http.StatusUnauthorized, unauthRec.Body.String())
	}

	authReq := httptest.NewRequest(http.MethodGet, portal.PortalBootstrapPath, nil)
	authReq.Header.Set("Authorization", "Bearer "+token)
	authRec := httptest.NewRecorder()
	mux.ServeHTTP(authRec, authReq)
	if authRec.Code != http.StatusOK {
		t.Fatalf("auth status = %d, want %d (body=%q)", authRec.Code, http.StatusOK, authRec.Body.String())
	}
	if !strings.Contains(authRec.Body.String(), "\"email\":\"owner@example.com\"") {
		t.Fatalf("expected bootstrap payload to include owner email, body=%q", authRec.Body.String())
	}
	if !strings.Contains(authRec.Body.String(), "\"id\":\""+accountID+"\"") {
		t.Fatalf("expected bootstrap payload to include account id, body=%q", authRec.Body.String())
	}

	if _, err := reg.RevokeUserSessions(userID); err != nil {
		t.Fatalf("RevokeUserSessions: %v", err)
	}

	revokedReq := httptest.NewRequest(http.MethodGet, portal.PortalBootstrapPath, nil)
	revokedReq.Header.Set("Authorization", "Bearer "+token)
	revokedRec := httptest.NewRecorder()
	mux.ServeHTTP(revokedRec, revokedReq)
	if revokedRec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked status = %d, want %d (body=%q)", revokedRec.Code, http.StatusUnauthorized, revokedRec.Body.String())
	}
}

func TestRegisterRoutes_PortalPageSessionModes(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	reg, err := registry.NewTenantRegistry(dir)
	if err != nil {
		t.Fatalf("NewTenantRegistry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatalf("GenerateAccountID: %v", err)
	}
	if err := reg.CreateAccount(&registry.Account{
		ID:          accountID,
		Kind:        registry.AccountKindMSP,
		DisplayName: "Acme MSP",
	}); err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}

	userID, err := registry.GenerateUserID()
	if err != nil {
		t.Fatalf("GenerateUserID: %v", err)
	}
	if err := reg.CreateUser(&registry.User{
		ID:    userID,
		Email: "owner@example.com",
	}); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if err := reg.CreateMembership(&registry.AccountMembership{
		AccountID: accountID,
		UserID:    userID,
		Role:      registry.MemberRoleOwner,
	}); err != nil {
		t.Fatalf("CreateMembership: %v", err)
	}

	magicSvc, err := cpauth.NewService(dir)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	t.Cleanup(magicSvc.Close)

	token, err := magicSvc.GenerateSessionToken(userID, "owner@example.com", cpauth.SessionTTL)
	if err != nil {
		t.Fatalf("GenerateSessionToken: %v", err)
	}

	mux := http.NewServeMux()
	RegisterRoutes(mux, &Deps{
		Config: &CPConfig{
			DataDir:             dir,
			AdminKey:            "test-admin-key",
			BaseURL:             "https://cloud.example.com",
			StripeWebhookSecret: "whsec_test",
		},
		Registry:   reg,
		MagicLinks: magicSvc,
		Version:    "test",
	})

	unauthReq := httptest.NewRequest(http.MethodGet, portal.PortalPagePath, nil)
	unauthRec := httptest.NewRecorder()
	mux.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusOK {
		t.Fatalf("unauth status = %d, want %d (body=%q)", unauthRec.Code, http.StatusOK, unauthRec.Body.String())
	}
	for _, needle := range []string{
		`id="portal-app-root"`,
		`"authenticated":false`,
		`"magic_link_request_path":"` + portal.PortalMagicLinkRequestPath + `"`,
		`"signup_path":""`,
		"Enter the commercial email address for your Pulse account.",
	} {
		if !strings.Contains(unauthRec.Body.String(), needle) {
			t.Fatalf("expected unauthenticated portal page to contain %q, body=%q", needle, unauthRec.Body.String())
		}
	}

	authReq := httptest.NewRequest(http.MethodGet, portal.PortalPagePath, nil)
	authReq.Header.Set("Authorization", "Bearer "+token)
	authRec := httptest.NewRecorder()
	mux.ServeHTTP(authRec, authReq)
	if authRec.Code != http.StatusOK {
		t.Fatalf("auth status = %d, want %d (body=%q)", authRec.Code, http.StatusOK, authRec.Body.String())
	}
	for _, needle := range []string{
		"Pulse Account",
		"Acme MSP",
		`id="pulse-account-bootstrap"`,
		`id="portal-app-root"`,
		`"authenticated":true`,
	} {
		if !strings.Contains(authRec.Body.String(), needle) {
			t.Fatalf("expected authenticated portal page to contain %q, body=%q", needle, authRec.Body.String())
		}
	}
}

// On a provider-hosted platform any member may see the plan, but buying,
// opening billing and refreshing the licence are owner or admin actions.
func TestRegisterRoutes_ProviderMSPPurchaseRoutesRequireOwnerOrAdmin(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	reg, err := registry.NewTenantRegistry(dir)
	if err != nil {
		t.Fatalf("NewTenantRegistry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })
	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatalf("GenerateAccountID: %v", err)
	}
	if err := reg.CreateAccount(&registry.Account{ID: accountID, Kind: registry.AccountKindMSP, DisplayName: "Acme MSP"}); err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	magicSvc, err := cpauth.NewService(dir)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	t.Cleanup(magicSvc.Close)
	sessionFor := func(email string, role registry.MemberRole) string {
		userID, err := registry.GenerateUserID()
		if err != nil {
			t.Fatalf("GenerateUserID: %v", err)
		}
		if err := reg.CreateUser(&registry.User{ID: userID, Email: email}); err != nil {
			t.Fatalf("CreateUser: %v", err)
		}
		if err := reg.CreateMembership(&registry.AccountMembership{AccountID: accountID, UserID: userID, Role: role}); err != nil {
			t.Fatalf("CreateMembership: %v", err)
		}
		token, err := magicSvc.GenerateSessionToken(userID, email, cpauth.SessionTTL)
		if err != nil {
			t.Fatalf("GenerateSessionToken: %v", err)
		}
		return token
	}
	owner := sessionFor("owner@example.com", registry.MemberRoleOwner)
	readOnly := sessionFor("viewer@example.com", registry.MemberRoleReadOnly)

	mux := http.NewServeMux()
	RegisterRoutes(mux, &Deps{
		Config: &CPConfig{
			DataDir:                dir,
			AdminKey:               "test-admin-key",
			BaseURL:                "https://msp.example.com",
			ControlPlaneMode:       ControlPlaneModeProviderHostedMSP,
			ProviderMSPPlanVersion: "msp_eval",
		},
		Registry:   reg,
		MagicLinks: magicSvc,
		Version:    "test",
	})
	call := func(method, path, token string) int {
		req := httptest.NewRequest(method, "/api/accounts/"+accountID+"/provider-msp/"+path, strings.NewReader(`{"plan_version":"msp_solo","billing_cycle":"monthly"}`))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec.Code
	}

	if got := call(http.MethodGet, "plan", ""); got != http.StatusUnauthorized {
		t.Fatalf("unauthenticated plan status = %d", got)
	}
	if got := call(http.MethodGet, "plan", readOnly); got != http.StatusOK {
		t.Fatalf("read-only member plan status = %d", got)
	}
	for _, path := range []string{"checkout", "billing-portal", "license/refresh"} {
		if got := call(http.MethodPost, path, readOnly); got != http.StatusForbidden {
			t.Errorf("read-only member %s status = %d, want 403", path, got)
		}
		// The owner reaches the handler, which answers unavailable because
		// this platform has no licence server to relay to.
		if got := call(http.MethodPost, path, owner); got != http.StatusServiceUnavailable {
			t.Errorf("owner %s status = %d, want 503 from the handler", path, got)
		}
	}
}

// End-to-end hosted sign-in flow for a newly invited teammate:
// owner invites unknown email -> invitee requests portal magic link ->
// magic-link verify accepts invitation and syncs existing workspace org.json ->
// portal workspace handoff and tenant-target magic-link handoff both admit the
// teammate at their exact mapped role without elevating to owner.
func TestRegisterRoutes_InvitedTeammateFullSignInAndWorkspaceHandoffFlow(t *testing.T) {
	dir := t.TempDir()
	reg, err := registry.NewTenantRegistry(dir)
	if err != nil {
		t.Fatalf("NewTenantRegistry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	accountID, err := registry.GenerateAccountID()
	if err != nil {
		t.Fatalf("GenerateAccountID: %v", err)
	}
	if err := reg.CreateAccount(&registry.Account{
		ID:          accountID,
		Kind:        registry.AccountKindMSP,
		DisplayName: "Acme MSP",
	}); err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	ownerID, err := registry.GenerateUserID()
	if err != nil {
		t.Fatalf("GenerateUserID: %v", err)
	}
	if err := reg.CreateUser(&registry.User{ID: ownerID, Email: "owner@msp.com"}); err != nil {
		t.Fatalf("CreateUser(owner): %v", err)
	}
	if err := reg.CreateMembership(&registry.AccountMembership{
		AccountID: accountID,
		UserID:    ownerID,
		Role:      registry.MemberRoleOwner,
	}); err != nil {
		t.Fatalf("CreateMembership(owner): %v", err)
	}

	const tenantID = "t-client-existing"
	if err := reg.Create(&registry.Tenant{
		ID:          tenantID,
		AccountID:   accountID,
		Email:       "owner@msp.com",
		DisplayName: "Existing Client",
		State:       registry.TenantStateActive,
	}); err != nil {
		t.Fatalf("Create tenant: %v", err)
	}

	cfg := &CPConfig{
		DataDir:             dir,
		AdminKey:            "test-admin-key",
		BaseURL:             "https://cloud.example.com",
		EmailFrom:           "noreply@pulserelay.pro",
		StripeWebhookSecret: "whsec_test",
	}

	// Seed the existing workspace org.json (owner only) and both handoff keys.
	tenantDataDir := filepath.Join(cfg.TenantsDir(), tenantID)
	orgDir := filepath.Join(tenantDataDir, "orgs", tenantID)
	if err := os.MkdirAll(filepath.Join(tenantDataDir, "secrets"), 0o700); err != nil {
		t.Fatalf("MkdirAll tenant secrets: %v", err)
	}
	if err := os.MkdirAll(orgDir, 0o700); err != nil {
		t.Fatalf("MkdirAll org dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(orgDir, ".encryption.key"), []byte("MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="), 0o600); err != nil {
		t.Fatalf("write org .encryption.key: %v", err)
	}
	jwtKey := []byte("0123456789abcdef0123456789abcdef")
	if err := os.WriteFile(filepath.Join(tenantDataDir, "secrets", "handoff.key"), jwtKey, 0o600); err != nil {
		t.Fatalf("write secrets/handoff.key: %v", err)
	}
	hmacKey, err := cloudauth.GenerateHandoffKey()
	if err != nil {
		t.Fatalf("GenerateHandoffKey: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tenantDataDir, cloudauth.HandoffKeyFile), hmacKey, 0o600); err != nil {
		t.Fatalf("write .cloud_handoff_key: %v", err)
	}
	mtp := config.NewMultiTenantPersistence(tenantDataDir)
	if err := mtp.SaveOrganization(&models.Organization{
		ID:          tenantID,
		DisplayName: "Existing Client",
		Status:      models.OrgStatusActive,
		CreatedAt:   time.Now().UTC(),
		OwnerUserID: ownerID,
		OwnerEmail:  "owner@msp.com",
		Members: []models.OrganizationMember{
			{UserID: ownerID, Email: "owner@msp.com", Role: models.OrgRoleOwner, AddedAt: time.Now().UTC(), AddedBy: ownerID},
		},
	}); err != nil {
		t.Fatalf("SaveOrganization: %v", err)
	}

	magicSvc, err := cpauth.NewService(dir)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	t.Cleanup(magicSvc.Close)

	emailSender := &captureEmailSender{}
	mux := http.NewServeMux()
	RegisterRoutes(mux, &Deps{
		Config:      cfg,
		Registry:    reg,
		MagicLinks:  magicSvc,
		EmailSender: emailSender,
		Version:     "test",
	})

	ownerSession, err := magicSvc.GenerateSessionToken(ownerID, "owner@msp.com", cpauth.SessionTTL)
	if err != nil {
		t.Fatalf("GenerateSessionToken(owner): %v", err)
	}

	// 1. Owner invites brand-new teammate as tech.
	inviteReq := httptest.NewRequest(http.MethodPost, "/api/accounts/"+accountID+"/members", strings.NewReader(`{"email":"tech@msp.com","role":"tech"}`))
	inviteReq.Header.Set("Authorization", "Bearer "+ownerSession)
	inviteReq.Header.Set("Content-Type", "application/json")
	inviteRec := httptest.NewRecorder()
	mux.ServeHTTP(inviteRec, inviteReq)
	if inviteRec.Code != http.StatusAccepted {
		t.Fatalf("invite status=%d, want 202 body=%q", inviteRec.Code, inviteRec.Body.String())
	}

	// 2. Invitee requests a portal sign-in link from /portal.
	magicReq := httptest.NewRequest(http.MethodPost, "/api/public/magic-link/request", strings.NewReader(`{"email":"tech@msp.com","target":"portal"}`))
	magicReq.Header.Set("Content-Type", "application/json")
	magicRec := httptest.NewRecorder()
	mux.ServeHTTP(magicRec, magicReq)
	if magicRec.Code != http.StatusOK {
		t.Fatalf("magic-link request status=%d, want 200 body=%q", magicRec.Code, magicRec.Body.String())
	}
	if emailSender.calls != 1 {
		t.Fatalf("emailSender.calls=%d, want 1 for pending invitee", emailSender.calls)
	}
	verifyURLMatch := regexp.MustCompile(`https://cloud\.example\.com/auth/magic-link/verify\?token=[^\s"]+`).FindString(emailSender.msg.Text)
	if verifyURLMatch == "" {
		t.Fatalf("magic-link email missing verify URL: %q", emailSender.msg.Text)
	}
	parsedVerify, err := url.Parse(verifyURLMatch)
	if err != nil {
		t.Fatalf("parse verify URL: %v", err)
	}

	// 3. Invitee clicks the portal magic link: accepts invite and syncs workspace org.json.
	verifyRec := httptest.NewRecorder()
	mux.ServeHTTP(verifyRec, httptest.NewRequest(http.MethodGet, parsedVerify.RequestURI(), nil))
	if verifyRec.Code != http.StatusTemporaryRedirect || verifyRec.Header().Get("Location") != portal.PortalPagePath {
		t.Fatalf("verify status=%d location=%q, want 307 %s body=%q", verifyRec.Code, verifyRec.Header().Get("Location"), portal.PortalPagePath, verifyRec.Body.String())
	}
	var sessionCookie *http.Cookie
	for _, c := range verifyRec.Result().Cookies() {
		if c.Name == cpauth.SessionCookieName {
			sessionCookie = c
			break
		}
	}
	if sessionCookie == nil || sessionCookie.Value == "" {
		t.Fatalf("missing %s cookie after magic-link verify", cpauth.SessionCookieName)
	}

	techUser, err := reg.GetUserByEmail("tech@msp.com")
	if err != nil || techUser == nil {
		t.Fatalf("GetUserByEmail(tech): (%+v, %v)", techUser, err)
	}
	org, err := mtp.LoadOrganizationStrict(tenantID)
	if err != nil {
		t.Fatalf("LoadOrganizationStrict: %v", err)
	}
	if got := org.GetMemberRoleForPrincipal(techUser.ID, "tech@msp.com"); got != models.OrgRoleEditor {
		t.Fatalf("synced workspace org role = %q, want %q", got, models.OrgRoleEditor)
	}

	// 4. Invitee opens the existing workspace via portal handoff -> tenant accepts at member role.
	handoffReq := httptest.NewRequest(http.MethodPost, "/api/accounts/"+accountID+"/tenants/"+tenantID+"/handoff", nil)
	handoffReq.Host = "cloud.example.com"
	handoffReq.AddCookie(sessionCookie)
	handoffRec := httptest.NewRecorder()
	mux.ServeHTTP(handoffRec, handoffReq)
	if handoffRec.Code != http.StatusOK {
		t.Fatalf("portal handoff status=%d, want 200 body=%q", handoffRec.Code, handoffRec.Body.String())
	}
	tokenMatch := regexp.MustCompile(`name="token" value="([^"]+)"`).FindStringSubmatch(handoffRec.Body.String())
	if len(tokenMatch) != 2 {
		t.Fatalf("handoff HTML missing token input: %q", handoffRec.Body.String())
	}

	t.Setenv("PULSE_HOSTED_MODE", "true")
	exchangeBody := url.Values{"token": {tokenMatch[1]}}.Encode()
	exchangeReq := httptest.NewRequest(http.MethodPost, "/api/cloud/handoff/exchange?format=json", strings.NewReader(exchangeBody))
	exchangeReq.Host = tenantID + ".cloud.example.com"
	exchangeReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	exchangeReq.Header.Set("Accept", "application/json")
	exchangeRec := httptest.NewRecorder()
	api.HandleHandoffExchange(tenantDataDir)(exchangeRec, exchangeReq)
	if exchangeRec.Code != http.StatusOK {
		t.Fatalf("tenant handoff exchange status=%d, want 200 body=%q", exchangeRec.Code, exchangeRec.Body.String())
	}
	var exchangeResp struct {
		OK     bool   `json:"ok"`
		UserID string `json:"user_id"`
		Role   string `json:"role"`
	}
	if err := json.Unmarshal(exchangeRec.Body.Bytes(), &exchangeResp); err != nil {
		t.Fatalf("decode exchange response: %v", err)
	}
	if !exchangeResp.OK || exchangeResp.UserID != techUser.ID || exchangeResp.Role != string(models.OrgRoleEditor) {
		t.Fatalf("exchange response = %+v, want ok=true user_id=%q role=%q", exchangeResp, techUser.ID, models.OrgRoleEditor)
	}

	// 5. Tenant-target magic link for the same tech member carries role=tech and succeeds on /auth/cloud-handoff.
	tenantToken, err := magicSvc.GenerateToken("tech@msp.com", tenantID)
	if err != nil {
		t.Fatalf("GenerateToken(tech): %v", err)
	}
	tenantVerifyRec := httptest.NewRecorder()
	mux.ServeHTTP(tenantVerifyRec, httptest.NewRequest(http.MethodGet, "/auth/magic-link/verify?token="+tenantToken, nil))
	if tenantVerifyRec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("tenant verify status=%d, want 307 body=%q", tenantVerifyRec.Code, tenantVerifyRec.Body.String())
	}
	handoffRedirect, err := url.Parse(tenantVerifyRec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse tenant handoff redirect: %v", err)
	}
	tenantHandoffRec := httptest.NewRecorder()
	api.HandleCloudHandoff(tenantDataDir)(tenantHandoffRec, httptest.NewRequest(http.MethodGet, handoffRedirect.RequestURI(), nil))
	if tenantHandoffRec.Code != http.StatusTemporaryRedirect || tenantHandoffRec.Header().Get("Location") != "/" {
		t.Fatalf("tenant /auth/cloud-handoff status=%d location=%q, want 307 /", tenantHandoffRec.Code, tenantHandoffRec.Header().Get("Location"))
	}
}
