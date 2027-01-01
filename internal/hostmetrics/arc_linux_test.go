//go:build linux

package hostmetrics

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestReadARCStats(t *testing.T) {
	const sample = `5 1 0x01 87 5704 54903991946
name                            type data
hits                            4    1234567
misses                          4    234567
c_max                           4    33554432000
`
	for _, tc := range []struct {
		name, counter string
		want          uint64
		missing       bool
		wantErr       bool
	}{
		{name: "observed size", counter: "16873652224", want: 16873652224},
		{name: "zero size", counter: "0"},
		{name: "no size row"},
		{name: "no file", missing: true},
		{name: "invalid size", counter: "not-a-counter", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "arcstats")
			if !tc.missing {
				data := sample
				if tc.counter != "" {
					data += fmt.Sprintf("size                            4    %s\n", tc.counter)
				}
				if err := os.WriteFile(path, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if got, err := readARCStats(path); (err != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("ARC bytes = %d, err=%v; want %d, want error=%t", got, err, tc.want, tc.wantErr)
			}
		})
	}
}

// Everything below /proc/spl shows the node's ARC inside an LXC, next to memory
// that lxcfs limits to the container.
func TestARCIsNotTakenFromContainerMemory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "arcstats")
	if err := os.WriteFile(path, []byte("5 1\nname type data\nsize 4 16873652224\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	origPath, origMounts := arcstatsPath, readMountInfo
	t.Cleanup(func() { arcstatsPath, readMountInfo = origPath, origMounts })
	arcstatsPath = path

	const proc = "1086 1085 0:61 / /proc rw,nosuid - proc proc rw\n"
	for name, tc := range map[string]struct {
		mounts string
		want   uint64
	}{
		"host": {proc, 16873652224},
		"LXC":  {proc + "1092 1086 0:53 /proc/meminfo /proc/meminfo rw,nosuid,nodev,relatime - fuse.lxcfs lxcfs rw,user_id=0\n", 0},
	} {
		t.Run(name, func(t *testing.T) {
			readMountInfo = func(string) ([]byte, error) { return []byte(tc.mounts), nil }
			if got, err := readARCSize(); err != nil || got != tc.want {
				t.Fatalf("ARC = %d, %v, want %d", got, err, tc.want)
			}
		})
	}
}
