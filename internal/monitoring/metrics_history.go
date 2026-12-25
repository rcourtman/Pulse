package monitoring

import (
	"math"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rs/zerolog/log"
)

// MetricPoint is an alias for models.MetricPoint
type MetricPoint = models.MetricPoint

// historyPoint is how MetricsHistory keeps a sample. A MetricPoint is twice the
// size and carries a time zone pointer, so every retained sample also has to be
// scanned on every garbage collection. Readers still get MetricPoints.
type historyPoint struct {
	value float64
	at    int64 // Unix nanoseconds, see historyNanos
}

const (
	minHistorySeconds = math.MinInt64/int64(time.Second) + 1
	maxHistorySeconds = math.MaxInt64/int64(time.Second) - 1
)

// historyNanos is t.UnixNano, except that a time outside the years an int64 of
// nanoseconds can hold (1677 to 2262) stays before or after every other sample
// instead of wrapping around.
func historyNanos(t time.Time) int64 {
	switch seconds := t.Unix(); {
	case seconds < minHistorySeconds:
		return math.MinInt64
	case seconds > maxHistorySeconds:
		return math.MaxInt64
	default:
		return t.UnixNano()
	}
}

func (p historyPoint) metricPoint() MetricPoint {
	return MetricPoint{Value: p.value, Timestamp: time.Unix(0, p.at)}
}

// GuestMetrics holds historical metrics for a single guest
type GuestMetrics struct {
	CPU            []historyPoint `json:"cpu"`
	Memory         []historyPoint `json:"memory"`
	MemoryUsed     []historyPoint `json:"memoryused"`
	Disk           []historyPoint `json:"disk"`
	GPU            []historyPoint `json:"gpu"`
	GPUMemory      []historyPoint `json:"gpu_memory"`
	GPUTemperature []historyPoint `json:"gpu_temperature"`
	DiskRead       []historyPoint `json:"diskread"`
	DiskWrite      []historyPoint `json:"diskwrite"`
	NetworkIn      []historyPoint `json:"netin"`
	NetworkOut     []historyPoint `json:"netout"`
	Temperature    []historyPoint `json:"temperature"`
}

// StorageMetrics holds historical metrics for a single storage
type StorageMetrics struct {
	Usage []historyPoint `json:"usage"`
	Used  []historyPoint `json:"used"`
	Total []historyPoint `json:"total"`
	Avail []historyPoint `json:"avail"`
}

// DiskMetrics holds historical metrics for a single physical disk.
type DiskMetrics struct {
	Temperature []historyPoint `json:"smart_temp"`
	Utilization []historyPoint `json:"disk"`
	DiskRead    []historyPoint `json:"diskread"`
	DiskWrite   []historyPoint `json:"diskwrite"`
}

// MetricsHistory maintains historical metrics for guests, nodes, storage, and disks.
type MetricsHistory struct {
	mu             sync.RWMutex
	guestMetrics   map[string]*GuestMetrics   // key: guestID
	nodeMetrics    map[string]*GuestMetrics   // key: nodeID
	storageMetrics map[string]*StorageMetrics // key: storageID
	diskMetrics    map[string]*DiskMetrics    // key: disk metrics resource ID
	maxDataPoints  int
	retentionTime  time.Duration

	capacityForecastMu    sync.Mutex
	capacityForecastCache map[string]storageCapacityForecastCacheEntry
	metricWindowMu        sync.Mutex
	metricWindowCache     map[string]metricWindowCacheEntry
	metricWindowBytes     int
	metricWindowSweepAt   time.Time
}

// NewMetricsHistory creates a new metrics history tracker
func NewMetricsHistory(maxDataPoints int, retentionTime time.Duration) *MetricsHistory {
	return &MetricsHistory{
		guestMetrics:   make(map[string]*GuestMetrics),
		nodeMetrics:    make(map[string]*GuestMetrics),
		storageMetrics: make(map[string]*StorageMetrics),
		diskMetrics:    make(map[string]*DiskMetrics),
		maxDataPoints:  maxDataPoints,
		retentionTime:  retentionTime,
	}
}

func (mh *MetricsHistory) clone() *MetricsHistory {
	if mh == nil {
		return nil
	}

	mh.mu.RLock()
	defer mh.mu.RUnlock()

	cloned := NewMetricsHistory(mh.maxDataPoints, mh.retentionTime)
	for id, metrics := range mh.guestMetrics {
		cloned.guestMetrics[id] = cloneGuestMetrics(metrics)
	}
	for id, metrics := range mh.nodeMetrics {
		cloned.nodeMetrics[id] = cloneGuestMetrics(metrics)
	}
	for id, metrics := range mh.storageMetrics {
		if metrics == nil {
			cloned.storageMetrics[id] = nil
			continue
		}
		cloned.storageMetrics[id] = &StorageMetrics{
			Usage: append([]historyPoint(nil), metrics.Usage...),
			Used:  append([]historyPoint(nil), metrics.Used...),
			Total: append([]historyPoint(nil), metrics.Total...),
			Avail: append([]historyPoint(nil), metrics.Avail...),
		}
	}
	for id, metrics := range mh.diskMetrics {
		if metrics == nil {
			cloned.diskMetrics[id] = nil
			continue
		}
		cloned.diskMetrics[id] = &DiskMetrics{
			Temperature: append([]historyPoint(nil), metrics.Temperature...),
			Utilization: append([]historyPoint(nil), metrics.Utilization...),
			DiskRead:    append([]historyPoint(nil), metrics.DiskRead...),
			DiskWrite:   append([]historyPoint(nil), metrics.DiskWrite...),
		}
	}
	return cloned
}

