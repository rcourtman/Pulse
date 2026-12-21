from pathlib import Path
import unittest


REPO_ROOT = Path(__file__).resolve().parents[2]
API_DOCS = [
    REPO_ROOT / "docs" / "API.md",
    REPO_ROOT / "frontend-modern" / "public" / "docs" / "API.md",
]
PROXY_AUTH_DOCS = [
    REPO_ROOT / "docs" / "PROXY_AUTH.md",
    REPO_ROOT / "frontend-modern" / "public" / "docs" / "PROXY_AUTH.md",
]
SECURITY_STATUS_CAPABILITIES_GO = (
    REPO_ROOT / "internal" / "api" / "security_status_capabilities.go"
)


class SecurityStatusCapabilitiesApiDocsTest(unittest.TestCase):
    def test_backend_exposes_documented_settings_capabilities(self) -> None:
        source = SECURITY_STATUS_CAPABILITIES_GO.read_text(encoding="utf-8")
        for marker in (
            'InfrastructureRead bool `json:"infrastructureRead"`',
            'AvailabilityRead bool `json:"availabilityRead"`',
            'ReportingRead bool `json:"reportingRead"`',
            'DiagnosticsRead  bool `json:"diagnosticsRead"`',
            'SystemLogsRead   bool `json:"systemLogsRead"`',
            'SystemSettingsRead bool `json:"systemSettingsRead"`',
            'PulseIntelligenceRead bool `json:"pulseIntelligenceRead"`',
            'PatrolRun bool `json:"patrolRun"`',
            'DiscoveryRead bool `json:"discoveryRead"`',
            'ActionApprove bool `json:"actionApprove"`',
            'AlertPolicyWrite    bool `json:"alertPolicyWrite"`',
            'BillingAdmin        bool `json:"billingAdmin"`',
        ):
            self.assertIn(marker, source)

    def test_api_docs_and_mirror_document_settings_capabilities_and_alert_policy_split(
        self,
    ) -> None:
        self.assertEqual(
            API_DOCS[0].read_text(encoding="utf-8"),
            API_DOCS[1].read_text(encoding="utf-8"),
            "docs/API.md and frontend-modern/public/docs/API.md must match",
        )
        for path in API_DOCS:
            text = path.read_text(encoding="utf-8")
            for required in (
                "`settingsCapabilities.alertPolicyWrite`",
                "`settingsCapabilities.infrastructureRead`",
                "**Org-bound settings (`infrastructureRead`, `availabilityRead`, `reportingRead`):**",
                "**Instance administration (`diagnosticsRead`, `systemLogsRead`, `systemSettingsRead`, `pulseIntelligenceRead`, `discoveryRead`, `billingAdmin`):**",
                "**Alert-policy writes (`alertPolicyWrite`):**",
                "`PUT /api/alerts/config`",
                "`PUT /api/alerts/deadman/config`",
                "`PUT /api/alerts/intent-policies`",
                "`POST /api/alerts/activate`",
                "`DELETE /api/alerts/history`",
                "**Delegated operational actions (`patrolRun`, `actionApprove`):**",
                "`POST /api/ai/patrol/run`",
                "`/api/ai/approvals` and `/api/actions/pending`",
            ):
                self.assertIn(required, text, f"{path} missing: {required}")

    def test_proxy_auth_docs_and_mirror_document_non_admin_capabilities(self) -> None:
        self.assertEqual(
            PROXY_AUTH_DOCS[0].read_text(encoding="utf-8"),
            PROXY_AUTH_DOCS[1].read_text(encoding="utf-8"),
            "docs/PROXY_AUTH.md and frontend-modern/public/docs/PROXY_AUTH.md must match",
        )
        for path in PROXY_AUTH_DOCS:
            text = path.read_text(encoding="utf-8")
            for required in (
                'Non-admin proxy users receive `detailLevel: "authenticated"` on `GET /api/security/status`',
                "`settingsCapabilities.alertPolicyWrite`",
                "`settingsCapabilities.actionApprove`",
            ):
                self.assertIn(required, text, f"{path} missing: {required}")


if __name__ == "__main__":
    unittest.main()
