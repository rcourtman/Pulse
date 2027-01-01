package stripe

import (
	"context"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/registry"
	pkglicensing "github.com/rcourtman/pulse-go-rewrite/pkg/licensing"
	"github.com/rs/zerolog/log"
)

const (
	graceCheckInterval = 1 * time.Hour
	maxGraceDays       = 14
)

// GraceEnforcer periodically transitions tenants stuck in SubStateGrace
// for longer than maxGraceDays to canceled.
type GraceEnforcer struct {
	registry    *registry.TenantRegistry
	provisioner *Provisioner
}

// NewGraceEnforcer creates a GraceEnforcer.
func NewGraceEnforcer(reg *registry.TenantRegistry, provisioners ...*Provisioner) *GraceEnforcer {
	var provisioner *Provisioner
	if len(provisioners) > 0 {
		provisioner = provisioners[0]
	}
	return &GraceEnforcer{
		registry:    reg,
		provisioner: provisioner,
	}
}

// storedInGrace reports whether the account is currently recorded as in payment
// grace.
func storedInGrace(sa *registry.StripeAccount) bool {
	return sa != nil && pkglicensing.ParseStoredSubscriptionState(sa.SubscriptionState) == pkglicensing.SubStateGrace
}

// paymentGraceExpired reports whether this subscription has used up its grace
// window. Payment clears the start; enforcement keeps it.
func paymentGraceExpired(sa *registry.StripeAccount, subscriptionID string, now time.Time) bool {
	if sa == nil || sa.GraceStartedAt == nil || *sa.GraceStartedAt <= 0 {
		return false
	}
	trackedID := strings.TrimSpace(sa.StripeSubscriptionID)
	if trackedID != "" && trackedID != strings.TrimSpace(subscriptionID) {
		return false
	}
	cutoff := now.Add(-time.Duration(maxGraceDays) * 24 * time.Hour)
	return !time.Unix(*sa.GraceStartedAt, 0).After(cutoff)
}

// Run starts the enforcement loop. It blocks until ctx is cancelled.
func (g *GraceEnforcer) Run(ctx context.Context) {
	log.Info().Msg("Grace period enforcer started")

	ticker := time.NewTicker(graceCheckInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			log.Info().Msg("Grace period enforcer stopped")
			return
		case <-ticker.C:
			g.enforce(ctx)
		}
	}
}

