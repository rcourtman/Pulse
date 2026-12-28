package hostagent

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestIssue7665ParseSMARTOutputKingstonA400Attr231Raw(t *testing.T) {
	t.Parallel()

	// Exact SMART attribute 231 shape from Pulse #7665: normalized VALUE=001
	// while RAW_VALUE=99 on KINGSTON SA400S37960G firmware SBFK61F1.
	payload := []byte(`{
		"device": {"name": "/dev/sda", "type": "sat", "protocol": "ATA"},
		"model_family": "Phison Driven SSDs",
		"model_name": "KINGSTON SA400S37960G",
		"serial_number": "50026B7785000001",
		"rotation_rate": 0,
		"smart_status": {"passed": true},
		"temperature": {"current": 31},
		"ata_smart_attributes": {
			"table": [
				{"id": 9, "name": "Power_On_Hours", "value": 100, "worst": 100, "thresh": 0, "raw": {"value": 4200, "string": "4200"}},
				{"id": 231, "name": "SSD_Life_Left", "value": 1, "worst": 1, "thresh": 0, "raw": {"value": 99, "string": "99"}},
				{"id": 241, "name": "Lifetime_Writes_GiB", "value": 100, "worst": 100, "thresh": 0, "raw": {"value": 7728, "string": "7728"}}
			]
		}
	}`)

	result, err := parseSMARTOutput(payload, smartctlTarget{Path: "/dev/sda", DeviceType: "sat"})
	if err != nil {
		t.Fatalf("parseSMARTOutput() error = %v", err)
	}
	if result.Attributes == nil || result.Attributes.PercentageUsed == nil {
		t.Fatalf("expected PercentageUsed derived from Kingston A400 attribute 231 raw value, got %+v", result.Attributes)
	}
	if *result.Attributes.PercentageUsed != 1 {
		t.Fatalf("PercentageUsed = %d, want 1 (99%% life remaining)", *result.Attributes.PercentageUsed)
	}

	// A genuinely spent Kingston A400 (raw=0) must report 100% used (0% remaining).
	spentPayload := []byte(`{
		"device": {"name": "/dev/sda", "type": "sat", "protocol": "ATA"},
		"model_name": "KINGSTON SA400S37960G",
		"serial_number": "50026B7785000002",
		"smart_status": {"passed": true},
		"temperature": {"current": 35},
		"ata_smart_attributes": {
			"table": [
				{"id": 231, "name": "SSD_Life_Left", "value": 1, "worst": 1, "thresh": 0, "raw": {"value": 0, "string": "0"}}
			]
		}
	}`)
	spent, err := parseSMARTOutput(spentPayload, smartctlTarget{Path: "/dev/sda", DeviceType: "sat"})
	if err != nil {
		t.Fatalf("parseSMARTOutput(spent) error = %v", err)
	}
	if spent.Attributes == nil || spent.Attributes.PercentageUsed == nil || *spent.Attributes.PercentageUsed != 100 {
		t.Fatalf("spent Kingston A400 PercentageUsed = %+v, want 100", spent.Attributes)
	}

	// Non-Kingston SATA SSDs often keep raw=0 on attribute 231 while healthy;
	// their raw value must not be misinterpreted as 0% life remaining.
	otherPayload := []byte(`{
		"device": {"name": "/dev/sdb", "type": "sat", "protocol": "ATA"},
		"model_name": "Crucial CT1000MX500SSD1",
		"serial_number": "CRUCIAL-1",
		"smart_status": {"passed": true},
		"temperature": {"current": 30},
		"ata_smart_attributes": {
			"table": [
				{"id": 231, "name": "SSD_Life_Left", "value": 99, "worst": 99, "thresh": 0, "raw": {"value": 0, "string": "0"}}
			]
		}
	}`)
	other, err := parseSMARTOutput(otherPayload, smartctlTarget{Path: "/dev/sdb", DeviceType: "sat"})
	if err != nil {
		t.Fatalf("parseSMARTOutput(other) error = %v", err)
	}
	if other.Attributes != nil && other.Attributes.PercentageUsed != nil {
		t.Fatalf("non-Kingston attr 231 raw=0 fabricated PercentageUsed=%d", *other.Attributes.PercentageUsed)
	}
}

