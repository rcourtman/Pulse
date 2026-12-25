package truenas

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"math"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// Five native result excerpts supplied in #2077 on 1 October 2026. Identifiers
// are anonymised and the SHORT EXCERPT windows made coherent. This is decoder
// evidence, not a complete time window, REST capture or appliance acceptance.
func core13ReportingFixture(t *testing.T) []trueNASReportingGetDataResponse {
	t.Helper()
	raw, err := os.ReadFile("testdata/core13_reporting.json")
	if err != nil {
		t.Fatal(err)
	}
	var replies []trueNASReportingGetDataResponse
	if err := json.Unmarshal(raw, &replies); err != nil {
		t.Fatal(err)
	}
	return replies
}

func assertCOREPoint(t *testing.T, points []TimeSeriesPoint, index int, timestamp int64, value float64) {
	t.Helper()
	if len(points) <= index || points[index].Timestamp.Unix() != timestamp || math.Abs(points[index].Value-value) > 0.000001 {
		t.Fatalf("point %d: %+v, want %d / %v", index, points, timestamp, value)
	}
}

// These five subtests also compile with the predecessor decoder and are the
// predetermined adverse controls; do not substitute compiler failure for them.
func TestCORE13NativeResultControls(t *testing.T) {
	replies := core13ReportingFixture(t)
	start := int64(1789000000)
	t.Run("CPU", func(t *testing.T) {
		history := parseSystemMetricHistory(replies[:1])
		if history == nil {
			t.Fatal("native CPU rows produced no history")
		}
		want := (0.033358538468 + 4.4805217137 + 7.8754519386 + 7.8754519386) / (100 + 0.033358538468 + 4.4805217137 + 7.8754519386 + 7.8754519386) * 100
		assertCOREPoint(t, history.CPUPercent, 0, start, want)
		if len(history.CPUPercent) != 1 {
			t.Fatal("all-zero state buckets became CPU measurements")
		}
	})
	t.Run("memory", func(t *testing.T) {
		history := parseSystemMetricHistory(replies[2:3])
		if history == nil {
			t.Fatal("native memory aliases produced no history")
		}
		assertCOREPoint(t, history.MemoryAvailableBytes, 0, start, 2178945024)
		if len(history.MemoryAvailableBytes) != 1 || len(history.MemoryUsedBytes) != 0 {
			t.Fatal("empty bucket or active pages became total usage")
		}
	})
	t.Run("disk", func(t *testing.T) {
		history := parseSystemMetricHistory(replies[3:4])
		if history == nil {
			t.Fatal("native disk rows produced no history")
		}
		assertCOREPoint(t, history.DiskReadRate, 0, start, 484.54070578)
		assertCOREPoint(t, history.DiskReadRate, 1, start+10, 0)
		assertCOREPoint(t, history.DiskWriteRate, 1, start+10, 1276361.9904)
		if len(history.DiskReadRate) != 2 {
			t.Fatal("null disk bucket became zero")
		}
	})
	t.Run("network", func(t *testing.T) {
		history := parseSystemMetricHistory(replies[4:5])
		if history == nil {
			t.Fatal("native network rows produced no history")
		}
		// CORE interface graphs are in bits per second.
		assertCOREPoint(t, history.NetInRate, 0, start, 9728.2270494/8)
		assertCOREPoint(t, history.NetOutRate, 0, start, 45551.708899/8)
		if len(history.NetInRate) != 1 {
			t.Fatal("null or overlap became RX")
		}
	})
	t.Run("temperature request", func(t *testing.T) {
		found := false
		for _, graph := range legacyRESTReportingGraphs() {
			found = found || graph["name"] == "cputemp"
		}
		if !found {
			t.Fatal("legacy graph set never requests CPU temperature")
		}
	})
}

func TestCORE13TemperatureUsesSamplesNotMeans(t *testing.T) {
	replies := core13ReportingFixture(t)[1:2]
	replies[0].Aggregations.Mean = []any{999., 999., 999., 999., 999., 999., 999., 999.}
	temperatures := parseSystemTemperatures(replies)
	if len(temperatures) != 8 || temperatures["cputemp2"] != 30.95 {
		t.Fatalf("temperature samples lost: %+v", temperatures)
	}
	history := parseSystemMetricHistory(replies)
	if history == nil {
		t.Fatal("temperature-only history lost")
	}
	system := systemInfoFromMetricHistory(history)
	if got := maxTrueNASSystemTemperature(*system); got == nil || *got != 30.95 {
		t.Fatalf("current temperature = %v", got)
	}
	points := systemTemperatureHistory(history.TemperatureCelsius)
	assertCOREPoint(t, points, 0, 1789000000, 30.95)
	replies[0].Data[0] = []any{nil, nil, nil, nil, nil, nil, nil, nil}
	if got := parseSystemTemperatures(replies); len(got) != 0 {
		t.Fatalf("all-null rows substituted a mean: %v", got)
	}
}

func TestCORE13TimingAndMissingValueBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		count      int
		last       int64
	}{
		{"external zero", `{"start":1789000000,"end":1789000020,"step":10,"legend":["usage"],"data":[[0],[null],[12]]}`, 2, 1789000020},
		{"missing step", `{"start":1789000000,"end":1789000020,"legend":["usage"],"data":[[42]]}`, 0, 0},
		{"zero step", `{"start":1789000000,"end":1789000020,"step":0,"legend":["usage"],"data":[[42]]}`, 0, 0},
		{"negative step", `{"start":1789000000,"end":1789000020,"step":-10,"legend":["usage"],"data":[[42]]}`, 0, 0},
		{"missing start", `{"end":1789000020,"step":10,"legend":["usage"],"data":[[42]]}`, 0, 0},
		{"reversed range", `{"start":1789000020,"end":1789000000,"step":10,"legend":["usage"],"data":[[42]]}`, 0, 0},
		{"past end", `{"start":1789000000,"end":1789000000,"step":10,"legend":["usage"],"data":[[42],[43]]}`, 1, 1789000000},
		{"overflow", `{"start":9223372036854775797,"end":9223372036854775807,"step":9223372036854775807,"legend":["usage"],"data":[[42],[43]]}`, 1, 9223372036854775797},
		{"timestamped", `{"legend":["usage"],"data":[[1789000000,0],[1789000010000,12]]}`, 2, 1789000010},
		{"object", `{"legend":["usage"],"data":[{"timestamp":"2026-09-10T01:46:40Z","usage":0}]}`, 1, 1789004800},
		{"short row", `{"legend":["rx","tx","overlap"],"data":[[1789000000,12]]}`, 0, 0},
		{"nonfinite", `{"start":1789000000,"end":1789000000,"step":10,"legend":["usage"],"data":[["NaN"],["+Inf"]]}`, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var response trueNASReportingGetDataResponse
			if err := json.Unmarshal([]byte(tc.body), &response); err != nil {
				t.Fatal(err)
			}
			response.Name = "cpu"
			history := parseSystemMetricHistory([]trueNASReportingGetDataResponse{response})
			var points []TimeSeriesPoint
			if history != nil {
				points = history.CPUPercent
			}
			if len(points) != tc.count || (tc.count > 0 && points[len(points)-1].Timestamp.Unix() != tc.last) {
				t.Fatalf("invalid timing/value handling: %+v", points)
			}
		})
	}
}

