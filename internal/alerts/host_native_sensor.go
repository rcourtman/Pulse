package alerts

import (
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/reducer"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	"github.com/rs/zerolog/log"
)

// hostNativeSensorMetric is the metric a native temperature sensor's
// threshold judges. It shares the temperature formatting, stability delay and
// quiet-hours category, while its resource ID keeps it apart from the node
// CPU temperature alert.
const hostNativeSensorMetric = "temperature"

func hostNativeSensorResourcePrefix(hostID string) string {
	return hostResourceID(hostID) + "/sensor:"
}

// HostNativeSensorResourceID is the alert resource ID of one native sensor:
// "agent:<host ID>/sensor:<lower-case hex of the sensor ID's UTF-8 bytes>".
// The sensor ID ("<chip>/<channel>") can differ from another only by case or
// punctuation, and host child IDs and metric names are lower-cased elsewhere,
// so the hex form is the collision-free key its threshold override and alert
// are stored under.
func HostNativeSensorResourceID(hostID, sensorID string) string {
	return hostNativeSensorResourcePrefix(hostID) + hex.EncodeToString([]byte(sensorID))
}

// isHostNativeSensorResourceID reports whether resourceID names one native
// sensor of a host agent.
func isHostNativeSensorResourceID(resourceID string) bool {
	_, child, ok := strings.Cut(stripHostResourcePrefix(resourceID), "/")
	return ok && strings.HasPrefix(child, "sensor:")
}

// hostOwnLimitMetrics lists the metrics of a host child that alert only on the
// child's own threshold override: a native sensor's temperature, or a GPU's
// temperature, utilization and memory. It is nil for any other resource.
func hostOwnLimitMetrics(resourceID string) []string {
	switch {
	case isHostNativeSensorResourceID(resourceID):
		return []string{hostNativeSensorMetric}
	case isHostGPUResourceID(resourceID):
		return []string{"temperature", hostGPUUtilizationMetric, "memory"}
	default:
		return nil
	}
}

// hostOwnLimitThresholdNoLock is the threshold one metric of a native sensor
// or GPU is judged by: its own override's, and nothing else. Neither has a
// default and neither inherits a host, linked-node or CPU temperature
// threshold, so a missing, disabled or zero override means it raises nothing.
// The result is an owned copy. Callers must hold m.mu.
func (m *Manager) hostOwnLimitThresholdNoLock(resourceID, metric string) *HysteresisThreshold {
	override, ok := m.config.Overrides[resourceID]
	if !ok || override.Disabled {
		return nil
	}
	threshold := getThresholdForMetric(override, metric)
	if threshold == nil || threshold.Trigger <= 0 {
		return nil
	}
	return ensureHysteresisThreshold(cloneThreshold(threshold))
}

// hostOwnLimitTrackedResourcesNoLock lists the host's native sensor and GPU
// resources that hold evaluator state: an active alert, a pending reducer
// run, pending intent or a configured override. Cleanup walks this set, so
// removing an override still reaches the run it started. Callers must hold
// m.mu.
func (m *Manager) hostOwnLimitTrackedResourcesNoLock(hostID string) map[string]struct{} {
	sensorPrefix, gpuPrefix := hostNativeSensorResourcePrefix(hostID), hostGPUResourcePrefix(hostID)
	matches := func(resourceID string) bool {
		return strings.HasPrefix(resourceID, sensorPrefix) || strings.HasPrefix(resourceID, gpuPrefix)
	}
	resources := make(map[string]struct{})
	add := func(resourceID string) {
		if matches(resourceID) {
			resources[resourceID] = struct{}{}
		}
	}
	for resourceID := range m.config.Overrides {
		add(resourceID)
	}
	for _, alert := range m.activeAlerts {
		if alert != nil {
			add(alert.ResourceID)
		}
	}
	if m.core != nil {
		m.core.CollectPendingResourceIDs(resources, matches)
	}
	for _, pending := range m.intentPending {
		add(pending.ResourceID)
	}
	return resources
}

