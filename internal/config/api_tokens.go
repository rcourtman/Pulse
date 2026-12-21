package config

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rcourtman/pulse-go-rewrite/pkg/auth"
)

// Canonical API token scope strings.
const (
	ScopeWildcard          = auth.ScopeWildcard
	ScopeMonitoringRead    = auth.ScopeMonitoringRead
	ScopeMonitoringWrite   = auth.ScopeMonitoringWrite
	ScopeDockerReport      = auth.ScopeDockerReport
	ScopeDockerManage      = auth.ScopeDockerManage
	ScopeKubernetesReport  = auth.ScopeKubernetesReport
	ScopeKubernetesManage  = auth.ScopeKubernetesManage
	ScopeAgentReport       = auth.ScopeAgentReport
	ScopeAgentConfigRead   = auth.ScopeAgentConfigRead
	ScopeAgentManage       = auth.ScopeAgentManage
	ScopeSettingsRead      = auth.ScopeSettingsRead
	ScopeSettingsWrite     = auth.ScopeSettingsWrite
	ScopeAuditRead         = auth.ScopeAuditRead
	ScopeAIExecute         = auth.ScopeAIExecute
	ScopeAIChat            = auth.ScopeAIChat
	ScopeRelayMobileAccess = auth.ScopeRelayMobileAccess
	ScopeAgentExec         = auth.ScopeAgentExec
	ScopeAgentEnroll       = auth.ScopeAgentEnroll
	ScopeActionsPlan       = auth.ScopeActionsPlan
	ScopeActionsApprove    = auth.ScopeActionsApprove
	ScopeActionsExecute    = auth.ScopeActionsExecute
)

// AllKnownScopes enumerates scopes recognized by the backend (excluding the wildcard sentinel).
var AllKnownScopes = append([]string(nil), auth.AllKnownScopes...)

var scopeLookup = func() map[string]struct{} {
	lookup := make(map[string]struct{}, len(AllKnownScopes))
	for _, scope := range AllKnownScopes {
		lookup[scope] = struct{}{}
	}
	return lookup
}()

var legacyScopeAliases = map[string]string{
	"host-agent:report":      ScopeAgentReport,
	"host-agent:config:read": ScopeAgentConfigRead,
	"host-agent:manage":      ScopeAgentManage,
	"host-agent:enroll":      ScopeAgentEnroll,
}

// ErrInvalidToken is returned when a token value is empty or malformed.
var ErrInvalidToken = errors.New("invalid API token")

