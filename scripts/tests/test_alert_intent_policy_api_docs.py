#!/usr/bin/env python3
"""Verify Alert Intent Policy API Help matches backend handlers and structs.

Anchors docs/API.md and its shipped in-app Help mirror
frontend-modern/public/docs/API.md to internal/api/alerting/alerts.go,
internal/alerts/config/intent.go, and internal/alerts/intent_policy.go.
"""

from __future__ import annotations

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]
API_DOC = ROOT / "docs/API.md"
API_SHIPPED = ROOT / "frontend-modern/public/docs/API.md"
ALERTING_DOC = ROOT / "docs/ALERTING.md"
ALERTING_SHIPPED = ROOT / "frontend-modern/public/docs/ALERTING.md"
ALERTS_HANDLER = ROOT / "internal/api/alerting/alerts.go"
INTENT_CONFIG = ROOT / "internal/alerts/config/intent.go"
INTENT_POLICY = ROOT / "internal/alerts/intent_policy.go"
INTENT_PANEL = ROOT / "frontend-modern/src/features/alerts/AlertIntentPolicyPanel.tsx"
INTENT_PRESENTATION = ROOT / "frontend-modern/src/utils/alertIntentPresentation.ts"
ALERTS_HELPERS = ROOT / "frontend-modern/src/features/alerts/helpers.ts"
INCIDENT_PRESENTATION = ROOT / "frontend-modern/src/utils/alertIncidentPresentation.ts"


def normalized(path: Path) -> str:
    return " ".join(path.read_text(encoding="utf-8").split())