func TestCORE13CPUAndMemoryEmptyBuckets(t *testing.T) {
	for _, tc := range []struct {
		row   []any
		valid bool
		want  float64
	}{
		{[]any{0., 0., 0., 0., 100.}, true, 0}, {[]any{0., 0., 0., 0., 0.}, false, 0},
		{[]any{nil, 0., 0., 0., 100.}, false, 0}, {[]any{-1., 0., 0., 0., 100.}, false, 0},
		{[]any{10., 10., 10., 10., 160.}, true, 20},
	} {
		response := trueNASReportingGetDataResponse{Name: "cpu", Legend: coreCPUStates, Start: 1789000000, End: 1789000000, Step: 10, Data: []any{tc.row}}
		history := parseSystemMetricHistory([]trueNASReportingGetDataResponse{response})
		if (history != nil) != tc.valid {
			t.Fatalf("CPU row %v became %+v", tc.row, history)
		}
		if tc.valid {
			assertCOREPoint(t, history.CPUPercent, 0, response.Start, tc.want)
		}
	}
	for _, tc := range []struct {
		row   []any
		valid bool
	}{
		{[]any{0., 0., 0., 16., 0.}, true}, {[]any{0., 0., 0., 0., 0.}, false}, {[]any{1., 1., 1., nil, 0.}, false},
	} {
		response := trueNASReportingGetDataResponse{Name: "memory", Legend: coreMemoryClasses, Start: 1789000000, End: 1789000000, Step: 10, Data: []any{tc.row}}
		history := parseSystemMetricHistory([]trueNASReportingGetDataResponse{response})
		if (history != nil) != tc.valid {
			t.Fatalf("memory row %v became %+v", tc.row, history)
		}
		if tc.valid {
			assertCOREPoint(t, history.MemoryAvailableBytes, 0, response.Start, 0)
		}
	}
}

func TestCORE13MultipleDevicesAndFreshness(t *testing.T) {
	base := trueNASReportingGetDataResponse{Name: "interface", Identifier: "nic-a", Legend: []string{"rx", "tx", "overlap"}, Start: 1789000000, End: 1789000020, Step: 10, Data: []any{[]any{10., 20., 10.}, []any{0., 5., 0.}, []any{nil, nil, nil}}}
	second := base
	second.Identifier = "nic-b"
	second.Data = []any{[]any{100., 200., 100.}, []any{0., nil, 0.}, []any{4., 8., 4.}}
	for _, replies := range [][]trueNASReportingGetDataResponse{{base, second, base}, {second, base, base}} {
		history := parseSystemMetricHistory(replies)
		assertCOREPoint(t, history.NetInRate, 0, base.Start, 110.0/8)
		assertCOREPoint(t, history.NetInRate, 1, base.Start+10, 0)
		assertCOREPoint(t, history.NetOutRate, 0, base.Start, 220.0/8)
		if len(history.NetInRate) != 2 || len(history.NetOutRate) != 1 {
			t.Fatalf("missing device reading treated as zero: %+v", history)
		}
	}
	if got := parseSystemMetricHistory(liveReportingResponses([]trueNASReportingGetDataResponse{base}, base.End+31)); got != nil {
		t.Fatalf("stale sample became current: %+v", got)
	}
	fresh := parseSystemMetricHistory(liveReportingResponses([]trueNASReportingGetDataResponse{base}, base.End))
	assertCOREPoint(t, fresh.NetInRate, 1, base.Start+10, 0)
	if at := systemInfoFromMetricHistory(fresh).CollectedAt.Unix(); at != base.Start+10 {
		t.Fatalf("sample falsely stamped as current: %d", at)
	}
	if !reflect.DeepEqual(base.Data[0], []any{10., 20., 10.}) {
		t.Fatal("live filtering mutated native History")
	}
}

// A request-validating REST bridge models catalogue -> per-device requests ->
// reporting rows -> complete snapshot and canonical host/history. Only the five
// excerpts are native evidence; catalogue, ARC, HTTP and timing are controls.
type core13ReportingTransport struct {
	routes                         alertArgsTransport
	replies                        []trueNASReportingGetDataResponse
	requested                      []map[string]any
	catalogueCalls, reportingCalls int
}

