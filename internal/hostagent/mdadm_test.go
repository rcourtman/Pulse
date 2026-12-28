//go:build !windows

package hostagent

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/rs/zerolog"

	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

type countingReadCloser struct {
	remaining []byte
	readBytes int
}

func withRunCommandOutput(t *testing.T, fn func(ctx context.Context, name string, args ...string) ([]byte, error)) {
	t.Helper()
	orig := mdadmRunCommandOutput
	mdadmRunCommandOutput = fn
	t.Cleanup(func() { mdadmRunCommandOutput = orig })
}

func withResolveMdadmBinary(t *testing.T, fn func() (string, error)) {
	t.Helper()
	orig := resolveMdadmBinary
	resolveMdadmBinary = fn
	t.Cleanup(func() { resolveMdadmBinary = orig })
}

func withReadFile(t *testing.T, fn func(name string) ([]byte, error)) {
	t.Helper()
	orig := readFile
	readFile = fn
	t.Cleanup(func() { readFile = orig })
}

func withOpenFileForRead(t *testing.T, fn func(name string) (io.ReadCloser, error)) {
	t.Helper()
	orig := openFileForRead
	openFileForRead = fn
	t.Cleanup(func() { openFileForRead = orig })
}

func withMdadmLookPath(t *testing.T, fn func(file string) (string, error)) {
	t.Helper()
	orig := mdadmLookPath
	mdadmLookPath = fn
	t.Cleanup(func() { mdadmLookPath = orig })
}

func withMdadmStat(t *testing.T, fn func(name string) (os.FileInfo, error)) {
	t.Helper()
	orig := mdadmStat
	mdadmStat = fn
	t.Cleanup(func() { mdadmStat = orig })
}

func withCommonMdadmPaths(t *testing.T, paths []string) {
	t.Helper()
	orig := commonMdadmPaths
	commonMdadmPaths = paths
	t.Cleanup(func() { commonMdadmPaths = orig })
}

func withReadProcMDStat(t *testing.T, fn func() ([]byte, error)) {
	t.Helper()
	orig := readProcMDStat
	readProcMDStat = fn
	t.Cleanup(func() { readProcMDStat = orig })
}

