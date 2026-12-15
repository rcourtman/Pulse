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
	pkglicensing "github.com/rcourtman/pulse-go-rewrite/pkg/licensing"
	licensetestsupport "github.com/rcourtman/pulse-go-rewrite/pkg/licensing/testsupport"
)

const (
	licenseScopeReportOnlyToken = "license-scope-report-only-token.12345678"
	licenseScopeMonitoringToken = "license-scope-monitoring-read-token.12345678"
	licenseScopeSettingsToken   = "license-scope-settings-read-token.12345678"
	licenseScopeLicenseeEmail   = "licensee-scope@example.com"
)

func newLicenseScopeRouter(t *testing.T) *Router {
	t.Helper()
	monitor, state, _ := newTestMonitor(t)
	state.Hosts = []models.Host{{
		ID:           "license-scope-host",
		Hostname:     "tower.local",
		DisplayName:  "Tower",
		Status:       "online",
		LastSeen:     time.Now().UTC(),
		MachineID:    "license-scope-machine",
		AgentVersion: "1.0.0",
	}}
	syncTestResourceStore(t, monitor, state)
	cfg := newTestConfigWithTokens(t,
		newTokenRecord(t, licenseScopeReportOnlyToken, []string{config.ScopeAgentReport, config.ScopeDockerReport, config.ScopeKubernetesReport}, nil),
		newTokenRecord(t, licenseScopeMonitoringToken, []string{config.ScopeMonitoringRead}, nil),
		newTokenRecord(t, licenseScopeSettingsToken, []string{config.ScopeSettingsRead}, nil),
	)
	return newTestRouter(t, cfg, monitor, nil, nil, func() error { return nil }, "1.0.0")
}

func serveLicenseScopeRequest(router *Router, method, path, body, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("X-API-Token", token)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	router.Handler().ServeHTTP(rec, req)
	return rec
}

// Licence status carries the licensee email and billing state, and the
// monitored-system ledger lists the whole fleet. Report-only agent tokens are
// refused on /api/resources and /api/state, so they must be refused here too,
// while tokens holding the read scope keep working. Entitlements stay open to
// every authenticated caller (plan, capabilities and limits), and its licensee
// fields are covered by TestLicenseEntitlementsWithholdLicenseeFieldsFromTokensWithoutSettingsRead.
func TestLicenseStatusAndLedgerRoutesRequireReadScopes(t *testing.T) {
	router := newLicenseScopeRouter(t)

	type route struct {
		method, path, body string
		scope              string // empty: no scope required
		allowed            int    // exact status for a token holding scope
	}
	routes := []route{
		{http.MethodGet, "/api/license/status", "", config.ScopeSettingsRead, http.StatusOK},
		{http.MethodGet, "/api/license/monitored-system-ledger", "", config.ScopeMonitoringRead, http.StatusOK},
		{http.MethodPost, "/api/license/monitored-system-ledger/explain", `{}`, config.ScopeMonitoringRead, http.StatusOK},
		{http.MethodPost, "/api/license/monitored-system-ledger/preview", `{"candidate":{"source":"proxmox","name":"tower","hostname":"tower.local"}}`, config.ScopeMonitoringRead, http.StatusOK},
		{http.MethodGet, "/api/license/entitlements", "", "", http.StatusOK},
	}
	tokenFor := func(scope string) string {
		if scope == config.ScopeSettingsRead {
			return licenseScopeSettingsToken
		}
		return licenseScopeMonitoringToken
	}
	otherToken := func(scope string) string {
		if scope == config.ScopeSettingsRead {
			return licenseScopeMonitoringToken
		}
		return licenseScopeSettingsToken
	}

	for _, rt := range routes {
		if rt.scope == "" {
			for _, token := range []string{licenseScopeReportOnlyToken, licenseScopeMonitoringToken, licenseScopeSettingsToken} {
				rec := serveLicenseScopeRequest(router, rt.method, rt.path, rt.body, token)
				if rec.Code != rt.allowed {
					t.Fatalf("%s %s with token %q: status=%d, want %d: %s", rt.method, rt.path, token, rec.Code, rt.allowed, rec.Body.String())
				}
			}
			continue
		}
		for _, token := range []string{licenseScopeReportOnlyToken, otherToken(rt.scope)} {
			rec := serveLicenseScopeRequest(router, rt.method, rt.path, rt.body, token)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("%s %s without %s: status=%d, want 403: %s", rt.method, rt.path, rt.scope, rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), rt.scope) {
				t.Fatalf("%s %s refusal should name %q, got %q", rt.method, rt.path, rt.scope, rec.Body.String())
			}
		}

		rec := serveLicenseScopeRequest(router, rt.method, rt.path, rt.body, tokenFor(rt.scope))
		if rec.Code != rt.allowed {
			t.Fatalf("%s %s with %s: status=%d, want %d: %s", rt.method, rt.path, rt.scope, rec.Code, rt.allowed, rec.Body.String())
		}
	}
}

