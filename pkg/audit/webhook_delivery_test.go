package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestWebhookDeliveryDeliverWithRetry(t *testing.T) {
	origResolver := resolveWebhookIPs
	origBackoff := webhookBackoff
	resolveWebhookIPs = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("8.8.8.8")}}, nil
	}
	webhookBackoff = []time.Duration{0, 0, 0}
	t.Cleanup(func() {
		resolveWebhookIPs = origResolver
		webhookBackoff = origBackoff
	})

	var attempts int
	event := Event{
		ID:        "evt-1",
		EventType: "login",
		Timestamp: time.Unix(123, 0),
		User:      "user",
		IP:        "10.0.0.1",
		Path:      "/api/login",
		Success:   true,
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if r.Method != http.MethodPost {
			t.Fatalf("expected POST, got %s", r.Method)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Fatalf("expected application/json content-type, got %s", ct)
		}
		if ua := r.Header.Get("User-Agent"); ua != "Pulse-Audit-Webhook/1.0" {
			t.Fatalf("unexpected user-agent %q", ua)
		}
		if r.Header.Get("X-Pulse-Event") != event.EventType {
			t.Fatalf("expected event header %q, got %q", event.EventType, r.Header.Get("X-Pulse-Event"))
		}
		if r.Header.Get("X-Pulse-Event-ID") != event.ID {
			t.Fatalf("expected event id header %q, got %q", event.ID, r.Header.Get("X-Pulse-Event-ID"))
		}

		var payload WebhookPayload
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatalf("failed decoding payload: %v", err)
		}
		if payload.Event != "audit."+event.EventType {
			t.Fatalf("expected payload event %q, got %q", "audit."+event.EventType, payload.Event)
		}
		if payload.Data.ID != event.ID {
			t.Fatalf("expected payload event id %q, got %q", event.ID, payload.Data.ID)
		}

		if attempts < 3 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	serverURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("failed parsing server URL: %v", err)
	}
	targetHost := "example.com"

	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if strings.HasPrefix(addr, targetHost) {
				return (&net.Dialer{}).DialContext(ctx, network, serverURL.Host)
			}
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
	}

	delivery := NewWebhookDelivery([]string{"http://" + targetHost + "/audit"})
	delivery.client = &http.Client{Transport: transport}

	if err := delivery.deliverWithRetry(context.Background(), "http://"+targetHost+"/audit", event); err != nil {
		t.Fatalf("expected delivery to succeed, got %v", err)
	}
	if attempts != 3 {
		t.Fatalf("expected 3 attempts, got %d", attempts)
	}
}

func TestWebhookDeliveryDeliverWithRetryFails(t *testing.T) {
	origResolver := resolveWebhookIPs
	origBackoff := webhookBackoff
	resolveWebhookIPs = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("8.8.8.8")}}, nil
	}
	webhookBackoff = []time.Duration{0, 0, 0}
	t.Cleanup(func() {
		resolveWebhookIPs = origResolver
		webhookBackoff = origBackoff
	})

	var attempts int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	serverURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("failed parsing server URL: %v", err)
	}
	targetHost := "example.com"

	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if strings.HasPrefix(addr, targetHost) {
				return (&net.Dialer{}).DialContext(ctx, network, serverURL.Host)
			}
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
	}

	delivery := NewWebhookDelivery([]string{"http://" + targetHost + "/audit"})
	delivery.client = &http.Client{Transport: transport}

	err = delivery.deliverWithRetry(context.Background(), "http://"+targetHost+"/audit", Event{
		ID:        "evt-2",
		EventType: "logout",
		Timestamp: time.Now(),
		IP:        "10.0.0.2",
		Success:   true,
	})
	if err == nil || !strings.Contains(err.Error(), "status 500") {
		t.Fatalf("expected status error, got %v", err)
	}
	if attempts != webhookMaxRetries+1 {
		t.Fatalf("expected %d attempts, got %d", webhookMaxRetries+1, attempts)
	}
}

func TestWebhookDeliveryDeliverInvalidURL(t *testing.T) {
	t.Parallel()
	delivery := NewWebhookDelivery([]string{})

	err := delivery.deliver(context.Background(), "://bad-url", Event{ID: "evt-3", EventType: "login", Timestamp: time.Now()})
	if err == nil || !strings.Contains(err.Error(), "webhook URL blocked") {
		t.Fatalf("expected URL blocked error, got %v", err)
	}
}

func TestWebhookDeliveryStopBoundsInFlightRequestAndBackoff(t *testing.T) {
	origResolver := resolveWebhookIPs
	origBackoff := webhookBackoff
	origDrainTimeout := webhookShutdownDrainTimeout
	resolveWebhookIPs = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("8.8.8.8")}}, nil
	}
	webhookBackoff = []time.Duration{30 * time.Second, 30 * time.Second, 30 * time.Second}
	webhookShutdownDrainTimeout = 80 * time.Millisecond
	t.Cleanup(func() {
		resolveWebhookIPs = origResolver
		webhookBackoff = origBackoff
		webhookShutdownDrainTimeout = origDrainTimeout
	})

	reqStarted := make(chan struct{}, 4)
	reqCanceled := make(chan struct{}, 4)
	delivery := NewWebhookDelivery([]string{"https://example.com/audit"})
	delivery.client = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		select {
		case reqStarted <- struct{}{}:
		default:
		}
		<-req.Context().Done()
		select {
		case reqCanceled <- struct{}{}:
		default:
		}
		return nil, req.Context().Err()
	})}
	delivery.Start()
	delivery.Enqueue(Event{ID: "evt-hang", EventType: "login", Timestamp: time.Now()})
	delivery.Enqueue(Event{ID: "evt-queued", EventType: "login", Timestamp: time.Now()})

	select {
	case <-reqStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for in-flight audit webhook request to start")
	}

	start := time.Now()
	delivery.Stop()
	elapsed := time.Since(start)
	if elapsed > time.Second {
		t.Fatalf("Stop() took %v, expected bounded shutdown near %v", elapsed, webhookShutdownDrainTimeout)
	}
	select {
	case <-reqCanceled:
	case <-time.After(time.Second):
		t.Fatal("expected in-flight audit webhook request context to be canceled by Stop()")
	}
}

