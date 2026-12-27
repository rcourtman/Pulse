package reporting

import (
	"context"
	"testing"
)

// A Proxmox SSD at 100% used reports 0% life remaining: the worst reading, not
// a missing one. -1, and a 0 from a disk without endurance, are missing.
func TestReportCallsOutSpentDisks(t *testing.T) {
	for _, tc := range []struct {
		name string
		disk DiskInfo
		want bool
	}{
		{"spent nvme", DiskInfo{Device: "nvme0n1", Type: "nvme", Health: "PASSED", WearLevel: 0}, true},
		{"spent ssd", DiskInfo{Device: "sda", Type: "ssd", Health: "PASSED", WearLevel: 0}, true},
		{"nearly spent ssd", DiskInfo{Device: "sda", Type: "ssd", Health: "PASSED", WearLevel: 5}, true},
		{"ssd without a reading", DiskInfo{Device: "sda", Type: "ssd", Health: "PASSED", WearLevel: -1}, false},
		{"hdd", DiskInfo{Device: "sda", Type: "hdd", Health: "PASSED", WearLevel: 0}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := HeuristicNarrator{}.Narrate(context.Background(), NarrativeInput{
				MetricStats: map[string]MetricStats{"cpu": {Avg: 10, Max: 20}},
				Disks:       []DiskInfo{tc.disk},
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := sliceContainsSubstring(out.Recommendations, "Replace disk "+tc.disk.Device); got != tc.want {
				t.Errorf("replace recommendation = %v, want %v: %q", got, tc.want, out.Recommendations)
			}
			observed := false
			for _, o := range out.Observations {
				observed = observed || o.Severity == NarrativeSeverityCritical
			}
			if observed != tc.want {
				t.Errorf("critical observation = %v, want %v: %+v", observed, tc.want, out.Observations)
			}
			fleet := buildFleetNarrativeInput(&MultiReportData{Resources: []*ReportData{{ResourceID: "a", Disks: []DiskInfo{tc.disk}}}})
			if got := fleet.Resources[0].UnhealthyDisks == 1; got != tc.want {
				t.Errorf("counted as unhealthy = %v, want %v", got, tc.want)
			}
		})
	}
}
