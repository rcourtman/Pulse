from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]


def norm(text: str) -> str:
    return " ".join(text.split())


class FaqDegradedCollectionAndSsoDocsTest(unittest.TestCase):
    def test_faq_mirror_matches_source(self):
        self.assertEqual(
            (ROOT / "docs/FAQ.md").read_bytes(),
            (ROOT / "frontend-modern/public/docs/FAQ.md").read_bytes(),
        )

    def test_faq_documents_vsphere_degraded_collection_and_search(self):
        faq = norm(
            (ROOT / "docs/FAQ.md")
            .read_text(encoding="utf-8")
            .split("### No data showing?\n", 1)[1]
            .split("\n### ", 1)[0]
        )
        for phrase in (
            "**Collection error** on affected ESXi host rows when vCenter collection fails",
            "vSphere host, datastore, network, and VM search indexes stale labels and recorded vCenter collection-error messages",
            "**Some vSphere collections failed**",
            "**Some vSphere collection sources are degraded**",
            "`New alarms may be missing, and older alarms may still be listed. Check collection status for your vCenter connections in Settings.`",
            "an empty Health list is qualified rather than claiming no active issues",
        ):
            with self.subTest(doc="FAQ.md", phrase=phrase):
                self.assertIn(phrase, faq)

        surface = norm(
            (ROOT / "frontend-modern/src/features/vmware/VmwarePageSurface.tsx").read_text(
                encoding="utf-8"
            )
        )
        for marker in (
            "Some vSphere collections failed",
            "Some vSphere collection sources are degraded",
            "New alarms may be missing, and older alarms may still be listed. Check collection status for your vCenter connections in Settings.",
        ):
            with self.subTest(source="VmwarePageSurface.tsx", marker=marker):
                self.assertIn(marker, surface)

        hosts_table = (
            ROOT / "frontend-modern/src/features/vmware/VsphereHostsTable.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn("Collection error", hosts_table)

    def test_faq_documents_kubernetes_degraded_collection_banner(self):
        faq = norm(
            (ROOT / "docs/FAQ.md")
            .read_text(encoding="utf-8")
            .split("### No data showing?\n", 1)[1]
            .split("\n### ", 1)[0]
        )
        for phrase in (
            "**Collection error** / **Collection degraded**",
            "**Some Kubernetes collection sources are degraded**",
            "`Readiness and alerts may reflect an older report because Pulse could not refresh Kubernetes data. Check the Pulse agent and cluster API connection.`",
        ):
            with self.subTest(doc="FAQ.md", phrase=phrase):
                self.assertIn(phrase, faq)

        surface = norm(
            (
                ROOT
                / "frontend-modern/src/features/kubernetes/KubernetesPageSurface.tsx"
            ).read_text(encoding="utf-8")
        )
        for marker in (
            "Some Kubernetes collection sources are degraded",
            "Readiness and alerts may reflect an older report because Pulse could not refresh Kubernetes data. Check the Pulse agent and cluster API connection.",
        ):
            with self.subTest(source="KubernetesPageSurface.tsx", marker=marker):
                self.assertIn(marker, surface)

    def test_faq_links_sso_outbound_network_boundaries(self):
        faq = norm(
            (ROOT / "docs/FAQ.md")
            .read_text(encoding="utf-8")
            .split("### Can I use Single Sign-On (SSO)?\n", 1)[1]
            .split("\n---", 1)[0]
        )
        self.assertIn(
            "[Outbound network boundaries for IdP fetches](OIDC.md#outbound-network-boundaries-for-idp-fetches)",
            faq,
        )
        oidc = (ROOT / "docs/OIDC.md").read_text(encoding="utf-8")
        self.assertIn("### Outbound network boundaries for IdP fetches", oidc)


if __name__ == "__main__":
    unittest.main()
