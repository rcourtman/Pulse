package agentupdate

import (
	"context"
	"fmt"
	"time"

	"github.com/shirou/gopsutil/v4/disk"
)

// stagingCheckInterval is how often a full staging volume is checked for room.
const stagingCheckInterval = 30 * time.Second

var stagingUsage = disk.UsageWithContext

// stagingShortage is safe to revisit after the incomplete file has been
// removed. Never classify a failure during activation as a reason to retry.
type stagingShortage struct {
	dir       string
	required  uint64
	available uint64
	cause     error
}

func (s *stagingShortage) Error() string {
	const mib = 1 << 20
	if s.cause != nil {
		return fmt.Sprintf("not enough disk space in %s for the agent update", s.dir)
	}
	return fmt.Sprintf("not enough disk space in %s (need %d MiB, have %d MiB)", s.dir, (s.required+mib-1)/mib, s.available/mib)
}

func (s *stagingShortage) Unwrap() error { return s.cause }

func (s *stagingShortage) resolved(ctx context.Context) bool {
	usage, err := stagingUsage(ctx, s.dir)
	if err != nil {
		return false
	}
	if s.cause != nil {
		return usage.Free > s.available
	}
	return usage.Free >= s.required
}

func checkStagingSpace(ctx context.Context, dir string, size int64) error {
	// A reverse proxy may stream the binary without Content-Length.
	if size > 0 {
		if usage, err := stagingUsage(ctx, dir); err == nil && usage.Free < uint64(size) {
			return &stagingShortage{dir: dir, required: uint64(size), available: usage.Free}
		}
	}
	return nil
}

func stagingWriteError(dir string, err error) error {
	if err != nil && isDiskFull(err) {
		return &stagingShortage{dir: dir, cause: err}
	}
	return err
}
