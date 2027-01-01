package dockeragent

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

// The shape daemon/stats_windows.go fills: CPU time in 100 ns units with no
// system counter or online_cpus, memory as a private working set, and
// storage_stats in place of blkio_stats.
func TestWindowsContainerStats(t *testing.T) {
	t.Parallel()
	payload := func(read string, cpu100ns uint64) []byte {
		return []byte(fmt.Sprintf(`{"os_type":"windows","read":%q,"num_procs":4,
			"cpu_stats":{"cpu_usage":{"total_usage":%d,"usage_in_kernelmode":0,"usage_in_usermode":0},"throttling_data":{"periods":0,"throttled_periods":0,"throttled_time":0}},
			"memory_stats":{"commitbytes":300000000,"commitpeakbytes":400000000,"privateworkingset":200000000},
			"blkio_stats":{"io_service_bytes_recursive":null},
			"storage_stats":{"read_size_bytes":5000,"write_size_bytes":7000}}`, read, cpu100ns))
	}
	a := &Agent{logger: zerolog.Nop(), runtime: RuntimeDocker, cpuCount: 4, prevContainerCPU: make(map[string]cpuSample)}
	first, err := decodeContainerStatsPayload(payload("2026-12-25T12:00:00Z", 1_000_000_000))
	if err != nil {
		t.Fatal(err)
	}
	a.calculateContainerCPUPercent("windows-container", first, time.Time{})
	// Two of four cores busy for 30 s: 60 s of CPU time.
	second, err := decodeContainerStatsPayload(payload("2026-12-25T12:00:30Z", 1_600_000_000))
	if err != nil {
		t.Fatal(err)
	}
	if got := a.calculateContainerCPUPercent("windows-container", second, time.Time{}); math.Abs(got-200) > 0.01 {
		t.Errorf("CPU = %v%%, want 200%% (two cores)", got)
	}
	if usage, _, _ := calculateMemoryUsage(second); usage != 200000000 {
		t.Errorf("memory = %d, want the private working set", usage)
	}
	if io := summarizeBlockIO(second); io == nil || io.ReadBytes != 5000 || io.WriteBytes != 7000 {
		t.Errorf("block I/O = %+v", io)
	}
}
