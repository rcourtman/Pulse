package audit

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestWebhookDeliveryLogsMaskURLCredentials(t *testing.T) {
	origResolver, origBackoff, origLogger, origLevel := resolveWebhookIPs, webhookBackoff, log.Logger, zerolog.GlobalLevel()
	t.Cleanup(func() {
		resolveWebhookIPs, webhookBackoff, log.Logger = origResolver, origBackoff, origLogger
		zerolog.SetGlobalLevel(origLevel)
	})
	resolveWebhookIPs = func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("8.8.8.8")}}, nil
	}
	webhookBackoff = []time.Duration{0}
	var logs bytes.Buffer
	log.Logger = zerolog.New(&logs)
	zerolog.SetGlobalLevel(zerolog.DebugLevel)

	for _, rawURL := range []string{
		"https://collector.example.com/audit?token=audit-canary",
		"https://hooks.slack.com/services/T0/B0/audit-canary",
	} {
		logs.Reset()
		delivery := NewWebhookDelivery([]string{rawURL})
		calls, recover := 0, false
		delivery.client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			calls++
			if recover && calls > 1 {
				return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
			}
			return nil, errors.New("connection refused")
		})}
		delivery.deliverTo(context.Background(), rawURL, Event{ID: "evt", EventType: "login"})
		calls, recover = 0, true
		delivery.deliverTo(context.Background(), rawURL, Event{ID: "evt", EventType: "login"})

		got := logs.String()
		if strings.Contains(got, "audit-canary") {
			t.Fatalf("logs carry the URL credential: %s", got)
		}
		for _, want := range []string{"after retries", "after retry", "attempt failed", "REDACTED", "connection refused"} {
			if !strings.Contains(got, want) {
				t.Fatalf("logs lost %q: %s", want, got)
			}
		}
	}
}

func TestWebhookDeliveryLogsMaskUnparseableURLs(t *testing.T) {
	origBackoff, origLogger, origLevel := webhookBackoff, log.Logger, zerolog.GlobalLevel()
	t.Cleanup(func() {
		webhookBackoff, log.Logger = origBackoff, origLogger
		zerolog.SetGlobalLevel(origLevel)
	})
	webhookBackoff = []time.Duration{30 * time.Second}
	var logs bytes.Buffer
	log.Logger = zerolog.New(&logs)
	zerolog.SetGlobalLevel(zerolog.DebugLevel)

	for _, rawURL := range []string{
		"https://collector.example.com/audit-canary/95% used",
		"https://collector.example.com:audit-canary/",
	} {
		logs.Reset()
		delivery := NewWebhookDelivery([]string{rawURL})
		start := time.Now()
		err := delivery.deliverWithRetry(context.Background(), rawURL, Event{ID: "evt", EventType: "login"})
		if err == nil || !strings.Contains(err.Error(), "webhook URL blocked") {
			t.Fatalf("deliverWithRetry(%q) error = %v, want blocked error", rawURL, err)
		}
		if strings.Contains(err.Error(), "audit-canary") {
			t.Fatalf("error carries raw unparseable URL: %v", err)
		}
		if time.Since(start) > time.Second {
			t.Fatalf("unparseable URL waited for retry backoff (%v)", time.Since(start))
		}
		delivery.deliverTo(context.Background(), rawURL, Event{ID: "evt", EventType: "login"})
		if got := logs.String(); strings.Contains(got, "audit-canary") {
			t.Fatalf("logs carry raw unparseable URL: %s", got)
		}
	}
}
