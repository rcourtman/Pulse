// Package agenttokens owns the security contract for install-token issuance.
package agenttokens

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/actionrunner"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	internalauth "github.com/rcourtman/pulse-go-rewrite/pkg/auth"
)

const (
	IssuedAtMetadataKey                    = "install_issued_at"
	OwnerUserIDMetadataKey                 = "owner_user_id"
	CommandPolicyIntentMetadataKey         = "command_policy_intent"
	CommandPolicyAppliedAgentIDMetadataKey = "command_policy_applied_agent_id"
	// RepairAgentIDMetadataKey names the one agent whose record this install
	// token may continue while that agent still reports.
	RepairAgentIDMetadataKey                   = "repair_agent_id"
	CommandPolicyIntentEnabled                 = "enabled"
	CommandPolicyIntentDisabled                = "disabled"
	RuntimeRoleMetadataKey                     = internalauth.RuntimeRoleMetadataKey
	CredentialKindMetadataKey                  = RuntimeRoleMetadataKey
	CredentialKindMonitoringCollector          = internalauth.RuntimeRoleMonitoringCollector
	CredentialKindActionRunner                 = internalauth.RuntimeRoleActionRunner
	CredentialKindLegacyFullTrust              = internalauth.RuntimeRoleLegacyFullTrust
	ActionCapabilityMetadataKey                = "agent_action_capability"
	ActionCapabilityTypedV1                    = "typed_actions.v1"
	ActionBindingVersionMetadataKey            = "action_runner_binding_version"
	ActionBindingVersion                       = "1"
	ActionRunnerActivationPendingMetadataKey   = "action_runner_activation_pending"
	ActionRunnerReplacesTokenIDsMetadataKey    = "action_runner_replaces_token_ids"
	ActionRunnerReplacesTokenHashesMetadataKey = "action_runner_replaces_token_hashes"
	ActionRunnerActivationWindow               = 10 * time.Minute
)

var (
	ErrGeneration                          = errors.New("agent install token generation failed")
	ErrRecord                              = errors.New("agent install token record failed")
	ErrPersist                             = errors.New("agent install token persistence failed")
	ErrActionRunnerAlreadyActivated        = errors.New("action runner credential activation already committed")
	ErrActionRunnerAmbiguousCredential     = errors.New("ambiguous action runner credential")
	ErrActionRunnerSessionUnavailable      = errors.New("exact prepared action runner session unavailable")
	ErrActionRunnerActivationIndeterminate = errors.New("action runner credential activation is indeterminate")
)

type IssueOptions struct {
	TokenName   string
	OrgID       string
	OwnerUserID string
	Metadata    map[string]string
	Scopes      []string
}

// ActionRunnerIssueOptions binds a separately issued remediation credential to
// one tenant and one canonical host identity. The credential is intentionally
// unusable for collector report and configuration endpoints.
type ActionRunnerIssueOptions struct {
	TokenName       string
	OrgID           string
	OwnerUserID     string
	AgentID         string
	Hostname        string
	AuthorizeLocked func() error
}

// ActionRunnerIssueResult carries the newly issued credential together with
// the prior host-bound records it durably replaced. Callers use the replaced
// non-secret identities to invalidate only the superseded live sessions after
// persistence succeeds.
type ActionRunnerIssueResult struct {
	Token    string
	Record   *config.APITokenRecord
	Replaced []config.APITokenRecord
}

func cloneAPITokenRecords(records []config.APITokenRecord) []config.APITokenRecord {
	cloned := make([]config.APITokenRecord, len(records))
	for index := range records {
		cloned[index] = records[index].Clone()
	}
	return cloned
}

func ProxmoxScopes(enableCommands bool) []string {
	scopes := []string{
		config.ScopeAgentReport,
		config.ScopeAgentConfigRead,
	}
	if enableCommands {
		scopes = append(scopes, config.ScopeAgentExec)
	}
	return scopes
}

func HostScopes(enableCommands bool) []string {
	scopes := []string{
		config.ScopeAgentReport,
		config.ScopeAgentConfigRead,
		config.ScopeDockerReport,
		config.ScopeKubernetesReport,
	}
	if enableCommands {
		scopes = append(scopes, config.ScopeAgentExec)
	}
	return scopes
}

// ActionRunnerScopes is the complete authority granted to the separate action
// runtime. Monitoring scopes must be added only by a distinct, explicit grant.
func ActionRunnerScopes() []string {
	return []string{config.ScopeAgentExec}
}

func CommandPolicyIntent(enableCommands bool) string {
	if enableCommands {
		return CommandPolicyIntentEnabled
	}
	return CommandPolicyIntentDisabled
}

func ParseCommandPolicyIntent(record *config.APITokenRecord) (bool, bool) {
	if record == nil {
		return false, false
	}
	switch strings.TrimSpace(record.Metadata[CommandPolicyIntentMetadataKey]) {
	case CommandPolicyIntentEnabled:
		return true, true
	case CommandPolicyIntentDisabled:
		return false, true
	default:
		return false, false
	}
}