// GET /api/license/entitlements stays open to every authenticated caller, but
// an API token without settings:read must not read the licensee email, expiry
// or payment state that /api/license/status guards with settings:read.
func TestLicenseEntitlementsWithholdLicenseeFieldsFromTokensWithoutSettingsRead(t *testing.T) {
	t.Setenv("PULSE_LICENSE_DEV_MODE", "true")
	router := newLicenseScopeRouter(t)
	key, err := licensetestsupport.GenerateLicenseForTesting(licenseScopeLicenseeEmail, pkglicensing.TierPro, 30*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := router.licenseHandlers.Service(context.Background()).Activate(key); err != nil {
		t.Fatal(err)
	}

	read := func(token string) (EntitlementPayload, map[string]json.RawMessage) {
		t.Helper()
		rec := serveLicenseScopeRequest(router, http.MethodGet, "/api/license/entitlements", "", token)
		if rec.Code != http.StatusOK {
			t.Fatalf("entitlements with token %q: status=%d, want 200: %s", token, rec.Code, rec.Body.String())
		}
		var payload EntitlementPayload
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &fields); err != nil {
			t.Fatal(err)
		}
		return payload, fields
	}

	full, _ := read(licenseScopeSettingsToken)
	if full.LicensedEmail != licenseScopeLicenseeEmail {
		t.Fatalf("settings:read token licensed_email=%q, want %q", full.LicensedEmail, licenseScopeLicenseeEmail)
	}
	if full.ExpiresAt == nil || full.DaysRemaining <= 0 {
		t.Fatalf("settings:read token lost licence expiry: expires_at=%v days_remaining=%d", full.ExpiresAt, full.DaysRemaining)
	}

	for _, token := range []string{licenseScopeReportOnlyToken, licenseScopeMonitoringToken} {
		payload, fields := read(token)
		for _, withheld := range []string{"licensed_email", "expires_at", "in_grace_period", "grace_period_end", "payment_failed"} {
			if _, ok := fields[withheld]; ok {
				t.Errorf("token %q received %s: %s", token, withheld, fields[withheld])
			}
		}
		if payload.DaysRemaining != 0 {
			t.Errorf("token %q received days_remaining=%d", token, payload.DaysRemaining)
		}
		if payload.Tier != full.Tier || payload.SubscriptionState != full.SubscriptionState || payload.Valid != full.Valid {
			t.Errorf("token %q lost plan state: tier=%q state=%q valid=%v, want %q %q %v",
				token, payload.Tier, payload.SubscriptionState, payload.Valid, full.Tier, full.SubscriptionState, full.Valid)
		}
		if len(payload.Capabilities) != len(full.Capabilities) || len(payload.Limits) != len(full.Limits) {
			t.Errorf("token %q lost capabilities or limits: %d/%d, want %d/%d",
				token, len(payload.Capabilities), len(payload.Limits), len(full.Capabilities), len(full.Limits))
		}
	}
}

// A failed payment cannot be produced from a signed test licence, so check the
// projection directly for every withheld field.
func TestWithoutLicenseeBillingFieldsClearsEveryLicenseeField(t *testing.T) {
	expires := "2027-01-01T00:00:00Z"
	grace := "2027-01-08T00:00:00Z"
	payload := withoutLicenseeBillingFields(EntitlementPayload{
		Tier:           "pro",
		Valid:          true,
		LicensedEmail:  licenseScopeLicenseeEmail,
		ExpiresAt:      &expires,
		DaysRemaining:  17,
		InGracePeriod:  true,
		GracePeriodEnd: &grace,
		PaymentFailed:  true,
		Capabilities:   []string{"rbac"},
	})
	if payload.LicensedEmail != "" || payload.ExpiresAt != nil || payload.DaysRemaining != 0 ||
		payload.InGracePeriod || payload.GracePeriodEnd != nil || payload.PaymentFailed {
		t.Fatalf("licensee fields survived: %+v", payload)
	}
	if payload.Tier != "pro" || !payload.Valid || len(payload.Capabilities) != 1 {
		t.Fatalf("plan fields changed: %+v", payload)
	}
}
