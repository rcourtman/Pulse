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
            "published `v6.10.0` and `v6.11.0-rc.2` do not yet include this startup and linked-Docker continuity fix",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

    def test_auto_register_bounded_dns_and_gate_matches_backend(self) -> None:
        doc = normalized(API_DOC)
        dns_src = REGISTRATION_DNS.read_text(encoding="utf-8")

        self.assertIn("type registrationGate struct", dns_src)
        self.assertIn("context.WithTimeout(ctx, 2*time.Second)", dns_src)
        self.assertIn("workers := min(8, len(names))", dns_src)
        self.assertIn("d.covers(latest) && d.covers(candidates)", dns_src)

        for phrase in (
            "resolves configured Proxmox hostnames and incoming candidate addresses before taking the registration serialization gate",
            "bounding each DNS lookup to 2 seconds across up to 8 concurrent workers per request",
            "reusing both positive and negative results within that request",
            "Cancelled or timed-out callers leave the wait immediately instead of queuing behind an unresolvable hostname",
            "rechecks the configured hostname set after admission so concurrent registrations are included",
            "Published `v6.10.0` and `v6.11.0-rc.2` do not yet include this change",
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
        self.assertIn("workers := min(8, len(names))", dns_src)

        for phrase in (
            "### Proxmox or PBS auto-registration times out or queues",
            "POST /api/auto-register",
            "On published `v6.10.0` and `v6.11.0-rc.2`",
            "for example through local DNS or `/etc/hosts` on the Pulse host or container",
            "Do not rotate API tokens, delete saved connections, or reinstall agents just to clear a DNS-blocked registration queue.",
            "On current `main` builds (not yet in `v6.10.0` or `v6.11.0-rc.2`)",
            "before taking the registration serialization gate, bounds each lookup to 2 seconds across up to 8 concurrent workers per request",
            "reuses both positive and negative results within that request",
            "drops cancelled or timed-out callers from the wait immediately instead of queuing behind an unresolvable hostname",
            "[Auto-Register (Public)](API.md#auto-register-public)",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)


if __name__ == "__main__":
    unittest.main()
