package securityutil

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func TestConnectionOutboundPolicyComesOnlyFromContext(t *testing.T) {
	if got := ConnectionOutboundPolicyForContext(context.Background()); got != "" {
		t.Fatalf("instance policy=%q", got)
	}
	if got := ConnectionOutboundPolicyForContext(nil); got != "" {
		t.Fatalf("nil policy=%q", got)
	}
	for _, tc := range []struct {
		private bool
		want    ConnectionOutboundPolicy
	}{{true, ConnectionOutboundTenantLAN}, {false, ConnectionOutboundTenantPublic}} {
		ctx := WithTenantOutboundPolicy(context.Background(), TenantOutboundPolicy{AllowPrivateNetworks: tc.private})
		if got := ConnectionOutboundPolicyForContext(ctx); got != tc.want {
			t.Fatalf("got %q,want %q", got, tc.want)
		}
	}
}

func TestConnectionOutboundPolicyFailsClosedWithoutNetwork(t *testing.T) {
	if dial := ConnectionOutboundPolicy("").DialContext(time.Second, nil); dial != nil {
		t.Fatal("legacy/instance changed")
	}
	for _, policy := range []ConnectionOutboundPolicy{ConnectionOutboundTenantLAN, ConnectionOutboundTenantPublic, "typo"} {
		for _, host := range []string{"127.0.0.1", "::1", "169.254.169.254", "metadata.google.internal"} {
			t.Run(string(policy)+"/"+host, func(t *testing.T) {
				dial := policy.DialContext(time.Second, func(context.Context, string) ([]net.IPAddr, error) {
					t.Fatal("blocked literal/hostname resolved")
					return nil, nil
				})
				if _, err := dial(context.Background(), "tcp", net.JoinHostPort(host, "443")); !errors.Is(err, ErrTenantOutboundDestination) {
					t.Fatalf("refusal=%v", err)
				}
			})
		}
	}
}

func TestConnectionOutboundPolicyPreservesCanceledResolution(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dial := ConnectionOutboundTenantLAN.DialContext(time.Second, func(ctx context.Context, _ string) ([]net.IPAddr, error) { return nil, ctx.Err() })
	_, err := dial(ctx, "tcp", "nas.example.test:443")
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrTenantOutboundDestination) {
		t.Fatalf("cancellation lost: %v", err)
	}
}

// A saved Pulse Cloud tenant connection that resolves into shared address
// space is refused like one that resolves into RFC 1918; a tenant on a
// self-hosted LAN policy keeps reaching it.
func TestConnectionOutboundTenantPublicRefusesSpecialUseResolution(t *testing.T) {
	resolve := func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("100.64.12.7")}}, nil
	}
	dial := ConnectionOutboundTenantPublic.DialContext(time.Second, resolve)
	if _, err := dial(context.Background(), "tcp", "pve.tenant.example:8006"); !errors.Is(err, ErrTenantOutboundDestination) {
		t.Fatalf("tenant-public dial to shared address space: %v, want tenant refusal", err)
	}

	dial = ConnectionOutboundTenantLAN.DialContext(time.Second, resolve)
	_, err := dial(context.Background(), "tcp", "pve.tenant.example:8006")
	if errors.Is(err, ErrTenantOutboundDestination) {
		t.Fatalf("tenant-LAN dial to shared address space refused by policy: %v", err)
	}
}

// A name that does not resolve is a fault to fix, not a refused destination.
func TestConnectionOutboundPolicyReportsFailedLookupsAsLookups(t *testing.T) {
	missing := &net.DNSError{Err: "no such host", Name: "nas.example.test", IsNotFound: true}
	dial := ConnectionOutboundTenantLAN.DialContext(time.Second, func(context.Context, string) ([]net.IPAddr, error) { return nil, missing })
	_, err := dial(context.Background(), "tcp", "nas.example.test:443")
	var lookup *net.DNSError
	if !errors.As(err, &lookup) || errors.Is(err, ErrTenantOutboundDestination) {
		t.Fatalf("lookup failure = %v", err)
	}
}
