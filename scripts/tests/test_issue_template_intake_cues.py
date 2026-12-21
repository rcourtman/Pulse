#!/usr/bin/env python3
"""Guard diagnostic intake cues in GitHub bug and pre-release issue forms."""

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]
FORMS = ("bug_report.yml", "v6_rc_feedback.yml")


def _extract_details_block(text: str, summary: str) -> str:
    marker = f"<summary>{summary}</summary>"
    if text.count(marker) != 1:
        raise AssertionError(f"Expected exactly one {marker!r} block")
    body = text.split(marker, 1)[1].split("</details>", 1)[0]
    return " ".join(body.split())


class IssueTemplateIntakeCuesTest(unittest.TestCase):
    def test_forms_parse_as_valid_yaml_when_pyyaml_available(self):
        try:
            import yaml  # type: ignore
        except ImportError:
            self.skipTest("PyYAML not installed")
        for name in FORMS:
            with self.subTest(form=name):
                data = yaml.safe_load((ROOT / ".github/ISSUE_TEMPLATE" / name).read_text())
                self.assertIsInstance(data, dict)
                self.assertIsInstance(data.get("body"), list)

    def test_stall_intake_distinguishes_collection_errors_and_agent_queue_or_token_conflicts(self):
        for name in FORMS:
            with self.subTest(form=name):
                text = (ROOT / ".github/ISSUE_TEMPLATE" / name).read_text()
                block = _extract_details_block(text, "Dashboard stuck or readings stopped")
                for cue in (
                    "**Collection error**",
                    "**Poll failed**",
                    "**Stale** / **Stale data**",
                    "workstation or proxy clock differed from the Pulse server",
                    "`/api/auto-register` queueing",
                    "conflicting bound API token",
                    "`websocketStateStalled: true`",
                    '`action: "state_build_stalled"`',
                    "Do not run Diagnostics, restart Pulse or take a process dump",
                ):
                    self.assertIn(cue, block)

    def test_notification_intake_covers_non_retryable_muted_and_restart_maintenance_cues(self):
        for name in FORMS:
            with self.subTest(form=name):
                text = (ROOT / ".github/ISSUE_TEMPLATE" / name).read_text()
                block = _extract_details_block(text, "Notification delivery: Test versus ordinary alerts")
                for cue in (
                    "**Alerts → Destinations**",
                    "**Not retried**",
                    "**Alerts muted**",
                    "**Expected offline**",
                    "**Retired**",
                    "restarted during an active maintenance window",
                    "Do not send a Test, trigger an alert",
                ):
                    self.assertIn(cue, block)

    def test_sso_intake_covers_same_host_opt_in_and_idp_timeout_cues(self):
        for name in FORMS:
            with self.subTest(form=name):
                text = (ROOT / ".github/ISSUE_TEMPLATE" / name).read_text()
                block = _extract_details_block(text, "Single sign-on: setup check versus a new sign-in")
                for cue in (
                    "same host or a private network address",
                    "`PULSE_SSO_TRUSTED_ORIGINS`",
                    "`NO_PROXY`",
                    "blocked private address or IdP timeout",
                    "never include the value",
                    "Keep any working administrator session open",
                ):
                    self.assertIn(cue, block)


    def test_upgrade_intake_covers_update_history_noexec_and_docker_workload_cues(self):
        for name in FORMS:
            with self.subTest(form=name):
                text = (ROOT / ".github/ISSUE_TEMPLATE" / name).read_text()
                block = _extract_details_block(text, "Failed upgrade: which attempt, stop and recovery?")
                for cue in (
                    "**Settings → System → Updates → Update History**",
                    "mounted `noexec`",
                    "do not remount system paths",
                    "monitored Docker container update",
                    "**Manual**",
                    "`_pulse_backup_...`",
                    "do not force-remove backup containers",
                ):
                    self.assertIn(cue, block)


if __name__ == "__main__":
    unittest.main()