func cloneGuestMetrics(metrics *GuestMetrics) *GuestMetrics {
	if metrics == nil {
		return nil
	}
	return &GuestMetrics{
		CPU:            append([]historyPoint(nil), metrics.CPU...),
		Memory:         append([]historyPoint(nil), metrics.Memory...),
		MemoryUsed:     append([]historyPoint(nil), metrics.MemoryUsed...),
		Disk:           append([]historyPoint(nil), metrics.Disk...),
		GPU:            append([]historyPoint(nil), metrics.GPU...),
		GPUMemory:      append([]historyPoint(nil), metrics.GPUMemory...),
		GPUTemperature: append([]historyPoint(nil), metrics.GPUTemperature...),
		DiskRead:       append([]historyPoint(nil), metrics.DiskRead...),
		DiskWrite:      append([]historyPoint(nil), metrics.DiskWrite...),
		NetworkIn:      append([]historyPoint(nil), metrics.NetworkIn...),
		NetworkOut:     append([]historyPoint(nil), metrics.NetworkOut...),
		Temperature:    append([]historyPoint(nil), metrics.Temperature...),
	}
}

// Reset clears all historical metrics data.
func (mh *MetricsHistory) Reset() {
	mh.mu.Lock()
	mh.guestMetrics = make(map[string]*GuestMetrics)
	mh.nodeMetrics = make(map[string]*GuestMetrics)
	mh.storageMetrics = make(map[string]*StorageMetrics)
	mh.diskMetrics = make(map[string]*DiskMetrics)
	mh.mu.Unlock()

	mh.metricWindowMu.Lock()
	mh.metricWindowCache = nil
	mh.metricWindowBytes = 0
	mh.metricWindowSweepAt = time.Time{}
	mh.metricWindowMu.Unlock()
}

// AddGuestMetric adds a metric value for a guest
func (mh *MetricsHistory) AddGuestMetric(guestID string, metricType string, value float64, timestamp time.Time) {
	mh.addGuestMetrics(guestID, timestamp, []guestMetricSample{{metricType, value}})
}

type guestMetricSample struct {
	kind  string
	value float64
}

// addGuestMetrics records one guest observation under a single write lock.
func (mh *MetricsHistory) addGuestMetrics(guestID string, timestamp time.Time, samples []guestMetricSample) {
	mh.mu.Lock()
	defer mh.mu.Unlock()

	metrics, exists := mh.guestMetrics[guestID]
	if !exists {
		metrics = &GuestMetrics{}
		mh.guestMetrics[guestID] = metrics
	}
	at := historyNanos(timestamp)
	for _, sample := range samples {
		mh.appendGuestMetric(metrics, sample.kind, historyPoint{value: sample.value, at: at})
	}
}

// appendGuestMetric requires mh.mu to be write-locked.
func (mh *MetricsHistory) appendGuestMetric(metrics *GuestMetrics, metricType string, point historyPoint) {
	switch metricType {
	case "cpu":
		metrics.CPU = mh.appendMetric(metrics.CPU, point)
	case "memory":
		metrics.Memory = mh.appendMetric(metrics.Memory, point)
	case "memoryused":
		metrics.MemoryUsed = mh.appendMetric(metrics.MemoryUsed, point)
	case "disk":
		metrics.Disk = mh.appendMetric(metrics.Disk, point)
	case "gpu":
		metrics.GPU = mh.appendMetric(metrics.GPU, point)
	case "gpu_memory":
		metrics.GPUMemory = mh.appendMetric(metrics.GPUMemory, point)
	case "gpu_temperature":
		metrics.GPUTemperature = mh.appendMetric(metrics.GPUTemperature, point)
	case "diskread":
		metrics.DiskRead = mh.appendMetric(metrics.DiskRead, point)
	case "diskwrite":
		metrics.DiskWrite = mh.appendMetric(metrics.DiskWrite, point)
	case "netin":
		metrics.NetworkIn = mh.appendMetric(metrics.NetworkIn, point)
	case "netout":
		metrics.NetworkOut = mh.appendMetric(metrics.NetworkOut, point)
	case "temperature":
		metrics.Temperature = mh.appendMetric(metrics.Temperature, point)
	}
}

// AddNodeMetric adds a metric value for a node
func (mh *MetricsHistory) AddNodeMetric(nodeID string, metricType string, value float64, timestamp time.Time) {
	mh.mu.Lock()
	defer mh.mu.Unlock()

	// Initialize node metrics if not exists
	if _, exists := mh.nodeMetrics[nodeID]; !exists {
		mh.nodeMetrics[nodeID] = &GuestMetrics{}
	}

	metrics := mh.nodeMetrics[nodeID]
	point := historyPoint{value: value, at: historyNanos(timestamp)}

	// Add metric based on type
	switch metricType {
	case "cpu":
		metrics.CPU = mh.appendMetric(metrics.CPU, point)
	case "memory":
		metrics.Memory = mh.appendMetric(metrics.Memory, point)
	case "memoryused":
		metrics.MemoryUsed = mh.appendMetric(metrics.MemoryUsed, point)
	case "disk":
		metrics.Disk = mh.appendMetric(metrics.Disk, point)
	case "netin":
		metrics.NetworkIn = mh.appendMetric(metrics.NetworkIn, point)
	case "netout":
		metrics.NetworkOut = mh.appendMetric(metrics.NetworkOut, point)
	case "temperature":
		metrics.Temperature = mh.appendMetric(metrics.Temperature, point)
	}
}

const maxHistoryMetricMagnitude = 1e30

// appendMetric appends a metric point and maintains max data points and retention
func (mh *MetricsHistory) appendMetric(metrics []historyPoint, point historyPoint) []historyPoint {
	if math.IsNaN(point.value) || math.IsInf(point.value, 0) || math.Abs(point.value) > maxHistoryMetricMagnitude {
		return metrics
	}
	// Keep a single canonical value per timestamp so chart consumers never
	// have to guess which duplicate tail point to render.
	addPoint := true
	if len(metrics) > 0 && metrics[len(metrics)-1].at == point.at {
		metrics[len(metrics)-1] = point
		addPoint = false
	}

	// Find the retained window as if we had appended. Trim before adding
	// the sample so a full array does not grow just to drop old points.
	cutoff := historyNanos(time.Now().Add(-mh.retentionTime))
	firstRetained := 0
	for firstRetained < len(metrics) && metrics[firstRetained].at <= cutoff {
		firstRetained++
	}
	// Retention removes the expired prefix, not late samples behind
	// a retained point. Do not assume the incoming timestamp is ordered.
	if firstRetained == len(metrics) && point.at <= cutoff {
		addPoint = false
	}
	end := len(metrics)
	if addPoint {
		end++
	}
	firstRetained = max(firstRetained, end-mh.maxDataPoints)
	if firstRetained >= end {
		return releaseTrimmedCapacity(metrics[:0])
	}
	// Compact instead of re-slicing the front: keep the full backing
	// capacity visible to releaseTrimmedCapacity for oversized seeds.
	if firstRetained > 0 {
		metrics = dropOldestPoints(metrics, firstRetained)
	}
	if addPoint {
		metrics = append(mh.growWithinPointLimit(metrics), point)
	}

	return releaseTrimmedCapacity(metrics)
}

