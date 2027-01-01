package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestTenantRateLimitDoesNotCountPageFiles(t *testing.T) {
	limiter := NewTenantRateLimiter(1, time.Minute)
	t.Cleanup(limiter.Stop)
	handler := TenantRateLimitMiddleware(limiter)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	get := func(path string) int {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req = req.WithContext(context.WithValue(req.Context(), OrgIDContextKey, "org-a"))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code
	}
	for _, path := range []string{"/", "/alerts", "/assets/Alerts-abc.js", "/assets/index.css"} {
		if code := get(path); code != http.StatusOK {
			t.Fatalf("%s = %d, want 200", path, code)
		}
	}
	if code := get("/api/alerts/active"); code != http.StatusOK {
		t.Fatalf("first API request = %d, want the full allowance", code)
	}
	if code := get("/api/alerts/active"); code != http.StatusTooManyRequests {
		t.Fatalf("second API request = %d, want 429", code)
	}
	if code := get("/assets/Alerts-abc.js"); code != http.StatusOK {
		t.Fatalf("page file over the limit = %d, want 200", code)
	}
}
