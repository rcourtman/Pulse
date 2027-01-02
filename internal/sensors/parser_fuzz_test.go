package sensors

import (
	"encoding/json"
	"testing"
)

// The JSON comes from `sensors -j` and wrapper scripts on monitored machines.
func FuzzParseStaysEncodable(f *testing.F) {
	f.Add(`{"coretemp-isa-0000":{"Package id 0":{"temp1_input":45.0,"temp1_max":80},"Core 0":{"temp2_input":"43"}},"nvme-pci-0100":{"Composite":{"temp1_input":38.9}}}`)
	f.Add(`{"amdgpu-pci-0300":{"edge":{"temp1_input":"NaN"},"fan1":{"fan1_input":1e308},"PPT":{"power1_average":"Inf"}}}`)
	f.Add(`{"k10temp-pci-00c3":{"Tctl":{"temp1_input":-1e999}},"x":null,"y":[1]}`)
	f.Fuzz(func(t *testing.T, raw string) {
		data, err := Parse(raw)
		if err != nil {
			return
		}
		if _, err := json.Marshal(data); err != nil {
			t.Fatalf("encode %q: %v", raw, err)
		}
	})
}
