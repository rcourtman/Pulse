#!/usr/bin/env python3
"""Keep licence recovery help distinct from runtime installation and account proof.

This checks shipped guidance against existing controls, not an activation,
private download or installed-runtime recovery.
"""

from pathlib import Path
import re
import unittest


ROOT = Path(__file__).resolve().parents[2]
HEADING = "### Activation succeeds but Pro features are unavailable"
FRAGMENT = "PULSE_PRO.md#activation-succeeds-but-pro-features-are-unavailable"
PRICING_DOC = ROOT / "docs/architecture/v6-pricing-and-tiering.md"


def section(text):
    return " ".join(text.split(HEADING + "\n", 1)[1].split("\n### ", 1)[0].split())


class LicenseRecoveryDocsTest(unittest.TestCase):
    def test_shipped_guides_match_and_short_answer_reaches_recovery(self):
        for name in ("PULSE_PRO", "FAQ"):
            with self.subTest(guide=name):
                source = (ROOT / f"docs/{name}.md").read_bytes()
                self.assertEqual(source, (ROOT / f"frontend-modern/public/docs/{name}.md").read_bytes())
        self.assertIn(FRAGMENT, (ROOT / "docs/FAQ.md").read_text())

    def test_active_key_is_not_a_private_runtime_install(self):
        text = section((ROOT / "docs/PULSE_PRO.md").read_text())
        for phrase in (
            "accepted key and an installed Pro runtime are separate requirements",
            "intended Pulse instance and organisation",
            "applying it again does not install the private Pro runtime",
            "https://pulserelay.pro/download.html",
            "AUTO_UPDATE.md#manual-update-methods",
            "preserve the configuration, data, keys and service identity",
            "Do not replace an existing private image with the public image",
            "buy another licence",
            "check the running edition, loaded plan",
            "does not upgrade installed agents",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)
        presentation = (ROOT / "frontend-modern/src/utils/licensePresentation.ts").read_text()
        self.assertIn("Pro runtime missing", presentation)
        self.assertIn("They can accept the license, but Pro-only runtime hooks", presentation)
        self.assertIn("privateRuntimeAction:", presentation)

    def test_failed_reads_and_rejected_keys_do_not_prompt_destructive_reset(self):
        text = section((ROOT / "docs/PULSE_PRO.md").read_text())
        for phrase in (
            "key-format error, an unavailable licence service and a build without a validation key",
            "Do not use **Clear key** as a diagnostic reset",
            "delete licence files",
            "read is unavailable, not proof that the licence was removed",
            "original error and time",
            "session cookies and full configuration private",
            "Do not paste them into shell commands, URLs or public reports",
            "locally redacted error; unknown is valid",
            "private account/support route",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)
        controls = (ROOT / "frontend-modern/src/utils/licensePresentation.ts").read_text()
        for label in ("Paste or clear a license key", "Lost your key?", "Apply key", "Clear key"):
            self.assertIn(label, controls)
        handlers = (ROOT / "internal/api/licensing_handlers.go").read_text()
        self.assertIn("This Pulse build cannot verify Pro licenses", handlers)
        self.assertIn("The license server is temporarily unavailable", handlers)

    def test_license_recovery_points_to_system_plans_and_billing_route(self):
        text = section((ROOT / "docs/PULSE_PRO.md").read_text())
        self.assertIn(
            "Open **Settings → System → Plans & Billing** (`/settings/pulse-intelligence/billing/plan`, **Plan** tab)",
            text,
        )
        self.assertNotIn("Open **Plans & Billing → Plan**", text)
        self.assertNotIn("/settings/system-billing/plan", text)
        catalog = (ROOT / "frontend-modern/src/components/Settings/settingsNavCatalog.ts").read_text(encoding="utf-8")
        self.assertIn("id: 'system-billing'", catalog)
        billing = (ROOT / "frontend-modern/src/components/Settings/selfHostedBillingPresentation.ts").read_text(encoding="utf-8")
        self.assertIn("navLabel: 'Plans & Billing'", billing)
        self.assertIn("planTabLabel: 'Plan'", billing)
        pricing = (ROOT / "frontend-modern/src/utils/pricingHandoff.ts").read_text(encoding="utf-8")
        self.assertIn("export const SELF_HOSTED_PRO_BILLING_ROUTE = '/settings/pulse-intelligence/billing';", pricing)
        self.assertIn("export const SELF_HOSTED_PRO_BILLING_PLAN_ROUTE = `${SELF_HOSTED_PRO_BILLING_ROUTE}/plan`;", pricing)
        nav = (ROOT / "frontend-modern/src/components/Settings/settingsNavigationModel.ts").read_text(encoding="utf-8")
        self.assertIn("case 'system-billing':\n      return SELF_HOSTED_PRO_BILLING_PLAN_ROUTE;", nav)

    def test_pro_runtime_switch_and_runtime_capabilities_api_align_with_source(self):
        pro_doc = (ROOT / "docs/PULSE_PRO.md").read_text(encoding="utf-8")
        api_doc = (ROOT / "docs/API.md").read_text(encoding="utf-8")
        self.assertEqual(
            (ROOT / "docs/API.md").read_bytes(),
            (ROOT / "frontend-modern/public/docs/API.md").read_bytes(),
        )

        pro_text = section(pro_doc)
        for phrase in (
            "Switch this install to Pulse Pro",
            "Switch this container to Pulse Pro",
            "/api/updates/pro-runtime",
            "/api/updates/pro-runtime/apply",
            "AUTO_UPDATE.md#switching-from-community-to-the-pulse-pro-runtime",
            "older_release",
            "prerelease_only",
            "source_build",
            "unsupported_deployment",
        ):
            with self.subTest(pro_recovery_phrase=phrase):
                self.assertIn(phrase, pro_text)

        for phrase in (
            "GET /api/license/runtime-capabilities",
            "blocked_capabilities",
            "GET /api/updates/pro-runtime",
        ):
            with self.subTest(pro_api_phrase=phrase):
                self.assertIn(phrase, pro_doc)

        for phrase in (
            "GET /api/license/runtime-capabilities",
            "blocked_capabilities",
            "GET /api/license/entitlements",
            "GET /api/license/commercial-posture",
        ):
            with self.subTest(api_doc_phrase=phrase):
                self.assertIn(phrase, api_doc)

        plan_section = (ROOT / "frontend-modern/src/components/Settings/ProLicensePlanSection.tsx").read_text(encoding="utf-8")
        self.assertIn("Switch this install to Pulse Pro", plan_section)
        self.assertIn("Switch this container to Pulse Pro", plan_section)

        switcher_go = (ROOT / "internal/updates/pro_runtime_switch.go").read_text(encoding="utf-8")
        for reason in ("older_release", "prerelease_only", "source_build", "unsupported_deployment"):
            self.assertIn(f'"{reason}"', switcher_go)

        license_routes = (ROOT / "internal/api/router_routes_licensing.go").read_text(encoding="utf-8")
        for route in (
            "GET /api/license/runtime-capabilities",
            "GET /api/license/entitlements",
            "GET /api/license/commercial-posture",
        ):
            self.assertIn(route, license_routes)

        entitlement_payload = (ROOT / "pkg/licensing/entitlement_payload.go").read_text(encoding="utf-8")
        self.assertIn('`json:"blocked_capabilities,omitempty"`', entitlement_payload)

    def test_private_runtime_gated_guides_align_with_capability_filter_and_switch_ui(self):
        entitlement_payload = (ROOT / "pkg/licensing/entitlement_payload.go").read_text(encoding="utf-8")
        features_go = (ROOT / "pkg/licensing/features.go").read_text(encoding="utf-8")
        private_block = entitlement_payload.split(
            "privateRuntimeCapabilities := map[string]struct{}{", 1
        )[1].split("\n\t}", 1)[0]
        const_names = re.findall(r"(Feature[A-Za-z0-9_]+):", private_block)
        self.assertGreaterEqual(len(const_names), 6)
        private_keys = []
        for const_name in const_names:
            match = re.search(rf"{const_name}\s*=\s*\"([^\"]+)\"", features_go)
            self.assertIsNotNone(match, f"missing feature constant value for {const_name}")
            private_keys.append(match.group(1))

        auto_update = " ".join((ROOT / "docs/AUTO_UPDATE.md").read_text(encoding="utf-8").split())
        for key in private_keys:
            with self.subTest(auto_update_private_key=key):
                self.assertIn(f"`{key}`", auto_update)
        self.assertIn("`paid_runtime_required`", auto_update)
        self.assertIn("`GET /api/license/runtime-capabilities`", auto_update)

        guides = (
            ("CENTRALIZED_MANAGEMENT", True),
            ("AI_AUTONOMY", True),
            ("AUDIT_LOGGING", True),
            ("WEBHOOKS", True),
            ("AUTO_UPDATE", False),
            ("FAQ", False),
        )
        for name, requires_paid_runtime_marker in guides:
            with self.subTest(guide=name):
                source_path = ROOT / "docs" / f"{name}.md"
                mirror_path = ROOT / "frontend-modern/public/docs" / f"{name}.md"
                self.assertEqual(source_path.read_bytes(), mirror_path.read_bytes())
                text = " ".join(source_path.read_text(encoding="utf-8").split())
                for marker in (
                    "**Settings → System → Plans & Billing**",
                    "`/settings/pulse-intelligence/billing/plan`",
                    "**Switch this install to Pulse Pro**",
                    "**Switch this container to Pulse Pro**",
                ):
                    self.assertIn(marker, text)
                if name != "AUTO_UPDATE":
                    self.assertIn(
                        "AUTO_UPDATE.md#switching-from-community-to-the-pulse-pro-runtime",
                        text,
                    )
                if requires_paid_runtime_marker:
                    self.assertIn("`paid_runtime_required`", text)
                    self.assertIn("**Download Pulse Pro**", text)


