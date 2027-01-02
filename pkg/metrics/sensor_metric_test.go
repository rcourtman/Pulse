package metrics

import "testing"

func TestSensorMetricTypeRoundTrip(t *testing.T) {
	seen := make(map[string]string)
	for _, id := range []string{"applesmc-isa-0300/temp1", "APPLESMC-isa-0300/temp1", "nvme-pci-0100/temp1", "nvme-pci-0200/temp1", "r8169_0_300:00/temp1"} {
		metricType := SensorMetricType(id)
		if other, duplicate := seen[metricType]; duplicate {
			t.Fatalf("%q and %q share metric type %q", id, other, metricType)
		}
		seen[metricType] = id
		if got, ok := SensorIDFromMetricType(metricType); !ok || got != id {
			t.Fatalf("SensorIDFromMetricType(%q) = %q, %t, want %q", metricType, got, ok, id)
		}
	}
	for _, metricType := range []string{"", "temperature", "sensor:", "sensor:zz", "sensor:abc"} {
		if id, ok := SensorIDFromMetricType(metricType); ok {
			t.Errorf("SensorIDFromMetricType(%q) = %q, want no sensor", metricType, id)
		}
	}
}
