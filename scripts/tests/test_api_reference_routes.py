#!/usr/bin/env python3
"""Keep docs/API.md aligned with the routes and scopes the server registers.

Static checks only: no server, credentials or network. Each check reads the
reference and a router or handler source file, so drift in either direction
fails here instead of surfacing as a support question.
"""

from __future__ import annotations

from pathlib import Path
import json
import re
import unittest


ROOT = Path(__file__).resolve().parents[2]
DOC = ROOT / "docs/API.md"
SCOPES = ROOT / "pkg/auth/scopes.go"

SCOPE_TOKEN = re.compile(r"`([a-z]+(?::[a-z]+)+)`")
ROUTE_LINE = re.compile(r"`(?:GET|POST|PUT|PATCH|DELETE)(?:/(?:GET|POST|PUT|PATCH|DELETE))* /api/")


def read(path: str | Path) -> str:
    return (ROOT / path).read_text(encoding="utf-8") if isinstance(path, str) else path.read_text(encoding="utf-8")


def known_scopes(text: str) -> set[str]:
    return set(re.findall(r'Scope\w+\s*=\s*"([^"]+)"', text))


def unknown_scopes_in_reference(doc: str, scopes: set[str]) -> list[str]:
    """Scope-looking tokens on route lines that no code constant defines.

    Only tokens whose first segment is a real scope family are judged, so a
    request value such as `provider:model` is not mistaken for a scope.
    """
    families = {scope.split(":")[0] for scope in scopes}
    unknown: list[str] = []
    for line in doc.splitlines():
        if not ROUTE_LINE.search(line):
            continue
        for token in SCOPE_TOKEN.findall(line):
            if token.split(":")[0] in families and token not in scopes:
                unknown.append(f"{token} in: {line.strip()[:100]}")
    return unknown


def missing_anchors(pairs: list[tuple[str, str, str]], doc: str, sources: dict[str, str]) -> list[str]:
    """Each pair is (text the reference must contain, source file, text the code must contain)."""
    failures: list[str] = []
    for doc_text, source, code_text in pairs:
        if doc_text not in doc:
            failures.append(f"reference lacks: {doc_text}")
        if code_text not in sources[source]:
            failures.append(f"{source} lacks: {code_text}")
    return failures


