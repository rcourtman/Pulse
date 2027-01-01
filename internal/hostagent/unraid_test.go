package hostagent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

func TestParseUnraidStatusOutput(t *testing.T) {
	t.Parallel()
	output := `
mdState=STARTED
mdResyncAction=check
mdResyncPos=500
mdResyncSize=1000
mdResyncCorr=2
mdNumProtected=2
mdNumDisabled=1
diskName.0=parity
diskSize.0=12000
rdevName.0=sdb
rdevStatus.0=DISK_OK
diskName.1=disk1
diskSize.1=12000
rdevName.1=sdc
rdevStatus.1=DISK_OK
rdevSerial.1=SER123
diskFsType.1=xfs
diskName.2=disk2
rdevStatus.2=DISK_DSBL
`

	storage, err := parseUnraidStatusOutput(output)
	if err != nil {
		t.Fatalf("parseUnraidStatusOutput() error = %v", err)
	}
	if !storage.ArrayStarted {
		t.Fatal("expected arrayStarted=true")
	}
	if storage.SyncAction != "check" {
		t.Fatalf("SyncAction = %q, want check", storage.SyncAction)
	}
	if storage.SyncProgress != 50 {
		t.Fatalf("SyncProgress = %v, want 50", storage.SyncProgress)
	}
	if storage.NumProtected != 2 || storage.NumDisabled != 1 {
		t.Fatalf("unexpected counts: %+v", storage)
	}
	if len(storage.Disks) != 3 {
		t.Fatalf("disk count = %d, want 3", len(storage.Disks))
	}
	if got := storage.Disks[0]; got.Role != "parity" || got.Device != "/dev/sdb" || got.Status != "online" {
		t.Fatalf("unexpected parity disk: %+v", got)
	}
	if got := storage.Disks[1]; got.Role != "data" || got.Serial != "SER123" || got.Filesystem != "xfs" {
		t.Fatalf("unexpected data disk: %+v", got)
	}
	if got := storage.Disks[1].SizeBytes; got != 12000*1024 {
		t.Fatalf("data disk size = %d, want %d", got, int64(12000*1024))
	}
	if got := storage.Disks[2]; got.Status != "disabled" {
		t.Fatalf("disabled disk status = %q, want disabled", got.Status)
	}
}

func TestParseUnraidStatusOutputStaleSyncAction(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		output         string
		wantSyncAction string
		wantProgress   float64
	}{
		{
			name: "sync active reports action",
			output: `
mdState=STARTED
mdResyncAction=check
mdResyncPos=500
mdResyncSize=1000
`,
			wantSyncAction: "check",
			wantProgress:   50,
		},
		{
			name: "stale action cleared when position is zero",
			output: `
mdState=STARTED
mdResyncAction=check
mdResyncPos=0
mdResyncSize=0
mdResyncPct=100
`,
			wantSyncAction: "",
			wantProgress:   0,
		},
		{
			name: "stale action cleared when position fields absent",
			output: `
mdState=STARTED
mdResyncAction=check
`,
			wantSyncAction: "",
			wantProgress:   0,
		},
		{
			name: "idle action always empty",
			output: `
mdState=STARTED
mdResyncAction=idle
mdResyncPos=500
`,
			wantSyncAction: "",
			wantProgress:   0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage, err := parseUnraidStatusOutput(tt.output)
			if err != nil {
				t.Fatalf("parseUnraidStatusOutput() error = %v", err)
			}
			if storage.SyncAction != tt.wantSyncAction {
				t.Errorf("SyncAction = %q, want %q", storage.SyncAction, tt.wantSyncAction)
			}
			if storage.SyncProgress != tt.wantProgress {
				t.Errorf("SyncProgress = %v, want %v", storage.SyncProgress, tt.wantProgress)
			}
		})
	}
}

