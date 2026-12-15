#!/usr/bin/env python3
"""Bind Unified Resources Help to shipped workload I/O rate colouring and TrueNAS stale-banner runtime."""

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]


def doc(path: str) -> str:
    return (ROOT / path).read_text(encoding="utf-8")


class UnifiedResourcesHelpDocsTest(unittest.TestCase):
    def test_shipped_mirror_matches_source(self):
        self.assertEqual(
            doc("docs/UNIFIED_RESOURCES.md"),
            doc("frontend-modern/public/docs/UNIFIED_RESOURCES.md"),
        )

    def test_workload_io_rate_colouring_help_matches_runtime(self):
        help_text = " ".join(
            doc("docs/UNIFIED_RESOURCES.md")
            .split("### Colouring workload I/O values by rate\n", 1)[1]
            .split("\n### ", 1)[0]
            .split()
        )
        filter_ui = doc("frontend-modern/src/components/Workloads/WorkloadsFilter.tsx")
        rate_ui = doc("frontend-modern/src/components/Workloads/WorkloadIORateValue.tsx")

        for marker in (
            "I/O values",
            "label: 'Outliers'",
            "label: 'By rate'",
            "Shows activity, not a problem.",
        ):
            with self.subTest(filter_marker=marker):
                self.assertIn(marker, filter_ui)

        for marker in (
            "const KIB = 1024;",
            "const MIB = 1024 ** 2;",
            "text-teal-700",
            "text-fuchsia-700",
            "(Stale reading, not coloured by rate)",
        ):
            with self.subTest(rate_marker=marker):
                self.assertIn(marker, rate_ui)

        for phrase in (
            "**View → I/O values**",
            "**Outliers**",
            "**By rate**",
            "1024-based units",
            "under `1 KB/s`",
            "`1 MB/s` and up use teal semibold",
            "`10 MB/s` and up use fuchsia bold",
            "throughput activity rather than an alert threshold",
            "(Stale reading, not coloured by rate)",
        ):
            with self.subTest(help_phrase=phrase):
                self.assertIn(phrase, help_text)

    def test_truenas_overview_stale_banner_help_matches_runtime(self):
        banner_text = " ".join(
            doc("docs/UNIFIED_RESOURCES.md")
            .split("### Platform stale-reading banners\n", 1)[1]
            .split("\n## ", 1)[0]
            .split()
        )
        surface = doc("frontend-modern/src/features/truenas/TrueNASPageSurface.tsx")
        helper = doc("frontend-modern/src/features/platformPage/staleSourceSummary.ts")

        self.assertIn("sourceLabel: 'TrueNAS'", surface)
        self.assertIn("moreNoun: ['more system', 'more systems']", surface)
        self.assertIn("affectedNoun: ['alert', 'alerts']", surface)
        self.assertIn("Affected: ${pluralize(affected, options.affectedNoun)}.", helper)

        for phrase in (
            "names up to three affected systems, longest silence first",
            "**TrueNAS collection failed**",
            "`Last TrueNAS reading: ...`",
            "`more system` / `more systems`",
            "`Affected: ... alert` / `alerts`",
        ):
            with self.subTest(banner_phrase=phrase):
                self.assertIn(phrase, banner_text)

    def test_kubernetes_and_vsphere_stale_banner_help_matches_runtime(self):
        banner_text = " ".join(
            doc("docs/UNIFIED_RESOURCES.md")
            .split("### Platform stale-reading banners\n", 1)[1]
            .split("\n## ", 1)[0]
            .split()
        )
        k8s_surface = doc(
            "frontend-modern/src/features/kubernetes/KubernetesPageSurface.tsx"
        )
        vmware_surface = doc(
            "frontend-modern/src/features/vmware/VmwarePageSurface.tsx"
        )
        helper = doc("frontend-modern/src/features/platformPage/staleSourceSummary.ts")

        self.assertIn("sourceLabel: 'Kubernetes'", k8s_surface)
        self.assertIn("moreNoun: ['more cluster', 'more clusters']", k8s_surface)
        self.assertIn("affectedNoun: ['resource', 'resources']", k8s_surface)
        self.assertIn("<Show when={warnings().stale}>", k8s_surface)
        self.assertIn("<Show when={warnings().collection}>", k8s_surface)
        for marker in (
            "sourceLabel: 'vCenter'",
            "['more host', 'more hosts']",
            "['more resource', 'more resources']",
            "Some vSphere collections failed",
            "Some vSphere collection sources are degraded",
            "Some vSphere health readings are stale",
        ):
            with self.subTest(vmware_label=marker):
                self.assertIn(marker, vmware_surface)
        self.assertIn("Last ${options.sourceLabel} reading: ${list}.", helper)
        self.assertIn("Affected: ${pluralize(affected, options.affectedNoun)}.", helper)

        for phrase in (
            "**Some Kubernetes readings are stale** and **Some Kubernetes collection sources are degraded** render independently",
            "both warnings stay visible together when one source is stale and another has a degraded collection source",
            "clearing each warning independently on live recovery",
            "names up to three stale or degraded clusters, longest silence first",
            "`Last Kubernetes reading: ...`",
            "`more cluster` / `more clusters`",
            "**Some vSphere collections failed** identifies explicit vCenter collection errors",
            "The warnings can appear together and clear independently on recovery.",
            "Each warning names up to three affected ESXi hosts, longest silence first",
            "or names affected VMs, datastores, or networks when no ESXi host is affected in that group",
            "`Last vCenter reading: ...`",
            "`more host` / `more hosts`",
            "`more resource` / `more resources`",
        ):
            with self.subTest(banner_phrase=phrase):
                self.assertIn(phrase, banner_text)

        self.assertNotIn("when sources are impaired without staleness", banner_text)
        self.assertNotIn("errored or impaired without staleness", banner_text)

    def test_proxmox_tab_stale_banner_help_matches_runtime(self):
        banner_text = " ".join(
            doc("docs/UNIFIED_RESOURCES.md")
            .split("### Platform stale-reading banners\n", 1)[1]
            .split("\n## ", 1)[0]
            .split()
        )
        ceph_table = doc("frontend-modern/src/features/proxmox/ProxmoxCephTable.tsx")
        repl_table = doc(
            "frontend-modern/src/features/proxmox/ProxmoxReplicationTable.tsx"
        )
        pmg_table = doc(
            "frontend-modern/src/features/proxmox/ProxmoxMailGatewayTable.tsx"
        )
        helper = doc("frontend-modern/src/features/platformPage/staleSourceSummary.ts")

        self.assertIn("sourceLabel: 'Ceph'", ceph_table)
        self.assertIn("moreNoun: ['more cluster', 'more clusters']", ceph_table)
        self.assertIn("sourceLabel: 'Proxmox'", repl_table)
        self.assertIn("['more source', 'more sources']", repl_table)
        self.assertIn("['more node', 'more nodes']", repl_table)
        self.assertIn("sourceLabel: 'Mail Gateway'", pmg_table)
        self.assertIn("moreNoun: ['more gateway', 'more gateways']", pmg_table)
        self.assertIn("Last ${options.sourceLabel} reading: ${list}.", helper)

        for phrase in (
            "names up to three stale sources, longest silence first",
            "For Ceph, check the VE connection in Settings or the reporting host agent. The row detail names the **Last collector** when known.",
            "lists affected Ceph clusters (`Last Ceph reading: ...`, counting additional clusters as `more cluster` / `more clusters`)",
            "lists affected replication nodes or sources (`Last Proxmox reading: ...`, counting additional entries as `more node` / `more nodes` or `more source` / `more sources` when falling back to an instance name)",
            "lists affected Mail Gateways (`Last Mail Gateway reading: ...`, counting additional gateways as `more gateway` / `more gateways`)",
        ):
            with self.subTest(proxmox_banner_phrase=phrase):
                self.assertIn(phrase, banner_text)

    def test_storage_split_collection_failure_banners_match_runtime(self):
        banner_text = " ".join(
            doc("docs/UNIFIED_RESOURCES.md")
            .split("### Platform stale-reading banners\n", 1)[1]
            .split("\n## ", 1)[0]
            .split()
        )
        storage_tsx = doc("frontend-modern/src/components/Storage/Storage.tsx")

        for marker in (
            'data-testid="storage-stale-notice"',
            'data-testid="storage-collection-notice"',
            "Some storage pool readings are stale.",
            "Some storage pool collections failed.",
            "Some physical disk readings are stale.",
            "Some physical disk collections failed.",
        ):
            with self.subTest(storage_marker=marker):
                self.assertIn(marker, storage_tsx)

        for phrase in (
            "**Some storage pool collections failed.**",
            "**Some physical disk collections failed.**",
            "preserving collection-failure precedence across merged records and Ceph pool consolidation",
            "so a stale source cannot hide a collection failure",
            "Both banners can appear together with independent live-ticking detail lines",
        ):
            with self.subTest(storage_banner_phrase=phrase):
                self.assertIn(phrase, banner_text)

    def test_infrastructure_map_collection_error_banner_help_matches_runtime(self):
        banner_text = " ".join(
            doc("docs/UNIFIED_RESOURCES.md")
            .split("### Platform stale-reading banners\n", 1)[1]
            .split("\n## ", 1)[0]
            .split()
        )
        map_surface = doc(
            "frontend-modern/src/features/infrastructureMap/InfrastructureMapSurface.tsx"
        )
        map_drawer = doc(
            "frontend-modern/src/features/infrastructureMap/InfrastructureMapDrawer.tsx"
        )

        for marker in (
            "Some map collections failed.",
            "Some map collections failed and other readings are stale.",
            "Map readings are stale and some collections failed.",
            "Some map readings are stale.",
            "Map readings are stale.",
        ):
            with self.subTest(map_surface_marker=marker):
                self.assertIn(marker, map_surface)

        self.assertIn("Collection error", map_drawer)

        for phrase in (
            "**Some map collections failed.**",
            "**Some map collections failed and other readings are stale.**",
            "**Map readings are stale and some collections failed.**",
            "**Some map readings are stale.**",
            "**Map readings are stale.**",
            "**POLL ERR** badge on host headers",
            "**Collection error** badges with failure details in the inspector drawer and on affected storage pools",
            "**Critical & warning** filter",
            "avoids leaking resource names under **Hide names** (redacting raw error details as well)",
        ):
            with self.subTest(map_banner_phrase=phrase):
                self.assertIn(phrase, banner_text)

    def test_operator_monitoring_mode_restore_help_matches_runtime(self):
        section_text = " ".join(
            doc("docs/UNIFIED_RESOURCES.md")
            .split("### Operator monitoring modes and restore controls\n", 1)[1]
            .split("\n## ", 1)[0]
            .split()
        )
        operator_api = doc("frontend-modern/src/api/resourceOperatorState.ts")
        alert_panel = doc("frontend-modern/src/features/alerts/AlertIntentPolicyPanel.tsx")
        pbs_table = doc("frontend-modern/src/features/proxmox/ProxmoxBackupServersTable.tsx")

        for marker in (
            "buildNormalMonitoringOperatorStateInput",
            "badgeLabel: 'Alerts muted'",
            "badgeLabel: 'Expected offline'",
            "badgeLabel: 'Retired'",
            "monitoringMode: 'normal'",
            "intentionallyOffline: false",
        ):
            with self.subTest(operator_api_marker=marker):
                self.assertIn(marker, operator_api)

        for marker in (
            "Resource monitoring mode:",
            "Resume normal monitoring",
            "buildNormalMonitoringOperatorStateInput",
        ):
            with self.subTest(alert_panel_marker=marker):
                self.assertIn(marker, alert_panel)

        for marker in (
            "Resume monitoring",
            "buildNormalMonitoringOperatorStateInput",
        ):
            with self.subTest(pbs_table_marker=marker):
                self.assertIn(marker, pbs_table)

        for phrase in (
            "**Normal monitoring**",
            "**Alerts muted**",
            "**Expected offline**",
            "**Retired**",
            "**Resume monitoring**",
            "**Resource monitoring mode:**",
            "**Resume normal monitoring**",
            "keeping unrelated saved overrides",
            "**Save overrides**",
            "**Clear all overrides**",
        ):
            with self.subTest(operator_help_phrase=phrase):
                self.assertIn(phrase, section_text)

    def test_operator_overrides_load_safety_and_clear_confirmation_help_matches_runtime(self):
        section_text = " ".join(
            doc("docs/UNIFIED_RESOURCES.md")
            .split("### Operator monitoring modes and restore controls\n", 1)[1]
            .split("\n## ", 1)[0]
            .split()
        )
        pbs_text = " ".join(doc("docs/PBS.md").split())
        autonomy_text = " ".join(doc("docs/AI_AUTONOMY.md").split())
        self.assertEqual(
            doc("docs/PBS.md"),
            doc("frontend-modern/public/docs/PBS.md"),
        )
        self.assertEqual(
            doc("docs/AI_AUTONOMY.md"),
            doc("frontend-modern/public/docs/AI_AUTONOMY.md"),
        )

        operator_ui = doc(
            "frontend-modern/src/components/Infrastructure/ResourceOperatorStateSection.tsx"
        )
        for marker in (
            "Operator overrides unavailable",
            "Retry overrides",
            "Previous maintenance window ended.",
            "Clear all operator overrides for this resource?",
            "Clear overrides",
            "Limited (${actionSummary}, ${windowSummary})",
        ):
            with self.subTest(operator_ui_marker=marker):
                self.assertIn(marker, operator_ui)

        for phrase in (
            "**Operator overrides unavailable**",
            "**Retry overrides**",
            "**Clear all operator overrides for this resource?**",
            "**Clear overrides**",
            "**Previous maintenance window ended.**",
            "this resource and its descendants",
            "`Limited (1 action, 01:00–05:00 UTC)`",
            "**Save window** and **Cancel window** stay disabled while draft automatic-action limits have a validation error",
        ):
            with self.subTest(unified_resources_phrase=phrase):
                self.assertIn(phrase, section_text)

        for phrase in (
            "confirm **Clear overrides**",
            "**Operator overrides unavailable**",
            "**Retry overrides**",
        ):
            with self.subTest(pbs_phrase=phrase):
                self.assertIn(phrase, pbs_text)

        for phrase in (
            "**Clear all overrides** asks for inline confirmation (**Clear overrides**)",
            "**Operator overrides unavailable**",
            "**Retry overrides**",
            "`Limited (1 action, 01:00–05:00 UTC)`",
        ):
            with self.subTest(ai_autonomy_phrase=phrase):
                self.assertIn(phrase, autonomy_text)


if __name__ == "__main__":
    unittest.main()
