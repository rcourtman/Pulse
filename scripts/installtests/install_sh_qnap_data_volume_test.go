package installtests

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/testutil/execfile"
)

// The QNAP root filesystem is a small RAM-backed volume rebuilt on every
// boot, so the installer must stage, install, and run the agent from the
// data volume instead. Refs #1617.
func TestInstallSHRelocatesQNAPInstallToDataVolume(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "install.sh"))
	if err != nil {
		t.Fatalf("read install.sh: %v", err)
	}
	script := string(content)

	_, block, found := strings.Cut(script, "# QNAP QTS/QuTS hero: the root filesystem is a small RAM-backed volume")
	if !found {
		t.Fatal("install.sh missing the QNAP relocation block")
	}
	block, _, found = strings.Cut(block, "# --- Preflight-Only Mode ---")
	if !found {
		t.Fatal("could not isolate the QNAP relocation block")
	}
	for _, tc := range []struct {
		name, vendor, tmpdir, wantInstall, wantTmp string
	}{
		{"qnap", "qpkg.conf", "", "/volume/.pulse-agent", "/volume/.pulse-agent/tmp"},
		{"qnap with TMPDIR set", "qpkg.conf", "/chosen", "/volume/.pulse-agent", "/chosen"},
		{"other linux", "absent", "", "/usr/local/bin", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.Mkdir(filepath.Join(root, "volume"), 0o755); err != nil {
				t.Fatalf("create data volume: %v", err)
			}
			if err := os.WriteFile(filepath.Join(root, "qpkg.conf"), nil, 0o644); err != nil {
				t.Fatalf("write vendor file: %v", err)
			}
			body := strings.NewReplacer(
				"/etc/config/qpkg.conf", filepath.Join(root, tc.vendor),
				"/sbin/getcfg", filepath.Join(root, "absent"),
			).Replace("#" + block)
			harness := "set -euo pipefail\nuname() { echo Linux; }\nlog_info() { :; }\n" +
				"getcfg() { echo \"$ROOT/volume/\"; }\nINSTALL_DIR=/usr/local/bin\n" +
				extractInstallShellFunction(t, "detect_qnap_data_volume") + "\n" + body +
				"\nprintf '%s|%s' \"$INSTALL_DIR\" \"${TMPDIR:-}\"\n"
			cmd := exec.Command("bash", "-c", harness)
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "ROOT=" + root, "TMPDIR=" + tc.tmpdir}
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("run QNAP relocation: %v\n%s", err, output)
			}
			got := strings.ReplaceAll(string(output), root, "")
			if want := tc.wantInstall + "|" + tc.wantTmp; got != want {
				t.Fatalf("install dir and TMPDIR = %q, want %q", got, want)
			}
		})
	}

	for _, needle := range []string{
		`if [[ "$RUNTIME_BINARY" != "$QNAP_STORED_BINARY" ]]; then`,
		`rm -f "/usr/local/bin/${BINARY_NAME}"`,
	} {
		if !strings.Contains(script, needle) {
			t.Fatalf("install.sh missing QNAP data-volume install handling: %s", needle)
		}
	}
}

// With the data-volume layout the stored and runtime binaries are one file;
// the rendered watchdog must start the agent without a boot-time self-copy.
func TestRenderedQNAPWatchdogRunsUnifiedStoredRuntimeBinary(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "install.sh"))
	if err != nil {
		t.Fatalf("read install.sh: %v", err)
	}

	script := string(content)
	start := strings.Index(script, "write_qnap_wrapper_script() {")
	if start < 0 {
		t.Fatal("install.sh missing QNAP wrapper renderer")
	}
	endOffset := strings.Index(script[start:], "\nappend_qnap_autorun_block() {")
	if endOffset < 0 {
		t.Fatal("could not isolate QNAP wrapper renderer")
	}
	renderer := script[start : start+endOffset]

	tempDir := t.TempDir()
	stateDir := filepath.Join(tempDir, "state")
	logDir := filepath.Join(stateDir, "logs")
	wrapperPath := filepath.Join(stateDir, "start-pulse-agent.sh")
	binaryPath := filepath.Join(stateDir, "pulse-agent")
	startsPath := filepath.Join(tempDir, "agent-starts")
	mockBinDir := filepath.Join(tempDir, "bin")

	for _, dir := range []string{stateDir, mockBinDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("create test directory: %v", err)
		}
	}
	agentScript := "#!/bin/sh\n" +
		"echo \"$$\" >> \"" + startsPath + "\"\n" +
		"trap 'exit 0' INT TERM HUP\n" +
		"while :; do sleep 1; done\n"
	if err := execfile.Write(binaryPath, []byte(agentScript), 0o755); err != nil {
		t.Fatalf("write fake agent: %v", err)
	}
	if err := execfile.Write(filepath.Join(mockBinDir, "pkill"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write fake pkill: %v", err)
	}

	harness := renderer + `
AGENT_NAME=pulse-agent
SHELL_EXPORT_LINES=""
EXEC_ARGS=""
write_qnap_wrapper_script "$1" "$2" "$3" "$4" "$5"
`
	render := exec.Command("bash", "-c", harness, "_", wrapperPath, binaryPath, binaryPath, logDir, stateDir)
	if output, err := render.CombinedOutput(); err != nil {
		t.Fatalf("render QNAP wrapper: %v\n%s", err, output)
	}

	rendered, err := os.ReadFile(wrapperPath)
	if err != nil {
		t.Fatalf("read rendered wrapper: %v", err)
	}
	if !strings.Contains(string(rendered), `if [ "`+binaryPath+`" != "`+binaryPath+`" ]; then`) {
		t.Fatal("rendered wrapper lost the unified-layout copy guard")
	}

	watchdog := exec.Command("sh", wrapperPath)
	watchdog.Env = []string{"PATH=" + mockBinDir + ":/usr/bin:/bin"}
	if err := watchdog.Start(); err != nil {
		t.Fatalf("start watchdog: %v", err)
	}
	t.Cleanup(func() {
		if watchdog.Process != nil {
			_ = watchdog.Process.Signal(syscall.SIGTERM)
			_, _ = watchdog.Process.Wait()
		}
	})

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(startsPath); err == nil {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("timed out waiting for the unified-layout watchdog to start the agent")
}
