package licensing

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func signTestGrantJWT(t *testing.T, priv ed25519.PrivateKey, claims GrantClaims) string {
	t.Helper()
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"EdDSA","typ":"JWT"}`))
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal grant claims: %v", err)
	}
	payloadEnc := base64.RawURLEncoding.EncodeToString(payload)
	signingInput := header + "." + payloadEnc
	sig := ed25519.Sign(priv, []byte(signingInput))
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestTierCompanionPreservesCommunityAndExcludesProAndMobile(t *testing.T) {
	if got := GetTierDisplayName(TierCompanion); got != "Cloud Companion" {
		t.Fatalf("GetTierDisplayName(TierCompanion) = %q, want Cloud Companion", got)
	}
	if !IsSelfHostedCoreMonitoringUncappedTier(TierCompanion) {
		t.Fatal("TierCompanion must be uncapped for self-hosted core monitoring")
	}
	if !IsSelfHostedCoreMonitoringUncappedPlanVersion(PlanKeyCompanionTrial) {
		t.Fatal("companion_trial must be uncapped for self-hosted core monitoring")
	}

	// Must keep every Community capability plus FeatureRelay.
	for _, f := range append(append([]string(nil), TierFeatures[TierFree]...), FeatureRelay) {
		if !TierHasFeature(TierCompanion, f) {
			t.Errorf("TierCompanion missing expected feature %q", f)
		}
	}

	// Must exclude retired mobile/push and Pro-only features.
	for _, excluded := range []string{
		FeatureMobileApp,
		FeaturePushNotifications,
		FeatureAIAutoFix,
		FeatureRBAC,
		FeatureAuditLogging,
		FeatureAgentProfiles,
		FeatureAdvancedReporting,
	} {
		if TierHasFeature(TierCompanion, excluded) {
			t.Errorf("TierCompanion unexpectedly includes %q", excluded)
		}
	}
}

func TestCompanionTrialBypassesLocalGraceOnExpiry(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	origKey := currentPublicKey()
	SetPublicKey(pub)
	t.Cleanup(func() { SetPublicKey(origKey) })

	now := time.Now().UTC()
	activeEnd := now.Add(72 * time.Hour).Unix()
	activePeriodEnd := now.Add(14 * 24 * time.Hour).Unix()

	activeClaims := GrantClaims{
		Issuer:           "pulse-license",
		Audience:         "pulse-relay",
		LicenseID:        "lic_trial_active",
		InstallationID:   "inst_trial_1",
		LicenseVersion:   1,
		State:            "active",
		Tier:             string(TierCompanion),
		PlanKey:          PlanKeyCompanionTrial,
		Features:         TierFeatures[TierCompanion],
		IssuedAt:         now.Add(-time.Hour).Unix(),
		ExpiresAt:        activeEnd,
		CurrentPeriodEnd: activePeriodEnd,
		JTI:              "grt_active",
		Email:            "trial@example.com",
	}

	svc := NewService()
	lic := grantClaimsToLicenseWithContinuity(&activeClaims, signTestGrantJWT(t, priv, activeClaims), ActivationContinuity{})
	svc.mu.Lock()
	svc.license = lic
	svc.mu.Unlock()

	if got := svc.SubscriptionState(); got != string(SubStateTrial) {
		t.Fatalf("active companion_trial state = %q, want %q", got, SubStateTrial)
	}
	status := svc.Status()
	if !status.Valid || status.InGracePeriod {
		t.Fatalf("active trial status = %+v, want valid and not in grace", status)
	}
	if !svc.HasFeature(FeatureRelay) {
		t.Fatal("active companion_trial should grant FeatureRelay")
	}
	if svc.HasFeature(FeatureRBAC) {
		t.Fatal("active companion_trial must not grant FeatureRBAC")
	}

	// Once expired (even 1 minute ago, well inside DefaultGracePeriod), trial must
	// revert immediately to SubStateExpired with zero offline grace.
	expiredClaims := activeClaims
	expiredClaims.ExpiresAt = now.Add(-time.Minute).Unix()
	expiredClaims.CurrentPeriodEnd = now.Add(-time.Minute).Unix()
	expiredLic := grantClaimsToLicenseWithContinuity(&expiredClaims, signTestGrantJWT(t, priv, expiredClaims), ActivationContinuity{})
	svc.mu.Lock()
	svc.license = expiredLic
	svc.mu.Unlock()

	if got := svc.SubscriptionState(); got != string(SubStateExpired) {
		t.Fatalf("expired companion_trial state = %q, want %q (must bypass local grace)", got, SubStateExpired)
	}
	expiredStatus := svc.Status()
	if expiredStatus.Valid || expiredStatus.InGracePeriod {
		t.Fatalf("expired trial status = %+v, want invalid and no grace", expiredStatus)
	}
	if svc.HasFeature(FeatureRelay) {
		t.Fatal("expired companion_trial must not retain FeatureRelay")
	}
	if !svc.HasFeature(FeatureSSO) || !svc.HasFeature(FeatureLongTermMetrics) {
		t.Fatal("expired companion_trial must retain Community features")
	}
}

func TestServiceCompanionTrialRequestAndConfirmFlow(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	origKey := currentPublicKey()
	SetPublicKey(pub)
	t.Cleanup(func() { SetPublicKey(origKey) })

	var capturedRequestFP string
	var capturedConfirmFP string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/trials/companion/request":
			var body CompanionTrialRequest
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode trial request: %v", err)
			}
			capturedRequestFP = body.InstanceFingerprint
			_ = json.NewEncoder(w).Encode(CompanionTrialRequestResponse{
				Status:           "code_sent",
				Message:          "Verification code sent",
				ExpiresInSeconds: 900,
			})
		case "/v1/trials/companion/confirm":
			var body CompanionTrialConfirmRequest
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode trial confirm: %v", err)
			}
			capturedConfirmFP = body.InstanceFingerprint
			if body.Code != "123456" {
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]any{"code": "INVALID_CODE", "message": "Invalid verification code"},
				})
				return
			}
			now := time.Now().UTC()
			periodEnd := now.Add(14 * 24 * time.Hour)
			grantExp := now.Add(72 * time.Hour)
			claims := GrantClaims{
				Issuer:           "pulse-license",
				Audience:         "pulse-relay",
				LicenseID:        "lic_comp_trial_1",
				InstallationID:   "inst_comp_1",
				LicenseVersion:   1,
				State:            "active",
				Tier:             string(TierCompanion),
				PlanKey:          PlanKeyCompanionTrial,
				Features:         TierFeatures[TierCompanion],
				IssuedAt:         now.Unix(),
				ExpiresAt:        grantExp.Unix(),
				CurrentPeriodEnd: periodEnd.Unix(),
				JTI:              "grt_comp_1",
				Email:            body.Email,
			}
			grantJWT := signTestGrantJWT(t, priv, claims)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(ActivateInstallationResponse{
				License: ActivateResponseLicense{
					LicenseID:        "lic_comp_trial_1",
					State:            "active",
					Tier:             string(TierCompanion),
					Features:         TierFeatures[TierCompanion],
					LicenseVersion:   1,
					CurrentPeriodEnd: periodEnd.Format(time.RFC3339),
				},
				Installation: ActivateResponseInstallation{
					InstallationID:    "inst_comp_1",
					InstallationToken: "pit_live_trial_token",
					Status:            "active",
				},
				Grant: GrantEnvelope{
					JWT:       grantJWT,
					JTI:       "grt_comp_1",
					ExpiresAt: grantExp.Format(time.RFC3339),
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	persistence, err := NewPersistence(t.TempDir())
	if err != nil {
		t.Fatalf("NewPersistence failed: %v", err)
	}
	svc := NewService()
	svc.SetPersistence(persistence)
	svc.SetLicenseServerClient(NewLicenseServerClient(srv.URL))

	reqResp, err := svc.RequestCompanionTrial(context.Background(), "user@example.com")
	if err != nil {
		t.Fatalf("RequestCompanionTrial failed: %v", err)
	}
	if reqResp.Status != "code_sent" {
		t.Fatalf("unexpected request status %q", reqResp.Status)
	}
	if capturedRequestFP == "" {
		t.Fatal("expected stable instance fingerprint on trial request")
	}

	lic, err := svc.ConfirmCompanionTrial(context.Background(), "user@example.com", "123456")
	if err != nil {
		t.Fatalf("ConfirmCompanionTrial failed: %v", err)
	}
	if capturedConfirmFP != capturedRequestFP {
		t.Fatalf("fingerprint changed between request (%q) and confirm (%q)", capturedRequestFP, capturedConfirmFP)
	}
	if lic.Claims.Tier != TierCompanion || lic.Claims.SubState != SubStateTrial {
		t.Fatalf("activated trial claims = tier:%q substate:%q, want companion/trial", lic.Claims.Tier, lic.Claims.SubState)
	}
	if !svc.HasFeature(FeatureRelay) || !svc.HasFeature(FeatureSSO) {
		t.Fatal("confirmed trial must grant relay and Community features")
	}
	if svc.HasFeature(FeatureRBAC) {
		t.Fatal("confirmed trial must not grant Pro features")
	}
}
