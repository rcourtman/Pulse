#!/usr/bin/env python3
"""Guardrails for first-wave localized public docs."""

from __future__ import annotations

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]


def read(rel: str) -> str:
    return (ROOT / rel).read_text(encoding="utf-8")


LOCALIZED_DOCS = (
    "docs/i18n/de/README.md",
    "docs/i18n/es/README.md",
    "docs/i18n/fr/README.md",
)

MACHINE_FACING_STRINGS = (
    "export PULSE_VERSION=v",
    "curl -fsSLO \"https://github.com/rcourtman/Pulse/releases/download/${PULSE_VERSION}/install.sh\"",
    "curl -fsSLO \"https://github.com/rcourtman/Pulse/releases/download/${PULSE_VERSION}/install.sh.sshsig\"",
    "ssh-keygen -Y verify",
    "bash install.sh --version \"${PULSE_VERSION}\"",
    "docker run -d",
    "  rcourtman/pulse:v",
    "image: ${PULSE_IMAGE:-rcourtman/pulse:v",
    "docker exec pulse /app/pulse bootstrap-token",
    "kubectl exec -it <pod> -- /app/pulse bootstrap-token",
    "sudo pulse bootstrap-token",
    "Settings → Infrastructure → Install on a host",
    "Settings → System → Plans & Billing",
    "Enter a license key",
    "ppk_live_",
    "http://<your-ip>:7655",
    "/install.sh",
    "https://pulserelay.pro/download.html",
)


