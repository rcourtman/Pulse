package truenas

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// CORE names the ARC column after its RRD file, cache_size-arc. CORE 13.3 has
// no other source for the ARC in Pulse, and its free memory leaves the ARC out.
func TestCOREARCIsNotCountedAsUsedMemory(t *testing.T) {
	const gib = int64(1) << 30
	end := time.Now().Unix() / 10 * 10
	responses := defaultAPIResponses()
	responses["/api/v2.0/system/info"] = apiResponse{body: fmt.Sprintf(`{"version":"TrueNAS-13.3-U1.2","hostname":"core","physmem":%d,"cores":8,"uptime_seconds":1000.5,"system_serial":"S1"}`, 32*gib)}
	responses["/api/v2.0/reporting/graphs"] = apiResponse{body: `[{"name":"memory","title":"Physical memory utilization","vertical_label":"Bytes","identifiers":null},{"name":"arcsize","title":"ARC Size","vertical_label":"Bytes","identifiers":null}]`}
	responses["/api/v2.0/reporting/get_data"] = apiResponse{body: fmt.Sprintf(`[
		{"name":"memory","identifier":null,"legend":["memory-active_value","memory-inactive_value","memory-wired_value","memory-laundry_value","memory-free_value"],
		 "data":[[%[1]d,%[1]d,%[2]d,0,%[3]d]],"start":%[4]d,"end":%[5]d,"step":10,"aggregations":{"min":[],"mean":[],"max":[]}},
		{"name":"arcsize","identifier":null,"legend":["cache_size-arc_value","cache_size-L2_value"],
		 "data":[[%[6]d,0]],"start":%[4]d,"end":%[5]d,"step":10,"aggregations":{"min":[],"mean":[],"max":[]}}]`,
		2*gib, 26*gib, 2*gib, end-10, end, 22*gib)}
	server := newMockServer(t, responses, nil)
	t.Cleanup(server.Close)
	client := mustClientForServer(t, server.URL, ClientConfig{APIKey: "api-key"})
	snapshot, err := client.FetchSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	records := truenasRecordsFromSnapshot(snapshot, "conn", nil)
	memory := records[0].Resource.Metrics.Memory
	if memory == nil || memory.Percent != 25 {
		t.Fatalf("memory = %+v, want 25%% used (8 of 32 GiB, without the 22 GiB ARC)", memory)
	}
}
