package utils

import (
	"os"
	"path/filepath"
	"strings"
)

// ResolveDataDirWithDefault returns the canonical Pulse data directory.
func ResolveDataDirWithDefault(explicit string, defaultDir string) string {
	if dir := strings.TrimSpace(explicit); dir != "" {
		return dir
	}
	return followLinkedDataDir(ConfiguredDataDir(defaultDir))
}

// ConfiguredDataDir returns the data directory as the operator named it, which
// may be a link. Use it only to check that path, not to open stores.
func ConfiguredDataDir(defaultDir string) string {
	if dir := strings.TrimSpace(os.Getenv("PULSE_DATA_DIR")); dir != "" {
		return dir
	}
	return defaultDir
}

// followLinkedDataDir returns the directory that a linked data directory leads
// to. The operator chose the link, often to keep the data on another disk. The
// key, metrics and other stores refuse to write through a link they did not
// expect, so they must all be given the real directory.
func followLinkedDataDir(dir string) string {
	if info, err := os.Lstat(dir); err != nil || info.Mode()&os.ModeSymlink == 0 {
		return dir
	}
	target, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return dir
	}
	return target
}

// ResolveDataDir returns the canonical Pulse data directory.
func ResolveDataDir(explicit string) string {
	return ResolveDataDirWithDefault(explicit, "/etc/pulse")
}

// GetDataDir returns the data directory path from environment or default.
func GetDataDir() string {
	return ResolveDataDir("")
}

// ResolveInstallDir returns the root of this server's installation. The bool
// distinguishes a managed install from a source tree or container, where local
// downloads may also live in the project or application directory.
func ResolveInstallDir() (string, bool) {
	if dir := strings.TrimSpace(os.Getenv("PULSE_INSTALL_DIR")); dir != "" {
		return filepath.Clean(dir), true
	}
	// The original systemd units set WorkingDirectory and ExecStart but do not
	// export PULSE_INSTALL_DIR. Neither the current directory alone nor the
	// bin parent of an arbitrary executable identifies an installation.
	exe, err := os.Executable()
	if err == nil {
		if root, ok := serviceInstallDir(exe); ok {
			return root, true
		}
	}
	return "/opt/pulse", false
}

func serviceInstallDir(exe string) (string, bool) {
	dir := filepath.Dir(exe)
	if filepath.Base(exe) != "pulse" || filepath.Base(dir) != "bin" {
		return "", false
	}
	root := filepath.Dir(dir)
	info, err := os.Stat(root)
	if err != nil {
		return "", false
	}
	cwd, err := os.Stat(".")
	if err != nil || !os.SameFile(info, cwd) {
		return "", false
	}
	return root, true
}

// GetInstallDir returns the server installation root used for update files.
func GetInstallDir() string {
	root, _ := ResolveInstallDir()
	return root
}
