// patrol_intelligence.go provides pre-patrol guest intelligence gathering:
// network reachability via host agents.
package ai

import (
	"context"
	"fmt"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	aitools "github.com/rcourtman/pulse-go-rewrite/internal/ai/tools"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rs/zerolog/log"
)

// GuestProber checks reachability of guest IPs via connected host agents.
type GuestProber interface {
	// GetConnectedAgents lists the agents a probe could run through. Which one runs
	// it is routing's call, because a hostname does not name one machine.
	GetConnectedAgents() []agentexec.ConnectedAgent
	// PingGuests pings a list of IPs from a specific agent and returns results.
	PingGuests(ctx context.Context, agentID string, ips []string) (map[string]PingResult, error)
}

// PingResult holds the result of a reachability check for a single IP.
type PingResult struct {
	Reachable bool
}

// GuestIntelligence enriches a single guest with reachability data.
type GuestIntelligence struct {
	Name      string // Human-readable guest name (e.g. "db-server")
	GuestType string // "vm" or "system-container"
	Reachable *bool  // nil = not checked (no agent/no IP), true/false = checked
}

// patrolGuestNode names the node a guest runs on. Node names repeat across
// connections, and a guest's address means nothing from another machine's network.
type patrolGuestNode struct {
	instance string
	name     string
}

// guestIPInfo pairs a guest ID with one of its IP addresses for reachability probing.
type guestIPInfo struct {
	guestID    string
	resourceID string
	ip         string
}

type guestProbeBatchResult struct {
	guests  []guestIPInfo
	results map[string]PingResult
	err     error
}

// gatherGuestIntelligence builds a map of guest intelligence keyed by guest ID
// (e.g. "qemu/100" or "lxc/101") and probes reachability via host agents. The entire operation is best-effort
// and capped at 5 seconds — errors are logged but never block patrol.
//
// Requires ReadState to be wired — returns an empty map if it is not.
func (p *PatrolService) gatherGuestIntelligence(ctx context.Context) map[string]*GuestIntelligence {
	return p.gatherGuestIntelligenceForScope(ctx, patrolRuntimeState{}, nil)
}

// gatherGuestIntelligenceForScope builds guest reachability intelligence limited
// to the canonical effective scope when scope restricts the run. Whole-estate
// runs (scope == nil) keep full fleet coverage.
func (p *PatrolService) gatherGuestIntelligenceForScope(ctx context.Context, snap patrolRuntimeState, scope *PatrolScope) map[string]*GuestIntelligence {
	intel := make(map[string]*GuestIntelligence)

	// ReadState is required — return empty if not wired.
	p.mu.RLock()
	rs := p.readState
	p.mu.RUnlock()

	if rs == nil {
		log.Warn().Msg("AI Patrol: ReadState not wired, skipping guest intelligence gathering")
		return intel
	}

	var allowedGuestIDs map[string]bool
	if scope != nil && (len(scope.ResourceIDs) > 0 || len(scope.ResourceTypes) > 0 || scope.AlertIdentifier != "" || scope.FindingID != "") {
		allowedGuestIDs = make(map[string]bool)
		for id := range p.buildScopedSetForRuntime(scope, snap) {
			allowedGuestIDs[id] = true
		}
		for _, id := range patrolRuntimeResourceIDs(snap) {
			allowedGuestIDs[id] = true
		}
	}

	// Build a GuestIntelligence entry for every in-scope guest.
	// Also collect running guests with IPs grouped by node for reachability probing.
	nodeGuests := make(map[patrolGuestNode][]guestIPInfo) // node -> guests with IPs

	gatherGuestsFromReadState(rs, allowedGuestIDs, intel, nodeGuests)

	// Reachability probing via host agents
	p.mu.RLock()
	prober := p.guestProber
	p.mu.RUnlock()

	if prober == nil || len(nodeGuests) == 0 {
		return intel
	}

	type probeJob struct {
		node    patrolGuestNode
		agentID string
		ips     []string
		guests  []guestIPInfo
	}

	agents := prober.GetConnectedAgents()
	jobs := make([]probeJob, 0, len(nodeGuests))
	for node, guests := range nodeGuests {
		agent, ok := aitools.ConnectedAgentForGuestNode(rs, guests[0].resourceID, node.instance, node.name, agents)
		if !ok {
			continue
		}

		// Collect unique IPs for this node
		ips := make([]string, 0, len(guests))
		ipSeen := make(map[string]bool)
		for _, g := range guests {
			if !ipSeen[g.ip] {
				ips = append(ips, g.ip)
				ipSeen[g.ip] = true
			}
		}

		jobs = append(jobs, probeJob{
			node:    node,
			agentID: agent.AgentID,
			ips:     ips,
			guests:  guests,
		})
	}

	if len(jobs) == 0 {
		return intel
	}

	// Workers never mutate intel directly. They send immutable results over a
	// buffered channel sized to len(jobs) so late workers never race with the
	// returned map or block after ctx cancellation.
	resultCh := make(chan guestProbeBatchResult, len(jobs))
	for _, job := range jobs {
		go func(job probeJob) {
			results, err := prober.PingGuests(ctx, job.agentID, job.ips)
			if err != nil {
				log.Warn().Err(err).Str("node", job.node.name).Str("instance", job.node.instance).Msg("AI Patrol: Guest ping probe failed")
			}
			resultCh <- guestProbeBatchResult{
				guests:  job.guests,
				results: results,
				err:     err,
			}
		}(job)
	}

	completed := 0
	for completed < len(jobs) {
		select {
		case batch := <-resultCh:
			completed++
			if batch.err != nil {
				continue
			}
			for _, g := range batch.guests {
				if result, ok := batch.results[g.ip]; ok {
					gi := intel[g.guestID]
					if gi != nil {
						// A guest with multiple IPs is reachable if ANY IP responds.
						// Never overwrite reachable=true with false from a different IP.
						if gi.Reachable != nil && *gi.Reachable {
							continue
						}
						reachable := result.Reachable
						gi.Reachable = &reachable
					}
				}
			}
		case <-ctx.Done():
			log.Warn().Msg("AI Patrol: Guest reachability probing timed out")
			completed = len(jobs)
		}
	}

	probed := 0
	for _, gi := range intel {
		if gi.Reachable != nil {
			probed++
		}
	}
	if probed > 0 {
		log.Debug().
			Int("probed", probed).
			Int("total_guests", len(intel)).
			Msg("AI Patrol: Guest reachability probing complete")
	}

	return intel
}