// dropOldestPoints moves the points after the first n to the front, in blocks.
// One large copy onto itself 16 bytes earlier takes a slow path on common CPUs,
// and a full series makes that move for every sample it records.
func dropOldestPoints(metrics []historyPoint, n int) []historyPoint {
	const block = 64
	kept := len(metrics) - n
	for i := 0; i < kept; i += block {
		copy(metrics[i:min(i+block, kept)], metrics[i+n:])
	}
	return metrics[:kept]
}

// growWithinPointLimit makes the last growth step of a live series land on
// maxDataPoints. A series never holds more points than that, but append's own
// growth takes a 1,000-point series to 1,280 slots, and every full series
// would keep the spare slots for as long as its resource is monitored.
func (mh *MetricsHistory) growWithinPointLimit(metrics []historyPoint) []historyPoint {
	if len(metrics) < cap(metrics) || len(metrics) >= mh.maxDataPoints || 2*len(metrics) < mh.maxDataPoints {
		return metrics
	}
	grown := make([]historyPoint, len(metrics), mh.maxDataPoints)
	copy(grown, metrics)
	return grown
}

// releaseTrimmedCapacity copies the retained window into a right-sized
// backing array when the window occupies a small fraction of it. After a
// dense historical seed (~2,800 points/series) ages out of retention, every
// series would otherwise keep its seed-sized array while holding a few
// hundred live points — across thousands of series that pinned ~700MB on
// the public demo and wedged it against its memory cgroup. The trims above
// compact in place (never re-slice the front) so cap() here reflects the
// full backing array. The 4x threshold keeps the copy amortized: a healthy
// sliding window sits between 1x and ~2x capacity and never triggers it.
func releaseTrimmedCapacity(metrics []historyPoint) []historyPoint {
	if cap(metrics) <= 64 || cap(metrics) <= 4*len(metrics) {
		return metrics
	}
	resized := make([]historyPoint, len(metrics), len(metrics)+len(metrics)/4+8)
	copy(resized, metrics)
	return resized
}

// appendMetricSeries applies the same retention, duplicate-tail, and capacity
// rules as appendMetric while amortizing them across a historical backfill.
// Seed timestamps are ordered oldest-first, matching the live append contract.
func (mh *MetricsHistory) appendMetricSeries(metrics []historyPoint, values []float64, timestamps []time.Time) []historyPoint {
	count := len(values)
	if len(timestamps) < count {
		count = len(timestamps)
	}
	if count == 0 {
		return metrics
	}

	for i := 0; i < count; i++ {
		point := historyPoint{value: values[i], at: historyNanos(timestamps[i])}
		if len(metrics) > 0 && metrics[len(metrics)-1].at == point.at {
			metrics[len(metrics)-1] = point
		} else {
			metrics = append(metrics, point)
		}
	}

	cutoff := historyNanos(time.Now().Add(-mh.retentionTime))
	firstRetained := sort.Search(len(metrics), func(i int) bool {
		return metrics[i].at > cutoff
	})
	if firstRetained == len(metrics) {
		metrics = metrics[:0]
	} else if firstRetained > 0 {
		metrics = append(metrics[:0], metrics[firstRetained:]...)
	}

	if over := len(metrics) - mh.maxDataPoints; over > 0 {
		metrics = append(metrics[:0], metrics[over:]...)
	}
	return releaseTrimmedCapacity(metrics)
}

func (mh *MetricsHistory) addGuestMetricSeries(guestID, metricType string, values []float64, timestamps []time.Time) {
	mh.mu.Lock()
	defer mh.mu.Unlock()

	if _, exists := mh.guestMetrics[guestID]; !exists {
		mh.guestMetrics[guestID] = &GuestMetrics{}
	}
	metrics := mh.guestMetrics[guestID]
	switch metricType {
	case "cpu":
		metrics.CPU = mh.appendMetricSeries(metrics.CPU, values, timestamps)
	case "memory":
		metrics.Memory = mh.appendMetricSeries(metrics.Memory, values, timestamps)
	case "memoryused":
		metrics.MemoryUsed = mh.appendMetricSeries(metrics.MemoryUsed, values, timestamps)
	case "disk":
		metrics.Disk = mh.appendMetricSeries(metrics.Disk, values, timestamps)
	case "gpu":
		metrics.GPU = mh.appendMetricSeries(metrics.GPU, values, timestamps)
	case "gpu_memory":
		metrics.GPUMemory = mh.appendMetricSeries(metrics.GPUMemory, values, timestamps)
	case "gpu_temperature":
		metrics.GPUTemperature = mh.appendMetricSeries(metrics.GPUTemperature, values, timestamps)
	case "diskread":
		metrics.DiskRead = mh.appendMetricSeries(metrics.DiskRead, values, timestamps)
	case "diskwrite":
		metrics.DiskWrite = mh.appendMetricSeries(metrics.DiskWrite, values, timestamps)
	case "netin":
		metrics.NetworkIn = mh.appendMetricSeries(metrics.NetworkIn, values, timestamps)
	case "netout":
		metrics.NetworkOut = mh.appendMetricSeries(metrics.NetworkOut, values, timestamps)
	case "temperature":
		metrics.Temperature = mh.appendMetricSeries(metrics.Temperature, values, timestamps)
	}
}

