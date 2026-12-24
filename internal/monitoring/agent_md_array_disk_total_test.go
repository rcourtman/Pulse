package monitoring

import (
	"slices"
	"testing"
	"time"

	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

// The kernel counts md I/O on the array and again on each member, and reports
// may name a member by partition. A RAID1 array splits reads between its
// members and repeats each write on both.
func TestHostDiskTotalsDoNotAddMDArrayToItsMembers(t *testing.T) {
	const read, write = counterClockReadPerSecond, counterClockWritePerSecond
	md := func(name string, members ...string) agentshost.RAIDArray {
		array := agentshost.RAIDArray{Device: "/dev/" + name, Level: "raid1", State: "clean"}
		for slot, member := range members {
			array.Devices = append(array.Devices, agentshost.RAIDDevice{Device: "/dev/" + member, State: "active sync", Slot: slot})
		}
		return array
	}
	for _, tc := range []struct {
		name                string
		disks               []string // md* counts read and write; a member half of read, all of write
		raid                []agentshost.RAIDArray
		vendor              string
		wantRead, wantWrite float64
	}{
		{"whole-disk members", []string{"md0", "sda", "sdb"}, []agentshost.RAIDArray{md("md0", "sda", "sdb")}, "", read, 2 * write},
		{"partition members", []string{"md0", "sda", "sdb"}, []agentshost.RAIDArray{md("md0", "sda1", "sdb1")}, "", read, 2 * write},
		{"nvme members", []string{"md127", "nvme0n1", "nvme1n1"}, []agentshost.RAIDArray{md("md127", "nvme0n1p3", "nvme1n1p3")}, "", read, 2 * write},
		{"array on arrays", []string{"md0", "md10", "sda", "sdb"}, []agentshost.RAIDArray{md("md0", "sda", "sdb"), md("md10", "md0")}, "", read, 2 * write},
		{"vendor system array", []string{"md0", "sda", "sdb"}, []agentshost.RAIDArray{md("md0", "sda1", "sdb1")}, "Synology DSM", read, 2 * write},
		{"one member excluded", []string{"md0", "sda"}, []agentshost.RAIDArray{md("md0", "sda", "sdb")}, "", read / 2, write},
		{"every member excluded", []string{"md0", "sdc"}, []agentshost.RAIDArray{md("md0", "sda", "sdb")}, "", read * 3 / 2, 2 * write},
		{"no RAID inventory", []string{"md0", "sda"}, nil, "", read * 3 / 2, 2 * write},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agent := newCounterClockAgent(time.Now().Add(-time.Hour))
			m := newCounterClockHostMonitor(t)
			for slot := range 2 {
				host := applyCounterClockHost(t, m, mdArrayReport(agent, slot, tc.disks, tc.raid, tc.vendor))
				if slot == 0 {
					continue
				}
				if tc.vendor != "" && len(host.RAID) != 0 {
					t.Fatalf("host.RAID = %+v, want the vendor system array filtered out", host.RAID)
				}
				wantTrueRate(t, "DiskReadRate", host.DiskReadRate, tc.wantRead)
				wantTrueRate(t, "DiskWriteRate", host.DiskWriteRate, tc.wantWrite)
				points := m.metricsHistory.GetDiskMetrics(host.ID+":"+tc.disks[0], "diskread", 24*time.Hour)
				if len(points) != 1 {
					t.Fatalf("%s history = %v, want its own point", tc.disks[0], points)
				}
				wantTrueRate(t, tc.disks[0]+" history", points[0].Value, read)
			}
		})
	}
}

// A failed mdstat read leaves one report without its arrays. The array's whole
// cumulative count must not enter the total as if it were one interval's I/O.
func TestHostDiskTotalsDoNotSpikeWhenRAIDInventoryIsLost(t *testing.T) {
	agent := newCounterClockAgent(time.Now().Add(-time.Hour))
	m := newCounterClockHostMonitor(t)
	raid := []agentshost.RAIDArray{{Device: "/dev/md0", Level: "raid1", Devices: []agentshost.RAIDDevice{{Device: "/dev/sda1"}, {Device: "/dev/sdb1"}}}}
	var hostID string
	for slot := range 5 {
		inventory := raid
		if slot == 2 {
			inventory = nil
		}
		host := applyCounterClockHost(t, m, mdArrayReport(agent, slot, []string{"md0", "sda", "sdb"}, inventory, ""))
		hostID = host.ID
		if slot > 0 {
			wantTrueRate(t, "NetInRate", host.NetInRate, counterClockNetInPerSecond)
		}
	}
	history := counterClockHistory(m, hostID)
	for series, want := range map[string]float64{
		"agent diskread":  counterClockReadPerSecond,
		"agent diskwrite": 2 * counterClockWritePerSecond,
	} {
		// Slot 0 has no interval and slot 2 no comparable total.
		if got := history[series]; !slices.Equal(got, []float64{want, want, want}) {
			t.Errorf("%s history = %.0f, want three points of %.0f", series, got, want)
		}
	}
}

func mdArrayReport(agent counterClockAgent, slot int, disks []string, raid []agentshost.RAIDArray, osName string) agentshost.Report {
	r := agent.hostReport("stream-a", uint64(slot+1), slot, agent.collectedAt(slot))
	r.Host.OSName = osName
	r.RAID = raid
	r.RAIDInventoryComplete = raid != nil
	r.DiskIO = nil
	for _, name := range disks {
		read := uint64(counterClockReadPerSecond)
		if name[:2] != "md" {
			read /= 2
		}
		r.DiskIO = append(r.DiskIO, agentshost.DiskIO{
			Device:     name,
			ReadBytes:  agent.counter(read, slot),
			WriteBytes: agent.counter(counterClockWritePerSecond, slot),
		})
	}
	return r
}
