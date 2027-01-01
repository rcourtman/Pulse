package truenas

import (
	"context"
	"testing"
	"time"
)

// SCALE 25.04 and later keep one network and one disk graph per device. Asked
// without a device they return nothing for disks and no rows for interfaces.
func TestSCALEHistoryReadsEveryInterfaceAndDisk(t *testing.T) {
	const sda = "sda | Type: HDD | Model: WDC | Serial: A1"
	const sdb = "sdb | Type: SSD | Model: Samsung | Serial: B2"
	at := time.Now().Add(-time.Hour).Unix()
	rows := map[string]map[string]any{
		"cpu/cpu":        {"legend": []string{"time", "cpu", "cpu0"}, "data": []any{[]any{at, 12.0, 12.0}}},
		"interface/eno1": {"legend": []string{"time", "received", "sent"}, "data": []any{[]any{at, 800.0, 80.0}}},
		"interface/eno2": {"legend": []string{"time", "received", "sent"}, "data": []any{[]any{at, 8.0, 0.0}}},
		"disk/" + sda:    {"legend": []string{"time", "reads", "writes"}, "data": []any{[]any{at, 4.0, 1.0}}},
		"disk/" + sdb:    {"legend": []string{"time", "reads", "writes"}, "data": []any{[]any{at, 2.0, 0.0}}},
	}
	fixture := newProtocolFixture(t, func(_ int, request trueNASRPCRequest) protocolFixtureReply {
		switch request.Method {
		case "auth.login_ex":
			return protocolFixtureReply{result: map[string]any{"response_type": "SUCCESS"}}
		case "reporting.netdata_graphs":
			return protocolFixtureReply{result: []any{
				map[string]any{"name": "disk", "title": "Disk I/O ({identifier})", "vertical_label": "Kibibytes/s", "identifiers": []string{sda, sdb}},
				map[string]any{"name": "interface", "title": "Interface Traffic ({identifier})", "vertical_label": "Kilobits/s", "identifiers": []string{"eno1", "eno2"}},
			}}
		case "reporting.get_data":
			result := []any{}
			for _, raw := range request.Params.([]any)[0].([]any) {
				name := readStringAny(raw.(map[string]any), "name")
				identifier := readStringAny(raw.(map[string]any), "identifier")
				if identifier == "" {
					identifier = name
				}
				row, ok := rows[name+"/"+identifier]
				if !ok {
					continue
				}
				result = append(result, map[string]any{"name": name, "identifier": identifier, "legend": row["legend"], "data": row["data"], "start": at, "end": at, "aggregations": map[string]any{}})
			}
			return protocolFixtureReply{result: result}
		default:
			t.Errorf("unexpected RPC method %s", request.Method)
			return protocolFixtureReply{close: true}
		}
	}, nil)
	client := protocolFixtureClient(t, fixture.server.URL, ClientConfig{APIKey: "readonly-fixture-key", Username: "readonly-fixture", Timeout: 5 * time.Second})
	history, err := client.GetSystemMetricHistory(context.Background(), 2*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if history == nil {
		t.Fatal("no history")
	}
	for name, got := range map[string]struct {
		points []TimeSeriesPoint
		want   float64
	}{
		"cpu":        {history.CPUPercent, 12},
		"network in": {history.NetInRate, 808 * 125}, "network out": {history.NetOutRate, 80 * 125},
		"disk read": {history.DiskReadRate, 6 * 1024}, "disk write": {history.DiskWriteRate, 1024},
	} {
		if len(got.points) != 1 || got.points[0].Value != got.want {
			t.Errorf("%s history = %+v, want one point of %v", name, got.points, got.want)
		}
	}
}
