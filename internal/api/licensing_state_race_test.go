package api

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	pkglicensing "github.com/rcourtman/pulse-go-rewrite/pkg/licensing"
	licensetestsupport "github.com/rcourtman/pulse-go-rewrite/pkg/licensing/testsupport"
)

type heldHostedRefresh struct {
	handlers *LicenseHandlers
	store    *config.FileBillingStore
	lease    func() string
	entered  chan struct{}
	release  chan struct{}
}

// newHeldHostedRefresh saves a hosted lease that needs no immediate refresh
// and a control plane that holds its answer until the test releases it.
func newHeldHostedRefresh(t *testing.T, status int) *heldHostedRefresh {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(pkglicensing.TrialActivationPublicKeyEnvVar, base64.StdEncoding.EncodeToString(pub))
	lease := func() string {
		return issueTrialEntitlementLease(t, priv, "default", "pulse.example.com", "owner@example.com", time.Now())
	}
	answer := lease()
	held := &heldHostedRefresh{lease: lease, entered: make(chan struct{}), release: make(chan struct{})}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(held.entered)
		<-held.release
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		_ = json.NewEncoder(w).Encode(hostedTrialLeaseRefreshResponse{EntitlementJWT: answer})
	}))
	t.Cleanup(server.Close)

	baseDir := t.TempDir()
	mtp := config.NewMultiTenantPersistence(baseDir)
	if _, err := mtp.GetPersistence("default"); err != nil {
		t.Fatal(err)
	}
	held.store = config.NewFileBillingStore(baseDir)
	held.save(t, "etr_first")
	held.handlers = NewLicenseHandlers(mtp, false, &config.Config{
		PublicURL:         "https://pulse.example.com",
		ProTrialSignupURL: server.URL + "/start-pro-trial",
	})
	t.Cleanup(held.handlers.StopAllBackgroundLoops)
	return held
}

func (held *heldHostedRefresh) save(t *testing.T, refreshToken string) {
	t.Helper()
	startedAt := time.Now().Unix()
	if err := held.store.SaveBillingState("default", &pkglicensing.BillingState{
		EntitlementJWT:          held.lease(),
		EntitlementRefreshToken: refreshToken,
		TrialStartedAt:          &startedAt,
	}); err != nil {
		t.Fatal(err)
	}
}

// refreshWhile runs change while the control plane is answering a refresh.
func (held *heldHostedRefresh) refreshWhile(t *testing.T, change func()) *pkglicensing.BillingState {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _ = held.handlers.refreshHostedEntitlementLeaseOnce("default", nil)
	}()
	<-held.entered
	change()
	close(held.release)
	<-done
	state, err := held.store.GetBillingState("default")
	if err != nil {
		t.Fatal(err)
	}
	if state == nil {
		t.Fatal("billing state is missing")
	}
	return state
}

func clearLicenseForTest(t *testing.T, h *LicenseHandlers) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.HandleClearLicense(rec, httptest.NewRequest(http.MethodPost, "/api/license/clear", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("clear license: status %d", rec.Code)
	}
}

func TestHostedRefreshDoesNotBringBackAClearedLicense(t *testing.T) {
	held := newHeldHostedRefresh(t, http.StatusOK)
	state := held.refreshWhile(t, func() { clearLicenseForTest(t, held.handlers) })
	if state.EntitlementRefreshToken != "" || state.EntitlementJWT != "" || state.SubscriptionState != pkglicensing.SubStateExpired {
		t.Fatalf("cleared license came back: subscription_state=%q has_lease=%v", state.SubscriptionState, state.EntitlementJWT != "")
	}
}

func TestHostedRefreshKeepsBillingChangesMadeMeanwhile(t *testing.T) {
	held := newHeldHostedRefresh(t, http.StatusOK)
	grantedAt := time.Now().Add(-time.Hour).Unix()
	state := held.refreshWhile(t, func() {
		current, err := held.store.GetBillingState("default")
		if err != nil {
			t.Fatal(err)
		}
		current.OverflowGrantedAt = &grantedAt
		if err := held.store.SaveBillingState("default", current); err != nil {
			t.Fatal(err)
		}
	})
	if state.OverflowGrantedAt == nil || *state.OverflowGrantedAt != grantedAt {
		t.Fatal("a refreshed lease discarded a billing change made during the request")
	}
	if state.EntitlementRefreshToken != "etr_first" {
		t.Fatal("refresh lost the saved refresh token")
	}
}

func TestHostedRefreshRejectionKeepsAReplacementEntitlement(t *testing.T) {
	held := newHeldHostedRefresh(t, http.StatusUnauthorized)
	state := held.refreshWhile(t, func() { held.save(t, "etr_second") })
	if state.EntitlementRefreshToken != "etr_second" || state.EntitlementJWT == "" {
		t.Fatal("rejecting the previous refresh token removed the entitlement that replaced it")
	}
}

