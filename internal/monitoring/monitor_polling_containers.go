package monitoring

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring/errors"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/rs/zerolog/log"
)

func (m *Monitor) collectContainersWithNodes(ctx context.Context, instanceName string, prevGuests previousGuestContext, retention *guestRetention, client PVEClientInterface, nodes []proxmox.Node, nodeEffectiveStatus map[string]string) []models.Container {
	startTime := time.Now()

	// Channel to collect container results from each node
	type nodeResult struct {
		node             string
		containers       []models.Container
		templateSubjects map[string]struct{}
		templates        []guestPlacement
		err              error
	}

	resultChan := make(chan nodeResult, len(nodes))
	var wg sync.WaitGroup
	var panics pollPanics

	// Count online nodes for logging
	onlineNodes := 0
	for _, node := range nodes {
		if nodeEffectiveStatus[node.Node] == "online" {
			onlineNodes++
		}
	}

	prevContainerIsOCI := prevGuests.containerOCIByVMID

	log.Debug().
		Str("instance", instanceName).
		Int("totalNodes", len(nodes)).
		Int("onlineNodes", onlineNodes).
		Msg("Starting parallel container polling")

	// Launch a goroutine for each online node
	for _, node := range nodes {
		// Skip offline nodes
		if nodeEffectiveStatus[node.Node] != "online" {
			log.Debug().
				Str("node", node.Node).
				Str("status", node.Status).
				Msg("Skipping offline node for container polling")
			continue
		}

		wg.Add(1)
		go func(n proxmox.Node) {
			defer wg.Done()
			defer panics.capture()

			nodeStart := time.Now()

			// Fetch containers for this node
			containers, err := readPVENodeGuestList(ctx, n.Node, client.GetContainers)
			if err != nil {
				monErr := errors.NewMonitorError(errors.ErrorTypeAPI, "get_containers", instanceName, err).WithNode(n.Node)
				log.Error().Err(monErr).Str("node", n.Node).Msg("failed to get containers")
				notePVEReadFailure(ctx, "pve_containers", instanceName, n.Node, err)
				resultChan <- nodeResult{node: n.Node, err: err}
				return
			}

			vmIDs := make([]int, 0, len(containers))
			for _, ct := range containers {
				if ct.Template == 1 {
					continue
				}
				vmIDs = append(vmIDs, int(ct.VMID))
			}

			rootUsageOverrides := m.collectContainerRootUsage(ctx, client, n.Node, vmIDs)

			var nodeContainers []models.Container
			nodeTemplateSubjects := make(map[string]struct{})

			// Process each container
			for _, container := range containers {
				// Skip templates
				if container.Template == 1 {
					if key := pveBackupTemplateSubjectKey(instanceName, "lxc", n.Node, int(container.VMID)); key != "" {
						nodeTemplateSubjects[key] = struct{}{}
					}
					continue
				}

				// Parse tags
				var tags []string
				if container.Tags != "" {
					tags = strings.Split(container.Tags, ";")
				}

				// Generate canonical guest ID: instance:node:vmid
				guestID := makeGuestID(instanceName, n.Node, int(container.VMID))

				sampleTime := time.Now()
				counterObservedAt := observedAtOr(container.ObservedAt, sampleTime)
				currentMetrics := IOMetrics{
					DiskRead:     int64(container.DiskRead),
					DiskWrite:    int64(container.DiskWrite),
					NetworkIn:    int64(container.NetIn),
					NetworkOut:   int64(container.NetOut),
					Timestamp:    counterObservedAt,
					Presence:     pveCounterPresence(container.IOCounters),
					ObservedAt:   counterObservationTimes(counterObservedAt),
					SourceUptime: uint64(container.Uptime),
				}
				statusSnapshot := (*proxmox.Container)(nil)
				if container.Status == "running" {
					statusSnapshot = m.fetchContainerStatusSnapshot(
						ctx,
						client,
						instanceName,
						n.Node,
						container.Name,
						int(container.VMID),
					)
					currentMetrics = mergeContainerRuntimeCounters(currentMetrics, statusSnapshot)
				}
				diskReadRate, diskWriteRate, netInRate, netOutRate := m.rateTracker.CalculateRates(
					makeGuestRateKey(instanceName, "lxc", int(container.VMID)),
					currentMetrics,
				)
				diskReadValue, diskWriteValue, networkInValue, networkOutValue, rateValidity := guestRateValues(
					diskReadRate,
					diskWriteRate,
					netInRate,
					netOutRate,
				)

				// Set CPU to 0 for non-running containers
				cpuUsage := pveGuestCPU(container.CPU)
				if container.Status != "running" {
					cpuUsage = 0
				}

				memTotal, memUsed, memorySource, guestRaw := m.calculateLXCMemory(proxmox.ClusterResource{
					Type:   "lxc",
					Node:   n.Node,
					Name:   container.Name,
					Status: container.Status,
					VMID:   int(container.VMID),
					MaxMem: container.MaxMem,
					Mem:    container.Mem,
				})
				agentHost, hasAgent := prevGuests.hostAgentsByVMID[guestID]
				memTotal, memUsed, memorySource = preferLinkedAgentLXCMemory(
					container.Status,
					memTotal,
					memUsed,
					memorySource,
					&guestRaw,
					agentHost,
					hasAgent,
				)
				previousMemory := m.previousGuestSnapshot(instanceName, "lxc", n.Node, int(container.VMID))
				memUsed, memorySource, _ = stabilizeGuestLowTrustMemory(
					previousMemory,
					container.Status,
					memorySource,
					memTotal,
					memUsed,
					sampleTime,
					false,
				)

				memTotalBytes := clampToInt64(memTotal)
				memUsedBytes := clampToInt64(memUsed)
				if memTotalBytes > 0 && memUsedBytes > memTotalBytes {
					memUsedBytes = memTotalBytes
				}
				memFreeBytes := memTotalBytes - memUsedBytes
				if memFreeBytes < 0 {
					memFreeBytes = 0
				}
				memUsagePercent := safePercentage(float64(memUsedBytes), float64(memTotalBytes))
				memory := models.UnavailableMemory(memTotalBytes)
				if CanonicalMemorySource(memorySource) != "unavailable" {
					memory = models.Memory{
						Total: memTotalBytes,
						Used:  memUsedBytes,
						Free:  memFreeBytes,
						Usage: memUsagePercent,
					}
				}
				// The cluster path's provenance builder owns state, source and
				// observation time here too, so a node polled through this
				// fallback does not read as freshness unknown.
				memory.Observation = m.guestMemoryObservation(instanceName, "lxc", n.Node, int(container.VMID), memory, guestMemoryObservationContext{
					source: memorySource, providerObservedAt: counterObservedAt,
					previous: previousMemory, linkedAgent: agentHost,
				}, time.Now())

				diskTotalBytes := clampToInt64(container.MaxDisk)
				diskUsedBytes := clampToInt64(container.Disk)
				if diskTotalBytes > 0 && diskUsedBytes > diskTotalBytes {
					diskUsedBytes = diskTotalBytes
				}
				diskFreeBytes := diskTotalBytes - diskUsedBytes
				if diskFreeBytes < 0 {
					diskFreeBytes = 0
				}
				diskUsagePercent := safePercentage(float64(diskUsedBytes), float64(diskTotalBytes))

				// Create container model
				modelContainer := models.Container{
					ID:         guestID,
					VMID:       int(container.VMID),
					GuestUID:   strings.TrimSpace(container.UID),
					GuestRTime: container.RTime,
					Name:       container.Name,
					Node:       n.Node,
					Pool:       strings.TrimSpace(container.Pool),
					Instance:   instanceName,
					Status:     container.Status,
					Type:       "lxc",
					CPU:        cpuUsage,
					CPUs:       int(container.CPUs),
					Memory:     memory,
					Disk: models.Disk{
						Total: diskTotalBytes,
						Used:  diskUsedBytes,
						Free:  diskFreeBytes,
						Usage: diskUsagePercent,
					},
					NetworkIn:      networkInValue,
					NetworkOut:     networkOutValue,
					DiskRead:       diskReadValue,
					DiskWrite:      diskWriteValue,
					IORateValidity: rateValidity,
					Uptime:         int64(container.Uptime),
					Template:       container.Template == 1,
					LastSeen:       sampleTime,
					Tags:           tags,
				}

				if prevContainerIsOCI[modelContainer.VMID] {
					modelContainer.IsOCI = true
					modelContainer.Type = "oci"
				}

				if override, ok := rootUsageOverrides[int(container.VMID)]; ok {
					overrideUsed := clampToInt64(override.Used)
					overrideTotal := clampToInt64(override.Total)

					if overrideUsed > 0 && (modelContainer.Disk.Used == 0 || overrideUsed < modelContainer.Disk.Used) {
						modelContainer.Disk.Used = overrideUsed
					}

					if overrideTotal > 0 {
						modelContainer.Disk.Total = overrideTotal
					}

					if modelContainer.Disk.Total > 0 && modelContainer.Disk.Used > modelContainer.Disk.Total {
						modelContainer.Disk.Used = modelContainer.Disk.Total
					}

					modelContainer.Disk.Free = modelContainer.Disk.Total - modelContainer.Disk.Used
					if modelContainer.Disk.Free < 0 {
						modelContainer.Disk.Free = 0
					}

					modelContainer.Disk.Usage = safePercentage(float64(modelContainer.Disk.Used), float64(modelContainer.Disk.Total))
				}

				m.enrichContainerMetadata(
					ctx,
					client,
					instanceName,
					n.Node,
					&modelContainer,
					statusSnapshot,
				)
				m.enrichContainerWithAgentLXCFilesystems(
					instanceName,
					n.Node,
					&modelContainer,
					sampleTime,
				)

				// Zero out metrics for non-running containers
				if container.Status != "running" {
					modelContainer.CPU = 0
					modelContainer.Memory.Usage = 0
					modelContainer.Disk.Usage = 0
					modelContainer.NetworkIn = 0
					modelContainer.NetworkOut = 0
					modelContainer.DiskRead = 0
					modelContainer.DiskWrite = 0
					modelContainer.IORateValidity = models.IORateValidity{
						Explicit:   true,
						DiskRead:   true,
						DiskWrite:  true,
						NetworkIn:  true,
						NetworkOut: true,
					}
				}

				stagePVEGuestEffect(ctx, func() {
					m.recordGuestSnapshot(instanceName, modelContainer.Type, n.Node, int(container.VMID), GuestMemorySnapshot{
						Name:           modelContainer.Name,
						Status:         modelContainer.Status,
						RetrievedAt:    modelContainer.LastSeen,
						MemorySource:   memorySource,
						FallbackReason: guestMemoryFallbackReason(memorySource),
						Memory:         modelContainer.Memory,
						Raw:            guestRaw,
					})

					// Check alerts
					m.alertManager.CheckGuest(modelContainer, instanceName)
				})
				nodeContainers = append(nodeContainers, modelContainer)
			}

			nodeDuration := time.Since(nodeStart)
			log.Debug().
				Str("node", n.Node).
				Int("containers", len(nodeContainers)).
				Dur("duration", nodeDuration).
				Msg("Node container polling completed")

			var templates []guestPlacement
			if retention != nil && len(nodeTemplateSubjects) > 0 {
				for i := range containers {
					g := &containers[i]
					if g.Template == 1 {
						templates = append(templates, guestPlacement{int(g.VMID), "lxc", g.UID})
					}
				}
			}
			resultChan <- nodeResult{node: n.Node, containers: nodeContainers, templateSubjects: nodeTemplateSubjects, templates: templates}
		}(node)
	}

	// Close channel when all goroutines complete
	go func() {
		wg.Wait()
		close(resultChan)
	}()

	// Collect results from all nodes
	var allContainers []models.Container
	lxcTemplateSubjects := make(map[string]struct{})
	successfulNodes := 0
	failedNodes := 0
	failedNodeNames := make(map[string]struct{})

	for result := range resultChan {
		if result.err != nil {
			failedNodes++
			failedNodeNames[result.node] = struct{}{}
		} else {
			successfulNodes++
			if retention != nil {
				delete(retention.containers, result.node)
				retention.templates = append(retention.templates, result.templates...)
			}
			allContainers = append(allContainers, result.containers...)
			for key := range result.templateSubjects {
				lxcTemplateSubjects[key] = struct{}{}
			}
		}
	}
	panics.rethrow()
	if failedNodes == 0 && successfulNodes > 0 {
		stagePVEGuestEffect(ctx, func() { m.updatePVEBackupTemplateSubjectsForType(instanceName, "lxc", lxcTemplateSubjects) })
	}

	preservedContainers := 0
	if retention == nil && len(failedNodeNames) > 0 {
		_, retained := m.retainedGuestsForFailedNodes(instanceName, failedNodeNames, prevGuests)
		allContainers = append(allContainers, retained...)
		preservedContainers = len(retained)
	}
	if preservedContainers > 0 {
		log.Warn().
			Str("instance", instanceName).
			Int("preservedContainers", preservedContainers).
			Int("failedNodes", failedNodes).
			Msg("Preserved prior containers for nodes whose enumeration failed")
	}

	// Check Docker presence for containers that need it (new, restarted, started)
	allContainers = m.CheckContainersForDocker(ctx, allContainers)
	m.CollectProxmoxGuestDockerInventory(ctx, allContainers)

	// Record guest metrics history for running containers (enables sparkline/trends view)
	if !shouldSkipNativeMockStateMetricWrites() {
		now := time.Now()
		stagePVEGuestEffect(ctx, func() {
			for _, ct := range allContainers {
				if !guestObservedInCycle(ct.LastSeen, startTime) {
					continue
				}
				if ct.Status != "running" {
					continue
				}
				diskRead, diskWrite, networkIn, networkOut := guestHistoryRates(
					ct.DiskRead,
					ct.DiskWrite,
					ct.NetworkIn,
					ct.NetworkOut,
					ct.IORateValidity,
				)
				m.recordGuestMetric(
					"container",
					ct.ID,
					unifiedresources.ProxmoxGuestCPUPercent(ct.CPU),
					historyMemoryUsage(ct.Memory),
					historyMemoryUsed(ct.Memory),
					ct.Disk.Usage,
					diskRead,
					diskWrite,
					networkIn,
					networkOut,
					now,
				)
			}
		})
	}

	duration := time.Since(startTime)
	log.Debug().
		Str("instance", instanceName).
		Int("totalContainers", len(allContainers)).
		Int("successfulNodes", successfulNodes).
		Int("failedNodes", failedNodes).
		Dur("duration", duration).
		Msg("Parallel container polling completed")

	return allContainers
}

// pollContainersWithNodes retains the focused single-kind polling entry point
// used by tests and maintenance callers. The production guest cycle uses
// collectContainersWithNodes and publishes both guest kinds atomically.
func (m *Monitor) pollContainersWithNodes(ctx context.Context, instanceName string, clusterName string, isCluster bool, client PVEClientInterface, nodes []proxmox.Node, nodeEffectiveStatus map[string]string) {
	previous := m.previousGuestContextForInstance(instanceName)
	retention := newGuestRetention(nodeEffectiveStatus)
	containers := m.collectContainersWithNodes(ctx, instanceName, previous, retention, client, nodes, nodeEffectiveStatus)
	_, containers = m.retainUnobservedGuests(instanceName, retention, previous, nil, containers)
	m.state.UpdateContainersForInstance(instanceName, containers)
}

// pollStorageWithNodes polls storage from all nodes in parallel using goroutines
