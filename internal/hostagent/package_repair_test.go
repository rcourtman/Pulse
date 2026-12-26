package hostagent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPackagesNeedRepairReadsWhatDpkgKeeps(t *testing.T) {
	long := "Description: " + strings.Repeat("x", 10000) + "Status: install reinstreq half-installed\n"
	for status, want := range map[string]bool{
		"install ok installed":             false,
		"deinstall ok config-files":        false,
		"hold ok installed":                false,
		"install ok half-configured":       true,
		"install ok unpacked":              true,
		"install ok triggers-pending":      true,
		"install reinstreq half-installed": true,
		"install reinstreq installed":      true,
		"":                                 false,
	} {
		path := filepath.Join(t.TempDir(), "status")
		content := "Package: curl\nStatus: install ok installed\n" + long + "\nPackage: demo\nStatus: " + status + "\n"
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := packagesNeedRepairAt(path); got != want {
			t.Errorf("%q: %t", status, got)
		}
	}
	if packagesNeedRepairAt(filepath.Join(t.TempDir(), "missing")) {
		t.Error("claimed what it could not read")
	}
}

func TestPackagesNeedRepairAfterDpkgWasInterrupted(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "updates"), 0o700); err != nil {
		t.Fatal(err)
	}
	status := filepath.Join(dir, "status")
	write := func(name, arch, state string) {
		t.Helper()
		entry := "Package: demo\nStatus: install ok " + state + "\nArchitecture: " + arch + "\nVersion: 2.0\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(entry), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("status", "amd64", "installed")
	write("updates/tmp.i", "amd64", "unpacked")
	if packagesNeedRepairAt(status) {
		t.Fatal("counted a temporary file")
	}
	write("updates/0000", "amd64", "unpacked")
	write("updates/0001", "amd64", "half-configured")
	if !packagesNeedRepairAt(status) {
		t.Fatal("dpkg stopped in the configuration script but status still says installed")
	}
	write("updates/0002", "i386", "installed")
	if !packagesNeedRepairAt(status) {
		t.Fatal("another architecture hid an unfinished install")
	}
	write("updates/0003", "amd64", "installed")
	if packagesNeedRepairAt(status) {
		t.Fatal("an earlier change hid the completed configuration")
	}
	write("status", "amd64", "unpacked")
	if packagesNeedRepairAt(status) {
		t.Fatal("the main file hid the completed configuration")
	}
}
