package hostmetrics

import (
	"context"
	"testing"

	godisk "github.com/shirou/gopsutil/v4/disk"
)

// Kernels differ on whether a multipath NVMe disk counts the I/O of its paths.
func TestCollectDiskIOCountsMultipathNVMeOnce(t *testing.T) {
	orig := diskIOCounters
	t.Cleanup(func() { diskIOCounters = orig })
	path := godisk.IOCountersStat{ReadBytes: 1000, WriteBytes: 400, ReadCount: 10, WriteCount: 4, IoTime: 7}
	for name, head := range map[string]godisk.IOCountersStat{
		"disk counts too": path,
		"only the path":   {},
	} {
		t.Run(name, func(t *testing.T) {
			diskIOCounters = func(context.Context, ...string) (map[string]godisk.IOCountersStat, error) {
				return map[string]godisk.IOCountersStat{"nvme0n1": head, "nvme0c0n1": path, "sda": {ReadBytes: 5}}, nil
			}
			got := collectDiskIO(context.Background(), nil)
			if len(got) != 2 || got[0].Device != "nvme0n1" || got[1].Device != "sda" {
				t.Fatalf("devices = %+v, want nvme0n1 and sda", got)
			}
			if got[0].ReadBytes != 1000 || got[0].WriteBytes != 400 || got[0].ReadOps != 10 || got[0].IOTime != 7 {
				t.Fatalf("nvme0n1 = %+v, want the traffic once", got[0])
			}
		})
	}
}
