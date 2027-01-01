package api

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crewjam/saml"
	jose "github.com/go-jose/go-jose/v4"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	internalauth "github.com/rcourtman/pulse-go-rewrite/pkg/auth"
)

const (
	gapSSOOrigin  = "https://pulse.example.com"
	gapSSOSubject = "synthetic-subject"
)

var gapSSOSigningKeys = sync.OnceValues(func() ([2]*rsa.PrivateKey, error) {
	var keys [2]*rsa.PrivateKey
	for i := range keys {
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			return keys, err
		}
		keys[i] = key
	}
	return keys, nil
})

// gapSSOManager gives the test its own role store, kept in the returned
// directory so a restart can be simulated by opening it again.
func gapSSOManager(t *testing.T) (*internalauth.FileManager, string) {
	t.Helper()
	useSAMLTestAuthStores(t)
	dir := t.TempDir()
	manager, err := internalauth.NewFileManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	previous := internalauth.GetManager()
	internalauth.SetManager(manager)
	t.Cleanup(func() { internalauth.SetManager(previous) })
	return manager, dir
}

func gapSSORouter(t *testing.T) *Router {
	t.Helper()
	r, _ := setupTestRouter(t)
	r.config.PublicURL = gapSSOOrigin
	return r
}

// gapSSOManage sends one provider change through the management handlers.
func gapSSOManage(t *testing.T, r *Router, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(method, "/api/security/sso/providers"+path, bytes.NewReader(data))
	rec := httptest.NewRecorder()
	if path == "" {
		r.handleSSOProviders(rec, req)
	} else {
		r.handleSSOProvider(rec, req)
	}
	return rec
}

func gapSSOMustManage(t *testing.T, r *Router, method, path string, body any) {
	t.Helper()
	if rec := gapSSOManage(t, r, method, path, body); rec.Code >= 300 {
		t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body.String())
	}
}

// gapSSOSession returns the live session a response signed the browser into,
// or nil when it did not sign anyone in.
func gapSSOSession(rec *httptest.ResponseRecorder) *SessionData {
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == sessionCookieName(true) && cookie.Value != "" {
			return GetSessionStore().GetSession(cookie.Value)
		}
	}
	return nil
}

func gapSSORoles(user string) []string {
	assignment, _ := internalauth.GetManager().GetUserAssignment(user)
	return assignment.RoleIDs
}

// gapSSOOutcome reads the result code the callback reports to the sign-in page.
func gapSSOOutcome(t *testing.T, protocol string, rec *httptest.ResponseRecorder) string {
	t.Helper()
	location, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if location.Host != "" {
		t.Fatalf("callback sent the browser to another site: %q", location)
	}
	if code := location.Query().Get(protocol + "_error"); code != "" {
		return code
	}
	return location.Query().Get(protocol)
}

type gapOIDCIdP struct {
	server        *httptest.Server
	authorization url.Values
	claims        map[string]any
	forged        bool
}

func newGapOIDCIdP(t *testing.T) *gapOIDCIdP {
	t.Helper()
	keys, err := gapSSOSigningKeys()
	if err != nil {
		t.Fatal(err)
	}
	jwks, err := json.Marshal(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: keys[0].Public(), KeyID: "gap", Use: "sig", Algorithm: "RS256"}}})
	if err != nil {
		t.Fatal(err)
	}
	idp := &gapOIDCIdP{}
	idp.server = newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		base := "http://" + req.Host
		switch req.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]any{"issuer": base, "authorization_endpoint": base + "/authorize", "token_endpoint": base + "/token", "jwks_uri": base + "/jwks", "id_token_signing_alg_values_supported": []string{"RS256"}})
		case "/jwks":
			_, _ = w.Write(jwks)
		case "/token":
			claims := map[string]any{"iss": base, "aud": idp.authorization.Get("client_id"), "sub": gapSSOSubject, "nonce": idp.authorization.Get("nonce"), "iat": time.Now().Add(-time.Minute).Unix(), "exp": time.Now().Add(time.Hour).Unix()}
			maps.Copy(claims, idp.claims)
			signer := keys[0]
			if idp.forged {
				signer = keys[1]
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "synthetic-access", "id_token": signOIDCJOSEFixture(t, signer, "RS256", "gap", claims, false), "token_type": "Bearer", "expires_in": 3600})
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(idp.server.Close)
	return idp
}

