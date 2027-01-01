package hostmetrics

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	"github.com/rcourtman/pulse-go-rewrite/pkg/fsfilters"
	"github.com/rs/zerolog/log"
	gopsutilcommon "github.com/shirou/gopsutil/v4/common"
	gocpu "github.com/shirou/gopsutil/v4/cpu"
	godisk "github.com/shirou/gopsutil/v4/disk"
	goload "github.com/shirou/gopsutil/v4/load"
	gomem "github.com/shirou/gopsutil/v4/mem"
	gonet "github.com/shirou/gopsutil/v4/net"
)

// System call wrappers for testing
var (
	cpuCounts      = gocpu.CountsWithContext
	cpuPercent     = gocpu.PercentWithContext
	cpuTimes       = gocpu.TimesWithContext
	loadAvg        = goload.AvgWithContext
	virtualMemory  = gomem.VirtualMemoryWithContext
	swapMemory     = gomem.SwapMemoryWithContext
	diskPartitions = partitionsVisibleToAgent
	diskUsage      = godisk.UsageWithContext
	diskIOCounters = godisk.IOCountersWithContext
	netInterfaces  = gonet.InterfacesWithContext
	netIOCounters  = gonet.IOCountersWithContext
	readLinkInfo   = readPhysicalLinkInfo
	readZFSARCSize = readARCSize
)

// partitionsVisibleToAgent asks gopsutil to enumerate the mount namespace the
// collector actually runs in. gopsutil otherwise prefers /proc/1/mountinfo on
// Linux. A systemd service with PrivateTmp (as installed by Pulse) has its own
// mount namespace, so PID 1 can omit mounts that the collector can access and
// that an operator explicitly selected with --disk-include.
//
// Containerised collectors can deliberately point gopsutil at host procfs.
// Preserve either form of that override rather than replacing it with the
// container process's namespace.
func partitionsVisibleToAgent(ctx context.Context, all bool) ([]godisk.PartitionStat, error) {
	return listPartitions(mountEnumerationContext(ctx), all)
}

func mountEnumerationContext(ctx context.Context) context.Context {
	if runtime.GOOS != "linux" || hasConfiguredHostProc(ctx) {
		return ctx
	}
	env := cloneGopsutilEnv(ctx)
	env[gopsutilcommon.HostProcMountinfo] = "/proc/self/mountinfo"
	return context.WithValue(ctx, gopsutilcommon.EnvKey, env)
}

func hasConfiguredHostProc(ctx context.Context) bool {
	if strings.TrimSpace(os.Getenv("HOST_PROC")) != "" || strings.TrimSpace(os.Getenv("HOST_PROC_MOUNTINFO")) != "" {
		return true
	}
	env, _ := ctx.Value(gopsutilcommon.EnvKey).(gopsutilcommon.EnvMap)
	return strings.TrimSpace(env[gopsutilcommon.HostProcEnvKey]) != "" || strings.TrimSpace(env[gopsutilcommon.HostProcMountinfo]) != ""
}

func cloneGopsutilEnv(ctx context.Context) gopsutilcommon.EnvMap {
	cloned := make(gopsutilcommon.EnvMap)
	env, _ := ctx.Value(gopsutilcommon.EnvKey).(gopsutilcommon.EnvMap)
	for key, value := range env {
		cloned[key] = value
	}
	return cloned
}

// diskUsageTimeout bounds a single mountpoint usage syscall. statfs on a
// healthy filesystem answers in microseconds; a hard-mounted network
// filesystem whose server is unreachable blocks it in an uninterruptible
// kernel wait, which would otherwise freeze the whole reporting cycle.
var diskUsageTimeout = 5 * time.Second

// stuckDiskMounts tracks all in-flight usage calls, including calls that have
// not timed out yet. Host and Docker collectors share the same mount probes.
// Entries are inserted and deleted on every healthy probe. A locked, typed map
// avoids sync.Map's per-entry bookkeeping for this short-lived workload.
// Never hold the lock across a syscall or a wait.
var stuckDiskMounts = struct {
	sync.Mutex
	calls map[string]*diskUsageCall
}{calls: make(map[string]*diskUsageCall)}

type diskUsageCall struct {
	done     chan struct{}
	deadline time.Time
	usage    *godisk.UsageStat
	err      error
}

