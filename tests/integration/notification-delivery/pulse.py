"""Drive exactly one private Pulse process and a fresh store per scenario."""

import datetime as dt
import http.client
import http.cookies
import json
import os
import secrets
import socket
import subprocess
import sys
import tempfile
import time
import urllib.parse
from pathlib import Path

from receivers import ALL, URLS, Receivers, require

OUT = Path("/evidence")
API = "127.0.0.1"
PORT = 7655
PROGRAM = ["/pulse"]
BASE = f"http://{API}:{PORT}"


def now():
    return dt.datetime.now(dt.UTC)


def require_loopback():
    require(
        {name for _, name in socket.if_nameindex()} == {"lo"},
        "run via run.sh in an isolated namespace",
    )
    require(
        Path("/etc/resolv.conf").read_text().splitlines()
        == ["nameserver 127.0.0.1", "options attempts:1 timeout:1"],
        "local DNS is required",
    )


def wait(predicate, timeout=24, description="condition", interval=0.2):
    deadline = time.monotonic() + timeout
    while True:
        value = predicate()
        if value:
            return value
        if time.monotonic() >= deadline:
            raise AssertionError(f"Timed out waiting for {description}")
        time.sleep(interval)


def write_json(path, obj):
    path.write_text(json.dumps(obj, ensure_ascii=False, indent=2, default=str) + "\n")


