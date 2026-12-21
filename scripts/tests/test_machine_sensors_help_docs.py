#!/usr/bin/env python3
"""Verify Temperature Monitoring Help matches Machine Sensors alerts and PBS host drawer."""

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]


def norm(text: str) -> str:
    return " ".join(text.split())


class MachineSensorsHelpDocsTest(unittest.TestCase):
    def test_temperature_help_documents_machine_sensors_and_pbs_show_server_and_matches_mirror(
        self,
    ) -> None:
        source_path = ROOT / "docs/TEMPERATURE_MONITORING.md"
        mirror_path = ROOT / "frontend-modern/public/docs/TEMPERATURE_MONITORING.md"
        self.assertEqual(source_path.read_bytes(), mirror_path.read_bytes())

        doc = norm(source_path.read_text(encoding="utf-8"))
        self.assertNotIn("or an alert threshold for each extra sensor", doc)

        for phrase in (
            "Proxmox → Backups → Backup Servers",
            "Show server",
            "Alerts → Thresholds → Machines",
            "Machine Sensors",
            "no **Global Defaults** row and no **Alerts** toggle",
            "unconfigured sensors start **Off** with no default limit",
            "does not mean Pulse will alert on it until you set a limit on that sensor's row",
            "Saving **Off** clears the threshold",
            "saved overrides show as **Custom**",
            "alert intent editor",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        thresholds_src = (
            ROOT / "frontend-modern/src/utils/alertThresholdsPresentation.ts"
        ).read_text(encoding="utf-8")
        self.assertIn("ALERT_THRESHOLDS_SECTION_TITLE_AGENT_SENSORS = 'Machine Sensors'", thresholds_src)

        pbs_table_src = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxBackupServersTable.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn("showLabel: 'Show server'", pbs_table_src)

    def test_temperature_help_documents_v612_chip_grouped_native_sensors_drawers(
        self,
    ) -> None:
        doc = norm(
            (ROOT / "docs/TEMPERATURE_MONITORING.md").read_text(encoding="utf-8")
        )
        for phrase in (
            "Starting in **v6.12.0**",
            "sensors.native",
            "Hardware sensors",
            "Thermals",
            "chip-grouped cards",
            "**Invalid**, **Unavailable**, or **(last known)**",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        node_drawer_src = (
            ROOT / "frontend-modern/src/components/Workloads/NodeDrawerOverview.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn('data-testid="node-drawer-native-sensors"', node_drawer_src)
        self.assertIn("Hardware sensors", node_drawer_src)

        thermals_card_src = (
            ROOT / "frontend-modern/src/components/shared/cards/TemperaturesCard.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn('data-testid="thermals-native-sensors"', thermals_card_src)

        mappers_src = (
            ROOT / "frontend-modern/src/components/Infrastructure/resourceDetailMappers.ts"
        ).read_text(encoding="utf-8")
        self.assertIn("export const buildNativeSensorChipGroups =", mappers_src)


if __name__ == "__main__":
    unittest.main()
