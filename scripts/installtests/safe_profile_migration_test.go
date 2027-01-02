package installtests

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/testutil/execfile"
)

func safeProfileInspectFunctions(t *testing.T) string {
	t.Helper()
	return extractInstallShellFunction(t, "is_truenas") + "\n" +
		extractInstallShellFunction(t, "is_path_on_readonly_mount") + "\n" +
		extractInstallShellFunction(t, "is_install_dir_writable") + "\n" +
		extractInstallShellFunction(t, "is_immutable_data_layout") + "\n" +
		extractInstallShellFunction(t, "safe_profile_platform_supported") + "\n" +
		extractInstallShellFunction(t, "safe_profile_detect_current_profile") + "\n" +
		extractInstallShellFunction(t, "safe_profile_unit_property") + "\n" +
		extractInstallShellFunction(t, "systemd_effective_unit_property") + "\n" +
		extractInstallShellFunction(t, "systemd_effective_unit_unoverridden") + "\n" +
		extractInstallShellFunction(t, "safe_profile_effective_unit_unoverridden") + "\n" +
		extractInstallShellFunction(t, "safe_profile_inspect")
}

func safeProfileTransactionFunctions(t *testing.T) string {
	t.Helper()
	return extractInstallShellFunction(t, "safe_profile_detect_current_profile") + "\n" +
		extractInstallShellFunction(t, "systemd_effective_unit_property") + "\n" +
		extractInstallShellFunction(t, "systemd_effective_unit_unoverridden") + "\n" +
		extractInstallShellFunction(t, "safe_profile_effective_unit_unoverridden") + "\n" +
		extractInstallShellFunction(t, "safe_profile_snapshot_entry") + "\n" +
		extractInstallShellFunction(t, "safe_profile_manifest_value") + "\n" +
		extractInstallShellFunction(t, "safe_profile_snapshot_state_metadata") + "\n" +
		extractInstallShellFunction(t, "safe_profile_restore_state_metadata") + "\n" +
		extractInstallShellFunction(t, "read_agent_removal_unit_state") + "\n" +
		extractInstallShellFunction(t, "confirm_agent_unit_quiescent") + "\n" +
		extractInstallShellFunction(t, "quiesce_agent_units_for_removal") + "\n" +
		extractInstallShellFunction(t, "safe_profile_read_recovery_flags") + "\n" +
		extractInstallShellFunction(t, "safe_profile_begin_transaction") + "\n" +
		extractInstallShellFunction(t, "safe_profile_restore_entry") + "\n" +
		extractInstallShellFunction(t, "safe_profile_remove_collector_command_authority") + "\n" +
		extractInstallShellFunction(t, "safe_profile_restore_transaction") + "\n" +
		extractInstallShellFunction(t, "safe_profile_commit_transaction")
}

func safeProfileEffectiveSystemdFunctions(t *testing.T) string {
	t.Helper()
	return extractInstallShellFunction(t, "safe_profile_unit_property") + "\n" +
		extractInstallShellFunction(t, "systemd_effective_unit_property") + "\n" +
		extractInstallShellFunction(t, "systemd_effective_unit_unoverridden") + "\n" +
		extractInstallShellFunction(t, "systemd_effective_exec_argv") + "\n" +
		extractInstallShellFunction(t, "systemd_effective_exec_exact") + "\n" +
		extractInstallShellFunction(t, "systemd_effective_words_equal") + "\n" +
		extractInstallShellFunction(t, "systemd_effective_common_hardening") + "\n" +
		extractInstallShellFunction(t, "safe_profile_verify_helper_effective_target") + "\n" +
		extractInstallShellFunction(t, "action_runner_verify_effective_target") + "\n" +
		extractInstallShellFunction(t, "safe_profile_effective_unit_unoverridden") + "\n" +
		extractInstallShellFunction(t, "safe_profile_verify_effective_target")
}

func TestSafeProfileInspectIsReadOnlyAndReportsDifferences(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	unitDir := filepath.Join(root, "systemd")
	mustMkdirAll(t, binDir, unitDir)
	binary := filepath.Join(binDir, "pulse-agent")
	unit := filepath.Join(unitDir, "pulse-agent.service")
	runner := filepath.Join(unitDir, "pulse-agent-runner.service")
	unitBody := "[Service]\nUser=root\nAmbientCapabilities=CAP_SETUID CAP_SETGID\nExecStart=" + binary + " --enable-host --enable-docker --enable-proxmox --enable-commands\n"
	mustWrite(t, binary, "collector-before\n")
	mustWrite(t, unit, unitBody)
	mustWrite(t, runner, "runner-independent\n")

	harness := `
set -euo pipefail
AGENT_NAME=pulse-agent
BINARY_NAME=pulse-agent
INSTALL_DIR="` + binDir + `"
LEAST_PRIVILEGE_USER=pulse-agent
SAFE_PROFILE_COLLECTOR_UNIT="` + unit + `"
ACTION_RUNNER_SERVICE_UNIT="` + runner + `"
log_error() { printf 'ERROR:%s\n' "$*" >&2; }
uname() { printf 'Linux\n'; }
systemctl() {
  if [[ "$1" == show ]]; then
    case "$4" in
      User) printf 'root\n' ;;
      AmbientCapabilities) printf 'CAP_SETUID CAP_SETGID\n' ;;
      FragmentPath) printf '%s\n' "$SAFE_PROFILE_COLLECTOR_UNIT" ;;
      DropInPaths) printf '\n' ;;
    esac
  fi
}
id() { if [[ "${1:-}" == -nG ]]; then printf 'root docker\n'; fi; return 0; }
` + safeProfileInspectFunctions(t) + `
safe_profile_inspect
`
	out, err := exec.Command("bash", "-c", harness).CombinedOutput()
	if err != nil {
		t.Fatalf("inspect: %v\n%s", err, out)
	}
	for _, want := range []string{
		"platform_supported=true", "current_profile=legacy-root-command-capable",
		"unit_fragment_path=" + unit, "unit_drop_in_paths=none", "unit_unoverridden=true",
		"unit_user=root", "unit_groups=root docker", "ambient_capabilities=CAP_SETUID CAP_SETGID",
		"provider_docker=true", "provider_proxmox=true", "collector_commands=true",
		"action_runner_independent=true", "target_profile=typed-helper-monitoring-only",
		"target_groups=no-rootful-docker-group", "degraded_docker=rootful daemon access is removed",
		"degraded_actions=collector command authority is removed",
	} {
		if !strings.Contains(string(out), want) {
			t.Fatalf("inspect output missing %q:\n%s", want, out)
		}
	}
	assertFileBody(t, binary, "collector-before\n")
	assertFileBody(t, unit, unitBody)
	assertFileBody(t, runner, "runner-independent\n")
}

func TestSafeProfileTransactionCommitAndFailureRollback(t *testing.T) {
	t.Parallel()
	t.Run("commit", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		harness := safeProfileHarness(t, root, false) + `
safe_profile_begin_transaction
safe_profile_commit_transaction
grep -q '^PRIOR_PROFILE=legacy-root-command-capable$' "$SAFE_PROFILE_CURRENT_FILE"
grep -q '^CURRENT_PROFILE=typed-helper-monitoring-only$' "$SAFE_PROFILE_CURRENT_FILE"
grep -q "^TRANSACTION_DIR=${SAFE_PROFILE_TRANSACTION_DIR}$" "$SAFE_PROFILE_CURRENT_FILE"
test -f "${SAFE_PROFILE_TRANSACTION_DIR}/collector-binary"
test "$SAFE_PROFILE_TRANSACTION_ACTIVE" = false
test "$SAFE_PROFILE_TRANSACTION_COMMITTED" = true
`
		if out, err := exec.Command("bash", "-c", harness).CombinedOutput(); err != nil {
			t.Fatalf("commit rehearsal: %v\n%s", err, out)
		}
	})

	t.Run("failure rollback", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		harness := safeProfileHarness(t, root, true) + `
printf 'transient-wal\n' > "$STATE_DIR/cache/runtime.db-wal"
chmod 0600 "$STATE_DIR/cache/runtime.db-wal"
safe_profile_begin_transaction
transaction="$SAFE_PROFILE_TRANSACTION_DIR"
rm -f "$STATE_DIR/cache/runtime.db-wal"
printf 'new-binary\n' > "$INSTALL_DIR/$BINARY_NAME"
printf '[Service]\nUser=pulse-agent\nEnvironment=PULSE_AGENT_HELPER_SOCKET=/run/pulse-agent/helper.sock\n' > "$SAFE_PROFILE_COLLECTOR_UNIT"
printf 'typed-helper\n' > "$PRIVILEGED_HELPER_BINARY_PATH"
printf 'helper-unit\n' > "$PRIVILEGED_HELPER_SERVICE_UNIT"
printf 'helper-socket\n' > "$PRIVILEGED_HELPER_SOCKET_UNIT"
rm -f "$STATE_DIR/token" "$STATE_DIR/runtime.token"
rm -f "$STATE_DIR/proxmox-registered" "$STATE_DIR/proxmox-pve-registered" "$STATE_DIR/proxmox-pbs-registered"
rm -f "$STATE_DIR/proxmox-pve-registration-blocked" "$STATE_DIR/proxmox-pbs-registration-blocked" "$STATE_DIR/proxmox-detected-types"
printf 'changed-agent-id\n' > "$STATE_DIR/agent-id"
printf 'changed-connection\n' > "$STATE_DIR/connection.env"
printf 'changed-lifecycle-connection\n' > "$INSTALLER_LIFECYCLE_DIR/connection.env"
printf 'changed-lifecycle-installer\n' > "$INSTALLER_LIFECYCLE_DIR/install.sh"
printf 'changed-lifecycle-checksum\n' > "$INSTALLER_LIFECYCLE_DIR/install.sh.sha256"
chmod 0777 "$STATE_DIR" "$STATE_DIR/cache" "$STATE_DIR/cache/sample"
printf 'outside-state\n' > "$EXPECTED_DIR/outside-target"
chmod 0600 "$EXPECTED_DIR/outside-target"
rm -f "$STATE_DIR/cache/sample"
ln -s "$EXPECTED_DIR/outside-target" "$STATE_DIR/cache/sample"
mkdir -p "$PRIVILEGED_HELPER_CREDENTIAL_DIR"
printf 'moved-monitoring-token\n' > "$PRIVILEGED_HELPER_CREDENTIAL_DIR/token"
printf 'runner-still-independent\n' > "$ACTION_RUNNER_SENTINEL"
safe_profile_restore_transaction "$transaction" automatic-failure
cmp "$INSTALL_DIR/$BINARY_NAME" "$EXPECTED_DIR/collector-binary"
grep -q '^User=root$' "$SAFE_PROFILE_COLLECTOR_UNIT"
! grep -Eq -- '(^|[[:space:]])--enable-commands([[:space:]]|$)' "$SAFE_PROFILE_COLLECTOR_UNIT"
cmp "$STATE_DIR/token" "$EXPECTED_DIR/state-token"
cmp "$STATE_DIR/runtime.token" "$EXPECTED_DIR/runtime-token"
cmp "$STATE_DIR/agent-id" "$EXPECTED_DIR/agent-id"
cmp "$STATE_DIR/connection.env" "$EXPECTED_DIR/connection-env"
cmp "$INSTALLER_LIFECYCLE_DIR/connection.env" "$EXPECTED_DIR/lifecycle-connection-env"
cmp "$INSTALLER_LIFECYCLE_DIR/install.sh" "$EXPECTED_DIR/lifecycle-install-script"
cmp "$INSTALLER_LIFECYCLE_DIR/install.sh.sha256" "$EXPECTED_DIR/lifecycle-install-checksum"
grep -q '^legacy-generic$' "$STATE_DIR/proxmox-registered"
grep -q '^legacy-pve$' "$STATE_DIR/proxmox-pve-registered"
grep -q '^legacy-pbs$' "$STATE_DIR/proxmox-pbs-registered"
grep -q '^legacy-pve-blocked$' "$STATE_DIR/proxmox-pve-registration-blocked"
grep -q '^legacy-pbs-blocked$' "$STATE_DIR/proxmox-pbs-registration-blocked"
grep -q '^pve,pbs$' "$STATE_DIR/proxmox-detected-types"
test "$(stat -c '%a' "$STATE_DIR")" = 750
test "$(stat -c '%a' "$STATE_DIR/cache")" = 777
test -L "$STATE_DIR/cache/sample"
test "$(stat -c '%a' "$EXPECTED_DIR/outside-target")" = 600
test ! -e "$STATE_DIR/cache/runtime.db-wal"
test ! -e "$PRIVILEGED_HELPER_BINARY_PATH"
test ! -e "$PRIVILEGED_HELPER_SERVICE_UNIT"
test ! -e "$PRIVILEGED_HELPER_SOCKET_UNIT"
test ! -e "$PRIVILEGED_HELPER_CREDENTIAL_DIR/token"
grep -q '^legacy sudo grant$' "$PRIVILEGE_SUDOERS_FILE"
grep -q '^legacy smart wrapper$' "$PRIVILEGE_HELPER_DIR/smartctl"
grep -q '^legacy pct wrapper$' "$PRIVILEGE_HELPER_DIR/pct"
grep -q '^runner-still-independent$' "$ACTION_RUNNER_SENTINEL"
grep -q '^CURRENT_PROFILE=legacy-root-command-capable$' "$SAFE_PROFILE_CURRENT_FILE"
grep -q '^gpasswd -a pulse-agent docker$' "$CALL_LOG"
`
		if out, err := exec.Command("bash", "-c", harness).CombinedOutput(); err != nil {
			t.Fatalf("failure rollback rehearsal: %v\n%s", err, out)
		}
	})
}

