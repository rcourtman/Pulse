package monitoring

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/rs/zerolog/log"
)

func zfsMonitoringEnabledFromEnv() bool {
	raw, ok := os.LookupEnv("PULSE_DISABLE_ZFS_MONITORING")
	if !ok {
		return true
	}

	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		log.Warn().
			Str("env", "PULSE_DISABLE_ZFS_MONITORING").
			Msg("Ignoring empty value; ZFS monitoring remains enabled by default")
		return true
	}

	disabled, err := strconv.ParseBool(trimmed)
	if err != nil {
		log.Warn().
			Err(err).
			Str("env", "PULSE_DISABLE_ZFS_MONITORING").
			Str("value", raw).
			Msg("Invalid boolean value; ZFS monitoring remains enabled by default")
		return true
	}

	return !disabled
}

// zfsDataErrorCount reads the "errors:" line of `zpool status`, which Proxmox
// passes on unchanged: "No known data errors", or for example
// "3 data errors, use '-v' for a list".
func zfsDataErrorCount(errors string) (int64, bool) {
	trimmed := strings.TrimSpace(errors)
	if strings.EqualFold(trimmed, "No known data errors") {
		return 0, true
	}
	count, rest, ok := strings.Cut(trimmed, " ")
	if !ok || !strings.HasPrefix(rest, "data error") {
		return 0, false
	}
	n, err := strconv.ParseInt(count, 10, 64)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

func convertPoolInfoToModel(poolInfo *proxmox.ZFSPoolInfo) *models.ZFSPool {
	if poolInfo == nil {
		return nil
	}

	// Use the converter from the proxmox package
	proxmoxPool := poolInfo.ConvertToModelZFSPool()

	// Convert to our internal model
	modelPool := &models.ZFSPool{
		Name:           proxmoxPool.Name,
		State:          proxmoxPool.State,
		Status:         proxmoxPool.Status,
		Scan:           proxmoxPool.Scan,
		ReadErrors:     proxmoxPool.ReadErrors,
		WriteErrors:    proxmoxPool.WriteErrors,
		ChecksumErrors: proxmoxPool.ChecksumErrors,
		Devices:        make([]models.ZFSDevice, 0, len(proxmoxPool.Devices)),
		DetailsRead:    poolInfo.State != "", // Only the detail request reports it.
	}
	modelPool.DataErrors, modelPool.DataErrorsRead = zfsDataErrorCount(proxmoxPool.Errors)

	// Convert devices
	for _, dev := range proxmoxPool.Devices {
		modelPool.Devices = append(modelPool.Devices, models.ZFSDevice{
			Name:           dev.Name,
			Type:           dev.Type,
			State:          dev.State,
			ReadErrors:     dev.ReadErrors,
			WriteErrors:    dev.WriteErrors,
			ChecksumErrors: dev.ChecksumErrors,
			Message:        dev.Message,
		})
	}

	return modelPool
}

func matchZFSPoolForStorage(storage models.Storage, zfsPoolMap map[string]*models.ZFSPool) *models.ZFSPool {
	if len(zfsPoolMap) == 0 {
		return nil
	}

	// An inherently shared/remote storage (NFS, CIFS, PBS, RBD, ...) is never
	// backed by a node-local ZFS pool. Without this gate the sole-pool fallback
	// below attaches the pool to every storage on a single-pool node, so one
	// degraded device raises a duplicate alert per NFS/PBS storage (#1731).
	if isInherentlySharedStorageType(storage.Type) {
		return nil
	}
	// LVM and btrfs storage has its own volume manager. A default ext4 install
	// with one extra ZFS pool would otherwise show local-lvm as degraded
	// whenever that unrelated pool is.
	switch strings.ToLower(strings.TrimSpace(storage.Type)) {
	case "lvm", "lvmthin", "btrfs":
		return nil
	case "zfs", "esxi":
		// PVE calls a local pool "zfspool". "zfs" is ZFS over iSCSI, whose pool
		// is on the iSCSI server, and "esxi" reads the disks of an ESXi host.
		return nil
	}

	normalizedPools := make(map[string]*models.ZFSPool, len(zfsPoolMap))
	var solePool *models.ZFSPool
	for name, pool := range zfsPoolMap {
		normalized := strings.ToLower(strings.Trim(strings.TrimSpace(name), "/"))
		if normalized == "" || pool == nil {
			continue
		}
		normalizedPools[normalized] = pool
		solePool = pool
	}

	lookupCandidate := func(candidate string) *models.ZFSPool {
		normalized := strings.ToLower(strings.Trim(strings.TrimSpace(candidate), "/"))
		if normalized == "" {
			return nil
		}
		if pool, ok := normalizedPools[normalized]; ok {
			return pool
		}
		if idx := strings.Index(normalized, "/"); idx > 0 {
			if pool, ok := normalizedPools[normalized[:idx]]; ok {
				return pool
			}
		}
		return nil
	}

	// Proxmox names the pool of a zfspool storage. When that pool is not there
	// (not imported, for example), another pool's health says nothing about it.
	if strings.EqualFold(strings.TrimSpace(storage.Type), "zfspool") && strings.TrimSpace(storage.Pool) != "" {
		return lookupCandidate(storage.Pool)
	}

	candidates := []string{
		storage.Pool,
		storage.Name,
		storage.Path,
	}

	trimmedPath := strings.Trim(strings.TrimSpace(storage.Path), "/")
	if trimmedPath != "" {
		candidates = append(candidates, trimmedPath)
		if idx := strings.Index(trimmedPath, "/"); idx > 0 {
			candidates = append(candidates, trimmedPath[:idx])
		}
	}

	normalizedName := strings.TrimSpace(storage.Name)
	if strings.HasSuffix(strings.ToLower(normalizedName), "-zfs") {
		candidates = append(candidates, strings.TrimSuffix(normalizedName, "-zfs"))
		candidates = append(candidates, strings.TrimSuffix(normalizedName, "-ZFS"))
	}

	for _, candidate := range candidates {
		if pool := lookupCandidate(candidate); pool != nil {
			return pool
		}
	}

	if len(normalizedPools) != 1 {
		return nil
	}
	// A folder names no pool. It is on the only one when its path runs through
	// the pool's name, or when that is rpool, which Proxmox creates when its own
	// disk is ZFS. Otherwise "local" on ext4 would take on an unrelated pool.
	if strings.EqualFold(strings.TrimSpace(storage.Type), "dir") {
		for name := range normalizedPools {
			if name != "rpool" && !slices.Contains(strings.Split(strings.ToLower(trimmedPath), "/"), name) {
				return nil
			}
		}
	}
	return solePool
}

func mergeLinkedHostZFSDatasets(
	pools map[string]*models.ZFSPool,
	host *models.Host,
) {
	if host == nil {
		return
	}
	for _, reported := range host.ZFSPools {
		name := strings.TrimSpace(reported.Name)
		if name == "" || len(reported.Datasets) == 0 {
			continue
		}
		pool := pools[name]
		if pool == nil {
			for candidateName, candidate := range pools {
				if strings.EqualFold(strings.TrimSpace(candidateName), name) {
					pool = candidate
					break
				}
			}
		}
		if pool == nil {
			pool = &models.ZFSPool{
				Name:    name,
				State:   "UNKNOWN",
				Status:  "Dataset inventory available",
				Scan:    "none",
				Devices: []models.ZFSDevice{},
			}
			pools[name] = pool
		}
		pool.Datasets = append([]models.ZFSDataset(nil), reported.Datasets...)
	}
}

// A hung mount can block the whole node list. Ask about configured stores
// separately through the same client. Bound both the time lost to one mount
// and the extra pressure on a cluster when several nodes time out together.
func recoverStorageReadings(ctx context.Context, client PVEClientInterface, node string, catalog []proxmox.Storage, slots chan struct{}) []proxmox.Storage {
	reader, ok := client.(interface {
		GetStorageStatus(context.Context, string, string) (proxmox.Storage, error)
	})
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var rows []proxmox.Storage
	for _, cfg := range catalog {
		if clusterStorageRestrictedToOtherNodes(cfg.Nodes, node) {
			continue
		}
		select {
		case <-ctx.Done():
			return rows
		case slots <- struct{}{}:
		}
		if ctx.Err() != nil {
			<-slots
			return rows
		}
		readCtx, stop := context.WithTimeout(ctx, 3*time.Second)
		row, err := reader.GetStorageStatus(readCtx, node, cfg.Storage)
		valid := err == nil && readCtx.Err() == nil
		stop()
		<-slots
		if !valid {
			continue
		}
		if row.Type == "" {
			row.Type = cfg.Type
		}
		if row.Content == "" {
			row.Content = cfg.Content
		}
		rows = append(rows, row)
	}
	return rows
}

// A node that already left this poll without an answer gets one short routed
// read and one short try at its own address, because the other nodes' storage is
// published only when every node is done.
const (
	silentNodeRoutedStorageTimeout = 5 * time.Second
	silentNodeStorageTimeout       = 20 * time.Second
)

func (m *Monitor) pollStorageWithNodes(ctx context.Context, instanceName string, client PVEClientInterface, nodes []proxmox.Node) {
	startTime := time.Now()

	instanceCfg := m.getInstanceConfig(instanceName)
	nodes = filterPVENodesForInstance(instanceCfg, nodes)

	// Determine the storage instance name - use cluster name for clustered setups
	// This must match what is set in each storage item's Instance field
	storageInstanceName := instanceName
	if instanceCfg != nil && instanceCfg.IsCluster && instanceCfg.ClusterName != "" {
		storageInstanceName = m.pveNodeIdentityScope(instanceName, instanceCfg)
	}

	// Get cluster storage configuration first (single call)
	clusterStorages, err := client.GetAllStorage(ctx)
	clusterStorageAvailable := err == nil
	if err != nil {
		// Provide detailed context about cluster health issues
		if strings.Contains(err.Error(), "no healthy nodes available") {
			log.Warn().
				Err(err).
				Str("instance", instanceName).
				Msg("Cluster health check shows no healthy endpoints - continuing with direct node storage polling. Check network connectivity and API accessibility from Pulse to each cluster node.")
		} else {
			log.Warn().
				Err(err).
				Str("instance", instanceName).
				Msg("Failed to get cluster storage config - will continue with node storage only")
		}
	}

	// PVE always lists its built-in "local" storage, so an empty list means this
	// account may not see the configuration, not that every storage was removed.
	clusterConfigRead := clusterStorageAvailable && len(clusterStorages) > 0

	// Create a map for quick lookup of cluster storage config
	clusterStorageMap := make(map[string]proxmox.Storage)
	cephDetected := false
	if clusterStorageAvailable {
		for _, cs := range clusterStorages {
			clusterStorageMap[cs.Storage] = cs
			if !cephDetected && isCephStorageType(cs.Type) {
				cephDetected = true
			}
		}
	}

	// Channel to collect storage results from each node
	type nodeResult struct {
		node    string
		storage []models.Storage
		partial bool
		err     error
	}

	statusSlots := make(chan struct{}, 4)
	resultChan := make(chan nodeResult, len(nodes))
	var wg sync.WaitGroup
	var panics pollPanics

	// Count online nodes for logging
	onlineNodes := 0
	for _, node := range nodes {
		if node.Status == "online" {
			onlineNodes++
		}
	}

	log.Debug().
		Str("instance", instanceName).
		Int("totalNodes", len(nodes)).
		Int("onlineNodes", onlineNodes).
		Msg("Starting parallel storage polling")

	// Keep the last row per storage ID as before, but index the detached
	// snapshot instead of copying each Storage into the map.
	priorStorage := m.state.GetStorageForInstance(storageInstanceName)
	existingStorageByID := make(map[string]int, len(priorStorage))
	for i := range priorStorage {
		existingStorageByID[priorStorage[i].ID] = i
	}
	// Build membership from the deduplicated rows before starting workers.
	// An empty result then needs one lookup, not a scan of the whole instance.
	nodesWithExistingStorage := make(map[string]struct{}, len(nodes))
	for _, i := range existingStorageByID {
		nodesWithExistingStorage[priorStorage[i].Node] = struct{}{}
	}

	// Track which nodes we successfully polled
	polledNodes := make(map[string]bool)
	enableZFSMonitoring := zfsMonitoringEnabledFromEnv()

	// Launch a goroutine for each online node
	for _, node := range nodes {
		// Skip offline nodes but preserve their existing storage data
		if node.Status != "online" {
			log.Debug().
				Str("node", node.Node).
				Str("status", node.Status).
				Msg("Skipping offline node for storage polling - preserving existing data")
			continue
		}

		wg.Add(1)
		go func(n proxmox.Node) {
			defer wg.Done()
			defer panics.capture()

			nodeStart := time.Now()

			// Fetch storage for this node
			listCtx, routedCtx := ctx, ctx
			if pveNodeSilent(ctx, n.Node) {
				var cancelNode, cancelRouted context.CancelFunc
				listCtx, cancelNode = context.WithTimeout(ctx, silentNodeStorageTimeout)
				defer cancelNode()
				routedCtx, cancelRouted = context.WithTimeout(listCtx, silentNodeRoutedStorageTimeout)
				defer cancelRouted()
			}
			nodeStorage, err := client.GetStorage(routedCtx, n.Node)
			partial := false
			if err != nil && ctx.Err() == nil {
				// A routed timeout can mean a slow route OR a stuck mount. Give
				// the direct list its normal budget while collecting individual
				// readings in case that list also hangs. Never publish both.
				var readings []proxmox.Storage
				var recovery sync.WaitGroup
				readCtx, cancel := context.WithCancel(listCtx)
				if clusterConfigRead && isStorageQueryTimeoutError(err) {
					recovery.Go(func() {
						defer panics.capture()
						readings = recoverStorageReadings(readCtx, client, n.Node, clusterStorages, statusSlots)
					})
				}
				if shouldAttemptFallback(err) {
					if rows, ferr := m.fetchNodeStorageFallback(listCtx, instanceCfg, n.Node); ferr == nil && len(rows) > 0 {
						cancel()
						log.Warn().Str("instance", instanceName).Str("node", n.Node).Err(err).
							Msg("Primary storage query failed; using direct node fallback")
						nodeStorage, err = rows, nil
					} else if ferr != nil {
						log.Warn().Str("instance", instanceName).Str("node", n.Node).Err(ferr).
							Msg("Storage fallback to direct node query failed")
					}
				}
				recovery.Wait()
				cancel()
				if err != nil && len(readings) > 0 {
					log.Warn().Str("instance", instanceName).Str("node", n.Node).Int("recovered", len(readings)).
						Msg("Storage list timed out; refreshed individual stores and kept unread readings")
					nodeStorage, partial, err = readings, true, nil
				}
			}
			if err != nil {
				// Handle timeout gracefully - unavailable storage (e.g., NFS mounts) can cause this
				if isStorageQueryTimeoutError(err) {
					log.Warn().
						Str("node", n.Node).
						Str("instance", instanceName).
						Msg("Storage query timed out - likely due to unavailable storage mounts. Preserving existing storage data for this node.")
					// Send an error result so the node is marked as failed and preservation logic works
					resultChan <- nodeResult{node: n.Node, err: err}
					return
				}
				// For other errors, log as error
				log.Error().
					Err(err).
					Str("node", n.Node).
					Str("instance", instanceName).
					Msg("Failed to get node storage - check API permissions")
				resultChan <- nodeResult{node: n.Node, err: err}
				return
			}

			var nodeStorageList []models.Storage

			// Get ZFS pool status for this node if any storage is ZFS
			// This is now production-ready with proper API integration
			var zfsPoolMap = make(map[string]*models.ZFSPool)
			zfsUnread := false

			if enableZFSMonitoring {
				// Always fetch ZFS pool details when ZFS monitoring is enabled (it
				// is gated by PULSE_DISABLE_ZFS_MONITORING and returns empty quickly
				// on non-ZFS nodes). We cannot tell whether a dir-type storage is
				// backed by a ZFS dataset without the pool list, so a prior
				// "only fetch when a zfs-type storage exists" gate hid ZFS health
				// for dir storages on ZFS dataset paths.
				if poolInfos, err := client.GetZFSPoolsWithDetails(ctx, n.Node); err == nil {
					log.Debug().
						Str("node", n.Node).
						Int("pools", len(poolInfos)).
						Msg("Successfully fetched ZFS pool details")

					// Convert to our model format
					for _, poolInfo := range poolInfos {
						modelPool := convertPoolInfoToModel(&poolInfo)
						if modelPool != nil {
							zfsPoolMap[poolInfo.Name] = modelPool
						}
					}
				} else {
					zfsUnread = true
					// Log but don't fail - ZFS monitoring is optional
					log.Debug().
						Err(err).
						Str("node", n.Node).
						Str("instance", instanceName).
						Msg("Could not get ZFS pool status (may require additional permissions)")
				}
			}
			mergeLinkedHostZFSDatasets(
				zfsPoolMap,
				m.linkedHostForNode(instanceName, n.Node, n.Node),
			)

			// Process each storage
			for _, storage := range nodeStorage {
				if reason, skip := readOnlyFilesystemReason(storage.Type, storage.Total, storage.Used); skip {
					log.Debug().
						Str("node", n.Node).
						Str("storage", storage.Storage).
						Str("type", storage.Type).
						Str("skipReason", reason).
						Uint64("total", storage.Total).
						Uint64("used", storage.Used).
						Msg("Skipping read-only storage mount")
					continue
				}

				// Get cluster config for this storage
				clusterConfig, hasClusterConfig := clusterStorageMap[storage.Storage]

				// PVE's per-node endpoint returns every storage in the datacenter
				// config, including ones this node is not allowed to use (those come
				// back enabled:0/active:0). Honour the datacenter "nodes" restriction
				// so a storage limited to other nodes does not show up here as an
				// offline entry (#1645). A storage with no restriction is still
				// ingested even when disabled, so globally disabled storages keep
				// showing up as disabled.
				if hasClusterConfig && clusterStorageRestrictedToOtherNodes(clusterConfig.Nodes, n.Node) {
					log.Debug().
						Str("instance", instanceName).
						Str("node", n.Node).
						Str("storage", storage.Storage).
						Str("restrictedTo", clusterConfig.Nodes).
						Msg("Skipping storage not assigned to this node by the datacenter node restriction")
					continue
				}

				// Create storage ID
				var storageID string
				if instanceName == n.Node {
					storageID = fmt.Sprintf("%s-%s", n.Node, storage.Storage)
				} else {
					storageID = fmt.Sprintf("%s-%s-%s", instanceName, n.Node, storage.Storage)
				}

				// Determine if shared - check multiple sources:
				// 1. Per-node API returns shared flag directly
				// 2. Cluster config API also has shared flag (if available)
				// 3. Some storage types are inherently cluster-wide even if flags aren't set
				shared := storage.Shared == 1 ||
					(hasClusterConfig && clusterConfig.Shared == 1) ||
					isInherentlySharedStorageType(storage.Type)

				// Create storage model
				// Initialize Enabled/Active from per-node API response
				// Use storageInstanceName (cluster name when clustered) to match node ID format
				modelStorage := models.Storage{
					ID:       storageID,
					Name:     storage.Storage,
					Node:     n.Node,
					Instance: storageInstanceName,
					Type:     storage.Type,
					Status:   "available",
					Pool:     storage.Pool,
					Path:     storage.Path,
					Total:    int64(storage.Total),
					Used:     int64(storage.Used),
					Free:     int64(storage.Available),
					Usage:    safePercentage(float64(storage.Used), float64(storage.Total)),
					Content:  sortContent(storage.Content),
					Shared:   shared,
					Enabled:  storage.Enabled == 1,
					Active:   storage.Active == 1,
					LastSeen: startTime.UTC(),

					ZFSUnread: zfsUnread,
				}

				if hasClusterConfig {
					if nodes := parseClusterStorageNodes(clusterConfig.Nodes); len(nodes) > 0 {
						modelStorage.Nodes = nodes
					}
					if modelStorage.Pool == "" && clusterConfig.Pool != "" {
						modelStorage.Pool = clusterConfig.Pool
					}
					if modelStorage.Path == "" && clusterConfig.Path != "" {
						modelStorage.Path = clusterConfig.Path
					}
				}

				// Attach ZFS pool status whenever the storage name or dataset path
				// resolves to a known pool, including dir-type storages backed by a
				// ZFS dataset (not just zfspool/zfs/local-zfs types).
				if pool := matchZFSPoolForStorage(modelStorage, zfsPoolMap); pool != nil {
					modelStorage.ZFSPool = pool
				}

				// Override with cluster config if available, but only when the
				// cluster metadata explicitly carries those flags. Some storage
				// types (notably PBS) omit enabled/active, and forcing them to 0
				// would make us skip backup polling even though the node reports
				// the storage as available.
				if hasClusterConfig {
					// Cluster metadata is inconsistent across storage types; PBS storages often omit
					// enabled/active entirely (decode as zero). To avoid marking usable storages as
					// disabled, only override when the cluster explicitly sets the flag to 1.
					if clusterConfig.Enabled == 1 {
						modelStorage.Enabled = true
					}
					if clusterConfig.Active == 1 {
						modelStorage.Active = true
					}
				}

				// Determine status based on enabled/active flags
				// Priority: disabled storage always shows as "disabled", regardless of active state
				if !modelStorage.Enabled {
					modelStorage.Status = "disabled"
				} else if modelStorage.Active {
					modelStorage.Status = "available"
				} else {
					modelStorage.Status = "inactive"
				}

				nodeStorageList = append(nodeStorageList, modelStorage)
			}

			nodeDuration := time.Since(nodeStart)
			log.Debug().
				Str("node", n.Node).
				Int("storage", len(nodeStorageList)).
				Dur("duration", nodeDuration).
				Msg("Node storage polling completed")

			// If we got empty storage but have existing storage for this node, don't mark as successfully polled
			// This allows preservation logic to keep the existing storage
			if len(nodeStorageList) == 0 {
				if _, hasExisting := nodesWithExistingStorage[n.Node]; hasExisting {
					log.Warn().
						Str("node", n.Node).
						Str("instance", instanceName).
						Msg("Node returned empty storage but has existing storage - preserving existing data")
					// Don't send result, allowing preservation logic to work
					return
				}
			}

			resultChan <- nodeResult{node: n.Node, storage: nodeStorageList, partial: partial}
		}(node)
	}

	// Close channel when all goroutines complete
	go func() {
		wg.Wait()
		close(resultChan)
	}()

	// Collect results from all nodes
	var allStorage []models.Storage
	type sharedStorageAggregation struct {
		storage models.Storage
		nodes   map[string]struct{}
	}
	sharedStorageMap := make(map[string]*sharedStorageAggregation) // Map to keep shared storage entries with node affiliations

	toSortedSlice := func(set map[string]struct{}) []string {
		slice := make([]string, 0, len(set))
		for value := range set {
			slice = append(slice, value)
		}
		sort.Strings(slice)
		return slice
	}
	successfulNodes := 0
	failedNodes := 0
	timedOutNodes := 0

	for result := range resultChan {
		if result.err != nil {
			failedNodes++
			if isStorageQueryTimeoutError(result.err) {
				timedOutNodes++
			}
		} else {
			successfulNodes++
			// A status read replaces only its own row. It says nothing about
			// missing local or shared stores, unlike a complete node list.
			polledNodes[result.node] = !result.partial
			for _, storage := range result.storage {
				if storage.Shared {
					// For shared storage, aggregate by instance+name so we retain the
					// reporting nodes but never merge across different Proxmox instances.
					key := storage.Instance + "/" + storage.Name
					storage.Status = normalizeSharedStorageStatus(storage)

					if entry, exists := sharedStorageMap[key]; exists {
						entry.nodes[storage.Node] = struct{}{}
						entry.storage.Status = mergeSharedStorageStatus(entry.storage.Status, storage.Status)
						entry.storage.Enabled = entry.storage.Enabled || storage.Enabled
						entry.storage.Active = entry.storage.Active || storage.Active

						// Prefer the entry with the most up-to-date utilization data
						if storage.Used > entry.storage.Used || (storage.Total > entry.storage.Total && storage.Used == entry.storage.Used) {
							entry.storage.Total = storage.Total
							entry.storage.Used = storage.Used
							entry.storage.Free = storage.Free
							entry.storage.Usage = storage.Usage
							entry.storage.ZFSPool = storage.ZFSPool
							entry.storage.Content = storage.Content
							entry.storage.Type = storage.Type
						}
					} else {
						sharedStorageMap[key] = &sharedStorageAggregation{
							storage: storage,
							nodes:   map[string]struct{}{storage.Node: {}},
						}
					}
				} else {
					// Non-shared storage goes directly to results
					allStorage = append(allStorage, storage)
					if result.partial {
						delete(existingStorageByID, storage.ID)
					}
				}
			}
		}
	}

	panics.rethrow()

	// Keep all three membership fields in sync for live, retained and
	// configuration-only rows. A restricted share with no selected peers
	// must not fall back to the entire cluster.
	setSharedNodes := func(row *models.Storage, names []string) {
		row.Nodes = names
		row.NodeCount = len(names)
		row.NodeIDs = make([]string, len(names))
		for i, name := range names {
			row.NodeIDs[i] = row.Instance + "-" + name
		}
	}
	excluded := func(name string) bool { return !instanceCfg.AllowsNode(name) }
	for _, entry := range sharedStorageMap {
		entry.storage.Node = "cluster"
		setSharedNodes(&entry.storage, toSortedSlice(entry.nodes))
		// Fix for #1049: Use a consistent ID for shared storage that doesn't
		// include the node name, preventing duplicates when different nodes
		// report the same shared storage across polling cycles.
		entry.storage.ID = fmt.Sprintf("%s-cluster-%s", entry.storage.Instance, entry.storage.Name)
		allStorage = append(allStorage, entry.storage)
	}

	// A shared storage none of its nodes could be asked about was not read. Keep
	// its last reading, which then ages into stale, unless the datacenter
	// configuration no longer has it.
	anyNodePolled := func(names []string) bool {
		for _, name := range names {
			if polledNodes[name] {
				return true
			}
		}
		return false
	}
	for _, i := range existingStorageByID {
		prior := priorStorage[i]
		if prior.Node != "cluster" || !prior.Shared {
			continue
		}
		if _, read := sharedStorageMap[prior.Instance+"/"+prior.Name]; read {
			continue
		}
		// A narrowed selection cannot inherit a reading solely from
		// excluded nodes, even if the configuration is unavailable.
		peers := slices.DeleteFunc(prior.Nodes, excluded)
		candidates := peers
		if clusterConfigRead {
			clusterConfig, configured := clusterStorageMap[prior.Name]
			if !configured {
				continue
			}
			if restricted := parseClusterStorageNodes(clusterConfig.Nodes); len(restricted) > 0 {
				candidates = restricted
				peers = slices.DeleteFunc(peers, func(name string) bool {
					return !slices.ContainsFunc(restricted, func(n string) bool { return strings.EqualFold(n, name) })
				})
			}
		}
		if len(peers) > 0 && !anyNodePolled(candidates) {
			if len(peers) != len(prior.Nodes) {
				setSharedNodes(&prior, peers)
			}
			allStorage = append(allStorage, prior)
		}
	}

	// Some shared storages exist only in the cluster-wide storage config and do
	// not show up in per-node storage responses. Synthesize those entries so the
	// canonical storage surface still exposes them for alerts and filtering.
	existingSharedStorage := make(map[string]struct{}, len(allStorage))
	for _, storage := range allStorage {
		if storage.Shared {
			existingSharedStorage[storage.Instance+"/"+storage.Name] = struct{}{}
		}
	}

	for _, clusterStorage := range clusterStorages {
		storageName := strings.TrimSpace(clusterStorage.Storage)
		if storageName == "" {
			continue
		}

		shared := clusterStorage.Shared == 1 || isInherentlySharedStorageType(clusterStorage.Type)
		if !shared {
			continue
		}

		key := storageInstanceName + "/" + storageName
		if _, exists := existingSharedStorage[key]; exists {
			continue
		}

		nodesForStorage := parseClusterStorageNodes(clusterStorage.Nodes)
		if len(nodesForStorage) == 0 {
			nodesForStorage = make([]string, 0, len(nodes))
			for _, node := range nodes {
				nodeName := strings.TrimSpace(node.Node)
				if nodeName == "" {
					continue
				}
				nodesForStorage = append(nodesForStorage, nodeName)
			}
		}

		nodesForStorage = slices.DeleteFunc(nodesForStorage, excluded)
		if len(nodesForStorage) == 0 && instanceCfg.HasNodeFilter() {
			continue
		}

		// A node listing other stores says nothing about this one. Leave
		// LastSeen unset so configuration cannot count as a poll for alerts
		// or history, even when it includes capacity metadata.
		synthetic := models.Storage{
			ID:       fmt.Sprintf("%s-cluster-%s", storageInstanceName, storageName),
			Name:     storageName,
			Node:     "cluster",
			Instance: storageInstanceName,
			Type:     clusterStorage.Type,
			Status:   "unknown",
			Path:     clusterStorage.Path,
			Total:    int64(clusterStorage.Total),
			Used:     int64(clusterStorage.Used),
			Free:     int64(clusterStorage.Available),
			Usage:    safePercentage(float64(clusterStorage.Used), float64(clusterStorage.Total)),
			Content:  sortContent(clusterStorage.Content),
			Shared:   true,
			Enabled:  true,
		}

		setSharedNodes(&synthetic, nodesForStorage)
		allStorage = append(allStorage, synthetic)
		existingSharedStorage[key] = struct{}{}
	}

	// Preserve existing storage data for nodes that weren't polled (offline,
	// error or an empty answer). A node that left the cluster takes its local
	// storage with it, and so does storage the datacenter configuration no
	// longer has or no longer assigns to the node.
	currentNodes := make(map[string]struct{}, len(nodes))
	for _, node := range nodes {
		currentNodes[node.Node] = struct{}{}
	}
	preservedCount := 0
	for _, i := range existingStorageByID {
		existingStorage := priorStorage[i]
		if _, current := currentNodes[existingStorage.Node]; !current {
			continue
		}
		if clusterConfigRead {
			clusterConfig, configured := clusterStorageMap[existingStorage.Name]
			if !configured || clusterStorageRestrictedToOtherNodes(clusterConfig.Nodes, existingStorage.Node) {
				continue
			}
		}
		// Only preserve if we didn't poll this node and the node is still allowed
		if !polledNodes[existingStorage.Node] && existingStorage.Node != "cluster" && (instanceCfg == nil || instanceCfg.AllowsNode(existingStorage.Node)) {
			allStorage = append(allStorage, existingStorage)
			preservedCount++
			log.Debug().
				Str("node", existingStorage.Node).
				Str("storage", existingStorage.Name).
				Msg("Preserving existing storage data for unpolled node")
		}
	}

	// Publish all storage before its alert checks, so they can see a maintenance
	// window on the first poll after startup.
	m.state.UpdateStorageForInstance(storageInstanceName, allStorage)
	m.ensureStoragePublishedForAlerts(allStorage)

	// Record metrics and check alerts for all storage devices
	for _, storage := range allStorage {
		// Keep the last reading on screen, but pass an observation gap to
		// alerts. Skipping the check would let confirmation span the gap.
		if !storage.LastSeen.Equal(startTime) {
			storage.Status, storage.Active, storage.ZFSUnread = "unknown", false, true
			storage.Total, storage.Used, storage.Free, storage.Usage = 0, 0, 0, 0
		}
		if storage.Total > 0 && m.metricsHistory != nil && !shouldSkipNativeMockStateMetricWrites() {
			timestamp := time.Now()
			m.metricsHistory.AddStorageMetric(storage.ID, "usage", storage.Usage, timestamp)
			m.metricsHistory.AddStorageMetric(storage.ID, "used", float64(storage.Used), timestamp)
			m.metricsHistory.AddStorageMetric(storage.ID, "total", float64(storage.Total), timestamp)
			m.metricsHistory.AddStorageMetric(storage.ID, "avail", float64(storage.Free), timestamp)

			// Also write to persistent store for enterprise reporting
			if m.metricsStore != nil {
				m.metricsStore.Write("storage", storage.ID, "usage", storage.Usage, timestamp)
				m.metricsStore.Write("storage", storage.ID, "used", float64(storage.Used), timestamp)
				m.metricsStore.Write("storage", storage.ID, "total", float64(storage.Total), timestamp)
				m.metricsStore.Write("storage", storage.ID, "avail", float64(storage.Free), timestamp)
			}
		}

		if m.alertManager != nil {
			m.alertManager.CheckStorageWithCapacityTrend(storage, m.storageCapacityTrend(storage, time.Now()))
		}
	}

	if m.alertManager != nil {
		m.alertManager.SyncStorageAlertsForInstance(storageInstanceName, allStorage)
	}

	if !cephDetected {
		for _, storage := range allStorage {
			if isCephStorageType(storage.Type) {
				cephDetected = true
				break
			}
		}
	}

	// Poll Ceph cluster data after refreshing storage information
	if instanceCfg == nil || !instanceCfg.DisableCeph {
		m.pollCephCluster(ctx, instanceName, client, cephDetected)
	}

	duration := time.Since(startTime)

	// Warn if all nodes failed to get storage
	if successfulNodes == 0 && failedNodes > 0 {
		if timedOutNodes == failedNodes {
			log.Warn().
				Str("instance", instanceName).
				Int("failedNodes", failedNodes).
				Msg("All nodes timed out retrieving storage - check for slow or unresponsive storage mounts")
		} else {
			log.Error().
				Str("instance", instanceName).
				Int("failedNodes", failedNodes).
				Int("timedOutNodes", timedOutNodes).
				Msg("All nodes failed to retrieve storage - check Proxmox API permissions for Datastore.Audit on all storage")
		}
	} else {
		log.Debug().
			Str("instance", instanceName).
			Int("totalStorage", len(allStorage)).
			Int("successfulNodes", successfulNodes).
			Int("failedNodes", failedNodes).
			Int("preservedStorage", preservedCount).
			Dur("duration", duration).
			Msg("Parallel storage polling completed")
	}
}

func isStorageQueryTimeoutError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || pveForwardingTimedOut(err) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline exceeded")
}

