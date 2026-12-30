package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	internalauth "github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	"github.com/rs/zerolog/log"
)

type apiTokenDTO struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Prefix      string     `json:"prefix"`
	Suffix      string     `json:"suffix"`
	CreatedAt   time.Time  `json:"createdAt"`
	LastUsedAt  *time.Time `json:"lastUsedAt,omitempty"`
	ExpiresAt   *time.Time `json:"expiresAt,omitempty"`
	Scopes      []string   `json:"scopes"`
	OwnerUserID string     `json:"ownerUserId,omitempty"`
}

const apiTokenMetadataOwnerUserID = "owner_user_id"
const apiTokenMetadataPurpose = "purpose"
const apiTokenPurposeRelayMobileAccess = "relay_mobile_access"

// apiTokenMetadataActionsWithheld marks a token minted by a caller who could
// not review or run actions. The relay mobile scope stands in for the action
// scopes (tokenHasActionCapabilityScope), and action routes judge a token by
// its scopes where they would hold a session to the administrator boundary,
// so the mark keeps the token from carrying more than its minter had
// (tokenActionsWithheld). Rotation preserves it with the rest of the metadata.
const apiTokenMetadataActionsWithheld = "actions_withheld"

const maxAPITokenRequestBodySize = 64 * 1024

func mergeAPITokenMetadata(record *config.APITokenRecord, metadata map[string]string) error {
	if record == nil || len(metadata) == 0 {
		return nil
	}
	if record.Metadata == nil {
		record.Metadata = make(map[string]string)
	}
	for key, value := range metadata {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		if key == apiTokenMetadataOwnerUserID {
			return fmt.Errorf("reserved token metadata key %q cannot be supplied by caller metadata", apiTokenMetadataOwnerUserID)
		}
		record.Metadata[key] = value
	}
	return nil
}

func setAPITokenOwnerUserID(record *config.APITokenRecord, ownerUserID string) {
	if record == nil {
		return
	}
	ownerUserID = strings.TrimSpace(ownerUserID)
	if ownerUserID == "" || strings.HasPrefix(ownerUserID, "token:") {
		return
	}
	if record.Metadata == nil {
		record.Metadata = make(map[string]string)
	}
	record.Metadata[apiTokenMetadataOwnerUserID] = ownerUserID
}

func apiTokenOwnerUserID(record config.APITokenRecord) string {
	if record.Metadata == nil {
		return ""
	}
	return strings.TrimSpace(record.Metadata[apiTokenMetadataOwnerUserID])
}

func apiTokenOwnerUserIDForRequest(cfg *config.Config, req *http.Request) string {
	if req == nil {
		return ""
	}
	if callerToken := getAPITokenRecordFromRequest(req); callerToken != nil {
		if ownerUserID := apiTokenOwnerUserID(*callerToken); ownerUserID != "" {
			return ownerUserID
		}
	}
	if user := strings.TrimSpace(internalauth.GetUser(req.Context())); user != "" && !strings.HasPrefix(user, "token:") {
		return user
	}
	if cfg != nil {
		if user := strings.TrimSpace(getAuthUsername(cfg, req)); user != "" && !strings.HasPrefix(user, "token:") {
			return user
		}
	}
	return ""
}

func toAPITokenDTO(record config.APITokenRecord) apiTokenDTO {
	dto := apiTokenDTO{
		ID:          record.ID,
		Name:        record.Name,
		Prefix:      record.Prefix,
		Suffix:      record.Suffix,
		CreatedAt:   record.CreatedAt,
		Scopes:      append([]string{}, record.Scopes...),
		OwnerUserID: apiTokenOwnerUserID(record),
	}
	// Read handlers release config.Mu before encoding or writing a response.
	// Keep their snapshots independent of in-place live timestamp edits too.
	if record.LastUsedAt != nil {
		used := *record.LastUsedAt
		dto.LastUsedAt = &used
	}
	if record.ExpiresAt != nil {
		expires := *record.ExpiresAt
		dto.ExpiresAt = &expires
	}
	return dto
}

func normalizeRequestedScopes(raw *[]string) ([]string, error) {
	if raw == nil {
		return []string{config.ScopeWildcard}, nil
	}

	requested := *raw
	if len(requested) == 0 {
		return nil, fmt.Errorf("select at least one scope or omit the field for full access")
	}

	seen := make(map[string]struct{}, len(requested))
	normalized := make([]string, 0, len(requested))
	hasWildcard := false

	for _, scope := range requested {
		scope = strings.TrimSpace(scope)
		if scope == "" {
			return nil, fmt.Errorf("scope identifiers cannot be blank")
		}
		scope = canonicalizeRequestedScope(scope)
		if scope == config.ScopeWildcard {
			hasWildcard = true
			continue
		}
		if !config.IsKnownScope(scope) {
			return nil, fmt.Errorf("unknown scope %q", scope)
		}
		if _, exists := seen[scope]; exists {
			continue
		}
		seen[scope] = struct{}{}
		normalized = append(normalized, scope)
	}

	if hasWildcard {
		if len(normalized) > 0 {
			return nil, fmt.Errorf("wildcard '*' cannot be combined with other scopes")
		}
		return []string{config.ScopeWildcard}, nil
	}

	sort.Strings(normalized)
	return normalized, nil
}

