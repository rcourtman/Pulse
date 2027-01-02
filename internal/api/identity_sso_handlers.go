package api

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/crewjam/saml"
	"github.com/google/uuid"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	internalauth "github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	"github.com/rs/zerolog/log"
)

// Security constants for SSO
const (
	maxProviderIDLength   = 64
	maxProviderNameLength = 128
	maxURLLength          = 2048
	maxRequestBodySize    = 1 << 20 // 1MB
)

var errSSOProviderManaged = errors.New("provider is managed by OIDC environment variables")
var errSSOOIDCOpenIDScopeRequired = errors.New("Include openid in Scopes, or clear Scopes to use the defaults. Nothing was saved.")

// Validate the selection at the Community write boundary, not on load or
// sign-in. Existing malformed selections can be left alone or disabled.
func validateSSOOIDCScopeWrite(next, previous *config.SSOProvider) error {
	if !next.Enabled || next.Type != config.SSOProviderTypeOIDC || next.OIDC == nil || len(next.OIDC.Scopes) == 0 {
		return nil // An empty list uses the existing OpenID Connect defaults.
	}
	if previous != nil && previous.Enabled && previous.Type == next.Type && previous.OIDC != nil &&
		slices.Equal(previous.OIDC.Scopes, next.OIDC.Scopes) {
		return nil // An already enabled legacy provider can round-trip unchanged.
	}
	// The OAuth client joins entries with ASCII spaces. Check exact tokens
	// as sent (not substrings, case-folded values or other whitespace).
	for _, entry := range next.OIDC.Scopes {
		for token := range strings.SplitSeq(entry, " ") {
			if token == "openid" {
				return nil
			}
		}
	}
	return errSSOOIDCOpenIDScopeRequired
}

