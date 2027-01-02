//go:build darwin || freebsd

package hostmetrics

import (
	"context"
	"slices"
	"testing"

	godisk "github.com/shirou/gopsutil/v4/disk"
)

// The list that does not wait must still name every mount of this machine, with
// the two options the collector reads.
func TestListPartitionsMatchesTheWaitingList(t *testing.T) {
	got, err := listPartitions(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	want, err := godisk.PartitionsWithContext(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	key := func(part godisk.PartitionStat) string {
		key := part.Device + "\x00" + part.Mountpoint + "\x00" + part.Fstype
		for _, opt := range []string{"ro", "nobrowse"} {
			if slices.Contains(part.Opts, opt) {
				key += "\x00" + opt
			}
		}
		return key
	}
	listed := map[string]bool{}
	for _, part := range got {
		listed[key(part)] = true
	}
	for _, part := range want {
		if part.Mountpoint != "" && !listed[key(part)] {
			t.Errorf("mount %+v is missing from %+v", part, got)
		}
	}
}