func canonicalizeRequestedScope(scope string) string {
	switch scope {
	case "host-agent:report":
		return config.ScopeAgentReport
	case "host-agent:config:read":
		return config.ScopeAgentConfigRead
	case "host-agent:manage":
		return config.ScopeAgentManage
	case "host-agent:enroll":
		return config.ScopeAgentEnroll
	default:
		return scope
	}
}

func relayMobileAccessTokenScopes() []string {
	return []string{
		config.ScopeRelayMobileAccess,
	}
}

func defaultRelayMobileAccessTokenName(now time.Time) string {
	return fmt.Sprintf("Pulse Mobile relay access %s", now.UTC().Format(time.RFC3339))
}

// capExpiryToCaller keeps a token from outliving the token that created it.
func capExpiryToCaller(record, caller *config.APITokenRecord) {
	if tokenOutlivesCaller(record, caller) {
		expires := *caller.ExpiresAt
		record.ExpiresAt = &expires
	}
}

func tokenOutlivesCaller(record, caller *config.APITokenRecord) bool {
	return caller != nil && caller.ExpiresAt != nil &&
		(record.ExpiresAt == nil || record.ExpiresAt.After(*caller.ExpiresAt))
}

func (r *Router) createAPITokenRecord(
	req *http.Request,
	name string,
	scopes []string,
	expiresIn *string,
	metadata map[string]string,
) (string, *config.APITokenRecord, error) {
	rawToken, err := internalauth.GenerateAPIToken()
	if err != nil {
		return "", nil, fmt.Errorf("generate raw token: %w", err)
	}

	record, err := config.NewAPITokenRecord(rawToken, name, scopes)
	if err != nil {
		return "", nil, fmt.Errorf("construct token record: %w", err)
	}
	record.OrgID = strings.TrimSpace(GetOrgID(req.Context()))
	if record.OrgID == "" {
		record.OrgID = "default"
	}
	if err := mergeAPITokenMetadata(record, metadata); err != nil {
		return "", nil, err
	}

	if expiresIn != nil && *expiresIn != "" {
		dur, err := time.ParseDuration(*expiresIn)
		if err != nil {
			return "", nil, fmt.Errorf("invalid expiresIn duration: %w", err)
		}
		if dur < time.Minute {
			return "", nil, fmt.Errorf("Token expiration must be at least 1 minute")
		}
		exp := time.Now().UTC().Add(dur)
		record.ExpiresAt = &exp
	}

	config.Mu.Lock()
	defer config.Mu.Unlock()

	var txErr error
	_ = r.withTokenMutationWriteLocks(req, func(lockState tokenMutationLocksState) error {
		callerToken, failure := r.currentTokenMutationCallerWithTenantLocked(req, lockState)
		if failure != nil {
			txErr = failure
			return nil
		}
		if callerToken != nil {
			for _, requested := range scopes {
				if !callerToken.HasScope(requested) {
					txErr = fmt.Errorf("Cannot grant scope %q: your token does not have this scope", requested)
					return nil
				}
			}
		}

		// A full-access token in the default organization is instance-wide. A
		// caller that is not itself instance-wide must not mint one, even if it
		// holds every scope, because it would escape its own organization binding.
		if callerToken != nil &&
			tokenHasInstanceWideAuthority(record) && !tokenHasInstanceWideAuthority(callerToken) {
			txErr = fmt.Errorf("Cannot grant scope %q in the default organization: your token is not an instance-wide full-access token", config.ScopeWildcard)
			return nil
		}
		capExpiryToCaller(record, callerToken)
		setAPITokenOwnerUserID(record, apiTokenOwnerUserIDForRequest(r.config, req))

		previousTokens := append([]config.APITokenRecord(nil), r.config.APITokens...)
		r.config.APITokens = append(r.config.APITokens, *record)
		r.config.SortAPITokens()

		if r.persistence != nil {
			if err := r.persistence.SaveAPITokensAlreadyLocked(r.config.APITokens); err != nil {
				if !config.IsDurablePublishSyncError(err) {
					r.config.APITokens = previousTokens
					r.config.SortAPITokens()
				}
				txErr = fmt.Errorf("persist token: %w", err)
				return nil
			}
		}
		return nil
	})
	if txErr != nil {
		return "", nil, txErr
	}

	// The stored record and the result must not share mutable metadata after
	// the lock is released and audit/response I/O begins.
	snapshot := record.Clone()
	return rawToken, &snapshot, nil
}

// handleListAPITokens returns all configured API tokens (metadata only).
// tokenOrgSet returns the organizations a token is bound to. OrgIDs takes
// precedence over OrgID, and an unbound token belongs to the default org.
func tokenOrgSet(record *config.APITokenRecord) []string {
	bound := record.GetBoundOrgs()
	if len(bound) == 0 {
		return []string{"default"}
	}
	orgs := make([]string, 0, len(bound))
	for _, orgID := range bound {
		orgID = strings.TrimSpace(orgID)
		if orgID == "" {
			orgID = "default"
		}
		orgs = append(orgs, orgID)
	}
	return orgs
}

