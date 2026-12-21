package cloudcp

import (
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/cpsec"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/registry"
	pkglicensing "github.com/rcourtman/pulse-go-rewrite/pkg/licensing"
	"github.com/rs/zerolog/log"
)

const canonicalPublicMSPSignupPath = "/cloud/msp/signup"

// mspTier represents an MSP plan tier for public hosted signup. The four tiers
// mirror the canonical MSP plan-version ladder in pkg/licensing
// (msp_solo / msp_starter / msp_growth / msp_scale), each capped at a
// different number of isolated client workspaces.
type mspTier string

const (
	mspTierSolo    mspTier = "solo"
	mspTierStarter mspTier = "starter"
	mspTierGrowth  mspTier = "growth"
	mspTierScale   mspTier = "scale"
)

var orderedMSPTiers = []mspTier{
	mspTierSolo,
	mspTierStarter,
	mspTierGrowth,
	mspTierScale,
}

var validMSPTiers = map[mspTier]bool{
	mspTierSolo:    true,
	mspTierStarter: true,
	mspTierGrowth:  true,
	mspTierScale:   true,
}

type mspTierOption struct {
	Slug        string
	Label       string
	Workspaces  int
	PriceCopy   string
	Description string
}

var mspTierCatalog = map[mspTier]mspTierOption{
	mspTierSolo: {
		Slug:        string(mspTierSolo),
		Label:       "Solo",
		Workspaces:  3,
		PriceCopy:   "$69/mo",
		Description: "up to 3 client workspaces, $69/mo",
	},
	mspTierStarter: {
		Slug:        string(mspTierStarter),
		Label:       "Starter",
		Workspaces:  5,
		PriceCopy:   "$149/mo",
		Description: "up to 5 client workspaces, $149/mo",
	},
	mspTierGrowth: {
		Slug:        string(mspTierGrowth),
		Label:       "Growth",
		Workspaces:  15,
		PriceCopy:   "$249/mo",
		Description: "up to 15 client workspaces, $249/mo",
	},
	mspTierScale: {
		Slug:        string(mspTierScale),
		Label:       "Scale",
		Workspaces:  40,
		PriceCopy:   "$399/mo",
		Description: "up to 40 client workspaces, $399/mo",
	},
}

// parseMSPTier normalizes a tier string from user input. Returns ("", true) if
// the input is empty so the caller can pick the lowest configured tier, or
// ("", false) if the input is a non-empty unrecognized tier.
func parseMSPTier(raw string) (mspTier, bool) {
	t := mspTier(strings.ToLower(strings.TrimSpace(raw)))
	if t == "" {
		return "", true
	}
	if validMSPTiers[t] {
		return t, true
	}
	return "", false
}

func expectedPlanVersionForMSPTier(tier mspTier) string {
	switch tier {
	case mspTierSolo:
		return "msp_solo"
	case mspTierStarter:
		return "msp_starter"
	case mspTierGrowth:
		return "msp_growth"
	case mspTierScale:
		return "msp_scale"
	default:
		return ""
	}
}

// priceIDForMSPTier returns the configured Stripe price ID for the given MSP
// tier. Returns ("", false) if the tier's price ID is not configured.
func (h *PublicCloudSignupHandlers) priceIDForMSPTier(tier mspTier) (string, bool) {
	if h.cfg == nil {
		return "", false
	}
	switch tier {
	case mspTierSolo:
		id := strings.TrimSpace(h.cfg.CloudMSPSoloPriceID)
		return id, id != ""
	case mspTierStarter:
		id := strings.TrimSpace(h.cfg.CloudMSPStarterPriceID)
		return id, id != ""
	case mspTierGrowth:
		id := strings.TrimSpace(h.cfg.CloudMSPGrowthPriceID)
		return id, id != ""
	case mspTierScale:
		id := strings.TrimSpace(h.cfg.CloudMSPScalePriceID)
		return id, id != ""
	default:
		return "", false
	}
}

func isSelfServeMSPTier(tier mspTier) bool {
	return validMSPTiers[tier]
}

func (h *PublicCloudSignupHandlers) selfServeMSPPriceIDForTier(tier mspTier) (string, bool) {
	if !isSelfServeMSPTier(tier) {
		return "", false
	}
	return h.priceIDForMSPTier(tier)
}

