import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]


class KubernetesClusterHealthHelpDocsTest(unittest.TestCase):
    def test_kubernetes_doc_and_public_copy_stay_identical(self) -> None:
        doc = (ROOT / "docs/KUBERNETES.md").read_text(encoding="utf-8")
        public_doc = (ROOT / "frontend-modern/public/docs/KUBERNETES.md").read_text(
            encoding="utf-8"
        )
        self.assertEqual(doc, public_doc)

    def test_kubernetes_doc_matches_cluster_health_count_labels(self) -> None:
        table_src = (
            ROOT
            / "frontend-modern/src/features/kubernetes/KubernetesClustersTable.tsx"
        ).read_text(encoding="utf-8")
        model_src = (
            ROOT / "frontend-modern/src/features/kubernetes/kubernetesPageModel.ts"
        ).read_text(encoding="utf-8")
        doc = (ROOT / "docs/KUBERNETES.md").read_text(encoding="utf-8")
        normalized = " ".join(doc.split())

        # Bind UI labels in KubernetesClustersTable.tsx and kubernetesPageModel.ts.
        self.assertIn('<span class="text-muted">healthy</span>', table_src)
        self.assertIn("to check", table_src)
        self.assertIn("props.unconfirmedLabel ?? 'unknown'", table_src)
        self.assertIn('unconfirmedLabel="unknown or scaled down"', table_src)
        self.assertIn("label: 'Scaled to 0'", model_src)
        self.assertIn("if (indicator.variant === 'success')", model_src)
        self.assertIn(
            "else if (indicator.variant === 'danger' || indicator.variant === 'warning')",
            model_src,
        )

        # Verify docs/KUBERNETES.md documents each cluster child health cue.
        self.assertIn("### Cluster health counts", doc)
        self.assertIn("<healthy>/<total> healthy", normalized)
        self.assertIn("<n> to check", normalized)
        self.assertIn("<n> unknown", normalized)
        self.assertIn("<n> unknown or scaled down", normalized)
        self.assertIn("Scaled to 0", normalized)
        self.assertIn("omits zero replica counts", normalized)


if __name__ == "__main__":
    unittest.main()
