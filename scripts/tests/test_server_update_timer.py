#!/usr/bin/env python3
"""Actual installer timer discovery and refresh, confined to temporary files.

The server/install producers and systemd manager operations are doubles. The
optional real systemctl inventory uses --root, never the host's unit manager.
"""

import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import time
import unittest
from unittest.mock import Mock, patch


ROOT = Path(__file__).resolve().parents[2]
INSTALLER = Path(os.environ.get("PULSE_INSTALLER_UNDER_TEST", ROOT / "install.sh"))
REAL_SYSTEMCTL = shutil.which("systemctl")

SYSTEMCTL = r'''#!/usr/bin/env bash
set -eu
printf '%s\n' "$*" >> "$FIXTURE/calls"
case "$1" in
    list-unit-files)
        # The one-unit read discovers the timer; the two-unit read admits
        # replacement only after checking the effective masks of both units.
        if [[ "$#" == 7 ]]; then
            if [[ "$GUARD_INVENTORY" == real ]]; then
                exec "$REAL_SYSTEMCTL" --root="$FIXTURE/root" "$@"
            fi
            if [[ "$GUARD_INVENTORY" == hang ]]; then exec sleep 30; fi
            printf '%s' "$GUARD_ROWS"
            printf '%s' "${GUARD_ERR:-}" >&2
            exit "$GUARD_EXIT"
        fi
        if [[ "$INVENTORY" == real ]]; then
            exec "$REAL_SYSTEMCTL" --root="$FIXTURE/root" "$@"
        fi
        if [[ "$INVENTORY" == hang ]]; then exec sleep 30; fi
        printf '%s' "$ROWS"
        exit "$QUERY_EXIT"
        ;;
    daemon-reload) exit 0 ;;
    *) echo "Unexpected manager operation: $*" >&2; exit 97 ;;
esac
'''

HARNESS = r'''
source "$INSTALLER"
IN_CONTAINER=true
IN_DOCKER=false
CURRENT_VERSION=v6.5.0
print_header() { :; }
print_info() { echo "$*"; }
print_warn() { echo "$*"; }
print_success() { echo "$*"; }
print_error() { echo "$*" >&2; }
check_root() { :; }
detect_os() { :; }
check_docker_environment() { :; }
check_existing_installation() { [[ "$FLOW" != fresh ]]; }
detect_service_name() { echo "$SERVICE_NAME"; }
run_upgrade_readiness_preflight() { :; }
backup_existing() { :; }
create_user() { :; }
install_dependencies() { :; }
setup_directories() { :; }
download_pulse() { :; }
build_from_source() { :; }
setup_update_command() { :; }
ensure_systemd_service_installed() { :; }
install_systemd_service() { :; }
current_frontend_port() { echo 7655; }
start_pulse() { :; }
create_marker_file() { :; }
print_completion() { :; }
# Stands in for the signed download, the only source of the helper.
download_auto_update_script() { cat "$FIXTURE/download" > "$AUTO_UPDATE_DEST"; }
resolve_latest_release_tag_for_channel() {
    if [[ "$1" == stable ]]; then echo v6.6.0; else echo v6.7.0-rc.1; fi
}
safe_read() {
    printf '%s\n' "$1" >> "$FIXTURE/prompts"
    if [[ "$2" == enable_updates ]]; then
        printf -v "$2" '%s' n
    elif [[ "$FLOW" == reinstall ]]; then
        printf -v "$2" '%s' 3
    else
        printf -v "$2" '%s' 1
    fi
}
case "$FLOW" in
    query)
        if update_timer_exists; then echo PRESENT; else echo ABSENT; fi
        exit 0 ;;
    unavailable)
        command() {
            [[ "$*" != '-v systemctl' ]] || return 1
            builtin command "$@"
        }
        if update_timer_exists; then echo PRESENT; else echo ABSENT; fi
        exit 0 ;;
    refresh-unavailable)
        command() {
            [[ "$*" != '-v systemctl' ]] || return 1
            builtin command "$@"
        }
        refresh_auto_updates
        exit 0 ;;
    refresh) refresh_auto_updates; exit 0 ;;
    setup) ENABLE_AUTO_UPDATES=true; setup_auto_updates; exit 0 ;;
    repair-entry) exec bash "$INSTALLER" --repair-auto-update-units ;;
    assets)
        result=0
        install_auto_update_assets || result=$?
        exit "$result" ;;
    version) FORCE_VERSION=v6.6.0 ;;
    source) BUILD_FROM_SOURCE=true ;;
    update|reinstall|fresh) : ;;
    *) exit 98 ;;
esac
main
'''


