package cloudcp

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/onboarding"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/registry"
	"github.com/rcourtman/pulse-go-rewrite/internal/testutil"
	"github.com/rcourtman/pulse-go-rewrite/pkg/licensing"
	"github.com/stretchr/testify/require"
)

type onboardingTransport func(*http.Request) (*http.Response, error)

func (f onboardingTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestMSPOnboarding(t *testing.T) {
	testutil.SetMockMode(t, false)
	now := time.Now().UTC().Truncate(time.Second)
	cfg := &CPConfig{DataDir: t.TempDir(), Environment: "production", ControlPlaneMode: ControlPlaneModeProviderHostedMSP, ProviderMSPPlanSource: ProviderMSPPlanSourceLicenseFile, ProviderMSPPlanVersion: licensing.PlanVersionMSPEval, ProviderMSPLicenseExpiresAt: now.Add(60 * 24 * time.Hour), ProofTenantMatchers: []string{"canary"}}
	reg, err := registry.NewTenantRegistry(cfg.ControlPlaneDir())
	require.NoError(t, err)
	defer reg.Close()
	t.Setenv("PULSE_TELEMETRY", "true")
	t.Setenv("CP_MSP_ONBOARDING_TELEMETRY", "")
	require.Nil(t, openMSPOnboarding(cfg, reg, now))
	t.Setenv("CP_MSP_ONBOARDING_TELEMETRY", "true")
	for _, change := range []func(*CPConfig){
		func(c *CPConfig) { c.Environment = "dev" },
		func(c *CPConfig) { c.ControlPlaneMode = ControlPlaneModePulseHostedMSP },
		func(c *CPConfig) { c.ProviderMSPPlanVersion = "msp_growth" },
		func(c *CPConfig) { c.ProviderMSPPlanSource = ProviderMSPPlanSourceEnvFallback },
		func(c *CPConfig) { c.ProviderMSPLicenseExpiresAt = now },
	} {
		copy := *cfg
		change(&copy)
		require.Nil(t, openMSPOnboarding(&copy, reg, now))
	}
	s := openMSPOnboarding(cfg, reg, now)
	require.NotNil(t, s)
	require.Len(t, s.Receipt, 32)
	require.Nil(t, openMSPOnboarding(cfg, reg, s.until()))
	tenant := &registry.Tenant{ID: "client", State: registry.TenantStateActive, CreatedAt: now, DisplayName: "private"}
	require.NoError(t, reg.Create(tenant))
	require.Equal(t, s, openMSPOnboarding(cfg, reg, now.Add(time.Hour)))
	tenants := []*registry.Tenant{tenant}
	dir := filepath.Join(cfg.TenantsDir(), tenant.ID)
	org := filepath.Join(dir, "orgs", tenant.ID)
	require.NoError(t, os.MkdirAll(org, 0700))
	write := func(path, contents string) {
		t.Helper()
		require.NoError(t, os.WriteFile(path, []byte(contents), 0600))
	}
	write(filepath.Join(org, "api_tokens.json"), `[{"lastUsedAt":"2026-01-01T10:00:00Z"}]`)
	write(filepath.Join(org, "webhooks.json"), `[{"enabled":false,"url":"https://private.invalid"}]`)
	snap := func(at time.Time) onboardingSnapshot {
		t.Helper()
		p, ok := s.snapshot(cfg, tenants, at)
		require.True(t, ok)
		return p
	}
	require.Equal(t, onboardingSnapshot{Receipt: s.Receipt, Workspace: true}, snap(now))
	t.Setenv("PULSE_TENANT_ID", "client")
	t.Setenv("PULSE_PROVIDER_HOSTED", "true")
	t.Setenv("PULSE_DATA_DIR", dir)
	t.Setenv(onboarding.UntilEnv, s.until().Format(time.RFC3339Nano))
	onboarding.Accepted("other", now)
	require.Empty(t, snap(now).Connection)
	first := now.Add(30 * time.Minute)
	onboarding.Accepted("client", first)
	require.Equal(t, "within_30m", snap(first).Connection)
	later := *s
	later.Started = now.Add(-time.Nanosecond)
	lp, ok := later.snapshot(cfg, tenants, first)
	require.True(t, ok)
	require.Equal(t, "later", lp.Connection)
	week := first.Add(onboarding.Week)
	onboarding.Accepted("client", week.Add(-time.Nanosecond))
	require.False(t, snap(week).AfterWeek)
	onboarding.Accepted("client", week)
	write(filepath.Join(org, "webhooks.json"), `[{"enabled":true,"url":"https://private.invalid"}]`)
	onboarding.Generated(week)
	p := snap(week)
	p.Receipt = "0123456789abcdef0123456789abcdef"
	// Exact same wire fixture as the receiving service. No network access.
	client := &http.Client{Transport: onboardingTransport(func(r *http.Request) (*http.Response, error) {
		require.Equal(t, onboardingURL, r.URL.String())
		require.Equal(t, "POST", r.Method)
		require.Empty(t, r.Header.Get("Authorization"))
		raw, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.Equal(t, `{"receipt":"0123456789abcdef0123456789abcdef","workspace":true,"connection":"within_30m","alert_route":true,"generated":true,"after_week":true}`, string(raw))
		return &http.Response{StatusCode: 204, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	require.True(t, sendOnboarding(context.Background(), client, p))
	write(filepath.Join(org, "system.json"), `{"telemetryEnabled":false}`)
	require.Equal(t, onboardingSnapshot{Receipt: s.Receipt, Workspace: true}, snap(week))
	tenant.DisplayName = "canary"
	_, ok = s.snapshot(cfg, tenants, week)
	require.False(t, ok)
	t.Setenv("PULSE_TELEMETRY", "false")
	require.Nil(t, openMSPOnboarding(cfg, reg, week))
	t.Setenv("PULSE_TELEMETRY", "")
	t.Setenv("DO_NOT_TRACK", "1")
	require.False(t, onboardingEligible(cfg, week))
	t.Setenv("DO_NOT_TRACK", "")
	require.True(t, onboardingEligible(cfg, week))
	t.Setenv("PULSE_TELEMETRY", "true")
	require.NoError(t, os.Remove(filepath.Join(cfg.ControlPlaneDir(), onboardingFile)))
	require.Nil(t, openMSPOnboarding(cfg, reg, week))
}