func TestParseDetail(t *testing.T) {
	tests := []struct {
		name    string
		device  string
		output  string
		want    agentshost.RAIDArray
		wantErr bool
	}{
		{
			name:   "RAID1 healthy array",
			device: "/dev/md0",
			output: `/dev/md0:
           Version : 1.2
     Creation Time : Thu Jan 15 10:00:00 2025
        Raid Level : raid1
        Array Size : 102400000 (97.66 GiB 104.86 GB)
     Used Dev Size : 102400000 (97.66 GiB 104.86 GB)
      Raid Devices : 2
     Total Devices : 2
       Persistence : Superblock is persistent

       Update Time : Thu Jan 16 12:00:00 2025
             State : clean
    Active Devices : 2
   Working Devices : 2
    Failed Devices : 0
     Spare Devices : 0

Consistency Policy : resync

              Name : server:0
              UUID : 12345678:90abcdef:12345678:90abcdef

    Number   Major   Minor   RaidDevice State
       0       8        1        0      active sync   /dev/sda1
       1       8       17        1      active sync   /dev/sdb1`,
			want: agentshost.RAIDArray{
				Device:         "/dev/md0",
				Name:           "server:0",
				Level:          "raid1",
				State:          "clean",
				TotalDevices:   2,
				ActiveDevices:  2,
				WorkingDevices: 2,
				FailedDevices:  0,
				SpareDevices:   0,
				UUID:           "12345678:90abcdef:12345678:90abcdef",
				Devices: []agentshost.RAIDDevice{
					{Device: "/dev/sda1", State: "active sync", Slot: 0},
					{Device: "/dev/sdb1", State: "active sync", Slot: 1},
				},
			},
		},
		{
			name:   "RAID5 degraded array",
			device: "/dev/md1",
			output: `/dev/md1:
           Version : 1.2
     Creation Time : Wed Jan 14 08:00:00 2025
        Raid Level : raid5
        Array Size : 204800000 (195.31 GiB 209.72 GB)
     Used Dev Size : 102400000 (97.66 GiB 104.86 GB)
      Raid Devices : 3
     Total Devices : 2
       Persistence : Superblock is persistent

       Update Time : Thu Jan 16 12:30:00 2025
             State : clean, degraded
    Active Devices : 2
   Working Devices : 2
    Failed Devices : 1
     Spare Devices : 0

              Name : server:1
              UUID : abcdef12:34567890:abcdef12:34567890

    Number   Major   Minor   RaidDevice State
       0       8        1        0      active sync   /dev/sda1
       -       0        0        1      removed
       2       8       33        2      active sync   /dev/sdc1

       1       8       17        -      faulty   /dev/sdb1`,
			want: agentshost.RAIDArray{
				Device:         "/dev/md1",
				Name:           "server:1",
				Level:          "raid5",
				State:          "clean, degraded",
				TotalDevices:   2,
				ActiveDevices:  2,
				WorkingDevices: 2,
				FailedDevices:  1,
				SpareDevices:   0,
				UUID:           "abcdef12:34567890:abcdef12:34567890",
				Devices: []agentshost.RAIDDevice{
					{Device: "/dev/sda1", State: "active sync", Slot: 0},
					{Device: "/dev/sdc1", State: "active sync", Slot: 2},
					{Device: "/dev/sdb1", State: "faulty", Slot: -1},
				},
			},
		},
		{
			name:   "RAID6 rebuilding",
			device: "/dev/md2",
			output: `/dev/md2:
           Version : 1.2
     Creation Time : Wed Jan 14 08:00:00 2025
        Raid Level : raid6
        Array Size : 409600000 (390.62 GiB 419.43 GB)
     Used Dev Size : 102400000 (97.66 GiB 104.86 GB)
      Raid Devices : 6
     Total Devices : 6
       Persistence : Superblock is persistent

       Update Time : Thu Jan 16 13:00:00 2025
             State : active, recovering
    Active Devices : 5
   Working Devices : 6
    Failed Devices : 0
     Spare Devices : 1

    Rebuild Status : 42% complete

              Name : server:2
              UUID : fedcba09:87654321:fedcba09:87654321

    Number   Major   Minor   RaidDevice State
       0       8        1        0      active sync   /dev/sda1
       1       8       17        1      active sync   /dev/sdb1
       2       8       33        2      active sync   /dev/sdc1
       3       8       49        3      active sync   /dev/sdd1
       6       8       81        4      spare rebuilding   /dev/sdf1
       5       8       65        5      active sync   /dev/sde1`,
			want: agentshost.RAIDArray{
				Device:         "/dev/md2",
				Name:           "server:2",
				Level:          "raid6",
				State:          "active, recovering",
				TotalDevices:   6,
				ActiveDevices:  5,
				WorkingDevices: 6,
				FailedDevices:  0,
				SpareDevices:   1,
				UUID:           "fedcba09:87654321:fedcba09:87654321",
				RebuildPercent: 42.0,
				Devices: []agentshost.RAIDDevice{
					{Device: "/dev/sda1", State: "active sync", Slot: 0},
					{Device: "/dev/sdb1", State: "active sync", Slot: 1},
					{Device: "/dev/sdc1", State: "active sync", Slot: 2},
					{Device: "/dev/sdd1", State: "active sync", Slot: 3},
					{Device: "/dev/sdf1", State: "spare rebuilding", Slot: 6},
					{Device: "/dev/sde1", State: "active sync", Slot: 5},
				},
			},
		},
		{
			name:   "RAID1 with spare devices",
			device: "/dev/md3",
			output: `/dev/md3:
           Version : 1.2
        Raid Level : raid1
      Raid Devices : 2
     Total Devices : 3

             State : clean
    Active Devices : 2
   Working Devices : 3
    Failed Devices : 0
     Spare Devices : 1

              Name : server:3
              UUID : 11223344:55667788:99aabbcc:ddeeff00

    Number   Major   Minor   RaidDevice State
       0       8        1        0      active sync   /dev/sda1
       1       8       17        1      active sync   /dev/sdb1

       2       8       33        -      spare   /dev/sdc1`,
			want: agentshost.RAIDArray{
				Device:         "/dev/md3",
				Name:           "server:3",
				Level:          "raid1",
				State:          "clean",
				TotalDevices:   3,
				ActiveDevices:  2,
				WorkingDevices: 3,
				FailedDevices:  0,
				SpareDevices:   1,
				UUID:           "11223344:55667788:99aabbcc:ddeeff00",
				Devices: []agentshost.RAIDDevice{
					{Device: "/dev/sda1", State: "active sync", Slot: 0},
					{Device: "/dev/sdb1", State: "active sync", Slot: 1},
					{Device: "/dev/sdc1", State: "spare", Slot: -1},
				},
			},
		},
		{
			name:   "RAID10 array",
			device: "/dev/md4",
			output: `/dev/md4:
           Version : 1.2
        Raid Level : raid10
        Array Size : 209715200 (200.00 GiB 214.75 GB)
      Raid Devices : 4
     Total Devices : 4

             State : clean
    Active Devices : 4
   Working Devices : 4
    Failed Devices : 0
     Spare Devices : 0

              Layout : near=2
          Chunk Size : 512K

              Name : server:4
              UUID : aabbccdd:eeff0011:22334455:66778899

    Number   Major   Minor   RaidDevice State
       0       8        1        0      active sync set-A   /dev/sda1
       1       8       17        1      active sync set-B   /dev/sdb1
       2       8       33        2      active sync set-A   /dev/sdc1
       3       8       49        3      active sync set-B   /dev/sdd1`,
			want: agentshost.RAIDArray{
				Device:         "/dev/md4",
				Name:           "server:4",
				Level:          "raid10",
				State:          "clean",
				TotalDevices:   4,
				ActiveDevices:  4,
				WorkingDevices: 4,
				FailedDevices:  0,
				SpareDevices:   0,
				UUID:           "aabbccdd:eeff0011:22334455:66778899",
				Devices: []agentshost.RAIDDevice{
					{Device: "/dev/sda1", State: "active sync set-A", Slot: 0},
					{Device: "/dev/sdb1", State: "active sync set-B", Slot: 1},
					{Device: "/dev/sdc1", State: "active sync set-A", Slot: 2},
					{Device: "/dev/sdd1", State: "active sync set-B", Slot: 3},
				},
			},
		},
		{
			name:   "RAID0 array (striped)",
			device: "/dev/md5",
			output: `/dev/md5:
           Version : 1.2
        Raid Level : raid0
        Array Size : 209715200 (200.00 GiB 214.75 GB)
      Raid Devices : 2
     Total Devices : 2

             State : clean
    Active Devices : 2
   Working Devices : 2
    Failed Devices : 0
     Spare Devices : 0

          Chunk Size : 512K

              Name : server:5
              UUID : 12ab34cd:56ef78gh:90ij12kl:34mn56op

    Number   Major   Minor   RaidDevice State
       0       8        1        0      active sync   /dev/sda1
       1       8       17        1      active sync   /dev/sdb1`,
			want: agentshost.RAIDArray{
				Device:         "/dev/md5",
				Name:           "server:5",
				Level:          "raid0",
				State:          "clean",
				TotalDevices:   2,
				ActiveDevices:  2,
				WorkingDevices: 2,
				FailedDevices:  0,
				SpareDevices:   0,
				UUID:           "12ab34cd:56ef78gh:90ij12kl:34mn56op",
				Devices: []agentshost.RAIDDevice{
					{Device: "/dev/sda1", State: "active sync", Slot: 0},
					{Device: "/dev/sdb1", State: "active sync", Slot: 1},
				},
			},
		},
		{
			name:   "reshaping array",
			device: "/dev/md6",
			output: `/dev/md6:
           Version : 1.2
        Raid Level : raid5
      Raid Devices : 4
     Total Devices : 4

             State : active, reshaping
    Active Devices : 4
   Working Devices : 4
    Failed Devices : 0
     Spare Devices : 0

    Reshape Status : 23.5% complete

              UUID : 99887766:55443322:11009988:77665544

    Number   Major   Minor   RaidDevice State
       0       8        1        0      active sync   /dev/sda1
       1       8       17        1      active sync   /dev/sdb1
       2       8       33        2      active sync   /dev/sdc1
       3       8       49        3      active sync   /dev/sdd1`,
			want: agentshost.RAIDArray{
				Device:         "/dev/md6",
				Level:          "raid5",
				State:          "active, reshaping",
				TotalDevices:   4,
				ActiveDevices:  4,
				WorkingDevices: 4,
				FailedDevices:  0,
				SpareDevices:   0,
				UUID:           "99887766:55443322:11009988:77665544",
				RebuildPercent: 23.5,
				Devices: []agentshost.RAIDDevice{
					{Device: "/dev/sda1", State: "active sync", Slot: 0},
					{Device: "/dev/sdb1", State: "active sync", Slot: 1},
					{Device: "/dev/sdc1", State: "active sync", Slot: 2},
					{Device: "/dev/sdd1", State: "active sync", Slot: 3},
				},
			},
		},
		{
			name:   "array with multiple faulty and spare devices",
			device: "/dev/md7",
			output: `/dev/md7:
           Version : 1.2
        Raid Level : raid5
      Raid Devices : 3
     Total Devices : 5

             State : clean, degraded
    Active Devices : 2
   Working Devices : 3
    Failed Devices : 2
     Spare Devices : 1

              UUID : ffeeddcc:bbaa9988:77665544:33221100

    Number   Major   Minor   RaidDevice State
       0       8        1        0      active sync   /dev/sda1
       -       0        0        1      removed
       2       8       33        2      active sync   /dev/sdc1

       3       8       49        -      spare   /dev/sdd1
       1       8       17        -      faulty   /dev/sdb1
       4       8       65        -      faulty   /dev/sde1`,
			want: agentshost.RAIDArray{
				Device:         "/dev/md7",
				Level:          "raid5",
				State:          "clean, degraded",
				TotalDevices:   5,
				ActiveDevices:  2,
				WorkingDevices: 3,
				FailedDevices:  2,
				SpareDevices:   1,
				UUID:           "ffeeddcc:bbaa9988:77665544:33221100",
				Devices: []agentshost.RAIDDevice{
					{Device: "/dev/sda1", State: "active sync", Slot: 0},
					{Device: "/dev/sdc1", State: "active sync", Slot: 2},
					{Device: "/dev/sdd1", State: "spare", Slot: -1},
					{Device: "/dev/sdb1", State: "faulty", Slot: -1},
					{Device: "/dev/sde1", State: "faulty", Slot: -1},
				},
			},
		},
		{
			name:   "empty output",
			device: "/dev/md99",
			output: "",
			want: agentshost.RAIDArray{
				Device:  "/dev/md99",
				Devices: []agentshost.RAIDDevice{},
			},
		},
		{
			name:   "minimal output with only version",
			device: "/dev/md10",
			output: `/dev/md10:
           Version : 1.2`,
			want: agentshost.RAIDArray{
				Device:  "/dev/md10",
				Devices: []agentshost.RAIDDevice{},
			},
		},
		{
			name:   "output with extra whitespace",
			device: "/dev/md11",
			output: `

/dev/md11:
           Version : 1.2
        Raid Level : raid1


             State : clean

    Active Devices : 2
   Working Devices : 2
    Failed Devices : 0
     Spare Devices : 0

              UUID : 12341234:56785678:90ab90ab:cdefcdef


    Number   Major   Minor   RaidDevice State
       0       8        1        0      active sync   /dev/sda1

       1       8       17        1      active sync   /dev/sdb1

`,
			want: agentshost.RAIDArray{
				Device:         "/dev/md11",
				Level:          "raid1",
				State:          "clean",
				ActiveDevices:  2,
				WorkingDevices: 2,
				FailedDevices:  0,
				SpareDevices:   0,
				UUID:           "12341234:56785678:90ab90ab:cdefcdef",
				Devices: []agentshost.RAIDDevice{
					{Device: "/dev/sda1", State: "active sync", Slot: 0},
					{Device: "/dev/sdb1", State: "active sync", Slot: 1},
				},
			},
		},
		{
			name:   "rebuild with decimal percentage",
			device: "/dev/md12",
			output: `/dev/md12:
           Version : 1.2
        Raid Level : raid1
      Raid Devices : 2
     Total Devices : 2

             State : active, degraded, recovering
    Active Devices : 1
   Working Devices : 2
    Failed Devices : 0
     Spare Devices : 1

    Rebuild Status : 67.8% complete

              UUID : abcdef12:34567890:abcdef12:34567890

    Number   Major   Minor   RaidDevice State
       0       8        1        0      active sync   /dev/sda1
       1       8       17        1      spare rebuilding   /dev/sdb1`,
			want: agentshost.RAIDArray{
				Device:         "/dev/md12",
				Level:          "raid1",
				State:          "active, degraded, recovering",
				TotalDevices:   2,
				ActiveDevices:  1,
				WorkingDevices: 2,
				FailedDevices:  0,
				SpareDevices:   1,
				UUID:           "abcdef12:34567890:abcdef12:34567890",
				RebuildPercent: 67.8,
				Devices: []agentshost.RAIDDevice{
					{Device: "/dev/sda1", State: "active sync", Slot: 0},
					{Device: "/dev/sdb1", State: "spare rebuilding", Slot: 1},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseMdadmDetail(tt.device, tt.output)
			if (err != nil) != tt.wantErr {
				t.Errorf("parseMdadmDetail() error = %v, wantErr %v", err, tt.wantErr)
				return
			}

			// Compare fields
			if got.Device != tt.want.Device {
				t.Errorf("Device = %v, want %v", got.Device, tt.want.Device)
			}
			if got.Name != tt.want.Name {
				t.Errorf("Name = %v, want %v", got.Name, tt.want.Name)
			}
			if got.Level != tt.want.Level {
				t.Errorf("Level = %v, want %v", got.Level, tt.want.Level)
			}
			if got.State != tt.want.State {
				t.Errorf("State = %v, want %v", got.State, tt.want.State)
			}
			if got.TotalDevices != tt.want.TotalDevices {
				t.Errorf("TotalDevices = %v, want %v", got.TotalDevices, tt.want.TotalDevices)
			}
			if got.ActiveDevices != tt.want.ActiveDevices {
				t.Errorf("ActiveDevices = %v, want %v", got.ActiveDevices, tt.want.ActiveDevices)
			}
			if got.WorkingDevices != tt.want.WorkingDevices {
				t.Errorf("WorkingDevices = %v, want %v", got.WorkingDevices, tt.want.WorkingDevices)
			}
			if got.FailedDevices != tt.want.FailedDevices {
				t.Errorf("FailedDevices = %v, want %v", got.FailedDevices, tt.want.FailedDevices)
			}
			if got.SpareDevices != tt.want.SpareDevices {
				t.Errorf("SpareDevices = %v, want %v", got.SpareDevices, tt.want.SpareDevices)
			}
			if got.UUID != tt.want.UUID {
				t.Errorf("UUID = %v, want %v", got.UUID, tt.want.UUID)
			}
			if got.RebuildPercent != tt.want.RebuildPercent {
				t.Errorf("RebuildPercent = %v, want %v", got.RebuildPercent, tt.want.RebuildPercent)
			}

			// Compare devices
			if len(got.Devices) != len(tt.want.Devices) {
				t.Errorf("Devices count = %v, want %v", len(got.Devices), len(tt.want.Devices))
			}
			for i := range got.Devices {
				if i >= len(tt.want.Devices) {
					break
				}
				if got.Devices[i].Device != tt.want.Devices[i].Device {
					t.Errorf("Device[%d].Device = %v, want %v", i, got.Devices[i].Device, tt.want.Devices[i].Device)
				}
				if got.Devices[i].State != tt.want.Devices[i].State {
					t.Errorf("Device[%d].State = %v, want %v", i, got.Devices[i].State, tt.want.Devices[i].State)
				}
				if got.Devices[i].Slot != tt.want.Devices[i].Slot {
					t.Errorf("Device[%d].Slot = %v, want %v", i, got.Devices[i].Slot, tt.want.Devices[i].Slot)
				}
			}
		})
	}
}

func TestIsMdadmAvailable(t *testing.T) {
	t.Run("available", func(t *testing.T) {
		withResolveMdadmBinary(t, func() (string, error) { return "mdadm", nil })
		withRunCommandOutput(t, func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return []byte("mdadm"), nil
		})

		if !isMdadmAvailable(context.Background()) {
			t.Fatal("expected mdadm available")
		}
	})

	t.Run("missing", func(t *testing.T) {
		withResolveMdadmBinary(t, func() (string, error) { return "mdadm", nil })
		withRunCommandOutput(t, func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return nil, errors.New("missing")
		})

		if isMdadmAvailable(context.Background()) {
			t.Fatal("expected mdadm unavailable")
		}
	})

	t.Run("binary path resolution failed", func(t *testing.T) {
		withResolveMdadmBinary(t, func() (string, error) { return "", errors.New("missing binary") })
		if isMdadmAvailable(context.Background()) {
			t.Fatal("expected mdadm unavailable")
		}
	})
}

