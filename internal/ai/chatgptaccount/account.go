// Package chatgptaccount signs a self-hosted Pulse in with ChatGPT and keeps
// the tokens that let it use the person's own ChatGPT plan.
//
// It follows OpenAI's published flow for open-source and locally hosted apps:
// https://developers.openai.com/siwc/token-sharing-open-source. Tokens stay in
// Pulse's encrypted storage and go nowhere except OpenAI.
package chatgptaccount

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"github.com/rcourtman/pulse-go-rewrite/internal/crypto"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	"github.com/rs/zerolog/log"
)

// issuer is OpenAI's sign-in server. It is a variable only so tests can stand
// in for it.
var issuer = "https://auth.openai.com"

const (
	storeFile = "ai_chatgpt.enc"
	// firstClientID asks OpenAI to register this installation. The reply to
	// the first sign-in carries the client ID to use from then on.
	firstClientID = "dynamic_agent_client"
	agentName     = "Pulse"
	resource      = "https://api.openai.com/v1"
	planScope     = "chatgpt.tokens.use.direct"
	scopes        = "openid profile email offline_access resource.invoke " + planScope
	callbackPath  = "/auth/callback"

	signInLifetime   = 15 * time.Minute
	refreshEarly     = 5 * time.Minute
	requestTimeout   = 30 * time.Second
	maxResponseBytes = 1 << 20
)

// ErrSignInRequired means that only the person can restore access, by signing
// in with ChatGPT again.
var ErrSignInRequired = errors.New("sign in with ChatGPT again")

var errForgotten = errors.New("the ChatGPT sign-in was deleted")

// SignInError is a sign-in that did not finish. Its message is written for the
// person who is signing in.
type SignInError struct{ Message string }

func (e *SignInError) Error() string { return e.Message }

type document struct {
	HostID            string    `json:"host_id"`
	ClientID          string    `json:"client_id,omitempty"`
	Subject           string    `json:"subject,omitempty"`
	Email             string    `json:"email,omitempty"`
	IDToken           string    `json:"id_token,omitempty"`
	AccessToken       string    `json:"access_token,omitempty"`
	RefreshToken      string    `json:"refresh_token,omitempty"`
	ExpiresAt         time.Time `json:"expires_at,omitempty"`
	EarliestRefreshAt time.Time `json:"earliest_refresh_at,omitempty"`
}

type pendingSignIn struct {
	state       string
	nonce       string
	verifier    string
	clientID    string
	redirectURI string
	expiresAt   time.Time
}

// Status describes the sign-in without exposing any token.
type Status struct {
	SignedIn bool
	Email    string
}

// Account is the ChatGPT sign-in of one Pulse data directory.
type Account struct {
	// mu guards the fields below and is never held across a request.
	mu      sync.Mutex
	file    *crypto.SealedFile
	doc     document
	pending *pendingSignIn
	// forgotten is set once the directory is being deleted. Nothing is kept then.
	forgotten bool

	// tokenMu lets one token change run at a time. OpenAI replaces the refresh
	// token on every use, so two refreshes at once would end the sign-in.
	tokenMu sync.Mutex
	client  *http.Client
}

var (
	accountsMu sync.Mutex
	accounts   = map[string]*Account{}
)

// ForDir returns the one Account that dataDir's tokens belong to.
func ForDir(dataDir string) (*Account, error) {
	dir, err := securityutil.NormalizeStorageDir(dataDir)
	if err != nil {
		return nil, fmt.Errorf("resolve ChatGPT sign-in storage: %w", err)
	}
	accountsMu.Lock()
	defer accountsMu.Unlock()
	if account := accounts[dir]; account != nil {
		return account, nil
	}
	account := &Account{client: &http.Client{
		Timeout: requestTimeout,
		// A redirect would carry the tokens in the form to another address.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	if account.file, err = crypto.OpenSealedFile(dir, storeFile, &account.doc); err != nil {
		return nil, err
	}
	accounts[dir] = account
	return account, nil
}

// Forget ends the sign-in kept in dataDir, so that a directory created there later
// starts without it. Call it before deleting the directory, and again afterwards
// in case something opened the sign-in in between. It doesn't wait for OpenAI to
// cancel the tokens.
func Forget(dataDir string) error {
	dir, err := securityutil.NormalizeStorageDir(dataDir)
	if err != nil {
		return fmt.Errorf("resolve ChatGPT sign-in storage: %w", err)
	}
	path := filepath.Join(dir, storeFile)
	accountsMu.Lock()
	account := accounts[dir]
	accountsMu.Unlock()
	if account == nil {
		// Opening the storage would create it, so look before doing that.
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if account, err = ForDir(dir); err != nil {
			return errors.Join(err, removeIfPresent(path))
		}
	}

	account.mu.Lock()
	current := account.doc
	account.forgotten = true
	account.pending = nil
	account.doc = document{}
	// Nothing saves to the file once forgotten is set.
	err = removeIfPresent(path)
	account.mu.Unlock()

	accountsMu.Lock()
	if accounts[dir] == account {
		delete(accounts, dir)
	}
	accountsMu.Unlock()
	go account.discard(context.Background(), current)
	return err
}

func removeIfPresent(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("delete the ChatGPT sign-in: %w", err)
	}
	return nil
}