func (mh *MetricsHistory) addNodeMetricSeries(nodeID, metricType string, values []float64, timestamps []time.Time) {
	mh.mu.Lock()
	defer mh.mu.Unlock()

	if _, exists := mh.nodeMetrics[nodeID]; !exists {
		mh.nodeMetrics[nodeID] = &GuestMetrics{}
	}
	metrics := mh.nodeMetrics[nodeID]
	switch metricType {
	case "cpu":
		metrics.CPU = mh.appendMetricSeries(metrics.CPU, values, timestamps)
	case "memory":
		metrics.Memory = mh.appendMetricSeries(metrics.Memory, values, timestamps)
	case "memoryused":
		metrics.MemoryUsed = mh.appendMetricSeries(metrics.MemoryUsed, values, timestamps)
	case "disk":
		metrics.Disk = mh.appendMetricSeries(metrics.Disk, values, timestamps)
	case "netin":
		metrics.NetworkIn = mh.appendMetricSeries(metrics.NetworkIn, values, timestamps)
	case "netout":
		metrics.NetworkOut = mh.appendMetricSeries(metrics.NetworkOut, values, timestamps)
	case "temperature":
		metrics.Temperature = mh.appendMetricSeries(metrics.Temperature, values, timestamps)
	}
}

func (mh *MetricsHistory) addStorageMetricSeries(storageID, metricType string, values []float64, timestamps []time.Time) {
	mh.mu.Lock()
	defer mh.mu.Unlock()

	if _, exists := mh.storageMetrics[storageID]; !exists {
		mh.storageMetrics[storageID] = &StorageMetrics{}
	}
	metrics := mh.storageMetrics[storageID]
	switch metricType {
	case "usage":
		metrics.Usage = mh.appendMetricSeries(metrics.Usage, values, timestamps)
	case "used":
		metrics.Used = mh.appendMetricSeries(metrics.Used, values, timestamps)
	case "total":
		metrics.Total = mh.appendMetricSeries(metrics.Total, values, timestamps)
	case "avail":
		metrics.Avail = mh.appendMetricSeries(metrics.Avail, values, timestamps)
	}
}

func (mh *MetricsHistory) addDiskMetricSeries(resourceID, metricType string, values []float64, timestamps []time.Time) {
	mh.mu.Lock()
	defer mh.mu.Unlock()

	if _, exists := mh.diskMetrics[resourceID]; !exists {
		mh.diskMetrics[resourceID] = &DiskMetrics{}
	}
	metrics := mh.diskMetrics[resourceID]
	switch metricType {
	case "disk":
		metrics.Utilization = mh.appendMetricSeries(metrics.Utilization, values, timestamps)
	case "diskread":
		metrics.DiskRead = mh.appendMetricSeries(metrics.DiskRead, values, timestamps)
	case "diskwrite":
		metrics.DiskWrite = mh.appendMetricSeries(metrics.DiskWrite, values, timestamps)
	case "smart_temp":
		metrics.Temperature = mh.appendMetricSeries(metrics.Temperature, values, timestamps)
	}
}

// GetGuestMetrics returns historical metrics for a guest
func (mh *MetricsHistory) GetGuestMetrics(guestID string, metricType string, duration time.Duration) []MetricPoint {
	mh.mu.RLock()
	defer mh.mu.RUnlock()

	metrics, exists := mh.guestMetrics[guestID]
	if !exists {
		return []MetricPoint{}
	}

	cutoffTime := time.Now().Add(-duration)
	var data []historyPoint

	switch metricType {
	case "cpu":
		data = metrics.CPU
	case "memory":
		data = metrics.Memory
	case "memoryused":
		data = metrics.MemoryUsed
	case "disk":
		data = metrics.Disk
	case "gpu":
		data = metrics.GPU
	case "gpu_memory":
		data = metrics.GPUMemory
	case "gpu_temperature":
		data = metrics.GPUTemperature
	case "diskread":
		data = metrics.DiskRead
	case "diskwrite":
		data = metrics.DiskWrite
	case "netin":
		data = metrics.NetworkIn
	case "netout":
		data = metrics.NetworkOut
	case "temperature":
		data = metrics.Temperature
	default:
		return []MetricPoint{}
	}

	return readHistory(data, cutoffTime)
}

// GetNodeMetrics returns historical metrics for a node
func (mh *MetricsHistory) GetNodeMetrics(nodeID string, metricType string, duration time.Duration) []MetricPoint {
	mh.mu.RLock()
	defer mh.mu.RUnlock()

	metrics, exists := mh.nodeMetrics[nodeID]
	if !exists {
		return []MetricPoint{}
	}

	cutoffTime := time.Now().Add(-duration)
	var data []historyPoint

	switch metricType {
	case "cpu":
		data = metrics.CPU
	case "memory":
		data = metrics.Memory
	case "memoryused":
		data = metrics.MemoryUsed
	case "disk":
		data = metrics.Disk
	case "netin":
		data = metrics.NetworkIn
	case "netout":
		data = metrics.NetworkOut
	case "temperature":
		data = metrics.Temperature
	default:
		return []MetricPoint{}
	}

	return readHistory(data, cutoffTime)
}

// readHistory returns only the points whose timestamp is after cutoffTime.
func readHistory(data []historyPoint, cutoffTime time.Time) []MetricPoint {
	if len(data) == 0 {
		return []MetricPoint{} // Not nil: empty series are [] in JSON, not null.
	}
	// Skip the expired prefix, then count the survivors before allocating.
	// Dense chart reads otherwise repeatedly grow and copy their result under
	// the History read lock. Allocate only the requested window, not all stored
	// points.
	cutoff := historyNanos(cutoffTime)
	first := 0
	for first < len(data) && data[first].at <= cutoff {
		first++
	}
	data = data[first:]
	count := 0
	for _, point := range data {
		if point.at > cutoff {
			count++
		}
	}
	return appendHistoryAfter(make([]MetricPoint, 0, count), data, cutoff)
}

