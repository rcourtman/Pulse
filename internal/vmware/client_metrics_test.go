package vmware

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func perfSeries(id int, instance string, samples ...int64) viJSONPerfMetricSeries {
	return viJSONPerfMetricSeries{
		ID:    viJSONPerfMetricID{CounterID: id, Instance: instance},
		Value: samples,
	}
}

func TestHostPerfInstancesAndUnits(t *testing.T) {
	catalog := perfCounterCatalog{idsByKey: map[string]int{
		"cpu.usage.average": 11, "mem.usage.average": 12, "mem.totalcapacity.average": 13,
		"net.bytesrx.average": 14, "net.bytestx.average": 15,
		"disk.read.average": 16, "disk.write.average": 17,
		"sys.uptime.latest": 18, "sys.osuptime.latest": 19,
	}}
	available := []viJSONPerfMetricID{
		{CounterID: 11, Instance: "0"}, {CounterID: 11}, {CounterID: 11, Instance: "1"},
		{CounterID: 12}, {CounterID: 13},
		{CounterID: 14, Instance: "vmnic0"}, {CounterID: 14}, {CounterID: 14, Instance: "vmnic1"},
		{CounterID: 15, Instance: "vmnic0"}, {CounterID: 15, Instance: "vmnic1"},
		{CounterID: 16, Instance: "naa.1"}, {CounterID: 16, Instance: "naa.2"},
		{CounterID: 17, Instance: "naa.1"}, {CounterID: 18}, {CounterID: 19},
	}
	// Aggregate CPU and Rx must replace their devices. Tx and read only have devices.
	response := viJSONPerfEntityMetric{
		SampleInfo: []viJSONPerfSampleInfo{{Interval: 20}},
		Value: []viJSONPerfMetricSeries{
			perfSeries(11, "", 4250), perfSeries(12, "", 3750), perfSeries(13, "", 8192),
			perfSeries(14, "", 12), perfSeries(15, "vmnic0", 3), perfSeries(15, "vmnic1", 4),
			perfSeries(16, "naa.1", 2), perfSeries(16, "naa.2", 3),
			perfSeries(17, "naa.1", 0), perfSeries(18, "", 9000),
		},
	}
	selected, defs := perfMetricIDsForEntity(catalog, available, vmwareHostPerfCounters)
	checkPerfSelection(t, selected, response.Value)

	got := inventoryMetricsFromPerf([]viJSONPerfEntityMetric{response}, defs, 0)
	requirePerfMetrics(t, got, &InventoryMetrics{
		CPUPercent: float64Ptr(42.5), MemoryPercent: float64Ptr(37.5),
		MemoryTotalBytes: int64Ptr(8_589_934_592), MemoryUsedBytes: int64Ptr(3_221_225_472),
		NetInBytesPerSecond: float64Ptr(12_288), NetOutBytesPerSecond: float64Ptr(7_168),
		DiskReadBytesPerSecond: float64Ptr(5_120), DiskWriteBytesPerSecond: float64Ptr(0),
		UptimeSeconds: int64Ptr(9000),
	})
}