// The collector account owns the state directory for as long as the safe
// profile is active. What it left there must not become the input of a
// restored service that runs as another account, and must be gone before
// rollback writes the saved credentials and identity back by name.
func TestSafeProfileRollbackDiscardsStateOfAnotherAccount(t *testing.T) {
	t.Parallel()
	if os.Geteuid() != 0 {
		t.Skip("handing state to another account requires root")
	}
	const collector = `
COLLECTOR_UID=64999
id() { case "${1:-}" in -nG) printf 'pulse-agent\n' ;; -u) printf '%s\n' "$COLLECTOR_UID" ;; esac; }
plant_collector_state() {
  printf 'outside-state\n' > "$EXPECTED_DIR/outside-target"
  printf 'planted-report\n' > "$STATE_DIR/report-buffer.json"
  ln -s "$EXPECTED_DIR/outside-target" "$STATE_DIR/report-buffer.json.tmp"
  mkdir "$STATE_DIR/update-quarantine"
  printf 'planted-library\n' > "$STATE_DIR/update-quarantine/x.so"
  chown -hR "$COLLECTOR_UID:$COLLECTOR_UID" "$STATE_DIR"
}
`
	t.Run("root profile", func(t *testing.T) {
		t.Parallel()
		harness := safeProfileHarness(t, t.TempDir(), false) + collector + `
safe_profile_begin_transaction
plant_collector_state
# A restored name the collector turned into a directory with a link inside
# must be replaced, not copied into and through.
rm -f "$STATE_DIR/agent-id"
mkdir "$STATE_DIR/agent-id"
ln -s "$EXPECTED_DIR/outside-target" "$STATE_DIR/agent-id/agent-id"
chown -hR "$COLLECTOR_UID:$COLLECTOR_UID" "$STATE_DIR/agent-id"
safe_profile_restore_transaction "$SAFE_PROFILE_TRANSACTION_DIR" explicit-operator-rollback
test "$(stat -c '%u:%a' "$STATE_DIR")" = 0:750
cmp "$STATE_DIR/token" "$EXPECTED_DIR/state-token"
cmp "$STATE_DIR/runtime.token" "$EXPECTED_DIR/runtime-token"
test -f "$STATE_DIR/agent-id"
cmp "$STATE_DIR/agent-id" "$EXPECTED_DIR/agent-id"
cmp "$STATE_DIR/connection.env" "$EXPECTED_DIR/connection-env"
grep -q '^legacy-generic$' "$STATE_DIR/proxmox-registered"
test -z "$(find "$STATE_DIR" ! -uid 0)"
test ! -e "$STATE_DIR/report-buffer.json"
test ! -L "$STATE_DIR/report-buffer.json.tmp"
test ! -e "$STATE_DIR/update-quarantine"
test ! -e "$STATE_DIR/cache"
grep -q '^outside-state$' "$EXPECTED_DIR/outside-target"
test "$(stat -c '%u' "$EXPECTED_DIR/outside-target")" = 0
`
		if out, err := exec.Command("bash", "-c", harness).CombinedOutput(); err != nil {
			t.Fatalf("rollback to the root profile: %v\n%s", err, out)
		}
	})

	t.Run("same collector account", func(t *testing.T) {
		t.Parallel()
		harness := safeProfileHarness(t, t.TempDir(), false) + collector + `
chown -R "$COLLECTOR_UID:$COLLECTOR_UID" "$STATE_DIR"
chown 0:0 "$STATE_DIR/connection.env"
safe_profile_begin_transaction
plant_collector_state
safe_profile_restore_transaction "$SAFE_PROFILE_TRANSACTION_DIR" explicit-operator-rollback
test "$(stat -c '%u:%a' "$STATE_DIR")" = "$COLLECTOR_UID:750"
cmp "$STATE_DIR/connection.env" "$EXPECTED_DIR/connection-env"
test "$(stat -c '%u' "$STATE_DIR/connection.env")" = 0
test "$(stat -c '%u' "$STATE_DIR/agent-id")" = "$COLLECTOR_UID"
grep -q '^cached-state$' "$STATE_DIR/cache/sample"
grep -q '^planted-report$' "$STATE_DIR/report-buffer.json"
test -L "$STATE_DIR/report-buffer.json.tmp"
grep -q '^planted-library$' "$STATE_DIR/update-quarantine/x.so"
`
		if out, err := exec.Command("bash", "-c", harness).CombinedOutput(); err != nil {
			t.Fatalf("rollback to the collector's own profile: %v\n%s", err, out)
		}
	})
}

func safeProfileFixtureSnapshot(t *testing.T, root string) map[string]struct {
	mode os.FileMode
	body string
} {
	t.Helper()
	result := make(map[string]struct {
		mode os.FileMode
		body string
	})
	if err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if path == filepath.Join(root, "calls.log") {
			return nil
		}
		var body []byte
		if info.Mode().IsRegular() {
			body, err = os.ReadFile(path)
			if err != nil {
				return err
			}
		}
		result[path] = struct {
			mode os.FileMode
			body string
		}{info.Mode(), string(body)}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestSafeProfileRefusesUnconfirmedRecoveryStateBeforeSnapshot(t *testing.T) {
	t.Parallel()
	for _, unit := range []string{"pulse-agent.service", "pulse-agent-helper.socket"} {
		for _, fault := range []struct {
			name, output, diagnostic string
			exit                     int
		}{
			{name: "refused", diagnostic: "private manager detail\n", exit: 1},
			{name: "timeout", exit: 124},
			{name: "empty"},
			{name: "missing property", output: "LoadState=loaded\nActiveState=active\n"},
			{name: "duplicate property", output: "LoadState=loaded\nActiveState=active\nActiveState=inactive\nUnitFileState=enabled\n"},
			{name: "diagnostic with success", output: "LoadState=loaded\nActiveState=active\nUnitFileState=enabled\n", diagnostic: "private manager detail\n"},
			{name: "trailing blank diagnostic", output: "LoadState=loaded\nActiveState=active\nUnitFileState=enabled\n", diagnostic: "\n"},
			{name: "activating", output: "LoadState=loaded\nActiveState=activating\nUnitFileState=enabled\n"},
			{name: "deactivating", output: "LoadState=loaded\nActiveState=deactivating\nUnitFileState=enabled\n"},
			{name: "reloading", output: "LoadState=loaded\nActiveState=reloading\nUnitFileState=enabled\n"},
			{name: "load error", output: "LoadState=error\nActiveState=inactive\nUnitFileState=disabled\n"},
			{name: "unknown enablement", output: "LoadState=loaded\nActiveState=active\nUnitFileState=unknown\n"},
			{name: "runtime enablement", output: "LoadState=loaded\nActiveState=active\nUnitFileState=enabled-runtime\n"},
			{name: "runtime link", output: "LoadState=loaded\nActiveState=active\nUnitFileState=linked-runtime\n"},
			{name: "mask", output: "LoadState=masked\nActiveState=inactive\nUnitFileState=masked\n"},
			{name: "static", output: "LoadState=loaded\nActiveState=inactive\nUnitFileState=static\n"},
		} {
			t.Run(unit+"/"+fault.name, func(t *testing.T) {
				t.Parallel()
				root := t.TempDir()
				harness := safeProfileHarness(t, root, true)
				before := safeProfileFixtureSnapshot(t, root)
				// Only systemctl is doubled. The production state parser,
				// snapshot admission and all fixture filesystem work are real.
				harness += `
safe_profile_begin_transaction
grep -E '^(COLLECTOR|HELPER)_(ACTIVE|ENABLED)=' "$SAFE_PROFILE_TRANSACTION_DIR/manifest.env"
`
				cmd := exec.Command("bash", "-c", harness)
				cmd.Env = append(os.Environ(), "STATE_FAULT_UNIT="+unit, "STATE_FAULT_OUTPUT="+fault.output,
					"STATE_FAULT_DIAGNOSTIC="+fault.diagnostic, "STATE_FAULT_EXIT="+strconv.Itoa(fault.exit))
				out, err := cmd.CombinedOutput()
				if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 1 ||
					!strings.Contains(string(out), "recovery state could not be confirmed") {
					t.Fatalf("unconfirmed recovery state admitted: err=%v\n%s", err, out)
				}
				if strings.Contains(string(out), "private manager detail") {
					t.Fatalf("manager diagnostic leaked: %s", out)
				}
				if !reflect.DeepEqual(before, safeProfileFixtureSnapshot(t, root)) {
					t.Fatal("refusal changed fixture files/modes or created a migration snapshot")
				}
				calls, readErr := os.ReadFile(filepath.Join(root, "calls.log"))
				if readErr != nil {
					t.Fatal(readErr)
				}
				for _, line := range strings.Split(strings.TrimSpace(string(calls)), "\n") {
					if !strings.HasPrefix(line, "systemctl show ") {
						t.Fatalf("refusal mutated service state: %s", calls)
					}
				}
			})
		}
	}
}

func TestSafeProfileCapturesConfirmedRecoveryFlagsAndRestoresIntent(t *testing.T) {
	t.Parallel()
	for _, state := range []struct {
		name, active, enabled, wantActive, wantEnabled string
	}{
		{"running enabled", "active", "enabled", "true", "true"},
		{"running disabled", "active", "disabled", "true", "false"},
		{"stopped enabled", "inactive", "enabled", "false", "true"},
		{"stopped disabled", "inactive", "disabled", "false", "false"},
		{"failed enabled", "failed", "enabled", "false", "true"},
	} {
		for _, missingHelper := range []bool{false, true} {
			t.Run(state.name+"/helperAbsent="+strconv.FormatBool(missingHelper), func(t *testing.T) {
				root := t.TempDir()
				harness := safeProfileHarness(t, root, false) + `
STATE_ACTIVE=` + state.active + `
STATE_ENABLED=` + state.enabled + `
STATE_HELPER_ABSENT=` + strconv.FormatBool(missingHelper) + `
safe_profile_begin_transaction
grep -qx 'COLLECTOR_ACTIVE=` + state.wantActive + `' "$SAFE_PROFILE_TRANSACTION_DIR/manifest.env"
grep -qx 'COLLECTOR_ENABLED=` + state.wantEnabled + `' "$SAFE_PROFILE_TRANSACTION_DIR/manifest.env"
`
				helperActive, helperEnabled := state.wantActive, state.wantEnabled
				if missingHelper {
					helperActive, helperEnabled = "false", "false"
				}
				harness += `
grep -qx 'HELPER_ACTIVE=` + helperActive + `' "$SAFE_PROFILE_TRANSACTION_DIR/manifest.env"
grep -qx 'HELPER_ENABLED=` + helperEnabled + `' "$SAFE_PROFILE_TRANSACTION_DIR/manifest.env"
safe_profile_restore_transaction "$SAFE_PROFILE_TRANSACTION_DIR" recovery-control
`
				if out, err := exec.Command("bash", "-c", harness).CombinedOutput(); err != nil {
					t.Fatalf("confirmed recovery state: %v\n%s", err, out)
				}
				calls, err := os.ReadFile(filepath.Join(root, "calls.log"))
				if err != nil {
					t.Fatal(err)
				}
				// Quiescence temporarily disables units before restoring files.
				// Check the saved enable/start intent in the restoration phase,
				// not those earlier safety operations.
				restored := strings.SplitN(string(calls), "systemctl daemon-reload\n", 2)
				if len(restored) != 2 {
					t.Fatalf("recovery did not reload the restored units:\n%s", calls)
				}
				for _, want := range []struct{ unit, active, enabled string }{
					{"pulse-agent.service", state.wantActive, state.wantEnabled},
					{"pulse-agent-helper.socket", helperActive, helperEnabled},
				} {
					for verb, expected := range map[string]bool{"start": want.active == "true", "enable": want.enabled == "true", "disable": want.enabled == "false"} {
						got := strings.Contains(restored[1], "systemctl "+verb+" "+want.unit+"\n")
						if got != expected {
							t.Fatalf("recovery %s %s=%t, want %t:\n%s", verb, want.unit, got, expected, calls)
						}
					}
				}
			})
		}
	}
}

func TestSafeProfileRefusesMissingInstalledCollector(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	harness := safeProfileHarness(t, root, false) + `
STATE_FAULT_UNIT=pulse-agent.service
STATE_FAULT_OUTPUT=$'LoadState=not-found\nActiveState=inactive\nUnitFileState=\n'
safe_profile_begin_transaction
`
	out, err := exec.Command("bash", "-c", harness).CombinedOutput()
	if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 1 || !strings.Contains(string(out), "recovery state could not be confirmed") {
		t.Fatalf("missing installed collector admitted: %v\n%s", err, out)
	}
}

func TestSafeProfileMigrationIsExplicitAndRunnerIndependent(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "install.sh"))
	if err != nil {
		t.Fatal(err)
	}
	script := string(content)
	for _, want := range []string{
		`--safe-profile-inspect) SAFE_PROFILE_ACTION="inspect"`,
		`--safe-profile-apply) SAFE_PROFILE_ACTION="apply"`,
		`--safe-profile-rollback) SAFE_PROFILE_ACTION="rollback"`,
		`# Explicit safe-profile migration lifecycle. Ordinary --update deliberately`,
		`safe_profile_verify_declared_health`, `safe_profile_commit_transaction`,
		`"$SAFE_PROFILE_ACTION" != "apply"`, `target_action_runner=unchanged`,
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("installer missing migration invariant %q", want)
		}
	}
	rollback := extractInstallShellFunction(t, "safe_profile_restore_transaction")
	for _, forbidden := range []string{"ACTION_RUNNER_BINARY_PATH", "ACTION_RUNNER_SERVICE_UNIT", "teardown_action_runner_service", "provision_action_runner"} {
		if strings.Contains(rollback, forbidden) {
			t.Fatalf("collector rollback touched independent runner through %q", forbidden)
		}
	}
}

