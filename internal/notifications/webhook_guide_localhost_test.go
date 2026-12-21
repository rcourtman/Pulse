package notifications

import (
	"context"
	"net"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The Webhooks guide tells people how to reach a receiver on the Pulse machine.
// Each sentence it makes about the allowlist must hold for the real validator.
func TestWebhookGuideLocalhostReceiverMatchesValidation(t *testing.T) {
	t.Parallel()
	var bullet string
	for _, line := range strings.Split(webhookGuide(t), "\n") {
		if strings.HasPrefix(line, "- **A receiver on the Pulse machine itself**:") {
			bullet = line
		}
	}
	require.NotEmpty(t, bullet, "the guide must explain localhost receivers")
	for _, claim := range []string{
		"Add `127.0.0.1` under **Webhook Security**",
		"`http://localhost:<port>` or `http://127.0.0.1:<port>`",
		"Pulse still sends to `127.0.0.1`",
		"listens only on `::1` needs `::1` added as well",
		"In Docker, `localhost` is the Pulse container itself",
	} {
		require.Contains(t, bullet, claim)
	}

	manager := func(cidrs string, answers []net.IP) *NotificationManager {
		m := &NotificationManager{}
		require.NoError(t, m.UpdateAllowedPrivateCIDRs(cidrs))
		m.resolveWebhookIPs = func(context.Context, string) ([]net.IP, error) { return answers, nil }
		return m
	}
	dualStack := []net.IP{net.IPv6loopback, net.IPv4(127, 0, 0, 1)}
	// Without the allowlist entry, localhost is refused.
	require.Error(t, manager("", dualStack).ValidateWebhookURL("http://localhost:8080/hook"))
	// With 127.0.0.1 added, both documented URL forms work, including when
	// localhost also answers ::1.
	require.NoError(t, manager("127.0.0.1", dualStack).ValidateWebhookURL("http://localhost:8080/hook"))
	require.NoError(t, manager("127.0.0.1", nil).ValidateWebhookURL("http://127.0.0.1:8080/hook"))
	// An IPv6-only receiver needs ::1 added as well.
	ipv6Only := []net.IP{net.IPv6loopback}
	require.Error(t, manager("127.0.0.1", ipv6Only).ValidateWebhookURL("http://localhost:8080/hook"))
	require.NoError(t, manager("127.0.0.1,::1", ipv6Only).ValidateWebhookURL("http://localhost:8080/hook"))
	require.NoError(t, manager("127.0.0.1,::1", nil).ValidateWebhookURL("http://[::1]:8080/hook"))
}
