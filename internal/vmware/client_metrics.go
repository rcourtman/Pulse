package vmware

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

type perfCounterCatalog struct {
	idsByKey map[string]int
}

type perfCounterDefinition struct {
	logical string
	group   string
	name    string
	rollup  string
}

type viJSONPerfCounterInfo struct {
	Key        int                      `json:"key"`
	GroupInfo  viJSONElementDescription `json:"groupInfo"`
	NameInfo   viJSONElementDescription `json:"nameInfo"`
	RollupType string                   `json:"rollupType"`
}

type viJSONElementDescription struct {
	Key string `json:"key"`
}

type viJSONPerfProviderSummary struct {
	CurrentSupported bool `json:"currentSupported"`
	RefreshRate      int  `json:"refreshRate"`
}

type viJSONPerfMetricID struct {
	TypeName  string `json:"_typeName,omitempty"`
	CounterID int    `json:"counterId"`
	Instance  string `json:"instance"`
}

type viJSONPerfEntityMetric struct {
	Entity     viJSONReference          `json:"entity"`
	SampleInfo []viJSONPerfSampleInfo   `json:"sampleInfo"`
	Value      []viJSONPerfMetricSeries `json:"value"`
}

type viJSONPerfSampleInfo struct {
	Interval int `json:"interval"`
}

type viJSONPerfMetricSeries struct {
	ID    viJSONPerfMetricID `json:"id"`
	Value []int64            `json:"value"`
}

type perfMetricAccumulator struct {
	sum   float64
	count int
}

const (
	vmwarePerfLogicalCPUUsage        = "cpu_usage"
	vmwarePerfLogicalMemoryUsage     = "memory_usage"
	vmwarePerfLogicalHostMemoryTotal = "host_memory_total"
	vmwarePerfLogicalNetIn           = "net_in"
	vmwarePerfLogicalNetOut          = "net_out"
	vmwarePerfLogicalDiskRead        = "disk_read"
	vmwarePerfLogicalDiskWrite       = "disk_write"
	// sys.uptime.latest returns total seconds since last system startup
	// (VMX-process clock for VMs, kernel uptime for ESXi hosts). Stats
	// level 1, available on every interval.
	vmwarePerfLogicalSysUptime = "sys_uptime"
	// sys.osUptime.latest returns guest OS uptime via VMware Tools, in
	// seconds. VM-only and stats level 4, so it may be absent from the
	// historical rollups vCenter exposes by default; treat its presence
	// as preferred over sys.uptime, otherwise fall back.
	vmwarePerfLogicalGuestOSUptime = "guest_os_uptime"
)

var vmwareHostPerfCounters = []perfCounterDefinition{
	{logical: vmwarePerfLogicalCPUUsage, group: "cpu", name: "usage", rollup: "average"},
	{logical: vmwarePerfLogicalMemoryUsage, group: "mem", name: "usage", rollup: "average"},
	{logical: vmwarePerfLogicalHostMemoryTotal, group: "mem", name: "totalCapacity", rollup: "average"},
	{logical: vmwarePerfLogicalNetIn, group: "net", name: "bytesRx", rollup: "average"},
	{logical: vmwarePerfLogicalNetOut, group: "net", name: "bytesTx", rollup: "average"},
	{logical: vmwarePerfLogicalDiskRead, group: "disk", name: "read", rollup: "average"},
	{logical: vmwarePerfLogicalDiskWrite, group: "disk", name: "write", rollup: "average"},
	{logical: vmwarePerfLogicalSysUptime, group: "sys", name: "uptime", rollup: "latest"},
}

var vmwareVMPerfCounters = []perfCounterDefinition{
	{logical: vmwarePerfLogicalCPUUsage, group: "cpu", name: "usage", rollup: "average"},
	{logical: vmwarePerfLogicalMemoryUsage, group: "mem", name: "usage", rollup: "average"},
	{logical: vmwarePerfLogicalNetIn, group: "net", name: "bytesRx", rollup: "average"},
	{logical: vmwarePerfLogicalNetOut, group: "net", name: "bytesTx", rollup: "average"},
	{logical: vmwarePerfLogicalDiskRead, group: "disk", name: "read", rollup: "average"},
	{logical: vmwarePerfLogicalDiskWrite, group: "disk", name: "write", rollup: "average"},
	{logical: vmwarePerfLogicalSysUptime, group: "sys", name: "uptime", rollup: "latest"},
	{logical: vmwarePerfLogicalGuestOSUptime, group: "sys", name: "osUptime", rollup: "latest"},
}

