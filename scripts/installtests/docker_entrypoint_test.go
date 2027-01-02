package installtests

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/testutil/execfile"
)

func TestDockerEntrypointSkipsImmutableOwnershipPaths(t *testing.T) {
	t.Parallel()
	repoRoot := repoRoot(t)
	entrypointPath := filepath.Join(repoRoot, "docker-entrypoint.sh")

	entrypoint, err := os.ReadFile(entrypointPath)
	if err != nil {
		t.Fatalf("read docker-entrypoint.sh: %v", err)
	}

	const marker = "# Only adjust permissions if running as root"
	prefix, _, found := strings.Cut(string(entrypoint), marker)
	if !found {
		t.Fatalf("docker-entrypoint.sh missing marker %q", marker)
	}

	root := filepath.Join(t.TempDir(), "etc", "pulse")
	secretsDir := filepath.Join(root, "secrets")
	if err := os.MkdirAll(secretsDir, 0o755); err != nil {
		t.Fatalf("mkdir secrets dir: %v", err)
	}

	immutablePaths := []string{
		filepath.Join(secretsDir, "handoff.key"),
		filepath.Join(root, ".cloud_handoff_key"),
	}
	mutablePaths := []string{
		filepath.Join(root, "billing.json"),
		filepath.Join(root, "system.json"),
		filepath.Join(root, ".env"),
	}
	for _, path := range append(append([]string{}, immutablePaths...), mutablePaths...) {
		if err := os.WriteFile(path, []byte("test"), 0o600); err != nil {
			t.Fatalf("write fixture %s: %v", path, err)
		}
	}

	binDir := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir bin dir: %v", err)
	}
	chownLog := filepath.Join(t.TempDir(), "chown.log")
	chownStub := filepath.Join(binDir, "chown")
	chownScript := `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$CHOWN_LOG"
for arg in "$@"; do
    case ":$PULSE_IMMUTABLE_OWNERSHIP_PATHS:" in
        *:"$arg":*)
            echo "immutable path should not be chowned: $arg" >&2
            exit 44
            ;;
    esac
done
exit 0
`
	if err := execfile.Write(chownStub, []byte(chownScript), 0o755); err != nil {
		t.Fatalf("write chown stub: %v", err)
	}

	shell := prefix + `
set -eu
root="` + root + `"
export PULSE_IMMUTABLE_OWNERSHIP_PATHS="` + strings.Join(immutablePaths, ":") + `"
export CHOWN_LOG="` + chownLog + `"
export PATH="` + binDir + `:$PATH"
chown_tree_skipping_immutable_paths pulse:pulse "$root"
`

	cmd := exec.Command("sh", "-c", shell)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("run helper: %v\n%s", err, out)
	}

	logData, err := os.ReadFile(chownLog)
	if err != nil {
		t.Fatalf("read chown log: %v", err)
	}
	logText := string(logData)
	for _, immutablePath := range immutablePaths {
		if strings.Contains(logText, immutablePath) {
			t.Fatalf("immutable path was chowned: %s\nlog:\n%s", immutablePath, logText)
		}
	}
	for _, mutablePath := range mutablePaths {
		if !strings.Contains(logText, mutablePath) {
			t.Fatalf("mutable path missing from chown log: %s\nlog:\n%s", mutablePath, logText)
		}
	}
	if !strings.Contains(logText, root) {
		t.Fatalf("root directory missing from chown log:\n%s", logText)
	}
}

func TestDockerEntrypointDoesNotChownAlreadyOwnedTree(t *testing.T) {
	t.Parallel()
	repoRoot := repoRoot(t)
	entrypointPath := filepath.Join(repoRoot, "docker-entrypoint.sh")

	entrypoint, err := os.ReadFile(entrypointPath)
	if err != nil {
		t.Fatalf("read docker-entrypoint.sh: %v", err)
	}

	const marker = "# Only adjust permissions if running as root"
	prefix, _, found := strings.Cut(string(entrypoint), marker)
	if !found {
		t.Fatalf("docker-entrypoint.sh missing marker %q", marker)
	}

	root := t.TempDir()
	binDir := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir bin dir: %v", err)
	}
	chownLog := filepath.Join(t.TempDir(), "chown.log")
	chownStub := filepath.Join(binDir, "chown")
	chownScript := `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$CHOWN_LOG"
exit 0
`
	if err := execfile.Write(chownStub, []byte(chownScript), 0o755); err != nil {
		t.Fatalf("write chown stub: %v", err)
	}
	systemChown, err := exec.LookPath("chown")
	if err != nil {
		t.Fatalf("find system chown: %v", err)
	}

	shell := prefix + `
set -eu
root="` + root + `"
uid="$(id -u)"
gid="$(id -g)"
"` + systemChown + `" "$uid:$gid" "$root"
export CHOWN_LOG="` + chownLog + `"
export PATH="` + binDir + `:$PATH"
chown_tree_if_owner_mismatch pulse:pulse "$uid" "$gid" "$root"
`

	cmd := exec.Command("sh", "-c", shell)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("run helper: %v\n%s", err, out)
	}

	if logData, err := os.ReadFile(chownLog); err == nil && len(logData) > 0 {
		t.Fatalf("already-owned tree was chowned:\n%s\nhelper output:\n%s", logData, out)
	} else if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read chown log: %v", err)
	}
}

