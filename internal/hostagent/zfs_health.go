package hostagent

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/boundedexec"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

const (
	maxReportedZFSPools       = 64
	maxReportedZFSPoolDevices = 64
)

// zfsDeviceGroupPattern matches the rows of `zpool status` that group disks.
// Their state only repeats what the pool and the disks below them say.
var zfsDeviceGroupPattern = regexp.MustCompile(`^(mirror|raidz[1-3]?|draid[^/]*|replacing|spare)-\d+$`)

// collectZFSPoolHealth reads the state of every imported pool. complete is true
// only when the whole list was read, so a pool missing from it was exported or
// destroyed. Machines without ZFS return nil, false.
func (a *Agent) collectZFSPoolHealth(ctx context.Context) (pools []agentshost.ZFSPool, complete bool) {
	switch a.collector.GOOS() {
	case "linux", "freebsd":
	default:
		return nil, false
	}
	zpoolPath, err := resolveZpoolPath()
	if err != nil {
		return nil, false
	}
	listCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := zpoolRun(listCtx, zpoolPath, "list", "-H", "-o", "name,health")
	if err != nil {
		a.logger.Debug().Err(err).Msg("Failed to read ZFS pool states")
		return nil, false
	}
	pools, complete = parseZpoolHealthList(string(out))

	stuck := false
	for i := range pools {
		pool := &pools[i]
		pool.DetailsUnread = true
		if stuck {
			continue
		}
		statusCtx, cancelStatus := context.WithTimeout(ctx, 5*time.Second)
		status, err := zpoolRun(statusCtx, zpoolPath, "status", "-P", pool.Name)
		cancelStatus()
		if err != nil {
			a.logger.Debug().Err(err).Str("pool", pool.Name).Msg("Failed to read ZFS pool status")
			// Waiting for one stuck pool per report is enough.
			stuck = errors.Is(err, boundedexec.ErrAbandoned)
			continue
		}
		parseZpoolStatusHealth(pool, string(status))
	}
	return pools, complete
}

func parseZpoolHealthList(output string) (pools []agentshost.ZFSPool, complete bool) {
	complete = true
	for _, line := range strings.Split(output, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 || len(pools) == maxReportedZFSPools {
			complete = false
			continue
		}
		pools = append(pools, agentshost.ZFSPool{Name: fields[0], State: strings.ToUpper(fields[1])})
	}
	return pools, complete
}

// parseZpoolStatusHealth adds the error counts, the scrub or resilver line and
// the disks that are not well to pool, from `zpool status -P <pool>`:
//
//	  scan: resilver in progress since Fri Jan  1 10:00:00 2027
//	config:
//	    NAME                      STATE     READ WRITE CKSUM
//	    tank                      DEGRADED     0     0     0
//	      mirror-0                DEGRADED     0     0     0
//	        /dev/sda1             ONLINE       0     0     0
//	        1234567890            UNAVAIL      0     0     0  was /dev/sdb1
//	errors: No known data errors
func parseZpoolStatusHealth(pool *agentshost.ZFSPool, output string) {
	inConfig := false
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		if label, value, ok := strings.Cut(line, ":"); ok && !inConfig || strings.HasPrefix(line, "errors:") {
			value = strings.TrimSpace(value)
			switch label {
			case "scan", "scrub":
				pool.Scan = value
			case "config":
				inConfig = true
			case "errors":
				inConfig = false
				pool.DataErrors, pool.DataErrorsRead = parseZpoolDataErrors(value)
			}
			continue
		}
		fields := strings.Fields(line)
		if !inConfig || len(fields) < 2 || fields[0] == "NAME" {
			continue
		}
		device := agentshost.ZFSPoolDevice{Name: fields[0], State: strings.ToUpper(fields[1])}
		if len(fields) >= 5 {
			device.ReadErrors = parseZpoolErrorCount(fields[2])
			device.WriteErrors = parseZpoolErrorCount(fields[3])
			device.ChecksumErrors = parseZpoolErrorCount(fields[4])
		}
		if fields[0] == pool.Name {
			pool.DetailsUnread = false
			pool.ReadErrors = device.ReadErrors
			pool.WriteErrors = device.WriteErrors
			pool.ChecksumErrors = device.ChecksumErrors
			continue
		}
		if zfsDeviceGroupPattern.MatchString(fields[0]) {
			continue
		}
		// A missing disk is listed by number, with its last path behind it.
		if len(fields) >= 7 && fields[5] == "was" {
			device.Name = fields[6]
		}
		healthy := device.State == "ONLINE" || device.State == "AVAIL" || device.State == "INUSE"
		if healthy && device.ReadErrors == 0 && device.WriteErrors == 0 && device.ChecksumErrors == 0 {
			continue
		}
		if len(pool.Devices) < maxReportedZFSPoolDevices {
			pool.Devices = append(pool.Devices, device)
		}
	}
}

// parseZpoolDataErrors reads "No known data errors" and "3 data errors, use
// '-v' for a list". Any other text, such as a list that this user may not read,
// leaves the count unknown.
func parseZpoolDataErrors(text string) (count int64, read bool) {
	if strings.EqualFold(text, "No known data errors") {
		return 0, true
	}
	number, rest, ok := strings.Cut(text, " ")
	if !ok || !strings.HasPrefix(rest, "data error") {
		return 0, false
	}
	count, err := strconv.ParseInt(number, 10, 64)
	return count, err == nil && count >= 0
}

// parseZpoolErrorCount reads the counts zpool shortens, such as 1.2K.
func parseZpoolErrorCount(text string) int64 {
	scale := 1.0
	if text != "" {
		if power := strings.IndexByte("KMGTPE", text[len(text)-1]); power >= 0 {
			for ; power >= 0; power-- {
				scale *= 1024
			}
			text = text[:len(text)-1]
		}
	}
	value, err := strconv.ParseFloat(text, 64)
	if err != nil || value < 0 || value*scale > 1<<62 {
		return 0
	}
	return int64(value * scale)
}
