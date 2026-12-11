#!/usr/bin/env python3
"""Verify Relay API reference and released Map inspector documentation against live source."""

import json
from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]


class RelayAndMapDocsTest(unittest.TestCase):
    def test_shipped_mirrors_match_repo_docs(self) -> None:
        for name in (
            "RELAY.md",
            "MAP.md",
            "README.md",
            "AVAILABILITY.md",
            "API.md",
            "FAQ.md",
            "MIGRATION_UNIFIED_NAV.md",
        ):
            with self.subTest(doc=name):
                self.assertEqual(
                    (ROOT / "docs" / name).read_bytes(),
                    (ROOT / "frontend-modern/public/docs" / name).read_bytes(),
                )

    def test_relay_api_reference_matches_router_routes(self) -> None:
        relay_doc = (ROOT / "docs/RELAY.md").read_text(encoding="utf-8")
        router = (ROOT / "internal/api/router_routes_ai_relay.go").read_text(encoding="utf-8")
        scopes = (ROOT / "pkg/auth/scopes.go").read_text(encoding="utf-8")

        routes = (
            ("GET", "/api/settings/relay"),
            ("PUT", "/api/settings/relay"),
            ("GET", "/api/settings/relay/status"),
            ("GET", "/api/onboarding/qr"),
            ("POST", "/api/onboarding/validate"),
            ("GET", "/api/onboarding/deep-link"),
        )
        for method, path in routes:
            with self.subTest(route=f"{method} {path}"):
                self.assertIn(f'"{method} {path}"', router)
                self.assertIn(f"| `{method}` | `{path}` |", relay_doc)

        self.assertIn('ScopeRelayMobileAccess = "relay:mobile:access"', scopes)
        self.assertIn("ensureSettingsReadScope(r.config, w, req)", router)
        self.assertIn("`relay` licence entitlement", relay_doc)
        self.assertIn("administrator access for browser sessions", relay_doc)
        self.assertIn("`relay:mobile:access` or `settings:read`", relay_doc)

    def test_relay_doc_matches_retirement_policy_and_live_settings_labels(self) -> None:
        relay_doc = (ROOT / "docs/RELAY.md").read_text(encoding="utf-8")
        panel = (
            ROOT / "frontend-modern/src/components/Settings/RelaySettingsPanel.tsx"
        ).read_text(encoding="utf-8")
        presentation = (
            ROOT / "frontend-modern/src/utils/relayPresentation.ts"
        ).read_text(encoding="utf-8")

        self.assertIn("Allow Pulse Mobile connections", panel)
        self.assertIn("31 March 2027", presentation)
        self.assertIn("activation key", presentation)

        self.assertNotIn("early access", relay_doc.lower())
        self.assertNotIn("relay and pro customers", relay_doc.lower())
        self.assertNotIn("toggle relay **on**", relay_doc.lower())
        self.assertIn("**Allow Pulse Mobile connections**", relay_doc)
        self.assertIn("31 March 2027", relay_doc)
        self.assertIn("Relay is no longer sold", relay_doc)
        self.assertIn("existing licences with the `relay` entitlement", relay_doc)
        self.assertIn("activation key", relay_doc)
        self.assertIn("https://pulserelay.pro/download.html", relay_doc)

    def test_map_doc_describes_bottom_inspector_bar_and_is_linked_when_released(self) -> None:
        map_doc = (ROOT / "docs/MAP.md").read_text(encoding="utf-8")
        surface = (
            ROOT / "frontend-modern/src/features/infrastructureMap/InfrastructureMapSurface.tsx"
        ).read_text(encoding="utf-8")
        docs_readme = (ROOT / "docs/README.md").read_text(encoding="utf-8")
        availability_doc = (ROOT / "docs/AVAILABILITY.md").read_text(encoding="utf-8")
        faq_doc = (ROOT / "docs/FAQ.md").read_text(encoding="utf-8")
        nav_doc = (ROOT / "docs/MIGRATION_UNIFIED_NAV.md").read_text(encoding="utf-8")
        releases = json.loads(
            (ROOT / "frontend-modern/src/utils/featureReleases.json").read_text(encoding="utf-8")
        )

        self.assertEqual(releases["infrastructureMap"]["stage"], "released")
        self.assertEqual(releases["standaloneVms"]["stage"], "released")
        self.assertIn("data-testid=\"infrastructure-map-inspector\"", surface)
        self.assertIn("data-map-inspector-anomaly=", surface)
        self.assertIn("bottom inspector bar", map_doc)
        self.assertIn("touch card", map_doc)
        self.assertNotIn("hover tooltips", map_doc.lower())
        self.assertNotIn("tile tooltips", map_doc.lower())
        self.assertNotIn("host tooltips", map_doc.lower())
        self.assertNotIn("guest tooltips", map_doc.lower())
        self.assertNotIn("check tooltips", map_doc.lower())
        self.assertIn("MAP.md", docs_readme)
        self.assertIn("MAP.md#add-your-router-switch-or-access-point", availability_doc)
        self.assertIn("[See everything on one map](MAP.md)", faq_doc)
        self.assertIn("`/standalone/vms`", faq_doc)
        self.assertIn("Some TrueNAS storage readings are stale.", faq_doc)
        self.assertIn("(Map, Proxmox, Docker, Kubernetes, TrueNAS, vSphere, Machines,", nav_doc)

    def test_docs_index_links_stalled_dashboard_and_stale_reading_banners(self) -> None:
        docs_readme = (ROOT / "docs/README.md").read_text(encoding="utf-8")
        troubleshooting = (ROOT / "docs/TROUBLESHOOTING.md").read_text(encoding="utf-8")
        unified = (ROOT / "docs/UNIFIED_RESOURCES.md").read_text(encoding="utf-8")

        self.assertIn("TROUBLESHOOTING.md#health-is-green-but-the-dashboard-is-stalled", docs_readme)
        self.assertIn("UNIFIED_RESOURCES.md#platform-stale-reading-banners", docs_readme)
        self.assertIn("### Health is green but the dashboard is stalled", troubleshooting)
        self.assertIn("### Platform stale-reading banners", unified)


if __name__ == "__main__":
    unittest.main()
