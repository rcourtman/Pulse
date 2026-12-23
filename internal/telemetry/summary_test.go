package telemetry

import (
	"encoding/json"
	"strings"
	"testing"
)

// Schema v27 sends how many browser sessions opened Summary. An install that
// never opened it still reports zero, so the receiver can tell "not used" from
// "sender too old to say".
func TestPingCarriesSummaryOpens(t *testing.T) {
	if TelemetrySchemaVersion < 27 {
		t.Fatalf("TelemetrySchemaVersion = %d, want at least 27", TelemetrySchemaVersion)
	}
	for want, snapshot := range map[string]Snapshot{
		`"summary_open_sessions_30d":4`: {SummaryOpenSessions30d: 4},
		`"summary_open_sessions_30d":0`: {},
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
