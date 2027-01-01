package monitoring

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/rs/zerolog/log"
)

type storageFallback struct {
	mu     sync.Mutex
	byNode map[string]models.Disk
	done   chan struct{}
}

func (s *storageFallback) snapshot() map[string]models.Disk {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]models.Disk, len(s.byNode))
	for k, v := range s.byNode {
		out[k] = v
	}
	return out
}

func (m *Monitor) startStorageFallback(
	ctx context.Context,
	instanceName string,
	instanceCfg *config.PVEInstance,
	client PVEClientInterface,
	nodes []proxmox.Node,
	nodeEffectiveStatus map[string]string,
) *storageFallback {
	sf := &storageFallback{
		byNode: make(map[string]models.Disk),
		done:   make(chan struct{}),
	}

	if !instanceCfg.MonitorStorage {
		close(sf.done)
		return sf
	}

	go func() {
		defer close(sf.done)
		defer recoverFromPanic(fmt.Sprintf("storageFallback-%s", instanceName))

		// Use a short timeout for storage fallback - it's an optimization, not critical
		storageFallbackTimeout := 10 * time.Second
		// Derive timeout from monitor lifecycle context so shutdown can cancel this work.
		parentCtx := m.getRuntimeContext()
		if parentCtx == nil {
			parentCtx = ctx
		}
		if parentCtx == nil {
			parentCtx = context.Background()
		}
		storageCtx, storageCancel := context.WithTimeout(parentCtx, storageFallbackTimeout)
		defer storageCancel()

		_, err := client.GetAllStorage(storageCtx)
		if err != nil {
			if storageCtx.Err() != nil {
				log.Debug().
					Str("instance", instanceName).
					Dur("timeout", storageFallbackTimeout).
					Msg("Storage fallback timed out - continuing without disk fallback data")
			}
			return
		}

		for _, node := range nodes {
			// Check if context was cancelled
			select {
			case <-storageCtx.Done():
				log.Debug().
					Str("instance", instanceName).
					Msg("Storage fallback cancelled - partial data collected")
				return
			default:
			}

			// Skip offline nodes to avoid 595 errors
			// and a silent one, which would use up the time of the rest.
			if nodeEffectiveStatus[node.Node] != "online" || pveNodeSilent(ctx, node.Node) {
				continue
			}

			nodeStorages, err := client.GetStorage(storageCtx, node.Node)
			if err != nil {
				continue
			}

			bestRank := 0
			bestFound := false
			var bestStorage proxmox.Storage
			for _, storage := range nodeStorages {
				// PVE also lists storage this node may not use or could not
				// activate, with zero capacity. That is no disk reading.
				if storage.Total == 0 {
					continue
				}
				if reason, skip := readOnlyFilesystemReason(storage.Type, storage.Total, storage.Used); skip {
					log.Debug().
						Str("node", node.Node).
						Str("storage", storage.Storage).
						Str("type", storage.Type).
						Str("skipReason", reason).
						Uint64("total", storage.Total).
						Uint64("used", storage.Used).
						Msg("Skipping read-only storage while building disk fallback")
					continue
				}

				rank, ok := preferredNodeDiskFallbackRank(storage)
				if !ok {
					continue
				}
				if !bestFound || rank < bestRank || (rank == bestRank && storage.Total > bestStorage.Total) {
					bestRank = rank
					bestStorage = storage
					bestFound = true
				}
			}

			if bestFound {
				disk := models.Disk{
					Total: int64(bestStorage.Total),
					Used:  int64(bestStorage.Used),
					Free:  int64(bestStorage.Available),
					Usage: safePercentage(float64(bestStorage.Used), float64(bestStorage.Total)),
				}
				sf.mu.Lock()
				sf.byNode[node.Node] = disk
				sf.mu.Unlock()
				log.Debug().
					Str("node", node.Node).
					Str("storage", bestStorage.Storage).
					Str("type", bestStorage.Type).
					Int("rank", bestRank).
					Float64("usage", disk.Usage).
					Msg("Using preferred storage for disk metrics fallback")
			}
		}
	}()

	return sf
}

func (m *Monitor) awaitStorageFallback(instanceName string, sf *storageFallback, timeout time.Duration) map[string]models.Disk {
	if sf == nil {
		return nil
	}

	timer := time.NewTimer(timeout)
	defer func() {
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
	}()

	select {
	case <-sf.done:
		// Storage fallback completed normally
	case <-timer.C:
		log.Debug().
			Str("instance", instanceName).
			Msg("Storage fallback still running - proceeding without waiting (disk fallback may be unavailable)")
	}

	return sf.snapshot()
}

