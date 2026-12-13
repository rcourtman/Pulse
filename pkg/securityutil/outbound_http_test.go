package securityutil

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRestrictedOutboundHTTPClient_BlocksMetadataServiceEvenViaProxy(t *testing.T) {
	client := NewRestrictedOutboundHTTPClient(0, RestrictedOutboundHTTPOptions{
		AllowedSchemes:  []string{"http", "https"},
		AllowPrivateIPs: true,
		AllowLoopback:   true,
	})

	req, err := http.NewRequestWithContext(context.Background(), "GET", "http://169.254.169.254/api/version", nil)
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}

	resp, err := client.Do(req)
	if resp != nil {
		resp.Body.Close()
	}
	if err == nil {
		t.Fatal("expected error for metadata service address, got nil")
	}
	if !strings.Contains(err.Error(), "metadata service address is not allowed") {
		t.Fatalf("expected 'metadata service address is not allowed', got %v", err)
	}
}

// A host like "localhost" can resolve to ::1 ahead of 127.0.0.1 while the
// target service (e.g. Ollama's default bind) listens only on 127.0.0.1. The
// restricted dialer must fall through to later permitted IPs instead of
// failing on the first refused address family.
func TestRestrictedOutboundHTTPClient_TriesAllPermittedResolvedIPs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()

	serverHost, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatalf("failed to parse test server address: %v", err)
	}
	if serverHost != "127.0.0.1" {
		t.Skipf("test server bound to %s, need an IPv4 loopback listener", serverHost)
	}

	client := NewRestrictedOutboundHTTPClient(0, RestrictedOutboundHTTPOptions{
		AllowedSchemes:  []string{"http", "https"},
		AllowPrivateIPs: true,
		AllowLoopback:   true,
		ResolveIPAddrs: func(ctx context.Context, host string) ([]net.IPAddr, error) {
			return []net.IPAddr{
				{IP: net.ParseIP("::1")},
				{IP: net.ParseIP("127.0.0.1")},
			}, nil
		},
	})

	resp, err := client.Get("http://ipv6-first.test:" + port + "/")
	if err != nil {
		t.Fatalf("expected fallback to the second permitted IP to succeed, got %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("failed to read response body: %v", err)
	}
	if string(body) != "ok" {
		t.Fatalf("expected body %q, got %q", "ok", string(body))
	}
}

func TestRestrictedOutboundHTTPClient_BlocksLinkLocalEvenViaProxy(t *testing.T) {
	client := NewRestrictedOutboundHTTPClient(0, RestrictedOutboundHTTPOptions{
		AllowedSchemes:  []string{"http", "https"},
		AllowPrivateIPs: true,
		AllowLoopback:   true,
	})

	req, err := http.NewRequestWithContext(context.Background(), "GET", "http://169.254.10.20/test", nil)
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}

	resp, err := client.Do(req)
	if resp != nil {
		resp.Body.Close()
	}
	if err == nil {
		t.Fatal("expected error for link-local address, got nil")
	}
	if !strings.Contains(err.Error(), "link-local addresses are not allowed") {
		t.Fatalf("expected 'link-local addresses are not allowed', got %v", err)
	}
}

// Cloud metadata and credential endpoints are refused under the most
// permissive options a caller can set. Several sit inside ranges those
// options open (fd00:ec2::254 is in fc00::/7; 100.100.100.200 and
// 192.0.0.192 are outside every other check), and the AWS link-local ones
// must not depend on the link-local rule.
func TestValidateOutboundIP_NeverAllowsMetadataServices(t *testing.T) {
	permissive := RestrictedOutboundHTTPOptions{AllowPrivateIPs: true, AllowLoopback: true}

	for _, raw := range []string{
		"169.254.169.254",
		"169.254.169.123",
		"169.254.169.253",
		"169.254.170.2",
		"169.254.170.23",
		"fd00:ec2::254",
		"fd00:ec2::23",
		"fd00:ec2::253",
		"fd20:ce::254",
		"100.100.100.200",
		"192.0.0.192",
		"168.63.129.16",
		"::ffff:100.100.100.200",
		"::ffff:169.254.170.2",
		"::ffff:168.63.129.16",
	} {
		t.Run(raw, func(t *testing.T) {
			err := validateOutboundIP(net.ParseIP(raw), permissive)
			if err == nil || !strings.Contains(err.Error(), "metadata service address is not allowed") {
				t.Fatalf("validateOutboundIP(%s) = %v, want metadata refusal", raw, err)
			}
		})
	}

	// NAT64 forms of 100.100.100.200 and 169.254.170.2: the embedded
	// destination is held to the same policy.
	for _, raw := range []string{"64:ff9b::6464:64c8", "64:ff9b::a9fe:aa02"} {
		err := validateOutboundIP(net.ParseIP(raw), permissive)
		if err == nil || !strings.Contains(err.Error(), "metadata service address is not allowed") {
			t.Fatalf("NAT64 metadata address %s = %v, want metadata refusal", raw, err)
		}
	}

	// Neighbouring addresses keep their existing treatment.
	for _, raw := range []string{
		"100.100.100.100", // Tailscale MagicDNS resolver
		"100.64.0.1",
		"fd00:ec2:0:1::254",
		"fd20:ce::253",
		"192.0.0.193",
		"168.63.129.17",
		"10.0.0.1",
		"127.0.0.1",
	} {
		t.Run("allowed/"+raw, func(t *testing.T) {
			if err := validateOutboundIP(net.ParseIP(raw), permissive); err != nil {
				t.Fatalf("validateOutboundIP(%s) = %v, want allowed", raw, err)
			}
		})
	}
}

