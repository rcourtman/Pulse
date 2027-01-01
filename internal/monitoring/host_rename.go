package monitoring

import (
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// possibleRenameOf returns the record host was split from while nothing yet
// says whether host is that machine under a new hostname or a clone of it. A
// proven clone (hostSharesMachineID) and a machine that will not take the
// record back (renamedHostRecord) have none.
func (m *Monitor) possibleRenameOf(host models.Host) (config.HostContinuityEntry, bool) {
	if m.hostContinuityStore == nil || host.SharesMachineID || host.TokenID == "" || host.MachineID == "" {
		return config.HostContinuityEntry{}, false
	}
	base, ok := m.forkBaseEntry(config.HostContinuityEntry{
		HostID: host.ID, TokenID: host.TokenID, MachineID: host.MachineID, Hostname: host.Hostname,
	})
	if !ok || host.ID != forkedHostIdentifier(host.TokenID, host.Hostname, base.HostID) ||
		m.removedCloneBlocks(host.TokenID, host.MachineID) {
		return config.HostContinuityEntry{}, false
	}
	return base, true
}

// hostForAlerts returns the host a report's alerts are judged as, and whether
// they are judged at all. A machine that may only have been renamed gets no
// alerts of its own next to those already open under its old name. Once the old
// name has missed its next reports, the new readings continue those alerts.
func (m *Monitor) hostForAlerts(host models.Host, now time.Time) (models.Host, bool) {
	base, ok := m.possibleRenameOf(host)
	if !ok {
		return host, true
	}
	lastSeen := base.LastSeen
	if live, ok := m.hostByID(base.HostID); ok {
		lastSeen = live.LastSeen
	} else if lastSeen.Before(m.startTime) {
		// Pulse was not running to hear the old name.
		lastSeen = m.startTime
	}
	if now.Sub(lastSeen) < max(3*time.Duration(base.IntervalSeconds)*time.Second, 30*time.Second) {
		return host, false
	}
	host.ID = base.HostID
	return host, true
}

// hostReportsRenamed reports whether the machine of a silent record appears to
// report under a new hostname. Such a record going quiet is not an outage.
func (m *Monitor) hostReportsRenamed(hostID string, hosts []models.HostAgentLiveness) bool {
	prefix := forkedHostIdentifierPrefix(hostID)
	for _, other := range hosts {
		if other.Expired != nil || !strings.HasPrefix(other.ID, prefix) {
			continue
		}
		if fork, ok := m.hostByID(other.ID); ok {
			if base, ok := m.possibleRenameOf(fork); ok && base.HostID == hostID {
				return true
			}
		}
	}
	return false
}