func TestListMDStatArrays(t *testing.T) {
	mdstat := `Personalities : [raid1] [raid6]
md0 : active raid1 sdb1[1] sda1[0]
  md1 : active raid6 sdc1[2] sdb1[1] sda1[0]
unused devices: <none>`
	withReadProcMDStat(t, func() ([]byte, error) {
		return []byte(mdstat), nil
	})
	arrays, err := listMDStatArrays(context.Background())
	if err != nil {
		t.Fatalf("listMDStatArrays error: %v", err)
	}
	if len(arrays) != 2 || arrays[0].Device != "/dev/md0" || arrays[1].Device != "/dev/md1" {
		t.Fatalf("unexpected arrays: %v", arrays)
	}
}

func TestParseMDStatArraysDebianRAID10(t *testing.T) {
	t.Parallel()
	mdstat := `Personalities : [raid10]
md0 : active raid10 sda1[0] sdb1[1] sdc1[2] sdd1[3]
      1953258496 blocks super 1.2 512K chunks 2 near-copies [4/4] [UUUU]
      bitmap: 0/15 pages [0KB], 65536KB chunk
unused devices: <none>`

	arrays := parseMDStatArrays(mdstat)
	if len(arrays) != 1 {
		t.Fatalf("array count = %d, want 1", len(arrays))
	}
	array := arrays[0]
	if array.Device != "/dev/md0" || array.Level != "raid10" || array.State != "active" {
		t.Fatalf("unexpected mdstat array summary: %+v", array)
	}
	if array.TotalDevices != 4 || array.ActiveDevices != 4 || array.WorkingDevices != 4 || array.FailedDevices != 0 {
		t.Fatalf("unexpected mdstat device counts: %+v", array)
	}
	if len(array.Devices) != 4 || array.Devices[0].Device != "/dev/sda1" || array.Devices[3].Slot != 3 {
		t.Fatalf("unexpected mdstat member devices: %+v", array.Devices)
	}
}

