package securityutil

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const defaultRestrictedRedirectLimit = 10

// RestrictedOutboundHTTPOptions controls outbound HTTP validation and transport policy.
type RestrictedOutboundHTTPOptions struct {
	AllowedSchemes  []string
	AllowPrivateIPs bool
	AllowLoopback   bool
	// TreatSpecialUseAsPrivate holds the IsSpecialUseInternalIP ranges
	// (100.64.0.0/10 shared address space, 192.0.0.0/24, 198.18.0.0/15 and
	// the rest) to the private-address rule, so they are refused unless
	// AllowPrivateIPs is set. net.IP.IsPrivate covers only RFC 1918 and
	// fc00::/7. Set it where "no private addresses" must mean no network
	// that is not public, such as Pulse Cloud tenant destinations.
	TreatSpecialUseAsPrivate bool
	// LocalAddressOrigins lets requests to these exact https origins use
	// loopback and link-local unicast addresses, for an operator whose
	// trusted service shares the host with Pulse. Build it only with
	// ParseLocalAddressOrigins. Cloud metadata and credential endpoints stay
	// refused, every other rule still applies, and other origins (including
	// the same host over http or on another port) keep the default refusal.
	LocalAddressOrigins LocalAddressOriginSet
	// ResponseHeaderTimeout bounds the wait for response headers without
	// imposing an overall deadline on a streaming response body.
	ResponseHeaderTimeout time.Duration
	TLSConfig             *tls.Config
	ResolveIPAddrs        func(ctx context.Context, host string) ([]net.IPAddr, error)
	// BypassProxy ignores HTTP_PROXY and HTTPS_PROXY. A proxy resolves the name
	// itself, so the address checked here need not be the one it contacts.
	BypassProxy bool
	// MaxResponseHeaderBytes bounds the response headers the client reads,
	// which is also how much of a malformed response net/http quotes in its
	// error. Zero keeps the transport default.
	MaxResponseHeaderBytes int64
}

var resolveOutboundFetchIPs = net.DefaultResolver.LookupIPAddr

func allowedOutboundSchemes(opts RestrictedOutboundHTTPOptions) []string {
	if len(opts.AllowedSchemes) == 0 {
		return []string{"http", "https"}
	}
	return opts.AllowedSchemes
}

func isAllowedOutboundScheme(scheme string, allowed []string) bool {
	for _, candidate := range allowed {
		if strings.EqualFold(strings.TrimSpace(candidate), scheme) {
			return true
		}
	}
	return false
}

// neverAllowedOutboundNetworks are cloud instance metadata, credential and
// platform service addresses. No option relaxes them, and they are checked
// ahead of every allow flag: several sit inside ranges a caller may permit
// (the IPv6 ones are in fc00::/7, so AllowPrivateIPs would otherwise pass
// them), and the link-local ones must not depend on the link-local rule.
var neverAllowedOutboundNetworks = mustParseOutboundNetworks(
	"169.254.169.254",  // AWS, Azure, GCP, OpenStack and others: instance metadata
	"169.254.169.0/24", // AWS DNS (.253), time sync (.123) and neighbouring platform services
	"169.254.170.0/24", // AWS ECS task credentials (.2) and EKS Pod Identity (.23)
	"fd00:ec2::/64",    // AWS over IPv6: metadata (::254), DNS, time sync, EKS Pod Identity (::23)
	"fd20:ce::254",     // GCP metadata server over IPv6
	"100.100.100.200",  // Alibaba Cloud instance metadata
	"192.0.0.192",      // Oracle Cloud instance metadata
	"168.63.129.16",    // Azure WireServer (guest agent configuration and host platform)
)

