package monitoring

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentupdate"
	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/api/agentbinding"
	"github.com/rcourtman/pulse-go-rewrite/internal/api/agenttokens"
	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp/onboarding"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/featurerelease"
	"github.com/rcourtman/pulse-go-rewrite/internal/logging"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/platformsupport"
	"github.com/rcourtman/pulse-go-rewrite/internal/remoteconfig"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	unraidstatus "github.com/rcourtman/pulse-go-rewrite/internal/unraid"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
	"github.com/rcourtman/pulse-go-rewrite/pkg/agents/filesystem"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	"github.com/rcourtman/pulse-go-rewrite/pkg/diskinventory"
	"github.com/rcourtman/pulse-go-rewrite/pkg/fsfilters"
	pkglicensing "github.com/rcourtman/pulse-go-rewrite/pkg/licensing"
	"github.com/rcourtman/pulse-go-rewrite/pkg/secretredact"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

const hostContinuityRetention = 72 * time.Hour

const maxRetiredHostReportStreams = 8

const (
	maxHostZFSDatasetsPerPool  = 128
	maxHostZFSPools            = 64
	maxHostZFSPoolDevices      = 64
	maxHostZFSDatasetNameBytes = 512
	maxHostZFSMountpointBytes  = 1024
	maxHostRAIDArrays          = 128

	maxReportedIdentityBytes   = 256
	maxReportedHostTags        = 32
	maxReportedHostTagBytes    = 64
	maxReportedDockerTextBytes = 1024
	maxReportedDockerLabels    = 128
)

type reportedIdentityField struct {
	name  string
	value string
}

func validateReportedIdentity(kind string, fields ...reportedIdentityField) error {
	for _, field := range fields {
		if len(field.value) > maxReportedIdentityBytes {
			return fmt.Errorf("%s report %s exceeds %d bytes", kind, field.name, maxReportedIdentityBytes)
		}
	}
	return nil
}

func validateDockerReportIdentity(report agentsdocker.Report) error {
	return validateReportedIdentity("docker",
		reportedIdentityField{"agent.id", report.Agent.ID},
		reportedIdentityField{"agent.version", report.Agent.Version},
		reportedIdentityField{"host.hostname", report.Host.Hostname},
		reportedIdentityField{"host.name", report.Host.Name},
		reportedIdentityField{"host.machineId", report.Host.MachineID},
	)
}

func validateHostReportIdentity(report agentshost.Report) error {
	return validateReportedIdentity("host",
		reportedIdentityField{"agent.id", report.Agent.ID},
		reportedIdentityField{"agent.version", report.Agent.Version},
		reportedIdentityField{"agent.hostname", report.Agent.Hostname},
		reportedIdentityField{"host.id", report.Host.ID},
		reportedIdentityField{"host.hostname", report.Host.Hostname},
		reportedIdentityField{"host.displayName", report.Host.DisplayName},
		reportedIdentityField{"host.machineId", report.Host.MachineID},
		reportedIdentityField{"host.platform", report.Host.Platform},
		reportedIdentityField{"host.osName", report.Host.OSName},
		reportedIdentityField{"host.osVersion", report.Host.OSVersion},
		reportedIdentityField{"host.kernelVersion", report.Host.KernelVersion},
		reportedIdentityField{"host.architecture", report.Host.Architecture},
		reportedIdentityField{"host.reportIp", report.Host.ReportIP},
	)
}

func truncateReportedHostTags(tags []string) []string {
	if len(tags) == 0 {
		return nil
	}
	limit := min(len(tags), maxReportedHostTags)
	out := make([]string, limit)
	for i := 0; i < limit; i++ {
		out[i] = truncateReportedUTF8(tags[i], maxReportedHostTagBytes)
	}
	return out
}

func normalizeAgentMemory(total, used, free, cache int64, usage float64, swapTotal, swapUsed int64) models.Memory {
	if total <= 0 {
		return models.Memory{}
	}
	hasReportedUsed := used > 0

	unavailable := func() models.Memory {
		memory := models.UnavailableMemory(total)
		memory.SwapTotal = max(0, swapTotal)
		memory.SwapUsed = max(0, swapUsed)
		return memory
	}

	usage = safeFloat(usage)
	if used < 0 || free < 0 || cache < 0 || used > total || usage < 0 || usage > 100 {
		return unavailable()
	}

	if used == 0 {
		switch {
		case usage > 0:
			used = int64(float64(total) * usage / 100)
		case cache > 0 && cache <= total && free <= total-cache:
			used = total - free - cache
		case free == total:
			// A completely idle host is a valid zero-usage measurement.
		default:
			return unavailable()
		}
	}

	if cache > total-used {
		cache = total - used
	}
	if free > total-used-cache {
		free = total - used - cache
	}
	// Byte counters are canonical when the agent reported them. Recompute the
	// percentage so a stale percentage cannot diverge display, history, and
	// threshold evaluation. Preserve a percentage-only report to avoid losing
	// precision when deriving its byte approximation.
	if hasReportedUsed || usage == 0 {
		usage = safePercentage(float64(used), float64(total))
	}

	return models.Memory{
		Total:     total,
		Used:      used,
		Free:      free,
		Cache:     cache,
		Usage:     usage,
		SwapTotal: max(0, swapTotal),
		SwapUsed:  max(0, swapUsed),
	}
}

type hostReportOrder struct {
	ObservedAt       time.Time
	LastReceivedAt   time.Time
	StreamID         string
	Sequence         uint64
	RetiredStreamIDs []string
}

type hostReportApplyLock struct {
	mu   sync.Mutex
	refs int
}

func hostReportOrderFromContinuity(entry config.HostContinuityEntry) hostReportOrder {
	lastReceivedAt := entry.ReportLastReceivedAt.UTC()
	if lastReceivedAt.IsZero() {
		lastReceivedAt = entry.LastSeen.UTC()
	}
	return hostReportOrder{
		ObservedAt:       entry.ReportObservedAt.UTC(),
		LastReceivedAt:   lastReceivedAt,
		StreamID:         strings.TrimSpace(entry.ReportStreamID),
		Sequence:         entry.ReportSequence,
		RetiredStreamIDs: append([]string(nil), entry.RetiredReportStreamIDs...),
	}
}

func hostReportOrderFromDockerEntry(entry config.DockerReportOrderEntry) hostReportOrder {
	return hostReportOrder{
		ObservedAt:       entry.ObservedAt.UTC(),
		LastReceivedAt:   entry.LastReceivedAt.UTC(),
		StreamID:         strings.TrimSpace(entry.StreamID),
		Sequence:         entry.Sequence,
		RetiredStreamIDs: append([]string(nil), entry.RetiredStreamIDs...),
	}
}

func dockerReportOrderEntry(hostID string, order hostReportOrder) config.DockerReportOrderEntry {
	return config.DockerReportOrderEntry{
		HostID:           strings.TrimSpace(hostID),
		ObservedAt:       order.ObservedAt.UTC(),
		LastReceivedAt:   order.LastReceivedAt.UTC(),
		StreamID:         strings.TrimSpace(order.StreamID),
		Sequence:         order.Sequence,
		RetiredStreamIDs: append([]string(nil), order.RetiredStreamIDs...),
	}
}

func containsHostReportStream(streams []string, target string) bool {
	target = strings.TrimSpace(target)
	for _, stream := range streams {
		if strings.TrimSpace(stream) == target {
			return true
		}
	}
	return false
}

func retireHostReportStream(streams []string, streamID string) []string {
	streamID = strings.TrimSpace(streamID)
	if streamID == "" || containsHostReportStream(streams, streamID) {
		return streams
	}
	streams = append(streams, streamID)
	if len(streams) > maxRetiredHostReportStreams {
		streams = append([]string(nil), streams[len(streams)-maxRetiredHostReportStreams:]...)
	}
	return streams
}

func legacyHostReportReorderWindow(intervalSeconds int) time.Duration {
	window := time.Duration(intervalSeconds) * time.Second / 2
	if window < 2*time.Second {
		return 2 * time.Second
	}
	if window > 15*time.Second {
		return 15 * time.Second
	}
	return window
}

func advanceHostReportOrder(
	order hostReportOrder,
	sequenceID string,
	authoredAt time.Time,
	receivedAt time.Time,
	intervalSeconds int,
) (hostReportOrder, bool) {
	streamID, sequence, sequenced := agentshost.ParseReportSequenceID(sequenceID)
	accepted := true
	switch {
	case sequenced && containsHostReportStream(order.RetiredStreamIDs, streamID):
		accepted = false
	case sequenced && order.StreamID == streamID && sequence <= order.Sequence:
		accepted = false
	case sequenced && order.StreamID == streamID:
		order.Sequence = sequence
		order.ObservedAt = authoredAt
	case sequenced:
		order.RetiredStreamIDs = retireHostReportStream(order.RetiredStreamIDs, order.StreamID)
		order.StreamID = streamID
		order.Sequence = sequence
		order.ObservedAt = authoredAt
	default:
		// Older agents have no process stream. Reject backwards timestamps only
		// when they arrive in the reconnect burst; after a normal report
		// interval, accept a clock epoch reset so a corrected host clock cannot
		// freeze telemetry indefinitely.
		if !order.ObservedAt.IsZero() &&
			authoredAt.Before(order.ObservedAt) &&
			!order.LastReceivedAt.IsZero() &&
			receivedAt.Sub(order.LastReceivedAt) <= legacyHostReportReorderWindow(intervalSeconds) {
			accepted = false
		} else {
			order.RetiredStreamIDs = retireHostReportStream(order.RetiredStreamIDs, order.StreamID)
			order.StreamID = ""
			order.Sequence = 0
			order.ObservedAt = authoredAt
		}
	}

	if receivedAt.After(order.LastReceivedAt) {
		order.LastReceivedAt = receivedAt.UTC()
	}
	return order, accepted
}

// agentAuthoredCounterClock names the reporting machine's own clock, on which
// an agent authors each report's collection time.
const agentAuthoredCounterClock = "agent-authored"

// agentCounterSampleTime returns when an accepted agent report's cumulative
// counters were collected. The stream watermark admits sequenced reports in
// order, so the authored times of consecutive accepted reports measure the
// real collection interval, across an agent restart on the same machine clock
// too, even when reconnect delivery drains a buffered FIFO back to back and
// Pulse receipt times collapse toward zero. Legacy and untimestamped reports
// have no ordered source clock and keep receipt time; a switch between the two
// starts a new counter baseline.
func agentCounterSampleTime(sequenceID string, authoredAt time.Time) counterSampleTime {
	if _, _, sequenced := agentshost.ParseReportSequenceID(sequenceID); !sequenced || authoredAt.IsZero() {
		return counterSampleTime{}
	}
	return counterSampleTime{clock: agentAuthoredCounterClock, at: authoredAt.UTC()}
}

// agentIOCounterReadClock is the sampling mode of a host report whose agent
// stamped when it read the DiskIO and Network counters. It shares the machine
// clock with report Timestamp but not its offset from the read, so a switch
// between the two modes starts a new counter baseline.
const agentIOCounterReadClock = "agent-io-counter-read"

// agentIOCounterSampleTime returns when an accepted host report's DiskIO and
// Network counters were read. A current agent stamps the read itself, and the
// report Timestamp follows every optional collector, so the stamp is preferred.
// Older agents, and a missing or zero stamp, keep the report-Timestamp
// fallback, and legacy reports keep receipt time.
func agentIOCounterSampleTime(report agentshost.Report) counterSampleTime {
	if report.IOCountersCollectedAt != nil {
		if sampled := agentCounterSampleTime(report.SequenceID, *report.IOCountersCollectedAt); sampled.clock != "" {
			sampled.clock = agentIOCounterReadClock
			return sampled
		}
	}
	return agentCounterSampleTime(report.SequenceID, report.Timestamp)
}

// lockHostReportApplication serializes the complete state transition for one
// host while allowing different hosts to ingest concurrently. Reserving a
// sequence number without holding this lock through the subsequent state write
// would still allow two HTTP handlers to commit reports in reverse order.
func (m *Monitor) lockHostReportApplication(hostID string) func() {
	hostID = strings.TrimSpace(hostID)

	m.hostReportApplyLocksMu.Lock()
	if m.hostReportApplyLocks == nil {
		m.hostReportApplyLocks = make(map[string]*hostReportApplyLock)
	}
	applyLock := m.hostReportApplyLocks[hostID]
	if applyLock == nil {
		applyLock = &hostReportApplyLock{}
		m.hostReportApplyLocks[hostID] = applyLock
	}
	applyLock.refs++
	m.hostReportApplyLocksMu.Unlock()

	applyLock.mu.Lock()
	return func() {
		applyLock.mu.Unlock()
		m.hostReportApplyLocksMu.Lock()
		applyLock.refs--
		if applyLock.refs == 0 && m.hostReportApplyLocks[hostID] == applyLock {
			delete(m.hostReportApplyLocks, hostID)
		}
		m.hostReportApplyLocksMu.Unlock()
	}
}

// reserveHostReportOrder separates source-authored ordering from transport
// activity. Receipt time always records authenticated contact, while only a
// non-retired, increasing report stream may replace telemetry and generate
// metrics, history, or alerts.
func (m *Monitor) reserveHostReportOrder(hostID string, report agentshost.Report, receivedAt time.Time) (hostReportOrder, bool) {
	hostID = strings.TrimSpace(hostID)
	authoredAt := report.Timestamp.UTC()
	if authoredAt.IsZero() {
		authoredAt = receivedAt.UTC()
	}

	m.hostReportOrderMu.Lock()
	defer m.hostReportOrderMu.Unlock()

	if m.hostReportOrders == nil {
		m.hostReportOrders = make(map[string]hostReportOrder)
	}
	order, exists := m.hostReportOrders[hostID]
	if !exists && m.hostContinuityStore != nil {
		if entry, ok := m.hostContinuityStore.Get(hostID); ok {
			order = hostReportOrderFromContinuity(entry)
		}
	}

	next, accepted := advanceHostReportOrder(
		order,
		report.SequenceID,
		authoredAt,
		receivedAt,
		report.Agent.IntervalSeconds,
	)
	m.hostReportOrders[hostID] = next
	return next, accepted
}

func (m *Monitor) lockDockerReportApplication(hostID string) func() {
	return m.lockHostReportApplication("docker:" + strings.TrimSpace(hostID))
}

func (m *Monitor) reserveDockerReportOrder(hostID string, report agentsdocker.Report, tokenRecord *config.APITokenRecord, receivedAt time.Time) (hostReportOrder, bool) {
	hostID = strings.TrimSpace(hostID)
	orderKey := "docker:" + hostID
	authoredAt := report.Timestamp.UTC()
	if authoredAt.IsZero() {
		authoredAt = receivedAt.UTC()
	}

	m.hostReportOrderMu.Lock()
	defer m.hostReportOrderMu.Unlock()

	if m.hostReportOrders == nil {
		m.hostReportOrders = make(map[string]hostReportOrder)
	}
	order, exists := m.hostReportOrders[orderKey]
	if !exists && m.dockerReportOrderStore != nil {
		if persisted, ok := m.dockerReportOrderStore.Get(hostID); ok {
			order = hostReportOrderFromDockerEntry(persisted)
		}
	}
	next, accepted := advanceHostReportOrder(
		order,
		report.SequenceID,
		authoredAt,
		receivedAt,
		report.Agent.IntervalSeconds,
	)
	if m.dockerReportOrderStore != nil {
		entry := dockerReportOrderEntry(hostID, next)
		entry.IntervalSeconds = report.Agent.IntervalSeconds
		entry.SetOwner(tokenRecord)
		entry.NetworkCards = dockerReportNetworkCards(report)
		if len(entry.NetworkCards) == 0 { // Status only, or an agent that sends none.
			if saved, ok := m.dockerReportOrderStore.Get(hostID); ok && saved.TokenID == entry.TokenID {
				entry.NetworkCards = saved.NetworkCards
			}
		}
		if err := m.dockerReportOrderStore.Upsert(entry); err != nil {
			// The order in memory still rejects late reports until Pulse restarts.
			// Refusing the report instead would lose its alerts and then call the
			// host offline, just because the disk of Pulse is full.
			log.Warn().Err(err).Str("dockerHostID", hostID).
				Msg("Could not save the Docker report order, using the report anyway")
		}
	}
	m.hostReportOrders[orderKey] = next
	return next, accepted
}

func (m *Monitor) RemoveDockerHost(hostID string) (models.DockerHost, error) {
	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return models.DockerHost{}, fmt.Errorf("docker host id is required")
	}
	hostID = m.canonicalDockerHostID(hostID)

	host, removed := m.state.RemoveDockerHost(hostID)
	if !removed {
		if logging.IsLevelEnabled(zerolog.DebugLevel) {
			log.Debug().Str("dockerHostID", hostID).Msg("Docker host not present in state during removal; proceeding to clear alerts")
		}
		host = models.DockerHost{
			ID:          hostID,
			Hostname:    hostID,
			DisplayName: hostID,
		}
		if unlisted, ok := m.unlistedDockerHostWithAlerts(hostID); ok {
			host.Hostname, host.DisplayName = unlisted.Hostname, unlisted.Hostname
		}
	}

	// Revoke the API token associated with this Docker host - unless a sibling
	// record still authenticates with it: a unified install shares one token
	// between the machine's host record and its Docker record, and two sites
	// reusing one pasted install token hold separate records on one credential
	// (the Docker analog of #1753). Revoking here would reject every surviving
	// agent's next report with 401.
	if host.TokenID != "" {
		tokenID := strings.TrimSpace(host.TokenID)
		// The Docker host is already gone from state, so any remaining match is
		// a live sibling module (host, Docker, or Kubernetes).
		tokenStillUsed := m.agentTokenUsedByLiveResource(tokenID)
		if !tokenStillUsed {
			tokenRemoved, err := m.revokeAPIToken(tokenID)
			if err != nil {
				log.Warn().Err(err).Str("tokenID", tokenID).Msg("API token revocation rolled back after Docker host removal")
			} else if tokenRemoved != nil {
				log.Info().Str("tokenID", tokenID).Str("tokenName", host.TokenName).Msg("API token revoked for removed Docker host")
			}
		} else {
			log.Info().
				Str("tokenID", tokenID).
				Str("dockerHostID", hostID).
				Msg("API token still used by other agents; skipping revocation during Docker host removal")
		}
	}

	// Track removal to prevent resurrection from cached reports.
	m.finalizeDockerHostRemoval(host, time.Now().UTC())

	log.Info().
		Str("dockerHost", host.Hostname).
		Str("dockerHostID", hostID).
		Bool("removed", removed).
		Msg("Docker host removed and alerts cleared")

	return host, nil
}

// UnlistedDockerHostHasAlerts reports whether a Docker host that Pulse does not
// list still has open alerts. A host that went silent before Pulse restarted is
// one: it is listed again when it reports, and until then it can be removed.
func (m *Monitor) UnlistedDockerHostHasAlerts(hostID string) bool {
	_, ok := m.unlistedDockerHostWithAlerts(m.canonicalDockerHostID(hostID))
	return ok
}

func (m *Monitor) unlistedDockerHostWithAlerts(hostID string) (models.DockerHost, bool) {
	if hostID == "" || m.alertManager == nil || !m.alertManager.HasDockerAlertCleanupCandidates() {
		return models.DockerHost{}, false
	}
	hosts := m.alertManager.OrphanedDockerAlertHosts(nil)
	i := slices.IndexFunc(hosts, func(host models.DockerHost) bool { return host.ID == hostID })
	if i < 0 {
		return models.DockerHost{}, false
	}
	return hosts[i], true
}

func (m *Monitor) finalizeDockerHostRemoval(host models.DockerHost, removedAt time.Time) {
	hostID := strings.TrimSpace(host.ID)
	if hostID == "" {
		return
	}

	m.mu.Lock()
	if m.removedDockerHosts == nil {
		m.removedDockerHosts = make(map[string]time.Time)
	}
	m.removedDockerHosts[hostID] = removedAt
	// Unbind the token so it can be reused with a different agent if needed.
	if host.TokenID != "" {
		delete(m.dockerTokenBindings, host.TokenID)
		log.Debug().
			Str("tokenID", host.TokenID).
			Str("dockerHostID", hostID).
			Msg("Unbound Docker / Podman module token from removed host")
	}
	if cmd, ok := m.dockerCommands[hostID]; ok {
		delete(m.dockerCommandIndex, cmd.status.ID)
	}
	delete(m.dockerCommands, hostID)
	m.clearDockerHostIdentityTrackingLocked(hostID)
	m.mu.Unlock()
	forgetSavedOwner(m.dockerReportOrderStore, hostID)

	m.state.AddRemovedDockerHost(models.RemovedDockerHost{
		ID:          hostID,
		Hostname:    host.Hostname,
		DisplayName: host.DisplayName,
		Platform:    host.OS,
		RemovedAt:   removedAt,
	})

	m.state.RemoveConnectionHealth(dockerConnectionPrefix + hostID)
	if m.alertManager != nil {
		m.alertManager.HandleDockerHostRemoved(host)
		m.SyncAlertState()
	}
}

func dockerHostBelongsToHostAgent(
	dockerHost models.DockerHost,
	hostID string,
	host models.Host,
	continuity config.HostContinuityEntry,
) bool {
	hostAliases := uniqueNonEmptyStrings(
		hostID,
		host.ID,
		host.MachineID,
		continuity.HostID,
		continuity.ReportHostID,
		continuity.AgentReportedID,
		continuity.MachineID,
	)
	for _, dockerAlias := range []string{dockerHost.ID, dockerHost.AgentID} {
		for _, hostAlias := range hostAliases {
			if hostAgentIdentifiersMatch(dockerAlias, hostAlias) {
				return true
			}
		}
	}

	dockerMachineID := strings.TrimSpace(dockerHost.MachineID)
	hostMachineID := firstNonEmpty(continuity.MachineID, host.MachineID)
	return hostAgentIdentifiersMatch(dockerMachineID, hostMachineID)
}

// enrolledHostAgentsExcept returns the identity of every host agent other than
// hostID that is still enrolled: hosts with a continuity entry, including the
// ones awaiting their first report after a restart, and live hosts without one.
func (m *Monitor) enrolledHostAgentsExcept(hostID string) []config.HostContinuityEntry {
	seen := map[string]struct{}{hostID: {}}
	var enrolled []config.HostContinuityEntry
	if m.hostContinuityStore != nil {
		for _, entry := range m.hostContinuityStore.RecentEntries(time.Time{}) {
			if _, ok := seen[entry.HostID]; ok {
				continue
			}
			seen[entry.HostID] = struct{}{}
			enrolled = append(enrolled, entry)
		}
	}
	for _, host := range m.state.GetHosts() {
		id := strings.TrimSpace(host.ID)
		if _, ok := seen[id]; ok || id == "" {
			continue
		}
		seen[id] = struct{}{}
		enrolled = append(enrolled, config.HostContinuityEntry{
			HostID:    id,
			MachineID: strings.TrimSpace(host.MachineID),
			TokenID:   strings.TrimSpace(host.TokenID),
		})
	}
	return enrolled
}

// hostIdentityEnrolledElsewhere reports whether id is the resolved identity of
// one of the other enrolled host agents.
func hostIdentityEnrolledElsewhere(id string, others []config.HostContinuityEntry) bool {
	for _, other := range others {
		if hostAgentIdentifiersMatch(other.HostID, id) {
			return true
		}
	}
	return false
}

// dockerHostClaimedByOtherHostAgent reports whether one of the other enrolled
// host agents identifies dockerHost as its own.
func dockerHostClaimedByOtherHostAgent(dockerHost models.DockerHost, others []config.HostContinuityEntry) bool {
	for _, other := range others {
		if dockerHostBelongsToHostAgent(dockerHost, other.HostID, models.Host{}, other) {
			return true
		}
	}
	return false
}

// otherRecordOwnsDockerHost reports whether dockerHost runs on the machine of
// another enrolled record that shares the removed one's machine ID and token:
// a clone's record, or the current record of a machine whose old name is being
// removed. Neither the machine ID nor the token is then evidence that the
// Docker host goes with the removed record.
func otherRecordOwnsDockerHost(dockerHost models.DockerHost, removed config.HostContinuityEntry, others []config.HostContinuityEntry) bool {
	for _, other := range others {
		if other.TokenID == "" || other.TokenID != removed.TokenID || !hostAgentIdentifiersMatch(other.MachineID, removed.MachineID) {
			continue
		}
		if hostAgentHostnamesMatch(other.Hostname, dockerHost.Hostname) && !hostAgentHostnamesMatch(removed.Hostname, dockerHost.Hostname) {
			return true
		}
	}
	return false
}

// removeDockerHostsForHostAgent removes the Docker hosts of a removed host
// agent. Host and machine IDs are reported by the agent and can be shared:
// cloned VMs keep one machine ID, and a report can name any other machine's.
// A Docker host that reports with the removed record's own token always goes
// with it. One that reports with another token stays when one of
// otherHostAgents also identifies it as its own, and always stays when the
// removal is a collector uninstall (ownCredentialOnly), which is authorized by
// that token alone.
func (m *Monitor) removeDockerHostsForHostAgent(
	hostID string,
	host models.Host,
	continuity config.HostContinuityEntry,
	otherHostAgents []config.HostContinuityEntry,
	ownCredentialOnly bool,
	removedAt time.Time,
) int {
	removedCount := 0
	tokenID := firstNonEmpty(host.TokenID, continuity.TokenID)
	for _, dockerHost := range m.state.GetDockerHosts() {
		if !dockerHostBelongsToHostAgent(dockerHost, hostID, host, continuity) {
			continue
		}
		if otherRecordOwnsDockerHost(dockerHost, continuity, otherHostAgents) {
			continue
		}
		sharesCredential := tokenID != "" && strings.TrimSpace(dockerHost.TokenID) == tokenID
		if !sharesCredential && (ownCredentialOnly || dockerHostClaimedByOtherHostAgent(dockerHost, otherHostAgents)) {
			continue
		}
		removedDockerHost, removed := m.state.RemoveDockerHost(dockerHost.ID)
		if !removed {
			continue
		}
		m.finalizeDockerHostRemoval(removedDockerHost, removedAt)
		m.noteDockerBlockedWithHostAgent(hostID, removedDockerHost.ID)
		removedCount++
	}
	// A Docker host that has not reported since Pulse started is known only by
	// its open alerts, which would otherwise be held with nothing to close them.
	if m.alertManager != nil && !ownCredentialOnly {
		known := make(map[string]struct{})
		for _, dockerHost := range m.state.GetDockerHosts() {
			known[dockerHost.ID] = struct{}{}
		}
		for _, dockerHost := range m.alertManager.OrphanedDockerAlertHosts(known) {
			if dockerHostBelongsToHostAgent(dockerHost, hostID, host, continuity) && !dockerHostClaimedByOtherHostAgent(dockerHost, otherHostAgents) {
				m.alertManager.HandleDockerHostRemoved(dockerHost)
			}
		}
	}
	return removedCount
}

// noteDockerBlockedWithHostAgent remembers the ID an operator will name to let
// the Docker host beside a removed host agent report again.
func (m *Monitor) noteDockerBlockedWithHostAgent(hostID, dockerHostID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.dockerBlockedWithHostAgent == nil {
		m.dockerBlockedWithHostAgent = make(map[string]string)
	}
	m.dockerBlockedWithHostAgent[hostID] = dockerHostID
}

var (
	ErrHostAgentNotFound      = errors.New("host agent not found")
	ErrHostAgentTokenMismatch = errors.New("host agent token mismatch")
)

// RemoveHostAgent removes a host agent from monitoring state and clears related data.
func (m *Monitor) RemoveHostAgent(hostID string) (models.Host, error) {
	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return models.Host{}, fmt.Errorf("host id is required")
	}

	m.hostAgentLifecycleMu.Lock()
	defer m.hostAgentLifecycleMu.Unlock()
	return m.removeHostAgentLocked(hostID, "", false)
}

// UninstallHostAgent removes the exact collector record bound to tokenID. Unlike
// operator-initiated deletion, this path does not report success until the
// removal tombstone and any dedicated credential revocation are durable.
func (m *Monitor) UninstallHostAgent(hostID, tokenID string) (models.Host, error) {
	return m.UninstallHostAgentForCredential(hostID, tokenID, UninstallCredentialCheck{})
}

// UninstallHostAgentForCredential removes the exact collector record bound to
// the admitted credential (tokenID + check), verifying authority and committing
// durable credential revocation BEFORE persisting the removal tombstone.
func (m *Monitor) UninstallHostAgentForCredential(hostID, tokenID string, check UninstallCredentialCheck) (models.Host, error) {
	hostID = strings.TrimSpace(hostID)
	tokenID = strings.TrimSpace(tokenID)
	check.ExpectedHash = strings.TrimSpace(check.ExpectedHash)
	if hostID == "" || tokenID == "" {
		return models.Host{}, fmt.Errorf("host id and token id are required")
	}
	if check.RequireStrictInventories && len(check.AuthInventories) == 0 {
		return models.Host{}, ErrHostAgentTokenMismatch
	}

	// Reject unknown hosts and foreign tokens before queueing for the exclusive
	// lifecycle lock so an unowned uninstall request cannot stall concurrent
	// host reports. Ownership is rechecked under the lock.
	continuity, hasContinuity := config.HostContinuityEntry{}, false
	if m.hostContinuityStore != nil {
		continuity, hasContinuity = m.hostContinuityStore.Get(hostID)
	}
	host, present := m.hostByID(hostID)
	boundTokenID := strings.TrimSpace(host.TokenID)
	if boundTokenID == "" {
		boundTokenID = strings.TrimSpace(continuity.TokenID)
	}
	if boundTokenID != tokenID {
		if !present && hasContinuity && !continuity.RemovedAt.IsZero() && slices.Contains(continuity.DeniedTokenIDs, tokenID) {
			return hostFromContinuityEntry(continuity), nil
		}
		if !present && !hasContinuity {
			return models.Host{}, ErrHostAgentNotFound
		}
		return models.Host{}, ErrHostAgentTokenMismatch
	}

	m.hostAgentLifecycleMu.Lock()
	defer m.hostAgentLifecycleMu.Unlock()
	return m.removeHostAgentLockedWithCredential(hostID, tokenID, check, true)
}

func (m *Monitor) removeHostAgentLocked(hostID, requiredTokenID string, requireDurableRevocation bool) (models.Host, error) {
	return m.removeHostAgentLockedWithCredential(hostID, requiredTokenID, UninstallCredentialCheck{}, requireDurableRevocation)
}

func (m *Monitor) removeHostAgentLockedWithCredential(hostID, requiredTokenID string, check UninstallCredentialCheck, requireDurableRevocation bool) (models.Host, error) {

	continuity, hasContinuity := config.HostContinuityEntry{}, false
	if m.hostContinuityStore != nil {
		continuity, hasContinuity = m.hostContinuityStore.Get(hostID)
	}

	host, present := m.hostByID(hostID)
	if !present {
		if logging.IsLevelEnabled(zerolog.DebugLevel) {
			log.Debug().Str("hostID", hostID).Msg("host not present in state during removal")
		}
		if hasContinuity {
			host = hostFromContinuityEntry(continuity)
		} else {
			host = models.Host{
				ID:       hostID,
				Hostname: hostID,
			}
		}
	}
	if requireDurableRevocation {
		boundTokenID := strings.TrimSpace(host.TokenID)
		if boundTokenID == "" {
			boundTokenID = strings.TrimSpace(continuity.TokenID)
		}
		if boundTokenID != requiredTokenID {
			if !present && hasContinuity && !continuity.RemovedAt.IsZero() && slices.Contains(continuity.DeniedTokenIDs, requiredTokenID) {
				// The exact durable transaction already committed. This makes a
				// duplicated in-process request harmless even after live state is gone.
				return hostFromContinuityEntry(continuity), nil
			}
			if !present && !hasContinuity {
				return models.Host{}, ErrHostAgentNotFound
			}
			return models.Host{}, ErrHostAgentTokenMismatch
		}
		if m.hostContinuityStore == nil {
			return models.Host{}, fmt.Errorf("durable host continuity store unavailable")
		}
		if err := m.hostContinuityStore.LoadError(); err != nil {
			return models.Host{}, fmt.Errorf("durable host continuity state unavailable: %w", err)
		}
	}

	removedAt := time.Now().UTC()
	if !continuity.RemovedAt.IsZero() {
		removedAt = continuity.RemovedAt.UTC()
	}
	tombstone := removedHostContinuityEntry(hostID, host, continuity, removedAt)
	// ReportHostID and AgentReportedID are what the record reported, not what
	// identity resolution gave it: a record forked onto a suffixed ID after
	// colliding with another host still names that host's ID. The removal
	// block matches these IDs before it compares tokens, so an ID that is
	// another enrolled host's own is dropped here, and removing the fork
	// cannot stop the host it collided with from reporting.
	otherHostAgents := m.enrolledHostAgentsExcept(hostID)
	// A clone reports the ID of the machine it shares an image with, which may
	// itself have been removed and be on its way back.
	if tombstone.SharesMachineID || hostIdentityEnrolledElsewhere(tombstone.ReportHostID, otherHostAgents) {
		tombstone.ReportHostID = ""
	}
	if tombstone.SharesMachineID || hostIdentityEnrolledElsewhere(tombstone.AgentReportedID, otherHostAgents) {
		tombstone.AgentReportedID = ""
	}
	tokenID := strings.TrimSpace(host.TokenID)
	hostname := strings.TrimSpace(host.Hostname)
	tokenStillUsed := m.hostAgentTokenUsedOutsideRemoval(tokenID, hostID, host, tombstone)
	// A clone, or a renamed machine's current record, that has not reported
	// since a restart is known only from its continuity entry, and revoking the
	// token it shares with this record would lock it out.
	for _, other := range otherHostAgents {
		if tokenID != "" && other.TokenID == tokenID && other.LastSeen.After(m.hostContinuitySince(removedAt)) &&
			hostAgentIdentifiersMatch(other.MachineID, tombstone.MachineID) {
			tokenStillUsed = true
		}
	}
	// High #1, #3 & Medium #1: For collector self-uninstall:
	// 1) Require positive TokenHash proof + live owner/scope/org verification BEFORE
	//    writing any tombstone.
	// 2) Durably write tombstone scoped to RemovedTokenHash (fsyncing file + dir)
	//    so a tombstone write failure never strands a host with its token gone, and
	//    a crash before revocation never blocks a replacement credential (different hash).
	// 3) Commit durable token revocation bound to the verified inventory generation,
	//    durably restoring continuity if revocation fails.
	var tokenRemoved *config.APITokenRecord
	if requireDurableRevocation {
		var (
			verifiedGen uint64
			enforceGen  bool
		)
		if check.ExpectedHash != "" || check.RequireStrictInventories {
			boundTokenHash := strings.TrimSpace(host.TokenHash)
			if boundTokenHash == "" {
				boundTokenHash = strings.TrimSpace(continuity.TokenHash)
			}
			if boundTokenHash == "" || check.ExpectedHash == "" || boundTokenHash != check.ExpectedHash {
				return models.Host{}, ErrHostAgentTokenMismatch
			}
			_, gen, err := m.verifyUninstallCredentialLive(requiredTokenID, check)
			if err != nil {
				return models.Host{}, err
			}
			verifiedGen = gen
			enforceGen = true
			tombstone.RemovedTokenHash = check.ExpectedHash
		}
		if tokenID != "" && !tokenStillUsed && m.persistence == nil {
			return models.Host{}, errors.New("collector credential persistence unavailable")
		}
		if m.hostContinuityStore != nil {
			if err := m.hostContinuityStore.UpsertDurable(tombstone); err != nil {
				return models.Host{}, fmt.Errorf("persist host agent removal tombstone: %w", err)
			}
		}
		if tokenID != "" && !tokenStillUsed {
			var err error
			if check.ExpectedHash != "" || check.RequireStrictInventories {
				tokenRemoved, err = m.revokeAPITokenWithCheckAtGen(tokenID, check, verifiedGen, enforceGen)
			} else {
				tokenRemoved, err = m.revokeAPIToken(tokenID)
			}
			if err != nil {
				rollbackErr := m.restoreHostContinuityAfterFailedRemovalDurable(hostID, continuity, hasContinuity)
				if errors.Is(err, ErrHostAgentTokenMismatch) {
					if rollbackErr != nil {
						return models.Host{}, errors.Join(err, fmt.Errorf("restore host continuity after credential mismatch: %w", rollbackErr))
					}
					return models.Host{}, err
				}
				if rollbackErr != nil {
					return models.Host{}, errors.Join(
						fmt.Errorf("persist collector credential revocation: %w", err),
						fmt.Errorf("restore host continuity after failed revocation: %w", rollbackErr),
					)
				}
				return models.Host{}, fmt.Errorf("persist collector credential revocation: %w", err)
			}
			if tokenRemoved != nil {
				log.Info().Str("tokenID", tokenID).Str("tokenName", host.TokenName).Msg("API token revoked for removed host agent")
			}
		} else if tokenID != "" && tokenStillUsed {
			log.Info().
				Str("tokenID", tokenID).
				Str("hostID", hostID).
				Msg("Other agents still use this API token. Skipping revocation during host removal.")
		}
	} else {
		if m.hostContinuityStore != nil {
			if err := m.hostContinuityStore.UpsertDurable(tombstone); err != nil {
				return models.Host{}, fmt.Errorf("persist host agent removal tombstone: %w", err)
			}
		}
		if tokenID != "" && !tokenStillUsed {
			var err error
			tokenRemoved, err = m.revokeAPIToken(tokenID)
			if err != nil {
				log.Warn().Err(err).Str("tokenID", tokenID).Msg("API token revocation rolled back after host agent removal")
			} else if tokenRemoved != nil {
				log.Info().Str("tokenID", tokenID).Str("tokenName", host.TokenName).Msg("API token revoked for removed host agent")
			}
		} else if tokenID != "" && tokenStillUsed {
			log.Info().
				Str("tokenID", tokenID).
				Str("hostID", hostID).
				Msg("Other agents still use this API token. Skipping revocation during host removal.")
		}
	}

	host, removed := m.state.RemoveHost(hostID)
	if !removed {
		host = hostFromContinuityEntry(tombstone)
	}

	removedEntry := removedHostAgentFromContinuity(tombstone)
	m.mu.Lock()
	if m.removedHostAgents == nil {
		m.removedHostAgents = make(map[string]time.Time)
	}
	m.removedHostAgents[hostID] = removedAt
	m.clearHostAgentIdentityTrackingLocked(hostID)
	m.mu.Unlock()
	m.trackAgentCephCluster(hostID, "")
	m.state.AddRemovedHostAgent(removedEntry)

	removedDockerHosts := m.removeDockerHostsForHostAgent(hostID, host, tombstone, otherHostAgents, requiredTokenID != "", removedAt)

	if tokenID != "" {
		m.mu.Lock()
		if m.hostTokenBindings == nil {
			m.hostTokenBindings = make(map[string]string)
		}

		if _, exists := m.hostTokenBindings[tokenID]; exists {
			delete(m.hostTokenBindings, tokenID)
		}

		if hostname != "" {
			key := hostTokenBindingKey(tokenID, hostname)
			delete(m.hostTokenBindings, key)
		}

		prefix := tokenID + ":"
		for key, boundID := range m.hostTokenBindings {
			if !strings.HasPrefix(key, prefix) {
				continue
			}
			if strings.TrimSpace(boundID) == hostID {
				delete(m.hostTokenBindings, key)
			}
		}

		if tokenRemoved != nil {
			for key := range m.hostTokenBindings {
				if strings.HasPrefix(key, prefix) {
					delete(m.hostTokenBindings, key)
				}
			}
		}
		m.mu.Unlock()

		log.Debug().
			Str("tokenID", tokenID).
			Str("hostID", hostID).
			Bool("revoked", tokenRemoved != nil).
			Msg("Unbound host agent token bindings after host removal")
	}

	m.state.RemoveConnectionHealth(hostConnectionPrefix + hostID)

	// Clear LinkedAgentID from any nodes that were linked to this host agent
	unlinkedCount := m.state.UnlinkNodesFromHostAgent(hostID)
	m.clearAgentLXCFilesystems(hostID)
	if unlinkedCount > 0 {
		log.Info().
			Str("hostID", hostID).
			Int("unlinkedNodes", unlinkedCount).
			Msg("Cleared host agent links from PVE nodes")
	}

	log.Info().
		Str("host", host.Hostname).
		Str("hostID", hostID).
		Bool("removed", removed).
		Int("removedDockerHosts", removedDockerHosts).
		Msg("Host agent removed from monitoring")

	if m.alertManager != nil {
		m.alertManager.HandleHostRemoved(host)
	}
	m.hostReportOrderMu.Lock()
	delete(m.hostReportOrders, hostID)
	m.hostReportOrderMu.Unlock()
	m.refreshUnifiedResourceStoreAfterAgentStateChange()

	return host, nil
}

