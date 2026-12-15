#!/usr/bin/env python3
"""Verify WebSocket auto-registration and Proxmox fallback clock Help matches #6899.

Anchors docs/API.md, docs/UNIFIED_AGENT.md, docs/UNIFIED_RESOURCES.md, and
their shipped mirrors in frontend-modern/public/docs/ to
frontend-modern/src/stores/websocket.ts and
frontend-modern/src/components/Infrastructure/resourceDetailMappers.ts.
"""

from __future__ import annotations

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]
API_DOC = ROOT / "docs/API.md"
API_SHIPPED = ROOT / "frontend-modern/public/docs/API.md"
AGENT_DOC = ROOT / "docs/UNIFIED_AGENT.md"
AGENT_SHIPPED = ROOT / "frontend-modern/public/docs/UNIFIED_AGENT.md"
UNIFIED_DOC = ROOT / "docs/UNIFIED_RESOURCES.md"
UNIFIED_SHIPPED = ROOT / "frontend-modern/public/docs/UNIFIED_RESOURCES.md"
WEBSOCKET_SRC = ROOT / "frontend-modern/src/stores/websocket.ts"
MAPPERS_SRC = ROOT / "frontend-modern/src/components/Infrastructure/resourceDetailMappers.ts"


def normalized(path: Path) -> str:
    return " ".join(path.read_text(encoding="utf-8").split())


class WebSocketAndProxmoxServerClockDocsTest(unittest.TestCase):
    def test_shipped_mirrors_match_source_docs(self) -> None:
        for source, mirror in (
            (API_DOC, API_SHIPPED),
            (AGENT_DOC, AGENT_SHIPPED),
            (UNIFIED_DOC, UNIFIED_SHIPPED),
        ):
            with self.subTest(doc=source.name):
                self.assertEqual(
                    source.read_bytes(),
                    mirror.read_bytes(),
                    f"{mirror.relative_to(ROOT)} must match {source.relative_to(ROOT)}",
                )

    def test_api_and_agent_docs_match_websocket_auto_register_server_clock(self) -> None:
        ws_src = WEBSOCKET_SRC.read_text(encoding="utf-8")
        self.assertIn("now = getServerNow()", ws_src)
        self.assertIn("currentConnectionOpenedAtMs + getServerClockOffsetMs()", ws_src)
        self.assertIn("typeof message.data.lastUpdate === 'number'", ws_src)
        self.assertIn(": getServerNow();", ws_src)

        api_doc = normalized(API_DOC)
        for phrase in (
            "compares server-issued `node_auto_registered` timestamps against live server-anchored wall time and the server-offset-adjusted session open time",
            "anchors missing state `lastUpdate` fallbacks to live server wall time",
            "does not drop live auto-registration notifications or skew fallback timestamps",
        ):
            with self.subTest(doc="API.md", phrase=phrase):
                self.assertIn(phrase, api_doc)

        agent_doc = normalized(AGENT_DOC)
        for phrase in (
            "Live WebSocket `node_auto_registered` registration confirmation notifications in the web UI also compare server timestamps against live server-anchored wall time and the server-offset-adjusted session open time",
            "does not silently drop live auto-registration toasts",
        ):
            with self.subTest(doc="UNIFIED_AGENT.md", phrase=phrase):
                self.assertIn(phrase, agent_doc)

    def test_unified_resources_doc_matches_proxmox_fallback_last_seen(self) -> None:
        mappers_src = MAPPERS_SRC.read_text(encoding="utf-8")
        self.assertIn("new Date(getServerNow()).toISOString()", mappers_src)

        unified_doc = normalized(UNIFIED_DOC)
        self.assertIn(
            "Proxmox node detail fallback `lastSeen` timestamps (when a resource omits `lastSeen`) and missing WebSocket state `lastUpdate` fallbacks also anchor to live server wall time rather than raw browser clock time.",
            unified_doc,
        )


if __name__ == "__main__":
    unittest.main()
