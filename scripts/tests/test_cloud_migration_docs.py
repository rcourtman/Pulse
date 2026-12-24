#!/usr/bin/env python3
"""Keep the hosted migration entry point within the actual export/agent scope.

These check instructions, not installed Cloud recovery or provider access.
The real encrypted-archive control is TestConfigurationMigrationArchiveScope.
"""

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]


def guide():
    return (ROOT / "docs/CLOUD.md").read_text(encoding="utf-8")


def section(text, heading, level):
    return " ".join(text.split(f"{level} {heading}\n", 1)[1].split(f"\n{level} ", 1)[0].split())


class CloudMigrationDocsTest(unittest.TestCase):
    def test_in_app_guide_matches_canonical(self):
        self.assertEqual(guide(), (ROOT / "frontend-modern/public/docs/CLOUD.md").read_text())

    def test_export_scope_is_not_a_portable_installation_promise(self):
        text = section(guide(), "Migrating To/From Cloud", "##")
        for boundary in (
            "not the full installation", "Metrics and audit history",
            "incidents and queued notifications", "agent inventory and enrolment state",
            "profiles and assignments", "TrueNAS, vSphere and Machine Availability",
            "local login credentials or deployment overrides", "exporting version",
            "MIGRATION.md#configuration-transfer", "do not reveal the original tokens",
            "Hosted automatic backups and this downloaded export are different things",
            "Do not assume access to the hosted filesystem", "MIGRATION.md#full-state-recovery",
            "Do not mix encrypted files and keys", "Keep exports, passphrases and credentials private",
        ):
            with self.subTest(boundary=boundary):
                self.assertIn(boundary, text)
        self.assertNotIn("fully portable", guide())
        self.assertIn("not a complete copy of the hosted installation",
                      section(guide(), "Data & Privacy", "##"))

    def test_cloud_guide_aligns_mobile_retirement_and_restore_button_with_source(self):
        text = guide()
        self.assertNotIn("Mobile ready", text)
        self.assertNotIn("Set Up Mobile Access", text)
        self.assertNotIn("**Settings → Pulse Mobile**", text)
        for phrase in (
            "Pulse Mobile is being retired on 31 March 2027",
            "Relay is no longer sold",
            "**ntfy**, **Gotify**, or **Pushover**",
            "**Settings → Security → Pulse Mobile** (`/settings/system-relay`)",
            "Restore Backup",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

        catalog = (ROOT / "frontend-modern/src/components/Settings/settingsNavCatalog.ts").read_text(encoding="utf-8")
        security_group = catalog.split("id: 'security'", 1)[1]
        self.assertIn("id: 'system-relay'", security_group)
        self.assertIn("label: 'Pulse Mobile'", security_group)
        recovery = (ROOT / "frontend-modern/src/components/Settings/RecoverySettingsPanel.tsx").read_text(encoding="utf-8")
        self.assertIn("Restore Configuration", recovery)
        self.assertIn("Restore Backup", recovery)

    def test_both_directions_preserve_access_source_and_destination(self):
        for heading in ("Self-Hosted → Cloud", "Cloud → Self-Hosted"):
            text = section(guide(), heading, "###")
            with self.subTest(direction=heading):
                for boundary in ("destination-local administrator access", "notification destinations",
                                 "API-token records", "not", "merge", "passphrase", "export",
                                 "excluded connections and settings", "before retiring"):
                    self.assertIn(boundary, text)
        hosted_exit = section(guide(), "Cloud → Self-Hosted", "###")
        self.assertIn("do not cancel it or discard the source", hosted_exit)
        self.assertIn("verify your Pro licence separately", hosted_exit)

    def test_retargeting_preserves_identity_and_does_not_inherit_endpoint_trust(self):
        text = section(guide(), "Migrating To/From Cloud", "##")
        self.assertEqual(text.count("UNIFIED_AGENT.md#moving-pulse-to-a-new-address"), 2)
        for boundary in ("saved identity and credential", "host's platform",
                         "rather than creating a replacement token", "HTTPS verification enabled",
                         "installer download", "agent connection", "certificate pin",
                         "not automatically trust for the new endpoint", "fresh ordinary reports",
                         "agent admission", "before enabling remote actions"):
            with self.subTest(boundary=boundary):
                self.assertIn(boundary, text)
        self.assertNotIn("Update agent `--url` flags", text)
        self.assertNotIn("```", text, "No generic credential, reinstall or hosted-filesystem recipe")

    def test_cloud_availability_matches_docs_index_without_unscheduled_promises(self):
        text = " ".join(guide().split())
        docs_index = " ".join((ROOT / "docs/README.md").read_text(encoding="utf-8").split())
        for doc in (docs_index, text):
            self.assertIn("Pulse Cloud is open to managed service providers", doc)
            self.assertIn("It is not generally available for individual installations", doc)
        self.assertIn("To monitor your own systems, [install Pulse yourself](INSTALL.md).", text)
        self.assertIn("Custom domains are not supported.", text)
        self.assertNotIn("planned for a future release", text)
        self.assertIn("capped at Scale (40 client workspaces)", text)
        self.assertIn("with a [14-day free trial](https://cloud.pulserelay.pro/cloud/msp/signup)", text)
        self.assertIn("cloud.pulserelay.pro/cloud/msp/signup", text)
        self.assertIn("cloud.pulserelay.pro/portal", text)
        self.assertIn("with no larger MSP plan today.", text)
        self.assertNotIn("There is no larger MSP plan or Pulse-hosted MSP service today.", text)
        self.assertNotIn("Pulse-hosted MSP is available only as a request-assisted option", text)
        features_go = (ROOT / "pkg/licensing/features.go").read_text(encoding="utf-8")
        self.assertIn('"msp_scale":   40', features_go)
        signup_go = (ROOT / "internal/cloudcp/public_msp_signup_handlers.go").read_text(encoding="utf-8")
        self.assertIn('canonicalPublicMSPSignupPath = "/cloud/msp/signup"', signup_go)
        self.assertIn("First workspace label", signup_go)
        self.assertIn("Install agents", signup_go)

        getting_started = section(guide(), "Getting Started", "##")
        for phrase in (
            "Solo (up to 3 client workspaces), Starter (5), Growth (15), or Scale (40)",
            "requires a card up front",
            "First workspace label",
            "Stripe receives that label.",
            "Install agents",
            "Proxmox VE node for VM inventory",
            "Proxmox Backup Server for backups",
            "zero-VPN Proxmox/PBS proxying",
            "[MSP Multi-Client Management](MSP.md)",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, getting_started)
        self.assertIn("[MSP Multi-Client Management](MSP.md)", section(guide(), "See Also", "##"))

    def test_cloud_guide_tracks_portal_stale_health_and_agent_recency(self):
        portal_section = section(guide(), "Monitoring Workspace Health in the Portal", "###")
        for phrase in (
            "cloud.pulserelay.pro/portal",
            "**Clients**",
            "Last agent <age>",
            "**Setup**, **Alerts**, and **Health**",
            "stop updating for more than 5 minutes",
            "flags the workspace as **Stale**",
            "moves it into **Review** instead of showing green **Healthy**",
            "**Client onboarding**",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, portal_section)

        presentation = (
            ROOT / "internal/cloudcp/portal/frontend/src/workspace_presentation.ts"
        ).read_text(encoding="utf-8")
        self.assertIn("WORKSPACE_HEALTH_STALE_MS = 5 * 60 * 1000", presentation)
        self.assertIn("workspaceLastAgentAge", presentation)
        self.assertIn("'Stale · '", presentation)
        shell_view = (
            ROOT / "internal/cloudcp/portal/frontend/src/shell_view.ts"
        ).read_text(encoding="utf-8")
        self.assertIn("Last agent ", shell_view)
        self.assertIn("badge-stale", shell_view)

    def test_cloud_guide_documents_tenant_outbound_special_use_restrictions(self):
        conn_section = section(guide(), "3. Add Proxmox / TrueNAS Connections", "###")
        for phrase in (
            "Hosted Pulse Cloud workspaces refuse direct outbound connections, availability checks, address probes, and SMTP targets",
            "shared/special-use internal ranges (`100.64.0.0/10`",
            "`192.0.0.0/24`, `198.18.0.0/15`, and `240.0.0.0/4`",
            "Use outbound Pulse agents for private or overlay-network infrastructure",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, conn_section)

        tenant_outbound = (
            ROOT / "internal/securityutil/tenant_outbound.go"
        ).read_text(encoding="utf-8")
        self.assertIn("TreatSpecialUseAsPrivate: true", tenant_outbound)
        outbound_http = (
            ROOT / "pkg/securityutil/outbound_http.go"
        ).read_text(encoding="utf-8")
        self.assertIn("TreatSpecialUseAsPrivate", outbound_http)

    def test_import_errors_and_cutover_do_not_trigger_destructive_diagnostics(self):
        text = section(guide(), "Migrating To/From Cloud", "##")
        for boundary in ("Import can activate monitoring", "single-active cutover before importing",
                         "retain independent monitoring", "does not grant hosted filesystem",
                         "stop before importing", "reload/apply failure",
                         "settings may already have been written", "before repeating it",
                         "stop the trial destination", "intact source", "avoid two active writers",
                         "Do not induce alerts, replay a queue or run a workload action",
                         "not proof of full recovery", "Missing history", "does not prove collection failed"):
            with self.subTest(boundary=boundary):
                self.assertIn(boundary, text)

    def test_cloud_guide_documents_superseded_token_recovery_and_oidc_timeout(self):
        agents_section = section(guide(), "2. Connect Agents", "###")
        for phrase in (
            "bound_by_token_ids",
            "bound_by_token_names",
            "Settings → Security → API Access",
            "revoke the superseded token",
            "UNIFIED_AGENT.md#commands-enabled-but-remote-control-blocked",
        ):
            with self.subTest(section="agents", phrase=phrase):
                self.assertIn(phrase, agents_section)

        verify_section = section(guide(), "Verify the move before retiring the source", "###")
        for phrase in (
            "15-second per-request HTTP client timeout",
            "both default and custom CA bundle clients",
            "stalled IdP endpoint fails after 15 seconds",
            "without restarting Pulse",
            "Cloud metadata and credential endpoints remain blocked ahead of every allow flag",
            "[OIDC and SSO](OIDC.md)",
        ):
            with self.subTest(section="verify", phrase=phrase):
                self.assertIn(phrase, verify_section)

        binding_go = (ROOT / "internal/api/agent_exec_token_binding.go").read_text(encoding="utf-8")
        self.assertIn('"bound_by_token_ids"', binding_go)
        self.assertIn('"bound_by_token_names"', binding_go)
        oidc_go = (ROOT / "internal/api/oidc_service.go").read_text(encoding="utf-8")
        self.assertIn("const oidcHTTPClientTimeout = 15 * time.Second", oidc_go)

        cloud_src = ROOT / "docs/CLOUD.md"
        cloud_mirror = ROOT / "frontend-modern/public/docs/CLOUD.md"
        self.assertEqual(cloud_src.read_bytes(), cloud_mirror.read_bytes())
        cloud_norm = " ".join(cloud_src.read_text(encoding="utf-8").split())
        for phrase in (
            "Alert webhooks, Apprise HTTP endpoints, and Cloud Companion off-site webhooks also enforce the shared cloud metadata and credential endpoint floor ahead of **Allowed Private IP Ranges for Webhooks** at both URL validation and dial time",
            "Cloud Companion off-site webhooks refuse private, loopback, link-local, and shared/special-use internal ranges",
        ):
            with self.subTest(doc="docs/CLOUD.md", phrase=phrase):
                self.assertIn(phrase, cloud_norm)

        companion_go = (ROOT / "internal/api/companion_handlers.go").read_text(encoding="utf-8")
        self.assertIn("pkgsecurityutil.IsCloudMetadataIP(ip) || pkgsecurityutil.IsSpecialUseInternalIP(ip)", companion_go)

    def test_cloud_and_deployment_guides_document_sso_trusted_origins_boundary(self):
        sso_outbound = (ROOT / "internal/api/sso_outbound.go").read_text(encoding="utf-8")
        self.assertIn("PULSE_SSO_TRUSTED_ORIGINS", sso_outbound)
        for doc_name in (
            "CLOUD.md",
            "MULTI_TENANT.md",
            "DEPLOYMENT_MODELS.md",
            "PULSE_PRO.md",
            "MIGRATION.md",
        ):
            canonical = (ROOT / "docs" / doc_name).read_text(encoding="utf-8")
            mirror = (ROOT / "frontend-modern/public/docs" / doc_name).read_text(encoding="utf-8")
            with self.subTest(doc=doc_name):
                self.assertEqual(canonical, mirror)
                flat = " ".join(canonical.split())
                self.assertIn("PULSE_SSO_TRUSTED_ORIGINS", flat)
                self.assertIn("pulse cloud", flat.lower())
                self.assertTrue(
                    "ignores `pulse_sso_trusted_origins`" in flat.lower()
                    or "`pulse_sso_trusted_origins` is ignored" in flat.lower()
                    or "ignored in hosted pulse cloud" in flat.lower(),
                    f"{doc_name} must state that hosted Pulse Cloud ignores PULSE_SSO_TRUSTED_ORIGINS",
                )

    def test_docs_index_links_agent_token_conflict_and_pbs_unmute_recovery(self):
        docs_readme = (ROOT / "docs/README.md").read_text(encoding="utf-8")
        self.assertEqual(
            docs_readme,
            (ROOT / "frontend-modern/public/docs/README.md").read_text(encoding="utf-8"),
        )
        for link in (
            "[Agent reinstall token conflict](UNIFIED_AGENT.md#commands-enabled-but-remote-control-blocked)",
            "[Un-muting a PBS server](PBS.md#un-muting-an-api-only-pbs-server)",
        ):
            with self.subTest(link=link):
                self.assertIn(link, docs_readme)

    def test_multi_tenant_and_deployment_models_document_webhook_metadata_floor(self):
        multi_tenant = (ROOT / "docs/MULTI_TENANT.md").read_text(encoding="utf-8")
        self.assertEqual(
            multi_tenant,
            (ROOT / "frontend-modern/public/docs/MULTI_TENANT.md").read_text(encoding="utf-8"),
        )
        self.assertNotIn("An instance administrator can add any address.", multi_tenant)
        multi_flat = " ".join(multi_tenant.split())
        for phrase in (
            "alert webhooks, Apprise HTTP endpoints, audit webhooks, Cloud Companion off-site webhooks, and SSO fetches still enforce the shared cloud metadata and platform credential floor ahead of **Allowed Private IP Ranges for Webhooks** and `PULSE_SSO_TRUSTED_ORIGINS`",
            "including trailing-dot hostnames, DNS answers, and IPv6 transition forms",
        ):
            with self.subTest(doc="MULTI_TENANT.md", phrase=phrase):
                self.assertIn(phrase, multi_flat)

        deployment_models = (ROOT / "docs/DEPLOYMENT_MODELS.md").read_text(encoding="utf-8")
        self.assertEqual(
            deployment_models,
            (ROOT / "frontend-modern/public/docs/DEPLOYMENT_MODELS.md").read_text(encoding="utf-8"),
        )
        deploy_flat = " ".join(deployment_models.split())
        for phrase in (
            "Alert webhooks, Apprise HTTP endpoints, and Cloud Companion off-site webhooks enforce that same shared cloud metadata floor ahead of **Allowed Private IP Ranges for Webhooks** at both URL validation and dial time",
            "Cloud Companion off-site webhooks also refuse private, loopback, link-local, and shared/special-use internal ranges",
        ):
            with self.subTest(doc="DEPLOYMENT_MODELS.md", phrase=phrase):
                self.assertIn(phrase, deploy_flat)

        webhook_ssrf = (ROOT / "internal/notifications/webhook_ssrf.go").read_text(encoding="utf-8")
        webhook_delivery = (ROOT / "internal/notifications/webhook_delivery.go").read_text(encoding="utf-8")
        companion_go = (ROOT / "internal/api/companion_handlers.go").read_text(encoding="utf-8")
        self.assertIn("pkgsecurityutil.IsCloudMetadataHostname(host)", webhook_ssrf)
        self.assertIn("pkgsecurityutil.IsCloudMetadataIP(ip)", webhook_ssrf)
        self.assertIn("pkgsecurityutil.IsCloudMetadataHostname(host)", webhook_delivery)
        self.assertIn("pkgsecurityutil.IsCloudMetadataIP(ip)", webhook_delivery)
        self.assertIn("pkgsecurityutil.IsCloudMetadataIP(ip) || pkgsecurityutil.IsSpecialUseInternalIP(ip)", companion_go)

    def test_cloud_and_msp_guides_document_watchdog_tenant_policy_and_fetch_url_floor(self):
        cloud_src = ROOT / "docs/CLOUD.md"
        cloud_mirror = ROOT / "frontend-modern/public/docs/CLOUD.md"
        self.assertEqual(cloud_src.read_bytes(), cloud_mirror.read_bytes())
        cloud_flat = " ".join(cloud_src.read_text(encoding="utf-8").split())
        for phrase in (
            "External watchdog (dead-man switch) ping URLs (`/api/alerts/deadman`, HTTP `403` without saving)",
            "AI `fetch_url` enforces the same unconditional cloud metadata floor with pre-connect pinned-IP dialing",
        ):
            with self.subTest(doc="CLOUD.md", phrase=phrase):
                self.assertIn(phrase, cloud_flat)

        msp_src = ROOT / "docs/MSP.md"
        msp_mirror = ROOT / "frontend-modern/public/docs/MSP.md"
        self.assertEqual(msp_src.read_bytes(), msp_mirror.read_bytes())
        msp_flat = " ".join(msp_src.read_text(encoding="utf-8").split())
        for phrase in (
            "External watchdog (dead-man switch) ping URLs (`/api/alerts/deadman`, returning HTTP `403` without saving)",
            "including LAN External watchdog receivers",
        ):
            with self.subTest(doc="MSP.md", phrase=phrase):
                self.assertIn(phrase, msp_flat)

        alerts_go = (ROOT / "internal/api/alerting/alerts.go").read_text(encoding="utf-8")
        self.assertIn("securityutil.CheckTenantOutboundDestination(r.Context(), config.PingURL)", alerts_go)
        ai_service = (ROOT / "internal/ai/service.go").read_text(encoding="utf-8")
        self.assertIn("securityutil.DialPinnedIPs(", ai_service)

    def test_multi_tenant_and_deployment_models_document_watchdog_and_fetch_url_floor(self):
        for doc_name in ("MULTI_TENANT.md", "DEPLOYMENT_MODELS.md"):
            canonical = ROOT / "docs" / doc_name
            mirror = ROOT / "frontend-modern/public/docs" / doc_name
            self.assertEqual(canonical.read_bytes(), mirror.read_bytes())
            flat = " ".join(canonical.read_text(encoding="utf-8").split())
            for phrase in (
                "External watchdog (dead-man switch) ping URLs (`/api/alerts/deadman`)",
                "HTTP `403` without saving",
                "AI `fetch_url` enforces",
                "ahead of `PULSE_AI_ALLOW_LOOPBACK` and `PULSE_AI_ALLOW_PRIVATE_IPS` with pre-connect pinned-IP dialing",
            ):
                with self.subTest(doc=doc_name, phrase=phrase):
                    self.assertIn(phrase, flat)

        router_go = (ROOT / "internal/api/router_routes_monitoring.go").read_text(encoding="utf-8")
        self.assertIn("withTenantOutboundPolicy(r.config, r.alertHandlers.HandleAlerts)", router_go)
        alerts_go = (ROOT / "internal/api/alerting/alerts.go").read_text(encoding="utf-8")
        self.assertIn("securityutil.CheckTenantOutboundDestination(r.Context(), config.PingURL)", alerts_go)
        ai_service = (ROOT / "internal/ai/service.go").read_text(encoding="utf-8")
        self.assertIn("func isBlockedFetchIP(ip net.IP) bool", ai_service)
        self.assertIn("securityutil.DialPinnedIPs(", ai_service)

    def test_cloud_guide_documents_watchdog_import_refusal_and_portal_server_clock(self):
        cloud_src = ROOT / "docs/CLOUD.md"
        cloud_mirror = ROOT / "frontend-modern/public/docs/CLOUD.md"
        self.assertEqual(cloud_src.read_bytes(), cloud_mirror.read_bytes())
        cloud_flat = " ".join(cloud_src.read_text(encoding="utf-8").split())
        for phrase in (
            "importing a configuration backup (`POST /api/config/import`) holds `deadMan.pingUrl` to the same policy, refusing the entire archive with HTTP `403` (`Backup not imported.`) before staging anything",
            "private-network External watchdog ping URL or another destination blocked by hosted tenant outbound policy, Cloud refuses the entire import with HTTP `403` (`Backup not imported.`)",
            "Client health-check staleness, recency ages, onboarding diagnostics, and provider plan expiry windows (`plan.expires_at`) anchor to the control plane's live non-cached HTTP `Date` clock rather than the browser's local clock",
            "local 60-second reload cooldowns keep using local elapsed time",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, cloud_flat)

        import_limits = (ROOT / "internal/api/configapi/config_import_tenant_limits.go").read_text(encoding="utf-8")
        self.assertIn('checkTenantImportDestination(ctx, "External watchdog", archive.DeadMan.PingURL)', import_limits)
        server_clock = (ROOT / "internal/cloudcp/portal/frontend/src/server_clock.ts").read_text(encoding="utf-8")
        self.assertIn("export function observePortalServerDateHeader(", server_clock)
        workspace_pres = (ROOT / "internal/cloudcp/portal/frontend/src/workspace_presentation.ts").read_text(encoding="utf-8")
        self.assertIn("export const WORKSPACE_HEALTH_STALE_MS = 5 * 60 * 1000;", workspace_pres)
        self.assertIn("now = getPortalServerDate()", workspace_pres)
        provider_plan = (ROOT / "internal/cloudcp/portal/frontend/src/provider_plan.ts").read_text(encoding="utf-8")
        self.assertIn("getPortalServerNow", provider_plan)

    def test_cloud_guide_documents_portal_active_alerts_and_pending_access_badge(self):
        cloud_src = ROOT / "docs/CLOUD.md"
        cloud_mirror = ROOT / "frontend-modern/public/docs/CLOUD.md"
        self.assertEqual(cloud_src.read_bytes(), cloud_mirror.read_bytes())
        portal_section = section(cloud_src.read_text(encoding="utf-8"), "Monitoring Workspace Health in the Portal", "###")
        for phrase in (
            "**Active alerts** tile with its as-of recency",
            "**Open alerts** (`/alerts`)",
            "**Set up alerts** (`/alerts/notifications`)",
            "**Open reports** (`/settings/support/reporting`)",
            "pending team invitations display a **Pending** badge",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, portal_section)

        account_view = (ROOT / "internal/cloudcp/portal/frontend/src/account_view.ts").read_text(encoding="utf-8")
        self.assertIn("const WORKSPACE_ALERTS_OVERVIEW_TARGET_PATH = '/alerts';", account_view)
        self.assertIn("const WORKSPACE_ALERTS_NOTIFICATIONS_TARGET_PATH = '/alerts/notifications';", account_view)
        self.assertIn("const WORKSPACE_REPORTING_TARGET_PATH = '/settings/support/reporting';", account_view)
        self.assertIn("'Set up alerts' : 'Open alerts'", account_view)
        self.assertIn("pendingBadge.className = 'badge badge-checking access-pending-badge';", account_view)
        shell_view = (ROOT / "internal/cloudcp/portal/frontend/src/shell_view.ts").read_text(encoding="utf-8")
        self.assertIn("<span>Active alerts</span>", shell_view)
        self.assertIn("Open reports", shell_view)


if __name__ == "__main__":
    unittest.main()
