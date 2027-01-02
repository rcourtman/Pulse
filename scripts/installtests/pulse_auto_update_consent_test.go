//go:build !windows

package installtests

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/testutil/execfile"
)

// Keep these Bash-only checks runnable as a standalone file as well as part of
// the installer package. They need no application imports or local listeners.
// From this directory: go test -race pulse_auto_update_consent_test.go
func extractAutoUpdateConsentGate(t *testing.T) string {
	return extractAutoUpdateAdmissionFunction(t, "check_auto_updates_enabled")
}

func extractAutoUpdateAdmissionFunction(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("..", "pulse-auto-update.sh"))
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile(`(?ms)^` + regexp.QuoteMeta(name) + `\(\) \{\n.*?^\}`).Find(content)
	if match == nil {
		t.Fatalf("cannot find actual unattended-update function %s", name)
	}
	for _, helper := range []string{"probe_pulse_version", "fill_binary_stage", "pin_staging_dir", "run_as_pulse", "server_disables_auto_updates", "disables_auto_updates"} {
		if name != helper && strings.Contains(string(match), helper+" ") {
			match = []byte(extractAutoUpdateAdmissionFunction(t, helper) + "\n" + string(match))
		}
	}
	return string(match)
}

// External manager double: the production timeout must still execute normally.
// No host systemd, network, service mutation or installed executable is used.
func autoUpdateTimerEnvironment(t *testing.T, state string, status int) []string {
	t.Helper()
	bin := t.TempDir()
	manager := `#!/bin/sh
if test "$*" = "show --property=MainPID --value -- pulse"; then echo "${PULSE_TEST_MAIN_PID-0}"; exit "${PULSE_TEST_SHOW_EXIT:-0}"; fi
test "$#" -eq 3 && test "$1" = is-enabled && test "$2" = -- && test "$3" = "$UPDATE_TIMER_UNIT" || exit 97
if test -n "${PULSE_TEST_TIMER_CALLS:-}"; then printf 'READ\n' >> "$PULSE_TEST_TIMER_CALLS"; fi
printf '%s' "$PULSE_TEST_TIMER_STATE"
printf '%s' "${PULSE_TEST_TIMER_STDERR:-}" >&2
if test -n "${PULSE_TEST_TIMER_PID:-}"; then
    printf '%s\n' "$$" > "$PULSE_TEST_TIMER_PID"
    trap '' TERM
    exec sleep 60
fi
exit "$PULSE_TEST_TIMER_EXIT"
`
	if err := execfile.Write(filepath.Join(bin, "systemctl"), []byte(manager), 0700); err != nil {
		t.Fatal(err)
	}
	return append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"),
		"SERVICE_NAME=pulse", "INSTALL_DIR="+t.TempDir(),
		"PULSE_TEST_TIMER_STATE="+state, "PULSE_TEST_TIMER_EXIT="+strconv.Itoa(status))
}

func TestAutoUpdateRequiresVerifiedCommunityEdition(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, body, legacy string
		status             int // Pro=0, verified community=1, unknown=2.
		nonExecutable      bool
		directory          bool
	}{
		{name: "community", body: "echo 'Pulse v6.5.0'", status: 1},
		{name: "community_build_details", body: "printf 'Pulse v6.5.0\\nBuilt: yesterday\\nCommit: abc\\n'", status: 1},
		{name: "community_rc", body: "echo 'Pulse v6.5.0-rc.1'", status: 1},
		{name: "legacy_community", legacy: "echo 'Pulse v6.5.0'", status: 1},
		{name: "pro", body: "echo 'Pulse Pro v6.5.0'"},
		{name: "legacy_pro", legacy: "echo 'Pulse Pro v6.5.0'"},
		{name: "primary_pro_over_legacy_community", body: "echo 'Pulse Pro v6.5.0'", legacy: "echo 'Pulse v6.5.0'"},
		{name: "failed_probe", body: "exit 1", status: 2},
		{name: "version_then_failure", body: "echo 'Pulse v6.5.0'; exit 1", status: 2},
		{name: "pro_then_failure", body: "echo 'Pulse Pro v6.5.0'; exit 1", status: 2},
		{name: "empty_probe", body: ":", status: 2},
		{name: "unknown_brand", body: "echo 'Other v6.5.0 private-detail'", status: 2},
		{name: "bare_version", body: "echo 'v6.5.0'", status: 2},
		{name: "invalid_version", body: "echo 'Pulse broken'", status: 2},
		{name: "non_executable", body: "echo 'Pulse v6.5.0'", nonExecutable: true, status: 2},
		{name: "primary_failure_over_legacy_community", body: "exit 1", legacy: "echo 'Pulse v6.5.0'", status: 2},
		{name: "primary_directory_over_legacy_community", directory: true, legacy: "echo 'Pulse v6.5.0'", status: 2},
		{name: "missing_binary_with_version_file", status: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "bin"), 0700); err != nil {
				t.Fatal(err)
			}
			primary := filepath.Join(dir, "bin", "pulse")
			if tc.directory {
				if err := os.Mkdir(primary, 0700); err != nil {
					t.Fatal(err)
				}
			} else if tc.body != "" {
				mode := os.FileMode(0700)
				if tc.nonExecutable {
					mode = 0600
				}
				if err := os.WriteFile(primary, []byte("#!/bin/bash\n"+tc.body+"\n"), mode); err != nil {
					t.Fatal(err)
				}
			}
			if tc.legacy != "" {
				if err := execfile.Write(filepath.Join(dir, "pulse"), []byte("#!/bin/bash\n"+tc.legacy+"\n"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			// VERSION deliberately offers a usable public version even when the
			// installed executable cannot establish its edition.
			if err := os.WriteFile(filepath.Join(dir, "VERSION"), []byte("v6.5.0\n"), 0600); err != nil {
				t.Fatal(err)
			}
			script := "set -euo pipefail\n" + extractAutoUpdateAdmissionFunction(t, "installed_binary_is_pulse_pro") + `
if installed_binary_is_pulse_pro; then status=0; else status=$?; fi
printf 'STATUS=%s\n' "$status"
`
			cmd := exec.Command("bash", "-c", script)
			cmd.Env = append(os.Environ(), "INSTALL_DIR="+dir)
			out, err := cmd.CombinedOutput()
			if err != nil || strings.TrimSpace(string(out)) != "STATUS="+strconv.Itoa(tc.status) {
				t.Fatalf("classification: %v, output %s; want status %d", err, out, tc.status)
			}
		})
	}
}

