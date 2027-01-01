#!/usr/bin/env python3
"""Exercise update help without touching a service, volume or Docker socket.

The synthetic commands prove scope and failure handling, not installed recovery.
The remaining checks bind the shipped help to the existing UI labels and
protect version-qualified recovery advice, not a particular snapshot writer.
"""

import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]


def guide(name):
    return (ROOT / "docs" / f"{name}.md").read_text(encoding="utf-8")


def section(name, heading, level="##"):
    return guide(name).split(f"{level} {heading}\n", 1)[1].split(f"\n{level} ", 1)[0]


READER = r'''#!/usr/bin/python3
import json, os, sys
from pathlib import Path
name = Path(sys.argv[0]).name
args = sys.argv[1:]
with Path(os.environ['CALLS']).open('a') as output:
    output.write(json.dumps({'name': name, 'args': args}) + '\n')
if name == 'systemctl':
    if args == ['is-active', 'pulse']:
        print(os.environ['SERVICE_STATE'])
        sys.exit(0 if os.environ['SERVICE_STATE'] == 'active' else 3)
    assert args == ['show', 'pulse', '--property=FragmentPath', '--property=DropInPaths']
    print('FragmentPath=/etc/systemd/system/pulse.service\nDropInPaths=/etc/systemd/system/pulse.service.d/local.conf')
elif name == 'docker':
    if args == ['ps', '-a', '--format', '{{.Names}}']:
        print('example-app\nexample-app_pulse_backup_123')
    elif args == ['inspect', '--type', 'container', '--format',
                  'State={{.State.Status}} ImageRef={{.Config.Image}} ImageID={{.Image}} Started={{.State.StartedAt}}',
                  'example-app']:
        if os.environ.get('INSPECT_EXIT'):
            print('No such container: example-app', file=sys.stderr)
            sys.exit(int(os.environ['INSPECT_EXIT']))
        print('State=' + os.environ['CONTAINER_STATE'] +
              ' ImageRef=private.example/app:latest ImageID=sha256:current Started=2026-10-06T12:00:00Z')
    elif args == ['inspect', 'pulse', '--format', '{{.Config.Image}} {{.Image}}']:
        print('private.example/pulse:old sha256:previous')
    elif args == ['compose', 'pull', 'pulse']:
        sys.exit(int(os.environ.get('PULL_EXIT', '0')))
    elif args == ['compose', 'up', '-d', '--no-deps', 'pulse']:
        sys.exit(int(os.environ.get('UP_EXIT', '0')))
    else:
        raise AssertionError('unexpected Docker mutation or unbounded inspection')
else:
    raise AssertionError('unexpected command')
'''


