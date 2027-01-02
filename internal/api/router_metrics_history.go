package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/api/chartapi"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	unifiedresources "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/diskinventory"
	metricstore "github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
	"github.com/rs/zerolog/log"
)

// handleMetricsStoreStats returns statistics about the persistent metrics store
func (r *Router) handleMetricsStoreStats(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Use tenant-aware monitor
	monitor := r.getTenantMonitor(req.Context())
	if monitor == nil {
		http.Error(w, "Monitor not available", http.StatusInternalServerError)
		return
	}

	store := monitor.GetMetricsStore()
	if store == nil {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"enabled": false,
			"error":   "Persistent metrics store not initialized",
		})
		return
	}

	stats := store.GetStats()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]interface{}{
		"enabled":                   true,
		"dbSize":                    stats.DBSize,
		"countsAvailable":           stats.CountsAvailable,
		"rawCount":                  stats.RawCount,
		"minuteCount":               stats.MinuteCount,
		"hourlyCount":               stats.HourlyCount,
		"dailyCount":                stats.DailyCount,
		"totalWrites":               stats.TotalWrites,
		"bufferSize":                stats.BufferSize,
		"writeQueueDepth":           stats.WriteQueueDepth,
		"writeQueueCapacity":        stats.WriteQueueCapacity,
		"droppedBatches":            stats.DroppedBatches,
		"writeStalled":              stats.WriteStalled,
		"writeStallDurationSeconds": stats.WriteStallDurationSeconds,
		"activeWritePhase":          stats.ActiveWritePhase,
		"consecutiveWriteErrors":    stats.ConsecutiveWriteErrors,
		"lastWriteError":            stats.LastWriteError,
		"lastFlush":                 stats.LastFlush,
		"lastRollup":                stats.LastRollup,
		"lastRetention":             stats.LastRetention,
	}); err != nil {
		log.Error().Err(err).Msg("Failed to encode metrics store stats")
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}

const maxMetricsHistoryDays = 365

const maxMetricsHistoryDuration = maxMetricsHistoryDays * 24 * time.Hour

const maxMetricsHistoryWindowMillis int64 = maxMetricsHistoryDays * 24 * 60 * 60 * 1000

const minMetricsHistoryWindowMillis int64 = 1000

var errInvalidMetricsHistoryRange = errors.New("range must be a positive duration of at most 365d (8760h)")

func parseStrictPositiveUnixMillis(raw string) (int64, error) {
	if raw == "" {
		return 0, errors.New("timestamp must be a positive integer Unix millisecond value")
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, errors.New("timestamp must be a positive integer Unix millisecond value")
		}
	}
	val, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || val <= 0 {
		return 0, errors.New("timestamp must be a positive integer Unix millisecond value")
	}
	return val, nil
}

func parseMetricsHistoryCustomWindow(query url.Values, now time.Time) (start time.Time, end time.Time, duration time.Duration, hasCustom bool, err error) {
	startVals, hasStart := query["start"]
	endVals, hasEnd := query["end"]
	if !hasStart && !hasEnd {
		return time.Time{}, time.Time{}, 0, false, nil
	}
	if _, hasRange := query["range"]; hasRange {
		return time.Time{}, time.Time{}, 0, true, errors.New("start and end cannot be combined with range")
	}
	if !hasStart || !hasEnd || len(startVals) != 1 || len(endVals) != 1 {
		return time.Time{}, time.Time{}, 0, true, errors.New("start and end must both be provided once")
	}
	startMs, err := parseStrictPositiveUnixMillis(startVals[0])
	if err != nil {
		return time.Time{}, time.Time{}, 0, true, errors.New("start must be a positive integer Unix millisecond timestamp")
	}
	endMs, err := parseStrictPositiveUnixMillis(endVals[0])
	if err != nil {
		return time.Time{}, time.Time{}, 0, true, errors.New("end must be a positive integer Unix millisecond timestamp")
	}
	if endMs <= startMs {
		return time.Time{}, time.Time{}, 0, true, errors.New("end must be greater than start")
	}
	spanMs := endMs - startMs
	if spanMs < minMetricsHistoryWindowMillis || spanMs > maxMetricsHistoryWindowMillis {
		return time.Time{}, time.Time{}, 0, true, errors.New("custom window must be between 1s and 365d")
	}
	if endMs > now.UnixMilli() {
		return time.Time{}, time.Time{}, 0, true, errors.New("end cannot be in the future")
	}
	return time.UnixMilli(startMs), time.UnixMilli(endMs), time.Duration(spanMs) * time.Millisecond, true, nil
}

func parseMetricsHistoryDuration(timeRange string) (time.Duration, error) {
	normalizedRange := strings.ToLower(strings.TrimSpace(timeRange))
	if normalizedRange == "" {
		return 24 * time.Hour, nil
	}
	if strings.HasSuffix(normalizedRange, "d") {
		days, err := strconv.ParseInt(strings.TrimSuffix(normalizedRange, "d"), 10, 64)
		// Check the day count before converting to nanoseconds; an
		// out-of-range count must not wrap into an admitted duration.
		if err != nil || days <= 0 || days > maxMetricsHistoryDays {
			return 0, errInvalidMetricsHistoryRange
		}
		return time.Duration(days) * 24 * time.Hour, nil
	}

	duration, err := time.ParseDuration(normalizedRange)
	if err != nil || duration <= 0 || duration > maxMetricsHistoryDuration {
		return 0, errInvalidMetricsHistoryRange
	}
	return duration, nil
}

// handleMetricsHistory returns historical metrics from the persistent SQLite store
// Query params:
//   - resourceType: "node", "agent", "vm", "system-container", "oci-container", "app-container",
//     "docker-host", "k8s", "storage", or "disk" (required)
//   - resourceId: the resource identifier (required)
//   - metric: "cpu", "memory", "disk", etc. (optional, omit for all metrics)
type metricsHistoryPoint struct {
	Timestamp int64   `json:"timestamp"`
	Value     float64 `json:"value"`
	Min       float64 `json:"min"`
	Max       float64 `json:"max"`
}

type metricsHistorySingleResponse struct {
	ResourceType string                `json:"resourceType"`
	ResourceID   string                `json:"resourceId"`
	Metric       string                `json:"metric"`
	Range        string                `json:"range"`
	Start        int64                 `json:"start"`
	End          int64                 `json:"end"`
	Points       []metricsHistoryPoint `json:"points"`
	Source       string                `json:"source"`
}

type metricsHistoryAllResponse struct {
	ResourceType  string                           `json:"resourceType"`
	ResourceID    string                           `json:"resourceId"`
	Range         string                           `json:"range"`
	Start         int64                            `json:"start"`
	End           int64                            `json:"end"`
	Metrics       map[string][]metricsHistoryPoint `json:"metrics"`
	Source        string                           `json:"source,omitempty"`
	MetricSources map[string]string                `json:"metricSources,omitempty"`
}

