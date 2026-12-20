#!/usr/bin/env python3
"""Keep existing login help distinct by credential source and failure path.

These are documentation/source-consistency checks, not authentication or
installed recovery tests. No credentials, network or service changes are used.
"""

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]


def section(heading: str) -> str:
    text = (ROOT / "docs/TROUBLESHOOTING.md").read_text(encoding="utf-8")
    return " ".join(text.split(heading + "\n", 1)[1].split("\n#### ", 1)[0].split())


class LoginTroubleshootingDocsTest(unittest.TestCase):
    def test_unread_saved_settings_are_not_treated_as_removed_connections(self):
        text = section('#### Signed in, but saved infrastructure settings are unavailable')
        for expected in (
            'Settings → Infrastructure → Manage', 'current account and organisation',
            'does **not** establish that the connection was removed',
            'Monitoring access and permission to manage saved connections are different',
            'Retry saved configuration', 'read, not a save, connection test or removal',
            'Reload before making changes', 'do not repeat a refused Test or Save',
            'do not widen token scopes', 'bypass CSRF checks',
            'A failed read does not prove an empty inventory',
            'check the existing state before any further write',
            'Do not remove and recreate the connection',
            'replacement secrets', 'certificate verification, fingerprints and collection scope',
            'not proof of polling', 'request path without query strings',
            'do not run Diagnostics or replay a mutation', 'network exports private',
        ):
            with self.subTest(statement=expected):
                self.assertIn(expected, text)
        doc = (ROOT / 'docs/TROUBLESHOOTING.md').read_text(encoding='utf-8')
        quick = doc.split('## Choose the affected workflow\n', 1)[1].split('\n## ', 1)[0]
        self.assertIn('#signed-in-but-saved-infrastructure-settings-are-unavailable', quick)

    def test_saved_settings_recovery_matches_the_read_only_ui_action(self):
        workspace = (ROOT / 'frontend-modern/src/components/Settings/InfrastructureWorkspace.tsx').read_text()
        panel = workspace.split('const renderUnavailableSavedConfiguration =', 1)[1].split(
            'const renderConnectionSlot =', 1)[0]
        self.assertIn('This does not confirm removal.', panel)
        self.assertIn('Retry saved configuration', panel)
        self.assertIn('onClick={() => void state.loadConnections()}', panel)
        for action in ('saveConnection(', 'testConnection(', 'deleteConnection('):
            self.assertNotIn(action, panel)
        reader = (ROOT / 'frontend-modern/src/components/Settings/platformSettingsReader.ts').read_text()
        self.assertIn('if (![401, 403].includes(apiErrorStatus(error) ?? 0)) return false;', reader)
        self.assertIn('Reload before making changes.', reader)
        self.assertIn("eventBus.on('org_switched'", reader)
        for platform in ('VMware', 'TrueNAS'):
            hook = (ROOT / f'frontend-modern/src/components/Settings/use{platform}SettingsPanelState.ts').read_text()
            self.assertIn('createPlatformConnectionPanelCore', hook)

    def test_local_credentials_use_actual_precedence_and_file_format(self):
        text = section('#### "Invalid username or password" after setup')
        for expected in (
            "stop repeated password guesses", "username and client IP",
            "Deployment-supplied", "take precedence", "running password unchanged",
            "60 characters", "Compose YAML interpolation", "Docker `--env-file`",
            "different quoting rules", "do not blindly replace every `$` with `$$`",
            "CONFIGURATION.md#private-docker-authentication-file",
            "keeping hashes and resolved deployment configuration private",
            "#i-forgot-my-password", "not setup or re-enrolment",
        ):
            with self.subTest(statement=expected):
                self.assertIn(expected, text)
        self.assertNotIn("Use `$$2a$$...`", text)

    def test_browser_sso_and_api_failures_are_not_treated_as_one_password_problem(self):
        text = section("#### Cannot login / 401 Unauthorized")
        for expected in (
            "Browser session", "missing or expired session, not a wrong password",
            "same public Pulse URL", "fresh browser session",
            "Preserve any working administrator session", "SSO or proxy login",
            "PROXY_AUTH.md", "missing trusted proxy headers", "API client",
            "missing or invalid API token", "even when browser login works",
            "insufficient permissions or failed CSRF protection",
            "do not disable those checks or reset the password",
        ):
            with self.subTest(statement=expected):
                self.assertIn(expected, text)
        self.assertNotIn("- Clear browser cookies.", text)

    def test_lockout_rate_limit_and_identifier_reset_are_distinct(self):
        text = section("#### Cannot login / 401 Unauthorized")
        for expected in (
            "Account locked", "remaining wait", "separately to username and client IP",
            "clearing cookies does not reset it", "Too many requests", "429",
            "rate limiting, not proof that the password is wrong",
            "Wait rather than retrying rapidly, restarting Pulse or disabling authentication",
            "authenticated administrator", "`settings:write`", "CSRF protection",
            "resets one username or IP identifier at a time",
            "not a password, SSO account or every lockout",
            "Do not assume resetting the username also clears a separately locked IP",
            "../SECURITY.md#manual-recovery-admin",
        ):
            with self.subTest(statement=expected):
                self.assertIn(expected, text)

    def test_reporting_preserves_state_and_does_not_request_secrets(self):
        text = section("#### Cannot login / 401 Unauthorized")
        for expected in (
            "private header-file examples", "../SECURITY.md#usage",
            "never a token or session cookie pasted into a command or URL",
            "request path (without query strings)", "passwords, hashes, cookies, tokens",
            "full headers", "Copy as cURL", "network exports private",
            "does not justify deleting configuration, recreating the data volume",
            "re-enrolling agents",
        ):
            with self.subTest(statement=expected):
                self.assertIn(expected, text)
        self.assertNotIn("```", text)  # Links to the established private recipe only.

    def test_guidance_still_matches_current_source_boundaries(self):
        router = (ROOT / "internal/api/router_auth.go").read_text(encoding="utf-8")
        login = router.split("func (r *Router) handleLogin(", 1)[1].split(
            "// handleResetLockout", 1
        )[0]
        for marker in (
            "GetLockoutInfo(loginReq.Username)", "GetLockoutInfo(clientIP)",
            '"account_locked"', "http.StatusForbidden", '"remainingMinutes"',
            '"rate_limit"', "http.StatusTooManyRequests", '"invalid_credentials"',
            "http.StatusUnauthorized",
        ):
            self.assertIn(marker, login)
        reset = router.split("func (r *Router) handleResetLockout(", 1)[1]
        for marker in ("RequireAdmin", "ensureSettingsWriteScope", "ResetLockout(resetReq.Identifier)"):
            self.assertIn(marker, reset)
        security = (ROOT / "internal/api/security.go").read_text(encoding="utf-8")
        self.assertIn("lockoutDuration   = 15 * time.Minute", security)
        auth = (ROOT / "internal/api/auth.go").read_text(encoding="utf-8")
        self.assertIn('"Invalid API token", http.StatusUnauthorized', auth)
        self.assertIn("ValidateAndExtendSession(cookie.Value)", auth)

    def test_quick_recovery_links_and_served_copy_do_not_invent_a_reset_ui(self):
        text = (ROOT / "docs/TROUBLESHOOTING.md").read_text(encoding="utf-8")
        quick = " ".join(text.split("### I forgot my password\n", 1)[1].split(
            "#### Recover the existing local administrator login", 1
        )[0].split())
        self.assertIn("../SECURITY.md#manual-recovery-admin", quick)
        self.assertNotIn("use the lockout reset in Pulse", quick)
        self.assertEqual(
            (ROOT / "docs/TROUBLESHOOTING.md").read_bytes(),
            (ROOT / "frontend-modern/public/docs/TROUBLESHOOTING.md").read_bytes(),
        )

    def test_proxy_auth_origin_checks_match_router_and_served_copy(self):
        doc_path = ROOT / "docs/PROXY_AUTH.md"
        mirror_path = ROOT / "frontend-modern/public/docs/PROXY_AUTH.md"
        self.assertEqual(doc_path.read_bytes(), mirror_path.read_bytes())

        doc = doc_path.read_text(encoding="utf-8")
        origin_section = doc.split("### Origin checks on proxy-authenticated writes\n", 1)[1].split(
            "\n## ", 1
        )[0]
        for expected in (
            "non-exempt `/api/` requests carrying valid proxy-auth headers",
            "`Sec-Fetch-Site: cross-site`",
            "including reads",
            "`X-Requested-With: XMLHttpRequest`",
            "`Sec-Fetch-Site: same-site`",
            "admits safe reads (`GET`, `HEAD`, `OPTIONS`)",
            "HTTP Basic credentials (`Authorization: Basic ...`) or an API token",
            "`ALLOWED_ORIGINS` admits an exact listed origin for Basic auth",
            "`*` does not grant credentialed access",
            "any CORS grant (including `*`) for API tokens",
            "`PULSE_TRUSTED_PROXY_CIDRS`",
            "`X-CSRF-Token`",
        ):
            with self.subTest(statement=expected):
                self.assertIn(expected, origin_section)

        router = (ROOT / "internal/api/router.go").read_text(encoding="utf-8")
        for marker in (
            'isValidProxyAuthRequest(r.config, req) && isCrossSiteBrowserRequest(req)',
            '!originMayUseCredentials && isCrossSiteBasicAuthWrite(req)',
            '!originHasCORSGrant && isCrossSiteAPITokenWrite(req)',
            'case "cross-site":',
            'if requestIsPulseWebClient(req)',
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, router)

    def test_sso_return_error_guidance_matches_login_screen_mapping(self):
        text = section("#### Cannot login / 401 Unauthorized")
        for expected in (
            "OIDC.md#-troubleshooting",
            "`oidc_error` and `saml_error`",
            "`oidc_init_failed`",
            "`nonce_mismatch`",
            "`missing_subject`",
            "`provider_not_initialized`",
            "`access_denied`",
            "safe generic notice for unrecognised codes without reflecting arbitrary query text",
        ):
            with self.subTest(statement=expected):
                self.assertIn(expected, text)

        sso_err = (ROOT / "frontend-modern/src/components/SSOReturnError.tsx").read_text(encoding="utf-8")
        for marker in (
            "case 'oidc_init_failed':",
            "case 'nonce_mismatch':",
            "case 'missing_subject':",
            "case 'provider_not_initialized':",
            "case 'access_denied':",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, sso_err)

    def test_same_host_sso_outbound_boundary_routing_matches_oidc_guide(self):
        text = section("#### Cannot login / 401 Unauthorized")
        for expected in (
            "OIDC.md#outbound-network-boundaries-for-idp-fetches",
            "169.254.1.1",
            "same-origin redirects",
            "`PULSE_SSO_TRUSTED_ORIGINS`",
            "ignored on hosted Pulse Cloud",
            "`NO_PROXY`",
            "15-second OIDC IdP request timeout",
        ):
            with self.subTest(statement=expected):
                self.assertIn(expected, text)

        oidc_doc = (ROOT / "docs/OIDC.md").read_text(encoding="utf-8")
        self.assertIn("### Outbound network boundaries for IdP fetches", oidc_doc)
        self.assertIn("PULSE_SSO_TRUSTED_ORIGINS", oidc_doc)
        self.assertEqual(
            (ROOT / "docs/TROUBLESHOOTING.md").read_bytes(),
            (ROOT / "frontend-modern/public/docs/TROUBLESHOOTING.md").read_bytes(),
        )


if __name__ == "__main__":
    unittest.main()
