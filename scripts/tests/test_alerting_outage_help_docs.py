#!/usr/bin/env python3
"""Verify the shipped Alerting outage-detection Help matches live runtime signals.

Binds in-app ALERTING.md to the actual Prometheus metrics, agent report routes,
History source labels, and shipped Help headings without touching a live server.
"""

from __future__ import annotations

from pathlib import Path
import re
import unittest


ROOT = Path(__file__).resolve().parents[2]
DOC = ROOT / "docs/ALERTING.md"
SHIPPED = ROOT / "frontend-modern/public/docs/ALERTING.md"


def outage_section() -> str:
    text = DOC.read_text(encoding="utf-8")
    marker = "## Detect an outage of Pulse itself\n"
    if marker not in text:
        raise AssertionError("missing outage-detection section in docs/ALERTING.md")
    return text.split(marker, 1)[1]


def heading_slug(title: str) -> str:
    slug = title.strip().lower()
    slug = re.sub(r"[^\w\s-]", "", slug)
    return re.sub(r"\s+", "-", slug).strip("-")


class AlertingOutageHelpDocsTest(unittest.TestCase):
    def test_shipped_copy_matches_source(self):
        self.assertEqual(DOC.read_bytes(), SHIPPED.read_bytes())

    def test_distinguishes_device_history_machines_and_docker_reports(self):
        section = " ".join(outage_section().split())
        history_model = (
            ROOT / "frontend-modern/src/components/shared/historyChartModel.ts"
        ).read_text(encoding="utf-8")
        machine_model = (
            ROOT / "frontend-modern/src/features/standalone/agentMachineTableModel.ts"
        ).read_text(encoding="utf-8")
        machines_table = (
            ROOT / "frontend-modern/src/features/standalone/AgentsMachinesTable.tsx"
        ).read_text(encoding="utf-8")
        agent_doc = (ROOT / "docs/UNIFIED_AGENT.md").read_text(encoding="utf-8")
        agent_mirror = (ROOT / "frontend-modern/public/docs/UNIFIED_AGENT.md").read_text(
            encoding="utf-8"
        )
        self.assertEqual(agent_doc, agent_mirror)
        agent_norm = " ".join(agent_doc.split())

        for label in ("Latest from device", "Latest recorded"):
            self.assertIn(label, history_model)
            self.assertIn(f"**{label}**", section)
        self.assertIn("label: 'Last seen'", machine_model)
        self.assertIn(
            "After an outage, an agent can still be sending readings it collected earlier.",
            machines_table,
        )
        self.assertIn(
            "title={props.column.id === 'lastSeen' ? LAST_SEEN_HELP : undefined}",
            machines_table,
        )
        self.assertIn("**Last seen**", section)
        self.assertIn(
            "For Pulse Agent machines, **Last seen** does not tell you when readings were collected. After an outage, a recent time can reflect a queued report rather than fresh collection.",
            section,
        )
        self.assertIn(
            "**Last seen** for a Pulse Agent machine does not tell you when readings were collected: after an outage, a recent time can reflect a queued report rather than fresh collection.",
            agent_norm,
        )
        self.assertIn("a new chart point alone does not prove Pulse polled again", section)
        self.assertIn("Check **Docker** hosts separately", section)
        self.assertIn("machine reports keep arriving from the same agent", section)

    def test_prometheus_scheduler_and_agent_signals_match_runtime_source(self):
        section = " ".join(outage_section().split())
        monitoring_metrics = (ROOT / "internal/monitoring/metrics.go").read_text(encoding="utf-8")
        queue_metrics = (ROOT / "internal/monitoring/poll_queue_metrics.go").read_text(encoding="utf-8")
        dead_letter_metrics = (ROOT / "internal/monitoring/poll_dead_letter_metrics.go").read_text(encoding="utf-8")
        work_progress = (ROOT / "internal/monitoring/poll_work_progress.go").read_text(encoding="utf-8")
        http_metrics = (ROOT / "internal/api/http_metrics.go").read_text(encoding="utf-8")
        routes = (ROOT / "internal/api/router_routes_registration.go").read_text(encoding="utf-8")

        for metric, source in (
            ("pulse_monitor_poll_total", monitoring_metrics),
            ("pulse_monitor_poll_last_success_timestamp", monitoring_metrics),
            ("pulse_scheduler_breaker_retry_seconds", monitoring_metrics),
            ("pulse_scheduler_queued_poll_overdue_seconds", queue_metrics),
            ("pulse_scheduler_due_poll_dispatch_idle_seconds", queue_metrics),
            ("pulse_scheduler_claimed_poll_overdue_seconds", work_progress),
            ("pulse_scheduler_dead_letter_depth", dead_letter_metrics),
            ("pulse_http_requests_total", http_metrics),
        ):
            with self.subTest(metric=metric):
                self.assertIn(metric, section)
                needle = (
                    metric.removeprefix("pulse_monitor_")
                    if metric.startswith("pulse_monitor_")
                    else metric.removeprefix("pulse_http_")
                    if metric.startswith("pulse_http_")
                    else metric
                )
                self.assertIn(f'"{needle}"', source)

        for stage in ("waiting_for_slot", "running"):
            self.assertIn(f'"{stage}"', work_progress)
            self.assertIn(f'`stage="{stage}"`', section)

        for route in (
            "/api/agents/agent/report",
            "/api/agents/host/report",
            "/api/agents/docker/report",
        ):
            self.assertIn(f'"{route}"', routes)
            self.assertIn(f"`{route}`", section)

        for boundary in (
            "an absent series on an older build is not zero",
            "not that a poll ran",
            "Zero does not prove polling recovered",
            "Do not add the routes together",
            "without restarting Pulse or sending test traffic",
            "Neither alert above checks whether Pulse evaluated its alert rules",
        ):
            self.assertIn(boundary, section)

    def test_in_app_links_target_real_shipped_docs_and_headings(self):
        section = outage_section()
        links = re.findall(r"\[[^\]]+\]\(([^)]+)\)", section)
        self.assertGreaterEqual(len(links), 5)
        for target in links:
            self.assertFalse(target.startswith("http"), target)
            if target.startswith("#"):
                doc_path = SHIPPED
                fragment = target[1:]
            else:
                file_part, _, fragment = target.partition("#")
                doc_path = ROOT / "frontend-modern/public/docs" / file_part
            self.assertTrue(doc_path.is_file(), f"missing shipped doc for link {target}")
            if fragment:
                headings = re.findall(r"^#{1,6}\s+(.+)$", doc_path.read_text(encoding="utf-8"), re.M)
                slugs = {heading_slug(h) for h in headings}
                self.assertIn(fragment, slugs, f"missing anchor #{fragment} in {doc_path.name}")

    def test_recovery_severity_continuity_help_matches_dispatch_receipts(self):
        text = DOC.read_text(encoding="utf-8")
        section = " ".join(
            text.split("## Confirm recovery separately\n", 1)[1]
            .split("\n## ", 1)[0]
            .split()
        )
        dispatch = (
            ROOT / "internal/notifications/notification_dispatch.go"
        ).read_text(encoding="utf-8")
        self.assertIn("filterResolvedJobsByDeliveryReceipt(", dispatch)
        self.assertIn("notifiedLevel", dispatch)
        self.assertIn("cloned.Level = notifiedLevel", dispatch)
        for phrase in (
            "keeps the severity level from the firing notification that destination actually received",
            "stepped down from critical to warning before clearing",
            "match on the alert `ID` rather than relying on severity alone",
        ):
            self.assertIn(phrase, section)

    def test_active_alert_reevaluation_help_matches_runtime_contract(self):
        alerting_section = " ".join(outage_section().split())
        api_doc = (ROOT / "docs/API.md").read_text(encoding="utf-8")
        shipped_api_doc = (ROOT / "frontend-modern/public/docs/API.md").read_text(encoding="utf-8")
        self.assertEqual(api_doc, shipped_api_doc)

        marker = "### Active alerts\n"
        self.assertIn(marker, api_doc)
        active_alerts_section = " ".join(
            api_doc.split(marker, 1)[1].split("\n---", 1)[0].split()
        )

        alerts_handler = (ROOT / "internal/api/alerting/alerts.go").read_text(encoding="utf-8")
        alert_model = (ROOT / "internal/alerts/model.go").read_text(encoding="utf-8")
        models_go = (ROOT / "internal/models/models.go").read_text(encoding="utf-8")
        self.assertIn('case path == "active" && r.Method == http.MethodGet:', alerts_handler)
        self.assertIn("config.ScopeMonitoringRead", alerts_handler)
        self.assertIn("h.GetActiveAlerts(w, r)", alerts_handler)
        # The durable omission is exercised by
        # TestMetricStatusStaysOutOfDurableAlertSnapshots in the Go suite.
        # Here check the route, wire names, and what the Help tells operators.

        for field, source in (
            ("id", alert_model),
            ("startTime", alert_model),
            ("lastSeen", alert_model),
            ("metricStatus", alert_model),
            ("phase", models_go),
            ("value", models_go),
            ("observedAt", models_go),
            ("trigger", models_go),
            ("recovery", models_go),
            ("lastBreachAt", models_go),
        ):
            with self.subTest(field=field):
                self.assertRegex(
                    source, rf'json:"{re.escape(field)}(?:,(?:omitempty|omitzero))?"'
                )
                self.assertIn(field, active_alerts_section)

        for phase in ("breaching", "latched", "recovering"):
            with self.subTest(phase=phase):
                self.assertIn(f'"{phase}"', models_go)
                self.assertIn(f"`{phase}`", active_alerts_section)
                self.assertIn(f"`{phase}`", alerting_section)

        for phrase in (
            "GET /api/alerts/active",
            "monitoring:read",
            "both `id` and `startTime`",
            "metricStatus.observedAt",
            "metricStatus.lastBreachAt",
            "omitted from durable checkpoints",
            "do not lower thresholds or force a test alert",
        ):
            with self.subTest(alerting_phrase=phrase):
                self.assertIn(phrase, alerting_section)

        for phrase in (
            "GET /api/alerts/active",
            "monitoring:read",
            "stripped from durable alert snapshots",
            "never in a command line or URL",
            "ALERTING.md#check-whether-an-open-threshold-alert-was-reevaluated",
        ):
            with self.subTest(api_phrase=phrase):
                self.assertIn(phrase, active_alerts_section)

    def test_builtin_ceph_health_alert_help_matches_runtime_contract(self):
        text = DOC.read_text(encoding="utf-8")
        marker = "### Built-in provider health alerts\n"
        self.assertIn(marker, text)
        section = " ".join(
            text.split(marker, 1)[1].split("\n## ", 1)[0].split()
        )

        adapters = (
            ROOT / "internal/unifiedresources/adapters.go"
        ).read_text(encoding="utf-8")
        ceph_monitor = (
            ROOT / "internal/monitoring/ceph.go"
        ).read_text(encoding="utf-8")
        unified_incidents = (
            ROOT / "internal/alerts/unified_incidents.go"
        ).read_text(encoding="utf-8")

        self.assertIn("func cephHealthIncident(", adapters)
        self.assertIn('Code:                          "ceph_cluster_health"', adapters)
        self.assertIn("ConfirmationsRequired:         2", adapters)
        self.assertIn("RecoveryConfirmationsRequired: 2", adapters)
        self.assertIn('fmt.Sprintf("%s: %s", checkName, msg)', ceph_monitor)
        self.assertIn("case unifiedresources.ResourceTypeCeph", unified_incidents)

        for phrase in (
            "Alerts → Thresholds",
            "`HEALTH_WARN` opens a warning alert",
            "`HEALTH_ERR` opens a critical alert",
            "two consecutive degraded observations",
            "two consecutive `HEALTH_OK` observations",
            "active Ceph health check codes and summaries",
            "carry no resource tags",
            "Only Ceph pool capacity thresholds are configured under **Alerts → Thresholds**",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

    def test_prometheus_freshness_and_stopped_scheduler_exclusion_match_source(self):
        section = " ".join(outage_section().split())
        monitoring_metrics = (ROOT / "internal/monitoring/metrics.go").read_text(encoding="utf-8")
        queue_metrics = (ROOT / "internal/monitoring/poll_queue_metrics.go").read_text(
            encoding="utf-8"
        )

        for token in ("rememberSuccess(key K, completedAt time.Time)", "func emitPollFreshness(", "completedAt.After("):
            self.assertIn(token, monitoring_metrics)
        for token in ("func (r pollQueueRuntime) active() bool", "if !runtime.active() {"):
            self.assertIn(token, queue_metrics)

        for phrase in (
            "from one snapshot of the latest successful completion",
            "delayed older result still counts in `pulse_monitor_poll_total` without moving that completion backwards",
            "A stopped scheduler drops out of `pulse_scheduler_queued_poll_overdue_seconds` even if a blocked worker has not returned yet",
            "keep checking `pulse_scheduler_claimed_poll_overdue_seconds` for that worker",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

    def test_non_retryable_tls_and_skip_verify_boundary_match_source(self):
        text = " ".join(DOC.read_text(encoding="utf-8").split())
        failure_class = (ROOT / "internal/notifications/failure_class.go").read_text(
            encoding="utf-8"
        )
        notifications_api = (ROOT / "internal/api/alerting/notifications.go").read_text(
            encoding="utf-8"
        )

        retryable_body = failure_class.split(
            "func (class NotificationFailureClass) Retryable() bool", 1
        )[1]
        self.assertIn("NotificationFailureTLS:", retryable_body)
        self.assertIn("return false", retryable_body)
        self.assertIn(
            'summary = "TLS certificate error: check the server certificate and TLS settings"',
            notifications_api,
        )

        for phrase in (
            "TLS certificate trust, expiry, hostname, and HTTP-on-HTTPS errors stop immediately as terminal failures across email, webhook, and Apprise destinations",
            "instead of retrying across the delivery queue or SMTP retry budget",
            "Fix the server certificate or TLS settings rather than disabling verification",
            "Email and webhook destinations do not provide a Skip TLS Verify toggle",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

    def test_email_branding_help_matches_runtime_and_ui_source(self):
        text = " ".join(DOC.read_text(encoding="utf-8").split())
        email_template = (
            ROOT / "internal/notifications/email_template.go"
        ).read_text(encoding="utf-8")
        continuity = (
            ROOT / "internal/notifications/delivery_continuity.go"
        ).read_text(encoding="utf-8")
        presentation = (
            ROOT / "frontend-modern/src/utils/alertEmailPresentation.ts"
        ).read_text(encoding="utf-8")

        for token in (
            'DefaultEmailSubjectPrefix = "[Pulse Alert]"',
            'DefaultEmailBrandName = "Pulse Monitoring"',
            "MaxEmailSubjectPrefixRunes = 64",
            "MaxEmailBrandNameRunes     = 80",
            "MaxEmailFooterNoteRunes    = 240",
            "func NormalizeEmailBranding(",
            "html.EscapeString(branding.FooterNote)",
        ):
            self.assertIn(token, email_template)
        for token in ('c.SubjectPrefix = ""', 'c.BrandName = ""', 'c.FooterNote = ""'):
            self.assertIn(token, continuity)
        for token in (
            "Show advanced options",
            "Email branding & subject",
            "Subject prefix",
            "Brand name",
            "Footer note",
            "Send test email",
        ):
            self.assertIn(token, presentation)

        for phrase in (
            "expand **Show advanced options** in the email settings form to open **Email branding & subject**",
            "**Subject prefix** (up to 64 characters, default `[Pulse Alert]`)",
            "**Brand name** (up to 80 characters, default `Pulse Monitoring`)",
            "plain-text **Footer note** (up to 240 characters)",
            "HTML-escapes those fields across single, grouped, resolved, and **Send test email** messages",
            "Raw HTML and custom email template files are not supported",
            "does not change the email destination continuity fingerprint",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

    def test_saved_notification_credentials_and_auto_replay_help_match_source(self):
        text = " ".join(DOC.read_text(encoding="utf-8").split())
        saved_dest = (
            ROOT / "internal/notifications/saved_credential_destination.go"
        ).read_text(encoding="utf-8")
        notifications_api = (
            ROOT / "internal/api/alerting/notifications.go"
        ).read_text(encoding="utf-8")
        email_enhanced = (
            ROOT / "internal/notifications/email_enhanced.go"
        ).read_text(encoding="utf-8")
        queue_go = (ROOT / "internal/notifications/queue.go").read_text(encoding="utf-8")

        for token in ("func EmailConfigKeepsSMTPServer(", "func AppriseConfigKeepsServer("):
            self.assertIn(token, saved_dest)
        for token in (
            "smtpServerChangeNeedsPasswordMessage",
            "appriseServerChangeNeedsAPIKeyMessage",
        ):
            self.assertIn(token, notifications_api)
        self.assertIn("configure an SMTP server in email notification settings", email_enhanced)
        for token in (
            "autoReplayDLQWindow                           = 24 * time.Hour",
            "autoReplayDLQBatchLimit                       = 25",
            "autoReplayDLQCooldown                         = 5 * time.Minute",
        ):
            self.assertIn(token, queue_go)

        for phrase in (
            "Saved SMTP passwords and Apprise API keys are write-only and stay preserved only while editing the same destination",
            "Changing the SMTP server host or port, or turning off TLS or STARTTLS encryption on an encrypted SMTP configuration, requires entering the SMTP password again",
            "Changing the Apprise server origin or turning off its certificate check requires entering the Apprise API key again",
            "blank SMTP server host is refused as a configuration error instead of dialing loopback",
            "automatically re-queues up to 25 recent (24-hour) retryable retained failures for that destination once, subject to a five-minute cooldown per destination",
            "Authentication, configuration, rejected, and TLS failures, edited destinations, rehearsals, and deliveries older than 24 hours are not automatically re-queued, and a successful **Test** send does not trigger this recovery",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

    def test_platform_alert_table_staleness_and_metrics_data_flow_match_source(self):
        section = " ".join(outage_section().split())
        platform_table = (
            ROOT / "frontend-modern/src/features/platformPage/PlatformAlertsTable.tsx"
        ).read_text(encoding="utf-8")
        staleness = (
            ROOT / "frontend-modern/src/features/platformPage/resourceStaleness.ts"
        ).read_text(encoding="utf-8")
        docker_alerts = (
            ROOT / "frontend-modern/src/features/docker/DockerAlertsTable.tsx"
        ).read_text(encoding="utf-8")
        k8s_alerts = (
            ROOT / "frontend-modern/src/features/kubernetes/KubernetesAlertsTable.tsx"
        ).read_text(encoding="utf-8")
        truenas_alerts = (
            ROOT / "frontend-modern/src/features/truenas/TrueNASAlertsTable.tsx"
        ).read_text(encoding="utf-8")
        vsphere_alerts = (
            ROOT / "frontend-modern/src/features/vmware/VsphereAlertsTable.tsx"
        ).read_text(encoding="utf-8")

        self.assertIn("getPlatformResourceStaleNotice(", platform_table)
        self.assertIn("reflects the last report received and may no longer be", platform_table)
        self.assertIn("label: 'Stale data'", staleness)
        self.assertIn("Last error:", staleness)
        self.assertIn('shellTitle="Active Alerts"', docker_alerts)
        self.assertIn('shellTitle="Active Alerts"', k8s_alerts)
        self.assertIn('shellTitle="Health Alerts"', truenas_alerts)
        self.assertIn('shellTitle="Health Signals"', vsphere_alerts)

        for phrase in (
            "**Platform alert tables:**",
            "Docker (**Active Alerts**)",
            "Kubernetes (**Active Alerts**)",
            "TrueNAS (**Health Alerts**)",
            "VMware (**Health Signals**)",
            "amber **Stale data** cue beneath the resource name",
            "keeping their **Critical**, **Warning**, or **Info** severity indicator visible",
            "reflects the last report received and may no longer be current",
            "clears automatically once live reporting resumes",
            "acknowledging an alert does not restore collection",
        ):
            with self.subTest(alerting_phrase=phrase):
                self.assertIn(phrase, section)

        flow_doc = " ".join(
            (ROOT / "docs/monitoring/METRICS_DATA_FLOW.md")
            .read_text(encoding="utf-8")
            .split()
        )
        for phrase in (
            "**Bars** and live status rows across platform tables",
            "Proxmox (including Ceph and replication)",
            "Docker (including images, storage, networks, Compose, Swarm, and Active Alerts)",
            "TrueNAS (including protection and Health Alerts)",
            "Kubernetes (including inventory, record drawers, and Active Alerts)",
            "VMware (including Health Signals and Activity)",
            "Physical Disks (Storage tables, **Physical Disks & SMART** cards, linked pool and guest physical disks, and disk drawers)",
            "amber **Stale data** cue (or amber **Stale** verdict for clear stale disks) and expanded-drawer notice while preserving worse Offline, Degraded, Replace Now, Needs Attention, or alert severity states",
            "Stale physical disk temperatures and SSD life stay muted as last known without triggering live **Running Hot**, and temperature or SMART history charts defer until live reporting recovers.",
        ):
            with self.subTest(flow_phrase=phrase):
                self.assertIn(phrase, flow_doc)

    def test_vm_disk_and_zfs_help_align_with_physical_disk_stale_reading_cues(
        self,
    ) -> None:
        guest_disks_src = (
            ROOT / "frontend-modern/src/components/Workloads/GuestPhysicalDisks.tsx"
        ).read_text(encoding="utf-8")
        pool_detail_src = (
            ROOT
            / "frontend-modern/src/features/storageBackups/storagePoolDetailPresentation.ts"
        ).read_text(encoding="utf-8")
        disk_drawer_src = (
            ROOT / "frontend-modern/src/components/Storage/DiskDrawerOverview.tsx"
        ).read_text(encoding="utf-8")
        disk_pres_src = (
            ROOT / "frontend-modern/src/features/storageBackups/diskPresentation.ts"
        ).read_text(encoding="utf-8")

        self.assertIn("data-disk-stale-cue", guest_disks_src)
        self.assertIn("getPhysicalDiskStaleDetail", guest_disks_src)
        self.assertIn("extractPhysicalDiskFreshness", pool_detail_src)
        self.assertIn("getPhysicalDiskStaleDetail", pool_detail_src)
        self.assertIn('data-testid="disk-drawer-stale-notice"', disk_drawer_src)
        self.assertIn("PHYSICAL_DISK_POLL_FAILED = 'Poll failed'", disk_pres_src)
        self.assertIn(
            "label: hasPhysicalDiskCollectionFailure(disk) ? PHYSICAL_DISK_POLL_FAILED : 'Stale',",
            disk_pres_src,
        )
        self.assertIn("Replace Now", disk_pres_src)
        self.assertIn("Needs Attention", disk_pres_src)

        vm_doc = (ROOT / "docs/VM_DISK_MONITORING.md").read_text(encoding="utf-8")
        vm_mirror = (
            ROOT / "frontend-modern/public/docs/VM_DISK_MONITORING.md"
        ).read_text(encoding="utf-8")
        self.assertEqual(vm_doc, vm_mirror)
        vm_norm = " ".join(vm_doc.split())
        for phrase in (
            "Disk readings from a linked Pulse Agent stay current even when the Proxmox reading is stale.",
            "A disk marked **Replace Now** or **Needs Attention** keeps that verdict when its readings go stale.",
            "An old temperature never counts as **Running Hot**, and the disk's temperature and SMART charts wait until fresh readings arrive.",
        ):
            with self.subTest(doc="VM_DISK_MONITORING.md", phrase=phrase):
                self.assertIn(phrase, vm_norm)

        zfs_doc = (ROOT / "docs/ZFS_MONITORING.md").read_text(encoding="utf-8")
        zfs_mirror = (
            ROOT / "frontend-modern/public/docs/ZFS_MONITORING.md"
        ).read_text(encoding="utf-8")
        self.assertEqual(zfs_doc, zfs_mirror)
        zfs_norm = " ".join(zfs_doc.split())
        for phrase in (
            "An old disk temperature never counts as **Running Hot**.",
        ):
            with self.subTest(doc="ZFS_MONITORING.md", phrase=phrase):
                self.assertIn(phrase, zfs_norm)

    def test_metrics_data_flow_aligns_with_storage_pools_stale_reading_cues(
        self,
    ) -> None:
        row_pres = (
            ROOT / "frontend-modern/src/features/storageBackups/rowPresentation.ts"
        ).read_text(encoding="utf-8")
        pool_row = (
            ROOT / "frontend-modern/src/components/Storage/StoragePoolRow.tsx"
        ).read_text(encoding="utf-8")

        for marker in (
            """const DANGER_STATE_LABELS = new Set([
  'critical',
  'faulted',
  'failed',
  'offline',
  'unavailable',
  'unavail',
  'suspended',
  'removed',
]);""",
            "const WARNING_STATE_LABELS = new Set(['warning', 'warn', 'degraded']);",
            "return 'Stale';",
            "export function shouldShowStoragePoolInlineStaleCue(",
            "export function getStoragePoolInlineStaleLabel(",
            "'Stale data'",
        ):
            self.assertIn(marker, row_pres)
        for marker in (
            'data-storage-pool-stale="true"',
            "formatStorageStaleLabel(row().staleCueLabel",
        ):
            self.assertIn(marker, pool_row)

        flow_doc = " ".join(
            (ROOT / "docs/monitoring/METRICS_DATA_FLOW.md")
            .read_text(encoding="utf-8")
            .split()
        )
        for phrase in (
            "**Storage Pools** also switch clear stale pools to amber **Stale**",
            "leaving **Healthy**, joining **Needs attention** and warning counts, and sorting ahead of fresh healthy pools",
            "preserving worse explicit pool states (Faulted, Suspended, Removed, Offline, Critical, Failed, Unavailable, Degraded, Warning) and alert headlines with an inline amber **Stale data** cue on both desktop and phones while keeping retained usage bars visible",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, flow_doc)

    def test_metrics_data_flow_aligns_with_backups_machines_and_workloads_staleness(
        self,
    ) -> None:
        backups_src = (
            ROOT / "frontend-modern/src/features/proxmox/proxmoxBackupStaleness.ts"
        ).read_text(encoding="utf-8")
        standalone_src = (
            ROOT / "frontend-modern/src/features/standalone/standaloneStaleness.ts"
        ).read_text(encoding="utf-8")
        guest_drawer_src = (
            ROOT / "frontend-modern/src/components/Workloads/GuestDrawer.tsx"
        ).read_text(encoding="utf-8")
        workload_selectors_src = (
            ROOT / "frontend-modern/src/components/Workloads/workloadSelectors.ts"
        ).read_text(encoding="utf-8")

        self.assertIn("Backup telemetry is stale for", backups_src)
        self.assertIn("Stale data", standalone_src)
        self.assertIn("Readings are stale", guest_drawer_src)
        self.assertIn("telemetryStale", workload_selectors_src)

        flow_doc = " ".join(
            (ROOT / "docs/monitoring/METRICS_DATA_FLOW.md")
            .read_text(encoding="utf-8")
            .split()
        )
        for phrase in (
            "**Proxmox Backups** (`/proxmox/backups`) shows a structured warning banner (**Some Proxmox backup readings are stale.**",
            "amber **Stale data** header cues on **Backup health** and **Backup jobs**",
            "scoped stale cues and drawer notices on affected **Coverage** rows, **By date** restore points, and **Backup servers**",
            "**Machines** (`/standalone/machines`) surfaces amber **Stale data** (or `Stale · <age>`) cues and drawer notices",
            "**Workloads** (VMs and containers across the Proxmox, vSphere, Docker, and Kubernetes pages) routes stale running and stopped workloads out of **Running** into **Attention**",
            "amber **Readings are stale** notice in the guest drawer without flagging fresh hypervisor telemetry when only an optional linked agent is stale",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, flow_doc)
        self.assertNotIn("`/workloads`", flow_doc)
        self.assertIn("**Machines → VMs** (`/standalone/vms`)", flow_doc)

    def test_help_documents_dashboard_header_updates_stalled_warning(self) -> None:
        runtime_src = (
            ROOT / "frontend-modern/src/useAppRuntimeState.ts"
        ).read_text(encoding="utf-8")
        layout_src = (ROOT / "frontend-modern/src/AppLayout.tsx").read_text(
            encoding="utf-8"
        )
        router_src = (ROOT / "internal/api/router.go").read_text(encoding="utf-8")
        hub_src = (ROOT / "internal/websocket/hub.go").read_text(encoding="utf-8")

        for marker in (
            "label: 'Updates stalled'",
            "detail: 'Backend is reachable, but live dashboard state updates are stalled.'",
            "detail: 'Live updates are connected. Source readings may be older.'",
            "if (websocketStateStalled() && (connected() || backendHealthy())) {",
            "isConnected ? (resolved ? 30000 : 15000) : reconnecting() ? 5000 : 15000",
        ):
            self.assertIn(marker, runtime_src)
        self.assertIn("export function ConnectionStatusBadge(", layout_src)
        self.assertIn(
            "if r.wsHub != nil && !r.hostedMode && !IsMultiTenantEnabled() {",
            router_src,
        )
        self.assertIn("stateBuildStallThreshold  = 30 * time.Second", hub_src)

        faq_doc = (ROOT / "docs/FAQ.md").read_text(encoding="utf-8")
        faq_mirror = (
            ROOT / "frontend-modern/public/docs/FAQ.md"
        ).read_text(encoding="utf-8")
        self.assertEqual(faq_doc, faq_mirror)
        faq_norm = " ".join(faq_doc.split())
        for phrase in (
            "**Connected** only means live updates are connected (`Live updates are connected. Source readings may be older.`).",
            "**Updates stalled** (`Backend is reachable, but live dashboard state updates are stalled.`) clears by itself once updates resume.",
            "**Reconnecting...** and **Disconnected** mean your browser has lost the live connection to Pulse.",
        ):
            with self.subTest(doc="FAQ.md", phrase=phrase):
                self.assertIn(phrase, faq_norm)

        flow_section = (
            (ROOT / "docs/monitoring/METRICS_DATA_FLOW.md")
            .read_text(encoding="utf-8")
            .split("## If the views disagree\n", 1)[1]
            .split("\n### ", 1)[0]
        )
        flow_norm = " ".join(flow_section.split())
        for phrase in (
            "**Waiting for data** means the live connection is open but the first dashboard snapshot has not arrived",
            "**Updates stalled** means the health response reported `websocketStateStalled: true`",
            "Hosted or multi-tenant deployments omit this field from public `/api/health`",
            "**Reconnecting...** or **Disconnected** can replace the stall badge",
            "the warning changes its message without disappearing during the same interruption",
            "dates the dashboard refresh, not the affected source reading",
            "[check the affected connection or agent](#check-what-is-still-moving) for a newer reading",
        ):
            with self.subTest(doc="METRICS_DATA_FLOW.md", phrase=phrase):
                self.assertIn(phrase, flow_norm)

    def test_alert_api_and_alerting_help_align_with_bounds_and_recovery_hardening(
        self,
    ) -> None:
        update_src = (ROOT / "internal/alerts/config/update.go").read_text(
            encoding="utf-8"
        )
        alerts_api_src = (ROOT / "internal/api/alerting/alerts.go").read_text(
            encoding="utf-8"
        )
        apprise_src = (ROOT / "internal/notifications/apprise_exec.go").read_text(
            encoding="utf-8"
        )
        limits_src = (ROOT / "internal/alerts/file_read_limits.go").read_text(
            encoding="utf-8"
        )
        bootstrap_src = (
            ROOT / "internal/alerts/active_state_bootstrap.go"
        ).read_text(encoding="utf-8")

        for src, marker in (
            (update_src, "maxCustomRules       = 500"),
            (update_src, "maxCustomRuleFilters = 100"),
            (update_src, "maxEscalationLevels  = 100"),
            (alerts_api_src, "const maxBulkAlertIdentifiers = 16384"),
            (alerts_api_src, 'result["error"] = "alert not found"'),
            (alerts_api_src, "r.Body = http.MaxBytesReader(w, r.Body, 8*1024)"),
            (apprise_src, "const appriseCLITitleBytes = 1024"),
            (apprise_src, "cmd.Stdin = strings.NewReader(body)"),
            (limits_src, "maxActiveAlertsFileSizeBytes int64 = 16 * 1024 * 1024"),
            (bootstrap_src, "envelope.Incomplete = true"),
        ):
            self.assertIn(marker, src)

        api_doc = (ROOT / "docs/API.md").read_text(encoding="utf-8")
        api_mirror = (ROOT / "frontend-modern/public/docs/API.md").read_text(
            encoding="utf-8"
        )
        self.assertEqual(api_doc, api_mirror)
        api_norm = " ".join(api_doc.split())
        for phrase in (
            "Request bodies are limited to 1 MiB, and updates carrying more than 500 `customRules`, more than 100 `filterConditions.filters` on a custom rule, or more than 100 `schedule.escalation.levels` are rejected with `400`",
            "`POST /api/alerts/incidents/note` (up to 8 KiB JSON body:",
            "`POST /api/alerts/bulk/acknowledge` (up to 1 MiB JSON body: `{ \"alertIdentifiers\": [\"alert-id-1\", ...] }`, up to 16,384 identifiers)",
            "ignores any client-supplied `user` field",
            'without repeating unknown IDs in the error text',
            "`POST /api/alerts/bulk/clear` (up to 1 MiB JSON body: `{ \"alertIdentifiers\": [\"alert-id-1\", ...] }`, up to 16,384 identifiers)",
        ):
            with self.subTest(doc="API.md", phrase=phrase):
                self.assertIn(phrase, api_norm)

        alerting_doc = DOC.read_text(encoding="utf-8")
        alerting_mirror = SHIPPED.read_text(encoding="utf-8")
        self.assertEqual(alerting_doc, alerting_mirror)
        alerting_norm = " ".join(alerting_doc.split())
        for phrase in (
            "Apprise CLI mode, Pulse passes the alert body over standard input with NUL bytes removed and truncates the CLI title argument to one line (at most 1024 bytes)",
            "Active-alert recovery checkpoints and degraded recovery markers are capped at 16 MiB.",
            "marks degraded markers incomplete so startup restores from the SQLite alert projection and journal tail without deleting omitted active alerts",
        ):
            with self.subTest(doc="ALERTING.md", phrase=phrase):
                self.assertIn(phrase, alerting_norm)

    def test_delivery_bounds_smtp_auth_apprise_and_retired_poll_slots_match_source(
        self,
    ) -> None:
        notifications_go = (
            ROOT / "internal/notifications/notifications.go"
        ).read_text(encoding="utf-8")
        notification_config = (
            ROOT / "internal/notifications/notification_config.go"
        ).read_text(encoding="utf-8")
        email_enhanced = (
            ROOT / "internal/notifications/email_enhanced.go"
        ).read_text(encoding="utf-8")
        deadman_config = (
            ROOT / "internal/notifications/deadman_config.go"
        ).read_text(encoding="utf-8")
        poll_workers = (
            ROOT / "internal/monitoring/poll_task_workers.go"
        ).read_text(encoding="utf-8")

        for src, marker in (
            (notifications_go, "appriseDefaultTimeoutSecs = 15"),
            (notifications_go, "appriseMaxTimeoutSecs     = 120"),
            (notifications_go, "appriseMinTimeoutSecs     = 5"),
            (notification_config, 'normalized.CLIPath = "apprise"'),
            (notification_config, 'strings.HasPrefix(trimmed, "-")'),
            (notification_config, "defaultEmailRateLimit = 60"),
            (email_enhanced, "func LoginAuth(username, password string) smtp.Auth"),
            (email_enhanced, "func alertThreadMessageID("),
            (deadman_config, "const MaxDeadManPingURLLength = 2048"),
            (poll_workers, "if ctx.Err() != nil || !m.taskQueue.canStartClaim(task)"),
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, src)

        alerting_norm = " ".join(DOC.read_text(encoding="utf-8").split())
        for phrase in (
            "always runs `apprise` from `PATH` (ignoring custom CLI binary paths) and discards any configured target starting with `-`",
            "delivery timeout defaults to **15 seconds** and is clamped between **5 and 120 seconds**",
            "Apprise HTTP mode uses the same DNS-pinned, non-proxied HTTP transport and private-IP allowlist as alert webhooks and ignores `HTTP_PROXY` and `HTTPS_PROXY`",
            "SMTP send rate limit defaulting to **60 emails per minute** when unset",
            "negotiates `AUTH PLAIN` and falls back to `AUTH LOGIN`",
            "deterministic RFC 5322 thread ID in `In-Reply-To` and `References`",
            "keeping a distinct `Message-ID` on each message",
            "External watchdog ping URLs are capped at **2,048 characters**",
            'When an already-admitted `stage="running"` poll returns after its monitor context or queue claim was retired, the worker releases the slot without reading provider cadence to plan a successor while still preserving any explicit replacement schedule',
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, alerting_norm)

    def test_delivery_health_and_status_banners_help_match_runtime_and_ui_source(
        self,
    ) -> None:
        presentation = (
            ROOT / "frontend-modern/src/utils/alertDestinationsPresentation.ts"
        ).read_text(encoding="utf-8")
        health_card = (
            ROOT / "frontend-modern/src/features/alerts/AlertDeliveryHealthCard.tsx"
        ).read_text(encoding="utf-8")
        no_dest_card = (
            ROOT / "frontend-modern/src/features/alerts/AlertNoDestinationsCard.tsx"
        ).read_text(encoding="utf-8")
        messages = (
            ROOT / "frontend-modern/src/i18n/messages.ts"
        ).read_text(encoding="utf-8")
        delivery_health_go = (
            ROOT / "internal/notifications/delivery_health.go"
        ).read_text(encoding="utf-8")
        notifications_api = (
            ROOT / "internal/api/alerting/notifications.go"
        ).read_text(encoding="utf-8")

        # gofmt aligns the whole block when another reason name changes.
        declarations = {" ".join(line.split()) for line in delivery_health_go.splitlines()}
        for declaration in (
            'NotificationReasonConfigurationUnavailable = "notification_configuration_unavailable"',
            'NotificationReasonStorageBootstrapUnavailable = "notification_storage_bootstrap_unavailable"',
            'NotificationReasonOccurrenceUnavailable = "occurrence_lifecycle_unavailable"',
        ):
            with self.subTest(declaration=declaration):
                self.assertIn(declaration, declarations)

        for src, marker in (
            (presentation, "Notification delivery needs attention"),
            (presentation, "Notification delivery status is unavailable"),
            (presentation, "Refresh delivery status"),
            (presentation, "Retry retained deliveries"),
            (presentation, "Dismiss retained failures"),
            (presentation, "Review delivery activity"),
            (presentation, "Retries stopped"),
            (presentation, "label: 'Sent'"),
            (presentation, "DELIVERY_FAILURE_CLASSES_NOT_RETRIED"),
            (presentation, "ALERT_DESTINATIONS_DELIVERY_NOT_RETRIED_NOTE"),
            (presentation, "Authentication failure"),
            (presentation, "Rate limited"),
            (presentation, "Connectivity failure"),
            (presentation, "TLS failure"),
            (presentation, "Configuration problem"),
            (presentation, "Rejected by destination"),
            (presentation, "Sent to some"),
            (presentation, "some_recipients_refused"),
            (presentation, "Destination server error"),
            (presentation, "Delivery unconfirmed"),
            (presentation, "Possible duplicate"),
            (presentation, "Unable to load notification settings."),
            (presentation, "Unable to load webhook settings."),
            (health_card, "Last {failureWindowDays()} days"),
            (health_card, 'data-testid="delivery-health-details"'),
            (health_card, "Delivery details"),
            (health_card, 'data-testid="delivery-health-not-retried"'),
            (health_card, 'data-testid="delivery-health-not-retried-note"'),
            (health_card, "Not retried"),
            (health_card, "{ terminalOnly: true }"),
            (no_dest_card, "No notification destinations enabled"),
            (no_dest_card, "Set up alerts"),
            (messages, "'alerts.delivery.paused.title': 'Notifications are paused'"),
            (messages, "'alerts.delivery.paused.action': 'Turn on delivery'"),
            (messages, "'alerts.delivery.paused.setupLink': 'Set up where alerts go'"),
            (delivery_health_go, '"notification_storage_unsettled"'),
            (notifications_api, '"failure_classes_7d"'),
            (notifications_api, '"failure_classes_available"'),
            (notifications_api, '"failure_class_window_days"'),
            (notifications_api, '"completed_retention_days"'),
            (notifications_api, '"dead_letter_retention_days"'),
            (notifications_api, 'emailStatus := map[string]interface{}{"status": "unavailable"}'),
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, src)

        alerting_doc = DOC.read_text(encoding="utf-8")
        self.assertEqual(alerting_doc, SHIPPED.read_text(encoding="utf-8"))
        self.assertIn("### Read delivery health and status banners\n", alerting_doc)
        banner_section = " ".join(
            alerting_doc.split("### Read delivery health and status banners\n", 1)[1]
            .split("\n### ", 1)[0]
            .split()
        )
        for phrase in (
            "**Notification delivery needs attention:**",
            "**Failed** (retained for 7 days)",
            "**Retries stopped** (dead-lettered, retained for 30 days)",
            "The first few retries do not trigger this warning",
            "(**Failed**, **Retries stopped**, **Queued**, **Sending**, and **Sent**)",
            "Select a cause in **Failure causes (last 7 days)** to filter the list.",
            "On a small screen the label is **Last 7 days**.",
            "Expand the note below the log to see how long Pulse keeps records.",
            "**Authentication failure:**",
            "**Rate limited**",
            "**Connectivity failure**",
            "**TLS failure:**",
            "**Configuration problem:**",
            "**Rejected by destination:**",
            "for **Sender refused**, use a From address your mail server allows.",
            "For **Recipient refused**, check the addresses and sending permissions.",
            "For **Message refused**, check size and content limits.",
            "**Destination server error**",
            "**Delivery unconfirmed**",
            "**Possible duplicate**",
            "You may receive two copies.",
            "**Sent to some** means the mail server refused at least one address.",
            "Pulse sends recoveries only to addresses the server accepted for the alert or a reminder.",
            "send a test and open **Technical details** if the server still refuses an address.",
            "Check the inbox before retrying.",
            "**Not retried** marks causes that need a fix before another attempt.",
            "The other four causes stop automatic retries.",
            "**Review delivery activity**",
            "**Delivery details**",
            "save it, send one **Test**, and check that it arrives at the intended destination",
            "The test uses your current settings.",
            "Retained deliveries still use the settings saved when they were queued.",
            "**Retry retained deliveries** re-queues all retained failures with a fresh retry budget.",
            "Use it only if the original destinations and settings are still appropriate",
            "A destination that already accepted a delivery may receive it twice.",
            "If Pulse is still trying, check the error beside each **Retrying** entry in **Recent delivery activity**.",
            "**Dismiss retained failures** removes those failures from the warning without resending them or deleting delivery history.",
            "Other retries continue and the warning stays open while they still need attention.",
            "**Notification delivery status is unavailable:**",
            "hides non-terminal queue counts and 7-day failure-cause breakdowns",
            "**Refresh delivery status**",
            "**Notifications are paused:**",
            "**Turn on delivery**",
            "**Set up where alerts go**",
            "**Test** messages bypass this pause",
            "**No notification destinations enabled:**",
            "**Set up alerts**",
            "**Notification settings load error:**",
            "stay hidden until **Retry** succeeds",
        ):
            with self.subTest(alerting_phrase=phrase):
                self.assertIn(phrase, banner_section)

        api_doc = (ROOT / "docs/API.md").read_text(encoding="utf-8")
        shipped_api = (ROOT / "frontend-modern/public/docs/API.md").read_text(
            encoding="utf-8"
        )
        self.assertEqual(api_doc, shipped_api)
        api_norm = " ".join(api_doc.split())
        for phrase in (
            "`notification_configuration_unavailable`",
            "`notification_storage_bootstrap_unavailable`",
            "`notification_storage_unsettled`",
            "`occurrence_lifecycle_unavailable`",
            "`queue.attention_required` counts retained `failed`, `dlq`, `retrying`, `settlement_pending`, and `occurrence_pending` obligations",
            "`completed_retention_days`: 7",
            "`dead_letter_retention_days`: 30",
            "`failure_classes_7d`, `failure_classes_available`, and `failure_class_window_days` (7 days)",
            '`{"status": "unavailable"}` instead of appearing empty or disabled',
        ):
            with self.subTest(api_phrase=phrase):
                self.assertIn(phrase, api_norm)

    def test_prometheus_poll_alert_rules_require_fresh_scrape_and_cover_post_plan_age(
        self,
    ) -> None:
        section = " ".join(outage_section().split())
        work_progress = (
            ROOT / "internal/monitoring/poll_work_progress.go"
        ).read_text(encoding="utf-8")

        self.assertEqual(DOC.read_bytes(), SHIPPED.read_bytes())
        self.assertIn('"pulse_scheduler_poll_post_plan_age_seconds"', work_progress)

        for phrase in (
            'or (time() - timestamp(up{job="pulse", instance="pulse-a.example:9091"}) >= 90)',
            'and on (job, instance) (time() - timestamp(up{job="pulse", instance="pulse-a.example:9091"}) < 90)',
            "Without that fresh-scrape check, a scrape gap lets Prometheus reuse a cached sample until lookback expires",
            "If the poll alert disappears during a scrape gap, that does not mean polling recovered.",
            "(`honor_labels: false`)",
            "`pulse_scheduler_poll_post_plan_age_seconds`",
            "still holding a slot after planning returned (counting WebSocket clients, updating poll statistics, or synchronizing alert state)",
            "Cancellation does not clear it until the cycle returns, and zero means no measurable post-planning wait at scrape time, not that polling recovered or that alert rules ran.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

    def test_no_recent_successful_poll_rule_uses_scrape_time_age_and_covers_clock_skew_and_workspaces(
        self,
    ) -> None:
        section = " ".join(outage_section().split())
        monitoring_metrics = (ROOT / "internal/monitoring/metrics.go").read_text(
            encoding="utf-8"
        )

        self.assertEqual(DOC.read_bytes(), SHIPPED.read_bytes())
        self.assertIn('"pulse_monitor_poll_staleness_seconds"', monitoring_metrics)
        self.assertIn("return -1", monitoring_metrics)
        self.assertIn("max(now.Sub(last).Seconds(), 0)", monitoring_metrics)

        for phrase in (
            'pulse_monitor_poll_staleness_seconds{ job="pulse", instance="pulse-a.example:9091", instance_type="pve", exported_instance="home-pve" } > 300',
            'or pulse_monitor_poll_staleness_seconds{ job="pulse", instance="pulse-a.example:9091", instance_type="pve", exported_instance="home-pve" } == -1',
            'or absent(pulse_monitor_poll_staleness_seconds{ job="pulse", instance="pulse-a.example:9091", instance_type="pve", exported_instance="home-pve" })',
            "avoiding false alerts or missed overdue polls when the Pulse and Prometheus clocks disagree",
            "Older Pulse builds that only updated the age gauge when a result was recorded need `time() - pulse_monitor_poll_last_success_timestamp > 300` (plus `absent(...)`) with aligned clocks instead.",
            "Because these series have no workspace label, if two workspaces on the same Pulse server share a connection type and name, a fresh poll in one can keep this alert quiet for both.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

    def test_metrics_data_flow_distinguishes_replication_refresh_from_poll_failure(self):
        guide = (ROOT / "docs/monitoring/METRICS_DATA_FLOW.md").read_text(encoding="utf-8")
        section = guide.split("### When a platform still shows inventory", 1)[1]
        replication = " ".join(section.split("- **vSphere", 1)[0].split())
        table = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxReplicationTable.tsx"
        ).read_text(encoding="utf-8")

        self.assertIn("**Could not refresh replication jobs**", replication)
        self.assertIn("Could not refresh replication jobs.", table)
        self.assertIn("the retained list can't tell you whether the sync ran", replication)
        self.assertIn("not whether the sync ran.", table)
        self.assertIn("Use **Refresh** to try reading the list again", replication)
        self.assertIn('actionAriaLabel="Refresh replication jobs"', table)
        self.assertIn("check the connection's poll results independently", replication)
        self.assertIn("Boolean(staleNoticeByJobId().get(job.id))", table)

    def test_metrics_data_flow_covers_pmg_truenas_storage_and_all_k8s_tab_stale_banners(
        self,
    ) -> None:
        data_flow = " ".join(
            (ROOT / "docs/monitoring/METRICS_DATA_FLOW.md")
            .read_text(encoding="utf-8")
            .split()
        )
        pmg_table = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxMailGatewayTable.tsx"
        ).read_text(encoding="utf-8")
        truenas_table = (
            ROOT / "frontend-modern/src/features/truenas/TrueNASStorageTopologyTable.tsx"
        ).read_text(encoding="utf-8")
        k8s_surface = (
            ROOT / "frontend-modern/src/features/kubernetes/KubernetesPageSurface.tsx"
        ).read_text(encoding="utf-8")

        self.assertIn("Some Mail Gateway readings are stale.", pmg_table)
        self.assertIn("Some TrueNAS storage readings are stale.", truenas_table)

        for phrase in (
            "**Proxmox → Mail Gateway** (`/proxmox/mail`: **Some Mail Gateway readings are stale.** `Affected uptime, mail-flow, quarantine, and queue figures reflect the last successful Mail Gateway poll, not current conditions.`)",
            "**TrueNAS → Storage** (`/truenas/storage`: **Some TrueNAS storage readings are stale.** `Affected pool, dataset, and disk capacity, health, and temperature figures reflect the last successful TrueNAS poll, not current conditions.`)",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, data_flow)

        for heading in (
            "Some Kubernetes readings are stale",
            "Some Kubernetes collection sources are degraded",
        ):
            with self.subTest(heading=heading):
                self.assertIn(heading, k8s_surface)
                self.assertIn(f"**{heading}**", data_flow)
        self.assertIn("across all seven tabs, including direct bookmarks", data_flow)
        # The Mail Gateway page lives at /proxmox/mail; the guide must not
        # send readers to a route the app does not serve.
        self.assertIn(
            "{ id: 'mail', label: 'Mail Gateway', path: '/proxmox/mail' }",
            (ROOT / "frontend-modern/src/features/proxmox/proxmoxPageModel.ts").read_text(encoding="utf-8"),
        )
        self.assertNotIn("/proxmox/mail-gateway", data_flow)
        self.assertIn("Both warnings can appear together. Each clears", data_flow)
        self.assertIn("its connection to the cluster API", data_flow)
        self.assertIn("KUBERNETES.md#stale-kubernetes-readings", data_flow)

    def test_metrics_data_flow_covers_docker_tab_stale_source_banners(self) -> None:
        data_flow = " ".join(
            (ROOT / "docs/monitoring/METRICS_DATA_FLOW.md")
            .read_text(encoding="utf-8")
            .split()
        )
        apps = (
            ROOT / "frontend-modern/src/features/docker/DockerApplications.tsx"
        ).read_text(encoding="utf-8")
        images = (
            ROOT / "frontend-modern/src/features/docker/DockerImagesTable.tsx"
        ).read_text(encoding="utf-8")
        networks = (
            ROOT / "frontend-modern/src/features/docker/DockerNetworksTable.tsx"
        ).read_text(encoding="utf-8")
        shared = (
            ROOT / "frontend-modern/src/features/docker/DockerNativeTableShared.tsx"
        ).read_text(encoding="utf-8")
        identities = (
            ROOT / "frontend-modern/src/features/docker/dockerHostIdentity.tsx"
        ).read_text(encoding="utf-8")

        self.assertIn("Some Compose application readings are stale.", apps)
        self.assertIn("Some Docker image readings are stale.", images)
        self.assertIn("Some Docker network readings are stale.", networks)
        self.assertIn("Some Docker storage readings are stale.", shared)
        self.assertIn("Some Docker Swarm readings are stale.", shared)
        self.assertIn("sourceLabel: 'Docker'", shared)
        self.assertIn("moreNoun: ['more host', 'more hosts']", shared)
        self.assertIn('aria-live="off"', shared)
        self.assertIn("createDockerSwarmStaleBannerScope", identities)

        for phrase in (
            "live-ticking `Last Docker reading: ...` detail line naming up to three quiet hosts or Swarm managers longest silence first and counting remaining hosts (`more host` / `more hosts`, without re-announcing the status region)",
            "**Docker → Applications** (`/docker/applications`: **Some Compose application readings are stale.** `Affected service, container, and status figures reflect the last successful Docker report, not current conditions.`)",
            "**Docker → Images** (`/docker/images`: **Some Docker image readings are stale.** `Image inventory, container usage, and update-check figures reflect the last successful Docker report, not current conditions.`)",
            "**Docker → Networks** (`/docker/networks`: **Some Docker network readings are stale.** `Attached containers, subnets, and network state reflect the last successful Docker report, not current conditions.`)",
            "**Docker → Storage** (`/docker/storage`, unified across engine disk usage and volumes: **Some Docker storage readings are stale.** `Disk usage, reclaimable space, and volume figures reflect the last successful Docker report, not current conditions.`)",
            "**Docker → Swarm** (`/docker/swarm`, one unified banner across active Services, Tasks, Swarm Nodes, Secrets, and Configs sections: **Some Docker Swarm readings are stale.** `Service replicas, task states, Swarm nodes, and secret or config metadata reflect the last successful Docker report, not current conditions.`)",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, data_flow)

    def test_prometheus_agent_report_apply_age_help_matches_runtime_source(
        self,
    ) -> None:
        section = " ".join(outage_section().split())
        work_progress = (
            ROOT / "internal/monitoring/poll_work_progress.go"
        ).read_text(encoding="utf-8")
        apply_progress = (
            ROOT / "internal/monitoring/agent_report_apply_progress.go"
        ).read_text(encoding="utf-8")
        routes = (
            ROOT / "internal/api/router_routes_registration.go"
        ).read_text(encoding="utf-8")

        self.assertEqual(DOC.read_bytes(), SHIPPED.read_bytes())
        self.assertIn('"pulse_monitor_agent_report_apply_age_seconds"', work_progress)
        self.assertIn("progress.beginReportApply(at)", apply_progress)
        self.assertIn("progress.finishReportApply(work)", apply_progress)
        self.assertIn('"/api/agents/kubernetes/report"', routes)

        for phrase in (
            "`/api/agents/kubernetes/report`",
            "`pulse_monitor_agent_report_apply_age_seconds`",
            "HTTP request counters only advance when a request returns",
            "oldest in-flight Host, Docker (including Podman), or Kubernetes report apply",
            "has no labels, spans all workspaces, excludes Proxmox registration checks",
            "returning to zero does not prove that an apply succeeded or that stopped requests reached the apply step",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

        prom_doc = (
            ROOT / "docs/monitoring/PROMETHEUS_METRICS.md"
        ).read_text(encoding="utf-8")
        self.assertIn("agentReportApplyStallAfter = 3 * time.Minute", apply_progress)
        self.assertIn(
            "| `pulse_monitor_agent_report_apply_age_seconds` | Gauge |",
            prom_doc,
        )
        self.assertIn(
            'pulse_monitor_agent_report_apply_age_seconds{job="pulse"} > 180',
            prom_doc,
        )
        self.assertIn(
            'and on (job, instance) (up{job="pulse"} == 1)',
            prom_doc,
        )
        self.assertIn(
            'and on (job, instance) (time() - timestamp(up{job="pulse"}) < 90)',
            prom_doc,
        )

    def test_prometheus_alert_check_age_alerting_examples_match_runtime(self):
        work_progress = (
            ROOT / "internal/monitoring/poll_work_progress.go"
        ).read_text(encoding="utf-8")
        system_alerts = (
            ROOT / "internal/monitoring/system_alerts.go"
        ).read_text(encoding="utf-8")
        prom_doc = (
            ROOT / "docs/monitoring/PROMETHEUS_METRICS.md"
        ).read_text(encoding="utf-8")
        examples_section = prom_doc.split("## 🚨 Alerting Examples\n", 1)[1]

        self.assertIn('"pulse_monitor_connection_alert_check_age_seconds"', work_progress)
        self.assertIn(
            '"pulse_monitor_notification_delivery_health_check_age_seconds"',
            work_progress,
        )
        self.assertIn("const notificationDeliveryCheckInterval = 5 * time.Minute", system_alerts)

        for table_row in (
            "| `pulse_monitor_connection_alert_check_age_seconds` | Gauge |",
            "| `pulse_monitor_notification_delivery_health_check_age_seconds` | Gauge |",
        ):
            with self.subTest(table_row=table_row):
                self.assertIn(table_row, prom_doc)

        for snippet in (
            'pulse_monitor_connection_alert_check_age_seconds{job="pulse"} > 120',
            'pulse_monitor_notification_delivery_health_check_age_seconds{job="pulse"} > 120',
            "Periodic checks are throttled to every 5\nminutes",
            "(#check-whether-connection-alert-checks-are-waiting)",
            "(#check-whether-the-notification-delivery-warning-can-update)",
        ):
            with self.subTest(snippet=snippet):
                self.assertIn(snippet, examples_section)

        headings = re.findall(r"^#{1,6}\s+(.+)$", prom_doc, re.M)
        slugs = {heading_slug(h) for h in headings}
        for anchor in (
            "check-whether-connection-alert-checks-are-waiting",
            "check-whether-the-notification-delivery-warning-can-update",
        ):
            with self.subTest(anchor=anchor):
                self.assertIn(anchor, slugs)

    def test_metrics_data_flow_proxmox_backups_and_availability_banners_match_source(self):
        flow_doc = " ".join(
            (ROOT / "docs/monitoring/METRICS_DATA_FLOW.md")
            .read_text(encoding="utf-8")
            .split()
        )
        backups_table = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxBackupsTable.tsx"
        ).read_text(encoding="utf-8")
        availability_table = (
            ROOT / "frontend-modern/src/features/standalone/AvailabilityChecksTable.tsx"
        ).read_text(encoding="utf-8")
        availability_presentation = (
            ROOT / "frontend-modern/src/features/standalone/availabilityViewPresentation.ts"
        ).read_text(encoding="utf-8")

        for token in (
            "Some Proxmox backup readings are stale.",
            "Some Proxmox backup collections failed.",
            "Protection status, job counts,",
            "sourceLabel: 'backup'",
            "moreNoun: ['more source', 'more sources']",
            'aria-live="off"',
            "data-testid=\"proxmox-backups-stale-banner\"",
            "data-testid=\"proxmox-backups-collection-banner\"",
        ):
            with self.subTest(backups_token=token):
                self.assertIn(token, backups_table)

        for token in (
            "Some availability check readings are stale.",
            "Affected checks show the",
            "sourceLabel: 'availability check'",
            "moreNoun: ['more check', 'more checks']",
            'aria-live="off"',
            'data-testid="availability-checks-stale-banner"',
        ):
            with self.subTest(availability_token=token):
                self.assertIn(token, availability_table)

        self.assertIn("locations`", availability_presentation)

        for phrase in (
            "**Some Proxmox backup readings are stale.**",
            "`Protection status, job counts, and restore points show the last values received before polling stopped.`",
            "**Some Proxmox backup collections failed.**",
            "`Protection status, job counts, and restore points for affected sources show the last values received before polling failed. Check the affected Proxmox VE or PBS connections in Settings.`",
            "`Last backup reading: ...`",
            "`more source` / `more sources`",
            "staying visible while **Backup servers** remain mounted during inventory loading or failure",
            "**Availability** (`/availability`)",
            "**Some availability check readings are stale.**",
            "`Affected checks show the last result received before polling stopped. Newer outages or recoveries may be missing.`",
            "`Last availability check reading: ...`",
            "`via <host>`",
            "`<reporting>/<expected> locations`",
            "`more check` / `more checks`",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, flow_doc)

    def test_adaptive_polling_poll_error_timeout_classification_matches_source(self):
        adaptive_doc = " ".join(
            (ROOT / "docs/monitoring/ADAPTIVE_POLLING.md")
            .read_text(encoding="utf-8")
            .split()
        )
        metrics_go = (ROOT / "internal/monitoring/metrics.go").read_text(encoding="utf-8")
        classify_body = metrics_go.split(
            "func (pm *PollMetrics) classifyError(err error) string {", 1
        )[1].split("\n}\n", 1)[0]

        deadline_idx = classify_body.index("context.DeadlineExceeded")
        canceled_idx = classify_body.index("context.Canceled")
        net_timeout_idx = classify_body.index("netErr.Timeout()")
        monitor_err_idx = classify_body.index("var monitorErr *internalerrors.MonitorError")
        self.assertLess(deadline_idx, net_timeout_idx)
        self.assertLess(canceled_idx, net_timeout_idx)
        self.assertLess(net_timeout_idx, monitor_err_idx)

        for phrase in (
            "`pulse_monitor_poll_errors_total`",
            '`error_type="timeout"` covers both poll context deadlines and typed socket or DNS transport timeouts even when wrapped as connection or API errors',
            '`error_type="canceled"` stays reserved for explicit cancellations',
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, adaptive_doc)

    def test_pbs_pmg_inflight_finalization_docs_match_source(self):
        adaptive_doc = " ".join(
            (ROOT / "docs/monitoring/ADAPTIVE_POLLING.md")
            .read_text(encoding="utf-8")
            .split()
        )
        pbs_doc = (ROOT / "docs/PBS.md").read_text(encoding="utf-8")
        pbs_mirror = (ROOT / "frontend-modern/public/docs/PBS.md").read_text(
            encoding="utf-8"
        )
        self.assertEqual(pbs_doc, pbs_mirror)
        pbs_norm = " ".join(pbs_doc.split())

        pmg_doc = (ROOT / "docs/MAIL_GATEWAY.md").read_text(encoding="utf-8")
        pmg_mirror = (ROOT / "frontend-modern/public/docs/MAIL_GATEWAY.md").read_text(
            encoding="utf-8"
        )
        self.assertEqual(pmg_doc, pmg_mirror)
        pmg_norm = " ".join(pmg_doc.split())

        metrics_go = (ROOT / "internal/monitoring/metrics.go").read_text(encoding="utf-8")
        self.assertIn('"poll_inflight"', metrics_go)
        self.assertIn('"instance_type"', metrics_go)

        pbs_pmg_go = (ROOT / "internal/monitoring/monitor_pbs_pmg.go").read_text(
            encoding="utf-8"
        )
        pbs_body = pbs_pmg_go.split("func (m *Monitor) pollPBSInstance(", 1)[1].split(
            "\nfunc (m *Monitor) ", 1
        )[0]
        pmg_body = pbs_pmg_go.split("func (m *Monitor) pollPMGInstance(", 1)[1].split(
            "\nfunc (m *Monitor) ", 1
        )[0]

        for label, body in (("pbs", pbs_body), ("pmg", pmg_body)):
            with self.subTest(instance_type=label):
                inc_idx = body.index(f'm.pollMetrics.IncInFlight("{label}")')
                dec_idx = body.index(f'defer m.pollMetrics.DecInFlight("{label}")')
                finalizer_idx = body.index("defer func() {")
                self.assertLess(inc_idx, dec_idx)
                self.assertLess(dec_idx, finalizer_idx)

        for phrase in (
            "`pulse_monitor_poll_inflight`",
            "`pbs` and `pmg` polls stay incremented until scheduler accounting, freshness accounting, and PBS publication return, so a contended finalizer is not reported idle.",
        ):
            with self.subTest(adaptive_phrase=phrase):
                self.assertIn(phrase, adaptive_doc)

        self.assertIn(
            "`pulse_monitor_poll_inflight{instance_type=\"pbs\"}` stays raised until a poll has completely finished.",
            pbs_norm,
        )
        self.assertIn(
            '`pulse_monitor_poll_inflight{instance_type="pmg"}`, which stays incremented until scheduler and freshness accounting return so a contended finalizer does not appear idle',
            pmg_norm,
        )

    def test_watchdog_dispatch_stall_alert_link_and_pbs_scan_gauges_match_source(self):
        section = " ".join(outage_section().split())
        alert_card = (
            ROOT / "frontend-modern/src/features/alerts/AlertOverviewAlertCard.tsx"
        ).read_text(encoding="utf-8")
        alert_helpers = (
            ROOT / "frontend-modern/src/features/alerts/helpers.ts"
        ).read_text(encoding="utf-8")
        claim_progress = (
            ROOT / "internal/monitoring/task_queue_claim_progress.go"
        ).read_text(encoding="utf-8")
        monitor_alerts = (
            ROOT / "internal/monitoring/monitor_alerts.go"
        ).read_text(encoding="utf-8")
        work_progress = (
            ROOT / "internal/monitoring/poll_work_progress.go"
        ).read_text(encoding="utf-8")

        deadman_go = (
            ROOT / "internal/monitoring/deadman.go"
        ).read_text(encoding="utf-8")
        deadman_ui = (
            ROOT / "frontend-modern/src/features/alerts/AlertDeadManDestinationSection.tsx"
        ).read_text(encoding="utf-8")

        self.assertIn(
            "const MONITORING_RECOVERY_URL = `${getShippedDocUrl('ALERTING.md')}#detect-an-outage-of-pulse-itself`;",
            alert_card,
        )
        self.assertIn("case 'deadman-monitoring-stalled':\n      return 'Monitoring stalled';", alert_helpers)
        self.assertIn("alertTypeDisplayLabel(props.alert.type)", alert_card)
        self.assertIn("systemAlertType() === 'deadman-monitoring-stalled'", alert_card)
        self.assertIn("Check monitoring progress", alert_card)
        self.assertIn("func (q *TaskQueue) pollDispatchStall(", claim_progress)
        self.assertIn("m.taskQueue.pollDispatchStall(now, pollBudget)", monitor_alerts)
        self.assertIn("func (d *deadManRuntime) sendCurrentSignal(", deadman_go)
        self.assertIn("d.sendCurrentSignal(ctx, endpoint, monitorProgress, checkpoint)", deadman_go)
        self.assertIn("Last ping attempt", deadman_ui)
        self.assertIn("Last success", deadman_ui)
        self.assertIn('"pulse_monitor_pbs_backup_scan_active"', work_progress)
        self.assertIn('"pulse_monitor_pbs_backup_scan_age_seconds"', work_progress)

        for phrase in (
            "due scheduled polls sit in the queue with no worker dequeue or return progress for the same poll time limit plus two minutes, even when another worker still holds an older claim",
            "Reordering or backdating due queue entries does not reset that stall timer. An empty or future-only queue resets it.",
            "Each watchdog HTTP attempt, including retries after a transient delivery failure, re-checks monitoring progress and evaluates freshness after the read so an expired sample cannot renew a healthy heartbeat and fresh progress can recover the same cycle.",
            "**Last ping attempt** records the most recent request, while **Last success** advances only on an accepted healthy heartbeat.",
            "raises a standing **Monitoring stalled** alert on **Alerts → Overview** linking here (**Check monitoring progress**)",
            "Check the external watchdog separately, because the alert does not confirm the watchdog received Pulse's `/fail` signal",
            "`pulse_monitor_pbs_backup_scan_active` and `pulse_monitor_pbs_backup_scan_age_seconds`",
            "zero or an absent series does not prove snapshot collection completed for a datastore",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

    def test_configuration_failure_help_names_webhook_allowlist_field_and_loopback(self):
        alerting_doc = DOC.read_text(encoding="utf-8")
        self.assertEqual(alerting_doc, SHIPPED.read_text(encoding="utf-8"))
        bullet = " ".join(
            alerting_doc.split("- **Configuration problem:**", 1)[1]
            .split("\n- **", 1)[0]
            .split()
        )
        settings_section = (
            ROOT
            / "frontend-modern/src/components/Settings/NetworkBoundarySettingsSection.tsx"
        ).read_text(encoding="utf-8")
        webhooks_doc = (ROOT / "docs/WEBHOOKS.md").read_text(encoding="utf-8")
        ssrf = (ROOT / "internal/notifications/webhook_ssrf.go").read_text(
            encoding="utf-8"
        )
        # The field label and section heading the Help names exist in Settings.
        for marker in ("Allowed Private IP Ranges for Webhooks", "Webhook Security"):
            with self.subTest(marker=marker):
                self.assertIn(marker, settings_section)
        # The loopback advice is the one TestWebhookGuideLocalhostReceiverMatchesValidation
        # binds to the real validator, and metadata hosts are refused unconditionally.
        self.assertIn("Add `127.0.0.1` under **Webhook Security**", webhooks_doc)
        # The webhook validator consults the shared cloud metadata floor before
        # any operator allowlist check, and that floor lists the metadata address.
        floor = (ROOT / "pkg/securityutil/outbound_http.go").read_text(encoding="utf-8")
        delivery = (ROOT / "internal/notifications/webhook_delivery.go").read_text(
            encoding="utf-8"
        )
        for addr in (
            "169.254.169.254",
            "169.254.169.0/24",
            "169.254.170.0/24",
            "fd00:ec2::/64",
            "fd20:ce::254",
            "100.100.100.200",
            "192.0.0.192",
            "168.63.129.16",
        ):
            with self.subTest(metadata_addr=addr):
                self.assertIn(f'"{addr}"', floor)
                self.assertIn(f"`{addr}`", webhooks_doc)
        for host in ("metadata.google.internal", "metadata.goog"):
            with self.subTest(metadata_host=host):
                self.assertIn(f'"{host}"', floor)
                self.assertIn(f"`{host}`", webhooks_doc)
        self.assertIn("refused ahead of the allowlist whatever it contains", webhooks_doc)
        # Only a link-local literal in the URL is refused unconditionally; a
        # link-local DNS answer goes through the private-range allowlist, so the
        # Help must not claim every link-local address is refused.
        self.assertIn(
            "A URL that names a link-local address (`169.254.0.0/16` or IPv6 link-local) directly is also refused",
            webhooks_doc,
        )
        self.assertNotIn("Link-local addresses (`169.254.0.0/16` and IPv6 link-local) are also refused", webhooks_doc)
        self.assertIn(
            "if ip := net.ParseIP(host); ip != nil && (ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()) {",
            ssrf,
        )
        self.assertIn('"169.254.0.0/16",  // Link-local', ssrf)
        self.assertIn("pkgsecurityutil.IsCloudMetadataIP(ip)", ssrf)
        self.assertIn("pkgsecurityutil.IsCloudMetadataIP(ip)", delivery)
        self.assertIn("if isCloudMetadataWebhookHost(host) {", ssrf)
        self.assertLess(
            ssrf.index("if isCloudMetadataWebhookHost(host) {"),
            ssrf.index("n.isIPInAllowlist("),
        )
        for phrase in (
            "**Allowed Private IP Ranges for Webhooks** under **Settings → System → Network → Webhook Security**",
            "such as `192.168.1.0/24`",
            "For a receiver on the Pulse machine itself, add `127.0.0.1`.",
            "[Webhooks guide](WEBHOOKS.md)",
            "Cloud metadata addresses stay blocked.",
            "Even if you allowlist a covering private or link-local range, Pulse refuses cloud metadata and credential endpoints at both URL validation and dial time.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, bullet)

        alerting_norm = " ".join(DOC.read_text(encoding="utf-8").split())
        self.assertEqual(DOC.read_bytes(), SHIPPED.read_bytes())
        for phrase in (
            "Both alert webhooks and Apprise HTTP endpoints enforce the shared cloud metadata and credential endpoint floor",
            "ahead of **Allowed Private IP Ranges for Webhooks** at both URL validation and dial time.",
        ):
            with self.subTest(doc="docs/ALERTING.md", phrase=phrase):
                self.assertIn(phrase, alerting_norm)

    def test_resource_maintenance_window_scope_and_startup_continuity_help(self):
        alerting_doc = DOC.read_text(encoding="utf-8")
        self.assertEqual(alerting_doc, SHIPPED.read_text(encoding="utf-8"))
        section = " ".join(
            alerting_doc.split("## Control reminders and handle an incident\n", 1)[1]
            .split("\n## ", 1)[0]
            .split()
        )
        ui_source = (
            ROOT
            / "frontend-modern/src/components/Infrastructure/ResourceOperatorStateSection.tsx"
        ).read_text(encoding="utf-8")
        intent_pub = (
            ROOT / "internal/monitoring/alert_intent_publication.go"
        ).read_text(encoding="utf-8")
        adapter = (
            ROOT / "internal/unifiedresources/monitor_adapter.go"
        ).read_text(encoding="utf-8")

        for marker in (
            "Operator overrides",
            "This resource only",
            "This resource and descendants",
            "With descendants, everything under this resource is covered too, including resources added later: alerts are silenced and new Patrol findings dismissed.",
        ):
            with self.subTest(ui_marker=marker):
                self.assertIn(marker, ui_source)
        self.assertIn("ensurePVEGuestsPublishedForAlerts(", intent_pub)
        self.assertIn("ensurePVENodesPublishedForAlerts(", intent_pub)
        self.assertIn("resolveUnpublishedAlertParentID(", adapter)
        self.assertIn("resolveDockerHostCanonicalID(", adapter)

        for phrase in (
            "lives under **Operator overrides** in a resource's details drawer",
            "**This resource only** pauses alerts on that exact resource without inheriting to child workloads.",
            "**This resource and descendants** covers the resource and everything under it, including resources added later",
            "Proxmox VMs and containers under a node, PBS datastores, and Docker containers running on a covered host or linked Proxmox VM/node",
            "silencing alerts and dismissing new Patrol findings while monitoring continues.",
            "preserves descendant maintenance suppression across startup polls if rebooting a host restarts Pulse itself.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

    def test_unmute_monitoring_and_api_only_pbs_server_help(self):
        alerting_doc = DOC.read_text(encoding="utf-8")
        self.assertEqual(alerting_doc, SHIPPED.read_text(encoding="utf-8"))
        section = " ".join(
            alerting_doc.split("## Control reminders and handle an incident\n", 1)[1]
            .split("\n## ", 1)[0]
            .split()
        )
        operator_state_api = (
            ROOT / "frontend-modern/src/api/resourceOperatorState.ts"
        ).read_text(encoding="utf-8")
        operator_state_ui = (
            ROOT
            / "frontend-modern/src/components/Infrastructure/ResourceOperatorStateSection.tsx"
        ).read_text(encoding="utf-8")
        pbs_table_ui = (
            ROOT
            / "frontend-modern/src/features/proxmox/ProxmoxBackupServersTable.tsx"
        ).read_text(encoding="utf-8")
        policy_panel_ui = (
            ROOT
            / "frontend-modern/src/features/alerts/AlertIntentPolicyPanel.tsx"
        ).read_text(encoding="utf-8")

        for marker in (
            "badgeLabel: 'Alerts muted'",
            "badgeLabel: 'Expected offline'",
            "badgeLabel: 'Retired'",
            "buildNormalMonitoringOperatorStateInput",
        ):
            with self.subTest(operator_state_api_marker=marker):
                self.assertIn(marker, operator_state_api)
        for marker in (
            "Normal monitoring",
            "Expected offline",
            "Mute all attention",
            "Save overrides",
            "Clear all overrides",
        ):
            with self.subTest(operator_state_marker=marker):
                self.assertIn(marker, operator_state_ui)
        for marker in ("Backup servers", "Show server", "'Resume monitoring'"):
            with self.subTest(pbs_marker=marker):
                self.assertIn(marker, pbs_table_ui)
        for marker in (
            "Per-resource override and preview",
            "Maintenance and muting",
            "Resource monitoring mode:",
            "'Resume normal monitoring'",
        ):
            with self.subTest(policy_marker=marker):
                self.assertIn(marker, policy_panel_ui)

        for phrase in (
            "Per-resource monitoring modes (**Normal monitoring**, **Expected offline**, **Mute all attention**, and **Retire from monitoring**)",
            "In **Alerts → Thresholds → Alert delays and exceptions → Configure policies → Per-resource override and preview**, selecting a resource whose monitoring is not normal shows a **Resource monitoring mode:** banner (**Alerts muted**, **Expected offline**, or **Retired**).",
            "choose **Resume normal monitoring** to restore **Normal monitoring** while keeping other saved operator overrides",
            "**Maintenance and muting** above that banner only chooses whether alert policy evaluation honours or ignores a resource's muted state for that signal. It does not change the resource's own monitoring mode.",
            "For a Proxmox Backup Server under **Proxmox → Backups → Backup servers**, a non-normal server header shows an **Alerts muted**, **Expected offline**, or **Retired** badge, with a **Resume monitoring** button beside **Alerts muted** and **Expected offline** to restore **Normal monitoring** without clearing unrelated overrides.",
            "click one of its datastore rows under **Backup servers** (or the server row if it has no datastores), choose **Show server**, and open the **Manage** tab.",
            "switch to **Manage**, set **Monitoring** back to **Normal monitoring** (or restore **Active** lifecycle for a retired resource), and choose **Save overrides** (or **Clear all overrides**",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

    def test_platform_alert_tables_document_collection_error_and_degraded_cues(self):
        section = " ".join(outage_section().split())
        staleness = (
            ROOT / "frontend-modern/src/features/platformPage/resourceStaleness.ts"
        ).read_text(encoding="utf-8")
        alerts_table = (
            ROOT / "frontend-modern/src/features/platformPage/PlatformAlertsTable.tsx"
        ).read_text(encoding="utf-8")
        for marker in (
            "export const DOCKER_COLLECTION_ERROR_LABEL = 'Collection error';",
            "export const PROVIDER_COLLECTION_ERROR_LABEL = 'Collection error';",
            "KUBERNETES_COLLECTION_ERROR_LABEL",
            "KUBERNETES_COLLECTION_DEGRADED_LABEL",
            "resolveResourceStaleAge(dockerSource?.lastSeen, null, nowMs)",
            "getResourceSourceStatus(resource, 'kubernetes')?.lastSeen",
            "hasUnrelatedImpairedSourceFor(resource, targetSource",
        ):
            with self.subTest(staleness_marker=marker):
                self.assertIn(marker, staleness)
        self.assertIn("whitespace-normal", alerts_table)

        for phrase in (
            "When a Docker, Kubernetes, TrueNAS, or VMware source reports an explicit collection failure (`error`, `failed`, or `unauthorized`, plus Kubernetes `offline`, `unreachable`, or `disconnected`), affected **Active Alerts**, **Health Alerts**, and **Health Signals** rows instead show **Collection error** (or **Collection degraded** for a degraded Kubernetes source)",
            "with the live age derived from that provider's own `lastSeen` timestamp when valid rather than borrowing an unrelated impaired source's staleness age.",
            "The inline cue wraps cleanly on narrow screens, and alert-table search matches both `collection error` and `stale data`.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

    def test_external_watchdog_url_host_proxy_redirect_and_redaction_rules_match_runtime(self):
        section = " ".join(outage_section().split())
        deadman_cfg = (
            ROOT / "internal/notifications/deadman_config.go"
        ).read_text(encoding="utf-8")
        deadman_runtime = (
            ROOT / "internal/monitoring/deadman.go"
        ).read_text(encoding="utf-8")
        alerts_api = (
            ROOT / "internal/api/alerting/alerts.go"
        ).read_text(encoding="utf-8")

        for marker in (
            "const MaxDeadManPingURLLength = 2048",
            'parsed.Scheme != "http" && parsed.Scheme != "https"',
            "parsed.User != nil",
            'parsed.Fragment != ""',
            '[]string{"/start", "/fail", "/log"}',
            'hostname == "localhost" || strings.HasSuffix(hostname, ".localhost")',
            "ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()",
            "net.InterfaceAddrs()",
            "pkgsecurityutil.IsCloudMetadataHostname(hostname)",
            "pkgsecurityutil.IsCloudMetadataIP(ip)",
            "pkgsecurityutil.EmbeddedIPv4Candidates(ip)",
        ):
            with self.subTest(deadman_config_marker=marker):
                self.assertIn(marker, deadman_cfg)

        for marker in (
            "transport.Proxy = nil",
            "transport.DialContext = deadManDialContext",
            "return http.ErrUseLastResponse",
            "notifications.IsDeadManForbiddenIP(candidate.IP)",
            "pkgsecurityutil.IsCloudMetadataHostname(host)",
        ):
            with self.subTest(deadman_runtime_marker=marker):
                self.assertIn(marker, deadman_runtime)

        for marker in (
            'const deadManRedactedPingURL = "***REDACTED***"',
            "func (h *AlertHandlers) GetDeadManStatus(",
            "func (h *AlertHandlers) GetDeadManConfig(",
            "func (h *AlertHandlers) UpdateDeadManConfig(",
            "if pingURL == deadManRedactedPingURL {",
            "securityutil.CheckTenantOutboundDestination(r.Context(), config.PingURL)",
            "securityutil.TenantOutboundRefusalMessage(r.Context(), err), http.StatusForbidden",
        ):
            with self.subTest(alerts_api_marker=marker):
                self.assertIn(marker, alerts_api)

        router_monitoring = (
            ROOT / "internal/api/router_routes_monitoring.go"
        ).read_text(encoding="utf-8")
        self.assertIn(
            'r.mux.HandleFunc("/api/alerts/", RequireAuth(r.config, requireAlertPolicyManager(r.config, r.authorizer, withTenantOutboundPolicy(r.config, r.alertHandlers.HandleAlerts))))',
            router_monitoring,
        )

        for phrase in (
            "External watchdog ping URLs are capped at **2,048 characters** and must be absolute `http` or `https` base success URLs, without embedded user credentials, URL fragments, or `/start`, `/fail`, or `/log` path suffixes (Pulse appends `/fail` itself when signalling a stall).",
            "Pulse rejects `localhost`, `*.localhost`, loopback, unspecified, link-local, and its own local interface addresses both when saving literal IPs and after DNS resolution at dial time, while still allowing separately hosted LAN or private-network watchdogs.",
            "Pulse also rejects cloud metadata, credential and platform service hosts and addresses (such as `metadata.google.internal`, `169.254.169.254`, `168.63.129.16`, and `100.100.100.200`), including IPv4 destinations embedded in NAT64, 6to4, Teredo, or ISATAP IPv6 addresses.",
            "On hosted Pulse Cloud, organization administrators are also held to the tenant outbound policy, so saving a private-network or LAN watchdog ping URL returns HTTP `403` without changing the saved configuration.",
            "Watchdog pings bypass process-wide HTTP proxy environment settings and refuse HTTP redirects so the secret ping URL path is not exposed to an environment proxy or forwarded to another origin.",
            "Pulse stores the saved ping URL encrypted, omits it from `GET /api/alerts/deadman/status`, and returns only a redacted placeholder (`***REDACTED***`) with `configured: true` from `GET /api/alerts/deadman/config` (re-submitting that placeholder in `PUT /api/alerts/deadman/config` keeps the existing URL unchanged).",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

    def test_alert_history_and_snooze_clocks_anchored_to_server_time(self):
        text = (ROOT / "docs/ALERTING.md").read_text(encoding="utf-8")
        public = (ROOT / "frontend-modern/public/docs/ALERTING.md").read_text(
            encoding="utf-8"
        )
        self.assertEqual(text, public)

        section = " ".join(
            text.split("## Control reminders and handle an incident\n", 1)[1]
            .split("## Confirm recovery separately\n", 1)[0]
            .split()
        )
        for phrase in (
            "Snooze preset expiries, **Alerts → History** time ranges, active-row durations, frequency-chart windows, held delivery-activity lookbacks (7 days), and alert observation-window checks all measure time against the Pulse server's wall clock rather than raw browser time",
            "cannot submit an already-expired snooze or maintenance window, or drop recent incidents from **Alerts → History**",
            "Only the External watchdog's `Status read overdue` uses the local clock",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

        clock_ts = (
            ROOT / "frontend-modern/src/utils/relativeTimeClock.ts"
        ).read_text(encoding="utf-8")
        for marker in (
            "export const SERVER_CLOCK_OFFSET_ENGAGE_MS = 2_500;",
            "export const SERVER_CLOCK_OFFSET_RELEASE_MS = 1_500;",
            "export const SERVER_CLOCK_MAX_SAMPLE_RTT_MS = 10_000;",
            "export function getServerNow(): number",
            "export function useServerClockOffsetMs()",
        ):
            with self.subTest(clock_marker=marker):
                self.assertIn(marker, clock_ts)

        runtime_checks = {
            "frontend-modern/src/features/alerts/AlertSnoozeAction.tsx": (
                "export function snoozePresetExpiry(preset: SnoozePreset, now = new Date(getServerNow())): Date",
            ),
            "frontend-modern/src/features/alerts/useAlertSnoozeState.ts": (
                "export function isAlertSnoozed(alert: Alert, now = getServerNow()): boolean",
            ),
            "frontend-modern/src/features/alerts/alertHistoryModel.ts": (
                "export function buildAlertHistoryParams(range: AlertHistoryRange, now = getServerNow())",
                "now: () => number = getServerNow",
            ),
            "frontend-modern/src/features/alerts/useAlertHistoryState.ts": (
                "useServerClockOffsetMs",
                "getServerNow",
            ),
            "frontend-modern/src/features/alerts/useNotificationDeliveryLog.ts": (
                "const HELD_EVENT_WINDOW_DAYS = 7;",
                "getServerNow() - HELD_EVENT_WINDOW_DAYS * 24 * 60 * 60 * 1000",
            ),
        }
        for rel_path, markers in runtime_checks.items():
            source = (ROOT / rel_path).read_text(encoding="utf-8")
            for marker in markers:
                with self.subTest(path=rel_path, marker=marker):
                    self.assertIn(marker, source)

    def test_cross_tab_alerts_save_validation_and_partial_save_errors(self):
        text = (ROOT / "docs/ALERTING.md").read_text(encoding="utf-8")
        public = (ROOT / "frontend-modern/public/docs/ALERTING.md").read_text(
            encoding="utf-8"
        )
        self.assertEqual(text, public)

        section = " ".join(
            text.split("## Choose what needs attention\n", 1)[1]
            .split("### Wait before a CPU or memory alert fires\n", 1)[0]
            .split()
        )
        for phrase in (
            "Before writing changes, **Save Changes** validates pending edits across **Thresholds**, **Schedule → Quiet hours**, and enabled **Notifications** destinations, covering **Email** (SMTP server, port, and recipients), **Apprise** (CLI targets and HTTP server URL), and **External watchdog** (ping URL).",
            "one-click **Open** jump button",
            "`#quiet-hours`, `#email-notifications`, `#apprise-notifications`, or `#external-watchdog`",
            "dismissible inline error banner (**Dismiss**)",
            "**Thresholds and schedule were saved, but notification destinations failed to save**",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

        runtime_checks = {
            "frontend-modern/src/features/alerts/useAlertsConfigurationState.ts": (
                "export function getDestinationSaveValidationIssue(",
                "locationLabel: 'Notifications → Email'",
                "path: '/alerts/notifications#email-notifications'",
                "locationLabel: 'Notifications → Apprise'",
                "path: '/alerts/notifications#apprise-notifications'",
                "locationLabel: 'Notifications → External watchdog'",
                "path: '/alerts/notifications#external-watchdog'",
                "locationLabel: 'Schedule → Quiet hours'",
                "path: '/alerts/schedule#quiet-hours'",
                "Thresholds and schedule were saved, but notification destinations failed to save",
            ),
            "frontend-modern/src/features/alerts/AlertsConfigurationSurface.tsx": (
                'data-testid="alerts-save-validation-alert"',
                "Open {issue().locationLabel}",
                'data-testid="alerts-save-error-alert"',
                "Dismiss",
            ),
            "frontend-modern/src/features/alerts/AlertQuietHoursSection.tsx": (
                'id="quiet-hours"',
            ),
            "frontend-modern/src/features/alerts/AlertEmailDestinationsSection.tsx": (
                'id="email-notifications"',
            ),
            "frontend-modern/src/features/alerts/AlertAppriseDestinationsSection.tsx": (
                'id="apprise-notifications"',
            ),
        }
        for rel_path, markers in runtime_checks.items():
            source = (ROOT / rel_path).read_text(encoding="utf-8")
            for marker in markers:
                with self.subTest(path=rel_path, marker=marker):
                    self.assertIn(marker, source)

    def test_rehearsal_escalation_and_ntfy_limit_help_match_runtime(self):
        text = (ROOT / "docs/ALERTING.md").read_text(encoding="utf-8")
        public = (ROOT / "frontend-modern/public/docs/ALERTING.md").read_text(
            encoding="utf-8"
        )
        self.assertEqual(text, public)
        norm = " ".join(text.split())

        webhooks_doc = (ROOT / "docs/WEBHOOKS.md").read_text(encoding="utf-8")
        self.assertIn("### ntfy message size limit", webhooks_doc)

        for phrase in (
            "[ntfy message size limit](WEBHOOKS.md#ntfy-message-size-limit)",
            "For **Failed**, read the cause next to the destination.",
            "**Sent to some** counts as a partial send. Pulse skips refused addresses when it sends the recovery.",
            "A refused retry can follow a lost reply. Check for the message before trying again.",
            "**Not retried** means a permanent error stopped delivery on the first attempt.",
            "When Pulse can read your settings, it marks destinations that are **Disabled** or **Removed**.",
            "Use **Open settings** to fix a destination that still exists.",
            "Check each destination under **Delivery results**.",
            "then select **Send recovery and finish**.",
            "Only destinations that accepted this alert can receive a recovery",
            "adds a **Recovery delivery** summary line",
            "**Rehearse alert delivery** shows failures and partial sends even when closed.",
            "Expand **Delivery details** for the error and next eligible check.",
            "If a request times out, refresh or retry the same request.",
            "In **Alerts → Schedule → Alert escalation**, each level checks its selected destinations",
            "(**Use enabled destinations**, **Remove unavailable**, and **Open Notifications**)",
            "**Add Escalation Level** defaults to currently enabled destinations when any exist.",
            "While destination settings are loading, cannot be loaded, or are restricted by role, Pulse preserves existing escalation targets instead of showing false unavailable warnings.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, norm)

        runtime_checks = {
            "frontend-modern/src/features/alerts/AlertDeliveryRehearsal.tsx": (
                "Not retried",
                "Open settings",
                "Recovery delivery:",
                "Last rehearsal:",
                "getAlertDeliveryLogDiagnosis",
                "diagnosis().label",
                "isUnretriedDeliveryFailure(outcome)",
            ),
            "frontend-modern/src/features/alerts/AlertEscalationSection.tsx": (
                "ALERT_CONFIG_ESCALATION_USE_ENABLED_LABEL",
                "ALERT_CONFIG_ESCALATION_REMOVE_UNAVAILABLE_LABEL",
                "AlertNotificationsLink",
                "ALERT_CONFIG_ESCALATION_DESTINATIONS_LOADING_HELP",
                "ALERT_CONFIG_ESCALATION_DESTINATIONS_LOAD_ERROR_HELP",
                "getAlertEscalationLevelDestinationIssue",
            ),
            "frontend-modern/src/features/alerts/AlertDeliveryRoutingSection.tsx": (
                "export function AlertNotificationsLink",
                "ALERT_CONFIG_DELIVERY_OPEN_NOTIFICATIONS_LABEL",
            ),
            "frontend-modern/src/utils/alertConfigPresentation.ts": (
                "export const ALERT_CONFIG_ESCALATION_USE_ENABLED_LABEL = 'Use enabled destinations';",
                "export const ALERT_CONFIG_ESCALATION_REMOVE_UNAVAILABLE_LABEL = 'Remove unavailable';",
                "export const ALERT_CONFIG_DELIVERY_OPEN_NOTIFICATIONS_LABEL = 'Open Notifications';",
            ),
        }
        for rel_path, markers in runtime_checks.items():
            source = (ROOT / rel_path).read_text(encoding="utf-8")
            for marker in markers:
                with self.subTest(path=rel_path, marker=marker):
                    self.assertIn(marker, source)

    def test_inline_destination_test_result_help_matches_runtime(self):
        text = (ROOT / "docs/ALERTING.md").read_text(encoding="utf-8")
        public = (ROOT / "frontend-modern/public/docs/ALERTING.md").read_text(
            encoding="utf-8"
        )
        self.assertEqual(text, public)
        self.assertIn("### Read inline destination test results", text)
        norm = " ".join(text.split())

        for phrase in (
            "### Read inline destination test results",
            "The result stays beside the destination until you dismiss it or test again.",
            "**Test passed** means the destination accepted the test.",
            "**Sent to some** means the server accepted only part of the list.",
            "Open **Technical details** to find the refused addresses.",
            "Each email test makes one attempt.",
            "**Test sent, delivery paused** means only tests can go out.",
            "Select **Turn on delivery** at the top of the page or ask an administrator.",
            "The warning clears when delivery resumes.",
            "**Test failed** shows what to check.",
            "**Not retried** marks a cause you need to fix first.",
            "Open **Technical details** to copy the server response.",
            "If Pulse cannot identify the cause, it shows the error directly.",
            "For **Name lookup failed**, check the hostname and DNS from Pulse.",
            "For **Connection refused**, check the service and port.",
            "**No complete reply**, look for the message before testing again.",
            "For **Delivery unconfirmed**, check your inbox first.",
            "**Settings changed since this test. Send another test to verify.**",
            "**Dismiss** to close it.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, norm)

        runtime_checks = {
            "frontend-modern/src/utils/alertDestinationsPresentation.ts": (
                "export const ALERT_DESTINATION_TEST_PASSED_LABEL = 'Test passed';",
                "t('alerts.delivery.paused.testSent')",
                "export const ALERT_DESTINATION_TEST_FAILED_LABEL = 'Test failed';",
                "'Settings changed since this test. Send another test to verify.';",
                "export const ALERT_DESTINATION_TEST_DETAILS_LABEL = 'Technical details';",
                "t('alerts.delivery.test.dismiss')",
            ),
            "frontend-modern/src/i18n/messages.ts": (
                "'alerts.delivery.paused.testSent': 'Test sent, delivery paused',",
                "'alerts.delivery.test.dismiss': 'Dismiss',",
                "'alerts.delivery.paused.action': 'Turn on delivery',",
                "'alerts.delivery.paused.askAdmin': 'Ask an administrator to turn on delivery.',",
            ),
            "frontend-modern/src/components/Alerts/AlertDestinationTestResultBanner.tsx": (
                "Not retried",
                "getAlertDeliveryLogDiagnosis",
                "props.guidance ?? diagnosis().step",
                "connectionIssue: props.result.connectionIssue",
                "getAlertDestinationTestPausedGuidance",
                "sessionCanWriteAlertPolicy()",
                "isDeliveryFailureClassNotRetried",
                "ALERT_DESTINATION_TEST_STALE_NOTE",
                "ALERT_DESTINATION_TEST_DETAILS_LABEL",
                "getAlertDestinationTestLabel(props.result.status)",
                "getAlertDestinationTestDismissLabel()",
            ),
            "internal/api/alerting/notifications.go": (
                "ClassifyNotificationFailureError",
                "ClassFromHTTPStatus",
                '"failureClass"',
                '"connectionIssue"',
            ),
        }
        for rel_path, markers in runtime_checks.items():
            source = (ROOT / rel_path).read_text(encoding="utf-8")
            for marker in markers:
                with self.subTest(path=rel_path, marker=marker):
                    self.assertIn(marker, source)

    def test_host_reporting_lease_expiry_alert_run_help_matches_runtime(self):
        text = (ROOT / "docs/ALERTING.md").read_text(encoding="utf-8")
        public = (ROOT / "frontend-modern/public/docs/ALERTING.md").read_text(
            encoding="utf-8"
        )
        self.assertEqual(text, public)
        norm = " ".join(text.split())

        for phrase in (
            "Starting in `v6.12.0` (not in `v6.10.0` or `v6.11.0`), when a host agent's reporting lease expires",
            "restarts pending CPU, memory, and filesystem usage alert runs as well as active recovery windows without opening or resolving the alert.",
            "an open memory alert needs a full recovery window (300 seconds by default) of healthy reports after the gap before it clears",
            "a pending sustained-for alert cannot fire on the first breaching report after the gap just because wall-clock time passed during the silence.",
            "Brief pauses shorter than the reporting lease are not treated as gaps. A machine's alerts stay open while its Pulse agent is silent, because Pulse cannot see whether the problem has passed.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, norm)

        runtime_checks = {
            "internal/alerts/host.go": (
                "func (m *Manager) interruptHostUsageMetricRuns(hostID string)",
                "m.interruptHostUsageMetricRuns(host.ID)",
                'for _, metric := range []string{"cpu", "memory"}',
                'filesystemPrefix := resourceID + "/disk:"',
                "m.interruptMetricRunNoLock(",
            ),
            "internal/alerts/host_telemetry_gap_test.go": (
                "TestHostMetricRecoveryWindowRestartsAfterReportingLeaseExpires",
                "TestHostMetricSustainedForRunRestartsAfterReportingLeaseExpires",
            ),
        }
        for rel_path, markers in runtime_checks.items():
            source = (ROOT / rel_path).read_text(encoding="utf-8")
            for marker in markers:
                with self.subTest(path=rel_path, marker=marker):
                    self.assertIn(marker, source)

    def test_docker_lease_expiry_and_node_offline_disable_help_match_runtime(self):
        text = (ROOT / "docs/ALERTING.md").read_text(encoding="utf-8")
        public = (ROOT / "frontend-modern/public/docs/ALERTING.md").read_text(
            encoding="utf-8"
        )
        self.assertEqual(text, public)
        norm = " ".join(text.split())

        for phrase in (
            "The same `v6.12.0` rule applies to Docker containers when their Docker agent's reporting lease expires.",
            "Pulse restarts pending container CPU, memory, and writable-layer disk runs and active recovery windows without opening or resolving container alerts, even when Docker host offline alerts are disabled globally or per host.",
            "On Proxmox nodes starting in `v6.12.0` (not in `v6.10.0` or `v6.11.0`), turning off node offline alerts globally or per node suppresses only offline tracking and alerts.",
            "Pulse still evaluates CPU, memory, disk, and CPU temperature alerts while the node is online, and still clears active node metric alerts and drops pending sustained-for runs when the node goes offline or becomes unreachable so silence during an outage cannot satisfy a delay when the node returns.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, norm)

        runtime_checks = {
            "internal/alerts/docker.go": (
                "func (m *Manager) interruptDockerHostContainerUsageMetricRuns(hostID string)",
                "m.interruptDockerHostContainerUsageMetricRuns(host.ID)",
                'metrics := []string{"cpu", "memory", "disk"}',
                "m.interruptMetricRunNoLock(",
            ),
            "internal/alerts/docker_telemetry_gap_test.go": (
                "TestDockerContainerRecoveryWindowRestartsAfterReportingLeaseExpires",
                "TestDockerContainerSustainedForRunRestartsAfterReportingLeaseExpires",
            ),
            "internal/alerts/node.go": (
                "if disableNodesOffline || thresholds.DisableConnectivity",
                "if nodeOffline",
                'metrics := []string{"cpu", "memory", "disk", "temperature"}',
                "m.interruptMetricRunNoLock(",
            ),
            "internal/alerts/node_connectivity_disable_test.go": (
                "TestCheckNodeEvaluatesMetricsWhenOfflineAlertsDisabled",
                "TestCheckNodeDisableConnectivityClearsPendingOfflineConfirmations",
                "TestCheckNodeOfflineDropsPendingMetricSustainedRuns",
            ),
        }
        for rel_path, markers in runtime_checks.items():
            source = (ROOT / rel_path).read_text(encoding="utf-8")
            for marker in markers:
                with self.subTest(path=rel_path, marker=marker):
                    self.assertIn(marker, source)


if __name__ == "__main__":
    unittest.main()
