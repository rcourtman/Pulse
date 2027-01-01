"""Loopback-only HTTP and SMTP observers. No third party modules."""

import email
import email.policy
import html
import json
import socket
import socketserver
import ssl
import subprocess
import tempfile
import threading
import time
from contextlib import ExitStack
from html.parser import HTMLParser
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import urlsplit

URLS = {
    "ntfy": "/ntfy/queue",
    "gotify": "/gotify/message?token=fixture-only",
    "pushover": "/pushover/1/messages.json",
    "telegram": "/telegram/botfixture-only/sendMessage?chat_id=-1234",
    "discord": "/discord/api/webhooks/1001/fixture-only",
    "slack": "/slack/services/TST/000/fixture-only",
    "generic": "/generic/accept",
    "apprise": "/notify",
}
ALL = list(URLS) + ["email"]
ACK = {
    "pushover": b'{"status":1}',
    "ntfy": b'{"event":"message","id":"test"}',
    "telegram": b'{"ok":true,"result":{"message_id":1}}',
    "slack": b"ok",
    "apprise": b'{"success":true}',
    "discord": b"",
    "gotify": b'{"id":1}',
}


def require(condition, message):
    if not condition:
        raise AssertionError(message)


class TelegramText(HTMLParser):
    """Read only the balanced HTML subset emitted by the built-in templates."""

    def __init__(self):
        # Keep escaped angle brackets separate from unfinished markup.
        super().__init__(convert_charrefs=False)
        self.tags = []
        self.parts = []

    def handle_starttag(self, tag, attrs):
        require(tag in ("b", "a"), "unknown tag")
        if tag == "a":
            require(len(attrs) == 1 and dict(attrs).get("href"), "invalid link")
        else:
            require(not attrs, "unexpected bold attributes")
        self.tags.append(tag)

    def handle_endtag(self, tag):
        require(self.tags and self.tags.pop() == tag, "unexpected closing tag")

    def handle_data(self, data):
        require("<" not in data, "invalid Telegram markup")
        self.parts.append(data)

    def handle_entityref(self, name):
        self.parts.append(html.unescape(f"&{name};"))

    def handle_charref(self, name):
        self.handle_entityref("#" + name)

    def handle_decl(self, decl):
        raise AssertionError("unexpected declaration in Telegram text")

    handle_comment = handle_pi = unknown_decl = handle_decl

    def visible_text(self, markup):
        # HTMLParser can silently discard an unfinished tag at end of input.
        require(markup.rfind("<") <= markup.rfind(">"), "unfinished Telegram tag")
        self.feed(markup)
        self.close()
        require(not self.tags, "unclosed Telegram tag")
        return "".join(self.parts)


def checked_text(channel, headers, raw):
    require(channel in ALL or channel == "control", "unexpected delivery route")
    text = raw.decode("utf-8")
    require("\ufffd" not in text, "damaged UTF-8")
    if channel == "ntfy":
        require(0 < len(raw) <= 4096, "ntfy body size")
        # The HTTP parser exposes header bytes through ISO-8859-1.
        title = headers.get("Title", "").encode("latin-1").decode("utf-8")
        return title + " " + text
    require("application/json" in headers.get("Content-Type", ""), "expected JSON")
    data = json.loads(text)
    require("\ufffd" not in json.dumps(data, ensure_ascii=False), "damaged UTF-8 in JSON")
    if channel == "telegram":
        require(str(data["chat_id"]) == "-1234", "chat_id")
        require(data.get("parse_mode") == "HTML", "literal text")
        visible = TelegramText().visible_text(data["text"])
        require(0 < len(visible) <= 4096, "Telegram size")
        return visible
    if channel == "pushover":
        require(
            data.get("token") == "fixture-only" and data.get("user") == "fixture-user",
            "Pushover fields",
        )
        require(len(data["title"]) <= 250 and 0 < len(data["message"]) <= 1024, "Pushover size")
        if data.get("priority") == 2:
            require(
                int(data["retry"]) >= 30 and 0 < int(data["expire"]) <= 10800,
                "emergency parameters",
            )
    elif channel == "discord":
        require(not data.get("content"), "resource name became a Discord mention")
        total = 0
        for embed in data["embeds"]:
            require(len(embed["title"]) <= 256 and len(embed["description"]) <= 4096, "embed size")
            total += (
                len(embed["title"])
                + len(embed["description"])
                + len(embed.get("footer", {}).get("text", ""))
            )
            for field in embed.get("fields", []):
                require(
                    0 < len(field["name"]) <= 256 and 0 < len(field["value"]) <= 1024, "field size"
                )
                total += len(field["name"]) + len(field["value"])
        require(0 < total <= 6000, "Discord total")
    elif channel == "slack":
        require("<!channel>" not in data["text"], "Slack notification contains a channel mention")
        require(0 < len(data["text"]) <= 40000, "Slack text")
        for block in data.get("blocks", []):
            if "text" in block:
                if block["text"]["type"] == "mrkdwn":
                    require(
                        "<!channel>" not in block["text"]["text"],
                        "Slack block contains a channel mention",
                    )
                require(
                    0 < len(block["text"]["text"]) <= (150 if block["type"] == "header" else 3000),
                    "Slack block",
                )
            for field in block.get("fields", []):
                if field["type"] == "mrkdwn":
                    require(
                        "<!channel>" not in field["text"], "Slack field contains a channel mention"
                    )
                require(0 < len(field["text"]) <= 2000, "Slack field")
    elif channel == "gotify":
        require(data["message"].strip(), "Gotify message")
    elif channel == "apprise":
        require(data["title"] and data["body"], "Apprise payload")
    elif channel == "generic" and headers.get("User-Agent", "").endswith("(Test)"):
        require(data["alert"]["id"].startswith("test-"), "test webhook envelope")
    elif channel in ("generic", "control"):
        require(data["event"] in ("alert", "resolved") and data["alerts"], "webhook envelope")
    return json.dumps(data, ensure_ascii=False)