func (idp *gapOIDCIdP) provider(id string) config.SSOProvider {
	p := newRecoveryTestProvider(id, true, "")
	p.OIDC.IssuerURL = idp.server.URL
	p.GroupsClaim = "groups"
	return p
}

// signIn completes one sign-in in a new browser as the user claims describes.
func (idp *gapOIDCIdP) signIn(t *testing.T, r *Router, providerID string, claims map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	login := httptest.NewRecorder()
	r.handleSSOOIDCLogin(login, httptest.NewRequest(http.MethodGet, gapSSOOrigin+"/api/oidc/"+providerID+"/login?returnTo=/alerts", nil))
	authURL, err := url.Parse(login.Header().Get("Location"))
	if err != nil || authURL.Query().Get("state") == "" {
		t.Fatalf("login did not start: %d %q %v", login.Code, login.Header().Get("Location"), err)
	}
	idp.authorization, idp.claims = authURL.Query(), claims
	return doOIDCCallback(t, r, gapSSOOrigin+"/api/oidc/"+providerID+"/callback?code=synthetic-code&state="+url.QueryEscape(authURL.Query().Get("state")), login)
}

func gapSAMLProvider(idp *samlManualCertTestIdP) config.SSOProvider {
	return config.SSOProvider{
		ID: samlACSTestProvider, Name: "Synthetic SAML", Type: config.SSOProviderTypeSAML, Enabled: true,
		SAML: &config.SAMLProviderConfig{IDPMetadataXML: idp.metadataXML(), UsernameAttr: "name", EmailAttr: "mail", GroupsAttr: "groups"},
	}
}

