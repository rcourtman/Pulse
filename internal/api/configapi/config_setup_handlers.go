package configapi

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/rcourtman/pulse-go-rewrite/internal/api/agenttokens"
	"github.com/rcourtman/pulse-go-rewrite/internal/api/apicontext"
	"github.com/rcourtman/pulse-go-rewrite/internal/api/apihttp"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	discoveryinternal "github.com/rcourtman/pulse-go-rewrite/internal/discovery"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/internal/system"
	"github.com/rcourtman/pulse-go-rewrite/internal/websocket"
	internalauth "github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pbs"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/rs/zerolog/log"
)

// agentAutoRegContextKey marks a request authenticated via agent:report token.
// Ordinary runtime tokens remain update-only. A Proxmox install token minted by
// a settings:write endpoint may additionally carry a bounded grant to create
// the declared PVE/PBS source: one create per canonical type, each one-shot,
// all of them sharing the token's single mint-age TTL and hostname binding.
type agentAutoRegContextKey struct{}

type agentAutoRegAuth struct {
	tokenID          string
	tokenHash        string
	ownerUser        string
	requestOrgID     string
	inventoryCfg     *config.Config
	installBootstrap bool
}

func proxmoxTokenOwnerUser(record *config.APITokenRecord) string {
	if record == nil || record.Metadata == nil {
		return ""
	}
	return strings.TrimSpace(record.Metadata["owner_user_id"])
}

// findAuthoritativeProxmoxBootstrapToken enforces authentication's
// first-matching-hash rule on the sorted inventory so a shadowing record with
// the same hash blocks hostname binding and grant consumption.
func findAuthoritativeProxmoxBootstrapToken(tokens []config.APITokenRecord, inventory monitoring.APITokenInventory, auth agentAutoRegAuth) *config.APITokenRecord {
	for i := range tokens {
		candidate := &tokens[i]
		if subtle.ConstantTimeCompare([]byte(candidate.Hash), []byte(auth.tokenHash)) != 1 {
			continue
		}
		if candidate.ID != auth.tokenID || !inventory.Owns(candidate) || !matchesProxmoxBootstrapToken(candidate, auth.tokenHash, auth.ownerUser, auth.requestOrgID) {
			return nil
		}
		return candidate
	}
	return nil
}

func matchesProxmoxBootstrapToken(record *config.APITokenRecord, expectedHash, expectedOwner, requestOrgID string) bool {
	if record == nil || record.IsExpired() {
		return false
	}
	if !record.HasScope(config.ScopeAgentReport) {
		return false
	}
	orgID := strings.TrimSpace(requestOrgID)
	if orgID == "" {
		orgID = "default"
	}
	if !record.IsLegacyToken() && !record.CanAccessOrg(orgID) {
		return false
	}
	if expectedHash != "" && subtle.ConstantTimeCompare([]byte(record.Hash), []byte(expectedHash)) != 1 {
		return false
	}
	if expectedHash != "" && proxmoxTokenOwnerUser(record) != expectedOwner {
		return false
	}
	return true
}

func findAdmittedAutoRegTokenLocked(inventories []monitoring.APITokenInventory, auth agentAutoRegAuth) (*config.APITokenRecord, bool) {
	tokenID := strings.TrimSpace(auth.tokenID)
	if tokenID == "" {
		return nil, false
	}
	for _, inventory := range inventories {
		if inventory.Config == nil || config.HasPendingRootTokensImportForConfig(inventory.Config) {
			continue
		}
		if auth.inventoryCfg != nil && inventory.Config != auth.inventoryCfg {
			continue
		}
		if auth.tokenHash != "" {
			// Copy and sort under RLock so we enforce first-matching-hash without
			// mutating APITokens or accepting a shadowed record.
			copied := make([]config.APITokenRecord, len(inventory.Config.APITokens))
			copy(copied, inventory.Config.APITokens)
			config.SortAPITokens(copied)
			if rec := findAuthoritativeProxmoxBootstrapToken(copied, inventory, auth); rec != nil {
				clone := rec.Clone()
				return &clone, true
			}
			continue
		}
		record, _, ok := monitoring.FindAPITokenLocked([]monitoring.APITokenInventory{inventory}, tokenID)
		if ok && matchesProxmoxBootstrapToken(record, auth.tokenHash, auth.ownerUser, auth.requestOrgID) {
			clone := record.Clone()
			return &clone, true
		}
	}
	return nil, false
}

func getAgentAutoRegAuth(ctx context.Context) (agentAutoRegAuth, bool) {
	v, ok := ctx.Value(agentAutoRegContextKey{}).(agentAutoRegAuth)
	return v, ok
}

func isAgentAutoRegAuth(ctx context.Context) bool {
	_, ok := getAgentAutoRegAuth(ctx)
	return ok
}

const (
	proxmoxInstallRegistrationCompletedKey = "proxmox_registration_completed"
	proxmoxInstallRegistrationTypeKey      = "proxmox_registration_type"
	proxmoxInstallRegistrationHostnameKey  = "proxmox_registration_hostname"
	proxmoxInstallRegistrationHostKey      = "proxmox_registration_host"
	proxmoxInstallRegistrationNodeKey      = "proxmox_registration_node"
	proxmoxInstallRegistrationAtKey        = "proxmox_registration_at"
	// proxmoxInstallRegistrationConsumedTypesKey lists the canonical Proxmox
	// types whose one-shot source-creation grant this token has already spent.
	// Its presence is also the marker that distinguishes a record written by a
	// per-type-aware server from a pre-#1644-followup record, where the bare
	// proxmox_registration_completed flag meant "every type is spent".
	proxmoxInstallRegistrationConsumedTypesKey = "proxmox_registration_consumed_types"
	// agentInstallTokenIssuedAtKey records when an install token was minted so
	// the one-shot source-creation grant can expire independently of the
	// token's own (unbounded) reporting lifetime.
	agentInstallTokenIssuedAtKey = "install_issued_at"
)

// canonicalAutoRegisterTypes is the fixed set of source types an install token
// may bootstrap. A combined PVE+PBS host — an officially supported deployment —
// consumes one grant per type, so the set doubles as the "everything is spent"
// expansion for legacy completion markers.
var canonicalAutoRegisterTypes = []string{"pve", "pbs"}

// proxmoxInstallRegistrationTypedKey suffixes a registration metadata key with
// the canonical type it describes, so a combined host keeps the PVE and PBS
// completion details side by side instead of overwriting one with the other.
func proxmoxInstallRegistrationTypedKey(baseKey, nodeType string) string {
	return baseKey + "_" + strings.TrimSpace(nodeType)
}

// proxmoxInstallRegistrationConsumedTypeSet reports which canonical types have
// already spent their bootstrap grant on this token.
//
// tracked distinguishes the two record shapes. A record written by a per-type
// server carries proxmox_registration_consumed_types and the returned set is
// exactly what it lists. A record written before per-type consumption existed
// carries only proxmox_registration_completed=true, which meant the token was
// spent outright; those expand to every canonical type so an upgrade can never
// hand an already-used token a second create. A consumed-types value that
// parses to nothing usable falls back to the same conservative expansion.
func proxmoxInstallRegistrationConsumedTypeSet(record *config.APITokenRecord) (map[string]struct{}, bool) {
	if record == nil {
		return nil, false
	}
	consumed := make(map[string]struct{}, len(canonicalAutoRegisterTypes))
	for _, raw := range strings.Split(record.Metadata[proxmoxInstallRegistrationConsumedTypesKey], ",") {
		nodeType := strings.TrimSpace(raw)
		if isCanonicalAutoRegisterType(nodeType) {
			consumed[nodeType] = struct{}{}
		}
	}
	if len(consumed) > 0 {
		return consumed, true
	}
	if strings.EqualFold(strings.TrimSpace(record.Metadata[proxmoxInstallRegistrationCompletedKey]), "true") {
		for _, nodeType := range canonicalAutoRegisterTypes {
			consumed[nodeType] = struct{}{}
		}
	}
	return consumed, false
}

// proxmoxInstallRegistrationConsumedForType reports whether requestedType has
// already spent its one-shot grant on this token.
func proxmoxInstallRegistrationConsumedForType(record *config.APITokenRecord, requestedType string) bool {
	consumed, _ := proxmoxInstallRegistrationConsumedTypeSet(record)
	_, spent := consumed[strings.TrimSpace(requestedType)]
	return spent
}

// proxmoxInstallRegistrationConsumedTypesValue renders the consumed-type set
// plus requestedType in a stable order, so the metadata value does not churn
// with map iteration and stays readable in a token dump.
func proxmoxInstallRegistrationConsumedTypesValue(record *config.APITokenRecord, requestedType string) string {
	consumed, _ := proxmoxInstallRegistrationConsumedTypeSet(record)
	if consumed == nil {
		consumed = make(map[string]struct{}, len(canonicalAutoRegisterTypes))
	}
	consumed[strings.TrimSpace(requestedType)] = struct{}{}

	ordered := make([]string, 0, len(canonicalAutoRegisterTypes))
	for _, nodeType := range canonicalAutoRegisterTypes {
		if _, ok := consumed[nodeType]; ok {
			ordered = append(ordered, nodeType)
		}
	}
	return strings.Join(ordered, ",")
}

// proxmoxInstallBootstrapGrantTTL bounds how long after mint the one-shot
// Proxmox source-creation grant stays exercisable. Install tokens are minted
// without an expiry because the agent keeps reporting with them forever, so
// without this bound every host install token on a Proxmox box would carry a
// live create-a-source capability for the lifetime of the install. The window
// only has to cover copy-paste-and-run of the installer command.
const proxmoxInstallBootstrapGrantTTL = 24 * time.Hour

const ProxmoxInstallBootstrapGrantTTL = proxmoxInstallBootstrapGrantTTL

// proxmoxInstallGrantExpiredMessage is the distinct denial log for a grant
// that was otherwise valid but is past proxmoxInstallBootstrapGrantTTL. The
// request still takes the ordinary update-only path and its 403.
const proxmoxInstallGrantExpiredMessage = "Proxmox install bootstrap grant expired; install token stays update-only"

const ProxmoxInstallGrantExpiredMessage = proxmoxInstallGrantExpiredMessage

// proxmoxInstallGrantIssuedAt resolves the grant clock for a token record.
// Tokens minted after #1644 carry an explicit install_issued_at; older records
// fall back to the token's own creation timestamp. A record with neither is
// treated as having no grant clock at all, which fails the grant closed.
func proxmoxInstallGrantIssuedAt(record *config.APITokenRecord) (time.Time, bool) {
	if record == nil {
		return time.Time{}, false
	}
	if raw := strings.TrimSpace(record.Metadata[agentInstallTokenIssuedAtKey]); raw != "" {
		if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
			return parsed.UTC(), true
		}
	}
	if !record.CreatedAt.IsZero() {
		return record.CreatedAt.UTC(), true
	}
	return time.Time{}, false
}

func proxmoxInstallGrantExpiredAt(record *config.APITokenRecord, now time.Time) bool {
	issuedAt, ok := proxmoxInstallGrantIssuedAt(record)
	if !ok {
		return true
	}
	return now.UTC().Sub(issuedAt) >= proxmoxInstallBootstrapGrantTTL
}

// installTokenTypeGrantsBootstrap decides whether an install token minted for
// installType may bootstrap a source of requestedType. Proxmox-typed tokens
// stay pinned to their declared type. A generic host-agent install token may
// bootstrap either canonical Proxmox type: the unified installer auto-detects
// PVE/PBS on the target machine (#1644), and a host with both installed is an
// officially supported deployment, so it gets one create for each. The token is
// still bounded by the same settings:write mint requirement, the same per-type
// one-shot completion marker, and the same first-use hostname binding as a
// typed token — the binding is shared across types, so whichever type registers
// first pins the hostname for both.
func installTokenTypeGrantsBootstrap(installType, requestedType string) bool {
	if installType == requestedType && isCanonicalAutoRegisterType(requestedType) {
		return true
	}
	return installType == agentInstallTypeHost && isCanonicalAutoRegisterType(requestedType)
}

// proxmoxInstallGrantEligible applies every bootstrap-grant bound except the
// mint-age TTL. It is split out so an expired-but-otherwise-valid grant can be
// reported with its own denial log instead of being indistinguishable from a
// token that never held a grant.
func proxmoxInstallGrantEligible(record *config.APITokenRecord, req *AutoRegisterRequest) bool {
	if record == nil || req == nil || strings.TrimSpace(req.Source) != "agent" {
		return false
	}
	if proxmoxInstallRegistrationConsumedForType(record, req.Type) {
		return false
	}
	if !installTokenTypeGrantsBootstrap(strings.TrimSpace(record.Metadata["install_type"]), strings.TrimSpace(req.Type)) {
		return false
	}
	switch strings.TrimSpace(record.Metadata["issued_via"]) {
	case agentInstallIssuedViaConfig, agentInstallIssuedViaHosted:
	default:
		return false
	}
	requestedHostname := strings.TrimSpace(req.ServerName)
	if requestedHostname == "" {
		return false
	}
	if boundHostname := strings.TrimSpace(record.Metadata["bound_hostname"]); boundHostname != "" {
		return strings.EqualFold(boundHostname, requestedHostname)
	}
	return true
}

// proxmoxInstallGrantExpiredForRequest reports a grant that would have been
// exercisable but for the mint-age TTL.
func proxmoxInstallGrantExpiredForRequest(record *config.APITokenRecord, req *AutoRegisterRequest) bool {
	return proxmoxInstallGrantEligible(record, req) &&
		proxmoxInstallGrantExpiredAt(record, time.Now().UTC())
}

func canBootstrapProxmoxInstallRegistration(record *config.APITokenRecord, req *AutoRegisterRequest) bool {
	return canBootstrapProxmoxInstallRegistrationAt(record, req, time.Now().UTC())
}

func canBootstrapProxmoxInstallRegistrationAt(record *config.APITokenRecord, req *AutoRegisterRequest, now time.Time) bool {
	return proxmoxInstallGrantEligible(record, req) && !proxmoxInstallGrantExpiredAt(record, now)
}

func CanBootstrapProxmoxInstallRegistrationAt(record *config.APITokenRecord, req *AutoRegisterRequest, now time.Time) bool {
	return canBootstrapProxmoxInstallRegistrationAt(record, req, now)
}

func ProxmoxInstallGrantEligible(record *config.APITokenRecord, req *AutoRegisterRequest) bool {
	return proxmoxInstallGrantEligible(record, req)
}

// completedProxmoxInstallRegistrationMatches reports that this exact
// type-and-hostname registration is the one that already spent its grant, which
// makes a repeat completion a no-op rather than a denial. It is deliberately
// narrower than proxmoxInstallRegistrationConsumedForType: a spent grant for a
// different hostname is still a refusal.
func completedProxmoxInstallRegistrationMatches(record *config.APITokenRecord, req *AutoRegisterRequest) bool {
	if record == nil || req == nil {
		return false
	}
	requestedType := strings.TrimSpace(req.Type)
	requestedHostname := strings.TrimSpace(req.ServerName)

	consumed, tracked := proxmoxInstallRegistrationConsumedTypeSet(record)
	if _, spent := consumed[requestedType]; !spent {
		return false
	}
	if !tracked {
		// Legacy record: the single completion block describes the one
		// registration this token performed, whatever type it was for.
		return strings.TrimSpace(record.Metadata[proxmoxInstallRegistrationTypeKey]) == requestedType &&
			strings.EqualFold(
				strings.TrimSpace(record.Metadata[proxmoxInstallRegistrationHostnameKey]),
				requestedHostname,
			)
	}
	completedHostname := strings.TrimSpace(
		record.Metadata[proxmoxInstallRegistrationTypedKey(proxmoxInstallRegistrationHostnameKey, requestedType)],
	)
	return completedHostname != "" && strings.EqualFold(completedHostname, requestedHostname)
}

// prepareProxmoxInstallBootstrap binds an unused install token to the first
// fully validated host request that presents it.
func (h *ConfigHandlers) prepareProxmoxInstallBootstrap(ctx context.Context, req *AutoRegisterRequest) (bool, error) {
	auth, ok := getAgentAutoRegAuth(ctx)
	if !ok || !auth.installBootstrap || strings.TrimSpace(auth.tokenID) == "" {
		return false, nil
	}

	inventories := h.agentTokenInventories(ctx)
	config.Mu.Lock()
	defer config.Mu.Unlock()

	if len(inventories) == 0 {
		return false, fmt.Errorf("configuration unavailable")
	}
	for _, inventory := range inventories {
		if inventory.Config == nil || (auth.inventoryCfg != nil && inventory.Config != auth.inventoryCfg) {
			continue
		}
		var (
			found   bool
			allowed bool
			txErr   error
		)
		_ = inventory.Persistence.WithAPITokenWriteLock(func() error {
			var (
				tokens    []config.APITokenRecord
				usingDisk bool
				record    *config.APITokenRecord
			)
			if inventory.Persistence != nil {
				if err := inventory.Persistence.SyncPendingRootImportTokensAlreadyLocked(inventory.Config); err != nil {
					txErr = err
					return nil
				}
				diskTokens, diskExists, loadErr := inventory.Persistence.LoadAPITokensWithExistsAlreadyLocked()
				if loadErr != nil {
					txErr = loadErr
					return nil
				}
				if diskExists {
					config.SortAPITokens(diskTokens)
					tokens = diskTokens
					usingDisk = true
				} else {
					inventory.Config.SortAPITokens()
					tokens = inventory.Config.APITokens
				}
				record = findAuthoritativeProxmoxBootstrapToken(tokens, inventory, auth)
			} else {
				inventory.Config.SortAPITokens()
				record = findAuthoritativeProxmoxBootstrapToken(inventory.Config.APITokens, inventory, auth)
			}
			if record == nil {
				return nil
			}
			found = true
			if !canBootstrapProxmoxInstallRegistration(record, req) {
				return nil
			}
			if strings.TrimSpace(record.Metadata["bound_hostname"]) != "" {
				allowed = true
				return nil
			}
			if record.Metadata == nil {
				record.Metadata = make(map[string]string)
			}
			previousMetadata := make(map[string]string, len(record.Metadata))
			for key, value := range record.Metadata {
				previousMetadata[key] = value
			}
			record.Metadata["bound_hostname"] = strings.TrimSpace(req.ServerName)
			record.Metadata["bound_at"] = time.Now().UTC().Format(time.RFC3339)
			if inventory.Persistence != nil {
				if err := inventory.Persistence.SaveAPITokensAlreadyLocked(tokens); err != nil {
					if config.IsDurablePublishSyncError(err) {
						if usingDisk {
							inventory.Config.APITokens = tokens
							inventory.Config.SortAPITokens()
						}
					} else {
						record.Metadata = previousMetadata
					}
					txErr = fmt.Errorf("persist Proxmox install token host binding: %w", err)
					return nil
				}
				if usingDisk {
					inventory.Config.APITokens = tokens
					inventory.Config.SortAPITokens()
				}
			}
			allowed = true
			return nil
		})
		if txErr != nil {
			return false, txErr
		}
		if found {
			return allowed, nil
		}
	}
	return false, fmt.Errorf("Proxmox install token no longer exists")
}

func (h *ConfigHandlers) proxmoxInstallBootstrapAvailable(ctx context.Context, req *AutoRegisterRequest) bool {
	auth, ok := getAgentAutoRegAuth(ctx)
	if !ok || !auth.installBootstrap || strings.TrimSpace(auth.tokenID) == "" {
		return false
	}

	inventories := h.agentTokenInventories(ctx)
	config.Mu.RLock()
	defer config.Mu.RUnlock()
	record, found := findAdmittedAutoRegTokenLocked(inventories, auth)
	return found && record != nil && canBootstrapProxmoxInstallRegistration(record, req)
}

// agentAutoRegisterAuthority is what an agent-token caller of
// /api/auto-register may change. Agent tokens sit on every monitored host,
// Docker-only and Kubernetes-only ones included, and what an agent says about
// itself (serverName, hostnames, candidate addresses, even its bound hostname,
// which a command-enabled agent may rebind) is not proof of which Proxmox
// connection is its own. The proof is the install grant: an admin-issued,
// first-host-bound, expiring grant may adopt or create a source, and spending
// it records the connection address on the token. Without a grant, a token may
// rotate the credentials of the connection at that address, but the stored
// address stays: moving it could steer configuration consolidation into
// another source, and would strand the recorded ownership.
type agentAutoRegisterAuthority struct {
	nodeType string
	// installGrant reports that this request may still spend the token's
	// install grant for the requested type.
	installGrant bool
	// ownedHosts are the connection addresses the token's spent grant
	// recorded for the requested type.
	ownedHosts []string
}

