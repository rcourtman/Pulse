package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	pkglicensing "github.com/rcourtman/pulse-go-rewrite/pkg/licensing"
)

func TestCompanionEndpointsRequireLicenseFeature(t *testing.T) {
	rawToken := "companion-license-test-token.12345678"
	record := newTokenRecord(t, rawToken, []string{config.ScopeSettingsRead, config.ScopeSettingsWrite}, nil)
	cfg := newTestConfigWithTokens(t, record)
	router := newTestRouter(t, cfg, nil, nil, nil, nil, "1.0.0")
	handler := router.Handler()

	cases := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/settings/companion", ""},
		{http.MethodPut, "/api/settings/companion", `{"watchdog_enabled":false}`},
		{http.MethodPost, "/api/settings/companion/test-alert", `{}`},
		{http.MethodPost, "/api/settings/companion/browser-token", `{}`},
		{http.MethodDelete, "/api/settings/companion/browser-token", ""},
	}

	for _, tc := range cases {
		var req *http.Request
		if tc.body != "" {
			req = httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		} else {
			req = httptest.NewRequest(tc.method, tc.path, nil)
		}
		req.Header.Set("X-API-Token", rawToken)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusPaymentRequired {
			t.Errorf("%s %s: expected 402 without relay license, got %d (%s)", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestCompanionConfigValidationRedactionAndTokenLifecycle(t *testing.T) {
	rawToken := "companion-admin-token.12345678"
	record := newTokenRecord(t, rawToken, []string{config.ScopeSettingsRead, config.ScopeSettingsWrite}, nil)
	cfg := newTestConfigWithTokens(t, record)
	router := newTestRouter(t, cfg, nil, nil, nil, nil, "1.0.0")
	setLicenseTierForHandlersForTests(t, router.licenseHandlers, "", pkglicensing.TierRelay)
	handler := router.Handler()

	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("X-API-Token", rawToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// 1. Reject non-HTTPS or private/loopback webhook URLs
	for _, bad := range []string{
		`{"watchdog_enabled":true,"webhook_url":"http://hooks.example.com/alert"}`,
		`{"watchdog_enabled":true,"webhook_url":"https://127.0.0.1/alert"}`,
		`{"watchdog_enabled":true,"webhook_url":"https://169.254.169.254/latest"}`,
		`{"watchdog_enabled":true,"webhook_url":"https://192.168.1.10/hook"}`,
		`{"watchdog_enabled":true}`,
	} {
		rec := doReq(http.MethodPut, "/api/settings/companion", bad)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("PUT %s: expected 400, got %d (%s)", bad, rec.Code, rec.Body.String())
		}
	}

	// 2. Save valid companion settings and verify raw webhook URL is redacted on GET
	secretURL := "https://discord.com/api/webhooks/12345/super-secret-webhook-token"
	putRec := doReq(http.MethodPut, "/api/settings/companion", `{
		"watchdog_enabled": true,
		"grace_seconds": 120,
		"webhook_url": "`+secretURL+`",
		"webhook_format": "discord",
		"instance_label": "Homelab Primary",
		"browser_remote_enabled": true
	}`)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT valid companion config: got %d (%s)", putRec.Code, putRec.Body.String())
	}
	if strings.Contains(putRec.Body.String(), "super-secret-webhook-token") {
		t.Fatalf("PUT response leaked raw webhook URL: %s", putRec.Body.String())
	}

	getRec := doReq(http.MethodGet, "/api/settings/companion", "")
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET companion config: got %d", getRec.Code)
	}
	if strings.Contains(getRec.Body.String(), "super-secret-webhook-token") {
		t.Fatalf("GET response leaked raw webhook URL: %s", getRec.Body.String())
	}
	var state companionConfigResponse
	if err := json.Unmarshal(getRec.Body.Bytes(), &state); err != nil {
		t.Fatalf("decode GET companion response: %v", err)
	}
	if !state.WatchdogEnabled || state.GraceSeconds != 120 || !state.WebhookConfigured || state.WebhookHost != "discord.com" || state.WebhookFormat != "discord" || !state.BrowserRemoteEnabled {
		t.Fatalf("unexpected companion state: %+v", state)
	}

	// 3. Mint browser remote access token -> stores SHA-256 hash only, returns one-time token with Cache-Control: no-store
	mintRec := doReq(http.MethodPost, "/api/settings/companion/browser-token", `{}`)
	if mintRec.Code != http.StatusOK {
		t.Fatalf("POST browser-token: got %d (%s)", mintRec.Code, mintRec.Body.String())
	}
	if mintRec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("expected Cache-Control: no-store on token mint, got %q", mintRec.Header().Get("Cache-Control"))
	}
	var minted map[string]any
	if err := json.Unmarshal(mintRec.Body.Bytes(), &minted); err != nil {
		t.Fatalf("decode minted token: %v", err)
	}
	rawBrowserToken, _ := minted["token"].(string)
	if len(rawBrowserToken) < 32 {
		t.Fatalf("expected >=32 char random token, got %q", rawBrowserToken)
	}

	persisted, err := router.persistence.LoadRelayConfig()
	if err != nil {
		t.Fatalf("LoadRelayConfig: %v", err)
	}
	if persisted.Companion.BrowserTokenHash == "" || persisted.Companion.BrowserTokenHash == rawBrowserToken {
		t.Fatalf("expected hashed browser token in persistence, got %q", persisted.Companion.BrowserTokenHash)
	}

	// 4. Revoke token -> clears hash
	revRec := doReq(http.MethodDelete, "/api/settings/companion/browser-token", "")
	if revRec.Code != http.StatusOK {
		t.Fatalf("DELETE browser-token: got %d", revRec.Code)
	}
	persisted, _ = router.persistence.LoadRelayConfig()
	if persisted.Companion.BrowserTokenHash != "" {
		t.Fatalf("expected empty browser token hash after revoke, got %q", persisted.Companion.BrowserTokenHash)
	}

	// Stop any background relay client started by PUT
	router.StopRelay()
}

func TestCompanionInstanceLabelIsNotCutInsideACharacter(t *testing.T) {
	got := sanitizeCompanionInstanceLabel("  " + strings.Repeat("a", companionMaxLabelLength-1) + "é site")
	if want := strings.Repeat("a", companionMaxLabelLength-1); got != want {
		t.Fatalf("label = %q, want %q", got, want)
	}
}
