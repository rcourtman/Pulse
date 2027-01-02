package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/stretchr/testify/require"
)

func TestUpdateSSOProviderRejectsInvalidLogoutURL(t *testing.T) {
	router, _ := setupTestRouter(t)
	require.NoError(t, router.ssoConfig.AddProvider(config.SSOProvider{
		ID: "corp", Name: "Corp", Type: config.SSOProviderTypeOIDC,
		OIDC: &config.OIDCProviderConfig{IssuerURL: "https://idp.example.com", ClientID: "id", LogoutURL: "https://idp.example.com/logout"},
	}))
	require.NoError(t, router.saveSSOConfig())

	put := func(logoutURL string) *httptest.ResponseRecorder {
		body, err := json.Marshal(map[string]any{
			"name": "Corp", "type": "oidc",
			"oidc": map[string]string{"issuerUrl": "https://idp.example.com", "clientId": "id", "logoutUrl": logoutURL},
		})
		require.NoError(t, err)
		rec := httptest.NewRecorder()
		router.handleSSOProvider(rec, httptest.NewRequest(http.MethodPut, "/api/security/sso/providers/corp", strings.NewReader(string(body))))
		return rec
	}

	rec := put("/logout")
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "Invalid OIDC logout URL")
	for _, valid := range []string{"https://idp.example.com/end?client_id=pulse", "http://idp.lan:8080/logout", ""} {
		rec = put(valid)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	}
}

func TestSecurityStatusSendsOnlyWebLogoutURLs(t *testing.T) {
	for logoutURL, want := range map[string]string{
		"https://id.example.test/end?client_id=pulse": "https://id.example.test/end?client_id=pulse",
		"ftp://id.example.test/logout":                "",
		"":                                            "",
	} {
		t.Run(logoutURL, func(t *testing.T) {
			resetSessionStoreForTests()
			resetSessionTracking()
			t.Cleanup(resetSessionStoreForTests)
			t.Cleanup(resetSessionTracking)

			cfg := newTestConfigWithTokens(t)
			ssoCfg := config.NewSSOConfig()
			require.NoError(t, ssoCfg.AddProvider(config.SSOProvider{
				ID: "corp", Name: "Corp", Type: config.SSOProviderTypeOIDC, Enabled: true,
				OIDC: &config.OIDCProviderConfig{IssuerURL: "https://id.example.test", ClientID: "pulse", LogoutURL: logoutURL},
			}))
			require.NoError(t, config.NewConfigPersistence(cfg.DataPath).SaveSSOConfig(ssoCfg))
			router := newTestRouter(t, cfg, nil, nil, nil, nil, "1.0.0")
			GetSessionStore().CreateOIDCSessionWithDisplayName("logout-url-token", time.Hour, "agent", "127.0.0.1", "sso:oidc:corp:a", "a",
				&OIDCTokenInfo{Issuer: "https://id.example.test", ClientID: "pulse"})

			req := httptest.NewRequest(http.MethodGet, "/api/security/status", nil)
			req.AddCookie(&http.Cookie{Name: cookieNameSession, Value: "logout-url-token"})
			rec := httptest.NewRecorder()
			router.Handler().ServeHTTP(rec, req)
			require.Equal(t, http.StatusOK, rec.Code)
			var status struct {
				User      string `json:"ssoSessionUsername"`
				LogoutURL string `json:"ssoLogoutURL"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &status))
			require.NotEmpty(t, status.User)
			require.Equal(t, want, status.LogoutURL)
		})
	}
}