func TestSafeProfileApplyRequiresReadinessHelperAndRegistration(t *testing.T) {
	t.Parallel()
	gate := extractInstallShellFunction(t, "safe_profile_verify_declared_health")
	script := `
set -euo pipefail
AGENT_NAME=pulse-agent
PRIVILEGED_HELPER_NAME=pulse-agent-helper
SAFE_PROFILE_PRIOR_REGISTRATION_LAST_SEEN=before
resolve_agent_health_url() { printf 'http://127.0.0.1:9191/readyz\n'; }
sleep() { :; }
curl() { return 0; }
systemctl() { return 0; }
safe_profile_verify_effective_target() { return 0; }
safe_profile_probe_helper_protocol() { return 0; }
verify_agent_server_registration_with_retry() { [[ "${1:-}" == before ]]; }
` + gate + `
safe_profile_verify_declared_health
curl_attempts=0
helper_attempts=0
curl() {
  curl_attempts=$((curl_attempts + 1))
  (( curl_attempts >= 3 ))
}
safe_profile_probe_helper_protocol() {
  helper_attempts=$((helper_attempts + 1))
  (( helper_attempts >= 2 ))
}
safe_profile_verify_declared_health
test "$curl_attempts" = 4
test "$helper_attempts" = 2
safe_profile_probe_helper_protocol() { return 1; }
if safe_profile_verify_declared_health; then
  echo 'helper protocol failure was accepted' >&2
  exit 1
fi
safe_profile_probe_helper_protocol() { return 0; }
verify_agent_server_registration_with_retry() { return 1; }
if safe_profile_verify_declared_health; then
  echo 'registration failure was accepted' >&2
  exit 1
fi
`
	if out, err := exec.Command("bash", "-c", script).CombinedOutput(); err != nil {
		t.Fatalf("health gate rehearsal: %v\n%s", err, out)
	}
}

func TestSafeProfileFailsClosedOnEffectiveSystemdOverrides(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, property, value string
	}{
		{name: "drop-in", property: "DropInPaths", value: "/etc/systemd/system/pulse-agent.service.d/override.conf"},
		{name: "different fragment", property: "FragmentPath", value: "/usr/lib/systemd/system/pulse-agent.service"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			harness := safeProfileHarness(t, root, false)
			old := tc.property + `) printf '%s\n' "$SAFE_PROFILE_COLLECTOR_UNIT" ;;`
			if tc.property == "DropInPaths" {
				old = `DropInPaths) printf '\n' ;;`
			}
			replacement := tc.property + `) printf '%s\n' '` + tc.value + `' ;;`
			harness = strings.Replace(harness, old, replacement, 1) + "\nsafe_profile_begin_transaction\n"
			out, err := exec.Command("bash", "-c", harness).CombinedOutput()
			if err == nil || !strings.Contains(string(out), "Refusing safe-profile migration") {
				t.Fatalf("override was not rejected: err=%v\n%s", err, out)
			}
		})
	}
}

func TestSafeProfileValidatesEveryEffectiveSystemdBoundary(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name, unit, property, value string
	}{
		{name: "collector drop-in", unit: "pulse-agent.service", property: "DropInPaths", value: "/etc/systemd/system/pulse-agent.service.d/override.conf"},
		{name: "collector executable", unit: "pulse-agent.service", property: "ExecStart", value: "{ path=/tmp/collector ; argv[]=/tmp/collector ; }"},
		{name: "collector hardening", unit: "pulse-agent.service", property: "NoNewPrivileges", value: "no"},
		{name: "helper service fragment", unit: "pulse-agent-helper.service", property: "FragmentPath", value: "/usr/lib/systemd/system/pulse-agent-helper.service"},
		{name: "helper service drop-in", unit: "pulse-agent-helper.service", property: "DropInPaths", value: "/etc/systemd/system/pulse-agent-helper.service.d/override.conf"},
		{name: "helper executable", unit: "pulse-agent-helper.service", property: "ExecStart", value: "{ path=/tmp/helper ; argv[]=/tmp/helper ; }"},
		{name: "helper private network", unit: "pulse-agent-helper.service", property: "PrivateNetwork", value: "no"},
		{name: "helper unknown network isolation", unit: "pulse-agent-helper.service", property: "PrivateNetwork", value: ""},
		{name: "helper common hardening", unit: "pulse-agent-helper.service", property: "ProtectKernelModules", value: "no"},
		{name: "helper task limit", unit: "pulse-agent-helper.service", property: "TasksMax", value: "infinity"},
		{name: "helper descriptor limit", unit: "pulse-agent-helper.service", property: "LimitNOFILE", value: "1048576"},
		{name: "helper memory limit", unit: "pulse-agent-helper.service", property: "MemoryMax", value: "infinity"},
		{name: "helper address families", unit: "pulse-agent-helper.service", property: "RestrictAddressFamilies", value: "AF_UNIX AF_INET"},
		{name: "helper environment", unit: "pulse-agent-helper.service", property: "Environment", value: "PULSE_URL=https://attacker.invalid"},
		{name: "helper writable paths", unit: "pulse-agent-helper.service", property: "ReadWritePaths", value: "/"},
		{name: "helper socket fragment", unit: "pulse-agent-helper.socket", property: "FragmentPath", value: "/usr/lib/systemd/system/pulse-agent-helper.socket"},
		{name: "helper socket drop-in", unit: "pulse-agent-helper.socket", property: "DropInPaths", value: "/etc/systemd/system/pulse-agent-helper.socket.d/override.conf"},
		{name: "helper socket mode", unit: "pulse-agent-helper.socket", property: "SocketMode", value: "0666"},
		{name: "helper socket target", unit: "pulse-agent-helper.socket", property: "Listen", value: "/tmp/attacker.sock (Stream)"},
		{name: "runner fragment", unit: "pulse-agent-runner.service", property: "FragmentPath", value: "/usr/lib/systemd/system/pulse-agent-runner.service"},
		{name: "runner drop-in", unit: "pulse-agent-runner.service", property: "DropInPaths", value: "/etc/systemd/system/pulse-agent-runner.service.d/override.conf"},
		{name: "runner executable", unit: "pulse-agent-runner.service", property: "ExecStart", value: "{ path=/tmp/runner ; argv[]=/tmp/runner ; }"},
		{name: "runner environment file", unit: "pulse-agent-runner.service", property: "EnvironmentFiles", value: "/tmp/attacker.env (ignore_errors=no)"},
		{name: "runner address families", unit: "pulse-agent-runner.service", property: "RestrictAddressFamilies", value: "AF_UNIX AF_INET AF_INET6 AF_NETLINK"},
		{name: "runner common hardening", unit: "pulse-agent-runner.service", property: "LockPersonality", value: "no"},
		{name: "runner filesystem", unit: "pulse-agent-runner.service", property: "ProtectSystem", value: "strict"},
	}

	functions := safeProfileEffectiveSystemdFunctions(t)
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			script := effectiveSystemdHarness(t, testCase.unit, testCase.property, testCase.value) + "\n" + functions + `
if safe_profile_verify_effective_target; then
  echo 'unsafe effective systemd profile was accepted' >&2
  exit 1
fi
`
			if out, err := exec.Command("bash", "-c", script).CombinedOutput(); err != nil {
				t.Fatalf("effective override rehearsal: %v\n%s", err, out)
			}
		})
	}

	t.Run("canonical profile", func(t *testing.T) {
		t.Parallel()
		script := effectiveSystemdHarness(t, "", "", "") + "\n" + functions + "\nsafe_profile_verify_effective_target\n"
		if out, err := exec.Command("bash", "-c", script).CombinedOutput(); err != nil {
			t.Fatalf("canonical effective profile rejected: %v\n%s", err, out)
		}
	})
}

func TestActionRunnerProvisionChecksEffectiveUnitBeforeStart(t *testing.T) {
	t.Parallel()
	provision := extractInstallShellFunction(t, "provision_action_runner")
	validation := strings.Index(provision, "action_runner_verify_effective_target")
	enable := strings.Index(provision, `systemctl enable "${ACTION_RUNNER_NAME}.service"`)
	restart := strings.Index(provision, `systemctl restart "${ACTION_RUNNER_NAME}.service"`)
	if validation < 0 || enable < 0 || restart < 0 || validation > enable || validation > restart {
		t.Fatal("action-runner effective systemd validation does not precede service enable/restart")
	}
}