// guardedDiskUsage bounds the wait for a mount probe and leaves at most one
// syscall in flight per mountpoint, even when reporting loops overlap.
func guardedDiskUsage(ctx context.Context, mountpoint string) (*godisk.UsageStat, error) {
	// Do not admit potentially uninterruptible work for an expired collection.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	stuckDiskMounts.Lock()
	call, loaded := stuckDiskMounts.calls[mountpoint]
	if !loaded {
		call = &diskUsageCall{
			done:     make(chan struct{}),
			deadline: time.Now().Add(diskUsageTimeout),
		}
		stuckDiskMounts.calls[mountpoint] = call
	}
	stuckDiskMounts.Unlock()
	if !loaded {
		go func() {
			call.usage, call.err = diskUsage(ctx, mountpoint)
			// Retire and publish together so a caller returning this result
			// cannot leave a completed probe available to a later collection.
			stuckDiskMounts.Lock()
			delete(stuckDiskMounts.calls, mountpoint)
			close(call.done)
			stuckDiskMounts.Unlock()
			if time.Now().After(call.deadline) {
				log.Info().Str("mount", mountpoint).Msg("disk: stalled usage call returned, mount re-included")
			}
		}()
	}

	timer := time.NewTimer(time.Until(call.deadline))
	defer timer.Stop()
	select {
	case <-call.done:
		return call.usage, call.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		if !loaded {
			log.Warn().Str("mount", mountpoint).Dur("timeout", diskUsageTimeout).Msg("disk: usage call did not answer, excluding mount until it does (unresponsive network mount?)")
		}
		return nil, fmt.Errorf("usage call for %s did not answer within %s", mountpoint, diskUsageTimeout)
	}
}

// wholeAPFSContainerUsage reports how full an APFS volume's container is. Every
// volume in a container draws on the same free space, and macOS keeps a user's
// files on a different volume from "/". gopsutil counts only the volume it was
// asked about (since 4.26.11), so a Mac with 4 GB left read as half empty.
// The reading may be shared with another collector, so it is copied.
func wholeAPFSContainerUsage(fstype string, usage *godisk.UsageStat) *godisk.UsageStat {
	if !strings.EqualFold(fstype, "apfs") || usage.Total == 0 || usage.Free > usage.Total {
		return usage
	}
	whole := *usage
	whole.Used = usage.Total - usage.Free
	whole.UsedPercent = float64(whole.Used) / float64(usage.Total) * 100
	return &whole
}

// Snapshot represents a host resource utilisation sample.
type Snapshot struct {
	CPUUsagePercent float64
	CPUCount        int
	LoadAverage     []float64
	Memory          agentshost.MemoryMetric
	Disks           []agentshost.Disk
	DiskIO          []agentshost.DiskIO
	Network         []agentshost.NetworkInterface
	// Routing is the host's default gateways and DNS servers; nil when the
	// host states neither or the platform exposes neither.
	Routing *agentshost.NetworkRouting
	// ActivePeers lists established internal TCP peers read passively from the
	// kernel socket table; nil when unavailable or empty.
	ActivePeers []agentshost.NetworkPeer
	// IOCountersCollectedAt is when the cumulative DiskIO and Network counters
	// were read: stamped right after the network read, which follows the disk
	// read with only the interface listing between them.
	IOCountersCollectedAt time.Time
}

// ioCountersReadNow stamps IOCountersCollectedAt; tests replace it.
var ioCountersReadNow = func() time.Time { return time.Now().UTC() }

// Collector owns the CPU baseline for one reporting loop. Its zero value is
// ready to use. Retain it across reports; do not copy it after first use.
type Collector struct {
	cpu cpuUsageTracker
}

// Collect gathers metrics using this reporting loop's CPU baseline.
func (c *Collector) Collect(ctx context.Context, diskExclude []string) (Snapshot, error) {
	return c.CollectWithDiskFilters(ctx, diskExclude, nil)
}

var defaultCollector Collector

// Collect gathers a point-in-time snapshot of host resource utilisation.
// diskExclude contains user-defined patterns for devices or mount points to
// exclude. It preserves the original API for callers that do not need includes.
// Package-level calls share a baseline; independent reporting loops must use
// their own retained Collector.
func Collect(ctx context.Context, diskExclude []string) (Snapshot, error) {
	return CollectWithDiskFilters(ctx, diskExclude, nil)
}

// CollectWithDiskFilters gathers a snapshot with user-defined disk exclusions
// and includes. Includes opt matching filesystems back in after Pulse's
// automatic pseudo-filesystem filtering. Explicit exclusions always win.
func CollectWithDiskFilters(ctx context.Context, diskExclude, diskInclude []string) (Snapshot, error) {
	return defaultCollector.CollectWithDiskFilters(ctx, diskExclude, diskInclude)
}