func (m *Monitor) hostAgentTokenUsedOutsideRemoval(
	tokenID string,
	hostID string,
	host models.Host,
	continuity config.HostContinuityEntry,
) bool {
	tokenID = strings.TrimSpace(tokenID)
	if tokenID == "" || m == nil || m.state == nil {
		return false
	}
	for _, other := range m.state.GetHosts() {
		if strings.TrimSpace(other.ID) == hostID {
			continue
		}
		if strings.TrimSpace(other.TokenID) == tokenID {
			return true
		}
	}
	for _, other := range m.state.GetDockerHosts() {
		if dockerHostBelongsToHostAgent(other, hostID, host, continuity) {
			continue
		}
		if strings.TrimSpace(other.TokenID) == tokenID {
			return true
		}
	}
	for _, cluster := range m.state.GetKubernetesClusters() {
		if strings.TrimSpace(cluster.TokenID) == tokenID {
			return true
		}
	}
	return false
}

func (m *Monitor) restoreHostContinuityAfterFailedRemovalDurable(
	hostID string,
	continuity config.HostContinuityEntry,
	hasContinuity bool,
) error {
	if m == nil || m.hostContinuityStore == nil {
		return nil
	}
	if hasContinuity {
		return m.hostContinuityStore.UpsertDurable(continuity)
	}
	return m.hostContinuityStore.DeleteDurable(hostID)
}

func removedHostContinuityEntry(
	hostID string,
	host models.Host,
	continuity config.HostContinuityEntry,
	removedAt time.Time,
) config.HostContinuityEntry {
	continuity.HostID = strings.TrimSpace(hostID)
	continuity.Hostname = firstNonEmpty(continuity.Hostname, host.Hostname)
	continuity.DisplayName = firstNonEmpty(continuity.DisplayName, host.DisplayName)
	continuity.MachineID = firstNonEmpty(continuity.MachineID, host.MachineID)
	continuity.TokenID = firstNonEmpty(continuity.TokenID, host.TokenID)
	continuity.DeniedTokenIDs = uniqueNonEmptyStrings(
		append(continuity.DeniedTokenIDs, continuity.TokenID, host.TokenID)...,
	)
	continuity.AgentVersion = firstNonEmpty(continuity.AgentVersion, host.AgentVersion)
	continuity.Platform = firstNonEmpty(continuity.Platform, host.Platform, host.OSName)
	continuity.LinkedNodeID = firstNonEmpty(continuity.LinkedNodeID, host.LinkedNodeID)
	continuity.LinkedVMID = firstNonEmpty(continuity.LinkedVMID, host.LinkedVMID)
	continuity.LinkedContainerID = firstNonEmpty(continuity.LinkedContainerID, host.LinkedContainerID)
	continuity.IsLegacy = continuity.IsLegacy || host.IsLegacy
	if continuity.LastSeen.IsZero() {
		continuity.LastSeen = host.LastSeen.UTC()
	}
	continuity.RemovedAt = removedAt.UTC()
	return continuity
}

func removedHostAgentFromContinuity(entry config.HostContinuityEntry) models.RemovedHostAgent {
	return models.RemovedHostAgent{
		ID:                strings.TrimSpace(entry.HostID),
		ReportHostID:      strings.TrimSpace(entry.ReportHostID),
		AgentReportedID:   strings.TrimSpace(entry.AgentReportedID),
		Hostname:          strings.TrimSpace(entry.Hostname),
		DisplayName:       strings.TrimSpace(entry.DisplayName),
		Platform:          strings.TrimSpace(entry.Platform),
		MachineID:         strings.TrimSpace(entry.MachineID),
		TokenID:           strings.TrimSpace(entry.TokenID),
		RemovedTokenHash:  strings.TrimSpace(entry.RemovedTokenHash),
		LinkedVMID:        strings.TrimSpace(entry.LinkedVMID),
		LinkedContainerID: strings.TrimSpace(entry.LinkedContainerID),
		RemovedAt:         entry.RemovedAt.UTC(),
	}
}

// AllowHostAgentReenroll removes a host agent ID from the removal blocklist so it can report again.
func (m *Monitor) AllowHostAgentReenroll(hostID string) error {
	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return fmt.Errorf("host id is required")
	}

	m.hostAgentLifecycleMu.Lock()
	defer m.hostAgentLifecycleMu.Unlock()
	_, err := m.allowHostAgentReenrollLocked(hostID, "", true)
	return err
}

func (m *Monitor) allowHostAgentReenrollLocked(
	hostID string,
	replacementTokenID string,
	clearDeniedTokens bool,
) (bool, error) {
	hasDurableStore := m.hostContinuityStore != nil
	existsOnDisk := false
	if hasDurableStore {
		cleared, err := m.hostContinuityStore.ClearRemoval(hostID, replacementTokenID, clearDeniedTokens)
		if err != nil {
			return false, fmt.Errorf("persist host agent re-enrollment allowance: %w", err)
		}
		existsOnDisk = cleared
	}

	m.mu.Lock()
	if m.removedHostAgents == nil {
		m.removedHostAgents = make(map[string]time.Time)
	}
	_, existsInMemory := m.removedHostAgents[hostID]
	delete(m.removedHostAgents, hostID)
	m.mu.Unlock()

	existsInState := false
	for _, entry := range m.state.GetRemovedHostAgents() {
		if strings.TrimSpace(entry.ID) == hostID {
			existsInState = true
			break
		}
	}

	// A removal block can live in the durable store, the legacy in-memory
	// map, or persisted monitor state written by releases that predate the
	// durable store. Clearing must honor whichever still holds the block:
	// trusting only the durable store leaves a state-only block permanently
	// un-clearable after an upgrade, so every fresh re-enroll reads as
	// "already consumed" and the host can never report again (#1772).
	transitioned := existsOnDisk || existsInMemory || existsInState
	if !transitioned {
		log.Info().
			Str("hostID", hostID).
			Msg("allow re-enroll requested but host agent was not blocked; ignoring")
		return false, nil
	}

	m.state.RemoveRemovedHostAgent(hostID)

	log.Info().
		Str("hostID", hostID).
		Msg("Host agent removal block cleared; host may report again")

	return transitioned, nil
}

func (m *Monitor) lookupRemovedHostAgent(identifier, hostname, machineID, tokenID string) (models.RemovedHostAgent, bool) {
	return m.lookupRemovedHostAgentForHash(identifier, hostname, machineID, tokenID, "")
}

func (m *Monitor) lookupRemovedHostAgentForHash(identifier, hostname, machineID, tokenID, tokenHash string) (models.RemovedHostAgent, bool) {
	identifier = strings.TrimSpace(identifier)
	machineID = sanitizeDockerHostSuffix(machineID)
	tokenID = strings.TrimSpace(tokenID)
	tokenHash = strings.TrimSpace(tokenHash)

	hashScopedSkip := false
	for _, entry := range m.state.GetRemovedHostAgents() {
		if entry.RemovedTokenHash != "" && tokenHash != "" && entry.RemovedTokenHash != tokenHash {
			if hostAgentIdentifiersMatch(entry.ID, identifier) ||
				hostAgentIdentifiersMatch(entry.ReportHostID, identifier) ||
				hostAgentIdentifiersMatch(entry.AgentReportedID, identifier) {
				// A credential-scoped self-uninstall tombstone only blocks the removed
				// credential hash, never a replacement credential under the same ID.
				hashScopedSkip = true
			}
			continue
		}
		if removedHostAgentMatchesReport(entry, identifier, hostname, machineID, tokenID) {
			if m.removedHostIsAnotherMachine(entry, identifier, hostname) {
				continue
			}
			return entry, true
		}
	}

	if !hashScopedSkip {
		m.mu.RLock()
		removedAt, wasRemoved := m.removedHostAgents[identifier]
		m.mu.RUnlock()
		if wasRemoved {
			return models.RemovedHostAgent{
				ID:        identifier,
				RemovedAt: removedAt,
			}, true
		}
	}

	return models.RemovedHostAgent{}, false
}

// removedHostIsAnotherMachine reports whether a removal block that matches a
// report by token and machine ID belongs to a different record from the one the
// report resolved to. Cloned machines share both, and so does the record a
// renamed machine left under its old hostname, so removing one record must not
// stop the enrolled other from reporting.
func (m *Monitor) removedHostIsAnotherMachine(entry models.RemovedHostAgent, identifier, hostname string) bool {
	for _, removedID := range []string{entry.ID, entry.ReportHostID, entry.AgentReportedID} {
		if hostAgentIdentifiersMatch(removedID, identifier) {
			return false
		}
	}
	if strings.TrimSpace(entry.Hostname) == "" || hostAgentHostnamesMatch(entry.Hostname, hostname) {
		return false
	}
	// The other record vouches only for a report under its own hostname. After
	// a restart, a removed machine that changed hostname resolves to it too.
	if live, ok := m.hostByID(identifier); ok {
		return hostAgentHostnamesMatch(live.Hostname, hostname)
	}
	if m.hostContinuityStore == nil {
		return false
	}
	enrolled, ok := m.hostContinuityStore.Get(identifier)
	return ok && enrolled.RemovedAt.IsZero() && hostAgentHostnamesMatch(enrolled.Hostname, hostname)
}

// removedHostAgentForDockerReport returns the removal block of the host agent
// beside a Docker module. Removing a host agent also blocks its Docker host,
// but that block is kept in memory under the Docker host's own ID: a restart
// drops it, and a machine that changed hostname may resolve to another ID.
func (m *Monitor) removedHostAgentForDockerReport(report agentsdocker.Report, tokenRecord *config.APITokenRecord) (models.RemovedHostAgent, bool) {
	if tokenRecord == nil || m.hostContinuityStore == nil {
		return models.RemovedHostAgent{}, false
	}
	tokenID := strings.TrimSpace(tokenRecord.ID)
	removedAgents := m.state.GetRemovedHostAgents()
	if tokenID == "" || len(removedAgents) == 0 {
		return models.RemovedHostAgent{}, false
	}
	own, known := m.hostContinuityStore.SameMachine(tokenID, report.Host.MachineID, report.Host.Hostname)
	if known && own.RemovedAt.IsZero() {
		return models.RemovedHostAgent{}, false
	}
	for _, entry := range removedAgents {
		if known && entry.ID != own.HostID {
			// The removal of this very machine decides, not that of its clone.
			continue
		}
		if entry.TokenID != tokenID || !hostAgentIdentifiersMatch(entry.MachineID, report.Host.MachineID) ||
			(entry.RemovedTokenHash != "" && tokenRecord.Hash != "" && entry.RemovedTokenHash != tokenRecord.Hash) {
			continue
		}
		if removed, ok := m.hostContinuityStore.Get(entry.ID); ok && removed.DockerAllowed {
			continue
		}
		return entry, true
	}
	return models.RemovedHostAgent{}, false
}

// allowDockerBesideRemovedHostAgent lifts what removedHostAgentForDockerReport
// refuses for one Docker host. A clone's machine ID names the other machine, so
// only its own record ID stands for it. A Docker host known by another ID is
// found by the block the operator is answering.
func (m *Monitor) allowDockerBesideRemovedHostAgent(dockerHostID string) error {
	if m.hostContinuityStore == nil {
		return nil
	}
	for _, entry := range m.state.GetRemovedHostAgents() {
		_, cloned := m.clonedHostEntry(entry.ID)
		m.mu.RLock()
		blockedAs := m.dockerBlockedWithHostAgent[entry.ID]
		m.mu.RUnlock()
		if blockedAs != dockerHostID && !hostAgentIdentifiersMatch(entry.ID, dockerHostID) &&
			(cloned || (!hostAgentIdentifiersMatch(entry.MachineID, dockerHostID) &&
				!hostAgentIdentifiersMatch(entry.ReportHostID, dockerHostID) &&
				!hostAgentIdentifiersMatch(entry.AgentReportedID, dockerHostID))) {
			continue
		}
		if err := m.hostContinuityStore.AllowRemovedDocker(entry.ID); err != nil {
			return err
		}
		m.mu.Lock()
		delete(m.dockerBlockedWithHostAgent, entry.ID)
		m.mu.Unlock()
	}
	return nil
}

func removedHostAgentMatchesReport(entry models.RemovedHostAgent, identifier, hostname, machineID, tokenID string) bool {
	for _, persistedID := range []string{entry.ID, entry.ReportHostID, entry.AgentReportedID} {
		if hostAgentIdentifiersMatch(persistedID, identifier) {
			return true
		}
	}

	entryMachineID := sanitizeDockerHostSuffix(entry.MachineID)
	entryTokenID := strings.TrimSpace(entry.TokenID)
	if entryTokenID != "" || tokenID != "" {
		if entryTokenID == "" || tokenID == "" || entryTokenID != tokenID {
			return false
		}
		if entryMachineID != "" && machineID != "" && entryMachineID == machineID {
			return true
		}
		if !hostAgentHostnamesMatch(entry.Hostname, hostname) {
			return false
		}
		return entryMachineID == "" || machineID == "" || entryMachineID == machineID
	}

	return entryMachineID != "" &&
		machineID != "" &&
		entryMachineID == machineID &&
		hostAgentHostnamesMatch(entry.Hostname, hostname)
}

func removedHostAgentAllowsFreshReenroll(
	entry models.RemovedHostAgent,
	identifier string,
	report agentshost.Report,
	tokenRecord *config.APITokenRecord,
) bool {
	if tokenRecord == nil ||
		tokenRecord.CreatedAt.IsZero() ||
		!tokenRecord.CreatedAt.After(entry.RemovedAt) {
		return false
	}

	oldTokenID := strings.TrimSpace(entry.TokenID)
	newTokenID := strings.TrimSpace(tokenRecord.ID)
	if newTokenID == "" || (oldTokenID != "" && oldTokenID == newTokenID) {
		return false
	}

	hostname := strings.TrimSpace(report.Host.Hostname)
	if strings.TrimSpace(entry.Hostname) != "" &&
		hostname != "" &&
		!hostAgentHostnamesMatch(entry.Hostname, hostname) {
		return false
	}

	entryMachineID := sanitizeDockerHostSuffix(entry.MachineID)
	reportMachineID := sanitizeDockerHostSuffix(report.Host.MachineID)
	if entryMachineID != "" && reportMachineID != "" && !hostAgentIdentifiersMatch(entryMachineID, reportMachineID) {
		return false
	}

	persistedIDs := []string{
		entry.ID,
		entry.ReportHostID,
		entry.AgentReportedID,
		entry.MachineID,
	}
	reportedIDs := []string{
		identifier,
		report.Host.ID,
		report.Host.MachineID,
		report.Agent.ID,
	}
	for _, persistedID := range persistedIDs {
		for _, reportedID := range reportedIDs {
			if hostAgentIdentifiersMatch(persistedID, reportedID) {
				return true
			}
		}
	}
	return entryMachineID != "" &&
		reportMachineID != "" &&
		hostAgentIdentifiersMatch(entryMachineID, reportMachineID)
}

func hostAgentIdentifiersMatch(left, right string) bool {
	left = sanitizeDockerHostSuffix(left)
	right = sanitizeDockerHostSuffix(right)
	return left != "" && right != "" && strings.EqualFold(left, right)
}

// LinkHostAgent manually links a host agent to a specific PVE node.
// This is used when auto-linking can't disambiguate (e.g., multiple nodes with hostname "pve").
// After linking, the host agent's temperature/sensor data will appear on the correct node.
func (m *Monitor) LinkHostAgent(hostID, nodeID string) error {
	m.hostAgentLifecycleMu.Lock()
	defer m.hostAgentLifecycleMu.Unlock()
	hostID = strings.TrimSpace(hostID)
	nodeID = strings.TrimSpace(nodeID)
	if hostID == "" {
		return fmt.Errorf("host id is required")
	}
	if nodeID == "" {
		return fmt.Errorf("node id is required")
	}

	restoreSplit, err := m.liftNodeAgentSplit(hostID, nodeID)
	if err != nil {
		return fmt.Errorf("link host agent %q to node %q: %w", hostID, nodeID, err)
	}
	if err := m.state.SetHostNodeLinkIntent(hostID, nodeID, m.persistNodeLinkIntents); err != nil {
		if restoreErr := restoreSplit(); restoreErr != nil {
			log.Error().Err(restoreErr).
				Str("hostID", hostID).
				Str("nodeID", nodeID).
				Msg("Failed to restore the operator's split after the manual node link failed")
		}
		return fmt.Errorf("link host agent %q to node %q: %w", hostID, nodeID, err)
	}

	log.Info().
		Str("hostID", hostID).
		Str("nodeID", nodeID).
		Msg("Manually linked host agent to PVE node")

	return nil
}

// nodeAgentSplitStore is the resource store holding the operator's
// node<->agent splits (unifiedresources.MonitorAdapter).
type nodeAgentSplitStore interface {
	ProxmoxNodeAgentSplitConfirmed(node models.Node, host models.Host) (bool, error)
	LiftProxmoxNodeAgentSplit(node models.Node, host models.Host) ([]unifiedresources.ResourceExclusion, error)
	RestoreProxmoxNodeAgentSplit(removed []unifiedresources.ResourceExclusion) error
}

func (m *Monitor) nodeAgentSplitStore() nodeAgentSplitStore {
	m.mu.RLock()
	defer m.mu.RUnlock()
	store, _ := m.resourceStore.(nodeAgentSplitStore)
	return store
}

// liftNodeAgentSplit removes an operator split between the node and the
// agent (resources API unlink or report-merge) before a manual link is
// recorded. The link is the newer decision, and the registry's rows and the
// state's hold-back both read the split from the resource store, so leaving
// it would keep the pair apart in both despite the link. The returned
// restore records the split again, for a link that then fails to persist.
func (m *Monitor) liftNodeAgentSplit(hostID, nodeID string) (restore func() error, err error) {
	restore = func() error { return nil }
	store := m.nodeAgentSplitStore()
	if store == nil {
		return restore, nil
	}
	host, hostFound := m.state.GetHost(hostID)
	node, nodeFound := m.state.GetNode(nodeID)
	if !hostFound || !nodeFound {
		// SetHostNodeLinkIntent reports the missing record.
		return restore, nil
	}
	removed, err := store.LiftProxmoxNodeAgentSplit(node, host)
	if err != nil {
		return restore, fmt.Errorf("lift the operator's split: %w", err)
	}
	if len(removed) > 0 {
		log.Info().
			Str("hostID", hostID).
			Str("nodeID", nodeID).
			Int("exclusionsRemoved", len(removed)).
			Msg("Manual node link replaced the operator's split of the node and agent")
	}
	return func() error { return store.RestoreProxmoxNodeAgentSplit(removed) }, nil
}

// nodeAgentSplitConfirmed reports whether the resource store's latest
// decisions split the node from host's agent; an unreadable store confirms
// nothing.
func (m *Monitor) nodeAgentSplitConfirmed(nodeID string, host models.Host) bool {
	store := m.nodeAgentSplitStore()
	if store == nil {
		return false
	}
	node, ok := m.state.GetNode(nodeID)
	if !ok {
		return false
	}
	split, err := store.ProxmoxNodeAgentSplitConfirmed(node, host)
	if err != nil {
		log.Warn().Err(err).
			Str("hostID", host.ID).
			Str("nodeID", nodeID).
			Msg("Could not read the operator's node and agent split; keeping the manual node link")
		return false
	}
	return split
}

// UnlinkHostAgent removes the link between a host agent and its PVE node.
// The agent will continue to report but will appear in the Managed Agents table
// instead of being merged with the PVE node in the Dashboard.
func (m *Monitor) UnlinkHostAgent(hostID string) error {
	m.hostAgentLifecycleMu.Lock()
	defer m.hostAgentLifecycleMu.Unlock()
	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return fmt.Errorf("host id is required")
	}

	if err := m.state.SetHostNodeLinkIntent(hostID, "", m.persistNodeLinkIntents); err != nil {
		return err
	}

	log.Info().
		Str("hostID", hostID).
		Msg("Unlinked host agent from PVE node")

	return nil
}

// HostAgentConfig represents server-side configuration for a host agent.
type HostAgentConfig struct {
	CommandsEnabled *bool                               `json:"commandsEnabled,omitempty"` // nil = use agent default
	Settings        map[string]interface{}              `json:"settings,omitempty"`        // Merged profile settings
	DesiredConfig   *remoteconfig.DesiredConfigMetadata `json:"desiredConfig,omitempty"`
	IssuedAt        *time.Time                          `json:"issuedAt,omitempty"`
	ExpiresAt       *time.Time                          `json:"expiresAt,omitempty"`
	Signature       string                              `json:"signature,omitempty"`
}

// GetHostAgentConfig returns the server-side configuration for a host agent.
// The agent can poll this to apply remote config overrides.
// Uses in-memory caching to avoid disk I/O on every agent report (refs #1094).
// GetHostAgentConfigWithOwner returns the host's desired config together with
// the live/continuity owner snapshot bound to the same ownership revision. If
// host ownership changed across the config read, ok is false so callers fail closed.
func (m *Monitor) GetHostAgentConfigWithOwner(hostID string) (HostAgentConfig, models.Host, bool) {
	hostID = strings.TrimSpace(hostID)
	if m == nil || hostID == "" {
		return HostAgentConfig{}, models.Host{}, false
	}
	snapshotOwner := func() (models.Host, bool) {
		if live, ok := m.hostByID(hostID); ok {
			return live, true
		}
		if m.hostContinuityStore != nil {
			if entry, ok := m.hostContinuityStore.Get(hostID); ok && entry.RemovedAt.IsZero() {
				return hostFromContinuityEntry(entry), true
			}
		}
		return models.Host{}, false
	}
	before, okBefore := snapshotOwner()
	cfg := m.GetHostAgentConfig(hostID)
	after, okAfter := snapshotOwner()
	if !okBefore || !okAfter {
		return HostAgentConfig{}, models.Host{}, false
	}
	if strings.TrimSpace(before.TokenID) != strings.TrimSpace(after.TokenID) ||
		strings.TrimSpace(before.TokenHash) != strings.TrimSpace(after.TokenHash) {
		return HostAgentConfig{}, models.Host{}, false
	}
	return cfg, after, true
}

func (m *Monitor) GetHostAgentConfig(hostID string) HostAgentConfig {
	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return HostAgentConfig{}
	}

	cfg := HostAgentConfig{}

	// 1. Load Host Metadata (CommandsEnabled) - fail closed to disabled if
	// refreshing current policy from disk fails after another monitor updated it.
	if m.hostMetadataStore != nil {
		meta, err := m.hostMetadataStore.GetChecked(hostID)
		if err != nil {
			disabled := false
			cfg.CommandsEnabled = &disabled
		} else if meta != nil {
			if meta.CommandsEnablePendingAuth {
				disabled := false
				cfg.CommandsEnabled = &disabled
			} else {
				cfg.CommandsEnabled = meta.CommandsEnabled
			}
		}
	}

	// 2. Load Profile Configuration from cache
	if m.persistence != nil {
		profiles, assignments := m.getAgentProfileCache()

		var profileID string
		for _, a := range assignments {
			if a.AgentID == hostID {
				profileID = a.ProfileID
				break
			}
		}

		if profileID != "" {
			for _, p := range profiles {
				if p.ID == profileID {
					cfg.Settings = p.MergedConfig(profiles)
					break
				}
			}
		}
	}

	// 3. Externally probed availability targets assigned to this agent. Each
	// agent only ever sees its own assignments because the payload is built
	// from this hostID.
	if targets := m.availabilityProbeTargetsForAgent(hostID); len(targets) > 0 {
		if cfg.Settings == nil {
			cfg.Settings = map[string]interface{}{}
		}
		cfg.Settings["availabilityTargets"] = targets
	}

	return attachDesiredConfigMetadata(cfg)
}

func attachDesiredConfigMetadata(cfg HostAgentConfig) HostAgentConfig {
	metadata, err := remoteconfig.BuildDesiredConfigMetadata(cfg.CommandsEnabled, cfg.Settings)
	if err != nil {
		log.Warn().Err(err).Msg("failed to build host agent desired config metadata")
		return cfg
	}
	cfg.DesiredConfig = &metadata
	return cfg
}

// getAgentProfileCache returns cached profiles and assignments, refreshing if stale.
func (m *Monitor) getAgentProfileCache() ([]models.AgentProfile, []models.AgentProfileAssignment) {
	now := time.Now()

	// Fast path: check if cache is valid
	m.agentProfileCacheMu.RLock()
	cache := m.agentProfileCache
	if cache != nil && now.Sub(cache.loadedAt) < agentProfileCacheTTL {
		profiles := cache.profiles
		assignments := cache.assignments
		m.agentProfileCacheMu.RUnlock()
		return profiles, assignments
	}
	m.agentProfileCacheMu.RUnlock()

	// Slow path: reload from disk
	m.agentProfileCacheMu.Lock()
	defer m.agentProfileCacheMu.Unlock()

	// Double-check after acquiring write lock
	if m.agentProfileCache != nil && now.Sub(m.agentProfileCache.loadedAt) < agentProfileCacheTTL {
		return m.agentProfileCache.profiles, m.agentProfileCache.assignments
	}

	var profiles []models.AgentProfile
	var assignments []models.AgentProfileAssignment

	if loadedAssignments, err := m.persistence.LoadAgentProfileAssignments(); err != nil {
		log.Warn().Err(err).Msg("failed to load agent profile assignments for cache")
	} else {
		assignments = loadedAssignments
	}

	if loadedProfiles, err := m.persistence.LoadAgentProfiles(); err != nil {
		log.Warn().Err(err).Msg("failed to load agent profiles for cache")
	} else {
		profiles = loadedProfiles
	}

	m.agentProfileCache = &agentProfileCacheEntry{
		profiles:    profiles,
		assignments: assignments,
		loadedAt:    now,
	}

	return profiles, assignments
}

// InvalidateAgentProfileCache clears the agent profile cache, forcing a reload on next access.
// Call this when profiles or assignments are modified.
func (m *Monitor) InvalidateAgentProfileCache() {
	m.agentProfileCacheMu.Lock()
	m.agentProfileCache = nil
	m.agentProfileCacheMu.Unlock()
}

// UpdateHostAgentConfig updates the server-side configuration for a host agent.
// This allows the UI to remotely enable/disable features on agents.
func (m *Monitor) UpdateHostAgentConfig(hostID string, commandsEnabled *bool) error {
	return m.UpdateHostAgentConfigPendingAuth(hostID, commandsEnabled, false)
}

func (m *Monitor) UpdateHostAgentConfigPendingAuth(hostID string, commandsEnabled *bool, pendingAuth bool) error {
	return m.UpdateHostAgentConfigPendingAuthForToken(hostID, commandsEnabled, pendingAuth, "", "")
}

func (m *Monitor) UpdateHostAgentConfigPendingAuthForToken(hostID string, commandsEnabled *bool, pendingAuth bool, tokenID, tokenHash string) error {
	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return fmt.Errorf("host id is required")
	}

	if m.hostMetadataStore == nil {
		return fmt.Errorf("host metadata store not initialized")
	}

	if err := m.hostMetadataStore.SetCommandsEnabledPendingAuthForToken(hostID, commandsEnabled, pendingAuth, tokenID, tokenHash); err != nil {
		return fmt.Errorf("failed to save host config: %w", err)
	}

	log.Info().
		Str("hostId", hostID).
		Interface("commandsEnabled", commandsEnabled).
		Bool("pendingAuth", pendingAuth).
		Msg("Host agent config updated")

	return nil
}

func (m *Monitor) FinalizeHostCommandsEnablePendingAuth(hostID, tokenID, tokenHash string, enabled bool) (bool, error) {
	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return false, fmt.Errorf("host id is required")
	}
	if m == nil || m.hostMetadataStore == nil {
		return false, fmt.Errorf("host metadata store not initialized")
	}
	return m.hostMetadataStore.FinalizeCommandsEnabledPendingAuth(hostID, tokenID, tokenHash, enabled)
}

func (m *Monitor) GetHostCommandsEnablePendingAuth(hostID string) (pending bool, tokenID string, tokenHash string) {
	hostID = strings.TrimSpace(hostID)
	if hostID == "" || m == nil || m.hostMetadataStore == nil {
		return false, "", ""
	}
	meta := m.hostMetadataStore.Get(hostID)
	if meta == nil || !meta.CommandsEnablePendingAuth {
		return false, "", ""
	}
	return true, meta.CommandsEnablePendingTokenID, meta.CommandsEnablePendingTokenHash
}

func (m *Monitor) IsHostCommandsEnablePendingAuth(hostID string) bool {
	pending, _, _ := m.GetHostCommandsEnablePendingAuth(hostID)
	return pending
}

func (m *Monitor) BeginInstallTokenCommandsEnablePendingAuth(hostID string, enabled bool, tokenID, tokenHash string) (bool, error) {
	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return false, fmt.Errorf("host id is required")
	}
	if m == nil || m.hostMetadataStore == nil {
		return false, fmt.Errorf("host metadata store not initialized")
	}
	return m.hostMetadataStore.BeginInstallTokenCommandsEnablePendingAuth(hostID, enabled, tokenID, tokenHash)
}

func (m *Monitor) IsInstallTokenSupersededForHost(hostID, tokenID, tokenHash string) bool {
	hostID = strings.TrimSpace(hostID)
	if hostID == "" || m == nil || m.hostMetadataStore == nil {
		return false
	}
	return m.hostMetadataStore.IsInstallTokenSuperseded(hostID, tokenID, tokenHash)
}

// HideDockerHost marks a docker host as hidden without removing it from state.
// Hidden hosts will not be shown in the frontend but will continue to accept updates.
func (m *Monitor) HideDockerHost(hostID string) (models.DockerHost, error) {
	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return models.DockerHost{}, fmt.Errorf("docker host id is required")
	}
	hostID = m.canonicalDockerHostID(hostID)

	host, ok := m.state.SetDockerHostHidden(hostID, true)
	if !ok {
		return models.DockerHost{}, fmt.Errorf("docker host %q not found", hostID)
	}

	log.Info().
		Str("dockerHost", host.Hostname).
		Str("dockerHostID", hostID).
		Msg("Docker host hidden from view")

	return host, nil
}

// UnhideDockerHost marks a docker host as visible again.
func (m *Monitor) UnhideDockerHost(hostID string) (models.DockerHost, error) {
	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return models.DockerHost{}, fmt.Errorf("docker host id is required")
	}
	hostID = m.canonicalDockerHostID(hostID)

	host, ok := m.state.SetDockerHostHidden(hostID, false)
	if !ok {
		return models.DockerHost{}, fmt.Errorf("docker host %q not found", hostID)
	}

	// Clear removal tracking if it was marked as removed
	m.mu.Lock()
	delete(m.removedDockerHosts, hostID)
	m.mu.Unlock()

	log.Info().
		Str("dockerHost", host.Hostname).
		Str("dockerHostID", hostID).
		Msg("Docker host unhidden")

	return host, nil
}