func (s *core13ReportingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path == "/api/v2.0/reporting/graphs" {
		s.catalogueCalls++
		return (alertArgsTransport{r.URL.Path: {body: `[{"name":"disk","identifiers":["disk-a","disk-a",""]},{"name":"interface","identifiers":["nic-a"]}]`}}).RoundTrip(r)
	}
	if r.URL.Path != "/api/v2.0/reporting/get_data" {
		return s.routes.RoundTrip(r)
	}
	s.reportingCalls++
	var request struct {
		Graphs []map[string]any `json:"graphs"`
		Query  map[string]any   `json:"reporting_query"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return nil, fmt.Errorf("invalid CORE REST reporting envelope: %w", err)
	}
	if len(request.Graphs) == 0 || request.Query["aggregate"] != true {
		return nil, fmt.Errorf("missing graphs or reporting_query range")
	}
	s.requested = append(s.requested, request.Graphs...)
	var responses []trueNASReportingGetDataResponse
	for _, graph := range request.Graphs {
		name := readStringAny(graph, "name")
		identifier := readStringAny(graph, "identifier")
		if (name == "disk" && identifier != "disk-a") || (name == "interface" && identifier != "nic-a") || (name != "disk" && name != "interface" && graph["identifier"] != nil) {
			return (alertArgsTransport{r.URL.Path: {status: 422, body: `{"error":"native graph needs the correct device identifier"}`}}).RoundTrip(r)
		}
		for _, reply := range s.replies {
			if reply.Name != name {
				continue
			}
			reply.End = int64(request.Query["end"].(float64))
			reply.Start = reply.End - int64(len(reply.Data)-1)*reply.Step
			responses = append(responses, reply)
		}
		if name == "arcsize" {
			end := int64(request.Query["end"].(float64))
			responses = append(responses, trueNASReportingGetDataResponse{Name: name, Start: end - 10, End: end, Step: 10, Legend: []string{"arcsize_value"}, Data: []any{[]any{float64(8 << 30)}, []any{nil}}})
		}
	}
	raw, err := json.Marshal(responses)
	if err != nil {
		return nil, err
	}
	return (alertArgsTransport{r.URL.Path: {body: string(raw)}}).RoundTrip(r)
}

func TestCORE13SnapshotAndCanonicalHistoryJourney(t *testing.T) {
	previous := IsFeatureEnabled()
	SetFeatureEnabled(true)
	t.Cleanup(func() { SetFeatureEnabled(previous) })
	routes := alertArgsTransport(defaultAPIResponses())
	routes["/api/v2.0/system/info"] = apiResponse{body: `{"hostname":"core-fixture","version":"TrueNAS-13.0-U6.1","physmem":34359738368,"cores":8}`}
	transport := &core13ReportingTransport{routes: routes, replies: core13ReportingFixture(t)}
	client := newLegacyRESTReportingClient(t, routes)
	client.httpClient.Transport = transport
	t.Cleanup(client.Close)
	provider := NewLiveProviderForConnection(&APIFetcher{Client: client}, "core-fixture-connection")
	for cycle := 0; cycle < 2; cycle++ {
		if err := provider.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		snapshot := provider.Snapshot()
		if snapshot.System.CPUCount != 8 || snapshot.System.MemoryTotalBytes != 34359738368 || len(snapshot.Disks) != 2 || len(snapshot.Pools) != 1 {
			t.Fatal("native telemetry lost inventory/capacity")
		}
		var host *unifiedresources.Resource
		for _, record := range provider.Records() {
			if record.Resource.Type == unifiedresources.ResourceTypeAgent {
				copy := record.Resource
				host = &copy
			}
		}
		if host == nil || host.Metrics.CPU == nil || host.Metrics.Memory == nil || host.Temperature == nil || host.Agent.Memory == nil {
			t.Fatalf("collapsed/expanded row lost native readings: %+v", host)
		}
		wantUsed := int64(34359738368-2178945024) - int64(8<<30)
		if *host.Metrics.Memory.Used != wantUsed || host.Agent.Memory.Used != wantUsed || *host.Temperature != 30.95 || host.Agent.Memory.Cache != 8<<30 {
			t.Fatalf("ARC-aware current values wrong: %+v %+v", host.Metrics, host.Agent)
		}
		for key, metric := range map[string]*unifiedresources.MetricValue{"netin": host.Metrics.NetIn, "netout": host.Metrics.NetOut, "diskread": host.Metrics.DiskRead, "diskwrite": host.Metrics.DiskWrite} {
			want := map[string]float64{"netin": 9728.2270494 / 8, "netout": 45551.708899 / 8, "diskread": 0, "diskwrite": 1276361.9904}[key]
			if metric == nil || metric.Unit != "bytes/s" || math.Abs(metric.Value-want) > 0.000001 {
				t.Fatalf("%s current rate: %+v", key, metric)
			}
		}
		id, history, err := provider.SystemMetricHistory(context.Background(), time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if id != "core-fixture-connection" || len(history) != 7 {
			t.Fatalf("canonical History panels: %q %+v", id, history)
		}
		if len(history["cpu"]) != 1 || len(history["memory"]) != 1 || len(history["temperature"]) != 1 || len(history["diskread"]) != 2 {
			t.Fatal("empty buckets filled with means or zeros")
		}
		if math.Abs(history["memory"][0].Value-host.Metrics.Memory.Percent) > 0.000001 {
			t.Fatal("live/History disagree on free RAM/ARC")
		}
	}
	if transport.catalogueCalls != 4 || transport.reportingCalls != 4 {
		t.Fatalf("successful catalogue/batch unexpectedly retried: %+v", transport)
	}
	for _, graph := range transport.requested {
		if name := readStringAny(graph, "name"); (name == "disk" || name == "interface") && readStringAny(graph, "identifier") == "" {
			t.Fatal("device graph queried without identifier")
		}
	}
}

func TestCORE13CatalogueAndResponseSafety(t *testing.T) {
	for _, tc := range []struct {
		status   int
		body     string
		fallback bool
	}{
		{404, `{}`, true}, {405, `{}`, true}, {401, `{}`, false}, {403, `{}`, false}, {429, `{}`, false}, {500, `{}`, false}, {200, `{`, false},
	} {
		routes := alertArgsTransport{"/api/v2.0/reporting/graphs": {status: tc.status, body: tc.body}}
		client := newLegacyRESTReportingClient(t, routes)
		graphs, err := client.legacyReportingGraphs(context.Background())
		if tc.fallback {
			if err != nil || len(graphs) != 6 {
				t.Fatalf("missing catalogue fallback: %v %v", graphs, err)
			}
		} else if err == nil {
			t.Fatalf("catalogue failure concealed: %d", tc.status)
		}
		client.Close()
	}
	client := newLegacyRESTReportingClient(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := client.GetSystemTelemetry(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled catalogue: %v", err)
	}
	replies := core13ReportingFixture(t)
	missing := bindLegacyReportingResponses([]map[string]any{reportingGraph("interface", "nic-a"), reportingGraph("interface", "nic-b")}, replies)
	if got := parseSystemMetricHistory(missing); got != nil {
		t.Fatalf("omitted device became a complete host rate: %+v", got)
	}
	oversized := `[{"name":"disk","identifiers":[` + strings.Repeat(`"disk-a",`, 300) + `"disk-b"]}]`
	// Duplicate catalogue entries do not consume the graph bound.
	client = newLegacyRESTReportingClient(t, alertArgsTransport{"/api/v2.0/reporting/graphs": {body: oversized}})
	if graphs, err := client.legacyReportingGraphs(context.Background()); err != nil || len(graphs) != 6 {
		t.Fatalf("catalogue deduplication: %v %v", graphs, err)
	}
	client.Close()
}

func TestCORE13CatalogueRejectsUniqueOverflow(t *testing.T) {
	identifiers := make([]string, 253)
	for i := range identifiers {
		identifiers[i] = fmt.Sprintf("disk-%d", i)
	}
	raw, err := json.Marshal([]map[string]any{{"name": "disk", "identifiers": identifiers}})
	if err != nil {
		t.Fatal(err)
	}
	client := newLegacyRESTReportingClient(t, alertArgsTransport{"/api/v2.0/reporting/graphs": {body: string(raw)}})
	defer client.Close()
	if graphs, err := client.legacyReportingGraphs(context.Background()); err == nil || graphs != nil {
		t.Fatal("oversized unique catalogue became a partial host total")
	}
}

func TestCORE13ARCAlignedWithFreeMemory(t *testing.T) {
	replies := core13ReportingFixture(t)
	history := parseSystemMetricHistory(replies)
	history.ARCSizeBytes = []TimeSeriesPoint{{Timestamp: time.Unix(1789000000-10, 0), Value: 8 << 30}}
	system := systemInfoFromMetricHistory(history)
	if system.ARCSizeBytes != 0 {
		t.Fatal("old ARC subtracted from newer memory")
	}
	history.ARCSizeBytes = append(history.ARCSizeBytes, TimeSeriesPoint{Timestamp: time.Unix(1789000000, 0), Value: 8 << 30})
	system = systemInfoFromMetricHistory(history)
	system.MemoryTotalBytes = 32 << 30
	if system.ARCSizeBytes != 8<<30 {
		t.Fatal("same-bucket ARC lost")
	}
	points := systemMemoryPercentHistory(history, system.MemoryTotalBytes)
	want := metricsFromTrueNASSystem(*system, 0, 0).Memory.Percent
	assertCOREPoint(t, points, 0, 1789000000, want)
	history.ARCSizeBytes[1].Value = 64 << 30
	points = systemMemoryPercentHistory(history, system.MemoryTotalBytes)
	assertCOREPoint(t, points, 0, 1789000000, 0)
}

func TestCORE13CoarseStepDoesNotMakeOldRowsCurrent(t *testing.T) {
	response := trueNASReportingGetDataResponse{Name: "cpu", Legend: []string{"usage"}, Start: 1789000000, End: 1789000000, Step: 3600, Data: []any{[]any{12.}}}
	if history := parseSystemMetricHistory(liveReportingResponses([]trueNASReportingGetDataResponse{response}, 1789000400)); history != nil {
		t.Fatal("coarse step made an old CPU sample current")
	}
	if history := parseSystemMetricHistory([]trueNASReportingGetDataResponse{response}); history == nil {
		t.Fatal("live age filtering destroyed native History")
	}
}

func TestCORE13ARCOnlyDoesNotInventMemoryUsage(t *testing.T) {
	history := &SystemMetricHistory{ARCSizeBytes: []TimeSeriesPoint{{Timestamp: time.Unix(1789000000, 0), Value: 8 << 30}}}
	system := systemInfoFromMetricHistory(history)
	if system.ARCSizeBytes != 8<<30 || system.Telemetry.Memory {
		t.Fatal("ARC-only telemetry lost or claimed free RAM")
	}
	system.MemoryTotalBytes = 32 << 30
	if metricsFromTrueNASSystem(*system, 0, 0).Memory != nil {
		t.Fatal("ARC-only reading invented usage")
	}
}

func TestCORE13DiskTemperatureHistoryExternalTiming(t *testing.T) {
	response := trueNASReportingGetDataResponse{Name: "disktemp", Identifier: "disk-a", Legend: []string{"temperature"}, Start: 1789000000, End: 1789000020, Step: 10, Data: []any{[]any{40.}, []any{nil}, []any{42.}}}
	points := parseReportingDiskTemperatureHistory([]trueNASReportingGetDataResponse{response})["disk-a"]
	assertCOREPoint(t, points, 0, response.Start, 40)
	assertCOREPoint(t, points, 1, response.Start+20, 42)
}

func TestCOREPerDiskRatesKeepPartialNativeSamples(t *testing.T) {
	const start int64 = 1789000000
	graph := func(device string, rows []any) trueNASReportingGetDataResponse {
		return trueNASReportingGetDataResponse{Name: "disk", Identifier: device, Start: start, End: start + 20, Step: 10, Legend: []string{"disk_octets_read", "disk_octets_write"}, Data: rows}
	}
	a := graph("disk-a", []any{[]any{100., 200.}, []any{0., nil}, []any{nil, 0.}})
	b := graph("disk-b", []any{[]any{1000., 2000.}, []any{nil, 2200.}, []any{1200., 2400.}})
	history := parseSystemMetricHistory([]trueNASReportingGetDataResponse{a, b, a, graph("disk-c", nil)})
	if history == nil || len(history.DiskReadRate) > 0 || len(history.DiskWriteRate) > 0 {
		t.Fatal("incomplete catalogue invented host totals or discarded good per-disk samples")
	}
	assertCOREPoint(t, history.DiskReadRates["disk-a"], 1, start+10, 0)
	assertCOREPoint(t, history.DiskWriteRates["disk-a"], 1, start+20, 0)
	if len(history.DiskReadRates["disk-a"]) != 2 {
		t.Fatal("duplicate graph doubled rates or null became zero")
	}
	system := systemInfoFromMetricHistory(history)
	metrics := metricsFromTrueNASDisk(*system, Disk{Name: "disk-a"})
	if metrics == nil || metrics.DiskRead.Value != 0 || metrics.DiskWrite.Value != 0 || metrics.DiskRead.ObservedAt.Unix() != start+10 || metrics.DiskWrite.ObservedAt.Unix() != start+20 {
		t.Fatalf("directional native time/zero lost: %+v", metrics)
	}
	if system.Telemetry.DiskRead || system.Telemetry.DiskWrite {
		t.Fatal("partial device readings made host total complete")
	}
	live := parseSystemMetricHistory(liveReportingResponses([]trueNASReportingGetDataResponse{a, b}, start+100))
	if live != nil {
		t.Fatal("stale native disk buckets became live samples")
	}
	if metricsFromTrueNASDisk(*system, Disk{Name: "unknown", ID: "disk-a", Serial: "disk-b"}) != nil {
		t.Fatal("guessed disk identity")
	}
	clone := cloneSystemInfo(*system)
	clone.DiskReadRates["disk-a"] = TimeSeriesPoint{Value: 999}
	if system.DiskReadRates["disk-a"].Value != 0 {
		t.Fatal("snapshot rates alias caller mutation")
	}
	unscoped := parseSystemMetricHistory([]trueNASReportingGetDataResponse{graph("", []any{[]any{4., 5.}})})
	if unscoped == nil || len(unscoped.DiskReadRates) != 0 || len(unscoped.DiskWriteRates) != 0 || unscoped.DiskReadRate[0].Value != 4 {
		t.Fatal("unscoped compatibility graph was assigned to a physical disk or lost host data")
	}
}

func TestCOREPerDiskRatesRejectInvalidAndPreserveScope(t *testing.T) {
	for _, value := range []float64{-1, math.NaN(), math.Inf(1), math.Inf(-1)} {
		if metricsFromTrueNASDisk(SystemInfo{DiskReadRates: map[string]TimeSeriesPoint{"da0": {Timestamp: time.Unix(1789000000, 0), Value: value}}}, Disk{Name: "da0"}) != nil {
			t.Fatalf("invalid rate became a reading: %v", value)
		}
	}
	for _, device := range []string{"", "other", "/dev/da0", "da0p2", "DA0"} {
		if metricsFromTrueNASDisk(SystemInfo{DiskReadRates: map[string]TimeSeriesPoint{device: {Timestamp: time.Unix(1789000000, 0), Value: 1}}}, Disk{Name: "da0", ID: device, Serial: device}) != nil {
			t.Fatalf("unmatched reporting identifier assigned: %q", device)
		}
	}
	if metricsFromTrueNASDisk(SystemInfo{DiskReadRates: map[string]TimeSeriesPoint{"da0": {Value: 1}}}, Disk{Name: "da0"}) != nil {
		t.Fatal("sample without time accepted")
	}
}

func TestCOREPerDiskRatesConnectionIsolation(t *testing.T) {
	previous := IsFeatureEnabled()
	SetFeatureEnabled(true)
	t.Cleanup(func() { SetFeatureEnabled(previous) })
	at := time.Unix(1789000000, 0).UTC()
	fixtures := FixtureSnapshot{CollectedAt: at, System: SystemInfo{Hostname: "namesake", DiskReadRates: map[string]TimeSeriesPoint{"da0": {Timestamp: at, Value: 13}}}, Disks: []Disk{{Name: "da0", ID: "{da0}", Serial: "UNKNOWN"}}}
	first := NewLiveProviderForConnection(&FixtureFetcher{Snapshot: fixtures}, "core-first")
	second := NewLiveProviderForConnection(&FixtureFetcher{Snapshot: fixtures}, "core-second")
	if err := first.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	fixtures.System.DiskReadRates["da0"] = TimeSeriesPoint{Timestamp: at, Value: 29}
	if err := second.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestRecords(unifiedresources.SourceTrueNAS, append(first.Records(), second.Records()...))
	seen := map[string]float64{}
	for _, r := range registry.List() {
		if r.Type == unifiedresources.ResourceTypePhysicalDisk {
			seen[r.ID] = r.Metrics.DiskRead.Value
		}
	}
	if len(seen) != 2 {
		t.Fatalf("namesake connection/disk identity merged: %+v", seen)
	}
	total := 0.
	for _, v := range seen {
		total += v
	}
	if total != 42 {
		t.Fatalf("sample crossed snapshot/connection: %+v", seen)
	}
}

func TestCOREHistorySelectsOneDifferentNativePointAfterPreviousInventory(t *testing.T) {
	now := time.Unix(1710000050, 0).UTC()
	start := now.Add(-100 * time.Second)
	// Value-only CORE RRD rows use start+step. A large old read belongs to
	// before the prior inventory sighting. A real write lull must not be
	// dropped as though it were null. Other names and future data stay out.
	readDisk := trueNASReportingGetDataResponse{
		Name: "disk", Identifier: "ada0", Start: start.Unix(), End: now.Add(10 * time.Second).Unix(), Step: 10,
		Legend: []string{"disk_octets_read", "disk_octets_write"},
		Data: []any{
			[]any{9999., 12.}, []any{10., 10.}, []any{10., 10.}, []any{10., 10.},
			[]any{10., 10.}, []any{10., 10.}, []any{10., 10.}, []any{10., 10.},
			[]any{60., 0.}, []any{20., nil}, []any{10., 10.}, []any{9999., 9999.},
		},
	}
	window := make(map[string]coreDiskRateCells)
	unscoped := readDisk
	unscoped.Identifier = ""
	live := parseSystemMetricHistory(liveReportingResponsesWithDiskWindow([]trueNASReportingGetDataResponse{unscoped, readDisk}, now.Unix(), window))
	if len(window) != 1 {
		t.Fatalf("expected only the one scoped device: %d", len(window))
	}
	system := systemInfoFromMetricHistory(live)
	system.MachineID = "appliance-1"
	system.coreDiskRateWindow = window
	previous := &FixtureSnapshot{CollectedAt: now.Add(-80 * time.Second), System: SystemInfo{MachineID: "appliance-1"},
		Disks: []Disk{{Name: "ada0", Serial: "hardware-a"}}}
	current := &FixtureSnapshot{CollectedAt: now.Add(time.Second), System: *system,
		Disks: []Disk{{Name: "ada0", Serial: "hardware-a"}}}
	history := coreHistoryObservations("first-connection", previous, current)
	if len(history) != 1 || history[0].TargetID != "hardware-a" || !history[0].InventoryAt.Equal(current.CollectedAt) {
		t.Fatalf("wrong history binding: %+v", history)
	}
	got := history[0]
	if got.Read.Tail.Value != 10 || got.Write.Tail.Value != 10 ||
		got.Read.Earlier.Value != 60 || got.Write.Earlier.Value != 0 ||
		!got.Read.Earlier.Timestamp.Equal(now.Add(-20*time.Second)) || !got.Write.Earlier.Timestamp.Equal(now.Add(-20*time.Second)) {
		t.Fatalf("bad native observations: %+v", got)
	}
	if len(coreHistoryObservations("first-connection", nil, current)) != 0 {
		t.Fatal("first poll supplied earlier rates without inventory provenance")
	}
	for name, disks := range map[string][]Disk{
		"gap":              nil,
		"replacement":      {{Name: "ada0", Serial: "other-hardware"}},
		"renamed":          {{Name: "ada1", Serial: "hardware-a"}},
		"duplicate serial": {{Name: "ada0", Serial: "hardware-a"}, {Name: "ada1", Serial: "hardware-a"}},
		"duplicate device": {{Name: "ada0", Serial: "hardware-a"}, {Name: "ada0", Serial: "other-hardware"}},
	} {
		prev := *previous
		prev.Disks = disks
		if x := coreHistoryObservations("first-connection", &prev, current); len(x) != 0 {
			t.Errorf("%s backfilled rates: %+v", name, x)
		}
	}
	priorOther := *previous
	priorOther.System.MachineID = "other-appliance"
	if x := coreHistoryObservations("first-connection", &priorOther, current); len(x) != 0 {
		t.Errorf("appliance change backfilled rates: %+v", x)
	}
	previous.Disks[0].Serial, current.Disks[0].Serial = "UNKNOWN", "UNKNOWN"
	if x := coreHistoryObservations("first-connection", previous, current); len(x) != 0 {
		t.Errorf("unproven slot backfilled rates: %+v", x)
	}
}

func TestCOREHistoryPrefersOneNativeFrameAndKeepsGenuineAbsence(t *testing.T) {
	tailAt := time.Unix(1710000050, 0).UTC()
	tail := TimeSeriesPoint{Timestamp: tailAt, Value: 10}
	complete := coreDiskRateFrame{at: tailAt.Add(-40 * time.Second), read: 60, write: 10, hasRead: true, hasWrite: true}
	partial := coreDiskRateFrame{at: tailAt.Add(-20 * time.Second), read: 600, hasRead: true}
	cells := coreDiskRateCells{0: complete, 1: partial}
	read, write := distinguishCOREHistory(cells, tail, tail, tailAt.Add(-time.Minute))
	if !read.Earlier.Timestamp.Equal(complete.at) || read.Earlier.Value != complete.read ||
		!write.Earlier.Timestamp.Equal(complete.at) || write.Earlier.Value != complete.write {
		t.Fatalf("did not preserve the measured same-time companion: %+v / %+v", read, write)
	}
	read, write = distinguishCOREHistory(coreDiskRateCells{0: partial}, tail, tail, tailAt.Add(-time.Minute))
	if read.Earlier.Value != partial.read || !write.Earlier.Timestamp.IsZero() {
		t.Fatalf("a genuinely absent rate must not be invented: %+v / %+v", read, write)
	}
}

// The REST catalogue binder already removes duplicate replies. Exercise the
// live parser and the History selection directly so that guard cannot mask a
// disagreement about which of two raw graphs owns an observation.
func TestCOREHistoryWindowKeepsFirstCompatibilityGraph(t *testing.T) {
	tailAt := time.Unix(1710000050, 0).UTC()
	earlierAt := tailAt.Add(-10 * time.Second)
	legend := []string{"disk_octets_read", "disk_octets_write"}
	first := trueNASReportingGetDataResponse{
		Name: " DISK ", Identifier: " ada0 ", Legend: legend,
		Data: []any{[]any{float64(tailAt.Unix()), 12., 7.}},
	}
	later := trueNASReportingGetDataResponse{
		Name: "disk", Identifier: "ada0", Legend: legend,
		Start: earlierAt.Unix(), End: tailAt.Unix(), Step: 10,
		Data: []any{[]any{80., 0.}, []any{12., 7.}},
	}
	sibling := later
	sibling.Identifier = "ada1"
	sibling.Data = []any{[]any{53., 0.}, []any{12., 7.}}
	window := make(map[string]coreDiskRateCells)
	live := parseSystemMetricHistory(liveReportingResponsesWithDiskWindow(
		[]trueNASReportingGetDataResponse{first, later, sibling}, tailAt.Unix(), window,
	))
	if live == nil || len(live.DiskReadRates["ada0"]) != 1 || len(live.DiskWriteRates["ada0"]) != 1 {
		t.Fatalf("live parser did not keep only the compatibility graph: %+v", live)
	}
	assertCOREPoint(t, live.DiskReadRates["ada0"], 0, tailAt.Unix(), 12)
	assertCOREPoint(t, live.DiskWriteRates["ada0"], 0, tailAt.Unix(), 7)
	system := systemInfoFromMetricHistory(live)
	system.MachineID = "fixture-core"
	system.coreDiskRateWindow = window
	disks := []Disk{{Name: "ada0", Serial: "hardware-a"}, {Name: "ada1", Serial: "hardware-b"}}
	previous := &FixtureSnapshot{CollectedAt: tailAt.Add(-time.Minute), System: SystemInfo{MachineID: system.MachineID}, Disks: disks}
	current := &FixtureSnapshot{CollectedAt: tailAt.Add(time.Second), System: *system, Disks: disks}

	history := coreHistoryObservations("fixture-connection", previous, current)
	for _, observation := range history {
		if observation.TargetID == "hardware-a" {
			t.Fatalf("later duplicate supplied a History frame for the compatibility graph: %+v", observation)
		}
	}
	if len(history) != 1 || history[0].TargetID != "hardware-b" ||
		!history[0].Read.Earlier.Timestamp.Equal(earlierAt) ||
		!history[0].Write.Earlier.Timestamp.Equal(earlierAt) ||
		history[0].Read.Earlier.Value != 53 || history[0].Write.Earlier.Value != 0 {
		t.Fatalf("legitimate sibling lost its paired read and observed zero write: %+v", history)
	}
}

func TestCOREMixedAgeReportingGraphPreservesPerDirectionRateObservedAt(t *testing.T) {
	nowAt := time.Unix(1789000180, 0).UTC()
	oldAt := nowAt.Add(-120 * time.Second)
	responses := []trueNASReportingGetDataResponse{
		{
			Name:       "interface",
			Identifier: "ix0",
			Legend:     []string{"time", "received", "sent"},
			Start:      oldAt.Unix(),
			End:        nowAt.Unix(),
			Step:       60,
			Data: []any{
				[]any{float64(oldAt.Unix()), 80_000_000., nil},
				[]any{float64(oldAt.Add(60 * time.Second).Unix()), nil, nil},
				[]any{float64(nowAt.Unix()), nil, 2_048.},
			},
		},
		{
			Name:       "disk",
			Identifier: "ada0",
			Legend:     []string{"time", "disk_octets_read", "disk_octets_write"},
			Start:      oldAt.Unix(),
			End:        nowAt.Unix(),
			Step:       60,
			Data: []any{
				[]any{float64(oldAt.Unix()), 50_000_000., nil},
				[]any{float64(oldAt.Add(60 * time.Second).Unix()), nil, nil},
				[]any{float64(nowAt.Unix()), nil, 4_096.},
			},
		},
	}

	history := parseSystemMetricHistory(responses)
	if history == nil {
		t.Fatal("expected parsed TrueNAS CORE metric history")
	}
	telemetry := systemInfoFromMetricHistory(history)
	system := SystemInfo{
		Hostname:  "truenas-core",
		MachineID: "truenas-core-mid",
		Healthy:   true,
	}
	mergeSystemTelemetry(&system, telemetry)

	records := truenasRecordsFromSnapshot(&FixtureSnapshot{
		CollectedAt: nowAt,
		System:      system,
	}, "truenas-conn-1", func() time.Time { return nowAt })

	reg := unifiedresources.NewRegistry(unifiedresources.NewMemoryStore())
	reg.IngestRecords(unifiedresources.SourceTrueNAS, records)
	hosts := reg.ListByType(unifiedresources.ResourceTypeAgent)
	if len(hosts) != 1 || hosts[0].Metrics == nil {
		t.Fatalf("expected 1 TrueNAS host resource with metrics, got %+v", hosts)
	}
	m := hosts[0].Metrics
	if m.NetInObservedAt == nil || !m.NetInObservedAt.Equal(oldAt) {
		t.Fatalf("expected NetInObservedAt=%v, got %+v", oldAt, m.NetInObservedAt)
	}
	if m.NetOutObservedAt == nil || !m.NetOutObservedAt.Equal(nowAt) {
		t.Fatalf("expected NetOutObservedAt=%v, got %+v", nowAt, m.NetOutObservedAt)
	}
	if m.DiskReadObservedAt == nil || !m.DiskReadObservedAt.Equal(oldAt) {
		t.Fatalf("expected DiskReadObservedAt=%v, got %+v", oldAt, m.DiskReadObservedAt)
	}
	if m.DiskWriteObservedAt == nil || !m.DiskWriteObservedAt.Equal(nowAt) {
		t.Fatalf("expected DiskWriteObservedAt=%v, got %+v", nowAt, m.DiskWriteObservedAt)
	}
}

func corePartitionReportingFixture(t *testing.T, version, parentState string, populatedChildren bool) (*Provider, *[][]string) {
	t.Helper()
	routes := alertArgsTransport(defaultAPIResponses())
	routes["/api/v2.0/system/info"] = apiResponse{body: `{"hostname":"core-disk-fixture","version":"` + version + `","physmem":17179869184}`}
	// Children precede their parent and may be in a separate catalogue entry.
	catalogue := `[{"name":"disk","identifiers":["ada4p1","ada4p2"]},{"name":" DISK ","identifiers":["ada0"," ada4 "]}]`
	if parentState == "not listed" {
		catalogue = `[{"name":"disk","identifiers":["ada0","ada4p1","ada4p2"]}]`
	}
	routes["/api/v2.0/reporting/graphs"] = apiResponse{body: catalogue}
	client := newLegacyRESTReportingClient(t, routes)
	t.Cleanup(client.Close)
	requests := new([][]string)
	client.httpClient.Transport = reportingAggregationRESTFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/api/v2.0/reporting/get_data" {
			return routes.RoundTrip(r)
		}
		var request struct {
			Graphs []map[string]any `json:"graphs"`
			Query  map[string]any   `json:"reporting_query"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			return nil, err
		}
		end := int64(request.Query["end"].(float64))
		var devices []string
		var responses []trueNASReportingGetDataResponse
		for _, graph := range request.Graphs {
			name, identifier := readStringAny(graph, "name"), readStringAny(graph, "identifier")
			reply := trueNASReportingGetDataResponse{Name: name, Identifier: identifier, Start: end - 30, End: end, Step: 10}
			switch name {
			case "cpu":
				reply.Legend, reply.Data = []string{"usage"}, []any{[]any{12.}}
			case "disk":
				devices = append(devices, identifier)
				read, write := 80000., 150000.
				switch identifier {
				case "ada4":
					if parentState == "no response" {
						continue
					}
					read, write = 120000, 250000
				case "ada4p1", "ada4p2":
					read, write = 5000, 10000
				}
				reply.Legend = []string{"read", "write"}
				reply.Data = []any{[]any{read * 0.5, write}, []any{read, write * 0.25}, []any{read, write}}
				if (identifier == "ada4p1" || identifier == "ada4p2") && !populatedChildren {
					reply.Data = []any{[]any{nil, nil}}
				}
			default:
				continue
			}
			responses = append(responses, reply)
		}
		*requests = append(*requests, devices)
		raw, err := json.Marshal(responses)
		if err != nil {
			return nil, err
		}
		return (alertArgsTransport{r.URL.Path: {body: string(raw)}}).RoundTrip(r)
	})
	return NewLiveProviderForConnection(&APIFetcher{Client: client}, "core-disk-fixture"), requests
}

