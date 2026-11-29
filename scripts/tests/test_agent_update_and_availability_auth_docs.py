#!/usr/bin/env python3
"""Keep Centralized Management, Auto-Update, Kubernetes, and Availability Help aligned with router auth contracts.

Static source/document checks only: no HTTP calls, updates, probes, or agent commands are executed.
"""

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]
ROUTER_REG = ROOT / "internal/api/router_routes_registration.go"
ROUTER_MON = ROOT / "internal/api/router_routes_monitoring.go"
AGENT_INGEST = ROOT / "internal/api/agent_ingest.go"
PROFILE_SUGGESTIONS = ROOT / "internal/api/profile_suggestions.go"
UPDATES_GO = ROOT / "internal/api/updates.go"
K8S_AGENTS_GO = ROOT / "internal/api/kubernetes_agents.go"
AVAIL_HANDLERS_GO = ROOT / "internal/api/availability_handlers.go"
AVAIL_HISTORY_GO = ROOT / "internal/api/availability_history_handlers.go"
TENANT_OUTBOUND_GO = ROOT / "internal/api/tenant_outbound_policy.go"


def plain(text: str) -> str:
    return " ".join(text.replace("**", "").replace("`", "").split())


class AgentUpdateAndAvailabilityAuthDocsTest(unittest.TestCase):
    def setUp(self) -> None:
        self.router_reg = ROUTER_REG.read_text(encoding="utf-8")
        self.router_mon = ROUTER_MON.read_text(encoding="utf-8")
        self.agent_ingest = AGENT_INGEST.read_text(encoding="utf-8")
        self.profile_suggestions = PROFILE_SUGGESTIONS.read_text(encoding="utf-8")
        self.updates_go = UPDATES_GO.read_text(encoding="utf-8")
        self.k8s_agents_go = K8S_AGENTS_GO.read_text(encoding="utf-8")
        self.avail_handlers_go = AVAIL_HANDLERS_GO.read_text(encoding="utf-8")
        self.avail_history_go = AVAIL_HISTORY_GO.read_text(encoding="utf-8")
        self.tenant_outbound_go = TENANT_OUTBOUND_GO.read_text(encoding="utf-8")

    def test_shipped_mirrors_match_canonical_docs(self) -> None:
        for name in (
            "CENTRALIZED_MANAGEMENT.md",
            "AUTO_UPDATE.md",
            "KUBERNETES.md",
            "AVAILABILITY.md",
        ):
            with self.subTest(doc=name):
                self.assertEqual(
                    (ROOT / "docs" / name).read_bytes(),
                    (ROOT / "frontend-modern/public/docs" / name).read_bytes(),
                )

    def test_centralized_management_matches_profile_and_agent_config_auth(self) -> None:
        doc = plain((ROOT / "docs/CENTRALIZED_MANAGEMENT.md").read_text(encoding="utf-8"))

        for marker in (
            'r.mux.Handle("/api/admin/profiles/", RequireOrgAdmin(r.config, RequireScope(config.ScopeSettingsWrite, RequireLicenseFeature(r.licenseHandlers, featureAgentProfilesKey,',
            'if !ensureScope(w, req, config.ScopeAgentManage)',
            'RequireOrgAdmin(r.config, r.unifiedAgentHandlers.HandleConfig)(w, req)',
        ):
            with self.subTest(router_marker=marker):
                self.assertIn(marker, self.router_reg)

        for marker in (
            "record.HasScope(config.ScopeAgentConfigRead)",
            "record.HasScope(config.ScopeAgentReport)",
            "record.HasScope(config.ScopeAgentManage)",
            "record.HasScope(config.ScopeSettingsWrite)",
        ):
            with self.subTest(ingest_marker=marker):
                self.assertIn(marker, self.agent_ingest)

        self.assertIn("http.StatusServiceUnavailable", self.profile_suggestions)
        self.assertIn("120*time.Second", self.profile_suggestions)

        for phrase in (
            "organization-admin authority with agent:manage token scope",
            "organization administrator access, settings:write token scope (including organization-bound tokens for that organization)",
            "In the default organization, session users must be instance administrators. In a selected non-default organization, its owner or admin is admitted, and proxy users must carry the configured admin role",
            "narrower settings:read token, viewer or member session, non-admin proxy user, or agent reporting token is refused",
            "returning HTTP 503 when unavailable, with a 120-second timeout",
            "Browser session and trusted-proxy callers require organization-admin authority",
            "API tokens with agent:config:read or compatible report-only agent:report tokens are restricted by token binding to the host bound to that token",
            "PATCH /api/agents/agent/{agent_id}/config requires organization-admin authority and, for API tokens, the agent:manage scope",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

    def test_auto_update_matches_instance_admin_and_readiness_contracts(self) -> None:
        doc = plain((ROOT / "docs/AUTO_UPDATE.md").read_text(encoding="utf-8"))

        for marker in (
            'r.mux.HandleFunc("/api/updates/check", RequireAdmin(r.config, RequireScope(config.ScopeSettingsRead,',
            'r.mux.HandleFunc("/api/updates/apply", RequireAdmin(r.config, RequireScope(config.ScopeSettingsWrite,',
            'r.mux.HandleFunc("/api/updates/rollback", RequireAdmin(r.config, RequireScope(config.ScopeSettingsWrite,',
            'r.mux.HandleFunc("/api/updates/status", RequireAdmin(r.config, RequireScope(config.ScopeSettingsRead,',
            'r.mux.HandleFunc("/api/updates/stream", RequireAdmin(r.config, RequireScope(config.ScopeSettingsRead,',
            'r.mux.HandleFunc("/api/updates/plan", RequireAdmin(r.config, RequireScope(config.ScopeSettingsRead,',
            'r.mux.HandleFunc("/api/updates/pro-runtime", RequireAdmin(r.config, RequireScope(config.ScopeSettingsRead,',
            'r.mux.HandleFunc("/api/updates/pro-runtime/apply", RequireAdmin(r.config, RequireScope(config.ScopeSettingsWrite,',
            'r.mux.HandleFunc("/api/updates/release-notes", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead,',
            'r.mux.HandleFunc("/api/updates/release-notes/assets/", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead,',
            'r.mux.HandleFunc("/api/updates/history", RequireAdmin(r.config, RequireScope(config.ScopeSettingsRead,',
            'r.mux.HandleFunc("/api/updates/history/entry", RequireAdmin(r.config, RequireScope(config.ScopeSettingsRead,',
        ):
            with self.subTest(router_marker=marker):
                self.assertIn(marker, self.router_reg)

        for marker in (
            'if plan.Readiness != nil && plan.Readiness.Status == updateReadinessBlocked',
            'strings.Contains(errMsg, "history entry not found")',
            'now.Sub(lastRequest) < 5*time.Second',
            'w.Header().Set("X-Cache", "HIT")',
            'w.Header().Set("Cache-Control", "no-cache, no-transform")',
            'w.Header().Set("X-Accel-Buffering", "no")',
        ):
            with self.subTest(updates_marker=marker):
                self.assertIn(marker, self.updates_go)

        for phrase in (
            "rejecting unknown event IDs with HTTP 404",
            "All server update and Pro runtime switch routes require instance administrator authority",
            "Non-default organization owners or admins, non-admin proxy users, and organization-bound API tokens are refused regardless of token scope",
            "GET /api/updates/release-notes and GET /api/updates/release-notes/assets/{version}/{asset}",
            "Any authenticated user with monitoring:read:",
            "re-run the GET /api/updates/plan readiness checks server-side",
            "allowDowngrade: true",
            "X-Cache: HIT",
            "once every 5 seconds per client IP",
            "Cache-Control: no-cache, no-transform",
            "X-Accel-Buffering: no",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

    def test_kubernetes_matches_ingest_and_cluster_lifecycle_auth(self) -> None:
        doc = plain((ROOT / "docs/KUBERNETES.md").read_text(encoding="utf-8"))

        for marker in (
            'r.mux.HandleFunc("/api/agents/kubernetes/report", RequireOrgAdmin(r.config, RequireScope(config.ScopeKubernetesReport, r.kubernetesAgentHandlers.HandleReport)))',
            'r.mux.HandleFunc("/api/agents/kubernetes/clusters/", RequireOrgAdmin(r.config, RequireScope(config.ScopeKubernetesManage, r.kubernetesAgentHandlers.HandleClusterActions)))',
        ):
            with self.subTest(router_marker=marker):
                self.assertIn(marker, self.router_reg)

        for marker in (
            "decodeCompressedAgentReport(w, r, 2*1024*1024, 10*1024*1024, &report)",
            'strings.HasSuffix(r.URL.Path, "/allow-reenroll") && r.Method == http.MethodPost',
            'strings.HasSuffix(r.URL.Path, "/unhide") && r.Method == http.MethodPut',
            'strings.HasSuffix(r.URL.Path, "/pending-uninstall") && r.Method == http.MethodPut',
            'strings.HasSuffix(r.URL.Path, "/display-name") && r.Method == http.MethodPut',
        ):
            with self.subTest(k8s_marker=marker):
                self.assertIn(marker, self.k8s_agents_go)

        for phrase in (
            "POST /api/agents/kubernetes/report",
            "2 MiB encoded and 10 MiB decoded JSON",
            "DELETE /api/agents/kubernetes/clusters/{id}",
            "POST /api/agents/kubernetes/clusters/{id}/allow-reenroll",
            "kubernetes:manage scope",
            "kubernetes:report agent token cannot remove, rename, unhide, or unblock a cluster",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

    def test_availability_matches_org_admin_and_tenant_outbound_policy(self) -> None:
        doc = plain((ROOT / "docs/AVAILABILITY.md").read_text(encoding="utf-8"))

        for marker in (
            'RequireOrgAdmin(r.config, RequireScope(config.ScopeSettingsRead, r.availabilityHandlers.HandleList))',
            'RequireOrgAdmin(r.config, RequireScope(config.ScopeSettingsWrite, r.availabilityHandlers.HandleAdd))',
            'RequireOrgAdmin(r.config, RequireScope(config.ScopeSettingsRead, r.availabilityHandlers.HandleDockerPortSuggestions))',
            'RequireOrgAdmin(r.config, RequireScope(config.ScopeSettingsWrite, r.availabilityHandlers.HandleApplyDockerPortSuggestions))',
            'RequireOrgAdmin(r.config, RequireScope(config.ScopeSettingsWrite, r.availabilityHandlers.HandleTestConnection))',
            'RequireOrgAdmin(r.config, RequireScope(config.ScopeSettingsWrite, r.availabilityHandlers.HandleTestSavedConnection))',
            'RequireOrgAdmin(r.config, RequireScope(config.ScopeSettingsWrite, r.availabilityHandlers.HandleDelete))',
            'RequireOrgAdmin(r.config, RequireScope(config.ScopeSettingsWrite, r.availabilityHandlers.HandleUpdate))',
        ):
            with self.subTest(router_marker=marker):
                self.assertIn(marker, self.router_reg)

        self.assertIn(
            'r.mux.HandleFunc("/api/availability-history", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead,',
            self.router_mon,
        )
        self.assertIn("if req.Method != http.MethodPost {", self.avail_history_go)
        self.assertIn("DeleteAvailabilityTargetHistory(targetID)", self.avail_handlers_go)
        self.assertIn("refuseTenantAvailabilityDestination(w, r, target)", self.avail_handlers_go)
        self.assertIn('"destination_not_allowed"', self.tenant_outbound_go)

        for phrase in (
            "GET/POST /api/availability-targets",
            "GET/POST /api/availability-targets/docker-suggestions",
            "POST /api/availability-targets/test",
            "PUT/DELETE /api/availability-targets/{id}",
            "POST /api/availability-targets/{id}/test",
            "organization-admin authority",
            "settings:read for GET reads and settings:write for mutations and tests",
            "POST /api/availability-history",
            "monitoring:read",
            "tenant outbound policy",
            "destination_not_allowed",
            "even to checks assigned only to remote host agents",
            "Test now always probes from the Pulse server regardless of assigned observation locations",
            "Deleting a saved target also removes its stored availability history",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        self.assertNotIn("GET/POST /api/availability-history", doc)

        self.assertNotIn("push check", doc.lower())
        self.assertNotIn("push checks", doc.lower())


if __name__ == "__main__":
    unittest.main()