// Status reports who is signed in.
func (a *Account) Status() Status {
	a.mu.Lock()
	defer a.mu.Unlock()
	return Status{SignedIn: a.doc.RefreshToken != "", Email: a.doc.Email}
}

// Start begins a sign-in and returns the OpenAI page to open. The page sends
// the browser to an address on the person's own computer where nothing answers.
// Pulse usually runs elsewhere, so the person copies that address to Complete.
func (a *Account) Start() (string, error) {
	port, err := rand.Int(rand.Reader, big.NewInt(16384))
	if err != nil {
		return "", fmt.Errorf("choose callback port: %w", err)
	}
	pending := &pendingSignIn{
		state:       randomToken(),
		nonce:       randomToken(),
		verifier:    randomToken(),
		redirectURI: "http://127.0.0.1:" + strconv.FormatInt(49152+port.Int64(), 10) + callbackPath,
		expiresAt:   time.Now().Add(signInLifetime),
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.doc.HostID == "" {
		next := a.doc
		next.HostID = "urn:uuid:" + uuid.NewString()
		if err := a.replaceLocked(next); err != nil {
			return "", err
		}
	}
	challenge := sha256.Sum256([]byte(pending.verifier))
	query := url.Values{
		"response_type":         {"code"},
		"ext_agent_host_id":     {a.doc.HostID},
		"redirect_uri":          {pending.redirectURI},
		"scope":                 {scopes},
		"resource":              {resource},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
		"state":                 {pending.state},
		"nonce":                 {pending.nonce},
	}
	if a.doc.ClientID == "" {
		query.Set("client_id", firstClientID)
		query.Set("agent_name_hint", agentName)
	} else {
		pending.clientID = a.doc.ClientID
		query.Set("client_id", a.doc.ClientID)
		if a.doc.IDToken != "" {
			query.Set("id_token_hint", a.doc.IDToken)
		}
	}
	a.pending = pending
	return issuer + "/api/accounts/authorize?" + query.Encode(), nil
}

// Complete finishes the sign-in with the address the browser ended up on.
func (a *Account) Complete(ctx context.Context, callback string) error {
	parsed, err := url.Parse(strings.TrimSpace(callback))
	if err != nil || parsed.RawQuery == "" {
		return &SignInError{"That isn't the address from the sign-in page. Copy the whole address, starting with http://127.0.0.1."}
	}
	query := parsed.Query()

	a.mu.Lock()
	pending := a.pending
	if pending == nil || time.Now().After(pending.expiresAt) {
		a.pending = nil
		a.mu.Unlock()
		return &SignInError{"This sign-in has expired. Select Continue with ChatGPT to start again."}
	}
	if subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(pending.state)) != 1 {
		a.mu.Unlock()
		return &SignInError{"That address belongs to a different sign-in. Use the one from the page you opened last."}
	}
	// A code works once, so the sign-in it belongs to does too.
	a.pending = nil
	a.mu.Unlock()

	if reason := query.Get("error"); reason != "" {
		if reason == "access_denied" {
			return &SignInError{"ChatGPT sign-in was cancelled. Nothing has changed."}
		}
		return &SignInError{"OpenAI could not finish the sign-in. Select Continue with ChatGPT to try again."}
	}
	clientID := query.Get("client_id")
	if pending.clientID != "" {
		if clientID != "" && clientID != pending.clientID {
			return &SignInError{"OpenAI answered for a different app registration. Select Continue with ChatGPT to try again."}
		}
		clientID = pending.clientID
	}
	code := query.Get("code")
	if code == "" || clientID == "" || clientID == firstClientID {
		return &SignInError{"That address is incomplete. Copy all of it and try again from Continue with ChatGPT."}
	}

	a.tokenMu.Lock()
	defer a.tokenMu.Unlock()
	// The code is spent as soon as OpenAI sees it, so a closed browser tab must
	// not stop Pulse from keeping what comes back.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), requestTimeout)
	defer cancel()
	tokens, err := a.requestTokens(ctx, url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {clientID},
		"code":          {code},
		"code_verifier": {pending.verifier},
		"redirect_uri":  {pending.redirectURI},
		"resource":      {resource},
	})
	if err != nil {
		log.Warn().Err(err).Msg("ChatGPT sign-in could not be completed")
		return &SignInError{"OpenAI did not accept the sign-in. Select Continue with ChatGPT to try again."}
	}
	identity, err := a.verifyIdentity(ctx, tokens.IDToken, clientID, pending.nonce)
	if err != nil {
		log.Warn().Err(err).Msg("ChatGPT sign-in returned an identity that could not be verified")
		a.discardUnlessSignedIn(ctx, document{ClientID: clientID, RefreshToken: tokens.RefreshToken})
		return &SignInError{"Pulse could not verify the answer from OpenAI. Check this server's clock and try again."}
	}

	a.mu.Lock()
	previous := a.doc
	next := document{
		HostID:       a.doc.HostID,
		ClientID:     clientID,
		Subject:      identity.Subject,
		Email:        identity.Email,
		IDToken:      tokens.IDToken,
		AccessToken:  tokens.AccessToken,
		RefreshToken: tokens.RefreshToken,
	}
	tokens.applyTimes(&next)
	allowed := tokens.RefreshToken != "" && hasScope(tokens.Scope, planScope)
	if !allowed {
		next.AccessToken, next.RefreshToken, next.IDToken = "", "", ""
	}
	err = a.replaceLocked(next)
	a.mu.Unlock()
	received := document{ClientID: clientID, RefreshToken: tokens.RefreshToken}
	if err != nil {
		a.discardUnlessSignedIn(ctx, received)
		return err
	}
	if !allowed {
		// Pulse kept neither the new tokens nor the ones they replaced.
		a.discard(ctx, received)
		a.discard(ctx, previous)
		return &SignInError{"You signed in, but ChatGPT didn't let Pulse use your plan. This needs a ChatGPT plan that can be shared with other apps, and your permission on the sign-in page."}
	}
	return nil
}

