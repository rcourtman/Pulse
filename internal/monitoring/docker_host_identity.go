package monitoring

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/rcourtman/pulse-go-rewrite/internal/api/agentbinding"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

// tokenHintFromRecord returns a redacted token hint for display purposes.
func tokenHintFromRecord(record *config.APITokenRecord) string {
	if record == nil {
		return ""
	}
	switch {
	case record.Prefix != "" && record.Suffix != "":
		return fmt.Sprintf("%s…%s", record.Prefix, record.Suffix)
	case record.Prefix != "":
		return record.Prefix + "…"
	case record.Suffix != "":
		return "…" + record.Suffix
	default:
		return ""
	}
}

// resolveDockerHostIdentifier determines a unique identifier for a Docker host
// based on its report and existing hosts. Returns the identifier, fallback identifiers,
// the existing host (if matched), and whether a match was found. machineRevisit
// (optional) reports whether folding the report's machine ID into a candidate
// identity would alternate back to a machine already seen behind it; see
// findMatchingDockerHost.
func resolveDockerHostIdentifier(report agentsdocker.Report, tokenRecord *config.APITokenRecord, hosts []*unifiedresources.DockerHostView, machineRevisit func(identifier, machineID string) bool) (string, []string, *unifiedresources.DockerHostView, bool) {
	base := strings.TrimSpace(report.AgentKey())
	fallbacks := uniqueNonEmptyStrings(
		base,
		strings.TrimSpace(report.Agent.ID),
		strings.TrimSpace(report.Host.MachineID),
		strings.TrimSpace(report.Host.Hostname),
	)

	if existing, ok := findMatchingDockerHost(hosts, report, tokenRecord, machineRevisit); ok {
		return dockerHostStableID(existing), fallbacks, existing, true
	}

	identifier := base
	if identifier == "" {
		identifier = strings.TrimSpace(report.Host.MachineID)
	}
	if identifier == "" {
		identifier = strings.TrimSpace(report.Host.Hostname)
	}
	if identifier == "" {
		identifier = strings.TrimSpace(report.Agent.ID)
	}
	if identifier == "" {
		identifier = fallbackDockerHostID(report, tokenRecord)
	}
	if identifier == "" {
		identifier = "docker-host"
	}

	if dockerHostIDExists(identifier, hosts) {
		identifier = generateDockerHostIdentifier(identifier, report, tokenRecord, hosts)
	}

	return identifier, fallbacks, nil, false
}

