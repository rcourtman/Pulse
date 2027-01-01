package truenas

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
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

func onlinePool(statusCode, detail string) string {
	code := `"status_code":"` + statusCode + `",`
	if statusCode == "" { // CORE
		code = ""
	}
	return `[{"id":1,"name":"tank","guid":"9","status":"ONLINE","healthy":false,"warning":false,` + code + `"status_detail":"` + detail + `","size":4000,"allocated":1000,"free":3000,"scan":null,"topology":{"data":[` + spareVDev("DISK", "12", "sdb", "ONLINE", "") + `],"log":[],"cache":[],"spare":[],"special":[],"dedup":[]}}]`
}

// "status" is the root vdev's state. OpenZFS's zpool_get_state_str reports
// SUSPENDED from the status code instead. CORE sends the sentence only.
func TestSuspendedPoolIsNotReportedOnline(t *testing.T) {
	const ioFailure = "One or more devices are faulted in response to IO failures."
	const multihost = "The pool is suspended because multihost writes failed or were delayed; another system could import the pool undetected."
	for name, body := range map[string]string{
		"wait":                onlinePool("IO_FAILURE_WAIT", ioFailure),
		"continue":            onlinePool("IO_FAILURE_CONTINUE", ioFailure),
		"multihost":           onlinePool("IO_FAILURE_MMP", multihost),
		"CORE wait":           onlinePool("", ioFailure),
		"CORE multihost":      onlinePool("", multihost),
		"reported by TrueNAS": strings.Replace(onlinePool("IO_FAILURE_WAIT", ioFailure), `"guid":"9","status":"ONLINE"`, `"guid":"9","status":"SUSPENDED"`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			_, records := storageSnapshot(t, map[string]string{"/pool": body})
			pool := requirePoolRecord(t, records, "tank").Resource
			if pool.Status != unifiedresources.StatusOffline || pool.Storage.Active || pool.Storage.ZFSPoolState != "SUSPENDED" {
				t.Fatalf("suspended pool: status=%q active=%v state=%q", pool.Status, pool.Storage.Active, pool.Storage.ZFSPoolState)
			}
			if !poolHealthHasIncidentCode(pool.Incidents, "zfs_pool_state") {
				t.Fatalf("suspended pool raised nothing: %+v", pool.Incidents)
			}
		})
	}
}