// appendHistoryAfter keeps the stored order even when it is not chronological.
func appendHistoryAfter(dst []MetricPoint, data []historyPoint, cutoff int64) []MetricPoint {
	for _, point := range data {
		if point.at > cutoff {
			dst = append(dst, point.metricPoint())
		}
	}
	return dst
}

// readHistoryWindow returns points whose timestamp lies within [start, end] inclusive.
func readHistoryWindow(data []historyPoint, start, end time.Time) []MetricPoint {
	if end.Before(start) || len(data) == 0 {
		return []MetricPoint{}
	}
	from, to := historyNanos(start), historyNanos(end)
	count := 0
	for _, point := range data {
		if point.at >= from && point.at <= to {
			count++
		}
	}
	window := make([]MetricPoint, 0, count)
	for _, point := range data {
		if point.at >= from && point.at <= to {
			window = append(window, point.metricPoint())
		}
	}
	return window
}

// filterMetricsByWindow returns points whose timestamp lies within [start, end] inclusive.
func filterMetricsByWindow(data []MetricPoint, start, end time.Time) []MetricPoint {
	if end.Before(start) || len(data) == 0 {
		return []MetricPoint{}
	}
	count := 0
	for _, point := range data {
		if !point.Timestamp.Before(start) && !point.Timestamp.After(end) {
			count++
		}
	}
	filtered := make([]MetricPoint, count)
	if count == 0 {
		return filtered
	}
	next := 0
	for _, point := range data {
		if !point.Timestamp.Before(start) && !point.Timestamp.After(end) {
			filtered[next] = point
			next++
		}
	}
	return filtered
}

// GetGuestMetricsInRange returns historical metrics for a guest within [start, end] inclusive.
func (mh *MetricsHistory) GetGuestMetricsInRange(guestID, metricType string, start, end time.Time) []MetricPoint {
	mh.mu.RLock()
	defer mh.mu.RUnlock()

	metrics, exists := mh.guestMetrics[guestID]
	if !exists {
		return []MetricPoint{}
	}

	var data []historyPoint
	switch metricType {
	case "cpu":
		data = metrics.CPU
	case "memory":
		data = metrics.Memory
	case "memoryused":
		data = metrics.MemoryUsed
	case "disk":
		data = metrics.Disk
	case "gpu":
		data = metrics.GPU
	case "gpu_memory":
		data = metrics.GPUMemory
	case "gpu_temperature":
		data = metrics.GPUTemperature
	case "diskread":
		data = metrics.DiskRead
	case "diskwrite":
		data = metrics.DiskWrite
	case "netin":
		data = metrics.NetworkIn
	case "netout":
		data = metrics.NetworkOut
	case "temperature":
		data = metrics.Temperature
	default:
		return []MetricPoint{}
	}

	return readHistoryWindow(data, start, end)
}

// GetNodeMetricsInRange returns historical metrics for a node within [start, end] inclusive.
func (mh *MetricsHistory) GetNodeMetricsInRange(nodeID, metricType string, start, end time.Time) []MetricPoint {
	mh.mu.RLock()
	defer mh.mu.RUnlock()

	metrics, exists := mh.nodeMetrics[nodeID]
	if !exists {
		return []MetricPoint{}
	}

	var data []historyPoint
	switch metricType {
	case "cpu":
		data = metrics.CPU
	case "memory":
		data = metrics.Memory
	case "memoryused":
		data = metrics.MemoryUsed
	case "disk":
		data = metrics.Disk
	case "netin":
		data = metrics.NetworkIn
	case "netout":
		data = metrics.NetworkOut
	case "temperature":
		data = metrics.Temperature
	default:
		return []MetricPoint{}
	}

	return readHistoryWindow(data, start, end)
}

// GetAllGuestMetricsInRange returns all metrics for a guest within [start, end] inclusive.
func (mh *MetricsHistory) GetAllGuestMetricsInRange(guestID string, start, end time.Time) map[string][]MetricPoint {
	mh.mu.RLock()
	defer mh.mu.RUnlock()

	result := make(map[string][]MetricPoint)
	metrics, exists := mh.guestMetrics[guestID]
	if !exists {
		return result
	}

	result["cpu"] = readHistoryWindow(metrics.CPU, start, end)
	result["memory"] = readHistoryWindow(metrics.Memory, start, end)
	result["memoryused"] = readHistoryWindow(metrics.MemoryUsed, start, end)
	result["disk"] = readHistoryWindow(metrics.Disk, start, end)
	result["gpu"] = readHistoryWindow(metrics.GPU, start, end)
	result["gpu_memory"] = readHistoryWindow(metrics.GPUMemory, start, end)
	result["gpu_temperature"] = readHistoryWindow(metrics.GPUTemperature, start, end)
	result["diskread"] = readHistoryWindow(metrics.DiskRead, start, end)
	result["diskwrite"] = readHistoryWindow(metrics.DiskWrite, start, end)
	result["netin"] = readHistoryWindow(metrics.NetworkIn, start, end)
	result["netout"] = readHistoryWindow(metrics.NetworkOut, start, end)
	result["temperature"] = readHistoryWindow(metrics.Temperature, start, end)

	return result
}

// GetAllStorageMetricsInRange returns all metrics for storage within [start, end] inclusive.
func (mh *MetricsHistory) GetAllStorageMetricsInRange(storageID string, start, end time.Time) map[string][]MetricPoint {
	mh.mu.RLock()
	defer mh.mu.RUnlock()

	result := make(map[string][]MetricPoint)
	metrics, exists := mh.storageMetrics[storageID]
	if !exists {
		return result
	}

	result["usage"] = readHistoryWindow(metrics.Usage, start, end)
	result["used"] = readHistoryWindow(metrics.Used, start, end)
	result["total"] = readHistoryWindow(metrics.Total, start, end)
	result["avail"] = readHistoryWindow(metrics.Avail, start, end)

	return result
}

