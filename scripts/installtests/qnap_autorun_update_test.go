package installtests

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestInstallSHQNAPBootReplacementPreservesUnrelatedJobs(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Unix shell and filesystem fixture; native NAS acceptance remains separate")
	}
	runQNAPFixtures(t, os.Getenv("PATH"))
}

// QTS provides its command-line tools through BusyBox, whose awk and ps accept
// less than the versions on a CI host. Run the same controls with nothing else
// on PATH, so a construct only GNU tools accept fails here first.
func TestInstallSHQNAPFixturesPassWithOnlyBusyBoxTools(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("BusyBox applets need Linux")
	}
	busybox, err := exec.LookPath("busybox")
	if err != nil {
		t.Skip("busybox is not installed")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatalf("find bash: %v", err)
	}
	tools := t.TempDir()
	for _, name := range strings.Fields("awk cat chmod cmp cp date dirname grep id ln mkdir mktemp mv readlink rm rmdir sed sh sleep stat tail touch tr wc") {
		if err := os.Symlink(busybox, filepath.Join(tools, name)); err != nil {
			t.Fatalf("link %s: %v", name, err)
		}
	}
	if err := os.Symlink(bash, filepath.Join(tools, "bash")); err != nil {
		t.Fatalf("link bash: %v", err)
	}
	runQNAPFixtures(t, tools)
}

func runQNAPFixtures(t *testing.T, path string) {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatalf("find python3: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, python, repoFile("scripts", "installtests", "qnap_autorun_update.py"), "-v")
	command.Env = append(os.Environ(), "PATH="+path)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("QNAP controls: %v\n%s", err, output)
	}
	if !strings.Contains(string(output), "Ran 20 tests in ") ||
		!strings.Contains(string(output), "\nOK\n") || strings.Contains(string(output), "skipped") {
		t.Fatalf("incomplete QNAP controls:\n%s", output)
	}
}
