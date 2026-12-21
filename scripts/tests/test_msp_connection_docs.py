#!/usr/bin/env python3
"""Keep provider connection help within the chosen network and access boundary.

Source/document consistency only: no setup script, provider call, ACL or guest
operation is executed. The normal documentation shards discover this suite.
"""

from pathlib import Path
import re
import unittest

ROOT = Path(__file__).resolve().parents[2]
HEADING = "## Connecting a client's Proxmox or PBS over your VPN\n"


def connection_help():
    text = (ROOT / "docs/MSP.md").read_text(encoding="utf-8")
    return text.split(HEADING, 1)[1].split("\n## ", 1)[0]


class MSPConnectionDocsTest(unittest.TestCase):
    def test_host_connectivity_is_not_runtime_or_collection_acceptance(self):
        text = " ".join(connection_help().split())
        for distinction in (
            "client workspace's Pulse runtime", "only a preliminary check",
            "different routes, DNS and certificate trust",
            "neither authenticated collection nor access to every cluster member",
            "do not expose it publicly", "ordinary polling for each intended member",
            "primary is not proof that all members or optional checks work",
            "unavailable readings distinct from measured zero",
        ):
            with self.subTest(distinction=distinction):
                self.assertIn(distinction, text)

    def test_first_seen_pin_is_not_independent_server_authentication(self):
        text = " ".join(connection_help().split())
        for boundary in (
            "independently trusted client console", "**runtime** needs",
            "matching endpoint hostname", "independently verified SHA-256",
            "first-seen pinning does not independently authenticate the server",
            "solely from the failing connection", "copy one member's pin",
            "disable verification",
        ):
            with self.subTest(boundary=boundary):
                self.assertIn(boundary, text)
        self.assertNotIn("Self-signed certificates are handled automatically", text)
        # The docs rest on one rule: the pin is whatever certificate the
        # answering candidate presented, so it is first-seen, not independently
        # verified. Check that relationship rather than an exact return line;
        # TestInstallGrantAutoRegisterStillSelectsReachableFallback covers it
        # at runtime.
        source = (ROOT / "internal/api/configapi/config_setup_handlers.go").read_text()
        selection = source.split("func selectAutoRegisterHost(", 1)[1].split("\nfunc ", 1)[0]
        self.assertRegex(selection, r"fingerprint, err := fetchTLSFingerprint\(candidate\)")
        self.assertRegex(selection, r"return candidate, fingerprint, true\b")

    def test_generated_root_acls_and_optional_reads_are_not_required_baseline(self):
        text = " ".join(connection_help().split())
        for boundary in (
            "`PVEAuditor` provides baseline inventory and metrics",
            "intersection of the user and token permissions",
            "Keep privilege separation enabled", "do not modify the built-in role",
            "administrative change, not a read-only test", "ACLs at `/`",
            "`VM.GuestAgent.Audit`", "`VM.GuestAgent.FileRead`", "`VM.Monitor`",
            "existing deliberately scoped token can be entered directly",
            "never a command line or public report", "Do not rerun setup",
            "remain unavailable without granting more access",
        ):
            with self.subTest(boundary=boundary):
                self.assertIn(boundary, text)
        self.assertNotIn("`PVEAuditor` role is not sufficient on its own", text)
        source = (ROOT / "internal/api/configapi/setup_script_render.go").read_text()
        for marker in (
            "pveum aclmod / -user pulse-monitor@pve -role PVEAuditor",
            'pveum aclmod / -token "$PULSE_TOKEN_ID" -role PulseMonitor',
            'EXTRA_PRIVS+=("VM.GuestAgent.Audit")',
            'EXTRA_PRIVS+=("VM.Monitor")',
        ):
            self.assertIn(marker, source)
        self.assertNotIn("VM.GuestAgent.FileRead", source)

    def test_existing_help_targets_safety_and_shipped_copy_remain_usable(self):
        section = connection_help()
        text = " ".join(section.split())
        self.assertIn("defer setup, live tests and guest-agent probes", text)
        self.assertIn("this connection workflow is not guest recovery", text)
        self.assertNotIn("```", section, "reuse existing guidance, not a new secret-bearing command")
        links = re.findall(r"\]\(([A-Z_]+\.md)#([a-z0-9-]+)\)", section)
        self.assertGreaterEqual(len(links), 4)
        for name, anchor in links:
            target = (ROOT / "docs" / name).read_text(encoding="utf-8")
            headings = re.findall(r"^#+ (.+)$", target, re.MULTILINE)
            anchors = [re.sub(r"[^\w -]", "", h).strip().lower().replace(" ", "-") for h in headings]
            with self.subTest(link=f"{name}#{anchor}"):
                self.assertIn(anchor, anchors)
        self.assertEqual(
            (ROOT / "docs/MSP.md").read_bytes(),
            (ROOT / "frontend-modern/public/docs/MSP.md").read_bytes(),
        )

    def test_reporting_help_uses_support_settings_group_in_msp_and_ai_guides(self):
        for name in ("MSP", "AI"):
            with self.subTest(guide=name):
                canonical = ROOT / f"docs/{name}.md"
                shipped = ROOT / f"frontend-modern/public/docs/{name}.md"
                self.assertEqual(canonical.read_bytes(), shipped.read_bytes())
                text = " ".join(canonical.read_text(encoding="utf-8").split())
                self.assertIn("**Settings → Support → Data & Reports** (`/settings/support/reporting`)", text)
                self.assertNotIn("Settings → Data & Reports", text)
        catalog = (ROOT / "frontend-modern/src/components/Settings/settingsNavCatalog.ts").read_text(encoding="utf-8")
        self.assertIn("id: 'support-reporting'", catalog)
        self.assertIn("label: 'Data & Reports'", catalog)
        nav = (ROOT / "frontend-modern/src/components/Settings/settingsNavigationModel.ts").read_text(encoding="utf-8")
        self.assertIn("const SUPPORT_REPORTING_PREFIX = `${SUPPORT_PREFIX}/reporting`;", nav)

    def test_msp_help_tracks_v6100_eval_bundle_and_workspace_membership_sync(self):
        doc = (ROOT / "docs/MSP.md").read_text(encoding="utf-8")
        self.assertEqual(
            (ROOT / "docs/MSP.md").read_bytes(),
            (ROOT / "frontend-modern/public/docs/MSP.md").read_bytes(),
        )
        text = " ".join(doc.split())
        for phrase in (
            "published with Pulse v6.10.0",
            "export PULSE_VERSION=v6.10.0",
            "Membership changes in the portal propagate into every client workspace organization record first.",
            "Removing a teammate or lowering their role revokes or reduces their workspace authority immediately",
            "stored checkout contact email cannot re-seed a removed member through a tenant-bound sign-in link",
            "without an AI-generated narrative",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)
        self.assertNotIn("export PULSE_VERSION=v6.9.0", doc)
        self.assertNotIn("export PULSE_VERSION=v6.8.0", doc)
        self.assertNotIn("Pulse Assistant narrative", text)

        handlers = (ROOT / "internal/cloudcp/account/handlers.go").read_text(encoding="utf-8")
        for marker in (
            "RevokeWorkspaceAccess(ctx context.Context, accountID, userID string) error",
            "LowerWorkspaceAccess(ctx context.Context, accountID, userID string, role registry.MemberRole) error",
            "SyncWorkspaceAccess(ctx context.Context, accountID, userID string, role registry.MemberRole) error",
        ):
            self.assertIn(marker, handlers)

    def test_hosted_msp_portal_quota_expired_link_and_org_owner_branding_match_source(self):
        doc = (ROOT / "docs/MSP.md").read_text(encoding="utf-8")
        self.assertEqual(
            (ROOT / "docs/MSP.md").read_bytes(),
            (ROOT / "frontend-modern/public/docs/MSP.md").read_bytes(),
        )
        text = " ".join(doc.split())
        for phrase in (
            "**Pulse Cloud hosted MSP.**",
            "cloud.pulserelay.pro/cloud/msp/signup",
            "https://cloud.pulserelay.pro/portal",
            "/portal?auth=expired",
            "**Upgrade plan**",
            "top-left **Portal** link (`cloud_portal_url`)",
            "PUT /api/runtime/branding",
            "while instance-admin server controls remain hidden",
            "Scale, at 40 client workspaces, is the largest plan across both provider-hosted MSP and Pulse Cloud hosted MSP, with no larger MSP plan today.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)
        self.assertNotIn("there is no larger or Pulse-hosted MSP plan today", text)

        auth_handlers = (ROOT / "internal/cloudcp/auth/handlers.go").read_text(encoding="utf-8")
        self.assertIn('redirectPath+sep+"auth=expired"', auth_handlers)
        auth_ctrl = (
            ROOT / "internal/cloudcp/portal/frontend/src/auth_controller.ts"
        ).read_text(encoding="utf-8")
        self.assertIn("Your sign-in link has expired or was already used.", auth_ctrl)
        shell_view = (
            ROOT / "internal/cloudcp/portal/frontend/src/shell_view.ts"
        ).read_text(encoding="utf-8")
        self.assertIn("Upgrade plan", shell_view)
        self.assertIn("account.hosted_plan", shell_view)
        entitlement_go = (ROOT / "pkg/licensing/entitlement_payload.go").read_text(encoding="utf-8")
        self.assertIn('CloudPortalURL string `json:"cloud_portal_url,omitempty"`', entitlement_go)
        app_layout = (ROOT / "frontend-modern/src/AppLayout.tsx").read_text(encoding="utf-8")
        self.assertIn("getCloudPortalUrl()", app_layout)
        self.assertIn("<span>Portal</span>", app_layout)
        sys_settings = (
            ROOT / "frontend-modern/src/components/Settings/useSystemSettingsState.ts"
        ).read_text(encoding="utf-8")
        self.assertIn("SettingsAPI.updateRuntimeBranding", sys_settings)

        pro_doc = " ".join((ROOT / "docs/PULSE_PRO.md").read_text(encoding="utf-8").split())
        self.assertIn("`cloud_portal_url`", pro_doc)
        self.assertIn("`hosted_mode`", pro_doc)

    def test_msp_help_tracks_hosted_checkout_workspace_label_and_opt_in_eval_telemetry(self):
        doc = (ROOT / "docs/MSP.md").read_text(encoding="utf-8")
        self.assertEqual(
            (ROOT / "docs/MSP.md").read_bytes(),
            (ROOT / "frontend-modern/public/docs/MSP.md").read_bytes(),
        )
        text = " ".join(doc.split())
        for phrase in (
            "requires a card up front (cancel before the trial ends to pay nothing)",
            "provisions your first client workspace automatically as part of your plan quota",
            "**First workspace label**",
            "Stripe receives that label",
            "on the Proxmox VE node for VM inventory, and on Proxmox Backup Server for backups",
            "`CP_MSP_ONBOARDING_TELEMETRY=false`",
            "`PULSE_PROVIDER_MSP_ONBOARDING_TELEMETRY=true`",
            "share onboarding milestones with Pulse for up to 30 days",
            "first accepted agent data within 30 minutes or later",
            "No client names, inventory, report contents, or licence identifiers are sent",
            "recreate the control plane",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

        signup = (ROOT / "internal/cloudcp/public_msp_signup_handlers.go").read_text(encoding="utf-8")
        for marker in (
            "Card required · Cancel before the trial ends to pay nothing.",
            "First workspace label (optional)",
            "Stripe receives this label.",
            "For VM inventory, install on the Proxmox VE node. For backups, install on Proxmox Backup Server.",
        ):
            self.assertIn(marker, signup)

        env_example = (ROOT / "deploy/provider-msp/.env.example").read_text(encoding="utf-8")
        self.assertIn("CP_MSP_ONBOARDING_TELEMETRY=false", env_example)
        setup_sh = (ROOT / "deploy/provider-msp/setup.sh").read_text(encoding="utf-8")
        self.assertIn("PULSE_PROVIDER_MSP_ONBOARDING_TELEMETRY", setup_sh)
        self.assertIn("set_env_value CP_MSP_ONBOARDING_TELEMETRY true", setup_sh)

    def test_msp_help_tracks_portal_stale_health_and_agent_recency(self):
        doc = (ROOT / "docs/MSP.md").read_text(encoding="utf-8")
        self.assertEqual(
            (ROOT / "docs/MSP.md").read_bytes(),
            (ROOT / "frontend-modern/public/docs/MSP.md").read_bytes(),
        )
        text = " ".join(doc.split())
        for phrase in (
            "shows how recently a reporting agent checked in",
            "flags the workspace as **Stale**",
            "stop updating for more than 5 minutes",
            "with both ages shown in **Client onboarding**",
            "anchored to the control plane's live HTTP `Date` clock rather than the browser's local clock",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

        presentation = (
            ROOT / "internal/cloudcp/portal/frontend/src/workspace_presentation.ts"
        ).read_text(encoding="utf-8")
        self.assertIn("WORKSPACE_HEALTH_STALE_MS = 5 * 60 * 1000", presentation)
        self.assertIn("workspaceLastAgentAge", presentation)
        self.assertIn("getPortalServerDate", presentation)
        portal_api = (
            ROOT / "internal/cloudcp/portal/frontend/src/api.ts"
        ).read_text(encoding="utf-8")
        self.assertIn("observePortalServerDateHeader", portal_api)
        shell_view = (
            ROOT / "internal/cloudcp/portal/frontend/src/shell_view.ts"
        ).read_text(encoding="utf-8")
        self.assertIn("badge-stale", shell_view)
        self.assertIn("Last agent ", shell_view)

    def test_pulse_pro_help_tracks_oidc_timeout_outbound_floor_and_portal_staleness(self):
        doc_path = ROOT / "docs/PULSE_PRO.md"
        mirror_path = ROOT / "frontend-modern/public/docs/PULSE_PRO.md"
        self.assertEqual(doc_path.read_bytes(), mirror_path.read_bytes())

        text = " ".join(doc_path.read_text(encoding="utf-8").split())
        for phrase in (
            "15-second HTTP client timeout on both default and custom CA clients",
            "`169.254.169.0/24`",
            "`169.254.170.0/24`",
            "`fd00:ec2::/64`",
            "`fd20:ce::254`",
            "`100.100.100.200`",
            "`192.0.0.192`",
            "`168.63.129.16`",
            "`100.64.0.0/10`",
            "`192.0.0.0/24`",
            "`198.18.0.0/15`",
            "`240.0.0.0/4`",
            "Self-hosted organisations keep private-network access while still refusing those cloud metadata and credential endpoints.",
            "shows reporting-agent recency (`last_agent_seen_at`)",
            "health checks are older than 5 minutes as **Stale** (`Stale · <age>`) instead of **Healthy**",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

        oidc_src = (ROOT / "internal/api/oidc_service.go").read_text(encoding="utf-8")
        self.assertIn("oidcHTTPClientTimeout = 15 * time.Second", oidc_src)

        outbound_src = (ROOT / "pkg/securityutil/outbound_http.go").read_text(encoding="utf-8")
        for cidr in ("169.254.169.0/24", "169.254.170.0/24", "fd00:ec2::/64", "168.63.129.16"):
            self.assertIn(cidr, outbound_src)

        tenant_outbound = (ROOT / "internal/securityutil/tenant_outbound.go").read_text(encoding="utf-8")
        self.assertIn("TreatSpecialUseAsPrivate: true", tenant_outbound)

    def test_msp_help_tracks_hosted_vs_self_hosted_outbound_and_sso_boundaries(self):
        doc_path = ROOT / "docs/MSP.md"
        mirror_path = ROOT / "frontend-modern/public/docs/MSP.md"
        self.assertEqual(doc_path.read_bytes(), mirror_path.read_bytes())

        text = " ".join(doc_path.read_text(encoding="utf-8").split())
        for phrase in (
            "### Outbound boundaries (hosted vs self-hosted MSP)",
            "**Pulse Cloud hosted MSP (`PULSE_HOSTED_MODE`):**",
            "`100.64.0.0/10`",
            "`192.0.0.0/24`",
            "`198.18.0.0/15`",
            "`240.0.0.0/4`",
            "`169.254.169.0/24`",
            "`169.254.170.0/24`",
            "`fd00:ec2::/64`",
            "`fd20:ce::254`",
            "`100.100.100.200`",
            "`192.0.0.192`",
            "`168.63.129.16`",
            "Provider-hosted MSP and self-hosted shared-process organizations:",
            "15-second per-request timeout on both default and custom CA clients",
            "`PULSE_SSO_TRUSTED_ORIGINS`",
            "In hosted Pulse Cloud workspaces, `PULSE_SSO_TRUSTED_ORIGINS` is ignored",
            "(OIDC.md#outbound-network-boundaries-for-idp-fetches)",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

        sso_outbound = (ROOT / "internal/api/sso_outbound.go").read_text(encoding="utf-8")
        self.assertIn('const ssoTrustedOriginsEnv = "PULSE_SSO_TRUSTED_ORIGINS"', sso_outbound)
        self.assertIn("Ignoring SSO trusted origins in hosted mode", sso_outbound)

    def test_msp_per_client_alert_routing_documents_webhook_metadata_floor(self):
        doc_path = ROOT / "docs/MSP.md"
        mirror_path = ROOT / "frontend-modern/public/docs/MSP.md"
        self.assertEqual(doc_path.read_bytes(), mirror_path.read_bytes())

        text = " ".join(doc_path.read_text(encoding="utf-8").split())
        for phrase in (
            "Even when a private range is allowlisted, cloud metadata and platform credential endpoints",
            "remain refused ahead of the allowlist at both URL validation and dial time",
            "IPv4-mapped and NAT64/6to4/Teredo transition forms and resolved DNS answers",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

        webhook_ssrf = (ROOT / "internal/notifications/webhook_ssrf.go").read_text(encoding="utf-8")
        self.assertIn("if isCloudMetadataWebhookHost(host)", webhook_ssrf)
        self.assertIn("if pkgsecurityutil.IsCloudMetadataIP(ip)", webhook_ssrf)
        webhook_delivery = (ROOT / "internal/notifications/webhook_delivery.go").read_text(encoding="utf-8")
        self.assertIn("if pkgsecurityutil.IsCloudMetadataHostname(host)", webhook_delivery)
        self.assertIn("if pkgsecurityutil.IsCloudMetadataIP(ip)", webhook_delivery)

    def test_msp_multi_tenant_and_pro_help_track_backup_import_watchdog_outbound_policy(self):
        import_limits = (
            ROOT / "internal/api/configapi/config_import_tenant_limits.go"
        ).read_text(encoding="utf-8")
        self.assertIn('checkTenantImportDestination(ctx, "External watchdog", archive.DeadMan.PingURL)', import_limits)
        self.assertIn('"Backup not imported. "', import_limits)

        for name in ("MSP.md", "MULTI_TENANT.md", "PULSE_PRO.md"):
            doc_path = ROOT / "docs" / name
            mirror_path = ROOT / "frontend-modern/public/docs" / name
            with self.subTest(doc=name):
                self.assertEqual(doc_path.read_bytes(), mirror_path.read_bytes())
                text = " ".join(doc_path.read_text(encoding="utf-8").split())
                for phrase in (
                    "POST /api/config/import",
                    "deadMan.pingUrl",
                    "Backup not imported.",
                    "403",
                ):
                    self.assertIn(phrase, text)


if __name__ == "__main__":
    unittest.main()