func IssueAndPersist(cfg *config.Config, persistence *config.ConfigPersistence, opts IssueOptions) (string, *config.APITokenRecord, error) {
	rawToken, record, _, err := issueAndPersistReplacing(cfg, persistence, opts, nil)
	return rawToken, record, err
}

// IssueAndPersistForOrganization mints an install token for one
// organization of a multi-tenant runtime, typically a tenant org. The record
// goes into the instance inventory, bound to opts.OrgID, because that is the
// inventory agent
// authentication reads: agents never send X-Pulse-Org-ID, so the org binding
// on an instance token is what routes their reports to the organization's
// runtime. A token kept only in the organization's own config copy cannot
// authenticate any agent request. The instance record is the only copy; the
// org's monitor reads it through Monitor.APITokenInventories.
func IssueAndPersistForOrganization(instanceCfg *config.Config, instancePersistence *config.ConfigPersistence, opts IssueOptions) (string, *config.APITokenRecord, error) {
	opts.OrgID = strings.TrimSpace(opts.OrgID)
	if opts.OrgID == "" {
		return "", nil, fmt.Errorf("%w: organization is required", ErrRecord)
	}
	return IssueAndPersist(instanceCfg, instancePersistence, opts)
}

func issueAndPersistReplacing(
	cfg *config.Config,
	persistence *config.ConfigPersistence,
	opts IssueOptions,
	replace func(config.APITokenRecord) bool,
) (string, *config.APITokenRecord, []config.APITokenRecord, error) {
	if cfg == nil {
		return "", nil, nil, fmt.Errorf("config is required")
	}

	rawToken, err := internalauth.GenerateAPIToken()
	if err != nil {
		return "", nil, nil, fmt.Errorf("%w: %w", ErrGeneration, err)
	}

	scopes := opts.Scopes
	if len(scopes) == 0 {
		// A caller that does not declare an authority profile receives a
		// monitoring-only credential. Command authority must always be an
		// explicit install-time choice.
		scopes = ProxmoxScopes(false)
	}
	record, err := config.NewAPITokenRecord(rawToken, opts.TokenName, scopes)
	if err != nil {
		return "", nil, nil, fmt.Errorf("%w: %w", ErrRecord, err)
	}

	record.OrgID = strings.TrimSpace(opts.OrgID)
	setOwnerUserID(record, opts.OwnerUserID)
	if err := mergeMetadata(record, opts.Metadata); err != nil {
		return "", nil, nil, fmt.Errorf("%w: %w", ErrRecord, err)
	}
	if record.Metadata == nil {
		record.Metadata = make(map[string]string)
	}
	if err := normalizeCredentialKind(record); err != nil {
		return "", nil, nil, fmt.Errorf("%w: %w", ErrRecord, err)
	}
	record.Metadata[IssuedAtMetadataKey] = record.CreatedAt.UTC().Format(time.RFC3339)

	config.Mu.Lock()
	defer config.Mu.Unlock()

	replaced := make([]config.APITokenRecord, 0, 1)
	if err := persistence.WithAPITokenWriteLock(func() error {
		if persistence != nil {
			if err := persistence.SyncPendingRootImportTokensAlreadyLocked(cfg); err != nil {
				return fmt.Errorf("%w: %w", ErrPersist, err)
			}
		}
		previousTokens := cloneAPITokenRecords(cfg.APITokens)
		if replace == nil {
			cfg.APITokens = append(cfg.APITokens, *record)
		} else {
			nextTokens := make([]config.APITokenRecord, 0, len(cfg.APITokens)+1)
			for _, existing := range cfg.APITokens {
				if replace(existing) {
					replaced = append(replaced, existing.Clone())
				} else {
					nextTokens = append(nextTokens, existing)
				}
			}
			cfg.APITokens = append(nextTokens, *record)
		}
		cfg.SortAPITokens()
		if persistence != nil {
			if err := persistence.SaveAPITokensAlreadyLocked(cfg.APITokens); err != nil {
				if !config.IsDurablePublishSyncError(err) {
					cfg.APITokens = previousTokens
					cfg.SortAPITokens()
				}
				return fmt.Errorf("%w: %w", ErrPersist, err)
			}
		}
		return nil
	}); err != nil {
		return "", nil, nil, err
	}

	// The caller may keep this result after Mu is released. Later agent binding
	// edits the live metadata, not the issuance snapshot (and vice versa).
	snapshot := record.Clone()
	return rawToken, &snapshot, replaced, nil
}

