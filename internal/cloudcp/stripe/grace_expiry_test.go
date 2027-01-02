package stripe

import (
	"context"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/registry"
)

// The reconciler feeds Stripe's current subscription through the same update
// handlers as the signed webhook used here.
func TestExpiredPaymentGraceStaysExpiredUntilPaid(t *testing.T) {
	for _, kind := range []registry.AccountKind{registry.AccountKindIndividual, registry.AccountKindMSP} {
		t.Run(string(kind), func(t *testing.T) {
			f := newCheckoutRaceFixture(t, false)
			account, err := f.reg.GetAccount("a-checkout")
			if err != nil {
				t.Fatal(err)
			}
			account.Kind = kind
			if err := f.reg.UpdateAccount(account); err != nil {
				t.Fatal(err)
			}
			if code := f.event(t, "evt_checkout", "checkout.session.completed", f.session); code != 200 {
				t.Fatalf("checkout status %d", code)
			}
			update := func(event, subID, status string) {
				t.Helper()
				sub := Subscription{ID: subID, Customer: f.session.Customer, Status: status, Metadata: f.session.Metadata}
				if code := f.event(t, event, "customer.subscription.updated", sub); code != 200 {
					t.Fatalf("%s status %d", event, code)
				}
			}
			expect := func(step string, tenantState registry.TenantState, accountState string) *registry.StripeAccount {
				t.Helper()
				tenant, err := f.reg.GetByStripeCustomerID(f.session.Customer)
				if err != nil || tenant == nil {
					t.Fatalf("%s: tenant %+v, %v", step, tenant, err)
				}
				sa, err := f.reg.GetStripeAccount("a-checkout")
				if err != nil || sa == nil {
					t.Fatalf("%s: account %+v, %v", step, sa, err)
				}
				if tenant.State != tenantState || sa.SubscriptionState != accountState {
					t.Fatalf("%s: tenant/account = %s/%s, want %s/%s", step, tenant.State, sa.SubscriptionState, tenantState, accountState)
				}
				return sa
			}
			startExpiredGrace := func(event string) {
				t.Helper()
				update(event, "sub_checkout", "past_due")
				sa := expect(event, registry.TenantStateActive, "past_due")
				sa.GraceStartedAt = ptrInt64(time.Now().Add(-15 * 24 * time.Hour).Unix())
				if err := f.reg.UpdateStripeAccount(sa); err != nil {
					t.Fatal(err)
				}
			}
			enforcer := NewGraceEnforcer(f.reg, f.p)

			startExpiredGrace("evt_past_due")
			enforcer.enforce(context.Background())
			expect("enforced", registry.TenantStateCanceled, "canceled")

			for _, status := range []string{"past_due", "unpaid", "past_due"} {
				update("evt_still_"+status, "sub_checkout", status)
				expect("still "+status, registry.TenantStateCanceled, "canceled")
				enforcer.enforce(context.Background())
			}

			update("evt_paid", "sub_checkout", "active")
			if sa := expect("paid", registry.TenantStateActive, "active"); sa.GraceStartedAt != nil {
				t.Fatal("payment did not clear the grace start")
			}

			// A later missed payment gets a full new window.
			update("evt_later", "sub_checkout", "past_due")
			enforcer.enforce(context.Background())
			expect("later missed payment", registry.TenantStateActive, "past_due")
			update("evt_repaid", "sub_checkout", "active")

			// So does a replacement subscription after an expired one.
			startExpiredGrace("evt_past_due_again")
			enforcer.enforce(context.Background())
			expect("enforced again", registry.TenantStateCanceled, "canceled")
			update("evt_replacement", "sub_replacement", "past_due")
			enforcer.enforce(context.Background())
			expect("replacement subscription", registry.TenantStateActive, "past_due")
		})
	}
}