// MarkDockerHostPendingUninstall marks a docker host as pending uninstall.
// This is used when the user has run the uninstall command and is waiting for the host to go offline.
func (m *Monitor) MarkDockerHostPendingUninstall(hostID string) (models.DockerHost, error) {
	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return models.DockerHost{}, fmt.Errorf("docker host id is required")
	}
	hostID = m.canonicalDockerHostID(hostID)

	host, ok := m.state.SetDockerHostPendingUninstall(hostID, true)
	if !ok {
		return models.DockerHost{}, fmt.Errorf("docker host %q not found", hostID)
	}

	log.Info().
		Str("dockerHost", host.Hostname).
		Str("dockerHostID", hostID).
		Msg("Docker host marked as pending uninstall")

	return host, nil
}

// SetDockerHostCustomDisplayName updates the custom display name for a docker host.
func (m *Monitor) SetDockerHostCustomDisplayName(hostID string, customName string) (models.DockerHost, error) {
	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return models.DockerHost{}, fmt.Errorf("docker host id is required")
	}
	hostID = m.canonicalDockerHostID(hostID)

	customName = strings.TrimSpace(customName)

	// Persist to Docker metadata store first without discarding independently
	// authored URL or notes metadata.
	hostMeta := m.dockerMetadataStore.GetHostMetadata(hostID)
	if hostMeta == nil {
		hostMeta = &config.DockerHostMetadata{}
	}
	hostMeta.CustomDisplayName = customName
	if err := m.dockerMetadataStore.SetHostMetadata(hostID, hostMeta); err != nil {
		log.Error().Err(err).Str("hostID", hostID).Msg("failed to persist Docker host metadata")
		return models.DockerHost{}, fmt.Errorf("failed to persist custom display name: %w", err)
	}

	// Update in-memory state
	host, ok := m.state.SetDockerHostCustomDisplayName(hostID, customName)
	if !ok {
		return models.DockerHost{}, fmt.Errorf("docker host %q not found", hostID)
	}
	// Publish now, so the broadcast after a save carries the new name.
	m.updateResourceStore(m.currentStateWithScope())

	log.Info().
		Str("dockerHost", host.Hostname).
		Str("dockerHostID", hostID).
		Str("customDisplayName", customName).
		Msg("Docker host custom display name updated")

	return host, nil
}

// lookupRemovedDockerHost reports whether any of the presented Docker host
// identities is blocked by a deliberate removal, returning the blocked entry's
// ID and removal time. It consults the in-memory map first and the persisted
// store second: the map resets on restart while the persisted entry keeps
// blocking (#1581), so memory absence alone must not admit a blocked host.
// Removing a probed guest's row covers that guest on any node, since a row can
// outlive the node its ID names.
func (m *Monitor) lookupRemovedDockerHost(ids []string) (string, time.Time, bool) {
	m.mu.RLock()
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if ts, ok := m.removedDockerHosts[id]; ok {
			m.mu.RUnlock()
			return id, ts, true
		}
	}
	m.mu.RUnlock()

	for _, entry := range m.state.GetRemovedDockerHosts() {
		entryID := strings.TrimSpace(entry.ID)
		if entryID == "" {
			continue
		}
		for _, id := range ids {
			if strings.TrimSpace(id) == entryID || sameProbedDockerGuest(id, entryID) {
				return entryID, entry.RemovedAt, true
			}
		}
	}
	return "", time.Time{}, false
}

// AllowDockerHostReenroll removes a host ID from the removal blocklist so it can report again.
func (m *Monitor) AllowDockerHostReenroll(hostID string) error {
	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return fmt.Errorf("docker host id is required")
	}
	// The removed host agent beside it blocks its reports too
	// (removedHostAgentForDockerReport), also when no block of its own is left.
	if err := m.allowDockerBesideRemovedHostAgent(hostID); err != nil {
		return fmt.Errorf("allow docker host %q beside its removed host agent: %w", hostID, err)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, resolvedHostID, found := m.resolveDockerCommandHostLocked(hostID); found {
		hostID = resolvedHostID
	}

	// The in-memory map resets on restart while the persisted entry keeps
	// blocking reports, so the persisted store must be checked and cleared
	// independently of memory presence (#1581).
	_, existsInMemory := m.removedDockerHosts[hostID]
	existsInState := false
	for _, entry := range m.state.GetRemovedDockerHosts() {
		if strings.TrimSpace(entry.ID) == hostID {
			existsInState = true
			break
		}
	}

	if !existsInMemory && !existsInState {
		event := log.Info().
			Str("dockerHostID", hostID)
		if host, found := m.stateDockerHostByIDLocked(hostID); found {
			event = event.Str("dockerHost", host.Hostname)
		}
		event.Msg("allow re-enroll requested but host was not blocked; ignoring")
		return nil
	}

	delete(m.removedDockerHosts, hostID)
	if cmd, exists := m.dockerCommands[hostID]; exists {
		delete(m.dockerCommandIndex, cmd.status.ID)
		delete(m.dockerCommands, hostID)
	}
	m.state.SetDockerHostCommand(hostID, nil)
	m.state.RemoveRemovedDockerHost(hostID)

	log.Info().
		Str("dockerHostID", hostID).
		Msg("Docker host removal block cleared; host may report again")

	return nil
}

// GetDockerHost retrieves a docker host by identifier if present in state.
func (m *Monitor) GetDockerHost(hostID string) (models.DockerHost, bool) {
	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return models.DockerHost{}, false
	}
	hostID = m.canonicalDockerHostID(hostID)

	return m.state.GetDockerHost(hostID)
}

// GetDockerHosts returns a point-in-time snapshot of all Docker hosts Pulse knows about.
func (m *Monitor) GetDockerHosts() []models.DockerHost {
	if m == nil || m.state == nil {
		return nil
	}
	return m.state.GetDockerHosts()
}

func (m *Monitor) canonicalDockerHostID(hostID string) string {
	hostID = normalizeDockerHostID(hostID)
	if hostID == "" {
		return ""
	}

	if _, resolvedHostID, found := m.resolveDockerHostView(hostID); found {
		return resolvedHostID
	}

	return hostID
}

func (m *Monitor) resolveDockerHostView(hostID string) (*unifiedresources.DockerHostView, string, bool) {
	hostID = normalizeDockerHostID(hostID)
	if hostID == "" {
		return nil, "", false
	}

	readState := m.GetUnifiedReadStateOrSnapshot()
	if readState == nil {
		return nil, "", false
	}

	for _, host := range readState.DockerHosts() {
		if host == nil {
			continue
		}
		candidateID := normalizeDockerHostID(host.ID())
		sourceID := normalizeDockerHostID(host.HostSourceID())
		if hostID != candidateID && hostID != sourceID {
			continue
		}
		if sourceID == "" {
			sourceID = candidateID
		}
		if sourceID == "" {
			return nil, "", false
		}
		return host, sourceID, true
	}

	return nil, "", false
}

// Only report admission uses this temporary registry. Full publication and
// consumer read paths keep the complete snapshot and canonical inventory.
func (m *Monitor) snapshotBackedAgentLookupReadState() unifiedresources.ReadState {
	if m == nil || m.state == nil {
		return nil
	}

	registry := unifiedresources.NewRegistry(nil)
	thresholds := m.resourceStaleThresholds()
	registry.IngestSnapshotWithStaleThresholds(m.state.GetAgentLookupSnapshot(), thresholds)
	return unifiedresources.NewMonitorAdapterWithStaleThresholds(registry, thresholds)
}

// previousHostReportView finds the prior agent row that a host report without
// its own token record inherits token details from. A report that carries a
// token record never reads that row, so it builds no lookup registry.
func (m *Monitor) previousHostReportView(
	identifier string,
	tokenRecord *config.APITokenRecord,
) (*unifiedresources.HostView, bool) {
	if tokenRecord != nil {
		return nil, false
	}
	readState := m.snapshotBackedAgentLookupReadState()
	if readState == nil {
		return nil, false
	}
	for _, candidate := range readState.Hosts() {
		if candidate != nil && candidate.AgentID() == identifier {
			return candidate, true
		}
	}
	return nil, false
}

func (m *Monitor) hostContinuitySince(now time.Time) time.Time {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	return now.Add(-hostContinuityRetention)
}

func hostTokenBindingKey(tokenID, hostname string) string {
	tokenID = strings.TrimSpace(tokenID)
	hostname = strings.TrimSpace(hostname)
	if tokenID == "" || hostname == "" {
		return ""
	}
	return fmt.Sprintf("%s:%s", tokenID, hostname)
}

// hostTokenBindingMachineSeparator splits the hostname and machine-ID parts of
// a machine-qualified binding key. The unit separator cannot appear in a
// hostname or /etc/machine-id value.
const hostTokenBindingMachineSeparator = "\x1f"

// hostTokenMachineBindingKey qualifies the token+hostname binding with the
// reporting machine's identity. Two standalone sites reusing one short
// hostname and one shared install token are distinct machines and must hold
// distinct binding slots (#1753); a report without a machine ID keeps the
// legacy token+hostname key.
func hostTokenMachineBindingKey(tokenID, hostname, machineID string) string {
	base := hostTokenBindingKey(tokenID, hostname)
	if base == "" {
		return ""
	}
	machineID = strings.TrimSpace(machineID)
	if machineID == "" {
		return base
	}
	return base + hostTokenBindingMachineSeparator + machineID
}

// splitHostTokenBindingRemainder decomposes the part of a binding key after
// "tokenID:" into its hostname and optional machine-ID components.
func splitHostTokenBindingRemainder(remainder string) (hostname, machineID string) {
	if at := strings.Index(remainder, hostTokenBindingMachineSeparator); at >= 0 {
		return strings.TrimSpace(remainder[:at]), strings.TrimSpace(remainder[at+len(hostTokenBindingMachineSeparator):])
	}
	return strings.TrimSpace(remainder), ""
}

func lookupHostTokenBinding(bindings map[string]string, tokenID, hostname, machineID string) string {
	if len(bindings) == 0 {
		return ""
	}

	machineID = strings.TrimSpace(machineID)
	if machineID != "" {
		if machineKey := hostTokenMachineBindingKey(tokenID, hostname, machineID); machineKey != "" {
			if boundID := strings.TrimSpace(bindings[machineKey]); boundID != "" {
				return boundID
			}
		}
	}

	bindingKey := hostTokenBindingKey(tokenID, hostname)
	if bindingKey == "" {
		return ""
	}
	if boundID := strings.TrimSpace(bindings[bindingKey]); boundID != "" {
		return boundID
	}

	prefix := strings.TrimSpace(tokenID) + ":"
	for key, boundID := range bindings {
		boundID = strings.TrimSpace(boundID)
		if boundID == "" || !strings.HasPrefix(key, prefix) {
			continue
		}
		boundHostname, boundMachineID := splitHostTokenBindingRemainder(strings.TrimPrefix(key, prefix))
		if !hostAgentHostnamesMatch(boundHostname, hostname) {
			continue
		}
		// A binding qualified with a different machine's identity belongs to
		// another physical host that happens to share this hostname (#1753).
		if machineID != "" && boundMachineID != "" && !strings.EqualFold(boundMachineID, machineID) {
			continue
		}
		return boundID
	}
	return ""
}

// hostTokenBindingMachineConflict reports whether adopting boundID would fold
// this report into a host record that demonstrably belongs to a different
// machine: the record's machine ID and the report's machine ID are both known
// and disagree. Same-machine reinstalls (equal or missing machine IDs) keep
// the binding so host identity stays stable (#1753).
func hostTokenBindingMachineConflict(hosts []models.Host, boundID, machineID string) bool {
	boundID = strings.TrimSpace(boundID)
	machineID = strings.TrimSpace(machineID)
	if boundID == "" || machineID == "" {
		return false
	}
	for _, candidate := range hosts {
		if strings.TrimSpace(candidate.ID) != boundID {
			continue
		}
		boundMachine := strings.TrimSpace(candidate.MachineID)
		return boundMachine != "" && !strings.EqualFold(boundMachine, machineID)
	}
	return false
}

func hostAgentHostnamesMatch(left, right string) bool {
	left = strings.TrimSpace(left)
	right = strings.TrimSpace(right)
	if left == "" || right == "" {
		return false
	}
	return strings.EqualFold(left, right) || unifiedresources.HostnamesEquivalent(left, right)
}

func (m *Monitor) matchPersistedHostContinuity(
	report agentshost.Report,
	tokenRecord *config.APITokenRecord,
) (config.HostContinuityEntry, bool) {
	if m == nil || m.hostContinuityStore == nil {
		return config.HostContinuityEntry{}, false
	}

	tokenID := ""
	if tokenRecord != nil {
		tokenID = tokenRecord.ID
	}

	return m.hostContinuityStore.Match(
		report.Host.ID,
		report.Host.MachineID,
		report.Agent.ID,
		report.Host.Hostname,
		tokenID,
		m.hostContinuitySince(time.Now().UTC()),
	)
}

func hostContinuityDeniesToken(
	entry config.HostContinuityEntry,
	tokenRecord *config.APITokenRecord,
) bool {
	if tokenRecord == nil {
		return false
	}
	tokenID := strings.TrimSpace(tokenRecord.ID)
	if tokenID == "" {
		return false
	}
	for _, deniedTokenID := range entry.DeniedTokenIDs {
		if strings.TrimSpace(deniedTokenID) == tokenID {
			return true
		}
	}
	return false
}

// persistedHostHeldByAnotherToken returns the persisted record of a host
// identity that last reported under a token other than tokenID. Live state
// loses agent-reported hosts across monitor reloads and restarts until the
// next report lands, and the continuity record is then the only trace of which
// token holds the identity. A removal tombstone is left to the removal block.
func (m *Monitor) persistedHostHeldByAnotherToken(hostID, tokenID string) (models.Host, bool) {
	if m == nil || m.hostContinuityStore == nil {
		return models.Host{}, false
	}
	entry, ok := m.hostContinuityStore.Get(hostID)
	if !ok || !entry.RemovedAt.IsZero() {
		return models.Host{}, false
	}
	ownerTokenID := strings.TrimSpace(entry.TokenID)
	if ownerTokenID == "" || ownerTokenID == strings.TrimSpace(tokenID) {
		return models.Host{}, false
	}
	return hostFromContinuityEntry(entry), true
}

// forkedHostIdentifier derives the identity a token reports under when the
// identity it names is held by another token's host. The derivation is stable,
// so the token keeps the same fork across reports and restarts.
func forkedHostIdentifier(tokenID, hostname, hostID string) string {
	seed := strings.Join([]string{tokenID, hostname, hostID}, "|")
	sum := sha1.Sum([]byte(seed))
	return forkedHostIdentifierPrefix(hostID) + hex.EncodeToString(sum[:4])
}

func forkedHostIdentifierPrefix(hostID string) string {
	base := hostID
	if base == "" {
		base = "agent"
	}
	if len(base) > 40 {
		base = base[:40]
	}
	return base + "-"
}

// forkBaseEntry returns the enrolled record that fork's ID was derived from
// (forkedHostIdentifier) because both report one machine ID under one token.
func (m *Monitor) forkBaseEntry(fork config.HostContinuityEntry) (config.HostContinuityEntry, bool) {
	for _, base := range m.hostContinuityStore.RecentEntries(time.Time{}) {
		if base.HostID != fork.HostID && base.TokenID != "" && base.TokenID == fork.TokenID &&
			hostAgentIdentifiersMatch(base.MachineID, fork.MachineID) &&
			!hostAgentHostnamesMatch(base.Hostname, fork.Hostname) &&
			strings.HasPrefix(fork.HostID, forkedHostIdentifierPrefix(base.HostID)) {
			return base, true
		}
	}
	return config.HostContinuityEntry{}, false
}

// hostSharesMachineID reports whether the record this report resolved to is one
// of two cloned machines rather than a renamed one. A renamed machine never
// reports under its old hostname again, so any record of the machine ID under
// another hostname having reported between two of its own proves two machines.
// While the base record is enrolled, only an unproven record can give proof, so
// renaming the first of two clones still settles once its old record is silent.
func (m *Monitor) hostSharesMachineID(identifier string, receivedAt time.Time) bool {
	if m.hostContinuityStore == nil {
		return false
	}
	prior, ok := m.hostContinuityStore.Get(identifier)
	if !ok || prior.SharesMachineID {
		return ok
	}
	if hostAgentIdentifiersMatch(identifier, prior.ReportHostID) ||
		receivedAt.Sub(prior.LastSeen) > hostAgentHealthWindow(prior.IntervalSeconds) {
		return false
	}
	base, hasBase := m.forkBaseEntry(prior)
	for _, other := range m.hostContinuityStore.RecentEntries(prior.LastSeen) {
		if !other.LastSeen.After(prior.LastSeen) || other.TokenID == "" || other.TokenID != prior.TokenID ||
			!hostAgentIdentifiersMatch(other.MachineID, prior.MachineID) ||
			hostAgentHostnamesMatch(other.Hostname, prior.Hostname) {
			continue
		}
		if strings.HasPrefix(other.HostID, forkedHostIdentifierPrefix(prior.HostID)) {
			// The other was split from this record, so it is the clone.
			continue
		}
		if hasBase && other.SharesMachineID && other.HostID != base.HostID {
			// Known to be a machine of its own, so its report does not say
			// whether this one is the base machine under a new hostname.
			continue
		}
		return true
	}
	return false
}

// removedCloneBlocks reports whether a clone with this machine ID was removed
// and is still blocked. A new hostname may then be the removed machine's, so it
// must not retire the record of the other machine for being silent.
func (m *Monitor) removedCloneBlocks(tokenID, machineID string) bool {
	for _, removed := range m.state.GetRemovedHostAgents() {
		if removed.TokenID == tokenID && hostAgentIdentifiersMatch(removed.MachineID, machineID) {
			if _, cloned := m.clonedHostEntry(removed.ID); cloned {
				return true
			}
		}
	}
	return false
}

// renamedHostRecord returns the record a machine left under its previous
// hostname, once it has been silent long enough to prove the rename. After a
// restart that record is only in the continuity store, and silence counts from
// the restart: before it, Pulse was not listening.
func (m *Monitor) renamedHostRecord(hosts []models.Host, boundID, baseID, tokenID, machineID, hostname string, now time.Time) (models.Host, bool) {
	var bound config.HostContinuityEntry
	if m.hostContinuityStore != nil {
		bound, _ = m.hostContinuityStore.Get(boundID)
	}
	if bound.SharesMachineID || m.removedCloneBlocks(tokenID, machineID) {
		return models.Host{}, false
	}
	if stale, ok := hostRenameHealSource(hosts, baseID, tokenID, machineID, hostname, now); ok || bound.HostID == "" {
		return stale, ok
	}
	if hostAgentIdentifiersMatch(boundID, bound.ReportHostID) {
		// An ordinary machine, on the ID it reports.
		return models.Host{}, false
	}
	base, ok := m.forkBaseEntry(bound)
	if !ok {
		return models.Host{}, false
	}
	for _, host := range hosts {
		if host.ID == base.HostID {
			return hostRenameHealSource(hosts, base.HostID, tokenID, machineID, hostname, now)
		}
	}
	if base.LastSeen.Before(m.startTime) {
		base.LastSeen = m.startTime
	}
	return hostRenameHealSource([]models.Host{hostFromContinuityEntry(base)}, base.HostID, tokenID, machineID, hostname, now)
}

// establishedForkID returns the record this machine already has when baseID,
// the ID its report asks for, is held by a machine under another hostname.
// Token bindings and live hosts do not survive a restart, so without it the
// first of two clones to report would take the other's record.
func (m *Monitor) establishedForkID(hosts []models.Host, baseID, tokenID, machineID, hostname string) (string, bool) {
	if m.hostContinuityStore == nil {
		return "", false
	}
	own, ok := m.hostContinuityStore.SameMachine(tokenID, machineID, hostname)
	if !ok || own.HostID == baseID {
		return "", false
	}
	for _, host := range hosts {
		if host.ID == baseID {
			return own.HostID, !hostAgentHostnamesMatch(host.Hostname, hostname)
		}
	}
	holder, held := m.hostContinuityStore.Get(baseID)
	return own.HostID, !held || !hostAgentHostnamesMatch(holder.Hostname, hostname)
}

// MatchHostConfigContinuity resolves a host identity for agent config fetches
// from the persisted continuity store. Live state loses agent-reported hosts
// across monitor reloads and restarts until the next report lands, and config
// fetches in that window 404ed with a valid token (#1570). Mirrors the live
// resolution semantics: a report-scoped token resolves by its binding, a
// manage-scoped (or absent) token resolves by host ID.
func (m *Monitor) MatchHostConfigContinuity(agentID, tokenID string) (models.Host, bool) {
	if m == nil || m.hostContinuityStore == nil {
		return models.Host{}, false
	}
	agentID = strings.TrimSpace(agentID)
	tokenID = strings.TrimSpace(tokenID)

	// RecentEntries is sorted newest-first, so the first match wins.
	for _, entry := range m.hostContinuityStore.RecentEntries(m.hostContinuitySince(time.Now().UTC())) {
		if tokenID != "" {
			if strings.TrimSpace(entry.TokenID) != tokenID {
				continue
			}
		} else if agentID == "" ||
			(!hostAgentIdentifiersMatch(entry.HostID, agentID) &&
				!hostAgentIdentifiersMatch(entry.ReportHostID, agentID) &&
				!hostAgentIdentifiersMatch(entry.AgentReportedID, agentID) &&
				!hostAgentIdentifiersMatch(entry.MachineID, agentID)) {
			continue
		}
		return models.Host{
			ID:          entry.HostID,
			Hostname:    entry.Hostname,
			DisplayName: entry.DisplayName,
			MachineID:   entry.MachineID,
			TokenID:     entry.TokenID,
			TokenHash:   strings.TrimSpace(entry.TokenHash),
			Platform:    entry.Platform,
			IsLegacy:    entry.IsLegacy,
		}, true
	}

	return models.Host{}, false
}

// persistedNodeLinkTarget is the node a report persists as the agent's link.
// A manual link an operator split holds back in state keeps its node in the
// persisted intent: only a split the store confirms ends it (ApplyHostReport).
func persistedNodeLinkTarget(store *config.HostContinuityStore, host models.Host) string {
	linkedNodeID := strings.TrimSpace(host.LinkedNodeID)
	if linkedNodeID == "" && host.NodeLinkSource == "manual" && store != nil {
		if prior, ok := store.Get(host.ID); ok && prior.NodeLinkSource == "manual" {
			return prior.LinkedNodeID
		}
	}
	return linkedNodeID
}

func (m *Monitor) persistHostContinuity(host models.Host, accepted *agentshost.Report, order hostReportOrder) {
	if m == nil || m.hostContinuityStore == nil {
		return
	}

	entry := config.HostContinuityEntry{
		HostID:               strings.TrimSpace(host.ID),
		AgentReportedID:      host.AgentReportedID,
		Hostname:             strings.TrimSpace(host.Hostname),
		DisplayName:          strings.TrimSpace(host.DisplayName),
		MachineID:            strings.TrimSpace(host.MachineID),
		TokenID:              strings.TrimSpace(host.TokenID),
		TokenHash:            strings.TrimSpace(host.TokenHash),
		AgentVersion:         strings.TrimSpace(host.AgentVersion),
		APTCheckState:        host.APTCheckState,
		Platform:             strings.TrimSpace(host.Platform),
		NodeLinkSource:       host.NodeLinkSource,
		LinkedNodeID:         persistedNodeLinkTarget(m.hostContinuityStore, host),
		LinkedVMID:           strings.TrimSpace(host.LinkedVMID),
		LinkedContainerID:    strings.TrimSpace(host.LinkedContainerID),
		IsLegacy:             host.IsLegacy,
		SharesMachineID:      host.SharesMachineID,
		LastSeen:             host.LastSeen.UTC(),
		IntervalSeconds:      host.IntervalSeconds,
		ReportObservedAt:     order.ObservedAt.UTC(),
		ReportLastReceivedAt: order.LastReceivedAt.UTC(),
		ReportStreamID:       strings.TrimSpace(order.StreamID),
		ReportSequence:       order.Sequence,
		RetiredReportStreamIDs: append(
			[]string(nil),
			order.RetiredStreamIDs...,
		),
	}
	if previous, ok := m.hostContinuityStore.Get(entry.HostID); ok {
		entry.DeniedTokenIDs = append([]string(nil), previous.DeniedTokenIDs...)
		// A stale arrival updates the transport watermark only. Preserve the
		// identifiers from the accepted report across the next restart.
		if accepted == nil {
			entry.ReportHostID = previous.ReportHostID
			entry.AgentReportedID = previous.AgentReportedID
		}
	}
	if accepted != nil {
		entry.ReportHostID = strings.TrimSpace(accepted.Host.ID)
	}
	// Every report reaches here, accepted or rejected. ObserveReport writes
	// identity and stream changes at once and defers liveness-only changes,
	// so a steady fleet no longer rewrites the whole journal per report.
	if err := m.hostContinuityStore.ObserveReport(entry); err != nil {
		log.Warn().
			Err(err).
			Str("hostID", host.ID).
			Msg("failed to persist host continuity state")
	}
}

func (m *Monitor) hostByID(hostID string) (models.Host, bool) {
	return m.state.GetHost(hostID)
}

func (m *Monitor) nodeLinkHeldByOtherAgent(nodeID, hostID string, now time.Time) bool {
	nodeID = strings.TrimSpace(nodeID)
	hostID = strings.TrimSpace(hostID)
	if nodeID == "" {
		return false
	}
	if m.hostContinuityStore != nil {
		for _, entry := range m.hostContinuityStore.RecentEntries(m.hostContinuitySince(now)) {
			if strings.TrimSpace(entry.HostID) == hostID || strings.TrimSpace(entry.LinkedNodeID) != nodeID {
				continue
			}
			if hostAgentReportCurrent(entry.LastSeen, entry.IntervalSeconds, now) {
				return true
			}
		}
	}
	for _, existing := range m.GetLiveHostsSnapshot() {
		if strings.TrimSpace(existing.ID) == hostID || strings.TrimSpace(existing.LinkedNodeID) != nodeID {
			continue
		}
		if hostAgentReportCurrent(existing.LastSeen, existing.IntervalSeconds, now) {
			return true
		}
	}
	return false
}

func (m *Monitor) applyRejectedHostReportLiveness(
	hostID string,
	report agentshost.Report,
	receivedAt time.Time,
	order hostReportOrder,
) models.Host {
	host, exists := m.hostByID(hostID)
	if !exists {
		if m.hostContinuityStore != nil {
			if entry, ok := m.hostContinuityStore.Get(hostID); ok {
				host = hostFromContinuityEntry(entry)
			}
		}
		if host.ID == "" {
			host = models.Host{
				ID:           hostID,
				Hostname:     strings.TrimSpace(report.Host.Hostname),
				DisplayName:  strings.TrimSpace(report.Host.DisplayName),
				Platform:     platformsupport.NormalizeAgentReportedPlatform(report.Host.Platform),
				AgentVersion: strings.TrimSpace(report.Agent.Version),
				MachineID:    strings.TrimSpace(report.Host.MachineID),
			}
		}
		if host.IntervalSeconds <= 0 {
			host.IntervalSeconds = report.Agent.IntervalSeconds
		}
		if host.LastSeen.IsZero() ||
			receivedAt.Sub(host.LastSeen) > hostAgentHealthWindow(host.IntervalSeconds) {
			host.Status = "offline"
		} else {
			host.Status = "pending"
		}
		// A rejected report does not hydrate live telemetry after a restart.
		// Leave the saved enrollment in its bounded first-report projection.
	}

	// An authenticated arrival proves the transport is reachable, but a report
	// rejected by the authored-state watermark must not extend Host.LastSeen,
	// clear an offline alert, or renew the accepted telemetry lease.
	m.state.SetConnectionHealth(hostConnectionPrefix+host.ID, true)
	m.persistHostContinuity(host, nil, order)
	m.refreshUnifiedResourceStoreAfterAgentReport()

	log.Debug().
		Str("hostID", host.ID).
		Str("sequenceId", report.SequenceID).
		Time("reportTimestamp", report.Timestamp).
		Msg("Ignored stale or duplicate host report state while refreshing receipt-time liveness")
	return host
}

// HostReportMatchesKnownIdentity returns true when a host report targets either
// the live host snapshot or a recent persisted standalone-host continuity
// record.
func (m *Monitor) HostReportMatchesKnownIdentity(
	report agentshost.Report,
	tokenRecord *config.APITokenRecord,
) bool {
	if m == nil {
		return false
	}

	tokenID := ""
	if tokenRecord != nil {
		tokenID = tokenRecord.ID
	}
	if pkglicensing.HostReportTargetsExistingHosts(m.GetLiveHostsSnapshot(), report, tokenID) {
		return true
	}
	_, ok := m.matchPersistedHostContinuity(report, tokenRecord)
	return ok
}

func hostFromContinuityEntry(entry config.HostContinuityEntry) models.Host {
	return models.Host{
		ID:                strings.TrimSpace(entry.HostID),
		AgentReportedID:   strings.TrimSpace(entry.AgentReportedID),
		Hostname:          strings.TrimSpace(entry.Hostname),
		DisplayName:       strings.TrimSpace(entry.DisplayName),
		Status:            "online",
		LastSeen:          entry.LastSeen,
		AgentVersion:      strings.TrimSpace(entry.AgentVersion),
		APTCheckState:     entry.APTCheckState,
		MachineID:         strings.TrimSpace(entry.MachineID),
		TokenID:           strings.TrimSpace(entry.TokenID),
		TokenHash:         strings.TrimSpace(entry.TokenHash),
		Platform:          platformsupport.NormalizeAgentReportedPlatform(entry.Platform),
		IsLegacy:          entry.IsLegacy,
		SharesMachineID:   entry.SharesMachineID,
		IntervalSeconds:   entry.IntervalSeconds,
		NodeLinkSource:    entry.NodeLinkSource,
		LinkedNodeID:      strings.TrimSpace(entry.LinkedNodeID),
		LinkedVMID:        strings.TrimSpace(entry.LinkedVMID),
		LinkedContainerID: strings.TrimSpace(entry.LinkedContainerID),
	}
}

// mockDiscardedHostReportAck echoes the reporting agent's own identity back to
// it without touching monitor state, so the ingest response keeps its usual
// shape for a report mock mode deliberately dropped.
func mockDiscardedHostReportAck(report agentshost.Report) models.Host {
	hostname := strings.TrimSpace(report.Host.Hostname)
	if hostname == "" {
		hostname = strings.TrimSpace(report.Agent.Hostname)
	}
	return models.Host{
		ID:           strings.TrimSpace(report.Agent.ID),
		Hostname:     hostname,
		DisplayName:  strings.TrimSpace(report.Host.DisplayName),
		Platform:     strings.TrimSpace(report.Host.Platform),
		OSName:       strings.TrimSpace(report.Host.OSName),
		OSVersion:    strings.TrimSpace(report.Host.OSVersion),
		AgentVersion: strings.TrimSpace(report.Agent.Version),
		LastSeen:     report.Timestamp,
	}
}

func (m *Monitor) recentStandaloneHostContinuityEntries() []config.HostContinuityEntry {
	if m == nil || m.hostContinuityStore == nil {
		return nil
	}
	// Mock mode is a clean room. Continuity entries are persisted to disk from
	// real agent reports and outlive the mock toggle, and every consumer of
	// this list injects them after the read path has already substituted the
	// mock snapshot: standalone host continuity lands on Machines, host-offline
	// alerts fire, and availability probe alerts resolve display names. A real
	// machine that reported before mock mode was enabled would therefore
	// resurface by its real hostname inside an otherwise synthetic view.
	// Unlike the connections ledger there is no real-polling exception here,
	// because agent ingestion is not gated on PULSE_MOCK_KEEP_REAL_POLLING and
	// the unified read state is mock-substituted wholesale either way, so
	// injecting real hosts would only graft them onto mock data.
	if mock.IsMockEnabled() {
		return nil
	}
	return m.hostContinuityStore.RecentEntries(m.hostContinuitySince(time.Now().UTC()))
}

// hostContinuityEntriesForAlerts adds to the recent entries the older ones that
// still have an open alert, so a restart does not forget why it is open.
func (m *Monitor) hostContinuityEntriesForAlerts() []config.HostContinuityEntry {
	if m == nil || m.hostContinuityStore == nil || mock.IsMockEnabled() {
		return nil
	}
	since := m.hostContinuitySince(time.Now().UTC())
	return slices.DeleteFunc(m.hostContinuityStore.RecentEntries(time.Time{}), func(entry config.HostContinuityEntry) bool {
		return entry.LastSeen.Before(since) && (m.alertManager == nil || !m.alertManager.HasOpenHostAlerts(entry.HostID))
	})
}

// expectSilentHostAgents tells the alert manager which agents have not reported
// since Pulse started. It runs before the first Proxmox poll.
func (m *Monitor) expectSilentHostAgents() {
	if m.alertManager == nil {
		return
	}
	for _, entry := range m.hostContinuityEntriesForAlerts() {
		m.alertManager.ExpectSilentHostAgent(hostFromContinuityEntry(entry))
	}
}

// RebuildTokenBindings reconstructs agent-to-token binding maps from the current
// state of Docker hosts and host agents. This should be called after API tokens
// are reloaded from disk to ensure bindings remain consistent with the new token set.
// It preserves bindings for tokens that still exist and removes orphaned entries.
func (m *Monitor) RebuildTokenBindings() {
	if m == nil || m.config == nil {
		return
	}
	readState := m.GetUnifiedReadStateOrSnapshot()
	if readState == nil {
		return
	}

	// Build a set of valid token IDs from the current config. Token writers
	// edit the inventory in place under config.Mu.
	validTokens := make(map[string]struct{})
	config.Mu.RLock()
	for _, token := range m.config.APITokens {
		if token.ID != "" {
			validTokens[token.ID] = struct{}{}
		}
	}
	config.Mu.RUnlock()

	// Rebuild Docker token bindings
	newDockerBindings := make(map[string]string)
	for _, host := range readState.DockerHosts() {
		if host == nil {
			continue
		}
		tokenID := strings.TrimSpace(host.TokenID())
		if tokenID == "" {
			continue
		}
		// Only keep bindings for tokens that still exist in config
		if _, valid := validTokens[tokenID]; !valid {
			continue
		}
		agentID := dockerHostStableID(host)
		if agentID == "" {
			agentID = strings.TrimSpace(host.AgentID())
		}
		if entry, ok := m.clonedHostEntry(agentID); ok && entry.TokenID == tokenID {
			// A clone's module reports beside the one the token is bound to.
			continue
		}
		if agentID != "" {
			newDockerBindings[tokenID] = agentID
		}
	}

	// Rebuild Host agent token bindings
	newHostBindings := make(map[string]string)
	for _, host := range readState.Hosts() {
		if host == nil {
			continue
		}
		tokenID := strings.TrimSpace(host.TokenID())
		if tokenID == "" {
			continue
		}
		// Only keep bindings for tokens that still exist in config
		if _, valid := validTokens[tokenID]; !valid {
			continue
		}
		hostname := strings.TrimSpace(host.Hostname())
		agentID := strings.TrimSpace(host.AgentID())
		if hostname == "" || agentID == "" {
			continue
		}
		newHostBindings[hostTokenMachineBindingKey(tokenID, hostname, host.MachineID())] = agentID
	}

	// Log what changed
	m.mu.Lock()
	defer m.mu.Unlock()
	oldDockerCount := len(m.dockerTokenBindings)
	oldHostCount := len(m.hostTokenBindings)
	m.dockerTokenBindings = newDockerBindings
	m.hostTokenBindings = newHostBindings

	log.Info().
		Int("dockerBindings", len(newDockerBindings)).
		Int("hostBindings", len(newHostBindings)).
		Int("previousDockerBindings", oldDockerCount).
		Int("previousHostBindings", oldHostCount).
		Int("validTokens", len(validTokens)).
		Msg("Rebuilt agent token bindings after API token reload")
}