func TestCOREReportingPartitionsDoNotCountAlongsideWholeDisk(t *testing.T) {
	previous := IsFeatureEnabled()
	SetFeatureEnabled(true)
	t.Cleanup(func() { SetFeatureEnabled(previous) })
	const core = "TrueNAS-13.0-U6.1"
	for _, tc := range []struct {
		name, version, parentState string
		populatedChildren          bool
		selected, missing          []string
	}{
		{"empty GPT children", core, "", false, []string{"ada0", "ada4"}, nil},
		{"measured GPT children", core, "", true, []string{"ada0", "ada4"}, nil},
		{"parent has no reading", core, "no response", true, []string{"ada0", "ada4"}, []string{"ada4"}},
		{"no parent in catalogue", core, "not listed", false, []string{"ada0", "ada4p1", "ada4p2"}, []string{"ada4p1", "ada4p2"}},
		{"legacy SCALE unchanged", "TrueNAS-SCALE-24.10.2", "", false, []string{"ada0", "ada4", "ada4p1", "ada4p2"}, []string{"ada4p1", "ada4p2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			provider, requests := corePartitionReportingFixture(t, tc.version, tc.parentState, tc.populatedChildren)
			if err := provider.Refresh(ctx); err != nil {
				t.Fatal(err)
			}
			system := provider.Snapshot().System
			_, history, err := provider.SystemMetricHistory(ctx, time.Hour, "diskread", "diskwrite")
			if err != nil {
				t.Fatal(err)
			}
			if len(*requests) != 2 {
				t.Fatalf("want one live batch and one disk-only History batch, got %v", *requests)
			}
			for _, devices := range *requests {
				sorted := slices.Clone(devices)
				slices.Sort(sorted)
				if !slices.Equal(sorted, tc.selected) {
					t.Errorf("requested disk graphs %v, want %v", devices, tc.selected)
				}
			}
			got := system.Telemetry
			if rate, ok := system.DiskReadRates["ada0"]; !ok || rate.Value != 80000 {
				t.Fatalf("working disk reading lost: %+v", system.DiskReadRates)
			}
			if tc.missing != nil {
				if got.DiskRead || got.DiskWrite || got.DiskTotalGap != "member_without_reading" ||
					got.DiskTotalMissingCount != len(tc.missing) || !reflect.DeepEqual(got.DiskTotalMissingDevices, tc.missing) || len(history) != 0 {
					t.Fatalf("unmeasured total should stay unknown: telemetry=%+v history=%v", got, history)
				}
				return
			}
			if !got.DiskRead || !got.DiskWrite || got.DiskTotalGap != "" || system.DiskReadRate != 200000 || system.DiskWriteRate != 400000 {
				t.Errorf("whole-disk totals incorrect: rates=(%v,%v) telemetry=%+v", system.DiskReadRate, system.DiskWriteRate, got)
			}
			if read, write := history["diskread"], history["diskwrite"]; len(read) != 3 || len(write) != 3 ||
				read[2].Value != 200000 || write[2].Value != 400000 || !read[2].Timestamp.Equal(write[2].Timestamp) {
				t.Errorf("want aligned whole-disk History, got %v", history)
			}
		})
	}
}

