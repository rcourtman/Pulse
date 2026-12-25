package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
	internalauth "github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	"github.com/stretchr/testify/require"
)

func roleCheckProxyConfig() *config.Config {
	return &config.Config{
		AuthUser:            "local-admin",
		ProxyAuthSecret:     "proxy-secret",
		ProxyAuthUserHeader: "X-Remote-User",
		ProxyAuthRoleHeader: "X-Remote-Roles",
		ProxyAuthAdminRole:  "admin",
	}
}

func setProxyIdentity(req *http.Request, user, role string) {
	req.Header.Set("X-Proxy-Secret", "proxy-secret")
	req.Header.Set("X-Remote-User", user)
	req.Header.Set("X-Remote-Roles", role)
}

func TestAdminChecksTreatLimitedProxyUsersLikeSessions(t *testing.T) {
	InitSessionStore(t.TempDir())
	previous := internalauth.GetManager()
	manager, err := internalauth.NewFileManager(t.TempDir())
	require.NoError(t, err)
	internalauth.SetManager(manager)
	t.Cleanup(func() { internalauth.SetManager(previous) })
	require.NoError(t, manager.UpdateUserRoles("granted", []string{internalauth.RoleAdmin}))

	noRoleHeader := roleCheckProxyConfig()
	noRoleHeader.ProxyAuthRoleHeader = ""
	token := newTokenRecord(t, "role-check-token-123.12345678", []string{config.ScopeSettingsRead}, nil)
	org := &models.Organization{ID: "org-a", OwnerUserID: "owner"}
	InitSessionStore(t.TempDir())
	GetSessionStore().CreateSession("role-check-admin-session", time.Hour, "agent", "127.0.0.1", "local-admin")

	for _, tc := range []struct {
		name      string
		cfg       *config.Config
		prepare   func(*http.Request) *http.Request
		admin     bool
		orgMember bool
	}{
		{"viewer", roleCheckProxyConfig(), func(r *http.Request) *http.Request { setProxyIdentity(r, "viewer", "viewer"); return r }, false, false},
		{"viewer named like the local admin", roleCheckProxyConfig(), func(r *http.Request) *http.Request { setProxyIdentity(r, "local-admin", "viewer"); return r }, false, false},
		{"viewer with an administrator's session cookie", roleCheckProxyConfig(), func(r *http.Request) *http.Request {
			setProxyIdentity(r, "viewer", "viewer")
			r.AddCookie(&http.Cookie{Name: cookieNameSession, Value: "role-check-admin-session"})
			return r
		}, false, false},
		{"viewer when the organization config is missing", nil, func(r *http.Request) *http.Request { return attachProxyPrincipal(r, "viewer", false) }, false, false},
		{"organization owner", roleCheckProxyConfig(), func(r *http.Request) *http.Request {
			setProxyIdentity(r, "owner", "viewer")
			return r.WithContext(context.WithValue(r.Context(), OrgContextKey, org))
		}, false, true},
		{"RBAC administrator", roleCheckProxyConfig(), func(r *http.Request) *http.Request { setProxyIdentity(r, "granted", "viewer"); return r }, true, true},
		{"proxy admin", roleCheckProxyConfig(), func(r *http.Request) *http.Request { setProxyIdentity(r, "boss", "admin"); return r }, true, true},
		{"no role header configured", noRoleHeader, func(r *http.Request) *http.Request { setProxyIdentity(r, "anyone", ""); return r }, true, true},
		{"API token", roleCheckProxyConfig(), func(r *http.Request) *http.Request {
			setProxyIdentity(r, "viewer", "viewer")
			attachAPITokenRecord(r, &token)
			return r
		}, true, true},
		{"wrong proxy secret, judged elsewhere", roleCheckProxyConfig(), func(r *http.Request) *http.Request {
			setProxyIdentity(r, "viewer", "viewer")
			r.Header.Set("X-Proxy-Secret", "wrong")
			return r
		}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := func() *http.Request {
				return tc.prepare(httptest.NewRequest(http.MethodGet, "/api/security/tokens", nil))
			}
			rec := httptest.NewRecorder()
			require.Equal(t, tc.admin, ensureAdminSession(tc.cfg, rec, request()))
			if !tc.admin {
				require.Equal(t, http.StatusForbidden, rec.Code)
			}
			require.Equal(t, tc.admin, ensureSettingsReadScope(tc.cfg, httptest.NewRecorder(), request()))
			require.Equal(t, tc.admin, requestCarriesInstanceAuthority(tc.cfg, request()))
			require.Equal(t, tc.orgMember, ensureOrgAdminSession(tc.cfg, httptest.NewRecorder(), request()))
		})
	}
}

