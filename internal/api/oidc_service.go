package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rs/zerolog/log"
	"golang.org/x/oauth2"
)

// oidcStateTTL defines how long we accept OIDC login attempts before expiring the state entry.
const oidcStateTTL = 10 * time.Minute

// OIDCService caches provider metadata and manages transient state for authorization flows.
type OIDCService struct {
	snapshot   oidcSnapshot
	provider   *oidc.Provider
	oauth2Cfg  *oauth2.Config
	verifier   *oidc.IDTokenVerifier
	stateStore *oidcStateStore
	httpClient *http.Client
}

// OIDCServiceManager manages multiple OIDC services for different SSO providers.
type OIDCServiceManager struct {
	mu       sync.RWMutex
	services map[string]*OIDCService
	// Native discoveries may share a lifecycle, but every explicit management
	// initialization/removal fences older work, including cold discoveries.
	generations    map[string]uint64
	nextGeneration uint64
}

// NewOIDCServiceManager creates a new OIDC service manager.
func NewOIDCServiceManager() *OIDCServiceManager {
	return &OIDCServiceManager{
		services: make(map[string]*OIDCService),
	}
}

// GetService returns the cached OIDC service for a provider, or nil.
func (m *OIDCServiceManager) GetService(providerID string) *OIDCService {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.services[providerID]
}

// InitializeProvider explicitly replaces the service after a management change,
// including policy changes and re-enabling a provider with the same client.
func (m *OIDCServiceManager) InitializeProvider(ctx context.Context, providerID string, provider *config.SSOProvider, redirectURL string) error {
	return m.initializeProvider(ctx, providerID, provider, redirectURL, false)
}

// EnsureProvider prepares a native login/callback service without discarding
// another pending login using the same effective settings. It is not the
// management lifecycle reset used by InitializeProvider.
func (m *OIDCServiceManager) EnsureProvider(ctx context.Context, providerID string, provider *config.SSOProvider, redirectURL string) error {
	return m.initializeProvider(ctx, providerID, provider, redirectURL, true)
}

func (m *OIDCServiceManager) initializeProvider(ctx context.Context, providerID string, provider *config.SSOProvider, redirectURL string, reuseMatching bool) error {
	if m == nil {
		return errors.New("oidc service manager not initialized")
	}
	cfg := ssoProviderToOIDCConfig(provider, redirectURL)
	if current := m.GetService(providerID); reuseMatching && current.Matches(cfg) {
		return nil
	}
	m.mu.Lock()
	if m.generations == nil {
		m.generations = make(map[string]uint64)
	}
	generation, exists := m.generations[providerID]
	if !exists || !reuseMatching {
		m.nextGeneration++
		generation = m.nextGeneration
		m.generations[providerID] = generation
	}
	m.mu.Unlock()

	service, err := NewOIDCService(ctx, cfg)
	if err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.generations[providerID] != generation {
		service.Stop()
		return errors.New("oidc provider initialization superseded by management")
	}
	// Discovery ran without the manager lock. Another initializer may have
	// published these same settings and issued state in the meantime. Compare
	// the fully captured snapshots (including CA contents) without file or
	// network I/O under the lock; stop only our unused candidate. Never carry
	// state across a genuinely different client, callback or trust snapshot.
	if current := m.services[providerID]; reuseMatching && current != nil && reflect.DeepEqual(current.snapshot, service.snapshot) {
		service.Stop()
		return nil
	}
	if old := m.services[providerID]; old != nil {
		old.Stop()
	}
	m.services[providerID] = service

	log.Info().
		Str("provider_id", providerID).
		Str("issuer", cfg.IssuerURL).
		Msg("Initialized SSO OIDC provider")

	return nil
}