class FixtureProcessState:
    """Read only this fixture's PID; missing procfs is not process exit."""

    def __init__(self, pid, *, use_proc=True):
        self.pid = pid
        self.proc = Path(f"/proc/{pid}/stat") if use_proc and Path("/proc/self/stat").is_file() else None

    def read_text(self):
        if self.proc is not None:
            return self.proc.read_text()
        # This bounds the observation command, not installer completion. Native
        # process startup can exceed 100 ms on a busy CI host; an unknown read
        # must still fail rather than count as termination.
        result = subprocess.run(["ps", "-p", str(self.pid), "-o", "stat="],
                                capture_output=True, text=True, timeout=2)
        state = result.stdout.strip()
        if result.returncode == 1 and not state and not result.stderr:
            raise FileNotFoundError("owned fixture PID is absent")
        if result.returncode != 0 or result.stderr or not state or not state.isascii() or \
                not state[0].isupper() or any(char.isspace() for char in state):
            raise ValueError("owned fixture process state is unavailable")
        # Keep the same state-parser interface as Linux procfs. BSD ps includes
        # flags after the state (for example S+); only Z establishes termination.
        return f"{self.pid} (fixture) {state[0]}"


def wait_for_fixture_exit(process, timeout=1):
    """Observe termination, not just delivery of timeout's process-group kill.

    With --kill-after, GNU timeout can itself die before the manager double
    has been scheduled to finish exiting. Never accept a still-live double;
    bound the observation separately, inside the completion test's total limit.
    """
    deadline = time.monotonic() + timeout
    while True:
        try:
            # A single read also handles disappearance during observation;
            # exists() followed by read_text() would introduce another race.
            state = process.read_text().rsplit(") ", 1)[1][0]
        except (FileNotFoundError, ProcessLookupError):
            # Linux answers ESRCH when the process is reaped after its stat file
            # was opened, and ENOENT when it was gone before.
            return True
        if state == "Z":
            return True
        if time.monotonic() >= deadline:
            return False
        time.sleep(0.01)