// mustParseOutboundNetworks accepts CIDRs and single addresses.
func mustParseOutboundNetworks(entries ...string) []*net.IPNet {
	networks := make([]*net.IPNet, 0, len(entries))
	for _, entry := range entries {
		if ip := net.ParseIP(entry); ip != nil {
			bits := 8 * net.IPv6len
			if v4 := ip.To4(); v4 != nil {
				ip, bits = v4, 8*net.IPv4len
			}
			networks = append(networks, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
			continue
		}
		_, network, err := net.ParseCIDR(entry)
		if err != nil {
			panic(fmt.Sprintf("invalid outbound policy network %q: %v", entry, err))
		}
		networks = append(networks, network)
	}
	return networks
}

func isNeverAllowedOutboundIP(ip net.IP) bool {
	for _, network := range neverAllowedOutboundNetworks {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

// IsCloudMetadataIP reports whether ip is a cloud instance metadata,
// credential or platform service address, or an IPv6 transition address
// (NAT64, 6to4, Teredo and friends) that embeds one. It is the same floor the
// restricted outbound policy applies ahead of every allow flag, for guards
// that keep their own allow lists: no operator allowlist may admit these.
func IsCloudMetadataIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if isNeverAllowedOutboundIP(ip) {
		return true
	}
	for _, embedded := range EmbeddedIPv4Candidates(ip) {
		if isNeverAllowedOutboundIP(embedded) {
			return true
		}
	}
	return false
}

// IsCloudMetadataHostname reports the names that reach a cloud metadata
// service through the platform resolver, in any letter case and with or
// without the trailing dot of a fully qualified name.
func IsCloudMetadataHostname(host string) bool {
	return isMetadataServiceHostname(host)
}

func validateOutboundIP(ip net.IP, opts RestrictedOutboundHTTPOptions) error {
	return validateOutboundIPFor(ip, opts, false)
}

// validateOutboundIPFor applies the policy to ip. localAddressOrigin reports
// that the destination is one of opts.LocalAddressOrigins, which admits
// loopback and link-local unicast addresses but nothing else.
func validateOutboundIPFor(ip net.IP, opts RestrictedOutboundHTTPOptions, localAddressOrigin bool) error {
	if ip == nil {
		return fmt.Errorf("invalid IP address")
	}
	// The common instance metadata address is named on its own as well as
	// through the set, so the documented boundary stays readable here.
	if ip.Equal(net.ParseIP("169.254.169.254")) || isNeverAllowedOutboundIP(ip) {
		return fmt.Errorf("metadata service address is not allowed")
	}
	if ip.IsLoopback() && !opts.AllowLoopback && !localAddressOrigin {
		return fmt.Errorf("loopback addresses are not allowed")
	}
	if (ip.IsLinkLocalUnicast() && !localAddressOrigin) || ip.IsLinkLocalMulticast() {
		return fmt.Errorf("link-local addresses are not allowed")
	}
	if ip.IsMulticast() {
		return fmt.Errorf("multicast addresses are not allowed")
	}
	if ip.IsUnspecified() {
		return fmt.Errorf("unspecified addresses are not allowed")
	}
	if !opts.AllowPrivateIPs && ip.IsPrivate() {
		return fmt.Errorf("private addresses are not allowed")
	}
	if !opts.AllowPrivateIPs && opts.TreatSpecialUseAsPrivate && IsSpecialUseInternalIP(ip) {
		return fmt.Errorf("special-use internal addresses are not allowed")
	}
	// Every check above reads the literal address bytes, so an IPv6 transition
	// address hides its real IPv4 destination from all of them. Hold the
	// embedded destination to the same policy.
	for _, embedded := range EmbeddedIPv4Candidates(ip) {
		if err := validateOutboundIPFor(embedded, opts, localAddressOrigin); err != nil {
			return fmt.Errorf("IPv6 transition address embeds a blocked destination: %w", err)
		}
	}
	return nil
}

// isMetadataServiceHostname reports the names that reach a cloud metadata
// service through the platform resolver. A fully qualified name with its
// trailing dot resolves the same way, so it is refused the same way.
func isMetadataServiceHostname(host string) bool {
	switch strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), ".")) {
	case "metadata.google.internal", "metadata.goog":
		return true
	}
	return false
}

func resolveOutboundIPAddrs(ctx context.Context, host string, opts RestrictedOutboundHTTPOptions) ([]net.IPAddr, error) {
	if resolver := opts.ResolveIPAddrs; resolver != nil {
		return resolver(ctx, host)
	}
	return resolveOutboundFetchIPs(ctx, host)
}

