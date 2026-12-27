package updates

import (
	"bufio"
	"fmt"
	"os"
	"path"
	"strings"
)

const defaultMountInfoPath = "/proc/self/mountinfo"

// DockerDataRisk distinguishes a retained container layer from a memory mount
// that can lose its contents as soon as the container stops.
type DockerDataRisk uint8

const (
	DockerDataNoWarning DockerDataRisk = iota
	DockerDataContainerLayer
	DockerDataMemoryMount
)

// DockerDataDirRisk reports known storage hazards. A suppressed or unavailable
// check makes no assertion about the durability of a mount.
func DockerDataDirRisk(dataDir string) DockerDataRisk {
	return dockerDataDirRisk(
		isRunningInDockerForPersistenceCheck(),
		ResolveDockerDataDir(dataDir),
		os.Getenv("PULSE_SUPPRESS_EPHEMERAL_DATA_WARNING"),
		defaultMountInfoPath,
	)
}

// ResolveDockerDataDir returns the normalized container data directory used for
// Docker persistence checks and operator guidance.
func ResolveDockerDataDir(explicit string) string {
	target := strings.TrimSpace(explicit)
	if target == "" {
		target = strings.TrimSpace(os.Getenv("PULSE_DATA_DIR"))
	}
	if target == "" {
		target = "/data"
	}
	return path.Clean(target)
}

// DockerEphemeralDataWarning returns an actionable operator warning when Pulse
// is running in Docker without a persistent mount covering dataDir, or an empty
// string otherwise.
func DockerEphemeralDataWarning(dataDir string) string {
	resolved := ResolveDockerDataDir(dataDir)
	return formatDockerEphemeralDataWarning(resolved, DockerDataDirRisk(resolved))
}

func formatDockerEphemeralDataWarning(dataDir string, risk DockerDataRisk) string {
	resolved := ResolveDockerDataDir(dataDir)
	if risk == DockerDataMemoryMount {
		return fmt.Sprintf("Leave this container running. %s is in memory. Stopping or restarting the container can erase your data. Save and verify a consistent copy on persistent storage before upgrading.", resolved)
	}
	if risk != DockerDataContainerLayer {
		return ""
	}
	return fmt.Sprintf(
		"Keep this container. If Docker removes it on exit, leave it running until you have a verified snapshot. Copy the entire %s directory to persistent storage with Pulse safely stopped before replacing the container.",
		resolved,
	)
}

func isRunningInDockerForPersistenceCheck() bool {
	if dockerUpdatesAllowed() {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("PULSE_DOCKER")), "true") {
		return true
	}
	if isDockerEnvironment() {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(GetDeploymentType()), "docker")
}

func isEphemeralDataWarningSuppressed(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}

func dockerDataDirRisk(isDocker bool, dataDir string, suppressEnv string, mountinfoPath string) DockerDataRisk {
	if !isDocker || isEphemeralDataWarningSuppressed(suppressEnv) {
		return DockerDataNoWarning
	}
	target := path.Clean(strings.TrimSpace(dataDir))
	if target == "" || target == "." || target == "/" || !strings.HasPrefix(target, "/") {
		return DockerDataNoWarning
	}

	mounts, ok := readMountInfoPoints(mountinfoPath)
	if !ok || len(mounts) == 0 {
		return DockerDataNoWarning
	}

	// A disk volume can be mounted inside tmpfs, or vice versa. Only the
	// closest covering mount describes this directory.
	for dir := target; dir != "/"; dir = path.Dir(dir) {
		if fs, found := mounts[dir]; found {
			if fs == "tmpfs" || fs == "ramfs" {
				return DockerDataMemoryMount
			}
			return DockerDataNoWarning
		}
	}
	return DockerDataContainerLayer
}

func readMountInfoPoints(mountinfoPath string) (map[string]string, bool) {
	file, err := os.Open(mountinfoPath)
	if err != nil {
		return nil, false
	}
	defer file.Close()

	mounts := make(map[string]string)
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		// Mount options are variable length. The filesystem type follows the
		// separator, even on a mount with optional propagation fields.
		before, after, found := strings.Cut(scanner.Text(), " - ")
		fields := strings.Fields(before)
		fs, _, _ := strings.Cut(after, " ")
		if !found || len(fields) < 6 || fs == "" {
			continue
		}
		mountPoint := path.Clean(unescapeMountInfoField(fields[4]))
		if mountPoint != "" {
			mounts[mountPoint] = fs
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, false
	}
	return mounts, true
}

func unescapeMountInfoField(value string) string {
	if !strings.Contains(value, `\`) {
		return value
	}
	replacer := strings.NewReplacer(
		`\040`, " ",
		`\011`, "\t",
		`\012`, "\n",
		`\134`, `\`,
	)
	return replacer.Replace(value)
}

func combineUpdateWarnings(warnings ...string) string {
	parts := make([]string, 0, len(warnings))
	for _, warning := range warnings {
		if trimmed := strings.TrimSpace(warning); trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	return strings.Join(parts, " ")
}
