#!/usr/bin/env python3
"""Verify ops Auto-Update and Pulse Pro Help match shipped auto-update runtime."""

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]


def prose(text: str) -> str:
    return " ".join(text.split())


class ProAndOpsAutoUpdateDocsTest(unittest.TestCase):
    def test_runtime_auto_update_markers_exist(self) -> None:
        cap = (ROOT / "internal/updates/auto_update_capability.go").read_text(
            encoding="utf-8"
        )
        for token in (
            'AutoUpdateReasonEnvDisabled           = "env_disabled"',
            'AutoUpdateMechanismSystemdTimer       = "systemd_timer"',
            'AutoUpdateMechanismInApp              = "in_app"',
            'PULSE_AUTO_UPDATE_CHANNELS="stable rc"',
        ):
            self.assertIn(token, cap)

        pro = (ROOT / "internal/updates/pro_auto_update.go").read_text(
            encoding="utf-8"
        )
        for token in (
            'proAutoUpdateStateFileName = "pro-auto-update-state.json"',
            "proAutoUpdateWindowStartHr = 2",
            "proAutoUpdateWindowEndHr   = 6",
        ):
            self.assertIn(token, pro)

    def test_operations_auto_update_doc_matches_shipped_mechanisms(self) -> None:
        ops = prose(
            (ROOT / "docs/operations/AUTO_UPDATE.md").read_text(encoding="utf-8")
        )
        self.assertNotIn("Automatic Stable Updates", ops)
        for phrase in (
            "systemd_timer",
            "Automatic Updates",
            'PULSE_AUTO_UPDATE_CHANNELS="stable rc"',
            "autoUpdatePreviewConsent",
            "in_app",
            "02:00",
            "06:00",
            "autoUpdateProConsent",
            "pro-auto-update-state.json",
            "PULSE_DISABLE_AUTO_UPDATE",
            "env_disabled",
            "env_locked",
            "container-data-persistence",
            "PULSE_DATA_DIR",
        ):
            with self.subTest(doc="docs/operations/AUTO_UPDATE.md", phrase=phrase):
                self.assertIn(phrase, ops)

    def test_pulse_pro_help_and_mirror_document_pro_auto_update_and_switch(self) -> None:
        doc = (ROOT / "docs/PULSE_PRO.md").read_text(encoding="utf-8")
        mirror = (ROOT / "frontend-modern/public/docs/PULSE_PRO.md").read_text(
            encoding="utf-8"
        )
        self.assertEqual(doc, mirror)

        text = prose(doc)
        pro_section = text.split("### Pro", 1)[1].split("### Business", 1)[0]
        for phrase in (
            "Switch to Pulse Pro",
            "in_app",
            "02:00",
            "06:00",
            "autoUpdateProConsent",
            "pro-auto-update-state.json",
            "PULSE_DISABLE_AUTO_UPDATE",
            "[Pulse Server Automatic Updates](AUTO_UPDATE.md)",
        ):
            with self.subTest(section="### Pro", phrase=phrase):
                self.assertIn(phrase, pro_section)


if __name__ == "__main__":
    unittest.main()