func (c *Client) loadPerfCounterCatalog(ctx context.Context, release, sessionID, perfManagerMoID string) (perfCounterCatalog, error) {
	perfManagerMoID = strings.TrimSpace(perfManagerMoID)
	if perfManagerMoID == "" {
		return perfCounterCatalog{}, &ConnectionError{Category: "endpoint", Message: "VMware VI JSON API service-instance response did not include a performance manager reference"}
	}

	var counters []viJSONPerfCounterInfo
	path := fmt.Sprintf("/sdk/vim25/%s/PerformanceManager/%s/perfCounter", release, perfManagerMoID)
	if err := c.getVIJSONJSON(ctx, sessionID, path, "vmware performance counter catalog", &counters); err != nil {
		return perfCounterCatalog{}, err
	}

	catalog := perfCounterCatalog{idsByKey: make(map[string]int, len(counters))}
	for _, counter := range counters {
		if counter.Key <= 0 {
			continue
		}
		key := perfCounterCatalogKey(counter.GroupInfo.Key, counter.NameInfo.Key, counter.RollupType)
		if key == "" {
			continue
		}
		catalog.idsByKey[key] = counter.Key
	}
	return catalog, nil
}

const (
	// optionalReadTimeout bounds one request for the details of an object.
	// vCenter fetches some from the ESXi host or the guest, so a host that
	// stopped answering can hold them open until the whole poll has timed out.
	optionalReadTimeout = 5 * time.Second
	// Once this many of them have hung, the rest get shortOptionalReadTimeout so
	// that every VM of a dead host together still leaves time for the others.
	optionalReadStallLimit   = 3
	shortOptionalReadTimeout = 500 * time.Millisecond
)

// optionalReads bounds the detail requests of one collection. The inventory
// lists come before it: without those there is nothing to show.
type optionalReads struct {
	stalled atomic.Int32
}

type optionalReadsKey struct{}

// withOptionalReads makes every later request on this context optional.
func withOptionalReads(ctx context.Context) context.Context {
	return context.WithValue(ctx, optionalReadsKey{}, &optionalReads{})
}

func boundRead(ctx context.Context, label string, read func(context.Context) error) error {
	if reads, ok := ctx.Value(optionalReadsKey{}).(*optionalReads); ok {
		return reads.run(ctx, label, read)
	}
	return read(ctx)
}

// run bounds read. A read that hung while the collection still has time is
// reported as unavailable, which leaves that object's reading unknown instead
// of failing the whole collection.
func (o *optionalReads) run(ctx context.Context, label string, read func(context.Context) error) error {
	timeout := optionalReadTimeout
	if o.stalled.Load() >= optionalReadStallLimit {
		timeout = shortOptionalReadTimeout
	}
	readCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	err := read(readCtx)
	if err != nil && readCtx.Err() != nil && ctx.Err() == nil {
		o.stalled.Add(1)
		return &ConnectionError{Category: "unavailable", Message: fmt.Sprintf("VMware %s did not answer in time", label)}
	}
	return err
}

func (c *Client) collectHostPerformanceMetrics(
	ctx context.Context,
	release string,
	sessionID string,
	perfManagerMoID string,
	perfCounters perfCounterCatalog,
	host InventoryHost,
) (*InventoryMetrics, error) {
	return c.collectEntityPerformanceMetrics(
		ctx,
		release,
		sessionID,
		perfManagerMoID,
		perfCounters,
		"HostSystem",
		host.Host,
		vmwareHostPerfCounters,
		0,
	)
}

func (c *Client) collectVMPerformanceMetrics(
	ctx context.Context,
	release string,
	sessionID string,
	perfManagerMoID string,
	perfCounters perfCounterCatalog,
	vm InventoryVM,
) (*InventoryMetrics, error) {
	var configuredMemoryBytes int64
	if vm.MemorySizeMiB > 0 {
		configuredMemoryBytes = vm.MemorySizeMiB * 1024 * 1024
	}
	return c.collectEntityPerformanceMetrics(
		ctx,
		release,
		sessionID,
		perfManagerMoID,
		perfCounters,
		"VirtualMachine",
		vm.VM,
		vmwareVMPerfCounters,
		configuredMemoryBytes,
	)
}

