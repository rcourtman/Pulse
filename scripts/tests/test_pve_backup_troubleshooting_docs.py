#!/usr/bin/env python3
"""Keep missing-backup guidance on the real collector and non-destructive path.

No provider calls, setup commands, backups or guest-agent probes are executed.
"""

from pathlib import Path
import json
import os
import re
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]
GUIDE = "UNIFIED_AGENT.md"
HEADING = "### PVE Backups Not Showing (Recovery)"


def backup_section():
    text = (ROOT / "docs" / GUIDE).read_text(encoding="utf-8")
    return text.split(HEADING, 1)[1].split("\n### ", 1)[0]


class BackupAgeEvaluationDocsTest(unittest.TestCase):
    """Check existing warning guidance, not database or native recovery."""

    guide = ROOT / "docs/TROUBLESHOOTING.md"
    mirror = ROOT / "frontend-modern/public/docs/TROUBLESHOOTING.md"
    heading = "#### Backup-age alerts were not evaluated\n"

    def section(self):
        text = self.guide.read_text()
        self.assertEqual(text.count(self.heading), 1)
        return " ".join(text.split(self.heading, 1)[1].split("\n#### ", 1)[0].split())

    def test_warning_distinguishes_unavailable_evaluation_from_backup_failure(self):
        text = self.section()
        source = (ROOT / "internal/monitoring/recovery_rollups.go").read_text()
        for phrase in ("Backup-age alerts were not evaluated because recovery data could not be read",
                       "Failed to list recovery rollups for backup alerts"):
            self.assertIn(phrase, text)
            self.assertIn(phrase, source)
        for distinction in ("not evidence that a backup failed", "not a fresh assessment",
                            "absence of a new age alert does not establish",
                            "visible backup row does not prove that age evaluation completed",
                            "installation, guest type/ID, datastore, namespace and backup time"):
            self.assertIn(distinction, text)

    def test_policy_changes_and_warning_clearance_do_not_prove_recovery(self):
        text = self.section()
        for distinction in ("A disappearing warning alone is not recovery",
                            "Disabling alerts or backup-age checks",
                            "setting both age thresholds to zero",
                            "without a successful evaluation", "intended policy unchanged",
                            "ordinary polling", "restore readiness or guest thaw"):
            self.assertIn(distinction, text)
        source = (ROOT / "internal/monitoring/recovery_rollups.go").read_text()
        for branch in ("if !m.alertManager.EvaluatesBackupAge() {",
                       "ClearSystemAlert(alerts.BackupEvaluationAlertType)"):
            self.assertIn(branch, source)
        policy = (ROOT / "internal/alerts/backup_snapshot.go").read_text()
        policy = policy.split("func (m *Manager) EvaluatesBackupAge() bool {", 1)[1].split("\n}", 1)[0]
        for condition in ("m.config.Enabled", "m.config.BackupAlertsEnabled()",
                          "hasEffectiveBackupThresholds("):
            self.assertIn(condition, policy)

    def test_help_reuses_safe_logs_and_preserves_workloads_and_evidence(self):
        text = self.section()
        for boundary in ("[bounded log reader](#inspect-notification-logs)",
                         "matching systemd or Docker deployment", "original time and message",
                         "timeout does not by itself establish its cause",
                         "failed log read is unavailable", "manually redacted error",
                         "database files out of public reports", "Do not restart or reinstall Pulse",
                         "change database schema", "Do not run a new backup",
                         "live diagnostics or guest-agent probe", "VM_DISK_MONITORING.md#backup-safety",
                         "successful writes to every covered filesystem", "workload liveness",
                         "only previously active monitoring"):
            self.assertIn(boundary, text)
        self.assertNotIn("```", text, "reuse the contained reader, not a new copied command")

    def test_warning_help_is_in_the_shipped_mirror(self):
        self.assertEqual(self.guide.read_bytes(), self.mirror.read_bytes())