func TestSCALE27TimeColumnKeepsFreshThermalsAndOlderHistory(t *testing.T) {
	const end = int64(1796913189)
	data := []trueNASReportingGetDataResponse{{
		Name: "cputemp", Start: end - 300, End: end,
		Legend: []string{"cpu14", "time", "cpu0", "cpu"},
		Data: []any{
			[]any{91., end - 301, 92., 93.},
			[]any{35., end - 2, 36., 38.},
			[]any{37., end - 1, nil, 39.},
			[]any{97., end + 1, 98., 99.},
			[]any{50., nil, 50., 50.}, // no timestamp
			[]any{60., end - 1, 60.},  // short row
			[]any{nil, end, nil, nil}, // timestamp alone is not a reading
		},
	}}
	history := parseSystemMetricHistory(data)
	if history == nil || len(history.TemperatureCelsius) != 3 {
		t.Fatalf("history lost a series or treated time as a sensor: %+v", history)
	}
	assertCOREPoint(t, history.TemperatureCelsius["cpu14"], 0, end-301, 91)
	assertCOREPoint(t, history.TemperatureCelsius["cpu_package"], 2, end-1, 39)
	if len(history.TemperatureCelsius["cpu_package"]) != 4 {
		t.Fatalf("accepted malformed history rows: %+v", history.TemperatureCelsius)
	}

	live := parseSystemTemperatures(liveReportingResponses(data, end))
	if len(live) != 2 || live["cpu14"] != 37 || live["cpu_package"] != 39 {
		t.Fatalf("live thermals selected a stale/future point, time as a sensor, or backfilled null: %v", live)
	}
	if stale := parseSystemTemperatures(liveReportingResponses(data, end+302)); stale != nil {
		t.Fatalf("stale readings appeared current: %v", stale)
	}
	if got := parseSystemTemperatures(liveReportingResponses(data, end)); !reflect.DeepEqual(got, live) {
		t.Fatalf("filter mutated the original reply: %v != %v", got, live)
	}

	for _, legend := range [][]string{{"cpu0", "cpu1", "cpu2", "cpu"}, {"cpu0", "time", "time", "cpu"}} {
		reply := data[0]
		reply.Legend, reply.Data = legend, []any{data[0].Data[1]}
		if _, _, ok := reportingRow(reply, 0); ok {
			t.Fatalf("accepted a step-less row without an unambiguous time column: %v", legend)
		}
	}
}

