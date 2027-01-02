package pulsecli

import (
	"os"
	"testing"
)

// Exports and imports here use real encryption at the test iteration count.
// internal/config pins the product's count.
func TestMain(m *testing.M) {
	if _, ok := os.LookupEnv("PULSE_TEST_EXPORT_PBKDF2_ITERATIONS"); !ok {
		_ = os.Setenv("PULSE_TEST_EXPORT_PBKDF2_ITERATIONS", "1000")
	}
	os.Exit(m.Run())
}