func TestAutoUpdateEditionProbeHasHardDeadline(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "bin"), 0700); err != nil {
		t.Fatal(err)
	}
	// A version line is not success until the probe exits successfully. Even
	// a TERM-resistant executable must stop at the timeout's KILL backstop.
	if err := execfile.Write(filepath.Join(dir, "bin", "pulse"), []byte("#!/bin/bash\ntrap '' TERM\necho 'Pulse Pro v6.5.0'\nexec sleep 60\n"), 0700); err != nil {
		t.Fatal(err)
	}
	script := extractAutoUpdateAdmissionFunction(t, "installed_binary_is_pulse_pro") + `
if installed_binary_is_pulse_pro; then status=0; else status=$?; fi
printf 'STATUS=%s\n' "$status"
`
	cmd := exec.Command("bash", "-c", script)
	cmd.Env = append(os.Environ(), "INSTALL_DIR="+dir)
	start := time.Now()
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.HasSuffix(string(out), "STATUS=2\n") || time.Since(start) > 9*time.Second {
		t.Fatalf("deadline: %v, duration %s, output %s", err, time.Since(start), out)
	}
}

func TestAutoUpdateEditionGateStopsMainBeforeDownloads(t *testing.T) {
	t.Parallel()
	if _, err := os.Stat("/.dockerenv"); err == nil {
		t.Fatal("edition main-flow proof requires a non-Docker environment")
	}
	updater, err := filepath.Abs(filepath.Join("..", "pulse-auto-update.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, body string
		exit       int
		admitted   bool
	}{
		{"community", "echo 'Pulse v6.5.0'", 0, true},
		{"pro", "echo 'Pulse Pro v6.5.0'", 0, false},
		{"failed_probe", "exit 1", 1, false},
		{"misleading_failed_probe", "echo 'Pulse v6.5.0'; exit 1", 1, false},
		{"unknown_brand", "echo 'Other v6.5.0 private-detail'", 1, false},
		{"missing_binary", "", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "bin"), 0700); err != nil {
				t.Fatal(err)
			}
			if tc.body != "" {
				if err := execfile.Write(filepath.Join(dir, "bin", "pulse"), []byte("#!/bin/bash\n"+tc.body+"\n"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(dir, "VERSION"), []byte("v6.5.0\n"), 0600); err != nil {
				t.Fatal(err)
			}
			script := `source "$UPDATER_UNDER_TEST"
log() { printf '%s\n' "$*"; }
check_auto_updates_enabled() { :; }
get_latest_stable_version() { echo RELEASE_READ >> "$INSTALL_DIR/actions"; echo v6.5.1; }
perform_update() { echo INSTALLER >> "$INSTALL_DIR/actions"; }
main
`
			cmd := exec.Command("bash", "-c", script)
			cmd.Env = append(os.Environ(), "UPDATER_UNDER_TEST="+updater, "PULSE_INSTALL_DIR="+dir, "PULSE_CONFIG_DIR="+filepath.Join(dir, "config"))
			out, err := cmd.CombinedOutput()
			exit := 0
			if err != nil {
				if e, ok := err.(*exec.ExitError); ok {
					exit = e.ExitCode()
				} else {
					t.Fatal(err)
				}
			}
			actions, readErr := os.ReadFile(filepath.Join(dir, "actions"))
			if exit != tc.exit || (readErr == nil) != tc.admitted || (tc.admitted && string(actions) != "RELEASE_READ\nINSTALLER\n") {
				t.Fatalf("exit=%d, actions=%q, read=%v; want exit=%d admitted=%t; output %s", exit, actions, readErr, tc.exit, tc.admitted, out)
			}
			if strings.Contains(string(out), "private-detail") {
				t.Fatalf("edition output leaked: %s", out)
			}
		})
	}
}