// gapSAMLSignIn completes one sign-in in a new browser as a user whose signed
// assertion carries attrs.
func gapSAMLSignIn(t *testing.T, r *Router, idp *samlManualCertTestIdP, attrs map[string][]string) *httptest.ResponseRecorder {
	t.Helper()
	login := httptest.NewRecorder()
	r.handleSAMLLogin(login, httptest.NewRequest(http.MethodGet, gapSSOOrigin+"/api/saml/okta/login?returnTo=/alerts", nil))
	requestID := samlTestAuthnRequestID(t, login.Header().Get("Location"))
	response := idp.signedResponseXML(t, r.samlManager.GetService(samlACSTestProvider), requestID, gapSSOSubject, func(a *saml.Assertion) {
		var statement saml.AttributeStatement
		for name, values := range attrs {
			attribute := saml.Attribute{Name: name}
			for _, value := range values {
				attribute.Values = append(attribute.Values, saml.AttributeValue{Value: value})
			}
			statement.Attributes = append(statement.Attributes, attribute)
		}
		a.AttributeStatements = []saml.AttributeStatement{statement}
	})
	req := httptest.NewRequest(http.MethodPost, gapSSOOrigin+"/api/saml/okta/acs", strings.NewReader(url.Values{"SAMLResponse": {base64.StdEncoding.EncodeToString(response)}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	addLoginCookies(req, login)
	rec := httptest.NewRecorder()
	r.handleSAMLACS(rec, req)
	return rec
}

// An ID token proves a sign-in only if this provider signed it, for this Pulse
// client, for this very login, and it is still valid. A token taken from
// another login or another application must not let its bearer in.
func TestSSOOIDCSignInRefusesTokensNotIssuedForThisLogin(t *testing.T) {
	gapSSOManager(t)
	idp := newGapOIDCIdP(t)
	r := gapSSORouter(t)
	gapSSOMustManage(t, r, http.MethodPost, "", idp.provider("corp"))
	t.Cleanup(func() { r.oidcManager.RemoveService("corp") })

	for _, tc := range []struct {
		name   string
		claims map[string]any
		forged bool
		want   string
	}{
		{name: "issued for this login", want: "success"},
		{name: "issued for another login", claims: map[string]any{"nonce": "nonce-of-another-login"}, want: "nonce_mismatch"},
		{name: "names no login", claims: map[string]any{"nonce": nil}, want: "nonce_mismatch"},
		{name: "issued to another application", claims: map[string]any{"aud": "another-client"}, want: "audience_mismatch"},
		{name: "expired", claims: map[string]any{"exp": time.Now().Add(-time.Hour).Unix()}, want: "token_expired"},
		{name: "another issuer", claims: map[string]any{"iss": "https://other-idp.example.test"}, want: "issuer_mismatch"},
		{name: "signed by someone else", forged: true, want: "invalid_id_token"},
		{name: "names no account", claims: map[string]any{"sub": ""}, want: "missing_subject"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idp.forged = tc.forged
			rec := idp.signIn(t, r, "corp", tc.claims)
			if got := gapSSOOutcome(t, "oidc", rec); got != tc.want {
				t.Errorf("sign-in reported %q, want %q", got, tc.want)
			}
			if signedIn := gapSSOSession(rec) != nil; signedIn != (tc.want == "success") {
				t.Errorf("signed in = %v", signedIn)
			}
		})
	}
}

// Every configured restriction must hold: matching one list does not excuse
// failing another, and a user the provider says nothing about is not let in.
// Both protocols share the rules an administrator sees on the same form.
func TestSSOSignInEnforcesEveryConfiguredRestriction(t *testing.T) {
	type user struct {
		email  string
		groups []string
	}
	groups := func(p *config.SSOProvider) { p.AllowedGroups = []string{"pulse-users"} }
	domains := func(p *config.SSOProvider) { p.AllowedDomains = []string{"corp.example.test"} }
	emails := func(p *config.SSOProvider) { p.AllowedEmails = []string{"alice@corp.example.test"} }
	all := func(p *config.SSOProvider) { groups(p); domains(p); emails(p) }
	alice := user{"alice@corp.example.test", []string{"staff", "pulse-users"}}
	cases := []struct {
		name     string
		restrict func(*config.SSOProvider)
		user     user
		want     string
	}{
		{"meets every restriction", all, alice, "success"},
		{"right email, wrong group", all, user{alice.email, []string{"staff"}}, "group_restricted"},
		{"right group and domain, unlisted email", all, user{"bob@corp.example.test", alice.groups}, "email_restricted"},
		{"in no group", groups, user{email: alice.email}, "group_restricted"},
		{"other domain", domains, user{"alice@elsewhere.example.test", alice.groups}, "domain_restricted"},
		{"lookalike subdomain", domains, user{"alice@corp.example.test.attacker.test", alice.groups}, "domain_restricted"},
		{"no address, domain list", domains, user{groups: alice.groups}, "domain_restricted"},
		{"unlisted email", emails, user{"bob@corp.example.test", alice.groups}, "email_restricted"},
		{"no address, email list", emails, user{groups: alice.groups}, "email_restricted"},
	}
	check := func(t *testing.T, protocol, want string, rec *httptest.ResponseRecorder) {
		t.Helper()
		if got := gapSSOOutcome(t, protocol, rec); got != want {
			t.Errorf("sign-in reported %q, want %q", got, want)
		}
		if signedIn := gapSSOSession(rec) != nil; signedIn != (want == "success") {
			t.Errorf("signed in = %v", signedIn)
		}
	}

	t.Run("oidc", func(t *testing.T) {
		gapSSOManager(t)
		idp := newGapOIDCIdP(t)
		r := gapSSORouter(t)
		gapSSOMustManage(t, r, http.MethodPost, "", idp.provider("corp"))
		t.Cleanup(func() { r.oidcManager.RemoveService("corp") })
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				p := idp.provider("corp")
				tc.restrict(&p)
				gapSSOMustManage(t, r, http.MethodPut, "/corp", p)
				claims := map[string]any{"preferred_username": "alice"}
				if tc.user.email != "" {
					claims["email"] = tc.user.email
				}
				if tc.user.groups != nil {
					claims["groups"] = tc.user.groups
				}
				check(t, "oidc", tc.want, idp.signIn(t, r, "corp", claims))
			})
		}
	})
	t.Run("saml", func(t *testing.T) {
		gapSSOManager(t)
		idp := newSAMLManualCertTestIdP(t)
		r := gapSSORouter(t)
		gapSSOMustManage(t, r, http.MethodPost, "", gapSAMLProvider(idp))
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				p := gapSAMLProvider(idp)
				tc.restrict(&p)
				gapSSOMustManage(t, r, http.MethodPut, "/okta", p)
				attrs := map[string][]string{"name": {"alice"}}
				if tc.user.email != "" {
					attrs["mail"] = []string{tc.user.email}
				}
				if tc.user.groups != nil {
					attrs["groups"] = tc.user.groups
				}
				check(t, "saml", tc.want, gapSAMLSignIn(t, r, idp, attrs))
			})
		}
	})
}

