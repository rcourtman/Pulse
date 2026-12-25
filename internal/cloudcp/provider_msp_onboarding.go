package cloudcp

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/onboarding"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/portal"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/registry"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rcourtman/pulse-go-rewrite/pkg/licensing"
)

const onboardingFile = "msp-onboarding.json"
const onboardingURL = "https://license.pulserelay.pro/v1/telemetry/msp-onboarding"

type onboardingStudy struct {
	Started time.Time
	Receipt string
}

type onboardingSnapshot struct {
	Receipt    string `json:"receipt"`
	Workspace  bool   `json:"workspace"`
	Connection string `json:"connection"`
	AlertRoute bool   `json:"alert_route"`
	Generated  bool   `json:"generated"`
	AfterWeek  bool   `json:"after_week"`
}

func (s *onboardingStudy) until() time.Time {
	if s == nil {
		return time.Time{}
	}
	return s.Started.Add(30 * 24 * time.Hour)
}

func onboardingEligible(cfg *CPConfig, now time.Time) bool {
	if os.Getenv("CP_MSP_ONBOARDING_TELEMETRY") != "true" || mock.IsMockEnabled() {
		return false
	}
	if config.TelemetryDisabledByDoNotTrack() {
		return false
	}
	if v := os.Getenv("PULSE_TELEMETRY"); v != "" && v != "true" && v != "1" {
		return false
	}
	return cfg.IsProviderHostedMSP() && cfg.Environment == "production" &&
		cfg.ProviderMSPPlanVersion == licensing.PlanVersionMSPEval &&
		ProviderMSPPlanSourceIsSignedLicense(cfg.ProviderMSPPlanSource) &&
		now.Before(cfg.ProviderMSPLicenseExpiresAt)
}

// Enrol only before a first workspace. A restart, upgrade or failed upload
// must never reset the clock or manufacture another participant.
func openMSPOnboarding(cfg *CPConfig, reg *registry.TenantRegistry, now time.Time) *onboardingStudy {
	if !onboardingEligible(cfg, now) {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(cfg.ControlPlaneDir(), onboardingFile))
	var s onboardingStudy
	if errors.Is(err, os.ErrNotExist) {
		tenants, err := reg.List()
		if err != nil || len(tenants) != 0 {
			return nil
		}
		var nonce [16]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return nil
		}
		s = onboardingStudy{Started: now.UTC(), Receipt: hex.EncodeToString(nonce[:])}
		if onboarding.Save(cfg.ControlPlaneDir(), onboardingFile, s) != nil {
			return nil
		}
	} else if err != nil || json.Unmarshal(raw, &s) != nil {
		return nil
	}
	if b, err := hex.DecodeString(s.Receipt); err != nil || len(b) != 16 || s.Started.After(now) || !now.Before(s.until()) {
		return nil
	}
	return &s
}

func (s *onboardingStudy) snapshot(cfg *CPConfig, tenants []*registry.Tenant, now time.Time) (onboardingSnapshot, bool) {
	p := onboardingSnapshot{Receipt: s.Receipt}
	if !onboardingEligible(cfg, now) || now.Before(s.Started) || !now.Before(s.until()) {
		return p, false
	}
	for _, t := range tenants {
		if matchesProofTenant(t, cfg.ProofTenantMatchers) {
			return onboardingSnapshot{}, false
		}
		if t.State != registry.TenantStateActive || t.ManualHold || t.CreatedAt.Before(s.Started.Truncate(time.Second)) || t.CreatedAt.After(now) {
			continue
		}
		p.Workspace = true
		dir := filepath.Join(cfg.TenantsDir(), t.ID)
		if !onboarding.Consented(dir, t.ID) {
			continue
		}
		e, err := onboarding.Read(dir)
		if err != nil {
			continue
		}
		valid := func(at time.Time) bool { return !at.Before(s.Started) && !at.Before(t.CreatedAt) && !at.After(now) }
		if valid(e.First) {
			if e.First.Sub(s.Started) <= 30*time.Minute {
				p.Connection = "within_30m"
			} else if p.Connection == "" {
				p.Connection = "later"
			}
			// Both receipts must come from a single workspace.
			if valid(e.AfterWeek) && e.AfterWeek.Sub(e.First) >= onboarding.Week {
				p.AfterWeek = true
			}
		}
		p.Generated = p.Generated || valid(e.Generated)
		p.AlertRoute = p.AlertRoute || portal.HasEnabledAlertRoute(filepath.Join(dir, "orgs", t.ID))
	}
	return p, true
}

func sendOnboarding(ctx context.Context, client *http.Client, p onboardingSnapshot) bool {
	raw, err := json.Marshal(p)
	if err != nil {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, onboardingURL, bytes.NewReader(raw))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusNoContent
}

func (s *onboardingStudy) run(ctx context.Context, cfg *CPConfig, reg *registry.TenantRegistry) {
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	var acknowledged onboardingSnapshot
	for {
		now := time.Now().UTC()
		if !now.Before(s.until()) || !onboardingEligible(cfg, now) {
			return
		}
		if tenants, err := reg.List(); err == nil {
			if p, ok := s.snapshot(cfg, tenants, now); ok && p != acknowledged && sendOnboarding(ctx, client, p) {
				acknowledged = p
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
