package metrics

import (
	"encoding/hex"
	"strings"
)

const sensorMetricTypePrefix = "sensor:"

// SensorMetricType is the metric type one native hardware sensor's history is
// stored under: "sensor:<lower-case hex of the sensor ID's UTF-8 bytes>". Sensor
// IDs ("<chip>/<channel>") can differ only by case or punctuation, so the hex
// form keeps their series apart, as it does for their alert thresholds.
func SensorMetricType(sensorID string) string {
	return sensorMetricTypePrefix + hex.EncodeToString([]byte(sensorID))
}

// SensorIDFromMetricType returns the sensor ID a SensorMetricType encodes.
func SensorIDFromMetricType(metricType string) (string, bool) {
	encoded, ok := strings.CutPrefix(metricType, sensorMetricTypePrefix)
	if !ok || encoded == "" {
		return "", false
	}
	id, err := hex.DecodeString(encoded)
	if err != nil {
		return "", false
	}
	return string(id), true
}