// IssueActionRunnerAndPersist mints the host-bound credential used by the
// separate action runner. It fails closed on missing tenant/host identity and
// never grants collector report, lookup, configuration, or management scopes.
// actionRunnerSingleBoundOrg returns the authoritative single bound organization
// for an action runner credential using GetBoundOrgs() (matching authentication
// where OrgIDs takes precedence over scalar OrgID).
func actionRunnerSingleBoundOrg(record *config.APITokenRecord) (string, bool) {
	if record == nil {
		return "", false
	}
	orgs := record.GetBoundOrgs()
	if len(orgs) != 1 {
		return "", false
	}
	orgID := strings.TrimSpace(orgs[0])
	if orgID == "" {
		return "", false
	}
	return orgID, true
}

func IssueActionRunnerAndPersist(cfg *config.Config, persistence *config.ConfigPersistence, opts ActionRunnerIssueOptions) (string, *config.APITokenRecord, error) {
	result, err := IssueActionRunnerAndPersistDetailed(cfg, persistence, opts)
	return result.Token, result.Record, err
}

// IssueActionRunnerAndPersistDetailed prepares a bounded action-runner
// activation. The prior active credential remains valid until the replacement
// runner explicitly commits activation after writing its durable health proof.
// Replaced contains only older unactivated credentials removed by this prepare
// step; persistence failure returns an empty result.
func IssueActionRunnerAndPersistDetailed(cfg *config.Config, persistence *config.ConfigPersistence, opts ActionRunnerIssueOptions) (ActionRunnerIssueResult, error) {
	agentID := strings.TrimSpace(opts.AgentID)
	hostname := unifiedresources.NormalizeFullHostname(opts.Hostname)
	organizationID := strings.TrimSpace(opts.OrgID)
	if organizationID == "" {
		return ActionRunnerIssueResult{}, fmt.Errorf("%w: organization id is required", ErrRecord)
	}
	if !actionrunner.IsValidBoundedID(agentID) {
		return ActionRunnerIssueResult{}, fmt.Errorf("%w: canonical agent id is invalid", ErrRecord)
	}
	if hostname == "" {
		return ActionRunnerIssueResult{}, fmt.Errorf("%w: canonical hostname is required", ErrRecord)
	}
	if len(hostname) > 253 {
		return ActionRunnerIssueResult{}, fmt.Errorf("%w: action runner identity exceeds maximum length", ErrRecord)
	}

	tokenName := strings.TrimSpace(opts.TokenName)
	if tokenName == "" {
		tokenName = "action-runner:" + hostname
	}
	rawToken, err := internalauth.GenerateAPIToken()
	if err != nil {
		return ActionRunnerIssueResult{}, fmt.Errorf("%w: %w", ErrGeneration, err)
	}
	record, err := config.NewAPITokenRecord(rawToken, tokenName, ActionRunnerScopes())
	if err != nil {
		return ActionRunnerIssueResult{}, fmt.Errorf("%w: %w", ErrRecord, err)
	}
	record.OrgID = organizationID
	setOwnerUserID(record, opts.OwnerUserID)
	record.Metadata = map[string]string{
		CredentialKindMetadataKey:                CredentialKindActionRunner,
		ActionCapabilityMetadataKey:              ActionCapabilityTypedV1,
		ActionBindingVersionMetadataKey:          ActionBindingVersion,
		ActionRunnerActivationPendingMetadataKey: "true",
		"bound_agent_id":                         agentID,
		"bound_hostname":                         hostname,
		"bound_at":                               time.Now().UTC().Format(time.RFC3339),
		IssuedAtMetadataKey:                      record.CreatedAt.UTC().Format(time.RFC3339),
	}
	if err := normalizeCredentialKind(record); err != nil {
		return ActionRunnerIssueResult{}, fmt.Errorf("%w: %w", ErrRecord, err)
	}
	deadline := time.Now().UTC().Add(ActionRunnerActivationWindow)
	record.ExpiresAt = &deadline

	config.Mu.Lock()
	defer config.Mu.Unlock()
	replaced := make([]config.APITokenRecord, 0, 1)
	if err := persistence.WithAPITokenWriteLock(func() error {
		if persistence != nil {
			if err := persistence.SyncPendingRootImportTokensAlreadyLocked(cfg); err != nil {
				return fmt.Errorf("%w: %w", ErrPersist, err)
			}
		}
		if opts.AuthorizeLocked != nil {
			if err := opts.AuthorizeLocked(); err != nil {
				return err
			}
		}
		previousTokens := cloneAPITokenRecords(cfg.APITokens)
		nextTokens := make([]config.APITokenRecord, 0, len(cfg.APITokens)+1)
		activeIDs := make([]string, 0, 1)
		activeHashes := make([]string, 0, 1)
		for _, existing := range cfg.APITokens {
			boundOrg, singleOrg := actionRunnerSingleBoundOrg(&existing)
			matchingBinding := singleOrg && boundOrg == organizationID &&
				strings.TrimSpace(existing.Metadata[CredentialKindMetadataKey]) == CredentialKindActionRunner &&
				strings.TrimSpace(existing.Metadata["bound_agent_id"]) == agentID
			if !matchingBinding {
				nextTokens = append(nextTokens, existing)
				continue
			}
			if strings.TrimSpace(existing.Metadata[ActionRunnerActivationPendingMetadataKey]) == "true" {
				replaced = append(replaced, existing.Clone())
				continue
			}
			activeIDs = append(activeIDs, strings.TrimSpace(existing.ID))
			if existingHash := strings.TrimSpace(existing.Hash); existingHash != "" {
				activeHashes = append(activeHashes, strings.TrimSpace(existing.ID)+":"+existingHash)
			}
			nextTokens = append(nextTokens, existing)
		}
		// Refuse publication if any surviving record shares a dropped pending
		// predecessor's hash, which would expose a previously shadowed record.
		for _, rep := range replaced {
			repHash := strings.TrimSpace(rep.Hash)
			if repHash == "" {
				continue
			}
			for i := range nextTokens {
				if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(nextTokens[i].Hash)), []byte(repHash)) == 1 {
					return fmt.Errorf("%w: pending action runner credential shares hash with surviving record", ErrActionRunnerAmbiguousCredential)
				}
			}
		}
		if len(activeIDs) > 0 {
			record.Metadata[ActionRunnerReplacesTokenIDsMetadataKey] = strings.Join(activeIDs, ",")
		}
		if len(activeHashes) > 0 {
			record.Metadata[ActionRunnerReplacesTokenHashesMetadataKey] = strings.Join(activeHashes, ",")
		}
		cfg.APITokens = append(nextTokens, *record)
		cfg.SortAPITokens()
		if persistence != nil {
			if err := persistence.SaveAPITokensAlreadyLocked(cfg.APITokens); err != nil {
				if !config.IsDurablePublishSyncError(err) {
					cfg.APITokens = previousTokens
					cfg.SortAPITokens()
				}
				return fmt.Errorf("%w: %w", ErrPersist, err)
			}
		}
		return nil
	}); err != nil {
		return ActionRunnerIssueResult{}, err
	}

	// Activation changes the inventory's pending metadata and deadline. Keep
	// this prepare result independent before releasing the inventory writer.
	snapshot := record.Clone()
	return ActionRunnerIssueResult{Token: rawToken, Record: &snapshot, Replaced: replaced}, nil
}

