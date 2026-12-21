package securityutil

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseLocalAddressOrigin(t *testing.T) {
	valid := map[string]string{
		"https://auth.example.com":     "https://auth.example.com",
		" https://Auth.Example.com/ ":  "https://auth.example.com",
		"https://auth.example.com.":    "https://auth.example.com",
		"https://auth.example.com:443": "https://auth.example.com",
		"https://idp.internal:9443":    "https://idp.internal:9443",
		"https://169.254.1.1":          "https://169.254.1.1",
		"https://[::1]:8443":           "https://[::1]:8443",
		"https://[fe80::1]":            "https://[fe80::1]",
		"HTTPS://auth.example.com":     "https://auth.example.com",
		"https://Bücher.example":       "https://xn--bcher-kva.example",
	}
	for raw, want := range valid {
		got, err := ParseLocalAddressOrigin(raw)
		if err != nil {
			t.Errorf("ParseLocalAddressOrigin(%q) error: %v", raw, err)
			continue
		}
		if got != want {
			t.Errorf("ParseLocalAddressOrigin(%q) = %q, want %q", raw, got, want)
		}
	}

	invalid := []string{
		"",
		"auth.example.com",
		"http://auth.example.com",
		"https://auth.example.com/application/o/pulse/",
		"https://auth.example.com?x=1",
		"https://auth.example.com#frag",
		"https://user:pass@auth.example.com",
		"https://*.example.com",
		"https://auth.example.com:0",
		"https://auth.example.com:70000",
		"https://metadata.google.internal",
		"https://metadata.goog.",
		"https://169.254.169.254",
		"https://169.254.170.2",
		"https://[fd00:ec2::254]",
		"https://100.100.100.200",
	}
	for _, raw := range invalid {
		if got, err := ParseLocalAddressOrigin(raw); err == nil {
			t.Errorf("ParseLocalAddressOrigin(%q) = %q, want an error", raw, got)
		}
	}
}

func TestParseLocalAddressOrigins_SkipsInvalidEntries(t *testing.T) {
	set, errs := ParseLocalAddressOrigins("https://auth.example.com, http://plain.example.com\nhttps://idp.internal:9443 https://AUTH.example.com/")
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "must use https://") {
		t.Fatalf("expected one https error, got %v", errs)
	}
	if got := strings.Join(set.Origins(), " "); got != "https://auth.example.com https://idp.internal:9443" {
		t.Fatalf("unexpected origins %q", got)
	}

	empty, errs := ParseLocalAddressOrigins("  ")
	if empty.Len() != 0 || len(errs) != 0 {
		t.Fatalf("expected an empty set without errors, got %d origins and %v", empty.Len(), errs)
	}
}

func mustLocalAddressOrigins(t *testing.T, raw string) LocalAddressOriginSet {
	t.Helper()
	set, errs := ParseLocalAddressOrigins(raw)
	if len(errs) != 0 {
		t.Fatalf("ParseLocalAddressOrigins(%q): %v", raw, errs)
	}
	return set
}

