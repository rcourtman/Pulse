package monitoring

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/logging"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring/errors"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/diskinventory"
	"github.com/rcourtman/pulse-go-rewrite/pkg/fsfilters"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

func sortContent(content string) string {
	if content == "" {
		return ""
	}
	parts := strings.Split(content, ",")
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

func (m *Monitor) fetchContainerStatusSnapshot(
	ctx context.Context,
	client PVEClientInterface,
	instanceName, nodeName, containerName string,
	vmid int,
) *proxmox.Container {
	if client == nil {
		return nil
	}

	statusCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	statusResp, err := client.GetContainerStatus(statusCtx, nodeName, vmid)
	cancel()
	if err != nil {
		log.Debug().
			Err(err).
			Str("instance", instanceName).
			Str("node", nodeName).
			Str("container", containerName).
			Int("vmid", vmid).
			Msg("Container status metadata unavailable")
		return nil
	}

	return statusResp
}

func mergeContainerRuntimeCounters(current IOMetrics, status *proxmox.Container) IOMetrics {
	if status == nil {
		return current
	}

	currentPresence := current.Presence.Effective()
	statusPresence := status.IOCounters.Effective()
	// /cluster/resources and /status/current are sampled by different PVE
	// workers. In practice status/current can lag at zero while the cluster
	// listing already contains a newer LXC disk counter (#1613). Do not let a
	// lower disk value erase that evidence unless uptime proves the guest
	// restarted and began a new counter epoch. Equal values still take the
	// later receipt time so an idle interval is emitted as a valid zero.
	restarted := current.SourceUptime > 0 && status.Uptime > 0 && status.Uptime < current.SourceUptime
	if statusPresence.DiskRead &&
		(!currentPresence.DiskRead || status.DiskRead >= uint64(max(0, current.DiskRead)) || restarted) {
		current.DiskRead = int64(status.DiskRead)
		currentPresence.DiskRead = true
		current.ObservedAt.DiskRead = status.ObservedAt
	}
	if statusPresence.DiskWrite &&
		(!currentPresence.DiskWrite || status.DiskWrite >= uint64(max(0, current.DiskWrite)) || restarted) {
		current.DiskWrite = int64(status.DiskWrite)
		currentPresence.DiskWrite = true
		current.ObservedAt.DiskWrite = status.ObservedAt
	}
	if statusPresence.NetworkIn {
		current.NetworkIn = int64(status.NetIn)
		currentPresence.NetworkIn = true
		current.ObservedAt.NetworkIn = status.ObservedAt
	}
	if statusPresence.NetworkOut {
		current.NetworkOut = int64(status.NetOut)
		currentPresence.NetworkOut = true
		current.ObservedAt.NetworkOut = status.ObservedAt
	}
	current.Presence = currentPresence
	if !status.ObservedAt.IsZero() {
		current.Timestamp = status.ObservedAt
	}
	if status.Uptime > 0 {
		current.SourceUptime = status.Uptime
	}
	return current
}

func (m *Monitor) enrichContainerMetadata(ctx context.Context, client PVEClientInterface, instanceName, nodeName string, container *models.Container, prefetchedStatus ...*proxmox.Container) {
	if container == nil {
		return
	}

	ensureContainerRootDiskEntry(container)

	if client == nil {
		return
	}

	isRunning := container.Status == "running"

	var status *proxmox.Container
	if len(prefetchedStatus) > 0 {
		status = prefetchedStatus[0]
	}
	if isRunning && status == nil {
		status = m.fetchContainerStatusSnapshot(
			ctx,
			client,
			instanceName,
			nodeName,
			container.Name,
			container.VMID,
		)
	}

	rootDeviceHint := ""
	var mountMetadata map[string]containerMountMetadata
	addressSet := make(map[string]struct{})
	addressOrder := make([]string, 0, 4)

	addAddress := func(addr string) {
		addr = strings.TrimSpace(addr)
		if addr == "" {
			return
		}
		if _, exists := addressSet[addr]; exists {
			return
		}
		addressSet[addr] = struct{}{}
		addressOrder = append(addressOrder, addr)
	}

	if status != nil {
		for _, addr := range sanitizeGuestAddressStrings(status.IP) {
			addAddress(addr)
		}
		for _, addr := range sanitizeGuestAddressStrings(status.IP6) {
			addAddress(addr)
		}
		for _, addr := range parseContainerRawIPs(status.IPv4) {
			addAddress(addr)
		}
		for _, addr := range parseContainerRawIPs(status.IPv6) {
			addAddress(addr)
		}
	}

	networkIfaces := make([]models.GuestNetworkInterface, 0, 4)
	if status != nil {
		networkIfaces = make([]models.GuestNetworkInterface, 0, len(status.Network))
		for rawName, cfg := range status.Network {
			if cfg == (proxmox.ContainerNetworkConfig{}) {
				continue
			}

			iface := models.GuestNetworkInterface{}
			name := strings.TrimSpace(cfg.Name)
			if name == "" {
				name = strings.TrimSpace(rawName)
			}
			if name != "" {
				iface.Name = name
			}
			if mac := strings.TrimSpace(cfg.HWAddr); mac != "" {
				iface.MAC = mac
			}
			if bridge := strings.TrimSpace(cfg.Bridge); bridge != "" {
				iface.Bridge = bridge
				iface.VLAN = parseProxmoxVLANTag(cfg.Tag)
				iface.Firewall = parseProxmoxFlag(cfg.Firewall)
			}

			addrCandidates := make([]string, 0, 4)
			addrCandidates = append(addrCandidates, collectIPsFromInterface(cfg.IP)...)
			addrCandidates = append(addrCandidates, collectIPsFromInterface(cfg.IP6)...)
			addrCandidates = append(addrCandidates, collectIPsFromInterface(cfg.IPv4)...)
			addrCandidates = append(addrCandidates, collectIPsFromInterface(cfg.IPv6)...)

			if len(addrCandidates) > 0 {
				deduped := dedupeStringsPreserveOrder(addrCandidates)
				if len(deduped) > 0 {
					iface.Addresses = deduped
					for _, addr := range deduped {
						addAddress(addr)
					}
				}
			}

			if iface.Name != "" || iface.MAC != "" || len(iface.Addresses) > 0 {
				networkIfaces = append(networkIfaces, iface)
			}
		}
	}

	statusHasAddresses := len(addressOrder) > 0
	configLeavesAddressesOpen := false

	configCtx, cancelConfig := context.WithTimeout(ctx, 5*time.Second)
	configData, configErr := client.GetContainerConfig(configCtx, nodeName, container.VMID)
	cancelConfig()
	if configErr != nil {
		log.Debug().
			Err(configErr).
			Str("instance", instanceName).
			Str("node", nodeName).
			Str("container", container.Name).
			Int("vmid", container.VMID).
			Msg("Container config metadata unavailable")
	} else if len(configData) > 0 {
		mountMetadata = parseContainerMountMetadata(configData)
		if rootDeviceHint == "" {
			if meta, ok := mountMetadata["rootfs"]; ok && meta.Source != "" {
				rootDeviceHint = meta.Source
			}
		}
		if rootDeviceHint == "" {
			if hint := extractContainerRootDeviceFromConfig(configData); hint != "" {
				rootDeviceHint = hint
			}
		}
		configLeavesAddressesOpen = containerConfigLeavesAddressesOpen(configData)
		for _, detail := range parseContainerConfigNetworks(configData) {
			if len(detail.Addresses) > 0 {
				for _, addr := range detail.Addresses {
					addAddress(addr)
				}
			}
			mergeContainerNetworkInterface(&networkIfaces, detail)
		}
		// Extract OS type from container config
		if osName := extractContainerOSType(configData); osName != "" {
			container.OSName = osName
		}
		// Extract onboot (autostart) setting so the alert engine can
		// suppress powered-off alerts for guests not configured to autostart.
		if onBoot := parseProxmoxOnBoot(configData); onBoot != nil {
			container.OnBoot = onBoot
		}
		if accelerators := parseProxmoxLXCConfigAccelerators(configData); len(accelerators) > 0 {
			container.Accelerators = accelerators
		}
		// Detect OCI containers (Proxmox VE 9.1+)
		// Method 1: Check ostemplate for OCI registry patterns
		if osTemplate := extractContainerOSTemplate(configData); osTemplate != "" {
			container.OSTemplate = osTemplate
			if isOCITemplate(osTemplate) {
				container.IsOCI = true
				container.Type = "oci"
				log.Debug().
					Str("container", container.Name).
					Int("vmid", container.VMID).
					Str("osTemplate", osTemplate).
					Msg("Detected OCI container by template")
			}
		}
		// Method 2: Check config fields (entrypoint, ostype, cmode)
		// This is needed because Proxmox doesn't persist ostemplate after creation
		if !container.IsOCI && isOCIContainerByConfig(configData) {
			container.IsOCI = true
			container.Type = "oci"
			log.Debug().
				Str("container", container.Name).
				Int("vmid", container.VMID).
				Msg("Detected OCI container by config (entrypoint/ostype)")
		}
	}

	// A static address on one device says nothing about another that uses DHCP,
	// so the configuration only stands in for the live list when it is complete.
	if len(addressOrder) == 0 || (configLeavesAddressesOpen && !statusHasAddresses) {
		if isRunning {
			interfacesCtx, cancelInterfaces := context.WithTimeout(ctx, 5*time.Second)
			ifaceDetails, ifaceErr := client.GetContainerInterfaces(interfacesCtx, nodeName, container.VMID)
			cancelInterfaces()
			if ifaceErr != nil {
				log.Debug().
					Err(ifaceErr).
					Str("instance", instanceName).
					Str("node", nodeName).
					Str("container", container.Name).
					Int("vmid", container.VMID).
					Msg("Container interface metadata unavailable")
			} else if len(ifaceDetails) > 0 {
				for _, detail := range ifaceDetails {
					parsed := containerNetworkDetails{}
					parsed.Name = strings.TrimSpace(detail.Name)
					parsed.MAC = strings.ToUpper(strings.TrimSpace(detail.HWAddr))

					for _, addr := range detail.IPAddresses {
						stripped := strings.TrimSpace(addr.Address)
						if stripped == "" {
							continue
						}
						if slash := strings.Index(stripped, "/"); slash > 0 {
							stripped = stripped[:slash]
						}
						parsed.Addresses = append(parsed.Addresses, sanitizeGuestAddressStrings(stripped)...)
					}

					if len(parsed.Addresses) == 0 && strings.TrimSpace(detail.Inet) != "" {
						parts := strings.Fields(detail.Inet)
						for _, part := range parts {
							stripped := strings.TrimSpace(part)
							if stripped == "" {
								continue
							}
							if slash := strings.Index(stripped, "/"); slash > 0 {
								stripped = stripped[:slash]
							}
							parsed.Addresses = append(parsed.Addresses, sanitizeGuestAddressStrings(stripped)...)
						}
					}

					parsed.Addresses = dedupeStringsPreserveOrder(parsed.Addresses)

					if len(parsed.Addresses) > 0 {
						for _, addr := range parsed.Addresses {
							addAddress(addr)
						}
					}

					if parsed.Name != "" || parsed.MAC != "" || len(parsed.Addresses) > 0 {
						mergeContainerNetworkInterface(&networkIfaces, parsed)
					}
				}
			}
		}
	}

	if len(networkIfaces) > 1 {
		sort.SliceStable(networkIfaces, func(i, j int) bool {
			left := strings.TrimSpace(networkIfaces[i].Name)
			right := strings.TrimSpace(networkIfaces[j].Name)
			return left < right
		})
	}

	if len(addressOrder) > 0 {
		container.IPAddresses = guestIPAddressesByInterface(addressOrder, networkIfaces)
	}

	if len(networkIfaces) > 0 {
		container.NetworkInterfaces = networkIfaces
	}

	if disks := convertContainerDiskInfo(status, mountMetadata); len(disks) > 0 {
		if (status == nil || len(status.DiskInfo) == 0) && len(container.Disks) > 0 {
			// Only config-derived entries were discovered; keep the seeded
			// rootfs entry, which carries live aggregate usage.
			container.Disks = mergeContainerDisksPreservingExisting(container.Disks, disks)
		} else {
			container.Disks = disks
		}
	}

	ensureContainerRootDiskEntry(container)

	if rootDeviceHint != "" && len(container.Disks) > 0 {
		for i := range container.Disks {
			if container.Disks[i].Mountpoint == "/" && container.Disks[i].Device == "" {
				container.Disks[i].Device = rootDeviceHint
			}
		}
	}
}

// GetConnectionStatuses returns the current connection status for all nodes

func shouldTryPortlessFallback(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "connection refused") ||
		strings.Contains(msg, "connection reset") ||
		strings.Contains(msg, "no such host") ||
		strings.Contains(msg, "client.timeout exceeded") ||
		strings.Contains(msg, "i/o timeout") ||
		strings.Contains(msg, "context deadline exceeded") {
		return true
	}
	return false
}

