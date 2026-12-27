package cloudcp

import (
	"crypto/ed25519"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/entitlements"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/registry"
)

func TestHostedRefreshMissingBillingPolicyFollowsConfiguredMode(t *testing.T) {
	t.Parallel()

	for _, mode := range []ControlPlaneMode{ControlPlaneModePulseHosted, ControlPlaneModePulseHostedMSP, ControlPlaneModeProviderHostedMSP} {
		t.Run(string(mode), func(t *testing.T) {
			_, priv, err := ed25519.GenerateKey(nil)
			if err != nil {
				t.Fatal(err)
			}
			reg, err := registry.NewTenantRegistry(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = reg.Close() })
			if err := reg.CreateAccount(&registry.Account{ID: "a_LOCALMSP", Kind: registry.AccountKindMSP}); err != nil {
				t.Fatal(err)
			}
			if err := reg.Create(&registry.Tenant{ID: "t-LOCALMSP", AccountID: "a_LOCALMSP", State: registry.TenantStateActive, PlanVersion: "msp_starter"}); err != nil {
				t.Fatal(err)
			}
			if _, _, err := reg.StoreOrIssueHostedEntitlement("t-LOCALMSP", "etr_mode_fixture", time.Now()); err != nil {
				t.Fatal(err)
			}
			svc := NewHostedEntitlementsService(&CPConfig{ControlPlaneMode: mode, BaseURL: "https://cloud.example.com", TrialActivationPrivateKey: base64.StdEncoding.EncodeToString(priv)}, reg)
			request := httptest.NewRequest(http.MethodPost, "/api/entitlements/refresh", strings.NewReader(`{"org_id":"default","instance_host":"t-localmsp.cloud.example.com","entitlement_refresh_token":"etr_mode_fixture"}`))
			rec := httptest.NewRecorder()
			NewHostedEntitlementHandlers(svc).HandleRefresh(rec, request)
			want := http.StatusOK
			if mode == ControlPlaneModePulseHosted {
				want = http.StatusServiceUnavailable
			}
			if rec.Code != want {
				t.Fatalf("status=%d want=%d", rec.Code, want)
			}
			if want != http.StatusOK && strings.Contains(rec.Body.String(), "entitlement_jwt") {
				t.Fatal("unavailable authority returned a lease")
			}
		})
	}
}

func TestHostedRefreshRefusesAnOversizedBody(t *testing.T) {
	body := &countingReader{Reader: strings.NewReader(`{"org_id":"` + strings.Repeat("a", 1<<20) + `"}`)}
	rec := httptest.NewRecorder()
	(&HostedEntitlementHandlers{entitlements: &entitlements.Service{}}).HandleRefresh(rec, httptest.NewRequest(http.MethodPost, "/api/entitlements/refresh", body))
	if rec.Code != http.StatusBadRequest || body.read > 64*1024 {
		t.Fatalf("status = %d after reading %d bytes", rec.Code, body.read)
	}
}

type countingReader struct {
	io.Reader
	read int
}

func (r *countingReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.read += n
	return n, err
}