// LookupStateProvider returns the provider ID whose pending authorization
// state store holds the given state token. The legacy v5 callback path
// (/api/oidc/callback) does not encode a provider ID, so the callback handler
// uses this to recover the provider that actually initiated the flow. The
// state is only peeked, never consumed: single-use semantics are enforced by
// the consumeState call that follows in the callback handler.
func (m *OIDCServiceManager) LookupStateProvider(state string) (string, bool) {
	if m == nil || state == "" {
		return "", false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for providerID, service := range m.services {
		entry, ok := service.peekState(state)
		if !ok || entry == nil {
			continue
		}
		// The entry records the provider that minted it; require it to match
		// the service holding it so a stale or foreign entry can never route
		// resolution to a different provider.
		if entry.ProviderID != providerID {
			continue
		}
		return providerID, true
	}
	return "", false
}

// RemoveService removes and cleans up the OIDC service for a provider.
func (m *OIDCServiceManager) RemoveService(providerID string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	// Invalidate discoveries even when no service has been published yet. A
	// later re-enable gets a fresh generation, never this removed lifecycle.
	delete(m.generations, providerID)
	if svc, ok := m.services[providerID]; ok {
		svc.stateStore.Stop()
		delete(m.services, providerID)
	}
}

type oidcSnapshot struct {
	issuer       string
	clientID     string
	clientSecret string
	redirectURL  string
	scopes       []string
	caBundle     string
	caBundleHash string
}

func emptyOIDCSnapshot() oidcSnapshot {
	snapshot := oidcSnapshot{}
	snapshot.normalizeCollections()
	return snapshot
}

func (s *oidcSnapshot) normalizeCollections() {
	if s.scopes == nil {
		s.scopes = []string{}
	}
}

// oidcHTTPClientTimeout bounds every provider request made with the OIDC
// client: discovery, code exchange, refresh and JWKS key refresh. go-oidc runs
// JWKS refreshes in a single shared background request that carries no
// deadline of its own (caller contexts only stop the wait), so without a client
// timeout one unanswered jwks_uri request would block every later sign-in
// needing a key until Pulse restarted.
const oidcHTTPClientTimeout = 15 * time.Second

// The userinfo endpoint is optional to a sign-in, so its answer is bounded more
// tightly than the requests a sign-in cannot complete without.
const (
	oidcUserInfoTimeout  = 5 * time.Second
	oidcUserInfoMaxBytes = 1 << 20
)

// NewOIDCService fetches provider metadata and prepares helper structures.
func NewOIDCService(ctx context.Context, cfg *config.OIDCConfig) (*OIDCService, error) {
	return newOIDCServiceWithHTTPTimeout(ctx, cfg, oidcHTTPClientTimeout)
}

func newOIDCServiceWithHTTPTimeout(ctx context.Context, cfg *config.OIDCConfig, httpTimeout time.Duration) (*OIDCService, error) {
	if cfg == nil || !cfg.Enabled {
		return nil, errors.New("oidc is not enabled")
	}

	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	log.Debug().
		Str("issuer", cfg.IssuerURL).
		Str("redirect_url", cfg.RedirectURL).
		Strs("scopes", cfg.Scopes).
		Str("ca_bundle", cfg.CABundle).
		Msg("Initializing OIDC provider")

	httpClient, caHash, err := newOIDCHTTPClient(cfg.CABundle, httpTimeout)
	if err != nil {
		return nil, fmt.Errorf("failed to build OIDC HTTP client: %w", err)
	}

	ctx = oidc.ClientContext(ctx, httpClient)

	provider, err := oidc.NewProvider(ctx, cfg.IssuerURL)
	if err != nil {
		return nil, fmt.Errorf("failed to discover OIDC provider: %w", err)
	}

	log.Debug().
		Str("issuer", cfg.IssuerURL).
		Str("auth_endpoint", provider.Endpoint().AuthURL).
		Str("token_endpoint", provider.Endpoint().TokenURL).
		Msg("OIDC provider discovery successful")

	oauth2Cfg := &oauth2.Config{
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
		RedirectURL:  cfg.RedirectURL,
		Endpoint:     provider.Endpoint(),
		Scopes:       append([]string{}, cfg.Scopes...),
	}

	verifier := provider.Verifier(&oidc.Config{ClientID: cfg.ClientID})

	snapshot := oidcSnapshot{
		issuer:       cfg.IssuerURL,
		clientID:     cfg.ClientID,
		clientSecret: cfg.ClientSecret,
		redirectURL:  cfg.RedirectURL,
		scopes:       append([]string{}, cfg.Scopes...),
		caBundle:     cfg.CABundle,
		caBundleHash: caHash,
	}
	snapshot.normalizeCollections()

	service := &OIDCService{
		snapshot:   snapshot,
		provider:   provider,
		oauth2Cfg:  oauth2Cfg,
		verifier:   verifier,
		stateStore: newOIDCStateStore(),
		httpClient: httpClient,
	}

	return service, nil
}

// Matches checks whether the cached configuration matches the provided settings.
func (s *OIDCService) Matches(cfg *config.OIDCConfig) bool {
	if s == nil || cfg == nil {
		return false
	}

	if s.snapshot.issuer != cfg.IssuerURL {
		return false
	}
	if s.snapshot.clientID != cfg.ClientID {
		return false
	}
	if s.snapshot.clientSecret != cfg.ClientSecret {
		return false
	}
	if s.snapshot.redirectURL != cfg.RedirectURL {
		return false
	}
	if s.snapshot.caBundle != cfg.CABundle {
		return false
	}
	if cfg.CABundle != "" {
		currentHash, err := hashCABundle(cfg.CABundle)
		if err != nil {
			return false
		}
		if s.snapshot.caBundleHash != currentHash {
			return false
		}
	}
	if len(s.snapshot.scopes) != len(cfg.Scopes) {
		return false
	}
	for i, scope := range s.snapshot.scopes {
		if scope != cfg.Scopes[i] {
			return false
		}
	}

	return true
}

func (s *OIDCService) newStateEntry(providerID, returnTo string) (string, *oidcStateEntry, error) {
	return s.newBrowserStateEntry(providerID, returnTo, "")
}

// newBrowserStateEntry starts a login that only the browser holding the login
// cookie behind browserKey can finish.
func (s *OIDCService) newBrowserStateEntry(providerID, returnTo, browserKey string) (string, *oidcStateEntry, error) {
	state, err := generateRandomURLString(32)
	if err != nil {
		return "", nil, err
	}
	nonce, err := generateRandomURLString(32)
	if err != nil {
		return "", nil, err
	}

	codeVerifier, codeChallenge, err := generatePKCEPair()
	if err != nil {
		return "", nil, err
	}

	entry := &oidcStateEntry{
		ProviderID:    providerID,
		Nonce:         nonce,
		CodeVerifier:  codeVerifier,
		CodeChallenge: codeChallenge,
		ReturnTo:      returnTo,
		ExpiresAt:     time.Now().Add(oidcStateTTL),
		BrowserKey:    browserKey,
	}

	s.stateStore.Put(state, entry)
	return state, entry, nil
}

func (s *OIDCService) consumeState(state string) (*oidcStateEntry, bool) {
	return s.stateStore.Consume(state)
}

// peekState returns the pending state entry without consuming it.
func (s *OIDCService) peekState(state string) (*oidcStateEntry, bool) {
	if s == nil || s.stateStore == nil {
		return nil, false
	}
	return s.stateStore.Peek(state)
}

func (s *OIDCService) authCodeURL(state string, entry *oidcStateEntry) string {
	opts := []oauth2.AuthCodeOption{oidc.Nonce(entry.Nonce)}
	if entry.CodeChallenge != "" {
		opts = append(opts,
			oauth2.SetAuthURLParam("code_challenge_method", "S256"),
			oauth2.SetAuthURLParam("code_challenge", entry.CodeChallenge),
		)
	}
	return s.oauth2Cfg.AuthCodeURL(state, opts...)
}

func (s *OIDCService) exchangeCode(ctx context.Context, code string, entry *oidcStateEntry) (*oauth2.Token, error) {
	ctx = s.contextWithHTTPClient(ctx)
	opts := []oauth2.AuthCodeOption{}
	if entry.CodeVerifier != "" {
		opts = append(opts, oauth2.SetAuthURLParam("code_verifier", entry.CodeVerifier))
	}
	return s.oauth2Cfg.Exchange(ctx, code, opts...)
}

// addMissingUserInfoClaims fills the named claims that the verified ID token
// leaves out from the provider's userinfo endpoint, where OIDC Core 5.4 puts
// the profile, email and custom claims of a code flow. A claim the ID token
// carries always wins, even when it is empty. An answer that fails or describes
// another subject (Core 5.3.2) changes nothing, so it can never grant access.
func (s *OIDCService) addMissingUserInfoClaims(ctx context.Context, claims map[string]any, subject string, token *oauth2.Token, names ...string) {
	if s == nil || s.provider == nil || s.provider.UserInfoEndpoint() == "" || subject == "" {
		return
	}
	var missing []string
	for _, name := range names {
		if _, present := claims[name]; name != "" && !present && !slices.Contains(missing, name) {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		return
	}

	info, err := s.fetchUserInfo(ctx, token)
	if err == nil {
		if got, _ := info["sub"].(string); got != subject {
			err = errors.New("the answer does not name the signed-in subject")
		}
	}
	if err != nil {
		log.Warn().Err(err).Str("issuer", s.snapshot.issuer).Strs("claims", missing).
			Msg("Ignoring OIDC userinfo; signing in with the ID token claims only")
		return
	}

	for _, name := range missing {
		value, ok := info[name]
		if !ok {
			continue
		}
		claims[name] = value
		// The flag describes the address it came with. An ID token that calls
		// the account's address unverified is still believed.
		if name == "email" && !oidcEmailUnverified(claims, name) {
			delete(claims, "email_verified")
			if verified, ok := info["email_verified"]; ok {
				claims["email_verified"] = verified
			}
		}
	}
}

// fetchUserInfo returns the userinfo endpoint's claims. go-oidc's own UserInfo
// reads an answer of any size and repeats its body in errors, which would put
// personal details in the log, so the request is made here with the same
// restricted client. Errors never contain the body or the access token.
func (s *OIDCService) fetchUserInfo(ctx context.Context, token *oauth2.Token) (map[string]any, error) {
	if s.httpClient == nil {
		return nil, errors.New("no OIDC HTTP client")
	}
	ctx, cancel := context.WithTimeout(ctx, oidcUserInfoTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.provider.UserInfoEndpoint(), nil)
	if err != nil {
		return nil, errors.New("the advertised userinfo address is not valid")
	}
	token.SetAuthHeader(req)
	resp, err := s.httpClient.Do(req)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return nil, fmt.Errorf("userinfo request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("userinfo request returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, oidcUserInfoMaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("userinfo answer could not be read: %w", err)
	}
	if len(body) > oidcUserInfoMaxBytes {
		return nil, fmt.Errorf("userinfo answer is larger than %d bytes", oidcUserInfoMaxBytes)
	}

	var info map[string]any
	if mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); mediaType == "application/jwt" {
		// A signed answer needs the provider's signature, issuer and this
		// client as audience, but no expiry (Core 5.3.2).
		verifier := s.provider.Verifier(&oidc.Config{ClientID: s.snapshot.clientID, SkipExpiryCheck: true})
		signed, err := verifier.Verify(ctx, strings.TrimSpace(string(body)))
		if err != nil {
			return nil, errors.New("signed userinfo answer could not be verified")
		}
		if err := signed.Claims(&info); err != nil {
			return nil, errors.New("signed userinfo answer is not a JSON object")
		}
		return info, nil
	}
	if err := json.Unmarshal(body, &info); err != nil {
		return nil, errors.New("userinfo answer is not a JSON object")
	}
	return info, nil
}

func (s *OIDCService) contextWithHTTPClient(ctx context.Context) context.Context {
	if s.httpClient == nil {
		return ctx
	}
	return oidc.ClientContext(ctx, s.httpClient)
}

// Stop releases background resources owned by the service.
func (s *OIDCService) Stop() {
	if s == nil || s.stateStore == nil {
		return
	}
	s.stateStore.Stop()
}

// OIDCRefreshResult contains the result of a token refresh operation
type OIDCRefreshResult struct {
	AccessToken  string
	RefreshToken string
	Expiry       time.Time
}

// RefreshToken uses the refresh token to obtain new access and refresh tokens from the IdP
func (s *OIDCService) RefreshToken(ctx context.Context, refreshToken string) (*OIDCRefreshResult, error) {
	if refreshToken == "" {
		return nil, errors.New("no refresh token provided")
	}

	ctx = s.contextWithHTTPClient(ctx)

	// Create a token source from the refresh token
	token := &oauth2.Token{
		RefreshToken: refreshToken,
		// Set expiry in the past to force refresh
		Expiry: time.Now().Add(-time.Hour),
	}

	tokenSource := s.oauth2Cfg.TokenSource(ctx, token)

	// This will trigger a refresh since the token is expired
	newToken, err := tokenSource.Token()
	if err != nil {
		log.Warn().Err(err).Msg("OIDC token refresh failed")
		return nil, fmt.Errorf("failed to refresh token: %w", err)
	}

	result := &OIDCRefreshResult{
		AccessToken: newToken.AccessToken,
		Expiry:      newToken.Expiry,
	}

	// The new refresh token might be the same or different depending on the IdP
	if newToken.RefreshToken != "" {
		result.RefreshToken = newToken.RefreshToken
	} else {
		// Keep the old refresh token if a new one wasn't issued
		result.RefreshToken = refreshToken
	}

	log.Debug().
		Time("new_expiry", result.Expiry).
		Bool("new_refresh_token", newToken.RefreshToken != "").
		Msg("OIDC token refresh successful")

	return result, nil
}

func newOIDCHTTPClient(caBundle string, timeout time.Duration) (*http.Client, string, error) {
	if strings.TrimSpace(caBundle) == "" {
		return newSSOHTTPClient(timeout, nil), "", nil
	}

	caData, err := readSSORegularFile(caBundle)
	if err != nil {
		return nil, "", fmt.Errorf("failed to read OIDC CA bundle: %w", err)
	}

	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}

	if ok := pool.AppendCertsFromPEM(caData); !ok {
		return nil, "", fmt.Errorf("OIDC CA bundle does not contain any certificates")
	}

	tlsConfig := &tls.Config{
		RootCAs: pool,
	}

	sum := sha256.Sum256(caData)
	caHash := fmt.Sprintf("%x", sum[:])

	return newSSOHTTPClient(timeout, tlsConfig), caHash, nil
}