// resolvePermittedOutboundIPs resolves host and returns every permitted IP in
// resolution order. Callers that dial must try each returned IP: a host like
// "localhost" can resolve to ::1 first while the service listens only on
// 127.0.0.1, so pinning the first permitted IP alone turns an address-family
// mismatch into a hard connection failure.
//
// localAddressOrigin reports that the caller matched the destination against
// opts.LocalAddressOrigins; see validateOutboundIPFor.
func resolvePermittedOutboundIPs(ctx context.Context, host string, opts RestrictedOutboundHTTPOptions, localAddressOrigin bool) ([]net.IP, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return nil, fmt.Errorf("URL hostname is required")
	}

	if isMetadataServiceHostname(host) {
		return nil, fmt.Errorf("metadata service host is not allowed")
	}

	if ip := net.ParseIP(host); ip != nil {
		if err := validateOutboundIPFor(ip, opts, localAddressOrigin); err != nil {
			return nil, err
		}
		return []net.IP{ip}, nil
	}

	baseCtx := ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	resolveCtx, cancel := context.WithTimeout(baseCtx, 5*time.Second)
	defer cancel()

	addrs, err := resolveOutboundIPAddrs(resolveCtx, host, opts)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve hostname %s: %w", host, err)
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("hostname %s did not resolve", host)
	}

	var permitted []net.IP
	var blockedErr error
	for _, addr := range addrs {
		if err := validateOutboundIPFor(addr.IP, opts, localAddressOrigin); err != nil {
			blockedErr = err
			continue
		}
		permitted = append(permitted, addr.IP)
	}
	if len(permitted) > 0 {
		return permitted, nil
	}

	if blockedErr != nil {
		return nil, fmt.Errorf("hostname %s resolves only to blocked addresses: %w", host, blockedErr)
	}
	return nil, fmt.Errorf("hostname %s did not resolve", host)
}

// resolvePermittedOutboundURLIP resolves u's host under the policy for u's
// origin and returns the first permitted IP.
func resolvePermittedOutboundURLIP(ctx context.Context, u *url.URL, opts RestrictedOutboundHTTPOptions) (net.IP, error) {
	ips, err := resolvePermittedOutboundIPs(ctx, u.Hostname(), opts, opts.LocalAddressOrigins.allowsURL(u))
	if err != nil {
		return nil, err
	}
	return ips[0], nil
}

// ValidateOutboundHost refuses host unless every address it names or resolves
// to passes the restricted outbound policy. It is for a destination that some
// other client dials later, outside NewRestrictedOutboundHTTPClient's pinned
// dialer: that client may pick any resolved address, so one blocked address is
// enough to refuse the host. A host that does not resolve is refused too.
func ValidateOutboundHost(ctx context.Context, host string, opts RestrictedOutboundHTTPOptions) error {
	_, err := resolveValidatedOutboundIPs(ctx, host, opts)
	return err
}

// resolveValidatedOutboundIPs keeps validation and dialing on the same DNS
// answer. Unlike fetch policy (which can discard blocked answers), connection
// policy refuses the whole name when any answer is blocked.
func resolveValidatedOutboundIPs(ctx context.Context, host string, opts RestrictedOutboundHTTPOptions) ([]net.IP, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return nil, fmt.Errorf("hostname is required")
	}
	if isMetadataServiceHostname(host) {
		return nil, fmt.Errorf("metadata service host is not allowed")
	}
	if ip := net.ParseIP(host); ip != nil {
		if err := validateOutboundIP(ip, opts); err != nil {
			return nil, err
		}
		return []net.IP{ip}, nil
	}

	if ctx == nil {
		ctx = context.Background()
	}
	resolveCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	addrs, err := resolveOutboundIPAddrs(resolveCtx, host, opts)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve hostname %s: %w", host, err)
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("hostname %s did not resolve", host)
	}
	ips := make([]net.IP, 0, len(addrs))
	for _, addr := range addrs {
		if err := validateOutboundIP(addr.IP, opts); err != nil {
			return nil, fmt.Errorf("hostname %s resolves to a blocked address: %w", host, err)
		}
		// Resolver callbacks can reuse their result buffers. Own the approved
		// bytes before handing them to concurrent pinned-dial workers.
		ips = append(ips, append(net.IP(nil), addr.IP...))
	}
	return ips, nil
}

