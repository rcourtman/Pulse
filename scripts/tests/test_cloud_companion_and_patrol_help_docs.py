#!/usr/bin/env python3
"""Verify Cloud Companion and Patrol/AI Help docs stay aligned with live source."""

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]
DOCS_DIR = ROOT / "docs"
MIRROR_DIR = ROOT / "frontend-modern" / "public" / "docs"


class CloudCompanionAndPatrolHelpDocsTest(unittest.TestCase):
    def test_shipped_mirrors_match_canonical_guides(self) -> None:
        for name in ("CLOUD_COMPANION.md", "AI.md", "AI_AUTONOMY.md"):
            with self.subTest(doc=name):
                self.assertEqual(
                    (DOCS_DIR / name).read_bytes(),
                    (MIRROR_DIR / name).read_bytes(),
                )

    def test_cloud_companion_help_matches_ui_and_backend_contract(self) -> None:
        doc = (DOCS_DIR / "CLOUD_COMPANION.md").read_text(encoding="utf-8")
        norm = " ".join(doc.split())

        self.assertNotIn("Settings > Cloud Companion", norm)
        self.assertNotIn("`10 minutes`", norm)

        for phrase in (
            "**Settings → System → Cloud Companion** (`/settings/system-cloud-companion`)",
            "automatically enables the outbound relay tunnel and generates the instance's relay identity keypair",
            "`1 minute`, `2 minutes`, `5 minutes`, `15 minutes`, `30 minutes`, or `1 hour`",
            "Five minutes (`300` seconds) is the default",
            "`60`–`86400` second range",
            "**Generic JSON webhook** (`generic`, default)",
            "**Discord webhook** (`discord`)",
            "**ntfy topic URL** (`ntfy`)",
            "**Slack webhook** (`slack`)",
            "up to 80 characters",
            "**Off-site HTTPS webhook URL**",
            "**Connected to Cloud Companion relay**",
            "**Remove saved webhook**",
            "up to `2048` characters",
            "Embedded URL credentials (`user:pass@`)",
            "`.local` and `.internal` hostnames",
            "`localhost` (and `*.localhost`)",
            "`metadata.google.internal`, `metadata.goog`, with or without a trailing dot",
            "`169.254.169.254`, `169.254.169.0/24`, `169.254.170.0/24`, `fd00:ec2::/64`, `fd20:ce::254`, `100.100.100.200`, `192.0.0.192`, `168.63.129.16`",
            "CGNAT (`100.64.0.0/10`)",
            "`192.0.0.0/24`",
            "benchmark (`198.18.0.0/15`)",
            "reserved `240.0.0.0/4`",
            "IPv6 transition addresses embedding non-public IPv4 targets",
            "valid for **7 days** (**One-time remote access link (shown once)**)",
            "stores only the SHA-256 hash",
            "Generating a new link or clicking **Revoke active link** immediately invalidates",
            "requires the `relay` licence entitlement (available on standalone **Cloud Companion** and included with **Pulse Pro**, **Pulse Business**, continuing **Relay**, legacy **Pro+**, **Cloud**, **MSP**, and **Enterprise/custom** licences)",
            "**14-day free Cloud Companion trial**",
            "disables off-site watchdogs automatically before disconnecting so no false outage alerts fire",
            "**Cloud Companion settings are read-only for this account.**",
            "`GET /api/settings/companion`",
            "`PUT /api/settings/companion`",
            "`POST /api/settings/companion/test-alert`",
            "`POST /api/settings/companion/browser-token`",
            "`DELETE /api/settings/companion/browser-token`",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, norm)

        panel_state = (
            ROOT / "frontend-modern/src/components/Settings/useCloudCompanionPanelState.ts"
        ).read_text(encoding="utf-8")
        for marker in (
            "{ seconds: 60, label: '1 minute' }",
            "{ seconds: 120, label: '2 minutes' }",
            "{ seconds: 300, label: '5 minutes' }",
            "{ seconds: 900, label: '15 minutes' }",
            "{ seconds: 1800, label: '30 minutes' }",
            "{ seconds: 3600, label: '1 hour' }",
            "{ value: 'generic', label: 'Generic JSON webhook' }",
            "{ value: 'discord', label: 'Discord webhook' }",
            "{ value: 'ntfy', label: 'ntfy topic URL' }",
            "{ value: 'slack', label: 'Slack webhook' }",
            "hasFeature('relay')",
        ):
            with self.subTest(panel_state_marker=marker):
                self.assertIn(marker, panel_state)
        self.assertNotIn("10 minutes", panel_state)

        panel_tsx = (
            ROOT / "frontend-modern/src/components/Settings/CloudCompanionPanel.tsx"
        ).read_text(encoding="utf-8")
        for marker in (
            "Connected to Cloud Companion relay",
            "Cloud Companion settings are read-only for this account.",
            "Off-site HTTPS webhook URL",
            "Remove saved webhook",
            "One-time remote access link (shown once)",
            "Revoke active link",
        ):
            with self.subTest(panel_tsx_marker=marker):
                self.assertIn(marker, panel_tsx)

        nav_catalog = (
            ROOT / "frontend-modern/src/components/Settings/settingsNavCatalog.ts"
        ).read_text(encoding="utf-8")
        self.assertIn("id: 'system-cloud-companion'", nav_catalog)
        nav_model = (
            ROOT / "frontend-modern/src/components/Settings/settingsNavigationModel.ts"
        ).read_text(encoding="utf-8")
        self.assertIn("/settings/system-cloud-companion", nav_model)

        handlers_go = (ROOT / "internal/api/companion_handlers.go").read_text(encoding="utf-8")
        for marker in (
            "companionBrowserTokenTTL     = 7 * 24 * time.Hour",
            "companionMaxWebhookURLLength = 2048",
            "companionMaxLabelLength      = 80",
            'strings.HasSuffix(lowerHost, ".local") || strings.HasSuffix(lowerHost, ".internal")',
            "pkgsecurityutil.IsCloudMetadataHostname(lowerHost)",
            "pkgsecurityutil.IsCloudMetadataIP(ip) || pkgsecurityutil.IsSpecialUseInternalIP(ip)",
            "pkgsecurityutil.EmbeddedIPv4Candidates(ip)",
            "ensureRelayIdentityKeyPair(&cfg)",
            "sha256.Sum256([]byte(rawToken))",
        ):
            with self.subTest(handlers_marker=marker):
                self.assertIn(marker, handlers_go)

        companion_go = (ROOT / "internal/relay/companion.go").read_text(encoding="utf-8")
        self.assertIn("clamps the dead-man watchdog grace window to 60s..86400s", companion_go)
        self.assertIn("return 300", companion_go)

        routes_go = (ROOT / "internal/api/router_routes_ai_relay.go").read_text(encoding="utf-8")
        for route in (
            '"GET /api/settings/companion"',
            '"PUT /api/settings/companion"',
            '"POST /api/settings/companion/test-alert"',
            '"POST /api/settings/companion/browser-token"',
            '"DELETE /api/settings/companion/browser-token"',
        ):
            with self.subTest(route=route):
                self.assertIn(route, routes_go)

    def test_ai_and_autonomy_help_align_with_msp_pro_switch_and_patrol_ui_recovery(self) -> None:
        ai_norm = " ".join((DOCS_DIR / "AI.md").read_text(encoding="utf-8").split())
        autonomy_norm = " ".join((DOCS_DIR / "AI_AUTONOMY.md").read_text(encoding="utf-8").split())

        for phrase in (
            "hosted Cloud, MSP, and Enterprise plans",
            "Pro / Business / Cloud / MSP / Enterprise",
            "Pro / Business / hosted Cloud / MSP / Enterprise",
            "Activating a Pro, Business, or MSP licence on the public Community build",
            "registry-login-first commands that save the digest-pinned `PULSE_IMAGE` in `.env`",
            "Preview (`beta`/`rc`) builds automatically resolve their matching Pulse Pro preview channel (`rc`)",
            "inline **Confirm delete** / **Cancel** controls inside the Patrol objectives panel",
            "Operational Patrol panels surface inline retryable error notices (**Retry** or **Retry history**)",
            "Relative timestamps across Patrol (**Last check**, **Last run**, completed run ages, verified receipt ages, and the 60-second **Re-investigate** cooldown) tick live",
        ):
            with self.subTest(ai_phrase=phrase):
                self.assertIn(phrase, ai_norm)

        for phrase in (
            "Pro / Business / Enterprise / legacy Pro+ / Cloud / MSP",
            "Pro, Business, Enterprise, continuing Relay, legacy Pro+, or Cloud license, as well as MSP plans",
            "Activating a Pro, Business, or MSP licence on the public Community build",
            "registry-login-first Docker commands that save the digest-pinned `PULSE_IMAGE` in `.env`",
            "Preview (`beta`/`rc`) builds automatically resolve their matching Pulse Pro preview channel (`rc`)",
        ):
            with self.subTest(autonomy_phrase=phrase):
                self.assertIn(phrase, autonomy_norm)

        features_go = (ROOT / "pkg/licensing/features.go").read_text(encoding="utf-8")
        self.assertIn("mspFeatures = appendFeatures(proFeatures,", features_go)
        self.assertIn("TierMSP:        mspFeatures,", features_go)

        plan_tsx = (
            ROOT / "frontend-modern/src/components/Settings/ProLicensePlanSection.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn("Sign in to the Pulse Pro registry", plan_tsx)
        self.assertIn("Save the Pulse Pro image in .env", plan_tsx)

        switcher_go = (ROOT / "internal/updates/pro_runtime_switch.go").read_text(encoding="utf-8")
        self.assertIn('if currentInfo != nil && detectChannelFromVersion(currentInfo.Version) == "rc"', switcher_go)

        objectives_tsx = (
            ROOT / "frontend-modern/src/features/patrol/PatrolObjectivesPanel.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn("Confirm delete", objectives_tsx)
        self.assertIn("Cancel", objectives_tsx)

        for rel, marker in (
            ("frontend-modern/src/components/patrol/ApprovalSection.tsx", 'aria-label="Action read failed"'),
            ("frontend-modern/src/components/patrol/InvestigationSection.tsx", "Retry history"),
            ("frontend-modern/src/components/patrol/InvestigationSection.tsx", "useRelativeTimeNow"),
            ("frontend-modern/src/components/patrol/RunToolCallTrace.tsx", "toolCallsQuery.loading()"),
            ("frontend-modern/src/components/patrol/RunHistoryEntry.tsx", "useRelativeTimeNow"),
            ("frontend-modern/src/features/patrol/PatrolIntelligenceBanners.tsx", "useRelativeTimeNow"),
        ):
            with self.subTest(source=rel, marker=marker):
                self.assertIn(marker, (ROOT / rel).read_text(encoding="utf-8"))

    def test_ai_fetch_url_network_restrictions_match_service_source(self) -> None:
        ai_norm = " ".join((DOCS_DIR / "AI.md").read_text(encoding="utf-8").split())
        for phrase in (
            "Pulse blocks AI tool HTTP fetches (`fetch_url`) to `localhost`, loopback, link-local, multicast, unspecified, private (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7`), and special-use internal IPv4 ranges (`0.0.0.0/8`, CGNAT/overlay `100.64.0.0/10`, `192.0.0.0/24`, `198.18.0.0/15`, and `240.0.0.0/4`), including IPv6 transition addresses (NAT64, 6to4, Teredo, ISATAP) that embed those destinations, by default.",
            "Only `http://` and `https://` URLs without embedded credentials (`user:pass@`) or fragments are permitted, redirects are capped at `3` hops and re-validated on each hop, and responses are truncated at `64KB`.",
            "`PULSE_AI_ALLOW_LOOPBACK=true`",
            "`PULSE_AI_ALLOW_PRIVATE_IPS=true`",
        ):
            with self.subTest(ai_fetch_phrase=phrase):
                self.assertIn(phrase, ai_norm)

        service_go = (ROOT / "internal/ai/service.go").read_text(encoding="utf-8")
        for marker in (
            'if os.Getenv("PULSE_AI_ALLOW_PRIVATE_IPS") == "true"',
            'if ip.IsLoopback() && os.Getenv("PULSE_AI_ALLOW_LOOPBACK") == "true"',
            "if ip.IsPrivate() || securityutil.IsSpecialUseInternalIP(ip)",
            "securityutil.EmbeddedIPv4Candidates(ip)",
            "if len(via) >= 3",
            "const maxSize = 64 * 1024",
            'if parsed.User != nil',
            'if parsed.Fragment != ""',
        ):
            with self.subTest(service_marker=marker):
                self.assertIn(marker, service_go)

    def test_ai_supported_providers_and_base_url_overrides_match_config(self) -> None:
        ai_doc = (DOCS_DIR / "AI.md").read_text(encoding="utf-8")
        ai_norm = " ".join(ai_doc.split())
        providers_go = (ROOT / "internal/config/ai_providers.go").read_text(encoding="utf-8")

        for display_name in (
            "Anthropic",
            "OpenAI",
            "OpenRouter",
            "DeepSeek",
            "Google Gemini",
            "Z.ai",
            "Groq",
            "Mistral",
            "Cerebras",
            "Together AI",
            "Fireworks AI",
            "Ollama",
            "Codex subscription (local)",
            "Claude subscription (local)",
        ):
            with self.subTest(provider=display_name):
                self.assertRegex(
                    providers_go,
                    rf'DisplayName:\s+"{display_name.replace(".", r"\.").replace("(", r"\(").replace(")", r"\)")}"',
                )
                self.assertIn(f"- **{display_name}**", ai_doc)

        for field in ("openai_base_url", "zai_base_url", "ollama_base_url"):
            with self.subTest(base_url_field=field):
                self.assertIn(f'"{field}"', providers_go)
                self.assertIn(f"`{field}`", ai_norm)

        self.assertIn(
            "Custom Ollama (`ollama_base_url`) and OpenAI-compatible (`openai_base_url`, `zai_base_url`) base URLs",
            ai_norm,
        )

    def test_patrol_and_autonomy_help_document_server_anchored_clocks(self) -> None:
        ai_norm = " ".join((DOCS_DIR / "AI.md").read_text(encoding="utf-8").split())
        autonomy_norm = " ".join((DOCS_DIR / "AI_AUTONOMY.md").read_text(encoding="utf-8").split())

        for phrase in (
            "Patrol next-check countdowns, coverage staleness and readiness checks, pending approval expiry ticks, and 7-day reminder previews anchor to live Pulse server wall time",
            "same-origin non-cached HTTP `Date` headers and live WebSocket `pong` timestamps, never snapshot `lastUpdate` timestamps",
            "Published releases through v6.10.0 do not yet include this server-clock anchoring.",
        ):
            with self.subTest(ai_clock_phrase=phrase):
                self.assertIn(phrase, ai_norm)

        for phrase in (
            "Pending approval expiry ticks and liveness checks in the UI anchor to live Pulse server wall time",
            "same-origin non-cached HTTP `Date` headers and live WebSocket `pong` timestamps, never snapshot `lastUpdate` timestamps",
            "Published releases through v6.10.0 do not yet include this server-clock anchoring.",
        ):
            with self.subTest(autonomy_clock_phrase=phrase):
                self.assertIn(phrase, autonomy_norm)

        for rel, marker in (
            ("frontend-modern/src/components/patrol/CountdownTimer.tsx", "useServerClockOffsetMs"),
            ("frontend-modern/src/components/patrol/CountdownTimer.tsx", "target.getTime() - getServerNow()"),
            ("frontend-modern/src/components/patrol/ApprovalBanner.tsx", "useServerClockOffsetMs"),
            ("frontend-modern/src/components/patrol/ApprovalBanner.tsx", "createSignal(getServerNow())"),
            ("frontend-modern/src/features/patrol/patrolControlPresentation.ts", "const nowMs = input.nowMs ?? getServerNow();"),
            ("frontend-modern/src/utils/patrolSummaryPresentation.ts", "nowMs: number = getServerNow()"),
            ("frontend-modern/src/utils/approvalState.ts", "now = getServerNow()"),
            ("frontend-modern/src/components/AI/FindingsPanel.tsx", "new Date(getServerNow() + 7 * 24 * 60 * 60 * 1000)"),
        ):
            with self.subTest(source=rel, marker=marker):
                self.assertIn(marker, (ROOT / rel).read_text(encoding="utf-8"))


if __name__ == "__main__":
    unittest.main()