class PricingTieringDocsTest(unittest.TestCase):
    def setUp(self) -> None:
        self.raw = PRICING_DOC.read_text(encoding="utf-8")
        self.prose = " ".join(self.raw.split())

    def test_relay_is_retired_and_not_offered_as_web_remote_access(self) -> None:
        self.assertIn("29 September 2026", self.prose)
        self.assertIn("31 March 2027", self.prose)
        self.assertIn("Relay only ever connected the Pulse Mobile app", self.prose)
        self.assertIn("never provided remote access to the Pulse web UI", self.prose)
        self.assertIn("receive Pro entitlements for as long as their subscription", self.prose)
        self.assertIn("nobody moves onto a retired Relay price", self.prose)
        self.assertIn("Relay is retired and is neither a target offer nor a downgrade option from Pro", self.prose)

        self.assertNotIn("[Buy Relay]", self.raw)
        self.assertNotIn("Community to Relay or Pro", self.prose)
        self.assertNotIn("| Pro to Relay |", self.raw)
        self.assertNotIn("Want Pulse outside your LAN? Upgrade to Relay", self.prose)
        self.assertNotRegex(self.prose, r"Relay\s+is\s+the\s+access\s+service")

    def test_business_and_pro_seat_terms_are_documented(self) -> None:
        self.assertIn("### Business ($399/year, annual only)", self.raw)
        self.assertIn("20 August 2026", self.prose)
        self.assertIn("3 named team seats", self.prose)
        self.assertIn("Unlimited named team seats", self.prose)
        self.assertIn("Next-business-day target", self.prose)
        self.assertIn("price_1U6WQuBrHBocJIGH0ThY3XAc", self.raw)
        self.assertIn("price_1U6WQvBrHBocJIGHxMjt6t41", self.raw)
        self.assertIn("price_1U6WQvBrHBocJIGHYqXOjFWm", self.raw)

    def test_msp_solo_and_self_serve_portal_checkout_are_documented(self) -> None:
        self.assertIn("### MSP Solo ($69/month or $690/year)", self.raw)
        self.assertIn("60-day, two-workspace evaluation", self.prose)
        self.assertIn("direct in-app Stripe checkout from **Plan** in the provider portal", self.prose)
        self.assertIn("14-day free hosted trial", self.prose)
        self.assertIn("https://cloud.pulserelay.pro/cloud/msp/signup", self.prose)
        self.assertIn("Solo, Starter, Growth, and Scale", self.prose)
        self.assertIn("Provider-hosted MSP leases and hosted Pulse Cloud MSP workspaces include `white_label` header and report branding", self.prose)
        self.assertIn("**Scale** (40 client workspaces) is the largest MSP plan today", self.prose)
        self.assertIn("no larger MSP plan today", self.prose)
        self.assertNotIn("no larger MSP plan or Pulse-hosted MSP service today", self.prose)
        self.assertNotIn("no larger MSP plan or Pulse-hosted MSP service offered", self.prose)
        self.assertNotIn("MSP is an assisted preview, not a public self-serve checkout path", self.prose)
        self.assertNotIn("### MSP Enterprise (Custom)", self.raw)
        self.assertNotIn("Pulse-hosted MSP is an optional request-assisted path", self.prose)
        self.assertNotIn("Pulse-hosted optional by agreement", self.prose)
        self.assertNotIn("40+ clients", self.raw)
        features_go = (ROOT / "pkg/licensing/features.go").read_text(encoding="utf-8")
        self.assertIn('"msp_scale":   40', features_go)
        lease_go = (ROOT / "pkg/licensing/entitlement_lease.go").read_text(encoding="utf-8")
        self.assertIn("FeatureWhiteLabel", lease_go)
        signup_go = (ROOT / "internal/cloudcp/public_msp_signup_handlers.go").read_text(encoding="utf-8")
        self.assertIn('canonicalPublicMSPSignupPath = "/cloud/msp/signup"', signup_go)

    def test_required_paid_claim_audit_patterns_remain_intact(self) -> None:
        required_patterns = (
            r"monitored systems are not the paid\s+gate",
            r"Customer-specific Relay URL.*standard outbound relay service",
            r"Self-hosted trial acquisition.*No",
            r"Metric history was a Pro pillar until 17 November 2026",
        )
        for pattern in required_patterns:
            self.assertRegex(
                self.raw,
                re.compile(pattern, flags=re.IGNORECASE | re.DOTALL),
                msg=f"missing required paid-claim pattern: {pattern}",
            )

    def test_self_service_lifecycle_anchor_preserved(self) -> None:
        self.assertIn("### 10. Self-service lifecycle contract", self.raw)

    def test_business_plan_and_workplace_settings_discovery_match_source(self) -> None:
        pro_doc = (ROOT / "docs/PULSE_PRO.md").read_text(encoding="utf-8")
        pro_mirror = (ROOT / "frontend-modern/public/docs/PULSE_PRO.md").read_text(
            encoding="utf-8"
        )
        self.assertEqual(pro_doc, pro_mirror)
        pro_norm = " ".join(pro_doc.split())
        for phrase in (
            "# Pulse Plans and Entitlements (Community / Pro / Business / Cloud / MSP)",
            "**Business**: `business`, `business_annual`",
            "| Business | $399/yr | Included | 90 days |",
            "lists both **Pro** and **Business** under **Available plans**",
            "| `FeatureWhiteLabel` | `white_label` | White-Label Branding | N | N | N | Y | Y* |",
            "### Business",
            "Unlimited team seats.",
            "Custom application header branding (your name and logo) and branded scheduled PDF and CSV executive reports (`white_label`).",
            "Next-business-day commercial support target.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, pro_norm)

        features_go = (ROOT / "pkg/licensing/features.go").read_text(encoding="utf-8")
        self.assertIn("businessFeatures = appendFeatures(proFeatures,\n\tFeatureWhiteLabel,", features_go)
        self.assertIn("TierBusiness:   businessFeatures,", features_go)

        plans_ts = (
            ROOT / "frontend-modern/src/utils/selfHostedPlans.ts"
        ).read_text(encoding="utf-8")
        for snippet in (
            "tier: 'business'",
            "price: '$399/year'",
            "Unlimited team seats",
            "Custom application header branding (your name and logo)",
            "Next-business-day commercial support target",
        ):
            with self.subTest(plans_ts_snippet=snippet):
                self.assertIn(snippet, plans_ts)

    def test_rbac_seat_limit_proof_and_runtime_capabilities_limits_match_source(self) -> None:
        pro_doc = (ROOT / "docs/PULSE_PRO.md").read_text(encoding="utf-8")
        pro_mirror = (ROOT / "frontend-modern/public/docs/PULSE_PRO.md").read_text(
            encoding="utf-8"
        )
        self.assertEqual(pro_doc, pro_mirror)
        pro_norm = " ".join(pro_doc.split())
        for phrase in (
            "Pro enforces its 3-seat RBAC cap (`max_users`) while Business, Lifetime, and grandfathered licenses have unlimited seats.",
            "`enforceUserLimitForRBACAssignment`",
            "`user_roles_seat_limit_denied`",
            "`BuildEntitlementPayloadWithUsage`",
            "`TestBuildRuntimeCapabilitiesPayloadWithUsage_IncludesMaxUsersSeatLimit`",
            "3 named team seats. Any user with at least one assigned RBAC role counts as seated. Editing an already-seated user's roles or clearing roles stays allowed at cap",
            "`X of Y seats used` with an **Upgrade for unlimited seats** link when at cap.",
            "`GET /api/license/runtime-capabilities` (authenticated): returns the active `capabilities`, `limits` (including `max_users` when a finite seat cap applies, and omitted on unlimited Business, Lifetime, Community, and grandfathered licenses)",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, pro_norm)

        enforcement_go = (
            ROOT / "internal/api/user_limit_enforcement.go"
        ).read_text(encoding="utf-8")
        self.assertIn("func enforceUserLimitForRBACAssignment(", enforcement_go)
        self.assertIn("countSeatedRBACUsers(", enforcement_go)

        entitlement_go = (
            ROOT / "pkg/licensing/entitlement_payload.go"
        ).read_text(encoding="utf-8")
        self.assertIn("func BuildEntitlementPayloadWithUsage(", entitlement_go)
        self.assertIn("if status.MaxUsers > 0 {", entitlement_go)
        self.assertIn("Key:     MaxUsersLicenseGateKey,", entitlement_go)

        entitlement_test_go = (
            ROOT / "pkg/licensing/entitlement_payload_test.go"
        ).read_text(encoding="utf-8")
        self.assertIn(
            "TestBuildRuntimeCapabilitiesPayloadWithUsage_IncludesMaxUsersSeatLimit",
            entitlement_test_go,
        )

    def test_failed_payment_notice_help_matches_source(self) -> None:
        pro_doc = (ROOT / "docs/PULSE_PRO.md").read_text(encoding="utf-8")
        pro_mirror = (ROOT / "frontend-modern/public/docs/PULSE_PRO.md").read_text(
            encoding="utf-8"
        )
        self.assertEqual(pro_doc, pro_mirror)
        pro_norm = " ".join(pro_doc.split())
        for phrase in (
            "### If a subscription payment fails",
            "14-day functional grace period (matching Stripe's retry window)",
            "separate from the 7-day local grace after an expired Pulse 5 style key and the 7-day recovery-only window after a voluntary cancellation",
            "Your last Pulse Pro payment failed",
            "Update your payment method",
            "https://pulserelay.pro/manage",
            "dismiss the banner for the current browser session",
            "re-checks every minute",
            "Last payment failed. Pro stays on until",
            "`payment_failed` is set only when the licence server declares a failed-payment grace period (`SubStateGrace`)",
            "`payment_grace_end`",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, pro_norm)

        pricing_doc = (
            ROOT / "docs/architecture/v6-pricing-and-tiering.md"
        ).read_text(encoding="utf-8")
        self.assertIn("14-day functional grace period", " ".join(pricing_doc.split()))

        api_doc = (ROOT / "docs/API.md").read_text(encoding="utf-8")
        api_mirror = (ROOT / "frontend-modern/public/docs/API.md").read_text(
            encoding="utf-8"
        )
        self.assertEqual(api_doc, api_mirror)
        api_norm = " ".join(api_doc.split())
        for phrase in (
            "including `in_grace_period`, `grace_period_end`, and `payment_failed`",
            "runtime identity, and `payment_failed` flag for the current tenant",
            "including `payment_failed` and `payment_grace_end`",
        ):
            with self.subTest(api_phrase=phrase):
                self.assertIn(phrase, api_norm)

        service_go = (ROOT / "pkg/licensing/service.go").read_text(encoding="utf-8")
        self.assertIn("status.PaymentFailed = s.license.Claims.SubState == SubStateGrace", service_go)

        entitlement_go = (ROOT / "pkg/licensing/entitlement_payload.go").read_text(encoding="utf-8")
        self.assertIn('PaymentFailed bool `json:"payment_failed,omitempty"`', entitlement_go)
        self.assertIn('PaymentGraceEnd *string `json:"payment_grace_end,omitempty"`', entitlement_go)

        presentation_ts = (
            ROOT / "frontend-modern/src/utils/licensePresentation.ts"
        ).read_text(encoding="utf-8")
        for snippet in (
            "export const PULSE_PRO_MANAGE_BILLING_URL = 'https://pulserelay.pro/manage';",
            "title: 'Your last Pulse Pro payment failed'",
            "actionLabel: 'Update your payment method'",
        ):
            with self.subTest(presentation_snippet=snippet):
                self.assertIn(snippet, presentation_ts)

        banner_tsx = (
            ROOT / "frontend-modern/src/components/PaymentFailedBanner.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn("const RECHECK_INTERVAL_MS = 60_000;", banner_tsx)
        self.assertIn("sessionStorage.setItem(key, 'true')", banner_tsx)

        plan_section_tsx = (
            ROOT / "frontend-modern/src/components/Settings/ProLicensePlanSection.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn("Last payment failed.", plan_section_tsx)
        self.assertIn("Pro stays on until", plan_section_tsx)

    def test_pro_runtime_notices_point_to_switch_to_pulse_pro_plan_tab(self):
        pricing = (ROOT / "frontend-modern/src/utils/pricingHandoff.ts").read_text(
            encoding="utf-8"
        )
        self.assertIn(
            "export const PRO_RUNTIME_SWITCH_HREF = SELF_HOSTED_PRO_BILLING_PLAN_HREF;",
            pricing,
        )
        self.assertIn(
            "export const PRO_RUNTIME_SWITCH_ACTION_LABEL = 'Switch to Pulse Pro';",
            pricing,
        )

        patrol_header = (
            ROOT / "frontend-modern/src/features/patrol/PatrolIntelligenceHeader.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn('data-testid="patrol-runtime-required-notice"', patrol_header)

        for name in ("AI", "AI_AUTONOMY", "AUDIT_LOGGING", "WEBHOOKS", "PULSE_PRO"):
            doc_bytes = (ROOT / f"docs/{name}.md").read_bytes()
            mirror_bytes = (ROOT / f"frontend-modern/public/docs/{name}.md").read_bytes()
            with self.subTest(mirror=name):
                self.assertEqual(doc_bytes, mirror_bytes)
            norm = " ".join(doc_bytes.decode("utf-8").split())
            with self.subTest(guide=name):
                self.assertIn("**Pulse Pro runtime required**", norm)
                self.assertIn("**Switch to Pulse Pro**", norm)
                self.assertIn("/settings/pulse-intelligence/billing/plan", norm)

        ai_overview_norm = " ".join((ROOT / "docs/AI.md").read_text(encoding="utf-8").split())
        self.assertIn("Keep Ask first", patrol_header)
        self.assertIn("Switch to Watch only", patrol_header)
        self.assertIn("Patrol header displays **Pulse Pro runtime required** directly beside **Watch only**", ai_overview_norm)
        self.assertIn("**Keep Ask first** or **Switch to Watch only**", ai_overview_norm)
        self.assertIn("Patrol stays in Watch only after activating Pro", ai_overview_norm)
        self.assertIn("Community, Pro, Business, continuing Relay, and Cloud features and licensing.", ai_overview_norm)

        ai_norm = " ".join((ROOT / "docs/AI_AUTONOMY.md").read_text(encoding="utf-8").split())
        self.assertIn("Patrol header displays **Pulse Pro runtime required** directly beside **Watch only**", ai_norm)
        self.assertIn("container update risk notice in Patrol settings", ai_norm)

        pro_norm = section((ROOT / "docs/PULSE_PRO.md").read_text(encoding="utf-8"))
        self.assertIn("shown directly in the header beside **Watch only**", pro_norm)
        self.assertIn("provides a **Switch to Pulse Pro** button that opens this **Plan** tab directly", pro_norm)

    def test_in_app_pro_card_patrol_first_and_community_runtime_note(self):
        plans_ts = (ROOT / "frontend-modern/src/utils/selfHostedPlans.ts").read_text(
            encoding="utf-8"
        )
        patrol_idx = plans_ts.index("title: 'Patrol acts on what it finds'")
        setups_idx = plans_ts.index("title: 'For larger setups'")
        team_idx = plans_ts.index("title: 'For your team'")
        self.assertLess(patrol_idx, setups_idx)
        self.assertLess(setups_idx, team_idx)

        presentation_ts = (
            ROOT / "frontend-modern/src/utils/licensePresentation.ts"
        ).read_text(encoding="utf-8")
        self.assertIn(
            "features run on the Pulse Pro build. After you buy, this page switches this install for you, or gives you the commands or download to do it. Your data and settings stay as they are.",
            presentation_ts,
        )
        self.assertIn("getPulseProRuntimeBuild(entitlements) === 'community'", presentation_ts)

        plan_section_tsx = (
            ROOT / "frontend-modern/src/components/Settings/ProLicensePlanSection.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn('data-testid="plan-card-runtime-note"', plan_section_tsx)

        doc_bytes = (ROOT / "docs/PULSE_PRO.md").read_bytes()
        mirror_bytes = (ROOT / "frontend-modern/public/docs/PULSE_PRO.md").read_bytes()
        self.assertEqual(doc_bytes, mirror_bytes)

        norm = " ".join(doc_bytes.decode("utf-8").split())
        self.assertIn(
            "the **Pro** card leads with **Patrol acts on what it finds**, followed by **For larger setups** and **For your team**",
            norm,
        )
        self.assertIn(
            "each paid card notes before purchase that Pro or Business features run on the Pulse Pro build and that the **Plan** tab switches the install in place, or provides the Docker commands or download, after purchase while keeping your data and settings intact (this note is omitted on the Pro build or when no build is reported)",
            norm,
        )

    def test_feature_status_api_documents_licence_read_scopes_and_redaction(self):
        doc_bytes = (ROOT / "docs/PULSE_PRO.md").read_bytes()
        mirror_bytes = (ROOT / "frontend-modern/public/docs/PULSE_PRO.md").read_bytes()
        self.assertEqual(doc_bytes, mirror_bytes)

        norm = " ".join(doc_bytes.decode("utf-8").split())
        for phrase in (
            "`GET /api/license/status` (admin, `settings:read`)",
            "`GET /api/license/entitlements` (authenticated): returns active plan, capabilities, and limits, omitting `licensed_email`, `expires_at`, `days_remaining`, `in_grace_period`, `grace_period_end`, and `payment_failed` for API tokens without `settings:read`",
            "`GET /api/license/commercial-posture` (authenticated): returns `payment_failed`, `payment_grace_end`, subscription state, and trial end without licensee email, licence expiry, or capabilities",
            "`GET /api/license/monitored-system-ledger`, `POST /api/license/monitored-system-ledger/explain`, and `POST /api/license/monitored-system-ledger/preview` (`monitoring:read`)",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, norm)

        router_go = (ROOT / "internal/api/router_routes_licensing.go").read_text(encoding="utf-8")
        self.assertIn(
            'r.mux.HandleFunc("/api/license/status", RequireAdmin(r.config, RequireScope(config.ScopeSettingsRead, r.licenseHandlers.HandleLicenseStatus)))',
            router_go,
        )
        self.assertIn(
            'r.mux.HandleFunc("GET /api/license/monitored-system-ledger", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead, r.handleMonitoredSystemLedger)))',
            router_go,
        )


if __name__ == "__main__":
    unittest.main()