// APITokenRecord stores hashed token metadata.
type APITokenRecord struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Hash       string     `json:"hash"`
	Prefix     string     `json:"prefix,omitempty"`
	Suffix     string     `json:"suffix,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
	ExpiresAt  *time.Time `json:"expiresAt,omitempty"`
	Scopes     []string   `json:"scopes,omitempty"`

	// OrgID binds this token to a single organization.
	// If set, the token can only access resources within this organization.
	OrgID string `json:"orgId,omitempty"`

	// OrgIDs allows multi-org access for MSP tokens.
	// If set, the token can access resources within any of these organizations.
	// Takes precedence over OrgID if both are set.
	OrgIDs []string `json:"orgIds,omitempty"`

	// Metadata stores arbitrary key-value pairs for token binding.
	// Used to bind tokens to specific resources (e.g., bound_agent_id).
	Metadata map[string]string `json:"metadata,omitempty"`
}

func (r *APITokenRecord) ensureID() {
	if strings.TrimSpace(r.ID) == "" {
		r.ID = uuid.NewString()
	}
}

// ensureScopes normalizes stored/runtime scopes, applying defaults and
// rewriting any legacy aliases into canonical scope identifiers.
func (r *APITokenRecord) ensureScopes() {
	r.Scopes = normalizeScopes(r.Scopes)
}

// IsExpired reports whether the token has passed its expiration time.
func (r *APITokenRecord) IsExpired() bool {
	if r.ExpiresAt == nil {
		return false // No expiration set — token never expires.
	}
	return time.Now().UTC().After(*r.ExpiresAt)
}

// Clone returns a detached copy of the record's mutable fields.
func (r *APITokenRecord) Clone() APITokenRecord {
	clone := *r
	clone.Scopes = normalizeScopes(r.Scopes) // The canonical result already owns its storage.
	if r.LastUsedAt != nil {
		t := *r.LastUsedAt
		clone.LastUsedAt = &t
	}
	if r.ExpiresAt != nil {
		t := *r.ExpiresAt
		clone.ExpiresAt = &t
	}

	// Deep copy OrgIDs slice
	if r.OrgIDs != nil {
		clone.OrgIDs = make([]string, len(r.OrgIDs))
		copy(clone.OrgIDs, r.OrgIDs)
	}
	if r.Metadata != nil {
		clone.Metadata = make(map[string]string, len(r.Metadata))
		for key, value := range r.Metadata {
			clone.Metadata[key] = value
		}
	}
	clone.ensureID()

	return clone
}

// CanAccessOrg checks if this token is authorized to access the specified organization.
// Returns true if:
// - Token's OrgID matches the requested orgID
// - Token's OrgIDs contains the requested orgID
// Tokens without org binding are denied.
func (r *APITokenRecord) CanAccessOrg(orgID string) bool {
	// Unbound legacy tokens are denied everywhere.
	if r.OrgID == "" && len(r.OrgIDs) == 0 {
		return false
	}

	// Check multi-org binding first (takes precedence)
	if len(r.OrgIDs) > 0 {
		for _, boundOrgID := range r.OrgIDs {
			if boundOrgID == orgID {
				return true
			}
		}
		return false
	}

	// Check single-org binding
	return r.OrgID == orgID
}

// BoundOnlyToOrg reports whether orgID is the one organization this token is
// bound to. Multi-org and unbound tokens are not owned by any single org.
func (r *APITokenRecord) BoundOnlyToOrg(orgID string) bool {
	if orgID == "" {
		return false
	}
	// This scalar ownership check needs no caller-owned binding snapshot.
	if len(r.OrgIDs) > 0 {
		return len(r.OrgIDs) == 1 && r.OrgIDs[0] == orgID
	}
	return r.OrgID == orgID
}

// IsLegacyToken returns true if this token has no org binding (deprecated/unbound).
func (r *APITokenRecord) IsLegacyToken() bool {
	return r.OrgID == "" && len(r.OrgIDs) == 0
}

// GetBoundOrgs returns a caller-owned copy of the token's organization bindings,
// or nil for unbound legacy tokens. Callers still need to synchronize reads
// with concurrent changes to the record itself.
func (r *APITokenRecord) GetBoundOrgs() []string {
	if len(r.OrgIDs) > 0 {
		return slices.Clone(r.OrgIDs)
	}
	if r.OrgID != "" {
		return []string{r.OrgID}
	}
	return nil
}

// NewAPITokenRecord constructs a metadata record from the provided raw token.
func NewAPITokenRecord(rawToken, name string, scopes []string) (*APITokenRecord, error) {
	if rawToken == "" {
		return nil, ErrInvalidToken
	}

	now := time.Now().UTC()
	record := &APITokenRecord{
		ID:        uuid.NewString(),
		Name:      name,
		Hash:      auth.HashAPIToken(rawToken),
		Prefix:    tokenPrefix(rawToken),
		Suffix:    tokenSuffix(rawToken),
		CreatedAt: now,
		Scopes:    normalizeScopes(scopes),
		OrgID:     "default",
	}
	return record, nil
}

// NewHashedAPITokenRecord constructs a record from an already hashed token.
func NewHashedAPITokenRecord(hashedToken, name string, createdAt time.Time, scopes []string) (*APITokenRecord, error) {
	if hashedToken == "" {
		return nil, ErrInvalidToken
	}
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}

	return &APITokenRecord{
		ID:        uuid.NewString(),
		Name:      name,
		Hash:      hashedToken,
		Prefix:    tokenPrefix(hashedToken),
		Suffix:    tokenSuffix(hashedToken),
		CreatedAt: createdAt,
		Scopes:    normalizeScopes(scopes),
		OrgID:     "default",
	}, nil
}

func bindLegacyAPITokensToDefault(tokens []APITokenRecord) int {
	migrated := 0
	for i := range tokens {
		if strings.TrimSpace(tokens[i].OrgID) == "" && len(tokens[i].OrgIDs) == 0 {
			tokens[i].OrgID = "default"
			migrated++
		}
	}
	return migrated
}

func bindMissingAPITokenIDs(tokens []APITokenRecord) int {
	migrated := 0
	for i := range tokens {
		if strings.TrimSpace(tokens[i].ID) == "" {
			tokens[i].ID = uuid.NewString()
			migrated++
		}
	}
	return migrated
}

type apiTokenMigrationSummary struct {
	missingIDs          int
	legacyScopes        int
	legacyOrgBindings   int
	roleScopeReductions int
}

func (s apiTokenMigrationSummary) changed() bool {
	return s.missingIDs > 0 || s.legacyScopes > 0 || s.legacyOrgBindings > 0 || s.roleScopeReductions > 0
}

// canonicalizeAPITokens applies every migration required before token records
// are safe to admit to live configuration. Callers must persist the resulting
// inventory successfully before using it: IDs are revocation handles, scopes
// are authorization state, and organization bindings constrain tenancy.
func canonicalizeAPITokens(tokens []APITokenRecord) (apiTokenMigrationSummary, error) {
	// JSON null rows and incomplete objects decode into zero-value records.
	// Reject them before assigning IDs, defaults or replacement storage: none
	// supplies the credential that makes it a saved token in the first place.
	if err := validateAPITokenCredentials(tokens); err != nil {
		return apiTokenMigrationSummary{}, err
	}
	summary := apiTokenMigrationSummary{
		missingIDs:        bindMissingAPITokenIDs(tokens),
		legacyOrgBindings: bindLegacyAPITokensToDefault(tokens),
	}
	for i := range tokens {
		normalizedScopes := normalizeScopes(tokens[i].Scopes)
		if !slices.Equal(tokens[i].Scopes, normalizedScopes) {
			summary.legacyScopes++
		}
		tokens[i].Scopes = normalizedScopes
		role := strings.TrimSpace(tokens[i].Metadata[auth.RuntimeRoleMetadataKey])
		canonicalScopes, changed, err := auth.CanonicalizeRoleScopes(role, tokens[i].Scopes)
		if err != nil {
			return summary, fmt.Errorf("token %q has invalid %s authority: %w", tokens[i].ID, role, err)
		}
		if changed {
			tokens[i].Scopes = canonicalScopes
			summary.roleScopeReductions++
		}
	}
	return summary, nil
}

// validateAPITokenCredentials checks presence, not a new hash format. Keep
// existing nonblank encodings byte-for-byte, including legacy credentials.
// Report only the position, never credential or caller-controlled metadata.
func validateAPITokenCredentials(tokens []APITokenRecord) error {
	for i := range tokens {
		if strings.TrimSpace(tokens[i].Hash) == "" {
			return fmt.Errorf("API token record %d is missing credential hash", i+1)
		}
	}
	return nil
}

// tokenPrefix returns the first six characters suitable for hints.
func tokenPrefix(value string) string {
	if len(value) >= 6 {
		return value[:6]
	}
	return value
}

// tokenSuffix returns the last four characters suitable for hints.
func tokenSuffix(value string) string {
	if len(value) >= 4 {
		return value[len(value)-4:]
	}
	return value
}

// HasAPITokens reports whether any API tokens are configured.
func (c *Config) HasAPITokens() bool {
	return len(c.APITokens) > 0
}

// APITokenCount returns the number of configured tokens.
func (c *Config) APITokenCount() int {
	return len(c.APITokens)
}

// ActiveAPITokenHashes returns all stored token hashes.
func (c *Config) ActiveAPITokenHashes() []string {
	hashes := make([]string, 0, len(c.APITokens))
	for _, record := range c.APITokens {
		if record.Hash != "" {
			hashes = append(hashes, record.Hash)
		}
	}
	return hashes
}

// HasAPITokenHash returns true when the hash already exists.
func (c *Config) HasAPITokenHash(hash string) bool {
	for _, record := range c.APITokens {
		if record.Hash == hash {
			return true
		}
	}
	return false
}

// PrimaryAPITokenHash returns the newest token hash, if any.
func (c *Config) PrimaryAPITokenHash() string {
	if len(c.APITokens) == 0 {
		return ""
	}
	return c.APITokens[0].Hash
}

// PrimaryAPITokenHint provides a human-friendly token hint for UI display.
func (c *Config) PrimaryAPITokenHint() string {
	if len(c.APITokens) == 0 {
		return ""
	}
	token := c.APITokens[0]
	if token.Prefix != "" && token.Suffix != "" {
		return token.Prefix + "..." + token.Suffix
	}
	if len(token.Hash) >= 8 {
		return token.Hash[:4] + "..." + token.Hash[len(token.Hash)-4:]
	}
	return ""
}

// ValidateAPIToken compares the raw token against stored hashes and updates metadata.
// Callers must hold Mu for writing, not just reading. The returned record is
// part of the live inventory; clone it before releasing the lock for later use.
func (c *Config) ValidateAPIToken(rawToken string) (*APITokenRecord, bool) {
	if rawToken == "" || len(c.APITokens) == 0 {
		return nil, false
	}

	// Hash once per lookup, not once per saved token. Keep the ordered,
	// constant-time comparisons and the first matching record's decision.
	tokenHash := auth.HashAPIToken(rawToken)
	for idx, record := range c.APITokens {
		if subtle.ConstantTimeCompare([]byte(tokenHash), []byte(record.Hash)) == 1 {
			if c.APITokens[idx].IsExpired() {
				return nil, false
			}
			c.APITokens[idx].ensureID()
			c.APITokens[idx].ensureScopes()
			role := strings.TrimSpace(c.APITokens[idx].Metadata[auth.RuntimeRoleMetadataKey])
			if err := auth.ValidateRoleScopes(role, c.APITokens[idx].Scopes); err != nil {
				return nil, false
			}
			now := time.Now().UTC()
			c.APITokens[idx].LastUsedAt = &now
			return &c.APITokens[idx], true
		}
	}
	return nil, false
}

// IsValidAPIToken checks if a token is valid without mutating any metadata.
// Use this for read-only checks like admin verification where you don't need
// to update LastUsedAt or get the full record. Safe to call under RLock.
func (c *Config) IsValidAPIToken(rawToken string) bool {
	if rawToken == "" || len(c.APITokens) == 0 {
		return false
	}

	tokenHash := auth.HashAPIToken(rawToken)
	for _, record := range c.APITokens {
		if subtle.ConstantTimeCompare([]byte(tokenHash), []byte(record.Hash)) == 1 {
			if record.IsExpired() {
				return false
			}
			// Admission only reads the normalized values. Keep common scope
			// lists in scratch owned by this call, never in the live record.
			var scratch [8]string
			role := strings.TrimSpace(record.Metadata[auth.RuntimeRoleMetadataKey])
			return auth.ValidateRoleScopes(role, normalizeScopesInto(scratch[:0], record.Scopes)) == nil
		}
	}
	return false
}

// UpsertAPIToken inserts or replaces a record by ID. The inventory owns its
// mutable fields; callers must not be able to edit live authority through the
// record they supplied. Callers must hold Mu for writing.
func (c *Config) UpsertAPIToken(record APITokenRecord) {
	record = record.Clone()
	for idx, existing := range c.APITokens {
		if existing.ID == record.ID {
			c.APITokens[idx] = record
			c.SortAPITokens()
			AdvanceAPITokensGeneration()
			return
		}
	}
	c.APITokens = append(c.APITokens, record)
	c.SortAPITokens()
	AdvanceAPITokensGeneration()
}

// RemoveAPIToken removes a token by ID from the root inventory, advancing the
// root API tokens generation, and returns the removed record (if any).
func (c *Config) RemoveAPIToken(tokenID string) *APITokenRecord {
	return c.removeAPIToken(tokenID, true)
}

// RemoveAPITokenWithoutRootGen removes a token by ID from a tenant-scoped
// inventory without advancing the root API tokens generation.
func (c *Config) RemoveAPITokenWithoutRootGen(tokenID string) *APITokenRecord {
	return c.removeAPIToken(tokenID, false)
}

func (c *Config) removeAPIToken(tokenID string, advanceRootGen bool) *APITokenRecord {
	for idx, record := range c.APITokens {
		if record.ID == tokenID {
			removed := record
			c.APITokens = append(c.APITokens[:idx], c.APITokens[idx+1:]...)
			if advanceRootGen {
				AdvanceAPITokensGeneration()
			}
			return &removed
		}
	}
	return nil
}

// SortAPITokens orders a token slice newest-first to match authentication's
// first-matching-hash precedence.
func SortAPITokens(tokens []APITokenRecord) {
	if len(tokens) < 2 {
		return
	}
	(&Config{APITokens: tokens}).SortAPITokens()
}

// SortAPITokens keeps tokens ordered newest-first and syncs the legacy APIToken field.
func (c *Config) SortAPITokens() {
	for i := range c.APITokens {
		c.APITokens[i].ensureID()
		c.APITokens[i].ensureScopes()
	}
	sort.SliceStable(c.APITokens, func(i, j int) bool {
		return c.APITokens[i].CreatedAt.After(c.APITokens[j].CreatedAt)
	})

	if len(c.APITokens) > 0 {
		c.APIToken = c.APITokens[0].Hash
	} else {
		c.APIToken = ""
	}
}

// normalizeScopes applies defaults and returns a canonical safe copy of the
// input slice for persistence and runtime storage.
func normalizeScopes(scopes []string) []string {
	return normalizeScopesInto(nil, scopes)
}

// normalizeScopesInto uses caller-owned scratch, which must not overlap scopes.
// Pass nil when the result must have its own storage.
func normalizeScopesInto(scratch, scopes []string) []string {
	if len(scopes) == 0 {
		return append(scratch[:0], ScopeWildcard)
	}
	result := scratch[:0]
	if cap(result) < len(scopes) {
		result = make([]string, 0, len(scopes))
	}
	seen := make(map[string]struct{}, len(scopes))
	for _, scope := range scopes {
		scope = canonicalizeScopeAlias(scope)
		if _, exists := seen[scope]; exists {
			continue
		}
		seen[scope] = struct{}{}
		result = append(result, scope)
	}
	return result
}

// HasScope reports whether the record grants the requested scope or wildcard access.
// It does not normalize the record in place: admitted token snapshots can be
// shared by concurrent readers. Load and mutation boundaries still canonicalize
// stored scopes; this read preserves their legacy aliases and wildcard default.
func (r *APITokenRecord) HasScope(scope string) bool {
	if scope == "" {
		return true
	}
	scope = strings.TrimSpace(scope)
	if len(r.Scopes) == 0 {
		return true // Preserve the legacy default without modifying the record.
	}
	for _, candidate := range r.Scopes {
		candidate = canonicalizeScopeAlias(candidate)
		if candidate == ScopeWildcard || candidate == scope {
			return true
		}
	}
	return false
}

// IsKnownScope reports whether the provided string matches a supported scope identifier.
func IsKnownScope(scope string) bool {
	scope = strings.TrimSpace(scope)
	if scope == ScopeWildcard {
		return true
	}
	_, ok := scopeLookup[scope]
	return ok
}

func canonicalizeScopeAlias(scope string) string {
	scope = strings.TrimSpace(scope)
	if alias, ok := legacyScopeAliases[scope]; ok {
		return alias
	}
	return scope
}
