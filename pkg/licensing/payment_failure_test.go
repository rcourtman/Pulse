package licensing

import (
	"testing"
	"time"
)

// A grant in grace is the licence server saying a subscription payment has
// not recovered. Status must say so, with the time paid features stop, so the
// UI can tell the customer before they find Pro switched off.
func TestStatusReportsPaymentFailureForServerDeclaredGrace(t *testing.T) {
	graceUntil := time.Now().Add(5 * 24 * time.Hour).Unix()
	for _, state := range []string{"grace", "past_due"} {
		t.Run(state, func(t *testing.T) {
			svc := NewService()
			svc.license = grantClaimsToLicenseWithContinuity(&GrantClaims{
				LicenseID:  "lic_payment_failed",
				State:      state,
				Tier:       "pro",
				IssuedAt:   time.Now().Unix(),
				ExpiresAt:  time.Now().Add(72 * time.Hour).Unix(),
				GraceUntil: graceUntil,
			}, "grace.jwt.token", ActivationContinuity{})

			status := svc.Status()
			if !status.Valid || !status.InGracePeriod {
				t.Fatalf("expected a valid licence in grace, got valid=%t grace=%t", status.Valid, status.InGracePeriod)
			}
			if !status.PaymentFailed {
				t.Fatal("expected PaymentFailed for a grace state declared by the licence server")
			}

			posture := CommercialPosturePayloadFromEntitlementPayload(
				BuildEntitlementPayloadWithUsage(status, "", EntitlementUsageSnapshot{}, nil),
			)
			if !posture.PaymentFailed {
				t.Fatal("expected commercial posture to carry the payment failure")
			}
			if posture.PaymentGraceEnd == nil {
				t.Fatal("expected commercial posture to carry the grace end")
			}
			end, err := time.Parse(time.RFC3339, *posture.PaymentGraceEnd)
			if err != nil || end.Unix() != graceUntil {
				t.Fatalf("payment grace end = %q (err %v), want unix %d", *posture.PaymentGraceEnd, err, graceUntil)
			}
		})
	}
}

// An expired key or grant also runs on a grace period, but nothing is wrong
// with the customer's card. It must not be reported as a failed payment.
func TestStatusDoesNotReportPaymentFailureForExpiryGrace(t *testing.T) {
	svc := NewService()
	svc.license = grantClaimsToLicenseWithContinuity(&GrantClaims{
		LicenseID: "lic_expired_grant",
		State:     "active",
		Tier:      "pro",
		IssuedAt:  time.Now().Add(-96 * time.Hour).Unix(),
		ExpiresAt: time.Now().Add(-24 * time.Hour).Unix(),
	}, "expired.jwt.token", ActivationContinuity{})

	status := svc.Status()
	if !status.InGracePeriod {
		t.Fatalf("expected the expired grant to be in its local grace period, got %+v", status)
	}
	if status.PaymentFailed {
		t.Fatal("an expired grant must not be reported as a failed payment")
	}
	posture := CommercialPosturePayloadFromEntitlementPayload(
		BuildEntitlementPayloadWithUsage(status, "", EntitlementUsageSnapshot{}, nil),
	)
	if posture.PaymentFailed || posture.PaymentGraceEnd != nil {
		t.Fatalf("expected no payment failure in posture, got failed=%t end=%v", posture.PaymentFailed, posture.PaymentGraceEnd)
	}
}

func TestStatusDoesNotReportPaymentFailureForActiveLicence(t *testing.T) {
	svc := NewService()
	svc.license = grantClaimsToLicenseWithContinuity(&GrantClaims{
		LicenseID: "lic_active",
		State:     "active",
		Tier:      "pro",
		IssuedAt:  time.Now().Unix(),
		ExpiresAt: time.Now().Add(72 * time.Hour).Unix(),
	}, "active.jwt.token", ActivationContinuity{})

	if status := svc.Status(); status.PaymentFailed || status.InGracePeriod {
		t.Fatalf("expected an active licence with no grace, got %+v", status)
	}
}
