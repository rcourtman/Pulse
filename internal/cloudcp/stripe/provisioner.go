package stripe

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	cpauth "github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/auth"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/cpmetrics"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/docker"
	cpemail "github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/email"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/entitlements"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/lifecycle"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/registry"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/cloudauth"
	pkglicensing "github.com/rcourtman/pulse-go-rewrite/pkg/licensing"
	"github.com/rs/zerolog/log"
)

// Provisioner orchestrates tenant creation, billing state updates, and
// container lifecycle in response to Stripe events.
type Provisioner struct {
	registry                  *registry.TenantRegistry
	tenantsDir                string
	docker                    *docker.Manager // nil if Docker is unavailable
	magicLinks                *cpauth.Service // nil if magic links disabled
	baseURL                   string          // e.g. "https://cloud.pulserelay.pro"
	allowDockerless           bool
	emailSender               cpemail.Sender
	emailFrom                 string
	trialActivationPrivateKey string
	hostedEntitlements        *entitlements.Service
	workspaceLimitPolicy      registry.WorkspaceLimitPolicy
	chownFile                 func(string, int, int) error
	admissionCheck            AdmissionCheck
}

type ProvisionerOption func(*Provisioner)

type AdmissionCheck func(context.Context) error

func WithTrialActivationPrivateKey(privateKey string) ProvisionerOption {
	return func(p *Provisioner) {
		if p == nil {
			return
		}
		p.trialActivationPrivateKey = strings.TrimSpace(privateKey)
	}
}

func WithAdmissionCheck(check AdmissionCheck) ProvisionerOption {
	return func(p *Provisioner) {
		if p == nil {
			return
		}
		p.admissionCheck = check
	}
}

func WithHostedEntitlementService(service *entitlements.Service) ProvisionerOption {
	return func(p *Provisioner) {
		if p == nil {
			return
		}
		p.hostedEntitlements = service
	}
}

func WithDefaultMSPPlanVersion(planVersion string) ProvisionerOption {
	return func(p *Provisioner) {
		if p == nil {
			return
		}
		planVersion = canonicalizeProvisionedPlanVersion(planVersion)
		if planVersion != "" {
			p.workspaceLimitPolicy.ProviderMSPPlanVersion = planVersion
		}
	}
}

// WithWorkspaceLimitPolicy enables only explicitly configured local MSP
// authority. WithDefaultMSPPlanVersion alone never enables that authority.
func WithWorkspaceLimitPolicy(policy registry.WorkspaceLimitPolicy) ProvisionerOption {
	return func(p *Provisioner) {
		if p != nil {
			p.workspaceLimitPolicy = policy
		}
	}
}

type provisioningCleanupState struct {
	tenantID      string
	tenantDataDir string
	containerID   string
	tenantCreated bool
	release       func()
}

// NewProvisioner creates a Provisioner.
func NewProvisioner(reg *registry.TenantRegistry, tenantsDir string, dockerMgr *docker.Manager, magicLinks *cpauth.Service, baseURL string, emailSender cpemail.Sender, emailFrom string, allowDockerless bool, opts ...ProvisionerOption) *Provisioner {
	p := &Provisioner{
		registry:        reg,
		tenantsDir:      tenantsDir,
		docker:          dockerMgr,
		magicLinks:      magicLinks,
		baseURL:         baseURL,
		allowDockerless: allowDockerless,
		emailSender:     emailSender,
		emailFrom:       strings.TrimSpace(emailFrom),
		chownFile:       os.Chown,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(p)
		}
	}
	if p.hostedEntitlements == nil {
		p.hostedEntitlements = entitlements.NewService(p.registry, p.baseURL, p.trialActivationPrivateKey)
	}
	return p
}

const (
	// Hosted tenant containers run the Pulse process as the `pulse` user, which
	// is currently UID/GID 1000 in the shipped image. Immutable hosted files
	// must be owned for that runtime user at write time because startup chown is
	// intentionally skipped for those mounts.
	hostedTenantRuntimeUID = 1000
	hostedTenantRuntimeGID = 1000
)

func (p *Provisioner) tenantDataDir(tenantID string) string {
	return filepath.Join(p.tenantsDir, tenantID)
}

func (p *Provisioner) ensureTenantDirs(tenantID string) (tenantDataDir, secretsDir string, err error) {
	tenantDataDir = p.tenantDataDir(tenantID)
	if err := os.MkdirAll(tenantDataDir, 0o755); err != nil {
		return "", "", fmt.Errorf("create tenant data dir: %w", err)
	}
	secretsDir = filepath.Join(tenantDataDir, "secrets")
	if err := os.MkdirAll(secretsDir, 0o700); err != nil {
		return "", "", fmt.Errorf("create tenant secrets dir: %w", err)
	}
	return tenantDataDir, secretsDir, nil
}

func (p *Provisioner) writeHandoffKey(secretsDir string) error {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return fmt.Errorf("generate handoff key: %w", err)
	}
	path := filepath.Join(secretsDir, "handoff.key")
	if err := os.WriteFile(path, key, 0o600); err != nil {
		return fmt.Errorf("write handoff key: %w", err)
	}
	if err := p.ensureHostedRuntimeFileOwnership(path); err != nil {
		return fmt.Errorf("set handoff key ownership: %w", err)
	}
	return nil
}

func (p *Provisioner) writeCloudHandoffKey(tenantDataDir string) error {
	key, err := cloudauth.GenerateHandoffKey()
	if err != nil {
		return fmt.Errorf("generate cloud handoff key: %w", err)
	}
	path := filepath.Join(tenantDataDir, cloudauth.HandoffKeyFile)
	if err := os.WriteFile(path, key, 0o600); err != nil {
		return fmt.Errorf("write cloud handoff key: %w", err)
	}
	if err := p.ensureHostedRuntimeFileOwnership(path); err != nil {
		return fmt.Errorf("set cloud handoff key ownership: %w", err)
	}
	return nil
}

func (p *Provisioner) ensureHostedRuntimeFileOwnership(path string) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("path is required")
	}
	chownFile := p.chownFile
	if chownFile == nil {
		chownFile = os.Chown
	}
	if os.Geteuid() != 0 && reflect.ValueOf(chownFile).Pointer() == reflect.ValueOf(os.Chown).Pointer() {
		return nil
	}
	if err := chownFile(path, hostedTenantRuntimeUID, hostedTenantRuntimeGID); err != nil {
		return err
	}
	return nil
}

func (p *Provisioner) ensureHostedDefaultPersistence(tenantDataDir string) error {
	mtp := config.NewMultiTenantPersistence(tenantDataDir)
	if _, err := mtp.GetPersistence("default"); err != nil {
		return fmt.Errorf("initialize hosted default persistence: %w", err)
	}
	return nil
}