func TestPoolWithUnrepairableDataIsNotReportedHealthy(t *testing.T) {
	body := onlinePool("CORRUPT_DATA", "One or more devices has experienced an error resulting in data corruption. Applications may be affected.")
	_, records := storageSnapshot(t, map[string]string{"/pool": body})
	pool := requirePoolRecord(t, records, "tank").Resource
	if pool.Storage.PoolHealth.Severity != storagehealth.RiskCritical || pool.Storage.PoolHealth.Recommendation == "" {
		t.Fatalf("pool health = %+v", pool.Storage.PoolHealth)
	}
	if !poolHealthHasIncidentCode(pool.Incidents, "zfs_data_errors") {
		t.Fatalf("incidents = %+v", pool.Incidents)
	}

	// TrueNAS's own open alert for the same condition is enough on its own.
	_, records = storageSnapshot(t, map[string]string{
		"/pool":       body,
		"/alert/list": `[{"id":"v","level":"CRITICAL","source":"VolumeStatus","klass":"VolumeStatus","formatted":"Pool tank state is ONLINE: One or more devices has experienced an error resulting in data corruption.","args":{"volume":"tank"},"dismissed":false,"datetime":{"$date":1707400000000}}]`,
	})
	pool = requirePoolRecord(t, records, "tank").Resource
	if poolHealthHasIncidentCode(pool.Incidents, "zfs_data_errors") || !poolHealthHasIncidentCode(pool.Incidents, "truenas_volume_status") {
		t.Fatalf("native alert must replace the equivalent one: %+v", pool.Incidents)
	}

	// CORE sends the sentence without the code.
	_, records = storageSnapshot(t, map[string]string{"/pool": onlinePool("", "One or more devices has experienced an error resulting in data corruption. Applications may be affected.")})
	if pool = requirePoolRecord(t, records, "tank").Resource; !poolHealthHasIncidentCode(pool.Incidents, "zfs_data_errors") {
		t.Fatalf("CORE incidents = %+v", pool.Incidents)
	}

	// Codes TrueNAS itself counts as healthy stay silent.
	_, records = storageSnapshot(t, map[string]string{"/pool": onlinePool("FEAT_DISABLED", "Some supported features are not enabled on the pool.")})
	if pool = requirePoolRecord(t, records, "tank").Resource; len(pool.Incidents) != 0 || pool.Status != unifiedresources.StatusOnline {
		t.Fatalf("feature notice raised %+v", pool.Incidents)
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

func zfsProperty(name string, value int64) string {
	if value == 0 {
		return fmt.Sprintf(`"%s":{"value":"none","rawvalue":"0","parsed":null,"source":"DEFAULT","source_info":null}`, name)
	}
	return fmt.Sprintf(`"%s":{"value":"%dG","rawvalue":"%d","parsed":%d,"source":"LOCAL","source_info":null}`, name, value>>30, value, value)
}

// ZFS sets available = min(space left, refquota - referenced), while "used"
// also counts snapshots and children, which a refquota does not limit.
func TestDatasetWithRefquotaIsMeasuredAgainstIt(t *testing.T) {
	const gib = int64(1) << 30
	for _, tc := range []struct {
		name                                  string
		used, available, refquota, ownData    int64
		wantUsed, wantTotal, wantRoundPercent int64
	}{
		{"half full with old snapshots", 450 * gib, 50 * gib, 100 * gib, 50 * gib, 50 * gib, 100 * gib, 50},
		{"at the refquota", 500 * gib, 0, 100 * gib, 100 * gib, 100 * gib, 100 * gib, 100},
		{"pool is the tighter limit", 450 * gib, 10 * gib, 100 * gib, 50 * gib, 450 * gib, 460 * gib, 98},
		{"no refquota", 450 * gib, 50 * gib, 0, 50 * gib, 450 * gib, 500 * gib, 90},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := `{"id":"tank/home","type":"FILESYSTEM","name":"tank/home","pool":"tank","encrypted":false,"locked":false,"mountpoint":"/mnt/tank/home","children":[],` +
				strings.Join([]string{
					zfsProperty("used", tc.used),
					fmt.Sprintf(`"available":{"value":"x","rawvalue":"%d","parsed":%d,"source":"NONE"}`, tc.available, tc.available),
					zfsProperty("refquota", tc.refquota), zfsProperty("quota", 0),
					zfsProperty("usedbydataset", tc.ownData),
					zfsProperty("usedbysnapshots", tc.used-tc.ownData),
					`"readonly":{"value":"off","rawvalue":"off","parsed":false,"source":"DEFAULT"}`,
				}, ",") + `}`
			snapshot, records := storageSnapshot(t, map[string]string{"/pool/dataset": "[" + row + "]"})
			disk := requireRecordByNameAndType(t, records, "tank/home", unifiedresources.ResourceTypeStorage).Resource.Metrics.Disk
			if *disk.Used != tc.wantUsed || *disk.Total != tc.wantTotal || int64(disk.Percent+0.5) != tc.wantRoundPercent {
				t.Fatalf("usage = %d of %d (%.1f%%), want %d of %d (%d%%)", *disk.Used, *disk.Total, disk.Percent, tc.wantUsed, tc.wantTotal, tc.wantRoundPercent)
			}

			client := protocolFixtureClientForRPCResult(t, "pool.dataset.query", "["+row+"]")
			rpc, err := client.GetDatasets(context.Background())
			if err != nil || len(rpc) != 1 || rpc[0] != snapshot.Datasets[0] {
				t.Fatalf("JSON-RPC dataset = %+v, %v; REST = %+v", rpc, err, snapshot.Datasets[0])
			}
		})
	}
}

// protocolFixtureClientForRPCResult answers one JSON-RPC method with result.
func protocolFixtureClientForRPCResult(t *testing.T, method, result string) *Client {
	t.Helper()
	fixture := newProtocolFixture(t, func(_ int, request trueNASRPCRequest) protocolFixtureReply {
		switch request.Method {
		case "auth.login_with_api_key":
			return protocolFixtureReply{result: true}
		case method:
			return protocolFixtureReply{result: json.RawMessage(result)}
		default:
			return protocolFixtureReply{close: true}
		}
	}, nil)
	return protocolFixtureClient(t, fixture.server.URL, ClientConfig{APIKey: "synthetic"})
}

// dsl_dataset_space adds the unwritten part of a refreservation to
// "available", and usedbyrefreservation puts the same bytes in "used". A zvol
// that TrueNAS creates without "sparse" has one.
func TestThickZvolDoesNotCountItsReservationTwice(t *testing.T) {
	const gib = int64(1) << 30
	row := `{"id":"tank/vm","type":"VOLUME","name":"tank/vm","pool":"tank","encrypted":false,"locked":false,"mountpoint":null,"children":[],` +
		strings.Join([]string{
			zfsProperty("volsize", 100*gib), zfsProperty("refreservation", 100*gib),
			zfsProperty("used", 100*gib), zfsProperty("usedbydataset", 20*gib), zfsProperty("usedbyrefreservation", 80*gib),
			// The pool is otherwise full: only the reserved space is left.
			zfsProperty("available", 80*gib),
			`"readonly":{"value":"off","rawvalue":"off","parsed":false,"source":"DEFAULT"}`,
		}, ",") + `}`
	snapshot, records := storageSnapshot(t, map[string]string{"/pool/dataset": "[" + row + "]"})
	disk := requireRecordByNameAndType(t, records, "tank/vm", unifiedresources.ResourceTypeStorage).Resource.Metrics.Disk
	if *disk.Used != 20*gib || *disk.Total != 100*gib {
		t.Fatalf("usage = %d of %d GiB, want 20 of 100", *disk.Used/gib, *disk.Total/gib)
	}
	rpc, err := protocolFixtureClientForRPCResult(t, "pool.dataset.query", "["+row+"]").GetDatasets(context.Background())
	if err != nil || len(rpc) != 1 || rpc[0] != snapshot.Datasets[0] {
		t.Fatalf("JSON-RPC dataset = %+v, %v; REST = %+v", rpc, err, snapshot.Datasets[0])
	}
}

