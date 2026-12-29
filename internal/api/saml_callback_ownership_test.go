package api

import (
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A real SOAP artifact resolution is held at the HTTP boundary. The inner
// Response and Assertion are signed by the fixture IdP, not a verifier hook.
type samlHeldArtifact struct {
	router   *Router
	service  *SAMLService
	idp      *samlManualCertTestIdP
	entered  chan struct{}
	release  func()
	response []byte
	calls    atomic.Int32
	metadata atomic.Value
}

func newSAMLHeldArtifact(t *testing.T, allowIDPInitiated bool) *samlHeldArtifact {
	t.Helper()
	f := &samlHeldArtifact{idp: newSAMLManualCertTestIdP(t), entered: make(chan struct{})}
	release := make(chan struct{})
	var once sync.Once
	f.release = func() { once.Do(func() { close(release) }) }
	// crewjam/saml v0.6.5 sends ArtifactResolve only to an https endpoint and
	// requires the ArtifactResponse to carry the IdP's Issuer (saml-profiles §5.4.2).
	// The metadata stays on plain http, which the SSO fetch boundary allows.
	server := newIPv4TLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/artifact" || req.Method != http.MethodPost {
			http.NotFound(w, req)
			return
		}
		body, err := io.ReadAll(req.Body)
		if err != nil {
			http.Error(w, "fixture body read failed", 400)
			return
		}
		var envelope struct {
			Body struct {
				Resolve struct {
					ID string `xml:"ID,attr"`
				} `xml:"ArtifactResolve"`
			} `xml:"Body"`
		}
		if xml.Unmarshal(body, &envelope) != nil || envelope.Body.Resolve.ID == "" {
			http.Error(w, "fixture requires an actual ArtifactResolve", 400)
			return
		}
		if f.calls.Add(1) == 1 {
			close(f.entered)
			select {
			case <-release:
			case <-req.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "text/xml")
		// crewjam permits an unsigned outer ArtifactResponse only when its
		// embedded Response/Assertion passes the ordinary signature checks.
		_, _ = fmt.Fprintf(w, `<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><samlp:ArtifactResponse xmlns:samlp="urn:oasis:names:tc:SAML:2.0:protocol" xmlns:saml="urn:oasis:names:tc:SAML:2.0:assertion" ID="fixture-artifact-response" InResponseTo="%s" Version="2.0" IssueInstant="%s"><saml:Issuer>%s</saml:Issuer><samlp:Status><samlp:StatusCode Value="urn:oasis:names:tc:SAML:2.0:status:Success"/></samlp:Status>%s</samlp:ArtifactResponse></soap:Body></soap:Envelope>`, envelope.Body.Resolve.ID, time.Now().UTC().Format(time.RFC3339Nano), samlManualCertTestIdPEntityID, f.response)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(f.release)
	metadataServer := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/metadata" {
			http.NotFound(w, req)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		_, _ = io.WriteString(w, f.metadata.Load().(string))
	}))
	t.Cleanup(metadataServer.Close)
	metadata := strings.Replace(f.idp.metadataXML(), "</IDPSSODescriptor>", `<ArtifactResolutionService Binding="urn:oasis:names:tc:SAML:2.0:bindings:SOAP" Location="`+server.URL+`/artifact" index="0"/></IDPSSODescriptor>`, 1)
	f.metadata.Store(metadata)
	useSAMLTestAuthStores(t)
	p := testSAMLProvider(samlACSTestProvider, true)
	p.Name, p.DisplayName = "Synthetic SAML", "Synthetic SAML"
	p.SAML.IDPMetadataURL = metadataServer.URL + "/metadata"
	p.SAML.AllowIDPInitiated = allowIDPInitiated
	f.router = newSAMLRouter(t, p)
	if err := f.router.InitializeSAMLProviders(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.service = f.router.samlManager.GetService(p.ID)
	// Trust the fixture's TLS certificate through the same SSO outbound
	// client production uses, for this SP and any trust refresh.
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	client := newSSOHTTPClient(30*time.Second, &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12})
	f.service.mu.Lock()
	f.service.httpClient = client
	f.service.sp.HTTPClient = client
	f.service.mu.Unlock()
	return f
}