func (p *Provisioner) buildSeededTenantOrganization(accountID, tenantID, displayName, fallbackOwnerEmail string) (*models.Organization, error) {
	now := time.Now().UTC()
	org := &models.Organization{
		ID:          tenantID,
		DisplayName: strings.TrimSpace(displayName),
		Status:      models.OrgStatusActive,
		CreatedAt:   now,
	}
	if org.DisplayName == "" {
		org.DisplayName = tenantID
	}

	type memberSeed struct {
		userID string
		email  string
		role   models.OrganizationRole
	}
	type ownerCandidate struct {
		userID    string
		email     string
		createdAt time.Time
	}

	memberSeeds := map[string]memberSeed{}
	ownerEmail := strings.ToLower(strings.TrimSpace(fallbackOwnerEmail))
	ownerUserID := ""
	var fallbackOwner *ownerCandidate

	if p.registry != nil && strings.TrimSpace(accountID) != "" {
		memberships, err := p.registry.ListMembersByAccount(accountID)
		if err != nil {
			return nil, fmt.Errorf("list account members for %s: %w", accountID, err)
		}
		for _, membership := range memberships {
			if membership == nil || strings.TrimSpace(membership.UserID) == "" {
				continue
			}
			user, err := p.registry.GetUser(membership.UserID)
			if err != nil {
				return nil, fmt.Errorf("get account user %s: %w", membership.UserID, err)
			}
			if user == nil {
				return nil, fmt.Errorf("account membership references missing user %s", membership.UserID)
			}
			email := strings.ToLower(strings.TrimSpace(user.Email))
			if email == "" {
				return nil, fmt.Errorf("account member %s has empty email", membership.UserID)
			}
			userID := strings.TrimSpace(user.ID)
			if userID == "" {
				return nil, fmt.Errorf("account member %s has empty stable user id", membership.UserID)
			}
			role := models.OrganizationRoleFromAccountRole(string(membership.Role))
			if existing, ok := memberSeeds[userID]; !ok || models.OrganizationRoleAtLeast(role, existing.role) {
				memberSeeds[userID] = memberSeed{userID: userID, email: email, role: role}
			}
			if ownerEmail != "" && ownerEmail == email {
				ownerUserID = userID
			}
			if membership.Role == registry.MemberRoleOwner {
				candidate := ownerCandidate{
					userID:    userID,
					email:     email,
					createdAt: membership.CreatedAt.UTC(),
				}
				if fallbackOwner == nil ||
					candidate.createdAt.Before(fallbackOwner.createdAt) ||
					(candidate.createdAt.Equal(fallbackOwner.createdAt) && candidate.userID < fallbackOwner.userID) {
					fallbackOwner = &candidate
				}
			}
		}
	}
	if ownerEmail == "" && fallbackOwner != nil {
		ownerEmail = fallbackOwner.email
		ownerUserID = fallbackOwner.userID
	}

	if ownerEmail != "" {
		if ownerUserID == "" && p.registry != nil {
			if user, err := p.registry.GetUserByEmail(ownerEmail); err != nil {
				return nil, fmt.Errorf("lookup owner user by email: %w", err)
			} else if user != nil {
				ownerUserID = strings.TrimSpace(user.ID)
			}
		}
		if ownerUserID == "" {
			return nil, fmt.Errorf("owner contact email %s has no stable registry user id", ownerEmail)
		}
		memberSeeds[ownerUserID] = memberSeed{userID: ownerUserID, email: ownerEmail, role: models.OrgRoleOwner}
		org.OwnerUserID = ownerUserID
		org.OwnerEmail = ownerEmail
	}

	memberIDs := make([]string, 0, len(memberSeeds))
	for userID := range memberSeeds {
		memberIDs = append(memberIDs, userID)
	}
	sort.Slice(memberIDs, func(i, j int) bool {
		left := memberSeeds[memberIDs[i]]
		right := memberSeeds[memberIDs[j]]
		if left.email != right.email {
			return left.email < right.email
		}
		return left.userID < right.userID
	})

	members := make([]models.OrganizationMember, 0, len(memberIDs))
	for _, userID := range memberIDs {
		seed := memberSeeds[userID]
		addedBy := org.OwnerUserID
		if addedBy == "" {
			addedBy = seed.userID
		}
		members = append(members, models.OrganizationMember{
			UserID:  seed.userID,
			Email:   seed.email,
			Role:    seed.role,
			AddedAt: now,
			AddedBy: addedBy,
		})
	}
	org.Members = members
	return org, nil
}

func (p *Provisioner) seedTenantOrganizationMetadata(tenantDataDir, accountID, tenantID, displayName, fallbackOwnerEmail string) error {
	mtp := config.NewMultiTenantPersistence(tenantDataDir)
	org, err := p.buildSeededTenantOrganization(accountID, tenantID, displayName, fallbackOwnerEmail)
	if err != nil {
		return err
	}
	if err := mtp.SaveOrganization(org); err != nil {
		return fmt.Errorf("save tenant organization metadata: %w", err)
	}

	orgsDir := filepath.Join(tenantDataDir, "orgs")
	orgDir := filepath.Join(orgsDir, tenantID)
	orgFile := filepath.Join(orgDir, "org.json")
	for _, path := range []string{orgsDir, orgDir, orgFile} {
		if err := p.ensureHostedRuntimeFileOwnership(path); err != nil {
			return fmt.Errorf("set tenant organization ownership for %s: %w", path, err)
		}
	}
	return nil
}

func (p *Provisioner) pollHealth(ctx context.Context, containerID string) bool {
	if p.docker == nil || containerID == "" {
		return false
	}
	const (
		interval = 2 * time.Second
		timeout  = 60 * time.Second
	)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	timeoutTimer := time.NewTimer(timeout)
	defer timeoutTimer.Stop()

	for {
		ok, err := p.docker.HealthCheck(ctx, containerID)
		if err == nil && ok {
			return true
		}

		select {
		case <-ctx.Done():
			return false
		case <-timeoutTimer.C:
			return false
		case <-ticker.C:
		}
	}
}

func (p *Provisioner) generateAndLogPortalMagicLink(email, tenantID string) {
	if p.magicLinks == nil || email == "" {
		return
	}
	token, err := p.magicLinks.GeneratePortalToken(email, tenantID)
	if err != nil {
		log.Error().Err(err).Str("tenant_id", tenantID).Msg("Failed to generate Pulse Account magic link token")
		return
	}
	magicURL := cpauth.BuildVerifyURL(p.baseURL, token)
	if magicURL == "" {
		log.Error().
			Str("tenant_id", tenantID).
			Str("base_url", strings.TrimSpace(p.baseURL)).
			Msg("Failed to build Pulse Account magic link URL")
		return
	}

	// Try to send email
	if p.emailSender != nil && p.emailFrom != "" {
		htmlBody, textBody, err := cpemail.RenderMagicLinkEmail(cpemail.MagicLinkData{
			MagicLinkURL: magicURL,
		})
		if err != nil {
			log.Error().Err(err).Str("tenant_id", tenantID).Msg("Failed to render magic link email")
		} else {
			if sendErr := p.emailSender.Send(context.Background(), cpemail.Message{
				From:    p.emailFrom,
				To:      email,
				Subject: "Sign in to Pulse",
				HTML:    htmlBody,
				Text:    textBody,
			}); sendErr != nil {
				log.Error().Err(sendErr).
					Str("tenant_id", tenantID).
					Str("email", email).
					Msg("Failed to send Pulse Account magic link email — falling back to log")
			} else {
				log.Info().
					Str("tenant_id", tenantID).
					Str("email", email).
					Msg("Pulse Account magic link email sent")
				return // Email sent successfully, don't log the URL
			}
		}
	}

	// Fallback: log the Pulse Account magic link URL.
	log.Info().
		Str("tenant_id", tenantID).
		Str("email", email).
		Str("magic_link_url_redacted", redactMagicLinkURL(magicURL)).
		Msg("Pulse Account magic link generated for new tenant")
}

func redactMagicLinkURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil {
		return ""
	}
	if u.Scheme == "" || u.Host == "" {
		return ""
	}
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

func (p *Provisioner) writeBillingState(tenantDataDir string, state *pkglicensing.BillingState) error {
	billingStore := config.NewFileBillingStore(tenantDataDir)
	if err := billingStore.SaveBillingState("default", state); err != nil {
		return fmt.Errorf("write billing state: %w", err)
	}
	if err := p.ensureHostedRuntimeFileOwnership(filepath.Join(tenantDataDir, "billing.json")); err != nil {
		return fmt.Errorf("set billing state ownership: %w", err)
	}
	return nil
}