// findMatchingDockerHost searches for an existing host that matches the report.
//
// The hostname-based fallbacks deliberately fold a report whose machine ID
// disagrees with the candidate record: containerized agents regenerate
// /etc/machine-id on recreation and must keep their identity. But two live
// machines reusing one short hostname and one shared install token also land
// in those fallbacks, and folding them collapses two sites into one
// flip-flopping record (the Docker analog of #1753). machineRevisit is the
// discriminator: a recreated container transitions to its new machine ID
// exactly once, while two live machines alternate, so a report whose machine
// ID *returns* to a value already seen behind the candidate identity is proof
// of a second machine and must not be folded.
//
// A report from the LXC probe never reaches those fallbacks. It carries no token
// or machine ID, and its hostname is only what the guest calls itself, which any
// number of guests can share. Its agent ID names the guest, so that alone finds
// its row. No probe report carries a token, so one that does is an ordinary agent.
func findMatchingDockerHost(hosts []*unifiedresources.DockerHostView, report agentsdocker.Report, tokenRecord *config.APITokenRecord, machineRevisit func(identifier, machineID string) bool) (*unifiedresources.DockerHostView, bool) {
	agentID := strings.TrimSpace(report.Agent.ID)
	tokenID := ""
	if tokenRecord != nil {
		tokenID = strings.TrimSpace(tokenRecord.ID)
	}
	machineID := strings.TrimSpace(report.Host.MachineID)
	hostname := strings.TrimSpace(report.Host.Hostname)

	if agentID != "" {
		var separate *unifiedresources.DockerHostView
		for _, host := range hosts {
			if host == nil || strings.TrimSpace(host.AgentID()) != agentID {
				continue
			}

			existingToken := strings.TrimSpace(host.TokenID())
			if tokenID == "" || existingToken == tokenID {
				if dockerHostIdentityConflicts(host, report) {
					continue
				}
				// A leftover separate record must not win over the plain one.
				if !isSeparateDockerHostID(dockerHostStableID(host)) {
					return host, true
				}
				if separate == nil {
					separate = host
				}
			}
		}
		if separate != nil {
			return separate, true
		}
	}

	if tokenID == "" && unifiedresources.IsProxmoxLXCDockerHostID(agentID) {
		return findDockerHostOfProbedGuest(hosts, agentID)
	}

	if machineID != "" && hostname != "" {
		for _, host := range hosts {
			if host == nil {
				continue
			}
			if strings.TrimSpace(host.MachineID()) == machineID &&
				unifiedresources.HostnamesEquivalent(host.Hostname(), hostname) {
				if tokenID == "" || strings.TrimSpace(host.TokenID()) == tokenID {
					return host, true
				}
			}
		}
	}

	// Fallback: match by Hostname and Token only (when MachineID is missing)
	// This fixes issues where containerized agents without persistent machine-id
	// reconnect with the same token but are treated as new agents.
	if hostname != "" && tokenID != "" {
		for _, host := range hosts {
			if host == nil {
				continue
			}
			if unifiedresources.HostnamesEquivalent(host.Hostname(), hostname) &&
				strings.TrimSpace(host.TokenID()) == tokenID {
				if dockerHostMachineIDRevisits(host, agentID, machineID, machineRevisit) {
					continue
				}
				return host, true
			}
		}
	}

	if machineID != "" && tokenID == "" {
		for _, host := range hosts {
			if host == nil {
				continue
			}
			if strings.TrimSpace(host.MachineID()) == machineID && strings.TrimSpace(host.TokenID()) == "" {
				return host, true
			}
		}
	}

	if hostname != "" && tokenID == "" {
		for _, host := range hosts {
			if host == nil {
				continue
			}
			if unifiedresources.HostnamesEquivalent(host.Hostname(), hostname) &&
				strings.TrimSpace(host.TokenID()) == "" {
				// A probed guest's row is that guest's alone.
				if unifiedresources.IsProxmoxLXCDockerHostID(host.AgentID()) {
					continue
				}
				if dockerHostMachineIDRevisits(host, agentID, machineID, machineRevisit) {
					continue
				}
				return host, true
			}
		}
	}

	return nil, false
}

// findDockerHostOfProbedGuest finds a probed guest's row after a rename or a node
// move. A guest's ID carries its node, but a live migration does not make it
// another guest: a VMID is unique within a connection. The row keeps its ID, and
// everything keyed on that ID stays with the guest.
func findDockerHostOfProbedGuest(hosts []*unifiedresources.DockerHostView, agentID string) (*unifiedresources.DockerHostView, bool) {
	for _, host := range hosts {
		// A row holding a token came from an agent, whatever ID it chose.
		if host == nil || strings.TrimSpace(host.TokenID()) != "" {
			continue
		}
		if sameProbedDockerGuest(host.AgentID(), agentID) {
			return host, true
		}
	}
	return nil, false
}

// sameProbedDockerGuest reports whether two LXC probe agent IDs name one guest:
// the same connection and VMID, whichever node each ID carries.
func sameProbedDockerGuest(leftID, rightID string) bool {
	leftInstance, leftVMID, leftOK := probedGuestOfDockerAgentID(leftID)
	rightInstance, rightVMID, rightOK := probedGuestOfDockerAgentID(rightID)
	return leftOK && rightOK && leftInstance == rightInstance && leftVMID == rightVMID
}

func probedGuestOfDockerAgentID(agentID string) (instance string, vmid int, ok bool) {
	sourceID, probed := strings.CutPrefix(strings.TrimSpace(agentID), proxmoxGuestDockerAgentIDPrefix)
	if !probed {
		return "", 0, false
	}
	instance, _, vmid, ok = unifiedresources.ParseProxmoxGuestSourceID(sourceID)
	return instance, vmid, ok
}