// GetDiskMetricsInRange returns historical metrics for a physical disk within [start, end] inclusive.
func (mh *MetricsHistory) GetDiskMetricsInRange(resourceID, metricType string, start, end time.Time) []MetricPoint {
	mh.mu.RLock()
	defer mh.mu.RUnlock()

	metrics, exists := mh.diskMetrics[resourceID]
	if !exists {
		return []MetricPoint{}
	}

	switch metricType {
	case "disk":
		return readHistoryWindow(metrics.Utilization, start, end)
	case "diskread":
		return readHistoryWindow(metrics.DiskRead, start, end)
	case "diskwrite":
		return readHistoryWindow(metrics.DiskWrite, start, end)
	case "smart_temp":
		return readHistoryWindow(metrics.Temperature, start, end)
	default:
		return []MetricPoint{}
	}
}

func metricsSeriesCoverageSpanAfter(data []historyPoint, cutoffTime time.Time) time.Duration {
	if len(data) < 2 {
		return 0
	}

	cutoff := historyNanos(cutoffTime)
	first := sort.Search(len(data), func(i int) bool {
		return data[i].at > cutoff
	})
	if first >= len(data)-1 {
		return 0
	}

	oldest := data[first].at
	newest := data[len(data)-1].at
	if newest <= oldest {
		return 0
	}
	return time.Duration(newest - oldest)
}

func guestMetricSeries(metrics *GuestMetrics, metricType string) []historyPoint {
	if metrics == nil {
		return nil
	}

	switch metricType {
	case "cpu":
		return metrics.CPU
	case "memory":
		return metrics.Memory
	case "memoryused":
		return metrics.MemoryUsed
	case "disk":
		return metrics.Disk
	case "gpu":
		return metrics.GPU
	case "gpu_memory":
		return metrics.GPUMemory
	case "gpu_temperature":
		return metrics.GPUTemperature
	case "diskread":
		return metrics.DiskRead
	case "diskwrite":
		return metrics.DiskWrite
	case "netin":
		return metrics.NetworkIn
	case "netout":
		return metrics.NetworkOut
	case "temperature":
		return metrics.Temperature
	default:
		return nil
	}
}

func guestMetricsCoverageSpan(metrics *GuestMetrics, metricTypes []string, cutoffTime time.Time) time.Duration {
	if metrics == nil {
		return 0
	}

	if len(metricTypes) == 0 {
		metricTypes = []string{"cpu", "memory", "memoryused", "disk", "gpu", "gpu_memory", "gpu_temperature", "diskread", "diskwrite", "netin", "netout", "temperature"}
	}

	var best time.Duration
	for _, metricType := range metricTypes {
		if span := metricsSeriesCoverageSpanAfter(guestMetricSeries(metrics, metricType), cutoffTime); span > best {
			best = span
		}
	}
	return best
}

// GuestMetricCoverageSpan returns the best in-memory coverage span across the
// requested guest metric types after applying the requested duration window.
func (mh *MetricsHistory) GuestMetricCoverageSpan(guestID string, metricTypes []string, duration time.Duration) time.Duration {
	if mh == nil {
		return 0
	}

	mh.mu.RLock()
	defer mh.mu.RUnlock()

	metrics, exists := mh.guestMetrics[guestID]
	if !exists {
		return 0
	}

	return guestMetricsCoverageSpan(metrics, metricTypes, time.Now().Add(-duration))
}

// NodeMetricCoverageSpan returns the best in-memory coverage span across the
// requested node metric types after applying the requested duration window.
func (mh *MetricsHistory) NodeMetricCoverageSpan(nodeID string, metricTypes []string, duration time.Duration) time.Duration {
	if mh == nil {
		return 0
	}

	mh.mu.RLock()
	defer mh.mu.RUnlock()

	metrics, exists := mh.nodeMetrics[nodeID]
	if !exists {
		return 0
	}

	return guestMetricsCoverageSpan(metrics, metricTypes, time.Now().Add(-duration))
}

// GetAllGuestMetrics returns all metrics for a guest within a duration
func (mh *MetricsHistory) GetAllGuestMetrics(guestID string, duration time.Duration) map[string][]MetricPoint {
	mh.mu.RLock()
	defer mh.mu.RUnlock()

	result := make(map[string][]MetricPoint)
	cutoffTime := time.Now().Add(-duration)

	metrics, exists := mh.guestMetrics[guestID]
	if !exists {
		return result
	}

	result["cpu"] = readHistory(metrics.CPU, cutoffTime)
	result["memory"] = readHistory(metrics.Memory, cutoffTime)
	result["memoryused"] = readHistory(metrics.MemoryUsed, cutoffTime)
	result["disk"] = readHistory(metrics.Disk, cutoffTime)
	result["gpu"] = readHistory(metrics.GPU, cutoffTime)
	result["gpu_memory"] = readHistory(metrics.GPUMemory, cutoffTime)
	result["gpu_temperature"] = readHistory(metrics.GPUTemperature, cutoffTime)
	result["diskread"] = readHistory(metrics.DiskRead, cutoffTime)
	result["diskwrite"] = readHistory(metrics.DiskWrite, cutoffTime)
	result["netin"] = readHistory(metrics.NetworkIn, cutoffTime)
	result["netout"] = readHistory(metrics.NetworkOut, cutoffTime)
	result["temperature"] = readHistory(metrics.Temperature, cutoffTime)

	return result
}

var allGuestMetricTypes = [...]string{
	"cpu",
	"memory",
	"memoryused",
	"disk",
	"gpu",
	"gpu_memory",
	"gpu_temperature",
	"diskread",
	"diskwrite",
	"netin",
	"netout",
	"temperature",
}

