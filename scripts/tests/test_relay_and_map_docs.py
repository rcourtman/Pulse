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
        inspector = (
            ROOT / "frontend-modern/src/features/infrastructureMap/MapInspectorBar.tsx"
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
        self.assertIn("<MapInspectorBar", surface)
        self.assertIn("data-testid=\"infrastructure-map-inspector\"", inspector)
        self.assertIn("data-map-inspector-anomaly=", inspector)
        self.assertIn('aria-label="Pin details"', surface)
        self.assertIn("**Pin details**", map_doc)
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

    def test_relay_doc_matches_home_screen_manifest_and_public_assets(self) -> None:
        relay_doc = (ROOT / "docs/RELAY.md").read_text(encoding="utf-8")
        index_html = (ROOT / "frontend-modern/index.html").read_text(encoding="utf-8")
        manifest = json.loads(
            (ROOT / "frontend-modern/public/manifest.webmanifest").read_text(encoding="utf-8")
        )
        router = (ROOT / "internal/api/router.go").read_text(encoding="utf-8")
        embed = (ROOT / "internal/api/frontend_embed.go").read_text(encoding="utf-8")

        self.assertEqual(manifest["display"], "standalone")
        self.assertEqual(manifest["start_url"], "./")
        self.assertEqual(manifest["scope"], "./")
        # Browsers fetch a manifest without cookies unless told otherwise, so a
        # proxy with its own sign-in would answer with its sign-in page.
        self.assertIn(
            '<link rel="manifest" href="/manifest.webmanifest" crossorigin="use-credentials" />',
            index_html,
        )
        self.assertIn('href="/apple-touch-icon.png"', index_html)
        self.assertIn('"application/manifest+json"', embed)
        self.assertIn('"image/png"', embed)

        for asset in (
            "/manifest.webmanifest",
            "/apple-touch-icon.png",
            "/pwa-192.png",
            "/pwa-512.png",
            "/pwa-maskable-512.png",
        ):
            with self.subTest(asset=asset):
                self.assertIn(f'req.URL.Path == "{asset}"', router)
                self.assertIn(f"`{asset}`", relay_doc)

        self.assertIn("## Using Pulse on Your Phone (Add to Home Screen)", relay_doc)
        self.assertIn("application/manifest+json", relay_doc)
        self.assertIn('display: "standalone"', relay_doc)
        self.assertIn("without requiring a signed-in session", relay_doc)
        self.assertIn("does not\n  install a service worker", relay_doc)
        self.assertIn("only offer to install Pulse when you open it over\n  HTTPS", relay_doc)


if __name__ == "__main__":
    unittest.main()
