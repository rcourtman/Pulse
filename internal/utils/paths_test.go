package utils

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInstallDirFollowsTheService(t *testing.T) {
	root := t.TempDir()
	other := t.TempDir()
	t.Setenv("PULSE_INSTALL_DIR", "  "+root+string(os.PathSeparator)+" ")
	if got, managed := ResolveInstallDir(); !managed || got != root {
		t.Fatalf("explicit root = %q, managed = %v", got, managed)
	}
	t.Setenv("PULSE_INSTALL_DIR", "")
	t.Chdir(root)
	if got, managed := ResolveInstallDir(); managed || got != "/opt/pulse" {
		t.Fatalf("ordinary working directory treated as a service: %q, %v", got, managed)
	}
	for _, tc := range []struct {
		name string
		path string
		want string
	}{
		{"service", filepath.Join(root, "bin", "pulse"), root},
		{"different service", filepath.Join(other, "bin", "pulse"), ""},
		{"outside bin", filepath.Join(root, "pulse"), ""},
		{"validation probe", filepath.Join(root, "bin", "pulse.new"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, ok := serviceInstallDir(tc.path); got != tc.want || ok != (tc.want != "") {
				t.Fatalf("root for %q = %q, %v", tc.path, got, ok)
			}
		})
	}
}

func TestDataDirFollowsALink(t *testing.T) {
	target, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "pulse")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink not supported on this platform: %v", err)
	}
	t.Setenv("PULSE_DATA_DIR", link)
	if got := GetDataDir(); got != target {
		t.Errorf("linked PULSE_DATA_DIR = %q, want %q", got, target)
	}
	t.Setenv("PULSE_DATA_DIR", "")
	if got := ResolveDataDirWithDefault("", link); got != target {
		t.Errorf("linked default = %q, want %q", got, target)
	}
	// A path the caller names itself is left to the caller's own checks.
	if got := ResolveDataDir(link); got != link {
		t.Errorf("explicit path = %q, want %q", got, link)
	}
	missing := filepath.Join(target, "missing")
	t.Setenv("PULSE_DATA_DIR", missing)
	if got := GetDataDir(); got != missing {
		t.Errorf("missing directory = %q, want %q", got, missing)
	}
	dangling := filepath.Join(t.TempDir(), "dangling")
	if err := os.Symlink(missing, dangling); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PULSE_DATA_DIR", dangling)
	if got := GetDataDir(); got != dangling {
		t.Errorf("dangling link = %q, want it unchanged", got)
	}
}