func (h *PublicCloudSignupHandlers) configuredMSPTiers() []mspTierOption {
	options := make([]mspTierOption, 0, len(orderedMSPTiers))
	for _, tier := range orderedMSPTiers {
		if _, ok := h.selfServeMSPPriceIDForTier(tier); ok {
			options = append(options, mspTierCatalog[tier])
		}
	}
	return options
}

func (h *PublicCloudSignupHandlers) defaultMSPTier() mspTier {
	for _, tier := range orderedMSPTiers {
		if _, ok := h.selfServeMSPPriceIDForTier(tier); ok {
			return tier
		}
	}
	return mspTierSolo
}

func (h *PublicCloudSignupHandlers) resolveMSPTier(raw string) (mspTier, bool) {
	tier, ok := parseMSPTier(raw)
	if !ok {
		return "", false
	}
	if tier == "" {
		return h.defaultMSPTier(), true
	}
	return tier, true
}

func (h *PublicCloudSignupHandlers) mspTrialDays() int {
	if h.cfg == nil || h.cfg.CloudMSPTrialDays <= 0 {
		return 0
	}
	return h.cfg.CloudMSPTrialDays
}

func validatePublicMSPSignupPriceID(tier mspTier, priceID string) error {
	wantPlanVersion := expectedPlanVersionForMSPTier(tier)
	if wantPlanVersion == "" {
		return fmt.Errorf("unsupported msp tier %q", tier)
	}
	if err := validateCloudStripePriceID("production", "", "public msp signup price", priceID, wantPlanVersion); err != nil {
		return err
	}
	return nil
}

const mspSignupBrand = `
      <div class="brand">
        <svg aria-hidden="true" width="32" height="32" viewBox="0 0 256 256"><circle fill="#3b82f6" cx="128" cy="128" r="122"/><circle fill="none" stroke="#fff" stroke-width="14" cx="128" cy="128" r="84"/><circle fill="#fff" cx="128" cy="128" r="26"/></svg>
        Pulse
      </div>`