// The key=value lines are what "mdcmd status" printed on a real server during
// a parity check that had found no errors; mdResyncAction and mdResyncSize are
// as Unraid 7 names them.
func TestParseUnraidStatusOutputRunningAndPausedCheck(t *testing.T) {
	t.Parallel()
	const status = `
sbSynced=1451620723
sbSyncErrs=%s
mdState=STARTED
mdResync=%s
mdResyncCorr=1
mdResyncPos=673948296
mdResyncDt=%s
mdResyncDb=4844972
mdResyncAction=check P
mdResyncSize=7814026532
`
	for _, tc := range []struct {
		name, errs, resync, dt, wantAction string
		wantErrors                         int64
	}{
		{"running", "0", "7814026532", "32", "check p", 0},
		{"running with errors", "128", "7814026532", "32", "check p", 128},
		{"paused", "0", "0", "0", "check p paused", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			storage, err := parseUnraidStatusOutput(fmt.Sprintf(status, tc.errs, tc.resync, tc.dt))
			if err != nil {
				t.Fatal(err)
			}
			if storage.SyncAction != tc.wantAction {
				t.Errorf("SyncAction = %q, want %q", storage.SyncAction, tc.wantAction)
			}
			if storage.SyncErrors != tc.wantErrors {
				t.Errorf("SyncErrors = %d, want %d", storage.SyncErrors, tc.wantErrors)
			}
			if storage.SyncProgress < 8 || storage.SyncProgress > 9 {
				t.Errorf("SyncProgress = %v, want about 8.6", storage.SyncProgress)
			}
		})
	}
}

func TestParseUnraidStatusOutputSkipsEmptyNoPresentSlots(t *testing.T) {
	t.Parallel()
	output := `
mdState=STARTED
mdNumDisabled=2
mdNumInvalid=2
mdNumMissing=0
diskNumber.0=0
diskName.0=
diskSize.0=0
diskId.0=
rdevStatus.0=DISK_NP_DSBL
rdevName.0=
rdevId.0=
diskNumber.1=1
diskName.1=md1p1
diskSize.1=5860522532
diskId.1=WDC_DATA
rdevStatus.1=DISK_OK
rdevName.1=sde
rdevId.1=WDC_DATA
diskNumber.5=5
diskName.5=disk5
diskSize.5=0
diskId.5=ata-_
diskFsType.5=auto
rdevStatus.5=DISK_NP
rdevName.5=
rdevId.5=ata-_
diskNumber.29=29
diskName.29=parity2
diskSize.29=0
diskId.29=ata-_
diskFsType.29=auto
rdevStatus.29=DISK_NP_DSBL
rdevName.29=
rdevId.29=ata-_
`

	storage, err := parseUnraidStatusOutput(output)
	if err != nil {
		t.Fatalf("parseUnraidStatusOutput() error = %v", err)
	}
	if len(storage.Disks) != 1 {
		t.Fatalf("disk count = %d, want only assigned disks: %+v", len(storage.Disks), storage.Disks)
	}
	if got := storage.Disks[0]; got.Name != "md1p1" || got.Role != "data" || got.Status != "online" || got.Serial != "WDC_DATA" {
		t.Fatalf("unexpected assigned disk: %+v", got)
	}
}

func TestParseUnraidStatusOutputPreservesExplicitMissingMember(t *testing.T) {
	t.Parallel()
	storage, err := parseUnraidStatusOutput(`
mdState=STARTED
mdNumMissing=1
diskName.6=disk6
diskSize.6=0
diskId.6=ata-_
rdevStatus.6=DISK_NP_MISSING
rdevName.6=
rdevId.6=ata-_
`)
	if err != nil {
		t.Fatalf("parseUnraidStatusOutput() error = %v", err)
	}
	if len(storage.Disks) != 1 {
		t.Fatalf("disk count = %d, want explicit missing member: %+v", len(storage.Disks), storage.Disks)
	}
	if got := storage.Disks[0]; got.Name != "disk6" || got.Status != "missing" {
		t.Fatalf("unexpected missing member: %+v", got)
	}
}

