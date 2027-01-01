package truenas

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// SCALE 23.10 to 24.10 answer the CPU graph with Netdata's own states. Their
// dashboard leaves both idle and iowait out of the usage.
func TestSCALE24DiskWaitIsNotCPUUsage(t *testing.T) {
	now := time.Now().Unix()
	client := scale24ReportingClient(t, fmt.Sprintf(`[{"name":"cpu","identifier":"cpu",
		"legend":["time","softirq","user","system","nice","iowait","idle"],
		"data":[[%d,1,6,3,0,30,60]],"start":%d,"end":%d,"aggregations":{"min":{},"mean":{},"max":{}}}]`, now-2, now-60, now))
	telemetry, err := client.GetSystemTelemetry(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if telemetry.CPUPercent != 10 {
		t.Fatalf("CPU = %v%%, want 10%%", telemetry.CPUPercent)
	}
}
