package dockeragent

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	docker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

const caPlugin = "ca.update.applications"
const caSettings = "DockerUpdateSettings.json"

// CA queues names before calling Docker Manager, including stopped containers
// and clients we only intend to reconnect. Never infer ownership from image
// freshness, the schedule, or the presence of a running client.
func checkCASelection(data []byte, members []docker.NetworkMember) error {
	// Exact keys like PHP's associative arrays. Go struct decoding also
	// accepts case-insensitive matches which could override the real key.
	var settings, global, containers map[string]json.RawMessage
	if json.Unmarshal(data, &settings) != nil || json.Unmarshal(settings["global"], &global) != nil {
		return docker.CAUnknown
	}
	switch string(global["dockerUpdateAll"]) {
	case `"yes"`:
		return docker.CASelected
	case `"no"`:
	default:
		return docker.CAUnknown
	}
	raw := settings["containers"]
	// PHP encodes an empty associative array as [].
	if bytes.Equal(raw, []byte("[]")) {
		return nil
	}
	if json.Unmarshal(raw, &containers) != nil || containers == nil {
		return docker.CAUnknown
	}
	for _, m := range members {
		if entry, ok := containers[m.Name]; ok {
			var item map[string]json.RawMessage
			var name string
			if json.Unmarshal(entry, &item) != nil || json.Unmarshal(item["name"], &name) != nil || name == "" {
				return docker.CAUnknown
			}
			// The plugin tests name for truthiness, not the update field.
			return docker.CASelected
		}
	}
	return nil
}

func checkNetworkOwnership(root string, members []docker.NetworkMember) error {
	if _, err := os.Stat(filepath.Join(root, "etc/unraid-version")); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return docker.CAUnknown
	}
	boot := filepath.Join(root, "boot/config/plugins")
	live := filepath.Join(root, "usr/local/emhttp/plugins")
	for _, dir := range []string{boot, live} {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			return docker.CAUnknown
		}
	}
	dir := filepath.Join(boot, caPlugin)
	path := filepath.Join(dir, caSettings)
	const limit = 1 << 20
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		for _, marker := range []string{dir, dir + ".plg", filepath.Join(live, caPlugin)} {
			if _, err := os.Lstat(marker); !errors.Is(err, os.ErrNotExist) {
				return docker.CAUnknown
			}
		}
	} else {
		if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
			return docker.CAUnknown
		}
		f, err := os.Open(path)
		if err != nil {
			return docker.CAUnknown
		}
		data, err := io.ReadAll(io.LimitReader(f, limit+1))
		f.Close()
		if err != nil || len(data) > limit {
			return docker.CAUnknown
		}
		if err := checkCASelection(data, members); err != nil {
			return err
		}
	}
	// Even after deselection a job may be waiting on a pre-update hook
	// with the old list in memory. CA does not take Pulse's command lock.
	return checkCAProcesses(filepath.Join(root, "proc"))
}

func checkCAProcesses(proc string) error {
	entries, err := os.ReadDir(proc)
	if err != nil {
		return docker.CAUnknown
	}
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		dir := filepath.Join(proc, e.Name())
		comm, err := os.ReadFile(filepath.Join(dir, "comm"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return docker.CAUnknown
		}
		name := strings.TrimSpace(string(comm))
		if !strings.HasPrefix(name, "php") && !strings.HasPrefix(name, "updateDocker") {
			continue
		}
		args, err := os.ReadFile(filepath.Join(dir, "cmdline"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return docker.CAUnknown
		}
		for _, arg := range bytes.Split(args, []byte{0}) {
			if filepath.Base(string(arg)) == "updateDocker.php" {
				return docker.CARunning
			}
		}
	}
	return nil
}