// autoRegisterSpelledEndpoint reports whether two connection addresses spell
// the same host and port after normalisation, without resolving names. A
// caller-supplied name can resolve to one address when checked and another
// when dialled, so only this form may decide which address Pulse contacts.
func autoRegisterSpelledEndpoint(a, b, nodeType string) bool {
	left, right, ok := normalizeAutoRegisterEndpointPair(a, b, nodeType)
	return ok && strings.EqualFold(left.hostname, right.hostname)
}

type autoRegisterEndpoint struct {
	address  string
	hostname string
}

// normalizeAutoRegisterEndpointPair normalises two connection addresses and
// reports whether both parse and share a port.
func normalizeAutoRegisterEndpointPair(a, b, nodeType string) (autoRegisterEndpoint, autoRegisterEndpoint, bool) {
	left, err := normalizeNodeHost(a, nodeType)
	if err != nil {
		return autoRegisterEndpoint{}, autoRegisterEndpoint{}, false
	}
	right, err := normalizeNodeHost(b, nodeType)
	if err != nil {
		return autoRegisterEndpoint{}, autoRegisterEndpoint{}, false
	}
	leftURL, err := url.Parse(left)
	if err != nil {
		return autoRegisterEndpoint{}, autoRegisterEndpoint{}, false
	}
	rightURL, err := url.Parse(right)
	if err != nil || leftURL.Port() != rightURL.Port() {
		return autoRegisterEndpoint{}, autoRegisterEndpoint{}, false
	}
	return autoRegisterEndpoint{address: left, hostname: leftURL.Hostname()},
		autoRegisterEndpoint{address: right, hostname: rightURL.Hostname()}, true
}

func (a agentAutoRegisterAuthority) owns(address string) bool {
	if strings.TrimSpace(address) == "" {
		return false
	}
	for _, owned := range a.ownedHosts {
		if autoRegisterSpelledEndpoint(address, owned, a.nodeType) {
			return true
		}
	}
	return false
}

// mayProbe reports whether Pulse may contact address for a TLS fingerprint on
// this caller's behalf: only an address spelled as the token's spent grant
// recorded it, which is an address Pulse already monitors.
func (a agentAutoRegisterAuthority) mayProbe(address string) bool {
	if strings.TrimSpace(address) == "" {
		return false
	}
	for _, owned := range a.ownedHosts {
		if autoRegisterSpelledEndpoint(address, owned, a.nodeType) {
			return true
		}
	}
	return false
}

func (a agentAutoRegisterAuthority) mayChangePVEInstance(instance config.PVEInstance) bool {
	if a.installGrant || a.owns(instance.Host) {
		return true
	}
	for _, endpoint := range instance.ClusterEndpoints {
		if a.mayChangeClusterMember(endpoint) {
			return true
		}
	}
	return false
}

func (a agentAutoRegisterAuthority) mayChangeClusterMember(endpoint config.ClusterEndpoint) bool {
	return a.installGrant || a.owns(endpoint.Host) || a.owns(endpoint.IPOverride) || a.owns(endpoint.IP)
}

func (a agentAutoRegisterAuthority) mayChangeHost(host string) bool {
	return a.installGrant || a.owns(host)
}

// configuredAutoRegisterSourceAddress returns the stored address of the
// connection or cluster member configured at one of candidates.
func (dns registrationDNS) configuredAutoRegisterSourceAddress(cfg *config.Config, nodeType string, candidates []string) string {
	if cfg == nil {
		return ""
	}
	switch nodeType {
	case "pve":
		for _, instance := range cfg.PVEInstances {
			if dns.autoRegisterHostMatchesCandidates(instance.Host, candidates) {
				return instance.Host
			}
		}
		for _, instance := range cfg.PVEInstances {
			for _, endpoint := range instance.ClusterEndpoints {
				if dns.autoRegisterClusterEndpointMatchesCandidates(endpoint, candidates) {
					if address := strings.TrimSpace(endpoint.Host); address != "" {
						return address
					}
					return strings.TrimSpace(endpoint.EffectiveIP())
				}
			}
		}
	case "pbs":
		for _, instance := range cfg.PBSInstances {
			if dns.autoRegisterHostMatchesCandidates(instance.Host, candidates) {
				return instance.Host
			}
		}
	}
	return ""
}

// ownsConfiguredSource reports whether a connection configured at one of
// candidates is one this authority may change, mirroring completion.
func (a agentAutoRegisterAuthority) ownsConfiguredSource(dns registrationDNS, cfg *config.Config, nodeType string, candidates []string) bool {
	if cfg == nil {
		return false
	}
	switch nodeType {
	case "pve":
		for _, instance := range cfg.PVEInstances {
			if matched, _ := dns.autoRegisterPVEInstanceMatchesCandidates(instance, candidates); matched && a.mayChangePVEInstance(instance) {
				return true
			}
		}
	case "pbs":
		for _, instance := range cfg.PBSInstances {
			if dns.autoRegisterHostMatchesCandidates(instance.Host, candidates) && a.mayChangeHost(instance.Host) {
				return true
			}
		}
	}
	return false
}

func (h *ConfigHandlers) agentAutoRegisterAuthority(ctx context.Context, req *AutoRegisterRequest) agentAutoRegisterAuthority {
	auth, ok := getAgentAutoRegAuth(ctx)
	tokenID := strings.TrimSpace(auth.tokenID)
	if !ok || tokenID == "" || req == nil {
		return agentAutoRegisterAuthority{}
	}
	nodeType := strings.TrimSpace(req.Type)

	authority := agentAutoRegisterAuthority{nodeType: nodeType, installGrant: h.proxmoxInstallBootstrapAvailable(ctx, req)}
	inventories := h.agentTokenInventories(ctx)
	config.Mu.RLock()
	defer config.Mu.RUnlock()
	record, found := findAdmittedAutoRegTokenLocked(inventories, auth)
	if !found || record == nil {
		return authority
	}
	if host := strings.TrimSpace(record.Metadata[proxmoxInstallRegistrationTypedKey(proxmoxInstallRegistrationHostKey, nodeType)]); host != "" {
		authority.ownedHosts = append(authority.ownedHosts, host)
	}
	// A record written before per-type keys keeps one unsuffixed completion;
	// it counts only for the type it recorded.
	if strings.TrimSpace(record.Metadata[proxmoxInstallRegistrationTypeKey]) == nodeType {
		if host := strings.TrimSpace(record.Metadata[proxmoxInstallRegistrationHostKey]); host != "" {
			authority.ownedHosts = append(authority.ownedHosts, host)
		}
	}
	return authority
}

// defaultVerifyAutoRegisterCredential asks the Proxmox API at clientConfig
// whether it accepts the credential in clientConfig, using the same endpoint
// check as connection testing.
func defaultVerifyAutoRegisterCredential(ctx context.Context, nodeType string, clientConfig proxmox.ClientConfig) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	if nodeType == "pbs" {
		client, err := pbs.NewClientWithContext(ctx, pbs.ClientConfig(clientConfig))
		if err != nil {
			return err
		}
		_, err = client.GetDatastores(ctx)
		return err
	}
	client, err := proxmox.NewClientWithContext(ctx, clientConfig)
	if err != nil {
		return err
	}
	_, err = client.GetNodes(ctx)
	return err
}

func refuseAgentAutoRegisterCredential(w http.ResponseWriter, nodeType, serverName, target string, err error) {
	log.Warn().
		Err(err).
		Str("type", nodeType).
		Str("serverName", serverName).
		Str("target", target).
		Msg("Agent API token auto-register refused: the matched connection does not accept the submitted token")
	http.Error(w, "agent token auth may change a connection only to a token that connection accepts", http.StatusForbidden)
}

// agentAutoRegisterAuthorityStands reports whether the caller's token is still
// admitted and carries the same authority a change was decided on. Deciding
// waits on addresses the caller supplied, so a token revoked or changed during
// that wait must not mutate any connection.
func (h *ConfigHandlers) agentAutoRegisterAuthorityStands(ctx context.Context, req *AutoRegisterRequest, decided agentAutoRegisterAuthority) bool {
	auth, ok := getAgentAutoRegAuth(ctx)
	if !ok {
		return false
	}
	inventories := h.agentTokenInventories(ctx)
	config.Mu.RLock()
	record, found := findAdmittedAutoRegTokenLocked(inventories, auth)
	admitted := found && record != nil && !record.IsExpired() && record.HasScope(config.ScopeAgentReport)
	config.Mu.RUnlock()
	if !admitted {
		return false
	}
	current := h.agentAutoRegisterAuthority(ctx, req)
	return current.installGrant == decided.installGrant && slices.Equal(current.ownedHosts, decided.ownedHosts)
}

func refuseLapsedAgentAutoRegister(w http.ResponseWriter, nodeType, serverName string) {
	log.Warn().
		Str("type", nodeType).
		Str("serverName", serverName).
		Msg("Agent API token auto-register refused: the token was revoked or its registration authority changed while the request was open")
	http.Error(w, "agent token is no longer authorized for this registration", http.StatusForbidden)
}

func refuseAgentAutoRegisterChange(w http.ResponseWriter, nodeType, serverName, target string) {
	log.Warn().
		Str("type", nodeType).
		Str("serverName", serverName).
		Str("target", target).
		Msg("Agent API token auto-register refused: the token's install registration does not cover the matched connection")
	http.Error(w, "agent token auth may change only the connection its install registration recorded", http.StatusForbidden)
}

// proxmoxInstallBootstrapConsumption records a grant consumption that can be
// undone when the work it authorized fails to persist. Consumption is durable
// before the source is written, so an unrecoverable SaveNodesConfig must put
// the grant back rather than leave a consumed grant with no source (or, worse,
// leave the grant live next to a persisted source).
//
// The undo is scoped to the keys this one consumption wrote. On a combined
// PVE+PBS host the two types spend their grants in sequence, so a failed PBS
// save must restore the PBS grant without resurrecting the PVE grant that the
// earlier leg already spent on a source that did persist.
type proxmoxInstallBootstrapConsumption struct {
	tokenID      string
	tokenHash    string
	ownerUser    string
	requestOrgID string
	inventoryCfg *config.Config
	proxmoxType  string
	// previousValues holds the pre-consumption value of every metadata key this
	// consumption wrote. Keys that did not exist beforehand are listed in
	// previouslyAbsent and are deleted rather than restored. writtenValues holds
	// the exact values written so rollback never overwrites a newer change.
	previousValues   map[string]string
	previouslyAbsent map[string]struct{}
	writtenValues    map[string]string
	consumed         bool
}

// recordProxmoxInstallBootstrapConsumption writes the completion metadata for
// one canonical type and returns the undo record for it.
func recordProxmoxInstallBootstrapConsumption(record *config.APITokenRecord, req *AutoRegisterRequest, host, node string) *proxmoxInstallBootstrapConsumption {
	if record.Metadata == nil {
		record.Metadata = make(map[string]string)
	}
	requestedType := strings.TrimSpace(req.Type)

	consumption := &proxmoxInstallBootstrapConsumption{
		tokenID:          record.ID,
		tokenHash:        record.Hash,
		ownerUser:        proxmoxTokenOwnerUser(record),
		proxmoxType:      requestedType,
		previousValues:   make(map[string]string, 12),
		previouslyAbsent: make(map[string]struct{}, 12),
		writtenValues:    make(map[string]string, 12),
		consumed:         true,
	}
	set := func(key, value string) {
		if previous, ok := record.Metadata[key]; ok {
			consumption.previousValues[key] = previous
		} else {
			consumption.previouslyAbsent[key] = struct{}{}
		}
		consumption.writtenValues[key] = value
		record.Metadata[key] = value
	}

	completedAt := time.Now().UTC().Format(time.RFC3339)
	// The consumed-type list is the authoritative per-type ledger. Compute it
	// before any other write so it reads the pre-consumption state.
	consumedTypes := proxmoxInstallRegistrationConsumedTypesValue(record, requestedType)
	set(proxmoxInstallRegistrationConsumedTypesKey, consumedTypes)

	// Per-type completion details, so a combined host keeps both registrations.
	set(proxmoxInstallRegistrationTypedKey(proxmoxInstallRegistrationHostnameKey, requestedType), strings.TrimSpace(req.ServerName))
	set(proxmoxInstallRegistrationTypedKey(proxmoxInstallRegistrationHostKey, requestedType), strings.TrimSpace(host))
	set(proxmoxInstallRegistrationTypedKey(proxmoxInstallRegistrationNodeKey, requestedType), strings.TrimSpace(node))
	set(proxmoxInstallRegistrationTypedKey(proxmoxInstallRegistrationAtKey, requestedType), completedAt)

	// The unsuffixed block stays as the most recent completion. It keeps
	// existing operator tooling and any older Pulse binary reading this token
	// store failing closed: to a pre-per-type server the bare completed flag
	// still reads as "this token is spent".
	set(proxmoxInstallRegistrationCompletedKey, "true")
	set(proxmoxInstallRegistrationTypeKey, requestedType)
	set(proxmoxInstallRegistrationHostnameKey, strings.TrimSpace(req.ServerName))
	set(proxmoxInstallRegistrationHostKey, strings.TrimSpace(host))
	set(proxmoxInstallRegistrationNodeKey, strings.TrimSpace(node))
	set(proxmoxInstallRegistrationAtKey, completedAt)

	return consumption
}

// restore undoes the metadata writes this consumption made, leaving every other
// key — including a sibling type's completed grant — untouched.
func (c *proxmoxInstallBootstrapConsumption) matchesWrittenState(metadata map[string]string) bool {
	if c == nil || len(c.writtenValues) == 0 || metadata == nil {
		return false
	}
	for key, want := range c.writtenValues {
		if got, ok := metadata[key]; !ok || got != want {
			return false
		}
	}
	return true
}

func (c *proxmoxInstallBootstrapConsumption) restore(metadata map[string]string) {
	if metadata == nil {
		return
	}
	for key, value := range c.previousValues {
		metadata[key] = value
	}
	for key := range c.previouslyAbsent {
		delete(metadata, key)
	}
}

func (h *ConfigHandlers) completeProxmoxInstallBootstrap(ctx context.Context, req *AutoRegisterRequest, host, node string) (*proxmoxInstallBootstrapConsumption, error) {
	auth, ok := getAgentAutoRegAuth(ctx)
	if !ok || !auth.installBootstrap || strings.TrimSpace(auth.tokenID) == "" {
		return nil, nil
	}

	inventories := h.agentTokenInventories(ctx)
	config.Mu.Lock()
	defer config.Mu.Unlock()

	if len(inventories) == 0 {
		return nil, fmt.Errorf("configuration unavailable")
	}
	for _, inventory := range inventories {
		if inventory.Config == nil || (auth.inventoryCfg != nil && inventory.Config != auth.inventoryCfg) {
			continue
		}
		var (
			found       bool
			consumption *proxmoxInstallBootstrapConsumption
			txErr       error
		)
		_ = inventory.Persistence.WithAPITokenWriteLock(func() error {
			var (
				tokens    []config.APITokenRecord
				usingDisk bool
				record    *config.APITokenRecord
			)
			if inventory.Persistence != nil {
				if err := inventory.Persistence.SyncPendingRootImportTokensAlreadyLocked(inventory.Config); err != nil {
					txErr = err
					return nil
				}
				diskTokens, diskExists, loadErr := inventory.Persistence.LoadAPITokensWithExistsAlreadyLocked()
				if loadErr != nil {
					txErr = loadErr
					return nil
				}
				if diskExists {
					config.SortAPITokens(diskTokens)
					tokens = diskTokens
					usingDisk = true
				} else {
					inventory.Config.SortAPITokens()
					tokens = inventory.Config.APITokens
				}
				record = findAuthoritativeProxmoxBootstrapToken(tokens, inventory, auth)
			} else {
				inventory.Config.SortAPITokens()
				record = findAuthoritativeProxmoxBootstrapToken(inventory.Config.APITokens, inventory, auth)
			}
			if record == nil {
				return nil
			}
			found = true
			if completedProxmoxInstallRegistrationMatches(record, req) {
				return nil
			}
			if !canBootstrapProxmoxInstallRegistration(record, req) {
				txErr = fmt.Errorf("Proxmox install registration grant is no longer available")
				return nil
			}
			consumption = recordProxmoxInstallBootstrapConsumption(record, req, host, node)
			consumption.requestOrgID = auth.requestOrgID
			consumption.inventoryCfg = inventory.Config
			if inventory.Persistence != nil {
				if err := inventory.Persistence.SaveAPITokensAlreadyLocked(tokens); err != nil {
					if config.IsDurablePublishSyncError(err) {
						if usingDisk {
							inventory.Config.APITokens = tokens
							inventory.Config.SortAPITokens()
						}
					} else {
						consumption.restore(record.Metadata)
					}
					consumption = nil
					txErr = fmt.Errorf("persist Proxmox install registration grant: %w", err)
					return nil
				}
				if usingDisk {
					inventory.Config.APITokens = tokens
					inventory.Config.SortAPITokens()
				}
			}
			return nil
		})
		if txErr != nil {
			return nil, txErr
		}
		if found {
			return consumption, nil
		}
	}
	return nil, fmt.Errorf("Proxmox install token no longer exists")
}

// rollbackProxmoxInstallBootstrap restores a grant consumed by
// completeProxmoxInstallBootstrap. It is best effort by necessity — the token
// store just failed us once — but it keeps the common case atomic: either the
// source is persisted and the grant is spent, or neither happened. Only the
// canonical type this consumption spent is restored; a sibling type already
// registered from the same install token stays consumed.
func (h *ConfigHandlers) rollbackProxmoxInstallBootstrap(ctx context.Context, consumption *proxmoxInstallBootstrapConsumption) {
	if consumption == nil || !consumption.consumed {
		return
	}

	inventories := h.agentTokenInventories(ctx)
	config.Mu.Lock()
	defer config.Mu.Unlock()

	restored := false
	for _, inventory := range inventories {
		if inventory.Config == nil || (consumption.inventoryCfg != nil && inventory.Config != consumption.inventoryCfg) {
			continue
		}
		var (
			found  bool
			failed bool
		)
		_ = inventory.Persistence.WithAPITokenWriteLock(func() error {
			var (
				tokens    []config.APITokenRecord
				usingDisk bool
				record    *config.APITokenRecord
			)
			if inventory.Persistence != nil {
				if err := inventory.Persistence.SyncPendingRootImportTokensAlreadyLocked(inventory.Config); err != nil {
					failed = true
					return nil
				}
				diskTokens, diskExists, loadErr := inventory.Persistence.LoadAPITokensWithExistsAlreadyLocked()
				if loadErr != nil {
					failed = true
					return nil
				}
				rollbackAuth := agentAutoRegAuth{
					tokenID:      consumption.tokenID,
					tokenHash:    consumption.tokenHash,
					ownerUser:    consumption.ownerUser,
					requestOrgID: consumption.requestOrgID,
				}
				if diskExists {
					config.SortAPITokens(diskTokens)
					tokens = diskTokens
					usingDisk = true
				} else {
					inventory.Config.SortAPITokens()
					tokens = inventory.Config.APITokens
				}
				record = findAuthoritativeProxmoxBootstrapToken(tokens, inventory, rollbackAuth)
			} else {
				rollbackAuth := agentAutoRegAuth{
					tokenID:      consumption.tokenID,
					tokenHash:    consumption.tokenHash,
					ownerUser:    consumption.ownerUser,
					requestOrgID: consumption.requestOrgID,
				}
				inventory.Config.SortAPITokens()
				record = findAuthoritativeProxmoxBootstrapToken(inventory.Config.APITokens, inventory, rollbackAuth)
			}
			if record == nil {
				return nil
			}
			found = true
			if !consumption.matchesWrittenState(record.Metadata) {
				return nil
			}
			consumption.restore(record.Metadata)
			if inventory.Persistence != nil {
				if err := inventory.Persistence.SaveAPITokensAlreadyLocked(tokens); err != nil {
					log.Error().
						Err(err).
						Str("token_id", consumption.tokenID).
						Str("type", consumption.proxmoxType).
						Msg("Failed to restore Proxmox install registration grant after a failed source save")
					if config.IsDurablePublishSyncError(err) && usingDisk {
						inventory.Config.APITokens = tokens
						inventory.Config.SortAPITokens()
					}
					failed = true
					return nil
				}
				if usingDisk {
					inventory.Config.APITokens = tokens
					inventory.Config.SortAPITokens()
				}
			}
			restored = true
			return nil
		})
		if found || failed {
			break
		}
	}
	if !restored {
		return
	}
	log.Warn().
		Str("token_id", consumption.tokenID).
		Str("type", consumption.proxmoxType).
		Msg("Restored Proxmox install registration grant after a failed source save")
}

