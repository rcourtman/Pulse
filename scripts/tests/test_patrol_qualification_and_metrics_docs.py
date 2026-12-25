#!/usr/bin/env python3
"""Source-bound regression checks for Unified Nav, Patrol Qualification, and Prometheus docs."""

from __future__ import annotations

import json
import re
import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parents[2]


class TestPatrolQualificationAndMetricsDocs(unittest.TestCase):
    def test_migration_unified_nav_uses_real_pmg_route_and_shortcut_gating(self) -> None:
        source_doc = (ROOT / "docs/MIGRATION_UNIFIED_NAV.md").read_text(encoding="utf-8")
        shipped_doc = (
            ROOT / "frontend-modern/public/docs/MIGRATION_UNIFIED_NAV.md"
        ).read_text(encoding="utf-8")
        self.assertEqual(source_doc, shipped_doc)

        proxmox_model = (
            ROOT / "frontend-modern/src/features/proxmox/proxmoxPageModel.ts"
        ).read_text(encoding="utf-8")
        self.assertIn(
            "{ id: 'mail', label: 'Mail Gateway', path: '/proxmox/mail' }",
            proxmox_model,
        )

        shortcuts_hook = (
            ROOT / "frontend-modern/src/hooks/useKeyboardShortcuts.ts"
        ).read_text(encoding="utf-8")
        self.assertIn("filterPlatformNavigationShortcuts(", shortcuts_hook)
        self.assertIn("options.patrolVisible?.() === false", shortcuts_hook)

        self.assertIn("| `/infrastructure?source=pmg` | `/proxmox/mail`", source_doc)
        self.assertNotIn("/proxmox/mail-gateway", source_doc)
        self.assertIn("visible configured platforms", source_doc)
        self.assertIn("AI/Patrol is enabled and configured", source_doc)
        self.assertIn("`Cmd+K` / `Ctrl+K`", source_doc)

    def test_patrol_qualification_doc_matches_checked_in_scenarios_and_concurrency(self) -> None:
        source_doc = (ROOT / "docs/AI_PATROL_QUALIFICATION.md").read_text(encoding="utf-8")
        shipped_doc = (
            ROOT / "frontend-modern/public/docs/AI_PATROL_QUALIFICATION.md"
        ).read_text(encoding="utf-8")
        self.assertEqual(source_doc, shipped_doc)
        normalized = " ".join(source_doc.split())

        scenarios_dir = ROOT / "tests/qualification/patrol/scenarios"
        scenario_ids = sorted(
            json.loads(path.read_text(encoding="utf-8"))["id"]
            for path in scenarios_dir.glob("*.json")
        )
        self.assertGreater(len(scenario_ids), 0)
        for scenario_id in scenario_ids:
            with self.subTest(scenario_id=scenario_id):
                self.assertIn(f"`{scenario_id}`", source_doc)

        ai_config = (ROOT / "internal/config/ai.go").read_text(encoding="utf-8")
        self.assertIn("MaxConcurrentInvestigations          = 3", ai_config)
        queue_go = (ROOT / "internal/ai/patrol_investigation_queue.go").read_text(
            encoding="utf-8"
        )
        self.assertIn("const maxDeferredInvestigations = 64", queue_go)

        self.assertNotIn(
            "Patrol has one investigation slot and declines a finding raised while it is busy.",
            normalized,
        )
        self.assertNotIn(
            "Subscription model routes serve one call at a time and Patrol has one investigation slot",
            normalized,
        )
        self.assertIn("up to 3 investigations in parallel", normalized)
        self.assertIn("up to 64 waiting findings queued critical-first", normalized)
        self.assertIn("clamp concurrency to 1", normalized)

    def test_prometheus_metrics_doc_covers_all_registered_go_metrics(self) -> None:
        doc = (ROOT / "docs/monitoring/PROMETHEUS_METRICS.md").read_text(encoding="utf-8")
        routes_go = (ROOT / "internal/cloudcp/routes.go").read_text(encoding="utf-8")
        config_go = (ROOT / "internal/cloudcp/config.go").read_text(encoding="utf-8")
        self.assertIn('mux.Handle("/metrics", adminAuth(metricsHandler))', routes_go)
        self.assertIn('envOrDefaultBool("CP_PUBLIC_METRICS", false)', config_go)
        self.assertIn('os.Getenv("CP_ADMIN_KEY")', config_go)
        self.assertIn("`CP_ADMIN_KEY`", doc)
        self.assertIn("`CP_PUBLIC_METRICS=true`", doc)

        discovered: set[str] = set()
        for base in (ROOT / "internal", ROOT / "pkg", ROOT / "cmd"):
            if not base.is_dir():
                continue
            for path in base.rglob("*.go"):
                if path.name.endswith("_test.go"):
                    continue
                text = path.read_text(encoding="utf-8", errors="ignore")
                if "prometheus" not in text:
                    continue
                for match in re.finditer(
                    r'Namespace:\s*"([^"]+)".*?Subsystem:\s*"([^"]+)".*?Name:\s*"([^"]+)"',
                    text,
                    re.S,
                ):
                    if len(match.group(0)) < 300:
                        discovered.add(
                            f"{match.group(1)}_{match.group(2)}_{match.group(3)}"
                        )
                for match in re.finditer(r'NewDesc\(\s*"(pulse_[a-z0-9_]+)"', text):
                    discovered.add(match.group(1))
                for match in re.finditer(
                    r'BuildFQName\(\s*"pulse",\s*"([^"]+)",\s*"([^"]+)"\)', text
                ):
                    discovered.add(f"pulse_{match.group(1)}_{match.group(2)}")
                for match in re.finditer(r'Name:\s*"(pulse_[a-z0-9_]+)"', text):
                    discovered.add(match.group(1))

        self.assertGreaterEqual(len(discovered), 95)
        missing = sorted(name for name in discovered if name not in doc)
        self.assertEqual(missing, [], f"Undocumented Prometheus metrics: {missing}")

    def test_prometheus_metrics_doc_explains_proxmox_registration_check_series(self) -> None:
        doc = (ROOT / "docs/monitoring/PROMETHEUS_METRICS.md").read_text(encoding="utf-8")
        section = doc.split("### Check whether Proxmox registration checks finished", 1)[1].split(
            "\n## ", 1
        )[0]
        normalized = " ".join(section.split())

        for required in (
            "`pulse_monitor_proxmox_registration_check_inflight`",
            "`pulse_monitor_proxmox_registration_check_responses_total`",
            '`instance_type="pve"`',
            '`"pbs"`',
            "pre-lock hostname resolution",
            "2 seconds per lookup across up to 32 workers per request, or 8 before `v6.12.0`",
            "waiting for the registration lock",
            "Cancelled or timed-out client requests leave the gauge immediately",
            "`registered: false`",
            "does not show that the caller received the response",
            "cannot establish exact overlap",
            "absent series on an older build means unobserved, not zero",
        ):
            self.assertIn(required, normalized)

        dns_go = (ROOT / "internal/api/configapi/registration_dns.go").read_text(encoding="utf-8")
        self.assertIn("2*time.Second", dns_go)
        self.assertIn("registrationDNSWorkers = 32", dns_go)
        self.assertIn("case <-ctx.Done():", dns_go)

    def test_patrol_architecture_doc_matches_coverage_filesystems_scoping_and_handoff(self) -> None:
        source_doc = (ROOT / "docs/PATROL_ARCHITECTURE.md").read_text(encoding="utf-8")
        shipped_doc = (
            ROOT / "frontend-modern/public/docs/PATROL_ARCHITECTURE.md"
        ).read_text(encoding="utf-8")
        self.assertEqual(source_doc, shipped_doc)
        normalized = " ".join(source_doc.split())

        patrol_run = (ROOT / "internal/ai/patrol_run.go").read_text(encoding="utf-8")
        self.assertIn('const patrolRunErrorNoResources = "no_resources"', patrol_run)
        self.assertIn('const patrolNoResourcesSummary = "No resources checked"', patrol_run)
        self.assertIn("p.resourcesChecked > 0", patrol_run)

        history_go = (ROOT / "internal/ai/patrol_history_persistence.go").read_text(encoding="utf-8")
        self.assertIn("func correctEmptyPatrolVerdict(", history_go)

        fs_go = (ROOT / "internal/ai/patrol_host_filesystems.go").read_text(encoding="utf-8")
        self.assertIn("func patrolHostFilesystemReadings(", fs_go)
        self.assertIn("GetHostFilesystemPolicy(", fs_go)

        executor_go = (ROOT / "internal/ai/tools/executor.go").read_text(encoding="utf-8")
        self.assertIn("func (e *PulseToolExecutor) IntegrationPresence() IntegrationPresence", executor_go)

        telemetry_go = (ROOT / "internal/config/patrol_investigation_telemetry.go").read_text(encoding="utf-8")
        self.assertIn("func investigationMeasurementHandoff(", telemetry_go)

        for required in (
            '`errorCode: "no_resources"`',
            '`"No resources checked"`',
            "`correctEmptyPatrolVerdict`",
            "`PatrolService.GetStatus`",
            "`patrolHostFilesystemReadings`",
            "`GetHostFilesystemPolicy`",
            "`PulseToolExecutor.IntegrationPresence()`",
            "`ConfiguredIntegrations`",
            "`PatrolAnalyzeDocker`",
            "`PatrolAnalyzeStorage`",
            "`investigationMeasurementHandoff`",
            "`HandoffReason`",
        ):
            self.assertIn(required, normalized)

    def test_patrol_qualification_doc_matches_local_model_provenance_flags(self) -> None:
        source_doc = (ROOT / "docs/AI_PATROL_QUALIFICATION.md").read_text(encoding="utf-8")
        shipped_doc = (
            ROOT / "frontend-modern/public/docs/AI_PATROL_QUALIFICATION.md"
        ).read_text(encoding="utf-8")
        self.assertEqual(source_doc, shipped_doc)
        normalized = " ".join(source_doc.split())

        qualify_main = (ROOT / "cmd/patrol-qualify/main.go").read_text(encoding="utf-8")
        self.assertIn('"hardware-class"', qualify_main)
        self.assertIn('"cold-start-latency-ms"', qualify_main)
        self.assertIn('"warm-latency-ms"', qualify_main)

        for required in (
            "local model provenance",
            "model fingerprint",
            "quantization level",
            "`llama.cpp`",
            "`models.dev`",
            "`-hardware-class`",
            "`-cold-start-latency-ms`",
            "`-warm-latency-ms`",
        ):
            self.assertIn(required, normalized)


if __name__ == "__main__":
    unittest.main()
