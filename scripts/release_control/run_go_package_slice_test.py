"""Exercise the actual sliced Go runner, recorder and required-check verdict."""

from concurrent.futures import ThreadPoolExecutor
import copy
import contextlib
import importlib.util
import io
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import threading
import time
import unittest
from unittest.mock import patch

import yaml


ROOT = Path(__file__).resolve().parents[2]
RUNNER = ROOT / "scripts/release_control/run_go_package_slice.py"
SHARD = ROOT / "scripts/release_control/run_go_rest_shard.py"
WORKFLOW = ROOT / ".github/workflows/build-and-test.yml"
SUBPROCESS_WORKERS = min(4, max(2, os.cpu_count() or 2))
spec = importlib.util.spec_from_file_location("package_slices", RUNNER)
runner = importlib.util.module_from_spec(spec)
spec.loader.exec_module(runner)


def job(name):
    return re.search(rf"^  {name}:\n(.*?)(?=^  [\w-]+:\n|\Z)",
                     WORKFLOW.read_text(), re.M | re.S)[1]


def ordinary_fixture_orders(root):
    names = ([runner.MODULE + "internal/notifications", runner.MODULE + "pkg/metrics"] +
             [runner.MODULE + f"internal/{i}" for i in range(12)])
    selector = root / ".github/scripts/select-go-package-shard.py"
    weights = root / ".github/scripts/go-package-test-seconds.txt"
    orders = [subprocess.run(
        [sys.executable, str(selector), str(weights), "2", str(index)],
        input="\n".join(names) + "\n", capture_output=True, text=True, check=True,
    ).stdout.splitlines() for index in (0, 1)]
    return names, orders


class SliceTest(unittest.TestCase):
    def test_measured_boundary_balances_estimates_without_changing_source_coverage(self):
        with tempfile.TemporaryDirectory() as temporary:
            weights = Path(temporary) / 'weights'
            names = [f'TestZ{i}' for i in range(7)]
            for costs in ([1]*7, [100, 1, 1, 1, 1, 1, 1], [1, 1, 1, 100, 1, 1, 1],
                          [1, 1, 1, 1, 1, 1, 100], [3, 8, 2, 15, 4, 7, 11]):
                weights.write_text('DEFAULT_WEIGHT 1\nTestDeleted 99999\n' +
                                   '\n'.join(f'{n} {c}' for n, c in zip(names, costs)))
                with patch.dict(os.environ, {'DEFAULT_WEIGHT': '99999'}):
                    pieces = [runner.select(names, i, weights) for i in (0, 1)]
                self.assertTrue(all(pieces))
                self.assertEqual(pieces[0] + pieces[1], names)
                cut = len(pieces[0])
                self.assertEqual(max(sum(costs[:cut]), sum(costs[cut:])),
                                 min(max(sum(costs[:j]), sum(costs[j:]))
                                     for j in range(1, len(names))))
            # Weights can be stale or empty. They cannot define coverage or
            # a different default in one worker's environment.
            weights.write_text('# no measured source tests\nDEFAULT_WEIGHT 1\nTestDeleted 100\n')
            self.assertEqual([runner.select(names, i, weights) for i in (0, 1)],
                             [names[:4], names[4:]])

    def test_unavailable_invalid_or_noncontiguous_selection_cannot_admit_tests(self):
        with tempfile.TemporaryDirectory() as temporary:
            weights = Path(temporary) / 'weights'
            names = ['TestA', 'TestB', 'TestC']
            with self.assertRaises(subprocess.CalledProcessError):
                runner.select(names, 0, weights)
            for bad in ('TestA NaN', 'TestA 0', 'TestA -1', 'broken line extra'):
                weights.write_text(bad+'\n')
                with self.assertRaises(subprocess.CalledProcessError):
                    runner.select(names, 0, weights)
            for index, selected in ((0, ''), (0, 'TestB\n'), (1, 'TestA\n'),
                                    (0, 'TestA\nTestA\n'), (1, 'TestB\nTestForeign\n'),
                                    (0, '\n'.join(names)+'\n')):
                with patch.object(runner.subprocess, 'run', return_value=
                                  subprocess.CompletedProcess([], 0, selected, '')):
                    with self.assertRaises(ValueError):
                        runner.select(names, index, weights)

    def test_slices_are_contiguous_disjoint_exhaustive_and_keep_source_order(self):
        for count in (2, 3, 17, 10000):
            names = [f"TestZ{i}" for i in range(count)]
            pieces = [runner.select(names, i) for i in range(2)]
            self.assertTrue(all(pieces))
            self.assertEqual(pieces[0] + pieces[1], names)
            for selected in pieces:
                flag, pattern = runner.test_filter(names, selected)
                actual = [n for n in names if bool(re.fullmatch(pattern, n)) == (flag == "-run")]
                self.assertEqual(actual, selected)
        for names, index in (([], 0), (["TestOne"], 0), (["TestA", "TestB"], 2)):
            with self.assertRaises(ValueError):
                runner.select(names, index)

    def test_shorter_filter_never_combines_run_and_skip_and_bounds_actual_bytes(self):
        names = ["TestA", "Test" + "Long" * 20]
        self.assertEqual(runner.test_filter(names, [names[1]])[0], "-skip")
        self.assertEqual(runner.binary_test_filter(["-run", "^(TestA)$"]), ["-test.run", "^(TestA)$"])
        self.assertEqual(runner.binary_test_filter(["-skip", "^(TestA)$"]), ["-test.skip", "^(TestA)$"])
        with self.assertRaises(ValueError):
            runner.binary_test_filter(["-count", "1"])
        with self.assertRaises(ValueError):
            runner.test_filter(["Test" + "A" * 120000, "Test" + "B" * 120000],
                               ["Test" + "A" * 120000])

    def test_listing_rejects_empty_and_duplicate_names_but_ignores_go_summary(self):
        self.assertEqual(runner.source_tests("TestB\nFuzzA\nExampleZ\nok package 0.1s\n"),
                         ["TestB", "FuzzA", "ExampleZ"])
        for output in ("ok package 0.1s\n", "TestA\nTestA\n"):
            with self.assertRaises(ValueError):
                runner.source_tests(output)