// GetGuestMetricsFiltered returns only the requested guest metric series within duration.
func (mh *MetricsHistory) GetGuestMetricsFiltered(guestID string, metricTypes []string, duration time.Duration) map[string][]MetricPoint {
	if len(metricTypes) == 0 {
		return mh.GetAllGuestMetrics(guestID, duration)
	}
	if mh == nil {
		return map[string][]MetricPoint{}
	}

	mh.mu.RLock()
	defer mh.mu.RUnlock()

	metrics, exists := mh.guestMetrics[guestID]
	if !exists {
		return map[string][]MetricPoint{}
	}

	cutoffTime := time.Now().Add(-duration)
	result := make(map[string][]MetricPoint, len(metricTypes))
	for _, metricType := range metricTypes {
		result[metricType] = readHistory(guestMetricSeries(metrics, metricType), cutoffTime)
	}
	return result
}

// VisitGuestMetricsIfCovered invokes visit for each requested metric series inside
// one read lock. Every series is passed in the same reused buffer, so visit must
// convert the points it needs and must not keep the slice.
func (mh *MetricsHistory) VisitGuestMetricsIfCovered(
	guestID string,
	metricTypes []string,
	duration time.Duration,
	requireCoverage bool,
	visit func(metricType string, points []MetricPoint),
) bool {
	if mh == nil || visit == nil {
		return false
	}

	mh.mu.RLock()
	defer mh.mu.RUnlock()

	metrics := mh.guestMetrics[guestID]
	cutoffTime := time.Now().Add(-duration)
	if requireCoverage && (metrics == nil || guestMetricsCoverageSpan(metrics, metricTypes, cutoffTime) < chartCoverageRequiredSpan(duration)) {
		return false
	}
	if metrics == nil {
		return true
	}

	targetMetrics := metricTypes
	if len(targetMetrics) == 0 {
		targetMetrics = allGuestMetricTypes[:]
	}

	cutoff := historyNanos(cutoffTime)
	buffer := visitBuffers.Get().(*[]MetricPoint)
	defer visitBuffers.Put(buffer)
	for _, metricType := range targetMetrics {
		data := guestMetricSeries(metrics, metricType)
		*buffer = appendHistoryAfter(slices.Grow((*buffer)[:0], len(data)), data, cutoff)
		visit(metricType, *buffer)
	}
	return true
}

var visitBuffers = sync.Pool{New: func() any { return new([]MetricPoint) }}

// AddStorageMetric adds a metric value for storage
func (mh *MetricsHistory) AddStorageMetric(storageID string, metricType string, value float64, timestamp time.Time) {
	mh.mu.Lock()
	defer mh.mu.Unlock()

	// Initialize storage metrics if not exists
	if _, exists := mh.storageMetrics[storageID]; !exists {
		mh.storageMetrics[storageID] = &StorageMetrics{}
	}

	metrics := mh.storageMetrics[storageID]
	point := historyPoint{value: value, at: historyNanos(timestamp)}

	// Add metric based on type
	switch metricType {
	case "usage":
		metrics.Usage = mh.appendMetric(metrics.Usage, point)
	case "used":
		metrics.Used = mh.appendMetric(metrics.Used, point)
	case "total":
		metrics.Total = mh.appendMetric(metrics.Total, point)
	case "avail":
		metrics.Avail = mh.appendMetric(metrics.Avail, point)
	}
}

// GetAllStorageMetrics returns all metrics for storage within a duration
func (mh *MetricsHistory) GetAllStorageMetrics(storageID string, duration time.Duration) map[string][]MetricPoint {
	mh.mu.RLock()
	defer mh.mu.RUnlock()

	result := make(map[string][]MetricPoint)
	cutoffTime := time.Now().Add(-duration)

	metrics, exists := mh.storageMetrics[storageID]
	if !exists {
		return result
	}

	result["usage"] = readHistory(metrics.Usage, cutoffTime)
	result["used"] = readHistory(metrics.Used, cutoffTime)
	result["total"] = readHistory(metrics.Total, cutoffTime)
	result["avail"] = readHistory(metrics.Avail, cutoffTime)

	return result
}

// AddDiskMetric adds a metric value for a physical disk.
func (mh *MetricsHistory) AddDiskMetric(resourceID string, metricType string, value float64, timestamp time.Time) {
	mh.mu.Lock()
	defer mh.mu.Unlock()

	if _, exists := mh.diskMetrics[resourceID]; !exists {
		mh.diskMetrics[resourceID] = &DiskMetrics{}
	}

	metrics := mh.diskMetrics[resourceID]
	point := historyPoint{value: value, at: historyNanos(timestamp)}

	switch metricType {
	case "disk":
		metrics.Utilization = mh.appendMetric(metrics.Utilization, point)
	case "diskread":
		metrics.DiskRead = mh.appendMetric(metrics.DiskRead, point)
	case "diskwrite":
		metrics.DiskWrite = mh.appendMetric(metrics.DiskWrite, point)
	case "smart_temp":
		metrics.Temperature = mh.appendMetric(metrics.Temperature, point)
	}
}

// GetDiskMetrics returns historical metrics for a physical disk.
func (mh *MetricsHistory) GetDiskMetrics(resourceID string, metricType string, duration time.Duration) []MetricPoint {
	mh.mu.RLock()
	defer mh.mu.RUnlock()

	metrics, exists := mh.diskMetrics[resourceID]
	if !exists {
		return []MetricPoint{}
	}

	cutoffTime := time.Now().Add(-duration)

	switch metricType {
	case "disk":
		return readHistory(metrics.Utilization, cutoffTime)
	case "diskread":
		return readHistory(metrics.DiskRead, cutoffTime)
	case "diskwrite":
		return readHistory(metrics.DiskWrite, cutoffTime)
	case "smart_temp":
		return readHistory(metrics.Temperature, cutoffTime)
	default:
		return []MetricPoint{}
	}
}

