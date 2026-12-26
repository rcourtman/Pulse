#!/usr/bin/env python3
"""Execute the receiver verifier copied from the shipped webhook guide.

Synthetic signatures exercise freshness, malformed inputs and byte integrity.
This is not a running receiver, durable deduplication or notification delivery.
"""

from __future__ import annotations

import hashlib
import hmac
from pathlib import Path
import re
import unittest
from unittest.mock import patch


ROOT = Path(__file__).resolve().parents[2]
DOC = ROOT / "docs/WEBHOOKS.md"
NOW = 1_791_030_000
SECRET = "synthetic-receiver-test-secret"
BODY = b'{"alertId":"alert-42","event":"alert","message":"test"}\r\n'


def copied_verifier():
    blocks = re.findall(r"```python\n(.*?)```", DOC.read_text(), re.DOTALL)
    if len(blocks) != 1:
        raise AssertionError("expected one copyable webhook verifier")
    namespace = {}
    exec(compile(blocks[0], str(DOC), "exec"), namespace)
    return namespace["verify"]


def sign(timestamp: str, body: bytes = BODY, secret: str = SECRET) -> str:
    # Independent wire-format oracle; do not use the copied implementation.
    message = timestamp.encode("utf-8") + b"." + body
    return "v1=" + hmac.new(secret.encode("utf-8"), message, hashlib.sha256).hexdigest()


