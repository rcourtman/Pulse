package notifications

import (
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// Discord can acknowledge a request without saving the message when wait
// is omitted. This transport never opens a connection or resolves a hostname.
func TestDiscordWebhookReportsUnsavedPost(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusBadRequest, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			requests := 0
			n := responseFixtureManager(t, func(r *http.Request) (*http.Response, error) {
				requests++
				code := http.StatusNoContent
				if r.URL.Query().Get("wait") == "true" {
					code = status
				}
				return &http.Response{StatusCode: code, Header: make(http.Header), Body: http.NoBody}, nil
			})
			hook := WebhookConfig{Service: "discord", URL: "https://discord.com/api/webhooks/123/fixture"}
			result, err := n.executeWebhookRequest(hook, []byte(`{"content":"Disk full"}`), webhookRequestOptions{})
			require.Equal(t, 1, requests)
			require.Error(t, err, "Discord did not save the post")
			require.Equal(t, status, result.statusCode)
			require.Equal(t, ClassFromHTTPStatus(status), ClassifyNotificationFailureError(err))
		})
	}
}

func TestDiscordWebhookConfirmationScope(t *testing.T) {
	t.Parallel()
	const native = "https://discord.com/api/webhooks/123/fixture"
	for _, tc := range []struct {
		name, service, method, address, query string
	}{
		{"default", "discord", "", native, "wait=true"},
		{"thread", "discord", "POST", native + "?thread_name=A%20B&thread_id=42", "thread_name=A%20B&thread_id=42&wait=true"},
		{"versioned", "discord", "POST", "https://DISCORD.COM/api/v10/webhooks/123/fixture/", "wait=true"},
		{"legacy", "discord", "POST", "https://discordapp.com/api/webhooks/123/fixture", "wait=true"},
		{"disabled", "discord", "POST", native + "?wait=false&thread_id=42", "wait=false&thread_id=42"},
		{"enabled", "discord", "POST", native + "?wait=true", "wait=true"},
		{"encoded", "discord", "POST", native + "?w%61it=0", "w%61it=0"},
		{"generic", "generic", "POST", native, ""},
		{"relay", "discord", "POST", "https://relay.test/api/webhooks/123/fixture", ""},
		{"other endpoint", "discord", "POST", native + "/slack", ""},
		{"other method", "discord", "PATCH", native, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(`{"content":"Disk full"}`)
			n := responseFixtureManager(t, func(r *http.Request) (*http.Response, error) {
				require.Equal(t, tc.query, r.URL.RawQuery)
				got, err := io.ReadAll(r.Body)
				require.NoError(t, err)
				require.Equal(t, body, got)
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: http.NoBody}, nil
			})
			hook := WebhookConfig{Service: tc.service, Method: tc.method, URL: tc.address}
			_, err := n.executeWebhookRequest(hook, body, webhookRequestOptions{})
			require.NoError(t, err)
		})
	}
}
