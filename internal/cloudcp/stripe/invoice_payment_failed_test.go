package stripe

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/registry"
)

// failedInvoice builds the signed invoice.payment_failed object. Newer Stripe
// API versions report the subscription under parent instead of at the top level.
func failedInvoice(customer, topLevelSub, parentSub string) map[string]any {
	invoice := map[string]any{"id": "in_failed", "object": "invoice", "customer": customer}
	if topLevelSub != "" {
		invoice["subscription"] = topLevelSub
	}
	if parentSub != "" {
		invoice["parent"] = map[string]any{
			"type":                 "subscription_details",
			"subscription_details": map[string]any{"subscription": parentSub},
		}
	}
	return invoice
}

func TestFailedInvoiceKeepsTrackedSubscription(t *testing.T) {
	const price = "price_custom_deal"
	for _, tc := range []struct {
		name                   string
		topLevelSub, parentSub string
		wantState              string
	}{
		{"top level subscription", "sub_checkout", "", "past_due"},
		{"subscription under parent", "", "sub_checkout", "past_due"},
		{"one-off invoice", "", "", "active"},
		{"another subscription", "sub_other", "", "active"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCheckoutRaceFixture(t, false)
			if code := f.event(t, "evt_checkout", "checkout.session.completed", f.session); code != 200 {
				t.Fatalf("checkout status %d", code)
			}
			active := Subscription{ID: f.session.Subscription, Customer: f.session.Customer, Status: "active", Metadata: f.session.Metadata}
			active.Items.Data = []SubscriptionItem{{Price: SubscriptionPrice{ID: price}}}
			if code := f.event(t, "evt_active", "customer.subscription.updated", active); code != 200 {
				t.Fatalf("active status %d", code)
			}

			if code := f.event(t, "evt_failed", "invoice.payment_failed", failedInvoice(f.session.Customer, tc.topLevelSub, tc.parentSub)); code != 200 {
				t.Fatalf("payment failure status %d", code)
			}

			sa, err := f.reg.GetStripeAccountByCustomerID(f.session.Customer)
			if err != nil || sa == nil {
				t.Fatalf("stripe account: %+v, %v", sa, err)
			}
			if sa.StripeSubscriptionID != f.session.Subscription {
				t.Errorf("account subscription = %q, want %q", sa.StripeSubscriptionID, f.session.Subscription)
			}
			if sa.SubscriptionState != tc.wantState {
				t.Errorf("account state = %q, want %q", sa.SubscriptionState, tc.wantState)
			}
			if inGrace := sa.GraceStartedAt != nil; inGrace != (tc.wantState == "past_due") {
				t.Errorf("grace started = %v with state %q", inGrace, tc.wantState)
			}
			tenant, err := f.reg.GetByStripeCustomerID(f.session.Customer)
			if err != nil || tenant == nil {
				t.Fatalf("tenant: %+v, %v", tenant, err)
			}
			if tenant.StripeSubscriptionID != f.session.Subscription || tenant.StripePriceID != price {
				t.Errorf("tenant subscription/price = %q/%q, want %q/%q", tenant.StripeSubscriptionID, tenant.StripePriceID, f.session.Subscription, price)
			}
			if tenant.State != registry.TenantStateActive {
				t.Errorf("tenant state = %q, want active", tenant.State)
			}
		})
	}
}

func TestOneOffFailedInvoiceDoesNotStartMSPGrace(t *testing.T) {
	f := newCheckoutRaceFixture(t, false)
	account, err := f.reg.GetAccount("a-checkout")
	if err != nil {
		t.Fatal(err)
	}
	account.Kind = registry.AccountKindMSP
	if err := f.reg.UpdateAccount(account); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ id, parentSub, wantState string }{
		{"evt_one_off", "", "trial"},
		{"evt_renewal", "sub_checkout", "past_due"},
	} {
		if code := f.event(t, tc.id, "invoice.payment_failed", failedInvoice(f.session.Customer, "", tc.parentSub)); code != 200 {
			t.Fatalf("%s status %d", tc.id, code)
		}
		sa, err := f.reg.GetStripeAccount("a-checkout")
		if err != nil || sa == nil || sa.StripeSubscriptionID != "sub_checkout" || sa.SubscriptionState != tc.wantState {
			t.Fatalf("%s: account = %+v, %v; want state %q", tc.id, sa, err, tc.wantState)
		}
	}
}
