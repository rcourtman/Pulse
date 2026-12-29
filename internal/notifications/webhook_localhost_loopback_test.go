package notifications

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Resolvers on Debian, Ubuntu and common container images answer "localhost"
// with ::1 before 127.0.0.1. Allowlisting 127.0.0.1 is what the localhost check
// asks for, so validation must not then reject the URL for the ::1 answer that
// delivery is never going to use.
func TestLocalhostWebhookValidationPassesOverUnlistedIPv6Answer(t *testing.T) {
	t.Parallel()
	dualStack := []net.IP{net.IPv6loopback, net.IPv4(127, 0, 0, 1)}
	newManager := func(t *testing.T, cidrs string, answers []net.IP) *NotificationManager {
		t.Helper()
		manager := &NotificationManager{}
		require.NoError(t, manager.UpdateAllowedPrivateCIDRs(cidrs))
		manager.resolveWebhookIPs = func(context.Context, string) ([]net.IP, error) { return answers, nil }
		return manager
	}

	for _, cidrs := range []string{"127.0.0.1", "127.0.0.1/32", "127.0.0.0/8"} {
		require.NoError(t, newManager(t, cidrs, dualStack).ValidateWebhookURL("http://localhost:8080/hook"), "allowlist %q", cidrs)
	}
	require.NoError(t, newManager(t, "127.0.0.1", []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}).ValidateWebhookURL("http://localhost/hook"),
		"answer order must not matter")

	// Without loopback in the allowlist, localhost stays blocked.
	require.Error(t, newManager(t, "192.168.1.0/24", dualStack).ValidateWebhookURL("http://localhost:8080/hook"))
	// With no allowlisted IPv4 loopback answer to deliver to, ::1 is judged on its own.
	require.Error(t, newManager(t, "127.0.0.1", []net.IP{net.IPv6loopback}).ValidateWebhookURL("http://localhost/hook"))
	require.Error(t, newManager(t, "127.0.0.1", []net.IP{net.IPv6loopback, net.IPv4(10, 0, 0, 5)}).ValidateWebhookURL("http://localhost/hook"))
	require.Error(t, newManager(t, "127.0.0.1", []net.IP{net.IPv6loopback, net.IPv4(127, 0, 0, 2)}).ValidateWebhookURL("http://localhost/hook"))
	// Any other unlisted private answer still fails validation.
	require.Error(t, newManager(t, "127.0.0.1", append(dualStack, net.IPv4(10, 0, 0, 5))).ValidateWebhookURL("http://localhost/hook"))
	require.Error(t, newManager(t, "127.0.0.1", append(dualStack, net.ParseIP("fd00::1"))).ValidateWebhookURL("http://localhost/hook"))

	// Only the exact name localhost; aliases and other spellings resolving to
	// ::1 need ::1 allowlisted themselves.
	ipv4Only := newManager(t, "127.0.0.1", dualStack)
	for _, rawURL := range []string{"http://receiver.internal/hook", "http://mixed.localhost/hook", "http://LOCALHOST/hook", "http://localhost./hook"} {
		require.Error(t, ipv4Only.ValidateWebhookURL(rawURL), rawURL)
	}
	require.NoError(t, newManager(t, "127.0.0.1,::1", []net.IP{net.IPv6loopback}).ValidateWebhookURL("http://receiver.internal/hook"))
	// Direct IPv6 literals keep needing ::1 allowlisted.
	require.Error(t, ipv4Only.ValidateWebhookURL("http://[::1]/hook"))
	require.NoError(t, newManager(t, "127.0.0.1,::1", nil).ValidateWebhookURL("http://[::1]/hook"))
}

