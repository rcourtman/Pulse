package sensors

import "testing"

// A board with a Super I/O chip lists its CPU socket sensor next to the CPU's
// own. Chips come out of a map, so each case is parsed often enough to see any
// order dependence.
func TestParseCPUTemperatureDoesNotDependOnChipOrder(t *testing.T) {
	for name, tc := range map[string]struct {
		json string
		want float64
	}{
		"Intel package over a floating CPUTIN": {`{
			"coretemp-isa-0000":{"Package id 0":{"temp1_input":45},"Core 0":{"temp2_input":43}},
			"nct6798-isa-0290":{"SYSTIN":{"temp1_input":33},"CPUTIN":{"temp2_input":109.5}}}`, 45},
		"AMD Tctl over CPUTIN": {`{
			"k10temp-pci-00c3":{"Tctl":{"temp1_input":52}},
			"nct6687-isa-0a20":{"CPU Temperature":{"temp1_input":38}},
			"acpitz-acpi-0":{"temp1":{"temp1_input":16.8}}}`, 52},
		"hotter of two sockets": {`{
			"coretemp-isa-0000":{"Package id 0":{"temp1_input":45},"Core 0":{"temp2_input":43}},
			"coretemp-isa-0001":{"Package id 1":{"temp1_input":71},"Core 0":{"temp2_input":70}}}`, 71},
		"Raspberry Pi 5 SoC over its I/O chip": {`{
			"cpu_thermal-virtual-0":{"temp1":{"temp1_input":61}},
			"rp1_adc-isa-0000":{"temp1":{"temp1_input":48}}}`, 61},
		"CPUTIN over the board's other CPU label": {`{
			"nct6798-isa-0290":{"CPUTIN":{"temp2_input":41},"PCH_CPU_TEMP":{"temp9_input":57}}}`, 41},
	} {
		t.Run(name, func(t *testing.T) {
			for range 50 {
				data, err := Parse(tc.json)
				if err != nil {
					t.Fatal(err)
				}
				if data.CPUPackage != tc.want {
					t.Fatalf("CPU temperature = %v, want %v every time", data.CPUPackage, tc.want)
				}
				if core, ok := data.Cores["Core 0"]; ok && name == "hotter of two sockets" && core != 70 {
					t.Fatalf("Core 0 = %v, want 70 every time", core)
				}
			}
		})
	}
}