class WebhookVerificationDocsTest(unittest.TestCase):
    def check(self, timestamp=str(NOW), *, body=BODY, signature=None, secret=SECRET, now=NOW):
        if signature is None and isinstance(timestamp, str):
            signature = sign(timestamp, secret=secret.strip())
        with patch("time.time", return_value=now):
            return copied_verifier()(secret, timestamp, body, signature)

    def test_shipped_copy_matches_the_executed_guide(self):
        self.assertEqual(DOC.read_bytes(),
                         (ROOT / "frontend-modern/public/docs/WEBHOOKS.md").read_bytes())

    def test_current_signed_payload_is_accepted(self):
        self.assertIs(self.check(), True)
        self.assertIs(self.check(secret="  " + SECRET + "\n"), True)

    def test_five_minute_boundary_and_nearby_delivery_are_accepted(self):
        for delta in (-300, -1, 0, 1, 300):
            with self.subTest(delta=delta):
                self.assertIs(self.check(str(NOW + delta)), True)

    def test_old_valid_signature_cannot_be_replayed_after_the_window(self):
        timestamp = str(NOW)
        self.assertIs(self.check(timestamp), True)
        for delta in (301, 3_600, 86_400):
            with self.subTest(delta=delta):
                self.assertIs(self.check(timestamp, now=NOW + delta), False)

    def test_future_valid_signature_is_not_accepted_beyond_the_window(self):
        for delta in (301, 3_600, 86_400):
            with self.subTest(delta=delta):
                self.assertIs(self.check(str(NOW + delta)), False)

    def test_signed_malformed_timestamps_are_rejected_without_an_exception(self):
        # These are valid MACs for invalid headers, not ordinary bad signatures.
        # Bound integer parsing and accept only the sender's ASCII seconds.
        values = ("", " " + str(NOW), str(NOW) + "\n", "+" + str(NOW),
                  str(NOW) + ".0", "1e9", "١٧٩١٠٣٠٠٠٠", str(NOW) + "," + str(NOW),
                  "9" * 5_000)
        for timestamp in values:
            with self.subTest(timestamp=timestamp[:30]):
                self.assertIs(self.check(timestamp), False)
        self.assertIs(self.check(None, signature=sign(str(NOW))), False)

    def test_malformed_or_missing_signatures_fail_closed(self):
        good = sign(str(NOW))
        for signature in ("", "v2=" + good[3:], good.upper(), good + "\n",
                          good + "," + good, "v1=" + "é" * 64, b"v1=" + b"a" * 64):
            with self.subTest(signature=str(signature)[:30]):
                self.assertIs(self.check(signature=signature), False)
        with patch("time.time", return_value=NOW):
            self.assertIs(copied_verifier()(SECRET, str(NOW), BODY, None), False)

    def test_empty_or_whitespace_key_cannot_authenticate(self):
        for secret in ("", " \n\t"):
            with self.subTest(secret=repr(secret)):
                self.assertIs(self.check(secret=secret), False)

    def test_body_timestamp_key_and_signature_are_all_authenticated(self):
        good = sign(str(NOW))
        cases = (
            {"body": BODY.replace(b"alert-42", b"alert-43")},
            {"timestamp": str(NOW + 1)},
            {"secret": SECRET + "-other"},
            {"signature": "v1=" + ("0" if good[3] != "0" else "1") + good[4:]},
        )
        for changed in cases:
            with self.subTest(changed=list(changed)):
                self.assertIs(self.check(**{"signature": good, **changed}), False)

    def test_raw_bytes_not_reserialised_json_are_signed(self):
        body = '{"message":"héllo", "alertId":"alert-42", "event":"alert"}\r\n'.encode()
        signature = sign(str(NOW), body=body)
        self.assertIs(self.check(body=body, signature=signature), True)
        self.assertIs(self.check(body=body.rstrip(), signature=signature), False)
        self.assertIs(self.check(body=body.replace(b", ", b","), signature=signature), False)
        self.assertIs(self.check(body=body.decode(), signature=signature), False)

    def test_go_sender_deterministic_vector_uses_the_same_wire_format(self):
        # The production sender's TestSignWebhookPayloadDeterministic uses
        # these exact key/timestamp/body bytes and an independent Go MAC.
        sender_test = (ROOT / "internal/notifications/webhook_signing_test.go").read_text()
        self.assertIn('signWebhookPayload("secret", "1700000000", []byte(`{"a":1}`))', sender_test)
        signature = "v1=" + hmac.new(b"secret", b'1700000000.{"a":1}', hashlib.sha256).hexdigest()
        self.assertIs(self.check("1700000000", body=b'{"a":1}', signature=signature,
                                 secret="secret", now=1_700_000_000), True)

    def test_digest_comparison_remains_constant_time(self):
        verifier = copied_verifier()
        compare = hmac.compare_digest
        with patch("time.time", return_value=NOW), patch("hmac.compare_digest", wraps=compare) as spy:
            self.assertIs(verifier(SECRET, str(NOW), BODY, sign(str(NOW))), True)
            spy.assert_called_once_with(sign(str(NOW)), sign(str(NOW)))

    def test_signed_retry_is_valid_but_not_a_new_logical_event(self):
        # Freshness alone is not at-most-once processing. A receiver needs
        # durable/atomic payload-derived deduplication, not a new MAC per retry.
        first, retry = sign(str(NOW)), sign(str(NOW + 60))
        self.assertNotEqual(first, retry)
        self.assertIs(self.check(signature=first), True)
        self.assertIs(self.check(str(NOW + 60), signature=retry, now=NOW + 60), True)
        # Changing the correlation header cannot change a timestamp/body MAC.
        # The docs must not claim that X-Pulse-Event-ID is authenticated.
        text = " ".join(DOC.read_text().split())
        for phrase in ("not every replay", "deduplicate atomically", "authenticated payload's",
                       "receiver restarts", "different events", "not covered by this HMAC",
                       "missing or duplicate signing headers", "before parsing the JSON",
                       "not from the request", "Never log the secret"):
            self.assertIn(phrase, text)

    def test_receiver_guidance_preserves_recurrences_and_all_group_members(self):
        # The Go sender tests render the copied PSA templates over actual
        # loopback HTTP. Keep the safety explanation beside those examples.
        text = " ".join(DOC.read_text().split())
        for phrase in ("not a unique incident or delivery ID", "later occurrences",
                       "Do not deduplicate permanently", "every member",
                       "old delayed recovery must not close a newer incident",
                       "event and severity", "whole-second precision",
                       "incomplete or ambiguous events", "atomically",
                       "Do not mark an event processed before its action succeeds"):
            self.assertIn(phrase, text.replace("**", "").replace("`", ""))
        self.assertNotIn("deduplicate on it", text)
        self.assertNotIn("two-priority PSA mapping covers the full range", text)
        self.assertIn('"info"', text)
        self.assertIn("successful firing-delivery receipt", text)
        contract = (ROOT / "docs/release-control/v6/internal/subsystems/notifications.md").read_text()
        self.assertIn("as a legacy correlation token", contract)
        self.assertIn("must not prescribe permanent header-only deduplication", contract)

    def test_webhook_header_bounds_origin_redirects_and_saved_secrets_match_source(self):
        text = " ".join(DOC.read_text(encoding="utf-8").split())
        delivery = (
            ROOT / "internal/notifications/webhook_delivery.go"
        ).read_text(encoding="utf-8")
        notifications_go = (
            ROOT / "internal/notifications/notifications.go"
        ).read_text(encoding="utf-8")
        saved_dest = (
            ROOT / "internal/notifications/saved_credential_destination.go"
        ).read_text(encoding="utf-8")
        notifications_api = (
            ROOT / "internal/api/alerting/notifications.go"
        ).read_text(encoding="utf-8")

        for token in (
            "const maxWebhookHeaderValueBytes = 2048",
            "func webhookHeaderValue(",
            "sameNotificationOrigin(via[0].URL, req.URL)",
            "len(via) >= WebhookMaxRedirects",
        ):
            self.assertIn(token, delivery)
        self.assertIn("WebhookMaxRedirects     = 3", notifications_go)
        self.assertIn("func WebhookURLKeepsOrigin(", saved_dest)
        self.assertIn("webhookAddressChangeNeedsValuesMessage", notifications_api)

        for phrase in (
            "Alert-derived HTTP headers (`X-Pulse-Event-ID`, and `Title` on ntfy deliveries) percent-encode control bytes other than tab and deterministically shorten values over 2,048 bytes with a SHA-256 suffix",
            "Masked values in custom headers and custom fields stay preserved only while editing the same webhook URL origin",
            "Changing the webhook address to a different scheme, host, or port requires entering those saved values again",
            "A masked `signingSecret` can still be kept across URL edits because it only signs the payload and is never sent to the receiver",
            "Alert webhooks follow redirects only within the same scheme, host, and port, stopping on a third redirect (at most 2 redirects across 3 requests)",
            "Cross-origin redirects fail immediately as configuration errors without forwarding alert bodies, custom headers, or signatures",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

    def test_shipped_webhook_services_and_resolved_template_fields_match_source(self):
        text = " ".join(DOC.read_text(encoding="utf-8").split())
        templates = (
            ROOT / "internal/notifications/webhook_templates.go"
        ).read_text(encoding="utf-8")
        enhanced = (
            ROOT / "internal/notifications/webhook_enhanced.go"
        ).read_text(encoding="utf-8")
        delivery = (
            ROOT / "internal/notifications/webhook_delivery.go"
        ).read_text(encoding="utf-8")

        for marker, source in (
            ('Service:            "mattermost"', templates),
            ('URLPattern:         "https://{your-mattermost-server}/hooks/{webhook_id}"', templates),
            ('ResolvedAt    string', enhanced),
            ('ResolvedAtISO string', enhanced),
            ('webhook.Headers["Title"]', delivery),
            ('webhook.Headers["Priority"]', delivery),
            ('webhook.Headers["Tags"]', delivery),
            ("device: specific device name (optional, defaults to all devices)", templates),
            ("retry: seconds between emergency retries for priority 2 (optional, default 60, min 30)", templates),
            ("expire: seconds before emergency retries stop for priority 2 (optional, default 3600, max 10800)", templates),
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, source)

        self.assertNotIn("overrides ResourceName", templates)

        for phrase in (
            "| **Mattermost** | `https://{your-mattermost-server}/hooks/{webhook_id}` |",
            "`{{.ResolvedAt}}`, `{{.ResolvedAtISO}}`",
            "Optional `priority` (`-2` to `2`), `sound`, and `device` custom fields override the level-based defaults.",
            "Built-in ntfy sends a plain-text body with automatic `Title`, `Priority`, and `Tags` headers.",
            "For protected or self-hosted topics, add an `Authorization` custom header (`Bearer ...` or `Basic ...`).",
            "**Mattermost**: uses an incoming webhook URL (`https://{your-mattermost-server}/hooks/{webhook_id}`)",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

    def test_webhook_timeouts_rate_limit_and_proxy_bypass_match_source(self):
        text = " ".join(DOC.read_text(encoding="utf-8").split())
        notifications_go = (
            ROOT / "internal/notifications/notifications.go"
        ).read_text(encoding="utf-8")
        delivery = (
            ROOT / "internal/notifications/webhook_delivery.go"
        ).read_text(encoding="utf-8")

        for marker, source in (
            ("WebhookTimeout          = 30 * time.Second", notifications_go),
            ("WebhookTestTimeout      = 10 * time.Second", notifications_go),
            ("webhookDNSLookupTimeout = 5 * time.Second", notifications_go),
            ("WebhookRateLimitWindow = 1 * time.Minute", notifications_go),
            ("WebhookRateLimitMax    = 10", notifications_go),
            ("Proxy intentionally nil", delivery),
            ("DialPinnedIPs(ctx, network, port, []net.IP{ip}, 10*time.Second)", delivery),
            ("func (n *NotificationManager) checkWebhookRateLimit(", delivery),
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, source)

        for phrase in (
            "Alert webhook deliveries time out after **30 seconds** (**10 seconds** for **Test** sends), with a **5-second** DNS lookup timeout and **10-second** TCP dial timeout.",
            "limits each webhook URL to **10 requests per minute**",
            "Deliveries past that local cap fail with `rate_limited` and retry through the queue rather than flooding the receiver.",
            "Alert webhooks and Apprise HTTP requests deliberately ignore `HTTP_PROXY` and `HTTPS_PROXY` and dial pinned resolved IP addresses directly so an outbound proxy cannot bypass private-IP SSRF checks.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

    def test_recent_delivery_activity_and_rehearsal_diagnostics_match_source(self):
        text = " ".join(DOC.read_text(encoding="utf-8").split())
        delivery_log_card = (
            ROOT / "frontend-modern/src/features/alerts/AlertDeliveryLogCard.tsx"
        ).read_text(encoding="utf-8")
        delivery_rehearsal = (
            ROOT / "frontend-modern/src/features/alerts/AlertDeliveryRehearsal.tsx"
        ).read_text(encoding="utf-8")

        for marker, source in (
            ("problems: 'Failures & retries'", delivery_log_card),
            ("held: 'Held & deferred'", delivery_log_card),
            ("sent: 'Sent'", delivery_log_card),
            ("cancelled: 'Cancelled'", delivery_log_card),
            ("Show all activity", delivery_log_card),
            ("row.entry.alertIds.length > 1", delivery_log_card),
            ("aria-expanded=", delivery_log_card),
            ("aria-controls=", delivery_log_card),
            ("<For each={row.entry.alertIds}", delivery_log_card),
            ("{row.entry.attempts} attempts", delivery_log_card),
            ("describeAlertEventReason(row.event.reason)", delivery_log_card),
            ("getAlertDeliveryLogFailureClassLabel(failureClass())", delivery_rehearsal),
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, source)

        for phrase in (
            "The list interleaves delivery attempts with held and deferred notification events newest first.",
            "outcome filters (**All**, **Failures & retries**, **Held & deferred**, **Sent**, and **Cancelled**)",
            "**Show all activity** to reset an empty filter view",
            "plain-language failure category (matching **Delivery rehearsal**) and attempt count when more than one attempt was made",
            "held and deferred rows show their reason and explanation inline without hover",
            "grouped multi-alert deliveries expand to list every alert ID in the batch",
            "Both **Recent delivery activity** and active alert cards in **Alerts → Overview** render plain-language suppression reasons (**Snoozed**, **Grouped under primary alert**, **Awaiting backup check**, **Maintenance window**, **Resource muted**, **Resource retired**, **Expected offline**, **Container runtime muted**, and **Flapping** with its pause end time when available) rather than raw `snake_case` tokens.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

        presentation = (
            ROOT / "frontend-modern/src/features/alerts/deliveryDiagnosisPresentation.ts"
        ).read_text(encoding="utf-8")
        for marker in (
            "return 'Snoozed';",
            "return 'Grouped under primary alert';",
            "return 'Awaiting backup check';",
            "return 'Maintenance window';",
            "return 'Resource muted';",
            "return 'Resource retired';",
            "return 'Expected offline';",
            "return 'Container runtime muted';",
            "Flapping: notifications paused until ${until}",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, presentation)

    def test_webhook_form_safeguards_and_delivery_health_summary_match_source(self):
        text = " ".join(DOC.read_text(encoding="utf-8").split())
        webhook_presentation = (
            ROOT / "frontend-modern/src/utils/alertWebhookPresentation.ts"
        ).read_text(encoding="utf-8")
        webhook_form = (
            ROOT / "frontend-modern/src/components/Alerts/WebhookConfigForm.tsx"
        ).read_text(encoding="utf-8")
        webhook_list = (
            ROOT / "frontend-modern/src/components/Alerts/WebhookConfigList.tsx"
        ).read_text(encoding="utf-8")
        delivery_health_card = (
            ROOT / "frontend-modern/src/features/alerts/AlertDeliveryHealthCard.tsx"
        ).read_text(encoding="utf-8")
        destinations_presentation = (
            ROOT / "frontend-modern/src/utils/alertDestinationsPresentation.ts"
        ).read_text(encoding="utf-8")

        for marker, source in (
            (
                "Could not load service presets. You can still configure a Generic webhook manually.",
                webhook_presentation,
            ),
            ("Enable this webhook to send a test.", webhook_presentation),
            ("ALERT_WEBHOOK_DELETE_CONFIRM_LABEL = 'Confirm delete'", webhook_presentation),
            ("(required)", webhook_form),
            ("getAlertWebhookMissingRequiredMessage(missingRequiredLabels())", webhook_form),
            ("ALERT_WEBHOOK_TEST_DISABLED_HINT", webhook_list),
            ("ALERT_WEBHOOK_DELETE_CONFIRM_LABEL", webhook_list),
            ("Most common: {failureBreakdown()[0].label}", delivery_health_card),
            ("Most common failure (${windowDays}d): ${dominant.label}", destinations_presentation),
            ('data-testid="delivery-health-not-retried"', delivery_health_card),
            ('data-testid="delivery-health-not-retried-note"', delivery_health_card),
            ("Not retried", delivery_health_card),
            ("ALERT_DESTINATIONS_DELIVERY_NOT_RETRIED_NOTE", delivery_health_card),
            ("DELIVERY_FAILURE_CLASSES_NOT_RETRIED", destinations_presentation),
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, source)

        for phrase in (
            "If built-in service presets fail to load from the server, Pulse shows an inline notice and still lets you configure a **Generic** webhook manually.",
            "Enter a non-empty name, a non-empty URL, and any service-required custom fields (marked `(required)`, such as Pushover's `token` and `user`).",
            "Inline guidance names any missing required field before saving or testing.",
            "**Test** is disabled while the destination is switched off (**Enable this webhook to send a test**)",
            "**Delete** asks for inline confirmation (**Confirm delete** / **Cancel**) before removing it.",
            "the delivery health summary highlights the **Most common** terminal failure over the reporting window (default 7 days) using plain-language failure causes rather than raw internal tokens",
            "In its **Failure causes** breakdown, authentication, TLS, configuration, and rejected failures carry a **Not retried** tag with one shared note beneath the list reminding you to fix the cause before retrying, while retryable causes (including unknown failures) stay untagged.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

    def test_retained_delivery_confirmations_and_rehearsal_controls_match_source(self):
        text = " ".join(DOC.read_text(encoding="utf-8").split())
        delivery_health_card = (
            ROOT / "frontend-modern/src/features/alerts/AlertDeliveryHealthCard.tsx"
        ).read_text(encoding="utf-8")
        destinations_presentation = (
            ROOT / "frontend-modern/src/utils/alertDestinationsPresentation.ts"
        ).read_text(encoding="utf-8")
        delivery_log_card = (
            ROOT / "frontend-modern/src/features/alerts/AlertDeliveryLogCard.tsx"
        ).read_text(encoding="utf-8")
        delivery_rehearsal = (
            ROOT / "frontend-modern/src/features/alerts/AlertDeliveryRehearsal.tsx"
        ).read_text(encoding="utf-8")

        for marker, source in (
            ("ALERT_DESTINATIONS_DELIVERY_RETRY_CONFIRM_LABEL = 'Confirm retry'", destinations_presentation),
            ("ALERT_DESTINATIONS_DELIVERY_DISMISS_CONFIRM_LABEL = 'Confirm dismiss'", destinations_presentation),
            ("ALERT_DESTINATIONS_DELIVERY_CONFIRM_CANCEL_LABEL = 'Cancel'", destinations_presentation),
            ('aria-label="Confirm retained delivery action"', delivery_health_card),
            ("resourceAndTypeLabel(event.resourceName || event.alertId, event.alertType)", delivery_log_card),
            ('data-testid="rehearsal-summary-status"', delivery_rehearsal),
            ("In progress", delivery_rehearsal),
            ("formatAlertSeverityLabel(run().level)", delivery_rehearsal),
            ('aria-label="Send recovery and finish rehearsal"', delivery_rehearsal),
            ("Cause (recent list):", delivery_log_card),
            ("isDeliveryFailureClassNotRetried", delivery_log_card),
            ("Retained deliveries keep the settings saved when they were queued", destinations_presentation),
            ("Wait until provider rate limits clear before retrying rate-limited deliveries.", destinations_presentation),
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, source)

        for phrase in (
            "Selecting a cause in **Failure causes** (7-day queue totals) or using the **Cause (recent list)** filter chips in **Recent delivery activity** (counts for the attempts listed below) narrows the list to matching attempts.",
            "non-retryable failed rows also carry a per-row **Not retried** tag before `Cause:`.",
            "held and deferred rows show their reason and explanation inline without hover alongside readable alert-type labels",
            "**Rehearse alert delivery**, an **In progress** badge stays visible on the collapsed disclosure while a rehearsal is active, runs show formatted severity badges, and **Send recovery and finish rehearsal** closes the active rehearsal.",
            "Before choosing **Retry retained deliveries** or **Dismiss retained failures**",
            "Both actions open an inline confirmation panel (**Confirm retry** / **Cancel** or **Confirm dismiss** / **Cancel**) showing the retained-failure count before running.",
            "When non-retryable causes are present, the retry confirmation also warns that retained deliveries keep the settings saved at queue time and should be dismissed if you updated destination settings inside Pulse.",
            "When rate-limited deliveries are queued, it advises waiting for provider rate limits to clear before retrying.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

    def test_psa_webhook_templates_match_source(self):
        text = " ".join(DOC.read_text(encoding="utf-8").split())
        templates = (
            ROOT / "internal/notifications/webhook_templates.go"
        ).read_text(encoding="utf-8")

        for marker in (
            'Service:     "halopsa"',
            'Label:       "HaloPSA"',
            'URLPattern:  "https://{your-tenant}.halopsa.com/api/tickets"',
            'Service:     "connectwise"',
            'Label:       "ConnectWise PSA"',
            'URLPattern:  "https://{region}.myconnectwise.net/v4_6_release/apis/3.0/service/tickets"',
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, templates)

        for phrase in (
            "| **HaloPSA** | `https://{your-tenant}.halopsa.com/api/tickets` |",
            "| **ConnectWise PSA** | `https://{region}.myconnectwise.net/v4_6_release/apis/3.0/service/tickets` |",
            "**HaloPSA** (`halopsa`):",
            "**ConnectWise PSA** (`connectwise`):",
            "Built-in webhook templates include **HaloPSA** (`halopsa`), **ConnectWise PSA** (`connectwise`), Gotify, PagerDuty, Slack, and Generic.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)
        self.assertNotIn("Use the Generic webhook for systems that accept custom inbound payloads, including ConnectWise", text)

    def test_audit_webhook_setup_tracks_transition_addresses_and_overlay_boundary(self):
        self.assertEqual(
            DOC.read_bytes(),
            (ROOT / "frontend-modern/public/docs/WEBHOOKS.md").read_bytes(),
        )
        text = " ".join(DOC.read_text(encoding="utf-8").split())
        for phrase in (
            "IPv6 transition addresses (NAT64, 6to4, Teredo, ISATAP) embedding blocked IPv4 destinations",
            "does not apply Pulse Cloud's tenant-only special-use block",
            "non-metadata receiver in `100.64.0.0/10`",
            "(AUDIT_LOGGING.md#audit-webhook-destination-rules)",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

        audit_webhook = (ROOT / "pkg/audit/webhook.go").read_text(encoding="utf-8")
        self.assertIn("securityutil.EmbeddedIPv4Candidates(ip)", audit_webhook)
        self.assertNotIn("TreatSpecialUseAsPrivate", audit_webhook)

    def test_ntfy_headers_and_static_custom_header_rules_match_source(self):
        self.assertEqual(
            DOC.read_bytes(),
            (ROOT / "frontend-modern/public/docs/WEBHOOKS.md").read_bytes(),
        )
        text = " ".join(DOC.read_text(encoding="utf-8").split())
        delivery = (
            ROOT / "internal/notifications/webhook_delivery.go"
        ).read_text(encoding="utf-8")

        for marker in (
            'priority = "urgent"',
            'priority = "high"',
            'priority := "default"',
            'severityTag = "rotating_light"',
            'severityTag = "warning"',
            'severityTag := "information_source"',
            'tags := "white_check_mark,pulse,resolved"',
            'tags = "arrow_right,pulse,resolved"',
            'title = fmt.Sprintf("%s: %s", strings.ToUpper(resolvedAlertVerb(a)), a.ResourceName)',
            'if strings.Contains(value, "{{") {',
            "setWebhookIntegrityHeaders(req, webhook.SigningSecret, opts.eventID, payload)",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, delivery)

        for phrase in (
            "### ntfy headers, priorities, and tags",
            "`Priority` is `urgent` for critical, `high` for warning, and `default` for info.",
            "using `rotating_light` for critical, `warning` for warning, and `information_source` for info",
            "`Tags: white_check_mark,pulse,resolved`",
            "`Tags: arrow_right,pulse,resolved`",
            "`MOVED: <resource>`",
            "`CLOSED: <resource>`",
            "Pulse signs the exact plain-text wire bytes ntfy receives with `X-Pulse-Timestamp` and `X-Pulse-Signature`.",
            "Pulse does not expand Go template placeholders (`{{...}}`) in custom headers and skips any header whose value contains `{{`.",
            "Pulse sets `X-Pulse-Event-ID` (and `X-Pulse-Timestamp` and `X-Pulse-Signature` when `signingSecret` is configured) after custom headers, so custom headers cannot override them.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

    def test_teams_webhook_templates_match_source(self):
        self.assertEqual(
            DOC.read_bytes(),
            (ROOT / "frontend-modern/public/docs/WEBHOOKS.md").read_bytes(),
        )
        text = " ".join(DOC.read_text(encoding="utf-8").split())
        templates = (
            ROOT / "internal/notifications/webhook_templates.go"
        ).read_text(encoding="utf-8")

        for marker in (
            'Service:            "teams"',
            'Label:              "Microsoft Teams"',
            '"@type": "MessageCard"',
            '{{if .Mention}}"text": "{{.Mention | jsonString}}",{{end}}',
            '{"name": "Value", "value": "{{.ValueFormatted | jsonString}}"}',
            'Service:     "teams-adaptive"',
            'Label:       "Teams (Adaptive)"',
            '"contentType": "application/vnd.microsoft.card.adaptive"',
            '"version": "1.4"',
            '"color": "{{if .NotRecovered}}Accent{{else}}Good{{end}}"',
            '"type": "Action.OpenUrl"',
            '{"title": "Current Value", "value": "{{.ValueFormatted | jsonString}}"}',
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, templates)

        for phrase in (
            "### Microsoft Teams: Adaptive Card vs legacy MessageCard",
            "choose **Teams (Adaptive)** (`teams-adaptive`) for new setups and Teams Workflows / Power Automate webhook URLs.",
            "Legacy **Teams** (`teams`) sends the deprecated Office 365 Connector `MessageCard` format.",
            "Adaptive Card v1.4 envelope (`\"type\": \"message\"` with `\"contentType\": \"application/vnd.microsoft.card.adaptive\"`)",
            "The built-in Adaptive Card template does not render `{{.Mention}}`, so customize the payload template if you need mentions. Its `Current Value` and `Threshold` facts use `{{.ValueFormatted}}` and `{{.ThresholdFormatted}}`.",
            "renders optional `{{.Mention}}` in `text`, shows `{{.ValueFormatted}}` and `{{.ThresholdFormatted}}` values, and includes an `OpenUri` **View in Pulse** button on firing alerts.",
            "Pulse appends `%` for `cpu`, `memory`, `disk`, `usage`, `disk-wearout`, `docker-container-memory-limit`, and `docker-service-health`.",
            "It appends `MB/s` for `diskRead`, `diskWrite`, `networkIn`, and `networkOut`, and `°C` for `temperature` and `diskTemperature`. It appends `days` for `backup-age`, `minutes` for `message-age`, and `days` or `GiB` for `snapshot-age`. Other alert types such as offline and restart-loop carry no unit. Every built-in service template renders these fields.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

    def test_inline_webhook_url_service_mismatch_and_ntfy_header_checks_match_source(self):
        self.assertEqual(
            DOC.read_bytes(),
            (ROOT / "frontend-modern/public/docs/WEBHOOKS.md").read_bytes(),
        )
        text = " ".join(DOC.read_text(encoding="utf-8").split())
        presentation = (
            ROOT / "frontend-modern/src/utils/alertWebhookPresentation.ts"
        ).read_text(encoding="utf-8")
        state = (
            ROOT / "frontend-modern/src/components/Alerts/useWebhookConfigState.ts"
        ).read_text(encoding="utf-8")

        for marker in (
            "actionLabel: 'Use /sendMessage'",
            "actionLabel: 'Add /sendMessage'",
            "This is a Discord channel link, not a webhook URL.",
            "Include a topic name in the ntfy URL path",
            "actionLabel: 'Switch to Teams (Adaptive)'",
            "actionLabel: 'Add /message'",
            "ALERT_WEBHOOK_NTFY_MANAGED_HEADERS",
            "will not override firing notifications.",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, presentation)

        self.assertIn("previousTemplateDefaults", state)

        for phrase in (
            "### Inline URL validation and service-mismatch quick-fixes",
            "if **Service Type** is left as **Generic** with no custom payload template and you paste a known Discord, Slack, Telegram, Pushover, PagerDuty, `ntfy.sh`, or Microsoft Teams URL",
            "If **Service Type** is set to legacy **Microsoft Teams** (`teams`) with a Teams Workflows / Power Automate URL, Pulse warns that Workflows URLs require Adaptive Cards and reject legacy MessageCard payloads, offering **Switch to Teams (Adaptive)**.",
            "Switching services preserves custom headers you added and replaces only the previous template's default headers (such as `Content-Type`).",
            "Pasting a `/getUpdates` URL offers a **Use `/sendMessage`** quick-fix, and omitting `/sendMessage` after `/bot<token>` offers an **Add `/sendMessage`** quick-fix.",
            "blocks Discord channel links (`/channels/...`) before save or test and points to **Server Settings → Integrations → Webhooks**.",
            "blocks bare URLs that omit a topic path (for example, `https://ntfy.sh`) before save or test, and warns inline if you add custom `Title`, `Priority`, or `Tags` headers that built-in **ntfy** overwrites on firing alerts.",
            "warns inline when the URL omits `/message` and offers an **Add `/message`** quick-fix alongside the `?token=` / `X-Gotify-Key` reminder.",
            "When you add a custom `Title`, `Priority`, or `Tags` header on a built-in **ntfy** webhook, Pulse also warns inline in the form that firing notifications overwrite those headers.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

    def test_webhook_quick_setup_routes_delivery_rehearsal_and_escalation_recovery(self):
        self.assertEqual(
            DOC.read_bytes(),
            (ROOT / "frontend-modern/public/docs/WEBHOOKS.md").read_bytes(),
        )
        text = " ".join(DOC.read_text(encoding="utf-8").split())
        alerting = (ROOT / "docs/ALERTING.md").read_text(encoding="utf-8")

        self.assertIn("### Rehearse the saved delivery path", alerting)
        self.assertIn("## Control reminders and handle an incident", alerting)

        for phrase in (
            "Clicking **Test** on a webhook card or inside the webhook editor keeps the result in a persistent, dismissible inline banner (**Test passed**, **Test sent, delivery paused**, or **Test failed** with the server's failure category, **Not retried** badge, guidance, and expandable **Technical details**).",
            "[read inline destination test results](ALERTING.md#read-inline-destination-test-results)",
            "expand **Rehearse alert delivery** in **Alerts → Notifications**.",
            "Failing rows show inline failure categories, **Not retried**, **Disabled**, and **Removed** badges, **Open settings** links, and a **Recovery delivery** summary once recovery starts.",
            "[rehearse the saved delivery path](ALERTING.md#rehearse-the-saved-delivery-path)",
            "When you disable or delete a webhook that an escalation level still targets, open **Alerts → Schedule → Alert escalation** to repair the level with **Use enabled destinations**, **Remove unavailable**, or **Open Notifications**.",
            "[control reminders and handle an incident](ALERTING.md#control-reminders-and-handle-an-incident)",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

        self.assertIn("### Read inline destination test results", alerting)


if __name__ == "__main__":
    unittest.main()
