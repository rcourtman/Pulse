package securityutil

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	pubsec "github.com/rcourtman/pulse-go-rewrite/pkg/securityutil"
)

// ConnectionOutboundPolicy retains the authenticated saving actor's outbound
// boundary for background appliance polling after the request has ended. It is
// server-owned metadata, never a grant supplied by a tenant. The empty legacy
// value retains existing instance-managed behavior: old records have no saving
// actor provenance, so this type does not guess who authorized them.
type ConnectionOutboundPolicy string

const (
	ConnectionOutboundTenantLAN    ConnectionOutboundPolicy = "tenant-lan"
	ConnectionOutboundTenantPublic ConnectionOutboundPolicy = "tenant-public"
)

// ConnectionOutboundPolicyForContext derives metadata from authenticated
// request context, not a submitted configuration's JSON fields. An explicit
// instance-authority save clears tenant policy for that connection.
func ConnectionOutboundPolicyForContext(ctx context.Context) ConnectionOutboundPolicy {
	policy, tenant := TenantOutboundPolicyFromContext(ctx)
	if !tenant {
		return ""
	}
	if policy.AllowPrivateNetworks {
		return ConnectionOutboundTenantLAN
	}
	return ConnectionOutboundTenantPublic
}

// DialContext returns nil only for the existing unrestricted/legacy value.
// Every restricted connection resolves once per dial, refuses the entire name
// if any answer is blocked, and connects only to those validated numeric IPs.
// Callers must bypass proxies and preserve the original TLS hostname/pin. A
// malformed saved policy fails closed; it is never an unrestricted fallback.
func (p ConnectionOutboundPolicy) DialContext(timeout time.Duration, resolve func(context.Context, string) ([]net.IPAddr, error)) func(context.Context, string, string) (net.Conn, error) {
	if p == "" {
		return nil
	}
	opts, err := p.Restrict(pubsec.RestrictedOutboundHTTPOptions{ResolveIPAddrs: resolve})
	if err != nil {
		return func(context.Context, string, string) (net.Conn, error) { return nil, err }
	}
	dial := pubsec.NewValidatedOutboundDialer(opts, timeout)
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := dial(ctx, network, address)
		var lookup *net.DNSError
		if errors.As(err, &lookup) {
			return nil, err
		}
		if errors.Is(err, pubsec.ErrOutboundDestinationValidation) {
			return nil, fmt.Errorf("%w: %w", ErrTenantOutboundDestination, err)
		}
		if err != nil {
			return nil, err
		}
		return conn, nil
	}
}

// Restrict narrows opts to the destinations this policy allows. The empty
// legacy value leaves them as they are. A malformed saved policy is an error.
func (p ConnectionOutboundPolicy) Restrict(opts RestrictedOutboundHTTPOptions) (RestrictedOutboundHTTPOptions, error) {
	switch p {
	case "":
		return opts, nil
	case ConnectionOutboundTenantLAN, ConnectionOutboundTenantPublic:
		opts.AllowLoopback = false
		opts.AllowPrivateIPs = p == ConnectionOutboundTenantLAN
		opts.TreatSpecialUseAsPrivate = true
		opts.BypassProxy = true
		return opts, nil
	}
	return RestrictedOutboundHTTPOptions{}, fmt.Errorf("%w: unknown saved connection policy", ErrTenantOutboundDestination)
}

// PinHost returns the address to use for host. With a policy it resolves the
// name once, checks every answer and returns a numeric address, so that what
// was checked is what is contacted. The empty value returns host unchanged.
func (p ConnectionOutboundPolicy) PinHost(ctx context.Context, host string) (string, error) {
	if p == "" {
		return host, nil
	}
	opts, err := p.Restrict(RestrictedOutboundHTTPOptions{})
	if err != nil {
		return "", err
	}
	ips, err := pubsec.ResolveValidatedOutboundIPs(ctx, host, opts)
	var lookup *net.DNSError
	if errors.As(err, &lookup) {
		return "", err
	}
	if errors.Is(err, pubsec.ErrOutboundDestinationValidation) {
		return "", fmt.Errorf("%w: %w", ErrTenantOutboundDestination, err)
	}
	if err != nil {
		return "", err
	}
	return ips[0].String(), nil
}
