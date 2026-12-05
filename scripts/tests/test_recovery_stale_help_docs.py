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
        self.assertIn("Some TrueNAS protection readings are stale.", normalized)
        self.assertIn(
            "Affected snapshot and replication outcomes reflect the last successful TrueNAS poll. Newer runs or failures may be missing.",
            normalized,
        )
        self.assertIn("coexists with refresh-failure alerts", normalized)
        self.assertIn("Some Kubernetes readings are stale", normalized)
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


if __name__ == "__main__":
    unittest.main()
