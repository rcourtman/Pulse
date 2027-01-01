package models

import (
	"strings"
	"time"
)

// AgentReportLease defines a family's grace window for missing reports.
// A report exactly at the deadline is still current.
type AgentReportLease struct {
	MinimumWindow   time.Duration
	MaximumWindow   time.Duration
	GraceMultiplier int
}

// Window applies the reporting grace multiplier and bounds. A missing
// interval uses the minimum window as the default report interval.
func (l AgentReportLease) Window(intervalSeconds int) time.Duration {
	if intervalSeconds <= 0 {
		intervalSeconds = int(l.MinimumWindow / time.Second)
	}
	window := time.Duration(intervalSeconds) * time.Second * time.Duration(l.GraceMultiplier)
	return min(max(window, l.MinimumWindow), l.MaximumWindow)
}

func (l AgentReportLease) current(now, lastSeen time.Time, intervalSeconds int) bool {
	return !lastSeen.IsZero() && now.Sub(lastSeen) <= l.Window(intervalSeconds)
}

// agentReportClockTolerance is how far ahead of the clock a report may be
// before the clock is taken to have been set back.
const agentReportClockTolerance = time.Minute

// BoundAgentReportTimes moves agent reports that lie ahead of the clock to now.
// Report times are the server's own, so its clock has been set back since.
// Without this an agent that stopped just then would count as reporting until
// the clock has caught up. One that is still there replaces the time shortly.
func (s *State) BoundAgentReportTimes(now time.Time) {
	latest := now.Add(agentReportClockTolerance)
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.Hosts {
		if s.Hosts[i].LastSeen.After(latest) {
			s.Hosts[i].LastSeen = now.UTC()
		}
	}
	for i := range s.DockerHosts {
		if s.DockerHosts[i].LastSeen.After(latest) {
			s.DockerHosts[i].LastSeen = now.UTC()
		}
	}
	for i := range s.KubernetesClusters {
		if s.KubernetesClusters[i].LastSeen.After(latest) {
			s.KubernetesClusters[i].LastSeen = now.UTC()
		}
	}
}

// DockerAgentLiveness carries connectivity evidence for one Docker host.
type DockerAgentLiveness struct {
	ID      string
	Expired *DockerHost // detached alert input; nil while the report is current
}

// DockerAgentLiveness reads reporting state without copying the inventory of a
// current host. An expired host still supplies the original alert input.
func (s *State) DockerAgentLiveness(now time.Time, lease AgentReportLease) []DockerAgentLiveness {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]DockerAgentLiveness, len(s.DockerHosts))
	for i := range s.DockerHosts {
		host := &s.DockerHosts[i]
		result[i].ID = host.ID
		if !lease.current(now, host.LastSeen, host.IntervalSeconds) {
			expired := cloneDockerHost(*host)
			result[i].Expired = &expired
		}
	}
	return result
}

// KubernetesAgentLiveness carries connectivity evidence for one cluster.
type KubernetesAgentLiveness struct {
	ID       string
	Name     string
	LastSeen time.Time
	Current  bool
	// Unwatched is set while the cluster is hidden or being uninstalled, so its
	// silence is expected.
	Unwatched bool
}

// Label is the name a cluster is shown under.
func (c *KubernetesCluster) Label() string {
	for _, name := range []string{c.CustomDisplayName, c.DisplayName, c.Name} {
		if name = strings.TrimSpace(name); name != "" {
			return name
		}
	}
	return strings.TrimSpace(c.ID)
}

// KubernetesAgentLiveness checks only cluster reports; no workload data is
// used to tell whether a cluster's agent has gone quiet.
func (s *State) KubernetesAgentLiveness(now time.Time, lease AgentReportLease) []KubernetesAgentLiveness {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]KubernetesAgentLiveness, len(s.KubernetesClusters))
	for i := range s.KubernetesClusters {
		cluster := &s.KubernetesClusters[i]
		result[i] = KubernetesAgentLiveness{
			ID:        cluster.ID,
			Name:      cluster.Label(),
			LastSeen:  cluster.LastSeen,
			Current:   lease.current(now, cluster.LastSeen, cluster.IntervalSeconds),
			Unwatched: cluster.Hidden || cluster.PendingUninstall,
		}
	}
	return result
}

// HostAgentLiveness carries connectivity evidence for one host agent.
type HostAgentLiveness struct {
	ID, Hostname, Status string
	LastSeen             time.Time
	IntervalSeconds      int
	Expired              *Host // detached fallback if the lease cannot be expired in state
}

// HostAgentHeartbeat is the name and report timing used for probe alert ownership.
type HostAgentHeartbeat struct {
	Hostname, DisplayName string
	LastSeen              time.Time
	IntervalSeconds       int
}

// HostAgentHeartbeats takes one snapshot without copying any host telemetry.
// Keep the first match in state order for IDs that differ only in whitespace.
func (s *State) HostAgentHeartbeats() map[string]HostAgentHeartbeat {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make(map[string]HostAgentHeartbeat, len(s.Hosts))
	for i := range s.Hosts {
		host := &s.Hosts[i]
		id := strings.TrimSpace(host.ID)
		if _, exists := result[id]; id == "" || exists {
			continue
		}
		result[id] = HostAgentHeartbeat{
			Hostname: host.Hostname, DisplayName: host.DisplayName,
			LastSeen: host.LastSeen, IntervalSeconds: host.IntervalSeconds,
		}
	}
	return result
}

// HostAgentLiveness reads the connectivity state of current hosts without
// copying their telemetry. Keep detached evidence for the existing expiry
// and alert paths only for a host whose report is no longer current.
func (s *State) HostAgentLiveness(now time.Time, lease AgentReportLease) []HostAgentLiveness {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]HostAgentLiveness, len(s.Hosts))
	for i := range s.Hosts {
		host := &s.Hosts[i]
		result[i] = HostAgentLiveness{
			ID: host.ID, Hostname: host.Hostname, Status: host.Status,
			LastSeen: host.LastSeen, IntervalSeconds: host.IntervalSeconds,
		}
		if !lease.current(now, host.LastSeen, host.IntervalSeconds) {
			expired := cloneHost(*host)
			result[i].Expired = &expired
		}
	}
	return result
}