class ExecutedRunnerTest(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)
        go = self.root / "go"
        shebang = f'#!{sys.executable} -S' if ' ' not in sys.executable else '#!/usr/bin/env python3'
        go.write_text(shebang + '\n' + f'SHEBANG = {shebang!r}\n' + '''import json, os, sys
args = sys.argv[1:]
if args[0] == 'list':
    with open(os.environ['CALLS'], 'a') as f: f.write(json.dumps(args)+'\\n')
    if '-f' in args:
        print(os.getcwd())
        sys.exit(0)
    print('\\n'.join('github.com/rcourtman/pulse-go-rewrite/'+n for n in
          ['internal/api','internal/monitoring','scripts/installtests',
           'internal/notifications','pkg/metrics']+
          ['internal/'+str(i) for i in range(12)]))
    sys.exit(int(os.environ.get('INVENTORY_EXIT','0')))
if args[0] == 'test' and '-c' in args:
    with open(os.environ['CALLS'], 'a') as f: f.write(json.dumps(args)+'\\n')
    if os.environ.get('ENV_CALLS'):
        with open(os.environ['ENV_CALLS'], 'a') as f:
            f.write(json.dumps(os.environ.get('GOFLAGS', ''))+'\\n')
    if os.environ.get('COMPILE_EXIT'):
        print('original compile failure', file=sys.stderr)
        sys.exit(int(os.environ['COMPILE_EXIT']))
    if os.environ.get('EMPTY_PACKAGE') == '1':
        sys.exit(0)
    out_idx = args.index('-o')
    out = args[out_idx + 1]
    targets = args[out_idx + 2:]
    is_dir_target = out.endswith(os.sep) or os.path.isdir(out)
    for pkg in targets:
        full_pkg = pkg if pkg.startswith('github.com/') else 'github.com/rcourtman/pulse-go-rewrite/' + pkg[2:]
        script_lines = [
            SHEBANG,
            'import json, os, signal, sys',
            f'pkg = {pkg!r}',
            f'full_pkg = {full_pkg!r}',
            'args = sys.argv[1:]',
            'with open(os.environ["CALLS"], "a") as f:',
            '    f.write(json.dumps(["testbin", pkg, *args]) + chr(10))',
            'if os.environ.get("RACE_ENV_CALLS"):',
            '    with open(os.environ["RACE_ENV_CALLS"], "a") as f:',
            '        f.write(json.dumps(os.environ.get("GORACE")) + chr(10))',
            'if "-test.list=." in args:',
            '    if os.environ.get("LISTING_EXIT"):',
            '        print("original listing failure", file=sys.stderr)',
            '        sys.exit(int(os.environ["LISTING_EXIT"]))',
            '    default_names = json.dumps(["TestZ", "TestA", "FuzzB", "ExampleC", "TestLast"])',
            '    names = json.loads(os.environ.get("SOURCE_NAMES", default_names))',
            '    print(chr(10).join(names))',
            '    sys.exit(0)',
            'if os.environ.get("ENV_CALLS"):',
            '    with open(os.environ["ENV_CALLS"], "a") as f:',
            '        f.write(json.dumps(os.environ.get("GOFLAGS", "")) + chr(10))',
            'if os.environ.get("ASSERT_SIGINT_NOT_IGNORED") == "1" and signal.getsignal(signal.SIGINT) == signal.SIG_IGN:',
            '    print("SIGINT was unexpectedly ignored", file=sys.stderr)',
            '    sys.exit(99)',
            'ordinary = "-test.run" not in args and "-test.skip" not in args',
            'events = os.environ.get("EVENTS")',
            'if events:',
            '    import atexit, fcntl, time',
            '    def event(kind):',
            '        with open(events, "a") as f:',
            '            fcntl.flock(f, fcntl.LOCK_EX)',
            '            f.write(json.dumps({"kind": kind, "pid": os.getpid(), "ordinary": ordinary,',
            '                                "goflags": os.environ.get("GOFLAGS", ""),',
            '                                "at": time.monotonic()}) + chr(10))',
            '    event("start"); atexit.register(event, "end")',
            '    time.sleep(0.4 if ordinary else 0.06)',
            'default_names = json.dumps(["TestZ", "TestA", "FuzzB", "ExampleC", "TestLast"])',
            'names = json.loads(os.environ.get("SOURCE_NAMES", default_names))',
            'if not ordinary:',
            '    import re',
            '    flag = "-test.run" if "-test.run" in args else "-test.skip"',
            '    pattern = args[args.index(flag) + 1]',
            '    names = [n for n in names if bool(re.fullmatch(pattern, n)) == (flag == "-test.run")]',
            'target_pkg = full_pkg',
            'mode = os.environ.get("MODE", "")',
            'if mode == "wrong-package": target_pkg = "example.invalid/other"',
            'if mode == "extra": names.append("TestUnexpected")',
            'if mode == "missing": names.pop()',
            'if mode == "duplicate": names.append(names[0])',
            'def emit(action, **kw): print(json.dumps({"Action": action, "Package": target_pkg, **kw}))',
            'emit("start")',
            'for name in names:',
            '    emit("run", Test=name)',
            '    if mode != "unfinished":',
            '        emit("skip" if mode == "skip" else ("fail" if mode == "failed-root" else "pass"),',
            '             Test=name, Elapsed=0.01)',
            'if mode != "truncated": emit("pass", Elapsed=0.02)',
            'sys.exit(int(os.environ.get("ORDINARY_EXIT" if ordinary else "TEST_EXIT", "0")))',
        ]
        dest = os.path.join(out, pkg.rsplit('/', 1)[-1] + '.test') if is_dir_target else out
        with open(dest, 'w') as f:
            f.write(chr(10).join(script_lines) + chr(10))
        os.chmod(dest, 0o700)
    sys.exit(0)
if args[:2] == ['tool', 'test2json']:
    with open(os.environ['CALLS'], 'a') as f: f.write(json.dumps(args)+'\\n')
    if len(args) != 5 or args[2:4] != ['-t', '-p']:
        print('test2json must run in stdin mode without a child command:', args, file=sys.stderr)
        sys.exit(2)
    sys.stdout.write(sys.stdin.read())
    sys.stdout.flush()
    sys.exit(int(os.environ.get('CONVERTER_EXIT', '0')))
with open(os.environ['CALLS'], 'a') as f: f.write(json.dumps(args)+'\\n')
print('unexpected go invocation:', args, file=sys.stderr)
sys.exit(2)
''')
        go.chmod(0o700)

    def execute(self, package="internal/monitoring", index=0, *, count=2, target=None, calls=None, **overrides):
        target = target or (self.root / "result")
        calls_path = calls or (self.root / "calls")
        env = {**os.environ, "PATH": str(self.root) + ":" + os.environ["PATH"],
               "CALLS": str(calls_path), **overrides}
        result = subprocess.run(
            ["python3", str(RUNNER), "--package", package, "--index", str(index), "--count", str(count),
             "--output", str(target)], env=env, capture_output=True, text=True, timeout=20)
        return result, target

    def test_three_way_monitoring_uses_its_measured_schedule_and_keeps_all_roots(self):
        def heavy_root(lines):
            return max((line.split() for line in lines
                        if line and not line.startswith(("#", "DEFAULT_WEIGHT"))),
                       key=lambda fields: float(fields[1]))[0]

        plans = []
        for package in runner.PACKAGES:
            weights = runner.WEIGHTS[package]
            lines = weights.read_text().splitlines()
            profile = "default"
            if package == "internal/monitoring":
                profile = "three-way-pr"
                lines = [line.removeprefix(runner.PR_WEIGHT_PREFIX) for line in lines
                         if line.startswith(runner.PR_WEIGHT_PREFIX)]
            names = [heavy_root(lines), *[f"TestNewUnmeasured{i}" for i in range(6)]]
            plans.append((package, weights, profile, names))

        jobs = [
            (pkg_idx, package, index, names)
            for pkg_idx, (package, _, _, names) in enumerate(plans)
            for index in range(3)
        ]

        def run_case(job):
            pkg_idx, package, index, names = job
            target = self.root / f"three-way-{pkg_idx}-{index}"
            calls = self.root / f"three-way-calls-{pkg_idx}-{index}"
            result, _ = self.execute(package, index, count=3, target=target, calls=calls,
                                     SOURCE_NAMES=json.dumps(names),
                                     DEFAULT_WEIGHT="99999")
            return pkg_idx, index, result, target

        with ThreadPoolExecutor(max_workers=SUBPROCESS_WORKERS) as pool:
            outcomes = list(pool.map(run_case, jobs))

        by_pkg = {pkg_idx: {} for pkg_idx in range(len(plans))}
        for pkg_idx, index, result, target in outcomes:
            by_pkg[pkg_idx][index] = (result, target)

        for pkg_idx, (package, weights, profile, names) in enumerate(plans):
            pieces = []
            for index in range(3):
                result, target = by_pkg[pkg_idx][index]
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                receipt = json.loads((target / "receipt.json").read_text())
                self.assertEqual(receipt["weights"], str(weights.relative_to(ROOT)))
                self.assertEqual(receipt["weight_profile"], profile)
                self.assertEqual((receipt["test_exit"], receipt["recorder_exit"]), (0, 0))
                pieces.append((target / "selected.tests").read_text().splitlines())
            self.assertEqual(pieces[0], names[:1])
            self.assertTrue(all(pieces))
            self.assertEqual([name for piece in pieces for name in piece], names)

    def test_two_way_monitoring_ignores_pr_weights_and_missing_pr_profile_cannot_pass(self):
        weights = self.root / "fixture-weights.txt"
        names = ["TestFirst", "TestSecond", "TestThird", "TestFourth"]
        weights.write_text("DEFAULT_WEIGHT 1\n# PR_WEIGHT DEFAULT_WEIGHT 1\n"
                           "# PR_WEIGHT TestFirst 100\n")
        package = "internal/monitoring"
        with patch.dict(runner.WEIGHTS, {package: weights}):
            self.assertEqual(runner.select_for_package(names, 0, package, 2),
                             (names[:2], "default"))
            self.assertEqual(runner.select_for_package(names, 0, package, 3),
                             (names[:1], "three-way-pr"))
            weights.write_text("DEFAULT_WEIGHT 1\n")
            with self.assertRaisesRegex(ValueError, "three-way monitoring weights have no default"):
                runner.select_for_package(names, 0, package, 3)

    def test_actual_command_runs_all_fixed_package_slices_through_recorder(self):
        jobs = [(pkg_idx, package, index)
                for pkg_idx, package in enumerate(runner.PACKAGES)
                for index in range(2)]

        def run_case(job):
            pkg_idx, package, index = job
            target = self.root / f"fixed-{pkg_idx}-{index}"
            calls = self.root / f"fixed-calls-{pkg_idx}-{index}"
            calls.write_text("")
            result, _ = self.execute(package, index, target=target, calls=calls)
            return package, index, result, target, calls

        with ThreadPoolExecutor(max_workers=SUBPROCESS_WORKERS) as pool:
            outcomes = list(pool.map(run_case, jobs))

        by_pkg = {package: {} for package in runner.PACKAGES}
        for package, index, result, target, calls in outcomes:
            by_pkg[package][index] = (result, target, calls)

        for package in runner.PACKAGES:
            selected = []
            for index in range(2):
                result, target, calls = by_pkg[package][index]
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                receipt = json.loads((target / "receipt.json").read_text())
                self.assertEqual((receipt['test_exit'], receipt['recorder_exit']), (0, 0))
                self.assertEqual(receipt['package'], runner.MODULE + package)
                selected += (target / "selected.tests").read_text().splitlines()
                recorded_calls = [json.loads(line) for line in calls.read_text().splitlines()]
                self.assertEqual(len(recorded_calls), 4)
                compile_call, list_call = recorded_calls[:2]
                self.assertEqual(compile_call[:5], ["test", "-race", "-json=false", "-c", "-ldflags=-w"])
                self.assertEqual(compile_call[5], "-o")
                binary = compile_call[6]
                self.assertEqual(compile_call[7], "./" + package)
                self.assertFalse(Path(binary).exists(), "temporary compiled test binary was not cleaned up")
                self.assertEqual(list_call, ["testbin", "./" + package, "-test.list=."])
                run_calls = [c for c in recorded_calls[2:] if c[0] == "testbin"]
                json_calls = [c for c in recorded_calls[2:] if c[:2] == ["tool", "test2json"]]
                self.assertEqual(len(run_calls), 1)
                self.assertEqual(run_calls[0][:5], [
                    "testbin", "./" + package, "-test.paniconexit0", "-test.v=test2json",
                    "-test.timeout=50m",
                ])
                self.assertEqual(sum(x in run_calls[0] for x in ("-test.run", "-test.skip")), 1)
                self.assertEqual(json_calls, [["tool", "test2json", "-t", "-p", runner.MODULE + package]])
            self.assertEqual(selected, ['TestZ', 'TestA', 'FuzzB', 'ExampleC', 'TestLast'])

    def test_complete_explicit_skips_stay_observed_not_missing_execution(self):
        result, target = self.execute(MODE="skip")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        sidecar = json.loads((target / "timings.txt.failures.json").read_text())
        self.assertEqual(sidecar['skipped_top_level_tests']['names'], ['FuzzB', 'TestA', 'TestZ'])

    def test_slice_compile_omits_dwarf_unless_goflags_sets_ldflags(self):
        for case_id, (goflags, expected_linker) in enumerate((
            ('-mod=readonly', ['-ldflags=-w']),
            ("-mod=readonly '-ldflags=-w=false -v'", []),
        )):
            with self.subTest(goflags=goflags):
                target = self.root / f"ldflags-{case_id}"
                calls = self.root / f"ldflags-calls-{case_id}"
                calls.write_text("")
                result, _ = self.execute(target=target, calls=calls, GOFLAGS=goflags)
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                recorded_calls = [json.loads(line) for line in calls.read_text().splitlines()]
                compile_call = recorded_calls[0]
                self.assertEqual(
                    compile_call[:compile_call.index("-o")],
                    ["test", "-race", "-json=false", "-c", *expected_linker],
                )

    def test_slices_own_execution_modes_but_preserve_compiler_and_module_flags(self):
        overrides = ['-run=', '-skip=', '-list=', '-exec=', '-fuzz=',
                     '-short=false', '-failfast=false', '-c=false', '-n=false',
                     '-bench=', '-shuffle=off']
        cases = [
            (case_id, package, index, inherited)
            for case_id, (package, index, inherited) in enumerate(
                (package, index, inherited)
                for package in runner.PACKAGES
                for index in (0, 1)
                for inherited in ('', '-p=2 -mod=readonly -json=true',
                                  "-tags='fixture tag' -run=TestOnly -skip=. -list=. "
                                  '-exec=/bin/true -fuzz=FuzzOnly -short -failfast '
                                  '-c -n -bench=. -shuffle=1 -count=0')
            )
        ]

        def run_case(case):
            case_id, package, index, inherited = case
            calls = self.root / f'mode-calls-{case_id}'
            environments = self.root / f'mode-envs-{case_id}'
            target = self.root / f'mode-result-{case_id}'
            calls.write_text('')
            environments.write_text('')
            result, _ = self.execute(package, index, target=target, calls=calls,
                                     GOFLAGS=inherited, ENV_CALLS=str(environments))
            return package, index, inherited, result, target, calls, environments

        with ThreadPoolExecutor(max_workers=SUBPROCESS_WORKERS) as pool:
            outcomes = list(pool.map(run_case, cases))

        for package, index, inherited, result, target, calls, environments in outcomes:
            with self.subTest(package=package, index=index, inherited=inherited):
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                actual = [json.loads(line) for line in calls.read_text().splitlines()]
                observed = [json.loads(line) for line in environments.read_text().splitlines()]
                expected = inherited + ' ' + ' '.join(overrides)
                self.assertEqual(observed, [expected, expected])
                self.assertEqual(actual[0][:6], ['test', '-race', '-json=false', '-c', '-ldflags=-w', '-o'])
                self.assertEqual(actual[0][7], './' + package)
                self.assertEqual(actual[1], ['testbin', './' + package, '-test.list=.'])
                run_calls = [c for c in actual[2:] if c[0] == 'testbin']
                json_calls = [c for c in actual[2:] if c[:2] == ['tool', 'test2json']]
                self.assertEqual(len(run_calls), 1)
                self.assertEqual(run_calls[0][:5], ['testbin', './' + package,
                                                    '-test.paniconexit0', '-test.v=test2json',
                                                    '-test.timeout=50m'])
                self.assertEqual(sum(flag in run_calls[0] for flag in ('-test.run', '-test.skip')), 1)
                self.assertEqual(json_calls, [['tool', 'test2json', '-t', '-p',
                                               runner.MODULE + package]])
                self.assertEqual(json.loads((target / 'receipt.json').read_text())
                                 ['test_exit'], 0)

    def test_actual_runner_uses_package_weights_not_their_names_as_an_allowlist(self):
        plans = []
        for package, weights in runner.WEIGHTS.items():
            heavy = max((line.split() for line in weights.read_text().splitlines()
                         if line and not line.startswith(('#', 'DEFAULT_WEIGHT'))),
                        key=lambda fields: float(fields[1]))[0]
            names = [heavy] + [f'TestNewUnmeasured{i}' for i in range(6)]
            plans.append((package, weights, names))

        jobs = [
            (pkg_idx, package, index, names)
            for pkg_idx, (package, _, names) in enumerate(plans)
            for index in (0, 1)
        ]

        def run_case(job):
            pkg_idx, package, index, names = job
            target = self.root / f'weights-{pkg_idx}-{index}'
            calls = self.root / f'weights-calls-{pkg_idx}-{index}'
            result, _ = self.execute(package, index, target=target, calls=calls,
                                     SOURCE_NAMES=json.dumps(names), DEFAULT_WEIGHT='99999')
            return pkg_idx, index, result, target

        with ThreadPoolExecutor(max_workers=SUBPROCESS_WORKERS) as pool:
            outcomes = list(pool.map(run_case, jobs))

        by_pkg = {pkg_idx: {} for pkg_idx in range(len(plans))}
        for pkg_idx, index, result, target in outcomes:
            by_pkg[pkg_idx][index] = (result, target)

        for pkg_idx, (package, weights, names) in enumerate(plans):
            pieces = []
            for index in (0, 1):
                result, target = by_pkg[pkg_idx][index]
                self.assertEqual(result.returncode, 0, result.stdout+result.stderr)
                pieces.append((target / 'selected.tests').read_text().splitlines())
                receipt = json.loads((target / 'receipt.json').read_text())
                self.assertEqual(receipt['listed_roots'], len(names))
                self.assertEqual(receipt['weights'], str(weights.relative_to(ROOT)))
            self.assertEqual(pieces, [names[:1], names[1:]])

    def test_actual_pipeline_cannot_hide_go_recorder_or_incomplete_coverage_failure(self):
        option_cases = list(enumerate((
            {"COMPILE_EXIT": "6"}, {"TEST_EXIT": "9"}, {"LISTING_EXIT": "7"},
            *({"MODE": mode} for mode in ('wrong-package', 'extra', 'missing',
                                          'duplicate', 'unfinished', 'failed-root', 'truncated')),
        )))

        def run_case(case):
            case_id, options = case
            target = self.root / f"fail-{case_id}"
            calls = self.root / f"fail-calls-{case_id}"
            result, _ = self.execute(target=target, calls=calls, **options)
            return options, result

        with ThreadPoolExecutor(max_workers=SUBPROCESS_WORKERS) as pool:
            outcomes = list(pool.map(run_case, option_cases))

        for options, result in outcomes:
            with self.subTest(options=options):
                self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
                if options.get("COMPILE_EXIT") == "6":
                    self.assertIn('original compile failure', result.stderr)
                if options.get("LISTING_EXIT") == "7":
                    self.assertIn('original listing failure', result.stderr)