// CollectWithDiskFilters gathers metrics with this loop's CPU baseline and
// applies the same disk filtering as the package-level convenience function.
func (c *Collector) CollectWithDiskFilters(ctx context.Context, diskExclude, diskInclude []string) (Snapshot, error) {
	collectCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	var snapshot Snapshot

	if cpuCount, err := cpuCounts(collectCtx, true); err == nil {
		snapshot.CPUCount = cpuCount
	} else {
		log.Debug().Err(err).Msg("hostmetrics: failed to collect cpu count")
	}

	if cpuUsage, err := c.cpu.collect(collectCtx); err == nil {
		snapshot.CPUUsagePercent = cpuUsage
	} else {
		log.Debug().Err(err).Msg("hostmetrics: failed to collect cpu usage")
	}

	// On Windows the first call starts the sampler behind every later one, and
	// the sampler ends with the context it was given.
	if loadAvg, err := loadAvg(context.WithoutCancel(ctx)); err == nil && loadAvg != nil {
		snapshot.LoadAverage = []float64{loadAvg.Load1, loadAvg.Load5, loadAvg.Load15}
	} else if err != nil {
		log.Debug().Err(err).Msg("hostmetrics: failed to collect load average")
	}

	memStats, err := virtualMemory(collectCtx)
	if err != nil {
		log.Error().Err(err).Msg("failed to collect memory stats")
		return Snapshot{}, fmt.Errorf("memory stats: %w", err)
	}

	freeBytes := memStats.Free
	usedBytes := memStats.Used
	usedPercent := memStats.UsedPercent

	if memStats.Total > 0 && memStats.Available > 0 && memStats.Available <= memStats.Total {
		usedBytes = memStats.Total - memStats.Available
		usedPercent = memoryUsagePercent(usedBytes, memStats.Total)
	}

	// Reclaimable page cache: Available counts the pages the kernel would hand
	// back under pressure on top of truly-free ones, so the gap is buff/cache.
	// Reported separately so the memory bar can show used | cache | free.
	cacheBytes := uint64(0)
	if memStats.Available > memStats.Free {
		cacheBytes = memStats.Available - memStats.Free
	}

	// ZFS ARC memory is reclaimable under pressure but is counted as "used" by
	// both FreeBSD (wired memory) and Linux (not in MemAvailable, openzfs/zfs#10255).
	// Move it from Used to Cache, not Free. Refs: #1264/#1051/#4340.
	if arcSize, err := readZFSARCSize(); err == nil && arcSize > 0 && usedBytes <= memStats.Total {
		available := memStats.Total - usedBytes
		cacheBytes = min(cacheBytes, available)
		freeBytes = available - cacheBytes
		arc := min(arcSize, usedBytes)
		usedBytes -= arc
		cacheBytes += arc
		usedPercent = memoryUsagePercent(usedBytes, memStats.Total)
	}

	swapTotal, swapUsed := swapUsage(collectCtx, runtime.GOOS, memStats)

	snapshot.Memory = agentshost.MemoryMetric{
		TotalBytes: int64(memStats.Total),
		UsedBytes:  int64(usedBytes),
		FreeBytes:  int64(freeBytes),
		CacheBytes: int64(cacheBytes),
		Usage:      usedPercent,
		SwapTotal:  swapTotal,
		SwapUsed:   swapUsed,
	}

	snapshot.Disks = collectDisksWithIncludes(collectCtx, diskExclude, diskInclude)
	snapshot.DiskIO = collectDiskIO(collectCtx, diskExclude)
	snapshot.Network = collectNetwork(collectCtx)
	snapshot.IOCountersCollectedAt = ioCountersReadNow()
	snapshot.Routing = collectRouting()
	snapshot.ActivePeers = collectActivePeers()

	return snapshot, nil
}

// swapUsage returns swap in bytes. gopsutil fills the swap fields of its memory
// reading only on Linux, from meminfo; elsewhere swap is a separate call. Linux
// must not make that call: inside a container it answers for the host.
func swapUsage(ctx context.Context, goos string, memStats *gomem.VirtualMemoryStat) (total, used int64) {
	swapTotal, swapFree := memStats.SwapTotal, memStats.SwapFree
	if goos != "linux" {
		swap, err := swapMemory(ctx)
		if err != nil || swap == nil {
			// FreeBSD answers with an error when no swap is set up.
			log.Debug().Err(err).Msg("hostmetrics: no swap reading")
			return 0, 0
		}
		swapTotal, swapFree = swap.Total, swap.Free
	}
	// On Windows the total is the commit limit minus memory, which can wrap.
	if swapTotal > math.MaxInt64 {
		return 0, 0
	}
	if swapTotal > swapFree {
		used = int64(swapTotal - swapFree)
	}
	return int64(swapTotal), used
}

