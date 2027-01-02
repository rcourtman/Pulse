package dockeragent

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/rs/zerolog"
)

const plainHTTPTestDigest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// recordedRequests keeps what a registry server saw.
type recordedRequests struct {
	mu   sync.Mutex
	seen []*http.Request
}

func (r *recordedRequests) add(req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seen = append(r.seen, req.Clone(context.Background()))
}

func (r *recordedRequests) all() []*http.Request {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]*http.Request(nil), r.seen...)
}

func plainHTTPChecker(t *testing.T, creds registryCredentialSource, allowed ...string) *RegistryChecker {
	t.Helper()
	checker := NewRegistryChecker(zerolog.Nop())
	checker.credentials = creds
	checker.plainHTTP = plainHTTPRegistriesForConfig(Config{PlainHTTPRegistries: allowed}, zerolog.Nop())
	// The servers are local; keep the host's proxy settings out of the test.
	checker.httpClient.Transport.(*http.Transport).Proxy = nil
	t.Cleanup(checker.httpClient.CloseIdleConnections)
	return checker
}

func newPlainHTTPRegistry(t *testing.T, handler func(host string, w http.ResponseWriter, req *http.Request)) (string, *recordedRequests) {
	t.Helper()
	requests := &recordedRequests{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		requests.add(req)
		handler(req.Host, w, req)
	}))
	t.Cleanup(server.Close)
	return strings.TrimPrefix(server.URL, "http://"), requests
}

func TestPlainHTTPRegistryIsOptIn(t *testing.T) {
	const image = "/team/app:1.0"
	handler := func(_ string, w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != basicAuthValue("user", "saved-secret") {
			w.Header().Set("Www-Authenticate", `Basic realm="registry"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Docker-Content-Digest", plainHTTPTestDigest)
	}

	t.Run("not listed stays on HTTPS and sends nothing", func(t *testing.T) {
		host, requests := newPlainHTTPRegistry(t, handler)
		checker := plainHTTPChecker(t, staticCredentials(host, "user", "saved-secret"), "other.example:5000")
		result := checker.CheckImageUpdate(context.Background(), host+image, "sha256:old", "", "", "")
		if result == nil || result.Error == "" || result.UpdateAvailable {
			t.Fatalf("result = %+v, want a failed check", result)
		}
		if !strings.Contains(result.Error, "http: server gave HTTP response to HTTPS client") ||
			!strings.Contains(result.Error, "--docker-http-registry") {
			t.Fatalf("error = %q, want the cause and the option that allows it", result.Error)
		}
		if strings.Contains(result.Error, "saved-secret") {
			t.Fatal("the check error contains the saved login")
		}
		if seen := requests.all(); len(seen) != 0 {
			t.Fatalf("a registry that was not listed received %d plain HTTP requests", len(seen))
		}
	})

	t.Run("listed uses HTTP with the saved login", func(t *testing.T) {
		host, requests := newPlainHTTPRegistry(t, handler)
		checker := plainHTTPChecker(t, staticCredentials(host, "user", "saved-secret"), host)
		result := checker.CheckImageUpdate(context.Background(), host+image, "sha256:old", "", "", "")
		if result == nil || result.Error != "" || !result.UpdateAvailable || result.LatestDigest != plainHTTPTestDigest {
			t.Fatalf("result = %+v, want an available update", result)
		}
		seen := requests.all()
		if len(seen) != 2 || seen[0].Header.Get("Authorization") != "" {
			t.Fatalf("saw %d requests; want an anonymous one, then the login after the challenge", len(seen))
		}
	})
}

func TestPlainHTTPRegistryResolvesManifestList(t *testing.T) {
	const list = `{"schemaVersion":2,"manifests":[{"digest":"sha256:arm","platform":{"architecture":"arm64","os":"linux"}},{"digest":"sha256:amd","platform":{"architecture":"amd64","os":"linux"}}]}`
	host, _ := newPlainHTTPRegistry(t, func(_ string, w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.oci.image.index.v1+json")
		w.Header().Set("Docker-Content-Digest", plainHTTPTestDigest)
		if req.Method == http.MethodGet {
			_, _ = w.Write([]byte(list))
		}
	})
	resolved, head, err := plainHTTPChecker(t, nil, host).fetchDigest(context.Background(), host, "team/app", "1.0", "amd64", "linux", "")
	if err != nil || resolved != "sha256:amd" || head != plainHTTPTestDigest {
		t.Fatalf("fetchDigest = %q, %q, %v", resolved, head, err)
	}
}

// A registry names its own token endpoint, so a login may go there over HTTP
// only when both hosts are listed.
func TestPlainHTTPTokenEndpointNeedsBothHostsListed(t *testing.T) {
	for _, tt := range []struct {
		name          string
		listTokenHost bool
		wantDigest    bool
	}{
		{name: "token endpoint not listed"},
		{name: "both listed", listTokenHost: true, wantDigest: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tokenHost, tokenRequests := newPlainHTTPRegistry(t, func(_ string, w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"token":"pull-token"}`))
			})
			registry, _ := newPlainHTTPRegistry(t, func(_ string, w http.ResponseWriter, req *http.Request) {
				if req.Header.Get("Authorization") != "Bearer pull-token" {
					w.Header().Set("Www-Authenticate", `Bearer realm="http://`+tokenHost+`/token",service="registry"`)
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				w.Header().Set("Docker-Content-Digest", plainHTTPTestDigest)
			})
			allowed := []string{registry}
			if tt.listTokenHost {
				allowed = append(allowed, tokenHost)
			}
			checker := plainHTTPChecker(t, staticCredentials(registry, "user", "saved-secret"), allowed...)
			digest, _, err := checker.fetchDigest(context.Background(), registry, "team/app", "1.0", "", "", "")
			if tt.wantDigest {
				if err != nil || digest != plainHTTPTestDigest {
					t.Fatalf("fetchDigest = %q, %v", digest, err)
				}
				return
			}
			if err == nil {
				t.Fatal("the check succeeded through a token endpoint that was not listed")
			}
			if seen := tokenRequests.all(); len(seen) != 0 {
				t.Fatalf("a token endpoint that was not listed received %d requests", len(seen))
			}
		})
	}

	// Listing a token host does not let an HTTPS registry send its login there.
	checker := plainHTTPChecker(t, nil, "tokens.example:5000")
	realm := &url.URL{Scheme: "http", Host: "tokens.example:5000"}
	if checker.tokenRealmAllowed("secure.example", realm) {
		t.Fatal("an HTTPS registry may use a plain HTTP token endpoint")
	}
}

