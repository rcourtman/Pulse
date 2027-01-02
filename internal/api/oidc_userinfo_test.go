package api

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	internalauth "github.com/rcourtman/pulse-go-rewrite/pkg/auth"
)

const (
	userInfoTestAccessToken = "synthetic-userinfo-access"
	userInfoTestSubject     = "synthetic-subject"
	userInfoTestSuccess     = "/alerts?oidc=success"
)

type userInfoLogin struct {
	idClaims map[string]any
	// userInfo answers the userinfo endpoint. Nil leaves the endpoint out of
	// the discovery document.
	userInfo http.HandlerFunc
	// userInfoURL replaces the advertised endpoint.
	userInfoURL string
	configure   func(*config.SSOProvider)
	// seed prepares saved roles before the sign-in.
	seed func(internalauth.Manager)
}

type userInfoLoginResult struct {
	location string
	roles    []string
	identity internalauth.UserIdentityMetadata
	calls    int32
	logs     string
	issuer   string
}

type userInfoIdentityRecorder struct {
	internalauth.Manager
	identity internalauth.UserIdentityMetadata
}

func (m *userInfoIdentityRecorder) UpsertUserIdentity(_ string, identity internalauth.UserIdentityMetadata) error {
	m.identity = identity
	return nil
}

// signInWithUserInfo completes one sign-in through the real login and callback
// handlers against a guest-local provider. All identities and keys are synthetic.
func signInWithUserInfo(t *testing.T, key *rsa.PrivateKey, in userInfoLogin) userInfoLoginResult {
	t.Helper()
	resetPersistentAuthStoresForTests()
	t.Cleanup(resetPersistentAuthStoresForTests)
	InitPersistentAuthStores(t.TempDir())
	manager, err := internalauth.NewFileManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	recorder := &userInfoIdentityRecorder{Manager: manager}
	previousManager := internalauth.GetManager()
	internalauth.SetManager(recorder)
	t.Cleanup(func() { internalauth.SetManager(previousManager) })
	if in.seed != nil {
		in.seed(manager)
	}

	jwks, err := json.Marshal(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: key.Public(), KeyID: "synthetic-userinfo", Use: "sig", Algorithm: "RS256"}}})
	if err != nil {
		t.Fatal(err)
	}
	var authorization url.Values
	var calls atomic.Int32
	idp := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		base := "http://" + req.Host
		switch req.URL.Path {
		case "/.well-known/openid-configuration":
			discovery := map[string]any{"issuer": base, "authorization_endpoint": base + "/authorize", "token_endpoint": base + "/token", "jwks_uri": base + "/jwks", "id_token_signing_alg_values_supported": []string{"RS256"}}
			if in.userInfoURL != "" {
				discovery["userinfo_endpoint"] = in.userInfoURL
			} else if in.userInfo != nil {
				discovery["userinfo_endpoint"] = base + "/userinfo"
			}
			_ = json.NewEncoder(w).Encode(discovery)
		case "/jwks":
			_, _ = w.Write(jwks)
		case "/token":
			claims := map[string]any{"iss": base, "aud": authorization.Get("client_id"), "sub": userInfoTestSubject, "nonce": authorization.Get("nonce"), "iat": time.Now().Add(-time.Minute).Unix(), "exp": time.Now().Add(time.Hour).Unix()}
			for name, value := range in.idClaims {
				claims[name] = value
			}
			signed := signOIDCJOSEFixture(t, key, "RS256", "synthetic-userinfo", claims, false)
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": userInfoTestAccessToken, "id_token": signed, "token_type": "Bearer", "expires_in": 3600})
		case "/userinfo":
			calls.Add(1)
			if got := req.Header.Get("Authorization"); got != "Bearer "+userInfoTestAccessToken {
				http.Error(w, "missing access token", http.StatusUnauthorized)
				return
			}
			in.userInfo(w, req)
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(idp.Close)

	r, _ := setupTestRouter(t)
	r.config.PublicURL = "https://pulse.example.test"
	p := newRecoveryTestProvider("userinfo", true, "")
	p.OIDC.IssuerURL = idp.URL
	p.GroupsClaim = "groups"
	p.GroupRoleMappings = map[string]string{"admins": internalauth.RoleAdmin, "staff": internalauth.RoleViewer}
	if in.configure != nil {
		in.configure(&p)
	}
	if err := r.ssoConfig.AddProvider(p); err != nil {
		t.Fatal(err)
	}
	if err := r.saveSSOConfig(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.oidcManager.RemoveService(p.ID) })

	login := httptest.NewRecorder()
	r.handleSSOOIDCLogin(login, httptest.NewRequest("GET", "https://pulse.example.test/api/oidc/"+p.ID+"/login?returnTo=/alerts", nil))
	authURL, err := url.Parse(login.Header().Get("Location"))
	if err != nil || authURL.Query().Get("state") == "" {
		t.Fatalf("native login failed: %d %v", login.Code, err)
	}
	authorization = authURL.Query()

	logs := captureTestLogs(t)
	target := "https://pulse.example.test/api/oidc/" + p.ID + "/callback?code=synthetic-code&state=" + url.QueryEscape(authorization.Get("state"))
	location := doOIDCCallback(t, r, target, login).Header().Get("Location")

	principal, err := stableSSOPrincipal(config.SSOProviderTypeOIDC, p.ID, userInfoTestSubject)
	if err != nil {
		t.Fatal(err)
	}
	assignment, _ := manager.GetUserAssignment(principal)
	return userInfoLoginResult{location: location, roles: assignment.RoleIDs, identity: recorder.identity, calls: calls.Load(), logs: logs.String(), issuer: idp.URL}
}