func TestAutoUpdateRequiresCompleteTopLevelConsent(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("jq"); err != nil {
		t.Fatal("jq is required to execute the unattended-update consent checks")
	}
	cases := []struct {
		name, config string
		admitted     bool
		exit         int
	}{
		{"stable", `{"autoUpdateEnabled":true,"updateChannel":"stable"}`, true, 0},
		{"normalized_stable", `{"autoUpdateEnabled":true,"updateChannel":" STABLE "}`, true, 0},
		{"legacy_channel_default", `{"autoUpdateEnabled":true}`, true, 0},
		{"disabled", `{"autoUpdateEnabled":false,"updateChannel":"stable"}`, false, 0},
		{"missing_consent", `{"updateChannel":"stable"}`, false, 0},
		{"null_consent", `{"autoUpdateEnabled":null}`, false, 0},
		{"nested_consent", `{"notification":{"autoUpdateEnabled":true}}`, false, 0},
		{"nested_enabled_over_disabled", `{"autoUpdateEnabled":false,"notification":{"autoUpdateEnabled":true}}`, false, 0},
		{"quoted_consent", `{"notes":"\"autoUpdateEnabled\":true"}`, false, 0},
		{"rc", `{"autoUpdateEnabled":true,"updateChannel":"rc"}`, false, 0},
		{"normalized_rc", `{"autoUpdateEnabled":true,"updateChannel":" RC "}`, false, 0},
		{"rc_explicit_false_consent", `{"autoUpdateEnabled":true,"updateChannel":"rc","autoUpdatePreviewConsent":false}`, false, 0},
		{"rc_nested_preview_consent", `{"autoUpdateEnabled":true,"updateChannel":"rc","other":{"autoUpdatePreviewConsent":true}}`, false, 0},
		{"rc_with_preview_consent", `{"autoUpdateEnabled":true,"updateChannel":"rc","autoUpdatePreviewConsent":true}`, true, 0},
		{"normalized_rc_with_preview_consent", `{"autoUpdateEnabled":true,"updateChannel":" RC ","autoUpdatePreviewConsent":true}`, true, 0},
		{"rc_disabled_with_preview_consent", `{"autoUpdateEnabled":false,"updateChannel":"rc","autoUpdatePreviewConsent":true}`, false, 0},
		{"invalid_preview_consent_type", `{"autoUpdateEnabled":true,"updateChannel":"rc","autoUpdatePreviewConsent":"true"}`, false, 1},
		{"unknown_channel", `{"autoUpdateEnabled":true,"updateChannel":"beta"}`, false, 0},
		{"nested_stable_over_rc", `{"autoUpdateEnabled":true,"updateChannel":"rc","other":{"updateChannel":"stable"}}`, false, 0},
		{"truncated_after_consent", `{"autoUpdateEnabled":true,`, false, 1},
		{"trailing_garbage", `{"autoUpdateEnabled":true}secret-invalid-suffix`, false, 1},
		{"multiple_objects", "{\"autoUpdateEnabled\":true}\n{\"autoUpdateEnabled\":false}", false, 1},
		{"empty", "", false, 1},
		{"array", `[{"autoUpdateEnabled":true}]`, false, 1},
		{"string_consent", `{"autoUpdateEnabled":"true"}`, false, 1},
		{"number_consent", `{"autoUpdateEnabled":1}`, false, 1},
		{"invalid_channel_type", `{"autoUpdateEnabled":true,"updateChannel":["stable"]}`, false, 1},
		{"false_channel", `{"autoUpdateEnabled":true,"updateChannel":false}`, false, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "system.json"), []byte(tc.config), 0600); err != nil {
				t.Fatal(err)
			}
			script := `set -eu
log() { printf '%s\n' "$*"; }
curl() { echo UNEXPECTED_NETWORK; exit 99; }
` + extractAutoUpdateConsentGate(t) + `
check_auto_updates_enabled
echo ADMITTED
`
			cmd := exec.Command("bash", "-c", script)
			cmd.Env = append(autoUpdateTimerEnvironment(t, "enabled\n", 0), "CONFIG_DIR="+dir, "UPDATE_TIMER_UNIT=pulse-update.timer")
			out, err := cmd.CombinedOutput()
			exit := 0
			if err != nil {
				if e, ok := err.(*exec.ExitError); ok {
					exit = e.ExitCode()
				} else {
					t.Fatal(err)
				}
			}
			if exit != tc.exit || strings.Contains(string(out), "ADMITTED") != tc.admitted {
				t.Fatalf("exit=%d, admitted=%t; want exit=%d, admitted=%t; output:\n%s", exit, strings.Contains(string(out), "ADMITTED"), tc.exit, tc.admitted, out)
			}
			if strings.Contains(string(out), "UNEXPECTED_NETWORK") || strings.Contains(string(out), "secret-invalid-suffix") {
				t.Fatalf("configuration gate leaked contents or contacted the network:\n%s", out)
			}
		})
	}
}

