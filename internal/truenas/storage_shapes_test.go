package truenas

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// storageSnapshot polls a simulated REST appliance whose given endpoints
// answer with the given bodies.
func storageSnapshot(t *testing.T, bodies map[string]string) (*FixtureSnapshot, []unifiedresources.IngestRecord) {
	t.Helper()
	enableTrueNASFeatureFlag(t)
	routes := alertArgsTransport(defaultAPIResponses())
	routes["/api/v2.0/alert/list"] = apiResponse{body: `[]`}
	for path, body := range bodies {
		routes["/api/v2.0"+path] = apiResponse{body: body}
	}
	client, err := NewClient(ClientConfig{Host: "http://truenas.invalid", APIKey: "synthetic"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	client.httpClient.Transport = routes
	client.mode = TransportLegacyREST
	snapshot, err := client.FetchSnapshot(context.Background())
	if err != nil {
		t.Fatalf("FetchSnapshot: %v", err)
	}
	return snapshot, NewProvider(*snapshot).Records()
}

// spareVDev is one vdev as pool.query sends it.
func spareVDev(vdevType, guid, disk, status, children string) string {
	device := `"path":null`
	if disk != "" {
		device = fmt.Sprintf(`"path":"/dev/%s1","device":"%s1","disk":"%s"`, disk, disk, disk)
	}
	return fmt.Sprintf(`{"name":"%s-%s","type":"%s","guid":"%s","status":"%s",%s,"stats":{"read_errors":0,"write_errors":0,"checksum_errors":0,"size":4000,"allocated":1000},"children":[%s],"unavail_disk":null}`,
		vdevType, guid, vdevType, guid, status, device, children)
}

func sparePool(groupOfSpare, spareInPool string) string {
	replacing := spareVDev("SPARE", "2", "", "DEGRADED",
		spareVDev("DISK", "11", "sda", "FAULTED", "")+","+spareInPool)
	mirror := spareVDev("MIRROR", "1", "", "DEGRADED", replacing+","+spareVDev("DISK", "12", "sdb", "ONLINE", ""))
	return `[{"id":1,"name":"tank","guid":"9","status":"DEGRADED","healthy":false,"status_code":"FAULTED_DEV_R","size":4000,"allocated":1000,"free":3000,"scan":null,"topology":{"data":[` + mirror + `],"log":[],"cache":[],"spare":[` + groupOfSpare + `],"special":[],"dedup":[]}}]`
}

// ZFS marks the spare-group entry of an active hot spare CANT_OPEN/SPARED
// (spa_add_spares). TrueNAS passes the state through zpool_state_to_name,
// which knows no name for that reason and answers UNAVAIL.
func TestActiveHotSpareIsNotReportedAsUnavailable(t *testing.T) {
	disks := `[{"identifier":"{serial}A","name":"sda","serial":"SER-SA","size":4000,"type":"HDD","bus":"SATA"},{"identifier":"{serial}B","name":"sdb","serial":"SER-SB","size":4000,"type":"HDD","bus":"SATA"},{"identifier":"{serial}C","name":"sdc","serial":"SER-SC","size":4000,"type":"HDD","bus":"SATA"}]`

	snapshot, records := storageSnapshot(t, map[string]string{
		"/pool": sparePool(spareVDev("DISK", "13", "sdc", "UNAVAIL", ""), spareVDev("DISK", "13", "sdc", "ONLINE", "")),
		"/disk": disks,
	})
	pool := requirePoolRecord(t, records, "tank").Resource
	for _, incident := range pool.Incidents {
		if strings.Contains(incident.Summary, "sdc") {
			t.Fatalf("working hot spare raised %q", incident.Summary)
		}
	}
	for _, reason := range pool.Storage.Risk.Reasons {
		if strings.Contains(reason.Summary, "13") {
			t.Fatalf("working hot spare counted as a fault: %q", reason.Summary)
		}
	}
	var spareState string
	for _, device := range pool.Storage.ZFSPool.Devices {
		if device.Role == "spare" {
			spareState = device.State
		}
	}
	if spareState != "INUSE" {
		t.Fatalf("spare state = %q, want INUSE", spareState)
	}
	spareDisk := requireRecordByNameAndType(t, records, "sdc", unifiedresources.ResourceTypePhysicalDisk).Resource
	if spareDisk.Status != unifiedresources.StatusOnline || spareDisk.PhysicalDisk.StorageState != "ONLINE" || len(spareDisk.Incidents) != 0 {
		t.Fatalf("working hot spare disk: status=%q state=%q incidents=%+v", spareDisk.Status, spareDisk.PhysicalDisk.StorageState, spareDisk.Incidents)
	}
	failed := requireRecordByNameAndType(t, records, "sda", unifiedresources.ResourceTypePhysicalDisk).Resource
	if failed.PhysicalDisk.StorageState != "FAULTED" || len(failed.Incidents) == 0 {
		t.Fatalf("the failed disk must still be reported: %+v", failed.PhysicalDisk)
	}
	if len(snapshot.Pools) == 0 {
		t.Fatal("no pools")
	}

	// A spare that is not in use and cannot be opened is a real fault.
	_, records = storageSnapshot(t, map[string]string{
		"/pool": sparePool(spareVDev("DISK", "13", "sdc", "UNAVAIL", ""), spareVDev("DISK", "14", "sdd", "ONLINE", "")),
		"/disk": disks,
	})
	broken := requireRecordByNameAndType(t, records, "sdc", unifiedresources.ResourceTypePhysicalDisk).Resource
	if !poolHealthHasIncidentCode(broken.Incidents, "zfs_device_state") {
		t.Fatalf("unavailable idle spare raised nothing: %+v", broken.Incidents)
	}
}

func TestDiskSpeedIsTheReportedOne(t *testing.T) {
	body := `[{"identifier":"{serial}A","name":"sda","serial":"SER-RA","size":4000,"type":"HDD","bus":"SATA","rotationrate":5400},{"identifier":"{serial}B","name":"sdb","serial":"SER-RB","size":4000,"type":"HDD","bus":"SATA","rotationrate":null},{"identifier":"{serial}C","name":"sdc","serial":"SER-RC","size":4000,"type":"SSD","bus":"SATA","rotationrate":null}]`
	snapshot, records := storageSnapshot(t, map[string]string{"/disk": body})
	for name, want := range map[string]int{"sda": 5400, "sdb": 0, "sdc": 0} {
		if got := requireRecordByNameAndType(t, records, name, unifiedresources.ResourceTypePhysicalDisk).Resource.PhysicalDisk.RPM; got != want {
			t.Errorf("%s rpm = %d, want %d", name, got, want)
		}
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(body), &rows); err != nil {
		t.Fatal(err)
	}
	client := &Client{mode: TransportLegacyREST}
	rpc, err := client.disksFromMaps(canceledContext(), rows)
	if err != nil || len(rpc) != 3 || rpc[0].RotationRate != snapshot.Disks[0].RotationRate {
		t.Fatalf("JSON-RPC disks = %+v, %v", rpc, err)
	}
}

func canceledContext() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

// py-libzfs fills bytes_to_process from pss_examined and bytes_processed from
// pss_to_examine, and TrueNAS 26 swaps its own to match.
func TestScrubAmountsAreNotSwapped(t *testing.T) {
	body := strings.Replace(onlinePool("OK", ""), `"scan":null`, `"scan":{"function":"SCRUB","state":"SCANNING","start_time":{"$date":1796000000000},"end_time":null,"percentage":25.0,"bytes_to_process":1000,"bytes_processed":4000,"bytes_issued":1000,"pause":null,"errors":0,"total_secs_left":60}`, 1)
	_, records := storageSnapshot(t, map[string]string{"/pool": body})
	scan := requirePoolRecord(t, records, "tank").Resource.Storage.ZFSPool.ScanDetails
	if scan == nil || scan.BytesExamined != 1000 || scan.BytesToProcess != 4000 {
		t.Fatalf("scan = %+v, want 1000 of 4000 bytes examined", scan)
	}
}

// Every dataset arrives with all its properties, and once more inside each
// parent's "children", so a few hundred datasets already pass 4 MB.
func TestRESTReadsLargeDatasetLists(t *testing.T) {
	names := []string{"aclmode", "acltype", "atime", "available", "casesensitivity", "checksum", "compression", "compressratio", "copies", "creation", "deduplication", "encryption_algorithm", "encryption_root", "exec", "key_format", "managedby", "origin", "pbkdf2iters", "quota", "quota_critical", "quota_warning", "readonly", "recordsize", "refquota", "refquota_critical", "refquota_warning", "refreservation", "reservation", "snapdev", "snapdir", "special_small_block_size", "sync", "used", "usedbychildren", "usedbydataset", "usedbyrefreservation", "usedbysnapshots", "xattr"}
	properties := make([]string, len(names))
	for i, name := range names {
		properties[i] = zfsProperty(name, 1<<40)
		if name == "readonly" {
			properties[i] = `"readonly":{"value":"off","rawvalue":"off","parsed":false,"source":"DEFAULT","source_info":null}`
		}
	}
	row := func(name, children string) string {
		return `{"id":"` + name + `","type":"FILESYSTEM","name":"` + name + `","pool":"tank","locked":false,"mountpoint":"/mnt/` + name + `",` + strings.Join(properties, ",") + `,"children":[` + children + `]}`
	}
	const count = 500
	leaves := make([]string, count)
	for i := range leaves {
		leaves[i] = row(fmt.Sprintf("tank/home/user%03d", i), "")
	}
	home := row("tank/home", strings.Join(leaves, ","))
	body := "[" + row("tank", home) + "," + home + "," + strings.Join(leaves, ",") + "]"
	t.Logf("%d datasets: %d bytes", count+2, len(body))
	snapshot, _ := storageSnapshot(t, map[string]string{"/pool/dataset": body})
	if len(snapshot.Datasets) != count+2 {
		t.Fatalf("datasets = %d, want %d", len(snapshot.Datasets), count+2)
	}
}

func onlinePool(statusCode, detail string) string {
	code := `"status_code":"` + statusCode + `",`
	if statusCode == "" { // CORE
		code = ""
	}
	return `[{"id":1,"name":"tank","guid":"9","status":"ONLINE","healthy":false,"warning":false,` + code + `"status_detail":"` + detail + `","size":4000,"allocated":1000,"free":3000,"scan":null,"topology":{"data":[` + spareVDev("DISK", "12", "sdb", "ONLINE", "") + `],"log":[],"cache":[],"spare":[],"special":[],"dedup":[]}}]`
}

func zfsProperty(name string, value int64) string {
	if value == 0 {
		return fmt.Sprintf(`"%s":{"value":"none","rawvalue":"0","parsed":null,"source":"DEFAULT","source_info":null}`, name)
	}
	return fmt.Sprintf(`"%s":{"value":"%dG","rawvalue":"%d","parsed":%d,"source":"LOCAL","source_info":null}`, name, value>>30, value, value)
}