func shouldAttemptFallback(err error) bool {
	if err == nil {
		return false
	}
	if pveForwardingTimedOut(err) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline exceeded") || strings.Contains(msg, "context canceled")
}

func (m *Monitor) fetchNodeStorageFallback(ctx context.Context, instanceCfg *config.PVEInstance, nodeName string) ([]proxmox.Storage, error) {
	if m == nil || instanceCfg == nil || strings.TrimSpace(instanceCfg.ProxyAgentID) != "" || !instanceCfg.IsCluster || len(instanceCfg.ClusterEndpoints) == 0 {
		return nil, fmt.Errorf("fallback unavailable")
	}

	var target string
	hasFingerprint := strings.TrimSpace(instanceCfg.Fingerprint) != ""
	discoveryCfg := monitorDiscoveryConfig(m)
	for _, ep := range instanceCfg.ClusterEndpoints {
		if !strings.EqualFold(ep.NodeName, nodeName) {
			continue
		}
		target = clusterEndpointRuntimeURL(ep, instanceCfg.VerifySSL, hasFingerprint, discoveryCfg)
		if target != "" {
			break
		}
	}
	if strings.TrimSpace(target) == "" {
		return nil, fmt.Errorf("fallback endpoint missing for node %s", nodeName)
	}

	// The direct client bypasses the cluster client; keep the member's own pin.
	fingerprint, err := PVEEndpointFingerprint(*instanceCfg, target, discoveryCfg)
	if err != nil {
		return nil, fmt.Errorf("fallback endpoint for node %s: %w", nodeName, err)
	}

	cfg := proxmox.ClientConfig{
		Host:        target,
		VerifySSL:   instanceCfg.VerifySSL,
		Fingerprint: fingerprint,
		Timeout:     m.pollTimeout,
		DialContext: config.ConnectionDialContext(instanceCfg.OutboundPolicy),
	}
	if instanceCfg.TokenName != "" && instanceCfg.TokenValue != "" {
		cfg.TokenName = instanceCfg.TokenName
		cfg.TokenValue = instanceCfg.TokenValue
	} else {
		cfg.User = instanceCfg.User
		cfg.Password = instanceCfg.Password
	}

	directClient, err := newProxmoxClientFunc(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create fallback proxmox client for node %s: %w", nodeName, err)
	}
	if closer, ok := directClient.(interface{ CloseIdleConnections() }); ok {
		defer closer.CloseIdleConnections()
	}

	return directClient.GetStorage(ctx, nodeName)
}

