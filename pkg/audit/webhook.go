package audit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/rcourtman/pulse-go-rewrite/pkg/securityutil"
)

const (
	webhookQueueSize   = 1000
	webhookMaxRetries  = 3
	webhookTimeout     = 30 * time.Second
	webhookWorkerCount = 3
)

const webhookMaxDrainBytes = 4096

var (
	webhookBackoff              = []time.Duration{1 * time.Second, 5 * time.Second, 30 * time.Second}
	webhookShutdownDrainTimeout = 10 * time.Second
	resolveWebhookIPs           = net.DefaultResolver.LookupIPAddr
)

type webhookURLPolicyError struct{ err error }

func (e webhookURLPolicyError) Error() string { return e.err.Error() }
func (e webhookURLPolicyError) Unwrap() error { return e.err }

// WebhookDelivery handles async webhook delivery with retries.
type WebhookDelivery struct {
	mu       sync.RWMutex
	urls     []string
	client   *http.Client
	queue    chan Event
	ctx      context.Context
	cancel   context.CancelFunc
	stopChan chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup
}

// WebhookPayload is the JSON payload sent to webhooks.
type WebhookPayload struct {
	Event     string    `json:"event"`
	Timestamp time.Time `json:"timestamp"`
	Data      Event     `json:"data"`
}

var errWebhookRedirectDropsEvent = errors.New("the receiver redirected the request in a way that drops the event; use the final address")

// NewWebhookDelivery creates a new webhook delivery worker.
func NewWebhookDelivery(urls []string) *WebhookDelivery {
	ctx, cancel := context.WithCancel(context.Background())
	client := securityutil.NewRestrictedOutboundHTTPClient(webhookTimeout, securityutil.RestrictedOutboundHTTPOptions{
		AllowedSchemes: []string{"http", "https"},
		ResolveIPAddrs: resolveWebhookIPs,
	})
	allowedRedirect := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		// After a 301, 302 or 303 the next request is an empty GET. Its 200
		// would count an event as delivered that the receiver never got.
		if req.Method != http.MethodPost {
			return errWebhookRedirectDropsEvent
		}
		return allowedRedirect(req, via)
	}
	return &WebhookDelivery{
		urls:     append([]string(nil), urls...),
		client:   client,
		queue:    make(chan Event, webhookQueueSize),
		ctx:      ctx,
		cancel:   cancel,
		stopChan: make(chan struct{}),
	}
}

// Start begins the delivery worker goroutines.
func (w *WebhookDelivery) Start() {
	w.wg.Add(1)
	go w.dispatch()
	log.Debug().Int("workersPerDestination", webhookWorkerCount).Msg("Audit webhook delivery started")
}

// Stop gracefully stops the delivery workers within webhookShutdownDrainTimeout.
func (w *WebhookDelivery) Stop() {
	w.stopOnce.Do(func() {
		close(w.stopChan)
		if w.cancel != nil {
			timer := time.AfterFunc(webhookShutdownDrainTimeout, w.cancel)
			defer timer.Stop()
			defer w.cancel()
		}
		w.wg.Wait()
		if w.client != nil {
			w.client.CloseIdleConnections()
		}
		log.Debug().Msg("Audit webhook delivery stopped")
	})
}

func nonNilContext(ctx context.Context) context.Context {
	if ctx != nil {
		return ctx
	}
	return context.Background()
}

// Enqueue adds an event to the delivery queue, dropping if full.
func (w *WebhookDelivery) Enqueue(event Event) {
	select {
	case w.queue <- event:
	default:
		log.Warn().Str("event_id", event.ID).Str("event_type", event.EventType).Msg("Audit webhook queue full, dropping event")
	}
}

// UpdateURLs updates the webhook URLs.
func (w *WebhookDelivery) UpdateURLs(urls []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.urls = append([]string(nil), urls...)
}

// GetURLs returns the current webhook URLs.
func (w *WebhookDelivery) GetURLs() []string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	urls := make([]string, len(w.urls))
	copy(urls, w.urls)
	return urls
}

