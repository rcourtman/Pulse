import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]


def norm(text: str) -> str:
    return " ".join(text.split())


class AutoUpdateAndTemperatureServerClockDocsTest(unittest.TestCase):
    def test_auto_update_help_documents_server_anchored_clocks_and_matches_mirror(self) -> None:
        source_path = ROOT / "docs/AUTO_UPDATE.md"
        mirror_path = ROOT / "frontend-modern/public/docs/AUTO_UPDATE.md"
        self.assertEqual(source_path.read_bytes(), mirror_path.read_bytes())

        doc = norm(source_path.read_text(encoding="utf-8"))
        for phrase in (
            "Settings → Infrastructure → Connections",
            "Agent Doctor",
            "local elapsed time matching that recorded movement timestamp",
            "live WebSocket auto-registration notifications",
            "anchored to live server wall time",
            "non-cached HTTP `Date` headers",
            "WebSocket `pong` heartbeats",
            "skewed workstation clock",
        ):
            with self.subTest(doc="AUTO_UPDATE.md", phrase=phrase):
                self.assertIn(phrase, doc)

        connections_src = (
            ROOT / "frontend-modern/src/components/Settings/connectionsTableModel.ts"
        ).read_text(encoding="utf-8")
        doctor_src = (
            ROOT
            / "frontend-modern/src/components/Settings/infrastructureAgentUpdateCommandsModel.ts"
        ).read_text(encoding="utf-8")
        modal_src = (
            ROOT / "frontend-modern/src/components/UpdateProgressModal.tsx"
        ).read_text(encoding="utf-8")
        ws_src = (
            ROOT / "frontend-modern/src/stores/websocket.ts"
        ).read_text(encoding="utf-8")
        self.assertIn("getServerNow", connections_src)
        self.assertIn("getServerNow", doctor_src)
        self.assertIn("getServerClockOffsetMs", modal_src)
        self.assertIn("getServerNow", ws_src)

    def test_ai_autonomy_and_pulse_pro_help_document_6899_clock_boundaries_and_match_mirrors(self) -> None:
        autonomy_source = ROOT / "docs/AI_AUTONOMY.md"
        autonomy_mirror = ROOT / "frontend-modern/public/docs/AI_AUTONOMY.md"
        self.assertEqual(autonomy_source.read_bytes(), autonomy_mirror.read_bytes())

        autonomy_doc = norm(autonomy_source.read_text(encoding="utf-8"))
        for phrase in (
            "Server-issued Patrol investigation start times and thread message ages also anchor to live Pulse server wall time",
            "60-second **Re-investigate** button cooldown stays on local elapsed time",
        ):
            with self.subTest(doc="AI_AUTONOMY.md", phrase=phrase):
                self.assertIn(phrase, autonomy_doc)

        inv_section_src = (
            ROOT / "frontend-modern/src/components/patrol/InvestigationSection.tsx"
        ).read_text(encoding="utf-8")
        inv_messages_src = (
            ROOT / "frontend-modern/src/components/patrol/InvestigationMessages.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn("useRelativeTimeNow", inv_section_src)
        self.assertIn("useRelativeTimeNow", inv_messages_src)

        pro_source = ROOT / "docs/PULSE_PRO.md"
        pro_mirror = ROOT / "frontend-modern/public/docs/PULSE_PRO.md"
        self.assertEqual(pro_source.read_bytes(), pro_mirror.read_bytes())

        pro_doc = norm(pro_source.read_text(encoding="utf-8"))
        for phrase in (
            "Grace-end date formatting and active-window checks anchor to live Pulse server wall time",
            "non-cached HTTP `Date` headers and WebSocket `pong` heartbeats",
        ):
            with self.subTest(doc="PULSE_PRO.md", phrase=phrase):
                self.assertIn(phrase, pro_doc)

        license_src = (
            ROOT / "frontend-modern/src/utils/licensePresentation.ts"
        ).read_text(encoding="utf-8")
        self.assertIn("getServerNow", license_src)

    def test_temperature_help_documents_server_anchored_disk_clocks_and_matches_mirror(self) -> None:
        source_path = ROOT / "docs/TEMPERATURE_MONITORING.md"
        mirror_path = ROOT / "frontend-modern/public/docs/TEMPERATURE_MONITORING.md"
        self.assertEqual(source_path.read_bytes(), mirror_path.read_bytes())

        doc = norm(source_path.read_text(encoding="utf-8"))
        for phrase in (
            "Check the source that stopped reporting. The label clears by itself when readings resume.",
            "**Poll failed** means the last read failed",
            "Ages are measured against the Pulse server's clock, so a wrong clock on your computer does not change them.",
        ):
            with self.subTest(doc="TEMPERATURE_MONITORING.md", phrase=phrase):
                self.assertIn(phrase, doc)

        disk_src = (
            ROOT / "frontend-modern/src/features/storageBackups/diskPresentation.ts"
        ).read_text(encoding="utf-8")
        self.assertIn("getServerNow", disk_src)

    def test_auto_update_and_recovery_help_document_windows_apt_alert_and_import_guards(self) -> None:
        auto_source = ROOT / "docs/AUTO_UPDATE.md"
        auto_mirror = ROOT / "frontend-modern/public/docs/AUTO_UPDATE.md"
        self.assertEqual(auto_source.read_bytes(), auto_mirror.read_bytes())

        auto_doc = norm(auto_source.read_text(encoding="utf-8"))
        for phrase in (
            "pulse-agent-*.exe",
            "PULSE_ENABLE_APT_UPDATE_CHECKS=true",
            "Package update checks (APT)",
            "Monitoring stalled",
            "Watchdog Delivery",
            "Monitoring Interruption",
            "Watchdog State",
            "Notification Delivery",
            "Backup Evaluation",
            "Metrics Persistence",
            "Availability Check",
            "Review delivery activity",
            "Open external watchdog",
            "Open Proxmox Backups",
            "Check metrics storage health",
            "moved to agent",
            "runtime muted",
            "Retry overrides",
            "Clear all overrides",
        ):
            with self.subTest(doc="AUTO_UPDATE.md", phrase=phrase):
                self.assertIn(phrase, auto_doc)

        recovery_source = ROOT / "docs/RECOVERY.md"
        recovery_mirror = ROOT / "frontend-modern/public/docs/RECOVERY.md"
        self.assertEqual(recovery_source.read_bytes(), recovery_mirror.read_bytes())

        recovery_doc = norm(recovery_source.read_text(encoding="utf-8"))
        for phrase in (
            "tenant outbound destination policy",
            "deadMan.pingUrl",
            "HTTP `403`",
            "Open Proxmox Backups",
        ):
            with self.subTest(doc="RECOVERY.md", phrase=phrase):
                self.assertIn(phrase, recovery_doc)

        import_src = (
            ROOT / "internal/api/configapi/config_import_tenant_limits.go"
        ).read_text(encoding="utf-8")
        self.assertIn("archive.DeadMan.PingURL", import_src)

        agent_update_src = (
            ROOT / "internal/agentupdate/update.go"
        ).read_text(encoding="utf-8")
        self.assertIn('agentName + "-*.exe"', agent_update_src)

        alert_helpers_src = (
            ROOT / "frontend-modern/src/features/alerts/helpers.ts"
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
            self.assertIn(label, alert_helpers_src)

        alert_card_src = (
            ROOT / "frontend-modern/src/features/alerts/AlertOverviewAlertCard.tsx"
        ).read_text(encoding="utf-8")
        for link_text in (
            "Check monitoring progress",
            "Review delivery activity",
            "Open external watchdog",
            "check monitoring recovery steps",
            "Open Proxmox Backups",
            "Check metrics storage health",
        ):
            self.assertIn(link_text, alert_card_src)

        incident_src = (
            ROOT / "frontend-modern/src/utils/alertIncidentPresentation.ts"
        ).read_text(encoding="utf-8")
        self.assertIn("moved to agent", incident_src)
        self.assertIn("runtime muted", incident_src)

        overrides_src = (
            ROOT / "frontend-modern/src/components/Infrastructure/ResourceOperatorStateSection.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn("Retry overrides", overrides_src)
        self.assertIn("Clear all overrides", overrides_src)


if __name__ == "__main__":
    unittest.main()
