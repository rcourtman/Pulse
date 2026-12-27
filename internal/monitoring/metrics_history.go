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

// historyPoint is how MetricsHistory keeps a recent sample (see historySeries).
// A MetricPoint is twice the size and carries a time zone pointer, so every retained sample also has to be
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
	CPU            historySeries `json:"cpu"`
	Memory         historySeries `json:"memory"`
	MemoryUsed     historySeries `json:"memoryused"`
	Disk           historySeries `json:"disk"`
	GPU            historySeries `json:"gpu"`
	GPUMemory      historySeries `json:"gpu_memory"`
	GPUTemperature historySeries `json:"gpu_temperature"`
	DiskRead       historySeries `json:"diskread"`
	DiskWrite      historySeries `json:"diskwrite"`
	NetworkIn      historySeries `json:"netin"`
	NetworkOut     historySeries `json:"netout"`
	Temperature    historySeries `json:"temperature"`
}

// StorageMetrics holds historical metrics for a single storage
type StorageMetrics struct {
	Usage historySeries `json:"usage"`
	Used  historySeries `json:"used"`
	Total historySeries `json:"total"`
	Avail historySeries `json:"avail"`
}

// DiskMetrics holds historical metrics for a single physical disk.
type DiskMetrics struct {
	Temperature historySeries `json:"smart_temp"`
	Utilization historySeries `json:"disk"`
	DiskRead    historySeries `json:"diskread"`
	DiskWrite   historySeries `json:"diskwrite"`
}

// MetricsHistory maintains historical metrics for guests, nodes, storage, and disks.
type MetricsHistory struct {
	mu             sync.RWMutex
	guestMetrics   map[string]*GuestMetrics   // key: guestID
	nodeMetrics    map[string]*GuestMetrics   // key: nodeID
	storageMetrics map[string]*StorageMetrics // key: storageID
	diskMetrics    map[string]*DiskMetrics    // key: disk metrics resource ID
	seriesTimes    historyTimes               // guarded by mu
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
	lists := map[*historyTimeList]*historyTimeList{}
	for id, metrics := range mh.guestMetrics {
		cloned.guestMetrics[id] = cloneGuestMetrics(metrics, lists)
	}
	for id, metrics := range mh.nodeMetrics {
		cloned.nodeMetrics[id] = cloneGuestMetrics(metrics, lists)
	}
	for id, metrics := range mh.storageMetrics {
		if metrics == nil {
			cloned.storageMetrics[id] = nil
			continue
		}
		cloned.storageMetrics[id] = &StorageMetrics{
			Usage: metrics.Usage.clone(lists),
			Used:  metrics.Used.clone(lists),
			Total: metrics.Total.clone(lists),
			Avail: metrics.Avail.clone(lists),
		}
	}
	for id, metrics := range mh.diskMetrics {
		if metrics == nil {
			cloned.diskMetrics[id] = nil
			continue
		}
		cloned.diskMetrics[id] = &DiskMetrics{
			Temperature: metrics.Temperature.clone(lists),
			Utilization: metrics.Utilization.clone(lists),
			DiskRead:    metrics.DiskRead.clone(lists),
			DiskWrite:   metrics.DiskWrite.clone(lists),
		}
	}
	return cloned
}

func cloneGuestMetrics(metrics *GuestMetrics, lists map[*historyTimeList]*historyTimeList) *GuestMetrics {
	if metrics == nil {
		return nil
	}
	return &GuestMetrics{
		CPU:            metrics.CPU.clone(lists),
		Memory:         metrics.Memory.clone(lists),
		MemoryUsed:     metrics.MemoryUsed.clone(lists),
		Disk:           metrics.Disk.clone(lists),
		GPU:            metrics.GPU.clone(lists),
		GPUMemory:      metrics.GPUMemory.clone(lists),
		GPUTemperature: metrics.GPUTemperature.clone(lists),
		DiskRead:       metrics.DiskRead.clone(lists),
		DiskWrite:      metrics.DiskWrite.clone(lists),
		NetworkIn:      metrics.NetworkIn.clone(lists),
		NetworkOut:     metrics.NetworkOut.clone(lists),
		Temperature:    metrics.Temperature.clone(lists),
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
		mh.appendMetric(&metrics.CPU, point)
	case "memory":
		mh.appendMetric(&metrics.Memory, point)
	case "memoryused":
		mh.appendMetric(&metrics.MemoryUsed, point)
	case "disk":
		mh.appendMetric(&metrics.Disk, point)
	case "gpu":
		mh.appendMetric(&metrics.GPU, point)
	case "gpu_memory":
		mh.appendMetric(&metrics.GPUMemory, point)
	case "gpu_temperature":
		mh.appendMetric(&metrics.GPUTemperature, point)
	case "diskread":
		mh.appendMetric(&metrics.DiskRead, point)
	case "diskwrite":
		mh.appendMetric(&metrics.DiskWrite, point)
	case "netin":
		mh.appendMetric(&metrics.NetworkIn, point)
	case "netout":
		mh.appendMetric(&metrics.NetworkOut, point)
	case "temperature":
		mh.appendMetric(&metrics.Temperature, point)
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
		mh.appendMetric(&metrics.CPU, point)
	case "memory":
		mh.appendMetric(&metrics.Memory, point)
	case "memoryused":
		mh.appendMetric(&metrics.MemoryUsed, point)
	case "disk":
		mh.appendMetric(&metrics.Disk, point)
	case "netin":
		mh.appendMetric(&metrics.NetworkIn, point)
	case "netout":
		mh.appendMetric(&metrics.NetworkOut, point)
	case "temperature":
		mh.appendMetric(&metrics.Temperature, point)
	}
}

