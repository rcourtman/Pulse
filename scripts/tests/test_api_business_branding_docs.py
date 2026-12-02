#!/usr/bin/env python3
"""Verify API.md and CLOUD.md (and Help mirrors) cover Business tier and runtime branding."""

from pathlib import Path
import unittest


REPO_ROOT = Path(__file__).resolve().parents[2]
API_DOC = REPO_ROOT / "docs" / "API.md"
API_MIRROR = REPO_ROOT / "frontend-modern" / "public" / "docs" / "API.md"
CLOUD_DOC = REPO_ROOT / "docs" / "CLOUD.md"
CLOUD_MIRROR = REPO_ROOT / "frontend-modern" / "public" / "docs" / "CLOUD.md"


class TestApiBusinessBrandingDocs(unittest.TestCase):
    def test_mirrors_match_source_docs(self) -> None:
        self.assertEqual(API_DOC.read_text(encoding="utf-8"), API_MIRROR.read_text(encoding="utf-8"))
        self.assertEqual(CLOUD_DOC.read_text(encoding="utf-8"), CLOUD_MIRROR.read_text(encoding="utf-8"))

    def test_api_doc_documents_runtime_branding_and_business_tier(self) -> None:
        text = API_DOC.read_text(encoding="utf-8")
        self.assertIn("GET /api/runtime/branding", text)
        self.assertIn("`monitoring:read`", text)
        self.assertIn("`white_label`", text)
        self.assertIn("`displayName`", text)
        self.assertIn("`logoDataUrl`", text)
        self.assertIn("## 💳 License (Pro / Business / Enterprise / legacy Relay & Pro+ / Cloud)", text)
        self.assertIn("Pulse Pro, Business, and Enterprise", text)
        self.assertIn("eligible Pro, Business, and\n  Enterprise licenses", text)

    def test_cloud_doc_links_include_business_and_enterprise(self) -> None:
        text = CLOUD_DOC.read_text(encoding="utf-8")
        self.assertIn(
            "[Plans & Entitlements](PULSE_PRO.md): feature comparison across Community, Pro, Business, Enterprise, legacy Relay/Pro+, and Cloud",
            text,
        )


if __name__ == "__main__":
    unittest.main()
