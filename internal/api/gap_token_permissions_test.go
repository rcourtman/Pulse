package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func gapToken(t *testing.T, raw string, scopes ...string) config.APITokenRecord {
	t.Helper()
	record, err := config.NewAPITokenRecord(raw, raw, scopes)
	if err != nil {
		t.Fatalf("NewAPITokenRecord: %v", err)
	}
	return *record
}

// gapTokenRouter serves the real route table with the given saved tokens.
func gapTokenRouter(t *testing.T, tokens ...config.APITokenRecord) (*Router, *config.ConfigPersistence) {
	t.Helper()
	// Paid features on, so a route answers for the scope and not the licence.
	t.Setenv("PULSE_DEV", "true")
	dir := t.TempDir()
	persistence := config.NewConfigPersistence(dir)
	if err := persistence.SaveAPITokens(tokens); err != nil {
		t.Fatalf("SaveAPITokens: %v", err)
	}
	return newTestRouter(t, &config.Config{DataPath: dir, ConfigPath: dir, APITokens: tokens}, nil, nil, nil, nil, "1.0.0"), persistence
}

// gapClient numbers requests so each comes from its own address and the
// per-address rate limits never answer first.
var gapClient atomic.Uint32

func gapTokenRequest(router *Router, raw, method, path, body string) *httptest.ResponseRecorder {
	// The deadline ends a stream that should have been refused.
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	req := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx)
	n := gapClient.Add(1)
	req.RemoteAddr = fmt.Sprintf("10.%d.%d.%d:4000", byte(n>>16), byte(n>>8), byte(n))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Token", raw)
	rec := httptest.NewRecorder()
	router.Handler().ServeHTTP(rec, req)
	return rec
}

// gapRegisteredRoutes reads every literal route the package registers, so a new
// route is covered without being added to a list.
func gapRegisteredRoutes(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	pattern := regexp.MustCompile(`HandleFunc\(\s*"([^"]+)"`)
	var routes []string
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range pattern.FindAllSubmatch(source, -1) {
			routes = append(routes, string(match[1]))
		}
	}
	slices.Sort(routes)
	routes = slices.Compact(routes)
	if len(routes) < 300 {
		t.Fatalf("found only %d routes; the scan no longer matches how routes are registered", len(routes))
	}
	return routes
}

// gapPublicRoutes answer without any credential, or check their own.
var gapPublicRoutes = []string{
	"/api/health", "/api/version", "/api/server/info", "/api/login", "/api/logout",
	"/api/agent/capabilities", "/api/agent/version", "/api/agent/ws", "/api/agent/proxmox-proxy/ws",
	"/api/security/status", "/api/security/validate-bootstrap-token", "/api/security/quick-setup", "/api/security/recovery",
	"/api/public/signup", "/api/public/magic-link/request", "/api/public/magic-link/verify",
	"/api/cloud/handoff/exchange", "/auth/cloud-handoff", "/auth/license-purchase-activate", "/api/webhooks/stripe", "/api/ai/oauth/callback",
	"/api/setup-script", "/api/config/export", "/api/config/import", "/api/auto-register", "/api/auto-unregister",
	"/install.sh", "/install.ps1", "/download/pulse-agent", "/download/pulse-agent-helper", "/download/pulse-agent-runner",
	// A page shell without data; it calls the guarded API itself.
	"/simple-stats",
}