// dockerHostMachineIDRevisits reports whether folding a report with the given
// machine ID into the candidate host would return the record to a machine
// identity it has already alternated away from - two live machines behind one
// hostname, not one recreated container. See findMatchingDockerHost.
//
// A record whose stable ID is derived from the report's own machine or agent
// ID belongs to the reporting machine: the returning owner reclaims it, and
// the *other* machine is the one that splits off to its own identity. This
// keeps each site on the record its identifiers minted, so removing one
// site's record never blocks the sibling through a shared alias.
func dockerHostMachineIDRevisits(host *unifiedresources.DockerHostView, agentID, machineID string, machineRevisit func(identifier, machineID string) bool) bool {
	if machineRevisit == nil || host == nil || machineID == "" {
		return false
	}
	existingMachineID := strings.TrimSpace(host.MachineID())
	if existingMachineID == "" || existingMachineID == machineID {
		return false
	}
	stableID := dockerHostStableID(host)
	if stableID != "" && (stableID == machineID || (agentID != "" && stableID == agentID)) {
		return false
	}
	return machineRevisit(stableID, machineID)
}

// dockerHostIdentityConflicts reports whether an incoming report is clearly from
// a different physical/swarm node than the existing Docker host record, so a
// shared token+agentID reused from another node is not collapsed into one host.
func dockerHostIdentityConflicts(existing *unifiedresources.DockerHostView, report agentsdocker.Report) bool {
	if existing == nil {
		return false
	}

	existingMachineID := strings.TrimSpace(existing.MachineID())
	reportMachineID := strings.TrimSpace(report.Host.MachineID)
	if existingMachineID != "" && reportMachineID != "" && existingMachineID != reportMachineID {
		return true
	}

	existingSwarmNodeID := ""
	if sw := existing.Swarm(); sw != nil {
		existingSwarmNodeID = strings.TrimSpace(sw.NodeID)
	}
	reportSwarmNodeID := ""
	if report.Host.Swarm != nil {
		reportSwarmNodeID = strings.TrimSpace(report.Host.Swarm.NodeID)
	}
	if existingSwarmNodeID != "" && reportSwarmNodeID != "" && existingSwarmNodeID != reportSwarmNodeID {
		return true
	}

	// Without stronger stable IDs, a hostname change is ambiguous and should not
	// be treated as the same reporting host automatically.
	existingHostname := strings.TrimSpace(existing.Hostname())
	reportHostname := strings.TrimSpace(report.Host.Hostname)
	if existingMachineID == "" && reportMachineID == "" &&
		existingSwarmNodeID == "" && reportSwarmNodeID == "" &&
		existingHostname != "" && reportHostname != "" &&
		!unifiedresources.HostnamesEquivalent(existingHostname, reportHostname) {
		return true
	}

	return false
}

func dockerHostStableID(host *unifiedresources.DockerHostView) string {
	if host == nil {
		return ""
	}
	if id := strings.TrimSpace(host.HostSourceID()); id != "" {
		return id
	}
	return strings.TrimSpace(host.ID())
}

func resolveDockerTokenBindingIdentity(identifier string, report agentsdocker.Report, previous *unifiedresources.DockerHostView, hasPrevious bool) (string, []string) {
	preferred := ""
	if hasPrevious {
		preferred = dockerHostStableID(previous)
	}
	if preferred == "" {
		preferred = strings.TrimSpace(report.Agent.ID)
	}
	if preferred == "" {
		preferred = strings.TrimSpace(identifier)
	}
	if preferred == "" {
		preferred = strings.TrimSpace(report.Host.MachineID)
	}
	if preferred == "" {
		preferred = strings.TrimSpace(report.Host.Hostname)
	}

	aliases := uniqueNonEmptyStrings(
		preferred,
		identifier,
		report.Agent.ID,
		report.Host.MachineID,
		report.Host.Hostname,
	)
	if previous != nil {
		aliases = uniqueNonEmptyStrings(append(aliases,
			dockerHostStableID(previous),
			previous.AgentID(),
			previous.MachineID(),
			previous.Hostname(),
		)...)
	}

	return preferred, aliases
}

func dockerTokenBindingMatches(boundAgentID string, aliases []string) bool {
	boundAgentID = strings.TrimSpace(boundAgentID)
	if boundAgentID == "" {
		return false
	}
	for _, alias := range aliases {
		if boundAgentID == strings.TrimSpace(alias) {
			return true
		}
	}
	return false
}