func (c *Client) collectEntityPerformanceMetrics(
	ctx context.Context,
	release string,
	sessionID string,
	perfManagerMoID string,
	perfCounters perfCounterCatalog,
	entityType string,
	entityMoID string,
	definitions []perfCounterDefinition,
	fallbackMemoryTotalBytes int64,
) (*InventoryMetrics, error) {
	entityMoID = strings.TrimSpace(entityMoID)
	if entityMoID == "" {
		return nil, nil
	}

	summary, err := c.queryPerfProviderSummary(ctx, release, sessionID, perfManagerMoID, entityType, entityMoID)
	if err != nil {
		return nil, err
	}
	if !summary.CurrentSupported || summary.RefreshRate <= 0 {
		return nil, nil
	}

	available, err := c.queryAvailablePerfMetrics(ctx, release, sessionID, perfManagerMoID, entityType, entityMoID, summary.RefreshRate)
	if err != nil {
		return nil, err
	}

	selectedMetricIDs, defsByCounterID := perfMetricIDsForEntity(perfCounters, available, definitions)
	if len(selectedMetricIDs) == 0 {
		return nil, nil
	}

	result, err := c.queryPerfMetrics(ctx, release, sessionID, perfManagerMoID, entityType, entityMoID, summary.RefreshRate, selectedMetricIDs)
	if err != nil {
		return nil, err
	}

	metrics := inventoryMetricsFromPerf(result, defsByCounterID, fallbackMemoryTotalBytes)
	if !hasInventoryMetrics(metrics) {
		return nil, nil
	}
	return metrics, nil
}

func (c *Client) queryPerfProviderSummary(
	ctx context.Context,
	release string,
	sessionID string,
	perfManagerMoID string,
	entityType string,
	entityMoID string,
) (viJSONPerfProviderSummary, error) {
	var summary viJSONPerfProviderSummary
	path := fmt.Sprintf("/sdk/vim25/%s/PerformanceManager/%s/QueryPerfProviderSummary", release, perfManagerMoID)
	body := map[string]any{
		"entity": viJSONReference{
			TypeName: "ManagedObjectReference",
			Type:     strings.TrimSpace(entityType),
			Value:    strings.TrimSpace(entityMoID),
		},
	}
	if err := c.postVIJSONJSON(ctx, sessionID, path, "vmware performance provider summary", body, &summary); err != nil {
		return viJSONPerfProviderSummary{}, err
	}
	return summary, nil
}

func (c *Client) queryAvailablePerfMetrics(
	ctx context.Context,
	release string,
	sessionID string,
	perfManagerMoID string,
	entityType string,
	entityMoID string,
	intervalID int,
) ([]viJSONPerfMetricID, error) {
	path := fmt.Sprintf("/sdk/vim25/%s/PerformanceManager/%s/QueryAvailablePerfMetric", release, perfManagerMoID)
	body := map[string]any{
		"entity": viJSONReference{
			TypeName: "ManagedObjectReference",
			Type:     strings.TrimSpace(entityType),
			Value:    strings.TrimSpace(entityMoID),
		},
		"intervalId": intervalID,
	}
	var available []viJSONPerfMetricID
	if err := c.postVIJSONJSON(ctx, sessionID, path, "vmware available performance metrics", body, &available); err != nil {
		return nil, err
	}
	return available, nil
}

func (c *Client) queryPerfMetrics(
	ctx context.Context,
	release string,
	sessionID string,
	perfManagerMoID string,
	entityType string,
	entityMoID string,
	intervalID int,
	metricIDs []viJSONPerfMetricID,
) ([]viJSONPerfEntityMetric, error) {
	path := fmt.Sprintf("/sdk/vim25/%s/PerformanceManager/%s/QueryPerf", release, perfManagerMoID)
	metricRequests := make([]viJSONPerfMetricID, len(metricIDs))
	for i, metricID := range metricIDs {
		metricID.TypeName = "PerfMetricId"
		metricRequests[i] = metricID
	}
	body := map[string]any{
		"querySpec": []map[string]any{{
			"_typeName": "PerfQuerySpec",
			"entity": viJSONReference{
				TypeName: "ManagedObjectReference",
				Type:     strings.TrimSpace(entityType),
				Value:    strings.TrimSpace(entityMoID),
			},
			"intervalId": intervalID,
			"maxSample":  1,
			"metricId":   metricRequests,
		}},
	}
	var result []viJSONPerfEntityMetric
	if err := c.postVIJSONJSON(ctx, sessionID, path, "vmware performance metrics", body, &result); err != nil {
		return nil, err
	}
	return result, nil
}