// ActivateActionRunnerAndPersist commits a prepared credential and revokes the
// exact predecessor set in the same durable token-inventory transaction.
func ActivateActionRunnerAndPersist(cfg *config.Config, persistence *config.ConfigPersistence, tokenID, agentID, hostname string) (*config.APITokenRecord, []config.APITokenRecord, bool, error) {
	return activateActionRunnerAndPersist(cfg, persistence, "", tokenID, "", agentID, hostname, false, nil)
}

// ActionRunnerPromotionTransaction fences session authority across credential
// persistence. Implementations must keep all methods bounded to in-memory map
// mutation and preserve the lock order config.Mu -> session mutex.
type ActionRunnerPromotionTransaction interface {
	Commit() bool
	Rollback()
	FailClosed()
}

// ActivateActionRunnerAndPersistWithPromotion durably activates an action
// runner credential only when the exact prepared transport can be fenced
// before persistence and promoted in the same serialized transaction.
func ActivateActionRunnerAndPersistWithPromotion(cfg *config.Config, persistence *config.ConfigPersistence, tokenID, agentID, hostname string, beginPromotion func() (ActionRunnerPromotionTransaction, bool)) (*config.APITokenRecord, []config.APITokenRecord, bool, error) {
	return activateActionRunnerAndPersist(cfg, persistence, "", tokenID, "", agentID, hostname, true, beginPromotion)
}

func ActivateActionRunnerAndPersistWithPromotionForHash(cfg *config.Config, persistence *config.ConfigPersistence, tokenID, expectedHash, agentID, hostname string, beginPromotion func() (ActionRunnerPromotionTransaction, bool)) (*config.APITokenRecord, []config.APITokenRecord, bool, error) {
	return activateActionRunnerAndPersist(cfg, persistence, "", tokenID, expectedHash, agentID, hostname, true, beginPromotion)
}

func ActivateActionRunnerAndPersistWithPromotionForAdmission(cfg *config.Config, persistence *config.ConfigPersistence, expectedOrgID, tokenID, expectedHash, agentID, hostname string, beginPromotion func() (ActionRunnerPromotionTransaction, bool)) (*config.APITokenRecord, []config.APITokenRecord, bool, error) {
	return activateActionRunnerAndPersist(cfg, persistence, expectedOrgID, tokenID, expectedHash, agentID, hostname, true, beginPromotion)
}

