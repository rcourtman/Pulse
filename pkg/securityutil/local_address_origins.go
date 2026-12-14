package securityutil

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"golang.org/x/net/idna"
)

// LocalAddressOriginSet is a set of exact https origins whose requests may
// use loopback and link-local unicast addresses under the restricted outbound
// policy. The zero value is empty and admits nothing. Build it with
// ParseLocalAddressOrigins so every entry has been checked.
type LocalAddressOriginSet struct {
	hostPorts map[string]struct{}
	origins   []string
}

// Len reports how many origins the set holds.
func (s LocalAddressOriginSet) Len() int { return len(s.hostPorts) }

// Origins returns the canonical origins in the order they were configured.
func (s LocalAddressOriginSet) Origins() []string {
	return append([]string(nil), s.origins...)
}

// localAddressOriginKey returns the host:port key used for configured
// origins, for the round tripper's decision and for the dialer. net/http
// shares pooled connections between URLs whose hosts have the same IDNA
// ASCII form, so a Unicode host is keyed by that form too: trust must be the
// same for every URL that can reuse a relaxed connection. A host with no
// valid ASCII form gets an empty key, which matches nothing.
func localAddressOriginKey(host, port string) string {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if host == "" {
		return ""
	}
	if !isASCII(host) {
		ascii, err := idna.Lookup.ToASCII(host)
		if err != nil || ascii == "" {
			return ""
		}
		host = strings.ToLower(ascii)
	}
	return net.JoinHostPort(host, port)
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// allowsURL reports whether u is an https request to one of the origins.
func (s LocalAddressOriginSet) allowsURL(u *url.URL) bool {
	if len(s.hostPorts) == 0 || u == nil || !strings.EqualFold(u.Scheme, "https") {
		return false
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	return s.allowsHostPort(u.Hostname(), port)
}

// allowsHostPort reports whether host:port belongs to one of the origins. It
// does not see the scheme, so on its own it never admits a dial: the dialer
// also requires the round tripper's allowsURL decision for the same
// host:port (see dialAllowsLocalAddressOrigin).
func (s LocalAddressOriginSet) allowsHostPort(host, port string) bool {
	if len(s.hostPorts) == 0 {
		return false
	}
	_, ok := s.hostPorts[localAddressOriginKey(host, port)]
	return ok
}

// ParseLocalAddressOrigin checks one origin such as "https://auth.example.com"
// or "https://idp.internal:9443" and returns its canonical form. Only https is
// accepted, so a local destination still has to present a certificate that
// verifies for the configured name. Paths, queries, fragments, credentials and
// wildcards are refused, as are cloud metadata hosts and addresses.
func ParseLocalAddressOrigin(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("origin is empty")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("origin %q is not a valid URL", trimmed)
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return "", fmt.Errorf("origin %q must use https://", trimmed)
	}
	if u.User != nil {
		return "", fmt.Errorf("origin %q must not contain credentials", trimmed)
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") || u.Opaque != "" {
		return "", fmt.Errorf("origin %q must be scheme, host and optional port only, without a path", trimmed)
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return "", fmt.Errorf("origin %q has no host", trimmed)
	}
	if strings.ContainsAny(host, "*%") {
		return "", fmt.Errorf("origin %q must name one exact host", trimmed)
	}
	if !isASCII(host) {
		ascii, err := idna.Lookup.ToASCII(host)
		if err != nil || ascii == "" {
			return "", fmt.Errorf("origin %q has an invalid internationalized host name", trimmed)
		}
		host = strings.ToLower(ascii)
	}
	if isMetadataServiceHostname(host) {
		return "", fmt.Errorf("origin %q is a cloud metadata service", trimmed)
	}
	if ip := net.ParseIP(host); ip != nil && isNeverAllowedOutboundIP(ip) {
		return "", fmt.Errorf("origin %q is a cloud metadata service address", trimmed)
	}
	port := u.Port()
	if port == "" {
		port = "443"
	} else if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("origin %q has an invalid port", trimmed)
	}

	canonical := "https://" + net.JoinHostPort(host, port)
	if port == "443" {
		canonical = "https://" + host
		if strings.Contains(host, ":") {
			canonical = "https://[" + host + "]"
		}
	}
	return canonical, nil
}

// ParseLocalAddressOrigins parses a comma- or whitespace-separated list of
// origins. Invalid entries are left out and returned as errors, so one typo
// never widens the policy.
func ParseLocalAddressOrigins(raw string) (LocalAddressOriginSet, []error) {
	var set LocalAddressOriginSet
	var errs []error
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
	for _, field := range fields {
		canonical, err := ParseLocalAddressOrigin(field)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		u, _ := url.Parse(canonical)
		port := u.Port()
		if port == "" {
			port = "443"
		}
		key := localAddressOriginKey(u.Hostname(), port)
		if set.hostPorts == nil {
			set.hostPorts = make(map[string]struct{})
		}
		if _, seen := set.hostPorts[key]; seen {
			continue
		}
		set.hostPorts[key] = struct{}{}
		set.origins = append(set.origins, canonical)
	}
	return set, errs
}