// reporting.get_data uses the units of each graph's vertical_label, not bytes
// per second: CORE's interface graph is in bits, SCALE's (Netdata) interface
// and disk graphs are in kilobits and kibibytes.
func TestReportingRatesConvertNativeUnitsToBytes(t *testing.T) {
	const at = 1789000060
	for _, tc := range []struct {
		name, graph, id string
		legend          []string
		row             []any
		step            int64
		in, out         float64
	}{
		{"CORE interface in bits", "interface", "igb0", []string{"rx", "tx", "overlap"}, []any{8000., 16000., 8000.}, 60, 1000, 2000},
		{"CORE disk already in bytes", "disk", "ada0", []string{"disk_octets_read", "disk_octets_write"}, []any{484., 538546.}, 60, 484, 538546},
		{"SCALE interface in kilobits", "interface", "eno1", []string{"time", "received", "sent"}, []any{at, 80., 160.}, 0, 10000, 20000},
		{"SCALE disk in kibibytes", "disk", "sda", []string{"time", "reads", "writes"}, []any{at, 2., 300.}, 0, 2048, 307200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			history := parseSystemMetricHistory([]trueNASReportingGetDataResponse{{
				Name: tc.graph, Identifier: tc.id, Legend: tc.legend, Start: at, End: at, Step: tc.step, Data: []any{tc.row},
			}})
			if history == nil {
				t.Fatal("reading was dropped")
			}
			in, out := history.NetInRate, history.NetOutRate
			if tc.graph == "disk" {
				in, out = history.DiskReadRate, history.DiskWriteRate
			}
			assertCOREPoint(t, in, 0, at, tc.in)
			assertCOREPoint(t, out, 0, at, tc.out)
		})
	}
}

