package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func decodeJSONError(t *testing.T, rec *httptest.ResponseRecorder) APIError {
	t.Helper()
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json (body=%q)", got, rec.Body.String())
	}
	var body APIError
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("error body is not JSON: %v (%q)", err, rec.Body.String())
	}
	if body.ErrorMessage == "" || body.StatusCode != rec.Code {
		t.Fatalf("error body = %+v, want a message and status_code %d", body, rec.Code)
	}
	return body
}

func TestRouterRefusalsAreJSON(t *testing.T) {
	const fullToken, readToken = "json-errors-full.12345678", "json-errors-read.12345678"
	cfg := newTestConfigWithTokens(t,
		newTokenRecord(t, fullToken, []string{config.ScopeWildcard}, nil),
		newTokenRecord(t, readToken, []string{config.ScopeSettingsRead, config.ScopeSettingsWrite}, nil),
	)
	router := newTestRouter(t, cfg, nil, nil, nil, nil, "1.0.0")

	for _, tc := range []struct {
		name, method, path, token, body string
		status                          int
		code, message, allow            string
	}{
		{name: "unknown path", method: http.MethodGet, path: "/api/nope", token: fullToken, status: 404, code: "not_found", message: "API endpoint not found"},
		{name: "api root", method: http.MethodGet, path: "/api", token: fullToken, status: 404, code: "not_found"},
		{name: "trailing slash", method: http.MethodGet, path: "/api/health/", status: 404, code: "not_found"},
		{name: "unknown sub path", method: http.MethodGet, path: "/api/oidc/corp/other", token: fullToken, status: 404, code: "not_found"},
		{name: "wrong method", method: http.MethodDelete, path: "/api/orgs", token: fullToken, status: 405, code: "method_not_allowed", allow: "GET, HEAD, POST"},
		{name: "wrong method in a handler", method: http.MethodPatch, path: "/api/security/status", status: 405, code: "method_not_allowed"},
		{name: "invalid token", method: http.MethodGet, path: "/api/resources", token: "wrong", status: 401, code: "unauthorized", message: "Invalid API token"},
		{name: "no token", method: http.MethodGet, path: "/api/resources", status: 401, code: "unauthorized"},
		{name: "unknown token id", method: http.MethodGet, path: "/api/security/tokens/none", token: fullToken, status: 404, code: "not_found", message: "Token not found"},
		{name: "scope the caller lacks", method: http.MethodPost, path: "/api/security/tokens", token: readToken, body: `{"scopes":["ai:chat"]}`, status: 403, code: "forbidden", message: `Cannot grant scope "ai:chat": your token does not have this scope`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			// Failed sign-ins count per address, which other tests share.
			req.RemoteAddr = "198.51.100.77:4321"
			if tc.token != "" {
				req.Header.Set("X-API-Token", tc.token)
			}
			rec := httptest.NewRecorder()
			router.Handler().ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tc.status, rec.Body.String())
			}
			body := decodeJSONError(t, rec)
			if body.Code != tc.code || (tc.message != "" && body.ErrorMessage != tc.message) {
				t.Fatalf("error body = %+v, want code %q message %q", body, tc.code, tc.message)
			}
			if got := rec.Header().Get("Allow"); got != tc.allow {
				t.Fatalf("Allow = %q, want %q", got, tc.allow)
			}
		})
	}
}

func TestAPIRateLimitRefusalIsJSON(t *testing.T) {
	limiter := NewRateLimiter(1, defaultRateLimiterWindow)
	t.Cleanup(limiter.Stop)
	previous := globalRateLimitConfig
	InitializeRateLimiters()
	limited := *globalRateLimitConfig
	limited.GeneralAPI = limiter
	globalRateLimitConfig = &limited
	t.Cleanup(func() { globalRateLimitConfig = previous })

	handler := UniversalRateLimitMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	var rec *httptest.ResponseRecorder
	for range 2 {
		req := httptest.NewRequest(http.MethodGet, "/api/resources", nil)
		req.RemoteAddr = "192.0.2.40:1234"
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
	}
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("status = %d Retry-After = %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	if body := decodeJSONError(t, rec); body.Code != "rate_limited" {
		t.Fatalf("code = %q", body.Code)
	}
}

