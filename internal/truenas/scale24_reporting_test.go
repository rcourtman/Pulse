package truenas

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func scale24ReportingClient(t *testing.T, graphs string) *Client {
	t.Helper()
	responses := defaultAPIResponses()
	responses["/api/v2.0/reporting/graphs"] = apiResponse{body: `[{"name":"cpu","identifiers":null},{"name":"cputemp","identifiers":null},{"name":"memory","identifiers":null},{"name":"arcsize","identifiers":null}]`}
	responses["/api/v2.0/reporting/get_data"] = apiResponse{body: graphs}
	server := newMockServer(t, responses, nil)
	t.Cleanup(server.Close)
	return mustClientForServer(t, server.URL, ClientConfig{APIKey: "api-key"})
}

// SCALE 23.10 to 24.10 answer a graph that has no device with the graph's own
// name as its identifier, not with null.
func TestSCALE24SystemGraphsAreRead(t *testing.T) {
	now := time.Now().Unix()
	envelope := fmt.Sprintf(`"start":%d,"end":%d,"aggregations":{"min":{},"mean":{},"max":{}}`, now-60, now)
	client := scale24ReportingClient(t, fmt.Sprintf(`[
		{"name":"cpu","identifier":"cpu","legend":["time","softirq","user","system","nice","iowait","idle"],"data":[[%[1]d,1,6,3,0,0,90]],%[2]s},
		{"name":"memory","identifier":"memory","legend":["time","free","used","cached","buffers"],"data":[[%[1]d,16384,8192,8192,0]],%[2]s},
		{"name":"arcsize","identifier":"arcsize","legend":["time","arc_size"],"data":[[%[1]d,4096]],%[2]s},
		{"name":"cputemp","identifier":"cputemp","legend":["time","0","1"],"data":[[%[1]d,41,43]],%[2]s}]`, now-2, envelope))

	telemetry, err := client.GetSystemTelemetry(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if telemetry.Telemetry == nil || !telemetry.Telemetry.CPU || telemetry.CPUPercent != 10 {
		t.Errorf("CPU = %v%% (%+v), want 10%%", telemetry.CPUPercent, telemetry.Telemetry)
	}
	if !telemetry.Telemetry.Memory || telemetry.MemoryAvailableBytes != 20<<30 || telemetry.ARCSizeBytes != 4<<30 {
		t.Errorf("available = %d, ARC = %d, want 20 GiB and 4 GiB", telemetry.MemoryAvailableBytes, telemetry.ARCSizeBytes)
	}
	if len(telemetry.TemperatureCelsius) != 2 {
		t.Errorf("CPU temperatures = %v, want 2", telemetry.TemperatureCelsius)
	}
}

// Netdata answers with null2zero, so a row without a sample has every CPU
// state at 0. That is not a machine with no idle time.
func TestSCALE24CPURowWithoutSamplesIsNotFullUsage(t *testing.T) {
	now := time.Now().Unix()
	client := scale24ReportingClient(t, fmt.Sprintf(`[{"name":"cpu","identifier":"cpu",
		"legend":["time","softirq","user","system","nice","iowait","idle"],
		"data":[[%d,1,6,3,0,0,90],[%d,0,0,0,0,0,0]],"start":%d,"end":%d,"aggregations":{"min":{},"mean":{},"max":{}}}]`, now-4, now-2, now-60, now))
	telemetry, err := client.GetSystemTelemetry(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	history, err := client.GetSystemMetricHistory(context.Background(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if telemetry.CPUPercent != 10 || len(history.CPUPercent) != 1 {
		t.Fatalf("CPU = %v%%, history = %+v, want 10%% and one point", telemetry.CPUPercent, history.CPUPercent)
	}
}
