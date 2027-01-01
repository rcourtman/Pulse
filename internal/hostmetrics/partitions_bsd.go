//go:build darwin || freebsd

package hostmetrics

import (
	"context"
	"runtime"

	godisk "github.com/shirou/gopsutil/v4/disk"
	"golang.org/x/sys/unix"
)

// macOSDontBrowse is MNT_DONTBROWSE, which FreeBSD does not have.
const macOSDontBrowse = 0x100000

// listPartitions lists mounts without asking each filesystem for fresh numbers.
// gopsutil passes MNT_WAIT, which blocks for as long as the server behind any
// one network mount stays silent, and the whole report with it. Capacity is
// read later, one mount at a time and with a time limit.
func listPartitions(context.Context, bool) ([]godisk.PartitionStat, error) {
	count, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil {
		return nil, err
	}
	// Leave room for filesystems mounted between the two calls.
	mounts := make([]unix.Statfs_t, count+8)
	if count, err = unix.Getfsstat(mounts, unix.MNT_NOWAIT); err != nil {
		return nil, err
	}
	partitions := make([]godisk.PartitionStat, 0, count)
	for i := range mounts[:count] {
		mount := &mounts[i]
		opts := []string{"rw"}
		if uint64(mount.Flags)&unix.MNT_RDONLY != 0 {
			opts = []string{"ro"}
		}
		if runtime.GOOS == "darwin" && uint64(mount.Flags)&macOSDontBrowse != 0 {
			opts = append(opts, "nobrowse")
		}
		partitions = append(partitions, godisk.PartitionStat{
			Device:     unix.ByteSliceToString(mount.Mntfromname[:]),
			Mountpoint: unix.ByteSliceToString(mount.Mntonname[:]),
			Fstype:     unix.ByteSliceToString(mount.Fstypename[:]),
			Opts:       opts,
		})
	}
	return partitions, nil
}