class FixtureExitObservationTest(unittest.TestCase):
    def test_absent_or_zombie_process_needs_no_wait(self):
        for state in (FileNotFoundError(), "123 (fixture) Z 1"):
            with self.subTest(state=state), patch("time.sleep") as sleep:
                process = Mock()
                process.read_text.side_effect = [state]
                self.assertTrue(wait_for_fixture_exit(process))
                sleep.assert_not_called()

    def test_delayed_exit_is_observed_before_acceptance(self):
        for final in (FileNotFoundError(), ProcessLookupError(), "123 (fixture) Z 1"):
            with self.subTest(final=final), patch("time.monotonic", side_effect=[0, 0.01]), \
                    patch("time.sleep") as sleep:
                process = Mock()
                process.read_text.side_effect = ["123 (fixture) R 1", final]
                self.assertTrue(wait_for_fixture_exit(process))
                self.assertEqual(process.read_text.call_count, 2)
                sleep.assert_called_once_with(0.01)

    def test_live_process_at_deadline_is_rejected(self):
        with patch("time.monotonic", side_effect=[0, 0.5, 1]), patch("time.sleep") as sleep:
            process = Mock()
            process.read_text.return_value = "123 (fixture) S 1"
            self.assertFalse(wait_for_fixture_exit(process))
            self.assertEqual(process.read_text.call_count, 2)
            sleep.assert_called_once_with(0.01)

    def test_unreadable_or_malformed_state_is_not_termination(self):
        for state, error in ((PermissionError(), PermissionError), ("malformed", IndexError)):
            with self.subTest(state=state):
                process = Mock()
                process.read_text.side_effect = [state]
                with self.assertRaises(error):
                    wait_for_fixture_exit(process)

    def test_observer_does_not_stop_a_live_owned_process(self):
        with subprocess.Popen(["sleep", "30"]) as process:
            try:
                self.assertFalse(wait_for_fixture_exit(FixtureProcessState(process.pid), timeout=0.02))
                self.assertIsNone(process.poll())
            finally:
                process.kill()
                process.wait(timeout=2)

    def test_native_ps_observes_live_and_reaped_owned_process_without_procfs(self):
        with subprocess.Popen(["sleep", "30"]) as process:
            observer = FixtureProcessState(process.pid, use_proc=False)
            try:
                self.assertFalse(wait_for_fixture_exit(observer, timeout=0.02))
                self.assertIsNone(process.poll())
            finally:
                process.kill()
                process.wait(timeout=2)
            self.assertTrue(wait_for_fixture_exit(observer))

    def test_slow_native_ps_still_observes_a_live_owned_process(self):
        native_run = subprocess.run

        def delayed_ps(argv, **kwargs):
            # Model scheduling/command startup beyond the former 100 ms bound,
            # then read the actual PID. Keep the real subprocess timeout active.
            return native_run(["sh", "-c", 'sleep 0.15; exec "$@"', "delayed-ps", *argv],
                              **kwargs)

        with subprocess.Popen(["sleep", "30"]) as process:
            try:
                with patch("subprocess.run", side_effect=delayed_ps):
                    self.assertFalse(wait_for_fixture_exit(
                        FixtureProcessState(process.pid, use_proc=False), timeout=0))
                self.assertIsNone(process.poll())
            finally:
                process.kill()
                process.wait(timeout=2)

    def test_native_ps_states_preserve_live_and_zombie_distinctions(self):
        for state, exited in (("S+\n", False), ("R\n", False), ("Z+\n", True)):
            with self.subTest(state=state), patch("subprocess.run") as run:
                run.return_value = subprocess.CompletedProcess([], 0, state, "")
                observer = FixtureProcessState(123, use_proc=False)
                self.assertEqual(wait_for_fixture_exit(observer, timeout=0), exited)
                run.assert_called_once_with(["ps", "-p", "123", "-o", "stat="],
                                            capture_output=True, text=True, timeout=2)

    def test_native_ps_absence_requires_both_empty_output_and_the_absent_exit(self):
        with patch("subprocess.run", return_value=subprocess.CompletedProcess([], 1, "", "")):
            self.assertTrue(wait_for_fixture_exit(FixtureProcessState(123, use_proc=False)))

    def test_native_ps_unknown_read_never_establishes_termination(self):
        for status, stdout, stderr in ((0, "", ""), (0, "Z\nS\n", ""),
                                        (0, "Z", "permission error"), (1, "Z", ""),
                                        (2, "", ""), (0, "z", ""), (0, "ℤ", "")):
            with self.subTest(status=status, stdout=stdout, stderr=stderr), patch("subprocess.run") as run:
                run.return_value = subprocess.CompletedProcess([], status, stdout, stderr)
                with self.assertRaises(ValueError):
                    wait_for_fixture_exit(FixtureProcessState(123, use_proc=False))
        for error in (PermissionError(), subprocess.TimeoutExpired("ps", 0.1)):
            with self.subTest(error=type(error).__name__), patch("subprocess.run", side_effect=error):
                with self.assertRaises(type(error)):
                    wait_for_fixture_exit(FixtureProcessState(123, use_proc=False))