func normalizeSharedStorageStatus(storage models.Storage) string {
	status := strings.ToLower(strings.TrimSpace(storage.Status))
	switch status {
	case "online", "running", "available", "active", "ok":
		return "available"
	case "warning", "degraded":
		return "warning"
	case "offline", "down", "unavailable", "error":
		return "unavailable"
	case "disabled", "inactive":
		return status
	case "":
		if !storage.Enabled {
			return "disabled"
		}
		if storage.Active {
			return "available"
		}
		return "inactive"
	default:
		return status
	}
}

func mergeSharedStorageStatus(current, candidate string) string {
	if sharedStorageStatusRank(candidate) > sharedStorageStatusRank(current) {
		return candidate
	}
	return current
}

func sharedStorageStatusRank(status string) int {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "warning":
		return 5
	case "available":
		return 4
	case "unavailable":
		return 3
	case "inactive":
		return 2
	case "disabled":
		return 1
	default:
		return 0
	}
}

// pollPVENode polls a single PVE node and returns the result
func parseClusterStorageNodes(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}

	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n'
	})
	if len(parts) == 0 {
		return nil
	}

	seen := make(map[string]struct{}, len(parts))
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if _, exists := seen[part]; exists {
			continue
		}
		seen[part] = struct{}{}
		result = append(result, part)
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

// clusterStorageRestrictedToOtherNodes reports whether a datacenter storage
// definition carries a node restriction that excludes nodeName. An empty
// restriction means the storage is available on every node, so it returns
// false in that case.
func clusterStorageRestrictedToOtherNodes(restriction string, nodeName string) bool {
	allowed := parseClusterStorageNodes(restriction)
	if len(allowed) == 0 {
		return false
	}
	nodeName = strings.TrimSpace(nodeName)
	if nodeName == "" {
		return false
	}
	for _, candidate := range allowed {
		if strings.EqualFold(strings.TrimSpace(candidate), nodeName) {
			return false
		}
	}
	return true
}