// Taking someone out of the administrators group at the identity provider must
// take the role away at their next sign-in, and keep it away after a restart.
// Once groups are mapped to roles they alone decide, so a role added by hand
// in Pulse goes the same way.
func TestSSOSignInWithdrawsRolesOfGroupsTheUserLeft(t *testing.T) {
	mappings := map[string]string{"admins": internalauth.RoleAdmin, "staff": internalauth.RoleViewer}
	run := func(t *testing.T, signIn func(t *testing.T, groups []string) *httptest.ResponseRecorder, dir string) {
		t.Helper()
		var user string
		for _, step := range []struct {
			groups, roles []string
			addedByHand   string
		}{
			{groups: []string{"admins", "staff"}, roles: []string{internalauth.RoleAdmin, internalauth.RoleViewer}},
			{groups: []string{"staff"}, roles: []string{internalauth.RoleViewer}},
			{groups: []string{"unmapped"}},
			{groups: []string{"admins"}, roles: []string{internalauth.RoleAdmin}},
			{groups: nil},
			{groups: []string{"unmapped"}, addedByHand: internalauth.RoleAdmin},
		} {
			if step.addedByHand != "" {
				if err := internalauth.GetManager().UpdateUserRoles(user, []string{step.addedByHand}); err != nil {
					t.Fatal(err)
				}
			}
			session := gapSSOSession(signIn(t, step.groups))
			if session == nil {
				t.Fatalf("groups %v: not signed in", step.groups)
			}
			if user != "" && session.Username != user {
				t.Fatalf("the same account signed in as %q, then %q", user, session.Username)
			}
			user = session.Username
			restarted, err := internalauth.NewFileManager(dir)
			if err != nil {
				t.Fatal(err)
			}
			saved, _ := restarted.GetUserAssignment(user)
			for when, got := range map[string][]string{"now": gapSSORoles(user), "after a restart": saved.RoleIDs} {
				if got = slices.Sorted(slices.Values(got)); !slices.Equal(got, slices.Sorted(slices.Values(step.roles))) {
					t.Fatalf("groups %v give roles %v %s, want %v", step.groups, got, when, step.roles)
				}
			}
		}
	}
	t.Run("oidc", func(t *testing.T) {
		_, dir := gapSSOManager(t)
		idp := newGapOIDCIdP(t)
		r := gapSSORouter(t)
		p := idp.provider("corp")
		p.GroupRoleMappings = mappings
		gapSSOMustManage(t, r, http.MethodPost, "", p)
		t.Cleanup(func() { r.oidcManager.RemoveService("corp") })
		run(t, func(t *testing.T, groups []string) *httptest.ResponseRecorder {
			claims := map[string]any{"preferred_username": "alice"}
			if groups != nil {
				claims["groups"] = groups
			}
			return idp.signIn(t, r, "corp", claims)
		}, dir)
	})
	t.Run("saml", func(t *testing.T) {
		_, dir := gapSSOManager(t)
		idp := newSAMLManualCertTestIdP(t)
		r := gapSSORouter(t)
		p := gapSAMLProvider(idp)
		p.GroupRoleMappings = mappings
		gapSSOMustManage(t, r, http.MethodPost, "", p)
		run(t, func(t *testing.T, groups []string) *httptest.ResponseRecorder {
			attrs := map[string][]string{"name": {"alice"}}
			if groups != nil {
				attrs["groups"] = groups
			}
			return gapSAMLSignIn(t, r, idp, attrs)
		}, dir)
	})
}