var publicMSPSignupPageTemplate = template.Must(template.New("public-msp-signup-page").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Start Hosted Pulse MSP</title>
  <style nonce="{{.Nonce}}">
    :root { color-scheme: light; }
    .brand { display: flex; align-items: center; gap: 8px; margin-bottom: 18px; font-size: 20px; font-weight: 700; }
    body { margin: 0; font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif; background: linear-gradient(140deg, #f8fafc, #e2e8f0); color: #0f172a; }
    .wrap { max-width: 760px; margin: 36px auto; padding: 0 16px; }
    .card { background: #fff; border-radius: 12px; border: 1px solid #e2e8f0; box-shadow: 0 8px 30px rgba(15,23,42,.08); padding: 24px; }
    h1 { margin: 0 0 8px; font-size: 30px; }
    p { margin: 0 0 16px; line-height: 1.5; color: #334155; }
    .error { background: #fef2f2; color: #991b1b; border: 1px solid #fecaca; border-radius: 8px; padding: 10px 12px; margin-bottom: 12px; font-size: 14px; }
    .note { background: #eff6ff; color: #1e3a8a; border: 1px solid #bfdbfe; border-radius: 8px; padding: 10px 12px; margin-bottom: 12px; font-size: 14px; }
    label { display: block; margin: 12px 0 6px; font-size: 14px; font-weight: 600; color: #0f172a; }
    input[type="email"], input[type="text"] { width: 100%; box-sizing: border-box; border: 1px solid #cbd5e1; border-radius: 8px; padding: 10px 12px; font-size: 16px; }
    .cta { margin-top: 16px; border: 0; border-radius: 10px; background: #1d4ed8; color: #fff; font-size: 16px; font-weight: 600; padding: 12px 16px; width: 100%; cursor: pointer; }
    .cta:hover { background: #1e40af; }
    .fine { font-size: 14px; color: #475569; margin-top: 12px; }
    a { color: #1d4ed8; text-decoration: none; font-weight: 500; }
    a:hover { text-decoration: underline; }
    .tier-group { display: flex; flex-direction: column; gap: 6px; margin: 0 0 4px; padding: 0; border: 0; min-width: 0; }
    legend { padding: 0 0 6px; font-size: 14px; font-weight: 600; }
    input { accent-color: #2563eb; }
    :focus-visible { outline: 3px solid #2563eb; outline-offset: 2px; }
    .tier-option:hover { border-color: #2563eb; }
    @media (max-width: 520px) { .tier-option strong { display: block; margin-bottom: 3px; } }
    .tier-option { margin: 0; min-height: 44px; box-sizing: border-box; display: flex; align-items: center; gap: 8px; font-size: 14px; font-weight: 400; cursor: pointer; padding: 8px 10px; border: 1px solid #e2e8f0; border-radius: 8px; }
    .tier-option strong { margin-right: 6px; }
    .tier-option:has(input:checked) { border-color: #1d4ed8; background: #eff6ff; }
    @media (max-width: 520px) { .wrap { margin: 12px auto; padding: 0 10px; } .card { padding: 16px; } h1 { font-size: 24px; } }
  </style>
</head>
<body>
  <div class="wrap">
    <div class="card">
` + mspSignupBrand + `
      <h1>Set up hosted monitoring</h1>
      <p>Pulse Cloud runs the monitoring server. Choose a plan by client count. Each client gets a separate workspace with unlimited monitored systems.</p>
      {{if .ErrorMessage}}<div role="alert" class="error">{{.ErrorMessage}}</div>{{end}}
      {{if .Cancelled}}<div class="note">Checkout was cancelled. You can pick a plan and continue below.</div>{{end}}

      {{if .Available}}
      {{if gt .TrialDays 0}}<p><strong>{{.TrialDays}} days free</strong> · Card required · Cancel before the trial ends to pay nothing.</p>{{end}}
      <form method="POST" action="{{.FormAction}}">
        {{if gt (len .Tiers) 1}}
        <fieldset class="tier-group">
          <legend>Plan</legend>
          {{range .Tiers}}
          <label class="tier-option">
            <input type="radio" name="tier" value="{{.Slug}}"{{if eq $.Tier .Slug}} checked{{end}}>
            <span><strong>{{.Label}}</strong> {{.Description}}</span>
          </label>
          {{end}}
        </fieldset>
        {{else}}
        <input type="hidden" name="tier" value="{{.Tier}}">
        {{range .Tiers}}
        <div class="tier-group">
          <div class="tier-option"><strong>{{.Label}}</strong> {{.Description}}</div>
        </div>
        {{end}}
        {{end}}

        <label for="email">Work Email</label>
        <input id="email" name="email" type="email" value="{{.Email}}" autocomplete="email" required>

        <label for="org_name">Company Name</label>
        <input id="org_name" name="org_name" type="text" minlength="3" maxlength="64" value="{{.OrgName}}" autocomplete="organization" required>

        <label for="workspace">First workspace label (optional)</label>
        <input id="workspace" name="workspace" type="text" value="{{.Workspace}}" minlength="3" maxlength="64" aria-describedby="workspace-help" placeholder="e.g. North site">
        <p class="fine" id="workspace-help">This workspace counts towards your plan. Stripe receives this label. Use a site alias or leave it blank to use your company name.</p>
        <button class="cta" type="submit">Continue to Stripe</button>
      </form>

      {{if gt .TrialDays 0}}
      <p class="fine">After {{.TrialDays}} days, your plan renews monthly at the price shown unless you cancel. Need more than 40 client workspaces? Email support@pulserelay.pro.</p>
      {{else}}
      <p class="fine">Billing starts on checkout confirmation through Stripe. Manage plan changes or cancellation anytime from your provider portal. Need more than 40 client workspaces? Email support@pulserelay.pro.</p>
      {{end}}
      <p>After checkout, sign in from your email and open your first workspace. Choose <strong>Install agents</strong>. For VM inventory, install on the Proxmox VE node. For backups, install on Proxmox Backup Server.</p>
      <p class="fine">Already have a Pulse Account? <a href="/portal">Sign in to your portal</a>.</p>
      {{else}}
      <div class="note">Hosted Pulse MSP signup is not open yet. Email support@pulserelay.pro if you need access.</div>
      <p class="fine">Already have a Pulse Account? <a href="/portal">Sign in to your portal</a>.</p>
      {{end}}
    </div>
  </div>
</body>
</html>
`))

var publicMSPSignupCompleteTemplate = template.Must(template.New("public-msp-signup-complete").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Hosted Pulse MSP Setup</title>
  <style nonce="{{.Nonce}}">
    :root { color-scheme: light; }
    .brand { display: flex; align-items: center; gap: 8px; margin-bottom: 18px; font-size: 20px; font-weight: 700; }
    body { margin: 0; font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif; background: #f8fafc; color: #0f172a; }
    .wrap { max-width: 680px; margin: 48px auto; padding: 0 16px; }
    .card { background: #fff; border-radius: 12px; border: 1px solid #e2e8f0; box-shadow: 0 8px 30px rgba(15,23,42,.08); padding: 24px; }
    h1 { margin: 0 0 8px; font-size: 28px; }
    p { margin: 0 0 14px; line-height: 1.5; color: #334155; }
    a { color: #1d4ed8; text-decoration: none; font-weight: 500; }
    a:hover { text-decoration: underline; }
  </style>
</head>
<body>
  <div class="wrap">
    <div class="card">
` + mspSignupBrand + `
      <h1>Check your work email</h1>
      <p>Open the one-time sign-in link to access your provider portal.</p>
      <p>Your first workspace is included in your plan. Open it and select <strong>Install agents</strong>. Run the command on the host you want to monitor.</p>
      <p>For VM inventory, enable Proxmox monitoring on the Proxmox VE node. For backups, repeat on Proxmox Backup Server. Check for a VM and its latest backup before adding another client.</p>
      <p>Need a fresh sign-in link? <a href="/portal">Open the provider portal</a>.</p>
    </div>
  </div>
</body>
</html>
`))

type publicMSPSignupPageData struct {
	Email        string
	OrgName      string
	Workspace    string
	Tier         string // selected tier slug ("solo", "starter", "growth", "scale")
	Tiers        []mspTierOption
	TrialDays    int
	FormAction   string
	ErrorMessage string
	Cancelled    bool
	Nonce        string
	Available    bool
}

func (h *PublicCloudSignupHandlers) newMSPSignupPageData(requestedTier string) publicMSPSignupPageData {
	tiers := h.configuredMSPTiers()
	selected := h.defaultMSPTier()
	if parsed, ok := parseMSPTier(requestedTier); ok && parsed != "" {
		if _, configured := h.selfServeMSPPriceIDForTier(parsed); configured {
			selected = parsed
		}
	}
	return publicMSPSignupPageData{
		FormAction: canonicalPublicMSPSignupPath,
		Available:  len(tiers) > 0,
		Tier:       string(selected),
		Tiers:      tiers,
		TrialDays:  h.mspTrialDays(),
	}
}

func (h *PublicCloudSignupHandlers) renderMSPSignupPage(w http.ResponseWriter, r *http.Request, status int, data publicMSPSignupPageData) {
	data.Nonce = cpsec.NonceFromContext(r.Context())
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := publicMSPSignupPageTemplate.Execute(w, data); err != nil {
		log.Error().Err(err).Msg("public msp signup page render failed")
	}
}

func (h *PublicCloudSignupHandlers) HandleMSPSignupPage(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		data := h.newMSPSignupPageData(r.URL.Query().Get("tier"))
		data.Email = strings.TrimSpace(r.URL.Query().Get("email"))
		data.OrgName = strings.TrimSpace(r.URL.Query().Get("org_name"))
		data.Cancelled = strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("cancelled")), "1")
		h.renderMSPSignupPage(w, r, http.StatusOK, data)
	case http.MethodPost:
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Invalid form body", http.StatusBadRequest)
			return
		}
		email := strings.TrimSpace(r.FormValue("email"))
		orgName := strings.TrimSpace(r.FormValue("org_name"))
		workspace := strings.TrimSpace(r.FormValue("workspace"))
		tierStr := strings.TrimSpace(r.FormValue("tier"))

		renderErr := func(status int, msg string) {
			data := h.newMSPSignupPageData(tierStr)
			data.Email = email
			data.OrgName = orgName
			data.Workspace = workspace
			data.ErrorMessage = msg
			h.renderMSPSignupPage(w, r, status, data)
		}

		tier, tierOK := h.resolveMSPTier(tierStr)
		if !tierOK {
			renderErr(http.StatusBadRequest, "Invalid plan tier selected.")
			return
		}
		if !isValidCloudSignupEmail(email) {
			renderErr(http.StatusBadRequest, "A valid email address is required.")
			return
		}
		if !isValidCloudSignupOrgName(orgName) {
			renderErr(http.StatusBadRequest, "Company name must be 3-64 characters and cannot contain slashes.")
			return
		}
		if workspace != "" && !isValidCloudSignupOrgName(workspace) {
			renderErr(http.StatusBadRequest, "Use 3 to 64 characters without slashes for your workspace label.")
			return
		}
		if _, avail := h.selfServeMSPPriceIDForTier(tier); !avail {
			renderErr(http.StatusBadRequest, fmt.Sprintf("MSP %s is not currently available.", mspTierCatalog[tier].Label))
			return
		}

		checkoutURL, err := h.createMSPCheckout(email, orgName, workspace, tier)
		if err != nil {
			log.Warn().Err(err).Str("email", email).Str("tier", string(tier)).Msg("public msp signup checkout creation failed")
			renderErr(http.StatusBadGateway, "Unable to start MSP checkout. Please try again.")
			return
		}
		http.Redirect(w, r, checkoutURL, http.StatusSeeOther)
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func (h *PublicCloudSignupHandlers) HandleMSPSignupComplete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := publicMSPSignupCompleteTemplate.Execute(w, publicCloudSignupCompleteData{
		Nonce: cpsec.NonceFromContext(r.Context()),
	}); err != nil {
		log.Error().Err(err).Msg("public msp signup complete page render failed")
	}
}

func (h *PublicCloudSignupHandlers) HandleMSPPublicSignup(w http.ResponseWriter, r *http.Request) {
	h.servePublicSignupCheckout(w, r,
		"Invalid plan tier. Must be one of: solo, starter, growth, scale",
		"public msp signup API checkout creation failed",
		"Hosted MSP checkout session created.",
		func(tierRaw string) (bool, bool, func(email, orgName string) (string, error)) {
			tier, ok := h.resolveMSPTier(tierRaw)
			if !ok {
				return false, false, nil
			}
			_, available := h.selfServeMSPPriceIDForTier(tier)
			return true, available, func(email, orgName string) (string, error) {
				return h.createMSPCheckout(email, orgName, "", tier)
			}
		},
	)
}

func (h *PublicCloudSignupHandlers) createMSPCheckout(email, orgName, workspace string, tier mspTier) (string, error) {
	if h.cfg == nil {
		return "", fmt.Errorf("control plane config is missing")
	}
	priceID, ok := h.selfServeMSPPriceIDForTier(tier)
	if !ok || priceID == "" {
		return "", fmt.Errorf("checkout is not configured for msp tier %q", tier)
	}
	if err := validatePublicMSPSignupPriceID(tier, priceID); err != nil {
		return "", err
	}

	successURL := buildCPURL(h.cfg.BaseURL, canonicalPublicMSPSignupPath+"/complete", nil)
	cancelURL := buildCPURL(h.cfg.BaseURL, canonicalPublicMSPSignupPath, url.Values{
		"cancelled": {"1"},
		"email":     {email},
		"org_name":  {orgName},
		"tier":      {string(tier)},
	})
	trialDays := h.mspTrialDays()
	metadata := h.buildMSPCheckoutMetadata(priceID, orgName, trialDays)
	// The provisioner uses display_name for the first tenant. Keep the
	// provider's identity separate and leave client labels out of return URLs.
	if workspace != "" {
		metadata["display_name"] = workspace
	}
	return h.createSubscriptionCheckoutSession(email, priceID, successURL, cancelURL, metadata, trialDays)
}

func (h *PublicCloudSignupHandlers) buildMSPCheckoutMetadata(priceID, orgName string, trialDays int) map[string]string {
	billingMode := checkoutBillingModeImmediate
	if trialDays > 0 {
		billingMode = checkoutBillingModeTrial
	}
	meta := map[string]string{
		"account_kind":                 string(registry.AccountKindMSP),
		"account_display_name":         orgName,
		"display_name":                 orgName,
		"signup_source":                "public_msp_signup",
		checkoutBillingModeMetadataKey: billingMode,
	}
	// Only accept msp_* plan versions on the MSP signup path. This is the
	// mirror of the individual path's cloud_* guard: it prevents granting
	// MSP-level workspace limits from a misconfigured non-MSP price.
	if plan, ok := pkglicensing.PlanVersionForPriceID(priceID); ok && strings.HasPrefix(plan, "msp_") {
		meta["plan_version"] = plan
	}
	return meta
}