func hashCABundle(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", nil
	}

	// Revalidate with the same normalized, regular-file and size admission as
	// initialization. A cache check must not invent another trust-file policy.
	data, err := readSSORegularFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return fmt.Sprintf("%x", sum[:]), nil
}

// oidcStateStore keeps short-lived authorization state tokens.
type oidcStateStore struct {
	mu          sync.RWMutex
	entries     map[string]*oidcStateEntry
	stopCleanup chan struct{}
	stopOnce    sync.Once
}

const (
	oidcStateCleanupInterval = 5 * time.Minute
	maxOIDCStateEntries      = 1024
)

type oidcStateEntry struct {
	ProviderID    string // SSO provider ID (empty for legacy flow)
	Nonce         string
	CodeVerifier  string
	CodeChallenge string
	ReturnTo      string
	ExpiresAt     time.Time
	// BrowserKey is the hash of the login cookie of the browser that started
	// this login. The login handler always sets it.
	BrowserKey string
}

func newOIDCStateStore() *oidcStateStore {
	s := &oidcStateStore{
		entries:     make(map[string]*oidcStateEntry),
		stopCleanup: make(chan struct{}),
	}

	// Start cleanup routine to prevent memory leak from abandoned OIDC flows
	go func() {
		ticker := time.NewTicker(oidcStateCleanupInterval)
		defer ticker.Stop()

		for {
			select {
			case <-ticker.C:
				s.cleanup()
			case <-s.stopCleanup:
				return
			}
		}
	}()

	return s
}