func (m *Monitor) applyStorageFallbackAndRecordNodeMetrics(
	instanceName string,
	client PVEClientInterface,
	modelNodes []models.Node,
	nodeDiskSources map[string]string,
	storageFallback map[string]models.Disk,
) []models.Node {
	for i := range modelNodes {
		currentDiskSource := nodeDiskSources[modelNodes[i].Name]
		if disk, exists := storageFallback[modelNodes[i].Name]; exists &&
			(modelNodes[i].Disk.Total == 0 || currentDiskSource == "") {
			modelNodes[i].Disk = disk
			log.Debug().
				Str("node", modelNodes[i].Name).
				Str("previousSource", currentDiskSource).
				Float64("usage", disk.Usage).
				Msg("Applied storage fallback for disk metrics")
		}

		if modelNodes[i].Status == "online" {
			// Record node metrics history only for online nodes
			now := time.Now()
			var nodeNetMetrics *rrdMemCacheEntry
			if client != nil {
				if rrdMetrics, err := m.getNodeRRDMetrics(context.Background(), client, instanceName, modelNodes[i].Name); err == nil {
					nodeNetMetrics = &rrdMetrics
				}
			}

			if !modelNodes[i].CPUUnavailable {
				m.metricsHistory.AddNodeMetric(modelNodes[i].ID, "cpu", modelNodes[i].CPU*100, now)
			}
			if modelNodes[i].Memory.HasKnownUsage() {
				m.metricsHistory.AddNodeMetric(modelNodes[i].ID, "memory", modelNodes[i].Memory.Usage, now)
			}
			diskPercent, hasDiskUsage := unifiedresources.DiskUsagePercent(modelNodes[i].Disk)
			if hasDiskUsage {
				m.metricsHistory.AddNodeMetric(modelNodes[i].ID, "disk", diskPercent, now)
			}
			if temperature := models.PrimaryCPUTemperatureCelsius(modelNodes[i].Temperature); temperature != nil {
				m.metricsHistory.AddNodeMetric(modelNodes[i].ID, "temperature", *temperature, now)
			}
			if nodeNetMetrics != nil {
				if nodeNetMetrics.hasNetIn {
					m.metricsHistory.AddNodeMetric(modelNodes[i].ID, "netin", nodeNetMetrics.netIn, now)
				}
				if nodeNetMetrics.hasNetOut {
					m.metricsHistory.AddNodeMetric(modelNodes[i].ID, "netout", nodeNetMetrics.netOut, now)
				}
			}

			// Also write to persistent store
			if m.metricsStore != nil {
				if !modelNodes[i].CPUUnavailable {
					m.metricsStore.Write("node", modelNodes[i].ID, "cpu", modelNodes[i].CPU*100, now)
				}
				if modelNodes[i].Memory.HasKnownUsage() {
					m.metricsStore.Write("node", modelNodes[i].ID, "memory", modelNodes[i].Memory.Usage, now)
				}
				if hasDiskUsage {
					m.metricsStore.Write("node", modelNodes[i].ID, "disk", diskPercent, now)
				}
				if temperature := models.PrimaryCPUTemperatureCelsius(modelNodes[i].Temperature); temperature != nil {
					m.metricsStore.Write("node", modelNodes[i].ID, "temperature", *temperature, now)
				}
				if nodeNetMetrics != nil {
					if nodeNetMetrics.hasNetIn {
						m.metricsStore.Write("node", modelNodes[i].ID, "netin", nodeNetMetrics.netIn, now)
					}
					if nodeNetMetrics.hasNetOut {
						m.metricsStore.Write("node", modelNodes[i].ID, "netout", nodeNetMetrics.netOut, now)
					}
				}
			}
		}
	}

	// Update state with corrected disk metrics and publish missing nodes to the
	// unified resource registry before evaluating node alerts so startup polls
	// inherit persisted operator maintenance policy.
	m.state.UpdateNodesForInstance(instanceName, modelNodes)
	if m.alertManager != nil {
		m.ensurePVENodesPublishedForAlerts(modelNodes)
		for i := range modelNodes {
			m.alertManager.CheckNode(modelNodes[i])
		}
		// Clean up alerts for nodes that no longer exist
		instanceNodes := make(map[string]bool, len(modelNodes))
		for i := range modelNodes {
			instanceNodes[modelNodes[i].Name] = true
			for _, alias := range modelNodes[i].NativeNameAliases {
				instanceNodes[alias] = true
			}
		}
		m.alertManager.CleanupAlertsForPolledNodes(instanceName, instanceNodes, m.state.GetNodeNames())
	}

	return modelNodes
}

func (m *Monitor) pollStorageAsync(
	ctx context.Context,
	instanceName string,
	instanceCfg *config.PVEInstance,
	client PVEClientInterface,
	nodes []proxmox.Node,
) {
	// Poll storage in background if enabled - storage APIs can be slow (NFS mounts, etc.)
	// so we run this asynchronously to prevent it from causing task timeouts.
	// This is similar to how backup polling runs in the background.
	if !instanceCfg.MonitorStorage {
		return
	}

	m.storagePollMu.Lock()
	if m.storagePollInFlight == nil {
		m.storagePollInFlight = make(map[string]bool)
	}
	if m.storagePollInFlight[instanceName] {
		m.storagePollMu.Unlock()
		log.Debug().
			Str("instance", instanceName).
			Msg("Skipping PVE storage poll because a previous storage poll is still in flight")
		return
	}
	m.storagePollInFlight[instanceName] = true
	m.storagePollMu.Unlock()

	go func(inst string, pveClient PVEClientInterface, nodeList []proxmox.Node) {
		defer func() {
			m.storagePollMu.Lock()
			delete(m.storagePollInFlight, inst)
			m.storagePollMu.Unlock()
		}()
		defer recoverFromPanic(fmt.Sprintf("pollStorageWithNodes-%s", inst))

		// Use a generous timeout for storage polling - it's not blocking the main task
		storageTimeout := 60 * time.Second
		// Use monitor lifecycle context so shutdown can interrupt detached async polling.
		parentCtx := m.getRuntimeContext()
		if parentCtx == nil {
			parentCtx = context.Background()
		}
		// The poll's own deadline does not apply, but what it learned does.
		parentCtx = context.WithValue(parentCtx, pvePollReadsContextKey{}, ctx.Value(pvePollReadsContextKey{}))
		storageCtx, storageCancel := context.WithTimeout(parentCtx, storageTimeout)
		defer storageCancel()

		m.pollStorageWithNodes(storageCtx, inst, pveClient, nodeList)
	}(instanceName, client, nodes)
}