// callerTokenMayManage reports whether an API-token caller may see or change
// a token. The token inventory is global, so a caller bound to one
// organization must not reach another organization's credentials. Instance-wide
// full-access tokens keep managing every token, and callers that are not
// tokens (browser sessions) are unaffected.
func callerTokenMayManage(caller, target *config.APITokenRecord) bool {
	if caller == nil || tokenHasInstanceWideAuthority(caller) {
		return true
	}
	// An instance-wide token is the most powerful credential, and rotating it
	// returns its raw value. A caller holding full-access scope passes the
	// scope containment checks, so unless it is itself instance-wide it must
	// not touch one, even when its organizations are a superset of the
	// target's. Callers without full access are refused by those checks.
	if caller.HasScope(config.ScopeWildcard) && tokenHasInstanceWideAuthority(target) {
		return false
	}
	allowed := make(map[string]struct{})
	for _, orgID := range tokenOrgSet(caller) {
		allowed[orgID] = struct{}{}
	}
	for _, orgID := range tokenOrgSet(target) {
		if _, ok := allowed[orgID]; !ok {
			return false
		}
	}
	return true
}

func (r *Router) handleListAPITokens(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	config.Mu.RLock()

	callerToken := getAPITokenRecordFromRequest(req)
	tokens := make([]apiTokenDTO, 0, len(r.config.APITokens))
	for _, record := range r.config.APITokens {
		if !callerTokenMayManage(callerToken, &record) {
			continue
		}
		tokens = append(tokens, toAPITokenDTO(record))
	}
	config.Mu.RUnlock()

	// A slow reader must not block authentication or configuration writers.
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"tokens": tokens,
	})
}

// handleGetAPIToken returns a single configured API token by ID (metadata only).
func (r *Router) handleGetAPIToken(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	tokenID := strings.TrimSpace(strings.TrimPrefix(req.URL.Path, "/api/security/tokens/"))
	if tokenID == "" || strings.Contains(tokenID, "/") {
		http.Error(w, "Token ID required", http.StatusBadRequest)
		return
	}

	config.Mu.RLock()

	callerToken := getAPITokenRecordFromRequest(req)
	var token *apiTokenDTO
	for idx := range r.config.APITokens {
		record := r.config.APITokens[idx]
		if record.ID != tokenID || !callerTokenMayManage(callerToken, &r.config.APITokens[idx]) {
			continue
		}
		dto := toAPITokenDTO(record)
		token = &dto
		break
	}
	config.Mu.RUnlock()

	if token == nil {
		http.Error(w, "Token not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"record": token,
	})
}

type createTokenRequest struct {
	Name      string    `json:"name"`
	Scopes    *[]string `json:"scopes"`
	ExpiresIn *string   `json:"expiresIn,omitempty"` // e.g. "24h", "720h", "8760h"
}

type updateTokenRequest struct {
	Name   *string   `json:"name"`
	Scopes *[]string `json:"scopes"`
}

func (r *Router) auditTokenEvent(req *http.Request, event string, success bool, details string) {
	user := internalauth.GetUser(req.Context())
	if user == "" && r != nil && r.config != nil {
		user = getAuthUsername(r.config, req)
	}
	LogAuditEventForTenant(GetOrgID(req.Context()), event, user, GetClientIP(req), req.URL.Path, success, details)
}