func activateActionRunnerAndPersist(cfg *config.Config, persistence *config.ConfigPersistence, expectedOrgID, tokenID, expectedHash, agentID, hostname string, requireDurablePromotion bool, beginPromotion func() (ActionRunnerPromotionTransaction, bool)) (*config.APITokenRecord, []config.APITokenRecord, bool, error) {
	if cfg == nil {
		return nil, nil, false, fmt.Errorf("%w: config is required", ErrRecord)
	}
	if persistence == nil {
		return nil, nil, false, fmt.Errorf("%w: durable persistence is required", ErrPersist)
	}
	if requireDurablePromotion && beginPromotion == nil {
		return nil, nil, false, fmt.Errorf("%w: prepared session promotion is required", ErrActionRunnerSessionUnavailable)
	}
	expectedOrgID = strings.TrimSpace(expectedOrgID)
	tokenID = strings.TrimSpace(tokenID)
	expectedHash = strings.TrimSpace(expectedHash)
	agentID = strings.TrimSpace(agentID)
	hostname = unifiedresources.NormalizeFullHostname(hostname)
	if tokenID == "" || agentID == "" || hostname == "" {
		return nil, nil, false, fmt.Errorf("%w: complete activation identity is required", ErrRecord)
	}

	config.Mu.Lock()
	defer config.Mu.Unlock()
	var (
		outActivated *config.APITokenRecord
		outRevoked   []config.APITokenRecord
		outIndet     bool
		outErr       error
	)
	_ = persistence.WithAPITokenWriteLock(func() error {
		if err := persistence.SyncPendingRootImportTokensAlreadyLocked(cfg); err != nil {
			outErr = fmt.Errorf("%w: %w", ErrPersist, err)
			return nil
		}
		outActivated, outRevoked, outIndet, outErr = activateActionRunnerAlreadyLocked(cfg, persistence, expectedOrgID, tokenID, expectedHash, agentID, hostname, requireDurablePromotion, beginPromotion)
		return nil
	})
	return outActivated, outRevoked, outIndet, outErr
}