func TestIssue7665ParseSMARTOutputPrefersATADeviceStatistics(t *testing.T) {
	t.Parallel()

	payload := []byte(`{
		"device": {"name": "/dev/sda", "type": "sat", "protocol": "ATA"},
		"model_name": "KINGSTON SA400S37960G",
		"serial_number": "50026B7785000001",
		"smart_status": {"passed": true},
		"temperature": {"current": 31},
		"ata_smart_attributes": {
			"table": [
				{"id": 231, "name": "SSD_Life_Left", "value": 1, "worst": 1, "thresh": 0, "raw": {"value": 99, "string": "99"}}
			]
		},
		"ata_device_statistics": {
			"pages": [
				{
					"number": 7,
					"name": "Solid State Device Statistics",
					"table": [
						{
							"offset": 8,
							"name": "Percentage Used Endurance Indicator",
							"value": 0,
							"flags": {"valid": true}
						}
					]
				}
			]
		}
	}`)

	result, err := parseSMARTOutput(payload, smartctlTarget{Path: "/dev/sda", DeviceType: "sat"})
	if err != nil {
		t.Fatalf("parseSMARTOutput() error = %v", err)
	}
	if result.Attributes == nil || result.Attributes.PercentageUsed == nil || *result.Attributes.PercentageUsed != 0 {
		t.Fatalf("expected ATA Device Statistics PercentageUsed=0 to take precedence over attr 231, got %+v", result.Attributes)
	}

	// Invalid devstat flag must be ignored so Kingston A400 falls back to attr 231 raw=99.
	invalidFlagPayload := []byte(`{
		"device": {"name": "/dev/sda", "type": "sat", "protocol": "ATA"},
		"model_name": "KINGSTON SA400S37960G",
		"serial_number": "50026B7785000001",
		"smart_status": {"passed": true},
		"temperature": {"current": 31},
		"ata_smart_attributes": {
			"table": [
				{"id": 231, "name": "SSD_Life_Left", "value": 1, "worst": 1, "thresh": 0, "raw": {"value": 99, "string": "99"}}
			]
		},
		"ata_device_statistics": {
			"pages": [
				{
					"number": 7,
					"name": "Solid State Device Statistics",
					"table": [
						{
							"offset": 8,
							"name": "Percentage Used Endurance Indicator",
							"value": 95,
							"flags": {"valid": false}
						}
					]
				}
			]
		}
	}`)
	invalidFlag, err := parseSMARTOutput(invalidFlagPayload, smartctlTarget{Path: "/dev/sda", DeviceType: "sat"})
	if err != nil {
		t.Fatalf("parseSMARTOutput(invalidFlag) error = %v", err)
	}
	if invalidFlag.Attributes == nil || invalidFlag.Attributes.PercentageUsed == nil || *invalidFlag.Attributes.PercentageUsed != 1 {
		t.Fatalf("expected fallback to attr 231 PercentageUsed=1 when devstat flag valid=false, got %+v", invalidFlag.Attributes)
	}
}

