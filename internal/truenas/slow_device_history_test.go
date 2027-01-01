package truenas

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

func slowHistory(t *testing.T, disks, ifaces int, delayPerGraph time.Duration, timeout time.Duration) (*SystemMetricHistory, int, int32, error) {
	t.Helper()
	const points = 2999
	now := time.Now().Unix()
	row := func(n int) json.RawMessage {
		b := []byte("[")
		for i := 0; i < points; i++ {
			if i > 0 {
				b = append(b, ", "...)
			}
			b = append(b, fmt.Sprintf("[%d", now-int64(points-i)*28)...)
			for j := 0; j < n; j++ {
				b = append(b, fmt.Sprintf(", %.7f", 123456.1234567+float64(i+j))...)
			}
			b = append(b, ']')
		}
		return append(b, ']')
	}
	two := row(2)
	one := row(1)
	var graphs int
	var ds, is []string
	for i := 0; i < disks; i++ {
		ds = append(ds, fmt.Sprintf("sd%d | Type: HDD | Model: WDC | Serial: A%d", i, i))
	}
	for i := 0; i < ifaces; i++ {
		is = append(is, fmt.Sprintf("eno%d", i))
	}
	var calls atomic.Int32
	fixture := newProtocolFixture(t, func(_ int, request trueNASRPCRequest) protocolFixtureReply {
		switch request.Method {
		case "auth.login_ex":
			return protocolFixtureReply{result: map[string]any{"response_type": "SUCCESS"}}
		case "reporting.netdata_graphs":
			return protocolFixtureReply{result: []any{map[string]any{"name": "disk", "identifiers": ds}, map[string]any{"name": "interface", "identifiers": is}}}
		case "reporting.get_data":
			calls.Add(1)
			var out []any
			req := request.Params.([]any)[0].([]any)
			graphs = len(req)
			time.Sleep(delayPerGraph * time.Duration(len(req)))
			for _, raw := range req {
				name := readStringAny(raw.(map[string]any), "name")
				id := readStringAny(raw.(map[string]any), "identifier")
				data, legend := two, []string{"time", "reads", "writes"}
				switch name {
				case "cpu":
					data, legend = one, []string{"time", "cpu"}
				case "memory":
					data, legend = one, []string{"time", "available"}
				case "arcsize":
					data, legend = one, []string{"time", "size"}
				case "interface":
					legend = []string{"time", "received", "sent"}
				}
				if id == "" {
					if name == "disk" || name == "interface" {
						continue
					}
					id = name
				}
				out = append(out, map[string]any{"name": name, "identifier": id, "legend": legend, "data": data, "start": now, "end": now, "aggregations": map[string]any{}})
			}
			return protocolFixtureReply{result: out}
		}
		return protocolFixtureReply{close: true}
	}, nil)
	client := protocolFixtureClient(t, fixture.server.URL, ClientConfig{APIKey: "k", Username: "u", Timeout: timeout})
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	h, err := client.GetSystemMetricHistory(ctx, 24*time.Hour)
	return h, graphs, calls.Load(), err
}

// An appliance that is slow to read many device graphs still gets its CPU chart.
func TestSlowDeviceGraphsDoNotCostTheCPUHistory(t *testing.T) {
	h, graphs, calls, err := slowHistory(t, 60, 10, 30*time.Millisecond, 1500*time.Millisecond)
	if err != nil || h == nil || len(h.CPUPercent) == 0 {
		t.Fatalf("no CPU history: graphs=%d calls=%d err=%v", graphs, calls, err)
	}
}