// ::1 and 127.0.0.1 are separate sockets that can belong to different local
// services. A localhost webhook allowlisted only for 127.0.0.1 must deliver to
// the IPv4 receiver and never send its body or headers to an IPv6-only service.
func TestLocalhostWebhookDeliveryNeverDialsUnlistedIPv6Loopback(t *testing.T) {
	t.Parallel()
	port, ipv4Hits, ipv6Hits := localhostListenerPairOnOnePort(t)
	url := "http://localhost:" + port + "/"

	deliver := func(cidrs string, answers []net.IP) (string, error) {
		manager := &NotificationManager{}
		require.NoError(t, manager.UpdateAllowedPrivateCIDRs(cidrs))
		manager.resolveWebhookIPs = func(context.Context, string) ([]net.IP, error) { return answers, nil }
		if err := manager.ValidateWebhookURL(url); err != nil {
			return "", err
		}
		client := manager.createSecureWebhookClient(2 * time.Second)
		defer client.CloseIdleConnections()
		response, err := client.Post(url, "application/json", nil)
		if err != nil {
			return "", err
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		return string(body), err
	}
	dualStack := []net.IP{net.IPv6loopback, net.IPv4(127, 0, 0, 1)}

	body, err := deliver("127.0.0.1", dualStack)
	require.NoError(t, err)
	require.Equal(t, "ipv4", body)
	require.Equal(t, int32(1), ipv4Hits.Load())
	require.Zero(t, ipv6Hits.Load(), "an unlisted ::1 service must not receive the webhook")

	// Answers changing to ::1 alone between validation and dial must not leak.
	manager := &NotificationManager{}
	require.NoError(t, manager.UpdateAllowedPrivateCIDRs("127.0.0.1"))
	var lookups atomic.Int32
	manager.resolveWebhookIPs = func(context.Context, string) ([]net.IP, error) {
		if lookups.Add(1) == 1 {
			return dualStack, nil
		}
		return []net.IP{net.IPv6loopback}, nil
	}
	require.NoError(t, manager.ValidateWebhookURL(url))
	client := manager.createSecureWebhookClient(2 * time.Second)
	t.Cleanup(client.CloseIdleConnections)
	response, err := client.Post(url, "application/json", nil)
	if response != nil {
		_ = response.Body.Close()
	}
	require.Error(t, err)
	require.Zero(t, ipv6Hits.Load(), "a rebound ::1-only answer must not be dialled")

	// Allowlisting ::1 is the operator's explicit grant to reach it.
	body, err = deliver("127.0.0.1,::1", dualStack)
	require.NoError(t, err)
	require.Equal(t, "ipv6", body)
	require.Equal(t, int32(1), ipv6Hits.Load())
}

func TestLocalhostWebhookValidationPassesOverUnlistedIPv4Answer(t *testing.T) {
	t.Parallel()
	dualStack := []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}
	newManager := func(t *testing.T, cidrs string, answers []net.IP) *NotificationManager {
		t.Helper()
		manager := &NotificationManager{}
		require.NoError(t, manager.UpdateAllowedPrivateCIDRs(cidrs))
		manager.resolveWebhookIPs = func(context.Context, string) ([]net.IP, error) { return answers, nil }
		return manager
	}

	for _, cidrs := range []string{"::1", "::1/128"} {
		require.NoError(t, newManager(t, cidrs, dualStack).ValidateWebhookURL("http://localhost:8080/hook"), "allowlist %q", cidrs)
	}
	require.NoError(t, newManager(t, "::1", []net.IP{net.IPv6loopback, net.IPv4(127, 0, 0, 1)}).ValidateWebhookURL("http://localhost/hook"),
		"answer order must not matter")

	// With no allowlisted ::1 answer to deliver to, 127.0.0.1 is judged on its own.
	require.Error(t, newManager(t, "::1", []net.IP{net.IPv4(127, 0, 0, 1)}).ValidateWebhookURL("http://localhost/hook"))
	require.Error(t, newManager(t, "::1", []net.IP{net.IPv4(127, 0, 0, 1), net.IPv4(10, 0, 0, 5)}).ValidateWebhookURL("http://localhost/hook"))
	// Any other unlisted private answer still fails validation.
	require.Error(t, newManager(t, "::1", append(dualStack, net.IPv4(10, 0, 0, 5))).ValidateWebhookURL("http://localhost/hook"))
	require.Error(t, newManager(t, "::1", append(dualStack, net.ParseIP("fd00::1"))).ValidateWebhookURL("http://localhost/hook"))

	// Only the exact name localhost; aliases, other spellings, and direct IPv4 literals still require 127.0.0.1 allowlisted.
	ipv6Only := newManager(t, "::1", dualStack)
	for _, rawURL := range []string{
		"http://receiver.internal/hook",
		"http://mixed.localhost/hook",
		"http://LOCALHOST/hook",
		"http://localhost./hook",
		"http://127.0.0.1/hook",
	} {
		require.Error(t, ipv6Only.ValidateWebhookURL(rawURL), rawURL)
	}
}