func TestAutoUpdateConsentKeepsTimerAndParserBoundaries(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"missing_config_enabled_timer", "disabled_timer", "missing_jq", "nonregular_config"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			script := `set -eu
log() { printf '%s\n' "$*"; }
`
			wantExit, wantAdmitted := 0, false
			timerState, timerStatus := "enabled\n", 0
			switch scenario {
			case "missing_config_enabled_timer":
				wantAdmitted = true // Preserve the legacy explicit timer opt-in.
			case "disabled_timer":
				timerState, timerStatus = "disabled\n", 1
			case "missing_jq":
				if err := os.WriteFile(filepath.Join(dir, "system.json"), []byte(`{"autoUpdateEnabled":true}`), 0600); err != nil {
					t.Fatal(err)
				}
				script += "command() { if [[ \"$*\" == '-v jq' ]]; then return 1; fi; builtin command \"$@\"; }\n"
				wantExit = 1
			case "nonregular_config":
				if err := os.Mkdir(filepath.Join(dir, "system.json"), 0700); err != nil {
					t.Fatal(err)
				}
				wantExit = 1
			}
			script += extractAutoUpdateConsentGate(t) + "\ncheck_auto_updates_enabled\necho ADMITTED\n"
			cmd := exec.Command("bash", "-c", script)
			cmd.Env = append(autoUpdateTimerEnvironment(t, timerState, timerStatus), "CONFIG_DIR="+dir, "UPDATE_TIMER_UNIT=pulse-update.timer")
			out, err := cmd.CombinedOutput()
			exit := 0
			if err != nil {
				if e, ok := err.(*exec.ExitError); ok {
					exit = e.ExitCode()
				} else {
					t.Fatal(err)
				}
			}
			if exit != wantExit || strings.Contains(string(out), "ADMITTED") != wantAdmitted {
				t.Fatalf("exit=%d, admitted=%t; want exit=%d, admitted=%t; output:\n%s", exit, strings.Contains(string(out), "ADMITTED"), wantExit, wantAdmitted, out)
			}
		})
	}
}