// Every one of these is open to a signed-in user until the handler's own
// administrator check, so scopes alone did not limit people.
func TestSignedInViewersAreRefusedPatrolSettings(t *testing.T) {
	InitSessionStore(t.TempDir())
	cfg := newTestConfigWithTokens(t)
	proxy := roleCheckProxyConfig()
	cfg.AuthUser, cfg.AuthPass = "admin", "hash"
	cfg.ProxyAuthSecret, cfg.ProxyAuthUserHeader = proxy.ProxyAuthSecret, proxy.ProxyAuthUserHeader
	cfg.ProxyAuthRoleHeader, cfg.ProxyAuthAdminRole = proxy.ProxyAuthRoleHeader, proxy.ProxyAuthAdminRole
	router := newTestRouter(t, cfg, nil, nil, nil, nil, "1.0.0")

	as := func(who, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if user, ok := strings.CutPrefix(who, "proxy:"); ok {
			setProxyIdentity(req, user, user)
		} else {
			session := "patrol-settings-" + who
			GetSessionStore().CreateSession(session, time.Hour, "agent", "127.0.0.1", who)
			req.AddCookie(&http.Cookie{Name: cookieNameSession, Value: session})
			req.Header.Set("X-CSRF-Token", generateCSRFToken(session))
		}
		rec := httptest.NewRecorder()
		router.Handler().ServeHTTP(rec, req)
		return rec
	}
	for _, op := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/ai/patrol/app?resource_id=x", ""},
		{http.MethodPut, "/api/ai/patrol/app", `{"resource_id":"x","app":"radarr","url":"http://192.0.2.1","secret":"s"}`},
		{http.MethodDelete, "/api/ai/patrol/app?resource_id=x", ""},
		{http.MethodGet, "/api/ai/patrol/cost-preview", ""},
		{http.MethodGet, "/api/ai/patrol/model-guidance", ""},
	} {
		for _, who := range []string{"viewer", "proxy:viewer"} {
			rec := as(who, op.method, op.path, op.body)
			require.Equal(t, http.StatusForbidden, rec.Code, "%s %s as %s: %s", op.method, op.path, who, rec.Body.String())
		}
		if op.method == http.MethodGet {
			for _, who := range []string{"admin", "proxy:admin"} {
				rec := as(who, op.method, op.path, op.body)
				require.NotContains(t, []int{http.StatusUnauthorized, http.StatusForbidden}, rec.Code, "%s as %s: %s", op.path, who, rec.Body.String())
			}
		}
	}
}

func expiringTokenRouter(t *testing.T, caller config.APITokenRecord, others ...config.APITokenRecord) (*Router, func(method, path, body string) *httptest.ResponseRecorder) {
	t.Helper()
	cfg := newTestConfigWithTokens(t, append([]config.APITokenRecord{caller}, others...)...)
	router := newTestRouter(t, cfg, nil, nil, nil, nil, "1.0.0")
	return router, func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-API-Token", tokenCheckCaller)
		rec := httptest.NewRecorder()
		router.Handler().ServeHTTP(rec, req)
		return rec
	}
}

const tokenCheckCaller = "token-check-caller-123.12345678"

