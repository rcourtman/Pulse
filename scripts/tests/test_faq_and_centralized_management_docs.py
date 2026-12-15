#!/usr/bin/env python3
"""Verify FAQ and Centralized Management Help match #6888, #6885, and #6899 runtime UI."""

from __future__ import annotations

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]
FAQ_DOC = ROOT / "docs/FAQ.md"
FAQ_SHIPPED = ROOT / "frontend-modern/public/docs/FAQ.md"
CM_DOC = ROOT / "docs/CENTRALIZED_MANAGEMENT.md"
CM_SHIPPED = ROOT / "frontend-modern/public/docs/CENTRALIZED_MANAGEMENT.md"


class FaqAndCentralizedManagementDocsTest(unittest.TestCase):
    def test_shipped_mirrors_match_sources(self):
        self.assertEqual(FAQ_DOC.read_bytes(), FAQ_SHIPPED.read_bytes())
        self.assertEqual(CM_DOC.read_bytes(), CM_SHIPPED.read_bytes())

    def test_faq_matches_alert_delivery_cause_filter_and_row_not_retried(self):
        faq_norm = " ".join(FAQ_DOC.read_text(encoding="utf-8").split())
        health_card = (
            ROOT / "frontend-modern/src/features/alerts/AlertDeliveryHealthCard.tsx"
        ).read_text(encoding="utf-8")
        log_card = (
            ROOT / "frontend-modern/src/features/alerts/AlertDeliveryLogCard.tsx"
        ).read_text(encoding="utf-8")

        self.assertIn("Failure causes (last {failureWindowDays()} days)", health_card)
        self.assertIn("Filter Recent delivery activity by", health_card)
        self.assertIn("Clear ${item.label} filter in Recent delivery activity", health_card)
        self.assertIn("Not retried", log_card)

        self.assertIn("on each matching row in **Recent delivery activity**", faq_norm)
        self.assertIn(
            "Select any cause in **Failure causes (last 7 days)** to filter **Recent delivery activity** to that cause",
            faq_norm,
        )
        self.assertIn(
            "Causes marked **Not retried** will fail again on retry unless the problem was fixed outside Pulse",
            faq_norm,
        )

    def test_centralized_management_matches_machines_collection_error_and_server_clock(self):
        cm_norm = " ".join(CM_DOC.read_text(encoding="utf-8").split())
        staleness = (
            ROOT / "frontend-modern/src/features/standalone/standaloneStaleness.ts"
        ).read_text(encoding="utf-8")
        clock = (
            ROOT / "frontend-modern/src/utils/relativeTimeClock.ts"
        ).read_text(encoding="utf-8")

        self.assertIn("Agent collection failed", staleness)
        self.assertIn("Agent authentication failed", staleness)
        self.assertIn("Telemetry is stale", staleness)
        self.assertIn("Collection error", staleness)
        self.assertIn("getServerClockOffsetMs", clock)

        self.assertIn(
            "Pulse separates an explicit **Agent collection failed** banner (and per-row **Collection error** label, or **Agent authentication failed** when unauthorized) from quiet **Telemetry is stale** status",
            cm_norm,
        )
        self.assertIn(
            "anchors relative ages to server wall time rather than the browser clock",
            cm_norm,
        )


if __name__ == "__main__":
    unittest.main()
