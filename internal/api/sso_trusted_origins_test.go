package api

import (
	"context"
	"net"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
)

// PULSE_SSO_TRUSTED_ORIGINS lets the configured same-host identity provider
// origin use a link-local or loopback address (#5803) without widening any
// other SSO destination, and never in hosted mode.
func TestSSOOutboundHTTPOptions_TrustedOrigins(t *testing.T) {
	validate := func(opts securityutil.RestrictedOutboundHTTPOptions, rawURL string) error {
		opts.ResolveIPAddrs = func(ctx context.Context, host string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP("169.254.1.1")}}, nil
		}
		_, err := securityutil.ValidateOutboundFetchURL(context.Background(), rawURL, opts)
		return err
	}
	const discovery = "https://auth.example.com/application/o/pulse/.well-known/openid-configuration"

	t.Setenv("PULSE_HOSTED_MODE", "")
	t.Setenv(ssoTrustedOriginsEnv, "")
	if err := validate(ssoOutboundHTTPOptions(nil), discovery); err == nil ||
		!strings.Contains(err.Error(), "link-local addresses are not allowed") {
		t.Fatalf("expected the default link-local refusal, got %v", err)
	}

	t.Setenv(ssoTrustedOriginsEnv, "https://auth.example.com, http://insecure.example.com, https://auth.example.com/application/o/pulse/")
	opts := ssoOutboundHTTPOptions(nil)
	if got := strings.Join(opts.LocalAddressOrigins.Origins(), " "); got != "https://auth.example.com" {
		t.Fatalf("expected only the valid origin, got %q", got)
	}
	if err := validate(opts, discovery); err != nil {
		t.Fatalf("expected the trusted origin to reach the pasta gateway, got %v", err)
	}
	if err := validate(opts, "https://other.example.com/"); err == nil {
		t.Fatal("expected another origin to stay refused")
	}
	if _, err := securityutil.ValidateOutboundFetchURL(context.Background(), "https://169.254.169.254/latest/meta-data/", opts); err == nil ||
		!strings.Contains(err.Error(), "metadata service address is not allowed") {
		t.Fatalf("expected metadata to stay refused, got %v", err)
	}

	t.Setenv("PULSE_HOSTED_MODE", "true")
	if got := ssoOutboundHTTPOptions(nil).LocalAddressOrigins.Len(); got != 0 {
		t.Fatalf("expected hosted mode to ignore trusted origins, got %d", got)
	}
	if err := validate(ssoOutboundHTTPOptions(nil), discovery); err == nil {
		t.Fatal("expected hosted mode to keep the link-local refusal")
	}
}
