#!/usr/bin/env python3
"""Verify Unified Agent Help documents standalone staleness cues and server-clock anchoring."""

from pathlib import Path
import unittest


REPO_ROOT = Path(__file__).resolve().parents[2]
DOC_PATH = REPO_ROOT / "docs/UNIFIED_AGENT.md"
MIRROR_PATH = REPO_ROOT / "frontend-modern/public/docs/UNIFIED_AGENT.md"
STANDALONE_STALENESS_PATH = (
    REPO_ROOT / "frontend-modern/src/features/standalone/standaloneStaleness.ts"
)


class UnifiedAgentStaleHelpDocsTest(unittest.TestCase):
    def test_unified_agent_mirror_matches(self) -> None:
        self.assertEqual(
            DOC_PATH.read_bytes(),
            MIRROR_PATH.read_bytes(),
            "frontend-modern/public/docs/UNIFIED_AGENT.md must match docs/UNIFIED_AGENT.md",
        )

    def test_unified_agent_documents_standalone_staleness_and_server_clock(self) -> None:
        text = " ".join(DOC_PATH.read_text(encoding="utf-8").split())
        required_phrases = (
            "inline `Stale · <age>` cue (`Stale data` when no valid post-2000 report time or reported age is known, compact `Stale`)",
            "`Agent has stopped reporting.`",
            "when its last report exceeds 5 minutes.",
            "`stale · <age>` (or `stale`) cue and `Host agent has not reported recently` detail notice",
            "Server-anchored staleness clocks:",
            "same-origin non-cached HTTP `Date` headers and live WebSocket `pong` timestamps, never snapshot `lastUpdate` timestamps",
            "Published releases through v6.10.0 do not yet include this server-clock anchoring.",
        )
        for phrase in required_phrases:
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

    def test_runtime_standalone_staleness_helper_uses_server_clock_and_threshold(self) -> None:
        src = STANDALONE_STALENESS_PATH.read_text(encoding="utf-8")
        self.assertIn("import { getServerNow } from '@/utils/relativeTimeClock';", src)
        self.assertIn("const AGENT_REPORT_STALE_AFTER_MS = 5 * 60 * 1000;", src)
        self.assertIn("nowMs = getServerNow()", src)
        self.assertIn("badge: age ? `Stale · ${age}` : 'Stale data'", src)
        self.assertIn("detailLead: 'Agent has stopped reporting.'", src)
        self.assertIn("const detailLead = 'Host agent has not reported recently';", src)
        self.assertIn("badge: age ? `stale · ${age}` : 'stale'", src)


if __name__ == "__main__":
    unittest.main()