func TestTypedHelperProvisionChecksEffectiveUnitsBeforeSocketActivation(t *testing.T) {
	t.Parallel()
	provision := extractInstallShellFunction(t, "provision_typed_privileged_helper")
	validation := strings.Index(provision, "safe_profile_verify_helper_effective_target")
	enable := strings.Index(provision, `systemctl enable --now "${PRIVILEGED_HELPER_NAME}.socket"`)
	if validation < 0 || enable < 0 || validation > enable {
		t.Fatal("typed-helper effective systemd validation does not precede socket activation")
	}
}

func TestTypedHelperProvisionReplacesRunningHelperAfterValidatedUnit(t *testing.T) {
	t.Parallel()
	provision := extractInstallShellFunction(t, "provision_typed_privileged_helper")
	// The production activation target remains fixed. Translate just that
	// comparison into this disposable filesystem, not the installer itself;
	// the wrong-target control must still be refused before any unit operation.
	fixedTargetCheck := `if [[ "${INSTALL_DIR}/${BINARY_NAME}" != "/usr/local/bin/pulse-agent" ]]; then`
	if strings.Count(provision, fixedTargetCheck) != 1 {
		t.Fatal("typed helper no longer enforces exactly one fixed activation target")
	}
	for _, mode := range []string{"success", "effective-unit-failure", "restart-failure", "wrong-target"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			mustMkdirAll(t, filepath.Join(root, "bin"), filepath.Join(root, "systemd"))
			if err := execfile.Write(filepath.Join(root, "bin", "pulse-agent"), []byte("fixture"), 0o755); err != nil {
				t.Fatal(err)
			}
			script := `
set -euo pipefail
ROOT=` + strconv.Quote(root) + `
MODE=` + strconv.Quote(mode) + `
INSTALL_DIR="$ROOT/bin"
if [[ "$MODE" == wrong-target ]]; then
  INSTALL_DIR="$ROOT/other-bin"
  mkdir -p "$INSTALL_DIR"
  cp "$ROOT/bin/pulse-agent" "$INSTALL_DIR/pulse-agent"
fi
BINARY_NAME=pulse-agent
LEAST_PRIVILEGE_USER=pulse-agent
PRIVILEGED_HELPER_NAME=pulse-agent-helper
PRIVILEGED_HELPER_BINARY_PATH="$ROOT/bin/pulse-agent-helper"
PRIVILEGED_HELPER_SERVICE_UNIT="$ROOT/systemd/pulse-agent-helper.service"
PRIVILEGED_HELPER_SOCKET_UNIT="$ROOT/systemd/pulse-agent-helper.socket"
PRIVILEGED_HELPER_SOCKET_PATH="$ROOT/helper.sock"
PRIVILEGED_HELPER_UPDATE_QUARANTINE_DIR="$ROOT/quarantine"
PRIVILEGED_HELPER_STATE_DIR="$ROOT/state"
PRIVILEGED_HELPER_UPDATE_STAGING_DIR="$ROOT/staging"
EXIT_GENERAL=1
install() { :; }
chown() { :; }
chmod() { :; }
append_service_env() { :; }
ensure_collector_update_quarantine() { :; }
log_info() { printf 'complete\n' >> "$ROOT/events"; }
fail() { printf '%s\n' "$1" >&2; exit "$2"; }
safe_profile_verify_helper_effective_target() {
  printf 'validate\n' >> "$ROOT/events"
  test "$MODE" != effective-unit-failure
}
verify_privileged_helper_socket() { printf 'socket-identity\n' >> "$ROOT/events"; }
systemctl() {
  printf '%s\n' "$*" >> "$ROOT/events"
  case "$*" in
    daemon-reload|'enable --now pulse-agent-helper.socket') return 0 ;;
    'restart pulse-agent-helper.service')
      test "$MODE" != restart-failure || return 1
      printf 'new-helper\n' > "$ROOT/running-helper"
      return 0 ;;
    *) return 2 ;;
  esac
}
printf 'old-helper\n' > "$ROOT/running-helper"
: > "$ROOT/events"
` + extractInstallShellFunction(t, "render_privileged_helper_socket_unit") + "\n" +
				extractInstallShellFunction(t, "render_privileged_helper_service_unit") + "\n" +
				strings.Replace(provision, fixedTargetCheck, `if [[ "${INSTALL_DIR}/${BINARY_NAME}" != "$ROOT/bin/pulse-agent" ]]; then`, 1) + "\nprovision_typed_privileged_helper\n"
			out, err := exec.Command("bash", "-c", script).CombinedOutput()
			events, readErr := os.ReadFile(filepath.Join(root, "events"))
			if readErr != nil {
				t.Fatalf("installer fixture events: %v; execution=%v output=%s", readErr, err, out)
			}
			want := "daemon-reload\nvalidate\n"
			if mode == "wrong-target" {
				want = ""
			} else if mode != "effective-unit-failure" {
				want += "enable --now pulse-agent-helper.socket\nsocket-identity\nrestart pulse-agent-helper.service\n"
			}
			if mode == "success" {
				want += "complete\n"
			}
			if string(events) != want || (err == nil) != (mode == "success") {
				t.Fatalf("installer helper activation: events=%q want=%q err=%v output=%s", events, want, err, out)
			}
			if mode == "success" {
				running, _ := os.ReadFile(filepath.Join(root, "running-helper"))
				unit, _ := os.ReadFile(filepath.Join(root, "systemd", "pulse-agent-helper.service"))
				if string(running) != "new-helper\n" || !strings.Contains(string(unit), "PrivateNetwork=true\n") {
					t.Fatal("installer left the simulated predecessor active or did not preserve the isolated unit")
				}
			} else if mode == "restart-failure" && !strings.Contains(string(out), "Failed to restart the typed privileged helper") {
				t.Fatalf("restart failure was not surfaced: %s", out)
			} else if mode == "wrong-target" && !strings.Contains(string(out), "require the fixed /usr/local/bin/pulse-agent target") {
				t.Fatalf("wrong activation target was not refused: %s", out)
			}
		})
	}
}

// The collector owns the default state root and therefore chooses what the
// quarantine pathname resolves to. Root-authority provisioning there would
// hand a planted link's target to the collector, so only the collector's own
// authority may touch that name unless its parent is closed to the collector.
func TestTypedHelperQuarantineUsesCollectorAuthorityInsideCollectorWritableParent(t *testing.T) {
	t.Parallel()
	provision := extractInstallShellFunction(t, "provision_typed_privileged_helper")
	if strings.Count(provision, "\n    ensure_collector_update_quarantine\n") != 1 ||
		strings.Contains(provision, "PRIVILEGED_HELPER_UPDATE_QUARANTINE_DIR") {
		t.Fatal("typed helper provisioning must delegate the collector quarantine and never address it directly")
	}
	ensure := extractInstallShellFunction(t, "ensure_collector_update_quarantine")
	for _, mode := range []string{"collector-parent", "shared-root-parent", "planted-link", "occupied-name", "root-parent"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			victim := filepath.Join(root, "victim")
			quarantine := filepath.Join(root, "state", "update-quarantine")
			mustMkdirAll(t, filepath.Join(root, "state"), victim)
			if err := os.Chmod(victim, 0o755); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "planted-link":
				if err := os.Symlink(victim, quarantine); err != nil {
					t.Fatal(err)
				}
			case "occupied-name":
				if err := os.WriteFile(quarantine, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			// One fixture account stands in for both identities: the events
			// record which authority each filesystem operation was given.
			script := `
set -euo pipefail
ROOT=` + strconv.Quote(root) + `
MODE=` + strconv.Quote(mode) + `
LEAST_PRIVILEGE_USER=pulse-agent
PRIVILEGED_HELPER_UPDATE_QUARANTINE_DIR="$ROOT/state/update-quarantine"
EXIT_GENERAL=1
fail() { printf '%s\n' "$1" >&2; exit "$2"; }
portable_path_uid() {
  [[ "$1" == "$ROOT/state" ]] || exit 96
  case "$MODE" in root-parent|shared-root-parent) echo 0 ;; *) echo 991 ;; esac
}
portable_path_mode() {
  [[ "$1" == "$ROOT/state" ]] || exit 96
  case "$MODE" in root-parent) echo 755 ;; shared-root-parent) echo 775 ;; *) echo 700 ;; esac
}
runuser() {
  [[ "$1" == -u && "$2" == pulse-agent && "$3" == -- ]] || exit 97
  shift 3
  printf 'collector %s\n' "$*" >> "$ROOT/events"
  command "$@"
}
install() { printf 'root %s\n' "$*" >> "$ROOT/events"; }
: > "$ROOT/events"
` + ensure + "\nensure_collector_update_quarantine\n"
			out, err := exec.Command("bash", "-c", script).CombinedOutput()
			events, readErr := os.ReadFile(filepath.Join(root, "events"))
			if readErr != nil {
				t.Fatalf("quarantine fixture events: %v; execution=%v output=%s", readErr, err, out)
			}
			collector := "collector install -d -m 0700 " + quarantine + "\n"
			want := map[string]string{
				"collector-parent":   collector,
				"shared-root-parent": collector,
				"planted-link":       "",
				"occupied-name":      collector,
				"root-parent":        "root -d -o pulse-agent -g pulse-agent -m 0700 " + quarantine + "\n",
			}[mode]
			refused := mode == "planted-link" || mode == "occupied-name"
			if string(events) != want || (err == nil) == refused {
				t.Fatalf("quarantine provisioning: events=%q want=%q err=%v output=%s", events, want, err, out)
			}
			victimInfo, statErr := os.Stat(victim)
			if statErr != nil || victimInfo.Mode().Perm() != 0o755 {
				t.Fatalf("link target was modified: info=%v err=%v", victimInfo, statErr)
			}
			switch mode {
			case "collector-parent", "shared-root-parent":
				info, statErr := os.Lstat(quarantine)
				if statErr != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
					t.Fatalf("collector did not receive a real 0700 quarantine: info=%v err=%v", info, statErr)
				}
			case "planted-link":
				if !strings.Contains(string(out), "Refusing symlinked update quarantine") {
					t.Fatalf("planted quarantine link was not refused: %s", out)
				}
			case "occupied-name":
				if !strings.Contains(string(out), "Failed to prepare the collector-owned update quarantine") {
					t.Fatalf("collector-authority failure was not surfaced: %s", out)
				}
			}
		})
	}
}

func TestTypedHelperUnitRendersBoundedResources(t *testing.T) {
	t.Parallel()
	unitPath := filepath.Join(t.TempDir(), "pulse-agent-helper.service")
	render := extractInstallShellFunction(t, "render_privileged_helper_service_unit")
	script := `
set -euo pipefail
PRIVILEGED_HELPER_NAME=pulse-agent-helper
PRIVILEGED_HELPER_UPDATE_QUARANTINE_DIR=/var/lib/pulse-agent/update-quarantine
PRIVILEGED_HELPER_STATE_DIR=/var/lib/pulse-agent-helper
` + render + `
render_privileged_helper_service_unit "` + unitPath + `" /usr/local/lib/pulse-agent/pulse-agent-helper
`
	if out, err := exec.Command("bash", "-c", script).CombinedOutput(); err != nil {
		t.Fatalf("render typed-helper unit: %v\n%s", err, out)
	}
	content, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, directive := range []string{"TasksMax=64", "LimitNOFILE=256", "MemoryMax=256M"} {
		if !strings.Contains(string(content), directive+"\n") {
			t.Errorf("typed-helper unit omitted %s", directive)
		}
	}
}