func TestReconcileUnraidDiskCountsIgnoresNamedEmptySlots(t *testing.T) {
	t.Parallel()
	storage, err := parseUnraidStatusOutput(`
mdState=STARTED
mdNumProtected=0
mdNumDisabled=1
mdNumInvalid=1
mdNumMissing=2
diskName.0=parity
diskSize.0=12000
rdevName.0=sdb
rdevStatus.0=DISK_OK
diskName.1=disk1
diskSize.1=12000
rdevName.1=sdc
rdevStatus.1=DISK_OK
diskName.6=disk6
diskSize.6=0
rdevStatus.6=DISK_NP
diskName.29=parity2
diskSize.29=0
rdevStatus.29=DISK_NP_DSBL
`)
	if err != nil {
		t.Fatalf("parseUnraidStatusOutput() error = %v", err)
	}
	storage = reconcileUnraidDiskCounts(storage)
	if len(storage.Disks) != 2 {
		t.Fatalf("disk count = %d, want only assigned parity and data disks: %+v", len(storage.Disks), storage.Disks)
	}
	if storage.NumMissing != 0 || storage.NumDisabled != 0 || storage.NumInvalid != 0 {
		t.Fatalf("empty slots affected failure counts: %+v", storage)
	}
	if storage.NumProtected != 1 {
		t.Fatalf("NumProtected = %d, want one online parity disk", storage.NumProtected)
	}
}

func TestParseUnraidDisksINIAddsNativeTopologyFields(t *testing.T) {
	t.Parallel()
	input := `
["disk1"]
idx="1"
name="disk1"
device="sde"
id="WDC_WD60EFRX-68L0BN1_WD-WX11D65CUC39"
size="5860522532"
sectors="11721045168"
sector_size="512"
transport="ata"
rotational="1"
spundown="0"
status="DISK_OK"
temp="25"
numReads="494251710"
numWrites="344072698"
numErrors="0"
type="Data"
fsType="luks:xfs"
fsSize="5858433572"
fsFree="1459693324"
fsUsed="4398740248"
["cachepool"]
idx="30"
name="cachepool"
device="sdf"
id="SSD_2000GB_AA202305222000G68551"
size="1953514552"
sectors="3907029168"
sector_size="512"
transport="ata"
rotational="0"
spundown="1"
status="DISK_OK"
temp="*"
numErrors="2"
type="Cache"
fsType="btrfs"
fsFree="1783019588"
fsUsed="166957852"
["disk6"]
idx="6"
name="disk6"
device=""
id="ata-_"
size="0"
status="DISK_NP"
type="Data"
fsType="auto"
["parity2"]
idx="29"
name="parity2"
device=""
id="ata-_"
size="0"
status="DISK_NP_DSBL"
type="Parity"
fsType="auto"
`

	disks := parseUnraidDisksINI(input)
	if len(disks) != 2 {
		t.Fatalf("disk count = %d, want 2: %+v", len(disks), disks)
	}
	if got := disks[0]; got.Name != "disk1" || got.Role != "data" || got.Device != "/dev/sde" || got.Transport != "sata" {
		t.Fatalf("unexpected disk1 identity: %+v", got)
	}
	if got := disks[0]; got.Model != "WDC WD60EFRX-68L0BN1" || got.Serial != "WD-WX11D65CUC39" {
		t.Fatalf("unexpected disk1 model/serial: %+v", got)
	}
	if got := disks[0].SizeBytes; got != 11721045168*512 {
		t.Fatalf("disk1 size = %d, want %d", got, int64(11721045168*512))
	}
	if got := disks[0].UsedBytes; got != 4398740248*1024 {
		t.Fatalf("disk1 used = %d, want %d", got, int64(4398740248*1024))
	}
	if got := disks[1]; got.Name != "cachepool" || got.Role != "cache" || !got.SpunDown || got.Temperature != 0 || got.ErrorCount != 2 {
		t.Fatalf("unexpected cachepool fields: %+v", got)
	}
}