// dispatch hands each event to every destination's own queue. A receiver that is
// down holds its workers for minutes per event while they retry, so sharing them
// would hold back, and in the end drop, the events for receivers that work.
// Only this goroutine writes to or closes the destination queues.
func (w *WebhookDelivery) dispatch() {
	defer w.wg.Done()
	destinations := make(map[string]chan Event)
	defer func() {
		for _, queue := range destinations {
			close(queue)
		}
	}()
	for {
		select {
		case <-w.stopChan:
			for {
				select {
				case event := <-w.queue:
					w.sendToDestinations(destinations, event)
				default:
					return
				}
			}
		case event := <-w.queue:
			w.sendToDestinations(destinations, event)
		}
	}
}

func (w *WebhookDelivery) sendToDestinations(destinations map[string]chan Event, event Event) {
	urls := w.GetURLs()
	for rawURL, queue := range destinations {
		if !slices.Contains(urls, rawURL) {
			close(queue)
			delete(destinations, rawURL)
		}
	}
	for _, rawURL := range urls {
		queue, ok := destinations[rawURL]
		if !ok {
			queue = make(chan Event, webhookQueueSize)
			destinations[rawURL] = queue
			for range webhookWorkerCount {
				w.wg.Add(1)
				go w.deliverQueued(rawURL, queue)
			}
		}
		select {
		case queue <- event:
		default:
			log.Warn().Str("url", securityutil.RedactWebhookURLForLogs(rawURL)).Str("event_id", event.ID).Str("event_type", event.EventType).Msg("Audit webhook destination queue full, dropping event")
		}
	}
}

// deliverQueued delivers one destination's events until its queue is closed. It
// drops what is left when the destination has been removed or shutdown has run
// out of time.
func (w *WebhookDelivery) deliverQueued(rawURL string, queue <-chan Event) {
	defer w.wg.Done()
	ctx := nonNilContext(w.ctx)
	dropped := 0
	for event := range queue {
		if ctx.Err() != nil {
			dropped++
			continue
		}
		if slices.Contains(w.GetURLs(), rawURL) {
			w.deliverTo(ctx, rawURL, event)
		}
	}
	if dropped > 0 {
		log.Warn().Str("url", securityutil.RedactWebhookURLForLogs(rawURL)).Int("remaining", dropped).Msg("Audit webhook shutdown timeout, dropping remaining events")
	}
}

func (w *WebhookDelivery) deliverTo(ctx context.Context, rawURL string, event Event) {
	if err := w.deliverWithRetry(ctx, rawURL, event); err != nil {
		log.Error().Err(err).Str("url", securityutil.RedactWebhookURLForLogs(rawURL)).Str("event_id", event.ID).Msg("Failed to deliver audit webhook after retries")
	}
}

// deliverWithRetry retries transient failures with backoff, stopping immediately
// on context cancellation or static URL policy blocks.
func (w *WebhookDelivery) deliverWithRetry(ctx context.Context, rawURL string, event Event) error {
	ctx = nonNilContext(ctx)
	var lastErr error

	for attempt := 0; attempt <= webhookMaxRetries; attempt++ {
		if attempt > 0 {
			if delay := webhookBackoff[min(attempt-1, len(webhookBackoff)-1)]; delay > 0 {
				timer := time.NewTimer(delay)
				select {
				case <-timer.C:
				case <-ctx.Done():
					timer.Stop()
					return ctx.Err()
				}
			} else if ctx.Err() != nil {
				return ctx.Err()
			}
		}

		err := w.deliver(ctx, rawURL, event)
		if err == nil {
			if attempt > 0 {
				log.Debug().Str("url", securityutil.RedactWebhookURLForLogs(rawURL)).Str("event_id", event.ID).Int("attempt", attempt+1).Msg("Audit webhook delivered after retry")
			}
			return nil
		}

		lastErr = err
		log.Debug().Err(err).Str("url", securityutil.RedactWebhookURLForLogs(rawURL)).Str("event_id", event.ID).Int("attempt", attempt+1).Int("maxAttempts", webhookMaxRetries+1).Msg("Audit webhook delivery attempt failed")

		var policyErr webhookURLPolicyError
		if errors.As(err, &policyErr) || ctx.Err() != nil {
			return err
		}
	}

	return lastErr
}

