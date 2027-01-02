package hostmetrics

import (
	"context"
	"testing"

	gocpu "github.com/shirou/gopsutil/v4/cpu"
	godisk "github.com/shirou/gopsutil/v4/disk"
	goload "github.com/shirou/gopsutil/v4/load"
	gomem "github.com/shirou/gopsutil/v4/mem"
	gonet "github.com/shirou/gopsutil/v4/net"
)

func stubOtherSystem(t *testing.T) {
	t.Helper()
	origCounts, origTimes, origLoad, origMemory := cpuCounts, cpuTimes, loadAvg, virtualMemory
	origPartitions, origDiskIO, origInterfaces, origNetIO, origARC := diskPartitions, diskIOCounters, netInterfaces, netIOCounters, readZFSARCSize
	t.Cleanup(func() {
		cpuCounts, cpuTimes, loadAvg, virtualMemory = origCounts, origTimes, origLoad, origMemory
		diskPartitions, diskIOCounters, netInterfaces, netIOCounters, readZFSARCSize = origPartitions, origDiskIO, origInterfaces, origNetIO, origARC
	})
	cpuCounts = func(context.Context, bool) (int, error) { return 4, nil }
	busy := 0.0
	cpuTimes = func(context.Context, bool) ([]gocpu.TimesStat, error) {
		busy++
		return []gocpu.TimesStat{{User: busy, Idle: busy}}, nil
	}
	loadAvg = func(context.Context) (*goload.AvgStat, error) { return &goload.AvgStat{}, nil }
	virtualMemory = func(context.Context) (*gomem.VirtualMemoryStat, error) {
		return &gomem.VirtualMemoryStat{Total: 8 << 30, Available: 4 << 30, Free: 4 << 30, Used: 4 << 30, UsedPercent: 50}, nil
	}
	diskPartitions = func(context.Context, bool) ([]godisk.PartitionStat, error) { return nil, nil }
	diskIOCounters = func(context.Context, ...string) (map[string]godisk.IOCountersStat, error) { return nil, nil }
	netInterfaces = func(context.Context) (gonet.InterfaceStatList, error) { return nil, nil }
	netIOCounters = func(context.Context, bool) ([]gonet.IOCountersStat, error) { return nil, nil }
	readZFSARCSize = func() (uint64, error) { return 0, nil }
}

// gopsutil on Windows computes load in a goroutine that its first call starts
// and that call's context ends. A context that ends with one report leaves
// every later report with the first one's load.
func TestCollectKeepsTheWindowsLoadSamplerRunning(t *testing.T) {
	stubOtherSystem(t)
	var sampler context.Context
	loadAvg = func(ctx context.Context) (*goload.AvgStat, error) {
		if sampler == nil {
			sampler = ctx
		}
		return &goload.AvgStat{}, nil
	}
	report, cancel := context.WithCancel(context.Background())
	if _, err := new(Collector).Collect(report, nil); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := sampler.Err(); err != nil {
		t.Fatalf("the load sampler was stopped after one report: %v", err)
	}
}
