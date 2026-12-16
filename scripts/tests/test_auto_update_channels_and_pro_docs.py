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

    def test_auto_update_post_restart_monitoring_guidance_matches_runtime(self) -> None:
        proxmox_stale_src = read("frontend-modern/src/features/proxmox/proxmoxVeStaleSummary.ts")
        registry_budget_src = read("internal/dockeragent/registry_check_budget.go")
        email_src = read("internal/notifications/email_enhanced.go")
        delivery_card_src = read("frontend-modern/src/features/alerts/AlertDeliveryHealthCard.tsx")
        pbs_table_src = read("frontend-modern/src/features/proxmox/ProxmoxBackupServersTable.tsx")
        policy_action_src = read("frontend-modern/src/features/alerts/ResourceMonitoringPolicyAction.tsx")
        doc = read("docs/AUTO_UPDATE.md")

        self.assertIn("export type ProxmoxVeReadingIssue = 'collection-error' | 'stale';", proxmox_stale_src)
        self.assertIn("dockerRegistryCheckCycleBudget = 2 * time.Minute", registry_budget_src)
        self.assertIn("dockerRegistryCheckTimeout = 60 * time.Second", registry_budget_src)
        self.assertIn("FailfWithClassAndRetryAfter(NotificationFailureRateLimited", email_src)
        self.assertIn("Not retried", delivery_card_src)
        self.assertIn("Resume monitoring", pbs_table_src)
        self.assertIn("Resume normal monitoring", pbs_table_src)
        self.assertIn("Expected offline", policy_action_src)
        self.assertIn("compactBadge: collectionFailed ? 'Poll failed' : 'Stale'", read("frontend-modern/src/features/proxmox/proxmoxBackupStaleness.ts"))

        section_start = doc.index("### Check that monitoring resumed")
        section_end = doc.index("## Switching from Community to the Pulse Pro Runtime", section_start)
        section = " ".join(doc[section_start:section_end].split())

        for phrase in (
            "**Collection error** or **Poll failed**",
            "**Stale** or **Stale data**",
            "Server updates do not update the agent.",
            "Docker hosts whose agent runs this release",
            "two-minute per-cycle budget (at most 60 seconds per lookup)",
            "partial container list",
            "`resource_and_descendants` maintenance window",
            "**Alerts muted**, **Expected offline**, or **Retired**",
            "**Resume monitoring** / **Resume normal monitoring**",
            "**Not retried**",
            "local email per-minute rate limit",
            "one-minute window resets",
        ):
            self.assertIn(phrase, section)

    def test_configuration_doc_matches_auto_update_sso_and_ai_outbound_controls(self) -> None:
        config_src = read("internal/config/config.go")
        sso_src = read("internal/api/sso_outbound.go")
        ai_src = read("internal/ai/service.go")
        doc = read("docs/CONFIGURATION.md")

        self.assertEqual(
            (ROOT / "docs/CONFIGURATION.md").read_bytes(),
            (ROOT / "frontend-modern/public/docs/CONFIGURATION.md").read_bytes(),
        )

        # Anchor runtime markers in source so Configuration Help cannot drift silently.
        for marker in (
            'os.Getenv("PULSE_DISABLE_AUTO_UPDATE")',
            "func EffectiveAutoUpdateEnabledForChannel(",
            "func EffectiveAutoUpdateProConsent(",
        ):
            self.assertIn(marker, config_src)
        self.assertIn('const ssoTrustedOriginsEnv = "PULSE_SSO_TRUSTED_ORIGINS"', sso_src)
        self.assertIn('os.Getenv("PULSE_AI_ALLOW_LOOPBACK") == "true"', ai_src)
        self.assertIn('os.Getenv("PULSE_AI_ALLOW_PRIVATE_IPS") == "true"', ai_src)
        self.assertIn("securityutil.IsCloudMetadataIP(ip)", ai_src)

        self.assertNotIn("remain `stable`-only even when `updateChannel` is set to `rc`", doc)
        for phrase in (
            "PULSE_SSO_TRUSTED_ORIGINS",
            "PULSE_HOSTED_MODE",
            "OIDC.md#outbound-network-boundaries-for-idp-fetches",
            "autoUpdatePreviewConsent",
            "autoUpdateProConsent",
            "PULSE_DISABLE_AUTO_UPDATE",
            'PULSE_AUTO_UPDATE_CHANNELS="stable rc"',
            "PULSE_AI_ALLOW_LOOPBACK",
            "PULSE_AI_ALLOW_PRIVATE_IPS",
            "pre-connect pinned-IP dialing",
        ):
            self.assertIn(phrase, doc)


if __name__ == "__main__":
    unittest.main()