func userInfoJSON(claims map[string]any) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(claims) }
}

func userInfoTestKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// Many providers put only the subject in the ID token and send the profile,
// email and group claims from the userinfo endpoint (OIDC Core 5.4).
func TestSSOOIDCCallbackReadsClaimsMissingFromIDToken(t *testing.T) {
	key := userInfoTestKey(t)
	admin, viewer := []string{internalauth.RoleAdmin}, []string{internalauth.RoleViewer}
	full := map[string]any{"preferred_username": "alice", "email": "alice@corp.example.test", "groups": []string{"staff"}}
	without := func(name string) map[string]any {
		claims := map[string]any{}
		for key, value := range full {
			if key != name {
				claims[key] = value
			}
		}
		return claims
	}
	with := func(base map[string]any, name string, value any) map[string]any {
		claims := map[string]any{name: value}
		for key, existing := range base {
			if key != name {
				claims[key] = existing
			}
		}
		return claims
	}
	answer := func(claims map[string]any) http.HandlerFunc {
		return userInfoJSON(with(claims, "sub", userInfoTestSubject))
	}
	adminAnswer := answer(map[string]any{"preferred_username": "from-userinfo", "email": "userinfo@corp.example.test", "email_verified": true, "groups": []string{"admins"}})
	domains := func(p *config.SSOProvider) { p.AllowedDomains = []string{"corp.example.test"} }
	refused := func(code string) string { return "/alerts?oidc=error&oidc_error=" + code }

	for _, tc := range []struct {
		name  string
		login userInfoLogin
		want  string
		roles []string
		calls int32
		user  string
		email string
	}{
		{"complete ID token", userInfoLogin{idClaims: full, userInfo: adminAnswer}, userInfoTestSuccess, viewer, 0, "alice", "alice@corp.example.test"},
		{"groups only at userinfo", userInfoLogin{idClaims: without("groups"), userInfo: adminAnswer}, userInfoTestSuccess, admin, 1, "alice", "alice@corp.example.test"},
		{"allowed group only at userinfo", userInfoLogin{idClaims: without("groups"), userInfo: adminAnswer, configure: func(p *config.SSOProvider) { p.AllowedGroups = []string{"admins"} }}, userInfoTestSuccess, admin, 1, "alice", "alice@corp.example.test"},
		{"group at userinfo is not allowed", userInfoLogin{idClaims: without("groups"), userInfo: adminAnswer, configure: func(p *config.SSOProvider) { p.AllowedGroups = []string{"staff"} }}, refused("group_restricted"), nil, 1, "", ""},
		{"every claim only at userinfo", userInfoLogin{userInfo: adminAnswer, configure: domains}, userInfoTestSuccess, admin, 1, "from-userinfo", "userinfo@corp.example.test"},
		{"email only at userinfo", userInfoLogin{idClaims: without("email"), userInfo: adminAnswer, configure: domains}, userInfoTestSuccess, viewer, 1, "alice", "userinfo@corp.example.test"},
		{"custom claim names", userInfoLogin{idClaims: full, userInfo: answer(map[string]any{"login": "bob", "mail": "bob@corp.example.test", "roles": "admins"}), configure: func(p *config.SSOProvider) {
			p.OIDC.UsernameClaim, p.OIDC.EmailClaim, p.GroupsClaim = "login", "mail", "roles"
		}}, userInfoTestSuccess, admin, 1, "bob", "bob@corp.example.test"},
		{"empty groups in the ID token stay empty", userInfoLogin{idClaims: with(full, "groups", []string{}), userInfo: adminAnswer}, userInfoTestSuccess, nil, 0, "alice", "alice@corp.example.test"},
		{"empty groups stay empty when another claim is fetched", userInfoLogin{idClaims: with(without("email"), "groups", []string{}), userInfo: adminAnswer}, userInfoTestSuccess, nil, 1, "alice", "userinfo@corp.example.test"},
		{"null groups in the ID token stay empty", userInfoLogin{idClaims: with(full, "groups", nil), userInfo: adminAnswer}, userInfoTestSuccess, nil, 0, "alice", "alice@corp.example.test"},
		{"no groups claim configured", userInfoLogin{idClaims: without("groups"), userInfo: adminAnswer, configure: func(p *config.SSOProvider) { p.GroupsClaim = "" }}, userInfoTestSuccess, nil, 0, "alice", "alice@corp.example.test"},
		{"no userinfo endpoint", userInfoLogin{idClaims: without("groups")}, userInfoTestSuccess, nil, 0, "alice", "alice@corp.example.test"},
		{"userinfo has no groups either", userInfoLogin{idClaims: without("groups"), userInfo: answer(nil)}, userInfoTestSuccess, nil, 1, "alice", "alice@corp.example.test"},
		{"unverified email at userinfo", userInfoLogin{userInfo: answer(map[string]any{"email": "mallory@corp.example.test", "email_verified": false}), configure: domains}, refused("email_unverified"), nil, 1, "", ""},
		{"unverified email at userinfo as text", userInfoLogin{userInfo: answer(map[string]any{"email": "mallory@corp.example.test", "email_verified": "false"}), configure: domains}, refused("email_unverified"), nil, 1, "", ""},
		{"ID token flag does not vouch for a userinfo email", userInfoLogin{idClaims: map[string]any{"email_verified": true}, userInfo: answer(map[string]any{"email": "mallory@corp.example.test", "email_verified": false}), configure: domains}, refused("email_unverified"), nil, 1, "", ""},
		{"ID token says unverified and userinfo is silent", userInfoLogin{idClaims: map[string]any{"email_verified": false}, userInfo: answer(map[string]any{"email": "mallory@corp.example.test"}), configure: domains}, refused("email_unverified"), nil, 1, "", ""},
		{"userinfo flag does not vouch for an ID token email", userInfoLogin{idClaims: map[string]any{"email": "mallory@corp.example.test", "email_verified": false}, userInfo: adminAnswer, configure: domains}, refused("email_unverified"), nil, 1, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := signInWithUserInfo(t, key, tc.login)
			if got.location != tc.want || got.calls != tc.calls || !slices.Equal(got.roles, tc.roles) {
				t.Fatalf("location %q roles %v userinfo calls %d, want %q %v %d\n%s", got.location, got.roles, got.calls, tc.want, tc.roles, tc.calls, got.logs)
			}
			if got.identity.DisplayName != tc.user || got.identity.Email != tc.email {
				t.Fatalf("signed in as %q %q, want %q %q", got.identity.DisplayName, got.identity.Email, tc.user, tc.email)
			}
		})
	}
}

