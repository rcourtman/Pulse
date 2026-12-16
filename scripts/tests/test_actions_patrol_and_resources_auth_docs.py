#!/usr/bin/env python3
"""Verify Operational Trust, AI Autonomy, Unified Resources, and Patrol Help auth contracts.

Anchors shipped Help documentation to router_routes_monitoring.go,
router_routes_ai_relay.go, router.go, action_authority.go, attention_actions.go,
attention_mutations.go, resources_operator_state.go, agent_command_redaction.go,
actions.go, and ai_handlers.go.
"""

from __future__ import annotations

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]
TRUST_DOC = ROOT / "docs/OPERATIONAL_TRUST.md"
TRUST_SHIPPED = ROOT / "frontend-modern/public/docs/OPERATIONAL_TRUST.md"
AUTONOMY_DOC = ROOT / "docs/AI_AUTONOMY.md"
AUTONOMY_SHIPPED = ROOT / "frontend-modern/public/docs/AI_AUTONOMY.md"
UNIFIED_DOC = ROOT / "docs/UNIFIED_RESOURCES.md"
UNIFIED_SHIPPED = ROOT / "frontend-modern/public/docs/UNIFIED_RESOURCES.md"
PATROL_DOC = ROOT / "docs/PATROL_ARCHITECTURE.md"
PATROL_SHIPPED = ROOT / "frontend-modern/public/docs/PATROL_ARCHITECTURE.md"


def normalized(path: Path) -> str:
    return " ".join(path.read_text(encoding="utf-8").split())