class PVEBackupTroubleshootingDocsTest(unittest.TestCase):
    def test_optional_denial_help_distinguishes_endpoints_without_more_requests(self):
        trouble = (ROOT / "docs/TROUBLESHOOTING.md").read_text()
        section = trouble.split("### Optional Proxmox checks return 403 repeatedly\n", 1)[1].split("\n### ", 1)[0]
        text = " ".join(section.split())
        for distinction in ("existing", "HTTP 403 alone does not identify",
                            "GET /nodes/{node}/apt/update", "Sys.Modify",
                            "/nodes/{node}/qemu/{vmid}/agent/file-read", "/proc/meminfo",
                            "VM.GuestAgent.FileRead", "separate from inventory and guest-audit access",
                            "polling-backoff defect", "does not reduce API requests",
                            "not measured zero", "last successful check time",
                            "independently collected memory source", "no new request or diagnostics"):
            self.assertIn(distinction, text)
        for boundary in ("Do not rerun setup", "rotate the token", "disable privilege",
                         "Do not send manual", "VM_DISK_MONITORING.md#backup-safety",
                         "credentials and raw logs out of the report"):
            self.assertIn(boundary, text)
        self.assertNotIn("```", section, "reuse existing denials, not a credential-bearing probe")
        permission_help = trouble.split("### Check Permissions (Proxmox)\n", 1)[1].split("\n### ", 1)[0]
        self.assertIn("#optional-proxmox-checks-return-403-repeatedly", permission_help)
        self.assertEqual((ROOT / "docs/TROUBLESHOOTING.md").read_bytes(),
                         (ROOT / "frontend-modern/public/docs/TROUBLESHOOTING.md").read_bytes())

    def test_per_node_proxmox_403_hourly_warning_limit_matches_runtime(self):
        trouble = (ROOT / "docs/TROUBLESHOOTING.md").read_text(encoding="utf-8")
        section = trouble.split("### Optional Proxmox checks return 403 repeatedly\n", 1)[1].split("\n### ", 1)[0]
        text = " ".join(section.split())

        denied_log = (ROOT / "internal/monitoring/node_permission_denied_log.go").read_text(encoding="utf-8")
        poll_node = (ROOT / "internal/monitoring/monitor_polling_node.go").read_text(encoding="utf-8")
        poll_pve = (ROOT / "internal/monitoring/monitor_pve.go").read_text(encoding="utf-8")

        for marker in (
            "const nodePermissionDeniedWarnInterval = time.Hour",
            "status, known := proxmox.APIErrorStatus(err)",
            "return known && status == http.StatusForbidden",
            "func (l *nodePermissionDeniedLog) readSucceeded(instance, node, read string)",
        ):
            with self.subTest(source="node_permission_denied_log.go", marker=marker):
                self.assertIn(marker, denied_log)

        status_warn = "Proxmox denied node status - check API token permissions for this node; memory usage unavailable, repeats logged at debug for an hour"
        disks_warn = "Insufficient permissions to access disk information - check API token permissions; repeats logged at debug for an hour"
        self.assertIn(status_warn, poll_node)
        self.assertIn('m.nodeDeniedLog.warnDue(instanceName, node.Node, "status"', poll_node)
        self.assertIn('m.nodeDeniedLog.readSucceeded(instanceName, node.Node, "status")', poll_node)
        self.assertIn(disks_warn, poll_pve)
        self.assertIn('m.nodeDeniedLog.warnDue(inst, node.Node, "disks"', poll_pve)
        self.assertIn('m.nodeDeniedLog.readSucceeded(inst, node.Node, "disks")', poll_pve)

        for phrase in (
            "GET /nodes/{node}/status",
            "GET /nodes/{node}/disks/list",
            "still sees every member in `GET /nodes`",
            status_warn,
            disks_warn,
            "logs repeats at `debug` for one hour, and re-arms the warning after a successful read",
            "only to Proxmox's own HTTP `403` response for the `status` and `disks` reads (keyed by instance, node and read)",
            "HTTP `401` authentication failures, a `403` quoted in a response body, and other API or transport errors keep warning on every failure",
            "Polling, fallbacks and published node data are unchanged",
        ):
            with self.subTest(doc="TROUBLESHOOTING.md", phrase=phrase):
                self.assertIn(phrase, text)

        self.assertEqual(
            (ROOT / "docs/TROUBLESHOOTING.md").read_bytes(),
            (ROOT / "frontend-modern/public/docs/TROUBLESHOOTING.md").read_bytes(),
        )

    def test_pending_update_help_keeps_intentional_denials_out_of_probe_recipes(self):
        trouble = (ROOT / "docs/TROUBLESHOOTING.md").read_text()
        section = trouble.split("### Proxmox pending-update access\n", 1)[1].split("\n### ", 1)[0]
        text = " ".join(section.split())
        for boundary in ("use the existing result", "keep the token unchanged",
                         "do not repeat the GET", "Keep TLS verification enabled",
                         "Do not use POST, Refresh or Upgrade as a test",
                         "API success alone does not confirm the Pulse display has recovered"):
            self.assertIn(boundary, text)
        self.assertNotIn("```", section)

    def test_guest_disk_permission_help_preserves_intended_access_and_backup_safety(self):
        guide = (ROOT / "docs/VM_DISK_MONITORING.md").read_text()
        section = guide.split("## ⚙️ Permissions\n", 1)[1].split("\n## ", 1)[0]
        text = " ".join(section.split())
        for distinction in ("VM is an intended monitoring target",
                            "Keep intentionally restricted access unchanged",
                            "do not widen the token's scope",
                            "not evidence that the guest or filesystem is unhealthy",
                            "only for intended targets", "outside backups or guest incidents",
                            "Table filters and alert suppression do not stop API polling"):
            self.assertIn(distinction, text)
        self.assertNotIn("```", section, "no copied grant or live guest probe")
        self.assertEqual((ROOT / "docs/VM_DISK_MONITORING.md").read_bytes(),
                         (ROOT / "frontend-modern/public/docs/VM_DISK_MONITORING.md").read_bytes())

    def test_intentionally_restricted_cluster_is_not_an_access_repair_recipe(self):
        trouble = (ROOT / "docs/TROUBLESHOOTING.md").read_text()
        section = trouble.split("### Check Permissions (Proxmox)\n", 1)[1].split("\n### ", 1)[0]
        text = " ".join(section.split())
        for distinction in ("intentional access boundary", "no per-node include/exclude",
                            "department-scoped token restricted to its intended nodes",
                            "do not grant access to other departments",
                            "Table filters and alert suppression do not stop API polling",
                            "does not limit discovery to that member",
                            "unavailable, not evidence that those nodes are down or unhealthy"):
            self.assertIn(distinction, text)
        self.assertNotIn("```", section, "inspect existing denials, not another live probe")
        self.assertEqual((ROOT / "docs/TROUBLESHOOTING.md").read_bytes(),
                         (ROOT / "frontend-modern/public/docs/TROUBLESHOOTING.md").read_bytes())

    def test_replication_help_uses_existing_row_details_not_backup_commands(self):
        trouble = (ROOT / "docs/TROUBLESHOOTING.md").read_text()
        section = trouble.split("#### Replication jobs are Pending, stale or missing\n", 1)[1].split("\n#### ", 1)[0]
        text = " ".join(section.split())
        self.assertNotIn("```", section)
        table = (ROOT / "frontend-modern/src/features/proxmox/ProxmoxReplicationTable.tsx").read_text()
        # Tie the help's expansion and privacy-safe observation fields to the
        # actual surface, not a speculative job API or native recovery proof.
        self.assertIn("PlatformResourceDetailToggleButton", table)
        for label in ("Guest", "Job", "Route", "Last sync", "Next sync", "Duration", "Failures"):
            with self.subTest(label=label):
                self.assertIn(f"**{label}**", section)
                # The expansion is a record drawer of shared detail rows; its
                # sections and rows carry the labels the help names.
                if label == "Next sync":
                    # A stale or retained snapshot shows the previously scheduled time,
                    # not a prediction or proof that the run was missed.
                    self.assertRegex(
                        table,
                        r"makeDetailRow\(\s*unconfirmed && next\.temporal === 'past' \? 'Last scheduled sync' : 'Next sync'",
                    )
                    self.assertRegex(
                        table, r"<PlatformSortableTableHead[^>]*>\s*\{layout\(\) === 'compact' \? 'Next' : 'Next sync'\}"
                    )
                    continue
                self.assertRegex(
                    table,
                    rf"(?:>{label}</(?:dt|TableHead)>|makeDetailRow\(\s*'{label}'|label: '{label}')",
                )
        for phrase in ("not PBS backups", "unknown, not an empty healthy result",
                       "does not establish lifecycle or polling recovery",
                       "do not repeat a restart, reboot or update", "widen token permissions",
                       "consistent placeholders", "VM_DISK_MONITORING.md#backup-safety"):
            self.assertIn(phrase, text)
        faq = (ROOT / "docs/FAQ.md").read_text()
        self.assertIn("TROUBLESHOOTING.md#replication-jobs-are-pending-stale-or-missing", faq)
        for name in ("FAQ.md", "TROUBLESHOOTING.md"):
            self.assertEqual((ROOT / "docs" / name).read_bytes(),
                             (ROOT / "frontend-modern/public/docs" / name).read_bytes())

    def test_replication_help_uses_server_anchored_relative_time(self):
        trouble = (ROOT / "docs/TROUBLESHOOTING.md").read_text(encoding="utf-8")
        section = trouble.split(
            "#### Replication jobs are Pending, stale or missing\n", 1
        )[1].split("\n#### ", 1)[0]
        text = " ".join(section.split())
        table = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxReplicationTable.tsx"
        ).read_text(encoding="utf-8")
        clock_src = (
            ROOT / "frontend-modern/src/utils/relativeTimeClock.ts"
        ).read_text(encoding="utf-8")

        self.assertIn("import { useRelativeTimeNow } from '@/utils/relativeTimeClock';", table)
        self.assertIn("useRelativeTimeNow()", table)
        for marker in (
            "export function getServerNow()",
            "export function observeServerDateHeader(",
            "export function observeServerClockSample(",
        ):
            with self.subTest(source="relativeTimeClock.ts", marker=marker):
                self.assertIn(marker, clock_src)

        self.assertNotIn("browser clock advancing", text)
        for phrase in (
            "advancing server-anchored time, not evidence of a new poll",
            "Ages and countdowns follow the Pulse server's clock, so a wrong clock on your computer does not make a sync look overdue.",
        ):
            with self.subTest(doc="TROUBLESHOOTING.md", phrase=phrase):
                self.assertIn(phrase, text)
        self.assertEqual(
            (ROOT / "docs/TROUBLESHOOTING.md").read_bytes(),
            (ROOT / "frontend-modern/public/docs/TROUBLESHOOTING.md").read_bytes(),
        )

    def test_multi_installation_help_is_mirrored_and_keeps_cosmetic_names_separate(self):
        for name in ("CONFIGURATION.md", "TROUBLESHOOTING.md", "PBS.md"):
            with self.subTest(guide=name):
                self.assertEqual((ROOT / "docs" / name).read_bytes(),
                                 (ROOT / "frontend-modern/public/docs" / name).read_bytes())
        config = (ROOT / "docs/CONFIGURATION.md").read_text()
        section = config.split("### Multiple Proxmox installations\n", 1)[1].split("\n### ", 1)[0]
        text = " ".join(section.split())
        self.assertIn("intended to monitor multiple Proxmox clusters and standalone nodes", text)
        self.assertIn("matching name or VMID alone does not identify the same resource", text)
        self.assertIn("repairs incorrect attribution", text)
        self.assertIn("TROUBLESHOOTING.md#monitoring-is-mixed-between-proxmox-installations", text)
        # Static evidence of existing multi-instance intent, not native recovery.
        helpers = (ROOT / "internal/monitoring/monitor_helpers.go").read_text()
        self.assertIn('fmt.Sprintf("%s:%s:%d", instanceName, node, vmid)', helpers)
        collector = (ROOT / "internal/monitoring/monitor_backups.go").read_text()
        self.assertIn("vm.Instance() == instanceName", collector)
        self.assertIn("ct.Instance() == instanceName", collector)
        # Catch-up must use the same connection scope even before the registry
        # has published the guest. The state snapshot owns that decision now.
        self.assertIn("state.GetSnapshotIfGuestForInstance(instanceName)", collector)
        state = (ROOT / "internal/models/state_snapshot.go").read_text()
        signature = "func (s *State) GetSnapshotIfGuestForInstance("
        self.assertIn(signature, state)
        fallback = state.split(signature, 1)[1].split("\n}", 1)[0]
        self.assertIn("s.VMs[i].Instance == instance", fallback)
        self.assertIn("s.Containers[i].Instance == instance", fallback)

    def test_cross_installation_comparison_uses_existing_visible_agent_evidence(self):
        trouble = (ROOT / "docs/TROUBLESHOOTING.md").read_text()
        section = trouble.split("#### Monitoring is mixed between Proxmox installations\n", 1)[1].split("\n#### ", 1)[0]
        text = " ".join(section.split())
        self.assertNotIn("```", section)
        for boundary in ("existing observations only", "One restored view does not establish",
                         "Keep actual addresses, hostnames, connection IDs and machine identities private",
                         "Do not share a full Agent Doctor report", "Do not rename production nodes",
                         "re-enrol agents", "Do not run live diagnostics, guest-agent probes"):
            self.assertIn(boundary, text)
        model = (ROOT / "frontend-modern/src/components/Settings/infrastructureAgentUpdateCommandsModel.ts").read_text()
        for field in ("Connection: ${connection.id}", "Hostname: ${connection.agentIdentity.hostname}"):
            self.assertIn(field, model)
        page = (ROOT / "frontend-modern/src/components/Settings/InfrastructureAgentDoctorPage.tsx").read_text()
        for label in ("Identity evidence", "Last seen", "Healthy"):
            self.assertIn(label, page)

    def test_shipped_help_matches_source(self):
        self.assertEqual((ROOT / "docs" / GUIDE).read_bytes(),
                         (ROOT / "frontend-modern/public/docs" / GUIDE).read_bytes())

    def test_explains_actual_server_collection_not_guest_agent_readings(self):
        section = backup_section()
        for phrase in ("server collects PVE backup inventory", "saved Proxmox API",
                       "storage-content requests", "Guest-agent disk readings are not backup inventory",
                       "online nodes", "queryable storage", "backup content"):
            self.assertIn(phrase, section)
        collector = (ROOT / "internal/monitoring/monitor_backups.go").read_text()
        for operation in ("client.GetStorage(ctx, node.Node)",
                          "client.GetStorageContent(ctx, node.Node, storage.Storage)",
                          'nodeEffectiveStatus[node.Node] != "online"',
                          'strings.Contains(storage.Content, "backup")',
                          "storageContentQueryable(storage)"):
            self.assertIn(operation, collector)

    def test_no_destructive_reenrolment_or_blanket_acl_recipe(self):
        section = backup_section()
        shell = "\n".join(re.findall(r"```(?:bash|sh)\n(.*?)```", section, re.DOTALL))
        self.assertNotRegex(shell, r"\brm\b|aclmod|--enable-proxmox|systemctl\s+restart")
        normalised = " ".join(section.split())
        self.assertIn("Do not delete the monitored node, remove registration state or rerun setup", normalised)
        self.assertIn("Setup can rotate an existing API token", normalised)
        for item in ("connection", "credentials", "registration state", "backup/history data"):
            self.assertIn(item, normalised)
        setup = (ROOT / "internal/hostagent/proxmox_setup.go").read_text()
        self.assertIn("rotating token in place", setup)
        self.assertIn('"token", "remove", proxmoxUserPVE, tokenName', setup)

    def test_permissions_are_endpoint_specific_and_keep_privilege_separation(self):
        section = " ".join(backup_section().split())
        for phrase in ("actual rejected endpoint", "installed PVE version",
                       "both user and token ACLs", "scope and inheritance",
                       "Audit-only inventory access does not establish access",
                       "Do not apply blanket storage-administrator ACLs",
                       "disable privilege separation", "administrator token as a test"):
            self.assertIn(phrase, section)
        self.assertIn("TROUBLESHOOTING.md#check-permissions-proxmox", section)

    def test_preserves_source_freshness_and_backup_safety_distinctions(self):
        section = " ".join(backup_section().split())
        for phrase in ("node, storage, guest type/ID and time", "Proxmox → Backups → By date",
                       "Coverage posture is a different reading", "distinct sources",
                       "failed, unavailable or partial read is not an empty inventory",
                       "Keep connection/agent liveness separate from backup collection freshness",
                       "existing collection timestamps where available",
                       "OK task does not prove guest thaw", "Do not run another backup or restore",
                       "outside backups", "without manual guest-agent probes",
                       "Keep token secrets, full ACL listings and private infrastructure details"):
            self.assertIn(phrase, section)
        for target in ("PBS.md#data-source-indicator", "RECOVERY.md#missing-or-inconsistent-evidence",
                       "VM_DISK_MONITORING.md#backup-safety", "TROUBLESHOOTING.md#-getting-help"):
            self.assertIn(target, section)
        safety = (ROOT / "docs/VM_DISK_MONITORING.md").read_text()
        self.assertIn("every filesystem covered by the backup", safety)
        self.assertIn("Pulse monitoring and alerts are unavailable", safety)


