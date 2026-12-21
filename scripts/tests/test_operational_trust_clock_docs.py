#!/usr/bin/env python3
"""Verify Operational Trust Help documents browser server-clock anchoring."""

from pathlib import Path
import unittest


REPO_ROOT = Path(__file__).resolve().parents[2]
DOC_PATH = REPO_ROOT / "docs/OPERATIONAL_TRUST.md"
MIRROR_PATH = REPO_ROOT / "frontend-modern/public/docs/OPERATIONAL_TRUST.md"


class OperationalTrustClockDocsTest(unittest.TestCase):
    def test_operational_trust_mirror_matches(self) -> None:
        self.assertEqual(
            DOC_PATH.read_bytes(),
            MIRROR_PATH.read_bytes(),
            "frontend-modern/public/docs/OPERATIONAL_TRUST.md must match docs/OPERATIONAL_TRUST.md",
        )

    def test_operational_trust_documents_server_clock_anchoring(self) -> None:
        text = " ".join(DOC_PATH.read_text(encoding="utf-8").split())
        required_phrases = (
            "anchors relative ages and client-side freshness checks to live Pulse server wall time",
            "same-origin non-cached HTTP `Date` response headers",
            "live WebSocket `pong` timestamps",
            "avoids anchoring to monitoring snapshot `lastUpdate` timestamps",
            "engaging above 2.5 seconds of measured skew and releasing below 1.5 seconds",
            "keeps NTP-synced browsers at an exact `0 ms` offset",
            "including v6.10.0",
        )
        for phrase in required_phrases:
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

    def test_operational_trust_documents_collection_errors_watchdog_and_alert_triage(self) -> None:
        text = " ".join(DOC_PATH.read_text(encoding="utf-8").split())
        required_phrases = (
            "Agent collection failed",
            "Collection error · <age>",
            "shown on Machines, Proxmox VE, PBS",
            "NAT64, 6to4, Teredo, or ISATAP",
            "organization administrators also receive HTTP `403`",
            "per-row **Not retried** badge",
            "Failure causes (last 7 days)",
            "Cause (recent list)",
            "Retry retained deliveries",
        )
        for phrase in required_phrases:
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

    def test_operational_trust_documents_system_alert_labels_recovery_links_and_non_recovery_history(
        self,
    ) -> None:
        text = " ".join(DOC_PATH.read_text(encoding="utf-8").split())

        helpers_src = (
            REPO_ROOT / "frontend-modern/src/features/alerts/helpers.ts"
        ).read_text(encoding="utf-8")
        for label in (
            "Monitoring stalled",
            "Watchdog Delivery",
            "Monitoring Interruption",
            "Watchdog State",
            "Notification Delivery",
            "Backup Evaluation",
            "Metrics Persistence",
            "Availability Check",
        ):
            with self.subTest(source="helpers.ts", label=label):
                self.assertIn(f"'{label}'", helpers_src)
                self.assertIn(label, text)

        card_src = (
            REPO_ROOT / "frontend-modern/src/features/alerts/AlertOverviewAlertCard.tsx"
        ).read_text(encoding="utf-8")
        for token in (
            "Check monitoring progress",
            "Review delivery activity",
            "/alerts/notifications#notification-delivery-activity",
            "Open external watchdog",
            "/alerts/notifications#external-watchdog",
            "check monitoring recovery steps",
            "Open Proxmox Backups",
            "Check metrics storage health",
        ):
            with self.subTest(source="AlertOverviewAlertCard.tsx", token=token):
                self.assertIn(token, card_src)
                self.assertIn(token, text)

        history_src = (
            REPO_ROOT / "frontend-modern/src/utils/alertIncidentPresentation.ts"
        ).read_text(encoding="utf-8")
        for token in (
            "moved_to_agent",
            "moved to agent",
            "container_runtime_muted",
            "runtime muted",
            "closed",
        ):
            with self.subTest(source="alertIncidentPresentation.ts", token=token):
                self.assertIn(token, history_src)
                self.assertIn(token, text)

        import_limits_src = (
            REPO_ROOT / "internal/api/configapi/config_import_tenant_limits.go"
        ).read_text(encoding="utf-8")
        self.assertIn("archive.DeadMan.PingURL", import_limits_src)
        self.assertIn("POST /api/config/import", text)
        self.assertIn("deadMan.pingUrl", text)


if __name__ == "__main__":
    unittest.main()
