package cloudcp

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/account"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/admin"
	cpauth "github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/auth"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/docker"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/email"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/entitlements"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/handoff"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/portal"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/registry"
	cpstripe "github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/stripe"
	pkglicensing "github.com/rcourtman/pulse-go-rewrite/pkg/licensing"
)

// providerIngressTLSAddr is Traefik's TLS entrypoint on the provider network.
const providerIngressTLSAddr = "traefik:443"

// Deps holds shared dependencies injected into HTTP handlers.
type Deps struct {
	Config             *CPConfig
	Registry           *registry.TenantRegistry
	Docker             *docker.Manager // nil if Docker is unavailable
	MagicLinks         *cpauth.Service // control plane magic link service
	Provisioner        *cpstripe.Provisioner
	HostedEntitlements *entitlements.Service
	Version            string
	EmailSender        email.Sender
	ProviderMSPLicense *ProviderMSPLicenseRefresher // nil unless provider-hosted MSP can reach a licence server
}

func publicCloudSignupPath(cfg *CPConfig) string {
	if cfg != nil && cfg.IsMSPControlPlane() {
		return ""
	}
	if cfg != nil && cfg.PublicCloudSignupEnabled {
		return portal.PortalSignupPath
	}
	return ""
}

func providerMSPPlanVersion(cfg *CPConfig) string {
	if cfg == nil || strings.TrimSpace(cfg.ProviderMSPPlanVersion) == "" {
		return defaultProviderHostedMSPPlanVersion
	}
	return cfg.ProviderMSPPlanVersion
}

func runtimeStatus(cfg *CPConfig) admin.RuntimeStatus {
	if cfg == nil {
		return admin.RuntimeStatus{}
	}
	status := admin.RuntimeStatus{
		ControlPlaneMode: string(cfg.ControlPlaneMode),
	}
	if cfg.IsMSPControlPlane() {
		status.ProviderMSPPlanVersion = providerMSPPlanVersion(cfg)
		status.ProviderMSPPlanSource = cfg.ProviderMSPPlanSource
		if limit, known := pkglicensing.WorkspaceLimitForPlan(status.ProviderMSPPlanVersion); known {
			status.ProviderMSPWorkspaceLimit = limit
		}
	}
	return status
}

