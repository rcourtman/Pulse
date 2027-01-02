package notifications

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnhancedWebhook(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManager("http://pulse.local")
	_ = nm.UpdateAllowedPrivateCIDRs("127.0.0.1")

	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	}))
	defer server.Close()

	webhook := EnhancedWebhookConfig{
		WebhookConfig: WebhookConfig{
			Name: "Test Webhook",
			URL:  server.URL,
		},
		Service:         "discord",
		PayloadTemplate: "{}",
	}

	status, resp, err := nm.TestEnhancedWebhook(webhook)
	assert.NoError(t, err)
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "Response body withheld (2 bytes read)", resp)
}

func TestGotifyPresetTestDelivery(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManager("https://pulse.example")
	require.NoError(t, nm.UpdateAllowedPrivateCIDRs("127.0.0.1"))

	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "gotify-app-token", r.URL.Query().Get("token"))
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))

		var payload struct {
			Message  string                 `json:"message"`
			Title    string                 `json:"title"`
			Priority int                    `json:"priority"`
			Extras   map[string]interface{} `json:"extras"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
		assert.NotEmpty(t, payload.Message)
		assert.NotEmpty(t, payload.Title)
		assert.Positive(t, payload.Priority)
		assert.Contains(t, payload.Extras, "client::display")
		assert.Contains(t, payload.Extras, "pulse::alert")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":1}`))
	}))
	defer server.Close()

	basic := WebhookConfig{
		Name:    "Operations Gotify",
		URL:     server.URL + "/message?token=gotify-app-token",
		Method:  http.MethodPost,
		Enabled: true,
		Service: "gotify",
	}
	status, response, err := nm.TestEnhancedWebhook(BuildEnhancedWebhookTestConfig(basic, "gotify"))
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "Response body withheld (8 bytes read)", response)
}

func TestEnhancedWebhook_ntfy(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManager("http://pulse.local")
	_ = nm.UpdateAllowedPrivateCIDRs("127.0.0.1")

	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "text/plain", r.Header.Get("Content-Type"))
		assert.NotEmpty(t, r.Header.Get("Title"))
		assert.NotEmpty(t, r.Header.Get("Priority"))
		assert.NotEmpty(t, r.Header.Get("Tags"))
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	webhook := EnhancedWebhookConfig{
		WebhookConfig: WebhookConfig{
			URL: server.URL,
		},
		Service: "ntfy",
		// ntfy doesn't need valid JSON
		PayloadTemplate: "Test Alert",
	}

	status, _, err := nm.TestEnhancedWebhook(webhook)
	assert.NoError(t, err)
	assert.Equal(t, 200, status)
}

func TestPrepareEnhancedWebhookExecution_UsesCanonicalDeliveryContext(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManager("http://pulse.local")

	webhook := EnhancedWebhookConfig{
		WebhookConfig: WebhookConfig{
			Name: "Telegram Test",
			URL:  "https://example.com/hook?chat_id=12345",
		},
		Service:         "telegram",
		PayloadTemplate: `{"chat_id":"{{.ChatID}}","alert":"{{.ID}}"}`,
	}

	alert := &alerts.Alert{
		ID:   "alert-123",
		Node: "node-a",
	}

	prepared, payload, err := nm.prepareEnhancedWebhookExecution(webhook, alert)
	require.NoError(t, err)
	assert.Equal(t, "https://example.com/hook?chat_id=12345", prepared.URL)
	assert.JSONEq(t, `{"chat_id":"12345","alert":"alert-123"}`, string(payload))
}

func TestPrepareEnhancedWebhookExecution_NtfyPreservesPlainTextPayload(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManager("http://pulse.local")

	webhook := EnhancedWebhookConfig{
		WebhookConfig: WebhookConfig{
			Name: "ntfy Test",
			URL:  "https://example.com/topic",
		},
		Service:         "ntfy",
		PayloadTemplate: "Alert for {{.ResourceName}} on {{.Node}}",
	}

	alert := &alerts.Alert{
		ResourceName: "vm-101",
		Node:         "pve-01",
	}

	prepared, payload, err := nm.prepareEnhancedWebhookExecution(webhook, alert)
	require.NoError(t, err)
	assert.Equal(t, "https://example.com/topic", prepared.URL)
	assert.Equal(t, "Alert for vm-101 on pve-01", string(payload))
}