// handleCreateAPIToken generates and stores a new API token.
func (r *Router) handleCreateAPIToken(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var payload createTokenRequest
	// Keep legacy bodyless creation, but validate every supplied object before
	// generating or saving a credential. A prefix is not a complete request.
	if err := decodeAdminJSONObject(w, req, &payload, maxAPITokenRequestBodySize); err != nil && err != io.EOF {
		r.auditTokenEvent(req, "token_created", false, "Failed to decode create token request body")
		log.Warn().Msg("Failed to decode API token create request")
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	name := strings.TrimSpace(payload.Name)
	if name == "" {
		name = "API token"
	}

	scopes, err := normalizeRequestedScopes(payload.Scopes)
	if err != nil {
		r.auditTokenEvent(req, "token_created", false, "Invalid scope request for token creation")
		log.Warn().Err(err).Msg("Invalid scopes provided for API token creation")
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	if err := validateSetupKeyRequest(scopes, payload.ExpiresIn); err != nil {
		r.auditTokenEvent(req, "token_created", false, "Invalid setup key request")
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	rawToken, record, err := r.createAPITokenRecord(req, name, scopes, payload.ExpiresIn, nil)
	if err != nil {
		if failure, ok := err.(*tokenMutationFailure); ok {
			r.auditTokenEvent(req, "token_created", false, "Caller authority changed before token creation")
			failure.write(w)
			return
		}
		switch {
		case strings.HasPrefix(err.Error(), "Cannot grant scope "):
			r.auditTokenEvent(req, "token_created", false, "Scope escalation denied for token creation")
			http.Error(w, err.Error(), http.StatusForbidden)
		case strings.HasPrefix(err.Error(), "invalid expiresIn duration: "):
			r.auditTokenEvent(req, "token_created", false, "Invalid token expiration duration")
			http.Error(w, "Invalid expiresIn duration: "+strings.TrimPrefix(err.Error(), "invalid expiresIn duration: "), http.StatusBadRequest)
		case err.Error() == "Token expiration must be at least 1 minute":
			r.auditTokenEvent(req, "token_created", false, "Token expiration duration below minimum")
			http.Error(w, err.Error(), http.StatusBadRequest)
		case strings.HasPrefix(err.Error(), "persist token: "):
			r.auditTokenEvent(req, "token_created", false, "Failed to persist API token")
			log.Error().Err(err).Msg("Failed to persist API tokens after creation")
			http.Error(w, "Failed to save token", http.StatusInternalServerError)
		default:
			r.auditTokenEvent(req, "token_created", false, "Failed to generate API token")
			log.Error().Err(err).Str("token_name", name).Msg("Failed to construct API token record")
			http.Error(w, "Failed to generate token", http.StatusInternalServerError)
		}
		return
	}

	r.auditTokenEvent(req, "token_created", true, fmt.Sprintf("Created API token id=%s scopes=%s", record.ID, strings.Join(record.Scopes, ",")))

	log.Info().
		Str("audit_event", "token_created").
		Str("token_id", record.ID).
		Str("token_name", record.Name).
		Str("client_ip", req.RemoteAddr).
		Msg("API token created")

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"token":  rawToken,
		"record": toAPITokenDTO(*record),
	})
}

// handleUpdateAPIToken changes an API token's metadata without rotating its secret.
func (r *Router) handleUpdateAPIToken(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPatch {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	tokenID := strings.TrimSpace(strings.TrimPrefix(req.URL.Path, "/api/security/tokens/"))
	if tokenID == "" || strings.Contains(tokenID, "/") {
		r.auditTokenEvent(req, "token_updated", false, "Missing or invalid API token ID in update request")
		http.Error(w, "Token ID required", http.StatusBadRequest)
		return
	}

	var payload updateTokenRequest
	if err := decodeAdminJSONObject(w, req, &payload, maxAPITokenRequestBodySize); err != nil {
		r.auditTokenEvent(req, "token_updated", false, fmt.Sprintf("Failed to decode token update for token id=%s", tokenID))
		log.Warn().Str("token_id", tokenID).Msg("Failed to decode API token update request")
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	if payload.Scopes == nil && payload.Name == nil {
		r.auditTokenEvent(req, "token_updated", false, fmt.Sprintf("Missing scopes field for token id=%s", tokenID))
		http.Error(w, "Scopes field required", http.StatusBadRequest)
		return
	}

	var scopes []string
	if payload.Scopes != nil {
		var err error
		scopes, err = normalizeRequestedScopes(payload.Scopes)
		if err != nil {
			r.auditTokenEvent(req, "token_updated", false, fmt.Sprintf("Invalid scope update for token id=%s", tokenID))
			log.Warn().Err(err).Str("token_id", tokenID).Msg("Invalid scopes provided for API token update")
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}

	var name string
	if payload.Name != nil {
		name = strings.TrimSpace(*payload.Name)
		if name == "" {
			r.auditTokenEvent(req, "token_renamed", false, fmt.Sprintf("Blank name rejected for token id=%s", tokenID))
			http.Error(w, "Token name is required", http.StatusBadRequest)
			return
		}
	}

	config.Mu.Lock()
	// Keep pending root-import refresh, validation, and durable save/rollback
	// inside one directory-scoped transaction, never retaining locks across
	// audit destinations or HTTP output.
	var (
		updateDone    bool
		updateAfter   func()
		updatedRecord config.APITokenRecord
		oldRecord     config.APITokenRecord
	)
	_ = r.withTokenMutationWriteLocks(req, func(lockState tokenMutationLocksState) error {
		callerToken, failure := r.currentTokenMutationCallerWithTenantLocked(req, lockState)
		if failure != nil {
			updateAfter = func() {
				r.auditTokenEvent(req, "token_updated", false, "Caller authority changed before token update")
				failure.write(w)
			}
			return nil
		}

		tokenIndex := -1
		idMatches := 0
		callerCanManageAnyMatch := false
		for idx := range r.config.APITokens {
			if r.config.APITokens[idx].ID == tokenID {
				idMatches++
				if tokenIndex == -1 {
					tokenIndex = idx
				}
				if callerTokenMayManage(callerToken, &r.config.APITokens[idx]) {
					callerCanManageAnyMatch = true
				}
			}
		}
		if tokenIndex == -1 {
			updateAfter = func() {
				r.auditTokenEvent(req, "token_updated", false, fmt.Sprintf("API token id=%s not found for update", tokenID))
				http.Error(w, "Token not found", http.StatusNotFound)
			}
			return nil
		}
		if !callerCanManageAnyMatch {
			updateAfter = func() {
				r.auditTokenEvent(req, "token_updated", false, fmt.Sprintf("Organization boundary denied: caller cannot manage token id=%s", tokenID))
				http.Error(w, "Token not found", http.StatusNotFound)
			}
			return nil
		}
		if idMatches > 1 {
			updateAfter = func() {
				r.auditTokenEvent(req, "token_updated", false, fmt.Sprintf("API token id=%s is ambiguous across %d records, refusing update", tokenID, idMatches))
				http.Error(w, "Ambiguous token ID", http.StatusConflict)
			}
			return nil
		}
		if targetHash := strings.TrimSpace(r.config.APITokens[tokenIndex].Hash); targetHash != "" {
			for idx := range r.config.APITokens {
				if idx == tokenIndex {
					continue
				}
				if constantTimeStringEqual(strings.TrimSpace(r.config.APITokens[idx].Hash), targetHash) {
					updateAfter = func() {
						r.auditTokenEvent(req, "token_updated", false, fmt.Sprintf("API token id=%s shares credential hash with another record, refusing update", tokenID))
						http.Error(w, "Ambiguous token credential", http.StatusConflict)
					}
					return nil
				}
			}
		}

		storedRecord := r.config.APITokens[tokenIndex]
		oldRecord = storedRecord.Clone()

		// A rename needs the same authority over the token as a scope change.
		if callerToken != nil {
			for _, scope := range oldRecord.Scopes {
				if !callerToken.HasScope(scope) {
					missingScope := scope
					updateAfter = func() {
						r.auditTokenEvent(req, "token_updated", false,
							fmt.Sprintf("Token update denied: caller missing existing scope %q on target token id=%s", missingScope, tokenID))
						http.Error(w, fmt.Sprintf("Cannot update token with scope %q: your token does not have this scope", missingScope), http.StatusForbidden)
					}
					return nil
				}
			}
		}
		if payload.Scopes != nil && callerToken != nil {
			for _, scope := range scopes {
				if !callerToken.HasScope(scope) {
					missingScope := scope
					updateAfter = func() {
						r.auditTokenEvent(req, "token_updated", false,
							fmt.Sprintf("Scope update denied: caller cannot grant scope %q on target token id=%s", missingScope, tokenID))
						http.Error(w, fmt.Sprintf("Cannot grant scope %q: your token does not have this scope", missingScope), http.StatusForbidden)
					}
					return nil
				}
				// Widening a longer-lived token would keep the caller's
				// authority alive past its own expiry.
				if !oldRecord.HasScope(scope) && tokenOutlivesCaller(&oldRecord, callerToken) {
					addedScope := scope
					updateAfter = func() {
						r.auditTokenEvent(req, "token_updated", false,
							fmt.Sprintf("Scope update denied: token id=%s outlives the caller, cannot add scope %q", tokenID, addedScope))
						http.Error(w, fmt.Sprintf("Cannot grant scope %q: this token outlives yours", addedScope), http.StatusForbidden)
					}
					return nil
				}
			}
			promoted := oldRecord.Clone()
			promoted.Scopes = append([]string(nil), scopes...)
			if tokenHasInstanceWideAuthority(&promoted) && !tokenHasInstanceWideAuthority(callerToken) {
				updateAfter = func() {
					r.auditTokenEvent(req, "token_updated", false,
						fmt.Sprintf("Scope update denied: caller cannot make token id=%s instance-wide", tokenID))
					http.Error(w, fmt.Sprintf("Cannot grant scope %q in the default organization: your token is not an instance-wide full-access token", config.ScopeWildcard), http.StatusForbidden)
				}
				return nil
			}
		}

		// A setup key is confined because of what it is, so its scope is fixed
		// when it is made and no other token can turn into one.
		if payload.Scopes != nil && (isSetupKeyScopes(oldRecord.Scopes) || isSetupKeyScopes(scopes)) {
			updateAfter = func() {
				r.auditTokenEvent(req, "token_updated", false, fmt.Sprintf("Setup key scope change denied for token id=%s", tokenID))
				http.Error(w, "The access of a setup key cannot be changed. Create a new token instead.", http.StatusBadRequest)
			}
			return nil
		}

		if payload.Scopes != nil {
			r.config.APITokens[tokenIndex].Scopes = append([]string(nil), scopes...)
		}
		if payload.Name != nil {
			r.config.APITokens[tokenIndex].Name = name
		}
		if r.persistence != nil {
			if err := r.persistence.SaveAPITokensAlreadyLocked(r.config.APITokens); err != nil {
				if !config.IsDurablePublishSyncError(err) {
					r.config.APITokens[tokenIndex] = storedRecord
				}
				saveErr := err
				updateAfter = func() {
					r.auditTokenEvent(req, "token_updated", false, fmt.Sprintf("Failed to persist token update for token id=%s", tokenID))
					log.Error().Err(saveErr).Str("token_id", tokenID).Msg("Failed to persist API token update")
					http.Error(w, "Failed to save token", http.StatusInternalServerError)
				}
				return nil
			}
		}

		updatedRecord = r.config.APITokens[tokenIndex].Clone()
		updateDone = true
		return nil
	})
	config.Mu.Unlock()
	if !updateDone {
		if updateAfter != nil {
			updateAfter()
		}
		return
	}
	if payload.Scopes != nil {
		r.auditTokenEvent(req, "token_updated", true,
			fmt.Sprintf(
				"Updated API token id=%s old_scopes=%s new_scopes=%s",
				tokenID,
				strings.Join(oldRecord.Scopes, ","),
				strings.Join(updatedRecord.Scopes, ","),
			))
	}
	if payload.Name != nil {
		r.auditTokenEvent(req, "token_renamed", true, fmt.Sprintf("Renamed API token id=%s", tokenID))
	}

	logEvent := log.Info().
		Str("audit_event", "token_updated").
		Str("token_id", tokenID).
		Str("token_name", updatedRecord.Name).
		Str("client_ip", req.RemoteAddr)
	if payload.Scopes != nil {
		logEvent = logEvent.
			Strs("old_scopes", oldRecord.Scopes).
			Strs("new_scopes", updatedRecord.Scopes)
	}
	logEvent.Msg("API token updated")

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"record": toAPITokenDTO(updatedRecord),
	})
}

// handleCreateRelayMobileAccessToken generates the canonical Pulse Mobile relay runtime token.
func (r *Router) handleCreateRelayMobileAccessToken(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	metadata := map[string]string{apiTokenMetadataPurpose: apiTokenPurposeRelayMobileAccess}
	// An organization manager may pair a phone, but the phone must not review
	// or run actions that its owner's own session may not.
	if !requestHasActionCapability(r.config, r.authorizer, req, internalauth.ActionApprove) ||
		!requestHasActionCapability(r.config, r.authorizer, req, internalauth.ActionExecute) {
		metadata[apiTokenMetadataActionsWithheld] = "true"
	}
	rawToken, record, err := r.createAPITokenRecord(
		req,
		defaultRelayMobileAccessTokenName(time.Now().UTC()),
		relayMobileAccessTokenScopes(),
		nil,
		metadata,
	)
	if err != nil {
		if failure, ok := err.(*tokenMutationFailure); ok {
			r.auditTokenEvent(req, "token_created", false, "Caller authority changed before relay token creation")
			failure.write(w)
			return
		}
		switch {
		case strings.HasPrefix(err.Error(), "Cannot grant scope "):
			r.auditTokenEvent(req, "token_created", false, "Relay mobile scope escalation denied")
			http.Error(w, err.Error(), http.StatusForbidden)
		case strings.HasPrefix(err.Error(), "persist token: "):
			r.auditTokenEvent(req, "token_created", false, "Failed to persist relay mobile access token")
			log.Error().Err(err).Msg("Failed to persist relay mobile access token")
			http.Error(w, "Failed to save token", http.StatusInternalServerError)
		default:
			r.auditTokenEvent(req, "token_created", false, "Failed to generate relay mobile access token")
			log.Error().Err(err).Msg("Failed to generate relay mobile access token")
			http.Error(w, "Failed to generate token", http.StatusInternalServerError)
		}
		return
	}

	r.auditTokenEvent(req, "token_created", true, fmt.Sprintf("Created relay mobile access token id=%s scopes=%s", record.ID, strings.Join(record.Scopes, ",")))

	log.Info().
		Str("audit_event", "token_created").
		Str("token_id", record.ID).
		Str("token_name", record.Name).
		Str("client_ip", req.RemoteAddr).
		Msg("Relay mobile access token created")

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"token":  rawToken,
		"record": toAPITokenDTO(*record),
	})
}