// cleanup removes expired state entries
func (s *oidcStateStore) cleanup() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.cleanupExpiredLocked(time.Now())
}

// Stop stops the cleanup routine
func (s *oidcStateStore) Stop() {
	s.stopOnce.Do(func() {
		close(s.stopCleanup)
	})
}

func (s *oidcStateStore) Put(state string, entry *oidcStateEntry) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.cleanupExpiredLocked(time.Now())
	s.entries[state] = entry
	s.evictOverflowLocked(maxOIDCStateEntries)
}

func (s *oidcStateStore) Consume(state string) (*oidcStateEntry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	entry, exists := s.entries[state]
	if !exists {
		return nil, false
	}
	delete(s.entries, state)

	if time.Now().After(entry.ExpiresAt) {
		return nil, false
	}

	return entry, true
}

// Peek returns the entry for a state without consuming it. Expired entries
// are treated as absent. The entry stays in the store, so a subsequent
// Consume call keeps its single-use semantics.
func (s *oidcStateStore) Peek(state string) (*oidcStateEntry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entry, exists := s.entries[state]
	if !exists || entry == nil {
		return nil, false
	}
	if time.Now().After(entry.ExpiresAt) {
		return nil, false
	}
	return entry, true
}

func (s *oidcStateStore) cleanupExpiredLocked(now time.Time) {
	for state, entry := range s.entries {
		if entry == nil || now.After(entry.ExpiresAt) {
			delete(s.entries, state)
		}
	}
}

func (s *oidcStateStore) evictOverflowLocked(limit int) {
	for len(s.entries) > limit {
		oldestState := ""
		var oldestExpiry time.Time

		for state, entry := range s.entries {
			expiry := time.Time{}
			if entry != nil {
				expiry = entry.ExpiresAt
			}
			if oldestState == "" || expiry.Before(oldestExpiry) || (expiry.Equal(oldestExpiry) && state < oldestState) {
				oldestState = state
				oldestExpiry = expiry
			}
		}

		if oldestState == "" {
			return
		}
		delete(s.entries, oldestState)
	}
}

func generateRandomURLString(size int) (string, error) {
	bytes := make([]byte, size)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(bytes), nil
}

func generatePKCEPair() (verifier string, challenge string, err error) {
	buf := make([]byte, 32)
	if _, err = rand.Read(buf); err != nil {
		return "", "", err
	}

	verifier = base64.RawURLEncoding.EncodeToString(buf)
	hash := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(hash[:])
	return verifier, challenge, nil
}