// A trusted origin admits loopback and link-local unicast answers for that
// exact https origin only. Cloud metadata and credential endpoints, link-local
// multicast and every other origin keep the default refusal.
func TestValidateOutboundFetchURL_LocalAddressOrigins(t *testing.T) {
	answer := ""
	opts := RestrictedOutboundHTTPOptions{
		AllowedSchemes:      []string{"http", "https"},
		AllowPrivateIPs:     true,
		LocalAddressOrigins: mustLocalAddressOrigins(t, "https://auth.example.com"),
		ResolveIPAddrs: func(ctx context.Context, host string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP(answer)}}, nil
		},
	}

	cases := []struct {
		url     string
		answer  string
		wantErr string
	}{
		{"https://auth.example.com/application/o/pulse/.well-known/openid-configuration", "169.254.1.1", ""},
		{"https://AUTH.example.com./jwks", "127.0.0.1", ""},
		{"https://auth.example.com:443/token", "::1", ""},
		{"https://auth.example.com/token", "fe80::1", ""},
		{"https://auth.example.com/token", "192.168.1.114", ""},
		// Same host over http, on another port, or another host.
		{"http://auth.example.com/token", "169.254.1.1", "link-local addresses are not allowed"},
		{"https://auth.example.com:8443/token", "169.254.1.1", "link-local addresses are not allowed"},
		{"https://other.example.com/token", "127.0.0.1", "loopback addresses are not allowed"},
		// Never relaxed, even for the trusted origin.
		{"https://auth.example.com/token", "169.254.169.254", "metadata service address is not allowed"},
		{"https://auth.example.com/token", "169.254.170.2", "metadata service address is not allowed"},
		{"https://auth.example.com/token", "fd00:ec2::254", "metadata service address is not allowed"},
		{"https://auth.example.com/token", "64:ff9b::a9fe:a9fe", "metadata service address is not allowed"},
		{"https://auth.example.com/token", "224.0.0.251", "link-local addresses are not allowed"},
		{"https://auth.example.com/token", "0.0.0.0", "unspecified addresses are not allowed"},
	}
	for _, tc := range cases {
		answer = tc.answer
		_, err := ValidateOutboundFetchURL(context.Background(), tc.url, opts)
		if tc.wantErr == "" {
			if err != nil {
				t.Errorf("%s -> %s: unexpected error %v", tc.url, tc.answer, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Errorf("%s -> %s: want error containing %q, got %v", tc.url, tc.answer, tc.wantErr, err)
		}
	}

	// Without the origin set the same request stays refused.
	opts.LocalAddressOrigins = LocalAddressOriginSet{}
	answer = "169.254.1.1"
	if _, err := ValidateOutboundFetchURL(context.Background(), "https://auth.example.com/", opts); err == nil ||
		!strings.Contains(err.Error(), "link-local addresses are not allowed") {
		t.Fatalf("expected the default link-local refusal, got %v", err)
	}
}

// End to end through the restricted client: a TLS service on loopback is
// reached under its trusted origin with certificate verification on, and the
// same service stays unreachable from an untrusted origin or port.
func TestRestrictedOutboundHTTPClient_LocalAddressOriginReachesLoopbackTLS(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "issuer")
	}))
	defer srv.Close()

	serverHost, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatalf("failed to parse test server address: %v", err)
	}
	if serverHost != "127.0.0.1" {
		t.Skipf("test server bound to %s, need an IPv4 loopback listener", serverHost)
	}
	serverTLS := srv.Client().Transport.(*http.Transport).TLSClientConfig

	newClient := func(origins string) *http.Client {
		opts := RestrictedOutboundHTTPOptions{
			AllowedSchemes:  []string{"http", "https"},
			AllowPrivateIPs: true,
			TLSConfig:       &tls.Config{RootCAs: serverTLS.RootCAs},
			ResolveIPAddrs: func(ctx context.Context, host string) ([]net.IPAddr, error) {
				return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
			},
		}
		if origins != "" {
			opts.LocalAddressOrigins = mustLocalAddressOrigins(t, origins)
		}
		return NewRestrictedOutboundHTTPClient(0, opts)
	}

	// httptest's certificate is valid for example.com.
	target := "https://example.com:" + port + "/.well-known/openid-configuration"

	resp, err := newClient("https://example.com:" + port).Get(target)
	if err != nil {
		t.Fatalf("expected the trusted origin to reach loopback, got %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "issuer" {
		t.Fatalf("unexpected response %d %q", resp.StatusCode, body)
	}

	for _, origins := range []string{"", "https://example.com", "https://other.example:" + port} {
		resp, err := newClient(origins).Get(target)
		if resp != nil {
			resp.Body.Close()
		}
		if err == nil || !strings.Contains(err.Error(), "loopback addresses are not allowed") {
			t.Errorf("origins %q: expected loopback refusal, got %v", origins, err)
		}
	}

	// Certificate verification stays on: a trusted origin whose name the
	// certificate does not cover still fails the handshake.
	wrongName := "https://idp.internal:" + port
	resp, err = newClient(wrongName).Get(wrongName + "/")
	if resp != nil {
		resp.Body.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("expected a certificate verification failure, got %v", err)
	}
}