func (p *Provisioner) writeHostedEntitlementLeaseState(tenant *registry.Tenant, subState pkglicensing.SubscriptionState, planVersion, stripeCustomerID, stripeSubscriptionID, stripePriceID string) error {
	if tenant == nil {
		return fmt.Errorf("tenant is nil")
	}
	tenantDataDir := p.tenantDataDir(tenant.ID)
	if p.hostedEntitlements == nil {
		return fmt.Errorf("hosted entitlement service is unavailable")
	}
	state, err := p.hostedEntitlements.IssueTenantBillingState(tenant, subState, planVersion, stripeCustomerID, stripeSubscriptionID, stripePriceID)
	if err != nil {
		return err
	}
	return p.writeBillingState(tenantDataDir, state)
}

func (p *Provisioner) maybeStartContainer(ctx context.Context, tenantID, tenantDataDir string) (containerID string, err error) {
	if p.docker == nil {
		if p.allowDockerless {
			log.Warn().
				Str("tenant_id", tenantID).
				Msg("Docker unavailable; CP_ALLOW_DOCKERLESS_PROVISIONING enabled")
			return "", nil
		}
		return "", fmt.Errorf("docker manager unavailable")
	}
	id, err := p.docker.CreateAndStart(ctx, tenantID, tenantDataDir)
	if err != nil {
		if id == "" && p.allowDockerless && dockerUnavailableError(err) {
			log.Warn().
				Err(err).
				Str("tenant_id", tenantID).
				Msg("Docker start failed; continuing because CP_ALLOW_DOCKERLESS_PROVISIONING is enabled")
			return "", nil
		}
		return id, err
	}
	return id, nil
}

func dockerUnavailableError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "cannot connect to the docker daemon"):
		return true
	case strings.Contains(msg, "dial unix") && strings.Contains(msg, "docker.sock"):
		return true
	case strings.Contains(msg, "connection refused"):
		return true
	case strings.Contains(msg, "no such file or directory") && strings.Contains(msg, "docker.sock"):
		return true
	default:
		return false
	}
}

func (p *Provisioner) enforceAdmission(ctx context.Context, operation string) error {
	if p == nil || p.admissionCheck == nil {
		return nil
	}
	if err := p.admissionCheck(ctx); err != nil {
		return fmt.Errorf("%s admission denied: %w", operation, err)
	}
	return nil
}

func (p *Provisioner) ensureAccountOwnerMembership(accountID, email string) error {
	accountID = strings.TrimSpace(accountID)
	email = strings.ToLower(strings.TrimSpace(email))
	if accountID == "" || email == "" {
		return nil
	}
	if p.registry == nil {
		return fmt.Errorf("registry is required")
	}

	user, err := p.registry.GetUserByEmail(email)
	if err != nil {
		return fmt.Errorf("lookup user by email: %w", err)
	}
	if user == nil {
		userID, genErr := registry.GenerateUserID()
		if genErr != nil {
			return fmt.Errorf("generate user id: %w", genErr)
		}
		candidate := &registry.User{
			ID:    userID,
			Email: email,
		}
		if createErr := p.registry.CreateUser(candidate); createErr != nil {
			reloaded, reloadErr := p.registry.GetUserByEmail(email)
			if reloadErr != nil || reloaded == nil {
				return fmt.Errorf("create user: %w", createErr)
			}
			user = reloaded
		} else {
			user = candidate
		}
	}

	m, err := p.registry.GetMembership(accountID, user.ID)
	if err != nil {
		return fmt.Errorf("lookup membership: %w", err)
	}
	if m == nil {
		m = &registry.AccountMembership{
			AccountID: accountID,
			UserID:    user.ID,
			Role:      registry.MemberRoleOwner,
		}
		if createErr := p.registry.CreateMembership(m); createErr != nil {
			reloaded, reloadErr := p.registry.GetMembership(accountID, user.ID)
			if reloadErr != nil || reloaded == nil {
				return fmt.Errorf("create membership: %w", createErr)
			}
		}
	}

	_ = p.registry.UpdateUserLastLogin(user.ID)
	return nil
}

func (p *Provisioner) maybeStopAndRemoveContainer(ctx context.Context, containerID string) error {
	if p.docker == nil || strings.TrimSpace(containerID) == "" {
		return nil
	}
	return p.docker.StopAndRemove(ctx, containerID)
}

func (p *Provisioner) rollbackProvisioning(state provisioningCleanupState) {
	if p == nil {
		return
	}

	// Use a fresh context so cleanup still runs if the request context was canceled.
	cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := p.maybeStopAndRemoveContainer(cleanupCtx, state.containerID); err != nil {
		log.Warn().
			Err(err).
			Str("tenant_id", state.tenantID).
			Str("container_id", state.containerID).
			Msg("Provisioning rollback: failed to remove container; retaining tenant data and registry")
		return
	}

	if state.tenantCreated && strings.TrimSpace(state.tenantID) != "" {
		if err := p.registry.Delete(state.tenantID); err != nil {
			log.Warn().
				Err(err).
				Str("tenant_id", state.tenantID).
				Msg("Provisioning rollback: failed to delete tenant registry record")
		}
	}

	if strings.TrimSpace(state.tenantDataDir) == "" {
		return
	}
	if err := os.RemoveAll(state.tenantDataDir); err != nil {
		log.Warn().
			Err(err).
			Str("tenant_id", state.tenantID).
			Str("tenant_data_dir", state.tenantDataDir).
			Msg("Provisioning rollback: failed to remove tenant data directory")
	}
}