class Pulse:
    def __init__(self, name, channels=ALL):
        require_loopback()
        self.name = name
        self.channels = list(channels) + ["control"]
        self.dir = OUT / name
        self.dir.mkdir()
        self.store = tempfile.TemporaryDirectory(prefix="pulse-notifications-")
        self.root = Path(self.store.name)
        self.user = "lab-admin"
        self.password = "T1!" + secrets.token_hex(16) + "aB"
        self.cookies = http.cookies.SimpleCookie()
        self.token = None
        self.seen = {}
        self.proc = None
        self.log = (self.root / "server.log").open("ab")
        self.lab = Receivers()
        self.started = time.monotonic()
        self.trace = []
        self.ui_failures = []

    def __enter__(self):
        try:
            self.start(first=True)
            self.api(
                "/system/settings/update", "POST", {"webhookAllowedPrivateCIDRs": "127.0.0.1/32"}
            )
            cfg = self.api("/alerts/config")
            cfg.update(
                enabled=True,
                activationState="pending_review",
                disableAllAgents=False,
                disableAllAgentsOffline=True,
                timeThresholds={**cfg.get("timeThresholds", {}), "agent": 0},
                metricTimeThresholds={"agent": {"cpu": 0}},
                metricEvaluationWindows={"agent": {"cpu": 0}},
                agentDefaults={**cfg.get("agentDefaults", {}), "cpu": {"trigger": 80, "clear": 75}},
            )
            cfg["schedule"].update(
                notifyOnResolve=True,
                cooldown=0,
                initialNotify="all",
                grouping={"enabled": False, "window": 0, "byNode": False, "byGuest": False},
            )
            cfg["schedule"]["quietHours"]["enabled"] = False
            self.api("/alerts/config", "PUT", cfg)
            self.api("/alerts/activate", "POST", {})
            return self
        except BaseException:
            self.__exit__(True, None, None)
            raise

    def start(self, first=False):
        require(self.proc is None, "overlapping servers")
        env = {
            "PATH": os.getenv("PATH"),
            "HOME": str(self.root),
            "PULSE_DATA_DIR": str(self.root),
            "PULSE_AUTH_USER": self.user,
            "PULSE_AUTH_PASS": self.password,
            "FRONTEND_PORT": str(PORT),
            "BIND_ADDRESS": API,
            "DISCOVERY_ENABLED": "false",
            "PULSE_MOCK_MODE": "false",
            "PULSE_PUBLIC_URL": BASE,
            "PULSE_TELEMETRY": "false",
            "PULSE_DISABLE_AUTO_UPDATE": "true",
            "PULSE_UPDATE_SERVER": "http://127.0.0.1:9",
            "PULSE_DEV_DISABLE_BACKGROUND_AI": "true",
            "GOMAXPROCS": "2",
            "TZ": "UTC",
            "GODEBUG": "netdns=go",
        }
        if self.name == "apprise-cli":
            # The only executable on this server's PATH is the local stand-in.
            # Do not fall back to a system Apprise installation.
            directory = self.root / "commands"
            directory.mkdir(exist_ok=True)
            program = directory / "apprise"
            source = Path(__file__).with_name("apprise_receiver.py").read_bytes()
            program.write_bytes(f"#!{sys.executable} -I\n".encode() + source)
            program.chmod(0o700)
            env["PATH"] = str(directory)
        self.proc = subprocess.Popen(
            PROGRAM, stdout=self.log, stderr=self.log, cwd=self.root, env=env
        )

        def ready():
            if self.proc.poll() is not None:
                raise RuntimeError(f"server exit {self.proc.returncode}")
            try:
                return bool(self.api("/version", public=True))
            except (ConnectionError, OSError, http.client.HTTPException):
                return False

        wait(ready, timeout=40, description="version endpoint")
        self.cookies.clear()
        self.api("/login", "POST", {"username": self.user, "password": self.password}, public=True)
        require("pulse_csrf" in self.cookies, "Missing login cookie")
        if first:
            require(not self.api("/resources?limit=500")["data"], "nonempty estate")
            self.token = self.api(
                "/security/tokens",
                "POST",
                {"name": "Receiver matrix", "scopes": ["agent:report"], "expiresIn": "24h"},
            )["token"]
        self.api("/alerts/config")
        self.note("start", pid=self.proc.pid)

    def stop(self, hard=False):
        if self.proc is not None:
            if self.proc.poll() is None:
                self.proc.kill() if hard else self.proc.terminate()
            try:
                self.proc.wait(timeout=50)
            except subprocess.TimeoutExpired:
                self.proc.kill()
                self.proc.wait()
                raise
            self.note("kill" if hard else "stop", status=self.proc.returncode)
            self.proc = None

    def note(self, what, **detail):
        self.trace.append(
            dict(
                event=what,
                at=round(time.monotonic() - self.started, 3),
                utc=now().isoformat(),
                **detail,
            )
        )

    def api(self, path, method="GET", body=None, headers=None, public=False):
        client = http.client.HTTPConnection(API, PORT, timeout=15)
        h = {"Content-Type": "application/json", **(headers or {})}
        if path == "/agents/agent/report":
            h["Authorization"] = "Bearer " + self.token
        elif not public:
            h["Cookie"] = "; ".join(f"{k}={v.value}" for k, v in self.cookies.items())
            h["X-CSRF-Token"] = self.cookies["pulse_csrf"].value
        try:
            client.request(method, "/api" + path, json.dumps(body) if body is not None else None, h)
            response = client.getresponse()
            for cookie in response.headers.get_all("Set-Cookie") or []:
                self.cookies.load(cookie)
            data = response.read()
            if not 200 <= response.status < 300:
                message = data.decode()[:300] if not public else "setup or readiness"
                raise RuntimeError(f"{method} {path} {response.status} {message}")
            if not data:
                return None
            try:
                return json.loads(data)
            except ValueError:
                return data.decode()
        finally:
            client.close()

    def set_receiver_resolution(self, available):
        require_loopback()
        hosts = OUT / "hosts"
        require(hosts.samefile("/etc/hosts"), "missing namespace-local hosts file")
        local = "127.0.0.1 localhost\n::1 localhost\n"
        mapped = local + "127.0.0.1 receiver.test\n"
        require(hosts.read_text() == (local if available else mapped), "unexpected hosts file")
        hosts.write_text(mapped if available else local)
        try:
            address = socket.gethostbyname("receiver.test")
        except socket.gaierror:
            address = None
        require(address == (API if available else None), "unexpected receiver name resolution")
        self.note("lookup", host="receiver.test", address=address)
        if not available:
            # Let the Go resolver's five-second hosts cache expire after
            # validating the saved destinations and before firing the alert.
            time.sleep(5.5)

    def destinations(self, network="plain"):
        host = "receiver.test" if network == "dns" else API
        port = self.lab.tls if network == "tls" else self.lab.http
        mailport = self.lab.smtps if network == "tls" else self.lab.smtp
        if network == "down":
            self.lab.disconnect()
            port, mailport = (self.lab.reserved[k][1] for k in ("http", "smtp"))
        scheme = "https" if network == "tls" else "http"
        base = f"{scheme}://{host}:{port}"
        for channel in self.channels:
            if channel == "email":
                self.api(
                    "/notifications/email",
                    "PUT",
                    dict(
                        enabled=True,
                        provider="custom",
                        footerNote="Contact <Ops> & confirm" if self.name == "awkward" else "",
                        server=host,
                        port=mailport,
                        username="tester" if self.lab.mode.get("email") == 535 else "",
                        password="fixture-only" if self.lab.mode.get("email") == 535 else "",
                        tls=network == "tls",
                        startTLS=False,
                        rateLimit=1000,
                        **{"from": "pulse@receiver.test", "to": ["oncall@receiver.test"]},
                    ),
                )
            elif channel == "apprise":
                config = {
                    "mode": "http",
                    "serverUrl": base,
                    "configKey": "test",
                    "timeoutSeconds": 10,
                }
                if self.name == "apprise-cli":
                    config = {
                        "mode": "cli",
                        "targets": [f"json://127.0.0.1:{self.lab.http}/notify"],
                        "timeoutSeconds": 5,
                    }
                self.api("/notifications/apprise", "PUT", {"enabled": True, **config})
            else:
                address = (
                    f"{base}{URLS[channel]}"
                    if channel != "control"
                    else f"http://{API}:{self.lab.http}/control"
                )
                hook = {
                    "id": f"local-{channel}",
                    "name": "Local " + channel,
                    "url": address,
                    "method": "POST",
                    "service": channel if channel != "control" else "generic",
                    "enabled": True,
                    "headers": {},
                }
                if channel == "pushover":
                    hook.update(customFields={"token": "fixture-only", "user": "fixture-user"})
                self.api("/notifications/webhooks", "POST", hook)
        self.note("destinations", network=network, channels=self.channels)
        if network == "dns":
            self.set_receiver_resolution(False)

    def configure(self, grouping=None, quiet=None, quiet_end=None, **overrides):
        cfg = self.api("/alerts/config")
        cfg.update(**overrides)
        if grouping is not None:
            cfg["schedule"]["grouping"] = {
                "enabled": bool(grouping),
                "window": grouping,
                "byNode": False,
                "byGuest": False,
            }
        if quiet is not None:
            cfg["schedule"]["quietHours"] = {
                "enabled": quiet,
                "start": (now() - dt.timedelta(minutes=5)).strftime("%H:%M"),
                "end": (quiet_end or now() + dt.timedelta(minutes=10)).strftime("%H:%M"),
                "timezone": "UTC",
                "days": {
                    day: True
                    for day in [
                        "monday",
                        "tuesday",
                        "wednesday",
                        "thursday",
                        "friday",
                        "saturday",
                        "sunday",
                    ]
                },
                "suppress": {"performance": True, "offline": True, "storage": True},
            }
        self.api("/alerts/config", "PUT", cfg)
        self.note("config", grouping=grouping, quiet=quiet, end=quiet_end, changes=overrides)

    def report(self, machine, cpu=96, name=None):
        began = round(time.monotonic() - self.lab.start, 3)
        obj = {
            "agent": {"id": "agent-" + machine, "version": "1.0.0-e2e", "type": "unified"},
            "host": {
                "id": machine,
                "machineId": machine,
                "hostname": name or machine,
                "platform": "linux",
                "cpuCount": 4,
            },
            "metrics": {
                "cpuUsagePercent": cpu,
                "memory": {
                    "totalBytes": 8000000000,
                    "usedBytes": 2000000000,
                    "freeBytes": 6000000000,
                    "usage": 25,
                },
            },
            "timestamp": now().isoformat(),
        }
        reply = self.api("/agents/agent/report", "POST", obj)
        self.note("report", machine=machine, cpu=cpu, began=began)
        return reply

    def maintenance(self, machine, enabled, end=None):
        path = "/resources/" + urllib.parse.quote("agent:" + machine, safe="") + "/operator-state"
        if enabled:
            self.api(
                path,
                "PUT",
                {
                    "maintenanceStartAt": (now() - dt.timedelta(minutes=1)).isoformat(),
                    "maintenanceEndAt": (end or now() + dt.timedelta(minutes=15)).isoformat(),
                    "maintenanceScope": "resource_and_descendants",
                    "maintenanceReason": "Planned shutdown",
                },
            )
        else:
            self.api(path, "DELETE")
        check = self.api(path + "?view=lookup")
        require(
            bool((check.get("state") or {}).get("maintenanceWindowActive")) == enabled, str(check)
        )
        self.note("maintenance", machine=machine, enabled=enabled, end=end)

    def audit(self):
        entries = self.api("/notifications/delivery-log?limit=200")["entries"] or []
        for e in entries:
            self.seen[e["notificationId"], e["outcome"], e["attempts"], e["timestamp"]] = e
        return list(self.seen.values())

    def snapshot(self, step):
        result = {
            "health": self.api("/notifications/health"),
            "active": self.api("/alerts/active"),
            "diagnoses": self.api("/alerts/delivery-diagnosis"),
            "entries": self.audit(),
            "stats": self.api("/notifications/queue/stats"),
        }
        write_json(self.dir / (step + ".json"), result)
        self.note("snapshot", label=step, counts=self.lab.counts(), stats=result["stats"])
        write_json(self.dir / "wire.json", self.lab.records)
        write_json(self.dir / "timeline.json", self.trace)
        return result

    def browser(self, label, detail=False):
        check_email = self.name == label and label in ("awkward", "group")
        bodies = self.lab.email_bodies if check_email else None
        try:
            result = subprocess.run(
                [
                    "node",
                    str(Path(__file__).with_name("browser.cjs")),
                    str(self.dir),
                    label,
                    "detail" if detail else "sample",
                ],
                input=json.dumps([BASE, self.user, self.password, bodies]),
                text=True,
                capture_output=True,
                check=False,
                timeout=150,
            )
        except (OSError, subprocess.TimeoutExpired) as exc:
            self.ui_failures.append(label + ": " + str(exc)[:240])
            return
        (self.dir / (label + "-browser.log")).write_text(result.stdout + result.stderr)
        if result.returncode:
            self.ui_failures.append(label + ": " + result.stderr[:420])
        self.note("browser", label=label, detail=detail, exit=result.returncode)

    def __exit__(self, exc_type, exc, tb):
        try:
            try:
                if self.proc and self.proc.poll() is None:
                    self.snapshot("end")
            finally:
                self.stop()
        finally:
            self.lab.close()
            write_json(self.dir / "timeline.json", self.trace)
            write_json(self.dir / "wire.json", self.lab.records)
            write_json(self.dir / "ui-errors.json", self.ui_failures)
            self.log.close()
            # Leave runtime files, private logs and credentials in the
            # ephemeral namespace, including on a failed assertion.
            self.store.cleanup()
        if exc_type is None:
            require(not self.ui_failures, str(self.ui_failures))
