package monitoring

import (
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// hostFork is a machine that reports under an identity of its own because its
// machine ID and token already belong to a record with another hostname. It is
// either that machine after a rename or a clone of it (#1584, #1667).
type hostFork struct {
	baseID string
	// since is when this process first saw the fork report.
	since time.Time
}

// noteHostFork remembers which record a forked identity was split from.
func (m *Monitor) noteHostFork(forkID, baseID string, now time.Time) {
	if forkID == "" || forkID == baseID {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.hostForks[forkID].baseID == baseID {
		return
	}
	if m.hostForks == nil {
		m.hostForks = make(map[string]hostFork)
	}
	m.hostForks[forkID] = hostFork{baseID: baseID, since: now}
}

// hostForkOf returns the fork noted for forkID if it was split from baseID.
func (m *Monitor) hostForkOf(forkID, baseID string) (hostFork, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	fork, ok := m.hostForks[forkID]
	return fork, ok && fork.baseID == baseID
}

func (m *Monitor) forgetHostFork(forkID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.hostForks, forkID)
}

// clonedFrom reports whether the base record kept reporting next to the fork,
// which only a second machine can do. A renamed agent may still deliver what it
// had buffered under the old name, so reports in the first window say nothing.
func (f hostFork) clonedFrom(baseLastSeen time.Time, intervalSeconds int) bool {
	return baseLastSeen.After(f.since.Add(hostAgentHealthWindow(intervalSeconds)))
}

// hostForAlerts returns the host a report's alerts are judged as, and whether
// they are judged at all. A machine that may only have been renamed gets no
// alerts of its own next to those already open under its old name. Once the old
// name has missed its next reports, the new readings continue those alerts.
func (m *Monitor) hostForAlerts(host models.Host, baseID string, now time.Time) (models.Host, bool) {
	fork, ok := m.hostForkOf(host.ID, baseID)
	if !ok {
		return host, true
	}
	base, ok := m.hostByID(baseID)
	if !ok || base.MachineID != host.MachineID || base.TokenID != host.TokenID ||
		hostAgentHostnamesMatch(base.Hostname, host.Hostname) ||
		fork.clonedFrom(base.LastSeen, base.IntervalSeconds) {
		return host, true
	}
	missed := max(3*time.Duration(base.IntervalSeconds)*time.Second, 30*time.Second)
	if now.Sub(base.LastSeen) < missed {
		return host, false
	}
	host.ID = baseID
	return host, true
}

// renamedHostIDs returns the records whose machine appears to report under a
// new name. Such a record going quiet is not an outage. Forks that no longer
// exist are forgotten.
func (m *Monitor) renamedHostIDs(hosts []models.HostAgentLiveness) map[string]struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.hostForks) == 0 {
		return nil
	}
	byID := make(map[string]models.HostAgentLiveness, len(hosts))
	for _, host := range hosts {
		byID[host.ID] = host
	}
	renamed := make(map[string]struct{})
	for forkID, fork := range m.hostForks {
		current, exists := byID[forkID]
		if !exists {
			delete(m.hostForks, forkID)
			continue
		}
		base, exists := byID[fork.baseID]
		if exists && current.Expired == nil && !fork.clonedFrom(base.LastSeen, base.IntervalSeconds) {
			renamed[fork.baseID] = struct{}{}
		}
	}
	return renamed
}