func TestWebhookDeliveryDoesNotRetryPolicyBlockedURL(t *testing.T) {
	origResolver := resolveWebhookIPs
	origBackoff := webhookBackoff
	var lookups int
	resolveWebhookIPs = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		lookups++
		return []net.IPAddr{{IP: net.ParseIP("10.0.0.1")}}, nil
	}
	webhookBackoff = []time.Duration{30 * time.Second}
	t.Cleanup(func() {
		resolveWebhookIPs = origResolver
		webhookBackoff = origBackoff
	})

	delivery := NewWebhookDelivery([]string{"https://private.example.com/audit"})
	start := time.Now()
	err := delivery.deliverWithRetry(context.Background(), "https://private.example.com/audit", Event{
		ID:        "evt-blocked",
		EventType: "login",
		Timestamp: time.Now(),
	})
	if err == nil || !strings.Contains(err.Error(), "webhook URL blocked") {
		t.Fatalf("expected policy block error, got %v", err)
	}
	if lookups != 1 {
		t.Fatalf("expected 1 lookup without retrying policy-blocked destination, got %d", lookups)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("policy-blocked URL waited for retry backoff (%v)", time.Since(start))
	}
}

func TestWebhookDeliveryStopCancelsRetryBackoff(t *testing.T) {
	origResolver := resolveWebhookIPs
	origBackoff := webhookBackoff
	origDrainTimeout := webhookShutdownDrainTimeout
	resolveWebhookIPs = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("8.8.8.8")}}, nil
	}
	webhookBackoff = []time.Duration{30 * time.Second, 30 * time.Second, 30 * time.Second}
	webhookShutdownDrainTimeout = 80 * time.Millisecond
	t.Cleanup(func() {
		resolveWebhookIPs = origResolver
		webhookBackoff = origBackoff
		webhookShutdownDrainTimeout = origDrainTimeout
	})

	firstAttempt := make(chan struct{}, 1)
	delivery := NewWebhookDelivery([]string{"https://example.com/audit"})
	delivery.client = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		select {
		case firstAttempt <- struct{}{}:
		default:
		}
		return &http.Response{StatusCode: http.StatusInternalServerError, Body: http.NoBody}, nil
	})}
	delivery.Start()
	delivery.Enqueue(Event{ID: "evt-backoff", EventType: "login", Timestamp: time.Now()})

	select {
	case <-firstAttempt:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial audit webhook attempt")
	}

	start := time.Now()
	delivery.Stop()
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Stop() waited %v during retry backoff, expected bounded shutdown", elapsed)
	}
}

func TestWebhookDeliveryStopIdempotent(t *testing.T) {
	t.Parallel()
	delivery := NewWebhookDelivery([]string{})
	delivery.Start()

	delivery.Stop()
	delivery.Stop()
}

func TestWebhookDeliveryHangingReceiverDoesNotHoldBackOthers(t *testing.T) {
	origResolver := resolveWebhookIPs
	origDrainTimeout := webhookShutdownDrainTimeout
	resolveWebhookIPs = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("8.8.8.8")}}, nil
	}
	webhookShutdownDrainTimeout = 80 * time.Millisecond
	t.Cleanup(func() {
		resolveWebhookIPs = origResolver
		webhookShutdownDrainTimeout = origDrainTimeout
	})

	const events = 50
	received := make(chan string, events*2)
	delivery := NewWebhookDelivery([]string{"https://down.example.com/audit", "https://up.example.com/audit"})
	delivery.client = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Hostname() == "down.example.com" {
			<-req.Context().Done()
			return nil, req.Context().Err()
		}
		received <- req.URL.Hostname()
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	})}
	delivery.Start()
	defer delivery.Stop()

	expect := func(host string, count int) {
		t.Helper()
		for i := range count {
			select {
			case got := <-received:
				if got != host {
					t.Fatalf("event went to %s, want %s", got, host)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("%s received %d of %d events while another receiver hung", host, i, count)
			}
		}
	}
	for i := range events {
		delivery.Enqueue(Event{ID: fmt.Sprintf("evt-%d", i), EventType: "login", Timestamp: time.Now()})
	}
	expect("up.example.com", events)

	// A changed list takes effect for later events while the old receiver still hangs.
	delivery.UpdateURLs([]string{"https://new.example.com/audit"})
	delivery.Enqueue(Event{ID: "evt-new", EventType: "login", Timestamp: time.Now()})
	expect("new.example.com", 1)
}
