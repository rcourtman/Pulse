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
