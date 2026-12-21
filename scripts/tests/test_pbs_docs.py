#!/usr/bin/env python3
"""Execute the PBS guide's recipes with synthetic tokens and guest-local TLS.

No real PBS/Pulse instance, installer, service or credential is used. Run the
loopback checks with pulse-worker-source-proof, not on the worker host.
"""

from contextlib import contextmanager
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
import os
from pathlib import Path
import re
import shutil
import ssl
import stat
import subprocess
import tempfile
import threading
import unittest

from agent_installer_test_support import credential_path_parser_fixture


ROOT = Path(__file__).resolve().parents[2]
DOC = ROOT / "docs/PBS.md"
PBS_TOKEN = "synthetic-pbs-secret"
AGENT_TOKEN = "synthetic-agent-secret"
AUTH_HEADER = f"PBSAPIToken=pulse-monitor@pbs!pulse-token:{PBS_TOKEN}"
PRIVATE_RESPONSE = json.dumps({
    "data": [], "token": PBS_TOKEN, "resource": "private-fixture-datastore",
}).encode() + b"\n"
DOWNLOAD_SELECTOR = 'installer_file="$config_dir/pbs-agent-install.sh"'


def blocks():
    # Nested list-item fences have two leading spaces, which are not shell
    # input when copied from the rendered guide.
    text = re.sub(r"^  ", "", DOC.read_text(), flags=re.MULTILINE)
    return re.findall(r"```bash\n(.*?)```", text, re.DOTALL)


def recipe(needle, *, also=None):
    matches = [block for block in blocks() if needle in block and (also is None or also in block)]
    if len(matches) != 1:
        raise AssertionError(f"expected one recipe containing {needle!r}")
    return matches[0]


def fixture_environment(home):
    env = dict(os.environ, HOME=str(home))
    # Keep all requests guest-local even if the proof runtime has proxy vars.
    for key in list(env):
        if key.lower().endswith("_proxy"):
            del env[key]
    return env


def certificate(directory, name):
    certificate = directory / f"{name}.pem"
    key = directory / f"{name}.key"
    subprocess.run([
        "openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes",
        "-keyout", str(key), "-out", str(certificate), "-days", "1",
        "-subj", "/CN=localhost", "-addext", "subjectAltName=DNS:localhost",
    ], check=True, capture_output=True)
    key.chmod(0o600)
    return certificate, key


def server_context(cert, key):
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    context.minimum_version = ssl.TLSVersion.TLSv1_2
    context.load_cert_chain(str(cert), str(key))
    return context


@contextmanager
def server(cert, key, status=200, installer=None, installer_path="/install.sh", response=b'{"data":[]}\n'):
    requests = []

    class Handler(BaseHTTPRequestHandler):
        def do_GET(self):
            requests.append((self.path, dict(self.headers)))
            self.send_response(status)
            if status == 302:
                self.send_header("Location", "/should-not-receive-credentials")
            self.end_headers()
            body = installer if self.path == installer_path else response
            self.wfile.write(body or b"fixture error\n")

        def log_message(self, *_args):
            pass

    http = HTTPServer(("127.0.0.1", 0), Handler)
    context = server_context(cert, key)
    http.socket = context.wrap_socket(http.socket, server_side=True)
    # Poll only the fixture server more often so teardown need not wait 500 ms.
    # This does not shorten any copied request, reader or cleanup deadline.
    thread = threading.Thread(target=http.serve_forever,
                              kwargs={"poll_interval": 0.05}, daemon=True)
    thread.start()
    try:
        yield http.server_address[1], requests
    finally:
        http.shutdown()
        http.server_close()
        thread.join(timeout=5)


def private_server(cert, key, status=200, installer=None, installer_path="/install.sh"):
    # The agent guide imports the shared TLS fixture. Only PBS diagnostic
    # checks use the credential-bearing synthetic response sensitivity marker.
    return server(cert, key, status, installer, installer_path, response=PRIVATE_RESPONSE)


class PBSDocsTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.temporary = tempfile.TemporaryDirectory()
        cls.cert, cls.key = certificate(Path(cls.temporary.name), "server")
        cls.other_cert, _ = certificate(Path(cls.temporary.name), "other")

    @classmethod
    def tearDownClass(cls):
        cls.temporary.cleanup()

    def test_tls_fixture_explicitly_rejects_legacy_protocols(self):
        self.assertEqual(server_context(self.cert, self.key).minimum_version,
                         ssl.TLSVersion.TLSv1_2)

    def test_shipped_copy_and_safe_scope(self):
        self.assertEqual(DOC.read_bytes(), (ROOT / "frontend-modern/public/docs/PBS.md").read_bytes())
        text = DOC.read_text()
        shell = "\n".join(blocks())
        self.assertNotRegex(shell, r"Authorization:|PBSAPIToken=|PULSE_SETUP_TOKEN=|--token(?:\s|=)|--insecure|curl\s+-[^\s]*k")
        self.assertNotIn("/api2/json/version", shell)
        self.assertNotIn("disable SSL verification", text)
        for phrase in ("both the user and the token", "Manual Token Setup",
                       "not the **PBS** token", "independently verified",
                       "An agent is not", "empty list is not proof",
                       "Do not delete backups", "Do not clear History"):
            self.assertIn(phrase, text)

    def test_history_checks_cover_batched_and_single_metric_requests(self):
        history = DOC.read_text().split("### PBS is connected but History stays empty\n")[1].split("\n### ")[0]
        for phrase in ("without\n   `metric`", "do not wait for a separate `metric=cpu` request",
                       "`metrics: {}`", "`metrics.cpu` array", "CPU is absent",
                       "`points` array for that single metric", "A measured zero is a\n   sample",
                       "Do not edit or replay", "Do not share a HAR", "enable\nDebug logging"):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, history)
        self.assertNotIn("completed request with `metric=cpu`", history)
        self.assertIn("does\n   not prove there is no data under another target", history)

    def slow_loading_guidance(self):
        return " ".join(DOC.read_text().split("### Slow Backup Loading\n")[1]
                        .split("\n### ")[0].split())

    def test_slow_loading_distinguishes_source_and_failed_evaluation(self):
        guidance = self.slow_loading_guidance()
        for phrase in ("does not establish an encrypted-datastore or PVE-proxy cause",
                       "**PBS** means direct PBS inventory", "**PVE file** means PVE storage inventory",
                       "failed monitoring check, not evidence that a backup failed",
                       "does not establish that this separate evaluation recovered"):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, guidance)
        self.assertIn("TROUBLESHOOTING.md#backup-age-alerts-were-not-evaluated", guidance)
        self.assertIn("#backups-are-visible-but-coverage-says-unprotected", guidance)
        self.assertIn("TROUBLESHOOTING.md#monitoring-is-mixed-between-proxmox-installations", guidance)

    def test_slow_loading_does_not_prescribe_a_connection_as_a_fix(self):
        guidance = self.slow_loading_guidance()
        self.assertIn("optional planned setup change", guidance)
        self.assertIn("only through PVE passthrough", guidance)
        self.assertIn("not a guaranteed performance or evaluation fix", guidance)
        self.assertIn("Check for an existing direct connection first", guidance)
        self.assertIn("certificate verification and privilege separation enabled", guidance)
        self.assertNotIn("The fix is to add PBS directly", guidance)
        self.assertIn("Do not add or recreate connections, install an agent, restart Pulse, clear History", guidance)
        self.assertIn("change retention/polling limits", guidance)
        self.assertIn("or run a backup, verification or restore", guidance)
        self.assertIn("not proof of restore readiness or guest thaw", guidance)

    def test_slow_loading_evidence_is_bounded_private_and_passive(self):
        guidance = self.slow_loading_guidance()
        self.assertIn("Pulse version, affected view, source indicator, observed loading duration", guidance)
        self.assertIn("relevant existing redacted error", guidance)
        self.assertIn("consistent placeholders", guidance)
        self.assertIn("do not share full responses, HAR exports or credentials", guidance)
        self.assertIn("stop and retain the observations already available", guidance)
        self.assertIn("rather than repeatedly refreshing or running diagnostics", guidance)
        self.assertIn("Use the existing native backup records meanwhile", guidance)

    def test_backup_source_help_matches_production_labels_and_read_states(self):
        guidance = " ".join(DOC.read_text().split("## Data Source Indicator\n")[1].split())
        presentation = (ROOT / "frontend-modern/src/features/proxmox/proxmoxBackupSourcePresentation.ts").read_text()
        labels = re.findall(r"badgeLabel: '([^']+)'", presentation)
        self.assertEqual(labels, ["PBS", "PVE file", "Snapshot"])
        for label in labels:
            self.assertIn(f"| **{label}** |", guidance)
        self.assertIn("PBS-backed storage target", guidance)
        self.assertIn("does not identify the storage type", guidance)
        self.assertIn("not a separate backup", guidance)
        self.assertIn("not a protection, verification, restore or thaw result", guidance)
        self.assertIn("not that missing backups do not exist", guidance)
        self.assertIn("keep the origin unknown", guidance)
        self.assertNotIn('**"PBS via PVE"** =', guidance)
        slow = self.slow_loading_guidance()
        self.assertIn("counts are incomplete even if the other inventory loaded", slow)
        self.assertIn("Missing rows do not mean no backups exist", slow)
        self.assertIn("do not repeatedly press Retry", slow)

    def test_every_documented_shell_recipe_parses(self):
        for command in blocks():
            with self.subTest(command=command):
                subprocess.run(["bash", "-n", "-c", command], check=True, capture_output=True)

    def test_new_setup_grants_audit_to_user_and_token(self):
        command = recipe("proxmox-backup-manager user create")
        with tempfile.TemporaryDirectory() as temporary:
            home = Path(temporary)
            tool = home / "proxmox-backup-manager"
            tool.write_text(
                "#!/usr/bin/env python3\nimport json, os, sys\n"
                "with open(os.environ['CALLS'], 'a') as f: f.write(json.dumps(sys.argv[1:]) + '\\n')\n"
            )
            tool.chmod(0o700)
            env = fixture_environment(home)
            env.update(PATH=f"{home}:{os.environ['PATH']}", CALLS=str(home / "calls.jsonl"))
            subprocess.run(["bash", "-eu", "-c", command], env=env, check=True)
            calls = [json.loads(line) for line in (home / "calls.jsonl").read_text().splitlines()]
            self.assertEqual(calls, [
                ["user", "create", "pulse-monitor@pbs", "--comment", "Pulse monitoring"],
                ["user", "generate-token", "pulse-monitor@pbs", "pulse-token"],
                ["acl", "update", "/", "Audit", "--auth-id", "pulse-monitor@pbs"],
                ["acl", "update", "/", "Audit", "--auth-id", "pulse-monitor@pbs!pulse-token"],
            ])
        # Same permission shapes as the owning implementation, not a claim of
        # running proxmox-backup-manager on a real appliance.
        source = (ROOT / "internal/api/configapi/setup_script_render.go").read_text()
        self.assertIn("proxmox-backup-manager acl update / Audit --auth-id pulse-monitor@pbs", source)
        self.assertIn('proxmox-backup-manager acl update / Audit --auth-id "$PULSE_TOKEN_ID"', source)

    def test_private_preparation_preserves_existing_content(self):
        for name in ("pbs-agent-token", "pbs-header"):
            command = recipe(f'credential_file="$config_dir/{name}"', also='vi "$credential_file"')
            self.assertIn('vi "$credential_file"', command)
            with self.subTest(name=name), tempfile.TemporaryDirectory() as temporary:
                home = Path(temporary)
                tools = home / "tools"
                tools.mkdir()
                editor = tools / "vi"
                editor.write_text('#!/bin/sh\n[ "$#" = 1 ] && [ -f "$1" ]\n')
                editor.chmod(0o700)
                env = fixture_environment(home)
                env["PATH"] = f"{tools}:{os.environ['PATH']}"
                path = home / ".config/pulse" / name
                for existing in (False, True):
                    if existing:
                        path.write_text("synthetic-existing-content\n")
                        path.chmod(0o644)
                        path.parent.chmod(0o755)
                    subprocess.run(["bash", "-eu", "-c", command], env=env, check=True)
                    self.assertEqual(stat.S_IMODE(path.stat().st_mode), 0o600)
                    self.assertEqual(stat.S_IMODE(path.parent.stat().st_mode), 0o700)
                    self.assertEqual(path.read_text(), "synthetic-existing-content\n" if existing else "")

    def run_curl(self, home, command, port, ca=None, hostname="localhost"):
        private = home / ".config/pulse"
        private.mkdir(parents=True, exist_ok=True, mode=0o755)
        header = private / "pbs-header"
        header.write_text(f"Authorization: {AUTH_HEADER}\n")
        header.chmod(0o644)
        earlier = private / "earlier-pbs-response"
        earlier.write_bytes(b"earlier private result\n")
        earlier.chmod(0o600)
        real_curl = shutil.which("curl")
        self.assertIsNotNone(real_curl)
        tools = home / "tools"
        tools.mkdir(exist_ok=True)
        recorder = tools / "curl"
        recorder.write_text(
            "#!/usr/bin/env python3\nimport json, os, sys\nfrom pathlib import Path\n"
            "with Path(os.environ['ARGV_RECEIPT']).open('a') as f: f.write(json.dumps(sys.argv[1:]) + '\\n')\n"
            "os.execv(os.environ['REAL_CURL'], [os.environ['REAL_CURL'], *sys.argv[1:]])\n"
        )
        recorder.chmod(0o700)
        receipt = home / "argv.json"
        receipt.write_text("")
        trace = home / "curl-trace.txt"
        (home / ".curlrc").write_text(
            f'header = "X-Curlrc-Injected: yes"\nverbose\ninsecure\nlocation\ntrace-ascii = "{trace}"\n'
        )
        env = fixture_environment(home)
        env.update(PATH=f"{tools}:{os.environ['PATH']}", REAL_CURL=real_curl, ARGV_RECEIPT=str(receipt),
                   CURL_HOME=str(home), XDG_CONFIG_HOME=str(home / ".config"))
        command = command.replace("https://pbs.example.com:8007", f"https://{hostname}:{port}")
        command = command.replace("https://pulse.example.com", f"https://{hostname}:{port}")
        if ca is not None:
            shutil.copyfile(ca, private / "pbs-ca.pem")
            # This is the guide's optional, independently verified CA-file form.
            self.assertEqual(command.count("curl --disable "), 1)
            command = command.replace("curl --disable ", 'curl --disable --cacert "$HOME/.config/pulse/pbs-ca.pem" ', 1)
        result = subprocess.run(["bash", "-eu", "-c", command], env=env, capture_output=True, timeout=20)
        calls = [json.loads(line) for line in receipt.read_text().splitlines()]
        self.assertEqual(len(calls), 1, "a copied recipe must invoke curl only once")
        argv = calls[0]
        self.assertEqual(argv[0], "--disable", "ignore local curl settings before other options")
        for secret in (PBS_TOKEN, AGENT_TOKEN, "private-fixture-datastore"):
            self.assertNotIn(secret, " ".join(argv))
            self.assertNotIn(secret.encode(), result.stdout + result.stderr, "private response leaked")
        self.assertNotIn("--insecure", argv)
        self.assertNotIn("-k", argv)
        self.assertFalse(trace.exists(), "curl defaults must not enable credential-bearing traces")
        self.assertEqual(earlier.read_bytes(), b"earlier private result\n")
        return result, argv

    def assert_private_response(self, home, result, expected=PRIVATE_RESPONSE):
        private = home / ".config/pulse"
        responses = list(private.glob("pbs-response.*"))
        self.assertEqual(len(responses), 1)
        response = responses[0]
        self.assertIn(str(response).encode(), result.stdout)
        self.assertEqual(response.read_bytes(), expected)
        for path, mode in ((private, 0o700), (private / "pbs-header", 0o600), (response, 0o600)):
            self.assertEqual(stat.S_IMODE(path.stat().st_mode), mode)

    def test_datastore_request_transmits_auth_only_in_header(self):
        with tempfile.TemporaryDirectory() as temporary, private_server(self.cert, self.key) as (port, requests):
            result, argv = self.run_curl(Path(temporary), recipe("--fail-with-body"), port, self.cert)
            self.assertEqual(result.returncode, 0, result.stderr.decode())
            self.assertIn("--max-time", argv)
            self.assertIn("--connect-timeout", argv)
            self.assertIn("@" + str(Path(temporary) / ".config/pulse/pbs-header"), argv)
            self.assertEqual(requests, [("/api2/json/admin/datastore", {
                **requests[0][1], "Authorization": AUTH_HEADER,
            })])
            self.assertNotIn("X-Curlrc-Injected", requests[0][1])
            self.assert_private_response(Path(temporary), result)

    def test_auth_errors_retain_body_and_fail(self):
        for status in (401, 403):
            with self.subTest(status=status), tempfile.TemporaryDirectory() as temporary:
                with private_server(self.cert, self.key, status) as (port, requests):
                    result, _ = self.run_curl(Path(temporary), recipe("--fail-with-body"), port, self.cert)
                    self.assertEqual(result.returncode, 22, result.stderr.decode())
                    self.assertEqual(len(requests), 1)
                    self.assert_private_response(Path(temporary), result)

    def test_redirect_is_not_followed_or_successful(self):
        with tempfile.TemporaryDirectory() as temporary, private_server(self.cert, self.key, 302) as (port, requests):
            result, _ = self.run_curl(Path(temporary), recipe("--fail-with-body"), port, self.cert)
            self.assertNotEqual(result.returncode, 0)
            self.assertEqual(len(requests), 1)
            self.assert_private_response(Path(temporary), result)

    def test_tls_rejects_untrusted_wrong_certificate_and_wrong_hostname(self):
        for ca, hostname in ((None, "localhost"), (self.other_cert, "localhost"), (self.cert, "127.0.0.1")):
            with self.subTest(ca=ca, hostname=hostname), tempfile.TemporaryDirectory() as temporary:
                with private_server(self.cert, self.key) as (port, requests):
                    result, _ = self.run_curl(Path(temporary), recipe("--fail-with-body"), port, ca, hostname)
                    self.assertEqual(result.returncode, 60, result.stderr.decode())
                    # Authentication is never sent over an unverified channel.
                    self.assertEqual(requests, [])
                    self.assert_private_response(Path(temporary), result, b"")

    def test_download_and_agent_file_handoff(self):
        # The downloaded fixture deliberately cannot install or change a
        # service. It verifies only the documented argument/file handoff.
        installer = credential_path_parser_fixture().encode()
        with tempfile.TemporaryDirectory() as temporary, private_server(self.cert, self.key, installer=installer) as (port, requests):
            home = Path(temporary)
            result, argv = self.run_curl(home, recipe(DOWNLOAD_SELECTOR), port, self.cert)
            self.assertEqual(result.returncode, 0, result.stderr.decode())
            self.assertEqual(len(requests), 1)
            self.assertEqual(requests[0][0], "/install.sh")
            self.assertNotIn("Authorization", requests[0][1])
            self.assertNotIn("X-Curlrc-Injected", requests[0][1])
            self.assertNotIn("--header", argv)
            saved = home / ".config/pulse/pbs-agent-install.sh"
            self.assertEqual(saved.read_bytes(), installer)
            self.assertEqual(stat.S_IMODE(saved.stat().st_mode), 0o600)
            self.assertEqual(list(saved.parent.glob("pbs-agent-download.*")), [])
            token = home / ".config/pulse/pbs-agent-token"
            token.write_text(AGENT_TOKEN + "\n")
            token.chmod(0o600)
            command = recipe('bash "$HOME/.config/pulse/pbs-agent-install.sh"')
            env = fixture_environment(home)
            env.update(EXPECTED_TOKEN=AGENT_TOKEN, INSTALL_RECEIPT=str(home / "agent-argv.json"))
            result = subprocess.run(["bash", "-eu", "-c", command], env=env, capture_output=True, timeout=10)
            self.assertEqual(result.returncode, 0, result.stderr.decode())
            self.assertEqual(json.loads((home / "agent-argv.json").read_text()), [
                "--url", "https://pulse.example.com", "--token-file", str(token),
                "--enable-proxmox", "--proxmox-type", "pbs", "--enable-docker=false",
            ])
            self.assertNotIn(AGENT_TOKEN.encode(), result.stdout + result.stderr)
        actual = (ROOT / "scripts/install.sh").read_text()
        self.assertIn('read_collector_token_file_safely "$TOKEN_FILE_PATH" true', actual)

    def test_failed_installer_download_is_nonzero(self):
        for status, exitcode in ((403, 22), (302, 1), (204, 1)):
            with self.subTest(status=status), tempfile.TemporaryDirectory() as temporary:
                with private_server(self.cert, self.key, status) as (port, requests):
                    home = Path(temporary)
                    result, _ = self.run_curl(home, recipe(DOWNLOAD_SELECTOR), port, self.cert)
                    self.assertEqual(result.returncode, exitcode, result.stderr.decode())
                    self.assertEqual(len(requests), 1)
                    self.assertFalse((home / ".config/pulse/pbs-agent-install.sh").exists())

    def test_private_response_assertion_rejects_console_output_regression(self):
        command = recipe("--fail-with-body")
        self.assertEqual(command.count('--output "$result_file" '), 1)
        unsafe = command.replace('--output "$result_file" ', "")
        with tempfile.TemporaryDirectory() as temporary, private_server(self.cert, self.key) as (port, requests):
            with self.assertRaisesRegex(AssertionError, "private response leaked"):
                self.run_curl(Path(temporary), unsafe, port, self.cert)
            self.assertEqual(len(requests), 1)

    def test_stale_readings_and_unread_capacity_match_backup_servers_table(self):
        table = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxBackupServersTable.tsx"
        ).read_text(encoding="utf-8")
        staleness = (
            ROOT / "frontend-modern/src/features/proxmox/proxmoxBackupStaleness.ts"
        ).read_text(encoding="utf-8")
        section = " ".join(
            DOC.read_text(encoding="utf-8")
            .split("### Stale PBS readings and unread datastore capacity\n", 1)[1]
            .split("\n### ", 1)[0]
            .replace("**", "")
            .replace("`", "")
            .split()
        )
        for source_token in (
            "const PBS_DATA_STALE = 'PBS data stale'",
            "const UNREAD_CAPACITY_NOTE = 'This does not mean the datastore is empty.'",
            "const pollStaleness = getPBSServerPollStaleness(server);",
            "pollStale: Boolean(pollStaleness),",
            "Stale. Capacity, forecasts and jobs are last reported values.",
            "Last reading & forecast",
            "Last reading",
            "Last forecast",
        ):
            with self.subTest(source_token=source_token):
                self.assertIn(source_token, table)
        for staleness_token in (
            "export const getPBSServerPollStaleness = (",
            "export const resolvePBSServerPollStalenessAt = (",
            "export const isPBSServerPollStale = (server: Resource): boolean =>",
            "const source = getResourceSourceStatus(server, 'pbs');",
            "const connStale = connHealth === 'stale';",
            "srcStatus !== 'pending' &&",
            "srcStatus !== 'unknown' &&",
            "'PBS collection failed' : 'PBS data stale'",
            "Last error: ${ensureStaleNoticeSentence(error)}",
        ):
            with self.subTest(staleness_token=staleness_token):
                self.assertIn(staleness_token, staleness)
        for phrase in (
            "Backup servers",
            "PBS data stale",
            "PBS collection failed means Pulse recorded a collection failure",
            "linked host agent still updates the host's last-seen time",
            "Never-polled pending or unknown PBS sources without an error stay quiet",
            "PBS data stale · <age>",
            "PBS collection failed · <age>",
            "only PBS's own last reading supplies the age",
            "the badge has no age and the collection banner says no reading time reported",
            "as Last status without repeating Stale",
            "Last reading",
            "Last reading & forecast",
            "Last forecast",
            "capacity, forecasts and jobs are last reported values",
            "Last error: ...",
            "Unavailable or Unknown capacity",
            "This does not mean the datastore is empty.",
            "suppresses fill forecasts until a valid capacity read returns",
            "Pausing a PBS connection skips polling without recording a synthetic poll success",
            "stops remaining reads, records the poll failure without publishing a truncated datastore list",
            "clears the removed entries from unified storage instead of leaving stale datastores behind",
            "failed datastore read still preserves the last known storage entries",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)
        self.assertIn("useRelativeTimeNow", table)
        self.assertIn("resolvePBSServerPollStalenessAt", table)

        monitor = (ROOT / "internal/monitoring/monitor_pbs_pmg.go").read_text(encoding="utf-8")
        pbs_poll = monitor.split("func (m *Monitor) pollPBSInstance(", 1)[1].split(
            "func (m *Monitor) pollPMGInstance(", 1
        )[0]
        for token in (
            "Skipping PBS poll: instance is paused",
            "if skipped {",
            "if ctxErr := ctx.Err(); ctxErr != nil {",
            "if instanceCfg.MonitorDatastores && datastoreDiscoveryErr == nil {",
        ):
            with self.subTest(monitor_token=token):
                self.assertIn(token, pbs_poll)

    def test_native_pbs_alert_isolation_and_cpu_units_match_runtime(self):
        section = " ".join(
            DOC.read_text(encoding="utf-8")
            .split("### PBS CPU and memory alerts\n", 1)[1]
            .split("\n### ", 1)[0]
            .replace("**", "")
            .replace("`", "")
            .split()
        )
        for phrase in (
            "native PBS node-status readings collected over the PBS API",
            "separate native pbs series rather than reusing a linked host agent",
            "percentage points (0 to 100%)",
            "treats that poll as a missing observation rather than zero usage",
            "clears stale PBS CPU and memory alerts immediately",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

        monitor = (ROOT / "internal/monitoring/monitor_pbs_pmg.go").read_text(encoding="utf-8")
        self.assertIn('const pbsNodeMetricsFamily = "pbs"', monitor)
        self.assertIn("func (m *Monitor) recordPBSNodeHistory(", monitor)
        window = (ROOT / "internal/monitoring/metric_window_provider.go").read_text(encoding="utf-8")
        self.assertIn("if strings.EqualFold(resourceType, pbsNodeMetricsFamily)", window)
        pbs_alerts = (ROOT / "internal/alerts/pbs.go").read_text(encoding="utf-8")
        self.assertIn("if !pbs.NodeMetricsUnavailable", pbs_alerts)
        self.assertIn("if cpuPercent > 0 && cpuPercent <= 1", pbs_alerts)
        self.assertIn("m.clearPBSMetricAlerts(pbs.ID)", pbs_alerts)

    def test_pbs_backup_skip_diagnostics_match_runtime(self):
        section = " ".join(
            DOC.read_text(encoding="utf-8")
            .split("### PBS status and jobs work, but no backups are listed\n", 1)[1]
            .split("\n### ", 1)[0]
            .replace("**", "")
            .replace("`", "")
            .split()
        )
        for phrase in (
            "Settings → System → Recovery",
            "Enable backup polling",
            "ENABLE_BACKUP_POLLING",
            "Settings → Infrastructure → Manage",
            "Excluded datastores",
            "monitorBackups",
            "Backup snapshots",
            "collected only while Datastores is on",
            "/api/connections",
            "scope.backups",
            "scope.datastores",
            "Do not paste the full response, cookies, or headers into a report",
            "PUT /api/config/nodes/<id>",
            "GET /api/config/nodes",
            "keeps the saved PBS token secret intact",
            "Pulse does not reveal saved token secrets",
            "removing and re-adding the PBS connection",
            "PBS backups fetched",
            "Settings → Support → System Logs",
            "Skipping PBS backup polling this cycle",
            "backup collection disabled for this connection",
            "datastore monitoring disabled for this connection",
            "backup polling globally disabled",
            "next run scheduled for ...",
            "a backup scan is already in progress",
            "backup polling schedule changed",
            "PBS client is no longer current",
            "monitoring runtime has stopped",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)
        self.assertNotIn("currently has no Backups toggle", section)
        monitoring_section = (
            ROOT / "frontend-modern/src/components/Settings/NodeModalMonitoringSection.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn("Backup snapshots", monitoring_section)
        self.assertIn("Collected only while", monitoring_section)

        monitor = (ROOT / "internal/monitoring/monitor_pbs_pmg.go").read_text(encoding="utf-8")
        for gate in ("!instanceCfg.MonitorBackups", "!instanceCfg.MonitorDatastores",
                     "!m.backupPollingEnabledSetting()"):
            self.assertIn(f"case {gate}:", monitor)
        self.assertIn('Msg("Skipping PBS backup polling this cycle")', monitor)
        for reason in (
            "backup collection disabled for this connection",
            "datastore monitoring disabled for this connection",
            "backup polling globally disabled",
        ):
            self.assertIn(f'logSkip("{reason}")', monitor)
        backup_poll = (ROOT / "internal/monitoring/pbs_backup_poll.go").read_text(encoding="utf-8")
        for reason in (
            "PBS client is no longer current",
            "a backup scan is already in progress",
            "backup polling schedule changed",
            "monitoring runtime has stopped",
        ):
            self.assertIn(f'return nil, "{reason}"', backup_poll)
        settings_nav = (ROOT / "frontend-modern/src/components/Settings/settingsNavCatalog.ts").read_text()
        self.assertIn("label: 'Support'", settings_nav)
        self.assertIn("label: 'System Logs'", settings_nav)
        node_handlers = (
            ROOT / "internal/api/configapi/config_node_handlers.go"
        ).read_text(encoding="utf-8")
        self.assertIn("nodeUpdateKeepsStoredSecret(req, updated.Password, updated.TokenValue)", node_handlers)
        self.assertIn("updated.MonitorBackups = *req.MonitorBackups", node_handlers)
        connections = (ROOT / "internal/api/connections_aggregator.go").read_text(encoding="utf-8")
        pbs_conn = connections.split("func buildPBSConnection(", 1)[1].split("func ", 1)[0]
        self.assertIn('"backups":     inst.MonitorBackups,', pbs_conn)
        self.assertIn('"datastores":  inst.MonitorDatastores,', pbs_conn)
        recovery_panel = (
            ROOT / "frontend-modern/src/components/Settings/RecoverySettingsPanel.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn("Enable backup polling", recovery_panel)
        node_modal = (
            ROOT / "frontend-modern/src/components/Settings/NodeModalMonitoringSection.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn("Excluded datastores (optional)", node_modal)

    def test_pbs_guide_matches_proxmox_backups_stale_banner_and_detail_line(self):
        section = " ".join(
            DOC.read_text(encoding="utf-8")
            .split("### Stale PBS readings and unread datastore capacity\n", 1)[1]
            .split("\n### ", 1)[0]
            .replace("**", "")
            .replace("`", "")
            .split()
        )
        for phrase in (
            "Some Proxmox backup readings are stale.",
            "Protection status, job counts, and restore points show the last values received before polling stopped.",
            "Some Proxmox backup collections failed.",
            "Protection status, job counts, and restore points for affected sources show the last values received before polling failed. Check the affected Proxmox VE or PBS connections in Settings.",
            "while Backup servers stay mounted during inventory loading or failure",
            "Last backup reading:",
            "up to three stale PVE nodes or PBS servers longest silence first",
            "(PBS)/(PVE)",
            "(no report for <age>)",
            "(no reading time reported)",
            "and <N> more source / and <N> more sources",
            "whose tooltips tick live in lockstep with the banner",
            "scoped live-ticking stale cues (Stale · <age>, Stale data, or compact Stale on phones for quiet sources, and Poll failed · <age> or Poll failed, including on phones, for explicit collection failures)",
            'drawer notices (Poll failed. for collection failures, or Readings are stale. / Source telemetry is stale. for quiet staleness, with aria-live="off" inside role="status")',
            "sourceStatus.{proxmox,pbs}.lastSeen",
            "sorting multi-source notices never-read and longest-silence first",
            "ignoring unset pre-2000 zero timestamps",
            "keeping healthy tables unsubscribed from the clock",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

        backups_table = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxBackupsTable.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn("Some Proxmox backup readings are stale.", backups_table)
        self.assertIn("Some Proxmox backup collections failed.", backups_table)
        self.assertIn('data-testid="proxmox-backups-collection-banner"', backups_table)
        self.assertIn('testId="proxmox-backups-collection-banner-detail"', backups_table)
        self.assertIn("data-failed-backup-sources", backups_table)
        self.assertIn("Protection status, job counts,", backups_table)
        self.assertIn("and restore points show the last values received before polling stopped.", backups_table)
        self.assertIn("sourceLabel: 'backup'", backups_table)
        self.assertIn("moreNoun: ['more source', 'more sources']", backups_table)
        self.assertIn("(inventoryShown() || (props.servers?.length ?? 0) > 0)", backups_table)
        self.assertIn("hasTimestampedStaleBackupSource() ? useRelativeTimeNow() : () => undefined", backups_table)
        self.assertIn("describeStaleBackupSources(staleBackupSources(), readStaleNow()())", backups_table)

        staleness = (
            ROOT / "frontend-modern/src/features/proxmox/proxmoxBackupStaleness.ts"
        ).read_text(encoding="utf-8")
        self.assertIn("source.provider === 'proxmox-pbs' ? 'PBS' : 'PVE'", staleness)
        self.assertIn("`Poll failed · ${age}`", staleness)
        self.assertIn(": 'Poll failed'", staleness)
        self.assertIn("`Stale · ${age}`", staleness)
        self.assertIn(": 'Stale data'", staleness)
        self.assertIn("compactBadge: collectionFailed ? 'Poll failed' : 'Stale'", staleness)
        self.assertIn("compareStaleBackupSources(a, b, effectiveNow)", staleness)

        shared = (
            ROOT / "frontend-modern/src/features/proxmox/proxmoxBackupsTableShared.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn('<span aria-live="off">{notice().detail}</span>', shared)

        summary = (
            ROOT / "frontend-modern/src/features/platformPage/staleSourceSummary.ts"
        ).read_text(encoding="utf-8")
        self.assertIn("export const STALE_SOURCE_ITEMS_NAMED = 3;", summary)
        self.assertIn("(no report for ${item.reportedAge})", summary)
        self.assertIn("(no reading time reported)", summary)
        self.assertIn("Last ${options.sourceLabel} reading: ${list}.", summary)

    def test_pbs_guide_documents_partial_collection_prometheus_metrics(self):
        section = " ".join(
            DOC.read_text(encoding="utf-8")
            .split("### Stale PBS readings and unread datastore capacity\n", 1)[1]
            .split("\n### ", 1)[0]
            .replace("**", "")
            .replace("`", "")
            .split()
        )
        for phrase in (
            "Partial PBS collection in Prometheus:",
            'pulse_monitor_poll_total{instance_type="pbs", result="partial"}',
            'instead of result="success" or result="error"',
            "does not increment pulse_monitor_poll_errors_total",
            "pulse_monitor_poll_last_success_timestamp still advances",
            "node metrics, datastore discovery or status, namespace discovery, or enabled job health collection",
            "A readable empty datastore list, expected optional endpoint limits",
            "Count success and partial together for reachability.",
            "Neither measures the separate background backup snapshot scan or proves a backup job passed.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

        poller = (
            ROOT / "internal/monitoring/monitor_pbs_pmg.go"
        ).read_text(encoding="utf-8")
        pbs_body = poller.split("func (m *Monitor) pollPBSInstance(", 1)[1].split("\nfunc ", 1)[0]
        for needle in (
            'InstanceType: "pbs",',
            "Partial:      pollErr == nil && readErr != nil,",
            'if ds.Error != "" {\n\t\t\t\t\tnoteReadFailure("pbs_datastore_status")',
            "m.recordTaskOutcome(InstanceTypePBS, instanceName, pollErr, readErr)",
            "pbs.JobEvidenceConfidencePartialError",
            "pbs.JobEvidenceConfidencePartialPermission",
        ):
            with self.subTest(needle=needle):
                self.assertIn(needle, pbs_body)

    def test_pbs_guide_documents_zero_vpn_outbound_agent_proxy_contract(self):
        self.assertEqual(
            DOC.read_bytes(),
            (ROOT / "frontend-modern/public/docs/PBS.md").read_bytes(),
        )
        guide = " ".join(DOC.read_text(encoding="utf-8").split())
        self.assertNotIn(
            "A connected host agent can send local readings but does not carry PBS datastore status or backup history to Pulse.",
            guide,
        )
        for phrase in (
            "Zero-VPN outbound agent proxy (NAT or hosted Pulse Cloud):",
            "--enable-proxmox --proxmox-type pbs",
            "proxyAgentId",
            "/api/agent/proxmox-proxy/ws",
            "proxmox-pbs-proxy.json",
            "https://127.0.0.1:8007",
            "/etc/proxmox-backup/proxy.pem",
            "AGENT_SECURITY.md#read-only-outbound-proxmox-and-pbs-api-proxy",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, guide)

        hostagent_proxy = (ROOT / "internal/hostagent/proxmox_proxy.go").read_text(encoding="utf-8")
        for marker in (
            'defaultPBSLoopbackBaseURL = "https://127.0.0.1:8007"',
            '"proxmox-pbs-proxy.json"',
            'certPath = "/etc/proxmox-backup/proxy.pem"',
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, hostagent_proxy)

        node_handlers = (ROOT / "internal/api/configapi/config_node_handlers.go").read_text(encoding="utf-8")
        self.assertIn("PBS connected via agent proxy", node_handlers)
        self.assertIn('Host:    "https://127.0.0.1:8007"', node_handlers)

    def test_pbs_guide_documents_failed_collection_ages_and_longer_telemetry_gaps(self):
        self.assertEqual(
            DOC.read_bytes(),
            (ROOT / "frontend-modern/public/docs/PBS.md").read_bytes(),
        )
        section = " ".join(
            DOC.read_text(encoding="utf-8")
            .split("### Stale PBS readings and unread datastore capacity\n", 1)[1]
            .split("\n### ", 1)[0]
            .split()
        )
        for phrase in (
            "On the collection-failure banner, each source takes its age only from the provider's own `lastSeen` timestamp, never from a linked host agent, and shows `(no reading time reported)` when no provider timestamp is present.",
            "On the stale-readings banner, a source without a provider delivery timestamp falls back to `(no report for <age>)` or `(no reading time reported)`",
            "keeps `(reported stale age: <age>)` visible alongside the provider reading (and can name one extra source when its longer gap would otherwise be hidden) until the provider clock catches up.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

        staleness = (
            ROOT / "frontend-modern/src/features/proxmox/proxmoxBackupStaleness.ts"
        ).read_text(encoding="utf-8")
        self.assertIn(
            "const resolveCollectionFailureAge = (lastReadingMs: number | null, nowMs?: number) =>",
            staleness,
        )
        self.assertIn("resolveStaleSourceAge(lastReadingMs, null, nowMs)", staleness)

        summary = (
            ROOT / "frontend-modern/src/features/platformPage/staleSourceSummary.ts"
        ).read_text(encoding="utf-8")
        for marker in (
            "const longerReportedGap = (item: StaleSourceItem, now: number): number =>",
            "${reading} (reported stale age: ${item.reportedAge})",
            "if (extra && !visible.includes(extra)) visible.push(extra);",
            "return `${item.name} (no reading time reported)`;",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, summary)

    def test_pbs_guide_documents_unmuting_api_only_pbs_server(self):
        self.assertEqual(
            DOC.read_bytes(),
            (ROOT / "frontend-modern/public/docs/PBS.md").read_bytes(),
        )
        section = " ".join(
            DOC.read_text(encoding="utf-8")
            .split("### Un-muting an API-only PBS server\n", 1)[1]
            .split("\n### ", 1)[0]
            .split()
        )
        for phrase in (
            "Mute all attention",
            "do not need to delete or recreate the PBS API connection",
            "Proxmox → Backups",
            "Backup servers",
            "**Alerts muted** or **Expected offline** badge in its server header",
            "**Retired**",
            "Choose **Resume monitoring** beside the badge to restore **Normal monitoring** while keeping unrelated operator overrides",
            "collapsed **Server** disclosure summary also shows the monitoring badge",
            "Show server",
            "Manage",
            "Operator overrides",
            "Normal monitoring",
            "Save overrides",
            "Clear all overrides",
            "Resource monitoring mode:",
            "Resume normal monitoring",
            "Operator state override",
            "does not change the PBS server's own monitoring mode",
            "ALERTING.md#control-reminders-and-handle-an-incident",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

        operator_state_api = (
            ROOT / "frontend-modern/src/api/resourceOperatorState.ts"
        ).read_text(encoding="utf-8")
        for marker in (
            "badgeLabel: 'Alerts muted'",
            "badgeLabel: 'Expected offline'",
            "badgeLabel: 'Retired'",
            "buildNormalMonitoringOperatorStateInput",
        ):
            with self.subTest(operator_state_api_marker=marker):
                self.assertIn(marker, operator_state_api)

        backup_servers = (
            ROOT / "frontend-modern/src/features/proxmox/ProxmoxBackupServersTable.tsx"
        ).read_text(encoding="utf-8")
        for marker in (
            "showLabel: 'Show server'",
            "'Resume monitoring'",
            "CPU, memory, network, disk, monitoring",
        ):
            with self.subTest(backup_servers_marker=marker):
                self.assertIn(marker, backup_servers)

        policy_panel = (
            ROOT / "frontend-modern/src/features/alerts/AlertIntentPolicyPanel.tsx"
        ).read_text(encoding="utf-8")
        for marker in ("Resource monitoring mode:", "'Resume normal monitoring'"):
            with self.subTest(policy_panel_marker=marker):
                self.assertIn(marker, policy_panel)

        operator_state = (
            ROOT / "frontend-modern/src/components/Infrastructure/ResourceOperatorStateSection.tsx"
        ).read_text(encoding="utf-8")
        for marker in (
            '<option value="normal">Normal monitoring</option>',
            '<option value="muted">Mute all attention</option>',
            "Clear all overrides",
            "'Save overrides'",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, operator_state)


if __name__ == "__main__":
    unittest.main()
