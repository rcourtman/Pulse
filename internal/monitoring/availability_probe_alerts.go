package monitoring

import (
	"sort"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

type availabilityProbeAlertAccumulator struct {
	targetIDs      []string
	staleTargetIDs []string
	hasFreshResult bool
}

// syncAvailabilityProbeAlerts projects target-level reporting state into one
// stable alert lifecycle per agent. Host heartbeat loss remains owned by the
// existing host-offline alert; this lifecycle covers a never-started probe or
// availability results that stall while the host path is otherwise alive.
func (m *Monitor) syncAvailabilityProbeAlerts(
	targets []config.AvailabilityTarget,
	statuses map[string]AvailabilityProbeStatus,
	now time.Time,
) {
	if m == nil || m.alertManager == nil {
		return
	}

	byAgent := make(map[string]*availabilityProbeAlertAccumulator)
	for _, target := range targets {
		if !target.Enabled {
			continue
		}
		agentID := m.effectiveProbeAgentID(target)
		if agentID == "" {
			continue
		}
		accumulator := byAgent[agentID]
		if accumulator == nil {
			accumulator = &availabilityProbeAlertAccumulator{}
			byAgent[agentID] = accumulator
		}
		accumulator.targetIDs = append(accumulator.targetIDs, target.ID)

		status := statuses[target.ID]
		switch {
		case availabilityProbeStatusIsStale(status):
			accumulator.staleTargetIDs = append(accumulator.staleTargetIDs, target.ID)
		case !status.LastChecked.IsZero() && strings.TrimSpace(status.ProbeAgentID) == agentID:
			accumulator.hasFreshResult = true
		}
	}

	agentIDs := make([]string, 0, len(byAgent))
	for agentID := range byAgent {
		agentIDs = append(agentIDs, agentID)
	}
	sort.Strings(agentIDs)

	heartbeats := m.availabilityProbeHeartbeats(agentIDs)
	snapshots := make([]alerts.ExternalProbeSnapshot, 0, len(agentIDs))
	for _, agentID := range agentIDs {
		accumulator := byAgent[agentID]
		heartbeat, hostKnown := heartbeats[agentID]
		window := hostAgentHealthWindow(heartbeat.IntervalSeconds)
		hostHealthy := !heartbeat.LastSeen.IsZero() && now.Sub(heartbeat.LastSeen) <= window
		state := alerts.ExternalProbeStateGrace
		switch {
		case hostKnown && !hostHealthy && heartbeat.LastSeen.Before(m.startTime) && now.Sub(m.startTime) <= window:
			// Pulse was down, so the machine's silence is not its own yet.
		case hostKnown && !hostHealthy:
			state = alerts.ExternalProbeStateHostOffline
		case len(accumulator.staleTargetIDs) > 0:
			state = alerts.ExternalProbeStateUnavailable
		case accumulator.hasFreshResult:
			state = alerts.ExternalProbeStateHealthy
		}
		snapshots = append(snapshots, alerts.ExternalProbeSnapshot{
			AgentID:        agentID,
			Name:           availabilityProbeHostDisplayName(agentID, heartbeat),
			State:          state,
			TargetIDs:      accumulator.targetIDs,
			StaleTargetIDs: accumulator.staleTargetIDs,
		})
	}
	m.alertManager.SyncExternalProbes(snapshots)
}

func (m *Monitor) availabilityProbeHeartbeats(agentIDs []string) map[string]models.HostAgentHeartbeat {
	if len(agentIDs) == 0 {
		return nil
	}
	var heartbeats map[string]models.HostAgentHeartbeat
	if m.state != nil {
		heartbeats = m.state.HostAgentHeartbeats()
	} else {
		heartbeats = make(map[string]models.HostAgentHeartbeat)
	}
	for _, agentID := range agentIDs {
		if _, known := heartbeats[agentID]; known {
			continue
		}
		// Read saved-only hosts at most once, and only when one is needed.
		// A live entry (even with an expired heartbeat) keeps precedence.
		for _, entry := range m.recentStandaloneHostContinuityEntries() {
			id := strings.TrimSpace(entry.HostID)
			if _, known := heartbeats[id]; id == "" || known {
				continue
			}
			heartbeats[id] = models.HostAgentHeartbeat{
				Hostname: entry.Hostname, DisplayName: entry.DisplayName,
				LastSeen: entry.LastSeen, IntervalSeconds: entry.IntervalSeconds,
			}
		}
		break
	}
	return heartbeats
}

func availabilityProbeHostDisplayName(agentID string, host models.HostAgentHeartbeat) string {
	if name := strings.TrimSpace(host.DisplayName); name != "" {
		return name
	}
	if name := strings.TrimSpace(host.Hostname); name != "" {
		return name
	}
	return agentID
}

// HasExternalProbeAssignments allows notification routing to recognize the
// canonical host-offline alert for an agent that currently owns enabled Pro
// availability checks.
func (m *Monitor) HasExternalProbeAssignments(agentID string) bool {
	agentID = strings.TrimSpace(agentID)
	if m == nil || agentID == "" {
		return false
	}
	for _, target := range m.availabilityTargets() {
		if target.Enabled && m.effectiveProbeAgentID(target) == agentID {
			return true
		}
	}
	return false
}