// handleDeleteAPIToken removes an API token by ID.
func (r *Router) handleDeleteAPIToken(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodDelete {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	tokenID := strings.TrimPrefix(req.URL.Path, "/api/security/tokens/")
	if tokenID == "" {
		r.auditTokenEvent(req, "token_deleted", false, "Missing API token ID in delete request")
		http.Error(w, "Token ID required", http.StatusBadRequest)
		return
	}

	config.Mu.Lock()
	var (
		removed  *config.APITokenRecord
		delDone  bool
		delAfter func()
	)
	_ = r.withTokenMutationWriteLocks(req, func(lockState tokenMutationLocksState) error {
		callerToken, failure := r.currentTokenMutationCallerWithTenantLocked(req, lockState)
		if failure != nil {
			delAfter = func() {
				r.auditTokenEvent(req, "token_deleted", false, "Caller authority changed before token deletion")
				failure.write(w)
			}
			return nil
		}

		previousTokens := append([]config.APITokenRecord(nil), r.config.APITokens...)
		targetIdx := -1
		idMatches := 0
		callerCanManageAnyMatch := callerToken == nil
		for i := range r.config.APITokens {
			if r.config.APITokens[i].ID == tokenID {
				idMatches++
				targetIdx = i
				if callerToken != nil && callerTokenMayManage(callerToken, &r.config.APITokens[i]) {
					callerCanManageAnyMatch = true
				}
			}
		}
		if idMatches == 0 {
			delAfter = func() {
				r.auditTokenEvent(req, "token_deleted", false, fmt.Sprintf("API token id=%s not found for deletion", tokenID))
				http.Error(w, "Token not found", http.StatusNotFound)
			}
			return nil
		}
		if !callerCanManageAnyMatch {
			delAfter = func() {
				r.auditTokenEvent(req, "token_deleted", false,
					fmt.Sprintf("Organization boundary denied: caller cannot manage token id=%s", tokenID))
				http.Error(w, "Token not found", http.StatusNotFound)
			}
			return nil
		}
		if idMatches > 1 {
			delAfter = func() {
				r.auditTokenEvent(req, "token_deleted", false, fmt.Sprintf("Ambiguous duplicate API token id=%s", tokenID))
				http.Error(w, "Ambiguous API token identifier", http.StatusConflict)
			}
			return nil
		}
		targetHash := r.config.APITokens[targetIdx].Hash
		for i := range r.config.APITokens {
			if i != targetIdx && constantTimeStringEqual(r.config.APITokens[i].Hash, targetHash) {
				delAfter = func() {
					r.auditTokenEvent(req, "token_deleted", false, fmt.Sprintf("Ambiguous duplicate hash for API token id=%s", tokenID))
					http.Error(w, "Ambiguous API token hash", http.StatusConflict)
				}
				return nil
			}
		}
		removedCopy := r.config.APITokens[targetIdx].Clone()
		removed = &removedCopy
		r.config.APITokens = append(r.config.APITokens[:targetIdx], r.config.APITokens[targetIdx+1:]...)

		if callerToken != nil {
			for _, targetScope := range removed.Scopes {
				if !callerToken.HasScope(targetScope) {
					r.config.APITokens = append(r.config.APITokens, *removed)
					r.config.SortAPITokens()
					missingScope := targetScope
					delAfter = func() {
						r.auditTokenEvent(req, "token_deleted", false,
							fmt.Sprintf("Scope escalation denied: caller missing scope %q on target token id=%s", missingScope, tokenID))
						http.Error(w, fmt.Sprintf("Cannot delete token with scope %q: your token does not have this scope", missingScope), http.StatusForbidden)
					}
					return nil
				}
			}
		}

		r.config.SortAPITokens()

		if r.persistence != nil {
			if err := r.persistence.SaveAPITokensAlreadyLocked(r.config.APITokens); err != nil {
				if !config.IsDurablePublishSyncError(err) {
					r.config.APITokens = previousTokens
					r.config.SortAPITokens()
				}
				saveErr := err
				delAfter = func() {
					r.auditTokenEvent(req, "token_deleted", false,
						fmt.Sprintf("Failed to persist API token deletion for id=%s", tokenID))
					log.Error().Err(saveErr).Msg("Failed to persist API tokens after deletion")
					http.Error(w, "Failed to save token deletion", http.StatusInternalServerError)
				}
				return nil
			}
		}
		delDone = true
		return nil
	})
	config.Mu.Unlock()
	if !delDone {
		if delAfter != nil {
			delAfter()
		}
		return
	}

	r.auditTokenEvent(req, "token_deleted", true, fmt.Sprintf("Deleted API token id=%s", removed.ID))

	log.Info().
		Str("audit_event", "token_deleted").
		Str("token_id", removed.ID).
		Str("token_name", removed.Name).
		Str("client_ip", req.RemoteAddr).
		Msg("API token deleted")

	w.WriteHeader(http.StatusNoContent)
}

// handleRotateAPIToken atomically rotates an API token: creates a new token and removes the old one.
func (r *Router) handleRotateAPIToken(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Extract token ID: /api/security/tokens/{id}/rotate
	path := strings.TrimPrefix(req.URL.Path, "/api/security/tokens/")
	parts := strings.Split(path, "/")
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || parts[1] != "rotate" {
		r.auditTokenEvent(req, "token_rotated", false, "Missing or invalid API token ID for rotate request")
		http.Error(w, "Token ID required", http.StatusBadRequest)
		return
	}
	tokenID := strings.TrimSpace(parts[0])

	config.Mu.Lock()
	var (
		rawToken       string
		newRecord      *config.APITokenRecord
		responseRecord apiTokenDTO
		rotateDone     bool
		rotateAfter    func()
	)
	_ = r.withTokenMutationWriteLocks(req, func(lockState tokenMutationLocksState) error {
		callerToken, failure := r.currentTokenMutationCallerWithTenantLocked(req, lockState)
		if failure != nil {
			rotateAfter = func() {
				r.auditTokenEvent(req, "token_rotated", false, "Caller authority changed before token rotation")
				failure.write(w)
			}
			return nil
		}

		var oldRecord config.APITokenRecord
		found := false
		for idx := range r.config.APITokens {
			if r.config.APITokens[idx].ID == tokenID {
				oldRecord = r.config.APITokens[idx]
				found = true
				break
			}
		}
		if !found {
			rotateAfter = func() {
				r.auditTokenEvent(req, "token_rotated", false, fmt.Sprintf("API token id=%s not found for rotation", tokenID))
				http.Error(w, "Token not found", http.StatusNotFound)
			}
			return nil
		}

		if callerToken != nil {
			if !callerTokenMayManage(callerToken, &oldRecord) {
				rotateAfter = func() {
					r.auditTokenEvent(req, "token_rotated", false,
						fmt.Sprintf("Organization boundary denied: caller cannot manage token id=%s", tokenID))
					http.Error(w, "Token not found", http.StatusNotFound)
				}
				return nil
			}
			for _, targetScope := range oldRecord.Scopes {
				if !callerToken.HasScope(targetScope) {
					missingScope := targetScope
					rotateAfter = func() {
						r.auditTokenEvent(req, "token_rotated", false,
							fmt.Sprintf("Scope escalation denied: caller missing scope %q on target token id=%s", missingScope, tokenID))
						http.Error(w, fmt.Sprintf("Cannot rotate token with scope %q: your token does not have this scope", missingScope), http.StatusForbidden)
					}
					return nil
				}
			}
			// Rotation returns the new secret. Shortening the target instead
			// would later cut off whatever uses it, such as an agent.
			if tokenOutlivesCaller(&oldRecord, callerToken) {
				rotateAfter = func() {
					r.auditTokenEvent(req, "token_rotated", false,
						fmt.Sprintf("Rotation denied: token id=%s outlives the caller", tokenID))
					http.Error(w, "Cannot rotate a token that outlives yours. Use a token without an expiry, or sign in.", http.StatusForbidden)
				}
				return nil
			}
		}

		var err error
		rawToken, err = internalauth.GenerateAPIToken()
		if err != nil {
			genErr := err
			rotateAfter = func() {
				r.auditTokenEvent(req, "token_rotated", false, fmt.Sprintf("Failed to generate replacement token for id=%s", tokenID))
				log.Error().Err(genErr).Msg("Failed to generate token during rotation")
				http.Error(w, "Failed to generate token", http.StatusInternalServerError)
			}
			return nil
		}

		newRecord, err = config.NewAPITokenRecord(rawToken, oldRecord.Name, oldRecord.Scopes)
		if err != nil {
			recErr := err
			rotateAfter = func() {
				r.auditTokenEvent(req, "token_rotated", false, fmt.Sprintf("Failed to construct replacement token for id=%s", tokenID))
				log.Error().Err(recErr).Msg("Failed to construct token record during rotation")
				http.Error(w, "Failed to generate token", http.StatusInternalServerError)
			}
			return nil
		}

		newRecord.OrgID = oldRecord.OrgID
		newRecord.OrgIDs = append([]string{}, oldRecord.OrgIDs...)
		if oldRecord.Metadata != nil {
			newRecord.Metadata = make(map[string]string, len(oldRecord.Metadata))
			for k, v := range oldRecord.Metadata {
				newRecord.Metadata[k] = v
			}
		}
		if oldRecord.ExpiresAt != nil {
			t := *oldRecord.ExpiresAt
			newRecord.ExpiresAt = &t
		}

		targetIdx := -1
		idMatches := 0
		for i := range r.config.APITokens {
			if r.config.APITokens[i].ID == tokenID {
				idMatches++
				targetIdx = i
			}
		}
		if idMatches != 1 {
			rotateAfter = func() {
				r.auditTokenEvent(req, "token_rotated", false, fmt.Sprintf("Ambiguous duplicate API token id=%s", tokenID))
				http.Error(w, "Ambiguous API token identifier", http.StatusConflict)
			}
			return nil
		}
		for i := range r.config.APITokens {
			if i != targetIdx && constantTimeStringEqual(r.config.APITokens[i].Hash, oldRecord.Hash) {
				rotateAfter = func() {
					r.auditTokenEvent(req, "token_rotated", false, fmt.Sprintf("Ambiguous duplicate hash for API token id=%s", tokenID))
					http.Error(w, "Ambiguous API token hash", http.StatusConflict)
				}
				return nil
			}
		}
		prevTokens := append([]config.APITokenRecord{}, r.config.APITokens...)
		r.config.APITokens = append(r.config.APITokens[:targetIdx], r.config.APITokens[targetIdx+1:]...)
		r.config.APITokens = append(r.config.APITokens, *newRecord)
		r.config.SortAPITokens()

		if r.persistence != nil {
			if err := r.persistence.SaveAPITokensAlreadyLocked(r.config.APITokens); err != nil {
				if !config.IsDurablePublishSyncError(err) {
					r.config.APITokens = prevTokens
					r.config.SortAPITokens()
				}
				saveErr := err
				rotateAfter = func() {
					r.auditTokenEvent(req, "token_rotated", false, fmt.Sprintf("Failed to persist rotated token for id=%s", tokenID))
					log.Error().Err(saveErr).Msg("Failed to persist API tokens after rotation")
					http.Error(w, "Failed to save rotated token", http.StatusInternalServerError)
				}
				return nil
			}
		}

		responseRecord = toAPITokenDTO(*newRecord)
		rotateDone = true
		return nil
	})
	config.Mu.Unlock()
	if !rotateDone {
		if rotateAfter != nil {
			rotateAfter()
		}
		return
	}

	r.auditTokenEvent(req, "token_rotated", true, fmt.Sprintf("Rotated API token old_id=%s new_id=%s", tokenID, newRecord.ID))

	log.Info().
		Str("audit_event", "token_rotated").
		Str("old_token_id", tokenID).
		Str("new_token_id", newRecord.ID).
		Str("token_name", newRecord.Name).
		Str("client_ip", req.RemoteAddr).
		Msg("API token rotated")

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"token":  rawToken,
		"record": responseRecord,
	})
}
