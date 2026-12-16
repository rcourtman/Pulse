package hostagent

import (
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentidentity"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

// Agent releases are stamped even where the server's release tag isn't
// used. Neither a remote configuration nor opening a page can enable this.
func allowAPTMetadata(version string, consent bool) bool {
	return consent && runtime.GOOS == "linux" && agentshost.DevelopmentAPTMetadata &&
		version == "dev" && agentidentity.ReleaseIdentity == ""
}

func localAPTRefreshMarker(checkedAt time.Time) time.Time {
	return aptRefreshMarkerAt("/var/lib/apt", checkedAt)
}

// APT's daily job and the optional post-update hook record refreshes
// independently. File dates on the lists themselves can reflect publisher
// timestamps. The directory mtime also changes on cleanup or lock creation.
// Neither is evidence of a refresh.
func aptRefreshMarkerAt(dir string, checkedAt time.Time) time.Time {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return time.Time{}
	}
	defer root.Close()
	for _, name := range []string{"periodic", "lists"} {
		if info, err := root.Lstat(name); err != nil || !info.IsDir() {
			return time.Time{}
		}
	}
	var latest time.Time
	for _, name := range []string{"periodic/update-success-stamp", "periodic/update-stamp"} {
		info, err := root.Lstat(name)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		stamp := info.ModTime().UTC()
		if stamp.After(checkedAt) {
			return time.Time{}
		}
		if stamp.Unix() > 0 && stamp.After(latest) {
			latest = stamp
		}
	}
	if latest.IsZero() {
		return time.Time{}
	}

	// An old stamp can survive removal of every index, notably in container
	// images. Check for a nonempty local binary index without reading contents.
	lists, err := root.Open("lists")
	if err != nil {
		return time.Time{}
	}
	defer lists.Close()
	for range 64 {
		names, err := lists.Readdirnames(64)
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
			if info, err := root.Lstat("lists/" + name); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
				return latest
			}
		}
		if err != nil {
			break
		}
	}
	return time.Time{}
}
