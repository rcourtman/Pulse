package kubernetes

import (
	"encoding/json"
	"testing"
)

func TestPodUsageMeasurementPresence(t *testing.T) {
	for _, tc := range []struct {
		name, fields string
		cpu, memory  bool
	}{
		{"missing", "", false, false},
		{"empty legacy object", `,"usage":{}`, false, false},
		{"network only", `,"usage":{"networkRxBytes":99}`, false, false},
		{"storage only", `,"usage":{"ephemeralStorageUsedBytes":9}`, false, false},
		{"legacy paired readings", `,"usage":{"cpuMilliCores":150,"memoryBytes":100}`, true, true},
		{"legacy idle CPU", `,"usage":{"memoryBytes":100}`, true, true},
		{"legacy CPU only", `,"usage":{"cpuMilliCores":150}`, true, false},
		{"explicit missing CPU", `,"usage":{"memoryBytes":100,"cpuMilliCoresPresent":false}`, false, true},
		{"numeric CPU zero", `,"usage":{"cpuMilliCores":0}`, true, false},
		{"numeric memory zero", `,"usage":{"memoryBytes":0}`, false, true},
		{"measured zeros", `,"usage":{"cpuMilliCoresPresent":true,"memoryBytesPresent":true}`, true, true},
		{"network plus idle CPU", `,"usage":{"networkRxBytes":99,"cpuMilliCoresPresent":true}`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(`{"pods":[{"name":"api","namespace":"apps"` + tc.fields + `}]}`)
			for range 2 {
				var report Report
				if err := json.Unmarshal(raw, &report); err != nil {
					t.Fatal(err)
				}
				cpu, mem := report.Pods[0].Usage.MeasurementPresence()
				if cpu != tc.cpu || mem != tc.memory {
					t.Fatalf("%s: cpu=%t memory=%t, want %t %t", raw, cpu, mem, tc.cpu, tc.memory)
				}
				var err error
				raw, err = json.Marshal(report)
				if err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