// AccessToken returns a token that is good for a request now, refreshing it
// first when it is about to run out.
func (a *Account) AccessToken(ctx context.Context) (string, error) {
	return a.accessToken(ctx, "")
}

// ReplaceAccessToken returns a new token after OpenAI rejected this one.
func (a *Account) ReplaceAccessToken(ctx context.Context, rejected string) (string, error) {
	return a.accessToken(ctx, rejected)
}

func (a *Account) accessToken(ctx context.Context, rejected string) (string, error) {
	usable := func() (string, document) {
		a.mu.Lock()
		defer a.mu.Unlock()
		now := time.Now()
		fresh := now.Before(a.doc.ExpiresAt.Add(-refreshEarly)) ||
			(now.Before(a.doc.ExpiresAt) && now.Before(a.doc.EarliestRefreshAt))
		if a.doc.AccessToken != "" && a.doc.AccessToken != rejected && fresh {
			return a.doc.AccessToken, a.doc
		}
		return "", a.doc
	}
	if token, _ := usable(); token != "" {
		return token, nil
	}
	a.tokenMu.Lock()
	defer a.tokenMu.Unlock()
	// Another request may have refreshed the token while this one waited.
	token, current := usable()
	if token != "" {
		return token, nil
	}
	if current.RefreshToken == "" {
		return "", ErrSignInRequired
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}

	refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), requestTimeout)
	defer cancel()
	tokens, err := a.requestTokens(refreshCtx, url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {current.ClientID},
		"refresh_token": {current.RefreshToken},
		"resource":      {resource},
	})
	var refused *tokenError
	if errors.As(err, &refused) && refused.endsSignIn() {
		a.mu.Lock()
		defer a.mu.Unlock()
		next := a.doc
		next.AccessToken, next.RefreshToken = "", ""
		if saveErr := a.replaceLocked(next); saveErr != nil {
			log.Error().Err(saveErr).Msg("Failed to clear the ended ChatGPT sign-in")
		}
		log.Warn().Str("reason", refused.Code).Msg("ChatGPT sign-in has ended")
		return "", ErrSignInRequired
	}
	if err != nil {
		if current.AccessToken != rejected && time.Now().Before(current.ExpiresAt) {
			return current.AccessToken, nil
		}
		return "", fmt.Errorf("refresh ChatGPT sign-in: %w", err)
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.forgotten {
		// The token that was cancelled is the one this refresh replaced.
		go a.discard(context.Background(), document{ClientID: current.ClientID, RefreshToken: tokens.RefreshToken})
		return "", ErrSignInRequired
	}
	next := a.doc
	next.AccessToken = tokens.AccessToken
	if tokens.RefreshToken != "" {
		next.RefreshToken = tokens.RefreshToken
	}
	tokens.applyTimes(&next)
	if err := a.replaceLocked(next); err != nil {
		// The old refresh token is spent. Carry on from memory, and let the
		// next refresh try to save again.
		log.Error().Err(err).Msg("Failed to save the refreshed ChatGPT sign-in")
		a.doc = next
	}
	return next.AccessToken, nil
}