func TestAutoUpdateTimerEnablementNeedsConfirmedRead(t *testing.T) {
	t.Parallel()
	updater, err := filepath.Abs(filepath.Join("..", "pulse-auto-update.sh"))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, state  string
		status, exit int
		admitted     bool
	}{
		{"enabled", "enabled\n", 0, 0, true},
		{"runtime", "enabled-runtime\n", 0, 0, true},
		{"linked", "linked\n", 0, 0, true},
		{"linked_runtime", "linked-runtime\n", 0, 0, true},
		{"alias", "alias\n", 0, 0, true},
		{"static", "static\n", 0, 0, true},
		{"indirect", "indirect\n", 0, 0, true},
		{"generated", "generated\n", 0, 0, true},
		{"transient", "transient\n", 0, 0, true},
		{"disabled", "disabled\n", 1, 0, false},
		{"masked", "masked\n", 1, 0, false},
		{"masked_runtime", "masked-runtime\n", 1, 0, false},
		{"unenabled_link", "linked\n", 1, 0, false},
		{"unenabled_runtime_link", "linked-runtime\n", 1, 0, false},
		{"absent", "not-found\n", 4, 0, false},
		{"legacy_absent", "not-found\n", 1, 0, false},
		{"manager_failure", "", 1, 1, false},
		{"empty_success", "", 0, 1, false},
		{"unknown_state", "bad\n", 1, 1, false},
		{"unknown_success", "future-state\n", 0, 1, false},
		{"failed_enabled", "enabled\n", 1, 1, false},
		{"successful_disabled", "disabled\n", 0, 1, false},
		{"partial_timeout", "enabled\n", 124, 1, false},
		{"partial_killed", "disabled\n", 137, 1, false},
		{"partial_signal", "enabled\n", 143, 1, false},
		{"missing_manager", "", 127, 1, false},
		{"extra_output", "enabled\nprivate-manager-detail\n", 0, 1, false},
		{"multiple_states", "enabled\ndisabled\n", 0, 1, false},
		{"padded_state", " enabled\n", 0, 1, false},
		{"crlf_state", "enabled\r\n", 0, 1, false},
	}
	for _, tc := range cases {
		for _, conditional := range []bool{false, true} {
			t.Run(tc.name+"/conditional="+strconv.FormatBool(conditional), func(t *testing.T) {
				dir := t.TempDir()
				config := []byte(`{"autoUpdateEnabled":true,"updateChannel":"stable"}` + "\n")
				if err := os.WriteFile(filepath.Join(dir, "system.json"), config, 0600); err != nil {
					t.Fatal(err)
				}
				script := `source "$UPDATER_UNDER_TEST"
log() { printf '%s\n' "$*"; }
installed_binary_is_pulse_pro() { echo EDITION >> "$PULSE_TEST_ACTIONS"; return 1; }
get_current_version() { echo VERSION >> "$PULSE_TEST_ACTIONS"; echo v6.7.0; }
get_latest_stable_version() { echo RELEASE >> "$PULSE_TEST_ACTIONS"; echo v6.7.1; }
perform_update() { echo INSTALLER >> "$PULSE_TEST_ACTIONS"; }
curl() { echo UNEXPECTED_NETWORK; exit 99; }
`
				if conditional {
					script += "main || exit 91\n"
				} else {
					script += "main\n"
				}
				cmd := exec.Command("bash", "-c", script)
				cmd.Env = append(autoUpdateTimerEnvironment(t, tc.state, tc.status),
					"UPDATER_UNDER_TEST="+updater, "PULSE_CONFIG_DIR="+dir,
					"PULSE_UPDATE_TIMER_UNIT=pulse-observability@west-update.timer",
					"UPDATE_TIMER_UNIT=pulse-observability@west-update.timer",
					"PULSE_TEST_TIMER_CALLS="+filepath.Join(dir, "manager-calls"),
					"PULSE_TEST_TIMER_STDERR=private-manager-detail",
					"PULSE_TEST_ACTIONS="+filepath.Join(dir, "actions"))
				out, err := cmd.CombinedOutput()
				exit := 0
				if err != nil {
					if e, ok := err.(*exec.ExitError); ok {
						exit = e.ExitCode()
					} else {
						t.Fatal(err)
					}
				}
				actions, _ := os.ReadFile(filepath.Join(dir, "actions"))
				wantActions := ""
				if tc.admitted {
					wantActions = "EDITION\nVERSION\nRELEASE\nINSTALLER\n"
				}
				calls, _ := os.ReadFile(filepath.Join(dir, "manager-calls"))
				after, readErr := os.ReadFile(filepath.Join(dir, "system.json"))
				if exit != tc.exit || string(actions) != wantActions || string(calls) != "READ\n" || readErr != nil || string(after) != string(config) {
					t.Fatalf("exit=%d actions=%q reads=%q config=%q/%v; want exit=%d actions=%q; output %s", exit, actions, calls, after, readErr, tc.exit, wantActions, out)
				}
				if strings.Contains(string(out), "private-manager-detail") || strings.Contains(string(out), "UNEXPECTED_NETWORK") {
					t.Fatalf("raw manager output leaked or network attempted: %s", out)
				}
				if tc.exit != 0 && (!strings.Contains(string(out), "Cannot verify auto-update timer enablement") || strings.Contains(string(out), "timer is disabled")) {
					t.Fatalf("failed read was not reported as unknown: %s", out)
				}
			})
		}
	}
}

func TestAutoUpdateTimerEnablementHasHardDeadline(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "-c", `set -eu
log() { printf '%s\n' "$*"; }
`+extractAutoUpdateConsentGate(t)+"\ncheck_auto_updates_enabled\necho UNEXPECTED_ADMISSION\n")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	pidFile := filepath.Join(dir, "manager-pid")
	cmd.Env = append(autoUpdateTimerEnvironment(t, "enabled\n", 0),
		"CONFIG_DIR="+dir, "UPDATE_TIMER_UNIT=pulse-update.timer", "PULSE_TEST_TIMER_PID="+pidFile)
	start := time.Now()
	out, err := cmd.CombinedOutput()
	elapsed := time.Since(start)
	failure, failed := err.(*exec.ExitError)
	if !failed || failure.ExitCode() != 1 || ctx.Err() != nil || elapsed < 5*time.Second || elapsed > 9*time.Second || strings.Contains(string(out), "UNEXPECTED_ADMISSION") || !strings.Contains(string(out), "Cannot verify auto-update timer enablement") {
		t.Fatalf("deadline: %v context=%v elapsed=%s output=%s", err, ctx.Err(), elapsed, out)
	}
	pidBytes, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidBytes)))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "linux" {
		// /proc absence on another OS cannot establish process absence.
		return
	}
	// timeout's KILL backstop kills its own process group, including itself.
	// Reaping that parent does not synchronize the adopted manager's exit.
	// Observe the manager's terminal state within the ORIGINAL overall deadline,
	// rather than treating the first /proc snapshot as its terminal result.
	if err := waitForAutoUpdateTimerExit(func() ([]byte, error) {
		return os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	}, start.Add(9*time.Second)); err != nil {
		t.Fatal(err)
	}
}

