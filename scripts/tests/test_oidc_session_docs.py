#!/usr/bin/env python3
"""Keep OIDC help honest about existing session and revocation boundaries.

Documentation/source consistency only: this does not exercise an IdP, browser
session, token exchange or installed access removal.
"""

from pathlib import Path
import re
import unittest


ROOT = Path(__file__).resolve().parents[2]
GUIDE = ROOT / "docs/OIDC.md"


def guide_section(start, end):
    text = GUIDE.read_text(encoding="utf-8")
    return " ".join(text.split(start, 1)[1].split(end, 1)[0].split())


def assert_callback_setup(case, guide):
    setup = " ".join(guide.split("## 🚀 Quick Start", 1)[1].split("## ⚙️ Configuration", 1)[0].split())
    markers = ("Keep a working, independent administrator login", "Prepare the IdP application",
               "Configure access before saving", "Save, then register the actual callback",
               "Verify without replacing the working login", "Only after verifying SSO")
    positions = []
    for marker in markers:
        case.assertIn(marker, setup)
        positions.append(setup.index(marker))
    case.assertEqual(positions, sorted(positions))
    for marker in ("Show access restrictions & role mapping", "New UI providers are enabled on save",
                   "do not register a guessed ID", "not the callback, user claims",
                   "an intended non-admin cannot use administrator controls",
                   "does not create or restore local credentials"):
        case.assertIn(marker, setup)


def assert_group_claim_advice(case, guide):
    case.assertNotIn("Requires the `groups` scope/claim", guide)
    case.assertNotIn("Ensure your IdP includes the `groups` scope", guide)
    for marker in ("a `groups` scope is not universally supported", "not a scope name",
                   "Entra ID has no `groups` scope", "alone neither supplies group membership"):
        case.assertIn(marker, " ".join(guide.split()))


def assert_login_restriction_setup(case, guide, callback):
    section = guide.split("### Access Control\n", 1)[1].split(
        "### Group-to-Role Mapping\n", 1)[0]
    setup = " ".join(re.sub(r"(?m)^> ?", "", section).split())
    for boundary in (
        "every non-empty list must match",
        "Entries within one list are alternatives",
        "does not bypass the other lists",
        "An empty group list skips only that check",
        "any domain and email restrictions still apply",
        "does not grant instance administrator privileges by itself",
        "[Check admin access in a separate browser session](#-quick-start)",
        "keep your independent administrator login even after SSO works",
    ):
        case.assertIn(boundary, setup)
    case.assertNotIn("allows every IdP user to sign in", setup)
    case.assertNotIn("removing the local administrator", setup)
    # Keep the explanation next to setup, bound to the actual independent
    # callback gates. This is source consistency, not an IdP login proof.
    gates = callback.split("// Apply access restrictions from SSO provider config", 1)[1].split(
        "// RBAC:", 1)[0]
    for condition, failure in (
        ("if len(provider.AllowedEmails) > 0 && !matchesValue(email, provider.AllowedEmails)", "email_restricted"),
        ("if len(provider.AllowedDomains) > 0 && !matchesDomain(email, provider.AllowedDomains)", "domain_restricted"),
        ("if len(provider.AllowedGroups) > 0", "group_restricted"),
    ):
        case.assertIn(condition, gates)
        branch = gates.split(condition, 1)[1].split("\n\t}", 1)[0]
        case.assertIn(f'"{failure}"', branch)
        case.assertIn("return", branch)
    case.assertIn("if !intersects(groups, provider.AllowedGroups)", gates)
    case.assertNotIn("else if", gates)


def assert_configuration_sources(case, guide, configuration):
    case.assertNotIn("locks those fields in the UI", guide)
    case.assertNotIn("environment variables to lock the configuration", configuration)
    case.assertNotIn("lock the corresponding UI fields", configuration)
    setup = guide.split("### Access Control", 1)[0]
    case.assertIn("[configuration sources](#configuration-sources)", setup)
    section = " ".join(guide.split("### Configuration sources\n", 1)[1].split())
    for boundary in (
        "do not override a saved provider", "Setting `OIDC_ENABLED=false` does not disable a saved provider",
        "`OIDC_ENABLED=true`", "provider_managed_by_environment", "HTTP 409",
        "editable-looking form", "persisted record takes precedence", "name or ID alone",
        "Do not delete it, add a duplicate", "active private configuration source",
        "independent administrator recovery", "recreation/redeployment, not just a restart",
        "Never put the client secret in a command or report", "separate browser session",
        "does not revoke existing sessions",
    ):
        case.assertIn(boundary, section)
    advanced = configuration.split("<summary><strong>Advanced: OIDC / SSO</strong></summary>", 1)[1].split("</details>", 1)[0]
    case.assertIn("OIDC.md#configuration-sources", advanced)
    case.assertIn("Enable the legacy provider", advanced)
    callback = next(line for line in advanced.splitlines() if "`OIDC_REDIRECT_URL`" in line)
    case.assertIn("<public-url>/api/oidc/callback", callback)
    case.assertNotIn("<provider-id>", callback)


def assert_discovery_test_scope(case, handlers):
    oidc = handlers.split("func (r *Router) testOIDCConnection(", 1)[1].split(
        "// SSO Metadata Preview", 1)[0]
    # Match the discovery verdict, not a punctuation-sensitive success slogan.
    # These source checks complement the executable OIDC issuer-parity tests.
    for condition, error in (
        ('if discovery.Issuer == "" {', '"missing_discovery_issuer"'),
        ('if discovery.Issuer != cfg.IssuerURL {', '"issuer_mismatch"'),
    ):
        case.assertIn(condition, oidc)
        branch = oidc.split(condition, 1)[1].split("\n\t}", 1)[0]
        case.assertIn("return SSOTestResponse{", branch)
        case.assertIn("Success: false", branch)
        case.assertIn(error, branch)
        case.assertLess(oidc.index(condition), oidc.index("details := &SSOTestDetails{"))
    before_success, success = oidc.rsplit("\n\treturn SSOTestResponse{", 1)
    case.assertIn("Success: true", success)
    # The verdict may have a selected prefix, but every successful result
    # must include the sign-in limitation in the returned message itself.
    message = re.search(
        r'(?m)^\t\tMessage:\s+(?:(?P<prefix>\w+)\s+\+\s+)?"(?P<literal>[^"\n]*)",$', success
    )
    case.assertIsNotNone(message, "missing successful discovery message")
    literal = message["literal"]
    case.assertIn("Client credentials and sign-in have not been tested.", literal)
    if prefix := message["prefix"]:
        after_issuer_checks = before_success.split("details := &SSOTestDetails{", 1)[1]
        complete = re.search(rf'(?m)^\t{re.escape(prefix)} := "([^"\n]*)"$', after_issuer_checks)
        case.assertIsNotNone(complete, "missing default for the returned discovery message prefix")
        literal = complete[1]
    case.assertIn("exact issuer match", literal)