func TestExpiringTokenCannotIssueLongerLivedTokens(t *testing.T) {
	caller := newTokenRecord(t, tokenCheckCaller, []string{config.ScopeWildcard}, nil)
	deadline := time.Now().UTC().Add(2 * time.Hour)
	caller.ExpiresAt = &deadline
	lasting := newTokenRecord(t, "token-check-lasting-123.12345678", []string{config.ScopeAgentReport}, nil)
	router, call := expiringTokenRouter(t, caller, lasting)

	var created struct {
		Record apiTokenDTO `json:"record"`
	}
	for _, tc := range []struct {
		body string
		want time.Time
	}{
		{`{"name":"a","scopes":["monitoring:read"]}`, deadline},
		{`{"name":"b","scopes":["monitoring:read"],"expiresIn":"720h"}`, deadline},
		{`{"name":"c","scopes":["monitoring:read"],"expiresIn":"1h"}`, time.Now().Add(time.Hour)},
	} {
		rec := call(http.MethodPost, "/api/security/tokens", tc.body)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		created.Record = apiTokenDTO{}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
		require.NotNil(t, created.Record.ExpiresAt, tc.body)
		require.WithinDuration(t, tc.want, *created.Record.ExpiresAt, 10*time.Second)
	}

	path := "/api/security/tokens/" + lasting.ID
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, path + "/rotate", ""},
		{http.MethodPatch, path, `{"scopes":["*"]}`},
		{http.MethodPatch, path, `{"scopes":["agent:report","settings:write"]}`},
		{http.MethodPost, "/api/security/regenerate-token", ""},
		{http.MethodPost, "/api/security/quick-setup", `{"username":"admin","password":"StrongPass!1234","apiToken":"` + strings.Repeat("ab", 24) + `","force":true}`},
	} {
		if strings.HasSuffix(tc.path, "quick-setup") {
			router.config.AuthUser, router.config.AuthPass = "admin", "hash"
		}
		rec := call(tc.method, tc.path, tc.body)
		require.Equal(t, http.StatusForbidden, rec.Code, "%s %s: %s", tc.method, tc.path, rec.Body.String())
	}
	// A rename keeps the token's authority and lifetime, and rotating a token
	// that ends no later than the caller extends nothing.
	require.Equal(t, http.StatusOK, call(http.MethodPatch, path, `{"name":"renamed"}`).Code)
	require.Equal(t, http.StatusOK, call(http.MethodPost, "/api/security/tokens/"+created.Record.ID+"/rotate", "").Code)

	for i := range router.config.APITokens {
		if router.config.APITokens[i].ID == lasting.ID {
			require.Equal(t, []string{config.ScopeAgentReport}, router.config.APITokens[i].Scopes)
			require.Nil(t, router.config.APITokens[i].ExpiresAt)
			return
		}
	}
	t.Fatal("lasting token is gone")
}

