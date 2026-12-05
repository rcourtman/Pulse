from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]
METRICS_DATA_FLOW_DOC = ROOT / "docs/monitoring/METRICS_DATA_FLOW.md"


class MetricsDataFlowDocsTests(unittest.TestCase):
    def test_stale_banner_detail_lines_match_frontend_sources(self) -> None:
        guide = METRICS_DATA_FLOW_DOC.read_text(encoding="utf-8")
        pmg_src = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxMailGatewayTable.tsx"
        ).read_text(encoding="utf-8")
        truenas_src = (
            ROOT / "frontend-modern/src/features/truenas/TrueNASStorageTopologyTable.tsx"
        ).read_text(encoding="utf-8")
        k8s_src = (
            ROOT / "frontend-modern/src/features/kubernetes/KubernetesPageSurface.tsx"
        ).read_text(encoding="utf-8")

        self.assertIn("sourceLabel: 'Mail Gateway'", pmg_src)
        self.assertIn("moreNoun: ['more gateway', 'more gateways']", pmg_src)
        self.assertIn('aria-live="off"', pmg_src)

        self.assertIn("sourceLabel: 'TrueNAS'", truenas_src)
        self.assertIn("moreNoun: ['more system', 'more systems']", truenas_src)
        self.assertIn('aria-live="off"', truenas_src)

        self.assertIn("sourceLabel: 'Kubernetes'", k8s_src)
        self.assertIn("moreNoun: ['more cluster', 'more clusters']", k8s_src)
        self.assertIn('aria-live="off"', k8s_src)

        for phrase in (
            "Last Mail Gateway reading: ...",
            "more gateway",
            "more gateways",
            "Last TrueNAS reading: ...",
            "more system",
            "more systems",
            "Last Kubernetes reading: ...",
            "more cluster",
            "more clusters",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, guide)

    def test_check_what_is_still_moving_binds_prometheus_stall_metrics(self) -> None:
        guide = METRICS_DATA_FLOW_DOC.read_text(encoding="utf-8")
        metrics_src = (ROOT / "internal/monitoring/metrics.go").read_text(
            encoding="utf-8"
        )
        pbs_pmg_src = (ROOT / "internal/monitoring/monitor_pbs_pmg.go").read_text(
            encoding="utf-8"
        )
        progress_src = (ROOT / "internal/monitoring/poll_work_progress.go").read_text(
            encoding="utf-8"
        )

        self.assertIn('Name:      "poll_inflight"', metrics_src)
        self.assertIn('Name:      "poll_errors_total"', metrics_src)
        self.assertIn('Name:      "node_poll_errors_total"', metrics_src)
        self.assertIn("var netErr net.Error", metrics_src)
        self.assertIn('defer m.pollMetrics.DecInFlight("pbs")', pbs_pmg_src)
        self.assertIn('defer m.pollMetrics.DecInFlight("pmg")', pbs_pmg_src)

        for metric in (
            "pulse_monitor_agent_report_apply_age_seconds",
            "pulse_monitor_connection_alert_check_age_seconds",
            "pulse_monitor_notification_delivery_health_check_age_seconds",
        ):
            with self.subTest(metric=metric):
                self.assertIn(f'"{metric}"', progress_src)
                self.assertIn(metric, guide)

        for phrase in (
            "pulse_monitor_poll_inflight",
            "keeping `pbs` and `pmg` polls visible until scheduler",
            "pulse_monitor_poll_errors_total",
            "pulse_monitor_node_poll_errors_total",
            'error_type="timeout"',
            'error_type="canceled"',
            "measured\n   before monitor lock admission",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, guide)

    def test_stale_banner_ordering_binds_never_read_first_ranking(self) -> None:
        guide = METRICS_DATA_FLOW_DOC.read_text(encoding="utf-8")
        summary_src = (
            ROOT / "frontend-modern/src/features/platformPage/staleSourceSummary.ts"
        ).read_text(encoding="utf-8")
        backup_src = (
            ROOT / "frontend-modern/src/features/proxmox/proxmoxBackupStaleness.ts"
        ).read_text(encoding="utf-8")

        self.assertIn("export const compareStaleSourceItems", summary_src)
        self.assertIn("export const parseStaleReportedAgeMs", summary_src)
        self.assertIn("if (silenceA === null) return -1;", summary_src)
        self.assertIn("compareStaleSourceItems(", backup_src)

        self.assertIn(
            "ranking sources that have never delivered a reading since startup first, then longest silence first across provider timestamps and backend staleness ages",
            guide,
        )
        for doc_name, expected_phrase in (
            ("docs/AVAILABILITY.md", "ranking checks that have never delivered a reading since startup first"),
            ("docs/KUBERNETES.md", "ranking clusters that have never delivered a reading since startup first"),
            ("docs/MAIL_GATEWAY.md", "ranking gateways that have never delivered a reading since startup first"),
            ("docs/PBS.md", "ranking sources that have never delivered a reading since startup first"),
            ("docs/RECOVERY.md", "ranking systems that have never delivered a reading since startup first"),
            ("docs/TRUENAS.md", "ranking systems that have never delivered a reading since startup first"),
            ("docs/ZFS_MONITORING.md", "ranking sources that have never delivered a reading since startup first"),
        ):
            with self.subTest(doc=doc_name):
                text = (ROOT / doc_name).read_text(encoding="utf-8")
                self.assertIn(expected_phrase, text)

    def test_standalone_stale_banners_bind_never_read_first_and_zero_timestamp_handling(self) -> None:
        guide = METRICS_DATA_FLOW_DOC.read_text(encoding="utf-8")
        vm_disk_doc = (ROOT / "docs/VM_DISK_MONITORING.md").read_text(encoding="utf-8")
        standalone_src = (
            ROOT / "frontend-modern/src/features/standalone/standaloneStaleness.ts"
        ).read_text(encoding="utf-8")

        for token in (
            "const MIN_VALID_TIMESTAMP_MS = Date.UTC(2000, 0, 1);",
            "compareStaleSourceItems(left, right, nowMs)",
            "(no reading time reported)",
            "Telemetry is stale for ${list}. CPU, memory, disk, and sensor readings shown are last known values until their agents report again.",
            "Host agent telemetry is stale for ${list}. VM states and metrics shown for affected guests are last known values.",
            "+${ordered.length - STALE_SOURCE_ITEMS_NAMED} more",
        ):
            with self.subTest(source_token=token):
                self.assertIn(token, standalone_src)

        for phrase in (
            "Machines → VMs",
            "/standalone/vms",
            "Telemetry is stale for ... CPU, memory, disk, and sensor readings shown are last known values until their agents report again.",
            "Host agent telemetry is stale for ... VM states and metrics shown for affected guests are last known values.",
            "(no reading time reported)",
            "+N more",
            "sourceStatus.agent.lastSeen",
            "pre-2000 zero timestamps",
        ):
            with self.subTest(metrics_phrase=phrase):
                self.assertIn(phrase, guide)

        for phrase in (
            "(no reading time reported)",
            "+N more",
            "pre-2000 zero timestamps",
        ):
            with self.subTest(vm_disk_phrase=phrase):
                self.assertIn(phrase, vm_disk_doc)


if __name__ == "__main__":
    unittest.main()
