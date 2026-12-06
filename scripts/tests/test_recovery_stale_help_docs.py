import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]


class RecoveryStaleHelpDocsTest(unittest.TestCase):
    def test_recovery_doc_and_public_copy_stay_identical(self) -> None:
        doc = (ROOT / "docs/RECOVERY.md").read_text(encoding="utf-8")
        public_doc = (ROOT / "frontend-modern/public/docs/RECOVERY.md").read_text(
            encoding="utf-8"
        )
        self.assertEqual(doc, public_doc)

    def test_recovery_doc_covers_truenas_protection_and_k8s_stale_banners(self) -> None:
        doc = (ROOT / "docs/RECOVERY.md").read_text(encoding="utf-8")
        normalized = " ".join(doc.split())
        truenas_table = (
            ROOT / "frontend-modern/src/features/truenas/TrueNASProtectionTable.tsx"
        ).read_text(encoding="utf-8")
        k8s_surface = (
            ROOT / "frontend-modern/src/features/kubernetes/KubernetesPageSurface.tsx"
        ).read_text(encoding="utf-8")

        self.assertIn("sourceLabel: 'TrueNAS'", truenas_table)
        self.assertIn("moreNoun: ['more system', 'more systems']", truenas_table)
        self.assertIn('aria-live="off"', truenas_table)
        self.assertIn("sourceLabel: 'Kubernetes'", k8s_surface)
        self.assertIn("moreNoun: ['more cluster', 'more clusters']", k8s_surface)
        self.assertIn("affectedNoun: ['resource', 'resources']", k8s_surface)
        self.assertIn('aria-live="off"', k8s_surface)

        for phrase in (
            "Some TrueNAS protection readings are stale.",
            "Affected snapshot and replication outcomes reflect the last successful TrueNAS poll. Newer runs or failures may be missing.",
            "Last TrueNAS reading: ...",
            "naming up to three affected TrueNAS systems, longest silence first",
            "more system",
            "more systems",
            "coexists with refresh-failure alerts",
            "Some Kubernetes readings are stale",
            "Some Kubernetes collection sources are degraded",
            "Last Kubernetes reading: ...",
            "naming up to three stale or degraded clusters, longest silence first",
            "more cluster",
            "more clusters",
            "Affected: ... resource",
            "resources",
            "without re-announcing the status region",
        ):
            self.assertIn(phrase, normalized)
        self.assertIn("KUBERNETES.md#stale-kubernetes-readings", doc)

    def test_recovery_doc_covers_named_proxmox_replication_stale_banner(self) -> None:
        doc = (ROOT / "docs/RECOVERY.md").read_text(encoding="utf-8")
        normalized = " ".join(doc.split())
        table = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxReplicationTable.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn("sourceLabel: 'Proxmox'", table)
        self.assertIn("['more node', 'more nodes']", table)
        self.assertIn("['more source', 'more sources']", table)
        self.assertIn('aria-live="off"', table)
        for phrase in (
            "Some replication job readings are stale.",
            "names up to three affected Proxmox nodes or all-stale connections, longest silence first",
            "Last Proxmox reading: ...",
            "deduplicating multiple jobs on the same node or connection",
            "(no report for <age>)",
            "more node",
            "more nodes",
            "more source",
            "more sources",
            "ignoring linked-agent timestamps",
            "ticking live without re-announcing the status region",
        ):
            self.assertIn(phrase, normalized)

    def test_recovery_doc_covers_live_ticking_backup_server_stale_ages(self) -> None:
        doc = (ROOT / "docs/RECOVERY.md").read_text(encoding="utf-8")
        normalized = " ".join(doc.split())
        staleness = (
            ROOT / "frontend-modern/src/features/proxmox/proxmoxBackupStaleness.ts"
        ).read_text(encoding="utf-8")
        table = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxBackupServersTable.tsx"
        ).read_text(encoding="utf-8")

        self.assertIn("`PBS data stale · ${age}`", staleness)
        self.assertIn("resolvePBSServerPollStalenessAt", staleness)
        self.assertIn("resolvePBSServerPollStalenessAt", table)
        self.assertIn("useRelativeTimeNow", table)
        self.assertIn("label: 'PBS data'", table)

        for phrase in (
            "sourceStatus.pbs.lastSeen",
            "ticks server header badges (`PBS data stale · <age>` or `PBS data stale`), status indicators, and expanded datastore drawer **PBS data** notices live in lockstep with the top banner",
        ):
            self.assertIn(phrase, normalized)


if __name__ == "__main__":
    unittest.main()