// retryPVEPortFallback handles the case where a normalized :8006 host is unreachable
// because the actual endpoint is fronted by a reverse proxy on 443. If the initial
// GetNodes call fails with a connection error and the host has the default PVE port,
// retry without the default port to hit the proxy. On success, swap the client so
// subsequent polls reuse the working endpoint.
func (m *Monitor) retryPVEPortFallback(ctx context.Context, instanceName string, instanceCfg *config.PVEInstance, currentClient PVEClientInterface, cause error) ([]proxmox.Node, PVEClientInterface, error) {
	if instanceCfg == nil || strings.TrimSpace(instanceCfg.ProxyAgentID) != "" || !shouldTryPortlessFallback(cause) {
		return nil, currentClient, cause
	}

	fallbackHost := config.StripDefaultPort(instanceCfg.Host, config.DefaultPVEPort)
	if fallbackHost == "" || fallbackHost == instanceCfg.Host {
		return nil, currentClient, cause
	}

	// Preserve the saved endpoint pin polling enforces so a port fallback
	// cannot bypass cluster member or endpoint-override trust on port 443.
	discoveryCfg := monitorDiscoveryConfig(m)
	primaryPin, err := PVEEndpointFingerprint(*instanceCfg, instanceCfg.Host, discoveryCfg)
	if err != nil {
		return nil, currentClient, cause
	}
	fallbackPin, err := PVEEndpointFingerprint(*instanceCfg, fallbackHost, discoveryCfg)
	if err != nil {
		return nil, currentClient, cause
	}

	clientCfg := config.CreateProxmoxConfigWithHost(instanceCfg, fallbackHost, false)
	if fallbackPin != "" {
		clientCfg.Fingerprint = fallbackPin
	} else if primaryPin != "" {
		clientCfg.Fingerprint = primaryPin
	}
	if clientCfg.Timeout <= 0 {
		m.mu.RLock()
		if m.config != nil {
			clientCfg.Timeout = m.config.ConnectionTimeout
		}
		m.mu.RUnlock()
	}

	fallbackClient, err := newProxmoxClientFunc(ctx, clientCfg)
	if err != nil {
		return nil, currentClient, cause
	}

	fallbackNodes, err := fallbackClient.GetNodes(ctx)
	if err != nil {
		return nil, currentClient, cause
	}

	// Switch to the working host for the remainder of the poll (and future polls)
	primaryHost := instanceCfg.Host

	// Persist with an explicit port to avoid re-normalization back to :8006 on reloads.
	persistHost := fallbackHost
	if parsed, err := url.Parse(fallbackHost); err == nil && parsed.Host != "" && parsed.Port() == "" {
		port := "443"
		if strings.EqualFold(parsed.Scheme, "http") {
			port = "80"
		}
		parsed.Host = net.JoinHostPort(parsed.Hostname(), port)
		persistHost = parsed.Scheme + "://" + parsed.Host
	}

	// Settings may have moved the connection elsewhere since this poll began.
	useFallback := func(instances []config.PVEInstance) bool {
		for i := range instances {
			if instances[i].Name == instanceName {
				if instances[i].Host != primaryHost {
					return false
				}
				instances[i].Host = persistHost
				return true
			}
		}
		return false
	}

	m.pveGuestPublicationMu.Lock()
	m.mu.Lock()
	instanceCfg.Host = persistHost
	m.cancelPVEGuestPollLocked(instanceName)
	m.cancelPVEBackupPollLocked(instanceName)
	m.discardPVEBackupTaskCacheLocked(instanceName)
	m.pveClients[instanceName] = fallbackClient

	m.mu.Unlock()
	m.pveGuestPublicationMu.Unlock()

	// Update in-memory config so subsequent polls build clients against the working port.
	m.EditConfig(func() {
		if m.config != nil {
			useFallback(m.config.PVEInstances)
		}
	})

	// Persist to disk so restarts keep the working endpoint.
	if err := m.updateSavedPVEInstances(useFallback); err != nil {
		log.Warn().Err(err).Str("instance", instanceName).Msg("Failed to persist fallback PVE host")
	}

	log.Warn().
		Str("instance", instanceName).
		Str("primary", primaryHost).
		Str("fallback", persistHost).
		Msg("Primary PVE host failed; using fallback without default port")

	return fallbackNodes, fallbackClient, nil
}

func filterPVENodesForInstance(instanceCfg *config.PVEInstance, nodes []proxmox.Node) []proxmox.Node {
	if instanceCfg == nil || !instanceCfg.HasNodeFilter() || len(nodes) == 0 {
		return nodes
	}
	filtered := make([]proxmox.Node, 0, len(nodes))
	for _, node := range nodes {
		if instanceCfg.AllowsNode(node.Node) {
			filtered = append(filtered, node)
		}
	}
	return filtered
}

func filterModelNodesForInstance(instanceCfg *config.PVEInstance, nodes []models.Node) []models.Node {
	if instanceCfg == nil || !instanceCfg.HasNodeFilter() || len(nodes) == 0 {
		return nodes
	}
	filtered := make([]models.Node, 0, len(nodes))
	for _, node := range nodes {
		if instanceCfg.AllowsNode(node.Name) {
			filtered = append(filtered, node)
		}
	}
	return filtered
}

func filterPVEClusterResourcesForInstance(instanceCfg *config.PVEInstance, resources []proxmox.ClusterResource) []proxmox.ClusterResource {
	if instanceCfg == nil || !instanceCfg.HasNodeFilter() || len(resources) == 0 {
		return resources
	}
	filtered := make([]proxmox.ClusterResource, 0, len(resources))
	for _, res := range resources {
		if instanceCfg.AllowsNode(res.Node) {
			filtered = append(filtered, res)
		}
	}
	return filtered
}

func filterPreviousGuestContextForInstance(instanceCfg *config.PVEInstance, prev previousGuestContext) previousGuestContext {
	if instanceCfg == nil || !instanceCfg.HasNodeFilter() {
		return prev
	}
	filtered := previousGuestContext{
		vms:                make([]models.VM, 0, len(prev.vms)),
		containers:         make([]models.Container, 0, len(prev.containers)),
		vmsByID:            make(map[string]*models.VM, len(prev.vmsByID)),
		containersByID:     make(map[string]*models.Container, len(prev.containersByID)),
		containerOCIByVMID: make(map[int]bool, len(prev.containerOCIByVMID)),
		hostAgentsByVMID:   prev.hostAgentsByVMID,
	}
	for _, vm := range prev.vms {
		if instanceCfg.AllowsNode(vm.Node) {
			filtered.vms = append(filtered.vms, vm)
		}
	}
	for id, vm := range prev.vmsByID {
		if vm != nil && instanceCfg.AllowsNode(vm.Node) {
			filtered.vmsByID[id] = vm
		}
	}
	for _, ct := range prev.containers {
		if instanceCfg.AllowsNode(ct.Node) {
			filtered.containers = append(filtered.containers, ct)
			if prev.containerOCIByVMID[ct.VMID] {
				filtered.containerOCIByVMID[ct.VMID] = true
			}
		}
	}
	for id, ct := range prev.containersByID {
		if ct != nil && instanceCfg.AllowsNode(ct.Node) {
			filtered.containersByID[id] = ct
		}
	}
	return filtered
}

func filterPhysicalDisksForInstance(instanceCfg *config.PVEInstance, disks []models.PhysicalDisk) []models.PhysicalDisk {
	if instanceCfg == nil || !instanceCfg.HasNodeFilter() || len(disks) == 0 {
		return disks
	}
	filtered := make([]models.PhysicalDisk, 0, len(disks))
	for _, disk := range disks {
		if instanceCfg.AllowsNode(disk.Node) {
			filtered = append(filtered, disk)
		}
	}
	return filtered
}