func TestParseMDStatArraysDegradedRecovery(t *testing.T) {
	t.Parallel()
	mdstat := `Personalities : [raid5]
md2 : active raid5 sdb1[0] sdc1[1] sdd1[2]
      5860268032 blocks super 1.2 level 5, 512k chunk, algorithm 2 [4/3] [UUU_]
      [>....................]  recovery = 12.6% (37043392/293039104) finish=127.5min speed=33440K/sec
unused devices: <none>`

	arrays := parseMDStatArrays(mdstat)
	if len(arrays) != 1 {
		t.Fatalf("array count = %d, want 1", len(arrays))
	}
	array := arrays[0]
	if array.State != "active, degraded" || array.FailedDevices != 1 {
		t.Fatalf("expected degraded state/counts, got %+v", array)
	}
	if array.Operation != "recovery" || array.RebuildPercent != 12.6 || array.RebuildSpeed != "33440K/sec" {
		t.Fatalf("unexpected recovery details: %+v", array)
	}
}

func TestParseMDStatArraysQNAPSystemRAIDRoleBitmap(t *testing.T) {
	t.Parallel()
	mdstat := `Personalities : [linear] [raid0] [raid1] [raid10] [raid6] [raid5] [raid4] [multipath]
md1 : active raid1 sdb3[3] sda3[2]
      3897062912 blocks super 1.0 [2/2] [UU]

md321 : active raid1 sda5[2] sdb5[0]
      6702656 blocks super 1.0 [2/2] [UU]
      bitmap: 0/1 pages [0KB], 65536KB chunk

md13 : active raid1 sdb4[25] sda4[24]
      458880 blocks super 1.0 [24/2] [UU______________________]
      bitmap: 1/1 pages [4KB], 65536KB chunk

md9 : active raid1 sdb1[25] sda1[24]
      530048 blocks super 1.0 [24/2] [UU______________________]
      bitmap: 1/1 pages [4KB], 65536KB chunk`

	arrays := parseMDStatArrays(mdstat)
	if len(arrays) != 4 {
		t.Fatalf("array count = %d, want 4", len(arrays))
	}
	for _, index := range []int{2, 3} {
		array := arrays[index]
		if array.State != "active" {
			t.Fatalf("%s state = %q, want active", array.Device, array.State)
		}
		if array.TotalDevices != 2 || array.ActiveDevices != 2 || array.WorkingDevices != 2 || array.FailedDevices != 0 {
			t.Fatalf("unexpected %s device counts: %+v", array.Device, array)
		}
	}
}