func memoryUsagePercent(usedBytes, totalBytes uint64) float64 {
	if totalBytes == 0 {
		return 0
	}
	percent := float64(usedBytes) / float64(totalBytes) * 100.0
	if percent < 0 {
		return 0
	}
	if percent > 100 {
		return 100
	}
	return percent
}

// cpuUsageTracker computes CPU usage as the busy/total delta of the cumulative
// CPU time counters between consecutive collections, so the reported value
// averages over the whole report interval instead of a 1-second spot sample.
// Short spot samples badly overstate CPU on mostly-idle guests and block the
// collect path for a full second (issue #1648).
type cpuUsageTracker struct {
	mu      sync.Mutex
	prev    gocpu.TimesStat
	hasPrev bool
}

func (t *cpuUsageTracker) collect(ctx context.Context) (float64, error) {
	times, err := cpuTimes(ctx, false)
	if err != nil || len(times) == 0 {
		return spotCPUUsage(ctx)
	}
	cur := times[0]

	t.mu.Lock()
	prev, hasPrev := t.prev, t.hasPrev
	t.prev, t.hasPrev = cur, true
	t.mu.Unlock()

	if !hasPrev {
		// No baseline yet on the very first collection.
		return spotCPUUsage(ctx)
	}

	prevTotal, prevBusy := cpuBusyTotal(prev)
	curTotal, curBusy := cpuBusyTotal(cur)
	if curBusy < prevBusy || curTotal <= prevTotal {
		// Counters went backwards (reboot, VM migration) or did not advance.
		return spotCPUUsage(ctx)
	}

	return clampPercent((curBusy - prevBusy) / (curTotal - prevTotal) * 100), nil
}

// cpuBusyTotal mirrors gopsutil's getAllBusy: guest time is already folded
// into user/nice by the Linux kernel, so it is subtracted from the total to
// avoid double counting (it is zero on other platforms), and iowait counts
// as idle.
func cpuBusyTotal(t gocpu.TimesStat) (total, busy float64) {
	return cpuBusyTotalOn(runtime.GOOS, t)
}

func cpuBusyTotalOn(goos string, t gocpu.TimesStat) (total, busy float64) {
	total = t.Total() - t.Guest - t.GuestNice
	if goos == "windows" {
		// The kernel time of Windows, here System, includes interrupts.
		total -= t.Irq
	}
	busy = total - t.Idle - t.Iowait
	return total, busy
}

// spotCPUUsage is the legacy blocking 1-second sample, kept as the fallback
// when no cross-interval delta is available.
func spotCPUUsage(ctx context.Context) (float64, error) {
	percentages, err := cpuPercent(ctx, time.Second, false)
	if err != nil {
		return 0, err
	}
	if len(percentages) == 0 {
		return 0, nil
	}
	return clampPercent(percentages[0]), nil
}

// skipsReadOnlyMount leaves out a filesystem that was mounted read-only on
// purpose. The root always counts, including the sealed one on a Mac, which
// measures the space it shares. So does ZFS: a read-only replica still fills
// its pool.
func skipsReadOnlyMount(part godisk.PartitionStat, protection mountProtection) bool {
	return protection.deliberate() && part.Mountpoint != "/" &&
		!strings.EqualFold(part.Fstype, "zfs") && !strings.EqualFold(part.Fstype, "fuse.zfs")
}

// apfsContainerDevice names the container an APFS volume or snapshot is in:
// /dev/disk3s5 and /dev/disk3s1s1 both share the space of /dev/disk3.
func apfsContainerDevice(device string) string {
	if number, ok := strings.CutPrefix(device, "/dev/disk"); ok {
		number, _, _ = strings.Cut(number, "s")
		return "/dev/disk" + number
	}
	return device
}

