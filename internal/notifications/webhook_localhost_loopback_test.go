package notifications

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Resolvers on Debian, Ubuntu and common container images answer "localhost"
// with ::1 before 127.0.0.1. Allowlisting 127.0.0.1 is what the localhost check
// asks for, so a localhost receiver must not then fail on its IPv6 answer.
func TestLocalhostWebhookAdmitsIPv6LoopbackOnceIPv4LoopbackIsAllowlisted(t *testing.T) {
	t.Parallel()
	answers := map[string][]net.IP{
		"localhost":         {net.IPv6loopback, net.IPv4(127, 0, 0, 1)},
		"receiver.internal": {net.IPv6loopback},
		"mixed.localhost":   {net.IPv6loopback, net.IPv4(127, 0, 0, 1)},
	}
	newManager := func(t *testing.T, cidrs string, override map[string][]net.IP) *NotificationManager {
		t.Helper()
		manager := &NotificationManager{}
		require.NoError(t, manager.UpdateAllowedPrivateCIDRs(cidrs))
		manager.resolveWebhookIPs = func(_ context.Context, host string) ([]net.IP, error) {
			if ips, ok := override[host]; ok {
				return ips, nil
			}
			return answers[host], nil
		}
		return manager
	}

	for _, cidrs := range []string{"127.0.0.1", "127.0.0.1/32", "127.0.0.0/8"} {
		manager := newManager(t, cidrs, nil)
		require.NoError(t, manager.ValidateWebhookURL("http://localhost:8080/hook"), "allowlist %q", cidrs)
	}

	// Without loopback in the allowlist, localhost stays blocked.
	require.Error(t, newManager(t, "192.168.1.0/24", nil).ValidateWebhookURL("http://localhost:8080/hook"))

	// Only the literal name localhost gains its IPv6 answer; other names that
	// resolve to ::1 still need ::1 allowlisted themselves.
	ipv4Only := newManager(t, "127.0.0.1", nil)
	require.Error(t, ipv4Only.ValidateWebhookURL("http://receiver.internal/hook"))
	require.Error(t, ipv4Only.ValidateWebhookURL("http://mixed.localhost/hook"))
	require.NoError(t, newManager(t, "127.0.0.1,::1", nil).ValidateWebhookURL("http://receiver.internal/hook"))

	// A localhost answer outside loopback is still judged on its own.
	rebound := newManager(t, "127.0.0.1", map[string][]net.IP{"localhost": {net.IPv6loopback, net.IPv4(10, 0, 0, 5)}})
	require.Error(t, rebound.ValidateWebhookURL("http://localhost/hook"))
	// IPv4 loopback addresses other than 127.0.0.1 are not widened either.
	otherLoopback := newManager(t, "127.0.0.1/32", map[string][]net.IP{"localhost": {net.IPv4(127, 0, 0, 2)}})
	require.Error(t, otherLoopback.ValidateWebhookURL("http://localhost/hook"))
	// IPv4-mapped forms are not the IPv6 loopback address.
	mapped := newManager(t, "10.0.0.0/8", map[string][]net.IP{"localhost": {net.ParseIP("::ffff:127.0.0.1")}})
	require.Error(t, mapped.ValidateWebhookURL("http://localhost/hook"))
	// Direct IPv6 literals keep needing ::1 allowlisted.
	require.Error(t, ipv4Only.ValidateWebhookURL("http://[::1]/hook"))
}

// The pinned dialer must agree with validation: a localhost receiver that only
// listens on ::1 is reachable once 127.0.0.1 is allowlisted.
func TestLocalhostWebhookDialReachesIPv6OnlyReceiver(t *testing.T) {
	t.Parallel()
	listener, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("IPv6 loopback unavailable: %v", err)
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "accepted")
	}))
	server.Listener = listener
	server.Start()
	t.Cleanup(server.Close)
	_, port, err := net.SplitHostPort(listener.Addr().String())
	require.NoError(t, err)

	dial := func(cidrs string) (string, error) {
		manager := &NotificationManager{}
		require.NoError(t, manager.UpdateAllowedPrivateCIDRs(cidrs))
		manager.resolveWebhookIPs = func(context.Context, string) ([]net.IP, error) {
			return []net.IP{net.IPv6loopback}, nil
		}
		client := manager.createSecureWebhookClient(2 * time.Second)
		defer client.CloseIdleConnections()
		response, err := client.Get("http://localhost:" + port + "/")
		if err != nil {
			return "", err
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		return string(body), err
	}

	body, err := dial("127.0.0.1")
	require.NoError(t, err)
	require.Equal(t, "accepted", body)

	_, err = dial("192.168.1.0/24")
	require.Error(t, err, "without loopback allowlisted the IPv6 answer stays blocked")
}
