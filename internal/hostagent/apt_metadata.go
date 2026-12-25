package hostagent

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentidentity"
	"github.com/rcourtman/pulse-go-rewrite/internal/featurerelease"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

// DevelopmentPackageInspection excludes stamped agents even when their
// build does not use the server's release tag. It grants no local consent.
func DevelopmentPackageInspection(version string) bool {
	return runtime.GOOS == "linux" && agentshost.DevelopmentAPTMetadata &&
		version == "dev" && agentidentity.ReleaseIdentity == ""
}

func allowAPTMetadata(version string, consent bool) bool {
	if !consent || runtime.GOOS != "linux" || !featurerelease.SoftwareUpdates() {
		return false
	}
	if agentidentity.ReleaseIdentity == "" {
		return DevelopmentPackageInspection(version)
	}
	_, err := agentidentity.StampedVersion(version)
	return err == nil && featurerelease.SoftwareReporter(version)
}

func localAPTMetadata(checkedAt time.Time) (time.Time, string) {
	return aptMetadataAt("/var/lib/apt", checkedAt)
}

// Report only the local evidence for this simulation. No repository names,
// file contents or filesystem errors leave the machine.
func aptMetadataAt(dir string, checkedAt time.Time) (time.Time, string) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return time.Time{}, agentshost.APTMetadataUnverifiable
	}
	defer root.Close()
	if issue := aptIndexIssue(root); issue != "" {
		return time.Time{}, issue
	}
	info, err := root.Lstat("periodic")
	if errors.Is(err, os.ErrNotExist) {
		return time.Time{}, agentshost.APTRefreshUnknown
	}
	if err != nil || !info.IsDir() {
		return time.Time{}, agentshost.APTMetadataUnverifiable
	}

	// APT's daily job and optional hook record refreshes independently.
	// Publisher and directory timestamps are not evidence of a refresh.
	var latest time.Time
	for _, name := range []string{"periodic/update-success-stamp", "periodic/update-stamp"} {
		info, err := root.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return time.Time{}, agentshost.APTMetadataUnverifiable
		}
		if !info.Mode().IsRegular() {
			continue
		}
		stamp := info.ModTime().UTC()
		if stamp.After(checkedAt) {
			return time.Time{}, agentshost.APTMetadataUnverifiable
		}
		if stamp.Unix() > 0 && stamp.After(latest) {
			latest = stamp
		}
	}
	if latest.IsZero() {
		return time.Time{}, agentshost.APTRefreshUnknown
	}
	return latest, ""
}

// recordAPTRefresh sets the time that APT's own hook for desktop systems sets
// after a complete refresh. Without that hook nothing on the machine would
// show that the lists are current.
func recordAPTRefresh(at time.Time) error {
	return recordAPTRefreshIn("/var/lib/apt", at)
}

func recordAPTRefreshIn(dir string, at time.Time) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Mkdir("periodic", 0o755); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	const stamp = "periodic/update-success-stamp"
	if info, err := root.Lstat(stamp); err == nil && !info.Mode().IsRegular() {
		return errors.New("the refresh time is not a regular file")
	}
	file, err := root.OpenFile(stamp, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return root.Chtimes(stamp, at, at)
}

const (
	aptListsDir = "/var/lib/apt/lists"
	// aptListsMaxAge is far beyond the days between two security updates of
	// any system in use, each of which changes the directory.
	aptListsMaxAge = 30 * 24 * time.Hour
)

func localAPTListsStale(_ context.Context, now time.Time) (bool, error) {
	return aptListsStaleAt("/var/lib/apt", now), nil
}

// aptListsStaleAt answers only when it is sure. A directory's own time can't
// prove a refresh, but one that did not change for a month had none.
func aptListsStaleAt(dir string, now time.Time) bool {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false
	}
	defer root.Close()
	switch aptIndexIssue(root) {
	case agentshost.APTListsMissing:
		return true
	case "":
		info, err := root.Lstat("lists")
		return err == nil && now.Sub(info.ModTime()) > aptListsMaxAge
	}
	return false
}

// aptListingStale is the same for `ls -lan --time-style=+%s` of a container's
// lists directory. The listing is data from inside the container.
func aptListingStale(listing string, now time.Time) bool {
	var changed time.Time
	found := false
	for line := range strings.Lines(listing) {
		// Mode, links, owner, group, size, time and name.
		fields := strings.Fields(line)
		if len(fields) != 7 {
			continue
		}
		switch name := fields[6]; {
		case name == ".":
			seconds, err := strconv.ParseInt(fields[5], 10, 64)
			if err != nil {
				return false
			}
			changed = time.Unix(seconds, 0)
		case strings.Contains(name, "_Packages") && fields[4] != "0":
			found = true
		}
	}
	if changed.IsZero() {
		return false
	}
	return !found || now.Sub(changed) > aptListsMaxAge
}

// A stamp may survive index cleanup. Only a missing lists directory or an
// exhaustive scan can establish absence. A single usable index is enough
// for the marker check, but cannot prove coverage of every repository.
func aptIndexIssue(root *os.Root) string {
	info, err := root.Lstat("lists")
	if errors.Is(err, os.ErrNotExist) {
		return agentshost.APTListsMissing
	}
	if err != nil || !info.IsDir() {
		return agentshost.APTMetadataUnverifiable
	}
	lists, err := root.Open("lists")
	if err != nil {
		return agentshost.APTMetadataUnverifiable
	}
	defer lists.Close()
	for range 64 {
		names, err := lists.Readdirnames(64)
		if err != nil && err != io.EOF {
			return agentshost.APTMetadataUnverifiable
		}
		for _, name := range names {
			i := strings.LastIndex(name, "_Packages")
			if i <= 0 {
				continue
			}
			switch name[i+len("_Packages"):] {
			case "", ".lz4", ".gz", ".xz", ".bz2", ".lzma", ".zst":
			default:
				continue
			}
			info, err := root.Lstat("lists/" + name)
			if err == nil && info.Mode()&os.ModeSymlink != 0 {
				// APT links to the index of a repository on this machine
				// instead of copying it.
				return ""
			}
			if err != nil || !info.Mode().IsRegular() {
				return agentshost.APTMetadataUnverifiable
			}
			if info.Size() > 0 {
				return ""
			}
		}
		if err == io.EOF {
			return agentshost.APTListsMissing
		}
	}
	return agentshost.APTScanIncomplete
}

// localPackagesNeedRepair reads what dpkg keeps, as APT does for its
// simulation. The report on this machine runs no command besides that one.
func localPackagesNeedRepair(context.Context) bool {
	return packagesNeedRepairAt("/var/lib/dpkg/status")
}

func packagesNeedRepairAt(path string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	lines := bufio.NewReader(file)
	for start := true; ; {
		line, err := lines.ReadSlice('\n')
		if start && partlyInstalled(string(line)) {
			return true
		}
		if err != nil && !errors.Is(err, bufio.ErrBufferFull) {
			return false
		}
		// The rest of a line that is too long is not the start of one.
		start = err == nil
	}
}

// partlyInstalled reads a line such as "Status: install ok half-configured":
// what is wanted, whether it has to be reinstalled, and how far it got.
func partlyInstalled(line string) bool {
	status, found := strings.CutPrefix(line, "Status:")
	fields := strings.Fields(status)
	if !found || len(fields) != 3 {
		return false
	}
	switch fields[2] {
	case "half-installed", "unpacked", "half-configured", "triggers-awaited", "triggers-pending":
		return true
	}
	return fields[1] != "ok"
}