// Regression: the dialer sees only host and port, so it must not relax on a
// trusted host:port for a request the round tripper did not match by full
// origin. A plain-http request to the trusted https origin's host:port whose
// name resolves to both loopback and a public address passes the strict
// round-tripper check on the public answer. It must still never be dialled
// to loopback.
func TestRestrictedOutboundHTTPClient_PlainHTTPToTrustedHostPortNeverDialsLoopback(t *testing.T) {
	var reached atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		_, _ = io.WriteString(w, "loopback-body")
	}))
	defer srv.Close()

	serverHost, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatalf("failed to parse test server address: %v", err)
	}
	if serverHost != "127.0.0.1" {
		t.Skipf("test server bound to %s, need an IPv4 loopback listener", serverHost)
	}

	opts := RestrictedOutboundHTTPOptions{
		AllowedSchemes:      []string{"http", "https"},
		AllowPrivateIPs:     true,
		LocalAddressOrigins: mustLocalAddressOrigins(t, "https://trusted.example:"+port),
		ResolveIPAddrs: func(ctx context.Context, host string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}, {IP: net.ParseIP("203.0.113.10")}}, nil
		},
	}
	client := NewRestrictedOutboundHTTPClient(2*time.Second, opts)

	resp, err := client.Get("http://trusted.example:" + port + "/")
	if resp != nil {
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Fatalf("plain-http request reached a server (%d %q); it must not be dialled to loopback", resp.StatusCode, body)
	}
	if err == nil {
		t.Fatal("expected the plain-http request to fail")
	}
	if n := reached.Load(); n != 0 {
		t.Fatalf("loopback server was reached %d time(s)", n)
	}
}

func TestDialAllowsLocalAddressOrigin_RequiresMatchingRoundTripDecision(t *testing.T) {
	origins := mustLocalAddressOrigins(t, "https://auth.example.com, https://idp.internal:9443, https://xn--bcher-kva.example")
	marked := func(rawURL string) context.Context {
		req, err := http.NewRequest(http.MethodGet, rawURL, nil)
		if err != nil {
			t.Fatalf("NewRequest(%q): %v", rawURL, err)
		}
		return withLocalAddressOriginDecision(req, origins).Context()
	}

	cases := []struct {
		name       string
		ctx        context.Context
		host, port string
		want       bool
	}{
		{"matched https origin", marked("https://auth.example.com/token"), "auth.example.com", "443", true},
		{"matched with explicit port", marked("https://idp.internal:9443/jwks"), "idp.internal", "9443", true},
		{"no decision in context", context.Background(), "auth.example.com", "443", false},
		{"plain http to trusted host:port", marked("http://auth.example.com:443/"), "auth.example.com", "443", false},
		{"decision for another trusted origin", marked("https://idp.internal:9443/"), "auth.example.com", "443", false},
		{"decision for an untrusted port", marked("https://auth.example.com:8443/"), "auth.example.com", "8443", false},
		{"proxy dial after a matched request", marked("https://auth.example.com/token"), "proxy.example.com", "3128", false},
		// Spellings net/http pools together get the same decision, so a relaxed
		// pooled connection is never reused by a request trust did not match.
		{"explicit default port", marked("https://auth.example.com:443/token"), "auth.example.com", "443", true},
		{"userinfo does not change the origin", marked("https://user@auth.example.com/token"), "auth.example.com", "443", true},
		{"unicode spelling of a punycode origin", marked("https://bücher.example/jwks"), "xn--bcher-kva.example", "443", true},
		{"punycode spelling", marked("https://xn--bcher-kva.example/jwks"), "xn--bcher-kva.example", "443", true},
	}
	for _, tc := range cases {
		if got := dialAllowsLocalAddressOrigin(tc.ctx, origins, tc.host, tc.port); got != tc.want {
			t.Errorf("%s: dialAllowsLocalAddressOrigin = %v, want %v", tc.name, got, tc.want)
		}
	}

	// An untrusted request overwrites a decision inherited through its context.
	inherited := marked("https://auth.example.com/token")
	req, _ := http.NewRequestWithContext(inherited, http.MethodGet, "http://auth.example.com:443/", nil)
	if dialAllowsLocalAddressOrigin(withLocalAddressOriginDecision(req, origins).Context(), origins, "auth.example.com", "443") {
		t.Fatal("an inherited decision relaxed a plain-http dial")
	}
}
