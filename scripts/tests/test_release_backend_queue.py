#!/usr/bin/env python3
"""Execute the release queue with controlled children, not a second scheduler."""

import csv
import json
import os
from pathlib import Path
import re
import shutil
import signal
import subprocess
import sys
import tempfile
import time
import unittest


ROOT = Path(__file__).resolve().parents[2]
MODULE = "github.com/rcourtman/pulse-go-rewrite/"
PACKAGES = [MODULE + name for name in (
    "scripts/installtests", "internal/monitoring", "pkg/new-package",
    "cmd/example", "tests/example", "internal/example")]

# All subprocess work is synthetic. The actual shell runner owns discovery,
# API partitioning, CPU leases, command flags, data paths and failure cleanup.
CHILD = r'''#!/usr/bin/env python3
import fcntl, json, os, re, signal, sys, time
from pathlib import Path

root = Path(os.environ["QUEUE_FIXTURE"])
args = sys.argv[1:]
names = ["TestPrefix%02d" % n for n in range(20)] + [
    "TestWebSocketOriginAllowsTrustedForwardedHostedOriginIPv6Loopback",
    "TestServerInfoEndpointMethodNotAllowed", "TestTail", "FuzzSeedCorpus", "ExampleOutput"]
if args[:1] == ["list"]:
    if "-f" in args:
        print("github.com/rcourtman/pulse-go-rewrite/internal/api")
    else:
        for name in json.loads((root / "packages.json").read_text()): print(name)
        sys.exit(int(os.environ.get("QUEUE_LIST_EXIT", "0")))
    sys.exit(0)
if args[:2] == ["test", "-c"]:
    target = Path(args[args.index("-o") + 1])
    target.write_bytes(Path(__file__).read_bytes()); target.chmod(0o755)
    sys.exit(0)
if args[:1] == ["build"]: sys.exit(0)
if args[:1] == ["-test.list"]:
    print("\n".join(names)); sys.exit(0)
if args[:1] == ["-test.run"]:
    assert args[2:] == ["-test.timeout", "45m"], args
    selected = [n for n in names if re.fullmatch(args[1], n)]
    assert selected
    name = "api:" + selected[0]
    delay = .6 if selected[0].startswith("TestPrefix") else .15
else:
    assert args[:7] == ["test", "-race", "-p", "1", "-timeout", "30m", args[-1]], args
    assert len(args) == 7 and os.environ["GOMAXPROCS"] == "1"
    selected = []
    name = args[-1]
    # The first ordinary package remains busy after a short API shard ends.
    delay = .7 if name.endswith("scripts/installtests") else .25
assert os.environ["CI"] == os.environ["GITHUB_ACTIONS"] == "true"
ignores_term = bool(os.environ.get("QUEUE_IGNORE_TERM")) and name.endswith("scripts/installtests")
if ignores_term:
    signal.signal(signal.SIGTERM, signal.SIG_IGN)
    delay = 10
def record(event):
    with (root / "children.jsonl").open("a") as f:
        fcntl.flock(f, fcntl.LOCK_EX)
        f.write(json.dumps(dict(event=event, name=name, pid=os.getpid(),
            pgid=os.getpgrp(),
            width=int(os.environ["GOMAXPROCS"]), selected=selected,
            data=os.environ["PULSE_DATA_DIR"], ignores_term=ignores_term,
            time=time.monotonic())) + "\n")
record("start")
if ignores_term:
    # Signal readiness only after installing SIG_IGN and journalling the
    # child's own start. The failure witness must not depend on weight order.
    (root / "resistant-ready").touch()
# A disposable VM may schedule the tiny fixture processes far apart. Use a
# causal barrier, not a .6-second timing race, to prove that a short API shard
# admits another package while both the prefix and first package remain live.
if os.environ["QUEUE_CPUS"] == "4":
    marker = root / "reused-slot"
    if not selected and not name.endswith("scripts/installtests"):
        marker.touch()
    elif name.startswith("api:TestPrefix") or name.endswith("scripts/installtests"):
        deadline = time.monotonic() + 10
        while not marker.exists():
            if time.monotonic() >= deadline:
                sys.exit(97)
            time.sleep(.01)
if os.environ.get("QUEUE_WAIT_FOR_RESISTANT") and name == os.environ.get("QUEUE_FAIL"):
    deadline = time.monotonic() + 10
    while not (root / "resistant-ready").exists():
        if time.monotonic() >= deadline:
            sys.exit(98)
        time.sleep(.01)
time.sleep(delay)
if os.environ.get("QUEUE_ORPHAN") and name.endswith("internal/monitoring"):
    ready = root / "orphan-ready"
    if os.fork() == 0:
        ignores_term = True
        signal.signal(signal.SIGTERM, signal.SIG_IGN)
        record("orphan-start"); ready.touch()
        time.sleep(10)
        record("orphan-finish"); os._exit(0)
    while not ready.exists(): time.sleep(.01)
record("finish")
if os.environ.get("QUEUE_FAIL") in (name, "api" if selected else "other"):
    sys.exit(19)
'''


