package monitoring

import (
	"context"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

type backupNodeClock interface {
	GetNodeTimeZone(context.Context, string) (*time.Location, error)
}

// A failed optional clock read must not discard a valid guest verdict or
// consume the remaining log budget on repeated reads of the same node.
func backupNodeLocations(ctx context.Context, client PVEClientInterface) func(string) *time.Location {
	// Share the time allowance across nodes, charging only the optional
	// lookups. Log downloads between reads do not consume this allowance.
	remaining := 2 * time.Second
	zones := make(map[string]*time.Location)
	return func(node string) *time.Location {
		provider, ok := client.(backupNodeClock)
		if !ok || node == "" {
			return nil
		}
		if zone, seen := zones[node]; seen {
			return zone
		}
		if remaining <= 0 || ctx.Err() != nil {
			return nil
		}
		start := time.Now()
		readCtx, cancel := context.WithTimeout(ctx, remaining)
		defer cancel()
		zone, err := provider.GetNodeTimeZone(readCtx, node)
		remaining -= time.Since(start)
		if err != nil {
			zone = nil
		}
		zones[node] = zone
		return zone
	}
}

// The parent has absolute timestamps. A local time is evidence only if
// exactly one instant within that parent maps to it. Walk zone transitions
// so a repeated hour can be disambiguated by the parent, never by a guess.
func backupWallTime(value string, zone *time.Location, job models.BackupTask) time.Time {
	if zone == nil || job.StartTime.Unix() <= 0 || !job.EndTime.After(job.StartTime) || job.EndTime.Sub(job.StartTime) > 48*time.Hour {
		return time.Time{}
	}
	wall, err := time.Parse(time.DateTime, value)
	if err != nil || wall.Format(time.DateTime) != value {
		return time.Time{}
	}
	var match time.Time
	for cursor := job.StartTime.In(zone); !cursor.After(job.EndTime); {
		_, offset := cursor.Zone()
		candidate := wall.Add(-time.Duration(offset) * time.Second)
		if !candidate.Before(job.StartTime) && !candidate.After(job.EndTime) && candidate.In(zone).Format(time.DateTime) == value {
			if !match.IsZero() && !match.Equal(candidate) {
				return time.Time{}
			}
			match = candidate
		}
		_, next := cursor.ZoneBounds()
		if next.IsZero() || !next.After(cursor) {
			break
		}
		cursor = next
	}
	return match
}

// Each wall-clock line must immediately follow its own marker. A duplicate
// section or verdict cannot establish which attempt supplied the timestamps.
type guestClock struct {
	start, end string
	invalid    bool
}

func guestClockLine(lines []proxmox.TaskLogLine, i int, prefix string) string {
	if i+1 >= len(lines) {
		return ""
	}
	value, ok := strings.CutPrefix(strings.TrimSpace(lines[i+1].Text), prefix)
	if !ok || len(value) != len(time.DateTime) {
		return ""
	}
	return value
}

// Only complete logs reach this point. Keep the compact timestamp pairs if
// the optional node clock is unavailable so it can recover without another
// full log fetch. Never cache raw log lines.
func qualifyGuestTiming(job models.BackupTask, clocks map[int]guestClock, guests []models.BackupTask, location func(string) *time.Location) map[int]guestClock {
	if len(clocks) == 0 {
		return nil
	}
	zone := location(job.Node)
	if zone == nil {
		return clocks
	}
	for i := range guests {
		guest := &guests[i]
		c, ok := clocks[guest.VMID]
		if !ok {
			continue
		}
		start := backupWallTime(c.start, zone, job)
		end := backupWallTime(c.end, zone, job)
		if start.IsZero() || !end.After(start) {
			continue
		}
		if backupTaskSucceeded(guest.Status) && (guest.EndTimeFromParent || guest.EndTime.Sub(guest.StartTime) != end.Sub(start)) {
			continue
		}
		guest.StartTime = start
		guest.EndTime = end
		guest.EndTimeFromParent = false
		guest.GuestTimingRecorded = true
	}
	return nil
}
