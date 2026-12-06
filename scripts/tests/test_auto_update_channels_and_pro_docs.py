"""Source-anchored documentation checks for unattended Preview and Pulse Pro auto-updates."""

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]


def read(relpath: str) -> str:
    return (ROOT / relpath).read_text(encoding="utf-8")


class AutoUpdateChannelsAndProDocsTests(unittest.TestCase):
    def test_shipped_help_mirror_matches_canonical_auto_update_doc(self) -> None:
        self.assertEqual(
            (ROOT / "docs/AUTO_UPDATE.md").read_bytes(),
            (ROOT / "frontend-modern/public/docs/AUTO_UPDATE.md").read_bytes(),
        )

    def test_auto_update_doc_matches_runtime_capability_and_preview_consent(self) -> None:
        capability_src = read("internal/updates/auto_update_capability.go")
        settings_src = read("internal/api/system_settings.go")
        presentation_src = read("frontend-modern/src/utils/updatesPresentation.ts")
        doc = read("docs/AUTO_UPDATE.md")

        # Anchor runtime markers in source so the doc cannot drift silently.
        for marker in (
            'AutoUpdateMechanismSystemdTimer       = "systemd_timer"',
            'AutoUpdateMechanismInApp              = "in_app"',
            'PULSE_AUTO_UPDATE_CHANNELS="stable rc"',
            'AutoUpdateReasonEnvDisabled           = "env_disabled"',
            'AutoUpdateReasonProNotActivated       = "pro_not_activated"',
            'AutoUpdateReasonBinaryNotWritable     = "binary_not_writable"',
            'AutoUpdatePreviewReasonHelperOutdated = "helper_outdated"',
        ):
            self.assertIn(marker, capability_src)

        for marker in (
            '"autoUpdatePreviewConsent"',
            '"autoUpdateProConsent"',
            '"env_locked"',
        ):
            self.assertIn(marker, settings_src)

        self.assertIn("autoUpdateTitle: 'Automatic Updates'", presentation_src)

        # Ensure stale stable-only claim is gone and current contracts are documented.
        self.assertNotIn("remain `stable`-only even if `updateChannel` is set to `rc`", doc)
        for phrase in (
            "**Automatic Updates**",
            'mechanism: "systemd_timer"',
            'mechanism: "in_app"',
            'PULSE_AUTO_UPDATE_CHANNELS="stable rc"',
            'previewReason: "helper_outdated"',
            "autoUpdatePreviewConsent",
            "autoUpdateProConsent",
            "PULSE_DISABLE_AUTO_UPDATE",
            "POST /api/system/settings/update",
            "env_disabled",
            "env_locked",
            "pro_not_activated",
            "binary_not_writable",
            "timer_not_installed",
            "timer_disabled",
            "helper_missing",
        ):
            self.assertIn(phrase, doc)

    def test_auto_update_doc_matches_pro_in_process_updater_contract(self) -> None:
        pro_src = read("internal/updates/pro_auto_update.go")
        doc = read("docs/AUTO_UPDATE.md")

        for marker in (
            'proAutoUpdateStateFileName = "pro-auto-update-state.json"',
            "proAutoUpdateWindowStartHr = 2",
            "proAutoUpdateWindowEndHr   = 6",
            '`json:"suppressedVersion,omitempty"`',
        ):
            self.assertIn(marker, pro_src)

        for phrase in (
            "pro-auto-update-state.json",
            "`02:00` and `06:00` local time",
            "suppressedVersion",
            "skips major upgrades automatically",
            "PULSE_DISABLE_AUTO_UPDATE=true",
        ):
            self.assertIn(phrase, doc)


if __name__ == "__main__":
    unittest.main()
