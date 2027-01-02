//go:build linux || darwin || freebsd

package installtests

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/testutil/execfile"
)

// Systems without setpriv copy as root, which must never write through a link
// that appears after the old file is removed.
func TestAgentFileCopyNeverWritesThroughALink(t *testing.T) {
	dir := t.TempDir()
	private := filepath.Join(dir, "private")
	if err := os.WriteFile(private, []byte("saved"), 0o644); err != nil {
		t.Fatal(err)
	}
	folder, tools := filepath.Join(dir, "folder"), filepath.Join(dir, "tools")
	for _, path := range []string{folder, tools} {
		if err := os.Mkdir(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// This rm loses the race: a link takes the name as soon as it is free.
	if err := execfile.Write(filepath.Join(tools, "rm"), []byte("#!/bin/sh\nln -sfn "+private+" agent\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	script := extractRootInstallShellFunction(t, "write_file_as_pulse") + `
run_as_pulse() { shift; "$@"; }
write_file_as_pulse "$1" agent 755`
	run := func(path string) (string, error) {
		cmd := exec.Command("bash", "-c", script, "bash", folder)
		cmd.Env = append(os.Environ(), "PATH="+path)
		cmd.Stdin = strings.NewReader("release")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := run(tools + ":" + os.Getenv("PATH")); err == nil {
		t.Fatalf("copy through a link succeeded: %s", out)
	}
	info, err := os.Stat(private)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(private); err != nil || string(data) != "saved" || info.Mode().Perm() != 0o644 {
		t.Fatalf("the linked file changed: %q, %v, %v", data, info.Mode(), err)
	}
	// The same for a device or pipe, which the shell opens. The reader below
	// lets a pipe open at once.
	pipe := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	reader, err := os.OpenFile(pipe, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if err := execfile.Write(filepath.Join(tools, "rm"), []byte("#!/bin/sh\nln -sfn "+pipe+" agent\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := run(tools + ":" + os.Getenv("PATH")); err == nil {
		t.Fatalf("copy into a pipe succeeded: %s", out)
	}
	if info, err = os.Stat(pipe); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the linked pipe changed: %v, %v", info, err)
	}
	if out, err := run(os.Getenv("PATH")); err != nil {
		t.Fatalf("ordinary copy failed: %v\n%s", err, out)
	}
	agent := filepath.Join(folder, "agent")
	if info, err = os.Lstat(agent); err != nil || info.Mode() != 0o755 {
		t.Fatalf("copied file = %v, %v", info, err)
	}
	if data, err := os.ReadFile(agent); err != nil || string(data) != "release" {
		t.Fatalf("copied file holds %q, %v", data, err)
	}
}

// Another process of the service account can swap a folder while it is copied.
// The copy must not have rights to anything that account cannot read itself.
func TestAgentProgramCopyHasOnlyTheServiceAccountsRights(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("switching accounts needs root")
	}
	for _, tool := range []string{"setpriv", "setsid"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(err)
		}
	}
	dir := t.TempDir()
	install, source, private := filepath.Join(dir, "install"), filepath.Join(dir, "source"), filepath.Join(dir, "private")
	for _, path := range []string{install, filepath.Join(source, "bin"), private} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for path := dir; path != os.TempDir() && path != "/"; path = filepath.Dir(path) {
		if err := os.Chmod(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(source, "bin", "pulse-agent-windows-amd64.exe"), []byte("release"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("pulse-agent-windows-amd64.exe", filepath.Join(source, "bin", "pulse-agent-windows-amd64")); err != nil {
		t.Fatal(err)
	}
	script := `set -euo pipefail
print_error() { echo "$*"; }
id() { if [[ "${2:-}" == pulse ]]; then echo 65534; else command id "$@"; fi; }
chown() { command chown 65534:65534 "${@:2}"; }
` + extractRootInstallShellFunction(t, "copy_unified_agent_binaries_from_dir") + `
eval "real_$(declare -f run_as_pulse)"
run_as_pulse() {
    # A wrapper around rm on root's own PATH may be closed to other accounts.
    if [[ "$2" == rm ]]; then "${@:2}"; else real_run_as_pulse "$@"; fi
}
eval "real_$(declare -f pin_bin_dir)"
pin_bin_dir() {
    real_pin_bin_dir "$@" || return 1
    # The account swaps the folder right after the check.
    [[ "$SWAP" != yes ]] || { mv "$INSTALL_DIR/bin" "$INSTALL_DIR/moved" && ln -s "$PRIVATE" "$INSTALL_DIR/bin"; }
}
copy_unified_agent_binaries_from_dir "$1"`
	for _, swap := range []string{"no", "yes"} {
		cmd := exec.Command("bash", "-c", script, "bash", source)
		cmd.Env = append(os.Environ(), "INSTALL_DIR="+install, "PRIVATE="+private, "SWAP="+swap)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("swap %s: %v\n%s", swap, err, out)
		}
		folder := filepath.Join(install, map[string]string{"no": "bin", "yes": "moved"}[swap])
		for _, name := range []string{"pulse-agent-windows-amd64.exe", "pulse-agent-windows-amd64"} {
			path := filepath.Join(folder, name)
			data, err := os.ReadFile(path)
			if err != nil || string(data) != "release" {
				t.Fatalf("swap %s: %s = %q, %v", swap, name, data, err)
			}
			info, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			if owner := info.Sys().(*syscall.Stat_t).Uid; owner != 65534 {
				t.Errorf("swap %s: %s belongs to %d", swap, name, owner)
			}
		}
	}
	if entries, err := os.ReadDir(private); err != nil || len(entries) != 0 {
		t.Fatalf("files written through the link: %v, %v", entries, err)
	}
}
