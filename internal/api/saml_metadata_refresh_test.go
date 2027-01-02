package api

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// An IdP that replaces its signing certificate publishes the new one at its
// metadata URL. Sign-in must follow it without a restart of Pulse.
func TestSAMLLoginFollowsIdPCertificateRotation(t *testing.T) {
	old, rotated := newSAMLManualCertTestIdP(t), newSAMLManualCertTestIdP(t)
	router, _ := newSAMLACSTestRouter(t, old, false)
	var published atomic.Value // the metadata served; empty while the IdP is down
	published.Store(old.metadataXML())
	var fetches atomic.Int32
	srv := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches.Add(1)
		if body := published.Load().(string); body != "" {
			_, _ = w.Write([]byte(body))
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	t.Setenv("PULSE_SSO_TRUSTED_ORIGINS", srv.URL)
	cfg := &config.SAMLProviderConfig{IDPMetadataURL: srv.URL}
	service, err := NewSAMLService(context.Background(), samlACSTestProvider, cfg, "https://pulse.example.com")
	if err != nil {
		t.Fatal(err)
	}
	router.ssoConfig.Providers[0].SAML = cfg
	router.samlManager.services[samlACSTestProvider] = service

	signIn := func(idp *samlManualCertTestIdP) bool {
		t.Helper()
		requestID, token := startSAMLTestLogin(t, router, "", "/alerts")
		form := url.Values{"SAMLResponse": {base64.StdEncoding.EncodeToString(idp.responseXML(t, service, requestID))}}
		return deliverSAMLTestResponse(t, router, form, token).Header().Get("Location") == "/alerts?saml=success"
	}
	age := func(by time.Duration) {
		service.mu.Lock()
		service.lastRefresh = service.lastRefresh.Add(-by)
		service.mu.Unlock()
		service.refreshMu.Lock()
		service.lastRefreshTry = service.lastRefreshTry.Add(-by)
		service.refreshMu.Unlock()
	}

	if !signIn(old) {
		t.Fatal("sign-in with the first certificate was refused")
	}
	if got := fetches.Load(); got != 1 {
		t.Fatalf("metadata fetched %d times for a fresh login, want 1", got)
	}

	published.Store("")
	age(2 * time.Hour)
	if !signIn(old) {
		t.Fatal("sign-in was refused while the metadata URL did not answer")
	}

	published.Store(rotated.metadataXML())
	if signIn(rotated) {
		t.Fatal("a certificate Pulse has not loaded was accepted")
	}
	age(2 * time.Minute)
	if !signIn(rotated) {
		t.Fatal("sign-in was still refused after the certificate changed")
	}
	before := fetches.Load()
	if !signIn(rotated) || fetches.Load() != before {
		t.Fatal("metadata was fetched again right after a refresh")
	}
}