class AlertIntentPolicyApiDocsTest(unittest.TestCase):
    def test_shipped_api_mirror_matches_source_doc(self):
        self.assertEqual(
            API_DOC.read_bytes(),
            API_SHIPPED.read_bytes(),
            "frontend-modern/public/docs/API.md must match docs/API.md",
        )

    def test_intent_policy_document_and_write_contract_matches_backend(self):
        doc = normalized(API_DOC)
        handler = ALERTS_HANDLER.read_text(encoding="utf-8")
        config = INTENT_CONFIG.read_text(encoding="utf-8")
        policy = INTENT_POLICY.read_text(encoding="utf-8")

        # Handler bounds, strict JSON, conflict status, and rollback.
        self.assertIn("http.MaxBytesReader(w, r.Body, 1<<20)", handler)
        self.assertIn("decoder.DisallowUnknownFields()", handler)
        self.assertIn("alerts.ErrAlertIntentPolicyRevisionConflict", handler)
        self.assertIn("http.StatusConflict", handler)
        self.assertIn("manager.LoadIntentPolicies(previous)", handler)

        # Config schema, bounds, and signal keys.
        self.assertIn("CurrentAlertIntentPolicySchemaVersion = 1", config)
        self.assertIn("maxAlertIntentGraceSeconds            = 30 * 24 * 60 * 60", config)
        self.assertIn('AlertIntentSignalDefault      AlertIntentSignal = "*"', config)
        self.assertIn('AlertIntentSignalOffline      AlertIntentSignal = "state.offline"', config)
        self.assertIn('AlertIntentSignalAvailability AlertIntentSignal = "incident.availability"', config)
        self.assertIn('backupOffline maxDeferralSeconds must be positive when enabled', config)

        # Precedence and revision increment in policy engine.
        self.assertIn('applyRules(m.intentPolicies.Defaults, "defaults")', policy)
        self.assertIn('applyRules(rules, "resourceTypes."+typeKey)', policy)
        self.assertIn('applyRules(rules, "resources."+candidateID)', policy)
        self.assertIn("normalized.Revision = m.intentPolicies.Revision + 1", policy)

        for token in (
            "### Alert intent policies",
            "GET /api/alerts/intent-policies",
            "PUT /api/alerts/intent-policies",
            "`schemaVersion` (currently `1`)",
            "`revision`",
            "`defaults`, `resourceTypes`, and `resources`",
            "`state.offline`",
            "`incident.availability`",
            "`metric.<name>`",
            "`graceSeconds` (`0` to `2592000`, i.e., 30 days)",
            "`honorOperatorState` (boolean, factory default `true`)",
            "`backupOffline` (allowed only on `state.offline` or `*`",
            "`postGraceSeconds` `0` to `2592000`",
            "`maxDeferralSeconds` `1` to `2592000` when `enabled` is `true`",
            "`defaults` → `resourceTypes` → `resources`",
            "returning `409` on a stale revision",
            "rejects bodies over 1 MiB or unknown JSON fields (`400`)",
            "rolls back the in-memory policy if persistence fails (`500`)",
        ):
            self.assertIn(token, doc)

    def test_intent_policy_preview_contract_matches_backend(self):
        doc = normalized(API_DOC)
        handler = ALERTS_HANDLER.read_text(encoding="utf-8")
        policy = INTENT_POLICY.read_text(encoding="utf-8")

        self.assertIn("http.MaxBytesReader(w, r.Body, 64*1024)", handler)
        for status_token in (
            '"clear"',
            '"expected_transient"',
            '"pending_grace"',
            '"would_activate"',
        ):
            self.assertIn(status_token, policy)
        self.assertIn(
            "Availability probe failure thresholds are evaluated before alert grace.",
            policy,
        )

        for token in (
            "POST /api/alerts/intent-policies/preview",
            "Evaluates the **saved** policy without mutating live alert state",
            "rejects bodies over 64 KiB or unknown JSON fields (`400`)",
            "`resourceId`, `resourceType`, `signal`, and `conditionActive`",
            "`firstMatchedAt`, `backupActive`, and `backupObservedAt`",
            "`clear`, `expected_transient`, `pending_grace`, or `would_activate`",
            "`condition_clear`",
            "`operator_maintenance`",
            "`backup_active`",
            "`backup_grace_cap_exceeded`",
            "`grace_period`",
            "`eligible`",
            "`firstMatchedAt`, `eligibleAt`, `hardCapAt`, `remainingSeconds`",
            "`operator_state`, `backup`",
            "availability probe failure thresholds are evaluated before alert grace",
        ):
            self.assertIn(token, doc)

    def test_alerting_help_matches_intent_panel_and_recovery_labels(self):
        self.assertEqual(
            ALERTING_DOC.read_bytes(),
            ALERTING_SHIPPED.read_bytes(),
            "frontend-modern/public/docs/ALERTING.md must match docs/ALERTING.md",
        )
        doc = normalized(ALERTING_DOC)
        panel_src = INTENT_PANEL.read_text(encoding="utf-8")
        presentation_src = INTENT_PRESENTATION.read_text(encoding="utf-8")
        helpers_src = ALERTS_HELPERS.read_text(encoding="utf-8")
        incident_src = INCIDENT_PRESENTATION.read_text(encoding="utf-8")

        # Alert intent defaults, saved overrides list, preview provenance, and read-only gating (#6937).
        self.assertIn("createSignal(true)", panel_src)
        self.assertIn("Saved resource overrides", panel_src)
        self.assertIn("Not in current inventory", panel_src)
        self.assertIn("Confirm remove", panel_src)
        self.assertIn("Preview is available for listed resources, not machine disks or sensors.", panel_src)
        self.assertIn("Defaults have unsaved edits.", panel_src)
        self.assertIn("Preview checks the saved policy.", panel_src)
        for source_label in (
            "built-in default",
            "global default",
            "resource override",
            "legacy timing rule",
        ):
            self.assertIn(f"'{source_label}'", presentation_src)
            self.assertIn(f"`{source_label}`", doc)

        for token in (
            "Stay quiet during maintenance or when expected offline",
            "(`honorOperatorState=true`)",
            "**Saved resource overrides**",
            "**Not in current inventory**",
            "**Remove override**",
            "**Confirm remove**",
            "**Preview current policy** always evaluates the saved policy",
            "Preview is available for listed resources, not machine disks or sensors.",
            "Accounts without alert-policy write permission can still inspect saved defaults",
        ):
            self.assertIn(token, doc)

        # Non-recovery History closure badges (#6930) and plain-language system alert labels (#6934).
        for badge in ("moved to agent", "runtime muted", "closed"):
            self.assertIn(badge, incident_src)
            self.assertIn(f"**{badge}**", doc)

        for label in (
            "Monitoring stalled",
            "Watchdog Delivery",
            "Monitoring Interruption",
            "Watchdog State",
            "Notification Delivery",
            "Backup Evaluation",
            "Metrics Persistence",
            "Availability Check",
        ):
            self.assertIn(f"'{label}'", helpers_src)
            self.assertIn(label, doc)


if __name__ == "__main__":
    unittest.main()