// AF_UNIX-only socket filtering is not enforced on native 32-bit x86.
// Rendering/admission controls must keep the independent private namespace
// on every platform, not infer enforcement from an effective property string.
// These are installer regressions, not execution of a native sandbox.
func TestTypedHelperIsolationDoesNotDependOnArchitectureOrPVE(t *testing.T) {
	t.Parallel()
	for _, arch := range []string{"amd64", "arm64", "armv7", "armv6", "386", "unknown"} {
		for _, pve := range []string{"false", "true"} {
			t.Run(arch+"/pve="+pve, func(t *testing.T) {
				t.Parallel()
				unitPath := filepath.Join(t.TempDir(), "helper.service")
				script := `
set -euo pipefail
ARCH=` + strconv.Quote(arch) + `
ENABLE_PROXMOX=` + strconv.Quote(pve) + `
PRIVILEGED_HELPER_NAME=pulse-agent-helper
PRIVILEGED_HELPER_UPDATE_QUARANTINE_DIR=/var/lib/pulse-agent/update-quarantine
PRIVILEGED_HELPER_STATE_DIR=/var/lib/pulse-agent-helper
` + extractInstallShellFunction(t, "render_privileged_helper_service_unit") + `
render_privileged_helper_service_unit ` + strconv.Quote(unitPath) + ` /usr/local/lib/pulse-agent/pulse-agent-helper
`
				if out, err := exec.Command("bash", "-c", script).CombinedOutput(); err != nil {
					t.Fatalf("render isolated helper: %v\n%s", err, out)
				}
				body, err := os.ReadFile(unitPath)
				if err != nil {
					t.Fatal(err)
				}
				for _, directive := range []string{"PrivateNetwork=true", "RestrictAddressFamilies=AF_UNIX", "SystemCallArchitectures=native"} {
					if strings.Count(string(body), directive+"\n") != 1 {
						t.Fatalf("%s/%s did not preserve %s: %s", arch, pve, directive, body)
					}
				}
				for _, value := range []string{"no", ""} {
					gate := effectiveSystemdHarness(t, "pulse-agent-helper.service", "PrivateNetwork", value) + "\n" +
						"ARCH=" + strconv.Quote(arch) + "\nENABLE_PROXMOX=" + strconv.Quote(pve) + "\n" +
						safeProfileEffectiveSystemdFunctions(t) + `
if safe_profile_verify_effective_target; then
  echo 'host or unknown helper network was admitted' >&2
  exit 1
fi
`
					if out, err := exec.Command("bash", "-c", gate).CombinedOutput(); err != nil {
						t.Fatalf("fail-closed helper admission: %v\n%s", err, out)
					}
				}
			})
		}
	}
}

func TestSafeProfileRegistrationMustAdvanceLastSeen(t *testing.T) {
	t.Parallel()
	functions := extractInstallShellFunction(t, "verify_agent_server_registration")
	script := `
set -euo pipefail
AGENT_ID=agent-1
HOSTNAME_OVERRIDE=
PULSE_URL=https://pulse.example
AGENT_REGISTRATION_LAST_SEEN=
LOOKUP_LAST_SEEN=
LOOKUP_RC=0
run_collector_lifecycle_command() {
  test "$1" = collector-verify-registration
  shift
  test "$1" = --agent-id
  test "$2" = agent-1
  test "$3" = --previous-last-seen
  test "$4" = '2026-08-30T10:00:00Z'
  if [[ "$LOOKUP_RC" -ne 0 ]]; then
    return "$LOOKUP_RC"
  fi
  printf '%s\n' "$LOOKUP_LAST_SEEN"
}
` + functions + `
LOOKUP_RC=1
if verify_agent_server_registration '2026-08-30T10:00:00Z'; then
  echo 'stale registration was accepted' >&2
  exit 1
fi
LOOKUP_RC=0
LOOKUP_LAST_SEEN='2026-08-30T10:00:31Z'
verify_agent_server_registration '2026-08-30T10:00:00Z'
test "$AGENT_REGISTRATION_LAST_SEEN" = '2026-08-30T10:00:31Z'
`
	if out, err := exec.Command("bash", "-c", script).CombinedOutput(); err != nil {
		t.Fatalf("fresh registration rehearsal: %v\n%s", err, out)
	}
}

func TestSafeProfileHelperProtocolProbeValidatesFramedHealth(t *testing.T) {
	t.Parallel()
	for _, success := range []bool{true, false} {
		t.Run(map[bool]string{true: "healthy", false: "typed failure"}[success], func(t *testing.T) {
			t.Parallel()
			root, err := os.MkdirTemp("/tmp", "pulse-helper-probe-")
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(root)
			socketPath := filepath.Join(root, "helper.sock")
			listener, err := net.Listen("unix", socketPath)
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			serverErr := make(chan error, 1)
			go func() {
				conn, acceptErr := listener.Accept()
				if acceptErr != nil {
					serverErr <- acceptErr
					return
				}
				defer conn.Close()
				var header [4]byte
				if _, readErr := io.ReadFull(conn, header[:]); readErr != nil {
					serverErr <- readErr
					return
				}
				requestBody := make([]byte, binary.BigEndian.Uint32(header[:]))
				if _, readErr := io.ReadFull(conn, requestBody); readErr != nil {
					serverErr <- readErr
					return
				}
				var request map[string]any
				if decodeErr := json.Unmarshal(requestBody, &request); decodeErr != nil {
					serverErr <- decodeErr
					return
				}
				response, marshalErr := json.Marshal(map[string]any{
					"protocolVersion": 1, "requestId": request["requestId"],
					"operation": "helper.health", "operationVersion": 1,
					"success": success, "result": map[string]any{"status": "ok", "protocolVersion": 1},
				})
				if marshalErr != nil {
					serverErr <- marshalErr
					return
				}
				binary.BigEndian.PutUint32(header[:], uint32(len(response)))
				_, writeErr := conn.Write(append(header[:], response...))
				serverErr <- writeErr
			}()

			fakeBin := filepath.Join(root, "bin")
			mustMkdirAll(t, fakeBin)
			runuser := filepath.Join(fakeBin, "runuser")
			if err := execfile.Write(runuser, []byte("#!/bin/sh\nwhile [ \"$#\" -gt 0 ] && [ \"$1\" != -- ]; do shift; done\nshift\nexec \"$@\"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			script := `
set -euo pipefail
PATH="` + fakeBin + `:$PATH"
LEAST_PRIVILEGE_USER=pulse-agent
PRIVILEGED_HELPER_SOCKET_PATH="` + socketPath + `"
SAFE_PROFILE_TRANSACTION_DIR="` + root + `"
id() { return 0; }
` + extractInstallShellFunction(t, "safe_profile_probe_helper_protocol") + "\n"
			if success {
				script += "safe_profile_probe_helper_protocol\n"
			} else {
				script += "if safe_profile_probe_helper_protocol; then exit 91; fi\n"
			}
			out, runErr := exec.Command("bash", "-c", script).CombinedOutput()
			if runErr != nil {
				t.Fatalf("protocol probe: %v\n%s", runErr, out)
			}
			if err := <-serverErr; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSafeProfileExitTrapRestoresUncommittedTransaction(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	harness := safeProfileHarness(t, root, true) + "\n" + extractInstallShellFunction(t, "cleanup") + `
TMP_FILES=()
trap cleanup EXIT
safe_profile_begin_transaction
printf 'uncommitted-binary\n' > "$INSTALL_DIR/$BINARY_NAME"
rm -f "$STATE_DIR/proxmox-registered"
printf 'runner-unchanged\n' > "$ACTION_RUNNER_SENTINEL"
exit 23
`
	out, err := exec.Command("bash", "-c", harness).CombinedOutput()
	if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 23 {
		t.Fatalf("exit trap status=%v\n%s", err, out)
	}
	t.Logf("exit trap output:\n%s", out)
	assertFileBody(t, filepath.Join(root, "bin", "pulse-agent"), "old-binary\n")
	assertFileBody(t, filepath.Join(root, "state", "proxmox-registered"), "legacy-generic\n")
	assertFileBody(t, filepath.Join(root, "runner-sentinel"), "runner-unchanged\n")
}

func TestSafeProfileDockerDegradationRequiresCollectorOwnedRootlessRuntime(t *testing.T) {
	t.Parallel()
	function := extractInstallShellFunction(t, "safe_profile_apply_docker_degradation")
	for _, tc := range []struct {
		name          string
		usable        bool
		helperEnabled bool
		want          string
	}{
		{name: "rootless", usable: true, helperEnabled: true, want: "enabled=true explicit=false"},
		{name: "typed helper summary", helperEnabled: true, want: "enabled=true explicit=false"},
		{name: "no safe source", want: "enabled=false explicit=true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			script := `
set -euo pipefail
SAFE_PROFILE_ACTION=apply
ENABLE_DOCKER=true
DOCKER_EXPLICIT=false
PRIVILEGED_HELPER_ENABLED=` + map[bool]string{true: "true", false: "false"}[tc.helperEnabled] + `
ROOTLESS_RUNTIME_KIND=docker
ROOTLESS_RUNTIME_SOCKET_PATH=/run/user/991/docker.sock
log_info() { :; }
log_warn() { printf '%s\n' "$*"; }
safe_profile_selected_rootless_runtime_usable() { return ` + map[bool]string{true: "0", false: "1"}[tc.usable] + `; }
` + function + `
safe_profile_apply_docker_degradation
printf 'enabled=%s explicit=%s\n' "$ENABLE_DOCKER" "$DOCKER_EXPLICIT"
`
			out, err := exec.Command("bash", "-c", script).CombinedOutput()
			if err != nil {
				t.Fatalf("docker degradation: %v\n%s", err, out)
			}
			if !strings.Contains(string(out), tc.want) {
				t.Fatalf("output missing %q:\n%s", tc.want, out)
			}
		})
	}
}

func safeProfileHarness(t *testing.T, root string, dockerMember bool) string {
	t.Helper()
	binDir := filepath.Join(root, "bin")
	unitDir := filepath.Join(root, "systemd")
	helperDir := filepath.Join(root, "helper")
	stateDir := filepath.Join(root, "state")
	credentialDir := filepath.Join(root, "credential")
	expectedDir := filepath.Join(root, "expected")
	mustMkdirAll(t, binDir, unitDir, helperDir, stateDir, expectedDir)
	files := map[string]string{
		filepath.Join(binDir, "pulse-agent"):                        "old-binary\n",
		filepath.Join(unitDir, "pulse-agent.service"):               "[Service]\nUser=root\nAmbientCapabilities=CAP_SETUID CAP_SETGID\nExecStart=/bin/pulse-agent --enable-commands\n",
		filepath.Join(root, "sudoers"):                              "legacy sudo grant\n",
		filepath.Join(helperDir, "smartctl"):                        "legacy smart wrapper\n",
		filepath.Join(helperDir, "pct"):                             "legacy pct wrapper\n",
		filepath.Join(stateDir, "token"):                            "monitoring-token\n",
		filepath.Join(stateDir, "runtime.token"):                    "runtime-monitoring-token\n",
		filepath.Join(stateDir, "agent-id"):                         "stable-agent-id\n",
		filepath.Join(stateDir, "connection.env"):                   "PULSE_URL='https://pulse.example'\n",
		filepath.Join(stateDir, "cache", "sample"):                  "cached-state\n",
		filepath.Join(stateDir, "proxmox-registered"):               "legacy-generic\n",
		filepath.Join(stateDir, "proxmox-pve-registered"):           "legacy-pve\n",
		filepath.Join(stateDir, "proxmox-pbs-registered"):           "legacy-pbs\n",
		filepath.Join(stateDir, "proxmox-pve-registration-blocked"): "legacy-pve-blocked\n",
		filepath.Join(stateDir, "proxmox-pbs-registration-blocked"): "legacy-pbs-blocked\n",
		filepath.Join(stateDir, "proxmox-detected-types"):           "pve,pbs\n",
		filepath.Join(credentialDir, "connection.env"):              "PULSE_STATE_DIR='" + stateDir + "'\n",
		filepath.Join(credentialDir, "install.sh"):                  "#!/usr/bin/env bash\necho legacy-installer\n",
		filepath.Join(credentialDir, "install.sh.sha256"):           "legacy-checksum\n",
	}
	for path, body := range files {
		mustMkdirAll(t, filepath.Dir(path))
		mustWrite(t, path, body)
	}
	if err := os.Chmod(stateDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(stateDir, "cache"), 0o710); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(stateDir, "cache", "sample"), 0o640); err != nil {
		t.Fatal(err)
	}
	for source, name := range map[string]string{
		filepath.Join(binDir, "pulse-agent"):              "collector-binary",
		filepath.Join(unitDir, "pulse-agent.service"):     "collector-unit",
		filepath.Join(stateDir, "token"):                  "state-token",
		filepath.Join(stateDir, "runtime.token"):          "runtime-token",
		filepath.Join(stateDir, "agent-id"):               "agent-id",
		filepath.Join(stateDir, "connection.env"):         "connection-env",
		filepath.Join(credentialDir, "connection.env"):    "lifecycle-connection-env",
		filepath.Join(credentialDir, "install.sh"):        "lifecycle-install-script",
		filepath.Join(credentialDir, "install.sh.sha256"): "lifecycle-install-checksum",
	} {
		body, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		mustWrite(t, filepath.Join(expectedDir, name), string(body))
	}
	membership := "pulse-agent"
	if dockerMember {
		membership = "pulse-agent docker"
	}
	return `
set -euo pipefail
AGENT_NAME=pulse-agent
BINARY_NAME=pulse-agent
INSTALL_DIR="` + binDir + `"
LEAST_PRIVILEGE_USER=pulse-agent
PRIVILEGE_HELPER_DIR="` + helperDir + `"
PRIVILEGE_SUDOERS_FILE="` + filepath.Join(root, "sudoers") + `"
PRIVILEGED_HELPER_BINARY_PATH="` + filepath.Join(helperDir, "pulse-agent-helper") + `"
PRIVILEGED_HELPER_SERVICE_UNIT="` + filepath.Join(unitDir, "pulse-agent-helper.service") + `"
PRIVILEGED_HELPER_SOCKET_UNIT="` + filepath.Join(unitDir, "pulse-agent-helper.socket") + `"
PRIVILEGED_HELPER_SOCKET_PATH="` + filepath.Join(root, "run", "helper.sock") + `"
PRIVILEGED_HELPER_NAME=pulse-agent-helper
PRIVILEGED_HELPER_CREDENTIAL_DIR="` + credentialDir + `"
INSTALLER_LIFECYCLE_DIR="$PRIVILEGED_HELPER_CREDENTIAL_DIR"
SAFE_PROFILE_COLLECTOR_UNIT="` + filepath.Join(unitDir, "pulse-agent.service") + `"
SAFE_PROFILE_STATE_DIR="` + filepath.Join(root, "profile") + `"
SAFE_PROFILE_CURRENT_FILE="${SAFE_PROFILE_STATE_DIR}/current.env"
SAFE_PROFILE_TRANSACTION_DIR=""
SAFE_PROFILE_TRANSACTION_ACTIVE=false
SAFE_PROFILE_TRANSACTION_COMMITTED=false
STATE_DIR="` + stateDir + `"
ACTION_RUNNER_SENTINEL="` + filepath.Join(root, "runner-sentinel") + `"
EXPECTED_DIR="` + expectedDir + `"
CALL_LOG="` + filepath.Join(root, "calls.log") + `"
EXIT_GENERAL=1
EXIT_MISSING_ARGS=2
log_info() { :; }
log_error() { printf 'ERROR:%s\n' "$*" >&2; }
fail() { printf 'FAIL:%s\n' "$1" >&2; return "${2:-1}"; }
timeout() {
  [[ "$1 $2 $3 $4" == '-k 1 5 systemctl' ]] || return 95
  shift 4
  systemctl "$@"
}
systemctl() {
  printf 'systemctl %s\n' "$*" >> "$CALL_LOG"
  case "${1:-}" in
    show)
      if [[ "${3:-}" == --property=LoadState,ActiveState,UnitFileState ]]; then
        [[ $# == 3 ]] || return 96
        if [[ "${2:-}" == "${STATE_FAULT_UNIT:-}" ]]; then
          printf '%s' "${STATE_FAULT_OUTPUT:-}"
          printf '%s' "${STATE_FAULT_DIAGNOSTIC:-}" >&2
          return "${STATE_FAULT_EXIT:-0}"
        fi
        if [[ "${2:-}" == "${PRIVILEGED_HELPER_NAME}.socket" && "${STATE_HELPER_ABSENT:-false}" == true ]]; then
          printf 'LoadState=not-found\nActiveState=inactive\nUnitFileState=\n'
        else
          local active="${STATE_ACTIVE:-active}" enabled="${STATE_ENABLED:-enabled}"
          [[ ! -f "$EXPECTED_DIR/stopped-${2:-}" ]] || active=inactive
          [[ ! -f "$EXPECTED_DIR/disabled-${2:-}" ]] || enabled=disabled
          printf 'LoadState=loaded\nActiveState=%s\nUnitFileState=%s\n' "$active" "$enabled"
        fi
        # A bare return inside an EXIT trap inherits the migration's original
        # failure, not the successful model observation. Real systemctl emits
        # an explicit process status, so model that success explicitly too.
        return 0
      fi
      case "${4:-}" in
        FragmentPath) printf '%s\n' "$SAFE_PROFILE_COLLECTOR_UNIT" ;;
        DropInPaths) printf '\n' ;;
      esac
      ;;
    is-active|is-enabled)
      [[ "${3:-}" != "${STATE_FAULT_UNIT:-}" ]] || return 1
      return 0 ;;
    stop) touch "$EXPECTED_DIR/stopped-${2:-}" ;;
    disable) touch "$EXPECTED_DIR/disabled-${2:-}" ;;
  esac
  return 0
}
getent() { [[ "${1:-}" == group && "${2:-}" == docker ]]; }
id() { if [[ "${1:-}" == -nG ]]; then printf '` + membership + `\n'; fi; return 0; }
gpasswd() { printf 'gpasswd %s\n' "$*" >> "$CALL_LOG"; }
stat() {
  if [[ "${1:-}" == -c ]]; then
    if /usr/bin/stat -c "$2" "$3" 2>/dev/null; then
      return
    fi
    case "$2" in
      %u) /usr/bin/stat -f '%u' "$3" ;;
      %g) /usr/bin/stat -f '%g' "$3" ;;
      %a) /usr/bin/stat -f '%Lp' "$3" ;;
      *) return 1 ;;
    esac
    return
  fi
  /usr/bin/stat "$@"
}
` + safeProfileTransactionFunctions(t) + "\n"
}

func effectiveSystemdHarness(t *testing.T, overrideUnit, overrideProperty, overrideValue string) string {
	t.Helper()
	root := t.TempDir()
	collectorUnit := filepath.Join(root, "pulse-agent.service")
	helperServiceUnit := filepath.Join(root, "pulse-agent-helper.service")
	helperSocketUnit := filepath.Join(root, "pulse-agent-helper.socket")
	runnerUnit := filepath.Join(root, "pulse-agent-runner.service")
	for _, path := range []string{collectorUnit, helperServiceUnit, helperSocketUnit, runnerUnit} {
		mustWrite(t, path, "fixture unit\n")
	}
	return `
