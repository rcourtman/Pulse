#!/usr/bin/env python3
"""Verify Reverse Proxy Help documents browser server-clock anchoring and proxy caching rules."""

from pathlib import Path
import unittest


REPO_ROOT = Path(__file__).resolve().parents[2]
DOC_PATH = REPO_ROOT / "docs/REVERSE_PROXY.md"
MIRROR_PATH = REPO_ROOT / "frontend-modern/public/docs/REVERSE_PROXY.md"
TROUBLESHOOTING_PATH = REPO_ROOT / "docs/TROUBLESHOOTING.md"
TROUBLESHOOTING_MIRROR_PATH = REPO_ROOT / "frontend-modern/public/docs/TROUBLESHOOTING.md"
API_CLIENT_PATH = REPO_ROOT / "frontend-modern/src/utils/apiClient.ts"
CLOCK_PATH = REPO_ROOT / "frontend-modern/src/utils/relativeTimeClock.ts"


class ReverseProxyClockDocsTest(unittest.TestCase):
    def test_reverse_proxy_mirror_matches(self) -> None:
        self.assertEqual(
            DOC_PATH.read_bytes(),
            MIRROR_PATH.read_bytes(),
            "frontend-modern/public/docs/REVERSE_PROXY.md must match docs/REVERSE_PROXY.md",
        )

    def test_reverse_proxy_documents_server_clock_anchoring(self) -> None:
        text = " ".join(DOC_PATH.read_text(encoding="utf-8").split())
        required_phrases = (
            "Offset relative ages or false stale checks behind a proxy",
            "same-origin non-cached HTTP `Date` response headers",
            "ignoring responses with an `Age` header greater than `0`",
            "live WebSocket `pong` timestamps",
            "engaging above 2.5 seconds of measured skew and releasing below 1.5 seconds",
            "never anchoring to monitoring snapshot `lastUpdate` timestamps",
            "Keep API responses uncached at the proxy",
            "Published releases through v6.10.0 do not yet include this server-clock anchoring",
        )
        for phrase in required_phrases:
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

    def test_runtime_clock_helpers_still_match_reverse_proxy_docs(self) -> None:
        api_client = API_CLIENT_PATH.read_text(encoding="utf-8")
        clock_src = CLOCK_PATH.read_text(encoding="utf-8")
        self.assertIn("observeServerDateHeader(response.headers.get('Date')", api_client)
        self.assertIn("ageHeader: response.headers.get('Age')", api_client)
        self.assertIn("SERVER_CLOCK_OFFSET_ENGAGE_MS = 2_500", clock_src)
        self.assertIn("SERVER_CLOCK_OFFSET_RELEASE_MS = 1_500", clock_src)

    def test_troubleshooting_routes_clock_skew_stale_checks(self) -> None:
        self.assertEqual(
            TROUBLESHOOTING_PATH.read_bytes(),
            TROUBLESHOOTING_MIRROR_PATH.read_bytes(),
            "frontend-modern/public/docs/TROUBLESHOOTING.md must match docs/TROUBLESHOOTING.md",
        )
        text = TROUBLESHOOTING_PATH.read_text(encoding="utf-8")
        section = text.split("### Health is green but the dashboard is stalled", 1)[1].split(
            "### Proxmox or PBS rejects an HTTP to HTTPS redirect", 1
        )[0]
        normalized = " ".join(section.split())
        required_phrases = (
            "Resources look **Stale** or show an offset `...m ago` age on one browser or behind a reverse proxy",
            "Live metrics with an offset age point to browser or proxy clock skew rather than stopped collection.",
            "same-origin non-cached HTTP `Date` headers and WebSocket `pong` timestamps",
            "(UNIFIED_RESOURCES.md#stale-workload-telemetry)",
            "(REVERSE_PROXY.md#other-issues)",
        )
        for phrase in required_phrases:
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, normalized)


if __name__ == "__main__":
    unittest.main()