func waitForAutoUpdateTimerExit(readStat func() ([]byte, error), deadline time.Time) error {
	var lastStat []byte
	for time.Now().Before(deadline) {
		stat, err := readStat()
		if !time.Now().Before(deadline) {
			lastStat = stat
			break
		}
		// Open fails with ENOENT once the pid is reaped. If the process is
		// reaped between open and read, the read itself fails with ESRCH.
		// Both observe an exited manager; other errors stay unknown.
		if os.IsNotExist(err) || errors.Is(err, syscall.ESRCH) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read manager state: %w", err)
		}
		// comm can itself contain spaces or ')'. Only the final delimiter
		// precedes the state. Unknown/malformed observations are never exit.
		separator := strings.LastIndex(string(stat), ") ")
		if separator < 0 || len(stat) < separator+4 || stat[separator+3] != ' ' {
			return fmt.Errorf("invalid manager state: %q", stat)
		}
		if stat[separator+2] == 'Z' {
			// A zombie cannot execute, even if guest init has yet to reap it.
			return nil
		}
		lastStat = stat
		time.Sleep(min(time.Millisecond, time.Until(deadline)))
	}
	return fmt.Errorf("manager remains live at deadline: %q", lastStat)
}

func TestAutoUpdateTimerExitObservation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		states []string
		err    error
		want   string
	}{
		{name: "absent", err: os.ErrNotExist},
		{name: "reaped_during_read", err: &os.PathError{Op: "read", Path: "/proc/42/stat", Err: syscall.ESRCH}},
		{name: "zombie", states: []string{"42 (sleep) Z 1"}},
		{name: "exit_after_parent", states: []string{"42 (sleep) R 1", "42 (sleep) R 1", "42 (sleep) Z 1"}},
		{name: "comm_with_delimiter", states: []string{"42 (a ) Z misleading name) R 1", "42 (a ) Z misleading name) Z 1"}},
		{name: "unavailable", err: os.ErrPermission, want: "read manager state"},
		{name: "malformed", states: []string{"not a stat"}, want: "invalid manager state"},
		{name: "missing_state", states: []string{"42 (sleep) "}, want: "invalid manager state"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reads := 0
			err := waitForAutoUpdateTimerExit(func() ([]byte, error) {
				reads++
				if tc.err != nil {
					return nil, tc.err
				}
				return []byte(tc.states[min(reads-1, len(tc.states)-1)]), nil
			}, time.Now().Add(time.Second))
			if (tc.want == "" && err != nil) || (tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want))) {
				t.Fatalf("observation: %v; want %q", err, tc.want)
			}
			if tc.want == "" && tc.err == nil && reads != len(tc.states) {
				t.Fatalf("accepted before terminal observation: %d reads, want %d", reads, len(tc.states))
			}
		})
	}
	t.Run("expired_deadline", func(t *testing.T) {
		t.Parallel()
		err := waitForAutoUpdateTimerExit(func() ([]byte, error) {
			t.Fatal("must not accept a late observation")
			return nil, os.ErrNotExist
		}, time.Now().Add(-time.Second))
		if err == nil || !strings.Contains(err.Error(), "manager remains live at deadline") {
			t.Fatalf("expired deadline accepted: %v", err)
		}
	})
	t.Run("late_terminal_observation", func(t *testing.T) {
		t.Parallel()
		err := waitForAutoUpdateTimerExit(func() ([]byte, error) {
			time.Sleep(5 * time.Millisecond)
			return nil, os.ErrNotExist
		}, time.Now().Add(time.Millisecond))
		if err == nil || !strings.Contains(err.Error(), "manager remains live at deadline") {
			t.Fatalf("late absence accepted: %v", err)
		}
	})
}

func TestAutoUpdateTimerExitRejectsLiveManager(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("live-process state control requires Linux /proc")
	}
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := cmd.Process.Kill(); err != nil {
			t.Errorf("stop owned live control: %v", err)
		}
		if err := cmd.Wait(); err == nil {
			t.Error("live control unexpectedly exited successfully")
		}
	})
	err := waitForAutoUpdateTimerExit(func() ([]byte, error) {
		return os.ReadFile("/proc/" + strconv.Itoa(cmd.Process.Pid) + "/stat")
	}, time.Now().Add(50*time.Millisecond))
	if err == nil || !strings.Contains(err.Error(), "manager remains live at deadline") {
		t.Fatalf("live manager accepted: %v", err)
	}
	if err := cmd.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatalf("negative control did not remain alive: %v", err)
	}
}