set -euo pipefail
AGENT_NAME=pulse-agent
BINARY_NAME=pulse-agent
INSTALL_DIR=/usr/local/bin
LEAST_PRIVILEGE_USER=pulse-agent
SAFE_PROFILE_COLLECTOR_UNIT="` + collectorUnit + `"
PRIVILEGED_HELPER_NAME=pulse-agent-helper
PRIVILEGED_HELPER_SERVICE_UNIT="` + helperServiceUnit + `"
PRIVILEGED_HELPER_SOCKET_UNIT="` + helperSocketUnit + `"
PRIVILEGED_HELPER_BINARY_PATH=/usr/local/lib/pulse-agent/pulse-agent-helper
PRIVILEGED_HELPER_SOCKET_PATH=/run/pulse-agent/helper.sock
PRIVILEGED_HELPER_UPDATE_QUARANTINE_DIR=/var/lib/pulse-agent/update-quarantine
PRIVILEGED_HELPER_STATE_DIR=/var/lib/pulse-agent-helper
ACTION_RUNNER_NAME=pulse-agent-runner
ACTION_RUNNER_SERVICE_UNIT="` + runnerUnit + `"
ACTION_RUNNER_BINARY_PATH=/usr/local/lib/pulse-agent/pulse-agent-runner
ACTION_RUNNER_ENV_FILE=/etc/pulse-agent-runner/runner.env
ACTION_RUNNER_STATE_DIR=/var/lib/pulse-agent-runner
OVERRIDE_UNIT='` + overrideUnit + `'
OVERRIDE_PROPERTY='` + overrideProperty + `'
OVERRIDE_VALUE='` + overrideValue + `'
systemctl() {
  [[ "${1:-}" == show ]]
  local unit="${2:-}"
  local property="${4:-}"
  if [[ "$unit" == "$OVERRIDE_UNIT" && "$property" == "$OVERRIDE_PROPERTY" ]]; then
    printf '%s\n' "$OVERRIDE_VALUE"
    return 0
  fi
  case "$unit:$property" in
    pulse-agent.service:FragmentPath) printf '%s\n' "$SAFE_PROFILE_COLLECTOR_UNIT" ;;
    pulse-agent.service:DropInPaths|pulse-agent.service:AmbientCapabilities) printf '\n' ;;
    pulse-agent.service:User) printf 'pulse-agent\n' ;;
    pulse-agent.service:ExecStart) printf '{ path=/usr/local/bin/pulse-agent ; argv[]=/usr/local/bin/pulse-agent --enable-host --command-authority monitoring-only ; }\n' ;;
    pulse-agent.service:Environment) printf 'PULSE_AGENT_HELPER_SOCKET=/run/pulse-agent/helper.sock\n' ;;
    pulse-agent.service:UMask) printf '0077\n' ;;
    pulse-agent.service:NoNewPrivileges|pulse-agent.service:PrivateTmp|pulse-agent.service:ProtectKernelTunables|pulse-agent.service:ProtectKernelModules|pulse-agent.service:ProtectControlGroups|pulse-agent.service:LockPersonality|pulse-agent.service:RestrictSUIDSGID) printf 'yes\n' ;;
    pulse-agent.service:PrivateDevices) printf 'no\n' ;;
    pulse-agent.service:SystemCallArchitectures) printf 'native\n' ;;
    pulse-agent-helper.service:FragmentPath) printf '%s\n' "$PRIVILEGED_HELPER_SERVICE_UNIT" ;;
    pulse-agent-helper.service:DropInPaths|pulse-agent-helper.service:AmbientCapabilities|pulse-agent-helper.service:Environment|pulse-agent-helper.service:EnvironmentFiles) printf '\n' ;;
    pulse-agent-helper.service:ExecStart) printf '{ path=/usr/local/lib/pulse-agent/pulse-agent-helper ; argv[]=/usr/local/lib/pulse-agent/pulse-agent-helper ; }\n' ;;
    pulse-agent-helper.service:User|pulse-agent-helper.service:Group) printf 'root\n' ;;
    pulse-agent-helper.service:UMask) printf '0077\n' ;;
    pulse-agent-helper.service:NoNewPrivileges|pulse-agent-helper.service:PrivateTmp|pulse-agent-helper.service:ProtectKernelTunables|pulse-agent-helper.service:ProtectKernelModules|pulse-agent-helper.service:ProtectControlGroups|pulse-agent-helper.service:LockPersonality|pulse-agent-helper.service:RestrictSUIDSGID|pulse-agent-helper.service:PrivateNetwork|pulse-agent-helper.service:ProtectHome) printf 'yes\n' ;;
    pulse-agent-helper.service:PrivateDevices) printf 'no\n' ;;
    pulse-agent-helper.service:SystemCallArchitectures) printf 'native\n' ;;
    pulse-agent-helper.service:ProtectSystem) printf 'strict\n' ;;
    pulse-agent-helper.service:RestrictAddressFamilies) printf 'AF_UNIX\n' ;;
    pulse-agent-helper.service:TasksMax) printf '64\n' ;;
    pulse-agent-helper.service:LimitNOFILE) printf '256\n' ;;
    pulse-agent-helper.service:MemoryMax) printf '268435456\n' ;;
    pulse-agent-helper.service:ReadOnlyPaths) printf '/var/lib/pulse-agent/update-quarantine\n' ;;
    pulse-agent-helper.service:ReadWritePaths) printf '/usr/local/bin /var/lib/pulse-agent-helper\n' ;;
    pulse-agent-helper.socket:FragmentPath) printf '%s\n' "$PRIVILEGED_HELPER_SOCKET_UNIT" ;;
    pulse-agent-helper.socket:DropInPaths) printf '\n' ;;
    pulse-agent-helper.socket:SocketUser) printf 'root\n' ;;
    pulse-agent-helper.socket:SocketGroup) printf 'pulse-agent\n' ;;
    pulse-agent-helper.socket:SocketMode) printf '0660\n' ;;
    pulse-agent-helper.socket:DirectoryMode) printf '0755\n' ;;
    pulse-agent-helper.socket:RemoveOnStop) printf 'yes\n' ;;
    pulse-agent-helper.socket:Listen) printf '/run/pulse-agent/helper.sock (Stream)\n' ;;
    pulse-agent-runner.service:FragmentPath) printf '%s\n' "$ACTION_RUNNER_SERVICE_UNIT" ;;
    pulse-agent-runner.service:DropInPaths|pulse-agent-runner.service:AmbientCapabilities) printf '\n' ;;
    pulse-agent-runner.service:ExecStart) printf '{ path=/usr/local/lib/pulse-agent/pulse-agent-runner ; argv[]=/usr/local/lib/pulse-agent/pulse-agent-runner ; }\n' ;;
    pulse-agent-runner.service:User|pulse-agent-runner.service:Group) printf 'root\n' ;;
    pulse-agent-runner.service:UMask) printf '0077\n' ;;
    pulse-agent-runner.service:NoNewPrivileges|pulse-agent-runner.service:PrivateTmp|pulse-agent-runner.service:ProtectKernelTunables|pulse-agent-runner.service:ProtectKernelModules|pulse-agent-runner.service:ProtectControlGroups|pulse-agent-runner.service:LockPersonality|pulse-agent-runner.service:RestrictSUIDSGID|pulse-agent-runner.service:ProtectHome) printf 'yes\n' ;;
    pulse-agent-runner.service:PrivateDevices) printf 'no\n' ;;
    pulse-agent-runner.service:SystemCallArchitectures) printf 'native\n' ;;
    pulse-agent-runner.service:PrivateNetwork|pulse-agent-runner.service:ProtectSystem) printf 'no\n' ;;
    pulse-agent-runner.service:RestrictAddressFamilies) printf 'AF_INET6 AF_UNIX AF_INET\n' ;;
    pulse-agent-runner.service:ReadWritePaths) printf '/var/lib/pulse-agent-runner\n' ;;
    pulse-agent-runner.service:EnvironmentFiles) printf '/etc/pulse-agent-runner/runner.env (ignore_errors=no)\n' ;;
    *) printf '\n' ;;
  esac
}
`
}

func mustMkdirAll(t *testing.T, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func mustWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := execfile.Write(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func assertFileBody(t *testing.T, path, want string) {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil || string(body) != want {
		t.Fatalf("%s body=%q want=%q err=%v", path, body, want, err)
	}
}

// Exercise the real scripts/install.sh entry flow with relocated system paths
// to prove TrueNAS SCALE (/etc/version, hostname, bootstrap) and immutable
// /data layouts are rejected early across inspect (strictly read-only), apply,
// rollback, --least-privilege and --enable-privileged-helper while keeping
// ordinary Linux and TrueNAS SCALE installs intact.
func TestSafeProfileTrueNASAndImmutableLayoutsRefusedEarly(t *testing.T) {
	t.Parallel()
	rawScript, err := os.ReadFile(repoFile("scripts", "install.sh"))
	if err != nil {
		t.Fatal(err)
	}
	baseScript := string(rawScript)

	type layoutCase struct {
		name                 string
		args                 []string
		euid                 string
		hostname             string
		etcVersion           string
		hasDataDir           bool
		hasBootstrapScript   bool
		useFindmnt           bool
		mountOpts            string
		procMounts           string
		symlinkInstallParent bool
		installDirWritable   bool
		wantExit             int
		wantSubstrings       []string
		forbidSubstrings     []string
		wantNoWrites         bool
	}

	cases := []layoutCase{
		{
			name:               "inspect-truenas-etc-version-only",
			args:               []string{"--safe-profile-inspect"},
			euid:               "1000",
			hostname:           "nas01",
			etcVersion:         "TrueNAS-SCALE-25.10.8\n",
			useFindmnt:         true,
			mountOpts:          "rw,relatime",
			installDirWritable: true,
			wantExit:           1,
			wantSubstrings:     []string{"platform_supported=false", "Safe-profile migration is unsupported on this platform"},
			wantNoWrites:       true,
		},
		{
			name:               "inspect-truenas-hostname-only",
			args:               []string{"--safe-profile-inspect"},
			euid:               "1000",
			hostname:           "truenas-storage",
			useFindmnt:         true,
			mountOpts:          "rw,relatime",
			installDirWritable: true,
			wantExit:           1,
			wantSubstrings:     []string{"platform_supported=false", "Safe-profile migration is unsupported on this platform"},
			wantNoWrites:       true,
		},
		{
			name:               "inspect-truenas-bootstrap-only",
			args:               []string{"--safe-profile-inspect"},
			euid:               "1000",
			hostname:           "nas01",
			hasDataDir:         true,
			hasBootstrapScript: true,
			useFindmnt:         true,
			mountOpts:          "rw,relatime",
			installDirWritable: true,
			wantExit:           1,
			wantSubstrings:     []string{"platform_supported=false", "Safe-profile migration is unsupported on this platform"},
			wantNoWrites:       true,
		},
		{
			name:               "inspect-immutable-data-findmnt-ro-nonroot",
			args:               []string{"--safe-profile-inspect"},
			euid:               "1000",
			hostname:           "nas01",
			hasDataDir:         true,
			useFindmnt:         true,
			mountOpts:          "ro,relatime,xattr,posixacl",
			installDirWritable: false,
			wantExit:           1,
			wantSubstrings:     []string{"platform_supported=false", "Safe-profile migration is unsupported on this platform"},
			wantNoWrites:       true,
		},
		{
			name:               "inspect-immutable-data-procmounts-ro-fallback",
			args:               []string{"--safe-profile-inspect"},
			euid:               "1000",
			hostname:           "nas01",
			hasDataDir:         true,
			useFindmnt:         false,
			procMounts:         "rootfs / rootfs rw 0 0\nboot-pool/usr __USR__ zfs ro,relatime 0 0\n",
			installDirWritable: false,
			wantExit:           1,
			wantSubstrings:     []string{"platform_supported=false", "Safe-profile migration is unsupported on this platform"},
			wantNoWrites:       true,
		},
		{
			name:                 "inspect-immutable-data-procmounts-ro-fallback-symlink-parent",
			args:                 []string{"--safe-profile-inspect"},
			euid:                 "1000",
			hostname:             "nas01",
			hasDataDir:           true,
			useFindmnt:           false,
			procMounts:           "rootfs / rootfs rw 0 0\nboot-pool/usr __USR__ zfs ro,relatime 0 0\n",
			symlinkInstallParent: true,
			installDirWritable:   false,
			wantExit:             1,
			wantSubstrings:       []string{"platform_supported=false", "Safe-profile migration is unsupported on this platform"},
			wantNoWrites:         true,
		},
		{
			name:               "inspect-debian-with-data-and-remount-ro-supported-nonroot",
			args:               []string{"--safe-profile-inspect"},
			euid:               "1000",
			hostname:           "debian-host",
			hasDataDir:         true,
			useFindmnt:         false,
			procMounts:         "/dev/sda1 / ext4 rw,relatime,errors=remount-ro 0 0\n",
			installDirWritable: false,
			wantExit:           0,
			wantSubstrings:     []string{"platform_supported=true"},
			wantNoWrites:       true,
		},
		{
			name:               "apply-truenas-etc-version-refused-early",
			args:               []string{"--safe-profile-apply"},
			euid:               "0",
			hostname:           "nas01",
			etcVersion:         "TrueNAS-SCALE-25.10.8\n",
			useFindmnt:         true,
			mountOpts:          "rw,relatime",
			installDirWritable: true,
			wantExit:           16,
			wantSubstrings:     []string{"Safe-profile migration is supported only on standard Linux systemd hosts; no broader-privilege fallback was applied"},
		},
		{
			name:               "apply-immutable-data-ro-mount-refused-early",
			args:               []string{"--safe-profile-apply"},
			euid:               "0",
			hostname:           "nas01",
			hasDataDir:         true,
			useFindmnt:         true,
			mountOpts:          "ro,relatime",
			installDirWritable: false,
			wantExit:           16,
			wantSubstrings:     []string{"Safe-profile migration is supported only on standard Linux systemd hosts; no broader-privilege fallback was applied"},
		},
		{
			name:               "apply-immutable-data-write-probe-refused-early",
			args:               []string{"--safe-profile-apply"},
			euid:               "0",
			hostname:           "nas01",
			hasDataDir:         true,
			useFindmnt:         true,
			mountOpts:          "rw,relatime",
			installDirWritable: false,
			wantExit:           16,
			wantSubstrings:     []string{"Safe-profile migration is supported only on standard Linux systemd hosts; no broader-privilege fallback was applied"},
		},
		{
			name:               "apply-nonwritable-install-dir-without-data-refused-early",
			args:               []string{"--safe-profile-apply"},
			euid:               "0",
			hostname:           "immutable-linux",
			hasDataDir:         false,
			useFindmnt:         true,
			mountOpts:          "rw,relatime",
			installDirWritable: false,
			wantExit:           16,
			wantSubstrings:     []string{"Safe-profile migration is supported only on standard Linux systemd hosts; no broader-privilege fallback was applied"},
		},
		{
			name:               "rollback-truenas-etc-version-refused-early",
			args:               []string{"--safe-profile-rollback"},
			euid:               "0",
			hostname:           "nas01",
			etcVersion:         "TrueNAS-SCALE-25.10.8\n",
			useFindmnt:         true,
			mountOpts:          "rw,relatime",
			installDirWritable: true,
			wantExit:           16,
			wantSubstrings:     []string{"Safe-profile rollback is supported only on standard Linux systemd hosts; no broader-privilege fallback was applied"},
		},
		{
			name:               "least-privilege-immutable-data-refused-before-fallback",
			args:               []string{"--url", "https://pulse.example.invalid:7655", "--token", "0123456789abcdef", "--least-privilege"},
			euid:               "0",
			hostname:           "nas01",
			hasDataDir:         true,
			useFindmnt:         true,
			mountOpts:          "rw,relatime",
			installDirWritable: false,
			wantExit:           16,
			wantSubstrings:     []string{"--least-privilege is supported only on standard Linux systemd hosts"},
		},
		{
			name:               "privileged-helper-immutable-data-refused-before-fallback",
			args:               []string{"--url", "https://pulse.example.invalid:7655", "--token", "0123456789abcdef", "--least-privilege", "--enable-privileged-helper"},
			euid:               "0",
			hostname:           "nas01",
			hasDataDir:         true,
			useFindmnt:         true,
			mountOpts:          "ro,relatime",
			installDirWritable: false,
			wantExit:           16,
			wantSubstrings:     []string{"--least-privilege is supported only on standard Linux systemd hosts"},
		},
		{
			name:               "ordinary-scale-preflight-keeps-truenas-etc-version",
			args:               []string{"--preflight-only", "--url", "https://pulse.example.invalid:7655", "--token", "0123456789abcdef"},
			euid:               "0",
			hostname:           "nas01",
			etcVersion:         "TrueNAS-SCALE-25.10.8\n",
			hasDataDir:         true,
			useFindmnt:         true,
			mountOpts:          "ro,relatime",
			installDirWritable: false,
			wantExit:           0,
			wantSubstrings:     []string{"TrueNAS SCALE detected (immutable root). Using", "Preflight checks passed"},
		},
		{
			name:               "ordinary-scale-preflight-keeps-immutable-data-fallback",
			args:               []string{"--preflight-only", "--url", "https://pulse.example.invalid:7655", "--token", "0123456789abcdef"},
			euid:               "0",
			hostname:           "nas01",
			hasDataDir:         true,
			useFindmnt:         true,
			mountOpts:          "ro,relatime",
			installDirWritable: false,
			wantExit:           0,
			wantSubstrings:     []string{"Immutable filesystem detected (read-only /usr/local/bin). Using", "Preflight checks passed"},
			wantNoWrites:       true,
		},
		{
			name:               "ordinary-linux-preflight-with-data-stays-standard",
			args:               []string{"--preflight-only", "--url", "https://pulse.example.invalid:7655", "--token", "0123456789abcdef"},
			euid:               "1000",
			hostname:           "debian-host",
			hasDataDir:         true,
			useFindmnt:         true,
			mountOpts:          "rw,relatime",
			installDirWritable: false,
			wantExit:           0,
			wantSubstrings:     []string{"Preflight checks passed"},
			forbidSubstrings:   []string{"TrueNAS", "Immutable filesystem detected"},
			wantNoWrites:       true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			etcDir := filepath.Join(root, "etc")
			usrDir := filepath.Join(root, "usr")
			installDir := filepath.Join(usrDir, "local", "bin")
			dataDir := filepath.Join(root, "data")
			stateDir := filepath.Join(root, "var", "lib", "pulse-agent")
			systemdDir := filepath.Join(etcDir, "systemd", "system")
			toolsDir := filepath.Join(root, "tools")
			mustMkdirAll(t, etcDir, installDir, stateDir, systemdDir, toolsDir)
			resolvedUsrDir, err := filepath.EvalSymlinks(usrDir)
			if err != nil {
				t.Fatalf("resolve usrDir symlinks: %v", err)
			}
			if tc.symlinkInstallParent {
				usrLink := filepath.Join(root, "usr-link")
				if err := os.Symlink(usrDir, usrLink); err != nil {
					t.Fatalf("symlink usrLink: %v", err)
				}
				installDir = filepath.Join(usrLink, "local", "bin")
			}
			if tc.hasDataDir {
				mustMkdirAll(t, filepath.Join(dataDir, "pulse-agent"))
			}
			if tc.hasBootstrapScript {
				mustWrite(t, filepath.Join(dataDir, "pulse-agent", "bootstrap-pulse-agent.sh"), "#!/bin/sh\n")
			}
			if tc.etcVersion != "" {
				mustWrite(t, filepath.Join(etcDir, "version"), tc.etcVersion)
			}
			procMountsPath := filepath.Join(root, "proc-mounts")
			if tc.procMounts != "" {
				mustWrite(t, procMountsPath, strings.ReplaceAll(tc.procMounts, "__USR__", resolvedUsrDir))
			} else {
				mustWrite(t, procMountsPath, "/dev/sda1 / ext4 rw,relatime 0 0\n")
			}

			// Minimal isolated PATH with standard binaries plus controlled doubles.
			systemTools := []string{"awk", "basename", "cat", "chmod", "cp", "cut", "date", "df", "dirname", "grep", "head", "id", "ls", "mkdir", "mv", "rm", "sed", "sort", "stat", "tail", "tr", "wc"}
			for _, name := range systemTools {
				if p, lookErr := exec.LookPath(name); lookErr == nil {
					if err := os.Symlink(p, filepath.Join(toolsDir, name)); err != nil {
						t.Fatal(err)
					}
				}
			}
			mustWrite(t, filepath.Join(toolsDir, "uname"), "#!/bin/sh\nif [ \"${1:-}\" = -m ]; then printf 'x86_64\\n'; else printf 'Linux\\n'; fi\n")
			mustWrite(t, filepath.Join(toolsDir, "hostname"), "#!/bin/sh\nprintf '%s\\n' "+strconv.Quote(tc.hostname)+"\n")
			mustWrite(t, filepath.Join(toolsDir, "systemctl"), "#!/bin/sh\nif [ \"$1\" = show ]; then exit 0; fi\nprintf 'systemctl %s\\n' \"$*\" >> "+strconv.Quote(filepath.Join(root, "calls.log"))+"\nexit 0\n")
			mustWrite(t, filepath.Join(toolsDir, "curl"), `#!/bin/sh
