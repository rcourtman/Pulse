#!/usr/bin/env python3
"""Bind Unified Resources Help vSphere and Map stale-reading banners to live frontend source.

Documentation consistency checks only, not live vSphere or Infrastructure Map runtime tests.
"""

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]


def doc_text(rel: str) -> str:
    return (ROOT / rel).read_text(encoding="utf-8")


def norm(text: str) -> str:
    return " ".join(text.split())


class UnifiedResourcesStaleHelpDocsTest(unittest.TestCase):
    def test_unified_resources_mirror_matches_canonical_doc(self):
        self.assertEqual(
            doc_text("docs/UNIFIED_RESOURCES.md"),
            doc_text("frontend-modern/public/docs/UNIFIED_RESOURCES.md"),
        )

    def test_unified_resources_documents_vsphere_tab_stale_banners(self):
        doc = norm(doc_text("docs/UNIFIED_RESOURCES.md"))
        for phrase in (
            "**VMware vSphere Overview, Storage, Networks, and Activity**",
            "**Some vSphere health readings are stale**",
            "**vSphere → Storage** (`/vmware/storage`, **Some vSphere datastore readings are stale.**)",
            "**vSphere → Networks** (`/vmware/networks`, **Some vSphere network readings are stale.**)",
            "**vSphere → Activity** (`/vmware/activity`, **Some vSphere activity readings are stale.**)",
            "hiding when filters narrow to current-only rows, on agent-only staleness, or when live vCenter polling recovers",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        self.assertIn(
            "Some vSphere datastore readings are stale.",
            doc_text("frontend-modern/src/features/vmware/VsphereDatastoresTable.tsx"),
        )
        self.assertIn(
            "Some vSphere network readings are stale.",
            doc_text("frontend-modern/src/features/vmware/VsphereNetworksTable.tsx"),
        )
        self.assertIn(
            "Some vSphere activity readings are stale.",
            doc_text("frontend-modern/src/features/vmware/VsphereActivityTable.tsx"),
        )

    def test_unified_resources_documents_infrastructure_map_stale_banners(self):
        doc = norm(doc_text("docs/UNIFIED_RESOURCES.md"))
        for phrase in (
            "**Infrastructure Map** (`/map`)",
            "**Some map readings are stale.**",
            "**Map readings are stale.**",
            "**By host** and **By role** layouts",
            "prevents affected tiles from showing a green **Healthy** dot",
            "avoids leaking resource names under **Hide names**",
            "clears automatically on live recovery",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        map_surface = doc_text(
            "frontend-modern/src/features/infrastructureMap/InfrastructureMapSurface.tsx"
        )
        for marker in (
            "headline: 'Map readings are stale.'",
            "headline: 'Some map readings are stale.'",
            "hasStaleMapResourceTelemetry",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, map_surface)

    def test_unified_resources_documents_stale_standalone_vm_shutdowns(self):
        doc = norm(doc_text("docs/UNIFIED_RESOURCES.md"))
        for phrase in (
            "**Standalone VMs (`/standalone/vms`):**",
            "On **Machines → VMs**, stale VMs, including guests last reported stopped",
            "join **Attention** instead of **Running** or **Stopped**",
            "appending `· Stale` to the status label",
            "withhold live CPU, memory, disk I/O, and network utilization for VMs last reported stopped",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        vm_model = doc_text(
            "frontend-modern/src/features/standalone/standaloneVmTableModel.ts"
        )
        for marker in (
            "isStandaloneVMLastReportedStopped",
            "if (isStandaloneVMSourceImpaired(resource, parentHost, nowMs)) return 'attention';",
            "if (isStandaloneVMLastReportedStopped(resource)) return 'stopped';",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, vm_model)

        vm_table = doc_text(
            "frontend-modern/src/features/standalone/StandaloneVirtualMachinesTable.tsx"
        )
        for marker in (
            "const isStopped = () => isStandaloneVMLastReportedStopped(vm);",
            "`${stateLabel()} · Stale`",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, vm_table)

    def test_unified_resources_documents_stale_vsphere_host_power_qualifier(self):
        doc = norm(doc_text("docs/UNIFIED_RESOURCES.md"))
        for phrase in (
            "In the **vSphere → Overview** ESXi hosts table, stale rows keep the last reported power state visible next to the stale notice without a green current-power dot:",
            "desktop shows a muted dot for a stale powered-on state with **Last reported** beneath the power label",
            "narrow screens show `Last power: <state>` inline beneath the host name",
            "restoring the current state cue on the first fresh snapshot",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        hosts_table = doc_text(
            "frontend-modern/src/features/vmware/VsphereHostsTable.tsx"
        )
        for marker in (
            "const powerLabelIsRetained = () =>",
            "staleNotice() && powerVariant() === 'success' ? 'muted' : powerVariant();",
            "Last power: {powerLabel()}",
            "Last reported",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, hosts_table)

    def test_unified_resources_documents_docker_compose_health_truthfulness(self):
        doc = norm(doc_text("docs/UNIFIED_RESOURCES.md"))
        for phrase in (
            "**Docker Compose Applications** (`/docker/applications`): **Some Compose application readings are stale.**",
            "shows a green **Healthy** pill only when every container is running and confirms a Docker healthcheck",
            "the row shows **Running** under the **Running normally** filter (compact **Running**)",
            "stay under **Attention** (showing `<N> needs attention` / `<N> need attention` or the amber stale cue)",
            "neutral **Not all running** status (compact **Not all up**, detail `Not all containers report running.`)",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        docker_apps = doc_text(
            "frontend-modern/src/features/docker/DockerApplications.tsx"
        )
        for marker in (
            "label: 'Running normally'",
            "compactLabel: 'Running'",
            "label: 'Not all running'",
            "compactLabel: 'Not all up'",
            "status === 'other' ? 'Not all running' : allHealthy ? 'Healthy' : 'Running'",
            "status === 'other' ? 'Not all containers report running.' : statusLabel",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, docker_apps)

        compose_model = doc_text(
            "frontend-modern/src/features/docker/dockerComposeApplication.ts"
        )
        for marker in (
            "export function summarizeComposeContainers(app: DockerComposeApplication)",
            "allRunning &&= variant === 'success';",
            "allHealthy &&= variant === 'success' && label === 'Healthy';",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, compose_model)


if __name__ == "__main__":
    unittest.main()