class ActionsPatrolAndResourcesAuthDocsTest(unittest.TestCase):
    def test_shipped_mirrors_match_source_docs(self):
        for doc, shipped in (
            (TRUST_DOC, TRUST_SHIPPED),
            (AUTONOMY_DOC, AUTONOMY_SHIPPED),
            (UNIFIED_DOC, UNIFIED_SHIPPED),
            (PATROL_DOC, PATROL_SHIPPED),
        ):
            self.assertEqual(doc.read_bytes(), shipped.read_bytes(), f"mirror drift for {doc.name}")

    def test_operational_trust_actions_and_attention_auth_match_router(self):
        doc = normalized(TRUST_DOC)
        monitoring_router = (ROOT / "internal/api/router_routes_monitoring.go").read_text(encoding="utf-8")
        action_auth = (ROOT / "internal/api/action_authority.go").read_text(encoding="utf-8")
        attention_actions = (ROOT / "internal/api/attention_actions.go").read_text(encoding="utf-8")
        attention_mutations = (ROOT / "internal/api/attention_mutations.go").read_text(encoding="utf-8")
        actions_go = (ROOT / "internal/api/actions.go").read_text(encoding="utf-8")

        self.assertIn("maxAttentionMutationBodyBytes = 4096", " ".join(attention_mutations.split()))
        self.assertIn('"attention_action_mock_mode"', attention_actions)
        self.assertIn("[]string{auth.ActionPlan, auth.ActionApprove, auth.ActionExecute}", attention_actions)
        self.assertIn('HandleFunc("POST /api/actions/plan"', monitoring_router)
        self.assertIn('HandleFunc("GET /api/actions/pending"', monitoring_router)
        self.assertIn('HandleFunc("POST /api/actions/{id}/decision"', monitoring_router)
        self.assertIn('HandleFunc("POST /api/actions/{id}/execute"', monitoring_router)
        self.assertIn('HandleFunc("POST /api/actions/{id}/force-fail", RequireAdmin(r.config, RequireScope(config.ScopeSettingsWrite,', monitoring_router)
        self.assertIn("tokenActionsWithheld", action_auth)
        self.assertIn("ErrApprovalActorNotHuman", action_auth)
        self.assertIn("withLiveActionCredential", action_auth)
        self.assertIn("func (h *ResourceHandlers) HandleForceFailAction(", actions_go)

        for token in (
            "Read routes require `monitoring:read` (or legacy `ai:execute`)",
            "Lifecycle mutations require `monitoring:write` (or legacy `ai:execute`)",
            "Suppression body (maximum 4 KiB)",
            "requires all three action capabilities (`plan`, `approve`, and `execute`)",
            "`attention_action_mock_mode`",
            "`POST /api/actions/plan`, `POST /api/actions/{id}/refresh`",
            "`GET /api/actions`, `GET /api/actions/pending`, `GET /api/actions/{id}`, `POST /api/actions/{id}/decision`",
            "`POST /api/actions/{id}/execute`",
            "`POST /api/actions/{id}/force-fail`",
            "Instance administrator plus `execute` on `actions`",
            "human-bound API token",
            "`action_capability_denied`",
            "only terminalizes the audit record",
            "excluded from external agent capabilities and Relay mobile routes",
        ):
            with self.subTest(token=token):
                self.assertIn(token, doc)

    def test_ai_autonomy_and_patrol_architecture_auth_boundaries_match_router(self):
        autonomy_doc = normalized(AUTONOMY_DOC)
        patrol_doc = normalized(PATROL_DOC)
        ai_router = (ROOT / "internal/api/router_routes_ai_relay.go").read_text(encoding="utf-8")
        router_go = (ROOT / "internal/api/router.go").read_text(encoding="utf-8")
        ai_handlers = (ROOT / "internal/api/ai_handlers.go").read_text(encoding="utf-8")
        op_state = (ROOT / "internal/api/resources_operator_state.go").read_text(encoding="utf-8")

        self.assertIn('HandleFunc("/api/ai/cost/summary", RequireAuth(r.config, RequireScope(config.ScopeSettingsRead,', ai_router)
        self.assertIn("ensureSettingsReadScope(r.config, w, req)", ai_router)
        self.assertIn('HandleFunc("/api/ai/cost/export", RequireAdmin(r.config, RequireScope(config.ScopeSettingsRead,', ai_router)
        self.assertIn('HandleFunc("/api/ai/cost/reset", RequireAdmin(r.config, RequireScope(config.ScopeSettingsWrite,', ai_router)
        self.assertIn('HandleFunc("/api/ai/patrol/run", RequireAdmin(r.config, RequireScope(config.ScopeAIExecute,', ai_router)
        self.assertIn('HandleFunc("/api/ai/patrol/preflight", RequirePermission(r.config, r.authorizer, auth.ActionWrite, auth.ResourceSettings, RequireScope(config.ScopeSettingsWrite,', ai_router)
        self.assertIn('HandleFunc("/api/ai/patrol/readiness", RequirePermission(r.config, r.authorizer, auth.ActionWrite, auth.ResourceSettings, RequireScope(config.ScopeSettingsWrite,', ai_router)
        self.assertIn('HandleFunc("/api/ai/patrol/suppress", RequireOrgAdmin(r.config, RequireScope(config.ScopeAIExecute,', ai_router)
        self.assertIn('HandleFunc("/api/ai/patrol/findings/note", RequireAuth(r.config, RequireScope(config.ScopeAIExecute,', ai_router)
        self.assertIn("RequireOrgAdmin(r.config, r.aiSettingsHandler.HandleClearAllFindings)", router_go)
        self.assertIn("requireActionCapability(r.config, r.authorizer, auth.ActionPlan,", router_go)
        self.assertIn("patrolToolOutputAllowed", ai_handlers)
        self.assertIn("ensureSettingsWriteScope(h.getConfig(r.Context()), w, r)", ai_handlers)
        self.assertIn("Autopilot acknowledgement requires an authenticated human session", ai_handlers)
        self.assertIn("Writing a finding resolution note requires permission to execute actions", ai_handlers)
        self.assertIn("Writing a dismissal note requires permission to execute actions", ai_handlers)
        self.assertIn("operatorStateRemediationDenied", op_state)

        security_setup = (ROOT / "internal/api/security_setup_fix.go").read_text(encoding="utf-8")
        self.assertIn("refuseOrgBoundToken(w, req, record)", security_setup)
        self.assertIn('HandleFunc("/api/ai/patrol/autonomy", RequireAdmin(r.config, RequireScope(config.ScopeSettingsWrite,', ai_router)
        self.assertIn('HandleFunc("/api/ai/patrol/autonomy/acknowledgements", RequireAdmin(r.config, RequireScope(config.ScopeSettingsWrite,', ai_router)
        self.assertIn('HandleFunc("/api/settings/ai", RequirePermission(r.config, r.authorizer, auth.ActionRead, auth.ResourceSettings, RequireScope(config.ScopeSettingsRead,', ai_router)
        self.assertIn('HandleFunc("/api/settings/ai/update", RequirePermission(r.config, r.authorizer, auth.ActionWrite, auth.ResourceSettings, RequireScope(config.ScopeSettingsWrite,', ai_router)
        self.assertIn("ensureSettingsReadScope(h.getConfig(r.Context()), w, r)", ai_handlers)

        for token in (
            "PUT` or `DELETE /api/resources/{id}/operator-state` requires `monitoring:write` for API tokens",
            "explicit `approve` action grant",
            "**instance-wide** (unbound or `default`-bound) administrator API token with `settings:write`",
            "API tokens bound to a non-default organization or browser sessions without instance-administrator privileges are refused with HTTP `403` (`Admin privileges required`)",
            "Both acknowledgement endpoints require instance-administrator access, `settings:write`, and a human browser session rather than an API token",
            "`GET /api/settings/ai` (which also requires an instance-wide token with `settings:read` or an instance-administrator session with settings read permission)",
            "`GET /api/ai/patrol/cost-preview` and `GET /api/ai/patrol/model-guidance` require `settings:read`",
            "`GET /api/ai/cost/summary` and `GET /api/ai/cost/export` require an instance administrator with `settings:read`",
            "`POST /api/ai/cost/reset` requires an instance administrator with `settings:write`",
            "For API tokens, `/api/ai/cost/summary`, `/api/ai/cost/export`, and `/api/ai/cost/reset` require an instance-wide (unbound or `default`-bound) token and refuse non-default organization-bound tokens with HTTP `403` (`Admin privileges required`)",
            "Host-command tool output (`include=tool_calls` and stream tool output) is withheld unless the caller also holds `execute` action authority",
            "`DELETE /api/ai/patrol/findings` and standing suppression rules",
            "`POST /api/ai/patrol/run` requires an instance administrator with `ai:execute`",
            "`POST /api/ai/patrol/preflight` and `POST /api/ai/patrol/readiness` require an instance administrator with settings write permission and `settings:write`",
            "For API tokens, all three routes require an instance-wide (unbound or `default`-bound) token and refuse non-default organization-bound tokens with HTTP `403` (`Admin privileges required`)",
            "Prompt-context notes and objectives",
            "`action_capability_denied`",
        ):
            with self.subTest(doc="AI_AUTONOMY.md", token=token):
                self.assertIn(token, autonomy_doc)

        for token in (
            "## Access and prompt-context boundaries",
            "`GET /api/ai/findings/{id}/investigation/messages`",
            "withhold Patrol's host-command tool outputs unless the caller also holds `execute` action authority",
            "`/api/ai/patrol/objectives`",
            "`/api/ai/patrol/findings/note`",
            "`/api/ai/patrol/dismiss` or `/api/ai/patrol/resolve`",
            "non-`finding_`",
            "`DELETE /api/ai/patrol/findings`",
            "`POST /api/ai/findings/{id}/reinvestigate` requires both `plan` and `execute` action capabilities",
            "`/api/ai/patrol/autonomy/acknowledgements*`",
            "authenticated human sessions (API tokens are refused)",
        ):
            with self.subTest(doc="PATROL_ARCHITECTURE.md", token=token):
                self.assertIn(token, patrol_doc)

    def test_patrol_architecture_budget_probe_scope_and_session_cap_match_runtime(self):
        patrol_doc = normalized(PATROL_DOC)
        chat_service = (ROOT / "internal/ai/chat/service.go").read_text(encoding="utf-8")
        patrol_intel = (ROOT / "internal/ai/patrol_intelligence.go").read_text(encoding="utf-8")
        patrol_ai = (ROOT / "internal/ai/patrol_ai.go").read_text(encoding="utf-8")
        anthropic_go = (ROOT / "internal/ai/providers/anthropic.go").read_text(encoding="utf-8")

        self.assertIn("newPatrolTurnUsageRecorder(", chat_service)
        self.assertIn("const maxPatrolSessionMessages = 200", chat_service)
        self.assertIn("AppendMessagesAndTrim(session.ID, batch, maxPatrolSessionMessages)", chat_service)
        self.assertIn("func (p *PatrolService) gatherGuestIntelligenceForScope(", patrol_intel)
        self.assertIn("accumulateAttemptUsage", patrol_ai)
        self.assertIn("TurnUsages", patrol_ai)
        self.assertIn("Data: UsageEvent{", anthropic_go)

        for token in (
            "record each turn's token usage into the cost store at the provider-response boundary before the agentic loop's mid-run budget check runs",
            "Interrupted Anthropic streams still emit a `UsageEvent` for already-billed tokens without marking the turn complete",
            "keep per-turn usage slices (`TurnUsages`)",
            "Scoped Patrol runs (`gatherGuestIntelligenceForScope`) limit discovery and reachability probing to in-scope guests",
            "batch-appends and trims that session (`AppendMessagesAndTrim`) to at most `200` messages (`maxPatrolSessionMessages`)",
        ):
            with self.subTest(doc="PATROL_ARCHITECTURE.md", token=token):
                self.assertIn(token, patrol_doc)

    def test_unified_resources_operator_state_and_agent_redaction_match_router(self):
        doc = normalized(UNIFIED_DOC)
        monitoring_router = (ROOT / "internal/api/router_routes_monitoring.go").read_text(encoding="utf-8")
        redaction_go = (ROOT / "internal/api/agent_command_redaction.go").read_text(encoding="utf-8")
        projection_go = (ROOT / "internal/agentcapabilities/projection.go").read_text(encoding="utf-8")

        self.assertIn('RecentChangesCapabilityPath = "/api/agent/changes"', projection_go)
        self.assertIn('PatrolControlStatusCapabilityPath = "/api/agent/patrol-control/status"', projection_go)
        self.assertIn('OperationsLoopStatusCompatibilityPath = "/api/agent/operations-loop/status"', projection_go)
        self.assertIn("SetOperatorStateRemediationAuthority(", monitoring_router)
        self.assertIn('HandleFunc("/api/agent/capabilities", HandleAgentCapabilitiesManifest)', monitoring_router)
        self.assertIn('HandleFunc("/api/infra-updates/check", RequireAuth(r.config, RequireScope(config.ScopeMonitoringWrite,', monitoring_router)
        self.assertIn("withAgentCommandDisclosure(", monitoring_router)
        self.assertIn("CommandRedacted = true", redaction_go)
        self.assertIn("requestCanReadAgentCommandPayloads", redaction_go)

        for token in (
            "### Authorization and Redaction Boundaries",
            "delayed responses recheck live session or token validity before returning data",
            "Resource identity writes (`POST` link, unlink, and report-merge)",
            "`PUT`/`DELETE /api/resources/{id}/operator-state`",
            "explicit `approve` action grant",
            "`GET /api/agent/capabilities` is an unauthenticated discovery manifest",
            "`/api/agent/changes`",
            "`/api/agent/patrol-control/status`",
            "`/api/agent/operations-loop/status`",
            "`/api/agent/resource-context/{id}`, `/api/agent/changes`, and `/api/agent/events`",
            "`commandRedacted: true`",
            "`POST /api/infra-updates/check`",
            "both `monitoring:write` and `execute` action authority",
        ):
            with self.subTest(token=token):
                self.assertIn(token, doc)

        self.assertNotIn("/api/agent/recent-changes", doc)
        self.assertNotIn("/api/agent/patrol-control-status", doc)

    def test_operational_trust_action_outcomes_and_receipt_polling_match_ui(self):
        doc = normalized(TRUST_DOC)
        packet_tsx = (
            ROOT / "frontend-modern/src/features/actions/ActionDecisionPacket.tsx"
        ).read_text(encoding="utf-8")
        dialog_tsx = (
            ROOT / "frontend-modern/src/features/actions/ActionReviewDialog.tsx"
        ).read_text(encoding="utf-8")

        for source_token in (
            "Recorded outcome",
            "Action completed and was verified.",
            "Action stopped before making changes.",
            "Action failed, and Pulse confirmed the previous state was restored.",
            "Action failed. The agent reported rolling back, but restoration was not verified.",
            "Action failed and automatic recovery did not complete.",
            "Action ran, but the resource is not in the expected state.",
            "Action finished, but the outcome could not be fully verified.",
            "Agent details",
        ):
            with self.subTest(source="ActionDecisionPacket.tsx", token=source_token):
                self.assertIn(source_token, packet_tsx)

        for dialog_token in (
            "const RECEIPT_POLL_INTERVAL_MS = 4000;",
            "document.visibilityState === 'hidden'",
            "detail.attempt?.state !== 'receipt_pending'",
            "ResourceActionsAPI.getAction(actionId)",
            "Pulse already sent this action once",
        ):
            with self.subTest(source="ActionReviewDialog.tsx", token=dialog_token):
                self.assertIn(dialog_token, dialog_tsx)

        for doc_token in (
            "### Reading action outcomes and pending receipts",
            "**Recorded outcome** and a plain-spoken summary banner above **Action plan**",
            "Action completed and was verified.",
            "Action stopped before making changes.",
            "Action failed, and Pulse confirmed the previous state was restored.",
            "Action failed. The agent reported rolling back, but restoration was not verified.",
            "Action failed and automatic recovery did not complete.",
            "Action ran, but the resource is not in the expected state.",
            "Action finished, but the outcome could not be fully verified.",
            "**Agent details**",
            "`receipt_pending`",
            "polls `GET /api/actions/{id}` every 4 seconds",
            "never dispatches the action a second time",
            "waiting note inside the pending banner rather than a contradictory red execution error",
        ):
            with self.subTest(doc="OPERATIONAL_TRUST.md", token=doc_token):
                self.assertIn(doc_token, doc)

    def test_operational_trust_docker_update_safety_and_check_age_match_runtime(self):
        doc = normalized(TRUST_DOC)
        container_update_go = (
            ROOT / "internal/dockeragent/container_update.go"
        ).read_text(encoding="utf-8")
        hardening_go = (
            ROOT / "internal/dockeragent/hardening.go"
        ).read_text(encoding="utf-8")
        registry_go = (
            ROOT / "internal/dockeragent/registry.go"
        ).read_text(encoding="utf-8")
        registry_creds_go = (
            ROOT / "internal/dockeragent/registry_credentials.go"
        ).read_text(encoding="utf-8")
        result_go = (
            ROOT / "internal/api/docker_container_action_result.go"
        ).read_text(encoding="utf-8")
        badge_model_ts = (
            ROOT / "frontend-modern/src/components/shared/containerUpdateBadgeModel.ts"
        ).read_text(encoding="utf-8")

        for source_name, source_text, token in (
            ("container_update.go", container_update_go, "func (a *Agent) checkDirectUpdateSafety("),
            ("container_update.go", container_update_go, "AutoRemove is enabled"),
            ("container_update.go", container_update_go, "anonymous volume data"),
            ("container_update.go", container_update_go, "share its network"),
            ("container_update.go", container_update_go, "func (a *Agent) replacementReadyForBackupCleanup("),
            ("container_update.go", container_update_go, "a.waitForAsyncDelay(5 * time.Minute)"),
            ("container_update.go", container_update_go, "context.WithoutCancel(ctx), dockerUpdateRollbackTimeout"),
            ("container_update.go", container_update_go, "func stripOldImageDefaults("),
            ("hardening.go", hardening_go, "dockerUpdateRollbackTimeout = 60 * time.Second"),
            ("registry.go", registry_go, "defaultCheckInterval = 6 * time.Hour"),
            ("registry.go", registry_go, "func (r *RegistryChecker) PullRegistryAuth("),
            ("registry.go", registry_go, "CheckedAt:       checkedAt,"),
            ("registry_credentials.go", registry_creds_go, "func (c *registryCredential) encodedRegistryAuth()"),
            ("registry_credentials.go", registry_creds_go, 'json:"identitytoken,omitempty"'),
            ("docker_container_action_result.go", result_go, '"update_failed_rolled_back"'),
            ("docker_container_action_result.go", result_go, '"update_failed_rollback_failed"'),
            ("containerUpdateBadgeModel.ts", badge_model_ts, "return `Checked ${formatRelativeTime(checkedAt, { now })}`;"),
            ("containerUpdateBadgeModel.ts", badge_model_ts, "return isContainerUpdateLocalImage(updateStatus) ? 'Local' : 'Pinned';"),
        ):
            with self.subTest(source=source_name, token=token):
                self.assertIn(token, source_text)

        for doc_token in (
            "### Governed Docker container updates",
            "`AutoRemove` (`--rm`) is enabled",
            "The container uses anonymous volumes",
            "Sibling containers share its network namespace",
            "isolated 60-second context",
            "`update_failed_rolled_back`",
            "`update_failed_rollback_failed`",
            "delayed backup cleanup waits 5 minutes",
            "forwards resolved host Docker or Podman registry credentials",
            "`X-Registry-Auth`",
            "strips defaults inherited verbatim from that image",
            "preserving the original registry lookup timestamp on cache hits",
            "checks image registries every 6 hours by default",
            "`Checked <age> ago`",
            "Digest-pinned (**Pinned**) and host-built (**Local**)",
        ):
            with self.subTest(doc="OPERATIONAL_TRUST.md", token=doc_token):
                self.assertIn(doc_token, doc)

    def test_operational_trust_actions_queue_and_verdict_accessibility_match_runtime(self):
        doc = normalized(TRUST_DOC)
        actions_tsx = (
            ROOT / "frontend-modern/src/pages/Actions.tsx"
        ).read_text(encoding="utf-8")
        badge_tsx = (
            ROOT / "frontend-modern/src/components/shared/ContainerUpdateBadge.tsx"
        ).read_text(encoding="utf-8")

        for source_name, source_text, token in (
            ("Actions.tsx", actions_tsx, "Loading open actions…"),
            ("Actions.tsx", actions_tsx, "Loading action history…"),
            ("Actions.tsx", actions_tsx, "useRelativeTimeNow()"),
            ("Actions.tsx", actions_tsx, "formatAbsoluteTime(parsed)"),
            ("Actions.tsx", actions_tsx, "<time"),
            ("ContainerUpdateBadge.tsx", badge_tsx, "const PassiveUpdateBadge"),
            ("ContainerUpdateBadge.tsx", badge_tsx, 'tabindex="0"'),
            ("ContainerUpdateBadge.tsx", badge_tsx, "data-prevent-toggle"),
            ("ContainerUpdateBadge.tsx", badge_tsx, "showPressedTooltip(props.tooltip(), event.currentTarget)"),
            ("ContainerUpdateBadge.tsx", badge_tsx, "event.key === 'Escape'"),
            ("ContainerUpdateBadge.tsx", badge_tsx, "event.key === 'Enter' || event.key === ' '"),
        ):
            with self.subTest(source=source_name, token=token):
                self.assertIn(token, source_text)

        for doc_token in (
            "Loading open actions…",
            "Loading action history…",
            "last-updated age ticks live while the page is open",
            "shows the full timestamp on hover",
            "omitted rather than shown as a zero time",
            "tick live while open",
            "keyboard-focusable",
            "hover, keyboard focus, tap, `Enter`, or `Space` (dismissible with `Escape` or blur) without expanding the parent table row",
        ):
            with self.subTest(doc="OPERATIONAL_TRUST.md", token=doc_token):
                self.assertIn(doc_token, doc)

    def test_operational_trust_alert_incident_snooze_and_history_controls_match_runtime(self):
        doc = normalized(TRUST_DOC)
        timeline_tsx = (
            ROOT / "frontend-modern/src/components/Alerts/IncidentTimelinePanel.tsx"
        ).read_text(encoding="utf-8")
        resource_incidents_tsx = (
            ROOT / "frontend-modern/src/features/alerts/AlertResourceIncidentsPanel.tsx"
        ).read_text(encoding="utf-8")
        snooze_tsx = (
            ROOT / "frontend-modern/src/features/alerts/AlertSnoozeAction.tsx"
        ).read_text(encoding="utf-8")
        admin_card_tsx = (
            ROOT / "frontend-modern/src/features/alerts/AlertHistoryAdministrationCard.tsx"
        ).read_text(encoding="utf-8")
        admin_pres_ts = (
            ROOT / "frontend-modern/src/utils/alertAdministrationPresentation.ts"
        ).read_text(encoding="utf-8")

        for source_name, source_text, token in (
            ("IncidentTimelinePanel.tsx", timeline_tsx, 'aria-label="Refresh timeline"'),
            ("IncidentTimelinePanel.tsx", timeline_tsx, "showQuickSelection"),
            ("AlertResourceIncidentsPanel.tsx", resource_incidents_tsx, "const RECENT_EVENT_LIMIT = 6;"),
            ("AlertResourceIncidentsPanel.tsx", resource_incidents_tsx, "Show last ${RECENT_EVENT_LIMIT} events"),
            ("AlertResourceIncidentsPanel.tsx", resource_incidents_tsx, "Show all ${filteredEvents().length} events"),
            ("AlertResourceIncidentsPanel.tsx", resource_incidents_tsx, "Retry"),
            ("AlertSnoozeAction.tsx", snooze_tsx, "useRelativeTimeNow()"),
            ("AlertSnoozeAction.tsx", snooze_tsx, "formatSnoozePresetExpiry"),
            ("AlertHistoryAdministrationCard.tsx", admin_card_tsx, 'aria-label="Confirm clearing alert history"'),
            ("alertAdministrationPresentation.ts", admin_pres_ts, "Confirm Clear All History"),
            ("alertAdministrationPresentation.ts", admin_pres_ts, "Clear All History"),
        ):
            with self.subTest(source=source_name, token=token):
                self.assertIn(token, source_text)

        for doc_token in (
            "## Alert incident timelines, snooze, and history",
            "**Refresh** (`Refresh timeline`)",
            "**All** and **None** quick filters",
            "inline **Retry** control",
            "6 most recent matching events",
            "**Show all `<n>` events** and **Show last 6 events**",
            "calculated local expiry time beside each duration preset",
            "**Resume** returns to **Snooze** automatically once the snooze expires",
            "**Clear All History**",
            "**Confirm Clear All History** / **Cancel**",
        ):
            with self.subTest(doc="OPERATIONAL_TRUST.md", token=doc_token):
                self.assertIn(doc_token, doc)

    def test_operational_trust_external_watchdog_status_matches_runtime(self):
        doc = normalized(TRUST_DOC)
        deadman_tsx = (
            ROOT / "frontend-modern/src/features/alerts/AlertDeadManDestinationSection.tsx"
        ).read_text(encoding="utf-8")

        for token in (
            "export const DEAD_MAN_STATUS_POLL_MS = 30_000;",
            "const DEAD_MAN_STATUS_READ_OVERDUE_MS = 2 * DEAD_MAN_STATUS_POLL_MS;",
            "const REDACTED_PING_URL = '***REDACTED***';",
            "label: 'Not configured'",
            "label: 'Starting'",
            "label: 'Heartbeat healthy'",
            "label: 'Delivery failing'",
            "label: 'Monitoring stalled'",
            "label: 'Configuration invalid'",
            "label: 'Configuration unavailable'",
            "overdue: { label: 'Status read overdue'",
            "unavailable: { label: 'Status unavailable'",
            "const oldHeartbeat = { label: 'No recent heartbeat'",
            "typeof value === 'string' && Date.parse(value) > 0;",
            "export function formatInterruptionDuration(durationSeconds: number): string",
            "title=\"External watchdog\"",
            "aria-busy={loading()}",
            "Last known status:",
            "Last success",
            "Monitor progress",
            "Consecutive failures",
            "Last interruption",
            "gap().cleanShutdown ? 'clean restart' : 'unexpected stop'",
            "gap().cleanShutdown ? 'Stopped: ' : 'Last known progress: '",
        ):
            with self.subTest(source="AlertDeadManDestinationSection.tsx", token=token):
                self.assertIn(token, deadman_tsx)

        for doc_token in (
            "## External watchdog status",
            "**External watchdog** card",
            "`***REDACTED***`",
            "`GET /api/alerts/deadman/status` every 30 seconds",
            "**Not configured**, **Starting**, **Heartbeat healthy**, **Delivery failing**, **Monitoring stalled**, **Configuration invalid**, or **Configuration unavailable**",
            "**Status unavailable**",
            "**Last known status**",
            "**Status read overdue**",
            "**No recent heartbeat**",
            "**Last success** and **Monitor progress**",
            "**Consecutive failures**",
            "**Last interruption**",
            "`Xh Ym` or `Xd Yh`",
            "**clean restart** (`Stopped:`) from **unexpected stop** (`Last known progress:`)",
        ):
            with self.subTest(doc="OPERATIONAL_TRUST.md", token=doc_token):
                self.assertIn(doc_token, doc)

    def test_operational_trust_alert_intent_and_bulk_edit_match_runtime(self):
        doc = normalized(TRUST_DOC)
        intent_tsx = (
            ROOT / "frontend-modern/src/features/alerts/AlertIntentPolicyPanel.tsx"
        ).read_text(encoding="utf-8")
        intent_pres = (
            ROOT / "frontend-modern/src/utils/alertIntentPresentation.ts"
        ).read_text(encoding="utf-8")
        bulk_tsx = (
            ROOT / "frontend-modern/src/components/Alerts/BulkEditDialog.tsx"
        ).read_text(encoding="utf-8")
        bulk_pres = (
            ROOT / "frontend-modern/src/utils/alertBulkEditPresentation.ts"
        ).read_text(encoding="utf-8")

        for token in (
            "Alert intent & grace",
            "Configure policies",
            "Hide policies",
            "MAX_GRACE_SECONDS = 30 * 24 * 60 * 60",
            "Preview checks the saved policy. Save override first to preview your edits.",
            "Preview is available for listed resources, not machine disks or sensors.",
            "Confirm remove",
            "Remove override",
            "Preview current policy",
        ):
            with self.subTest(source="AlertIntentPolicyPanel.tsx", token=token):
                self.assertIn(token, intent_tsx)

        for token in (
            "would_activate: 'Would activate alert'",
            "pending_grace: 'Waiting in grace period'",
            "expected_transient: 'Suppressed as expected transient'",
            "clear: 'Condition clear'",
            "Using inherited alert behavior",
        ):
            with self.subTest(source="alertIntentPresentation.ts", token=token):
                self.assertIn(token, intent_pres)

        for token in (
            "['disk temp °c', 'diskTemperature']",
            "return { min: 1, max: 100, step: 1 };",
            "return { min: 20, max: 120, step: 1 };",
            "return { min: 0.01, max: 10000, step: 'any' };",
            "if (stagedChangeCount() === 0 || invalidCount() > 0) return;",
        ):
            with self.subTest(source="BulkEditDialog.tsx", token=token):
                self.assertIn(token, bulk_tsx)

        for token in (
            "ALERT_BULK_EDIT_DIALOG_TITLE = 'Bulk Edit Settings'",
            "ALERT_BULK_EDIT_UNCHANGED_LABEL = 'Unchanged'",
            "Enter a value between ${min} and ${max}.",
        ):
            with self.subTest(source="alertBulkEditPresentation.ts", token=token):
                self.assertIn(token, bulk_pres)

        for doc_token in (
            "## Alert intent policies and bulk threshold editing",
            "**Alert intent & grace** card",
            "**Configure policies** / **Hide policies**",
            "`Using inherited alert behavior`",
            "`2,592,000` seconds",
            "**Preview current policy**",
            "**Would activate alert**, **Waiting in grace period**, **Suppressed as expected transient**, or **Condition clear**",
            "**Remove override**",
            "**Confirm remove** / **Cancel**",
            "**Bulk Edit Settings**",
            "`Disk Temp °C`",
            "`0.01`–`10000`",
            "`Enter a value between <min> and <max>.`",
        ):
            with self.subTest(doc="OPERATIONAL_TRUST.md", token=doc_token):
                self.assertIn(doc_token, doc)

    def test_operational_trust_documents_alert_history_durations_frequency_and_recovery(
        self,
    ) -> None:
        doc = TRUST_DOC.read_text(encoding="utf-8")
        self.assertEqual(doc, TRUST_SHIPPED.read_text(encoding="utf-8"))

        history_model = (
            ROOT / "frontend-modern/src/features/alerts/alertHistoryModel.ts"
        ).read_text(encoding="utf-8")
        frequency_tsx = (
            ROOT / "frontend-modern/src/features/alerts/AlertHistoryFrequencyCard.tsx"
        ).read_text(encoding="utf-8")
        table_tsx = (
            ROOT / "frontend-modern/src/features/alerts/AlertHistoryTableSection.tsx"
        ).read_text(encoding="utf-8")
        timeline_tsx = (
            ROOT / "frontend-modern/src/components/Alerts/IncidentTimelinePanel.tsx"
        ).read_text(encoding="utf-8")
        resource_incidents_tsx = (
            ROOT / "frontend-modern/src/features/alerts/AlertResourceIncidentsPanel.tsx"
        ).read_text(encoding="utf-8")

        for token in (
            "export function resolveAlertHistoryRowDuration(",
            "if (item.status !== 'active') return item.duration;",
        ):
            with self.subTest(source="alertHistoryModel.ts", token=token):
                self.assertIn(token, history_model)

        for token in (
            'title="Alert frequency"',
            "Filtered Range",
            "selectedBucketSummary",
            "if (event.key === 'Escape') hideTooltip();",
        ):
            with self.subTest(source="AlertHistoryFrequencyCard.tsx", token=token):
                self.assertIn(token, frequency_tsx)

        for token in (
            "Show all periods",
            "Clear filters",
        ):
            with self.subTest(source="AlertHistoryTableSection.tsx", token=token):
                self.assertIn(token, table_tsx)

        self.assertIn(
            "formatIncidentEvidenceTime(loadedTimeline().closedAt)", timeline_tsx
        )
        self.assertIn(
            "formatIncidentEvidenceTime(incident.closedAt)", resource_incidents_tsx
        )

        for doc_token in (
            "omit\n  unset or zero-time (`0001-01-01T00:00:00Z`) `closedAt` timestamps",
            "**Alert History durations, Alert frequency chart, and empty-state recovery:**",
            "tick their\n  duration live from the shared clock",
            "The **Alert frequency** chart",
            "`Escape` or blur",
            "0-alert quiet\n  periods",
            "**Filtered Range** chip",
            "**Show all periods** and **Clear filters**",
        ):
            with self.subTest(doc="OPERATIONAL_TRUST.md", token=doc_token):
                self.assertIn(doc_token, doc)

    def test_operational_trust_documents_metrics_watchdog_patrol_recovery_and_threshold_filters(
        self,
    ) -> None:
        doc = normalized(TRUST_DOC)
        self.assertEqual(TRUST_DOC.read_bytes(), TRUST_SHIPPED.read_bytes())

        monitor_alerts = (
            ROOT / "internal/monitoring/monitor_alerts.go"
        ).read_text(encoding="utf-8")
        system_alerts = (
            ROOT / "internal/monitoring/system_alerts.go"
        ).read_text(encoding="utf-8")
        metrics_store = (ROOT / "pkg/metrics/store.go").read_text(encoding="utf-8")

        self.assertIn(
            "m.metricsStore.IngestionStall(now, m.metricsStore.IngestionStallAfter())",
            monitor_alerts,
        )
        self.assertIn("alerts.MetricsPersistenceAlertType", system_alerts)
        self.assertIn("defaultWriteTxTimeout  = 45 * time.Second", metrics_store)
        self.assertIn("DefaultIngestionStallAfter = 3 * time.Minute", metrics_store)

        approval_tsx = (
            ROOT / "frontend-modern/src/components/patrol/ApprovalSection.tsx"
        ).read_text(encoding="utf-8")
        trace_tsx = (
            ROOT / "frontend-modern/src/components/patrol/RunToolCallTrace.tsx"
        ).read_text(encoding="utf-8")
        investigation_tsx = (
            ROOT / "frontend-modern/src/components/patrol/InvestigationSection.tsx"
        ).read_text(encoding="utf-8")
        objectives_tsx = (
            ROOT / "frontend-modern/src/features/patrol/PatrolObjectivesPanel.tsx"
        ).read_text(encoding="utf-8")
        banners_tsx = (
            ROOT / "frontend-modern/src/features/patrol/PatrolIntelligenceBanners.tsx"
        ).read_text(encoding="utf-8")
        run_entry_tsx = (
            ROOT / "frontend-modern/src/components/patrol/RunHistoryEntry.tsx"
        ).read_text(encoding="utf-8")
        thresholds_tsx = (
            ROOT / "frontend-modern/src/components/Alerts/ThresholdsTable.tsx"
        ).read_text(encoding="utf-8")
        collapsible_tsx = (
            ROOT
            / "frontend-modern/src/components/Alerts/Thresholds/sections/CollapsibleSection.tsx"
        ).read_text(encoding="utf-8")
        mobile_table_tsx = (
            ROOT / "frontend-modern/src/components/Alerts/AlertResourceTableMobile.tsx"
        ).read_text(encoding="utf-8")

        for source_name, content, token in (
            ("ApprovalSection.tsx", approval_tsx, "Could not load the proposed action."),
            ("RunToolCallTrace.tsx", trace_tsx, "Could not load tool calls."),
            (
                "InvestigationSection.tsx",
                investigation_tsx,
                "Could not load investigation history.",
            ),
            (
                "InvestigationSection.tsx",
                investigation_tsx,
                "setCooldownUntil(Date.now() + 60000);",
            ),
            ("PatrolObjectivesPanel.tsx", objectives_tsx, "Confirm delete"),
            ("PatrolIntelligenceBanners.tsx", banners_tsx, "Retry"),
            ("RunHistoryEntry.tsx", run_entry_tsx, "useRelativeTimeNow"),
            ("ThresholdsTable.tsx", thresholds_tsx, "Reset filters"),
            ("CollapsibleSection.tsx", collapsible_tsx, "Reset filters"),
            ("AlertResourceTableMobile.tsx", mobile_table_tsx, "Reset filters"),
        ):
            with self.subTest(source=source_name, token=token):
                self.assertIn(token, content)

        for doc_token in (
            "`Could not load investigation history.`",
            "`Could not load the proposed action.`",
            "`Could not load tool calls.`",
            "**Re-investigate** reappears automatically once its 60-second cooldown elapses without reloading the page",
            "**Confirm delete** / **Cancel**",
            "`metrics.db` persistence writes stay stalled for 3 minutes (bounded 45-second write transactions, accompanied independently by the in-app `metrics-persistence` warning alert evaluated every 30 seconds).",
            "[Metrics History](METRICS_HISTORY.md)",
            "[Detect when Pulse cannot alert](AVAILABILITY.md#detect-when-pulse-cannot-alert)",
            "**Filter recovery and empty states:**",
            "**Reset filters** button in both the page-level filtered empty state and individual desktop or mobile card sections",
        ):
            with self.subTest(doc="OPERATIONAL_TRUST.md", token=doc_token):
                self.assertIn(doc_token, doc)

    def test_operational_trust_locked_container_update_pill_matches_runtime(self):
        doc = normalized(TRUST_DOC)
        badge_model = (
            ROOT / "frontend-modern/src/components/shared/containerUpdateBadgeModel.ts"
        ).read_text(encoding="utf-8")
        badge_tsx = (
            ROOT / "frontend-modern/src/components/shared/ContainerUpdateBadge.tsx"
        ).read_text(encoding="utf-8")
        docs_links = (
            ROOT / "frontend-modern/src/utils/docsLinks.ts"
        ).read_text(encoding="utf-8")

        for source_name, content, token in (
            ("containerUpdateBadgeModel.ts", badge_model, "isCommandChannelOfflineUpdateRefusal"),
            ("containerUpdateBadgeModel.ts", badge_model, "reasonCode === 'command_agent_disconnected'"),
            (
                "containerUpdateBadgeModel.ts",
                badge_model,
                "Command channel to ${host} is offline. Open Help for the connection checks.",
            ),
            (
                "containerUpdateBadgeModel.ts",
                badge_model,
                "Update available. Click to enable remote commands on ${host}.",
            ),
            (
                "containerUpdateBadgeModel.ts",
                badge_model,
                "Update available. Remote commands are off on ${host}.",
            ),
            ("ContainerUpdateBadge.tsx", badge_tsx, "when={state.isCommandChannelOffline()}"),
            ("ContainerUpdateBadge.tsx", badge_tsx, "href={DOCKER_COMMAND_CHANNEL_OFFLINE_DOC_URL}"),
            (
                "docsLinks.ts",
                docs_links,
                "DOCKER_COMMAND_CHANNEL_OFFLINE_DOC_URL = `${getShippedDocUrl('DOCKER.md')}#command-agent-is-not-connected`",
            ),
        ):
            with self.subTest(source=source_name, token=token):
                self.assertIn(token, content)

        for doc_token in (
            "`command_agent_disconnected`",
            "[Command agent is not connected](DOCKER.md#command-agent-is-not-connected)",
            "`Update available. Command channel to <host> is offline. Open Help for the connection checks.`",
            "`Update available. Click to enable remote commands on <host>.`",
            "`Update available. Remote commands are off on <host>.`",
            "passive locked **Update** badge displaying the refusal reason",
        ):
            with self.subTest(doc="OPERATIONAL_TRUST.md", token=doc_token):
                self.assertIn(doc_token, doc)

    def test_operational_trust_documents_muted_resource_mode_and_restore_controls(self) -> None:
        alert_panel = (
            ROOT / "frontend-modern/src/features/alerts/AlertIntentPolicyPanel.tsx"
        ).read_text(encoding="utf-8")
        pbs_table = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxBackupServersTable.tsx"
        ).read_text(encoding="utf-8")
        operator_state = (
            ROOT / "frontend-modern/src/api/resourceOperatorState.ts"
        ).read_text(encoding="utf-8")
        doc = TRUST_DOC.read_text(encoding="utf-8")
        shipped = TRUST_SHIPPED.read_text(encoding="utf-8")

        self.assertEqual(doc, shipped)

        for source_name, content, token in (
            (
                "AlertIntentPolicyPanel.tsx",
                alert_panel,
                "Resource monitoring mode: {summary().badgeLabel}",
            ),
            (
                "AlertIntentPolicyPanel.tsx",
                alert_panel,
                "Resume normal monitoring",
            ),
            (
                "AlertIntentPolicyPanel.tsx",
                alert_panel,
                "Operator state override",
            ),
            (
                "ProxmoxBackupServersTable.tsx",
                pbs_table,
                "Resume monitoring",
            ),
            (
                "resourceOperatorState.ts",
                operator_state,
                "badgeLabel: 'Alerts muted'",
            ),
            (
                "resourceOperatorState.ts",
                operator_state,
                "badgeLabel: 'Expected offline'",
            ),
            (
                "resourceOperatorState.ts",
                operator_state,
                "badgeLabel: 'Retired'",
            ),
        ):
            with self.subTest(source=source_name, token=token):
                self.assertIn(token, content)

        for doc_token in (
            "**Resource monitoring mode:**",
            "**Alerts muted**",
            "**Expected offline**",
            "**Retired**",
            "**Operator state override**",
            "**Resume normal monitoring**",
            "**Proxmox → Backups → Backup servers**",
            "**Resume monitoring**",
            "restoring **Active**",
        ):
            with self.subTest(doc="OPERATIONAL_TRUST.md", token=doc_token):
                self.assertIn(doc_token, doc)

    def test_operational_trust_actions_and_alerts_ui_scope_gating_match_frontend(self):
        doc = normalized(TRUST_DOC)
        actions_tsx = (ROOT / "frontend-modern/src/pages/Actions.tsx").read_text(encoding="utf-8")
        caps_ts = (ROOT / "frontend-modern/src/stores/sessionSettingsCapabilities.ts").read_text(encoding="utf-8")
        overview_tsx = (ROOT / "frontend-modern/src/features/alerts/OverviewTab.tsx").read_text(encoding="utf-8")
        health_card_tsx = (ROOT / "frontend-modern/src/features/alerts/AlertDeliveryHealthCard.tsx").read_text(encoding="utf-8")

        for source_name, content, marker in (
            ("Actions.tsx", actions_tsx, "sessionCanApproveActions"),
            ("Actions.tsx", actions_tsx, "sessionCanDiscoverNodes"),
            ("Actions.tsx", actions_tsx, "Action review requires approval access"),
            ("sessionSettingsCapabilities.ts", caps_ts, "export function sessionCanAccessAlertConfiguration()"),
            ("sessionSettingsCapabilities.ts", caps_ts, "export function sessionCanReadNotificationHealth()"),
            ("sessionSettingsCapabilities.ts", caps_ts, "export function sessionCanManageNotificationQueue()"),
            ("OverviewTab.tsx", overview_tsx, "sessionCanReadNotificationHealth"),
            ("AlertDeliveryHealthCard.tsx", health_card_tsx, "sessionCanManageNotificationQueue"),
        ):
            with self.subTest(source=source_name, marker=marker):
                self.assertIn(marker, content)

        for doc_token in (
            "**Configuration tabs, delivery health, and queue recovery access:**",
            "The **Notifications** tab and destination links (**Review delivery activity**, **Set up where alerts go**, **Manage destinations**) require an organization-manager or instance-administrator browser session (or an API token with `settings:read` or `*`) and are hidden in read-only sessions",
            "The **Thresholds** and **Schedule** tabs, **Send notifications**, **Turn on delivery**, and **Clear All History** follow alert-policy write authority (`settingsCapabilities.alertPolicyWrite`)",
            "non-admin RBAC alert operators edit thresholds and schedules through `PUT /api/alerts/config` without reading `/api/notifications/*` while existing escalation targets remain preserved",
            "**Alerts → Overview** skips `GET /api/notifications/health` probes for sessions without notification-health access",
            "queue-level **Retry retained deliveries** and **Dismiss retained failures** controls require an instance administrator (or an API token with `settings:write` or `*`) rather than an organization-scoped manager",
            "In the **Actions** (`/actions`) UI, browser sessions without action approval access",
            "**Action review requires approval access**",
            "Patrol watch-only autonomy checks (`/api/ai/patrol/autonomy`) additionally require administrator `settings:write` authority",
        ):
            with self.subTest(doc="OPERATIONAL_TRUST.md", token=doc_token):
                self.assertIn(doc_token, doc)

        multi_tenant_doc = normalized(ROOT / "docs/MULTI_TENANT.md")
        self.assertIn(
            "`settingsCapabilities.alertPolicyWrite` (`PUT /api/alerts/config`, **Thresholds** and **Schedule** tabs, **Send notifications**, **Turn on delivery**, and **Clear All History**)",
            multi_tenant_doc,
        )

    def test_operational_trust_patrol_and_operator_remediation_scope_gating_match_frontend(self):
        doc = normalized(TRUST_DOC)
        patrol_access_ts = (
            ROOT / "frontend-modern/src/features/patrol/patrolSessionAccess.ts"
        ).read_text(encoding="utf-8")
        session_caps_ts = (
            ROOT / "frontend-modern/src/stores/sessionCapabilities.ts"
        ).read_text(encoding="utf-8")
        findings_panel_tsx = (
            ROOT / "frontend-modern/src/components/AI/FindingsPanel.tsx"
        ).read_text(encoding="utf-8")
        approval_tsx = (
            ROOT / "frontend-modern/src/components/patrol/ApprovalSection.tsx"
        ).read_text(encoding="utf-8")
        investigation_tsx = (
            ROOT / "frontend-modern/src/components/patrol/InvestigationSection.tsx"
        ).read_text(encoding="utf-8")
        caps_ts = (
            ROOT / "frontend-modern/src/stores/sessionSettingsCapabilities.ts"
        ).read_text(encoding="utf-8")
        operator_state_tsx = (
            ROOT / "frontend-modern/src/components/Infrastructure/ResourceOperatorStateSection.tsx"
        ).read_text(encoding="utf-8")
        apt_checks_tsx = (ROOT / "frontend-modern/src/components/AptChecks.tsx").read_text(
            encoding="utf-8"
        )
        outdated_agent_tsx = (
            ROOT / "frontend-modern/src/features/platformPage/PlatformOutdatedAgentNotice.tsx"
        ).read_text(encoding="utf-8")
        outdated_sensor_tsx = (
            ROOT / "frontend-modern/src/features/platformPage/PlatformOutdatedSensorSetupNotice.tsx"
        ).read_text(encoding="utf-8")

        for source_name, content, marker in (
            ("sessionCapabilities.ts", session_caps_ts, "export function sessionCanExecuteAI()"),
            ("patrolSessionAccess.ts", patrol_access_ts, "export function sessionCanReadPatrolSettings()"),
            ("patrolSessionAccess.ts", patrol_access_ts, "export function sessionCanOpenPatrolSettingsLinks()"),
            ("patrolSessionAccess.ts", patrol_access_ts, "export function sessionCanManagePatrolSettings()"),
            ("patrolSessionAccess.ts", patrol_access_ts, "export function sessionCanTriggerPatrolRun()"),
            ("patrolSessionAccess.ts", patrol_access_ts, "export function sessionCanManagePatrolObjectives()"),
            ("patrolSessionAccess.ts", patrol_access_ts, "export function sessionCanManagePatrolSuppressionRules()"),
            ("patrolSessionAccess.ts", patrol_access_ts, "export function sessionCanTriagePatrolFindings()"),
            ("patrolSessionAccess.ts", patrol_access_ts, "export function sessionCanWritePatrolFindingNotes()"),
            ("patrolSessionAccess.ts", patrol_access_ts, "export function sessionCanInvestigatePatrolFindings()"),
            ("patrolSessionAccess.ts", patrol_access_ts, "export function sessionCanActOnPatrolActions()"),
            ("patrolSessionAccess.ts", patrol_access_ts, "export function sessionCanOpenInfrastructureFromPatrol()"),
            ("FindingsPanel.tsx", findings_panel_tsx, "sessionCanTriagePatrolFindings"),
            ("FindingsPanel.tsx", findings_panel_tsx, "sessionCanWritePatrolFindingNotes"),
            ("FindingsPanel.tsx", findings_panel_tsx, "sessionCanInvestigatePatrolFindings"),
            ("FindingsPanel.tsx", findings_panel_tsx, "Copy summary"),
            ("ApprovalSection.tsx", approval_tsx, "sessionCanActOnPatrolActions"),
            ("ApprovalSection.tsx", approval_tsx, "return 'View action';"),
            ("InvestigationSection.tsx", investigation_tsx, "sessionCanInvestigatePatrolFindings"),
            ("InvestigationSection.tsx", investigation_tsx, "sessionCanOpenInfrastructureFromPatrol"),
            ("sessionSettingsCapabilities.ts", caps_ts, "export function sessionCanEditOperatorStateRemediation()"),
            ("ResourceOperatorStateSection.tsx", operator_state_tsx, "sessionCanEditOperatorStateRemediation"),
            ("ResourceOperatorStateSection.tsx", operator_state_tsx, "operator-state-remediation-readonly-notice"),
            ("AptChecks.tsx", apt_checks_tsx, "sessionCanReadInfrastructureSettings"),
            ("PlatformOutdatedAgentNotice.tsx", outdated_agent_tsx, "sessionCanReadInfrastructureSettings"),
            ("PlatformOutdatedSensorSetupNotice.tsx", outdated_sensor_tsx, "sessionCanReadInfrastructureSettings"),
        ):
            with self.subTest(source=source_name, marker=marker):
                self.assertIn(marker, content)

        for doc_token in (
            "Across **Patrol** (`/patrol`, `/patrol/protection`, and `/patrol/activity`)",
            "`settingsCapabilities.pulseIntelligenceRead`",
            "**Check Patrol model**",
            "`settingsCapabilities.patrolRun`",
            "Triaging Patrol findings",
            "replaced by a direct **Copy summary** button",
            "Adding or editing finding notes (**Add Note**, **Edit note**, and the optional dismissal note field)",
            "**Investigate**, **Re-investigate**",
            "creating, editing, or deleting Patrol objectives (`/api/ai/patrol/objectives`)",
            "Creating (**Create rule from this**) or removing manual Patrol suppression rules (`POST /api/ai/patrol/suppressions`, `DELETE /api/ai/patrol/suppressions/{id}`)",
            "the review button shows **View action** instead of **Review and approve** or **Review and run**",
            "the install-command link in Patrol's commands-off diagnosis notice",
            "shared platform health notices (outdated agent, outdated sensor setup, and APT upgrade notices)",
            "In a resource's **Manage** tab (`PUT`/`DELETE /api/resources/{id}/operator-state`), browser and proxy sessions require `settingsCapabilities.actionApprove`",
            "**Lifecycle**, **Never auto-remediate**, or **Automatic action limits**, or to use **Clear all overrides**",
            "can still update monitoring mode, priority, notes, and maintenance windows cleanly",
        ):
            with self.subTest(doc="OPERATIONAL_TRUST.md", token=doc_token):
                self.assertIn(doc_token, doc)

        rbac_doc_path = ROOT / "docs/RBAC.md"
        rbac_shipped_path = ROOT / "frontend-modern/public/docs/RBAC.md"
        self.assertEqual(
            rbac_doc_path.read_bytes(),
            rbac_shipped_path.read_bytes(),
            "mirror drift for RBAC.md",
        )
        rbac_doc = normalized(rbac_doc_path)
        for doc_token in (
            "**Patrol & shared platform health notices:**",
            "`settingsCapabilities.pulseIntelligenceRead`",
            "**Check Patrol model**",
            "`settingsCapabilities.patrolRun`",
            "replacing **Finding options** with a direct **Copy summary** button",
            "proposed-action review buttons labeled **View action**",
            "**Create rule from this**",
            "`settingsCapabilities.infrastructureRead`",
            "shared platform health notices (outdated agent, outdated sensor setup, and APT upgrade notices)",
            "**Resource Manage tab:**",
            "browser and proxy sessions require `settingsCapabilities.actionApprove`",
            "**Lifecycle**, **Never auto-remediate**, or **Automatic action limits**, or to use **Clear all overrides**",
        ):
            with self.subTest(doc="RBAC.md", token=doc_token):
                self.assertIn(doc_token, rbac_doc)

        unified_doc = normalized(UNIFIED_DOC)
        for doc_token in (
            "remediation authority (`settingsCapabilities.actionApprove` for browser and proxy sessions, or `monitoring:write` / `*` for API tokens)",
            "Non-admin browser and proxy sessions without `settingsCapabilities.actionApprove` keep truthful readback of **Lifecycle**, **Never auto-remediate**, and **Automatic action limits**",
            "cannot use **Clear all overrides** while any of those remediation fields is non-default",
            "can still update monitoring mode, priority, notes, and maintenance windows cleanly",
        ):
            with self.subTest(doc="UNIFIED_RESOURCES.md", token=doc_token):
                self.assertIn(doc_token, unified_doc)


if __name__ == "__main__":
    unittest.main()
