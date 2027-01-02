package monitoring

import (
	"fmt"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

func fleetBenchReport(i, sequence int, at time.Time) agentshost.Report {
	report := agentshost.Report{
		Agent: agentshost.AgentInfo{ID: fmt.Sprintf("agent-%d", i), Version: "v6.12.0", IntervalSeconds: 30},
		Host: agentshost.HostInfo{
			ID: fmt.Sprintf("machine-%d", i), MachineID: fmt.Sprintf("machine-%d", i),
			Hostname: fmt.Sprintf("server-%d", i), Platform: "linux", OSName: "Debian", OSVersion: "13",
			KernelVersion: "6.12.0", Architecture: "amd64", CPUCount: 8,
			ReportIP: fmt.Sprintf("10.0.%d.%d", i/200, i%200+1), UptimeSeconds: int64(3600 + sequence*30),
			LoadAverage: []float64{0.5, 0.4, 0.3},
		},
		Metrics: agentshost.Metrics{
			CPUUsagePercent: float64((i + sequence) % 60),
			Memory:          agentshost.MemoryMetric{TotalBytes: 16 << 30, UsedBytes: 6 << 30, FreeBytes: 10 << 30, Usage: 37.5},
		},
		Sensors: agentshost.Sensors{TemperatureCelsius: map[string]float64{
			"cpu_package": 48, "cpu_core_0": 46, "cpu_core_1": 47, "cpu_core_2": 45, "cpu_core_3": 48,
		}},
		Tags:       []string{"lab"},
		Timestamp:  at,
		SequenceID: fmt.Sprintf("%d-%d", i, sequence),
	}
	for d := 0; d < 4; d++ {
		device := fmt.Sprintf("sd%c", 'a'+d)
		report.Disks = append(report.Disks, agentshost.Disk{
			Device: "/dev/" + device + "1", Mountpoint: fmt.Sprintf("/data%d", d), Type: "ext4",
			TotalBytes: 1 << 40, UsedBytes: 1 << 39, FreeBytes: 1 << 39, Usage: 50,
		})
		report.DiskIO = append(report.DiskIO, agentshost.DiskIO{
			Device: device, ReadBytes: uint64(sequence+1) << 20, WriteBytes: uint64(sequence+1) << 20,
		})
		report.Sensors.SMART = append(report.Sensors.SMART, agentshost.DiskSMART{
			Device: device, Model: "Lab Disk", Serial: fmt.Sprintf("SER-%d-%d", i, d), Type: "sata", Temperature: 35, Health: "PASSED",
		})
	}
	for n := 0; n < 3; n++ {
		report.Network = append(report.Network, agentshost.NetworkInterface{
			Name: fmt.Sprintf("eth%d", n), MAC: fmt.Sprintf("02:00:%02x:%02x:00:%02x", i/256, i%256, n),
			Addresses: []string{fmt.Sprintf("10.%d.%d.%d/24", n, i/200, i%200+1)},
			RXBytes:   uint64(sequence+1) << 20, TXBytes: uint64(sequence+1) << 20,
		})
	}
	return report
}

// Agents installed with Pulse's command authenticate with a token.
var fleetBenchToken = &config.APITokenRecord{ID: "fleet-token", Name: "fleet", Hash: "fleet-hash", CreatedAt: time.Unix(1, 0)}

func newFleetBenchMonitor(tb testing.TB, agents int) *Monitor {
	tb.Helper()
	m, err := New(&config.Config{DataPath: tb.TempDir()})
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(m.Stop)
	m.SetResourceStore(unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(unifiedresources.NewMemoryStore())))
	// Fold every report's refresh so each stage is measured on its own.
	m.agentReportRefreshWindow = time.Hour
	at := time.Now().UTC()
	for i := 0; i < agents; i++ {
		if _, accepted, err := m.ApplyHostReportWithStatus(fleetBenchReport(i, 0, at), fleetBenchToken); err != nil || !accepted {
			tb.Fatalf("agent %d: accepted=%v err=%v", i, accepted, err)
		}
	}
	m.refreshUnifiedResourceStoreAfterAgentStateChange()
	return m
}

// BenchmarkAgentFleetReportIngest times accepting one host agent's report in a
// fleet, with the estate-wide refresh that follows it folded away.
func BenchmarkAgentFleetReportIngest(b *testing.B) {
	for _, agents := range []int{50, 100, 200} {
		b.Run(fmt.Sprintf("agents-%d", agents), func(b *testing.B) {
			m := newFleetBenchMonitor(b, agents)
			at := time.Now().UTC()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				report := fleetBenchReport(i%agents, i+1, at.Add(time.Duration(i+1)*time.Millisecond))
				b.StartTimer()
				if _, _, err := m.ApplyHostReportWithStatus(report, fleetBenchToken); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