// ResolveValidatedOutboundIPs is for a probe that hands an address to another
// program instead of dialing. Use the returned addresses, never the name again:
// a name can resolve differently the next time.
func ResolveValidatedOutboundIPs(ctx context.Context, host string, opts RestrictedOutboundHTTPOptions) ([]net.IP, error) {
	ips, err := resolveValidatedOutboundIPs(ctx, host, opts)
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		return nil, fmt.Errorf("%w: %w", ErrOutboundDestinationValidation, err)
	}
	return ips, err
}

// ErrOutboundDestinationValidation distinguishes a rejected resolution from a
// failed socket connection to an approved destination. It never wraps caller
// cancellation/deadline errors or ordinary TCP dial failures.
var ErrOutboundDestinationValidation = errors.New("outbound destination validation failed")

// NewValidatedOutboundDialer resolves and validates every address immediately
// before each new connection, then dials only those numeric addresses. It
// never asks the underlying dialer to resolve the hostname a second time.
// TLS callers must keep the original hostname for SNI and verification.
func NewValidatedOutboundDialer(opts RestrictedOutboundHTTPOptions, timeout time.Duration) func(context.Context, string, string) (net.Conn, error) {
	return validatedOutboundDialer(opts, timeout, DialPinnedIPs)
}

func validatedOutboundDialer(opts RestrictedOutboundHTTPOptions, timeout time.Duration, dial func(context.Context, string, string, []net.IP, time.Duration) (net.Conn, error)) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("parse outbound address %q: %w", address, err)
		}
		ips, err := resolveValidatedOutboundIPs(ctx, host, opts)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}
			return nil, fmt.Errorf("%w: %w", ErrOutboundDestinationValidation, err)
		}
		return dial(ctx, network, port, ips, timeout)
	}
}

// ValidateOutboundFetchURL validates a fully-qualified HTTP(S) URL against the restricted outbound policy.
func ValidateOutboundFetchURL(ctx context.Context, raw string, opts RestrictedOutboundHTTPOptions) (*url.URL, error) {
	parsed, err := NormalizeAbsoluteHTTPURL(raw)
	if err != nil {
		return nil, err
	}

	allowedSchemes := allowedOutboundSchemes(opts)
	if !isAllowedOutboundScheme(parsed.Scheme, allowedSchemes) {
		return nil, fmt.Errorf("URL scheme must be one of: %s", strings.Join(allowedSchemes, ", "))
	}
	if parsed.Fragment != "" {
		return nil, fmt.Errorf("URL fragments are not allowed")
	}

	if _, err := resolvePermittedOutboundURLIP(ctx, parsed, opts); err != nil {
		return nil, err
	}

	return parsed, nil
}

func canonicalOriginHost(u *url.URL) string {
	if u == nil {
		return ""
	}

	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port == "" {
		switch strings.ToLower(u.Scheme) {
		case "http":
			port = "80"
		case "https":
			port = "443"
		}
	}
	if host == "" || port == "" {
		return strings.ToLower(u.Host)
	}
	return net.JoinHostPort(host, port)
}

func sameOriginRedirectPolicy(opts RestrictedOutboundHTTPOptions) func(req *http.Request, via []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) == 0 {
			return nil
		}
		if len(via) >= defaultRestrictedRedirectLimit {
			return fmt.Errorf("stopped after %d redirects", defaultRestrictedRedirectLimit)
		}

		validated, err := ValidateOutboundFetchURL(req.Context(), req.URL.String(), opts)
		if err != nil {
			return err
		}

		origin := via[0].URL
		if !strings.EqualFold(validated.Scheme, origin.Scheme) || canonicalOriginHost(validated) != canonicalOriginHost(origin) {
			return fmt.Errorf("redirects must stay on the same origin")
		}
		return nil
	}
}