// gapSweepRoutes sends every method in methods to every route and reports each
// answer that is not a refusal.
func gapSweepRoutes(t *testing.T, router *Router, raw string, methods, exempt []string) {
	t.Helper()
	fill := strings.NewReplacer("{provider}", "openai", "{id}", "x", "{userId}", "x", "{shareId}", "x", "{reportId}", "x")
	refused := 0
	for _, route := range gapRegisteredRoutes(t) {
		if slices.Contains(gapPublicRoutes, route) || slices.Contains(exempt, route) {
			continue
		}
		path, tryMethods := route, methods
		if method, rest, ok := strings.Cut(route, " "); ok {
			if !slices.Contains(methods, method) {
				continue
			}
			path, tryMethods = rest, []string{method}
		}
		path = fill.Replace(path)
		if strings.HasSuffix(path, "/") {
			path += "x"
		}
		for _, method := range tryMethods {
			switch code := gapTokenRequest(router, raw, method, path, "{}").Code; code {
			case http.StatusForbidden, http.StatusUnauthorized:
				refused++
			case http.StatusNotFound, http.StatusMethodNotAllowed:
			default:
				t.Errorf("%s %s answered %d; the token has no scope for it", method, path, code)
			}
		}
	}
	if refused < 300 {
		t.Errorf("only %d requests were refused for the token's authority; the sweep is not reaching the routes", refused)
	}
}

// Guards: a route is added or changed without a scope check, so a token made
// for one cluster agent can read or change anything through it.
func TestAgentOnlyTokenIsRefusedByEveryOtherRoute(t *testing.T) {
	const raw = "gap-cluster-agent-token.12345678"
	router, _ := gapTokenRouter(t, gapToken(t, raw, config.ScopeKubernetesReport))
	gapSweepRoutes(t, router, raw, []string{http.MethodGet, http.MethodPost, http.MethodDelete}, []string{
		"/api/agents/kubernetes/report", // the one thing this token is for
		// Plan and feature flags, readable by any signed-in caller.
		"/api/license/features", "GET /api/license/commercial-posture",
		"GET /api/license/entitlements", "GET /api/license/runtime-capabilities",
	})
}

// Guards: a read-only token handed to a dashboard or script can change
// settings, run actions or delete data.
func TestReadOnlyTokenCannotWriteThroughAnyRoute(t *testing.T) {
	const raw = "gap-read-only-token.12345678"
	router, _ := gapTokenRouter(t, gapToken(t, raw,
		config.ScopeMonitoringRead, config.ScopeSettingsRead, config.ScopeAuditRead, config.ScopeAgentConfigRead))
	gapSweepRoutes(t, router, raw, []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}, []string{
		// Reads that ignore the method or take their query as a body.
		"/api/diagnostics", "/api/logs/download", "/api/logs/stream", "/api/availability-history",
		"/api/admin/reports/generate", "/api/admin/reports/generate-multi",
		"/api/security/sso/providers/metadata/preview", "POST /api/onboarding/validate",
		"POST /api/license/monitored-system-ledger/explain", "POST /api/license/monitored-system-ledger/preview",
		"/debug/pprof", "/debug/pprof/", "/debug/pprof/cmdline", "/debug/pprof/profile", "/debug/pprof/symbol", "/debug/pprof/trace",
		"/ws",
		// Usage counters recorded for whoever is viewing.
		"POST /api/agent/workflow-prompt-activity", "POST /api/usage/workload-history",
		"POST /api/usage/infrastructure-map", "POST /api/usage/summary",
	})
}