func TestListMDStatArraysError(t *testing.T) {
	withReadProcMDStat(t, func() ([]byte, error) {
		return nil, errors.New("read failed")
	})

	_, err := listMDStatArrays(context.Background())
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestCollectArrayDetailError(t *testing.T) {
	withResolveMdadmBinary(t, func() (string, error) { return "mdadm", nil })
	withRunCommandOutput(t, func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return nil, errors.New("detail failed")
	})

	_, err := collectArrayDetail(context.Background(), "/dev/md0")
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestCollectArrayDetailInvalidDevicePath(t *testing.T) {
	withResolveMdadmBinary(t, func() (string, error) { return "mdadm", nil })
	withRunCommandOutput(t, func(ctx context.Context, name string, args ...string) ([]byte, error) {
		t.Fatal("runCommandOutput should not be called for invalid device path")
		return nil, nil
	})

	if _, err := collectArrayDetail(context.Background(), "--detail"); err == nil {
		t.Fatal("expected invalid device path error")
	}
}

func TestCollectArraysNotAvailable(t *testing.T) {
	withResolveMdadmBinary(t, func() (string, error) { return "mdadm", nil })
	withRunCommandOutput(t, func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return nil, errors.New("missing")
	})
	withReadProcMDStat(t, func() ([]byte, error) {
		return []byte("unused devices: <none>"), nil
	})

	arrays, err := CollectRAIDArrays(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if arrays != nil {
		t.Fatalf("expected nil arrays, got %v", arrays)
	}
}

func TestCollectArraysFallsBackToMDStatWhenMdadmUnavailable(t *testing.T) {
	withResolveMdadmBinary(t, func() (string, error) { return "", errors.New("missing binary") })
	withRunCommandOutput(t, func(ctx context.Context, name string, args ...string) ([]byte, error) {
		t.Fatal("runCommandOutput should not be called when mdadm path resolution fails")
		return nil, nil
	})
	withReadProcMDStat(t, func() ([]byte, error) {
		return []byte(`Personalities : [raid10]
md0 : active raid10 sda1[0] sdb1[1] sdc1[2] sdd1[3]
      1953258496 blocks super 1.2 512K chunks 2 near-copies [4/4] [UUUU]
unused devices: <none>`), nil
	})

	arrays, err := CollectRAIDArrays(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(arrays) != 1 {
		t.Fatalf("array count = %d, want 1: %+v", len(arrays), arrays)
	}
	if arrays[0].Device != "/dev/md0" || arrays[0].Level != "raid10" || arrays[0].ActiveDevices != 4 {
		t.Fatalf("unexpected fallback array: %+v", arrays[0])
	}
}

func TestCollectArraysListError(t *testing.T) {
	withResolveMdadmBinary(t, func() (string, error) { return "mdadm", nil })
	withRunCommandOutput(t, func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return []byte("mdadm"), nil
	})
	withReadProcMDStat(t, func() ([]byte, error) {
		return nil, errors.New("read failed")
	})

	if _, err := CollectRAIDArrays(context.Background()); err == nil {
		t.Fatal("expected error")
	}
}

func TestCollectArraysNoDevices(t *testing.T) {
	withResolveMdadmBinary(t, func() (string, error) { return "mdadm", nil })
	withRunCommandOutput(t, func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return []byte("mdadm"), nil
	})
	withReadProcMDStat(t, func() ([]byte, error) {
		return []byte("unused devices: <none>"), nil
	})

	arrays, err := CollectRAIDArrays(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if arrays != nil {
		t.Fatalf("expected nil arrays, got %v", arrays)
	}
}

func TestCollectArraysSkipsDetailError(t *testing.T) {
	withResolveMdadmBinary(t, func() (string, error) { return "mdadm", nil })
	withReadProcMDStat(t, func() ([]byte, error) {
		return []byte(`md0 : active raid1 sda1[0]
      102400000 blocks super 1.2 [2/1] [U_]`), nil
	})
	withRunCommandOutput(t, func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if len(args) > 0 && args[0] == "--version" {
			return []byte("mdadm"), nil
		}
		return nil, errors.New("detail failed")
	})

	arrays, err := CollectRAIDArrays(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(arrays) != 1 {
		t.Fatalf("array count = %d, want 1: %+v", len(arrays), arrays)
	}
	if arrays[0].Device != "/dev/md0" || arrays[0].Level != "raid1" || arrays[0].FailedDevices != 1 {
		t.Fatalf("unexpected fallback array: %+v", arrays[0])
	}
}

func TestCollectRAIDArraysSuccess(t *testing.T) {
	detail := `/dev/md0:
        Raid Level : raid1
             State : clean
     Total Devices : 2
    Active Devices : 2
   Working Devices : 2
    Failed Devices : 0
     Spare Devices : 0

    Number   Major   Minor   RaidDevice State
       0       8        1        0      active sync   /dev/sda1`

	withResolveMdadmBinary(t, func() (string, error) { return "mdadm", nil })
	withReadProcMDStat(t, func() ([]byte, error) {
		return []byte("md0 : active raid1 sda1[0]"), nil
	})
	withRunCommandOutput(t, func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if len(args) > 0 && args[0] == "--version" {
			return []byte("mdadm"), nil
		}
		return []byte(detail), nil
	})

	arrays, err := CollectRAIDArrays(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(arrays) != 1 || arrays[0].Device != "/dev/md0" {
		t.Fatalf("unexpected arrays: %v", arrays)
	}
}

func TestCollectArraysPartialSuccessIgnoresDetailErrors(t *testing.T) {
	detail := `/dev/md1:
        Raid Level : raid1
             State : clean
     Total Devices : 2
    Active Devices : 2
   Working Devices : 2
    Failed Devices : 0
     Spare Devices : 0

    Number   Major   Minor   RaidDevice State
       0       8       17        0      active sync   /dev/sdb1`

	withResolveMdadmBinary(t, func() (string, error) { return "mdadm", nil })
	withReadProcMDStat(t, func() ([]byte, error) {
		return []byte("md0 : active raid1 sda1[0]\nmd1 : active raid1 sdb1[0]"), nil
	})
	withRunCommandOutput(t, func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if len(args) > 0 && args[0] == "--version" {
			return []byte("mdadm"), nil
		}
		if len(args) > 1 && args[0] == "--detail" && args[1] == "/dev/md0" {
			return nil, errors.New("detail failed")
		}
		if len(args) > 1 && args[0] == "--detail" && args[1] == "/dev/md1" {
			return []byte(detail), nil
		}
		return nil, errors.New("unexpected mdadm call")
	})

	arrays, err := CollectRAIDArrays(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(arrays) != 2 {
		t.Fatalf("unexpected arrays: %v", arrays)
	}
	if arrays[0].Device != "/dev/md0" || arrays[0].Level != "raid1" || arrays[0].State != "active" {
		t.Fatalf("unexpected mdstat fallback array: %+v", arrays[0])
	}
	if arrays[1].Device != "/dev/md1" || arrays[1].State != "clean" {
		t.Fatalf("unexpected mdadm detail array: %+v", arrays[1])
	}
}

func TestGetMdstatProgress(t *testing.T) {
	tests := []struct {
		name      string
		device    string
		mdstat    string
		wantOp    string
		wantSpeed string
	}{
		{
			name:   "recovery rebuild",
			device: "/dev/md0",
			mdstat: `md0 : active raid1 sda1[0] sdb1[1]
      [>....................]  recovery = 12.6% (37043392/293039104) finish=127.5min speed=33440K/sec
`,
			wantOp:    "recovery",
			wantSpeed: "33440K/sec",
		},
		{
			name:   "check data scrub",
			device: "/dev/md2",
			mdstat: `md2 : active raid5 sdb1[0] sdc1[1] sdd1[2]
      14649176064 blocks super 1.2 level 5, 512k chunk
      [==>..................]  check = 12.6% (37043392/293039104) finish=127.5min speed=12000K/sec
`,
			wantOp:    "check",
			wantSpeed: "12000K/sec",
		},
		{
			name:   "resync maintenance",
			device: "/dev/md1",
			mdstat: `md1 : active raid1 sda2[0] sdb2[1]
      [=>...................]  resync = 5.0% (1048576/20971520) finish=2.5min speed=140000K/sec
`,
			wantOp:    "resync",
			wantSpeed: "140000K/sec",
		},
		{
			name:   "reshape",
			device: "/dev/md3",
			mdstat: `md3 : active raid5 sdb1[0] sdc1[1] sdd1[2] sde1[3]
      [====>................]  reshape = 25.0% (...) finish=10min speed=50000K/sec
`,
			wantOp:    "reshape",
			wantSpeed: "50000K/sec",
		},
		{
			name:   "idle array",
			device: "/dev/md0",
			mdstat: `md0 : active raid1 sda1[0] sdb1[1]
      102400000 blocks super 1.2 [2/2] [UU]
`,
		},
		{
			name:   "device not present",
			device: "/dev/md9",
			mdstat: `md0 : active raid1 sda1[0] sdb1[1]
      [>....................]  recovery = 12.6% (...) finish=127.5min speed=33440K/sec
`,
		},
		{
			name:   "prefix collision does not steal rebuild from md10 for idle md1",
			device: "/dev/md1",
			mdstat: `md10 : active raid5 sda1[0] sdb1[1] sdc1[2]
      [>....................]  recovery = 12.6% (...) finish=127.5min speed=33440K/sec

md1 : active raid1 sdd1[0] sde1[1]
      102400000 blocks super 1.2 [2/2] [UU]
`,
		},
		{
			name:   "prefix collision does not let md10 scrub mask md1 recovery",
			device: "/dev/md1",
			mdstat: `md10 : active raid5 sda1[0] sdb1[1] sdc1[2]
      [==>..................]  check = 12.6% (...) finish=127.5min speed=12000K/sec

md1 : active raid1 sdd1[0] sde1[1]
      [====>................]  recovery = 45.0% (...) finish=20.0min speed=50000K/sec
`,
			wantOp:    "recovery",
			wantSpeed: "50000K/sec",
		},
		{
			name:   "prefix collision does not let idle md127 hide md1 recovery",
			device: "/dev/md1",
			mdstat: `md127 : active raid1 sda1[0] sdb1[1]
      102400000 blocks super 1.2 [2/2] [UU]

md1 : active raid1 sdc1[0] sdd1[1]
      [====>................]  recovery = 45.0% (...) finish=20.0min speed=50000K/sec
`,
			wantOp:    "recovery",
			wantSpeed: "50000K/sec",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withReadProcMDStat(t, func() ([]byte, error) {
				return []byte(tt.mdstat), nil
			})

			gotOp, gotSpeed := getMdstatProgress(tt.device)
			if gotOp != tt.wantOp {
				t.Errorf("operation = %q, want %q", gotOp, tt.wantOp)
			}
			if gotSpeed != tt.wantSpeed {
				t.Errorf("speed = %q, want %q", gotSpeed, tt.wantSpeed)
			}
		})
	}
}