class ServerUpdateTimerTest(unittest.TestCase):
    def exercise(self, *, flow="query", state="enabled", service="pulse",
                 rows=None, query_exit=0, inventory="double", mask="",
                 config_enabled=True, mask_location="configured", guard_rows=None,
                 guard_exit=0, guard_inventory=None, guard_err=""):
        with tempfile.TemporaryDirectory() as temporary:
            fixture = Path(temporary)
            config = fixture / "config"
            install = fixture / "install"
            units = fixture / "root/etc/systemd/system"
            tools = fixture / "tools"
            for directory in (config, install / "scripts", units, tools):
                directory.mkdir(parents=True)
            helper = tools / "auto-update"
            helper.write_text("#!/bin/bash\necho stale-helper\n")
            (fixture / "download").write_text("#!/bin/bash\necho current-helper\n")
            # The service account owns this folder, so its copy is never used.
            (install / "scripts/pulse-auto-update.sh").write_text(
                "#!/bin/bash\necho planted-helper\n")
            settings = json.dumps({"autoUpdateEnabled": config_enabled, "updateChannel": "stable"})
            (config / "system.json").write_text(settings)
            timer_name = f"{service}-update.timer"
            service_name = f"{service}-update.service"
            timer = units / timer_name
            updater = units / service_name
            installed_units = units
            if mask and mask_location != "configured":
                installed_units = fixture / "root/usr/lib/systemd/system"
                installed_units.mkdir(parents=True)
                if mask_location == "persistent-other":
                    # Caller-selected destinations are not the directories in
                    # systemd's effective search path. Neither is the mask.
                    destination = fixture / "root/opt/selected-units"
                    destination.mkdir(parents=True)
                    timer = destination / timer_name
                    updater = destination / service_name
            (installed_units / timer_name).write_text(
                "[Timer]\nOnCalendar=daily\n[Install]\nWantedBy=timers.target\n")
            (installed_units / service_name).write_text("[Service]\nExecStart=/bin/true\n")
            if state == "enabled":
                wants = units / "timers.target.wants"
                wants.mkdir()
                (wants / timer_name).symlink_to(
                    "/" + str((installed_units / timer_name).relative_to(fixture / "root")))
            masked = None
            if mask:
                mask_name = timer_name if mask == "timer" else service_name
                if mask_location == "configured":
                    masked = timer if mask == "timer" else updater
                else:
                    mask_dir = (fixture / "root/run/systemd/system"
                                if mask_location == "runtime" else units)
                    mask_dir.mkdir(parents=True, exist_ok=True)
                    masked = mask_dir / mask_name
            if masked:
                if masked.exists() or masked.is_symlink():
                    masked.unlink()
                masked.symlink_to("/dev/null")
            systemctl = tools / "systemctl"
            systemctl.write_text(SYSTEMCTL)
            systemctl.chmod(0o755)
            if rows is None:
                rows = f"{timer_name} {state} enabled\n"
            if guard_rows is None:
                timer_state = "masked" if mask == "timer" else state
                service_state = "masked" if mask == "service" else "disabled"
                guard_rows = f"{timer_name} {timer_state} enabled\n{service_name} {service_state} enabled\n"
            env = {**os.environ, "INSTALLER": str(INSTALLER), "FIXTURE": str(fixture),
                   "FLOW": flow, "ROWS": rows, "QUERY_EXIT": str(query_exit),
                   "GUARD_ROWS": guard_rows, "GUARD_EXIT": str(guard_exit), "GUARD_ERR": guard_err,
                   "GUARD_INVENTORY": guard_inventory or inventory,
                   "INVENTORY": inventory, "REAL_SYSTEMCTL": REAL_SYSTEMCTL or "",
                   "PATH": f"{tools}:{os.environ['PATH']}", "PULSE_SERVICE_NAME": service,
                   "PULSE_INSTALL_DIR": str(install), "PULSE_CONFIG_DIR": str(config),
                   "PULSE_UPDATE_SERVICE_PATH": str(updater), "PULSE_UPDATE_TIMER_PATH": str(timer),
                   "PULSE_AUTO_UPDATE_DEST": str(helper)}

            def assets():
                result = {}
                for path in sorted(fixture.rglob("*")):
                    if path.name in ("calls", "prompts"):
                        continue
                    mode = path.lstat().st_mode
                    if path.is_symlink():
                        value = {"mode": mode, "link": os.readlink(path)}
                    elif path.is_file():
                        value = {"mode": mode, "sha256": hashlib.sha256(path.read_bytes()).hexdigest()}
                    else:
                        value = {"mode": mode}
                    result[str(path.relative_to(fixture))] = value
                return result

            def effective_states():
                if inventory != "real":
                    return None
                observed = subprocess.run(
                    [REAL_SYSTEMCTL, f"--root={fixture / 'root'}", "list-unit-files",
                     "--no-legend", "--no-pager", "--full", "--", timer_name, service_name],
                    capture_output=True, text=True, timeout=5)
                self.assertEqual(observed.returncode, 0, observed.stdout + observed.stderr)
                return dict(row.split()[:2] for row in observed.stdout.splitlines())

            before_assets = assets()
            before_states = effective_states()
            result = subprocess.run(["bash", "-c", HARNESS], env=env,
                                    capture_output=True, text=True, timeout=12)
            def lines(name):
                path = fixture / name
                return path.read_text().splitlines() if path.exists() else []
            evidence = {"result": result, "helper": helper.read_text(),
                    "settings": (config / "system.json").read_text(), "original_settings": settings,
                    "calls": lines("calls"), "prompts": lines("prompts"),
                    "before_assets": before_assets, "after_assets": assets(),
                    "before_states": before_states, "after_states": effective_states(),
                    "timer_masked": timer.is_symlink() and os.readlink(timer) == "/dev/null",
                    "service_masked": updater.is_symlink() and os.readlink(updater) == "/dev/null",
                    "timer_enabled": (units / "timers.target.wants" / timer_name).is_symlink()}
            if os.environ.get("PULSE_TIMER_TRACE") == "1":
                def digest(value):
                    return hashlib.sha256(json.dumps(value, sort_keys=True).encode()).hexdigest()
                print(json.dumps({"flow": flow, "state": state, "service": service,
                                  "mask": mask, "mask_location": mask_location, "inventory": inventory,
                                  "guard_inventory": guard_inventory or inventory, "guard_exit": guard_exit,
                                  "exit": result.returncode, "calls": evidence["calls"],
                                  "before_states": before_states, "after_states": evidence["after_states"],
                                  "before_assets_sha256": digest(before_assets),
                                  "after_assets_sha256": digest(evidence["after_assets"])}, indent=2))
            return evidence

    def assert_discovery(self, evidence, present):
        r = evidence["result"]
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertEqual(r.stdout.strip(), "PRESENT" if present else "ABSENT")

    def assert_refreshed(self, evidence, enabled):
        r = evidence["result"]
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertIn("current-helper", evidence["helper"])
        self.assertNotIn("stale-helper", evidence["helper"])
        self.assertNotIn("planted-helper", evidence["helper"])
        self.assertEqual(evidence["settings"], evidence["original_settings"])
        self.assertEqual(evidence["timer_enabled"], enabled)
        mutations = [call for call in evidence["calls"] if not call.startswith("list-unit-files")]
        self.assertEqual(mutations, ["daemon-reload"])

    def assert_preserved(self, evidence, *, status=0):
        r = evidence["result"]
        self.assertEqual(r.returncode, status, r.stdout + r.stderr)
        self.assertIn("stale-helper", evidence["helper"])
        self.assertEqual(evidence["before_assets"], evidence["after_assets"])
        self.assertEqual(evidence["before_states"], evidence["after_states"])
        self.assertFalse(any(not call.startswith("list-unit-files") for call in evidence["calls"]))

    def test_discovers_full_systemctl_rows_regardless_of_enablement(self):
        for state in ("enabled", "enabled-runtime", "disabled", "static", "indirect",
                      "linked", "linked-runtime", "masked", "masked-runtime"):
            with self.subTest(state=state):
                self.assert_discovery(self.exercise(state=state), True)

    def test_exact_unit_field_rejects_prefixes_and_regex_impostors(self):
        for rows in ("", "pulse-update.timer-other enabled enabled\n",
                     "pulse-updateXtimer enabled enabled\n", "other-update.timer enabled enabled\n"):
            with self.subTest(rows=rows):
                self.assert_discovery(self.exercise(rows=rows), False)
        self.assert_discovery(self.exercise(rows="other.timer enabled enabled\n"
                                             "\tpulse-update.timer\tdisabled\tenabled\n"), True)

    def test_query_is_bounded_and_scoped_to_full_exact_instance_name(self):
        service = "pulse-" + "department-" * 12
        e = self.exercise(service=service)
        self.assert_discovery(e, True)
        self.assertEqual(e["calls"], [f"list-unit-files --no-legend --no-pager --full -- {service}-update.timer"])

    def test_failed_query_never_accepts_its_stdout(self):
        self.assert_discovery(self.exercise(query_exit=1), False)

    def test_missing_systemctl_never_runs_a_query(self):
        e = self.exercise(flow="unavailable")
        self.assert_discovery(e, False)
        self.assertEqual(e["calls"], [])

    def test_hung_inventory_times_out_without_manager_mutation(self):
        e = self.exercise(inventory="hang")
        self.assert_discovery(e, False)
        self.assertEqual(len(e["calls"]), 1)

    def test_all_install_flows_reach_real_refresh_without_changing_consent(self):
        for flow in ("version", "source", "update", "reinstall", "fresh"):
            for state, enabled in (("enabled", True), ("disabled", False)):
                with self.subTest(flow=flow, state=state):
                    e = self.exercise(flow=flow, state=state, config_enabled=enabled)
                    self.assert_refreshed(e, enabled)
                    self.assertNotIn("Automatic updates are not configured.", e["result"].stdout)
                    if enabled:
                        self.assertFalse(any("Enable auto-updates?" in p for p in e["prompts"]))

    def test_missing_or_failed_inventory_does_not_refresh_or_enable(self):
        for rows, code in (("", 0), ("pulse-update.timer enabled enabled\n", 1)):
            e = self.exercise(flow="version", rows=rows, query_exit=code)
            self.assertEqual(e["result"].returncode, 0)
            self.assertIn("stale-helper", e["helper"])
            self.assertEqual(e["settings"], e["original_settings"])
            self.assertFalse(any(call == "daemon-reload" for call in e["calls"]))

    def test_timer_and_updater_masks_are_not_replaced_during_refresh(self):
        for mask in ("timer", "service"):
            with self.subTest(mask=mask):
                e = self.exercise(flow="version", mask=mask)
                self.assert_preserved(e)
                self.assertTrue(e[f"{mask}_masked"])
                self.assertIn("stale-helper", e["helper"])
                self.assertIn("masked", e["result"].stdout)
                self.assertEqual(e["settings"], e["original_settings"])
                self.assertFalse(any(call == "daemon-reload" for call in e["calls"]))

    @unittest.skipUnless(REAL_SYSTEMCTL, "systemctl filesystem inventory is unavailable")
    def test_all_consumers_preserve_effective_masks_outside_destinations(self):
        for flow in ("version", "source", "update", "reinstall", "fresh"):
            for location, expected in (("runtime", "masked-runtime"), ("persistent-other", "masked")):
                for mask in ("timer", "service"):
                    with self.subTest(flow=flow, location=location, mask=mask):
                        e = self.exercise(flow=flow, state="disabled", mask=mask,
                                          mask_location=location, inventory="real", config_enabled=False)
                        self.assertEqual(e["before_states"][f"pulse-update.{mask}"], expected)
                        self.assert_preserved(e)
                        self.assertIn(expected, e["result"].stdout)

    @unittest.skipUnless(REAL_SYSTEMCTL, "systemctl filesystem inventory is unavailable")
    def test_asset_repair_and_explicit_setup_cannot_replace_effectively_masked_units(self):
        for flow in ("assets", "setup", "repair-entry"):
            for mask in ("timer", "service"):
                with self.subTest(flow=flow, mask=mask):
                    e = self.exercise(flow=flow, state="disabled", mask=mask,
                                      mask_location="runtime", inventory="real", config_enabled=False)
                    self.assert_preserved(e, status=1 if flow in ("assets", "repair-entry") else 0)
                    self.assertIn("masked-runtime", e["result"].stdout)

    def test_failed_unknown_and_duplicate_effective_inventory_cannot_admit_writes(self):
        failure = "Failed to get unit file list: No such file or directory\n"
        for rows, code, err in (("pulse-update.timer disabled enabled\n", 1, ""),
                                ("pulse-update.timer not-understood enabled\n", 0, ""),
                                ("pulse-update.timer\n", 0, ""),
                                ("pulse-updateXtimer disabled enabled\n", 0, ""),
                                ("pulse-update.timer disabled enabled\npulse-update.timer disabled enabled\n", 0, ""),
                                ("", 1, failure)):
            with self.subTest(rows=rows, code=code, err=err):
                self.assert_preserved(self.exercise(flow="version", guard_rows=rows, guard_exit=code,
                                                    guard_err=err))

    def test_effective_inventory_is_bounded_and_missing_systemctl_preserves_assets(self):
        self.assert_preserved(self.exercise(flow="version", guard_inventory="hang"))
        e = self.exercise(flow="refresh-unavailable")
        self.assert_preserved(e)
        self.assertEqual(e["calls"], [])

    def test_successful_absent_or_unmasked_inventory_keeps_asset_repair_working(self):
        # systemd exits 1 and prints nothing when neither unit file exists: absence, not failure.
        for rows, code in (("", 0), ("", 1),
                           ("pulse-update.timer disabled enabled\npulse-update.service disabled enabled\n", 0)):
            with self.subTest(rows=rows, code=code):
                self.assert_refreshed(self.exercise(flow="assets", state="disabled", guard_rows=rows,
                                                    guard_exit=code), False)

    def test_effective_inventory_names_are_exact_full_custom_instance_names(self):
        service = "pulse-" + "department-" * 12
        e = self.exercise(flow="version", state="disabled", service=service)
        self.assert_refreshed(e, False)
        timer_inventory = f"list-unit-files --no-legend --no-pager --full -- {service}-update.timer"
        asset_inventory = f"{timer_inventory} {service}-update.service"
        # Discover the timer first, then check both units before staging and
        # again before publishing. Every read must keep the complete names.
        self.assertEqual(e["calls"], [timer_inventory, timer_inventory,
                                     asset_inventory, asset_inventory, "daemon-reload"])

    @unittest.skipUnless(REAL_SYSTEMCTL, "systemctl filesystem inventory is unavailable")
    def test_real_systemctl_inventory_and_complete_flow_use_only_fixture_root(self):
        for state, enabled in (("enabled", True), ("disabled", False)):
            with self.subTest(state=state):
                self.assert_discovery(self.exercise(inventory="real", state=state), True)
                self.assert_refreshed(self.exercise(flow="version", inventory="real", state=state), enabled)


