package hostmetrics

import (
	"context"
	"errors"
	"testing"

	gomem "github.com/shirou/gopsutil/v4/mem"
)

func TestSwapUsageOnEachPlatform(t *testing.T) {
	const gib = 1 << 30
	orig := swapMemory
	t.Cleanup(func() { swapMemory = orig })
	for _, tc := range []struct {
		name, goos  string
		memory      gomem.VirtualMemoryStat
		swap        *gomem.SwapMemoryStat
		total, used int64
	}{
		{"mac", "darwin", gomem.VirtualMemoryStat{}, &gomem.SwapMemoryStat{Total: 4 * gib, Used: 3 * gib, Free: gib}, 4 * gib, 3 * gib},
		{"windows", "windows", gomem.VirtualMemoryStat{}, &gomem.SwapMemoryStat{Total: 8 * gib, Used: gib, Free: 7 * gib}, 8 * gib, gib},
		{"windows without a page file", "windows", gomem.VirtualMemoryStat{}, &gomem.SwapMemoryStat{Total: ^uint64(4095), Free: ^uint64(4095)}, 0, 0},
		{"freebsd without swap", "freebsd", gomem.VirtualMemoryStat{}, nil, 0, 0},
		{"linux", "linux", gomem.VirtualMemoryStat{SwapTotal: 2 * gib, SwapFree: gib}, nil, 2 * gib, gib},
		{"linux container without swap", "linux", gomem.VirtualMemoryStat{}, &gomem.SwapMemoryStat{Total: 8 * gib, Free: gib}, 0, 0},
	} {
		swapMemory = func(context.Context) (*gomem.SwapMemoryStat, error) {
			if tc.swap == nil {
				return nil, errors.New("no swap devices found")
			}
			return tc.swap, nil
		}
		if total, used := swapUsage(context.Background(), tc.goos, &tc.memory); total != tc.total || used != tc.used {
			t.Errorf("%s: swap = %d used of %d, want %d of %d", tc.name, used, total, tc.used, tc.total)
		}
	}
}
