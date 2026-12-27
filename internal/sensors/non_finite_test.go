package sensors

import (
	"math"
	"testing"
)

func TestStringTemperatureRejectsNonFiniteValues(t *testing.T) {
	for _, value := range []string{"nan", "inf", "-inf", "+Infinity"} {
		if parsed, ok := parseStringTemperature(value); ok {
			t.Fatalf("%q was accepted as %v", value, parsed)
		}
		if got := ExtractTempInput(map[string]interface{}{"temp1_input": value}); !math.IsNaN(got) {
			t.Fatalf("temp1_input %q = %v, want no reading", value, got)
		}
	}
}
