package hostmetrics

import (
	"context"
	"testing"

	godisk "github.com/shirou/gopsutil/v4/disk"
)

// A disk with x-systemd.automount in fstab is mounted on top of an autofs
// placeholder at the same path, which the kernel lists first.
func TestCollectDisksReportsAutomountedDisk(t *testing.T) {
	origPartitions, origUsage, origMounts := diskPartitions, diskUsage, readMountInfo
	t.Cleanup(func() { diskPartitions, diskUsage, readMountInfo = origPartitions, origUsage, origMounts })
	diskPartitions = func(context.Context, bool) ([]godisk.PartitionStat, error) {
		return []godisk.PartitionStat{
			{Device: "/dev/sda1", Mountpoint: "/", Fstype: "ext4", Opts: []string{"rw"}},
			{Device: "systemd-1", Mountpoint: "/mnt/backup", Fstype: "autofs", Opts: []string{"rw"}},
			{Device: "systemd-1", Mountpoint: "/mnt/idle", Fstype: "autofs", Opts: []string{"rw"}},
			{Device: "/dev/sdb1", Mountpoint: "/mnt/backup", Fstype: "xfs", Opts: []string{"rw"}},
		}, nil
	}
	diskUsage = func(_ context.Context, path string) (*godisk.UsageStat, error) {
		if path == "/mnt/idle" {
			t.Error("asked an idle automount for its usage, which would mount it")
		}
		total := uint64(len(path)) << 30
		return &godisk.UsageStat{Total: total, Used: total / 2, Free: total / 2, UsedPercent: 50}, nil
	}

	disks := collectDisksWithIncludes(context.Background(), nil, nil)
	if len(disks) != 2 || disks[1].Device != "/dev/sdb1" || disks[1].Mountpoint != "/mnt/backup" || disks[1].Filesystem != "xfs" {
		t.Fatalf("disks = %+v, want / and the mounted backup disk", disks)
	}
}

func TestParseMountProtectionsUsesTheVisibleMount(t *testing.T) {
	got := parseMountProtections("50 30 0:45 / /mnt/a ro - autofs systemd-1 ro\n51 50 8:17 / /mnt/a rw - xfs /dev/sdb1 rw\n")
	if got["/mnt/a"].deliberate() {
		t.Fatalf("protection = %+v, want that of the disk on top", got["/mnt/a"])
	}
}
