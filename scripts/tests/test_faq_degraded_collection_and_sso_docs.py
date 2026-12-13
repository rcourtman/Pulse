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

    def test_faq_documents_docker_collection_error_banners_and_cues(self):
        faq = norm(
            (ROOT / "docs/FAQ.md")
            .read_text(encoding="utf-8")
            .split("### No data showing?\n", 1)[1]
            .split("\n### ", 1)[0]
        )
        for phrase in (
            "Docker **Active Alerts** rows from a Docker source reporting an explicit `error`, `failed`, or `unauthorized` collection failure likewise read **Collection error**",
            "**Some Compose application collections failed.**",
            "**Some Docker Swarm collections failed.**",
            "**Some Docker image collections failed.**",
            "**Some Docker storage collections failed.**",
            "**Some Docker network collections failed.**",
            "`Collection error · <age>`",
            "`Last Docker reading:`",
            "`Last Docker report: <age> ago`",
            "On narrow phone viewports, the inline **Stale data** or **Collection error** cue stacks below the row name",
        ):
            with self.subTest(doc="FAQ.md", phrase=phrase):
                self.assertIn(phrase, faq)

        resource_staleness = (
            ROOT / "frontend-modern/src/features/platformPage/resourceStaleness.ts"
        ).read_text(encoding="utf-8")
        docker_apps = (
            ROOT / "frontend-modern/src/features/docker/DockerApplications.tsx"
        ).read_text(encoding="utf-8")
        docker_shared = (
            ROOT / "frontend-modern/src/features/docker/DockerNativeTableShared.tsx"
        ).read_text(encoding="utf-8")
        docker_images = (
            ROOT / "frontend-modern/src/features/docker/DockerImagesTable.tsx"
        ).read_text(encoding="utf-8")
        docker_networks = (
            ROOT / "frontend-modern/src/features/docker/DockerNetworksTable.tsx"
        ).read_text(encoding="utf-8")

        self.assertIn("export const DOCKER_COLLECTION_ERROR_LABEL = 'Collection error';", resource_staleness)
        self.assertIn("Last Docker report: ${age} ago", resource_staleness)
        self.assertIn("Some Compose application collections failed.", docker_apps)
        self.assertIn("Some Docker Swarm collections failed.", docker_shared)
        self.assertIn("Some Docker storage collections failed.", docker_shared)
        self.assertIn("Some Docker image collections failed.", docker_images)
        self.assertIn("Some Docker network collections failed.", docker_networks)

    def test_faq_documents_truenas_overview_collection_failure_banner(self):
        faq_text = (ROOT / "docs/FAQ.md").read_text(encoding="utf-8")
        truenas_section = norm(
            faq_text.split("### Does Pulse monitor TrueNAS?\n", 1)[1].split("\n### ", 1)[0]
        )
        no_data_section = norm(
            faq_text.split("### No data showing?\n", 1)[1].split("\n### ", 1)[0]
        )
        for phrase in (
            "**TrueNAS → Overview** (`/truenas/overview`)",
            "**TrueNAS collection failed**",
            "**Some TrueNAS readings are stale**",
            "**How to check TrueNAS polling**",
            "[Stale TrueNAS data](TRUENAS.md#stale-truenas-data)",
        ):
            with self.subTest(section="Does Pulse monitor TrueNAS?", phrase=phrase):
                self.assertIn(phrase, truenas_section)

        for phrase in (
            "**TrueNAS collection failed**",
            "`Health alerts may be missing or out of date. Check the affected TrueNAS connections in Settings, even if the Pulse agent is online.`",
            "affected **Systems** rows show **Collection error**",
            "**How to check TrueNAS polling**",
            "[Stale TrueNAS data](TRUENAS.md#stale-truenas-data)",
        ):
            with self.subTest(section="No data showing?", phrase=phrase):
                self.assertIn(phrase, no_data_section)

        surface = norm(
            (
                ROOT
                / "frontend-modern/src/features/truenas/TrueNASPageSurface.tsx"
            ).read_text(encoding="utf-8")
        )
        for marker in (
            "Some TrueNAS readings are stale",
            "TrueNAS collection failed",
            "Health alerts may be missing or out of date. Check the affected TrueNAS connections in Settings, even if the Pulse agent is online.",
            'href="/docs/TRUENAS#stale-truenas-data"',
            "How to check TrueNAS polling",
        ):
            with self.subTest(source="TrueNASPageSurface.tsx", marker=marker):
                self.assertIn(marker, surface)

        truenas_doc = (ROOT / "docs/TRUENAS.md").read_text(encoding="utf-8")
        self.assertIn("stale-truenas-data", truenas_doc)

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