class WebServer(ThreadingHTTPServer):
    # Eight services share one listener. A second wave of requests can
    # arrive while accept() is still negotiating the first TLS handshakes.
    # A small listen backlog turns certificate tests into connection resets.
    request_queue_size = socket.SOMAXCONN


class Receivers(ExitStack):
    def __init__(self):
        super().__init__()
        self.mode = {}
        self.records = []
        self.email_bodies = []
        self.lock = threading.RLock()
        self.start = time.monotonic()
        self.release = threading.Event()
        self.quit_seen = threading.Event()
        self.tls_dir = Path(self.enter_context(tempfile.TemporaryDirectory(prefix="local-mail-")))
        self.http = self.serve(WebServer, HTTP)
        self.smtp = self.serve(MailServer, SMTP)
        self.tls = self.serve(WebServer, HTTP, tls=True)
        self.smtps = self.serve(MailServer, SMTP, tls=True)
        self.callback(self.release.set)

    def disconnect(self):
        # A real refusal or connect timeout, without the risk that an unrelated
        # process takes the vacant port. Keep a live control on self.http.
        self.reserved = {}
        for key in ("http", "smtp"):
            s = self.enter_context(socket.socket(socket.AF_INET, socket.SOCK_STREAM))
            s.bind(("127.0.0.1", 0))
            self.reserved[key] = (s, s.getsockname()[1])

    def reconnect(self):
        for key, cls, handler in [("http", WebServer, HTTP), ("smtp", MailServer, SMTP)]:
            s, port = self.reserved[key]
            s.close()
            self.serve(cls, handler, port=port)

    def serve(self, cls, handler, port=0, tls=False):
        server = self.enter_context(cls(("127.0.0.1", port), handler))
        server.lab = self
        if tls:
            cert, key = self.tls_dir / "cert.pem", self.tls_dir / "key.pem"
            if not cert.exists():
                subprocess.run(
                    [
                        "openssl",
                        "req",
                        "-x509",
                        "-newkey",
                        "rsa:2048",
                        "-nodes",
                        "-days",
                        "1",
                        "-subj",
                        "/CN=untrusted.test",
                        "-addext",
                        "subjectAltName=IP:127.0.0.1",
                        "-keyout",
                        str(key),
                        "-out",
                        str(cert),
                    ],
                    check=True,
                    stderr=subprocess.DEVNULL,
                )
            # The certificate is deliberately untrusted. Use a current protocol
            # so that it is the certificate check that fails.
            ctx = ssl.create_default_context(ssl.Purpose.CLIENT_AUTH)
            ctx.minimum_version = ssl.TLSVersion.TLSv1_2
            ctx.load_cert_chain(cert, key)
            server.socket = ctx.wrap_socket(server.socket, server_side=True)
        threading.Thread(target=server.serve_forever, args=(0.1,), daemon=True).start()
        self.callback(server.shutdown)
        return server.server_address[1]

    def record(self, channel, text, mode=None, valid=True):
        with self.lock:
            action = self.mode.get(channel, "ok") if mode is None else mode
            if isinstance(action, list):
                action = action.pop(0) if action else "ok"
            if callable(action):
                action = action(text)
            record = {
                "channel": channel,
                "text": text,
                "behavior": action,
                "wall": time.time(),
                "at": round(time.monotonic() - self.start, 3),
                "accepted": False,
                "valid": valid,
            }
            self.records.append(record)
            return record

    def verdict(self, row):
        mode = row["behavior"]
        if mode == "delayed-ack":
            row["accepted"] = True
            row["acceptedAt"] = round(time.monotonic() - self.start, 3)
            require(self.release.wait(12), "delivery was held longer than the test allowed")
            return "ok"
        if mode == "slow":
            time.sleep(3)
        if mode == "timeout":
            self.release.wait(35)
            return "close"
        if mode in ("hold", "accepted-hold"):
            row["accepted"] = mode == "accepted-hold"
            if row["accepted"]:
                row["acceptedAt"] = round(time.monotonic() - self.start, 3)
            self.release.wait(60)
            return "close"
        if mode in ("ok", "slow", "lost-ack", "echo", "incomplete", "hold-quit"):
            row["accepted"] = True
            row["acceptedAt"] = round(time.monotonic() - self.start, 3)
        return mode

    def count(self, channel, marker="", accepted=True):
        return sum(
            r["channel"] == channel and marker in r["text"] and (not accepted or r["accepted"])
            for r in self.records
        )

    def counts(self, marker="", accepted=True):
        return {c: self.count(c, marker, accepted) for c in ALL + ["control"]}


