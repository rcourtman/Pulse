package installtests

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const selfhealStem = "pulse-sensor-proxy-selfheal"

func runSelfhealRetirement(t *testing.T, root, disableExit string) (output, calls string) {
	t.Helper()
	log := filepath.Join(root, "calls")
	if err := os.WriteFile(log, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	script := `set -euo pipefail
log_info() { echo "INFO $*"; }
log_warn() { echo "WARN $*"; }
timeout() { shift 3; "$@"; }
systemctl() { echo "$*" >> "$CALLS"; [[ "$1" != disable ]] || return "$DISABLE_EXIT"; }
` + extractInstallShellFunction(t, "retire_legacy_sensor_proxy_selfheal") + `
retire_legacy_sensor_proxy_selfheal "$ROOT/units" "$ROOT/bin/` + selfhealStem + `.sh"
echo DONE
`
	cmd := exec.Command("bash", "-c", script)
	cmd.Env = append(os.Environ(), "ROOT="+root, "CALLS="+log, "DISABLE_EXIT="+disableExit)
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.HasSuffix(string(out), "DONE\n") {
		t.Fatalf("retirement must not fail the install: %v\n%s", err, out)
	}
	recorded, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(string(out), "DONE\n"), string(recorded)
}

func writeSelfhealFixture(t *testing.T) (root string, retired, kept []string) {
	t.Helper()
	root = t.TempDir()
	retired = []string{"units/" + selfhealStem + ".timer", "units/" + selfhealStem + ".service", "bin/" + selfhealStem + ".sh"}
	kept = []string{"units/pulse-sensor-proxy.service", "units/pulse-sensor-cleanup.path", "units/pulse-sensor-cleanup.service", "bin/pulse-sensor-proxy", "bin/pulse-sensor-cleanup.sh"}
	for _, name := range append(append([]string{}, retired...), kept...) {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root, retired, kept
}

func assertFilesPresent(t *testing.T, root string, names []string, want bool) {
	t.Helper()
	for _, name := range names {
		_, err := os.Lstat(filepath.Join(root, name))
		if (err == nil) != want {
			t.Errorf("%s present = %v, want %v", name, err == nil, want)
		}
	}
}

func TestAgentInstallRetiresOnlyLegacySensorProxySelfheal(t *testing.T) {
	root, retired, kept := writeSelfhealFixture(t)
	out, calls := runSelfhealRetirement(t, root, "0")
	assertFilesPresent(t, root, retired, false)
	assertFilesPresent(t, root, kept, true)
	if want := "disable --now " + selfhealStem + ".timer\ndaemon-reload\n"; calls != want {
		t.Errorf("systemctl calls = %q, want %q", calls, want)
	}
	if !strings.HasPrefix(out, "INFO ") {
		t.Errorf("removal was not reported: %q", out)
	}

	out, calls = runSelfhealRetirement(t, root, "0")
	if out != "" || calls != "" {
		t.Errorf("second run must be silent: output %q, calls %q", out, calls)
	}
}

func TestAgentInstallKeepsSelfhealFilesWhenTimerCannotStop(t *testing.T) {
	root, retired, kept := writeSelfhealFixture(t)
	out, _ := runSelfhealRetirement(t, root, "1")
	assertFilesPresent(t, root, append(retired, kept...), true)
	if !strings.Contains(out, "WARN ") || !strings.Contains(out, "systemctl disable --now "+selfhealStem+".timer") || strings.Contains(out, "sudo") {
		t.Errorf("warning must give a root command without sudo: %q", out)
	}
}

func TestAgentInstallLeavesMaskedSelfhealUnits(t *testing.T) {
	for _, tc := range []struct {
		name, unit   string
		emptyFile    bool
		missingTimer bool
	}{
		{name: "masked timer", unit: "timer"},
		{name: "masked service", unit: "service"},
		{name: "masked service alone", unit: "service", missingTimer: true},
		{name: "empty timer", unit: "timer", emptyFile: true},
		{name: "empty service", unit: "service", emptyFile: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, retired, kept := writeSelfhealFixture(t)
			if tc.missingTimer {
				if err := os.Remove(filepath.Join(root, retired[0])); err != nil {
					t.Fatal(err)
				}
			}
			unit := filepath.Join(root, "units", selfhealStem+"."+tc.unit)
			if tc.emptyFile {
				if err := os.Truncate(unit, 0); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Remove(unit); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("/dev/null", unit); err != nil {
					t.Fatal(err)
				}
			}

			out, calls := runSelfhealRetirement(t, root, "0")
			assertFilesPresent(t, root, retired[:1], !tc.missingTimer)
			assertFilesPresent(t, root, append(retired[1:], kept...), true)
			if out != "" || calls != "" {
				t.Errorf("masked units must be left alone: output %q, calls %q", out, calls)
			}
			if tc.emptyFile {
				if info, err := os.Lstat(unit); err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
					t.Errorf("empty mask changed: %v, %v", info, err)
				}
			} else if target, err := os.Readlink(unit); err != nil || target != "/dev/null" {
				t.Errorf("mask changed: target %q, %v", target, err)
			}
		})
	}
}

func TestAgentInstallRetiresSelfhealOnSystemdPath(t *testing.T) {
	source, err := installShellSource()
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(source, "# 5. Linux (Systemd)")
	if start < 0 {
		t.Fatal("systemd install path not found")
	}
	path := source[start:]
	restart := strings.Index(path, "\n    restart_systemd_agent_service\n")
	retire := strings.Index(path, "\n    retire_legacy_sensor_proxy_selfheal\n")
	// Completion exits early on a rejected token, so retirement comes first.
	complete := strings.Index(path, "\n    complete_installation_flow ")
	if restart < 0 || retire < restart || complete < retire {
		t.Errorf("order restart=%d retire=%d complete=%d", restart, retire, complete)
	}
}
