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
            "names up to three stale systems, longest silence first",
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
        self.assertIn("sourceLabel: 'vCenter'", vmware_surface)
        self.assertIn("moreNoun: ['more host', 'more hosts']", vmware_surface)
        self.assertIn("affectedNoun: ['resource', 'resources']", vmware_surface)
        self.assertIn("Last ${options.sourceLabel} reading: ${list}.", helper)
        self.assertIn("Affected: ${pluralize(affected, options.affectedNoun)}.", helper)

        for phrase in (
            "names up to three stale or degraded clusters, longest silence first",
            "`Last Kubernetes reading: ...`",
            "`more cluster` / `more clusters`",
            "name up to three stale or degraded ESXi hosts, longest silence first",
            "`Last vCenter reading: ...`",
            "`more host` / `more hosts`",
            "`Affected: ... resource` / `resources`",
        ):
            with self.subTest(banner_phrase=phrase):
                self.assertIn(phrase, banner_text)


if __name__ == "__main__":
    unittest.main()