func TestRegistryRedirectNeverDowngradesToPlainHTTP(t *testing.T) {
	plainHost, plainRequests := newPlainHTTPRegistry(t, func(_ string, w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Docker-Content-Digest", plainHTTPTestDigest)
	})
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		http.Redirect(w, req, "http://"+plainHost+req.URL.Path, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(secure.Close)
	secureHost := strings.TrimPrefix(secure.URL, "https://")

	// Even a listed target is refused when the request began over HTTPS.
	checker := plainHTTPChecker(t, nil, plainHost)
	checker.httpClient.Transport.(*http.Transport).TLSClientConfig = secure.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	_, _, err := checker.fetchDigest(context.Background(), secureHost, "team/app", "1.0", "", "", "")
	if !errors.Is(err, errRegistryPlainHTTPRedirect) {
		t.Fatalf("error = %v, want the plain HTTP redirect refusal", err)
	}

	// An allowed HTTP registry cannot pass the check to an unlisted HTTP host.
	redirecting, _ := newPlainHTTPRegistry(t, func(_ string, w http.ResponseWriter, req *http.Request) {
		http.Redirect(w, req, "http://"+plainHost+req.URL.Path, http.StatusTemporaryRedirect)
	})
	_, _, err = plainHTTPChecker(t, nil, redirecting).fetchDigest(context.Background(), redirecting, "team/app", "1.0", "", "", "")
	if !errors.Is(err, errRegistryPlainHTTPRedirect) {
		t.Fatalf("error = %v, want the plain HTTP redirect refusal", err)
	}
	if seen := plainRequests.all(); len(seen) != 0 {
		t.Fatalf("the redirect target received %d requests", len(seen))
	}
}

func TestPlainHTTPRegistrySettingAcceptsOnlyExactHosts(t *testing.T) {
	var logs bytes.Buffer
	allowed := plainHTTPRegistriesForConfig(Config{PlainHTTPRegistries: []string{
		" Registry.LAN:5000 ", "registry.lan:5000", "localhost", "10.0.0.5:5000", "[fd00::1]:5000",
		"", "*", "*.lan", "10.0.0.0/8", "http://a.lan", "https://b.lan", "c.lan/team", "user:hidden-secret@d.lan",
		"e.lan:", "f.lan:port", "docker.io", "registry-1.docker.io", "ghcr.io", "license.pulserelay.pro",
	}}, zerolog.New(&logs))

	want := []string{"registry.lan:5000", "localhost", "10.0.0.5:5000", "[fd00::1]:5000"}
	if len(allowed) != len(want) {
		t.Fatalf("allowed = %v, want %v", allowed, want)
	}
	for _, host := range want {
		if !allowed.allows(host) {
			t.Errorf("%s is not allowed", host)
		}
	}
	// A port is part of the name: neither form stands in for the other.
	for _, host := range []string{"registry.lan", "registry.lan:80", "sub.registry.lan:5000", "localhost:5000"} {
		if allowed.allows(host) {
			t.Errorf("%s is allowed without being listed", host)
		}
	}
	if strings.Contains(logs.String(), "hidden-secret") {
		t.Fatal("a rejected setting was written to the log")
	}

	checker := NewRegistryChecker(zerolog.Nop())
	if got := checker.manifestURL("registry.lan:5000", "team/app", "1.0"); got != "https://registry.lan:5000/v2/team/app/manifests/1.0" {
		t.Fatalf("default manifest URL = %q", got)
	}
}
