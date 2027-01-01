package stripe

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/cpmetrics"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/registry"
	pkglicensing "github.com/rcourtman/pulse-go-rewrite/pkg/licensing"
	"github.com/rs/zerolog/log"
	stripelib "github.com/stripe/stripe-go/v82"
	"github.com/stripe/stripe-go/v82/webhook"
)

const webhookBodyLimit = 1024 * 1024 // 1 MiB
const checkoutProvisioningTimeout = 2 * time.Minute
const selfHostedProTrialSignupSource = "pulse_pro_trial"
const publicCloudSignupSource = "public_cloud_signup"

// WebhookHandler handles incoming Stripe webhook events.
type WebhookHandler struct {
	secret      string
	provisioner *Provisioner
}

type webhookErrorResponse struct {
	Error string `json:"error"`
}

type webhookReceivedResponse struct {
	Received bool `json:"received"`
}

// NewWebhookHandler creates a Stripe webhook HTTP handler.
func NewWebhookHandler(secret string, provisioner *Provisioner) *WebhookHandler {
	return &WebhookHandler{
		secret:      secret,
		provisioner: provisioner,
	}
}

// ServeHTTP verifies the Stripe signature and dispatches the event.
func (h *WebhookHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	eventType := "unknown"
	status := http.StatusOK
	defer func() {
		cpmetrics.WebhookRequestsTotal.WithLabelValues(eventType, strconv.Itoa(status)).Inc()
		cpmetrics.WebhookDuration.WithLabelValues(eventType).Observe(time.Since(start).Seconds())
	}()

	if r.Method != http.MethodPost {
		status = http.StatusMethodNotAllowed
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{
			"error": "method not allowed",
		})
		return
	}
	if strings.TrimSpace(h.secret) == "" {
		status = http.StatusServiceUnavailable
		writeJSON(w, http.StatusServiceUnavailable, webhookErrorResponse{Error: "webhook secret not configured"})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, webhookBodyLimit)
	payload, err := io.ReadAll(r.Body)
	if err != nil {
		status = http.StatusBadRequest
		writeJSON(w, http.StatusBadRequest, webhookErrorResponse{Error: "failed to read request body"})
		return
	}

	sigHeader := r.Header.Get("Stripe-Signature")
	if strings.TrimSpace(sigHeader) == "" {
		status = http.StatusBadRequest
		writeJSON(w, http.StatusBadRequest, webhookErrorResponse{Error: "missing Stripe signature"})
		return
	}

	event, err := webhook.ConstructEventWithOptions(payload, sigHeader, h.secret, webhook.ConstructEventOptions{
		IgnoreAPIVersionMismatch: true,
	})
	if err != nil {
		status = http.StatusBadRequest
		writeJSON(w, http.StatusBadRequest, webhookErrorResponse{Error: "invalid Stripe signature"})
		return
	}
	eventType = string(event.Type)

	alreadyProcessed, err := h.provisioner.registry.RecordStripeEvent(event.ID, eventType)
	if err != nil {
		log.Error().Err(err).
			Str("event_id", event.ID).
			Str("type", eventType).
			Msg("Stripe webhook: failed to record event idempotency marker")
		status = http.StatusInternalServerError
		writeJSON(w, http.StatusInternalServerError, webhookErrorResponse{Error: "processing failed"})
		return
	}
	if alreadyProcessed {
		status = http.StatusOK
		writeJSON(w, http.StatusOK, webhookReceivedResponse{Received: true})
		return
	}

	if err := h.handleEvent(r, &event); err != nil {
		_ = h.provisioner.registry.MarkStripeEventProcessed(event.ID, err.Error())
		log.Error().Err(err).
			Str("event_id", event.ID).
			Str("type", string(event.Type)).
			Msg("Stripe webhook processing failed")
		status = http.StatusInternalServerError
		writeJSON(w, http.StatusInternalServerError, webhookErrorResponse{Error: "processing failed"})
		return
	}
	if err := h.provisioner.registry.MarkStripeEventProcessed(event.ID, ""); err != nil {
		log.Warn().Err(err).
			Str("event_id", event.ID).
			Str("type", eventType).
			Msg("Stripe webhook: failed to mark event as processed")
	}

	status = http.StatusOK
	writeJSON(w, http.StatusOK, webhookReceivedResponse{Received: true})
}

