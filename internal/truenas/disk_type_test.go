package truenas

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

// TrueNAS reports a disk's bus: on SCALE udev's ID_BUS, which is "ata" for SATA,
// "scsi" for SAS and for virtual disks, and unset for NVMe; on CORE the name of
// the controller's driver. Temperature limits are kept for sata, sas and nvme.
func TestDiskTypeIsTheOneTemperatureLimitsUse(t *testing.T) {
	const rows = `[
		{"identifier":"{serial}A","name":"sda","serial":"SER-A","type":"HDD","bus":"ATA","lunid":"5000c500a1b2c3d4"},
		{"identifier":"{serial}B","name":"sdb","serial":"SER-B","type":"HDD","bus":"SCSI","lunid":"5000cca2a1b2c3d4"},
		{"identifier":"{serial}C","name":"sdc","serial":"SER-C","type":"HDD","bus":"SCSI","lunid":null},
		{"identifier":"{serial}D","name":"sdd","serial":"SER-D","type":"HDD","bus":"SCSI","lunid":"60014055f10d56d8"},
		{"identifier":"{serial}E","name":"nvme0n1","serial":"SER-E","type":"SSD","bus":"UNKNOWN","lunid":"6479a7939a303551"},
		{"identifier":"{serial}F","name":"sde","serial":"SER-F","type":"HDD","bus":"USB","lunid":"5000c500a1b2c3d5"},
		{"identifier":"{serial}G","name":"ada0","serial":"SER-G","type":"HDD","bus":"AHCICH","lunid":"5000c500a1b2c3d6"},
		{"identifier":"{serial}H","name":"da0","serial":"SER-H","type":"HDD","bus":"MPR","lunid":"5000c500a1b2c3d7"},
		{"identifier":"{serial}I","name":"nvd0","serial":"SER-I","type":"SSD","bus":"UNKNOWN","lunid":null}
	]`
	want := []struct {
		diskType string
		limit    float64
	}{{"sata", 48}, {"sas", 65}, {"scsi", 55}, {"scsi", 55}, {"nvme", 70}, {"usb", 55}, {"sata", 48}, {"mpr", 55}, {"nvme", 70}}

	routes := defaultAPIResponses()
	routes["/api/v2.0/disk"] = apiResponse{body: rows}
	client, err := NewClient(ClientConfig{Host: "http://truenas.invalid", APIKey: "synthetic"})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	client.httpClient.Transport = alertArgsTransport(routes)
	client.mode = TransportLegacyREST
	snapshot, err := client.FetchSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var rpcRows []map[string]any
	if err := json.Unmarshal([]byte(rows), &rpcRows); err != nil {
		t.Fatal(err)
	}
	rpc, err := client.disksFromMaps(context.Background(), rpcRows)
	if err != nil {
		t.Fatal(err)
	}

	manager := alerts.NewManagerWithDataDir(t.TempDir())
	t.Cleanup(manager.Stop)
	config := alerts.DefaultAlertConfig()
	config.DiskTempByType["sata"] = alerts.HysteresisThreshold{Trigger: 48, Clear: 43}
	manager.UpdateConfig(config)

	for source, disks := range map[string][]Disk{"REST": snapshot.Disks, "RPC": rpc} {
		if len(disks) != len(want) {
			t.Fatalf("%s: read %d disks, want %d", source, len(disks), len(want))
		}
		for i, disk := range disks {
			if disk.Transport != want[i].diskType {
				t.Errorf("%s %s: type = %q, want %q", source, disk.Name, disk.Transport, want[i].diskType)
			}
			if limit := manager.DiskTemperatureThreshold(disk.Transport); limit == nil || limit.Trigger != want[i].limit {
				t.Errorf("%s %s: limit = %+v, want %v", source, disk.Name, limit, want[i].limit)
			}
		}
	}
}