class HTTP(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_POST(self):
        channel = urlsplit(self.path).path.split("/")[1]
        if channel == "notify":
            channel = "apprise"
        raw = self.rfile.read(int(self.headers.get("Content-Length", "0")))
        lab = self.server.lab
        try:
            text = checked_text(channel, self.headers, raw)
            row = lab.record(channel, text)
        except (ValueError, KeyError, IndexError, TypeError, AssertionError) as exc:
            row = lab.record(channel, f"{exc}: {raw[:400]!r}", 400, valid=False)
        row["bytes"] = len(raw)
        row["test"] = self.headers.get("User-Agent", "").endswith("(Test)")
        row["eventId"] = self.headers.get("X-Pulse-Event-ID")
        if channel == "ntfy":
            row["sequenceId"] = self.headers.get("X-Sequence-ID")
        mode = lab.verdict(row)
        if mode in ("close", "lost-ack"):
            return
        # A 204 has no response body to truncate. Use the message response
        # for Discord when simulating a partial reply.
        code = (
            mode
            if isinstance(mode, int)
            else (204 if channel == "discord" and mode != "incomplete" else 200)
        )
        response = (
            ACK.get(channel, b"ok") if code < 300 else b'{"description":"fixture-private-no-echo"}'
        )
        if mode == "echo":
            response = raw
        self.send_response(code)
        if code in (429, 503):
            self.send_header(
                "X-RateLimit-Reset-After"
                if channel == "discord" and code == 429
                else "Retry-After",
                "8",
            )
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(response) + (8 if mode == "incomplete" else 0)))
        self.end_headers()
        self.wfile.write(response)


class MailServer(socketserver.ThreadingTCPServer):
    daemon_threads = True
    allow_reuse_address = True


class SMTP(socketserver.StreamRequestHandler):
    def handle(self):
        self.connection.settimeout(40)
        lab = self.server.lab
        pending = lab.mode.get("email")
        hold_quit = False
        # Stall before the greeting. Losing the reply to a completed DATA
        # transaction is a separate, ambiguous acceptance case.
        if pending == "timeout" or (
            isinstance(pending, list) and pending and pending[0] == "timeout"
        ):
            lab.verdict(lab.record("email", "no greeting"))
            return
        self.wfile.write(b"220 receiver.test ESMTP\r\n")
        while line := self.rfile.readline():
            cmd = line.split(b" ", 1)[0].strip().upper()
            if cmd == b"EHLO":
                self.wfile.write(b"250-receiver.test\r\n250-8BITMIME\r\n250 AUTH PLAIN\r\n")
            elif cmd == b"AUTH":
                if lab.mode.get("email") == 535:
                    lab.record("email", "AUTH", 535)
                    self.wfile.write(b"535 5.7.8 Invalid credentials\r\n")
                else:
                    self.wfile.write(b"235 2.7.0 OK\r\n")
            elif cmd == b"DATA":
                self.wfile.write(b"354 Send message\r\n")
                parts = []
                while body := self.rfile.readline():
                    if body == b".\r\n":
                        break
                    parts.append(body[1:] if body.startswith(b"..") else body)
                if not body:
                    return
                mail = email.message_from_bytes(b"".join(parts), policy=email.policy.default)
                text = (
                    str(mail["Subject"])
                    + "\n"
                    + "\n".join(
                        p.get_content() for p in mail.walk() if p.get_content_type() == "text/plain"
                    )
                )
                valid = (
                    len(mail.get_all("Subject", [])) == 1
                    and "\ufffd" not in text
                    and "oncall@receiver.test" in str(mail["To"])
                    and mail["Message-ID"] is not None
                )
                html = mail.get_body(preferencelist=("html",))
                if html is not None:
                    lab.email_bodies.append(html.get_content())
                row = lab.record("email", text, valid=valid)
                row["messageId"] = str(mail["Message-ID"])
                row["bytes"] = sum(map(len, parts))
                mode = lab.verdict(row)
                hold_quit = mode == "hold-quit"
                if mode in ("close", "lost-ack"):
                    return
                if isinstance(mode, int):
                    self.wfile.write(f"{mode} Delivery refused\r\n".encode())
                else:
                    self.wfile.write(b"250 2.0.0 Accepted\r\n")
            elif cmd == b"QUIT":
                if hold_quit:
                    # QUIT proves the sender has already received the final 250.
                    lab.quit_seen.set()
                    lab.release.wait(60)
                    return
                self.wfile.write(b"221 Bye\r\n")
                return
            else:
                self.wfile.write(b"250 OK\r\n")
