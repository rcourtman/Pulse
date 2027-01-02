package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	internalauth "github.com/rcourtman/pulse-go-rewrite/pkg/auth"
)

// Signing out sends the browser to the provider's own sign-out page. With more
// than one provider that must be the one the user signed in with: any other
// leaves them signed in at theirs and lands them on a stranger's page.
func TestSecurityStatusNamesTheSignOutPageOfTheSessionsProvider(t *testing.T) {
	useSAMLTestAuthStores(t)
	oidcProvider := func(id string, priority int) config.SSOProvider {
		return config.SSOProvider{ID: id, Name: id, Type: config.SSOProviderTypeOIDC, Enabled: true, Priority: priority, OIDC: &config.OIDCProviderConfig{
			IssuerURL: "https://" + id + ".example.test", ClientID: "pulse", LogoutURL: "https://" + id + ".example.test/logout",
		}}
	}
	sharedIssuer := oidcProvider("tenant", 3)
	sharedIssuer.OIDC.IssuerURL, sharedIssuer.OIDC.ClientID = "https://first.example.test", "other-client"
	const origin = "https://pulse.example.test"
	r, _ := setupTestRouter(t)
	r.config.PublicURL = origin
	r.ssoConfig.Providers = []config.SSOProvider{
		oidcProvider("first", 1), oidcProvider("second", 2), sharedIssuer,
		{ID: "okta", Name: "okta", Type: config.SSOProviderTypeSAML, Enabled: true, SAML: &config.SAMLProviderConfig{IDPSSOURL: "https://okta.example.test/sso"}},
	}
	r.authorizer = internalauth.GetAuthorizer()
	r.mux = http.NewServeMux()
	r.registerAuthSecurityInstallRoutes()

	store := GetSessionStore()
	oidcSession := func(token, issuer, client string) {
		store.CreateOIDCSession(token, time.Hour, "fixture", "192.0.2.10", "sso:oidc:user", &OIDCTokenInfo{Issuer: issuer, ClientID: client})
	}
	oidcSession("first-session", "https://first.example.test", "pulse")
	oidcSession("second-session", "https://second.example.test", "pulse")
	oidcSession("tenant-session", "https://first.example.test", "other-client")
	store.CreateSAMLSessionWithDisplayName("saml-session", time.Hour, "fixture", "192.0.2.10", "sso:saml:user", "user", &SAMLTokenInfo{ProviderID: "okta", NameID: "user"})

	for session, want := range map[string]string{
		"first-session":  "https://first.example.test/logout",
		"second-session": "https://second.example.test/logout",
		"tenant-session": "https://tenant.example.test/logout",
		"saml-session":   "",
	} {
		t.Run(session, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, origin+"/api/security/status", nil)
			req.RemoteAddr = "192.0.2.10:1234"
			req.AddCookie(&http.Cookie{Name: sessionCookieName(true), Value: session})
			rec := httptest.NewRecorder()
			r.mux.ServeHTTP(rec, req)
			var status struct {
				SSOSessionUsername string `json:"ssoSessionUsername"`
				SSOLogoutURL       string `json:"ssoLogoutURL"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
				t.Fatal(err)
			}
			if status.SSOSessionUsername == "" {
				t.Fatalf("no SSO session recognised: %s", rec.Body.String())
			}
			if status.SSOLogoutURL != want {
				t.Errorf("sign-out page is %q, want %q", status.SSOLogoutURL, want)
			}
		})
	}
}