// Guards: after an administrator rotates or narrows a token, the old secret or
// the old scopes keep working, now or once Pulse has restarted.
func TestRotatedAndNarrowedTokensLoseTheirOldAuthorityAtOnce(t *testing.T) {
	const adminRaw, raw = "gap-admin-token.12345678", "gap-leaked-token.12345678"
	const readRoute = "/api/security/tokens" // needs settings:read
	expires := time.Now().UTC().Add(time.Hour)
	target := gapToken(t, raw, config.ScopeSettingsRead)
	target.ExpiresAt = &expires
	router, persistence := gapTokenRouter(t, gapToken(t, adminRaw, config.ScopeWildcard), target)
	tokenPath := "/api/security/tokens/"

	expect := func(when, secret string, want int) {
		t.Helper()
		if code := gapTokenRequest(router, secret, http.MethodGet, readRoute, "").Code; code != want {
			t.Errorf("%s: status = %d, want %d", when, code, want)
		}
	}
	expect("before the rotation", raw, http.StatusOK)

	rec := gapTokenRequest(router, adminRaw, http.MethodPost, tokenPath+target.ID+"/rotate", "")
	var rotated struct {
		Token  string      `json:"token"`
		Record apiTokenDTO `json:"record"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rotated); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("rotate: status %d, %v", rec.Code, err)
	}
	expect("old secret after the rotation", raw, http.StatusUnauthorized)
	expect("new secret after the rotation", rotated.Token, http.StatusOK)

	saved := func() *config.Config {
		t.Helper()
		tokens, err := persistence.LoadAPITokens()
		if err != nil {
			t.Fatalf("LoadAPITokens: %v", err)
		}
		return &config.Config{APITokens: tokens}
	}
	if _, ok := saved().ValidateAPIToken(raw); ok {
		t.Error("the old secret is valid again after a restart")
	}
	if record, ok := saved().ValidateAPIToken(rotated.Token); !ok {
		t.Error("the new secret does not survive a restart")
	} else if record.ExpiresAt == nil || !record.ExpiresAt.Equal(expires) {
		t.Errorf("expiry after the rotation = %v, want %v", record.ExpiresAt, expires)
	}

	rec = gapTokenRequest(router, adminRaw, http.MethodPatch, tokenPath+rotated.Record.ID, `{"scopes":["monitoring:read"]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("narrow scopes: status %d", rec.Code)
	}
	expect("narrowed token", rotated.Token, http.StatusForbidden)
	if record, ok := saved().ValidateAPIToken(rotated.Token); !ok || record.HasScope(config.ScopeSettingsRead) {
		t.Error("the removed scope is back after a restart")
	}
}

// Guards: a rotation that could not be saved kills the working secret, or hands
// out a new one that stops working at the next restart.
func TestFailedRotationKeepsTheWorkingSecret(t *testing.T) {
	const adminRaw, raw = "gap-admin-token.12345678", "gap-agent-token.12345678"
	target := gapToken(t, raw, config.ScopeSettingsRead)
	router, _ := gapTokenRouter(t, gapToken(t, adminRaw, config.ScopeWildcard), target)

	// A directory in the token file's place refuses the save for root too.
	tokensPath := filepath.Join(router.config.DataPath, "api_tokens.json")
	if err := os.Remove(tokensPath); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tokensPath, "blocked"), 0o700); err != nil {
		t.Fatal(err)
	}

	rec := gapTokenRequest(router, adminRaw, http.MethodPost, "/api/security/tokens/"+target.ID+"/rotate", "")
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("rotate: status = %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), `"token"`) {
		t.Error("a secret that was never saved was handed out")
	}
	if code := gapTokenRequest(router, raw, http.MethodGet, "/api/security/tokens", "").Code; code != http.StatusOK {
		t.Errorf("the working secret answers %d after the failed rotation", code)
	}
}

const gapProxyRaw = "gap-proxmox-proxy-token.12345678"

func gapProxyRouter(t *testing.T, change func(*config.APITokenRecord), others ...config.APITokenRecord) *Router {
	t.Helper()
	record := gapToken(t, gapProxyRaw, config.ScopeAgentReport)
	record.OrgID = "org-a"
	record.Metadata = map[string]string{"bound_agent_id": "agent-a", "bound_hostname": "pve1.example"}
	if change != nil {
		change(&record)
	}
	return &Router{
		config:      &config.Config{APITokens: append([]config.APITokenRecord{record}, others...)},
		persistence: config.NewConfigPersistence(t.TempDir()),
	}
}