// HandleCheckout provisions a new tenant from a checkout.session.completed event.
func (p *Provisioner) HandleCheckout(ctx context.Context, session CheckoutSession) (err error) {
	cpmetrics.ProvisioningTotal.WithLabelValues("attempt").Inc()
	cleanup := provisioningCleanupState{}
	skippedExisting := false
	defer func() {
		outcome := "success"
		if err != nil {
			outcome = "error"
			p.rollbackProvisioning(cleanup)
		} else if skippedExisting {
			outcome = "skipped_existing"
		}
		cpmetrics.ProvisioningTotal.WithLabelValues(outcome).Inc()
		if cleanup.release != nil {
			cleanup.release()
		}
	}()

	customerID := strings.TrimSpace(session.Customer)
	if customerID == "" {
		return fmt.Errorf("checkout session missing customer")
	}
	if !IsSafeStripeID(customerID) {
		return fmt.Errorf("invalid stripe customer id: %s", customerID)
	}

	email := strings.ToLower(strings.TrimSpace(session.CustomerEmail))
	if email == "" {
		email = strings.ToLower(strings.TrimSpace(session.CustomerDetails.Email))
	}

	accountID := ""

	// Check if a tenant already exists for this Stripe customer
	existing, err := p.registry.GetByStripeCustomerID(customerID)
	if err != nil {
		return fmt.Errorf("lookup existing tenant: %w", err)
	}
	if existing != nil && !abandonedCheckoutTenant(existing) {
		log.Info().
			Str("tenant_id", existing.ID).
			Str("customer_id", customerID).
			Msg("Tenant already exists for Stripe customer, skipping provisioning")
		skippedExisting = true
		return nil
	}
	if err := p.enforceAdmission(ctx, "hosted checkout provisioning"); err != nil {
		return err
	}
	if existing != nil {
		finished, err := p.discardAbandonedCheckout(ctx, existing.ID)
		if err != nil {
			return fmt.Errorf("clear interrupted checkout tenant %s: %w", existing.ID, err)
		}
		if finished {
			skippedExisting = true
			return nil
		}
	}

	// Generate tenant ID
	tenantID, err := registry.GenerateTenantID()
	if err != nil {
		return fmt.Errorf("generate tenant id: %w", err)
	}
	ctx, lease, err := p.registry.AcquireRuntimeLifecycle(ctx, tenantID)
	if err != nil {
		return err
	}
	cleanup.release = func() { _ = lease.Close() }

	planVersion := DerivePlanVersion(session.Metadata, "")

	// Mapping/backfill is a short billing decision. Re-read after admission:
	// neither a stale mapping nor checkout metadata can restore a withdrawal.
	if err := func() error {
		_, authority, err := p.registry.AcquireBillingAuthority(ctx, customerID)
		if err != nil {
			return err
		}
		defer authority.Close()
		sa, err := p.registry.GetStripeAccountByCustomerID(customerID)
		if err != nil {
			return fmt.Errorf("lookup stripe account by customer: %w", err)
		}
		if sa != nil {
			accountID = strings.TrimSpace(sa.AccountID)
			if !ShouldGrantCapabilities(pkglicensing.ParseStoredSubscriptionState(sa.SubscriptionState)) {
				return entitlements.ErrHostedEntitlementInactive
			}
		}
		// Ensure the account exists for this Stripe customer (individual Cloud signup path).
		if accountID == "" {
			kind := registry.AccountKindIndividual
			if session.Metadata != nil {
				switch strings.ToLower(strings.TrimSpace(session.Metadata["account_kind"])) {
				case "msp":
					kind = registry.AccountKindMSP
				case "individual", "":
					kind = registry.AccountKindIndividual
				}
			}

			displayName := ""
			if session.Metadata != nil {
				displayName = strings.TrimSpace(session.Metadata["account_display_name"])
				if displayName == "" {
					displayName = strings.TrimSpace(session.Metadata["display_name"])
				}
			}
			if displayName == "" {
				displayName = email
			}

			newAccountID, err := registry.GenerateAccountID()
			if err != nil {
				return fmt.Errorf("generate account id: %w", err)
			}
			a := &registry.Account{
				ID:          newAccountID,
				Kind:        kind,
				DisplayName: displayName,
			}
			if err := p.registry.CreateAccount(a); err != nil {
				return fmt.Errorf("create account: %w", err)
			}

			newSA := &registry.StripeAccount{
				AccountID:                 a.ID,
				StripeCustomerID:          customerID,
				StripeSubscriptionID:      strings.TrimSpace(session.Subscription),
				PlanVersion:               planVersion,
				SubscriptionState:         InitialSubscriptionStateForCheckout(session.Metadata),
				StripeSubItemWorkspacesID: "",
			}
			if err := p.registry.CreateStripeAccount(newSA); err != nil {
				// Best-effort fallback: if a competing worker created the row, reuse it.
				existingSA, getErr := p.registry.GetStripeAccountByCustomerID(customerID)
				if getErr != nil || existingSA == nil {
					return fmt.Errorf("create stripe account mapping: %w", err)
				}
				accountID = strings.TrimSpace(existingSA.AccountID)
			} else {
				accountID = a.ID
			}
		} else if sa != nil {
			// Backfill subscription ID/plan version if the mapping exists but hasn't been updated yet.
			changed := false
			if strings.TrimSpace(sa.StripeSubscriptionID) == "" && strings.TrimSpace(session.Subscription) != "" {
				sa.StripeSubscriptionID = strings.TrimSpace(session.Subscription)
				changed = true
			}
			if strings.TrimSpace(sa.PlanVersion) == "" && strings.TrimSpace(planVersion) != "" {
				sa.PlanVersion = strings.TrimSpace(planVersion)
				changed = true
			}
			if changed {
				if updateErr := p.registry.UpdateStripeAccount(sa); updateErr != nil {
					return fmt.Errorf("backfill Stripe account metadata: %w", updateErr)
				}
			}
		}

		return nil
	}(); err != nil {
		return err
	}

	if err := p.ensureAccountOwnerMembership(accountID, email); err != nil {
		return fmt.Errorf("ensure account owner membership: %w", err)
	}

	tenantDataDir, secretsDir, err := p.ensureTenantDirs(tenantID)
	if err != nil {
		return fmt.Errorf("prepare tenant directories for %s: %w", tenantID, err)
	}
	cleanup.tenantDataDir = tenantDataDir
	if err := p.writeHandoffKey(secretsDir); err != nil {
		return fmt.Errorf("write handoff key for tenant %s: %w", tenantID, err)
	}
	if err := p.writeCloudHandoffKey(tenantDataDir); err != nil {
		return fmt.Errorf("write cloud handoff key for tenant %s: %w", tenantID, err)
	}
	if err := p.ensureHostedDefaultPersistence(tenantDataDir); err != nil {
		return fmt.Errorf("initialize hosted default persistence for tenant %s: %w", tenantID, err)
	}
	tenantDisplayName := ""
	if session.Metadata != nil {
		tenantDisplayName = strings.TrimSpace(session.Metadata["display_name"])
		if tenantDisplayName == "" {
			tenantDisplayName = strings.TrimSpace(session.Metadata["account_display_name"])
		}
	}
	if err := p.seedTenantOrganizationMetadata(tenantDataDir, accountID, tenantID, tenantDisplayName, email); err != nil {
		return fmt.Errorf("seed tenant organization metadata for tenant %s: %w", tenantID, err)
	}

	// Insert registry record
	tenant := &registry.Tenant{
		ID:                   tenantID,
		AccountID:            strings.TrimSpace(accountID),
		DisplayName:          tenantDisplayName,
		Email:                email,
		State:                registry.TenantStateProvisioning,
		StripeCustomerID:     customerID,
		StripeSubscriptionID: strings.TrimSpace(session.Subscription),
		PlanVersion:          planVersion,
	}
	if err := p.withCheckoutAuthority(ctx, tenant, func() error {
		// Recheck before both insertion and signing, after slow file setup.
		current, err := p.registry.GetByStripeCustomerID(customerID)
		if err != nil {
			return err
		}
		if current != nil {
			return fmt.Errorf("checkout tenant already exists")
		}
		if err := p.registry.Create(tenant); err != nil {
			return fmt.Errorf("create tenant record: %w", err)
		}
		cleanup.tenantID = tenantID
		cleanup.tenantCreated = true
		return p.writeHostedEntitlementLeaseState(tenant, pkglicensing.SubStateActive, planVersion, customerID, strings.TrimSpace(session.Subscription), "")
	}); err != nil {
		return fmt.Errorf("write initial hosted entitlement state for tenant %s: %w", tenantID, err)
	}

	// Start container if Docker is available.
	containerID, err := p.maybeStartContainer(ctx, tenantID, tenantDataDir)
	cleanup.containerID = containerID
	if err != nil {
		return fmt.Errorf("start container: %w", err)
	}
	tenant.ContainerID = containerID
	cleanup.containerID = containerID

	// Poll health check before declaring the tenant active.
	if containerID == "" {
		if p.allowDockerless {
			if err := p.completeCheckoutProvisioning(ctx, tenant); err != nil {
				return fmt.Errorf("update tenant record: %w", err)
			}
			p.generateAndLogPortalMagicLink(email, tenantID)
			log.Warn().
				Str("tenant_id", tenantID).
				Msg("Provisioned without container because CP_ALLOW_DOCKERLESS_PROVISIONING is enabled")
			return nil
		}
		return fmt.Errorf("container did not start for tenant %s", tenantID)
	}
	if p.pollHealth(ctx, containerID) {
		if err := p.completeCheckoutProvisioning(ctx, tenant); err != nil {
			return fmt.Errorf("update tenant record: %w", err)
		}
		p.generateAndLogPortalMagicLink(email, tenantID)
	} else {
		log.Warn().
			Str("tenant_id", tenantID).
			Str("container_id", containerID[:min(12, len(containerID))]).
			Msg("Container health check timed out; aborting provisioning")
		return fmt.Errorf("tenant %s container failed health check", tenantID)
	}

	log.Info().
		Str("tenant_id", tenantID).
		Str("customer_id", customerID).
		Str("email", email).
		Str("plan_version", planVersion).
		Msg("Tenant provisioned from checkout")

	return nil
}