func TestGetMdstatProgressNoMatch(t *testing.T) {
	withReadProcMDStat(t, func() ([]byte, error) {
		return []byte("md0 : active raid1 sda1[0]"), nil
	})

	op, speed := getMdstatProgress("/dev/md0")
	if op != "" || speed != "" {
		t.Fatalf("expected empty op/speed, got op=%q speed=%q", op, speed)
	}
}

func TestGetMdstatProgressError(t *testing.T) {
	withReadProcMDStat(t, func() ([]byte, error) {
		return nil, errors.New("read failed")
	})

	op, speed := getMdstatProgress("/dev/md0")
	if op != "" || speed != "" {
		t.Fatalf("expected empty op/speed, got op=%q speed=%q", op, speed)
	}
}

func TestGetMdstatProgressWithCommandError(t *testing.T) {
	withReadProcMDStat(t, func() ([]byte, error) {
		return nil, context.Canceled
	})

	op, speed := getMdstatProgress("/dev/md0")
	if op != "" || speed != "" {
		t.Fatalf("expected empty op/speed, got op=%q speed=%q", op, speed)
	}
}

func TestParseDetailSetsRebuildSpeedAndOperation(t *testing.T) {
	output := `/dev/md0:
        Raid Level : raid1
             State : clean
    Rebuild Status : 12% complete

    Number   Major   Minor   RaidDevice State
       0       8        1        0      active sync   /dev/sda1`

	mdstat := `md0 : active raid1 sda1[0]
      [>....................]  recovery = 12.6% (37043392/293039104) finish=127.5min speed=1234K/sec
`
	withReadProcMDStat(t, func() ([]byte, error) {
		return []byte(mdstat), nil
	})

	array, err := parseMdadmDetail("/dev/md0", output)
	if err != nil {
		t.Fatalf("parseMdadmDetail error: %v", err)
	}
	if array.RebuildSpeed != "1234K/sec" {
		t.Fatalf("expected rebuild speed, got %s", array.RebuildSpeed)
	}
	if array.Operation != "recovery" {
		t.Fatalf("expected operation=recovery, got %q", array.Operation)
	}
}

