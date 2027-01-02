package dockeragent

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/containerd/errdefs"
	containertypes "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	networktypes "github.com/moby/moby/api/types/network"
	systemtypes "github.com/moby/moby/api/types/system"
	"github.com/moby/moby/api/types/volume"
	"github.com/moby/moby/client"
	"github.com/rcourtman/pulse-go-rewrite/internal/featurerelease"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

// buildReport gathers all system and container metrics into a single report
func (a *Agent) buildReport(parent context.Context) (agentsdocker.Report, error) {
	// Cycle-level containment: per-call deadlines below should bound every
	// docker call, but one live exercise saw a call park for minutes with its
	// deadline never firing, so the whole cycle gets its own ceiling plus an
	// independent watchdog that dumps goroutines if even this deadline fails
	// to abort the cycle.
	ctx, cancel := context.WithTimeout(parent, dockerCollectCycleTimeout)
	defer cancel()
	stopWatchdog := startCollectCycleWatchdog(a.logger, dockerCollectCycleTimeout+dockerCollectWatchdogGrace)
	defer stopWatchdog()

	info, err := dockerCallWithRetry(ctx, dockerInfoCallTimeout, func(callCtx context.Context) (systemtypes.Info, error) {
		return a.docker.Info(callCtx)
	})
	if err != nil {
		return agentsdocker.Report{}, fmt.Errorf("failed to query docker info: %w", annotateDockerConnectionError(err))
	}
	if a.cfg.HelperInventory != nil {
		if err := validateCollectorDirectRuntime(a.docker, info); err != nil {
			return agentsdocker.Report{}, fmt.Errorf("%w: %v", errCollectorRuntimeBoundaryChanged, err)
		}
	}

	a.runtimeVer = info.ServerVersion
	if a.daemonHost == "" {
		a.daemonHost = a.docker.DaemonHost()
	}

	// Use current runtime as preference to avoid spurious switching.
	// This preserves user's --docker-runtime choice (stored in a.runtime at init).
	newRuntime := detectRuntime(info, a.daemonHost, a.runtime)
	if newRuntime != a.runtime {
		if a.runtime != "" {
			a.logger.Info().
				Str("runtime_previous", string(a.runtime)).
				Str("runtime_current", string(newRuntime)).
				Msg("Detected container runtime change")
		}
		a.runtime = newRuntime
		a.supportsSwarm = newRuntime == RuntimeDocker
		if newRuntime == RuntimePodman {
			if a.cfg.IncludeServices {
				a.logger.Warn().Msg("Podman runtime detected during report; disabling Swarm service collection")
			}
			if a.cfg.IncludeTasks {
				a.logger.Warn().Msg("Podman runtime detected during report; disabling Swarm task collection")
			}
			a.cfg.IncludeServices = false
			a.cfg.IncludeTasks = false
		}
		a.cfg.Runtime = string(newRuntime)
	}

	a.cpuCount = info.NCPU

	agentID := a.cfg.AgentID
	if agentID == "" {
		// In unified mode, use the EXACT same fallback chain as hostagent:
		// machineID -> hostname. Never use daemonID in unified mode because
		// hostagent doesn't use it, and using different IDs causes token
		// binding conflicts on the server (reported in #985, #986).
		if a.cfg.AgentType == "unified" {
			agentID = a.machineID
			if agentID == "" {
				agentID = a.hostName
			}
		} else {
			// Standalone mode: prefer daemonID for backward compatibility,
			// then fall back to machineID -> hostname.
			// Use cached daemon ID from init rather than info.ID from current call.
			// Podman can return different/empty IDs across calls, causing token
			// binding conflicts on the server.
			agentID = a.daemonID
			if agentID == "" {
				agentID = a.machineID
			}
			if agentID == "" {
				agentID = a.hostName
			}
		}
	}
	a.hostID = agentID

	hostName := a.hostName
	if hostName == "" {
		hostName = info.Name
	}
	// The server names Docker alerts after this. A name chosen with --hostname
	// is the one people see everywhere else, so the daemon's must not win.
	displayName := info.Name
	if a.cfg.HostnameOverride != "" {
		displayName = hostName
	}

	uptime := readSystemUptime()

	metricsCtx, metricsCancel := context.WithTimeout(ctx, 10*time.Second)
	snapshot, err := hostmetricsCollectWithDiskFilters(metricsCtx, a.cfg.DiskExclude, a.cfg.DiskInclude)
	metricsCancel()
	if err != nil {
		return agentsdocker.Report{}, fmt.Errorf("collect host metrics: %w", err)
	}

	collectContainers := a.cfg.IncludeContainers
	if !collectContainers && (a.cfg.IncludeServices || a.cfg.IncludeTasks) && !info.Swarm.ControlAvailable {
		collectContainers = true
	}

	var containers []agentsdocker.Container
	if collectContainers {
		var err error
		containers, err = a.collectContainers(ctx)
		if err != nil {
			return agentsdocker.Report{}, err
		}
	}

	services, tasks, nodes, secrets, configs, swarmInfo := a.collectSwarmData(ctx, info, containers)
	if err := ctx.Err(); err != nil {
		return agentsdocker.Report{}, fmt.Errorf("%w: cycle ended before storage inventory: %w", errCollectCycleIncomplete, err)
	}
	// A slow scan may finish after this report. Keep caller cancellation
	// without tying the scan to the deferred end of the current cycle.
	diskUsageResult, storageUsage, _ := a.collectStorageUsage(parent)
	// Pulse reads a missing list as "none left" and would report everything in
	// it as removed, so a list that could not be read keeps its last contents.
	images, err := a.collectImages(ctx, diskUsageResult.Images.Items)
	if err != nil {
		a.logger.Warn().Err(err).Msg("failed to collect Docker images")
	}
	images = a.lastImages.keep(images, err)
	volumes, err := a.collectVolumes(ctx, diskUsageResult.Volumes.Items)
	if err != nil {
		a.logger.Warn().Err(err).Msg("failed to collect Docker volumes")
	}
	volumes = a.lastVolumes.keep(volumes, err)
	networks, err := a.collectNetworks(ctx)
	if err != nil {
		a.logger.Warn().Err(err).Msg("failed to collect Docker networks")
	}
	networks = a.lastNetworks.keep(networks, err)
	if err := ctx.Err(); err != nil {
		// A section that ran into the expired cycle deadline came back empty
		// and is omitted below, which Pulse would read as "none left". Fail
		// the cycle so the last complete inventory stays in place.
		return agentsdocker.Report{}, fmt.Errorf("%w: cycle ended before images, volumes and networks were collected: %w", errCollectCycleIncomplete, err)
	}

	// Use Docker's MemTotal, but fall back to gopsutil's reading if Docker returns 0.
	// This can happen in Docker-in-LXC setups where Docker daemon can't read host memory.
	totalMemory := info.MemTotal
	if totalMemory <= 0 && snapshot.Memory.TotalBytes > 0 {
		totalMemory = snapshot.Memory.TotalBytes
	}

	report := agentsdocker.Report{
		Agent: agentsdocker.AgentInfo{
			ID:              agentID,
			Version:         a.agentVersion,
			Type:            a.cfg.AgentType,
			IntervalSeconds: int(a.cfg.Interval / time.Second),
			Modules:         a.helperOperationModuleStatuses(),

			FailureLogsEnabled: a.cfg.CollectFailureLogs,
			LiveLogsEnabled:    a.cfg.AllowLiveLogs && a.cfg.HelperInventory == nil,
		},
		Host: agentsdocker.HostInfo{
			Hostname:         hostName,
			Name:             displayName,
			MachineID:        a.machineID,
			OS:               info.OperatingSystem,
			Runtime:          string(a.runtime),
			RuntimeVersion:   a.runtimeVer,
			KernelVersion:    info.KernelVersion,
			Architecture:     info.Architecture,
			DockerVersion:    info.ServerVersion,
			TotalCPU:         info.NCPU,
			TotalMemoryBytes: totalMemory,
			UptimeSeconds:    uptime,
			CPUUsagePercent:  safeFloat(snapshot.CPUUsagePercent),
			LoadAverage:      append([]float64(nil), snapshot.LoadAverage...),
			Memory:           snapshot.Memory,
			Disks:            append([]agentsdocker.Disk(nil), snapshot.Disks...),
			Network:          append([]agentsdocker.NetworkInterface(nil), snapshot.Network...),
			Security:         buildHostSecurityInfo(info),
		},
		SequenceID: a.nextReportSequenceID(),
		Timestamp:  time.Now().UTC(),
	}

	if swarmInfo != nil {
		report.Host.Swarm = swarmInfo
	}

	if a.cfg.IncludeContainers {
		report.Containers = containers
		report.UnreadContainers = a.unreadContainers
	}
	if len(images) > 0 {
		report.Images = images
	}
	if len(volumes) > 0 {
		report.Volumes = volumes
	}
	if len(networks) > 0 {
		report.Networks = networks
	}
	if a.cfg.IncludeServices && len(services) > 0 {
		report.Services = services
	}
	if a.cfg.IncludeTasks && len(tasks) > 0 {
		report.Tasks = tasks
	}
	if len(nodes) > 0 {
		report.Nodes = nodes
	}
	if len(secrets) > 0 {
		report.Secrets = secrets
	}
	if len(configs) > 0 {
		report.Configs = configs
	}
	if storageUsage != nil {
		report.StorageUsage = storageUsage
	}

	if report.Agent.IntervalSeconds <= 0 {
		report.Agent.IntervalSeconds = int(30 * time.Second / time.Second)
	}

	return report, nil
}

