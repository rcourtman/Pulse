#!/usr/bin/env python3
"""Keep the v6 migration entry point on safe, deployment-owned update paths.

These are documentation and actual link-target controls, not native upgrade,
rollback, collector recovery or private-runtime acceptance.
"""
from pathlib import Path
import re
import sys
import unittest

ROOT = Path(__file__).resolve().parents[2]
GUIDE = ROOT / 'docs/UPGRADE_v6.md'
sys.path.insert(0, str(ROOT / 'scripts'))
from check_public_docs import anchors_for, split_target  # noqa: E402


def guide():
    return GUIDE.read_text(encoding='utf-8')


def section(heading, level='##'):
    return guide().split(f'{level} {heading}\n', 1)[1].split(f'\n{level} ', 1)[0]


def prose(text):
    return ' '.join(text.split())


class UpgradeV6DocsTest(unittest.TestCase):
    def test_preparation_uses_full_state_not_configuration_export_or_live_copy(self):
        before = prose(section('Before You Upgrade'))
        for boundary in ('not a full-state backup', 'history and agent enrolment state',
                         'matching encryption/signing keys', 'MIGRATION.md#full-state-recovery',
                         'do not copy live data', 'every active store', 'existing service and data/config paths',
                         'does not require first-time setup', 'interrupt monitoring and alert delivery',
                         'independent coverage', 'Do not update during a backup, freeze/thaw'):
            with self.subTest(boundary=boundary):
                self.assertIn(boundary, before)

    def test_update_routes_do_not_copy_unqualified_mutating_shortcuts(self):
        routes = section('Upgrade Paths')
        self.assertNotRegex(routes, r'```(?:bash|sh|shell)\b')
        for boundary in ('INSTALL.md#manual-update', "helper's ownership", 'inside the existing Pulse LXC',
                         'not on the Proxmox host', 'Do not execute an absent or unknown helper',
                         'default installation paths', 'AUTO_UPDATE.md#a-helper-selects-a-helm-chart-release',
                         'server-installer flow is for Community', 'do not replace a private Pro runtime',
                         'separate from server updates', 'UNIFIED_AGENT.md#private-file-installation-linux-macos-and-nas',
                         'do not use the GitHub server installer for `pulse-agent`'):
            with self.subTest(boundary=boundary):
                self.assertIn(boundary, prose(routes))

    def test_docker_requires_configured_image_and_only_pulse_recreation(self):
        docker = prose(section('Docker', '###'))
        for boundary in ('DOCKER.md#-updates', 'Change the configured image', 'exact published tag first',
                         'recreate only the Pulse service', 'mounted data, credentials',
                         'does not change a hardcoded Compose image or the running container',
                         'Keep a private Pro image private', 'Do not run `docker compose down`',
                         'remove volumes', 'recreate unrelated services'):
            with self.subTest(boundary=boundary):
                self.assertIn(boundary, docker)

    def test_kubernetes_preserves_existing_values_secrets_and_volume_scope(self):
        helm = prose(section('Kubernetes (Helm)', '###').split('## Post-Upgrade Checklist', 1)[0])
        for boundary in ('KUBERNETES.md#1-deploying-the-pulse-server',
                         'existing release, namespace, values and persistent volumes',
                         'published chart and server image separately', 'running server version or edition',
                         'private Pro image configuration and Secret references',
                         'do not paste credentials into Helm command arguments', 'Secret YAML'):
            with self.subTest(boundary=boundary):
                self.assertIn(boundary, helm)

    def test_post_upgrade_does_not_create_notification_or_diagnostic_traffic(self):
        post = prose(section('Post-Upgrade Checklist').split('### Failed or interrupted upgrade', 1)[0])
        self.assertNotRegex(post.lower(), r'confirm notifications.*send a test')
        for boundary in ('passive observations', 'API.md#-authentication', 'never a token or session cookie',
                         'running server version and edition', 'not completed installation',
                         'ordinary polling', 'original source/time', 'does not prove every collector recovered',
                         'ordinary notification delivery', 'do not send a Test, trigger an alert or replay a queue',
                         'Check agents individually', 'previously active services/timers',
                         'every-covered-filesystem writes', 'An OK backup task is not that proof'):
            with self.subTest(boundary=boundary):
                self.assertIn(boundary, post)

    def test_uncertain_update_retains_stop_evidence_and_does_not_repeat(self):
        failure = prose(section('Failed or interrupted upgrade', '###').split('## v5 to v6 Operator FAQ', 1)[0])
        for boundary in ('running version, edition and service health', 'original attempt time/timezone',
                         'broken pipe does not establish', 'later boot is a new run',
                         'AUTO_UPDATE.md#update-failed', 'AUTO_UPDATE.md#pause-further-unattended-attempts-without-stopping-pulse',
                         'without stopping a working Pulse server', 'Do not start, cancel or repeat',
                         'Do not repeat the update, reboot, restore, run Diagnostics or delete rollback backups',
                         'AUTO_UPDATE.md#manual-rollback', 'matching data and keys',
                         'reversible copies of the failed state', 'not a data rollback',
                         'TROUBLESHOOTING.md#-getting-help', 'not backups, full logs or deployment configuration'):
            with self.subTest(boundary=boundary):
                self.assertIn(boundary, failure)

    def test_last_v5_check_explains_the_manual_step_before_listing_updates(self):
        intro = prose(guide().split("## Before You Upgrade", 1)[0])
        for text in ("5.1.36", "Check Now", "Up to date", "5.1.x", "Pulse v6 is available",
                     "#before-you-upgrade", "#upgrade-paths"):
            self.assertIn(text, intro)
        self.assertIn("v5.1.36 does not show these checks", prose(section('Before You Upgrade')))

    def test_historical_v5_downgrade_is_not_a_live_migrated_data_recipe(self):
        faq = guide().split('### Can I keep Pulse v5 stable while I test Pulse v6?', 1)[1].split('## Migration Notes (v6)', 1)[0]
        self.assertNotRegex(faq, r'```(?:bash|sh|shell)\b')
        for boundary in ('isolated recovery instance', 'no access to monitored systems or notification destinations',
                         'do not start a second connected copy', 'data migrated by v6',
                         'v5.1.36, is end-of-life', 'not a supported recovery target', 'same edition',
                         'INSTALL.md#rollback', 'live migrated data', 'version-selection behaviour does not prove',
                         'Do not blindly run another updater or downgrade'):
            with self.subTest(boundary=boundary):
                self.assertIn(boundary, prose(faq))

    def test_old_signer_warning_preserves_trust_without_reinstall_instruction(self):
        routes = prose(section('Upgrade Paths'))
        for boundary in ('historical Pulse update signer was not recovered', 'trust-continuity limit',
                         'not an instruction to reinstall or bypass signature verification',
                         'explicit verified trust migration', 'identity, data and private edition'):
            self.assertIn(boundary, routes)
        self.assertNotIn('plan a manual reinstall', routes)

    def test_retired_relay_is_not_offered_as_a_new_upgrade_purchase(self):
        licensing = prose(section('License and Entitlements', '###'))
        self.assertNotIn('Community / Relay / Pro plan model', licensing)
        self.assertNotIn('Relay raises history to 14 days', licensing)
        self.assertIn('Paid Pulse Pro, Business, Relay, and eligible legacy customers', licensing)
        self.assertIn('Community / Pro / Business plan model', licensing)
        for boundary in ('Relay is no longer sold', 'existing Relay subscribers receive Pro features',
                         'current price while their subscription continues', 'private runtime'):
            self.assertIn(boundary, licensing)

    def test_connected_local_update_and_recovery_targets_exist(self):
        links = re.findall(r'\[[^\]]*\]\(([^)]+)\)', guide())
        required = ('INSTALL.md#manual-update', 'INSTALL.md#rollback', 'DOCKER.md#-updates',
                    'MIGRATION.md#full-state-recovery', 'AUTO_UPDATE.md#manual-rollback',
                    'AUTO_UPDATE.md#update-failed', 'KUBERNETES.md#1-deploying-the-pulse-server',
                    '#post-upgrade-checklist', '#failed-or-interrupted-upgrade')
        for target in required:
            with self.subTest(target=target):
                self.assertIn(target, links)
                path, anchor = split_target(target)
                resolved = (GUIDE.parent / path).resolve() if path else GUIDE
                self.assertTrue(resolved.is_file())
                # The existing docs validator defers emoji-derived leading-hyphen
                # aliases to the consuming browser; ordinary anchors remain exact.
                if not anchor.startswith('-'):
                    self.assertIn(anchor, anchors_for(resolved))

    def test_agent_doctor_route_and_top_level_navigation_match_live_source(self):
        text = prose(guide())
        self.assertIn("/settings/infrastructure/agent-doctor", text)
        self.assertIn("Availability, Alerts, Patrol, Actions, and Settings", text)
        model = (
            ROOT / "frontend-modern/src/components/Settings/infrastructureWorkspaceModel.ts"
        ).read_text(encoding="utf-8")
        self.assertIn("INFRASTRUCTURE_AGENT_DOCTOR_PATH = `${INFRASTRUCTURE_BASE_PATH}/agent-doctor`", model)
        layout = (ROOT / "frontend-modern/src/AppLayout.tsx").read_text(encoding="utf-8")
        self.assertIn("label: 'Availability'", layout)
        self.assertNotIn("label: 'Actions'", layout)
        self.assertIn("**Actions** is a section of **Alerts**", text)
        alert_tabs = (
            ROOT / "frontend-modern/src/features/alerts/types.ts"
        ).read_text(encoding="utf-8")
        self.assertIn("if (tab === 'actions') return ACTIONS_PATH;", alert_tabs)

    def test_shipped_guide_is_byte_identical(self):
        self.assertEqual(GUIDE.read_bytes(), (ROOT / 'frontend-modern/public/docs/UPGRADE_v6.md').read_bytes())

    def test_readiness_checks_and_docker_ephemeral_data_match_runtime(self):
        readiness_go = (ROOT / 'internal/api/update_readiness.go').read_text(encoding='utf-8')
        ephemeral_go = (ROOT / 'internal/updates/ephemeral_data.go').read_text(encoding='utf-8')
        for token in (
            'ID:      "container-data-persistence"',
            'ID:      "agent-migration-security"',
            'ID:      "agent-token-scopes"',
            '14*24*time.Hour',
        ):
            self.assertIn(token, readiness_go)
        for token in (
            'defaultMountInfoPath = "/proc/self/mountinfo"',
            'PULSE_SUPPRESS_EPHEMERAL_DATA_WARNING',
            'PULSE_DATA_DIR',
            'target = "/data"',
        ):
            self.assertIn(token, ephemeral_go)

        before = prose(section('Before You Upgrade'))
        for phrase in (
            'GET /api/updates/plan',
            'agent-migration-security',
            'agent-token-scopes',
            'agent:report',
            'within 14 days',
            'container-data-persistence',
            'blocks the update plan',
            '/proc/self/mountinfo',
        ):
            with self.subTest(section='Before You Upgrade', phrase=phrase):
                self.assertIn(phrase, before)

        docker = prose(section('Docker', '###'))
        for phrase in (
            'PULSE_DATA_DIR',
            '/data',
            '/proc/self/mountinfo',
            'container-data-persistence',
            'in-app update banner',
            'Settings → System → Updates',
            'Settings → System → Recovery',
            '-v pulse-data:/data',
            'PULSE_SUPPRESS_EPHEMERAL_DATA_WARNING=true',
        ):
            with self.subTest(section='Docker', phrase=phrase):
                self.assertIn(phrase, docker)

        ops_guide = prose((ROOT / 'docs/operations/AUTO_UPDATE.md').read_text(encoding='utf-8'))
        for phrase in (
            'container-data-persistence',
            'PULSE_DATA_DIR',
            '/data',
            'mounted volume',
        ):
            with self.subTest(section='operations/AUTO_UPDATE.md', phrase=phrase):
                self.assertIn(phrase, ops_guide)

    def test_pro_runtime_switch_and_security_api_access_path_match_shipped_ui(self):
        plan_section = (
            ROOT / 'frontend-modern/src/components/Settings/ProLicensePlanSection.tsx'
        ).read_text(encoding='utf-8')
        for label in (
            'Switch this install to Pulse Pro',
            'Switch to Pulse Pro',
            'Switch this container to Pulse Pro',
        ):
            self.assertIn(label, plan_section)

        for rel in ('docs/UPGRADE_v6.md', 'docs/RBAC.md', 'docs/PRODUCTION_SECURITY.md'):
            text = prose((ROOT / rel).read_text(encoding='utf-8'))
            for phrase in (
                'Switch this install to Pulse Pro',
                'Switch this container to Pulse Pro',
                'AUTO_UPDATE.md#switching-from-community-to-the-pulse-pro-runtime',
            ):
                with self.subTest(doc=rel, phrase=phrase):
                    self.assertIn(phrase, text)

        security_doc = (ROOT / 'SECURITY.md').read_text(encoding='utf-8')
        self.assertIn('**Settings → Security → API Access**', security_doc)
        self.assertNotIn('**Settings → API Access**', security_doc)
        self.assertEqual(
            security_doc.encode('utf-8'),
            (ROOT / 'frontend-modern/public/docs/SECURITY.md').read_bytes(),
        )

    def test_post_upgrade_links_windows_agent_tmp_update_recovery(self):
        post = prose(section('Post-Upgrade Checklist').split('### Failed or interrupted upgrade', 1)[0])
        agent_doc = prose((ROOT / 'docs/UNIFIED_AGENT.md').read_text(encoding='utf-8'))
        identity_go = (ROOT / 'internal/agentupdate/identity.go').read_text(encoding='utf-8')
        self.assertIn('downloaded executable %s failed: %w', identity_go)
        self.assertIn('u.runIdentityProbe(ctx, path, "--version")', identity_go)
        self.assertIn('### Agent Not Updating', (ROOT / 'docs/UNIFIED_AGENT.md').read_text(encoding='utf-8'))
        self.assertIn('pulse-agent-*.tmp', agent_doc)
        for phrase in (
            'downloaded executable --version failed',
            'Access is denied',
            'pulse-agent-*.tmp',
            'keep endpoint protection and TLS verification enabled',
            'UNIFIED_AGENT.md#agent-not-updating',
            'Settings → Infrastructure → Agent Doctor',
            'install.ps1',
            'Local Machine',
            'Trusted Root Certification Authorities',
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, post)

    def test_sso_outbound_network_boundaries_match_runtime(self):
        before = prose(section('Before You Upgrade'))
        self.assertIn('#sso-outbound-network-and-redirect-boundaries', before)
        self.assertIn('169.254.1.1', before)

        migration = prose(section('SSO Outbound Network and Redirect Boundaries', '###'))
        for phrase in (
            'public and private LAN/VLAN addresses',
            'loopback (`127.0.0.0/8`, `::1`)',
            'link-local (`169.254.0.0/16`, `fe80::/10`',
            'rootless Podman `pasta` host gateways such as `169.254.1.1`',
            '`169.254.169.254`',
            '`metadata.google.internal`',
            '`metadata.goog`',
            'From v6.2.0, IPv6 transition addresses embedding any blocked IPv4 destination are blocked too.',
            'redirects must stay on the same origin',
            'OIDC.md#outbound-network-boundaries-for-idp-fetches',
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, migration)
        # The transition-address rule first shipped in v6.2.0, not v6.0.0.
        self.assertNotIn('and IPv6 transition addresses embedding', migration)

        sso_outbound = (ROOT / 'internal/api/sso_outbound.go').read_text(encoding='utf-8')
        for marker in (
            'AllowedSchemes:      []string{"http", "https"}',
            'AllowPrivateIPs:     true',
            'AllowLoopback:       allowLoopbackSSOFetch',
        ):
            self.assertIn(marker, sso_outbound)

        outbound_http = (ROOT / 'pkg/securityutil/outbound_http.go').read_text(encoding='utf-8')
        for marker in (
            '"loopback addresses are not allowed"',
            '"169.254.169.254"',
            '"link-local addresses are not allowed"',
            '"metadata.google.internal", "metadata.goog"',
            '"redirects must stay on the same origin"',
        ):
            self.assertIn(marker, outbound_http)


    def test_v5_agent_stall_recovery_matches_installer(self):
        faq = prose(section('Do I need to uninstall my existing Pulse Unified Agents first?', '###'))
        for phrase in (
            'served by Pulse v6.4.5 to v6.10.0, v6.11.0-beta.1 or v6.11.0-beta.2',
            'Installers served by Pulse v6.11.0-beta.3 and later check whether the installed agent knows those commands before running it',
            'reads the saved token and agent ID files directly',
            '`/usr/local/bin/pulse-agent`',
            '`collector-read-token` and `collector-read-agent-id`',
            '`Invalid token format. Token should be a hexadecimal string.`',
            "`pkill -f 'pulse-agent collector-read'`",
            '`systemctl stop pulse-agent`',
            '`mv /usr/local/bin/pulse-agent /root/pulse-agent.v5.bak`',
            'Settings → Infrastructure → Install on a host',
            'new agent token',
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, faq)
        manual = prose(section('Does upgrading the Pulse server prove that all agents have upgraded?', '###'))
        self.assertIn('(#do-i-need-to-uninstall-my-existing-pulse-unified-agents-first)', manual)
        self.assertIn('do-i-need-to-uninstall-my-existing-pulse-unified-agents-first', anchors_for(GUIDE))
        # The agent guide's manual-update advice for v5 agents sends readers
        # to these steps instead of a rerun of a stalled command.
        agent_guide = ' '.join((ROOT / 'docs/UNIFIED_AGENT.md').read_text(encoding='utf-8').split())
        self.assertIn(
            'served by Pulse v6.4.5 to v6.10.0, v6.11.0-beta.1 or v6.11.0-beta.2 can stop with no output',
            agent_guide,
        )
        self.assertIn(
            '(UPGRADE_v6.md#do-i-need-to-uninstall-my-existing-pulse-unified-agents-first)',
            agent_guide,
        )

        # The entry names the installer commands and the error text a stalled
        # upgrade shows, and says later installers skip an installed agent that
        # lacks those commands (#5901). Keep them in step with the installer.
        # The affected range is published history: v6.11.0-beta.2 was the last
        # release cut before the installer stopped running a legacy binary.
        installer = (ROOT / 'scripts/install.sh').read_text(encoding='utf-8')
        for marker in (
            'token_args=(collector-read-token --token-file "$token_path")',
            'identity_args=(collector-read-agent-id --agent-id-file "$aid_path")',
            'fail "Invalid token format. Token should be a hexadecimal string."',
            'collector_binary_supports_lifecycle_command "$installed_binary" "$command_name"',
            'lifecycle_binary=$(collector_lifecycle_binary collector-read-token 2>/dev/null || true)',
            'lifecycle_binary=$(collector_lifecycle_binary collector-read-agent-id 2>/dev/null || true)',
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, installer)

    def test_v5_server_installer_refusal_matches_installer(self):
        faq = prose(section('Do I need to uninstall Pulse v5 first?', '###'))
        for phrase in (
            'from Pulse v6.9.0, v6.10.0, v6.11.0-beta.1 and v6.11.0-beta.2',
            '`pulse version v5.x.y`',
            '`Cannot verify the installed Pulse edition; refusing a public build. Existing installation is unchanged.`',
            'Pulse v6.11.0-beta.3 and later recognise the v5 line.',
            '(INSTALL.md#manual-update)',
            '`/bin/update` helper ignores `--version`',
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, faq)

        # The entry quotes the refusal and says later releases accept a v5
        # server (#5917). Keep both in step with the server installer. The
        # affected range is published history, so it stays true after the
        # next release.
        installer = (ROOT / 'install.sh').read_text(encoding='utf-8')
        for marker in (
            'print_error "Cannot verify the installed Pulse edition; refusing a public build. Existing installation is unchanged."',
            '"pulse version v5."*)',
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, installer)

    def test_pro_docker_steps_preview_switch_and_signed_url_redaction_match_runtime(self):
        plan_tsx = (
            ROOT / 'frontend-modern/src/components/Settings/ProLicensePlanSection.tsx'
        ).read_text(encoding='utf-8')
        updates_model = (
            ROOT / 'frontend-modern/src/components/Settings/updatesSettingsModel.ts'
        ).read_text(encoding='utf-8')
        switch_go = (ROOT / 'internal/updates/pro_runtime_switch.go').read_text(encoding='utf-8')
        display_url_go = (ROOT / 'internal/updates/display_url.go').read_text(encoding='utf-8')
        pro_update_go = (ROOT / 'internal/updates/pro_update.go').read_text(encoding='utf-8')

        for source_name, content, marker in (
            ('ProLicensePlanSection.tsx', plan_tsx, "title: 'Sign in to the Pulse Pro registry'"),
            ('ProLicensePlanSection.tsx', plan_tsx, "title: 'Save the Pulse Pro image in .env'"),
            ('ProLicensePlanSection.tsx', plan_tsx, 'puts this container back on the community image'),
            ('updatesSettingsModel.ts', updates_model, "title: 'Save the new image in .env'"),
            ('updatesSettingsModel.ts', updates_model, 'puts this container back on the previous image'),
            ('pro_runtime_switch.go', switch_go, 'func (m *Manager) resolveProRuntimeSwitchChannel('),
            ('pro_runtime_switch.go', switch_go, 'detectChannelFromVersion(currentInfo.Version) == "rc"'),
            ('display_url.go', display_url_go, 'func displayURL(rawURL string) string'),
            ('display_url.go', display_url_go, 'func withDisplayURL(err error) error'),
            ('pro_update.go', pro_update_go, 'displayURL(sigURL.String())'),
        ):
            with self.subTest(source=source_name, marker=marker):
                self.assertIn(marker, content)

        docker = prose(section('Docker', '###'))
        for phrase in (
            'saving the new `PULSE_IMAGE=<image>@sha256:...` line in the `.env` file beside your Compose file',
            'does not revert the container to the previous image',
        ):
            with self.subTest(section='Docker', phrase=phrase):
                self.assertIn(phrase, docker)

        failure = prose(section('Failed or interrupted upgrade', '###').split('## v5 to v6 Operator FAQ', 1)[0])
        for phrase in (
            'strips the short-lived signed URL\'s query string',
            '**Update Failed** dialog, update status API, **Update History**, and server logs',
            '`scheme://host/path`',
        ):
            with self.subTest(section='Failed or interrupted upgrade', phrase=phrase):
                self.assertIn(phrase, failure)

        pro_runtime = prose(section('Paid Pulse Pro Runtime', '####'))
        for phrase in (
            '(1) sign in to the Pulse Pro registry first',
            '(2) save the digest-pinned `PULSE_IMAGE=<image>@sha256:...` line in the `.env` file beside your Compose file',
            'does not put the container back on the Community image',
            '**Preview builds:**',
            'preview (`rc`) broker channel even while **Update Channel** stays on its `stable` default',
            'refused as `older_release`',
        ):
            with self.subTest(section='Paid Pulse Pro Runtime', phrase=phrase):
                self.assertIn(phrase, pro_runtime)

    def test_agent_token_rotation_superseded_binding_recovery_matches_runtime(self):
        token_faq = prose(section('Do I need new agent tokens just because the server moved to v6?', '###'))
        for phrase in (
            'commands-enabled agent (`agent:exec`)',
            'finish the rotation by revoking the older superseded token in **Settings → Security → API Access**',
            'Exclusive command-token ownership refuses subsequent command-channel registrations',
            'Generating another install command only mints another token and repeats the refusal.',
            '`bound_by_token_ids` and `bound_by_token_names`',
            'admitted on its next reconnect without reinstalling again',
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, token_faq)

        binding_go = (ROOT / 'internal/api/agent_exec_token_binding.go').read_text(encoding='utf-8')
        server_go = (ROOT / 'internal/agentexec/server.go').read_text(encoding='utf-8')
        for source_name, content, marker in (
            ('agent_exec_token_binding.go', binding_go, 'Strs("bound_by_token_ids", holderIDs)'),
            ('agent_exec_token_binding.go', binding_go, 'Strs("bound_by_token_names", holderNames)'),
            ('agent_exec_token_binding.go', binding_go, 'revoke the superseded token (Settings > Security > API Access) instead of reinstalling again'),
            ('server.go', server_go, 'revoke it in Settings > Security > API Access and this agent is admitted on its next reconnect.'),
        ):
            with self.subTest(source=source_name, marker=marker):
                self.assertIn(marker, content)

    def test_sso_outbound_metadata_floor_and_oidc_timeout_match_runtime(self):
        shipped = ROOT / 'frontend-modern/public/docs/UPGRADE_v6.md'
        self.assertEqual(GUIDE.read_bytes(), shipped.read_bytes())

        sso = prose(section('SSO Outbound Network and Redirect Boundaries', '###'))
        for phrase in (
            'cloud metadata and credential endpoints',
            '`169.254.169.254` and the rest of `169.254.169.0/24` and `169.254.170.0/24`',
            'AWS `fd00:ec2::/64`',
            'GCP `fd20:ce::254`',
            'Alibaba `100.100.100.200`',
            'Oracle `192.0.0.192`',
            'Azure `168.63.129.16`',
            '`metadata.google.internal`',
            '`metadata.goog`',
            'including trailing-dot forms',
            'refused regardless of any outbound allow option',
            '15-second OIDC IdP request timeout',
            '15-second HTTP client timeout (matching the 15-second sign-in callback deadline)',
            'both default and custom CA bundle clients',
            'next sign-in retries a fresh fetch automatically without restarting Pulse',
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, sso)

        outbound_http = (ROOT / 'pkg/securityutil/outbound_http.go').read_text(encoding='utf-8')
        oidc_service = (ROOT / 'internal/api/oidc_service.go').read_text(encoding='utf-8')
        for source_name, content, marker in (
            ('outbound_http.go', outbound_http, '"169.254.169.0/24"'),
            ('outbound_http.go', outbound_http, '"169.254.170.0/24"'),
            ('outbound_http.go', outbound_http, '"fd00:ec2::/64"'),
            ('outbound_http.go', outbound_http, '"fd20:ce::254"'),
            ('outbound_http.go', outbound_http, '"100.100.100.200"'),
            ('outbound_http.go', outbound_http, '"192.0.0.192"'),
            ('outbound_http.go', outbound_http, '"168.63.129.16"'),
            ('outbound_http.go', outbound_http, 'strings.TrimSuffix(strings.TrimSpace(host), ".")'),
            ('oidc_service.go', oidc_service, 'const oidcHTTPClientTimeout = 15 * time.Second'),
        ):
            with self.subTest(source=source_name, marker=marker):
                self.assertIn(marker, content)

    def test_upgrade_maintenance_collection_error_and_auto_register_docs_match_runtime(self):
        shipped = ROOT / 'frontend-modern/public/docs/UPGRADE_v6.md'
        self.assertEqual(GUIDE.read_bytes(), shipped.read_bytes())

        before = prose(section('Before You Upgrade', '##'))
        checklist = prose(section('Post-Upgrade Checklist', '##'))

        for phrase in (
            'an active `resource_and_descendants` maintenance window keeps startup alerts suppressed for the Proxmox VE, PBS and Docker resources it covers.',
        ):
            with self.subTest(before_phrase=phrase):
                self.assertIn(phrase, before)

        for phrase in (
            'Check for explicit **Collection error** or **Poll failed** badges across Proxmox, TrueNAS, vSphere, Docker, and Kubernetes (including TrueNAS **Health Alerts** and VMware/vSphere **Health Signals** tables) rather than assuming quiet staleness.',
            'On `v6.10.0`, `/api/auto-register` requests can queue behind failed lookups: add those hostnames to DNS or `/etc/hosts`. Later versions limit each lookup to 2 seconds and do not hold up other agents.',
        ):
            with self.subTest(checklist_phrase=phrase):
                self.assertIn(phrase, checklist)

        alert_pub = (ROOT / 'internal/monitoring/alert_intent_publication.go').read_text(encoding='utf-8')
        reg_dns = (ROOT / 'internal/api/configapi/registration_dns.go').read_text(encoding='utf-8')
        resource_staleness = (
            ROOT / 'frontend-modern/src/features/platformPage/resourceStaleness.ts'
        ).read_text(encoding='utf-8')
        for source_name, content, marker in (
            ('alert_intent_publication.go', alert_pub, 'func (m *Monitor) ensurePVEGuestsPublishedForAlerts('),
            ('alert_intent_publication.go', alert_pub, 'func (m *Monitor) ensurePBSInstancePublishedForAlerts('),
            ('registration_dns.go', reg_dns, 'context.WithTimeout(ctx, 2*time.Second)'),
            ('resourceStaleness.ts', resource_staleness, 'Collection error'),
        ):
            with self.subTest(source=source_name, marker=marker):
                self.assertIn(marker, content)

    def test_webhook_and_companion_metadata_floor_docs_match_runtime(self):
        lead_by_guide = {
            'PULSE_PRO.md': 'Alert webhooks, Apprise HTTP endpoints, and Cloud Companion off-site webhooks enforce',
            'MIGRATION.md': 'Alert webhooks, Apprise HTTP endpoints, External watchdog ping URLs, audit webhooks, and Cloud Companion off-site webhooks enforce',
            'UPGRADE_v6.md': 'Alert webhooks, Apprise HTTP endpoints, and Cloud Companion off-site webhooks enforce',
        }
        for rel, lead_phrase in lead_by_guide.items():
            canonical = ROOT / 'docs' / rel
            shipped = ROOT / 'frontend-modern/public/docs' / rel
            with self.subTest(guide=rel):
                self.assertEqual(canonical.read_bytes(), shipped.read_bytes())
                text = prose(canonical.read_text(encoding='utf-8'))
                for phrase in (
                    lead_phrase,
                    'Allowed Private IP Ranges for Webhooks',
                    'at both URL validation and dial time',
                    'trailing-dot metadata hostnames, and resolved DNS answers',
                    'Cloud Companion off-site webhooks also refuse private, loopback, link-local, and special-use internal ranges',
                ):
                    self.assertIn(phrase, text)

        webhook_ssrf = (ROOT / 'internal/notifications/webhook_ssrf.go').read_text(encoding='utf-8')
        webhook_delivery = (ROOT / 'internal/notifications/webhook_delivery.go').read_text(encoding='utf-8')
        companion = (ROOT / 'internal/api/companion_handlers.go').read_text(encoding='utf-8')
        for source_name, content, marker in (
            ('webhook_ssrf.go', webhook_ssrf, 'pkgsecurityutil.IsCloudMetadataIP(ip)'),
            ('webhook_ssrf.go', webhook_ssrf, 'pkgsecurityutil.IsCloudMetadataHostname(host)'),
            ('webhook_delivery.go', webhook_delivery, 'pkgsecurityutil.IsCloudMetadataHostname(host)'),
            ('webhook_delivery.go', webhook_delivery, 'pkgsecurityutil.IsCloudMetadataIP(ip)'),
            ('companion_handlers.go', companion, 'pkgsecurityutil.IsCloudMetadataHostname(lowerHost)'),
            ('companion_handlers.go', companion, 'pkgsecurityutil.IsSpecialUseInternalIP(ip)'),
        ):
            with self.subTest(source=source_name, marker=marker):
                self.assertIn(marker, content)

    def test_apt_upgrade_opt_in_docs_match_runtime(self):
        for rel in ('UPGRADE_v6.md', 'FAQ.md'):
            canonical = ROOT / 'docs' / rel
            shipped = ROOT / 'frontend-modern/public/docs' / rel
            with self.subTest(guide=rel):
                self.assertEqual(canonical.read_bytes(), shipped.read_bytes())
                text = prose(canonical.read_text(encoding='utf-8'))
                for phrase in (
                    'PULSE_ENABLE_APT_UPDATE_CHECKS=true',
                    '--enable-apt-update-checks',
                    'unknown rather than zero',
                    'Settings → Infrastructure → Package update checks (APT)',
                    'Off after upgrade',
                    'Automatic on older agent',
                    'Waiting for a report',
                    'Agent stopped reporting',
                    'Other monitoring continues with checks off',
                    'safe service profile',
                    'UNIFIED_AGENT.md#features',
                ):
                    self.assertIn(phrase, text)

        apt_checks_tsx = (ROOT / 'frontend-modern/src/components/AptChecks.tsx').read_text(encoding='utf-8')
        for marker in (
            "agent.aptCheckState === 'disabled-after-upgrade'",
            "return 'Off after upgrade'",
            "'Automatic on older agent'",
            "'Waiting for a report'",
            "return 'Agent stopped reporting'",
            'title="Package update checks (APT)"',
            'title="What the agent checks and shares"',
            'How to turn checks on',
            'How to turn checks off',
            'Remove the systemd override before changing the agent',
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, apt_checks_tsx)

if __name__ == '__main__':
    unittest.main()
