package truenas

import (
	"context"
	"testing"
)

// SCALE 25.04 to 27 send 0 for each value Netdata does not hold, so the first
// events after a restart describe a machine with no RAM and an idle CPU.
func TestRealtimeEventWithoutNetdataValuesIsNotAReading(t *testing.T) {
	client := scaleAggregateTelemetryClient(t, []string{
		`{"zfs":{},"memory":{"arc_size":0,"arc_free_memory":0,"arc_available_memory":0,"physical_memory_total":0,"physical_memory_available":0},
		  "cpu":{"cpu":{"usage":0,"temp":null},"cpu0":{"usage":0,"temp":null}},
		  "disks":{"read_ops":0,"read_bytes":0,"write_ops":0,"write_bytes":0,"busy":0},"interfaces":{},"pools":{}}`,
		`{"zfs":{},"memory":{"arc_size":1073741824,"arc_free_memory":0,"arc_available_memory":0,"physical_memory_total":67374374912,"physical_memory_available":33687187456},
		  "cpu":{"cpu":{"usage":0,"temp":null},"cpu0":{"usage":0,"temp":null}},
		  "disks":{"read_ops":0,"read_bytes":0,"write_ops":0,"write_bytes":0,"busy":0},"interfaces":{},"pools":{}}`,
	})
	for poll, known := range []bool{false, true} {
		telemetry, err := client.GetSystemTelemetry(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		metrics := scaleAggregateResource(t, telemetry).Metrics
		if metrics == nil {
			t.Fatalf("poll %d: no metrics", poll)
		}
		if (metrics.Memory != nil) != known || (metrics.CPU != nil) != known {
			t.Fatalf("poll %d: memory %+v, cpu %+v; want known = %v", poll, metrics.Memory, metrics.CPU, known)
		}
	}
}