func TestRestrictedOutboundHTTPClient_BlocksMetadataNamesResolvedToIPv6Metadata(t *testing.T) {
	client := NewRestrictedOutboundHTTPClient(0, RestrictedOutboundHTTPOptions{
		AllowedSchemes:  []string{"http", "https"},
		AllowPrivateIPs: true,
		ResolveIPAddrs: func(ctx context.Context, host string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP("fd00:ec2::254")}}, nil
		},
	})

	resp, err := client.Get("http://imds.internal.test/latest/meta-data/")
	if resp != nil {
		resp.Body.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "metadata service address is not allowed") {
		t.Fatalf("expected metadata refusal for a name resolving to fd00:ec2::254, got %v", err)
	}
}

func TestOutboundPolicy_RefusesFullyQualifiedMetadataHostnames(t *testing.T) {
	opts := RestrictedOutboundHTTPOptions{
		AllowPrivateIPs: true,
		AllowLoopback:   true,
		ResolveIPAddrs: func(ctx context.Context, host string) ([]net.IPAddr, error) {
			t.Errorf("metadata hostname %q reached the resolver", host)
			return []net.IPAddr{{IP: net.ParseIP("10.0.0.5")}}, nil
		},
	}

	for _, raw := range []string{
		"http://metadata.google.internal./computeMetadata/v1/",
		"http://METADATA.GOOG./computeMetadata/v1/",
	} {
		if _, err := ValidateOutboundFetchURL(context.Background(), raw, opts); err == nil || !strings.Contains(err.Error(), "metadata service host is not allowed") {
			t.Fatalf("ValidateOutboundFetchURL(%s) = %v, want metadata host refusal", raw, err)
		}
	}
	if err := ValidateOutboundHost(context.Background(), "metadata.google.internal.", opts); err == nil || !strings.Contains(err.Error(), "metadata service host is not allowed") {
		t.Fatalf("ValidateOutboundHost(metadata.google.internal.) = %v, want metadata host refusal", err)
	}
}

func TestValidateOutboundIP_TreatSpecialUseAsPrivate(t *testing.T) {
	publicOnly := RestrictedOutboundHTTPOptions{TreatSpecialUseAsPrivate: true}
	for _, raw := range []string{"100.64.0.1", "100.127.255.254", "192.0.0.8", "198.18.0.1", "240.0.0.1", "::ffff:100.64.0.1", "64:ff9b::6440:1"} {
		if err := validateOutboundIP(net.ParseIP(raw), publicOnly); err == nil || !strings.Contains(err.Error(), "special-use internal addresses are not allowed") {
			t.Errorf("validateOutboundIP(%s) = %v, want special-use refusal", raw, err)
		}
	}
	if err := validateOutboundIP(net.ParseIP("93.184.216.34"), publicOnly); err != nil {
		t.Errorf("public address refused: %v", err)
	}

	// Without the flag, and with private networks allowed, the ranges keep
	// today's treatment (an audit webhook to a Tailscale node, for example).
	for _, opts := range []RestrictedOutboundHTTPOptions{
		{},
		{AllowPrivateIPs: true, TreatSpecialUseAsPrivate: true},
	} {
		if err := validateOutboundIP(net.ParseIP("100.64.0.1"), opts); err != nil {
			t.Errorf("opts %+v refused 100.64.0.1: %v", opts, err)
		}
	}
}