const maxHistoryMetricMagnitude = 1e30

// appendMetric appends a metric point and maintains max data points and retention
func (mh *MetricsHistory) appendMetric(series *historySeries, point historyPoint) {
	if math.IsNaN(point.value) || math.IsInf(point.value, 0) || math.Abs(point.value) > maxHistoryMetricMagnitude {
		return
	}
	// add keeps a single canonical value per timestamp so chart consumers
	// never have to guess which duplicate tail point to render.
	series.add(point, &mh.seriesTimes)
	mh.trimSeries(series)
}

// trimSeries applies the retention time, then the point limit. Retention removes
// the expired prefix, not late samples behind a retained point.
func (mh *MetricsHistory) trimSeries(series *historySeries) {
	series.dropExpired(time.Now().UnixNano() - int64(mh.retentionTime))
	if over := series.len() - mh.maxDataPoints; over > 0 {
		series.dropOldest(over, &mh.seriesTimes)
	}
}

// appendMetricSeries applies the same retention, duplicate-tail, and capacity
// rules as appendMetric while amortizing them across a historical backfill.
// Seed timestamps are ordered oldest-first, matching the live append contract.
func (mh *MetricsHistory) appendMetricSeries(series *historySeries, values []float64, timestamps []time.Time) {
	count := min(len(values), len(timestamps))
	if count == 0 {
		return
	}
	for i := range count {
		series.add(historyPoint{value: values[i], at: historyNanos(timestamps[i])}, &mh.seriesTimes)
	}
	mh.trimSeries(series)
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
		mh.appendMetricSeries(&metrics.CPU, values, timestamps)
	case "memory":
		mh.appendMetricSeries(&metrics.Memory, values, timestamps)
	case "memoryused":
		mh.appendMetricSeries(&metrics.MemoryUsed, values, timestamps)
	case "disk":
		mh.appendMetricSeries(&metrics.Disk, values, timestamps)
	case "gpu":
		mh.appendMetricSeries(&metrics.GPU, values, timestamps)
	case "gpu_memory":
		mh.appendMetricSeries(&metrics.GPUMemory, values, timestamps)
	case "gpu_temperature":
		mh.appendMetricSeries(&metrics.GPUTemperature, values, timestamps)
	case "diskread":
		mh.appendMetricSeries(&metrics.DiskRead, values, timestamps)
	case "diskwrite":
		mh.appendMetricSeries(&metrics.DiskWrite, values, timestamps)
	case "netin":
		mh.appendMetricSeries(&metrics.NetworkIn, values, timestamps)
	case "netout":
		mh.appendMetricSeries(&metrics.NetworkOut, values, timestamps)
	case "temperature":
		mh.appendMetricSeries(&metrics.Temperature, values, timestamps)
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
		mh.appendMetricSeries(&metrics.CPU, values, timestamps)
	case "memory":
		mh.appendMetricSeries(&metrics.Memory, values, timestamps)
	case "memoryused":
		mh.appendMetricSeries(&metrics.MemoryUsed, values, timestamps)
	case "disk":
		mh.appendMetricSeries(&metrics.Disk, values, timestamps)
	case "netin":
		mh.appendMetricSeries(&metrics.NetworkIn, values, timestamps)
	case "netout":
		mh.appendMetricSeries(&metrics.NetworkOut, values, timestamps)
	case "temperature":
		mh.appendMetricSeries(&metrics.Temperature, values, timestamps)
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
		mh.appendMetricSeries(&metrics.Usage, values, timestamps)
	case "used":
		mh.appendMetricSeries(&metrics.Used, values, timestamps)
	case "total":
		mh.appendMetricSeries(&metrics.Total, values, timestamps)
	case "avail":
		mh.appendMetricSeries(&metrics.Avail, values, timestamps)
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
		mh.appendMetricSeries(&metrics.Utilization, values, timestamps)
	case "diskread":
		mh.appendMetricSeries(&metrics.DiskRead, values, timestamps)
	case "diskwrite":
		mh.appendMetricSeries(&metrics.DiskWrite, values, timestamps)
	case "smart_temp":
		mh.appendMetricSeries(&metrics.Temperature, values, timestamps)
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
	var data *historySeries

	switch metricType {
	case "cpu":
		data = &metrics.CPU
	case "memory":
		data = &metrics.Memory
	case "memoryused":
		data = &metrics.MemoryUsed
	case "disk":
		data = &metrics.Disk
	case "gpu":
		data = &metrics.GPU
	case "gpu_memory":
		data = &metrics.GPUMemory
	case "gpu_temperature":
		data = &metrics.GPUTemperature
	case "diskread":
		data = &metrics.DiskRead
	case "diskwrite":
		data = &metrics.DiskWrite
	case "netin":
		data = &metrics.NetworkIn
	case "netout":
		data = &metrics.NetworkOut
	case "temperature":
		data = &metrics.Temperature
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
	var data *historySeries

	switch metricType {
	case "cpu":
		data = &metrics.CPU
	case "memory":
		data = &metrics.Memory
	case "memoryused":
		data = &metrics.MemoryUsed
	case "disk":
		data = &metrics.Disk
	case "netin":
		data = &metrics.NetworkIn
	case "netout":
		data = &metrics.NetworkOut
	case "temperature":
		data = &metrics.Temperature
	default:
		return []MetricPoint{}
	}

	return readHistory(data, cutoffTime)
}

// readHistory returns only the points whose timestamp is after cutoffTime.
func readHistory(data *historySeries, cutoffTime time.Time) []MetricPoint {
	if len(data.recent) == 0 {
		return []MetricPoint{} // Not nil: empty series are [] in JSON, not null.
	}
	return readStoredHistory(data, cutoffTime)
}

// readStoredHistory is apart from readHistory to keep that small enough to
// inline, because many of the series a chart asks for are empty.
func readStoredHistory(data *historySeries, cutoffTime time.Time) []MetricPoint {
	from, to := afterCutoff(cutoffTime)
	return readHistoryRange(data, from, to)
}

// readHistoryWindow returns points whose timestamp lies within [start, end] inclusive.
func readHistoryWindow(data *historySeries, start, end time.Time) []MetricPoint {
	if end.Before(start) {
		return []MetricPoint{}
	}
	return readHistoryRange(data, historyNanos(start), historyNanos(end))
}

func readHistoryRange(data *historySeries, from, to int64) []MetricPoint {
	if data == nil {
		return []MetricPoint{}
	}
	return data.read(from, to)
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

	var data *historySeries
	switch metricType {
	case "cpu":
		data = &metrics.CPU
	case "memory":
		data = &metrics.Memory
	case "memoryused":
		data = &metrics.MemoryUsed
	case "disk":
		data = &metrics.Disk
	case "gpu":
		data = &metrics.GPU
	case "gpu_memory":
		data = &metrics.GPUMemory
	case "gpu_temperature":
		data = &metrics.GPUTemperature
	case "diskread":
		data = &metrics.DiskRead
	case "diskwrite":
		data = &metrics.DiskWrite
	case "netin":
		data = &metrics.NetworkIn
	case "netout":
		data = &metrics.NetworkOut
	case "temperature":
		data = &metrics.Temperature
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

	var data *historySeries
	switch metricType {
	case "cpu":
		data = &metrics.CPU
	case "memory":
		data = &metrics.Memory
	case "memoryused":
		data = &metrics.MemoryUsed
	case "disk":
		data = &metrics.Disk
	case "netin":
		data = &metrics.NetworkIn
	case "netout":
		data = &metrics.NetworkOut
	case "temperature":
		data = &metrics.Temperature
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

	result["cpu"] = readHistoryWindow(&metrics.CPU, start, end)
	result["memory"] = readHistoryWindow(&metrics.Memory, start, end)
	result["memoryused"] = readHistoryWindow(&metrics.MemoryUsed, start, end)
	result["disk"] = readHistoryWindow(&metrics.Disk, start, end)
	result["gpu"] = readHistoryWindow(&metrics.GPU, start, end)
	result["gpu_memory"] = readHistoryWindow(&metrics.GPUMemory, start, end)
	result["gpu_temperature"] = readHistoryWindow(&metrics.GPUTemperature, start, end)
	result["diskread"] = readHistoryWindow(&metrics.DiskRead, start, end)
	result["diskwrite"] = readHistoryWindow(&metrics.DiskWrite, start, end)
	result["netin"] = readHistoryWindow(&metrics.NetworkIn, start, end)
	result["netout"] = readHistoryWindow(&metrics.NetworkOut, start, end)
	result["temperature"] = readHistoryWindow(&metrics.Temperature, start, end)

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

	result["usage"] = readHistoryWindow(&metrics.Usage, start, end)
	result["used"] = readHistoryWindow(&metrics.Used, start, end)
	result["total"] = readHistoryWindow(&metrics.Total, start, end)
	result["avail"] = readHistoryWindow(&metrics.Avail, start, end)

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
		return readHistoryWindow(&metrics.Utilization, start, end)
	case "diskread":
		return readHistoryWindow(&metrics.DiskRead, start, end)
	case "diskwrite":
		return readHistoryWindow(&metrics.DiskWrite, start, end)
	case "smart_temp":
		return readHistoryWindow(&metrics.Temperature, start, end)
	default:
		return []MetricPoint{}
	}
}

func metricsSeriesCoverageSpanAfter(data *historySeries, cutoffTime time.Time) time.Duration {
	if data == nil {
		return 0
	}
	count := data.len()
	if count < 2 {
		return 0
	}

	cutoff := historyNanos(cutoffTime)
	first := sort.Search(count, func(i int) bool {
		return data.at(i) > cutoff
	})
	if first >= count-1 {
		return 0
	}

	oldest := data.at(first)
	newest := data.at(count - 1)
	if newest <= oldest {
		return 0
	}
	return time.Duration(newest - oldest)
}

func guestMetricSeries(metrics *GuestMetrics, metricType string) *historySeries {
	if metrics == nil {
		return nil
	}

	switch metricType {
	case "cpu":
		return &metrics.CPU
	case "memory":
		return &metrics.Memory
	case "memoryused":
		return &metrics.MemoryUsed
	case "disk":
		return &metrics.Disk
	case "gpu":
		return &metrics.GPU
	case "gpu_memory":
		return &metrics.GPUMemory
	case "gpu_temperature":
		return &metrics.GPUTemperature
	case "diskread":
		return &metrics.DiskRead
	case "diskwrite":
		return &metrics.DiskWrite
	case "netin":
		return &metrics.NetworkIn
	case "netout":
		return &metrics.NetworkOut
	case "temperature":
		return &metrics.Temperature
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

	result["cpu"] = readHistory(&metrics.CPU, cutoffTime)
	result["memory"] = readHistory(&metrics.Memory, cutoffTime)
	result["memoryused"] = readHistory(&metrics.MemoryUsed, cutoffTime)
	result["disk"] = readHistory(&metrics.Disk, cutoffTime)
	result["gpu"] = readHistory(&metrics.GPU, cutoffTime)
	result["gpu_memory"] = readHistory(&metrics.GPUMemory, cutoffTime)
	result["gpu_temperature"] = readHistory(&metrics.GPUTemperature, cutoffTime)
	result["diskread"] = readHistory(&metrics.DiskRead, cutoffTime)
	result["diskwrite"] = readHistory(&metrics.DiskWrite, cutoffTime)
	result["netin"] = readHistory(&metrics.NetworkIn, cutoffTime)
	result["netout"] = readHistory(&metrics.NetworkOut, cutoffTime)
	result["temperature"] = readHistory(&metrics.Temperature, cutoffTime)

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
		if series := guestMetricSeries(metrics, metricType); series != nil {
			result[metricType] = readHistory(series, cutoffTime)
		} else {
			result[metricType] = []MetricPoint{}
		}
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

	from, to := afterCutoff(cutoffTime)
	buffer := visitBuffers.Get().(*[]MetricPoint)
	defer visitBuffers.Put(buffer)
	for _, metricType := range targetMetrics {
		data := guestMetricSeries(metrics, metricType)
		*buffer = (*buffer)[:0]
		if data != nil {
			*buffer = data.appendWithin(slices.Grow(*buffer, data.len()), data.recentFrom(from), from, to)
		}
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
		mh.appendMetric(&metrics.Usage, point)
	case "used":
		mh.appendMetric(&metrics.Used, point)
	case "total":
		mh.appendMetric(&metrics.Total, point)
	case "avail":
		mh.appendMetric(&metrics.Avail, point)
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

	result["usage"] = readHistory(&metrics.Usage, cutoffTime)
	result["used"] = readHistory(&metrics.Used, cutoffTime)
	result["total"] = readHistory(&metrics.Total, cutoffTime)
	result["avail"] = readHistory(&metrics.Avail, cutoffTime)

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
		mh.appendMetric(&metrics.Utilization, point)
	case "diskread":
		mh.appendMetric(&metrics.DiskRead, point)
	case "diskwrite":
		mh.appendMetric(&metrics.DiskWrite, point)
	case "smart_temp":
		mh.appendMetric(&metrics.Temperature, point)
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
		return readHistory(&metrics.Utilization, cutoffTime)
	case "diskread":
		return readHistory(&metrics.DiskRead, cutoffTime)
	case "diskwrite":
		return readHistory(&metrics.DiskWrite, cutoffTime)
	case "smart_temp":
		return readHistory(&metrics.Temperature, cutoffTime)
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
		metrics.CPU.dropExpired(cutoff)
		metrics.Memory.dropExpired(cutoff)
		metrics.MemoryUsed.dropExpired(cutoff)
		metrics.Disk.dropExpired(cutoff)
		metrics.GPU.dropExpired(cutoff)
		metrics.GPUMemory.dropExpired(cutoff)
		metrics.GPUTemperature.dropExpired(cutoff)
		metrics.DiskRead.dropExpired(cutoff)
		metrics.DiskWrite.dropExpired(cutoff)
		metrics.NetworkIn.dropExpired(cutoff)
		metrics.NetworkOut.dropExpired(cutoff)
		metrics.Temperature.dropExpired(cutoff)

		// If all slices are empty, remove the map entry entirely to free memory
		if metrics.CPU.len() == 0 && metrics.Memory.len() == 0 && metrics.MemoryUsed.len() == 0 && metrics.Disk.len() == 0 &&
			metrics.GPU.len() == 0 && metrics.GPUMemory.len() == 0 && metrics.GPUTemperature.len() == 0 &&
			metrics.DiskRead.len() == 0 && metrics.DiskWrite.len() == 0 &&
			metrics.NetworkIn.len() == 0 && metrics.NetworkOut.len() == 0 &&
			metrics.Temperature.len() == 0 {
			delete(mh.guestMetrics, key)
			guestsRemoved++
		}
	}

	// Cleanup node metrics and remove empty entries
	for key, metrics := range mh.nodeMetrics {
		metrics.CPU.dropExpired(cutoff)
		metrics.Memory.dropExpired(cutoff)
		metrics.MemoryUsed.dropExpired(cutoff)
		metrics.Disk.dropExpired(cutoff)
		metrics.NetworkIn.dropExpired(cutoff)
		metrics.NetworkOut.dropExpired(cutoff)
		metrics.Temperature.dropExpired(cutoff)

		if metrics.CPU.len() == 0 && metrics.Memory.len() == 0 && metrics.MemoryUsed.len() == 0 && metrics.Disk.len() == 0 &&
			metrics.NetworkIn.len() == 0 && metrics.NetworkOut.len() == 0 &&
			metrics.Temperature.len() == 0 {
			delete(mh.nodeMetrics, key)
			nodesRemoved++
		}
	}

	// Cleanup storage metrics and remove empty entries
	for key, metrics := range mh.storageMetrics {
		metrics.Usage.dropExpired(cutoff)
		metrics.Used.dropExpired(cutoff)
		metrics.Total.dropExpired(cutoff)
		metrics.Avail.dropExpired(cutoff)

		if metrics.Usage.len() == 0 && metrics.Used.len() == 0 &&
			metrics.Total.len() == 0 && metrics.Avail.len() == 0 {
			delete(mh.storageMetrics, key)
			storageRemoved++
		}
	}

	// Cleanup physical disk metrics and remove empty entries
	for key, metrics := range mh.diskMetrics {
		metrics.Temperature.dropExpired(cutoff)
		metrics.Utilization.dropExpired(cutoff)
		metrics.DiskRead.dropExpired(cutoff)
		metrics.DiskWrite.dropExpired(cutoff)

		if metrics.Temperature.len() == 0 && metrics.Utilization.len() == 0 &&
			metrics.DiskRead.len() == 0 && metrics.DiskWrite.len() == 0 {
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
