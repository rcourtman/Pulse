package fsfilters

import (
	"regexp"
	"strings"
)

var readOnlyFilesystemPatterns = []struct {
	reason     string
	substrings []string
}{
	{reason: "erofs", substrings: []string{"erofs"}},
	{reason: "squashfs", substrings: []string{"squashfs", "squash-fs"}},
	{reason: "iso9660", substrings: []string{"iso9660"}},
	{reason: "cdfs", substrings: []string{"cdfs"}},
	{reason: "udf", substrings: []string{"udf"}},
	{reason: "cramfs", substrings: []string{"cramfs"}},
	{reason: "romfs", substrings: []string{"romfs"}},
}

// ReadOnlyFilesystemReason returns a label explaining why a filesystem should be
// ignored for usage calculations, along with a boolean indicating whether it is
// a read-only filesystem that always reports full usage. This helps us avoid
// false positives from immutable root images (overlay/squashfs/erofs) that ship
// with Home Assistant OS and similar appliances, as well as snap mounts on Ubuntu
// systems (see issues #505, #690).
func ReadOnlyFilesystemReason(fsType string, totalBytes, usedBytes uint64) (string, bool) {
	ft := strings.ToLower(strings.TrimSpace(fsType))
	if ft == "" {
		return "", false
	}

	// Common read-only filesystem types used for immutable system partitions.
	for _, pattern := range readOnlyFilesystemPatterns {
		for _, needle := range pattern.substrings {
			if strings.Contains(ft, needle) {
				return pattern.reason, true
			}
		}
	}

	// Overlay-style filesystems can report 100% usage even though writes are
	// redirected elsewhere. Treat them as read-only when the reported usage is
	// saturated so we fall back to the writable layer metrics instead.
	if strings.Contains(ft, "overlay") || strings.Contains(ft, "overlayfs") {
		if totalBytes > 0 && usedBytes >= totalBytes {
			return "overlay", true
		}
	}

	return "", false
}

// ShouldIgnoreReadOnlyFilesystem reports whether the filesystem should be
// skipped from usage aggregation.
func ShouldIgnoreReadOnlyFilesystem(fsType string, totalBytes, usedBytes uint64) bool {
	_, skip := ReadOnlyFilesystemReason(fsType, totalBytes, usedBytes)
	return skip
}

// virtualFSTypes are filesystem types that represent virtual/pseudo filesystems
// which should not be counted toward disk usage.
var virtualFSTypes = map[string]bool{
	"tmpfs":      true,
	"devtmpfs":   true,
	"cgroup":     true,
	"cgroup2":    true,
	"sysfs":      true,
	"proc":       true,
	"devpts":     true,
	"securityfs": true,
	"debugfs":    true,
	"tracefs":    true,
	"fusectl":    true,
	"configfs":   true,
	"pstore":     true,
	"hugetlbfs":  true,
	"mqueue":     true,
	"bpf":        true,
	"overlay":    true, // Docker/container overlay filesystems (issue #942)
	"overlayfs":  true, // Alternative overlay name
	"autofs":     true, // Systemd automount placeholders (issue #942)
	"fdescfs":    true, // FreeBSD file descriptor filesystem
	"devfs":      true, // FreeBSD device filesystem
	"procfs":     true, // FreeBSD name for proc; jails mount it under their own root
	"linprocfs":  true, // FreeBSD Linux proc compatibility layer
	"linsysfs":   true, // FreeBSD Linux sys compatibility layer
	"nullfs":     true, // FreeBSD loopback view of an existing directory tree
}

// networkFSPatterns are substrings that indicate network/remote filesystems.
// Do not treat generic "fuse" as remote: some FUSE filesystems such as
// mergerfs are local user-space filesystems and should participate in host
// disk usage and alerting just like ext4/xfs mounts.
var networkFSPatterns = []string{"sshfs", "9p", "nfs", "cifs", "smb", "afpfs", "webdav"}

// specialMountPrefixes are mountpoint prefixes that indicate system mounts.
var specialMountPrefixes = []string{
	"/dev",
	"/proc",
	"/sys",
	"/run",
	"/var/run/", // FreeBSD: /var/run is not a symlink to /run
	"/snap",
	"/System/Volumes/", // macOS APFS system/data/preboot/update companion volumes
	"/Library/Developer/CoreSimulator/Volumes/", // Xcode simulator runtime disk images
	"/Volumes/.timemachine/",                    // macOS Time Machine snapshot and destination mounts
}

// specialMountpoints are exact mountpoints that represent platform plumbing
// rather than operator-managed capacity.
var specialMountpoints = map[string]bool{
	"/boot/efi":      true,
	"/boot/firmware": true,
	"/etc/pve":       true,
	"/var/run":       true,
}

