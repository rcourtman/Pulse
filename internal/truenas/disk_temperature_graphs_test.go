package truenas

import (
	"context"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// diskTemperatureAppliance answers the reporting methods the way the TrueNAS
// SCALE 25.10 middleware does: one unknown graph name empties the whole answer.
type diskTemperatureAppliance struct {
	mu        sync.Mutex
	graphs    map[string]float64
	listError bool
	calls     []string
}

func (a *diskTemperatureAppliance) set(graphs map[string]float64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.graphs = graphs
}

func (a *diskTemperatureAppliance) takeCalls() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	calls := a.calls
	a.calls = nil
	return calls
}

func (a *diskTemperatureAppliance) client(t *testing.T) *Client {
	t.Helper()
	server := newMockServerWithRPC(t, defaultAPIResponses(), nil, func(t *testing.T, conn *websocket.Conn) {
		for {
			var request trueNASRPCRequest
			if conn.ReadJSON(&request) != nil {
				return
			}
			if request.Method == "auth.login_with_api_key" {
				writeRPCResult(t, conn, request.ID, true)
				continue
			}
			a.mu.Lock()
			a.calls = append(a.calls, request.Method)
			graphs, listError := a.graphs, a.listError
			a.mu.Unlock()

			switch request.Method {
			case "reporting.netdata_graphs":
				if listError {
					writeReportingRPCFailure(t, conn, request.ID, -32601, "ENOSYS", "fixture failure")
					continue
				}
				names := make([]string, 0, len(graphs))
				for name := range graphs {
					names = append(names, name)
				}
				writeRPCResult(t, conn, request.ID, []any{map[string]any{"name": "disktemp", "identifiers": names}})
			case "reporting.get_data", "reporting.netdata_get_data":
				params := request.Params.([]any)
				end := int64(params[1].(map[string]any)["end"].(float64))
				result := []any{}
				for _, raw := range params[0].([]any) {
					name := raw.(map[string]any)["identifier"].(string)
					value, ok := graphs[name]
					if !ok {
						result = []any{}
						break
					}
					result = append(result, map[string]any{
						"name": "disktemp", "identifier": name,
						"legend":       []string{"time", "temperature_value"},
						"data":         [][]any{{end - 120, value}, {end - 60, value}},
						"aggregations": map[string]any{"mean": map[string]any{"temperature_value": value}},
					})
				}
				writeRPCResult(t, conn, request.ID, result)
			default:
				t.Errorf("unexpected method %q", request.Method)
				return
			}
		}
	})
	t.Cleanup(server.Close)
	client := mustClientForServer(t, server.URL, ClientConfig{APIKey: "fixture-key"})
	t.Cleanup(client.Close)
	return client
}

func assertDiskTemperatures(t *testing.T, client *Client, disks []string, want map[string]int) {
	t.Helper()
	got, err := client.getDiskTemperaturesFromReporting(context.Background(), disks)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) || (len(want) > 0 && !reflect.DeepEqual(got, want)) {
		t.Fatalf("temperatures = %v, want %v", got, want)
	}
}