// RegisterRoutes wires all HTTP handlers onto the given ServeMux.
func RegisterRoutes(mux *http.ServeMux, deps *Deps) {
	webhookLimiter := NewCPRateLimiter(deps.Config.WebhookRateLimitPerMinute, time.Minute)
	magicLinkVerifyLimiter := NewCPRateLimiter(deps.Config.MagicLinkVerifyRateLimitPerMinute, time.Minute)
	sessionAuthLimiter := NewCPRateLimiter(deps.Config.SessionAuthRateLimitPerMinute, time.Minute)
	adminLimiter := NewCPRateLimiter(deps.Config.AdminRateLimitPerMinute, time.Minute)
	accountAPILimiter := NewCPRateLimiter(deps.Config.AccountAPIRateLimitPerMinute, time.Minute)
	portalAPILimiter := NewCPRateLimiter(deps.Config.PortalAPIRateLimitPerMinute, time.Minute)
	hostedEntitlementRefreshLimiter := NewCPRateLimiter(60, time.Hour)
	publicSignupLimiter := NewCPRateLimiter(30, time.Minute)
	publicMagicLinkLimiter := NewCPRateLimiter(20, time.Minute)
	publicCloudSignupPath := publicCloudSignupPath(deps.Config)

	adminAuth := func(next http.Handler) http.Handler {
		return admin.AdminKeyMiddleware(deps.Config.AdminKey, next)
	}
	sessionAuth := func(next http.Handler) http.Handler {
		if deps.MagicLinks == nil {
			return adminAuth(next)
		}
		return requireSessionAuth(deps.MagicLinks, deps.Registry, next)
	}
	accountSessionAuth := func(extract accountIDExtractor, next http.Handler) http.Handler {
		if deps.MagicLinks == nil {
			return adminAuth(next)
		}
		return sessionAuth(requireAccountMembership(deps.Registry, extract, next))
	}
	accountMutationAuth := requireAnyAccountRole(registry.MemberRoleOwner, registry.MemberRoleAdmin)
	rawCommercialLookup := newCommercialIdentityLookup(deps.Config)
	portalSetupFacts := portal.NewTenantDirWorkspaceSetupFactReader(deps.Config.TenantsDir())
	portalCommercialLookup := func(ctx context.Context, email string) (*portal.CommercialIdentity, error) {
		if rawCommercialLookup == nil {
			return nil, nil
		}
		identity, err := rawCommercialLookup(ctx, email)
		if err != nil {
			return nil, err
		}
		if identity == nil {
			return nil, nil
		}
		return &portal.CommercialIdentity{
			HasCommercialIdentity: identity.HasCommercialIdentity,
		}, nil
	}

	// Health / readiness are unauthenticated liveness/readiness probes.
	mux.HandleFunc("/healthz", admin.HandleHealthz)
	mux.HandleFunc("/readyz", admin.HandleReadyz(deps.Registry))
	mux.HandleFunc("/favicon.svg", handleControlPlaneFaviconSVG)
	mux.HandleFunc("/favicon.ico", handleControlPlaneFaviconICO)

	// Status and metrics are private by default.
	statusRuntime := runtimeStatus(deps.Config)
	if !deps.Config.PublicStatus && deps.Registry != nil && portalSetupFacts != nil {
		statusRuntime.UsageReader = func() *admin.TenantUsageSummary {
			tenants, err := deps.Registry.List()
			if err != nil {
				return nil
			}
			summary := &admin.TenantUsageSummary{}
			for _, tenant := range tenants {
				if tenant == nil {
					continue
				}
				switch tenant.State {
				case registry.TenantStateDeleting, registry.TenantStateDeleted, registry.TenantStateCanceled:
					continue
				}
				facts := portalSetupFacts.FactsForWorkspace(tenant.ID)
				summary.InspectedWorkspaces++
				if facts.AgentCount != nil && *facts.AgentCount > 0 {
					summary.WorkspacesWithAgents++
					summary.TotalAgents += *facts.AgentCount
				}
				if facts.AlertRouteCount != nil {
					summary.TotalAlertRoutes += *facts.AlertRouteCount
				}
				if facts.ReportScheduleCount != nil {
					summary.TotalReportSchedules += *facts.ReportScheduleCount
				}
				if facts.ActiveCriticalAlertCount != nil {
					summary.ActiveCriticalAlerts += *facts.ActiveCriticalAlertCount
				}
				if facts.ActiveWarningAlertCount != nil {
					summary.ActiveWarningAlerts += *facts.ActiveWarningAlertCount
				}
			}
			return summary
		}
	}
	statusHandler := http.HandlerFunc(admin.HandleStatusWithRuntime(deps.Registry, deps.Version, statusRuntime))
	if deps.Config.PublicStatus {
		mux.Handle("/status", statusHandler)
	} else {
		mux.Handle("/status", adminAuth(statusHandler))
	}

	metricsHandler := promhttp.Handler()
	if deps.Config.PublicMetrics {
		mux.Handle("/metrics", metricsHandler)
	} else {
		mux.Handle("/metrics", adminAuth(metricsHandler))
	}

	// Stripe webhook (signature-authenticated)
	hostedEntitlements := deps.HostedEntitlements
	if hostedEntitlements == nil {
		hostedEntitlements = NewHostedEntitlementsService(deps.Config, deps.Registry)
	}
	provisioner := deps.Provisioner
	if provisioner == nil {
		provisioner = cpstripe.NewProvisioner(
			deps.Registry,
			deps.Config.TenantsDir(),
			deps.Docker,
			deps.MagicLinks,
			deps.Config.BaseURL,
			deps.EmailSender,
			deps.Config.EmailFrom,
			deps.Config.AllowDockerlessProvisioning,
			cpstripe.WithHostedEntitlementService(hostedEntitlements),
			cpstripe.WithTrialActivationPrivateKey(deps.Config.TrialActivationPrivateKey),
			cpstripe.WithDefaultMSPPlanVersion(providerMSPPlanVersion(deps.Config)),
		)
	}
	if deps.Config.UsesStripeBilling() {
		webhookHandler := cpstripe.NewWebhookHandler(deps.Config.StripeWebhookSecret, provisioner)
		mux.Handle("/api/stripe/webhook", webhookLimiter.Middleware(webhookHandler))
	}

	// Magic link verification (public, token-authenticated)
	baseDomain := baseDomainFromURL(deps.Config.BaseURL)
	mux.Handle("/auth/magic-link/verify", magicLinkVerifyLimiter.Middleware(http.HandlerFunc(cpauth.HandleMagicLinkVerify(deps.MagicLinks, deps.Registry, deps.Config.TenantsDir(), baseDomain, portal.PortalPagePath, provisioner))))
	if deps.MagicLinks != nil {
		mux.Handle(portal.PortalLogoutPath, sessionAuthLimiter.Middleware(sessionAuth(cpauth.HandleLogout(deps.Registry))))
	}

	// Hosted entitlement refresh stays available for already-issued hosted leases.
	hostedEntitlementHandlers := NewHostedEntitlementHandlers(hostedEntitlements)
	mux.Handle("/api/entitlements/refresh", hostedEntitlementRefreshLimiter.Middleware(http.HandlerFunc(hostedEntitlementHandlers.HandleRefresh)))

	// Public commercial magic-link requests stay available for existing hosted
	// accounts even while public v6 Cloud signup remains prelaunch-disabled.
	publicCloudSignupHandlers := NewPublicCloudSignupHandlers(deps.Config, deps.Registry, deps.MagicLinks, deps.EmailSender)
	mux.Handle("/api/public/magic-link/request", publicMagicLinkLimiter.Middleware(http.HandlerFunc(publicCloudSignupHandlers.HandlePublicMagicLinkRequest)))

	// Pulse Cloud self-serve signup: public page + API checkout.
	if publicCloudSignupPath != "" {
		mux.Handle("/signup", publicSignupLimiter.Middleware(http.HandlerFunc(publicCloudSignupHandlers.HandleSignupPage)))
		mux.Handle("/cloud/signup", publicSignupLimiter.Middleware(http.HandlerFunc(publicCloudSignupHandlers.HandleSignupPage)))
		mux.Handle("/signup/complete", publicSignupLimiter.Middleware(http.HandlerFunc(publicCloudSignupHandlers.HandleSignupComplete)))
		mux.Handle("/cloud/signup/complete", publicSignupLimiter.Middleware(http.HandlerFunc(publicCloudSignupHandlers.HandleSignupComplete)))
		mux.Handle("/api/public/signup", publicSignupLimiter.Middleware(http.HandlerFunc(publicCloudSignupHandlers.HandlePublicSignup)))

		// Pulse Cloud for MSPs gated signup. Registered under the same
		// public-signup gate; stays inert (renders an unavailable state) until
		// an MSP tier price ID is configured in CP env.
		mux.Handle("/cloud/msp/signup", publicSignupLimiter.Middleware(http.HandlerFunc(publicCloudSignupHandlers.HandleMSPSignupPage)))
		mux.Handle("/cloud/msp/signup/complete", publicSignupLimiter.Middleware(http.HandlerFunc(publicCloudSignupHandlers.HandleMSPSignupComplete)))
		mux.Handle("/api/public/msp/signup", publicSignupLimiter.Middleware(http.HandlerFunc(publicCloudSignupHandlers.HandleMSPPublicSignup)))
	}

	// Admin API (key-authenticated)
	tenantsHandler := admin.HandleListTenants(deps.Registry)
	mux.Handle("/admin/tenants", adminLimiter.Middleware(adminAuth(tenantsHandler)))
	mux.Handle("/admin/magic-link", adminLimiter.Middleware(adminAuth(cpauth.HandleAdminGenerateMagicLink(deps.MagicLinks, deps.Config.BaseURL, deps.EmailSender, deps.Config.EmailFrom))))

	// Account membership (session + account-membership authenticated)
	listMembers := account.HandleListMembers(deps.Registry)
	inviteMember := account.HandleInviteMember(deps.Registry, provisioner)
	updateRole := account.HandleUpdateMemberRole(deps.Registry, provisioner)
	removeMember := account.HandleRemoveMember(deps.Registry, provisioner)

	membersCollection := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			listMembers(w, r)
		case http.MethodPost:
			accountMutationAuth(http.HandlerFunc(inviteMember)).ServeHTTP(w, r)
		default:
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		}
	})
	member := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPatch:
			accountMutationAuth(http.HandlerFunc(updateRole)).ServeHTTP(w, r)
		case http.MethodDelete:
			accountMutationAuth(http.HandlerFunc(removeMember)).ServeHTTP(w, r)
		default:
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		}
	})

	accountIDFromPath := func(r *http.Request) string {
		return r.PathValue("account_id")
	}
	accountIDFromPortalRequest := func(r *http.Request) string {
		if v := strings.TrimSpace(r.URL.Query().Get("account_id")); v != "" {
			return v
		}
		if v := strings.TrimSpace(r.Header.Get("X-Account-ID")); v != "" {
			return v
		}
		if v := strings.TrimSpace(r.Header.Get("X-Account-Id")); v != "" {
			return v
		}
		return ""
	}

	mux.Handle("/api/accounts/{account_id}/members", accountAPILimiter.Middleware(accountSessionAuth(accountIDFromPath, membersCollection)))
	mux.Handle("/api/accounts/{account_id}/members/{user_id}", accountAPILimiter.Middleware(accountSessionAuth(accountIDFromPath, member)))

	// Workspace management (session + account-membership authenticated)
	listTenants := account.HandleListTenants(deps.Registry)
	workspaceLimitPolicy := account.WorkspaceLimitPolicy{}
	if deps.Config.IsMSPControlPlane() {
		workspaceLimitPolicy.ProviderHostedMSP = true
		workspaceLimitPolicy.ProviderMSPPlanVersion = providerMSPPlanVersion(deps.Config)
		workspaceLimitPolicy.ProviderMSPLicenseLapsed = func() bool { return deps.Config.ProviderMSPLicenseLapsed(time.Now()) }
	}
	createTenant := account.HandleCreateTenantWithWorkspaceLimitPolicy(deps.Registry, provisioner, workspaceLimitPolicy)
	updateTenant := account.HandleUpdateTenantWithPolicy(deps.Registry, account.TenantMutationPolicy{LocalMSPBilling: deps.Config.IsMSPControlPlane()}, provisioner)
	deleteTenant := account.HandleDeleteTenant(deps.Registry, provisioner)

	tenantsCollection := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			listTenants(w, r)
		case http.MethodPost:
			accountMutationAuth(http.HandlerFunc(createTenant)).ServeHTTP(w, r)
		default:
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		}
	})
	tenant := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPatch:
			accountMutationAuth(http.HandlerFunc(updateTenant)).ServeHTTP(w, r)
		case http.MethodDelete:
			accountMutationAuth(http.HandlerFunc(deleteTenant)).ServeHTTP(w, r)
		default:
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		}
	})

	mux.Handle("/api/accounts/{account_id}/tenants", accountAPILimiter.Middleware(accountSessionAuth(accountIDFromPath, tenantsCollection)))
	mux.Handle("/api/accounts/{account_id}/tenants/{tenant_id}", accountAPILimiter.Middleware(accountSessionAuth(accountIDFromPath, tenant)))

	// Tenant switching handoff (session + account-membership authenticated)
	var handoffHandler http.Handler = handoff.HandleHandoff(deps.Registry, deps.Config.TenantsDir())
	if deps.Config.PerClientCertificates && deps.Docker != nil {
		gate := &handoff.ClientCertificateGate{
			Registry:       deps.Registry,
			IngressAddr:    providerIngressTLSAddr,
			RestartIngress: deps.Docker.RestartProviderIngress,
		}
		handoffHandler = gate.Require(handoffHandler)
	}
	mux.Handle("/api/accounts/{account_id}/tenants/{tenant_id}/handoff", accountAPILimiter.Middleware(accountSessionAuth(accountIDFromPath, handoffHandler)))

	if deps.Config.IsProviderHostedMSP() {
		// Plan, purchase and billing for a provider-hosted platform. Any
		// member can see the plan; buying, billing and licence refresh are
		// owner or admin actions.
		mux.Handle("/api/accounts/{account_id}/provider-msp/plan", accountAPILimiter.Middleware(accountSessionAuth(accountIDFromPath, HandleProviderMSPPlan(deps.Config, deps.ProviderMSPLicense))))
		mux.Handle("/api/accounts/{account_id}/provider-msp/checkout", accountAPILimiter.Middleware(accountSessionAuth(accountIDFromPath, accountMutationAuth(HandleProviderMSPCheckout(deps.ProviderMSPLicense)))))
		mux.Handle("/api/accounts/{account_id}/provider-msp/billing-portal", accountAPILimiter.Middleware(accountSessionAuth(accountIDFromPath, accountMutationAuth(HandleProviderMSPBillingPortal(deps.ProviderMSPLicense)))))
		mux.Handle("/api/accounts/{account_id}/provider-msp/license/refresh", accountAPILimiter.Middleware(accountSessionAuth(accountIDFromPath, accountMutationAuth(HandleProviderMSPLicenseRefresh(deps.ProviderMSPLicense)))))
	}

	// MSP portal API (session + account-membership authenticated)
	portalEnv := portal.PortalEnvironment{
		SignupPath:           publicCloudSignupPath,
		EmailSignInAvailable: strings.TrimSpace(deps.Config.ResendAPIKey) != "",
		ProviderHostedMode:   deps.Config.IsProviderHostedMSP(),
	}
	mux.Handle(portal.PortalBootstrapPath, portalAPILimiter.Middleware(sessionAuth(portal.HandlePortalBootstrapWithEnvironment(deps.MagicLinks, deps.Registry, portalCommercialLookup, portalEnv, portalSetupFacts))))
	mux.Handle(portal.PortalDashboardPath, portalAPILimiter.Middleware(accountSessionAuth(accountIDFromPortalRequest, portal.HandlePortalDashboardWithSetupFacts(deps.Registry, portalSetupFacts))))
	mux.Handle(portal.PortalWorkspacePath, portalAPILimiter.Middleware(accountSessionAuth(accountIDFromPortalRequest, portal.HandlePortalWorkspaceDetail(deps.Registry))))

	if deps.Config.UsesStripeBilling() {
		// Stripe Customer Portal redirect (session + account-membership authenticated)
		billingCfg := portal.BillingPortalConfig{
			StripeAPIKey:       deps.Config.StripeAPIKey,
			ReturnURL:          buildCPURL(deps.Config.BaseURL, portal.PortalPagePath, nil),
			MSPConfigurationID: deps.Config.StripeMSPPortalConfigurationID,
		}
		mux.Handle(portal.PortalBillingPath, portalAPILimiter.Middleware(accountSessionAuth(accountIDFromPortalRequest, portal.HandleBillingPortalRedirect(deps.Registry, billingCfg))))
	}
	mux.Handle(portal.PortalCommercialProxyPath, portalAPILimiter.Middleware(sessionAuth(portal.HandleCommercialProxy(portal.CommercialProxyConfig{
		BaseURL: deps.Config.LicenseServerURL,
	}))))

	// MSP/Cloud portal HTML page — self-authenticating (shows login form if no session)
	portalPageLimiter := NewCPRateLimiter(60, time.Minute)
	mux.Handle(portal.PortalPagePath, portalPageLimiter.Middleware(http.HandlerFunc(portal.HandlePortalPageWithEnvironment(deps.MagicLinks, deps.Registry, portalCommercialLookup, controlPlaneFaviconHref(), portalEnv, portalSetupFacts))))
	// Bare origin visits redirect to /portal rather than serving a dead 404.
	mux.Handle("GET /{$}", portalPageLimiter.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, portal.PortalPagePath, http.StatusFound)
	})))
}

// NewHostedEntitlementsService builds the entitlement service with the
// provider posture applied.
//
// Hosting and licensing are set separately and deliberately: hosting bounds
// what capabilities a lease may claim, while the licence only decides whether
// release-build client runtimes can verify it. Wiring one without the other is
// how an unlicensed provider control plane came to mint leases claiming relay,
// mobile and push.
func NewHostedEntitlementsService(cfg *CPConfig, reg *registry.TenantRegistry) *entitlements.Service {
	svc := entitlements.NewService(reg, cfg.BaseURL, cfg.TrialActivationPrivateKey)
	svc.SetLocalMSPBilling(cfg.IsMSPControlPlane())
	if cfg.IsProviderHostedMSP() {
		svc.SetProviderHosted(true)
		svc.SetProviderLicense(cfg.ProviderMSPLicenseKey)
	}
	return svc
}