// VERSION is deliberately plausible in every fixture. Neither it nor a legacy
// executable can rescue a present primary whose own version evidence is bad.
func TestAutoUpdateVersionNeedsSuccessfulExecutable(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, body, legacy, want string
		nonExecutable, directory bool
	}{
		{name: "community", body: "echo 'Pulse v6.5.0'", want: "v6.5.0"},
		{name: "unprefixed", body: "echo 'Pulse 6.5.0'", want: "v6.5.0"},
		{name: "build_details", body: "printf 'Pulse v6.5.0\\nBuilt: yesterday\\n'", want: "v6.5.0"},
		{name: "preview", body: "echo 'Pulse v6.5.0-rc.1'", want: "v6.5.0-rc.1"},
		{name: "legacy", legacy: "echo 'Pulse v6.5.0'", want: "v6.5.0"},
		{name: "failed", body: "echo 'Pulse v6.5.0'; exit 1"},
		{name: "empty", body: ":"},
		{name: "pro", body: "echo 'Pulse Pro v6.5.0'"},
		{name: "other_brand", body: "echo 'Other v6.5.0 private-detail'"},
		{name: "later_line", body: "printf 'Other\\nPulse v6.5.0\\n'"},
		{name: "invalid_suffix", body: "echo 'Pulse v6.5.0-extra!'"},
		{name: "non_executable", body: "echo 'Pulse v6.5.0'", nonExecutable: true},
		{name: "missing"},
		{name: "bad_primary_over_legacy", body: "exit 1", legacy: "echo 'Pulse v6.5.0'"},
		{name: "primary_directory", directory: true, legacy: "echo 'Pulse v6.5.0'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "bin"), 0700); err != nil {
				t.Fatal(err)
			}
			primary := filepath.Join(dir, "bin", "pulse")
			if tc.directory {
				if err := os.Mkdir(primary, 0700); err != nil {
					t.Fatal(err)
				}
			} else if tc.body != "" {
				mode := os.FileMode(0700)
				if tc.nonExecutable {
					mode = 0600
				}
				if err := os.WriteFile(primary, []byte("#!/bin/bash\n"+tc.body+"\n"), mode); err != nil {
					t.Fatal(err)
				}
			}
			if tc.legacy != "" {
				if err := execfile.Write(filepath.Join(dir, "pulse"), []byte("#!/bin/bash\n"+tc.legacy+"\n"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(dir, "VERSION"), []byte("v6.5.0\n"), 0600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", "-c", "set -euo pipefail\n"+extractAutoUpdateAdmissionFunction(t, "get_current_version")+"\nget_current_version\n")
			cmd.Env = append(os.Environ(), "INSTALL_DIR="+dir)
			out, err := cmd.CombinedOutput()
			want := tc.want
			if want == "" {
				want = "unknown"
			}
			if err != nil || strings.TrimSpace(string(out)) != want {
				t.Fatalf("version: %v, output %q; want %s", err, out, want)
			}
		})
	}
}

func TestAutoUpdateVersionProbeHasHardDeadline(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "bin"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := execfile.Write(filepath.Join(dir, "bin", "pulse"), []byte("#!/bin/bash\ntrap '' TERM\necho 'Pulse v6.5.0'\nexec sleep 60\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "VERSION"), []byte("v6.5.0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", extractAutoUpdateAdmissionFunction(t, "get_current_version")+"\nget_current_version\n")
	cmd.Env = append(os.Environ(), "INSTALL_DIR="+dir)
	start := time.Now()
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.HasSuffix(string(out), "unknown\n") || time.Since(start) > 9*time.Second {
		t.Fatalf("deadline: %v, duration %s, output %s", err, time.Since(start), out)
	}
}

func TestAutoUpdateEnvVetoExitsCleanly(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "system.json"), []byte(`{"autoUpdateEnabled":true,"updateChannel":"stable"}`), 0600); err != nil {
		t.Fatal(err)
	}
	script := "set -euo pipefail\nlog() { printf '%s: %s\n' \"$1\" \"$2\"; }\n" +
		extractAutoUpdateAdmissionFunction(t, "check_auto_updates_enabled") +
		"\ncheck_auto_updates_enabled\necho STILL_RUNNING\n"
	cmd := exec.Command("bash", "-c", script)
	cmd.Env = append(os.Environ(), "CONFIG_DIR="+dir, "PULSE_DISABLE_AUTO_UPDATE=true")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("env veto should exit 0, got %v output=%q", err, out)
	}
	if strings.Contains(string(out), "STILL_RUNNING") {
		t.Fatalf("env veto must exit before proceeding, got output=%q", out)
	}
	if !strings.Contains(string(out), "PULSE_DISABLE_AUTO_UPDATE") {
		t.Fatalf("expected env veto log line, got output=%q", out)
	}
}