func activateActionRunnerAlreadyLocked(cfg *config.Config, persistence *config.ConfigPersistence, expectedOrgID, tokenID, expectedHash, agentID, hostname string, requireDurablePromotion bool, beginPromotion func() (ActionRunnerPromotionTransaction, bool)) (*config.APITokenRecord, []config.APITokenRecord, bool, error) {
	index := -1
	for candidateIndex := range cfg.APITokens {
		candidate := &cfg.APITokens[candidateIndex]
		if expectedHash != "" {
			if subtle.ConstantTimeCompare([]byte(candidate.Hash), []byte(expectedHash)) != 1 {
				continue
			}
			// Authentication stops at the first matching credential hash.
			if candidate.ID != tokenID {
				break
			}
			index = candidateIndex
			break
		}
		if candidate.ID == tokenID {
			index = candidateIndex
			break
		}
	}
	if index < 0 {
		return nil, nil, false, fmt.Errorf("%w: action runner credential not found", ErrRecord)
	}
	if expectedHash == "" && cfg.APITokens[index].Hash != "" {
		// Even without an explicit expectedHash, reject promotion if an earlier
		// record shadows this credential's hash.
		for earlier := 0; earlier < index; earlier++ {
			if subtle.ConstantTimeCompare([]byte(cfg.APITokens[earlier].Hash), []byte(cfg.APITokens[index].Hash)) == 1 {
				return nil, nil, false, fmt.Errorf("%w: action runner credential shadowed by earlier hash", ErrRecord)
			}
		}
	}
	record := &cfg.APITokens[index]
	// High #3: Revalidate the COMPLETE admission against the locked live record
	// (expiry, execution scope, single bound org, runtime role, capability,
	// binding version, bound_agent_id, bound_hostname) BEFORE promotion.
	recordOrgs := record.GetBoundOrgs()
	orgValid := expectedOrgID == "" || (len(recordOrgs) == 1 && strings.TrimSpace(recordOrgs[0]) == expectedOrgID)
	hostnameMatch := unifiedresources.HostnamesEquivalent(record.Metadata["bound_hostname"], hostname)
	if expectedOrgID != "" {
		// High #2: For admission-pinned promotion, require an exact normalized
		// full hostname match with the admitted record so distinct FQDNs sharing
		// a short name cannot satisfy a changed credential binding.
		hostnameMatch = unifiedresources.NormalizeFullHostname(record.Metadata["bound_hostname"]) == unifiedresources.NormalizeFullHostname(hostname)
	}
	if record.IsExpired() ||
		!record.HasScope(config.ScopeAgentExec) ||
		!orgValid ||
		strings.TrimSpace(record.Metadata[CredentialKindMetadataKey]) != CredentialKindActionRunner ||
		strings.TrimSpace(record.Metadata[ActionCapabilityMetadataKey]) != ActionCapabilityTypedV1 ||
		strings.TrimSpace(record.Metadata[ActionBindingVersionMetadataKey]) != ActionBindingVersion ||
		strings.TrimSpace(record.Metadata["bound_agent_id"]) != agentID ||
		!hostnameMatch {
		return nil, nil, false, fmt.Errorf("%w: action runner activation binding mismatch", ErrRecord)
	}
	if strings.TrimSpace(record.Metadata[ActionRunnerActivationPendingMetadataKey]) != "true" {
		clone := record.Clone()
		return &clone, nil, false, nil
	}
	var promotion ActionRunnerPromotionTransaction
	if beginPromotion != nil {
		var ok bool
		promotion, ok = beginPromotion()
		if !ok || promotion == nil {
			return nil, nil, false, ErrActionRunnerSessionUnavailable
		}
	}

	previousTokens := cloneAPITokenRecords(cfg.APITokens)
	replaceIDs := make(map[string]struct{})
	for _, replacedID := range strings.Split(record.Metadata[ActionRunnerReplacesTokenIDsMetadataKey], ",") {
		if replacedID = strings.TrimSpace(replacedID); replacedID != "" && replacedID != tokenID {
			replaceIDs[replacedID] = struct{}{}
		}
	}
	replaceHashes := make(map[string][]string)
	for _, pair := range strings.Split(record.Metadata[ActionRunnerReplacesTokenHashesMetadataKey], ",") {
		if idPart, hashPart, ok := strings.Cut(strings.TrimSpace(pair), ":"); ok {
			idPart = strings.TrimSpace(idPart)
			hashPart = strings.TrimSpace(hashPart)
			if idPart != "" && hashPart != "" {
				replaceHashes[idPart] = append(replaceHashes[idPart], hashPart)
			}
		}
	}
	// High #4 / Round 42 High #3: Every predecessor revocation requires a
	// positive constant-time hash pin, preserving ALL exact (id, hash) pairs
	// when multiple predecessor records share an ID.
	for replacedID := range replaceIDs {
		if len(replaceHashes[replacedID]) == 0 {
			if promotion != nil {
				promotion.Rollback()
			}
			return nil, nil, false, fmt.Errorf("%w: pending action runner rotation missing predecessor hash pins, reissue credential", ErrRecord)
		}
	}
	delete(record.Metadata, ActionRunnerActivationPendingMetadataKey)
	delete(record.Metadata, ActionRunnerReplacesTokenIDsMetadataKey)
	delete(record.Metadata, ActionRunnerReplacesTokenHashesMetadataKey)
	record.ExpiresAt = nil
	activated := record.Clone()
	revoked := make([]config.APITokenRecord, 0, len(replaceIDs))
	nextTokens := make([]config.APITokenRecord, 0, len(cfg.APITokens))
	for _, existing := range cfg.APITokens {
		if _, remove := replaceIDs[existing.ID]; remove {
			hashMatch := false
			for _, expectedPredHash := range replaceHashes[existing.ID] {
				if subtle.ConstantTimeCompare([]byte(existing.Hash), []byte(expectedPredHash)) == 1 {
					hashMatch = true
					break
				}
			}
			existingOrgs := existing.GetBoundOrgs()
			bindingMatch := strings.TrimSpace(existing.Metadata[CredentialKindMetadataKey]) == CredentialKindActionRunner &&
				strings.TrimSpace(existing.Metadata["bound_agent_id"]) == agentID &&
				len(recordOrgs) == len(existingOrgs) && (len(recordOrgs) == 0 || strings.TrimSpace(recordOrgs[0]) == strings.TrimSpace(existingOrgs[0]))
			if hashMatch && bindingMatch {
				revoked = append(revoked, existing.Clone())
				continue
			}
		}
		nextTokens = append(nextTokens, existing)
	}
	// Fail closed if any surviving record shares a hash with a revoked
	// predecessor (or if the activated credential itself shares a hash with
	// another surviving record) so rotation can never expose a shadowed record.
	activatedHashMatches := 0
	for _, surviving := range nextTokens {
		if subtle.ConstantTimeCompare([]byte(surviving.Hash), []byte(activated.Hash)) == 1 {
			activatedHashMatches++
			if activatedHashMatches > 1 {
				cfg.APITokens = previousTokens
				cfg.SortAPITokens()
				if promotion != nil {
					promotion.Rollback()
				}
				return nil, nil, false, fmt.Errorf("%w: duplicate activated credential hash", ErrActionRunnerAmbiguousCredential)
			}
		}
		for _, rev := range revoked {
			if subtle.ConstantTimeCompare([]byte(surviving.Hash), []byte(rev.Hash)) == 1 {
				cfg.APITokens = previousTokens
				cfg.SortAPITokens()
				if promotion != nil {
					promotion.Rollback()
				}
				return nil, nil, false, fmt.Errorf("%w: revoked predecessor hash survives in another record", ErrActionRunnerAmbiguousCredential)
			}
		}
	}
	cfg.APITokens = nextTokens
	cfg.SortAPITokens()
	if err := persistence.SaveAPITokensAlreadyLocked(cfg.APITokens); err != nil {
		if config.IsDurablePublishSyncError(err) {
			// Rename already published the activated inventory on disk: keep memory
			// aligned and fail closed instead of reverting promotion.
			if promotion != nil {
				promotion.FailClosed()
			}
			return &activated, revoked, true, fmt.Errorf("%w: directory sync failed after publish: %v", ErrActionRunnerActivationIndeterminate, err)
		}
		cfg.APITokens = previousTokens
		cfg.SortAPITokens()
		if promotion != nil {
			promotion.Rollback()
		}
		return nil, nil, false, fmt.Errorf("%w: %w", ErrPersist, err)
	}
	if promotion != nil && !promotion.Commit() {
		if err := persistence.SaveAPITokensAlreadyLocked(previousTokens); err != nil {
			if config.IsDurablePublishSyncError(err) {
				cfg.APITokens = previousTokens
				cfg.SortAPITokens()
				promotion.FailClosed()
				return nil, nil, false, fmt.Errorf("%w: rollback directory sync failed: %v", ErrActionRunnerActivationIndeterminate, err)
			}
			// The activation inventory was the last state known to reach durable
			// storage. Keep memory aligned with that state and force repair rather
			// than exposing pending memory against an active on-disk credential.
			promotion.FailClosed()
			return &activated, revoked, true, fmt.Errorf("%w: rollback persistence failed: %v", ErrActionRunnerActivationIndeterminate, err)
		}
		cfg.APITokens = previousTokens
		cfg.SortAPITokens()
		promotion.Rollback()
		return nil, nil, false, ErrActionRunnerSessionUnavailable
	}
	return &activated, revoked, true, nil
}