func normalizeStripeAccountSubscriptionState(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "active":
		return "active"
	case "trialing":
		return "trial"
	case "canceled":
		return "canceled"
	case "past_due", "unpaid":
		return "past_due"
	case "paused":
		return "suspended"
	default:
		return "expired"
	}
}

func applyStripeAccountGraceWindow(sa *registry.StripeAccount, subState pkglicensing.SubscriptionState, now time.Time) {
	if sa == nil {
		return
	}
	if subState == pkglicensing.SubStateGrace {
		// A start kept on a withdrawn account belongs to grace that already ran
		// out; reaching here means a different subscription, so begin again.
		if sa.GraceStartedAt == nil || *sa.GraceStartedAt <= 0 || !storedInGrace(sa) {
			ts := now.UTC().Unix()
			sa.GraceStartedAt = &ts
		}
		return
	}
	sa.GraceStartedAt = nil
}

// resolveUpdatedPlanVersion prefers a known Stripe price ID over checkout-era
// subscription metadata so plan upgrades and downgrades in Stripe Customer
// Portal update plan_version and workspace limits immediately.
func resolveUpdatedPlanVersion(metadata map[string]string, priceID string, existingPlan string) string {
	if mapped, ok := pkglicensing.PlanVersionForPriceID(priceID); ok && mapped != "" {
		return canonicalizeProvisionedPlanVersion(mapped)
	}
	if derived := DerivePlanVersion(metadata, priceID); derived != "" && derived != "stripe" {
		return canonicalizeProvisionedPlanVersion(derived)
	}
	return canonicalizeProvisionedPlanVersion(existingPlan)
}

func applyStripeAccountPeriodBounds(sa *registry.StripeAccount, sub Subscription) {
	if sa == nil {
		return
	}
	if sub.TrialEnd > 0 {
		ts := sub.TrialEnd
		sa.TrialEndsAt = &ts
	} else if normalizeStripeAccountSubscriptionState(sub.Status) != "trial" {
		sa.TrialEndsAt = nil
	}
	if periodEnd := sub.EffectiveCurrentPeriodEnd(); periodEnd > 0 {
		ts := periodEnd
		sa.CurrentPeriodEnd = &ts
	}
}

func canonicalizeProvisionedPlanVersion(planVersion string) string {
	return pkglicensing.CanonicalizePlanVersion(strings.TrimSpace(planVersion))
}

// ProvisionWorkspace provisions a new workspace (tenant) under an account, without Stripe checkout.
func (p *Provisioner) ProvisionWorkspace(ctx context.Context, accountID, displayName string) (tenant *registry.Tenant, err error) {
	return p.ProvisionWorkspaceForOwner(ctx, accountID, displayName, "")
}

// ProvisionWorkspaceForOwner provisions a new workspace under an account and
// seeds the acting owner identity when it is known at creation time.
func (p *Provisioner) ProvisionWorkspaceForOwner(ctx context.Context, accountID, displayName, ownerEmail string) (tenant *registry.Tenant, err error) {
	return p.ProvisionWorkspaceForOwnerWithPolicy(ctx, accountID, displayName, ownerEmail, p.workspaceLimitPolicy)
}