func (h *WebhookHandler) handleEvent(r *http.Request, event *stripelib.Event) error {
	ctx, cancel := webhookEventContext(r, event.Type)
	defer cancel()

	switch event.Type {
	case "checkout.session.completed":
		var session CheckoutSession
		if err := json.Unmarshal(event.Data.Raw, &session); err != nil {
			return fmt.Errorf("decode checkout.session: %w", err)
		}
		if isSelfHostedProTrialCheckout(session) {
			log.Info().
				Str("session_id", strings.TrimSpace(session.ID)).
				Msg("Stripe webhook ignored retired self-hosted Pro trial checkout")
			return nil
		}
		if !isHostedProvisioningCheckout(session) {
			log.Info().
				Str("session_id", strings.TrimSpace(session.ID)).
				Str("plan_version", DerivePlanVersion(session.Metadata, "")).
				Msg("Stripe webhook ignored non-hosted checkout")
			return nil
		}
		return h.provisioner.HandleCheckout(ctx, session)

	case "customer.subscription.updated":
		var sub Subscription
		if err := json.Unmarshal(event.Data.Raw, &sub); err != nil {
			return fmt.Errorf("decode subscription: %w", err)
		}
		return h.routeSubscriptionUpdated(ctx, sub)

	case "customer.subscription.deleted":
		var sub Subscription
		if err := json.Unmarshal(event.Data.Raw, &sub); err != nil {
			return fmt.Errorf("decode subscription: %w", err)
		}
		return h.routeSubscriptionDeleted(ctx, sub)

	case "invoice.payment_failed":
		var inv Invoice
		if err := json.Unmarshal(event.Data.Raw, &inv); err != nil {
			return fmt.Errorf("decode invoice.payment_failed: %w", err)
		}
		return h.provisioner.HandleInvoicePaymentFailed(ctx, inv)

	default:
		log.Info().
			Str("type", string(event.Type)).
			Str("event_id", event.ID).
			Msg("Stripe webhook ignored (unhandled type)")
		return nil
	}
}

func isSelfHostedProTrialCheckout(session CheckoutSession) bool {
	if session.Metadata == nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(session.Metadata["signup_source"]), selfHostedProTrialSignupSource)
}

func isHostedProvisioningCheckout(session CheckoutSession) bool {
	metadata := session.Metadata
	if metadata == nil {
		return false
	}
	signupSource := strings.ToLower(strings.TrimSpace(metadata["signup_source"]))
	planVersion := pkglicensing.CanonicalizePlanVersion(DerivePlanVersion(metadata, ""))
	if isHostedPlanVersion(planVersion) {
		return true
	}
	return signupSource == publicCloudSignupSource && isUnresolvedPlanVersion(planVersion)
}

func isHostedPlanVersion(planVersion string) bool {
	normalized := strings.ToLower(pkglicensing.CanonicalizePlanVersion(planVersion))
	return strings.HasPrefix(normalized, "cloud_") || strings.HasPrefix(normalized, "msp_")
}

func isUnresolvedPlanVersion(planVersion string) bool {
	normalized := strings.ToLower(pkglicensing.CanonicalizePlanVersion(planVersion))
	return normalized == "" || normalized == "stripe" || strings.HasPrefix(normalized, "stripe_price:")
}

func webhookEventContext(r *http.Request, eventType stripelib.EventType) (context.Context, context.CancelFunc) {
	if eventType == stripelib.EventType("checkout.session.completed") {
		return context.WithTimeout(context.Background(), checkoutProvisioningTimeout)
	}
	if r == nil {
		return context.WithCancel(context.Background())
	}
	return context.WithCancel(r.Context())
}

func (h *WebhookHandler) routeSubscriptionUpdated(ctx context.Context, sub Subscription) error {
	customerID := strings.TrimSpace(sub.Customer)
	if customerID != "" {
		sa, err := h.provisioner.registry.GetStripeAccountByCustomerID(customerID)
		if err != nil {
			return fmt.Errorf("lookup stripe account by customer: %w", err)
		}
		if sa != nil {
			acct, err := h.provisioner.registry.GetAccount(sa.AccountID)
			if err != nil {
				return fmt.Errorf("lookup account: %w", err)
			}
			if acct != nil && acct.Kind == registry.AccountKindMSP {
				return h.provisioner.HandleMSPSubscriptionUpdated(ctx, sub)
			}
		}
	}
	return h.provisioner.HandleSubscriptionUpdated(ctx, sub)
}