// The agent outlives the token that asked for its install command.
func TestExpiringTokenStillIssuesLastingAgentInstallToken(t *testing.T) {
	caller := newTokenRecord(t, tokenCheckCaller, []string{config.ScopeSettingsWrite}, nil)
	deadline := time.Now().UTC().Add(time.Hour)
	caller.ExpiresAt = &deadline
	router, call := expiringTokenRouter(t, caller)

	rec := call(http.MethodPost, "/api/agent-install-command", `{"type":"host","name":"install"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	for i := range router.config.APITokens {
		if router.config.APITokens[i].Name == "install" {
			require.Nil(t, router.config.APITokens[i].ExpiresAt)
			return
		}
	}
	t.Fatal("install token was not saved")
}

// The repair command replaces a live agent, so its token names that agent.
func TestAgentInstallTokenNamesTheAgentItRepairs(t *testing.T) {
	caller := newTokenRecord(t, tokenCheckCaller, []string{config.ScopeSettingsWrite}, nil)
	router, call := expiringTokenRouter(t, caller)

	for _, body := range []string{
		`{"type":"pve","repairAgentId":"agent-1"}`,
		`{"type":"host","repairAgentId":"` + strings.Repeat("a", 257) + `"}`,
	} {
		rec := call(http.MethodPost, "/api/agent-install-command", body)
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	}
	require.Len(t, router.config.APITokens, 1)

	for name, body := range map[string]string{
		"repair":  `{"type":"host","name":"repair","repairAgentId":" agent-1 "}`,
		"install": `{"type":"host","name":"install"}`,
	} {
		rec := call(http.MethodPost, "/api/agent-install-command", body)
		require.Equal(t, http.StatusOK, rec.Code, name+": "+rec.Body.String())
	}
	require.Len(t, router.config.APITokens, 3)
	for _, record := range router.config.APITokens {
		repairs, named := record.Metadata["repair_agent_id"]
		require.Equal(t, record.Name == "repair", named, record.Name)
		if named {
			require.Equal(t, "agent-1", repairs)
		}
	}
}

func TestLimitedTokenCannotRenameStrongerToken(t *testing.T) {
	caller := newTokenRecord(t, tokenCheckCaller, []string{config.ScopeSettingsWrite}, nil)
	stronger := newTokenRecord(t, "token-check-stronger-123.12345678", []string{config.ScopeSettingsWrite, config.ScopeAgentExec}, nil)
	equal := newTokenRecord(t, "token-check-equal-123.12345678", []string{config.ScopeSettingsWrite}, nil)
	router, call := expiringTokenRouter(t, caller, stronger, equal)

	rec := call(http.MethodPatch, "/api/security/tokens/"+stronger.ID, `{"name":"harmless"}`)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	rec = call(http.MethodPatch, "/api/security/tokens/"+equal.ID, `{"name":"renamed"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	for i := range router.config.APITokens {
		require.NotEqual(t, "harmless", router.config.APITokens[i].Name)
	}
}

func TestDockerCommandAckNeedsTheHostsOwnToken(t *testing.T) {
	report := func(id string) agentsdocker.Report {
		return agentsdocker.Report{
			Agent:     agentsdocker.AgentInfo{ID: id, Version: "1.0.0", IntervalSeconds: 30},
			Host:      agentsdocker.HostInfo{Hostname: "host-" + id, MachineID: "machine-" + id, UptimeSeconds: 60},
			Timestamp: time.Now().UTC(),
		}
	}
	own := newTokenRecord(t, "docker-ack-own-123.12345678", []string{config.ScopeDockerReport}, nil)
	other := newTokenRecord(t, "docker-ack-other-123.12345678", []string{config.ScopeDockerReport}, nil)

	for _, tc := range []struct {
		name     string
		recorded *config.APITokenRecord
		caller   *config.APITokenRecord
		status   int
	}{
		{"another agent's token", &own, &other, http.StatusForbidden},
		{"the host's token", &own, &own, http.StatusOK},
		{"host without a recorded token", nil, &other, http.StatusOK},
		{"signed-in administrator", &own, nil, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler, monitor := newDockerAgentHandlers(t, nil)
			host, err := monitor.ApplyDockerReport(report("target"), tc.recorded)
			require.NoError(t, err)
			_, err = monitor.ApplyDockerReport(report("peer"), &other)
			require.NoError(t, err)
			command, err := monitor.QueueDockerHostStop(host.ID)
			require.NoError(t, err)

			req := httptest.NewRequest(http.MethodPost, "/api/agents/docker/commands/"+command.ID+"/ack",
				strings.NewReader(`{"agentId":"`+host.ID+`","status":"completed"}`))
			if tc.caller != nil {
				attachAPITokenRecord(req, tc.caller)
			}
			rec := httptest.NewRecorder()
			handler.HandleCommandAck(rec, req)
			require.Equal(t, tc.status, rec.Code, rec.Body.String())

			status, found := monitor.GetDockerCommandStatus(command.ID)
			if tc.status == http.StatusForbidden {
				require.True(t, found)
				require.Equal(t, monitoring.DockerCommandStatusQueued, status.Status)
				_, stillThere := monitor.GetDockerHost(host.ID)
				require.True(t, stillThere)
			}
		})
	}
}

// A provider an expiring token set up would keep signing administrators in.
func TestExpiringTokenCannotChangeSSOProviders(t *testing.T) {
	caller := newTokenRecord(t, tokenCheckCaller, []string{config.ScopeWildcard}, nil)
	deadline := time.Now().UTC().Add(2 * time.Hour)
	caller.ExpiresAt = &deadline
	_, call := expiringTokenRouter(t, caller)
	for _, op := range []struct{ method, path string }{
		{http.MethodPost, "/api/security/sso/providers"},
		{http.MethodPut, "/api/security/sso/providers/x"},
		{http.MethodDelete, "/api/security/sso/providers/x"},
	} {
		rec := call(op.method, op.path, `{"name":"x","type":"oidc"}`)
		require.Equal(t, http.StatusForbidden, rec.Code, "%s: %s", op.method, rec.Body.String())
		require.Contains(t, rec.Body.String(), "no expiry")
	}
}