// samlTestArtifact returns a SAML 2.0 type 0x0004 artifact
// (saml-bindings-2.0-os §3.6.4) naming the IdP entityID and the
// ArtifactResolutionService at index 0, with a fresh message handle.
func samlTestArtifact(t *testing.T, entityID string) string {
	t.Helper()
	sourceID := sha1.Sum([]byte(entityID))
	handle := make([]byte, 20)
	if _, err := rand.Read(handle); err != nil {
		t.Fatal(err)
	}
	artifact := append([]byte{0x00, 0x04, 0x00, 0x00}, sourceID[:]...)
	return base64.StdEncoding.EncodeToString(append(artifact, handle...))
}

func (f *samlHeldArtifact) start(t *testing.T, requestID, token string) (*httptest.ResponseRecorder, <-chan struct{}) {
	t.Helper()
	f.response = f.idp.responseXML(t, f.service, requestID)
	form := url.Values{"SAMLart": {samlTestArtifact(t, samlManualCertTestIdPEntityID)}, "RelayState": {"/untrusted-return"}}
	req := httptest.NewRequest("POST", "/api/saml/okta/acs", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if token != "" {
		req.AddCookie(&http.Cookie{Name: cookieNameSAMLLogin, Value: token})
	}
	// Real browser bindings precede the synthetic IdP round trip. Direct
	// handler delivery models the existing same-origin repost, not a CSRF bypass.
	rec, done := httptest.NewRecorder(), make(chan struct{})
	go func() { defer close(done); f.router.handleSAMLACS(rec, req) }()
	t.Cleanup(func() { f.release(); awaitOIDCInitialization(t, done) })
	awaitOIDCInitialization(t, f.entered)
	return rec, done
}

func TestSAMLCallbackArtifactKeepsManagementAvailable(t *testing.T) {
	f := newSAMLHeldArtifact(t, false)
	id, token := startSAMLTestLogin(t, f.router, "", "/alerts?tab=history")
	rec, done := f.start(t, id, token)
	before := samlLoginRequests(f.service)
	management := make(chan struct{})
	var updateErr error
	go func() {
		defer close(management)
		updateErr = f.router.samlManager.SetPublicURL("https://current.example.test/pulse")
	}()
	awaitOIDCInitialization(t, management)
	if updateErr != nil {
		t.Fatal(updateErr)
	}
	// A pending rebind must not monopolize the manager and prevent an
	// independent browser/provider or an explicit withdrawal from proceeding.
	other := testSAMLProvider("independent", true)
	if err := f.router.samlManager.InitializeProvider(t.Context(), other.ID, other.SAML); err != nil {
		t.Fatal(err)
	}
	if f.router.samlManager.GetService(other.ID) == nil {
		t.Fatal("independent service unavailable during artifact resolution")
	}
	f.router.samlManager.RemoveProvider(other.ID)
	if f.router.samlManager.GetService(other.ID) != nil {
		t.Fatal("withdrawal did not finish while artifact resolution was held")
	}
	f.release()
	awaitOIDCInitialization(t, done)
	assertSAMLLoginRefused(t, rec, "verifier rebound during artifact resolution")
	if !reflect.DeepEqual(before, samlLoginRequests(f.service)) || f.calls.Load() != 1 {
		t.Fatal("stale verification spent a browser request or repeated resolution")
	}
	if f.service.GetSPEntityID() != "https://current.example.test/pulse/saml/okta" {
		t.Fatal("stale completion replaced the current public URL")
	}
}

func TestSAMLCallbackArtifactCurrentVerifierStillCompletesOnce(t *testing.T) {
	f := newSAMLHeldArtifact(t, false)
	id, token := startSAMLTestLogin(t, f.router, "", "/alerts?tab=history")
	rec, done := f.start(t, id, token)
	f.release()
	awaitOIDCInitialization(t, done)
	assertSAMLLoginSucceeded(t, rec, "/alerts?saml=success&tab=history", "current signed artifact")
	if len(samlLoginRequests(f.service)) != 0 || f.calls.Load() != 1 {
		t.Fatal("verified callback did not spend exactly its original request")
	}
	form := url.Values{"SAMLResponse": {base64.StdEncoding.EncodeToString(f.response)}}
	assertSAMLLoginRefused(t, postSAMLTestACS(f.router, form, token), "spent artifact response replay")
}

func TestSAMLCallbackArtifactTrustRefreshFencesVerification(t *testing.T) {
	for _, allowIDPInitiated := range []bool{false, true} {
		t.Run(fmt.Sprintf("idp-initiated=%v", allowIDPInitiated), func(t *testing.T) {
			f := newSAMLHeldArtifact(t, allowIDPInitiated)
			id, token := startSAMLTestLogin(t, f.router, "", "/alerts")
			if allowIDPInitiated {
				id = ""
			}
			rec, done := f.start(t, id, token)
			before := samlLoginRequests(f.service)
			currentIDP := newSAMLManualCertTestIdP(t)
			f.metadata.Store(currentIDP.metadataXML())
			refresh := make(chan struct{})
			var refreshErr error
			go func() { defer close(refresh); refreshErr = f.service.RefreshMetadata(t.Context()) }()
			awaitOIDCInitialization(t, refresh)
			if refreshErr != nil {
				t.Fatal(refreshErr)
			}
			f.release()
			awaitOIDCInitialization(t, done)
			assertSAMLLoginRefused(t, rec, "trust replaced during artifact resolution")
			if !reflect.DeepEqual(before, samlLoginRequests(f.service)) {
				t.Fatal("trust replacement spent a request from the old verification")
			}
			// Current trust still works. SP-initiated binding and IDP-initiated
			// opt-in retain their existing separate rules.
			freshID, freshToken := startSAMLTestLogin(t, f.router, token, "/alerts")
			if allowIDPInitiated {
				freshID = ""
			}
			form := url.Values{"SAMLResponse": {base64.StdEncoding.EncodeToString(currentIDP.responseXML(t, f.service, freshID))}, "RelayState": {"/alerts"}}
			assertSAMLLoginSucceeded(t, postSAMLTestACS(f.router, form, freshToken), "/alerts?saml=success", "current trust after rejected old completion")
		})
	}
}

func TestSAMLCallbackArtifactSignedFailuresKeepBindings(t *testing.T) {
	for _, failure := range []string{"signature", "expired", "wrong-browser"} {
		t.Run(failure, func(t *testing.T) {
			f := newSAMLHeldArtifact(t, false)
			id, token := startSAMLTestLogin(t, f.router, "", "/alerts")
			before := samlLoginRequests(f.service)
			if failure == "wrong-browser" {
				_, otherToken := startSAMLTestLogin(t, f.router, "", "/infrastructure")
				token = otherToken
				before = samlLoginRequests(f.service)
			}
			rec, done := f.start(t, id, token)
			if failure == "signature" {
				// Replace only after HTTP is held; release synchronizes the read.
				f.response = newSAMLManualCertTestIdP(t).responseXML(t, f.service, id)
			}
			if failure == "expired" {
				f.service.authnRequests.mu.Lock()
				entry := f.service.authnRequests.entries[id]
				entry.expiresAt = time.Now().Add(-time.Minute)
				f.service.authnRequests.entries[id] = entry
				f.service.authnRequests.mu.Unlock()
			}
			f.release()
			awaitOIDCInitialization(t, done)
			assertSAMLLoginRefused(t, rec, failure)
			if failure == "expired" {
				delete(before, id) // Expired own requests are spent, never revived.
			}
			if !reflect.DeepEqual(before, samlLoginRequests(f.service)) {
				t.Fatal("failed signature/browser changed another pending binding")
			}
		})
	}
}