func (m *Monitor) fetchPVENodes(ctx context.Context, instanceName string, instanceCfg *config.PVEInstance, client PVEClientInterface) ([]proxmox.Node, PVEClientInterface, error) {
	nodes, err := client.GetNodes(ctx)
	if err != nil {
		if fallbackNodes, fallbackClient, fallbackErr := m.retryPVEPortFallback(ctx, instanceName, instanceCfg, client, err); fallbackErr == nil {
			return filterPVENodesForInstance(instanceCfg, fallbackNodes), fallbackClient, nil
		}

		monErr := errors.WrapConnectionError("poll_nodes", instanceName, err)
		log.Error().Err(monErr).Str("instance", instanceName).Msg("failed to get nodes")
		m.setProviderConnectionHealth(InstanceTypePVE, instanceName, false)

		// Track auth failure if it's an authentication error
		if errors.IsAuthError(err) {
			m.recordAuthFailure(instanceName, "pve")
		}
		return nil, client, monErr
	}

	// Reset auth failures on successful connection
	m.resetAuthFailures(instanceName, "pve")
	return filterPVENodesForInstance(instanceCfg, nodes), client, nil
}

func (m *Monitor) refreshPVETagColors(ctx context.Context, instanceName string, client PVEClientInterface) {
	type clusterOptionsGetter interface {
		GetClusterOptions(ctx context.Context) (*proxmox.ClusterOptions, error)
	}

	getter, ok := client.(clusterOptionsGetter)
	if !ok || getter == nil {
		return
	}

	opts, err := getter.GetClusterOptions(ctx)
	if err != nil || opts == nil {
		return
	}
	tagStyle := proxmox.ParseTagStyle(opts.TagStyle)
	m.state.MergePVETagStyle(instanceName, models.PVETagStyle{
		Colors:        tagStyle.Colors,
		CaseSensitive: tagStyle.CaseSensitive,
	})
}

func (m *Monitor) updatePVEConnectionHealth(ctx context.Context, instanceName string, client PVEClientInterface) string {
	connectionHealthStr := "healthy"
	if clusterClient, ok := client.(*proxmox.ClusterClient); ok {
		// For cluster clients, check if all endpoints are healthy
		healthStatus := clusterClient.GetHealthStatus()
		healthyCount := 0
		totalCount := len(healthStatus)

		for _, isHealthy := range healthStatus {
			if isHealthy {
				healthyCount++
			}
		}

		if healthyCount == 0 {
			// All endpoints are down
			connectionHealthStr = "error"
			m.setProviderConnectionHealth(InstanceTypePVE, instanceName, false)
		} else {
			// Check if the cluster still has quorum. A cluster with quorum is
			// healthy even if some nodes are intentionally offline (e.g., backup
			// nodes not running). Only mark as degraded if no quorum. Every API
			// answering proves nothing here: quorum depends on the corosync
			// network, and a node without quorum still serves its API read-only.
			isQuorate, err := clusterClient.IsQuorate(ctx)
			if err != nil {
				// Couldn't check quorum - log but continue (assume healthy if we have connectivity)
				log.Debug().
					Str("instance", instanceName).
					Err(err).
					Msg("Could not check cluster quorum status")
				isQuorate = true // Assume healthy if we can't check
			}

			if isQuorate {
				// Cluster has quorum - healthy even with some nodes offline
				connectionHealthStr = "healthy"
				m.setProviderConnectionHealth(InstanceTypePVE, instanceName, true)
				log.Debug().
					Str("instance", instanceName).
					Int("healthy", healthyCount).
					Int("total", totalCount).
					Msg("Cluster has quorum")
			} else {
				// Cluster lost quorum - this is actually degraded/critical
				connectionHealthStr = "degraded"
				m.setProviderConnectionHealth(InstanceTypePVE, instanceName, true) // Still functional but degraded
				log.Warn().
					Str("instance", instanceName).
					Int("healthy", healthyCount).
					Int("total", totalCount).
					Msg("Cluster lost quorum - degraded state")
			}
		}
	} else {
		// Regular client - simple healthy/unhealthy
		m.setProviderConnectionHealth(InstanceTypePVE, instanceName, true)
	}
	return connectionHealthStr
}

// snapshotPrevNodes returns the last-known nodes of a connection. The resource
// registry behind it keeps a node for minutes after its cluster dropped it, so
// a confirmed removal is left out here or the node would keep coming back.
func (m *Monitor) snapshotPrevNodes(instanceName string) []models.Node {
	previous := m.previousNodesForInstance(instanceName)
	m.mu.Lock()
	defer m.mu.Unlock()
	kept := make([]models.Node, 0, len(previous))
	for _, node := range previous {
		if m.pveMembershipMisses[pveMembershipMissKey(instanceName, node.Name)] < pveMembershipRemovalConfirmations {
			kept = append(kept, node)
		}
	}
	return kept
}

func (m *Monitor) pollPVENodesParallel(
	ctx context.Context,
	instanceName string,
	instanceCfg *config.PVEInstance,
	client PVEClientInterface,
	nodes []proxmox.Node,
	connectionHealthStr string,
	prevInstanceNodes []models.Node,
	debugEnabled bool,
) ([]models.Node, map[string]string, map[string]string) {
	var modelNodes []models.Node
	nodeEffectiveStatus := make(map[string]string)
	nodeDiskSources := make(map[string]string)

	type nodePollResult struct {
		node            models.Node
		effectiveStatus string
		diskSource      string
	}

	haStates := m.pollPVEClusterHAStates(ctx, instanceName, instanceCfg, client, nodes, prevInstanceNodes)

	resultChan := make(chan nodePollResult, len(nodes))
	var wg sync.WaitGroup

	if debugEnabled {
		log.Debug().
			Str("instance", instanceName).
			Int("nodes", len(nodes)).
			Msg("Starting parallel node polling")
	}

	for _, node := range nodes {
		wg.Add(1)
		go func(node proxmox.Node) {
			defer wg.Done()

			modelNode, effectiveStatus, diskSource, _ := m.pollPVENode(ctx, instanceName, instanceCfg, client, node, connectionHealthStr, prevInstanceNodes)
			if haState, ok := haStates[strings.ToLower(strings.TrimSpace(modelNode.Name))]; ok {
				modelNode.HAMaintenance = haState.maintenance
				modelNode.HAState = haState.state
			}

			resultChan <- nodePollResult{
				node:            modelNode,
				effectiveStatus: effectiveStatus,
				diskSource:      diskSource,
			}
		}(node)
	}

	wg.Wait()
	close(resultChan)

	for res := range resultChan {
		modelNodes = append(modelNodes, res.node)
		nodeEffectiveStatus[res.node.Name] = res.effectiveStatus
		nodeDiskSources[res.node.Name] = res.diskSource
	}

	return modelNodes, nodeEffectiveStatus, nodeDiskSources
}

type clusterHAStatusGetter interface {
	GetClusterHAStatus(context.Context) ([]proxmox.HAStatusEntry, error)
}

type pveNodeHAState struct {
	maintenance bool
	state       string
}

// pveHAStatusRetention bounds how long a node keeps its last-known maintenance
// state while Proxmox HA status cannot be read. Maintenance silences the node's
// alerts, so a lasting failure, such as a revoked permission, must not keep them
// silent.
const pveHAStatusRetention = 15 * time.Minute

// pveHAStatusFailures records when each instance's HA status first became
// unreadable. The zero value is ready to use.
type pveHAStatusFailures struct {
	mu    sync.Mutex
	since map[string]time.Time
}

func (f *pveHAStatusFailures) clear(instance string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.since, instance)
}

// retain records a failed read and reports whether the last-known state is
// still recent enough to trust.
func (f *pveHAStatusFailures) retain(instance string, now time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	first, failing := f.since[instance]
	if !failing {
		if f.since == nil {
			f.since = make(map[string]time.Time)
		}
		f.since[instance] = now
		return true
	}
	return now.Sub(first) < pveHAStatusRetention
}

func (m *Monitor) pollPVEClusterHAStates(
	ctx context.Context,
	instanceName string,
	instanceCfg *config.PVEInstance,
	client PVEClientInterface,
	nodes []proxmox.Node,
	prevInstanceNodes []models.Node,
) map[string]pveNodeHAState {
	isCluster := (instanceCfg != nil && instanceCfg.IsCluster) || len(nodes) > 1
	if !isCluster || client == nil {
		return nil
	}
	getter, ok := client.(clusterHAStatusGetter)
	if !ok {
		return nil
	}

	haCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	entries, err := getter.GetClusterHAStatus(haCtx)
	if err != nil {
		if ctx.Err() == nil && !m.pveHAStatusFailures.retain(instanceName, time.Now()) {
			log.Debug().
				Err(err).
				Str("instance", instanceName).
				Msg("Proxmox cluster HA status stayed unreadable; dropping last-known HA maintenance state")
			return nil
		}
		log.Debug().
			Err(err).
			Str("instance", instanceName).
			Msg("Could not refresh Proxmox cluster HA status; retaining last-known HA maintenance state")
		carried := make(map[string]pveNodeHAState, len(prevInstanceNodes))
		for _, prev := range prevInstanceNodes {
			if prev.HAMaintenance || prev.HAState != "" {
				key := strings.ToLower(strings.TrimSpace(prev.Name))
				if key != "" {
					carried[key] = pveNodeHAState{
						maintenance: prev.HAMaintenance,
						state:       prev.HAState,
					}
				}
			}
		}
		return carried
	}

	m.pveHAStatusFailures.clear(instanceName)
	states := make(map[string]pveNodeHAState, len(nodes))
	leftoverBefore := time.Now().Add(-pveHAStatusRetention)
	for _, entry := range entries {
		if !strings.EqualFold(strings.TrimSpace(entry.Type), "lrm") {
			continue
		}
		nodeName := strings.ToLower(entry.NodeName())
		if nodeName == "" {
			continue
		}
		states[nodeName] = pveNodeHAState{
			maintenance: entry.IsLRMMaintenance() && !entry.IsLeftoverMaintenance(leftoverBefore),
			state:       entry.NormalizedLRMState(),
		}
	}
	return states
}

// markPVEInstanceNodesUnreachable applies the node offline grace policy to an
// instance whose poll failed outright (connection refused, timeout, all
// cluster endpoints down). Without this, the early return on a poll error
// leaves the last successful snapshot in state forever, so a shut-down host
// keeps showing its final online status (#1441).
func (m *Monitor) markPVEInstanceNodesUnreachable(instanceName string) {
	instanceCfg := m.getInstanceConfig(instanceName)
	prevInstanceNodes := filterModelNodesForInstance(instanceCfg, m.snapshotPrevNodes(instanceName))
	if len(prevInstanceNodes) == 0 {
		// Never polled successfully this process lifetime (e.g. Pulse
		// started while the host was already down). Synthesize offline
		// entries from the instance config so the configured instance is
		// still represented on the platform pages instead of vanishing
		// until its first successful poll (#1433).
		if placeholders := m.placeholderNodesForInstance(instanceName); len(placeholders) > 0 {
			m.state.UpdateNodesForInstance(instanceName, placeholders)
		} else if instanceCfg != nil && instanceCfg.HasNodeFilter() {
			m.state.UpdateNodesForInstance(instanceName, []models.Node{})
		}
		return
	}
	preserved := m.preserveOrExpireNodes(prevInstanceNodes)
	m.expireUnreadableHAStates(instanceName, preserved)
	m.state.UpdateNodesForInstance(instanceName, preserved)
	m.interruptUnreachablePVEMetricRuns(instanceName, preserved)
}

