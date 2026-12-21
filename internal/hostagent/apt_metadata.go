package hostagent

import (
	"errors"
	"io"
	"os"
	"runtime"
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