// hostOwnLimitContext is the host link identity a pending native sensor or GPU
// run was started under, so a configuration save can re-resolve the host's
// policy without another telemetry cache.
type hostOwnLimitContext struct {
	hostID, linkedNodeID, linkedVMID, linkedContainerID string
}

func (m *Manager) hostOwnLimitMetricPendingNoLock(resourceID, metric string) bool {
	if m.core != nil {
		if incident, ok := m.core.Incident(resourceID, canonicalMetricSpecID(resourceID, metric)); ok && incident.State == reducer.StatePending {
			return true
		}
	}
	_, pending := m.intentPending[canonicalMetricStateID(resourceID, metric)]
	return pending
}

// hostOwnLimitPendingNoLock reports whether any of the resource's metrics has
// a pending run.
func (m *Manager) hostOwnLimitPendingNoLock(resourceID string) bool {
	for _, metric := range hostOwnLimitMetrics(resourceID) {
		if m.hostOwnLimitMetricPendingNoLock(resourceID, metric) {
			return true
		}
	}
	return false
}

// rememberHostOwnLimitPending keeps the host link identity of a live pending
// run, and forgets it once the resource has none.
func (m *Manager) rememberHostOwnLimitPending(host models.Host, resourceID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.hostOwnLimitPendingNoLock(resourceID) {
		delete(m.hostOwnLimitPendingCtx, resourceID)
		return
	}
	if m.hostOwnLimitPendingCtx == nil {
		m.hostOwnLimitPendingCtx = make(map[string]hostOwnLimitContext)
	}
	m.hostOwnLimitPendingCtx[resourceID] = hostOwnLimitContext{host.ID, host.LinkedNodeID, host.LinkedVMID, host.LinkedContainerID}
}

func (m *Manager) interruptHostOwnLimitRunNoLock(resourceID, metric string) bool {
	changed := m.interruptMetricRunNoLock(resourceID, canonicalMetricSpecID(resourceID, metric), canonicalMetricStateID(resourceID, metric))
	if !m.hostOwnLimitPendingNoLock(resourceID) {
		delete(m.hostOwnLimitPendingCtx, resourceID)
	}
	return changed
}

// clearHostOwnLimitMetricNoLock resolves one metric's alert and drops its
// pending run. Callers must hold m.mu.
func (m *Manager) clearHostOwnLimitMetricNoLock(resourceID, metric string, clears *alertClearDiagnostics) bool {
	changed := m.interruptHostOwnLimitRunNoLock(resourceID, metric)
	for storageKey, alert := range m.activeAlerts {
		if alert != nil && alert.ResourceID == resourceID && alert.Type == metric && !isIndependentResourceAlert(alert) {
			clears.resolveNoLock(m, storageKey)
			changed = true
		}
	}
	return changed
}

// clearHostOwnLimitAlerts resolves every native sensor and GPU alert of a host
// and drops their pending runs: the host was removed, or its alerting was
// switched off, so no later reading will resolve them.
func (m *Manager) clearHostOwnLimitAlerts(hostID string) {
	if strings.TrimSpace(hostID) == "" {
		return
	}
	var clears alertClearDiagnostics
	m.mu.Lock()
	changed := false
	for resourceID := range m.hostOwnLimitTrackedResourcesNoLock(hostID) {
		for _, metric := range hostOwnLimitMetrics(resourceID) {
			changed = m.clearHostOwnLimitMetricNoLock(resourceID, metric, &clears) || changed
		}
	}
	m.mu.Unlock()
	if changed {
		m.saveActiveAlertsAsync("host sensor and GPU alerts cleared")
	}
	clears.emit()
}

// interruptHostOwnLimitRuns restarts timing for every native sensor and GPU of
// a host without resolving a firing alert: its readings stopped arriving.
func (m *Manager) interruptHostOwnLimitRuns(hostID string) {
	if strings.TrimSpace(hostID) == "" {
		return
	}
	m.mu.Lock()
	changed := false
	for resourceID := range m.hostOwnLimitTrackedResourcesNoLock(hostID) {
		for _, metric := range hostOwnLimitMetrics(resourceID) {
			changed = m.interruptHostOwnLimitRunNoLock(resourceID, metric) || changed
		}
	}
	m.mu.Unlock()
	if changed {
		m.saveActiveAlertsAsync("host sensor and GPU observation gap")
	}
}