// dockerHostIDExists checks if a host ID is already in use.
func dockerHostIDExists(id string, hosts []*unifiedresources.DockerHostView) bool {
	if strings.TrimSpace(id) == "" {
		return false
	}
	for _, host := range hosts {
		if dockerHostStableID(host) == id {
			return true
		}
	}
	return false
}

// generateDockerHostIdentifier creates a unique identifier by appending suffixes.
func generateDockerHostIdentifier(base string, report agentsdocker.Report, tokenRecord *config.APITokenRecord, hosts []*unifiedresources.DockerHostView) string {
	if strings.TrimSpace(base) == "" {
		base = fallbackDockerHostID(report, tokenRecord)
	}
	if strings.TrimSpace(base) == "" {
		base = "docker-host"
	}

	used := make(map[string]struct{}, len(hosts))
	for _, host := range hosts {
		if id := dockerHostStableID(host); id != "" {
			used[id] = struct{}{}
		}
	}

	suffixes := dockerHostSuffixCandidates(report, tokenRecord)
	for _, suffix := range suffixes {
		candidate := fmt.Sprintf("%s::%s", base, suffix)
		if _, exists := used[candidate]; !exists {
			return candidate
		}
	}

	seed := strings.Join(suffixes, "|")
	if strings.TrimSpace(seed) == "" {
		seed = base
	}
	sum := sha1.Sum([]byte(seed))
	hashSuffix := fmt.Sprintf("hash-%s", hex.EncodeToString(sum[:6]))
	candidate := fmt.Sprintf("%s::%s", base, hashSuffix)
	if _, exists := used[candidate]; !exists {
		return candidate
	}

	for idx := 2; ; idx++ {
		candidate = fmt.Sprintf("%s::%d", base, idx)
		if _, exists := used[candidate]; !exists {
			return candidate
		}
	}
}

// dockerHostSuffixCandidates returns candidate suffixes for generating unique IDs.
func dockerHostSuffixCandidates(report agentsdocker.Report, tokenRecord *config.APITokenRecord) []string {
	candidates := make([]string, 0, 5)

	if tokenRecord != nil {
		if sanitized := sanitizeDockerHostSuffix(tokenRecord.ID); sanitized != "" {
			candidates = append(candidates, "token-"+sanitized)
		}
	}

	if agentID := sanitizeDockerHostSuffix(report.Agent.ID); agentID != "" {
		candidates = append(candidates, "agent-"+agentID)
	}

	if machineID := sanitizeDockerHostSuffix(report.Host.MachineID); machineID != "" {
		candidates = append(candidates, "machine-"+machineID)
	}

	hostNameSanitized := sanitizeDockerHostSuffix(report.Host.Hostname)
	if hostNameSanitized != "" {
		candidates = append(candidates, "host-"+hostNameSanitized)
	}

	hostDisplay := sanitizeDockerHostSuffix(report.Host.Name)
	if hostDisplay != "" && hostDisplay != hostNameSanitized {
		candidates = append(candidates, "name-"+hostDisplay)
	}

	return uniqueNonEmptyStrings(candidates...)
}

// sanitizeDockerHostSuffix cleans a string for use as a host ID suffix.
func sanitizeDockerHostSuffix(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return ""
	}

	var builder strings.Builder
	builder.Grow(len(value))
	lastHyphen := false
	runeCount := 0

	for _, r := range value {
		if runeCount >= 48 {
			break
		}

		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			builder.WriteRune(r)
			lastHyphen = false
			runeCount++
		default:
			if !lastHyphen {
				builder.WriteRune('-')
				lastHyphen = true
				runeCount++
			}
		}
	}

	result := strings.Trim(builder.String(), "-")
	if result == "" {
		return ""
	}
	return result
}

// fallbackDockerHostID generates a hash-based ID when no better identifier exists.
func fallbackDockerHostID(report agentsdocker.Report, tokenRecord *config.APITokenRecord) string {
	seedParts := dockerHostSuffixCandidates(report, tokenRecord)
	if len(seedParts) == 0 {
		seedParts = uniqueNonEmptyStrings(
			report.Host.Hostname,
			report.Host.MachineID,
			report.Agent.ID,
		)
	}
	if len(seedParts) == 0 {
		return ""
	}
	seed := strings.Join(seedParts, "|")
	sum := sha1.Sum([]byte(seed))
	return fmt.Sprintf("docker-host-%s", hex.EncodeToString(sum[:6]))
}

