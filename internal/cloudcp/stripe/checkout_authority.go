package stripe

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/entitlements"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/registry"
	pkglicensing "github.com/rcourtman/pulse-go-rewrite/pkg/licensing"
)

// withCheckoutAuthority orders issuance/activation with subscription withdrawal,
// never container startup or health. A signed old checkout is not current billing.
func (p *Provisioner) withCheckoutAuthority(ctx context.Context, tenant *registry.Tenant, action func() error) error {
	_, authority, err := p.registry.AcquireBillingAuthority(ctx, tenant.StripeCustomerID)
	if err != nil {
		return err
	}
	defer authority.Close()
	current, err := p.registry.GetStripeAccountByCustomerID(tenant.StripeCustomerID)
	if err != nil {
		return err
	}
	if current == nil || current.AccountID != tenant.AccountID ||
		canonicalizeProvisionedPlanVersion(current.PlanVersion) != tenant.PlanVersion ||
		strings.TrimSpace(current.StripeSubscriptionID) != tenant.StripeSubscriptionID {
		return fmt.Errorf("checkout billing authority changed during provisioning")
	}
	if !ShouldGrantCapabilities(pkglicensing.ParseStoredSubscriptionState(current.SubscriptionState)) {
		return entitlements.ErrHostedEntitlementInactive
	}
	return action()
}

func (p *Provisioner) completeCheckoutProvisioning(ctx context.Context, tenant *registry.Tenant) error {
	return p.withCheckoutAuthority(ctx, tenant, func() error {
		current, err := p.registry.Get(tenant.ID)
		if err != nil {
			return err
		}
		if current == nil || current.AccountID != tenant.AccountID || current.State != registry.TenantStateProvisioning {
			return fmt.Errorf("checkout tenant state changed during provisioning")
		}
		// Only the runtime result belongs to this completion. A current account
		// label, manual hold, billing state or terminal deletion cannot be replaced.
		if err := p.registry.UpdateRuntimeState(tenant); err != nil {
			return err
		}
		if err := p.registry.TransitionTenantState(tenant.ID, registry.TenantStateProvisioning, registry.TenantStateActive); err != nil {
			return err
		}
		tenant.State = registry.TenantStateActive
		return nil
	})
}

// A signed granting event may reconcile existing billing after new provisioning
// rolled back. The caller holds billing authority. Missing rows are never
// recreated, and checkout itself still cannot grant from its stale metadata.
func (p *Provisioner) updateUnprovisionedCheckoutBilling(sub Subscription) error {
	current, err := p.registry.GetStripeAccountByCustomerID(strings.TrimSpace(sub.Customer))
	if err != nil || current == nil {
		return err
	}
	// A missing customer-linked tenant does not imply an empty account:
	// consolidated workspaces keep their owning billing/runtime path.
	tenants, err := p.registry.ListByAccountID(current.AccountID)
	if err != nil {
		return err
	}
	if len(tenants) != 0 {
		return nil
	}
	priceID := sub.FirstPriceID()
	plan := DerivePlanVersion(sub.Metadata, priceID)
	if priceID == "" && (plan == "" || plan == "stripe") {
		plan = current.PlanVersion
	}
	current.StripeSubscriptionID = strings.TrimSpace(sub.ID)
	current.PlanVersion = canonicalizeProvisionedPlanVersion(plan)
	applyStripeAccountGraceWindow(current, MapSubscriptionStatus(sub.Status), time.Now().UTC())
	current.SubscriptionState = normalizeStripeAccountSubscriptionState(sub.Status)
	return p.registry.UpdateStripeAccount(current)
}

// abandonedCheckoutTenant reports whether a checkout stopped before handing the
// customer a workspace. Checkout records the container only on completion, so a
// row with one has been worked on since and its data must be kept, as must one
// an operator is holding.
func abandonedCheckoutTenant(tenant *registry.Tenant) bool {
	if tenant == nil || tenant.ManualHold || strings.TrimSpace(tenant.ContainerID) != "" {
		return false
	}
	return tenant.State == registry.TenantStateProvisioning || tenant.State == registry.TenantStateFailed
}

// discardAbandonedCheckout removes what an interrupted checkout left behind, so
// that Stripe's retry can provision from the start. The checkout holds the
// tenant's lifecycle lease throughout: taking it proves no other checkout is
// still running, and a busy lease is an error that makes Stripe try again.
// finished is true when the tenant turned out to be provisioned after all.
func (p *Provisioner) discardAbandonedCheckout(ctx context.Context, tenantID string) (finished bool, err error) {
	ctx, lease, err := p.registry.AcquireRuntimeLifecycle(ctx, tenantID)
	if err != nil {
		return false, err
	}
	defer lease.Close()
	tenant, err := p.registry.Get(tenantID)
	if err != nil {
		return false, err
	}
	if tenant == nil {
		return false, nil
	}
	if !abandonedCheckoutTenant(tenant) {
		return true, nil
	}
	log.Warn().
		Str("tenant_id", tenant.ID).
		Str("state", string(tenant.State)).
		Msg("Earlier checkout was interrupted; clearing it and provisioning again")
	if p.docker != nil {
		if err := p.docker.RemoveTenantRuntime(ctx, tenant.ID); err != nil {
			return false, err
		}
	}
	// The row goes last, so a failure here is found and retried.
	if err := os.RemoveAll(p.tenantDataDir(tenant.ID)); err != nil {
		return false, fmt.Errorf("remove tenant data: %w", err)
	}
	return false, p.registry.Delete(tenant.ID)
}
