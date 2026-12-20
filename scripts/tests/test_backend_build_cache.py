#!/usr/bin/env python3
"""Build objects accelerate CI; they must never become a test verdict."""

from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time
import unittest

import yaml


ROOT = Path(__file__).resolve().parents[2]
WORKFLOW = ROOT / ".github/workflows/build-and-test.yml"
CACHE_ACTION = "55cc8345863c7cc4c66a329aec7e433d2d1c52a9"
CACHE_PREFIX = (
    "backend-race-objects-v1-${{ runner.os }}-${{ runner.arch }}-ubuntu24-"
    "${{ steps.go-setup.outputs.go-version }}-${{ hashFiles('go.mod', 'go.sum') }}-"
)
CACHE_PATH = "${{ steps.go-build-cache.outputs.path }}"
RESTORE = "Restore backend race build objects"
SAVE = "Save backend race build objects"
COMPILE = "Compile affected Go race-test binaries without executing them"


FIXTURE_WORKERS = max(1, min(4, os.cpu_count() or 2))


def fixture_go_environment():
    # Only these tiny, synchronous fixture programs omit the race runtime's
    # default one-second successful-exit sleep. Detection, failure exits and
    # the actual production worker/workflow commands stay unchanged.
    return {**os.environ, "GORACE": "atexit_sleep_ms=0"}