// containerOverlayPatterns detect container overlay filesystem paths from various
// container runtimes (Docker, Podman, LXC, EnhanceCP, etc.) that may not be in
// standard locations. These paths should be excluded from disk usage as they
// represent container layers, not actual storage usage.
var containerOverlayPatterns = []string{
	"/overlay2/",
	"/overlay/",
	"/diff/",
	"/merged",
}

// containerPathPrefixes detect container-related paths that should be excluded
// from disk usage, even if they don't contain "/containers/".
var containerPathPrefixes = []string{
	"/mnt/.ix-apps/docker/", // TrueNAS SCALE Docker overlay mounts
}

// A runtime's data directory can be a separately mounted real disk (#3444).
// Exclude its layer trees, not the backing mount or persistent data volumes.
// Keep path checks as well as type checks: bind-mounted layers can report the
// underlying ext4/xfs/btrfs type instead of "overlay".
var containerLayerMountPrefixes = []string{
	"/var/lib/docker/overlay2",
	"/var/lib/docker/overlay",
	"/var/lib/docker/aufs",
	"/var/lib/docker/devicemapper/mnt",
	"/var/lib/docker/btrfs/subvolumes",
	"/var/lib/docker/zfs/graph",
	"/var/lib/docker/vfs/dir",
	"/var/lib/containers/storage/overlay",
	"/var/lib/containers/storage/overlay2",
	"/var/lib/containers/storage/btrfs/subvolumes",
	"/var/lib/containers/storage/zfs/graph",
	"/var/lib/containers/storage/vfs/dir",
}

// transientMountPatterns identify OS-managed mounts whose lifetime follows an
// application launch rather than operator-managed storage. They must not
// participate in capacity inventory or alerting.
var transientMountPatterns = []string{
	"/AppTranslocation/", // macOS Gatekeeper translocated application image
}

// ShouldSkipFilesystem determines if a filesystem should be excluded from disk
// usage aggregation. It checks for read-only filesystems, virtual/pseudo filesystems,
// network mounts, and special system mountpoints. Returns skip=true if the filesystem
// should be excluded, along with a list of reason strings.
func ShouldSkipFilesystem(fsType, mountpoint string, totalBytes, usedBytes uint64) (skip bool, reasons []string) {
	fsTypeLower := strings.ToLower(strings.TrimSpace(fsType))
	mountpoint = strings.TrimSpace(mountpoint)

	// Check read-only filesystems (existing logic)
	if reason, isReadOnly := ReadOnlyFilesystemReason(fsType, totalBytes, usedBytes); isReadOnly {
		reasons = append(reasons, "read-only-"+reason)
	}

	// Check virtual filesystem types
	if virtualFSTypes[fsTypeLower] {
		reasons = append(reasons, "special-fs-type")
	}

	// Check network filesystem patterns
	for _, pattern := range networkFSPatterns {
		if strings.Contains(fsTypeLower, pattern) {
			reasons = append(reasons, "special-fs-type")
			break
		}
	}

	// Check special mountpoint prefixes
	for _, prefix := range specialMountPrefixes {
		// These identify directories, not arbitrary string prefixes. A local
		// /snapshots or /runtime volume is not a child of /snap or /run.
		directory := strings.TrimSuffix(prefix, "/")
		// Inspect the boundary instead of allocating a slash-suffixed prefix
		// for each directory on every disk poll.
		if strings.HasPrefix(mountpoint, directory) &&
			(len(mountpoint) == len(directory) || mountpoint[len(directory)] == '/') {
			reasons = append(reasons, "special-mountpoint")
			break
		}
	}

	// Check specific special mountpoints
	if specialMountpoints[mountpoint] {
		reasons = append(reasons, "special-mountpoint")
	}

	for _, directory := range containerLayerMountPrefixes {
		if strings.HasPrefix(mountpoint, directory) &&
			(len(mountpoint) == len(directory) || mountpoint[len(directory)] == '/') {
			reasons = append(reasons, "container-overlay")
			break
		}
	}

	for _, pattern := range transientMountPatterns {
		if strings.Contains(mountpoint, pattern) {
			reasons = append(reasons, "transient-mountpoint")
			break
		}
	}

	// Windows System Reserved partition
	if mountpoint == "System Reserved" || strings.Contains(mountpoint, "System Reserved") {
		reasons = append(reasons, "special-mountpoint")
	}

	// Check for container overlay paths from various runtimes in non-standard locations
	// (e.g., /var/local/enhance/containers/*/overlay/merged). Related to #790.
	if strings.Contains(mountpoint, "/containers/") {
		for _, pattern := range containerOverlayPatterns {
			if strings.Contains(mountpoint, pattern) {
				reasons = append(reasons, "container-overlay")
				break
			}
		}
	}

	// Check for container paths that don't follow the /containers/ pattern
	// (e.g., TrueNAS SCALE uses /mnt/.ix-apps/docker/overlay2/...). Related to #718.
	for _, prefix := range containerPathPrefixes {
		if strings.HasPrefix(mountpoint, prefix) {
			reasons = append(reasons, "container-overlay")
			break
		}
	}

	// EnhanceCP uses /var/container_tmp/{uuid}/merged for container overlays.
	// Filter these as they're ephemeral container layers, not user storage. Related to #790.
	if strings.Contains(mountpoint, "/container_tmp/") {
		for _, pattern := range containerOverlayPatterns {
			if strings.Contains(mountpoint, pattern) {
				reasons = append(reasons, "container-overlay")
				break
			}
		}
	}

	return len(reasons) > 0, reasons
}

