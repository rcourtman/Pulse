package models

import (
	"reflect"
	"testing"
	"time"
)

// AppendHostIdentities must hand identity resolution the same records, in the
// same order, as the full copy it replaced.
func TestAppendHostIdentitiesMatchesGetHosts(t *testing.T) {
	seen := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	state := NewState()
	for _, name := range []string{"web", "db", "cache"} {
		state.UpsertHost(Host{
			ID: "id-" + name, Hostname: name, MachineID: "machine-" + name, TokenID: "token-" + name,
			ReportIP: "10.0.0.1", LastSeen: seen, IntervalSeconds: 30,
			NetworkInterfaces: []HostNetworkInterface{{Name: "eth0", MAC: "02:00:00:00:00:01"}},
			IdentityConflict:  &HostIdentityConflict{Hostnames: []string{name, "other"}},
			Sensors:           HostSensorSummary{TemperatureCelsius: map[string]float64{"cpu": 40}},
			RAID:              []HostRAIDArray{{Device: "md0"}},
		})
	}

	want := state.GetHosts()
	for i := range want {
		want[i] = Host{
			ID: want[i].ID, Hostname: want[i].Hostname, MachineID: want[i].MachineID, TokenID: want[i].TokenID,
			ReportIP: want[i].ReportIP, LastSeen: want[i].LastSeen, IntervalSeconds: want[i].IntervalSeconds,
			NetworkInterfaces: want[i].NetworkInterfaces, IdentityConflict: want[i].IdentityConflict,
		}
	}
	got := state.AppendHostIdentities(nil)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("identities = %+v, want %+v", got, want)
	}

	// Reusing the buffer must not leave an earlier record behind, and changing
	// a record must not reach the state.
	got[0].Hostname = "changed"
	state.RemoveHost("id-web")
	got = state.AppendHostIdentities(got[:0])
	if len(got) != 2 || got[0].Hostname != "cache" || got[1].Hostname != "db" {
		t.Fatalf("reused identities = %+v, want cache and db", got)
	}
}
