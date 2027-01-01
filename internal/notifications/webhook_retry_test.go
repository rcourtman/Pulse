package notifications

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

// A body interrupted after the response headers must not erase the server's
// rejection. These fixtures use only the HTTP transport, without queue workers.
func TestWebhookTruncatedResponseClassification(t *testing.T) {
	t.Parallel()
	for _, code := range []int{200, 401, 403, 421, 422, 423, 425, 429, 503} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			t.Parallel()
			server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Length", "100")
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(code)
				fmt.Fprint(w, "short")
			}))
			defer server.Close()
			nm := createTestNotificationManager(t)
			nm.webhookClient = nm.createSecureWebhookClient(WebhookTimeout)
			defer nm.webhookClient.CloseIdleConnections()
			resp, err := nm.executeEnhancedWebhookRequest(EnhancedWebhookConfig{
				WebhookConfig: WebhookConfig{URL: server.URL},
			}, []byte(`{}`), WebhookTimeout, "test", "synthetic:alert")
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("read error not retained: %v", err)
			}
			if resp == nil || resp.statusCode != code || resp.headers.Get("Retry-After") != "0" {
				t.Fatalf("response metadata lost: %+v", resp)
			}
			if code != 200 {
				if got := ClassifyNotificationFailureError(err); got != ClassFromHTTPStatus(code) {
					t.Errorf("class = %s, want %s", got, ClassFromHTTPStatus(code))
				}
			}
			wantRetry := code == 200 || code == 421 || code == 423 || code == 425 || code == 429 || code == 503
			if got := ClassifyNotificationFailureError(err).Retryable(); got != wantRetry {
				t.Errorf("queue classification retryable = %v, want %v", got, wantRetry)
			}
		})
	}
}

// Queue retry policy consumes the classified, wrapped transport error, not the
// HTTP response. What the receiver wrote in the body must not change it.
func TestWebhookHTTPRetryPolicy(t *testing.T) {
	t.Parallel()
	for code := 400; code <= 599; code++ {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			nm := &NotificationManager{webhookClient: &http.Client{
				Transport: confidentialityTransport(func(*http.Request) (*http.Response, error) {
					return &http.Response{
						StatusCode: code, Header: make(http.Header),
						Body: io.NopCloser(strings.NewReader("unauthorized timeout rate limit")),
					}, nil
				}),
			}}
			_, err := nm.executeWebhookRequest(WebhookConfig{URL: "https://example.test/hook"},
				[]byte("{}"), webhookRequestOptions{})
			if err == nil {
				t.Fatal("expected HTTP rejection")
			}
			err = fmt.Errorf("webhook delivery exhausted: %w", err)
			wantRetry := code >= 500 || code == 408 || code == 421 || code == 423 || code == 425 || code == 429
			class := ClassifyNotificationFailureError(err)
			if got := class.Retryable(); got != wantRetry {
				t.Errorf("queue class %s retryable = %v, want %v", class, got, wantRetry)
			}
		})
	}
}

// The service has already confirmed a post. Closing short of Content-Length
// must not turn this into a second post or a failed history entry.
func TestWebhookSendKeepsCompleteServiceReceipt(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		service string
		body    string
	}{
		{"pushover", `{"status":1,"request":"request-id"}`},
		{"telegram", `{"ok":true,"result":{"message_id":1,"text":"Webhook message delivery failed with error"}}`},
		{"ntfy", `{"event":"message","id":"message-id","topic":"ops"}`},
		{"gotify", `{"id":78,"message":"down"}`},
		{"slack", "ok\n"},
		{"discord", `{"id":"321","channel_id":"654","webhook_id":"987","author":{"id":"987"},"type":0}`},
	} {
		t.Run(tc.service, func(t *testing.T) {
			var requests atomic.Int32
			server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				w.Header().Set("Content-Length", fmt.Sprint(len(tc.body)+8))
				fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			nm := createTestNotificationManager(t)
			nm.webhookClient = nm.createSecureWebhookClient(WebhookTimeout)
			defer nm.webhookClient.CloseIdleConnections()
			err := nm.sendWebhookRequest(WebhookConfig{URL: server.URL, Service: tc.service}, []byte(`{}`), "alert", "synthetic:alert")
			history := nm.GetWebhookHistory()
			if err != nil || requests.Load() != 1 || len(history) != 1 || !history[0].Success ||
				history[0].StatusCode != http.StatusOK || history[0].RetryAttempts != 0 {
				t.Fatalf("expected one confirmed send, got %d requests, history %+v, err %v", requests.Load(), history, err)
			}
		})
	}
}