func TestVMPerfPartialPolls(t *testing.T) {
	catalog := perfCounterCatalog{idsByKey: map[string]int{
		"cpu.usage.average": 11, "mem.usage.average": 12, "net.bytesrx.average": 14,
		"sys.uptime.latest": 18, "sys.osuptime.latest": 19,
	}}
	vm := InventoryVM{VM: "vm-201", MemorySizeMiB: 4096}
	polls := []struct {
		name   string
		series []viJSONPerfMetricSeries
		want   *InventoryMetrics
	}{
		{
			name: "device mean, configured memory and guest uptime",
			series: []viJSONPerfMetricSeries{
				perfSeries(11, "0", 2000), perfSeries(11, "1", 6000),
				perfSeries(12, "", 5000), perfSeries(18, "", 9000), perfSeries(19, "", 3600),
			},
			want: &InventoryMetrics{
				CPUPercent: float64Ptr(40), MemoryPercent: float64Ptr(50),
				MemoryTotalBytes: int64Ptr(4_294_967_296), MemoryUsedBytes: int64Ptr(2_147_483_648),
				UptimeSeconds: int64Ptr(3600),
			},
		},
		{
			name: "new Rx, unavailable memory, fallback to VM uptime",
			series: []viJSONPerfMetricSeries{
				perfSeries(11, "", 2500), perfSeries(12, "", -1), perfSeries(14, "4000", 3),
				perfSeries(18, "", 9020), perfSeries(19, "", -1),
			},
			want: &InventoryMetrics{
				CPUPercent: float64Ptr(25), NetInBytesPerSecond: float64Ptr(3072),
				UptimeSeconds: int64Ptr(9020),
			},
		},
		{
			name: "missing Rx, zero CPU and freshly rebooted guest",
			series: []viJSONPerfMetricSeries{
				perfSeries(11, "", 0), perfSeries(14, "4000"), perfSeries(18, "", 9040), perfSeries(19, "", 0),
			},
			want: &InventoryMetrics{CPUPercent: float64Ptr(0), UptimeSeconds: int64Ptr(0)},
		},
		{
			name:   "no usable samples",
			series: []viJSONPerfMetricSeries{perfSeries(11, "", -1), perfSeries(12, "", -1)},
			want:   nil,
		},
		{
			name:   "memory recovers at zero without guest counter",
			series: []viJSONPerfMetricSeries{perfSeries(12, "", 0), perfSeries(18, "", 9080)},
			want: &InventoryMetrics{
				MemoryPercent: float64Ptr(0), MemoryTotalBytes: int64Ptr(4_294_967_296),
				MemoryUsedBytes: int64Ptr(0), UptimeSeconds: int64Ptr(9080),
			},
		},
	}

	// Use the same client and VM throughout. Serve only the current poll's counters.
	var current atomic.Int32
	const base = "/sdk/vim25/9.0.0.0/PerformanceManager/PerformanceManager/"
	mux := http.NewServeMux()
	mux.HandleFunc(base+"QueryPerfProviderSummary", func(w http.ResponseWriter, _ *http.Request) {
		writeVIJSONResponse(w, viJSONPerfProviderSummary{CurrentSupported: true, RefreshRate: 20})
	})
	mux.HandleFunc(base+"QueryAvailablePerfMetric", func(w http.ResponseWriter, _ *http.Request) {
		var ids []viJSONPerfMetricID
		for _, s := range polls[current.Load()].series {
			ids = append(ids, s.ID)
		}
		writeVIJSONResponse(w, ids)
	})
	mux.HandleFunc(base+"QueryPerf", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			QuerySpec []struct {
				MetricID []viJSONPerfMetricID `json:"metricId"`
			} `json:"querySpec"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.QuerySpec) != 1 {
			http.Error(w, "expected one performance query", http.StatusBadRequest)
			return
		}
		available := polls[current.Load()].series
		checkPerfSelection(t, request.QuerySpec[0].MetricID, available)
		// An advertised counter may be absent from the QueryPerf response.
		var series []viJSONPerfMetricSeries
		for _, s := range available {
			if s.Value != nil {
				series = append(series, s)
			}
		}
		writeVIJSONResponse(w, []viJSONPerfEntityMetric{{
			Entity:     viJSONReference{Type: "VirtualMachine", Value: vm.VM},
			SampleInfo: []viJSONPerfSampleInfo{{Interval: 20}},
			Value:      series,
		}})
	})
	client, closeServer := newVIJSONRequestClient(t, mux)
	defer closeServer()
	for i, poll := range polls {
		t.Run(poll.name, func(t *testing.T) {
			current.Store(int32(i))
			got, err := client.collectVMPerformanceMetrics(t.Context(), "9.0.0.0", "vi-session", "PerformanceManager", catalog, vm)
			if err != nil {
				t.Fatal(err)
			}
			requirePerfMetrics(t, got, poll.want)
		})
	}
}

func TestPerfLatestSampleAvailability(t *testing.T) {
	response := viJSONPerfEntityMetric{Value: []viJSONPerfMetricSeries{
		perfSeries(11, "0", 4000, -1), perfSeries(11, "1", 3000, 0),
		perfSeries(11, "2", 1000, 6000), perfSeries(11, "3"),
		perfSeries(14, "4000", 9, -1), perfSeries(99, "", 7000),
	}}
	got := inventoryMetricsFromPerf([]viJSONPerfEntityMetric{response}, map[int]string{
		11: vmwarePerfLogicalCPUUsage, 14: vmwarePerfLogicalNetIn,
	}, 0)
	// Only two CPUs have current samples. A negative tail must not resurrect older Rx.
	requirePerfMetrics(t, got, &InventoryMetrics{CPUPercent: float64Ptr(30)})
}

func requirePerfMetrics(t *testing.T, got, want *InventoryMetrics) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.Marshal(got)
		wantJSON, _ := json.Marshal(want)
		t.Fatalf("metrics = %s, want %s", gotJSON, wantJSON)
	}
}

func checkPerfSelection(t *testing.T, selected []viJSONPerfMetricID, series []viJSONPerfMetricSeries) {
	t.Helper()
	wantIDs := make(map[viJSONPerfMetricID]bool)
	for _, s := range series {
		wantIDs[s.ID] = true
	}
	for _, id := range selected {
		id.TypeName = "" // The wire format adds a PerfMetricId discriminator.
		if !wantIDs[id] {
			t.Errorf("unexpected or duplicate metric requested: %+v", id)
		}
		delete(wantIDs, id)
	}
	if len(wantIDs) != 0 {
		t.Errorf("missing metrics: %v", wantIDs)
	}
}

// A detail request that hangs, such as the performance read of a VM on a host
// that stopped answering, used to hold the poll open until it timed out, so
// nothing in that vCenter updated.
func TestCollectInventorySurvivesHungDetailReads(t *testing.T) {
	for name, path := range map[string]string{
		"performance":      "/sdk/vim25/9.0.0.0/PerformanceManager/PerformanceManager/QueryPerf",
		"guest filesystem": "/api/vcenter/vm/vm-201/guest/local-filesystem",
		"overall status":   "/sdk/vim25/9.0.0.0/VirtualMachine/vm-201/overallStatus",
		"alarms":           "/sdk/vim25/9.0.0.0/VirtualMachine/vm-201/triggeredAlarmState",
		"events":           "/sdk/vim25/9.0.0.0/EventManager/EventManager/QueryEvents",
		"runtime host":     "/sdk/vim25/9.0.0.0/VirtualMachine/vm-201/runtime",
		"clusters":         "/api/vcenter/cluster",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, client := newSessionTrackingVCenter(t, func(w http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path != path {
					return false
				}
				_, _ = io.Copy(io.Discard, r.Body)
				// Headers and half a body, then silence.
				_, _ = w.Write([]byte(`{"x":`))
				w.(http.Flusher).Flush()
				<-r.Context().Done()
				return true
			})
			client.httpClient.Timeout = 20 * time.Second
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			snapshot, err := client.CollectInventory(ctx)
			if err != nil {
				t.Fatalf("one hung read failed the whole poll: %v", err)
			}
			if len(snapshot.Hosts) != 1 || len(snapshot.VMs) != 1 || len(snapshot.Datastores) != 1 {
				t.Fatalf("inventory lost: %+v", snapshot)
			}
			vm := snapshot.VMs[0]
			if name == "performance" && vm.Metrics != nil && vm.Metrics.CPUPercent != nil {
				t.Fatal("CPU reading invented for a VM whose performance read hung")
			}
			if name == "guest filesystem" && (vm.Metrics == nil || vm.Metrics.CPUPercent == nil || vm.Metrics.DiskPercent != nil) {
				t.Fatalf("metrics = %+v, want CPU without disk", vm.Metrics)
			}
			if name != "performance" && (vm.Metrics == nil || vm.Metrics.CPUPercent == nil) {
				t.Fatal("CPU reading lost to another read that hung")
			}
			if alarmsRead := name != "alarms" && name != "overall status"; alarmsRead != (len(vm.TriggeredAlarms) == 1) {
				t.Fatalf("alarms = %+v", vm.TriggeredAlarms)
			}
			if (name == "runtime host") != (vm.RuntimeHostName == "") {
				t.Fatalf("readable VM details lost: %+v", vm)
			}
			var reported bool
			for _, issue := range snapshot.EnrichmentIssues {
				reported = reported || issue.Category == "unavailable" && strings.Contains(issue.Message, "did not answer in time")
			}
			if !reported {
				t.Fatalf("hung read not reported: %+v", snapshot.EnrichmentIssues)
			}
		})
	}
}

func TestOptionalReadsShortenAfterRepeatedStallsAndKeepPollDeadline(t *testing.T) {
	var live optionalReads
	live.stalled.Store(optionalReadStallLimit)
	hang := func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	started := time.Now()
	if err := live.run(context.Background(), "test read", hang); err == nil || time.Since(started) > optionalReadTimeout/2 {
		t.Fatalf("read was not shortened: %v after %v", err, time.Since(started))
	}
	// The poll's own deadline still fails the poll.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := live.run(ctx, "test read", hang); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("poll deadline reported as %v", err)
	}
}
