#!/usr/bin/env python3
"""Exercise copied notification-log recipes without a service or destination.

Synthetic readers prove bounds, stream visibility and exit handling. They do
not prove native installation, notification delivery or automatic redaction.
"""

from __future__ import annotations

from pathlib import Path
import re
import unittest

from test_troubleshooting_logs import exercise_log_recipe, recipes as shared_log_recipes


ROOT = Path(__file__).resolve().parents[2]
DOC = ROOT / "docs/TROUBLESHOOTING.md"
SMTP_ERROR = '{"level":"error","message":"SMTP authentication failed"}\n'
WEBHOOK_ERROR = '{"level":"error","message":"webhook returned HTTP 429"}\n'
PARTIAL_EMAIL_LOG = '{"message":"attempting to send email"}\n'
SYNTHETIC_SECRET = "synthetic-provider-echo-secret"


def section(heading: str, level: int = 3) -> str:
    marker = "#" * level + " " + heading + "\n"
    text = DOC.read_text(encoding="utf-8")
    if marker not in text:
        raise AssertionError(f"missing diagnostic section: {heading}")
    # These guide sections have no later H1. Ignore the single-# shell comments
    # inside recipes while stopping at the next same/higher-level section.
    return re.split(r"\n#{2," + str(level) + r"} ", text.split(marker, 1)[1], 1)[0]


def recipes() -> dict[str, str]:
    blocks = re.findall(r"```bash\n(.*?)```", section("Inspect Notification Logs"), re.DOTALL)
    if len(blocks) != 2:
        raise AssertionError("expected one recipe per log reader")
    return {"docker" if "# Docker" in block else "journalctl": block for block in blocks}