// Roles belong to accounts of the provider they were given under. When an
// administrator points an existing entry at another provider, or deletes it and
// reuses its ID, whoever holds the same subject there is somebody else. The
// roles here predate issuer tracking, so only the edit itself can record it.
func TestSSORepointedProviderDoesNotInheritSavedRoles(t *testing.T) {
	oldSAML, newSAML := newSAMLManualCertTestIdP(t), newSAMLManualCertTestIdP(t)
	for _, protocol := range []config.SSOProviderType{config.SSOProviderTypeOIDC, config.SSOProviderTypeSAML} {
		for _, change := range []string{"unchanged", "edited", "recreated"} {
			t.Run(string(protocol)+"/"+change, func(t *testing.T) {
				manager, _ := gapSSOManager(t)
				r := gapSSORouter(t)
				var before, after config.SSOProvider
				var signIn func() *httptest.ResponseRecorder
				if protocol == config.SSOProviderTypeOIDC {
					oldIdP, newIdP := newGapOIDCIdP(t), newGapOIDCIdP(t)
					before, after = oldIdP.provider("corp"), newIdP.provider("corp")
					current := newIdP
					if change == "unchanged" {
						current = oldIdP
					}
					signIn = func() *httptest.ResponseRecorder { return current.signIn(t, r, "corp", nil) }
					t.Cleanup(func() { r.oidcManager.RemoveService("corp") })
				} else {
					oldIdP, newIdP := oldSAML, newSAML
					const entityID = "https://new-idp.example.com/metadata"
					entityURL, err := url.Parse(entityID)
					if err != nil {
						t.Fatal(err)
					}
					newIdP.idp.MetadataURL = *entityURL
					before, after = gapSAMLProvider(oldIdP), gapSAMLProvider(newIdP)
					after.SAML.IDPMetadataXML = strings.ReplaceAll(after.SAML.IDPMetadataXML, samlManualCertTestIdPEntityID, entityID)
					current := newIdP
					if change == "unchanged" {
						current = oldIdP
					}
					signIn = func() *httptest.ResponseRecorder { return gapSAMLSignIn(t, r, current, nil) }
				}
				principal, err := stableSSOPrincipal(protocol, before.ID, gapSSOSubject)
				if err != nil {
					t.Fatal(err)
				}
				if err := manager.UpdateUserRoles(principal, []string{internalauth.RoleAdmin}); err != nil {
					t.Fatal(err)
				}
				gapSSOMustManage(t, r, http.MethodPost, "", before)
				switch change {
				case "edited":
					gapSSOMustManage(t, r, http.MethodPut, "/"+before.ID, after)
				case "recreated":
					gapSSOMustManage(t, r, http.MethodDelete, "/"+before.ID, nil)
					gapSSOMustManage(t, r, http.MethodPost, "", after)
				}
				session := gapSSOSession(signIn())
				if session == nil {
					t.Fatal("not signed in")
				}
				if admin := slices.Contains(gapSSORoles(session.Username), internalauth.RoleAdmin); admin != (change == "unchanged") {
					t.Fatalf("%q is an administrator = %v", session.Username, admin)
				}
			})
		}
	}
}

// Switching a provider off must close its sign-in at once, even though its
// service was already running and users were signing in through it.
func TestSSODisabledProviderStopsNewSignIns(t *testing.T) {
	oidcIdP, samlIdP := newGapOIDCIdP(t), newSAMLManualCertTestIdP(t)
	for _, tc := range []struct {
		protocol string
		provider config.SSOProvider
		signIn   func(*testing.T, *Router) *httptest.ResponseRecorder
		handler  func(*Router) http.HandlerFunc
	}{
		{"oidc", oidcIdP.provider("corp"), func(t *testing.T, r *Router) *httptest.ResponseRecorder { return oidcIdP.signIn(t, r, "corp", nil) }, func(r *Router) http.HandlerFunc { return r.handleSSOOIDCLogin }},
		{"saml", gapSAMLProvider(samlIdP), func(t *testing.T, r *Router) *httptest.ResponseRecorder { return gapSAMLSignIn(t, r, samlIdP, nil) }, func(r *Router) http.HandlerFunc { return r.handleSAMLLogin }},
	} {
		t.Run(tc.protocol, func(t *testing.T) {
			gapSSOManager(t)
			r := gapSSORouter(t)
			t.Cleanup(func() { r.oidcManager.RemoveService("corp") })
			start := func(method string) *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				tc.handler(r)(rec, httptest.NewRequest(method, gapSSOOrigin+"/api/"+tc.protocol+"/"+tc.provider.ID+"/login", nil))
				return rec
			}
			gapSSOMustManage(t, r, http.MethodPost, "", tc.provider)
			if gapSSOSession(tc.signIn(t, r)) == nil {
				t.Fatal("enabled provider did not sign the user in")
			}
			disabled := tc.provider
			disabled.Enabled = false
			gapSSOMustManage(t, r, http.MethodPut, "/"+disabled.ID, disabled)
			for _, method := range []string{http.MethodGet, http.MethodPost} {
				rec := start(method)
				if location := rec.Header().Get("Location"); strings.Contains(location, "://") || strings.Contains(rec.Body.String(), "authorizationUrl") {
					t.Errorf("%s still started a sign-in: %q %s", method, location, rec.Body.String())
				}
				if cookies := rec.Result().Cookies(); len(cookies) != 0 {
					t.Errorf("%s left login cookies %v", method, cookies)
				}
			}
			gapSSOMustManage(t, r, http.MethodPut, "/"+tc.provider.ID, tc.provider)
			if gapSSOSession(tc.signIn(t, r)) == nil {
				t.Error("enabling the provider again did not restore sign-in")
			}
		})
	}
}

