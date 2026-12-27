package monitoring

import "testing"

// ParseFloat accepts these words, and JSON cannot carry the result.
func TestRPiTemperatureRejectsNonFiniteValues(t *testing.T) {
	collector := &TemperatureCollector{}
	for _, output := range []string{"nan", "NaN", "inf", "-Infinity"} {
		if temperature, err := collector.parseRPiTemperature(output); err == nil {
			t.Fatalf("%q was accepted as %+v", output, temperature)
		}
	}
	if temperature, err := collector.parseRPiTemperature("42000"); err != nil || temperature.CPUPackage != 42 {
		t.Fatalf("42000 = %+v, %v", temperature, err)
	}
}
