package hostmetrics

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	gopsutilcommon "github.com/shirou/gopsutil/v4/common"
	godisk "github.com/shirou/gopsutil/v4/disk"
)

// mountProtection keeps apart the two places Linux records read-only. gopsutil
// merges them into one "ro", which cannot tell these cases from each other:
//
//	mount and filesystem  somebody mounted it read-only, such as an archive
//	filesystem alone      the kernel stopped writes after a disk error
//	mount alone           a read-only view of a disk that still takes writes
type mountProtection struct {
	mount      bool
	filesystem bool
}

// deliberate is true for a filesystem that was mounted read-only on purpose.
// Nothing can fill it up, so its capacity says nothing about the machine.
func (m mountProtection) deliberate() bool { return m.mount && m.filesystem }

var readMountInfo = os.ReadFile

// mountProtections looks up only the mounts that read as read-only. A mount it
// cannot settle is left out and keeps being reported.
func mountProtections(ctx context.Context, partitions []godisk.PartitionStat) map[string]mountProtection {
	found := map[string]mountProtection{}
	for _, part := range partitions {
		if slices.Contains(part.Opts, "ro") {
			// Outside Linux there is only the one flag.
			found[part.Mountpoint] = mountProtection{mount: true, filesystem: true}
		}
	}
	if len(found) == 0 || runtime.GOOS != "linux" {
		return found
	}
	for _, path := range mountInfoPaths(mountEnumerationContext(ctx)) {
		if raw, err := readMountInfo(path); err == nil {
			return parseMountProtections(string(raw))
		}
	}
	return nil
}

// mountInfoPaths follows gopsutil, so both read the same mount namespace.
func mountInfoPaths(ctx context.Context) []string {
	env, _ := ctx.Value(gopsutilcommon.EnvKey).(gopsutilcommon.EnvMap)
	setting := func(key gopsutilcommon.EnvKeyType) string {
		if value := env[key]; value != "" {
			return value
		}
		return os.Getenv(string(key))
	}
	if path := setting(gopsutilcommon.HostProcMountinfo); path != "" {
		return []string{filepath.Join(filepath.Dir(path), "mountinfo")}
	}
	proc := setting(gopsutilcommon.HostProcEnvKey)
	if proc == "" {
		proc = "/proc"
	}
	return []string{filepath.Join(proc, "1", "mountinfo"), filepath.Join(proc, "self", "mountinfo")}
}

// parseMountProtections reads proc_pid_mountinfo(5):
//
//	36 35 98:0 /root /mnt rw,noatime master:1 - ext4 /dev/sda1 ro,errors=remount-ro
func parseMountProtections(raw string) map[string]mountProtection {
	found := map[string]mountProtection{}
	for _, line := range strings.Split(raw, "\n") {
		before, after, ok := strings.Cut(line, " - ")
		if !ok {
			continue
		}
		mount, filesystem := strings.Fields(before), strings.Fields(after)
		if len(mount) < 6 || len(filesystem) < 3 {
			continue
		}
		point := unescapeMountPoint(mount[4])
		if _, seen := found[point]; seen {
			// The collector also keeps the first mount at a path.
			continue
		}
		found[point] = mountProtection{
			mount:      slices.Contains(strings.Split(mount[5], ","), "ro"),
			filesystem: slices.Contains(strings.Split(filesystem[2], ","), "ro"),
		}
	}
	return found
}

// unescapeMountPoint undoes the octal escapes the kernel uses for spaces, tabs,
// line breaks and backslashes in a path.
func unescapeMountPoint(path string) string {
	if !strings.Contains(path, `\`) {
		return path
	}
	var out strings.Builder
	for i := 0; i < len(path); i++ {
		if path[i] == '\\' && i+3 < len(path) {
			if value, err := strconv.ParseUint(path[i+1:i+4], 8, 8); err == nil {
				out.WriteByte(byte(value))
				i += 3
				continue
			}
		}
		out.WriteByte(path[i])
	}
	return out.String()
}
