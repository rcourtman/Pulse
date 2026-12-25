package api

import (
	"net/http"
	"net/url"
	"strings"
)

// The OIDC login cookie binds each login to the browser that started it, the
// way the SAML login cookie does. See cookieNameSAMLLogin for the name prefix.
const (
	cookieNameOIDCLogin       = "pulse_oidc_login"
	cookieNameOIDCLoginSecure = "__Host-pulse_oidc_login"

	// oidcCallbackOriginParam marks a login already moved to the callback's
	// address, so a proxy that hides that address cannot cause a redirect loop.
	oidcCallbackOriginParam = "callbackOrigin"
)

func oidcLoginCookieName(secure bool) string {
	if secure {
		return cookieNameOIDCLoginSecure
	}
	return cookieNameOIDCLogin
}

func readOIDCLoginCookie(req *http.Request) (*http.Cookie, error) {
	if isConnectionSecure(req) {
		return req.Cookie(cookieNameOIDCLoginSecure)
	}
	if cookie, err := req.Cookie(cookieNameOIDCLogin); err == nil {
		return cookie, nil
	}
	return req.Cookie(cookieNameOIDCLoginSecure)
}

// oidcLoginToken returns the login token the browser already holds, so logins
// started in several tabs all stay bound to it, or a new one.
func oidcLoginToken(req *http.Request) (string, error) {
	if cookie, err := readOIDCLoginCookie(req); err == nil && validSAMLLoginToken(cookie.Value) {
		return cookie.Value, nil
	}
	return generateRandomURLString(samlLoginTokenBytes)
}

// oidcLoginBrowserKey returns the binding key of the login token the request
// carries, or "" when it carries none.
func oidcLoginBrowserKey(req *http.Request) string {
	cookie, err := readOIDCLoginCookie(req)
	if err != nil || !validSAMLLoginToken(cookie.Value) {
		return ""
	}
	return sessionHash(cookie.Value)
}

// oidcLoginOnCallbackOrigin returns the same login on the callback's address
// when this request arrived on another one, such as a LAN name while the
// callback uses the public name. It returns "" when the login can start here.
func oidcLoginOnCallbackOrigin(req *http.Request, providerID, callbackURL, returnTo string) string {
	if req.URL.Query().Get(oidcCallbackOriginParam) != "" {
		return ""
	}
	callback, err := url.Parse(callbackURL)
	if err != nil || callback.Host == "" {
		return ""
	}
	current, err := url.Parse(requestOriginBaseURL(req))
	if err != nil || current.Host == "" {
		return ""
	}
	if strings.EqualFold(callback.Scheme, current.Scheme) && strings.EqualFold(callback.Host, current.Host) {
		return ""
	}
	prefix, _, found := strings.Cut(callback.Path, "/api/oidc/")
	if !found {
		return ""
	}
	query := url.Values{oidcCallbackOriginParam: {"1"}}
	if returnTo != "" {
		query.Set("returnTo", returnTo)
	}
	login := url.URL{Scheme: callback.Scheme, Host: callback.Host, Path: prefix + "/api/oidc/" + providerID + "/login", RawQuery: query.Encode()}
	return login.String()
}