@unittest.skipUnless(sys.platform == "linux", "release backend runner uses Linux Bash job control")
class ReleaseBackendQueueTest(unittest.TestCase):
    def run_queue(self, cpus=4, packages=None, package_weights=None, **extra):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            for name in ("scripts", ".github/scripts", "internal/api", "bin"):
                (root / name).mkdir(parents=True)
            for name in ("scripts/run-release-backend-tests.sh", "scripts/shard_go_tests.py",
                         ".github/scripts/select-go-package-shard.py",
                         ".github/scripts/go-package-test-seconds.txt"):
                shutil.copyfile(ROOT / name, root / name)
            if package_weights is not None:
                (root / ".github/scripts/go-package-test-seconds.txt").write_text(package_weights)
            assets = root / "scripts/ensure_test_assets.sh"
            assets.write_text("#!/bin/bash\nexit 0\n"); assets.chmod(0o755)
            for name, text in {
                "go": CHILD,
                "git": '#!/bin/bash\nprintf "%s\\n" "$QUEUE_FIXTURE"\n',
                "getconf": f"#!/bin/bash\necho {cpus}\n",
            }.items():
                path = root / "bin" / name
                path.write_text(text); path.chmod(0o755)
            (root / "packages.json").write_text(json.dumps(
                packages if packages is not None else PACKAGES + [MODULE + "internal/api"]))
            result = subprocess.run(
                ["bash", str(root / "scripts/run-release-backend-tests.sh"),
                 "--data-root", str(root / "data"), "--api-shards", str(min(3, cpus))],
                cwd=root, capture_output=True, text=True, timeout=20,
                env={**os.environ, "PATH": str(root / "bin") + ":" + os.environ["PATH"],
                     "QUEUE_FIXTURE": str(root), "QUEUE_CPUS": str(cpus),
                     "PULSE_BACKEND_TEST_SHARD_BOUNDARIES": "",
                     "PULSE_BACKEND_TEST_SHARD_WEIGHTS": "", **extra})
            events = root / "children.jsonl"
            events = [json.loads(line) for line in events.read_text().splitlines()] if events.exists() else []
            coverage = root / "data/release-backend-run/coverage"
            receipts = list(csv.DictReader((coverage / "execution.tsv").read_text().splitlines(), delimiter="\t")) if (coverage / "execution.tsv").exists() else []
            selected = (coverage / "non-api-packages.txt").read_text().splitlines() if (coverage / "non-api-packages.txt").exists() else []
            groups = {int(row["pid"]) for row in receipts if row["event"] == "start"}
            for event in events:
                if event["event"] in ("start", "orphan-start"):
                    self.assertIn(event["pgid"], groups, "child escaped its owned task process group")
                    try:
                        os.kill(event["pid"], 0)
                    except ProcessLookupError:
                        continue
                    try:
                        state = Path(f"/proc/{event['pid']}/stat").read_text().rsplit(")", 1)[1].split()[0]
                    except (FileNotFoundError, ProcessLookupError):
                        continue
                    # A just-killed orphan may await init's reap. Z is a dead,
                    # non-executing process, not a live child or command pass.
                    if state == "Z":
                        continue
                    self.fail(f"runner left child {event['pid']} {event['name']} in state {state}")
            return result, events, receipts, selected

    def test_complete_source_inventory_reuses_finished_api_width(self):
        for cpus in (1, 4, 8):
            with self.subTest(cpus=cpus):
                result, events, receipts, selected = self.run_queue(cpus)
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertEqual(set(selected), set(PACKAGES))
                starts = [e for e in events if e["event"] == "start"]
                ordinary = [e for e in starts if not e["name"].startswith("api:")]
                self.assertEqual(sorted(e["name"] for e in ordinary), sorted(PACKAGES))
                self.assertEqual(len({e["data"] for e in ordinary}), len(PACKAGES))
                roots = [n for e in starts for n in e["selected"]]
                self.assertEqual(len(roots), len(set(roots)))
                self.assertEqual(len(roots), 25)
                self.assertTrue({"FuzzSeedCorpus", "ExampleOutput"} <= set(roots))
                # Validate the parent's actual lease journal as well as the
                # controlled children's independently recorded live widths.
                used = peak = 0
                for row in receipts:
                    used += int(row["width"]) * (1 if row["event"] == "start" else -1)
                    peak = max(peak, used)
                    self.assertLessEqual(used, cpus)
                    self.assertGreaterEqual(used, 0)
                    if row["event"] == "finish": self.assertEqual(row["exit"], "0")
                self.assertEqual(used, 0)
                self.assertEqual(peak, cpus)
                used = 0
                for event in sorted(events, key=lambda e: e["time"]):
                    used += event["width"] * (1 if event["event"] == "start" else -1)
                    self.assertLessEqual(used, cpus)
                self.assertEqual(used, 0)
                if cpus == 4:
                    prefix_end = next(e["time"] for e in events if e["event"] == "finish" and e["name"].startswith("api:TestPrefix"))
                    # Old scheduling leaves just the first ordinary package
                    # running here; released API slots must admit the tail.
                    self.assertGreater(len([e for e in ordinary if e["time"] < prefix_end]), 1)
                self.assertIn("Race-enabled backend release tests passed", result.stdout)

    def test_failed_partial_or_duplicate_discovery_starts_no_test_child(self):
        for packages, env in [(PACKAGES, {"QUEUE_LIST_EXIT": "23"}),
                              (PACKAGES + [PACKAGES[0]], {}), ([], {})]:
            with self.subTest(packages=packages, env=env):
                result, events, _, _ = self.run_queue(packages=packages, **env)
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(events, [])
                self.assertNotIn("Race-enabled backend release tests passed", result.stdout)

    def test_failure_of_either_branch_fails_and_cleans_up(self):
        for branch in ("api", "other"):
            with self.subTest(branch=branch):
                result, _, receipts, _ = self.run_queue(QUEUE_FAIL=branch)
                self.assertEqual(result.returncode, 19, result.stdout + result.stderr)
                self.assertTrue(any(row["exit"] == "19" for row in receipts))
                self.assertNotIn("Race-enabled backend release tests passed", result.stdout)

    def test_failure_escalates_for_a_child_ignoring_term(self):
        # Exercise shipped hints plus both task orders. The monitored failure
        # waits for the resistant child's readiness instead of racing the
        # scheduler or relying on a particular historical estimate.
        for first in (None, "scripts/installtests", "internal/monitoring"):
            with self.subTest(first=first):
                weights = None if first is None else f"DEFAULT_WEIGHT 1\n{MODULE}{first} 100\n"
                result, events, _, _ = self.run_queue(
                    package_weights=weights, QUEUE_WAIT_FOR_RESISTANT="1",
                    QUEUE_FAIL=MODULE + "internal/monitoring", QUEUE_IGNORE_TERM="1")
                self.assertEqual(result.returncode, 19, result.stdout + result.stderr)
                resistant = [e for e in events if e["ignores_term"]]
                self.assertEqual([e["event"] for e in resistant], ["start"])
                failed = next(e for e in events if e["event"] == "finish"
                              and e["name"] == MODULE + "internal/monitoring")
                self.assertLess(resistant[0]["time"], failed["time"])
                self.assertNotIn("Race-enabled backend release tests passed", result.stdout)

    def test_wait_preserves_already_completed_child_status(self):
        source = (ROOT / "scripts/run-release-backend-tests.sh").read_text()
        helper = re.search(r"^wait_for_task\(\) \{\n.*?^\}", source, re.M | re.S)
        self.assertIsNotNone(helper)
        for child_exit in (0, 19, 127):
            with self.subTest(child_exit=child_exit):
                script = helper.group() + f'''
set -m
bash -c 'exit {child_exit}' &
pids=("$!")
# Establish that the child is no longer running before joining it. A saved
# failure, even exit127, must not be confused with wait -n's no-job result.
while kill -0 "${{pids[0]}}" 2>/dev/null; do sleep .01; done
status=0
wait_for_task || status=$?
test "$completed_pid" = "${{pids[0]}}" && test "$status" = {child_exit}
'''
                result = subprocess.run(["bash", "-c", script], capture_output=True,
                                        text=True, timeout=5)
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_cleanup_includes_descendants_of_the_failed_task(self):
        result, events, _, _ = self.run_queue(
            QUEUE_FAIL=MODULE + "internal/monitoring", QUEUE_ORPHAN="1")
        self.assertEqual(result.returncode, 19, result.stdout + result.stderr)
        self.assertEqual([e["event"] for e in events if e["event"].startswith("orphan")],
                         ["orphan-start"])

    def test_stop_tasks_waits_for_killed_descendants_and_ignores_zombies(self):
        source = (ROOT / "scripts/run-release-backend-tests.sh").read_text()
        wait_helper = re.search(r"^wait_for_task_groups\(\) \{\n.*?^\}", source, re.M | re.S)
        stop_helper = re.search(r"^stop_tasks\(\) \{\n.*?^\}", source, re.M | re.S)
        self.assertIsNotNone(wait_helper)
        self.assertIsNotNone(stop_helper)
        helpers = wait_helper.group() + "\n" + stop_helper.group() + "\n"
        try:
            proc_matches_namespace = (
                os.readlink("/proc/self") == str(os.getpid())
                and Path(f"/proc/{os.getpid()}/stat").is_file()
            )
        except OSError:
            proc_matches_namespace = False

        with self.subTest(case="term-ignoring-descendant-after-leader-exit"):
            with tempfile.TemporaryDirectory() as directory:
                info = Path(directory) / "descendant.json"
                script = helpers + f'''
set -euo pipefail
set -m
run_holder() {{
  python3 - {json.dumps(str(info))} <<'PY'
import json, os, signal, sys, time
from pathlib import Path
signal.signal(signal.SIGTERM, signal.SIG_IGN)
Path(sys.argv[1]).write_text(json.dumps({{"pid": os.getpid(), "pgid": os.getpgrp()}}))
time.sleep(10)
PY
}}
run_holder &
pids=("$!")
while [ ! -s {json.dumps(str(info))} ]; do sleep .01; done
stop_tasks
'''
                result = subprocess.run(["bash", "-c", script], capture_output=True,
                                        text=True, timeout=10)
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                recorded = json.loads(info.read_text())
                try:
                    state = Path(f"/proc/{recorded['pid']}/stat").read_text().rsplit(")", 1)[1].split()[0]
                except (FileNotFoundError, ProcessLookupError):
                    state = None
                self.assertIn(state, (None, "Z", "X", "x"))

        with self.subTest(case="live-process-group-is-killed-and-drained"):
            proc = subprocess.Popen(
                [sys.executable, "-c",
                 "import signal, time; signal.signal(signal.SIGTERM, signal.SIG_IGN); time.sleep(10)"],
                preexec_fn=os.setpgrp,
            )
            try:
                result = subprocess.run(
                    ["bash", "-c", helpers + f"wait_for_task_groups {proc.pid}\n"],
                    capture_output=True, text=True, timeout=10,
                )
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                if proc_matches_namespace:
                    try:
                        state = Path(f"/proc/{proc.pid}/stat").read_text().rsplit(")", 1)[1].split()[0]
                    except (FileNotFoundError, ProcessLookupError):
                        state = None
                    self.assertIn(state, (None, "Z", "X", "x"))
                self.assertEqual(proc.wait(timeout=5), -signal.SIGKILL)
            finally:
                try:
                    os.kill(-proc.pid, signal.SIGKILL)
                except OSError:
                    pass
                proc.wait(timeout=5)

        with self.subTest(case="zombie-only-group-returns-promptly"):
            if not proc_matches_namespace:
                self.skipTest("/proc does not reflect the current PID namespace")
            zombie = subprocess.Popen(
                [sys.executable, "-c", "import os; os._exit(0)"],
                preexec_fn=os.setpgrp,
            )
            try:
                deadline = time.monotonic() + 5.0
                state = None
                while time.monotonic() < deadline:
                    state = Path(f"/proc/{zombie.pid}/stat").read_text().rsplit(")", 1)[1].split()[0]
                    if state == "Z":
                        break
                    time.sleep(0.01)
                self.assertEqual(state, "Z")
                os.kill(-zombie.pid, 0)
                started = time.monotonic()
                result = subprocess.run(
                    ["bash", "-c", helpers + f"wait_for_task_groups {zombie.pid}\n"],
                    capture_output=True, text=True, timeout=10,
                )
                elapsed = time.monotonic() - started
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertLess(elapsed, 2.0, f"zombie-only group stalled wait_for_task_groups for {elapsed:.2f}s")
            finally:
                zombie.wait(timeout=5)


if __name__ == "__main__":
    unittest.main()