func (c *Client) postVIJSONJSON(ctx context.Context, sessionID, path, label string, body any, target any) error {
	return boundRead(ctx, label, func(ctx context.Context) error {
		return c.postVIJSONJSONUnbounded(ctx, sessionID, path, label, body, target)
	})
}

func (c *Client) postVIJSONJSONUnbounded(ctx context.Context, sessionID, path, label string, body any, target any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("marshal %s request: %w", label, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL.String()+path, strings.NewReader(string(payload)))
	if err != nil {
		return fmt.Errorf("build %s request: %w", label, err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("vmware-api-session-id", sessionID)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return classifyTransportError(label, err)
	}
	defer resp.Body.Close()
	responseBody, readErr := io.ReadAll(io.LimitReader(resp.Body, inventoryResponseLimitByte))
	if readErr != nil {
		return fmt.Errorf("read %s response: %w", label, readErr)
	}
	switch resp.StatusCode {
	case http.StatusOK:
	default:
		return classifyReadStatusCodeWithBody(label, resp.StatusCode, responseBody)
	}
	return decodeVIJSONBody(responseBody, label, target)
}

func perfMetricIDsForEntity(
	catalog perfCounterCatalog,
	available []viJSONPerfMetricID,
	definitions []perfCounterDefinition,
) ([]viJSONPerfMetricID, map[int]string) {
	if len(definitions) == 0 || len(available) == 0 {
		return nil, nil
	}

	selected := make([]viJSONPerfMetricID, 0, len(definitions))
	defsByCounterID := make(map[int]string, len(definitions))
	for _, definition := range definitions {
		counterID, ok := catalog.idsByKey[perfCounterCatalogKey(definition.group, definition.name, definition.rollup)]
		if !ok {
			continue
		}
		instances := preferredPerfMetricInstances(available, counterID)
		if len(instances) == 0 {
			continue
		}
		defsByCounterID[counterID] = definition.logical
		selected = append(selected, instances...)
	}
	return selected, defsByCounterID
}

func preferredPerfMetricInstances(available []viJSONPerfMetricID, counterID int) []viJSONPerfMetricID {
	var instances []viJSONPerfMetricID
	for _, metric := range available {
		if metric.CounterID != counterID {
			continue
		}
		// The first aggregate supersedes all individual instances of this counter.
		if strings.TrimSpace(metric.Instance) == "" {
			return []viJSONPerfMetricID{metric}
		}
		instances = append(instances, metric)
	}
	return slices.Clip(instances)
}

func inventoryMetricsFromPerf(
	result []viJSONPerfEntityMetric,
	defsByCounterID map[int]string,
	fallbackMemoryTotalBytes int64,
) *InventoryMetrics {
	if len(result) == 0 || len(defsByCounterID) == 0 {
		return nil
	}

	accumulators := make(map[string]perfMetricAccumulator)
	for _, entityMetric := range result {
		for _, series := range entityMetric.Value {
			logical, ok := defsByCounterID[series.ID.CounterID]
			if !ok {
				continue
			}
			value, ok := latestPerfMetricValue(series.Value)
			if !ok {
				continue
			}
			accumulator := accumulators[logical]
			accumulator.sum += float64(value)
			accumulator.count++
			accumulators[logical] = accumulator
		}
	}

	metrics := &InventoryMetrics{}
	if accumulator, ok := accumulators[vmwarePerfLogicalCPUUsage]; ok && accumulator.count > 0 {
		cpuPercent := clampVMwarePercent(accumulator.sum / float64(accumulator.count) / 100.0)
		metrics.CPUPercent = float64Ptr(cpuPercent)
	}
	if accumulator, ok := accumulators[vmwarePerfLogicalMemoryUsage]; ok && accumulator.count > 0 {
		memoryPercent := clampVMwarePercent(accumulator.sum / float64(accumulator.count) / 100.0)
		metrics.MemoryPercent = float64Ptr(memoryPercent)
	}

	memoryTotalBytes := fallbackMemoryTotalBytes
	if accumulator, ok := accumulators[vmwarePerfLogicalHostMemoryTotal]; ok && accumulator.count > 0 {
		memoryTotalBytes = int64(math.Round(accumulator.sum)) * 1024 * 1024
	}
	if memoryTotalBytes > 0 && metrics.MemoryPercent != nil {
		metrics.MemoryTotalBytes = int64Ptr(memoryTotalBytes)
		memoryUsedBytes := int64(math.Round((float64(memoryTotalBytes) * *metrics.MemoryPercent) / 100.0))
		metrics.MemoryUsedBytes = int64Ptr(memoryUsedBytes)
	}

	if accumulator, ok := accumulators[vmwarePerfLogicalNetIn]; ok && accumulator.count > 0 {
		metrics.NetInBytesPerSecond = float64Ptr(accumulator.sum * 1024.0)
	}
	if accumulator, ok := accumulators[vmwarePerfLogicalNetOut]; ok && accumulator.count > 0 {
		metrics.NetOutBytesPerSecond = float64Ptr(accumulator.sum * 1024.0)
	}
	if accumulator, ok := accumulators[vmwarePerfLogicalDiskRead]; ok && accumulator.count > 0 {
		metrics.DiskReadBytesPerSecond = float64Ptr(accumulator.sum * 1024.0)
	}
	if accumulator, ok := accumulators[vmwarePerfLogicalDiskWrite]; ok && accumulator.count > 0 {
		metrics.DiskWriteBytesPerSecond = float64Ptr(accumulator.sum * 1024.0)
	}
	// Uptime: prefer guest OS uptime (VMware Tools) when present, otherwise
	// fall back to VMX-process / host uptime. Both counters are in seconds.
	// PerformanceManager sums across entity series, but uptime is a single
	// value per entity, so the average is the value itself.
	if accumulator, ok := accumulators[vmwarePerfLogicalGuestOSUptime]; ok && accumulator.count > 0 {
		metrics.UptimeSeconds = int64Ptr(int64(math.Round(accumulator.sum / float64(accumulator.count))))
	} else if accumulator, ok := accumulators[vmwarePerfLogicalSysUptime]; ok && accumulator.count > 0 {
		metrics.UptimeSeconds = int64Ptr(int64(math.Round(accumulator.sum / float64(accumulator.count))))
	}

	if !hasInventoryMetrics(metrics) {
		return nil
	}
	return metrics
}

func latestPerfMetricValue(values []int64) (int64, bool) {
	if len(values) == 0 {
		return 0, false
	}
	value := values[len(values)-1]
	if value < 0 {
		return 0, false
	}
	return value, true
}

func perfCounterCatalogKey(group, name, rollup string) string {
	group = strings.TrimSpace(strings.ToLower(group))
	name = strings.TrimSpace(strings.ToLower(name))
	rollup = strings.TrimSpace(strings.ToLower(rollup))
	if group == "" || name == "" || rollup == "" {
		return ""
	}
	return group + "." + name + "." + rollup
}

func clampVMwarePercent(value float64) float64 {
	if value < 0 {
		return 0
	}
	if value > 100 {
		return 100
	}
	return value
}

func hasInventoryMetrics(metrics *InventoryMetrics) bool {
	if metrics == nil {
		return false
	}
	return metrics.CPUPercent != nil ||
		metrics.MemoryPercent != nil ||
		metrics.MemoryUsedBytes != nil ||
		metrics.MemoryTotalBytes != nil ||
		metrics.NetInBytesPerSecond != nil ||
		metrics.NetOutBytesPerSecond != nil ||
		metrics.DiskReadBytesPerSecond != nil ||
		metrics.DiskWriteBytesPerSecond != nil ||
		metrics.UptimeSeconds != nil ||
		metrics.DiskTotalBytes != nil ||
		metrics.DiskUsedBytes != nil ||
		metrics.DiskPercent != nil
}

func float64Ptr(value float64) *float64 {
	return &value
}

func int64Ptr(value int64) *int64 {
	return &value
}