// An unusable userinfo answer must leave the sign-in exactly where the ID
// token alone puts it, and must not put tokens or personal details in the log.
func TestSSOOIDCCallbackIgnoresUnusableUserInfo(t *testing.T) {
	key, otherKey := userInfoTestKey(t), userInfoTestKey(t)
	const private = "private-person@corp.example.test"
	claims := func(changes map[string]any) map[string]any {
		out := map[string]any{"sub": userInfoTestSubject, "groups": []string{"admins"}, "email": private}
		for name, value := range changes {
			if value == nil {
				delete(out, name)
			} else {
				out[name] = value
			}
		}
		return out
	}
	signed := func(signer *rsa.PrivateKey, badSig bool, changes map[string]any) http.HandlerFunc {
		return func(w http.ResponseWriter, req *http.Request) {
			all := claims(map[string]any{"iss": "http://" + req.Host, "aud": "pulse-client"})
			for name, value := range changes {
				all[name] = value
			}
			w.Header().Set("Content-Type", "application/jwt; charset=utf-8")
			fmt.Fprint(w, signOIDCJOSEFixture(t, signer, "RS256", "synthetic-userinfo", all, badSig))
		}
	}
	var leaked atomic.Int32
	elsewhere := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		leaked.Add(1)
		_ = json.NewEncoder(w).Encode(claims(nil))
	}))
	t.Cleanup(elsewhere.Close)

	for _, tc := range []struct {
		name  string
		login userInfoLogin
	}{
		{"another subject", userInfoLogin{userInfo: userInfoJSON(claims(map[string]any{"sub": "someone-else"}))}},
		{"no subject", userInfoLogin{userInfo: userInfoJSON(claims(map[string]any{"sub": nil}))}},
		{"subject is not text", userInfoLogin{userInfo: userInfoJSON(claims(map[string]any{"sub": []string{userInfoTestSubject}}))}},
		{"server error", userInfoLogin{userInfo: func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(claims(nil))
		}}},
		{"token echoed in a refusal", userInfoLogin{userInfo: func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "bad token "+userInfoTestAccessToken+" for "+private, http.StatusUnauthorized)
		}}},
		{"not JSON", userInfoLogin{userInfo: func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, private) }}},
		{"JSON null", userInfoLogin{userInfo: func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "null") }}},
		{"oversized", userInfoLogin{userInfo: func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(claims(map[string]any{"picture": strings.Repeat("x", oidcUserInfoMaxBytes)}))
		}}},
		{"cut short", userInfoLogin{userInfo: func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "5000")
			_ = json.NewEncoder(w).Encode(claims(nil))
		}}},
		{"redirect to another origin", userInfoLogin{userInfo: func(w http.ResponseWriter, req *http.Request) {
			http.Redirect(w, req, elsewhere.URL+"/userinfo", http.StatusFound)
		}}},
		{"blocked metadata address", userInfoLogin{userInfoURL: "http://169.254.169.254/userinfo"}},
		{"not an HTTP address", userInfoLogin{userInfoURL: "file:///etc/passwd"}},
		{"signed by another key", userInfoLogin{userInfo: signed(otherKey, false, nil)}},
		{"damaged signature", userInfoLogin{userInfo: signed(key, true, nil)}},
		{"signed for another client", userInfoLogin{userInfo: signed(key, false, map[string]any{"aud": "another-client"})}},
		{"signed by another issuer", userInfoLogin{userInfo: signed(key, false, map[string]any{"iss": "https://other.example.test"})}},
		{"signed for another subject", userInfoLogin{userInfo: signed(key, false, map[string]any{"sub": "someone-else"})}},
		{"JSON labelled as signed", userInfoLogin{userInfo: func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/jwt")
			_ = json.NewEncoder(w).Encode(claims(nil))
		}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.login.idClaims = map[string]any{"preferred_username": "alice"}
			got := signInWithUserInfo(t, key, tc.login)
			if got.location != userInfoTestSuccess || len(got.roles) != 0 || got.identity.Email != "" || got.identity.DisplayName != "alice" {
				t.Fatalf("location %q roles %v identity %+v, want the ID token's result", got.location, got.roles, got.identity)
			}
			if !strings.Contains(got.logs, `"level":"warn"`) || !strings.Contains(got.logs, "userinfo") {
				t.Fatalf("no userinfo warning logged:\n%s", got.logs)
			}
			for _, secret := range []string{userInfoTestAccessToken, private, "someone-else"} {
				if strings.Contains(got.logs, secret) {
					t.Fatalf("log contains %q:\n%s", secret, got.logs)
				}
			}

		})
		t.Run(tc.name+", group required", func(t *testing.T) {
			tc.login.idClaims = map[string]any{"preferred_username": "alice"}
			tc.login.configure = func(p *config.SSOProvider) { p.AllowedGroups = []string{"admins"} }
			if got := signInWithUserInfo(t, key, tc.login); got.location != "/alerts?oidc=error&oidc_error=group_restricted" {
				t.Fatalf("restricted sign-in redirected to %q", got.location)
			}
		})
	}
	if leaked.Load() != 0 {
		t.Fatal("a cross-origin redirect was followed with the access token")
	}
}