class NotificationTroubleshootingDocsTest(unittest.TestCase):
    def exercise(self, reader: str, *, stdout: str = "", stderr: str = "",
                 exit_code: int = 0, recipe: str | None = None, **settings):
        copied = recipe if recipe is not None else recipes()[reader]
        result, argv = exercise_log_recipe(reader, copied, stdout=stdout, stderr=stderr,
                                          exit_code=exit_code, **settings)
        self.assertEqual(argv is None, bool(settings.get("missing_timeout")))
        return result, argv

    def test_shipped_document_matches_the_tested_source(self):
        self.assertEqual(DOC.read_bytes(),
                         (ROOT / "frontend-modern/public/docs/TROUBLESHOOTING.md").read_bytes())

    def test_copied_commands_bound_the_read_without_filtering_or_mutation(self):
        expected = {
            "journalctl": ["-u", "pulse", "--since", "15 minutes ago", "--lines", "200", "--no-pager"],
            "docker": ["logs", "--since", "15m", "--tail", "200", "pulse"],
        }
        copied_recipes = recipes()
        # Bind this guide to the exact bytes executed by the shared live
        # deadline matrix; keep its notification-specific stream tests here.
        self.assertEqual(copied_recipes, shared_log_recipes("### Inspect Notification Logs"))
        self.assertEqual(set(copied_recipes), set(expected))
        for reader, copied in copied_recipes.items():
            with self.subTest(reader=reader):
                result, argv = self.exercise(reader, stdout=SMTP_ERROR + WEBHOOK_ERROR)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(argv, expected[reader])
                self.assertEqual(result.stdout, SMTP_ERROR + WEBHOOK_ERROR)
                self.assertNotRegex(copied, r"\b(?:grep|curl|inspect|restart|printenv)\b|--follow|--token")
                self.assertIn("--signal=KILL 8s", copied)

    def test_docker_application_logs_on_both_streams_remain_visible(self):
        result, _ = self.exercise("docker", stdout=WEBHOOK_ERROR, stderr=SMTP_ERROR)
        self.assertEqual(result.returncode, 0, result.stderr)
        # Independently buffered streams have no total ordering. Both records
        # must survive, without inventing chronological order across streams.
        self.assertCountEqual(result.stdout.splitlines(),
                              (WEBHOOK_ERROR + SMTP_ERROR).splitlines())
        self.assertEqual(result.stderr, "")

    def test_reader_failure_keeps_its_exit_even_after_a_partial_email_log(self):
        for reader in recipes():
            for output in ("", PARTIAL_EMAIL_LOG):
                with self.subTest(reader=reader, partial=bool(output)):
                    result, _ = self.exercise(reader, stdout=output,
                                              stderr="synthetic reader access failure\n", exit_code=2)
                    self.assertEqual(result.returncode, 2)
                    self.assertEqual(result.stdout, "")
                    self.assertIn("Log read unavailable (exit 2)", result.stderr)
                    self.assertNotIn("synthetic reader access failure", result.stderr)

    def test_missing_timeout_does_not_run_a_reader_or_unbounded_fallback(self):
        for reader in recipes():
            with self.subTest(reader=reader):
                result, argv = self.exercise(reader, missing_timeout=True)
                self.assertIsNone(argv)
                self.assertEqual(result.returncode, 1)
                self.assertEqual(result.stdout, "")
                self.assertIn("no unbounded fallback", result.stderr)

    def test_successful_empty_read_is_not_documented_as_healthy_delivery(self):
        for reader in recipes():
            result, _ = self.exercise(reader)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(result.stdout + result.stderr, "")
        self.assertIn("successful empty read is inconclusive", section("Inspect Notification Logs"))

    def test_raw_provider_echo_is_not_claimed_to_be_sanitised(self):
        # The command does not magically sanitise either stream. The nearby
        # disclosure boundary must survive edits to the copied recipe.
        for reader in recipes():
            result, _ = self.exercise(reader, stderr=SYNTHETIC_SECRET + "\n")
            self.assertIn(SYNTHETIC_SECRET, result.stdout)
        text = " ".join(section("Inspect Notification Logs").split())
        for boundary in ("not sanitised", "Do not post them wholesale", "manually redacted",
                         "anything echoed by the provider", "Never upload full environments",
                         "queue database", "inside the Pulse container", "actual service or container name"):
            self.assertIn(boundary, text)

    def test_legacy_email_pipeline_is_an_adverse_control(self):
        legacy = "docker logs pulse | grep email"
        result, argv = self.exercise("docker", stderr=SMTP_ERROR, recipe=legacy)
        self.assertEqual(argv, ["logs", "pulse"])
        self.assertEqual(result.returncode, 1)
        self.assertEqual(result.stdout, "")
        # A human can see stderr in a terminal, but the old search itself loses
        # the match, encouraging collection of more history or debug output.
        self.assertEqual(result.stderr, SMTP_ERROR)
        result, _ = self.exercise("docker", stdout=PARTIAL_EMAIL_LOG,
                                  stderr="synthetic reader access failure\n", exit_code=2, recipe=legacy)
        self.assertEqual(result.returncode, 0, "legacy pipe must demonstrate the masked reader failure")

    def test_recovery_guidance_uses_existing_ui_without_promising_delivery(self):
        presentation = (ROOT / "frontend-modern/src/utils/alertDestinationsPresentation.ts").read_text()
        notifications = " ".join(section("Notifications").split())
        for label in ("Recent delivery activity", "Retry retained deliveries", "Dismiss retained failures"):
            self.assertIn(label, presentation)
            self.assertIn(label, notifications)
        for boundary in ("skips the persistent delivery queue", "not listed", "Notifications are paused",
                         "minimum severity and tag filters", "held-notification reasons",
                         "unavailable", "may receive a duplicate", "successful test does not itself retry",
                         "do not disable verification", "Do not delete `notification_queue.db`",
                         "do not post it wholesale", "enable debug logging just to collect it"):
            self.assertIn(boundary, notifications)
        self.assertIn("[minimum severity and tag filters](CONFIGURATION.md#destination-severity-and-tag-routing)",
                      section("Test succeeds but real alerts are missing", 4))
        self.assertIn("Both must match: an empty tag filter does not bypass minimum severity", notifications)
        self.assertIn("critical severity does not bypass a nonempty tag filter", notifications)
        for heading in ("Emails not sending", "Webhooks failing"):
            self.assertIn("#recover-retained-delivery-failures", section(heading, 4))
            self.assertIn("#inspect-notification-logs", section(heading, 4))

    def test_recovery_distinguishes_new_settings_from_retained_work(self):
        recovery = " ".join(section("Recover retained delivery failures", 4).split())
        for boundary in ("settings saved when they were queued", "does not replace that saved configuration",
                         "all retained terminal failures", "not just the destination you tested",
                         "old endpoint or credential", "disable it", "original settings remain appropriate",
                         "leave the failures retained", "do not use a batch retry to test a settings edit"):
            self.assertIn(boundary, recovery)
        # The connected queue regression exercises these distinctions with real
        # retained HTTP failures/restart/retry, not a source-text mock.
        guide = (ROOT / "docs/WEBHOOKS.md").read_text()
        self.assertIn("TROUBLESHOOTING.md#test-succeeds-but-real-alerts-are-missing", guide)
        self.assertIn("original URL and credentials", guide)

    def test_telegram_workaround_is_static_passive_and_private(self):
        heading = 'Telegram Test works but real alerts say "message text is empty"'
        telegram = " ".join(section(heading, 4).split())
        for boundary in ("no custom template", "ignore the JSON body", "does not by itself prove",
                         "one static `Content-Type` header to `application/json`", "conflicting duplicate",
                         "leaving the bot URL, `chat_id`, template and grouping settings unchanged",
                         "next normally occurring alert", "do not induce an alert or retry",
                         "The webhook log can say `grouped` for one alert",
                         "#recover-retained-delivery-failures", "custom template", "private"):
            self.assertIn(boundary, telegram)
        stable, legacy = telegram.split("**On releases without that fix:**", 1)
        self.assertIn("**From stable v6.6.0:**", stable)
        self.assertIn("Keep your settings unchanged", stable)
        self.assertNotIn("**Custom headers**", stable)
        self.assertIn("**Custom headers**", legacy)
        self.assertNotRegex(telegram, r"https://api\.telegram\.org|curl|--token|Debug")
        guide = (ROOT / "docs/WEBHOOKS.md").read_text()
        self.assertIn("TROUBLESHOOTING.md#telegram-test-works-but-real-alerts-say-message-text-is-empty", guide)

    def test_withheld_webhook_reply_preserves_verdict_and_unknown_receipt(self):
        help_text = " ".join(section("Webhook response body is withheld", 4).split())
        sender = (ROOT / "internal/notifications/webhook_response.go").read_text()
        # Bind the help to the actual receiver-text boundary, not a generic
        # claim that every error or export has been sanitised.
        for marker in ("response body withheld", "details withheld", "Response body withheld",
                       "read incomplete", "read limit reached"):
            self.assertIn(marker, sender)
            self.assertIn(marker, help_text)
        for distinction in (
            "deliberate privacy messages", "not the receiver's explanation",
            "withholding alone does not mean that delivery failed", "HTTP 429",
            "receiver may already have accepted the request", "retrying can duplicate",
            "Neither HTTP 2xx nor a completed Test proves receipt", "queued alert delivery",
            "not the response's contents or total size", "1 MiB",
            "not proof that the response exceeded that cap", "complete empty reply",
            "not byte counts of the alert Pulse sent", "Unknown receipt remains unknown",
        ):
            self.assertIn(distinction, help_text)
        self.assertNotRegex(help_text, r"```|https?://|\bcurl\b|--token")

    def test_withheld_reply_help_keeps_historical_evidence_private_without_replay(self):
        help_text = " ".join(section("Webhook response body is withheld", 4).split())
        for boundary in (
            "Do not enable Debug, capture raw traffic", "weaken a safeguard",
            "send another Test or queue retry", "receiver's existing record locally",
            "normal authorised access", "manually redacted explanation",
            "not response bodies, headers, payloads or credentials", "not replay",
            "not retroactively scrubbed", "does not sanitise every other error or export",
            "#inspect-notification-logs",
        ):
            self.assertIn(boundary, help_text)
        link = "TROUBLESHOOTING.md#webhook-response-body-is-withheld"
        guide = (ROOT / "docs/WEBHOOKS.md").read_text()
        self.assertIn(link, guide)
        self.assertIn("#webhook-response-body-is-withheld", section("Recover retained delivery failures", 4))
        triage = " ".join((ROOT / "docs/ISSUE_TRIAGE.md").read_text().split())
        for boundary in (
            "not missing evidence to request from a reporter", "supplied HTTP status",
            "does not prove the receiver rejected the request", "not the sent payload size",
            "never a raw response, Debug capture or replay", "not retroactively scrubbed",
        ):
            self.assertIn(boundary, triage)
        for name in ("WEBHOOKS.md", "ISSUE_TRIAGE.md"):
            self.assertEqual((ROOT / "docs" / name).read_bytes(),
                             (ROOT / "frontend-modern/public/docs" / name).read_bytes())

    def test_pause_is_cancellation_not_catchup_or_remote_containment(self):
        limits = " ".join(section("Pause and cancellation limits", 4).split())
        for boundary in (
            "not a store-and-forward hold", "Monitoring continues", "clears buffered alert groups",
            "cancels pending queue deliveries", "including recovery deliveries",
            "does not replay those cancelled deliveries", "pausing does not dismiss them",
            "policy-skipped item is cancelled, not a successful provider delivery",
            "does not replay cancelled items", "critical-alert exceptions",
            "do not guarantee cancellation of a request already in flight",
            "receiver may accept it after the settings change", "cancelled queue row",
            "cannot recall a message", "receiver's existing record", "keeping both private",
            "do not send another Test or replay", "revoke it with the provider",
            "not credential revocation",
        ):
            self.assertIn(boundary, limits)
        self.assertIn("#pause-and-cancellation-limits", section("Recover retained delivery failures", 4))
        guide = " ".join((ROOT / "docs/WEBHOOKS.md").read_text().split())
        for boundary in ("TROUBLESHOOTING.md#pause-and-cancellation-limits",
                         "does not recall a request already in flight",
                         "Alert delivery controls do not stop the separate"):
            self.assertIn(boundary, guide)

    def test_webhook_retry_help_matches_non_retryable_tls_and_auto_recovery_bounds(self):
        failure_class = (ROOT / "internal/notifications/failure_class.go").read_text()
        retryable_body = failure_class.split("func (class NotificationFailureClass) Retryable() bool", 1)[1]
        self.assertIn("NotificationFailureTLS:", retryable_body)
        self.assertIn("return false", retryable_body)

        queue_src = (ROOT / "internal/notifications/queue.go").read_text()
        self.assertIn("autoReplayDLQWindow", queue_src)
        self.assertIn("24 * time.Hour", queue_src)
        self.assertIn("autoReplayDLQBatchLimit", queue_src)
        self.assertIn("= 25", queue_src)
        self.assertIn("autoReplayDLQCooldown", queue_src)
        self.assertIn("5 * time.Minute", queue_src)
        self.assertIn("if !fc.Retryable()", queue_src)

        raw_guide = (ROOT / "docs/WEBHOOKS.md").read_text()
        self.assertEqual(raw_guide, (ROOT / "frontend-modern/public/docs/WEBHOOKS.md").read_text())
        retry_section = " ".join(
            raw_guide.split("**Retries and retained failures.**", 1)[1]
            .split("**Correlation header.**", 1)[0]
            .split()
        )
        self.assertNotIn("Can retry within the saved budget", retry_section)
        for boundary in (
            "TLS failure (certificate trust, expiry, hostname or HTTP-on-HTTPS mismatch)",
            "Stops as soon as this failure is classified, even with attempts left. Retains the delivery as a terminal failure. Fix the server certificate or TLS settings rather than retrying, and do not disable verification.",
            "exact same saved destination configuration",
            "up to 25 recent (24-hour) retryable retained failures",
            "five-minute cooldown per destination",
            "Authentication, configuration, rejected and TLS failures, edited destinations, rehearsals and deliveries older than 24 hours are not automatically re-queued",
            "A successful **Test** does not trigger this recovery either",
        ):
            self.assertIn(boundary, retry_section)

    def test_webhook_delivery_contract_documents_resolved_severity_continuity(self):
        dispatch_src = (ROOT / "internal/notifications/notification_dispatch.go").read_text()
        for marker in (
            "deliveryReceiptLevels",
            "notificationSeverityRank(alert.Level) > notificationSeverityRank(n.deliveryReceiptLevels[key])",
            "notifiedLevel = record.level",
            "cloned.Level = notifiedLevel",
        ):
            self.assertIn(marker, dispatch_src)

        raw_guide = (ROOT / "docs/WEBHOOKS.md").read_text()
        self.assertEqual(raw_guide, (ROOT / "frontend-modern/public/docs/WEBHOOKS.md").read_text())
        severity_section = " ".join(
            raw_guide.split("**Severity.**", 1)[1]
            .split("**Alert type.**", 1)[0]
            .split()
        )
        for boundary in (
            "Each destination's `resolved` webhook carries the highest firing severity that destination actually received for that occurrence",
            'even if a metric alert stepped down from `"critical"` to `"warning"` before clearing',
            "older releases, including v6.9.0, could emit the stepped-down level instead",
            "match on alert `ID` (and occurrence `startedAt` where present) rather than relying on severity alone",
        ):
            self.assertIn(boundary, severity_section)

    def test_webhook_retry_help_matches_rate_limit_header_http_mapping_and_body_cap(self):
        response_src = (ROOT / "internal/notifications/webhook_response.go").read_text(encoding="utf-8")
        failure_src = (ROOT / "internal/notifications/failure_class.go").read_text(encoding="utf-8")
        notifications_src = (ROOT / "internal/notifications/notifications.go").read_text(encoding="utf-8")
        api_src = (ROOT / "internal/api/alerting/notifications.go").read_text(encoding="utf-8")

        for marker, src in (
            ('headers.Get("X-RateLimit-Reset-After")', response_src),
            ("const maxNotificationRetryAfter = 15 * time.Minute", response_src),
            ("case 401, 403, 407:", failure_src),
            ("case 402:", failure_src),
            ("case 408, 421:", failure_src),
            ("case 423, 425:", failure_src),
            ("case 429:", failure_src),
            ("WebhookMaxResponseSize  = 1 * 1024 * 1024", notifications_src),
            ("TLS certificate error: check the server certificate and TLS settings", api_src),
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, src)

        raw_guide = (ROOT / "docs/WEBHOOKS.md").read_text(encoding="utf-8")
        self.assertEqual(raw_guide, (ROOT / "frontend-modern/public/docs/WEBHOOKS.md").read_text(encoding="utf-8"))
        retry_section = " ".join(
            raw_guide.split("**Retries and retained failures.**", 1)[1]
            .split("**Correlation header.**", 1)[0]
            .split()
        )
        for phrase in (
            "On HTTP 429, when `Retry-After` is absent or unusable, Pulse also accepts positive numeric seconds in `X-RateLimit-Reset-After` within the same 1-second to 15-minute cap.",
            "`401`, `403`, and `407` record `authentication`, `402` records `configuration`, `408` and `421` record `connectivity`, `423`, `425`, and `5xx` record `server_error`, `429` records `rate_limited`, and other `4xx` statuses record `rejected`.",
            "Immediate non-retryable TLS classification applies across webhooks, email/SMTP, and Apprise.",
            "Webhook and email destinations have no Skip TLS Verify setting (only Apprise HTTP provides one).",
            "Pulse drains at most 1 MiB of each webhook response body (`WebhookMaxResponseSize`)",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, retry_section)

    def test_webhook_retry_help_matches_local_email_rate_limit_window_reset(self):
        email_src = (ROOT / "internal/notifications/email_enhanced.go").read_text(encoding="utf-8")
        for marker in (
            "reset := e.rateLimit.lastSent.Add(time.Minute)",
            "wait := reset.Truncate(time.Second).Add(time.Second).Sub(now)",
            "FailfWithClassAndRetryAfter(NotificationFailureRateLimited, wait,",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, email_src)

        raw_guide = (ROOT / "docs/WEBHOOKS.md").read_text(encoding="utf-8")
        self.assertEqual(raw_guide, (ROOT / "frontend-modern/public/docs/WEBHOOKS.md").read_text(encoding="utf-8"))
        retry_section = " ".join(
            raw_guide.split("**Retries and retained failures.**", 1)[1]
            .split("**Correlation header.**", 1)[0]
            .split()
        )
        for phrase in (
            "Email/SMTP destinations that hit their configured local per-minute rate limit also stop immediately in the transport layer with `rate_limited`",
            "hand the queue the one-minute window reset (rounded up to a whole second) as the retry delay",
            "so bursts wait for the window to reopen instead of burning retry attempts in the same minute.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, retry_section)

    def test_troubleshooting_aligns_with_alert_triage_truenas_banners_and_map_expiry(self):
        prose = " ".join(DOC.read_text(encoding="utf-8").split())
        for expected in (
            "On the [Map](MAP.md#read-the-map), healthy green dots switch to **not reporting** after two minutes without a new sample",
            "plain-language suppression and held-notification reasons (also shown in **Alerts → Overview**)",
            "one-click **Open** jump button to the affected tab and card",
            "Thresholds and schedule were saved, but notification destinations failed to save",
            "carry a **Not retried** tag next to their count in **Failure causes (last 7 days)**",
            "**Cause (recent list)** filter chips",
            "ALERTING.md#read-delivery-health-and-status-banners",
            "Some TrueNAS ... collections failed.",
            "Some TrueNAS ... readings are stale.",
            "`Last TrueNAS reading: ...`",
        ):
            with self.subTest(expected=expected):
                self.assertIn(expected, prose)

    def test_troubleshooting_aligns_with_alerts_scope_and_queue_admin_gating(self):
        caps_ts = (ROOT / "frontend-modern/src/stores/sessionSettingsCapabilities.ts").read_text(encoding="utf-8")
        alerts_tsx = (ROOT / "frontend-modern/src/pages/Alerts.tsx").read_text(encoding="utf-8")
        overview_tsx = (ROOT / "frontend-modern/src/features/alerts/OverviewTab.tsx").read_text(encoding="utf-8")
        health_card_tsx = (ROOT / "frontend-modern/src/features/alerts/AlertDeliveryHealthCard.tsx").read_text(encoding="utf-8")
        presentation_ts = (ROOT / "frontend-modern/src/utils/alertDestinationsPresentation.ts").read_text(encoding="utf-8")

        for source_name, content, marker in (
            ("sessionSettingsCapabilities.ts", caps_ts, "export function sessionCanAccessAlertConfiguration()"),
            ("sessionSettingsCapabilities.ts", caps_ts, "export function sessionCanReadNotificationHealth()"),
            ("sessionSettingsCapabilities.ts", caps_ts, "export function sessionCanManageNotificationQueue()"),
            ("Alerts.tsx", alerts_tsx, "canAccessAlertConfiguration"),
            ("OverviewTab.tsx", overview_tsx, "sessionCanReadNotificationHealth"),
            ("AlertDeliveryHealthCard.tsx", health_card_tsx, "sessionCanManageNotificationQueue"),
            ("alertDestinationsPresentation.ts", presentation_ts, "administrator with notification settings access"),
        ):
            with self.subTest(source=source_name, marker=marker):
                self.assertIn(marker, content)

        prose = " ".join(DOC.read_text(encoding="utf-8").split())
        for expected in (
            "The **Notifications** tab and destination links (**Review delivery activity**, **Set up where alerts go**, **Manage destinations**) require an organization-manager or instance-administrator browser session",
            "The **Thresholds** and **Schedule** tabs, **Send notifications**, **Turn on delivery**, and **Clear All History** follow alert-policy write authority (`settingsCapabilities.alertPolicyWrite`",
            "Non-admin RBAC alert operators save threshold and schedule edits via `PUT /api/alerts/config` without accessing `/api/notifications/*`, while existing escalation targets are preserved on **Schedule**",
            "Viewers without notification-health access skip `GET /api/notifications/health` checks so they do not see a false `Notification delivery status is unavailable` banner",
            "Because the persistent notification queue is instance-shared, **Retry retained deliveries** and **Dismiss retained failures** require an instance-administrator session (or an API token with `settings:write` or `*`) and are hidden in read-only sessions",
            "Organization-scoped managers can still inspect delivery health and **Recent delivery activity**",
            "asking an administrator with notification settings access to review delivery activity",
        ):
            with self.subTest(expected=expected):
                self.assertIn(expected, prose)

    def test_webhook_docs_document_discord_embed_limits_and_grouped_truncation(self):
        budget_src = (ROOT / "internal/notifications/discord_payload_budget.go").read_text(encoding="utf-8")
        delivery_src = (ROOT / "internal/notifications/webhook_delivery.go").read_text(encoding="utf-8")
        for marker, src in (
            ("discordContentLimit          = 2000", budget_src),
            ("discordEmbedsLimit           = 10", budget_src),
            ("discordEmbedTitleLimit       = 256", budget_src),
            ("discordEmbedDescriptionLimit = 4096", budget_src),
            ("discordEmbedFieldsLimit      = 25", budget_src),
            ("discordFieldNameLimit        = 256", budget_src),
            ("discordFieldValueLimit       = 1024", budget_src),
            ("discordFooterTextLimit       = 2048", budget_src),
            ("discordAuthorNameLimit       = 256", budget_src),
            ("discordMessageEmbedTextLimit = 6000", budget_src),
            ('case "discord":', delivery_src),
            ("return fitDiscordPayload(jsonData), nil", delivery_src),
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, src)

        raw_guide = (ROOT / "docs/WEBHOOKS.md").read_text(encoding="utf-8")
        self.assertEqual(raw_guide, (ROOT / "frontend-modern/public/docs/WEBHOOKS.md").read_text(encoding="utf-8"))
        discord_section = " ".join(
            raw_guide.split("### Discord embed limits and long messages", 1)[1]
            .split("### Pushover payload limits and emergency priority", 1)[0]
            .split()
        )
        for phrase in (
            "On releases through `v6.10.0` (and `v6.11.0` prereleases before `v6.11.0-beta.9`), Pulse's own system alerts",
            "Starting in `v6.11.0-beta.9` (and `v6.11.0`), every **Discord** webhook send",
            "Embed fields whose name or value is empty or whitespace are dropped",
            "`content` 2,000, `title` 256, `description` 4,096, field `name` 256, field `value` 1,024, `footer` 2,048, and `author` 256 characters",
            "at most 10 embeds and 25 fields per embed, and combined embed text stays within 6,000 characters",
            "… and K more not shown",
            "oversized Discord groups are not split into multiple queued messages",
            "These protections apply only when the webhook service is set to **Discord**.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, discord_section)

    def test_webhook_docs_document_pushover_payload_limits_and_emergency_priority(self):
        budget_src = (ROOT / "internal/notifications/pushover_payload_budget.go").read_text(encoding="utf-8")
        delivery_src = (ROOT / "internal/notifications/webhook_delivery.go").read_text(encoding="utf-8")
        for marker, src in (
            ("pushoverMessageLimit          = 1024", budget_src),
            ("pushoverTitleLimit            = 250", budget_src),
            ("pushoverURLLimit              = 512", budget_src),
            ("pushoverURLTitleLimit         = 100", budget_src),
            ("pushoverEmergencyPriority     = 2", budget_src),
            ("pushoverMinRetrySeconds       = 30", budget_src),
            ("pushoverDefaultRetrySeconds   = 60", budget_src),
            ("pushoverMaxExpireSeconds      = 10800", budget_src),
            ("pushoverDefaultExpireSeconds  = 3600", budget_src),
            ('case "pushover":', delivery_src),
            ("return fitPushoverPayload(jsonData), nil", delivery_src),
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, src)

        raw_guide = (ROOT / "docs/WEBHOOKS.md").read_text(encoding="utf-8")
        self.assertEqual(raw_guide, (ROOT / "frontend-modern/public/docs/WEBHOOKS.md").read_text(encoding="utf-8"))
        self.assertIn(
            "[Pushover payload limits and emergency priority](#pushover-payload-limits-and-emergency-priority)",
            raw_guide,
        )
        pushover_section = " ".join(
            raw_guide.split("### Pushover payload limits and emergency priority", 1)[1]
            .split("## 📦 Delivery Contract", 1)[0]
            .split()
        )
        for phrase in (
            "On releases through `v6.10.0` (and `v6.11.0` prereleases before `v6.11.0-beta.9`), the built-in Pushover template sent the resource name as `device`",
            "Starting in `v6.11.0-beta.9` (and `v6.11.0`), every **Pushover** webhook send",
            "`timestamp` strings (RFC3339 or numeric) are converted to Unix integers",
            "`message` 1,024, `title` 250, and `url_title` 100 characters",
            "A `url` longer than 512 characters is dropped together with `url_title`",
            "Emergency `priority: 2` alerts supply or clamp integer `retry` (default 60 seconds, minimum 30 seconds) and `expire` (default 3,600 seconds, maximum 10,800 seconds)",
            "… and K more not shown",
            "oversized Pushover groups are not split into multiple queued messages",
            "These protections apply only when the webhook service is set to **Pushover**.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, pushover_section)

    def test_alerting_failure_causes_link_blank_smtp_discord_and_telegram_guidance(self):
        alerting_doc = (ROOT / "docs/ALERTING.md").read_text(encoding="utf-8")
        self.assertEqual(
            alerting_doc,
            (ROOT / "frontend-modern/public/docs/ALERTING.md").read_text(encoding="utf-8"),
        )
        causes_section = " ".join(
            alerting_doc.split("#### What each failure cause means", 1)[1]
            .split("### Rehearse the saved delivery path", 1)[0]
            .split()
        )
        for phrase in (
            "a blank **SMTP server**",
            "Since `v6.10.0`, Pulse refuses a blank SMTP server instead of dialing loopback, so enter `127.0.0.1` or `localhost` explicitly for a local mail relay.",
            "[Discord embed limits and long messages](WEBHOOKS.md#discord-embed-limits-and-long-messages)",
            "[Pushover payload limits and emergency priority](WEBHOOKS.md#pushover-payload-limits-and-emergency-priority)",
            "[Telegram formatting and long messages](WEBHOOKS.md#telegram-formatting-and-long-messages)",
            "A cross-origin redirect on a webhook or Apprise HTTP endpoint (such as an `http://` URL behind a reverse proxy redirecting to `https://`, or redirecting to another host or port) also fails here immediately as a configuration problem. Update the saved destination to its final `https://` URL instead of relying on a redirect.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, causes_section)

    def test_webhook_docs_document_gotify_and_same_origin_redirect_rules(self):
        redirect_src = (ROOT / "internal/notifications/webhook_redirect.go").read_text(encoding="utf-8")
        delivery_src = (ROOT / "internal/notifications/webhook_delivery.go").read_text(encoding="utf-8")
        apprise_src = (ROOT / "internal/notifications/apprise_delivery.go").read_text(encoding="utf-8")
        templates_src = (ROOT / "internal/notifications/webhook_templates.go").read_text(encoding="utf-8")
        for marker, src in (
            ('notificationRedirectOriginMessage = "notification redirects must stay on the configured origin; use the final destination URL"', redirect_src),
            ("FailWithClass(NotificationFailureConfiguration, errNotificationRedirectOrigin)", delivery_src),
            ("createSecureWebhookClientWithURLDiagnostics", apprise_src),
            ('Service:     "gotify"', templates_src),
            ("https://{your-gotify-server}/message?token={your-app-token}", templates_src),
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, src)

        raw_guide = (ROOT / "docs/WEBHOOKS.md").read_text(encoding="utf-8")
        self.assertEqual(raw_guide, (ROOT / "frontend-modern/public/docs/WEBHOOKS.md").read_text(encoding="utf-8"))
        for phrase in (
            "**Gotify**: create an application in Gotify and include its application token in the URL query string (`https://{your-gotify-server}/message?token={your-app-token}`).",
            "Built-in Gotify sends Markdown JSON with priority `10` for critical, `5` for warning, and `2` for info or resolved alerts.",
            "Apprise HTTP endpoints follow the same rule. When a reverse proxy redirects `http://` to `https://` or to another host or port, update the saved destination to the final URL directly.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, raw_guide)

    def test_slack_pagerduty_and_smtp_identity_docs_match_implementation(self):
        slack_src = (ROOT / "internal/notifications/slack_payload_budget.go").read_text(encoding="utf-8")
        pd_src = (ROOT / "internal/notifications/pagerduty_payload_budget.go").read_text(encoding="utf-8")
        smtp_src = (ROOT / "internal/notifications/email_enhanced.go").read_text(encoding="utf-8")
        delivery_src = (ROOT / "internal/notifications/webhook_delivery.go").read_text(encoding="utf-8")
        for marker, src in (
            ("slackBlocksLimit           = 50", slack_src),
            ("slackSectionTextLimit      = 3000", slack_src),
            ("pagerDutySummaryLimit          = 1024", pd_src),
            ("pagerDutyDedupKeyLimit         = 255", pd_src),
            ('pagerDutyDefaultSource         = "pulse-monitoring"', pd_src),
            ("return fitSlackPayload(jsonData), nil", delivery_src),
            ("return fitPagerDutyPayload(jsonData), nil", delivery_src),
            ('const fallbackSMTPDomain = "pulse.local"', smtp_src),
            ('client.Extension("AUTH=PLAIN")', smtp_src),
            ('client.Extension("AUTH=LOGIN")', smtp_src),
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, src)

        raw_guide = (ROOT / "docs/WEBHOOKS.md").read_text(encoding="utf-8")
        self.assertEqual(raw_guide, (ROOT / "frontend-modern/public/docs/WEBHOOKS.md").read_text(encoding="utf-8"))
        for anchor in (
            "[Slack Block Kit limits and long messages](#slack-block-kit-limits-and-long-messages)",
            "[PagerDuty Events API v2 limits and deduplication](#pagerduty-events-api-v2-limits-and-deduplication)",
        ):
            with self.subTest(anchor=anchor):
                self.assertIn(anchor, raw_guide)

        slack_section = " ".join(
            raw_guide.split("### Slack Block Kit limits and long messages", 1)[1]
            .split("### PagerDuty Events API v2 limits and deduplication", 1)[0]
            .split()
        )
        for phrase in (
            "Starting in `v6.11.0-beta.9` (and `v6.11.0`), every **Slack** webhook send",
            "`header` 150, `section` text 3,000, section `fields` 2,000, `context` elements 3,000, and top-level fallback `text` 40,000 characters",
            "50 blocks, 10 section fields, and 10 context elements",
            "… and K more not shown",
            "These protections apply only when the webhook service is set to **Slack**.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, slack_section)

        pd_section = " ".join(
            raw_guide.split("### PagerDuty Events API v2 limits and deduplication", 1)[1]
            .split("## 📦 Delivery Contract", 1)[0]
            .split()
        )
        for phrase in (
            "Starting in `v6.11.0-beta.9` (and `v6.11.0`), every **PagerDuty** webhook send",
            "`pulse-monitoring` for `payload.source`",
            "`dedup_key` values longer than 255 characters are deterministically shortened with a SHA-256 suffix",
            "within 1,024 characters",
            "These protections apply only when the webhook service is set to **PagerDuty**.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, pd_section)

        alerting_doc = (ROOT / "docs/ALERTING.md").read_text(encoding="utf-8")
        self.assertEqual(alerting_doc, (ROOT / "frontend-modern/public/docs/ALERTING.md").read_text(encoding="utf-8"))
        alerting_flat = " ".join(alerting_doc.split())
        for phrase in (
            "Starting in `v6.11.0-beta.9` (and `v6.11.0`), Pulse also sends a valid ASCII FQDN in `EHLO`",
            "Use **Critical alerts only** for an urgent channel and **Warning alerts only** (`\"warning-only\"` in the API, starting in `v6.12.0`, not in `v6.10.0` or `v6.11.0`)",
            "collision-free FQDN `Message-ID` headers aligned with the sender domain",
            "legacy `AUTH=PLAIN` and `AUTH=LOGIN` `EHLO` advertisements",
            "[Slack Block Kit limits and long messages](WEBHOOKS.md#slack-block-kit-limits-and-long-messages)",
            "[PagerDuty Events API v2 limits and deduplication](WEBHOOKS.md#pagerduty-events-api-v2-limits-and-deduplication)",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, alerting_flat)

    def test_recover_retained_delivery_failures_aligns_with_delivery_log_filters_and_links(self):
        troubleshooting_mirror = ROOT / "frontend-modern/public/docs/TROUBLESHOOTING.md"
        self.assertEqual(DOC.read_bytes(), troubleshooting_mirror.read_bytes())

        delivery_log = (
            ROOT / "frontend-modern/src/features/alerts/AlertDeliveryLogCard.tsx"
        ).read_text(encoding="utf-8")
        destinations_tab = (
            ROOT / "frontend-modern/src/features/alerts/tabs/DestinationsTabContent.tsx"
        ).read_text(encoding="utf-8")

        for ui_token, src in (
            ('data-testid="delivery-log-cause-guidance"', delivery_log),
            ('data-testid="delivery-log-destination-filters"', delivery_log),
            ("Destination:", delivery_log),
            ("All destinations (${destinationFilterSummary().total})", delivery_log),
            ("filterLabel: 'Removed webhook'", delivery_log),
            ('data-testid="delivery-log-destination-state"', delivery_log),
            ("destination().status === 'removed' ? 'Removed' : 'Disabled'", delivery_log),
            ('data-testid="delivery-log-jump-destination"', delivery_log),
            ("Open settings", delivery_log),
            ("destinationsAvailable={!state.hasLoadError()}", destinations_tab),
            ("showFailureCauseGuidance={!state.deliveryNeedsAttention()}", destinations_tab),
            ("onJumpToDestination={jumpToDestination}", destinations_tab),
        ):
            with self.subTest(ui_token=ui_token):
                self.assertIn(ui_token, src)

        recovery = " ".join(section("Recover retained delivery failures", 4).split())
        for phrase in (
            "Authentication, configuration, rejected, and TLS failures stop automatic retries as soon as they are classified, even with attempts left.",
            "When a cause is selected while the degraded-delivery banner is absent, **Recent delivery activity** shows that cause's troubleshooting guidance directly beneath the cause chips.",
            "a **Destination:** filter bar (**All destinations** plus per-destination chips, grouping deleted webhooks under **Removed webhook**) narrows the list to one destination alongside the status and cause filters.",
            "rows for turned-off destinations show a **Disabled** badge, rows for deleted webhooks show a **Removed** badge, and failing or retrying rows for existing destinations include **Open settings** to jump straight to that Email, Apprise, or webhook card.",
            "If destination settings failed to load, Pulse omits those **Disabled**/**Removed** badges and **Open settings** links rather than mislabelling destinations or jumping to hidden editors.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, recovery)


if __name__ == "__main__":
    unittest.main()