func TestStoppingHostedRefreshDoesNotWaitForARestartedLoop(t *testing.T) {
	held := newHeldHostedRefresh(t, http.StatusOK)
	h := held.handlers

	// Every licensed request starts the loop again while it has an entitlement.
	quit := make(chan struct{})
	starterDone := make(chan struct{})
	go func() {
		defer close(starterDone)
		for {
			select {
			case <-quit:
				return
			default:
				h.startHostedEntitlementRefreshLoop("default")
			}
		}
	}()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		for range 200 {
			for !h.hostedEntitlementRefreshLoop("default").isRunning() {
				runtime.Gosched()
			}
			h.stopHostedEntitlementRefreshLoop("default")
		}
	}()
	select {
	case <-stopped:
		close(quit)
		<-starterDone
	case <-time.After(5 * time.Second):
		close(quit)
		<-starterDone
		// Let the loop that is being waited for end, so the cleanup can run.
		h.hostedEntitlementRefreshLoop("default").cancel()
		t.Fatal("stop waited for a loop that was started after it")
	}
}

func TestClearLicenseEndsLegacyMigrationRetry(t *testing.T) {
	t.Setenv("PULSE_LICENSE_DEV_MODE", "false")
	grantJWT, grantPublicKey, err := licensetestsupport.GenerateGrantJWTForTesting(pkglicensing.GrantClaims{
		LicenseID:      "lic_retry",
		LicenseVersion: 1,
		Tier:           "pro",
		State:          "active",
		IssuedAt:       time.Now().Unix(),
		ExpiresAt:      time.Now().Add(72 * time.Hour).Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}
	pkglicensing.SetPublicKey(grantPublicKey)
	t.Cleanup(func() { pkglicensing.SetPublicKey(nil) })

	entered := make(chan struct{})
	release := make(chan struct{})
	boot := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if handleTestInstallationStatus(w, r, 1) {
			return
		}
		if boot {
			boot = false
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": "service_unavailable", "message": "unavailable", "retryable": true})
			return
		}
		close(entered)
		<-release
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(pkglicensing.ActivateInstallationResponse{
			License:      pkglicensing.ActivateResponseLicense{LicenseID: "lic_retry", State: "active", Tier: "pro"},
			Installation: pkglicensing.ActivateResponseInstallation{InstallationID: "inst_retry", InstallationToken: "pit_live_retry", Status: "active"},
			Grant:        pkglicensing.GrantEnvelope{JWT: grantJWT, JTI: "grant_retry", ExpiresAt: time.Now().Add(72 * time.Hour).UTC().Format(time.RFC3339)},
		})
	}))
	defer server.Close()
	t.Setenv("PULSE_LICENSE_SERVER_URL", server.URL)

	mtp := config.NewMultiTenantPersistence(t.TempDir())
	cp, err := mtp.GetPersistence("default")
	if err != nil {
		t.Fatal(err)
	}
	legacyJWT, err := licensetestsupport.GenerateLicenseForTesting("retry@example.com", pkglicensing.TierPro, 365*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	persistence, err := pkglicensing.NewPersistence(cp.GetConfigDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := persistence.Save(legacyJWT); err != nil {
		t.Fatal(err)
	}

	h := NewLicenseHandlers(mtp, false)
	h.legacyExchangeRetrySchedule = []time.Duration{time.Millisecond}
	t.Cleanup(h.StopAllBackgroundLoops)
	svc := h.Service(context.WithValue(context.Background(), OrgIDContextKey, "default"))
	<-entered

	// The exchange is answered while the license is being removed.
	retry, _ := h.legacyExchangeRetries.Load("default")
	cleared := make(chan struct{})
	go func() {
		defer close(cleared)
		clearLicenseForTest(t, h)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if current, ok := h.legacyExchangeRetries.Load("default"); !ok || current != retry {
			break
		}
		select {
		case <-cleared:
			close(release)
			waitForLegacyActivation(t, svc)
			t.Fatal("license came back after it was removed")
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("clearing the license did not end the migration retry")
		}
		time.Sleep(time.Millisecond)
	}
	close(release)
	<-cleared

	if svc.IsActivated() {
		t.Fatal("license came back after it was removed")
	}
	if state, err := persistence.LoadActivationState(); err != nil || state != nil {
		t.Fatalf("activation is still saved after the license was removed: state=%v err=%v", state != nil, err)
	}
}

// waitForLegacyActivation confirms that an unstopped retry really activates.
func waitForLegacyActivation(t *testing.T, svc *licenseService) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !svc.IsActivated() {
		if time.Now().After(deadline) {
			t.Fatal("the retry neither stopped nor activated the license")
		}
		time.Sleep(time.Millisecond)
	}
}