// HandleSetupScript serves the setup script for Proxmox/PBS nodes
func (h *ConfigHandlers) handleSetupScript(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Get query parameters
	query := r.URL.Query()
	serverType := strings.TrimSpace(query.Get("type")) // "pve" or "pbs"
	serverHost := strings.TrimSpace(query.Get("host"))
	pulseURL := strings.TrimSpace(query.Get("pulse_url"))     // URL of the Pulse server for auto-registration
	backupPerms := query.Get("backup_perms") == "true"        // Whether to add backup management permissions
	setupToken := strings.TrimSpace(query.Get("setup_token")) // Temporary setup token for auto-registration

	// Validate required parameters
	if serverType == "" {
		http.Error(w, "Missing required parameter: type (must be 'pve' or 'pbs')", http.StatusBadRequest)
		return
	}
	if !isCanonicalAutoRegisterType(serverType) {
		http.Error(w, "type must be 'pve' or 'pbs'", http.StatusBadRequest)
		return
	}
	if serverHost == "" {
		http.Error(w, "Missing required parameter: host", http.StatusBadRequest)
		return
	}
	if safeHost, err := sanitizeInstallerURL(serverHost); err != nil {
		http.Error(w, fmt.Sprintf("Invalid host parameter: %v", err), http.StatusBadRequest)
		return
	} else {
		serverHost = safeHost
	}
	if normalizedHost, err := normalizeNodeHost(serverHost, serverType); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	} else {
		serverHost = normalizedHost
	}
	if pulseURL == "" {
		http.Error(w, "Missing required parameter: pulse_url", http.StatusBadRequest)
		return
	}
	if safeURL, err := sanitizeInstallerURL(pulseURL); err != nil {
		http.Error(w, fmt.Sprintf("Invalid pulse_url parameter: %v", err), http.StatusBadRequest)
		return
	} else {
		pulseURL = safeURL
	}
	if backupPerms && serverType != "pve" {
		http.Error(w, "backup_perms is only supported for type 'pve'", http.StatusBadRequest)
		return
	}
	if sanitizedToken, err := sanitizeSetupAuthToken(setupToken); err != nil {
		http.Error(w, fmt.Sprintf("Invalid setup_token parameter: %v", err), http.StatusBadRequest)
		return
	} else {
		setupToken = sanitizedToken
	}
	// Ensure validated pulseURL stays normalized before it reaches generated script state.
	if safeURL, err := sanitizeInstallerURL(pulseURL); err == nil {
		pulseURL = safeURL
	}

	log.Info().
		Str("type", serverType).
		Str("host", serverHost).
		Bool("has_auth", h.getConfig(r.Context()).AuthUser != "" || h.getConfig(r.Context()).AuthPass != "" || h.getConfig(r.Context()).HasAPITokens()).
		Msg("HandleSetupScript called")

	// The setup script is now public; authentication happens via setup token.
	// No need to check auth here since the script will prompt for a code

	serverName := DeriveSetupScriptServerName(serverHost)

	pulseTokenScope := pulseTokenSuffix(pulseURL)
	tokenName := buildPulseMonitorTokenName(pulseURL)
	tokenMatchPrefix := tokenName

	// Log the token name for debugging
	log.Info().
		Str("pulseURL", pulseURL).
		Str("pulseTokenScope", pulseTokenScope).
		Str("tokenName", tokenName).
		Msg("Generated deterministic token name for setup script")

	artifact := buildSetupScriptInstallArtifact(
		pulseURL,
		serverType,
		serverHost,
		pulseURL,
		backupPerms,
		setupToken,
		0,
	)

	// Get or generate SSH public key for temperature monitoring. The key is the
	// instance's own and only the default organization's monitor collects with
	// it, so a script whose setup token is bound to another organization must
	// not ask that organization's node to trust it.
	var sshKeys SSHKeyPair
	if !h.ValidateSetupToken(setupToken) || h.ValidateSetupTokenForOrg(setupToken, "default") {
		sshKeys = h.getOrGenerateSSHKeys()
	}

	storagePerms := ""
	storageRepairPerms := ""
	if backupPerms {
		storagePerms = `
pveum aclmod /storage -user pulse-monitor@pve -role PVEDatastoreAdmin
if [ "$TOKEN_CREATED" = true ]; then
    pveum aclmod /storage -token "$PULSE_TOKEN_ID" -role PVEDatastoreAdmin
fi`
		storageRepairPerms = `
    pveum aclmod /storage -user pulse-monitor@pve -role PVEDatastoreAdmin
    if pulse_pve_token_exists; then
        pveum aclmod /storage -token "$PULSE_TOKEN_ID" -role PVEDatastoreAdmin
    fi`
	}

	script := RenderSetupScript(serverType, SetupScriptRenderContext{
		ServerName:         serverName,
		PulseURL:           pulseURL,
		ServerHost:         serverHost,
		SetupToken:         setupToken,
		TokenName:          tokenName,
		TokenMatchPrefix:   tokenMatchPrefix,
		StoragePerms:       storagePerms,
		StorageRepairPerms: storageRepairPerms,
		SensorsPublicKey:   sshKeys.SensorsPublicKey,
		Artifact:           artifact,
	})

	// Serve setup scripts as canonical shell-script downloads instead of generic text.
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", buildSetupScriptFileName(serverType)))
	w.Write([]byte(script))
}

type setupScriptURLRequest struct {
	Type        string `json:"type"`
	Host        string `json:"host"`
	BackupPerms bool   `json:"backupPerms"`
	// Name is the optional connection name the user typed in the add dialog.
	// It rides the setup token so the auto-registration that the setup script
	// triggers can name the connection what the user asked for, rather than
	// deriving it from the node's hostname.
	Name string `json:"name,omitempty"`
	// Settings are the remaining add-dialog choices, carried the same way.
	Settings *setupNodeSettings `json:"settings,omitempty"`
}

// setupDesiredNameContextKey carries the user's typed connection name from
// setup-token validation to the auto-registration path within one request.
type setupDesiredNameContextKey struct{}

func setupDesiredNameFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if name, ok := ctx.Value(setupDesiredNameContextKey{}).(string); ok {
		return strings.TrimSpace(name)
	}
	return ""
}

// generateSetupTokenRecord generates a secure hex token that satisfies sanitizeSetupAuthToken.
func (h *ConfigHandlers) generateSetupTokenRecord() string {
	// 16 bytes => 32 hex characters which matches the sanitizer's lower bound.
	const tokenBytes = 16
	buf := make([]byte, tokenBytes)
	if _, err := rand.Read(buf); err == nil {
		return hex.EncodeToString(buf)
	}

	// rand.Read should never fail, but if it does fall back to timestamp-based token.
	log.Warn().Msg("fallback setup token generator used due to entropy failure")
	return fmt.Sprintf("%d", time.Now().UnixNano())
}

// HandleSetupScriptURL generates a one-time setup token and URL for the setup script.
func (h *ConfigHandlers) handleSetupScriptURL(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Limit request body to 8KB to prevent memory exhaustion
	r.Body = http.MaxBytesReader(w, r.Body, 8*1024)

	// Parse request
	var req setupScriptURLRequest
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return
	}
	if decoder.More() {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return
	}
	req.Type = strings.TrimSpace(req.Type)
	req.Host = strings.TrimSpace(req.Host)
	req.Name = strings.TrimSpace(req.Name)
	if !isCanonicalAutoRegisterType(req.Type) {
		http.Error(w, "type must be 'pve' or 'pbs'", http.StatusBadRequest)
		return
	}
	if req.BackupPerms && req.Type != "pve" {
		http.Error(w, "backupPerms is only supported for type 'pve'", http.StatusBadRequest)
		return
	}
	if err := req.Settings.validate(req.Type); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	normalizedHost, err := normalizeNodeHost(req.Host, req.Type)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	req.Host = normalizedHost
	pulseURL := h.resolveConfigAgentInstallBaseURL(r, h.getConfig(r.Context()))
	if pulseURL == "" {
		writeConfigAgentInstallBaseURLUnavailable(w)
		return
	}

	// Generate a temporary setup token for setup-script bootstrap transport.
	token := h.generateSetupTokenRecord()
	tokenHash := internalauth.HashAPIToken(token)

	// Store the token with expiry (5 minutes)
	expiry := time.Now().Add(5 * time.Minute)
	h.codeMutex.Lock()
	h.setupTokens[tokenHash] = &SetupTokenRecord{
		ExpiresAt:       expiry,
		Used:            false,
		NodeType:        req.Type,
		Host:            req.Host,
		OrgID:           apicontext.OrgID(r.Context()),
		DesiredName:     req.Name,
		DesiredSettings: req.Settings,
	}
	h.codeMutex.Unlock()

	log.Info().
		Str("token_hash", safePrefixForLog(tokenHash, 8)+"...").
		Time("expiry", expiry).
		Str("type", req.Type).
		Msg("Generated temporary setup token")

	// Build the canonical bootstrap artifact for setup-script transport.
	artifact := buildSetupScriptInstallArtifact(
		pulseURL,
		req.Type,
		req.Host,
		pulseURL,
		req.BackupPerms,
		token,
		expiry.Unix(),
	)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(artifact)
}

// AutoRegisterRequest represents a request from the setup script or agent to auto-register a node
type AutoRegisterRequest struct {
	Type              string   `json:"type"`                        // "pve" or "pbs"
	Host              string   `json:"host"`                        // The preferred host URL
	CandidateHosts    []string `json:"candidateHosts,omitempty"`    // Alternate host URLs the server can try from its own network view
	TokenID           string   `json:"tokenId,omitempty"`           // Full token ID like pulse-monitor@pve!pulse-token
	TokenValue        string   `json:"tokenValue,omitempty"`        // The token value for the node
	ServerName        string   `json:"serverName,omitempty"`        // Hostname or IP
	AuthToken         string   `json:"authToken,omitempty"`         // One-time setup token from setup/install flows
	Source            string   `json:"source,omitempty"`            // "agent" or "script" - indicates how the node was registered
	ProxyAgentID      string   `json:"proxyAgentId,omitempty"`      // Optional connected agent ID for outbound read-only API proxying
	CheckRegistration bool     `json:"checkRegistration,omitempty"` // Check whether a matching registered node already exists without completing registration
}

// AutoRegisterResponse is the canonical success shape for /api/auto-register.
type AutoRegisterResponse struct {
	Status     string `json:"status"`
	Message    string `json:"message"`
	Action     string `json:"action"`
	Type       string `json:"type"`
	Source     string `json:"source"`
	Host       string `json:"host"`
	NodeID     string `json:"nodeId"`
	NodeName   string `json:"nodeName"`
	TokenID    string `json:"tokenId"`
	TokenValue string `json:"tokenValue,omitempty"`
}

// AutoUnregisterRequest represents a request from the setup script to tear down
// a script-managed node connection after local credentials have been removed.
type AutoUnregisterRequest struct {
	Type       string `json:"type"`                 // "pve" or "pbs"
	Host       string `json:"host"`                 // The canonical node host URL
	TokenID    string `json:"tokenId,omitempty"`    // Full token ID like pulse-monitor@pve!pulse-token
	ServerName string `json:"serverName,omitempty"` // Hostname or IP
	AuthToken  string `json:"authToken,omitempty"`  // One-time setup token from the setup flow
	Source     string `json:"source,omitempty"`     // Must be "script"
}

// AutoUnregisterResponse is the canonical success shape for /api/auto-unregister.
type AutoUnregisterResponse struct {
	Status   string `json:"status"`
	Message  string `json:"message"`
	Action   string `json:"action"`
	Type     string `json:"type"`
	Source   string `json:"source"`
	Host     string `json:"host"`
	NodeID   string `json:"nodeId,omitempty"`
	NodeName string `json:"nodeName,omitempty"`
	Removed  bool   `json:"removed"`
}

func isCanonicalAutoRegisterType(nodeType string) bool {
	switch strings.TrimSpace(nodeType) {
	case "pve", "pbs":
		return true
	default:
		return false
	}
}

func IsCanonicalAutoRegisterType(nodeType string) bool { return isCanonicalAutoRegisterType(nodeType) }

func isCanonicalAutoRegisterTokenID(nodeType string, tokenID string) bool {
	trimmedType := strings.TrimSpace(nodeType)
	trimmedTokenID := strings.TrimSpace(tokenID)
	if !isCanonicalAutoRegisterType(trimmedType) || trimmedTokenID == "" {
		return false
	}
	prefix := "pulse-monitor@" + trimmedType + "!"
	if !strings.HasPrefix(trimmedTokenID, prefix) {
		return false
	}
	suffix := strings.TrimSpace(strings.TrimPrefix(trimmedTokenID, prefix))
	return strings.HasPrefix(suffix, "pulse-") && suffix != "pulse-"
}

func IsCanonicalAutoRegisterTokenID(nodeType string, tokenID string) bool {
	return isCanonicalAutoRegisterTokenID(nodeType, tokenID)
}

func isCanonicalAutoRegisterSource(source string) bool {
	switch strings.TrimSpace(source) {
	case "agent", "script":
		return true
	default:
		return false
	}
}

func IsCanonicalAutoRegisterSource(source string) bool { return isCanonicalAutoRegisterSource(source) }

func normalizeAutoRegisterHostCandidates(nodeType, primary string, alternates []string) ([]string, error) {
	candidates := make([]string, 0, len(alternates)+1)
	seen := make(map[string]struct{}, len(alternates)+1)
	addCandidate := func(raw string) error {
		if strings.TrimSpace(raw) == "" {
			return nil
		}
		normalized, err := normalizeNodeHost(raw, nodeType)
		if err != nil {
			return err
		}
		if _, exists := seen[normalized]; exists {
			return nil
		}
		seen[normalized] = struct{}{}
		candidates = append(candidates, normalized)
		return nil
	}

	if err := addCandidate(primary); err != nil {
		return nil, err
	}
	for _, candidate := range alternates {
		if err := addCandidate(candidate); err != nil {
			log.Debug().
				Str("type", nodeType).
				Str("candidate", candidate).
				Err(err).
				Msg("Ignoring invalid auto-register host candidate")
		}
	}

	if len(candidates) == 0 {
		return nil, fmt.Errorf("host is required")
	}
	return candidates, nil
}

// selectAutoRegisterHost picks the first candidate that presents a TLS
// certificate and returns it with that certificate's fingerprint. mayProbe
// limits which candidates Pulse contacts; nil allows all of them. A candidate
// the caller may not change is never contacted, so the fetch cannot be used to
// test which addresses Pulse can reach. When no permitted candidate answers,
// the first candidate is returned with no fingerprint.
func selectAutoRegisterHost(nodeType string, candidates []string, mayProbe func(string) bool, fetchTLSFingerprint func(string) (string, error)) (string, string, bool) {
	if len(candidates) == 0 {
		return "", "", false
	}
	for idx, candidate := range candidates {
		if mayProbe != nil && !mayProbe(candidate) {
			continue
		}
		fingerprint, err := fetchTLSFingerprint(candidate)
		if err != nil || strings.TrimSpace(fingerprint) == "" {
			log.Debug().
				Str("type", nodeType).
				Str("candidate", candidate).
				Err(err).
				Msg("Auto-register candidate not reachable for fingerprint capture")
			continue
		}
		if idx > 0 {
			log.Info().
				Str("type", nodeType).
				Str("selectedHost", candidate).
				Str("requestedHost", candidates[0]).
				Msg("Auto-register switched to fallback host candidate reachable from Pulse")
		}
		return candidate, fingerprint, true
	}

	return candidates[0], "", false
}

func canonicalAutoRegisterMatchMessage(reason string) string {
	return "Canonical auto-register matched existing node by " + reason
}

func CanonicalAutoRegisterMatchMessage(reason string) string {
	return canonicalAutoRegisterMatchMessage(reason)
}

// shouldPreserveExistingAutoRegisterHost reports whether an identity-matched
// node keeps its stored host on re-registration. The agent orders
// candidateHosts by preference, so an existing host that appears anywhere in
// that list was deliberately outranked by the selected host and is replaced.
// A host absent from the list is an admin-managed endpoint the agent cannot
// see; keep it.
func shouldPreserveExistingAutoRegisterHost(existingHost string, candidateHosts []string) bool {
	existing := strings.TrimSpace(existingHost)
	for _, candidate := range candidateHosts {
		if strings.EqualFold(strings.TrimSpace(candidate), existing) {
			return false
		}
	}
	return true
}

// autoRegisterCredentialStaysWithStoredHost reports whether the credential
// being registered may be saved on a connection that keeps a stored address the
// caller did not list. Because DNS can point elsewhere after this check runs,
// something else must bind the credential to the registering host: the caller's
// own spent install grant recorded that address, or the TLS certificate just
// fetched from the registering host is saved on an HTTPS address that is not an
// unpinned or clustered agent-created entry.
func autoRegisterCredentialStaysWithStoredHost(nodeType string, candidate canonicalAutoRegisterCandidate, incoming canonicalAutoRegisterIdentity) bool {
	if incoming.recordedHost != nil && incoming.recordedHost(candidate.Host) {
		return true
	}
	if strings.TrimSpace(incoming.fingerprint) == "" {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(candidate.Source), "agent") &&
		(strings.TrimSpace(candidate.Fingerprint) == "" || candidate.HasClusterEndpoints) {
		return false
	}
	normalized, err := normalizeNodeHost(candidate.Host, nodeType)
	return err == nil && strings.HasPrefix(normalized, "https://")
}

// canonicalAutoRegisterCandidate is the identity view of an already-configured
// instance that canonical auto-registration matches an incoming registration
// against. PVE and PBS instances are projected onto this shape so one matcher
// serves both node types.
type canonicalAutoRegisterCandidate struct {
	Host                string
	Name                string
	Fingerprint         string
	TokenName           string
	Source              string
	HasClusterEndpoints bool
}

// canonicalAutoRegisterIdentity is the identity of the incoming registration.
// candidateHosts is the agent's preference-ordered address list, used to decide
// whether an identity-matched node keeps its stored host.
type canonicalAutoRegisterIdentity struct {
	host           string
	serverName     string
	fingerprint    string
	tokenName      string
	candidateHosts []string
	// recordedHost reports whether a stored address is the one the caller's
	// spent install grant recorded, spelled the same. It is nil for a caller
	// with no connection of its own (a setup token or an unspent grant).
	recordedHost func(string) bool
}

func pveAutoRegisterCandidate(instance config.PVEInstance) canonicalAutoRegisterCandidate {
	return canonicalAutoRegisterCandidate{
		Host:                instance.Host,
		Name:                instance.Name,
		Fingerprint:         instance.Fingerprint,
		TokenName:           instance.TokenName,
		Source:              instance.Source,
		HasClusterEndpoints: len(instance.ClusterEndpoints) > 0,
	}
}

func pbsAutoRegisterCandidate(instance config.PBSInstance) canonicalAutoRegisterCandidate {
	return canonicalAutoRegisterCandidate{
		Host:        instance.Host,
		Name:        instance.Name,
		Fingerprint: instance.Fingerprint,
		TokenName:   instance.TokenName,
		Source:      instance.Source,
	}
}

// autoRegisterCandidates projects configured instances onto the identity view
// findCanonicalAutoRegisterMatch compares against.
func autoRegisterCandidates[T any](instances []T, view func(T) canonicalAutoRegisterCandidate) []canonicalAutoRegisterCandidate {
	candidates := make([]canonicalAutoRegisterCandidate, len(instances))
	for i, instance := range instances {
		candidates[i] = view(instance)
	}
	return candidates
}

// findCanonicalAutoRegisterMatch reports which configured instance an incoming
// canonical auto-registration should update in place, whether that instance
// keeps its stored host, and whether the match came from DHCP continuity
// (name plus token identity). It returns (-1, false, false) when the
// registration belongs to a node Pulse has not seen.
//
// The ladder, in order: exact host match against every candidate, then (only
// for candidates whose TLS fingerprint does not conflict with the incoming one)
// resolved host identity, then DHCP continuity by node name plus token
// identity. A candidate whose stored host a resolved-identity match would keep
// is skipped unless autoRegisterCredentialStaysWithStoredHost holds.
func (dns registrationDNS) findCanonicalAutoRegisterMatch(nodeType string, incoming canonicalAutoRegisterIdentity, candidates []canonicalAutoRegisterCandidate) (int, bool, bool) {
	for i, node := range candidates {
		if node.Host == incoming.host {
			return i, false, false
		}
	}
	for i, node := range candidates {
		if config.ProxmoxFingerprintsConflict(node.Fingerprint, incoming.fingerprint) {
			log.Warn().
				Str("existingHost", node.Host).
				Str("newHost", incoming.host).
				Str("type", nodeType).
				Msg("Canonical auto-register rejected inferred node match because TLS fingerprints conflict")
			continue
		}
		if dns.matches(node.Host, incoming.host) {
			preserveHost := shouldPreserveExistingAutoRegisterHost(node.Host, incoming.candidateHosts)
			if preserveHost && !autoRegisterCredentialStaysWithStoredHost(nodeType, node, incoming) {
				log.Warn().
					Str("existingHost", node.Host).
					Str("newHost", incoming.host).
					Str("type", nodeType).
					Msg("Canonical auto-register rejected inferred node match because no TLS fingerprint would bind the credential at the preserved host")
				continue
			}
			log.Info().
				Str("existingHost", node.Host).
				Str("newHost", incoming.host).
				Bool("preserveHost", preserveHost).
				Str("type", nodeType).
				Msg(canonicalAutoRegisterMatchMessage("resolved host identity"))
			return i, preserveHost, false
		}
		if incoming.serverName != "" &&
			strings.EqualFold(strings.TrimSpace(node.Name), incoming.serverName) &&
			node.TokenName == incoming.tokenName {
			log.Info().
				Str("existingHost", node.Host).
				Str("newHost", incoming.host).
				Str("type", nodeType).
				Str("node", incoming.serverName).
				Msg(canonicalAutoRegisterMatchMessage("DHCP continuity token identity"))
			return i, false, true
		}
	}
	return -1, false, false
}