func TestLocalhostWebhookDeliveryNeverDialsUnlistedIPv4Loopback(t *testing.T) {
	t.Parallel()
	port, ipv4Hits, ipv6Hits := localhostListenerPairOnOnePort(t)
	url := "http://localhost:" + port + "/"
	dualStack := []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}

	manager := &NotificationManager{}
	require.NoError(t, manager.UpdateAllowedPrivateCIDRs("::1"))
	manager.resolveWebhookIPs = func(context.Context, string) ([]net.IP, error) { return dualStack, nil }
	require.NoError(t, manager.ValidateWebhookURL(url))

	client := manager.createSecureWebhookClient(2 * time.Second)
	defer client.CloseIdleConnections()
	response, err := client.Post(url, "application/json", nil)
	require.NoError(t, err)
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	require.Equal(t, "ipv6", string(body))
	require.Equal(t, int32(1), ipv6Hits.Load())
	require.Zero(t, ipv4Hits.Load(), "an unlisted 127.0.0.1 service must not receive the webhook")

	// Answers changing to 127.0.0.1 alone between validation and dial must not leak.
	rebound := &NotificationManager{}
	require.NoError(t, rebound.UpdateAllowedPrivateCIDRs("::1"))
	var lookups atomic.Int32
	rebound.resolveWebhookIPs = func(context.Context, string) ([]net.IP, error) {
		if lookups.Add(1) == 1 {
			return dualStack, nil
		}
		return []net.IP{net.IPv4(127, 0, 0, 1)}, nil
	}
	require.NoError(t, rebound.ValidateWebhookURL(url))
	reboundClient := rebound.createSecureWebhookClient(2 * time.Second)
	t.Cleanup(reboundClient.CloseIdleConnections)
	resp, err := reboundClient.Post(url, "application/json", nil)
	if resp != nil {
		_ = resp.Body.Close()
	}
	require.Error(t, err)
	require.Zero(t, ipv4Hits.Load(), "a rebound 127.0.0.1-only answer must not be dialled")
}

// localhostListenerPairOnOnePort starts two distinct HTTP services on the same
// port, one on 127.0.0.1 and one on ::1, and counts requests to each.
func localhostListenerPairOnOnePort(t *testing.T) (string, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	var lastErr error
	for attempt := 0; attempt < 10; attempt++ {
		ipv6, err := net.Listen("tcp6", "[::1]:0")
		if err != nil {
			t.Skipf("IPv6 loopback unavailable: %v", err)
		}
		port := strconv.Itoa(ipv6.Addr().(*net.TCPAddr).Port)
		ipv4, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", port))
		if err != nil {
			_ = ipv6.Close()
			lastErr = err
			if errors.Is(err, syscall.EADDRINUSE) {
				continue
			}
			require.NoError(t, err)
		}
		var ipv4Hits, ipv6Hits atomic.Int32
		serve := func(listener net.Listener, name string, hits *atomic.Int32) {
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits.Add(1)
				_, _ = io.WriteString(w, name)
			}))
			server.Listener = listener
			server.Start()
			t.Cleanup(server.Close)
		}
		serve(ipv4, "ipv4", &ipv4Hits)
		serve(ipv6, "ipv6", &ipv6Hits)
		return port, &ipv4Hits, &ipv6Hits
	}
	t.Fatalf("could not reserve one port on both loopback addresses: %v", lastErr)
	return "", nil, nil
}
