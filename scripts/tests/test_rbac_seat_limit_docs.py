#!/usr/bin/env python3
"""Keep RBAC and API Help aligned with single-instance RBAC seat-limit enforcement.

Static source/document checks only: no live API call or RBAC mutation is performed.
"""

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]
RBAC_DOC = ROOT / "docs/RBAC.md"
RBAC_MIRROR = ROOT / "frontend-modern/public/docs/RBAC.md"
API_DOC = ROOT / "docs/API.md"
API_MIRROR = ROOT / "frontend-modern/public/docs/API.md"
AUDIT_DOC = ROOT / "docs/AUDIT_LOGGING.md"
LIMIT_SRC = ROOT / "internal/api/user_limit_enforcement.go"
HANDLER_SRC = ROOT / "internal/api/access_control_handlers.go"
PRESENTATION_SRC = ROOT / "frontend-modern/src/utils/rbacPresentation.ts"
PANEL_STATE_SRC = ROOT / "frontend-modern/src/components/Settings/useUserAssignmentsPanelState.ts"
PANEL_SRC = ROOT / "frontend-modern/src/components/Settings/UserAssignmentsPanel.tsx"
DIALOG_SRC = ROOT / "frontend-modern/src/components/Settings/UserAssignmentsDialog.tsx"
GATE_SRC = ROOT / "frontend-modern/src/components/Settings/useRBACFeatureGateState.ts"
ENTITLEMENT_SRC = ROOT / "pkg/licensing/entitlement_payload.go"


def plain(text: str) -> str:
    return " ".join(text.replace("**", "").replace("`", "").replace("*", "").split())


class RBACSeatLimitDocsTest(unittest.TestCase):
    def setUp(self) -> None:
        self.rbac_doc = RBAC_DOC.read_text(encoding="utf-8")
        self.rbac_plain = plain(self.rbac_doc)
        self.api_doc = API_DOC.read_text(encoding="utf-8")
        self.api_plain = plain(self.api_doc)
        self.audit_doc = AUDIT_DOC.read_text(encoding="utf-8")
        self.limit_src = LIMIT_SRC.read_text(encoding="utf-8")
        self.handler_src = HANDLER_SRC.read_text(encoding="utf-8")
        self.presentation_src = PRESENTATION_SRC.read_text(encoding="utf-8")
        self.panel_state_src = PANEL_STATE_SRC.read_text(encoding="utf-8")
        self.panel_src = PANEL_SRC.read_text(encoding="utf-8")
        self.dialog_src = DIALOG_SRC.read_text(encoding="utf-8")
        self.gate_src = GATE_SRC.read_text(encoding="utf-8")
        self.entitlement_src = ENTITLEMENT_SRC.read_text(encoding="utf-8")

    def test_shipped_mirrors_match_docs(self) -> None:
        self.assertEqual(RBAC_DOC.read_bytes(), RBAC_MIRROR.read_bytes())
        self.assertEqual(API_DOC.read_bytes(), API_MIRROR.read_bytes())

    def test_rbac_help_matches_backend_and_ui_seat_limit_contract(self) -> None:
        for token in (
            "func countSeatedRBACUsers(",
            "len(assignment.RoleIDs) > 0",
            "func enforceUserLimitForRBACAssignment(",
            "writeRBACStoreError(w, err)",
            "maxUsersLicenseGateKey",
        ):
            with self.subTest(limit_token=token):
                self.assertIn(token, self.limit_src)

        self.assertIn("case http.MethodPut, http.MethodPost:", self.handler_src)
        self.assertIn('"user_roles_seat_limit_denied"', self.handler_src)
        self.assertIn("USER_ACCESS_SEAT_LIMIT_COPY", self.presentation_src)
        self.assertIn(
            "User seat limit reached for this license. Remove a seated user or upgrade your license to assign more team members.",
            self.presentation_src,
        )
        self.assertIn("[400, 401, 402, 403, 404, 409, 422, 429]", self.panel_state_src)
        self.assertIn("if status.MaxUsers > 0 {", self.entitlement_src)
        self.assertIn("Key:     MaxUsersLicenseGateKey,", self.entitlement_src)
        self.assertIn("getRuntimeLimit('max_users')", self.gate_src)
        self.assertIn("if (!showUpgradePrompts()) return undefined;", self.gate_src)
        self.assertIn("{state.seatedUserCount()} of {limit()} seats used", self.panel_src)
        self.assertIn("Upgrade for unlimited seats", self.panel_src)
        self.assertIn("'View Business plan'", self.dialog_src)

        for phrase in (
            "License Seat Limits",
            "max_users",
            "at least one assigned role as a seated user",
            "empty role list ([]) do not occupy a seat",
            "omit max_users from /api/license/runtime-capabilities limits",
            "X of Y seats used",
            "Upgrade for unlimited seats",
            "commercial surfaces are hidden",
            'HTTP 402 (feature: "max_users")',
            "user_roles_seat_limit_denied",
            "Updating roles for an already-seated user or clearing a user's roles",
            "refuses the assignment rather than bypassing the seat limit",
            "402 seat-limit response is a definite rejection, not an unconfirmed save",
            "User seat limit reached for this license. Remove a seated user or upgrade your license to assign more team members.",
            "View Business plan",
            "keeps the role editor open with your draft selections intact",
        ):
            with self.subTest(rbac_phrase=phrase):
                self.assertIn(phrase, self.rbac_plain)

        self.assertIn("`user_roles_seat_limit_denied`", self.audit_doc)

    def test_api_help_matches_user_roles_seat_limit_contract(self) -> None:
        for phrase in (
            "PUT /api/admin/users/{username}/roles (also accepts POST)",
            "max_users",
            'HTTP 402 (feature: "max_users")',
            "user_roles_seat_limit_denied",
            "at least one assigned role count as seated",
            "Updating an already-seated user's roles or clearing roles",
            "store read errors fail closed",
        ):
            with self.subTest(api_phrase=phrase):
                self.assertIn(phrase, self.api_plain)
        self.assertIn("RBAC.md#license-seat-limits", self.api_doc)


if __name__ == "__main__":
    unittest.main()
