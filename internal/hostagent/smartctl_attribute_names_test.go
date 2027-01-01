package hostagent

import (
	"testing"
)

// Attribute names and raw values follow smartmontools 7.5 output for drives in
// its drive database.
func TestParseSMARTAttributesFollowsDriveAttributeNames(t *testing.T) {
	parse := func(t *testing.T, table string) *SMARTAttributes {
		t.Helper()
		disk, err := parseSMARTOutput([]byte(`{
			"device":{"name":"/dev/sda","type":"sat","protocol":"ATA"},
			"smart_status":{"passed":true},
			"temperature":{"current":30},
			"ata_smart_attributes":{"revision":16,"table":[`+table+`]}}`), smartctlTarget{Path: "/dev/sda"})
		if err != nil || disk.Attributes == nil {
			t.Fatalf("parse failed: disk=%#v err=%v", disk, err)
		}
		return disk.Attributes
	}

	t.Run("OCZ Vertex 4 data volumes are not errors", func(t *testing.T) {
		attrs := parse(t, `
			{"id":5,"name":"Runtime_Bad_Block","value":100,"worst":100,"thresh":0,"raw":{"value":0,"string":"0"}},
			{"id":198,"name":"Host_Reads_GiB","value":100,"worst":100,"thresh":0,"raw":{"value":23514,"string":"23514"}},
			{"id":199,"name":"Host_Writes_GiB","value":100,"worst":100,"thresh":0,"raw":{"value":18712,"string":"18712"}}`)
		if attrs.OfflineUncorrectable != nil || attrs.UDMACRCErrors != nil {
			t.Fatalf("data volumes reported as errors: %+v", attrs)
		}
		if attrs.ReallocatedSectors == nil || *attrs.ReallocatedSectors != 0 {
			t.Fatalf("bad block count lost: %+v", attrs)
		}
	})

	for _, tt := range []struct {
		name, attribute, raw string
		want                 int64
	}{
		{"MX500 false pending sector", "Current_Pending_ECC_Cnt", "1", 0},
		{"older drive database name", "Bogus_Current_Pend_Sect", "1", 0},
		{"larger count is kept", "Current_Pending_ECC_Cnt", "8", 8},
		{"one pending sector on an ordinary disk", "Current_Pending_Sector", "1", 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			attrs := parse(t, `{"id":197,"name":"`+tt.attribute+`","value":100,"worst":100,"thresh":0,"raw":{"value":`+tt.raw+`,"string":"`+tt.raw+`"}}`)
			if attrs.PendingSectors == nil || *attrs.PendingSectors != tt.want {
				t.Fatalf("pending sectors = %v, want %d", attrs.PendingSectors, tt.want)
			}
		})
	}
}

// A SAS disk in the low power condition ends the guarded probe with this
// message and no power_mode field (scsiprint.cpp, sense code 5Eh/00h).
func TestParseSMARTOutputLowPowerSASDiskIsAsleep(t *testing.T) {
	disk, err := parseSMARTOutput([]byte(`{
		"smartctl":{"output":["Device is in LOW POWER mode, exit(3)"],"exit_status":3},
		"device":{"name":"/dev/sda","type":"scsi","protocol":"SCSI"}}`), smartctlTarget{Path: "/dev/sda"})
	if err != nil {
		t.Fatal(err)
	}
	if !disk.Standby {
		t.Fatalf("disk not reported asleep: %#v", disk)
	}
}