class ServerUpdateCompletionTest(unittest.TestCase):
    """Exercise the real completion consumer without a live systemd manager."""

    def exercise(self, *, setting="enabled", active="active", load="loaded",
                 properties=None, status=0, mode="normal", service="pulse"):
        with tempfile.TemporaryDirectory() as temporary:
            fixture = Path(temporary)
            tools = fixture / "tools"
            tools.mkdir()
            # Saved configuration/identity and installed assets must be read-only
            # even when timer inspection fails. The marker is not a real token.
            settings = fixture / "system.json"
            settings.write_text('{"autoUpdateEnabled":false,"fixtureIdentity":"keep"}')
            settings.chmod(0o600)
            unit = fixture / "timer.unit"
            unit.write_text("[Timer]\nOnCalendar=daily\n")
            before = [(p.read_bytes(), p.stat().st_mode) for p in (settings, unit)]
            systemctl = tools / "systemctl"
            systemctl.write_text(r'''#!/usr/bin/env bash
set -eu
printf '%s\n' "$*" >> "$FIXTURE/calls"
if [[ "$MODE" == hang ]]; then
    exec python3 -c 'import os, signal, time; from pathlib import Path; Path(os.environ["FIXTURE"], "pid").write_text(str(os.getpid())); signal.signal(signal.SIGTERM, signal.SIG_IGN); time.sleep(30)'
fi
# Keep the previous two-read producer executable for before/after controls.
case "$1" in
    list-unit-files) printf '%s enabled enabled\n' "$PULSE_SERVICE_NAME-update.timer"; exit 0 ;;
    is-enabled)
        [[ "$QUERY_EXIT" == 0 ]] || exit "$QUERY_EXIT"
        [[ "$BOOT_SETTING" == enabled || "$BOOT_SETTING" == enabled-runtime ]]
        exit $? ;;
    show) printf '%s' "$PROPERTIES"; echo private-fixture-diagnostic >&2; exit "$QUERY_EXIT" ;;
    *) echo UNEXPECTED_MANAGER_MUTATION; exit 97 ;;
esac
''')
            systemctl.chmod(0o700)
            if properties is None:
                properties = f"LoadState={load}\nUnitFileState={setting}\nActiveState={active}\n"
            env = {**os.environ, "PATH": f"{tools}:{os.environ['PATH']}",
                   "INSTALLER": str(INSTALLER), "FIXTURE": str(fixture),
                   "PULSE_SERVICE_NAME": service, "PULSE_CONFIG_DIR": str(fixture),
                   "PULSE_INSTALL_DIR": str(fixture), "QUERY_EXIT": str(status),
                   "PROPERTIES": properties, "BOOT_SETTING": setting, "MODE": mode}
            script = r'''
source "$INSTALLER"
RED= GREEN= YELLOW= BLUE= NC=
hostname() { echo 192.0.2.10; }
current_frontend_port() { echo 7655; }
build_printed_management_command() { echo "fixture-management $1"; }
if [[ "$MODE" == unavailable ]]; then
    command() {
        [[ "$*" != '-v systemctl' ]] || return 1
        builtin command "$@"
    }
fi
print_completion
echo COMPLETION_RETURNED
'''
            start = time.monotonic()
            result = subprocess.run(["bash", "-c", script], env=env,
                                    capture_output=True, text=True, timeout=12)
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            self.assertIn("COMPLETION_RETURNED", result.stdout)
            self.assertNotIn("private-fixture", result.stdout + result.stderr)
            self.assertNotIn("UNEXPECTED_MANAGER_MUTATION", result.stdout + result.stderr)
            self.assertEqual(before, [(p.read_bytes(), p.stat().st_mode) for p in (settings, unit)])
            calls = (fixture / "calls").read_text().splitlines() if (fixture / "calls").exists() else []
            pid = fixture / "pid"
            if pid.exists():
                # This is only our confined manager double, never a live unit.
                process = FixtureProcessState(int(pid.read_text()))
                self.assertTrue(wait_for_fixture_exit(process),
                                "timer-query double is still running after the deadline")
            return result.stdout, calls, time.monotonic() - start

    def test_completion_separates_boot_setting_from_timer_activity(self):
        for setting in ("enabled", "enabled-runtime", "disabled", "static", "indirect",
                        "linked", "linked-runtime", "alias", "generated", "transient",
                        "masked", "masked-runtime"):
            for active in ("active", "inactive", "failed", "activating", "deactivating"):
                with self.subTest(setting=setting, active=active):
                    out, _, _ = self.exercise(setting=setting, active=active,
                                              load="masked" if setting.startswith("masked") else "loaded")
                    self.assertIn(f"Boot setting: {setting}\n", out)
                    self.assertIn(f"Timer state:  {active}\n", out)
                    self.assertEqual("Schedule:" in out, setting == "enabled" and active == "active")
                    self.assertEqual("Disable:" in out, setting == "enabled" and active == "active")
                    self.assertEqual("Enable:" in out, setting == "disabled" and active == "inactive")
                    self.assertIn("Check:      systemctl status pulse-update.timer", out)

    def test_failed_or_malformed_timer_read_remains_unknown(self):
        valid = "LoadState=loaded\nUnitFileState=enabled\nActiveState=active\n"
        cases = [(valid, status) for status in (1, 4, 124, 137, 143)] + [
            (value, 0) for value in ("", "LoadState=loaded\n", valid + "LoadState=loaded\n",
                                    valid + "UnitFileState=enabled\n", valid + "ActiveState=active\n",
                                    valid + "Foreign=private-fixture-value\n",
                                    valid.replace("loaded", "error"),
                                    valid.replace("enabled", "private-fixture-value"),
                                    valid.replace("active", "unknown"),
                                    valid.replace("LoadState=loaded", "LoadState"),
                                    valid.replace("loaded", "not-found"))]
        for properties, status in cases:
            with self.subTest(properties=properties, status=status):
                out, _, _ = self.exercise(properties=properties, status=status)
                self.assertIn("Unknown (could not read timer state)", out)
                for misleading in ("Boot setting:", "Timer state:", "Schedule:", "Enable:", "Disable:"):
                    self.assertNotIn(misleading, out)
                self.assertIn("Check:      systemctl status pulse-update.timer", out)

    def test_confirmed_absent_timer_omits_section(self):
        out, calls, _ = self.exercise(load="not-found", setting="", active="inactive")
        self.assertNotIn("Auto-update timer:", out)
        self.assertEqual(len(calls), 1)

    def test_missing_manager_remains_visible_without_an_attempt(self):
        out, calls, _ = self.exercise(mode="unavailable")
        self.assertIn("Unknown (could not read timer state)", out)
        self.assertEqual(calls, [])
        self.assertNotIn("Enable:", out)

    def test_completion_uses_one_read_of_the_exact_custom_timer(self):
        service = "pulse-" + "department-" * 12
        out, calls, _ = self.exercise(service=service)
        self.assertEqual(calls, ["show --no-pager --all --property=LoadState --property=UnitFileState "
                                 f"--property=ActiveState -- {service}-update.timer"])
        self.assertIn(f"Check:      systemctl status {service}-update.timer", out)

    def test_hung_manager_cannot_hold_completion_open(self):
        out, calls, elapsed = self.exercise(mode="hang")
        self.assertIn("Unknown (could not read timer state)", out)
        self.assertNotIn("Enable:", out)
        self.assertEqual(len(calls), 1)
        self.assertLess(elapsed, 10, "the five-second read plus kill grace was not bounded")


def load_tests(loader, tests, pattern):
    group = os.environ.get("PULSE_INSTALLTEST_TIMER_GROUP")
    if group is None:
        return tests
    if group not in ("completion", "inventory"):
        raise ValueError(f"unknown installer timer fixture group: {group}")
    # Keep the CLI's full discovery for direct runs. Under Go, partition that
    # same inventory: new controls stay covered without a second method list.
    selected = unittest.TestSuite(
        test for suite in tests for test in suite
        if isinstance(test, ServerUpdateCompletionTest) == (group == "completion")
    )
    if not selected.countTestCases():
        raise ValueError(f"empty installer timer fixture group: {group}")
    return selected


if __name__ == "__main__":
    unittest.main()