class LocalizedPublicDocsTest(unittest.TestCase):
    def test_public_indexes_link_to_localized_getting_started_docs(self) -> None:
        root_readme = read("README.md")
        docs_index = read("docs/README.md")

        self.assertIn("[Deutsch](docs/i18n/de/README.md)", root_readme)
        self.assertIn("[Español](docs/i18n/es/README.md)", root_readme)
        self.assertIn("[Français](docs/i18n/fr/README.md)", root_readme)
        self.assertIn("[Deutsch](i18n/de/README.md)", docs_index)
        self.assertIn("[Español](i18n/es/README.md)", docs_index)
        self.assertIn("[Français](i18n/fr/README.md)", docs_index)

    def test_localized_docs_preserve_machine_facing_strings(self) -> None:
        for rel in LOCALIZED_DOCS:
            content = read(rel)
            for value in MACHINE_FACING_STRINGS:
                with self.subTest(path=rel, value=value):
                    self.assertIn(value, content)

    def test_localized_docs_point_back_to_canonical_english_docs(self) -> None:
        for rel in LOCALIZED_DOCS:
            content = read(rel)
            with self.subTest(path=rel):
                self.assertIn("[docs/README.md](../../README.md)", content)
                self.assertIn("[Installation Guide](../../INSTALL.md)", content)
                self.assertIn("[Configuration](../../CONFIGURATION.md)", content)
                self.assertIn("[Troubleshooting](../../TROUBLESHOOTING.md)", content)
                self.assertIn("[Agent Security](../../AGENT_SECURITY.md)", content)
                self.assertIn("[Plans and entitlements](../../PULSE_PRO.md)", content)

    def test_localized_compose_uses_bootstrap_not_shared_credentials(self) -> None:
        for rel in LOCALIZED_DOCS:
            content = read(rel)
            with self.subTest(path=rel):
                self.assertNotIn("secret123", content)
                self.assertNotIn("PULSE_AUTH_USER=", content)
                self.assertNotIn("PULSE_AUTH_PASS=", content)
                self.assertIn("../../CONFIGURATION.md#private-docker-authentication-file", content)
                self.assertIn("docker exec pulse /app/pulse bootstrap-token", content)

    def test_localized_docs_do_not_reintroduce_paid_capacity_claims(self) -> None:
        forbidden = (
            "unlimited",
            "uncapped",
            "no cap",
            "no-cap",
            "sin límite",
            "ilimitado",
            "illimité",
            "sans limite",
            "unbegrenzt",
        )
        for rel in LOCALIZED_DOCS:
            content = read(rel).lower()
            for phrase in forbidden:
                with self.subTest(path=rel, phrase=phrase):
                    self.assertNotIn(phrase, content)


    def test_localized_docs_keep_90_day_history_in_community_and_current_plans_path(self) -> None:
        community_history = {
            "docs/i18n/de/README.md": ("90 Tage Verlauf", "und 90 Tage Verlauf"),
            "docs/i18n/es/README.md": ("historial de 90 días", "e historial de 90 días"),
            "docs/i18n/fr/README.md": ("90 jours d'historique", "et 90 jours d'historique"),
        }
        for rel, (expected, stale_pro_claim) in community_history.items():
            content = read(rel)
            prose = " ".join(content.split())
            with self.subTest(path=rel):
                self.assertIn(expected, prose)
                self.assertNotIn(stale_pro_claim, prose)
                self.assertIn("**Settings → System → Plans & Billing**", content)
                self.assertNotIn("Settings → Plans & Billing → License recovery", content)
                shipped = ROOT / "frontend-modern/public/docs" / rel.removeprefix("docs/")
                self.assertEqual(shipped.read_text(encoding="utf-8"), content)

    def test_localized_docs_include_shipped_pro_runtime_switch_cards(self) -> None:
        plan_section = (
            ROOT / "frontend-modern/src/components/Settings/ProLicensePlanSection.tsx"
        ).read_text(encoding="utf-8")
        for label in (
            "Switch this install to Pulse Pro",
            "Switch to Pulse Pro",
            "Switch this container to Pulse Pro",
            "Sign in to the Pulse Pro registry",
            "Save the Pulse Pro image in .env",
        ):
            self.assertIn(label, plan_section)
        for rel in LOCALIZED_DOCS:
            content = read(rel)
            prose = " ".join(content.split())
            for label in (
                "Switch this install to Pulse Pro",
                "Switch to Pulse Pro",
                "Switch this container to Pulse Pro",
                "PULSE_IMAGE",
                ".env",
                "docker compose up -d",
                "(`beta`/`rc`)",
                "(`rc`)",
                "../../AUTO_UPDATE.md#switching-from-community-to-the-pulse-pro-runtime",
            ):
                with self.subTest(path=rel, label=label):
                    self.assertIn(label, prose)

    def test_localized_docs_cover_hosted_cloud_and_msp_tiers(self) -> None:
        features_go = (ROOT / "pkg/licensing/features.go").read_text(encoding="utf-8")
        self.assertIn('TierMSP', features_go)
        self.assertIn('TierCloud', features_go)
        for rel in LOCALIZED_DOCS:
            content = read(rel)
            prose = " ".join(content.split())
            with self.subTest(path=rel):
                self.assertIn("Pulse Cloud", prose)
                self.assertIn("Pulse Cloud hosted MSP", prose)
                self.assertIn("MSP", prose)
                self.assertIn("../../MSP.md", content)

    def test_localized_docs_and_index_cover_business_tier_and_stale_reading_links(self) -> None:
        docs_index = " ".join(read("docs/README.md").split())
        self.assertIn("Pro and Business remote observation locations", docs_index)
        self.assertIn("relevant Pro or Business capabilities", docs_index)
        troubleshooting_quick_links = (
            "[Stalled dashboard or stale readings](../../TROUBLESHOOTING.md#health-is-green-but-the-dashboard-is-stalled)",
            "[Platform stale-reading banners](../../UNIFIED_RESOURCES.md#platform-stale-reading-banners)",
            "[Saved settings access](../../TROUBLESHOOTING.md#signed-in-but-saved-infrastructure-settings-are-unavailable)",
            "[Agent reinstall token conflict](../../UNIFIED_AGENT.md#commands-enabled-but-remote-control-blocked)",
            "[Un-muting a PBS server](../../PBS.md#un-muting-an-api-only-pbs-server)",
            "[Missing TrueNAS readings](../../TRUENAS.md#stale-truenas-data)",
            "[Missing alert notifications](../../TROUBLESHOOTING.md#test-succeeds-but-real-alerts-are-missing)",
        )
        for rel in LOCALIZED_DOCS:
            content = read(rel)
            prose = " ".join(content.split())
            with self.subTest(path=rel):
                self.assertIn("Business", prose)
                for link in troubleshooting_quick_links:
                    with self.subTest(path=rel, link=link):
                        self.assertIn(link, content)


if __name__ == "__main__":
    unittest.main()
