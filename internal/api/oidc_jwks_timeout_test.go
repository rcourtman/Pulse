package api

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// go-oidc refreshes JWKS through one shared background request that has no
// deadline of its own. A provider that never answers that request must only
// fail the sign-ins made while it hangs; once the client timeout expires the
// next sign-in has to fetch keys again and succeed.
func TestOIDCServiceRecoversAfterHungJWKSRequest(t *testing.T) {
	t.Parallel()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	const kid = "rotated"
	jwks, err := json.Marshal(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: key.Public(), KeyID: kid, Use: "sig"}}})
	if err != nil {
		t.Fatal(err)
	}

	var jwksRequests atomic.Int32
	release := make(chan struct{})
	server := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			base := "http://" + r.Host
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer": base, "authorization_endpoint": base + "/authorize",
				"token_endpoint": base + "/token", "jwks_uri": base + "/jwks",
				"id_token_signing_alg_values_supported": []string{"RS256"},
			})
		case "/jwks":
			if jwksRequests.Add(1) == 1 {
				// Hold the first key fetch open until the client gives up.
				select {
				case <-r.Context().Done():
				case <-release:
				}
				return
			}
			_, _ = w.Write(jwks)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	// Deferred after Close so it runs first: Close waits for handlers, and a
	// failing run must not leave the hung handler blocking it.
	defer close(release)

	const httpTimeout = 300 * time.Millisecond
	service, err := newOIDCServiceWithHTTPTimeout(t.Context(), &config.OIDCConfig{
		Enabled: true, IssuerURL: server.URL, ClientID: "pulse-client",
		RedirectURL: "http://pulse.invalid/api/oidc/callback", Scopes: []string{"openid"},
	}, httpTimeout)
	if err != nil {
		t.Fatalf("initialize Pulse OIDC: %v", err)
	}
	defer service.Stop()

	token := signOIDCJOSEFixture(t, key, "RS256", kid, map[string]any{
		"iss": server.URL, "aud": "pulse-client", "sub": "pulse user",
		"iat": time.Now().Add(-time.Minute).Unix(), "exp": time.Now().Add(time.Hour).Unix(),
	}, false)

	// Like the callback handler, bound each sign-in's own wait.
	verify := func() (string, error) {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		verified, err := service.verifier.Verify(ctx, token)
		if err != nil {
			return "", err
		}
		return verified.Subject, nil
	}

	if _, err := verify(); err == nil {
		t.Fatal("verified a token while the provider key fetch was hung")
	}

	// The shared refresh is released just after its request fails, so allow a
	// short settle window rather than asserting on the very next call.
	deadline := time.Now().Add(5 * time.Second)
	for {
		subject, err := verify()
		if err == nil {
			if subject != "pulse user" {
				t.Fatalf("verified subject = %q", subject)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("sign-in still failing %v after the hung JWKS request should have timed out (jwks requests=%d): %v",
				5*time.Second, jwksRequests.Load(), err)
		}
		time.Sleep(25 * time.Millisecond)
	}
	if got := jwksRequests.Load(); got < 2 {
		t.Fatalf("jwks requests = %d, want a fresh fetch after the hung one", got)
	}
}
