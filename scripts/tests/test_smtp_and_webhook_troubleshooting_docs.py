"""Contract tests for v6.11.0-beta.9+ SMTP identity and webhook payload-fitting Help guidance."""

from pathlib import Path
import unittest


REPO_ROOT = Path(__file__).resolve().parents[2]
TROUBLESHOOTING_DOCS = [
    REPO_ROOT / "docs" / "TROUBLESHOOTING.md",
    REPO_ROOT / "frontend-modern" / "public" / "docs" / "TROUBLESHOOTING.md",
]


def _section(text: str, heading: str, next_heading: str) -> str:
    start = text.index(heading)
    end = text.index(next_heading, start + len(heading))
    return text[start:end]


class SmtpAndWebhookTroubleshootingDocsTest(unittest.TestCase):
    def test_emails_not_sending_documents_fqdn_ehlo_message_id_and_legacy_auth(self) -> None:
        for path in TROUBLESHOOTING_DOCS:
            text = path.read_text(encoding="utf-8")
            section = _section(text, "#### Emails not sending", "#### Webhooks failing")
            self.assertIn("Starting in `v6.11.0-beta.9` (and `v6.11.0`)", section, str(path))
            self.assertIn("`EHLO`", section, str(path))
            self.assertIn("`Message-ID`", section, str(path))
            self.assertIn("`pulse.local`", section, str(path))
            self.assertIn("`AUTH=LOGIN`", section, str(path))
            self.assertIn("`AUTH=PLAIN`", section, str(path))
            self.assertIn("`EHLO localhost`", section, str(path))
            self.assertIn("**From** address", section, str(path))

    def test_webhooks_failing_documents_provider_payload_fitting(self) -> None:
        for path in TROUBLESHOOTING_DOCS:
            text = path.read_text(encoding="utf-8")
            section = _section(
                text, "#### Webhooks failing", "#### Webhook response body is withheld"
            )
            self.assertIn("Starting in `v6.11.0-beta.9` (and `v6.11.0`)", section, str(path))
            self.assertIn("**Discord**", section, str(path))
            self.assertIn("**Pushover**", section, str(path))
            self.assertIn("**Slack**", section, str(path))
            self.assertIn("**PagerDuty**", section, str(path))
            self.assertIn("**ntfy**", section, str(path))
            self.assertIn("`dedup_key`", section, str(path))
            self.assertIn("`AlertURL`", section, str(path))
            self.assertIn("… and K more not shown", section, str(path))
            self.assertIn("4,096-byte", section, str(path))
            self.assertIn("`message-size-limit`", section, str(path))
            self.assertIn("`attachment.txt`", section, str(path))
            self.assertIn("HTTP 400", section, str(path))
            self.assertIn(
                "[ntfy message size limit](WEBHOOKS.md#ntfy-message-size-limit)",
                section,
                str(path),
            )
            self.assertIn("[Webhooks](WEBHOOKS.md)", section, str(path))

        webhooks_doc = (REPO_ROOT / "docs" / "WEBHOOKS.md").read_text(encoding="utf-8")
        self.assertIn("### ntfy message size limit", webhooks_doc)

    def test_missing_alerts_routes_to_escalation_recovery_and_delivery_rehearsal(self) -> None:
        for path in TROUBLESHOOTING_DOCS:
            text = path.read_text(encoding="utf-8")
            section = _section(
                text,
                "#### Test succeeds but real alerts are missing",
                "#### Recover retained delivery failures",
            )
            self.assertIn("Alerts → Schedule → Alert", section, str(path))
            self.assertIn("**Use enabled destinations**", section, str(path))
            self.assertIn("**Remove unavailable**", section, str(path))
            self.assertIn("Notifications** actions", section, str(path))
            self.assertIn(
                "(ALERTING.md#control-reminders-and-handle-an-incident)",
                section,
                str(path),
            )
            self.assertIn("**Delivery rehearsal**", section, str(path))
            self.assertIn("**Not retried**", section, str(path))
            self.assertIn("**Disabled**", section, str(path))
            self.assertIn("**Removed**", section, str(path))
            self.assertIn("**Open settings**", section, str(path))
            self.assertIn("**Recovery delivery**", section, str(path))
            self.assertIn(
                "(ALERTING.md#rehearse-the-saved-delivery-path)",
                section,
                str(path),
            )

        alerting_doc = (REPO_ROOT / "docs" / "ALERTING.md").read_text(encoding="utf-8")
        self.assertIn("## Control reminders and handle an incident", alerting_doc)
        self.assertIn("### Rehearse the saved delivery path", alerting_doc)


if __name__ == "__main__":
    unittest.main()