// Guards: a token from one host opens the Proxmox read channel as another host,
// or a token without reporting rights opens it at all.
func TestProxmoxProxyAdmitsOnlyTheTokensOwnHost(t *testing.T) {
	past := time.Now().Add(-time.Minute)
	holder := gapToken(t, "gap-other-host-token.12345678", config.ScopeAgentReport)
	holder.OrgID = "org-a"
	holder.Metadata = map[string]string{"bound_agent_id": "agent-a"}

	admission, ok := gapProxyRouter(t, nil).admitProxmoxProxyToken(gapProxyRaw, "agent-a", "pve1")
	if !ok || admission.OrganizationID != "org-a" || admission.AgentID != "agent-a" {
		t.Fatalf("the token's own host was not admitted to its organization: %+v, %v", admission, ok)
	}
	for _, tc := range []struct {
		name, token, agentID, host string
		change                     func(*config.APITokenRecord)
		others                     []config.APITokenRecord
	}{
		{name: "unknown token", token: "gap-unknown-token.12345678"},
		{name: "no agent named", agentID: " "},
		{name: "another agent", agentID: "agent-b"},
		{name: "another host", host: "pve2.example"},
		{name: "expired token", change: func(r *config.APITokenRecord) { r.ExpiresAt = &past }},
		{name: "no reporting scope", change: func(r *config.APITokenRecord) { r.Scopes = []string{config.ScopeMonitoringRead} }},
		{name: "several organizations", change: func(r *config.APITokenRecord) { r.OrgIDs = []string{"org-a", "org-b"} }},
		{name: "unbound token naming another token's host", others: []config.APITokenRecord{holder},
			change: func(r *config.APITokenRecord) { r.Metadata = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			token, agentID, host := gapProxyRaw, "agent-a", "pve1.example"
			if tc.token != "" {
				token = tc.token
			}
			if tc.agentID != "" {
				agentID = tc.agentID
			}
			if tc.host != "" {
				host = tc.host
			}
			if _, ok := gapProxyRouter(t, tc.change, tc.others...).admitProxmoxProxyToken(token, agentID, host); ok {
				t.Error("admitted")
			}
		})
	}
}

// Guards: an open Proxmox read channel keeps serving after its token is
// revoked, replaced, expired, narrowed or moved.
func TestProxmoxProxySessionEndsWithItsToken(t *testing.T) {
	past := time.Now().Add(-time.Minute)
	for _, tc := range []struct {
		name   string
		change func(*testing.T, *config.Config)
		want   bool
	}{
		{"nothing changed", func(*testing.T, *config.Config) {}, true},
		{"revoked", func(_ *testing.T, c *config.Config) { c.APITokens = nil }, false},
		{"secret replaced under the same ID", func(t *testing.T, c *config.Config) {
			c.APITokens[0].Hash = gapToken(t, "gap-replacement-token.12345678", config.ScopeAgentReport).Hash
		}, false},
		{"expired", func(_ *testing.T, c *config.Config) { c.APITokens[0].ExpiresAt = &past }, false},
		{"reporting scope removed", func(_ *testing.T, c *config.Config) {
			c.APITokens[0].Scopes = []string{config.ScopeMonitoringRead}
		}, false},
		{"moved to another organization", func(_ *testing.T, c *config.Config) { c.APITokens[0].OrgID = "org-b" }, false},
		{"given a second organization", func(_ *testing.T, c *config.Config) {
			c.APITokens[0].OrgIDs = []string{"org-a", "org-b"}
		}, false},
		{"bound to another agent", func(_ *testing.T, c *config.Config) {
			c.APITokens[0].Metadata["bound_agent_id"] = "agent-b"
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router := gapProxyRouter(t, nil)
			var admission agentexec.AgentAdmission
			admission, ok := router.admitProxmoxProxyToken(gapProxyRaw, "agent-a", "pve1.example")
			if !ok {
				t.Fatal("not admitted")
			}
			tc.change(t, router.config)
			if got := router.validateProxmoxProxySession(admission); got != tc.want {
				t.Errorf("session valid = %v, want %v", got, tc.want)
			}
		})
	}
}