// troubledMirror is a mirror whose second disk is not ONLINE. unavailDisk is
// that disk's own row, which pool.query adds for every member that is not.
func troubledMirror(poolStatus, status, disk, unavailDisk string) string {
	member := strings.Replace(spareVDev("DISK", "13", disk, status, ""), `"unavail_disk":null`, `"unavail_disk":`+unavailDisk, 1)
	return `[{"id":1,"name":"tank","guid":"9","status":"` + poolStatus + `","healthy":false,"warning":false,"status_code":"FAULTED_DEV_R","status_detail":"x","size":4000,"allocated":1000,"free":3000,"scan":null,"topology":{"data":[` +
		spareVDev("MIRROR", "11", "", "DEGRADED", spareVDev("DISK", "12", "sdb", "ONLINE", "")+","+member) + `],"log":[],"cache":[],"spare":[],"special":[],"dedup":[]}}]`
}

func TestAttachedDiskWithAProblemIsNotReportedMissing(t *testing.T) {
	const disks = `[{"identifier":"{serial}B","name":"sdb","serial":"SER-RB","size":4000,"type":"HDD","bus":"SATA"},{"identifier":"{serial}C","name":"sdc","serial":"SER-RC","size":4000,"type":"HDD","bus":"SATA"}]`
	row := func(expires string) string {
		return `{"identifier":"{serial}C","name":"sdc","devname":"sdc","serial":"SER-RC","zfs_guid":"13","expiretime":` + expires + `}`
	}
	for _, tc := range []struct{ status, disk, expires, want string }{
		{"OFFLINE", "sdc", "null", "zfs_device_state"},
		{"FAULTED", "sdc", "null", "zfs_device_state"},
		{"DEGRADED", "sdc", "null", "zfs_device_state"},
		{"UNAVAIL", "", `{"$date":1797000000000}`, "zfs_device_missing"},
		{"FAULTED", "", `{"$date":1797000000000}`, "zfs_device_missing"},
	} {
		t.Run(tc.status+" "+tc.want, func(t *testing.T) {
			_, records := storageSnapshot(t, map[string]string{"/disk": disks, "/pool": troubledMirror("DEGRADED", tc.status, tc.disk, row(tc.expires))})
			var codes []string
			for _, incident := range requirePoolRecord(t, records, "tank").Resource.Incidents {
				if strings.Contains(incident.Summary, "sdc") {
					codes = append(codes, incident.Code)
				}
			}
			if len(codes) != 1 || codes[0] != tc.want {
				t.Fatalf("incidents for sdc = %v, want [%s]", codes, tc.want)
			}
		})
	}
}

// TrueNAS keeps a removed disk's record for a week with the device name it had.
// After a restart without that disk, Linux gives the name to the next one.
func TestMissingDiskDoesNotBlameTheDiskThatTookItsName(t *testing.T) {
	_, records := storageSnapshot(t, map[string]string{
		"/disk": `[{"identifier":"{serial}B","name":"sda","serial":"SER-RB","size":4000,"type":"HDD","bus":"SATA"}]`,
		"/pool": strings.ReplaceAll(troubledMirror("DEGRADED", "UNAVAIL", "", `{"identifier":"{serial}C","name":"sda","devname":"sda","serial":"SER-GONE","zfs_guid":"13","expiretime":{"$date":1797000000000}}`), "sdb", "sda"),
	})
	healthy := requireRecordByNameAndType(t, records, "sda", unifiedresources.ResourceTypePhysicalDisk).Resource
	if healthy.PhysicalDisk.Serial != "SER-RB" || healthy.Status != unifiedresources.StatusOnline || healthy.PhysicalDisk.StorageState != "ONLINE" || len(healthy.Incidents) != 0 {
		t.Fatalf("working disk sda: status=%q state=%q incidents=%+v", healthy.Status, healthy.PhysicalDisk.StorageState, healthy.Incidents)
	}
	var summaries []string
	for _, incident := range requirePoolRecord(t, records, "tank").Resource.Incidents {
		if incident.Code == "zfs_device_missing" {
			summaries = append(summaries, incident.Summary)
		}
	}
	if len(summaries) != 1 || !strings.Contains(summaries[0], "SER-GONE") || strings.Contains(summaries[0], "sda") {
		t.Fatalf("missing disk = %q, want it named by serial", summaries)
	}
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