func TestPrepareEnhancedWebhookExecution_NtfyRendersBuiltinPresetTemplate(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManager("http://pulse.local")

	t.Cleanup(nm.Stop)
	require.NoError(t, nm.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
	url, captured := newWebhookCaptureServer(t)
	webhook := BuildEnhancedWebhookTestConfig(WebhookConfig{
		Name: "ntfy Preset Test", URL: url + "/topic", Enabled: true,
	}, "ntfy")

	alert := &alerts.Alert{
		ID:           "alert-123",
		Type:         "cpu",
		Level:        "warning",
		ResourceName: "vm-101",
		Node:         "pve-01",
		Message:      "CPU usage above threshold",
		Value:        92.5,
		Threshold:    90,
		StartTime:    time.Now(),
	}

	prepared, payload, err := nm.prepareEnhancedWebhookExecution(webhook, alert)
	require.NoError(t, err)
	assert.Equal(t, url+"/topic", prepared.URL)
	assert.Equal(t, "WARNING: vm-101 on pve-01", prepared.Headers["Title"])
	assert.NotContains(t, string(payload), "WARNING:")
	assert.Equal(t, 1, strings.Count(string(payload), alert.ResourceName))
	assert.Equal(t, 1, strings.Count(string(payload), alert.Node))
	assert.Contains(t, string(payload), "- Type: CPU")

	require.NoError(t, nm.sendEnhancedFixture(webhook, alert))
	requests := captured()
	require.Len(t, requests, 1)
	assert.Equal(t, prepared.Headers["Title"], requests[0].headers.Get("Title"))
	assert.Equal(t, "high", requests[0].headers.Get("Priority"))
	assert.Equal(t, "warning,pulse,cpu", requests[0].headers.Get("Tags"))
	assert.Contains(t, string(requests[0].body), alert.Message)
}

func TestBuildEnhancedWebhookTestConfig_UsesServiceTemplateOwnership(t *testing.T) {
	t.Parallel()
	basic := WebhookConfig{
		Name: "Discord test",
		URL:  "https://example.com/hook",
		Headers: map[string]string{
			"X-Custom": "value",
		},
	}

	webhook := BuildEnhancedWebhookTestConfig(basic, "discord")

	assert.Equal(t, "discord", webhook.Service)
	assert.NotEmpty(t, webhook.PayloadTemplate)
	assert.Equal(t, "value", webhook.Headers["X-Custom"])
	assert.Equal(t, "application/json", webhook.Headers["Content-Type"])
}

func TestBuildEnhancedWebhookTestConfig_FallsBackToGenericTemplate(t *testing.T) {
	t.Parallel()
	basic := WebhookConfig{
		Name: "Unknown service test",
		URL:  "https://example.com/hook",
	}

	webhook := BuildEnhancedWebhookTestConfig(basic, "unknown-service")

	assert.Equal(t, "unknown-service", webhook.Service)
	assert.Contains(t, webhook.PayloadTemplate, `"source": "pulse-monitoring"`)
	assert.Contains(t, webhook.PayloadTemplate, `"resourceName": "{{.ResourceName | jsonString}}"`)
}

func TestEnhancedWebhook_UsesCanonicalTransportSanitization(t *testing.T) {
	t.Parallel()
	nm := NewNotificationManager("http://pulse.local")
	_ = nm.UpdateAllowedPrivateCIDRs("127.0.0.1")

	var gotQuery string
	var gotBody []byte
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		gotBody = body
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	}))
	defer server.Close()

	webhook := EnhancedWebhookConfig{
		WebhookConfig: WebhookConfig{
			Name: "Telegram Test",
			URL:  server.URL + "/hook?chat_id=12345",
		},
		Service:         "telegram",
		PayloadTemplate: `{"chat_id":"{{.ChatID}}","alert":"{{.ID}}"}`,
	}

	alert := &alerts.Alert{
		ID:   "alert-telegram-1",
		Node: "node-a",
	}

	err := nm.sendEnhancedFixture(webhook, alert)
	require.NoError(t, err)
	assert.Empty(t, gotQuery)
	assert.JSONEq(t, `{"chat_id":"12345","alert":"alert-telegram-1"}`, string(gotBody))
}

// A receiver built from a test must also read a real alert, so without a
// template both send the same JSON and the same stored headers.
func TestGenericWebhookTestSendsTheRealAlertFormat(t *testing.T) {
	t.Parallel()
	for _, service := range []string{"", "generic"} {
		url, captured := newWebhookCaptureServer(t)
		nm := NewNotificationManager("https://pulse.example")
		t.Cleanup(nm.Stop)
		require.NoError(t, nm.UpdateAllowedPrivateCIDRs("127.0.0.1/32"))
		webhook := WebhookConfig{Name: "Receiver", URL: url, Enabled: true, Service: service,
			Headers: map[string]string{"Content-Type": "application/vnd.receiver+json"}}

		require.NoError(t, nm.SendTestWebhook(webhook))
		require.NoError(t, webhookDelivery{NotificationManager: nm}.sendGroupedWebhook(webhook, []*alerts.Alert{buildNotificationTestAlert()}))
		requests := captured()
		require.Len(t, requests, 2)

		var bodies [2]map[string]any
		for i := range bodies {
			require.NoError(t, json.Unmarshal(requests[i].body, &bodies[i]))
			assert.Equal(t, "application/vnd.receiver+json", requests[i].headers.Get("Content-Type"))
			// Only the sample's identity and times may differ.
			for _, key := range []string{"timestamp", "alertUrl"} {
				require.Contains(t, bodies[i], key)
				delete(bodies[i], key)
			}
			list, ok := bodies[i]["alerts"].([]any)
			require.True(t, ok)
			require.Len(t, list, 1)
			for _, key := range []string{"id", "instance", "startTime", "lastSeen"} {
				require.Contains(t, list[0], key)
				delete(list[0].(map[string]any), key)
			}
		}
		assert.Equal(t, bodies[1], bodies[0])
	}
}
