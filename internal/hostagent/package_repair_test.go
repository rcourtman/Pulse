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