// interruptUnreachablePVEMetricRuns keeps the time in which an instance did not
// answer out of the sustained-for delays of its offline nodes and their guests.
// Nothing evaluates them meanwhile, so the first reading after the outage would
// otherwise complete a delay that began before it.
func (m *Monitor) interruptUnreachablePVEMetricRuns(instanceName string, nodes []models.Node) {
	if m.alertManager == nil {
		return
	}
	offline := make(map[string]struct{})
	for _, node := range nodes {
		if node.Status == "offline" {
			offline[node.Name] = struct{}{}
			m.alertManager.InterruptNodeMetricRuns(node.ID)
		}
	}
	if len(offline) == 0 {
		return
	}
	vms, containers := m.state.GuestObservationsForNodes(instanceName, offline)
	for i := range vms {
		m.alertManager.InterruptUnreachableGuestMetricRuns(vms[i].ID)
	}
	for i := range containers {
		m.alertManager.InterruptUnreachableGuestMetricRuns(containers[i].ID)
	}
}

// expireUnreadableHAStates drops last-known HA state from nodes carried through
// an outage once pveHAStatusRetention has passed. A failed node poll returns
// before pollPVEClusterHAStates, which applies the same limit.
func (m *Monitor) expireUnreadableHAStates(instanceName string, nodes []models.Node) {
	carried := false
	for _, node := range nodes {
		carried = carried || node.HAMaintenance || node.HAState != ""
	}
	if !carried || m.pveHAStatusFailures.retain(instanceName, time.Now()) {
		return
	}
	for i := range nodes {
		nodes[i].HAMaintenance = false
		nodes[i].HAState = ""
	}
}

func (m *Monitor) placeholderNodeForInstance(instanceName string, instanceCfg *config.PVEInstance, nodeName string) models.Node {
	nodeID := m.pveNodeID(instanceName, instanceCfg, nodeName)
	connectionHost, guestURL := resolveNodeConnectionInfo(instanceCfg, monitorDiscoveryConfig(m), nodeName)
	return models.Node{
		ID:                           nodeID,
		NodeIdentity:                 nodeID,
		Name:                         nodeName,
		NativeNameAliases:            config.PVEClusterNodeNativeAliases(instanceCfg, nodeName),
		DisplayName:                  getNodeDisplayName(instanceCfg, nodeName),
		Instance:                     instanceName,
		Host:                         connectionHost,
		GuestURL:                     guestURL,
		Status:                       "offline",
		Type:                         "node",
		ConnectionHealth:             "error",
		LoadAverage:                  []float64{},
		IsClusterMember:              instanceCfg.IsCluster,
		ClusterName:                  instanceCfg.ClusterName,
		ProviderScopedIdentity:       m.pveNodeUsesProviderScopedIdentity(instanceName, instanceCfg),
		TLSFingerprint:               pveNodeTLSFingerprint(instanceCfg, nodeName),
		TemperatureMonitoringEnabled: instanceCfg.TemperatureMonitoringEnabled,
	}
}

// placeholderNodesForInstance builds offline node entries from the durable
// instance configuration when no live or cached node state is available.
func (m *Monitor) placeholderNodesForInstance(instanceName string) []models.Node {
	instanceCfg := m.getInstanceConfig(instanceName)
	if instanceCfg == nil {
		return nil
	}

	if instanceCfg.IsCluster && len(instanceCfg.ClusterEndpoints) > 0 {
		nodes := make([]models.Node, 0, len(instanceCfg.ClusterEndpoints))
		seen := make(map[string]struct{}, len(instanceCfg.ClusterEndpoints))
		for _, endpoint := range instanceCfg.ClusterEndpoints {
			nodeName := strings.TrimSpace(endpoint.NodeName)
			if nodeName == "" {
				continue
			}
			if !instanceCfg.AllowsNode(nodeName) {
				continue
			}
			if _, dup := seen[strings.ToLower(nodeName)]; dup {
				continue
			}
			seen[strings.ToLower(nodeName)] = struct{}{}
			nodes = append(nodes, m.placeholderNodeForInstance(instanceName, instanceCfg, nodeName))
		}
		if len(nodes) > 0 || instanceCfg.HasNodeFilter() {
			return nodes
		}
	}

	nodeName := strings.TrimSpace(instanceCfg.Name)
	if nodeName == "" {
		nodeName = instanceName
	}
	if !instanceCfg.AllowsNode(nodeName) {
		return nil
	}
	return []models.Node{m.placeholderNodeForInstance(instanceName, instanceCfg, nodeName)}
}

// preserveOrExpireNodes keeps recently seen nodes online through transient
// gaps and marks nodes offline once the grace period has lapsed.
func (m *Monitor) preserveOrExpireNodes(prevInstanceNodes []models.Node) []models.Node {
	preserved := make([]models.Node, 0, len(prevInstanceNodes))
	now := time.Now()
	gracePeriod := m.pveNodeOfflineGracePeriod()
	for _, prevNode := range prevInstanceNodes {
		nodeCopy := prevNode

		// Keep recently seen nodes online during transient GetNodes gaps.
		// This mirrors the node grace behavior used in regular node polling.
		// Grace requires evidence of a real online sighting: either this
		// process saw the node online (nodeLastOnline), or the previous
		// snapshot itself reports it online with a recent poll timestamp.
		// prevNode.LastSeen alone is NOT enough for an offline node: a
		// synthesized offline placeholder has never been sighted, and even
		// though the unified registry now preserves its zero LastSeen
		// instead of stamping ingest time, requiring an online sighting
		// keeps this policy correct independent of registry stamping.
		m.mu.Lock()
		lastOnline, sawOnline := m.nodeLastOnline[prevNode.ID]
		m.mu.Unlock()

		withinGrace := sawOnline && now.Sub(lastOnline) < gracePeriod
		if !withinGrace && strings.EqualFold(strings.TrimSpace(prevNode.Status), "online") {
			withinGrace = !prevNode.LastSeen.IsZero() && now.Sub(prevNode.LastSeen) < gracePeriod
		}
		if withinGrace {
			if strings.TrimSpace(nodeCopy.Status) == "" || strings.EqualFold(nodeCopy.Status, "offline") {
				nodeCopy.Status = "online"
			}
			if nodeCopy.ConnectionHealth == "" || strings.EqualFold(nodeCopy.ConnectionHealth, "error") {
				nodeCopy.ConnectionHealth = "degraded"
			}
			m.boundCarriedNodeTemperature(&nodeCopy, now)
			preserved = append(preserved, nodeCopy)
			continue
		}

		nodeCopy.Status = "offline"
		nodeCopy.ConnectionHealth = "error"
		nodeCopy.Uptime = 0
		nodeCopy.CPU = 0
		nodeCopy.Temperature = nil
		preserved = append(preserved, nodeCopy)
	}
	return preserved
}

// boundCarriedNodeTemperature applies the rules a failed live collection's
// carry follows to a temperature a node keeps from an earlier poll: the carry
// window, a lapsed host agent's lease for a reading that agent supplied, and
// no disk temperatures (carriedNodeTemperature).
func (m *Monitor) boundCarriedNodeTemperature(node *models.Node, now time.Time) {
	if node.Temperature == nil {
		return
	}
	if now.Sub(node.Temperature.LastUpdate) > m.nodeTemperatureCarryWindow() ||
		m.carriedTemperatureOutlivesAgentLease(*node, node.Temperature, now) {
		node.Temperature = nil
		return
	}
	node.Temperature = carriedNodeTemperature(node.Temperature)
}

func (m *Monitor) seedNodeDisplayNames(modelNodes []models.Node) {
	for i := range modelNodes {
		if modelNodes[i].DisplayName != "" {
			m.alertManager.UpdateNodeDisplayName(modelNodes[i].Instance, modelNodes[i].Name, modelNodes[i].DisplayName)
			for _, alias := range modelNodes[i].NativeNameAliases {
				m.alertManager.UpdateNodeDisplayName(modelNodes[i].Instance, alias, modelNodes[i].DisplayName)
			}
		}
	}
}