// clusterMemberOverrideIdentity canonicalizes a connection address (bare
// host, host:port, or URL) to lowercase host:port for comparisons, defaulting
// to the PVE API port. Mirrors config's cluster endpoint identity
// normalization.
func clusterMemberOverrideIdentity(value string) string {
	v := strings.TrimSpace(value)
	if v == "" {
		return ""
	}
	if !strings.Contains(v, "://") {
		v = "https://" + v
	}
	parsed, err := url.Parse(v)
	if err != nil || parsed.Hostname() == "" {
		return ""
	}
	host := strings.ToLower(parsed.Hostname())
	if ip := net.ParseIP(host); ip != nil {
		host = ip.String()
	}
	port := parsed.Port()
	if port == "" {
		port = config.DefaultPVEPort
	}
	return net.JoinHostPort(host, port)
}

// findCanonicalAutoRegisterClusterMember locates the cluster member endpoint
// an auto-registering agent corresponds to when no top-level instance host
// matched. Endpoint address identity against the agent's candidate list is
// authoritative; a corosync node-name match (agent hostnames may be FQDNs
// while corosync names are short) is accepted only when it is unambiguous
// across every configured instance.
func (dns registrationDNS) findCanonicalAutoRegisterClusterMember(instances []config.PVEInstance, serverName string, candidateHosts []string) (int, int, bool) {
	for i := range instances {
		for j := range instances[i].ClusterEndpoints {
			if dns.autoRegisterClusterEndpointMatchesCandidates(instances[i].ClusterEndpoints[j], candidateHosts) {
				return i, j, true
			}
		}
	}

	name := strings.ToLower(strings.TrimSpace(serverName))
	if name == "" {
		return -1, -1, false
	}
	short := name
	if dot := strings.IndexByte(short, '.'); dot > 0 {
		short = short[:dot]
	}
	matchInstance, matchEndpoint, matches := -1, -1, 0
	for i := range instances {
		for j := range instances[i].ClusterEndpoints {
			nodeName := strings.ToLower(strings.TrimSpace(instances[i].ClusterEndpoints[j].NodeName))
			if nodeName == "" {
				continue
			}
			if nodeName == name || nodeName == short {
				matchInstance, matchEndpoint = i, j
				matches++
			}
		}
	}
	if matches == 1 {
		return matchInstance, matchEndpoint, true
	}
	return -1, -1, false
}

// shouldAdoptClusterMemberAutoRegisterAddress reports whether a member-matched
// re-registration may replace the endpoint's connection override. Discovered
// member Host/IP are rebuilt from cluster status on every re-discovery, so an
// empty override always adopts the agent's Pulse-verified address. An existing
// override is replaced only when it appears in the agent's candidate list
// (deliberately outranked, the member analogue of
// shouldPreserveExistingAutoRegisterHost); an override the agent cannot see is
// admin-managed and kept.
func shouldAdoptClusterMemberAutoRegisterAddress(existingOverride string, candidateHosts []string) bool {
	override := clusterMemberOverrideIdentity(existingOverride)
	if override == "" {
		return true
	}
	for _, candidate := range candidateHosts {
		if identity := clusterMemberOverrideIdentity(candidate); identity != "" && identity == override {
			return true
		}
	}
	return false
}

// readAutoRegisterClusterView reads the cluster a registering host reports
// for itself, with the token it presented. Only that host is contacted: the
// member addresses in its answer are compared, never dialled, so the validator
// accepts them unprobed. A variable so tests can stand in for the host.
var readAutoRegisterClusterView = func(ctx context.Context, clientConfig proxmox.ClientConfig, nodeName string) (bool, []config.ClusterEndpoint) {
	isCluster, _, endpoints := detectPVEClusterWithValidator(ctx, clientConfig, nodeName, nil,
		func(context.Context, proxmox.ClusterStatus, proxmox.ClientConfig, string) (bool, string, string) {
			return true, "", ""
		})
	return isCluster, endpoints
}

// autoRegisterHostConfirmsClusterMembership reports whether the registering
// host itself places a cluster connection's saved host inside its own cluster.
// The connection's member rows are only what its endpoint answered to
// /cluster/status, so a row naming the registering host is that endpoint's
// claim. Pulse asks only the selected host whose certificate it just captured,
// pinned to that certificate, so this contacts no address the registration
// could not already make Pulse contact.
func (h *ConfigHandlers) autoRegisterHostConfirmsClusterMembership(ctx context.Context, instance config.PVEInstance, serverName, selectedHost, fingerprint, tokenID, tokenValue string) bool {
	if strings.TrimSpace(selectedHost) == "" || strings.TrimSpace(fingerprint) == "" || tokenValue == "" {
		return false
	}
	authority := clusterMemberOverrideIdentity(instance.Host)
	if host, _, err := net.SplitHostPort(authority); err != nil || net.ParseIP(host) == nil {
		return false
	}
	clientConfig := config.CreateProxmoxConfigFromFields(selectedHost, "", "", tokenID, tokenValue, fingerprint, true)
	isCluster, endpoints := h.readAutoRegisterClusterView(ctx, clientConfig, serverName)
	if !isCluster {
		return false
	}
	for _, endpoint := range endpoints {
		for _, address := range []string{endpoint.IP, endpoint.IPOverride} {
			if clusterMemberOverrideIdentity(address) == authority {
				return true
			}
		}
	}
	return false
}

// adoptCanonicalAutoRegisterClusterMember handles re-registration of an agent
// whose node is a non-primary cluster member rather than a top-level instance:
// the cluster connection already covers it, so instead of creating a
// standalone duplicate, adopt the Pulse-verified selected host as the member's
// connection override only when proven by its pinned certificate. A covered
// member must not replace the cluster's credentials with its own per-node
// token: the only credential writes are a same-token-identity secret refresh
// (confirmed by the registering host's own /cluster/status) and a full
// promotion onto a cluster that has no credentials at all.
//
// Because the member keeps the cluster's credentials, Pulse presents them
// wherever the member's address points. The address therefore moves only to a
// host that presented the certificate already pinned for the member, and an
// agent token never replaces a pinned certificate with a different one.
//
// i and j are the member findCanonicalAutoRegisterClusterMember matched.
func clonePVEInstancesForStaging(in []config.PVEInstance) []config.PVEInstance {
	out := make([]config.PVEInstance, len(in))
	for i, inst := range in {
		if inst.ClusterEndpoints != nil {
			eps := make([]config.ClusterEndpoint, len(inst.ClusterEndpoints))
			copy(eps, inst.ClusterEndpoints)
			inst.ClusterEndpoints = eps
		}
		if inst.ClusterNodeIdentities != nil {
			ids := make([]config.PVEClusterNodeIdentity, len(inst.ClusterNodeIdentities))
			for j, id := range inst.ClusterNodeIdentities {
				if id.NativeAliases != nil {
					id.NativeAliases = append([]string(nil), id.NativeAliases...)
				}
				ids[j] = id
			}
			inst.ClusterNodeIdentities = ids
		}
		out[i] = inst
	}
	return out
}

func clonePBSInstancesForStaging(in []config.PBSInstance) []config.PBSInstance {
	out := make([]config.PBSInstance, len(in))
	copy(out, in)
	return out
}

func clonePMGInstancesForStaging(in []config.PMGInstance) []config.PMGInstance {
	out := make([]config.PMGInstance, len(in))
	copy(out, in)
	return out
}

func findInstanceNameByHostInSlices(pve []config.PVEInstance, pbs []config.PBSInstance, nodeType, host string) string {
	switch nodeType {
	case "pve":
		for _, node := range pve {
			if node.Host == host {
				return node.Name
			}
		}
	case "pbs":
		for _, node := range pbs {
			if node.Host == host {
				return node.Name
			}
		}
	}
	return ""
}

func (h *ConfigHandlers) adoptCanonicalAutoRegisterClusterMember(ctx context.Context, i, j int, serverName, selectedHost, fingerprint, tokenID, tokenValue string, candidateHosts []string, source string, allowAddressChange bool, confirmedSecretRefresh bool) (bool, string) {
	return h.adoptCanonicalAutoRegisterClusterMemberInSlice(ctx, h.getConfig(ctx).PVEInstances, i, j, serverName, selectedHost, fingerprint, tokenID, tokenValue, candidateHosts, source, allowAddressChange, confirmedSecretRefresh)
}

func (h *ConfigHandlers) adoptCanonicalAutoRegisterClusterMemberInSlice(ctx context.Context, instances []config.PVEInstance, i, j int, serverName, selectedHost, fingerprint, tokenID, tokenValue string, candidateHosts []string, source string, allowAddressChange bool, confirmedSecretRefresh bool) (bool, string) {
	if i < 0 || i >= len(instances) || j < 0 || j >= len(instances[i].ClusterEndpoints) {
		return false, ""
	}
	instance := &instances[i]
	endpoint := &instance.ClusterEndpoints[j]
	selectedIdentity := clusterMemberOverrideIdentity(selectedHost)
	effectiveIdentity := clusterMemberOverrideIdentity(endpoint.EffectiveIP())
	willAdoptSelectedAddress := allowAddressChange &&
		selectedIdentity != "" &&
		selectedIdentity != effectiveIdentity &&
		shouldAdoptClusterMemberAutoRegisterAddress(endpoint.IPOverride, candidateHosts)
	if willAdoptSelectedAddress && config.ProxmoxFingerprintsConflict(endpoint.Fingerprint, fingerprint) {
		log.Warn().
			Str("cluster", instance.Name).
			Str("node", endpoint.NodeName).
			Str("existingHost", endpoint.EffectiveIP()).
			Str("newHost", selectedHost).
			Msg("Canonical auto-register rejected inferred cluster member match because TLS fingerprints conflict")
		return false, ""
	}

	refreshesSecret := tokenID != "" && instance.TokenName == tokenID && tokenValue != "" && tokenValue != instance.TokenValue
	if refreshesSecret && !confirmedSecretRefresh && !h.autoRegisterHostConfirmsClusterMembership(ctx, *instance, serverName, selectedHost, fingerprint, tokenID, tokenValue) {
		log.Warn().
			Str("cluster", instance.Name).
			Str("node", endpoint.NodeName).
			Str("newHost", selectedHost).
			Msg("Canonical auto-register rejected inferred cluster member match because the registering host did not confirm the cluster's saved host")
		return false, ""
	}

	switch {
	case refreshesSecret:
		instance.TokenValue = tokenValue
	case tokenID != "" && instance.TokenName == "" && instance.TokenValue == "" && instance.User == "" && instance.Password == "":
		instance.TokenName = tokenID
		instance.TokenValue = tokenValue
	}
	if instance.Source == "" && strings.TrimSpace(source) != "" {
		instance.Source = strings.TrimSpace(source)
	}

	recordedAddress := func() string {
		if effective := strings.TrimSpace(endpoint.EffectiveIP()); effective != "" {
			if normalized, err := normalizeNodeHost(effective, "pve"); err == nil {
				return normalized
			}
			return effective
		}
		if strings.TrimSpace(endpoint.Host) != "" {
			return strings.TrimSpace(endpoint.Host)
		}
		return selectedHost
	}

	switch {
	case selectedIdentity == "":
		return true, recordedAddress()
	case selectedIdentity == effectiveIdentity:
		// The member's effective address already routes to the agent's
		// selection. Refresh the certificate pin below if allowed.
	case willAdoptSelectedAddress && !config.ProxmoxFingerprintsMatch(endpoint.Fingerprint, fingerprint):
		// Unproven: no saved pin for this member, or no certificate captured
		// from the selected host. Keep the address and the pin so the
		// cluster's credentials never follow a caller-chosen address.
		log.Warn().
			Str("cluster", instance.Name).
			Str("node", endpoint.NodeName).
			Str("existingHost", endpoint.EffectiveIP()).
			Str("newHost", selectedHost).
			Msg(canonicalAutoRegisterMatchMessage("cluster member endpoint, kept its address because selected host is not proven by the member's pinned certificate"))
		return true, recordedAddress()
	case allowAddressChange && shouldAdoptClusterMemberAutoRegisterAddress(endpoint.IPOverride, candidateHosts):
		override, err := normalizeClusterEndpointIPOverride(selectedHost)
		if err != nil || override == "" {
			return true, recordedAddress()
		}
		log.Info().
			Str("cluster", instances[i].Name).
			Str("node", endpoint.NodeName).
			Str("previousOverride", endpoint.IPOverride).
			Str("override", override).
			Msg(canonicalAutoRegisterMatchMessage("cluster member endpoint, adopted agent connection address"))
		endpoint.IPOverride = override
	default:
		// Admin-managed override the agent cannot see. Keep it and leave the
		// fingerprint pinned to that address.
		log.Info().
			Str("cluster", instances[i].Name).
			Str("node", endpoint.NodeName).
			Str("override", endpoint.IPOverride).
			Msg(canonicalAutoRegisterMatchMessage("cluster member endpoint, preserved admin-managed override"))
		return true, recordedAddress()
	}

	// The pin is what ties the member's address to the member. An agent token
	// never replaces a known pin with a conflicting certificate. Re-pinning
	// takes a setup token or the node's TLS settings.
	if isAgentAutoRegAuth(ctx) && config.ProxmoxFingerprintsConflict(endpoint.Fingerprint, fingerprint) {
		log.Warn().
			Str("cluster", instance.Name).
			Str("node", endpoint.NodeName).
			Str("host", endpoint.EffectiveIP()).
			Msg("Canonical auto-register kept cluster member TLS pin because the agent-registered certificate conflicts with it")
		return true, recordedAddress()
	}

	// The fingerprint was captured from selectedHost, which is now the
	// member's effective address. Refresh the pin whenever one was captured.
	if strings.TrimSpace(fingerprint) != "" {
		endpoint.Fingerprint = fingerprint
	}
	return true, recordedAddress()
}

func canonicalAutoRegisterCompletionPayloadMessage() string {
	return "Incomplete canonical auto-register token completion payload"
}

func CanonicalAutoRegisterCompletionPayloadMessage() string {
	return canonicalAutoRegisterCompletionPayloadMessage()
}

func canonicalAutoRegisterCheckMissingFieldsMessage(typeValue string, host string, serverName string) string {
	missing := make([]string, 0, 3)
	if strings.TrimSpace(typeValue) == "" {
		missing = append(missing, "type")
	}
	if strings.TrimSpace(host) == "" {
		missing = append(missing, "host")
	}
	if strings.TrimSpace(serverName) == "" {
		missing = append(missing, "serverName")
	}
	if len(missing) == 0 {
		return "Missing required canonical auto-register check fields"
	}
	return "Missing required canonical auto-register check fields: " + strings.Join(missing, ", ")
}

func CanonicalAutoRegisterCheckMissingFieldsMessage(typeValue, host, serverName string) string {
	return canonicalAutoRegisterCheckMissingFieldsMessage(typeValue, host, serverName)
}

func canonicalAutoRegisterMissingFieldsMessage(typeValue string, host string, hasTokenID bool, serverName string) string {
	missing := make([]string, 0, 4)
	if strings.TrimSpace(typeValue) == "" {
		missing = append(missing, "type")
	}
	if strings.TrimSpace(host) == "" {
		missing = append(missing, "host")
	}
	if !hasTokenID {
		missing = append(missing, "tokenId/tokenValue")
	}
	if strings.TrimSpace(serverName) == "" {
		missing = append(missing, "serverName")
	}
	if len(missing) == 0 {
		return "Missing required canonical auto-register fields"
	}
	return "Missing required canonical auto-register fields: " + strings.Join(missing, ", ")
}

func CanonicalAutoRegisterMissingFieldsMessage(typeValue, host string, hasTokenID bool, serverName string) string {
	return canonicalAutoRegisterMissingFieldsMessage(typeValue, host, hasTokenID, serverName)
}

func canonicalAutoRegisterNodeIdentity(req *AutoRegisterRequest, actualName string, host string) string {
	eventName := strings.TrimSpace(actualName)
	if eventName == "" {
		eventName = strings.TrimSpace(req.ServerName)
	}
	if eventName == "" {
		eventName = strings.TrimSpace(host)
	}
	return eventName
}

func canonicalAutoRegisterSuccessMessage(nodeName string, host string) string {
	trimmedNodeName := strings.TrimSpace(nodeName)
	trimmedHost := strings.TrimSpace(host)
	if trimmedNodeName == "" {
		return fmt.Sprintf("Node registered successfully at %s", trimmedHost)
	}
	if trimmedHost == "" {
		return fmt.Sprintf("Node %s registered successfully", trimmedNodeName)
	}
	return fmt.Sprintf("Node %s registered successfully at %s", trimmedNodeName, trimmedHost)
}

func canonicalAutoUnregisterMissingFieldsMessage(typeValue string, host string, serverName string) string {
	missing := make([]string, 0, 3)
	if strings.TrimSpace(typeValue) == "" {
		missing = append(missing, "type")
	}
	if strings.TrimSpace(host) == "" {
		missing = append(missing, "host")
	}
	if strings.TrimSpace(serverName) == "" {
		missing = append(missing, "serverName")
	}
	if len(missing) == 0 {
		return "Missing required canonical auto-unregister fields"
	}
	return "Missing required canonical auto-unregister fields: " + strings.Join(missing, ", ")
}

func CanonicalAutoUnregisterMissingFieldsMessage(typeValue, host, serverName string) string {
	return canonicalAutoUnregisterMissingFieldsMessage(typeValue, host, serverName)
}

func canonicalAutoUnregisterSuccessMessage(nodeName string, host string, removed bool) string {
	if !removed {
		return fmt.Sprintf("No matching node is currently configured for %s", strings.TrimSpace(host))
	}
	trimmedNodeName := strings.TrimSpace(nodeName)
	trimmedHost := strings.TrimSpace(host)
	if trimmedNodeName == "" {
		return fmt.Sprintf("Node removed successfully from %s", trimmedHost)
	}
	if trimmedHost == "" {
		return fmt.Sprintf("Node %s removed successfully", trimmedNodeName)
	}
	return fmt.Sprintf("Node %s removed successfully from %s", trimmedNodeName, trimmedHost)
}

func buildCanonicalAutoUnregisterResponse(req *AutoUnregisterRequest, host string, actualName string, removed bool) AutoUnregisterResponse {
	action := "noop"
	if removed {
		action = "remove_connection"
	}
	return AutoUnregisterResponse{
		Status:   "success",
		Message:  canonicalAutoUnregisterSuccessMessage(actualName, host, removed),
		Action:   action,
		Type:     strings.TrimSpace(req.Type),
		Source:   strings.TrimSpace(req.Source),
		Host:     strings.TrimSpace(host),
		NodeID:   strings.TrimSpace(actualName),
		NodeName: strings.TrimSpace(actualName),
		Removed:  removed,
	}
}