// CancelPendingActionRunnerAndPersist atomically makes a prepared replacement
// unusable before an installer restores its predecessor. A status snapshot is
// deliberately insufficient: only successful durable removal under the same
// inventory lock used by activation is rollback authority.
func CancelPendingActionRunnerAndPersist(cfg *config.Config, persistence *config.ConfigPersistence, tokenID, organizationID, agentID, hostname string) (*config.APITokenRecord, error) {
	return CancelPendingActionRunnerAndPersistForHash(cfg, persistence, tokenID, "", organizationID, agentID, hostname)
}

func CancelPendingActionRunnerAndPersistForHash(cfg *config.Config, persistence *config.ConfigPersistence, tokenID, expectedHash, organizationID, agentID, hostname string) (*config.APITokenRecord, error) {
	if cfg == nil || persistence == nil {
		return nil, fmt.Errorf("%w: config and durable persistence are required", ErrPersist)
	}
	tokenID = strings.TrimSpace(tokenID)
	expectedHash = strings.TrimSpace(expectedHash)
	organizationID = strings.TrimSpace(organizationID)
	agentID = strings.TrimSpace(agentID)
	hostname = unifiedresources.NormalizeFullHostname(hostname)
	if tokenID == "" || organizationID == "" || agentID == "" || hostname == "" {
		return nil, fmt.Errorf("%w: complete cancellation identity is required", ErrRecord)
	}

	config.Mu.Lock()
	defer config.Mu.Unlock()
	var (
		outRemoved *config.APITokenRecord
		outErr     error
	)
	_ = persistence.WithAPITokenWriteLock(func() error {
		if err := persistence.SyncPendingRootImportTokensAlreadyLocked(cfg); err != nil {
			outErr = fmt.Errorf("%w: %w", ErrPersist, err)
			return nil
		}
		cfg.SortAPITokens()
		index := -1
		if expectedHash != "" {
			hashMatches := 0
			for candidateIndex := range cfg.APITokens {
				candidate := &cfg.APITokens[candidateIndex]
				if subtle.ConstantTimeCompare([]byte(candidate.Hash), []byte(expectedHash)) != 1 {
					continue
				}
				hashMatches++
				if hashMatches > 1 {
					outErr = fmt.Errorf("%w: duplicate pending action runner credential hash", ErrActionRunnerAmbiguousCredential)
					return nil
				}
				if strings.TrimSpace(candidate.ID) == tokenID {
					index = candidateIndex
				}
			}
		} else {
			for candidateIndex := range cfg.APITokens {
				candidate := &cfg.APITokens[candidateIndex]
				if strings.TrimSpace(candidate.ID) != tokenID {
					continue
				}
				// Ensure no earlier record shares this candidate's hash.
				shadowed := false
				for earlier := 0; earlier < candidateIndex; earlier++ {
					if subtle.ConstantTimeCompare([]byte(cfg.APITokens[earlier].Hash), []byte(candidate.Hash)) == 1 {
						shadowed = true
						break
					}
				}
				if !shadowed {
					index = candidateIndex
				}
				break
			}
		}
		if index < 0 {
			outErr = fmt.Errorf("%w: action runner credential not found", ErrRecord)
			return nil
		}
		record := &cfg.APITokens[index]
		boundOrg, singleOrg := actionRunnerSingleBoundOrg(record)
		if record.IsExpired() || !singleOrg || boundOrg != organizationID ||
			strings.TrimSpace(record.Metadata[CredentialKindMetadataKey]) != CredentialKindActionRunner ||
			strings.TrimSpace(record.Metadata[RuntimeRoleMetadataKey]) != CredentialKindActionRunner ||
			strings.TrimSpace(record.Metadata[ActionCapabilityMetadataKey]) != ActionCapabilityTypedV1 ||
			strings.TrimSpace(record.Metadata[ActionBindingVersionMetadataKey]) != ActionBindingVersion ||
			strings.TrimSpace(record.Metadata["bound_agent_id"]) != agentID ||
			!unifiedresources.HostnamesEquivalent(record.Metadata["bound_hostname"], hostname) {
			outErr = fmt.Errorf("%w: action runner cancellation binding mismatch", ErrRecord)
			return nil
		}
		if err := internalauth.ValidateRoleScopes(CredentialKindActionRunner, record.Scopes); err != nil {
			outErr = fmt.Errorf("%w: action runner cancellation authority mismatch: %v", ErrRecord, err)
			return nil
		}
		if strings.TrimSpace(record.Metadata[ActionRunnerActivationPendingMetadataKey]) != "true" {
			outErr = ErrActionRunnerAlreadyActivated
			return nil
		}
		for _, replacedID := range strings.Split(record.Metadata[ActionRunnerReplacesTokenIDsMetadataKey], ",") {
			replacedID = strings.TrimSpace(replacedID)
			if replacedID == tokenID {
				outErr = fmt.Errorf("%w: invalid pending replacement structure", ErrRecord)
				return nil
			}
		}
		previousTokens := cloneAPITokenRecords(cfg.APITokens)
		removed := record.Clone()
		cfg.APITokens = append(cfg.APITokens[:index], cfg.APITokens[index+1:]...)
		cfg.SortAPITokens()
		if err := persistence.SaveAPITokensAlreadyLocked(cfg.APITokens); err != nil {
			if config.IsDurablePublishSyncError(err) {
				// Rename already published the removal on disk and live memory kept it;
				// return the removed record so the caller still tombstones pending sockets.
				outRemoved = &removed
			} else {
				cfg.APITokens = previousTokens
				cfg.SortAPITokens()
			}
			outErr = fmt.Errorf("%w: %w", ErrPersist, err)
			return nil
		}
		outRemoved = &removed
		return nil
	})
	return outRemoved, outErr
}