func (m *Monitor) pollGuestsWithFallback(
	ctx context.Context,
	instanceName string,
	instanceCfg *config.PVEInstance,
	client PVEClientInterface,
	nodes []proxmox.Node,
	nodeEffectiveStatus map[string]string,
) error {
	if !instanceCfg.MonitorVMs && !instanceCfg.MonitorContainers {
		return nil
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	ctx, owner := m.beginPVEGuestPoll(ctx, instanceName, client)
	if owner == nil {
		return nil // Another cycle or a replaced/ended binding owns guest work.
	}
	defer m.finishPVEGuestPoll(instanceName, owner)

	// Always try the efficient cluster/resources endpoint first
	// This endpoint works on both clustered and standalone nodes
	// Testing confirmed it works on standalone nodes like pimox
	nodes = filterPVENodesForInstance(instanceCfg, nodes)
	useClusterEndpoint := m.pollVMsAndContainersEfficientWithConfig(ctx, instanceName, instanceCfg, client, nodes, nodeEffectiveStatus)

	if !useClusterEndpoint {
		if ctx.Err() != nil {
			return ctx.Err() // An interrupted inventory is not a fallback grant.
		}
		// Fall back to traditional polling only if cluster/resources not available
		// This should be rare - only for very old Proxmox versions
		log.Debug().
			Str("instance", instanceName).
			Msg("cluster/resources endpoint not available, using traditional polling")

		// Check if configuration needs updating
		if instanceCfg.IsCluster {
			isActuallyCluster, checkErr := client.IsClusterMember(ctx)
			if checkErr == nil && !isActuallyCluster {
				log.Warn().
					Str("instance", instanceName).
					Msg("Instance marked as cluster but is actually standalone - consider updating configuration")
				instanceCfg.IsCluster = false
			}
		}

		// Use optimized parallel polling for better performance
		previous := filterPreviousGuestContextForInstance(instanceCfg, m.previousGuestContextForInstance(instanceName))
		retention := newGuestRetention(nodeEffectiveStatus)
		if retention != nil && len(nodes) == 0 && len(nodeEffectiveStatus) == 0 {
			retention.retainAll(previous)
		}
		vms := previous.vms
		containers := previous.containers
		if instanceCfg.MonitorVMs {
			vms = m.collectVMsWithNodes(ctx, instanceName, previous, retention, client, nodes, nodeEffectiveStatus)
		} else if retention != nil {
			// An unpolled kind is prior evidence, never a current placement.
			retention.retainAll(previousGuestContext{vms: previous.vms})
			vms = nil
		}
		if instanceCfg.MonitorContainers {
			containers = m.collectContainersWithNodes(ctx, instanceName, previous, retention, client, nodes, nodeEffectiveStatus)
		} else if retention != nil {
			retention.retainAll(previousGuestContext{containers: previous.containers})
			containers = nil
		}
		vms, containers = m.retainUnobservedGuests(instanceName, retention, previous, vms, containers)
		m.publishPVEGuests(ctx, instanceName, vms, containers)
	}

	return nil
}

// hostAgentLinkSettleWindow is how long after monitor start disk alert
// evaluation waits for nodes that have no linked host agent yet. Agent
// linkage only exists once agents re-report after a reload, and evaluating
// before then treats missing --disk-exclude patterns as no exclusions.
const hostAgentLinkSettleWindow = 2 * time.Minute

// nodeDisksUnpolled reports that disk monitoring is switched off on the
// connection a Proxmox node belongs to.
func (m *Monitor) nodeDisksUnpolled(nodeID string) bool {
	node, ok := m.state.GetNode(nodeID)
	if !ok {
		return false
	}
	instance := m.getInstanceConfig(node.Instance)
	return instance != nil && instance.MonitorPhysicalDisks != nil && !*instance.MonitorPhysicalDisks
}

func (m *Monitor) maybePollPhysicalDisksAsync(
	ctx context.Context,
	instanceName string,
	instanceCfg *config.PVEInstance,
	client PVEClientInterface,
	nodes []proxmox.Node,
	nodeEffectiveStatus map[string]string,
	modelNodes []models.Node,
) {
	// Poll physical disks for health monitoring (enabled by default unless explicitly disabled)
	// Skip if MonitorPhysicalDisks is explicitly set to false
	// Physical disk polling runs in a background goroutine since GetDisks can be slow
	// and we don't want it to cause task timeouts. It has its own 5-minute interval anyway.
	if instanceCfg.MonitorPhysicalDisks != nil && !*instanceCfg.MonitorPhysicalDisks {
		log.Debug().Str("instance", instanceName).Msg("physical disk monitoring explicitly disabled")
		// Keep any existing disk data visible (don't clear it)
		return
	}

	// Enabled by default (when nil or true)
	// Determine polling interval (default 5 minutes to avoid spinning up HDDs too frequently)
	pollingInterval := 5 * time.Minute
	if instanceCfg.PhysicalDiskPollingMinutes > 0 {
		pollingInterval = time.Duration(instanceCfg.PhysicalDiskPollingMinutes) * time.Minute
	}

	// Check if enough time has elapsed since last poll
	m.mu.Lock()
	lastPoll, exists := m.lastPhysicalDiskPoll[instanceName]
	shouldPoll := !exists || time.Since(lastPoll) >= pollingInterval
	if shouldPoll {
		m.lastPhysicalDiskPoll[instanceName] = time.Now()
	}
	m.mu.Unlock()

	if !shouldPoll {
		// Refresh NVMe temperatures using the latest sensor data even when we skip the disk poll
		readState := m.GetUnifiedReadStateOrSnapshot()
		existing := physicalDisksForInstanceFromReadState(readState, instanceName)
		splits := m.proxmoxDiskAgentSplits()
		if instanceCfg.PhysicalDiskAgentOnly && hasUnpopulatedLinkedAgentSMART(readState, instanceName, instanceCfg, nodes, nodeEffectiveStatus, existing, splits) {
			m.mu.Lock()
			m.lastPhysicalDiskPoll[instanceName] = time.Now()
			m.mu.Unlock()
			shouldPoll = true
		} else {
			log.Debug().
				Str("instance", instanceName).
				Dur("sinceLastPoll", time.Since(lastPoll)).
				Dur("interval", pollingInterval).
				Msg("Skipping physical disk poll - interval not elapsed")
			if len(existing) > 0 {
				filtered := filterPhysicalDisksForInstance(instanceCfg, existing)
				if len(filtered) > 0 {
					stateNodes := nodesForInstanceFromReadState(readState, instanceName)
					hosts := hostsFromReadState(readState)
					updated := mergeNVMeTempsIntoDisks(filtered, stateNodes)
					updated = mergeHostAgentSMARTIntoDisks(updated, stateNodes, hosts, splits)
					m.state.UpdatePhysicalDisks(instanceName, updated)
				} else {
					m.state.UpdatePhysicalDisks(instanceName, []models.PhysicalDisk{})
				}
			}
			return
		}
	}

	// Run physical disk polling in background to avoid blocking the main task
	instanceCfgCopy := instanceCfg.DeepCopy()
	go func(inst string, cfgCopy config.PVEInstance, pveClient PVEClientInterface, nodeList []proxmox.Node, nodeStatus map[string]string, modelNodesCopy []models.Node) {
		defer recoverFromPanic(fmt.Sprintf("pollPhysicalDisks-%s", inst))

		// Use a generous timeout for disk polling. Each node gets its own
		// attempt window below, so the overall budget scales to the polling
		// interval: one slow node must not consume the whole instance budget,
		// and staying inside the interval means polls can never overlap.
		diskTimeout := 60 * time.Second
		if pollingInterval > diskTimeout {
			diskTimeout = pollingInterval
		}
		// Use monitor lifecycle context so shutdown can interrupt detached async polling.
		parentCtx := m.getRuntimeContext()
		if parentCtx == nil {
			parentCtx = ctx
		}
		if parentCtx == nil {
			parentCtx = context.Background()
		}
		diskCtx, diskCancel := context.WithTimeout(parentCtx, diskTimeout)
		defer diskCancel()

		log.Debug().
			Int("nodeCount", len(nodeList)).
			Dur("interval", pollingInterval).
			Msg("Starting disk health polling")

		// Get existing disks from state to preserve data for offline nodes
		readState := m.GetUnifiedReadStateOrSnapshot()
		nodesFromState := nodesForInstanceFromReadState(readState, inst)
		hosts := hostsFromReadState(readState)
		existingDisks := physicalDisksForInstanceFromReadState(readState, inst)
		splits := m.proxmoxDiskAgentSplits()
		existingDisksMap := make(map[string]models.PhysicalDisk, len(existingDisks))
		for _, disk := range existingDisks {
			if disk.Instance == inst && cfgCopy.AllowsNode(disk.Node) {
				existingDisksMap[disk.ID] = disk
			}
		}

		// Build a lookup map of node name → disk exclusion patterns by
		// cross-referencing linked host agents. This lets --disk-exclude on the
		// agent suppress server-side Proxmox disk health/wearout alerts.
		diskExcludeByNode := make(map[string][]string)
		hostByID := make(map[string]models.Host, len(hosts))
		for _, h := range hosts {
			hostByID[h.ID] = h
		}
		// Host-agent linkage is rebuilt from live agent reports, and a full
		// monitor reload (every settings save) starts from empty host state.
		// A disk poll that runs before a node's agent has re-reported sees no
		// exclusions and raises alerts that the next cycle immediately
		// resolves (#1674). Track which nodes are linked so alert evaluation
		// can wait out that window for the rest.
		linkedNodes := make(map[string]bool)
		// Also map node name → linked host agent SMART inventory so a node whose
		// Proxmox disk query fails can still populate its physical disks from
		// the agent's smartctl view (#1516).
		smartByNode := make(map[string][]models.HostDiskSMART)
		linkedHostByNode := make(map[string]models.Host)
		for _, n := range nodesFromState {
			if n.LinkedAgentID == "" || n.Instance != inst {
				continue
			}
			linkedNodes[n.Name] = true
			if linkedHost, ok := hostByID[n.LinkedAgentID]; ok {
				linkedHostByNode[n.Name] = linkedHost
				if len(linkedHost.DiskExclude) > 0 {
					diskExcludeByNode[n.Name] = linkedHost.DiskExclude
				}
				if len(linkedHost.Sensors.SMART) > 0 {
					smartByNode[n.Name] = linkedHost.Sensors.SMART
				}
			}
		}

		var allDisks []models.PhysicalDisk
		polledNodes := make(map[string]bool) // Track which nodes we successfully polled
		zfsPoolingEnabled := zfsMonitoringEnabledFromEnv()

	nodeLoop:
		for _, node := range nodeList {
			// Check if context timed out. Break instead of returning so the
			// nodes already polled still land in state.
			select {
			case <-diskCtx.Done():
				log.Debug().
					Str("instance", inst).
					Msg("Physical disk polling timed out - saving partial results")
				break nodeLoop
			default:
			}

			// Respect per-connection node include/exclude filters (#2756).
			if !cfgCopy.AllowsNode(node.Node) {
				continue
			}

			// Skip offline nodes but preserve their existing disk data
			if nodeStatus[node.Node] != "online" {
				log.Debug().Str("node", node.Node).Msg("skipping disk poll for offline node - preserving existing data")
				continue
			}

			// Agent-only physical disk mode (#4504): populate disks strictly from
			// linked host-agent SMART inventory without calling Proxmox
			// /nodes/{node}/disks/list (or ZFS pool details) so spun-down HDDs
			// stay in standby.
			if cfgCopy.PhysicalDiskAgentOnly {
				if len(smartByNode[node.Node]) > 0 {
					polledNodes[node.Node] = true
					agentDisks := unsplitPhysicalDisksFromHostAgentSMART(inst, node.Node, linkedHostByNode[node.Node], smartByNode[node.Node], splits)
					allDisks = append(allDisks, agentDisks...)
					log.Debug().
						Str("instance", inst).
						Str("node", node.Node).
						Int("diskCount", len(agentDisks)).
						Msg("Populated physical disks from linked host agent SMART inventory (agent-only mode)")
				} else {
					log.Debug().
						Str("instance", inst).
						Str("node", node.Node).
						Msg("Agent-only physical disk mode active - skipping Proxmox disks API because linked host agent has no SMART inventory")
				}
				continue
			}

			// Each node gets its own attempt window so one slow node cannot
			// starve the rest of the cluster's disk poll.
			nodeCtx, nodeCancel := context.WithTimeout(diskCtx, 60*time.Second)

			// Get disk list for this node
			log.Debug().Str("node", node.Node).Msg("getting disk list for node")
			disks, err := pveClient.GetDisks(nodeCtx, node.Node)
			if err != nil {
				// Check if it's a permission error or if the endpoint doesn't exist
				errStr := err.Error()
				if nodeReadPermissionDenied(err) {
					event := log.Debug()
					message := "Proxmox denied the disk list again"
					if m.nodeDeniedLog.warnDue(inst, node.Node, "disks", time.Now()) {
						event = log.Warn()
						message = "Insufficient permissions to access disk information - check API token permissions; repeats logged at debug for an hour"
					}
					event.Str("instance", inst).Str("node", node.Node).Err(err).Msg(message)
				} else if strings.Contains(errStr, "401") || strings.Contains(errStr, "403") {
					log.Warn().
						Str("node", node.Node).
						Err(err).
						Msg("Insufficient permissions to access disk information - check API token permissions")
				} else if strings.Contains(errStr, "404") || strings.Contains(errStr, "501") {
					log.Info().
						Str("node", node.Node).
						Msg("Disk monitoring not available on this node (may be using non-standard storage)")
				} else {
					log.Warn().
						Str("node", node.Node).
						Err(err).
						Msg("Failed to get disk list")
				}
				// The Proxmox query failed, but a linked host agent sees the
				// same disks via smartctl. Wide nodes (dozens of disks) can
				// exceed the API window PVE itself allows for disks/list, so
				// without this fallback their Physical Disks view empties
				// permanently (#1516).
				if fallback := unsplitPhysicalDisksFromHostAgentSMART(inst, node.Node, linkedHostByNode[node.Node], smartByNode[node.Node], splits); len(fallback) > 0 {
					polledNodes[node.Node] = true
					allDisks = append(allDisks, fallback...)
					log.Info().
						Str("node", node.Node).
						Int("diskCount", len(fallback)).
						Msg("Proxmox disk query failed - using linked host agent SMART inventory for physical disks")
				}
				nodeCancel()
				continue
			}

			// Mark this node as successfully polled
			polledNodes[node.Node] = true
			m.nodeDeniedLog.readSucceeded(inst, node.Node, "disks")

			// Build a disk→pool assignment for this node so each physical disk
			// knows which ZFS pool (if any) it belongs to. Errors are
			// non-fatal; we simply leave StorageGroup empty.
			var poolAssignment *diskPoolAssignment
			poolStatus := diskinventory.Unavailable("proxmox_zfs", "ZFS pool monitoring is disabled")
			if zfsPoolingEnabled {
				if pools, pErr := pveClient.GetZFSPoolsWithDetails(nodeCtx, node.Node); pErr == nil {
					poolAssignment = buildDiskPoolAssignment(pools)
					poolStatus = diskinventory.Available("proxmox_zfs")
				} else {
					poolStatus = diskinventory.Unavailable("proxmox_zfs", "ZFS pool membership query failed")
					log.Debug().
						Err(pErr).
						Str("node", node.Node).
						Msg("Could not fetch ZFS pool details for disk→pool mapping; StorageGroup will be empty")
				}
			}
			nodeCancel()

			// Record each disk; alert evaluation happens after host-agent SMART merges
			// so the canonical disk view includes post-merge health/wearout data.
			for _, disk := range disks {
				if fsfilters.IsVirtualBlockDevice(disk.DevPath) {
					log.Debug().
						Str("node", node.Node).
						Str("device", disk.DevPath).
						Msg("Skipping non-physical device reported by Proxmox disk inventory")
					continue
				}
				diskID := unifiedresources.ProxmoxPhysicalDiskSourceID(
					inst,
					node.Node,
					disk.DevPath,
					"",
					"",
				)
				physicalDisk := models.PhysicalDisk{
					ID:       diskID,
					Node:     node.Node,
					Instance: inst,
					DevPath:  disk.DevPath,
					Model:    disk.Model,
					Vendor:   disk.Vendor,
					Serial:   proxmoxReportedDiskIdentity(disk.Serial),
					WWN:      proxmoxReportedDiskIdentity(disk.WWN),
					Type:     disk.Type,
					Size:     disk.Size,
					Health:   normalizeProxmoxDiskHealth(disk.Health),
					Wearout:  normalizeProxmoxDiskWearout(disk.Model, disk.Wearout),
					RPM:      disk.RPM,
					Used:     disk.Used,
					Collection: &diskinventory.CollectionStatus{
						Temperature: diskinventory.Unsupported("proxmox_disks", "Proxmox disk inventory does not expose temperature"),
						IO:          diskinventory.Unsupported("proxmox_disks", "Proxmox disk inventory does not expose physical-disk I/O counters"),
						Controller:  diskinventory.Missing("proxmox_disks", "controller association was not reported"),
						Pool:        poolStatus,
					},
					LastChecked: time.Now(),
				}
				if strings.TrimSpace(physicalDisk.Serial) != "" {
					physicalDisk.Collection.Serial = diskinventory.Available("proxmox_disks")
				} else {
					physicalDisk.Collection.Serial = diskinventory.Missing("proxmox_disks", "disk serial was not reported")
				}
				if poolAssignment != nil {
					physicalDisk.StorageGroup = poolAssignment.lookup(physicalDisk)
				}

				allDisks = append(allDisks, physicalDisk)
			}
		}

		// Preserve existing disk data for nodes that weren't polled (offline or error)
		for _, existingDisk := range existingDisksMap {
			// nodeStatus also names members missing from the node list. A node
			// in neither has left, and its disks go with it.
			if _, known := nodeStatus[existingDisk.Node]; !known && len(nodeStatus) > 0 {
				continue
			}
			// Only preserve if we didn't poll this node
			if !polledNodes[existingDisk.Node] {
				// Keep the existing disk data but update the LastChecked to indicate it's stale
				allDisks = append(allDisks, existingDisk)
				log.Debug().
					Str("node", existingDisk.Node).
					Str("disk", existingDisk.DevPath).
					Msg("Preserving existing disk data for unpolled node")
			}
		}

		allDisks = mergeNVMeTempsIntoDisks(allDisks, nodesFromState)
		allDisks = mergeHostAgentSMARTIntoDisks(allDisks, nodesFromState, hosts, splits)
		for index := range allDisks {
			// A split disk's earlier record held the agent's readings and
			// identity until the split; retained, they would never leave it,
			// and nothing records which retained value Proxmox collected.
			if allDisks[index].AgentSMARTSplit {
				continue
			}
			if previous, ok := previousPhysicalDiskEvidence(allDisks[index], existingDisks); ok {
				allDisks[index] = preserveUnavailablePhysicalDiskEvidence(allDisks[index], previous)
			}
		}
		awaitingAgentLinks := time.Since(m.startTime) < hostAgentLinkSettleWindow
		for _, disk := range allDisks {
			if !polledNodes[disk.Node] {
				continue
			}
			if awaitingAgentLinks && !linkedNodes[disk.Node] {
				log.Debug().
					Str("node", disk.Node).
					Str("disk", disk.DevPath).
					Msg("Deferring disk alert evaluation until host-agent linkage settles")
				continue
			}

			log.Debug().
				Str("node", disk.Node).
				Str("disk", disk.DevPath).
				Str("model", disk.Model).
				Str("health", disk.Health).
				Int("wearout", disk.Wearout).
				Msg("Checking disk health")

			m.checkPhysicalDiskAlerts(inst, disk, diskExcludeByNode[disk.Node])
		}

		// Write SMART metrics to persistent store
		if m.metricsStore != nil {
			now := time.Now()
			// A disk whose node this poll did not list is the last known row,
			// not a reading taken now. Record only what the node's sensors or
			// its agent supplied for it this time.
			unlisted := make([]models.PhysicalDisk, 0)
			for _, disk := range allDisks {
				if polledNodes[disk.Node] {
					m.writeSMARTMetrics(disk, now)
				} else if nodeStatus[disk.Node] == "online" {
					unlisted = append(unlisted, withoutPhysicalDiskReadings(disk))
				}
			}
			unlisted = mergeNVMeTempsIntoDisks(unlisted, nodesFromState)
			unlisted = mergeHostAgentSMARTIntoDisks(unlisted, nodesFromState, hosts, splits)
			for _, disk := range unlisted {
				m.writeSMARTMetrics(disk, now)
			}
		}

		// Update physical disks in state
		log.Debug().
			Str("instance", inst).
			Int("diskCount", len(allDisks)).
			Int("preservedCount", len(existingDisksMap)-len(polledNodes)).
			Msg("Updating physical disks in state")
		// Keep the observation timestamp from the last successful read, including
		// preserved records, and attach the independent collector schedule.
		for i := range allDisks {
			allDisks[i].ExpectedUpdateInterval = pollingInterval
		}
		m.state.UpdatePhysicalDisks(inst, allDisks)
	}(instanceName, instanceCfgCopy, client, nodes, nodeEffectiveStatus, modelNodes)
}

// hasUnpopulatedLinkedAgentSMART reports whether any allowed online node on an
// agent-only PVE connection has usable linked host-agent SMART inventory but no
// existing physical disk records yet. This lets startup/reload catch up as soon
// as pulse-agent links without waiting for a multi-hour polling interval and
// without ever calling the Proxmox disks API (#4504).
func hasUnpopulatedLinkedAgentSMART(
	readState unifiedresources.ReadState,
	instanceName string,
	instanceCfg *config.PVEInstance,
	nodes []proxmox.Node,
	nodeEffectiveStatus map[string]string,
	existing []models.PhysicalDisk,
	splits diskAgentSplitStore,
) bool {
	if len(nodes) == 0 {
		return false
	}
	existingNodes := make(map[string]struct{}, len(existing))
	for _, disk := range existing {
		if disk.Instance == instanceName && instanceCfg.AllowsNode(disk.Node) {
			existingNodes[disk.Node] = struct{}{}
		}
	}
	hosts := hostsFromReadState(readState)
	if len(hosts) == 0 {
		return false
	}
	hostByID := make(map[string]models.Host, len(hosts))
	for _, h := range hosts {
		hostByID[h.ID] = h
	}
	linkedHostByNode := make(map[string]models.Host)
	for _, n := range nodesForInstanceFromReadState(readState, instanceName) {
		if n.LinkedAgentID == "" || n.Instance != instanceName {
			continue
		}
		if linkedHost, ok := hostByID[n.LinkedAgentID]; ok && len(linkedHost.Sensors.SMART) > 0 {
			linkedHostByNode[n.Name] = linkedHost
		}
	}
	if len(linkedHostByNode) == 0 {
		return false
	}
	for _, node := range nodes {
		if !instanceCfg.AllowsNode(node.Node) || nodeEffectiveStatus[node.Node] != "online" {
			continue
		}
		if _, alreadyPopulated := existingNodes[node.Node]; alreadyPopulated {
			continue
		}
		linkedHost, ok := linkedHostByNode[node.Node]
		if !ok {
			continue
		}
		if len(unsplitPhysicalDisksFromHostAgentSMART(instanceName, node.Node, linkedHost, linkedHost.Sensors.SMART, splits)) > 0 {
			return true
		}
	}
	return false
}

// normalizeProxmoxDiskHealth maps the raw health strings the Proxmox disks API
// reports onto the canonical PASSED/FAILED vocabulary the disk model carries.
// ATA drives come back as PASSED or FAILED!, while SCSI/SAS drives report OK
// or a failure sentence, and the raw OK previously rendered as Unknown in the
// UI (#1595). "SMART Disabled" (switched off on the drive) and "UNKNOWN!"
// (smartctl could not read the status) say that nobody judged the disk, so
// they are UNKNOWN rather than a failure. Unrecognized values pass through
// untouched so nothing real is masked.
func normalizeProxmoxDiskHealth(health string) string {
	trimmed := strings.TrimSpace(health)
	upper := strings.ToUpper(trimmed)
	switch {
	case upper == "OK", strings.Contains(upper, "PASS"):
		return "PASSED"
	case strings.Contains(upper, "FAIL"):
		return "FAILED"
	case upper == "SMART DISABLED", upper == "UNKNOWN!":
		return "UNKNOWN"
	default:
		return trimmed
	}
}

// normalizeProxmoxDiskWearout converts Proxmox's known false 1% life-remaining
// reading on Kingston A400 drives (normalized SMART attribute 231) to
// unreported so PVE-only views do not show false critical wear and a linked
// host agent's direct endurance reading can fill it cleanly. Real 0% readings
// and all other models pass through unchanged.
func normalizeProxmoxDiskWearout(model string, wearout int) int {
	if storagehealth.IsUnreliableProxmoxWearout(model, wearout) {
		return unifiedresources.WearoutUnreported
	}
	return wearout
}

// proxmoxUnreportedDiskIdentity is what PVE's disk inventory
// (PVE::Diskmanage) writes into a disk's serial and wwn when udev has none.
const proxmoxUnreportedDiskIdentity = "unknown"

// proxmoxReportedDiskIdentity records PVE's placeholder for an unreported
// serial or WWN as empty. Kept verbatim, the placeholder read as a collected
// serial, so the disk's collection state hid the gap and the linked host
// agent's serial or WWN never filled it. Identity keys are unaffected:
// diskinventory.IsUsableHardwareID already rejected the placeholder.
func proxmoxReportedDiskIdentity(value string) string {
	if strings.EqualFold(strings.TrimSpace(value), proxmoxUnreportedDiskIdentity) {
		return ""
	}
	return value
}

// physicalDisksFromHostAgentSMART builds PhysicalDisk entries for a node from
// its linked host agent's SMART inventory. This is the fallback when the
// Proxmox disks/list query fails: PVE probes SMART per disk inside that call,
// so a node with dozens of disks can exceed the API window and the view would
// otherwise empty even though the agent on the node sees every disk (#1516).
// Only what the agent actually reports is carried over; nothing is fabricated.
func physicalDisksFromHostAgentSMART(inst, nodeName string, smartEntries []models.HostDiskSMART) []models.PhysicalDisk {
	if len(smartEntries) == 0 {
		return nil
	}
	now := time.Now()
	disks := make([]models.PhysicalDisk, 0, len(smartEntries))
	for _, smart := range smartEntries {
		device := strings.TrimSpace(smart.Device)
		if device == "" || fsfilters.IsVirtualBlockDevice(device) {
			continue
		}
		devPath := device
		if !strings.HasPrefix(devPath, "/dev/") {
			devPath = "/dev/" + devPath
		}
		health := strings.TrimSpace(smart.Health)
		if health == "" {
			health = "UNKNOWN"
		}
		disks = append(disks, models.PhysicalDisk{
			ID: unifiedresources.ProxmoxPhysicalDiskSourceID(
				inst,
				nodeName,
				devPath,
				smart.Controller,
				smart.Target,
			),
			Node:            nodeName,
			Instance:        inst,
			DevPath:         devPath,
			Model:           strings.TrimSpace(smart.Model),
			Serial:          strings.TrimSpace(smart.Serial),
			WWN:             strings.TrimSpace(smart.WWN),
			Type:            strings.TrimSpace(smart.Type),
			Controller:      strings.TrimSpace(smart.Controller),
			Target:          strings.TrimSpace(smart.Target),
			Size:            smart.SizeBytes,
			Health:          health,
			Wearout:         deriveWearoutFromSMARTAttributes(smart.Attributes),
			WearoutSpent:    deriveWearoutFromSMARTAttributes(smart.Attributes) == 0,
			Temperature:     smart.Temperature,
			StorageGroup:    strings.TrimSpace(smart.Pool),
			IO:              cloneDiskIO(smart.IO),
			Collection:      diskinventory.CloneStatus(smart.Collection),
			SmartAttributes: smartAttributesCopy(smart.Attributes),
			LastChecked:     now,
		})
	}
	return disks
}

// unsplitPhysicalDisksFromHostAgentSMART is physicalDisksFromHostAgentSMART
// without the rows the operator split from the Proxmox disk in their slot.
// Such a row describes the agent's disk, not the slot's, and standing in for
// it would copy the agent's disk, readings and temperature alert included,
// into a second row that the PVE disk check alerts on as well. The stand-in
// is judged under its own ID, the key the registry holds it by once it is
// recorded.
func unsplitPhysicalDisksFromHostAgentSMART(inst, nodeName string, host models.Host, smartEntries []models.HostDiskSMART, splits diskAgentSplitStore) []models.PhysicalDisk {
	if splits == nil {
		return physicalDisksFromHostAgentSMART(inst, nodeName, smartEntries)
	}
	var disks []models.PhysicalDisk
	for _, smart := range smartEntries {
		for _, disk := range physicalDisksFromHostAgentSMART(inst, nodeName, []models.HostDiskSMART{smart}) {
			if !splits.ProxmoxDiskAgentSMARTSplit(disk, host, smart) {
				disks = append(disks, disk)
			}
		}
	}
	return disks
}

func cloneDiskIO(in *models.DiskIO) *models.DiskIO {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

// previousPhysicalDiskEvidence finds the previous poll's record of the disk
// now observed, so evidence the current poll could not collect can be
// retained. Stable hardware identity is tried first. The source ID and device
// token name a slot, not a disk: a replacement in the same slot keeps both, so
// a slot match is rejected when the two records carry hardware identities that
// disagree. Without that guard, a replacement inherits the previous
// occupant's retained readings, and one whose record arrives without a serial
// inherits the old serial too, which keys it to the old disk's canonical
// resource, and every later poll carries that serial forward.
func previousPhysicalDiskEvidence(current models.PhysicalDisk, previous []models.PhysicalDisk) (models.PhysicalDisk, bool) {
	sameScope := func(candidate models.PhysicalDisk) bool {
		return strings.EqualFold(strings.TrimSpace(candidate.Instance), strings.TrimSpace(current.Instance)) &&
			strings.EqualFold(strings.TrimSpace(candidate.Node), strings.TrimSpace(current.Node))
	}
	uniqueMatch := func(matches func(models.PhysicalDisk) bool) (models.PhysicalDisk, bool) {
		var matched models.PhysicalDisk
		found := false
		for _, candidate := range previous {
			if !sameScope(candidate) || !matches(candidate) {
				continue
			}
			if found {
				return models.PhysicalDisk{}, false
			}
			matched = candidate
			found = true
		}
		return matched, found
	}

	// Serial before WWN, as before; each may match either field of the
	// earlier record because reporters disagree on which one holds the
	// durable identifier.
	for _, identity := range [][2]string{{current.Serial, ""}, {"", current.WWN}} {
		if matched, ok := uniqueMatch(func(candidate models.PhysicalDisk) bool {
			return diskinventory.HardwareIdentityMatch(identity[0], identity[1], candidate.Serial, candidate.WWN)
		}); ok {
			return matched, true
		}
	}
	sameSlotOccupant := func(matched models.PhysicalDisk, ok bool) (models.PhysicalDisk, bool) {
		if !ok || physicalDiskHardwareIdentitiesConflict(current, matched) {
			return models.PhysicalDisk{}, false
		}
		return matched, true
	}
	if id := strings.TrimSpace(current.ID); id != "" {
		if matched, ok := uniqueMatch(func(candidate models.PhysicalDisk) bool {
			return strings.TrimSpace(candidate.ID) == id
		}); ok {
			return sameSlotOccupant(matched, ok)
		}
	}

	device := normalizeSMARTDeviceIdentifier(current.DevPath)
	if device == "" {
		return models.PhysicalDisk{}, false
	}
	return sameSlotOccupant(uniqueMatch(func(candidate models.PhysicalDisk) bool {
		return normalizeSMARTDeviceIdentifier(candidate.DevPath) == device &&
			diskTopologyCompatible(
				current.Controller,
				current.Target,
				candidate.Controller,
				candidate.Target,
			)
	}))
}

// physicalDiskHardwareIdentitiesConflict reports whether both records carry a
// serial or WWN and none of them names the same disk. Missing identity is not
// conflicting identity, so a disk whose identity went unreported this poll
// still matches its slot. Matching a record against itself applies the same
// normalization as the comparison, so a placeholder such as a 0x-prefixed
// all-zero WWN counts as unreported rather than as a different disk.
func physicalDiskHardwareIdentitiesConflict(left, right models.PhysicalDisk) bool {
	hasID := func(disk models.PhysicalDisk) bool {
		return diskinventory.HardwareIdentityMatch(disk.Serial, disk.WWN, disk.Serial, disk.WWN)
	}
	return hasID(left) && hasID(right) &&
		!diskinventory.HardwareIdentityMatch(left.Serial, left.WWN, right.Serial, right.WWN)
}

// withoutPhysicalDiskReadings is the disk's identity without the temperature
// and SMART attributes an earlier poll left on it.
func withoutPhysicalDiskReadings(disk models.PhysicalDisk) models.PhysicalDisk {
	disk.Temperature = 0
	disk.SmartAttributes = nil
	// The copy shares its collection with the caller's record.
	if disk.Collection = diskinventory.CloneStatus(disk.Collection); disk.Collection != nil {
		disk.Collection.Temperature = diskinventory.FieldStatus{}
	}
	return disk
}

func preserveUnavailablePhysicalDiskEvidence(current, previous models.PhysicalDisk) models.PhysicalDisk {
	if current.Collection == nil {
		return current
	}
	// Only an identity is worth keeping: a record from before Proxmox's
	// "unknown" was recorded as unreported would otherwise restore it.
	if current.Collection.Serial.State != diskinventory.FieldAvailable &&
		strings.TrimSpace(current.Serial) == "" &&
		diskinventory.IsUsableHardwareID(previous.Serial) {
		current.Serial = previous.Serial
	}
	if current.Collection.Temperature.State != diskinventory.FieldAvailable &&
		current.Temperature <= 0 {
		current.Temperature = previous.Temperature
	}
	if current.Collection.Controller.State != diskinventory.FieldAvailable {
		if current.Controller == "" {
			current.Controller = previous.Controller
		}
		if current.Target == "" {
			current.Target = previous.Target
		}
	}
	if current.Collection.Pool.State != diskinventory.FieldAvailable &&
		strings.TrimSpace(current.StorageGroup) == "" {
		current.StorageGroup = previous.StorageGroup
	}
	if current.Collection.IO.State != diskinventory.FieldAvailable && current.IO == nil {
		current.IO = cloneDiskIO(previous.IO)
	}
	return current
}

// checkPhysicalDiskAlerts evaluates one Proxmox physical disk's health,
// wearout and temperature alerts. A device matched by the linked host agent's
// --disk-exclude patterns is evaluated as healthy and without a temperature
// alert, so excluding a disk also resolves the alerts it already raised.
func (m *Monitor) checkPhysicalDiskAlerts(instance string, disk models.PhysicalDisk, excludePatterns []string) {
	excluded := len(excludePatterns) > 0 && fsfilters.MatchesDeviceExclude(disk.DevPath, excludePatterns)
	if excluded {
		healthyDisk := proxmoxDiskFromPhysicalDisk(disk)
		healthyDisk.Health = "PASSED"
		healthyDisk.Wearout = 100
		m.alertManager.CheckDiskHealth(instance, disk.Node, healthyDisk)
	} else {
		m.alertManager.CheckDiskHealth(instance, disk.Node, proxmoxDiskFromPhysicalDisk(disk))
	}
	m.alertManager.CheckProxmoxDiskTemperature(instance, disk.Node, alerts.ProxmoxDiskTemperatureReading{
		Disk:       proxmoxDiskFromPhysicalDisk(disk),
		Celsius:    collectedPhysicalDiskTemperature(disk),
		AgentOwned: disk.AgentSMARTReported,
		Excluded:   excluded,
	})
}

// collectedPhysicalDiskTemperature is the disk's temperature when this poll
// collected it, or 0 for a last-known value normalization kept.
func collectedPhysicalDiskTemperature(disk models.PhysicalDisk) int {
	if !diskinventory.TemperatureCollected(disk.Temperature, disk.Collection) {
		return 0
	}
	return disk.Temperature
}

func proxmoxDiskFromPhysicalDisk(disk models.PhysicalDisk) proxmox.Disk {
	return proxmox.Disk{
		DevPath:         disk.DevPath,
		Model:           disk.Model,
		Vendor:          disk.Vendor,
		Serial:          disk.Serial,
		Type:            disk.Type,
		Health:          disk.Health,
		Wearout:         disk.Wearout,
		WearoutVerified: disk.SmartAttributes != nil && disk.SmartAttributes.PercentageUsed != nil,
		WearoutSpent:    disk.WearoutSpent,
		Size:            disk.Size,
		RPM:             disk.RPM,
		Used:            disk.Used,
		WWN:             disk.WWN,
	}
}

// pollPVEInstance polls a single PVE instance
func (m *Monitor) pollPVEInstance(ctx context.Context, instanceName string, client PVEClientInterface) {
	defer recoverFromPanic(fmt.Sprintf("pollPVEInstance-%s", instanceName))

	start := time.Now()
	debugEnabled := logging.IsLevelEnabled(zerolog.DebugLevel)
	var pollErr error
	if m.pollMetrics != nil {
		m.pollMetrics.IncInFlight("pve")
		defer m.pollMetrics.DecInFlight("pve")
		defer func() {
			m.pollMetrics.RecordResult(PollResult{
				InstanceName: instanceName,
				InstanceType: "pve",
				Success:      pollErr == nil,
				Error:        pollErr,
				StartTime:    start,
				EndTime:      time.Now(),
			})
		}()
	}
	if m.stalenessTracker != nil {
		defer func() {
			if pollErr == nil {
				m.stalenessTracker.UpdateSuccess(InstanceTypePVE, instanceName, nil)
			} else {
				m.stalenessTracker.UpdateError(InstanceTypePVE, instanceName)
			}
		}()
	}
	defer func() {
		m.recordTaskResult(InstanceTypePVE, instanceName, pollErr)
	}()

	// Check if context is cancelled
	select {
	case <-ctx.Done():
		pollErr = ctx.Err()
		if debugEnabled {
			log.Debug().Str("instance", instanceName).Msg("polling cancelled")
		}
		return
	default:
	}

	if debugEnabled {
		log.Debug().Str("instance", instanceName).Msg("polling PVE instance")
	}

	// Get instance config
	instanceCfg := m.getInstanceConfig(instanceName)
	if instanceCfg == nil {
		pollErr = fmt.Errorf("pve instance config not found for %s", instanceName)
		return
	}
	if instanceCfg.Disabled {
		if debugEnabled {
			log.Debug().Str("instance", instanceName).Msg("Skipping PVE poll: instance is paused")
		}
		return
	}

	// Poll nodes
	nodes, updatedClient, err := m.fetchPVENodes(ctx, instanceName, instanceCfg, client)
	if err != nil {
		pollErr = err
		m.markPVEInstanceNodesUnreachable(instanceName)
		return
	}
	client = updatedClient
	m.refreshPVETagColors(ctx, instanceName, client)

	// Detect cluster membership BEFORE the first node-state commit. A newly
	// added connection whose add-time detection failed (#437) would otherwise
	// publish its nodes with an empty cluster name, and unclassified nodes are
	// exactly what the aggregation guards must treat as weak identity - the
	// window let a second site's same-named node bind to (and overwrite) an
	// established cluster's slot. Re-fetch the config afterwards because
	// detection persists onto m.config while getInstanceConfig returns a copy.
	m.detectClusterMembership(ctx, instanceName, instanceCfg, client)
	if refreshedCfg := m.getInstanceConfig(instanceName); refreshedCfg != nil {
		instanceCfg = refreshedCfg
	}

	// Check if client is a ClusterClient to determine health status
	connectionHealthStr := m.updatePVEConnectionHealth(ctx, instanceName, client)

	// Capture the previous poll's nodes for network, temperature and
	// inventory continuity when this poll cannot read them.
	prevInstanceNodes := m.snapshotPrevNodes(instanceName)

	// Convert to models
	modelNodes, nodeEffectiveStatus, nodeDiskSources := m.pollPVENodesParallel(
		ctx,
		instanceName,
		instanceCfg,
		client,
		nodes,
		connectionHealthStr,
		prevInstanceNodes,
		debugEnabled,
	)

	modelNodes = m.reconcilePVENodeInventory(
		ctx,
		instanceName,
		instanceCfg,
		client,
		modelNodes,
		prevInstanceNodes,
	)
	for _, node := range modelNodes {
		if _, observed := nodeEffectiveStatus[node.Name]; !observed {
			nodeEffectiveStatus[node.Name] = node.Status
		}
	}

	// Update state first so we have nodes available
	m.state.UpdateNodesForInstance(instanceName, modelNodes)

	// Storage fallback is used to provide disk metrics when the node summary only
	// has the low-confidence /nodes figure or no disk truth at all.
	// We run this asynchronously with a short timeout so it doesn't block VM/container polling.
	// This addresses the issue where slow storage APIs (e.g., NFS mounts) can cause the entire
	// polling task to timeout before reaching VM/container polling.
	storageFallback := m.startStorageFallback(ctx, instanceName, instanceCfg, client, nodes, nodeEffectiveStatus)

	// Pre-populate node display name cache so guest alerts created below
	// can resolve friendly names. CheckNode() also does this, but it runs
	// after guest polling — without this, the first alert notification for
	// a guest would show the raw Proxmox node name.
	m.seedNodeDisplayNames(modelNodes)

	// Poll VMs and containers FIRST - this is the most critical data.
	// This happens immediately after starting the storage fallback goroutine,
	// so VM/container polling runs in parallel with (and is not blocked by) storage operations.
	guestErr := m.pollGuestsWithFallback(ctx, instanceName, instanceCfg, client, nodes, nodeEffectiveStatus)
	// Replication is independent of guest-detail availability and the short
	// scheduled cycle. Include fallback/disabled guest monitoring too; a failed
	// guest read must not leave replication frozen until a manual restart.
	m.pollReplicationStatusAsync(instanceName, client, nil)
	if guestErr != nil {
		pollErr = guestErr
		return
	}

	m.maybePollPhysicalDisksAsync(ctx, instanceName, instanceCfg, client, nodes, nodeEffectiveStatus, modelNodes)
	// Note: Physical disk monitoring is now enabled by default with a 5-minute polling interval.
	// Users can explicitly disable it in node settings. Disk data is preserved between polls.

	// Wait for storage fallback to complete (with a short timeout) before using the data.
	// This is non-blocking in the sense that VM/container polling has already completed by now.
	// We give the storage fallback goroutine up to 2 additional seconds to finish if it's still running.
	localStorageByNode := m.awaitStorageFallback(instanceName, storageFallback, 2*time.Second)

	modelNodes = m.applyStorageFallbackAndRecordNodeMetrics(instanceName, client, modelNodes, nodeDiskSources, localStorageByNode)

	// Cluster membership detection runs earlier in this cycle, before the
	// node-state commit, so newly detected identity applies to this poll's
	// nodes rather than the next one's.

	// Update cluster endpoint online status if this is a cluster
	m.updateClusterEndpointStatus(instanceName, instanceCfg, client, modelNodes)

	m.pollStorageAsync(instanceName, instanceCfg, client, nodes)
	m.pollPVEBackupsAsync(instanceName, instanceCfg, client, nodes, nodeEffectiveStatus)
}

func copyFloatPointer(src *float64) *float64 {
	if src == nil {
		return nil
	}
	val := *src
	return &val
}

// matchesDatastoreExclude checks if a datastore name matches any exclusion pattern.
// Patterns can be exact names or wildcards (* for any characters).
// Examples: "exthdd*" matches "exthdd1500gb", "*backup*" matches "my-backup-store"