func TestSSOOIDCCallbackAcceptsSignedUserInfo(t *testing.T) {
	key := userInfoTestKey(t)
	got := signInWithUserInfo(t, key, userInfoLogin{userInfo: func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/jwt")
		fmt.Fprint(w, signOIDCJOSEFixture(t, key, "RS256", "synthetic-userinfo", map[string]any{"iss": "http://" + req.Host, "aud": "pulse-client", "sub": userInfoTestSubject, "groups": []string{"admins"}}, false))
	}})
	if got.location != userInfoTestSuccess || !slices.Equal(got.roles, []string{internalauth.RoleAdmin}) {
		t.Fatalf("location %q roles %v\n%s", got.location, got.roles, got.logs)
	}
}

func TestSSOOIDCCallbackDoesNotWaitForSlowUserInfo(t *testing.T) {
	productTimeout := oidcUserInfoTimeout
	if productTimeout != 5*time.Second {
		t.Fatalf("sign-in waits %s for userinfo, want 5s", productTimeout)
	}
	oidcUserInfoTimeout = 250 * time.Millisecond
	t.Cleanup(func() { oidcUserInfoTimeout = productTimeout })
	key := userInfoTestKey(t)
	for name, handler := range map[string]http.HandlerFunc{
		"no answer": func(_ http.ResponseWriter, req *http.Request) { <-req.Context().Done() },
		"stalled body": func(w http.ResponseWriter, req *http.Request) {
			fmt.Fprint(w, `{"sub":"`+userInfoTestSubject+`","groups":["admins"]`)
			w.(http.Flusher).Flush()
			<-req.Context().Done()
		},
	} {
		t.Run(name, func(t *testing.T) {
			started := time.Now()
			got := signInWithUserInfo(t, key, userInfoLogin{userInfo: handler})
			if got.location != userInfoTestSuccess || len(got.roles) != 0 || !strings.Contains(got.logs, "userinfo") {
				t.Fatalf("location %q roles %v\n%s", got.location, got.roles, got.logs)
			}
			if elapsed := time.Since(started); elapsed > oidcUserInfoTimeout+5*time.Second {
				t.Fatalf("sign-in took %s", elapsed)
			}
		})
	}
}

// Roles saved under an address before stable principals existed must not move
// to a subject whose address userinfo reports as unverified.
func TestSSOOIDCCallbackUnverifiedUserInfoEmailDoesNotClaimLegacyRoles(t *testing.T) {
	key := userInfoTestKey(t)
	const legacy = "admin@corp.example.test"
	for verified, want := range map[bool][]string{true: {internalauth.RoleAdmin}, false: nil} {
		t.Run(fmt.Sprintf("verified=%v", verified), func(t *testing.T) {
			got := signInWithUserInfo(t, key, userInfoLogin{
				userInfo:  userInfoJSON(map[string]any{"sub": userInfoTestSubject, "email": legacy, "preferred_username": legacy, "email_verified": verified}),
				configure: func(p *config.SSOProvider) { p.GroupRoleMappings = nil },
				seed: func(m internalauth.Manager) {
					if err := m.UpdateUserRoles(legacy, []string{internalauth.RoleAdmin}); err != nil {
						t.Fatal(err)
					}
				},
			})
			if got.location != userInfoTestSuccess || !slices.Equal(got.roles, want) {
				t.Fatalf("location %q roles %v, want %v", got.location, got.roles, want)
			}
		})
	}
}