func cloneRestrictedTransport(opts RestrictedOutboundHTTPOptions) *http.Transport {
	transport, ok := http.DefaultTransport.(*http.Transport)
	var clone *http.Transport
	if ok && transport != nil {
		clone = transport.Clone()
	} else {
		clone = &http.Transport{Proxy: http.ProxyFromEnvironment}
	}

	if opts.BypassProxy {
		clone.Proxy = nil
	}

	switch {
	case opts.TLSConfig != nil:
		clone.TLSClientConfig = opts.TLSConfig.Clone()
	case clone.TLSClientConfig != nil:
		clone.TLSClientConfig = clone.TLSClientConfig.Clone()
	default:
		clone.TLSClientConfig = &tls.Config{}
	}

	if clone.TLSClientConfig.MinVersion < tls.VersionTLS12 {
		clone.TLSClientConfig.MinVersion = tls.VersionTLS12
	}
	if opts.ResponseHeaderTimeout > 0 {
		clone.ResponseHeaderTimeout = opts.ResponseHeaderTimeout
	}
	if opts.MaxResponseHeaderBytes > 0 {
		clone.MaxResponseHeaderBytes = opts.MaxResponseHeaderBytes
	}

	return clone
}

// restrictedRoundTripper wraps an underlying transport and validates the
// request URL hostname against the restricted outbound policy before
// forwarding. This provides defense-in-depth that works even when an HTTP
// proxy is configured: the proxy handles the actual connection, but the
// target host is still validated here so that SSRF targets (e.g. cloud
// metadata service addresses) cannot be reached through the proxy.
type restrictedRoundTripper struct {
	base http.RoundTripper
	opts RestrictedOutboundHTTPOptions
}

func (r *restrictedRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Hostname() == "" {
		return nil, fmt.Errorf("URL hostname is required")
	}
	if _, err := resolvePermittedOutboundURLIP(req.Context(), req.URL, r.opts); err != nil {
		return nil, err
	}
	return r.base.RoundTrip(withLocalAddressOriginDecision(req, r.opts.LocalAddressOrigins))
}

// localAddressOriginDialKey carries the round tripper's origin decision to the
// pinned dialer, which sees only host and port.
type localAddressOriginDialKey struct{}

// withLocalAddressOriginDecision records whether req's full URL (scheme, host
// and port) is one of origins. Only a request that passed allowsURL carries a
// non-empty marker; every other request carries an explicit empty one, so a
// context inherited from an earlier request cannot relax a later dial.
func withLocalAddressOriginDecision(req *http.Request, origins LocalAddressOriginSet) *http.Request {
	if origins.Len() == 0 {
		return req
	}
	marker := ""
	if origins.allowsURL(req.URL) {
		port := req.URL.Port()
		if port == "" {
			port = "443"
		}
		marker = localAddressOriginKey(req.URL.Hostname(), port)
	}
	return req.WithContext(context.WithValue(req.Context(), localAddressOriginDialKey{}, marker))
}

// dialAllowsLocalAddressOrigin reports whether a dial to host:port may use
// loopback and link-local unicast addresses. It requires both that host:port
// is one of origins and that the request being dialled for was itself matched
// by scheme, host and port. Host and port alone are not enough: a plain-http
// request to a trusted host:port must not reach a local address.
func dialAllowsLocalAddressOrigin(ctx context.Context, origins LocalAddressOriginSet, host, port string) bool {
	if !origins.allowsHostPort(host, port) {
		return false
	}
	marker, _ := ctx.Value(localAddressOriginDialKey{}).(string)
	return marker != "" && marker == localAddressOriginKey(host, port)
}

// NewRestrictedOutboundHTTPClient returns an HTTP client that validates redirects and pins direct outbound dials
// to the permitted resolved IPs for the requested host with bounded, staggered fallback.
func NewRestrictedOutboundHTTPClient(timeout time.Duration, opts RestrictedOutboundHTTPOptions) *http.Client {
	transport := cloneRestrictedTransport(opts)
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("parse outbound address %q: %w", addr, err)
		}

		// The dialer sees only host and port, so it relaxes the local-address
		// rules only when the round tripper matched this request's full
		// origin (scheme included) and left that decision in the context.
		// Dials through a proxy target the proxy's host:port and never match.
		permittedIPs, err := resolvePermittedOutboundIPs(ctx, host, opts, dialAllowsLocalAddressOrigin(ctx, opts.LocalAddressOrigins, host, port))
		if err != nil {
			return nil, err
		}

		return DialPinnedIPs(ctx, network, port, permittedIPs, 10*time.Second)
	}

	client := &http.Client{
		Transport:     &restrictedRoundTripper{base: transport, opts: opts},
		CheckRedirect: sameOriginRedirectPolicy(opts),
	}
	if timeout > 0 {
		client.Timeout = timeout
	}
	return client
}
