package api

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	"github.com/rs/zerolog/log"
)

var allowLoopbackSSOFetch bool

const maxSSOFileSize = 4 << 20

// ssoTrustedOriginsEnv names the exact https identity provider origins that
// may be reached on a loopback or link-local address, such as a same-host
// provider behind rootless Podman's pasta gateway (169.254.1.1). It is host
// configuration only: no API or UI setting can widen the SSO boundary, and
// cloud metadata and credential endpoints stay refused for every origin.
const ssoTrustedOriginsEnv = "PULSE_SSO_TRUSTED_ORIGINS"

var ssoTrustedOriginsCache struct {
	sync.Mutex
	loaded bool
	raw    string
	hosted bool
	set    securityutil.LocalAddressOriginSet
}

// ssoTrustedOrigins parses PULSE_SSO_TRUSTED_ORIGINS, logging once per value.
// Invalid entries are ignored rather than widening anything, and Pulse Cloud
// tenants (PULSE_HOSTED_MODE) keep the default boundary.
func ssoTrustedOrigins() securityutil.LocalAddressOriginSet {
	raw := strings.TrimSpace(os.Getenv(ssoTrustedOriginsEnv))
	hosted := hostedModeEnabledFromEnv()

	cache := &ssoTrustedOriginsCache
	cache.Lock()
	defer cache.Unlock()
	if cache.loaded && cache.raw == raw && cache.hosted == hosted {
		return cache.set
	}
	cache.loaded, cache.raw, cache.hosted = true, raw, hosted
	cache.set = securityutil.LocalAddressOriginSet{}
	if raw == "" {
		return cache.set
	}
	if hosted {
		log.Warn().Str("env", ssoTrustedOriginsEnv).
			Msg("Ignoring SSO trusted origins in hosted mode; identity provider fetches keep the default outbound boundary")
		return cache.set
	}

	set, errs := securityutil.ParseLocalAddressOrigins(raw)
	for _, err := range errs {
		log.Warn().Err(err).Str("env", ssoTrustedOriginsEnv).Msg("Ignoring invalid SSO trusted origin")
	}
	if set.Len() > 0 {
		log.Info().Str("env", ssoTrustedOriginsEnv).Strs("origins", set.Origins()).
			Msg("SSO requests to these origins may use loopback and link-local addresses")
	}
	cache.set = set
	return set
}

func ssoOutboundHTTPOptions(tlsConfig *tls.Config) securityutil.RestrictedOutboundHTTPOptions {
	return securityutil.RestrictedOutboundHTTPOptions{
		AllowedSchemes:      []string{"http", "https"},
		AllowPrivateIPs:     true,
		AllowLoopback:       allowLoopbackSSOFetch,
		LocalAddressOrigins: ssoTrustedOrigins(),
		TLSConfig:           tlsConfig,
	}
}

func validateSSOFetchURL(ctx context.Context, rawURL string) (*url.URL, error) {
	return securityutil.ValidateOutboundFetchURL(ctx, rawURL, ssoOutboundHTTPOptions(nil))
}

func newSSOHTTPClient(timeout time.Duration, tlsConfig *tls.Config) *http.Client {
	return securityutil.NewRestrictedOutboundHTTPClient(timeout, ssoOutboundHTTPOptions(tlsConfig))
}

func readSSORegularFile(rawPath string) ([]byte, error) {
	absolute, err := normalizeConfiguredSSOFilePath(rawPath)
	if err != nil {
		return nil, err
	}

	return securityutil.ReadSecureStorageFile(absolute, maxSSOFileSize)
}

// normalizeConfiguredSSOFilePath establishes the privileged operator-config
// boundary for SSO certificate and key files. Request data must never reach it.
func normalizeConfiguredSSOFilePath(rawPath string) (string, error) {
	cleaned := filepath.Clean(strings.TrimSpace(rawPath))
	if cleaned == "" || cleaned == "." {
		return "", errors.New("SSO file path is empty")
	}

	absolute, err := filepath.Abs(cleaned)
	if err != nil {
		return "", fmt.Errorf("resolve SSO file path: %w", err)
	}
	return filepath.Clean(absolute), nil
}