// IsHiddenSystemMount reports whether the mount options mark the filesystem
// as not a path to user data. macOS sets nobrowse (MNT_DONTBROWSE) on APFS
// companion volumes, simulator runtimes and every Time Machine mount,
// including the backup disk image whose advertised capacity is the sparse
// bundle's ceiling rather than the destination's real space.
func IsHiddenSystemMount(opts []string) bool {
	for _, opt := range opts {
		if opt == "nobrowse" {
			return true
		}
	}
	return false
}

// MatchesUserExclude checks if a mountpoint matches any user-defined exclusion patterns.
// Patterns can be:
//   - Exact paths: "/mnt/backup" matches only "/mnt/backup"
//   - Prefix patterns (ending with *): "/mnt/ext*" matches "/mnt/external", "/mnt/ext-drive"
//   - Contains patterns (surrounded by *): "*pbs*" matches any path containing "pbs"
func MatchesUserExclude(mountpoint string, excludePatterns []string) bool {
	return matchesPattern(mountpoint, excludePatterns)
}

// MatchesDiskExclude checks if a disk (device or mountpoint) matches any exclusion pattern.
// This checks both the device path (e.g., /dev/sda) and the mountpoint (e.g., /mnt/backup)
// to allow users to exclude disks by either identifier.
func MatchesDiskExclude(device, mountpoint string, excludePatterns []string) bool {
	if len(excludePatterns) == 0 {
		return false
	}

	// Check against mountpoint
	if mountpoint != "" && matchesPattern(mountpoint, excludePatterns) {
		return true
	}

	// Check against device path
	if device != "" && matchesPattern(device, excludePatterns) {
		return true
	}

	// Check against device name (without /dev/ prefix)
	if device != "" {
		deviceName := device
		if strings.HasPrefix(device, "/dev/") {
			deviceName = device[5:]
		}
		if matchesPattern(deviceName, excludePatterns) {
			return true
		}
	}

	return false
}

// MatchesDiskInclude checks whether a disk was explicitly opted back into
// monitoring by device or mountpoint. Include patterns use the same matching
// rules as exclusions, but only override Pulse's automatic filesystem filter.
// An explicit user exclusion still takes precedence.
func MatchesDiskInclude(device, mountpoint string, includePatterns []string) bool {
	return MatchesDiskExclude(device, mountpoint, includePatterns)
}

// virtualBlockDevicePrefixes are device-name prefixes for virtual, pseudo,
// or non-disk block devices that should never be treated as physical disks.
// The list is shared between the host agent (which skips these during
// SMART collection) and the server-side resource registry (which refuses
// to surface them as physical_disk resources even if an older agent
// reports them).
var virtualBlockDevicePrefixes = []string{
	"dm-",
	"drbd",
	"loop",
	"md",
	"nbd",
	"pmem",
	"ram",
	"rbd",
	"sr",
	"vd",
	"xvd",
	"zd",
	"zram",
}

// nonPhysicalIODevicePrefixes are device-name prefixes whose kernel I/O
// counters do not describe host physical disk activity, either because the
// device is purely virtual (loop, ram, zram), because it is guest storage
// layered on the real disks (ZFS zvols), or because it is a mapper
// aggregate that restates the I/O of its own members (dm-).
//
// This list is deliberately NARROWER than virtualBlockDevicePrefixes, and
// the two must not be conflated. That list answers "can this device report
// SMART", which is a different question: a virtio (vd*) or Xen (xvd*) disk
// cannot report SMART, but its I/O counters are the real disk activity of a
// virtualised host, so excluding those from I/O collection blanks disk I/O
// for every agent running inside a VM.
var nonPhysicalIODevicePrefixes = []string{
	"dm-",
	"loop",
	"ram",
	"zd",
	"zram",
}