func TestCollectUnraidStorageSkipsNonUnraid(t *testing.T) {
	t.Parallel()

	mc := &mockCollector{
		goos: "linux",
		statFn: func(name string) (os.FileInfo, error) {
			return nil, os.ErrNotExist
		},
	}

	storage, err := CollectUnraidStorage(context.Background(), mc)
	if err != nil {
		t.Fatalf("CollectUnraidStorage() error = %v", err)
	}
	if storage != nil {
		t.Fatalf("CollectUnraidStorage() = %#v, want nil", storage)
	}
}

func TestCollectUnraidStorageUsesResolvedMdcmd(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	mdcmdPath := filepath.Join(tmpDir, "mdcmd")
	if err := os.WriteFile(mdcmdPath, []byte(""), 0600); err != nil {
		t.Fatalf("write mdcmd stub: %v", err)
	}

	mc := &mockCollector{
		goos: "linux",
		statFn: func(name string) (os.FileInfo, error) {
			switch name {
			case hostAgentUnraidVersionPath, mdcmdPath:
				return os.Stat(mdcmdPath)
			default:
				return nil, os.ErrNotExist
			}
		},
		lookPathFn: func(file string) (string, error) {
			if file != "mdcmd" {
				t.Fatalf("unexpected lookPath %q", file)
			}
			return mdcmdPath, nil
		},
		commandCombinedOutputFn: func(_ context.Context, name string, arg ...string) (string, error) {
			if name != mdcmdPath {
				t.Fatalf("command name = %q, want %q", name, mdcmdPath)
			}
			if len(arg) != 1 || arg[0] != "status" {
				t.Fatalf("command args = %v, want [status]", arg)
			}
			return "mdState=STARTED\ndiskName.0=parity\nrdevName.0=sdb\nrdevStatus.0=DISK_OK\n", nil
		},
	}

	storage, err := CollectUnraidStorage(context.Background(), mc)
	if err != nil {
		t.Fatalf("CollectUnraidStorage() error = %v", err)
	}
	if storage == nil || !storage.ArrayStarted || len(storage.Disks) != 1 {
		t.Fatalf("CollectUnraidStorage() = %#v, want populated storage", storage)
	}
}

func TestParseUnraidStatusArrayDiskCount(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, field string
		want        *int
	}{
		{"pool-only", "mdNumDisks=0", newIntForArrayCount(0)},
		{"array", "mdNumDisks=3", newIntForArrayCount(3)},
		{"missing", "", nil},
		{"invalid", "mdNumDisks=unknown", nil},
		{"negative", "mdNumDisks=-1", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			storage, err := parseUnraidStatusOutput("mdState=STARTED\n" + tc.field + "\n")
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == nil {
				if storage.NumDisks != nil {
					t.Fatalf("unexpected count %d", *storage.NumDisks)
				}
			} else if storage.NumDisks == nil || *storage.NumDisks != *tc.want {
				t.Fatalf("count = %v, want %d", storage.NumDisks, *tc.want)
			}
			if !storage.ArrayStarted {
				t.Fatal("disk count must not change service state")
			}
			wire, err := json.Marshal(storage)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(wire, &fields); err != nil {
				t.Fatal(err)
			}
			count, present := fields["numDisks"]
			if present != (tc.want != nil) {
				t.Fatalf("count presence in %s", wire)
			}
			if tc.want != nil {
				var got int
				if err := json.Unmarshal(count, &got); err != nil || got != *tc.want {
					t.Fatalf("wire count = %s", count)
				}
			}

		})
	}
}

func newIntForArrayCount(n int) *int { return &n }

