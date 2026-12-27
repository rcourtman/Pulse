package securityutil

import (
	"net"
	"strings"
)

// ForwardedClientIP reads the client address from X-Forwarded-For values sent
// by a trusted proxy. A proxy that appends keeps whatever the client sent on
// the left, so the client is the right-most hop that is not itself a trusted
// proxy; earlier entries are the client's own claims. Several header lines are
// read as one list, in order, because a proxy may add its hop as a new line
// after one the client sent.
//
// present is false when the header carries no entries at all, so the caller
// can fall back to X-Real-IP. An entry that is not an address stops the walk
// and returns "", because nothing to its left can be attributed; the caller
// then uses the proxy's own address. When every hop is trusted the left-most
// is returned.
func ForwardedClientIP(values []string, isTrustedProxy func(string) bool) (ip string, present bool) {
	var hops []string
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			if part = strings.TrimSpace(part); part != "" {
				hops = append(hops, part)
			}
		}
	}
	if len(hops) == 0 {
		return "", false
	}

	leftMost := ""
	for i := len(hops) - 1; i >= 0; i-- {
		hop := parseForwardedHop(hops[i])
		if hop == "" {
			return "", true
		}
		if !isTrustedProxy(hop) {
			return hop, true
		}
		leftMost = hop
	}
	return leftMost, true
}

// parseForwardedHop accepts an X-Forwarded-For entry written as an address,
// a bracketed IPv6 address, or either with a port, and returns the address.
func parseForwardedHop(hop string) string {
	if ip := net.ParseIP(strings.Trim(hop, "[]")); ip != nil {
		return ip.String()
	}
	if host, _, err := net.SplitHostPort(hop); err == nil {
		if ip := net.ParseIP(host); ip != nil {
			return ip.String()
		}
	}
	return ""
}