func (p *Provisioner) ProvisionWorkspaceForOwnerWithPolicy(ctx context.Context, accountID, displayName, ownerEmail string, policy registry.WorkspaceLimitPolicy) (tenant *registry.Tenant, err error) {
	cpmetrics.ProvisioningTotal.WithLabelValues("attempt").Inc()
	cleanup := provisioningCleanupState{}
	defer func() {
		outcome := "success"
		if err != nil {
			outcome = "error"
			p.rollbackProvisioning(cleanup)
		}
		cpmetrics.ProvisioningTotal.WithLabelValues(outcome).Inc()
		if cleanup.release != nil {
			cleanup.release()
		}
	}()

	accountID = strings.TrimSpace(accountID)
	displayName = strings.TrimSpace(displayName)
	if accountID == "" {
		return nil, fmt.Errorf("missing account id")
	}
	if displayName == "" {
		return nil, fmt.Errorf("missing display name")
	}
	ownerEmail = strings.ToLower(strings.TrimSpace(ownerEmail))
	// Refuse before creating an owner identity, directories, keys or runtime.
	if _, err := p.registry.ResolveWorkspaceAdmission(ctx, accountID, policy); err != nil {
		return nil, err
	}
	if err := p.enforceAdmission(ctx, "hosted workspace provisioning"); err != nil {
		return nil, err
	}

	tenantID, err := registry.GenerateTenantID()
	if err != nil {
		return nil, fmt.Errorf("generate tenant id: %w", err)
	}
	ctx, lease, err := p.registry.AcquireRuntimeLifecycle(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	cleanup.release = func() { _ = lease.Close() }

	tenant = &registry.Tenant{
		ID:          tenantID,
		AccountID:   accountID,
		DisplayName: displayName,
		State:       registry.TenantStateProvisioning,
	}
	if err := p.registry.CreateWithWorkspaceAdmission(tenant, policy); err != nil {
		return nil, fmt.Errorf("create tenant record: %w", err)
	}
	cleanup.tenantID = tenantID
	cleanup.tenantCreated = true
	if err := p.ensureAccountOwnerMembership(accountID, ownerEmail); err != nil {
		return nil, fmt.Errorf("ensure account owner membership: %w", err)
	}

	tenantDataDir, secretsDir, err := p.ensureTenantDirs(tenantID)
	if err != nil {
		return nil, fmt.Errorf("prepare tenant directories for %s: %w", tenantID, err)
	}
	cleanup.tenantDataDir = tenantDataDir
	if err := p.writeHandoffKey(secretsDir); err != nil {
		return nil, fmt.Errorf("write handoff key for tenant %s: %w", tenantID, err)
	}
	if err := p.writeCloudHandoffKey(tenantDataDir); err != nil {
		return nil, fmt.Errorf("write cloud handoff key for tenant %s: %w", tenantID, err)
	}
	if err := p.ensureHostedDefaultPersistence(tenantDataDir); err != nil {
		return nil, fmt.Errorf("initialize hosted default persistence for tenant %s: %w", tenantID, err)
	}
	if err := p.seedTenantOrganizationMetadata(tenantDataDir, accountID, tenantID, displayName, ownerEmail); err != nil {
		return nil, fmt.Errorf("seed tenant organization metadata for tenant %s: %w", tenantID, err)
	}

	if err := p.withWorkspaceAuthority(ctx, tenant, policy, func(admission *registry.WorkspaceAdmission) error {
		// Admission uses current billing authority, but the initial runtime
		// file keeps its existing lease representation and does not copy the
		// consolidated account's Stripe identity into a client workspace.
		return p.writeHostedEntitlementLeaseState(tenant, pkglicensing.SubStateActive, admission.PlanVersion, "", "", "")
	}); err != nil {
		return nil, fmt.Errorf("write initial hosted entitlement state for tenant %s: %w", tenantID, err)
	}

	containerID, err := p.maybeStartContainer(ctx, tenantID, tenantDataDir)
	cleanup.containerID = containerID
	if err != nil {
		return nil, fmt.Errorf("start container: %w", err)
	}
	if containerID == "" {
		if p.allowDockerless {
			if err := p.completeWorkspaceProvisioning(ctx, tenant, policy); err != nil {
				return nil, fmt.Errorf("update tenant record: %w", err)
			}
			log.Warn().
				Str("tenant_id", tenantID).
				Msg("Provisioned workspace without container because CP_ALLOW_DOCKERLESS_PROVISIONING is enabled")
			return tenant, nil
		}
		return nil, fmt.Errorf("container did not start for tenant %s", tenantID)
	}
	tenant.ContainerID = containerID
	cleanup.containerID = containerID
	if !p.pollHealth(ctx, containerID) {
		return nil, fmt.Errorf("tenant %s container failed health check", tenantID)
	}
	if err := p.completeWorkspaceProvisioning(ctx, tenant, policy); err != nil {
		return nil, fmt.Errorf("update tenant record: %w", err)
	}

	return tenant, nil
}

// DeprovisionWorkspaceContainer stops/removes a workspace container if Docker is available.
func (p *Provisioner) DeprovisionWorkspaceContainer(ctx context.Context, tenant *registry.Tenant) error {
	if tenant == nil {
		return nil
	}
	ctx, lease, current, err := p.lockTenant(ctx, tenant.ID)
	if err != nil {
		return err
	}
	defer lease.Close()
	if err := p.maybeStopAndRemoveContainer(ctx, current.ContainerID); err != nil {
		return fmt.Errorf("stop/remove container: %w", err)
	}
	return nil
}

// HandleSubscriptionUpdated syncs billing state when a subscription changes.
func (p *Provisioner) HandleSubscriptionUpdated(ctx context.Context, sub Subscription) error {
	customerID := strings.TrimSpace(sub.Customer)
	if customerID == "" {
		return fmt.Errorf("subscription missing customer")
	}
	ctx, authority, err := p.registry.AcquireBillingAuthority(ctx, customerID)
	if err != nil {
		return err
	}
	defer authority.Close()
	state := MapSubscriptionStatus(sub.Status)
	if !ShouldGrantCapabilities(state) {
		return p.withdrawSubscription(ctx, sub, state, false)
	}
	if state == pkglicensing.SubStateGrace {
		sa, err := p.registry.GetStripeAccountByCustomerID(customerID)
		if err != nil {
			return fmt.Errorf("lookup stripe account by customer: %w", err)
		}
		if paymentGraceExpired(sa, sub.ID, time.Now().UTC()) {
			return p.HandlePaymentGraceExpired(ctx, sub)
		}
	}

	tenant, err := p.registry.GetByStripeCustomerID(customerID)
	if err != nil {
		return fmt.Errorf("lookup tenant by customer: %w", err)
	}
	if tenant == nil {
		// A failed/new checkout may not have a tenant yet. Do not acknowledge
		// and lose a granting event needed to reconcile its known billing row.
		return p.updateUnprovisionedCheckoutBilling(sub)
	}
	ctx, lease, tenant, err := p.lockTenant(ctx, tenant.ID)
	if err != nil {
		return err
	}
	defer lease.Close()

	subState := MapSubscriptionStatus(sub.Status)
	priceID := sub.FirstPriceID()
	planVersion, knownPrice := pkglicensing.PlanVersionForPriceID(priceID)
	if !knownPrice || planVersion == "" {
		planVersion = DerivePlanVersion(sub.Metadata, priceID)
	}
	// Preserve existing plan version only when the price hasn't changed
	// (same subscription metadata refresh). If the price changed to an
	// unknown ID, keep the opaque fallback so workspace-policy reconciliation
	// does not inherit stale higher-tier metadata.
	if (planVersion == "" || planVersion == "stripe" || strings.HasPrefix(planVersion, "stripe_price:")) &&
		strings.TrimSpace(tenant.PlanVersion) != "" &&
		(priceID == "" || priceID == strings.TrimSpace(tenant.StripePriceID)) {
		planVersion = canonicalizeProvisionedPlanVersion(tenant.PlanVersion)
	}
	planVersion = canonicalizeProvisionedPlanVersion(planVersion)
	// Invoice-driven updates carry no items; keep the price already on record.
	if priceID == "" {
		priceID = strings.TrimSpace(tenant.StripePriceID)
	}

	tenant, canGrant, err := p.registry.ApplyTenantBillingGrant(ctx, tenant.AccountID, tenant.ID, strings.TrimSpace(sub.ID), priceID, planVersion)
	if err != nil {
		return fmt.Errorf("update tenant billing: %w", err)
	}

	if sa, saErr := p.registry.GetStripeAccountByCustomerID(customerID); saErr == nil && sa != nil {
		sa.StripeSubscriptionID = strings.TrimSpace(sub.ID)
		sa.PlanVersion = planVersion
		applyStripeAccountGraceWindow(sa, subState, time.Now().UTC())
		sa.SubscriptionState = normalizeStripeAccountSubscriptionState(sub.Status)
		applyStripeAccountPeriodBounds(sa, sub)
		if updateErr := p.registry.UpdateStripeAccount(sa); updateErr != nil {
			log.Warn().
				Err(updateErr).
				Str("tenant_id", tenant.ID).
				Str("customer_id", customerID).
				Msg("Failed to update stripe account mapping after subscription update")
		}
	}
	if !canGrant {
		return nil
	}
	if tenant.ManualHold {
		subState = pkglicensing.SubStateSuspended
	}
	if err := p.writeHostedEntitlementLeaseState(tenant, subState, planVersion, customerID, strings.TrimSpace(sub.ID), priceID); err != nil {
		return fmt.Errorf("write hosted entitlement state for tenant %s: %w", tenant.ID, err)
	}

	log.Info().
		Str("tenant_id", tenant.ID).
		Str("customer_id", customerID).
		Str("subscription_state", string(subState)).
		Msg("Subscription updated")

	return nil
}

// HandleSubscriptionDeleted revokes capabilities on cancellation.
func (p *Provisioner) HandleSubscriptionDeleted(ctx context.Context, sub Subscription) error {
	sub.Status = "canceled"
	return p.withdrawSubscription(ctx, sub, pkglicensing.SubStateCanceled, false)
}

// HandlePaymentGraceExpired revokes capabilities like a cancellation, but keeps
// the grace start. Stripe can go on reporting the same subscription as past due
// or unpaid, and that must not open another grace window before it is paid.
func (p *Provisioner) HandlePaymentGraceExpired(ctx context.Context, sub Subscription) error {
	sub.Status = "canceled"
	return p.withdrawSubscription(ctx, sub, pkglicensing.SubStateCanceled, true)
}

// Authority withdrawal is independent of the runtime's unfinished-recovery
// hold. Only the on-disk billing-file update waits; renewal/recovery cannot
// recreate the withdrawn registry authority while that file remains fenced.
func (p *Provisioner) withdrawSubscription(ctx context.Context, sub Subscription, state pkglicensing.SubscriptionState, keepGraceStart bool) error {
	customerID := strings.TrimSpace(sub.Customer)
	if customerID == "" {
		return fmt.Errorf("subscription missing customer")
	}
	ctx, authority, err := p.registry.AcquireBillingAuthority(ctx, customerID)
	if err != nil {
		return err
	}
	defer authority.Close()
	// Checkout can already have a billing row while its runtime/tenant is
	// still being prepared. Acknowledging withdrawal must retain that fact.
	if sa, err := p.registry.GetStripeAccountByCustomerID(customerID); err != nil {
		return err
	} else if sa != nil {
		sa.StripeSubscriptionID = strings.TrimSpace(sub.ID)
		sa.SubscriptionState = withdrawalAccountState(sub, state)
		if !keepGraceStart {
			sa.GraceStartedAt = nil
		}
		if err := p.registry.UpdateStripeAccount(sa); err != nil {
			return err
		}
	}
	tenant, err := p.registry.GetByStripeCustomerID(customerID)
	if err != nil {
		return err
	}
	if tenant == nil {
		return nil
	}
	if err := p.registry.SetTenantState(tenant.ID, withdrawnTenantState(state)); err != nil {
		return err
	}
	if err := p.hostedEntitlements.RevokeTenantEntitlement(tenant.ID, time.Now().UTC()); err != nil {
		return err
	}
	ctx, lease, tenant, err := p.lockTenant(ctx, tenant.ID)
	if err != nil {
		return fmt.Errorf("authority withdrawn; billing file deferred: %w", err)
	}
	defer lease.Close()
	if registry.IsTenantDeletionState(tenant.State) {
		return nil
	}
	return p.writeHostedEntitlementLeaseState(tenant, state, tenant.PlanVersion, customerID, strings.TrimSpace(sub.ID), "")
}

func withdrawnTenantState(state pkglicensing.SubscriptionState) registry.TenantState {
	if state == pkglicensing.SubStateSuspended {
		return registry.TenantStateSuspended
	}
	return registry.TenantStateCanceled
}

func withdrawalAccountState(sub Subscription, state pkglicensing.SubscriptionState) string {
	if strings.TrimSpace(sub.Status) != "" {
		return normalizeStripeAccountSubscriptionState(sub.Status)
	}
	return string(state)
}

// HandleInvoicePaymentFailed transitions subscription state to grace/past_due.
// Only the tracked subscription's own invoices count: a failed one-off invoice,
// or one for another subscription, says nothing about the hosted plan.
func (p *Provisioner) HandleInvoicePaymentFailed(ctx context.Context, invoice Invoice) error {
	customerID := strings.TrimSpace(invoice.Customer)
	if customerID == "" {
		return fmt.Errorf("invoice missing customer")
	}
	ctx, authority, err := p.registry.AcquireBillingAuthority(ctx, customerID)
	if err != nil {
		return err
	}
	defer authority.Close()

	sa, err := p.registry.GetStripeAccountByCustomerID(customerID)
	if err != nil {
		return fmt.Errorf("lookup stripe account by customer: %w", err)
	}
	trackedID := ""
	if sa != nil {
		trackedID = strings.TrimSpace(sa.StripeSubscriptionID)
	} else {
		tenant, err := p.registry.GetByStripeCustomerID(customerID)
		if err != nil {
			return fmt.Errorf("lookup tenant by customer: %w", err)
		}
		if tenant != nil {
			trackedID = strings.TrimSpace(tenant.StripeSubscriptionID)
		}
	}
	subscriptionID := invoice.SubscriptionID()
	if subscriptionID == "" || (trackedID != "" && subscriptionID != trackedID) {
		log.Info().
			Str("invoice_id", strings.TrimSpace(invoice.ID)).
			Str("customer_id", customerID).
			Str("subscription_id", subscriptionID).
			Msg("Ignored failed invoice that is not for the tracked subscription")
		return nil
	}

	sub := Subscription{
		ID:       subscriptionID,
		Customer: customerID,
		Status:   "past_due",
	}
	if sa != nil {
		acct, err := p.registry.GetAccount(sa.AccountID)
		if err != nil {
			return fmt.Errorf("lookup account: %w", err)
		}
		if acct != nil && acct.Kind == registry.AccountKindMSP {
			return p.HandleMSPSubscriptionUpdated(ctx, sub)
		}
	}
	return p.HandleSubscriptionUpdated(ctx, sub)
}

// HandleMSPSubscriptionUpdated updates billing state for all tenants under an MSP account.
func (p *Provisioner) HandleMSPSubscriptionUpdated(ctx context.Context, sub Subscription) error {
	customerID := strings.TrimSpace(sub.Customer)
	if customerID == "" {
		return fmt.Errorf("subscription missing customer")
	}
	ctx, authority, err := p.registry.AcquireBillingAuthority(ctx, customerID)
	if err != nil {
		return err
	}
	defer authority.Close()
	if state := MapSubscriptionStatus(sub.Status); !ShouldGrantCapabilities(state) {
		return p.withdrawMSPSubscription(ctx, sub, state, false)
	}

	sa, err := p.registry.GetStripeAccountByCustomerID(customerID)
	if err != nil {
		return fmt.Errorf("lookup stripe account by customer: %w", err)
	}
	if sa == nil {
		log.Warn().Str("customer_id", customerID).Msg("msp subscription.updated: stripe account mapping not found")
		return nil
	}

	account, err := p.registry.GetAccount(sa.AccountID)
	if err != nil {
		return fmt.Errorf("lookup account: %w", err)
	}
	if account == nil {
		log.Warn().Str("account_id", sa.AccountID).Msg("msp subscription.updated: account not found")
		return nil
	}
	if account.Kind != registry.AccountKindMSP {
		if err := p.HandleSubscriptionUpdated(ctx, sub); err != nil {
			return fmt.Errorf("handle non-msp subscription update: %w", err)
		}
		return nil
	}

	subState := MapSubscriptionStatus(sub.Status)
	if subState == pkglicensing.SubStateGrace && paymentGraceExpired(sa, sub.ID, time.Now().UTC()) {
		return p.HandleMSPPaymentGraceExpired(ctx, sub)
	}
	priceID := sub.FirstPriceID()

	planVersion := resolveUpdatedPlanVersion(sub.Metadata, priceID, sa.PlanVersion)
	if planVersion == "" {
		planVersion = "msp_starter"
	}
	planVersion = canonicalizeProvisionedPlanVersion(planVersion)

	tenants, release, err := p.lockAccountTenants(ctx, sa.AccountID)
	if err != nil {
		return err
	}
	defer release()

	// Persist account-level Stripe state.
	subID := strings.TrimSpace(sub.ID)
	if subID != "" {
		sa.StripeSubscriptionID = subID
	}
	sa.PlanVersion = planVersion
	applyStripeAccountGraceWindow(sa, subState, time.Now().UTC())
	sa.SubscriptionState = normalizeStripeAccountSubscriptionState(sub.Status)
	applyStripeAccountPeriodBounds(sa, sub)
	if err := p.registry.UpdateStripeAccount(sa); err != nil {
		return fmt.Errorf("update stripe account: %w", err)
	}

	for _, tenant := range tenants {
		if tenant == nil {
			continue
		}
		effectiveSubID := subID
		if effectiveSubID == "" {
			effectiveSubID = tenant.StripeSubscriptionID
		}
		effectivePriceID := priceID
		if effectivePriceID == "" {
			effectivePriceID = tenant.StripePriceID
		}
		current, canGrant, err := p.registry.ApplyTenantBillingGrant(ctx, tenant.AccountID, tenant.ID, effectiveSubID, effectivePriceID, planVersion)
		if err != nil {
			return fmt.Errorf("update tenant billing: %w", err)
		}
		if !canGrant {
			continue
		}
		tenant = current
		effective := subState
		if tenant.ManualHold {
			effective = pkglicensing.SubStateSuspended
		}

		if err := p.writeHostedEntitlementLeaseState(tenant, effective, planVersion, customerID, effectiveSubID, effectivePriceID); err != nil {
			return fmt.Errorf("write hosted entitlement state for tenant %s: %w", tenant.ID, err)
		}
	}

	log.Info().
		Str("account_id", sa.AccountID).
		Str("customer_id", customerID).
		Str("subscription_state", string(subState)).
		Int("tenants", len(tenants)).
		Msg("MSP subscription updated")

	return nil
}

// HandleMSPSubscriptionDeleted revokes capabilities for all tenants under an MSP account.
func (p *Provisioner) HandleMSPSubscriptionDeleted(ctx context.Context, sub Subscription) error {
	sub.Status = "canceled"
	return p.withdrawMSPSubscription(ctx, sub, pkglicensing.SubStateCanceled, false)
}

// HandleMSPPaymentGraceExpired is HandlePaymentGraceExpired for every tenant
// under an MSP account.
func (p *Provisioner) HandleMSPPaymentGraceExpired(ctx context.Context, sub Subscription) error {
	sub.Status = "canceled"
	return p.withdrawMSPSubscription(ctx, sub, pkglicensing.SubStateCanceled, true)
}

func (p *Provisioner) withdrawMSPSubscription(ctx context.Context, sub Subscription, state pkglicensing.SubscriptionState, keepGraceStart bool) error {
	customerID := strings.TrimSpace(sub.Customer)
	if customerID == "" {
		return fmt.Errorf("subscription missing customer")
	}
	ctx, authority, err := p.registry.AcquireBillingAuthority(ctx, customerID)
	if err != nil {
		return err
	}
	defer authority.Close()
	sa, err := p.registry.GetStripeAccountByCustomerID(customerID)
	if err != nil {
		return err
	}
	if sa == nil {
		return nil
	}
	account, err := p.registry.GetAccount(sa.AccountID)
	if err != nil {
		return err
	}
	if account == nil {
		return nil
	}
	if account.Kind != registry.AccountKindMSP {
		return p.withdrawSubscription(ctx, sub, state, keepGraceStart)
	}
	tenants, err := p.registry.ListByAccountID(sa.AccountID)
	if err != nil {
		return err
	}
	sa.StripeSubscriptionID = strings.TrimSpace(sub.ID)
	sa.SubscriptionState = withdrawalAccountState(sub, state)
	if !keepGraceStart {
		sa.GraceStartedAt = nil
	}
	if err := p.registry.UpdateStripeAccount(sa); err != nil {
		return err
	}
	var problems []error
	// Withdraw every tenant's authority before attempting any runtime lease.
	// A held client must not prevent the other clients from being revoked.
	for _, tenant := range tenants {
		if tenant == nil {
			continue
		}
		if err := p.registry.SetTenantState(tenant.ID, withdrawnTenantState(state)); err != nil {
			problems = append(problems, err)
			continue
		}
		if err := p.hostedEntitlements.RevokeTenantEntitlement(tenant.ID, time.Now().UTC()); err != nil {
			problems = append(problems, err)
		}
	}
	for _, tenant := range tenants {
		if tenant == nil {
			continue
		}
		if err := func() error {
			_, lease, current, err := p.lockTenant(ctx, tenant.ID)
			if err != nil {
				return fmt.Errorf("authority withdrawn; billing file deferred: %w", err)
			}
			defer lease.Close()
			if registry.IsTenantDeletionState(current.State) {
				return nil
			}
			return p.writeHostedEntitlementLeaseState(current, state, current.PlanVersion, customerID, strings.TrimSpace(sub.ID), "")
		}(); err != nil {
			problems = append(problems, err)
		}
	}
	return errors.Join(problems...)
}

func (p *Provisioner) lockTenant(ctx context.Context, id string) (context.Context, *lifecycle.Lease, *registry.Tenant, error) {
	ctx, lease, err := p.registry.AcquireRuntimeLifecycle(ctx, id)
	if err != nil {
		return ctx, nil, nil, err
	}
	tenant, err := p.registry.Get(id)
	if err != nil || tenant == nil {
		_ = lease.Close()
		if err == nil {
			err = fmt.Errorf("tenant %s no longer exists", id)
		}
		return ctx, nil, nil, err
	}
	return ctx, lease, tenant, nil
}

// Positive grants/plan changes wait for the affected data transactions.
// Withdrawal uses its separate authority path above, so an abandoned runtime
// recovery can never indefinitely block revocation.
func (p *Provisioner) lockAccountTenants(ctx context.Context, accountID string) ([]*registry.Tenant, func(), error) {
	tenants, err := p.registry.ListByAccountID(accountID)
	if err != nil {
		return nil, nil, err
	}
	var leases []*lifecycle.Lease
	release := func() {
		for i := len(leases) - 1; i >= 0; i-- {
			_ = leases[i].Close()
		}
	}
	current := make([]*registry.Tenant, 0, len(tenants))
	for _, tenant := range tenants {
		if tenant == nil {
			continue
		}
		_, lease, tenant, err := p.lockTenant(ctx, tenant.ID)
		if err != nil {
			release()
			return nil, nil, err
		}
		leases = append(leases, lease)
		if tenant.AccountID != accountID {
			release()
			return nil, nil, fmt.Errorf("tenant account changed during lifecycle admission")
		}
		current = append(current, tenant)
	}
	return current, release, nil
}

// ResumeWorkspaceBilling completes an explicit manual resume with the same
// current billing authority as refresh. The account handler holds both leases
// through its field patch and this local file/token reconciliation. The local
// billing policy is the same server-owned configuration passed to the registry,
// never a request field or an inference from missing billing. It performs
// no external call and cannot restore a nonpayable or terminal tenant.
func (p *Provisioner) ResumeWorkspaceBilling(ctx context.Context, tenant *registry.Tenant, localMSPBilling bool) error {
	if p == nil || tenant == nil {
		return fmt.Errorf("workspace billing is unavailable")
	}
	ctx, lease, current, err := p.lockTenant(ctx, tenant.ID)
	if err != nil {
		return err
	}
	defer lease.Close()
	if current.AccountID != tenant.AccountID || current.State != registry.TenantStateActive || current.ManualHold {
		return fmt.Errorf("workspace is not resumable")
	}
	sa, err := p.registry.GetStripeAccount(current.AccountID)
	if err != nil {
		return err
	}
	state := pkglicensing.SubStateActive
	customer, subscription, price := current.StripeCustomerID, current.StripeSubscriptionID, current.StripePriceID
	if sa != nil {
		state = pkglicensing.ParseStoredSubscriptionState(sa.SubscriptionState)
		customer, subscription = sa.StripeCustomerID, sa.StripeSubscriptionID
	}
	if sa == nil {
		if !localMSPBilling {
			return fmt.Errorf("workspace billing authority is unavailable")
		}
		account, err := p.registry.GetAccount(current.AccountID)
		if err != nil {
			return err
		}
		if account == nil || account.Kind != registry.AccountKindMSP || current.StripeCustomerID != "" || current.StripeSubscriptionID != "" || current.StripePriceID != "" {
			return fmt.Errorf("workspace billing authority is unavailable")
		}
	} else if current.StripeCustomerID != "" && current.StripeCustomerID != sa.StripeCustomerID {
		return fmt.Errorf("workspace billing identity changed")
	}

	if !ShouldGrantCapabilities(state) {
		return fmt.Errorf("workspace subscription is inactive")
	}
	return p.writeHostedEntitlementLeaseState(current, state, current.PlanVersion, customer, subscription, price)
}