func assertCalls(t *testing.T, appliance *diskTemperatureAppliance, want ...string) {
	t.Helper()
	if got := appliance.takeCalls(); !slices.Equal(got, want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
}

const (
	sdaGraph = "sda | Type: HDD | Model: MODEL-A | Serial: SER-A"
	sdbGraph = "sdb | Type: HDD | Model: MODEL-B | Serial: SER-B"
)

func TestDiskTemperaturesUseTheGraphNamesTheApplianceLists(t *testing.T) {
	// sdc has no temperature graph. Asking for it would empty the answer.
	appliance := &diskTemperatureAppliance{graphs: map[string]float64{sdaGraph: 36, sdbGraph: 41}}
	client := appliance.client(t)
	disks := []string{"sda", "sdb", "sdc"}
	want := map[string]int{"sda": 36, "sdb": 41}

	assertDiskTemperatures(t, client, disks, want)
	assertCalls(t, appliance, "reporting.get_data", "reporting.netdata_graphs", "reporting.get_data")

	// Later polls go straight to the listed names.
	assertDiskTemperatures(t, client, disks, want)
	assertCalls(t, appliance, "reporting.get_data")

	history, err := client.GetDiskTemperatureHistory(context.Background(), []string{"sda", "sdb"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 || len(history["sda"]) != 2 || history["sda"][1].Value != 36 || history["sdb"][1].Value != 41 {
		t.Fatalf("history = %+v", history)
	}
	assertCalls(t, appliance, "reporting.get_data")
}

func TestDiskTemperaturesFollowASwappedDisk(t *testing.T) {
	appliance := &diskTemperatureAppliance{graphs: map[string]float64{sdaGraph: 36, sdbGraph: 41}}
	client := appliance.client(t)
	disks := []string{"sda", "sdb"}
	assertDiskTemperatures(t, client, disks, map[string]int{"sda": 36, "sdb": 41})
	appliance.takeCalls()

	appliance.set(map[string]float64{sdaGraph: 36, "sdb | Type: HDD | Model: MODEL-B | Serial: SER-NEW": 29})
	assertDiskTemperatures(t, client, disks, map[string]int{"sda": 36, "sdb": 29})
	assertCalls(t, appliance, "reporting.get_data", "reporting.netdata_graphs", "reporting.get_data")
}

func TestDiskTemperaturesFindADiskAddedLater(t *testing.T) {
	appliance := &diskTemperatureAppliance{graphs: map[string]float64{sdaGraph: 36}}
	client := appliance.client(t)
	disks := []string{"sda", "sdb"}
	assertDiskTemperatures(t, client, disks, map[string]int{"sda": 36})

	appliance.set(map[string]float64{sdaGraph: 36, sdbGraph: 41})
	client.diskTemperatureGraphs.listedAt = time.Now().Add(-diskTemperatureGraphListInterval)
	appliance.takeCalls()
	assertDiskTemperatures(t, client, disks, map[string]int{"sda": 36, "sdb": 41})
	assertCalls(t, appliance, "reporting.netdata_graphs", "reporting.get_data")
}

func TestDiskTemperaturesKeepWorkingWhenListingFails(t *testing.T) {
	appliance := &diskTemperatureAppliance{graphs: map[string]float64{sdaGraph: 36}}
	client := appliance.client(t)
	assertDiskTemperatures(t, client, []string{"sda"}, map[string]int{"sda": 36})

	appliance.mu.Lock()
	appliance.listError = true
	appliance.mu.Unlock()
	client.diskTemperatureGraphs.listedAt = time.Now().Add(-diskTemperatureGraphListInterval)
	assertDiskTemperatures(t, client, []string{"sda"}, map[string]int{"sda": 36})
}

func TestDisksWithoutTemperaturesAreNotListedOnEveryPoll(t *testing.T) {
	// A virtualised appliance has no disk temperature graphs at all.
	appliance := &diskTemperatureAppliance{}
	client := appliance.client(t)
	assertDiskTemperatures(t, client, []string{"sda"}, nil)
	assertCalls(t, appliance, "reporting.get_data", "reporting.netdata_graphs")
	assertDiskTemperatures(t, client, []string{"sda"}, nil)
	assertCalls(t, appliance, "reporting.get_data")
}

func TestDiskTemperaturesKeepBareGraphNames(t *testing.T) {
	// SCALE 24.10 and earlier name the graph after the device.
	appliance := &diskTemperatureAppliance{graphs: map[string]float64{"sda": 36}}
	client := appliance.client(t)
	assertDiskTemperatures(t, client, []string{"sda"}, map[string]int{"sda": 36})
	assertCalls(t, appliance, "reporting.get_data")
}

func TestDiskTemperaturesSkipDisksWithoutAReading(t *testing.T) {
	// A disk that reports nothing still has rows, and each starts with its time.
	for name, tc := range map[string]struct {
		reading any
		mean    func(end int64, value any) any
	}{
		"null":                    {nil, func(_ int64, value any) any { return map[string]any{"temperature_value": value} }},
		"zero":                    {0.0, func(_ int64, value any) any { return map[string]any{"temperature_value": value} }},
		"null mean beside a time": {nil, func(end int64, value any) any { return []any{end - 90, value} }},
	} {
		t.Run(name, func(t *testing.T) {
			server := newMockServerWithRPC(t, defaultAPIResponses(), nil, func(t *testing.T, conn *websocket.Conn) {
				for {
					var request trueNASRPCRequest
					if conn.ReadJSON(&request) != nil {
						return
					}
					switch request.Method {
					case "auth.login_with_api_key":
						writeRPCResult(t, conn, request.ID, true)
					case "reporting.netdata_graphs":
						writeRPCResult(t, conn, request.ID, []any{map[string]any{"name": "disktemp", "identifiers": []string{"sda", "sdb"}}})
					default:
						end := time.Now().Unix()
						graph := func(disk string, value any) map[string]any {
							return map[string]any{
								"name": "disktemp", "identifier": disk,
								"legend":       []string{"time", "temperature_value"},
								"data":         [][]any{{end - 120, value}, {end - 60, value}},
								"aggregations": map[string]any{"mean": tc.mean(end, value)},
							}
						}
						writeRPCResult(t, conn, request.ID, []any{graph("sda", tc.reading), graph("sdb", 36.0)})
					}
				}
			})
			t.Cleanup(server.Close)
			client := mustClientForServer(t, server.URL, ClientConfig{APIKey: "fixture-key"})
			t.Cleanup(client.Close)
			assertDiskTemperatures(t, client, []string{"sda", "sdb"}, map[string]int{"sdb": 36})
		})
	}
}