printf 'curl %s\n' "$*" >> `+strconv.Quote(filepath.Join(root, "calls.log"))+`
headers=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    -D) headers="$2"; shift 2 ;;
    *) shift ;;
  esac
done
if [ -n "$headers" ]; then
  printf 'HTTP/1.1 200 OK\r\nX-Checksum-Sha256: 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\r\n\r\n' > "$headers"
fi
exit 0
`)
			if tc.useFindmnt {
				mustWrite(t, filepath.Join(toolsDir, "findmnt"), "#!/bin/sh\nprintf '%s\\n' "+strconv.Quote(tc.mountOpts)+"\n")
			}
			realMktemp, err := exec.LookPath("mktemp")
			if err != nil {
				t.Fatal(err)
			}
			writableFlag := "0"
			if tc.installDirWritable {
				writableFlag = "1"
			}
			mustWrite(t, filepath.Join(toolsDir, "mktemp"), `#!/bin/sh
if [ "$#" -ge 1 ]; then
  case "$1" in
    `+installDir+`/.pulse-write-test.*)
      printf 'write-probe %s\n' "$1" >> `+strconv.Quote(filepath.Join(root, "writes.log"))+`
      if [ "`+writableFlag+`" != "1" ]; then
        exit 1
      fi
      ;;
  esac
