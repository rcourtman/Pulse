#!/usr/bin/env python3
"""Verify Relay API reference and held Map inspector documentation against live source."""

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]


class RelayAndMapDocsTest(unittest.TestCase):
    def test_shipped_mirrors_match_repo_docs(self) -> None:
        for name in ("RELAY.md", "MAP.md"):
            with self.subTest(doc=name):
                self.assertEqual(
                    (ROOT / "docs" / name).read_bytes(),
                    (ROOT / "frontend-modern/public/docs" / name).read_bytes(),
                )

    def test_relay_api_reference_matches_router_routes(self) -> None:
        relay_doc = (ROOT / "docs/RELAY.md").read_text(encoding="utf-8")
        router = (ROOT / "internal/api/router_routes_ai_relay.go").read_text(encoding="utf-8")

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

        self.assertIn("`relay` licence entitlement", relay_doc)
        self.assertIn("`/api/settings/relay*` routes require administrator access", relay_doc)

    def test_map_doc_describes_bottom_inspector_bar_and_stays_unlinked_while_in_build(self) -> None:
        map_doc = (ROOT / "docs/MAP.md").read_text(encoding="utf-8")
        surface = (
            ROOT / "frontend-modern/src/features/infrastructureMap/InfrastructureMapSurface.tsx"
        ).read_text(encoding="utf-8")
        docs_readme = (ROOT / "docs/README.md").read_text(encoding="utf-8")

        self.assertIn("data-testid=\"infrastructure-map-inspector\"", surface)
        self.assertIn("data-map-inspector-anomaly=", surface)
        self.assertIn("bottom inspector bar", map_doc)
        self.assertIn("touch card", map_doc)
        self.assertNotIn("hover tooltips", map_doc.lower())
        self.assertNotIn("tile tooltips", map_doc.lower())
        self.assertNotIn("host tooltips", map_doc.lower())
        self.assertNotIn("guest tooltips", map_doc.lower())
        self.assertNotIn("check tooltips", map_doc.lower())
        self.assertNotIn("MAP.md", docs_readme)


if __name__ == "__main__":
    unittest.main()