func TestUnraidRetainedParitySize(t *testing.T) {
	const array = `mdState=STARTED
mdNumDisabled=2
mdNumInvalid=2
diskName.0=parity
rdevName.0=sda
rdevStatus.0=DISK_OK
diskName.14=disk14
rdevStatus.14=DISK_DSBL
diskState.29=4
diskSize.29=12000
`
	const data = `[disk14]
idx=14
status=DISK_DSBL
numErrors=1541
`
	const parity = "[parity2]\nidx=29\nstatus=DISK_NP_DSBL\n"
	const empty = parity + "size=0\n"
	const np = "rdevStatus.29=DISK_NP_DSBL\n"
	const zero = "mdNumMissing=0\n"
	for _, tc := range []struct {
		name, ini, runtime string
		wantStatus         string
	}{
		{"unused", empty, zero + np, ""},
		{"no inventory", "", zero + np, "missing"},
		{"unknown size", parity, zero + np, "missing"},
		{"bad size", parity + "size=?\n", zero + np, "missing"},
		{"assigned", parity + "size=12000\n", zero + np, "missing"},
		{"inventory identity", empty + "id=MODEL_123\n", zero + np, "missing"},
		{"runtime identity", empty, zero + np + "diskId.29=MODEL_123\n", "missing"},
		{"device", empty, zero + np + "rdevName.29=sdb\n", "missing"},
		{"filesystem", empty, zero + np + "fsType.29=xfs\n", "missing"},
		{"secondary identity", empty, zero + np + "rdevId.29=_\ndiskId.29=MODEL_123\n", "missing"},
		{"secondary size", empty + "sizeSb=12000\n", zero + np, "missing"},
		{"physical size", empty, zero + np + "rdevSize.29=12000\n", "missing"},
		{"disabled parity", empty, zero + "rdevStatus.29=DISK_DSBL\n", "disabled"},
		{"missing count", empty, "mdNumMissing=1\n" + np, "missing"},
		{"unknown count", empty, np, "missing"},
		{"bad count", empty, "mdNumMissing=?\n" + np, "missing"},
		{"explicit missing", empty, zero + "rdevStatus.29=DISK_NP_MISSING\n", "missing"},
		{"numeric only", empty, zero, "4"},
		{"dual parity", empty, zero + "rdevStatus.29=DISK_OK\nrdevName.29=sdb\n", "online"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mc := &mockCollector{goos: "linux",
				statFn:                  func(string) (os.FileInfo, error) { return nil, nil },
				readFileFn:              func(string) ([]byte, error) { return []byte(data + tc.ini), nil },
				commandCombinedOutputFn: func(context.Context, string, ...string) (string, error) { return array + tc.runtime, nil },
			}
			s, err := CollectUnraidStorage(context.Background(), mc)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := json.Marshal(s)
			t.Logf("inventory=%s", b)
			disabled := 1
			if tc.wantStatus == "disabled" {
				disabled = 2
			}
			if s.NumDisabled != disabled || len(s.Disks) < 2 || s.Disks[1].Name != "disk14" || s.Disks[1].ErrorCount != 1541 {
				t.Fatal("lost disabled data disk")
			}
			if tc.wantStatus == "" {
				if len(s.Disks) != 2 || s.NumMissing != 0 || s.NumProtected != 1 {
					t.Fatal("unexpected second parity member")
				}
			} else if len(s.Disks) != 3 || s.Disks[2].Slot != 29 || s.Disks[2].Status != tc.wantStatus {
				t.Fatal("lost possible member")
			} else if s.Disks[2].SizeBytes != 12000*1024 {
				t.Fatal("lost member size")
			}
			if tc.wantStatus == "missing" && s.NumMissing != 1 {
				t.Fatal("lost missing disk warning")
			}
			if tc.wantStatus == "online" && s.NumProtected != 2 {
				t.Fatal("lost protection")
			}
		})
	}
}

func parseUnraidDisksINI(input string) []agentshost.UnraidDisk {
	disks, _ := parseUnraidInventory(input)
	return disks
}

func parseUnraidStatusOutput(output string) (*agentshost.UnraidStorage, error) {
	return parseUnraidRuntime(output, false)
}