// ClearUnauthenticatedAgents removes all host agents and docker hosts from the state.
// This should be called when security is first configured to clear any agents that
// connected during the brief unauthenticated window before credentials were set up.
// This prevents stale/unauthorized agent data from appearing in the UI.
func (m *Monitor) ClearUnauthenticatedAgents() (int, int) {
	if m == nil || m.state == nil {
		return 0, 0
	}

	// Clear all hosts
	hostCount := m.state.ClearAllHosts()

	// Clear all docker hosts
	dockerCount := m.state.ClearAllDockerHosts()

	// Clear any token bindings since the tokens used by the old agents are invalid
	m.mu.Lock()
	m.dockerTokenBindings = make(map[string]string)
	m.hostTokenBindings = make(map[string]string)
	m.dockerIdentityFlaps = make(map[string]*identityFlapTracker)
	m.hostIdentityFlaps = make(map[string]*identityFlapTracker)
	m.mu.Unlock()

	if hostCount > 0 || dockerCount > 0 {
		log.Info().
			Int("hostsCleared", hostCount).
			Int("dockerHostsCleared", dockerCount).
			Msg("Cleared unauthenticated agents after security setup")
	}

	return hostCount, dockerCount
}

// QueueDockerHostStop queues a stop command for the specified docker host.
func (m *Monitor) QueueDockerHostStop(hostID string) (models.DockerHostCommandStatus, error) {
	return m.queueDockerStopCommand(hostID)
}

// FetchDockerCommandForHost retrieves the next command payload (if any) for the host.
func (m *Monitor) FetchDockerCommandForHost(hostID string) (map[string]any, *models.DockerHostCommandStatus) {
	return m.getDockerCommandPayload(hostID)
}

// AcknowledgeDockerHostCommand updates the lifecycle status for a docker host command.
func (m *Monitor) AcknowledgeDockerHostCommand(commandID, hostID, status, message string) (models.DockerHostCommandStatus, string, bool, error) {
	return m.acknowledgeDockerCommand(commandID, hostID, status, message, "")
}

// AcknowledgeDockerHostCommandWithToken is AcknowledgeDockerHostCommand for a
// caller using an API token, which must be the one the host reports with.
func (m *Monitor) AcknowledgeDockerHostCommandWithToken(commandID, hostID, status, message, tokenID string) (models.DockerHostCommandStatus, string, bool, error) {
	return m.acknowledgeDockerCommand(commandID, hostID, status, message, tokenID)
}

// supersedeStaleDockerHostDuplicates reaps leftover Docker host records for
// the same physical machine after an agent re-enrolls under a fresh identity.
// Wiping the agent state dir regenerates the agent ID, and a fresh install
// command mints a fresh token, so identity resolution correctly refuses to
// adopt the old record (a foreign token must never take over a live host,
// #1008) and creates a new one, leaving the old record behind forever with a
// stale agent version, stale containers, and stale image digests (#1586,
// #1564). A record qualifies as a corpse when it stopped reporting before the
// superseding token was minted or within one of its own health windows after
// minting (a still-running old agent often sends one final report while the
// user copies and runs the replacement install command, mirroring
// staleHostIdentityForReenrollment), while a live record keeps advancing
// LastSeen past that window and is never touched. Unlike a user-initiated
// removal this does not set the resurrection block and does not revoke the
// orphaned token.
func (m *Monitor) dockerHostRecordViews() []*unifiedresources.DockerHostView {
	if m == nil || m.state == nil {
		return nil
	}
	stored := m.state.GetDockerHosts()
	views := make([]*unifiedresources.DockerHostView, 0, len(stored))
	for _, host := range stored {
		views = append(views, unifiedresources.NewDockerHostRecordView(host))
	}
	return views
}

func dockerHostMatchesHostModel(current models.DockerHost, host models.Host) bool {
	hostID := strings.TrimSpace(host.ID)
	currentID := strings.TrimSpace(current.ID)
	if hostID != "" && hostID == currentID {
		return true
	}
	currentAgentID := strings.TrimSpace(current.AgentID)
	if currentAgentID != "" && hostID == currentAgentID {
		return true
	}
	currentMachineID := strings.TrimSpace(current.MachineID)
	currentHostname := strings.TrimSpace(current.Hostname)
	return currentMachineID != "" && currentHostname != "" &&
		strings.TrimSpace(host.MachineID) == currentMachineID &&
		unifiedresources.HostnamesEquivalent(host.Hostname, currentHostname)
}

func dockerTokenEnrolledElsewhere(tokenRecord *config.APITokenRecord, dockerHosts []*unifiedresources.DockerHostView, hostModels []models.Host, current models.DockerHost) bool {
	if tokenRecord == nil {
		return false
	}
	tokenID := strings.TrimSpace(tokenRecord.ID)
	if tokenID == "" {
		return false
	}
	currentID := strings.TrimSpace(current.ID)
	currentAgentID := strings.TrimSpace(current.AgentID)
	if enrolledID := strings.TrimSpace(tokenRecord.Metadata[agenttokens.CommandPolicyAppliedAgentIDMetadataKey]); enrolledID != "" &&
		enrolledID != currentID &&
		(currentAgentID == "" || enrolledID != currentAgentID) {
		sameMachineEnrolled := false
		for _, host := range hostModels {
			if strings.TrimSpace(host.ID) == enrolledID && dockerHostMatchesHostModel(current, host) {
				sameMachineEnrolled = true
				break
			}
		}
		if !sameMachineEnrolled {
			return true
		}
	}
	for _, host := range dockerHosts {
		if host == nil {
			continue
		}
		if strings.TrimSpace(host.TokenID()) == tokenID && dockerHostStableID(host) != currentID {
			return true
		}
	}
	for _, host := range hostModels {
		if strings.TrimSpace(host.TokenID) != tokenID {
			continue
		}
		if dockerHostMatchesHostModel(current, host) {
			continue
		}
		return true
	}
	return false
}

func (m *Monitor) supersedeStaleDockerHostDuplicates(current models.DockerHost, tokenRecord *config.APITokenRecord, hosts []*unifiedresources.DockerHostView, cards []string) {
	if tokenRecord == nil || tokenRecord.CreatedAt.IsZero() {
		return
	}
	machineID := strings.TrimSpace(current.MachineID)
	hostname := strings.TrimSpace(current.Hostname)
	if machineID == "" || hostname == "" {
		return
	}
	currentID := strings.TrimSpace(current.ID)
	var candidates []*unifiedresources.DockerHostView
	for _, stale := range hosts {
		if stale == nil {
			continue
		}
		staleID := dockerHostStableID(stale)
		if staleID == "" || staleID == currentID {
			continue
		}
		if strings.TrimSpace(stale.MachineID()) != machineID {
			continue
		}
		if !unifiedresources.HostnamesEquivalent(stale.Hostname(), hostname) {
			continue
		}
		// The same agent under a new token continues its record once that is
		// silent; see dockerHostHandoverFor. Until then removing it would lose
		// the ID. An agent that has the plain ID, or other network cards, has
		// nothing to continue, but the record may be another machine's, so it
		// must be silent as well.
		if strings.TrimSpace(stale.AgentID()) == strings.TrimSpace(current.AgentID) &&
			((isSeparateDockerHostID(currentID) && !otherNetworkCards(dockerNetworkCards(stale.NetworkInterfaces()), cards)) ||
				time.Since(stale.LastSeen()) <= dockerAgentHealthWindow(stale.IntervalSeconds())) {
			continue
		}
		if stale.LastSeen().After(tokenRecord.CreatedAt.Add(dockerAgentHealthWindow(stale.IntervalSeconds()))) {
			continue
		}
		candidates = append(candidates, stale)
	}
	if len(candidates) == 0 {
		return
	}
	if dockerTokenEnrolledElsewhere(tokenRecord, hosts, m.state.GetHosts(), current) {
		return
	}

	for _, stale := range candidates {
		m.removeSupersededDockerHost(dockerHostStableID(stale), current, "Superseded stale Docker host record after agent re-enrollment")
	}
}

// removeSupersededDockerHost drops a Docker record that current replaces. It
// is not a removal by the operator, so it leaves no block.
func (m *Monitor) removeSupersededDockerHost(staleID string, current models.DockerHost, reason string) {
	removed, ok := m.state.RemoveDockerHost(staleID)
	if !ok {
		return
	}
	m.state.RemoveConnectionHealth(dockerConnectionPrefix + staleID)

	m.mu.Lock()
	if removed.TokenID != "" && removed.TokenID != current.TokenID {
		delete(m.dockerTokenBindings, removed.TokenID)
	}
	if cmd, ok := m.dockerCommands[staleID]; ok {
		delete(m.dockerCommandIndex, cmd.status.ID)
	}
	delete(m.dockerCommands, staleID)
	m.clearDockerHostIdentityTrackingLocked(staleID)
	m.mu.Unlock()

	if m.alertManager != nil {
		m.alertManager.HandleDockerHostRemoved(removed)
		m.SyncAlertState()
	}

	log.Info().
		Str("dockerHost", removed.Hostname).
		Str("staleDockerHostID", staleID).
		Str("replacementDockerHostID", current.ID).
		Msg(reason)
}

// clonedHostEntry returns the continuity entry of a host agent record kept
// apart from the machine whose machine ID it shares.
func (m *Monitor) clonedHostEntry(hostID string) (config.HostContinuityEntry, bool) {
	if m.hostContinuityStore == nil {
		return config.HostContinuityEntry{}, false
	}
	entry, ok := m.hostContinuityStore.Get(hostID)
	return entry, ok && entry.SharesMachineID
}

// clonedDockerHostID returns the ID of the host agent record that a Docker
// report belongs to when that record shares its machine ID with another
// machine. The record of a removed clone counts, so its Docker reports meet
// its own removal block instead of landing on the other machine.
func (m *Monitor) clonedDockerHostID(report agentsdocker.Report, tokenRecord *config.APITokenRecord) string {
	if tokenRecord == nil || m.hostContinuityStore == nil {
		return ""
	}
	entry, ok := m.hostContinuityStore.SameMachine(tokenRecord.ID, report.Host.MachineID, report.Host.Hostname)
	if !ok || !entry.SharesMachineID {
		return ""
	}
	return entry.HostID
}

// clonedDockerHostReportsAs reports whether agentID is the ID a clone's Docker
// module gives itself, which Pulse replaced with hostID.
func (m *Monitor) clonedDockerHostReportsAs(hostID, agentID string) bool {
	entry, ok := m.clonedHostEntry(hostID)
	return ok && (normalizeDockerHostID(entry.ReportHostID) == agentID ||
		normalizeDockerHostID(entry.AgentReportedID) == agentID ||
		normalizeDockerHostID(entry.MachineID) == agentID)
}

// dropDockerHostHeldForClone removes the record a clone's Docker reports went
// into before Pulse knew that two machines were reporting. When the other
// machine runs Docker too, its next report recreates it.
func (m *Monitor) dropDockerHostHeldForClone(current models.DockerHost, hosts []*unifiedresources.DockerHostView) {
	for _, held := range hosts {
		if held != nil && dockerHostStableID(held) != current.ID &&
			strings.TrimSpace(held.TokenID()) == current.TokenID &&
			hostAgentIdentifiersMatch(held.MachineID(), current.MachineID) &&
			unifiedresources.HostnamesEquivalent(held.Hostname(), current.Hostname) {
			m.removeSupersededDockerHost(dockerHostStableID(held), current, "Moved a cloned machine's Docker host to its own record")
		}
	}
}

// dropLeftoverSeparateDockerHost removes the separate record of an agent that
// has the plain ID, which a report still being applied during the handover can
// put back.
func (m *Monitor) dropLeftoverSeparateDockerHost(current models.DockerHost, hosts []*unifiedresources.DockerHostView) {
	if current.TokenID == "" || isSeparateDockerHostID(current.ID) {
		return
	}
	for _, held := range hosts {
		if held != nil && isSeparateDockerHostID(dockerHostStableID(held)) &&
			strings.TrimSpace(held.TokenID()) == current.TokenID &&
			strings.TrimSpace(held.AgentID()) == current.AgentID &&
			strings.TrimSpace(held.MachineID()) == current.MachineID &&
			unifiedresources.HostnamesEquivalent(held.Hostname(), current.Hostname) {
			m.removeSupersededDockerHost(dockerHostStableID(held), current, "Removed a leftover record of a Docker host that continues its earlier one")
		}
	}
}

// dockerReportStreamRetired reports whether hostID's report order refuses the
// report's agent process. With no record of the host left, which is so after a
// restart, there is nothing for that refusal to protect.
func (m *Monitor) dockerReportStreamRetired(hostID string, report agentsdocker.Report) bool {
	streamID, _, sequenced := agentshost.ParseReportSequenceID(report.SequenceID)
	if !sequenced {
		return false
	}
	m.hostReportOrderMu.Lock()
	defer m.hostReportOrderMu.Unlock()
	hostID = strings.TrimSpace(hostID)
	order, known := m.hostReportOrders["docker:"+hostID]
	if !known && m.dockerReportOrderStore != nil {
		if saved, ok := m.dockerReportOrderStore.Get(hostID); ok {
			order = hostReportOrderFromDockerEntry(saved)
		}
	}
	return containsHostReportStream(order.RetiredStreamIDs, streamID)
}

// forgetDockerReportStreams lets a new agent process take over hostID's report
// order. A stream retired there would otherwise be refused for good.
func (m *Monitor) forgetDockerReportStreams(hostID string) {
	m.hostReportOrderMu.Lock()
	defer m.hostReportOrderMu.Unlock()
	if m.hostReportOrders == nil {
		m.hostReportOrders = make(map[string]hostReportOrder)
	}
	// The empty entry also hides the saved one, which the next report replaces.
	m.hostReportOrders["docker:"+strings.TrimSpace(hostID)] = hostReportOrder{}
}

// retireReplacedDockerToken ends the old token's hold on a Docker host whose
// reinstalled agent now reports with another one. A command queued for the old
// agent must not reach the new one.
func (m *Monitor) retireReplacedDockerToken(hostID, oldTokenID, newTokenID string) {
	m.mu.Lock()
	delete(m.dockerTokenBindings, oldTokenID)
	if cmd, ok := m.dockerCommands[hostID]; ok {
		delete(m.dockerCommandIndex, cmd.status.ID)
		delete(m.dockerCommands, hostID)
	}
	m.state.SetDockerHostCommand(hostID, nil)
	m.mu.Unlock()

	log.Info().
		Str("dockerHostID", hostID).
		Str("previousTokenID", oldTokenID).
		Str("tokenID", newTokenID).
		Msg("Docker host continues under its reinstalled agent's new token")
}

// ApplyDockerReport ingests a Docker / Podman module report into the shared state.
func (m *Monitor) ApplyDockerReport(report agentsdocker.Report, tokenRecord *config.APITokenRecord) (models.DockerHost, error) {
	finish := m.trackAgentReportApply()
	completed := false
	defer func() { finish(completed) }()
	host, err := m.applyDockerReport(report, tokenRecord)
	completed = err == nil
	return host, err
}

func (m *Monitor) applyDockerReport(report agentsdocker.Report, tokenRecord *config.APITokenRecord) (models.DockerHost, error) {
	if mock.IsMockEnabled() {
		// See ApplyHostReport: mock mode drops real push-based reports rather
		// than mixing real containers into the fixture fabric.
		return models.DockerHost{
			ID:          strings.TrimSpace(report.Agent.ID),
			Hostname:    strings.TrimSpace(report.Host.Hostname),
			DisplayName: strings.TrimSpace(report.Host.Name),
			LastSeen:    report.Timestamp,
		}, nil
	}

	if err := validateDockerReportIdentity(report); err != nil {
		return models.DockerHost{}, err
	}

	dockerHosts := m.dockerHostRecordViews()
	machineRevisit := func(identifier, machineID string) bool {
		return m.dockerMachineIDRevisit(identifier, machineID, time.Now())
	}
	identifier, legacyIDs, previous, hasPrevious := resolveDockerHostIdentifier(report, tokenRecord, dockerHosts, machineRevisit)
	handover := m.dockerHostHandoverFor(report, tokenRecord, dockerHosts, time.Now())
	if handover != nil {
		identifier = handover.hostID
	} else if !hasPrevious && m.savedOwnerKeepsRecord(m.dockerReportOrderStore, identifier, tokenRecord, dockerReportNetworkCards(report), time.Now()) {
		identifier = generateDockerHostIdentifier(identifier, report, tokenRecord, dockerHosts)
	}
	// Cloned machines give one machine ID, and usually one agent ID, but the
	// host agent beside this module already has a record of its own.
	clonedHostID := m.clonedDockerHostID(report, tokenRecord)
	if clonedHostID != "" {
		identifier, legacyIDs, handover = clonedHostID, nil, nil
		report.Agent.ID = clonedHostID
	}
	if strings.TrimSpace(identifier) == "" {
		return models.DockerHost{}, fmt.Errorf("docker report missing agent identifier")
	}
	inventoryComplete := report.InventoryComplete == nil || *report.InventoryComplete

	// Check if this host was deliberately removed - reject report to prevent
	// resurrection. Both stores must be consulted: the in-memory map resets on
	// restart while the persisted entry keeps blocking (#1581), so a restart
	// must not silently lift a deliberate block.
	blockedID, removedAt, wasRemoved := m.lookupRemovedDockerHost(append([]string{identifier}, legacyIDs...))

	if wasRemoved && tokenRecord != nil &&
		!tokenRecord.CreatedAt.IsZero() && tokenRecord.CreatedAt.After(removedAt) {
		// A token minted after the host was removed means the user generated a
		// fresh install command for this machine: that is explicit re-enroll
		// intent, so clear the block instead of rejecting until the TTL
		// expires or Allow re-enrol is chosen. A still-running old agent
		// keeps presenting its pre-removal token and stays blocked. This
		// mirrors the host-agent rule from #1581.
		if err := m.AllowDockerHostReenroll(blockedID); err != nil {
			log.Warn().
				Err(err).
				Str("dockerHostID", blockedID).
				Msg("Failed to clear Docker host removal block for fresh re-enroll token; report remains blocked")
		} else {
			log.Info().
				Str("dockerHostID", blockedID).
				Time("removedAt", removedAt).
				Time("tokenCreatedAt", tokenRecord.CreatedAt).
				Msg("Cleared Docker host removal block: report presented a token created after removal")
			wasRemoved = false
		}
	}

	if !wasRemoved {
		if entry, ok := m.removedHostAgentForDockerReport(report, tokenRecord); ok {
			removedAt, wasRemoved = entry.RemovedAt, true
			m.noteDockerBlockedWithHostAgent(entry.ID, identifier)
		}
	}

	if wasRemoved {
		log.Info().
			Str("dockerHostID", identifier).
			Time("removedAt", removedAt).
			Msg("Rejecting report from deliberately removed Docker host")
		return models.DockerHost{}, fmt.Errorf("docker host %q had monitoring stopped at %v and cannot report again. Choose Allow re-enrol in Settings → Infrastructure → Agent Doctor, or rerun the installer with a docker:manage token, to clear this block", identifier, removedAt.Format(time.RFC3339))
	}

	unlockDockerReport := m.lockDockerReportApplication(identifier)
	defer unlockDockerReport()
	receivedAt := time.Now()
	previousState, _ := m.GetDockerHost(identifier)
	dockerHosts = m.dockerHostRecordViews()
	previous = nil
	hasPrevious = false
	for _, candidate := range dockerHosts {
		if candidate != nil && dockerHostStableID(candidate) == identifier {
			previous = candidate
			hasPrevious = true
			break
		}
	}

	// The record may have changed hands while this report waited: the old agent
	// reported again, or the new one took over. The next report is judged again.
	if handover != nil {
		current := m.dockerHostHandoverFor(report, tokenRecord, dockerHosts, receivedAt)
		if current == nil || current.hostID != identifier {
			return models.DockerHost{}, fmt.Errorf("docker host %q changed while its report was being accepted", identifier)
		}
		handover = current
	} else if tokenRecord != nil && clonedHostID == "" && hasPrevious &&
		previous.TokenID() != "" && previous.TokenID() != tokenRecord.ID {
		return models.DockerHost{}, fmt.Errorf("docker host %q now reports with another API token", identifier)
	}

	hostname := strings.TrimSpace(report.Host.Hostname)
	if hostname == "" {
		return models.DockerHost{}, fmt.Errorf("docker report missing hostname")
	}

	// Claim the token binding before reserving the source sequence so reports
	// that fail hostname or token validation cannot consume a durable
	// watermark. If the report is not accepted, restore the exact previous
	// binding.
	var rollbackTokenBinding func()
	var newlyBoundTokenID, newlyBoundAgentID string
	if tokenRecord != nil && tokenRecord.ID != "" && clonedHostID == "" {
		tokenID := strings.TrimSpace(tokenRecord.ID)
		agentID, tokenBindingAliases := resolveDockerTokenBindingIdentity(identifier, report, previous, hasPrevious)

		m.mu.Lock()
		boundAgentID, existed := m.dockerTokenBindings[tokenID]
		if existed && handover != nil {
			// It is bound to the separate record this agent had until now.
			delete(m.dockerTokenBindings, tokenID)
			existed = false
		}
		if existed {
			if !dockerTokenBindingMatches(boundAgentID, tokenBindingAliases) {
				m.mu.Unlock()
				// Find the conflicting host to provide helpful error message
				conflictingHostname := "unknown"
				for _, host := range dockerHosts {
					if host == nil {
						continue
					}
					hostSourceID := strings.TrimSpace(host.HostSourceID())
					if host.AgentID() == boundAgentID || hostSourceID == boundAgentID || host.ID() == boundAgentID {
						conflictingHostname = strings.TrimSpace(host.Name())
						if conflictingHostname == "" {
							conflictingHostname = strings.TrimSpace(host.Hostname())
						}
						break
					}
				}
				tokenHint := tokenHintFromRecord(tokenRecord)
				if tokenHint != "" {
					tokenHint = " (" + tokenHint + ")"
				}
				log.Warn().
					Str("tokenID", tokenID).
					Str("tokenHint", tokenHint).
					Str("reportingAgentID", agentID).
					Str("boundAgentID", boundAgentID).
					Str("conflictingHost", conflictingHostname).
					Msg("Rejecting Docker report: token already bound to different agent")
				return models.DockerHost{}, fmt.Errorf("API token%s is already in use by agent %q (host: %s). Each Docker / Podman module must use a unique API token. Generate a new token for this agent", tokenHint, boundAgentID, conflictingHostname)
			}
		}
		if !existed || boundAgentID != agentID {
			m.dockerTokenBindings[tokenID] = agentID
			previousBinding := boundAgentID
			previousBindingExisted := existed
			rollbackTokenBinding = func() {
				m.mu.Lock()
				defer m.mu.Unlock()
				if current, ok := m.dockerTokenBindings[tokenID]; !ok || current != agentID {
					return
				}
				if previousBindingExisted {
					m.dockerTokenBindings[tokenID] = previousBinding
				} else {
					delete(m.dockerTokenBindings, tokenID)
				}
			}
			newlyBoundTokenID = tokenID
			newlyBoundAgentID = agentID
		}
		m.mu.Unlock()
	}

	if handover != nil || (!hasPrevious && m.dockerReportStreamRetired(identifier, report)) {
		m.forgetDockerReportStreams(identifier)
	}
	if _, accepted := m.reserveDockerReportOrder(identifier, report, tokenRecord, receivedAt); !accepted {
		if rollbackTokenBinding != nil {
			rollbackTokenBinding()
		}
		existing, _ := m.GetDockerHost(identifier)
		if existing.ID != "" {
			m.state.SetConnectionHealth(dockerConnectionPrefix+existing.ID, true)
		}
		m.refreshUnifiedResourceStoreAfterAgentReport()
		log.Debug().
			Str("dockerHostID", identifier).
			Str("sequenceId", report.SequenceID).
			Time("reportTimestamp", report.Timestamp).
			Msg("Ignored stale or duplicate Docker report state while refreshing receipt-time liveness")
		return existing, nil
	}
	if handover != nil {
		m.retireReplacedDockerToken(identifier, handover.oldTokenID, tokenRecord.ID)
	}
	if newlyBoundTokenID != "" {
		log.Debug().
			Str("tokenID", newlyBoundTokenID).
			Str("agentID", newlyBoundAgentID).
			Str("hostname", hostname).
			Msg("Bound Docker / Podman module token to host identity")
	}

	if !inventoryComplete {
		// An incomplete report is liveness/module evidence only. Ignore any
		// contradictory inventory payload before conversion or rate tracking,
		// then restore the last complete snapshot below.
		report.Containers = nil
		report.Images = nil
		report.Volumes = nil
		report.Networks = nil
		report.Services = nil
		report.Tasks = nil
		report.Nodes = nil
		report.Secrets = nil
		report.Configs = nil
		report.StorageUsage = nil
	}

	observedAt := receivedAt.UTC()

	agentID := strings.TrimSpace(report.Agent.ID)
	if agentID == "" {
		agentID = identifier
	}

	displayName := strings.TrimSpace(report.Host.Name)
	if displayName == "" {
		displayName = hostname
	}

	runtime := strings.ToLower(strings.TrimSpace(report.Host.Runtime))
	switch runtime {
	case "", "auto", "default":
		runtime = "docker"
	case "docker", "podman":
		// supported runtimes
	default:
		runtime = "docker"
	}

	runtimeVersion := strings.TrimSpace(report.Host.RuntimeVersion)
	dockerVersion := strings.TrimSpace(report.Host.DockerVersion)
	if runtimeVersion == "" {
		runtimeVersion = dockerVersion
	}
	if dockerVersion == "" {
		dockerVersion = runtimeVersion
	}

	counterSampled := agentCounterSampleTime(report.SequenceID, report.Timestamp)
	containers := make([]models.DockerContainer, 0, len(report.Containers))
	// Legacy container fields remain numeric. Carry the current calculation's
	// validity through to history so warmup and clock faults cannot become idle.
	containerNetworkValidity := make([]models.IORateValidity, 0, len(report.Containers))
	// Containers beyond the limit are listed and alerted on, without rates or charts.
	containerFollowed := make([]bool, 0, len(report.Containers))
	seriesTokenID := ""
	if tokenRecord != nil {
		seriesTokenID = strings.TrimSpace(tokenRecord.ID)
	}
	seriesOwner := reportedSeriesOwnerKey("docker", seriesTokenID, identifier)
	seenContainerIDs := make(map[string]struct{}, len(report.Containers))
	for _, payload := range report.Containers {
		cid := strings.TrimSpace(payload.ID)
		if cid != "" {
			if _, dup := seenContainerIDs[cid]; dup {
				continue
			}
			seenContainerIDs[cid] = struct{}{}
		}
		container := models.DockerContainer{
			ID:                 truncateReportedUTF8(payload.ID, maxReportedDockerTextBytes),
			Name:               truncateReportedUTF8(payload.Name, maxReportedDockerTextBytes),
			Image:              truncateReportedUTF8(payload.Image, maxReportedDockerTextBytes),
			ImageDigest:        truncateReportedUTF8(payload.ImageDigest, maxReportedDockerTextBytes),
			State:              dockerContainerStateFromReport(payload.State),
			Status:             truncateReportedUTF8(payload.Status, maxReportedDockerTextBytes),
			Health:             truncateReportedUTF8(payload.Health, maxReportedDockerTextBytes),
			HealthcheckTargets: append([]string(nil), payload.HealthcheckTargets...),
			HealthProbe:        dockerHealthProbeFromReport(payload.Health, payload.HealthProbe),
			FailureLog:         dockerFailureLogFromReport(payload.FailureLog, time.Now()),
			CPUPercent:         safeFloat(payload.CPUPercent),
			MemoryUsage:        payload.MemoryUsageBytes,
			MemoryLimit:        payload.MemoryLimitBytes,
			MemoryPercent:      reportedPercent(payload.MemoryPercent),
			UptimeSeconds:      payload.UptimeSeconds,
			RestartCount:       payload.RestartCount,
			ExitCode:           payload.ExitCode,
			RestartPolicy:      strings.ToLower(strings.TrimSpace(payload.RestartPolicy)),
			NetworkMode:        dockerNetworkModeFromReport(payload.NetworkMode),
			Accelerators:       dockerAcceleratorsFromReport(payload.Accelerators),
			OOMKilled:          dockerOOMKilledFromReport(payload),
			CreatedAt:          payload.CreatedAt,
			StartedAt:          payload.StartedAt,
			FinishedAt:         payload.FinishedAt,
			NetworkRXBytes:     payload.NetworkRXBytes,
			NetworkTXBytes:     payload.NetworkTXBytes,
			Podman:             dockerPodmanFromReport(payload.Podman),
		}
		if featurerelease.DockerNetworkReporter(report.Agent.Version) && !payload.ComposeSourceRegistered && payload.ComposeUpdate == nil && runtime == "docker" {
			switch payload.NetworkUpdateBlock {
			case "":
				if payload.NetworkUpdate.Valid(container.ID) {
					container.NetworkUpdate = payload.NetworkUpdate.Clone()
				}
			case agentsdocker.CASelected, agentsdocker.CARunning:
				container.NetworkUpdateBlock = payload.NetworkUpdateBlock
			default:
				container.NetworkUpdateBlock = agentsdocker.CAUnknown
			}
		}
		container.ComposeSourceRegistered = payload.ComposeSourceRegistered || payload.ComposeUpdate != nil
		if payload.VPNStart.Valid() && container.State == "exited" && runtime == "docker" &&
			!container.ComposeSourceRegistered && featurerelease.DockerNetworkReporter(report.Agent.Version) &&
			strings.HasPrefix(container.NetworkMode, "container:") {
			container.VPNStart = payload.VPNStart
		}
		if payload.ComposeUpdate.Valid() && payload.ComposeUpdate.Project == payload.Labels["com.docker.compose.project"] && payload.ComposeUpdate.Service == payload.Labels["com.docker.compose.service"] {
			container.ComposeUpdate = payload.ComposeUpdate.Clone()
		}
		if payload.StartedAt == nil {
			applyDockerListStatus(&container)
		}
		container.CPUCapacityPercent = models.DockerContainerCPUCapacityPercent(container, report.Host.TotalCPU)

		// Older agents can still report a digest mismatch for the
		// Supervisor's local alias. Don't project that as an update or offer
		// an action based on it while those agents are rolling forward.
		supervisorAlias := runtime == "docker" && !container.ComposeSourceRegistered &&
			agentsdocker.UsesHomeAssistantSupervisorAlias(payload.Name, payload.Image, payload.Labels)
		if payload.UpdateStatus != nil && !supervisorAlias {
			container.UpdateStatus = &models.DockerContainerUpdateStatus{
				UpdateAvailable: payload.UpdateStatus.UpdateAvailable,
				CurrentDigest:   payload.UpdateStatus.CurrentDigest,
				LatestDigest:    payload.UpdateStatus.LatestDigest,
				LastChecked:     payload.UpdateStatus.LastChecked,
				Error:           payload.UpdateStatus.Error,
			}
		}

		if len(payload.Ports) > 0 {
			ports := make([]models.DockerContainerPort, len(payload.Ports))
			for i, port := range payload.Ports {
				ports[i] = models.DockerContainerPort{
					PrivatePort: port.PrivatePort,
					PublicPort:  port.PublicPort,
					Protocol:    port.Protocol,
					IP:          port.IP,
				}
			}
			container.Ports = ports
		}

		if len(payload.Labels) > 0 {
			limit := min(len(payload.Labels), maxReportedDockerLabels)
			labels := make(map[string]string, limit)
			for k, v := range payload.Labels {
				if len(labels) >= maxReportedDockerLabels {
					break
				}
				labels[truncateReportedUTF8(k, maxReportedDockerTextBytes)] = truncateReportedUTF8(v, maxReportedDockerTextBytes)
			}
			container.Labels = labels
		}

		if len(payload.Networks) > 0 {
			networks := make([]models.DockerContainerNetworkLink, len(payload.Networks))
			for i, net := range payload.Networks {
				networks[i] = models.DockerContainerNetworkLink{
					Name: net.Name,
					IPv4: net.IPv4,
					IPv6: net.IPv6,
				}
			}
			container.Networks = networks
		}

		container.WritableLayerBytes = payload.WritableLayerBytes
		container.RootFilesystemBytes = payload.RootFilesystemBytes

		if payload.BlockIO != nil {
			container.BlockIO = &models.DockerContainerBlockIO{
				ReadBytes:  payload.BlockIO.ReadBytes,
				WriteBytes: payload.BlockIO.WriteBytes,
			}
		}

		containerIdentifier := payload.ID
		if strings.TrimSpace(containerIdentifier) == "" {
			containerIdentifier = payload.Name
		}
		followed := strings.TrimSpace(containerIdentifier) != "" &&
			m.reportedSeries.admit(seriesOwner, identifier+"/"+containerIdentifier, maxDockerSeriesPerAgent, receivedAt)
		containerFollowed = append(containerFollowed, followed)
		if followed {
			readPresent, writePresent := payload.BlockIO.CounterPresence()
			metrics := models.IOMetrics{
				NetworkIn:  clampToInt64(payload.NetworkRXBytes),
				NetworkOut: clampToInt64(payload.NetworkTXBytes),
				Timestamp:  receivedAt,
				Presence: models.IOCounterPresence{
					Explicit: true, DiskRead: readPresent, DiskWrite: writePresent,
					NetworkIn: true, NetworkOut: true,
				},
			}
			if payload.BlockIO != nil {
				metrics.DiskRead = clampToInt64(payload.BlockIO.ReadBytes)
				metrics.DiskWrite = clampToInt64(payload.BlockIO.WriteBytes)
			}

			readRate, writeRate, _, netInRate, netOutRate := m.rateTracker.calculateSampledRates(
				fmt.Sprintf("docker:%s:%s", identifier, containerIdentifier),
				metrics,
				counterSampled,
			)

			if container.BlockIO != nil && readRate >= 0 {
				value := readRate
				container.BlockIO.ReadRateBytesPerSecond = &value
			}
			if container.BlockIO != nil && writeRate >= 0 {
				value := writeRate
				container.BlockIO.WriteRateBytesPerSecond = &value
			}
			var netValidity models.IORateValidity
			if netInRate >= 0 {
				container.NetInRate = netInRate
				netValidity.NetworkIn = true
			}
			if netOutRate >= 0 {
				container.NetOutRate = netOutRate
				netValidity.NetworkOut = true
			}
			containerNetworkValidity = append(containerNetworkValidity, netValidity)
		} else {
			containerNetworkValidity = append(containerNetworkValidity, models.IORateValidity{})
		}

		if len(payload.Mounts) > 0 {
			mounts := make([]models.DockerContainerMount, len(payload.Mounts))
			for i, mount := range payload.Mounts {
				mounts[i] = models.DockerContainerMount{
					Type:        mount.Type,
					Source:      mount.Source,
					Destination: mount.Destination,
					Mode:        mount.Mode,
					RW:          mount.RW,
					Propagation: mount.Propagation,
					Name:        mount.Name,
					Driver:      mount.Driver,
				}
			}
			container.Mounts = mounts
		}
		container.Filesystems = filesystem.Clone(payload.Filesystems)

		containers = append(containers, container)
	}

	images := convertDockerImages(report.Images)
	volumes := convertDockerVolumes(report.Volumes)
	networks := convertDockerNetworks(report.Networks)
	services := convertDockerServices(report.Services)
	tasks := convertDockerTasks(report.Tasks)
	nodes := convertDockerNodes(report.Nodes)
	secrets := convertDockerSecrets(report.Secrets)
	configs := convertDockerConfigs(report.Configs)
	storageUsage := convertDockerStorageUsage(report.StorageUsage)
	swarmInfo := convertDockerSwarmInfo(report.Host.Swarm)
	security := deriveDockerHostSecurity(report.Host.Security, runtime)

	loadAverage := make([]float64, 0, len(report.Host.LoadAverage))
	if len(report.Host.LoadAverage) > 0 {
		loadAverage = append(loadAverage, report.Host.LoadAverage...)
	}

	memory := normalizeAgentMemory(
		report.Host.Memory.TotalBytes,
		report.Host.Memory.UsedBytes,
		report.Host.Memory.FreeBytes,
		report.Host.Memory.CacheBytes,
		report.Host.Memory.Usage,
		report.Host.Memory.SwapTotal,
		report.Host.Memory.SwapUsed,
	)
	// Fallback: if gopsutil's memory reading failed but Docker's TotalMemoryBytes
	// is valid (possibly already a fallback from the agent), use that for Total.
	// This handles Docker-in-LXC scenarios where both Docker and gopsutil may
	// fail to read memory stats, but the agent fix provides a valid fallback.
	if memory.Total <= 0 && report.Host.TotalMemoryBytes > 0 {
		memory = models.UnavailableMemory(report.Host.TotalMemoryBytes)
	}

	disks := make([]models.Disk, 0, len(report.Host.Disks))
	for _, disk := range report.Host.Disks {
		// Filter virtual/system filesystems (same as ApplyHostReport) to avoid
		// inflated disk totals from tmpfs, overlayfs, etc., unless explicitly selected.
		if shouldSkip, _ := fsfilters.ShouldSkipFilesystem(disk.Type, disk.Mountpoint, uint64(disk.TotalBytes), uint64(disk.UsedBytes)); shouldSkip && !disk.ExplicitlyIncluded {
			continue
		}
		disks = append(disks, models.Disk{
			Total:      disk.TotalBytes,
			Used:       disk.UsedBytes,
			Free:       disk.FreeBytes,
			Usage:      safeFloat(disk.Usage),
			Mountpoint: disk.Mountpoint,
			Type:       disk.Type,
			Device:     disk.Device,
		})
	}

	networkIfaces := make([]models.HostNetworkInterface, 0, len(report.Host.Network))
	for _, iface := range report.Host.Network {
		addresses := append([]string(nil), iface.Addresses...)
		networkIfaces = append(networkIfaces, models.HostNetworkInterface{
			Name:      iface.Name,
			MAC:       iface.MAC,
			Addresses: addresses,
			RXBytes:   iface.RXBytes,
			TXBytes:   iface.TXBytes,
			SpeedMbps: iface.SpeedMbps,
			LinkUp:    iface.LinkUp,
		})
	}

	agentVersion := normalizeAgentVersion(report.Agent.Version)
	if agentVersion == "" && hasPrevious {
		agentVersion = normalizeAgentVersion(previous.AgentVersion())
	}
	agentModules := convertAgentModuleStatuses(report.Agent.Modules)
	if _, _, sequenced := agentshost.ParseReportSequenceID(report.SequenceID); !sequenced {
		agentModules = mergeIncomingAgentModuleStatuses(previousState.AgentModules, agentModules)
	}

	// Detect distinct machines flapping under one identity (e.g. cloned VMs
	// sharing /etc/machine-id, #1584) so the UI can warn instead of silently
	// letting the reports overwrite each other.
	identityConflict := m.trackDockerHostIdentity(identifier, hostname, strings.TrimSpace(report.Host.MachineID), receivedAt)
	if identityConflict != nil {
		log.Warn().
			Str("dockerHostID", identifier).
			Strs("hostnames", identityConflict.Hostnames).
			Strs("machineIDs", identityConflict.MachineIDs).
			Msg("Multiple machines appear to report under one Docker host identity (cloned VMs sharing /etc/machine-id?)")
	}

	host := models.DockerHost{
		ID:                identifier,
		AgentID:           agentID,
		Hostname:          hostname,
		DisplayName:       displayName,
		MachineID:         strings.TrimSpace(report.Host.MachineID),
		OS:                report.Host.OS,
		KernelVersion:     report.Host.KernelVersion,
		Architecture:      report.Host.Architecture,
		Runtime:           runtime,
		RuntimeVersion:    runtimeVersion,
		DockerVersion:     dockerVersion,
		CollectionMode:    strings.TrimSpace(report.Host.CollectionMode),
		CPUs:              report.Host.TotalCPU,
		TotalMemoryBytes:  report.Host.TotalMemoryBytes,
		UptimeSeconds:     report.Host.UptimeSeconds,
		CPUUsage:          reportedPercent(report.Host.CPUUsagePercent),
		LoadAverage:       loadAverage,
		Memory:            memory,
		Disks:             disks,
		NetworkInterfaces: networkIfaces,
		Status:            "online",
		LastSeen:          observedAt,
		IntervalSeconds:   report.Agent.IntervalSeconds,
		AgentVersion:      agentVersion,
		AgentModules:      agentModules,
		Containers:        containers,
		Images:            images,
		Volumes:           volumes,
		Networks:          networks,
		Services:          services,
		Tasks:             tasks,
		Nodes:             nodes,
		Secrets:           secrets,
		Configs:           configs,
		StorageUsage:      storageUsage,
		Swarm:             swarmInfo,
		Security:          security,
		IsLegacy:          isLegacyAgent(report.Agent.Type),
		IdentityConflict:  identityConflict,
	}
	host.FailureLogsEnabled = report.Agent.FailureLogsEnabled
	host.UnreadContainers = report.UnreadContainers
	host.ServicesUnavailable = report.Host.Swarm != nil && report.Host.Swarm.ServicesUnavailable
	host.LiveLogsEnabled = report.Agent.LiveLogsEnabled
	if inventoryComplete {
		host.InventoryObservedAt = observedAt
	}
	host.SharesMachineID = clonedHostID != ""
	if !inventoryComplete && previousState.ID != "" {
		preserveDockerInventorySnapshot(&host, previousState)
	}

	if inventoryComplete && hasPrevious {
		m.migrateDockerContainerMetadataForRenamedContainers(identifier, previous.Containers(), host.Containers)
		m.migrateDockerContainerMetadataForRecreatedContainers(identifier, previous.Containers(), host.Containers)
	}
	if inventoryComplete {
		m.migrateCurrentDockerContainerMetadataToStableIdentities(identifier, host.Containers)
	}

	if tokenRecord != nil {
		host.TokenID = tokenRecord.ID
		host.TokenCreatedAt = tokenRecord.CreatedAt
		host.TokenName = tokenRecord.Name
		host.TokenHint = tokenHintFromRecord(tokenRecord)
		if tokenRecord.LastUsedAt != nil {
			t := tokenRecord.LastUsedAt.UTC()
			host.TokenLastUsedAt = &t
		} else {
			t := time.Now().UTC()
			host.TokenLastUsedAt = &t
		}
	} else if hasPrevious {
		host.TokenID = previous.TokenID()
		host.TokenCreatedAt = previousState.TokenCreatedAt
		host.TokenName = previous.TokenName()
		host.TokenHint = previous.TokenHint()
		host.TokenLastUsedAt = previous.TokenLastUsedAt()
	}

	// Load custom display name from metadata store if not already set
	if host.CustomDisplayName == "" {
		if hostMeta := m.dockerMetadataStore.GetHostMetadata(identifier); hostMeta != nil {
			host.CustomDisplayName = hostMeta.CustomDisplayName
		}
	}

	m.state.UpsertDockerHost(host)
	if tokenRecord != nil && tokenRecord.ID != "" && host.TokenID == tokenRecord.ID {
		onboarding.Accepted(m.GetOrgID(), receivedAt)
	}
	m.state.SetConnectionHealth(dockerConnectionPrefix+host.ID, true)
	if clonedHostID != "" {
		m.dropDockerHostHeldForClone(host, dockerHosts)
		// Never the original's record, only one of this clone's own.
		cloneRecords := slices.DeleteFunc(slices.Clone(dockerHosts), func(view *unifiedresources.DockerHostView) bool {
			_, clone := m.clonedHostEntry(dockerHostStableID(view))
			return !clone
		})
		m.supersedeStaleDockerHostDuplicates(host, tokenRecord, cloneRecords, dockerReportNetworkCards(report))
	} else {
		m.supersedeStaleDockerHostDuplicates(host, tokenRecord, dockerHosts, dockerReportNetworkCards(report))
		m.dropLeftoverSeparateDockerHost(host, dockerHosts)
	}
	if handover != nil {
		for _, id := range handover.dropIDs {
			m.removeSupersededDockerHost(id, host, "Removed another record of a Docker host that continues its earlier one")
		}
	}

	// Check if the host was previously hidden and is now visible again
	if hasPrevious && previous.Hidden() && !host.Hidden {
		log.Info().
			Str("dockerHost", host.Hostname).
			Str("dockerHostID", host.ID).
			Msg("Docker host auto-unhidden after receiving report")
	}

	// Check if the host was pending uninstall - if so, log a warning that uninstall failed and clear the flag
	if hasPrevious && previous.PendingUninstall() {
		log.Warn().
			Str("dockerHost", host.Hostname).
			Str("dockerHostID", host.ID).
			Msg("Docker host reporting again after pending uninstall - uninstall may have failed")

		// Clear the pending uninstall flag since the host is clearly still active
		m.state.SetDockerHostPendingUninstall(host.ID, false)
	}
	if !inventoryComplete {
		log.Debug().
			Str("dockerHost", host.Hostname).
			Str("sequenceId", report.SequenceID).
			Msg("Docker helper status processed without refreshing inventory-derived alerts or metrics")
		if m.alertManager != nil {
			// Nobody can see the containers, so nothing about them may close.
			m.alertManager.HandleDockerHostAwaited(host)
		}
		m.refreshUnifiedResourceStoreAfterAgentReport()
		return host, nil
	}

	if m.alertManager != nil {
		m.alertManager.CheckDockerHost(host)
	}

	// Record Docker HOST and CONTAINER metrics for sparkline charts unless the
	// canonical mock sampler owns history continuity.
	if !shouldSkipNativeMockStateMetricWrites() {
		now := time.Now()
		hostMetricKey := fmt.Sprintf("dockerHost:%s", host.ID)

		// A host that reports no readable filesystem has unknown disk usage.
		hostDiskPercent, hasHostDiskUsage := unifiedresources.HostDiskUsagePercent(host.Disks)

		if m.metricsHistory != nil {
			m.metricsHistory.AddGuestMetric(hostMetricKey, "cpu", host.CPUUsage, now)
			if host.Memory.HasKnownUsage() {
				m.metricsHistory.AddGuestMetric(hostMetricKey, "memory", host.Memory.Usage, now)
			}
			if hasHostDiskUsage {
				m.metricsHistory.AddGuestMetric(hostMetricKey, "disk", hostDiskPercent, now)
			}
		}

		if m.metricsStore != nil {
			m.metricsStore.Write("dockerHost", host.ID, "cpu", host.CPUUsage, now)
			if host.Memory.HasKnownUsage() {
				m.metricsStore.Write("dockerHost", host.ID, "memory", host.Memory.Usage, now)
			}
			if hasHostDiskUsage {
				m.metricsStore.Write("dockerHost", host.ID, "disk", hostDiskPercent, now)
			}
		}

		// Use a prefixed key (docker:<metric ID>) to distinguish from Proxmox containers.
		// The metric ID carries the Docker host: a container ID is text from
		// the host's own report, so a series keyed by it alone would also
		// take the points of any other host that reports the same ID.
		for i, container := range containers {
			if container.ID == "" || !containerFollowed[i] || !unifiedresources.DockerContainerUsageReported(host) {
				continue
			}
			metricID := unifiedresources.DockerContainerMetricID(host.ID, container.ID)
			metricKey := fmt.Sprintf("docker:%s", metricID)

			// Layer sizes describe container images, not filesystem capacity.
			// Missing rate observations must not become measured idle samples.
			diskReadRate, diskWriteRate := -1.0, -1.0
			if container.BlockIO != nil {
				if container.BlockIO.ReadRateBytesPerSecond != nil {
					diskReadRate = *container.BlockIO.ReadRateBytesPerSecond
				}
				if container.BlockIO.WriteRateBytesPerSecond != nil {
					diskWriteRate = *container.BlockIO.WriteRateBytesPerSecond
				}
			}

			if m.metricsHistory != nil {
				m.metricsHistory.AddGuestMetric(metricKey, "cpu", models.DockerContainerCPUCapacityPercent(container, host.CPUs), now)
				m.metricsHistory.AddGuestMetric(metricKey, "memory", container.MemoryPercent, now)
				if containerNetworkValidity[i].NetworkIn {
					m.metricsHistory.AddGuestMetric(metricKey, "netin", container.NetInRate, now)
				}
				if containerNetworkValidity[i].NetworkOut {
					m.metricsHistory.AddGuestMetric(metricKey, "netout", container.NetOutRate, now)
				}
				if diskReadRate >= 0 {
					m.metricsHistory.AddGuestMetric(metricKey, "diskread", diskReadRate, now)
				}
				if diskWriteRate >= 0 {
					m.metricsHistory.AddGuestMetric(metricKey, "diskwrite", diskWriteRate, now)
				}
			}

			if m.metricsStore != nil {
				m.metricsStore.Write("dockerContainer", metricID, "cpu", models.DockerContainerCPUCapacityPercent(container, host.CPUs), now)
				m.metricsStore.Write("dockerContainer", metricID, "memory", container.MemoryPercent, now)
				if containerNetworkValidity[i].NetworkIn {
					m.metricsStore.Write("dockerContainer", metricID, "netin", container.NetInRate, now)
				}
				if containerNetworkValidity[i].NetworkOut {
					m.metricsStore.Write("dockerContainer", metricID, "netout", container.NetOutRate, now)
				}
				if diskReadRate >= 0 {
					m.metricsStore.Write("dockerContainer", metricID, "diskread", diskReadRate, now)
				}
				if diskWriteRate >= 0 {
					m.metricsStore.Write("dockerContainer", metricID, "diskwrite", diskWriteRate, now)
				}
			}
		}
	}

	log.Debug().
		Str("dockerHost", host.Hostname).
		Int("containers", len(containers)).
		Msg("Docker host report processed")

	m.refreshUnifiedResourceStoreAfterAgentReport()

	return host, nil
}