// Cleanup removes old data points beyond retention time and deletes
// map entries for resources that have no remaining data points.
// This prevents unbounded memory growth when containers/VMs are deleted.
func (mh *MetricsHistory) Cleanup() {
	mh.mu.Lock()

	cutoff := historyNanos(time.Now().Add(-mh.retentionTime))
	var guestsRemoved, nodesRemoved, storageRemoved, disksRemoved int

	// Cleanup guest metrics and remove empty entries
	for key, metrics := range mh.guestMetrics {
		metrics.CPU = mh.cleanupMetrics(metrics.CPU, cutoff)
		metrics.Memory = mh.cleanupMetrics(metrics.Memory, cutoff)
		metrics.MemoryUsed = mh.cleanupMetrics(metrics.MemoryUsed, cutoff)
		metrics.Disk = mh.cleanupMetrics(metrics.Disk, cutoff)
		metrics.GPU = mh.cleanupMetrics(metrics.GPU, cutoff)
		metrics.GPUMemory = mh.cleanupMetrics(metrics.GPUMemory, cutoff)
		metrics.GPUTemperature = mh.cleanupMetrics(metrics.GPUTemperature, cutoff)
		metrics.DiskRead = mh.cleanupMetrics(metrics.DiskRead, cutoff)
		metrics.DiskWrite = mh.cleanupMetrics(metrics.DiskWrite, cutoff)
		metrics.NetworkIn = mh.cleanupMetrics(metrics.NetworkIn, cutoff)
		metrics.NetworkOut = mh.cleanupMetrics(metrics.NetworkOut, cutoff)
		metrics.Temperature = mh.cleanupMetrics(metrics.Temperature, cutoff)

		// If all slices are empty, remove the map entry entirely to free memory
		if len(metrics.CPU) == 0 && len(metrics.Memory) == 0 && len(metrics.MemoryUsed) == 0 && len(metrics.Disk) == 0 &&
			len(metrics.GPU) == 0 && len(metrics.GPUMemory) == 0 && len(metrics.GPUTemperature) == 0 &&
			len(metrics.DiskRead) == 0 && len(metrics.DiskWrite) == 0 &&
			len(metrics.NetworkIn) == 0 && len(metrics.NetworkOut) == 0 &&
			len(metrics.Temperature) == 0 {
			delete(mh.guestMetrics, key)
			guestsRemoved++
		}
	}

	// Cleanup node metrics and remove empty entries
	for key, metrics := range mh.nodeMetrics {
		metrics.CPU = mh.cleanupMetrics(metrics.CPU, cutoff)
		metrics.Memory = mh.cleanupMetrics(metrics.Memory, cutoff)
		metrics.MemoryUsed = mh.cleanupMetrics(metrics.MemoryUsed, cutoff)
		metrics.Disk = mh.cleanupMetrics(metrics.Disk, cutoff)
		metrics.NetworkIn = mh.cleanupMetrics(metrics.NetworkIn, cutoff)
		metrics.NetworkOut = mh.cleanupMetrics(metrics.NetworkOut, cutoff)
		metrics.Temperature = mh.cleanupMetrics(metrics.Temperature, cutoff)

		if len(metrics.CPU) == 0 && len(metrics.Memory) == 0 && len(metrics.MemoryUsed) == 0 && len(metrics.Disk) == 0 &&
			len(metrics.NetworkIn) == 0 && len(metrics.NetworkOut) == 0 &&
			len(metrics.Temperature) == 0 {
			delete(mh.nodeMetrics, key)
			nodesRemoved++
		}
	}

	// Cleanup storage metrics and remove empty entries
	for key, metrics := range mh.storageMetrics {
		metrics.Usage = mh.cleanupMetrics(metrics.Usage, cutoff)
		metrics.Used = mh.cleanupMetrics(metrics.Used, cutoff)
		metrics.Total = mh.cleanupMetrics(metrics.Total, cutoff)
		metrics.Avail = mh.cleanupMetrics(metrics.Avail, cutoff)

		if len(metrics.Usage) == 0 && len(metrics.Used) == 0 &&
			len(metrics.Total) == 0 && len(metrics.Avail) == 0 {
			delete(mh.storageMetrics, key)
			storageRemoved++
		}
	}

	// Cleanup physical disk metrics and remove empty entries
	for key, metrics := range mh.diskMetrics {
		metrics.Temperature = mh.cleanupMetrics(metrics.Temperature, cutoff)
		metrics.Utilization = mh.cleanupMetrics(metrics.Utilization, cutoff)
		metrics.DiskRead = mh.cleanupMetrics(metrics.DiskRead, cutoff)
		metrics.DiskWrite = mh.cleanupMetrics(metrics.DiskWrite, cutoff)

		if len(metrics.Temperature) == 0 && len(metrics.Utilization) == 0 &&
			len(metrics.DiskRead) == 0 && len(metrics.DiskWrite) == 0 {
			delete(mh.diskMetrics, key)
			disksRemoved++
		}
	}

	if guestsRemoved == 0 && nodesRemoved == 0 && storageRemoved == 0 && disksRemoved == 0 {
		mh.mu.Unlock()
		return
	}

	// Report counts from the completed sweep, without making chart readers
	// or poll writers wait for a slow diagnostic sink.
	guestsRemaining, nodesRemaining := len(mh.guestMetrics), len(mh.nodeMetrics)
	storageRemaining, disksRemaining := len(mh.storageMetrics), len(mh.diskMetrics)
	mh.mu.Unlock()
	log.Debug().
		Int("guestsRemoved", guestsRemoved).
		Int("nodesRemoved", nodesRemoved).
		Int("storageRemoved", storageRemoved).
		Int("disksRemoved", disksRemoved).
		Int("guestsRemaining", guestsRemaining).
		Int("nodesRemaining", nodesRemaining).
		Int("storageRemaining", storageRemaining).
		Int("disksRemaining", disksRemaining).
		Msg("Cleaned up stale metrics history entries")
}

// cleanupMetrics removes points older than cutoff time.
// Returns nil (not empty slice) when all points are expired to release backing array memory.
func (mh *MetricsHistory) cleanupMetrics(metrics []historyPoint, cutoff int64) []historyPoint {
	for i, p := range metrics {
		if p.at > cutoff {
			if i > 0 {
				// Compact rather than re-slice so the backing array's true
				// size stays visible to the release check below.
				metrics = append(metrics[:0], metrics[i:]...)
			}
			return releaseTrimmedCapacity(metrics)
		}
	}
	// Return nil instead of metrics[:0] to release the backing array
	return nil
}