// - range: positive duration up to 365d, or empty for the default "24h"
func (r *Router) handleMetricsHistory(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	query, err := url.ParseQuery(req.URL.RawQuery)
	if err != nil {
		http.Error(w, "Invalid metrics history query", http.StatusBadRequest)
		return
	}
	resourceTypeInput := strings.ToLower(strings.TrimSpace(query.Get("resourceType")))
	resourceID := query.Get("resourceId")
	metricType := query.Get("metric")
	timeRange := query.Get("range")

	if resourceTypeInput == "" || resourceID == "" {
		http.Error(w, "resourceType and resourceId are required", http.StatusBadRequest)
		return
	}
	// Normalize and validate query aliases to runtime/store resource types.
	responseResourceType, runtimeResourceType, storeResourceTypes, err := normalizeMetricsHistoryResourceType(resourceTypeInput)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	now := time.Now()
	start, end, duration, hasCustomWindow, err := parseMetricsHistoryCustomWindow(query, now)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if hasCustomWindow {
		timeRange = "custom"
	} else {
		duration, err = parseMetricsHistoryDuration(timeRange)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		end = now
		start = end.Add(-duration)
	}

	// Reject malformed or oversized windows before consulting any history source.
	monitor := r.getTenantMonitor(req.Context())
	if monitor == nil {
		http.Error(w, "Monitor not available", http.StatusInternalServerError)
		return
	}
	resourceID = canonicalizeMetricsHistoryResourceID(runtimeResourceType, resourceID)
	var stepSecs int64 = 0 // Default to no downsampling (use tier resolution)
	var requestedMaxPoints int = 0
	var budgetStepSecs int64 = 0

	// Optional downsampling based on requested max points.
	// When omitted, we return the native tier resolution.
	if maxPointsStr := query.Get("maxPoints"); maxPointsStr != "" {
		if maxPoints, err := strconv.Atoi(maxPointsStr); err == nil && maxPoints > 0 {
			requestedMaxPoints = maxPoints
			if hasCustomWindow {
				// Compute the strict display bucket width upfront from the
				// exact inclusive second bounds so SQLite computes true
				// sample-weighted averages directly without a second-pass
				// unweighted re-average over pre-aggregated buckets.
				startSec := start.Unix()
				if start.Nanosecond() > 0 {
					startSec++
				}
				endSec := end.Unix()
				if endSec >= startSec && (endSec-startSec+1) > int64(maxPoints) {
					b := (endSec-startSec)/int64(maxPoints) + 1
					if b < 2 {
						b = 2
					}
					for (endSec/b)-(startSec/b)+1 > int64(maxPoints) {
						b++
					}
					stepSecs = b
					budgetStepSecs = b
				}
			} else {
				durationSecs := int64(duration / time.Second)
				if durationSecs > 0 {
					stepSecs = 1 + (durationSecs-1)/int64(maxPoints)
					if stepSecs <= 1 {
						stepSecs = 0
					} else {
						minStep := func(d time.Duration) int64 {
							switch {
							case d <= 2*time.Hour:
								return 5
							case d <= 24*time.Hour:
								return 60
							case d <= 7*24*time.Hour:
								return 3600
							default:
								return 86400
							}
						}
						if stepSecs < minStep(duration) {
							stepSecs = 0
						}
					}
				}
			}
		}
	}

	const (
		historySourceStore  = "store"
		historySourceMemory = "memory"
		historySourceLive   = "live"
		historySourceMock   = "mock_synthetic"
	)

	// Metric aliasing: storage metrics are stored under "usage", but some clients request "disk".
	// Keep metricType unchanged for the response JSON; only alias the lookup/query key.
	queryMetric := metricType
	if runtimeResourceType == "storage" && metricType == "disk" {
		queryMetric = "usage"
	}

	// Allow in-memory fallback for any requested range when the persistent store is empty.
	// The in-memory history enforces its own retention limits, so it will naturally return
	// whatever data is available (better than showing "Collecting data..." indefinitely).
	fallbackAllowed := true
	historyMaxPoints := chartapi.ParseWorkloadMaxPoints(query.Get("maxPoints"))
	startMs := start.UnixMilli()
	endMs := end.UnixMilli()
	// A bucket is stamped at its midpoint, and the newest one is still filling,
	// so on a long range its time can be hours ahead of now. No reading was
	// taken after the window ends. Seconds of lead are left alone: moving those
	// would give a stored reading a new time on every request.
	withinWindow := func(tsMs int64) int64 {
		if hasCustomWindow || tsMs-endMs > time.Minute.Milliseconds() {
			return min(tsMs, endMs)
		}
		return tsMs
	}
	strictBudgetBucketSecs := func(firstTs, lastTs, initialBucket int64) int64 {
		b := initialBucket
		if b < 2 {
			b = 2
		}
		if requestedMaxPoints <= 0 || lastTs <= firstTs {
			return b
		}
		span := lastTs - firstTs
		minStep := span/int64(requestedMaxPoints) + 1
		if minStep > b {
			b = minStep
		}
		for (lastTs/b)-(firstTs/b)+1 > int64(requestedMaxPoints) {
			b++
		}
		return b
	}
	buildHistoryPoints := func(points []monitoring.MetricPoint, bucketSecs int64) []metricsHistoryPoint {
		if len(points) == 0 {
			return []metricsHistoryPoint{}
		}
		if hasCustomWindow {
			within := make([]monitoring.MetricPoint, 0, len(points))
			for _, p := range points {
				if !p.Timestamp.Before(start) && !p.Timestamp.After(end) {
					within = append(within, p)
				}
			}
			points = within
			if len(points) == 0 {
				return []metricsHistoryPoint{}
			}
			if requestedMaxPoints > 0 && len(points) > requestedMaxPoints {
				minTs, maxTs := points[0].Timestamp.Unix(), points[0].Timestamp.Unix()
				for _, p := range points[1:] {
					ts := p.Timestamp.Unix()
					if ts < minTs {
						minTs = ts
					}
					if ts > maxTs {
						maxTs = ts
					}
				}
				needed := strictBudgetBucketSecs(minTs, maxTs, max(bucketSecs, budgetStepSecs))
				if needed > bucketSecs {
					bucketSecs = needed
				}
			}
		}
		if bucketSecs <= 1 {
			apiPoints := make([]metricsHistoryPoint, len(points))
			for i, p := range points {
				apiPoints[i] = metricsHistoryPoint{
					Timestamp: p.Timestamp.UnixMilli(),
					Value:     p.Value,
					Min:       p.Value,
					Max:       p.Value,
				}
			}
			return apiPoints
		}

		type bucket struct {
			sum   float64
			count int
			min   float64
			max   float64
		}

		buckets := make(map[int64]bucket)
		for _, p := range points {
			ts := p.Timestamp.Unix()
			if ts <= 0 {
				continue
			}
			bucketStart := (ts / bucketSecs) * bucketSecs
			b, ok := buckets[bucketStart]
			if !ok {
				b = bucket{
					sum:   p.Value,
					count: 1,
					min:   p.Value,
					max:   p.Value,
				}
			} else {
				b.sum += p.Value
				b.count++
				if p.Value < b.min {
					b.min = p.Value
				}
				if p.Value > b.max {
					b.max = p.Value
				}
			}
			buckets[bucketStart] = b
		}

		keys := make([]int64, 0, len(buckets))
		for k := range buckets {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })

		apiPoints := make([]metricsHistoryPoint, 0, len(keys))
		for _, k := range keys {
			b := buckets[k]
			if b.count == 0 {
				continue
			}
			tsMs := time.Unix(k+(bucketSecs/2), 0).UnixMilli()
			if hasCustomWindow && tsMs < startMs {
				tsMs = startMs
			}
			tsMs = withinWindow(tsMs)
			apiPoints = append(apiPoints, metricsHistoryPoint{
				Timestamp: tsMs,
				Value:     b.sum / float64(b.count),
				Min:       b.min,
				Max:       b.max,
			})
		}
		return apiPoints
	}
	buildStoreHistoryPoints := func(points []metricstore.MetricPoint) []metricsHistoryPoint {
		if len(points) == 0 {
			return []metricsHistoryPoint{}
		}
		apiPoints := make([]metricsHistoryPoint, len(points))
		for i, p := range points {
			apiPoints[i] = metricsHistoryPoint{
				Timestamp: withinWindow(p.Timestamp.UnixMilli()),
				Value:     p.Value,
				Min:       p.Min,
				Max:       p.Max,
			}
		}
		return apiPoints
	}

	// Most requests are served from the metrics store. Keep the fallback/read-state
	// snapshots lazy so store-backed history does not pay an O(fleet-size) copy cost.
	type storageMetricFallback struct {
		ID         string
		ResourceID string
		Used       int64
		Total      int64
		Percent    float64
	}
	var (
		fallbackStateOnce sync.Once
		vms               []models.VM
		containers        []models.Container
		nodes             []models.Node
		dockerHosts       []models.DockerHost
		hosts             []models.Host

		legacyStorageFallbackOnce sync.Once
		storagePools              []models.Storage

		diskFallbackOnce sync.Once
		physicalDisks    []unifiedresources.Resource

		storageFallbackOnce sync.Once
		unifiedStorage      []storageMetricFallback

		sightingFallbackOnce sync.Once
		lapsedRows           map[string]struct{}
	)

	loadFallbackState := func() {
		fallbackStateOnce.Do(func() {
			vms = monitor.VMsSnapshot()
			containers = monitor.ContainersSnapshot()
			nodes = monitor.NodesSnapshot()
			dockerHosts = monitor.DockerHostsSnapshot()
			hosts = monitor.HostsSnapshot()
		})
	}

	loadLegacyStorage := func() {
		legacyStorageFallbackOnce.Do(func() {
			storagePools = monitor.StorageSnapshot()
		})
	}

	loadPhysicalDisks := func() {
		diskFallbackOnce.Do(func() {
			for _, resource := range monitor.GetUnifiedResources() {
				if resource.Type == unifiedresources.ResourceTypePhysicalDisk && resource.PhysicalDisk != nil {
					physicalDisks = append(physicalDisks, resource)
				}
			}
		})
	}

	loadUnifiedStorage := func() {
		storageFallbackOnce.Do(func() {
			readState := monitor.GetUnifiedReadStateOrSnapshot()
			seen := make(map[string]struct{})
			if readState != nil {
				for _, pool := range readState.StoragePools() {
					if pool == nil {
						continue
					}
					unifiedStorage = append(unifiedStorage, storageMetricFallback{
						ID:         pool.ID(),
						ResourceID: pool.SourceID(),
						Used:       pool.DiskUsed(),
						Total:      pool.DiskTotal(),
						Percent:    pool.DiskPercent(),
					})
					seen[pool.ID()] = struct{}{}
				}
			}
			resolver, _ := readState.(monitoring.MetricsTargetResourceStore)
			for _, resource := range monitor.GetUnifiedResources() {
				if (resource.Type == unifiedresources.ResourceTypeStorage || resource.Type == unifiedresources.ResourceTypeCeph) &&
					resource.Metrics != nil && resource.Metrics.Disk != nil {
					if _, ok := seen[resource.ID]; ok {
						continue
					}
					if resource.MetricsTarget == nil && resolver != nil {
						resource.MetricsTarget = resolver.MetricsTargetForResource(resource.ID)
					}
					targetID := ""
					if resource.MetricsTarget != nil {
						targetID = strings.TrimSpace(resource.MetricsTarget.ResourceID)
					}
					disk := resource.Metrics.Disk
					fallback := storageMetricFallback{
						ID:         resource.ID,
						ResourceID: targetID,
						Percent:    disk.Percent,
					}
					if disk.Used != nil {
						fallback.Used = *disk.Used
					}
					if disk.Total != nil {
						fallback.Total = *disk.Total
					}
					unifiedStorage = append(unifiedStorage, fallback)
				}
			}
		})
	}

	parseGuestID := func(id string) (string, string, int, bool) {
		parts := strings.Split(id, ":")
		if len(parts) != 3 {
			return "", "", 0, false
		}
		vmID, err := strconv.Atoi(parts[2])
		if err != nil {
			return "", "", 0, false
		}
		return parts[0], parts[1], vmID, true
	}

	findVM := func(id string) *models.VM {
		loadFallbackState()
		for i := range vms {
			if vms[i].ID == id {
				return &vms[i]
			}
		}
		if instance, node, vmID, ok := parseGuestID(id); ok {
			for i := range vms {
				vm := &vms[i]
				if vm.VMID == vmID && vm.Node == node && vm.Instance == instance {
					return vm
				}
			}
		}
		return nil
	}

	findContainer := func(id string) *models.Container {
		loadFallbackState()
		for i := range containers {
			if containers[i].ID == id {
				return &containers[i]
			}
		}
		if instance, node, vmID, ok := parseGuestID(id); ok {
			for i := range containers {
				ct := &containers[i]
				if ct.VMID == vmID && ct.Node == node && ct.Instance == instance {
					return ct
				}
			}
		}
		return nil
	}

	findNode := func(id string) *models.Node {
		loadFallbackState()
		for i := range nodes {
			if nodes[i].ID == id {
				return &nodes[i]
			}
		}
		return nil
	}

	findStorage := func(id string) *models.Storage {
		loadLegacyStorage()
		for i := range storagePools {
			if storagePools[i].ID == id {
				return &storagePools[i]
			}
		}
		return nil
	}

	findUnifiedStorage := func(id string) *storageMetricFallback {
		loadUnifiedStorage()
		target := strings.TrimSpace(id)
		if target == "" {
			return nil
		}
		for i := range unifiedStorage {
			if strings.EqualFold(unifiedStorage[i].ID, target) {
				return &unifiedStorage[i]
			}
		}
		matchIndex := -1
		for i := range unifiedStorage {
			if !strings.EqualFold(strings.TrimSpace(unifiedStorage[i].ResourceID), target) {
				continue
			}
			if matchIndex >= 0 {
				return nil
			}
			matchIndex = i
		}
		if matchIndex < 0 {
			return nil
		}
		return &unifiedStorage[matchIndex]
	}

	findDockerHost := func(id string) *models.DockerHost {
		loadFallbackState()
		for i := range dockerHosts {
			if dockerHosts[i].ID == id {
				return &dockerHosts[i]
			}
		}
		return nil
	}

	findHost := func(id string) *models.Host {
		loadFallbackState()
		for i := range hosts {
			if hosts[i].ID == id {
				return &hosts[i]
			}
		}
		return nil
	}

	// Container history is addressed per Docker host, by the container's
	// metrics target. The container ID alone is whatever a host's report says
	// and may be reported by more than one host.
	findDockerContainer := func(id string) (*models.DockerContainer, *models.DockerHost) {
		loadFallbackState()
		for i := range dockerHosts {
			host := &dockerHosts[i]
			for j := range host.Containers {
				if host.Containers[j].ID != "" && unifiedresources.DockerContainerMetricID(host.ID, host.Containers[j].ID) == id {
					return &host.Containers[j], host
				}
			}
		}
		return nil, nil
	}

	// The snapshot rows above keep a silent source's last readings as
	// context: ExpireHostTelemetry keeps an expired agent's telemetry, the
	// PVE node grace policy keeps an unreachable node's memory and disk, and
	// guests and Docker hosts keep their last report after the registry marks
	// that source stale. A live point claims a reading taken now, so it is
	// built only while a source behind the row is still reporting.
	loadLapsedSightings := func() {
		sightingFallbackOnce.Do(func() {
			lapsedRows = make(map[string]struct{})
			readState := monitor.GetUnifiedReadStateOrSnapshot()
			if readState == nil {
				return
			}
			// Index under both IDs a snapshot row can carry.
			record := func(kind string, lapsed bool, ids ...string) {
				if !lapsed {
					return
				}
				for _, id := range ids {
					if id = strings.TrimSpace(id); id != "" {
						lapsedRows[kind+"\x00"+id] = struct{}{}
					}
				}
			}
			for _, vm := range readState.VMs() {
				if vm != nil {
					record("guest", readingSightingsLapsed(vm.SourceStatus), vm.SourceID(), vm.ID())
				}
			}
			for _, ct := range readState.Containers() {
				if ct != nil {
					record("guest", readingSightingsLapsed(ct.SourceStatus), ct.SourceID(), ct.ID())
				}
			}
			for _, node := range readState.Nodes() {
				if node != nil {
					record("node", readingSightingsLapsed(node.SourceStatus), node.SourceID(), node.ID())
				}
			}
			// An agent row's own lease decides its status in HostsSnapshot;
			// integration rows without an agent sighting fall back to their
			// provider's sightings.
			for _, host := range readState.Hosts() {
				if host == nil {
					continue
				}
				if agent, ok := host.SourceStatus(unifiedresources.SourceAgent); ok && !agent.LastSeen.IsZero() {
					continue
				}
				record("host", readingSightingsLapsed(host.SourceStatus), host.AgentID(), host.ID())
			}
			for _, pool := range readState.StoragePools() {
				if pool != nil {
					record("storage", readingSightingsLapsed(pool.SourceStatus), pool.SourceID(), pool.ID())
				}
			}
			// A Docker row's own readings and its containers arrive in the
			// Docker report, so its Docker sighting decides.
			for _, host := range readState.DockerHosts() {
				if host != nil {
					record("docker", readingSightingsLapsed(func(source unifiedresources.DataSource) (unifiedresources.SourceStatus, bool) {
						if source != unifiedresources.SourceDocker {
							return unifiedresources.SourceStatus{}, false
						}
						return host.SourceStatus(source)
					}), host.HostSourceID(), host.ID())
				}
			}
		})
	}
	rowLapsed := func(kind, id string) bool {
		loadLapsedSightings()
		_, lapsed := lapsedRows[kind+"\x00"+id]
		return lapsed
	}
	// Saved enrollment is not live telemetry while awaiting its first report,
	// and HostsSnapshot reports an expired reporting lease as offline.
	hostReporting := func(host *models.Host) bool {
		status := strings.ToLower(strings.TrimSpace(host.Status))
		return status != "offline" && status != "pending" && !rowLapsed("host", host.ID)
	}
	// The poller marks a node it cannot reach, or one the cluster lists but
	// this poll did not observe, offline or unknown and keeps earlier
	// readings. A warning status alone is not a lapse: a linked agent's
	// storage risk can set it on a row that is still reporting.
	nodeReporting := func(node *models.Node) bool {
		switch strings.ToLower(strings.TrimSpace(node.Status)) {
		case "offline", "unknown":
			return false
		}
		return !rowLapsed("node", node.ID)
	}
	guestReporting := func(id string) bool {
		return !rowLapsed("guest", id)
	}
	// evaluateDockerAgents marks a host offline once its report is overdue.
	// The registry's stale pass can later show that host as warning, and a
	// merged agent row keeps the agent's status, so the Docker sighting
	// decides as well.
	dockerHostReporting := func(host *models.DockerHost) bool {
		return !strings.EqualFold(strings.TrimSpace(host.Status), "offline") && !rowLapsed("docker", host.ID)
	}

	findDisk := func(id string) *unifiedresources.Resource {
		loadPhysicalDisks()
		target := strings.TrimSpace(id)
		if target == "" {
			return nil
		}

		for i := range physicalDisks {
			if strings.EqualFold(physicalDisks[i].ID, target) {
				return &physicalDisks[i]
			}
		}
		uniqueMatch := func(predicate func(*unifiedresources.Resource) bool) *unifiedresources.Resource {
			matchIndex := -1
			for index := range physicalDisks {
				if !predicate(&physicalDisks[index]) {
					continue
				}
				if matchIndex >= 0 {
					return nil
				}
				matchIndex = index
			}
			if matchIndex < 0 {
				return nil
			}
			return &physicalDisks[matchIndex]
		}
		if disk := uniqueMatch(func(candidate *unifiedresources.Resource) bool {
			return candidate.MetricsTarget != nil &&
				strings.EqualFold(strings.TrimSpace(candidate.MetricsTarget.ResourceID), target)
		}); disk != nil {
			return disk
		}
		if !diskinventory.IsUsableHardwareID(target) {
			return nil
		}
		return uniqueMatch(func(candidate *unifiedresources.Resource) bool {
			if candidate.PhysicalDisk == nil {
				return false
			}
			serial := strings.TrimSpace(candidate.PhysicalDisk.Serial)
			wwn := strings.TrimSpace(candidate.PhysicalDisk.WWN)
			return (diskinventory.IsUsableHardwareID(serial) && strings.EqualFold(serial, target)) ||
				(diskinventory.IsUsableHardwareID(wwn) && strings.EqualFold(wwn, target))
		})
	}

	liveMetricPoints := func(resourceType, resourceID string) map[string]monitoring.MetricPoint {
		now := time.Now()
		points := make(map[string]monitoring.MetricPoint)

		switch resourceType {
		case "vm":
			vm := findVM(resourceID)
			if vm == nil || !guestReporting(vm.ID) {
				return points
			}
			points["cpu"] = monitoring.MetricPoint{Timestamp: now, Value: chartapi.ProxmoxModelCPURatioPercent(vm.CPU)}
			points["memory"] = monitoring.MetricPoint{Timestamp: now, Value: vm.Memory.Usage}
			if vm.Disk.Usage >= 0 {
				points["disk"] = monitoring.MetricPoint{Timestamp: now, Value: vm.Disk.Usage}
			}
			points["diskread"] = monitoring.MetricPoint{Timestamp: now, Value: float64(vm.DiskRead)}
			points["diskwrite"] = monitoring.MetricPoint{Timestamp: now, Value: float64(vm.DiskWrite)}
			points["netin"] = monitoring.MetricPoint{Timestamp: now, Value: float64(vm.NetworkIn)}
			points["netout"] = monitoring.MetricPoint{Timestamp: now, Value: float64(vm.NetworkOut)}
		case "system-container", "oci-container":
			ct := findContainer(resourceID)
			if ct == nil || !guestReporting(ct.ID) {
				return points
			}
			points["cpu"] = monitoring.MetricPoint{Timestamp: now, Value: chartapi.ProxmoxModelCPURatioPercent(ct.CPU)}
			points["memory"] = monitoring.MetricPoint{Timestamp: now, Value: ct.Memory.Usage}
			if ct.Disk.Usage >= 0 {
				points["disk"] = monitoring.MetricPoint{Timestamp: now, Value: ct.Disk.Usage}
			}
			points["diskread"] = monitoring.MetricPoint{Timestamp: now, Value: float64(ct.DiskRead)}
			points["diskwrite"] = monitoring.MetricPoint{Timestamp: now, Value: float64(ct.DiskWrite)}
			points["netin"] = monitoring.MetricPoint{Timestamp: now, Value: float64(ct.NetworkIn)}
			points["netout"] = monitoring.MetricPoint{Timestamp: now, Value: float64(ct.NetworkOut)}
		case "node":
			node := findNode(resourceID)
			if node == nil || !nodeReporting(node) {
				return points
			}
			if !node.CPUUnavailable {
				points["cpu"] = monitoring.MetricPoint{Timestamp: now, Value: chartapi.ProxmoxModelCPURatioPercent(node.CPU)}
			}
			points["memory"] = monitoring.MetricPoint{Timestamp: now, Value: node.Memory.Usage}
			if diskPercent, ok := unifiedresources.DiskUsagePercent(node.Disk); ok {
				points["disk"] = monitoring.MetricPoint{Timestamp: now, Value: diskPercent}
			}
			if temperature := models.PrimaryCPUTemperatureCelsius(node.Temperature); temperature != nil {
				points["temperature"] = monitoring.MetricPoint{Timestamp: now, Value: *temperature}
			}
		case "storage":
			storage := findStorage(resourceID)
			if storage != nil {
				// No capacity (inactive or unmounted) is not 0% used.
				if storage.Total <= 0 || rowLapsed("storage", storage.ID) {
					return points
				}
				usagePercent := (float64(storage.Used) / float64(storage.Total)) * 100
				points["disk"] = monitoring.MetricPoint{Timestamp: now, Value: usagePercent}
				points["usage"] = monitoring.MetricPoint{Timestamp: now, Value: usagePercent}
				points["used"] = monitoring.MetricPoint{Timestamp: now, Value: float64(storage.Used)}
				points["total"] = monitoring.MetricPoint{Timestamp: now, Value: float64(storage.Total)}
				points["avail"] = monitoring.MetricPoint{Timestamp: now, Value: float64(storage.Free)}
				return points
			}
			resource := findUnifiedStorage(resourceID)
			if resource == nil || rowLapsed("storage", resource.ID) ||
				(resource.Total <= 0 && resource.Percent <= 0) {
				return points
			}
			usagePercent := resource.Percent
			if resource.Total > 0 {
				usagePercent = (float64(resource.Used) / float64(resource.Total)) * 100
			}
			points["disk"] = monitoring.MetricPoint{Timestamp: now, Value: usagePercent}
			points["usage"] = monitoring.MetricPoint{Timestamp: now, Value: usagePercent}
			if resource.Total > 0 {
				points["used"] = monitoring.MetricPoint{Timestamp: now, Value: float64(resource.Used)}
				points["total"] = monitoring.MetricPoint{Timestamp: now, Value: float64(resource.Total)}
				points["avail"] = monitoring.MetricPoint{Timestamp: now, Value: float64(resource.Total - resource.Used)}
			}
		case "docker-host":
			host := findDockerHost(resourceID)
			if host == nil || !dockerHostReporting(host) {
				return points
			}
			points["cpu"] = monitoring.MetricPoint{Timestamp: now, Value: host.CPUUsage}
			points["memory"] = monitoring.MetricPoint{Timestamp: now, Value: host.Memory.Usage}
			if diskPercent, ok := unifiedresources.HostDiskUsagePercent(host.Disks); ok {
				points["disk"] = monitoring.MetricPoint{Timestamp: now, Value: diskPercent}
			}
		case "agent":
			nodeID := resourceID
			host := findHost(resourceID)
			if host != nil && !hostReporting(host) {
				// A host agent linked to a Proxmox node describes the same
				// machine; once the agent's lease lapses, the node's poll
				// still supplies its current readings.
				if strings.TrimSpace(host.LinkedNodeID) == "" {
					return points
				}
				nodeID, host = host.LinkedNodeID, nil
			}
			if host != nil {
				points["cpu"] = monitoring.MetricPoint{Timestamp: now, Value: host.CPUUsage}
				points["memory"] = monitoring.MetricPoint{Timestamp: now, Value: host.Memory.Usage}
				if diskPercent, ok := unifiedresources.HostDiskUsagePercent(host.Disks); ok {
					points["disk"] = monitoring.MetricPoint{Timestamp: now, Value: diskPercent}
				}
				if temperature := models.HostSensorPrimaryCPUTemperatureCelsius(host.Sensors); temperature != nil {
					points["temperature"] = monitoring.MetricPoint{Timestamp: now, Value: *temperature}
				}
				// Note: We intentionally don't include netin/netout here because the host model
				// only has cumulative RXBytes/TXBytes (total since boot), not rates.
				// The RateTracker in ApplyHostReport calculates rates and stores them in metrics history.
				// Showing cumulative bytes as if they were rates would be misleading (showing GB instead of KB/s).
				return points
			}
			node := findNode(nodeID)
			if node == nil || !nodeReporting(node) {
				return points
			}
			if !node.CPUUnavailable {
				points["cpu"] = monitoring.MetricPoint{Timestamp: now, Value: chartapi.ProxmoxModelCPURatioPercent(node.CPU)}
			}
			points["memory"] = monitoring.MetricPoint{Timestamp: now, Value: node.Memory.Usage}
			if diskPercent, ok := unifiedresources.DiskUsagePercent(node.Disk); ok {
				points["disk"] = monitoring.MetricPoint{Timestamp: now, Value: diskPercent}
			}
			if temperature := models.PrimaryCPUTemperatureCelsius(node.Temperature); temperature != nil {
				points["temperature"] = monitoring.MetricPoint{Timestamp: now, Value: *temperature}
			}
		case "app-container":
			// A container's readings arrive in its Docker host's report.
			container, host := findDockerContainer(resourceID)
			if container == nil || !dockerHostReporting(host) {
				return points
			}
			points["cpu"] = monitoring.MetricPoint{Timestamp: now, Value: models.DockerContainerCPUCapacityPercent(*container, host.CPUs)}
			points["memory"] = monitoring.MetricPoint{Timestamp: now, Value: container.MemoryPercent}
			if container.RootFilesystemBytes > 0 && container.WritableLayerBytes > 0 {
				diskPercent := float64(container.WritableLayerBytes) / float64(container.RootFilesystemBytes) * 100
				if diskPercent > 100 {
					diskPercent = 100
				}
				points["disk"] = monitoring.MetricPoint{Timestamp: now, Value: diskPercent}
			}
		case "disk":
			disk := findDisk(resourceID)
			if disk == nil || disk.PhysicalDisk == nil {
				return points
			}
			pd := disk.PhysicalDisk
			// A retained temperature (standby, a silent host agent) is not a
			// reading taken now.
			if diskinventory.TemperatureCollected(pd.Temperature, pd.Collection) {
				points["smart_temp"] = monitoring.MetricPoint{Timestamp: now, Value: float64(pd.Temperature)}
			}
			if pd.SMART != nil {
				s := pd.SMART
				if s.PowerOnHours != nil {
					points["smart_power_on_hours"] = monitoring.MetricPoint{Timestamp: now, Value: float64(*s.PowerOnHours)}
				}
				if s.PowerCycles != nil {
					points["smart_power_cycles"] = monitoring.MetricPoint{Timestamp: now, Value: float64(*s.PowerCycles)}
				}
				if s.ReallocatedSectors != nil {
					points["smart_reallocated_sectors"] = monitoring.MetricPoint{Timestamp: now, Value: float64(*s.ReallocatedSectors)}
				}
				if s.PendingSectors != nil {
					points["smart_pending_sectors"] = monitoring.MetricPoint{Timestamp: now, Value: float64(*s.PendingSectors)}
				}
				if s.OfflineUncorrectable != nil {
					points["smart_offline_uncorrectable"] = monitoring.MetricPoint{Timestamp: now, Value: float64(*s.OfflineUncorrectable)}
				}
				if s.UDMACRCErrors != nil {
					points["smart_crc_errors"] = monitoring.MetricPoint{Timestamp: now, Value: float64(*s.UDMACRCErrors)}
				}
				if s.PercentageUsed != nil {
					points["smart_percentage_used"] = monitoring.MetricPoint{Timestamp: now, Value: float64(*s.PercentageUsed)}
				}
				if s.AvailableSpare != nil {
					points["smart_available_spare"] = monitoring.MetricPoint{Timestamp: now, Value: float64(*s.AvailableSpare)}
				}
				if s.MediaErrors != nil {
					points["smart_media_errors"] = monitoring.MetricPoint{Timestamp: now, Value: float64(*s.MediaErrors)}
				}
				if s.UnsafeShutdowns != nil {
					points["smart_unsafe_shutdowns"] = monitoring.MetricPoint{Timestamp: now, Value: float64(*s.UnsafeShutdowns)}
				}
			}
		}

		return points
	}

	guestChartMetrics := func(metricTypes ...string) (map[string][]monitoring.MetricPoint, bool) {
		inMemoryKey := resourceID
		sqlResourceType := ""
		switch runtimeResourceType {
		case "vm":
			sqlResourceType = "vm"
		case "system-container", "oci-container":
			sqlResourceType = "container"
		case "k8s":
			sqlResourceType = "k8s"
		case "docker-host":
			inMemoryKey = fmt.Sprintf("dockerHost:%s", resourceID)
			sqlResourceType = "dockerHost"
		case "agent":
			if hasCustomWindow {
				return monitor.GetGuestMetricsForWindowWithContext(req.Context(), fmt.Sprintf("agent:%s", resourceID), "agent", resourceID, start, end, metricTypes...), true
			}
			return monitor.GetGuestMetricsForChartWithContext(req.Context(), fmt.Sprintf("agent:%s", resourceID), "agent", resourceID, duration, metricTypes...), true
		case "app-container":
			inMemoryKey = fmt.Sprintf("docker:%s", resourceID)
			sqlResourceType = "dockerContainer"
		default:
			return nil, false
		}
		if hasCustomWindow {
			return monitor.GetGuestMetricsForWindowWithContext(req.Context(), inMemoryKey, sqlResourceType, resourceID, start, end, metricTypes...), true
		}
		return monitor.GetGuestMetricsForChart(inMemoryKey, sqlResourceType, resourceID, duration, metricTypes...), true
	}
	guestChartSource := func() string {
		if mock.IsMockEnabled() {
			return historySourceMock
		}
		return historySourceMemory
	}
	observerEarliest := time.Time{}
	if hasCustomWindow {
		observerEarliest = start
	}

	fallbackSingle := func() ([]metricsHistoryPoint, string, bool) {
		if !fallbackAllowed || metricType == "" {
			return nil, "", false
		}
		liveFallback := func() ([]metricsHistoryPoint, string, bool) {
			if hasCustomWindow {
				return nil, "", false
			}
			livePoints := liveMetricPoints(runtimeResourceType, resourceID)
			if live, ok := livePoints[metricType]; ok {
				return buildHistoryPoints([]monitoring.MetricPoint{live}, 0), historySourceLive, true
			}
			return nil, "", false
		}

		if mock.IsMockEnabled() && runtimeResourceType == "disk" {
			if hasCustomWindow {
				series, origin := monitor.GetDiskMetricsForWindowWithSource(resourceID, metricType, start, end)
				if len(series) > 0 {
					return buildHistoryPoints(series, stepSecs), origin, true
				}
				return nil, "", false
			}
			current := 0.0
			if disk := findDisk(resourceID); disk != nil && disk.PhysicalDisk != nil && metricType == "smart_temp" &&
				diskinventory.TemperatureCollected(disk.PhysicalDisk.Temperature, disk.PhysicalDisk.Collection) {
				current = float64(disk.PhysicalDisk.Temperature)
			}
			if current > 0 || metricType == "disk" || metricType == "diskread" || metricType == "diskwrite" {
				series := chartapi.BuildSyntheticMetricHistorySeries(
					end,
					duration,
					historyMaxPoints,
					"disk",
					resourceID,
					metricType,
					current,
				)
				if len(series) > 0 {
					return buildHistoryPoints(series, stepSecs), historySourceMock, true
				}
			}
			return nil, "", false
		}

		if mock.IsMockEnabled() && runtimeResourceType == "storage" && queryMetric == "usage" {
			if hasCustomWindow {
				series := monitoring.MockStorageUsageForWindow(resourceID, start, end)
				if len(series) > 0 {
					return buildHistoryPoints(series, stepSecs), historySourceMock, true
				}
				return nil, "", false
			}
			if current, ok := liveMetricPoints(runtimeResourceType, resourceID)["usage"]; ok {
				series := chartapi.BuildSyntheticMetricHistorySeries(
					end,
					duration,
					historyMaxPoints,
					"storage",
					resourceID,
					"usage",
					current.Value,
				)
				if len(series) > 0 {
					return buildHistoryPoints(series, stepSecs), historySourceMock, true
				}
			}
		}

		switch runtimeResourceType {
		case "vm", "system-container", "oci-container":
			metrics, _ := guestChartMetrics(metricType)
			points := metrics[metricType]
			if len(points) == 0 {
				return liveFallback()
			}
			return buildHistoryPoints(points, stepSecs), guestChartSource(), true
		case "docker-host":
			metrics, _ := guestChartMetrics(metricType)
			points := metrics[metricType]
			if len(points) == 0 {
				return liveFallback()
			}
			return buildHistoryPoints(points, stepSecs), guestChartSource(), true
		case "agent":
			metrics, _ := guestChartMetrics(metricType)
			points := metrics[metricType]
			if len(points) == 0 {
				if hasCustomWindow {
					points = monitor.GetNodeMetricsInRange(resourceID, metricType, start, end)
				} else {
					points = monitor.GetNodeMetrics(resourceID, metricType, duration)
				}
			}
			if len(points) == 0 {
				return liveFallback()
			}
			return buildHistoryPoints(points, stepSecs), guestChartSource(), true
		case "app-container":
			metrics, _ := guestChartMetrics(metricType)
			points := metrics[metricType]
			if len(points) == 0 {
				return liveFallback()
			}
			return buildHistoryPoints(points, stepSecs), guestChartSource(), true
		case "k8s":
			metrics, _ := guestChartMetrics(metricType)
			points := metrics[metricType]
			if len(points) == 0 {
				return liveFallback()
			}
			return buildHistoryPoints(points, stepSecs), guestChartSource(), true
		case "node":
			var points []monitoring.MetricPoint
			if hasCustomWindow {
				points = monitor.GetNodeMetricsForWindow(resourceID, metricType, start, end)
			} else {
				points = monitor.GetNodeMetricsForChart(resourceID, metricType, duration)
			}
			if len(points) == 0 {
				return liveFallback()
			}
			source := historySourceMemory
			if mock.IsMockEnabled() {
				source = historySourceMock
			}
			return buildHistoryPoints(points, stepSecs), source, true
		case "storage":
			var metrics map[string][]monitoring.MetricPoint
			if hasCustomWindow {
				metrics = monitor.GetStorageMetricsInRange(resourceID, start, end)
			} else {
				metrics = monitor.GetStorageMetrics(resourceID, duration)
			}
			points := metrics[queryMetric]
			if len(points) == 0 {
				return liveFallback()
			}
			return buildHistoryPoints(points, stepSecs), historySourceMemory, true
		case "disk":
			var points []monitoring.MetricPoint
			var origin string
			if hasCustomWindow {
				points, origin = monitor.GetDiskMetricsForWindowWithSource(resourceID, queryMetric, start, end)
			} else {
				points, origin = monitor.GetDiskMetricsForChartWithSource(resourceID, queryMetric, duration)
			}
			if len(points) == 0 {
				return liveFallback()
			}
			if origin == "" {
				origin = historySourceMemory
			}
			return buildHistoryPoints(points, stepSecs), origin, true
		default:
			return liveFallback()
		}
	}

	fallbackAll := func() (map[string][]metricsHistoryPoint, string, map[string]string) {
		if !fallbackAllowed || metricType != "" {
			return nil, "", nil
		}

		var metrics map[string][]monitoring.MetricPoint
		var diskSources map[string]string
		guestHistory := false
		source := historySourceMemory
		switch runtimeResourceType {
		case "vm", "system-container", "oci-container", "k8s", "docker-host":
			metrics, guestHistory = guestChartMetrics()
		case "agent":
			metrics, guestHistory = guestChartMetrics()
			if metrics == nil {
				metrics = make(map[string][]monitoring.MetricPoint, 7)
			}
			agentNodeFallbackMetrics := []string{"cpu", "memory", "disk"}
			if hasCustomWindow {
				agentNodeFallbackMetrics = []string{"cpu", "memory", "memoryused", "disk", "netin", "netout", "temperature"}
			}
			for _, metricName := range agentNodeFallbackMetrics {
				if len(metrics[metricName]) > 0 {
					continue
				}
				if hasCustomWindow {
					if nodePts := monitor.GetNodeMetricsInRange(resourceID, metricName, start, end); len(nodePts) > 0 {
						metrics[metricName] = nodePts
					}
				} else if nodePts := monitor.GetNodeMetrics(resourceID, metricName, duration); len(nodePts) > 0 {
					metrics[metricName] = nodePts
				}
			}
		case "app-container":
			metrics, guestHistory = guestChartMetrics()
		case "storage":
			if hasCustomWindow {
				metrics = monitor.GetStorageMetricsInRange(resourceID, start, end)
			} else {
				metrics = monitor.GetStorageMetrics(resourceID, duration)
			}
			if mock.IsMockEnabled() && len(metrics["usage"]) == 0 {
				if hasCustomWindow {
					if series := monitoring.MockStorageUsageForWindow(resourceID, start, end); len(series) > 0 {
						metrics = map[string][]monitoring.MetricPoint{"usage": series}
						source = historySourceMock
					}
				} else if current, ok := liveMetricPoints(runtimeResourceType, resourceID)["usage"]; ok {
					metrics = map[string][]monitoring.MetricPoint{
						"usage": chartapi.BuildSyntheticMetricHistorySeries(
							end,
							duration,
							historyMaxPoints,
							"storage",
							resourceID,
							"usage",
							current.Value,
						),
					}
					source = historySourceMock
				}
			}
		case "disk":
			metrics = make(map[string][]monitoring.MetricPoint, 4)
			if !mock.IsMockEnabled() {
				diskSources = make(map[string]string, 4)
			}
			for _, metric := range []string{"disk", "diskread", "diskwrite", "smart_temp"} {
				var points []monitoring.MetricPoint
				var origin string
				if hasCustomWindow {
					points, origin = monitor.GetDiskMetricsForWindowWithSource(resourceID, metric, start, end)
				} else {
					points, origin = monitor.GetDiskMetricsForChartWithSource(resourceID, metric, duration)
				}
				metrics[metric] = points
				if diskSources != nil && len(points) > 0 {
					diskSources[metric] = origin
				}
			}
			if mock.IsMockEnabled() {
				source = historySourceMock
			}
		default:
			if runtimeResourceType == "node" {
				if hasCustomWindow {
					metrics = map[string][]monitoring.MetricPoint{
						"cpu":         monitor.GetNodeMetricsForWindow(resourceID, "cpu", start, end),
						"memory":      monitor.GetNodeMetricsForWindow(resourceID, "memory", start, end),
						"disk":        monitor.GetNodeMetricsForWindow(resourceID, "disk", start, end),
						"netin":       monitor.GetNodeMetricsForWindow(resourceID, "netin", start, end),
						"netout":      monitor.GetNodeMetricsForWindow(resourceID, "netout", start, end),
						"temperature": monitor.GetNodeMetricsForWindow(resourceID, "temperature", start, end),
					}
				} else {
					metrics = map[string][]monitoring.MetricPoint{
						"cpu":         monitor.GetNodeMetricsForChart(resourceID, "cpu", duration),
						"memory":      monitor.GetNodeMetricsForChart(resourceID, "memory", duration),
						"disk":        monitor.GetNodeMetricsForChart(resourceID, "disk", duration),
						"netin":       monitor.GetNodeMetricsForChart(resourceID, "netin", duration),
						"netout":      monitor.GetNodeMetricsForChart(resourceID, "netout", duration),
						"temperature": monitor.GetNodeMetricsForChart(resourceID, "temperature", duration),
					}
				}
				if mock.IsMockEnabled() {
					source = historySourceMock
				}
			} else {
				return nil, "", nil
			}
		}

		apiData := make(map[string][]metricsHistoryPoint, len(metrics))
		if guestHistory {
			source = guestChartSource()
		}
		for metric, points := range metrics {
			if len(points) == 0 {
				continue
			}
			built := buildHistoryPoints(points, stepSecs)
			if len(built) > 0 {
				apiData[metric] = built
			}
		}
		if len(apiData) == 0 && !hasCustomWindow {
			livePoints := liveMetricPoints(runtimeResourceType, resourceID)
			for metric, point := range livePoints {
				apiData[metric] = buildHistoryPoints([]monitoring.MetricPoint{point}, 0)
			}
			source = historySourceLive
		}
		if len(apiData) == 0 {
			return nil, "", nil
		}
		return apiData, source, diskSources
	}

	singleHistoryResponse := func(points []metricsHistoryPoint, source string) metricsHistorySingleResponse {
		if points == nil {
			points = []metricsHistoryPoint{}
		}
		return metricsHistorySingleResponse{
			ResourceType: responseResourceType,
			ResourceID:   resourceID,
			Metric:       metricType,
			Range:        timeRange,
			Start:        start.UnixMilli(),
			End:          end.UnixMilli(),
			Points:       points,
			Source:       source,
		}
	}

	allHistoryResponse := func(data map[string][]metricsHistoryPoint, source string, diskSources map[string]string) metricsHistoryAllResponse {
		if data == nil {
			data = map[string][]metricsHistoryPoint{}
		}
		response := metricsHistoryAllResponse{
			ResourceType: responseResourceType,
			ResourceID:   resourceID,
			Range:        timeRange,
			Start:        start.UnixMilli(),
			End:          end.UnixMilli(),
			Metrics:      data,
			Source:       source,
		}
		// Keep the existing hint for uniform stored history or genuine
		// memory-only fallback. A ring series can also be chosen over sparse
		// stored readings, including if Temperature is the only metric; the
		// memory-only hint would wrongly say the store had nothing.
		var common string
		for metric, origin := range diskSources {
			if len(data[metric]) == 0 {
				delete(diskSources, metric)
				continue
			}
			switch {
			case common == "":
				common = origin
			case common != origin:
				common = "mixed"
			}
		}
		if common == "" {
			return response
		}
		if common == historySourceStore || (common == historySourceMemory && source != historySourceStore) {
			response.Source = common
			return response
		}
		response.Source = ""
		response.MetricSources = diskSources
		return response
	}

	// Mock storage targets with current capacity are fully answerable from the
	// in-memory history/live fallback. Serve that path before entering the
	// persistent store: provider-derived targets may have no stored series, and
	// a legacy row can still expose only a sparse point while demo backfill keeps
	// the store busy.
	if mock.IsMockEnabled() && runtimeResourceType == "storage" {
		if metricType != "" {
			if apiPoints, source, ok := fallbackSingle(); ok {
				w.Header().Set("Content-Type", "application/json")
				if err := r.ensureChartService().WriteHistoryJSONWithEarliest(w, req, singleHistoryResponse(apiPoints, source), duration, observerEarliest); err != nil {
					log.Error().Err(err).Msg("Failed to encode metrics history response")
					http.Error(w, "Internal server error", http.StatusInternalServerError)
				}
				return
			}
		} else if apiData, source, _ := fallbackAll(); len(apiData) > 0 {
			w.Header().Set("Content-Type", "application/json")
			if err := r.ensureChartService().WriteHistoryJSONWithEarliest(w, req, allHistoryResponse(apiData, source, nil), duration, observerEarliest); err != nil {
				log.Error().Err(err).Msg("Failed to encode metrics history response")
				http.Error(w, "Internal server error", http.StatusInternalServerError)
			}
			return
		}
	}

	store := monitor.GetMetricsStore()
	// A guest's stored series names the node it ran on, so its readings from
	// before a live migration sit under the other nodes' keys. The charts join
	// them the same way.
	seriesIDs := []string{resourceID}
	if len(storeResourceTypes) == 1 {
		seriesIDs = append(seriesIDs, monitor.PriorGuestMetricKeys(storeResourceTypes[0], resourceID)...)
	}
	queryStoreMetric := func(metric string) ([]metricstore.MetricPoint, string, error) {
		if len(storeResourceTypes) == 0 {
			return nil, runtimeResourceType, nil
		}
		for _, storeType := range storeResourceTypes {
			var points []metricstore.MetricPoint
			for _, seriesID := range seriesIDs {
				var series []metricstore.MetricPoint
				var err error
				if hasCustomWindow {
					series, err = store.QueryExact(storeType, seriesID, metric, start, end, stepSecs)
				} else {
					series, err = store.Query(storeType, seriesID, metric, start, end, stepSecs)
				}
				if err != nil {
					return nil, storeType, err
				}
				points = joinStoredSeries(points, series)
			}
			if len(points) > 0 {
				return points, storeType, nil
			}
		}
		return nil, storeResourceTypes[0], nil
	}
	queryStoreAllMetrics := func() (map[string][]metricstore.MetricPoint, string, error) {
		if len(storeResourceTypes) == 0 {
			return nil, runtimeResourceType, nil
		}
		for _, storeType := range storeResourceTypes {
			metricsMap := make(map[string][]metricstore.MetricPoint)
			for _, seriesID := range seriesIDs {
				var series map[string][]metricstore.MetricPoint
				var err error
				if hasCustomWindow {
					series, err = store.QueryAllExact(storeType, seriesID, start, end, stepSecs)
				} else {
					series, err = store.QueryAll(storeType, seriesID, start, end, stepSecs)
				}
				if err != nil {
					return nil, storeType, err
				}
				for metric, points := range series {
					metricsMap[metric] = joinStoredSeries(metricsMap[metric], points)
				}
			}
			if len(metricsMap) > 0 {
				return metricsMap, storeType, nil
			}
		}
		return nil, storeResourceTypes[0], nil
	}
	if store == nil {
		if metricType != "" {
			if apiPoints, source, ok := fallbackSingle(); ok {
				log.Warn().
					Str("resourceType", runtimeResourceType).
					Str("resourceId", resourceID).
					Str("metric", metricType).
					Str("source", source).
					Msg("Metrics store unavailable; serving history from fallback source")
				response := singleHistoryResponse(apiPoints, source)
				w.Header().Set("Content-Type", "application/json")
				if err := r.ensureChartService().WriteHistoryJSONWithEarliest(w, req, response, duration, observerEarliest); err != nil {
					log.Error().Err(err).Msg("Failed to encode metrics history response")
					http.Error(w, "Internal server error", http.StatusInternalServerError)
				}
				return
			}
		} else {
			if apiData, source, diskSources := fallbackAll(); len(apiData) > 0 {
				log.Warn().
					Str("resourceType", runtimeResourceType).
					Str("resourceId", resourceID).
					Str("source", source).
					Msg("Metrics store unavailable; serving history from fallback source")
				w.Header().Set("Content-Type", "application/json")
				if err := r.ensureChartService().WriteHistoryJSONWithEarliest(w, req, allHistoryResponse(apiData, source, diskSources), duration, observerEarliest); err != nil {
					log.Error().Err(err).Msg("Failed to encode metrics history response")
					http.Error(w, "Internal server error", http.StatusInternalServerError)
				}
				return
			}
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error": "Persistent metrics store not available",
		})
		return
	}

	// A populated I/O series (or one recent temperature row) must not hide the
	// native disk-temperature history. The monitor owns local/native selection;
	// supplement only a better series, after successful store and access checks.
	// Keep the issued window and ordinary aggregation contract, and never replace
	// independent metrics or turn a failed store read into a successful fallback.
	supplementDiskTemperature := func(current []metricstore.MetricPoint) ([]metricsHistoryPoint, string) {
		if !fallbackAllowed || runtimeResourceType != "disk" || mock.IsMockEnabled() {
			return nil, ""
		}
		var candidate []monitoring.MetricPoint
		var source string
		if hasCustomWindow {
			candidate, source = monitor.GetDiskMetricsForWindowWithSource(resourceID, "smart_temp", start, end)
		} else {
			candidate, source = monitor.GetDiskMetricsForChartWithSource(resourceID, "smart_temp", duration)
		}
		withinWindow := make([]monitoring.MetricPoint, 0, len(candidate))
		for _, point := range candidate {
			if !point.Timestamp.Before(start) && !point.Timestamp.After(end) {
				withinWindow = append(withinWindow, point)
			}
		}
		apiPoints := buildHistoryPoints(withinWindow, stepSecs)
		if len(apiPoints) == 0 {
			return nil, ""
		}
		var currentSpan int64
		if len(current) > 1 {
			currentSpan = current[len(current)-1].Timestamp.UnixMilli() - current[0].Timestamp.UnixMilli()
		}
		candidateSpan := apiPoints[len(apiPoints)-1].Timestamp - apiPoints[0].Timestamp
		if candidateSpan > currentSpan || (candidateSpan == currentSpan && len(apiPoints) > len(current)) {
			return apiPoints, source
		}
		return nil, ""
	}

	var response interface{}

	if metricType != "" {
		source := historySourceStore
		// Query single metric type
		points, storeTypeUsed, err := queryStoreMetric(queryMetric)
		if err != nil {
			log.Error().Err(err).
				Str("resourceType", runtimeResourceType).
				Str("storeType", storeTypeUsed).
				Str("resourceId", resourceID).
				Str("metric", metricType).
				Msg("Failed to query metrics history")
			http.Error(w, "Failed to query metrics", http.StatusInternalServerError)
			return
		}

		if len(points) == 0 {
			if apiPoints, fallbackSource, ok := fallbackSingle(); ok {
				source = fallbackSource
				log.Info().
					Str("resourceType", runtimeResourceType).
					Str("resourceId", resourceID).
					Str("metric", metricType).
					Str("source", source).
					Msg("Metrics store empty; serving history from fallback source")
				response = singleHistoryResponse(apiPoints, source)
			}
		}

		if response == nil && len(points) > 0 && metricType == "smart_temp" {
			if apiPoints, origin := supplementDiskTemperature(points); len(apiPoints) > 0 {
				if origin == "" {
					origin = historySourceMemory
				}
				response = singleHistoryResponse(apiPoints, origin)
			}
		}

		if response == nil && mock.IsMockEnabled() && runtimeResourceType == "disk" &&
			(metricType == "smart_temp" || metricType == "disk" || metricType == "diskread" || metricType == "diskwrite") {
			targetPoints := chartapi.TargetMockSeriesPoints(duration, historyMaxPoints)
			if len(points) > 0 && len(points) < targetPoints {
				var series []monitoring.MetricPoint
				if hasCustomWindow {
					series, _ = monitor.GetDiskMetricsForWindowWithSource(resourceID, metricType, start, end)
				} else {
					current := points[len(points)-1].Value
					if metricType == "smart_temp" {
						// Pad a temperature series to now only with a reading
						// collected now. Without one (retained, absent, or no
						// such disk) the stored samples stay as they are.
						current = 0
						if disk := findDisk(resourceID); disk != nil && disk.PhysicalDisk != nil &&
							diskinventory.TemperatureCollected(disk.PhysicalDisk.Temperature, disk.PhysicalDisk.Collection) {
							current = float64(disk.PhysicalDisk.Temperature)
						}
					}
					if metricType != "smart_temp" || current > 0 {
						series = chartapi.BuildSyntheticMetricHistorySeries(
							end,
							duration,
							historyMaxPoints,
							"disk",
							resourceID,
							metricType,
							current,
						)
					}
				}
				if len(series) > len(points) {
					source = historySourceMock
					response = singleHistoryResponse(buildHistoryPoints(series, stepSecs), source)
				}
			}
		}

		// Convert to frontend format (timestamps in milliseconds)
		if response == nil {
			response = singleHistoryResponse(buildStoreHistoryPoints(points), source)
		}
	} else {
		source := historySourceStore
		// Query all metrics for this resource
		metricsMap, storeTypeUsed, err := queryStoreAllMetrics()
		if err != nil {
			log.Error().Err(err).
				Str("resourceType", runtimeResourceType).
				Str("storeType", storeTypeUsed).
				Str("resourceId", resourceID).
				Msg("Failed to query all metrics history")
			http.Error(w, "Failed to query metrics", http.StatusInternalServerError)
			return
		}

		if len(metricsMap) == 0 {
			if apiData, fallbackSource, diskSources := fallbackAll(); len(apiData) > 0 {
				source = fallbackSource
				log.Info().
					Str("resourceType", runtimeResourceType).
					Str("resourceId", resourceID).
					Str("source", source).
					Msg("Metrics store empty; serving history from fallback source")
				response = allHistoryResponse(apiData, source, diskSources)
			}
		}

		// Convert to frontend format
		if response == nil {
			apiData := make(map[string][]metricsHistoryPoint, len(metricsMap))
			mixedHostHistory := false
			var diskSources map[string]string
			for metric, points := range metricsMap {
				apiData[metric] = buildStoreHistoryPoints(points)
			}

			if runtimeResourceType == "disk" {
				if points, temperatureSource := supplementDiskTemperature(metricsMap["smart_temp"]); len(points) > 0 {
					apiData["smart_temp"] = points
					diskSources = make(map[string]string, len(apiData))
					for metric := range apiData {
						diskSources[metric] = historySourceStore
					}
					diskSources["smart_temp"] = temperatureSource
				}
			}

			// A stored CPU/capacity row does not establish host I/O coverage.
			// Ask only for missing directions; retain every stored series and
			// the native parser's complete-member/coincident-time requirement.
			// For custom windows, supplement all missing host/agent series from
			// the guest/node ring fallback so all-metrics matches single-metric parity.
			if runtimeResourceType == "agent" && !mock.IsMockEnabled() {
				candidateMetrics := []string{"diskread", "diskwrite"}
				if hasCustomWindow {
					candidateMetrics = []string{
						"cpu", "memory", "memoryused", "disk",
						"diskread", "diskwrite", "netin", "netout",
						"temperature", "gpu", "gpu_memory", "gpu_temperature",
					}
				}
				var missing []string
				for _, metric := range candidateMetrics {
					if len(apiData[metric]) == 0 {
						missing = append(missing, metric)
					}
				}
				if len(missing) > 0 {
					fallback, _ := guestChartMetrics(missing...)
					for _, metric := range missing {
						points := fallback[metric]
						if len(points) == 0 && hasCustomWindow {
							switch metric {
							case "cpu", "memory", "memoryused", "disk", "netin", "netout", "temperature":
								points = monitor.GetNodeMetricsInRange(resourceID, metric, start, end)
							}
						}
						var withinWindow []monitoring.MetricPoint
						for _, point := range points {
							if !point.Timestamp.Before(start) && !point.Timestamp.After(end) {
								withinWindow = append(withinWindow, point)
							}
						}
						if len(withinWindow) > 0 {
							apiData[metric] = buildHistoryPoints(withinWindow, stepSecs)
							mixedHostHistory = true
						}
					}
				}
			}

			// QueryAll can return a non-empty but incomplete mock metric map. Fill
			// only the absent series from the deterministic chart fallback so one
			// populated metric cannot suppress entire drawer groups.
			if mock.IsMockEnabled() {
				if fallbackData, fallbackSource, _ := fallbackAll(); len(fallbackData) > 0 {
					supplemented := false
					for metric, points := range fallbackData {
						if len(apiData[metric]) > 0 || len(points) == 0 {
							continue
						}
						apiData[metric] = points
						supplemented = true
					}
					if supplemented {
						source = fallbackSource
						log.Info().
							Str("resourceType", runtimeResourceType).
							Str("resourceId", resourceID).
							Str("source", source).
							Msg("Metrics store incomplete; supplementing missing mock history series")
					}
				}
			}

			all := allHistoryResponse(apiData, source, diskSources)
			if mixedHostHistory {
				// The optional hint describes no single origin in this reply:
				// stored CPU/capacity survives beside native or ring I/O. Calling
				// all of it "memory" falsely says the history store has no data.
				all.Source = ""
			}
			response = all
		}
	}

	w.Header().Set("Content-Type", "application/json")
	if err := r.ensureChartService().WriteHistoryJSONWithEarliest(w, req, response, duration, observerEarliest); err != nil {
		log.Error().Err(err).Msg("Failed to encode metrics history response")
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}

