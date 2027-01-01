//go:build !windows

package hostagent

import (
	"encoding/json"
	"math"
	"testing"
)

func smartctlIntPtr(value int) *int { return &value }

func TestDetectDiskType(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		data     smartctlJSON
		expected string
	}{
		{
			name: "NVMe protocol",
			data: smartctlJSON{
				Device: struct {
					Name     string `json:"name"`
					Type     string `json:"type"`
					Protocol string `json:"protocol"`
				}{
					Protocol: "NVMe",
				},
			},
			expected: "nvme",
		},
		{
			name: "SAS protocol",
			data: smartctlJSON{
				Device: struct {
					Name     string `json:"name"`
					Type     string `json:"type"`
					Protocol string `json:"protocol"`
				}{
					Protocol: "SAS",
				},
			},
			expected: "sas",
		},
		{
			name: "SATA protocol",
			data: smartctlJSON{
				Device: struct {
					Name     string `json:"name"`
					Type     string `json:"type"`
					Protocol string `json:"protocol"`
				}{
					Protocol: "ATA",
				},
			},
			expected: "sata",
		},
		{
			name: "NVMe device type fallback",
			data: smartctlJSON{
				Device: struct {
					Name     string `json:"name"`
					Type     string `json:"type"`
					Protocol string `json:"protocol"`
				}{
					Type:     "nvme",
					Protocol: "",
				},
			},
			expected: "nvme",
		},
		{
			name: "SCSI protocol with SAS transport descriptor",
			data: func() smartctlJSON {
				var data smartctlJSON
				data.Device.Protocol = "SCSI"
				data.SCSITransportProtocol.Name = "SAS (SPL-4)"
				return data
			}(),
			expected: "sas",
		},
		{
			name: "SCSI protocol without transport descriptor stays scsi",
			data: func() smartctlJSON {
				var data smartctlJSON
				data.Device.Protocol = "SCSI"
				return data
			}(),
			expected: "scsi",
		},
		{
			name: "Empty leaves type undecided for refinement",
			data: smartctlJSON{
				Device: struct {
					Name     string `json:"name"`
					Type     string `json:"type"`
					Protocol string `json:"protocol"`
				}{},
			},
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := detectDiskType(tt.data)
			if result != tt.expected {
				t.Errorf("detectDiskType() = %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestFormatWWN(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		naa      uint64
		oui      uint64
		id       uint64
		expected string
	}{
		{
			name:     "Standard WWN",
			naa:      5,
			oui:      0x000c50,
			id:       0x123456789abc,
			expected: "5-c50-123456789abc",
		},
		{
			name:     "Zero values",
			naa:      0,
			oui:      0,
			id:       0,
			expected: "0-0-0",
		},
		{
			name:     "Simple values",
			naa:      5,
			oui:      1234,
			id:       5678,
			expected: "5-4d2-162e",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := formatWWN(tt.naa, tt.oui, tt.id)
			if result != tt.expected {
				t.Errorf("formatWWN(%d, %d, %d) = %q, want %q", tt.naa, tt.oui, tt.id, result, tt.expected)
			}
		})
	}
}

func TestDiskSMARTStruct(t *testing.T) {
	t.Parallel()
	// Verify struct can be properly created
	disk := DiskSMART{
		Device:      "sda",
		Model:       "Samsung SSD 870 EVO 1TB",
		Serial:      "S123456789",
		WWN:         "5-abc-123",
		Type:        "sata",
		Temperature: 35,
		Health:      "PASSED",
		Standby:     false,
	}

	if disk.Device != "sda" {
		t.Errorf("unexpected Device: %s", disk.Device)
	}
	if disk.Temperature != 35 {
		t.Errorf("unexpected Temperature: %d", disk.Temperature)
	}
	if disk.Health != "PASSED" {
		t.Errorf("unexpected Health: %s", disk.Health)
	}
}

func TestSmartctlJSONParsing(t *testing.T) {
	t.Parallel()
	// Test parsing the smartctlJSON struct
	data := smartctlJSON{
		ModelName:    "Samsung SSD 870 EVO 1TB",
		SerialNumber: "S123456789",
	}
	data.Device.Name = "/dev/sda"
	data.Device.Protocol = "ATA"
	data.SmartStatus = &struct {
		Passed bool `json:"passed"`
	}{Passed: true}
	data.Temperature.Current = 35

	if data.ModelName != "Samsung SSD 870 EVO 1TB" {
		t.Errorf("unexpected ModelName: %s", data.ModelName)
	}
	if data.SmartStatus == nil || data.SmartStatus.Passed != true {
		t.Errorf("expected Passed to be true")
	}
	if data.Temperature.Current != 35 {
		t.Errorf("unexpected Temperature: %d", data.Temperature.Current)
	}
}

func TestNVMeTemperatureFallback(t *testing.T) {
	t.Parallel()
	// Test that NVMe temperature is extracted from the correct location
	data := smartctlJSON{
		Device: struct {
			Name     string `json:"name"`
			Type     string `json:"type"`
			Protocol string `json:"protocol"`
		}{
			Protocol: "NVMe",
		},
	}
	data.NVMeSmartHealthInformationLog = &nvmeSmartHealthInformationLogJSON{Temperature: 42}

	// Verify the type detection
	diskType := detectDiskType(data)
	if diskType != "nvme" {
		t.Errorf("expected nvme, got %s", diskType)
	}

	// Verify NVMe temp location is populated
	if data.NVMeSmartHealthInformationLog == nil || data.NVMeSmartHealthInformationLog.Temperature != 42 {
		t.Errorf("NVMe temperature not set correctly")
	}
}

func TestParseSMARTAttributes_SATA(t *testing.T) {
	t.Parallel()
	data := &smartctlJSON{}
	data.ATASmartAttributes.Table = []struct {
		ID     int    `json:"id"`
		Name   string `json:"name"`
		Value  int    `json:"value"`
		Worst  int    `json:"worst"`
		Thresh int    `json:"thresh"`
		Raw    struct {
			Value  int64  `json:"value"`
			String string `json:"string"`
		} `json:"raw"`
	}{
		{ID: 5, Name: "Reallocated_Sector_Ct", Raw: struct {
			Value  int64  `json:"value"`
			String string `json:"string"`
		}{Value: 3}},
		{ID: 9, Name: "Power_On_Hours", Raw: struct {
			Value  int64  `json:"value"`
			String string `json:"string"`
		}{Value: 12345}},
		{ID: 12, Name: "Power_Cycle_Count", Raw: struct {
			Value  int64  `json:"value"`
			String string `json:"string"`
		}{Value: 42}},
		{ID: 197, Name: "Current_Pending_Sector", Raw: struct {
			Value  int64  `json:"value"`
			String string `json:"string"`
		}{Value: 0}},
		{ID: 198, Name: "Offline_Uncorrectable", Raw: struct {
			Value  int64  `json:"value"`
			String string `json:"string"`
		}{Value: 1}},
		{ID: 199, Name: "UDMA_CRC_Error_Count", Raw: struct {
			Value  int64  `json:"value"`
			String string `json:"string"`
		}{Value: 7}},
	}

	attrs := parseSMARTAttributes(data, "sata")
	if attrs == nil {
		t.Fatal("expected non-nil attributes for SATA disk with data")
	}
	if attrs.PowerOnHours == nil || *attrs.PowerOnHours != 12345 {
		t.Errorf("PowerOnHours: got %v, want 12345", attrs.PowerOnHours)
	}
	if attrs.PowerCycles == nil || *attrs.PowerCycles != 42 {
		t.Errorf("PowerCycles: got %v, want 42", attrs.PowerCycles)
	}
	if attrs.ReallocatedSectors == nil || *attrs.ReallocatedSectors != 3 {
		t.Errorf("ReallocatedSectors: got %v, want 3", attrs.ReallocatedSectors)
	}
	if attrs.PendingSectors == nil || *attrs.PendingSectors != 0 {
		t.Errorf("PendingSectors: got %v, want 0", attrs.PendingSectors)
	}
	if attrs.OfflineUncorrectable == nil || *attrs.OfflineUncorrectable != 1 {
		t.Errorf("OfflineUncorrectable: got %v, want 1", attrs.OfflineUncorrectable)
	}
	if attrs.UDMACRCErrors == nil || *attrs.UDMACRCErrors != 7 {
		t.Errorf("UDMACRCErrors: got %v, want 7", attrs.UDMACRCErrors)
	}
	// NVMe fields should be nil
	if attrs.PercentageUsed != nil {
		t.Errorf("PercentageUsed should be nil for SATA disk")
	}
	if attrs.AvailableSpare != nil {
		t.Errorf("AvailableSpare should be nil for SATA disk")
	}
}

func TestParseSMARTAttributes_NVMe(t *testing.T) {
	t.Parallel()
	data := &smartctlJSON{}
	data.NVMeSmartHealthInformationLog = &nvmeSmartHealthInformationLogJSON{
		PowerOnHours:    json.RawMessage("5000"),
		PowerCycles:     json.RawMessage("100"),
		PercentageUsed:  smartctlIntPtr(5),
		AvailableSpare:  smartctlIntPtr(100),
		MediaErrors:     json.RawMessage("0"),
		UnsafeShutdowns: json.RawMessage("12"),
	}

	attrs := parseSMARTAttributes(data, "nvme")
	if attrs == nil {
		t.Fatal("expected non-nil attributes for NVMe disk")
	}
	if attrs.PowerOnHours == nil || *attrs.PowerOnHours != 5000 {
		t.Errorf("PowerOnHours: got %v, want 5000", attrs.PowerOnHours)
	}
	if attrs.PowerCycles == nil || *attrs.PowerCycles != 100 {
		t.Errorf("PowerCycles: got %v, want 100", attrs.PowerCycles)
	}
	if attrs.PercentageUsed == nil || *attrs.PercentageUsed != 5 {
		t.Errorf("PercentageUsed: got %v, want 5", attrs.PercentageUsed)
	}
	if attrs.AvailableSpare == nil || *attrs.AvailableSpare != 100 {
		t.Errorf("AvailableSpare: got %v, want 100", attrs.AvailableSpare)
	}
	if attrs.MediaErrors == nil || *attrs.MediaErrors != 0 {
		t.Errorf("MediaErrors: got %v, want 0", attrs.MediaErrors)
	}
	if attrs.UnsafeShutdowns == nil || *attrs.UnsafeShutdowns != 12 {
		t.Errorf("UnsafeShutdowns: got %v, want 12", attrs.UnsafeShutdowns)
	}
	// SATA fields should be nil
	if attrs.ReallocatedSectors != nil {
		t.Errorf("ReallocatedSectors should be nil for NVMe disk")
	}
}

func TestParseSMARTAttributes_PartialData(t *testing.T) {
	t.Parallel()
	// SATA disk with only power-on hours — other attributes missing
	data := &smartctlJSON{}
	data.ATASmartAttributes.Table = []struct {
		ID     int    `json:"id"`
		Name   string `json:"name"`
		Value  int    `json:"value"`
		Worst  int    `json:"worst"`
		Thresh int    `json:"thresh"`
		Raw    struct {
			Value  int64  `json:"value"`
			String string `json:"string"`
		} `json:"raw"`
	}{
		{ID: 9, Name: "Power_On_Hours", Raw: struct {
			Value  int64  `json:"value"`
			String string `json:"string"`
		}{Value: 100}},
	}

	attrs := parseSMARTAttributes(data, "sata")
	if attrs == nil {
		t.Fatal("expected non-nil attributes")
	}
	if attrs.PowerOnHours == nil || *attrs.PowerOnHours != 100 {
		t.Errorf("PowerOnHours: got %v, want 100", attrs.PowerOnHours)
	}
	if attrs.ReallocatedSectors != nil {
		t.Errorf("ReallocatedSectors should be nil when not in table")
	}
	if attrs.PendingSectors != nil {
		t.Errorf("PendingSectors should be nil when not in table")
	}
}

func TestParseSMARTAttributes_Standby(t *testing.T) {
	t.Parallel()
	// No data at all — simulates standby or no SMART support
	data := &smartctlJSON{}
	attrs := parseSMARTAttributes(data, "sata")
	if attrs != nil {
		t.Errorf("expected nil attributes for empty data, got %+v", attrs)
	}

	attrs = parseSMARTAttributes(data, "nvme")
	if attrs != nil {
		t.Errorf("expected nil attributes for empty NVMe data, got %+v", attrs)
	}
}

func TestParseSMARTAttributes_NVMeZeroValuesWhenLogPresent(t *testing.T) {
	t.Parallel()
	data := &smartctlJSON{
		NVMeSmartHealthInformationLog: &nvmeSmartHealthInformationLogJSON{
			PowerOnHours:    json.RawMessage("0"),
			PowerCycles:     json.RawMessage("0"),
			PercentageUsed:  smartctlIntPtr(0),
			AvailableSpare:  smartctlIntPtr(0),
			MediaErrors:     json.RawMessage("0"),
			UnsafeShutdowns: json.RawMessage("0"),
		},
	}

	attrs := parseSMARTAttributes(data, "nvme")
	if attrs == nil {
		t.Fatal("expected non-nil attributes when NVMe log is present")
	}
	if attrs.PowerOnHours == nil || *attrs.PowerOnHours != 0 {
		t.Errorf("PowerOnHours: got %v, want 0", attrs.PowerOnHours)
	}
	if attrs.PowerCycles == nil || *attrs.PowerCycles != 0 {
		t.Errorf("PowerCycles: got %v, want 0", attrs.PowerCycles)
	}
	if attrs.PercentageUsed == nil || *attrs.PercentageUsed != 0 {
		t.Errorf("PercentageUsed: got %v, want 0", attrs.PercentageUsed)
	}
	if attrs.AvailableSpare == nil || *attrs.AvailableSpare != 0 {
		t.Errorf("AvailableSpare: got %v, want 0", attrs.AvailableSpare)
	}
	if attrs.MediaErrors == nil || *attrs.MediaErrors != 0 {
		t.Errorf("MediaErrors: got %v, want 0", attrs.MediaErrors)
	}
	if attrs.UnsafeShutdowns == nil || *attrs.UnsafeShutdowns != 0 {
		t.Errorf("UnsafeShutdowns: got %v, want 0", attrs.UnsafeShutdowns)
	}
}

func TestParseSMARTOutputKeepsReadingsWithWideNVMeCounters(t *testing.T) {
	t.Parallel()
	payload := []byte(`{
		"device": {"protocol": "NVMe"},
		"smart_status": {"passed": true},
		"nvme_smart_health_information_log": {
			"temperature": 42,
			"available_spare": 100,
			"percentage_used": 28,
			"media_errors": 4278320775770274230051373318144,
			"media_errors_s": "4278320775770274230051373318144",
			"power_on_hours": 9223372036854775808,
			"unsafe_shutdowns": 18446744073709551615,
			"power_cycles": 340282366920938463463374607431768211455
		}
	}`)
	disk, err := parseSMARTOutput(payload, smartctlTarget{Path: "/dev/nvme0n1"})
	if err != nil || disk.Health != "PASSED" || disk.Temperature != 42 {
		t.Fatalf("expected structured SMART health and temperature, got %+v, %v", disk, err)
	}
	attrs := disk.Attributes
	if attrs == nil || attrs.PercentageUsed == nil || *attrs.PercentageUsed != 28 ||
		attrs.AvailableSpare == nil || *attrs.AvailableSpare != 100 {
		t.Fatalf("expected wear and spare readings, got %+v", attrs)
	}
	for name, counter := range map[string]*int64{
		"media errors": attrs.MediaErrors, "power-on hours": attrs.PowerOnHours,
		"unsafe shutdowns": attrs.UnsafeShutdowns, "power cycles": attrs.PowerCycles,
	} {
		if counter == nil || *counter != math.MaxInt64 {
			t.Errorf("%s: expected saturation at the report limit, got %v", name, counter)
		}
	}
}

func TestParseSMARTOutputIgnoresInvalidNVMeCounterValues(t *testing.T) {
	t.Parallel()
	payload := []byte(`{
		"device": {"protocol": "NVMe"},
		"smart_status": {"passed": true},
		"nvme_smart_health_information_log": {
			"temperature": 42,
			"media_errors": 9223372036854775808.5,
			"unsafe_shutdowns": -3,
			"power_cycles": {"invalid": true},
			"power_on_hours": null
		}
	}`)
	disk, err := parseSMARTOutput(payload, smartctlTarget{Path: "/dev/nvme0n1"})
	if err != nil || disk.Health != "PASSED" || disk.Temperature != 42 || disk.Attributes != nil {
		t.Fatalf("invalid counters should be absent without affecting health and temperature: %+v, %v", disk, err)
	}
}

func TestParseSMARTOutputStandbyPowerMode(t *testing.T) {
	t.Parallel()
	payload := smartctlJSON{
		ModelName:    "WDC WD40EFRX",
		SerialNumber: "WD-123",
		PowerMode:    smartctlPowerModeJSON{Name: "STANDBY"},
	}
	payload.Device.Protocol = "ATA"

	out, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}

	result, err := parseSMARTOutput(out, smartctlTarget{Path: "/dev/ada0"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("expected result")
	}
	if !result.Standby {
		t.Fatalf("expected standby result, got %#v", result)
	}
	if result.Model != "WDC WD40EFRX" || result.Serial != "WD-123" {
		t.Fatalf("expected model/serial to be preserved, got %#v", result)
	}
}

func TestParseSMARTOutputUsesATASCTTemperature(t *testing.T) {
	t.Parallel()
	payload := smartctlJSON{
		ModelName:    "WDC WD40EFRX",
		SerialNumber: "WD-456",
	}
	payload.Device.Protocol = "ATA"
	payload.SmartStatus = &struct {
		Passed bool `json:"passed"`
	}{Passed: true}
	payload.ATASCTStatus.Current.Value = 41

	out, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}

	result, err := parseSMARTOutput(out, smartctlTarget{Path: "/dev/ada0"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("expected result")
	}
	if result.Temperature != 41 {
		t.Fatalf("expected SCT temperature 41, got %#v", result)
	}
}

func TestParseSMARTOutputFallsBackToOriginalTextTemperature(t *testing.T) {
	t.Parallel()
	payload := smartctlJSON{
		ModelName:    "WDC WD40EFRX",
		SerialNumber: "WD-789",
	}
	payload.Device.Protocol = "ATA"
	payload.SmartStatus = &struct {
		Passed bool `json:"passed"`
	}{Passed: true}
	payload.Smartctl.Output = []string{
		"=== START OF READ SMART DATA SECTION ===",
		"194 Temperature_Celsius     0x0022   120   099   000    Old_age   Always       -       37 (Min/Max 20/45)",
	}

	out, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}

	result, err := parseSMARTOutput(out, smartctlTarget{Path: "/dev/ada0"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("expected result")
	}
	if result.Temperature != 37 {
		t.Fatalf("expected text-fallback temperature 37, got %#v", result)
	}
	if result.Model != "WDC WD40EFRX" || result.Serial != "WD-789" || result.Health != "PASSED" {
		t.Fatalf("expected model/serial/health to be preserved, got %#v", result)
	}
}

func TestParseSMARTOutputHandlesSASDrive(t *testing.T) {
	t.Parallel()
	payload := []byte(`{
		"device": {"name": "/dev/sda", "type": "scsi", "protocol": "SCSI"},
		"scsi_transport_protocol": {"name": "SAS (SPL-4)"},
		"model_name": "SEAGATE ST18000NM019J",
		"serial_number": "ZR5DQ4N30000W317UKPL",
		"user_capacity": {"bytes": 18000207937536},
		"smart_status": {"passed": true},
		"temperature": {"current": 34},
		"power_on_time": {"hours": 16951},
		"scsi_grown_defect_list": 0
	}`)

	result, err := parseSMARTOutput(payload, smartctlTarget{Path: "/dev/sda"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("expected result")
	}
	if result.Type != "sas" {
		t.Fatalf("expected type sas, got %#v", result)
	}
	if result.Health != "PASSED" {
		t.Fatalf("expected health PASSED, got %#v", result)
	}
	if result.Serial != "ZR5DQ4N30000W317UKPL" {
		t.Fatalf("expected smartctl serial, got %#v", result)
	}
	if result.Temperature != 34 {
		t.Fatalf("expected temperature 34, got %#v", result)
	}
	if result.Attributes == nil {
		t.Fatalf("expected SCSI attributes, got %#v", result)
	}
	if result.Attributes.PowerOnHours == nil || *result.Attributes.PowerOnHours != 16951 {
		t.Fatalf("expected power-on hours 16951, got %#v", result.Attributes)
	}
	if result.Attributes.ReallocatedSectors == nil || *result.Attributes.ReallocatedSectors != 0 {
		t.Fatalf("expected grown defect count 0, got %#v", result.Attributes)
	}
}

func TestParseSMARTOutputUsesTextTransportForSCSIProtocol(t *testing.T) {
	t.Parallel()
	payload := []byte(`{
		"device": {"name": "/dev/sda", "type": "scsi", "protocol": "SCSI"},
		"model_name": "SEAGATE ST18000NM019J",
		"serial_number": "ZR5DQ4N30000W317UKPL",
		"smart_status": {"passed": true},
		"temperature": {"current": 34},
		"smartctl": {"output": ["Transport protocol:   SAS (SPL-4)", "SMART Health Status: OK"]}
	}`)

	result, err := parseSMARTOutput(payload, smartctlTarget{Path: "/dev/sda"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("expected result")
	}
	if result.Type != "sas" {
		t.Fatalf("expected text transport to refine scsi to sas, got %#v", result)
	}
}

func TestParseSMARTOutputRejectsOutOfRangeATARawTemperature(t *testing.T) {
	t.Parallel()
	payload := []byte(`{
		"device": {"protocol": "ATA"},
		"model_name": "WDC WD40EFRX",
		"serial_number": "WD-999",
		"smart_status": {"passed": true},
		"ata_smart_attributes": {
			"table": [{
				"id": 194,
				"name": "Temperature_Celsius",
				"raw": {"value": 9223372036854775807, "string": "9223372036854775807"}
			}]
		}
	}`)

	result, err := parseSMARTOutput(payload, smartctlTarget{Path: "/dev/ada0"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("expected result")
	}
	if result.Temperature != 0 {
		t.Fatalf("expected out-of-range ATA raw temperature to be ignored, got %#v", result)
	}
}

func TestParseSMARTOutputFallsBackToPlainTextOutput(t *testing.T) {
	t.Parallel()
	output := []byte(`
=== START OF INFORMATION SECTION ===
Device Model:     WDC WD40EFRX
Serial Number:    WD-123
SMART overall-health self-assessment test result: PASSED
Current Temperature:                    39 C
`)

	result, err := parseSMARTOutput(output, smartctlTarget{Path: "/dev/ada0"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("expected result")
	}
	if result.Model != "WDC WD40EFRX" || result.Serial != "WD-123" {
		t.Fatalf("expected text model/serial, got %#v", result)
	}
	if result.Health != "PASSED" || result.Temperature != 39 {
		t.Fatalf("expected text-fallback health/temp, got %#v", result)
	}
	if result.Type != "sata" {
		t.Fatalf("expected sata fallback type, got %#v", result)
	}
}

func TestParseSMARTOutputParsesCurrentDriveTemperature(t *testing.T) {
	t.Parallel()
	// OPNsense/pfSense smartctl emits "Current Drive Temperature" rather than
	// "Current Temperature"; both must parse.
	output := []byte(`
=== START OF INFORMATION SECTION ===
Device Model:     WDC WD40EFRX
Serial Number:    WD-456
SMART overall-health self-assessment test result: PASSED
Current Drive Temperature:     41 C
`)

	result, err := parseSMARTOutput(output, smartctlTarget{Path: "/dev/ada0"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("expected result")
	}
	if result.Temperature != 41 {
		t.Fatalf("expected 'Current Drive Temperature' to parse as 41, got %#v", result)
	}
}

func TestMatchesDeviceExclude(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		deviceName string
		devicePath string
		patterns   []string
		expected   bool
	}{
		{
			name:       "exact match on name",
			deviceName: "sda",
			devicePath: "/dev/sda",
			patterns:   []string{"sda"},
			expected:   true,
		},
		{
			name:       "exact match on full path",
			deviceName: "sda",
			devicePath: "/dev/sda",
			patterns:   []string{"/dev/sda"},
			expected:   true,
		},
		{
			name:       "no match",
			deviceName: "sdb",
			devicePath: "/dev/sdb",
			patterns:   []string{"sda"},
			expected:   false,
		},
		{
			name:       "prefix pattern on name",
			deviceName: "nvme0n1",
			devicePath: "/dev/nvme0n1",
			patterns:   []string{"nvme*"},
			expected:   true,
		},
		{
			name:       "prefix pattern on path",
			deviceName: "nvme0n1",
			devicePath: "/dev/nvme0n1",
			patterns:   []string{"/dev/nvme*"},
			expected:   true,
		},
		{
			name:       "contains pattern",
			deviceName: "sdcache1",
			devicePath: "/dev/sdcache1",
			patterns:   []string{"*cache*"},
			expected:   true,
		},
		{
			name:       "contains pattern no match",
			deviceName: "sda",
			devicePath: "/dev/sda",
			patterns:   []string{"*cache*"},
			expected:   false,
		},
		{
			name:       "empty patterns",
			deviceName: "sda",
			devicePath: "/dev/sda",
			patterns:   []string{},
			expected:   false,
		},
		{
			name:       "nil patterns",
			deviceName: "sda",
			devicePath: "/dev/sda",
			patterns:   nil,
			expected:   false,
		},
		{
			name:       "multiple patterns first matches",
			deviceName: "sda",
			devicePath: "/dev/sda",
			patterns:   []string{"sda", "sdb"},
			expected:   true,
		},
		{
			name:       "multiple patterns second matches",
			deviceName: "sdb",
			devicePath: "/dev/sdb",
			patterns:   []string{"sda", "sdb"},
			expected:   true,
		},
		{
			name:       "whitespace trimmed",
			deviceName: "sda",
			devicePath: "/dev/sda",
			patterns:   []string{"  sda  "},
			expected:   true,
		},
		{
			name:       "empty pattern ignored",
			deviceName: "sda",
			devicePath: "/dev/sda",
			patterns:   []string{"", "   ", "sdb"},
			expected:   false,
		},
		{
			name:       "sd prefix pattern",
			deviceName: "sdc",
			devicePath: "/dev/sdc",
			patterns:   []string{"sd*"},
			expected:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := matchesDeviceExclude(tt.deviceName, tt.devicePath, tt.patterns)
			if result != tt.expected {
				t.Errorf("matchesDeviceExclude(%q, %q, %v) = %t, want %t",
					tt.deviceName, tt.devicePath, tt.patterns, result, tt.expected)
			}
		})
	}
}

func TestParseRawValue(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		str      string
		value    int64
		expected int64
	}{
		{"plain number", "16951", 150323855943, 16951},
		{"seagate power-on hours", "16951 (223 173 0)", 150323855943, 16951},
		{"simple value matches", "12345", 12345, 12345},
		{"empty string fallback", "", 42, 42},
		{"whitespace only fallback", "   ", 42, 42},
		{"zero", "0", 999, 0},
		{"non-numeric fallback", "unknown", 77, 77},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseRawValue(tt.str, tt.value)
			if got != tt.expected {
				t.Errorf("parseRawValue(%q, %d) = %d, want %d", tt.str, tt.value, got, tt.expected)
			}
		})
	}
}

func TestParseSMARTAttributes_SeagateRawValues(t *testing.T) {
	t.Parallel()
	// Seagate drives pack vendor-specific data in upper bytes of the 48-bit raw
	// value, making raw.value huge. raw.string contains the correct interpretation.
	data := &smartctlJSON{}
	data.ATASmartAttributes.Table = []struct {
		ID     int    `json:"id"`
		Name   string `json:"name"`
		Value  int    `json:"value"`
		Worst  int    `json:"worst"`
		Thresh int    `json:"thresh"`
		Raw    struct {
			Value  int64  `json:"value"`
			String string `json:"string"`
		} `json:"raw"`
	}{
		{ID: 9, Name: "Power_On_Hours", Raw: struct {
			Value  int64  `json:"value"`
			String string `json:"string"`
		}{Value: 150323855943, String: "16951 (223 173 0)"}},
		{ID: 12, Name: "Power_Cycle_Count", Raw: struct {
			Value  int64  `json:"value"`
			String string `json:"string"`
		}{Value: 94, String: "94"}},
	}

	attrs := parseSMARTAttributes(data, "sata")
	if attrs == nil {
		t.Fatal("expected non-nil attributes")
	}
	if attrs.PowerOnHours == nil || *attrs.PowerOnHours != 16951 {
		t.Errorf("PowerOnHours: got %v, want 16951 (should parse from raw.string, not raw.value)", attrs.PowerOnHours)
	}
	if attrs.PowerCycles == nil || *attrs.PowerCycles != 94 {
		t.Errorf("PowerCycles: got %v, want 94", attrs.PowerCycles)
	}
}

func TestParseSMARTOutputIgnoresUntrackedNVMeSpare(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		log  string
		want *int
	}{
		"no spare kept":        {`"available_spare": 0, "available_spare_threshold": 0`, nil},
		"spare used up":        {`"available_spare": 0, "available_spare_threshold": 10`, new(int)},
		"no threshold printed": {`"available_spare": 0`, new(int)},
	} {
		t.Run(name, func(t *testing.T) {
			payload := []byte(`{"device": {"protocol": "NVMe"}, "smart_status": {"passed": true},
				"nvme_smart_health_information_log": {"temperature": 30, "percentage_used": 1, ` + tc.log + `}}`)
			disk, err := parseSMARTOutput(payload, smartctlTarget{Path: "/dev/nvme0n1"})
			if err != nil || disk.Attributes == nil || disk.Attributes.PercentageUsed == nil {
				t.Fatalf("parse = %+v, %v", disk, err)
			}
			got := disk.Attributes.AvailableSpare
			if (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
				t.Fatalf("AvailableSpare = %v, want %v", got, tc.want)
			}
		})
	}
}