class BackendBuildCacheTest(unittest.TestCase):
    def setUp(self):
        self.workflow = yaml.safe_load(WORKFLOW.read_text())
        self.jobs = self.workflow["jobs"]

    def step(self, job, name):
        found = [step for step in self.jobs[job]["steps"] if step.get("name") == name]
        self.assertEqual(len(found), 1, (job, name))
        return found[0]

    def test_explicit_no_runtime_keeps_one_api_worker_without_changing_runtime_coverage(self):
        api = self.jobs["backend-api"]
        matrix = api["strategy"]["matrix"]
        self.assertEqual(api["if"], "${{ !cancelled() && needs.changes.result == 'success' }}")
        self.assertEqual(set(matrix), {"index", "mode", "exclude"})
        self.assertEqual(
            matrix["index"],
            "${{ fromJSON(needs.changes.outputs.component_only == 'true'"
            " && '[0]' || '[0, 1, 2, 3, 4]') }}",
        )
        self.assertEqual(
            matrix["mode"],
            "${{ fromJSON(needs.changes.outputs.code == 'false'"
            " && '[\"verdict-only\"]' || '[\"runtime\"]') }}",
        )
        # Expand the fixed axes above with GitHub's matrix exclusion rule.
        # The required verdict still consumes the worker's actual result
        # rather than accepting a skipped matrix.
        for code, component_only, expected in (
            ("false", "", [0]),
            ("true", "", [0, 1, 2, 3, 4]),  # Index 4 also carries rest-2 on full main PRs.
            ("true", "true", [0]),
            ("", "", [0, 1, 2, 3, 4]),  # An absent classifier output must not narrow coverage.
            ("unknown", "", [0, 1, 2, 3, 4]),  # Invalid output remains subject to admission.
        ):
            with self.subTest(code=code, component_only=component_only):
                mode = "verdict-only" if code == "false" else "runtime"
                indices = [0] if component_only == "true" else range(5)
                rows = [{"index": index, "mode": mode} for index in indices]
                selected = [
                    row["index"] for row in rows
                    if not any(all(row.get(key) == val for key, val in excluded.items())
                               for excluded in matrix["exclude"])
                ]
                self.assertEqual(selected, expected)
        self.assertEqual(self.jobs["backend"]["strategy"]["matrix"], {"shard": ["rest-0", "rest-1"]})
        verdict = self.jobs["backend-api-verdict"]
        self.assertEqual(verdict["name"], "Backend tests (api)")
        self.assertEqual(verdict["needs"], ["changes", "backend-api"])

    def test_same_source_is_preferred_before_same_graph_build_objects(self):
        for job in ("test-compile", "backend", "backend-api"):
            with self.subTest(job=job):
                setup = self.step(job, "Set up Go")
                self.assertEqual(setup["id"], "go-setup")
                self.assertEqual(setup["with"], {"go-version-file": "go.mod", "cache": True})
                restore = self.step(job, RESTORE)
                self.assertEqual(restore["uses"], f"actions/cache/restore@{CACHE_ACTION}")
                self.assertEqual(restore["id"], "race-cache")
                self.assertEqual(restore["with"], {
                    "path": CACHE_PATH,
                    "key": CACHE_PREFIX + "${{ github.sha }}",
                    "restore-keys": CACHE_PREFIX,
                })
                # No module tree, source, binary, credentials or alternate ref
                # is exported. The Go tool validates each restored build object.
                locate = self.step(job, "Locate backend Go build cache")
                self.assertEqual(locate["id"], "go-build-cache")
                self.assertEqual(locate["run"], 'echo "path=$(go env GOCACHE)" >> "$GITHUB_OUTPUT"')
                names = [step["name"] for step in self.jobs[job]["steps"]]
                self.assertLess(names.index("Set up Go"), names.index(locate["name"]))
                self.assertLess(names.index(locate["name"]), names.index(RESTORE))
                next_step = "Provide frontend test embed stub" if job == "test-compile" else "Provide frontend embed stub"
                self.assertLess(names.index(RESTORE), names.index(next_step))
                for step in (setup, locate, restore):
                    if job == "test-compile":
                        self.assertNotIn("if", step)
                    else:
                        self.assertEqual(step["if"], "needs.changes.outputs.code == 'true'")

    def test_only_successful_compiler_writes_before_dependent_tests_start(self):
        job = self.jobs["test-compile"]
        self.assertEqual(job["needs"], "changes")
        self.assertEqual(job["if"], "needs.changes.outputs.go_compile == 'true'")
        compile_step = self.step("test-compile", COMPILE)
        self.assertEqual(compile_step["run"], "bash scripts/compile-go-tests.sh")
        self.assertNotIn("if", compile_step)
        self.assertNotIn("continue-on-error", compile_step)
        save = self.step("test-compile", SAVE)
        self.assertEqual(save, {
            "name": SAVE,
            # GitHub's implicit success() must remain in effect. A failed or
            # cancelled compiler must never publish a newly prepared cache.
            "if": "steps.race-cache.outputs.cache-hit != 'true'",
            "continue-on-error": True,
            "uses": f"actions/cache/save@{CACHE_ACTION}",
            "with": {"path": CACHE_PATH, "key": "${{ steps.race-cache.outputs.cache-primary-key }}"},
        })
        self.assertEqual(job["steps"][-2:], [compile_step, save])
        for name in ("backend", "backend-api"):
            self.assertEqual(self.jobs[name]["needs"], ["changes", "test-compile"])
            self.assertFalse(any("actions/cache/save@" in step.get("uses", "")
                                 for step in self.jobs[name]["steps"]))

    def test_cache_failure_or_miss_cannot_skip_validation_or_grant_admission(self):
        for name in ("test-compile", "backend", "backend-api"):
            job = self.jobs[name]
            self.assertNotIn("continue-on-error", job)
            for step in job["steps"]:
                optional = step.get("name") in (RESTORE, SAVE)
                self.assertEqual(step.get("continue-on-error", False), optional, step["name"])
                if not optional:
                    self.assertNotIn("race-cache", str(step))
                    self.assertNotIn("cache-hit", str(step))
            # A cache success/failure is not an output of a validation job.
            self.assertNotIn("outputs", job)
        compiler = (ROOT / "scripts/compile-go-tests.sh").read_text()
        self.assertIn("go test -race -vet=off -count=1 -exec /bin/true -n=false ./...", compiler)
        self.assertEqual(self.workflow["permissions"], {"contents": "read"})

    def test_cache_path_command_uses_actual_tool_and_quotes_spaced_paths(self):
        for name in ("test-compile", "backend", "backend-api"):
            with self.subTest(job=name), tempfile.TemporaryDirectory() as temporary:
                root = Path(temporary)
                go = root / "go"
                go.write_text('#!/bin/sh\n[ "$*" = "env GOCACHE" ] || exit 91\nprintf "%s\\n" "$FIXTURE_CACHE"\n')
                go.chmod(0o700)
                output = root / "output with spaces"
                cache = root / "only build objects"
                result = subprocess.run(
                    ["bash", "-euo", "pipefail", "-c", self.step(name, "Locate backend Go build cache")["run"]],
                    env={**os.environ, "PATH": f"{root}:{os.environ['PATH']}",
                         "GITHUB_OUTPUT": str(output), "FIXTURE_CACHE": str(cache)},
                    capture_output=True, text=True, timeout=5,
                )
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(output.read_text(), f"path={cache}\n")

    def embed_step(self, job):
        name = "Provide frontend test embed stub" if job == "test-compile" else "Provide frontend embed stub"
        return self.step(job, name)

    def test_gate_and_consumers_produce_identical_embed_bytes(self):
        expected = (b"<!DOCTYPE html>\n<html>\n<head><title>Test Asset</title></head>\n"
                    b"<body><h1>Pulse Test Asset</h1></body>\n</html>\n")
        for job in ("test-compile", "backend", "backend-api"):
            with self.subTest(job=job), tempfile.TemporaryDirectory(prefix="embed cache ") as temporary:
                root = Path(temporary)
                (root / "scripts").mkdir()
                shutil.copyfile(ROOT / "scripts/ensure_test_assets.sh", root / "scripts/ensure_test_assets.sh")
                step = self.embed_step(job)
                self.assertEqual(step["run"], "bash scripts/ensure_test_assets.sh")
                result = subprocess.run(["bash", "-euo", "pipefail", "-c", step["run"]],
                                        cwd=root, capture_output=True, text=True, timeout=5)
                self.assertEqual(result.returncode, 0, result.stderr)
                files = {str(path.relative_to(root)): path.read_bytes()
                         for path in (root / "internal").rglob("*") if path.is_file()}
                self.assertEqual(files, {"internal/api/frontend-modern/dist/index.html": expected})

    def test_every_cache_participant_preserves_an_existing_real_embed(self):
        for job in ("test-compile", "backend", "backend-api"):
            with self.subTest(job=job), tempfile.TemporaryDirectory(prefix="real embed ") as temporary:
                root = Path(temporary)
                (root / "scripts").mkdir()
                shutil.copyfile(ROOT / "scripts/ensure_test_assets.sh", root / "scripts/ensure_test_assets.sh")
                dist = root / "internal/api/frontend-modern/dist"
                (dist / "assets").mkdir(parents=True)
                expected = {"index.html": b"<!DOCTYPE html><script src='/assets/current.js'></script>\n",
                            "assets/current.js": b"console.log('existing checked production embed');\n"}
                for name, content in expected.items():
                    (dist / name).write_bytes(content)
                for _ in range(2):
                    result = subprocess.run(["bash", "-euo", "pipefail", "-c", self.embed_step(job)["run"]],
                                            cwd=root, capture_output=True, text=True, timeout=5)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertEqual({str(path.relative_to(dist)): path.read_bytes()
                                      for path in dist.rglob("*") if path.is_file()}, expected)

    @unittest.skipUnless(shutil.which("go"), "native cache fixture requires Go (provided by script-smoke CI)")
    def test_real_ordinary_worker_reexecutes_tests_after_an_external_fixture_changes(self):
        # Go cannot observe files read by shell children for result-cache
        # invalidation. Exercise the actual worker, not a second flag recipe.
        # Compilation may stay warm; a previous passing verdict must not hide
        # the changed fixture. No Pulse runtime/database test is executed here.
        driver = """
import importlib.util, json, sys
from pathlib import Path
spec = importlib.util.spec_from_file_location('rest_worker', sys.argv[1])
worker = importlib.util.module_from_spec(spec)
spec.loader.exec_module(worker)
worker.ROOT = Path(sys.argv[2])
result = worker.run_task(('example.com/ordinarycache',
                        ['bash', '-euo', 'pipefail', '-c', worker.ORDINARY_COMMAND]))
print(json.dumps(result))
raise SystemExit(result['exit'])
"""
        flag_cases = ("-mod=readonly", "-mod=readonly -count=0 -p=8")

        def run_flag_case(flags):
            with tempfile.TemporaryDirectory(prefix="ordinary Go cache ") as temporary:
                root = Path(temporary)
                marker = root / "external fixture"
                (root / "go.mod").write_text("module example.com/ordinarycache\n\ngo 1.23\n")
                (root / "fixture_test.go").write_text(
                    'package ordinarycache\nimport ("os/exec"; "testing")\n'
                    'func TestExternalFixture(t *testing.T) {\n'
                    ' b, err := exec.Command("/bin/cat", ' + json.dumps(str(marker)) + ').Output()\n'
                    ' if err != nil {t.Fatal(err)}\n'
                    ' if string(b) != "current fixture\\n" {t.Fatal("external fixture changed")}\n}\n'
                )
                environment = {**fixture_go_environment(), "GOWORK": "off", "GOPROXY": "off",
                               "GOSUMDB": "off", "GOTOOLCHAIN": "local",
                               "GOMAXPROCS": "2", "GOFLAGS": flags}

                def execute():
                    return subprocess.run(
                        [sys.executable, "-I", "-c", driver,
                         str(ROOT / "scripts/release_control/run_go_rest_shard.py"), str(root)],
                        cwd=root, env=environment, capture_output=True, text=True, timeout=120,
                    )

                marker.write_text("current fixture\n")
                first = execute()
                marker.write_text("changed fixture\n")
                changed = execute()
                return flags, first, changed

        with ThreadPoolExecutor(max_workers=min(FIXTURE_WORKERS, len(flag_cases))) as pool:
            results = list(pool.map(run_flag_case, flag_cases))

        for flags, first, changed in results:
            with self.subTest(inherited_flags=flags):
                self.assertEqual(first.returncode, 0, first.stdout + first.stderr)
                self.assertNotIn("(cached)", first.stdout)
                self.assertNotEqual(changed.returncode, 0, changed.stdout + changed.stderr)
                self.assertIn("external fixture changed", changed.stdout)
                self.assertNotIn("(cached)", changed.stdout)
                observation = json.loads(changed.stdout.splitlines()[-1])
                self.assertTrue(observation["started"])
                self.assertEqual(observation["exit"], changed.returncode)

    @unittest.skipUnless(shutil.which("go"), "native cache fixture requires Go (provided by script-smoke CI)")
    def test_real_api_workflow_reexecutes_tests_after_an_external_fixture_changes(self):
        # Execute the workflow's whole listing/selection/JSON-recorder recipe.
        # Its Go binary is unchanged when a shell child's private input changes;
        # neither a warm object cache nor an inherited -count=0 may hide it.
        # This fixture executes no Pulse runtime/database tests.
        steps = self.jobs["backend-api"]["steps"]
        script = next(step["run"] for step in steps
                      if step.get("name", "").startswith("Go unit tests (internal/api shard"))
        combinations = [
            (filter_kind, flags)
            for filter_kind in ("run", "skip")
            for flags in ("-mod=readonly", "-mod=readonly -count=0")
        ]

        def run_combination(combo):
            filter_kind, flags = combo
            with tempfile.TemporaryDirectory(prefix="API Go cache ") as temporary:
                root = Path(temporary)
                marker = root / "external fixture"
                package = root / "internal/api"
                package.mkdir(parents=True)
                (root / "go.mod").write_text("module example.invalid/apicache\n\ngo 1.23\n")
                required = "TestFixture" if filter_kind == "run" else "Test" + "LongExternalFixture" * 8
                controls = ["Test" + name for name in "ABCD"]
                # Five equally weighted new roots put the first root alone in
                # shard zero. A long root chooses the shorter -skip pattern.
                selected_pattern = "^(" + required + ")$"
                other_pattern = "^(" + "|".join(controls) + ")$"
                pattern_shorter = len(selected_pattern) < len(other_pattern)
                (package / "cache_test.go").write_text(
                    'package api\nimport ("os/exec"; "testing")\n'
                    'func ' + required + '(t *testing.T) {\n'
                    ' b, err := exec.Command("/bin/cat", ' + json.dumps(str(marker)) + ').Output()\n'
                    ' if err != nil { t.Fatal(err) }\n'
                    ' if string(b) != "current fixture\\n" { t.Fatal("external fixture changed") }\n}\n'
                    + ''.join('func ' + name + '(t *testing.T) {}\n' for name in controls))
                scripts = root / ".github/scripts"
                scripts.mkdir(parents=True)
                for name in ("select-internal-api-shard.sh", "internal-api-test-seconds.txt",
                             "record-internal-api-test-seconds.py"):
                    shutil.copyfile(ROOT / ".github/scripts" / name, scripts / name)
                receipts = root / "receipts"
                environment = {**fixture_go_environment(), "GOWORK": "off", "GOENV": "off",
                               "GOPROXY": "off", "GOSUMDB": "off", "GOTOOLCHAIN": "local",
                               "GOMAXPROCS": "2", "GOFLAGS": flags,
                               "API_SHARD_COUNT": "5", "API_SHARD_INDEX": "0",
                               "RUNNER_TEMP": str(receipts)}

                def execute():
                    return subprocess.run(["bash", "-euo", "pipefail", "-c", script],
                                          cwd=root, env=environment, capture_output=True,
                                          text=True, timeout=120)

                marker.write_text("current fixture\n")
                first = execute()
                selected_path = receipts / "internal-api-test-seconds/api-0.selected"
                selected_lines = selected_path.read_text().splitlines() if selected_path.exists() else None
                marker.write_text("changed fixture\n")
                changed = execute()
                index_path = receipts / "internal-api-test-seconds/api-0.txt.failures.json"
                index = json.loads(index_path.read_text()) if index_path.exists() else None
                return filter_kind, flags, required, pattern_shorter, first, selected_lines, changed, index

        with ThreadPoolExecutor(max_workers=min(FIXTURE_WORKERS, len(combinations))) as pool:
            results = list(pool.map(run_combination, combinations))

        for filter_kind, flags, required, pattern_shorter, first, selected_lines, changed, index in results:
            with self.subTest(filter_kind=filter_kind, inherited_flags=flags):
                self.assertEqual(pattern_shorter, filter_kind == "run")
                self.assertEqual(first.returncode, 0, first.stdout + first.stderr)
                self.assertNotIn("(cached)", first.stdout)
                self.assertEqual(selected_lines, [required])
                self.assertNotEqual(changed.returncode, 0, changed.stdout + changed.stderr)
                self.assertIn("external fixture changed", changed.stdout)
                self.assertNotIn("(cached)", changed.stdout)
                self.assertIsNotNone(index)
                self.assertEqual(index["failed_top_level_tests"]["names"], [required])
                self.assertEqual(index["missing_selected_tests"]["names"], [])
                self.assertEqual(index["completed_top_level_test_count"], 1)

    @unittest.skipUnless(shutil.which("go"), "native execution fixture requires Go (provided by script-smoke CI)")
    def test_real_ordinary_worker_reconciles_listed_roots_with_completed_execution(self):
        driver = '''
import importlib.util, json, sys
from pathlib import Path
spec = importlib.util.spec_from_file_location('ordinary_coverage', sys.argv[1])
worker = importlib.util.module_from_spec(spec); spec.loader.exec_module(worker)
worker.ROOT = Path(sys.argv[2])
result = worker.run_task(('example.invalid/ordinarycoverage' + sys.argv[4],
                        ['bash', '-euo', 'pipefail', '-c', worker.ORDINARY_COMMAND]), Path(sys.argv[3]))
print('OBSERVATION=' + json.dumps(result))
raise SystemExit(0 if result['exit'] == result.get('coverage_exit') == 0 else 1)
'''
        modes = ('pass', 'missing', 'partial', 'skip', 'fail', 'empty')
        with tempfile.TemporaryDirectory(prefix="ordinary root coverage ") as temporary:
            root = Path(temporary)
            (root / 'go.mod').write_text('module example.invalid/ordinarycoverage\n\ngo 1.24\n')
            (root / 'coverage_test.go').write_text('''package ordinarycoverage
import ("flag"; "os"; "testing")
func TestMain(m *testing.M) {
 flag.Parse()
 if flag.Lookup("test.list").Value.String() == "" {
  if os.Getenv("COVERAGE_MODE") == "missing" { os.Exit(0) }
  if os.Getenv("COVERAGE_MODE") == "partial" { flag.Set("test.run", "^TestFirst$") }
 }
 os.Exit(m.Run())
}
func TestFirst(t *testing.T) {}
func TestRequired(t *testing.T) {
 switch os.Getenv("COVERAGE_MODE") {
 case "skip": t.Skip("explicit fixture skip")
 case "fail": t.Fatal("original required failure")
 }
}
''')
            (root / 'empty').mkdir()
            (root / 'empty/empty.go').write_text('package empty\nconst Value = 1\n')

            def run_mode(mode):
                output = root / mode
                result = subprocess.run(
                    [sys.executable, '-I', '-c', driver, str(ROOT / 'scripts/release_control/run_go_rest_shard.py'),
                     str(root), str(output), '/empty' if mode == 'empty' else ''],
                    cwd=root, env={**fixture_go_environment(), 'COVERAGE_MODE': mode, 'GOTOOLCHAIN': 'local',
                                  'GOWORK': 'off', 'GOENV': 'off', 'GOPROXY': 'off', 'GOSUMDB': 'off',
                                  'GOMAXPROCS': '2', 'GOFLAGS': '-mod=readonly -json=true'},
                    capture_output=True, text=True, timeout=120)
                return mode, output, result

            with ThreadPoolExecutor(max_workers=min(FIXTURE_WORKERS, len(modes))) as pool:
                results = list(pool.map(run_mode, modes))

            for mode, output, result in results:
                with self.subTest(mode=mode):
                    self.assertEqual(result.returncode, 1 if mode in ('missing', 'partial', 'fail') else 0,
                                     result.stdout + result.stderr)
                    observation = json.loads(next(line.split('=', 1)[1] for line in result.stdout.splitlines()
                                                  if line.startswith('OBSERVATION=')))
                    self.assertTrue(observation['started'])
                    self.assertEqual(observation['exit'], 1 if mode == 'fail' else 0)
                    target = output / 'ordinary' / ('example.invalid/ordinarycoverage/empty'
                                                    if mode == 'empty' else 'example.invalid/ordinarycoverage')
                    if mode != 'empty':
                        self.assertEqual((target / 'listed.tests').read_text().splitlines(),
                                         ['TestFirst', 'TestRequired'])
                        index = json.loads((target / 'timings.txt.failures.json').read_text())
                        self.assertEqual(index['completed_top_level_test_count'],
                                         0 if mode == 'missing' else 1 if mode == 'partial' else 2)
                        if mode in ('missing', 'partial'):
                            self.assertIn('TestRequired', index['missing_selected_tests']['names'])
                        if mode == 'skip':
                            self.assertEqual(index['skipped_top_level_tests']['names'], ['TestRequired'])
                    else:
                        self.assertEqual(json.loads((target / 'empty-coverage.json').read_text())
                                         ['package_terminal_action'], 'skip')

    @unittest.skipUnless(shutil.which("go"), "native execution fixture requires Go (provided by script-smoke CI)")
    def test_real_ordinary_worker_cannot_inherit_a_partial_or_bypassed_test_verdict(self):
        # Exercise Go's actual flag precedence, including quoted and prefixed
        # forms. A mocked command or flag-string assertion cannot prove that
        # list-only output or a successful execution wrapper stopped working.
        driver = """
import importlib.util, json, os, sys
from pathlib import Path
spec = importlib.util.spec_from_file_location('ordinary_worker', sys.argv[1])
worker = importlib.util.module_from_spec(spec)
spec.loader.exec_module(worker)
worker.ROOT = Path(sys.argv[2])
flags = os.environ['GOFLAGS']
result = worker.run_task(('example.com/ordinaryexecution' + sys.argv[3],
                        ['bash', '-euo', 'pipefail', '-c', worker.ORDINARY_COMMAND]))
assert os.environ['GOFLAGS'] == flags
print(json.dumps(result))
raise SystemExit(result['exit'])
"""
        with tempfile.TemporaryDirectory(prefix="ordinary Go execution ") as temporary:
            root = Path(temporary)
            (root / "go.mod").write_text("module example.com/ordinaryexecution\n\ngo 1.23\n")
            (root / "execution_test.go").write_text('''package ordinaryexecution
import ("os"; "testing")
func record(t *testing.T) {
 f, err := os.OpenFile(os.Getenv("FIXTURE_EVENTS"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
 if err != nil { t.Fatal(err) }; defer f.Close()
 if _, err = f.WriteString(t.Name()+"\\n"); err != nil { t.Fatal(err) }
}
func TestRequiredFailure(t *testing.T) {
 record(t); if testing.Short() { t.Skip("short fixture") }
 t.Error("required execution witness")
}
func TestPassing(t *testing.T) { record(t) }
func TestTrailing(t *testing.T) { record(t) }
''')
            # Keep one deliberately passing fixture too: forcing all commands
            # to fail would not be a working backend executor.
            (root / "passing").mkdir()
            (root / "passing/passing_test.go").write_text(
                'package passing\nimport ("os"; "testing")\n'
                'func TestPassing(t *testing.T) {\n'
                ' if err := os.WriteFile(os.Getenv("FIXTURE_EVENTS"), []byte(t.Name()+"\\n"), 0600);'
                ' err != nil { t.Fatal(err) }\n}\n')
            cases = ("", "-run=^TestPassing$", "-skip=^TestRequiredFailure$", "-list=.",
                     "-short", "-failfast", "-exec=/bin/true", "'-run=^TestPassing$'",
                     "-test.run=^TestPassing$", "-fuzz=FuzzAbsent", "-c", "-n",
                     "-c=true -n=true -run=^TestPassing$ -list=. -exec=/bin/true")
            tasks = [(f"events-{index}", flags, "") for index, flags in enumerate(cases)]
            # Use the same real worker with an all-passing package, not an
            # alternate test command or a blanket failing adapter.
            tasks.append(("events-passing", cases[-1], "/passing"))

            def run_case(task):
                events_name, flags, subpkg = task
                events = root / events_name
                environment = {**fixture_go_environment(), "GOWORK": "off", "GOPROXY": "off",
                               "GOSUMDB": "off", "GOTOOLCHAIN": "local",
                               "GOMAXPROCS": "2", "FIXTURE_EVENTS": str(events),
                               "GOFLAGS": "-mod=readonly " + flags}
                result = subprocess.run(
                    [sys.executable, "-I", "-c", driver,
                     str(ROOT / "scripts/release_control/run_go_rest_shard.py"), str(root), subpkg],
                    cwd=root, env=environment, capture_output=True, text=True, timeout=120,
                )
                return flags, subpkg, events, result

            with ThreadPoolExecutor(max_workers=FIXTURE_WORKERS) as pool:
                results = list(pool.map(run_case, tasks))

            for flags, subpkg, events, result in results[:-1]:
                with self.subTest(inherited_flags=flags):
                    self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
                    self.assertIn("required execution witness", result.stdout)
                    self.assertNotIn("(cached)", result.stdout)
                    self.assertEqual(events.read_text().splitlines(),
                                     ["TestRequiredFailure", "TestPassing", "TestTrailing"])
                    observation = json.loads(result.stdout.splitlines()[-1])
                    self.assertTrue(observation["started"])
                    self.assertEqual(observation["exit"], result.returncode)

            _, _, passing_events, passing_result = results[-1]
            self.assertEqual(passing_result.returncode, 0, passing_result.stdout + passing_result.stderr)
            self.assertTrue(json.loads(passing_result.stdout.splitlines()[-1])["started"])
            self.assertNotIn("(cached)", passing_result.stdout)
            self.assertEqual(passing_events.read_text().splitlines(), ["TestPassing"])

    @unittest.skipUnless(shutil.which("go"), "native cache fixture requires Go (provided by script-smoke CI)")
    def test_ci_full_compile_preserves_warm_non_race_cache_when_trim_is_due(self):
        # A restored CI GOCACHE frequently carries a trim.txt older than 24h.
        # Backdating entries past Go's 5-day TrimLimit caused go test -race's
        # own cache.Trim() to wipe cached non-race fixture objects before the
        # subsequent go build steps ran.
        with tempfile.TemporaryDirectory(prefix="gocache-trim-") as temporary:
            temp = Path(temporary)
            root = temp / "repo"
            gocache = temp / "gocache"
            prewarmed = os.environ.get("PULSE_GO_STDLIB_GOCACHE", "").strip()
            hex_chars = frozenset("0123456789abcdef")
            if prewarmed and Path(prewarmed).is_dir() and any(
                len(entry.name) == 2
                and all(ch in hex_chars for ch in entry.name)
                and entry.is_dir()
                for entry in Path(prewarmed).iterdir()
            ):
                # Seed only pure Go standard-library objects into this isolated
                # GOCACHE copy so the fixture does not recompile stdlib from scratch.
                shutil.copytree(prewarmed, gocache)
            else:
                gocache.mkdir()
            (root / "scripts").mkdir(parents=True)
            for script in ("compile-go-tests.sh", "select-go-test-compile-packages.py"):
                shutil.copyfile(ROOT / "scripts" / script, root / "scripts" / script)
            (root / "go.mod").write_text("module example.com/trimfixture\n\ngo 1.24\n")
            for rel, body in (
                ("cmd/pulse-agent/main.go", 'package main\nfunc main() {}\n'),
                ("cmd/pulse-agent/main_test.go", 'package main\nimport "testing"\nfunc TestAgent(t *testing.T) {}\n'),
                ("cmd/pulse-agent-runner/main.go", 'package main\nfunc main() {}\n'),
                ("internal/monitoring/pmg_polling_reads_test.go", 'package monitoring\nimport "testing"\nfunc TestPMG(t *testing.T) {}\n'),
            ):
                target = root / rel
                target.parent.mkdir(parents=True, exist_ok=True)
                target.write_text(body)

            base_env = {
                **os.environ,
                "GOCACHE": str(gocache),
                "GOWORK": "off",
                "GOPROXY": "off",
                "GOSUMDB": "off",
                "GOTOOLCHAIN": "local",
                "GOMAXPROCS": "2",
            }
            base_env.pop("GOFLAGS", None)
            base_env.pop("GITHUB_ACTIONS", None)
            base_env.pop("PULSE_GO_COMPILE_PRUNE_CACHE", None)

            warm = subprocess.run(
                ["bash", str(root / "scripts/compile-go-tests.sh")],
                cwd=root,
                env=base_env,
                capture_output=True,
                text=True,
                timeout=120,
            )
            self.assertEqual(warm.returncode, 0, warm.stdout + warm.stderr)

            stale = gocache / "00" / "stale-entry-from-prior-commit-d"
            stale.parent.mkdir(parents=True, exist_ok=True)
            stale.write_bytes(b"stale-payload" * 64)
            # Simulate a cache restored from >24h ago so go test triggers cache.Trim().
            old_trim = int(time.time()) - 30 * 3600
            trim_txt = gocache / "trim.txt"
            trim_txt.write_text(f"{old_trim}\n")
            os.utime(trim_txt, (old_trim, old_trim))

            rerun = subprocess.run(
                ["bash", str(root / "scripts/compile-go-tests.sh")],
                cwd=root,
                env={**base_env, "GITHUB_ACTIONS": "true", "GOFLAGS": "-x"},
                capture_output=True,
                text=True,
                timeout=120,
            )
            self.assertEqual(rerun.returncode, 0, rerun.stdout + rerun.stderr)
            self.assertFalse(stale.exists(), "stale cache entry should be pruned")
            self.assertIn("Pruned ", rerun.stdout)
            self.assertNotIn("Pruned 0 stale Go build cache files", rerun.stdout)
            self.assertNotIn(
                "compile -o",
                rerun.stderr,
                "go test cache.Trim() wiped warm non-race objects before later precompile steps",
            )

    @unittest.skipUnless(shutil.which("go"), "native batch fixture requires Go (provided by script-smoke CI)")
    def test_real_batched_ordinary_compile_handles_collisions_empty_packages_and_fallback(self):
        # Exercise real Go's `go test -race -c -o <dir>/ <pkgs...>` batching
        # across colliding basenames (a/shared vs b/shared), a test-free empty
        # package, and a batch compile failure that falls back per package.
        driver = """
import importlib.util, json, os, sys, tempfile
from pathlib import Path
spec = importlib.util.spec_from_file_location('ordinary_worker', sys.argv[1])
worker = importlib.util.module_from_spec(spec)
spec.loader.exec_module(worker)
worker.ROOT = Path(sys.argv[2])
out = Path(sys.argv[3])
pkgs = json.loads(sys.argv[4])
batches = worker.partition_compile_batches(pkgs)
results = {}
with tempfile.TemporaryDirectory(prefix='real-batch-') as td:
    for idx, batch in enumerate(batches):
        compiled = worker.compile_ordinary_batch(batch, Path(td) / f'b-{idx}', os.environ)
        for pkg in batch:
            pre = compiled[pkg] if compiled is not None else worker._UNSET
            results[pkg] = worker.run_task(
                (pkg, ['bash', '-euo', 'pipefail', '-c', worker.ORDINARY_COMMAND]),
                out,
                precompiled=pre,
            )
print('BATCH_SUMMARY=' + json.dumps({'batches': batches, 'results': results}))
"""
        with tempfile.TemporaryDirectory(prefix="batched ordinary Go ") as temporary:
            root = Path(temporary)
            (root / "go.mod").write_text("module example.invalid/batchordinary\n\ngo 1.23\n")
            (root / "a/shared").mkdir(parents=True)
            (root / "a/shared/shared_test.go").write_text(
                'package shared\nimport "testing"\nfunc TestSharedA(t *testing.T) {}\n'
            )
            (root / "b/shared").mkdir(parents=True)
            (root / "b/shared/shared_test.go").write_text(
                'package shared\nimport "testing"\nfunc TestSharedB(t *testing.T) {}\n'
            )
            (root / "empty").mkdir()
            (root / "empty/empty.go").write_text("package empty\nconst V = 1\n")
            (root / "broken").mkdir()
            (root / "broken/broken_test.go").write_text(
                "package broken\nfunc Broken( { // intentional syntax error\n"
            )
            env = {
                **fixture_go_environment(),
                "GOTOOLCHAIN": "local",
                "GOWORK": "off",
                "GOENV": "off",
                "GOPROXY": "off",
                "GOSUMDB": "off",
                "GOMAXPROCS": "2",
                "GOFLAGS": "-mod=readonly",
            }
            healthy_pkgs = [
                "example.invalid/batchordinary/a/shared",
                "example.invalid/batchordinary/empty",
                "example.invalid/batchordinary/b/shared",
            ]
            out_ok = root / "out-ok"
            res_ok = subprocess.run(
                [sys.executable, "-I", "-c", driver,
                 str(ROOT / "scripts/release_control/run_go_rest_shard.py"),
                 str(root), str(out_ok), json.dumps(healthy_pkgs)],
                cwd=root, env=env, capture_output=True, text=True, timeout=120,
            )
            self.assertEqual(res_ok.returncode, 0, res_ok.stdout + res_ok.stderr)
            summary_ok = json.loads(next(
                line.split("=", 1)[1] for line in res_ok.stdout.splitlines()
                if line.startswith("BATCH_SUMMARY=")
            ))
            # a/shared and empty share batch 0; b/shared collides with a/shared so goes to batch 1.
            self.assertEqual(len(summary_ok["batches"]), 2)
            for pkg in healthy_pkgs:
                obs = summary_ok["results"][pkg]
                self.assertTrue(obs["started"], pkg)
                self.assertEqual(obs["exit"], 0, pkg)
                self.assertEqual(obs["coverage_exit"], 0, pkg)
            self.assertEqual(
                (out_ok / "ordinary/example.invalid/batchordinary/a/shared/listed.tests").read_text().splitlines(),
                ["TestSharedA"],
            )
            self.assertEqual(
                (out_ok / "ordinary/example.invalid/batchordinary/b/shared/listed.tests").read_text().splitlines(),
                ["TestSharedB"],
            )
            self.assertEqual(
                json.loads((out_ok / "ordinary/example.invalid/batchordinary/empty/empty-coverage.json").read_text())
                ["package_terminal_action"],
                "skip",
            )

            # Mixing a broken package into batch 0 forces fail-closed fallback:
            # broken fails with non-zero listing_exit while a/shared still passes.
            mixed_pkgs = [
                "example.invalid/batchordinary/a/shared",
                "example.invalid/batchordinary/broken",
            ]
            out_fail = root / "out-fail"
            res_fail = subprocess.run(
                [sys.executable, "-I", "-c", driver,
                 str(ROOT / "scripts/release_control/run_go_rest_shard.py"),
                 str(root), str(out_fail), json.dumps(mixed_pkgs)],
                cwd=root, env=env, capture_output=True, text=True, timeout=120,
            )
            self.assertEqual(res_fail.returncode, 0, res_fail.stdout + res_fail.stderr)
            summary_fail = json.loads(next(
                line.split("=", 1)[1] for line in res_fail.stdout.splitlines()
                if line.startswith("BATCH_SUMMARY=")
            ))
            self.assertEqual(len(summary_fail["batches"]), 1)
            self.assertTrue(summary_fail["results"][mixed_pkgs[0]]["started"])
            self.assertEqual(summary_fail["results"][mixed_pkgs[0]]["exit"], 0)
            self.assertFalse(summary_fail["results"][mixed_pkgs[1]]["started"])
            self.assertNotEqual(summary_fail["results"][mixed_pkgs[1]]["listing_exit"], 0)


if __name__ == "__main__":
    unittest.main()