func TestDockerEntrypointWarnsWhenDataDirIsEphemeral(t *testing.T) {
	t.Parallel()
	repoRoot := repoRoot(t)
	entrypointPath := filepath.Join(repoRoot, "docker-entrypoint.sh")

	entrypoint, err := os.ReadFile(entrypointPath)
	if err != nil {
		t.Fatalf("read docker-entrypoint.sh: %v", err)
	}

	const marker = "# Only adjust permissions if running as root"
	prefix, _, found := strings.Cut(string(entrypoint), marker)
	if !found {
		t.Fatalf("docker-entrypoint.sh missing marker %q", marker)
	}

	dataDir := filepath.Join(t.TempDir(), "data")
	nestedDir := filepath.Join(dataDir, "nested")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatalf("mkdir nested data dir: %v", err)
	}

	unmountedMountInfo := filepath.Join(t.TempDir(), "mountinfo-ephemeral")
	if err := os.WriteFile(unmountedMountInfo, []byte("25 1 0:23 / / rw,relatime - overlay overlay rw\n26 25 0:4 / /proc rw,nosuid,nodev,noexec,relatime - proc proc rw\n"), 0o644); err != nil {
		t.Fatalf("write unmounted mountinfo: %v", err)
	}

	mountedMountInfo := filepath.Join(t.TempDir(), "mountinfo-persistent")
	if err := os.WriteFile(mountedMountInfo, []byte("25 1 0:23 / / rw,relatime - overlay overlay rw\n27 25 8:1 /var/lib/docker/volumes/pulse-data/_data "+dataDir+" rw,relatime - ext4 /dev/sda1 rw\n"), 0o644); err != nil {
		t.Fatalf("write mounted mountinfo: %v", err)
	}

	memoryMountInfo := filepath.Join(t.TempDir(), "mountinfo-memory")
	if err := os.WriteFile(memoryMountInfo, []byte("27 25 8:1 /vol "+nestedDir+" rw - ext4 /dev/sda1 rw\n28 25 0:47 / "+dataDir+" rw shared:3 - tmpfs tmpfs rw\n"), 0o644); err != nil {
		t.Fatalf("write memory mountinfo: %v", err)
	}

	cases := []struct {
		name          string
		target        string
		mountinfo     string
		memory        bool
		suppressValue string
		wantWarning   bool
	}{
		{
			name:      "memory mount can be lost at stop",
			target:    dataDir,
			mountinfo: memoryMountInfo,
			memory:    true,
		},
		{
			name:      "disk volume inside memory mount",
			target:    nestedDir,
			mountinfo: memoryMountInfo,
		},
		{
			name:        "warns when data dir is not a mount point",
			target:      dataDir,
			mountinfo:   unmountedMountInfo,
			wantWarning: true,
		},
		{
			name:        "silent when data dir is mounted",
			target:      dataDir,
			mountinfo:   mountedMountInfo,
			wantWarning: false,
		},
		{
			name:        "silent when nested under mounted data dir",
			target:      nestedDir,
			mountinfo:   mountedMountInfo,
			wantWarning: false,
		},
		{
			name:          "silent when warning explicitly suppressed",
			target:        dataDir,
			mountinfo:     unmountedMountInfo,
			suppressValue: "true",
			wantWarning:   false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			shell := prefix + `
set -eu
export PULSE_SUPPRESS_EPHEMERAL_DATA_WARNING="` + tc.suppressValue + `"
warn_if_ephemeral_data_dir "` + tc.target + `" "` + tc.mountinfo + `"
`
			cmd := exec.Command("sh", "-c", shell)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("run warn_if_ephemeral_data_dir: %v\n%s", err, out)
			}
			got := string(out)
			if tc.memory {
				if !strings.Contains(got, "Leave this container running. "+tc.target+" is in memory.") ||
					strings.Contains(got, "safely stopped") {
					t.Fatalf("expected warning before stopping a memory mount, got %q", got)
				}
			} else if tc.wantWarning {
				if !strings.Contains(got, "WARNING:") || !strings.Contains(got, "Copy the entire "+tc.target+" directory") ||
					!strings.Contains(got, "removes it on exit") || strings.Contains(got, "-v pulse-data:") {
					t.Fatalf("expected ephemeral data dir warning, got: %q", got)
				}
			} else if strings.TrimSpace(got) != "" {
				t.Fatalf("expected no warning, got: %q", got)
			}
		})
	}
}

func TestDockerEntrypointExplainsAnUnwritableDataDir(t *testing.T) {
	entrypoint, err := os.ReadFile(filepath.Join(repoRoot(t), "docker-entrypoint.sh"))
	if err != nil {
		t.Fatal(err)
	}
	prefix, _, found := strings.Cut(string(entrypoint), "# Only adjust permissions if running as root")
	if !found {
		t.Fatal("docker-entrypoint.sh lost its root marker")
	}
	run := func(dir string) (string, error) {
		cmd := exec.Command("sh", "-c", prefix+"\nexplain_unwritable_data_dir \"$DIR\"\n")
		cmd.Env = append(os.Environ(), "DIR="+dir)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	writable := t.TempDir()
	if out, err := run(writable); err != nil || out != "" {
		t.Fatalf("writable data folder was refused: %v\n%s", err, out)
	}
	if entries, err := os.ReadDir(writable); err != nil || len(entries) != 0 {
		t.Fatalf("the check left files behind: %v (%v)", entries, err)
	}

	if os.Geteuid() == 0 {
		t.Skip("root ignores folder permissions")
	}
	locked := t.TempDir()
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	out, err := run(locked)
	if err != nil || !strings.Contains(out, "cannot write to "+locked) || !strings.Contains(out, "chown -R") {
		t.Fatalf("unwritable data folder was not explained: %v\n%s", err, out)
	}
}

func repoRoot(t *testing.T) string {
	t.Helper()

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	return filepath.Clean(filepath.Join(cwd, "..", ".."))
}
