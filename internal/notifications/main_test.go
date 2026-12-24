package notifications

import (
	"os"
	"testing"
)

// Managers built without an explicit data directory open the queue database
// under PULSE_DATA_DIR. Give this package its own, so a run never shares that
// database with another package's tests or with an installed Pulse.
func TestMain(m *testing.M) {
	dataDir, err := os.MkdirTemp("", "pulse-notifications-test-*")
	if err != nil {
		panic(err)
	}
	if err := os.Setenv("PULSE_DATA_DIR", dataDir); err != nil {
		panic(err)
	}
	code := m.Run()
	_ = os.RemoveAll(dataDir)
	os.Exit(code)
}
