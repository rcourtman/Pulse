package truenas

import (
	"bytes"
	"encoding/json"
	"testing"
)

func FuzzReportingRowsStayEncodable(f *testing.F) {
	f.Add([]byte(`[1707400000, 5.5]`))
	f.Add([]byte(`["2024-02-08T12:00:00Z", {"usage": "NaN"}]`))
	f.Add([]byte(`{"time": {"$date": 1707400000000000}, "usage": "1e308"}`))
	f.Add([]byte(`{"timestamp": -1e300, "value": null}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.UseNumber()
		var raw any
		if decoder.Decode(&raw) != nil {
			return
		}
		at, values, ok := parseReportingSeriesValues(raw, []string{"usage"})
		if ok {
			if _, err := json.Marshal(map[string]any{"at": at, "values": values}); err != nil {
				t.Fatalf("encode %s: %v", data, err)
			}
		}
		if _, err := json.Marshal([]any{parseDiskTemperatures(raw), parseDiskTemperatureAggregates(raw, 7), decodePoolTopology(data), extractAppLogLines(raw)}); err != nil {
			t.Fatalf("encode %s: %v", data, err)
		}
		_, _ = parseBoolFromAny(data)
		_, _ = parseTextResponseField(data)
	})
}