// authenticateSetupScriptTeardownRequest admits a teardown request whose setup
// token, live or inside its post-use grace period, was issued for the request's
// node type and host. The address is compared as spelled, without resolving
// names, which matches what the generated setup script sends back. A refused
// request does not spend the token.
func (h *ConfigHandlers) authenticateSetupScriptTeardownRequest(r *http.Request, nodeType string, host string, authToken string) (*http.Request, bool) {
	setupToken := strings.TrimSpace(authToken)
	if setupToken == "" {
		return r, false
	}

	requestOrgID := apicontext.OrgID(r.Context())
	if !h.ValidateSetupTokenForOrg(setupToken, requestOrgID) {
		return r, false
	}

	tokenHash := internalauth.HashAPIToken(setupToken)
	now := time.Now()

	h.codeMutex.Lock()
	defer h.codeMutex.Unlock()

	record, exists := h.setupTokens[tokenHash]
	if exists {
		if strings.TrimSpace(record.NodeType) != "" && strings.TrimSpace(record.NodeType) != strings.TrimSpace(nodeType) {
			return r, false
		}
		if !autoRegisterSpelledEndpoint(record.Host, host, nodeType) {
			return r, false
		}
		if !record.Used && now.Before(record.ExpiresAt) {
			record.Used = true
			graceExpiry := recentSetupTokenGraceExpiry(record, now)
			h.recentSetupTokens[tokenHash] = buildRecentSetupTokenRecord(record, graceExpiry)
		}
		if record.OrgID != "" {
			r = r.WithContext(context.WithValue(r.Context(), apicontext.OrgIDContextKey, record.OrgID))
		}
		return r, true
	}

	recentRecord, exists := h.recentSetupTokens[tokenHash]
	if !exists || !now.Before(recentRecord.ExpiresAt) {
		return r, false
	}
	if recentRecord.NodeType != "" && recentRecord.NodeType != strings.TrimSpace(nodeType) {
		return r, false
	}
	if !autoRegisterSpelledEndpoint(recentRecord.Host, host, nodeType) {
		return r, false
	}
	if recentRecord.OrgID != "" {
		r = r.WithContext(context.WithValue(r.Context(), apicontext.OrgIDContextKey, recentRecord.OrgID))
	}

	return r, true
}

func autoUnregisterNodeMatch(nodeHost string, candidateHosts []string, nodeTokenID string, requestedTokenID string) bool {
	if !registrationDNS(nil).autoRegisterHostMatchesCandidates(nodeHost, candidateHosts) {
		return false
	}
	trimmedRequestedTokenID := strings.TrimSpace(requestedTokenID)
	if trimmedRequestedTokenID == "" {
		return true
	}
	return strings.TrimSpace(nodeTokenID) == trimmedRequestedTokenID
}

func stageRemoveAutoRegisteredNode(req *AutoUnregisterRequest, candidateHosts []string, pve []config.PVEInstance, pbs []config.PBSInstance) (nextPVE []config.PVEInstance, nextPBS []config.PBSInstance, removed bool, actualName string, removedHost string) {
	nextPVE, nextPBS = pve, pbs
	switch strings.TrimSpace(req.Type) {
	case "pve":
		hostOnlyFallback := -1
		for i, node := range nextPVE {
			if autoUnregisterNodeMatch(node.Host, candidateHosts, node.TokenName, req.TokenID) {
				actualName = node.Name
				removedHost = node.Host
				nextPVE = append(nextPVE[:i], nextPVE[i+1:]...)
				if normalized, changed := config.ConsolidatePVEInstances(nextPVE); changed {
					nextPVE = normalized
				}
				config.EnsurePVEClusterNodeIdentities(nextPVE)
				return nextPVE, nextPBS, true, actualName, removedHost
			}
			if hostOnlyFallback == -1 && registrationDNS(nil).autoRegisterHostMatchesCandidates(node.Host, candidateHosts) && node.Source == "script" {
				hostOnlyFallback = i
			}
		}
		if hostOnlyFallback >= 0 {
			node := nextPVE[hostOnlyFallback]
			actualName = node.Name
			removedHost = node.Host
			nextPVE = append(nextPVE[:hostOnlyFallback], nextPVE[hostOnlyFallback+1:]...)
			if normalized, changed := config.ConsolidatePVEInstances(nextPVE); changed {
				nextPVE = normalized
			}
			config.EnsurePVEClusterNodeIdentities(nextPVE)
			return nextPVE, nextPBS, true, actualName, removedHost
		}
	case "pbs":
		hostOnlyFallback := -1
		for i, node := range nextPBS {
			if autoUnregisterNodeMatch(node.Host, candidateHosts, node.TokenName, req.TokenID) {
				actualName = node.Name
				removedHost = node.Host
				nextPBS = append(nextPBS[:i], nextPBS[i+1:]...)
				return nextPVE, nextPBS, true, actualName, removedHost
			}
			if hostOnlyFallback == -1 && registrationDNS(nil).autoRegisterHostMatchesCandidates(node.Host, candidateHosts) && node.Source == "script" {
				hostOnlyFallback = i
			}
		}
		if hostOnlyFallback >= 0 {
			node := nextPBS[hostOnlyFallback]
			actualName = node.Name
			removedHost = node.Host
			nextPBS = append(nextPBS[:hostOnlyFallback], nextPBS[hostOnlyFallback+1:]...)
			return nextPVE, nextPBS, true, actualName, removedHost
		}
	}
	return nextPVE, nextPBS, false, "", ""
}

func (h *ConfigHandlers) notifyAutoUnregisterSuccess(ctx context.Context, req *AutoUnregisterRequest) {
	if h.getMonitor(ctx) != nil && h.getMonitor(ctx).GetDiscoveryService() != nil {
		log.Info().Msg("Triggering discovery refresh after auto-unregister")
		h.getMonitor(ctx).GetDiscoveryService().ForceRefresh()
	}

	if h.wsHub == nil {
		return
	}

	h.wsHub.BroadcastMessageToTenant(apicontext.OrgID(ctx), websocket.Message{
		Type: "node_deleted",
		Data: map[string]interface{}{
			"nodeType": strings.TrimSpace(req.Type),
		},
		Timestamp: time.Now().Format(time.RFC3339),
	})

	if h.getMonitor(ctx) != nil && h.getMonitor(ctx).GetDiscoveryService() != nil {
		if result, _ := h.getMonitor(ctx).GetDiscoveryService().GetCachedResult(); result != nil {
			h.wsHub.BroadcastMessageToTenant(apicontext.OrgID(ctx), discoveryinternal.NewUpdateMessage(time.Now()))
		}
	}
}

type autoRegisterCheckResponse struct {
	Registered   bool `json:"registered"`
	SourceExists bool `json:"sourceExists"`
	CanRegister  bool `json:"canRegister"`
}

func (dns registrationDNS) autoRegisterHostMatchesCandidates(existingHost string, candidates []string) bool {
	trimmedExisting := strings.TrimSpace(existingHost)
	if trimmedExisting == "" {
		return false
	}
	for _, candidate := range candidates {
		trimmedCandidate := strings.TrimSpace(candidate)
		if trimmedCandidate == "" {
			continue
		}
		if trimmedExisting == trimmedCandidate || dns.matches(trimmedExisting, trimmedCandidate) {
			return true
		}
	}
	return false
}

func (dns registrationDNS) autoRegisterClusterEndpointMatchesCandidates(endpoint config.ClusterEndpoint, candidates []string) bool {
	for _, endpointHost := range []string{
		endpoint.Host,
		endpoint.GuestURL,
		endpoint.IPOverride,
		endpoint.IP,
	} {
		if dns.autoRegisterHostMatchesCandidates(endpointHost, candidates) {
			return true
		}
		if normalized, err := normalizeNodeHost(endpointHost, "pve"); err == nil && dns.autoRegisterHostMatchesCandidates(normalized, candidates) {
			return true
		}
	}
	return false
}

func (dns registrationDNS) autoRegisterPVEInstanceMatchesCandidates(node config.PVEInstance, candidates []string) (matched bool, primary bool) {
	if dns.autoRegisterHostMatchesCandidates(node.Host, candidates) {
		return true, true
	}
	for _, endpoint := range node.ClusterEndpoints {
		if dns.autoRegisterClusterEndpointMatchesCandidates(endpoint, candidates) {
			return true, false
		}
	}
	return false, false
}

func (dns registrationDNS) autoRegisteredPVEInstanceExists(instances []config.PVEInstance, connStatuses map[string]bool, candidates []string) bool {
	for _, node := range instances {
		matched, primary := dns.autoRegisterPVEInstanceMatchesCandidates(node, candidates)
		if !matched {
			continue
		}
		// A non-primary cluster endpoint is already covered by the cluster
		// connection. Letting endpoint agents rotate the shared PVE token can
		// invalidate the primary configured connection.
		if primary && isKnownDisconnected(connStatuses, "pve", node.Name, node.Host) {
			return false
		}
		return true
	}
	return false
}

func (dns registrationDNS) autoRegisteredNodeExistsInConfig(cfg *config.Config, m *monitoring.Monitor, req *AutoRegisterRequest, candidates []string) bool {
	if req == nil || cfg == nil {
		return false
	}
	var connStatuses map[string]bool
	if m != nil {
		connStatuses = m.GetConnectionStatuses()
	}
	switch req.Type {
	case "pve":
		return dns.autoRegisteredPVEInstanceExists(cfg.PVEInstances, connStatuses, candidates)
	case "pbs":
		for _, node := range cfg.PBSInstances {
			if dns.autoRegisterHostMatchesCandidates(node.Host, candidates) {
				if isKnownDisconnected(connStatuses, "pbs", node.Name, node.Host) {
					return false
				}
				return true
			}
		}
	}
	return false
}

func (dns registrationDNS) autoRegisteredNodeConfiguredInConfig(cfg *config.Config, req *AutoRegisterRequest, candidates []string) bool {
	if req == nil || cfg == nil {
		return false
	}
	switch req.Type {
	case "pve":
		for _, node := range cfg.PVEInstances {
			if matched, _ := dns.autoRegisterPVEInstanceMatchesCandidates(node, candidates); matched {
				return true
			}
		}
	case "pbs":
		for _, node := range cfg.PBSInstances {
			if dns.autoRegisterHostMatchesCandidates(node.Host, candidates) {
				return true
			}
		}
	}
	return false
}

// isKnownDisconnected reports whether the monitor has a definitive "unhealthy"
// entry for the given instance. Returns false (i.e., assume connected) when
// there is no monitor data yet so we don't mistakenly trigger re-registration
// on every cold startup before the monitor has had a chance to poll.
//
// Key format must match the PollProvider connectionKey functions:
//   - pve: bare instance name (e.g. "delly")
//   - pbs: "pbs-" + instance name
func isKnownDisconnected(connStatuses map[string]bool, instanceType, name, host string) bool {
	if connStatuses == nil {
		return false
	}
	instanceName := strings.TrimSpace(name)
	if instanceName == "" {
		instanceName = strings.TrimSpace(host)
	}
	if instanceName == "" {
		return false
	}
	var key string
	switch instanceType {
	case "pve":
		key = instanceName // PVE connectionKey returns bare name
	case "pbs":
		key = "pbs-" + instanceName
	default:
		key = instanceType + "-" + instanceName
	}
	connected, known := connStatuses[key]
	return known && !connected
}

func buildCanonicalAutoRegisterResponse(req *AutoRegisterRequest, host string, actualName string, tokenID string, tokenValue string) AutoRegisterResponse {
	nodeName := canonicalAutoRegisterNodeIdentity(req, actualName, host)
	return AutoRegisterResponse{
		Status:     "success",
		Message:    canonicalAutoRegisterSuccessMessage(nodeName, host),
		Action:     "use_token",
		Type:       req.Type,
		Source:     req.Source,
		Host:       host,
		NodeID:     nodeName,
		NodeName:   nodeName,
		TokenID:    tokenID,
		TokenValue: strings.TrimSpace(tokenValue),
	}
}

func buildAutoRegisterEventData(req *AutoRegisterRequest, host string, actualName string, tokenID string) map[string]interface{} {
	eventName := canonicalAutoRegisterNodeIdentity(req, actualName, host)

	return map[string]interface{}{
		"type":      req.Type,
		"source":    req.Source,
		"host":      host,
		"name":      eventName,
		"nodeId":    eventName,
		"nodeName":  eventName,
		"tokenId":   tokenID,
		"hasToken":  true,
		"verifySSL": true,
		"status":    "connected",
	}
}

func autoRegisterWebSocketEventType(created bool) string {
	if created {
		return "node_auto_registered"
	}
	return "nodes_changed"
}

func (h *ConfigHandlers) notifyAutoRegistrationSuccess(ctx context.Context, req *AutoRegisterRequest, host string, actualName string, tokenID string, created bool) {
	if h.getMonitor(ctx) != nil && h.getMonitor(ctx).GetDiscoveryService() != nil {
		log.Info().Msg("Triggering discovery refresh after auto-registration")
		h.getMonitor(ctx).GetDiscoveryService().ForceRefresh()
	}

	if h.wsHub == nil {
		log.Warn().Msg("WebSocket hub is nil, cannot broadcast auto-registration")
		return
	}

	nodeInfo := buildAutoRegisterEventData(req, host, actualName, tokenID)
	h.wsHub.BroadcastMessageToTenant(apicontext.OrgID(ctx), websocket.Message{
		Type:      autoRegisterWebSocketEventType(created),
		Data:      nodeInfo,
		Timestamp: time.Now().Format(time.RFC3339),
	})

	if h.getMonitor(ctx) != nil && h.getMonitor(ctx).GetDiscoveryService() != nil {
		result, _ := h.getMonitor(ctx).GetDiscoveryService().GetCachedResult()
		if result != nil {
			h.wsHub.BroadcastMessageToTenant(apicontext.OrgID(ctx), discoveryinternal.NewUpdateMessage(time.Now()))
			log.Info().Msg("Broadcasted discovery update after auto-registration")
		}
	}

	log.Info().
		Str("host", host).
		Str("name", actualName).
		Str("type", autoRegisterWebSocketEventType(created)).
		Msg("Broadcasted auto-registration success via WebSocket")
}

// HandleAutoUnregister removes a script-managed node connection after the host
// has removed the Pulse-created credentials locally.
func (h *ConfigHandlers) handleAutoUnregister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req AutoUnregisterRequest
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64*1024))
	if err != nil {
		log.Error().Err(err).Msg("Failed to read auto-unregister request body")
		http.Error(w, "Failed to read request body", http.StatusBadRequest)
		return
	}

	if err := json.Unmarshal(body, &req); err != nil {
		log.Error().Err(err).Int("bodyBytes", len(body)).Msg("Failed to parse auto-unregister request")
		http.Error(w, "Invalid request format", http.StatusBadRequest)
		return
	}

	req.Type = strings.TrimSpace(req.Type)
	req.Host = strings.TrimSpace(req.Host)
	req.TokenID = strings.TrimSpace(req.TokenID)
	req.ServerName = strings.TrimSpace(req.ServerName)
	req.AuthToken = strings.TrimSpace(req.AuthToken)
	req.Source = strings.TrimSpace(req.Source)

	if req.Source == "" {
		http.Error(w, "source is required", http.StatusBadRequest)
		return
	}
	if req.Source != "script" {
		http.Error(w, "source must be 'script'", http.StatusBadRequest)
		return
	}
	if !isCanonicalAutoRegisterType(req.Type) {
		http.Error(w, "type must be 'pve' or 'pbs'", http.StatusBadRequest)
		return
	}
	if req.Type == "" || req.Host == "" || req.ServerName == "" {
		http.Error(w, canonicalAutoUnregisterMissingFieldsMessage(req.Type, req.Host, req.ServerName), http.StatusBadRequest)
		return
	}

	if req.TokenID != "" && !isCanonicalAutoRegisterTokenID(req.Type, req.TokenID) {
		http.Error(w, "tokenId must be a canonical Pulse-managed token id", http.StatusBadRequest)
		return
	}

	normalizedCandidates, err := normalizeAutoRegisterHostCandidates(req.Type, req.Host, nil)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	req.Host = normalizedCandidates[0]

	updatedRequest, authenticated := h.authenticateSetupScriptTeardownRequest(r, req.Type, req.Host, req.AuthToken)
	if !authenticated {
		if req.AuthToken == "" {
			http.Error(w, "Pulse setup token required", http.StatusUnauthorized)
		} else {
			http.Error(w, "Invalid or expired setup token", http.StatusUnauthorized)
		}
		return
	}
	r = updatedRequest

	p := h.getPersistence(r.Context())
	if p != nil && p.DataDir() != "" {
		releaseEdit, editErr := h.acquireNodeEdit(r.Context(), p.DataDir())
		if editErr != nil {
			http.Error(w, "Request cancelled", http.StatusRequestTimeout)
			return
		}
		defer releaseEdit()
	}
	cfg := h.getConfig(r.Context())
	var (
		removed     bool
		actualName  string
		removedHost string
		nextPVE     []config.PVEInstance
		nextPBS     []config.PBSInstance
		stagedPMG   []config.PMGInstance
	)
	if cfg != nil {
		config.Mu.RLock()
		stagedPVE := clonePVEInstancesForStaging(cfg.PVEInstances)
		stagedPBS := append([]config.PBSInstance(nil), cfg.PBSInstances...)
		stagedPMG = append([]config.PMGInstance(nil), cfg.PMGInstances...)
		config.Mu.RUnlock()
		nextPVE, nextPBS, removed, actualName, removedHost = stageRemoveAutoRegisteredNode(&req, normalizedCandidates, stagedPVE, stagedPBS)
	}
	if removed {
		if p != nil {
			if err := p.SaveNodesConfigAllowEmpty(nextPVE, nextPBS, stagedPMG); err != nil {
				log.Error().Err(err).Msg("Failed to save auto-unregistered node configuration")
				http.Error(w, "Failed to save configuration", http.StatusInternalServerError)
				return
			}
		}
		config.Mu.Lock()
		cfg.PVEInstances = nextPVE
		cfg.PBSInstances = nextPBS
		cfg.PMGInstances = stagedPMG
		config.Mu.Unlock()

		if err := h.reloadMonitor(r.Context()); err != nil {
			log.Error().Err(err).Msg("Failed to reload monitor after auto-unregister")
			http.Error(w, "Configuration saved but failed to apply changes", http.StatusInternalServerError)
			return
		}

		h.notifyAutoUnregisterSuccess(r.Context(), &req)
	} else {
		removedHost = req.Host
		actualName = req.ServerName
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(buildCanonicalAutoUnregisterResponse(&req, removedHost, actualName, removed)); err != nil {
		log.Error().Err(err).Msg("Failed to encode auto-unregister response")
	}
}