func TestIssue7665CollectSMARTTargetEnrichesSATASSDWithDevstat(t *testing.T) {
	origRun := smartRunCommandOutput
	origLookPath := execLookPath
	origGOOS := runtimeGOOS
	origReadFile := smartctlReadFile
	t.Cleanup(func() {
		smartRunCommandOutput = origRun
		execLookPath = origLookPath
		runtimeGOOS = origGOOS
		smartctlReadFile = origReadFile
	})

	runtimeGOOS = "linux"
	execLookPath = func(string) (string, error) { return "/usr/sbin/smartctl", nil }
	smartctlReadFile = func(p string) ([]byte, error) { return nil, errors.New("not needed") }

	t.Run("enriches Kingston A400 with ATA devstat endurance", func(t *testing.T) {
		var calls [][]string
		smartRunCommandOutput = func(_ context.Context, _ string, args ...string) ([]byte, error) {
			calls = append(calls, slices.Clone(args))
			if slices.Contains(args, "devstat") {
				return []byte(`{
					"ata_device_statistics": {
						"pages": [{
							"number": 7,
							"name": "Solid State Device Statistics",
							"table": [{
								"offset": 8,
								"name": "Percentage Used Endurance Indicator",
								"value": 0,
								"flags": {"valid": true}
							}]
						}]
					}
				}`), nil
			}
			return []byte(`{
				"device": {"name": "/dev/sda", "type": "sat", "protocol": "ATA"},
				"model_name": "KINGSTON SA400S37960G",
				"serial_number": "50026B7785000001",
				"rotation_rate": 0,
				"smart_status": {"passed": true},
				"temperature": {"current": 31},
				"ata_smart_attributes": {
					"table": [
						{"id": 231, "name": "SSD_Life_Left", "value": 1, "worst": 1, "thresh": 0, "raw": {"value": 99, "string": "99"}}
					]
				}
			}`), nil
		}

		result, err := collectSMARTTarget(context.Background(), smartctlTarget{Path: "/dev/sda", DeviceType: "sat"})
		if err != nil {
			t.Fatalf("collectSMARTTarget() error = %v", err)
		}
		if len(calls) != 2 || !slices.Contains(calls[1], "devstat") {
			t.Fatalf("expected second smartctl call with -l devstat, got %v", calls)
		}
		if result.Attributes == nil || result.Attributes.PercentageUsed == nil || *result.Attributes.PercentageUsed != 0 {
			t.Fatalf("expected devstat PercentageUsed=0, got %+v", result.Attributes)
		}
	})

	t.Run("falls back to attr 231 raw when devstat fails", func(t *testing.T) {
		smartRunCommandOutput = func(_ context.Context, _ string, args ...string) ([]byte, error) {
			if slices.Contains(args, "devstat") {
				return nil, errors.New("devstat unsupported")
			}
			return []byte(`{
				"device": {"name": "/dev/sda", "type": "sat", "protocol": "ATA"},
				"model_name": "KINGSTON SA400S37960G",
				"serial_number": "50026B7785000001",
				"rotation_rate": 0,
				"smart_status": {"passed": true},
				"temperature": {"current": 31},
				"ata_smart_attributes": {
					"table": [
						{"id": 231, "name": "SSD_Life_Left", "value": 1, "worst": 1, "thresh": 0, "raw": {"value": 99, "string": "99"}}
					]
				}
			}`), nil
		}

		result, err := collectSMARTTarget(context.Background(), smartctlTarget{Path: "/dev/sda", DeviceType: "sat"})
		if err != nil {
			t.Fatalf("collectSMARTTarget() error = %v", err)
		}
		if result.Attributes == nil || result.Attributes.PercentageUsed == nil || *result.Attributes.PercentageUsed != 1 {
			t.Fatalf("expected fallback attr 231 PercentageUsed=1, got %+v", result.Attributes)
		}
	})

	t.Run("skips devstat for rotational HDD", func(t *testing.T) {
		var calls [][]string
		smartRunCommandOutput = func(_ context.Context, _ string, args ...string) ([]byte, error) {
			calls = append(calls, slices.Clone(args))
			return []byte(`{
				"device": {"name": "/dev/sdb", "type": "sat", "protocol": "ATA"},
				"model_name": "WDC WD40EFRX",
				"serial_number": "WD-HDD-1",
				"rotation_rate": 5400,
				"smart_status": {"passed": true},
				"temperature": {"current": 34},
				"ata_smart_attributes": {
					"table": [
						{"id": 9, "name": "Power_On_Hours", "raw": {"value": 10000, "string": "10000"}}
					]
				}
			}`), nil
		}

		result, err := collectSMARTTarget(context.Background(), smartctlTarget{Path: "/dev/sdb", DeviceType: "sat"})
		if err != nil {
			t.Fatalf("collectSMARTTarget() error = %v", err)
		}
		if len(calls) != 1 {
			t.Fatalf("rotational HDD should not run devstat probe, got calls %v", calls)
		}
		if result.Attributes != nil && result.Attributes.PercentageUsed != nil {
			t.Fatalf("rotational HDD should not report PercentageUsed, got %+v", result.Attributes)
		}
	})
}
