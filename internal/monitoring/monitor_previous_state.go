package monitoring

import (
	"net"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

type previousGuestContext struct {
	// The ordered slices own each poll-local row. The read-only indexes
	// point into those rows so lookups and outage carry don't store a
	// separate copy of every guest.
	vms                []models.VM
	vmsByID            map[string]*models.VM
	containers         []models.Container
	containersByID     map[string]*models.Container
	containerOCIByVMID map[int]bool
	hostAgentsByVMID   map[string]models.Host
}

func (m *Monitor) previousGuestContextForInstance(instanceName string) previousGuestContext {
	readState := m.currentModeReadState()
	var vmViews []*unifiedresources.VMView
	var containerViews []*unifiedresources.ContainerView
	if readState != nil {
		vmViews = readState.VMs()
		containerViews = readState.Containers()
	}

	// The views span every connection, but only this connection's rows
	// belong in the carry-over. Count the matching views before allocating
	// the slices so their backing arrays stay fixed while building the indexes.
	vmCount, containerCount := 0, 0
	for _, vm := range vmViews {
		if vm != nil && vm.Instance() == instanceName {
			vmCount++
		}
	}
	for _, ct := range containerViews {
		if ct != nil && ct.Instance() == instanceName {
			containerCount++
		}
	}
	ctx := previousGuestContext{
		vms:                make([]models.VM, 0, vmCount),
		vmsByID:            make(map[string]*models.VM, vmCount),
		containers:         make([]models.Container, 0, containerCount),
		containersByID:     make(map[string]*models.Container, containerCount),
		containerOCIByVMID: make(map[int]bool),
		hostAgentsByVMID:   make(map[string]models.Host),
	}
	if readState == nil {
		return ctx
	}

	for _, vm := range vmViews {
		if vm == nil || vm.Instance() != instanceName {
			continue
		}
		ctx.vms = append(ctx.vms, previousVMFromView(vm))
		row := &ctx.vms[len(ctx.vms)-1]
		if reconcileGuestInventory {
			row.GuestUID, row.GuestRTime = vm.GuestUID(), vm.GuestRTime()
		}
		if guestID := row.ID; guestID != "" {
			ctx.vmsByID[guestID] = row
			agent := models.Host{LinkedVMID: guestID, Status: "online"}
			memory, hasMemory := vm.LinkedAgentMemory()
			agent.Memory = memory
			disks, observedAt, hasDisks := vm.LinkedAgentDisks()
			agent.Disks, agent.LastSeen = guestDisksFromReadStateView(disks), observedAt
			if read, write, at, known := vm.LinkedAgentDiskIORates(); known {
				agent.DiskReadRate, agent.DiskWriteRate, agent.DiskIORatesKnown = read, write, true
				agent.LastSeen = at
			}
			if hasMemory || hasDisks {
				if agent.LastSeen.IsZero() && !memory.Observation.ObservedAt.IsZero() {
					agent.LastSeen = memory.Observation.ObservedAt
				}
				ctx.hostAgentsByVMID[guestID] = agent
			}
		}
	}

	for _, ct := range containerViews {
		if ct == nil || ct.Instance() != instanceName {
			continue
		}
		ctx.containers = append(ctx.containers, previousContainerFromView(ct))
		row := &ctx.containers[len(ctx.containers)-1]
		if reconcileGuestInventory {
			row.GuestUID, row.GuestRTime = ct.GuestUID(), ct.GuestRTime()
		}
		if guestID := row.ID; guestID != "" {
			ctx.containersByID[guestID] = row
			agent := models.Host{LinkedContainerID: guestID, Status: "online"}
			memory, hasMemory := ct.LinkedAgentMemory()
			agent.Memory = memory
			disks, observedAt, hasDisks := ct.LinkedAgentDisks()
			agent.Disks, agent.LastSeen = guestDisksFromReadStateView(disks), observedAt
			if hasMemory || hasDisks {
				if agent.LastSeen.IsZero() && !memory.Observation.ObservedAt.IsZero() {
					agent.LastSeen = memory.Observation.ObservedAt
				}
				ctx.hostAgentsByVMID[guestID] = agent
			}
		}
		if row.VMID > 0 && (strings.EqualFold(strings.TrimSpace(row.Type), "oci") || row.IsOCI) {
			ctx.containerOCIByVMID[row.VMID] = true
		}
	}

	now := time.Now()
	for _, host := range readState.Hosts() {
		// Only a guest-linked host whose agent is online can contribute here.
		// Check the view before projecting it: projection clones the complete
		// disk inventory, twice, even for unrelated hosts we would discard.
		if host == nil || (host.LinkedVMID() == "" && host.LinkedContainerID() == "") {
			continue
		}
		if status, _ := hostAgentLivenessFromReadStateView(host, now); status != "online" {
			continue
		}
		modelHost := previousHostFromView(host)
		if modelHost.LinkedVMID != "" {
			ctx.hostAgentsByVMID[modelHost.LinkedVMID] = modelHost
		}
		if modelHost.LinkedContainerID != "" {
			ctx.hostAgentsByVMID[modelHost.LinkedContainerID] = modelHost
		}
	}

	m.attachUnlinkedTrueNASVMMemory(readState, vmViews, containerViews, &ctx)

	return ctx
}

type pairExclusionChecker interface {
	IsPairExcluded(a, b string) bool
}

func (m *Monitor) trueNASConfiguredHosts() map[string]string {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	orgID := normalizeTrueNASOrgID(m.orgID)
	poller, _ := m.supplementalProviders[unifiedresources.SourceTrueNAS].(*TrueNASPoller)
	m.mu.RUnlock()
	if poller == nil {
		return nil
	}
	return poller.ConfiguredHostsForOrg(orgID)
}

func trueNASMatchHostnames(hostname, configuredHost string) []string {
	var names []string
	if trimmed := strings.TrimSpace(hostname); trimmed != "" {
		names = append(names, trimmed)
	}
	if extracted := strings.TrimSpace(extractHostname(configuredHost)); extracted != "" && net.ParseIP(extracted) == nil {
		duplicate := false
		for _, existing := range names {
			if unifiedresources.HostnamesEquivalent(existing, extracted) {
				duplicate = true
				break
			}
		}
		if !duplicate {
			names = append(names, extracted)
		}
	}
	return names
}

func collectTrueNASHostIPs(configuredHost string, network []unifiedresources.NetworkInterface) map[string]struct{} {
	ips := collectNodeNetworkIPs(network)
	if extracted := strings.TrimSpace(extractHostname(configuredHost)); extracted != "" {
		if normalized := models.NodeLinkAddress(extracted); normalized != "" {
			ips[normalized] = struct{}{}
		}
	}
	return ips
}

func trueNASMatchesAnyHostname(names []string, target string) bool {
	if strings.TrimSpace(target) == "" {
		return false
	}
	for _, name := range names {
		if unifiedresources.HostnamesEquivalent(name, target) {
			return true
		}
	}
	return false
}

// attachUnlinkedTrueNASVMMemory lets an API-only TrueNAS system (no Pulse Agent
// installed and not manually folded) supply ARC-aware memory to its Proxmox VM
// without merging canonical identities or breaking DR-clone separation (#1573,
// #1575, #4340). Any ambiguity, IP contradiction, node collision, operator
// exclusion, or multi-system contention fails closed; an installed Pulse Agent
// or explicit manual link always takes precedence.
func (m *Monitor) attachUnlinkedTrueNASVMMemory(
	readState unifiedresources.ReadState,
	vmViews []*unifiedresources.VMView,
	containerViews []*unifiedresources.ContainerView,
	ctx *previousGuestContext,
) {
	if readState == nil || ctx == nil || len(ctx.vmsByID) == 0 {
		return
	}

	// Fast path: allocate nothing unless an unlinked API-only TrueNAS system
	// exists in readState and this Proxmox instance has a VM without a linked
	// agent/manual-link entry.
	var trueNASHosts []*unifiedresources.HostView
	for _, host := range readState.Hosts() {
		if host == nil || host.LinkedVMID() != "" || host.LinkedContainerID() != "" {
			continue
		}
		if host.IntegrationSource() != string(unifiedresources.SourceTrueNAS) {
			continue
		}
		trueNASHosts = append(trueNASHosts, host)
	}
	if len(trueNASHosts) == 0 {
		return
	}

	hasUnlinkedVM := false
	for guestID := range ctx.vmsByID {
		if _, linked := ctx.hostAgentsByVMID[guestID]; !linked {
			hasUnlinkedVM = true
			break
		}
	}
	if !hasUnlinkedVM {
		return
	}

	configuredHosts := m.trueNASConfiguredHosts()
	exclusions, _ := readState.(pairExclusionChecker)
	nodes := readState.Nodes()
	nodeIPOwnerCounts := make(map[string]int)
	for _, node := range nodes {
		if node == nil {
			continue
		}
		for ip := range collectNodeNetworkIPs(node.NetworkInterfaces()) {
			nodeIPOwnerCounts[ip]++
		}
	}

	type trueNASGuestCandidate struct {
		canonicalID string
		guestID     string
		name        string
		isContainer bool
		guest       guestNamedLikeAgent
	}
	allCandidates := make([]trueNASGuestCandidate, 0, len(vmViews)+len(containerViews))
	allGuestAgents := make([]guestNamedLikeAgent, 0, len(vmViews)+len(containerViews))
	candidateByGuestID := make(map[string]trueNASGuestCandidate, len(vmViews)+len(containerViews))
	for _, vm := range vmViews {
		if vm == nil {
			continue
		}
		guestID := makeGuestID(vm.Instance(), vm.Node(), vm.VMID())
		if guestID == "" {
			continue
		}
		g := newGuestNamedLikeAgent(guestID, false, vm.NetworkInterfaces(), vm.IPAddresses())
		cand := trueNASGuestCandidate{
			canonicalID: vm.ID(),
			guestID:     guestID,
			name:        vm.Name(),
			isContainer: false,
			guest:       g,
		}
		allCandidates = append(allCandidates, cand)
		allGuestAgents = append(allGuestAgents, g)
		candidateByGuestID[guestID] = cand
	}
	for _, ct := range containerViews {
		if ct == nil {
			continue
		}
		guestID := makeGuestID(ct.Instance(), ct.Node(), ct.VMID())
		if guestID == "" {
			continue
		}
		g := newGuestNamedLikeAgent(guestID, true, ct.NetworkInterfaces(), ct.IPAddresses())
		cand := trueNASGuestCandidate{
			canonicalID: ct.ID(),
			guestID:     guestID,
			name:        ct.Name(),
			isContainer: true,
			guest:       g,
		}
		allCandidates = append(allCandidates, cand)
		allGuestAgents = append(allGuestAgents, g)
		candidateByGuestID[guestID] = cand
	}

	type matchedTrueNASHost struct {
		host      *unifiedresources.HostView
		memory    models.Memory
		hasMemory bool
	}
	matchedByVMID := make(map[string][]matchedTrueNASHost)

	for _, host := range trueNASHosts {
		memory, hasMemory := host.AgentMemory()
		if hasMemory && memory.Observation.Source != "truenas" {
			hasMemory = false
		}
		hostname := strings.TrimSpace(host.Hostname())
		if hostname == "" {
			hostname = strings.TrimSpace(host.Name())
		}
		configuredHost := configuredHosts[strings.TrimSpace(host.AgentID())]
		names := trueNASMatchHostnames(hostname, configuredHost)
		reportedIPs := collectTrueNASHostIPs(configuredHost, host.NetworkInterfaces())
		if len(names) == 0 && len(reportedIPs) == 0 {
			continue
		}

		matchesNode := false
		for _, node := range nodes {
			if node == nil {
				continue
			}
			if trueNASMatchesAnyHostname(names, node.NodeName()) ||
				(len(reportedIPs) > 0 && (endpointHostMatchesReportedHints(extractHostname(node.HostURL()), hostname, reportedIPs) ||
					uniqueNodeNetworkMatchesReportedHints(node.NetworkInterfaces(), reportedIPs, nodeIPOwnerCounts))) {
				matchesNode = true
				break
			}
		}
		if matchesNode {
			continue
		}

		var namedCandidates []trueNASGuestCandidate
		for _, cand := range allCandidates {
			if trueNASMatchesAnyHostname(names, cand.name) {
				namedCandidates = append(namedCandidates, cand)
			}
		}

		var chosen *trueNASGuestCandidate
		switch len(namedCandidates) {
		case 1:
			cand := namedCandidates[0]
			if len(reportedIPs) == 0 || !cand.guest.addressesContradict(reportedIPs) {
				chosen = &cand
			}
		case 0:
			if len(reportedIPs) > 0 {
				if proven := guestProvenByAddress(allGuestAgents, reportedIPs); proven != nil {
					if cand, ok := candidateByGuestID[proven.id]; ok {
						chosen = &cand
					}
				}
			}
		default:
			if len(reportedIPs) > 0 {
				guests := make([]guestNamedLikeAgent, len(namedCandidates))
				for i, cand := range namedCandidates {
					guests[i] = cand.guest
				}
				if proven := guestProvenByAddress(guests, reportedIPs); proven != nil {
					if cand, ok := candidateByGuestID[proven.id]; ok {
						chosen = &cand
					}
				}
			}
		}

		if chosen == nil || chosen.isContainer {
			continue
		}
		if exclusions != nil && exclusions.IsPairExcluded(host.ID(), chosen.canonicalID) {
			continue
		}
		matchedByVMID[chosen.guestID] = append(matchedByVMID[chosen.guestID], matchedTrueNASHost{
			host:      host,
			memory:    memory,
			hasMemory: hasMemory,
		})
	}

	for guestID, matches := range matchedByVMID {
		if len(matches) != 1 || !matches[0].hasMemory {
			continue
		}
		if _, inInstance := ctx.vmsByID[guestID]; !inInstance {
			continue
		}
		if _, alreadyLinked := ctx.hostAgentsByVMID[guestID]; alreadyLinked {
			continue
		}
		match := matches[0]
		ctx.hostAgentsByVMID[guestID] = models.Host{
			ID:         match.host.ID(),
			Hostname:   match.host.Hostname(),
			Status:     "online",
			LinkedVMID: guestID,
			LastSeen:   match.memory.Observation.ObservedAt,
			Memory:     match.memory,
		}
	}
}

func (m *Monitor) previousNodesForInstance(instanceName string) []models.Node {
	prevInstanceNodes := make([]models.Node, 0)

	readState := m.currentModeReadState()
	if readState == nil {
		return prevInstanceNodes
	}

	// The registry keeps no copy of the identity stamps pollPVENode derives
	// from configuration, so restore them the same way. Nodes preserved through
	// an instance outage are written back to state, and without these the
	// registry would derive a different canonical identity for them.
	instanceCfg := m.getInstanceConfig(instanceName)
	providerScoped := m.pveNodeUsesProviderScopedIdentity(instanceName, instanceCfg)
	for _, existingNode := range readState.Nodes() {
		if existingNode == nil || existingNode.Instance() != instanceName {
			continue
		}
		modelNode := previousNodeFromView(existingNode)
		modelNode.ProviderScopedIdentity = providerScoped
		modelNode.NativeNameAliases = config.PVEClusterNodeNativeAliases(instanceCfg, modelNode.Name)
		modelNode.TLSFingerprint = pveNodeTLSFingerprint(instanceCfg, modelNode.Name)
		prevInstanceNodes = append(prevInstanceNodes, modelNode)
	}
	return prevInstanceNodes
}

func previousVMFromView(vm *unifiedresources.VMView) models.VM {
	if vm == nil {
		return models.VM{}
	}
	instance := vm.Instance()
	node := vm.Node()
	vmid := vm.VMID()
	// Only Proxmox's own guest disk reading may be carried forward as last
	// known. A linked agent's disk that filled in stays the agent's, or the
	// carry would relabel it as Proxmox's and freeze it over the agent's.
	var disk models.Disk
	if !vm.DiskFromLinkedAgent() {
		disk = models.Disk{
			Used:  vm.DiskUsed(),
			Total: vm.DiskTotal(),
			Free:  max(0, vm.DiskTotal()-vm.DiskUsed()),
			Usage: vm.DiskPercent(),
		}
	}
	disks, interfaces := vm.ProxmoxPollInventory()
	return models.VM{
		ID:                 makeGuestID(instance, node, vmid),
		Instance:           instance,
		Node:               node,
		VMID:               vmid,
		Name:               vm.Name(),
		Type:               "qemu",
		Status:             vm.RuntimeStatus(),
		IPAddresses:        vm.IPAddresses(),
		OSName:             vm.OSName(),
		OSVersion:          vm.OSVersion(),
		AgentVersion:       vm.AgentVersion(),
		Lock:               vm.Lock(),
		Disk:               disk,
		NetworkInterfaces:  interfaces,
		Disks:              disks,
		DiskStatusReason:   vm.DiskStatusReason(),
		DiskObservation:    vm.DiskObservation(),
		GuestAgentEvidence: vm.GuestAgentEvidence(),
		LastSeen:           vm.LastSeen(),
	}
}

func previousContainerFromView(ct *unifiedresources.ContainerView) models.Container {
	if ct == nil {
		return models.Container{}
	}
	instance := ct.Instance()
	node := ct.Node()
	vmid := ct.VMID()
	disks, interfaces := ct.ProxmoxPollInventory()
	return models.Container{
		ID:                makeGuestID(instance, node, vmid),
		Instance:          instance,
		Node:              node,
		VMID:              vmid,
		Name:              ct.Name(),
		Status:            ct.RuntimeStatus(),
		Type:              ct.ContainerType(),
		IsOCI:             ct.IsOCI(),
		LastSeen:          ct.LastSeen(),
		IPAddresses:       ct.IPAddresses(),
		NetworkInterfaces: interfaces,
		OSName:            ct.OSName(),
		OSTemplate:        ct.OSTemplate(),
		HasDocker:         ct.HasDocker(),
		DockerCheckedAt:   ct.DockerCheckedAt(),
		Disks:             disks,
		Lock:              ct.Lock(),
		Memory: models.Memory{
			Used:  ct.MemoryUsed(),
			Total: ct.MemoryTotal(),
			Usage: ct.MemoryPercent(), // Both the view and the poller use percentage points.
		},
	}
}

func previousHostFromView(host *unifiedresources.HostView) models.Host {
	if host == nil {
		return models.Host{}
	}
	disks, _, _ := host.CurrentAgentDisks()
	observedAt := host.LastSeen()
	if status, ok := host.SourceStatus(unifiedresources.SourceAgent); ok {
		observedAt = status.LastSeen
	} else if status, ok := host.SourceStatus(unifiedresources.SourceTrueNAS); ok {
		observedAt = status.LastSeen
	}
	memory, hasMemory := host.AgentMemory()
	if !hasMemory {
		memory = models.Memory{}
	}
	return models.Host{
		ID:                host.ID(),
		Hostname:          host.Hostname(),
		Status:            string(host.Status()),
		LinkedVMID:        host.LinkedVMID(),
		LinkedContainerID: host.LinkedContainerID(),
		LastSeen:          observedAt,
		Disks:             guestDisksFromReadStateView(disks),
		Memory:            memory,
		DiskReadRate:      host.DiskReadRate(),
		DiskWriteRate:     host.DiskWriteRate(),
		DiskIORatesKnown:  host.DiskIORatesKnown(),
	}
}

func previousNodeFromView(node *unifiedresources.NodeView) models.Node {
	if node == nil {
		return models.Node{}
	}
	// The poller keys nodes by their Proxmox source ID (nodeLastOnline, the
	// temperature carry, state writes). The unified resource ID is a separate
	// registry key, so returning it would match nothing, and writing it back
	// during an outage would re-key the node on every failed poll.
	id := node.SourceID()
	if id == "" {
		id = node.ID()
	}
	return models.Node{
		ID:                id,
		NodeIdentity:      id,
		Name:              node.NodeName(),
		DisplayName:       node.Name(),
		Instance:          node.Instance(),
		Host:              node.HostURL(),
		GuestURL:          node.GuestURL(),
		Status:            string(node.Status()),
		Type:              "node",
		CPU:               proxmoxRatioFromPercent(node.CPUPercent()),
		CPUInfo:           node.CPUInfo(),
		Uptime:            node.Uptime(),
		IsClusterMember:   node.IsClusterMember(),
		ClusterName:       node.ClusterName(),
		ClusterID:         node.ClusterID(),
		HAMaintenance:     node.HAMaintenance(),
		HAState:           node.HAState(),
		LastSeen:          node.LastSeen(),
		LoadAverage:       node.LoadAverage(),
		PVEVersion:        node.PVEVersion(),
		KernelVersion:     node.KernelVersion(),
		NetworkInterfaces: hostNetworkInterfacesFromReadStateView(node.NetworkInterfaces()),
		Temperature:       node.TemperatureDetails(),
		LinkedAgentID:     node.LinkedAgentID(),
		Memory: models.Memory{
			Used:  node.MemoryUsed(),
			Total: node.MemoryTotal(),
			Usage: node.MemoryPercent(), // Both the view and the poller use percentage points.
		},
		Disk: models.Disk{
			Used:  node.DiskUsed(),
			Total: node.DiskTotal(),
			Free:  maxInt64(0, node.DiskTotal()-node.DiskUsed()),
			Usage: node.DiskPercent(),
		},
		TemperatureMonitoringEnabled: node.TemperatureMonitoringEnabled(),
		PendingUpdates:               node.PendingUpdates(),
		PendingUpdatesCheckedAt:      node.PendingUpdatesCheckedAt(),
		PendingUpdatesStatus:         node.PendingUpdatesStatus(),
		PendingUpdatesReason:         node.PendingUpdatesReason(),
	}
}
