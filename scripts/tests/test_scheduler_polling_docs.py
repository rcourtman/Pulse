#!/usr/bin/env python3
"""Exercise copied scheduler diagnostics against secret-free local HTTP fixtures.

Run the HTTP tests through pulse-worker-source-proof for guest-local loopback.
The documentation, not a second hand-written client, supplies every command.
"""

from contextlib import contextmanager
from datetime import datetime, timezone
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
import os
from pathlib import Path
import re
import shutil
import stat
import subprocess
import tempfile
import threading
import time
import unittest


ROOT = Path(__file__).resolve().parents[2]
DOC = ROOT / "docs/api/SCHEDULER_HEALTH.md"
ROLLOUT = ROOT / "docs/operations/ADAPTIVE_POLLING_ROLLOUT.md"
ENDPOINT = "/api/monitoring/scheduler/health"
TOKEN = "synthetic-scheduler-doc-token"


def blocks():
    return re.findall(r"```bash\n(.*?)```", DOC.read_text(), re.DOTALL)


def request():
    # This also selects the old first query for a parent-source differential.
    return next(block for block in blocks() if ENDPOINT in block)


def snapshot(enabled=True):
    return {
        "updatedAt": "2026-10-03T12:00:00Z", "enabled": enabled,
        "queue": {"depth": 3, "dueWithinSeconds": 1, "perType": {"pve": 3}},
        "deadLetter": {"count": 1, "tasks": []}, "breakers": [], "staleness": [],
        "instances": [
            {"key": "pve::healthy", "pollStatus": {"lastSuccess": "2026-10-03T11:59:58Z", "consecutiveFailures": 0},
             "breaker": {"state": "closed"}, "deadLetter": {"present": False}},
            {"key": "pve::retrying", "pollStatus": {"lastSuccess": "2026-10-03T11:59:00Z", "consecutiveFailures": 2},
             "breaker": {"state": "half_open"}, "deadLetter": {"present": False}},
            {"key": "pve::failed", "pollStatus": {"lastSuccess": "2026-10-03T11:55:00Z", "consecutiveFailures": 5},
             "breaker": {"state": "open"}, "deadLetter": {"present": True, "reason": "permanent_failure"}},
        ],
    }


@contextmanager
def server(payload, status=200, *, incomplete_body=False, delay=0):
    calls = []

    class Handler(BaseHTTPRequestHandler):
        def do_GET(self):
            calls.append({"path": self.path, "method": self.command, "headers": dict(self.headers)})
            body = payload if isinstance(payload, bytes) else json.dumps(payload).encode()
            if delay:
                time.sleep(delay)
            self.send_response(status)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body) + (10 if incomplete_body else 0)))
            self.end_headers()
            self.wfile.write(body)

        def log_message(self, *_args):
            pass

    httpd = HTTPServer(("127.0.0.1", 0), Handler)
    # Poll only the fixture server more often so teardown need not wait 500 ms.
    # This does not shorten any copied request, reader or cleanup deadline.
    thread = threading.Thread(target=httpd.serve_forever,
                              kwargs={"poll_interval": 0.05}, daemon=True)
    thread.start()
    try:
        yield httpd.server_address[1], calls
    finally:
        httpd.shutdown()
        httpd.server_close()
        thread.join(timeout=5)


