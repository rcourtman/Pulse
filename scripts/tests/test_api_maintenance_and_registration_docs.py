#!/usr/bin/env python3
"""Verify Resource Maintenance and Auto-Register API Help matches main runtime.

Anchors docs/API.md and its shipped in-app Help mirror
frontend-modern/public/docs/API.md to internal/api/configapi/registration_dns.go
and internal/monitoring/alert_intent_publication.go.
"""

from __future__ import annotations

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]
API_DOC = ROOT / "docs/API.md"
API_SHIPPED = ROOT / "frontend-modern/public/docs/API.md"
AGENT_DOC = ROOT / "docs/UNIFIED_AGENT.md"
AGENT_SHIPPED = ROOT / "frontend-modern/public/docs/UNIFIED_AGENT.md"
REGISTRATION_DNS = ROOT / "internal/api/configapi/registration_dns.go"
ALERT_INTENT_PUB = ROOT / "internal/monitoring/alert_intent_publication.go"
OPERATOR_STATE_MODEL = ROOT / "internal/unifiedresources/resource_operator_state.go"
OPERATOR_STATE_API = ROOT / "internal/api/resources_operator_state.go"
OPERATOR_STATE_FE = ROOT / "frontend-modern/src/api/resourceOperatorState.ts"


def normalized(path: Path) -> str:
    return " ".join(path.read_text(encoding="utf-8").split())


