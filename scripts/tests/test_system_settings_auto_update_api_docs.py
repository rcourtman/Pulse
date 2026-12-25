#!/usr/bin/env python3
"""Verify System Settings auto-update and env-lock API Help matches runtime.

Anchors docs/API.md and its shipped in-app Help mirror
frontend-modern/public/docs/API.md to internal/api/system_settings.go,
internal/updates/auto_update_capability.go, and internal/config/config.go.
"""

from __future__ import annotations

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]
API_DOC = ROOT / "docs/API.md"
API_SHIPPED = ROOT / "frontend-modern/public/docs/API.md"
SYSTEM_SETTINGS = ROOT / "internal/api/system_settings.go"
CAPABILITY = ROOT / "internal/updates/auto_update_capability.go"
CONFIG = ROOT / "internal/config/config.go"


def normalized(path: Path) -> str:
    return " ".join(path.read_text(encoding="utf-8").split())


class SystemSettingsAutoUpdateApiDocsTest(unittest.TestCase):
    def test_shipped_api_mirror_matches_source_doc(self):
        self.assertEqual(
            API_DOC.read_bytes(),
            API_SHIPPED.read_bytes(),
            "frontend-modern/public/docs/API.md must match docs/API.md",
        )

    def test_auto_update_capability_fields_and_reasons_match_runtime(self):
        doc = normalized(API_DOC)
        cap_src = CAPABILITY.read_text(encoding="utf-8")

        for src_token in (
            'AutoUpdateReasonEnvDisabled           = "env_disabled"',
            'AutoUpdateReasonSourceBuild           = "source_build"',
            'AutoUpdateReasonDocker                = "docker"',
            'AutoUpdateReasonProNotActivated       = "pro_not_activated"',
            'AutoUpdateReasonBinaryNotWritable     = "binary_not_writable"',
            'AutoUpdateReasonUnsupportedDeployment = "unsupported_deployment"',
            'AutoUpdateReasonTimerNotInstalled     = "timer_not_installed"',
            'AutoUpdateReasonTimerDisabled         = "timer_disabled"',
            'AutoUpdateReasonHelperMissing         = "helper_missing"',
            'AutoUpdatePreviewReasonHelperOutdated = "helper_outdated"',
            'AutoUpdateMechanismSystemdTimer       = "systemd_timer"',
            'AutoUpdateMechanismInApp              = "in_app"',
            'autoUpdatePreviewChannelsMarker       = `PULSE_AUTO_UPDATE_CHANNELS="stable rc"`',
        ):
            self.assertIn(src_token, cap_src)

        for doc_token in (
            "`GET /api/system/settings`",
            "`autoUpdateCapability`",
            "`supported` (boolean) and `previewSupported` (boolean)",
            '`"systemd_timer"`',
            '`"in_app"`',
            '`"env_disabled"`',
            '`"source_build"`',
            '`"docker"`',
            '`"pro_not_activated"`',
            '`"binary_not_writable"`',
            '`"unsupported_deployment"`',
            '`"timer_not_installed"`',
            '`"timer_disabled"`',
            '`"helper_missing"`',
            '`"helper_outdated"`',
            '`PULSE_AUTO_UPDATE_CHANNELS="stable rc"`',
        ):
            self.assertIn(doc_token, doc)

    def test_auto_update_consent_normalization_and_env_locks_match_runtime(self):
        doc = normalized(API_DOC)
        handler_src = SYSTEM_SETTINGS.read_text(encoding="utf-8")
        config_src = CONFIG.read_text(encoding="utf-8")

        for src_token in (
            'func EffectiveAutoUpdatePreviewConsent(',
            'func EffectiveAutoUpdateProConsent(',
            'func EffectiveAutoUpdateEnabledForEdition(',
            'case "1", "true", "yes":',
        ):
            self.assertIn(src_token, config_src)

        for src_token in (
            'copied["autoUpdateEnabled"] = true',
            'copied["PULSE_DISABLE_AUTO_UPDATE"] = true',
            'writeErrorResponse(w, http.StatusConflict, "env_locked", "telemetryEnabled is locked by the "+telemetryLockEnvVar+" environment variable", nil)',
            'writeErrorResponse(w, http.StatusConflict, "env_locked", "allowedOrigins is locked by the ALLOWED_ORIGINS environment variable", nil)',
            'writeErrorResponse(w, http.StatusConflict, "env_locked", "autoUpdateEnabled is locked by the PULSE_DISABLE_AUTO_UPDATE environment variable", nil)',
            'writeErrorResponse(w, http.StatusBadRequest, "env_override",',
        ):
            self.assertIn(src_token, handler_src)

        for doc_token in (
            "`POST /api/system/settings/update`",
            "`envOverrides`",
            "`autoUpdateEnabled`",
            "`autoUpdatePreviewConsent`",
            "`autoUpdateProConsent`",
            "`PULSE_DISABLE_AUTO_UPDATE`",
            "HTTP `409` with error code `env_locked`",
            "`PULSE_TELEMETRY`",
            "`ALLOWED_ORIGINS`",
            "`enableProxmoxGuestDockerInventory`",
            "`PULSE_ENABLE_PROXMOX_GUEST_DOCKER_INVENTORY`",
            "HTTP `400` (`env_override`)",
        ):
            self.assertIn(doc_token, doc)


if __name__ == "__main__":
    unittest.main()