func normalizeCredentialKind(record *config.APITokenRecord) error {
	if record == nil {
		return nil
	}
	kind := strings.TrimSpace(record.Metadata[CredentialKindMetadataKey])
	hasExec := record.HasScope(config.ScopeAgentExec)
	if kind == "" {
		if hasExec {
			// Existing combined collector/command issuance remains available only
			// as an explicit compatibility class while deployments migrate.
			kind = CredentialKindLegacyFullTrust
		} else {
			kind = CredentialKindMonitoringCollector
		}
		record.Metadata[CredentialKindMetadataKey] = kind
	}
	switch kind {
	case CredentialKindMonitoringCollector:
		if err := internalauth.ValidateRoleScopes(kind, record.Scopes); err != nil {
			return err
		}
	case CredentialKindActionRunner:
		if err := internalauth.ValidateRoleScopes(kind, record.Scopes); err != nil {
			return err
		}
		if strings.TrimSpace(record.Metadata[ActionCapabilityMetadataKey]) != ActionCapabilityTypedV1 {
			return errors.New("action runner credential requires the typed action capability")
		}
	case CredentialKindLegacyFullTrust:
		if !hasExec {
			return errors.New("legacy full-trust credential requires agent:exec")
		}
	default:
		return fmt.Errorf("unsupported agent credential kind %q", kind)
	}
	return nil
}

func OwnerUserID(record config.APITokenRecord) string {
	return strings.TrimSpace(record.Metadata[OwnerUserIDMetadataKey])
}

func setOwnerUserID(record *config.APITokenRecord, ownerUserID string) {
	ownerUserID = strings.TrimSpace(ownerUserID)
	if record == nil || ownerUserID == "" || strings.HasPrefix(ownerUserID, "token:") {
		return
	}
	if record.Metadata == nil {
		record.Metadata = make(map[string]string)
	}
	record.Metadata[OwnerUserIDMetadataKey] = ownerUserID
}

func mergeMetadata(record *config.APITokenRecord, metadata map[string]string) error {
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
		if key == OwnerUserIDMetadataKey {
			return fmt.Errorf("reserved token metadata key %q cannot be supplied by caller metadata", OwnerUserIDMetadataKey)
		}
		record.Metadata[key] = value
	}
	return nil
}