func collectDisksWithIncludes(ctx context.Context, diskExclude, diskInclude []string) []agentshost.Disk {
	partitions, err := diskPartitions(ctx, true)
	if err != nil {
		log.Debug().Err(err).Msg("disk: failed to list partitions")
		return nil
	}
	log.Debug().Int("count", len(partitions)).Msg("disk: discovered partitions")

	disks := make([]agentshost.Disk, 0, len(partitions))
	// Only the last filesystem mounted at a path can be seen. An automounted
	// disk comes after the autofs placeholder it covers.
	visible := make(map[string]int, len(partitions))
	for index, part := range partitions {
		visible[part.Mountpoint] = index
	}
	zfsDatasets := make([]zfsDatasetUsage, 0)

	// Track device+total combinations to deduplicate shared folders (Synology, BTRFS bind mounts).
	// Key: "device:total_bytes", Value: mountpoint we already recorded.
	// This prevents counting the same underlying volume multiple times. Related to #953.
	deviceTotals := make(map[string]string, len(partitions))
	protections := mountProtections(ctx, partitions)

	for index, part := range partitions {
		if part.Mountpoint == "" || visible[part.Mountpoint] != index {
			continue
		}

		// Check user-defined exclusions first (issue #896, #1142)
		// Check both device path and mountpoint to support patterns like "/dev/sda" or "/mnt/backup"
		if fsfilters.MatchesDiskExclude(part.Device, part.Mountpoint, diskExclude) {
			continue
		}

		explicitlyIncluded := fsfilters.MatchesDiskInclude(part.Device, part.Mountpoint, diskInclude)
		protection := protections[part.Mountpoint]
		readOnly := skipsReadOnlyMount(part, protection)
		if readOnly && !explicitlyIncluded {
			continue
		}
		isZFS := strings.EqualFold(part.Fstype, "zfs") || strings.EqualFold(part.Fstype, "fuse.zfs")
		hiddenSystemMount := fsfilters.IsHiddenSystemMount(part.Opts)

		// Type- and mountpoint-based skips need no usage data. Deciding them
		// before the usage syscall keeps mounts that would be discarded
		// anyway, hard NFS and CIFS mounts in particular, from stalling the
		// collector inside statfs. ZFS stays after usage collection because
		// its datasets are aggregated before this filter applies.
		if !isZFS && !explicitlyIncluded {
			if hiddenSystemMount {
				continue
			}
			if shouldSkip, _ := fsfilters.ShouldSkipFilesystem(part.Fstype, part.Mountpoint, 0, 0); shouldSkip {
				continue
			}
		}

		usage, err := guardedDiskUsage(ctx, part.Mountpoint)
		if err != nil {
			log.Debug().Err(err).Str("mount", part.Mountpoint).Str("device", part.Device).Str("fstype", part.Fstype).Msg("disk: failed to get usage")
			continue
		}
		usage = wholeAPFSContainerUsage(part.Fstype, usage)
		if usage.Total == 0 {
			log.Debug().Str("mount", part.Mountpoint).Str("device", part.Device).Str("fstype", part.Fstype).Msg("disk: skipping partition with zero total")
			continue
		}

		if strings.EqualFold(part.Fstype, "zfs") || strings.EqualFold(part.Fstype, "fuse.zfs") {
			pool := zfsPoolFromDevice(part.Device)
			if pool == "" {
				log.Debug().Str("device", part.Device).Str("mount", part.Mountpoint).Msg("disk: zfs partition with empty pool name, skipping")
				continue
			}
			if fsfilters.ShouldIgnoreReadOnlyFilesystem(part.Fstype, usage.Total, usage.Used) {
				log.Debug().Str("pool", pool).Str("mount", part.Mountpoint).Msg("disk: zfs read-only filesystem, skipping")
				continue
			}

			log.Debug().Str("pool", pool).Str("dataset", part.Device).Str("mount", part.Mountpoint).Uint64("total", usage.Total).Uint64("used", usage.Used).Msg("disk: collected zfs dataset")
			zfsDatasets = append(zfsDatasets, zfsDatasetUsage{
				Pool:       pool,
				Dataset:    part.Device,
				Mountpoint: part.Mountpoint,
				Total:      usage.Total,
				Used:       usage.Used,
				Free:       usage.Free,
			})
			continue
		}

		// Skip filesystems that shouldn't be counted toward disk usage:
		// - Read-only filesystems (squashfs, erofs, iso9660) - always report near-full
		// - Virtual/pseudo filesystems (tmpfs, devtmpfs, cgroup, etc.)
		// - Container overlay paths (Docker/Podman layers on ZFS, including TrueNAS .ix-apps)
		// See issues #505, #690, #718, #790.
		automaticallyFiltered, _ := fsfilters.ShouldSkipFilesystem(part.Fstype, part.Mountpoint, usage.Total, usage.Used)
		automaticallyFiltered = automaticallyFiltered || hiddenSystemMount || readOnly
		if automaticallyFiltered && !explicitlyIncluded {
			continue
		}

		// Deduplicate normally visible storage by device + total bytes (issue
		// #953). Synology NAS and similar systems create multiple shared folders
		// that report the same underlying capacity. Automatically filtered
		// filesystems are different: generic sources such as "tmpfs" can name
		// multiple independent mounts with equal capacity, and these entries are
		// present only because the operator explicitly selected each one.
		if !automaticallyFiltered {
			device := part.Device
			if !explicitlyIncluded && strings.EqualFold(part.Fstype, "apfs") {
				device = apfsContainerDevice(device)
			}
			deviceKey := fmt.Sprintf("%s:%d", device, usage.Total)
			if existingMount, exists := deviceTotals[deviceKey]; exists {
				// Prefer shorter/shallower mountpoints (e.g., /volume1 over /volume1/docker).
				// A writable mount goes before a read-only view of the same disk.
				// The root keeps its place either way.
				keepExisting := len(part.Mountpoint) >= len(existingMount)
				if view := protections[existingMount].mount; view != protection.mount && part.Mountpoint != "/" && existingMount != "/" {
					keepExisting = protection.mount
				}
				if keepExisting {
					continue
				}
				// This mountpoint is the better name - remove the old entry and use this one
				for i := len(disks) - 1; i >= 0; i-- {
					if disks[i].Mountpoint == existingMount {
						disks = append(disks[:i], disks[i+1:]...)
						break
					}
				}
			}
			deviceTotals[deviceKey] = part.Mountpoint
		}

		disks = append(disks, agentshost.Disk{
			ExplicitlyIncluded: explicitlyIncluded,
			Device:             part.Device,
			Mountpoint:         part.Mountpoint,
			Filesystem:         part.Fstype,
			Type:               part.Fstype,
			TotalBytes:         int64(usage.Total),
			UsedBytes:          int64(usage.Used),
			FreeBytes:          int64(usage.Free),
			Usage:              usage.UsedPercent,
		})
	}

	zfsDisks := summarizeZFSPools(ctx, zfsDatasets)
	enrichZFSPoolDisksWithDatasets(ctx, zfsDisks, zfsDatasets)
	log.Debug().Int("zfsDatasets", len(zfsDatasets)).Int("zfsDisks", len(zfsDisks)).Int("regularDisks", len(disks)).Msg("disk: collection summary")
	disks = append(disks, zfsDisks...)

	sort.Slice(disks, func(i, j int) bool { return disks[i].Mountpoint < disks[j].Mountpoint })
	return disks
}

