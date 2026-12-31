package alerts

import (
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rs/zerolog/log"
)

// silentHostAgent is an agent that stopped reporting while linked to a Proxmox
// node or guest. Its open usage alerts stay open and Proxmox's own readings
// judge them, so the machine neither alerts twice for one problem nor keeps an
// alert Proxmox shows has passed.
type silentHostAgent struct {
	name     string
	linkedID string // Proxmox node or guest ID
	// Set by the node's poll: a disk poll names its node, not the node's ID.
	instance, node string
	// confirmed is false until the agent's reporting window has passed. After a
	// restart it may only not have reported yet.
	confirmed bool
}

// markHostAgentSilent records a linked agent whose reports stopped, and reports
// whether it was already recorded. Its next report forgets it.
func (m *Manager) markHostAgentSilent(host models.Host, confirmed bool) bool {
	linkedID := strings.TrimSpace(host.LinkedNodeID)
	if linkedID == "" {
		linkedID = strings.TrimSpace(host.LinkedVMID)
	}
	if linkedID == "" {
		linkedID = strings.TrimSpace(host.LinkedContainerID)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if linkedID == "" {
		delete(m.silentHostAgents, host.ID)
		return false
	}
	previous, known := m.silentHostAgents[host.ID]
	if known && previous.linkedID == linkedID {
		previous.confirmed = previous.confirmed || confirmed
		m.silentHostAgents[host.ID] = previous
		return true
	}
	m.silentHostAgents[host.ID] = silentHostAgent{name: hostDisplayName(host), linkedID: linkedID, confirmed: confirmed}
	return false
}

// ExpectSilentHostAgent notes, before the first poll after a restart, that a
// linked agent has not reported yet. A node's reading then does not open a
// second alert for a problem the agent already holds. Proxmox judges the
// agent's alerts only once its silence is confirmed.
func (m *Manager) ExpectSilentHostAgent(host models.Host) {
	m.mu.RLock()
	reported := m.hostAgentReportSeq[host.ID] > 0
	m.mu.RUnlock()
	if host.ID == "" || reported || m.markHostAgentSilent(host, false) {
		return
	}
	m.interruptHostUsageMetricRuns(host.ID)
	m.interruptHostDiskTemperatureRuns(host.ID)
}

// holdAlerts keeps the matching open alerts out of the cleanup of alerts
// nothing checks, for as long as this is called at least once a day.
func (m *Manager) holdAlerts(matches func(*Alert) bool) {
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, alert := range m.activeAlerts {
		if alert != nil && matches(alert) {
			alert.HeldAt = now
		}
	}
}

// holdAlert is holdAlerts for one alert.
func (m *Manager) holdAlert(alertID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if alert, ok := m.getActiveAlertNoLock(alertID); ok {
		alert.HeldAt = time.Now()
	}
}

// silentHostAgentUsageAlertNoLock returns a silent agent's open alert for one
// of its linked node's usage metrics. The node's disk is its root filesystem.
// Callers must hold m.mu.
func (m *Manager) silentHostAgentUsageAlertNoLock(agentID, metric string) *Alert {
	resourceID := hostResourceID(agentID)
	if metric == "disk" {
		resourceID, _ = hostDiskResourceID(models.Host{ID: agentID}, models.Disk{Mountpoint: "/"})
	}
	alert, _ := m.getActiveAlertNoLock(canonicalMetricStateID(resourceID, metric))
	return alert
}

// proxmoxUsage is what Proxmox itself reports about a node or guest. A nil or
// absent value is unknown.
type proxmoxUsage struct {
	resourceID, resourceType string
	cpu, memory              *float64
	memoryCountsCache        bool               // memory is only an upper limit
	disks                    map[string]float64 // by mountpoint
	stopped                  bool               // powered off, so it uses no CPU or memory
}

// judgeSilentHostAgentAlerts applies Proxmox's readings of a node or guest to
// the open usage alerts of the silent agents linked to it.
func (m *Manager) judgeSilentHostAgentAlerts(usage proxmoxUsage) {
	type judgement struct {
		alert     *Alert
		threshold *HysteresisThreshold
		value     *float64
	}
	var judgements []judgement
	m.mu.RLock()
	if !m.config.Enabled || len(m.silentHostAgents) == 0 {
		m.mu.RUnlock()
		return
	}
	allAgentsDisabled, _ := m.alertPolicyTypeSwitchesNoLock("agent")
	for agentID, agent := range m.silentHostAgents {
		if !agent.confirmed || agent.linkedID != usage.resourceID && !guestAlertBelongsToGuest(agent.linkedID, usage.resourceID) {
			continue
		}
		resourceID := hostResourceID(agentID)
		for _, alert := range m.activeAlerts {
			if alert == nil || (alert.ResourceID != resourceID && !strings.HasPrefix(alert.ResourceID, resourceID+"/disk:")) {
				continue
			}
			next := judgement{alert: alert.Clone()}
			thresholds := m.resolveHostAlertThresholdsNoLock(alert, alert.ResourceID)
			policyDisabled := allAgentsDisabled || thresholds.Disabled
			switch {
			case alert.Type == "cpu":
				next.threshold, next.value = thresholds.CPU, usage.cpu
			case alert.Type == "memory":
				next.threshold, next.value = thresholds.Memory, usage.memory
				if !policyDisabled && usage.memoryCountsCache && next.value != nil && next.threshold != nil && *next.value >= next.threshold.Trigger {
					continue
				}
			case alert.Type == "disk":
				next.threshold = thresholds.Disk
				if value, ok := usage.disks[metadataStringValue(alert.Metadata, "mountpoint")]; ok {
					next.value = &value
				}
			default:
				continue
			}
			if policyDisabled {
				next.threshold = nil
			}
			judgements = append(judgements, next)
		}
	}
	m.mu.RUnlock()

	for _, next := range judgements {
		if usage.stopped && next.alert.Type != "disk" {
			m.clearAlert(canonicalMetricStateID(next.alert.ResourceID, next.alert.Type))
			continue
		}
		m.judgeSilentHostAgentAlert(next.alert, next.threshold, next.value, usage.resourceID, usage.resourceType)
	}
}

// judgeSilentHostAgentAlert applies one Proxmox reading to a silent agent's
// alert. Its rolling average, if any, comes from the Proxmox resource's history,
// because the agent's own stopped with its reports.
func (m *Manager) judgeSilentHostAgentAlert(alert *Alert, threshold *HysteresisThreshold, value *float64, historyID, historyType string) {
	resourceType := "agent"
	if alert.Type == "disk" || alert.Type == "diskTemperature" {
		resourceType = hostDiskAlertResourceType
	}
	spec, err := buildCanonicalMetricSpec(alert.ResourceID, alert.ResourceName, unifiedresources.ResourceType(resourceType), alert.Type, threshold)
	if err != nil {
		log.Warn().Err(err).Str("resourceID", alert.ResourceID).Msg("Skipping invalid metric spec of a silent host agent")
		return
	}
	if spec.Disabled {
		m.releaseCanonicalMetricAlert(spec, alert.ResourceName, alert.Node, alert.Instance, resourceType, 0, nil)
		return
	}
	if value == nil {
		m.interruptMetricRun(spec)
		return
	}
	metadata := map[string]interface{}{}
	if current, ok := alert.Metadata["resourceType"]; ok {
		metadata["resourceType"] = current
	}
	m.checkMetricWithCanonicalSpec(spec, alert.ResourceName, alert.Node, alert.Instance, resourceType, *value, threshold, &metricOptions{
		Metadata:            metadata,
		HistoryResourceID:   historyID,
		HistoryResourceType: historyType,
	})
}

// judgeSilentHostAgentsOfNode is judgeSilentHostAgentAlerts for a node poll.
func (m *Manager) judgeSilentHostAgentsOfNode(node models.Node, offline bool) {
	m.mu.Lock()
	for agentID, agent := range m.silentHostAgents {
		if agent.linkedID == node.ID {
			agent.instance, agent.node = node.Instance, node.Name
			m.silentHostAgents[agentID] = agent
		}
	}
	m.mu.Unlock()

	usage := proxmoxUsage{resourceID: node.ID, resourceType: unifiedAlertType("node")}
	if !offline {
		if !node.CPUUnavailable {
			cpu := node.CPU * 100
			usage.cpu = &cpu
		}
		if node.Memory.HasKnownUsage() {
			usage.memory = &node.Memory.Usage
		}
		if percent, observed := unifiedresources.DiskUsagePercent(node.Disk); observed {
			usage.disks = map[string]float64{"/": percent}
		}
	}
	m.judgeSilentHostAgentAlerts(usage)
}

// judgeSilentHostAgentsOfGuest is judgeSilentHostAgentAlerts for a guest poll.
func (m *Manager) judgeSilentHostAgentsOfGuest(guest guestSnapshot) {
	usage := proxmoxUsage{resourceID: guest.ID, resourceType: unifiedAlertType(guest.resourceType()), stopped: guest.Status == "stopped"}
	if guest.Status == "running" {
		usage.cpu = &guest.CPUPercent
		if !guest.MemoryUnavailable {
			usage.memory, usage.memoryCountsCache = &guest.MemUsage, guest.MemoryCountsCache
		}
		if !guest.DiskUnavailable {
			usage.disks = make(map[string]float64, len(guest.Disks)+1)
			for _, disk := range guest.Disks {
				if disk.Total > 0 && disk.Usage >= 0 {
					usage.disks[strings.TrimSpace(disk.Mountpoint)] = disk.Usage
				}
			}
			// Without a list, a container's disk is its root filesystem.
			if len(guest.Disks) == 0 && guest.Kind == guestKindContainer && guest.DiskUsage > 0 {
				usage.disks["/"] = guest.DiskUsage
			}
		}
	}
	m.judgeSilentHostAgentAlerts(usage)
}

// judgeSilentHostAgentDiskTemperature applies a Proxmox disk's temperature to
// the open alert a silent agent holds for the same disk, and reports whether
// there is one.
func (m *Manager) judgeSilentHostAgentDiskTemperature(instance, node, device, resourceID string, celsius int) bool {
	var alert *Alert
	var threshold *HysteresisThreshold
	confirmed := false
	m.mu.RLock()
	allAgentsDisabled, _ := m.alertPolicyTypeSwitchesNoLock("agent")
	for agentID, agent := range m.silentHostAgents {
		if agent.instance != instance || agent.node != node {
			continue
		}
		tempResourceID := hostDiskTemperatureResourceID(agentID, device)
		if open, ok := m.getActiveAlertNoLock(canonicalMetricStateID(tempResourceID, proxmoxDiskTemperatureMetric)); ok {
			alert, confirmed = open.Clone(), agent.confirmed
			thresholds := m.resolveHostAlertThresholdsNoLock(open, tempResourceID)
			if !allAgentsDisabled && !thresholds.Disabled {
				threshold = thresholds.DiskTemperature
			}
			break
		}
	}
	m.mu.RUnlock()
	if alert == nil {
		return false
	}
	if !confirmed {
		return true
	}
	var value *float64
	if celsius > 0 {
		reading := float64(celsius)
		value = &reading
	}
	m.judgeSilentHostAgentAlert(alert, threshold, value, resourceID, proxmoxDiskResourceType)
	return true
}