func TestParseDetailScrubOperation(t *testing.T) {
	output := `/dev/md2:
        Raid Level : raid5
             State : clean
    Active Devices : 3
   Working Devices : 3
    Failed Devices : 0

    Number   Major   Minor   RaidDevice State
       0       8        1        0      active sync   /dev/sdb1`

	mdstat := `md2 : active raid5 sdb1[0] sdc1[1] sdd1[2]
      [==>..................]  check = 12.6% (37043392/293039104) finish=127.5min speed=12000K/sec
`
	withReadProcMDStat(t, func() ([]byte, error) {
		return []byte(mdstat), nil
	})

	array, err := parseMdadmDetail("/dev/md2", output)
	if err != nil {
		t.Fatalf("parseMdadmDetail error: %v", err)
	}
	if array.Operation != "check" {
		t.Fatalf("expected operation=check, got %q", array.Operation)
	}
}

func TestGetMdstatProgressSectionExit(t *testing.T) {
	mdstat := `md0 : active raid1 sda1[0]
      [>....................]  recovery = 12.6% (37043392/293039104) finish=127.5min
md1 : active raid1 sdb1[0]
`
	withReadProcMDStat(t, func() ([]byte, error) {
		return []byte(mdstat), nil
	})

	op, speed := getMdstatProgress("/dev/md0")
	if op != "recovery" {
		t.Fatalf("expected op=recovery, got %q", op)
	}
	if speed != "" {
		t.Fatalf("expected empty speed, got %s", speed)
	}
}

func TestReadProcMDStatTooLarge(t *testing.T) {
	withReadFile(t, func(name string) ([]byte, error) {
		return make([]byte, maxMDStatBytes+1), nil
	})

	if _, err := readProcMDStat(); err == nil {
		t.Fatal("expected too-large mdstat error")
	}
}

func TestReadProcMDStatBoundsReadSize(t *testing.T) {
	readCloser := &countingReadCloser{remaining: make([]byte, maxMDStatBytes*2)}

	withOpenFileForRead(t, func(name string) (io.ReadCloser, error) {
		return readCloser, nil
	})

	if _, err := readProcMDStat(); err == nil {
		t.Fatal("expected too-large mdstat error")
	}
	if readCloser.readBytes != maxMDStatBytes+1 {
		t.Fatalf("expected capped read of %d bytes, got %d", maxMDStatBytes+1, readCloser.readBytes)
	}
}