// The provider list and the answers to a create or edit are shown in the
// browser. None of them may carry the client secret or the signing key.
func TestSSOManagementAnswersNeverContainCredentials(t *testing.T) {
	const secret, key = "client-secret-canary", "signing-key-canary"
	for _, p := range []config.SSOProvider{
		{ID: "corp", Name: "Corp", Type: config.SSOProviderTypeOIDC, OIDC: &config.OIDCProviderConfig{IssuerURL: "https://idp.example.test", ClientID: "pulse", ClientSecret: secret}},
		{ID: "corp", Name: "Corp", Type: config.SSOProviderTypeSAML, SAML: &config.SAMLProviderConfig{IDPSSOURL: "https://idp.example.test/sso", SPCertificate: "public", SPPrivateKey: key}},
	} {
		t.Run(string(p.Type), func(t *testing.T) {
			r := gapSSORouter(t)
			for _, call := range []struct{ method, path string }{{http.MethodPost, ""}, {http.MethodGet, ""}, {http.MethodGet, "/corp"}, {http.MethodPut, "/corp"}} {
				rec := gapSSOManage(t, r, call.method, call.path, p)
				if rec.Code >= 300 || !strings.Contains(rec.Body.String(), `"id":"corp"`) {
					t.Fatalf("%s %q: %d %s", call.method, call.path, rec.Code, rec.Body.String())
				}
				if body := rec.Body.String(); strings.Contains(body, secret) || strings.Contains(body, key) {
					t.Errorf("%s %q returned a credential: %s", call.method, call.path, body)
				}
			}
			saved, err := r.persistence.LoadSSOConfig()
			if err != nil {
				t.Fatal(err)
			}
			stored := saved.GetProvider("corp")
			if (stored.OIDC == nil || stored.OIDC.ClientSecret != secret) && (stored.SAML == nil || stored.SAML.SPPrivateKey != key) {
				t.Error("the credential was not saved")
			}
		})
	}
}

// When a change cannot be written, the administrator is told and nothing
// changes: a provider that was not saved offers no sign-in, and one that could
// not be deleted keeps working, now and after a restart.
func TestSSOUnsavedProviderChangesTakeNoEffect(t *testing.T) {
	gapSSOManager(t)
	idp := newGapOIDCIdP(t)
	r := gapSSORouter(t)
	gapSSOMustManage(t, r, http.MethodPost, "", idp.provider("kept"))
	t.Cleanup(func() { r.oidcManager.RemoveService("kept") })

	r.persistence.SetFileSystem(failingWriteFileSystem{})
	if rec := gapSSOManage(t, r, http.MethodPost, "", idp.provider("unsaved")); rec.Code < 500 {
		t.Errorf("failed create reported %d", rec.Code)
	}
	if rec := gapSSOManage(t, r, http.MethodDelete, "/kept", nil); rec.Code < 500 {
		t.Errorf("failed delete reported %d", rec.Code)
	}

	login := httptest.NewRecorder()
	r.handleSSOOIDCLogin(login, httptest.NewRequest(http.MethodPost, gapSSOOrigin+"/api/oidc/unsaved/login", nil))
	if login.Code != http.StatusNotFound {
		t.Errorf("a provider that was not saved answered a sign-in with %d", login.Code)
	}
	if gapSSOSession(idp.signIn(t, r, "kept", nil)) == nil {
		t.Error("a provider that could not be deleted stopped signing users in")
	}
	saved, err := r.persistence.LoadSSOConfig()
	if err != nil {
		t.Fatal(err)
	}
	if saved.GetProvider("kept") == nil || saved.GetProvider("unsaved") != nil {
		t.Errorf("saved providers are %+v", saved.Providers)
	}
}