func mergeIncomingAgentModuleStatuses(previous, incoming []models.AgentModuleStatus) []models.AgentModuleStatus {
	if len(incoming) == 0 || len(previous) == 0 {
		return incoming
	}
	previousByName := make(map[string]models.AgentModuleStatus, len(previous))
	for _, module := range previous {
		name := strings.TrimSpace(module.Name)
		if name != "" {
			previousByName[name] = module
		}
	}
	result := make([]models.AgentModuleStatus, len(incoming))
	copy(result, incoming)
	for index := range result {
		name := strings.TrimSpace(result[index].Name)
		older, ok := previousByName[name]
		if ok && older.UpdatedAt.After(result[index].UpdatedAt) {
			result[index] = older
		}
	}
	return result
}

func preserveDockerInventorySnapshot(current *models.DockerHost, previous models.DockerHost) {
	if current == nil {
		return
	}
	current.DisplayName = previous.DisplayName
	current.OS = previous.OS
	current.KernelVersion = previous.KernelVersion
	current.Architecture = previous.Architecture
	current.Runtime = previous.Runtime
	current.CollectionMode = previous.CollectionMode
	current.RuntimeVersion = previous.RuntimeVersion
	current.DockerVersion = previous.DockerVersion
	current.CPUs = previous.CPUs
	current.TotalMemoryBytes = previous.TotalMemoryBytes
	current.UptimeSeconds = previous.UptimeSeconds
	current.CPUUsage = previous.CPUUsage
	current.LoadAverage = append([]float64(nil), previous.LoadAverage...)
	current.Memory = previous.Memory
	current.Disks = append([]models.Disk(nil), previous.Disks...)
	current.NetworkInterfaces = append([]models.HostNetworkInterface(nil), previous.NetworkInterfaces...)
	current.Containers = previous.Containers
	current.Images = previous.Images
	current.Volumes = previous.Volumes
	current.Networks = previous.Networks
	current.Services = previous.Services
	current.Tasks = previous.Tasks
	current.Nodes = previous.Nodes
	current.Secrets = previous.Secrets
	current.Configs = previous.Configs
	current.StorageUsage = previous.StorageUsage
	current.Swarm = previous.Swarm
	current.Security = previous.Security
	current.Temperature = previous.Temperature
	current.NetInRate = previous.NetInRate
	current.NetOutRate = previous.NetOutRate
	current.DiskReadRate = previous.DiskReadRate
	current.DiskWriteRate = previous.DiskWriteRate
	if !previous.InventoryObservedAt.IsZero() {
		current.InventoryObservedAt = previous.InventoryObservedAt
	} else if !previous.LastSeen.IsZero() {
		current.InventoryObservedAt = previous.LastSeen
	}
}

const dockerAuthorizationPluginBlockReasonFormat = "Pulse blocks Docker daemon-mutating commands while Docker authorization plugins are configured (%s) because advisory GO-2026-4887 does not yet provide a fixed Docker Go module line."

func deriveDockerHostSecurity(raw *agentsdocker.HostSecurityInfo, runtime string) *models.DockerHostSecurity {
	authzPlugins := normalizedSecurityStrings(nil)
	if raw != nil {
		authzPlugins = normalizedSecurityStrings(raw.AuthorizationPlugins)
	}
	if len(authzPlugins) == 0 {
		return nil
	}

	security := &models.DockerHostSecurity{
		AuthorizationPlugins: authzPlugins,
	}
	if strings.EqualFold(strings.TrimSpace(runtime), "docker") {
		security.MutatingCommandsBlocked = true
		security.MutatingCommandsBlockedReason = fmt.Sprintf(
			dockerAuthorizationPluginBlockReasonFormat,
			strings.Join(authzPlugins, ", "),
		)
	}
	return security
}

func normalizedSecurityStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}

	normalized := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		normalized = append(normalized, value)
	}
	if len(normalized) == 0 {
		return nil
	}
	return normalized
}

// hostTokenEnrolledElsewhere reports whether tokenRecord is already the
// credential of a host other than exceptHostID. Such a token is in use on that
// host, so a report presenting a stopped machine's ID and hostname under it is
// not that machine's reinstall. A live host record held under the token is the
// direct evidence. The host an install token's command policy was applied to,
// which is the first host it enrolled, is the durable evidence: the token
// record keeps it after that host's record is removed while a Docker or
// Kubernetes record keeps the token valid, which would otherwise leave a used
// token looking unused.
func hostTokenEnrolledElsewhere(tokenRecord *config.APITokenRecord, hosts []models.Host, exceptHostID string) bool {
	if tokenRecord == nil {
		return false
	}
	tokenID := strings.TrimSpace(tokenRecord.ID)
	if tokenID == "" {
		return false
	}
	exceptHostID = strings.TrimSpace(exceptHostID)
	if enrolledID := strings.TrimSpace(tokenRecord.Metadata[agenttokens.CommandPolicyAppliedAgentIDMetadataKey]); enrolledID != "" && enrolledID != exceptHostID {
		return true
	}
	for _, host := range hosts {
		if strings.TrimSpace(host.TokenID) == tokenID && strings.TrimSpace(host.ID) != exceptHostID {
			return true
		}
	}
	return false
}

// staleHostIdentityForReenrollment recognizes explicit reinstall intent before
// a new token is bound. A stopped agent may send a final in-flight report just
// after the replacement token is minted, so allow one of its own health windows
// of overlap. The supported install issuer, stable machine/hostname, report-IP,
// and identity-conflict checks prevent an arbitrary token or visible clone from
// taking over a live host.
//
// The token must also not have enrolled a host yet. A command-enabled install
// token stops qualifying once its command channel binds it, but a
// monitoring-only token never records that binding, so CanBindInstallToken
// holds for its whole life. Once it is another host's credential it must not
// inherit a stopped machine's identity, and the remote config stored under it.
//
// A token made to repair one agent names it. The agent usually still reports,
// and the command can be run much later, so that one record need not be silent
// (#1748). Because it may be live, a clone with the same machine ID and hostname
// is told apart by its network cards. Every other check applies to it, and other
// records follow the ordinary rule.
func staleHostIdentityForReenrollment(report agentshost.Report, tokenRecord *config.APITokenRecord, hosts []models.Host) string {
	if tokenRecord == nil || tokenRecord.CreatedAt.IsZero() {
		return ""
	}
	machineID := strings.TrimSpace(report.Host.MachineID)
	hostname := strings.TrimSpace(report.Host.Hostname)
	reportIP := strings.TrimSpace(report.Host.ReportIP)
	tokenID := strings.TrimSpace(tokenRecord.ID)
	if machineID == "" || hostname == "" || tokenID == "" {
		return ""
	}
	if !agentbinding.CanBindInstallToken(tokenRecord, machineID, hostname) {
		return ""
	}
	if hostTokenEnrolledElsewhere(tokenRecord, hosts, "") {
		return ""
	}

	repairID := strings.TrimSpace(tokenRecord.Metadata[agenttokens.RepairAgentIDMetadataKey])
	var candidateID string
	for _, candidate := range hosts {
		if strings.TrimSpace(candidate.MachineID) != machineID ||
			!unifiedresources.HostnamesEquivalent(candidate.Hostname, hostname) ||
			candidate.IdentityConflict != nil {
			continue
		}
		candidateReportIP := strings.TrimSpace(candidate.ReportIP)
		if reportIP != "" && candidateReportIP != "" && !strings.EqualFold(reportIP, candidateReportIP) {
			continue
		}
		if repairID != "" && strings.TrimSpace(candidate.ID) == repairID &&
			!otherNetworkCards(hostNetworkCards(candidate.NetworkInterfaces), reportNetworkCards(report.Network)) {
			return repairID
		}
		if candidate.LastSeen.After(tokenRecord.CreatedAt.Add(hostAgentHealthWindow(candidate.IntervalSeconds))) {
			continue
		}
		matchedID := strings.TrimSpace(candidate.ID)
		if matchedID == "" {
			continue
		}
		if candidateID != "" && candidateID != matchedID {
			return ""
		}
		candidateID = matchedID
	}
	return candidateID
}

func hostNetworkCards(network []models.HostNetworkInterface) []string {
	interfaces := make([]unifiedresources.NetworkInterface, 0, len(network))
	for _, card := range network {
		interfaces = append(interfaces, unifiedresources.NetworkInterface{Name: card.Name, MAC: card.MAC})
	}
	return dockerNetworkCards(interfaces)
}

func reportNetworkCards(network []agentshost.NetworkInterface) []string {
	interfaces := make([]unifiedresources.NetworkInterface, 0, len(network))
	for _, card := range network {
		interfaces = append(interfaces, unifiedresources.NetworkInterface{Name: card.Name, MAC: card.MAC})
	}
	return dockerNetworkCards(interfaces)
}

func (m *Monitor) retireSupersededHostTokenBindings(hostID, currentTokenID string) {
	hostID = strings.TrimSpace(hostID)
	currentTokenID = strings.TrimSpace(currentTokenID)
	if hostID == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, boundID := range m.hostTokenBindings {
		if strings.TrimSpace(boundID) != hostID {
			continue
		}
		if key == currentTokenID || strings.HasPrefix(key, currentTokenID+":") {
			continue
		}
		delete(m.hostTokenBindings, key)
	}
}

// hostRenameHealSource returns the host record that keeps a renamed machine's
// identity forked: same host ID, same reporting token, same machine ID, a
// different hostname, and no report for several health windows. A cloned VM
// sharing a machine ID (#1584) keeps reporting under the old hostname, so it
// never matches; only a machine that stopped reporting under its previous
// hostname does (#1667).
func hostRenameHealSource(hosts []models.Host, id, tokenID, machineID, hostname string, now time.Time) (models.Host, bool) {
	id = strings.TrimSpace(id)
	tokenID = strings.TrimSpace(tokenID)
	machineID = strings.TrimSpace(machineID)
	if id == "" || tokenID == "" || machineID == "" {
		return models.Host{}, false
	}
	for _, candidate := range hosts {
		if strings.TrimSpace(candidate.ID) != id {
			continue
		}
		if strings.TrimSpace(candidate.TokenID) != tokenID ||
			strings.TrimSpace(candidate.MachineID) != machineID ||
			hostAgentHostnamesMatch(candidate.Hostname, hostname) {
			return models.Host{}, false
		}
		if candidate.LastSeen.IsZero() ||
			now.Sub(candidate.LastSeen) > 3*hostAgentHealthWindow(candidate.IntervalSeconds) {
			return candidate, true
		}
		return models.Host{}, false
	}
	return models.Host{}, false
}

// removeSupersededHostRecord removes a host record that a live identity has
// superseded, along with its bindings, continuity, and tracking state. This is
// an internal supersession, not a user removal: no tombstone, no token
// revocation.
func (m *Monitor) removeSupersededHostRecord(staleID, replacementID, reason string) bool {
	staleID = strings.TrimSpace(staleID)
	if staleID == "" {
		return false
	}
	removed, ok := m.state.RemoveHost(staleID)
	if !ok {
		return false
	}
	m.state.RemoveConnectionHealth(hostConnectionPrefix + staleID)
	m.state.UnlinkNodesFromHostAgent(staleID)
	m.clearAgentLXCFilesystems(staleID)

	m.mu.Lock()
	for key, boundID := range m.hostTokenBindings {
		if strings.TrimSpace(boundID) == staleID {
			delete(m.hostTokenBindings, key)
		}
	}
	m.clearHostAgentIdentityTrackingLocked(staleID)
	m.mu.Unlock()
	m.trackAgentCephCluster(staleID, "")

	m.hostReportOrderMu.Lock()
	delete(m.hostReportOrders, staleID)
	m.hostReportOrderMu.Unlock()

	if m.hostContinuityStore != nil {
		if err := m.hostContinuityStore.Delete(staleID); err != nil {
			log.Warn().Err(err).Str("staleHostID", staleID).Msg("Failed to remove superseded host continuity entry")
		}
	}
	if m.alertManager != nil && staleID != replacementID {
		// Otherwise the same identity goes on under another name, and its next
		// report keeps or closes its alerts.
		m.alertManager.HandleHostRemoved(removed)
		m.SyncAlertState()
	}

	log.Info().
		Str("host", removed.Hostname).
		Str("staleHostID", staleID).
		Str("replacementHostID", replacementID).
		Msg(reason)
	return true
}

// supersedeStaleHostAgentDuplicates removes older generations left behind by
// installs completed before this cleanup existed. This is an internal
// supersession, not a user removal: it deliberately creates no tombstone and
// does not revoke either token. A token that is also another host's credential
// is not this machine's replacement install, so a record it files under a
// stopped machine's ID and hostname supersedes nothing: removing the stopped
// record would leave the token's own record as the only one for that machine,
// and fold the machine into it when it reports again.
func (m *Monitor) supersedeStaleHostAgentDuplicates(current models.Host, tokenRecord *config.APITokenRecord, hosts []models.Host) {
	if tokenRecord == nil || tokenRecord.CreatedAt.IsZero() {
		return
	}
	if hostTokenEnrolledElsewhere(tokenRecord, hosts, current.ID) {
		return
	}
	machineID := strings.TrimSpace(current.MachineID)
	hostname := strings.TrimSpace(current.Hostname)
	if machineID == "" || hostname == "" {
		return
	}

	for _, stale := range hosts {
		staleID := strings.TrimSpace(stale.ID)
		if staleID == "" ||
			strings.TrimSpace(stale.MachineID) != machineID ||
			!unifiedresources.HostnamesEquivalent(stale.Hostname, hostname) ||
			!stale.LastSeen.Before(tokenRecord.CreatedAt) {
			continue
		}

		if staleID == strings.TrimSpace(current.ID) {
			// The fresh install reused the physical host's stable ID. Remove
			// bindings for its pre-install token so the stopped old agent
			// cannot later overwrite the replacement through that same ID.
			currentTokenID := strings.TrimSpace(current.TokenID)
			m.mu.Lock()
			for key, boundID := range m.hostTokenBindings {
				if strings.TrimSpace(boundID) != staleID {
					continue
				}
				if key == currentTokenID || strings.HasPrefix(key, currentTokenID+":") {
					continue
				}
				delete(m.hostTokenBindings, key)
			}
			m.mu.Unlock()
			continue
		}

		m.removeSupersededHostRecord(staleID, current.ID, "Superseded stale host agent record after re-enrollment")
	}
}

// ApplyHostReport ingests a host agent report into the shared state.
func (m *Monitor) ApplyHostReport(report agentshost.Report, tokenRecord *config.APITokenRecord) (models.Host, error) {
	host, _, err := m.ApplyHostReportWithStatus(report, tokenRecord)
	return host, err
}

// ApplyHostReportWithStatus ingests a host agent report and explicitly returns
// accepted=true ONLY when the live report was accepted and applied (false for
// mock-mode discards and stale/duplicate ordering rejections).
func (m *Monitor) ApplyHostReportWithStatus(report agentshost.Report, tokenRecord *config.APITokenRecord) (models.Host, bool, error) {
	finish := m.trackAgentReportApply()
	completed := false
	defer func() { finish(completed) }()
	host, accepted, err := m.applyHostReportWithStatus(report, tokenRecord)
	completed = err == nil
	return host, accepted, err
}