func TestAutoUpdateObeysTheServersEnvironment(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name        string
		process     []string // Environment of the running server; nil when none runs.
		configEnv   string
		installEnv  string
		showPID     string
		showExit    string
		wantAdmit   bool
		wantFailure bool
	}{
		{name: "nothing_set", process: []string{"A=b"}, wantAdmit: true},
		{name: "service_true", process: []string{"PULSE_DISABLE_AUTO_UPDATE=true"}},
		{name: "service_yes_with_spaces", process: []string{"PULSE_DISABLE_AUTO_UPDATE= Yes "}},
		{name: "service_one", process: []string{"PULSE_DISABLE_AUTO_UPDATE=1"}},
		{name: "service_false", process: []string{"PULSE_DISABLE_AUTO_UPDATE=false"}, wantAdmit: true},
		{name: "service_beats_env_file", process: []string{"PULSE_DISABLE_AUTO_UPDATE=false"}, configEnv: "PULSE_DISABLE_AUTO_UPDATE=true\n", wantAdmit: true},
		{name: "other_variable", process: []string{"X_PULSE_DISABLE_AUTO_UPDATE=true"}, wantAdmit: true},
		{name: "env_file", process: []string{"A=b"}, configEnv: "A=b\nPULSE_DISABLE_AUTO_UPDATE=true"},
		{name: "env_file_quoted", process: []string{"A=b"}, configEnv: "export PULSE_DISABLE_AUTO_UPDATE=\"true\" # no nightly updates\r\n"},
		{name: "env_file_single_quoted", configEnv: "PULSE_DISABLE_AUTO_UPDATE = '1'\n"},
		{name: "env_file_comment_after_value", configEnv: "PULSE_DISABLE_AUTO_UPDATE=yes # why\r\n"},
		{name: "env_file_commented_out", configEnv: "# PULSE_DISABLE_AUTO_UPDATE=true\n", wantAdmit: true},
		{name: "env_file_last_line_wins", configEnv: "PULSE_DISABLE_AUTO_UPDATE=true\nPULSE_DISABLE_AUTO_UPDATE=false\n", wantAdmit: true},
		{name: "install_folder_env_file", installEnv: "PULSE_DISABLE_AUTO_UPDATE=true\n"},
		{name: "config_folder_beats_install_folder", configEnv: "PULSE_DISABLE_AUTO_UPDATE=no\n", installEnv: "PULSE_DISABLE_AUTO_UPDATE=true\n", wantAdmit: true},
		{name: "manager_fails", showExit: "1", wantFailure: true},
		{name: "manager_answers_nonsense", showPID: "unknown", wantFailure: true},
		{name: "process_gone", showPID: "999999999", wantFailure: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.process != nil && runtime.GOOS != "linux" {
				t.Skip("reads /proc")
			}
			configDir, installDir := t.TempDir(), t.TempDir()
			for dir, content := range map[string]string{configDir: tc.configEnv, installDir: tc.installEnv} {
				if content != "" {
					if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(content), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			pid := tc.showPID
			if tc.process != nil {
				server := exec.Command("/bin/sleep", "60")
				server.Env = tc.process
				if err := server.Start(); err != nil {
					t.Fatal(err)
				}
				defer func() { _ = server.Process.Kill(); _ = server.Wait() }()
				pid = strconv.Itoa(server.Process.Pid)
			}
			if pid == "" {
				pid = "0"
			}
			cmd := exec.Command("bash", "-c", "set -euo pipefail\nlog() { printf '%s\\n' \"$*\"; }\n"+
				extractAutoUpdateConsentGate(t)+"\ncheck_auto_updates_enabled\necho ADMITTED\n")
			cmd.Env = append(autoUpdateTimerEnvironment(t, "enabled\n", 0), "CONFIG_DIR="+configDir, "INSTALL_DIR="+installDir,
				"UPDATE_TIMER_UNIT=pulse-update.timer", "PULSE_TEST_MAIN_PID="+pid, "PULSE_TEST_SHOW_EXIT="+tc.showExit)
			out, err := cmd.CombinedOutput()
			if (err != nil) != tc.wantFailure || strings.Contains(string(out), "ADMITTED") != tc.wantAdmit {
				t.Fatalf("err=%v; want failure=%t, admitted=%t; output:\n%s", err, tc.wantFailure, tc.wantAdmit, out)
			}
			if !tc.wantAdmit && !strings.Contains(string(out), "PULSE_DISABLE_AUTO_UPDATE") {
				t.Fatalf("refusal doesn't name the variable:\n%s", out)
			}
		})
	}
}
