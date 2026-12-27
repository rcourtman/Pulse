package system

import (
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
)

const maxProcReadBytes int64 = 64 * 1024

var (
	envGetFn   = os.Getenv
	statFn     = os.Stat
	readFileFn = boundedReadFile
)

var (
	errFileTooLarge   = errors.New("file exceeds size limit")
	errInvalidReadMax = errors.New("max read limit must be positive")
)

var containerMarkers = []string{
	"docker",
	"lxc",
	"containerd",
	"kubepods",
	"podman",
	"crio",
	"libpod",
	"lxcfs",
}

// InContainer reports whether Pulse is running inside a containerised environment.
func InContainer() bool {
	// Allow operators to force container behaviour when automatic detection falls short.
	if isTruthy(envGetFn("PULSE_FORCE_CONTAINER")) {
		return true
	}

	if _, err := statFn("/.dockerenv"); err == nil {
		return true
	}
	if _, err := statFn("/run/.containerenv"); err == nil {
		return true
	}

	// Check common environment hints provided by systemd/nspawn, LXC, etc.
	if val := strings.ToLower(strings.TrimSpace(envGetFn("container"))); val != "" && val != "host" {
		return true
	}

	// Some distros expose the container hint through PID 1's environment.
	if data, err := readFileFn("/proc/1/environ"); err == nil {
		lower := strings.ToLower(string(data))
		if strings.Contains(lower, "container=") && !strings.Contains(lower, "container=host") {
			return true
		}
	}

	// Fall back to cgroup inspection which covers older Docker/LXC setups.
	if data, err := readFileFn("/proc/1/cgroup"); err == nil {
		content := strings.ToLower(string(data))
		if hasAnyMarker(content, containerMarkers) {
			return true
		}
	}

	return false
}

// ownContainerIDPattern is a Docker or Podman container ID in the path of the
// files the runtime itself mounts into a container.
var ownContainerIDPattern = regexp.MustCompile(`containers/([0-9a-f]{64})/`)

// OwnContainerID returns the ID of the Docker or Podman container Pulse runs
// in, or "" when it runs in none or cannot tell. The runtime mounts files such
// as /etc/hostname from a directory named after the container, which holds with
// a custom hostname and with host networking too.
func OwnContainerID() string {
	data, err := readFileFn("/proc/self/mountinfo")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		switch fields[4] {
		case "/etc/hostname", "/etc/hosts", "/etc/resolv.conf":
			if match := ownContainerIDPattern.FindStringSubmatch(fields[3]); match != nil {
				return match[1]
			}
		}
	}
	return ""
}

func hasAnyMarker(content string, markers []string) bool {
	for _, marker := range markers {
		if strings.Contains(content, marker) {
			return true
		}
	}
	return false
}

func isTruthy(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "t", "yes", "y", "on":
		return true
	default:
		return false
	}
}

func boundedReadFile(path string) ([]byte, error) {
	return readFileWithLimit(path, maxProcReadBytes)
}

func readFileWithLimit(path string, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		return nil, errInvalidReadMax
	}

	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, errFileTooLarge
	}

	return data, nil
}