class WorkflowTest(unittest.TestCase):
    def test_coverage_failure_is_fatal_without_replacing_the_observed_go_exit(self):
        spec = importlib.util.spec_from_file_location('ordinary_verdict', SHARD)
        shard = importlib.util.module_from_spec(spec); spec.loader.exec_module(shard)
        name = runner.MODULE + 'internal/ordinary'
        with tempfile.TemporaryDirectory() as temporary:
            output = Path(temporary)
            for coverage_exit in (0, 1, None):
                with self.subTest(coverage_exit=coverage_exit), \
                        patch.object(shard, 'ordinary_packages', return_value=[name]), \
                        patch.object(shard, 'tasks', return_value=[(name, ['unused'])]), \
                        patch.object(shard, 'run_task', return_value={
                            'package': name, 'started': True, 'exit': 0, 'coverage_exit': coverage_exit}), \
                        patch.object(sys, 'stdin', io.StringIO(name + '\n')), \
                        patch.object(sys, 'argv', [str(SHARD), '--index', '0', '--output', str(output),
                                                   '--ordinary-command', shard.ORDINARY_COMMAND]), \
                        contextlib.redirect_stdout(io.StringIO()):
                    self.assertEqual(shard.main(), 0 if coverage_exit == 0 else 1)
                    task = json.loads((output / 'ordinary-packages.json').read_text())['tasks'][0]
                    self.assertEqual(task['exit'], 0)
                    self.assertEqual(task['coverage_exit'], coverage_exit)

    def test_ordinary_zero_exit_cannot_hide_listed_roots_or_invalid_events(self):
        fixture = ExecutedRunnerTest()
        fixture.setUp()
        self.addCleanup(fixture.doCleanups)
        spec = importlib.util.spec_from_file_location('ordinary_coverage', SHARD)
        shard = importlib.util.module_from_spec(spec); spec.loader.exec_module(shard)
        command = ['bash', '-euo', 'pipefail', '-c', shard.ORDINARY_COMMAND]
        name = runner.MODULE + 'internal/ordinary'
        for mode in ('', 'skip', 'wrong-package', 'extra', 'missing', 'duplicate',
                     'unfinished', 'failed-root', 'truncated'):
            with self.subTest(mode=mode), patch.dict(os.environ, {
                    'PATH': str(fixture.root) + ':' + os.environ['PATH'],
                    'CALLS': str(fixture.root / 'calls'), 'MODE': mode,
                    'GOFLAGS': '-mod=readonly -json=true'}):
                result = shard.run_task((name, command), fixture.root / 'output' / (mode or 'pass'))
                self.assertTrue(result['started'])
                self.assertEqual(result['exit'], 0, 'retain the actual Go exit, not a coverage verdict')
                self.assertEqual(result['listing_exit'], 0)
                self.assertEqual(result['listed_roots'], 5)
                self.assertEqual(result['coverage_exit'], 0 if mode in ('', 'skip') else 1)
                sidecar = fixture.root / 'output' / (mode or 'pass') / 'ordinary' / name / 'timings.txt.failures.json'
                index = json.loads(sidecar.read_text())
                if mode == 'missing':
                    self.assertEqual(index['missing_selected_tests']['names'], ['TestLast'])
                if mode == 'skip':
                    self.assertEqual(index['skipped_top_level_tests']['observed_count'], 5)

    def test_ordinary_race_exit_delay_is_only_removed_from_test_discovery(self):
        fixture = ExecutedRunnerTest()
        fixture.setUp()
        self.addCleanup(fixture.doCleanups)
        spec = importlib.util.spec_from_file_location('ordinary_race_discovery', SHARD)
        shard = importlib.util.module_from_spec(spec); spec.loader.exec_module(shard)
        command = ['bash', '-euo', 'pipefail', '-c', shard.ORDINARY_COMMAND]
        name = runner.MODULE + 'internal/ordinary'
        calls = fixture.root / 'calls'
        race_options = fixture.root / 'race-options'
        for inherited, flags, linker in (
            (None, '-mod=readonly', ['-ldflags=-w']),
            ('halt_on_error=1 atexit_sleep_ms=500', "-mod=readonly '-ldflags=-w=false -v'", []),
        ):
            with self.subTest(inherited=inherited, flags=flags), patch.dict(os.environ, {
                    'PATH': str(fixture.root) + ':' + os.environ['PATH'],
                    'CALLS': str(calls), 'RACE_ENV_CALLS': str(race_options),
                    'GOFLAGS': flags}), contextlib.redirect_stdout(io.StringIO()):
                if inherited is None:
                    os.environ.pop('GORACE', None)
                else:
                    os.environ['GORACE'] = inherited
                calls.write_text('')
                race_options.write_text('')
                result = shard.run_task((name, command), fixture.root / 'output')
                self.assertEqual((result['listing_exit'], result['exit'], result['coverage_exit']),
                                 (0, 0, 0))
                self.assertEqual(result['listed_roots'], 5)
                recorded_calls = list(map(json.loads, calls.read_text().splitlines()))
                self.assertEqual(len(recorded_calls), 4)
                compile_call, list_call = recorded_calls[:2]
                binary = compile_call[-2]
                self.assertEqual(compile_call, ['test', '-race', '-json=false', '-c',
                                                *linker, '-o', binary, name])
                self.assertFalse(Path(binary).exists())
                self.assertEqual(list_call, ['testbin', name, '-test.list=.'])
                self.assertIn(['testbin', name, '-test.paniconexit0', '-test.v=test2json',
                               '-test.timeout=50m'], recorded_calls[2:])
                self.assertIn(['tool', 'test2json', '-t', '-p', name], recorded_calls[2:])
                self.assertEqual(list(map(json.loads, race_options.read_text().splitlines())), [
                    ((inherited or '') + ' atexit_sleep_ms=0').strip(), inherited,
                ])
                self.assertEqual(os.environ.get('GORACE'), inherited)

    def test_only_a_complete_empty_package_stream_matches_a_zero_root_listing(self):
        spec = importlib.util.spec_from_file_location('ordinary_empty', SHARD)
        shard = importlib.util.module_from_spec(spec); spec.loader.exec_module(shard)
        package = 'example.invalid/empty'
        def event(action, **fields):
            return json.dumps({'Package': package, 'Action': action, **fields}) + '\n'
        cases = [(event('start') + event('output', Output=message) + event(action), 0)
                 for action, message in (('pass', 'PASS\n'), ('skip', '[no test files]\n'))]
        cases += [(stream, 1) for stream in (
            '', 'not-json\n', event('start'), event('start') + event('fail'),
            event('pass'), event('skip'), event('output', Output='PASS\n') + event('pass'),
            event('start') + event('start') + event('pass'),
            event('output', Output='before start\n') + event('start') + event('skip'),
            event('pass') + event('pass'), event('pass') + event('output', Output='late'),
            event('start') + event('pass', Package='example.invalid/other'),
            event('run', Test='TestUnexpected') + event('pass'),
            event('start') + event('output', Output=[]) + event('pass'))]
        with tempfile.TemporaryDirectory() as temporary:
            for stream, expected in cases:
                with self.subTest(stream=stream), contextlib.redirect_stdout(io.StringIO()), \
                        contextlib.redirect_stderr(io.StringIO()):
                    self.assertEqual(shard.empty_package_coverage(io.StringIO(stream), package, Path(temporary)),
                                     expected)
                    self.assertEqual(json.loads((Path(temporary) / 'empty-coverage.json').read_text())
                                     ['coverage_exit'], expected)

    def test_main_workflow_keeps_frozen_classifier_recipe_compatible(self):
        # Patch preparations copy main's workflow/controls, not scripts/tests.
        # v6.6.0's test_ci_browser_proof_only.py uses this older extraction;
        # main's safer YAML reader alone cannot repair that frozen consumer.
        block = job('changes')
        steps = re.split(r'(?m)^      - name: ', block)[1:]
        selected = next(part for part in steps if part.startswith('Classify changed files\n'))
        frozen_command = '\n'.join(line[10:] for line in
                                   selected.split('        run: |\n', 1)[1].splitlines())
        actual_command = next(step['run'] for step in yaml.safe_load(WORKFLOW.read_text())
                              ['jobs']['changes']['steps']
                              if step.get('name') == 'Classify changed files')
        self.assertEqual(frozen_command.strip(), actual_command.strip())

    def test_worker_contracts_gate_changed_area_admission_before_compilation(self):
        jobs = yaml.safe_load(WORKFLOW.read_text())['jobs']
        changes = jobs['changes']
        self.assertNotIn('continue-on-error', changes)
        steps = changes['steps']
        name = 'Validate backend worker contracts before compilation'
        gates = [step for step in steps if step.get('name') == name]
        self.assertEqual(gates, [{
            'name': name,
            'if': "steps.filter.outputs.code == 'true'",
            'timeout-minutes': 1,
            'run': 'python3 scripts/release_control/run_go_package_slice_test.py',
        }])
        self.assertLess(next(i for i, step in enumerate(steps) if step.get('id') == 'filter'),
                        steps.index(gates[0]))
        # The gate holds only application admission. Secret scanning stays
        # independent, while compile and runtime keep their existing checks.
        scan = yaml.safe_load(WORKFLOW.with_name('secret-scan.yml').read_text())
        self.assertNotIn('needs', scan['jobs']['secret-scan'])
        self.assertEqual(jobs['test-compile']['needs'], 'changes')
        self.assertEqual(jobs['test-compile']['if'],
                         "needs.changes.outputs.go_compile == 'true'")
        for worker in ('backend', 'backend-api'):
            self.assertEqual(jobs[worker]['needs'], ['changes', 'test-compile'])
            self.assertIn("needs.changes.result == 'success'", jobs[worker]['if'])

    def test_actual_precompile_control_command_stops_on_failure_before_next_work(self):
        changes = yaml.safe_load(WORKFLOW.read_text())['jobs']['changes']
        command = next(step['run'] for step in changes['steps']
                       if step.get('name') == 'Validate backend worker contracts before compilation')
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            control = root / 'scripts/release_control/run_go_package_slice_test.py'
            control.parent.mkdir(parents=True)
            # Exercise the workflow's literal shell command without recursively
            # running this suite. These are exit adapters, not Go runtime proof.
            control.write_text('import os\nfrom pathlib import Path\n'
                               'Path("control-ran").write_text("observed")\n'
                               'raise SystemExit(int(os.environ["CONTROL_EXIT"]))\n')
            for exit_code in (0, 1, 7):
                with self.subTest(exit_code=exit_code):
                    following = root / 'following-work'
                    following.unlink(missing_ok=True)
                    result = subprocess.run(
                        ['bash', '-e', '-o', 'pipefail', '-c',
                         command + '\nprintf "started" > following-work\n'],
                        cwd=root, env={**os.environ, 'CONTROL_EXIT': str(exit_code)},
                        capture_output=True, text=True, timeout=5)
                    self.assertEqual(result.returncode, exit_code, result.stdout + result.stderr)
                    self.assertEqual((root / 'control-ran').read_text(), 'observed')
                    self.assertEqual(following.exists(), exit_code == 0)

    def test_same_two_required_workers_cover_both_sliced_packages(self):
        block = job('backend')
        for expected in (
            'name: Backend tests (${{ matrix.shard }})', 'shard: [rest-0, rest-1]',
            'needs: [changes, test-compile]', "GOMAXPROCS: '2'",
            'python3 scripts/release_control/run_go_rest_shard.py',
            'ordinary_command=\'go test -race -timeout 50m $pkgs\'',
            '--ordinary-command "$ordinary_command"',
            '--index "$index" --output "$RUNNER_TEMP/backend-slices"',
            'name: backend-slices-${{ matrix.shard }}',
        ):
            self.assertIn(expected, block)
        self.assert_backend_validation_remains_fatal(
            yaml.safe_load(WORKFLOW.read_text())['jobs']['backend'])
        self.assertNotIn('  backend-slow:', WORKFLOW.read_text())
        self.assertNotIn('  backend-packages:', WORKFLOW.read_text())

    def assert_backend_validation_remains_fatal(self, job):
        # Object transport may miss or fail without changing validation. Only
        # the complete pinned, read-only restore can be optional: not the job,
        # admission, source-listed task queue or its coverage upload.
        self.assertNotIn('continue-on-error', job)
        toolchain_prefix = (
            "backend-race-objects-v1-${{ runner.os }}-${{ runner.arch }}-ubuntu24-"
            "${{ steps.go-setup.outputs.go-version }}-"
        )
        prefix = toolchain_prefix + "${{ hashFiles('go.mod', 'go.sum') }}-"
        optional_restore = {
            'name': 'Restore backend race build objects',
            'if': "needs.changes.outputs.code == 'true'",
            'id': 'race-cache',
            'continue-on-error': True,
            'uses': 'actions/cache/restore@55cc8345863c7cc4c66a329aec7e433d2d1c52a9',
            'with': {'path': '${{ steps.go-build-cache.outputs.path }}',
                     'key': prefix + '${{ github.sha }}',
                     'restore-keys': f'{prefix}\n{toolchain_prefix}\n'},
        }
        optional_steps = [step for step in job['steps'] if 'continue-on-error' in step]
        self.assertLessEqual(len(optional_steps), 1)
        for step in optional_steps:
            self.assertEqual(step, optional_restore)

    def test_optional_cache_cannot_mask_admission_tests_or_coverage(self):
        job = yaml.safe_load(WORKFLOW.read_text())['jobs']['backend']
        self.assert_backend_validation_remains_fatal(job)
        no_cache = copy.deepcopy(job)
        no_cache['steps'] = [step for step in no_cache['steps'] if step.get('id') != 'race-cache']
        self.assert_backend_validation_remains_fatal(no_cache)
        for name in ('Require compiled backend tests',
                     'Go unit tests (shard ${{ matrix.shard }})',
                     'Retain source-listed backend coverage'):
            with self.subTest(masked_step=name):
                changed = copy.deepcopy(job)
                next(step for step in changed['steps'] if step['name'] == name)['continue-on-error'] = True
                with self.assertRaises(AssertionError):
                    self.assert_backend_validation_remains_fatal(changed)
        changed = copy.deepcopy(job)
        changed['continue-on-error'] = True
        with self.assertRaises(AssertionError):
            self.assert_backend_validation_remains_fatal(changed)
        for field, value in (
                ('uses', 'actions/cache/restore@main'),
                ('uses', 'actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9'),
                ('run', 'exit 0'), ('if', 'always()'),
                ('with', {'path': '${{ github.workspace }}'})):
            with self.subTest(cache_drift=(field, value)):
                changed = copy.deepcopy(job)
                next(step for step in changed['steps'] if step.get('id') == 'race-cache')[field] = value
                with self.assertRaises(AssertionError):
                    self.assert_backend_validation_remains_fatal(changed)
        changed = copy.deepcopy(job)
        changed['steps'].append(copy.deepcopy(next(
            step for step in job['steps'] if step.get('id') == 'race-cache')))
        with self.assertRaises(AssertionError):
            self.assert_backend_validation_remains_fatal(changed)

    def test_actual_worker_recipe_waits_for_both_slices_and_ordinary_failures(self):
        fixture = ExecutedRunnerTest()
        fixture.setUp()
        self.addCleanup(fixture.doCleanups)
        root = fixture.root
        for name in ('scripts/release_control/run_go_package_slice.py',
                     'scripts/release_control/run_go_rest_shard.py',
                     'scripts/release_control/monitoring-test-seconds.txt',
                     'scripts/release_control/installtests-test-seconds.txt',
                     'scripts/release_control/notifications-test-seconds.txt',
                     'scripts/release_control/metrics-test-seconds.txt',
                     '.github/scripts/select-internal-api-shard.sh',
                     '.github/scripts/record-internal-api-test-seconds.py',
                     '.github/scripts/select-go-package-shard.py',
                     '.github/scripts/go-package-test-seconds.txt'):
            target = root / name
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(ROOT / name, target)
        # Do not recursively execute this test from the extracted recipe.
        # The real test command is separately exercised by the CI/source suite.
        (root / 'scripts/release_control/run_go_package_slice_test.py').write_text(
            'import os; raise SystemExit(int(os.environ.get("CONTROL_EXIT","0")))\n')
        step = job('backend').split('      - name: Go unit tests (shard ${{ matrix.shard }})\n', 1)[1]
        body = step.split('        run: |\n', 1)[1].split('\n      - name:', 1)[0]
        command = '\n'.join(line[10:] for line in body.splitlines()
                            if line.startswith('          ') or not line.strip())
        names, orders = ordinary_fixture_orders(root)
        self.assertTrue(all(orders))
        self.assertCountEqual(orders[0] + orders[1], names)
        cases = list(enumerate(((0, {}), (1, {}), (0, {'ORDINARY_EXIT':'9'}), (0, {'MODE':'failed-root'}),
                                (0, {'LISTING_EXIT':'7'}), (0, {'CONTROL_EXIT':'5'}), (0, {'INVENTORY_EXIT':'8'}))))

        def run_two_way(case):
            index, (shard, options) = case
            calls = root / f'calls{index}'
            calls.write_text('')
            env = {**os.environ, 'PATH': str(root)+':'+os.environ['PATH'],
                   'REST_SHARDS':'2', 'COMPONENT_ONLY':'false',
                   'CALLS':str(calls), 'RUNNER_TEMP':str(root / f'output{index}'), **options}
            result = subprocess.run(['bash', '-c', command.replace('${{ matrix.shard }}', f'rest-{shard}')],
                                    cwd=root, env=env, capture_output=True, text=True, timeout=30)
            return index, shard, options, calls, result

        with ThreadPoolExecutor(max_workers=SUBPROCESS_WORKERS) as pool:
            two_way_outcomes = list(pool.map(run_two_way, cases))

        for index, shard, options, calls, result in two_way_outcomes:
            with self.subTest(shard=shard, options=options):
                self.assertEqual(result.returncode == 0, not options, result.stdout+result.stderr)
                observed = [json.loads(line) for line in calls.read_text().splitlines()]
                if 'CONTROL_EXIT' in options:
                    self.assertEqual(observed, [])
                elif 'INVENTORY_EXIT' in options:
                    # Partial output from a failed discovery admits no task.
                    self.assertEqual(observed, [['list', './...']])
                else:
                    ordinary = orders[shard]
                    sliced = ['internal/monitoring', 'scripts/installtests']
                    # Scheduling changes partition sizes, not the need to
                    # compile once, list roots, and execute every selected package.
                    self.assertCountEqual(
                        [pkg for call in observed if call[0] == 'test' and '-c' in call
                         for pkg in call[call.index('-o') + 2:]],
                        ['./' + name for name in sliced] + ordinary)
                    self.assertCountEqual([call[1] for call in observed if call[0] == 'testbin' and '-test.list=.' in call],
                                          ['./' + name for name in sliced] + ordinary)
                    self.assertCountEqual([call[1] for call in observed if call[0] == 'testbin'
                                           and '-test.v=test2json' in call
                                           and '-test.run' not in call and '-test.skip' not in call],
                                          [] if 'LISTING_EXIT' in options else ordinary)
                    self.assertCountEqual([call[4] for call in observed if call[:2] == ['tool', 'test2json']],
                                          [] if 'LISTING_EXIT' in options else [runner.MODULE + name for name in sliced] + ordinary)
                    receipt = json.loads((root / f'output{index}/backend-slices/ordinary-packages.json').read_text())
                    self.assertEqual(receipt['slots'], 4)
                    self.assertEqual([task['package'] for task in receipt['tasks']], sliced + ordinary)
                    self.assertEqual(all(task['exit']==0 for task in receipt['tasks']), not options)

        # Run the actual four PR worker recipes. The last two partitions live in
        # the API matrix, so exercise their shell and propagate a failure there.
        jobs = yaml.safe_load(WORKFLOW.read_text())['jobs']
        extra = next(step for step in jobs['backend-api']['steps']
                     if step['name'] == 'Go unit tests (extra rest shard)')
        api = next(step for step in jobs['backend-api']['steps']
                   if step['name'].startswith('Go unit tests (internal/api'))
        self.assertEqual(extra['if'], "needs.changes.outputs.rest_shards == '4' && matrix.index >= 3")
        self.assertEqual(api['if'], "needs.changes.outputs.code == 'true' && !(" + extra['if'] + ")")
        self.assertEqual(jobs['changes']['outputs']['rest_shards'],
                         "${{ ((github.event_name == 'pull_request' && github.base_ref == 'main') || "
                         "(github.event_name == 'push' && github.ref == 'refs/heads/main')) && "
                         "steps.filter.outputs.code == 'true' && steps.component.outputs.only != 'true' "
                         "&& '4' || '2' }}")
        self.assertEqual(jobs['backend-api-verdict']['needs'], ['changes', 'test-compile', 'backend-api'])
        self.assertFalse(jobs['backend-api']['strategy']['fail-fast'])
        pr_jobs = [
            (part,
             command.replace('${{ matrix.shard }}', f'rest-{part}') if part < 2 else extra['run'],
             {} if part < 2 else {'MATRIX_INDEX': str(part + 1)})
            for part in range(4)
        ] + [
            ('failed', extra['run'], {'MATRIX_INDEX': '4', 'ORDINARY_EXIT': '9'}),
        ]

        def run_pr_case(job):
            tag, recipe, extra_env = job
            output = root / f'pr-{tag}'
            calls = root / f'pr-calls-{tag}'
            env = {**os.environ, 'PATH': str(root) + ':' + os.environ['PATH'],
                   'CALLS': str(calls), 'RUNNER_TEMP': str(output),
                   'REST_SHARDS': '4', 'COMPONENT_ONLY': 'false', **extra_env}
            result = subprocess.run(['bash', '-eu', '-o', 'pipefail', '-c', recipe],
                                    cwd=root, env=env, capture_output=True, text=True, timeout=30)
            return tag, output, result

        with ThreadPoolExecutor(max_workers=SUBPROCESS_WORKERS) as pool:
            pr_outcomes = list(pool.map(run_pr_case, pr_jobs))

        spec = importlib.util.spec_from_file_location('four_way_rest_shard', SHARD)
        shard_mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(shard_mod)
        for package in runner.PACKAGES:
            self.assertEqual(
                sorted(shard_mod.slice_index(package, part, 4) for part in range(4)),
                [0, 1, 2, 3],
            )
            self.assertEqual(
                [shard_mod.slice_index(package, part, 2) for part in range(2)],
                [0, 1],
            )

        all_ordinary = []
        selected_by_slice = {package: {} for package in runner.PACKAGES}
        listed_by_package = {}
        for tag, output, result in pr_outcomes:
            if tag == 'failed':
                self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
                continue
            part = tag
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            artifacts = output / 'backend-slices'
            receipt = json.loads((artifacts / 'ordinary-packages.json').read_text())
            self.assertTrue(receipt['collection_complete'])
            all_ordinary.extend(name for name in receipt['planned_packages'] if name not in selected_by_slice)
            for package, by_slice in selected_by_slice.items():
                directory = artifacts / package.split('/')[-1]
                observation = json.loads((directory / 'receipt.json').read_text())
                expected_slice = shard_mod.slice_index(package, part, 4)
                self.assertEqual((observation['index'], observation['count']), (expected_slice, 4))
                self.assertNotIn(expected_slice, by_slice)
                by_slice[expected_slice] = (directory / 'selected.tests').read_text().splitlines()
                listed_by_package[package] = (directory / 'listed.tests').read_text().splitlines()
        for package, by_slice in selected_by_slice.items():
            reassembled = [root for idx in range(4) for root in by_slice[idx]]
            self.assertEqual(reassembled, listed_by_package[package])
        self.assertCountEqual(
            all_ordinary,
            [n for n in names if n not in {runner.MODULE + p for p in ('internal/notifications', 'pkg/metrics')}],
        )

    def test_real_process_queue_reuses_finished_slice_slots_and_drains_all_tasks(self):
        fixture = ExecutedRunnerTest()
        fixture.setUp()
        self.addCleanup(fixture.doCleanups)
        events = fixture.root / 'events'
        output = fixture.root / 'output'
        env = {**os.environ, 'PATH': str(fixture.root)+':'+os.environ['PATH'], 'GOFLAGS':'',
               'CALLS':str(fixture.root / 'calls'), 'EVENTS':str(events), 'GOMAXPROCS':'2'}
        names, orders = ordinary_fixture_orders(ROOT)
        all_ordinary = []
        for index, ordinary in enumerate(orders):
            result = subprocess.run(['python3', str(SHARD), '--index', str(index),
                                     '--ordinary-command','go test -race -timeout 50m $pkgs',
                                     '--output',str(output / str(index))],
                                    input='\n'.join(ordinary)+'\n',
                                    cwd=ROOT, env=env, capture_output=True, text=True, timeout=20)
            self.assertEqual(result.returncode, 0, result.stdout+result.stderr)
            receipt = json.loads((output / str(index) / 'ordinary-packages.json').read_text())
            all_ordinary += [task['package'] for task in receipt['tasks'][2:]]
        self.assertCountEqual(all_ordinary, names)
        calls = [json.loads(line) for line in (fixture.root / 'calls').read_text().splitlines()]
        for call in calls:
            if call[0] == 'test':
                self.assertEqual(call[:call.index('-o')], ['test', '-race', '-json=false', '-c', '-ldflags=-w'])
        active = {}; peak = ordinary_peak = 0
        for event in map(json.loads,events.read_text().splitlines()):
            if event['ordinary']:
                self.assertEqual(event['goflags'].split()[-11:],
                                 ['-p=1', '-count=1', '-run=', '-skip=', '-list=',
                                  '-exec=', '-fuzz=', '-short=false', '-failfast=false',
                                  '-c=false', '-n=false'])
            if event['kind']=='start': active[event['pid']] = event['ordinary']
            else: del active[event['pid']]
            peak = max(peak,len(active)); ordinary_peak = max(ordinary_peak,sum(active.values()))
        self.assertEqual(active,{})
        self.assertLessEqual(peak,4)
        self.assertGreaterEqual(ordinary_peak,3, 'finished slices did not release their slots')

        # Reversing a single-package shard produces the same valid selection when
        # fixed-slice offsets skew the 12-package fixture onto the lighter shard.
        # Exercise reversed-order rejection on every multi-package shard instead.
        reordered = [index for index, ordinary in enumerate(orders) if len(ordinary) >= 2]
        self.assertTrue(reordered, f"expected a multi-package shard in {orders!r}")
        rejected_cases = list(enumerate([
            (0, ''),
            (0, '\n'.join(names)),
            (0, '\n'.join(orders[1])),
            (1, '\n'.join(orders[0])),
            *((index, '\n'.join(reversed(orders[index]))) for index in reordered),
        ]))

        def run_rejected(case):
            case_id, (index, supplied) = case
            out_dir = output / f'rejected-{case_id}'
            case_env = {**env, 'CALLS': str(fixture.root / f'calls-rejected-{case_id}')}
            result = subprocess.run(['python3', str(SHARD), '--index', str(index),
                                     '--ordinary-command', 'go test -race -timeout 50m $pkgs',
                                     '--output', str(out_dir)],
                                    input=supplied, cwd=ROOT, env=case_env,
                                    capture_output=True, text=True, timeout=20)
            return index, supplied, out_dir, result

        with ThreadPoolExecutor(max_workers=SUBPROCESS_WORKERS) as pool:
            rejected_outcomes = list(pool.map(run_rejected, rejected_cases))

        for index, supplied, out_dir, result in rejected_outcomes:
            with self.subTest(index=index, supplied=supplied):
                self.assertNotEqual(result.returncode, 0)
                self.assertFalse(out_dir.exists())

    def test_inventory_and_launch_failures_cannot_admit_partial_success(self):
        spec = importlib.util.spec_from_file_location('rest_shard', SHARD)
        shard = importlib.util.module_from_spec(spec); spec.loader.exec_module(shard)
        from unittest.mock import patch
        prefix = runner.MODULE
        valid = [prefix+n for n in ('internal/api','internal/monitoring','scripts/installtests','internal/a','internal/b')]
        for inventory in (valid[:-3], valid+valid[:1], valid+['example.invalid/foreign']):
            with patch.object(shard.subprocess, 'run', return_value=subprocess.CompletedProcess([],0,'\n'.join(inventory),'')):
                with self.assertRaises(ValueError): shard.ordinary_packages(0)
        with patch.object(shard.subprocess,'run',side_effect=OSError('start failed')):
            observation = shard.run_task(('internal/a',['not-a-command']))
            self.assertIsNone(observation['exit'])
            self.assertFalse(observation['started'])
            self.assertIn('start_error_errno', observation)

    def test_ordinary_execution_overrides_ambient_result_cache_and_compiler_flags(self):
        spec = importlib.util.spec_from_file_location('fresh_rest_shard', SHARD)
        shard = importlib.util.module_from_spec(spec); spec.loader.exec_module(shard)
        command = ['bash', '-euo', 'pipefail', '-c', shard.ORDINARY_COMMAND]
        for inherited in ('', '-mod=readonly -count=0 -p=8',
                          "-mod=readonly '-run=TestOnly' -skip=. -list=. -exec=/bin/true "
                          "-fuzz=FuzzOnly -short -failfast -c -n"):
            with self.subTest(inherited=inherited), patch.dict(os.environ, {'GOFLAGS': inherited}):
                with patch.object(shard, 'ordinary_execution',
                                  return_value={'started': True, 'exit': 0, 'coverage_exit': 0}) as execute:
                    self.assertEqual(shard.run_task((runner.MODULE + 'internal/a', command))['exit'], 0)
                environment = execute.call_args.args[2]
                self.assertEqual(environment['GOFLAGS'].split(),
                                 inherited.split() + ['-p=1', '-count=1', '-run=', '-skip=',
                                                      '-list=', '-exec=', '-fuzz=',
                                                      '-short=false', '-failfast=false',
                                                      '-c=false', '-n=false'])
                self.assertEqual(environment['pkgs'], runner.MODULE + 'internal/a')
                self.assertEqual(execute.call_args.args[1], command)
                self.assertEqual(os.environ['GOFLAGS'], inherited)
                # The separate source-listed executor already fixes -count=1
                # in its argv. Do not change its environment or admission.
                with patch.object(shard.subprocess, 'run',
                                  return_value=subprocess.CompletedProcess(command, 0)) as execute:
                    shard.run_task((shard.SLICED[0], command))
                self.assertEqual(execute.call_args.kwargs['env']['GOFLAGS'], inherited)

    def test_completed_children_are_retained_before_a_slow_first_child_returns(self):
        spec = importlib.util.spec_from_file_location('progress_rest_shard', SHARD)
        shard = importlib.util.module_from_spec(spec); spec.loader.exec_module(shard)
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            output, started, release = root / 'output', root / 'started', root / 'release'
            names = [runner.MODULE + 'internal/' + name for name in ('held', 'failed', 'passed')]
            held = '''from pathlib import Path
import sys,time
started,release=map(Path,sys.argv[1:])
started.write_text('started')
deadline=time.monotonic()+10
while not release.exists() and time.monotonic()<deadline: time.sleep(.01)
sys.exit(0 if release.exists() else 13)
'''
            admitted = [(names[0], [sys.executable, '-I', '-S', '-c', held, str(started), str(release)]),
                        (names[1], [sys.executable, '-I', '-S', '-c', 'raise SystemExit(9)']),
                        (names[2], [sys.executable, '-I', '-S', '-c', 'raise SystemExit(0)'])]
            terminal, errors = [], []
            def execute():
                try:
                    terminal.append(shard.main())
                except BaseException as error:
                    errors.append(error)
            argv = [str(SHARD), '--index', '0', '--output', str(output),
                    '--ordinary-command', shard.ORDINARY_COMMAND]
            with patch.object(shard, 'ordinary_packages', return_value=names), \
                    patch.object(shard, 'tasks', return_value=admitted), \
                    patch.object(sys, 'stdin', io.StringIO('\n'.join(names) + '\n')), \
                    patch.object(sys, 'argv', argv), contextlib.redirect_stdout(io.StringIO()):
                worker = threading.Thread(target=execute)
                worker.start()
                before = None
                try:
                    deadline = time.monotonic() + 5
                    while time.monotonic() < deadline:
                        receipt = output / 'ordinary-packages.json'
                        if receipt.exists():
                            # A partial JSON write is a failure, not a poll to
                            # retry until a favourable snapshot appears.
                            before = json.loads(receipt.read_text())
                            if len(before['tasks']) == 2 and started.exists():
                                break
                        time.sleep(.01)
                    self.assertIsNotNone(before, 'no result retained while the first child waited')
                    self.assertEqual(before['planned_packages'], names)
                    self.assertFalse(before['collection_complete'])
                    self.assertEqual(before['unobserved_packages'], names[:1])
                    self.assertEqual([task['package'] for task in before['tasks']], names[1:])
                    self.assertEqual([task['exit'] for task in before['tasks']], [9, 0])
                    self.assertTrue(all(task['started'] for task in before['tasks']))
                    self.assertEqual(terminal, [], 'partial results became an aggregate verdict')
                finally:
                    release.write_text('release')
                    worker.join(timeout=12)
                self.assertFalse(worker.is_alive(), 'owned test scheduler did not finish')
            self.assertEqual(errors, [])
            self.assertEqual(terminal, [1], 'later successful work hid a failed child')
            final = json.loads((output / 'ordinary-packages.json').read_text())
            self.assertTrue(final['collection_complete'])
            self.assertEqual(final['unobserved_packages'], [])
            self.assertEqual([task['package'] for task in final['tasks']], names)
            self.assertEqual([task['exit'] for task in final['tasks']], [0, 9, 0])
            self.assertEqual(list(output.glob('.ordinary-packages-*')), [])

    def test_a_failed_snapshot_write_preserves_the_previous_complete_json(self):
        spec = importlib.util.spec_from_file_location('atomic_rest_shard', SHARD)
        shard = importlib.util.module_from_spec(spec); spec.loader.exec_module(shard)
        with tempfile.TemporaryDirectory() as temporary:
            output = Path(temporary)
            names = [runner.MODULE + 'internal/observed', runner.MODULE + 'internal/unobserved']
            results = {names[0]: {'package': names[0], 'started': True, 'exit': 9, 'seconds': .01}}
            shard.retain_results(output, 0, names, results, time.monotonic())
            receipt = output / 'ordinary-packages.json'
            previous = receipt.read_bytes()
            def broken_write(value, stream, **kwargs):
                stream.write('{"incomplete":')
                raise OSError('test-only incomplete snapshot write')
            with patch.object(shard.json, 'dump', side_effect=broken_write), self.assertRaises(OSError):
                shard.retain_results(output, 0, names, results, time.monotonic())
            self.assertEqual(receipt.read_bytes(), previous)
            self.assertEqual(json.loads(previous)['tasks'][0]['exit'], 9)
            self.assertEqual(list(output.glob('.ordinary-packages-*')), [])

    def test_start_failure_is_incomplete_execution_not_an_observed_shell_exit(self):
        spec = importlib.util.spec_from_file_location('start_rest_shard', SHARD)
        shard = importlib.util.module_from_spec(spec); spec.loader.exec_module(shard)
        with tempfile.TemporaryDirectory() as temporary:
            output = Path(temporary)
            names = [runner.MODULE + 'internal/not-started']
            argv = [str(SHARD), '--index', '0', '--output', str(output),
                    '--ordinary-command', shard.ORDINARY_COMMAND]
            with patch.object(shard, 'ordinary_packages', return_value=names), \
                    patch.object(shard, 'tasks', return_value=[(names[0], [str(output / 'absent-command')])]), \
                    patch.object(sys, 'stdin', io.StringIO(names[0] + '\n')), \
                    patch.object(sys, 'argv', argv), \
                    contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
                self.assertEqual(shard.main(), 1)
            receipt = json.loads((output / 'ordinary-packages.json').read_text())
            self.assertTrue(receipt['collection_complete'])
            self.assertEqual(receipt['unobserved_packages'], [])
            self.assertFalse(receipt['tasks'][0]['started'])
            self.assertIsNone(receipt['tasks'][0]['exit'])
            self.assertEqual(receipt['tasks'][0]['start_error_errno'], 2)

    def test_compiled_test_binary_preserves_sigint_and_fails_on_converter_exit(self):
        # Go's cmd/test2json ignores SIGINT before execing a child command,
        # leaking SIG_IGN to non-interactive shell traps (e.g. LXC recovery).
        # Both runners must execute the compiled binary directly and pipe its
        # output to `go tool test2json -t -p <pkg>` in stdin mode, and fail
        # closed if the converter exits non-zero even when the binary exits 0.
        fixture = ExecutedRunnerTest()
        fixture.setUp()
        self.addCleanup(fixture.doCleanups)

        result, target = fixture.execute("scripts/installtests", 0,
                                         ASSERT_SIGINT_NOT_IGNORED="1")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(json.loads((target / "receipt.json").read_text())["test_exit"], 0)

        failed_slice, failed_target = fixture.execute("scripts/installtests", 0,
                                                      CONVERTER_EXIT="9")
        self.assertNotEqual(failed_slice.returncode, 0)
        self.assertEqual(json.loads((failed_target / "receipt.json").read_text())["test_exit"], 9)

        spec = importlib.util.spec_from_file_location('sigint_rest_shard', SHARD)
        shard = importlib.util.module_from_spec(spec); spec.loader.exec_module(shard)
        command = ['bash', '-euo', 'pipefail', '-c', shard.ORDINARY_COMMAND]
        name = runner.MODULE + 'internal/ordinary'
        calls = fixture.root / 'calls'
        with patch.dict(os.environ, {
                'PATH': str(fixture.root) + ':' + os.environ['PATH'],
                'CALLS': str(calls), 'GOFLAGS': '-mod=readonly',
                'ASSERT_SIGINT_NOT_IGNORED': '1'}), contextlib.redirect_stdout(io.StringIO()):
            calls.write_text('')
            ok = shard.run_task((name, command), fixture.root / 'output-ok')
            self.assertEqual((ok['listing_exit'], ok['exit'], ok['coverage_exit']), (0, 0, 0))
        with patch.dict(os.environ, {
                'PATH': str(fixture.root) + ':' + os.environ['PATH'],
                'CALLS': str(calls), 'GOFLAGS': '-mod=readonly',
                'CONVERTER_EXIT': '9'}), contextlib.redirect_stdout(io.StringIO()):
            calls.write_text('')
            bad = shard.run_task((name, command), fixture.root / 'output-bad')
            self.assertEqual(bad['exit'], 9)

    def test_partition_compile_batches_splits_collisions_and_skips_singletons(self):
        spec = importlib.util.spec_from_file_location('batch_partition_rest_shard', SHARD)
        shard = importlib.util.module_from_spec(spec); spec.loader.exec_module(shard)
        self.assertEqual(shard.partition_compile_batches([]), [])
        self.assertEqual(shard.partition_compile_batches(['m/a']), [])
        pkgs = [
            'm/a/client', 'm/a/server', 'm/b/client', 'm/b/store',
            'm/c/util', 'm/c/extra',
        ]
        # Basename collision on "client" starts a new batch before m/b/client.
        batches = shard.partition_compile_batches(pkgs, batch_size=4)
        self.assertEqual(batches, [
            ['m/a/client', 'm/a/server'],
            ['m/b/client', 'm/b/store', 'm/c/util', 'm/c/extra'],
        ])
        # A trailing singleton after a collision is omitted so it uses the single-package path.
        self.assertEqual(
            shard.partition_compile_batches(['m/a/x', 'm/b/y', 'm/c/x'], batch_size=4),
            [['m/a/x', 'm/b/y']],
        )
        # Striping across 4 lanes places adjacent tail packages into distinct batches.
        striped = shard.partition_compile_batches([f'm/p{i}' for i in range(12)], batch_size=8, lanes=4)
        self.assertEqual(striped, [
            ['m/p0', 'm/p4', 'm/p8'],
            ['m/p1', 'm/p5', 'm/p9'],
            ['m/p2', 'm/p6', 'm/p10'],
            ['m/p3', 'm/p7', 'm/p11'],
        ])
        # Small tails degrade effective_lanes so 2-3 packages still form one batch.
        self.assertEqual(
            shard.partition_compile_batches(['m/a', 'm/b', 'm/c'], batch_size=8, lanes=4),
            [['m/a', 'm/b', 'm/c']],
        )
        self.assertEqual(
            shard.partition_compile_batches(['m/a', 'm/b', 'm/c', 'm/d'], batch_size=8, lanes=4),
            [['m/a', 'm/c'], ['m/b', 'm/d']],
        )

    def test_test2json_command_resolves_gotooldir_and_falls_back(self):
        spec = importlib.util.spec_from_file_location('t2j_rest_shard', SHARD)
        shard = importlib.util.module_from_spec(spec); spec.loader.exec_module(shard)
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            goroot = root / 'go-install'
            go_bin = goroot / 'bin' / 'go'
            go_bin.parent.mkdir(parents=True)
            go_bin.write_text('#!/bin/sh\nexit 0\n')
            go_bin.chmod(0o755)
            t2j = goroot / 'pkg' / 'tool' / 'linux_amd64' / 'test2json'
            t2j.parent.mkdir(parents=True)
            t2j.write_text('#!/bin/sh\nexit 0\n')
            t2j.chmod(0o755)
            env = {'PATH': str(go_bin.parent), 'GOROOT': ''}
            cmd1 = shard.test2json_command('example.com/p1', env)
            cmd2 = shard.test2json_command('example.com/p2', env)
            self.assertEqual(cmd1, [str(t2j.resolve()), '-t', '-p', 'example.com/p1'])
            self.assertEqual(cmd2, [str(t2j.resolve()), '-t', '-p', 'example.com/p2'])

            fake_dir = root / 'fake-go'
            fake_dir.mkdir()
            fake_go = fake_dir / 'go'
            fake_go.write_text('#!/bin/sh\nexit 0\n')
            fake_go.chmod(0o755)
            fallback_env = {'PATH': str(fake_dir), 'GOROOT': ''}
            cmd_fallback = shard.test2json_command('example.com/p3', fallback_env)
            self.assertEqual(cmd_fallback, ['go', 'tool', 'test2json', '-t', '-p', 'example.com/p3'])

    def test_batch_compiler_compiles_once_handles_empty_and_falls_back_on_error(self):
        spec = importlib.util.spec_from_file_location('batch_compiler_rest_shard', SHARD)
        shard = importlib.util.module_from_spec(spec); spec.loader.exec_module(shard)
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            pkgs = ['m/lead0', 'm/lead1', 'm/a', 'm/b', 'm/empty']
            compiler = shard.BatchCompiler(pkgs, root, leading_single=2, batch_size=4)
            # Leading packages are unbatched so heavy slots start immediately.
            self.assertEqual(compiler.acquire('m/lead0', {'GOFLAGS': '-p=1'}), (None, None))
            self.assertEqual(compiler.acquire('m/lead1', {'GOFLAGS': '-p=1'}), (None, None))

            calls = []
            def fake_run(cmd, **kwargs):
                calls.append((cmd, kwargs.get('env', {})))
                out_dir = Path(cmd[cmd.index('-o') + 1])
                (out_dir / 'a.test').write_text('bin-a')
                (out_dir / 'b.test').write_text('bin-b')
                # m/empty intentionally produces no binary
                return subprocess.CompletedProcess(cmd, 0, '', '')

            with patch.object(shard.subprocess, 'run', side_effect=fake_run):
                st_a, bin_a = compiler.acquire('m/a', {'GOFLAGS': '-p=1', 'pkgs': 'm/a'})
                st_b, bin_b = compiler.acquire('m/b', {'GOFLAGS': '-p=1', 'pkgs': 'm/b'})
                st_e, bin_e = compiler.acquire('m/empty', {'GOFLAGS': '-p=1', 'pkgs': 'm/empty'})
            self.assertEqual(len(calls), 1)
            self.assertNotIn('pkgs', calls[0][1])
            self.assertEqual(calls[0][0][:7], ['go', 'test', '-race', '-json=false',
                                               '-c', '-ldflags=-w', '-o'])
            self.assertEqual(calls[0][1]['GOFLAGS'], '-p=1')
            self.assertEqual(st_a, 'binary')
            self.assertTrue(bin_a.is_file())
            self.assertEqual(st_b, 'binary')
            self.assertTrue(bin_b.is_file())
            self.assertEqual((st_e, bin_e), ('empty', None))

            # Failed batch compile cleans up and falls back to per-package compile (None, None).
            fail_compiler = shard.BatchCompiler(['m/x', 'm/y'], root / 'fail', leading_single=0, batch_size=4)
            with patch.object(shard.subprocess, 'run',
                              return_value=subprocess.CompletedProcess([], 1, '', 'compile error')) as run_mock:
                self.assertEqual(fail_compiler.acquire('m/x', {'GOFLAGS': '-p=1'}), (None, None))
                self.assertEqual(fail_compiler.acquire('m/y', {'GOFLAGS': '-p=1'}), (None, None))
            self.assertEqual(run_mock.call_count, 1)
            self.assertFalse((root / 'fail' / 'batch-0').exists())

            # Adjacent tail packages compile concurrently across 4 striped lanes (no lock convoy).
            import threading
            striped_pkgs = [f'm/s{i}' for i in range(8)]
            striped_compiler = shard.BatchCompiler(striped_pkgs, root / 'striped', leading_single=0, batch_size=8, lanes=4)
            barrier = threading.Barrier(4, timeout=5)

            def concurrent_run(cmd, **kwargs):
                barrier.wait()
                out_dir = Path(cmd[cmd.index('-o') + 1])
                for pkg in cmd[cmd.index('-o') + 2:]:
                    (out_dir / (pkg.rsplit('/', 1)[-1] + '.test')).write_text(pkg)
                return subprocess.CompletedProcess(cmd, 0, '', '')

            with patch.object(shard.subprocess, 'run', side_effect=concurrent_run):
                with ThreadPoolExecutor(max_workers=4) as pool:
                    results = list(pool.map(
                        lambda pkg: striped_compiler.acquire(pkg, {'GOFLAGS': '-p=1', 'pkgs': pkg}),
                        striped_pkgs[:4],
                    ))
            self.assertEqual([st for st, _ in results], ['binary'] * 4)
            self.assertEqual(len({b.parent for _, b in results}), 4)

    def test_helpers_are_part_of_the_exact_stable_controls_kept_by_patches(self):
        stable_patch = (ROOT / 'scripts/release_control/stable_patch.py').read_text()
        self.assertIn('"scripts/release_control"', stable_patch)
        self.assertTrue(RUNNER.is_relative_to(ROOT / 'scripts/release_control'))
        self.assertTrue(SHARD.is_relative_to(ROOT / 'scripts/release_control'))
        self.assertTrue(Path(__file__).is_relative_to(ROOT / 'scripts/release_control'))
        self.assertTrue(all(path.is_relative_to(ROOT / 'scripts/release_control')
                            for path in runner.WEIGHTS.values()))
        self.assertIn('python3 scripts/release_control/run_go_package_slice_test.py', job('backend'))


if __name__ == "__main__":
    unittest.main()