// SCALE 23.10 to 24.10 report memory and ARC in mebibytes. Read as bytes, a
// healthy 32 GiB system showed 8192 bytes free and 100% memory used.
func TestNetdataMemoryGraphsAreReadInMebibytes(t *testing.T) {
	const at, gib = 1789000060, int64(1) << 30
	graph := func(name string, legend []string, row ...any) trueNASReportingGetDataResponse {
		return trueNASReportingGetDataResponse{Name: name, Legend: append([]string{"time"}, legend...), Start: at, End: at, Data: []any{append([]any{at}, row...)}}
	}
	// 12 GiB of ARC: Netdata counts the 11 it can shrink as cached, 1 as used.
	arc := graph("arcsize", []string{"arc_size"}, 12288.)
	ram := graph("memory", []string{"free", "used", "cached", "buffers"}, 8192., 9216., 14336., 1024.)
	ram.Data = append([]any{[]any{at - 1, 0., 0., 0., 0.}}, ram.Data...)
	for name, tc := range map[string]struct {
		graphs []trueNASReportingGetDataResponse
		arc    int64
	}{
		"with ARC":    {[]trueNASReportingGetDataResponse{ram, arc}, 12 * gib},
		"without ARC": {[]trueNASReportingGetDataResponse{ram}, 0},
	} {
		history := parseSystemMetricHistory(tc.graphs)
		system := systemInfoFromMetricHistory(history)
		system.MemoryTotalBytes = 32 * gib
		if system.ARCSizeBytes != tc.arc {
			t.Fatalf("%s: ARC = %d, want %d", name, system.ARCSizeBytes, tc.arc)
		}
		if used := trueNASEffectiveMemoryUsed(*system); used != 9*gib {
			t.Fatalf("%s: used = %d, want 9 GiB", name, used)
		}
		points := systemMemoryPercentHistory(history, 32*gib)
		if len(points) != 1 || points[0].Value != 28.125 {
			t.Fatalf("%s: history = %+v, want only the same 28.125%%", name, points)
		}
	}

	// Other releases name the same ARC column but answer in bytes.
	history := parseSystemMetricHistory([]trueNASReportingGetDataResponse{
		graph("memory", []string{"available"}, float64(12*gib)), graph("arcsize", []string{"arc_size"}, float64(12*gib)),
	})
	if system := systemInfoFromMetricHistory(history); system.MemoryAvailableBytes != 12*gib || system.ARCSizeBytes != 12*gib {
		t.Fatalf("bytes were converted: available = %d, ARC = %d", system.MemoryAvailableBytes, system.ARCSizeBytes)
	}
}

