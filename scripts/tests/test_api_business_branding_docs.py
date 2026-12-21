import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
DOCS_DIR = ROOT / "docs"
MIRROR_DIR = ROOT / "frontend-modern" / "public" / "docs"
TARGET_DOCS = ("API.md", "CLOUD.md", "AI_AUTONOMY.md", "UNIFIED_AGENT.md")


class ApiBusinessBrandingDocsTest(unittest.TestCase):
    def test_mirrors_match_source_docs(self) -> None:
        for name in TARGET_DOCS:
            with self.subTest(doc=name):
                self.assertEqual(
                    (DOCS_DIR / name).read_bytes(),
                    (MIRROR_DIR / name).read_bytes(),
                )

    def test_api_doc_covers_runtime_branding_and_business_tier_entitlements(self) -> None:
        api_doc = (DOCS_DIR / "API.md").read_text(encoding="utf-8")
        routes_go = (
            ROOT / "internal" / "api" / "router_routes_registration.go"
        ).read_text(encoding="utf-8")
        branding_go = (
            ROOT / "internal" / "api" / "runtime_branding.go"
        ).read_text(encoding="utf-8")

        self.assertIn('"/api/runtime/branding"', routes_go)
        self.assertIn("ScopeMonitoringRead", routes_go)
        self.assertIn("ScopeSettingsWrite", routes_go)
        self.assertIn("HandleGetRuntimeBranding", branding_go)
        self.assertIn("HandleUpdateRuntimeBranding", branding_go)
        self.assertIn("featureWhiteLabelValue", branding_go)
        self.assertIn("white_label_required", branding_go)
        self.assertIn("method_not_allowed", branding_go)

        self.assertIn("GET /api/runtime/branding", api_doc)
        self.assertIn("PUT /api/runtime/branding", api_doc)
        self.assertIn("`monitoring:read`", api_doc)
        self.assertIn("`settings:write`", api_doc)
        self.assertIn("`enabled`, `displayName`, `logoDataUrl`", api_doc)
        self.assertIn("`white_label`", api_doc)
        self.assertIn("`405` (`method_not_allowed`)", api_doc)
        self.assertIn(
            "## 💳 License (Pro / Business / Enterprise / legacy Relay & Pro+ / Cloud)",
            api_doc,
        )
        self.assertIn(
            "Requires the `audit_logging` capability (included in Pulse Pro, Business, and Enterprise).",
            api_doc,
        )
        self.assertIn(
            "Requires the `advanced_reporting` capability (included in Pulse Pro, Business, and Enterprise;",
            api_doc,
        )
        self.assertIn(
            "Requires the `agent_profiles` capability (included in Pulse Pro, Business, and Enterprise).",
            api_doc,
        )

    def test_cloud_ai_autonomy_and_unified_agent_docs_include_business_and_enterprise(self) -> None:
        cloud_doc = (DOCS_DIR / "CLOUD.md").read_text(encoding="utf-8")
        ai_doc = (DOCS_DIR / "AI_AUTONOMY.md").read_text(encoding="utf-8")
        agent_doc = (DOCS_DIR / "UNIFIED_AGENT.md").read_text(encoding="utf-8")

        self.assertIn(
            "Community, Pro, Business, Enterprise, legacy Relay/Pro+, and Cloud",
            cloud_doc,
        )
        self.assertIn(
            "Pro / Business / Enterprise / legacy Pro+ / Cloud",
            ai_doc,
        )
        self.assertIn(
            "Pro, Business, Enterprise, continuing Relay, legacy Pro+, or Cloud license",
            ai_doc,
        )
        self.assertIn(
            "## Remote Configuration (Agent Profiles, Pro/Business/Enterprise/legacy Pro+/Cloud)",
            agent_doc,
        )
        self.assertIn(
            "Pro, Business, Enterprise, legacy Pro+, and Cloud can push centralized settings to agents via Agent Profiles.",
            agent_doc,
        )


if __name__ == "__main__":
    unittest.main()