func (g *GraceEnforcer) enforce(ctx context.Context) {
	tenants, err := g.registry.ListByState(registry.TenantStateSuspended)
	if err != nil {
		log.Error().Err(err).Msg("Grace enforcer: failed to list suspended tenants")
		return
	}

	// Also check active tenants that might have grace subscription state.
	activeTenants, err := g.registry.ListByState(registry.TenantStateActive)
	if err != nil {
		log.Error().Err(err).Msg("Grace enforcer: failed to list active tenants")
		return
	}
	tenants = append(tenants, activeTenants...)

	cutoff := time.Now().UTC().Add(-time.Duration(maxGraceDays) * 24 * time.Hour)
	handledAccounts := make(map[string]struct{})

	// Enforce account-level grace expiry for MSP accounts first. Additional MSP
	// client workspaces created via /portal do not carry tenant.StripeCustomerID,
	// so evaluating MSP accounts via stripe_accounts ensures every client
	// workspace on an expired MSP account is revoked together.
	if g.provisioner != nil {
		stripeAccounts, saListErr := g.registry.ListStripeAccounts()
		if saListErr != nil {
			log.Error().Err(saListErr).Msg("Grace enforcer: failed to list stripe accounts")
		} else {
			for _, sa := range stripeAccounts {
				if ctx.Err() != nil {
					return
				}
				if sa == nil || sa.StripeCustomerID == "" {
					continue
				}
				if sa.SubscriptionState != "past_due" && sa.SubscriptionState != string(pkglicensing.SubStateGrace) {
					continue
				}
				if sa.GraceStartedAt == nil || *sa.GraceStartedAt <= 0 {
					continue
				}
				if time.Unix(*sa.GraceStartedAt, 0).UTC().After(cutoff) {
					continue
				}
				acct, acctErr := g.registry.GetAccount(sa.AccountID)
				if acctErr != nil || acct == nil || acct.Kind != registry.AccountKindMSP {
					continue
				}
				handledAccounts[sa.AccountID] = struct{}{}
				log.Warn().
					Str("account_id", sa.AccountID).
					Str("stripe_customer_id", sa.StripeCustomerID).
					Str("subscription_state", string(pkglicensing.SubStateGrace)).
					Time("grace_started_at", time.Unix(*sa.GraceStartedAt, 0).UTC()).
					Int("grace_days_exceeded", maxGraceDays).
					Msg("Grace period expired for MSP account, revoking all client workspaces")
				if err := g.provisioner.HandleMSPPaymentGraceExpired(ctx, Subscription{
					ID:       sa.StripeSubscriptionID,
					Customer: sa.StripeCustomerID,
				}); err != nil {
					log.Error().
						Err(err).
						Str("account_id", sa.AccountID).
						Str("stripe_customer_id", sa.StripeCustomerID).
						Msg("Grace enforcer: failed to revoke MSP subscription entitlements")
				}
			}
		}
	}

	for _, tenant := range tenants {
		if ctx.Err() != nil {
			return
		}
		if tenant == nil {
			continue
		}
		if _, handled := handledAccounts[tenant.AccountID]; handled {
			continue
		}

		// Check if the tenant's billing state indicates grace period.
		// We use the StripeAccount's subscription_state field to determine this.
		if tenant.StripeCustomerID == "" {
			continue
		}

		sa, err := g.registry.GetStripeAccountByCustomerID(tenant.StripeCustomerID)
		if err != nil || sa == nil {
			continue
		}

		// Only enforce on tenants in past_due/grace state.
		if sa.SubscriptionState != "past_due" && sa.SubscriptionState != string(pkglicensing.SubStateGrace) {
			continue
		}

		// Enforce grace expiry based on immutable grace start time.
		if sa.GraceStartedAt == nil || *sa.GraceStartedAt <= 0 {
			continue
		}
		if time.Unix(*sa.GraceStartedAt, 0).UTC().After(cutoff) {
			continue
		}

		log.Warn().
			Str("tenant_id", tenant.ID).
			Str("account_id", tenant.AccountID).
			Str("stripe_customer_id", tenant.StripeCustomerID).
			Str("subscription_state", string(pkglicensing.SubStateGrace)).
			Time("grace_started_at", time.Unix(*sa.GraceStartedAt, 0).UTC()).
			Int("grace_days_exceeded", maxGraceDays).
			Msg("Grace period expired, transitioning tenant to canceled")

		// Primary path: share the subscription-delete lifecycle so billing state
		// and capabilities are revoked alongside tenant state.
		if g.provisioner != nil {
			subID := sa.StripeSubscriptionID
			if subID == "" {
				subID = tenant.StripeSubscriptionID
			}
			if err := g.provisioner.HandlePaymentGraceExpired(ctx, Subscription{
				ID:       subID,
				Customer: tenant.StripeCustomerID,
			}); err != nil {
				log.Error().
					Err(err).
					Str("tenant_id", tenant.ID).
					Str("stripe_customer_id", tenant.StripeCustomerID).
					Msg("Grace enforcer: failed to revoke subscription entitlements")
			}
			continue
		}

		// Fallback for legacy callers without a provisioner dependency.
		g.cancelLegacyTenant(ctx, tenant.ID, cutoff)
	}
}

func (g *GraceEnforcer) cancelLegacyTenant(ctx context.Context, id string, cutoff time.Time) {
	_, lease, err := g.registry.AcquireRuntimeLifecycle(ctx, id)
	if err != nil {
		return
	}
	defer lease.Close()
	tenant, err := g.registry.Get(id)
	if err != nil || tenant == nil {
		return
	}
	sa, err := g.registry.GetStripeAccountByCustomerID(tenant.StripeCustomerID)
	if err != nil || sa == nil || (sa.SubscriptionState != "past_due" && sa.SubscriptionState != string(pkglicensing.SubStateGrace)) || sa.GraceStartedAt == nil || *sa.GraceStartedAt <= 0 || time.Unix(*sa.GraceStartedAt, 0).UTC().After(cutoff) {
		return
	}
	tenant.State = registry.TenantStateCanceled
	if err := g.registry.Update(tenant); err != nil {
		log.Error().Err(err).Str("tenant_id", id).Msg("Grace enforcer: failed to cancel tenant")
	}
}
