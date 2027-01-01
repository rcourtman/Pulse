package dockeragent

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/rs/zerolog"
)

// maxRegistryRedirects matches net/http's default redirect limit, which a
// custom CheckRedirect replaces.
const maxRegistryRedirects = 10

var errRegistryPlainHTTPRedirect = errors.New("registry redirected to plain HTTP, which this agent does not allow for it")

// plainHTTPRegistries holds the registries, as lowercase host or host:port,
// that the operator allowed update checks to contact over plain HTTP. Every
// other registry is HTTPS only: a failed HTTPS request never becomes an HTTP
// one, because the retry could send a saved login in clear text.
type plainHTTPRegistries map[string]struct{}

func (p plainHTTPRegistries) allows(host string) bool {
	_, ok := p[strings.ToLower(host)]
	return ok
}

// plainHTTPRegistriesForConfig reads the operator's local list. An entry that
// does not name exactly one registry is ignored with a warning, which leaves
// that registry on HTTPS instead of stopping the agent or widening the list.
func plainHTTPRegistriesForConfig(cfg Config, logger zerolog.Logger) plainHTTPRegistries {
	allowed := make(plainHTTPRegistries, len(cfg.PlainHTTPRegistries))
	names := make([]string, 0, len(cfg.PlainHTTPRegistries))
	for _, entry := range cfg.PlainHTTPRegistries {
		host, err := parsePlainHTTPRegistry(entry)
		if err != nil {
			logger.Warn().Err(err).Msg("Ignoring a plain HTTP registry setting; update checks for it keep using HTTPS")
			continue
		}
		if allowed.allows(host) {
			continue
		}
		allowed[host] = struct{}{}
		names = append(names, host)
	}
	if len(names) > 0 {
		logger.Warn().Strs("registries", names).
			Msg("Image update checks use plain HTTP for these registries, including any saved login for them")
	}
	return allowed
}

// parsePlainHTTPRegistry accepts one registry written as it appears in an
// image reference. Errors never repeat the entry, which could hold a login.
func parsePlainHTTPRegistry(entry string) (string, error) {
	host := strings.ToLower(strings.TrimSpace(entry))
	if host == "" || strings.ContainsAny(host, "/@*?#%\\, \t\r\n") {
		return "", errors.New("write the registry as host or host:port, without a scheme, path, login or wildcard")
	}
	parsed, err := url.Parse("http://" + host)
	if err != nil || parsed.Host != host || parsed.Hostname() == "" || strings.HasSuffix(host, ":") {
		return "", errors.New("the registry is not a valid host or host:port")
	}
	// These registries have fixed HTTPS token endpoints and no HTTP service.
	if isDockerHubRegistry(host) || host == "ghcr.io" || host == proBrokerRegistry {
		return "", fmt.Errorf("%s is only available over HTTPS", host)
	}
	return host, nil
}

// manifestURL addresses a tag's manifest, over HTTPS unless the operator
// allowed plain HTTP for this registry.
func (r *RegistryChecker) manifestURL(registry, repository, tag string) string {
	scheme := "https"
	if r.plainHTTP.allows(registry) {
		scheme = "http"
	}
	return fmt.Sprintf("%s://%s/v2/%s/manifests/%s", scheme, registry, repository, tag)
}

// tokenRealmAllowed reports whether a pull token for registry may be requested
// from realm. A registry chooses its own realm, so a plain HTTP realm needs
// the operator to have allowed both: the registry whose login would be sent,
// and the host that would receive it.
func (r *RegistryChecker) tokenRealmAllowed(registry string, realm *url.URL) bool {
	switch realm.Scheme {
	case "https":
		return true
	case "http":
		return r.plainHTTP.allows(registry) && r.plainHTTP.allows(realm.Host)
	default:
		return false
	}
}

// checkRedirect keeps a redirect from doing what the settings do not allow. A
// request that began over HTTPS stays on HTTPS, and one that began over HTTP
// may only reach other registries allowed over HTTP.
func (r *RegistryChecker) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRegistryRedirects {
		return fmt.Errorf("stopped after %d redirects", maxRegistryRedirects)
	}
	if req.URL.Scheme == "https" {
		return nil
	}
	for _, earlier := range via {
		if earlier.URL.Scheme == "https" {
			return errRegistryPlainHTTPRedirect
		}
	}
	if !r.plainHTTP.allows(req.URL.Host) {
		return errRegistryPlainHTTPRedirect
	}
	return nil
}