class LegacySensorCleanupDocsTest(unittest.TestCase):
    """Exercise the copied invocation only, never the real host cleanup helper."""

    def section(self):
        return (ROOT / "docs/TEMPERATURE_MONITORING.md").read_text().split(
            "## Legacy Cleanup (If Upgrading)\n", 1
        )[1]

    def invocation(self):
        commands = re.findall(r"```bash\n(.*?)```", self.section(), re.DOTALL)
        invocations = [c for c in commands if c.lstrip().startswith('bash ')]
        self.assertEqual(len(invocations), 1, "one deliberate local cleanup only")
        return invocations[0]

    def test_copied_cleanup_is_one_local_preserving_action(self):
        command = self.invocation()
        self.assertNotRegex(command, r"--purge|--remove-proxmox-access|--ssh-known-hosts|\|\||;")
        with tempfile.TemporaryDirectory() as temporary:
            home = Path(temporary)
            private = home / ".config/pulse"
            private.mkdir(parents=True)
            # Only this synthetic helper executes. No pct/systemctl/SSH or
            # credential operation is available through it.
            helper = private / "sensor-proxy-uninstall.sh"
            helper.write_text('''python3 - "$@" <<'PY'
import json, os, sys
from pathlib import Path
Path(os.environ['CALLS']).write_text(json.dumps(sys.argv[1:]))
sys.exit(int(os.environ['HELPER_EXIT']))
PY
''')
            witness = home / "preserved-config-and-log"
            witness.write_text("unchanged synthetic recovery evidence\n")
            calls = home / "calls.json"
            for status in (0, 29):
                with self.subTest(status=status):
                    calls.unlink(missing_ok=True)
                    result = subprocess.run(
                        ["bash", "-c", command], text=True, capture_output=True, timeout=10,
                        env=dict(os.environ, HOME=str(home), CALLS=str(calls), HELPER_EXIT=str(status)),
                    )
                    self.assertEqual(result.returncode, status, result.stdout + result.stderr)
                    self.assertEqual(json.loads(calls.read_text()), ["--uninstall", "--local-only"])
                    self.assertEqual(witness.read_text(), "unchanged synthetic recovery evidence\n")

    def test_disruption_and_failed_operations_are_not_hidden_by_local_only(self):
        text = " ".join(self.section().split())
        for phrase in ("disruptive maintenance, not a diagnostic or a dry run",
                       "stop and start running LXCs", "including the Pulse container",
                       "does not restrict cleanup to one container", "every affected LXC",
                       "backup, restore or migration", "shut down the affected LXCs",
                       "independent monitoring", "private backups", "marked SSH keys",
                       "exit zero or its completion message is not proof",
                       "no automatic rollback", "recorded active before maintenance"):
            self.assertIn(phrase, text)
        helper = (ROOT / "scripts/uninstall-sensor-proxy.sh").read_text()
        for fact in ('timeout --kill-after=1s 30 pct stop "$ctid"',
                     'timeout --kill-after=1s 30 pct start "$ctid"',
                     'if ! cleanup_sensor_proxy_lines_in_conf "$conf"; then',
                     'if ! disable_legacy_units; then',
                     'if (( container_cleanup_status != 0 )); then'):
            self.assertIn(fact, helper)
        # The current helper now returns failures rather than hiding them.
        # Keep the guide's stop-on-unknown boundary tied to that repair, not
        # the superseded permissive systemctl adapter.
        self.assertNotIn('systemctl "$@" >/dev/null 2>&1 || true', helper)

    def test_preserves_credentials_and_explains_remote_cleanup_scope(self):
        text = " ".join(self.section().split())
        for phrase in ("preserves persisted proxy state, configuration, logs and its service account",
                       "current connection may still use", "Neither is required to stop",
                       "not re-add nodes or rerun setup", "not a cluster-wide uninstall",
                       "stop on a warning, failed check or unknown state",
                       "unrelated configuration and SSH access remain intact"):
            self.assertIn(phrase, text)
        helper = (ROOT / "scripts/uninstall-sensor-proxy.sh").read_text()
        for fact in ("PURGE=false", "REMOVE_PROXMOX_ACCESS=false", 'if [[ "$PURGE" == "true" ]]',
                     'if [[ "$REMOVE_PROXMOX_ACCESS" != "true" ]]'):
            self.assertIn(fact, helper)
        self.assertEqual((ROOT / "docs/TEMPERATURE_MONITORING.md").read_bytes(),
                         (ROOT / "frontend-modern/public/docs/TEMPERATURE_MONITORING.md").read_bytes())

    def test_temperature_help_matches_agent_lease_and_ssh_backoff_runtime(self):
        doc = " ".join((ROOT / "docs/TEMPERATURE_MONITORING.md").read_text(encoding="utf-8").split())
        for phrase in (
            "SMART-only agent reports",
            "A temperature is current only while its agent keeps reporting.",
            "6 times its reporting interval (at least 60 seconds, at most 10 minutes)",
            "Pulse stops using its last sensor reading for live views, alerts and History",
            "linked Agent ID first",
            "never borrows sensors from a same-named node on another connection",
            "only right before `ssh` actually runs, and only once per target host",
            "No warning is logged when no SSH key is configured",
            "`PULSE_DEV_ALLOW_CONTAINER_SSH=true`",
            "SSH temperature reads stop after 10 seconds, or sooner when the Proxmox poll's own time limit is nearer",
            "skipped when that poll has already run out of time",
            "the same ten-second overall bound Pulse uses",
            "--kill-after=2s 10s",
            "1 MiB output limit",
            "`~/.ssh/known_hosts_sensors`",
            "starting at 30 seconds up to 15 minutes",
            "hold at the 30-second floor",
            "clears per-host SSH and host-key backoff automatically on the next poll cycle",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        host_temps = (ROOT / "internal/monitoring/host_agent_temps.go").read_text(encoding="utf-8")
        monitor_go = (ROOT / "internal/monitoring/monitor.go").read_text(encoding="utf-8")
        temp_go = (ROOT / "internal/monitoring/temperature.go").read_text(encoding="utf-8")

        for marker in (
            "hasUsableSMARTTemperature",
            "carriedTemperatureOutlivesAgentLease",
            "hostAgentReportCurrent(agentStatus.LastSeen",
            "otherProxmoxNodeHasName",
        ):
            self.assertIn(marker, host_temps)
        for marker in (
            "hostOfflineGraceMultiplier       = 6",
            "hostMinimumHealthWindow          = 60 * time.Second",
            "hostMaximumHealthWindow          = 10 * time.Minute",
        ):
            self.assertIn(marker, monitor_go)
        for marker in (
            "const maxTemperatureCommandOutputSize = 1 << 20",
            "const defaultSSHCommandTimeout = 15 * time.Second",
            "temperatureSSHFailureInitialBackoff = 30 * time.Second",
            "temperatureSSHFailureMaxBackoff     = 15 * time.Minute",
            "resetSSHFailuresOnKeyChange",
            "known_hosts_sensors",
            "tc.noteContainerSSHUse(host)",
            "PULSE_DEV_ALLOW_CONTAINER_SSH",
        ):
            self.assertIn(marker, temp_go)

        # Both server callers bound the read by their own context, so the
        # collector's 15-second default never applies; Help names the real cap.
        node_helpers = (ROOT / "internal/monitoring/monitor_polling_node_helpers.go").read_text(encoding="utf-8")
        for marker in (
            "const nodeTemperatureSSHTimeout = 10 * time.Second",
            "if !skipSSHCollection && ctx.Err() == nil {",
            "context.WithTimeout(ctx, nodeTemperatureSSHTimeout)",
        ):
            self.assertIn(marker, node_helpers)
        self.assertIn("if _, hasDeadline := ctx.Deadline(); hasDeadline {", temp_go)

    def test_temperature_and_agent_security_docs_match_cluster_peer_ssh_runtime(self):
        cluster_src = (ROOT / "internal/hostagent/cluster_sensors.go").read_text(encoding="utf-8")
        host_temps = (ROOT / "internal/monitoring/host_agent_temps.go").read_text(encoding="utf-8")
        monitor_agents = (ROOT / "internal/monitoring/monitor_agents.go").read_text(encoding="utf-8")

        for marker in (
            "clusterSensorsPerPeerTimeout = 8 * time.Second",
            "clusterSensorsTotalBudget    = 15 * time.Second",
            "a.cfg.DisableClusterPeerSensors",
            '"/root/.ssh/id_ed25519"',
            '"/root/.ssh/id_rsa"',
            '"StrictHostKeyChecking=no"',
            '"UserKnownHostsFile=/dev/null"',
            "result.Native = nil",
            "clusterPeerFailureWarnInterval = time.Hour",
            'clusterPeerFailureAuth    = "authentication refused"',
            'clusterPeerFailureTimeout = "timed out"',
            'clusterPeerFailureConnect = "connection failed"',
            'args = append(args, "-i", keyPath)',
        ):
            self.assertIn(marker, cluster_src)
        for marker in (
            "m.nodeHasProvenViewInConnection(node, reporterInstance)",
            "hostAgentReportCurrent(candidates[i].updatedAt, reporter.IntervalSeconds(), now)",
        ):
            self.assertIn(marker, host_temps)
        for marker in (
            'm.clusterSensorsCache[reporterID+"\\x00"+nodeName]',
            "now.Sub(entry.updatedAt) > hostMaximumHealthWindow",
        ):
            self.assertIn(marker, monitor_agents)

        temp_doc = " ".join(
            (ROOT / "docs/TEMPERATURE_MONITORING.md").read_text(encoding="utf-8").split()
        )
        self.assertEqual(
            (ROOT / "docs/TEMPERATURE_MONITORING.md").read_bytes(),
            (ROOT / "frontend-modern/public/docs/TEMPERATURE_MONITORING.md").read_bytes(),
        )
        self.assertNotIn("reports temperatures locally with no SSH keys needed", temp_doc)
        for phrase in (
            "pvesh get /cluster/status --output-format json",
            "/root/.ssh/id_ed25519",
            "/root/.ssh/id_rsa",
            "Each of `/root/.ssh/id_ed25519` and `/root/.ssh/id_rsa` that exists is offered",
            "8-second per-peer timeout and a 15-second total budget",
            "`authentication refused`, `timed out`, or `connection failed`",
            "logged at debug level for the next hour",
            "Output returned by the peer is not written to the log",
            "StrictHostKeyChecking=no",
            "UserKnownHostsFile=/dev/null",
            "`--disable-cluster-peer-sensors`",
            "`PULSE_DISABLE_CLUSTER_PEER_SENSORS=true`",
            "cannot be changed by a centralized agent profile",
            "The agent that sent it must still be reporting",
            "linked to a node that Pulse has confirmed is in the same cluster",
            "An agent that is not linked to a node never supplies peer temperatures.",
        ):
            with self.subTest(doc="TEMPERATURE_MONITORING.md", phrase=phrase):
                self.assertIn(phrase, temp_doc)

        agent_sec = " ".join(
            (ROOT / "docs/AGENT_SECURITY.md").read_text(encoding="utf-8").split()
        )
        self.assertEqual(
            (ROOT / "docs/AGENT_SECURITY.md").read_bytes(),
            (ROOT / "frontend-modern/public/docs/AGENT_SECURITY.md").read_bytes(),
        )
        for phrase in (
            "discovers online sibling cluster nodes through `pvesh get /cluster/status`",
            "each of `/root/.ssh/id_ed25519` and `/root/.ssh/id_rsa` that exists",
            "never log the peer's output",
            "`StrictHostKeyChecking=no` and `UserKnownHostsFile=/dev/null`",
            "8 seconds per peer and 15 seconds total",
            "`--disable-cluster-peer-sensors`",
            "`PULSE_DISABLE_CLUSTER_PEER_SENSORS=true`",
            "TEMPERATURE_MONITORING.md#proxmox-cluster-peer-sensor-collection",
        ):
            with self.subTest(doc="AGENT_SECURITY.md", phrase=phrase):
                self.assertIn(phrase, agent_sec)


ZFS_DOC = ROOT / "docs/ZFS_MONITORING.md"


class ZFSMonitoringDocsTest(unittest.TestCase):
    """Keep the existing pool guide passive and scoped, not a native ZFS proof."""

    def text(self):
        return " ".join(ZFS_DOC.read_text(encoding="utf-8").split())

    def test_shipped_zfs_guide_matches_source(self):
        self.assertEqual(ZFS_DOC.read_bytes(),
                         (ROOT / "frontend-modern/public/docs/ZFS_MONITORING.md").read_bytes())

    def test_zfs_permissions_use_the_configured_privilege_separated_token(self):
        text = self.text()
        for distinction in ("user, realm and token ID actually configured",
                            "intersection of user and token permissions",
                            "user-only permission listing does not test Pulse's token",
                            "both scoped ACLs and inherited permissions",
                            "TROUBLESHOOTING.md#check-permissions-proxmox"):
            self.assertIn(distinction, text)
        for boundary in ("Do not grant a role across all nodes",
                         "disable privilege separation", "administrator token",
                         "rerun setup", "maintenance window"):
            self.assertIn(boundary, text)

    def test_zfs_guide_has_no_permission_or_recovery_mutation_recipe(self):
        text = ZFS_DOC.read_text()
        fenced = re.findall(r"```(?:bash|sh)\n(.*?)```", text, re.DOTALL)
        inline = re.findall(r"(?<!`)`([^`\n]+)`(?!`)", text)
        commands = "\n".join(fenced + inline)
        self.assertNotRegex(commands, r"\bpveum\b|aclmod|--privsep|\bsudo\b|"
                                      r"systemctl\s+(?:restart|stop)|"
                                      r"zpool\s+(?:scrub|clear|export|import|replace)")

    def test_zfs_help_keeps_row_capacity_health_and_inventory_distinct(self):
        text = self.text()
        for distinction in ("No storage row", "Storage row present, pool health absent",
                            "Pool health disagrees", "capacity/usage is a separate reading",
                            "missing health is **unknown**, not `ONLINE`",
                            "capacity view does not resolve a pool-health failure",
                            "Agent capacity or dataset readings do not prove the API token",
                            "Datacenter → Storage", "intentionally unregistered pool"):
            self.assertIn(distinction, text)
        # These are inspected collection paths, not permission or appliance acceptance.
        client = (ROOT / "pkg/proxmox/client.go").read_text()
        for endpoint in ('"/nodes/%s/disks/zfs"', '"/nodes/%s/disks/zfs/%s"'):
            self.assertIn(endpoint, client)

    def test_zfs_comparison_keeps_source_identity_and_freshness(self):
        text = self.text()
        for distinction in ("Proxmox installation, node, configured storage and backing pool",
                            "Repeated storage or pool names on different nodes are not one identity",
                            "Use the existing configuration and observations",
                            "last successful collection time",
                            "retained value is not proof of a fresh read",
                            "Keep established native ZFS health checks meanwhile"):
            self.assertIn(distinction, text)

    def test_zfs_logs_reuse_containing_reader_on_the_actual_pulse_host(self):
        text = self.text()
        self.assertNotRegex(ZFS_DOC.read_text(), r"journalctl[^\n]*\|")
        for distinction in ("TROUBLESHOOTING.md#inspect-notification-logs",
                            "original time window", "read inside that container, not the Proxmox host",
                            "for Docker, use the container reader",
                            "matching partial line can mask a failed read",
                            "empty search does not prove collection succeeded",
                            "Do not restart Pulse, enable Debug or run diagnostics"):
            self.assertIn(distinction, text)

    def test_zfs_report_preserves_private_evidence_and_existing_setup(self):
        text = self.text()
        for boundary in ("do not register a pool, rename storage or recreate a connection",
                         "Do not scrub, export/import, clear errors or replace a device",
                         "failing surface (row, capacity, pool health or dataset inventory)",
                         "collection path (API or agent)", "consistent aliases",
                         "token secrets, full permission listings, raw logs",
                         "private paths or serial numbers out of the public thread"):
            self.assertIn(boundary, text)

    def test_zfs_truenas_link_drawer_label_and_alert_states_match_source(self):
        text = self.text()
        self.assertIn("[TrueNAS SCALE and CORE](TRUENAS.md)", text)
        self.assertNotIn("CONFIGURATION.md#truenas", text)
        self.assertIn("expand **Details** and check the **Storage** section", text)
        for state in ("`DEGRADED`", "`FAULTED`", "`OFFLINE`", "`REMOVED`", "`UNAVAIL`", "`SUSPENDED`"):
            with self.subTest(state=state):
                self.assertIn(state, text)
        self.assertIn("individual ZFS device `DEGRADED`", text)
        self.assertIn("individual ZFS device in any non-healthy state other than `DEGRADED`", text)
        drawer = (ROOT / "frontend-modern/src/components/Workloads/NodeDrawerOverview.tsx").read_text(encoding="utf-8")
        self.assertIn('title="Details"', drawer)
        self.assertIn("label: 'Storage'", drawer)
        topology = (ROOT / "internal/storagehealth/topology.go").read_text(encoding="utf-8")
        self.assertIn('case "FAULTED", "OFFLINE", "REMOVED", "UNAVAIL", "SUSPENDED":', topology)
        health = (ROOT / "internal/alerts/health_assessment.go").read_text(encoding="utf-8")
        self.assertIn('addReason("zfs_device_state", storagehealth.RiskWarning', health)
        self.assertIn('addReason("zfs_device_state", storagehealth.RiskCritical', health)


RECOVERY_DOC = ROOT / "docs/RECOVERY.md"


class RecoveryPartialReadHelpDocsTest(unittest.TestCase):
    """Keep RECOVERY.md aligned with Proxmox Backups partial-read, unread-source, and undated UI."""

    heading = "### Partial reads, unread sources and undated entries\n"

    def section(self):
        text = RECOVERY_DOC.read_text(encoding="utf-8")
        self.assertEqual(text.count(self.heading), 1)
        body = text.split(self.heading, 1)[1].split("\n## ", 1)[0]
        return " ".join(body.split())

    def test_shipped_recovery_guide_matches_source(self):
        self.assertEqual(
            RECOVERY_DOC.read_bytes(),
            (ROOT / "frontend-modern/public/docs/RECOVERY.md").read_bytes(),
        )

    def test_partial_read_notices_and_scoped_retries_match_backups_ui(self):
        text = self.section()
        table = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxBackupsTable.tsx"
        ).read_text(encoding="utf-8")
        for label in (
            "Guest protection not assessed",
            "Workload coverage unavailable",
            "Guest matching not assessed",
            "Retry Proxmox workloads",
            "Retry backup server details",
            "Backup inventory is incomplete",
        ):
            with self.subTest(label=label):
                self.assertIn(f"**{label}**", text)
                self.assertIn(label, table)
        for label in ("Retry PVE inventory", "Retry PBS inventory"):
            self.assertIn(f"**{label}**", text)
        self.assertIn("`Retry ${label} inventory`", table)
        self.assertIn("rather than calling them unmatched", text)
        self.assertIn("does not run a backup", text)

    def test_unread_source_attribution_separates_denials_from_reachability(self):
        text = self.section()
        unread = (
            ROOT / "frontend-modern/src/features/proxmox/proxmoxBackupUnreadSources.ts"
        ).read_text(encoding="utf-8")
        table = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxBackupsTable.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn("**Backup list incomplete**", text)
        self.assertIn("Backup list incomplete", table)
        for phrase in (
            "Pulse does not have permission to read",
            "Pulse cannot read",
            "PVE connection",
            "PBS connection",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(f"**{phrase}**", text)
                self.assertIn(phrase, unread)
        self.assertIn("even when only one reader is configured", text)
        self.assertIn("without widening unrelated access", text)
        self.assertIn("healthy namesake", text)

    def test_undated_entries_under_day_filter_match_backups_ui(self):
        text = self.section()
        table = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxBackupsTable.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn("unknown dates are hidden", text)
        self.assertIn("**No restore points listed for**", text)
        self.assertIn("**Clear day**", text)
        self.assertIn("**Unknown date**", text)
        self.assertIn("while keeping your search and other filters", text)
        self.assertIn("unknown dates are hidden", table)
        self.assertIn("Clear day", table)
        self.assertIn("No restore points ${qualifyRestorePointCounts() || undatedEntryCount() > 0 ? 'listed for' : 'from'}", table)


class ProxmoxReplicationFreshnessHelpDocsTest(unittest.TestCase):
    """Keep RECOVERY.md and API.md aligned with Proxmox replication stale UI and /api/replication/jobs."""

    heading = "## Proxmox replication freshness\n"

    def section(self):
        text = RECOVERY_DOC.read_text(encoding="utf-8")
        self.assertEqual(text.count(self.heading), 1)
        body = text.split(self.heading, 1)[1].split("\n## ", 1)[0]
        return " ".join(body.split())

    def test_recovery_where_to_look_links_proxmox_replication_freshness(self):
        text = RECOVERY_DOC.read_text(encoding="utf-8")
        where = text.split("## Where to look\n", 1)[1].split("\n## ", 1)[0]
        self.assertIn("**Proxmox → Replication** (`/proxmox/replication`)", where)
        self.assertIn("(#proxmox-replication-freshness)", where)
        self.assertEqual(
            RECOVERY_DOC.read_bytes(),
            (ROOT / "frontend-modern/public/docs/RECOVERY.md").read_bytes(),
        )

    def test_replication_freshness_help_matches_table_and_drawer_ui(self):
        text = self.section()
        table = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxReplicationTable.tsx"
        ).read_text(encoding="utf-8")
        for label in (
            "Healthy",
            "Stale",
            "Stale data",
            "Failed",
            "Pending",
            "Unknown",
            "Disabled",
            "Last reported",
            "Last polled",
        ):
            with self.subTest(label=label):
                self.assertIn(f"**{label}**", text)
                self.assertIn(f"'{label}'", table)
        self.assertIn("staleNotice ? 'stale' : 'healthy'", table)
        self.assertIn("data-replication-stale-cue", table)
        self.assertIn("data-testid=\"replication-job-stale-notice\"", table)
        self.assertIn("makeDetailRow('Last reported', 'Healthy'", table)
        self.assertIn("makeDetailRow('Last polled', polledText", table)
        self.assertIn("unconfirmed && next.temporal === 'past' ? 'Last scheduled sync' : 'Next sync'", table)
        self.assertIn("`${next.text} (last read)`", table)
        for phrase in (
            "/api/replication/jobs",
            "not PBS backups",
            "Pulse reads the jobs from the Proxmox VE source node",
            "a job is only as fresh as that node's last reading",
            "keep that status and add the **Stale** or **Poll failed** label beside it",
            "move to the **Stale** filter",
            "**Last scheduled sync**",
            "a stale job gives no overdue warning",
            "the last good sync is no longer current evidence",
            "The warnings clear by themselves when polling resumes.",
            "VM_DISK_MONITORING.md#backup-safety",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

    def test_stale_backup_health_documents_protected_at_last_read(self):
        recovery = RECOVERY_DOC.read_text(encoding="utf-8")
        section = " ".join(
            recovery.split("## Stale Proxmox backup telemetry\n", 1)[1]
            .split("\n## ", 1)[0]
            .split()
        )
        strip = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxBackupsCoverageStrip.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn('tone="retained"\n                  label="Protected at last read"', strip)
        self.assertIn("count={retained()}", strip)
        self.assertIn("still report stay in the green **Protected** row", section)
        self.assertIn("**Protected at last read**", section)
        self.assertIn("The old backups, jobs and counts are history, not proof of current protection.", section)
        self.assertEqual(
            RECOVERY_DOC.read_bytes(),
            (ROOT / "frontend-modern/public/docs/RECOVERY.md").read_bytes(),
        )

    def test_backup_jobs_help_distinguishes_empty_incomplete_and_unavailable_24h_history(self):
        recovery = RECOVERY_DOC.read_text(encoding="utf-8")
        section = " ".join(
            recovery.split("## Why Proxmox backup counts differ\n", 1)[1]
            .split("\n### ", 1)[0]
            .split()
        )
        card = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxBackupJobsCard.tsx"
        ).read_text(encoding="utf-8")
        for label in (
            "No jobs recorded",
            "No outcomes observed",
            "incomplete data",
            "Last 24h unavailable",
            "History unavailable",
            "Retry backup jobs",
        ):
            with self.subTest(label=label):
                self.assertIn(label, card)
                self.assertIn(f"**{label}**", section)
        self.assertIn("rather than a green zero or success badge", section)
        self.assertIn("does not assert that no backup ran", section)
        self.assertEqual(
            RECOVERY_DOC.read_bytes(),
            (ROOT / "frontend-modern/public/docs/RECOVERY.md").read_bytes(),
        )

    def test_api_reference_documents_replication_jobs_contract(self):
        api_doc = (ROOT / "docs/API.md").read_text(encoding="utf-8")
        self.assertEqual(
            api_doc.encode("utf-8"),
            (ROOT / "frontend-modern/public/docs/API.md").read_bytes(),
        )
        section = api_doc.split("### Proxmox Replication Jobs\n", 1)[1].split("\n---", 1)[0]
        handler = (ROOT / "internal/api/replication.go").read_text(encoding="utf-8")
        model = (ROOT / "internal/models/models.go").read_text(encoding="utf-8")
        self.assertIn("GET /api/replication/jobs", section)
        self.assertIn("monitoring:read", section)
        self.assertIn('r.mux.HandleFunc("/api/replication/jobs"', handler)
        self.assertIn("config.ScopeMonitoringRead", handler)
        for param in ("platform", "instance", "guest"):
            with self.subTest(param=param):
                self.assertIn(f"`{param}`", section)
                self.assertIn(f'query.Get("{param}")', handler)
        self.assertIn('case "proxmox", "proxmox-pve", "pve":', handler)
        self.assertIn("unknown platform token returns an empty `data` list", " ".join(section.split()))
        self.assertIn('`lastPolled`', section)
        self.assertIn('`json:"lastPolled"`', model)
        self.assertIn("no per-job source-health envelope", " ".join(section.split()))


if __name__ == "__main__":
    unittest.main()
