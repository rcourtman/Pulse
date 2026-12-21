#!/usr/bin/env python3
"""Verify Troubleshooting Help routes native hardware sensors and Machine Sensors alerts."""

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]


def norm(text: str) -> str:
    return " ".join(text.split())


class TemperatureTroubleshootingDocsTest(unittest.TestCase):
    def test_troubleshooting_routes_native_sensors_and_machine_sensors_alerts(
        self,
    ) -> None:
        source_path = ROOT / "docs/TROUBLESHOOTING.md"
        mirror_path = ROOT / "frontend-modern/public/docs/TROUBLESHOOTING.md"
        self.assertEqual(source_path.read_bytes(), mirror_path.read_bytes())

        raw = source_path.read_text(encoding="utf-8")
        marker = "#### Temperature data missing\n"
        self.assertIn(marker, raw)
        section = norm(raw.split(marker, 1)[1].split("\n#### ", 1)[0])

        for phrase in (
            "sensors.native",
            "starting in `v6.12.0` (not in `v6.10.0` or `v6.11.0`)",
            "**Details → Hardware sensors**",
            "**Details → Machine/Host → Thermals**",
            "**Alerts → Thresholds → Machines** (**Machine Sensors**)",
            "TEMPERATURE_MONITORING.md#other-linux-sensors-and-fan-readings",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

        temp_doc = (ROOT / "docs/TEMPERATURE_MONITORING.md").read_text(
            encoding="utf-8"
        )
        self.assertIn("### Other Linux sensors and fan readings", temp_doc)

        node_drawer_src = (
            ROOT / "frontend-modern/src/components/Workloads/NodeDrawerOverview.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn('data-testid="node-drawer-native-sensors"', node_drawer_src)
        self.assertIn("Hardware sensors", node_drawer_src)

        thermals_card_src = (
            ROOT / "frontend-modern/src/components/shared/cards/TemperaturesCard.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn('data-testid="thermals-native-sensors"', thermals_card_src)

        thresholds_src = (
            ROOT / "frontend-modern/src/utils/alertThresholdsPresentation.ts"
        ).read_text(encoding="utf-8")
        self.assertIn(
            "ALERT_THRESHOLDS_SECTION_TITLE_AGENT_SENSORS = 'Machine Sensors'",
            thresholds_src,
        )


if __name__ == "__main__":
    unittest.main()
