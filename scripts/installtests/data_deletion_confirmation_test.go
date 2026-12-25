package installtests

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// onTerminal runs a shell script on a new terminal and types one answer when
// the confirmation asks for it.
const onTerminal = `
import os, pty, signal, sys
signal.alarm(20)
pid, fd = pty.fork()
if pid == 0:
    os.execvp("bash", ["bash", "-c", os.environ["SCRIPT"]])
out = b""
while True:
    try: chunk = os.read(fd, 4096)
    except OSError: break
    if not chunk: break
    out += chunk
    if out.endswith(b"[y/N]: "): os.write(fd, sys.argv[1].encode() + b"\n")
status = os.waitstatus_to_exitcode(os.waitpid(pid, 0)[1])
sys.stdout.buffer.write(out + b"exit=%d\n" % status)
`

// --reset and --uninstall delete data, so a person at a terminal is asked first.
// Without a terminal both keep going, because scripts depend on that.
func TestRootInstallAsksBeforeDeletingData(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is required for a terminal")
	}
	installer, err := filepath.Abs(repoFile("install.sh"))
	if err != nil {
		t.Fatal(err)
	}
	const harness = `source "$INSTALLER"
CONFIG_DIR=/srv/pulse-data
check_root() { :; }
print_header() { :; }
detect_service_name() { echo pulse; }
quiesce_pulse_for_removal() { echo PROCEEDS; exit 0; }
read_pulse_reset_unit_state() { echo PROCEEDS; exit 0; }
`
	for _, function := range []string{"uninstall_pulse", "reset_pulse"} {
		for _, tc := range []struct {
			name, answer, redirect string
			terminal               bool
			asks, proceeds         bool
		}{
			{"yes", "y", "", true, true, true},
			{"no", "n", "", true, true, false},
			{"plain Enter", "", "", true, true, false},
			{"piped script on a terminal", "n", " </dev/null", true, true, false},
			{"input and output redirected", "", " </dev/null | cat", true, false, true},
			{"no terminal", "", "", false, false, true},
		} {
			t.Run(function+"/"+tc.name, func(t *testing.T) {
				script := harness + function + tc.redirect
				cmd := exec.Command("python3", "-c", onTerminal, tc.answer)
				if !tc.terminal {
					cmd = exec.Command("python3", "-c", `import os; os.setsid(); os.execvp("bash", ["bash", "-c", os.environ["SCRIPT"]])`)
				}
				cmd.Env = append(os.Environ(), "INSTALLER="+installer, "SCRIPT="+script)
				raw, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("run failed: %v\n%s", err, raw)
				}
				out := string(raw)
				if got := strings.Contains(out, "/srv/pulse-data") && strings.Contains(out, "[y/N]"); got != tc.asks {
					t.Errorf("asked = %v, want %v:\n%s", got, tc.asks, out)
				}
				if got := strings.Contains(out, "PROCEEDS"); got != tc.proceeds {
					t.Errorf("proceeded = %v, want %v:\n%s", got, tc.proceeds, out)
				}
				if tc.terminal && !tc.proceeds && !strings.Contains(out, "exit=1\n") {
					t.Errorf("a cancelled run must not report success:\n%s", out)
				}
			})
		}
	}
}