// lastInventory is the most recent complete list of one kind of object. The
// server reads a missing list as "none left", so one failed read must not
// remove every image, volume or network on the host from Pulse.
type lastInventory[T any] struct {
	items  []T
	readAt time.Time
}

// keep remembers a complete list. After a failed read it returns the last
// complete one, for as long as the storage usage snapshot may be old.
func (l *lastInventory[T]) keep(items []T, err error) []T {
	if err == nil {
		l.items, l.readAt = items, time.Now()
		return items
	}
	if l.readAt.IsZero() || time.Since(l.readAt) > dockerStorageUsageRefreshInterval {
		return nil
	}
	return l.items
}

func buildHostSecurityInfo(info systemtypes.Info) *agentsdocker.HostSecurityInfo {
	authzPlugins := normalizedNonEmptyStrings(info.Plugins.Authorization)
	if len(authzPlugins) == 0 {
		return nil
	}
	return &agentsdocker.HostSecurityInfo{
		AuthorizationPlugins: authzPlugins,
	}
}

func normalizedNonEmptyStrings(values []string) []string {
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

func cloneStringMap(src map[string]string) map[string]string {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]string, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func (a *Agent) collectContainers(ctx context.Context) ([]agentsdocker.Container, error) {
	options := dockerContainerListOptions{All: true}
	if len(a.stateFilters) > 0 {
		filterArgs := newDockerFilters()
		for _, state := range a.stateFilters {
			filterArgs.Add("status", state)
		}
		options.Filters = filterArgs
	}

	list, err := dockerCallWithRetry(ctx, dockerContainerListCallTimeout, func(callCtx context.Context) ([]containertypes.Summary, error) {
		return a.docker.ContainerList(callCtx, options)
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list containers: %w", annotateDockerConnectionError(err))
	}

	sources, sourceErr := loadComposeSources(a.cfg.ComposeSourcesFile)
	containers := make([]agentsdocker.Container, 0, len(list))
	active := make(map[string]struct{}, len(list))
	activeImages := make(map[string]struct{}, len(list))
	registryBudget := a.newCycleRegistryCheckBudget()
	a.hungContainerReads = 0
	var unread []string
	defer func() { a.unreadContainers = unread }()
	for _, summary := range list {
		if len(a.allowedStates) > 0 {
			if _, ok := a.allowedStates[strings.ToLower(string(summary.State))]; !ok {
				continue
			}
		}

		// Skip backup containers created during updates - they're temporary
		if isBackupContainer(summary.Names) {
			continue
		}

		active[summary.ID] = struct{}{}
		activeImages[summary.ImageID] = struct{}{}

		_, sourceRegistered := sources[summary.Labels["com.docker.compose.project"]]
		container, err := a.collectContainerWithSource(ctx, summary, sourceRegistered, registryBudget)
		if err != nil {
			a.logger.Warn().Str("container", strings.Join(summary.Names, ",")).Err(err).Msg("failed to collect container stats")
			if !errdefs.IsNotFound(err) {
				unread = append(unread, summary.ID)
			}
			continue
		}
		containers = append(containers, container)
	}
	deferred := registryBudget.deferredCount()
	a.registryDeferred.Store(int64(deferred))
	if deferred > 0 {
		a.logger.Info().
			Int("deferred", deferred).
			Dur("budget", a.effectiveRegistryCheckBudget()).
			Msg("Registry update lookups exceeded this cycle's budget; remaining lookups deferred to the next report")
	}
	if err := ctx.Err(); err != nil {
		// Containers after the deadline failed on the expired context and
		// were skipped above. Sending the partial list as a full report would
		// remove them from Pulse, so fail the cycle and keep the last
		// complete inventory there.
		return nil, fmt.Errorf("%w: collected %d of %d listed containers before the cycle ended: %w",
			errCollectCycleIncomplete, len(containers), len(list), err)
	}
	a.pruneStaleCPUSamples(active)
	a.failureLogs.prune(active)
	a.pruneInactiveContainerInspectCache(active)
	a.registryChecker.pruneLocalImages(activeImages)
	a.projectComposeUpdates(ctx, containers, sources, sourceErr)
	if featurerelease.DockerNetworkUpdate() && sourceErr == nil {
		a.projectNetworkGroups(ctx, containers)
	}
	return containers, nil
}

func (a *Agent) collectImages(ctx context.Context, usageImages []image.Summary) ([]agentsdocker.Image, error) {
	usageByID := make(map[string]image.Summary, len(usageImages))
	for _, summary := range usageImages {
		if id := strings.TrimSpace(summary.ID); id != "" {
			usageByID[id] = summary
		}
	}

	list, err := dockerCallWithRetry(ctx, dockerInventoryCallTimeout, func(callCtx context.Context) ([]image.Summary, error) {
		// Keep image identity and tags on the live telemetry cadence without
		// asking the daemon to recompute shared layer sizes every 30 seconds.
		// The throttled /system/df snapshot above already owns that expensive
		// calculation and supplies its cached values here (#1729).
		return a.docker.ImageList(callCtx, dockerImageListOptions{All: true})
	})
	if err != nil {
		return nil, annotateDockerConnectionError(err)
	}

	a.registryChecker.noteListedImages(list)

	images := make([]agentsdocker.Image, 0, len(list))
	for _, summary := range list {
		sharedSize := summary.SharedSize
		containers := summary.Containers
		if usage, ok := usageByID[strings.TrimSpace(summary.ID)]; ok {
			sharedSize = usage.SharedSize
			containers = usage.Containers
		}
		// Docker uses -1 when these optional calculations were not requested.
		// Do not project that sentinel as a real negative byte/container count.
		sharedSize = max(sharedSize, 0)
		containers = max(containers, 0)
		images = append(images, agentsdocker.Image{
			ID:              strings.TrimSpace(summary.ID),
			RepoTags:        normalizedNonEmptyStrings(summary.RepoTags),
			RepoDigests:     normalizedNonEmptyStrings(summary.RepoDigests),
			SizeBytes:       summary.Size,
			SharedSizeBytes: sharedSize,
			Containers:      containers,
			CreatedAt:       dockerUnixTimestamp(summary.Created),
			Labels:          cloneStringMap(summary.Labels),
		})
	}
	return images, nil
}

func (a *Agent) collectVolumes(ctx context.Context, usageVolumes []volume.Volume) ([]agentsdocker.Volume, error) {
	usageByName := make(map[string]volume.UsageData, len(usageVolumes))
	for _, volume := range usageVolumes {
		name := strings.TrimSpace(volume.Name)
		if name == "" || volume.UsageData == nil {
			continue
		}
		usageByName[name] = *volume.UsageData
	}

	list, err := dockerCallWithRetry(ctx, dockerInventoryCallTimeout, func(callCtx context.Context) ([]volume.Volume, error) {
		return a.docker.VolumeList(callCtx, dockerVolumeListOptions{})
	})
	if err != nil {
		return nil, annotateDockerConnectionError(err)
	}

	volumes := make([]agentsdocker.Volume, 0, len(list))
	for _, v := range list {
		// Docker never measures a volume with mount options (NFS, CIFS) and
		// gives no usage before the first storage scan ends. -1 is Docker's own
		// value for "not counted". 0 would show a volume in use as unused.
		sizeBytes := int64(0)
		refCount := int64(-1)
		if v.UsageData != nil {
			sizeBytes = v.UsageData.Size
			refCount = v.UsageData.RefCount
		} else if usage, ok := usageByName[strings.TrimSpace(v.Name)]; ok {
			sizeBytes = usage.Size
			refCount = usage.RefCount
		}
		volumes = append(volumes, agentsdocker.Volume{
			Name:       strings.TrimSpace(v.Name),
			Driver:     strings.TrimSpace(v.Driver),
			Mountpoint: strings.TrimSpace(v.Mountpoint),
			Scope:      strings.TrimSpace(v.Scope),
			CreatedAt:  strings.TrimSpace(v.CreatedAt),
			SizeBytes:  max(sizeBytes, 0),
			RefCount:   refCount,
			Labels:     cloneStringMap(v.Labels),
			Options:    cloneStringMap(v.Options),
		})
	}
	return volumes, nil
}

// podmanDefaultNetworkID is the ID of Podman's default network: the SHA-256 of
// its name, "podman".
const podmanDefaultNetworkID = "2f259bab93aaaaa2542ba43ef33eb990d0999ee1b9924b557b7be53c0b7a1bb9"

func (a *Agent) collectNetworks(ctx context.Context) ([]agentsdocker.Network, error) {
	list, err := dockerCallWithRetry(ctx, dockerInventoryCallTimeout, func(callCtx context.Context) ([]networktypes.Summary, error) {
		return a.docker.NetworkList(callCtx, dockerNetworkListOptions{})
	})
	if err != nil {
		return nil, annotateDockerConnectionError(err)
	}

	networks := make([]agentsdocker.Network, 0, len(list))
	for _, n := range list {
		name := strings.TrimSpace(n.Name)
		if a.runtime == RuntimePodman && name == "bridge" && strings.TrimSpace(n.ID) == podmanDefaultNetworkID {
			// Podman's Docker API renames its default network in this list
			// only. Containers still say "podman", so match them here.
			name = "podman"
		}
		// Podman, and Docker before 28, leave EnableIPv4 out. An IPv4 subnet
		// says the same.
		enableIPv4 := n.EnableIPv4
		subnets := make([]agentsdocker.NetworkSubnet, 0, len(n.IPAM.Config))
		for _, config := range n.IPAM.Config {
			subnet := ""
			if config.Subnet.IsValid() {
				subnet = config.Subnet.String()
				enableIPv4 = enableIPv4 || config.Subnet.Addr().Is4()
			}
			gateway := ""
			if config.Gateway.IsValid() {
				gateway = config.Gateway.String()
			}
			subnets = append(subnets, agentsdocker.NetworkSubnet{
				Subnet:  subnet,
				Gateway: gateway,
			})
		}
		networks = append(networks, agentsdocker.Network{
			ID:         strings.TrimSpace(n.ID),
			Name:       name,
			Driver:     strings.TrimSpace(n.Driver),
			Scope:      strings.TrimSpace(n.Scope),
			CreatedAt:  n.Created,
			EnableIPv4: enableIPv4,
			EnableIPv6: n.EnableIPv6,
			Internal:   n.Internal,
			Attachable: n.Attachable,
			Ingress:    n.Ingress,
			ConfigOnly: n.ConfigOnly,
			Subnets:    subnets,
			Labels:     cloneStringMap(n.Labels),
			Options:    cloneStringMap(n.Options),
		})
	}
	return networks, nil
}

func (a *Agent) collectStorageUsage(ctx context.Context) (client.DiskUsageResult, *agentsdocker.StorageUsage, error) {
	done, err := a.startStorageScan(ctx)
	if done != nil {
		// Include fast results in this report. Spend at most a tenth of the
		// polling interval or remaining caller budget, capped at one second.
		wait := time.Second
		if a.cfg.Interval > 0 {
			wait = min(wait, a.cfg.Interval/10)
		}
		if deadline, ok := ctx.Deadline(); ok {
			wait = min(wait, time.Until(deadline)/10)
		}
		select {
		case err = <-done:
		case <-ctx.Done():
			err = ctx.Err()
		case <-time.After(wait):
		}
	}

	a.storageUsageMu.Lock()
	defer a.storageUsageMu.Unlock()
	return a.storageUsageCache.result, cloneDockerStorageUsage(a.storageUsageCache.usage), err
}

func (a *Agent) startStorageScan(ctx context.Context) (<-chan error, error) {
	a.storageUsageMu.Lock()
	defer a.storageUsageMu.Unlock()
	cache := &a.storageUsageCache
	if cache.pending != nil || time.Now().Before(cache.nextRefresh) {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a.ensureAsyncLifecycle()
	if err := a.asyncCtx.Err(); err != nil {
		return nil, err
	}

	// Pin the connection before releasing the collection lock. A reconnect
	// cancels this walk and must never route it to the replacement daemon.
	cli := a.docker
	if sw, ok := cli.(*swappableDockerClient); ok {
		cli = sw.get()
	}
	scanCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	cache.pending, cache.cancel = done, cancel
	a.runAsync(func(_ context.Context) {
		defer cancel()
		err := a.refreshStorageUsage(scanCtx, cli, done)
		if err != nil && !errors.Is(err, context.Canceled) {
			a.logger.Warn().Err(err).Msg("failed to collect Docker storage usage")
		}
		done <- err
	})
	return done, nil
}

func (a *Agent) refreshStorageUsage(ctx context.Context, cli dockerClient, pending chan error) error {
	var started time.Time
	// A timeout does not stop dockerd's storage walk. Give it one attempt.
	result, err := dockerCallWithRetryAttempts(ctx, dockerInventoryCallTimeout, 1, func(callCtx context.Context) (client.DiskUsageResult, error) {
		started = time.Now()
		result, err := cli.DiskUsage(callCtx, dockerDiskUsageOptions{
			Containers: true,
			Images:     true,
			Volumes:    true,
			BuildCache: true,
			Verbose:    true,
		})
		// Moby formats JSON decoding errors without wrapping them. Check the
		// request context before the retry helper cancels it, even mid-body.
		if cause := callCtx.Err(); cause != nil {
			err = cause
		}
		return result, err
	})

	a.storageUsageMu.Lock()
	defer a.storageUsageMu.Unlock()
	cache := &a.storageUsageCache
	if cache.pending != pending {
		return context.Canceled
	}
	cache.pending, cache.cancel = nil, nil
	if started.IsZero() {
		return err
	}
	if err != nil {
		wait := dockerStorageUsageRefreshInterval
		annotatedErr := annotateDockerConnectionError(err)
		if errors.Is(err, context.DeadlineExceeded) {
			wait = dockerStorageUsageBackoff(cache.timeouts)
			cache.timeouts++
			annotatedErr = fmt.Errorf("storage scan will be tried again in %s: %w", wait, annotatedErr)
		}
		cache.nextRefresh = started.Add(wait)
		return annotatedErr
	}

	usage := &agentsdocker.StorageUsage{
		Images: agentsdocker.StorageUsageBucket{
			TotalCount:       result.Images.TotalCount,
			ActiveCount:      result.Images.ActiveCount,
			TotalSizeBytes:   result.Images.TotalSize,
			ReclaimableBytes: result.Images.Reclaimable,
		},
		Containers: agentsdocker.StorageUsageBucket{
			TotalCount:       result.Containers.TotalCount,
			ActiveCount:      result.Containers.ActiveCount,
			TotalSizeBytes:   result.Containers.TotalSize,
			ReclaimableBytes: result.Containers.Reclaimable,
		},
		Volumes: agentsdocker.StorageUsageBucket{
			TotalCount:       result.Volumes.TotalCount,
			ActiveCount:      result.Volumes.ActiveCount,
			TotalSizeBytes:   result.Volumes.TotalSize,
			ReclaimableBytes: result.Volumes.Reclaimable,
		},
		BuildCache: agentsdocker.StorageUsageBucket{
			TotalCount:       result.BuildCache.TotalCount,
			ActiveCount:      result.BuildCache.ActiveCount,
			TotalSizeBytes:   result.BuildCache.TotalSize,
			ReclaimableBytes: result.BuildCache.Reclaimable,
		},
	}
	cache.result = result
	cache.usage = usage
	cache.timeouts = 0
	cache.nextRefresh = time.Now().Add(dockerStorageUsageRefreshInterval)
	return nil
}

// dockerStorageUsageBackoff doubles the refresh interval for each earlier scan
// in a row that timed out. The first timeout keeps the normal interval, so one
// slow moment costs nothing.
func dockerStorageUsageBackoff(earlierTimeouts int) time.Duration {
	wait := dockerStorageUsageRefreshInterval
	for ; earlierTimeouts > 0 && wait < dockerStorageUsageMaxBackoff; earlierTimeouts-- {
		wait *= 2
	}
	return min(wait, dockerStorageUsageMaxBackoff)
}

func cloneDockerStorageUsage(usage *agentsdocker.StorageUsage) *agentsdocker.StorageUsage {
	if usage == nil {
		return nil
	}
	cloned := *usage
	return &cloned
}

func dockerUnixTimestamp(seconds int64) time.Time {
	if seconds <= 0 {
		return time.Time{}
	}
	return time.Unix(seconds, 0).UTC()
}

func (a *Agent) pruneStaleCPUSamples(active map[string]struct{}) {
	a.cpuMu.Lock()
	defer a.cpuMu.Unlock()

	if len(a.prevContainerCPU) == 0 {
		return
	}

	for containerID := range a.prevContainerCPU {
		if _, ok := active[containerID]; !ok {
			delete(a.prevContainerCPU, containerID)
			// Reset stats failure counter when containers are removed,
			// though it's global per agent so not strictly necessary but good hygiene
		}
	}
}

func (a *Agent) collectContainer(ctx context.Context, summary containertypes.Summary) (agentsdocker.Container, error) {
	return a.collectContainerWithSource(ctx, summary, false, nil)
}

// One dead network share can hang every container that uses it. After a few
// that did not answer, the rest get less time, so that the cycle still ends
// with a report for all the others.
const (
	containerReadTimeout        = 15 * time.Second
	maxPatientContainerReads    = 4
	hurriedContainerReadTimeout = 2 * time.Second
)

// collectContainerWithSource collects one container. registryBudget meters the
// cycle's registry update lookups; nil leaves the lookup on ctx alone.
func (a *Agent) collectContainerWithSource(ctx context.Context, summary containertypes.Summary, sourceRegistered bool, registryBudget *registryCheckBudget) (agentsdocker.Container, error) {
	timeout := containerReadTimeout
	if a.hungContainerReads >= maxPatientContainerReads {
		timeout = hurriedContainerReadTimeout
	}
	began := time.Now()
	containerCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	requestSize := a.cfg.CollectDiskMetrics
	inspect, err := a.inspectContainer(containerCtx, summary, requestSize)
	if err != nil {
		if time.Since(began) >= timeout {
			a.hungContainerReads++
		}
		// Docker can hold the inspect lock throughout the runtime's start
		// check. Keep the listed client and its network dependency visible
		// without inferring health, a refusal or permission to retry.
		if a.runtime == RuntimeDocker && summary.State == containertypes.StateRestarting &&
			errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return agentsdocker.Container{
				ID: summary.ID, Name: listedContainerName(summary.Names),
				Image: summary.Image, ImageDigest: summary.ImageID,
				State: string(summary.State), Status: summary.Status,
				CreatedAt: time.Unix(summary.Created, 0), Labels: cloneStringMap(summary.Labels),
				NetworkMode: strings.TrimSpace(summary.HostConfig.NetworkMode),
			}, nil
		}
		return agentsdocker.Container{}, fmt.Errorf("inspect: %w", err)
	}

	var (
		cpuPercent float64
		memUsage   int64
		memLimit   int64
		memPercent float64
		blockIO    *agentsdocker.ContainerBlockIO
		networkRX  uint64
		networkTX  uint64
	)

	// Docker can report Running during restart backoff, before there is
	// an application process to sample. Keep that row in the inventory.
	if (inspect.State.Running || inspect.State.Paused) && !inspect.State.Restarting {
		stats, err := a.readContainerStats(containerCtx, summary.ID)
		switch {
		case err == nil:
			// Podman's compatibility cpu percentage is not tied to the interval
			// between our one-shot reads. Use consecutive counter/read pairs for
			// every Podman sample, including idle and rebaseline samples. The result
			// stays on the 100%-per-core scale (#1391), as for Docker; only the server
			// converts it into a share of host capacity.
			cpuPercent = a.calculateContainerCPUPercent(summary.ID, stats, parseTime(inspect.State.StartedAt))
			memUsage, memLimit, memPercent = calculateMemoryUsage(stats)
			blockIO = summarizeBlockIO(stats)
			networkRX, networkTX = summarizeNetworkIO(stats)
		case a.runtime == RuntimePodman && podmanHasNoContainerCgroup(err):
			// Usage is never available for this container. Everything else
			// about it is, so it still belongs in the inventory.
			a.logger.Debug().Err(err).Str("container", summary.ID).Msg("Container has no cgroup to read usage from")
		default:
			if time.Since(began) >= timeout {
				a.hungContainerReads++
			}
			return agentsdocker.Container{}, err
		}
	} else {
		a.cpuMu.Lock()
		delete(a.prevContainerCPU, summary.ID)
		a.cpuMu.Unlock()
	}
	a.logger.Debug().
		Str("container_id", summary.ID).
		Str("runtime", string(a.runtime)).
		Float64("cpu_percent", cpuPercent).
		Msg("Container CPU selected for report")

	createdAt := time.Unix(summary.Created, 0)

	startedAt := parseTime(inspect.State.StartedAt)
	finishedAt := parseTime(inspect.State.FinishedAt)

	uptimeSeconds := int64(0)
	if !startedAt.IsZero() && inspect.State.Running && !inspect.State.Restarting {
		uptimeSeconds = int64(time.Since(startedAt).Seconds())
		if uptimeSeconds < 0 {
			uptimeSeconds = 0
		}
	}

	// A daemon retry can finish between list and inspect. Use the same
	// observation for state, health and action eligibility.
	if a.runtime == RuntimeDocker && inspect.State.Status != "" && inspect.State.Status != summary.State {
		summary.State = inspect.State.Status
		summary.Status = ""
	}
	health := inspectedHealth(inspect)
	if inspect.State.Health != nil && health != string(inspect.State.Health.Status) {
		summary.Status = ""
	}
	healthcheckTargets := []string(nil)
	if inspect.Config != nil && inspect.Config.Healthcheck != nil {
		healthcheckTargets = extractHealthcheckTargets(inspect.Config.Healthcheck.Test)
	}
	healthProbe := containerHealthProbe(inspect.State.Health)
	failureLog := a.containerFailureLog(ctx, summary.ID, inspect)

	ports := make([]agentsdocker.ContainerPort, len(summary.Ports))
	for i, port := range summary.Ports {
		ports[i] = agentsdocker.ContainerPort{
			PrivatePort: int(port.PrivatePort),
			PublicPort:  int(port.PublicPort),
			Protocol:    port.Type,
			IP:          addrString(port.IP),
		}
	}
	// Docker lists ports, networks and mounts in no fixed order. Sort them so
	// a container's row does not reshuffle with every report.
	sort.Slice(ports, func(i, j int) bool {
		x, y := ports[i], ports[j]
		return cmp.Or(
			cmp.Compare(x.PrivatePort, y.PrivatePort),
			cmp.Compare(x.Protocol, y.Protocol),
			cmp.Compare(x.PublicPort, y.PublicPort),
			cmp.Compare(x.IP, y.IP),
		) < 0
	})

	labels := make(map[string]string, len(summary.Labels))
	for k, v := range summary.Labels {
		labels[k] = v
	}

	networks := make([]agentsdocker.ContainerNetwork, 0)
	if inspect.NetworkSettings != nil {
		for name, cfg := range inspect.NetworkSettings.Networks {
			networks = append(networks, agentsdocker.ContainerNetwork{
				Name: name,
				IPv4: addrString(cfg.IPAddress),
				IPv6: addrString(cfg.GlobalIPv6Address),
			})
		}
		sort.Slice(networks, func(i, j int) bool { return networks[i].Name < networks[j].Name })
	}

	var startedPtr, finishedPtr *time.Time
	if !startedAt.IsZero() {
		started := startedAt
		startedPtr = &started
	}
	if !finishedAt.IsZero() && !inspect.State.Running {
		finished := finishedAt
		finishedPtr = &finished
	}

	var writableLayerBytes int64
	if inspect.SizeRw != nil {
		writableLayerBytes = *inspect.SizeRw
	}

	var rootFsBytes int64
	if inspect.SizeRootFs != nil {
		rootFsBytes = *inspect.SizeRootFs
	}

	var mounts []agentsdocker.ContainerMount
	if len(inspect.Mounts) > 0 {
		mounts = make([]agentsdocker.ContainerMount, 0, len(inspect.Mounts))
		for _, mount := range inspect.Mounts {
			mounts = append(mounts, agentsdocker.ContainerMount{
				Type:        string(mount.Type),
				Source:      mount.Source,
				Destination: mount.Destination,
				Mode:        mount.Mode,
				RW:          mount.RW,
				Propagation: string(mount.Propagation),
				Name:        mount.Name,
				Driver:      mount.Driver,
			})
		}
		sort.Slice(mounts, func(i, j int) bool { return mounts[i].Destination < mounts[j].Destination })
	}
	// Docker's --tmpfs mounts can exist only in HostConfig.Tmpfs. Preserve
	// their configuration alongside inspected mounts without inventing usage.
	if inspect.HostConfig != nil && len(inspect.HostConfig.Tmpfs) > 0 {
		reported := make(map[string]bool, len(mounts))
		for _, mount := range mounts {
			reported[mount.Destination] = true
		}
		destinations := make([]string, 0, len(inspect.HostConfig.Tmpfs))
		optionsByDestination := make(map[string]string, len(inspect.HostConfig.Tmpfs))
		for configured, options := range inspect.HostConfig.Tmpfs {
			// Docker keeps this path as written. A trailing slash made the
			// filesystem reader refuse every mount of the container.
			destination := path.Clean(configured)
			if !reported[destination] {
				reported[destination] = true
				destinations = append(destinations, destination)
				optionsByDestination[destination] = options
			}
		}
		sort.Strings(destinations)
		for _, destination := range destinations {
			options := optionsByDestination[destination]
			writable := true
			for _, option := range strings.Split(options, ",") {
				switch strings.TrimSpace(option) {
				case "ro":
					writable = false
				case "rw":
					writable = true
				}
			}
			mounts = append(mounts, agentsdocker.ContainerMount{
				Type: "tmpfs", Destination: destination, Mode: options, RW: writable,
			})
		}
	}

	oomKilled := inspect.State.OOMKilled
	container := agentsdocker.Container{
		ID:                  summary.ID,
		Name:                listedContainerName(summary.Names),
		Image:               summary.Image,
		ImageDigest:         summary.ImageID, // sha256:... digest of the image
		CreatedAt:           createdAt,
		State:               string(summary.State),
		Status:              summary.Status,
		Health:              health,
		HealthcheckTargets:  healthcheckTargets,
		HealthProbe:         healthProbe,
		FailureLog:          failureLog,
		CPUPercent:          cpuPercent,
		MemoryUsageBytes:    memUsage,
		MemoryLimitBytes:    memLimit,
		MemoryPercent:       memPercent,
		UptimeSeconds:       uptimeSeconds,
		RestartCount:        inspect.RestartCount,
		ExitCode:            inspect.State.ExitCode,
		RestartPolicy:       containerRestartPolicyName(inspect.HostConfig),
		OOMKilled:           &oomKilled,
		StartedAt:           startedPtr,
		FinishedAt:          finishedPtr,
		Ports:               ports,
		Labels:              labels,
		Env:                 maskSensitiveEnvVars(inspect.Config.Env),
		Networks:            networks,
		NetworkMode:         containerNetworkMode(inspect.HostConfig),
		VPNStart:            a.vpnStart(containerCtx, inspect),
		NetworkRXBytes:      networkRX,
		NetworkTXBytes:      networkTX,
		WritableLayerBytes:  writableLayerBytes,
		RootFilesystemBytes: rootFsBytes,
		BlockIO:             blockIO,
		Mounts:              mounts,
		Accelerators:        containerAccelerators(inspect.HostConfig, mounts),
		Filesystems:         a.collectContainerFilesystems(containerCtx, summary.ID, inspect, mounts),
	}

	if a.runtime == RuntimePodman {
		if meta := extractPodmanMetadata(labels); meta != nil {
			container.Podman = meta
		}
	}

	// Once a registry tag moves, the daemon's list row can display only a
	// local image ID. The container's inspect configuration still identifies
	// the reference to display and check, including on unmanaged hosts.
	if (sourceRegistered || strings.HasPrefix(summary.Image, "sha256:")) && inspect.Config != nil && inspect.Config.Image != "" {
		container.Image = inspect.Config.Image
	}

	// The container config has the registry reference Docker used to start
	// the container. If it only names a local image ID, fall back to the
	// human-readable reference from the summary.
	imageToCheck := container.Image
	if inspect.Config != nil && inspect.Config.Image != "" && !strings.HasPrefix(inspect.Config.Image, "sha256:") {
		imageToCheck = inspect.Config.Image
	}

	if a.runtime == RuntimeDocker && !sourceRegistered && agentsdocker.UsesHomeAssistantSupervisorAlias(container.Name, imageToCheck, labels) {
		// Retain the alias when the summary only shows an image ID so the
		// server can also recognize it. A skipped check is not "up to date".
		container.Image = imageToCheck
	} else if a.registryChecker != nil && a.registryChecker.Enabled() {
		// Get the actual manifest digest (RepoDigest) from the image for accurate comparison.
		// The ImageID is a local content-addressable ID that differs from the registry manifest digest.
		// We also get the architecture details to correctly resolve manifest lists from the registry.
		local, localKnown := a.localImageDigestsForUpdateCheck(containerCtx, summary.ImageID, imageToCheck)
		currentDigests, arch, os, variant := local.digests, local.arch, local.os, local.variant
		digestForComparison := ""
		if len(currentDigests) > 0 {
			digestForComparison = currentDigests[0]
		}

		// A registered deployment retains its tag alongside the approved digest.
		// Continue tracking that tag so later releases can be reviewed too.
		if sourceRegistered {
			if base, _, pinned := strings.Cut(imageToCheck, "@"); pinned && agentsdocker.ComposeHasImageTag(base) {
				imageToCheck = base
			}
		}
		// Additional safety: if imageToCheck is still a SHA, we can't check it
		if strings.HasPrefix(imageToCheck, "sha256:") {
			container.UpdateStatus = &agentsdocker.UpdateStatus{
				UpdateAvailable: false,
				CurrentDigest:   digestForComparison,
				LastChecked:     time.Now(),
				Error:           "digest-pinned image",
			}
			// Skip to end of update check block - don't call registry
		} else if !localKnown {
			// Without the local digest no comparison is possible. Comparing an
			// empty digest reports "no update", which the server takes as an
			// affirmative clear: a pending update alert resolved and re-fired a
			// full delay later (#2353). Leave the status unknown this cycle.
			a.logger.Debug().
				Str("container", container.Name).
				Str("image", imageToCheck).
				Msg("Skipping update check: local image digest unavailable")
		} else if registry, _, _ := parseImageReference(imageToCheck); (len(currentDigests) == 0 || a.runtime == RuntimePodman && registry == "localhost") && registry != "" {
			// An image with no RepoDigests was built or loaded on this host and
			// never pulled, so no registry holds it to compare against. Asking
			// anyway reads as a failed check ("authentication required" from
			// Docker Hub for an unknown repository); report it as local.
			// Podman gives such an image a RepoDigest too, but files it under
			// localhost/, which is its own prefix and not a registry.
			container.UpdateStatus = &agentsdocker.UpdateStatus{
				UpdateAvailable: false,
				LastChecked:     time.Now(),
				Error:           localImageUpdateStatus,
			}
		} else {
			a.logger.Debug().
				Str("container", container.Name).
				Str("image", imageToCheck).
				Str("compareDigest", digestForComparison).
				Str("arch", arch).
				Str("os", os).
				Str("variant", variant).
				Msg("Checking update for container")

			// Pass the whole local digest set. Docker records every RepoDigest
			// the image is known by, and a tag's manifest digest is often not
			// the first entry, so comparing only one digest reports a current
			// image as outdated (#2110).
			if manifest := inspect.ImageManifestDescriptor; manifest != nil && len(currentDigests) > 0 {
				local.platformDigest = strings.TrimSpace(manifest.Digest.String())
			}
			var result *ImageUpdateResult
			if checkCtx, checkCancel, ok := registryBudget.begin(ctx); ok {
				result = a.registryChecker.checkLocalImageUpdate(checkCtx, imageToCheck, local)
				checkCancel()
			} else {
				a.logger.Debug().
					Str("container", container.Name).
					Str("image", imageToCheck).
					Msg("Deferring update check: registry lookup budget for this cycle is spent")
			}
			if result != nil {
				container.UpdateStatus = &agentsdocker.UpdateStatus{
					UpdateAvailable: result.UpdateAvailable,
					CurrentDigest:   result.CurrentDigest,
					LatestDigest:    result.LatestDigest,
					LastChecked:     result.CheckedAt,
					Error:           result.Error,
				}
			}
		}
	}

	if requestSize {
		a.logger.Debug().
			Str("container", container.Name).
			Int64("writableLayerBytes", writableLayerBytes).
			Int64("rootFilesystemBytes", rootFsBytes).
			Int("mountCount", len(mounts)).
			Msg("Collected container disk metrics")
	}

	return container, nil
}

func (a *Agent) readContainerStats(ctx context.Context, containerID string) (containertypes.StatsResponse, error) {
	resp, err := a.docker.ContainerStatsOneShot(ctx, containerID)
	if err != nil {
		return containertypes.StatsResponse{}, fmt.Errorf("stats: %w", err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			a.logger.Warn().Err(closeErr).Str("container", containerID).Msg("Failed to close container stats response body")
		}
	}()
	payload, err := readBodyWithLimit(resp.Body, maxContainerStatsBodyBytes)
	if err != nil {
		return containertypes.StatsResponse{}, fmt.Errorf("read stats: %w", err)
	}
	stats, err := decodeContainerStatsPayload(payload)
	if err != nil {
		return containertypes.StatsResponse{}, fmt.Errorf("decode stats: %w", err)
	}
	return stats, nil
}

// podmanHasNoContainerCgroup recognises Podman's answer for a container made
// with cgroups disabled, and for a rootless one on a cgroup v1 host. Podman
// sends both as a plain server error, so only the text tells.
func podmanHasNoContainerCgroup(err error) bool {
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "this container does not have a cgroup") ||
		strings.Contains(text, "no support for cgroups v1 in rootless environments")
}

func (a *Agent) inspectContainer(ctx context.Context, summary containertypes.Summary, requestSize bool) (containertypes.InspectResponse, error) {
	// Empty IDs/statuses do not provide enough evidence to detect a lifecycle
	// change between reports (some Podman compatibility endpoints omit Status),
	// so keep those on the live path rather than accepting bounded stale state.
	cacheable := strings.TrimSpace(summary.ID) != "" && strings.TrimSpace(summary.Status) != "" && isInactiveContainerState(summary.State)
	fingerprint := inactiveContainerInspectFingerprint(summary)
	if cacheable {
		a.inactiveInspectMu.Lock()
		entry, ok := a.inactiveInspects[summary.ID]
		if ok && entry.withSize == requestSize && entry.fingerprint == fingerprint && time.Now().Before(entry.expiresAt) {
			inspect := entry.inspect
			a.inactiveInspectMu.Unlock()
			return inspect, nil
		}
		a.inactiveInspectMu.Unlock()
	}

	inspect, _, err := a.docker.ContainerInspectWithRaw(ctx, summary.ID, requestSize)
	if err != nil {
		return containertypes.InspectResponse{}, err
	}

	a.inactiveInspectMu.Lock()
	defer a.inactiveInspectMu.Unlock()
	// A refused start can change without changing the list row's exit
	// status. Never reuse the error from an earlier start for a retry.
	if !cacheable || inspect.State == nil || inspect.State.Running || inspect.State.Paused || inspect.State.Restarting ||
		(inspect.HostConfig != nil && inspect.HostConfig.Runtime == agentsdocker.GluetunRuntime) {
		delete(a.inactiveInspects, summary.ID)
		return inspect, nil
	}
	if a.inactiveInspects == nil {
		a.inactiveInspects = make(map[string]inactiveContainerInspectCacheEntry)
	}
	a.inactiveInspects[summary.ID] = inactiveContainerInspectCacheEntry{
		inspect:     inspect,
		fingerprint: fingerprint,
		withSize:    requestSize,
		expiresAt:   time.Now().Add(dockerInactiveInspectRefreshInterval),
	}
	return inspect, nil
}

func isInactiveContainerState(state containertypes.ContainerState) bool {
	switch strings.ToLower(strings.TrimSpace(string(state))) {
	case "created", "exited", "dead":
		return true
	default:
		return false
	}
}

func inactiveContainerInspectFingerprint(summary containertypes.Summary) string {
	// Status includes the latest exit result/time, so an inactive container
	// that ran and stopped entirely between two reports cannot reuse its old
	// exit code, restart count, or lifecycle timestamps.
	return strings.ToLower(strings.TrimSpace(string(summary.State))) + "\x00" + strings.TrimSpace(summary.Status)
}

func (a *Agent) pruneInactiveContainerInspectCache(active map[string]struct{}) {
	a.inactiveInspectMu.Lock()
	defer a.inactiveInspectMu.Unlock()
	for containerID := range a.inactiveInspects {
		if _, ok := active[containerID]; !ok {
			delete(a.inactiveInspects, containerID)
		}
	}
}

func (a *Agent) clearStorageUsage() {
	a.storageUsageMu.Lock()
	defer a.storageUsageMu.Unlock()
	if a.storageUsageCache.cancel != nil {
		a.storageUsageCache.cancel()
	}
	a.storageUsageCache = dockerStorageUsageCache{}
}

func (a *Agent) clearDockerCollectionCaches() {
	a.clearStorageUsage()
	a.registryChecker.expireLocalImages()

	a.lastImages = lastInventory[agentsdocker.Image]{}
	a.lastVolumes = lastInventory[agentsdocker.Volume]{}
	a.lastNetworks = lastInventory[agentsdocker.Network]{}

	a.inactiveInspectMu.Lock()
	a.inactiveInspects = nil
	a.inactiveInspectMu.Unlock()
}

var (
	healthcheckURLPattern    = regexp.MustCompile(`(?i)https?://[^\s'"<>]+`)
	healthcheckTargetPattern = regexp.MustCompile(`(?i)^[a-z0-9][a-z0-9._-]{0,252}$`)
)

// extractHealthcheckTargets derives only secret-free URL hostnames from a
// container health check. Raw health-check command text can contain paths,
// query strings, credentials, or environment expansion and must never cross
// the agent reporting boundary.
func extractHealthcheckTargets(test []string) []string {
	const maxTargets = 16
	seen := make(map[string]struct{})
	targets := make([]string, 0)
	for _, part := range test {
		for _, candidate := range healthcheckURLPattern.FindAllString(part, -1) {
			if len(candidate) > 2048 {
				continue
			}
			parsed, err := url.Parse(candidate)
			if err != nil {
				continue
			}
			target := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
			if address, err := netip.ParseAddr(target); err == nil {
				target = address.String()
			} else if !healthcheckTargetPattern.MatchString(target) {
				continue
			}
			if _, exists := seen[target]; exists {
				continue
			}
			seen[target] = struct{}{}
			targets = append(targets, target)
			if len(targets) == maxTargets {
				return targets
			}
		}
	}
	if len(targets) == 0 {
		return nil
	}
	return targets
}

// getImageRepoDigests returns every manifest digest the local image is known
// by, with digests whose repository matches the requested image reference
// first, plus the platform details. A single image can carry several
// RepoDigests when it was pulled under more than one reference (for example a
// tag and a platform manifest), so an update check must treat the whole set as
// the local identity rather than trusting one arbitrary entry (#2110).
func (a *Agent) getImageRepoDigests(ctx context.Context, imageID, imageName string) ([]string, string, string, string) {
	local, err := a.inspectLocalImageDigests(ctx, imageID, imageName)
	if err != nil {
		return nil, "", "", ""
	}
	return local.digests, local.arch, local.os, local.variant
}

// localImageDigestsForUpdateCheck returns the local digests to compare against
// the registry. They are read once per image and reused until the image list
// shows other names or digests for it, or the refresh interval ends: every
// container, stopped ones included, asks on every report (#1729).
// Image inspect shares the per-container collection budget, so it
// can time out on a busy host; the last successful inspect of the same image
// ID stands in, since an image ID names immutable content. known is false only
// when neither is available.
func (a *Agent) localImageDigestsForUpdateCheck(ctx context.Context, imageID, imageName string) (localImageDigests, bool) {
	if local, ok := a.registryChecker.freshLocalImage(imageID, imageName); ok {
		return local, true
	}
	local, err := a.inspectLocalImageDigests(ctx, imageID, imageName)
	if err == nil {
		a.registryChecker.rememberLocalImage(imageID, imageName, local)
		return local, true
	}
	return a.registryChecker.lastLocalImage(imageID)
}

// inspectLocalImageDigests is getImageRepoDigests with the inspect failure
// kept distinct from an image that simply has no RepoDigests (a locally built
// image), so update checks can treat the first as unknown.
func (a *Agent) inspectLocalImageDigests(ctx context.Context, imageID, imageName string) (localImageDigests, error) {
	imageInspect, _, err := a.docker.ImageInspectWithRaw(ctx, imageID)
	if err != nil {
		a.logger.Debug().
			Err(err).
			Str("imageID", imageID).
			Str("imageName", imageName).
			Msg("Failed to inspect image for RepoDigest")
		return localImageDigests{}, err
	}

	local := localImageDigests{
		arch:    imageInspect.Architecture,
		os:      imageInspect.Os,
		variant: imageInspect.Variant,
	}

	// Docker's containerd image store, the default on new installs, names every
	// image by its manifest digest, so RepoDigests there do not say whether a
	// registry holds the image.
	if imageInspect.Descriptor != nil {
		if identity := imageInspect.Identity; identity != nil && len(identity.Build) > 0 && len(identity.Pull) == 0 && !strings.Contains(imageName, "/") {
			// Built here under a bare name such as "myapp", which only Docker's
			// own official images have on a registry. The store still lists a
			// RepoDigest for it. A name with a registry or an owner is checked
			// as usual, because "build --push" records no push.
			return local, nil
		}
		if len(imageInspect.RepoDigests) == 0 {
			// Another container's update, or a plain pull, moved the tag to a
			// newer image and left this one with no name. A container still
			// runs it, and its digest is the one the registry published.
			if digest := strings.TrimSpace(imageInspect.Descriptor.Digest.String()); digest != "" {
				local.digests = []string{digest}
			}
			return local, nil
		}
	} else {
		local.configDigest = strings.TrimSpace(imageInspect.ID)
	}

	if len(imageInspect.RepoDigests) == 0 {
		// Locally built images won't have RepoDigests
		return local, nil
	}

	matched := make([]string, 0, len(imageInspect.RepoDigests))
	unmatched := make([]string, 0, len(imageInspect.RepoDigests))
	// RepoDigests format: "registry/repo@sha256:..."
	for _, repoDigest := range imageInspect.RepoDigests {
		idx := strings.LastIndex(repoDigest, "@")
		if idx < 0 {
			continue
		}
		digest := strings.TrimSpace(repoDigest[idx+1:])
		if digest == "" {
			continue
		}
		if matchesImageReference(imageName, repoDigest[:idx]) {
			matched = append(matched, digest)
		} else {
			unmatched = append(unmatched, digest)
		}
	}

	local.digests = append(matched, unmatched...)
	return local, nil
}

func addrString(addr netip.Addr) string {
	if !addr.IsValid() {
		return ""
	}
	return addr.String()
}

// matchesImageReference checks if a RepoDigest repository matches an image reference.
// It handles Docker Hub's various naming conventions.
func matchesImageReference(imageName, repoRef string) bool {
	// Normalize image name by removing tag
	if idx := strings.LastIndex(imageName, ":"); idx >= 0 {
		// Make sure it's a tag, not a port (check if there's a / after it)
		if !strings.Contains(imageName[idx:], "/") {
			imageName = imageName[:idx]
		}
	}

	// Direct match
	if imageName == repoRef {
		return true
	}

	// Docker Hub library images: "nginx" == "docker.io/library/nginx"
	if repoRef == "docker.io/library/"+imageName {
		return true
	}

	// Docker Hub with namespace: "myuser/myapp" == "docker.io/myuser/myapp"
	if repoRef == "docker.io/"+imageName {
		return true
	}

	// Registry prefix matching (e.g., "ghcr.io/user/repo" matches "ghcr.io/user/repo")
	// Already handled by direct match above

	return false
}

func extractPodmanMetadata(labels map[string]string) *agentsdocker.PodmanContainer {
	if len(labels) == 0 {
		return nil
	}

	meta := &agentsdocker.PodmanContainer{}

	if v := strings.TrimSpace(labels["io.podman.annotations.pod.name"]); v != "" {
		meta.PodName = v
	}

	if v := strings.TrimSpace(labels["io.podman.annotations.pod.id"]); v != "" {
		meta.PodID = v
	}

	if v := strings.TrimSpace(labels["io.podman.annotations.pod.infra"]); v != "" {
		if parsed, err := strconv.ParseBool(v); err == nil {
			meta.Infra = parsed
		} else if strings.EqualFold(v, "yes") || strings.EqualFold(v, "true") {
			meta.Infra = true
		}
	}

	if v := strings.TrimSpace(labels["io.podman.compose.project"]); v != "" {
		meta.ComposeProject = v
	}

	if v := strings.TrimSpace(labels["io.podman.compose.service"]); v != "" {
		meta.ComposeService = v
	}

	if v := strings.TrimSpace(labels["io.podman.compose.working_dir"]); v != "" {
		meta.ComposeWorkdir = v
	}

	if v := strings.TrimSpace(labels["io.podman.compose.config-hash"]); v != "" {
		meta.ComposeConfig = v
	}

	if v := strings.TrimSpace(labels["io.containers.autoupdate"]); v != "" {
		meta.AutoUpdatePolicy = v
	}

	if v := strings.TrimSpace(labels["io.containers.autoupdate.restart"]); v != "" {
		meta.AutoUpdateRestart = v
	}

	if v := strings.TrimSpace(labels["io.podman.annotations.userns"]); v != "" {
		meta.UserNS = v
	} else if v := strings.TrimSpace(labels["io.containers.userns"]); v != "" {
		meta.UserNS = v
	}

	if meta.PodName == "" && meta.PodID == "" && meta.ComposeProject == "" && meta.AutoUpdatePolicy == "" && meta.UserNS == "" && !meta.Infra {
		return nil
	}

	return meta
}

func decodeContainerStatsPayload(payload []byte) (containertypes.StatsResponse, error) {
	var stats containertypes.StatsResponse
	if err := json.Unmarshal(payload, &stats); err != nil {
		return containertypes.StatsResponse{}, err
	}
	normalizeWindowsStats(&stats)
	return stats, nil
}

// normalizeWindowsStats moves what Docker reports for a Windows container into
// the fields a Linux one uses. Windows counts CPU time in 100 ns units and has
// its own memory and storage fields. Only Windows sets NumProcs.
func normalizeWindowsStats(stats *containertypes.StatsResponse) {
	if stats.NumProcs == 0 {
		return
	}
	stats.CPUStats.CPUUsage.TotalUsage *= 100
	if stats.CPUStats.OnlineCPUs == 0 {
		stats.CPUStats.OnlineCPUs = stats.NumProcs
	}
	if stats.MemoryStats.Usage == 0 {
		stats.MemoryStats.Usage = stats.MemoryStats.PrivateWorkingSet
	}
	if len(stats.BlkioStats.IoServiceBytesRecursive) == 0 {
		stats.BlkioStats.IoServiceBytesRecursive = []containertypes.BlkioStatEntry{
			{Op: "read", Value: stats.StorageStats.ReadSizeBytes},
			{Op: "write", Value: stats.StorageStats.WriteSizeBytes},
		}
	}
}

func (a *Agent) calculateContainerCPUPercent(containerID string, stats containertypes.StatsResponse, startedAt time.Time) float64 {
	a.cpuMu.Lock()
	defer a.cpuMu.Unlock()

	current := cpuSample{
		totalUsage:  stats.CPUStats.CPUUsage.TotalUsage,
		systemUsage: stats.CPUStats.SystemUsage,
		onlineCPUs:  stats.CPUStats.OnlineCPUs,
		read:        stats.Read,
		startedAt:   startedAt,
	}

	// Always use manual delta tracking. Docker's PreCPUStats is unreliable for
	// one-shot stats because many Docker versions don't update their internal
	// cache between non-streaming reads, causing PreCPUStats to remain stale
	// (from container start) and producing a constant lifetime-average CPU%
	// instead of a current value.
	prev, ok := a.prevContainerCPU[containerID]
	if a.runtime == RuntimePodman && ok && !prev.startedAt.IsZero() && !current.startedAt.IsZero() && !current.startedAt.Equal(prev.startedAt) {
		// A new lifetime must establish its own baseline even if the runtime's
		// clock has moved back. Timestamp ordering only compares one lifetime.
		a.prevContainerCPU[containerID] = current
		return 0
	}
	if a.runtime == RuntimePodman && ok && !prev.read.IsZero() && !current.read.IsZero() && !current.read.After(prev.read) {
		// Repeated or out-of-order responses must not move the baseline back
		// and manufacture usage in the next interval.
		return 0
	}
	if a.prevContainerCPU == nil {
		a.prevContainerCPU = make(map[string]cpuSample)
	}
	if !ok {
		// First time seeing this container - store current sample and return 0
		// On next collection cycle we'll have a previous sample to compare against
		a.prevContainerCPU[containerID] = current
		a.logger.Debug().
			Str("container_id", containerID[:12]).
			Uint64("total_usage", current.totalUsage).
			Uint64("system_usage", current.systemUsage).
			Msg("First CPU sample collected, no previous data for delta calculation")
		return 0
	}

	// We have a previous sample - update it after calculation
	a.prevContainerCPU[containerID] = current
	if a.runtime == RuntimePodman && current.totalUsage < prev.totalUsage {
		// A counter reset is not an interval sample. Start again from this baseline.
		return 0
	}

	var totalDelta float64
	if current.totalUsage >= prev.totalUsage {
		totalDelta = float64(current.totalUsage - prev.totalUsage)
	} else {
		// Counter likely reset (container restart); fall back to current reading.
		totalDelta = float64(current.totalUsage)
	}

	if totalDelta <= 0 {
		return 0
	}

	if a.runtime == RuntimePodman {
		if !prev.read.IsZero() && !current.read.IsZero() {
			elapsed := current.read.Sub(prev.read).Seconds()
			if elapsed > 0 {
				denominator := elapsed * 1e9
				if denominator > 0 {
					cpuPercent := (totalDelta / denominator) * 100.0
					result := safeFloat(cpuPercent)
					a.logger.Debug().
						Str("container_id", containerID[:12]).
						Float64("cpu_percent", result).
						Float64("total_delta", totalDelta).
						Float64("elapsed_seconds", elapsed).
						Msg("CPU calculated from Podman wall-clock delta")
					return result
				}
			}
		}

		a.logger.Debug().
			Str("container_id", containerID[:12]).
			Float64("total_delta", totalDelta).
			Bool("prev_read_zero", prev.read.IsZero()).
			Bool("current_read_zero", current.read.IsZero()).
			Msg("Podman CPU calculation failed: no valid wall-clock delta available")
		return 0
	}

	onlineCPUs := current.onlineCPUs
	if onlineCPUs == 0 {
		onlineCPUs = prev.onlineCPUs
	}
	if onlineCPUs == 0 && a.cpuCount > 0 {
		onlineCPUs = uint32(a.cpuCount)
	}
	if onlineCPUs == 0 {
		return 0
	}

	var systemDelta float64
	if current.systemUsage >= prev.systemUsage {
		systemDelta = float64(current.systemUsage - prev.systemUsage)
	}
	// If systemUsage went backward (counter reset), leave systemDelta as 0
	// to fall through to time-based calculation below

	if systemDelta > 0 {
		cpuPercent := safeFloat((totalDelta / systemDelta) * float64(onlineCPUs) * 100.0)
		a.logger.Debug().
			Str("container_id", containerID[:12]).
			Float64("cpu_percent", cpuPercent).
			Float64("total_delta", totalDelta).
			Float64("system_delta", systemDelta).
			Uint32("online_cpus", onlineCPUs).
			Msg("CPU calculated from system delta")
		return cpuPercent
	}

	// Fall back to time-based calculation. Windows has no system counter, so
	// its containers always come here. 100% is one core, as above.
	if !prev.read.IsZero() && !current.read.IsZero() {
		elapsed := current.read.Sub(prev.read).Seconds()
		if elapsed > 0 {
			denominator := elapsed * 1e9
			if denominator > 0 {
				cpuPercent := (totalDelta / denominator) * 100.0
				result := safeFloat(cpuPercent)
				a.logger.Debug().
					Str("container_id", containerID[:12]).
					Float64("cpu_percent", result).
					Float64("total_delta", totalDelta).
					Float64("elapsed_seconds", elapsed).
					Uint32("online_cpus", onlineCPUs).
					Msg("CPU calculated from time-based delta")
				return result
			}
		}
	}

	a.logger.Debug().
		Str("container_id", containerID[:12]).
		Float64("total_delta", totalDelta).
		Float64("system_delta", systemDelta).
		Bool("prev_read_zero", prev.read.IsZero()).
		Bool("current_read_zero", current.read.IsZero()).
		Msg("CPU calculation failed: no valid delta method available")
	return 0
}

func calculateMemoryUsage(stats containertypes.StatsResponse) (usage int64, limit int64, percent float64) {
	usage = int64(stats.MemoryStats.Usage)

	// Subtract only the file cache the kernel can drop, as `docker stats` does.
	// cgroup v1's "cache" also counts shared memory (tmpfs, /dev/shm, database
	// shared buffers), which cannot be dropped and counts against the limit, so
	// it stands in only when the runtime reports nothing better.
	var cacheBytes uint64
	for _, key := range []string{"total_inactive_file", "inactive_file", "cache"} {
		if value, ok := stats.MemoryStats.Stats[key]; ok {
			cacheBytes = value
			break
		}
	}

	if cacheBytes > 0 && int64(cacheBytes) < usage {
		usage -= int64(cacheBytes)
	}

	limit = int64(stats.MemoryStats.Limit)
	if limit > 0 {
		percent = (float64(usage) / float64(limit)) * 100.0
	}

	return usage, limit, safeFloat(percent)
}

func safeFloat(val float64) float64 {
	if math.IsNaN(val) || math.IsInf(val, 0) {
		return 0
	}
	return val
}

func parseTime(value string) time.Time {
	if value == "" || value == "0001-01-01T00:00:00Z" {
		return time.Time{}
	}
	if strings.Contains(value, ".") {
		if t, err := time.Parse(time.RFC3339Nano, value); err == nil {
			return t
		}
	} else {
		if t, err := time.Parse(time.RFC3339, value); err == nil {
			return t
		}
	}
	return time.Time{}
}

func randomDuration(max time.Duration) time.Duration {
	if max <= 0 {
		return 0
	}

	n, err := randIntFn(rand.Reader, big.NewInt(int64(max)))
	if err != nil {
		return 0
	}

	return time.Duration(n.Int64())
}

func summarizeBlockIO(stats containertypes.StatsResponse) *agentsdocker.ContainerBlockIO {
	if len(stats.BlkioStats.IoServiceBytesRecursive) == 0 {
		return nil
	}

	var readBytes, writeBytes uint64
	var readPresent, writePresent bool

	for _, entry := range stats.BlkioStats.IoServiceBytesRecursive {
		op := strings.ToLower(entry.Op)
		switch op {
		case "read":
			readPresent = true
			readBytes += entry.Value
		case "write":
			writePresent = true
			writeBytes += entry.Value
		}
	}

	if !readPresent && !writePresent {
		return nil
	}

	return &agentsdocker.ContainerBlockIO{
		ReadBytes:         readBytes,
		WriteBytes:        writeBytes,
		ReadBytesPresent:  &readPresent,
		WriteBytesPresent: &writePresent,
	}
}

func summarizeNetworkIO(stats containertypes.StatsResponse) (uint64, uint64) {
	if len(stats.Networks) == 0 {
		return 0, 0
	}

	var rxBytes uint64
	var txBytes uint64
	for _, network := range stats.Networks {
		rxBytes += network.RxBytes
		txBytes += network.TxBytes
	}

	return rxBytes, txBytes
}

// sensitiveEnvPatterns are substrings that, when found in an env var name (case-insensitive),
// indicate the value should be masked for security.
var sensitiveEnvPatterns = []string{
	"password", "passwd", "secret", "key", "token", "credential", "auth",
	"api_key", "apikey", "private", "access_token", "refresh_token",
	"database_url", "connection_string", "encryption",
}

// maskSensitiveEnvVars returns a copy of the environment variables with sensitive values masked.
// Environment variables whose names contain sensitive keywords will have their values replaced with "***".
func maskSensitiveEnvVars(envVars []string) []string {
	if len(envVars) == 0 {
		return nil
	}

	result := make([]string, 0, len(envVars))
	for _, env := range envVars {
		parts := strings.SplitN(env, "=", 2)
		if len(parts) != 2 {
			result = append(result, env)
			continue
		}

		name := parts[0]
		value := parts[1]

		// Check if the environment variable name contains a sensitive pattern
		lowerName := strings.ToLower(name)
		isSensitive := false
		for _, pattern := range sensitiveEnvPatterns {
			if strings.Contains(lowerName, pattern) {
				isSensitive = true
				break
			}
		}

		if isSensitive && value != "" {
			result = append(result, name+"=***")
		} else {
			result = append(result, env)
		}
	}

	return result
}

// containerNetworkMode reports how the runtime networks a container, in the
// runtime's own words: bridge, host, none, a network name, or container:<id>
// for a container that uses another container's network namespace. That last
// form is the only place the runtime says so: such a container has no network
// attachments and no published ports of its own, because both belong to the
// container it borrows from. A missing host config leaves the field empty,
// which means not reported, never "no network".
func containerNetworkMode(hostConfig *containertypes.HostConfig) string {
	if hostConfig == nil {
		return ""
	}
	return strings.TrimSpace(string(hostConfig.NetworkMode))
}

// containerAccelerators identifies hardware accelerators explicitly passed into
// a container via Docker device requests, device mappings, or device bind
// mounts (such as NVIDIA GPUs, /dev/dri render nodes, AMD /dev/kfd, Coral TPU
// /dev/apex*, or Hailo NPU /dev/hailo*). Returns nil when none are attached.
func containerAccelerators(hostConfig *containertypes.HostConfig, mounts []agentsdocker.ContainerMount) []string {
	seen := make(map[string]struct{})
	add := func(label string) {
		if label != "" {
			seen[label] = struct{}{}
		}
	}

	classifyDevicePath := func(path string) {
		normalized := strings.ToLower(strings.TrimSpace(path))
		if normalized == "" {
			return
		}
		switch {
		case strings.HasPrefix(normalized, "/dev/nvidia"):
			add("GPU")
		case strings.HasPrefix(normalized, "/dev/kfd"):
			add("AMD GPU")
		case normalized == "/dev/dri" || strings.HasPrefix(normalized, "/dev/dri/"):
			add("iGPU")
		case strings.HasPrefix(normalized, "/dev/apex"):
			add("TPU")
		case strings.HasPrefix(normalized, "/dev/hailo"):
			add("NPU")
		}
	}

	if hostConfig != nil {
		for _, req := range hostConfig.DeviceRequests {
			driver := strings.ToLower(strings.TrimSpace(req.Driver))
			hasGPUCap := false
			for _, capGroup := range req.Capabilities {
				for _, capability := range capGroup {
					if strings.EqualFold(strings.TrimSpace(capability), "gpu") {
						hasGPUCap = true
						break
					}
				}
			}
			switch {
			case strings.Contains(driver, "nvidia"):
				add("GPU")
			case strings.Contains(driver, "amd") || strings.Contains(driver, "rocm"):
				add("AMD GPU")
			case hasGPUCap:
				add("GPU")
			}
		}
		for _, dev := range hostConfig.Devices {
			classifyDevicePath(dev.PathOnHost)
			classifyDevicePath(dev.PathInContainer)
		}
		if strings.EqualFold(strings.TrimSpace(hostConfig.Runtime), "nvidia") {
			add("GPU")
		}
	}

	for _, mount := range mounts {
		classifyDevicePath(mount.Source)
		classifyDevicePath(mount.Destination)
	}

	if len(seen) == 0 {
		return nil
	}
	out := make([]string, 0, len(seen))
	for label := range seen {
		out = append(out, label)
	}
	sort.Strings(out)
	return out
}

// containerRestartPolicyName reports Docker's restart policy for a container
// in its canonical lower-case form. Docker returns an empty name for a
// container created without a policy on older API versions; that is the same
// as "no", and it is reported as "no" so the server can tell a container
// Docker will not restart from one whose policy the agent never sent.
func containerRestartPolicyName(hostConfig *containertypes.HostConfig) string {
	if hostConfig == nil {
		return ""
	}
	name := strings.ToLower(strings.TrimSpace(string(hostConfig.RestartPolicy.Name)))
	if name == "" {
		return string(containertypes.RestartPolicyDisabled)
	}
	return name
}