// nodesConfigFingerprint computes a deterministic SHA-256 fingerprint of the
// PVE / PBS / PMG instance lists that would be persisted by SaveNodesConfig.
// Used by handleCanonicalAutoRegister to detect no-op re-registrations: when
// an already-known agent re-announces itself the auto-register handler still
// runs the full add-then-consolidate path, which produces the exact same
// persisted state. Writing+reloading on those no-ops triggers a full monitor
// rebuild that briefly empties the resource store, producing a visible
// flicker for every connected WebSocket client. Comparing fingerprints lets
// us short-circuit and skip both the save and the reload.
func nodesConfigFingerprint(pve []config.PVEInstance, pbs []config.PBSInstance, pmg []config.PMGInstance) string {
	payload := struct {
		PVE []config.PVEInstance `json:"pve"`
		PBS []config.PBSInstance `json:"pbs"`
		PMG []config.PMGInstance `json:"pmg"`
	}{pve, pbs, pmg}
	data, err := json.Marshal(payload)
	if err != nil {
		// Fall back to a non-comparable sentinel so callers treat this as
		// "changed" and persist+reload defensively.
		return fmt.Sprintf("fingerprint-error:%d:%d:%d:%v", len(pve), len(pbs), len(pmg), err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// HandleAutoRegister receives token details from the setup script and auto-configures the node
func (h *ConfigHandlers) handleAutoRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Parse request body first so the setup token can be validated early.
	var req AutoRegisterRequest
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64*1024))
	if err != nil {
		log.Error().Err(err).Msg("Failed to read request body")
		http.Error(w, "Failed to read request body", http.StatusBadRequest)
		return
	}

	if err := json.Unmarshal(body, &req); err != nil {
		log.Error().Err(err).Int("bodyBytes", len(body)).Msg("Failed to parse auto-register request")
		http.Error(w, "Invalid request format", http.StatusBadRequest)
		return
	}

	// Check authentication through the one-time setup token carried in authToken.
	authenticated := false
	setupToken := strings.TrimSpace(req.AuthToken)

	if event := log.Debug(); event.Enabled() {
		cfg := h.getConfig(r.Context())
		// Snapshot only the diagnostic flag; registration can replace the token
		// inventory under config.Mu, and the log sink must not hold that lock.
		config.Mu.RLock()
		hasConfigToken := cfg != nil && cfg.HasAPITokens()
		config.Mu.RUnlock()
		event.
			Bool("hasAuthToken", setupToken != "").
			Bool("hasConfigToken", hasConfigToken).
			Msg("Checking authentication for auto-register")
	}

	// First check for the one-time setup token in the request.
	if setupToken != "" {
		tokenHash := internalauth.HashAPIToken(setupToken)
		log.Debug().
			Bool("hasSetupToken", true).
			Str("tokenHash", safePrefixForLog(tokenHash, 8)+"...").
			Msg("Checking auth token as one-time setup token")
		h.codeMutex.Lock()
		setupTokenRecord, exists := h.setupTokens[tokenHash]
		log.Debug().
			Bool("exists", exists).
			Int("totalTokens", len(h.setupTokens)).
			Msg("Setup token lookup result")
		if exists && !setupTokenRecord.Used && time.Now().Before(setupTokenRecord.ExpiresAt) {
			// Validate that the token matches the node type.
			// Note: We don't validate the host anymore as it may differ between
			// what's entered in the UI and what's provided in the setup script URL
			if setupTokenRecord.NodeType == req.Type {
				setupTokenRecord.Used = true // Mark as used immediately.

				// Inject OrgID from the setup token into context for subsequent processing.
				if setupTokenRecord.OrgID != "" {
					ctx := context.WithValue(r.Context(), apicontext.OrgIDContextKey, setupTokenRecord.OrgID)
					r = r.WithContext(ctx)
				}
				// Allow a short grace period for follow-up actions without keeping tokens alive too long.
				graceExpiry := recentSetupTokenGraceExpiry(setupTokenRecord, time.Now())
				h.recentSetupTokens[tokenHash] = buildRecentSetupTokenRecord(setupTokenRecord, graceExpiry)
				authenticated = true
				// Carry the name the user typed in the add dialog to the
				// registration path, same transport as the token's OrgID.
				if trimmed := strings.TrimSpace(setupTokenRecord.DesiredName); trimmed != "" {
					r = r.WithContext(context.WithValue(r.Context(), setupDesiredNameContextKey{}, trimmed))
				}
				if setupTokenRecord.DesiredSettings != nil {
					r = r.WithContext(context.WithValue(r.Context(), setupNodeSettingsContextKey{}, setupTokenRecord.DesiredSettings))
				}
				log.Info().
					Str("type", req.Type).
					Str("host", req.Host).
					Bool("via_authToken", req.AuthToken != "").
					Msg("Auto-register authenticated via setup token")
			} else {
				log.Warn().
					Str("expected_type", setupTokenRecord.NodeType).
					Str("got_type", req.Type).
					Msg("Setup token validation failed - type mismatch")
			}
		} else if exists && setupTokenRecord.Used {
			log.Warn().Msg("Setup token already used")
		} else if exists {
			log.Warn().Msg("Setup token expired")
		} else {
			log.Warn().Msg("Invalid setup token - not in setup token registry")
		}
		h.codeMutex.Unlock()
	}

	// Fallback: allow agents with a valid agent:report API token to re-register
	// an existing Proxmox node. Ordinary tokens remain update-only. A
	// settings-authorized Proxmox install token may additionally bootstrap one
	// source of its declared type, bound to the first presenting hostname.
	if !authenticated {
		if apiToken, hasToken := explicitAPITokenFromRequest(r); hasToken {
			inventories := h.agentTokenInventories(r.Context())
			config.Mu.Lock()
			if len(inventories) > 0 {
				record, matchedCfg, ok := validateAgentTokenInventoryLocked(inventories, apiToken)
				if ok && record != nil && record.HasScope(config.ScopeAgentReport) {
					// Reject cross-org tokens: a token bound to organizations acts
					// only in one of them, the default organization included. Its
					// inventory is the instance inventory, which also holds every
					// tenant organization's install tokens. Unbound legacy tokens
					// keep acting in the request's organization.
					requestOrgID := apicontext.OrgID(r.Context())
					if requestOrgID == "" {
						requestOrgID = "default"
					}
					orgMismatch := !record.IsLegacyToken() && !record.CanAccessOrg(requestOrgID)
					if !orgMismatch {
						installBootstrap := canBootstrapProxmoxInstallRegistration(record, &req)
						if !installBootstrap && proxmoxInstallGrantExpiredForRequest(record, &req) {
							log.Warn().
								Str("token_id", record.ID).
								Str("type", req.Type).
								Str("host", req.Host).
								Str("grant_ttl", proxmoxInstallBootstrapGrantTTL.String()).
								Msg(proxmoxInstallGrantExpiredMessage)
						}
						authenticated = true
						r = r.WithContext(context.WithValue(r.Context(), agentAutoRegContextKey{}, agentAutoRegAuth{
							tokenID:          record.ID,
							tokenHash:        record.Hash,
							ownerUser:        proxmoxTokenOwnerUser(record),
							requestOrgID:     requestOrgID,
							inventoryCfg:     matchedCfg,
							installBootstrap: installBootstrap,
						}))
						event := log.Info()
						if req.CheckRegistration {
							event = log.Debug()
						}
						message := "Auto-register authenticated via agent API token (update-only mode)"
						if installBootstrap {
							message = "Auto-register authenticated via Proxmox install token"
						}
						event.
							Str("type", req.Type).
							Str("host", req.Host).
							Bool("install_bootstrap", installBootstrap).
							Msg(message)
					}
				}
			}
			config.Mu.Unlock()
		}
	}

	// Abort when no authentication succeeded. This applies even when API tokens
	// are not configured to ensure one-time setup tokens are always required.
	if !authenticated {
		log.Warn().
			Str("ip", r.RemoteAddr).
			Bool("has_setup_token", setupToken != "").
			Msg("Unauthorized auto-register attempt rejected")

		if setupToken == "" {
			http.Error(w, "Pulse setup token required", http.StatusUnauthorized)
		} else {
			http.Error(w, "Invalid or expired setup token", http.StatusUnauthorized)
		}
		return
	}

	// The setup token has settled the organization by now, whatever the request
	// named, so this is the first point that knows whose address limits apply.
	r = r.WithContext(h.runtimeDependencies().RegistrationContext(r.Context()))

	// Resolve the source through the root security policy supplied at wiring time.
	clientIP := h.runtimeDependencies().ClientIP(r)
	requestEvent := log.Info()
	if req.CheckRegistration {
		requestEvent = log.Debug()
	}
	requestEvent.Str("clientIP", clientIP).Msg("Auto-register request from")

	requestEvent = log.Info()
	if req.CheckRegistration {
		requestEvent = log.Debug()
	}
	requestEvent.
		Str("type", req.Type).
		Str("host", req.Host).
		Str("tokenId", req.TokenID).
		Bool("hasTokenValue", req.TokenValue != "").
		Str("serverName", req.ServerName).
		Msg("Processing auto-register request")

	h.handleCanonicalAutoRegister(w, r, &req, clientIP)
}