// smartctl before 7.0 has no JSON, so a failing SAS disk is known only by this
// line. The wording is that of scsiGetIEString in smartmontools.
func TestParseSMARTHealthTextSCSI(t *testing.T) {
	for line, want := range map[string]string{
		"SMART Health Status: OK": "PASSED",
		"SMART Health Status: FAILURE PREDICTION THRESHOLD EXCEEDED [asc=5d, ascq=0]":                "FAILED",
		"SMART Health Status: HARDWARE IMPENDING FAILURE DATA ERROR RATE TOO HIGH [asc=5d, ascq=12]": "FAILED",
		"SMART Health Status: FAILURE PREDICTION THRESHOLD EXCEEDED (FALSE) [asc=5d, ascq=ff]":       "",
		"SMART overall-health self-assessment test result: PASSED":                                   "PASSED",
		"SMART overall-health self-assessment test result: FAILED!":                                  "FAILED",
		"SMART overall-health self-assessment test result: UNKNOWN!":                                 "",
	} {
		if got := parseSMARTTextFallback(line).Health; got != want {
			t.Errorf("%q: health = %q, want %q", line, got, want)
		}
	}
}

// smartctl 7.4 renamed the SAS SSD endurance field (scsiPrintSSMedia).
func TestParseSMARTOutputReadsSASEnduranceOfEachVersion(t *testing.T) {
	for version, field := range map[string]string{
		"7.0 to 7.3": `"scsi_percentage_used_endurance_indicator": 93`,
		"7.4":        `"endurance_used": {"current_percent": 93}`,
	} {
		t.Run(version, func(t *testing.T) {
			disk, err := parseSMARTOutput([]byte(`{
				"device": {"name": "/dev/sdb", "type": "scsi", "protocol": "SCSI"},
				"scsi_transport_protocol": {"name": "SAS (SPL-4)", "value": 6},
				"smart_status": {"passed": true},
				"temperature": {"current": 34},
				`+field+`}`), smartctlTarget{Path: "/dev/sdb"})
			if err != nil {
				t.Fatal(err)
			}
			if disk.Attributes == nil || disk.Attributes.PercentageUsed == nil || *disk.Attributes.PercentageUsed != 93 {
				t.Fatalf("attributes = %+v, want 93%% used", disk.Attributes)
			}
		})
	}
}