class ApiMaintenanceAndRegistrationDocsTest(unittest.TestCase):
    def test_shipped_api_mirror_matches_source_doc(self) -> None:
        self.assertEqual(
            API_DOC.read_bytes(),
            API_SHIPPED.read_bytes(),
            "frontend-modern/public/docs/API.md must match docs/API.md",
        )

    def test_maintenance_scope_startup_and_docker_continuity_matches_backend(
        self,
    ) -> None:
        doc = normalized(API_DOC)
        pub_src = ALERT_INTENT_PUB.read_text(encoding="utf-8")

        self.assertIn("func (m *Monitor) ensurePVEGuestsPublishedForAlerts(", pub_src)
        self.assertIn("resourceStoreNeedsColdPublish(store)", pub_src)

        for phrase in (
            "`resource` applies only to that exact resource and is never inherited by descendants",
            "including Proxmox VMs and containers under a node, PBS datastores, and Docker containers running on a covered host or linked Proxmox VM/node",
            "publishes missing Proxmox/PBS poll resources before alert evaluation",
            "resolves linked Docker container ancestry across host continuity and linked Proxmox VMs/nodes",
            "holds across the first polls after a host reboot restarts Pulse itself",
            "without inheriting `resource`-only windows to descendants",
            "`v6.10.0` and `v6.11.0-rc.2` do not include this startup and linked-Docker continuity fix",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

    def test_auto_register_bounded_dns_and_gate_matches_backend(self) -> None:
        doc = normalized(API_DOC)
        dns_src = REGISTRATION_DNS.read_text(encoding="utf-8")

        self.assertIn("type registrationGate struct", dns_src)
        self.assertIn("context.WithTimeout(ctx, 2*time.Second)", dns_src)
        self.assertIn("registrationDNSWorkers = 32", dns_src)
        self.assertIn("registrationDNSLimit = 10 * time.Second", dns_src)
        self.assertIn("d.covers(latest) && d.covers(candidates)", dns_src)

        for phrase in (
            "resolves configured Proxmox hostnames and incoming candidate addresses before taking the registration serialization gate",
            "bounding each DNS lookup to 2 seconds across up to 8 concurrent workers per request",
            "reusing both positive and negative results within that request",
            "Cancelled or timed-out callers leave the wait immediately instead of queuing behind an unresolvable hostname",
            "rechecks the configured hostname set after admission so concurrent registrations are included",
            "`v6.10.0` and `v6.11.0-rc.2` do not include this change",
            "Starting in `v6.12.0`, a request runs up to 32 lookups at once",
            "If the configured hostnames do not resolve within 10 seconds, the answer is HTTP `503` and nothing changes",
            "unless the hostnames resolve locally (for example via `/etc/hosts`)",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

    def test_unified_agent_auto_register_troubleshooting_matches_backend(self) -> None:
        self.assertEqual(
            AGENT_DOC.read_bytes(),
            AGENT_SHIPPED.read_bytes(),
            "frontend-modern/public/docs/UNIFIED_AGENT.md must match docs/UNIFIED_AGENT.md",
        )
        doc = normalized(AGENT_DOC)
        dns_src = REGISTRATION_DNS.read_text(encoding="utf-8")

        self.assertIn("type registrationGate struct", dns_src)
        self.assertIn("context.WithTimeout(ctx, 2*time.Second)", dns_src)
        self.assertIn("registrationDNSWorkers = 32", dns_src)

        for phrase in (
            "### Proxmox or PBS auto-registration times out or queues",
            "POST /api/auto-register",
            "On `v6.10.0` and `v6.11.0-rc.2`",
            "for example through local DNS or `/etc/hosts` on the Pulse host or container",
            "Do not rotate API tokens, delete saved connections, or reinstall agents just to clear a DNS-blocked registration queue.",
            "Starting in `v6.11.0` (including `v6.11.0-rc.3`, not in `v6.10.0` or `v6.11.0-rc.2`)",
            "before taking the registration serialization gate, bounds each lookup to 2 seconds across up to 8 concurrent workers per request",
            "reuses both positive and negative results within that request",
            "drops cancelled or timed-out callers from the wait immediately instead of queuing behind an unresolvable hostname",
            "Starting in `v6.12.0`, a request runs up to 32 lookups at once, and one agent whose address does not answer no longer holds up the others",
            "[Auto-Register (Public)](API.md#auto-register-public)",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

    def test_operator_state_monitoring_mode_and_restore_matches_runtime(self) -> None:
        doc = normalized(API_DOC)
        model_src = OPERATOR_STATE_MODEL.read_text(encoding="utf-8")
        api_src = OPERATOR_STATE_API.read_text(encoding="utf-8")
        fe_src = OPERATOR_STATE_FE.read_text(encoding="utf-8")

        for token in (
            'MonitoringModeNormal          ResourceMonitoringMode = "normal"',
            'MonitoringModeExpectedOffline ResourceMonitoringMode = "expected_offline"',
            'MonitoringModeMuted           ResourceMonitoringMode = "muted"',
            'LifecycleStateActive  ResourceLifecycleState = "active"',
            'LifecycleStateRetired ResourceLifecycleState = "retired"',
        ):
            with self.subTest(model_token=token):
                self.assertIn(token, model_src)

        self.assertIn('r.URL.Query().Get("view") == "lookup"', api_src)
        self.assertIn("buildNormalMonitoringOperatorStateInput(", fe_src)
        self.assertIn("badgeLabel: 'Alerts muted'", fe_src)
        self.assertIn("badgeLabel: 'Expected offline'", fe_src)
        self.assertIn("badgeLabel: 'Retired'", fe_src)

        for phrase in (
            'Add `?view=lookup` to receive HTTP 200 with `{"configured": false}` or `{"configured": true, "state": ...}` instead of HTTP 404 when unset.',
            "Per-resource alerting posture: `normal` (default), `expected_offline` (suppresses availability alerts for intentionally offline resources), or `muted` (stops alerts and Patrol attention).",
            "Operational lifecycle: `active` (default) or `retired` (removes the resource from alert attention and refuses automated remediation while keeping provider inventory discoverable).",
            'set `"monitoringMode": "normal"` and `"intentionallyOffline": false`, and `PUT` the full record back.',
            "do not delete or recreate a Proxmox or PBS connection to un-mute it.",
            "Starting in `v6.11.0` (including `v6.11.0-rc.3`, not in `v6.10.0` or `v6.11.0-rc.2`), the UI also surfaces **Alerts muted**, **Expected offline**, and **Retired** badges alongside direct **Resume monitoring** and **Resume normal monitoring** controls in **Proxmox → Backups → Backup servers** and **Alerts → Thresholds**",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

    def test_unified_resources_documents_source_status_collection_errors(self) -> None:
        doc = normalized(API_DOC)
        for phrase in (
            "Per-source collection status is reported separately in `sourceStatus`",
            "explicit provider collection failure (`error`, `failed`, or `unauthorized`)",
            "**Collection error**",
            "TrueNAS **Health Alerts**",
            "VMware/vSphere **Health Signals**",
            "quiet **Stale data** staleness",
            "borrowing an unrelated aggregate `health.reasons` (`telemetry_stale`) age",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

    def test_revoke_token_documents_superseded_agent_binding_recovery(self) -> None:
        binding_src = (ROOT / "internal/api/agent_exec_token_binding.go").read_text(encoding="utf-8")
        self.assertIn("bound_by_token_ids", binding_src)
        self.assertIn("bound_by_token_names", binding_src)

        doc = normalized(API_DOC)
        for phrase in (
            "`bound_by_token_ids`",
            "`bound_by_token_names`",
            "DELETE /api/security/tokens/<id>",
            "Settings → Security → API Access",
            "admitted on its next reconnect",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

    def test_sso_endpoints_document_timeout_and_trusted_origins(self) -> None:
        doc = normalized(API_DOC)
        for phrase in (
            "15-second HTTP client timeout",
            "PULSE_SSO_TRUSTED_ORIGINS",
            "169.254.1.1",
            "ignored in hosted Pulse Cloud",
            "NO_PROXY",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)


if __name__ == "__main__":
    unittest.main()
