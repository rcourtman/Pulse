package cloudcp

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	cpauth "github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/auth"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/registry"
)

func TestRegisterRoutes_StatusIncludesProviderMSPRuntime(t *testing.T) {
	dir := t.TempDir()
	reg, err := registry.NewTenantRegistry(dir)
	if err != nil {
		t.Fatalf("NewTenantRegistry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	mux := http.NewServeMux()
	RegisterRoutes(mux, &Deps{
		Config: &CPConfig{
			DataDir:                dir,
			AdminKey:               "test-admin-key",
			BaseURL:                "https://msp.example.com",
			ControlPlaneMode:       ControlPlaneModeProviderHostedMSP,
			ProviderMSPPlanVersion: "msp_growth",
			ProviderMSPPlanSource:  ProviderMSPPlanSourceLicenseFile,
		},
		Registry: reg,
		Version:  "test",
	})

	req := httptest.NewRequest(http.MethodGet, "/status", nil)
	req.Header.Set("X-Admin-Key", "test-admin-key")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /status status=%d, want %d (body=%q)", rec.Code, http.StatusOK, rec.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode /status payload: %v", err)
	}
	if payload["control_plane_mode"] != string(ControlPlaneModeProviderHostedMSP) {
		t.Fatalf("control_plane_mode = %#v", payload["control_plane_mode"])
	}
	if payload["provider_msp_plan_version"] != "msp_growth" {
		t.Fatalf("provider_msp_plan_version = %#v", payload["provider_msp_plan_version"])
	}
	if payload["provider_msp_plan_source"] != ProviderMSPPlanSourceLicenseFile {
		t.Fatalf("provider_msp_plan_source = %#v", payload["provider_msp_plan_source"])
	}
	if payload["provider_msp_workspace_limit"] != float64(15) {
		t.Fatalf("provider_msp_workspace_limit = %#v", payload["provider_msp_workspace_limit"])
	}
}

func TestRegisterRoutes_StatusIncludesPulseHostedMSPRuntime(t *testing.T) {
	dir := t.TempDir()
	reg, err := registry.NewTenantRegistry(dir)
	if err != nil {
		t.Fatalf("NewTenantRegistry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	mux := http.NewServeMux()
	RegisterRoutes(mux, &Deps{
		Config: &CPConfig{
			DataDir:                dir,
			AdminKey:               "test-admin-key",
			BaseURL:                "https://example-msp.msp.pulserelay.pro",
			ControlPlaneMode:       ControlPlaneModePulseHostedMSP,
			ProviderMSPPlanVersion: "msp_scale",
			ProviderMSPPlanSource:  ProviderMSPPlanSourceLicenseFile,
		},
		Registry: reg,
		Version:  "test",
	})

	req := httptest.NewRequest(http.MethodGet, "/status", nil)
	req.Header.Set("X-Admin-Key", "test-admin-key")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /status status=%d, want %d (body=%q)", rec.Code, http.StatusOK, rec.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode /status payload: %v", err)
	}
	if payload["control_plane_mode"] != string(ControlPlaneModePulseHostedMSP) {
		t.Fatalf("control_plane_mode = %#v", payload["control_plane_mode"])
	}
	if payload["provider_msp_plan_version"] != "msp_scale" {
		t.Fatalf("provider_msp_plan_version = %#v", payload["provider_msp_plan_version"])
	}
	if payload["provider_msp_workspace_limit"] != float64(40) {
		t.Fatalf("provider_msp_workspace_limit = %#v", payload["provider_msp_workspace_limit"])
	}
}