// providerIDRegex validates provider IDs (alphanumeric, hyphens, underscores)
var providerIDRegex = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}[a-zA-Z0-9]?$`)

// validateProviderID checks if a provider ID is safe and valid
func validateProviderID(id string) bool {
	if id == "" || len(id) > maxProviderIDLength {
		return false
	}
	return providerIDRegex.MatchString(id)
}

// sanitizeProviderName sanitizes a provider name
func sanitizeProviderName(name string) string {
	name = strings.TrimSpace(name)
	if len(name) > maxProviderNameLength {
		// Keep the byte limit, without cutting a valid code point and
		// turning its incomplete suffix into replacement characters below.
		end := maxProviderNameLength
		for end > 0 && !utf8.RuneStart(name[end]) {
			end--
		}
		name = name[:end]
	}
	// Remove control characters
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, name)
	return name
}

// validateURL checks if a URL is valid and uses an allowed scheme
func validateURL(urlStr string, allowedSchemes []string) bool {
	if urlStr == "" || len(urlStr) > maxURLLength {
		return false
	}
	parsed, err := url.ParseRequestURI(urlStr)
	if err != nil {
		return false
	}
	schemeAllowed := false
	for _, scheme := range allowedSchemes {
		if strings.EqualFold(parsed.Scheme, scheme) {
			schemeAllowed = true
			break
		}
	}
	if !schemeAllowed {
		return false
	}

	switch strings.ToLower(parsed.Scheme) {
	case "http", "https":
		_, err := securityutil.NormalizeAbsoluteHTTPURL(urlStr)
		return err == nil
	case "data":
		return parsed.Opaque != ""
	default:
		return false
	}
}

// SSOProviderResponse represents an SSO provider for API responses
type SSOProviderResponse struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Enabled     bool   `json:"enabled"`
	DisplayName string `json:"displayName,omitempty"`
	IconURL     string `json:"iconUrl,omitempty"`
	Priority    int    `json:"priority"`

	// OIDC-specific (only present for OIDC providers)
	OIDCIssuerURL       string                   `json:"oidcIssuerUrl,omitempty"`
	OIDCClientID        string                   `json:"oidcClientId,omitempty"`
	OIDCClientSecretSet bool                     `json:"oidcClientSecretSet,omitempty"`
	OIDCLoginURL        string                   `json:"oidcLoginUrl,omitempty"`
	OIDCCallbackURL     string                   `json:"oidcCallbackUrl,omitempty"`
	OIDC                *SSOProviderOIDCResponse `json:"oidc,omitempty"`

	// SAML-specific (only present for SAML providers)
	SAMLIDPEntityID string                   `json:"samlIdpEntityId,omitempty"`
	SAMLSPEntityID  string                   `json:"samlSpEntityId,omitempty"`
	SAMLMetadataURL string                   `json:"samlMetadataUrl,omitempty"`
	SAMLACSURL      string                   `json:"samlAcsUrl,omitempty"`
	SAML            *SSOProviderSAMLResponse `json:"saml,omitempty"`

	// Common restrictions
	AllowedGroups     []string          `json:"allowedGroups"`
	AllowedDomains    []string          `json:"allowedDomains"`
	AllowedEmails     []string          `json:"allowedEmails"`
	GroupsClaim       string            `json:"groupsClaim,omitempty"`
	GroupRoleMappings map[string]string `json:"groupRoleMappings,omitempty"`
}

type SSOProviderOIDCResponse struct {
	IssuerURL       string   `json:"issuerUrl,omitempty"`
	ClientID        string   `json:"clientId,omitempty"`
	RedirectURL     string   `json:"redirectUrl,omitempty"`
	LogoutURL       string   `json:"logoutUrl,omitempty"`
	Scopes          []string `json:"scopes"`
	ClientSecretSet bool     `json:"clientSecretSet,omitempty"`
}

type SSOProviderSAMLResponse struct {
	IDPMetadataURL    string `json:"idpMetadataUrl,omitempty"`
	IDPMetadataXML    string `json:"idpMetadataXml,omitempty"`
	IDPSSOURL         string `json:"idpSsoUrl,omitempty"`
	IDPEntityID       string `json:"idpEntityId,omitempty"`
	IDPCertificate    string `json:"idpCertificate,omitempty"`
	SPEntityID        string `json:"spEntityId,omitempty"`
	SignRequests      bool   `json:"signRequests,omitempty"`
	AllowIDPInitiated bool   `json:"allowIdpInitiated,omitempty"`
	UsernameAttr      string `json:"usernameAttr,omitempty"`
	EmailAttr         string `json:"emailAttr,omitempty"`
	GroupsAttr        string `json:"groupsAttr,omitempty"`
}

func EmptySSOProviderResponse() SSOProviderResponse {
	return SSOProviderResponse{}.NormalizeCollections()
}

func (r SSOProviderResponse) NormalizeCollections() SSOProviderResponse {
	if r.AllowedGroups == nil {
		r.AllowedGroups = []string{}
	}
	if r.AllowedDomains == nil {
		r.AllowedDomains = []string{}
	}
	if r.AllowedEmails == nil {
		r.AllowedEmails = []string{}
	}
	if r.GroupRoleMappings == nil {
		r.GroupRoleMappings = map[string]string{}
	}
	if r.OIDC != nil && r.OIDC.Scopes == nil {
		r.OIDC.Scopes = []string{}
	}
	return r
}

// SSOProvidersListResponse represents the list of SSO providers
type SSOProvidersListResponse struct {
	Providers              []SSOProviderResponse `json:"providers"`
	DefaultProviderID      string                `json:"defaultProviderId,omitempty"`
	AllowMultipleProviders bool                  `json:"allowMultipleProviders"`
}

func EmptySSOProvidersListResponse() SSOProvidersListResponse {
	return SSOProvidersListResponse{}.NormalizeCollections()
}

func (r SSOProvidersListResponse) NormalizeCollections() SSOProvidersListResponse {
	if r.Providers == nil {
		r.Providers = []SSOProviderResponse{}
	}
	for i := range r.Providers {
		r.Providers[i] = r.Providers[i].NormalizeCollections()
	}
	return r
}

// handleSSOProviders handles listing and creating SSO providers
func (r *Router) handleSSOProviders(w http.ResponseWriter, req *http.Request) {
	switch req.Method {
	case http.MethodGet:
		r.handleListSSOProviders(w, req)
	case http.MethodPost:
		r.handleCreateSSOProvider(w, req)
	default:
		writeErrorResponse(w, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed", nil)
	}
}

// handleSSOProvider handles getting, updating, and deleting a specific SSO provider
func (r *Router) handleSSOProvider(w http.ResponseWriter, req *http.Request) {
	// Extract provider ID from path: /api/security/sso/providers/{id}
	providerID := strings.TrimPrefix(req.URL.Path, "/api/security/sso/providers/")
	providerID = strings.TrimSuffix(providerID, "/")

	if providerID == "" {
		writeErrorResponse(w, http.StatusBadRequest, "missing_id", "Provider ID is required", nil)
		return
	}

	// Security: Validate provider ID format to prevent injection attacks
	if !validateProviderID(providerID) {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_id", "Invalid provider ID format", nil)
		return
	}

	switch req.Method {
	case http.MethodGet:
		r.handleGetSSOProvider(w, req, providerID)
	case http.MethodPut:
		r.handleUpdateSSOProvider(w, req, providerID)
	case http.MethodDelete:
		r.handleDeleteSSOProvider(w, req, providerID)
	default:
		writeErrorResponse(w, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed", nil)
	}
}

// ensureSSOConfig loads the SSO configuration from persistence on first access,
// falling back to an empty config if nothing is persisted, and applies the
// legacy OIDC_* environment provider. A failed load keeps a marked fallback for
// discovery only; management reads and writes use ssoManagementConfig.
//
// The returned configuration is a published snapshot that is never mutated
// afterwards, so callers may read it without holding ssoMu but must not
// modify it. Changes go through commitSSOConfig.
func (r *Router) ensureSSOConfig() *config.SSOConfig {
	r.ssoMu.Lock()
	defer r.ssoMu.Unlock()
	return r.ensureSSOConfigLocked()
}

func (r *Router) ensureSSOConfigLocked() *config.SSOConfig {
	current := r.ssoConfig
	if current == nil {
		if r.persistence != nil {
			cfg, err := r.persistence.LoadSSOConfig()
			if err != nil {
				r.ssoAuthLoadFailed.Store(true)
				log.Error().Err(err).Msg("Failed to load SSO config from persistence. Pulse requires sign-in and SSO sign-in is unavailable until sso.enc can be read: restore sso.enc, or the .encryption.key it was saved with, from a backup of the data directory, check that the Pulse user can read both, then restart Pulse")
			}
			current = cfg
		}

		if current == nil {
			current = config.NewSSOConfig()
		}
	}

	publicURL := ""
	if r.config != nil {
		config.Mu.RLock()
		publicURL = r.config.PublicURL
		config.Mu.RUnlock()
	}
	// The environment provider is rewritten on every call; apply it to a
	// private copy so readers of the previous snapshot never see the write.
	if _, ok := config.LegacyOIDCEnvProvider(publicURL); ok {
		current = current.Clone()
		if config.ApplyLegacyOIDCEnvProvider(current, publicURL) {
			log.Info().Str("provider_id", config.LegacyOIDCProviderID).Msg("Loaded legacy OIDC environment SSO provider")
		}
	}

	r.publishSSOConfigLocked(current)
	setSSOAuthSnapshot(r.config, current)
	setSSOAuthLoadFailed(r.config, r.ssoAuthLoadFailed.Load())
	return current
}

// currentSSOConfig returns the published SSO configuration without loading
// it. The result must be treated as read-only.
func (r *Router) currentSSOConfig() *config.SSOConfig {
	r.ssoMu.RLock()
	defer r.ssoMu.RUnlock()
	return r.ssoConfig
}

// commitSSOConfig applies mutate to a private copy of the SSO configuration,
// persists the copy, and publishes it only when persistence succeeds, so
// concurrent login and status requests never observe a partial edit or an
// unsaved one. A mutate error is returned as applyErr and a persistence
// failure as saveErr; either leaves the published configuration unchanged.
func (r *Router) commitSSOConfig(mutate func(*config.SSOConfig) error) (applyErr, saveErr error) {
	r.ssoMu.Lock()
	defer r.ssoMu.Unlock()

	current := r.ensureSSOConfigLocked()
	if r.ssoAuthLoadFailed.Load() {
		return nil, errSSOConfigUnavailable
	}
	next := current.Clone()
	if err := mutate(next); err != nil {
		return err, nil
	}
	// Both core handlers and private SSO snapshot writes publish here. Reject
	// unsafe new/changed paths before either persistence or live replacement.
	// An unchanged malformed legacy entry can still be disabled, removed or
	// left alone while another provider is edited; this is not a migration.
	for _, provider := range next.Providers {
		if provider.Type != config.SSOProviderTypeSAML || provider.SAML == nil {
			continue
		}
		previous := current.GetProvider(provider.ID)
		if previous != nil && previous.Type == provider.Type && previous.SAML != nil &&
			previous.SAML.SPACSPath == provider.SAML.SPACSPath &&
			previous.SAML.SPMetadataPath == provider.SAML.SPMetadataPath &&
			(!provider.Enabled || previous.Enabled) {
			continue
		}
		if _, err := buildSAMLSPURLs(provider.ID, provider.SAML, ""); err != nil {
			return fmt.Errorf("invalid SAML SP paths for provider %q: %w", provider.ID, err), nil
		}
	}
	// Record the original issuer of every existing provider before an edit or
	// deletion can repoint its ID at another IdP. If a provider is deleted or
	// its issuer config changes while its original issuer cannot be resolved,
	// fail closed so future logins on that ID get issuer-scoped principals.
	for i := range current.Providers {
		prev := &current.Providers[i]
		updated := next.GetProvider(prev.ID)
		retargetedOrRemoved := updated == nil || ssoProviderIssuerChanged(prev, updated)
		r.bindSSOProviderOriginalIssuer(prev, retargetedOrRemoved)
	}
	if err := r.persistSSOConfigLocked(next); err != nil {
		return nil, err
	}
	r.publishSSOConfigLocked(next)
	return nil, nil
}

func ssoProviderIssuerChanged(prev, next *config.SSOProvider) bool {
	if prev == nil || next == nil || prev.Type != next.Type {
		return true
	}
	switch prev.Type {
	case config.SSOProviderTypeOIDC:
		if prev.OIDC == nil || next.OIDC == nil {
			return true
		}
		return strings.TrimSpace(prev.OIDC.IssuerURL) != strings.TrimSpace(next.OIDC.IssuerURL)
	case config.SSOProviderTypeSAML:
		if prev.SAML == nil || next.SAML == nil {
			return true
		}
		return strings.TrimSpace(prev.SAML.IDPEntityID) != strings.TrimSpace(next.SAML.IDPEntityID) ||
			strings.TrimSpace(prev.SAML.IDPMetadataURL) != strings.TrimSpace(next.SAML.IDPMetadataURL) ||
			strings.TrimSpace(prev.SAML.IDPMetadataXML) != strings.TrimSpace(next.SAML.IDPMetadataXML) ||
			strings.TrimSpace(prev.SAML.IDPSSOURL) != strings.TrimSpace(next.SAML.IDPSSOURL)
	default:
		return true
	}
}

func (r *Router) resolveConfiguredSSOProviderIssuer(provider *config.SSOProvider) string {
	if provider == nil {
		return ""
	}
	switch provider.Type {
	case config.SSOProviderTypeOIDC:
		if provider.OIDC != nil {
			if iss := strings.TrimSpace(provider.OIDC.IssuerURL); iss != "" {
				return iss
			}
		}
		if r != nil && r.oidcManager != nil {
			if svc := r.oidcManager.GetService(provider.ID); svc != nil {
				if iss := strings.TrimSpace(svc.snapshot.issuer); iss != "" {
					return iss
				}
			}
		}
	case config.SSOProviderTypeSAML:
		if provider.SAML != nil {
			if iss := strings.TrimSpace(provider.SAML.IDPEntityID); iss != "" {
				return iss
			}
		}
		if r != nil && r.samlManager != nil {
			if svc := r.samlManager.GetService(provider.ID); svc != nil {
				if iss := strings.TrimSpace(svc.GetIDPEntityID()); iss != "" {
					return iss
				}
			}
		}
		if provider.SAML != nil {
			if iss := extractSAMLEntityIDFromXML(provider.SAML.IDPMetadataXML); iss != "" {
				return iss
			}
		}
	}
	return ""
}

func (r *Router) bindSSOProviderOriginalIssuer(provider *config.SSOProvider, failClosedIfUnknown bool) {
	if provider == nil {
		return
	}
	authManager := internalauth.GetManager()
	if authManager == nil {
		return
	}
	bindSSOProviderOriginalIssuer(authManager, provider.Type, provider.ID, r.resolveConfiguredSSOProviderIssuer(provider), failClosedIfUnknown)
}

func (r *Router) ssoAuthenticationLoadFailed() bool {
	return r != nil && r.ssoAuthLoadFailed.Load()
}

func (r *Router) handleListSSOProviders(w http.ResponseWriter, req *http.Request) {
	ssoCfg, ok := r.requireSSOManagementConfig(w, req)
	if !ok {
		return
	}

	response := EmptySSOProvidersListResponse()
	response.DefaultProviderID = ssoCfg.DefaultProviderID
	response.AllowMultipleProviders = ssoCfg.AllowMultipleProviders

	for _, p := range ssoCfg.Providers {
		response.Providers = append(response.Providers, providerToResponse(&p, r.ssoPublicURL(), req))
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response.NormalizeCollections())
}

func (r *Router) handleGetSSOProvider(w http.ResponseWriter, req *http.Request, providerID string) {
	cfg, ok := r.requireSSOManagementConfig(w, req)
	if !ok {
		return
	}
	provider := cfg.GetProvider(providerID)
	if provider == nil {
		writeErrorResponse(w, http.StatusNotFound, "not_found", "Provider not found", nil)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(providerToDetailResponse(provider, r.ssoPublicURL(), req).NormalizeCollections())
}

func (r *Router) handleCreateSSOProvider(w http.ResponseWriter, req *http.Request) {
	if _, ok := r.requireSSOManagementConfig(w, req); !ok {
		return
	}
	var provider config.SSOProvider
	if err := decodeAdminJSONObject(w, req, &provider, maxRequestBodySize); err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload", nil)
		return
	}

	// Generate ID if not provided
	if provider.ID == "" {
		provider.ID = uuid.NewString()
	}

	// Security: Validate provider ID format
	if !validateProviderID(provider.ID) {
		writeErrorResponse(w, http.StatusBadRequest, "validation_error", "Invalid provider ID format", nil)
		return
	}

	// Sanitize provider name
	provider.Name = sanitizeProviderName(provider.Name)
	provider.DisplayName = sanitizeProviderName(provider.DisplayName)

	// Validate provider
	if provider.Name == "" {
		writeErrorResponse(w, http.StatusBadRequest, "validation_error", "Provider name is required", nil)
		return
	}

	if provider.Type != config.SSOProviderTypeOIDC && provider.Type != config.SSOProviderTypeSAML {
		writeErrorResponse(w, http.StatusBadRequest, "validation_error", "Provider type must be 'oidc' or 'saml'", nil)
		return
	}

	// Security: Validate OIDC configuration
	if provider.Type == config.SSOProviderTypeOIDC {
		if provider.OIDC == nil {
			writeErrorResponse(w, http.StatusBadRequest, "validation_error", "OIDC configuration is required", nil)
			return
		}
		if provider.OIDC.IssuerURL != "" && !validateURL(provider.OIDC.IssuerURL, []string{"https", "http"}) {
			writeErrorResponse(w, http.StatusBadRequest, "validation_error", "Invalid OIDC issuer URL", nil)
			return
		}
		if provider.OIDC.RedirectURL != "" && !validateURL(provider.OIDC.RedirectURL, []string{"https", "http"}) {
			writeErrorResponse(w, http.StatusBadRequest, "validation_error", "Invalid OIDC redirect URL", nil)
			return
		}
		if provider.OIDC.LogoutURL != "" && !validateURL(provider.OIDC.LogoutURL, []string{"https", "http"}) {
			writeErrorResponse(w, http.StatusBadRequest, "validation_error", "Invalid OIDC logout URL", nil)
			return
		}
		if provider.OIDC.ClientSecret != "" {
			provider.OIDC.ClientSecretSet = true
		}
	}

	// Security: Validate SAML configuration
	if provider.Type == config.SSOProviderTypeSAML {
		if provider.SAML == nil {
			writeErrorResponse(w, http.StatusBadRequest, "validation_error", "SAML configuration is required", nil)
			return
		}
		if provider.SAML.IDPMetadataURL != "" && !validateURL(provider.SAML.IDPMetadataURL, []string{"https", "http"}) {
			writeErrorResponse(w, http.StatusBadRequest, "validation_error", "Invalid SAML metadata URL", nil)
			return
		}
		if provider.SAML.IDPSSOURL != "" && !validateURL(provider.SAML.IDPSSOURL, []string{"https", "http"}) {
			writeErrorResponse(w, http.StatusBadRequest, "validation_error", "Invalid SAML SSO URL", nil)
			return
		}
		if provider.SAML.IDPSLOURL != "" && !validateURL(provider.SAML.IDPSLOURL, []string{"https", "http"}) {
			writeErrorResponse(w, http.StatusBadRequest, "validation_error", "Invalid SAML SLO URL", nil)
			return
		}
	}

	// Security: Validate icon URL if provided
	if provider.IconURL != "" && !validateURL(provider.IconURL, []string{"https", "http", "data"}) {
		writeErrorResponse(w, http.StatusBadRequest, "validation_error", "Invalid icon URL", nil)
		return
	}

	// Check for duplicate ID
	if r.ensureSSOConfig().GetProvider(provider.ID) != nil {
		writeErrorResponse(w, http.StatusConflict, "duplicate_id", "Provider with this ID already exists", nil)
		return
	}
	if err := validateSSOOIDCScopeWrite(&provider, nil); err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "validation_error", err.Error(), nil)
		return
	}

	// Add and persist the provider; nothing is published if either step fails.
	addErr, saveErr := r.commitSSOConfig(func(cfg *config.SSOConfig) error {
		return cfg.AddProvider(provider)
	})
	if addErr != nil {
		writeErrorResponse(w, http.StatusBadRequest, "add_error", addErr.Error(), nil)
		return
	}
	if saveErr != nil {
		if errors.Is(saveErr, errSSOConfigUnavailable) {
			writeSSOConfigUnavailable(w, req)
			return
		}
		log.Error().Err(saveErr).Msg("Failed to persist SSO configuration")
		writeErrorResponse(w, http.StatusInternalServerError, "save_error", "Failed to save configuration", nil)
		return
	}

	// Initialize SAML provider if applicable
	if provider.Type == config.SSOProviderTypeSAML && provider.Enabled && provider.SAML != nil {
		if err := r.syncSAMLPublicURL(); err != nil {
			log.Warn().Err(err).Str("provider_id", provider.ID).Msg("Failed to synchronize SAML public URL before provider init")
		}
		if err := r.samlManager.InitializeProvider(req.Context(), provider.ID, provider.SAML); err != nil {
			log.Warn().Err(err).Str("provider_id", provider.ID).Msg("Failed to initialize SAML provider (will retry on first use)")
		}
	}

	// Initialize OIDC provider if applicable
	if provider.Type == config.SSOProviderTypeOIDC && provider.Enabled && provider.OIDC != nil {
		if err := r.oidcManager.InitializeProvider(req.Context(), provider.ID, &provider, ""); err != nil {
			log.Warn().Err(err).Str("provider_id", provider.ID).Msg("Failed to initialize OIDC provider (will retry on first use)")
		}
	}

	LogAuditEventForTenant(GetOrgID(req.Context()), "sso_provider_created", "", GetClientIP(req), req.URL.Path, true, "Created provider: "+provider.Name)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(providerToResponse(&provider, r.ssoPublicURL(), req))
}

func (r *Router) handleUpdateSSOProvider(w http.ResponseWriter, req *http.Request, providerID string) {
	// This immutable snapshot is only an early existence/managed-provider check.
	// Omitted fields must merge with the current provider at commit, not with
	// a snapshot taken before a potentially slow request body is read.
	cfg, ok := r.requireSSOManagementConfig(w, req)
	if !ok {
		return
	}
	existing := cfg.GetProvider(providerID)
	if existing == nil {
		writeErrorResponse(w, http.StatusNotFound, "not_found", "Provider not found", nil)
		return
	}
	if existing.RuntimeManaged {
		writeErrorResponse(w, http.StatusConflict, "provider_managed_by_environment", "Provider is managed by OIDC environment variables", nil)
		return
	}

	var updated config.SSOProvider
	data, err := decodeAdminJSONObjectData(w, req, &updated, maxRequestBodySize)
	if err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload", nil)
		return
	}

	// Ensure ID matches
	updated.ID = providerID

	// Sanitize inputs
	updated.Name = sanitizeProviderName(updated.Name)
	updated.DisplayName = sanitizeProviderName(updated.DisplayName)

	if updated.Name == "" {
		writeErrorResponse(w, http.StatusBadRequest, "validation_error", "Provider name is required", nil)
		return
	}

	// Security: Validate URLs for OIDC
	if updated.Type == config.SSOProviderTypeOIDC && updated.OIDC != nil {
		if updated.OIDC.IssuerURL != "" && !validateURL(updated.OIDC.IssuerURL, []string{"https", "http"}) {
			writeErrorResponse(w, http.StatusBadRequest, "validation_error", "Invalid OIDC issuer URL", nil)
			return
		}
		if updated.OIDC.RedirectURL != "" && !validateURL(updated.OIDC.RedirectURL, []string{"https", "http"}) {
			writeErrorResponse(w, http.StatusBadRequest, "validation_error", "Invalid OIDC redirect URL", nil)
			return
		}
		if updated.OIDC.LogoutURL != "" && !validateURL(updated.OIDC.LogoutURL, []string{"https", "http"}) {
			writeErrorResponse(w, http.StatusBadRequest, "validation_error", "Invalid OIDC logout URL", nil)
			return
		}
	}

	// Security: Validate URLs for SAML
	if updated.Type == config.SSOProviderTypeSAML && updated.SAML != nil {
		if updated.SAML.IDPMetadataURL != "" && !validateURL(updated.SAML.IDPMetadataURL, []string{"https", "http"}) {
			writeErrorResponse(w, http.StatusBadRequest, "validation_error", "Invalid SAML metadata URL", nil)
			return
		}
		if updated.SAML.IDPSSOURL != "" && !validateURL(updated.SAML.IDPSSOURL, []string{"https", "http"}) {
			writeErrorResponse(w, http.StatusBadRequest, "validation_error", "Invalid SAML SSO URL", nil)
			return
		}
		if updated.SAML.IDPSLOURL != "" && !validateURL(updated.SAML.IDPSLOURL, []string{"https", "http"}) {
			writeErrorResponse(w, http.StatusBadRequest, "validation_error", "Invalid SAML SLO URL", nil)
			return
		}
	}

	// Security: Validate icon URL if provided
	if updated.IconURL != "" && !validateURL(updated.IconURL, []string{"https", "http", "data"}) {
		writeErrorResponse(w, http.StatusBadRequest, "validation_error", "Invalid icon URL", nil)
		return
	}

	// Merge retained settings and persist under the same configuration lock.
	// Reading the body and validating supplied URLs never holds this lock.
	updateErr, saveErr := r.commitSSOConfig(func(cfg *config.SSOConfig) error {
		current := cfg.GetProvider(providerID)
		if current == nil {
			return fmt.Errorf("provider with id %q not found", providerID)
		}
		if current.RuntimeManaged {
			return errSSOProviderManaged
		}
		previous := *current
		if err := mergeSSOProviderUpdate(data, &updated, current); err != nil {
			return err
		}
		if err := validateSSOOIDCScopeWrite(&updated, current); err != nil {
			return err
		}
		// UpdateProvider replaces the slice element current points at. Retain
		// its prior value for the post-commit service lifecycle comparison.
		existing = &previous
		return cfg.UpdateProvider(updated)
	})
	if updateErr != nil {
		if errors.Is(updateErr, errSSOProviderManaged) {
			writeErrorResponse(w, http.StatusConflict, "provider_managed_by_environment", "Provider is managed by OIDC environment variables", nil)
			return
		}
		if errors.Is(updateErr, errSSOOIDCOpenIDScopeRequired) || errors.Is(updateErr, errSSOIssuerNeedsSecret) {
			writeErrorResponse(w, http.StatusBadRequest, "validation_error", updateErr.Error(), nil)
			return
		}
		writeErrorResponse(w, http.StatusBadRequest, "update_error", updateErr.Error(), nil)
		return
	}
	if saveErr != nil {
		if errors.Is(saveErr, errSSOConfigUnavailable) {
			writeSSOConfigUnavailable(w, req)
			return
		}
		log.Error().Err(saveErr).Msg("Failed to persist SSO configuration")
		writeErrorResponse(w, http.StatusInternalServerError, "save_error", "Failed to save configuration", nil)
		return
	}

	// Clean up stale services when the provider type changed
	if existing.Type != updated.Type {
		if existing.Type == config.SSOProviderTypeSAML {
			r.samlManager.RemoveProvider(updated.ID)
		}
		if existing.Type == config.SSOProviderTypeOIDC {
			r.oidcManager.RemoveService(updated.ID)
		}
	}

	// Presentation-only saves must not discard the live service's pending
	// login/logout bindings. Compare the effective config, after preservation.
	presentationOnly := ssoPresentationOnlyUpdate(*existing, updated)

	// Re-initialize SAML provider if applicable
	if updated.Type == config.SSOProviderTypeSAML && updated.SAML != nil {
		if updated.Enabled {
			if err := r.syncSAMLPublicURL(); err != nil {
				log.Warn().Err(err).Str("provider_id", updated.ID).Msg("Failed to synchronize SAML public URL before provider re-init")
			}
			if !presentationOnly || r.samlManager.GetService(updated.ID) == nil {
				if err := r.samlManager.InitializeProvider(req.Context(), updated.ID, updated.SAML); err != nil {
					log.Warn().Err(err).Str("provider_id", updated.ID).Msg("Failed to re-initialize SAML provider")
				}
			}
		} else {
			r.samlManager.RemoveProvider(updated.ID)
		}
	}

	// Re-initialize OIDC provider if applicable
	if updated.Type == config.SSOProviderTypeOIDC {
		if updated.Enabled && updated.OIDC != nil {
			if !presentationOnly || r.oidcManager.GetService(updated.ID) == nil {
				if err := r.oidcManager.InitializeProvider(req.Context(), updated.ID, &updated, ""); err != nil {
					log.Warn().Err(err).Str("provider_id", updated.ID).Msg("Failed to re-initialize OIDC provider")
				}
			}
		} else {
			r.oidcManager.RemoveService(updated.ID)
		}
	}

	LogAuditEventForTenant(GetOrgID(req.Context()), "sso_provider_updated", "", GetClientIP(req), req.URL.Path, true, "Updated provider: "+updated.Name)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(providerToResponse(&updated, r.ssoPublicURL(), req))
}

func (r *Router) handleDeleteSSOProvider(w http.ResponseWriter, req *http.Request, providerID string) {
	cfg, ok := r.requireSSOManagementConfig(w, req)
	if !ok {
		return
	}
	existing := cfg.GetProvider(providerID)
	if existing == nil {
		writeErrorResponse(w, http.StatusNotFound, "not_found", "Provider not found", nil)
		return
	}
	if existing.RuntimeManaged {
		writeErrorResponse(w, http.StatusConflict, "provider_managed_by_environment", "Provider is managed by OIDC environment variables", nil)
		return
	}

	// Remove and persist; nothing is published if either step fails.
	removeErr, saveErr := r.commitSSOConfig(func(cfg *config.SSOConfig) error {
		return cfg.RemoveProvider(providerID)
	})
	if removeErr != nil {
		writeErrorResponse(w, http.StatusBadRequest, "remove_error", removeErr.Error(), nil)
		return
	}
	if saveErr != nil {
		if errors.Is(saveErr, errSSOConfigUnavailable) {
			writeSSOConfigUnavailable(w, req)
			return
		}
		log.Error().Err(saveErr).Msg("Failed to persist SSO configuration")
		writeErrorResponse(w, http.StatusInternalServerError, "save_error", "Failed to save configuration", nil)
		return
	}

	// Remove SAML service if applicable
	if existing.Type == config.SSOProviderTypeSAML {
		r.samlManager.RemoveProvider(providerID)
	}

	// Remove OIDC service if applicable
	if existing.Type == config.SSOProviderTypeOIDC {
		r.oidcManager.RemoveService(providerID)
	}

	LogAuditEventForTenant(GetOrgID(req.Context()), "sso_provider_deleted", "", GetClientIP(req), req.URL.Path, true, "Deleted provider: "+existing.Name)

	w.WriteHeader(http.StatusNoContent)
}

// saveSSOConfig persists the published SSO configuration as it stands.
func (r *Router) saveSSOConfig() error {
	r.ssoMu.Lock()
	defer r.ssoMu.Unlock()
	return r.persistSSOConfigLocked(r.ssoConfig)
}

func (r *Router) persistSSOConfigLocked(cfg *config.SSOConfig) error {
	if r.ssoAuthLoadFailed.Load() {
		return errSSOConfigUnavailable
	}
	if r.persistence != nil {
		if err := r.persistence.SaveSSOConfig(cfg); err != nil {
			return err
		}
	}
	setSSOAuthSnapshot(r.config, cfg)
	return nil
}

// ssoResponseBaseURL resolves the base URL used to build the callback, login,
// metadata and ACS URLs handed to administrators for registration with their
// IdP. A configured public URL stays authoritative; otherwise the URL is
// derived from the inbound request, which by definition arrived over an address
// that reaches Pulse. Returns "" when neither source yields a host, so callers
// emit no URL at all rather than a localhost guess that fails at the IdP.
func ssoResponseBaseURL(publicURL string, req *http.Request) string {
	if configured := strings.TrimRight(strings.TrimSpace(publicURL), "/"); configured != "" {
		normalized, err := normalizeSAMLBaseURL(configured)
		if err != nil {
			return "" // Invalid configured authority must not fall back to an inbound Host.
		}
		return normalized
	}
	return requestOriginBaseURL(req)
}

// ssoPublicURL reads the captured/configured public base without racing the
// first authenticated request's public-URL detection or config.Mu writers.
func (r *Router) ssoPublicURL() string {
	if r == nil || r.config == nil {
		return ""
	}
	r.publicURLMu.Lock()
	defer r.publicURLMu.Unlock()
	config.Mu.RLock()
	defer config.Mu.RUnlock()
	return r.config.PublicURL
}

func providerToResponse(p *config.SSOProvider, publicURL string, req *http.Request) SSOProviderResponse {
	resp := EmptySSOProviderResponse()
	resp.ID = p.ID
	resp.Name = p.Name
	resp.Type = string(p.Type)
	resp.Enabled = p.Enabled
	resp.DisplayName = p.DisplayName
	resp.IconURL = p.IconURL
	resp.Priority = p.Priority
	resp.AllowedGroups = p.AllowedGroups
	resp.AllowedDomains = p.AllowedDomains
	resp.AllowedEmails = p.AllowedEmails
	resp.GroupsClaim = p.GroupsClaim
	resp.GroupRoleMappings = p.GroupRoleMappings

	if resp.DisplayName == "" {
		resp.DisplayName = p.Name
	}

	baseURL := ssoResponseBaseURL(publicURL, req)

	if p.Type == config.SSOProviderTypeOIDC && p.OIDC != nil {
		resp.OIDCIssuerURL = p.OIDC.IssuerURL
		resp.OIDCClientID = p.OIDC.ClientID
		resp.OIDCClientSecretSet = p.OIDC.ClientSecretSet || p.OIDC.ClientSecret != ""
		if baseURL != "" {
			resp.OIDCLoginURL = baseURL + "/api/oidc/" + p.ID + "/login"
		}
		resp.OIDCCallbackURL = buildSSOOIDCCallbackURL(req, p.ID, p.OIDC.RedirectURL, publicURL)
	}

	if p.Type == config.SSOProviderTypeSAML && p.SAML != nil {
		resp.SAMLIDPEntityID = p.SAML.IDPEntityID
		if resp.SAMLIDPEntityID == "" {
			resp.SAMLIDPEntityID = p.SAML.IDPIssuer
		}
		resp.SAMLSPEntityID = p.SAML.SPEntityID
		if baseURL != "" {
			if endpoints, err := buildSAMLSPURLs(p.ID, p.SAML, baseURL); err == nil {
				resp.SAMLSPEntityID = endpoints.entityID
				resp.SAMLMetadataURL = endpoints.metadata.String()
				resp.SAMLACSURL = endpoints.acs.String()
			}
		}
	}

	return resp.NormalizeCollections()
}

func providerToDetailResponse(p *config.SSOProvider, publicURL string, req *http.Request) SSOProviderResponse {
	resp := providerToResponse(p, publicURL, req)

	if p.Type == config.SSOProviderTypeOIDC && p.OIDC != nil {
		resp.OIDC = &SSOProviderOIDCResponse{
			IssuerURL:       p.OIDC.IssuerURL,
			ClientID:        p.OIDC.ClientID,
			RedirectURL:     p.OIDC.RedirectURL,
			LogoutURL:       p.OIDC.LogoutURL,
			Scopes:          append([]string{}, p.OIDC.Scopes...),
			ClientSecretSet: p.OIDC.ClientSecretSet || p.OIDC.ClientSecret != "",
		}
	}

	if p.Type == config.SSOProviderTypeSAML && p.SAML != nil {
		resp.SAML = &SSOProviderSAMLResponse{
			IDPMetadataURL:    p.SAML.IDPMetadataURL,
			IDPMetadataXML:    p.SAML.IDPMetadataXML,
			IDPSSOURL:         p.SAML.IDPSSOURL,
			IDPEntityID:       p.SAML.IDPEntityID,
			IDPCertificate:    p.SAML.IDPCertificate,
			SPEntityID:        p.SAML.SPEntityID,
			SignRequests:      p.SAML.SignRequests,
			AllowIDPInitiated: p.SAML.AllowIDPInitiated,
			UsernameAttr:      p.SAML.UsernameAttr,
			EmailAttr:         p.SAML.EmailAttr,
			GroupsAttr:        p.SAML.GroupsAttr,
		}
	}

	return resp.NormalizeCollections()
}

// ============================================================================
// SSO Provider Connection Testing
// ============================================================================

const (
	maxTestRequestBodySize = 32 * 1024 // 32KB
	testConnectionTimeout  = 30 * time.Second
)

// SSOTestRequest represents a request to test SSO provider configuration
type SSOTestRequest struct {
	Type string          `json:"type"` // "saml" or "oidc"
	SAML *SAMLTestConfig `json:"saml,omitempty"`
	OIDC *OIDCTestConfig `json:"oidc,omitempty"`
}

// SAMLTestConfig contains SAML configuration to test
type SAMLTestConfig struct {
	IDPMetadataURL string `json:"idpMetadataUrl,omitempty"`
	IDPMetadataXML string `json:"idpMetadataXml,omitempty"`
	IDPSSOURL      string `json:"idpSsoUrl,omitempty"`
	IDPSLOURL      string `json:"idpSloUrl,omitempty"`
	IDPCertificate string `json:"idpCertificate,omitempty"`
}

// OIDCTestConfig contains OIDC configuration to test
type OIDCTestConfig struct {
	IssuerURL string `json:"issuerUrl"`
	ClientID  string `json:"clientId,omitempty"`
}

// SSOTestResponse represents the result of a connection test
type SSOTestResponse struct {
	Success bool            `json:"success"`
	Message string          `json:"message"`
	Error   string          `json:"error,omitempty"`
	Details *SSOTestDetails `json:"details,omitempty"`
}

func (r SSOTestResponse) NormalizeCollections() SSOTestResponse {
	if r.Details != nil {
		normalized := r.Details.NormalizeCollections()
		r.Details = &normalized
	}
	return r
}

// SSOTestDetails contains detailed information about the tested provider
type SSOTestDetails struct {
	Type         string            `json:"type"`
	EntityID     string            `json:"entityId,omitempty"`
	SSOURL       string            `json:"ssoUrl,omitempty"`
	SLOURL       string            `json:"sloUrl,omitempty"`
	Certificates []CertificateInfo `json:"certificates"`
	// OIDC-specific
	TokenEndpoint    string   `json:"tokenEndpoint,omitempty"`
	UserinfoEndpoint string   `json:"userinfoEndpoint,omitempty"`
	JWKSURI          string   `json:"jwksUri,omitempty"`
	SupportedScopes  []string `json:"supportedScopes"`
}

func (d SSOTestDetails) NormalizeCollections() SSOTestDetails {
	if d.Certificates == nil {
		d.Certificates = []CertificateInfo{}
	}
	if d.SupportedScopes == nil {
		d.SupportedScopes = []string{}
	}
	return d
}

// CertificateInfo contains certificate details
type CertificateInfo struct {
	Subject   string    `json:"subject"`
	Issuer    string    `json:"issuer"`
	NotBefore time.Time `json:"notBefore"`
	NotAfter  time.Time `json:"notAfter"`
	IsExpired bool      `json:"isExpired"`
}

// handleTestSSOProvider tests an SSO provider configuration
func (r *Router) handleTestSSOProvider(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		writeErrorResponse(w, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed", nil)
		return
	}

	// Rate limiting
	clientIP := GetClientIP(req)
	if !authLimiter.Allow(clientIP) {
		writeErrorResponse(w, http.StatusTooManyRequests, "rate_limited", "Too many requests", nil)
		return
	}

	body, err := io.ReadAll(io.LimitReader(req.Body, maxTestRequestBodySize))
	if err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "read_error", "Failed to read request body", nil)
		return
	}

	var testReq SSOTestRequest
	if err := json.Unmarshal(body, &testReq); err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload", nil)
		return
	}

	// Validate request
	if testReq.Type != "saml" && testReq.Type != "oidc" {
		writeErrorResponse(w, http.StatusBadRequest, "validation_error", "Type must be 'saml' or 'oidc'", nil)
		return
	}

	var response SSOTestResponse

	ctx, cancel := context.WithTimeout(req.Context(), testConnectionTimeout)
	defer cancel()

	switch testReq.Type {
	case "saml":
		response = r.testSAMLConnection(ctx, testReq.SAML)
	case "oidc":
		response = r.testOIDCConnection(ctx, testReq.OIDC)
	}

	LogAuditEventForTenant(GetOrgID(req.Context()), "sso_provider_test", "", clientIP, req.URL.Path, response.Success,
		"Tested "+testReq.Type+" provider connection")

	w.Header().Set("Content-Type", "application/json")
	if response.Success {
		w.WriteHeader(http.StatusOK)
	} else {
		w.WriteHeader(http.StatusBadRequest)
	}
	json.NewEncoder(w).Encode(response.NormalizeCollections())
}

func (r *Router) testSAMLConnection(ctx context.Context, cfg *SAMLTestConfig) SSOTestResponse {
	if cfg == nil {
		return SSOTestResponse{
			Success: false,
			Message: "SAML configuration is required",
			Error:   "missing_config",
		}
	}

	// Need at least one source of metadata
	if cfg.IDPMetadataURL == "" && cfg.IDPMetadataXML == "" && cfg.IDPSSOURL == "" {
		return SSOTestResponse{
			Success: false,
			Message: "Provide IdP Metadata URL, XML, or SSO URL",
			Error:   "missing_metadata",
		}
	}

	// Validate URLs
	if cfg.IDPMetadataURL != "" && !validateURL(cfg.IDPMetadataURL, []string{"https", "http"}) {
		return SSOTestResponse{
			Success: false,
			Message: "Invalid metadata URL format",
			Error:   "invalid_url",
		}
	}

	var metadata *saml.EntityDescriptor
	var rawXML []byte
	var err error

	httpClient := newTestHTTPClient()

	if cfg.IDPMetadataURL != "" {
		rawXML, metadata, err = fetchSAMLMetadataFromURL(ctx, httpClient, cfg.IDPMetadataURL)
		if err != nil {
			log.Error().Err(err).Msg("SSO test: failed to fetch SAML metadata from URL")
			return SSOTestResponse{
				Success: false,
				Message: "Failed to fetch metadata from URL",
				Error:   "fetch_failed",
			}
		}
	} else if cfg.IDPMetadataXML != "" {
		rawXML = []byte(cfg.IDPMetadataXML)
		metadata, err = parseSAMLMetadataXML(rawXML)
		if err != nil {
			log.Error().Err(err).Msg("SSO test: failed to parse SAML metadata XML")
			return SSOTestResponse{
				Success: false,
				Message: "Failed to parse metadata XML",
				Error:   "parse_failed",
			}
		}
	} else {
		// Manual configuration - just validate the SSO URL
		if !validateURL(cfg.IDPSSOURL, []string{"https", "http"}) {
			return SSOTestResponse{
				Success: false,
				Message: "Invalid SSO URL format",
				Error:   "invalid_url",
			}
		}
		if cfg.IDPSLOURL != "" && !validateURL(cfg.IDPSLOURL, []string{"https", "http"}) {
			return SSOTestResponse{
				Success: false,
				Message: "Invalid SLO URL format",
				Error:   "invalid_url",
			}
		}
		return SSOTestResponse{
			Success: true,
			Message: "Only the SAML SSO URL format was checked. Certificates and sign-in have not been tested.",
			Details: &SSOTestDetails{
				Type:   "saml",
				SSOURL: cfg.IDPSSOURL,
			},
		}
	}

	// Extract details from metadata
	details := &SSOTestDetails{
		Type:     "saml",
		EntityID: metadata.EntityID,
	}

	// Extract SSO URL
	if len(metadata.IDPSSODescriptors) > 0 {
		idpDesc := metadata.IDPSSODescriptors[0]
		for _, sso := range idpDesc.SingleSignOnServices {
			if sso.Binding == saml.HTTPPostBinding || sso.Binding == saml.HTTPRedirectBinding {
				details.SSOURL = sso.Location
				break
			}
		}
		// Extract SLO URL
		for _, slo := range idpDesc.SingleLogoutServices {
			details.SLOURL = slo.Location
			break
		}
		// Extract certificates
		for _, kd := range idpDesc.KeyDescriptors {
			if kd.Use == "signing" || kd.Use == "" {
				for _, x509Cert := range kd.KeyInfo.X509Data.X509Certificates {
					certInfo := extractCertificateInfo(x509Cert.Data)
					if certInfo != nil {
						details.Certificates = append(details.Certificates, *certInfo)
					}
				}
			}
		}
	}

	_ = rawXML // Used for metadata preview endpoint

	// Parsing XML alone does not establish that it describes an IdP with a
	// supported SSO endpoint. Do not present incomplete or unsafe metadata as
	// a successful diagnostic, or fall back to unrelated manual settings.
	// This is a format/evidence check only: do not contact the SSO endpoint
	// or change the sign-in service's certificate or authentication policy.
	if strings.TrimSpace(details.EntityID) == "" || !validateURL(details.SSOURL, []string{"https", "http"}) {
		return SSOTestResponse{
			Message: "The SAML test did not identify an IdP and a usable SSO URL. Check the IdP metadata or manual SSO URL, then test again. Sign-in has not been tested.",
			Error:   "metadata_incomplete",
		}
	}

	message := "SAML metadata includes an IdP identity and an SSO URL. Sign-in has not been tested."
	if len(details.Certificates) == 0 {
		// Report what Test could read, not whether the IdP has a key or sign-in will work.
		message = "No signing certificate could be read from the IdP metadata. Check that it includes an X.509 signing certificate. Sign-in has not been tested."
	}
	return SSOTestResponse{
		Success: true,
		Message: message,
		Details: details,
	}
}

func (r *Router) testOIDCConnection(ctx context.Context, cfg *OIDCTestConfig) SSOTestResponse {
	if cfg == nil {
		return SSOTestResponse{
			Success: false,
			Message: "OIDC configuration is required",
			Error:   "missing_config",
		}
	}

	if cfg.IssuerURL == "" {
		return SSOTestResponse{
			Success: false,
			Message: "Issuer URL is required",
			Error:   "missing_issuer",
		}
	}

	if !validateURL(cfg.IssuerURL, []string{"https", "http"}) {
		return SSOTestResponse{
			Success: false,
			Message: "Invalid issuer URL format",
			Error:   "invalid_url",
		}
	}

	// Fetch OIDC discovery document
	issuerURL, err := securityutil.NormalizeHTTPBaseURL(cfg.IssuerURL, "")
	if err != nil {
		log.Error().Err(err).Msg("OIDC test: invalid issuer URL")
		return SSOTestResponse{
			Success: false,
			Message: "Invalid issuer URL format",
			Error:   "invalid_url",
		}
	}
	discoveryURL := securityutil.AppendURLPath(issuerURL, ".well-known", "openid-configuration")

	httpClient := newTestHTTPClient()
	req, err := securityutil.NewValidatedRequestWithContext(ctx, http.MethodGet, discoveryURL, nil)
	if err != nil {
		log.Error().Err(err).Msg("OIDC test: failed to create discovery request")
		return SSOTestResponse{
			Success: false,
			Message: "Failed to create discovery request",
			Error:   "request_failed",
		}
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		log.Error().Err(err).Msg("OIDC test: failed to fetch discovery document")
		return SSOTestResponse{
			Success: false,
			Message: "Failed to fetch OIDC discovery document",
			Error:   "fetch_failed",
		}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		// The reason phrase is supplied by the provider or an intervening proxy.
		// Do not reflect it (or response headers/body) into Settings diagnostics.
		return SSOTestResponse{
			Success: false,
			Message: "OIDC discovery returned an unexpected HTTP status. Check the Issuer URL and the provider or proxy's access settings. Nothing was saved; sign-in was not tested.",
			Error:   fmt.Sprintf("HTTP %d", resp.StatusCode),
		}
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		log.Error().Err(err).Msg("OIDC test: failed to read discovery response")
		return SSOTestResponse{
			Success: false,
			Message: "Failed to read discovery response",
			Error:   "read_failed",
		}
	}

	var discovery struct {
		Issuer                string   `json:"issuer"`
		AuthorizationEndpoint string   `json:"authorization_endpoint"`
		TokenEndpoint         string   `json:"token_endpoint"`
		UserinfoEndpoint      string   `json:"userinfo_endpoint"`
		JWKSURI               string   `json:"jwks_uri"`
		ScopesSupported       []string `json:"scopes_supported"`
	}

	if err := json.Unmarshal(body, &discovery); err != nil {
		log.Error().Err(err).Msg("OIDC test: failed to parse discovery document")
		return SSOTestResponse{
			Success: false,
			Message: "Failed to parse discovery document",
			Error:   "parse_failed",
		}
	}

	// Normal sign-in uses oidc.NewProvider, which requires the discovery issuer
	// to equal the configured issuer byte-for-byte. Do not normalise this
	// identity comparison just because the fetch URL has been normalised.
	if discovery.Issuer == "" {
		return SSOTestResponse{
			Success: false,
			Message: "OIDC discovery did not return an issuer. Sign-in requires an exact issuer match.",
			Error:   "missing_discovery_issuer",
		}
	}
	if discovery.Issuer != cfg.IssuerURL {
		return SSOTestResponse{
			Success: false,
			Message: "OIDC discovery issuer does not exactly match the Issuer URL. Check the URL, including any trailing slash.",
			Error:   "issuer_mismatch",
		}
	}

	details := &SSOTestDetails{
		Type:             "oidc",
		EntityID:         discovery.Issuer,
		TokenEndpoint:    discovery.TokenEndpoint,
		UserinfoEndpoint: discovery.UserinfoEndpoint,
		JWKSURI:          discovery.JWKSURI,
		SupportedScopes:  discovery.ScopesSupported,
	}

	// An issuer match is useful even when discovery is incomplete. Keep the
	// observed details and name missing fields without claiming a sign-in check.
	if strings.TrimSpace(details.TokenEndpoint) == "" {
		details.TokenEndpoint = ""
	}
	if strings.TrimSpace(details.JWKSURI) == "" {
		details.JWKSURI = ""
	}
	message := "OIDC discovery succeeded with an exact issuer match."
	switch {
	case details.TokenEndpoint == "" && details.JWKSURI == "":
		message = "Token and signing-key URLs missing."
	case details.TokenEndpoint == "":
		message = "No token endpoint in discovery."
	case details.JWKSURI == "":
		message = "No signing-key URL in discovery."
	}
	return SSOTestResponse{
		Success: true,
		Message: message + " Client credentials and sign-in have not been tested.",
		Details: details,
	}
}

// ============================================================================
// SSO Metadata Preview
// ============================================================================

// MetadataPreviewRequest represents a request to preview IdP metadata
type MetadataPreviewRequest struct {
	Type        string `json:"type"` // "saml"
	MetadataURL string `json:"metadataUrl,omitempty"`
	MetadataXML string `json:"metadataXml,omitempty"`
}

// MetadataPreviewResponse contains the metadata preview
type MetadataPreviewResponse struct {
	XML    string              `json:"xml"`
	Parsed *ParsedMetadataInfo `json:"parsed"`
}

func EmptyMetadataPreviewResponse() MetadataPreviewResponse {
	return MetadataPreviewResponse{}.NormalizeCollections()
}

func (r MetadataPreviewResponse) NormalizeCollections() MetadataPreviewResponse {
	if r.Parsed != nil {
		normalized := r.Parsed.NormalizeCollections()
		r.Parsed = &normalized
	}
	return r
}

// ParsedMetadataInfo contains parsed metadata information
type ParsedMetadataInfo struct {
	EntityID      string            `json:"entityId"`
	SSOURL        string            `json:"ssoUrl,omitempty"`
	SLOURL        string            `json:"sloUrl,omitempty"`
	Certificates  []CertificateInfo `json:"certificates"`
	NameIDFormats []string          `json:"nameIdFormats"`
}

func (p ParsedMetadataInfo) NormalizeCollections() ParsedMetadataInfo {
	if p.Certificates == nil {
		p.Certificates = []CertificateInfo{}
	}
	if p.NameIDFormats == nil {
		p.NameIDFormats = []string{}
	}
	return p
}

// handleMetadataPreview fetches and displays IdP metadata
func (r *Router) handleMetadataPreview(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		writeErrorResponse(w, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed", nil)
		return
	}

	// Rate limiting
	clientIP := GetClientIP(req)
	if !authLimiter.Allow(clientIP) {
		writeErrorResponse(w, http.StatusTooManyRequests, "rate_limited", "Too many requests", nil)
		return
	}

	body, err := io.ReadAll(io.LimitReader(req.Body, maxTestRequestBodySize))
	if err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "read_error", "Failed to read request body", nil)
		return
	}

	var previewReq MetadataPreviewRequest
	if err := json.Unmarshal(body, &previewReq); err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_json", "Invalid JSON payload", nil)
		return
	}

	if previewReq.Type != "saml" {
		writeErrorResponse(w, http.StatusBadRequest, "validation_error", "Only SAML metadata preview is supported", nil)
		return
	}

	if previewReq.MetadataURL == "" && previewReq.MetadataXML == "" {
		writeErrorResponse(w, http.StatusBadRequest, "validation_error", "Provide either metadataUrl or metadataXml", nil)
		return
	}

	ctx, cancel := context.WithTimeout(req.Context(), testConnectionTimeout)
	defer cancel()

	var rawXML []byte
	var metadata *saml.EntityDescriptor

	httpClient := newTestHTTPClient()

	if previewReq.MetadataURL != "" {
		if !validateURL(previewReq.MetadataURL, []string{"https", "http"}) {
			writeErrorResponse(w, http.StatusBadRequest, "validation_error", "Invalid metadata URL", nil)
			return
		}
		rawXML, metadata, err = fetchSAMLMetadataFromURL(ctx, httpClient, previewReq.MetadataURL)
		if err != nil {
			log.Error().Err(err).Str("url", previewReq.MetadataURL).Msg("Failed to fetch SAML metadata")
			writeErrorResponse(w, http.StatusBadRequest, "fetch_error", "Failed to fetch metadata from the provided URL", nil)
			return
		}
	} else {
		rawXML = []byte(previewReq.MetadataXML)
		metadata, err = parseSAMLMetadataXML(rawXML)
		if err != nil {
			log.Error().Err(err).Msg("Failed to parse SAML metadata XML")
			writeErrorResponse(w, http.StatusBadRequest, "parse_error", "Failed to parse metadata XML", nil)
			return
		}
	}

	// Build parsed info
	parsed := &ParsedMetadataInfo{
		EntityID: metadata.EntityID,
	}

	if len(metadata.IDPSSODescriptors) > 0 {
		idpDesc := metadata.IDPSSODescriptors[0]

		// Extract SSO URL
		for _, sso := range idpDesc.SingleSignOnServices {
			if sso.Binding == saml.HTTPPostBinding || sso.Binding == saml.HTTPRedirectBinding {
				parsed.SSOURL = sso.Location
				break
			}
		}

		// Extract SLO URL
		for _, slo := range idpDesc.SingleLogoutServices {
			parsed.SLOURL = slo.Location
			break
		}

		// Extract NameID formats
		for _, nid := range idpDesc.NameIDFormats {
			parsed.NameIDFormats = append(parsed.NameIDFormats, string(nid))
		}

		// Extract certificates
		for _, kd := range idpDesc.KeyDescriptors {
			if kd.Use == "signing" || kd.Use == "" {
				for _, x509Cert := range kd.KeyInfo.X509Data.X509Certificates {
					certInfo := extractCertificateInfo(x509Cert.Data)
					if certInfo != nil {
						parsed.Certificates = append(parsed.Certificates, *certInfo)
					}
				}
			}
		}
	}

	// Format XML for display
	formattedXML := formatXML(rawXML)

	response := EmptyMetadataPreviewResponse()
	response.XML = formattedXML
	response.Parsed = parsed

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response.NormalizeCollections())
}

// ============================================================================
// Helper Functions
// ============================================================================

func newTestHTTPClient() *http.Client {
	return newSSOHTTPClient(testConnectionTimeout, nil)
}

func fetchSAMLMetadataFromURL(ctx context.Context, client *http.Client, metadataURL string) ([]byte, *saml.EntityDescriptor, error) {
	targetURL, err := validateSSOFetchURL(ctx, metadataURL)
	if err != nil {
		return nil, nil, err
	}

	req, err := securityutil.NewValidatedRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, nil, err
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("metadata request returned status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20)) // 1MB limit
	if err != nil {
		return nil, nil, err
	}

	metadata, err := parseSAMLMetadataXML(body)
	if err != nil {
		return nil, nil, err
	}

	return body, metadata, nil
}

func parseSAMLMetadataXML(data []byte) (*saml.EntityDescriptor, error) {
	var metadata saml.EntityDescriptor
	if err := xml.Unmarshal(data, &metadata); err != nil {
		// Try parsing as EntitiesDescriptor
		var entities saml.EntitiesDescriptor
		if err2 := xml.Unmarshal(data, &entities); err2 != nil {
			return nil, fmt.Errorf("failed to parse metadata: %v", err)
		}
		if len(entities.EntityDescriptors) == 0 {
			return nil, fmt.Errorf("no entity descriptors found in metadata")
		}
		metadata = entities.EntityDescriptors[0]
	}
	return &metadata, nil
}

func extractCertificateInfo(certData string) *CertificateInfo {
	// Remove whitespace and decode base64
	certData = strings.ReplaceAll(certData, "\n", "")
	certData = strings.ReplaceAll(certData, "\r", "")
	certData = strings.ReplaceAll(certData, " ", "")

	// Try to decode as PEM first
	var derBytes []byte
	block, _ := pem.Decode([]byte(certData))
	if block != nil {
		derBytes = block.Bytes
	} else {
		// Assume it's base64 encoded DER
		var err error
		derBytes, err = base64Decode(certData)
		if err != nil {
			return nil
		}
	}

	cert, err := x509.ParseCertificate(derBytes)
	if err != nil {
		return nil
	}

	return &CertificateInfo{
		Subject:   cert.Subject.String(),
		Issuer:    cert.Issuer.String(),
		NotBefore: cert.NotBefore,
		NotAfter:  cert.NotAfter,
		IsExpired: time.Now().After(cert.NotAfter),
	}
}

func base64Decode(s string) ([]byte, error) {
	// Try standard base64 first
	decoded, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		// Try URL-safe base64
		decoded, err = base64.URLEncoding.DecodeString(s)
	}
	return decoded, err
}

func formatXML(data []byte) string {
	// Try to pretty-print the XML
	var buf strings.Builder
	decoder := xml.NewDecoder(strings.NewReader(string(data)))
	encoder := xml.NewEncoder(&buf)
	encoder.Indent("", "  ")

	for {
		token, err := decoder.Token()
		if err != nil {
			break
		}
		if err := encoder.EncodeToken(token); err != nil {
			// Fall back to original
			return string(data)
		}
	}
	encoder.Flush()

	if buf.Len() > 0 {
		return buf.String()
	}
	return string(data)
}

var errSSOCallbackPolicyChanged = errors.New("SSO callback provider policy changed")

// publishSSOConfigLocked fences callbacks against successful policy changes.
// Reverting a policy to identical values does not revive the old admission.
// Presentation-only edits and changes to other providers preserve admission.
// The caller holds ssoMu; failed persistence never reaches publication.
func (r *Router) publishSSOConfigLocked(next *config.SSOConfig) {
	for id := range r.ssoPolicyRevisions {
		previous, current := r.ssoConfig.GetProvider(id), next.GetProvider(id)
		if !isEnabledSSOCallbackProvider(current) {
			delete(r.ssoPolicyRevisions, id)
		} else if previous == nil || !ssoPresentationOnlyUpdate(*previous, *current) {
			r.ssoNextPolicyRevision++
			r.ssoPolicyRevisions[id] = r.ssoNextPolicyRevision
		}
	}
	r.ssoConfig = next
}

// currentSSOCallbackPolicy captures the immutable provider and its admission
// together, before response-body reads, token exchange or signature-key fetch.
func (r *Router) currentSSOCallbackPolicy(id string) (*config.SSOProvider, uint64) {
	r.ssoMu.Lock()
	defer r.ssoMu.Unlock()
	provider := r.ssoConfig.GetProvider(id)
	if r.ssoAuthLoadFailed.Load() {
		return nil, 0
	}
	if !isEnabledSSOCallbackProvider(provider) {
		return provider, 0
	}
	if r.ssoPolicyRevisions == nil {
		r.ssoPolicyRevisions = make(map[string]uint64)
	}
	revision := r.ssoPolicyRevisions[id]
	if revision == 0 {
		r.ssoNextPolicyRevision++
		revision = r.ssoNextPolicyRevision
		r.ssoPolicyRevisions[id] = revision
	}
	return provider, revision
}

// commitSSOCallback orders local role/identity/session effects against policy
// publication. No IdP or request-body I/O runs under the configuration lock.
// A stale callback must not even replace the browser's existing session.
func (r *Router) commitSSOCallback(id string, revision uint64, provider *config.SSOProvider, complete func() error) error {
	r.ssoMu.RLock()
	defer r.ssoMu.RUnlock()
	current := r.ssoConfig.GetProvider(id)
	if revision == 0 || r.ssoPolicyRevisions[id] != revision || r.ssoAuthLoadFailed.Load() ||
		provider == nil || current == nil || !ssoPresentationOnlyUpdate(*provider, *current) {
		return errSSOCallbackPolicyChanged
	}
	return complete()
}

// isEnabledSSOCallbackProvider admits only complete, enabled shipped protocols.
func isEnabledSSOCallbackProvider(provider *config.SSOProvider) bool {
	if provider == nil || !provider.Enabled {
		return false
	}
	return provider.Type == config.SSOProviderTypeOIDC && provider.OIDC != nil ||
		provider.Type == config.SSOProviderTypeSAML && provider.SAML != nil
}