func (m *Monitor) applyHostReportWithStatus(report agentshost.Report, tokenRecord *config.APITokenRecord) (models.Host, bool, error) {
	if mock.IsMockEnabled() {
		// Mock mode suspends real pull-based collection outright (PVE/PBS/PMG
		// clients are never built), and push-based agent reports get the same
		// treatment. Ingesting them would land a real machine in state, where
		// it raises alerts, persists host continuity, records metrics, and
		// feeds the online/offline sweep, all beside fixture data. The report
		// is acknowledged rather than rejected so a real agent does not read a
		// demo server as an outage and retry-storm it.
		return mockDiscardedHostReportAck(report), false, nil
	}

	m.hostAgentLifecycleMu.RLock()
	defer m.hostAgentLifecycleMu.RUnlock()

	receivedAt := time.Now()
	observedAt := receivedAt.UTC()

	hostname := strings.TrimSpace(report.Host.Hostname)
	if hostname == "" {
		return models.Host{}, false, fmt.Errorf("host report missing hostname")
	}
	if err := validateHostReportIdentity(report); err != nil {
		return models.Host{}, false, err
	}

	baseIdentifier := strings.TrimSpace(report.Host.ID)
	if baseIdentifier != "" {
		baseIdentifier = sanitizeDockerHostSuffix(baseIdentifier)
	}
	if baseIdentifier == "" {
		if machine := sanitizeDockerHostSuffix(report.Host.MachineID); machine != "" {
			baseIdentifier = machine
		}
	}
	if baseIdentifier == "" {
		if agentID := sanitizeDockerHostSuffix(report.Agent.ID); agentID != "" {
			baseIdentifier = agentID
		}
	}
	if baseIdentifier == "" {
		if hostName := sanitizeDockerHostSuffix(hostname); hostName != "" {
			baseIdentifier = hostName
		}
	}
	if baseIdentifier == "" {
		seedParts := uniqueNonEmptyStrings(
			report.Host.MachineID,
			report.Agent.ID,
			report.Host.Hostname,
		)
		if len(seedParts) == 0 {
			seedParts = []string{hostname}
		}
		seed := strings.Join(seedParts, "|")
		sum := sha1.Sum([]byte(seed))
		baseIdentifier = fmt.Sprintf("agent-%s", hex.EncodeToString(sum[:6]))
	}
	reportedIdentifier := baseIdentifier
	if persisted, ok := m.matchPersistedHostContinuity(report, tokenRecord); ok {
		if hostContinuityDeniesToken(persisted, tokenRecord) {
			return models.Host{}, false, fmt.Errorf(
				"API token %q was explicitly detached from host agent %q during removal and cannot report for that identity",
				strings.TrimSpace(tokenRecord.ID),
				strings.TrimSpace(persisted.HostID),
			)
		}
		baseIdentifier = strings.TrimSpace(persisted.HostID)
	}

	existingHostModels := m.state.GetHosts()

	reportMachineID := strings.TrimSpace(report.Host.MachineID)
	identifier := baseIdentifier
	hadPriorHostBinding := false
	if tokenRecord != nil && strings.TrimSpace(tokenRecord.ID) != "" {
		tokenID := strings.TrimSpace(tokenRecord.ID)
		bindingKey := hostTokenMachineBindingKey(tokenID, hostname, reportMachineID)

		m.mu.Lock()
		if m.hostTokenBindings == nil {
			m.hostTokenBindings = make(map[string]string)
		}
		boundID := lookupHostTokenBinding(m.hostTokenBindings, tokenID, hostname, reportMachineID)
		if boundID != "" && hostTokenBindingMachineConflict(existingHostModels, boundID, reportMachineID) {
			// The binding resolves to a record that provably belongs to a
			// different machine: a second standalone site reusing the same
			// short hostname and shared install token (#1753). Fall through to
			// the unbound path so this machine gets its own identity slot.
			boundID = ""
		}
		hadPriorHostBinding = boundID != ""
		if boundID != "" {
			m.hostTokenBindings[bindingKey] = boundID
		}
		m.mu.Unlock()

		// If we already have a binding for this token+hostname, use it to keep host IDs stable
		// even if another colliding host disappears later.
		if boundID != "" {
			identifier = boundID
			// A machine renamed while its old record still existed was forked
			// onto a suffixed identity to stay safe against cloned VMs
			// sharing a machine ID (#1584). Once the pre-rename record has
			// clearly stopped reporting, the collision is proven to be a
			// rename, not a clone, so heal back to the base identity that
			// workload modules still report under (#1667). A clone seen
			// reporting beside that record keeps its own ID when the other
			// machine is switched off.
			if stale, ok := m.renamedHostRecord(existingHostModels, boundID, baseIdentifier, tokenID, reportMachineID, hostname, receivedAt); ok {
				m.removeSupersededHostRecord(stale.ID, stale.ID, "Superseded stale pre-rename host record to heal forked identity")
				m.removeSupersededHostRecord(boundID, stale.ID, "Retired forked host identity after rename heal")
				m.mu.Lock()
				m.hostTokenBindings[bindingKey] = stale.ID
				m.mu.Unlock()
				identifier = stale.ID
			}
		} else {
			bindingID := baseIdentifier
			reusedStaleID := staleHostIdentityForReenrollment(report, tokenRecord, existingHostModels)
			if reusedStaleID != "" {
				bindingID = reusedStaleID
			}
			heldLive := false
			if reusedStaleID == "" {
				if ownID, ok := m.establishedForkID(existingHostModels, bindingID, tokenID, reportMachineID, hostname); ok {
					bindingID = ownID
					heldLive = true
				}
			}
			for _, candidate := range existingHostModels {
				if heldLive || strings.TrimSpace(candidate.ID) != bindingID {
					continue
				}
				heldLive = true
				if reusedStaleID == bindingID {
					break
				}
				if hostAgentHostnamesMatch(candidate.Hostname, hostname) && strings.TrimSpace(candidate.TokenID) == tokenID {
					break
				}

				// A colliding record that stopped reporting under its old
				// hostname is a rename, not a clone: supersede it and keep
				// the base identity instead of forking (#1667).
				if stale, ok := hostRenameHealSource(existingHostModels, bindingID, tokenID, strings.TrimSpace(report.Host.MachineID), hostname, receivedAt); ok &&
					!m.removedCloneBlocks(tokenID, reportMachineID) {
					m.removeSupersededHostRecord(stale.ID, bindingID, "Superseded stale pre-rename host record instead of forking identity")
					break
				}

				bindingID = forkedHostIdentifier(tokenID, hostname, bindingID)
				break
			}
			if !heldLive {
				// A restart or monitor reload empties the live host list, so
				// the loop above has nothing to compare against until the
				// holder of this identity reports again. Its continuity record
				// still names the token it reports under: fork another token
				// exactly as the live check would, rather than hand the
				// identity to whichever token names it first. A fresh install
				// token on the same machine still takes it over (#1654).
				if holder, held := m.persistedHostHeldByAnotherToken(bindingID, tokenID); held &&
					staleHostIdentityForReenrollment(report, tokenRecord, []models.Host{holder}) != bindingID {
					bindingID = forkedHostIdentifier(tokenID, hostname, bindingID)
				}
			}

			m.mu.Lock()
			if m.hostTokenBindings == nil {
				m.hostTokenBindings = make(map[string]string)
			}
			existing := lookupHostTokenBinding(m.hostTokenBindings, tokenID, hostname, reportMachineID)
			if existing != "" && hostTokenBindingMachineConflict(existingHostModels, existing, reportMachineID) {
				existing = ""
			}
			if existing != "" {
				m.hostTokenBindings[bindingKey] = existing
				identifier = existing
			} else {
				m.hostTokenBindings[bindingKey] = bindingID
				log.Debug().
					Str("tokenID", tokenID).
					Str("hostID", bindingID).
					Str("hostname", hostname).
					Msg("Bound host agent token to hostname")
				identifier = bindingID
			}
			m.mu.Unlock()
			if reusedStaleID != "" {
				m.retireSupersededHostTokenBindings(reusedStaleID, tokenID)
			}
		}
	}

	tokenID := ""
	tokenHash := ""
	if tokenRecord != nil {
		tokenID = strings.TrimSpace(tokenRecord.ID)
		tokenHash = strings.TrimSpace(tokenRecord.Hash)
	}
	blocked, wasRemoved := m.lookupRemovedHostAgent(identifier, hostname, report.Host.MachineID, tokenID)
	if wasRemoved && blocked.RemovedTokenHash != "" && tokenHash != "" && blocked.RemovedTokenHash != tokenHash {
		blocked, wasRemoved = m.lookupRemovedHostAgentForHash(identifier, hostname, report.Host.MachineID, tokenID, tokenHash)
	}
	if !wasRemoved && identifier != baseIdentifier && !hadPriorHostBinding {
		// Identity resolution can fork a re-enrolling machine onto a derived
		// suffix before the removal block is consulted: the fork keys off a
		// colliding live record with the same base ID and an older token, and
		// the block is keyed on the identity the operator removed (the base
		// machine identity). Consult the base identity too, so the block is
		// honoured (rejected, or cleared for a fresh install token) instead of
		// silently admitting the machine under a derived identity (#2113).
		//
		// A token that already had its own binding was forked previously and is
		// an established distinct host sharing a hostname/machine ID, so the
		// removed host's block must not capture it (#1753).
		if baseBlocked, baseRemoved := m.lookupRemovedHostAgentForHash(baseIdentifier, hostname, report.Host.MachineID, tokenID, tokenHash); baseRemoved {
			blocked, wasRemoved = baseBlocked, true
		}
	}
	if !wasRemoved && identifier != reportedIdentifier && !hadPriorHostBinding {
		// A machine removed while its clone stays enrolled resolves to the clone's
		// record, or to a new one beside it, when it is reinstalled. Its own
		// removal names its machine ID and hostname together.
		for _, entry := range m.state.GetRemovedHostAgents() {
			if hostAgentIdentifiersMatch(entry.MachineID, report.Host.MachineID) &&
				hostAgentHostnamesMatch(entry.Hostname, hostname) &&
				removedHostAgentAllowsFreshReenroll(entry, identifier, report, tokenRecord) {
				blocked, wasRemoved = entry, true
				break
			}
		}
	}
	if wasRemoved && removedHostAgentAllowsFreshReenroll(blocked, identifier, report, tokenRecord) {
		// A token minted after the host was removed means the user generated a
		// fresh install command for this machine: that is explicit re-enroll
		// intent, so clear the block instead of rejecting until the TTL
		// expires. A still-running old agent keeps presenting its pre-removal
		// token and stays blocked (#1581).
		cleared, err := m.allowHostAgentReenrollLocked(blocked.ID, tokenID, false)
		if err == nil && cleared {
			identifier = strings.TrimSpace(blocked.ID)
			if tokenID != "" {
				m.mu.Lock()
				if m.hostTokenBindings == nil {
					m.hostTokenBindings = make(map[string]string)
				}
				m.hostTokenBindings[hostTokenMachineBindingKey(tokenID, hostname, report.Host.MachineID)] = identifier
				m.mu.Unlock()
			}
			log.Info().
				Str("hostID", identifier).
				Str("blockedID", blocked.ID).
				Time("removedAt", blocked.RemovedAt).
				Time("tokenCreatedAt", tokenRecord.CreatedAt).
				Msg("Cleared host agent removal block: report presented a token created after removal")
			wasRemoved = false
		} else if err != nil {
			log.Warn().
				Err(err).
				Str("blockedID", blocked.ID).
				Msg("Failed to persist host agent re-enrollment allowance; report remains blocked")
		} else {
			log.Info().
				Str("blockedID", blocked.ID).
				Msg("Host agent re-enrollment transition was already consumed; report remains blocked")
		}
	}
	if wasRemoved {
		log.Info().
			Str("hostID", identifier).
			Time("removedAt", blocked.RemovedAt).
			Msg("Rejecting report from deliberately removed host agent")
		return models.Host{}, false, fmt.Errorf("host agent %q had monitoring stopped at %v and cannot report again. Re-enroll by reinstalling the agent with a newly generated API token, or wait for the block to clear 24 hours after removal", identifier, blocked.RemovedAt.Format(time.RFC3339))
	}

	unlockHostReport := m.lockHostReportApplication(identifier)
	defer unlockHostReport()

	// Identity resolution happens before taking the per-host lock. Refresh the
	// host models after waiting so comparisons use the latest accepted report,
	// not the pre-wait snapshot.
	existingHostModels = m.state.GetHosts()

	reportOrder, accepted := m.reserveHostReportOrder(identifier, report, receivedAt)
	if !accepted {
		return m.applyRejectedHostReportLiveness(identifier, report, receivedAt, reportOrder), false, nil
	}

	// Only a report without its own token record inherits the prior agent
	// row's token, and only that needs the snapshot-backed lookup registry.
	// Building it re-ingests the whole estate, so a token-authenticated report
	// skips it rather than rebuilding every resource on every report (#1803).
	previous, hasPrevious := m.previousHostReportView(identifier, tokenRecord)

	displayName := strings.TrimSpace(report.Host.DisplayName)
	if displayName == "" {
		displayName = hostname
	}

	memory := normalizeAgentMemory(
		report.Metrics.Memory.TotalBytes,
		report.Metrics.Memory.UsedBytes,
		report.Metrics.Memory.FreeBytes,
		report.Metrics.Memory.CacheBytes,
		report.Metrics.Memory.Usage,
		report.Metrics.Memory.SwapTotal,
		report.Metrics.Memory.SwapUsed,
	)

	disks := make([]models.Disk, 0, min(len(report.Disks), maxReportedPhysicalDisks))
	hostZFSPools := hostZFSPoolsFromAgentDisks(report.Disks)
	zfsHealthComplete := report.ZFSPoolInventoryComplete && len(report.ZFSPools) <= maxHostZFSPools
	if m.trueNASReportsHost(report.Host.Hostname) {
		zfsHealthComplete = true // The TrueNAS connection raises these pools' alerts.
	} else {
		hostZFSPools = addHostZFSPoolHealth(hostZFSPools, report.ZFSPools)
	}
	for _, disk := range report.Disks {
		if len(disks) == maxReportedPhysicalDisks {
			break
		}
		// Filter virtual/system filesystems and read-only filesystems to avoid cluttering
		// the UI with tmpfs, devtmpfs, /dev, /run, /sys, docker overlay mounts, snap mounts,
		// immutable OS images, etc. (issues #505, #690, #790). Preserve the
		// agent operator's explicit include override rather than filtering it again.
		if shouldSkip, _ := fsfilters.ShouldSkipFilesystem(disk.Type, disk.Mountpoint, uint64(disk.TotalBytes), uint64(disk.UsedBytes)); shouldSkip && !disk.ExplicitlyIncluded {
			continue
		}

		usage := safeFloat(disk.Usage)
		if usage <= 0 && disk.TotalBytes > 0 {
			usage = safePercentage(float64(disk.UsedBytes), float64(disk.TotalBytes))
		}
		disks = append(disks, models.Disk{
			Total:      disk.TotalBytes,
			Used:       disk.UsedBytes,
			Free:       disk.FreeBytes,
			Usage:      usage,
			Mountpoint: truncateReportedUTF8(disk.Mountpoint, maxHostZFSMountpointBytes),
			Type:       truncateReportedUTF8(disk.Type, maxReportedIdentityBytes),
			Device:     truncateReportedUTF8(disk.Device, maxHostZFSMountpointBytes),
		})
	}

	diskIO := make([]models.DiskIO, 0, len(report.DiskIO))
	for _, io := range report.DiskIO {
		diskIO = append(diskIO, models.DiskIO{
			Device:     io.Device,
			ReadBytes:  io.ReadBytes,
			WriteBytes: io.WriteBytes,
			ReadOps:    io.ReadOps,
			WriteOps:   io.WriteOps,
			ReadTime:   io.ReadTime,
			WriteTime:  io.WriteTime,
			IOTime:     io.IOTime,
		})
	}

	network := make([]models.HostNetworkInterface, 0, len(report.Network))
	for _, nic := range report.Network {
		network = append(network, models.HostNetworkInterface{
			Name:      nic.Name,
			MAC:       nic.MAC,
			Addresses: append([]string(nil), nic.Addresses...),
			RXBytes:   nic.RXBytes,
			TXBytes:   nic.TXBytes,
			SpeedMbps: nic.SpeedMbps,
			LinkUp:    nic.LinkUp,
		})
	}

	defaultGateways, dnsServers := hostRoutingFromReport(report.Routing)
	activePeers := hostActivePeersFromReport(report.ActivePeers)

	raid := make([]models.HostRAIDArray, 0, min(len(report.RAID), maxHostRAIDArrays))
	for _, array := range report.RAID {
		if len(raid) == maxHostRAIDArrays {
			break
		}
		devices := make([]models.HostRAIDDevice, 0, len(array.Devices))
		for _, dev := range array.Devices {
			devices = append(devices, models.HostRAIDDevice{
				Device: truncateReportedUTF8(dev.Device, maxReportedIdentityBytes),
				State:  truncateReportedUTF8(dev.State, maxReportedIdentityBytes),
				Slot:   dev.Slot,
			})
		}
		operation := truncateReportedUTF8(strings.TrimSpace(array.Operation), maxReportedIdentityBytes)
		rebuildPercent := safeFloat(array.RebuildPercent)
		rebuildSpeed := truncateReportedUTF8(strings.TrimSpace(array.RebuildSpeed), maxReportedIdentityBytes)
		if operation == "" {
			rebuildPercent = 0
			rebuildSpeed = ""
		}
		raid = append(raid, models.HostRAIDArray{
			Device:          truncateReportedUTF8(array.Device, maxReportedIdentityBytes),
			Name:            truncateReportedUTF8(array.Name, maxReportedIdentityBytes),
			Level:           truncateReportedUTF8(array.Level, maxReportedIdentityBytes),
			State:           truncateReportedUTF8(array.State, maxReportedIdentityBytes),
			RequiredDevices: array.RequiredDevices,
			TotalDevices:    array.TotalDevices,
			ActiveDevices:   array.ActiveDevices,
			WorkingDevices:  array.WorkingDevices,
			FailedDevices:   array.FailedDevices,
			SpareDevices:    array.SpareDevices,
			UUID:            truncateReportedUTF8(array.UUID, maxReportedIdentityBytes),
			Devices:         devices,
			RebuildPercent:  rebuildPercent,
			RebuildSpeed:    rebuildSpeed,
			Operation:       operation,
		})
	}

	// Convert Ceph data from agent report
	var cephData *models.HostCephCluster
	if report.Ceph != nil {
		cephData = convertAgentCephToModels(report.Ceph)
	}

	var unraidData *models.HostUnraidStorage
	if report.Unraid != nil {
		disks := make([]models.HostUnraidDisk, 0, min(len(report.Unraid.Disks), maxReportedPhysicalDisks))
		for _, disk := range report.Unraid.Disks {
			if len(disks) == maxReportedPhysicalDisks {
				break
			}
			device := strings.TrimSpace(disk.Device)
			rawStatus := strings.TrimSpace(disk.RawStatus)
			status := strings.TrimSpace(disk.Status)
			if status == "" {
				status = normalizeLegacyUnraidDiskStatus(rawStatus, device)
			}
			if isLegacyUnraidEmptySlot(disk, status) {
				continue
			}
			disks = append(disks, models.HostUnraidDisk{
				Name:        strings.TrimSpace(disk.Name),
				Device:      device,
				Role:        strings.TrimSpace(disk.Role),
				Status:      status,
				RawStatus:   rawStatus,
				Model:       strings.TrimSpace(disk.Model),
				Serial:      strings.TrimSpace(disk.Serial),
				Filesystem:  strings.TrimSpace(disk.Filesystem),
				Transport:   strings.TrimSpace(disk.Transport),
				SizeBytes:   disk.SizeBytes,
				UsedBytes:   disk.UsedBytes,
				FreeBytes:   disk.FreeBytes,
				Temperature: disk.Temperature,
				SpunDown:    disk.SpunDown,
				ReadCount:   disk.ReadCount,
				WriteCount:  disk.WriteCount,
				ErrorCount:  disk.ErrorCount,
				Slot:        disk.Slot,
			})
		}
		syncAction := strings.TrimSpace(report.Unraid.SyncAction)
		syncProgress := safeFloat(report.Unraid.SyncProgress)
		if syncAction == "" {
			syncProgress = 0
		}
		numProtected, numDisabled, numInvalid, numMissing := reconcileReportedUnraidCounts(report.Unraid, disks)
		unraidData = &models.HostUnraidStorage{
			ArrayStarted: report.Unraid.ArrayStarted,
			ArrayState:   strings.TrimSpace(report.Unraid.ArrayState),
			SyncAction:   syncAction,
			SyncProgress: syncProgress,
			SyncErrors:   report.Unraid.SyncErrors,
			NumDisks:     report.Unraid.NumDisks,
			NumProtected: numProtected,
			NumDisabled:  numDisabled,
			NumInvalid:   numInvalid,
			NumMissing:   numMissing,
			Disks:        disks,
		}
	}

	var previousHostModel *models.Host
	for i := range existingHostModels {
		if existingHostModels[i].ID == identifier {
			previousHostModel = &existingHostModels[i]
			break
		}
	}
	libvirtData := m.normalizeAgentLibvirtInventory(
		report.Libvirt,
		identifier,
		previousHostModel,
		observedAt,
		agentLibvirtSampleTime(report.SequenceID, report.Libvirt),
	)
	xcpngData := normalizeAgentXCPNGInventory(report.XCPNG, previousHostModel, observedAt)

	previousHost, _ := m.hostByID(identifier)
	agentUpdate := mergeAgentUpdateStatus(
		cloneModelAgentUpdateStatus(previousHost.AgentUpdate),
		convertAgentUpdateStatus(report.Agent.Update),
		strings.TrimSpace(report.Agent.UpdatedFrom),
		observedAt,
	)

	// Detect distinct machines flapping under one identity (e.g. template
	// deployments still sharing /etc/machine-id, the host-agent shape of
	// #1584) so the UI can warn instead of silently letting the reports
	// overwrite each other.
	identityConflict := m.trackHostAgentIdentity(identifier, hostname, strings.TrimSpace(report.Host.ReportIP), receivedAt)
	if identityConflict != nil {
		log.Warn().
			Str("hostID", identifier).
			Strs("hostnames", identityConflict.Hostnames).
			Strs("reportIPs", identityConflict.ReportIPs).
			Msg("Multiple machines appear to report under one host agent identity (cloned machines sharing /etc/machine-id?)")
	}

	host := models.Host{
		ID:                identifier,
		Hostname:          hostname,
		DisplayName:       displayName,
		Platform:          platformsupport.NormalizeAgentReportedPlatform(report.Host.Platform),
		OSName:            strings.TrimSpace(report.Host.OSName),
		OSVersion:         strings.TrimSpace(report.Host.OSVersion),
		KernelVersion:     strings.TrimSpace(report.Host.KernelVersion),
		Architecture:      strings.TrimSpace(report.Host.Architecture),
		CPUCount:          report.Host.CPUCount,
		CPUUsage:          reportedPercent(report.Metrics.CPUUsagePercent),
		LoadAverage:       append([]float64(nil), report.Host.LoadAverage...),
		Memory:            memory,
		Disks:             disks,
		ZFSPools:          hostZFSPools,
		DiskIO:            diskIO,
		NetworkInterfaces: network,
		DefaultGateways:   defaultGateways,
		DNSServers:        dnsServers,
		ActivePeers:       activePeers,
		Sensors: models.HostSensorSummary{
			TemperatureCelsius: cloneStringFloatMap(report.Sensors.TemperatureCelsius),
			FanRPM:             cloneStringFloatMap(report.Sensors.FanRPM),
			PowerWatts:         cloneStringFloatMap(report.Sensors.PowerWatts),
			Additional:         cloneStringFloatMap(report.Sensors.Additional),
			Custom:             convertAgentCustomSensorsToModels(report.Sensors.Custom),
			Native:             convertAgentNativeSensorsToModels(report.Sensors.Native),
			GPU:                convertAgentGPUToModels(report.Sensors.GPU),
			ThermalState:       convertAgentThermalStateToModels(report.Sensors.ThermalState),
			SMART:              convertAgentSMARTToModels(report.Sensors.SMART),
		},
		RAID:                  raid,
		RAIDInventoryComplete: report.RAIDInventoryComplete && len(report.RAID) <= maxHostRAIDArrays,
		UnraidUnavailable:     report.UnraidUnavailable,

		ZFSPoolInventoryComplete: zfsHealthComplete,

		Unraid:                  unraidData,
		Ceph:                    cephData,
		Libvirt:                 libvirtData,
		XCPNG:                   xcpngData,
		Status:                  "online",
		UptimeSeconds:           report.Host.UptimeSeconds,
		IntervalSeconds:         report.Agent.IntervalSeconds,
		LastSeen:                observedAt,
		AgentVersion:            strings.TrimSpace(report.Agent.Version),
		AgentReportedID:         strings.TrimSpace(report.Agent.ID),
		MachineID:               strings.TrimSpace(report.Host.MachineID),
		CommandsEnabled:         report.Agent.CommandsEnabled,
		OperationReceiptVersion: report.Agent.OperationReceiptVersion,
		ReportIP:                strings.TrimSpace(report.Host.ReportIP),
		Tags:                    truncateReportedHostTags(report.Tags),
		DiskExclude:             append([]string(nil), report.Agent.DiskExclude...),
		AppliedConfig:           convertAgentConfigFingerprint(report.Agent.AppliedConfig),
		AgentUpdate:             agentUpdate,
		AgentModules:            convertAgentModuleStatuses(report.Agent.Modules),
		AgentPrivilege:          convertAgentPrivilegeStatus(report.Agent.Privilege),
		PackageUpdates:          convertHostPackageUpdateStatus(&report, observedAt),
		StorageCleanup:          convertHostStorageCleanupStatus(report.Host.StorageCleanup, observedAt),
		IsLegacy:                isLegacyAgent(report.Agent.Type),
		IdentityConflict:        identityConflict,
	}

	// Normalize vendor-managed internal RAID arrays out of host state so they do
	// not surface as customer-facing degraded storage in APIs, resources, or alerts.
	host.RAID = storagehealth.FilterVendorManagedSystemRAIDArrays(host, host.RAID)

	if len(host.LoadAverage) == 0 {
		host.LoadAverage = nil
	}
	if len(host.Disks) == 0 {
		host.Disks = nil
	}
	if len(host.ZFSPools) == 0 {
		host.ZFSPools = nil
	}
	if len(host.DiskIO) == 0 {
		host.DiskIO = nil
	}
	if len(host.NetworkInterfaces) == 0 {
		host.NetworkInterfaces = nil
	}
	if len(host.RAID) == 0 {
		host.RAID = nil
	}

	if tokenRecord != nil {
		host.TokenID = tokenRecord.ID
		host.TokenHash = strings.TrimSpace(tokenRecord.Hash)
		host.TokenName = tokenRecord.Name
		host.TokenHint = tokenHintFromRecord(tokenRecord)
		if tokenRecord.LastUsedAt != nil {
			t := tokenRecord.LastUsedAt.UTC()
			host.TokenLastUsedAt = &t
		} else {
			now := time.Now().UTC()
			host.TokenLastUsedAt = &now
		}
	} else if hasPrevious {
		host.TokenID = previous.TokenID()
		host.TokenName = previous.TokenName()
		host.TokenHint = previous.TokenHint()
		host.TokenLastUsedAt = previous.TokenLastUsedAt()
		if priorHost, priorExists := m.hostByID(host.ID); priorExists {
			host.TokenHash = strings.TrimSpace(priorHost.TokenHash)
		}
	}

	prior, exists := m.hostByID(host.ID)
	if !exists && m.hostContinuityStore != nil {
		if entry, ok := m.hostContinuityStore.Get(host.ID); ok {
			prior = hostFromContinuityEntry(entry)
		}
	}
	host.APTCheckState = aptCheckState(report, prior)
	host.SharesMachineID = m.hostSharesMachineID(identifier, receivedAt)
	// Link host agent to matching PVE node/VM/container by hostname
	// This prevents duplication when users install agents on PVE cluster nodes
	linkedNodeID, linkedVMID, linkedContainerID := m.findLinkedProxmoxEntityFromPrior(
		hostname,
		report.Host.ReportIP,
		report.Network,
		prior,
	)
	// Unknown legacy provenance is not permission to erase an operator link.
	// Only associations created with explicit automatic provenance are cleaned.
	inferredNodeID, inferredVMID, inferredContainerID := linkedNodeID, linkedVMID, linkedContainerID
	host.NodeLinkSource = "automatic"
	if prior.NodeLinkSource == "manual" || prior.NodeLinkSource == "unlinked" ||
		(prior.NodeLinkSource == "" && prior.LinkedNodeID != "") {
		host.NodeLinkSource = prior.NodeLinkSource
		linkedNodeID = prior.LinkedNodeID
		linkedVMID, linkedContainerID = "", ""
	}
	// An operator split of the node a manual link names is the newer
	// decision (the agents API's link removes an older split first), so it
	// ends the manual intent, which persists with this report: the agent
	// links as Pulse infers again, and the split holds that link back below.
	// Kept, the intent would also reserve the node against other agents.
	// The state may already hold the link back, so the node comes from the
	// persisted intent, and only a split the store confirms ends it.
	if host.NodeLinkSource == "manual" {
		if linkedNodeID == "" && m.hostContinuityStore != nil {
			if entry, ok := m.hostContinuityStore.Get(host.ID); ok && entry.NodeLinkSource == "manual" {
				linkedNodeID = entry.LinkedNodeID
			}
		}
		if linkedNodeID != "" && m.nodeAgentSplitConfirmed(linkedNodeID, host) {
			host.NodeLinkSource = "automatic"
			linkedNodeID, linkedVMID, linkedContainerID = inferredNodeID, inferredVMID, inferredContainerID
			m.clearAgentLXCFilesystems(host.ID)
		}
	}
	if linkedNodeID != "" && host.NodeLinkSource != "manual" &&
		((m.hostContinuityStore != nil && m.hostContinuityStore.NodeLinkReservedByOther(host.ID, linkedNodeID)) ||
			m.nodeLinkHeldByOtherAgent(linkedNodeID, host.ID, receivedAt)) {
		linkedNodeID = ""
	}
	// The node's page drops a link the agent's own addresses contradict at every
	// poll. Linking here on the name alone would still hand the node's alerts to
	// a machine that only shares its name.
	if linkedNodeID != "" && host.NodeLinkSource == "automatic" &&
		m.state.HostContradictsNodeEndpoint(linkedNodeID, host) {
		linkedNodeID = ""
	}
	// The operator split this node from the agent (resources API unlink or
	// report-merge): the agent's LXC filesystems and everything else that
	// follows the link stay off the node, and what the agent already
	// contributed to its containers goes with the link.
	if linkedNodeID != "" && m.state.NodeAgentLinkSplit(linkedNodeID, host) {
		linkedNodeID = ""
		m.clearAgentLXCFilesystems(host.ID)
	}
	if linkedNodeID != "" {
		host.LinkedNodeID = linkedNodeID
		log.Debug().
			Str("hostId", identifier).
			Str("hostname", hostname).
			Str("linkedNodeId", linkedNodeID).
			Msg("Linked host agent to PVE node")
	}
	if linkedVMID != "" {
		host.LinkedVMID = linkedVMID
		log.Debug().
			Str("hostId", identifier).
			Str("hostname", hostname).
			Str("linkedVmId", linkedVMID).
			Msg("Linked host agent to VM")
	}
	if linkedContainerID != "" {
		host.LinkedContainerID = linkedContainerID
		log.Debug().
			Str("hostId", identifier).
			Str("hostname", hostname).
			Str("linkedContainerId", linkedContainerID).
			Msg("Linked host agent to container")
	}

	// Compute I/O rates from cumulative counters before adding to state.
	// Network and disk bytes from the agent are cumulative totals since boot;
	// the RateTracker converts them to bytes/second, just like VMs and containers.
	now := receivedAt
	counterSampled := agentIOCounterSampleTime(report)

	// Each interface has its own rate series. A cable, Wi-Fi or DHCP loss takes
	// an interface or its counters out of some reports, and its whole count
	// since boot must not enter as one interval's traffic when it returns.
	netInRate, netOutRate := -1.0, -1.0
	for _, nic := range host.NetworkInterfaces {
		// A port without an address is listed as hardware, without its counters.
		if nic.LinkUp != nil && len(nic.Addresses) == 0 && nic.RXBytes == 0 && nic.TXBytes == 0 {
			continue
		}
		_, _, _, in, out := m.rateTracker.calculateSampledRates(fmt.Sprintf("agent-nic:%s:%s", host.ID, nic.Name), IOMetrics{
			NetworkIn:  int64(nic.RXBytes),
			NetworkOut: int64(nic.TXBytes),
			Timestamp:  now,
		}, counterSampled)
		if in >= 0 {
			netInRate = max(netInRate, 0) + in
		}
		if out >= 0 {
			netOutRate = max(netOutRate, 0) + out
		}
	}

	// An md array's I/O is already counted on its members, so the total leaves
	// out arrays built on reported disks. raid, unlike host.RAID, still holds
	// the vendor system arrays. Totals over different disks are not comparable,
	// so each set of left-out arrays has its own rate series.
	arraysOnDisks := mdArraysOnReportedDisks(raid, host.DiskIO)
	var totalDiskReadBytes, totalDiskWriteBytes uint64
	for _, d := range host.DiskIO {
		if slices.Contains(arraysOnDisks, normalizeHostDiskDevice(d.Device)) {
			continue
		}
		totalDiskReadBytes += d.ReadBytes
		totalDiskWriteBytes += d.WriteBytes
	}
	diskReadRate, diskWriteRate := -1.0, -1.0
	// A report whose disk counters could not be read says nothing about them.
	if len(host.DiskIO) > 0 {
		diskRateKey := fmt.Sprintf("agent-disks:%s:%s", host.ID, strings.Join(arraysOnDisks, ","))
		diskReadRate, diskWriteRate, _, _, _ = m.rateTracker.calculateSampledRates(diskRateKey, IOMetrics{
			DiskRead:  int64(totalDiskReadBytes),
			DiskWrite: int64(totalDiskWriteBytes),
			Timestamp: now,
		}, counterSampled)
	}

	// Store computed rates on the host model so they flow through to unified resources
	if netInRate >= 0 {
		host.NetInRate = netInRate
	}
	if netOutRate >= 0 {
		host.NetOutRate = netOutRate
	}
	if diskReadRate >= 0 {
		host.DiskReadRate = diskReadRate
	}
	if diskWriteRate >= 0 {
		host.DiskWriteRate = diskWriteRate
	}
	host.DiskIORatesKnown = len(host.DiskIO) > 0 && diskReadRate >= 0 && diskWriteRate >= 0

	m.state.UpsertHost(host)
	if tokenRecord != nil && tokenRecord.ID != "" && host.TokenID == tokenRecord.ID {
		onboarding.Accepted(m.GetOrgID(), receivedAt)
	}
	// A split recorded since the check above is applied by the state under
	// its own lock; what follows (the node's back link, the agent's LXC
	// filesystems, its alert coverage and the persisted continuity) uses the
	// link the state kept.
	if host.LinkedNodeID != "" {
		if stored, ok := m.state.GetHost(host.ID); ok && stored.LinkedNodeID != host.LinkedNodeID {
			host.LinkedNodeID = stored.LinkedNodeID
			m.clearAgentLXCFilesystems(host.ID)
		}
	}
	m.state.SetConnectionHealth(hostConnectionPrefix+host.ID, true)
	m.supersedeStaleHostAgentDuplicates(host, tokenRecord, existingHostModels)

	// Update the linked PVE node to point back to this host agent
	if host.LinkedNodeID != "" {
		m.linkNodeToHostAgent(host.LinkedNodeID, host.ID)
		m.applyAgentLXCFilesystems(
			host.LinkedNodeID,
			host.ID,
			report.ProxmoxLXC,
			receivedAt,
			report.Agent.IntervalSeconds,
		)
		m.applyAgentLXCPackageUpdates(host.LinkedNodeID, host.ID, &report, observedAt)
	}

	// If host reports Ceph data, also update the global CephClusters state,
	// unless another reporting agent currently holds that cluster's record.
	if report.Ceph != nil {
		cephClusterID := agentCephClusterID(report.Ceph, identifier)
		if m.admitAgentCephCluster(cephClusterID, identifier, receivedAt) {
			cephCluster := convertAgentCephToGlobalCluster(report.Ceph, hostname, identifier, observedAt)
			m.trackAgentCephCluster(identifier, cephCluster.ID)
			storedCephCluster := m.state.UpsertCephCluster(cephCluster)
			log.Debug().
				Str("hostId", identifier).
				Str("hostname", hostname).
				Str("fsid", storedCephCluster.FSID).
				Str("source", storedCephCluster.Source).
				Str("health", storedCephCluster.Health).
				Int("osds", storedCephCluster.NumOSDs).
				Msg("Updated Ceph cluster from host agent")

			// #1341: the agent-reported Ceph cluster used to land in state but
			// never get evaluated for pool alerts. Only the Proxmox-API polling
			// path ran checkCephPoolStorage, so overrides set against
			// agent-prefixed pool IDs (e.g. agent:hostname-ceph-pool-foo) were
			// silently dormant. Run the alert check here so agent-sourced pools
			// actually fire.
			m.checkCephPoolStorage(storedCephCluster)
		} else {
			m.trackAgentCephCluster(identifier, "")
		}
	}

	if m.alertManager != nil {
		m.alertManager.CheckHost(host)
	}

	// Record host-agent metrics for sparkline charts.
	hostMetricKey := fmt.Sprintf("agent:%s", host.ID)

	hostDiskPercent, hasHostDiskUsage := unifiedresources.HostDiskUsagePercent(host.Disks)
	hostTemperature := models.HostSensorPrimaryCPUTemperatureCelsius(host.Sensors)
	hostGPUUtilization, hostGPUMemory, hostGPUTemperature := hostGPUMetrics(host.Sensors)

	if !shouldSkipNativeMockStateMetricWrites() {
		if m.metricsHistory != nil {
			m.metricsHistory.AddGuestMetric(hostMetricKey, "cpu", host.CPUUsage, now)
			if host.Memory.HasKnownUsage() {
				m.metricsHistory.AddGuestMetric(hostMetricKey, "memory", host.Memory.Usage, now)
			}
			if hasHostDiskUsage {
				m.metricsHistory.AddGuestMetric(hostMetricKey, "disk", hostDiskPercent, now)
			}
			if hostTemperature != nil {
				m.metricsHistory.AddGuestMetric(hostMetricKey, "temperature", *hostTemperature, now)
			}
			if hostGPUUtilization != nil {
				m.metricsHistory.AddGuestMetric(hostMetricKey, "gpu", *hostGPUUtilization, now)
			}
			if hostGPUMemory != nil {
				m.metricsHistory.AddGuestMetric(hostMetricKey, "gpu_memory", *hostGPUMemory, now)
			}
			if hostGPUTemperature != nil {
				m.metricsHistory.AddGuestMetric(hostMetricKey, "gpu_temperature", *hostGPUTemperature, now)
			}

			if netInRate >= 0 {
				m.metricsHistory.AddGuestMetric(hostMetricKey, "netin", netInRate, now)
			}
			if netOutRate >= 0 {
				m.metricsHistory.AddGuestMetric(hostMetricKey, "netout", netOutRate, now)
			}
			if diskReadRate >= 0 {
				m.metricsHistory.AddGuestMetric(hostMetricKey, "diskread", diskReadRate, now)
			}
			if diskWriteRate >= 0 {
				m.metricsHistory.AddGuestMetric(hostMetricKey, "diskwrite", diskWriteRate, now)
			}
		}

		m.writeHostPhysicalDiskIOMetrics(host, now, counterSampled)

		if m.metricsStore != nil {
			m.metricsStore.Write("agent", host.ID, "cpu", host.CPUUsage, now)
			if host.Memory.HasKnownUsage() {
				m.metricsStore.Write("agent", host.ID, "memory", host.Memory.Usage, now)
			}
			if hasHostDiskUsage {
				m.metricsStore.Write("agent", host.ID, "disk", hostDiskPercent, now)
			}
			if hostTemperature != nil {
				m.metricsStore.Write("agent", host.ID, "temperature", *hostTemperature, now)
			}
			if hostGPUUtilization != nil {
				m.metricsStore.Write("agent", host.ID, "gpu", *hostGPUUtilization, now)
			}
			if hostGPUMemory != nil {
				m.metricsStore.Write("agent", host.ID, "gpu_memory", *hostGPUMemory, now)
			}
			if hostGPUTemperature != nil {
				m.metricsStore.Write("agent", host.ID, "gpu_temperature", *hostGPUTemperature, now)
			}
			m.writeHostSMARTMetrics(host, now)
			if netInRate >= 0 {
				m.metricsStore.Write("agent", host.ID, "netin", netInRate, now)
			}
			if netOutRate >= 0 {
				m.metricsStore.Write("agent", host.ID, "netout", netOutRate, now)
			}
			if diskReadRate >= 0 {
				m.metricsStore.Write("agent", host.ID, "diskread", diskReadRate, now)
			}
			if diskWriteRate >= 0 {
				m.metricsStore.Write("agent", host.ID, "diskwrite", diskWriteRate, now)
			}
		}
		// A report that could not read libvirt keeps the last inventory, which
		// is not a new reading to chart.
		if report.Libvirt != nil {
			m.writeLibvirtDomainMetrics(host, now)
		}
	}

	// Store cluster peer sensor data if present and evict stale entries
	m.applyClusterSensors(host.ID, report.ClusterSensors, observedAt)
	// Availability results are ingested only once the host identity is
	// committed, because ownership is checked against that host ID.
	m.ApplyProbeAvailabilityResults(host.ID, probeAvailabilityResultsFromReport(report.AvailabilityResults))
	m.persistHostContinuity(host, &report, reportOrder)
	m.refreshUnifiedResourceStoreAfterAgentReport()

	return host, true, nil
}