// joinStoredSeries adds the readings of prior to current in time order. Where
// both have a point for the same time, current's is kept.
func joinStoredSeries(current, prior []metricstore.MetricPoint) []metricstore.MetricPoint {
	// Most guests have one series, so hand it back without copying it.
	if len(prior) == 0 {
		return current
	}
	if len(current) == 0 {
		return prior
	}
	joined := append(slices.Clone(current), prior...)
	slices.SortStableFunc(joined, func(a, b metricstore.MetricPoint) int {
		return a.Timestamp.Compare(b.Timestamp)
	})
	return slices.CompactFunc(joined, func(a, b metricstore.MetricPoint) bool {
		return a.Timestamp.Equal(b.Timestamp)
	})
}

func canonicalizeMetricsHistoryResourceID(runtimeResourceType, resourceID string) string {
	trimmed := strings.TrimSpace(resourceID)
	if runtimeResourceType != "k8s" {
		return trimmed
	}
	if strings.Contains(trimmed, ":pod:") {
		return unifiedresources.CanonicalKubernetesPodMetricID(trimmed)
	}
	return trimmed
}

// liveReadingSources are the sources that supply the readings of the rows
// liveMetricPoints reads, so their sightings decide whether those readings are
// current. A PBS sighting can join a host row without supplying its metrics,
// and availability probes report reachability, not readings.
var liveReadingSources = []unifiedresources.DataSource{
	unifiedresources.SourceProxmox,
	unifiedresources.SourceAgent,
	unifiedresources.SourceDocker,
	unifiedresources.SourceVMware,
	unifiedresources.SourceTrueNAS,
}