// A bridge, bond or VLAN carries the same traffic as the ports under it.
func TestNetworkTotalDoesNotCountStackedInterfacesTwice(t *testing.T) {
	rate := func(in, out float64) map[string]any {
		return map[string]any{"received_bytes_rate": in, "sent_bytes_rate": out}
	}
	for _, tc := range []struct {
		name       string
		interfaces map[string]any
		in, out    float64
	}{
		{"SCALE bridge", map[string]any{"eno1": rate(1000, 500), "br0": rate(990, 495)}, 1000, 500},
		{"SCALE bond and VLAN", map[string]any{"eno1": rate(600, 300), "eno2": rate(400, 200), "bond0": rate(1000, 500), "vlan20": rate(700, 100)}, 1000, 500},
		{"only stacked interfaces reported", map[string]any{"bond0": rate(1000, 500)}, 1000, 500},
	} {
		got := parseSystemTelemetry(map[string]any{"interfaces": tc.interfaces}, 2, time.Now())
		if got.NetInRate != tc.in || got.NetOutRate != tc.out {
			t.Errorf("%s: in=%v out=%v, want %v and %v", tc.name, got.NetInRate, got.NetOutRate, tc.in, tc.out)
		}
	}

	const at = 1789000000
	graph := func(id string, bits float64) trueNASReportingGetDataResponse {
		return trueNASReportingGetDataResponse{Name: "interface", Identifier: id, Legend: []string{"rx", "tx"}, Start: at, End: at, Step: 10, Data: []any{[]any{bits, bits}}}
	}
	history := parseSystemMetricHistory([]trueNASReportingGetDataResponse{graph("lagg0", 8000), graph("igb0", 4000), graph("igb1", 4000), graph("bridge1", 8000)})
	assertCOREPoint(t, history.NetInRate, 0, at, 1000)
}