class SchedulerPollingDocsTest(unittest.TestCase):
    def exercise(self, payload=None, status=200, *, header="X-API-Token", missing_header=False,
                 refused_connection=False, incomplete_body=False, delay=0):
        payload = snapshot() if payload is None else payload
        with tempfile.TemporaryDirectory(prefix="pulse polling ") as temporary:
            directory = Path(temporary)
            home = directory / "home"
            credential = home / ".config/pulse/api-header"
            credential.parent.mkdir(parents=True, mode=0o700)
            if not missing_header:
                credential.write_text(f"{header}: {'Bearer ' if header == 'Authorization' else ''}{TOKEN}\n")
                credential.chmod(0o600)
            # --disable must defeat unsafe user defaults, not just omit -v itself.
            (home / ".curlrc").write_text("verbose\n")
            tools = directory / "tools"
            tools.mkdir()
            curl = tools / "curl"
            curl.write_text("#!/usr/bin/env python3\nimport json, os, sys\n"
                            "from pathlib import Path\n"
                            "Path(os.environ['CURL_ARGV']).write_text(json.dumps(sys.argv[1:]))\n"
                            "os.execv(os.environ['REAL_CURL'], ['curl', *sys.argv[1:]])\n")
            curl.chmod(0o700)
            argv_file = directory / "argv.json"
            env = dict(os.environ, HOME=str(home), TMPDIR=str(directory),
                       PATH=f"{tools}:{os.environ['PATH']}", CURL_ARGV=str(argv_file),
                       REAL_CURL=shutil.which("curl"))
            with server(payload, status, incomplete_body=incomplete_body, delay=delay) as (port, calls):
                # A closed fixture port supplies an actual connection refusal.
                if refused_connection:
                    with server(payload) as (closed_port, _):
                        pass
                    port = closed_port
                code = request().replace("http://127.0.0.1:7655", f"http://127.0.0.1:{port}")
                code = code.replace("http://HOST:7655", f"http://127.0.0.1:{port}")
                before = datetime.now(timezone.utc).replace(microsecond=0)
                result = subprocess.run(["bash", "-c", code], env=env, text=True,
                                        capture_output=True, timeout=25)
                after = datetime.now(timezone.utc)
                saved = list(directory.glob("pulse-scheduler.*/health.json"))
                sidecars = list(directory.glob("pulse-scheduler.*/request-times.txt"))
                if result.returncode == 0:
                    self.assertEqual(sidecars, [saved[0].with_name("request-times.txt")])
                    sidecar = sidecars[0]
                    self.assertIn(f"Request times: {sidecar}\n", result.stdout)
                    self.assertEqual(stat.S_IMODE(sidecar.stat().st_mode), 0o600)
                    requested, received = sidecar.read_text().splitlines()
                    pattern = "%Y-%m-%dT%H:%M:%SZ"
                    requested = datetime.strptime(
                        requested, f"Requested (UTC): {pattern}").replace(tzinfo=timezone.utc)
                    received = datetime.strptime(
                        received, f"Received (UTC): {pattern}").replace(tzinfo=timezone.utc)
                    self.assertLessEqual(before, requested)
                    self.assertLessEqual(requested, received)
                    self.assertLessEqual(received, after)
                    if delay >= 1:
                        self.assertLess(requested, received)
                else:
                    self.assertEqual(sidecars, [])
                files = [(path.read_bytes(), stat.S_IMODE(path.stat().st_mode),
                          stat.S_IMODE(path.parent.stat().st_mode)) for path in saved]
                return result, calls, json.loads(argv_file.read_text()), files

    def test_one_authenticated_request_with_both_supported_header_files(self):
        for header in ("X-API-Token", "Authorization"):
            with self.subTest(header=header):
                result, calls, args, files = self.exercise(header=header)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(len(calls), 1)
                self.assertEqual((calls[0]["path"], calls[0]["method"]), (ENDPOINT, "GET"))
                self.assertEqual(calls[0]["headers"][header],
                                 ("Bearer " if header == "Authorization" else "") + TOKEN)
                self.assertNotIn("Authorization" if header == "X-API-Token" else "X-API-Token",
                                 calls[0]["headers"])
                self.assertEqual(args[0], "--disable")
                self.assertNotIn(TOKEN, " ".join(args) + result.stdout + result.stderr)
                self.assertIn("Saved scheduler snapshot:", result.stdout)
                self.assertEqual(json.loads(files[0][0]), snapshot())
                self.assertEqual(files[0][1:], (0o600, 0o700))

    def test_request_has_bounded_timeouts_and_never_follows_redirects(self):
        _, _, args, _ = self.exercise()
        self.assertEqual(args[args.index("--connect-timeout") + 1], "5")
        self.assertEqual(args[args.index("--max-time") + 1], "15")
        self.assertNotIn("--location", args)
        self.assertNotIn("--insecure", args)

    def test_slow_response_keeps_separate_request_and_receipt_times(self):
        result, calls, _, _ = self.exercise(delay=1.2)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(len(calls), 1)

    def test_http_errors_and_redirects_never_become_successful_snapshots(self):
        for status in (301, 401, 403, 503):
            with self.subTest(status=status):
                # A plausible body cannot hide a failed read or leak its error text.
                payload = dict(snapshot(), error="private fixture error")
                result, calls, _, files = self.exercise(payload, status)
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(len(calls), 1)
                self.assertEqual(result.stdout, "")
                expected = ("Check access to this Pulse instance." if status in (401, 403)
                            else "No poll result.")
                self.assertEqual(result.stderr,
                                 f"Scheduler snapshot unavailable (HTTP {status}). {expected}\n")
                self.assertEqual(len(files), 1)
                self.assertEqual(json.loads(files[0][0]), payload)
                self.assertEqual(files[0][1:], (0o600, 0o700))

    def test_transport_failure_is_not_an_empty_queue(self):
        result, calls, _, _ = self.exercise(refused_connection=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(calls, [])
        self.assertEqual(result.stdout, "")
        self.assertEqual(result.stderr, "Scheduler snapshot unavailable (curl exit 7). No poll result.\n")

    def test_short_transfer_with_http_200_is_not_a_saved_snapshot(self):
        result, calls, _, files = self.exercise(incomplete_body=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(len(calls), 1)
        self.assertEqual(result.stdout, "")
        self.assertEqual(result.stderr, "Scheduler snapshot unavailable (curl exit 18). No poll result.\n")
        self.assertEqual(json.loads(files[0][0]), snapshot())
        self.assertEqual(files[0][1:], (0o600, 0o700))

    def test_missing_header_file_stops_without_an_anonymous_request(self):
        result, calls, _, _ = self.exercise(missing_header=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(calls, [])
        self.assertNotIn("Saved scheduler snapshot:", result.stdout)

    def test_invalid_json_and_unexpected_shapes_are_unavailable(self):
        for payload in (b"<html>login</html>", b"", b"{}\n" + json.dumps(snapshot()).encode(),
                        {}, {"enabled": True},
                        dict(snapshot(), enabled="true"), dict(snapshot(), instances=None)):
            with self.subTest(payload=payload):
                result, _, _, _ = self.exercise(payload)
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(result.stdout, "")
                self.assertEqual(result.stderr,
                                 "Scheduler snapshot unavailable. The response was not a scheduler snapshot.\n")

    def test_fixed_timing_empty_queue_is_preserved_not_reported_as_healthy(self):
        payload = dict(snapshot(False), instances=[], queue={"depth": 0}, deadLetter={"count": 0})
        result, _, _, files = self.exercise(payload)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse(json.loads(files[0][0])["enabled"])
        self.assertNotIn("healthy", result.stdout.lower())

    def test_capture_rejects_rows_that_cannot_be_compared(self):
        good = snapshot()
        cases = {
            "empty capture time": dict(good, updatedAt=""),
            "empty key": dict(good, instances=[{"key": "", "pollStatus": {}}]),
            "missing poll status": dict(good, instances=[{"key": "pbs::backup"}]),
            "duplicate key": dict(good, instances=[good["instances"][0]] * 2),
        }
        for condition, payload in cases.items():
            with self.subTest(condition=condition):
                result, calls, _, _ = self.exercise(payload)
                self.assertEqual(len(calls), 1)
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(result.stdout, "")
                self.assertEqual(result.stderr,
                                 "Scheduler snapshot unavailable. The response was not a scheduler snapshot.\n")

    def test_local_queries_reuse_one_snapshot_and_preserve_failing_instances(self):
        queries = [block for block in blocks()
                   if "jq " in block and ENDPOINT not in block and "--slurpfile" not in block]
        self.assertEqual(len(queries), 4)
        body = snapshot()
        body["queue"]["oldestOverdueSeconds"] = 0
        body["instances"][1]["pollStatus"]["lastError"] = {
            "at": "2026-10-03T11:59:30Z", "category": "transient", "message": "private fixture error",
        }
        body["instances"].extend([
            {"key": "pmg::partial", "connection": "https://private-fixture.invalid",
             "pollStatus": {"lastSuccess": "2026-10-03T11:59:58Z", "consecutiveFailures": 0,
                            "lastError": {"at": "2026-10-03T11:59:58Z", "category": "partial",
                                          "message": "private fixture error"}},
             "breaker": {"state": "closed"}, "deadLetter": {"present": False}},
            {"key": "pbs::no-result-yet", "pollStatus": {"consecutiveFailures": 0},
             "breaker": {"state": "closed"}, "deadLetter": {"present": False}},
            {"key": "pbs::no-breaker-reading", "pollStatus": {"consecutiveFailures": 0}},
            {"key": "pve::unknown-breaker", "pollStatus": {"consecutiveFailures": 0},
             "breaker": {"state": "unknown"}},
        ])
        with tempfile.TemporaryDirectory(prefix="saved scheduler ") as temporary:
            path = Path(temporary) / "health.json"
            path.write_text(json.dumps(body))
            results = []
            for query in queries:
                self.assertNotIn("curl", query)
                code = query.replace("/absolute/path/to/health.json", str(path))
                result = subprocess.run(["bash", "-eu", "-c", code], capture_output=True,
                                        text=True, timeout=5)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertNotIn("private fixture error", result.stdout)
                self.assertNotIn("private-fixture.invalid", result.stdout)
                decoder = json.JSONDecoder()
                text = result.stdout.strip()
                rows = []
                while text:
                    row, end = decoder.raw_decode(text)
                    rows.append(row)
                    text = text[end:].strip()
                results.append(rows)
            self.assertEqual(results[0], [{"updatedAt": snapshot()["updatedAt"], "enabled": True,
                                          "queueDepth": 3, "oldestQueuedOverdueSeconds": 0,
                                          "deadLetterCount": 1, "instanceCount": 7}])
            self.assertEqual(results[1], [
                {"key": "pve::retrying", "lastSuccess": "2026-10-03T11:59:00Z", "failures": 2,
                 "lastErrorAt": "2026-10-03T11:59:30Z", "lastErrorCategory": "transient"},
                {"key": "pve::failed", "lastSuccess": "2026-10-03T11:55:00Z", "failures": 5,
                 "lastErrorAt": None, "lastErrorCategory": None},
                {"key": "pmg::partial", "lastSuccess": "2026-10-03T11:59:58Z", "failures": 0,
                 "lastErrorAt": "2026-10-03T11:59:58Z", "lastErrorCategory": "partial"},
            ])
            self.assertEqual(results[2], [{"key": "pve::failed", "reason": "permanent_failure"}])
            self.assertEqual(results[3], [{"key": "pve::retrying", "state": "half_open"},
                                          {"key": "pve::failed", "state": "open"}])

    def compare(self, before, after, *, expected_key="", window_start="", window_end=""):
        query = next(block for block in blocks() if "--slurpfile earlier" in block)
        self.assertNotIn("curl", query)
        with tempfile.TemporaryDirectory(prefix="scheduler comparison ") as temporary:
            code = query
            for name, body in (("earlier", before), ("later", after)):
                path = Path(temporary) / f"{name}.json"
                path.write_bytes(body if isinstance(body, bytes) else json.dumps(body).encode())
                code = code.replace(f"/absolute/path/to/{name}/health.json", str(path))
            return subprocess.run(["bash", "-eu", "-c", code], capture_output=True,
                                  env=dict(os.environ, PULSE_EXPECTED_POLL_KEY=expected_key,
                                           PULSE_WINDOW_START_UTC=window_start,
                                           PULSE_WINDOW_END_UTC=window_end),
                                  text=True, timeout=5)

    def test_expected_connection_missing_from_both_snapshots_is_not_a_poll_result(self):
        key = 'pbs::lab "backup"'
        before = snapshot(False)
        after = dict(before, updatedAt="2026-10-03T12:03:00Z")
        result = self.compare(before, after, expected_key=key)
        self.assertEqual(result.returncode, 0, result.stderr)
        rows = {row["key"]: row for row in json.loads(result.stdout)["polls"]}
        self.assertEqual(set(rows), {row["key"] for row in before["instances"]} | {key})
        missing = rows[key]
        for field in ("before", "after", "breakerTransition", "resultMovement", "resultTiming", "changes"):
            self.assertIsNone(missing[field])

    def test_shared_window_is_independent_of_snapshot_timing(self):
        before = dict(snapshot(), instances=[])
        after = dict(snapshot(), updatedAt="2026-10-03T12:07:00Z", instances=[])
        cases = {
            "start": ("2026-10-03T12:01:00Z", "within_window"),
            "end": ("2026-10-03T13:05:00.000000001+01:00", "within_window"),
            "later": ("2026-10-03T12:05:00.000000002Z", "after_window"),
            "earlier": ("2026-10-03T12:00:59.999999999Z", "before_window"),
            "unreadable": ("not a timestamp", None),
            "unchanged": ("2026-10-03T12:00:00Z", None),
        }
        for key, (stamp, _) in cases.items():
            before["instances"].append({
                "key": key, "pollStatus": {"lastSuccess": "2026-10-03T12:00:00Z"},
            })
            after["instances"].append({
                "key": key, "pollStatus": {
                    "lastSuccess": stamp,
                    "lastError": {"at": "2026-10-03T12:04:00Z", "category": "partial"},
                },
            })
        after["instances"].append({"key": "new-row", "pollStatus": {"lastSuccess": cases["end"][0]}})

        result = self.compare(before, after, window_start="2026-10-03T12:01:00Z",
                              window_end="2026-10-03T12:05:00.000000001Z")
        self.assertEqual(result.returncode, 0, result.stderr)
        rows = {row["key"]: row for row in json.loads(result.stdout)["polls"]}
        self.assertEqual(rows["later"]["resultTiming"]["lastSuccess"], "between_starts")
        self.assertIsNone(rows["new-row"]["resultWindow"])
        for key, (_, expected) in cases.items():
            with self.subTest(key=key):
                self.assertEqual(rows[key]["resultWindow"], {
                    "lastSuccess": expected, "lastErrorAt": "within_window",
                })

    def test_shared_window_rejects_incomplete_invalid_or_unordered_bounds(self):
        start, end = "2026-10-03T12:01:00Z", "2026-10-03T12:05:00Z"
        before = snapshot()
        after = dict(snapshot(), updatedAt="2026-10-03T12:07:00Z")
        self.assertNotIn("resultWindow", self.compare(before, after).stdout)
        for first, second in (("", end), (start, ""), (end, start),
                              (start, "2026-10-03T13:01:00+01:00"),
                              (start, "2026-11-31T12:05:00Z")):
            with self.subTest(first=first, second=second):
                result = self.compare(before, after, window_start=first, window_end=second)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("observation window", result.stderr)
                self.assertEqual(result.stdout, "")

    def test_fixed_timing_comparison_joins_reordered_keys_and_keeps_partial_results(self):
        first = "2026-10-03T12:00:00.123456789+01:00"
        second = "2026-10-03T12:03:00.3+01:00"

        def row(key, success=None, *, failure=None, category=None, failures=0):
            status = {"consecutiveFailures": failures}
            if success is not None:
                status["lastSuccess"] = success
            if failure is not None:
                status["lastError"] = {"at": failure, "category": category,
                                       "message": "private fixture error"}
            return {"key": key, "connection": "https://private-fixture.invalid", "pollStatus": status}

        before = dict(snapshot(False), updatedAt=first, instances=[
            row("pve::progress", first),
            row("pbs::failing", first, failure=first, category="transient", failures=1),
            row("pve::partial", first),
            row("pbs::unchanged", first),
            row("pbs::unseen"),
            row("pbs::removed", first),
            row("pve::recovered", first, failure=first, category="partial"),
        ])
        after = dict(snapshot(False), updatedAt=second, instances=[
            row("pbs::unseen"),
            row("pve::recovered", second),
            row("pve::partial", second, failure=second, category="partial"),
            row("pbs::failing", first, failure=second, category="transient", failures=2),
            row("pbs::added", second),
            row("pbs::unchanged", first),
            row("pve::progress", second),
        ])
        result = self.compare(before, after)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("private-fixture.invalid", result.stdout)
        self.assertNotIn("private fixture error", result.stdout)
        value = json.loads(result.stdout)
        self.assertEqual(value["earlier"], {"updatedAt": first, "enabled": False})
        self.assertEqual(value["later"], {"updatedAt": second, "enabled": False})
        rows = {r["key"]: r for r in value["polls"]}
        self.assertEqual(len(value["polls"]), 8)
        self.assertEqual({key: r["changes"] for key, r in rows.items()}, {
            "pve::progress": ["lastSuccess"],
            "pbs::failing": ["consecutiveFailures", "lastErrorAt"],
            "pve::partial": ["lastErrorAt", "lastErrorCategory", "lastSuccess"],
            "pbs::unchanged": [],
            "pbs::unseen": [],
            "pbs::removed": None,
            "pbs::added": None,
            "pve::recovered": ["lastErrorAt", "lastErrorCategory", "lastSuccess"],
        })
        self.assertEqual(rows["pve::partial"]["after"], {
            "lastSuccess": second, "lastErrorAt": second, "lastErrorCategory": "partial",
            "consecutiveFailures": 0,
        })
        self.assertEqual(rows["pbs::failing"]["after"]["lastSuccess"], first)
        self.assertEqual(rows["pbs::failing"]["after"]["lastErrorAt"], second)
        self.assertIsNone(rows["pve::recovered"]["after"]["lastErrorAt"])
        self.assertEqual(rows["pbs::unchanged"]["after"]["lastSuccess"], first)
        self.assertIsNone(rows["pbs::unseen"]["after"]["lastSuccess"])
        self.assertIsNone(rows["pbs::removed"]["after"])
        self.assertIsNone(rows["pbs::added"]["before"])
        self.assertEqual(rows["pve::progress"]["resultMovement"],
                         {"lastSuccess": "advanced", "lastErrorAt": "not_recorded"})
        self.assertEqual(rows["pve::partial"]["resultMovement"],
                         {"lastSuccess": "advanced", "lastErrorAt": "appeared"})
        self.assertEqual(rows["pbs::failing"]["resultMovement"],
                         {"lastSuccess": "unchanged", "lastErrorAt": "advanced"})
        self.assertEqual(rows["pve::recovered"]["resultMovement"]["lastErrorAt"], "disappeared")
        self.assertEqual(rows["pbs::unseen"]["resultMovement"]["lastSuccess"], "not_recorded")
        self.assertIsNone(rows["pbs::removed"]["resultMovement"])
        self.assertIsNone(rows["pbs::added"]["resultMovement"])

    def test_poll_result_movement_uses_instants_and_never_counts_unreadable_as_progress(self):
        first = "2026-10-03T11:59:00.123456789Z"
        cases = {
            "same": ("2026-10-03T12:59:00.123456789+01:00", "unchanged"),
            "later": ("2026-10-03T10:59:00.123456790-01:00", "advanced"),
            "older": ("2026-10-03T12:59:00.123456788+01:00", "backward"),
            "invalid": ("2026-11-31T11:59:00Z", "unreadable"),
            "wrong-type": (False, "unreadable"),
            "missing": (None, "disappeared"),
        }

        def rows(values):
            return [{"key": key, "pollStatus": {"lastSuccess": stamp}}
                    for key, stamp in values.items()]

        before = dict(snapshot(), instances=rows(dict.fromkeys(cases, first) | {"initial": None}))
        after = dict(snapshot(), updatedAt="2026-10-03T12:03:00Z",
                     instances=rows({key: stamp for key, (stamp, _) in cases.items()}
                                    | {"initial": first}))
        result = self.compare(before, after)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual({r["key"]: r["resultMovement"]["lastSuccess"]
                          for r in json.loads(result.stdout)["polls"]},
                         {key: movement for key, (_, movement) in cases.items()}
                         | {"initial": "appeared"})

    def test_newly_seen_result_is_placed_against_capture_starts(self):
        start = "2026-10-03T12:00:00.123456789Z"
        old = "2026-10-03T11:58:00Z"
        cases = {
            "old-success": (old, "2026-10-03T11:59:00Z", "advanced", "at_or_before_first_start"),
            "old-error": (None, "2026-10-03T13:00:00.123456789+01:00", "appeared", "at_or_before_first_start"),
            "new-success": (old, "2026-10-03T13:00:00.123456790+01:00", "advanced", "between_starts"),
            "during-second-read": (None, "2026-10-03T12:03:00.000000001Z", "appeared", "after_second_start"),
            "unchanged": (old, old, "unchanged", None),
        }

        def rows(index):
            return [{"key": key, "pollStatus": ({"lastError": {"at": values[index]}}
                     if key == "old-error" else {"lastSuccess": values[index]})}
                    for key, values in cases.items()]

        result = self.compare(dict(snapshot(), updatedAt=start, instances=rows(0)),
                              dict(snapshot(), updatedAt="2026-10-03T12:03:00Z", instances=rows(1)))
        self.assertEqual(result.returncode, 0, result.stderr)
        for row in json.loads(result.stdout)["polls"]:
            key = row["key"]
            field = "lastErrorAt" if key == "old-error" else "lastSuccess"
            with self.subTest(key=key):
                self.assertEqual(row["resultMovement"][field], cases[key][2])
                self.assertEqual(row["resultTiming"][field], cases[key][3])

    def test_comparison_keeps_retry_context_separate_from_finished_polls(self):
        before = snapshot(False)
        before["queue"]["oldestOverdueSeconds"] = 0
        before["instances"][1]["breaker"]["retryAt"] = "2026-10-03T12:00:12.25Z"
        before["instances"][2]["breaker"]["retryAt"] = "2026-10-03T12:01:00Z"
        before["instances"][2]["deadLetter"]["reason"] = "private fault text"
        after = json.loads(json.dumps(before))
        after["updatedAt"] = "2026-10-03T12:01:30Z"
        after["queue"]["oldestOverdueSeconds"] = 90
        after["instances"][1]["breaker"]["retryAt"] = "2026-10-03T12:01:40Z"
        after["instances"][2]["deadLetter"]["nextRetry"] = "2026-10-03T12:02:00Z"
        after["instances"].reverse()

        result = self.compare(before, after)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("private fault text", result.stdout)
        value = json.loads(result.stdout)
        self.assertEqual(value["oldestQueuedOverdueSeconds"], {"earlier": 0, "later": 90})
        rows = {row["key"]: row for row in value["polls"]}
        self.assertTrue(all(row["changes"] == [] for row in rows.values()))
        self.assertEqual(rows["pve::failed"]["retry"], {
            "before": {
                "breaker": {"state": "open", "retryAt": "2026-10-03T12:01:00Z"},
                "deadLetter": {"present": True, "lastAttempt": None, "nextRetry": None},
            },
            "after": {
                "breaker": {"state": "open", "retryAt": "2026-10-03T12:01:00Z"},
                "deadLetter": {"present": True, "lastAttempt": None, "nextRetry": "2026-10-03T12:02:00Z"},
            },
            "terminalAttemptMovement": "not_recorded",
        })
        self.assertEqual(rows["pve::retrying"]["retry"]["after"], {
            "breaker": {"state": "half_open", "retryAt": "2026-10-03T12:01:40Z"},
            "deadLetter": {"present": False, "lastAttempt": None, "nextRetry": None},
        })
        self.assertEqual(rows["pve::healthy"]["retry"]["after"], {
            "breaker": {"state": "closed", "retryAt": None},
            "deadLetter": {"present": False, "lastAttempt": None, "nextRetry": None},
        })

    def test_breaker_transition_is_separate_from_retry_deadline_and_poll_completion(self):
        before = snapshot()
        for row in before["instances"][1:]:
            row["breaker"]["lastTransition"] = "2026-10-03T11:59:59Z"
        after = json.loads(json.dumps(before))
        after["updatedAt"] = "2026-10-03T12:03:00Z"
        after["instances"][1]["breaker"]["retryAt"] = "2026-10-03T12:03:15Z"
        after["instances"][2]["breaker"] = {
            "state": "half_open", "lastTransition": "2026-10-03T12:01:40Z",
            "retryAt": "2026-10-03T12:02:10Z",
        }
        result = self.compare(before, after, window_start="2026-10-03T12:01:00Z",
                              window_end="2026-10-03T12:02:00Z")
        self.assertEqual(result.returncode, 0, result.stderr)
        rows = {row["key"]: row for row in json.loads(result.stdout)["polls"]}
        self.assertEqual(rows["pve::healthy"]["breakerTransition"], {
            "earlier": None, "later": None, "movement": "not_recorded", "window": None,
        })
        self.assertEqual(rows["pve::retrying"]["breakerTransition"]["movement"], "unchanged")
        self.assertIsNone(rows["pve::retrying"]["breakerTransition"]["window"])
        self.assertEqual(rows["pve::failed"]["breakerTransition"], {
            "earlier": "2026-10-03T11:59:59Z", "later": "2026-10-03T12:01:40Z",
            "movement": "advanced", "window": "within_window",
        })
        for row in rows.values():
            self.assertEqual(row["resultMovement"]["lastSuccess"], "unchanged")
            self.assertIsNone(row["resultWindow"]["lastSuccess"])

    def test_comparison_distinguishes_retained_dead_letter_from_new_terminal_failure(self):
        old = "2026-10-03T11:59:50Z"
        fresh = "2026-10-03T12:00:12.001Z"
        cases = {
            "retained": (old, "2026-10-03T12:59:50.0+01:00", "unchanged"),
            "recorded_again": (old, fresh, "advanced"),
            "newly_visible": (None, old, "appeared"),
            "unreadable": (old, "unknown", "unreadable"),
            "removed": (old, None, None),
        }

        def rows(index):
            return [
                {"key": key, "pollStatus": {},
                 "deadLetter": {"present": not (key == "removed" and index == 1),
                                "lastAttempt": entry[index]}}
                for key, entry in cases.items()
            ]

        result = self.compare(dict(snapshot(), instances=rows(0)),
                              dict(snapshot(), updatedAt="2026-10-03T12:02:00Z", instances=rows(1)))
        self.assertEqual(result.returncode, 0, result.stderr)
        for row in json.loads(result.stdout)["polls"]:
            with self.subTest(key=row["key"]):
                self.assertEqual(row["retry"]["terminalAttemptMovement"], cases[row["key"]][2])
                self.assertEqual(row["resultMovement"], {"lastSuccess": "not_recorded",
                                                         "lastErrorAt": "not_recorded"})
                self.assertEqual(row["changes"], [])

    def test_comparison_refuses_ambiguous_or_incomplete_captures(self):
        good = snapshot()
        later = dict(good, updatedAt="2026-10-03T12:03:00Z")
        for bad, message in (
            (b"", "one saved scheduler snapshot"),
            (json.dumps(later).encode() * 2, "one saved scheduler snapshot"),
            (dict(later, instances=None), "one saved scheduler snapshot"),
            (dict(later, instances=[{"key": "", "pollStatus": {}}]), "one saved scheduler snapshot"),
            (dict(later, instances=[later["instances"][0]] * 2), "Duplicate connection key"),
            (good, "two different capture times"),
        ):
            with self.subTest(message=message):
                result = self.compare(good, bad)
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(result.stdout, "")
                self.assertIn(message, result.stderr)

    def test_comparison_preserves_two_empty_captures_as_no_rows(self):
        empty = dict(snapshot(False), instances=[])
        later = dict(empty, updatedAt="2026-10-03T12:03:00Z",
                     queue=dict(empty["queue"], oldestOverdueSeconds=0))
        result = self.compare(empty, later)
        self.assertEqual(result.returncode, 0, result.stderr)
        value = json.loads(result.stdout)
        self.assertEqual(value["polls"], [])
        self.assertEqual(value["oldestQueuedOverdueSeconds"], {"earlier": None, "later": 0})

    def test_comparison_orders_capture_instants_not_timestamp_strings(self):
        cases = (
            ("2026-10-03T12:00:00Z", "2026-10-03T11:59:59Z", False),
            ("2026-10-03T12:00:00Z", "2026-10-03T13:00:00+01:00", False),
            ("2026-10-03T12:00:00Z", "2026-10-03T07:00:00-05:00", False),
            ("2026-10-03T12:00:00.123456789Z", "2026-10-03T12:00:00.123456788Z", False),
            ("2026-10-03T12:00:00.100Z", "2026-10-03T12:00:00.1Z", False),
            ("2026-10-03T12:00:00.123456788Z", "2026-10-03T12:00:00.123456789Z", True),
            ("2026-10-03T12:00:00Z", "2026-10-03T12:00:00.1Z", True),
            ("2026-10-03T12:00:00+02:00", "2026-10-03T09:00:01-01:00", True),
            ("2026-10-03T12:00:00Z", "2026-10-03T12:30:01+00:30", True),
            ("2026-10-03T12:00:00Z", "2026-11-31T12:00:00Z", False),
            ("2026-10-03T12:00:00Z", "not-a-date", False),
        )
        for first, second, forward in cases:
            with self.subTest(first=first, second=second):
                result = self.compare(dict(snapshot(), updatedAt=first),
                                      dict(snapshot(), updatedAt=second))
                if forward:
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertEqual(json.loads(result.stdout)["later"]["updatedAt"], second)
                else:
                    self.assertNotEqual(result.returncode, 0)
                    self.assertEqual(result.stdout, "")

    def test_response_example_is_valid_json_with_the_current_field_names(self):
        example = json.loads(re.findall(r"```json\n(.*?)```", DOC.read_text(), re.DOTALL)[0])
        self.assertEqual(set(example), set(snapshot()))
        self.assertIsInstance(example["enabled"], bool)
        self.assertEqual(example["queue"]["oldestOverdueSeconds"], 90)
        self.assertIn("lastSuccess", example["instances"][0]["pollStatus"])

    def test_rollout_restores_precedence_and_does_not_rewrite_shared_temp_settings(self):
        text = ROLLOUT.read_text()
        self.assertNotIn("sudo mv", text)
        self.assertNotIn("watch -n", text)
        self.assertNotIn('X-API-Token: $TOKEN', text)
        self.assertIn("environment value overrides `system.json`", text)
        self.assertIn("ADAPTIVE_POLLING_ENABLED=false", text)
        self.assertIn("merely removing `true`", text)
        self.assertIn("interrupts monitoring and notifications", text)
        adaptive = (ROOT / "docs/monitoring/ADAPTIVE_POLLING.md").read_text()
        self.assertIn("not a monitoring-health verdict", adaptive)

    def test_adaptive_polling_guide_matches_metrics_env_and_local_freshness_runtime(self):
        adaptive = " ".join((ROOT / "docs/monitoring/ADAPTIVE_POLLING.md").read_text().split())
        rollout = " ".join(ROLLOUT.read_text().split())
        work_progress = (ROOT / "internal/monitoring/poll_work_progress.go").read_text()
        task_workers = (ROOT / "internal/monitoring/poll_task_workers.go").read_text()

        self.assertIn('"pulse_scheduler_poll_planning_age_seconds"', work_progress)
        self.assertIn(
            "planningAge := max(phaseAge[pollWorkPlanning], phaseAge[pollWorkAvailabilityPlanning])",
            work_progress,
        )
        self.assertIn("defer progress.finish(work)", task_workers)
        self.assertIn("Recovered from panic in scheduled poll task", task_workers)

        for expected in (
            "`PULSE_METRICS_PORT`",
            "legacy `METRICS_PORT`",
            "`PULSE_METRICS_BIND_ADDRESS`",
            "`PULSE_METRICS_TOKEN`",
            "`pulse_monitor_poll_last_success_timestamp`",
            "`pulse_scheduler_queued_poll_overdue_seconds`",
            "`pulse_scheduler_poll_planning_age_seconds`",
            "`pulse_scheduler_claimed_poll_overdue_seconds`",
            "`pulse_scheduler_dead_letter_depth`",
            "active poll planning pass has not finished",
            "synchronous panic recovery logging after releasing its queue claim",
            "from its own local timestamp rather than the process-wide Prometheus series",
            "Stopped or replaced schedulers drop out of the live queue and dead-letter gauges",
            "unfinished planning pass remains visible in `pulse_scheduler_poll_planning_age_seconds` until it completes",
            "report zero for up to five minutes, then expire from the scrape",
            "without moving the latest completion timestamp or staleness age backwards",
            "prefer `pulse_monitor_poll_staleness_seconds` on current builds",
            "without comparing clocks with Prometheus",
            "only when both hosts' clocks agree closely enough for your threshold",
        ):
            self.assertIn(expected, adaptive)
        self.assertNotIn("to check age on either type of exporter", adaptive)

        for expected in (
            "`pulse_scheduler_poll_planning_age_seconds`",
            "`pulse_scheduler_claimed_poll_overdue_seconds`",
            "panic recovery logging",
            "Under `POLL_TASK_WORKERS`, removing a target releases a claim still waiting for a worker slot without starting provider setup so other due targets are not held behind it, while an already-admitted poll still finishes before releasing its claim.",
            "on current builds `pulse_monitor_poll_staleness_seconds` keeps rising during a stall",
            "older exporter that updates it only when a result is recorded can leave the gauge flat at zero",
        ):
            self.assertIn(expected, rollout)
        self.assertNotIn("A quiet error counter or a flat staleness gauge can also mean no poll finished.", rollout)

        task_queue = (ROOT / "internal/monitoring/task_queue.go").read_text()
        self.assertIn("func (l *pollTaskWorkerLimiter) acquireClaim(", task_workers)
        self.assertIn("func (q *TaskQueue) watchClaimRetirement(", task_queue)
        self.assertIn("func (q *TaskQueue) canStartClaim(", task_queue)
        for expected in (
            "When a target is removed while its claim is still waiting for a process-wide slot (`POLL_TASK_WORKERS`), the dispatcher releases the retired claim without starting provider setup or changing the worker cap and moves on to another due target",
            "keeping any explicit replacement's own due time and leaving already-admitted `running` polls to finish under normal in-flight fences",
            "Under `POLL_TASK_WORKERS`, a confirmed target removal releases a claim still waiting in `waiting_for_slot` without starting provider setup so another due target can take its turn.",
            "When an already-admitted `running` poll returns after its monitor context or queue claim was retired, the worker releases the slot without starting another provider cadence lookup for a successor, while still preserving any explicit replacement's deadline.",
        ):
            self.assertIn(expected, adaptive)

        self.assertIn(
            "if ctx.Err() != nil || !m.taskQueue.canStartClaim(task)",
            task_workers,
        )
        self.assertIn(
            "When an already-admitted poll returns after its monitor context or claim was retired, the worker releases the slot without reading provider cadence to plan a successor, while keeping any explicit replacement schedule intact.",
            rollout,
        )

    def test_api_docs_document_full_scheduler_dead_letter_fields(self) -> None:
        monitor_src = (ROOT / "internal/monitoring/monitor.go").read_text()
        for field in (
            'Present      bool       `json:"present"`',
            'Reason       string     `json:"reason,omitempty"`',
            'FirstAttempt *time.Time `json:"firstAttempt,omitempty"`',
            'LastAttempt  *time.Time `json:"lastAttempt,omitempty"`',
            'RetryCount   int        `json:"retryCount,omitempty"`',
            'NextRetry    *time.Time `json:"nextRetry,omitempty"`',
        ):
            self.assertIn(field, monitor_src)

        api_doc = (ROOT / "docs/API.md").read_text()
        help_api_doc = (ROOT / "frontend-modern/public/docs/API.md").read_text()
        self.assertEqual(api_doc, help_api_doc)

        for expected in (
            "`present`, `reason`, `firstAttempt`, `lastAttempt`, `retryCount` and",
            "`nextRetry`",
            "Compare `lastAttempt` and",
            "`retryCount` across two snapshots so a retained parked entry is not mistaken",
            "for a new terminal failure.",
            "A partial read can clear that entry while still leaving",
            "`pollStatus.lastError` with category `partial`.",
        ):
            self.assertIn(expected, api_doc)

    def test_adaptive_polling_documents_claimed_poll_count_and_panic_recovery_visibility(
        self,
    ) -> None:
        work_progress = (
            ROOT / "internal/monitoring/poll_work_progress.go"
        ).read_text(encoding="utf-8")
        schedule_src = (
            ROOT / "internal/monitoring/monitor_polling_schedule.go"
        ).read_text(encoding="utf-8")
        adaptive = (
            ROOT / "docs/monitoring/ADAPTIVE_POLLING.md"
        ).read_text(encoding="utf-8")

        self.assertIn('"pulse_scheduler_claimed_poll_count"', work_progress)
        self.assertIn(
            'pollWorkBudgetNames = [pollWorkBudgetCount]string{"within", "overdue"}',
            work_progress,
        )

        poll_body = schedule_src.split(
            "func (m *Monitor) poll(ctx context.Context, wsHub *websocket.Hub) {", 1
        )[1].split("\nfunc ", 1)[0]
        slot_defer = poll_body.index("defer atomic.AddInt32(&m.activePollCount, -1)")
        cycle_defer = poll_body.index("defer cycles.finish(slot)")
        phase_defer = poll_body.index("defer progress.finishPhase(id)")
        recover_defer = poll_body.index('defer recoverFromPanic("poll")')
        self.assertLess(slot_defer, recover_defer)
        self.assertLess(cycle_defer, recover_defer)
        self.assertLess(phase_defer, recover_defer)

        for expected in (
            "| `pulse_scheduler_claimed_poll_count` | Gauge | Number of claimed polls held in each `stage` (`waiting_for_slot`, `running`) split by `budget` (`within`, `overdue`) to separate a few late polls from exhausted worker slots. |",
            "`pulse_scheduler_claimed_poll_overdue_seconds` and `pulse_scheduler_claimed_poll_count` until it returns.",
            "Similarly, if an ordinary poll cycle panics, it retains its cycle slot and both progress markers until synchronous panic-recovery logging returns, so excess ticks skip once both ordinary slots are occupied and the watchdog's dual-cycle stall check still applies.",
        ):
            self.assertIn(expected, adaptive)

    def test_adaptive_polling_rollout_documents_stall_visibility_metrics(
        self,
    ) -> None:
        work_progress = (
            ROOT / "internal/monitoring/poll_work_progress.go"
        ).read_text(encoding="utf-8")
        metrics_src = (
            ROOT / "internal/monitoring/metrics.go"
        ).read_text(encoding="utf-8")
        truenas_poller_src = (
            ROOT / "internal/monitoring/truenas_poller.go"
        ).read_text(encoding="utf-8")
        vmware_poller_src = (
            ROOT / "internal/monitoring/vmware_poller.go"
        ).read_text(encoding="utf-8")
        rollout = " ".join(ROLLOUT.read_text(encoding="utf-8").split())

        for symbol in (
            '"pulse_scheduler_poll_phase_age_seconds"',
            '"pulse_scheduler_poll_phase_active"',
            '"pulse_scheduler_claimed_poll_count"',
        ):
            self.assertIn(symbol, work_progress)
        for symbol in (
            'Name:      "poll_errors_total"',
            'Name:      "poll_inflight"',
        ):
            self.assertIn(symbol, metrics_src)
        self.assertIn('pm.IncInFlight("truenas")', truenas_poller_src)
        self.assertIn('defer pm.DecInFlight("truenas")', truenas_poller_src)
        self.assertIn('pm.IncInFlight("vmware")', vmware_poller_src)
        self.assertIn('defer pm.DecInFlight("vmware")', vmware_poller_src)

        for expected in (
            "`pulse_scheduler_poll_phase_age_seconds` and `pulse_scheduler_poll_phase_active` (`planning`, `post_plan`, `availability_planning`)",
            "`pulse_scheduler_claimed_poll_count` (`stage`, `budget`) to separate a single late poll from exhausted worker slots.",
            "`pulse_monitor_poll_inflight` (`instance_type`) also keeps `pbs` and `pmg` polls visible until scheduler accounting, freshness accounting, and PBS publication return",
            "counts non-empty executing `truenas` and `vmware` passes through inventory publication (including TrueNAS recovery ingestion and org-level cache rebuild, without subtracting canceled work until it returns) so a stalled platform refresh does not appear idle.",
            '`pulse_monitor_poll_errors_total`, `error_type="timeout"` covers both poll context deadlines and typed socket or DNS transport timeouts even when wrapped as connection or API errors, while `error_type="canceled"` stays reserved for explicit shutdown or replacement cancellations',
        ):
            self.assertIn(expected, rollout)

    def test_monitoring_docs_document_truenas_publish_before_success_metrics(
        self,
    ) -> None:
        truenas_poller_src = (
            ROOT / "internal/monitoring/truenas_poller.go"
        ).read_text(encoding="utf-8")
        self.assertIn(
            "published := p.rebuildCachedRecordsForOrg(orgID)",
            truenas_poller_src,
        )
        self.assertIn(
            "if published[read.result.InstanceName] == read.provider {",
            truenas_poller_src,
        )
        self.assertIn("pm.RecordResult(read.result)", truenas_poller_src)

        adaptive = " ".join(
            (ROOT / "docs/monitoring/ADAPTIVE_POLLING.md")
            .read_text(encoding="utf-8")
            .split()
        )
        rollout = " ".join(ROLLOUT.read_text(encoding="utf-8").split())
        sched_doc = " ".join(DOC.read_text(encoding="utf-8").split())
        api_doc = (ROOT / "docs/API.md").read_text(encoding="utf-8")
        help_api_doc = (ROOT / "frontend-modern/public/docs/API.md").read_text(
            encoding="utf-8"
        )
        self.assertEqual(api_doc, help_api_doc)
        api_norm = " ".join(api_doc.split())

        self.assertIn(
            "For TrueNAS, successful scheduled polls record into `pulse_monitor_poll_total`, `pulse_monitor_poll_duration_seconds`, `pulse_monitor_poll_last_success_timestamp`, and `pulse_monitor_poll_staleness_seconds` only after the matching provider's inventory batch reaches the org cache: while a sibling read, recovery ingestion, or cache rebuild is pending, or if the provider is replaced before publication, an unpublished read does not advance success counts or freshness, and an accepted read keeps its original read completion timestamp and duration.",
            adaptive,
        )
        self.assertIn(
            "TrueNAS successful scheduled reads also wait to update `pulse_monitor_poll_total`, `pulse_monitor_poll_last_success_timestamp`, and `pulse_monitor_poll_staleness_seconds` until the matching provider's inventory batch reaches the org cache (dropping reads whose provider was replaced before publication while keeping the original read timestamp and duration).",
            rollout,
        )
        expected_sched_and_api = (
            "For TrueNAS, successful scheduled reads update Prometheus poll success, duration, and freshness metrics only after the matching provider's inventory batch reaches the org cache (dropping reads whose provider was replaced before publication and keeping the original read timestamp and duration)."
        )
        self.assertIn(expected_sched_and_api, sched_doc)
        self.assertIn(expected_sched_and_api, api_norm)

    def test_monitoring_docs_document_vsphere_poll_result_metrics(
        self,
    ) -> None:
        metrics_src = (
            ROOT / "internal/monitoring/metrics.go"
        ).read_text(encoding="utf-8")
        vmware_poller_src = (
            ROOT / "internal/monitoring/vmware_poller.go"
        ).read_text(encoding="utf-8")
        self.assertIn('Name:      "vmware_poll_results_total"', metrics_src)
        self.assertIn(
            'for _, result := range []string{"published", "timeout", "error"}',
            metrics_src,
        )
        self.assertIn(
            'pm.vmwarePollResults.WithLabelValues(result).Inc()',
            vmware_poller_src,
        )
        self.assertIn(
            'getPollMetrics().vmwarePollResults.WithLabelValues("published").Inc()',
            vmware_poller_src,
        )

        adaptive = " ".join(
            (ROOT / "docs/monitoring/ADAPTIVE_POLLING.md")
            .read_text(encoding="utf-8")
            .split()
        )
        rollout = " ".join(ROLLOUT.read_text(encoding="utf-8").split())
        sched_doc = " ".join(DOC.read_text(encoding="utf-8").split())
        api_doc = (ROOT / "docs/API.md").read_text(encoding="utf-8")
        help_api_doc = (ROOT / "frontend-modern/public/docs/API.md").read_text(
            encoding="utf-8"
        )
        self.assertEqual(api_doc, help_api_doc)
        api_norm = " ".join(api_doc.split())

        self.assertIn(
            "| `pulse_monitor_vmware_poll_results_total` | Counter | Completed vSphere connection polls on this Pulse server by `result` (`published`, `timeout`, `error`), with no connection or workspace labels. |",
            adaptive,
        )
        self.assertIn(
            'For vSphere, pair `pulse_monitor_vmware_poll_results_total` (`result="published"`, `"timeout"`, or `"error"`, starting at zero without connection or workspace labels) with `pulse_monitor_poll_inflight{instance_type="vmware"}` on the same scrape target: `published` increments once Pulse accepts inventory into its cache (even when optional reads are missing), `timeout` covers poll-deadline and transport-timeout failures, `error` covers other recorded failures, manual connection tests and canceled or provider-replaced passes do not count, and per-vCenter freshness still requires checking that connection\'s status and readings separately.',
            adaptive,
        )
        self.assertIn(
            'For vSphere, pair `pulse_monitor_vmware_poll_results_total` (`result="published"`, `"timeout"`, or `"error"`, process-wide without connection or workspace labels) with `pulse_monitor_poll_inflight{instance_type="vmware"}`: `published` counts accepted cache publications even when optional reads are missing, `timeout` covers poll deadlines and transport timeouts, `error` covers other recorded failures, manual tests and canceled or replaced passes do not count, and per-vCenter freshness still requires checking each connection separately.',
            rollout,
        )
        expected_sched_and_api = (
            'For vSphere, `pulse_monitor_vmware_poll_results_total` (`result="published"`, `"timeout"`, or `"error"`, process-wide with no connection or workspace labels) pairs with `pulse_monitor_poll_inflight{instance_type="vmware"}`: `published` counts inventory accepted into the cache (even when optional reads are missing), `timeout` covers poll deadlines and transport timeouts, `error` covers other recorded failures, manual connection tests and canceled or provider-replaced passes do not count, and per-vCenter freshness must still be checked per connection.'
        )
        self.assertIn(expected_sched_and_api, sched_doc)
        self.assertIn(expected_sched_and_api, api_norm)

    def test_monitoring_docs_document_availability_roster_read_metrics(
        self,
    ) -> None:
        metrics_src = (
            ROOT / "internal/monitoring/metrics.go"
        ).read_text(encoding="utf-8")
        availability_poller_src = (
            ROOT / "internal/monitoring/availability_poller.go"
        ).read_text(encoding="utf-8")
        self.assertIn('Name:      "availability_roster_reads_total"', metrics_src)
        self.assertIn(
            'for _, result := range []string{"error", "empty", "targets"}',
            metrics_src,
        )
        self.assertIn(
            "func (pm *PollMetrics) recordAvailabilityRosterRead(targets int, err error)",
            metrics_src,
        )
        self.assertIn(
            "m.pollMetrics.recordAvailabilityRosterRead(len(targets), err)",
            availability_poller_src,
        )

        adaptive = " ".join(
            (ROOT / "docs/monitoring/ADAPTIVE_POLLING.md")
            .read_text(encoding="utf-8")
            .split()
        )
        rollout = " ".join(ROLLOUT.read_text(encoding="utf-8").split())
        sched_doc = " ".join(DOC.read_text(encoding="utf-8").split())
        api_doc = (ROOT / "docs/API.md").read_text(encoding="utf-8")
        help_api_doc = (ROOT / "frontend-modern/public/docs/API.md").read_text(
            encoding="utf-8"
        )
        self.assertEqual(api_doc, help_api_doc)
        api_norm = " ".join(api_doc.split())

        self.assertIn(
            "| `pulse_scheduler_availability_roster_reads_total` | Counter | Completed Availability planning roster reads on this Pulse server by `result` (`error`, `empty`, or `targets`), with no workspace or target labels. |",
            adaptive,
        )
        self.assertIn(
            'check `pulse_scheduler_availability_roster_reads_total` (`result="error"`, `"empty"`, or `"targets"`, process-wide across all workspaces without workspace or target identities) when local Availability readings stop and the phase gauge returns to zero: rising `error` counts mean Pulse could not read the saved Availability catalog during planning (check configuration storage rather than assuming no checks are configured), `empty` means the catalog was readable with no enabled local checks (including when all enabled checks run on agents), `targets` means at least one enabled local check was found, and a roster read does not prove a task was queued or a check ran.',
            adaptive,
        )
        self.assertIn(
            '`pulse_scheduler_availability_roster_reads_total` (`result="error"`, `"empty"`, or `"targets"`, process-wide without workspace or target labels) to distinguish a failed Availability catalog read from an empty local roster when local Availability readings stop while the phase gauge returns to zero (a read does not prove a task was queued or a check ran)',
            rollout,
        )
        expected_sched_and_api = (
            '`pulse_scheduler_availability_roster_reads_total` (`result="error"`, `"empty"`, or `"targets"`, process-wide with no workspace or target labels) when local Availability readings stop and the phase gauge returns to zero (rising `error` means Pulse could not read the saved Availability catalog during planning, `empty` means no enabled local checks including agent-only setups, `targets` means at least one enabled local check was found, and a read does not prove a task was queued or a check ran)'
        )
        self.assertIn(expected_sched_and_api, sched_doc)
        self.assertIn(expected_sched_and_api, api_norm)

    def test_api_help_documents_core_prometheus_staleness_queue_and_breaker_metrics(
        self,
    ) -> None:
        metrics_src = (
            ROOT / "internal/monitoring/metrics.go"
        ).read_text(encoding="utf-8")
        queue_metrics_src = (
            ROOT / "internal/monitoring/poll_queue_metrics.go"
        ).read_text(encoding="utf-8")

        self.assertIn('"pulse_monitor_poll_staleness_seconds"', metrics_src)
        self.assertIn('"pulse_monitor_node_poll_staleness_seconds"', metrics_src)
        self.assertIn('"poll_last_success_timestamp"', metrics_src)
        self.assertIn('"node_poll_last_success_timestamp"', metrics_src)
        self.assertIn(
            '"pulse_scheduler_queued_poll_overdue_seconds"', queue_metrics_src
        )
        self.assertIn('Name:      "queue_depth"', metrics_src)
        self.assertIn('Name:      "queue_due_soon"', metrics_src)
        self.assertIn('Name:      "dead_letter_depth"', metrics_src)
        self.assertIn('"pulse_scheduler_breaker_state"', metrics_src)
        self.assertIn(
            "0=closed, 1=half-open, 2=open, -1=unknown", metrics_src
        )
        self.assertIn('"pulse_scheduler_breaker_failure_count"', metrics_src)
        self.assertIn('"pulse_scheduler_breaker_retry_seconds"', metrics_src)
        self.assertIn('Name:      "poll_total"', metrics_src)
        self.assertIn('resultValue = "partial"', metrics_src)
        self.assertIn('Name:      "node_poll_total"', metrics_src)

        api_doc = (ROOT / "docs/API.md").read_text(encoding="utf-8")
        help_api_doc = (ROOT / "frontend-modern/public/docs/API.md").read_text(
            encoding="utf-8"
        )
        self.assertEqual(api_doc, help_api_doc)
        api_norm = " ".join(api_doc.split())

        for expected in (
            "`pulse_monitor_poll_staleness_seconds` (`instance_type`, `instance`)",
            "`pulse_monitor_node_poll_staleness_seconds` (`instance_type`, `instance`, `node`)",
            "`-1` when no success has been recorded yet",
            "`pulse_monitor_poll_last_success_timestamp`",
            "`pulse_monitor_node_poll_last_success_timestamp`",
            "`pulse_scheduler_queued_poll_overdue_seconds`",
            "`pulse_scheduler_queue_depth` (`instance_type`)",
            "`pulse_scheduler_queue_due_soon`",
            "`pulse_scheduler_dead_letter_depth` (`instance_type`, `instance`)",
            "`pulse_scheduler_breaker_state` (`instance_type`, `instance`, encoded as `0` closed, `1` half-open, `2` open, and `-1` unknown)",
            "`pulse_scheduler_breaker_failure_count`",
            "`pulse_scheduler_breaker_retry_seconds`",
            "`pulse_monitor_poll_total` (`instance_type`, `instance`, `result` = `success`, `partial`, or `error`)",
            "`pulse_monitor_node_poll_total` (`instance_type`, `instance`, `node`, `result` = `success` or `error`)",
        ):
            self.assertIn(expected, api_norm)

    def test_monitoring_docs_document_pbs_and_pmg_partial_poll_metrics(
        self,
    ) -> None:
        metrics_src = (
            ROOT / "internal/monitoring/metrics.go"
        ).read_text(encoding="utf-8")
        pbs_pmg_src = (
            ROOT / "internal/monitoring/monitor_pbs_pmg.go"
        ).read_text(encoding="utf-8")

        self.assertIn("case result.Partial:", metrics_src)
        self.assertIn('resultValue = "partial"', metrics_src)
        for name, kind in (("PBS", "PBS"), ("PMG", "PMG")):
            with self.subTest(poller=name):
                body = pbs_pmg_src.split(f"func (m *Monitor) poll{name}Instance(", 1)[1].split("\nfunc ", 1)[0]
                self.assertIn(
                    f"m.recordTaskOutcome(InstanceType{kind}, instanceName, pollErr, readErr)", body
                )
                self.assertIn("Partial:      pollErr == nil && readErr != nil,", body)

        adaptive = " ".join(
            (ROOT / "docs/monitoring/ADAPTIVE_POLLING.md")
            .read_text(encoding="utf-8")
            .split()
        )
        rollout = " ".join(ROLLOUT.read_text(encoding="utf-8").split())
        sched_doc = " ".join(DOC.read_text(encoding="utf-8").split())
        api_doc = (ROOT / "docs/API.md").read_text(encoding="utf-8")
        help_api_doc = (ROOT / "frontend-modern/public/docs/API.md").read_text(
            encoding="utf-8"
        )
        self.assertEqual(api_doc, help_api_doc)
        api_norm = " ".join(api_doc.split())

        self.assertIn(
            "| `pulse_monitor_poll_total` | Counter | Recorded poll outcomes, split by `result` (`success`, `error`, or `partial` for `pbs` and `pmg`). |",
            adaptive,
        )

        for guide in (api_norm, sched_doc, adaptive, rollout):
            for expected in (
                'Proxmox Mail Gateway (`instance_type="pmg"`)',
                'Proxmox Backup Server (`instance_type="pbs"`)',
                'result="partial"',
                "`pulse_monitor_poll_last_success_timestamp`",
                "`pulse_monitor_poll_staleness_seconds`",
                "`pulse_monitor_poll_errors_total`",
                "background backup snapshot scans",
                "treat an absent `partial` series",
            ):
                self.assertIn(expected, guide)

        for guide in (api_norm, adaptive, rollout):
            self.assertIn("a `lastError` with category `partial` alongside `lastSuccess`", guide)
        self.assertIn(
            "Scheduler Health records the outstanding `partial` read error alongside `lastSuccess`.", sched_doc
        )
        self.assertIn("A clean foreground poll clears the error.", sched_doc)
        self.assertIn("Older builds can record a partial PBS poll without a `lastError` here.", sched_doc)


if __name__ == "__main__":
    unittest.main()