// readingSightingsLapsed reports whether a row records at least one reading
// source and the registry has marked every one of them stale. A sighting that
// was never delivered (unknown) is not evidence of a lapse.
func readingSightingsLapsed(sourceStatus func(unifiedresources.DataSource) (unifiedresources.SourceStatus, bool)) bool {
	recorded := false
	for _, source := range liveReadingSources {
		status, ok := sourceStatus(source)
		if !ok {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(status.Status), "stale") {
			return false
		}
		recorded = true
	}
	return recorded
}

func normalizeMetricsHistoryResourceType(input string) (responseType string, runtimeType string, storeTypes []string, err error) {
	switch strings.ToLower(strings.TrimSpace(input)) {
	case "node":
		return "node", "node", []string{"node"}, nil
	case "storage":
		return "storage", "storage", []string{"storage"}, nil
	case "agent":
		return "agent", "agent", []string{"agent", "node"}, nil
	case "disk":
		return "disk", "disk", []string{"disk"}, nil
	case "k8s", "pod", "k8s-cluster", "k8s-node", "k8s-deployment":
		// Kubernetes history lives under one store type. The registry's
		// MetricsTarget names the specific kind, so accept those too and let
		// every caller pass a target through unchanged.
		return "k8s", "k8s", []string{"k8s"}, nil
	case "vm":
		return "vm", "vm", []string{"vm"}, nil
	case "system-container":
		return "system-container", "system-container", []string{"container"}, nil
	case "oci-container":
		return "oci-container", "oci-container", []string{"container"}, nil
	case "app-container":
		return "app-container", "app-container", []string{"dockerContainer", "docker"}, nil
	case "docker-host":
		return "docker-host", "docker-host", []string{"dockerHost"}, nil
	default:
		return "", "", nil, fmt.Errorf("unsupported resourceType %q", input)
	}
}
