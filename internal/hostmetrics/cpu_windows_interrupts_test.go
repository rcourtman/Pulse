package hostmetrics

import (
	"testing"

	gocpu "github.com/shirou/gopsutil/v4/cpu"
)

func TestCPUBusyTotalCountsWindowsInterruptsOnce(t *testing.T) {
	// 100 s of CPU time: 70 idle, 10 user and 20 kernel, 15 of it in interrupts.
	sample := gocpu.TimesStat{Idle: 70, User: 10, System: 20, Irq: 15}
	if total, busy := cpuBusyTotalOn("windows", sample); total != 100 || busy != 30 {
		t.Errorf("windows total=%v busy=%v, want 100 and 30", total, busy)
	}
	// Elsewhere interrupts are not part of the system time.
	if total, busy := cpuBusyTotalOn("linux", sample); total != 115 || busy != 45 {
		t.Errorf("linux total=%v busy=%v, want 115 and 45", total, busy)
	}
}
