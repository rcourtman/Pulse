package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// Licence status carries the licensee email and billing state, and the
// monitored-system ledger lists the whole fleet. Report-only agent tokens are
// refused on /api/resources and /api/state, so they must be refused here too,
// while tokens holding the read scope keep working.
func TestLicenseStatusAndLedgerRoutesRequireReadScopes(t *testing.T) {
	const (
		reportOnly = "license-scope-report-only-token.12345678"
		monitoring = "license-scope-monitoring-read-token.12345678"
		settings   = "license-scope-settings-read-token.12345678"
	)
	cfg := newTestConfigWithTokens(t,
		newTokenRecord(t, reportOnly, []string{config.ScopeAgentReport, config.ScopeDockerReport, config.ScopeKubernetesReport}, nil),
		newTokenRecord(t, monitoring, []string{config.ScopeMonitoringRead}, nil),
		newTokenRecord(t, settings, []string{config.ScopeSettingsRead}, nil),
	)
	router := newTestRouter(t, cfg, nil, nil, nil, nil, "1.0.0")

	type route struct {
		method, path, body, scope string
	}
	routes := []route{
		{http.MethodGet, "/api/license/status", "", config.ScopeSettingsRead},
		{http.MethodGet, "/api/license/monitored-system-ledger", "", config.ScopeMonitoringRead},
		{http.MethodPost, "/api/license/monitored-system-ledger/explain", `{}`, config.ScopeMonitoringRead},
		{http.MethodPost, "/api/license/monitored-system-ledger/preview", `{}`, config.ScopeMonitoringRead},
	}
	serve := func(rt route, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(rt.method, rt.path, strings.NewReader(rt.body))
		req.Header.Set("X-API-Token", token)
		if rt.body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		router.Handler().ServeHTTP(rec, req)
		return rec
	}
	tokenFor := func(scope string) string {
		if scope == config.ScopeSettingsRead {
			return settings
		}
		return monitoring
	}
	otherToken := func(scope string) string {
		if scope == config.ScopeSettingsRead {
			return monitoring
		}
		return settings
	}

	for _, rt := range routes {
		for _, token := range []string{reportOnly, otherToken(rt.scope)} {
			rec := serve(rt, token)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("%s %s without %s: status=%d, want 403: %s", rt.method, rt.path, rt.scope, rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), rt.scope) {
				t.Fatalf("%s %s refusal should name %q, got %q", rt.method, rt.path, rt.scope, rec.Body.String())
			}
		}

		rec := serve(rt, tokenFor(rt.scope))
		if rec.Code == http.StatusUnauthorized || rec.Code == http.StatusForbidden {
			t.Fatalf("%s %s with %s: status=%d, want the handler to run: %s", rt.method, rt.path, rt.scope, rec.Code, rec.Body.String())
		}
	}
}