// lastNetIOCounters holds the last interface counters that could be read. macOS
// and FreeBSD get them from a command, which fails when a report is late.
var lastNetIOCounters atomic.Pointer[[]gonet.IOCountersStat]

func collectNetwork(ctx context.Context) []agentshost.NetworkInterface {
	ifaces, err := netInterfaces(ctx)
	if err != nil {
		log.Debug().Err(err).Msg("network: failed to list interfaces")
		return nil
	}

	ioCounters, err := netIOCounters(ctx, true)
	if err != nil {
		// Zeros would make the whole count since boot look like new traffic
		// when the next read succeeds.
		log.Debug().Err(err).Msg("network: failed to get interface io counters, keeping the last ones")
		ioCounters = nil
		if last := lastNetIOCounters.Load(); last != nil {
			ioCounters = *last
		}
	} else {
		lastNetIOCounters.Store(&ioCounters)
	}
	ioMap := make(map[string]gonet.IOCountersStat, len(ioCounters))
	for _, stat := range ioCounters {
		ioMap[stat.Name] = stat
	}

	addressed := make(map[string]bool, len(ifaces))
	for _, iface := range ifaces {
		addressed[iface.Name] = len(iface.Addrs) > 0
	}

	interfaces := make([]agentshost.NetworkInterface, 0, len(ifaces))

	for _, iface := range ifaces {
		if isLoopback(iface.Flags) {
			continue
		}

		addresses := make([]string, 0, len(iface.Addrs))
		for _, addr := range iface.Addrs {
			if addr.Addr != "" {
				addresses = append(addresses, addr.Addr)
			}
		}
		link := readLinkInfo(iface.Name)
		physical := link.physical

		ifaceEntry := agentshost.NetworkInterface{
			Name:      iface.Name,
			MAC:       iface.HardwareAddr,
			Addresses: addresses,
			LinkUp:    link.linkUp,
		}
		if link.speedMbps > 0 {
			speed := link.speedMbps
			ifaceEntry.SpeedMbps = &speed
		}
		switch {
		case len(addresses) > 0 && addressed[link.master]:
			// A port can have an address too: Docker leaves an IPv6
			// link-local one on every container's veth. Its traffic is
			// counted on the bridge, as for a port without an address.
		case len(addresses) > 0:
			counter := ioMap[iface.Name]
			ifaceEntry.RXBytes = counter.BytesRecv
			ifaceEntry.TXBytes = counter.BytesSent
		case physical:
			// A port with no address of its own (eno1 enslaved to vmbr0, a
			// bond member) is still hardware the host has. Report it as
			// inventory without counters: its traffic is already counted
			// on the addressed bridge or bond, and the server sums every
			// reported counter into the host's network rate.
			ifaceEntry.Addresses = nil
		default:
			continue
		}

		interfaces = append(interfaces, ifaceEntry)
	}

	sort.Slice(interfaces, func(i, j int) bool { return interfaces[i].Name < interfaces[j].Name })
	log.Debug().Int("count", len(interfaces)).Msg("network: collected interfaces")
	return interfaces
}

