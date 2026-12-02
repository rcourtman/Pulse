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


if __name__ == "__main__":
    unittest.main()
