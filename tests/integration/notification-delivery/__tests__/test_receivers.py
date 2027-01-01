"""Offline checks for the delivery proof's isolation and acceptance criteria."""

import datetime as dt
import json
import socket
import sys
import tempfile
import unittest
from email.message import EmailMessage
from email.policy import SMTP as SMTP_POLICY
from io import BytesIO
from pathlib import Path
from unittest.mock import Mock, patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from apprise_receiver import parse_args
from checks import channel, check_batch_visibility, check_delivery_records, check_pushover_interval
from pulse import Pulse, require_loopback
from receivers import SMTP, URLS, WebServer, checked_text
from scenarios import check_retry_identity, check_maintenance_recovery, check_warning_cycles

JSON = {"Content-Type": "application/json"}


class ReceiverChecks(unittest.TestCase):
    def test_pushover_interval_tracks_attempts_for_the_same_message(self):
        firing = "agent:restart-target::metric-threshold:cpu:alert"
        first = {"channel": "pushover", "eventId": firing, "at": 1.0, "accepted": False}
        other = {**first, "eventId": firing.replace("restart", "next"), "at": 1.1}
        peer = {**first, "channel": "ntfy", "at": 1.2}
        retry = {**first, "at": 6.0, "accepted": True}
        recovery = {**retry, "eventId": firing.removesuffix(":alert") + ":resolved", "at": 6.1}
        attempts = [first, other, peer]
        with self.assertRaisesRegex(AssertionError, "expected two Pushover attempts"):
            check_pushover_interval([*attempts, recovery], "restart-target")
        with self.assertRaisesRegex(AssertionError, "expected two Pushover attempts"):
            check_pushover_interval([*attempts, retry, retry], "restart-target")
        with self.assertRaisesRegex(AssertionError, r"after 4\.999 seconds"):
            check_pushover_interval([*attempts, {**retry, "at": 5.999}, recovery], "restart-target")
        check_pushover_interval([*attempts, retry, recovery], "restart-target")

    def test_retry_keeps_identity_but_recovery_and_new_alert_do_not(self):
        rows = [
            {"channel": ch, "text": name, key: value, "accepted": i > 0}
            for ch, key in [("email", "messageId"), ("ntfy", "sequenceId")]
            for i, (name, value) in enumerate(
                [("db", "original"), ("peer", "other"), ("db", "original"), ("db", "recovery")]
            )
        ]
        check_retry_identity(rows, "db", "peer", recovery=True)
        check_retry_identity([r for r in rows if "recovery" not in r.values()], "db", "peer")
        for offset, key in [(0, "messageId"), (4, "sequenceId")]:
            for index, wrong in [(2, "changed"), (1, "original"), (3, "original")]:
                with self.subTest(key=key, index=index), self.assertRaises(AssertionError):
                    broken = [dict(r) for r in rows]
                    broken[offset + index][key] = wrong
                    check_retry_identity(broken, "db", "peer", recovery=True)

    def test_apprise_command_accepts_only_its_local_target(self):
        target = "json://127.0.0.1:45123/notify"
        self.assertEqual(parse_args(["-t", "Ω", target]), ("Ω", 45123))
        for other in (
            target.replace("127.0.0.1", "receiver.test"),
            target.replace("45123", "70000"),
            target.replace("45123", "80"),
            target + "/other",
        ):
            with self.assertRaises(ValueError):
                parse_args(["-t", "title", other])
        with self.assertRaises(ValueError):
            parse_args(["-t", "title", target, target])

    def test_shared_listener_has_room_for_alert_and_warning_bursts(self):
        # The default backlog can reset a connection before the client
        # even receives the certificate it must reject.
        self.assertGreaterEqual(WebServer.request_queue_size, 2 * len(URLS))

    def test_group_summary_names_or_counts_each_member(self):
        row = {"channel": "discord", "accepted": True, "text": "batch-000, batch-001"}
        targets = ["batch-000", "batch-001", "batch-002"]
        with self.assertRaisesRegex(AssertionError, "named 2 and counted 0"):
            check_batch_visibility([row], ["discord"], targets)
        row["text"] += " … and 1 more not shown"
        check_batch_visibility([row], ["discord"], targets)
        with self.assertRaisesRegex(AssertionError, "repeated members"):
            check_batch_visibility([row, row], ["discord"], targets)

    def test_smtp_keeps_html_separate_from_delivery_counts(self):
        # Exercise the real SMTP parser without a network listener. The same
        # machine appears in both MIME alternatives and still counts once.
        lab = Mock(mode={}, email_bodies=[])
        lab.record.return_value = {}
        lab.verdict.return_value = "accept"
        handler = Mock()
        handler.server.lab = lab
        handler.wfile = BytesIO()
        mail = EmailMessage(policy=SMTP_POLICY)
        mail["To"] = "oncall@receiver.test"
        mail["Subject"] = "CPU alert"
        mail["Message-ID"] = "<notice@receiver.test>"
        mail.set_content("rack & Ω")
        mail.add_alternative("<b>rack &amp; Ω</b>", subtype="html", cte="base64")
        mail.add_attachment(b"<p>unrelated</p>", maintype="text", subtype="html", filename="log.html")
        handler.rfile = BytesIO(b"DATA\r\n" + mail.as_bytes() + b".\r\nQUIT\r\n")

        SMTP.handle(handler)

        lab.record.assert_called_once_with("email", "CPU alert\nrack & Ω\r\n", valid=True)
        lab.verdict.assert_called_once_with(lab.record.return_value)
        self.assertEqual(lab.email_bodies, ["<b>rack &amp; Ω</b>\r\n"])
        self.assertIn(b"250 2.0.0 Accepted", handler.wfile.getvalue())

    def test_accepted_messages_are_counted_independently_from_attempts(self):
        entry = {"type": "email", "success": True, "alertIds": ["agent:one", "agent:two"]}
        accepted = {"channel": "email", "accepted": True, "valid": True}
        check_delivery_records(
            [dict(entry, success=False), entry, dict(entry, type="email_resolved")],
            [dict(accepted, accepted=False), accepted, accepted, dict(accepted, test=True)],
        )
        with self.assertRaisesRegex(AssertionError, "wire only"):
            check_delivery_records([entry], [accepted, accepted])
        with self.assertRaisesRegex(AssertionError, "audit only"):
            check_delivery_records([entry], [])
        with self.assertRaisesRegex(AssertionError, "repeated incident"):
            check_delivery_records(
                [entry, dict(entry, alertIds=["agent:two"])], [accepted, accepted]
            )

    def test_saved_webhook_recoveries_match_each_warning(self):
        warning = "pulse-system-notification-delivery"
        entry = {
            "destinationId": "webhook:local-generic",
            "type": "webhook",
            "success": True,
            "alertIds": [warning],
        }
        recovery = dict(entry, type="webhook_resolved")

        def wire(event, start):
            body = {"event": event, "alerts": [{"id": warning, "startTime": start}]}
            return {"channel": "generic", "accepted": True, "valid": True, "text": json.dumps(body)}

        first, second = (wire("alert", n) for n in ("first", "second"))
        cleared, dismissed = (wire("resolved", n) for n in ("first", "second"))
        p = Mock(channels=["generic"])
        # A missing recovery can leave the receiver and the audit in agreement.
        p.audit.return_value = [entry, entry, recovery]
        p.lab.records = [first, second, dismissed]
        check_delivery_records(p.audit(), p.lab.records)
        with self.assertRaisesRegex(AssertionError, "generic"):
            check_warning_cycles(p, 2)

        p.audit.return_value = [entry, recovery, entry, recovery]
        p.lab.records = [first, cleared, second, cleared]
        with self.assertRaisesRegex(AssertionError, "start time"):
            check_warning_cycles(p, 2)
        p.lab.records = [first, dict(first, test=True), cleared, second, dismissed]
        check_warning_cycles(p, 2)

        p.channels.append("email")
        with self.assertRaisesRegex(AssertionError, "email"):
            check_warning_cycles(p, 2)

    def test_host_network_and_external_dns_are_refused(self):
        with (
            patch("socket.if_nameindex", return_value=[(1, "lo"), (2, "eth0")]),
            self.assertRaisesRegex(AssertionError, "isolated namespace"),
        ):
            require_loopback()
        with (
            patch("socket.if_nameindex", return_value=[(1, "lo")]),
            patch.object(Path, "read_text", return_value="nameserver 192.0.2.10\n"),
            self.assertRaisesRegex(AssertionError, "local DNS"),
        ):
            require_loopback()

    def test_name_resolution_can_only_change_the_fixture_hosts_file(self):
        with (
            tempfile.TemporaryDirectory() as directory,
            patch("pulse.OUT", Path(directory)),
            patch("pulse.require_loopback"),
        ):
            hosts = Path(directory, "hosts")
            hosts.write_text("leave this file alone")
            with self.assertRaisesRegex(AssertionError, "namespace-local hosts file"):
                Pulse.set_receiver_resolution(Mock(), False)
            self.assertEqual(hosts.read_text(), "leave this file alone")

    def test_failed_lookup_and_recovery_use_the_same_private_name(self):
        with (
            tempfile.TemporaryDirectory() as directory,
            patch("pulse.OUT", Path(directory)),
            patch("pulse.require_loopback"),
            patch.object(Path, "samefile", return_value=True),
            patch("socket.gethostbyname", side_effect=[socket.gaierror(), "127.0.0.1"]),
            patch("time.sleep"),
        ):
            hosts = Path(directory, "hosts")
            initial = "127.0.0.1 localhost\n::1 localhost\n127.0.0.1 receiver.test\n"
            hosts.write_text(initial)
            pulse = Mock()
            Pulse.set_receiver_resolution(pulse, False)
            self.assertNotIn("receiver.test", hosts.read_text())
            pulse.note.assert_called_with("lookup", host="receiver.test", address=None)
            Pulse.set_receiver_resolution(pulse, True)
            self.assertEqual(hosts.read_text(), initial)
            pulse.note.assert_called_with("lookup", host="receiver.test", address="127.0.0.1")

    def test_maintenance_recovery_requires_one_on_time_receipt_per_receiver(self):
        settle = dt.datetime(2026, 12, 30, tzinfo=dt.timezone.utc)
        deadline = settle + dt.timedelta(seconds=30)
        pulse = Mock(channels=["email", "ntfy"])

        def received(channel, offset):
            return dict(
                channel=channel, text="second-live", accepted=True, wall=settle.timestamp() + offset
            )

        original = [received("email", -400), received("ntfy", -400), received("email", 0)]
        pulse.lab.records = original + [
            dict(received("ntfy", -1), accepted=False),
            dict(received("ntfy", 8), text="outside-window"),
            received("ntfy", 29.9),
        ]
        check_maintenance_recovery(pulse, settle, deadline)
        for offsets in ([], [-0.1], [30], [5, 10]):
            with self.subTest(offsets=offsets), self.assertRaisesRegex(AssertionError, "ntfy"):
                pulse.lab.records = original + [received("ntfy", t) for t in offsets]
                check_maintenance_recovery(pulse, settle, deadline)

    def test_grouped_recovery_uses_the_original_receiver(self):
        self.assertEqual(channel({"type": "email_resolved"}), "email")
        self.assertEqual(
            channel({"type": "webhook_resolved", "destinationId": "webhook:local-telegram"}),
            "telegram",
        )
        self.assertEqual(
            channel({"type": "apprise", "destinationId": "destination:v2:example"}), "apprise"
        )

    def test_provider_limit_is_applied_to_the_wire_body(self):
        boundary = ("🚨" * 1024).encode()
        self.assertTrue(checked_text("ntfy", {}, boundary))
        with self.assertRaisesRegex(AssertionError, "body size"):
            checked_text("ntfy", {}, boundary + b"x")
        with self.assertRaisesRegex(AssertionError, "UTF-8"):
            checked_text("gotify", JSON, b'{"message":"\\ufffd"}')

    def test_http_header_bytes_keep_the_original_title(self):
        title = "Σ 🚨".encode().decode("latin-1")
        self.assertEqual(checked_text("ntfy", {"Title": title}, b"CPU"), "Σ 🚨 CPU")

    def test_saved_destination_test_cannot_stand_in_for_a_queued_send(self):
        headers = {**JSON, "User-Agent": "Pulse-Monitoring/2.0 (Test)"}
        test = b'{"alert":{"id":"test-1"},"event":"alert"}'
        self.assertTrue(checked_text("generic", headers, test))
        with self.assertRaises((KeyError, AssertionError)):
            checked_text("generic", JSON, test)
        with self.assertRaisesRegex(AssertionError, "test webhook"):
            checked_text("generic", headers, b'{"alert":{"id":"live"}}')

    def test_discord_uses_the_combined_embed_limit(self):
        embed = {"title": "Test", "description": "A" * 3000}
        self.assertTrue(checked_text("discord", JSON, json.dumps({"embeds": [embed]}).encode()))
        with self.assertRaisesRegex(AssertionError, "Discord total"):
            checked_text("discord", JSON, json.dumps({"embeds": [embed, embed]}).encode())

    def test_telegram_checks_the_visible_text_and_markup(self):
        def message(text):
            return json.dumps({"text": text, "chat_id": "-1234", "parse_mode": "HTML"}).encode()

        visible = checked_text("telegram", JSON, message("<b>&amp; &lt;host&gt;</b>"))
        self.assertEqual(visible, "& <host>")
        link = '<a href="https://example.test/?a=1&amp;b=2"><b>status</b></a>'
        self.assertEqual(
            checked_text("telegram", JSON, message("see " + link + " &#x2713;")), "see status ✓"
        )
        with self.assertRaisesRegex(AssertionError, "unknown tag"):
            checked_text("telegram", JSON, message("host <sensor>CPU</sensor>"))
        for invalid in (
            "host <sensor>",
            "host <b ",
            "<!--hidden-->host",
            "<!DOCTYPE html>host",
            "<?xml version='1.0'?>host",
            "<b>host</a>",
            "<b>host",
            "<a>link</a>",
            '<a href="">link</a>',
            '<b id="1">host</b>',
        ):
            with self.subTest(invalid=invalid), self.assertRaises(AssertionError):
                checked_text("telegram", JSON, message(invalid))
        # The size limit applies to the decoded text, including text following a tag.
        full = "<b>" + "&lt;" * 4096 + "</b>"
        self.assertEqual(checked_text("telegram", JSON, message(full)), "<" * 4096)
        with self.assertRaisesRegex(AssertionError, "Telegram size"):
            checked_text("telegram", JSON, message(full + "!"))

    def test_plain_alert_text_cannot_ping_a_channel(self):
        raw = json.dumps({"text": "rack <!channel>"}).encode()
        with self.assertRaisesRegex(AssertionError, "mention"):
            checked_text("slack", JSON, raw)
        raw = json.dumps({"text": "rack &lt;!channel&gt;"}).encode()
        self.assertTrue(checked_text("slack", JSON, raw))


if __name__ == "__main__":
    unittest.main()