// handleCanonicalAutoRegister handles the canonical /api/auto-register flow.
func (h *ConfigHandlers) handleCanonicalAutoRegister(w http.ResponseWriter, r *http.Request, req *AutoRegisterRequest, clientIP string) {
	event := log.Info()
	if req.CheckRegistration {
		event = log.Debug()
	}
	event.
		Str("type", req.Type).
		Str("host", req.Host).
		Msg("Processing canonical auto-register request")

	typeValue := strings.TrimSpace(req.Type)
	hostValue := strings.TrimSpace(req.Host)
	tokenID := strings.TrimSpace(req.TokenID)
	tokenValue := strings.TrimSpace(req.TokenValue)
	serverName := strings.TrimSpace(req.ServerName)
	registrationSource := strings.TrimSpace(req.Source)
	proxyAgentID := strings.TrimSpace(req.ProxyAgentID)
	hasTokenID := tokenID != ""
	hasTokenValue := tokenValue != ""

	if len(proxyAgentID) > 128 || strings.ContainsAny(proxyAgentID, "\x00\r\n") {
		http.Error(w, "invalid proxyAgentId", http.StatusBadRequest)
		return
	}

	if registrationSource == "" {
		http.Error(w, "source is required", http.StatusBadRequest)
		return
	}
	if !isCanonicalAutoRegisterSource(registrationSource) {
		http.Error(w, "source must be 'agent' or 'script'", http.StatusBadRequest)
		return
	}
	if !isCanonicalAutoRegisterType(typeValue) {
		http.Error(w, "type must be 'pve' or 'pbs'", http.StatusBadRequest)
		return
	}

	req.Type = typeValue
	req.Host = hostValue
	req.TokenID = tokenID
	req.TokenValue = tokenValue
	req.ServerName = serverName
	req.Source = registrationSource

	if req.CheckRegistration {
		inflight := registrationCheckMetrics.inflight.WithLabelValues(typeValue)
		inflight.Inc()
		defer inflight.Dec()
	}

	if req.CheckRegistration {
		if typeValue == "" || hostValue == "" || serverName == "" {
			missingMessage := canonicalAutoRegisterCheckMissingFieldsMessage(typeValue, hostValue, serverName)
			log.Error().
				Str("type", req.Type).
				Str("host", req.Host).
				Str("serverName", req.ServerName).
				Msg(missingMessage)
			http.Error(w, missingMessage, http.StatusBadRequest)
			return
		}

		normalizedCandidates, err := normalizeAutoRegisterHostCandidates(req.Type, req.Host, req.CandidateHosts)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		dns, err := h.lockRegistration(r.Context(), req, normalizedCandidates, nil)
		if err != nil {
			refuseUnresolvedRegistration(w, req, err)
			return
		}
		defer h.autoRegisterMutex.Unlock()
		if _, err := h.prepareProxmoxInstallBootstrap(r.Context(), req); err != nil {
			log.Error().
				Err(err).
				Str("type", req.Type).
				Str("host", req.Host).
				Msg("Failed to bind Proxmox install registration token")
			http.Error(w, "Failed to persist Proxmox install registration authorization", http.StatusInternalServerError)
			return
		}
		// Snapshot configured nodes under config.Mu.RLock() and perform all
		// host/DNS comparisons AFTER releasing config.Mu so slow DNS never
		// blocks token mutations or authentication readers.
		liveCfg := h.getConfig(r.Context())
		var snapCfg *config.Config
		if liveCfg != nil {
			config.Mu.RLock()
			snapCfg = &config.Config{
				PVEInstances: clonePVEInstancesForStaging(liveCfg.PVEInstances),
				PBSInstances: append([]config.PBSInstance(nil), liveCfg.PBSInstances...),
			}
			config.Mu.RUnlock()
		}
		sourceExists := dns.autoRegisteredNodeConfiguredInConfig(snapCfg, req, normalizedCandidates)
		registered := dns.autoRegisteredNodeExistsInConfig(snapCfg, h.getMonitor(r.Context()), req, normalizedCandidates)
		sourceAddress := ""
		if registered {
			sourceAddress = dns.configuredAutoRegisterSourceAddress(snapCfg, req.Type, normalizedCandidates)
		}
		if registered {
			actualName := ""
			if snapCfg != nil {
				actualName = findInstanceNameByHostInSlices(snapCfg.PVEInstances, snapCfg.PBSInstances, req.Type, normalizedCandidates[0])
			}
			if actualName == "" {
				actualName = req.ServerName
			}
			// Record the matched source's own address, not the agent's first
			// candidate, so a later heal finds the connection this grant adopted.
			if sourceAddress == "" {
				sourceAddress = normalizedCandidates[0]
			}
			if _, err := h.completeProxmoxInstallBootstrap(r.Context(), req, sourceAddress, actualName); err != nil {
				log.Error().
					Err(err).
					Str("type", req.Type).
					Str("host", req.Host).
					Msg("Failed to consume Proxmox install registration grant for existing source")
				http.Error(w, "Failed to finalize Proxmox install registration authorization", http.StatusInternalServerError)
				return
			}
		}
		// Report only what completion will accept, so an agent does not rotate
		// a credential it then cannot register.
		canRegister := !isAgentAutoRegAuth(r.Context()) || h.proxmoxInstallBootstrapAvailable(r.Context(), req)
		if !canRegister && sourceExists {
			authority := h.agentAutoRegisterAuthority(r.Context(), req)
			canRegister = authority.ownsConfiguredSource(dns, snapCfg, req.Type, normalizedCandidates)
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(autoRegisterCheckResponse{
			Registered:   registered,
			SourceExists: sourceExists,
			CanRegister:  canRegister,
		}); err != nil {
			log.Error().Err(err).Msg("Failed to encode auto-register registration check response")
		} else {
			registrationCheckMetrics.responses.WithLabelValues(typeValue).Inc()
		}
		return
	}

	if hasTokenID != hasTokenValue {
		log.Error().
			Bool("hasTokenID", hasTokenID).
			Bool("hasTokenValue", hasTokenValue).
			Msg(canonicalAutoRegisterCompletionPayloadMessage())
		http.Error(w, "tokenId and tokenValue must be provided together", http.StatusBadRequest)
		return
	}
	if typeValue == "" || hostValue == "" || !hasTokenID || serverName == "" {
		missingMessage := canonicalAutoRegisterMissingFieldsMessage(typeValue, hostValue, hasTokenID, serverName)
		log.Error().
			Str("type", req.Type).
			Str("host", req.Host).
			Str("serverName", req.ServerName).
			Bool("hasTokenID", hasTokenID).
			Bool("hasTokenValue", hasTokenValue).
			Msg(missingMessage)
		http.Error(w, missingMessage, http.StatusBadRequest)
		return
	}
	if !isCanonicalAutoRegisterTokenID(typeValue, tokenID) {
		http.Error(w, "tokenId must be a canonical Pulse-managed token id", http.StatusBadRequest)
		return
	}

	candidateHosts, err := normalizeAutoRegisterHostCandidates(req.Type, req.Host, req.CandidateHosts)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// The gate is given up during network work, so that a slow or dead address
	// delays only the registration that named it.
	gateHeld := h.autoRegisterMutex.acquire(r.Context())
	if !gateHeld {
		return
	}
	releaseGate := func() {
		if gateHeld {
			gateHeld = false
			h.autoRegisterMutex.Unlock()
		}
	}
	defer releaseGate()
	if _, err := h.prepareProxmoxInstallBootstrap(r.Context(), req); err != nil {
		log.Error().
			Err(err).
			Str("type", req.Type).
			Str("host", req.Host).
			Msg("Failed to bind Proxmox install registration token")
		http.Error(w, "Failed to persist Proxmox install registration authorization", http.StatusInternalServerError)
		return
	}

	// An agent token may change an existing connection only through its
	// install grant or at the address that grant recorded. Read the authority
	// after prepareProxmoxInstallBootstrap, which binds a fresh install token to
	// its first presenting hostname, and before Pulse contacts any candidate or
	// mutates anything. Creating a source stays governed by the install grant
	// below.
	agentAuth := isAgentAutoRegAuth(r.Context())
	var (
		agentAuthority    agentAutoRegisterAuthority
		dns               registrationDNS
		host, fingerprint string
		verifySSL         bool
	)
	for {
		var mayProbe func(string) bool
		if agentAuth {
			agentAuthority = h.agentAutoRegisterAuthority(r.Context(), req)
			// Without a grant the token can change only its recorded connection,
			// so Pulse fetches a certificate only from that connection's address.
			if !agentAuthority.installGrant {
				mayProbe = agentAuthority.mayProbe
			}
		}
		releaseGate()
		dns, err = h.lockRegistration(r.Context(), req, candidateHosts, func(ctx context.Context) {
			host, fingerprint, verifySSL = selectAutoRegisterHost(req.Type, candidateHosts, mayProbe, func(candidate string) (string, error) {
				return h.fetchTLSFingerprint(ctx, candidate)
			})
		})
		if err != nil {
			refuseUnresolvedRegistration(w, req, err)
			return
		}
		gateHeld = true
		if !agentAuth || h.agentAutoRegisterAuthorityStands(r.Context(), req, agentAuthority) {
			break
		}
		// Another request may have spent this token's grant meanwhile. Choose
		// the host again under the authority the token has now, if any.
		if !h.agentAutoRegisterAuthorityStands(r.Context(), req, h.agentAutoRegisterAuthority(r.Context(), req)) {
			refuseLapsedAgentAutoRegister(w, req.Type, serverName)
			return
		}
	}
	effectiveProxyAgentID := ""
	if registrationSource == "agent" && proxyAgentID != "" && fingerprint == "" {
		effectiveProxyAgentID = proxyAgentID
	}

	// An install grant proves nothing about a connection it did not create, so it
	// cannot send that connection's polling through an agent of its choosing. A
	// setup token, or the token that registered the connection, can.
	mayMoveProxy := !agentAuth || !agentAuthority.installGrant

	log.Info().
		Str("requestedHost", req.Host).
		Str("selectedHost", host).
		Strs("candidateHosts", candidateHosts).
		Bool("verifySSL", verifySSL).
		Msg("Resolved canonical auto-register host candidates")

	fullTokenID := req.TokenID
	tokenValue = req.TokenValue
	log.Info().
		Str("host", host).
		Str("tokenID", fullTokenID).
		Str("source", registrationSource).
		Msg("Using caller-supplied token for canonical /api/auto-register completion")

	// Snapshot deep copies of the node slices under config.Mu.RLock so:
	//  1) concurrent telemetry/config readers under config.Mu.RLock never race
	//     with slice appends or edits, and
	//  2) failed grant finalization or failed SaveNodesConfig never leaves
	//     unpersisted node changes live in memory.
	snapshotStagedNodes := func() ([]config.PVEInstance, []config.PBSInstance, []config.PMGInstance, config.DiscoveryConfig) {
		live := h.getConfig(r.Context())
		config.Mu.RLock()
		defer config.Mu.RUnlock()
		return clonePVEInstancesForStaging(live.PVEInstances),
			clonePBSInstancesForStaging(live.PBSInstances),
			clonePMGInstancesForStaging(live.PMGInstances),
			live.Discovery
	}
	resolvePVEProbeClientConfig := func(pve config.PVEInstance, discoveryCfg config.DiscoveryConfig) (proxmox.ClientConfig, error) {
		clientCfg := config.CreateProxmoxConfig(&pve)
		effectiveFP, err := monitoring.PVEEndpointFingerprint(pve, clientCfg.Host, discoveryCfg)
		if err != nil {
			return proxmox.ClientConfig{}, err
		}
		clientCfg.Fingerprint = effectiveFP
		return clientCfg, nil
	}
	stagedPVE, stagedPBS, stagedPMG, stagedDiscovery := snapshotStagedNodes()
	beforeFingerprint := nodesConfigFingerprint(stagedPVE, stagedPBS, stagedPMG)

	incomingIdentity := canonicalAutoRegisterIdentity{
		host:           host,
		serverName:     serverName,
		fingerprint:    fingerprint,
		tokenName:      fullTokenID,
		candidateHosts: candidateHosts,
	}
	if agentAuth && !agentAuthority.installGrant {
		incomingIdentity.recordedHost = agentAuthority.mayProbe
	}

	// Add the node to configuration. A name typed in the add dialog rides the
	// setup token as the desired name and wins over the node's own hostname.
	// The dedup/adoption identity below still matches on serverName so renaming
	// cannot fork an existing connection.
	connectionName := serverName
	if desired := setupDesiredNameFromContext(r.Context()); desired != "" {
		connectionName = desired
	}
	created := false
	// The address the install grant records as the token's own. An existing
	// connection that keeps its stored address is recorded there, not at the
	// selected candidate, so a later rotation still finds it.
	recordedHost := host
	if req.Type == "pve" {
		pveDisplayName := disambiguateNodeNameInSlices(stagedPVE, stagedPBS, connectionName, host, "pve")
		pveNode := config.PVEInstance{
			Name:              pveDisplayName,
			Host:              host,
			TokenName:         fullTokenID,
			TokenValue:        tokenValue,
			Fingerprint:       fingerprint,
			VerifySSL:         verifySSL,
			MonitorVMs:        true,
			MonitorContainers: true,
			MonitorStorage:    true,
			MonitorBackups:    true,
			Source:            registrationSource,
			ProxyAgentID:      effectiveProxyAgentID,
		}
		setupNodeSettingsFromContext(r.Context()).applyToPVE(&pveNode)
		// Deduplicate by host to keep canonical auto-registration idempotent on reruns.
		existingIndex, preserveHost, continuityMatch := dns.findCanonicalAutoRegisterMatch("pve", incomingIdentity,
			autoRegisterCandidates(stagedPVE, pveAutoRegisterCandidate))
		memberInstance, memberEndpoint, memberFound := -1, -1, false
		if existingIndex < 0 {
			memberInstance, memberEndpoint, memberFound = dns.findCanonicalAutoRegisterClusterMember(stagedPVE, serverName, candidateHosts)
		}
		confirmedMemberSecretRefresh := false
		var (
			preProbeMemberCaptured          bool
			preProbeMemberClusterName       string
			preProbeMemberClusterHost       string
			preProbeMemberVerifySSL         bool
			preProbeMemberVerifySSLExplicit bool
			preProbeMemberFingerprint       string
			preProbeMemberEffectiveClient   proxmox.ClientConfig
			preProbeMemberEndpoint          config.ClusterEndpoint
		)
		if agentAuth {
			if existingIndex >= 0 {
				current := stagedPVE[existingIndex]
				if !agentAuthority.mayChangePVEInstance(current) {
					refuseAgentAutoRegisterChange(w, "pve", serverName, current.Name)
					return
				}
				// A grant moves the stored address only to a service presenting
				// the certificate pinned for the connection. Anywhere else the
				// caller's token would be checked against the caller's choice
				// of host.
				if !agentAuthority.installGrant || !config.ProxmoxFingerprintsMatch(current.Fingerprint, fingerprint) {
					preserveHost = true
					// Without a grant, background re-registration never pins an
					// unverified certificate in place of CA verification the
					// operator explicitly chose.
					caVerified := !agentAuthority.installGrant && current.VerifySSLExplicit && current.VerifySSL && current.Fingerprint == ""
					if caVerified || !autoRegisterSpelledEndpoint(current.Host, host, "pve") {
						pveNode.Fingerprint = ""
					}
				}
			} else if memberFound {
				cluster := stagedPVE[memberInstance]
				endpoint := cluster.ClusterEndpoints[memberEndpoint]
				preProbeMemberClusterName = cluster.Name
				preProbeMemberClusterHost = cluster.Host
				preProbeMemberVerifySSL = cluster.VerifySSL
				preProbeMemberVerifySSLExplicit = cluster.VerifySSLExplicit
				preProbeMemberFingerprint = strings.TrimSpace(cluster.Fingerprint)
				preProbeMemberEndpoint = endpoint
				preProbeMemberCaptured = true
				if !agentAuthority.mayChangeClusterMember(endpoint) {
					refuseAgentAutoRegisterChange(w, "pve", serverName, endpoint.NodeName)
					return
				}
				// Confirm cluster membership from the registering host before
				// sending the submitted token to the cluster's saved host.
				refreshesSecret := fullTokenID != "" && cluster.TokenName == fullTokenID && tokenValue != "" && tokenValue != cluster.TokenValue
				if refreshesSecret {
					if !h.autoRegisterHostConfirmsClusterMembership(r.Context(), cluster, serverName, host, fingerprint, fullTokenID, tokenValue) {
						log.Warn().
							Str("cluster", cluster.Name).
							Str("node", endpoint.NodeName).
							Str("newHost", host).
							Msg("Canonical auto-register rejected inferred cluster member match because the registering host did not confirm the cluster's saved host")
						memberFound = false
					} else {
						confirmedMemberSecretRefresh = true
					}
				}
				if memberFound {
					probeCluster := cluster
					probeCluster.User, probeCluster.Password = "", ""
					probeCluster.TokenName, probeCluster.TokenValue = fullTokenID, tokenValue
					probeClientCfg, fpErr := resolvePVEProbeClientConfig(probeCluster, stagedDiscovery)
					if fpErr != nil {
						refuseAgentAutoRegisterCredential(w, "pve", serverName, cluster.Name, fpErr)
						return
					}
					preProbeMemberEffectiveClient = probeClientCfg
					if err := h.verifyAutoRegisterCredential(r.Context(), "pve", probeClientCfg); err != nil {
						refuseAgentAutoRegisterCredential(w, "pve", serverName, cluster.Name, err)
						return
					}
					// Re-snapshot and re-locate the cluster and endpoint after the
					// network call so a concurrent removal cannot shift the slot.
					stagedPVE, stagedPBS, stagedPMG, stagedDiscovery = snapshotStagedNodes()
					beforeFingerprint = nodesConfigFingerprint(stagedPVE, stagedPBS, stagedPMG)
					reFoundCluster, reFoundEndpoint := -1, -1
					for ci, candidate := range stagedPVE {
						if candidate.Name == cluster.Name && candidate.Host == cluster.Host {
							for ei, ep := range candidate.ClusterEndpoints {
								if ep.NodeName == endpoint.NodeName {
									reFoundCluster, reFoundEndpoint = ci, ei
									break
								}
							}
							break
						}
					}
					if reFoundCluster < 0 {
						http.Error(w, "target cluster configuration changed while verifying credentials", http.StatusConflict)
						return
					}
					memberInstance, memberEndpoint = reFoundCluster, reFoundEndpoint
				}
			}
			if existingIndex < 0 && !h.agentAutoRegisterAuthorityStands(r.Context(), req, agentAuthority) {
				refuseLapsedAgentAutoRegister(w, "pve", serverName)
				return
			}
		}
		if existingIndex >= 0 {
			applyPVEAutoRegisterUpdate := func(base config.PVEInstance) config.PVEInstance {
				inst := base
				keepHost := preserveHost
				fpToApply := pveNode.Fingerprint
				if agentAuth && (!agentAuthority.installGrant || !config.ProxmoxFingerprintsMatch(inst.Fingerprint, fingerprint)) {
					keepHost = true
					caVerified := !agentAuthority.installGrant && inst.VerifySSLExplicit && inst.VerifySSL && inst.Fingerprint == ""
					if caVerified || !autoRegisterSpelledEndpoint(inst.Host, host, "pve") {
						fpToApply = ""
					}
				}
				if !keepHost {
					if continuityMatch {
						inst.IsCluster = false
						inst.ClusterName = ""
						inst.ClusterEndpoints = nil
						inst.ClusterNodeIdentities = nil
					}
					inst.Host = host
				}
				inst.User = ""
				inst.Password = ""
				inst.TokenName = pveNode.TokenName
				inst.TokenValue = pveNode.TokenValue
				if pveNode.Source != "" {
					inst.Source = pveNode.Source
				}
				if effectiveProxyAgentID != "" {
					if mayMoveProxy {
						inst.ProxyAgentID = effectiveProxyAgentID
					}
				} else if registrationSource == "agent" && proxyAgentID != "" && fingerprint != "" {
					inst.ProxyAgentID = ""
				}
				if fpToApply != "" &&
					!(agentAuth && config.ProxmoxFingerprintsConflict(inst.Fingerprint, fpToApply)) {
					inst.Fingerprint = fpToApply
				}
				if !(agentAuth && !agentAuthority.installGrant) && !inst.VerifySSLExplicit && inst.VerifySSL && inst.Fingerprint == "" {
					inst.VerifySSL = false
				}
				return inst
			}
			current := stagedPVE[existingIndex]
			origName, origHost := current.Name, current.Host
			probeInstance := applyPVEAutoRegisterUpdate(current)
			var probeClientCfg proxmox.ClientConfig
			if agentAuth {
				var fpErr error
				probeClientCfg, fpErr = resolvePVEProbeClientConfig(probeInstance, stagedDiscovery)
				if fpErr != nil {
					refuseAgentAutoRegisterCredential(w, "pve", serverName, probeInstance.Name, fpErr)
					return
				}
				releaseGate()
				if err := h.verifyAgentAutoRegisterCredential(r.Context(), "pve", probeClientCfg, probeInstance.ProxyAgentID); err != nil {
					refuseAgentAutoRegisterCredential(w, "pve", serverName, probeInstance.Name, err)
					return
				}
				if gateHeld = h.autoRegisterMutex.acquire(r.Context()); !gateHeld {
					return
				}
			}
			// Join the shared per-directory node edit gate AFTER credential probing
			// and merge into the latest committed inventory so concurrent operator
			// edits (TLS pin, VerifySSL, unrelated nodes) are never overwritten.
			if p := h.getPersistence(r.Context()); p != nil && p.DataDir() != "" {
				releaseEdit, editErr := h.acquireNodeEdit(r.Context(), p.DataDir())
				if editErr != nil {
					return
				}
				defer releaseEdit()
			}
			if agentAuth && !h.agentAutoRegisterAuthorityStands(r.Context(), req, agentAuthority) {
				refuseLapsedAgentAutoRegister(w, "pve", serverName)
				return
			}
			stagedPVE, stagedPBS, stagedPMG, stagedDiscovery = snapshotStagedNodes()
			beforeFingerprint = nodesConfigFingerprint(stagedPVE, stagedPBS, stagedPMG)
			targetIndex := -1
			for idx, candidate := range stagedPVE {
				if candidate.Name == origName && candidate.Host == origHost {
					targetIndex = idx
					break
				}
			}
			if targetIndex < 0 {
				http.Error(w, "target node configuration changed while verifying credentials", http.StatusConflict)
				return
			}
			latestTarget := stagedPVE[targetIndex]
			if agentAuth && !agentAuthority.mayChangePVEInstance(latestTarget) {
				refuseAgentAutoRegisterChange(w, "pve", serverName, latestTarget.Name)
				return
			}
			merged := applyPVEAutoRegisterUpdate(latestTarget)
			if agentAuth {
				latestClientCfg, latestFPErr := resolvePVEProbeClientConfig(merged, stagedDiscovery)
				if latestFPErr != nil ||
					merged.Host != probeInstance.Host ||
					latestClientCfg.Host != probeClientCfg.Host ||
					latestClientCfg.VerifySSL != probeClientCfg.VerifySSL ||
					merged.VerifySSL != probeInstance.VerifySSL ||
					merged.VerifySSLExplicit != probeInstance.VerifySSLExplicit ||
					strings.TrimSpace(merged.Fingerprint) != strings.TrimSpace(probeInstance.Fingerprint) ||
					strings.TrimSpace(latestClientCfg.Fingerprint) != strings.TrimSpace(probeClientCfg.Fingerprint) {
					http.Error(w, "target node TLS or endpoint policy changed while verifying credentials", http.StatusConflict)
					return
				}
			}
			stagedPVE[targetIndex] = merged
			recordedHost = merged.Host
			log.Info().Str("host", host).Str("type", "pve").Msg(canonicalAutoRegisterMatchMessage("host, updated token in-place"))
		} else if memberFound {
			memberClusterName := stagedPVE[memberInstance].Name
			memberClusterHost := stagedPVE[memberInstance].Host
			memberOrigVerifySSL := stagedPVE[memberInstance].VerifySSL
			memberOrigVerifySSLExplicit := stagedPVE[memberInstance].VerifySSLExplicit
			memberOrigFingerprint := strings.TrimSpace(stagedPVE[memberInstance].Fingerprint)
			memberOrigEndpoint := stagedPVE[memberInstance].ClusterEndpoints[memberEndpoint]
			if preProbeMemberCaptured {
				memberClusterName = preProbeMemberClusterName
				memberClusterHost = preProbeMemberClusterHost
				memberOrigVerifySSL = preProbeMemberVerifySSL
				memberOrigVerifySSLExplicit = preProbeMemberVerifySSLExplicit
				memberOrigFingerprint = preProbeMemberFingerprint
				memberOrigEndpoint = preProbeMemberEndpoint
			}
			memberNodeName := memberOrigEndpoint.NodeName
			if p := h.getPersistence(r.Context()); p != nil && p.DataDir() != "" {
				releaseEdit, editErr := h.acquireNodeEdit(r.Context(), p.DataDir())
				if editErr != nil {
					return
				}
				defer releaseEdit()
			}
			if agentAuth && !h.agentAutoRegisterAuthorityStands(r.Context(), req, agentAuthority) {
				refuseLapsedAgentAutoRegister(w, "pve", serverName)
				return
			}
			stagedPVE, stagedPBS, stagedPMG, stagedDiscovery = snapshotStagedNodes()
			beforeFingerprint = nodesConfigFingerprint(stagedPVE, stagedPBS, stagedPMG)
			reCluster, reEndpoint := -1, -1
			for ci, candidate := range stagedPVE {
				if candidate.Name == memberClusterName && candidate.Host == memberClusterHost {
					for ei, ep := range candidate.ClusterEndpoints {
						if ep.NodeName == memberNodeName {
							reCluster, reEndpoint = ci, ei
							break
						}
					}
					break
				}
			}
			if reCluster >= 0 {
				latestCluster := stagedPVE[reCluster]
				latestEP := latestCluster.ClusterEndpoints[reEndpoint]
				if agentAuth {
					if !agentAuthority.mayChangeClusterMember(latestEP) {
						refuseAgentAutoRegisterChange(w, "pve", serverName, latestCluster.Name)
						return
					}
					latestMemberClientCfg, latestMemberFPErr := resolvePVEProbeClientConfig(latestCluster, stagedDiscovery)
					if latestMemberFPErr != nil ||
						strings.TrimSpace(latestEP.Host) != strings.TrimSpace(memberOrigEndpoint.Host) ||
						strings.TrimSpace(latestEP.IP) != strings.TrimSpace(memberOrigEndpoint.IP) ||
						strings.TrimSpace(latestEP.IPOverride) != strings.TrimSpace(memberOrigEndpoint.IPOverride) ||
						latestCluster.VerifySSL != memberOrigVerifySSL ||
						latestCluster.VerifySSLExplicit != memberOrigVerifySSLExplicit ||
						strings.TrimSpace(latestCluster.Fingerprint) != memberOrigFingerprint ||
						(preProbeMemberCaptured && (latestMemberClientCfg.Host != preProbeMemberEffectiveClient.Host ||
							latestMemberClientCfg.VerifySSL != preProbeMemberEffectiveClient.VerifySSL ||
							strings.TrimSpace(latestMemberClientCfg.Fingerprint) != strings.TrimSpace(preProbeMemberEffectiveClient.Fingerprint))) {
						http.Error(w, "target cluster member endpoint or TLS policy changed while verifying credentials", http.StatusConflict)
						return
					}
				}
				if adopted, memberRecordedHost := h.adoptCanonicalAutoRegisterClusterMemberInSlice(r.Context(), stagedPVE, reCluster, reEndpoint, serverName, host, fingerprint, fullTokenID, tokenValue, candidateHosts, registrationSource, !agentAuth || agentAuthority.installGrant, confirmedMemberSecretRefresh); adopted {
					if memberRecordedHost != "" {
						recordedHost = memberRecordedHost
					}
					log.Info().Str("host", host).Str("type", "pve").Msg(canonicalAutoRegisterMatchMessage("cluster member endpoint"))
				} else {
					if isAgentAutoRegAuth(r.Context()) && !h.proxmoxInstallBootstrapAvailable(r.Context(), req) {
						log.Warn().Str("host", host).Str("type", "pve").Msg("Agent API token auth rejected for new PVE node registration")
						http.Error(w, "agent token auth permits token updates for existing nodes only", http.StatusForbidden)
						return
					}
					stagedPVE = append(stagedPVE, pveNode)
					created = true
				}
			} else {
				http.Error(w, "target cluster configuration changed while verifying credentials", http.StatusConflict)
				return
			}
		} else {
			if p := h.getPersistence(r.Context()); p != nil && p.DataDir() != "" {
				releaseEdit, editErr := h.acquireNodeEdit(r.Context(), p.DataDir())
				if editErr != nil {
					return
				}
				defer releaseEdit()
			}
			if agentAuth && !h.agentAutoRegisterAuthorityStands(r.Context(), req, agentAuthority) {
				refuseLapsedAgentAutoRegister(w, "pve", serverName)
				return
			}
			// Agent-token auth is restricted to updating existing nodes only.
			if isAgentAutoRegAuth(r.Context()) && !h.proxmoxInstallBootstrapAvailable(r.Context(), req) {
				log.Warn().Str("host", host).Str("type", "pve").Msg("Agent API token auth rejected for new PVE node registration")
				http.Error(w, "agent token auth permits token updates for existing nodes only", http.StatusForbidden)
				return
			}
			stagedPVE, stagedPBS, stagedPMG, stagedDiscovery = snapshotStagedNodes()
			beforeFingerprint = nodesConfigFingerprint(stagedPVE, stagedPBS, stagedPMG)
			// Repeat host/cluster match under the edit lock so a concurrent add
			// cannot cause duplicate PVE endpoints.
			if !dns.covers(registrationNames(req.Type, stagedPVE, stagedPBS)) {
				http.Error(w, "target node was registered concurrently", http.StatusConflict)
				return
			}
			reMatchIdx, _, _ := dns.findCanonicalAutoRegisterMatch("pve", incomingIdentity,
				autoRegisterCandidates(stagedPVE, pveAutoRegisterCandidate))
			if reMatchIdx >= 0 {
				http.Error(w, "target node was registered concurrently", http.StatusConflict)
				return
			}
			if _, _, foundMember := dns.findCanonicalAutoRegisterClusterMember(stagedPVE, serverName, candidateHosts); foundMember {
				http.Error(w, "target node was registered concurrently", http.StatusConflict)
				return
			}
			pveNode.Name = disambiguateNodeNameInSlices(stagedPVE, stagedPBS, connectionName, host, "pve")
			stagedPVE = append(stagedPVE, pveNode)
			created = true
		}
	} else if req.Type == "pbs" {
		pbsDisplayName := disambiguateNodeNameInSlices(stagedPVE, stagedPBS, connectionName, host, "pbs")
		pbsNode := config.PBSInstance{
			Name:              pbsDisplayName,
			Host:              host,
			TokenName:         fullTokenID,
			TokenValue:        tokenValue,
			Fingerprint:       fingerprint,
			VerifySSL:         verifySSL,
			MonitorBackups:    true,
			MonitorDatastores: true,
			MonitorSyncJobs:   true,
			MonitorVerifyJobs: true,
			MonitorPruneJobs:  true,
			Source:            registrationSource,
			ProxyAgentID:      effectiveProxyAgentID,
		}
		setupNodeSettingsFromContext(r.Context()).applyToPBS(&pbsNode)
		// Deduplicate by host to keep canonical auto-registration idempotent on reruns.
		existingIndex, preserveHost, _ := dns.findCanonicalAutoRegisterMatch("pbs", incomingIdentity,
			autoRegisterCandidates(stagedPBS, pbsAutoRegisterCandidate))
		if agentAuth && existingIndex >= 0 {
			current := stagedPBS[existingIndex]
			if !agentAuthority.mayChangeHost(current.Host) {
				refuseAgentAutoRegisterChange(w, "pbs", serverName, current.Name)
				return
			}
			// As for PVE: a grant moves the stored address only to a service
			// presenting the certificate pinned for the connection.
			if !agentAuthority.installGrant || !config.ProxmoxFingerprintsMatch(current.Fingerprint, fingerprint) {
				preserveHost = true
				caVerified := !agentAuthority.installGrant && current.VerifySSLExplicit && current.VerifySSL && current.Fingerprint == ""
				if caVerified || !autoRegisterSpelledEndpoint(current.Host, host, "pbs") {
					pbsNode.Fingerprint = ""
				}
			}
		}
		if existingIndex >= 0 {
			applyPBSAutoRegisterUpdate := func(base config.PBSInstance) config.PBSInstance {
				inst := base
				keepHost := preserveHost
				fpToApply := pbsNode.Fingerprint
				if agentAuth && (!agentAuthority.installGrant || !config.ProxmoxFingerprintsMatch(inst.Fingerprint, fingerprint)) {
					keepHost = true
					caVerified := !agentAuthority.installGrant && inst.VerifySSLExplicit && inst.VerifySSL && inst.Fingerprint == ""
					if caVerified || !autoRegisterSpelledEndpoint(inst.Host, host, "pbs") {
						fpToApply = ""
					}
				}
				if !keepHost {
					inst.Host = host
				}
				inst.User = ""
				inst.Password = ""
				inst.TokenName = pbsNode.TokenName
				inst.TokenValue = pbsNode.TokenValue
				if pbsNode.Source != "" {
					inst.Source = pbsNode.Source
				}
				if effectiveProxyAgentID != "" {
					if mayMoveProxy {
						inst.ProxyAgentID = effectiveProxyAgentID
					}
				} else if registrationSource == "agent" && proxyAgentID != "" && fingerprint != "" {
					inst.ProxyAgentID = ""
				}
				if fpToApply != "" &&
					!(agentAuth && config.ProxmoxFingerprintsConflict(inst.Fingerprint, fpToApply)) {
					inst.Fingerprint = fpToApply
				}
				if !(agentAuth && !agentAuthority.installGrant) && !inst.VerifySSLExplicit && inst.VerifySSL && inst.Fingerprint == "" {
					inst.VerifySSL = false
				}
				return inst
			}
			current := stagedPBS[existingIndex]
			origName, origHost := current.Name, current.Host
			probeInstance := applyPBSAutoRegisterUpdate(current)
			if agentAuth {
				releaseGate()
				if err := h.verifyAgentAutoRegisterCredential(r.Context(), "pbs", proxmox.ClientConfig(config.CreatePBSConfig(&probeInstance)), probeInstance.ProxyAgentID); err != nil {
					refuseAgentAutoRegisterCredential(w, "pbs", serverName, probeInstance.Name, err)
					return
				}
				if gateHeld = h.autoRegisterMutex.acquire(r.Context()); !gateHeld {
					return
				}
			}
			if p := h.getPersistence(r.Context()); p != nil && p.DataDir() != "" {
				releaseEdit, editErr := h.acquireNodeEdit(r.Context(), p.DataDir())
				if editErr != nil {
					return
				}
				defer releaseEdit()
			}
			if agentAuth && !h.agentAutoRegisterAuthorityStands(r.Context(), req, agentAuthority) {
				refuseLapsedAgentAutoRegister(w, "pbs", serverName)
				return
			}
			stagedPVE, stagedPBS, stagedPMG, stagedDiscovery = snapshotStagedNodes()
			beforeFingerprint = nodesConfigFingerprint(stagedPVE, stagedPBS, stagedPMG)
			targetIndex := -1
			for idx, candidate := range stagedPBS {
				if candidate.Name == origName && candidate.Host == origHost {
					targetIndex = idx
					break
				}
			}
			if targetIndex < 0 {
				http.Error(w, "target node configuration changed while verifying credentials", http.StatusConflict)
				return
			}
			latestTarget := stagedPBS[targetIndex]
			if agentAuth && !agentAuthority.mayChangeHost(latestTarget.Host) {
				refuseAgentAutoRegisterChange(w, "pbs", serverName, latestTarget.Name)
				return
			}
			merged := applyPBSAutoRegisterUpdate(latestTarget)
			if agentAuth && (merged.Host != probeInstance.Host ||
				merged.VerifySSL != probeInstance.VerifySSL ||
				merged.VerifySSLExplicit != probeInstance.VerifySSLExplicit ||
				strings.TrimSpace(merged.Fingerprint) != strings.TrimSpace(probeInstance.Fingerprint)) {
				http.Error(w, "target node TLS or endpoint policy changed while verifying credentials", http.StatusConflict)
				return
			}
			stagedPBS[targetIndex] = merged
			recordedHost = merged.Host
			log.Info().Str("host", host).Str("type", "pbs").Msg(canonicalAutoRegisterMatchMessage("host, updated token in-place"))
		} else {
			if p := h.getPersistence(r.Context()); p != nil && p.DataDir() != "" {
				releaseEdit, editErr := h.acquireNodeEdit(r.Context(), p.DataDir())
				if editErr != nil {
					return
				}
				defer releaseEdit()
			}
			if agentAuth && !h.agentAutoRegisterAuthorityStands(r.Context(), req, agentAuthority) {
				refuseLapsedAgentAutoRegister(w, "pbs", serverName)
				return
			}
			// Agent-token auth is restricted to updating existing nodes only.
			if isAgentAutoRegAuth(r.Context()) && !h.proxmoxInstallBootstrapAvailable(r.Context(), req) {
				log.Warn().Str("host", host).Str("type", "pbs").Msg("Agent API token auth rejected for new PBS node registration")
				http.Error(w, "agent token auth permits token updates for existing nodes only", http.StatusForbidden)
				return
			}
			stagedPVE, stagedPBS, stagedPMG, stagedDiscovery = snapshotStagedNodes()
			beforeFingerprint = nodesConfigFingerprint(stagedPVE, stagedPBS, stagedPMG)
			// Repeat host match under the edit lock so concurrent registrations
			// or operator additions cannot create duplicate PBS endpoints.
			if !dns.covers(registrationNames(req.Type, stagedPVE, stagedPBS)) {
				http.Error(w, "target node was registered concurrently", http.StatusConflict)
				return
			}
			reMatchIdx, _, _ := dns.findCanonicalAutoRegisterMatch("pbs", incomingIdentity,
				autoRegisterCandidates(stagedPBS, pbsAutoRegisterCandidate))
			if reMatchIdx >= 0 {
				http.Error(w, "target node was registered concurrently", http.StatusConflict)
				return
			}
			pbsNode.Name = disambiguateNodeNameInSlices(stagedPVE, stagedPBS, connectionName, host, "pbs")
			stagedPBS = append(stagedPBS, pbsNode)
			created = true
		}
	}

	// Normalize staged PVE config privately before comparing fingerprints or
	// touching live memory.
	// getConfig may load the organization, which takes config.Mu itself.
	savedCfg := h.getConfig(r.Context())
	config.Mu.RLock()
	applyRegistrationOutboundPolicy(r.Context(), savedCfg, stagedPVE, stagedPBS)
	config.Mu.RUnlock()
	if normalized, changed := config.ConsolidatePVEInstances(stagedPVE); changed {
		stagedPVE = normalized
	}
	config.EnsurePVEClusterNodeIdentities(stagedPVE)
	afterFingerprint := nodesConfigFingerprint(stagedPVE, stagedPBS, stagedPMG)
	configChanged := beforeFingerprint != afterFingerprint

	actualName := findInstanceNameByHostInSlices(stagedPVE, stagedPBS, req.Type, recordedHost)
	if actualName == "" {
		actualName = findInstanceNameByHostInSlices(stagedPVE, stagedPBS, req.Type, host)
	}
	if actualName == "" {
		actualName = serverName
	}

	// Consume the one-shot install grant BEFORE the source is persisted. The
	// other order leaves a repeatable create-a-source primitive whenever the
	// token store write fails persistently: the node lands on disk while the
	// grant stays unconsumed, so the same install token can be replayed. If
	// the node save then fails, the consumption is rolled back and live config
	// remains untouched so the failure stays atomic and a genuine retry works.
	consumption, err := h.completeProxmoxInstallBootstrap(r.Context(), req, recordedHost, actualName)
	if err != nil {
		log.Error().
			Err(err).
			Str("type", req.Type).
			Str("host", host).
			Msg("Failed to consume Proxmox install registration grant")
		http.Error(w, "Failed to finalize Proxmox install registration authorization", http.StatusInternalServerError)
		return
	}

	if configChanged {
		if err := h.getPersistence(r.Context()).SaveNodesConfig(stagedPVE, stagedPBS, stagedPMG); err != nil {
			log.Error().Err(err).Msg("Failed to save auto-registered node")
			h.rollbackProxmoxInstallBootstrap(r.Context(), consumption)
			http.Error(w, "Failed to save configuration", http.StatusInternalServerError)
			return
		}
		// Publish staged node slices to live config ONLY after persistence
		// succeeds, synchronized under config.Mu with telemetry and other readers.
		liveCfg := h.getConfig(r.Context())
		config.Mu.Lock()
		liveCfg.PVEInstances = stagedPVE
		liveCfg.PBSInstances = stagedPBS
		liveCfg.PMGInstances = stagedPMG
		config.Mu.Unlock()
	} else {
		log.Debug().
			Str("host", host).
			Str("type", req.Type).
			Msg("Auto-register resulted in no persisted-config change; skipping SaveNodesConfig and monitor reload")
	}

	h.markAutoRegistered(req.Type, actualName)

	h.notifyAutoRegistrationSuccess(r.Context(), req, host, actualName, fullTokenID, created)

	// Reload monitor only when the persisted state actually changed. A full
	// reload stops the multi-tenant monitor and rebuilds it from scratch,
	// which momentarily empties the WebSocket-visible resource store; for
	// no-op re-registrations there is nothing for the monitor to pick up.
	// Start it after the notification above has read this organization's
	// monitor: a scoped reload withdraws that monitor while recreating it.
	if configChanged {
		h.reloadAfterAutoRegister(r.Context(), created)
	}

	response := buildCanonicalAutoRegisterResponse(req, host, actualName, fullTokenID, tokenValue)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)

}

