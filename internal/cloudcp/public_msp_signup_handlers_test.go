package cloudcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	stripe "github.com/stripe/stripe-go/v82"
)

const (
	testMSPSoloPriceID    = "price_1UJ75UBrHBocJIGHqBDmsXep"
	testMSPStarterPriceID = "price_1T5kgTBrHBocJIGHjOs15LI2"
	testMSPGrowthPriceID  = "price_1T5kgVBrHBocJIGHulNsCTb1"
	testMSPScalePriceID   = "price_1T5kgWBrHBocJIGHo40iFeRd"
)

func TestParseMSPTier(t *testing.T) {
	tests := []struct {
		input  string
		want   mspTier
		wantOK bool
	}{
		{"", "", true},
		{"solo", mspTierSolo, true},
		{"SOLO", mspTierSolo, true},
		{"starter", mspTierStarter, true},
		{"STARTER", mspTierStarter, true},
		{" Growth ", mspTierGrowth, true},
		{"growth", mspTierGrowth, true},
		{"scale", mspTierScale, true},
		{"SCALE", mspTierScale, true},
		{"power", "", false},
		{"max", "", false},
		{"enterprise", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got, ok := parseMSPTier(tt.input)
			if ok != tt.wantOK {
				t.Fatalf("parseMSPTier(%q) ok=%v, want %v", tt.input, ok, tt.wantOK)
			}
			if got != tt.want {
				t.Fatalf("parseMSPTier(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestPriceIDForMSPTier(t *testing.T) {
	h := NewPublicCloudSignupHandlers(&CPConfig{
		CloudMSPSoloPriceID:    testMSPSoloPriceID,
		CloudMSPStarterPriceID: testMSPStarterPriceID,
		CloudMSPGrowthPriceID:  testMSPGrowthPriceID,
		CloudMSPScalePriceID:   testMSPScalePriceID,
	}, nil, nil, nil)

	tests := []struct {
		tier mspTier
		want string
	}{
		{mspTierSolo, testMSPSoloPriceID},
		{mspTierStarter, testMSPStarterPriceID},
		{mspTierGrowth, testMSPGrowthPriceID},
		{mspTierScale, testMSPScalePriceID},
	}
	for _, tt := range tests {
		t.Run(string(tt.tier), func(t *testing.T) {
			got, ok := h.priceIDForMSPTier(tt.tier)
			if !ok || got != tt.want {
				t.Fatalf("priceIDForMSPTier(%q) = (%q,%v), want (%q,true)", tt.tier, got, ok, tt.want)
			}
		})
	}
}

func TestMSPSignupPageRendersUnavailableWhenNoTierConfigured(t *testing.T) {
	h := NewPublicCloudSignupHandlers(&CPConfig{}, nil, nil, nil)
	req := httptest.NewRequest(http.MethodGet, "/cloud/msp/signup", nil)
	rec := httptest.NewRecorder()

	h.HandleMSPSignupPage(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d, want %d", rec.Code, http.StatusOK)
	}
	body := rec.Body.String()
	if strings.Contains(body, "<form") {
		t.Fatal("expected no signup form when no MSP tier is configured")
	}
	if !strings.Contains(body, "not open yet") {
		t.Fatalf("expected unavailable notice, got %q", body)
	}
}

func TestMSPSignupPageRendersHiddenInputWhenSingleTierConfigured(t *testing.T) {
	h := NewPublicCloudSignupHandlers(&CPConfig{
		CloudMSPSoloPriceID: testMSPSoloPriceID,
		CloudMSPTrialDays:   14,
	}, nil, nil, nil)
	req := httptest.NewRequest(http.MethodGet, "/cloud/msp/signup", nil)
	rec := httptest.NewRecorder()

	h.HandleMSPSignupPage(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d, want %d", rec.Code, http.StatusOK)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "<form") {
		t.Fatal("expected signup form when Solo is configured")
	}
	if !strings.Contains(body, "Start Hosted Pulse MSP") {
		t.Fatal("expected hosted MSP heading")
	}
	if !strings.Contains(body, "14 days free") || !strings.Contains(body, "Card required") || !strings.Contains(body, "renews monthly") {
		t.Fatal("expected visible trial length")
	}
	if strings.Contains(body, `type="radio"`) {
		t.Fatal("expected no tier radios when only one MSP tier is configured")
	}
	if !strings.Contains(body, `type="hidden" name="tier" value="solo"`) {
		t.Fatal("expected hidden solo tier input")
	}
}

func TestMSPSignupPageRendersRadiosWhenMultipleTiersConfigured(t *testing.T) {
	h := NewPublicCloudSignupHandlers(&CPConfig{
		CloudMSPSoloPriceID:    testMSPSoloPriceID,
		CloudMSPStarterPriceID: testMSPStarterPriceID,
		CloudMSPGrowthPriceID:  testMSPGrowthPriceID,
		CloudMSPScalePriceID:   testMSPScalePriceID,
		CloudMSPTrialDays:      14,
	}, nil, nil, nil)
	req := httptest.NewRequest(http.MethodGet, "/cloud/msp/signup?tier=growth", nil)
	rec := httptest.NewRecorder()

	h.HandleMSPSignupPage(rec, req)

	body := rec.Body.String()
	if !strings.Contains(body, `type="radio" name="tier" value="solo"`) {
		t.Fatal("expected Solo radio option")
	}
	if !strings.Contains(body, `type="radio" name="tier" value="growth" checked`) {
		t.Fatal("expected Growth radio option pre-selected")
	}
	if !strings.Contains(body, "up to 3 client workspaces, $69/mo") {
		t.Fatal("expected Solo pricing copy")
	}
	if !strings.Contains(body, "up to 40 client workspaces, $399/mo") {
		t.Fatal("expected Scale pricing copy")
	}
}

func TestMSPSignupPostWithTrialSetsStripeTrialAndMetadata(t *testing.T) {
	h := NewPublicCloudSignupHandlers(&CPConfig{
		BaseURL:             "https://cloud.example.com",
		StripeAPIKey:        "sk_test_123",
		CloudMSPSoloPriceID: testMSPSoloPriceID,
		CloudMSPTrialDays:   14,
	}, nil, nil, nil)

	var captured *stripe.CheckoutSessionParams
	h.createCheckoutSession = func(params *stripe.CheckoutSessionParams) (*stripe.CheckoutSession, error) {
		captured = params
		return &stripe.CheckoutSession{URL: "https://checkout.stripe.com/c/pay/cs_msp_trial"}, nil
	}

	form := url.Values{"email": {"owner@example.com"}, "org_name": {"Quesys MSP"}, "workspace": {"North site"}}
	req := httptest.NewRequest(http.MethodPost, "/cloud/msp/signup", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()

	h.HandleMSPSignupPage(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status=%d, want %d body=%q", rec.Code, http.StatusSeeOther, rec.Body.String())
	}
	if loc := rec.Header().Get("Location"); loc != "https://checkout.stripe.com/c/pay/cs_msp_trial" {
		t.Fatalf("location=%q, want stripe URL", loc)
	}
	if captured == nil || captured.SubscriptionData == nil || captured.SubscriptionData.TrialPeriodDays == nil {
		t.Fatal("expected Stripe TrialPeriodDays to be set")
	}
	if *captured.SubscriptionData.TrialPeriodDays != 14 {
		t.Fatalf("trial_period_days=%d, want 14", *captured.SubscriptionData.TrialPeriodDays)
	}
	if captured.Metadata["account_display_name"] != "Quesys MSP" || captured.Metadata["display_name"] != "North site" {
		t.Fatal("first workspace label must be separate from the provider")
	}
	if strings.Contains(*captured.CancelURL, "North") || strings.Contains(*captured.SuccessURL, "North") {
		t.Fatal("workspace label must stay out of return URLs")
	}
	if got := captured.Metadata["account_kind"]; got != "msp" {
		t.Fatalf("account_kind=%q, want msp", got)
	}
	if got := captured.Metadata["plan_version"]; got != "msp_solo" {
		t.Fatalf("plan_version=%q, want msp_solo", got)
	}
	if got := captured.Metadata[checkoutBillingModeMetadataKey]; got != checkoutBillingModeTrial {
		t.Fatalf("checkout_billing_mode=%q, want %q", got, checkoutBillingModeTrial)
	}
}

func TestMSPSignupPostAllFourTiersSelfServeAndImmediateWhenTrialZero(t *testing.T) {
	cfg := &CPConfig{
		BaseURL:                "https://cloud.example.com",
		StripeAPIKey:           "sk_test_123",
		CloudMSPSoloPriceID:    testMSPSoloPriceID,
		CloudMSPStarterPriceID: testMSPStarterPriceID,
		CloudMSPGrowthPriceID:  testMSPGrowthPriceID,
		CloudMSPScalePriceID:   testMSPScalePriceID,
		CloudMSPTrialDays:      0,
	}
	tests := []struct {
		tier        string
		wantPriceID string
		wantPlan    string
	}{
		{"", testMSPSoloPriceID, "msp_solo"},
		{"solo", testMSPSoloPriceID, "msp_solo"},
		{"starter", testMSPStarterPriceID, "msp_starter"},
		{"growth", testMSPGrowthPriceID, "msp_growth"},
		{"scale", testMSPScalePriceID, "msp_scale"},
	}
	for _, tt := range tests {
		t.Run("tier="+tt.tier, func(t *testing.T) {
			h := NewPublicCloudSignupHandlers(cfg, nil, nil, nil)
			var captured *stripe.CheckoutSessionParams
			h.createCheckoutSession = func(params *stripe.CheckoutSessionParams) (*stripe.CheckoutSession, error) {
				captured = params
				return &stripe.CheckoutSession{URL: "https://checkout.stripe.com/test"}, nil
			}
			form := url.Values{"email": {"o@example.com"}, "org_name": {"Quesys MSP"}, "tier": {tt.tier}}
			req := httptest.NewRequest(http.MethodPost, "/cloud/msp/signup", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rec := httptest.NewRecorder()
			h.HandleMSPSignupPage(rec, req)

			if rec.Code != http.StatusSeeOther {
				t.Fatalf("status=%d, want %d body=%q", rec.Code, http.StatusSeeOther, rec.Body.String())
			}
			if captured.SubscriptionData != nil {
				t.Fatalf("expected no trial when CloudMSPTrialDays=0, got %+v", captured.SubscriptionData)
			}
			if got := *captured.LineItems[0].Price; got != tt.wantPriceID {
				t.Fatalf("price_id=%q, want %q", got, tt.wantPriceID)
			}
			if got := captured.Metadata["plan_version"]; got != tt.wantPlan {
				t.Fatalf("plan_version=%q, want %q", got, tt.wantPlan)
			}
			if got := captured.Metadata[checkoutBillingModeMetadataKey]; got != checkoutBillingModeImmediate {
				t.Fatalf("checkout_billing_mode=%q, want %q", got, checkoutBillingModeImmediate)
			}
		})
	}
}

func TestMSPSignupPostUnconfiguredTierReturns400(t *testing.T) {
	h := NewPublicCloudSignupHandlers(&CPConfig{
		BaseURL:             "https://cloud.example.com",
		StripeAPIKey:        "sk_test_123",
		CloudMSPSoloPriceID: testMSPSoloPriceID,
	}, nil, nil, nil)

	form := url.Values{"email": {"o@example.com"}, "org_name": {"Quesys MSP"}, "tier": {"scale"}}
	req := httptest.NewRequest(http.MethodPost, "/cloud/msp/signup", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.HandleMSPSignupPage(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d, want %d body=%q", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "MSP Scale is not currently available") {
		t.Fatalf("expected tier-unavailable message, got %q", rec.Body.String())
	}
}

func TestMSPSignupRejectsCloudPriceMisconfiguration(t *testing.T) {
	h := NewPublicCloudSignupHandlers(&CPConfig{
		BaseURL:                "https://cloud.example.com",
		StripeAPIKey:           "sk_test_123",
		CloudMSPStarterPriceID: testCloudStarterPriceID, // cloud_starter, not msp_*
	}, nil, nil, nil)

	stripeCalled := false
	h.createCheckoutSession = func(_ *stripe.CheckoutSessionParams) (*stripe.CheckoutSession, error) {
		stripeCalled = true
		return &stripe.CheckoutSession{URL: "https://checkout.stripe.com/test"}, nil
	}

	form := url.Values{"email": {"o@example.com"}, "org_name": {"Quesys MSP"}, "tier": {"starter"}}
	req := httptest.NewRequest(http.MethodPost, "/cloud/msp/signup", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.HandleMSPSignupPage(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status=%d, want %d", rec.Code, http.StatusBadGateway)
	}
	if stripeCalled {
		t.Fatal("expected cloud-price misconfiguration to fail closed before calling Stripe")
	}
}

func TestMSPSignupAPICreatesCheckoutForConfiguredGrowthAndRejectsUnconfiguredScale(t *testing.T) {
	h := NewPublicCloudSignupHandlers(&CPConfig{
		BaseURL:               "https://cloud.example.com",
		StripeAPIKey:          "sk_test_123",
		CloudMSPGrowthPriceID: testMSPGrowthPriceID,
		CloudMSPTrialDays:     14,
	}, nil, nil, nil)

	var captured *stripe.CheckoutSessionParams
	h.createCheckoutSession = func(params *stripe.CheckoutSessionParams) (*stripe.CheckoutSession, error) {
		captured = params
		return &stripe.CheckoutSession{URL: "https://checkout.stripe.com/c/pay/cs_api"}, nil
	}

	req := httptest.NewRequest(http.MethodPost, "/api/public/msp/signup", strings.NewReader(`{"email":"o@example.com","org_name":"Quesys MSP","tier":"growth"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.HandleMSPPublicSignup(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status=%d, want %d body=%q", rec.Code, http.StatusCreated, rec.Body.String())
	}
	if captured == nil || *captured.LineItems[0].Price != testMSPGrowthPriceID {
		t.Fatalf("expected growth price ID, got %+v", captured)
	}
	if captured.SubscriptionData == nil || *captured.SubscriptionData.TrialPeriodDays != 14 {
		t.Fatalf("expected 14-day trial, got %+v", captured.SubscriptionData)
	}

	req2 := httptest.NewRequest(http.MethodPost, "/api/public/msp/signup", strings.NewReader(`{"email":"o@example.com","org_name":"Quesys MSP","tier":"scale"}`))
	req2.Header.Set("Content-Type", "application/json")
	rec2 := httptest.NewRecorder()
	h.HandleMSPPublicSignup(rec2, req2)
	if rec2.Code != http.StatusBadRequest {
		t.Fatalf("status=%d, want %d body=%q", rec2.Code, http.StatusBadRequest, rec2.Body.String())
	}
	var payload map[string]any
	if err := json.NewDecoder(rec2.Body).Decode(&payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got := asString(payload["code"]); got != "tier_unavailable" {
		t.Fatalf("code=%q, want tier_unavailable", got)
	}
}

func TestMSPSignupCompleteRendersHandoff(t *testing.T) {
	h := NewPublicCloudSignupHandlers(&CPConfig{}, nil, nil, nil)
	req := httptest.NewRequest(http.MethodGet, "/cloud/msp/signup/complete", nil)
	rec := httptest.NewRecorder()

	h.HandleMSPSignupComplete(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d, want %d", rec.Code, http.StatusOK)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Check your work email") {
		t.Fatal("expected completion heading")
	}
}

func TestMSPSignupExplainsWorkspaceAndAgentPlacement(t *testing.T) {
	h := NewPublicCloudSignupHandlers(&CPConfig{CloudMSPSoloPriceID: testMSPSoloPriceID}, nil, nil, nil)
	for path, handler := range map[string]http.HandlerFunc{
		"/cloud/msp/signup":          h.HandleMSPSignupPage,
		"/cloud/msp/signup/complete": h.HandleMSPSignupComplete,
	} {
		rec := httptest.NewRecorder()
		handler(rec, httptest.NewRequest(http.MethodGet, path, nil))
		body := rec.Body.String()
		for _, term := range []string{"Install agents", "Proxmox VE node", "Proxmox Backup Server"} {
			if !strings.Contains(body, term) {
				t.Errorf("%s missing %q", path, term)
			}
		}
		if strings.Contains(body, "days free") || strings.Contains(body, "Nothing due today") {
			t.Errorf("%s promises a trial when billing starts immediately", path)
		}
	}
}

func TestMSPSignupCancelURLPreservesTier(t *testing.T) {
	h := NewPublicCloudSignupHandlers(&CPConfig{
		BaseURL:                "https://cloud.example.com",
		StripeAPIKey:           "sk_test_123",
		CloudMSPStarterPriceID: testMSPStarterPriceID,
		CloudMSPGrowthPriceID:  testMSPGrowthPriceID,
	}, nil, nil, nil)

	var cancelURL string
	h.createCheckoutSession = func(params *stripe.CheckoutSessionParams) (*stripe.CheckoutSession, error) {
		if params.CancelURL != nil {
			cancelURL = *params.CancelURL
		}
		return &stripe.CheckoutSession{URL: "https://checkout.stripe.com/test"}, nil
	}

	form := url.Values{"email": {"o@example.com"}, "org_name": {"Quesys MSP"}, "tier": {"growth"}}
	req := httptest.NewRequest(http.MethodPost, "/cloud/msp/signup", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.HandleMSPSignupPage(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status=%d, want %d", rec.Code, http.StatusSeeOther)
	}
	parsed, err := url.Parse(cancelURL)
	if err != nil {
		t.Fatalf("parse cancel URL: %v", err)
	}
	if got := parsed.Query().Get("tier"); got != "growth" {
		t.Fatalf("cancel URL tier=%q, want growth (URL: %s)", got, cancelURL)
	}
}

func TestMSPSignupAndCompletePagesLinkToPortal(t *testing.T) {
	h := NewPublicCloudSignupHandlers(&CPConfig{
		BaseURL:             "https://cloud.example.com",
		StripeAPIKey:        "sk_test_123",
		CloudMSPSoloPriceID: testMSPSoloPriceID,
		CloudMSPTrialDays:   14,
	}, nil, nil, nil)

	signupRec := httptest.NewRecorder()
	h.HandleMSPSignupPage(signupRec, httptest.NewRequest(http.MethodGet, "/cloud/msp/signup", nil))
	if signupRec.Code != http.StatusOK || !strings.Contains(signupRec.Body.String(), `href="/portal"`) {
		t.Fatalf("expected /cloud/msp/signup to link to /portal (status=%d)", signupRec.Code)
	}

	completeRec := httptest.NewRecorder()
	h.HandleMSPSignupComplete(completeRec, httptest.NewRequest(http.MethodGet, "/cloud/msp/signup/complete", nil))
	if completeRec.Code != http.StatusOK || !strings.Contains(completeRec.Body.String(), `href="/portal"`) {
		t.Fatalf("expected /cloud/msp/signup/complete to link to /portal (status=%d)", completeRec.Code)
	}
}