func TestRegisterRoutes_AccountAndTenantMethodDispatch(t *testing.T) {
	dir := t.TempDir()
	reg, err := registry.NewTenantRegistry(dir)
	if err != nil {
		t.Fatalf("NewTenantRegistry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	mux := http.NewServeMux()
	RegisterRoutes(mux, &Deps{
		Config: &CPConfig{
			DataDir:                  dir,
			AdminKey:                 "test-admin-key",
			BaseURL:                  "https://cloud.example.com",
			StripeWebhookSecret:      "whsec_test",
			PublicCloudSignupEnabled: true,
		},
		Registry: reg,
		Version:  "test",
	})

	tests := []struct {
		name string
		path string
		want int
	}{
		// /members collection handler: GET/POST supported, others rejected.
		{name: "members-get-dispatches", path: "/api/accounts/acct_1/members", want: http.StatusNotFound},
		{name: "members-post-dispatches", path: "/api/accounts/acct_1/members", want: http.StatusNotFound},
		{name: "members-put-rejected", path: "/api/accounts/acct_1/members", want: http.StatusMethodNotAllowed},

		// /members/{user_id} handler: PATCH/DELETE supported, others rejected.
		{name: "member-patch-dispatches", path: "/api/accounts/acct_1/members/user_1", want: http.StatusNotFound},
		{name: "member-delete-dispatches", path: "/api/accounts/acct_1/members/user_1", want: http.StatusNotFound},
		{name: "member-get-rejected", path: "/api/accounts/acct_1/members/user_1", want: http.StatusMethodNotAllowed},

		// /tenants collection handler: GET/POST supported, others rejected.
		{name: "tenants-get-dispatches", path: "/api/accounts/acct_1/tenants", want: http.StatusNotFound},
		{name: "tenants-post-dispatches", path: "/api/accounts/acct_1/tenants", want: http.StatusNotFound},
		{name: "tenants-put-rejected", path: "/api/accounts/acct_1/tenants", want: http.StatusMethodNotAllowed},

		// /tenants/{tenant_id} handler: PATCH/DELETE supported, others rejected.
		{name: "tenant-patch-dispatches", path: "/api/accounts/acct_1/tenants/tenant_1", want: http.StatusNotFound},
		{name: "tenant-delete-dispatches", path: "/api/accounts/acct_1/tenants/tenant_1", want: http.StatusNotFound},
		{name: "tenant-get-rejected", path: "/api/accounts/acct_1/tenants/tenant_1", want: http.StatusMethodNotAllowed},
	}

	methodFor := map[string]string{
		"members-get-dispatches":   http.MethodGet,
		"members-post-dispatches":  http.MethodPost,
		"members-put-rejected":     http.MethodPut,
		"member-patch-dispatches":  http.MethodPatch,
		"member-delete-dispatches": http.MethodDelete,
		"member-get-rejected":      http.MethodGet,
		"tenants-get-dispatches":   http.MethodGet,
		"tenants-post-dispatches":  http.MethodPost,
		"tenants-put-rejected":     http.MethodPut,
		"tenant-patch-dispatches":  http.MethodPatch,
		"tenant-delete-dispatches": http.MethodDelete,
		"tenant-get-rejected":      http.MethodGet,
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(methodFor[tt.name], tt.path, nil)
			req.Header.Set("X-Admin-Key", "test-admin-key")

			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			if rec.Code != tt.want {
				t.Fatalf("%s %s status = %d, want %d (body=%q)",
					methodFor[tt.name], tt.path, rec.Code, tt.want, rec.Body.String())
			}
		})
	}
}