// SignOut forgets the tokens and asks OpenAI to cancel them. It reports whether
// OpenAI confirmed that. The registration is kept for the next sign-in.
func (a *Account) SignOut(ctx context.Context) (revoked bool, err error) {
	a.tokenMu.Lock()
	defer a.tokenMu.Unlock()
	a.mu.Lock()
	current := a.doc
	a.pending = nil
	a.mu.Unlock()

	revoked = true
	if current.RefreshToken != "" {
		if revokeErr := a.revoke(ctx, current); revokeErr != nil {
			log.Warn().Err(revokeErr).Msg("OpenAI did not confirm the ChatGPT sign-out")
			revoked = false
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.replaceLocked(document{HostID: current.HostID, ClientID: current.ClientID}); err != nil {
		return revoked, err
	}
	return revoked, nil
}

// discard asks OpenAI to cancel tokens that Pulse isn't keeping. It is a
// courtesy: they are already gone from here, so a failure is only logged.
func (a *Account) discard(ctx context.Context, unwanted document) {
	if unwanted.RefreshToken == "" {
		return
	}
	if err := a.revoke(ctx, unwanted); err != nil {
		log.Warn().Err(err).Msg("OpenAI did not confirm that unused ChatGPT tokens were cancelled")
	}
}

// discardUnlessSignedIn discards the tokens of a failed sign-in. OpenAI doesn't
// say whether cancelling them also ends another sign-in of the same
// registration, so one that still works is left alone.
func (a *Account) discardUnlessSignedIn(ctx context.Context, unwanted document) {
	if !a.Status().SignedIn {
		a.discard(ctx, unwanted)
	}
}

func (a *Account) replaceLocked(next document) error {
	if a.forgotten {
		return errForgotten
	}
	if err := a.file.Save(next); err != nil {
		return err
	}
	a.doc = next
	return nil
}

type tokenResponse struct {
	AccessToken       string          `json:"access_token"`
	RefreshToken      string          `json:"refresh_token"`
	IDToken           string          `json:"id_token"`
	Scope             string          `json:"scope"`
	ExpiresIn         int64           `json:"expires_in"`
	EarliestRefreshAt json.RawMessage `json:"earliest_refresh_at"`
}

func (t tokenResponse) applyTimes(doc *document) {
	lifetime := time.Duration(t.ExpiresIn) * time.Second
	if lifetime <= 0 {
		lifetime = time.Hour
	}
	doc.ExpiresAt = time.Now().Add(lifetime)
	doc.EarliestRefreshAt = time.Time{}
	raw := strings.Trim(string(t.EarliestRefreshAt), `"`)
	if seconds, err := strconv.ParseInt(raw, 10, 64); err == nil {
		doc.EarliestRefreshAt = time.Unix(seconds, 0)
	} else if at, err := time.Parse(time.RFC3339, raw); err == nil {
		doc.EarliestRefreshAt = at
	}
}

// tokenError is a refusal from the token endpoint. It holds OpenAI's error code
// only, because the rest of the reply could repeat what was sent.
type tokenError struct {
	Status int
	Code   string
}

func (e *tokenError) Error() string {
	return fmt.Sprintf("OpenAI sign-in server answered %d (%s)", e.Status, e.Code)
}

func (e *tokenError) endsSignIn() bool {
	switch e.Code {
	case "invalid_grant", "invalid_refresh_token", "token_expired", "refresh_token_expired",
		"refresh_token_invalidated", "refresh_token_reused":
		return true
	}
	return false
}

func (a *Account) requestTokens(ctx context.Context, form url.Values) (tokenResponse, error) {
	var tokens tokenResponse
	body, err := a.postForm(ctx, issuer+"/api/accounts/oauth/token", form)
	if err != nil {
		return tokens, err
	}
	if err := json.Unmarshal(body, &tokens); err != nil {
		return tokens, errors.New("OpenAI sign-in server sent an unreadable answer")
	}
	if tokens.AccessToken == "" {
		return tokens, errors.New("OpenAI sign-in server sent no access token")
	}
	return tokens, nil
}

func (a *Account) postForm(ctx context.Context, endpoint string, form url.Values) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("prepare OpenAI sign-in request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("reach OpenAI sign-in server: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("read OpenAI sign-in answer: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &tokenError{Status: resp.StatusCode, Code: errorCode(body)}
	}
	return body, nil
}

// errorCode reads the code from {"error":"code"} or {"error":{"code":"code"}}.
func errorCode(body []byte) string {
	var reply struct {
		Error json.RawMessage `json:"error"`
	}
	var code string
	var detail struct {
		Code string `json:"code"`
	}
	if json.Unmarshal(body, &reply) == nil && json.Unmarshal(reply.Error, &code) != nil {
		if json.Unmarshal(reply.Error, &detail) == nil {
			code = detail.Code
		}
	}
	if code == "" || len(code) > 64 || strings.Trim(code, "abcdefghijklmnopqrstuvwxyz0123456789_") != "" {
		return "no error code"
	}
	return code
}

type identity struct {
	Subject string
	Email   string
}

func (a *Account) discover(ctx context.Context) (*oidc.Provider, error) {
	return oidc.NewProvider(oidc.ClientContext(ctx, a.client), issuer)
}

func (a *Account) verifyIdentity(ctx context.Context, raw, clientID, nonce string) (identity, error) {
	provider, err := a.discover(ctx)
	if err != nil {
		return identity{}, err
	}
	token, err := provider.Verifier(&oidc.Config{ClientID: clientID}).Verify(oidc.ClientContext(ctx, a.client), raw)
	if err != nil {
		return identity{}, err
	}
	if subtle.ConstantTimeCompare([]byte(token.Nonce), []byte(nonce)) != 1 {
		return identity{}, errors.New("identity token belongs to a different sign-in")
	}
	var claims struct {
		Email string `json:"email"`
	}
	if err := token.Claims(&claims); err != nil {
		return identity{}, err
	}
	return identity{Subject: token.Subject, Email: claims.Email}, nil
}

func (a *Account) revoke(ctx context.Context, current document) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), requestTimeout)
	defer cancel()
	provider, err := a.discover(ctx)
	if err != nil {
		return err
	}
	var endpoints struct {
		Revocation string `json:"revocation_endpoint"`
	}
	if err := provider.Claims(&endpoints); err != nil {
		return err
	}
	if !strings.HasPrefix(endpoints.Revocation, issuer+"/") {
		return errors.New("OpenAI sign-in server gave no address for signing out")
	}
	_, err = a.postForm(ctx, endpoints.Revocation, url.Values{
		"token":           {current.RefreshToken},
		"token_type_hint": {"refresh_token"},
		"client_id":       {current.ClientID},
	})
	return err
}

func hasScope(granted, want string) bool {
	for _, scope := range strings.Fields(granted) {
		if scope == want {
			return true
		}
	}
	return false
}

func randomToken() string {
	raw := make([]byte, 32)
	// crypto/rand.Read never returns an error.
	_, _ = rand.Read(raw)
	return base64.RawURLEncoding.EncodeToString(raw)
}