func (w *WebhookDelivery) deliver(ctx context.Context, rawURL string, event Event) error {
	body, err := json.Marshal(WebhookPayload{
		Event:     "audit." + event.EventType,
		Timestamp: event.Timestamp,
		Data:      event,
	})
	if err != nil {
		return fmt.Errorf("failed to marshal webhook payload: %w", err)
	}

	reqCtx, cancel := context.WithTimeout(nonNilContext(ctx), webhookTimeout)
	defer cancel()

	targetURL, err := validateAndParseWebhookURL(reqCtx, rawURL, resolveWebhookIPs)
	if err != nil {
		return fmt.Errorf("webhook URL blocked: %w", err)
	}

	req, err := securityutil.NewValidatedRequestWithContext(reqCtx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("failed to create webhook request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Pulse-Audit-Webhook/1.0")
	req.Header.Set("X-Pulse-Event", event.EventType)
	req.Header.Set("X-Pulse-Event-ID", event.ID)

	resp, err := w.client.Do(req)
	if err != nil {
		return fmt.Errorf("webhook request failed: %w", redactWebhookRequestError(err, rawURL))
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, webhookMaxDrainBytes))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook returned status %d", resp.StatusCode)
	}
	return nil
}

// redactWebhookRequestError masks the URL that net/http puts in its errors. The
// configured URL replaces it, since after a redirect it is the receiver's text.
func redactWebhookRequestError(err error, configuredURL string) error {
	var urlError *url.Error
	if !errors.As(err, &urlError) {
		return err
	}
	redacted := *urlError
	redacted.URL = securityutil.RedactWebhookURLForLogs(configuredURL)
	redacted.Err = securityutil.WithoutRedirectAddress(urlError.Err)
	return &redacted
}

func validateWebhookURL(ctx context.Context, rawURL string) error {
	_, err := validateAndParseWebhookURL(ctx, rawURL, resolveWebhookIPs)
	return err
}

// ValidateWebhookURL refuses audit webhook destinations that are malformed, use
// another scheme than http or https, or lead to a loopback, private, reserved or
// cloud metadata address. Host names are resolved with lookup.
func ValidateWebhookURL(ctx context.Context, rawURL string, lookup func(context.Context, string) ([]net.IPAddr, error)) error {
	_, err := validateAndParseWebhookURL(ctx, rawURL, lookup)
	return err
}

func validateAndParseWebhookURL(ctx context.Context, rawURL string, lookup func(context.Context, string) ([]net.IPAddr, error)) (*url.URL, error) {
	parsed, err := securityutil.NormalizeAbsoluteHTTPURL(rawURL)
	if err != nil {
		return nil, webhookURLPolicyError{securityutil.WebhookURLParseReason(err)}
	}

	hostname := parsed.Hostname()
	if ip := net.ParseIP(hostname); ip != nil {
		if isPrivateOrReservedIP(ip) {
			return nil, webhookURLPolicyError{errors.New("private or reserved IP addresses are not allowed")}
		}
		return parsed, nil
	}

	lowerHost := strings.ToLower(strings.TrimSuffix(hostname, "."))
	if lowerHost == "localhost" {
		return nil, webhookURLPolicyError{errors.New("localhost URLs are not allowed")}
	}
	if securityutil.IsCloudMetadataHostname(hostname) {
		return nil, webhookURLPolicyError{errors.New("internal hostnames are not allowed")}
	}
	for _, pattern := range []string{"metadata.google", "169.254.169.254", "metadata.azure", "internal", ".local", ".localhost"} {
		if strings.Contains(lowerHost, pattern) {
			return nil, webhookURLPolicyError{errors.New("internal hostnames are not allowed")}
		}
	}

	resolveCtx, cancel := context.WithTimeout(nonNilContext(ctx), 2*time.Second)
	defer cancel()
	addrs, err := lookup(resolveCtx, hostname)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve hostname")
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("hostname did not resolve")
	}
	for _, addr := range addrs {
		if isPrivateOrReservedIP(addr.IP) {
			return nil, webhookURLPolicyError{errors.New("hostname resolves to private or reserved IP addresses")}
		}
	}
	return parsed, nil
}

func isPrivateOrReservedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if securityutil.IsCloudMetadataIP(ip) ||
		ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil && ip4[0] == 0 {
		return true
	}
	for _, embedded := range securityutil.EmbeddedIPv4Candidates(ip) {
		if isPrivateOrReservedIP(embedded) {
			return true
		}
	}
	return false
}

// QueueLength returns the current number of events in the queue.
func (w *WebhookDelivery) QueueLength() int {
	return len(w.queue)
}
