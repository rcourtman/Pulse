package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

// Someone can start a sign-in with their own account and send the last link to
// another person. That person's browser must not finish it, and the browser that
// started it still can.
func TestOIDCCallbackBelongsToTheBrowserThatStartedIt(t *testing.T) {
	r, _, _ := newOIDCLoginRequestFixture(t, true)
	login, _ := oidcLoginRequest(t, r, http.MethodGet, "/api/oidc/bounded-login/login?returnTo=/alerts", http.NoBody)
	require.Equal(t, http.StatusFound, login.Code)
	cookies := login.Result().Cookies()
	require.Len(t, cookies, 1)
	require.Equal(t, cookieNameOIDCLoginSecure, cookies[0].Name)
	require.True(t, cookies[0].HttpOnly)
	require.True(t, cookies[0].Secure)
	require.Equal(t, http.SameSiteLaxMode, cookies[0].SameSite)

	authorization, err := url.Parse(login.Header().Get("Location"))
	require.NoError(t, err)
	target := "https://pulse.example.test/api/oidc/bounded-login/callback?code=synthetic&state=" + url.QueryEscape(authorization.Query().Get("state"))
	const refused = "/?oidc=error&oidc_error=invalid_state"

	require.Equal(t, refused, doOIDCCallback(t, r, target).Header().Get("Location"), "no login cookie")
	other, _ := oidcLoginRequest(t, r, http.MethodGet, "/api/oidc/bounded-login/login", http.NoBody)
	require.Equal(t, refused, doOIDCCallback(t, r, target, other).Header().Get("Location"), "another browser's cookie")
	require.NotEqual(t, refused, doOIDCCallback(t, r, target, login).Header().Get("Location"), "the owner's login was spent")
}

func TestOIDCLoginStartsOnTheCallbackAddress(t *testing.T) {
	for _, tc := range []struct{ name, request, callback, want string }{
		{"same address", "https://pulse.example.test/api/oidc/p/login", "https://pulse.example.test/api/oidc/p/callback", ""},
		{"LAN name", "http://pulse.lan:7655/api/oidc/p/login", "https://pulse.example.test/base/api/oidc/p/callback", "https://pulse.example.test/base/api/oidc/p/login?callbackOrigin=1&returnTo=%2Falerts"},
		{"legacy callback", "http://pulse.lan:7655/api/oidc/p/login", "https://pulse.example.test/api/oidc/callback", "https://pulse.example.test/api/oidc/p/login?callbackOrigin=1&returnTo=%2Falerts"},
		{"already moved, address hidden by a proxy", "http://10.0.0.5:7655/api/oidc/p/login?callbackOrigin=1", "https://pulse.example.test/api/oidc/p/callback", ""},
		{"callback elsewhere", "http://pulse.lan:7655/api/oidc/p/login", "https://pulse.example.test/custom", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, oidcLoginOnCallbackOrigin(httptest.NewRequest(http.MethodGet, tc.request, nil), "p", tc.callback, "/alerts"))
		})
	}
}