// patrolGuestView is the read-state view method subset patrol intelligence
// consumes from VMs and system containers.
type patrolGuestView interface {
	Template() bool
	Name() string
	VMID() int
	Node() string
	Instance() string
	SourceID() string
	ID() string
	Status() unifiedresources.ResourceStatus
	IPAddresses() []string
}

// gatherGuestsFromReadState iterates VMs and Containers via ReadState typed views.
// Keys are SourceID() (the legacy guest ID like "qemu/100") for compatibility with
// downstream consumers (scope matching, triage, finding dedup). Status checks use
// StatusOnline because the registry normalizes "running" → "online".
func gatherGuestsFromReadState(
	rs unifiedresources.ReadState,
	allowedGuestIDs map[string]bool,
	intel map[string]*GuestIntelligence,
	nodeGuests map[patrolGuestNode][]guestIPInfo,
) {
	gatherGuestIntelligenceFromViews(rs.VMs(), "vm", allowedGuestIDs, intel, nodeGuests)
	gatherGuestIntelligenceFromViews(rs.Containers(), "system-container", allowedGuestIDs, intel, nodeGuests)
}

func guestMatchesAllowedScope(g patrolGuestView, sourceID string, allowedGuestIDs map[string]bool) bool {
	if allowedGuestIDs == nil {
		return true
	}
	if allowedGuestIDs[sourceID] || (g.ID() != "" && allowedGuestIDs[g.ID()]) {
		return true
	}
	if g.VMID() > 0 && allowedGuestIDs[fmt.Sprintf("%d", g.VMID())] {
		return true
	}
	return false
}

// gatherGuestIntelligenceFromViews collects per-guest intelligence for one
// guest family (VMs or system containers).
func gatherGuestIntelligenceFromViews[V patrolGuestView](
	guests []V,
	guestType string,
	allowedGuestIDs map[string]bool,
	intel map[string]*GuestIntelligence,
	nodeGuests map[patrolGuestNode][]guestIPInfo,
) {
	for _, g := range guests {
		if g.Template() {
			continue
		}

		// Use SourceID (legacy guest ID like "qemu/100") as the map key
		// to stay compatible with downstream consumers. Fall back to
		// unified ID() if SourceID is empty (defensive).
		sourceID := g.SourceID()
		if sourceID == "" {
			sourceID = g.ID()
		}
		if !guestMatchesAllowedScope(g, sourceID, allowedGuestIDs) {
			continue
		}

		gi := &GuestIntelligence{
			Name:      g.Name(),
			GuestType: guestType,
		}
		intel[sourceID] = gi

		if g.Status() == unifiedresources.StatusOnline && len(g.IPAddresses()) > 0 {
			node := patrolGuestNode{instance: g.Instance(), name: g.Node()}
			for _, ip := range g.IPAddresses() {
				nodeGuests[node] = append(nodeGuests[node], guestIPInfo{
					guestID:    sourceID,
					resourceID: g.ID(),
					ip:         ip,
				})
			}
		}
	}
}

// formatReachable returns the display string for the Reachable column.
func formatReachable(r *bool) string {
	if r == nil {
		return "-"
	}
	if *r {
		return "yes"
	}
	return "NO"
}

// reachableFromIntel extracts the Reachable pointer from a GuestIntelligence entry.
// Returns nil if the entry is nil (no intelligence available).
func reachableFromIntel(gi *GuestIntelligence) *bool {
	if gi == nil {
		return nil
	}
	return gi.Reachable
}

// serviceHealthIssue represents a running guest that is unreachable.
type serviceHealthIssue struct {
	name    string
	service string
	node    string
}

// buildServiceHealthIssues returns a markdown section listing the given issues.
// Returns empty string if no issues.
func buildServiceHealthIssues(issues []serviceHealthIssue) string {
	if len(issues) == 0 {
		return ""
	}

	result := "# Service Health Issues\n"
	for _, iss := range issues {
		result += fmt.Sprintf("- %s (%s on %s): Running but UNREACHABLE\n", iss.name, iss.service, iss.node)
	}
	result += "\n"
	return result
}
