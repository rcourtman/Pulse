package sensors

import (
	"context"
	"os"
	"testing"
)

// The broken documents follow print_chip_json in lm-sensors 3.5.0 and 3.6.0.
func TestCollectLocalReadsMalformedLmSensorsJSON(t *testing.T) {
	const cpu = `   "coretemp-isa-0000":{
      "Adapter": "ISA adapter",
      "Package id 0":{
         "temp1_input": 45.000
      }
   }`
	for name, chip := range map[string]string{
		"chip without features (3.6.0)": `   "BAT0-acpi-0":{
      "Adapter": "ACPI interface",
   },
`,
		"unreadable first input (3.5.0)": `   "ath10k_hwmon-pci-0300":{
      "Adapter": "PCI adapter",
      "temp1":{
,
         "temp1_crit": 90.000
      }
   },
`,
		"not a number": `   "nct6798-isa-0290":{
      "Adapter": "ISA, {\"adapter,}",
      "intrusion0":{
         "intrusion0_alarm": nan
      },
      "in0":{
         "in0_input": -nan
      }
   },
`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeScript(t, dir, "sensors", "#!/bin/sh\ncat <<'EOF'\n{\n"+chip+cpu+"\n}\nEOF\n")
			t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
			useTestSysfsRoots(t)
			output, err := CollectLocal(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			data, err := Parse(output)
			if err != nil {
				t.Fatalf("one chip lost every temperature: %v", err)
			}
			if data.CPUPackage != 45 {
				t.Fatalf("CPU temperature = %v, want 45", data.CPUPackage)
			}
		})
	}
}