# (reference text, source file, code text). Routes this guide documents on the
# strength of the registration or handler named here.
ROUTE_ANCHORS = [
    ("`GET /api/ai/patrol/runs/{id}` (`ai:execute`)",
     "internal/api/router_routes_ai_relay.go",
     'r.mux.HandleFunc("/api/ai/patrol/runs/", RequireAuth(r.config, RequireScope(config.ScopeAIExecute,'),
    ("`POST /api/availability-history` (`monitoring:read`)",
     "internal/api/router_routes_monitoring.go",
     'r.mux.HandleFunc("/api/availability-history", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead,'),
    ("`POST /api/agents/agent/{agent_id}/allow-reenroll` (admin, `settings:write`)",
     "internal/api/router_routes_registration.go",
     'strings.HasSuffix(req.URL.Path, "/allow-reenroll")'),
    ("`PUT /api/truenas/connections/{id}` (admin, `settings:write`)",
     "internal/api/router_routes_registration.go",
     "update:  r.trueNASHandlers.HandleUpdate,"),
    ("`POST /api/truenas/connections/{id}/test` (admin, `settings:write`)",
     "internal/api/router_routes_registration.go",
     "test:    r.trueNASHandlers.HandleTestSavedConnection,"),
    # Every profile route is wrapped once, for all methods, including GET.
    ("Token callers also need `settings:write` on every profile route, including GET requests",
     "internal/api/router_routes_registration.go",
     'r.mux.Handle("/api/admin/profiles/", RequireOrgAdmin(r.config, RequireScope(config.ScopeSettingsWrite,'),
    # Everything other than GET or HEAD on the /api/resources/ prefix needs the write scope.
    ("`POST /api/resources/{id}/link` (`monitoring:write`)",
     "internal/api/router_routes_monitoring.go",
     "if req.Method != http.MethodGet && req.Method != http.MethodHead {\n\t\t\tscope = config.ScopeMonitoringWrite"),
    ("`POST /api/resources/{id}/unlink` (`monitoring:write`)",
     "internal/api/router_routes_monitoring.go",
     "if req.Method != http.MethodGet && req.Method != http.MethodHead {\n\t\t\tscope = config.ScopeMonitoringWrite"),
    ("`POST /api/resources/{id}/report-merge` (`monitoring:write`)",
     "internal/api/router_routes_monitoring.go",
     "if req.Method != http.MethodGet && req.Method != http.MethodHead {\n\t\t\tscope = config.ScopeMonitoringWrite"),
    # Regeneration replaces the whole inventory, so a token caller must be instance-wide.
    ("An API token may call this only if it has full-access\nscope (`*`), has no expiry and is not bound to a non-default organization",
     "internal/api/security_setup_fix.go",
     "!tokenHasInstanceWideAuthority(callerToken)"),
    ("`POST /api/agents/agent/uninstall` (`agent:report` token, or an admin session)",
     "internal/api/router_routes_registration.go",
     "RequireOrgAdmin(r.config, RequireScope(config.ScopeAgentReport, r.unifiedAgentHandlers.HandleUninstall))"),
    ("API-token callers also need the `ai:execute` scope for AI narration.",
     "internal/api/metrics_reporting_handlers.go",
     "if !reportCallerMayUseAI(ctx) {\n\t\treturn nil, nil, h.resolveExistingFindings(ctx)"),
    ("AI narration of the fleet summary follows the same rule as single reports",
     "internal/api/metrics_reporting_handlers.go",
     "_, fleetNarrator, findings := h.resolveNarrator(ctx)"),
    ("API-token callers manage only the tokens in their own organizations",
     "internal/api/security_tokens.go",
     "if !callerTokenMayManage(callerToken, &record) {"),
    ("`POST /api/security/tokens/<id>/rotate`",
     "internal/api/router_routes_auth_security.go",
     "r.handleRotateAPIToken(w, req)"),
    ("from an API token needs an instance-wide full-access token",
     "internal/api/security_setup_fix.go",
     "API token without instance-wide authority attempted quick security setup"),
    ("`PUT /api/notifications/email` (admin, `settings:write`)",
     "internal/api/alerting/notifications.go",
     'case path == "/email" && r.Method == http.MethodPut:\n\t\tdispatch(config.ScopeSettingsWrite, h.UpdateEmailConfig)'),
    ("`POST /api/updates/rollback` (`settings:write`)",
     "internal/api/router_routes_registration.go",
     'r.mux.HandleFunc("/api/updates/rollback", RequireAdmin(r.config, RequireScope(config.ScopeSettingsWrite, updateHandlers.HandleRollbackUpdate)))'),
    ("`GET /api/updates/release-notes` (authenticated, `monitoring:read`)",
     "internal/api/router_routes_registration.go",
     'r.mux.HandleFunc("/api/updates/release-notes", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead, updateHandlers.HandleGetReleaseNotes)))'),
    ("`GET /api/updates/release-notes/assets/{tag}/{name}` (authenticated, `monitoring:read`)",
     "internal/api/router_routes_registration.go",
     'r.mux.HandleFunc("/api/updates/release-notes/assets/", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead, updateHandlers.HandleGetReleaseNoteImage)))'),
    ("`POST /api/auto-unregister`",
     "internal/api/router_routes_registration.go",
     'r.mux.HandleFunc("/api/auto-unregister", r.configHandlers.HandleAutoUnregister)'),
    ("`GET /api/agent/capabilities`",
     "internal/api/router_routes_monitoring.go",
     'r.mux.HandleFunc("/api/agent/capabilities", HandleAgentCapabilitiesManifest)'),
    ("`GET /api/config` (authenticated, `monitoring:read`)",
     "internal/api/router_routes_registration.go",
     'r.mux.HandleFunc("/api/config", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead, r.handleConfig)))'),
    ("`GET /simple-stats` (authenticated)",
     "internal/api/router_routes_auth_security.go",
     'r.mux.HandleFunc("/simple-stats", RequireAuth(r.config, r.handleSimpleStats))'),
    ("`GET /api/system/settings` (instance admin, `settings:read`)",
     "internal/api/router_routes_registration.go",
     'r.mux.HandleFunc("/api/system/settings", RequireAdmin(r.config, RequireScope(config.ScopeSettingsRead, r.systemSettingsHandler.HandleGetSystemSettings)))'),
    ("`POST /api/system/settings/update` (instance admin, `settings:write`)",
     "internal/api/router_routes_registration.go",
     'r.mux.HandleFunc("/api/system/settings/update", RequireAdmin(r.config, RequireScope(config.ScopeSettingsWrite, r.systemSettingsHandler.HandleUpdateSystemSettings)))'),
    ("`GET /api/config/system` (instance admin, `settings:read`)",
     "internal/api/router_routes_registration.go",
     'r.mux.HandleFunc("/api/config/system", func(w http.ResponseWriter, req *http.Request) {'),
    ("`GET /api/system/mock-mode` (instance admin, `settings:read`)",
     "internal/api/router_routes_registration.go",
     'RequireAdmin(r.config, RequireScope(config.ScopeSettingsRead, r.configHandlers.HandleGetMockMode))(w, req)'),
    ("`POST /api/system/mock-mode` (instance admin, `settings:write`)",
     "internal/api/router_routes_registration.go",
     'RequireAdmin(r.config, RequireScope(config.ScopeSettingsWrite, r.configHandlers.HandleUpdateMockMode))(w, req)'),
    ("`POST /api/truenas/connections/preview` and `POST /api/truenas/connections/{id}/preview` (admin, `settings:write`)",
     "internal/api/router_routes_registration.go",
     'r.mux.HandleFunc("/api/truenas/connections/preview", func(w http.ResponseWriter, req *http.Request) {'),
    ("`GET /api/onboarding/qr` (admin session, or token with `relay:mobile:access` or `settings:read`, Relay+)",
     "internal/api/router_routes_ai_relay.go",
     'r.mux.HandleFunc("GET /api/onboarding/qr", RequireAuth(r.config, requireRelayMobileRuntimeRoute(relayMobileRouteOnboardingQR,'),
    ("`POST /api/onboarding/validate` (admin session, or token with `relay:mobile:access` or `settings:read`, Relay+)",
     "internal/api/router_routes_ai_relay.go",
     'r.mux.HandleFunc("POST /api/onboarding/validate", RequireAuth(r.config, requireRelayMobileRuntimeRoute(relayMobileRouteOnboardingValidate,'),
    ("`GET /api/onboarding/deep-link` (admin session, or token with `relay:mobile:access` or `settings:read`, Relay+)",
     "internal/api/router_routes_ai_relay.go",
     'r.mux.HandleFunc("GET /api/onboarding/deep-link", RequireAuth(r.config, requireRelayMobileRuntimeRoute(relayMobileRouteOnboardingDeepLink,'),
    ("`GET /api/ai/patrol/autonomy` (instance admin, `settings:write`)",
     "internal/api/router_routes_ai_relay.go",
     'r.mux.HandleFunc("/api/ai/patrol/autonomy", RequireAdmin(r.config, RequireScope(config.ScopeSettingsWrite,'),
    ("`POST /api/ai/test` (instance admin, `settings:write`, settings write permission)",
     "internal/api/router_routes_ai_relay.go",
     'r.mux.HandleFunc("/api/ai/test", RequirePermission(r.config, r.authorizer, auth.ActionWrite, auth.ResourceSettings, RequireScope(config.ScopeSettingsWrite, r.aiSettingsHandler.HandleTestAIConnection)))'),
    ("`POST /api/ai/test/{provider}` (instance admin, `settings:write`, settings write permission)",
     "internal/api/router_routes_ai_relay.go",
     'r.mux.HandleFunc("/api/ai/test/{provider}", RequirePermission(r.config, r.authorizer, auth.ActionWrite, auth.ResourceSettings, RequireScope(config.ScopeSettingsWrite, r.aiSettingsHandler.HandleTestProvider)))'),
    ("`POST /api/ai/patrol/preflight` (instance admin, `settings:write`, settings write permission)",
     "internal/api/router_routes_ai_relay.go",
     'r.mux.HandleFunc("/api/ai/patrol/preflight", RequirePermission(r.config, r.authorizer, auth.ActionWrite, auth.ResourceSettings, RequireScope(config.ScopeSettingsWrite,'),
    ("`POST /api/ai/patrol/readiness` (instance admin, `settings:write`, settings write permission)",
     "internal/api/router_routes_ai_relay.go",
     'r.mux.HandleFunc("/api/ai/patrol/readiness", RequirePermission(r.config, r.authorizer, auth.ActionWrite, auth.ResourceSettings, RequireScope(config.ScopeSettingsWrite,'),
    ("`GET /api/ai/debug/context` (instance admin, `settings:read`)",
     "internal/api/router_routes_ai_relay.go",
     'r.mux.HandleFunc("/api/ai/debug/context", RequireAdmin(r.config, RequireScope(config.ScopeSettingsRead, r.aiSettingsHandler.HandleDebugContext)))'),
    ("`GET /api/ai/cost/summary` (instance admin, `settings:read`)",
     "internal/api/router_routes_ai_relay.go",
     'r.mux.HandleFunc("/api/ai/cost/summary", RequireAuth(r.config, RequireScope(config.ScopeSettingsRead, func(w http.ResponseWriter, req *http.Request) {'),
    ("`POST /api/ai/cost/reset` (instance admin, `settings:write`)",
     "internal/api/router_routes_ai_relay.go",
     'r.mux.HandleFunc("/api/ai/cost/reset", RequireAdmin(r.config, RequireScope(config.ScopeSettingsWrite, r.aiSettingsHandler.HandleResetAICostHistory)))'),
    ("`GET /api/ai/cost/export` (instance admin, `settings:read`)",
     "internal/api/router_routes_ai_relay.go",
     'r.mux.HandleFunc("/api/ai/cost/export", RequireAdmin(r.config, RequireScope(config.ScopeSettingsRead, r.aiSettingsHandler.HandleExportAICostHistory)))'),
    ("`POST /api/agents/agent/report` (`agent:report` token, or org admin session)",
     "internal/api/router_routes_registration.go",
     'r.mux.HandleFunc("/api/agents/agent/report", RequireOrgAdmin(r.config, RequireScope(config.ScopeAgentReport, r.unifiedAgentHandlers.HandleReport)))'),
    ("`POST /api/agents/docker/report` (`docker:report` token, or org admin session)",
     "internal/api/router_routes_registration.go",
     'r.mux.HandleFunc("/api/agents/docker/report", RequireOrgAdmin(r.config, RequireScope(config.ScopeDockerReport, r.dockerAgentHandlers.HandleReport)))'),
    ("`POST /api/agents/kubernetes/report` (`kubernetes:report` token, or org admin session)",
     "internal/api/router_routes_registration.go",
     'r.mux.HandleFunc("/api/agents/kubernetes/report", RequireOrgAdmin(r.config, RequireScope(config.ScopeKubernetesReport, r.kubernetesAgentHandlers.HandleReport)))'),
    ("`GET /ws` (authenticated, `monitoring:read`)",
     "internal/api/router.go",
     "if !ensureScope(w, req, config.ScopeMonitoringRead) {"),
    ("`POST /api/connections/probe` (organization admin, `settings:write`)",
     "internal/api/router_routes_registration.go",
     "RequireOrgAdmin(r.config, RequireScope(config.ScopeSettingsWrite, r.connectionsHandlers.HandleProbe))"),
    ("`GET /api/runtime/inventory-sources` (authenticated, `monitoring:read`)",
     "internal/api/router_routes_registration.go",
     'r.mux.HandleFunc("GET /api/runtime/inventory-sources", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead,'),
    ("`GET /api/runtime/display` (authenticated, `monitoring:read`)",
     "internal/api/router_routes_registration.go",
     'r.mux.HandleFunc("/api/runtime/display", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead, r.systemSettingsHandler.HandleGetRuntimeDisplay)))'),
    ("`GET /api/system/settings/telemetry-preview` (instance admin, `settings:read`)",
     "internal/api/router_routes_registration.go",
     'r.mux.HandleFunc("/api/system/settings/telemetry-preview", RequireAdmin(r.config, RequireScope(config.ScopeSettingsRead, r.systemSettingsHandler.HandleGetTelemetryPreview)))'),
    ("`POST /api/system/settings/telemetry-reset-id` (instance admin, `settings:write`)",
     "internal/api/router_routes_registration.go",
     'r.mux.HandleFunc("/api/system/settings/telemetry-reset-id", RequireAdmin(r.config, RequireScope(config.ScopeSettingsWrite, r.systemSettingsHandler.HandleResetTelemetryID)))'),
    ("`GET /api/license/monitored-system-ledger`:",
     "internal/api/router_routes_licensing.go",
     'r.mux.HandleFunc("GET /api/license/monitored-system-ledger", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead, r.handleMonitoredSystemLedger)))'),
    ("`POST /api/license/monitored-system-ledger/preview`:",
     "internal/api/router_routes_licensing.go",
     'r.mux.HandleFunc("POST /api/license/monitored-system-ledger/preview", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead, r.handleMonitoredSystemLedgerPreview)))'),
    ("`POST /api/license/monitored-system-ledger/explain`:",
     "internal/api/router_routes_licensing.go",
     'r.mux.HandleFunc("POST /api/license/monitored-system-ledger/explain", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead, r.handleMonitoredSystemLedgerExplain)))'),
    ("### Monitored System Ledger (Authenticated, `monitoring:read`)",
     "internal/api/router_routes_licensing.go",
     'r.mux.HandleFunc("GET /api/license/monitored-system-ledger", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead,'),
    ("### License Status (Admin, `settings:read`)",
     "internal/api/router_routes_licensing.go",
     'r.mux.HandleFunc("/api/license/status", RequireAdmin(r.config, RequireScope(config.ScopeSettingsRead, r.licenseHandlers.HandleLicenseStatus)))'),
    ("- API tokens without `settings:read` still receive the plan, capabilities, limits and trial state from `GET /api/license/entitlements`, but the licensee fields are omitted",
     "internal/api/subscription_entitlements.go",
     "if token := getAPITokenRecordFromRequest(r); token != nil && !token.HasScope(config.ScopeSettingsRead) {"),
]


class APIReferenceRoutesTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        cls.doc = read(DOC)
        cls.scopes = known_scopes(read(SCOPES))
        cls.sources = {source: read(source) for _, source, _ in ROUTE_ANCHORS}

    def test_scope_catalogue_was_parsed(self) -> None:
        for scope in ("monitoring:read", "settings:write", "ai:execute", "audit:read"):
            self.assertIn(scope, self.scopes)

    def test_every_scope_named_on_a_route_line_exists_in_code(self) -> None:
        self.assertEqual(unknown_scopes_in_reference(self.doc, self.scopes), [])

    def test_documented_routes_match_their_registration(self) -> None:
        self.assertEqual(missing_anchors(ROUTE_ANCHORS, self.doc, self.sources), [])

    def test_retired_remediation_routes_say_so(self) -> None:
        for route in ("approve", "execute", "rollback"):
            line = next(l for l in self.doc.splitlines() if l.startswith(f"- `POST /api/ai/remediation/{route}`"))
            self.assertIn("410 Gone", line, route)
            self.assertIn("command_remediation_retired", line, route)

    def test_patrol_routes_documented_without_a_paid_label_have_no_licence_wrapper(self) -> None:
        # Patrol and managing its findings are free; only governed fixes are Pro.
        router = read("internal/api/router_routes_ai_relay.go")
        for name in ("stream", "run", "acknowledge", "snooze", "suppress", "suppressions", "dismissed"):
            route = f"/api/ai/patrol/{name}"
            bullets = [line for line in self.doc.splitlines()
                       if re.match(r"- `(?:GET|POST|DELETE) %s(?:/\{id\})?`" % re.escape(route), line)]
            self.assertTrue(bullets, route)
            for bullet in bullets:
                self.assertNotIn("Pro", bullet)
            start = router.index(f'HandleFunc("{route}"')
            following = router.find("r.mux.Handle", start + 10)
            registration = router[start:following if following != -1 else start + 900]
            self.assertNotIn("RequireLicenseFeature", registration, route)

    def test_reapprove_is_documented_as_retired(self) -> None:
        entry = self.doc.split("`POST /api/ai/findings/{id}/reapprove`", 1)[1].split("\n\n", 1)[0]
        for text in ("retired", "410 Gone", "command_fix_retired"):
            self.assertIn(text, entry)

    def test_validate_token_is_not_filed_under_the_licensed_audit_log(self) -> None:
        audit = self.doc.split("## 🧾 Audit Log (Pro)", 1)[1].split("\n## ", 1)[0]
        self.assertNotIn("/api/security/validate-token", audit)
        self.assertIn("/api/security/validate-token", self.doc)

    def test_token_create_explains_scope_defaults_without_widening_the_example(self) -> None:
        create = self.doc.split("### Create API Token\n", 1)[1].split("### Edit API Token\n", 1)[0]
        prose = " ".join(create.split())
        self.assertIn("Missing/`null` `scopes` requests full access (`*`)", prose)
        self.assertIn("`[]` returns `400`", prose)
        example = re.search(r"```json\n(.*?)\n```", create, re.S)
        self.assertIsNotNone(example)
        self.assertEqual(json.loads(example.group(1))["scopes"], ["monitoring:read"])
        # These are Create defaults, not PATCH defaults or an authority bypass.
        handler = read("internal/api/security_tokens.go")
        self.assertIn("if raw == nil {\n\t\treturn []string{config.ScopeWildcard}, nil", handler)
        self.assertIn("if len(requested) == 0 {\n\t\treturn nil, fmt.Errorf", handler)
        self.assertEqual(read("frontend-modern/public/docs/API.md"), self.doc)

    def test_token_lifetime_explains_existing_opt_in_and_non_expiring_default(self) -> None:
        lifetime = self.doc.split("### Token lifetime\n", 1)[1].split("### List API Tokens\n", 1)[0]
        prose = " ".join(re.sub(r"\[([^]]+)\]\([^)]+\)", r"\1", lifetime).split())
        for rule in (
            '"expiresIn": "24h"',
            "minimum of `1m`",
            "Use hours for days (`168h`), not `7d`",
            "Invalid or shorter durations return `400`",
            "Omitting `expiresIn`, sending `null` or an empty string",
            "**no expiry**",
            "Editing a token does not change its expiry",
            "rotation keeps the original expiry rather than starting a new lifetime",
        ):
            self.assertIn(rule, prose)
        create = self.doc.split("### Create API Token\n", 1)[1].split("### Edit API Token\n", 1)[0]
        self.assertIn("[Optional expiry](#token-lifetime)", create)
        # Keep this option tied to creation, not a promise to extend a token.
        handler = read("internal/api/security_tokens.go")
        for code in (
            'ExpiresIn *string   `json:"expiresIn,omitempty"`',
            'if expiresIn != nil && *expiresIn != ""',
            'dur, err := time.ParseDuration(*expiresIn)',
            'if dur < time.Minute',
            'record.ExpiresAt = &exp',
            'newRecord.ExpiresAt = &t',
        ):
            self.assertIn(code, handler)
        update = handler.split("type updateTokenRequest struct {", 1)[1].split("}", 1)[0]
        self.assertNotIn("Expires", update)

    def test_saved_token_expiry_check_is_private_read_only_and_source_bound(self) -> None:
        section = self.doc.split("## Checking a saved token’s expiry\n", 1)[1]
        prose = " ".join(section.split())
        self.assertEqual(re.findall(r"```bash\n(.*?)\n```", section, re.S),
                         ["pulse_api GET /api/security/tokens"])
        for rule in (
            "working, independent administrator session",
            "separate, already authorised administrator credential",
            "exact record ID, not its name",
            "`expiresAt`",
            "RFC 3339 timestamp",
            "Pulse server’s clock",
            "no longer authenticates",
            "absent from that record, the token has no configured expiry",
            "failed, partial or hidden record leaves expiry unknown",
            "Do not widen access",
            "**Created** (`createdAt`) and **Last used** (`lastUsedAt`) are not expiry dates",
            "A future expiry does not prove",
            "no edit, rotation or test request",
            "response file and token metadata out of reports",
            "`action-runner:<host>` tokens",
            "Pulse clears on activation",
        ):
            self.assertIn(rule, prose)
        # The list has no expiry filter. It returns metadata snapshots only,
        # so absence and a past timestamp are distinct from a failed read.
        handler = read("internal/api/security_tokens.go")
        self.assertIn('ExpiresAt   *time.Time `json:"expiresAt,omitempty"`', handler)
        self.assertIn("dto.ExpiresAt = &expires", handler)
        listing = handler.split("func (r *Router) handleListAPITokens(", 1)[1].split(
            "func (r *Router) handleGetAPIToken(", 1)[0]
        self.assertIn('"tokens": tokens', listing)
        self.assertIn("callerTokenMayManage", listing)
        self.assertIn("toAPITokenDTO(record)", listing)
        self.assertNotIn("IsExpired", listing)
        token_config = read("internal/config/api_tokens.go")
        self.assertIn("return time.Now().UTC().After(*r.ExpiresAt)", token_config)
        self.assertIn("if c.APITokens[idx].IsExpired() {\n\t\t\t\treturn nil, false", token_config)
        install = read("internal/api/agenttokens/install.go")
        self.assertIn('tokenName = "action-runner:" + hostname', install)
        self.assertIn("record.ExpiresAt = nil", install)
        # Link without inserting new blocks ahead of the existing edit/rotate
        # reference, which must remain in its established reading position.
        lifetime = self.doc.split("### Token lifetime\n", 1)[1].split("### List API Tokens\n", 1)[0]
        self.assertIn("[expiry](#checking-a-saved-tokens-expiry)", lifetime)
        self.assertTrue(self.doc.index("## Checking a saved token’s expiry") >
                        self.doc.index("## When a token change times out"))
        self.assertEqual(read("frontend-modern/public/docs/API.md"), self.doc)

    def test_token_edit_keeps_scope_changes_distinct_from_rename_and_rotation(self) -> None:
        edit = self.doc.split("### Edit API Token\n", 1)[1].split("### Rotate API Token\n", 1)[0]
        prose = " ".join(edit.split())
        for rule in (
            "Sending neither returns `400`",
            "A rename keeps scopes when `scopes` is omitted or `null`",
            "mixing `*` with other scopes return `400`",
            "API-token callers must hold every existing scope, also for a rename, and every requested scope",
            "Changes apply on the token's next request",
            "ID, secret, expiry and organization bindings stay unchanged",
        ):
            self.assertIn(rule, prose)
        rotate = self.doc.split("### Rotate API Token\n", 1)[1].split("### Revoke Token\n", 1)[0]
        self.assertIn("the old token stops working", rotate)
        self.assertIn("metadata and expiry", rotate)

    def test_org_ownership_limit_and_attention_suppression_bounds_documented(self) -> None:
        self.assertIn(
            "A user who is not an instance administrator can own at most 20 organizations. Past that the request returns `409` with `organization_limit_reached`.",
            self.doc,
        )
        self.assertIn(
            "a new owner who already owns 20 organizations is refused with `409` `organization_limit_reached`",
            self.doc,
        )
        self.assertIn(
            "returns `409` with `organization_limit_reached`",
            read("docs/MULTI_TENANT.md"),
        )
        suppress = (
            self.doc.split("`POST /api/ai/patrol/attention/{id}/suppress`", 1)[1]
            .split("`POST /api/ai/patrol/attention/{id}/unsuppress`", 1)[0]
        )
        self.assertIn("The reason is required and is at most 240 characters.", suppress)
        self.assertEqual(read("frontend-modern/public/docs/API.md"), self.doc)

    def test_updates_auto_unregister_and_agent_capabilities_contracts_match_runtime(self) -> None:
        updates_src = read("internal/api/updates.go")
        setup_src = read("internal/api/configapi/config_setup_handlers.go")
        caps_src = read("internal/api/agent_capabilities.go")
        auto_update_doc = read("docs/AUTO_UPDATE.md")

        for token in (
            "r.Body = http.MaxBytesReader(w, r.Body, 8*1024)",
            'w.Header().Set("Cache-Control", "no-store")',
            'w.Header().Set("X-Cache", "HIT")',
            'w.Header().Set("Cache-Control", "no-cache, no-transform")',
            'w.Header().Set("X-Accel-Buffering", "no")',
            'w.Header().Set("Cache-Control", "private, max-age=86400, immutable")',
            "Limit: 50, // Default limit",
        ):
            self.assertIn(token, updates_src)

        for token in (
            "http.MaxBytesReader(w, r.Body, 64*1024)",
            'http.Error(w, "source must be \'script\'", http.StatusBadRequest)',
            'http.Error(w, "Pulse setup token required", http.StatusUnauthorized)',
            'http.Error(w, "Invalid or expired setup token", http.StatusUnauthorized)',
        ):
            self.assertIn(token, setup_src)

        self.assertIn('w.Header().Set("Cache-Control", "public, max-age=300")', caps_src)

        prose = " ".join(self.doc.split())
        for phrase in (
            "strict JSON body up to 8 KiB (`{\"downloadUrl\": \"...\", \"allowDowngrade\": false}`)",
            "restores the retained managed backup recorded on an update history entry using a strict JSON body up to 8 KiB (`{\"eventId\": \"<event_id>\"}`)",
            "rate-limited per client IP with a 5-second cache (`X-Cache: HIT` or `MISS`)",
            "`text/event-stream`, `Cache-Control: no-cache, no-transform`, `X-Accel-Buffering: no`",
            "optional `limit`, default `50`, and `status` filter",
            "available to non-admin authenticated users for the What's New card",
            "`Cache-Control: private, max-age=86400, immutable`",
            "64 KiB body limit",
            "`source` set to `\"script\"`",
            "`401` (`Pulse setup token required`)",
            "`401` (`Invalid or expired setup token`)",
            "`Cache-Control: public, max-age=300`",
        ):
            self.assertIn(phrase, prose)

        self.assertIn("`POST /api/updates/rollback` (admin `settings:write`, JSON `{\"eventId\": \"<event_id>\"}`)", auto_update_doc)
        self.assertEqual(read("frontend-modern/public/docs/API.md"), self.doc)
        self.assertEqual(read("frontend-modern/public/docs/AUTO_UPDATE.md"), auto_update_doc)

    def test_runtime_config_truenas_scope_and_agent_config_match_code(self) -> None:
        truenas_cfg = read("internal/config/truenas.go")
        agent_ingest = read("internal/api/agent_ingest.go")
        router = read("internal/api/router.go")

        self.assertNotIn("### Public Config", self.doc)
        self.assertNotIn("all to `false` is saved as all enabled", self.doc)
        self.assertIn("ScopeConfigured bool `json:\"collectionScopeConfigured,omitempty\"`", truenas_cfg)
        self.assertIn("ApplyDefaults normalizes the poll interval without changing collection scope.", truenas_cfg)
        self.assertIn("record.HasScope(config.ScopeAgentConfigRead)", agent_ingest)
        self.assertIn("record.HasScope(config.ScopeAgentReport)", agent_ingest)
        self.assertIn("record.HasScope(config.ScopeAgentManage)", agent_ingest)
        self.assertIn("record.HasScope(config.ScopeSettingsWrite)", agent_ingest)
        self.assertIn('if !present || record == nil || (uniqueTokenID && hostOwnedByTokenPositive(host, record))', agent_ingest)
        self.assertIn('w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")', router)

        prose = " ".join(self.doc.split())
        for phrase in (
            "Setting `monitorDatasets`, `monitorPools`, and `monitorReplication` all to `false` is preserved as all off",
            "only legacy pre-provenance configs without a recorded scope default all-false to all enabled on load",
            "Token callers need `agent:config:read` (or a compatible bound `agent:report` token) for their own agent, or `agent:manage` / `settings:write` for management reads.",
            "Browser and proxy sessions require organization administrator access.",
            "Among API tokens, assigned HTTP availability-check credentials and request bodies are returned only to the token that agent reports under (other tokens receive redacted targets, while organization administrator browser and proxy sessions also receive them).",
            "Public, uncached (`Cache-Control: no-store`) endpoint returning the target agent binary version",
            "Public endpoint returning minimal server info (`isDevelopment` and `version`) for installer scripts.",
            "Requires authentication, `monitoring:read` scope for API tokens, and organization membership (rechecked every 10 seconds).",
        ):
            self.assertIn(phrase, prose)
        self.assertEqual(read("frontend-modern/public/docs/API.md"), self.doc)

    def test_notification_destination_contracts_match_code(self) -> None:
        notif_src = read("internal/api/alerting/notifications.go")
        dest_src = read("internal/notifications/saved_credential_destination.go")
        helpers_src = read("frontend-modern/src/features/alerts/helpers.ts")

        for token in (
            'HasPassword bool `json:"hasPassword"`',
            'response.Password = ""',
            "http.MaxBytesReader(w, r.Body, 32*1024)",
            "allowPreservingSavedSMTPDestination(config, existingConfig)",
            "refuseTenantSMTPServer(w, r, config)",
            'HasAPIKey bool `json:"hasApiKey"`',
            "http.MaxBytesReader(w, r.Body, 64*1024)",
            "allowPreservingSavedAppriseDestination(config, existingConfig)",
            "h.refuseAppriseCLI(w, r, config, manager)",
            'const maskedWebhookSecret = "***REDACTED***"',
            "!notifications.WebhookURLKeepsOrigin(saved.URL, incoming.URL)",
            "failureClass := notifications.ClassifyNotificationFailureError(err)",
            '"failureClass": string(failureClass)',
            'resp["connectionIssue"] = issue',
            'result["failureClass"] = string(failureClass)',
            'result["connectionIssue"] = issue',
            'result["failureClass"] = string(notifications.ClassFromHTTPStatus(status))',
        ):
            self.assertIn(token, notif_src)

        for token in (
            "func EmailConfigKeepsSMTPServer(saved, requested EmailConfig) bool",
            "func AppriseConfigKeepsServer(saved, requested AppriseConfig) bool",
            "func WebhookURLKeepsOrigin(saved, requested string) bool",
        ):
            self.assertIn(token, dest_src)

        self.assertIn("startTLS: true,", helpers_src)

        prose = " ".join(self.doc.split())
        for phrase in (
            "Returns the saved SMTP configuration with `password` blanked (`\"\"`) and `hasPassword` showing whether a password is stored.",
            "Accepts up to 32 KiB. Sending an empty `password` keeps the saved password only when the SMTP host, effective port, and encrypted transport stay the same. Changing `smtpHost`, `smtpPort`, or turning off `tls`/`startTLS` encryption on an encrypted destination requires entering `password` again (`400`).",
            "Manual SMTP on port `587` uses STARTTLS (`tls: false`, `startTLS: true`) rather than direct TLS (`tls: true`, used on port `465`).",
            "Organization administrators without instance authority receive `403` for SMTP hosts excluded by tenant outbound policy.",
            "Returns the saved Apprise configuration with `apiKey` blanked (`\"\"`) and `hasApiKey` showing whether a key is stored.",
            "Accepts up to 64 KiB. Sending an empty `apiKey` keeps the saved key only when `serverUrl` keeps the same HTTP origin and `skipTlsVerify` is not newly enabled. Changing the server or turning off certificate verification requires entering `apiKey` again (`400`).",
            "Adding or changing Apprise command-line targets (`mode: \"cli\"`) requires an instance administrator (`403` otherwise).",
            "Masks stored `headers`, `customFields`, and `signingSecret` values as `***REDACTED***` in list, create, and update responses.",
            "Sending `***REDACTED***` keeps a saved header, custom field, or signing secret value. Keeping saved `headers` or `customFields` requires the webhook URL to keep the same HTTP origin (`400` otherwise). `signingSecret` only signs the payload and never leaves the server.",
            "Delivery failures return `400` with JSON `error`, optional `detail`, and the queue classifier's `failureClass`.",
            "For a connection problem, the test may also return `connectionIssue` with `failureClass` set to `connectivity`.",
            "Delivery errors and non-2xx webhook responses return `400` with JSON `error`, optional `detail`, and the queue classifier's `failureClass`.",
            "Webhook tests use the same optional `connectionIssue` as a saved destination test.",
            "A failed attempt can include `connectionIssue` even after a retry is cancelled.",
        ):
            self.assertIn(phrase, prose)
        self.assertEqual(read("frontend-modern/public/docs/API.md"), self.doc)

    def test_action_lifecycle_and_docker_log_tail_contracts_match_code(self) -> None:
        monitoring_routes = read("internal/api/router_routes_monitoring.go")
        reg_routes = read("internal/api/router_routes_registration.go")
        actions_src = read("internal/api/actions.go")
        log_tail_src = read("internal/api/docker_live_log.go")

        for token in (
            'r.mux.HandleFunc("GET /api/actions/pending",',
            'r.mux.HandleFunc("GET /api/actions",',
            'r.mux.HandleFunc("GET /api/actions/{id}",',
            'r.mux.HandleFunc("POST /api/actions/{id}/refresh",',
            'r.mux.HandleFunc("POST /api/actions/{id}/force-fail", RequireAdmin(r.config, RequireScope(config.ScopeSettingsWrite,',
        ):
            self.assertIn(token, monitoring_routes)

        for token in (
            'r.mux.HandleFunc("/api/agents/docker/log-tail", RequireOrgAdmin(r.config, RequireScope(config.ScopeDockerManage, r.dockerAgentHandlers.HandleLogTail)))',
            'r.mux.HandleFunc("/api/agents/docker/log-tail/result", RequireAuth(r.config, RequireScope(config.ScopeDockerReport, r.dockerAgentHandlers.HandleLogTailResult)))',
        ):
            self.assertIn(token, reg_routes)

        for token in (
            "const maxActionRefreshRequestBytes = 64 << 10",
            "const maxActionForceFailRequestBytes = 64 << 10",
            "const maxPendingActionAudits = 100",
            "parsed < 1 || parsed > 500",
            "len(runtime) > 512 || len(project) > 128",
            "Only expired or drifted action plans can be refreshed",
        ):
            self.assertIn(token, actions_src)

        for token in (
            'w.Header().Set("Cache-Control", "no-store")',
            "http.MaxBytesReader(w, r.Body, 2048)",
            "len(b.slots) >= 128",
            "slot.request.HostID == host.ID || count >= 16",
            "90*time.Second",
            "http.MaxBytesReader(w, r.Body, 32<<10)",
            "w.WriteHeader(http.StatusNoContent)",
        ):
            self.assertIn(token, log_tail_src)

        prose = " ".join(self.doc.split())
        for phrase in (
            "`GET /api/actions` | `actions:approve` and permission to approve actions. Lists actions for `view=pending` (default: `planned`, `pending`, `approved`, `executing`), `view=settled` (`rejected`, `expired`, `completed`, `failed`), or `view=compose` (requires exact `runtime` up to 512 bytes and `project` up to 128 bytes, attaching `composeObservation`). `limit` is `1`–`500` (default `100`).",
            "`GET /api/actions/pending` | `actions:approve` and permission to approve actions. Returns the pending decision queue (up to 100 actions) without requiring Enterprise audit-log entitlement.",
            "`GET /api/actions/{id}` | `actions:approve` and permission to approve actions. Returns authoritative lifecycle `audit`, `events`, `attempt`, `receipt`, and current `readiness`.",
            "`POST /api/actions/{id}/refresh` | `actions:plan` and permission to plan actions. Replaces an expired or drifted immutable plan with a fresh plan (strict JSON body up to 64 KiB `{ \"planHash\": \"sha256:...\" }`, returning `409` if `planHash` changed or the plan is neither expired nor drifted).",
            "`POST /api/actions/{id}/force-fail` | Administrator, `settings:write`, and permission to execute actions. Local admin override for an action wedged in `executing` without durable agent completion evidence (optional strict JSON body up to 64 KiB `{ \"reason\": \"...\" }`). Terminalizes only the audit row without sending, resending, or cancelling anything on the agent transport, and refuses actions that are already final.",
            "`POST /api/agents/docker/log-tail` (org admin, `docker:manage`): reads a bounded live container log tail (`Cache-Control: no-store`, JSON `{ \"lines\": [...], \"truncated\": false }`, with no history or persistence). Accepts up to 2 KiB JSON (`{ \"hostId\": \"...\", \"containerId\": \"<64-char ID>\" }`) and requires live logs enabled on the host with no identity conflict (`409` if unavailable, `429` if a log read is already in progress on that host or the 16 per-org / 128 global slot cap is reached, `504` after 90 seconds if the runtime does not respond, `403` if access expires while waiting).",
            "`POST /api/agents/docker/log-tail/result` (`docker:report` reporting token): agent callback delivering a bounded container log tail (up to 32 KiB JSON body, returning `204 No Content`, or `404` if the waiting log read expired).",
        ):
            self.assertIn(phrase, prose)
        self.assertEqual(read("frontend-modern/public/docs/API.md"), self.doc)

    def test_unified_resources_storage_timeline_and_facets_routes_stay_aligned(self) -> None:
        monitoring_routes = read("internal/api/router_routes_monitoring.go")
        resources_src = read("internal/api/resourceapi/resources.go")
        changes_src = read("internal/unifiedresources/changes.go")

        for token in (
            'r.mux.HandleFunc("/api/resources/storage-incidents", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead,',
            'r.mux.HandleFunc("/api/resources/storage-summary", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead,',
            'r.mux.HandleFunc("/api/resources/timeline", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead,',
            'r.mux.HandleFunc("/api/resources/{id}/facets", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead,',
            'r.mux.HandleFunc("/api/resources/{id}/timeline", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead,',
        ):
            self.assertIn(token, monitoring_routes)

        for token in (
            "parseResourceTimelineQuery(r, 100, false)",
            "parseResourceTimelineQuery(r, 100, true)",
            "parseResourceTimelineQuery(r, 25, true)",
            "if !isStorageSummaryResource(resource) || resource.IncidentCount == 0",
            'json:"protectionReducedCount"',
            'json:"rebuildInProgressCount"',
            'json:"topIncidents"',
            'json:"sections"',
        ):
            self.assertIn(token, resources_src)

        for token in (
            'ChangeStateTransition     ChangeKind = "state_transition"',
            'ChangeRunbookExecuted     ChangeKind = "runbook_executed"',
            'SourcePlatformEvent ChangeSourceType = "platform_event"',
            'SourceAgentAction   ChangeSourceType = "agent_action"',
            'AdapterDocker   ChangeSourceAdapter = "docker_adapter"',
            'AdapterOpsAgent ChangeSourceAdapter = "agent:ops-helper"',
        ):
            self.assertIn(token, changes_src)

        prose = " ".join(self.doc.split())
        for phrase in (
            "`GET /api/resources/storage-summary` (`monitoring:read`)",
            "`protectionReducedCount`, `rebuildInProgressCount`, `dependentResourceCount`, `protectedWorkloadCount`, `affectedDatastoreCount`, `byPlatform`, `byResourceType`, `byIncidentCategory`, and `topIncidents`",
            "`GET /api/resources/storage-incidents` (`monitoring:read`)",
            "`byCategory`, `byUrgency`, and grouped `sections` (`category`, `label`, `resourceCount`, `criticalResources`, `warningResources`, `primaryUrgency`, `resources`)",
            "`GET /api/resources/timeline` (`monitoring:read`)",
            "`limit` (positive integer, default `100`)",
            "`state_transition`, `activity`, `restart`, `config_update`, `metric_anomaly`, `relationship_change`, `capability_change`, `alert_fired`, `alert_acknowledged`, `alert_unacknowledged`, `alert_snoozed`, `alert_unsnoozed`, `alert_resolved`, `command_executed`, `runbook_executed`",
            "`platform_event`, `pulse_diff`, `heuristic`, `user_action`, `agent_action`",
            "`docker_adapter`, `proxmox_adapter`, `truenas_adapter`, `vmware_adapter`, `agent:ops-helper`",
            "`GET /api/resources/{id}/timeline` (`monitoring:read`)",
            "`GET /api/resources/{id}/facets` (`monitoring:read`)",
            "`limit` (default `25`)",
            "`counts` with `recentChanges`, `recentChangeKinds`, `recentChangeSourceTypes`, and `recentChangeSourceAdapters`",
        ):
            self.assertIn(phrase, prose)
        self.assertEqual(read("frontend-modern/public/docs/API.md"), self.doc)

    def test_agent_enrollment_deploy_and_credential_lifecycle_routes_stay_aligned(self) -> None:
        reg_src = read("internal/api/router_routes_registration.go")
        deploy_src = read("internal/api/deploy_handlers.go")
        collector_src = read("internal/api/collector_authority.go")
        runner_src = read("internal/api/action_runner_credentials.go")

        for token in (
            'r.mux.HandleFunc("/api/agents/agent/enroll",',
            'RequireAuth(r.config, RequireScope(config.ScopeAgentEnroll, r.deployHandlers.HandleEnroll))',
            'wrapLegacyHostAlias("/api/agents/host/enroll", RequireAuth(r.config, RequireScope(config.ScopeAgentEnroll, r.deployHandlers.HandleEnroll)))',
            'case strings.HasSuffix(path, "/agent-deploy/candidates"):',
            'case strings.HasSuffix(path, "/agent-deploy/preflights"):',
            'case strings.HasSuffix(path, "/agent-deploy/jobs"):',
            'r.mux.HandleFunc("/api/agent-deploy/preflights/",',
            'r.mux.HandleFunc("/api/agent-deploy/jobs/",',
            'r.mux.HandleFunc("/api/agents/collector/reduce-authority", RequireAuth(r.config, RequireScope(config.ScopeAgentReport, r.handleReduceCollectorAuthority)))',
            'r.mux.HandleFunc("/api/agents/action-runner/credential", RequireAuth(r.config, actionRunnerCredentialRoute(r.config, r.handleIssueActionRunnerCredential, r.handleActivateActionRunnerCredential, r.handleSelfRevokeActionRunnerCredential)))',
            'r.mux.HandleFunc("/api/agents/action-runner/credential/activation", RequireAuth(r.config, RequireScope(config.ScopeAgentExec, r.handleCancelPendingActionRunnerCredentialActivation)))',
        ):
            self.assertIn(token, reg_src)

        for token in (
            '"runtimeToken":',
            '"runtimeTokenId":',
            '"reportInterval":',
            '"token_already_consumed"',
            'json:"acceptedTargets"',
            'json:"skippedTargets"',
        ):
            self.assertIn(token, deploy_src)

        for token in (
            "const maxCollectorAuthorityRequestBytes int64 = 16 << 10",
            "decoder.DisallowUnknownFields()",
            "w.WriteHeader(http.StatusNoContent)",
        ):
            self.assertIn(token, collector_src)

        for token in (
            "issue = RequireAdmin(cfg, RequireScope(config.ScopeSettingsWrite, RequireScope(config.ScopeActionsExecute, issue)))",
            "activate = RequireAuth(cfg, RequireScope(config.ScopeAgentExec, activate))",
            "selfRevoke = RequireAuth(cfg, RequireScope(config.ScopeAgentExec, selfRevoke))",
            'w.Header().Set("Cache-Control", "no-store")',
            "w.WriteHeader(http.StatusCreated)",
            '"Action runner activation cancellation accepts no request body"',
            '"Action runner credential activation already committed"',
        ):
            self.assertIn(token, runner_src)

        prose = " ".join(self.doc.split())
        for phrase in (
            "`POST /api/agents/agent/enroll` (`agent:enroll` bootstrap token)",
            "`GET /api/clusters/{clusterId}/agent-deploy/candidates` (instance admin, `settings:read`)",
            "`POST /api/clusters/{clusterId}/agent-deploy/preflights` (instance admin, `settings:write`)",
            "`GET /api/agent-deploy/preflights/{preflightId}` (org admin, `settings:read`)",
            "`GET /api/agent-deploy/preflights/{preflightId}/events` (org admin, `settings:read`)",
            "`POST /api/clusters/{clusterId}/agent-deploy/jobs` (instance admin, `settings:write`)",
            "`GET /api/agent-deploy/jobs/{jobId}` (org admin, `settings:read`)",
            "`GET /api/agent-deploy/jobs/{jobId}/events` (org admin, `settings:read`)",
            "`POST /api/agent-deploy/jobs/{jobId}/cancel` (org admin, `settings:write`)",
            "`POST /api/agent-deploy/jobs/{jobId}/retry` (instance admin, `settings:write`)",
            "`POST /api/agents/collector/reduce-authority` (`agent:report` bearer token)",
            "`POST /api/agents/action-runner/credential` (instance admin, `settings:write`, `actions:execute`)",
            "`PATCH /api/agents/action-runner/credential` (`agent:exec` bearer token)",
            "`DELETE /api/agents/action-runner/credential` (`agent:exec` bearer token)",
            "`DELETE /api/agents/action-runner/credential/activation` (`agent:exec` bearer token)",
            "compatibility aliases under `/api/agents/host/*`",
        ):
            self.assertIn(phrase, prose)
        self.assertEqual(read("frontend-modern/public/docs/API.md"), self.doc)

    def test_agent_context_charts_and_maintenance_verification_routes_match_source(self) -> None:
        mon_src = read("internal/api/router_routes_monitoring.go")
        changes_src = read("internal/api/agent_recent_changes.go")
        topology_src = read("internal/api/agent_topology.go")
        events_src = read("internal/agentcapabilities/events.go")
        mv_src = read("internal/api/maintenance_verification.go")
        chart_src = read("internal/api/chartapi/service.go")

        for token in (
            'r.mux.HandleFunc("/api/charts/workloads", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead, r.handleWorkloadCharts)))',
            'r.mux.HandleFunc("/api/charts/infrastructure", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead, r.handleInfrastructureCharts)))',
            'r.mux.HandleFunc("/api/resources/{id}/maintenance-verifications", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead,',
            'r.mux.HandleFunc("POST /api/resources/{id}/maintenance-verifications/rerun", RequireAuth(r.config, RequireScope(config.ScopeMonitoringWrite, r.maintenanceVerificationHandlers.HandleRerun)))',
            'r.mux.HandleFunc("/api/maintenance-verifications/{reportId}", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead,',
            'r.mux.HandleFunc("POST /api/maintenance-verifications/{reportId}/review", RequireAuth(r.config, RequireScope(config.ScopeMonitoringWrite, r.maintenanceVerificationHandlers.HandleReview)))',
            'r.mux.HandleFunc("/api/agent/resource-context/{id}", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead,',
            'r.mux.HandleFunc("/api/agent/fleet-context", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead,',
            'r.mux.HandleFunc(agentcapabilities.TopologyCapabilityPath, RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead,',
            'r.mux.HandleFunc(agentcapabilities.RecentChangesCapabilityPath, RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead,',
            'r.mux.HandleFunc(agentcapabilities.MetricHistoryCapabilityPath, RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead,',
            'r.mux.HandleFunc(agentcapabilities.PatrolControlStatusCapabilityPath, RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead,',
            'r.mux.HandleFunc(agentcapabilities.OperationsLoopStatusCompatibilityPath, RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead,',
            'r.mux.HandleFunc("/api/agent/events", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead,',
        ):
            self.assertIn(token, mon_src)

        self.assertIn("entry.CommandRedacted = true", changes_src)
        self.assertIn("const maxAgentTopologyResponseBytes = 4 << 20", topology_src)
        self.assertIn('"topology_response_too_large"', topology_src)
        self.assertIn('EventKindStreamConnected EventKind = "stream.connected"', events_src)
        self.assertIn('EventKindHeartbeat EventKind = "heartbeat"', events_src)
        self.assertIn("const maxMaintenanceVerificationReviewRequestBytes = 64 << 10", mv_src)
        self.assertIn('"maintenance_verification_not_found"', mv_src)
        self.assertIn('"maintenance_window_missing"', mv_src)
        self.assertIn('"maintenance_sentinel_unavailable"', mv_src)
        self.assertIn("func (r *Service) HandleWorkloadCharts(", chart_src)
        self.assertIn("func (r *Service) HandleInfrastructureCharts(", chart_src)

        prose = " ".join(self.doc.split())
        for phrase in (
            "`GET /api/resources/{id}/maintenance-verifications` (`monitoring:read`)",
            "`POST /api/resources/{id}/maintenance-verifications/rerun` (`monitoring:write`)",
            "`GET /api/maintenance-verifications/{reportId}` (`monitoring:read`)",
            "`POST /api/maintenance-verifications/{reportId}/review` (`monitoring:write`)",
            "`GET /api/agent/fleet-context` (`monitoring:read`)",
            "`GET /api/agent/resource-context/{id}` (`monitoring:read`)",
            "`GET /api/agent/topology` (`monitoring:read`)",
            "`GET /api/agent/changes` (`monitoring:read`)",
            "`GET /api/agent/metric-history` (`monitoring:read`)",
            "`GET /api/agent/patrol-control/status` (`monitoring:read`, compatibility alias `GET /api/agent/operations-loop/status`)",
            "`GET /api/agent/events` (`monitoring:read`)",
            "`stream.connected`",
            "`commandRedacted: true`",
            "`GET /api/charts/workloads` (`monitoring:read`, also accepts `HEAD`)",
            "`GET /api/charts/infrastructure` (`monitoring:read`, also accepts `HEAD`)",
        ):
            self.assertIn(phrase, prose)
        self.assertEqual(read("frontend-modern/public/docs/API.md"), self.doc)

    def test_runtime_branding_put_metrics_store_stall_stats_and_proxmox_proxy_match_source(self) -> None:
        reg_src = read("internal/api/router_routes_registration.go")
        branding_src = read("internal/api/runtime_branding.go")
        router_src = read("internal/api/router_metrics_history.go")
        auth_sec_src = read("internal/api/router_routes_auth_security.go")
        token_bind_src = read("internal/api/agent_exec_token_binding.go")
        node_handlers_src = read("internal/api/configapi/config_node_handlers.go")

        for token, src in (
            ("RequireOrgAdmin(r.config, RequireScope(config.ScopeSettingsWrite, r.systemSettingsHandler.HandleUpdateRuntimeBranding))", reg_src),
            ("const maxRuntimeBrandingBodyBytes = 256 << 10", branding_src),
            ('"white_label_required"', branding_src),
            ('"writeQueueDepth":', router_src),
            ('"writeQueueCapacity":', router_src),
            ('"writeStalled":', router_src),
            ('"writeStallDurationSeconds":', router_src),
            ('"activeWritePhase":', router_src),
            ('"consecutiveWriteErrors":', router_src),
            ('"lastWriteError":', router_src),
            ('"countsAvailable":', router_src),
            ('r.mux.HandleFunc("/api/agent/proxmox-proxy/ws", r.handleAgentProxmoxProxyWebSocket)', auth_sec_src),
            ("if !record.HasScope(config.ScopeAgentReport)", token_bind_src),
            ('record.Metadata["bound_agent_id"]', token_bind_src),
            ('http.Error(w, "Invalid proxyAgentId", http.StatusBadRequest)', node_handlers_src),
            ('http.Error(w, "Agent proxy transport unavailable", http.StatusBadGateway)', node_handlers_src),
        ):
            self.assertIn(token, src)

        prose = " ".join(self.doc.split())
        for phrase in (
            "`PUT /api/runtime/branding` (organization admin, `settings:write`)",
            "`403` `white_label_required`",
            "256 KiB request body limit",
            "Methods other than `GET` and `PUT` return `405` (`method_not_allowed`).",
            "`countsAvailable`",
            "`writeQueueDepth`",
            "`writeQueueCapacity`",
            "`droppedBatches`",
            "`writeStalled`",
            "`writeStallDurationSeconds`",
            "`activeWritePhase`",
            "`consecutiveWriteErrors`",
            "`lastWriteError`",
            "`GET /api/agent/proxmox-proxy/ws`",
            "`agent:report` scope",
            "`bound_agent_id`",
            "optional `proxyAgentId`",
        ):
            self.assertIn(phrase, prose)
        self.assertNotIn("Non-`GET` methods return `405`", prose)
        self.assertEqual(read("frontend-modern/public/docs/API.md"), self.doc)

    def test_probe_runtime_projections_telemetry_and_monitored_system_ledger_match_source(self) -> None:
        conn_handlers = read("internal/api/connections_handlers.go")
        conn_probe = read("internal/api/connections_probe.go")
        inv_sources = read("internal/api/runtime_inventory_sources.go")
        runtime_display = read("internal/api/runtime_display.go")
        sys_settings = read("internal/api/system_settings.go")
        ledger_src = read("internal/api/monitored_system_ledger.go")
        ledger_usage = read("internal/api/monitored_system_usage.go")
        demo_commercial = read("internal/api/demo_mode_commercial.go")

        for token, src in (
            ("r.Body = http.MaxBytesReader(w, r.Body, 4*1024)", conn_handlers),
            ("refuseTenantOutboundDestination(w, r, host)", conn_handlers),
            ("probeDialTimeout     = 2 * time.Second", conn_probe),
            ("probeTotalBudget     = 3 * time.Second", conn_probe),
            ("probeMaxConcurrent   = 5", conn_probe),
            ("probeMaxAddressBytes = 512", conn_probe),
            ('hints["fingerprint"] = "SHA256:" + hex.EncodeToString(sum[:])', conn_probe),
            ('Path:   "/sdk/vimServiceVersions.xml"', conn_probe),
            ('Path:   "/api/v2.0/system/product_name"', conn_probe),
            ("io.LimitReader(resp.Body, 64*1024)", conn_probe),
            ('"inventory_sources_unavailable"', inv_sources),
            ("ConnectionTypeKubernetes", inv_sources),
            ("ConnectionStateUnreachable", inv_sources),
            ('Completeness *RuntimeInventoryCompleteness `json:"completeness,omitempty"`', inv_sources),
            ('DisableDockerUpdateActions bool   `json:"disableDockerUpdateActions"`', runtime_display),
            ('ReduceProUpsellNoise       bool   `json:"reduceProUpsellNoise"`', runtime_display),
            ('PVEPollingInterval int `json:"pvePollingInterval"`', runtime_display),
            ('AddedPages map[string]bool `json:"addedPages"`', runtime_display),
            ('cfg.EnvOverrides["PULSE_DISABLE_DOCKER_UPDATE_ACTIONS"]', runtime_display),
            ('"telemetry_unavailable"', sys_settings),
            ('"telemetry_preview_failed"', sys_settings),
            ('"telemetry_reset_failed"', sys_settings),
            ("http.MaxBytesReader(w, req.Body, 64*1024)", ledger_src),
            ('"candidate is required when replacement is provided"', ledger_src),
            ('return "attaches_existing"', ledger_src),
            ('return "splits_existing"', ledger_src),
            ('"monitored_system_usage_unavailable"', ledger_usage),
            ('"GET /api/license/monitored-system-ledger"', demo_commercial),
            ('"POST /api/license/monitored-system-ledger/explain"', demo_commercial),
            ('"POST /api/license/monitored-system-ledger/preview"', demo_commercial),
        ):
            self.assertIn(token, src)

        prose = " ".join(self.doc.split())
        for phrase in (
            "`POST /api/connections/probe` (organization admin, `settings:write`)",
            "Proxmox VE (`8006`, `/`)",
            "Proxmox Backup Server (`8007`, `/`)",
            "Proxmox Mail Gateway (`8006`, `/`)",
            "VMware vCenter (`443`, `/sdk/vimServiceVersions.xml`)",
            "TrueNAS (`443`, `/api/v2.0/system/product_name`)",
            "JSON body up to 4 KiB",
            "2-second dial timeout, 3-second total request budget, at most 5 concurrent probes, and a 64 KiB response read cap per target",
            "leaf TLS certificate SHA-256 fingerprint (`SHA256:<hex>`)",
            "`GET /api/runtime/inventory-sources` (authenticated, `monitoring:read`)",
            "enabled workload connections (`pve`, `vmware`, `docker`, `kubernetes`)",
            "blocking state (`paused`, `pending`, `stale`, `unauthorized`, `unreachable`",
            "`inventory_sources_unavailable`",
            "`GET /api/runtime/display` (authenticated, `monitoring:read`)",
            "`theme`, `fullWidthMode`, `disableDockerUpdateActions`, `telemetryEnabled`, `reduceProUpsellNoise`, `pvePollingInterval` in seconds, `awaitingFirstSystem`",
            "`addedPages` (object) takes `patrol` and `summary`",
            "`GET /api/system/settings/telemetry-preview` (instance admin, `settings:read`)",
            "pseudonymous heartbeat payload",
            "`POST /api/system/settings/telemetry-reset-id` (instance admin, `settings:write`)",
            "`telemetry_unavailable`",
            "`telemetry_preview_failed`",
            "`telemetry_reset_failed`",
            "`GET /api/license/monitored-system-ledger`",
            "`POST /api/license/monitored-system-ledger/preview`",
            "`POST /api/license/monitored-system-ledger/explain`",
            "JSON body up to 64 KiB",
            "`monitored_system_usage_unavailable`",
            "`404` in public demo mode",
        ):
            self.assertIn(phrase, prose)
        self.assertEqual(read("frontend-modern/public/docs/API.md"), self.doc)

    def test_deadman_outbound_policy_and_ai_base_url_validation_match_runtime(self) -> None:
        alerts_api = read("internal/api/alerting/alerts.go")
        router_monitoring = read("internal/api/router_routes_monitoring.go")
        ai_handlers = read("internal/api/ai_handlers.go")

        self.assertIn(
            'r.mux.HandleFunc("/api/alerts/", RequireAuth(r.config, requireAlertPolicyManager(r.config, r.authorizer, withTenantOutboundPolicy(r.config, r.alertHandlers.HandleAlerts))))',
            router_monitoring,
        )
        self.assertIn("securityutil.CheckTenantOutboundDestination(r.Context(), config.PingURL)", alerts_api)
        self.assertIn("securityutil.TenantOutboundRefusalMessage(r.Context(), err), http.StatusForbidden", alerts_api)
        for field in ("ollama_base_url", "openai_base_url", "zai_base_url"):
            self.assertIn(f'http.Error(w, "{field} "+err.Error(), http.StatusBadRequest)', ai_handlers)

        prose = " ".join(self.doc.split())
        for phrase in (
            "Rejects cloud metadata, credential, and platform service hosts and addresses (including embedded IPv4 transition addresses) and same-host targets with `400`.",
            "On hosted Pulse Cloud, organization administrators are also held to the tenant outbound policy and receive `403` without persisting when saving a private-network ping URL.",
            "Non-empty `ollama_base_url`, `openai_base_url`, and `zai_base_url` overrides are normalized at save time with trailing slashes removed.",
            "A non-HTTP(S) scheme, embedded credentials, query string, or fragment returns `400` naming the field and leaves the saved value untouched, and an empty value resets the override to its default.",
        ):
            self.assertIn(phrase, prose)
        self.assertEqual(read("frontend-modern/public/docs/API.md"), self.doc)

    def test_negative_controls_fail_when_reference_or_code_drift(self) -> None:
        # An invented scope on a route line is reported.
        drifted = self.doc.replace("`POST /api/availability-history` (`monitoring:read`)",
                                   "`POST /api/availability-history` (`monitoring:peek`)")
        self.assertNotEqual(drifted, self.doc)
        self.assertTrue(unknown_scopes_in_reference(drifted, self.scopes))
        # A route dropped from the reference is reported.
        without_route = self.doc.replace("`GET /api/ai/patrol/runs/{id}` (`ai:execute`)", "")
        self.assertTrue(missing_anchors(ROUTE_ANCHORS, without_route, self.sources))
        # A route whose wrapper loses its scope in code is reported.
        weakened = dict(self.sources)
        key = "internal/api/router_routes_monitoring.go"
        weakened[key] = weakened[key].replace("RequireScope(config.ScopeMonitoringRead,", "RequireScope(config.ScopeSettingsRead,")
        self.assertTrue(missing_anchors(ROUTE_ANCHORS, self.doc, weakened))


if __name__ == "__main__":
    unittest.main()
