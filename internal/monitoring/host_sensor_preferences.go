package monitoring

import (
	"slices"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	"github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
)

// hostSensorPreferences returns the names and history choices saved for a
// host's native sensors, or nil when it reports none.
func (m *Monitor) hostSensorPreferences(host models.Host) map[string]config.HostSensorPreference {
	if len(host.Sensors.Native) == 0 || m.hostMetadataStore == nil {
		return nil
	}
	meta := m.hostMetadataStore.Get(host.ID)
	if meta == nil {
		return nil
	}
	return meta.SensorPreferences
}

// hostWithSensorNames returns host with saved sensor names in place of the
// chip's labels, for alert text. Alert identity stays on the sensor ID.
func hostWithSensorNames(host models.Host, preferences map[string]config.HostSensorPreference) models.Host {
	if len(preferences) == 0 {
		return host
	}
	host.Sensors.Native = slices.Clone(host.Sensors.Native)
	for i := range host.Sensors.Native {
		if name := preferences[host.Sensors.Native[i].ID].Name; name != "" {
			host.Sensors.Native[i].Label = name
		}
	}
	return host
}

// HostSensorHistoryReadings returns the usable current readings of the sensors
// chosen for history, by metric type. An unavailable or invalid reading is left
// out, so the series has a gap instead of a made-up value.
func (m *Monitor) HostSensorHistoryReadings(host models.Host) map[string]float64 {
	return hostSensorHistoryReadings(host, m.hostSensorPreferences(host))
}

func hostSensorHistoryReadings(host models.Host, preferences map[string]config.HostSensorPreference) map[string]float64 {
	readings := make(map[string]float64)
	for _, sensor := range host.Sensors.Native {
		if len(readings) == config.MaxHostSensorHistory {
			break
		}
		if preferences[sensor.ID].History && sensor.Kind == agentshost.NativeSensorKindTemperature &&
			sensor.Status == agentshost.NativeSensorStatusOK && sensor.Value != nil {
			readings[metrics.SensorMetricType(sensor.ID)] = *sensor.Value
		}
	}
	return readings
}

// writeHostSensorMetrics stores one point for each sensor chosen for history.
// These series live only in the metrics store, under its ordinary retention.
func (m *Monitor) writeHostSensorMetrics(host models.Host, preferences map[string]config.HostSensorPreference, now time.Time) {
	for metricType, value := range hostSensorHistoryReadings(host, preferences) {
		m.metricsStore.Write("agent", host.ID, metricType, value, now)
	}
}