// IsNonPhysicalDiskIODevice reports whether a block-device name should be
// left out of host disk I/O collection because its counters do not
// represent physical disk activity on this host. Use this for I/O
// accounting. Use IsVirtualBlockDevice for SMART capability.
func IsNonPhysicalDiskIODevice(name string) bool {
	trimmed := strings.ToLower(strings.TrimSpace(name))
	trimmed = strings.TrimPrefix(trimmed, "/dev/")
	if trimmed == "" {
		return false
	}
	for _, prefix := range nonPhysicalIODevicePrefixes {
		if strings.HasPrefix(trimmed, prefix) {
			return true
		}
	}
	return false
}

var nvmeMultipathPathRE = regexp.MustCompile(`^(nvme\d+)c\d+(n\d+)$`)

// NVMeMultipathDisk returns the disk that a native NVMe multipath path belongs
// to: nvme0n1 for nvme0c0n1. The kernel lists such a path in /sys/block and
// /proc/diskstats for every drive that supports multiple controllers, even
// with only one, but it has no /dev node and is not a second disk.
func NVMeMultipathDisk(name string) (string, bool) {
	match := nvmeMultipathPathRE.FindStringSubmatch(name)
	if match == nil {
		return "", false
	}
	return match[1] + match[2], true
}

// emmcHardwarePartitionRe matches the boot, RPMB and general purpose areas of
// an eMMC chip, which the kernel lists next to the chip's own mmcblkN device.
var emmcHardwarePartitionRe = regexp.MustCompile(`^mmcblk\d+(?:boot\d+|rpmb|gp\d+)$`)

// IsEMMCHardwarePartition reports whether a block-device name (with or without
// the /dev/ prefix) is an area of an eMMC chip rather than a disk of its own.
func IsEMMCHardwarePartition(name string) bool {
	trimmed := strings.ToLower(strings.TrimSpace(name))
	return emmcHardwarePartitionRe.MatchString(strings.TrimPrefix(trimmed, "/dev/"))
}

// IsVirtualBlockDevice reports whether a block-device name (with or without
// the /dev/ prefix) cannot provide SMART data or meaningful physical-disk
// metrics. This includes virtual/pseudo devices, optical drives and the
// hardware partitions of an eMMC chip.
func IsVirtualBlockDevice(name string) bool {
	trimmed := strings.ToLower(strings.TrimSpace(name))
	trimmed = strings.TrimPrefix(trimmed, "/dev/")
	if trimmed == "" {
		return false
	}
	if IsEMMCHardwarePartition(trimmed) {
		return true
	}
	for _, prefix := range virtualBlockDevicePrefixes {
		if strings.HasPrefix(trimmed, prefix) {
			return true
		}
	}
	return false
}

// MatchesDeviceExclude checks if a device name/path matches exclusion patterns.
// For disk I/O collection where we only have device names (not mountpoints).
func MatchesDeviceExclude(device string, excludePatterns []string) bool {
	if len(excludePatterns) == 0 {
		return false
	}

	// Check against full device path
	if matchesPattern(device, excludePatterns) {
		return true
	}

	// Check with /dev/ prefix if not present
	if !strings.HasPrefix(device, "/dev/") {
		if matchesPattern("/dev/"+device, excludePatterns) {
			return true
		}
	}

	// Check device name without /dev/ prefix
	deviceName := device
	if strings.HasPrefix(device, "/dev/") {
		deviceName = device[5:]
	}
	if matchesPattern(deviceName, excludePatterns) {
		return true
	}

	return false
}

// matchesPattern checks if a value matches any of the exclusion patterns.
func matchesPattern(value string, excludePatterns []string) bool {
	if len(excludePatterns) == 0 {
		return false
	}

	for _, pattern := range excludePatterns {
		pattern = strings.TrimSpace(pattern)
		if pattern == "" {
			continue
		}

		// Contains pattern: *substring*
		if strings.HasPrefix(pattern, "*") && strings.HasSuffix(pattern, "*") && len(pattern) > 2 {
			substring := pattern[1 : len(pattern)-1]
			if strings.Contains(value, substring) {
				return true
			}
			continue
		}

		// Prefix pattern: /path/prefix*
		if strings.HasSuffix(pattern, "*") {
			prefix := pattern[:len(pattern)-1]
			if strings.HasPrefix(value, prefix) {
				return true
			}
			continue
		}

		// Exact match
		if value == pattern {
			return true
		}
	}

	return false
}
