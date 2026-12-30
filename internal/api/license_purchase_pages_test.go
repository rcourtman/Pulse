package api

import (
	"html"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLicensePurchasePagesUnderProductionSecurityHeaders(t *testing.T) {
	const example = `a & "quoted" value <tag>`
	for _, tc := range []struct {
		name   string
		method string
		status int
		render http.HandlerFunc
	}{
		{"continue", http.MethodGet, http.StatusOK, func(w http.ResponseWriter, r *http.Request) {
			writeLicensePurchaseActivationContinuePage(w, r, example, "handoff", "self_hosted_plan", "test-return")
		}},
		{"success", http.MethodPost, http.StatusOK, func(w http.ResponseWriter, r *http.Request) {
			writeLicensePurchaseActivationSuccessPage(w, r, "self_hosted_plan")
		}},
		{"expired", http.MethodGet, http.StatusBadRequest, func(w http.ResponseWriter, r *http.Request) {
			writeLicensePurchaseActivationFailurePage(w, r, http.StatusBadRequest, "", selfHostedBillingPurchaseExpired, example)
		}},
		{"unavailable", http.MethodGet, http.StatusServiceUnavailable, func(w http.ResponseWriter, r *http.Request) {
			writeLicensePurchaseStartFailurePage(w, r, http.StatusServiceUnavailable, "", example)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, licensePurchaseActivationPath, nil)
			SecurityHeadersWithConfig(tc.render, false, "", false).ServeHTTP(rec, req)
			if rec.Code != tc.status || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Referrer-Policy") != "no-referrer" {
				t.Fatalf("unexpected checkout response: %d, headers %v", rec.Code, rec.Header())
			}
			policy := rec.Header().Get("Content-Security-Policy")
			raw := rec.Body.String()
			if strings.Contains(raw, "<tag>") || strings.Contains(raw, " style=") {
				t.Fatal("expected escaped content and no inline style attributes")
			}
			body := html.UnescapeString(raw)
			for _, tag := range []string{"script", "style"} {
				_, after, ok := strings.Cut(body, "<"+tag+` nonce="`)
				nonce, _, closed := strings.Cut(after, `"`)
				if !ok || !closed || nonce == "" || strings.Count(body, "<"+tag) != 1 ||
					!strings.Contains(policy, tag+"-src 'self' 'nonce-"+nonce+"'") {
					t.Fatalf("checkout %s must be allowed by this response's policy", tag)
				}
			}
			if tc.name != "success" && !strings.Contains(body, example) {
				t.Fatal("expected the original form value or message after decoding")
			}
		})
	}
}