// uniqueNonEmptyStrings returns unique non-empty strings in order of first appearance.
func uniqueNonEmptyStrings(values ...string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

// dockerReplacedTokenSilenceWindows is how many health windows a Docker host
// must have been silent before an agent whose token was minted while the host
// was still reporting may continue its record.
const dockerReplacedTokenSilenceWindows = 3

// dockerHostHandover is the record a reinstalled Docker agent continues under
// its new token, and the other records of the same agent that end with it.
type dockerHostHandover struct {
	hostID     string
	oldTokenID string
	dropIDs    []string
}

// dockerHostHandoverFor decides whether a reinstalled Docker agent continues an
// earlier record, so that container IDs, schedules and open alerts keep
// pointing at the same host. The agent ID, machine ID and hostname are the
// agent's own claims, so a record that still reports is never handed over
// (#1008): the agent has a separate record until then. A token minted after the
// record's last report, give or take one health window, needs one window of
// silence. Any other needs more, and must be a later installer token than the
// record's own.
func (m *Monitor) dockerHostHandoverFor(report agentsdocker.Report, tokenRecord *config.APITokenRecord, hosts []*unifiedresources.DockerHostView, now time.Time) *dockerHostHandover {
	if tokenRecord == nil || tokenRecord.CreatedAt.IsZero() {
		return nil
	}
	agentID := strings.TrimSpace(report.Agent.ID)
	machineID := strings.TrimSpace(report.Host.MachineID)
	hostname := strings.TrimSpace(report.Host.Hostname)
	tokenID := strings.TrimSpace(tokenRecord.ID)
	if agentID == "" || machineID == "" || hostname == "" || tokenID == "" {
		return nil
	}
	if report.InventoryComplete != nil && !*report.InventoryComplete {
		return nil // Status only: nothing in it tells a clone from a reinstall.
	}
	cards := dockerReportNetworkCards(report)

	var kept *unifiedresources.DockerHostView
	var ownIDs, earlierIDs []string
	others := make([]*unifiedresources.DockerHostView, 0, len(hosts))
	for _, host := range hosts {
		if host == nil {
			continue
		}
		hostID := dockerHostStableID(host)
		if strings.TrimSpace(host.AgentID()) != agentID ||
			strings.TrimSpace(host.MachineID()) != machineID ||
			!unifiedresources.HostnamesEquivalent(host.Hostname(), hostname) {
			others = append(others, host)
			continue
		}
		if strings.TrimSpace(host.TokenID()) == tokenID {
			// The agent already has a record. Only the separate one that
			// generateDockerHostIdentifier gave it can give way, and not
			// while it has a command under way.
			if !isSeparateDockerHostID(hostID) || m.dockerCommandActive(hostID) {
				return nil
			}
			// When this agent went unheard too, the silence was Pulse's.
			if now.Sub(host.LastSeen()) > dockerAgentHealthWindow(host.IntervalSeconds()) {
				return nil
			}
			ownIDs = append(ownIDs, hostID)
			continue
		}
		others = append(others, host)
		known := dockerNetworkCards(host.NetworkInterfaces())
		if otherNetworkCards(known, cards) {
			continue
		}
		if len(known) > 0 && len(cards) == 0 || host.IdentityConflict() != nil || !m.dockerHostYieldsToToken(host, tokenRecord, now) {
			return nil
		}
		earlierIDs = append(earlierIDs, hostID)
		if kept == nil || (isSeparateDockerHostID(dockerHostStableID(kept)) &&
			(!isSeparateDockerHostID(hostID) || host.LastSeen().After(kept.LastSeen()))) {
			kept = host
		}
	}
	if kept == nil {
		return m.dockerHostHandoverFromSavedOwner(report, tokenRecord, ownIDs, hosts, now)
	}

	current := models.DockerHost{ID: dockerHostStableID(kept), AgentID: agentID, MachineID: machineID, Hostname: hostname}
	if dockerTokenEnrolledElsewhere(tokenRecord, others, m.state.GetHosts(), current) {
		return nil
	}
	handover := &dockerHostHandover{hostID: current.ID, oldTokenID: strings.TrimSpace(kept.TokenID())}
	for _, id := range append(ownIDs, earlierIDs...) {
		if id != handover.hostID {
			handover.dropIDs = append(handover.dropIDs, id)
		}
	}
	return handover
}

func (m *Monitor) dockerHostYieldsToToken(host *unifiedresources.DockerHostView, tokenRecord *config.APITokenRecord, now time.Time) bool {
	window := dockerAgentHealthWindow(host.IntervalSeconds())
	silence := now.Sub(host.LastSeen())
	if !host.LastSeen().After(tokenRecord.CreatedAt.Add(window)) {
		return silence > window
	}
	if silence <= dockerReplacedTokenSilenceWindows*window || !agentbinding.IssuedByInstaller(tokenRecord) {
		return false
	}
	record, ok := m.GetDockerHost(dockerHostStableID(host))
	return ok && !record.TokenCreatedAt.IsZero() && record.TokenCreatedAt.Before(tokenRecord.CreatedAt)
}

// isSeparateDockerHostID reports whether generateDockerHostIdentifier made the
// ID because another agent already held the plain one.
func isSeparateDockerHostID(id string) bool { return strings.Contains(id, "::") }

func (m *Monitor) dockerCommandActive(hostID string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, active := m.dockerCommands[hostID]
	return active
}

// Interfaces that software creates. Clones of one VM can share their addresses.
var softwareInterfacePrefixes = []string{"virbr", "docker", "podman", "br-", "veth", "cni", "cali", "cilium", "flannel", "vxlan", "kube-", "nodelocaldns", "lxcbr", "lxdbr", "incusbr", "vmnet", "vboxnet", "ovs", "weave", "dummy", "tun", "tap"}

func dockerNetworkCards(interfaces []unifiedresources.NetworkInterface) []string {
	var cards []string
	for _, card := range interfaces {
		mac := strings.ToLower(strings.TrimSpace(card.MAC))
		name := strings.ToLower(strings.TrimSpace(card.Name))
		if mac != "" && !slices.ContainsFunc(softwareInterfacePrefixes, func(prefix string) bool { return strings.HasPrefix(name, prefix) }) {
			cards = append(cards, mac)
		}
	}
	return cards
}

// otherNetworkCards tells a cloned VM from a reinstalled agent: the clone keeps
// the agent ID, machine ID and hostname but gets new cards.
func otherNetworkCards(known, reported []string) bool {
	return len(known) > 0 && len(reported) > 0 &&
		!slices.ContainsFunc(reported, func(mac string) bool { return slices.Contains(known, mac) })
}

// dockerHostAwaitingHandover reports whether a silent host is probably one that
// was just reinstalled: the same agent reports under a later token, and
// dockerHostHandoverFor has not had time to give it this record.
func dockerHostAwaitingHandover(silent models.DockerHost, hosts []models.DockerHost, now time.Time) bool {
	window := dockerAgentHealthWindow(silent.IntervalSeconds)
	if silent.AgentID == "" || silent.MachineID == "" || now.Sub(silent.LastSeen) > (dockerReplacedTokenSilenceWindows+1)*window {
		return false
	}
	return slices.ContainsFunc(hosts, func(host models.DockerHost) bool {
		return host.ID != silent.ID && host.AgentID == silent.AgentID && host.MachineID == silent.MachineID &&
			unifiedresources.HostnamesEquivalent(host.Hostname, silent.Hostname) &&
			host.LastSeen.After(silent.LastSeen) && host.TokenCreatedAt.After(silent.TokenCreatedAt)
	})
}

func dockerReportNetworkCards(report agentsdocker.Report) []string {
	interfaces := make([]unifiedresources.NetworkInterface, 0, len(report.Host.Network))
	for _, card := range report.Host.Network {
		interfaces = append(interfaces, unifiedresources.NetworkInterface{Name: card.Name, MAC: card.MAC})
	}
	return dockerNetworkCards(interfaces)
}