class UpdateRecoveryDocsTest(unittest.TestCase):
    def assert_host_update_entry(self, text):
        # The entry point must hand off to the ownership-checked procedure,
        # not execute whichever program happens to be called /bin/update.
        self.assertIn("](INSTALL.md#-updates)", text)
        self.assertNotRegex(text, r"```(?:bash|sh|shell)\b")
        self.assertNotRegex(text, r"\bsudo\s+/bin/update\b")

    def test_manual_host_entries_do_not_execute_an_unidentified_helper(self):
        lxc = section("AUTO_UPDATE", "ProxmoxVE LXC (Manual)", "###")
        systemd = section("AUTO_UPDATE", "Systemd Service (Manual)", "###")
        for entry in (lxc, systemd):
            self.assert_host_update_entry(entry)
            with self.assertRaises(AssertionError):
                self.assert_host_update_entry(entry + "\n```bash\nsudo /bin/update\n```\n")
        self.assertIn("inside the existing Pulse LXC", lxc)
        self.assertIn("not on the Proxmox host", lxc)
        self.assertIn("community-scripts installation", lxc)
        self.assertIn("helper whose owner is unknown", systemd)
        self.assertIn("default installation paths", systemd)

    def test_server_update_paths_distinguish_restart_from_fresh_monitoring(self):
        fragment = "](#check-that-monitoring-resumed)"
        process = " ".join(section("AUTO_UPDATE", "Update Process", "###").split())
        self.assertIn("That does not check that monitoring has resumed.", process)
        self.assertNotIn("Health check confirms success", process)
        self.assertIn(fragment, process)
        self.assertIn(fragment, section("AUTO_UPDATE", "ProxmoxVE LXC (Manual)", "###"))

        text = " ".join(section("AUTO_UPDATE", "Check that monitoring resumed", "###").split())
        self.assertIn("next scheduled poll", text)
        self.assertIn("sample dated after Pulse restarted", text)
        self.assertIn("each connection you rely on", text)
        self.assertIn("check the live reading separately", text)
        self.assertIn("**Machines**", text)
        self.assertIn("**Last seen** advances and that the agent reading you need has a new sample", text)
        self.assertIn("Do not restart again or raise the limit", text)
        self.assertNotIn("```", text, "These are observational checks, not an update recipe")
        for name, anchor, heading in (
            ("METRICS_HISTORY", "read-a-history-panel", "## Read a History panel"),
            ("ALERTING", "choose-where-notifications-go", "## Choose where notifications go"),
            ("PRODUCTION_SECURITY", "production-rollout-checklist", "## Production rollout checklist"),
            ("TROUBLESHOOTING", "after-a-memory-cgroup-kill", "##### After a memory-cgroup kill"),
        ):
            with self.subTest(guide=name):
                self.assertIn(f"]({name}.md#{anchor})", text)
                shipped = (ROOT / "frontend-modern/public/docs" / f"{name}.md").read_text()
                self.assertIn(f"\n{heading}\n", shipped)

    def test_post_update_alert_check_matches_overview_and_does_not_send_a_test(self):
        text = section("AUTO_UPDATE", "Check that monitoring resumed", "###")
        alerts = " ".join(text.split("- **Alerts:** ", 1)[1].split("\n\n", 1)[0].split())
        # Overview presents the live summary or the saved message, not the
        # model's phase label. Even static current-looking text cannot date a
        # new evaluation. Only check ordinary delivery when a send was due.
        self.assertIn("**Alerts → Overview**", alerts)
        self.assertIn("threshold alert to change after restart", alerts)
        self.assertIn("**now, recovering**", alerts)
        self.assertIn("**Last reading:** marks a stale value", alerts)
        self.assertIn(
            "A saved alert message, an unchanged summary or an empty list "
            "does not confirm a new evaluation.", alerts
        )
        self.assertNotIn("No recent reading", alerts)
        self.assertIn("If a notification was due, [check delivery separately]", alerts)
        self.assertIn("Don't trigger an alert or send a Test", alerts)

    def test_chart_selection_help_preserves_evidence_and_exact_installer_trust(self):
        text = " ".join(section("AUTO_UPDATE", "A helper selects a Helm-chart release", "###").split())
        for phrase in (
            "`vX.Y.Z`", "`helm-chart-*`", "not the Linux server archive",
            "No asset matching", "GitHub personal access token", "revoke it",
            "bypass signatures", "unknown helper may ignore `--version`",
            "INSTALL.md#check-who-owns-the-update-command",
            "running version and service health",
            "configuration, keys and history", "Do not recreate the LXC",
            "exact `PULSE_VERSION`", "installed service and paths",
            "Private Pro installations must retain their private runtime",
            "INSTALL.md#-updates", "#update-failed",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)
        self.assertNotIn("```", text, "No alternate unverified download or repair recipe")

        # The linked public installer recipe downloads both files from the
        # selected release, not a moving /latest asset URL. Its executable
        # download/signature failure controls live in test_signed_installer_docs.
        recipes = [block for block in re.findall(r"```bash\n(.*?)```", guide("INSTALL"), re.S)
                   if "ssh-keygen -Y verify" in block]
        self.assertEqual(len(recipes), 2)
        for recipe in recipes:
            self.assertIn('/releases/download/${PULSE_VERSION}/install.sh"', recipe)
            self.assertIn('/releases/download/${PULSE_VERSION}/install.sh.sshsig"', recipe)
            self.assertNotIn("/latest/", recipe)

    def test_install_update_link_keeps_helper_ownership_and_existing_paths(self):
        text = " ".join(section("INSTALL", "Manual Update", "####").split())
        for phrase in (
            "If the helper is absent or its owner is unknown, do not run it.",
            "existing service and data/config paths", "default paths over a custom deployment",
            "private Pro runtime with a public build", "inside the existing Pulse LXC",
            "AUTO_UPDATE.md#a-helper-selects-a-helm-chart-release",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

    def test_helper_ownership_check_recognises_the_helper_the_installer_writes(self):
        text = section("INSTALL", "Check who owns the update command", "#####")
        command = re.search(r"```bash\n(.*?)\n```", text, re.S).group(1)
        expected = re.search(r"It prints `(.+?)`", text).group(1)
        installer = (ROOT / "install.sh").read_text(encoding="utf-8")
        helper = installer.split('> "$staged_helper" <<EOF\n', 1)[1].split("\nEOF\n", 1)[0]
        with tempfile.TemporaryDirectory() as temporary:
            path = Path(temporary) / "update"
            for body, owned in ((helper, True), ("#!/usr/bin/env bash\nupdate_script\n", False)):
                path.write_text(body, encoding="utf-8")
                result = subprocess.run(["bash", "-c", command.replace("/bin/update", str(path))],
                                        text=True, capture_output=True, timeout=10, check=True)
                self.assertEqual(result.stdout.strip() == expected, owned)
                self.assertEqual(path.read_text(encoding="utf-8"), body, "the check must only read")

    def exercise(self, recipe, **settings):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            for name in ("systemctl", "docker"):
                executable = root / name
                executable.write_text(READER, encoding="utf-8")
                executable.chmod(0o700)
            calls_path = root / "calls.jsonl"
            env = dict(os.environ, PATH=f"{root}:{os.environ['PATH']}",
                       CALLS=str(calls_path), SERVICE_STATE="active",
                       CONTAINER_STATE="running",
                       SYNTHETIC_CREDENTIAL="never-print-this-private-value")
            env.update(settings)
            result = subprocess.run(["bash", "-c", recipe], env=env,
                                    text=True, capture_output=True, timeout=10)
            calls = [json.loads(line) for line in calls_path.read_text().splitlines()]
            self.assertNotIn(env["SYNTHETIC_CREDENTIAL"], result.stdout + result.stderr)
            return result, calls

    def compose_recipe(self):
        recipes = re.findall(r"```bash\n(.*?)```", section("DOCKER", "🔄 Updates"), re.S)
        return next(recipe for recipe in recipes if "compose" in recipe)

    def test_mirrors_match_the_exercised_guides(self):
        for name in ("AUTO_UPDATE", "DOCKER", "INSTALL", "API"):
            with self.subTest(guide=name):
                self.assertEqual(guide(name),
                                 (ROOT / "frontend-modern/public/docs" / f"{name}.md").read_text())

    def test_rollback_matches_the_existing_history_control(self):
        help_text = " ".join(section("AUTO_UPDATE", "Rollback").split())
        ui = (ROOT / "frontend-modern/src/components/Settings/UpdateHistorySection.tsx").read_text()
        for label in ("Update History", "Roll back"):
            self.assertIn(label, ui)
            self.assertIn(label, help_text)
        conditions = " ".join(ui.split())
        self.assertIn("entry.action === 'update' && entry.status === 'success' && "
                      "Boolean(entry.backup_path) && !entry.rollback_blocked_reason", conditions)
        self.assertIn("compatible retained backup", help_text)
        self.assertIn("Returning to v5 requires a complete pre-upgrade backup.", help_text)
        self.assertIn("rollback_blocked_reason", guide("AUTO_UPDATE"))
        self.assertIn("`rollback_blocked_reason`", guide("API"))
        self.assertIn("`allowDowngrade` cannot override the data format check", guide("API"))
        for phrase in ("successful in-app update", "retained backup", "version before that update",
                       "Older versions may not have this control", "actual backup contents"):
            self.assertIn(phrase, help_text)
        self.assertNotIn("There is no rollback UI", help_text)

    def test_snapshot_scope_is_not_claimed_to_be_a_full_data_backup(self):
        help_text = " ".join(section("AUTO_UPDATE", "What an update snapshot contains", "###").split())
        for phrase in ("running server binary", "`VERSION`", "`.env`", "`data/`", "`config/`",
                       "`PULSE_INSTALL_DIR`", "not necessarily a complete", "active `PULSE_DATA_DIR`",
                       "Copy errors can leave a partial", "`backup_path`", "lost on reboot"):
            self.assertIn(phrase, help_text)

    def test_online_rollback_never_promises_full_state_or_live_data_rewind(self):
        help_text = " ".join(section("AUTO_UPDATE", "Rollback").split())
        for phrase in ("Returning to an older binary is not a full-state recovery",
                       "Update History is not a full-state recovery tool",
                       "Do not assume later settings and alert changes will be reverted",
                       "omit active data stored elsewhere", "do not restore it while Pulse is running",
                       "[Manual Rollback](#manual-rollback)"):
            self.assertIn(phrase, help_text)
        self.assertNotIn("warns that later settings and alert changes will be reverted", help_text)

    def test_snapshot_and_install_help_qualify_scope_without_claiming_future_support(self):
        scope = " ".join(section("AUTO_UPDATE", "What an update snapshot contains", "###").split())
        for phrase in ("Snapshot scope is version-specific", "limited installation snapshot",
                       "backup made by another updater version", "completeness, consistency",
                       "not permission to rewind live runtime stores"):
            self.assertIn(phrase, scope)
        install = " ".join(section("INSTALL", "Rollback", "###").split())
        for phrase in ("Neither is guaranteed to include all active data",
                       "Update History is not a full-state recovery tool",
                       "data migrated by a newer version", "version-specific snapshot scope",
                       "AUTO_UPDATE.md#manual-rollback", "matching data and keys together",
                       "preserve reversible copies", "Do not replace live runtime data"):
            self.assertIn(phrase, install)
        self.assertNotIn("backups are created automatically", install)
        self.assertNotIn("auto-restores on failure", install)

    def test_recovery_preserves_failed_state_keys_and_sidecars(self):
        help_text = " ".join(section("AUTO_UPDATE", "Rollback").split())
        for phrase in ("consistent private backup", "matching `.encryption.key`", "signing key together",
                       "SQLite sidecar files", "Keep these backups private", "missing, partial",
                       "isolated recovery instance", "no access to monitored systems or notification destinations",
                       "Do not start a second connected copy", "keep reversible copies",
                       "regenerate encryption or signing keys", "running version and edition",
                       "An image change alone is not a data rollback"):
            self.assertIn(phrase, help_text)
        # No executable deletion, overwrite, restore, start or stop recipe is
        # safe without knowing this deployment's effective paths and backup.
        blocks = re.findall(r"```bash\n(.*?)```", section("AUTO_UPDATE", "Rollback"), re.S)
        self.assertEqual(len(blocks), 1)
        self.assertNotRegex(blocks[0], r"\b(?:rm|cp|mv|install|tee|start|stop|restart)\b")

    def test_read_only_discovery_handles_active_and_inactive_services(self):
        recipe = re.findall(r"```bash\n(.*?)```", section("AUTO_UPDATE", "Manual Rollback", "###"), re.S)[0]
        for state in ("active", "inactive"):
            with self.subTest(state=state):
                result, calls = self.exercise(recipe, SERVICE_STATE=state)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(calls, [
                    {"name": "systemctl", "args": ["is-active", "pulse"]},
                    {"name": "systemctl", "args": ["show", "pulse", "--property=FragmentPath", "--property=DropInPaths"]},
                ])
                self.assertIn(state, result.stdout)
                self.assertIn("FragmentPath=", result.stdout)
                self.assertNotIn("Environment=", result.stdout)

    def test_compose_updates_only_pulse_after_a_successful_pull(self):
        result, calls = self.exercise(self.compose_recipe())
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(calls, [
            {"name": "docker", "args": ["compose", "pull", "pulse"]},
            {"name": "docker", "args": ["compose", "up", "-d", "--no-deps", "pulse"]},
        ])

    def test_failed_pull_never_recreates_and_failed_recreation_is_not_success(self):
        for settings, exit_code, count in (({"PULL_EXIT": "7"}, 7, 1), ({"UP_EXIT": "8"}, 8, 2)):
            with self.subTest(settings=settings):
                result, calls = self.exercise(self.compose_recipe(), **settings)
                self.assertEqual(result.returncode, exit_code, result.stderr)
                self.assertEqual(len(calls), count)

    def test_image_selection_is_durable_and_private_edition_is_preserved(self):
        help_text = " ".join(section("DOCKER", "🔄 Updates").split())
        for phrase in ("exact target", "persist `PULSE_IMAGE`", "has no effect on a hardcoded image line",
                       "paid Pro installs must keep the private image", "same data mount, ports and settings",
                       "running image again", "an image change alone does not undo data migrations"):
            self.assertIn(phrase, help_text)
        recipe = re.findall(r"```bash\n(.*?)```", section("DOCKER", "🔄 Updates"), re.S)[0]
        result, calls = self.exercise(recipe)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(calls[0]["args"], ["inspect", "pulse", "--format", "{{.Config.Image}} {{.Image}}"])
        self.assertIn("private.example/pulse:old sha256:previous", result.stdout)
        short = section("AUTO_UPDATE", "Docker", "###")
        self.assertIn("DOCKER.md#-updates", short)
        self.assertNotIn("docker pull", short)

    def workload_check_recipes(self):
        return re.findall(r"```bash\n(.*?)```", section(
            "DOCKER", "Check a failed or pending workload update", "###"), re.S)

    def test_workload_discovery_and_inspection_are_scoped_read_only(self):
        recipes = self.workload_check_recipes()
        self.assertEqual(len(recipes), 2)
        result, calls = self.exercise(recipes[0])
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(calls, [{"name": "docker", "args": ["ps", "-a", "--format", "{{.Names}}"]}])
        self.assertIn("example-app_pulse_backup_123", result.stdout)
        recipe = recipes[1].replace("container='affected-container'", "container='example-app'")
        for state in ("running", "exited", "restarting"):
            with self.subTest(state=state):
                result, calls = self.exercise(recipe, CONTAINER_STATE=state)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(calls, [{"name": "docker", "args": [
                    "inspect", "--type", "container", "--format",
                    "State={{.State.Status}} ImageRef={{.Config.Image}} ImageID={{.Image}} Started={{.State.StartedAt}}",
                    "example-app",
                ]}])
                self.assertIn(f"State={state}", result.stdout)
                self.assertIn("ImageID=sha256:current", result.stdout)
                self.assertNotIn("Environment", result.stdout)

    def test_missing_workload_preserves_the_error_without_recovery_mutation(self):
        recipe = self.workload_check_recipes()[1].replace(
            "container='affected-container'", "container='example-app'")
        result, calls = self.exercise(recipe, INSPECT_EXIT="1")
        self.assertEqual(result.returncode, 1)
        self.assertEqual(len(calls), 1)
        self.assertIn("No such container", result.stderr)

    def test_workload_identity_and_pending_receipt_help_preserve_uncertainty(self):
        text = " ".join(section("DOCKER", "Check a failed or pending workload update", "###").split())
        for phrase in ("on the host running the affected container", "same Docker context",
                       "do not change socket permissions", "not `pulse` unless Pulse itself was the target",
                       "tag such as `latest` can stay unchanged", "not a registry manifest digest",
                       "cannot establish whether the image changed", "not proof of an image update",
                       "Do not start, rename, delete or update anything", "not proof that its application or data is healthy",
                       "does not send another container update", "not the full inspection"):
            self.assertIn(phrase, text)
        ui = (ROOT / "frontend-modern/src/features/actions/ActionReviewDialog.tsx").read_text()
        badge = (ROOT / "frontend-modern/src/components/shared/containerUpdateBadgeModel.ts").read_text()
        self.assertIn("Review action", badge)
        self.assertIn("Check for receipt", ui)
        self.assertIn("refreshReceipt()", ui)

    def test_workload_refusal_help_is_stage_qualified_and_matches_planning_source(self):
        text = section("DOCKER", "Check a failed or pending workload update", "###")
        stages = text.split("#### Command agent is not connected", 1)[0]
        for phrase in ("**existing error and action stage**", "**Planning refused:**",
                       "planning request", "refused that plan before dispatch",
                       "409 alone has other causes", "earlier action did",
                       "**Action sent, receipt pending:**", "even beside a failed banner",
                       "**Stage unknown:**", "repeat the\n  action to find out"):
            self.assertIn(phrase, stages)
        self.assertNotIn("```", stages)
        executor = (ROOT / "internal/api/docker_container_action_executor.go").read_text()
        self.assertIn('"command_agent_disconnected", "Docker / Podman command agent is not connected."', executor)
        lifecycle = (ROOT / "internal/actionlifecycle/service.go").read_text()
        planning = lifecycle.split("func (s *Service) PlanWithOptions(", 1)[1].split(
            "\nfunc ", 1)[0]
        refusal = planning.index("checker.CheckActionAvailable(")
        self.assertLess(refusal, planning.index("checker.CheckActionFeasible("))
        self.assertLess(refusal, planning.index("persistPlanAudit("))
        self.assertIn("&AvailabilityRefusedError", planning[refusal:planning.index("persistPlanAudit(")])

    def test_disconnected_workload_help_reads_authority_without_widening_it(self):
        text = section("DOCKER", "Command agent is not connected", "####")
        flat = " ".join(text.split())
        for phrase in ("**affected Docker host**", "not necessarily the host running Pulse",
                       "`commands monitoring-only`", "`commands command-capable`",
                       "**not a connected session**", "missing Privilege line is unknown",
                       "do not enable commands, broaden a token, change Proxmox permissions",
                       "do not reinstall or retry the workload update as a connection test",
                       "not a full Agent Doctor report, token hint, agent ID",
                       "does not settle an earlier missing receipt"):
            self.assertIn(phrase, flat)
        self.assertNotIn("```", text)
        self.assertIn("UNIFIED_AGENT.md#commands-enabled-but-remote-control-blocked", text)
        model = (ROOT / "frontend-modern/src/components/Settings/infrastructureAgentUpdateCommandsModel.ts").read_text()
        self.assertIn("commands ${authority}", model)
        self.assertIn("'credential grants exec' : 'monitoring credential'", model)
        doctor = (ROOT / "frontend-modern/src/components/Settings/InfrastructureAgentDoctorPage.tsx").read_text()
        self.assertIn("makeDetailRow('Privilege', target().privilegeLabel", doctor)

    def test_legacy_monitoring_help_does_not_require_runner_migration_or_more_logs(self):
        docker = " ".join(section("DOCKER", "Command agent is not connected", "####").split())
        for phrase in (
            "`root` identifies the collector's OS user", "`commands legacy`",
            "does not establish that commands are enabled", "`monitoring credential`",
            "cannot authenticate the legacy command channel",
            "Do not add execution rights to that token as a repair",
            "`Credential not issued` and `Runner not connected`",
            "An absent runner alone does not rule out an authorised legacy command connection",
            "not proof of a broken collector", "your usual Docker or Podman administration tool",
            "Neither is a diagnostic prerequisite", "unknown is valid",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, docker)
        model = (ROOT / "frontend-modern/src/components/Settings/infrastructureAgentUpdateCommandsModel.ts").read_text()
        for label in ("Credential not issued", "Runner not connected"):
            self.assertIn(label, model)
        self.assertIn("privilege.actionRunnerCredentialIssued", model)
        self.assertIn("privilege.actionRunnerConnected", model)
        self.assertIn("!privilege.credentialExec", model)

        unified = " ".join(section("UNIFIED_AGENT", "Commands enabled but remote control blocked", "###").split())
        for phrase in (
            "DOCKER.md#command-agent-is-not-connected",
            "without widening a token or converting the collector",
            "an authorised command connection was intended",
            "Do not collect more logs just to confirm the known monitoring scope",
        ):
            self.assertIn(phrase, unified)
        self.assertEqual(guide("UNIFIED_AGENT"),
                         (ROOT / "frontend-modern/public/docs/UNIFIED_AGENT.md").read_text())

    def test_update_failure_entry_reuses_bounded_readers_before_any_recovery(self):
        text = " ".join(section("AUTO_UPDATE", "Update failed", "###").split())
        for phrase in ("**Pulse server**", "UNIFIED_AGENT.md#auto-update",
                       "DOCKER.md#check-a-failed-or-pending-workload-update",
                       "target version, attempt time, last displayed step",
                       "**Update History**", "running version", "monitoring freshness",
                       "TROUBLESHOOTING.md#inspect-notification-logs",
                       "deadline as well as time and record limits",
                       "Do not rerun an update, restart or reinstall",
                       "server journal alone may not contain the installer failure",
                       "not proof that no change occurred",
                       "[free up space](#free-up-space-for-an-update)",
                       "do not disable TLS verification",
                       "public Community runtime", "out of public reports"):
            self.assertIn(phrase, text)
        self.assertNotRegex(text, r"journalctl\b|docker logs\b|```")

    def test_free_space_steps_list_copies_without_changing_them(self):
        raw = section("AUTO_UPDATE", "Free up space for an update", "###")
        listing, removal = (block.strip() for block in
                            re.findall(r"```bash\n(.*?)```", raw, re.S))
        self.assertRegex(removal, r"^sudo rm -r /etc/pulse\.backup\.[A-Z-]+$")
        text = " ".join(raw.split())
        for phrase in ("without a matching `.pulse-snapshot` file", "current backup",
                       "Don't use a wildcard", "Never delete `/etc/pulse` itself",
                       "Do not delete keys or history"):
            self.assertIn(phrase, text)
        self.assertIn("unrecognised configuration backup directories unchanged",
                      (ROOT / "install.sh").read_text(encoding="utf-8"))

        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "opt/pulse").mkdir(parents=True)
            for name in ("pulse", "pulse.backup.20260801-120000", "pulse.backup.20261201-120000"):
                (root / "etc" / name).mkdir(parents=True)
                (root / "etc" / name / "system.json").write_text("{}")
            (root / "etc/pulse.backup.20261201-120000.pulse-snapshot").write_text("owned")
            before = sorted(root.rglob("*"))
            command = (listing.removeprefix("sudo ").replace("/etc", f"{root}/etc")
                       .replace("/opt", f"{root}/opt"))
            result = subprocess.run(["bash", "-c", command], capture_output=True, text=True,
                                    env={**os.environ, "LC_ALL": "C"})
            self.assertEqual(sorted(root.rglob("*")), before)
            listed = [Path(line.split("\t")[1]).name for line in result.stdout.splitlines()
                      if "\t" in line]
            self.assertEqual(listed, ["pulse.backup.20260801-120000",
                                      "pulse.backup.20261201-120000",
                                      "pulse.backup.20261201-120000.pulse-snapshot", "total"])
            self.assertIn("cannot access", result.stderr)

    def test_restart_failure_entry_distinguishes_updater_and_requires_matched_backup(self):
        text = " ".join(section("AUTO_UPDATE", "Service won't restart after update", "###").split())
        for phrase in ("`pulse-update.service` is not proof that `pulse` is stopped",
                       "read-only service discovery", "[Manual Rollback](#manual-rollback)",
                       "actual service name", "Pulse server's container name",
                       "not proof that the UI, saved connections and history are healthy",
                       "preserve the failed state", "backup's version and complete scope",
                       "stopped-service recovery procedure", "absent or partial backup",
                       "not to overwrite live data", "Do not restore a guessed snapshot"):
            self.assertIn(phrase, text)
        self.assertNotRegex(text, r"journalctl\b|systemctl status\b|docker logs\b|```")

    def test_docker_log_entry_reaches_the_same_deadline_bounded_server_reader(self):
        text = section("DOCKER", "🛠️ Troubleshooting").split("- **Logs**\n", 1)[1].split(
            "- **Shell Access**", 1)[0]
        text = " ".join(text.split())
        for phrase in ("TROUBLESHOOTING.md#inspect-notification-logs",
                       "host running the Pulse server", "actual container name",
                       "both output streams", "deadline, time window and record limit",
                       "failed read is not an empty log", "Review the excerpt privately",
                       "Do not follow logs indefinitely or repeat a failed update"):
            self.assertIn(phrase, text)
        self.assertNotRegex(text, r"docker logs\b|```")

    def test_upgrade_checks_and_ephemeral_docker_data_warning_match_runtime(self):
        checks_text = " ".join(section("AUTO_UPDATE", "Upgrade checks", "###").split())
        docker_text = " ".join(section("AUTO_UPDATE", "Docker", "###").split())
        readiness = (ROOT / "internal/api/update_readiness.go").read_text(encoding="utf-8")
        ephemeral = (ROOT / "internal/updates/ephemeral_data.go").read_text(encoding="utf-8")
        guide_ui = (ROOT / "frontend-modern/src/components/Settings/UpdateInstallGuide.tsx").read_text(
            encoding="utf-8"
        )

        panel = (ROOT / "frontend-modern/src/components/UpdateReadinessChecksPanel.tsx").read_text(
            encoding="utf-8"
        )
        self.assertIn("<UpdateReadinessChecksPanel", guide_ui)
        self.assertIn("Upgrade checks", panel)
        self.assertIn("How to move your Docker data", panel)
        self.assertIn("PULSE_SUPPRESS_EPHEMERAL_DATA_WARNING", ephemeral)
        self.assertIn("container-data-persistence", readiness)

        for check_id, title in (
            ("server-update-path", "Server update path"),
            ("agent-continuity", "Agent continuity"),
            ("agent-migration-security", "Agent migration security"),
            ("agent-token-scopes", "Agent token scopes"),
            ("container-data-persistence", "Container data persistence"),
        ):
            with self.subTest(check=check_id):
                self.assertIn(f'ID:      "{check_id}"', readiness)
                self.assertIn(f'Title:   "{title}"', readiness)
                self.assertIn(f"**{title}** (`{check_id}`)", checks_text)

        for phrase in (
            "**Container data persistence** warning",
            "Pulse blocks the update plan",
            "**Move data first**",
            "Settings → System → Updates",
            "Settings → System → Recovery",
            "-v pulse-data:/data",
            "PULSE_SUPPRESS_EPHEMERAL_DATA_WARNING=true",
        ):
            with self.subTest(docker_phrase=phrase):
                self.assertIn(phrase, docker_text)

    def test_docker_move_preserves_the_only_copy_and_checks_it_before_upgrading(self):
        for name in ("AUTO_UPDATE", "UPGRADE_v6"):
            with self.subTest(guide=name):
                text = " ".join(section(name, "Docker", "###").split())
                self.assertIn("configuration export leaves out history and agent", text)
                self.assertIn("hidden files", text)
                self.assertIn("Stopping or restarting it can erase the data", text)
                self.assertLess(text.index("tmpfs"), text.index("copy the entire"))
                order = ["removes it on exit", "copy the entire", "Mount the copy",
                         "same Pulse version", "connected agents"]
                layer = text[text.index("removes it on exit"):]
                steps = [layer.index(item) for item in order]
                self.assertEqual(steps, sorted(steps))

    def test_in_app_update_resilience_matches_manager_runtime(self):
        process_text = " ".join(section("AUTO_UPDATE", "Update Process", "###").split())
        failed_text = " ".join(section("AUTO_UPDATE", "Update failed", "###").split())
        manager = (ROOT / "internal/updates/manager.go").read_text(encoding="utf-8")

        for phrase in (
            "stale `pulse-update-*` temporary directories older than one hour",
            "retained `backup-*` snapshots down to the three most recent",
            "at least 128 MiB free",
            "rejects target versions at or below the running version",
            "up to 512 MiB",
            "up to three attempts",
            "`extracted size + 32 MiB`",
            "alternate temporary root",
            "deletes the downloaded archive",
            "estimated backup size plus 32 MiB free",
        ):
            with self.subTest(process_phrase=phrase):
                self.assertIn(phrase, process_text)

        for phrase in (
            "stale `pulse-update-*` temporary directories older than one hour",
            "excess retained `backup-*` snapshots beyond three",
            "reclaims the downloaded archive immediately after extraction",
            "alternate temporary root",
            "up to three automatic attempts",
        ):
            with self.subTest(failed_phrase=phrase):
                self.assertIn(phrase, failed_text)

        for marker in (
            "staleUpdateTempDirAge = time.Hour",
            "updateHTTPAttempts    = 3",
            "maxUpdateDownloadBytes   int64  = 512 << 20",
            "minUpdateTempFreeBytes   int64  = 128 << 20",
            "updateBackupSafetyBytes  int64  = 32 << 20",
            "updateExtractSafetyBytes int64  = 32 << 20",
            "maxRetainedUpdateBackups int    = 3",
            "cleanupStaleUpdateTempDirs(time.Now())",
            "prepareUpdateExtractionDir(ctx, tempDir, extractRequiredBytes)",
            "_ = os.Remove(tarballPath)",
            "func ensureApplyTargetIsNewer(",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, manager)

    def test_pro_runtime_switch_help_matches_backend_and_ui_source(self):
        switch_text = " ".join(
            section("AUTO_UPDATE", "Switching from Community to the Pulse Pro Runtime").split()
        )
        backend = (ROOT / "internal/updates/pro_runtime_switch.go").read_text(encoding="utf-8")
        routes = (ROOT / "internal/api/router_routes_registration.go").read_text(encoding="utf-8")
        ui = (ROOT / "frontend-modern/src/components/Settings/ProLicensePlanSection.tsx").read_text(
            encoding="utf-8"
        )

        for method, route in (
            ("GET", "/api/updates/pro-runtime"),
            ("POST", "/api/updates/pro-runtime/apply"),
        ):
            with self.subTest(route=route):
                self.assertIn(route, routes)
                self.assertIn(f"`{method} {route}`", switch_text)

        for reason in (
            "already_pro",
            "not_activated",
            "not_eligible",
            "source_build",
            "unsupported_deployment",
            "older_release",
            "prerelease_only",
            "unavailable",
        ):
            with self.subTest(reason=reason):
                self.assertIn(f'"{reason}"', backend)
                self.assertIn(f"`{reason}`", switch_text)

        for ui_label in (
            "Switch this install to Pulse Pro",
            "Switch to Pulse Pro",
            "Switch this container to Pulse Pro",
        ):
            with self.subTest(ui_label=ui_label):
                self.assertIn(ui_label, ui)
                self.assertIn(f"**{ui_label}**", switch_text)

        for phrase in (
            "**Settings → System → Plans & Billing**",
            "`settings:read`",
            "`settings:write`",
            "digest-pinned private image commands",
            "refuses a silent downgrade",
            "stable channel will not switch to a preview Pro build",
            "(#check-that-monitoring-resumed)",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, switch_text)

    def test_low_memory_lxc_extraction_stall_help_matches_updater_and_stays_synced(self):
        heading = "In-app update stalls during extraction on a low-memory LXC or small host"
        text = " ".join(section("AUTO_UPDATE", heading, "###").split())
        shipped = (ROOT / "frontend-modern/public/docs/AUTO_UPDATE.md").read_text(encoding="utf-8")
        manager = (ROOT / "internal/updates/manager.go").read_text(encoding="utf-8")

        self.assertEqual(guide("AUTO_UPDATE"), shipped)
        for marker in (
            'Checksum verification passed',
            'Extracting update...',
            'estimateTarballExtractBytes(tarballPath)',
            'm.extractTarball(tarballPath, extractDir)',
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, manager)

        for phrase in (
            "Checksum verification passed",
            "**Extracting update...**",
            "pre-install self-test",
            "`tmpfs`",
            "`In progress`",
            "df -hT / /tmp /etc/pulse",
            "sudo systemctl stop pulse",
            "(#proxmoxve-lxc-manual)",
            "(#systemd-service-manual)",
            "private Pro installations on their private runtime",
            "(#check-that-monitoring-resumed)",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

    def test_low_memory_stall_help_names_the_warning_the_update_window_shows(self):
        # The update window links here once a step stops changing (#5912).
        # Whoever follows that link must recognise the same warning, step and
        # delay in the Help, so a renamed warning or a new delay fails here.
        heading = "In-app update stalls during extraction on a low-memory LXC or small host"
        text = " ".join(section("AUTO_UPDATE", heading, "###").split())
        frontend = ROOT / "frontend-modern/src/components"
        modal = (frontend / "UpdateProgressModal.tsx").read_text(encoding="utf-8")
        readiness = (frontend / "updateReadinessModel.ts").read_text(encoding="utf-8")
        links = (ROOT / "frontend-modern/src/utils/docsLinks.ts").read_text(encoding="utf-8")

        for marker in (
            'title="No progress reported for a while"',
            "Last step: {stepLabel(status()!.message)}",
            "Reloading",
            "this page does not stop it",
            "href={LOW_MEMORY_UPDATE_DOC_URL}",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, modal)
        self.assertIn(
            "export const LOW_MEMORY_UPDATE_DOC_URL = `${getShippedDocUrl('AUTO_UPDATE.md')}"
            "#in-app-update-stalls-during-extraction-on-a-low-memory-lxc-or-small-host`;",
            links,
        )
        self.assertIn("export const UPDATE_PROGRESS_STALL_TIMEOUT_MS = 120_000;", readiness)

        for phrase in (
            "**No progress reported for a while**",
            "**Last step: Extracting update**",
            "no new step has been reported for two minutes",
            "cannot tell a slow extraction from a stuck one",
            "reloading the page does not stop the update",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

    def test_update_confirmation_points_low_memory_hosts_at_the_same_help(self):
        # The confirmation window names the stall before an in-app update
        # starts. Its memory size and the reason must match the Help it links.
        heading = "In-app update stalls during extraction on a low-memory LXC or small host"
        text = " ".join(section("AUTO_UPDATE", heading, "###").split())
        confirmation = " ".join(
            (ROOT / "frontend-modern/src/components/UpdateConfirmationModal.tsx")
            .read_text(encoding="utf-8")
            .split()
        )

        for marker in (
            "href={LOW_MEMORY_UPDATE_DOC_URL}",
            "Pulse keeps running while it is extracted",
            "about 1&nbsp;GiB of memory",
            "which stop Pulse first",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, confirmation)

        for phrase in (
            "1 GiB RAM",
            "extracts the release archive while the Pulse server is still running",
            "sudo systemctl stop pulse",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

    def test_upgrade_v6_links_low_memory_lxc_extraction_stall_recovery(self):
        anchor = "AUTO_UPDATE.md#in-app-update-stalls-during-extraction-on-a-low-memory-lxc-or-small-host"
        shipped_upgrade = (ROOT / "frontend-modern/public/docs/UPGRADE_v6.md").read_text(encoding="utf-8")
        shipped_auto = (ROOT / "frontend-modern/public/docs/AUTO_UPDATE.md").read_text(encoding="utf-8")
        self.assertEqual(guide("UPGRADE_v6"), shipped_upgrade)
        self.assertIn(
            "\n### In-app update stalls during extraction on a low-memory LXC or small host\n",
            shipped_auto,
        )

        lxc = " ".join(section("UPGRADE_v6", "systemd and Proxmox LXC installs", "###").split())
        for phrase in (
            "memory-constrained Proxmox LXC",
            "about 1 GiB of memory",
            "Pulse keeps running while it is extracted",
            "`tmpfs`",
            "sudo systemctl stop pulse",
            f"]({anchor})",
        ):
            with self.subTest(section="lxc", phrase=phrase):
                self.assertIn(phrase, lxc)

        failed = " ".join(section("UPGRADE_v6", "Failed or interrupted upgrade", "###").split())
        for phrase in (
            "**No progress reported for a while**",
            "two minutes",
            "last reported step, percentage, and local time",
            "**Reload to check**",
            "reloading the page does not stop the update",
            "Checksum verification passed",
            "`In progress`",
            "does not prove an updater is still running",
            "systemctl is-active pulse",
            "df -hT / /tmp /etc/pulse",
            f"]({anchor})",
        ):
            with self.subTest(section="failed", phrase=phrase):
                self.assertIn(phrase, failed)

    def test_upgrade_v6_keeps_owned_update_and_rollback_routes(self):
        text = " ".join(guide("UPGRADE_v6").split())
        for phrase in (
            "INSTALL.md#manual-update", "helper's ownership",
            "Do not execute an absent or unknown helper",
            "AUTO_UPDATE.md#manual-rollback", "Keep the original v5 data and keys",
            "Never start the old server on live migrated data.",
            "older server can also overwrite token records it cannot read",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)
        # The guide must not offer a generic exact-version command for an
        # unverified helper or migrated data.
        for shortcut in ("/bin/update --version", "./scripts/install.sh --version"):
            with self.subTest(shortcut=shortcut):
                self.assertNotIn(shortcut, text)

    def test_deployment_models_links_low_memory_lxc_extraction_stall_recovery(self):
        anchor = "AUTO_UPDATE.md#in-app-update-stalls-during-extraction-on-a-low-memory-lxc-or-small-host"
        shipped_models = (ROOT / "frontend-modern/public/docs/DEPLOYMENT_MODELS.md").read_text(encoding="utf-8")
        shipped_auto = (ROOT / "frontend-modern/public/docs/AUTO_UPDATE.md").read_text(encoding="utf-8")
        self.assertEqual(guide("DEPLOYMENT_MODELS"), shipped_models)
        self.assertIn(
            "\n### In-app update stalls during extraction on a low-memory LXC or small host\n",
            shipped_auto,
        )

        lxc = " ".join(section("DEPLOYMENT_MODELS", "systemd and Proxmox LXC", "###").split())
        for phrase in (
            "memory-constrained Proxmox LXC",
            "about 1 GiB of memory",
            "Pulse keeps running while it is extracted",
            "**No progress reported for a while**",
            "two minutes",
            "**Reload to check**",
            "df -hT / /tmp /etc/pulse",
            "`tmpfs`",
            "`In progress`",
            "does not prove an updater is still running",
            "once Pulse starts again",
            "`Failed`",
            "stopped before it finished",
            "systemctl is-active pulse",
            "sudo systemctl stop pulse",
            f"]({anchor})",
        ):
            with self.subTest(section="deployment_models_lxc", phrase=phrase):
                self.assertIn(phrase, lxc)

    def test_auto_update_overview_matches_confirmation_and_progress_stall_ui(self):
        anchor = "#in-app-update-stalls-during-extraction-on-a-low-memory-lxc-or-small-host"
        available = " ".join(section("AUTO_UPDATE", "When an Update is Available", "###").split())
        progress = " ".join(section("AUTO_UPDATE", "Progress Tracking", "###").split())
        confirmation = " ".join(
            (ROOT / "frontend-modern/src/components/UpdateConfirmationModal.tsx")
            .read_text(encoding="utf-8")
            .split()
        )
        modal = " ".join(
            (ROOT / "frontend-modern/src/components/UpdateProgressModal.tsx")
            .read_text(encoding="utf-8")
            .split()
        )

        self.assertIn("props.plan.canAutoUpdate", confirmation)
        self.assertIn("about 1&nbsp;GiB of memory", confirmation)
        self.assertIn("Pulse keeps running while it is extracted", confirmation)
        for phrase in (
            "Low-memory host notice",
            "about 1 GiB of memory",
            "Pulse keeps running while it is extracted",
            f"[low-memory update steps]({anchor})",
        ):
            with self.subTest(section="available", phrase=phrase):
                self.assertIn(phrase, available)

        self.assertIn('title="No progress reported for a while"', modal)
        self.assertIn("Reload to check", modal)
        self.assertIn("Reloading", modal)
        self.assertIn("does not stop it", modal)
        self.assertIn("status()?.status === 'extracting'", modal)
        for phrase in (
            "**No progress reported for a while**",
            "two minutes",
            "last reported step, percentage, and local time",
            "live elapsed age",
            "**Reload to check**",
            "reloading the page does not stop the update",
            f"[low-memory update steps]({anchor})",
        ):
            with self.subTest(section="progress", phrase=phrase):
                self.assertIn(phrase, progress)

    def test_update_banner_recovery_pro_docker_copy_and_failure_footer_match_ui(self):
        checks = " ".join(section("AUTO_UPDATE", "Upgrade checks", "###").split())
        progress = " ".join(section("AUTO_UPDATE", "Progress Tracking", "###").split())
        docker = " ".join(section("AUTO_UPDATE", "Docker", "###").split())
        banner = (ROOT / "frontend-modern/src/components/UpdateBanner.tsx").read_text(encoding="utf-8")
        modal = (ROOT / "frontend-modern/src/components/UpdateProgressModal.tsx").read_text(
            encoding="utf-8"
        )
        store = (ROOT / "frontend-modern/src/stores/updates.ts").read_text(encoding="utf-8")

        for marker in (
            "Update check incomplete",
            "Could not load update instructions or upgrade checks",
            "retryPlanFetch",
            "Pulse Pro update",
            "dockerUpdate().composePullCommand",
            "dockerUpdate().composeUpCommand",
            "Open Private Release Access",
        ):
            with self.subTest(banner_marker=marker):
                self.assertIn(marker, banner)
        self.assertIn("normalizeDockerUpdate", store)

        for phrase in (
            "`GET /api/updates/plan`",
            "**Update check incomplete**",
            "**Retry**",
            "**Could not load update instructions or upgrade checks**",
        ):
            with self.subTest(checks_phrase=phrase):
                self.assertIn(phrase, checks)

        for phrase in (
            "**Pulse Pro update**",
            "**Settings → System → Updates**",
            "copyable digest-pinned pull and restart commands",
            "preserved across page reloads",
            "**Open Private Release Access →**",
        ):
            with self.subTest(docker_phrase=phrase):
                self.assertIn(phrase, docker)

        for marker in (
            "<StalledRelativeAge timestamp={lastMovementAt()} />",
            "Hide update progress. The update continues server-side.",
            "View History",
            "Reload Page",
        ):
            with self.subTest(modal_marker=marker):
                self.assertIn(marker, modal)

        for phrase in (
            "live elapsed age",
            "hides the progress window without stopping the server-side update",
            "**Reload Page** (reloading checks which version is running rather than starting another update) and **Close** stay available",
            "**View History** appears beside them when your session can open the system update settings",
            "**Close**",
        ):
            with self.subTest(progress_phrase=phrase):
                self.assertIn(phrase, progress)

    def test_deployment_models_and_upgrade_v6_match_update_recovery_and_pro_state(self):
        pro_updater = (ROOT / "internal/updates/pro_auto_update.go").read_text(encoding="utf-8")
        self.assertIn('proAutoUpdateStateFileName = "pro-auto-update-state.json"', pro_updater)

        deploy_config = " ".join(section("DEPLOYMENT_MODELS", "Where Configuration Lives", "##").split())
        deploy_lxc = " ".join(section("DEPLOYMENT_MODELS", "systemd and Proxmox LXC", "###").split())
        deploy_docker = " ".join(section("DEPLOYMENT_MODELS", "Docker", "###").split())
        upgrade_doc = " ".join(guide("UPGRADE_v6").split())

        self.assertIn("`pro-auto-update-state.json`", deploy_config)
        for label, text in (("DEPLOYMENT_MODELS/lxc", deploy_lxc), ("UPGRADE_v6", upgrade_doc)):
            for phrase in (
                "`GET /api/updates/plan`",
                "**Update check incomplete**",
                "**Could not load update instructions or upgrade checks**",
                "**Retry**",
                "live elapsed age",
                "without stopping the server-side update",
                "**Reload Page** and **Close** stay available, with **View History** for administrators who can open update settings",
                "(AUTO_UPDATE.md#progress-tracking)",
            ):
                with self.subTest(doc=label, phrase=phrase):
                    self.assertIn(phrase, text)

        for label, text in (("DEPLOYMENT_MODELS/docker", deploy_docker), ("UPGRADE_v6", upgrade_doc)):
            for phrase in (
                "`container-data-persistence`",
                "**Pulse Pro update**",
                "**Settings → System → Updates**",
                "copyable digest-pinned pull and restart commands",
                "preserved across page reloads",
                "**Open Private Release Access →**",
            ):
                with self.subTest(doc=label, phrase=phrase):
                    self.assertIn(phrase, text)

        for name in ("DEPLOYMENT_MODELS.md", "UPGRADE_v6.md"):
            with self.subTest(mirror=name):
                self.assertEqual(
                    (ROOT / "docs" / name).read_text(encoding="utf-8"),
                    (ROOT / "frontend-modern/public/docs" / name).read_text(encoding="utf-8"),
                )

    def test_pro_docker_switch_env_persistence_and_preview_channel_match_source(self):
        plan_section = (
            ROOT / "frontend-modern/src/components/Settings/ProLicensePlanSection.tsx"
        ).read_text(encoding="utf-8")
        updates_model = (
            ROOT / "frontend-modern/src/components/Settings/updatesSettingsModel.ts"
        ).read_text(encoding="utf-8")
        pro_switch = (
            ROOT / "internal/updates/pro_runtime_switch.go"
        ).read_text(encoding="utf-8")

        for marker, source in (
            ("title: 'Sign in to the Pulse Pro registry'", plan_section),
            ("title: 'Save the Pulse Pro image in .env'", plan_section),
            ("title: 'Save the new image in .env'", updates_model),
            ("`PULSE_IMAGE=${ref}`", updates_model),
            ("func (m *Manager) resolveProRuntimeSwitchChannel(", pro_switch),
            ('if currentInfo != nil && detectChannelFromVersion(currentInfo.Version) == "rc"', pro_switch),
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, source)

        switch_section = " ".join(
            section("AUTO_UPDATE", "Switching from Community to the Pulse Pro Runtime", "##").split()
        )
        docker_section = " ".join(section("AUTO_UPDATE", "Docker", "###").split())
        for phrase in (
            "sign in to the Pulse Pro registry first",
            "save the pinned `PULSE_IMAGE=<image>@sha256:...` line in the `.env` file beside your compose file",
            "does not put the container back on the Community image",
            "automatically checks and switches through the preview (`rc`) broker channel",
            "even while **Update Channel** stays on its `stable` default",
        ):
            with self.subTest(switch_phrase=phrase):
                self.assertIn(phrase, switch_section)
        self.assertIn(
            "saving the new `PULSE_IMAGE=<image>@sha256:...` line in the `.env` file beside your compose file",
            docker_section,
        )
        self.assertEqual(
            (ROOT / "docs/AUTO_UPDATE.md").read_bytes(),
            (ROOT / "frontend-modern/public/docs/AUTO_UPDATE.md").read_bytes(),
        )

    def test_post_upgrade_monitoring_checks_match_notifications_token_and_webhook_runtime(self):
        resumed = " ".join(section("AUTO_UPDATE", "Check that monitoring resumed", "###").split())
        self.assertNotIn("Alerts → Destinations", resumed)
        for phrase in (
            "**Alerts → Notifications** (`/alerts/notifications`)",
            "`bound_by_token_ids` and `bound_by_token_names`",
            "**Settings → Security → API Access**",
            "UNIFIED_AGENT.md#commands-enabled-but-remote-control-blocked",
            "cloud metadata and credential endpoint floor ahead of any private-CIDR allowlist",
            "**Settings → System → Network → Webhook Security → Allowed Private IP Ranges for Webhooks**",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, resumed)

        webhook_ssrf = (ROOT / "internal/notifications/webhook_ssrf.go").read_text(encoding="utf-8")
        self.assertIn("isCloudMetadataWebhookHost(host)", webhook_ssrf)
        self.assertIn("Allowed Private IP Ranges for Webhooks", webhook_ssrf)
        alerts = ROOT / "frontend-modern/src/features/alerts"
        delivery = (alerts / "deliveryDiagnosisPresentation.ts").read_text(encoding="utf-8")
        self.assertIn("DELIVERY_ACTIVITY_ID = 'notification-delivery-activity'", delivery)
        self.assertIn("DELIVERY_ACTIVITY_URL = `/alerts/notifications#${DELIVERY_ACTIVITY_ID}`", delivery)
        for name, marker in (
            ("OverviewTab.tsx", "detailsHref={DELIVERY_ACTIVITY_URL}"),
            ("AlertOverviewAlertCard.tsx", "href={DELIVERY_ACTIVITY_URL}"),
            ("AlertDeliveryLogCard.tsx", "id={DELIVERY_ACTIVITY_ID}"),
        ):
            with self.subTest(component=name):
                self.assertIn(marker, (alerts / name).read_text(encoding="utf-8"))

    def test_update_history_inline_failure_causes_match_ui_and_drop_hover_instruction(self):
        presentation = (
            ROOT / "frontend-modern/src/components/Settings/updateHistoryPresentation.ts"
        ).read_text(encoding="utf-8")
        section_tsx = (
            ROOT / "frontend-modern/src/components/Settings/UpdateHistorySection.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn("Failure cause: ", section_tsx)

        history_doc = " ".join(section("AUTO_UPDATE", "Update History", "##").split())
        for label in (
            "Interrupted",
            "Disk space",
            "Download",
            "Signature check",
            "Checksum check",
            "Extraction",
            "Pre-install check",
            "Backup",
            "Install",
            "Staging",
            "Restart",
        ):
            with self.subTest(label=label):
                self.assertIn(f"'{label}'", presentation)
                self.assertIn(f"`{label}`", history_doc)
        self.assertIn("inline directly beneath the entry row (without requiring hover)", history_doc)

        stall_doc = " ".join(
            section(
                "AUTO_UPDATE",
                "In-app update stalls during extraction on a low-memory LXC or small host",
                "###",
            ).split()
        )
        self.assertNotIn("Hover the status", stall_doc)
        self.assertIn("shows an `Interrupted` badge inline beneath the row", stall_doc)
        self.assertIn(
            "*Pulse stopped before this update finished, so no result was recorded.*",
            stall_doc,
        )
        self.assertEqual(
            (ROOT / "docs/AUTO_UPDATE.md").read_bytes(),
            (ROOT / "frontend-modern/public/docs/AUTO_UPDATE.md").read_bytes(),
        )

    def test_troubleshooting_agent_fleet_update_and_identity_routing(self):
        workflow = " ".join(section("TROUBLESHOOTING", "Choose the affected workflow", "##").split())
        self.assertIn("](#agent-fleet-update-or-identity-issue)", workflow)
        self.assertIn("**Agent Doctor**", workflow)

        fleet = " ".join(section("TROUBLESHOOTING", "Agent fleet update or identity issue", "####").split())
        for phrase in (
            "GET /api/agents/diagnostics",
            "bound_by_token_ids",
            "bound_by_token_names",
            "**Settings → Security → API Access**",
            "noexec",
            "**Settings → System → Updates → Update History**",
            "`Interrupted`",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, fleet)

        for name, anchor, heading in (
            ("UNIFIED_AGENT", "agent-not-updating", "### Agent Not Updating"),
            (
                "UNIFIED_AGENT",
                "commands-enabled-but-remote-control-blocked",
                "### Commands enabled but remote control blocked",
            ),
            (
                "TRUENAS",
                "agent-install-stops-at-the-url-check-on-scale",
                "### Agent install stops at the URL check on SCALE",
            ),
            ("API", "auto-register-public", "### Auto-Register (Public)"),
            ("AUTO_UPDATE", "update-history", "## Update History"),
        ):
            with self.subTest(guide=name, anchor=anchor):
                self.assertIn(f"]({name}.md#{anchor})", fleet)
                shipped = (ROOT / "frontend-modern/public/docs" / f"{name}.md").read_text(
                    encoding="utf-8"
                )
                self.assertIn(f"\n{heading}\n", shipped)

        self.assertEqual(
            (ROOT / "docs/TROUBLESHOOTING.md").read_bytes(),
            (ROOT / "frontend-modern/public/docs/TROUBLESHOOTING.md").read_bytes(),
        )


if __name__ == "__main__":
    unittest.main()