func (h *WebhookHandler) routeSubscriptionDeleted(ctx context.Context, sub Subscription) error {
	customerID := strings.TrimSpace(sub.Customer)
	if customerID != "" {
		sa, err := h.provisioner.registry.GetStripeAccountByCustomerID(customerID)
		if err != nil {
			return fmt.Errorf("lookup stripe account by customer: %w", err)
		}
		if sa != nil {
			acct, err := h.provisioner.registry.GetAccount(sa.AccountID)
			if err != nil {
				return fmt.Errorf("lookup account: %w", err)
			}
			if acct != nil && acct.Kind == registry.AccountKindMSP {
				return h.provisioner.HandleMSPSubscriptionDeleted(ctx, sub)
			}
		}
	}
	return h.provisioner.HandleSubscriptionDeleted(ctx, sub)
}

// CheckoutSession is a minimal representation of a Stripe checkout.session event.
type CheckoutSession struct {
	ID              string `json:"id"`
	Mode            string `json:"mode"`
	Customer        string `json:"customer"`
	Subscription    string `json:"subscription"`
	CustomerEmail   string `json:"customer_email"`
	CustomerDetails struct {
		Email string `json:"email"`
	} `json:"customer_details"`
	Metadata map[string]string `json:"metadata"`
}

// SubscriptionPrice is a minimal representation of a Stripe subscription item's price.
type SubscriptionPrice struct {
	ID       string            `json:"id"`
	Metadata map[string]string `json:"metadata"`
}

// SubscriptionItem is a minimal representation of a Stripe subscription item.
type SubscriptionItem struct {
	CurrentPeriodEnd int64             `json:"current_period_end,omitempty"`
	Price            SubscriptionPrice `json:"price"`
}

// Subscription is a minimal representation of a Stripe subscription event.
type Subscription struct {
	ID                string `json:"id"`
	Customer          string `json:"customer"`
	Status            string `json:"status"`
	CancelAtPeriodEnd bool   `json:"cancel_at_period_end"`
	TrialEnd          int64  `json:"trial_end,omitempty"`
	CurrentPeriodEnd  int64  `json:"current_period_end,omitempty"`
	Items             struct {
		Data []SubscriptionItem `json:"data"`
	} `json:"items"`
	Metadata map[string]string `json:"metadata"`
}

// EffectiveCurrentPeriodEnd returns the subscription's current period end Unix
// timestamp, preferring the top-level field and falling back to the first
// subscription item (Stripe API 2025-03-31.basil+).
func (s *Subscription) EffectiveCurrentPeriodEnd() int64 {
	if s == nil {
		return 0
	}
	if s.CurrentPeriodEnd > 0 {
		return s.CurrentPeriodEnd
	}
	for _, item := range s.Items.Data {
		if item.CurrentPeriodEnd > 0 {
			return item.CurrentPeriodEnd
		}
	}
	return 0
}

// Invoice is a minimal representation of an invoice.payment_failed event.
type Invoice struct {
	ID           string `json:"id"`
	Customer     string `json:"customer"`
	Subscription string `json:"subscription"`
	Parent       struct {
		SubscriptionDetails struct {
			Subscription string `json:"subscription"`
		} `json:"subscription_details"`
	} `json:"parent"`
}

// SubscriptionID returns the subscription that generated the invoice, or "" for
// a one-off invoice. Stripe API 2025-03-31.basil+ reports it under parent.
func (i *Invoice) SubscriptionID() string {
	if i == nil {
		return ""
	}
	if id := strings.TrimSpace(i.Subscription); id != "" {
		return id
	}
	return strings.TrimSpace(i.Parent.SubscriptionDetails.Subscription)
}

// FirstPriceID returns the price ID from the first subscription item.
func (s *Subscription) FirstPriceID() string {
	for _, item := range s.Items.Data {
		if priceID := strings.TrimSpace(item.Price.ID); priceID != "" {
			return priceID
		}
	}
	return ""
}

func writeJSON[T any](w http.ResponseWriter, status int, v T) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Error().Err(err).Int("status", status).Msg("cloudcp.stripe: encode webhook response")
	}
}