// hostOwnLimitReading is what one report says about a native sensor or GPU.
type hostOwnLimitReading struct {
	label        string
	resourceType string
	// values holds the usable readings by metric. A metric the report gives no
	// usable reading for is absent.
	values   map[string]float64
	metadata map[string]interface{}
	// message replaces the standard metric sentence when set.
	message string
}

func hostNativeSensorReading(sensor models.HostNativeSensor) hostOwnLimitReading {
	reading := hostOwnLimitReading{
		label:        strings.TrimSpace(sensor.Label),
		resourceType: hostSensorAlertResourceType,
		metadata: map[string]interface{}{
			"sensorId":      sensor.ID,
			"sensorChip":    sensor.Chip,
			"sensorChannel": sensor.Channel,
			"sensorLabel":   sensor.Label,
		},
	}
	if reading.label == "" {
		reading.label = sensor.ID
	}
	if sensor.Status == agentshost.NativeSensorStatusOK && sensor.Value != nil {
		reading.values = map[string]float64{hostNativeSensorMetric: *sensor.Value}
		reading.message = fmt.Sprintf("%s temperature at %s", reading.label, formatMetricValue(*sensor.Value, "°C"))
	}
	return reading
}

// syncHostOwnLimitAlerts judges each native temperature sensor and GPU that
// has its own threshold override. A usable reading is evaluated on the
// canonical metric path. An invalid reading, a reading without a value, or a
// configured sensor or GPU missing from the report interrupts the run and
// holds any firing alert: the inventories carry no completeness state, so
// absence is not evidence that the hardware left. Removing or disabling the
// limit resolves the alert. CheckHost calls this only while the host's
// alerting is on.
func (m *Manager) syncHostOwnLimitAlerts(host models.Host, nodeName, instanceName string, baseMetadata map[string]interface{}) {
	var clears alertClearDiagnostics
	m.mu.Lock()
	tracked := m.hostOwnLimitTrackedResourcesNoLock(host.ID)
	thresholds := make(map[string]map[string]*HysteresisThreshold, len(tracked))
	changed := false
	for resourceID := range tracked {
		for _, metric := range hostOwnLimitMetrics(resourceID) {
			if threshold := m.hostOwnLimitThresholdNoLock(resourceID, metric); threshold != nil {
				if thresholds[resourceID] == nil {
					thresholds[resourceID] = make(map[string]*HysteresisThreshold)
				}
				thresholds[resourceID][metric] = threshold
				continue
			}
			changed = m.clearHostOwnLimitMetricNoLock(resourceID, metric, &clears) || changed
		}
	}
	m.mu.Unlock()
	if changed {
		m.saveActiveAlertsAsync("host sensor or GPU threshold removed")
	}
	clears.emit()
	if len(thresholds) == 0 {
		return
	}

	reported := make(map[string]hostOwnLimitReading, len(thresholds))
	for _, sensor := range host.Sensors.Native {
		if sensor.Kind != agentshost.NativeSensorKindTemperature || sensor.ID == "" {
			continue
		}
		resourceID := HostNativeSensorResourceID(host.ID, sensor.ID)
		if _, duplicate := reported[resourceID]; !duplicate && thresholds[resourceID] != nil {
			reported[resourceID] = hostNativeSensorReading(sensor)
		}
	}
	for _, gpu := range host.Sensors.GPU {
		if gpu.ID == "" {
			continue
		}
		resourceID := HostGPUResourceID(host.ID, gpu.ID)
		if _, duplicate := reported[resourceID]; !duplicate && thresholds[resourceID] != nil {
			reported[resourceID] = hostGPUReading(gpu, host.Sensors.GPU)
		}
	}

	resourceIDs := make([]string, 0, len(thresholds))
	for resourceID := range thresholds {
		resourceIDs = append(resourceIDs, resourceID)
	}
	sort.Strings(resourceIDs)
	for _, resourceID := range resourceIDs {
		reading := reported[resourceID]
		for _, metric := range hostOwnLimitMetrics(resourceID) {
			if threshold := thresholds[resourceID][metric]; threshold != nil {
				m.judgeHostOwnLimitMetric(host, nodeName, instanceName, baseMetadata, resourceID, metric, threshold, reading)
			}
		}
		m.rememberHostOwnLimitPending(host, resourceID)
	}
}