// mdArraysOnReportedDisks returns the sorted names of the reported md arrays
// that have at least one member, or the disk holding it, in disks. An array
// whose members are all missing from disks is the only record of its I/O.
func mdArraysOnReportedDisks(arrays []models.HostRAIDArray, disks []models.DiskIO) []string {
	reported := make(map[string]bool, len(disks))
	for _, disk := range disks {
		reported[normalizeHostDiskDevice(disk.Device)] = true
	}
	var names []string
	for _, array := range arrays {
		name := normalizeHostDiskDevice(array.Device)
		if reported[name] && slices.ContainsFunc(array.Devices, func(member models.HostRAIDDevice) bool {
			device := normalizeHostDiskDevice(member.Device)
			return device != "" && (reported[device] || reported[stripPartitionSuffix(device)])
		}) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func hostZFSPoolsFromAgentDisks(disks []agentshost.Disk) []models.HostZFSPool {
	pools := make([]models.HostZFSPool, 0)
	for _, disk := range disks {
		name := strings.TrimSpace(disk.Device)
		if name == "" ||
			!strings.EqualFold(strings.TrimSpace(disk.Type), "zfs") ||
			len(disk.ZFSDatasets) == 0 {
			continue
		}
		datasets := make([]models.ZFSDataset, 0, len(disk.ZFSDatasets))
		for _, dataset := range disk.ZFSDatasets {
			if len(datasets) >= maxHostZFSDatasetsPerPool {
				break
			}
			datasetName := strings.TrimSpace(dataset.Name)
			datasetType := strings.ToLower(strings.TrimSpace(dataset.Type))
			if datasetType == "" {
				datasetType = "filesystem"
			}
			mountpoint := strings.TrimSpace(dataset.Mountpoint)
			if datasetName == "" ||
				!strings.HasPrefix(datasetName, name+"/") ||
				(datasetType != "filesystem" && datasetType != "volume") ||
				len(datasetName) > maxHostZFSDatasetNameBytes ||
				len(mountpoint) > maxHostZFSMountpointBytes ||
				dataset.UsedBytes < 0 ||
				dataset.AvailableBytes < 0 ||
				dataset.ReferencedBytes < 0 {
				continue
			}
			datasets = append(datasets, models.ZFSDataset{
				Name:            datasetName,
				Type:            datasetType,
				Mountpoint:      mountpoint,
				UsedBytes:       dataset.UsedBytes,
				AvailableBytes:  dataset.AvailableBytes,
				ReferencedBytes: dataset.ReferencedBytes,
			})
		}
		if len(datasets) > 0 {
			pools = append(pools, models.HostZFSPool{Name: name, Datasets: datasets})
		}
	}
	return pools
}

// dockerOOMKilledFromReport drops the out-of-memory mark of a container that
// ended for another reason, so alerts, Patrol and the page do not blame memory.
func dockerOOMKilledFromReport(payload agentsdocker.Container) *bool {
	killed := cloneReportBoolPtr(payload.OOMKilled)
	switch strings.ToLower(strings.TrimSpace(payload.State)) {
	case "exited", "dead", "restarting":
		if killed != nil {
			*killed = agentsdocker.EndedByOOM(*killed, payload.ExitCode)
		}
	}
	return killed
}

// addHostZFSPoolHealth joins what the agent read from zpool to the datasets of
// the same pool. A faulted pool mounts nothing, so it has no datasets entry.
func addHostZFSPoolHealth(pools []models.HostZFSPool, reported []agentshost.ZFSPool) []models.HostZFSPool {
	for i, pool := range reported {
		name := strings.TrimSpace(pool.Name)
		if i == maxHostZFSPools {
			break
		}
		if name == "" || len(name) > maxHostZFSDatasetNameBytes {
			continue
		}
		health := &models.ZFSPool{
			Name:           name,
			State:          strings.ToUpper(strings.TrimSpace(pool.State)),
			Scan:           strings.TrimSpace(pool.Scan),
			ReadErrors:     max(0, pool.ReadErrors),
			WriteErrors:    max(0, pool.WriteErrors),
			ChecksumErrors: max(0, pool.ChecksumErrors),
			DataErrors:     max(0, pool.DataErrors),
			DataErrorsRead: pool.DataErrorsRead,
			DetailsRead:    !pool.DetailsUnread,
			Devices:        []models.ZFSDevice{},
		}
		for _, device := range pool.Devices {
			if len(health.Devices) == maxHostZFSPoolDevices {
				break
			}
			health.Devices = append(health.Devices, models.ZFSDevice{
				Name:           strings.TrimSpace(device.Name),
				Type:           "disk",
				State:          strings.ToUpper(strings.TrimSpace(device.State)),
				ReadErrors:     max(0, device.ReadErrors),
				WriteErrors:    max(0, device.WriteErrors),
				ChecksumErrors: max(0, device.ChecksumErrors),
			})
		}
		at := slices.IndexFunc(pools, func(known models.HostZFSPool) bool { return known.Name == name })
		if at < 0 {
			at = len(pools)
			pools = append(pools, models.HostZFSPool{Name: name, Datasets: []models.ZFSDataset{}})
		}
		pools[at].Health = health
	}
	return pools
}

// trueNASReportsHost reports whether a TrueNAS connection monitors the machine
// an agent runs on. That connection raises the alerts of the machine's pools.
func (m *Monitor) trueNASReportsHost(hostname string) bool {
	if m == nil || strings.TrimSpace(hostname) == "" {
		return false
	}
	m.mu.RLock()
	orgID := normalizeTrueNASOrgID(m.orgID)
	poller, _ := m.supplementalProviders[unifiedresources.SourceTrueNAS].(*TrueNASPoller)
	m.mu.RUnlock()
	if poller == nil {
		return false
	}
	for _, configured := range poller.ConfiguredHostsForOrg(orgID) {
		if trueNASMatchesAnyHostname(trueNASMatchHostnames("", configured), hostname) {
			return true
		}
	}
	return slices.ContainsFunc(poller.GetCurrentRecordsForOrg(orgID), func(record unifiedresources.IngestRecord) bool {
		system := record.Resource.TrueNAS
		return system != nil && unifiedresources.HostnamesEquivalent(system.Hostname, hostname)
	})
}

// Retain only the consent transition across restarts. An old server can
// supply a previous version but no package history. That proves an upgrade,
// never that a particular machine previously returned an inventory.
func aptCheckState(report agentshost.Report, prior models.Host) string {
	enabled := report.Host.APTChecksEnabled
	if enabled == nil {
		status := report.Host.PackageUpdates
		if status != nil && status.Supported && status.Manager == "apt" && status.Error == "" && !status.CheckedAt.IsZero() {
			return "automatic"
		}
		return ""
	}
	if *enabled {
		return "enabled"
	}
	machine := strings.TrimSpace(report.Host.MachineID)
	if prior.IdentityConflict != nil || (prior.MachineID != "" && machine != prior.MachineID) {
		return "disabled"
	}
	switch prior.APTCheckState {
	case "automatic", "disabled-after-upgrade":
		return "disabled-after-upgrade"
	case "":
		version := strings.TrimSpace(report.Agent.Version)
		if strings.TrimSpace(report.Agent.UpdatedFrom) != "" ||
			(prior.AgentVersion != "" && version != "" && version != prior.AgentVersion) {
			return "disabled-after-upgrade"
		}
	}
	return "disabled"
}

// maxHostPackageUpdates matches packageUpdateMaxPackages in the agent.
const maxHostPackageUpdates = 200

func convertHostPackageUpdateStatus(report *agentshost.Report, observedAt time.Time) *models.HostPackageUpdateStatus {
	host := report.Host
	status := host.PackageUpdates
	if status == nil || (host.APTChecksEnabled != nil && !*host.APTChecksEnabled) {
		return nil
	}
	// Agents list at most 200. A longer list is not one of theirs, and each entry
	// can hold back the same update on other machines.
	listed := status.Packages[:min(len(status.Packages), maxHostPackageUpdates)]
	packages := make([]models.HostPackageUpdate, len(listed))
	for i, pkg := range listed {
		packages[i] = models.HostPackageUpdate{
			Name:             strings.TrimSpace(pkg.Name),
			InstalledVersion: strings.TrimSpace(pkg.InstalledVersion),
			AvailableVersion: strings.TrimSpace(pkg.AvailableVersion),
			Security:         pkg.Security,
		}
	}
	result := &models.HostPackageUpdateStatus{
		APTInspectionIssue: report.ValidatedAPTInspectionIssue(),
		Supported:          status.Supported,
		Manager:            strings.TrimSpace(status.Manager),
		InventoryHash:      strings.TrimSpace(status.InventoryHash),
		PendingCount:       max(0, status.PendingCount),
		Packages:           packages,
		CheckedAt:          status.CheckedAt.UTC(),
		ObservedAt:         observedAt.UTC(),
		RebootRequired:     status.RebootRequired,
		StaleLists:         status.StaleLists && status.PendingCount <= 0,
		NeedsRepair:        status.NeedsRepair,
		KeptBackCount:      max(0, status.KeptBackCount),
		OSName:             strings.TrimSpace(status.OSName),
		OSVersion:          strings.TrimSpace(status.OSVersion),
		Error:              strings.TrimSpace(status.Error),
	}
	// Legacy reports keep their package count, never a fabricated refresh.
	// A stamp observed after the simulation cannot vouch for that snapshot.
	if report.AllowsAPTMetadata() &&
		result.Supported && result.Manager == "apt" && result.Error == "" &&
		status.PendingCount >= len(packages) && result.CheckedAt.Unix() > 0 {
		if report.AllowsKernelInventory() {
			result.KernelInventory = status.KernelInventory.Validated()
		}
		// Accept only one form of evidence. Unknown or contradictory reports
		// cannot establish freshness or supply arbitrary agent text.
		switch status.APTMetadataIssue {
		case "":
			if status.APTRefreshMarkerAt.Unix() > 0 && !status.APTRefreshMarkerAt.After(result.CheckedAt) {
				result.APTRefreshMarkerAt = status.APTRefreshMarkerAt.UTC()
			}
		case agentshost.APTListsMissing, agentshost.APTRefreshUnknown, agentshost.APTMetadataUnverifiable, agentshost.APTScanIncomplete:
			if status.APTRefreshMarkerAt.IsZero() {
				result.APTMetadataIssue = status.APTMetadataIssue
			}
		}
	}
	return result
}

func convertHostStorageCleanupStatus(status *agentshost.StorageCleanupStatus, observedAt time.Time) *models.HostStorageCleanupStatus {
	if status == nil {
		return nil
	}
	return &models.HostStorageCleanupStatus{
		Supported:        status.Supported,
		Provider:         strings.TrimSpace(status.Provider),
		Fingerprint:      strings.TrimSpace(status.Fingerprint),
		ReclaimableBytes: status.ReclaimableBytes,
		CheckedAt:        status.CheckedAt.UTC(),
		ObservedAt:       observedAt.UTC(),
		Error:            strings.TrimSpace(status.Error),
	}
}

func convertAgentConfigFingerprint(value *agentshost.ConfigFingerprint) *models.AgentConfigFingerprint {
	if value == nil {
		return nil
	}
	return &models.AgentConfigFingerprint{
		Version: strings.TrimSpace(value.Version),
		Hash:    strings.TrimSpace(value.Hash),
	}
}

func convertAgentUpdateStatus(value *agentshost.UpdateStatus) *models.AgentUpdateStatus {
	if value == nil {
		return nil
	}
	return &models.AgentUpdateStatus{
		State:            strings.TrimSpace(value.State),
		AutoUpdate:       value.AutoUpdate,
		UpdatedFrom:      strings.TrimSpace(value.UpdatedFrom),
		AvailableVersion: strings.TrimSpace(value.AvailableVersion),
		LastCheckedAt:    cloneAgentStatusTime(value.LastCheckedAt),
		LastAttemptAt:    cloneAgentStatusTime(value.LastAttemptAt),
		LastSuccessAt:    cloneAgentStatusTime(value.LastSuccessAt),
		LastError:        strings.TrimSpace(value.LastError),
	}
}

func convertAgentModuleStatuses(values []agentshost.ModuleStatus) []models.AgentModuleStatus {
	if len(values) == 0 {
		return nil
	}
	result := make([]models.AgentModuleStatus, 0, len(values))
	for _, value := range values {
		name := strings.TrimSpace(value.Name)
		if name == "" {
			continue
		}
		result = append(result, models.AgentModuleStatus{
			Name:      name,
			Enabled:   value.Enabled,
			State:     strings.TrimSpace(value.State),
			LastError: strings.TrimSpace(value.LastError),
			UpdatedAt: value.UpdatedAt.UTC(),
		})
	}
	return result
}

// convertAgentPrivilegeStatus copies the agent-authored privilege profile
// into model state. It is informational only: nothing downstream may treat a
// non-root agent as unhealthy on this evidence alone.
func convertAgentPrivilegeStatus(value *agentshost.PrivilegeStatus) *models.AgentPrivilegeStatus {
	if value == nil {
		return nil
	}
	return &models.AgentPrivilegeStatus{
		RunningAsRoot:    value.RunningAsRoot,
		ServiceUser:      strings.TrimSpace(value.ServiceUser),
		CommandAuthority: strings.TrimSpace(value.CommandAuthority),
		TypedHelper:      value.TypedHelper,
		SmartctlHelper:   value.SmartctlHelper,
		PctHelper:        value.PctHelper,
	}
}

func mergeAgentUpdateStatus(previous, reported *models.AgentUpdateStatus, updatedFrom string, observedAt time.Time) *models.AgentUpdateStatus {
	if reported == nil {
		reported = cloneModelAgentUpdateStatus(previous)
	}
	if reported == nil && updatedFrom == "" {
		return nil
	}
	if reported == nil {
		reported = &models.AgentUpdateStatus{State: agentupdate.UpdateStateIdle, AutoUpdate: true}
	}
	if previous != nil {
		if reported.LastSuccessAt == nil {
			reported.LastSuccessAt = cloneAgentStatusTime(previous.LastSuccessAt)
		}
		if reported.UpdatedFrom == "" {
			reported.UpdatedFrom = previous.UpdatedFrom
		}
	}
	if updatedFrom != "" {
		reported.UpdatedFrom = updatedFrom
		succeededAt := observedAt.UTC()
		reported.LastSuccessAt = &succeededAt
	}
	return reported
}

func cloneModelAgentUpdateStatus(value *models.AgentUpdateStatus) *models.AgentUpdateStatus {
	if value == nil {
		return nil
	}
	copy := *value
	copy.LastCheckedAt = cloneAgentStatusTime(value.LastCheckedAt)
	copy.LastAttemptAt = cloneAgentStatusTime(value.LastAttemptAt)
	copy.LastSuccessAt = cloneAgentStatusTime(value.LastSuccessAt)
	return &copy
}

func cloneAgentStatusTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	copy := value.UTC()
	return &copy
}

func hostGPUMetrics(sensors models.HostSensorSummary) (
	utilizationPercent *float64,
	memoryPercent *float64,
	temperatureCelsius *float64,
) {
	for _, gpu := range sensors.GPU {
		if gpu.UtilizationPercent != nil {
			value := *gpu.UtilizationPercent
			if value >= 0 && value <= 100 &&
				(utilizationPercent == nil || value > *utilizationPercent) {
				copy := value
				utilizationPercent = &copy
			}
		}
		if gpu.MemoryUsedBytes != nil && gpu.MemoryTotalBytes != nil &&
			*gpu.MemoryUsedBytes >= 0 && *gpu.MemoryTotalBytes > 0 {
			value := float64(*gpu.MemoryUsedBytes) / float64(*gpu.MemoryTotalBytes) * 100
			if value <= 100 && (memoryPercent == nil || value > *memoryPercent) {
				copy := value
				memoryPercent = &copy
			}
		}
		if gpu.TemperatureCelsius != nil {
			value := *gpu.TemperatureCelsius
			if value > 0 && value <= 150 &&
				(temperatureCelsius == nil || value > *temperatureCelsius) {
				copy := value
				temperatureCelsius = &copy
			}
		}
	}
	return utilizationPercent, memoryPercent, temperatureCelsius
}

func (m *Monitor) writeHostSMARTMetrics(host models.Host, now time.Time) {
	if shouldSkipNativeMockStateMetricWrites() || m.metricsStore == nil {
		return
	}

	smartMetricIDs := make(map[string]struct{}, len(host.Sensors.SMART))
	for _, disk := range host.Sensors.SMART {
		resourceID := unifiedresources.HostSMARTDiskMetricID(host, disk)
		if resourceID == "" {
			continue
		}
		smartMetricIDs[resourceID] = struct{}{}

		// Chart the reading the disk shows: a row without its own carries the
		// host's Unraid reading for the disk.
		if temperature, collection := unifiedresources.HostSMARTDiskTemperature(host, disk); diskinventory.TemperatureCollected(temperature, collection) {
			m.metricsStore.Write("disk", resourceID, "smart_temp", float64(temperature), now)
		}

		attrs := disk.Attributes
		if attrs == nil {
			continue
		}

		if attrs.PowerOnHours != nil {
			m.metricsStore.Write("disk", resourceID, "smart_power_on_hours", float64(*attrs.PowerOnHours), now)
		}
		if attrs.PowerCycles != nil {
			m.metricsStore.Write("disk", resourceID, "smart_power_cycles", float64(*attrs.PowerCycles), now)
		}
		if attrs.ReallocatedSectors != nil {
			m.metricsStore.Write("disk", resourceID, "smart_reallocated_sectors", float64(*attrs.ReallocatedSectors), now)
		}
		if attrs.PendingSectors != nil {
			m.metricsStore.Write("disk", resourceID, "smart_pending_sectors", float64(*attrs.PendingSectors), now)
		}
		if attrs.OfflineUncorrectable != nil {
			m.metricsStore.Write("disk", resourceID, "smart_offline_uncorrectable", float64(*attrs.OfflineUncorrectable), now)
		}
		if attrs.UDMACRCErrors != nil {
			m.metricsStore.Write("disk", resourceID, "smart_crc_errors", float64(*attrs.UDMACRCErrors), now)
		}
		if attrs.PercentageUsed != nil {
			m.metricsStore.Write("disk", resourceID, "smart_percentage_used", float64(*attrs.PercentageUsed), now)
		}
		if attrs.AvailableSpare != nil {
			m.metricsStore.Write("disk", resourceID, "smart_available_spare", float64(*attrs.AvailableSpare), now)
		}
		if attrs.MediaErrors != nil {
			m.metricsStore.Write("disk", resourceID, "smart_media_errors", float64(*attrs.MediaErrors), now)
		}
		if attrs.UnsafeShutdowns != nil {
			m.metricsStore.Write("disk", resourceID, "smart_unsafe_shutdowns", float64(*attrs.UnsafeShutdowns), now)
		}
	}

	m.writeHostUnraidDiskTemperatures(host, smartMetricIDs, now)
}

// writeHostUnraidDiskTemperatures charts the temperature of each disk only the
// host's Unraid inventory reports, such as a member the agent's SMART
// collection skips under --disk-exclude. smartMetricIDs holds the history keys
// of the host's SMART rows. A disk under one of those keys is that row's to
// chart, and the row already carries the Unraid reading when it has none of
// its own. Unraid rows sharing a key are one disk in the registry, which keeps
// the latest of their readings, so the last row with a reading decides that
// key's sample.
func (m *Monitor) writeHostUnraidDiskTemperatures(host models.Host, smartMetricIDs map[string]struct{}, now time.Time) {
	if host.Unraid == nil {
		return
	}
	type reading struct {
		temperature int
		collection  *diskinventory.CollectionStatus
	}
	var keys []string
	readings := make(map[string]reading, len(host.Unraid.Disks))
	for _, disk := range host.Unraid.Disks {
		resourceID := unifiedresources.HostUnraidDiskMetricID(host, disk)
		if resourceID == "" {
			continue
		}
		if _, ok := smartMetricIDs[resourceID]; ok {
			continue
		}
		temperature, collection := unifiedresources.HostUnraidDiskTemperature(host, disk)
		if temperature <= 0 {
			continue
		}
		if _, ok := readings[resourceID]; !ok {
			keys = append(keys, resourceID)
		}
		readings[resourceID] = reading{temperature: temperature, collection: collection}
	}
	for _, resourceID := range keys {
		if r := readings[resourceID]; diskinventory.TemperatureCollected(r.temperature, r.collection) {
			m.metricsStore.Write("disk", resourceID, "smart_temp", float64(r.temperature), now)
		}
	}
}

func normalizeHostDiskDevice(device string) string {
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(device), "/dev/"))
}

func normalizeLegacyUnraidDiskStatus(rawStatus, device string) string {
	status := strings.ToUpper(strings.TrimSpace(rawStatus))
	switch {
	case status == "":
		if strings.TrimSpace(device) != "" {
			return "online"
		}
		return ""
	case strings.Contains(status, "DISK_OK") || status == "OK":
		return "online"
	case strings.Contains(status, "DISK_DSBL") || strings.Contains(status, "DISABLED"):
		return "disabled"
	case strings.Contains(status, "DISK_NP") || strings.Contains(status, "MISSING") || strings.Contains(status, "NOT_INSTALLED"):
		return "missing"
	case strings.Contains(status, "DISK_INVALID") || strings.Contains(status, "INVALID"):
		return "invalid"
	case strings.Contains(status, "DISK_WRONG") || strings.Contains(status, "WRONG"):
		return "wrong"
	case strings.Contains(status, "DISK_ERROR") || strings.Contains(status, "ERROR"):
		return "error"
	default:
		return strings.ToLower(status)
	}
}

func isLegacyUnraidEmptySlot(disk agentshost.UnraidDisk, normalizedStatus string) bool {
	rawStatus := strings.ToUpper(strings.TrimSpace(disk.RawStatus))
	status := strings.ToLower(strings.TrimSpace(normalizedStatus))
	if unraidstatus.IsExplicitMissingMember(rawStatus) {
		return false
	}
	if !strings.Contains(rawStatus, "DISK_NP") && status != "missing" {
		return false
	}
	return strings.TrimSpace(disk.Device) == "" &&
		!unraidstatus.HasMeaningfulIdentity(disk.Model, disk.Serial) &&
		!unraidstatus.HasMeaningfulFilesystem(disk.Filesystem) &&
		disk.SizeBytes == 0
}

// reconcileReportedUnraidCounts makes the filtered per-disk topology
// authoritative when an agent supplied structured statuses. This also repairs
// stale aggregate counters from older agents at the server ingestion boundary.
func reconcileReportedUnraidCounts(storage *agentshost.UnraidStorage, disks []models.HostUnraidDisk) (protected, disabled, invalid, missing int) {
	protected = storage.NumProtected
	disabled = storage.NumDisabled
	invalid = storage.NumInvalid
	missing = storage.NumMissing

	hasStructuredStatus := false
	hasStructuredParity := false
	structuredProtected, structuredDisabled, structuredInvalid, structuredMissing := 0, 0, 0, 0
	for _, disk := range disks {
		status := strings.ToLower(strings.TrimSpace(disk.Status))
		if status == "" {
			continue
		}
		hasStructuredStatus = true
		if strings.EqualFold(strings.TrimSpace(disk.Role), "parity") {
			hasStructuredParity = true
			if status == "online" {
				structuredProtected++
			}
		}
		switch status {
		case "disabled":
			structuredDisabled++
		case "invalid":
			structuredInvalid++
		case "missing":
			structuredMissing++
		}
	}
	if hasStructuredStatus {
		disabled = structuredDisabled
		invalid = structuredInvalid
		missing = structuredMissing
	}
	if hasStructuredParity {
		protected = structuredProtected
	}
	return protected, disabled, invalid, missing
}

type proxmoxDiskMatch struct {
	device   string
	metricID string
}

func hostDiskIOMetricResourceID(host models.Host, io models.DiskIO, proxmoxDisks []proxmoxDiskMatch) string {
	device := normalizeHostDiskDevice(io.Device)
	if device == "" {
		return ""
	}

	smartDevice := diskinventory.DeviceToken(io.Device)
	smartMetricID := ""
	smartRowID := ""
	for _, disk := range host.Sensors.SMART {
		if !strings.EqualFold(diskinventory.DeviceToken(disk.Device), smartDevice) {
			continue
		}
		// Multiple controller members share this kernel block path. The
		// counter belongs to the aggregate device, not any member. Judge that
		// on each row's own identity, standby rows included, since members
		// never take the path's Unraid serial.
		rowID := unifiedresources.HostSMARTDiskSourceID(host, disk)
		if smartRowID != "" && smartRowID != rowID {
			return ""
		}
		smartRowID = rowID
		if !disk.Standby {
			smartMetricID = unifiedresources.HostSMARTDiskMetricID(host, disk)
		}
	}
	if smartMetricID != "" {
		return smartMetricID
	}
	// A disk with no SMART reading to key it, spun down or unread, still
	// carries the serial its Unraid row reports.
	if unraidMetricID := unifiedresources.HostUnraidDeviceMetricID(host, device); unraidMetricID != "" {
		return unraidMetricID
	}

	for _, pd := range proxmoxDisks {
		if pd.device == "" || pd.metricID == "" {
			continue
		}
		if strings.EqualFold(pd.device, device) {
			return pd.metricID
		}
	}

	return fmt.Sprintf("%s:%s", strings.TrimSpace(host.ID), device)
}

// writeHostPhysicalDiskIOMetrics records per-device disk rates. now is Pulse
// receipt time for history and rate-series freshness; sampled times the
// counter interval itself.
func (m *Monitor) writeHostPhysicalDiskIOMetrics(host models.Host, now time.Time, sampled counterSampleTime) {
	if shouldSkipNativeMockStateMetricWrites() || (m.metricsHistory == nil && m.metricsStore == nil) {
		return
	}
	if len(host.DiskIO) == 0 {
		return
	}

	var proxmoxDisks []proxmoxDiskMatch
	if host.LinkedNodeID != "" {
		proxmoxDisks = m.proxmoxPhysicalDiskMatchesForLinkedNode(host.LinkedNodeID)
	}

	seenResourceIDs := make(map[string]struct{}, len(host.DiskIO))
	for _, io := range host.DiskIO {
		resourceID := hostDiskIOMetricResourceID(host, io, proxmoxDisks)
		if resourceID == "" {
			continue
		}
		if _, seen := seenResourceIDs[resourceID]; seen {
			continue
		}
		seenResourceIDs[resourceID] = struct{}{}

		trackerKey := fmt.Sprintf("disk:%s:%s", host.ID, normalizeHostDiskDevice(io.Device))
		current := IOMetrics{
			DiskRead:  int64(io.ReadBytes),
			DiskWrite: int64(io.WriteBytes),
			DiskBusy:  int64(io.IOTime),
			Timestamp: now,
		}
		readRate, writeRate, busyPct, _, _ := m.rateTracker.calculateSampledRates(trackerKey, current, sampled)

		if readRate >= 0 {
			if m.metricsHistory != nil {
				m.metricsHistory.AddDiskMetric(resourceID, "diskread", readRate, now)
			}
			if m.metricsStore != nil {
				m.metricsStore.Write("disk", resourceID, "diskread", readRate, now)
			}
		}
		if writeRate >= 0 {
			if m.metricsHistory != nil {
				m.metricsHistory.AddDiskMetric(resourceID, "diskwrite", writeRate, now)
			}
			if m.metricsStore != nil {
				m.metricsStore.Write("disk", resourceID, "diskwrite", writeRate, now)
			}
		}
		if busyPct >= 0 {
			if m.metricsHistory != nil {
				m.metricsHistory.AddDiskMetric(resourceID, "disk", busyPct, now)
			}
			if m.metricsStore != nil {
				m.metricsStore.Write("disk", resourceID, "disk", busyPct, now)
			}
		}
	}
}

func (m *Monitor) proxmoxPhysicalDiskMatchesForLinkedNode(linkedNodeID string) []proxmoxDiskMatch {
	if linkedNodeID == "" {
		return nil
	}
	readState := m.GetUnifiedReadStateOrSnapshot()
	if readState == nil {
		return nil
	}
	var matches []proxmoxDiskMatch
	for _, disk := range readState.PhysicalDisks() {
		instance := strings.TrimSpace(disk.Instance())
		node := strings.TrimSpace(disk.Node())
		var diskLinkedID string
		if instance == "" {
			diskLinkedID = node
		} else {
			diskLinkedID = fmt.Sprintf("%s-%s", instance, node)
		}
		if diskLinkedID != linkedNodeID {
			continue
		}
		metricID := strings.TrimSpace(disk.MetricResourceID())
		if metricID == "" {
			continue
		}
		matches = append(matches, proxmoxDiskMatch{
			device:   normalizeHostDiskDevice(disk.DevPath()),
			metricID: metricID,
		})
	}
	return matches
}

// applyClusterSensors stores temperature data a host agent collected from its
// Proxmox cluster siblings via SSH, so that getHostAgentTemperatureForNode can use
// it as a fallback. Entries are keyed by reporting agent and lowercase node
// name: agents in different clusters can each report a sibling of the same name.
func (m *Monitor) applyClusterSensors(reporterID string, entries []agentshost.ClusterNodeSensors, reportTime time.Time) {
	// Fast path: nothing to add and cache is empty — skip lock
	if len(entries) == 0 {
		m.clusterSensorsMu.RLock()
		empty := len(m.clusterSensorsCache) == 0
		m.clusterSensorsMu.RUnlock()
		if empty {
			return
		}
	}

	m.clusterSensorsMu.Lock()
	defer m.clusterSensorsMu.Unlock()

	for _, entry := range entries {
		nodeName := strings.ToLower(strings.TrimSpace(entry.NodeName))
		if nodeName == "" {
			continue
		}
		if len(entry.Sensors.TemperatureCelsius) == 0 {
			continue
		}

		m.clusterSensorsCache[reporterID+"\x00"+nodeName] = clusterSensorsCacheEntry{
			reporterID: reporterID,
			nodeName:   nodeName,
			sensors: models.HostSensorSummary{
				TemperatureCelsius: cloneStringFloatMap(entry.Sensors.TemperatureCelsius),
				FanRPM:             cloneStringFloatMap(entry.Sensors.FanRPM),
				PowerWatts:         cloneStringFloatMap(entry.Sensors.PowerWatts),
				Additional:         cloneStringFloatMap(entry.Sensors.Additional),
				ThermalState:       convertAgentThermalStateToModels(entry.Sensors.ThermalState),
			},
			updatedAt: reportTime,
		}
	}

	// Cache retention must cover the longest admitted reporting lease, so an
	// unrelated report cannot evict a still-current slow reporter's readings.
	// Reads enforce each reporter's shorter lease and original observation time.
	// Cluster sizes are small (3-16 nodes) so this bounded scan is cheap.
	now := time.Now()
	for key, entry := range m.clusterSensorsCache {
		if now.Sub(entry.updatedAt) > hostMaximumHealthWindow {
			delete(m.clusterSensorsCache, key)
		}
	}
}

// findLinkedProxmoxEntity searches for a PVE node, VM, or container with a matching hostname.
// Returns the IDs of matched entities (empty string if no match).
// When multiple entities match the same hostname (e.g., two PVE instances both have a node
// named "pve"), this function returns empty strings to avoid incorrect linking. Users should
// manually link agents to nodes via the UI in such cases.
func (m *Monitor) findLinkedProxmoxEntity(hostname string) (nodeID, vmID, containerID string) {
	return m.findLinkedProxmoxEntityWithHints(hostname, "", nil)
}

func collectReportedHostIPs(
	reportIP string,
	network []agentshost.NetworkInterface,
) map[string]struct{} {
	ips := make(map[string]struct{})
	if normalized := models.NodeLinkAddress(reportIP); normalized != "" {
		ips[normalized] = struct{}{}
	}

	for _, nic := range network {
		if models.IsHostLocalLinkInterface(nic.Name) {
			continue
		}
		for _, address := range nic.Addresses {
			if normalized := models.NodeLinkAddress(address); normalized != "" {
				ips[normalized] = struct{}{}
			}
		}
	}

	return ips
}

func collectNodeNetworkIPs(network []unifiedresources.NetworkInterface) map[string]struct{} {
	ips := make(map[string]struct{})
	for _, nic := range network {
		if models.IsHostLocalLinkInterface(nic.Name) {
			continue
		}
		for _, address := range nic.Addresses {
			if normalized := models.NodeLinkAddress(address); normalized != "" {
				ips[normalized] = struct{}{}
			}
		}
	}
	return ips
}

// uniqueNodeNetworkMatchesReportedHints accepts only provider-observed node
// addresses that belong to one current Proxmox node. This disambiguates the
// common FQDN-endpoint/short-hostname case without guessing when separate
// sites reuse an RFC1918 address or every node exposes the same bridge IP.
func uniqueNodeNetworkMatchesReportedHints(
	network []unifiedresources.NetworkInterface,
	reportedIPs map[string]struct{},
	ownerCounts map[string]int,
) bool {
	for ip := range collectNodeNetworkIPs(network) {
		if ownerCounts[ip] != 1 {
			continue
		}
		if _, reported := reportedIPs[ip]; reported {
			return true
		}
	}
	return false
}

func endpointHostMatchesReportedHints(
	endpointHost string,
	reportedHostname string,
	reportedIPs map[string]struct{},
) bool {
	normalizedEndpointHost := strings.TrimSpace(strings.ToLower(endpointHost))
	if normalizedEndpointHost == "" {
		return false
	}

	if normalizedReportedIP := unifiedresources.NormalizeIP(normalizedEndpointHost); normalizedReportedIP != "" {
		_, ok := reportedIPs[normalizedReportedIP]
		return ok
	}

	normalizedReportedHostname := strings.TrimSpace(strings.ToLower(reportedHostname))
	return normalizedReportedHostname != "" && normalizedEndpointHost == normalizedReportedHostname
}

func (m *Monitor) findLinkedProxmoxEntityWithHints(
	hostname string,
	reportIP string,
	network []agentshost.NetworkInterface,
) (nodeID, vmID, containerID string) {
	return m.findLinkedProxmoxEntityFromPrior(hostname, reportIP, network, models.Host{})
}

// guestNamedLikeAgent is one VM or container whose name matches an agent's
// hostname, with the addresses Pulse knows it holds.
type guestNamedLikeAgent struct {
	id          string
	isContainer bool
	ips         map[string]struct{}
}

func newGuestNamedLikeAgent(id string, isContainer bool, network []unifiedresources.NetworkInterface, addresses []string) guestNamedLikeAgent {
	ips := collectNodeNetworkIPs(network)
	if len(network) == 0 {
		for _, address := range addresses {
			if normalized := models.NodeLinkAddress(address); normalized != "" {
				ips[normalized] = struct{}{}
			}
		}
	}
	return guestNamedLikeAgent{id: id, isContainer: isContainer, ips: ips}
}

// addressesContradict reports whether Pulse knows this guest's addresses and
// the agent's, and they have none in common.
func (g guestNamedLikeAgent) addressesContradict(reportedIPs map[string]struct{}) bool {
	if len(g.ips) == 0 || len(reportedIPs) == 0 {
		return false
	}
	for ip := range g.ips {
		if _, reported := reportedIPs[ip]; reported {
			return false
		}
	}
	return true
}

// sameProxmoxGuestReference compares guest source IDs. A guest keeps its
// connection and VMID across a migration; the node segment moves with it.
func sameProxmoxGuestReference(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	aInstance, _, aVMID, aOK := unifiedresources.ParseProxmoxGuestSourceID(a)
	bInstance, _, bVMID, bOK := unifiedresources.ParseProxmoxGuestSourceID(b)
	return aOK && bOK && aInstance == bInstance && aVMID == bVMID
}

// guestProvenByAddress finds the guest holding an address the agent reports, when
// that address cannot be anyone else's. Two guests holding one address proves
// nothing, since sites reuse ranges. For the same reason an address from a reusable
// range held by the only guest Pulse knows the addresses of proves nothing either:
// a guest whose addresses are unknown may hold it too.
func guestProvenByAddress(guests []guestNamedLikeAgent, reportedIPs map[string]struct{}) *guestNamedLikeAgent {
	owners := make(map[string]int)
	allKnown := true
	for _, guest := range guests {
		if len(guest.ips) == 0 {
			allKnown = false
		}
		for ip := range guest.ips {
			owners[ip]++
		}
	}
	var proven *guestNamedLikeAgent
	for i := range guests {
		for ip := range guests[i].ips {
			if _, reported := reportedIPs[ip]; !reported || owners[ip] != 1 {
				continue
			}
			if !allKnown && models.LinkAddressCanRepeatAcrossSites(ip) {
				continue
			}
			if proven != nil && proven.id != guests[i].id {
				return nil
			}
			proven = &guests[i]
		}
	}
	return proven
}

// resolveGuestNamedLikeAgent picks the guest an agent runs in. A name fits every
// guest that has it, whichever installation or kind each is, and adding an
// installation must not cost a guest its working link (#2681). Among several: an
// address that proves one of them decides; otherwise the guest the agent is already
// linked to keeps it, unless its known addresses have nothing in common with the
// report. Anything else stays unlinked rather than guessing.
//
// A guest's known addresses can be stale (an LXC's configured address, a VM's
// cached guest-agent reply), so they only ever refuse a choice among several. They
// do not remove the link of the only guest with that name.
func resolveGuestNamedLikeAgent(guests []guestNamedLikeAgent, reportedIPs map[string]struct{}, prior models.Host) *guestNamedLikeAgent {
	if len(guests) == 1 {
		return &guests[0]
	}
	if proven := guestProvenByAddress(guests, reportedIPs); proven != nil {
		return proven
	}
	for i := range guests {
		priorID := prior.LinkedVMID
		if guests[i].isContainer {
			priorID = prior.LinkedContainerID
		}
		if !sameProxmoxGuestReference(priorID, guests[i].id) {
			continue
		}
		if guests[i].addressesContradict(reportedIPs) {
			return nil
		}
		return &guests[i]
	}
	return nil
}