// A hidden demo route must not be told apart from a path that does not exist.
func TestHiddenDemoRouteLooksUnknown(t *testing.T) {
	hidden := httptest.NewRecorder()
	DemoModeMiddleware(&config.Config{DemoMode: true}, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Fatal("hidden route reached")
	})).ServeHTTP(hidden, httptest.NewRequest(http.MethodGet, "/api/license/status", nil))
	if body := decodeJSONError(t, hidden); hidden.Code != http.StatusNotFound || body.ErrorMessage != "API endpoint not found" {
		t.Fatalf("hidden route = %d %+v", hidden.Code, body)
	}
}

func TestJSONErrorWriterLeavesOtherResponsesAlone(t *testing.T) {
	for _, tc := range []struct {
		name        string
		status      int
		contentType string
		body        string
	}{
		{"plain text success", 200, "text/plain; charset=utf-8", "0123abcd"},
		{"JSON error", 400, "application/json", `{"error":"already_json"}`},
		{"HTML error", 502, "text/html", "<p>no</p>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			w := &jsonErrorWriter{ResponseWriter: rec}
			w.Header().Set("Content-Type", tc.contentType)
			w.WriteHeader(tc.status)
			fmt.Fprint(w, tc.body)
			w.finish()
			if rec.Code != tc.status || rec.Body.String() != tc.body || rec.Header().Get("Content-Type") != tc.contentType {
				t.Fatalf("response changed: %d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
			}
		})
	}
}

func TestOrganizationBoundTokenRefusalNamesTheReason(t *testing.T) {
	record := newTokenRecord(t, "org-bound-reason.12345678", []string{config.ScopeWildcard}, nil)
	record.OrgID = "acme"
	rec := httptest.NewRecorder()
	if refuseOrgBoundToken(rec, httptest.NewRequest(http.MethodGet, "/api/security/tokens", nil), &record) {
		t.Fatal("organization-bound token was admitted")
	}
	if got := rec.Body.String(); rec.Code != http.StatusForbidden || !strings.Contains(got, "bound to an organization") {
		t.Fatalf("refusal = %d %q, want a 403 that says why", rec.Code, got)
	}
}

func TestSignInRateLimitSaysWhenToRetry(t *testing.T) {
	limiter := NewRateLimiter(1, time.Minute)
	t.Cleanup(limiter.Stop)
	rec := httptest.NewRecorder()
	if !limiter.allowResponse(rec, "192.0.2.9") || rec.Header().Get("Retry-After") != "" {
		t.Fatal("the first request must pass without Retry-After")
	}
	if limiter.allowResponse(rec, "192.0.2.9") {
		t.Fatal("the second request must be refused")
	}
	if seconds, err := strconv.Atoi(rec.Header().Get("Retry-After")); err != nil || seconds < 1 || seconds > 60 {
		t.Fatalf("Retry-After = %q, want 1 to 60 seconds", rec.Header().Get("Retry-After"))
	}
}

func TestCORSAllowsTokenEditAndOrganizationHeader(t *testing.T) {
	cfg := newTestConfigWithTokens(t)
	cfg.AllowedOrigins = "https://dashboard.example.test"
	router := newTestRouter(t, cfg, nil, nil, nil, nil, "1.0.0")
	req := httptest.NewRequest(http.MethodOptions, "/api/security/tokens/one", nil)
	req.Header.Set("Origin", cfg.AllowedOrigins)
	rec := httptest.NewRecorder()
	router.Handler().ServeHTTP(rec, req)
	if got := rec.Header().Get("Access-Control-Allow-Methods"); !strings.Contains(got, "PATCH") {
		t.Fatalf("Access-Control-Allow-Methods = %q, want PATCH", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Headers"); !strings.Contains(got, "X-Pulse-Org-ID") {
		t.Fatalf("Access-Control-Allow-Headers = %q, want X-Pulse-Org-ID", got)
	}
}