func (h *ConfigHandlers) HandleCanonicalAutoRegister(w http.ResponseWriter, r *http.Request, req *AutoRegisterRequest, clientIP string) {
	h.handleCanonicalAutoRegister(w, r, req, clientIP)
}

// SSHKeyPair holds the sensors SSH public key for temperature monitoring.
type SSHKeyPair struct {
	SensorsPublicKey string
}

// getOrGenerateSSHKeys returns the SSH public key for temperature monitoring
// If keys don't exist, they are generated automatically
// SECURITY: Blocks key generation when running in containers unless dev mode override is enabled
func (h *ConfigHandlers) getOrGenerateSSHKeys() SSHKeyPair {
	// CRITICAL SECURITY CHECK: Never generate SSH keys in containers (unless dev mode)
	// Container compromise = SSH key compromise = root access to Proxmox
	devModeAllowSSH := os.Getenv("PULSE_DEV_ALLOW_CONTAINER_SSH") == "true"
	isContainer := os.Getenv("PULSE_DOCKER") == "true" || system.InContainer()

	if isContainer && !devModeAllowSSH {
		log.Error().Msg("SECURITY BLOCK: SSH key generation disabled in containerized deployments")
		log.Error().Msg("This setup refusal does not disable legacy SSH collection with an existing key")
		log.Error().Msg("See: " + "/docs/SECURITY.md#critical-security-notice-for-container-deployments")
		log.Error().Msg("To test SSH keys in dev/lab only: PULSE_DEV_ALLOW_CONTAINER_SSH=true (NEVER in production!)")
		return SSHKeyPair{}
	}

	if devModeAllowSSH && isContainer {
		log.Warn().Msg("⚠️  DEV MODE: SSH key generation ENABLED in container - FOR TESTING ONLY")
		log.Warn().Msg("⚠️  This grants root SSH access from container - NEVER use in production!")
	}

	homeDir, err := os.UserHomeDir()
	if err != nil {
		log.Warn().Err(err).Msg("Could not determine home directory for SSH keys")
		return SSHKeyPair{}
	}

	sshDir := filepath.Join(homeDir, ".ssh")

	// Generate/load sensors key (for temperature collection)
	sensorsPrivPath := filepath.Join(sshDir, "id_ed25519_sensors")
	sensorsPubPath := filepath.Join(sshDir, "id_ed25519_sensors.pub")
	sensorsKey := h.generateOrLoadSSHKey(sshDir, sensorsPrivPath, sensorsPubPath, "sensors")

	return SSHKeyPair{
		SensorsPublicKey: sensorsKey,
	}
}

func (h *ConfigHandlers) GetOrGenerateSSHKeys() SSHKeyPair { return h.getOrGenerateSSHKeys() }

// generateOrLoadSSHKey generates or loads a single SSH keypair
func (h *ConfigHandlers) generateOrLoadSSHKey(sshDir, privateKeyPath, publicKeyPath, keyType string) string {
	// Check if public key already exists
	if pubKeyBytes, err := os.ReadFile(publicKeyPath); err == nil {
		publicKey := strings.TrimSpace(string(pubKeyBytes))
		log.Info().Str("keyPath", publicKeyPath).Str("type", keyType).Msg("Using existing SSH public key")
		return publicKey
	}

	// Key doesn't exist - generate one
	log.Info().Str("sshDir", sshDir).Str("type", keyType).Msg("Generating new SSH keypair for temperature monitoring")

	// Create .ssh directory if it doesn't exist
	if err := os.MkdirAll(sshDir, 0700); err != nil {
		log.Error().Err(err).Str("sshDir", sshDir).Msg("Failed to create .ssh directory")
		return ""
	}

	// Generate Ed25519 key pair (more secure and faster than RSA)
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		log.Error().Err(err).Msg("Failed to generate Ed25519 key")
		return ""
	}

	// Save private key in OpenSSH format
	privateKeyFile, err := os.OpenFile(privateKeyPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		log.Error().Err(err).Str("path", privateKeyPath).Msg("Failed to create private key file")
		return ""
	}
	defer privateKeyFile.Close()

	// Marshal Ed25519 private key to OpenSSH format
	privKeyBytes, err := ssh.MarshalPrivateKey(privateKey, "")
	if err != nil {
		log.Error().Err(err).Msg("Failed to marshal private key")
		return ""
	}
	if err := pem.Encode(privateKeyFile, privKeyBytes); err != nil {
		log.Error().Err(err).Msg("Failed to write private key")
		return ""
	}

	// Generate public key in OpenSSH format
	sshPublicKey, err := ssh.NewPublicKey(publicKey)
	if err != nil {
		log.Error().Err(err).Msg("Failed to generate public key")
		return ""
	}

	publicKeyBytes := ssh.MarshalAuthorizedKey(sshPublicKey)
	publicKeyString := strings.TrimSpace(string(publicKeyBytes))

	// Save public key
	if err := os.WriteFile(publicKeyPath, publicKeyBytes, 0644); err != nil {
		log.Error().Err(err).Str("path", publicKeyPath).Msg("Failed to write public key")
		return ""
	}

	log.Info().
		Str("privateKey", privateKeyPath).
		Str("publicKey", publicKeyPath).
		Msg("Successfully generated SSH keypair")

	return publicKeyString
}

// Reported agent IDs are far shorter. This only bounds what a token stores.
const maxRepairAgentIDLength = 256

// AgentInstallCommandRequest represents a request for an agent install command
type AgentInstallCommandRequest struct {
	Type           string `json:"type"` // "pve", "pbs", or "host"
	EnableCommands bool   `json:"enableCommands,omitempty"`
	// BackupsFromPBS (pve only) keeps the agent-created token read-only on
	// storage because a PBS connection already supplies backup state.
	BackupsFromPBS bool   `json:"backupsFromPBS,omitempty"`
	Insecure       bool   `json:"insecure,omitempty"`
	AgentURL       string `json:"agentUrl,omitempty"` // optional Agent->Pulse URL override
	Name           string `json:"name,omitempty"`     // optional token name (host installs)
	// RepairAgentID (host only) names the enrolled agent this token repairs.
	// Only that agent's record can continue under the token.
	RepairAgentID string `json:"repairAgentId,omitempty"`
}

func normalizeAgentInstallBaseURLOverride(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] <= 0x20 || trimmed[i] == 0x7f {
			return "", errors.New("Invalid agentUrl: must be an http:// or https:// URL without spaces or control characters")
		}
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed == nil {
		return "", errors.New("Invalid agentUrl: must be a valid http:// or https:// URL")
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", errors.New("Invalid agentUrl: scheme must be http or https")
	}
	if parsed.Hostname() == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("Invalid agentUrl: must include a host and omit credentials, query parameters, and fragments")
	}
	parsed.Scheme = scheme
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	parsed.RawPath = strings.TrimRight(parsed.RawPath, "/")
	return strings.TrimRight(parsed.String(), "/"), nil
}

// AgentInstallCommandResponse contains the generated install command
type AgentInstallCommandResponse struct {
	Command string       `json:"command"`
	Token   string       `json:"token"`
	Record  *apiTokenDTO `json:"record,omitempty"`
}

// HandleAgentInstallCommand generates an API token and install command for agent-based Proxmox setup
func (h *ConfigHandlers) handleAgentInstallCommand(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req AgentInstallCommandRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	// The route admits an API token on settings:write, which covers the
	// reporting scopes of the token minted here. Command execution is a
	// further grant: a token cannot hand out agent:exec unless it holds that
	// scope itself. Sessions carry no scopes and pass.
	if req.EnableCommands && !apihttp.EnsureScope(w, r, config.ScopeAgentExec) {
		return
	}

	if req.BackupsFromPBS && !strings.EqualFold(strings.TrimSpace(req.Type), "pve") {
		http.Error(w, "backupsFromPBS is only supported for type 'pve'", http.StatusBadRequest)
		return
	}

	req.RepairAgentID = strings.TrimSpace(req.RepairAgentID)
	isHost := strings.EqualFold(strings.TrimSpace(req.Type), agentInstallTypeHost)
	if req.RepairAgentID != "" && (!isHost || len(req.RepairAgentID) > maxRepairAgentIDLength) {
		http.Error(w, "repairAgentId must be an agent ID, and is only supported for type 'host'", http.StatusBadRequest)
		return
	}

	if isHost {
		h.handleHostAgentInstallToken(w, r, req)
		return
	}

	installType, err := normalizeProxmoxInstallType(req.Type)
	if err != nil {
		// This endpoint also takes "host" (handled above), so name it: the
		// Proxmox-only wording sent scripted installs looking elsewhere.
		http.Error(w, "Type must be 'host', 'pve' or 'pbs'", http.StatusBadRequest)
		return
	}

	cfg := h.getConfig(r.Context())
	persistence := h.getPersistence(r.Context())
	baseURL, err := normalizeAgentInstallBaseURLOverride(req.AgentURL)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if baseURL == "" {
		baseURL = h.resolveConfigAgentInstallBaseURL(r, cfg)
	}
	if baseURL == "" {
		writeConfigAgentInstallBaseURLUnavailable(w)
		return
	}

	rawToken := ""
	if h.authConfiguredForAgentLifecycle(cfg) {
		tokenName := fmt.Sprintf("proxmox-agent-%s-%d", installType, time.Now().Unix())
		rawToken, _, err = h.issueAgentInstallTokenForRequest(r.Context(), cfg, persistence, issueAgentInstallTokenOptions{
			TokenName:   tokenName,
			OwnerUserID: h.apiTokenOwnerUserIDForRequest(cfg, r),
			Scopes:      proxmoxAgentInstallScopes(req.EnableCommands),
			Metadata: map[string]string{
				"install_type":                     installType,
				"issued_via":                       "config_agent_install_command",
				agentInstallCommandPolicyIntentKey: agentInstallCommandPolicyIntent(req.EnableCommands),
			},
		})
		if err != nil {
			switch {
			case errors.Is(err, errAgentInstallTokenGeneration):
				log.Error().Err(err).Msg("Failed to generate API token for agent install")
				http.Error(w, "Failed to generate API token", http.StatusInternalServerError)
			case errors.Is(err, errAgentInstallTokenRecord):
				log.Error().Err(err).Str("token_name", tokenName).Msg("Failed to construct API token record")
				http.Error(w, "Failed to generate token", http.StatusInternalServerError)
			case errors.Is(err, errAgentInstallTokenPersist):
				log.Error().Err(err).Msg("Failed to persist API tokens after creation")
				http.Error(w, "Failed to save token", http.StatusInternalServerError)
			default:
				log.Error().Err(err).Msg("Failed to create API token for agent install")
				http.Error(w, "Failed to generate API token", http.StatusInternalServerError)
			}
			return
		}
	}

	command := buildProxmoxAgentInstallCommand(agentInstallCommandOptions{
		BaseURL:            baseURL,
		Token:              rawToken,
		InstallType:        installType,
		IncludeInstallType: true,
		EnableCommands:     req.EnableCommands,
		BackupsFromPBS:     req.BackupsFromPBS,
		Insecure:           req.Insecure,
	})

	log.Info().
		Str("type", installType).
		Bool("token_issued", rawToken != "").
		Bool("enable_commands", req.EnableCommands).
		Bool("insecure", req.Insecure).
		Msg("Generated agent install command")

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(AgentInstallCommandResponse{
		Command: command,
		Token:   rawToken,
	})
}

// handleHostAgentInstallToken mints an install token for the generic unified
// host agent flow (Settings > Infrastructure > Add Pulse Agent). The exec
// scope must be decided here at mint time, because scopes cannot be upgraded
// on an existing token; the frontend regenerates the token when the operator
// toggles command execution. The install_type metadata makes the token
// eligible for first-use binding in canBindAgentInstallExecToken, without
// which the command channel rejects it even with the scope present (#1586).
func (h *ConfigHandlers) handleHostAgentInstallToken(w http.ResponseWriter, r *http.Request, req AgentInstallCommandRequest) {
	cfg := h.getConfig(r.Context())
	persistence := h.getPersistence(r.Context())

	if !h.authConfiguredForAgentLifecycle(cfg) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(AgentInstallCommandResponse{})
		return
	}

	tokenName := strings.TrimSpace(req.Name)
	if tokenName == "" {
		tokenName = fmt.Sprintf("host-agent-%d", time.Now().Unix())
	}
	metadata := map[string]string{
		"install_type":                     agentInstallTypeHost,
		"issued_via":                       agentInstallIssuedViaConfig,
		agentInstallCommandPolicyIntentKey: agentInstallCommandPolicyIntent(req.EnableCommands),
	}
	if req.RepairAgentID != "" {
		metadata[agenttokens.RepairAgentIDMetadataKey] = req.RepairAgentID
	}
	rawToken, record, err := h.issueAgentInstallTokenForRequest(r.Context(), cfg, persistence, issueAgentInstallTokenOptions{
		TokenName:   tokenName,
		OwnerUserID: h.apiTokenOwnerUserIDForRequest(cfg, r),
		Scopes:      hostAgentInstallScopes(req.EnableCommands),
		Metadata:    metadata,
	})
	if err != nil {
		log.Error().Err(err).Str("token_name", tokenName).Msg("Failed to create host agent install token")
		http.Error(w, "Failed to generate API token", http.StatusInternalServerError)
		return
	}

	log.Info().
		Str("type", agentInstallTypeHost).
		Bool("enable_commands", req.EnableCommands).
		Msg("Generated host agent install token")

	dto := toAPITokenDTO(*record)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(AgentInstallCommandResponse{
		Token:  rawToken,
		Record: &dto,
	})
}
