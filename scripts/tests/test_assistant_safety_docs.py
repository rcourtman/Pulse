#!/usr/bin/env python3
"""Verify Assistant Safety Help matches the shipped mirror and fetch_url bounds."""

from pathlib import Path
import unittest


REPO_ROOT = Path(__file__).resolve().parents[2]
DOC_PATH = REPO_ROOT / "docs/ASSISTANT_SAFETY.md"
MIRROR_PATH = REPO_ROOT / "frontend-modern/public/docs/ASSISTANT_SAFETY.md"
AI_SERVICE_PATH = REPO_ROOT / "internal/ai/service.go"


class AssistantSafetyDocsTest(unittest.TestCase):
    def test_assistant_safety_mirror_matches(self) -> None:
        self.assertEqual(
            DOC_PATH.read_bytes(),
            MIRROR_PATH.read_bytes(),
            "frontend-modern/public/docs/ASSISTANT_SAFETY.md must match docs/ASSISTANT_SAFETY.md",
        )

    def test_assistant_safety_documents_fetch_url_metadata_floor_and_pinned_dialing(self) -> None:
        text = " ".join(DOC_PATH.read_text(encoding="utf-8").split())
        required_phrases = (
            "unconditional cloud metadata floor ahead of both `PULSE_AI_ALLOW_LOOPBACK` and `PULSE_AI_ALLOW_PRIVATE_IPS`",
            "`metadata.google.internal`",
            "`169.254.169.254`",
            "`168.63.129.16`",
            "`100.100.100.200`",
            "`192.0.0.192`",
            "`fd00:ec2::254`",
            "`fd20:ce::254`",
            "IPv6 transition addresses embedding blocked IPv4 destinations",
            "resolves and checks every destination IP address and dials only the checked numeric addresses",
        )
        for phrase in required_phrases:
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

    def test_fetch_url_runtime_enforces_metadata_floor_and_pinned_dialing(self) -> None:
        source = AI_SERVICE_PATH.read_text(encoding="utf-8")
        self.assertIn("securityutil.IsCloudMetadataHostname", source)
        self.assertIn("securityutil.IsCloudMetadataIP", source)
        self.assertIn("securityutil.EmbeddedIPv4Candidates", source)
        self.assertIn("securityutil.DialPinnedIPs", source)


if __name__ == "__main__":
    unittest.main()
