package telemetry

import (
	"encoding/json"
	"strings"
	"testing"
)

// Schema v24 sends how many browser sessions opened the infrastructure map
// and how many saved it as an image, and how many of those hid names. Counts
// only: nothing the map draws.
func TestPingCarriesInfrastructureMapCounts(t *testing.T) {
	if TelemetrySchemaVersion < 24 {
		t.Fatalf("TelemetrySchemaVersion = %d, want at least 24", TelemetrySchemaVersion)
	}
	ping := applySnapshot(Ping{InstallID: "test-id"}, func() Snapshot {
		return Snapshot{
			InfrastructureMapOpenSessions30d:              9,
			InfrastructureMapExportSessions30d:            5,
			InfrastructureMapExportNamesHiddenSessions30d: 1,
		}
	})
	encoded, err := json.Marshal(ping)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		`"infrastructure_map_open_sessions_30d":9`,
		`"infrastructure_map_export_sessions_30d":5`,
		`"infrastructure_map_export_names_hidden_sessions_30d":1`,
	} {
		if !strings.Contains(string(encoded), key) {
			t.Fatalf("ping JSON lacks %s: %s", key, encoded)
		}
	}
}

// An install that never opened the map still reports the fields, as zeros, so
// the receiver can tell "not used" from "sender too old to say".
func TestPingReportsUnusedInfrastructureMapAsZero(t *testing.T) {
	encoded, err := json.Marshal(applySnapshot(Ping{InstallID: "test-id"}, func() Snapshot { return Snapshot{} }))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		`"infrastructure_map_open_sessions_30d":0`,
		`"infrastructure_map_export_sessions_30d":0`,
	} {
		if !strings.Contains(string(encoded), key) {
			t.Fatalf("ping JSON lacks %s: %s", key, encoded)
		}
	}
}

func TestPingCarriesInfrastructureMapTopologyReadDays(t *testing.T) {
	if TelemetrySchemaVersion < 26 {
		t.Fatalf("TelemetrySchemaVersion = %d, want at least 26", TelemetrySchemaVersion)
	}
	ping := applySnapshot(Ping{InstallID: "test-id"}, func() Snapshot {
		return Snapshot{
			InfrastructureMapTopologyTelemetryAvailable: true,
			InfrastructureMapTopologyReadDays30d:        7,
			InfrastructureMapTopologyCLIDays30d:         4,
			InfrastructureMapTopologyMCPDays30d:         3,
			InfrastructureMapTopologyAnonymizedDays30d:  5,
		}
	})
	encoded, err := json.Marshal(ping)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		`"infrastructure_map_topology_telemetry_available":true`,
		`"infrastructure_map_topology_read_days_30d":7`,
		`"infrastructure_map_topology_cli_days_30d":4`,
		`"infrastructure_map_topology_mcp_days_30d":3`,
		`"infrastructure_map_topology_anonymized_days_30d":5`,
	} {
		if !strings.Contains(string(encoded), key) {
			t.Fatalf("ping JSON lacks %s: %s", key, encoded)
		}
	}
}

func TestPingClampsInfrastructureMapTopologyReadDays(t *testing.T) {
	ping := applySnapshot(Ping{InstallID: "test-id"}, func() Snapshot {
		return Snapshot{
			InfrastructureMapTopologyTelemetryAvailable: true,
			InfrastructureMapTopologyReadDays30d:        45,
			InfrastructureMapTopologyCLIDays30d:         50,
			InfrastructureMapTopologyMCPDays30d:         -3,
			InfrastructureMapTopologyAnonymizedDays30d:  35,
		}
	})
	if !ping.InfrastructureMapTopologyTelemetryAvailable ||
		ping.InfrastructureMapTopologyReadDays30d != 30 ||
		ping.InfrastructureMapTopologyCLIDays30d != 30 ||
		ping.InfrastructureMapTopologyMCPDays30d != 0 ||
		ping.InfrastructureMapTopologyAnonymizedDays30d != 30 {
		t.Fatalf("unexpected clamped topology days: %+v", ping)
	}

	subClamped := applySnapshot(Ping{InstallID: "test-id"}, func() Snapshot {
		return Snapshot{
			InfrastructureMapTopologyTelemetryAvailable: true,
			InfrastructureMapTopologyReadDays30d:        2,
			InfrastructureMapTopologyCLIDays30d:         5,
			InfrastructureMapTopologyMCPDays30d:         4,
			InfrastructureMapTopologyAnonymizedDays30d:  6,
		}
	})
	if subClamped.InfrastructureMapTopologyReadDays30d != 2 ||
		subClamped.InfrastructureMapTopologyCLIDays30d != 2 ||
		subClamped.InfrastructureMapTopologyMCPDays30d != 2 ||
		subClamped.InfrastructureMapTopologyAnonymizedDays30d != 2 {
		t.Fatalf("subsets must cap at read days: %+v", subClamped)
	}

	unavail := applySnapshot(Ping{InstallID: "test-id"}, func() Snapshot {
		return Snapshot{
			InfrastructureMapTopologyTelemetryAvailable: false,
			InfrastructureMapTopologyReadDays30d:        7,
			InfrastructureMapTopologyCLIDays30d:         4,
			InfrastructureMapTopologyMCPDays30d:         3,
			InfrastructureMapTopologyAnonymizedDays30d:  5,
		}
	})
	if unavail.InfrastructureMapTopologyTelemetryAvailable ||
		unavail.InfrastructureMapTopologyReadDays30d != 0 ||
		unavail.InfrastructureMapTopologyCLIDays30d != 0 ||
		unavail.InfrastructureMapTopologyMCPDays30d != 0 ||
		unavail.InfrastructureMapTopologyAnonymizedDays30d != 0 {
		t.Fatalf("unavailable topology tally must zero all counts: %+v", unavail)
	}
}
