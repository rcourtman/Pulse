package hostmetrics

import (
	"context"
	"runtime"
	"slices"
	"testing"

	godisk "github.com/shirou/gopsutil/v4/disk"
)

const mixedMountInfo = `22 1 8:1 / / rw,relatime shared:1 - ext4 /dev/sda1 rw,errors=remount-ro
30 22 8:17 / /mnt/archive ro,relatime shared:2 - ext4 /dev/sdb1 ro
31 22 8:33 / /mnt/failed rw,relatime shared:3 - ext4 /dev/sdc1 ro,errors=remount-ro
32 22 8:49 / /srv/data rw,relatime shared:4 - ext4 /dev/sdd1 rw
33 22 8:49 /pub /pub ro,relatime shared:5 - ext4 /dev/sdd1 rw
34 22 0:50 / /tank/replica ro,relatime shared:6 - zfs tank/replica ro,xattr
35 22 8:65 / /mnt/old\040photos ro,relatime - ext4 /dev/sde1 ro
not a mount line
`

func TestParseMountProtectionsKeepsBothFlags(t *testing.T) {
	got := parseMountProtections(mixedMountInfo)
	want := map[string]mountProtection{
		"/":               {},
		"/mnt/archive":    {mount: true, filesystem: true},
		"/mnt/failed":     {filesystem: true},
		"/srv/data":       {},
		"/pub":            {mount: true},
		"/tank/replica":   {mount: true, filesystem: true},
		"/mnt/old photos": {mount: true, filesystem: true},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for point, protection := range want {
		if got[point] != protection {
			t.Errorf("%s = %+v, want %+v", point, got[point], protection)
		}
	}
}

// Everything here is full. A disk somebody mounted read-only has no space to
// run out of. A disk the kernel stopped writing to must not disappear just as
// it fails, and a read-only view must not hide the disk behind it.
func TestCollectDisksKeepsAFailedDiskAndDropsAReadOnlyArchive(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only Linux records the two flags apart")
	}
	originalPartitions, originalUsage, originalRead := diskPartitions, diskUsage, readMountInfo
	t.Cleanup(func() { diskPartitions, diskUsage, readMountInfo = originalPartitions, originalUsage, originalRead })
	readMountInfo = func(string) ([]byte, error) { return []byte(mixedMountInfo), nil }
	partitions := []godisk.PartitionStat{
		{Device: "/dev/sda1", Mountpoint: "/", Fstype: "ext4", Opts: []string{"rw"}},
		{Device: "/dev/sdb1", Mountpoint: "/mnt/archive", Fstype: "ext4", Opts: []string{"ro"}},
		{Device: "/dev/sdc1", Mountpoint: "/mnt/failed", Fstype: "ext4", Opts: []string{"ro"}},
		{Device: "/dev/sdd1", Mountpoint: "/srv/data", Fstype: "ext4", Opts: []string{"rw"}},
		{Device: "/dev/sdd1", Mountpoint: "/pub", Fstype: "ext4", Opts: []string{"ro"}},
	}
	diskPartitions = func(context.Context, bool) ([]godisk.PartitionStat, error) { return partitions, nil }
	diskUsage = func(_ context.Context, path string) (*godisk.UsageStat, error) {
		return &godisk.UsageStat{Path: path, Total: 1000, Used: 1000, UsedPercent: 100}, nil
	}
	reported := func(include ...string) []string {
		var points []string
		for _, disk := range collectDisksWithIncludes(context.Background(), nil, include) {
			points = append(points, disk.Mountpoint)
		}
		return points
	}

	want := []string{"/", "/mnt/failed", "/srv/data"}
	if got := reported(); !slices.Equal(got, want) {
		t.Errorf("reported %v, want %v", got, want)
	}
	slices.Reverse(partitions)
	if got := reported(); !slices.Equal(got, want) {
		t.Errorf("in the other order reported %v, want %v", got, want)
	}
	if got := reported("/mnt/archive"); !slices.Contains(got, "/mnt/archive") {
		t.Errorf("lost the selected archive: %v", got)
	}
	// A container can see a host's disk only through a read-only bind.
	partitions = []godisk.PartitionStat{{Device: "/dev/sdd1", Mountpoint: "/pub", Fstype: "ext4", Opts: []string{"ro"}}}
	if got := reported(); !slices.Equal(got, []string{"/pub"}) {
		t.Errorf("lost the only view of a writable disk: %v", got)
	}
}

func TestCollectDisksKeepsReadOnlyRootAndZFS(t *testing.T) {
	everything := map[string]mountProtection{
		"/":             {mount: true, filesystem: true},
		"/tank/replica": {mount: true, filesystem: true},
	}
	for point, fstype := range map[string]string{"/": "ext4", "/tank/replica": "zfs"} {
		if skipsReadOnlyMount(godisk.PartitionStat{Mountpoint: point, Fstype: fstype}, everything[point]) {
			t.Errorf("%s would disappear from Pulse", point)
		}
	}
}