// findLinkedProxmoxEntityFromPrior is findLinkedProxmoxEntityWithHints for an
// agent whose earlier link is known, which settles a name other installations
// also use when the reported addresses cannot.
func (m *Monitor) findLinkedProxmoxEntityFromPrior(
	hostname string,
	reportIP string,
	network []agentshost.NetworkInterface,
	prior models.Host,
) (nodeID, vmID, containerID string) {
	if hostname == "" {
		return "", "", ""
	}

	// A short name may match its FQDN, but two different FQDNs are not the
	// same machine. Collapsing both to the first label can erase a working
	// guest link when an independent installation is added, or link a sole
	// unrelated guest before that installation has been discovered.
	matchHostname := func(name string) bool {
		return unifiedresources.HostnamesEquivalent(hostname, name)
	}

	readState := m.GetUnifiedReadStateOrSnapshot()
	if readState == nil {
		return "", "", ""
	}
	nodes := readState.Nodes()

	type linkedEntityMatch struct {
		id       string
		instance string
	}

	reportedIPs := collectReportedHostIPs(reportIP, network)
	nodeIPOwnerCounts := make(map[string]int)
	for _, node := range nodes {
		for ip := range collectNodeNetworkIPs(node.NetworkInterfaces()) {
			nodeIPOwnerCounts[ip]++
		}
	}

	// First, try to match the configured PVE node endpoint or a unique address
	// from the provider-observed node network inventory against the host report.
	// Both are stronger than node-name matching and can disambiguate nodes that
	// share the same short hostname but have different management addresses.
	var endpointMatchedNodes []linkedEntityMatch
	for _, node := range nodes {
		if endpointHostMatchesReportedHints(extractHostname(node.HostURL()), hostname, reportedIPs) ||
			uniqueNodeNetworkMatchesReportedHints(node.NetworkInterfaces(), reportedIPs, nodeIPOwnerCounts) {
			endpointMatchedNodes = append(endpointMatchedNodes, linkedEntityMatch{
				id:       node.SourceID(),
				instance: node.Instance(),
			})
		}
	}
	if len(endpointMatchedNodes) == 1 {
		return endpointMatchedNodes[0].id, "", ""
	}
	if len(endpointMatchedNodes) > 1 {
		log.Warn().
			Str("hostname", hostname).
			Str("reportIP", strings.TrimSpace(reportIP)).
			Int("matchCount", len(endpointMatchedNodes)).
			Msg("Multiple PVE node endpoints match host report hints - cannot auto-link host agent. Manual linking required via UI.")
		return "", "", ""
	}

	// Check PVE nodes first - but detect ambiguity when multiple nodes match
	var matchingNodes []linkedEntityMatch
	for _, node := range nodes {
		// Merged display names can come from the linked agent, not the provider.
		if matchHostname(node.NodeName()) {
			matchingNodes = append(matchingNodes, linkedEntityMatch{
				id:       node.SourceID(),
				instance: node.Instance(),
			})
		}
	}
	if len(matchingNodes) == 1 {
		return matchingNodes[0].id, "", ""
	}
	if len(matchingNodes) > 1 {
		// A node added later under the same name does not end a link the agent
		// already holds. Its endpoint and address evidence, checked above, had
		// their chance to say otherwise.
		for _, node := range matchingNodes {
			if node.id == prior.LinkedNodeID {
				return node.id, "", ""
			}
		}
		// Multiple nodes with the same hostname - can't auto-link, would cause data mixing
		log.Warn().
			Str("hostname", hostname).
			Int("matchCount", len(matchingNodes)).
			Strs("instances", func() []string {
				instances := make([]string, len(matchingNodes))
				for i, n := range matchingNodes {
					instances[i] = n.instance
				}
				return instances
			}()).
			Msg("Multiple PVE nodes match hostname - cannot auto-link host agent. Manual linking required via UI.")
		return "", "", ""
	}

	// Guests next. VMs and containers share one list: a VM added elsewhere under
	// a container's name must not take the agent from that container.
	var guests []guestNamedLikeAgent
	for _, vm := range readState.VMs() {
		if matchHostname(vm.Name()) {
			guests = append(guests, newGuestNamedLikeAgent(vm.SourceID(), false, vm.NetworkInterfaces(), vm.IPAddresses()))
		}
	}
	for _, ct := range readState.Containers() {
		if matchHostname(ct.Name()) {
			guests = append(guests, newGuestNamedLikeAgent(ct.SourceID(), true, ct.NetworkInterfaces(), ct.IPAddresses()))
		}
	}
	if len(guests) == 0 {
		return "", "", ""
	}
	guest := resolveGuestNamedLikeAgent(guests, reportedIPs, prior)
	if guest == nil {
		log.Warn().
			Str("hostname", hostname).
			Int("matchCount", len(guests)).
			Msg("Guests named like this host cannot be told apart - cannot auto-link host agent. Manual linking required via UI.")
		return "", "", ""
	}
	if guest.isContainer {
		return "", "", guest.id
	}
	return "", guest.id, ""
}

// linkNodeToHostAgent updates a PVE node to link to its host agent.
func (m *Monitor) linkNodeToHostAgent(nodeID, hostAgentID string) {
	m.state.LinkNodeToHostAgent(nodeID, hostAgentID)
}

const (
	removedDockerHostsTTL = 24 * time.Hour // Clean up removed hosts tracking after 24 hours
	removedHostAgentsTTL  = 24 * time.Hour // Clean up removed host agent tracking after 24 hours
)

// recoverFromPanic recovers from panics in monitoring goroutines and logs them.
// This prevents a panic in one component from crashing the entire monitoring system.
func recoverFromPanic(goroutineName string) {
	if r := recover(); r != nil {
		log.Error().
			Str("goroutine", goroutineName).
			Interface("panic", r).
			Stack().
			Msg("Recovered from panic in monitoring goroutine")
	}
}

// cleanupRemovedDockerHosts expires removed Docker host blocks older than 24
// hours. Persisted entries are swept by their own RemovedAt because the
// in-memory map resets on restart (see cleanupRemovedHostAgents, #1581).
func (m *Monitor) cleanupRemovedDockerHosts(now time.Time) {
	expired := make(map[string]time.Time)

	for _, entry := range m.state.GetRemovedDockerHosts() {
		if now.Sub(entry.RemovedAt) > removedDockerHostsTTL {
			expired[entry.ID] = entry.RemovedAt
		}
	}

	m.mu.Lock()
	for hostID, removedAt := range m.removedDockerHosts {
		if now.Sub(removedAt) > removedDockerHostsTTL {
			expired[hostID] = removedAt
		}
	}
	m.mu.Unlock()

	// Remove from state and map without holding both locks
	for hostID, removedAt := range expired {
		m.state.RemoveRemovedDockerHost(hostID)

		m.mu.Lock()
		delete(m.removedDockerHosts, hostID)
		m.mu.Unlock()

		log.Debug().
			Str("dockerHostID", hostID).
			Time("removedAt", removedAt).
			Msg("Cleaned up old removed Docker host entry")
	}
}

// hydrateRemovedHostAgents restores durable removal tombstones before the
// monitor accepts reports. Expired tombstones are deleted eagerly; if that
// delete cannot be persisted, the block is retained in memory to fail closed.
func (m *Monitor) hydrateRemovedHostAgents(now time.Time) {
	if m == nil || m.hostContinuityStore == nil || m.state == nil {
		return
	}

	for _, continuity := range m.hostContinuityStore.RemovedEntries() {
		if now.Sub(continuity.RemovedAt) > removedHostAgentsTTL {
			if err := m.hostContinuityStore.Delete(continuity.HostID); err == nil {
				continue
			} else {
				log.Warn().
					Err(err).
					Str("hostID", continuity.HostID).
					Msg("Failed to expire durable host-agent removal tombstone; retaining block")
			}
		}

		entry := removedHostAgentFromContinuity(continuity)
		m.state.AddRemovedHostAgent(entry)
		m.mu.Lock()
		if m.removedHostAgents == nil {
			m.removedHostAgents = make(map[string]time.Time)
		}
		m.removedHostAgents[entry.ID] = entry.RemovedAt
		m.mu.Unlock()
	}
}

// expiredRemovedHostAgents returns the removal tombstones older than 24 hours.
func (m *Monitor) expiredRemovedHostAgents(now time.Time) map[string]time.Time {
	expired := make(map[string]time.Time)

	for _, entry := range m.state.GetRemovedHostAgents() {
		if now.Sub(entry.RemovedAt) > removedHostAgentsTTL {
			expired[entry.ID] = entry.RemovedAt
		}
	}

	m.mu.Lock()
	for hostID, removedAt := range m.removedHostAgents {
		if now.Sub(removedAt) > removedHostAgentsTTL {
			expired[hostID] = removedAt
		}
	}
	m.mu.Unlock()

	return expired
}

// cleanupRemovedHostAgents expires removal tombstones older than 24 hours.
// Durable state is deleted before memory so a persistence failure retains the
// deny boundary across this process and the next restart.
func (m *Monitor) cleanupRemovedHostAgents(now time.Time) {
	// Avoid taking the lifecycle lock at all when nothing is due.
	if len(m.expiredRemovedHostAgents(now)) == 0 {
		return
	}

	// A waiting RWMutex writer blocks later readers as well as this
	// monitoring tick. If a report or lifecycle change is in flight, leave
	// the blocks intact and let the next ordinary sweep retry.
	if !m.hostAgentLifecycleMu.TryLock() {
		return
	}
	defer m.hostAgentLifecycleMu.Unlock()

	// Another lifecycle transition may have changed what is due since the
	// first check. Only the second, exclusive check authorizes deletion.
	for hostID, removedAt := range m.expiredRemovedHostAgents(now) {
		if m.hostContinuityStore != nil {
			if continuity, ok := m.hostContinuityStore.Get(hostID); ok && !continuity.RemovedAt.IsZero() {
				if err := m.hostContinuityStore.Delete(hostID); err != nil {
					log.Warn().
						Err(err).
						Str("hostID", hostID).
						Msg("Failed to expire durable host-agent removal tombstone; retaining block")
					continue
				}
			}
		}

		m.state.RemoveRemovedHostAgent(hostID)

		m.mu.Lock()
		delete(m.removedHostAgents, hostID)
		m.mu.Unlock()

		log.Debug().
			Str("hostID", hostID).
			Time("removedAt", removedAt).
			Msg("Cleaned up old removed host agent entry")
	}
}

type cacheExpiryLog struct {
	key string
	at  time.Time
}

func cacheExpiryDebugEnabled() bool {
	return logging.IsLevelEnabled(zerolog.DebugLevel) && log.Logger.GetLevel() <= zerolog.DebugLevel
}

// Write only after releasing the cache locks: the log sink can block even
// though live polls still need these caches to read and publish observations.
func logCacheExpiries(entries []cacheExpiryLog, keyField, timeField, message string) {
	for _, entry := range entries {
		log.Debug().Str(keyField, entry.key).Time(timeField, entry.at).Msg(message)
	}
}

// cleanupGuestMetadataCache removes stale guest metadata cache and limiter entries.
// Idle entries older than 2x the cache TTL (10 minutes) are removed to prevent
// unbounded growth when VMs are deleted or moved. A successful observation's age
// is not cache activity: empty/failed metadata must not erase an active guest's
// OS-info failure counter or known-unsupported command suppression.
func (m *Monitor) cleanupGuestMetadataCache(now time.Time) {
	const maxAge = 2 * guestMetadataCacheTTL // 10 minutes
	debug := cacheExpiryDebugEnabled()
	var expiredCache, expiredLimiter []cacheExpiryLog

	// Serialize the activity check with touches and reservations. No caller holds
	// the metadata lock while acquiring the limiter lock; this order also keeps
	// in-flight ownership intact throughout a sweep.
	m.guestMetadataLimiterMu.Lock()
	m.guestMetadataMu.Lock()
	for key, entry := range m.guestMetadataCache {
		activityAt := m.guestMetadataLastAccess[key]
		if entry.fetchedAt.After(activityAt) {
			activityAt = entry.fetchedAt // Also supports legacy/seeded cache entries.
		}
		if m.guestMetadataInFlight[key] == nil && now.Sub(activityAt) > maxAge {
			delete(m.guestMetadataCache, key)
			if debug {
				expiredCache = append(expiredCache, cacheExpiryLog{key, entry.fetchedAt})
			}
		}
	}
	m.guestMetadataMu.Unlock()

	for key, accessedAt := range m.guestMetadataLastAccess {
		if m.guestMetadataInFlight[key] == nil && now.Sub(accessedAt) > maxAge {
			delete(m.guestMetadataLastAccess, key)
		}
	}
	for key, nextAllowed := range m.guestMetadataLimiter {
		// Keep near-term limiter state; remove long-idle keys.
		if m.guestMetadataInFlight[key] == nil && now.Sub(nextAllowed) > maxAge {
			delete(m.guestMetadataLimiter, key)
			if debug {
				expiredLimiter = append(expiredLimiter, cacheExpiryLog{key, nextAllowed})
			}
		}
	}
	m.guestMetadataLimiterMu.Unlock()

	logCacheExpiries(expiredCache, "key", "fetchedAt", "Cleaned up stale guest metadata cache entry")
	logCacheExpiries(expiredLimiter, "key", "nextAllowed", "Cleaned up stale guest metadata limiter entry")
}

// cleanupTrackingMaps removes stale entries from various tracking maps to prevent unbounded memory growth.
// This cleans up auth tracking, polling timestamps, and circuit breaker state for resources
// that haven't been accessed in over 24 hours.
func (m *Monitor) cleanupTrackingMaps(now time.Time) {
	const staleThreshold = 24 * time.Hour
	cutoff := now.Add(-staleThreshold)
	cleaned := 0

	m.mu.Lock()

	// Clean up auth tracking maps - entries older than 24 hours
	for nodeID, ts := range m.lastAuthAttempt {
		if ts.Before(cutoff) {
			delete(m.lastAuthAttempt, nodeID)
			delete(m.authFailures, nodeID)
			cleaned++
		}
	}

	// Clean up last cluster check timestamps
	for instanceID, ts := range m.lastClusterCheck {
		if ts.Before(cutoff) {
			delete(m.lastClusterCheck, instanceID)
			cleaned++
		}
	}

	// Clean up last physical disk poll timestamps
	for instanceID, ts := range m.lastPhysicalDiskPoll {
		if ts.Before(cutoff) {
			delete(m.lastPhysicalDiskPoll, instanceID)
			cleaned++
		}
	}

	// Clean up last PVE backup poll timestamps
	for instanceID, ts := range m.lastPVEBackupPoll {
		if ts.Before(cutoff) {
			delete(m.lastPVEBackupPoll, instanceID)
			delete(m.pveBackupInventoryReady, instanceID)
			delete(m.pveBackupTemplateSubjects, instanceID)
			cleaned++
		}
	}

	// Clean up last PBS backup poll timestamps
	for instanceID, ts := range m.lastPBSBackupPoll {
		if ts.Before(cutoff) {
			delete(m.lastPBSBackupPoll, instanceID)
			cleaned++
		}
	}

	// Only ask providers whose breakers could expire. Listing providers can
	// read persisted config; do not make an ordinary tick wait on an unrelated
	// catalog, or hold the monitor lock across those reads.
	type candidate struct {
		key           string
		providerType  InstanceType
		breaker       *circuitBreaker
		lastOutcomeAt time.Time
	}
	var candidates []candidate
	var providerTypes map[InstanceType]struct{}
	for key, breaker := range m.circuitBreakers {
		if breaker == nil {
			continue
		}
		// A closed breaker often stays in the same state indefinitely while
		// polls keep reporting. Its transition time alone does not make this
		// tracking entry idle, and asking about membership may read disk on
		// the monitor's main loop.
		lastOutcomeAt := m.lastOutcome[key].recordedAt
		if !lastOutcomeAt.Before(cutoff) {
			continue
		}
		_, _, _, _, lastTransition := breaker.stateDetails()
		if lastTransition.Before(cutoff) {
			providerType, _, found := strings.Cut(key, "::")
			candidates = append(candidates, candidate{key, InstanceType(providerType), breaker, lastOutcomeAt})
			if found {
				if providerTypes == nil {
					providerTypes = make(map[InstanceType]struct{})
				}
				providerTypes[InstanceType(providerType)] = struct{}{}
			}
		}
	}
	m.mu.Unlock()

	if len(candidates) > 0 {
		activeKeys, unreadable := m.activeSchedulerKeysForProviders(providerTypes)
		m.mu.Lock()
		for _, candidate := range candidates {
			key := candidate.key
			if _, unknown := unreadable[candidate.providerType]; unknown {
				continue
			}
			if _, active := activeKeys[key]; active || m.circuitBreakers[key] != candidate.breaker ||
				!m.lastOutcome[key].recordedAt.Equal(candidate.lastOutcomeAt) {
				continue
			}
			// A worker may have advanced or replaced this breaker while
			// we were outside the lock to read provider membership.
			_, _, _, _, lastTransition := candidate.breaker.stateDetails()
			if lastTransition.Before(cutoff) {
				delete(m.circuitBreakers, key)
				delete(m.failureCounts, key)
				delete(m.lastOutcome, key)
				cleaned++
			}
		}
		m.mu.Unlock()
	}

	if cleaned > 0 {
		log.Debug().
			Int("entriesCleaned", cleaned).
			Msg("Cleaned stale entries from monitor tracking maps")
	}
}

// cleanupDiagnosticSnapshots removes stale diagnostic snapshots.
// Snapshots older than 1 hour are removed to prevent unbounded growth
// when nodes/VMs are deleted or reconfigured.
func (m *Monitor) cleanupDiagnosticSnapshots(now time.Time) {
	const maxAge = 1 * time.Hour
	debug := cacheExpiryDebugEnabled()
	var expiredNodes, expiredGuests []cacheExpiryLog

	m.diagMu.Lock()

	for key, snapshot := range m.nodeSnapshots {
		if now.Sub(snapshot.RetrievedAt) > maxAge {
			delete(m.nodeSnapshots, key)
			if debug {
				expiredNodes = append(expiredNodes, cacheExpiryLog{key, snapshot.RetrievedAt})
			}
		}
	}

	for key, snapshot := range m.guestSnapshots {
		if now.Sub(snapshot.RetrievedAt) > maxAge {
			delete(m.guestSnapshots, key)
			if debug {
				expiredGuests = append(expiredGuests, cacheExpiryLog{key, snapshot.RetrievedAt})
			}
		}
	}
	m.diagMu.Unlock()

	logCacheExpiries(expiredNodes, "key", "retrievedAt", "Cleaned up stale node snapshot")
	logCacheExpiries(expiredGuests, "key", "retrievedAt", "Cleaned up stale guest snapshot")
}

// cleanupRRDCache removes stale RRD memory cache entries.
// Entries older than their short-lived TTL windows are removed to prevent
// unbounded growth when nodes or guests disappear from the poll set.
func (m *Monitor) cleanupRRDCache(now time.Time) {
	const maxAge = 2 * nodeRRDCacheTTL // 1 minute
	debug := cacheExpiryDebugEnabled()
	var expiredNodes []cacheExpiryLog

	m.rrdCacheMu.Lock()

	for key, entry := range m.nodeRRDMemCache {
		if now.Sub(entry.fetchedAt) > maxAge {
			delete(m.nodeRRDMemCache, key)
			if debug {
				expiredNodes = append(expiredNodes, cacheExpiryLog{key, entry.fetchedAt})
			}
		}
	}

	for key, entry := range m.vmAgentMemCache {
		entryMaxAge := vmAgentMemCleanupMaxAge
		if entry.permissionDenied && vmAgentMemPermissionDeniedTTL > entryMaxAge {
			entryMaxAge = vmAgentMemPermissionDeniedTTL
		}
		if now.Sub(entry.fetchedAt) > entryMaxAge {
			delete(m.vmAgentMemCache, key)
		}
	}

	for key, entry := range m.vmFSInfoCache {
		if now.Sub(entry.fetchedAt) > vmAgentMemCleanupMaxAge {
			delete(m.vmFSInfoCache, key)
		}
	}
	m.rrdCacheMu.Unlock()

	logCacheExpiries(expiredNodes, "node", "fetchedAt", "Cleaned up stale RRD cache entry")
}

// cleanupMetricsHistory removes stale entries from the metrics history.
// This prevents unbounded memory growth when containers/VMs are deleted.
func (m *Monitor) cleanupMetricsHistory() {
	m.reportedSeries.prune(time.Now())
	if m.metricsHistory != nil {
		m.metricsHistory.Cleanup()
	}
}

// cleanupRateTracker removes stale entries from the rate tracker.
// Entries older than 24 hours are removed to prevent unbounded memory growth.
func (m *Monitor) cleanupRateTracker(now time.Time) {
	const staleThreshold = 24 * time.Hour
	cutoff := now.Add(-staleThreshold)

	if m.rateTracker != nil {
		if removed := m.rateTracker.Cleanup(cutoff); removed > 0 {
			log.Debug().
				Int("entriesRemoved", removed).
				Msg("Cleaned up stale rate tracker entries")
		}
	}
}

var dockerAgentReportLease = models.AgentReportLease{
	MinimumWindow:   dockerMinimumHealthWindow,
	MaximumWindow:   dockerMaximumHealthWindow,
	GraceMultiplier: dockerOfflineGraceMultiplier,
}

func dockerAgentHealthWindow(interval int) time.Duration {
	return dockerAgentReportLease.Window(interval)
}

// evaluateDockerAgents updates health for Docker hosts based on last report time.
func (m *Monitor) evaluateDockerAgents(now time.Time) {
	hosts := m.state.DockerAgentLiveness(now, dockerAgentReportLease)
	m.holdAlertsOfUnreportedDockerHosts(hosts, now)
	for _, host := range hosts {
		healthy := host.Expired == nil
		key := dockerConnectionPrefix + host.ID
		m.state.SetConnectionHealth(key, healthy)
		if healthy {
			m.state.SetDockerHostStatus(host.ID, "online")
			if m.alertManager != nil {
				// The online transition clears connectivity by host ID.
				m.alertManager.HandleDockerHostOnline(models.DockerHost{ID: host.ID, Status: "online"})
			}
		} else {
			m.state.SetDockerHostStatus(host.ID, "offline")
			if m.alertManager != nil {
				hostCopy := *host.Expired
				hostCopy.Status = "offline"
				if dockerHostAwaitingHandover(hostCopy, m.state.GetDockerHosts(), now) {
					m.alertManager.HandleDockerHostAwaited(hostCopy)
					continue
				}
				m.alertManager.HandleDockerHostOffline(hostCopy)
			}
		}
	}
}

// unreportedDockerHostRetention is how long after its last report Pulse still
// waits for a Docker host it no longer lists.
const unreportedDockerHostRetention = 30 * 24 * time.Hour

// holdAlertsOfUnreportedDockerHosts keeps the open alerts of Docker hosts that
// have not reported since Pulse started. Nothing has checked them, but the host
// being silent is no reason to close them.
func (m *Monitor) holdAlertsOfUnreportedDockerHosts(reported []models.DockerAgentLiveness, now time.Time) {
	if m.alertManager == nil || mock.IsMockEnabled() || !m.alertManager.HasDockerAlertCleanupCandidates() {
		return
	}
	known := make(map[string]struct{}, len(reported))
	for _, host := range reported {
		known[host.ID] = struct{}{}
	}
	silent := m.alertManager.OrphanedDockerAlertHosts(known)
	if len(silent) == 0 {
		return
	}
	reporting := m.state.GetDockerHosts()
	for _, host := range silent {
		if m.dockerHostWasRemoved(host.ID) || m.dockerReportOrderStore == nil {
			continue
		}
		// Pulse looks inside Proxmox containers itself, so one it no longer finds
		// is not silent. A machine nobody can remove is not awaited forever.
		last, known := m.dockerReportOrderStore.Get(host.ID)
		if !known || unifiedresources.IsProxmoxLXCDockerHostID(host.ID) || now.Sub(last.LastReceivedAt) > unreportedDockerHostRetention {
			continue
		}
		// A reinstalled machine reports under a new ID. Its old alerts age out.
		if slices.ContainsFunc(reporting, func(other models.DockerHost) bool {
			return unifiedresources.HostnamesEquivalent(other.Hostname, host.Hostname)
		}) {
			continue
		}
		m.alertManager.HoldSilentDockerHostAlerts(host)
	}
}

var hostAgentReportLease = models.AgentReportLease{
	MinimumWindow:   hostMinimumHealthWindow,
	MaximumWindow:   hostMaximumHealthWindow,
	GraceMultiplier: hostOfflineGraceMultiplier,
}

func hostAgentHealthWindow(interval int) time.Duration {
	return hostAgentReportLease.Window(interval)
}

// evaluateHostAgents updates health for host agents based on last report time.
func (m *Monitor) evaluateHostAgents(now time.Time) {
	hosts := m.state.HostAgentLiveness(now, hostAgentReportLease)
	// Only an offline host that names a linked node asks which node it is
	// linked to, and only for the node's identity, so the nodes are listed when
	// the first one does, from the structure view: this runs on every monitor
	// tick, and in mock mode a listing of the data-version view rebuilds the
	// whole estate after each metric tick.
	nodes := sync.OnceValue(m.structureNodes)
	offlineCorrelation := func(host models.Host) *alerts.AlertCorrelation {
		return sharedSystemAlertCorrelationForHostLazy(host, nodes)
	}
	liveHostIDs := make(map[string]struct{}, len(hosts))
	resourceRefreshNeeded := false
	for _, host := range hosts {
		liveHostIDs[host.ID] = struct{}{}
		healthy := host.Expired == nil
		key := hostConnectionPrefix + host.ID
		m.state.SetConnectionHealth(key, healthy)

		if healthy {
			// Log status transition from offline to online
			if host.Status == "offline" {
				log.Debug().
					Str("hostID", host.ID).
					Str("hostname", host.Hostname).
					Dur("age", now.Sub(host.LastSeen)).
					Dur("window", hostAgentHealthWindow(host.IntervalSeconds)).
					Msg("Host agent back online")
			}
			if host.Status != "online" {
				m.state.SetHostStatus(host.ID, "online")
				resourceRefreshNeeded = true
			}
			if m.alertManager != nil {
				// The online transition clears connectivity by host ID.
				m.alertManager.HandleHostOnline(models.Host{ID: host.ID, Status: "online"})
			}
		} else {
			hostCopy := *host.Expired
			// Log status transition from online to offline with diagnostic info
			if host.Status == "online" || host.Status == "" {
				log.Debug().
					Str("hostID", host.ID).
					Str("hostname", host.Hostname).
					Time("lastSeen", host.LastSeen).
					Dur("age", now.Sub(host.LastSeen)).
					Dur("window", hostAgentHealthWindow(host.IntervalSeconds)).
					Int("intervalSeconds", host.IntervalSeconds).
					Bool("lastSeenZero", host.LastSeen.IsZero()).
					Msg("Host agent appears offline")
			}
			if expiredHost, changed := m.state.ExpireHostTelemetry(host.ID, host.LastSeen); expiredHost.ID != "" {
				hostCopy = expiredHost
				resourceRefreshNeeded = resourceRefreshNeeded || changed
			} else {
				hostCopy.Status = "offline"
			}
			if m.alertManager != nil {
				m.alertManager.HandleHostOfflineWithCorrelation(
					hostCopy,
					offlineCorrelation(hostCopy),
				)
			}
		}
	}

	// Active alerts survive process restarts, while the live host snapshot does
	// not. Continuity entries provide the durable receipt timestamp needed to
	// expire those alerts after the same reporting lease, even if the agent
	// never reconnects.
	for _, entry := range m.hostContinuityEntriesForAlerts() {
		if _, live := liveHostIDs[entry.HostID]; live {
			continue
		}
		window := hostAgentHealthWindow(entry.IntervalSeconds)
		healthy := !entry.LastSeen.IsZero() && now.Sub(entry.LastSeen) <= window
		m.state.SetConnectionHealth(hostConnectionPrefix+entry.HostID, healthy)
		// The silence may be Pulse's own: it was not running to hear a report.
		if healthy || now.Sub(m.startTime) <= window {
			continue
		}
		host := hostFromContinuityEntry(entry)
		host.Status = "offline"
		if m.alertManager != nil {
			m.alertManager.HandleHostOfflineWithCorrelation(
				host,
				offlineCorrelation(host),
			)
		}
	}

	if resourceRefreshNeeded {
		m.refreshUnifiedResourceStoreAfterAgentStateChange()
	}
}

// sharedSystemAlertCorrelationForHostLazy is sharedSystemAlertCorrelationForHost
// for a caller that lists the nodes only when the host names a linked node.
func sharedSystemAlertCorrelationForHostLazy(host models.Host, nodes func() []models.Node) *alerts.AlertCorrelation {
	if strings.TrimSpace(host.LinkedNodeID) == "" || strings.TrimSpace(host.ID) == "" {
		return nil
	}
	return sharedSystemAlertCorrelationForHost(host, nodes())
}

func sharedSystemAlertCorrelationForHost(host models.Host, nodes []models.Node) *alerts.AlertCorrelation {
	linkedNodeID := strings.TrimSpace(host.LinkedNodeID)
	hostID := strings.TrimSpace(host.ID)
	if linkedNodeID == "" || hostID == "" {
		return nil
	}

	correlationKey := ""
	for _, node := range nodes {
		if strings.TrimSpace(node.ID) != linkedNodeID || strings.TrimSpace(node.LinkedAgentID) != hostID {
			continue
		}
		instance := strings.TrimSpace(node.Instance)
		if instance == "" {
			return nil
		}
		candidate := "pve:" + instance
		if correlationKey != "" && correlationKey != candidate {
			return nil
		}
		correlationKey = candidate
	}

	return alerts.NewSharedSystemAlertCorrelation(
		correlationKey,
		alerts.AlertCorrelationRoleSupporting,
		"verified-proxmox-node-agent-link",
	)
}

// Called with the lifecycle write lock and state lock held. No report or
// provider refresh can interleave the journal commit and visible link change.
func (m *Monitor) persistNodeLinkIntents(hosts []models.Host) error {
	if m.hostContinuityStore == nil {
		return fmt.Errorf("host continuity storage unavailable")
	}
	entries := make([]config.HostContinuityEntry, 0, len(hosts))
	for _, h := range hosts {
		entries = append(entries, config.HostContinuityEntry{
			HostID: h.ID, Hostname: h.Hostname, MachineID: h.MachineID,
			TokenID: h.TokenID, LastSeen: h.LastSeen, LinkedNodeID: h.LinkedNodeID,
			NodeLinkSource: h.NodeLinkSource,
		})
	}
	return m.hostContinuityStore.SetNodeLinkIntents(entries)
}

// dockerHealthProbeFromReport keeps a reported probe only for a container the
// same report calls unhealthy, and only in the closed vocabulary: the reason
// is shown to operators and given to Patrol, so nothing an agent sends may
// arrive there as free text.
func dockerHealthProbeFromReport(health string, probe *agentsdocker.ContainerHealthProbe) *models.DockerContainerHealthProbe {
	if probe == nil || !strings.EqualFold(strings.TrimSpace(health), "unhealthy") {
		return nil
	}
	out := &models.DockerContainerHealthProbe{
		Reason:        agentsdocker.NormalizeHealthProbeReason(probe.Reason),
		ExitCode:      probe.ExitCode,
		FailingStreak: probe.FailingStreak,
	}
	if out.ExitCode < -1 || out.ExitCode > 255 {
		out.ExitCode = -1
	}
	if out.FailingStreak < 0 {
		out.FailingStreak = 0
	}
	if out.Reason == agentsdocker.HealthProbeReasonHTTPStatus && probe.HTTPStatus >= 400 && probe.HTTPStatus <= 599 {
		out.HTTPStatus = probe.HTTPStatus
	}
	return out
}

// dockerContainerStateFromReport returns the container's state in Docker's
// words. Podman's Docker API says "stopped" for a container that has ended but
// was not cleaned up, and gives it an "Exited (code)" status and an exit code
// like any other.
func dockerContainerStateFromReport(state string) string {
	if strings.EqualFold(strings.TrimSpace(state), "stopped") {
		return "exited"
	}
	return truncateReportedUTF8(state, maxReportedDockerTextBytes)
}

var dockerExitedStatus = regexp.MustCompile(`^Exited \((\d+)\)`)

// applyDockerListStatus fills in the exit code and health of a container that
// was listed but not inspected. There, Docker gives them only in the status
// line: "Exited (137) 4 minutes ago", "Up 2 hours (unhealthy)".
func applyDockerListStatus(container *models.DockerContainer) {
	status := strings.TrimSpace(container.Status)
	switch strings.ToLower(strings.TrimSpace(container.State)) {
	case "exited":
		if match := dockerExitedStatus.FindStringSubmatch(status); match != nil && container.ExitCode == 0 {
			container.ExitCode, _ = strconv.Atoi(match[1])
		}
	case "running":
		if strings.TrimSpace(container.Health) != "" {
			return
		}
		switch {
		case strings.HasSuffix(status, "(unhealthy)"):
			container.Health = "unhealthy"
		case strings.HasSuffix(status, "(healthy)"):
			container.Health = "healthy"
		case strings.HasSuffix(status, "(health: starting)"):
			container.Health = "starting"
		}
	}
}

func dockerPodmanFromReport(podman *agentsdocker.PodmanContainer) *models.DockerPodmanContainer {
	if podman == nil {
		return nil
	}
	text := func(value string) string { return truncateReportedUTF8(value, maxReportedDockerTextBytes) }
	return &models.DockerPodmanContainer{
		PodName:           text(podman.PodName),
		PodID:             text(podman.PodID),
		Infra:             podman.Infra,
		ComposeProject:    text(podman.ComposeProject),
		ComposeService:    text(podman.ComposeService),
		ComposeWorkdir:    text(podman.ComposeWorkdir),
		ComposeConfigHash: text(podman.ComposeConfig),
		AutoUpdatePolicy:  text(podman.AutoUpdatePolicy),
		AutoUpdateRestart: text(podman.AutoUpdateRestart),
		UserNamespace:     text(podman.UserNS),
	}
}

// dockerFailureLogFromReport keeps a reported failure log only in the shape
// the agent is supposed to send, and does not trust the agent to have shaped
// it: the reason has to be one of the closed set, and the lines are masked and
// bounded again here. A modified or older agent then cannot store more text,
// or less masked text, than a current one. The capture time is held to the
// server's clock, so a wrong clock on the host cannot date it in the future.
func dockerFailureLogFromReport(log *agentsdocker.ContainerFailureLog, receivedAt time.Time) *models.DockerContainerFailureLog {
	if log == nil || !agentsdocker.ValidFailureLogReason(log.Reason) {
		return nil
	}
	// Cleaned before it is masked, as on the host: a secret split by a
	// control character matches no rule until the character is gone.
	masked, redactions := secretredact.Text(agentsdocker.CleanFailureLogText(strings.Join(log.Lines, "\n")))
	lines, truncated := agentsdocker.BoundFailureLogLines(strings.Split(masked, "\n"))
	if len(lines) == 0 {
		return nil
	}
	capturedAt := log.CapturedAt.UTC()
	if capturedAt.IsZero() || capturedAt.After(receivedAt) {
		capturedAt = receivedAt.UTC()
	}
	reported := log.Redactions
	if reported < 0 {
		reported = 0
	}
	return &models.DockerContainerFailureLog{
		Reason:     log.Reason,
		Lines:      lines,
		Truncated:  log.Truncated || truncated,
		Redactions: reported + redactions,
		CapturedAt: capturedAt,
	}
}
