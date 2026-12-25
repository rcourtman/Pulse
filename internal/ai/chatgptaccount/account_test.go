package chatgptaccount

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeOpenAI stands in for OpenAI's sign-in server.
type fakeOpenAI struct {
	t   *testing.T
	key *rsa.PrivateKey
	url string

	mu        sync.Mutex
	challenge string
	nonce     string
	scope     string
	expiresIn int
	refusal   string
	refreshes int
	refresh   string
	revoked   []string
	// beforeAnswer runs while a token request is under way.
	beforeAnswer func()
}

func (f *fakeOpenAI) waitForRevoked(token string) {
	f.t.Helper()
	for range 500 {
		f.mu.Lock()
		found := slices.Contains(f.revoked, token)
		f.mu.Unlock()
		if found {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatalf("%s was never cancelled", token)
}

func newFakeOpenAI(t *testing.T) *fakeOpenAI {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeOpenAI{t: t, key: key, scope: scopes, expiresIn: 3600}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": fake.url, "jwks_uri": fake.url + "/jwks",
			"authorization_endpoint": fake.url + "/a", "token_endpoint": fake.url + "/t",
			"revocation_endpoint":                   fake.url + "/revoke",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "k",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("POST /api/accounts/oauth/token", fake.token)
	mux.HandleFunc("POST /revoke", func(_ http.ResponseWriter, r *http.Request) {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		fake.revoked = append(fake.revoked, r.FormValue("token"))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	fake.url = server.URL
	original := issuer
	issuer = server.URL
	t.Cleanup(func() { issuer = original })
	return fake
}

func (f *fakeOpenAI) token(w http.ResponseWriter, r *http.Request) {
	if f.beforeAnswer != nil {
		f.beforeAnswer()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refusal != "" {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": f.refusal, "error_description": r.FormValue("refresh_token")})
		return
	}
	reply := map[string]any{"token_type": "Bearer", "expires_in": f.expiresIn, "scope": f.scope}
	switch r.FormValue("grant_type") {
	case "authorization_code":
		sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		if base64.RawURLEncoding.EncodeToString(sum[:]) != f.challenge || r.FormValue("code") != "good-code" {
			f.t.Errorf("code exchange did not prove it started this sign-in")
		}
		reply["access_token"], reply["refresh_token"] = "access-0", "refresh-0"
		reply["id_token"] = f.sign(r.FormValue("client_id"))
		f.refresh = "refresh-0"
	case "refresh_token":
		if r.FormValue("refresh_token") != f.refresh {
			f.t.Errorf("refresh used %q, want %q", r.FormValue("refresh_token"), f.refresh)
		}
		f.refreshes++
		suffix := string(rune('0' + f.refreshes))
		f.refresh = "refresh-" + suffix
		reply["access_token"], reply["refresh_token"] = "access-"+suffix, f.refresh
	}
	_ = json.NewEncoder(w).Encode(reply)
}

func (f *fakeOpenAI) sign(audience string) string {
	encode := func(v any) string {
		raw, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	signed := encode(map[string]string{"alg": "RS256", "kid": "k"}) + "." + encode(map[string]any{
		"iss": f.url, "aud": audience, "sub": "user-1", "email": "person@example.com",
		"nonce": f.nonce, "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
	})
	sum := sha256.Sum256([]byte(signed))
	signature, err := rsa.SignPKCS1v15(rand.Reader, f.key, crypto.SHA256, sum[:])
	if err != nil {
		f.t.Fatal(err)
	}
	return signed + "." + base64.RawURLEncoding.EncodeToString(signature)
}

// approve plays the person's part and returns the address they'd copy.
func (f *fakeOpenAI) approve(address string, extra url.Values) string {
	f.t.Helper()
	parsed, err := url.Parse(address)
	if err != nil {
		f.t.Fatal(err)
	}
	query := parsed.Query()
	f.mu.Lock()
	f.challenge, f.nonce = query.Get("code_challenge"), query.Get("nonce")
	f.mu.Unlock()
	reply := url.Values{"code": {"good-code"}, "state": {query.Get("state")}}
	if query.Get("client_id") == firstClientID {
		reply.Set("client_id", "oaiapp_1")
	}
	for name, values := range extra {
		reply[name] = values
	}
	return query.Get("redirect_uri") + "?" + reply.Encode()
}

func signedIn(t *testing.T, fake *fakeOpenAI) (*Account, string) {
	t.Helper()
	dir := t.TempDir()
	account, err := ForDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	address, err := account.Start()
	if err != nil {
		t.Fatal(err)
	}
	if err := account.Complete(context.Background(), fake.approve(address, nil)); err != nil {
		t.Fatal(err)
	}
	return account, dir
}

func (a *Account) expire() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.doc.ExpiresAt = time.Now().Add(-time.Minute)
}

func TestSignInKeepsTokensEncryptedAndSurvivesRestart(t *testing.T) {
	fake := newFakeOpenAI(t)
	account, dir := signedIn(t, fake)
	if status := account.Status(); !status.SignedIn || status.Email != "person@example.com" {
		t.Fatalf("status = %+v", status)
	}
	raw, err := os.ReadFile(filepath.Join(dir, storeFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "refresh-0") || strings.Contains(string(raw), "person@") {
		t.Fatal("tokens are readable on disk")
	}
	accountsMu.Lock()
	delete(accounts, dir)
	accountsMu.Unlock()
	reopened, err := ForDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if token, err := reopened.AccessToken(context.Background()); err != nil || token != "access-0" {
		t.Fatalf("token after restart = %q, %v", token, err)
	}

	address, err := reopened.Start()
	if err != nil {
		t.Fatal(err)
	}
	query, _ := url.Parse(address)
	if got := query.Query(); got.Get("client_id") != "oaiapp_1" || got.Get("id_token_hint") == "" || got.Has("agent_name_hint") {
		t.Fatalf("second sign-in did not reuse the registration: %v", got)
	}
	var refused *SignInError
	if err := reopened.Complete(context.Background(), fake.approve(address, url.Values{"client_id": {"oaiapp_2"}})); !errors.As(err, &refused) {
		t.Fatalf("a different registration was accepted: %v", err)
	}
}

func TestSignInAddress(t *testing.T) {
	newFakeOpenAI(t)
	account, err := ForDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	address, err := account.Start()
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := url.Parse(address)
	query := parsed.Query()
	redirect, err := url.Parse(query.Get("redirect_uri"))
	if err != nil || redirect.Hostname() != "127.0.0.1" || redirect.Port() == "" || redirect.Path != callbackPath {
		t.Fatalf("redirect_uri = %q", query.Get("redirect_uri"))
	}
	if query.Get("client_id") != firstClientID || query.Get("agent_name_hint") != "Pulse" ||
		query.Get("code_challenge_method") != "S256" || !strings.HasPrefix(query.Get("ext_agent_host_id"), "urn:uuid:") {
		t.Fatalf("unexpected sign-in address %v", query)
	}
}

func TestCompleteRefusesOtherAddresses(t *testing.T) {
	fake := newFakeOpenAI(t)
	for name, change := range map[string]func(string) string{
		"nonsense":       func(string) string { return "hello" },
		"other state":    func(a string) string { return fake.approve(a, url.Values{"state": {"x"}}) },
		"cancelled":      func(a string) string { return fake.approve(a, url.Values{"error": {"access_denied"}}) },
		"no code":        func(a string) string { return fake.approve(a, url.Values{"code": {""}}) },
		"unregistered":   func(a string) string { return fake.approve(a, url.Values{"client_id": {""}}) },
		"replayed nonce": func(a string) string { reply := fake.approve(a, nil); fake.nonce = "old"; return reply },
	} {
		t.Run(name, func(t *testing.T) {
			account, err := ForDir(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			address, err := account.Start()
			if err != nil {
				t.Fatal(err)
			}
			var refused *SignInError
			if err := account.Complete(context.Background(), change(address)); !errors.As(err, &refused) {
				t.Fatalf("Complete = %v, want a sign-in error", err)
			}
			if account.Status().SignedIn {
				t.Fatal("signed in anyway")
			}
		})
	}
}

func TestSignInWithoutPlanAccessKeepsNoTokens(t *testing.T) {
	fake := newFakeOpenAI(t)
	fake.scope = "openid profile email offline_access"
	account, err := ForDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	address, _ := account.Start()
	var refused *SignInError
	if err := account.Complete(context.Background(), fake.approve(address, nil)); !errors.As(err, &refused) {
		t.Fatalf("Complete = %v", err)
	}
	if account.doc.AccessToken != "" || account.doc.RefreshToken != "" || account.doc.ClientID != "oaiapp_1" {
		t.Fatal("expected only the registration to be kept")
	}
	if len(fake.revoked) != 1 || fake.revoked[0] != "refresh-0" {
		t.Fatalf("tokens Pulse didn't keep were not cancelled: %v", fake.revoked)
	}
}

func TestFailedSignInAgainKeepsTheWorkingOne(t *testing.T) {
	fake := newFakeOpenAI(t)
	account, _ := signedIn(t, fake)
	address, err := account.Start()
	if err != nil {
		t.Fatal(err)
	}
	reply := fake.approve(address, nil)
	fake.nonce = "old"
	var refused *SignInError
	if err := account.Complete(context.Background(), reply); !errors.As(err, &refused) {
		t.Fatalf("Complete = %v", err)
	}
	if !account.Status().SignedIn || len(fake.revoked) != 0 {
		t.Fatalf("the working sign-in was put at risk: revoked %v", fake.revoked)
	}
}

func TestForgetLeavesNothingForTheNextOwner(t *testing.T) {
	fake := newFakeOpenAI(t)
	account, dir := signedIn(t, fake)
	if err := Forget(dir); err != nil {
		t.Fatal(err)
	}
	fake.waitForRevoked("refresh-0")
	if _, err := account.AccessToken(context.Background()); !errors.Is(err, ErrSignInRequired) {
		t.Fatalf("a leftover reference still works: %v", err)
	}
	between, err := ForDir(dir)
	if err != nil || between.Status() != (Status{}) {
		t.Fatalf("the sign-in came back before the directory was gone: %v", err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := Forget(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Forget brought the directory back: %v", err)
	}
	next, err := ForDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if next == account || next == between || next.Status() != (Status{}) {
		t.Fatalf("the next owner got the old sign-in: %+v", next.Status())
	}
	if _, err := next.Start(); err != nil {
		t.Fatalf("the next owner can't sign in: %v", err)
	}
}

func TestForgetDuringARefreshCancelsTheNewTokens(t *testing.T) {
	fake := newFakeOpenAI(t)
	account, dir := signedIn(t, fake)
	account.expire()
	fake.beforeAnswer = func() {
		if err := Forget(dir); err != nil {
			t.Error(err)
		}
	}
	if _, err := account.AccessToken(context.Background()); !errors.Is(err, ErrSignInRequired) {
		t.Fatalf("AccessToken = %v", err)
	}
	fake.waitForRevoked("refresh-0")
	fake.waitForRevoked("refresh-1")
	if _, err := os.Stat(filepath.Join(dir, storeFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the sign-in was saved again: %v", err)
	}
}

func TestRefreshRunsOnceForManyRequests(t *testing.T) {
	fake := newFakeOpenAI(t)
	account, _ := signedIn(t, fake)
	account.expire()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if token, err := account.AccessToken(context.Background()); err != nil || token != "access-1" {
				t.Errorf("token = %q, %v", token, err)
			}
		})
	}
	wg.Wait()
	if fake.refreshes != 1 {
		t.Fatalf("refreshed %d times", fake.refreshes)
	}
	if token, err := account.ReplaceAccessToken(context.Background(), "access-1"); err != nil || token != "access-2" {
		t.Fatalf("replacement = %q, %v", token, err)
	}
}

func TestEndedSignInAsksForANewOneAndTransientFailureDoesNot(t *testing.T) {
	fake := newFakeOpenAI(t)
	account, _ := signedIn(t, fake)
	account.expire()
	fake.refusal = "server_error"
	if _, err := account.AccessToken(context.Background()); err == nil || errors.Is(err, ErrSignInRequired) {
		t.Fatalf("transient failure = %v", err)
	} else if strings.Contains(err.Error(), "refresh-0") {
		t.Fatalf("error repeats the token: %v", err)
	}
	if !account.Status().SignedIn {
		t.Fatal("a transient failure ended the sign-in")
	}
	fake.refusal = "invalid_grant"
	if _, err := account.AccessToken(context.Background()); !errors.Is(err, ErrSignInRequired) {
		t.Fatalf("ended sign-in = %v", err)
	}
	if account.Status().SignedIn {
		t.Fatal("still signed in")
	}
}

func TestSignOutRevokesAndForgets(t *testing.T) {
	fake := newFakeOpenAI(t)
	account, _ := signedIn(t, fake)
	revoked, err := account.SignOut(context.Background())
	if err != nil || !revoked || len(fake.revoked) != 1 || fake.revoked[0] != "refresh-0" {
		t.Fatalf("SignOut = %t, %v, revoked %v", revoked, err, fake.revoked)
	}
	if account.doc.Email != "" || account.doc.IDToken != "" || account.doc.ClientID != "oaiapp_1" || account.doc.HostID == "" {
		t.Fatal("expected only the registration to be kept")
	}
	if _, err := account.AccessToken(context.Background()); !errors.Is(err, ErrSignInRequired) {
		t.Fatalf("token after sign-out: %v", err)
	}
}