func TestRegisterRoutes_FaviconRouteParity(t *testing.T) {
	dir := t.TempDir()
	reg, err := registry.NewTenantRegistry(dir)
	if err != nil {
		t.Fatalf("NewTenantRegistry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	mux := http.NewServeMux()
	RegisterRoutes(mux, &Deps{
		Config: &CPConfig{
			DataDir:                  dir,
			AdminKey:                 "test-admin-key",
			BaseURL:                  "https://cloud.example.com",
			StripeWebhookSecret:      "whsec_test",
			PublicCloudSignupEnabled: true,
		},
		Registry: reg,
		Version:  "test",
	})

	svgReq := httptest.NewRequest(http.MethodGet, "/favicon.svg", nil)
	svgRec := httptest.NewRecorder()
	mux.ServeHTTP(svgRec, svgReq)
	if svgRec.Code != http.StatusOK {
		t.Fatalf("GET /favicon.svg status=%d, want %d", svgRec.Code, http.StatusOK)
	}
	if got := svgRec.Header().Get("Content-Type"); got != "image/svg+xml" {
		t.Fatalf("GET /favicon.svg content-type=%q, want %q", got, "image/svg+xml")
	}
	body := svgRec.Body.String()
	if !strings.Contains(body, "<svg") || !strings.Contains(body, "rx=\"16\"") {
		t.Fatalf("expected current favicon svg payload")
	}

	icoReq := httptest.NewRequest(http.MethodGet, "/favicon.ico", nil)
	icoRec := httptest.NewRecorder()
	mux.ServeHTTP(icoRec, icoReq)
	if icoRec.Code != http.StatusMovedPermanently {
		t.Fatalf("GET /favicon.ico status=%d, want %d", icoRec.Code, http.StatusMovedPermanently)
	}
	if got := icoRec.Header().Get("Location"); got != "/favicon.svg" {
		t.Fatalf("GET /favicon.ico location=%q, want %q", got, "/favicon.svg")
	}
	if got := controlPlaneFaviconHref(); !strings.HasPrefix(got, "/favicon.svg?v=") {
		t.Fatalf("controlPlaneFaviconHref=%q, want versioned favicon href", got)
	}
}

func TestRegisterRoutes_RetiredTrialSignupRoutes(t *testing.T) {
	dir := t.TempDir()
	reg, err := registry.NewTenantRegistry(dir)
	if err != nil {
		t.Fatalf("NewTenantRegistry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	mux := http.NewServeMux()
	RegisterRoutes(mux, &Deps{
		Config: &CPConfig{
			DataDir:                  dir,
			AdminKey:                 "test-admin-key",
			BaseURL:                  "https://cloud.example.com",
			StripeWebhookSecret:      "whsec_test",
			PublicCloudSignupEnabled: true,
		},
		Registry: reg,
		Version:  "test",
	})

	for _, tc := range []struct {
		method string
		path   string
	}{
		{method: http.MethodGet, path: "/start-pro-trial?org_id=default&return_url=https://pulse.example.com/auth/trial-activate&instance_token=tsi_test"},
		{method: http.MethodPost, path: "/api/trial-signup/request-verification"},
		{method: http.MethodGet, path: "/trial-signup/verify"},
		{method: http.MethodPost, path: "/api/trial-signup/checkout"},
		{method: http.MethodGet, path: "/trial-signup/complete"},
		{method: http.MethodPost, path: "/api/trial-signup/redeem"},
		{method: http.MethodPost, path: "/api/trial-signup/refresh"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s %s status=%d, want %d", tc.method, tc.path, rec.Code, http.StatusNotFound)
		}
	}

	hostedRefreshReq := httptest.NewRequest(http.MethodGet, "/api/entitlements/refresh", nil)
	hostedRefreshRec := httptest.NewRecorder()
	mux.ServeHTTP(hostedRefreshRec, hostedRefreshReq)
	if hostedRefreshRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /api/entitlements/refresh status=%d, want %d", hostedRefreshRec.Code, http.StatusMethodNotAllowed)
	}
}

func TestRegisterRoutes_PublicCloudSignupRoutes(t *testing.T) {
	dir := t.TempDir()
	reg, err := registry.NewTenantRegistry(dir)
	if err != nil {
		t.Fatalf("NewTenantRegistry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	mux := http.NewServeMux()
	RegisterRoutes(mux, &Deps{
		Config: &CPConfig{
			DataDir:                  dir,
			AdminKey:                 "test-admin-key",
			BaseURL:                  "https://cloud.example.com",
			StripeWebhookSecret:      "whsec_test",
			PublicCloudSignupEnabled: true,
		},
		Registry: reg,
		Version:  "test",
	})

	signupPageReq := httptest.NewRequest(http.MethodGet, "/signup", nil)
	signupPageRec := httptest.NewRecorder()
	mux.ServeHTTP(signupPageRec, signupPageReq)
	if signupPageRec.Code != http.StatusOK {
		t.Fatalf("GET /signup status=%d, want %d", signupPageRec.Code, http.StatusOK)
	}
	if !strings.Contains(signupPageRec.Body.String(), "Start Pulse Cloud") {
		t.Fatalf("expected public signup page body")
	}

	cloudSignupPageReq := httptest.NewRequest(http.MethodGet, "/cloud/signup", nil)
	cloudSignupPageRec := httptest.NewRecorder()
	mux.ServeHTTP(cloudSignupPageRec, cloudSignupPageReq)
	if cloudSignupPageRec.Code != http.StatusOK {
		t.Fatalf("GET /cloud/signup status=%d, want %d", cloudSignupPageRec.Code, http.StatusOK)
	}

	publicSignupGetReq := httptest.NewRequest(http.MethodGet, "/api/public/signup", nil)
	publicSignupGetRec := httptest.NewRecorder()
	mux.ServeHTTP(publicSignupGetRec, publicSignupGetReq)
	if publicSignupGetRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /api/public/signup status=%d, want %d", publicSignupGetRec.Code, http.StatusMethodNotAllowed)
	}

	publicMagicLinkReq := httptest.NewRequest(http.MethodPost, "/api/public/magic-link/request", strings.NewReader(`{"email":"owner@example.com"}`))
	publicMagicLinkReq.Header.Set("Content-Type", "application/json")
	publicMagicLinkRec := httptest.NewRecorder()
	mux.ServeHTTP(publicMagicLinkRec, publicMagicLinkReq)
	if publicMagicLinkRec.Code != http.StatusOK {
		t.Fatalf("POST /api/public/magic-link/request status=%d, want %d", publicMagicLinkRec.Code, http.StatusOK)
	}
}

func TestRegisterRoutes_PublicMSPSignupRoutes(t *testing.T) {
	dir := t.TempDir()
	reg, err := registry.NewTenantRegistry(dir)
	if err != nil {
		t.Fatalf("NewTenantRegistry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	mux := http.NewServeMux()
	RegisterRoutes(mux, &Deps{
		Config: &CPConfig{
			DataDir:                  dir,
			AdminKey:                 "test-admin-key",
			BaseURL:                  "https://cloud.example.com",
			StripeWebhookSecret:      "whsec_test",
			PublicCloudSignupEnabled: true,
		},
		Registry: reg,
		Version:  "test",
	})

	mspPageReq := httptest.NewRequest(http.MethodGet, "/cloud/msp/signup", nil)
	mspPageRec := httptest.NewRecorder()
	mux.ServeHTTP(mspPageRec, mspPageReq)
	if mspPageRec.Code != http.StatusOK {
		t.Fatalf("GET /cloud/msp/signup status=%d, want %d", mspPageRec.Code, http.StatusOK)
	}
	if !strings.Contains(mspPageRec.Body.String(), "Start Hosted Pulse MSP") {
		t.Fatalf("expected public MSP signup page body")
	}

	mspCompleteReq := httptest.NewRequest(http.MethodGet, "/cloud/msp/signup/complete", nil)
	mspCompleteRec := httptest.NewRecorder()
	mux.ServeHTTP(mspCompleteRec, mspCompleteReq)
	if mspCompleteRec.Code != http.StatusOK {
		t.Fatalf("GET /cloud/msp/signup/complete status=%d, want %d", mspCompleteRec.Code, http.StatusOK)
	}

	mspAPIGetReq := httptest.NewRequest(http.MethodGet, "/api/public/msp/signup", nil)
	mspAPIGetRec := httptest.NewRecorder()
	mux.ServeHTTP(mspAPIGetRec, mspAPIGetReq)
	if mspAPIGetRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /api/public/msp/signup status=%d, want %d", mspAPIGetRec.Code, http.StatusMethodNotAllowed)
	}
}

func TestRegisterRoutes_PublicCloudSignupRoutesDisabledByDefault(t *testing.T) {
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

	for _, tc := range []struct {
		method string
		path   string
	}{
		{method: http.MethodGet, path: "/signup"},
		{method: http.MethodGet, path: "/cloud/signup"},
		{method: http.MethodGet, path: "/signup/complete"},
		{method: http.MethodPost, path: "/api/public/signup"},
		{method: http.MethodGet, path: "/cloud/msp/signup"},
		{method: http.MethodGet, path: "/cloud/msp/signup/complete"},
		{method: http.MethodPost, path: "/api/public/msp/signup"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s %s status=%d, want %d", tc.method, tc.path, rec.Code, http.StatusNotFound)
		}
	}

	publicMagicLinkReq := httptest.NewRequest(http.MethodPost, "/api/public/magic-link/request", strings.NewReader(`{"email":"owner@example.com"}`))
	publicMagicLinkReq.Header.Set("Content-Type", "application/json")
	publicMagicLinkRec := httptest.NewRecorder()
	mux.ServeHTTP(publicMagicLinkRec, publicMagicLinkReq)
	if publicMagicLinkRec.Code != http.StatusOK {
		t.Fatalf("POST /api/public/magic-link/request status=%d, want %d", publicMagicLinkRec.Code, http.StatusOK)
	}
}

func TestRegisterRoutes_MSPControlPlaneDisablesPulseHostedBillingRoutes(t *testing.T) {
	for _, mode := range []ControlPlaneMode{ControlPlaneModeProviderHostedMSP, ControlPlaneModePulseHostedMSP} {
		t.Run(string(mode), func(t *testing.T) {
			dir := t.TempDir()
			reg, err := registry.NewTenantRegistry(dir)
			if err != nil {
				t.Fatalf("NewTenantRegistry: %v", err)
			}
			t.Cleanup(func() { _ = reg.Close() })

			mux := http.NewServeMux()
			RegisterRoutes(mux, &Deps{
				Config: &CPConfig{
					DataDir:                  dir,
					AdminKey:                 "test-admin-key",
					BaseURL:                  "https://msp.example.com",
					ControlPlaneMode:         mode,
					PublicCloudSignupEnabled: true,
					ProviderMSPPlanVersion:   "msp_growth",
				},
				Registry: reg,
				Version:  "test",
			})

			for _, tc := range []struct {
				method string
				path   string
			}{
				{method: http.MethodPost, path: "/api/stripe/webhook"},
				{method: http.MethodGet, path: "/api/portal/billing"},
				{method: http.MethodGet, path: "/signup"},
				{method: http.MethodGet, path: "/cloud/signup"},
				{method: http.MethodPost, path: "/api/public/signup"},
				{method: http.MethodGet, path: "/cloud/msp/signup"},
				{method: http.MethodPost, path: "/api/public/msp/signup"},
			} {
				req := httptest.NewRequest(tc.method, tc.path, nil)
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, req)
				if rec.Code != http.StatusNotFound {
					t.Fatalf("%s %s status=%d, want %d", tc.method, tc.path, rec.Code, http.StatusNotFound)
				}
			}
		})
	}
}

// The capability ceiling for provider deployments is set at wiring time, and
// getting it wrong is silent: leases still issue, they just claim capabilities
// a provider deployment cannot serve. Both wiring sites go through
// NewHostedEntitlementsService so they cannot drift apart again.
func TestNewHostedEntitlementsService_MarksProviderHosting(t *testing.T) {
	dir := t.TempDir()
	reg, err := registry.NewTenantRegistry(dir)
	if err != nil {
		t.Fatalf("NewTenantRegistry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })

	providerHosted := NewHostedEntitlementsService(&CPConfig{
		DataDir:          dir,
		BaseURL:          "https://msp.example.com",
		ControlPlaneMode: ControlPlaneModeProviderHostedMSP,
	}, reg)
	if !providerHosted.ProviderHosted() {
		t.Fatal("provider-hosted MSP control plane must bound leases to the provider ceiling")
	}

	// Unlicensed is still provider-hosted. Deriving the ceiling from licence
	// presence is the defect this guards.
	unlicensed := NewHostedEntitlementsService(&CPConfig{
		DataDir:               dir,
		BaseURL:               "https://msp.example.com",
		ControlPlaneMode:      ControlPlaneModeProviderHostedMSP,
		ProviderMSPLicenseKey: "",
	}, reg)
	if !unlicensed.ProviderHosted() {
		t.Fatal("an unlicensed provider control plane is still provider-hosted")
	}

	pulseHosted := NewHostedEntitlementsService(&CPConfig{
		DataDir:          dir,
		BaseURL:          "https://cloud.example.com",
		ControlPlaneMode: ControlPlaneModePulseHosted,
	}, reg)
	if pulseHosted.ProviderHosted() {
		t.Fatal("Pulse-hosted control plane must not be marked provider-hosted")
	}
}

func TestRegisterRoutesManualResumeReconcilesBillingAndKeepsAccountRoles(t *testing.T) {
	dir := t.TempDir()
	reg, err := registry.NewTenantRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()
	if err := reg.CreateAccount(&registry.Account{ID: "a-route-resume", Kind: registry.AccountKindMSP}); err != nil {
		t.Fatal(err)
	}
	for _, role := range []registry.MemberRole{registry.MemberRoleOwner, registry.MemberRoleReadOnly} {
		if err := reg.CreateUser(&registry.User{ID: string(role), Email: string(role) + "@example.test"}); err != nil {
			t.Fatal(err)
		}
		if err := reg.CreateMembership(&registry.AccountMembership{AccountID: "a-route-resume", UserID: string(role), Role: role}); err != nil {
			t.Fatal(err)
		}
	}
	if err := reg.CreateStripeAccount(&registry.StripeAccount{AccountID: "a-route-resume", StripeCustomerID: "cus_route", SubscriptionState: "active", PlanVersion: "msp_starter"}); err != nil {
		t.Fatal(err)
	}
	tenant := &registry.Tenant{ID: "t-route-resume", AccountID: "a-route-resume", State: registry.TenantStateSuspended, ManualHold: true, PlanVersion: "msp_starter"}
	if err := reg.Create(tenant); err != nil {
		t.Fatal(err)
	}
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	session, err := cpauth.NewService(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	cfg := &CPConfig{DataDir: dir, BaseURL: "https://cloud.example.com", AdminKey: "fixture-only", TrialActivationPrivateKey: base64.StdEncoding.EncodeToString(private)}
	mux := http.NewServeMux()
	RegisterRoutes(mux, &Deps{Config: cfg, Registry: reg, MagicLinks: session})
	for _, role := range []registry.MemberRole{registry.MemberRoleReadOnly, registry.MemberRoleOwner} {
		token, err := session.GenerateSessionToken(string(role), string(role)+"@example.test", time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPatch, "https://cloud.example.com/api/accounts/"+tenant.AccountID+"/tenants/"+tenant.ID, strings.NewReader(`{"state":"active"}`))
		req.AddCookie(&http.Cookie{Name: cpauth.SessionCookieName, Value: token})
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		if role == registry.MemberRoleReadOnly {
			if res.Code != http.StatusForbidden {
				t.Fatalf("reader reached resume: %d %s", res.Code, res.Body.String())
			}
			continue
		}
		if res.Code != http.StatusOK {
			t.Fatalf("registered resume: %d %s", res.Code, res.Body.String())
		}
	}
	state, err := config.NewFileBillingStore(filepath.Join(cfg.TenantsDir(), tenant.ID)).GetBillingState("default")
	if err != nil {
		t.Fatal(err)
	}
	if state == nil || state.EntitlementJWT == "" || state.EntitlementRefreshToken == "" {
		t.Fatal("registered resume reported success without current billing lease")
	}
}

func TestRegisterRoutesResumeUsesConfiguredBillingMode(t *testing.T) {
	for _, mode := range []ControlPlaneMode{ControlPlaneModePulseHosted, ControlPlaneModePulseHostedMSP, ControlPlaneModeProviderHostedMSP} {
		t.Run(string(mode), func(t *testing.T) {
			dir := t.TempDir()
			reg, err := registry.NewTenantRegistry(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer reg.Close()
			if err := reg.CreateAccount(&registry.Account{ID: "a-mode", Kind: registry.AccountKindMSP}); err != nil {
				t.Fatal(err)
			}
			if err := reg.CreateUser(&registry.User{ID: "u-mode", Email: "owner@example.test"}); err != nil {
				t.Fatal(err)
			}
			if err := reg.CreateMembership(&registry.AccountMembership{AccountID: "a-mode", UserID: "u-mode", Role: registry.MemberRoleOwner}); err != nil {
				t.Fatal(err)
			}
			if err := reg.Create(&registry.Tenant{ID: "t-mode", AccountID: "a-mode", State: registry.TenantStateSuspended, ManualHold: true, PlanVersion: "msp_starter"}); err != nil {
				t.Fatal(err)
			}
			_, private, err := ed25519.GenerateKey(rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			session, err := cpauth.NewService(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			cfg := &CPConfig{DataDir: dir, BaseURL: "https://cloud.example.com", AdminKey: "fixture-only", ControlPlaneMode: mode, TrialActivationPrivateKey: base64.StdEncoding.EncodeToString(private)}
			mux := http.NewServeMux()
			RegisterRoutes(mux, &Deps{Config: cfg, Registry: reg, MagicLinks: session})
			token, err := session.GenerateSessionToken("u-mode", "owner@example.test", time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			patch := func(body string) *httptest.ResponseRecorder {
				req := httptest.NewRequest(http.MethodPatch, "https://cloud.example.com/api/accounts/a-mode/tenants/t-mode", strings.NewReader(body))
				req.AddCookie(&http.Cookie{Name: cpauth.SessionCookieName, Value: token})
				res := httptest.NewRecorder()
				mux.ServeHTTP(res, req)
				return res
			}
			res := patch(`{"state":"active"}`)
			want := http.StatusConflict
			if cfg.IsMSPControlPlane() {
				want = http.StatusOK
			}
			if res.Code != want {
				t.Fatalf("mode %s resume = %d %s, want %d", mode, res.Code, res.Body.String(), want)
			}
			row, err := reg.Get("t-mode")
			if err != nil {
				t.Fatal(err)
			}
			if cfg.IsMSPControlPlane() {
				if row.State != registry.TenantStateActive || row.ManualHold {
					t.Fatalf("configured local resume lost: %+v", row)
				}
				if _, err := config.NewFileBillingStore(filepath.Join(cfg.TenantsDir(), row.ID)).GetBillingState("default"); err != nil {
					t.Fatal(err)
				}
			} else {
				if row.State != registry.TenantStateSuspended || !row.ManualHold {
					t.Fatalf("missing hosted billing recreated authority: %+v", row)
				}
				if again := patch(`{"state":"active","local_msp_billing":true}`); again.Code == http.StatusOK {
					t.Fatal("request field configured local billing authority")
				}
			}
		})
	}
}

// The workspace authorizes against its own org.json, so the registered member
// routes must carry a removal or demotion there, not only into the registry.
func TestRegisterRoutesMemberRemovalAndDemotionReachWorkspaceOrganization(t *testing.T) {
	dir := t.TempDir()
	reg, err := registry.NewTenantRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()
	const accountID, tenantID = "a-route-members", "t-route-members"
	if err := reg.CreateAccount(&registry.Account{ID: accountID, Kind: registry.AccountKindMSP}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	org := &models.Organization{ID: tenantID, DisplayName: "Client", Status: models.OrgStatusActive, CreatedAt: now, OwnerUserID: "u-owner", OwnerEmail: "owner@example.test"}
	for userID, role := range map[string]registry.MemberRole{"u-owner": registry.MemberRoleOwner, "u-removed": registry.MemberRoleAdmin, "u-demoted": registry.MemberRoleAdmin} {
		email := strings.TrimPrefix(userID, "u-") + "@example.test"
		if err := reg.CreateUser(&registry.User{ID: userID, Email: email}); err != nil {
			t.Fatal(err)
		}
		if err := reg.CreateMembership(&registry.AccountMembership{AccountID: accountID, UserID: userID, Role: role}); err != nil {
			t.Fatal(err)
		}
		org.Members = append(org.Members, models.OrganizationMember{UserID: userID, Email: email, Role: models.OrganizationRoleFromAccountRole(string(role)), AddedAt: now, AddedBy: "u-owner"})
	}
	if err := reg.Create(&registry.Tenant{ID: tenantID, AccountID: accountID, State: registry.TenantStateActive, PlanVersion: "msp_starter"}); err != nil {
		t.Fatal(err)
	}
	session, err := cpauth.NewService(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	cfg := &CPConfig{DataDir: dir, BaseURL: "https://cloud.example.com", AdminKey: "fixture-only", ControlPlaneMode: ControlPlaneModeProviderHostedMSP}
	workspace := config.NewMultiTenantPersistence(filepath.Join(cfg.TenantsDir(), tenantID))
	if err := workspace.SaveOrganization(org); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	RegisterRoutes(mux, &Deps{Config: cfg, Registry: reg, MagicLinks: session})
	token, err := session.GenerateSessionToken("u-owner", "owner@example.test", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	do := func(method, userID, body string, want int) {
		t.Helper()
		req := httptest.NewRequest(method, "https://cloud.example.com/api/accounts/"+accountID+"/members/"+userID, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: cpauth.SessionCookieName, Value: token})
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("%s %s = %d %s, want %d", method, userID, res.Code, res.Body.String(), want)
		}
	}

	do(http.MethodDelete, "u-removed", "", http.StatusNoContent)
	do(http.MethodPatch, "u-demoted", `{"role":"read_only"}`, http.StatusOK)

	stored, err := workspace.LoadOrganizationStrict(tenantID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.CanUserIDAccess("u-removed") {
		t.Fatalf("removed account member is still a workspace member: %+v", stored.Members)
	}
	if got := stored.GetMemberRoleByUserID("u-demoted"); got != models.OrgRoleViewer {
		t.Fatalf("demoted account member has workspace role %q, want %q", got, models.OrgRoleViewer)
	}
	if stored.OwnerUserID != "u-owner" || stored.GetMemberRoleByUserID("u-owner") != models.OrgRoleOwner {
		t.Fatalf("workspace owner changed: %q %+v", stored.OwnerUserID, stored.Members)
	}

	// Undoing a demotion and re-inviting a removed member restore workspace access.
	do(http.MethodPatch, "u-demoted", `{"role":"admin"}`, http.StatusOK)
	inviteReq := httptest.NewRequest(http.MethodPost, "https://cloud.example.com/api/accounts/"+accountID+"/members", strings.NewReader(`{"email":"removed@example.test","role":"tech"}`))
	inviteReq.AddCookie(&http.Cookie{Name: cpauth.SessionCookieName, Value: token})
	inviteRes := httptest.NewRecorder()
	mux.ServeHTTP(inviteRes, inviteReq)
	if inviteRes.Code != http.StatusCreated {
		t.Fatalf("POST re-invite = %d %s, want %d", inviteRes.Code, inviteRes.Body.String(), http.StatusCreated)
	}

	stored, err = workspace.LoadOrganizationStrict(tenantID)
	if err != nil {
		t.Fatal(err)
	}
	if got := stored.GetMemberRoleByUserID("u-demoted"); got != models.OrgRoleAdmin {
		t.Fatalf("restored admin has workspace role %q, want %q", got, models.OrgRoleAdmin)
	}
	if got := stored.GetMemberRoleByUserID("u-removed"); got != models.OrgRoleEditor {
		t.Fatalf("re-invited member has workspace role %q, want %q", got, models.OrgRoleEditor)
	}
}

func TestRootPathRedirectsToPortalAndUnknownPathReturns404(t *testing.T) {
	dir := t.TempDir()
	reg, err := registry.NewTenantRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()

	mux := http.NewServeMux()
	RegisterRoutes(mux, &Deps{
		Config:   &CPConfig{DataDir: dir, BaseURL: "https://cloud.example.com", AdminKey: "fixture-only"},
		Registry: reg,
	})

	rootRes := httptest.NewRecorder()
	mux.ServeHTTP(rootRes, httptest.NewRequest(http.MethodGet, "https://cloud.example.com/", nil))
	if rootRes.Code != http.StatusFound {
		t.Fatalf("GET / = %d, want %d", rootRes.Code, http.StatusFound)
	}
	if loc := rootRes.Header().Get("Location"); loc != "/portal" {
		t.Fatalf("GET / Location = %q, want %q", loc, "/portal")
	}

	unknownRes := httptest.NewRecorder()
	mux.ServeHTTP(unknownRes, httptest.NewRequest(http.MethodGet, "https://cloud.example.com/does-not-exist", nil))
	if unknownRes.Code != http.StatusNotFound {
		t.Fatalf("GET /does-not-exist = %d, want %d", unknownRes.Code, http.StatusNotFound)
	}
}
