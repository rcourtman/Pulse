package truenas

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

// #2077: per-disk charts work while the host Disk I/O total is blank. The
// total stays strict; the bounded diagnostic says which member blocked it.
func TestCOREHostDiskTotalGapDiagnostic(t *testing.T) {
	const start int64 = 1789000000
	graph := func(device string, offset int64, rows ...any) trueNASReportingGetDataResponse {
		return trueNASReportingGetDataResponse{Name: "disk", Identifier: device, Start: start + offset, End: start + offset + 10, Step: 10, Legend: []string{"read", "write"}, Data: rows}
	}
	row := func(read, write any) any { return []any{read, write} }
	cases := []struct {
		name        string
		graphs      []trueNASReportingGetDataResponse
		read, write bool
		gap         string
		devices     []string
		count       int
	}{
		{name: "complete", graphs: []trueNASReportingGetDataResponse{graph("ada0", 0, row(1., 2.)), graph("ada1", 0, row(3., 4.))}, read: true, write: true},
		{name: "failed or empty member", graphs: []trueNASReportingGetDataResponse{graph("ada0", 0, row(1., 2.)), graph("ada1", 0), graph("", 0), graph("bad name/x", 0, row(nil, nil))},
			gap: "member_without_reading", devices: []string{"ada1"}, count: 3},
		{name: "misaligned members", graphs: []trueNASReportingGetDataResponse{graph("ada0", 0, row(1., 2.)), graph("ada1", 5, row(3., 4.))}, gap: "readings_not_simultaneous"},
		{name: "one direction missing", graphs: []trueNASReportingGetDataResponse{graph("ada0", 0, row(1., 2.)), graph("ada1", 0, row(nil, 4.))}, write: true,
			gap: "member_without_reading", devices: []string{"ada1"}, count: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			system := systemInfoFromMetricHistory(parseSystemMetricHistory(tc.graphs))
			got := system.Telemetry
			if got.DiskRead != tc.read || got.DiskWrite != tc.write {
				t.Fatalf("diagnostic changed host totals: %+v", got)
			}
			if got.DiskTotalGap != tc.gap || !reflect.DeepEqual(got.DiskTotalMissingDevices, tc.devices) || got.DiskTotalMissingCount != tc.count {
				t.Fatalf("gap = %q %v %d, want %q %v %d", got.DiskTotalGap, got.DiskTotalMissingDevices, got.DiskTotalMissingCount, tc.gap, tc.devices, tc.count)
			}
			if _, ok := system.DiskReadRates["ada0"]; !ok {
				t.Fatal("per-disk reading lost")
			}
		})
	}

	// Non-disk telemetry alone has no disk catalogue to explain.
	cpu := trueNASReportingGetDataResponse{Name: "cpu", Start: start, End: start, Step: 10, Legend: []string{"usage"}, Data: []any{[]any{12.}}}
	if got := systemInfoFromMetricHistory(parseSystemMetricHistory([]trueNASReportingGetDataResponse{cpu})).Telemetry; got.DiskTotalGap != "" || got.DiskTotalMissingCount != 0 {
		t.Fatalf("gap without disk graphs: %+v", got)
	}

	graphs := []trueNASReportingGetDataResponse{graph("ada0", 0, row(1., 2.))}
	for i := 0; i < 20; i++ {
		graphs = append(graphs, graph(fmt.Sprintf("da%02d", i), 0))
	}
	got := systemInfoFromMetricHistory(parseSystemMetricHistory(graphs)).Telemetry
	if len(got.DiskTotalMissingDevices) != diskTotalMissingDeviceLimit || got.DiskTotalMissingDevices[0] != "da00" || got.DiskTotalMissingCount != 20 {
		t.Fatalf("missing devices not sorted/bounded: %+v", got)
	}
	cloned := got.Clone()
	cloned.DiskTotalMissingDevices[0] = "changed"
	if got.DiskTotalMissingDevices[0] != "da00" {
		t.Fatal("clone shares the missing-device list")
	}
}

// One catalogue disk graph fails on its own request: the per-graph fallback
// keeps the other disk, and the live snapshot names the blocking member.
type coreDiskGapTransport struct {
	routes alertArgsTransport
}

func (s coreDiskGapTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	switch r.URL.Path {
	case "/api/v2.0/reporting/graphs":
		return (alertArgsTransport{r.URL.Path: {body: `[{"name":"disk","identifiers":["ada0","ada1"]}]`}}).RoundTrip(r)
	case "/api/v2.0/reporting/get_data":
	default:
		return s.routes.RoundTrip(r)
	}
	var request struct {
		Graphs []map[string]any `json:"graphs"`
		Query  map[string]any   `json:"reporting_query"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		return nil, err
	}
	end := int64(request.Query["end"].(float64))
	var responses []trueNASReportingGetDataResponse
	for _, graph := range request.Graphs {
		name, identifier := readStringAny(graph, "name"), readStringAny(graph, "identifier")
		if identifier == "ada1" {
			return (alertArgsTransport{r.URL.Path: {status: http.StatusInternalServerError, body: `{"error":"rrd unavailable"}`}}).RoundTrip(r)
		}
		switch name {
		case "cpu":
			responses = append(responses, trueNASReportingGetDataResponse{Name: name, Start: end - 10, End: end, Step: 10, Legend: []string{"usage"}, Data: []any{[]any{12.}, []any{nil}}})
		case "disk":
			responses = append(responses, trueNASReportingGetDataResponse{Name: name, Identifier: identifier, Start: end - 10, End: end, Step: 10, Legend: []string{"read", "write"}, Data: []any{[]any{100., 200.}, []any{nil, nil}}})
		}
	}
	raw, err := json.Marshal(responses)
	if err != nil {
		return nil, err
	}
	return (alertArgsTransport{r.URL.Path: {body: string(raw)}}).RoundTrip(r)
}

func TestCOREHostDiskTotalGapThroughSnapshot(t *testing.T) {
	routes := alertArgsTransport(defaultAPIResponses())
	routes["/api/v2.0/system/info"] = apiResponse{body: `{"hostname":"core-gap","version":"TrueNAS-13.0-U6.1","physmem":17179869184}`}
	client := newLegacyRESTReportingClient(t, routes)
	client.httpClient.Transport = coreDiskGapTransport{routes: routes}
	t.Cleanup(client.Close)
	snapshot, err := client.FetchSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := snapshot.System.Telemetry
	if got == nil || !got.CPU || got.DiskRead || got.DiskWrite || got.ErrorCategory != "" {
		t.Fatalf("availability: %+v", got)
	}
	if got.DiskTotalGap != "member_without_reading" || !reflect.DeepEqual(got.DiskTotalMissingDevices, []string{"ada1"}) || got.DiskTotalMissingCount != 1 {
		t.Fatalf("blocking member not named: %+v", got)
	}
	if rate, ok := snapshot.System.DiskReadRates["ada0"]; !ok || rate.Value != 100 || time.Since(rate.Timestamp) > time.Minute {
		t.Fatalf("working disk lost: %+v", snapshot.System.DiskReadRates)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	for _, leaked := range []string{"rrd unavailable", "truenas.invalid", "synthetic"} {
		if strings.Contains(string(raw), leaked) {
			t.Fatalf("diagnostic leaked %q: %s", leaked, raw)
		}
	}
	if len(fields) != 9 {
		t.Fatalf("unexpected diagnostic shape: %s", raw)
	}
}
