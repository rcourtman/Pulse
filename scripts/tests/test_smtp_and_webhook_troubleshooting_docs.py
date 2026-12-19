"""Contract tests for v6.12.0 SMTP identity and webhook payload-fitting Help guidance."""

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
            self.assertIn("Starting in `v6.12.0`", section, str(path))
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
            self.assertIn("Starting in `v6.12.0`", section, str(path))
            self.assertIn("**Discord**", section, str(path))
            self.assertIn("**Pushover**", section, str(path))
            self.assertIn("**Slack**", section, str(path))
            self.assertIn("**PagerDuty**", section, str(path))
            self.assertIn("`dedup_key`", section, str(path))
            self.assertIn("`AlertURL`", section, str(path))
            self.assertIn("… and K more not shown", section, str(path))
            self.assertIn("[Webhooks](WEBHOOKS.md)", section, str(path))


if __name__ == "__main__":
    unittest.main()