const sysClassNet = "/sys/class/net"

// linkInfo is what sysfs says about one network interface.
type linkInfo struct {
	// physical is true for a port backed by a device (a NIC, Wi-Fi card, USB
	// adapter or a VM's virtual NIC) rather than a software interface such
	// as a bridge, bond, veth, tap or tunnel.
	physical bool
	// speedMbps is the negotiated link speed, 0 when the driver reports none.
	speedMbps int64
	// linkUp is nil when link state was not observed.
	linkUp *bool
	// master is the bridge, bond or other interface this one is a port of.
	master string
}

// readPhysicalLinkInfo reads an interface's link facts from Linux sysfs;
// elsewhere the path is absent and every interface reads as software.
//
// Software interfaces return no speed even when the kernel invents one (a
// veth reads 10000), so a container never claims a 10G link.
func readPhysicalLinkInfo(name string) linkInfo {
	return readPhysicalLinkInfoFrom(sysClassNet, name)
}

func readPhysicalLinkInfoFrom(root, name string) linkInfo {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return linkInfo{}
	}
	dir := filepath.Join(root, name)
	var info linkInfo
	if master, err := os.Readlink(filepath.Join(dir, "master")); err == nil {
		info.master = filepath.Base(master)
	}
	if _, err := os.Stat(filepath.Join(dir, "device")); err != nil {
		return info
	}
	info.physical = true
	// Only the two carrier values establish link state. A read error can
	// also be a missing file, a permission issue or a driver limitation.
	if raw, err := os.ReadFile(filepath.Join(dir, "carrier")); err == nil {
		switch strings.TrimSpace(string(raw)) {
		case "0":
			info.linkUp = new(false)
		case "1":
			info.linkUp = new(true)
		}
	}
	// Linux may not report carrier on an administratively down port. Keep
	// reporting down in that case only when sysfs independently confirms it.
	if info.linkUp == nil {
		const iffUp = 1 // Linux IFF_UP, from the sysfs flags bitmask.
		if raw, err := os.ReadFile(filepath.Join(dir, "flags")); err == nil {
			if flags, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 0, 32); err == nil && flags&iffUp == 0 {
				info.linkUp = new(false)
			}
		}
	}
	// A speed after confirmed link loss can be stale. Unavailable carrier
	// alone does not invalidate an otherwise usable speed.
	if info.linkUp != nil && !*info.linkUp {
		return info
	}
	// A link that is down, or a driver without link settings (Wi-Fi), fails
	// the read with EINVAL or returns -1.
	if raw, err := os.ReadFile(filepath.Join(dir, "speed")); err == nil {
		if speed, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64); err == nil && speed > 0 {
			info.speedMbps = speed
		}
	}
	return info
}

func isLoopback(flags []string) bool {
	for _, flag := range flags {
		if strings.EqualFold(flag, "loopback") {
			return true
		}
	}
	return false
}

