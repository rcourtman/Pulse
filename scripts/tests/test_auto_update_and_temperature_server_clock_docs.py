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
            "Physical-disk staleness checks",
            "`Poll failed · <age>`",
            "anchored to live server wall time",
            "non-cached HTTP `Date` headers",
            "WebSocket `pong` heartbeats",
            "skewed workstation clock",
        ):
            with self.subTest(doc="TEMPERATURE_MONITORING.md", phrase=phrase):
                self.assertIn(phrase, doc)

        disk_src = (
            ROOT / "frontend-modern/src/features/storageBackups/diskPresentation.ts"
        ).read_text(encoding="utf-8")
        self.assertIn("getServerNow", disk_src)


if __name__ == "__main__":
    unittest.main()