def assert_role_assignment_audit_scope(case, guide, callback):
    mapping = " ".join(guide.split("### Group-to-Role Mapping", 1)[1].split(
        "### Sessions and `offline_access`", 1)[0].split())
    case.assertIn("Successful non-empty assignments get an audit event.", mapping)
    case.assertIn("Clearing roles does not.", mapping)
    case.assertNotIn("Role changes are logged to the audit log for compliance tracking", mapping)
    # Source consistency only. A role clear is still applied by the callback,
    # but its successful empty result does not enter this audit branch.
    roles = callback.split("if authManager := internalauth.GetManager(); authManager != nil {", 1)[1].split(
        "// Stamp issuer/client", 1)[0]
    case.assertIn("applySSORoleAssignments(", roles)
    case.assertRegex(roles, re.compile(
        r'} else if len\(rolesToAssign\) > 0 \{\s*'
        r'LogAuditEventForTenant\(GetOrgID\(req.Context\(\)\), "sso_oidc_role_assignment"'
    ))


def assert_provider_inventory_check(case, panel):
    # Follow the visible recovery control, not an obsolete inline spelling.
    # This is source consistency only; transport/browser tests prove execution.
    notice = panel.split("const InventoryCheckNotice:", 1)[1].split("\n  return (", 1)[0]
    case.assertRegex(notice, r">\s*Check saved providers\s*</Button>")
    if "onClick={() => void loadProviders(true)}" in notice:
        return
    handlers = re.findall(r"onClick=\{(\w+)\}", notice)
    case.assertEqual(len(handlers), 1)
    callback = re.search(
        rf"const {re.escape(handlers[0])} = \(\) => \{{(.*?)\n  \}};",
        panel, re.DOTALL,
    )
    case.assertIsNotNone(callback)
    body = re.sub(r"//[^\n]*", "", callback.group(1))
    calls = [call for call in re.findall(r"\b(\w+)\s*\(", body) if call != "if"]
    case.assertEqual(calls.count("loadProviders"), 1)
    case.assertLessEqual(set(calls), {"loadProviders", "clearTimeout", "focus"})


def assert_refresh_source(case, auth, store):
    # Follow the captured store through scheduling and conditional completion.
    # The old free-function/global-write spellings cannot establish these
    # claims after refresh ownership moved into SessionStore.
    case.assertIn("store := GetSessionStore()", auth)
    case.assertIn("session := store.GetSession(cookie.Value)", auth)
    case.assertIn("go store.refreshOIDCSessionTokens(cfg, cookie.Value, session)", auth)
    marker = "func (store *SessionStore) refreshOIDCSessionTokens("
    case.assertIn(marker, auth)
    refresh = auth.split(marker, 1)[1]
    for expected in (
        "attempt := store.beginOIDCRefresh(sessionToken, session)",
        "defer store.endOIDCRefresh(sessionToken, attempt)",
        "if oidcCfg == nil", "if err != nil",
        "if !store.completeOIDCRefresh(sessionToken, attempt, nil)",
        "if !store.completeOIDCRefresh(sessionToken, attempt, result)",
    ):
        case.assertIn(expected, refresh)
    for forbidden in (
        "GetSessionStore().InvalidateSession", "GetSessionStore().UpdateOIDCTokens",
        "resolveGroupRoles", "AllowedGroups",
    ):
        case.assertNotIn(forbidden, refresh)

    marker = "func (s *SessionStore) completeOIDCRefresh("
    case.assertIn(marker, store)
    completion = store.split(marker, 1)[1].split("// UpdateOIDCTokens", 1)[0]
    for expected in (
        "s.oidcRefreshes[key] != attempt", "session != attempt.session",
        "!sameOIDCRefreshSource(session, &attempt.snapshot)",
        "!now.Before(session.ExpiresAt)",
        "if result == nil {", "delete(s.sessions, key)",
        "session.OIDCRefreshToken = result.RefreshToken",
        "session.OIDCAccessTokenExp = result.Expiry",
        "session.ExpiresAt = renewedSessionExpiry(session, now)",
        "s.mu.Unlock()\n\ts.save()", "return true",
    ):
        case.assertIn(expected, completion)
    invalidation, success = completion.split("if result == nil {", 1)[1].split("} else {", 1)
    case.assertIn("delete(s.sessions, key)", invalidation)
    case.assertIn("session.OIDCRefreshToken = result.RefreshToken", success)
    case.assertNotIn("defer s.mu.Unlock()", completion)
    case.assertLess(completion.index("s.save()"), completion.index("return true"))


