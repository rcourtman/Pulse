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
        self.assertIn("getServerNow", connections_src)
        self.assertIn("getServerNow", doctor_src)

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