func (m *Manager) judgeHostOwnLimitMetric(host models.Host, nodeName, instanceName string, baseMetadata map[string]interface{}, resourceID, metric string, threshold *HysteresisThreshold, reading hostOwnLimitReading) {
	value, usable := reading.values[metric]
	if !usable {
		m.mu.Lock()
		interrupted := m.interruptHostOwnLimitRunNoLock(resourceID, metric)
		m.mu.Unlock()
		if interrupted {
			m.saveActiveAlertsAsync("host sensor or GPU observation gap")
		}
		return
	}

	resourceName := fmt.Sprintf("%s (%s)", hostDisplayName(host), reading.label)
	spec, err := buildCanonicalMetricSpec(resourceID, resourceName, unifiedresources.ResourceType(reading.resourceType), metric, threshold)
	if err != nil {
		log.Warn().
			Err(err).
			Str("resourceID", resourceID).
			Str("host", hostDisplayName(host)).
			Str("metric", metric).
			Msg("Skipping invalid canonical host sensor or GPU metric spec")
		m.mu.Lock()
		m.interruptHostOwnLimitRunNoLock(resourceID, metric)
		m.mu.Unlock()
		return
	}
	metadata := hostChildAlertMetadata(baseMetadata, reading.resourceType)
	for key, detail := range reading.metadata {
		metadata[key] = detail
	}
	metadata["metric"] = metric
	if metric == "temperature" {
		metadata["temperature"] = value
	}
	m.checkMetricWithCanonicalSpec(spec, resourceName, nodeName, instanceName, reading.resourceType, value, threshold, &metricOptions{Metadata: metadata, Message: reading.message})
}

// reevaluateHostOwnLimitPendingNoLock drops the pending evidence of every
// native sensor and GPU metric whose policy a configuration save switched off:
// its own threshold, the host's (or an inherited linked resource's) Disabled,
// all agents' alerting or global alerting. Disabling and re-enabling between
// reports therefore cannot reuse the earlier grace. A run restored without
// its host link identity is interrupted, since the save cannot be judged
// against it. A firing alert is re-judged by the config-save resolver instead.
// Callers must hold m.mu.
func (m *Manager) reevaluateHostOwnLimitPendingNoLock() bool {
	changed := false
	resources := make(map[string]struct{})
	if m.core != nil {
		m.core.CollectPendingResourceIDs(resources, func(resourceID string) bool { return hostOwnLimitMetrics(resourceID) != nil })
	}
	for _, pending := range m.intentPending {
		resources[pending.ResourceID] = struct{}{}
	}
	for resourceID := range m.hostOwnLimitPendingCtx {
		resources[resourceID] = struct{}{}
	}
	allDisabled, _ := m.alertPolicyTypeSwitchesNoLock("agent")
	for resourceID := range resources {
		if !m.hostOwnLimitPendingNoLock(resourceID) {
			delete(m.hostOwnLimitPendingCtx, resourceID)
			continue
		}
		ctx, known := m.hostOwnLimitPendingCtx[resourceID]
		hostOff := !known || !m.config.Enabled || allDisabled ||
			m.resolveHostThresholdsNoLock(ctx.hostID, ctx.linkedNodeID, ctx.linkedVMID, ctx.linkedContainerID).Disabled
		for _, metric := range hostOwnLimitMetrics(resourceID) {
			if hostOff || m.hostOwnLimitThresholdNoLock(resourceID, metric) == nil {
				changed = m.interruptHostOwnLimitRunNoLock(resourceID, metric) || changed
			}
		}
	}
	return changed
}