class OIDCSessionDocsTest(unittest.TestCase):
    def test_configuration_sources_do_not_promise_global_field_locks(self):
        assert_configuration_sources(self, GUIDE.read_text(),
                                     (ROOT / "docs/CONFIGURATION.md").read_text())

    def test_configuration_source_checks_reject_old_or_unsafe_advice(self):
        guide, configuration = GUIDE.read_text(), (ROOT / "docs/CONFIGURATION.md").read_text()
        for before, after in (
            ("do not override a saved provider", "override every saved provider"),
            ("persisted record\n  takes precedence", "environment record takes precedence"),
            ("name or ID alone", "name and ID are proof"),
            ("does not revoke existing sessions", "revokes existing sessions"),
        ):
            with self.subTest(regression=before):
                self.assertIn(before, guide)
                with self.assertRaises(AssertionError):
                    assert_configuration_sources(self, guide.replace(before, after), configuration)
        with self.assertRaises(AssertionError):
            assert_configuration_sources(self, guide, configuration.replace(
                "<public-url>/api/oidc/callback", "<public-url>/api/oidc/<provider-id>/callback"))

    def test_configuration_source_advice_matches_legacy_selection_and_rejections(self):
        oidc = (ROOT / "internal/config/oidc.go").read_text()
        load = oidc.split("func LegacyOIDCConfigFromEnv(", 1)[1].split("// Validate", 1)[0]
        self.assertIn('envValue("OIDC_ENABLED")', load)
        self.assertIn("if !enabledSet || !truthyEnv(enabledRaw)", load)
        self.assertIn('DefaultOIDCCallbackPath = "/api/oidc/callback"', oidc)
        sources = (ROOT / "internal/config/sso.go").read_text()
        apply = sources.split("func ApplyLegacyOIDCEnvProvider(", 1)[1].split("// GetProvider", 1)[0]
        self.assertIn("if existing != nil {", apply)
        self.assertIn("if existing.RuntimeManaged {\n\t\t\t*existing = *provider\n\t\t}", apply)
        self.assertLess(apply.index("return false", apply.index("if existing != nil {")),
                        apply.index("c.Providers = append"))
        handlers = (ROOT / "internal/api/identity_sso_handlers.go").read_text()
        for action in ("Update", "Delete"):
            handler = handlers.split(f"func (r *Router) handle{action}SSOProvider(", 1)[1].split("\nfunc ", 1)[0]
            branch = handler.split("if existing.RuntimeManaged {", 1)[1].split("\n\t}", 1)[0]
            self.assertIn("http.StatusConflict", branch)
            self.assertIn('"provider_managed_by_environment"', branch)
            self.assertIn("return", branch)

    def test_login_allowlists_are_not_described_as_bypasses(self):
        callback = (ROOT / "internal/api/oidc_handlers.go").read_text()
        assert_login_restriction_setup(self, GUIDE.read_text(), callback)

    def test_login_restriction_consistency_rejects_misleading_help_or_gate_drift(self):
        guide = GUIDE.read_text()
        callback = (ROOT / "internal/api/oidc_handlers.go").read_text()
        mutations = (
            ("guide", "every non-empty list must match", "any non-empty list can match"),
            ("guide", "An empty group list skips only that check",
             "An empty group list allows every IdP user to sign in"),
            ("guide", "even after SSO works.", "until SSO works."),
            ("guide", "even after SSO works.",
             "even after SSO works. Before relying on SSO-only access or removing the local administrator, check your role."),
            ("callback", "if len(provider.AllowedDomains) > 0 && !matchesDomain(email, provider.AllowedDomains)",
             "else if len(provider.AllowedDomains) > 0 && !matchesDomain(email, provider.AllowedDomains)"),
            ("callback", '"email_restricted"', '"another_error"'),
            ("callback", "if !intersects(groups, provider.AllowedGroups)", "if false"),
        )
        for target, before, after in mutations:
            with self.subTest(regression=target + ":" + before):
                original = guide if target == "guide" else callback
                self.assertIn(before, original)
                changed = original.replace(before, after, 1)
                with self.assertRaises(AssertionError):
                    assert_login_restriction_setup(
                        self, changed if target == "guide" else guide,
                        changed if target == "callback" else callback,
                    )

    def test_unconfirmed_changes_use_a_read_without_promising_recovery(self):
        guide = GUIDE.read_text()
        recovery = " ".join(guide.split("### A provider change could not be confirmed", 1)[1].split())
        for expected in (
            "Do not repeat the change", "independent administrator session open",
            "Check saved providers", "discards the open draft, including any typed secret",
            "without repeating the change or running a connection test",
            "versions without that button", "Do not bypass the warning through the API",
            "Callback / Redirect URL", "not a duplicate provider",
            "Open **Edit** without saving", "snapshot at that time",
            "earlier request cannot still finish", "unknown, not empty or unchanged",
            "unexpectedly missing, stop without adding or deleting anything",
            "configuration-load failure can look like an empty list",
            "does not confirm which client secret is stored",
            "does not prove working sign-in, intended permissions or revoked sessions",
            "[separate-session checks in Quick Start](#-quick-start)",
            "Keep secrets, cookies and full responses private",
        ):
            self.assertIn(expected, recovery)
        self.assertNotIn("```", recovery)
        # Keep existing troubleshooting visible in its established order.
        self.assertLess(guide.index("### Safe diagnosis"), guide.index("### A provider change could not be confirmed"))

    def test_provider_check_instructions_match_the_read_only_control(self):
        state = (ROOT / "frontend-modern/src/components/Settings/useSSOProvidersState.ts").read_text()
        panel = (ROOT / "frontend-modern/src/components/Settings/SSOProvidersPanel.tsx").read_text()
        assert_provider_inventory_check(self, panel)
        self.assertIn("retry: false", state)
        inventory = state.split("const readProviderInventory = async", 1)[1].split("const cancelProviderRead", 1)[0]
        self.assertRegex(inventory, r"if \(unconfirmedChange\(\) && !previous\) \{\s+clearEditor\(\);")
        self.assertIn("apiFetch('/api/security/sso/providers', requestOptions(controller))", inventory)
        self.assertIn("!Array.isArray(data.providers)", inventory)
        self.assertLess(inventory.index("!Array.isArray(data.providers)"), inventory.index("setUnconfirmedChange(null)"))
        for mutation in ("method:", "handleSave(", "handleDelete(", "testProvider("):
            self.assertNotIn(mutation, inventory)
        detail = state.split("const openEditModal = async", 1)[1].split("const beginMutation", 1)[0]
        self.assertIn("requestOptions(controller)", detail)
        self.assertNotIn("method:", detail)

    def test_provider_check_accepts_inline_read_and_rejects_write_or_duplicate_read(self):
        panel = (ROOT / "frontend-modern/src/components/Settings/SSOProvidersPanel.tsx").read_text()
        check_control = "onClick={checkSavedProviders}\n        >\n          Check saved providers"
        assert_provider_inventory_check(
            self, panel.replace(check_control, check_control.replace(
                "{checkSavedProviders}", "{() => void loadProviders(true)}",
            ), 1),
        )
        for before, after in (
            (check_control, check_control.replace("{checkSavedProviders}", "{handleSave}")),
            ("const read = loadProviders(true);", "const read = handleSave();"),
            ("const read = loadProviders(true);", "const read = loadProviders(true);\n    handleDelete('saved');"),
            ("const read = loadProviders(true);", "const read = loadProviders(true);\n    apiFetch('/api/security/sso/providers', { method: 'POST' });"),
            ("const read = loadProviders(true);", "const read = loadProviders(true);\n    void loadProviders(true);"),
        ):
            with self.subTest(regression=after):
                self.assertIn(before, panel)
                with self.assertRaises(AssertionError):
                    assert_provider_inventory_check(self, panel.replace(before, after, 1))

    def test_role_assignment_audit_does_not_promise_events_for_cleared_roles(self):
        callback = (ROOT / "internal/api/oidc_handlers.go").read_text()
        assert_role_assignment_audit_scope(self, GUIDE.read_text(), callback)

    def test_role_assignment_audit_consistency_rejects_overclaims_and_source_drift(self):
        guide = GUIDE.read_text()
        callback = (ROOT / "internal/api/oidc_handlers.go").read_text()
        mutations = (
            ("guide", "Successful non-empty assignments get an audit event. Clearing roles does not.",
             "Role changes are logged to the audit log for compliance tracking."),
            ("callback", "} else if len(rolesToAssign) > 0 {", "} else if len(rolesToAssign) >= 0 {"),
            ("callback", '"sso_oidc_role_assignment"', '"another_event"'),
        )
        for target, before, after in mutations:
            with self.subTest(regression=target + ":" + before):
                original = guide if target == "guide" else callback
                self.assertIn(before, original)
                changed = original.replace(before, after, 1)
                with self.assertRaises(AssertionError):
                    assert_role_assignment_audit_scope(
                        self, changed if target == "guide" else guide,
                        changed if target == "callback" else callback,
                    )

    def test_setup_orders_callback_and_access_before_cutover(self):
        assert_callback_setup(self, GUIDE.read_text())

    def test_generic_group_advice_does_not_break_entra(self):
        assert_group_claim_advice(self, GUIDE.read_text())

    def test_provider_examples_copy_the_saved_callback(self):
        text = guide_section("## 📚 Provider Examples", "## 🔧 Troubleshooting")
        self.assertNotIn("Create the provider in Pulse first", text)
        self.assertNotIn("<provider-id>", text)
        self.assertIn("Prepare the Entra app registration and client credentials first", text)
        self.assertIn("Complete the redirect registration before signing in", text)
        self.assertIn("secret value from step 2", text)
        self.assertIn("Do **not** add `groups`", text)
        self.assertIn("compatibility path", text)

    def test_setup_matches_existing_form_and_discovery_test(self):
        panel = (ROOT / "frontend-modern/src/components/Settings/SSOProvidersPanel.tsx").read_text()
        oidc_fields = panel.split("{/* OIDC-specific fields */}", 1)[1].split(
            "{/* SAML-specific fields */}", 1
        )[0]
        self.assertIn(
            "Create the provider in Pulse. Then copy its Callback / Redirect URL from the saved provider card",
            " ".join(oidc_fields.split()),
        )
        self.assertIn("access restrictions & role mapping", panel)
        self.assertIn('label="Group Role Mappings"', panel)
        model = (ROOT / "frontend-modern/src/components/Settings/ssoProvidersModel.ts").read_text()
        defaults = model.split("export const createEmptyProviderForm", 1)[1].split("});", 1)[0]
        self.assertIn("id: ''", defaults)
        self.assertIn("enabled: true", defaults)
        self.assertIn("oidcScopes: 'openid profile email'", defaults)
        handlers = (ROOT / "internal/api/identity_sso_handlers.go").read_text()
        create = handlers.split("func (r *Router) handleCreateSSOProvider", 1)[1].split(
            "func (r *Router) handleUpdateSSOProvider", 1)[0]
        self.assertIn("provider.ID = uuid.NewString()", create)
        assert_discovery_test_scope(self, handlers)

    def test_discovery_consistency_rejects_false_green_regressions(self):
        handlers = (ROOT / "internal/api/identity_sso_handlers.go").read_text()
        mutations = (
            ('if discovery.Issuer == "" {', 'if false {'),
            ('if discovery.Issuer != cfg.IssuerURL {', 'if false {'),
            ('"missing_discovery_issuer"', '"ignored_missing_issuer"'),
            ('"issuer_mismatch"', '"ignored_issuer_mismatch"'),
            ("with an exact issuer match.", "successfully."),
            ("Client credentials and sign-in have not been tested.", "Sign-in is ready."),
        )
        for before, after in mutations:
            with self.subTest(regression=before):
                self.assertIn(before, handlers)
                with self.assertRaises(AssertionError):
                    assert_discovery_test_scope(self, handlers.replace(before, after, 1))

    def test_cookie_server_and_idp_lifetimes_are_distinct(self):
        text = guide_section("### Sessions and `offline_access`", "#### Changing or removing access")
        for expected in (
            "different lifetimes", "does not guarantee a 30- or 90-day",
            "actually issue a refresh token", "SSO can work without",
            "browser session cookie", "__Host-pulse_session", "pulse_session",
            "24-hour lifetime", "sliding expiry", "not extend the browser cookie",
            "pulse_csrf", "3 hours 55 minutes", "4-hour server-side CSRF token TTL",
            "up to 8 active tokens per session", "GET /api/*",
            "proactively rotates valid cookies with less than 30 minutes remaining",
            "coalesced over 30 seconds",
            "request-driven, not continuous polling", "before refresh completes",
        ):
            self.assertIn(expected, text)
        self.assertNotIn("browser cookies with a **24-hour lifetime**", text)
        saml_text = guide_section("### SAML browser binding, sessions, and Single Logout", "## 🔧 Troubleshooting")
        self.assertIn("24-hour browser session cookie and 3-hour 55-minute `pulse_csrf` cookie lifecycle", saml_text)
        csrf_store = (ROOT / "internal/api/csrf_store.go").read_text(encoding="utf-8")
        for marker in (
            "maxCSRFTokensPerSession = 8",
            "csrfTokenTTL            = 4 * time.Hour",
            "csrfCookieGraceWindow   = 5 * time.Minute",
            "csrfProactiveRefreshWindow  = 30 * time.Minute",
            "csrfProactiveCoalesceWindow = 30 * time.Second",
        ):
            self.assertIn(marker, csrf_store)

    def test_token_exchange_failure_is_not_confused_with_missing_provider(self):
        text = guide_section("### Sessions and `offline_access`", "#### Changing or removing access")
        for expected in (
            "token exchange", "invalidates that Pulse session",
            "Failure to initialise the provider", "no matching enabled provider",
            "skips refresh", "changed issuer/client ID", "encrypted when persisted",
            "never publish session files",
        ):
            self.assertIn(expected, text)
        self.assertNotIn("automatically invalidated", text)

    def test_login_claims_and_provider_changes_do_not_promise_revocation(self):
        text = guide_section("#### Changing or removing access", "## 📚 Provider Examples")
        for expected in (
            "every non-empty restriction must pass", "applied at login",
            "does **not** re-evaluate", "existing Pulse session or role assignments",
            "Disabling or deleting a provider", "must not be treated as revoking",
            "independent administrator login", "Block future sign-ins",
            "Pro/Business RBAC", "RBAC.md#removing-user-access", "provider-scoped identity",
            "active Pulse sessions", "later authorised SSO login can recreate",
            "not proof that an old session lost access", "targeted user removal is unavailable",
            "network or authenticated reverse-proxy access boundary",
            "blocking only the IdP login is not enough", "Do not disable Pulse authentication",
        ):
            self.assertIn(expected, text)

    def test_diagnosis_does_not_request_debug_restart_or_secrets(self):
        text = guide_section("### Safe diagnosis", "\0")
        for expected in (
            "existing login error", "claim names locally", "not paste a full IdP response",
            "Do not enable Debug or restart", "locally reviewed, redacted error",
            "client secrets", "authorization codes", "ID/access/refresh tokens",
            "full callback query strings", "HAR exports", "Copy as cURL",
            "Never disable TLS verification or access restrictions",
        ):
            self.assertIn(expected, text)
        self.assertNotIn("```", text)
        self.assertNotIn("LOG_LEVEL=debug", GUIDE.read_text())

    def test_session_and_refresh_claims_match_source(self):
        router = (ROOT / "internal/api/router_auth.go").read_text()
        session = router.split("func (r *Router) establishOIDCSession(", 1)[1].split(
            "// handleLogin", 1
        )[0]
        self.assertIn("24*time.Hour", session)
        self.assertEqual(session.count("MaxAge:   86400") + session.count("MaxAge: 86400"), 1)
        self.assertIn("MaxAge: csrfCookieMaxAge(24 * time.Hour)", session)
        store = (ROOT / "internal/api/session_store.go").read_text()
        sliding = store.split("func (s *SessionStore) ValidateAndExtendSession(", 1)[1]
        self.assertIn("now.After(session.ExpiresAt)", sliding)
        self.assertIn("session.ExpiresAt = renewedSessionExpiry(session, now)", sliding)
        self.assertIn("expiry := now.Add(session.OriginalDuration)", store)
        self.assertIn("const sessionMaxAge = 90 * 24 * time.Hour", store)
        self.assertIn("Every session ends 90 days after sign-in", GUIDE.read_text())
        auth = (ROOT / "internal/api/auth.go").read_text()
        assert_refresh_source(self, auth, store)

    def test_refresh_consistency_rejects_ownership_and_persistence_regressions(self):
        auth = (ROOT / "internal/api/auth.go").read_text()
        store = (ROOT / "internal/api/session_store.go").read_text()
        mutations = (
            ("auth", "go store.refreshOIDCSessionTokens(cfg, cookie.Value, session)",
             "go GetSessionStore().refreshOIDCSessionTokens(cfg, cookie.Value, session)"),
            ("auth", "if !store.completeOIDCRefresh(sessionToken, attempt, nil)", "if false"),
            ("auth", "if !store.completeOIDCRefresh(sessionToken, attempt, result)", "if false"),
            ("store", "session != attempt.session", "false"),
            ("store", "if result == nil {\n\t\tdelete(s.sessions, key)",
             "if result == nil {\n\t\t// Invalidation accidentally omitted"),
            ("store", "session.OIDCRefreshToken = result.RefreshToken",
             "// Rotated refresh token accidentally omitted"),
            ("store", "s.mu.Unlock()\n\ts.save()\n\treturn true\n}", "s.mu.Unlock()\n\treturn true\n}"),
            ("store", "s.mu.Unlock()\n\ts.save()\n\treturn true\n}", "s.save()\n\ts.mu.Unlock()\n\treturn true\n}"),
        )
        for source, before, after in mutations:
            with self.subTest(source=source, regression=before):
                original = auth if source == "auth" else store
                self.assertIn(before, original)
                changed = original.replace(before, after, 1)
                with self.assertRaises(AssertionError):
                    assert_refresh_source(self, changed if source == "auth" else auth,
                                          changed if source == "store" else store)

    def test_claim_gating_and_targeted_removal_match_source(self):
        callback = (ROOT / "internal/api/oidc_handlers.go").read_text()
        for marker in ("len(provider.AllowedEmails) > 0", "len(provider.AllowedDomains) > 0",
                       "len(provider.AllowedGroups) > 0", "applySSORoleAssignments"):
            self.assertIn(marker, callback)
        providers = (ROOT / "internal/api/identity_sso_handlers.go").read_text()
        mutations = providers.split("func (r *Router) handleUpdateSSOProvider(", 1)[1].split(
            "func (r *Router) saveSSOConfig(", 1
        )[0]
        self.assertNotIn("InvalidateUserSessions", mutations)
        self.assertNotIn("InvalidateSession", mutations)
        remove = (ROOT / "internal/api/access_control_handlers.go").read_text()
        self.assertIn("InvalidateUserSessions(username)", remove)
        self.assertIn('"Cannot remove your own user access"', remove)
        rbac = (ROOT / "docs/RBAC.md").read_text()
        self.assertIn("### Removing User Access", rbac)
        self.assertIn("Requires:", rbac)

    def test_exact_directory_groups_and_edit_read_retry_match_source(self):
        access = guide_section("### Access Control", "### Group-to-Role Mapping")
        for expected in (
            "commas or new lines",
            "containing commas or `=` in double quotes",
            "Leaving a restriction field blank clears it on save",
            "Separators alone or unmatched quotes are rejected before saving",
        ):
            self.assertIn(expected, access)
        mapping = guide_section("### Group-to-Role Mapping", "### Sessions and `offline_access`")
        for expected in (
            "`group=roleId` pairs separated by commas or new lines",
            "containing commas or `=` in double quotes",
            '"Ops, East"=viewer',
            "Duplicate groups or incomplete `group=roleId` pairs are rejected before sending a save",
            "Leaving the field blank clears saved mappings",
        ):
            self.assertIn(expected, mapping)
        recovery = guide_section("### A provider change could not be confirmed", "### Configuration sources")
        for expected in (
            "Could not open settings. Try Edit again.",
            "read failed without submitting any change",
            "Select **Edit** again to retry only that read",
        ):
            self.assertIn(expected, recovery)

        model = (ROOT / "frontend-modern/src/components/Settings/ssoProvidersModel.ts").read_text()
        for marker in (
            "Allowed Groups: check the separators and double quotes.",
            "Group Role Mappings: enter each group only once.",
            "Group Role Mappings: enter complete group=roleId pairs. Check double quotes.",
            "A blank field deliberately clears it. Separators alone are not a group list.",
        ):
            self.assertIn(marker, model)
        panel = (ROOT / "frontend-modern/src/components/Settings/SSOProvidersPanel.tsx").read_text()
        for marker in (
            "Double-quote names with commas",
            'e.g. "Ops, East"=viewer',
            "getSSOProviderDetailsLoadErrorMessage()",
        ):
            self.assertIn(marker, panel)
        presentation = (ROOT / "frontend-modern/src/utils/ssoProviderPresentation.ts").read_text()
        self.assertIn("Could not open settings. Try Edit again.", presentation)

    def test_enabled_oidc_openid_scope_requirement_matches_source(self):
        config_section = guide_section("## ⚙️ Configuration", "### Access Control")
        for expected in (
            "Enabled providers with custom scopes must include the exact `openid` token.",
            "Include openid in Scopes, or clear Scopes to use the defaults. Nothing was saved.",
            "Leaving **Scopes** blank uses the defaults.",
            "Disabled drafts and unchanged scopes on already-enabled providers remain editable.",
        ):
            self.assertIn(expected, config_section)

        handlers = (ROOT / "internal/api/identity_sso_handlers.go").read_text()
        scope_check = handlers.split("func validateSSOOIDCScopeWrite(", 1)[1].split(
            "// providerIDRegex", 1
        )[0]
        for marker in (
            'var errSSOOIDCOpenIDScopeRequired = errors.New("Include openid in Scopes, or clear Scopes to use the defaults. Nothing was saved.")',
        ):
            self.assertIn(marker, handlers)
        for marker in (
            "!next.Enabled || next.Type != config.SSOProviderTypeOIDC || next.OIDC == nil || len(next.OIDC.Scopes) == 0",
            "slices.Equal(previous.OIDC.Scopes, next.OIDC.Scopes)",
            'if token == "openid"',
            "return errSSOOIDCOpenIDScopeRequired",
        ):
            self.assertIn(marker, scope_check)

    def test_sso_issuer_binding_and_mapping_revocation_match_source(self):
        mapping = guide_section("### Group-to-Role Mapping", "### Sessions and `offline_access`")
        for expected in (
            "replaces the user's saved roles with only the mapped roles that still exist",
            "sign-in is refused (`session_failed`)",
            "Clearing all **Group Role Mappings** on a provider withdraws roles that an earlier mapping saved",
            "preserving roles assigned manually by an administrator",
            "refuses the stale callback (`invalid_state`)",
        ):
            self.assertIn(expected, mapping)

        changing = guide_section("#### Changing or removing access", "## 📚 Provider Examples")
        for expected in (
            "binds to its original verified issuer",
            "separate issuer-scoped principals rather than inheriting saved roles from the previous identity provider",
            "never migrated from an unverified OIDC address (`email_verified: false`)",
            "Roles saved under a plain username do not move.",
        ):
            self.assertIn(expected, changing)

        rbac = " ".join((ROOT / "docs/RBAC.md").read_text(encoding="utf-8").split())
        for expected in (
            "binds that principal to its original verified issuer",
            "separate issuer-scoped principals on subsequent logins instead of transferring saved manual roles",
            "replaces the user's saved roles with only the mapped roles that exist, and refuses sign-in (`session_failed`)",
            "Removing all group role mappings from a provider clears roles that an earlier mapping saved",
            "keeping roles assigned manually by an administrator",
        ):
            self.assertIn(expected, rbac)

        identity = (ROOT / "internal/api/auth_principal_identity.go").read_text()
        for marker in (
            "func stableSSOPrincipalForIssuer(",
            "registry.GetOrBindProviderOriginalIssuer(",
            "if originalIssuer != iss {",
            "return stableSSOPrincipalWithIssuer(providerType, providerID, iss, subject)",
            "ssoUnknownOriginalIssuerSentinel",
            "principalAssignment.RolesFromMapping",
            "errSSORolesNotReplaced",
        ):
            self.assertIn(marker, identity)

        handlers = (ROOT / "internal/api/identity_sso_handlers.go").read_text()
        self.assertIn("retargetedOrRemoved := updated == nil || ssoProviderIssuerChanged(prev, updated)", handlers)
        self.assertIn("r.bindSSOProviderOriginalIssuer(prev, retargetedOrRemoved)", handlers)

        oidc_cb = (ROOT / "internal/api/oidc_handlers.go").read_text()
        for marker in (
            'if !emailUnverified && strings.Contains(email, "@") {',
            "errors.Is(err, errSSORolesNotReplaced)",
            'err == errSSOCallbackPolicyChanged',
            'r.redirectOIDCError(w, req, entry.ReturnTo, "invalid_state")',
            'r.redirectOIDCError(w, req, entry.ReturnTo, "session_failed")',
        ):
            self.assertIn(marker, oidc_cb)

        saml_cb = (ROOT / "internal/api/saml_handlers.go").read_text()
        for marker in (
            "errors.Is(roleErr, errSSORolesNotReplaced)",
            "errors.Is(err, errSSOCallbackPolicyChanged)",
            'r.redirectSAMLError(w, req, relayState, "invalid_state")',
            'r.redirectSAMLError(w, req, relayState, "session_failed")',
        ):
            self.assertIn(marker, saml_cb)

    def test_saml_setup_binding_slo_and_security_headers_match_source(self):
        saml_section = guide_section("## SAML 2.0 Single Sign-On", "## 🔧 Troubleshooting")
        for expected in (
            "/api/saml/{id}/metadata",
            "/api/saml/{id}/acs",
            "/api/saml/{id}/login",
            "<public-url>/saml/{id}",
            "Check SAML metadata",
            "Check the IdP SSO URL format only",
            "signRequests",
            "10 minutes",
            "1,024 outstanding entries",
            "__Host-pulse_saml_login",
            "pulse_saml_login",
            "one-time same-origin repost form",
            "Allow IdP-initiated SSO",
            "24-hour browser session cookie",
            "missing_subject",
            "saml_role_assignment",
            "invalid_state",
            "POST /api/saml/{id}/logout",
            "/api/saml/{id}/slo",
            "IdP-initiated Single Logout",
            "IdP-initiated logout not supported",
        ):
            self.assertIn(expected, saml_section)

        troubleshoot = guide_section("## 🔧 Troubleshooting", "### Safe diagnosis")
        for expected in ("saml_validation_failed", "missing_subject", "provider_not_initialized"):
            self.assertIn(expected, troubleshoot)

        rbac = " ".join((ROOT / "docs/RBAC.md").read_text(encoding="utf-8").split())
        self.assertIn("`sso_oidc_role_assignment` events for OIDC providers and `saml_role_assignment` events for SAML providers", rbac)

        security_doc = " ".join((ROOT / "SECURITY.md").read_text(encoding="utf-8").split())
        for expected in (
            "upgrade-insecure-requests",
            "Strict-Transport-Security: `max-age=31536000; includeSubDomains; preload`",
            "PULSE_TRUSTED_PROXY_CIDRS",
            "[SAML 2.0 SSO guide](docs/OIDC.md#saml-20-single-sign-on)",
        ):
            self.assertIn(expected, security_doc)

        saml_service = (ROOT / "internal/api/saml_service.go").read_text(encoding="utf-8")
        for marker in (
            "samlRequestTTL        = 10 * time.Minute",
            "maxSAMLRequestEntries = 1024",
            'endpoints.entityID = baseURL + "/saml/" + providerID',
            'acsPath = "/api/saml/" + providerID + "/acs"',
            'metadataPath = "/api/saml/" + providerID + "/metadata"',
            '"/api/saml/" + providerID + "/slo"',
            "if s.config.SignRequests {",
        ):
            self.assertIn(marker, saml_service)

        saml_handlers = (ROOT / "internal/api/saml_handlers.go").read_text(encoding="utf-8")
        for marker in (
            'cookieNameSAMLLogin       = "pulse_saml_login"',
            'cookieNameSAMLLoginSecure = "__Host-pulse_saml_login"',
            "writeSAMLACSRepost(w, req)",
            '"saml_validation_failed"',
            '"missing_subject"',
            '"provider_not_initialized"',
            '"saml_role_assignment"',
            '"IdP-initiated logout not supported"',
            "24*time.Hour",
        ):
            self.assertIn(marker, saml_handlers)

        sso_handlers = (ROOT / "internal/api/identity_sso_handlers.go").read_text(encoding="utf-8")
        for marker in (
            "Only the SAML SSO URL format was checked. Certificates and sign-in have not been tested.",
            "SAML metadata includes an IdP identity and an SSO URL. Sign-in has not been tested.",
            "No signing certificate could be read from the IdP metadata. Check that it includes an X.509 signing certificate. Sign-in has not been tested.",
        ):
            self.assertIn(marker, sso_handlers)

        security_go = (ROOT / "internal/api/security.go").read_text(encoding="utf-8")
        for marker in (
            '"upgrade-insecure-requests"',
            'w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains; preload")',
            "if shouldSetHSTS(r) {",
        ):
            self.assertIn(marker, security_go)

    def test_oidc_outbound_network_boundaries_match_runtime(self):
        guide = GUIDE.read_text(encoding="utf-8")
        self.assertIn("### Outbound network boundaries for IdP fetches", guide)
        self.assertIn("(#outbound-network-boundaries-for-idp-fetches)", guide)
        for phrase in (
            "public and private LAN/VLAN addresses",
            "loopback (`127.0.0.0/8`, `::1`)",
            "link-local (`169.254.0.0/16`, `fe80::/10`)",
            "`169.254.169.254`",
            "`metadata.google.internal`",
            "`metadata.goog`",
            "redirects must stay on the same origin",
            "rootless Podman",
        ):
            self.assertIn(phrase, guide)

        sso_outbound = (ROOT / "internal/api/sso_outbound.go").read_text(encoding="utf-8")
        for marker in (
            'AllowedSchemes:      []string{"http", "https"}',
            "AllowPrivateIPs:     true",
            "AllowLoopback:       allowLoopbackSSOFetch",
            "LocalAddressOrigins: ssoTrustedOrigins()",
        ):
            self.assertIn(marker, sso_outbound)

        outbound_http = (ROOT / "pkg/securityutil/outbound_http.go").read_text(encoding="utf-8")
        for marker in (
            '"loopback addresses are not allowed"',
            '"169.254.169.254"',
            '"link-local addresses are not allowed"',
            '"metadata.google.internal", "metadata.goog"',
            '"redirects must stay on the same origin"',
        ):
            self.assertIn(marker, outbound_http)

    def test_same_host_provider_guidance_matches_runtime_opt_in(self):
        section = guide_section(
            "### Outbound network boundaries for IdP fetches", "### Safe diagnosis"
        )
        for phrase in (
            "is rejected by default",
            "is listening on it and Pulse can reach it from inside its container",
            "rootless Podman's default `pasta` networking",
            "Use **Test** in the provider editor to check an address before you save it.",
            "`PULSE_SSO_TRUSTED_ORIGINS`",
            "**Exact `https://` origins only:**",
            "TLS verification stays on",
            "cloud metadata and credential endpoints, multicast, and unspecified addresses stay blocked for every origin",
            "there is no API or UI setting",
            "Hosted Pulse Cloud ignores it.",
            "also add the provider's host to `NO_PROXY`",
            "the opt-in never applies to the proxy connection",
            "plus the provider's CA bundle file if one is set",
        ):
            self.assertIn(phrase, section)
        self.assertNotIn("Pulse has no setting to allow these addresses for SSO.", section)

        # The loopback test exception stays test-only: the only runtime route
        # to loopback or link-local SSO destinations is the environment opt-in.
        sso_outbound = (ROOT / "internal/api/sso_outbound.go").read_text(encoding="utf-8")
        self.assertIn("var allowLoopbackSSOFetch bool", sso_outbound)
        self.assertIn('ssoTrustedOriginsEnv = "PULSE_SSO_TRUSTED_ORIGINS"', sso_outbound)
        self.assertIn("LocalAddressOrigins: ssoTrustedOrigins(),", sso_outbound)
        self.assertIn("if hosted {", sso_outbound)
        assignment = re.compile(r"allowLoopbackSSOFetch\s*=[^=]")
        env_reads = re.compile(r"ssoTrustedOriginsEnv|PULSE_SSO_TRUSTED_ORIGINS")
        for path in sorted((ROOT / "internal").rglob("*.go")) + sorted((ROOT / "pkg").rglob("*.go")):
            if path.name.endswith("_test.go"):
                continue
            text = path.read_text(encoding="utf-8")
            with self.subTest(path=str(path.relative_to(ROOT))):
                self.assertIsNone(assignment.search(text))
                if path.name != "sso_outbound.go":
                    self.assertIsNone(env_reads.search(text))

        outbound_http = (ROOT / "pkg/securityutil/outbound_http.go").read_text(encoding="utf-8")
        self.assertNotIn("AllowLinkLocal", outbound_http)
        # Metadata and credential endpoints are refused ahead of the opt-in.
        never_allowed = outbound_http.index("isNeverAllowedOutboundIP(ip)")
        self.assertLess(never_allowed, outbound_http.index("!localAddressOrigin"))
        # The dialer relaxes only on the round tripper's full-origin decision,
        # never on host and port alone.
        self.assertIn(
            "dialAllowsLocalAddressOrigin(ctx, opts.LocalAddressOrigins, host, port)",
            outbound_http,
        )
        self.assertNotIn("opts.LocalAddressOrigins.allowsHostPort(host, port))", outbound_http)
        self.assertIn("withLocalAddressOriginDecision(req, r.opts.LocalAddressOrigins)", outbound_http)
        origins = (ROOT / "pkg/securityutil/local_address_origins.go").read_text(encoding="utf-8")
        for marker in (
            'must use https://',
            "isMetadataServiceHostname(host)",
            "isNeverAllowedOutboundIP(ip)",
        ):
            self.assertIn(marker, origins)

    def test_oidc_idp_request_timeout_matches_runtime(self):
        troubleshoot = guide_section("## 🔧 Troubleshooting", "### Safe diagnosis")
        for phrase in (
            "IdP request or key-refresh timeout",
            "15-second per-request timeout",
            "OIDC discovery, JWKS key refreshes, token exchanges, and token refreshes",
            "matching the 15-second sign-in callback deadline",
            "both default and custom CA bundle clients",
            "retries a fresh fetch automatically without restarting Pulse",
            "15-second OIDC IdP request timeout",
            "A stalled `jwks_uri` refresh times out instead of blocking later sign-ins until Pulse restarts.",
        ):
            self.assertIn(phrase, troubleshoot)

        oidc_service = (ROOT / "internal/api/oidc_service.go").read_text(encoding="utf-8")
        for marker in (
            "const oidcHTTPClientTimeout = 15 * time.Second",
            "newOIDCHTTPClient(cfg.CABundle, httpTimeout)",
            "newSSOHTTPClient(timeout, nil)",
            "newSSOHTTPClient(timeout, tlsConfig)",
        ):
            self.assertIn(marker, oidc_service)

        oidc_handlers = (ROOT / "internal/api/oidc_handlers.go").read_text(encoding="utf-8")
        self.assertIn("context.WithTimeout(req.Context(), 15*time.Second)", oidc_handlers)

    def test_sso_management_authority_and_saml_fetch_limits_match_runtime(self):
        outbound = guide_section("### Outbound network boundaries for IdP fetches", "### Safe diagnosis")
        for phrase in (
            "30-second SAML metadata fetch timeout and 1 MiB cap",
            "SAML IdP metadata downloads from **IdP Metadata URL** use a 30-second HTTP client timeout and read at most 1 MiB of XML.",
        ):
            self.assertIn(phrase, outbound)

        authority = guide_section(
            "### Provider management authority",
            "### `invalid_client` after saving an OIDC provider",
        )
        for phrase in (
            "`admin` permission on users",
            "`GET /api/security/sso/providers`, `GET /api/security/sso/providers/{id}`, and `POST /api/security/sso/providers/metadata/preview` require `settings:read`",
            "`POST /api/security/sso/providers/test` requires `settings:write`",
            "`POST /api/security/sso/providers` and `PUT`/`DELETE /api/security/sso/providers/{id}` require an instance-wide full-access (`*`) API token that has no expiry and is unbound or bound only to the `default` organization.",
            "A narrower `settings:write` token, an expiring token or a token bound to a non-default organization is refused with HTTP 403.",
        ):
            self.assertIn(phrase, authority)

        saml_service = (ROOT / "internal/api/saml_service.go").read_text(encoding="utf-8")
        self.assertIn("return newSSOHTTPClient(30*time.Second, nil)", saml_service)
        self.assertIn("io.LimitReader(resp.Body, 1<<20)", saml_service)

        routes = (ROOT / "internal/api/router_routes_auth_security.go").read_text(encoding="utf-8")
        for marker in (
            'r.mux.HandleFunc("/api/security/sso/providers/test", RequirePermission(r.config, r.authorizer, auth.ActionAdmin, auth.ResourceUsers,',
            'r.mux.HandleFunc("/api/security/sso/providers/metadata/preview", RequirePermission(r.config, r.authorizer, auth.ActionAdmin, auth.ResourceUsers,',
            "if !ensureSSOProviderWrite(r.config, w, req)",
        ):
            self.assertIn(marker, routes)

        security_setup = (ROOT / "internal/api/security_setup_fix.go").read_text(encoding="utf-8")
        for marker in (
            "func ensureSSOProviderWrite(",
            "!tokenHasInstanceWideAuthority(callerToken)",
            "http.StatusForbidden",
        ):
            self.assertIn(marker, security_setup)

    def test_sso_return_error_codes_match_backend_redirects(self):
        oidc_handlers = (ROOT / "internal/api/oidc_handlers.go").read_text(encoding="utf-8")
        saml_handlers = (ROOT / "internal/api/saml_handlers.go").read_text(encoding="utf-8")
        frontend_errors = (ROOT / "frontend-modern/src/components/SSOReturnError.tsx").read_text(
            encoding="utf-8"
        )

        backend_codes = set(
            re.findall(r'redirect(?:OIDC|SAML)Error\([^,\n]+,\s*[^,\n]+,\s*[^,\n]+,\s*"([a-z0-9_]+)"\)', oidc_handlers)
        )
        backend_codes.update(
            re.findall(r'redirect(?:OIDC|SAML)Error\([^,\n]+,\s*[^,\n]+,\s*[^,\n]+,\s*"([a-z0-9_]+)"\)', saml_handlers)
        )
        backend_codes.update(re.findall(r'errorCode\s*:?=\s*"([a-z0-9_]+)"', oidc_handlers))
        self.assertGreaterEqual(len(backend_codes), 20)

        frontend_cases = set(re.findall(r"case '([a-z0-9_]+)':", frontend_errors))
        missing = sorted(backend_codes - frontend_cases)
        self.assertEqual(missing, [], f"Unmapped backend SSO redirect codes in SSOReturnError.tsx: {missing}")

        troubleshoot = guide_section("## 🔧 Troubleshooting", "### Safe diagnosis")
        for expected in ("missing_subject", "oidc_init_failed", "nonce_mismatch"):
            self.assertIn(expected, troubleshoot)

    def test_served_guide_matches_source(self):
        self.assertEqual(GUIDE.read_bytes(), (ROOT / "frontend-modern/public/docs/OIDC.md").read_bytes())
        self.assertEqual(
            (ROOT / "docs/RBAC.md").read_bytes(),
            (ROOT / "frontend-modern/public/docs/RBAC.md").read_bytes(),
        )
        self.assertEqual(
            (ROOT / "SECURITY.md").read_bytes(),
            (ROOT / "frontend-modern/public/docs/SECURITY.md").read_bytes(),
        )


if __name__ == "__main__":
    unittest.main()
