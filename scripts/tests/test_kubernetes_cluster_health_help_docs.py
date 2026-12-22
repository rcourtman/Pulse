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

    def test_kubernetes_doc_covers_collection_error_and_degraded_cues(self) -> None:
        doc = (ROOT / "docs/KUBERNETES.md").read_text(encoding="utf-8")
        normalized = " ".join(doc.split())

        for phrase in (
            "**Some Kubernetes collection sources are degraded**",
            "Readiness and alerts may reflect an older report because Pulse could not refresh Kubernetes data. Check the Pulse agent and cluster API connection.",
            "**Collection error**",
            "**Collection degraded**",
            "Kubernetes collection error — showing the last report received.",
            "Kubernetes collection is degraded — showing the last report received.",
            "appending `Last Kubernetes report: <age> ago.` for collection errors and degraded collection when the Kubernetes source has a recorded report time",
            "using the Kubernetes source's own last report without borrowing an unrelated host-agent or health-telemetry age",
            "On **Events**, rows keep their **Warning** and **Normal** severity dots and add an amber **Stale data**, **Collection error**, or **Collection degraded** cue beneath the event name (with the live age of the last Kubernetes report when known).",
            "reports stale Kubernetes health telemetry without an unrelated source explaining the staleness",
            "compact inline **Stale data**, **Collection error**, or **Collection degraded** cue beneath the name without duplicating an existing **Stale data**, **Collection error**, or **Collection degraded** status label.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, normalized)

        model_src = (
            ROOT / "frontend-modern/src/features/kubernetes/kubernetesPageModel.ts"
        ).read_text(encoding="utf-8")
        staleness_src = (
            ROOT / "frontend-modern/src/features/platformPage/resourceStaleness.ts"
        ).read_text(encoding="utf-8")
        events_src = (
            ROOT / "frontend-modern/src/features/kubernetes/KubernetesEventsTable.tsx"
        ).read_text(encoding="utf-8")
        record_detail_src = (
            ROOT / "frontend-modern/src/features/kubernetes/KubernetesRecordDetail.tsx"
        ).read_text(encoding="utf-8")
        for marker in (
            "getKubernetesSourceFreshnessNotice,",
            "const freshness = getKubernetesSourceFreshnessNotice(resource);",
            "return { variant: 'warning', label: freshness.label };",
        ):
            with self.subTest(model_marker=marker):
                self.assertIn(marker, model_src)
        for marker in (
            "getResourceSourceStatus(resource, 'kubernetes')?.lastSeen",
            "resolveResourceStaleAge(k8sLastSeen, null, nowMs)",
            "Last Kubernetes report: ${age} ago.",
        ):
            with self.subTest(staleness_marker=marker):
                self.assertIn(marker, staleness_src)
        self.assertIn('staleScope="event"', events_src)
        self.assertIn("label={freshness()?.label}", record_detail_src)
        self.assertIn("age={freshness()?.age}", record_detail_src)

    def test_kubernetes_doc_covers_named_stale_cluster_banner_detail(self) -> None:
        surface = (
            ROOT / "frontend-modern/src/features/kubernetes/KubernetesPageSurface.tsx"
        ).read_text(encoding="utf-8")
        helper = (
            ROOT / "frontend-modern/src/features/platformPage/staleSourceSummary.ts"
        ).read_text(encoding="utf-8")
        doc = (ROOT / "docs/KUBERNETES.md").read_text(encoding="utf-8")
        normalized = " ".join(doc.split())

        for marker in (
            "sourceLabel: 'Kubernetes'",
            "moreNoun: ['more cluster', 'more clusters']",
            "affectedNoun: ['resource', 'resources']",
            "kubernetes-stale-readings-detail",
        ):
            with self.subTest(surface_marker=marker):
                self.assertIn(marker, surface)

        self.assertIn("Last ${options.sourceLabel} reading: ${list}.", helper)
        self.assertIn("Affected: ${pluralize(affected, options.affectedNoun)}.", helper)

        for phrase in (
            "naming up to three stale or degraded clusters, longest silence first",
            "`Last Kubernetes reading: ...`",
            "`more cluster` / `more clusters`",
            "from the Kubernetes source rather than a linked host agent's refresh time",
            "`Affected: ... resource` / `resources`",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, normalized)

    def test_faq_documents_kubernetes_collection_error_degraded_and_live_ages(
        self,
    ) -> None:
        faq_doc = (ROOT / "docs/FAQ.md").read_text(encoding="utf-8")
        public_faq_doc = (ROOT / "frontend-modern/public/docs/FAQ.md").read_text(
            encoding="utf-8"
        )
        self.assertEqual(faq_doc, public_faq_doc)

        normalized = " ".join(faq_doc.split())
        for phrase in (
            "adding the live last-reading age from the Kubernetes source's own last report without borrowing an unrelated host-agent or health-telemetry age",
            "compact inline **Stale data**, **Collection error**, or **Collection degraded** cue (without duplicating an existing **Stale data**, **Collection error**, or **Collection degraded** status label)",
            "`Kubernetes collection error — showing the last report received.`",
            "`Kubernetes collection is degraded — showing the last report received.`",
            "appending `Last Kubernetes report: <age> ago.` when the Kubernetes source has a recorded report time",
        ):
            with self.subTest(doc="FAQ.md", phrase=phrase):
                self.assertIn(phrase, normalized)

    def test_kubernetes_doc_matches_server_clock_anchoring_in_runtime_source(
        self,
    ) -> None:
        doc = (ROOT / "docs/KUBERNETES.md").read_text(encoding="utf-8")
        normalized = " ".join(doc.split())
        staleness_src = (
            ROOT / "frontend-modern/src/features/platformPage/resourceStaleness.ts"
        ).read_text(encoding="utf-8")
        summary_src = (
            ROOT / "frontend-modern/src/features/platformPage/staleSourceSummary.ts"
        ).read_text(encoding="utf-8")

        self.assertIn("nowMs = getServerNow()", staleness_src)
        self.assertIn("getServerNow()", summary_src)

        for phrase in (
            "**Server-anchored silence ages.**",
            "compare timestamps against live Pulse server wall time",
            "same-origin non-cached HTTP `Date` headers and WebSocket `pong` timestamps",
            "Published releases through `v6.10.0` do not yet include this server-clock anchoring",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, normalized)


if __name__ == "__main__":
    unittest.main()