// collectDiskIO gathers I/O statistics for physical block devices.
// Only reports whole disks (nvme0n1, sda), not partitions (nvme0n1p1, sda1).
// Respects user-defined disk exclusions to avoid reporting excluded devices.
func collectDiskIO(ctx context.Context, diskExclude []string) []agentshost.DiskIO {
	// Without this option gopsutil gives the Windows times in seconds.
	//nolint:revive,staticcheck // gopsutil defines the key as a plain string
	counters, err := diskIOCounters(context.WithValue(ctx, godisk.WillBeDeletedOptInWindowsIOTimeMs, true))
	if err != nil {
		log.Debug().Err(err).Msg("diskio: failed to read disk io counters")
		return nil
	}

	counters = mergeNVMeMultipathCounters(counters)

	devices := make([]agentshost.DiskIO, 0, len(counters))
	for name, stats := range counters {
		// Skip partitions - only report whole devices
		if isPartition(name) {
			continue
		}
		// Skip devices whose counters are not host physical disk activity
		// (loop, ram, zram, dm- aggregates, and ZFS zvols). ZFS-backed
		// Proxmox hosts expose one zd<N> device per zvol, so without this a
		// host with a few hundred guests reports a few hundred phantom
		// disks on every collection cycle (issue #1671).
		//
		// Deliberately NOT fsfilters.IsVirtualBlockDevice: that answers
		// "can this report SMART" and would drop vd*/xvd*, which are the
		// real disks of any agent running inside a VM.
		if fsfilters.IsNonPhysicalDiskIODevice(name) {
			continue
		}
		// Skip user-excluded devices (issue #1142)
		if fsfilters.MatchesDeviceExclude(name, diskExclude) {
			continue
		}

		devices = append(devices, agentshost.DiskIO{
			Device:     name,
			ReadBytes:  stats.ReadBytes,
			WriteBytes: stats.WriteBytes,
			ReadOps:    stats.ReadCount,
			WriteOps:   stats.WriteCount,
			ReadTime:   stats.ReadTime,
			WriteTime:  stats.WriteTime,
			IOTime:     stats.IoTime,
		})
	}

	sort.Slice(devices, func(i, j int) bool { return devices[i].Device < devices[j].Device })
	log.Debug().Int("count", len(devices)).Msg("diskio: collected devices")
	return devices
}

// mergeNVMeMultipathCounters leaves one entry per NVMe disk. Newer kernels count
// multipath I/O on both the disk and its paths; older ones, 5.15 among them,
// only on the paths, so there the disk takes over their sum.
func mergeNVMeMultipathCounters(counters map[string]godisk.IOCountersStat) map[string]godisk.IOCountersStat {
	paths := make(map[string]godisk.IOCountersStat)
	merged := make(map[string]godisk.IOCountersStat, len(counters))
	for name, stats := range counters {
		disk, ok := fsfilters.NVMeMultipathDisk(name)
		if !ok {
			merged[name] = stats
			continue
		}
		sum := paths[disk]
		sum.ReadBytes += stats.ReadBytes
		sum.WriteBytes += stats.WriteBytes
		sum.ReadCount += stats.ReadCount
		sum.WriteCount += stats.WriteCount
		sum.ReadTime += stats.ReadTime
		sum.WriteTime += stats.WriteTime
		sum.IoTime += stats.IoTime
		paths[disk] = sum
	}
	for disk, sum := range paths {
		if own := merged[disk]; own.ReadCount == 0 && own.WriteCount == 0 {
			merged[disk] = sum
		}
	}
	return merged
}

// isPartition returns true if the device name looks like a partition
// e.g., sda1, nvme0n1p1, mmcblk0p1, vda2. Devices whose whole-disk name
// already ends in a digit use a p<partition-number> suffix; treating only
// NVMe that way lets the parent and partitions of MMC, MD, and persistent
// memory devices through and double-counts their kernel I/O counters.
func isPartition(name string) bool {
	// Whole-device names ending in a digit separate their partition number
	// with "p": nvme0n1p1, mmcblk0p1, md0p1, pmem0p1, and zd0p1.
	if idx := strings.LastIndexByte(name, 'p'); idx > 0 && idx < len(name)-1 && name[idx-1] >= '0' && name[idx-1] <= '9' {
		partitionNumber := name[idx+1:]
		allDigits := true
		for i := 0; i < len(partitionNumber); i++ {
			if partitionNumber[i] < '0' || partitionNumber[i] > '9' {
				allDigits = false
				break
			}
		}
		if allDigits {
			return true
		}
	}
	// Traditional partitions: sda1, vda2, hda1
	if len(name) > 2 {
		last := name[len(name)-1]
		if last >= '0' && last <= '9' {
			// Check if second-to-last is a letter (sda1) or also a digit (sda10)
			secondLast := name[len(name)-2]
			if (secondLast >= 'a' && secondLast <= 'z') || (secondLast >= '0' && secondLast <= '9') {
				// Exclude things like "md0" (whole device) - check for common prefixes
				if strings.HasPrefix(name, "sd") || strings.HasPrefix(name, "vd") ||
					strings.HasPrefix(name, "hd") || strings.HasPrefix(name, "xvd") {
					return true
				}
			}
		}
	}
	return false
}
