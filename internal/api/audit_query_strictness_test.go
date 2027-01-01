package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	unifiedresources "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/audit"
)

func TestAuditExportAndSummaryRefuseUnknownOptions(t *testing.T) {
	previous := audit.GetLogger()
	t.Cleanup(func() { audit.SetLogger(previous) })
	audit.SetLogger(&testAuditLogger{events: []audit.Event{{ID: "1", EventType: "test", Timestamp: time.Now()}}})
	h := NewAuditHandlers()

	for _, tc := range []struct {
		handler http.HandlerFunc
		path    string
		status  int
		code    string
	}{
		{h.HandleExportAuditEvents, "/api/audit/export?format=xml", 400, "invalid_format"},
		{h.HandleExportAuditEvents, "/api/audit/export?verify=yes", 400, "invalid_verify"},
		{h.HandleAuditSummary, "/api/audit/summary?verify=1", 400, "invalid_verify"},
		{h.HandleExportAuditEvents, "/api/audit/export?format=&verify=false", 200, ""},
		{h.HandleAuditSummary, "/api/audit/summary?verify=true", 200, ""},
	} {
		rec := httptest.NewRecorder()
		tc.handler(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != tc.status {
			t.Fatalf("%s = %d %s, want %d", tc.path, rec.Code, rec.Body.String(), tc.status)
		}
		if tc.code != "" {
			if body := decodeJSONError(t, rec); body.Code != tc.code {
				t.Fatalf("%s code = %q, want %q", tc.path, body.Code, tc.code)
			}
		}
	}
}

func TestUnifiedAuditReadsRefuseUnreadableWindow(t *testing.T) {
	h := NewAuditHandlers()
	store := unifiedresources.NewMemoryStore()
	h.SetResourceStoreProvider(func(string) (unifiedresources.ResourceStore, error) { return store, nil })
	events := func(w http.ResponseWriter, r *http.Request) {
		r.SetPathValue("id", "action-1")
		h.HandleListUnifiedActionLifecycleEvents(w, r)
	}
	for _, route := range []struct {
		name    string
		handler http.HandlerFunc
		list    string
	}{
		{"actions", h.HandleListUnifiedActionAudits, "audits"},
		{"events", events, "events"},
		{"exports", h.HandleListUnifiedExportAudits, "audits"},
	} {
		for query, code := range map[string]string{
			"limit=abc":       "invalid_limit",
			"limit=0":         "invalid_limit",
			"since=yesterday": "invalid_start_time",
			"startTime=1":     "invalid_start_time",
		} {
			rec := httptest.NewRecorder()
			route.handler(rec, httptest.NewRequest(http.MethodGet, "/api/audit/x?"+query, nil))
			if body := decodeJSONError(t, rec); rec.Code != http.StatusBadRequest || body.Code != code {
				t.Fatalf("%s?%s = %d %+v, want 400 %s", route.name, query, rec.Code, body, code)
			}
		}

		rec := httptest.NewRecorder()
		route.handler(rec, httptest.NewRequest(http.MethodGet, "/api/audit/x?limit=5000&since=2026-01-01T00:00:00Z", nil))
		var body map[string]json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %s (%v)", route.name, rec.Code, rec.Body.String(), err)
		}
		if got := string(body[route.list]); got != "[]" {
			t.Fatalf("%s empty %s = %s, want []", route.name, route.list, got)
		}
	}
}

func TestUnknownAuditPathIsNotTheAuditLog(t *testing.T) {
	const token = "unknown-audit-path.12345678"
	cfg := newTestConfigWithTokens(t, newTokenRecord(t, token, []string{config.ScopeWildcard}, nil))
	router := newTestRouter(t, cfg, nil, nil, nil, nil, "1.0.0")
	get := func(path string) int {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("X-API-Token", token)
		rec := httptest.NewRecorder()
		router.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	for _, path := range []string{"/api/audit/event-1", "/api/audit/actions/action-1"} {
		if got := get(path); got != http.StatusNotFound {
			t.Fatalf("%s = %d, want 404", path, got)
		}
	}
	if slash, plain := get("/api/audit/"), get("/api/audit"); slash != plain {
		t.Fatalf("/api/audit/ = %d, /api/audit = %d, want the same", slash, plain)
	}
}
