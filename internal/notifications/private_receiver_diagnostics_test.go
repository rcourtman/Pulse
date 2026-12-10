package notifications

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPrivateReceiverDiagnosticsNameSettingsWithoutExposingAppriseTarget(t *testing.T) {
	const settings = "Settings → System → Network → Webhook Security → Allowed Private IP Ranges for Webhooks"
	const address = "192.168.1.50"
	const host = "receiver.example.test"
	n := &NotificationManager{
		resolveWebhookIPs: func(context.Context, string) ([]net.IP, error) {
			return []net.IP{net.ParseIP(address)}, nil
		},
	}
	client := n.createSecureWebhookClient(WebhookTimeout)
	t.Cleanup(client.CloseIdleConnections)
	dial := client.Transport.(*http.Transport).DialContext
	for _, tc := range []struct {
		name, wantDetail string
		block            func() error
	}{
		{"validation", "webhook URL resolves to private IP " + address, func() error {
			return n.ValidateWebhookURL("http://" + host + "/fixture-path")
		}},
		{"dial literal", "blocked private IP: " + address, func() error {
			_, err := dial(context.Background(), "tcp", address+":80")
			return err
		}},
		{"dial hostname", "hostname " + host + " resolves to blocked private IPs", func() error {
			_, err := dial(context.Background(), "tcp", host+":80")
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.block()
			require.ErrorContains(t, err, tc.wantDetail)
			require.ErrorContains(t, err, settings)
			require.Equal(t, NotificationFailureConfiguration, ClassifyNotificationFailureError(err))
			require.Equal(t, NotificationFailureConfiguration, ClassifyNotificationFailure(err.Error()))

			wrapped := &url.Error{Op: "Post", URL: "http://" + host + "/fixture-path", Err: err}
			safe := safeAppriseError("failed to reach Apprise server", wrapped)
			require.ErrorContains(t, safe, settings)
			require.Equal(t, NotificationFailureConfiguration, ClassifyNotificationFailureError(safe))
			for _, private := range []string{address, host, "fixture-path"} {
				require.NotContains(t, safe.Error(), private)
			}
		})
	}

	// Text alone is not evidence that Pulse made the private-address decision.
	other := safeAppriseError("apprise server response", errors.New("private networks are not allowed for security (configure allowlist in System Settings): fixture-path"))
	require.NotContains(t, other.Error(), settings)
	require.NotContains(t, other.Error(), "fixture-path")

	// Exercise Apprise's actual HTTP producer as well as the wrapped dial cases.
	err := n.sendAppriseViaHTTP(AppriseConfig{ServerURL: "http://" + host + "/fixture-path"}, "Fixture", "Fixture", "")
	require.ErrorContains(t, err, settings)
	require.NotContains(t, err.Error(), host)
	require.NotContains(t, err.Error(), address)
	require.NotContains(t, err.Error(), "fixture-path")
}
