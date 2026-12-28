package telemetry

import (
	"encoding/json"
	"strings"
	"testing"
)

// Schema v28 reports how many enabled push availability checks received a ping
// in the last 30 days. Zero is always serialized so the receiver can tell
// "no active push checks" from an older build.
func TestPingCarriesAvailabilityPushTargetsActive30d(t *testing.T) {
	if TelemetrySchemaVersion < 28 {
		t.Fatalf("TelemetrySchemaVersion = %d, want at least 28", TelemetrySchemaVersion)
	}
	for want, snapshot := range map[string]Snapshot{
		`"availability_push_targets_active_30d":3`: {AvailabilityPushTargetsActive30d: 3},
		`"availability_push_targets_active_30d":0`: {},
	} {
		encoded, err := json.Marshal(applySnapshot(Ping{InstallID: "test-id"}, func() Snapshot { return snapshot }))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(encoded), want) {
			t.Fatalf("ping JSON lacks %s: %s", want, encoded)
		}
	}
}