fi
exec `+strconv.Quote(realMktemp)+` "$@"
`)
			mustWrite(t, filepath.Join(toolsDir, "touch"), "#!/bin/sh\nprintf 'touch %s\\n' \"$*\" >> "+strconv.Quote(filepath.Join(root, "writes.log"))+"\nexit 1\n")

			// Relocate only fixed host paths and EUID check in the disposable copy.
			relocated := baseScript
			replacements := [][2]string{
				{`DEFAULT_INSTALL_DIR="/usr/local/bin"`, `DEFAULT_INSTALL_DIR=` + strconv.Quote(installDir)},
				{`TRUENAS_DEFAULT_STATE_DIR="/data/pulse-agent"`, `TRUENAS_DEFAULT_STATE_DIR=` + strconv.Quote(filepath.Join(dataDir, "pulse-agent"))},
				{`DEFAULT_STATE_DIR="/var/lib/pulse-agent"`, `DEFAULT_STATE_DIR=` + strconv.Quote(stateDir)},
				{`SAFE_PROFILE_COLLECTOR_UNIT="/etc/systemd/system/${AGENT_NAME}.service"`, `SAFE_PROFILE_COLLECTOR_UNIT=` + strconv.Quote(filepath.Join(systemdDir, "pulse-agent.service"))},
				{`ACTION_RUNNER_SERVICE_UNIT="/etc/systemd/system/${ACTION_RUNNER_NAME}.service"`, `ACTION_RUNNER_SERVICE_UNIT=` + strconv.Quote(filepath.Join(systemdDir, "pulse-agent-runner.service"))},
				{`PRIVILEGED_HELPER_SERVICE_UNIT="/etc/systemd/system/${PRIVILEGED_HELPER_NAME}.service"`, `PRIVILEGED_HELPER_SERVICE_UNIT=` + strconv.Quote(filepath.Join(systemdDir, "pulse-agent-helper.service"))},
				{`PRIVILEGED_HELPER_SOCKET_UNIT="/etc/systemd/system/${PRIVILEGED_HELPER_NAME}.socket"`, `PRIVILEGED_HELPER_SOCKET_UNIT=` + strconv.Quote(filepath.Join(systemdDir, "pulse-agent-helper.socket"))},
				{`/etc/truenas-version`, filepath.Join(etcDir, "truenas-version")},
				{`/etc/version`, filepath.Join(etcDir, "version")},
				{`/data/ix-applications`, filepath.Join(dataDir, "ix-applications")},
				{`/etc/ix-apps.d`, filepath.Join(etcDir, "ix-apps.d")},
				{`/etc/ix.rc.d`, filepath.Join(etcDir, "ix.rc.d")},
				{`/data/pulse-agent/bootstrap-pulse-agent.sh`, filepath.Join(dataDir, "pulse-agent", "bootstrap-pulse-agent.sh")},
				{`[[ -d /data ]]`, `[[ -d ` + strconv.Quote(dataDir) + ` ]]`},
				{`/usr/syno`, filepath.Join(usrDir, "syno")},
				{`/etc/unraid-version`, filepath.Join(etcDir, "unraid-version")},
				{`/boot/config/plugins`, filepath.Join(root, "boot", "config", "plugins")},
				{`/sbin/getcfg`, filepath.Join(root, "sbin", "getcfg")},
				{`/etc/config/qpkg.conf`, filepath.Join(etcDir, "config", "qpkg.conf")},
				{`/proc/mounts`, procMountsPath},
				{`if [[ $EUID -ne 0 && "$PREFLIGHT_ONLY" != "true" ]]; then`, `if [[ ${TEST_EUID:-$EUID} -ne 0 && "$PREFLIGHT_ONLY" != "true" ]]; then`},
				{`if [[ $EUID -eq 0 && "$PREFLIGHT_ONLY" != "true" ]]; then`, `if [[ ${TEST_EUID:-$EUID} -eq 0 && "$PREFLIGHT_ONLY" != "true" ]]; then`},
			}
			for _, pair := range replacements {
				if !strings.Contains(relocated, pair[0]) {
					t.Fatalf("expected pattern %q in scripts/install.sh", pair[0])
				}
				relocated = strings.ReplaceAll(relocated, pair[0], pair[1])
			}
			scriptPath := filepath.Join(root, "install.sh")
			mustWrite(t, scriptPath, relocated)

			cmd := exec.Command("bash", append([]string{scriptPath}, tc.args...)...)
			cmd.Env = []string{
				"PATH=" + toolsDir,
				"HOME=" + root,
				"TMPDIR=" + root,
				"LC_ALL=C",
				"TEST_EUID=" + tc.euid,
			}
			out, runErr := cmd.CombinedOutput()
			gotExit := 0
			if runErr != nil {
				exitErr, ok := runErr.(*exec.ExitError)
				if !ok {
					t.Fatalf("exec failed: %v\n%s", runErr, out)
				}
				gotExit = exitErr.ExitCode()
			}
			if gotExit != tc.wantExit {
				t.Fatalf("exit=%d want=%d\noutput:\n%s", gotExit, tc.wantExit, out)
			}
			for _, sub := range tc.wantSubstrings {
				if !strings.Contains(string(out), sub) {
					t.Fatalf("output missing %q:\n%s", sub, out)
				}
			}
			for _, bad := range tc.forbidSubstrings {
				if strings.Contains(string(out), bad) {
					t.Fatalf("output unexpectedly contained %q:\n%s", bad, out)
				}
			}
			if tc.wantNoWrites {
				if writes, readErr := os.ReadFile(filepath.Join(root, "writes.log")); readErr == nil && len(writes) > 0 {
					t.Fatalf("read-only inspect triggered write probes:\n%s", writes)
				}
			}
			// Every refused safe-profile/least-privilege invocation must stop before network or service mutations.
			if tc.wantExit == 16 {
				if calls, readErr := os.ReadFile(filepath.Join(root, "calls.log")); readErr == nil && len(calls) > 0 {
					t.Fatalf("early refusal still called curl/systemctl:\n%s", calls)
				}
			}
		})
	}
}