func (r *countingReadCloser) Read(p []byte) (int, error) {
	if len(r.remaining) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.remaining)
	r.remaining = r.remaining[n:]
	r.readBytes += n
	return n, nil
}

func (r *countingReadCloser) Close() error {
	return nil
}

func TestResolveMdadmPathRejectsRelativeLookPath(t *testing.T) {
	withCommonMdadmPaths(t, nil)
	withMdadmLookPath(t, func(file string) (string, error) {
		return "mdadm", nil
	})
	withMdadmStat(t, func(name string) (os.FileInfo, error) {
		return nil, nil
	})

	if _, err := resolveMdadmPath(); err == nil {
		t.Fatal("expected relative path rejection")
	}
}

func TestResolveMdadmPathPrefersCommonAbsolutePath(t *testing.T) {
	withCommonMdadmPaths(t, []string{"/preferred/mdadm", "/unused/mdadm"})
	withMdadmStat(t, func(name string) (os.FileInfo, error) {
		if name == "/preferred/mdadm" {
			return nil, nil
		}
		return nil, errors.New("missing")
	})
	withMdadmLookPath(t, func(file string) (string, error) {
		return "/path/from/lookpath/mdadm", nil
	})

	path, err := resolveMdadmPath()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if path != "/preferred/mdadm" {
		t.Fatalf("expected preferred path, got %q", path)
	}
}

// The md module stays unloaded after a reboot once the last array is gone, and
// then there is no /proc/mdstat at all.
func TestCollectRAIDArraysTreatsMissingMDStatAsNoArrays(t *testing.T) {
	missing := func(string) (io.ReadCloser, error) {
		return nil, &os.PathError{Op: "open", Path: mdstatPath, Err: os.ErrNotExist}
	}
	withOpenFileForRead(t, missing)

	a := &Agent{logger: zerolog.Nop(), collector: &mockCollector{goos: "linux", raidArraysFn: CollectRAIDArrays}}
	if arrays, complete := a.collectRAIDArrays(context.Background()); len(arrays) != 0 || !complete {
		t.Fatalf("missing mdstat: arrays=%v complete=%v, want an empty complete inventory", arrays, complete)
	}

	withOpenFileForRead(t, func(string) (io.ReadCloser, error) {
		return nil, &os.PathError{Op: "open", Path: mdstatPath, Err: os.ErrPermission}
	})
	if _, complete := a.collectRAIDArrays(context.Background()); complete {
		t.Fatal("unreadable mdstat was reported as a complete inventory")
	}
}

func TestCollectRAIDArraysAvoidsMDStatPrefixAttributionAndRereads(t *testing.T) {
	mdstat := `Personalities : [raid1] [raid5]
md10 : active raid5 sda1[0] sdb1[1] sdc1[2]
      14649176064 blocks super 1.2 level 5, 512k chunk [3/3] [UUU]
      [==>..................]  check = 12.6% (37043392/293039104) finish=127.5min speed=12000K/sec

md1 : active raid1 sdd1[0] sde1[1]
      102400000 blocks super 1.2 [2/1] [U_]
      [====>................]  recovery = 45.0% (46080000/102400000) finish=20.0min speed=50000K/sec

md12 : active raid1 sdf1[0] sdg1[1]
      102400000 blocks super 1.2 [2/2] [UU]
unused devices: <none>
`
	detailByDevice := map[string]string{
		"/dev/md10": `/dev/md10:
        Raid Level : raid5
      Raid Devices : 3
     Total Devices : 3
             State : clean, checking
    Active Devices : 3
   Working Devices : 3
    Failed Devices : 0
     Spare Devices : 0`,
		"/dev/md1": `/dev/md1:
        Raid Level : raid1
      Raid Devices : 2
     Total Devices : 2
             State : active, degraded, recovering
    Active Devices : 1
   Working Devices : 2
    Failed Devices : 0
     Spare Devices : 1
    Rebuild Status : 45% complete`,
		"/dev/md12": `/dev/md12:
        Raid Level : raid1
      Raid Devices : 2
     Total Devices : 2
             State : clean
    Active Devices : 2
   Working Devices : 2
    Failed Devices : 0
     Spare Devices : 0`,
	}

	readCount := 0
	withResolveMdadmBinary(t, func() (string, error) { return "/usr/sbin/mdadm", nil })
	withReadProcMDStat(t, func() ([]byte, error) {
		readCount++
		return []byte(mdstat), nil
	})
	withRunCommandOutput(t, func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if len(args) == 1 && args[0] == "--version" {
			return []byte("mdadm"), nil
		}
		if len(args) == 2 && args[0] == "--detail" {
			if out, ok := detailByDevice[args[1]]; ok {
				return []byte(out), nil
			}
		}
		return nil, errors.New("unexpected mdadm call")
	})

	arrays, err := CollectRAIDArrays(context.Background())
	if err != nil {
		t.Fatalf("CollectRAIDArrays() error = %v", err)
	}
	if readCount != 1 {
		t.Fatalf("readProcMDStat calls = %d, want 1", readCount)
	}
	if len(arrays) != 3 {
		t.Fatalf("array count = %d, want 3", len(arrays))
	}

	byDevice := make(map[string]agentshost.RAIDArray, len(arrays))
	for _, array := range arrays {
		byDevice[array.Device] = array
	}

	if got := byDevice["/dev/md10"]; got.Operation != "check" || got.RebuildSpeed != "12000K/sec" || got.RebuildPercent != 12.6 {
		t.Fatalf("md10 = %+v, want check 12.6%% at 12000K/sec", got)
	}
	if got := byDevice["/dev/md1"]; got.Operation != "recovery" || got.RebuildSpeed != "50000K/sec" || got.RebuildPercent != 45 {
		t.Fatalf("md1 = %+v, want recovery 45%% at 50000K/sec", got)
	}
	if got := byDevice["/dev/md12"]; got.Operation != "" || got.RebuildSpeed != "" || got.RebuildPercent != 0 {
		t.Fatalf("md12 = %+v, want idle array without inherited operation", got)
	}
}
