#!/usr/bin/env python3
"""Verify Alerting, Multi-Tenant, and RBAC Help match live route auth contracts.

Anchors shipped Help documentation to router_routes_monitoring.go,
router_routes_registration.go, router_routes_licensing.go, notifications.go,
org_handlers.go, authorization.go, security_setup_fix.go, and pkg/auth.
"""

from __future__ import annotations

from pathlib import Path
import re
import unittest


ROOT = Path(__file__).resolve().parents[2]
ALERTING_DOC = ROOT / "docs/ALERTING.md"
ALERTING_SHIPPED = ROOT / "frontend-modern/public/docs/ALERTING.md"
MULTI_TENANT_DOC = ROOT / "docs/MULTI_TENANT.md"
MULTI_TENANT_SHIPPED = ROOT / "frontend-modern/public/docs/MULTI_TENANT.md"
RBAC_DOC = ROOT / "docs/RBAC.md"
RBAC_SHIPPED = ROOT / "frontend-modern/public/docs/RBAC.md"


def normalized(path: Path) -> str:
    return " ".join(path.read_text(encoding="utf-8").split())


class AlertingAndOrgAuthDocsTest(unittest.TestCase):
    def test_shipped_mirrors_match_source_docs(self):
        for doc, shipped in (
            (ALERTING_DOC, ALERTING_SHIPPED),
            (MULTI_TENANT_DOC, MULTI_TENANT_SHIPPED),
            (RBAC_DOC, RBAC_SHIPPED),
        ):
            self.assertEqual(doc.read_bytes(), shipped.read_bytes(), f"mirror drift for {doc.name}")

    def test_alerting_policy_and_notification_auth_boundaries_match_router(self):
        doc = normalized(ALERTING_DOC)
        monitoring_router = (ROOT / "internal/api/router_routes_monitoring.go").read_text(encoding="utf-8")
        notifications_go = (ROOT / "internal/api/alerting/notifications.go").read_text(encoding="utf-8")
        security_go = (ROOT / "internal/api/security_setup_fix.go").read_text(encoding="utf-8")

        # Alert policy mutations use requireAlertPolicyManager; viewers keep triage actions.
        self.assertIn("requireAlertPolicyManager", monitoring_router)
        self.assertIn('case "config", "deadman/config", "intent-policies":', monitoring_router)
        self.assertIn('case "activate":', monitoring_router)
        self.assertIn('case "history":', monitoring_router)
        self.assertIn("auth.ActionWrite, auth.ResourceAlerts", monitoring_router)
        for token in (
            "PUT /api/alerts/config",
            "PUT /api/alerts/deadman/config",
            "PUT /api/alerts/intent-policies",
            "POST /api/alerts/activate",
            "DELETE /api/alerts/history",
            "built-in `operator` role",
            "`monitoring:write`",
            "per-alert triage actions (acknowledge, snooze, clear, and incident notes)",
        ):
            self.assertIn(token, doc)

        # Notification destinations use RequireOrgManager (refusing non-default org-bound tokens),
        # Apprise CLI targets require instance-admin authority, and queue/DLQ/terminal-failure
        # actions use RequireAdmin.
        self.assertIn('HandleFunc("/api/notifications/", RequireOrgManager(', monitoring_router)
        self.assertIn("refuseOrgBoundToken", security_go)
        self.assertIn("SetAppriseCLIAuthority", monitoring_router)
        self.assertIn("Apprise command-line delivery needs an instance administrator.", notifications_go)
        self.assertIn('HandleFunc("/api/notifications/terminal-failures/retry", RequireAdmin(', monitoring_router)
        self.assertIn('HandleFunc("/api/notifications/terminal-failures/dismiss", RequireAdmin(', monitoring_router)
        self.assertIn('HandleFunc("/api/notifications/dlq", RequireAdmin(', monitoring_router)
        self.assertIn('HandleFunc("/api/notifications/queue/stats", RequireAdmin(', monitoring_router)

        for token in (
            "Managing notification destinations and rehearsals (`/api/notifications/*`)",
            "API tokens bound to a non-default organization are refused with HTTP `403`",
            "instance-wide API tokens cannot access non-default organizations via `X-Pulse-Org-ID`",
            "Saving or testing new Apprise CLI targets also requires an instance administrator",
            "configure Apprise through an HTTP API server instead",
            "`/api/notifications/terminal-failures/*`",
            "`/api/notifications/dlq*`",
            "`/api/notifications/queue/stats`",
            "require an instance administrator",
        ):
            self.assertIn(token, doc)

    def test_multi_tenant_agent_scopes_org_session_routes_and_notification_limits(self):
        doc_raw = MULTI_TENANT_DOC.read_text(encoding="utf-8")
        doc = normalized(MULTI_TENANT_DOC)
        reg_router = (ROOT / "internal/api/router_routes_registration.go").read_text(encoding="utf-8")
        org_handlers = (ROOT / "internal/api/org_handlers.go").read_text(encoding="utf-8")
        authz_go = (ROOT / "internal/api/authorization.go").read_text(encoding="utf-8")
        api_tokens_go = (ROOT / "internal/config/api_tokens.go").read_text(encoding="utf-8")
        security_go = (ROOT / "internal/api/security_setup_fix.go").read_text(encoding="utf-8")

        # Agent report scopes must match registration routes: agent:report, docker:report, kubernetes:report.
        self.assertIn('HandleFunc("/api/agents/agent/report", RequireOrgAdmin(r.config, RequireScope(config.ScopeAgentReport,', reg_router)
        self.assertIn('HandleFunc("/api/agents/docker/report", RequireOrgAdmin(r.config, RequireScope(config.ScopeDockerReport,', reg_router)
        self.assertIn('HandleFunc("/api/agents/kubernetes/report", RequireOrgAdmin(r.config, RequireScope(config.ScopeKubernetesReport,', reg_router)
        for token in (
            "`agent:report` for unified/host/Proxmox agents (`/api/agents/agent/report`)",
            "`docker:report` for Docker agents (`/api/agents/docker/report`)",
            "`kubernetes:report` for Kubernetes agents (`/api/agents/kubernetes/report`)",
        ):
            self.assertIn(token, doc)
        self.assertNotIn("Create an org-bound API token** with the `agent:report` scope", doc)

        # Member removal blocks user-owned org-bound tokens while machine/agent credentials stay.
        self.assertIn("apiTokenActsForOwner(token)", authz_go)
        self.assertIn("immediately blocks user-owned API tokens bound to that organization", doc)

        # Apprise CLI live saves/tests and /api/notifications/* token limits:
        # CanAccessOrg denies unbound/default-bound tokens on non-default orgs,
        # while RequireOrgManager refuses org-bound tokens via tokenActsForInstance.
        self.assertIn("if r.OrgID == \"\" && len(r.OrgIDs) == 0 {", api_tokens_go)
        self.assertIn("func tokenActsForInstance(record *config.APITokenRecord) bool", security_go)
        self.assertIn("Saving or testing new Apprise command-line targets in **Alerts → Notifications** also requires an instance administrator", doc)
        self.assertIn("Notification destination endpoints (`/api/notifications/*`) refuse API tokens bound to a non-default organization with HTTP `403`", doc)
        self.assertIn("instance-wide (unbound or `default`-bound) API tokens are denied access to non-default organizations (`403 access_denied`)", doc)
        self.assertIn("manage non-default organizations' webhooks, email, and Apprise in a signed-in organization owner or admin session", doc)
        self.assertIn("By contrast, `/api/alerts/*` accepts organization-bound `monitoring:read` and `monitoring:write` tokens", doc)
        self.assertNotIn("instance-wide `settings:write` token sending `X-Pulse-Org-ID`", doc)

        # POST /api/orgs and DELETE /api/orgs/{id} enforce session_required and must be marked (session only).
        for func_name in ("HandleCreateOrg", "HandleDeleteOrg"):
            match = re.search(rf"func \(h \*OrgHandlers\) {func_name}\(.*?\n(?=func \(h \*OrgHandlers\)|\Z)", org_handlers, re.S)
            self.assertIsNotNone(match, f"missing {func_name} in org_handlers.go")
            self.assertIn('"session_required"', match.group(0))
        self.assertIn("| `POST` | `/api/orgs` | Create a new organization (session only) |", doc_raw)
        self.assertIn("| `DELETE` | `/api/orgs/{id}` | Delete organization (session only) |", doc_raw)

        # AI handlers fail closed for non-default organizations when multi-tenant managers are nil.
        ai_handler = (ROOT / "internal/api/ai_handler.go").read_text(encoding="utf-8")
        ai_handlers = (ROOT / "internal/api/ai_handlers.go").read_text(encoding="utf-8")
        self.assertIn("never fall back to default-org read state for non-default orgs", ai_handler)
        self.assertIn("never fall back to default config for non-default orgs", ai_handler)
        self.assertIn("never fall back to default persistence for non-default orgs", ai_handler)
        self.assertIn("never fall back to a default-org or other-org AI service for a", ai_handlers)
        self.assertIn("AI settings and AI request handlers (`AISettingsHandler` and `AIHandler`) also fail closed for non-default organizations", doc)
        self.assertIn("Pulse never falls back to the `default` organization's read state, unified resource provider, configuration, persistence, or AI service", doc)

    def test_rbac_actions_resources_and_instance_wide_token_contract(self):
        doc = normalized(RBAC_DOC)
        perms_go = (ROOT / "pkg/auth/permissions.go").read_text(encoding="utf-8")
        lic_router = (ROOT / "internal/api/router_routes_licensing.go").read_text(encoding="utf-8")
        rbac_mgr = (ROOT / "pkg/auth/rbac_manager.go").read_text(encoding="utf-8")

        for const in (
            'ActionPlan    = "plan"',
            'ActionApprove = "approve"',
            'ActionExecute = "execute"',
            'ResourceActions   = "actions"',
            'ResourceDiscovery = "discovery"',
            'ResourceAlerts    = "alerts"',
        ):
            self.assertIn(const, perms_go)
        self.assertIn('{Action: "write", Resource: "alerts"}', rbac_mgr)
        self.assertIn("ensureAdminSession already refuses organization-bound tokens.", lic_router)

        for token in (
            "also recognize `plan`, `approve`, and `execute`",
            "`alerts`, `ai`, `actions`, and `discovery`",
            "including `write` on `alerts` for alert policy changes",
            "`/api/admin/roles*`, `/api/admin/users*`, `/api/admin/rbac/integrity`, and `/api/admin/rbac/reset-admin`",
            "instance-wide (unbound or `default`-bound) full-access (`*`) token",
            "API tokens bound to a non-default organization are refused with HTTP `403`, even with `*` scope",
            "PUT /api/runtime/branding",
            "settingsCapabilities.discoveryRead",
            "settingsCapabilities.actionApprove",
        ):
            self.assertIn(token, doc)

    def test_multi_tenant_proxy_outbound_branding_and_hosted_capabilities_match_source(self):
        doc = normalized(MULTI_TENANT_DOC)
        for token in (
            "bound to an outbound proxy agent (`proxyAgentId`)",
            "/api/agent/proxmox-proxy/ws",
            "explicit cluster endpoint IP overrides are still checked",
            "Org-scoped General Settings, branding, and hosted Portal navigation:",
            "settingsCapabilities.systemSettingsRead",
            "GET /api/runtime/branding",
            "PUT /api/runtime/branding",
            "settingsCapabilities.discoveryRead",
            "settingsCapabilities.actionApprove",
            "cloud_portal_url",
            "**Portal** link back to the hosted Pulse Account portal",
        ):
            with self.subTest(token=token):
                self.assertIn(token, doc)

        node_handlers = (ROOT / "internal/api/configapi/config_node_handlers.go").read_text(encoding="utf-8")
        self.assertIn("if !useAgentProxy && refuseTenantOutboundDestination(w, r, normalizedHost)", node_handlers)
        self.assertIn('if updated.ProxyAgentID == "" && refuseTenantOutboundDestination(w, r, host)', node_handlers)

        caps_go = (ROOT / "internal/api/security_status_capabilities.go").read_text(encoding="utf-8")
        self.assertIn('DiscoveryRead bool `json:"discoveryRead"`', caps_go)
        self.assertRegex(caps_go, r'ActionApprove\s+bool\s+`json:"actionApprove"`')

        entitlement_payload = (ROOT / "pkg/licensing/entitlement_payload.go").read_text(encoding="utf-8")
        self.assertIn('CloudPortalURL string `json:"cloud_portal_url,omitempty"`', entitlement_payload)

        general_panel = (ROOT / "frontend-modern/src/components/Settings/GeneralSettingsPanel.tsx").read_text(encoding="utf-8")
        self.assertIn("<Show when={sessionCanReadSystemSettings()}>", general_panel)
        settings_state = (ROOT / "frontend-modern/src/components/Settings/useSystemSettingsState.ts").read_text(encoding="utf-8")
        self.assertIn("SettingsAPI.updateRuntimeBranding(brandingPayload)", settings_state)

    def test_alerting_help_documents_local_smtp_and_webhook_rate_limit_deferral(self):
        alerting_doc = ROOT / "docs/ALERTING.md"
        alerting_mirror = ROOT / "frontend-modern/public/docs/ALERTING.md"
        self.assertEqual(alerting_doc.read_bytes(), alerting_mirror.read_bytes())

        doc = normalized(alerting_doc)
        for token in (
            "local SMTP send rate limit defaulting to **60 emails per minute** when unset",
            "stops immediately in the transport layer with `rate_limited` and hands the queue the one-minute window reset (rounded up to a whole second) as the retry delay",
            "published releases through v6.10.0 do not yet include this window-reset deferral",
            "**Rate limited:** either the destination provider asked Pulse to slow down, or the delivery hit Pulse's own local per-minute send cap (**60 emails per minute** by default for SMTP, or **10 requests per minute** per webhook URL)",
            "Queued SMTP bursts past the local cap defer to the one-minute window reset (rounded up to a whole second), and webhooks retry through the queue.",
        ):
            with self.subTest(token=token):
                self.assertIn(token, doc)

        email_go = (ROOT / "internal/notifications/email_enhanced.go").read_text(encoding="utf-8")
        self.assertIn("NotificationFailureRateLimited", email_go)
        self.assertIn('local rate limit exceeded: %d emails per minute', email_go)
        self.assertIn("reset := e.rateLimit.lastSent.Add(time.Minute)", email_go)
        self.assertIn("wait := reset.Truncate(time.Second).Add(time.Second).Sub(now)", email_go)

        notif_go = (ROOT / "internal/notifications/notifications.go").read_text(encoding="utf-8")
        self.assertIn("WebhookRateLimitMax    = 10", notif_go)

    def test_alerting_and_rbac_help_document_ui_session_scope_gating(self):
        alerting_doc = normalized(ALERTING_DOC)
        rbac_doc = normalized(RBAC_DOC)

        for token in (
            "Read-only or demo sessions still see truthful delivery-health, paused, and no-destinations status banners on **Alerts → Overview**",
            "skip the delivery-health check instead of showing a false **Notification delivery status is unavailable** warning",
            "the **Notifications** tab require a writable session with `settings:read` and, for browser sessions, instance-administrator or organization owner/admin authority (`RequireOrgManager`)",
            "The **Thresholds** and **Schedule** tabs, **Turn on delivery**, the **Send notifications** switch, and clearing **Alerts → History** follow alert-policy write authority (`settingsCapabilities.alertPolicyWrite` on `/api/security/status`)",
            "Non-admin RBAC alert operators save threshold and schedule changes through `PUT /api/alerts/config` without reading or writing `/api/notifications/*`",
            "**Retry retained deliveries** and **Dismiss retained failures** require a writable instance-administrator session (or instance-wide API token) with `settings:write`",
            "Read-only or demo sessions and API-token sessions without `monitoring:write` keep read access and direct one-click **Timeline** inspection on active alerts",
            "Maintenance Verification write actions) stay hidden unless the session is writable and carries `monitoring:write`",
            "Alert-configuration links from active alert cards also require `settings:read`",
            "the popover shows an inline error with **Retry**",
        ):
            with self.subTest(doc="ALERTING.md", token=token):
                self.assertIn(token, alerting_doc)

        for token in (
            "Across Alerts, Maintenance, Machines, Docker, Actions, Patrol, and resource Manage tabs, the UI mirrors these session and token boundaries",
            "Per-alert triage and verification writes (acknowledge, snooze, clear, incident notes, per-resource monitoring-policy changes, and Maintenance Verification writes) require a writable session with `monitoring:write`",
            "Alert-policy mutations (**Thresholds** and **Schedule** tabs, **Send notifications**, **Turn on delivery**, and clearing **Alerts → History**) follow `settingsCapabilities.alertPolicyWrite` (`requireAlertPolicyManager` + `monitoring:write`)",
            "The **Notifications** tab and delivery-activity links require `settings:read` and, for browser sessions, instance-administrator or organization owner/admin authority (`RequireOrgManager`), so non-admin RBAC alert operators save threshold and schedule edits without accessing `/api/notifications/*`",
            "Notification queue retry/dismiss controls require an instance-administrator session or instance-wide API token with `settings:write`",
            "Removing a machine in **Machines** requires a writable org-admin session or an API token with `settings:write` (`RequireOrgAdmin` + `settings:write`)",
            "Docker host update checks and **Docker live logs** require a writable org-admin session or an API token with `docker:manage` (`RequireOrgAdmin` + `docker:manage`)",
            "Docker **port check** suggestions require a writable org-admin session (with availability settings access) or an API token with both `settings:read` and `settings:write`, and skip background suggestion polls when unavailable",
        ):
            with self.subTest(doc="RBAC.md", token=token):
                self.assertIn(token, rbac_doc)

        caps_go = (ROOT / "internal/api/security_status_capabilities.go").read_text(encoding="utf-8")
        self.assertRegex(caps_go, r'AlertPolicyWrite\s+bool\s+`json:"alertPolicyWrite"`')

        session_caps = (ROOT / "frontend-modern/src/stores/sessionCapabilities.ts").read_text(encoding="utf-8")
        self.assertIn("export function sessionCanWriteMonitoringMetadata()", session_caps)
        self.assertIn("export function sessionCanReadSettings()", session_caps)
        self.assertIn("export function sessionCanWriteSettings()", session_caps)

        settings_caps = (ROOT / "frontend-modern/src/stores/sessionSettingsCapabilities.ts").read_text(encoding="utf-8")
        self.assertIn("export function sessionCanWriteOrgSettings()", settings_caps)
        self.assertIn("export function sessionCanManageDocker()", settings_caps)
        self.assertIn("export function sessionCanManageDockerPortChecks()", settings_caps)
        self.assertIn("export function sessionCanWriteAlertPolicy()", settings_caps)
        self.assertIn("export function sessionCanAccessAlertPolicyConfiguration()", settings_caps)
        self.assertIn("export function sessionCanAccessAlertDestinations()", settings_caps)
        self.assertIn("export function sessionCanAccessAlertConfiguration()", settings_caps)
        self.assertIn("export function sessionCanReadNotificationHealth()", settings_caps)
        self.assertIn("export function sessionCanManageNotificationQueue()", settings_caps)

        health_card = (ROOT / "frontend-modern/src/features/alerts/AlertDeliveryHealthCard.tsx").read_text(encoding="utf-8")
        self.assertIn("const canReviewDeliveryActivity = () =>", health_card)
        self.assertIn("!presentationPolicyIsReadOnly() && sessionCanAccessAlertDestinations();", health_card)
        self.assertIn("const canManageQueue = () =>\n    !presentationPolicyIsReadOnly() && sessionCanManageNotificationQueue();", health_card)

        paused_card = normalized(ROOT / "frontend-modern/src/features/alerts/AlertDeliveryPausedCard.tsx")
        self.assertIn("const canOpenSetup = () => !presentationPolicyIsReadOnly() && sessionCanAccessAlertDestinations();", paused_card)
        self.assertIn("sessionCanWriteAlertPolicy()", paused_card)

        history_admin = (ROOT / "frontend-modern/src/features/alerts/AlertHistoryAdministrationCard.tsx").read_text(encoding="utf-8")
        self.assertIn("sessionCanWriteAlertPolicy()", history_admin)

        overview_tab = (ROOT / "frontend-modern/src/features/alerts/OverviewTab.tsx").read_text(encoding="utf-8")
        self.assertIn("const canReadDeliveryHealth = () => sessionCanReadNotificationHealth();", overview_tab)

        machines_table = (ROOT / "frontend-modern/src/features/standalone/AgentsMachinesTable.tsx").read_text(encoding="utf-8")
        self.assertIn("const canManageMachines = () => !presentationPolicyIsReadOnly() && sessionCanWriteOrgSettings();", machines_table)

        docker_logs = (ROOT / "frontend-modern/src/features/docker/DockerLiveLogs.tsx").read_text(encoding="utf-8")
        self.assertIn("const canManageDocker = () => !presentationPolicyIsReadOnly() && sessionCanManageDocker();", docker_logs)

        port_checks = (ROOT / "frontend-modern/src/features/docker/DockerPortChecksNotice.tsx").read_text(encoding="utf-8")
        self.assertIn("sessionCanManageDockerPortChecks()", port_checks)

    def test_actions_docker_and_rbac_help_document_action_and_readonly_gating(self):
        ai_autonomy_doc = ROOT / "docs/AI_AUTONOMY.md"
        ai_autonomy_mirror = ROOT / "frontend-modern/public/docs/AI_AUTONOMY.md"
        docker_doc = ROOT / "docs/DOCKER.md"
        docker_mirror = ROOT / "frontend-modern/public/docs/DOCKER.md"
        rbac_mirror = ROOT / "frontend-modern/public/docs/RBAC.md"
        self.assertEqual(ai_autonomy_doc.read_bytes(), ai_autonomy_mirror.read_bytes())
        self.assertEqual(docker_doc.read_bytes(), docker_mirror.read_bytes())
        self.assertEqual(RBAC_DOC.read_bytes(), rbac_mirror.read_bytes())

        ai_text = normalized(ai_autonomy_doc)
        docker_text = normalized(docker_doc)
        rbac_text = normalized(RBAC_DOC)

        for token in (
            "Viewing or reviewing governed actions in **Actions** requires administrator privileges or a role or API token granted action-approval access (`settingsCapabilities.actionApprove`)",
            "hide the **Refresh** button and **Open**/**History** tabs, and see **Action review requires approval access**",
            "Checking Patrol's Watch-only status (`/api/ai/patrol/autonomy`) on **Actions** also requires instance-administrator `settings:write` authority",
        ):
            with self.subTest(doc="AI_AUTONOMY.md", token=token):
                self.assertIn(token, ai_text)

        for token in (
            "In read-only or demo sessions, per-container **Update** buttons are also hidden while update status badges remain visible.",
            'Reading **Service deployments** history requires administrator privileges or action-approval access. Sessions without it skip deployment-history requests and see `"Service deployment history requires administrator privileges or action approval access."`.',
            'In read-only or demo sessions, container start, stop, and restart controls are hidden in the resource detail drawer and replaced with `—` (`"Container actions are disabled in read-only mode"`) in the Docker table.',
        ):
            with self.subTest(doc="DOCKER.md", token=token):
                self.assertIn(token, docker_text)

        for token in (
            "Viewing **Alerts → Actions** (`/actions`) and **Docker → Applications → Service deployments** history requires administrator privileges or a role or token with action-approval access (`settingsCapabilities.actionApprove`)",
            "Checking Patrol's Watch-only status on **Actions** also requires instance-administrator `settings:write` authority.",
            "In read-only or demo sessions, per-container **Update** buttons are hidden (keeping update status badges visible), and container start/stop/restart controls are hidden in the resource detail drawer and shown as `—` in the Docker table.",
        ):
            with self.subTest(doc="RBAC.md", token=token):
                self.assertIn(token, rbac_text)

        actions_page = (ROOT / "frontend-modern/src/pages/Actions.tsx").read_text(encoding="utf-8")
        self.assertIn("const canReviewActions = createMemo(() => sessionCanApproveActions());", actions_page)
        self.assertIn("const canReadPatrolAutonomy = createMemo(() => canReviewActions() && sessionCanDiscoverNodes());", actions_page)
        self.assertIn("Action review requires approval access", actions_page)

        compose_deployments = (ROOT / "frontend-modern/src/features/docker/DockerComposeDeployments.tsx").read_text(encoding="utf-8")
        self.assertIn("const canReadDeployments = createMemo(() => sessionCanApproveActions());", compose_deployments)
        self.assertIn("Service deployment history requires administrator privileges or action approval access.", compose_deployments)

        update_badge = (ROOT / "frontend-modern/src/components/shared/ContainerUpdateBadge.tsx").read_text(encoding="utf-8")
        self.assertIn("state.isReadOnly()", update_badge)
        update_state = (ROOT / "frontend-modern/src/components/shared/useContainerUpdateButtonState.ts").read_text(encoding="utf-8")
        self.assertIn("const isReadOnly = () => presentationPolicyIsReadOnly();", update_state)
        self.assertIn("const shouldHideButton = () => shouldHideDockerUpdateActions() || isReadOnly();", update_state)

        lifecycle_controls = (ROOT / "frontend-modern/src/features/docker/DockerContainerLifecycleControls.tsx").read_text(encoding="utf-8")
        self.assertIn("const isReadOnly = () => presentationPolicyIsReadOnly();", lifecycle_controls)
        self.assertIn('title="Container actions are disabled in read-only mode"', lifecycle_controls)

    def test_alert_destinations_update_banner_and_appearance_write_scope_docs(self):
        auto_update_doc = ROOT / "docs/AUTO_UPDATE.md"
        auto_update_mirror = ROOT / "frontend-modern/public/docs/AUTO_UPDATE.md"
        alerting_mirror = ROOT / "frontend-modern/public/docs/ALERTING.md"
        rbac_mirror = ROOT / "frontend-modern/public/docs/RBAC.md"

        self.assertEqual(ALERTING_DOC.read_bytes(), alerting_mirror.read_bytes())
        self.assertEqual(auto_update_doc.read_bytes(), auto_update_mirror.read_bytes())
        self.assertEqual(RBAC_DOC.read_bytes(), rbac_mirror.read_bytes())

        alerting_text = normalized(ALERTING_DOC)
        auto_update_text = normalized(auto_update_doc)
        rbac_text = normalized(RBAC_DOC)

        for token in (
            "Changing webhooks, email, or Apprise destinations and running tests or rehearsals require `settings:write` (with `RequireOrgManager`).",
            "Changing the **External watchdog** requires alert-policy write (`monitoring:write`), and changing **Mobile push** requires an instance-administrator session with `settings:write`.",
            "When a session can open the tab but lacks one or both write scopes, Pulse shows an inline notice naming the required scope and disables only the affected mutation controls.",
        ):
            with self.subTest(doc="ALERTING.md", token=token):
                self.assertIn(token, alerting_text)

        for token in (
            "The global update banner and `GET /api/updates/plan` checks are shown only to sessions that can read instance system settings (instance administrators or scoped API tokens with `settings:read` on self-hosted installs)",
            "In-app **Apply Update** / **Apply Update Automatically** controls require a writable instance-administrator session (or API token) with `settings:write`.",
            "Read-only sessions and sessions without `settings:write` still see the available version and readiness checks in the expanded banner",
        ):
            with self.subTest(doc="AUTO_UPDATE.md", token=token):
                self.assertIn(token, auto_update_text)

        for token in (
            "Inside **Notifications**, editing webhooks, email, or Apprise destinations and running tests or rehearsals require `settings:write` (`RequireOrgManager` + `settings:write`), editing **External watchdog** requires alert-policy write (`monitoring:write`), and editing **Mobile push** requires a writable instance-administrator session with `settings:write`.",
            "**Server updates & appearance:** The global server update banner is shown only on self-hosted sessions that can read instance system settings (`systemSettingsRead`), so non-admin users, organization-only managers, and hosted Pulse Cloud sessions do not inherit a cached update banner from `localStorage`.",
            "Theme and full-width layout toggles persist to `/api/system/settings/update` only for writable instance-administrator sessions with `settings:write`.",
            "Non-admin, read-only, and scoped sessions without `settings:write` still toggle theme and full-width layout locally in `localStorage` without triggering `403` errors.",
        ):
            with self.subTest(doc="RBAC.md", token=token):
                self.assertIn(token, rbac_text)

        dest_tab = (ROOT / "frontend-modern/src/features/alerts/tabs/DestinationsTabContent.tsx").read_text(encoding="utf-8")
        self.assertIn("const canWriteDestinations = () =>", dest_tab)
        self.assertIn("const canWriteDeadMan = () => !presentationPolicyIsReadOnly() && sessionCanWriteAlertPolicy();", dest_tab)
        self.assertIn("const canWritePush = () =>", dest_tab)
        self.assertIn('data-testid="alerts-destinations-readonly-notice"', dest_tab)

        update_banner = (ROOT / "frontend-modern/src/components/UpdateBanner.tsx").read_text(encoding="utf-8")
        self.assertIn("sessionCanApplySystemUpdates", update_banner)
        self.assertIn("sessionCanReadSystemSettings", update_banner)
        self.assertIn('data-testid="update-banner-apply-restricted"', update_banner)

        settings_caps = (ROOT / "frontend-modern/src/stores/sessionSettingsCapabilities.ts").read_text(encoding="utf-8")
        self.assertIn("export function sessionCanApplySystemUpdates(): boolean", settings_caps)

        runtime_state = (ROOT / "frontend-modern/src/useAppRuntimeState.ts").read_text(encoding="utf-8")
        self.assertIn("sessionCanReadSystemSettings()", runtime_state)
        layout_ts = (ROOT / "frontend-modern/src/utils/layout.ts").read_text(encoding="utf-8")
        self.assertIn("sessionCanReadSystemSettings()", layout_ts)

    def test_alert_thresholds_and_schedule_readonly_gating_docs(self):
        alerting_mirror = ROOT / "frontend-modern/public/docs/ALERTING.md"
        rbac_mirror = ROOT / "frontend-modern/public/docs/RBAC.md"
        self.assertEqual(ALERTING_DOC.read_bytes(), alerting_mirror.read_bytes())
        self.assertEqual(RBAC_DOC.read_bytes(), rbac_mirror.read_bytes())

        alerting_text = normalized(ALERTING_DOC)
        rbac_text = normalized(RBAC_DOC)

        for token in (
            "When a session can open **Alerts → Thresholds** or **Alerts → Schedule** without alert-policy write capability, Pulse shows an inline notice that distinguishes a read-only session from one missing `monitoring:write`.",
            "Saved thresholds, **Alert Delay (s)** disclosure panels, overrides, notes, and schedule settings stay readable while inputs, tag filters, **Reset defaults**, bulk-edit controls, row Edit/Timer/Revert actions, pair-validation quick-fix buttons, and schedule controls are disabled or hidden.",
        ):
            with self.subTest(doc="ALERTING.md", token=token):
                self.assertIn(token, alerting_text)

        self.assertIn(
            "Sessions that can view **Thresholds** or **Schedule** without alert-policy write capability see an inline notice distinguishing a read-only session from missing `monitoring:write` while keeping saved thresholds, **Alert Delay (s)** disclosures, overrides, notes, and schedules readable with mutation controls disabled or hidden.",
            rbac_text,
        )

        surface = (ROOT / "frontend-modern/src/features/alerts/AlertsConfigurationSurface.tsx").read_text(encoding="utf-8")
        self.assertIn('data-testid="alerts-policy-readonly-notice"', surface)
        self.assertIn("presentationPolicyIsReadOnly()", surface)
        self.assertIn("This read-only session can view alert thresholds and schedule settings, but cannot save changes.", surface)

        thresholds_tab = (ROOT / "frontend-modern/src/features/alerts/tabs/ThresholdsTab.tsx").read_text(encoding="utf-8")
        self.assertIn("const canWritePolicy = () => props.canWritePolicy?.() !== false;", thresholds_tab)
        self.assertIn("disabled={!canWritePolicy()}", thresholds_tab)

        schedule_tab = (ROOT / "frontend-modern/src/features/alerts/tabs/ScheduleTabContent.tsx").read_text(encoding="utf-8")
        self.assertIn("disabled={!canWritePolicy()}", schedule_tab)

    def test_apprise_http_base_url_and_withheld_diagnostics_docs_match_runtime(self):
        alerting_mirror = ROOT / "frontend-modern/public/docs/ALERTING.md"
        self.assertEqual(ALERTING_DOC.read_bytes(), alerting_mirror.read_bytes())

        apprise_delivery = (ROOT / "internal/notifications/apprise_delivery.go").read_text(encoding="utf-8")
        apprise_diag = (ROOT / "internal/notifications/apprise_diagnostics.go").read_text(encoding="utf-8")

        for code_token in (
            'notifyEndpoint := "/notify"',
            'notifyEndpoint = "/notify/" + url.PathEscape(cfg.ConfigKey)',
            'req.Header.Set("X-API-KEY", cfg.APIKey)',
            'return "failure"',
            'notifyType = "warning"',
            'notifyType := "info"',
        ):
            self.assertIn(code_token, apprise_delivery)

        for diag_token in (
            'return "[Apprise endpoint]"',
            'reason = "executable file not found in PATH"',
            'reason = fmt.Sprintf("exit status %d (output withheld)", exitErr.ExitCode())',
            '"URL userinfo is not allowed"',
            '"base URL must not include query or fragment"',
            '"base URL path must be host-local"',
        ):
            self.assertIn(diag_token, apprise_diag)

        doc = normalized(ALERTING_DOC)
        for token in (
            "In Apprise HTTP mode, enter the Apprise server's base URL (for example `https://apprise.example.com`) rather than `/notify`.",
            "Pulse appends `/notify` automatically, or `/notify/{configKey}` when **Config key** is set, and sends the **API key** in the configured header (`X-API-KEY` by default).",
            "`URL userinfo is not allowed`",
            "`base URL must not include query or fragment`",
            "`base URL path must be host-local`",
            "`failure` for critical, `warning` for warning, and `info` for info or resolved alerts",
            "Pulse replaces the server URL with `[Apprise endpoint]` in delivery diagnostics and withholds raw CLI stdout/stderr and HTTP response bodies.",
            "`executable file not found in PATH`",
            "`exit status N (output withheld)`",
            "check your Apprise HTTP server's own logs or test the target URL privately with `apprise` on the Pulse host.",
        ):
            with self.subTest(token=token):
                self.assertIn(token, doc)

    def test_apprise_inline_validation_and_quick_fix_docs_match_ui(self):
        alerting_mirror = ROOT / "frontend-modern/public/docs/ALERTING.md"
        self.assertEqual(ALERTING_DOC.read_bytes(), alerting_mirror.read_bytes())

        presentation = (
            ROOT / "frontend-modern/src/utils/alertDestinationsPresentation.ts"
        ).read_text(encoding="utf-8")

        for ui_token in (
            "actionLabel: 'Add https://'",
            "actionLabel: 'Remove query & fragment'",
            "actionLabel: 'Remove query'",
            "actionLabel: 'Remove fragment'",
            "actionLabel: 'Use base URL'",
            "Pulse appends /notify/<config key> automatically. Use only the base Apprise server URL here and set Config key below.",
            "Using https:// with an IP address will fail TLS verification unless the server certificate includes that IP or self-signed certificates are allowed below.",
            "Changing the Apprise server URL or allowing self-signed certificates requires entering the API key again.",
        ):
            with self.subTest(ui_token=ui_token):
                self.assertIn(ui_token, presentation)

        doc = normalized(ALERTING_DOC)
        for token in (
            "In **Alerts → Notifications**, Pulse checks Apprise settings inline before saving or sending a test.",
            "When Apprise is enabled, saving is blocked if CLI **Delivery targets** or the HTTP **Server URL** are blank, or if changing the **Server URL** origin or turning on **Allow self-signed certificates** leaves a saved **API key** blank.",
            "**Add https://**",
            "**Remove query**, **Remove fragment**, or **Remove query & fragment**",
            "**Use base URL**",
            "`/notify/<config key>` path should be split into **Config key**",
            "`https://` numeric IP address is used with **Allow self-signed certificates** off.",
        ):
            with self.subTest(token=token):
                self.assertIn(token, doc)

    def test_email_inline_validation_and_quick_fix_docs_match_ui(self):
        alerting_mirror = ROOT / "frontend-modern/public/docs/ALERTING.md"
        self.assertEqual(ALERTING_DOC.read_bytes(), alerting_mirror.read_bytes())

        presentation = (
            ROOT / "frontend-modern/src/utils/alertEmailPresentation.ts"
        ).read_text(encoding="utf-8")

        for ui_token in (
            "ALERT_EMAIL_FROM_REQUIRED_ERROR =",
            "ALERT_EMAIL_FROM_INVALID_ERROR =",
            "ALERT_EMAIL_FROM_MULTIPLE_ERROR =",
            "ALERT_EMAIL_SMTP_PORT_RANGE_ERROR =",
            "ALERT_EMAIL_RECIPIENTS_SPLIT_ACTION_LABEL = 'Split onto separate lines'",
            "ALERT_EMAIL_PASSWORD_REENTRY_ERROR =",
            "actionLabel: 'Switch to STARTTLS'",
            "actionLabel: 'Enable STARTTLS'",
            "actionLabel: 'Set security to TLS/SSL'",
            "actionLabel: 'Switch to None'",
            "ALERT_EMAIL_TEST_VALIDATION_BLOCKED_HINT =",
        ):
            with self.subTest(ui_token=ui_token):
                self.assertIn(ui_token, presentation)

        doc = normalized(ALERTING_DOC)
        for token in (
            "In **Alerts → Notifications**, Pulse checks email settings inline before saving or enabling **Send test email**.",
            "**SMTP server** expects only a hostname or IP address without a protocol, port, or IPv6 square brackets",
            "**SMTP port** must be between `1` and `65535`",
            "**Switch to STARTTLS** or **Enable STARTTLS** on port `587`",
            "**Set security to TLS/SSL** on port `465`",
            "**Switch to None** on port `25` with implicit TLS",
            "**From address** requires a single valid email address",
            "**Recipients (one per line)** flags comma-, semicolon-, or space-separated entries on one line with a one-click **Split onto separate lines** fix",
            "identifies malformed addresses by line number",
            "flags **Password / API key** inline until you enter it again.",
        ):
            with self.subTest(token=token):
                self.assertIn(token, doc)

    def test_delivery_log_destination_filter_and_settings_links_docs_match_ui(self):
        alerting_mirror = ROOT / "frontend-modern/public/docs/ALERTING.md"
        self.assertEqual(ALERTING_DOC.read_bytes(), alerting_mirror.read_bytes())

        delivery_log = (
            ROOT / "frontend-modern/src/features/alerts/AlertDeliveryLogCard.tsx"
        ).read_text(encoding="utf-8")
        destinations_tab = (
            ROOT / "frontend-modern/src/features/alerts/tabs/DestinationsTabContent.tsx"
        ).read_text(encoding="utf-8")

        for ui_token, src in (
            ('data-testid="delivery-log-cause-guidance"', delivery_log),
            ('data-testid="delivery-log-destination-filters"', delivery_log),
            ("Destination:", delivery_log),
            ("All destinations (${destinationFilterSummary().total})", delivery_log),
            ("filterLabel: 'Removed webhook'", delivery_log),
            ('data-testid="delivery-log-destination-state"', delivery_log),
            ("destination().status === 'removed' ? 'Removed' : 'Disabled'", delivery_log),
            ('data-testid="delivery-log-jump-destination"', delivery_log),
            ("Open settings", delivery_log),
            ("destinationsAvailable={!state.hasLoadError()}", destinations_tab),
            ("showFailureCauseGuidance={!state.deliveryNeedsAttention()}", destinations_tab),
            ("onJumpToDestination={jumpToDestination}", destinations_tab),
        ):
            with self.subTest(ui_token=ui_token):
                self.assertIn(ui_token, src)

        doc = normalized(ALERTING_DOC)
        for token in (
            "When a cause is selected while the degraded-delivery banner is absent, **Recent delivery activity** shows that cause's troubleshooting guidance directly beneath the cause chips.",
            "a **Destination:** filter bar (**All destinations** plus per-destination chips, grouping deleted webhooks under **Removed webhook**) narrows the list to one destination alongside the status and cause filters.",
            "rows for turned-off destinations show a **Disabled** badge, rows for deleted webhooks show a **Removed** badge, and failing or retrying rows for existing destinations include **Open settings** to jump straight to that Email, Apprise, or webhook card.",
            "If destination settings failed to load, Pulse omits those **Disabled**/**Removed** badges and **Open settings** links rather than mislabelling destinations or jumping to hidden editors.",
        ):
            with self.subTest(token=token):
                self.assertIn(token, doc)


if __name__ == "__main__":
    unittest.main()
