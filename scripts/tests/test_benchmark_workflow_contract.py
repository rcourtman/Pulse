#!/usr/bin/env python3
"""Guard complete, adequately sampled same-host benchmark comparisons."""

from copy import deepcopy
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

import yaml

ROOT = Path(__file__).resolve().parents[2]
WORKFLOW = ROOT / ".github" / "workflows" / "build-and-test.yml"


class BenchmarkWorkflowContractTest(unittest.TestCase):
    def setUp(self) -> None:
        self.workflow = yaml.safe_load(WORKFLOW.read_text(encoding="utf-8"))

    def assert_contract(self, workflow: dict) -> None:
        jobs = workflow["jobs"]
        collector = jobs["benchmarks"]
        self.assertEqual(collector["name"], "Benchmarks (shard ${{ matrix.shard }})")
        self.assertEqual(
            collector["needs"],
            ["changes", "test-compile", "backend", "backend-api-verdict"],
        )
        self.assertEqual(collector["if"], "needs.changes.outputs.go_compile == 'true'")
        self.assertEqual(collector["strategy"]["matrix"], {"shard": [0, 1, 2]})
        self.assertIs(collector["strategy"]["fail-fast"], False)
        self.assertEqual(
            collector["strategy"]["max-parallel"],
            "${{ github.event_name == 'push' && github.ref == 'refs/heads/main' && 1 || "
            "github.event_name == 'pull_request' && github.base_ref == 'main' && 2 || 3 }}",
        )
        self.assertFalse(collector.get("continue-on-error", False))
        self.assertEqual(collector["env"]["PULSE_BENCH_SHARD"], "${{ matrix.shard }}")
        steps = {step["name"]: step for step in collector["steps"]}
        base = steps["Checkout pull request base for paired comparison"]
        self.assertEqual(base["if"], "github.event_name == 'pull_request'")
        self.assertEqual(base["env"]["PR_HEAD"], "${{ github.event.pull_request.head.sha }}")
        self.assertEqual(steps["Checkout repository"]["with"]["fetch-depth"],
                         "${{ github.event_name == 'pull_request' && 2 || 1 }}")
        pair = steps["Paired base and candidate benchmarks (pull requests)"]
        single = steps["Go benchmarks (non-PR)"]
        self.assertEqual(pair["if"], "github.event_name == 'pull_request'")
        self.assertEqual(single["if"], "github.event_name != 'pull_request'")
        for step in [pair, single]:
            self.assertEqual(step["run"], "bash scripts/run-ci-benchmarks.sh")
            self.assertFalse(step.get("continue-on-error", False))
        # Only the pair is compared. Branch runs just prove each benchmark runs.
        self.assertEqual(pair["env"]["PULSE_BENCH_SAMPLE_COUNT"], "10")
        self.assertEqual(single["env"], {"PULSE_BENCH_SAMPLE_COUNT": "1"})
        self.assertEqual(pair["env"]["PULSE_BENCH_BUDGET_SECONDS"], "1680")
        compare = steps["Compare benchmarks against baseline"]["run"]
        self.assertEqual(steps["Compare benchmarks against baseline"]["if"], "github.event_name == 'pull_request'")
        self.assertIn("benchstat bench-baseline.txt bench-results.txt", compare)
        self.assertIn("bash scripts/check-bench-regression.sh --flagged bench-flagged.txt bench-comparison.txt", compare)
        self.assertIn("bash scripts/check-bench-regression.sh --confirm bench-flagged.txt bench-confirm-comparison.txt", compare)
        # The second set reuses the first set's trees, sample count and budget.
        for name in ("PULSE_BENCH_BASELINE_DIR", "PULSE_BENCH_SAMPLE_COUNT", "PULSE_BENCH_BUDGET_SECONDS"):
            self.assertEqual(steps["Compare benchmarks against baseline"]["env"][name], pair["env"][name])
        self.assertFalse(steps["Compare benchmarks against baseline"].get("continue-on-error", False))
        upload = steps["Upload benchmark evidence"]
        self.assertEqual(upload["if"], "always()")
        self.assertEqual(upload["with"]["name"], "bench-results-${{ matrix.shard }}")
        self.assertEqual(set(upload["with"]["path"].split()), {
            "bench-baseline.txt", "bench-results.txt", "bench-comparison.txt", "bench-metadata.txt",
            "bench-flagged.txt", "bench-confirm-baseline.txt", "bench-confirm-results.txt",
            "bench-confirm-comparison.txt", "bench-confirm-metadata.txt",
        })
        verdict = jobs["benchmarks-verdict"]
        self.assertEqual(verdict["name"], "Benchmarks")
        self.assertEqual(verdict["needs"], ["changes", "benchmarks"])
        self.assertEqual(verdict["if"], "${{ !cancelled() && needs.changes.outputs.go_compile == 'true' }}")
        self.assertFalse(verdict.get("continue-on-error", False))
        self.assertEqual(verdict["steps"][0]["env"]["SHARD_RESULT"], "${{ needs.benchmarks.result }}")
        for step in verdict["steps"]:
            self.assertNotIn("if", step)
            self.assertFalse(step.get("continue-on-error", False))

    def test_pair_uses_merge_parent_not_stale_event_base(self) -> None:
        steps = self.workflow["jobs"]["benchmarks"]["steps"]
        command = next(s["run"] for s in steps if s["name"] == "Checkout pull request base for paired comparison")
        with tempfile.TemporaryDirectory() as directory:
            subprocess.run(["bash", "-euc", """
                git init -q -b main seed
                cd seed
                git config user.email fixture@example.invalid
                git config user.name fixture
                git commit -qm event --allow-empty
                git switch -qc proposal
                touch proposed
                git add proposed
                git commit -qm proposed
                git switch -q main
                touch intervening
                git add intervening
                git commit -qm intervening
                git merge -qm merge proposal
                git clone -q --depth=2 "file://$PWD" ../candidate
            """], cwd=directory, check=True)
            repo = Path(directory) / "candidate"
            def run(head, proposal):
                return subprocess.run(["bash", "-c", command], cwd=repo, capture_output=True,
                                      env={**os.environ, "GITHUB_SHA": head, "PR_HEAD": proposal})
            merge, base, head = subprocess.check_output(
                ["git", "rev-list", "--parents", "-1", "HEAD"], cwd=repo, text=True).split()
            self.assertNotEqual(run(merge, base).returncode, 0)
            self.assertNotEqual(run(base, head).returncode, 0)
            result = run(merge, head)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertTrue((repo / "benchmark-base/intervening").exists())
            self.assertFalse((repo / "benchmark-base/proposed").exists())
            self.assertTrue((repo / "proposed").exists())

    def test_prs_keep_each_complete_pair_on_one_runner(self) -> None:
        self.assert_contract(self.workflow)
        text = WORKFLOW.read_text(encoding="utf-8")
        benchmark_jobs = text[text.index("  benchmarks:"):]
        self.assertNotIn("go-bench-baseline-", benchmark_jobs)
        for job_name in ("benchmarks", "benchmarks-verdict"):
            for step in self.workflow["jobs"][job_name]["steps"]:
                uses = step.get("uses", "")
                if uses.startswith("actions/cache/"):
                    self.assertEqual(job_name, "benchmarks")
                    self.assertEqual(step["with"]["path"], "${{ steps.go-build-cache.outputs.path }}")
                    for forbidden in ("bench-baseline", "bench-results", "bench-comparison", "bench-metadata"):
                        self.assertNotIn(forbidden, str(step["with"]))

    def test_benchmark_build_object_cache_is_optional_and_main_saved(self) -> None:
        collector = self.workflow["jobs"]["benchmarks"]
        steps = {step["name"]: step for step in collector["steps"]}
        names = [step["name"] for step in collector["steps"]]
        cache_action = "55cc8345863c7cc4c66a329aec7e433d2d1c52a9"
        toolchain_prefix = (
            "backend-bench-objects-v1-${{ runner.os }}-${{ runner.arch }}-ubuntu24-"
            "${{ steps.go-setup.outputs.go-version }}-"
        )
        prefix = toolchain_prefix + "${{ hashFiles('go.mod', 'go.sum') }}-"
        setup = steps["Set up Go"]
        self.assertEqual(setup["id"], "go-setup")
        locate = steps["Locate benchmark Go build cache"]
        self.assertEqual(locate["id"], "go-build-cache")
        self.assertEqual(locate["run"], 'echo "path=$(go env GOCACHE)" >> "$GITHUB_OUTPUT"')
        restore = steps["Restore benchmark Go build objects"]
        self.assertEqual(restore["id"], "bench-build-cache")
        self.assertIs(restore["continue-on-error"], True)
        self.assertEqual(restore["uses"], f"actions/cache/restore@{cache_action}")
        self.assertEqual(restore["with"]["path"], "${{ steps.go-build-cache.outputs.path }}")
        self.assertEqual(restore["with"]["key"], prefix + "${{ matrix.shard }}-${{ github.sha }}")
        self.assertEqual(
            restore["with"]["restore-keys"].splitlines(),
            [prefix + "${{ matrix.shard }}-", prefix, toolchain_prefix],
        )
        backdate = steps["Backdate benchmark Go build cache"]
        self.assertEqual(
            backdate["if"],
            "github.event_name == 'push' && github.ref == 'refs/heads/main' && steps.bench-build-cache.outputs.cache-hit != 'true'",
        )
        self.assertIs(backdate["continue-on-error"], True)
        self.assertEqual(
            backdate["env"],
            {"GOCACHE_PATH": "${{ steps.go-build-cache.outputs.path }}"},
        )
        self.assertEqual(
            backdate["run"],
            'python3 scripts/prune-go-build-cache.py backdate "$GOCACHE_PATH" --stamp-file "$RUNNER_TEMP/bench-gocache-backdate.ts"',
        )
        prune = steps["Prune stale benchmark Go build objects"]
        self.assertEqual(
            prune["if"],
            "github.event_name == 'push' && github.ref == 'refs/heads/main' && steps.bench-build-cache.outputs.cache-hit != 'true'",
        )
        self.assertIs(prune["continue-on-error"], True)
        self.assertEqual(
            prune["env"],
            {"GOCACHE_PATH": "${{ steps.go-build-cache.outputs.path }}"},
        )
        self.assertEqual(
            prune["run"],
            'python3 scripts/prune-go-build-cache.py prune "$GOCACHE_PATH" --stamp-file "$RUNNER_TEMP/bench-gocache-backdate.ts" --skip-if-missing',
        )
        save = steps["Save benchmark Go build objects"]
        self.assertEqual(
            save["if"],
            "github.event_name == 'push' && github.ref == 'refs/heads/main' && steps.bench-build-cache.outputs.cache-hit != 'true'",
        )
        self.assertIs(save["continue-on-error"], True)
        self.assertEqual(save["uses"], f"actions/cache/save@{cache_action}")
        self.assertEqual(save["with"], {
            "path": "${{ steps.go-build-cache.outputs.path }}",
            "key": "${{ steps.bench-build-cache.outputs.cache-primary-key }}",
        })
        self.assertLess(names.index("Set up Go"), names.index("Locate benchmark Go build cache"))
        self.assertLess(names.index("Locate benchmark Go build cache"), names.index("Restore benchmark Go build objects"))
        self.assertLess(names.index("Restore benchmark Go build objects"), names.index("Backdate benchmark Go build cache"))
        self.assertLess(names.index("Backdate benchmark Go build cache"), names.index("Provide frontend embed stub"))
        self.assertLess(names.index("Go benchmarks (non-PR)"), names.index("Prune stale benchmark Go build objects"))
        self.assertLess(names.index("Prune stale benchmark Go build objects"), names.index("Save benchmark Go build objects"))
        for step in collector["steps"]:
            optional = step["name"] in (
                "Restore benchmark Go build objects",
                "Backdate benchmark Go build cache",
                "Prune stale benchmark Go build objects",
                "Save benchmark Go build objects",
            )
            self.assertEqual(step.get("continue-on-error", False), optional, step["name"])
            if not optional:
                self.assertNotIn("bench-build-cache", str(step))
                self.assertNotIn("cache-hit", str(step))
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            fake_go = root / "go"
            fake_go.write_text('#!/bin/sh\n[ "$*" = "env GOCACHE" ] || exit 91\nprintf "%s\\n" "$FIXTURE_CACHE"\n', encoding="utf-8")
            fake_go.chmod(0o700)
            output = root / "output with spaces"
            cache_dir = root / "bench build objects"
            result = subprocess.run(
                ["bash", "-euo", "pipefail", "-c", locate["run"]],
                env={**os.environ, "PATH": f"{root}:{os.environ['PATH']}", "GITHUB_OUTPUT": str(output), "FIXTURE_CACHE": str(cache_dir)},
                capture_output=True, text=True, timeout=5,
            )
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(output.read_text(encoding="utf-8"), f"path={cache_dir}\n")

    def test_non_race_compile_jobs_reuse_shard_1_bench_cache_read_only(self) -> None:
        cache_action = "55cc8345863c7cc4c66a329aec7e433d2d1c52a9"
        toolchain_prefix = (
            "backend-bench-objects-v1-${{ runner.os }}-${{ runner.arch }}-ubuntu24-"
            "${{ steps.go-setup.outputs.go-version }}-"
        )
        prefix = toolchain_prefix + "${{ hashFiles('go.mod', 'go.sum') }}-"
        cases = (
            ("frontend-checks", "Set up Go for real-embed verification", "Verify backend with real frontend embed"),
            ("chart-latency-slo", "Set up Go", "Compile fixed candidate executable"),
        )
        for job_name, setup_name, compile_name in cases:
            with self.subTest(job=job_name):
                job = self.workflow["jobs"][job_name]
                steps = {step["name"]: step for step in job["steps"]}
                names = [step["name"] for step in job["steps"]]
                self.assertEqual(steps[setup_name]["id"], "go-setup")
                locate = steps["Locate non-race Go build cache"]
                self.assertEqual(locate["id"], "go-build-cache")
                self.assertEqual(locate["run"], 'echo "path=$(go env GOCACHE)" >> "$GITHUB_OUTPUT"')
                restore = steps["Restore non-race Go build objects"]
                self.assertIs(restore["continue-on-error"], True)
                self.assertEqual(restore["uses"], f"actions/cache/restore@{cache_action}")
                self.assertEqual(restore["with"]["path"], "${{ steps.go-build-cache.outputs.path }}")
                self.assertEqual(restore["with"]["key"], prefix + "1-${{ github.sha }}")
                self.assertEqual(
                    restore["with"]["restore-keys"].splitlines(),
                    [prefix + "1-", prefix, toolchain_prefix],
                )
                self.assertFalse(
                    any("actions/cache/save@" in step.get("uses", "") for step in job["steps"]),
                    f"{job_name} must restore non-race objects read-only without saving",
                )
                self.assertLess(names.index(setup_name), names.index("Locate non-race Go build cache"))
                self.assertLess(names.index("Locate non-race Go build cache"), names.index("Restore non-race Go build objects"))
                self.assertLess(names.index("Restore non-race Go build objects"), names.index(compile_name))
                for step in job["steps"]:
                    if step["name"] != "Restore non-race Go build objects":
                        self.assertNotIn("cache-hit", str(step))

        chart_job = self.workflow["jobs"]["chart-latency-slo"]
        self.assertEqual(chart_job["env"]["GOMAXPROCS"], "2")
        compile_step = next(step for step in chart_job["steps"] if step["name"] == "Compile fixed candidate executable")
        self.assertIn('go test -trimpath ./internal/api -run \'^$\' -c -o "$proof_dir/candidate-api.test"', compile_step["run"])
        self.assertNotIn("go test -p 1", compile_step["run"])

    def test_incomplete_matrix_or_weakened_result_is_rejected(self) -> None:
        mutations = [
            lambda w: w["jobs"]["benchmarks"].update(needs="changes"),
            lambda w: w["jobs"]["benchmarks"].update(needs=["changes", "test-compile"]),
            lambda w: w["jobs"]["benchmarks"]["strategy"]["matrix"].update(shard=[0, 1]),
            lambda w: w["jobs"]["benchmarks"]["strategy"].update({"fail-fast": True}),
            lambda w: w["jobs"]["benchmarks"].update({"continue-on-error": True}),
            lambda w: w["jobs"]["benchmarks"]["env"].update(PULSE_BENCH_SHARD="all"),
            lambda w: w["jobs"]["benchmarks-verdict"].update(needs=["changes"]),
            lambda w: w["jobs"]["benchmarks-verdict"].update({"if": "success()"}),
            lambda w: w["jobs"]["benchmarks-verdict"]["steps"][0].update({"continue-on-error": True}),
        ]
        for index, mutate in enumerate(mutations):
            with self.subTest(index=index):
                workflow = deepcopy(self.workflow)
                mutate(workflow)
                with self.assertRaises(AssertionError):
                    self.assert_contract(workflow)

    def test_runner_limit_keeps_main_prs_parallel_without_full_fanout(self) -> None:
        for limit in (
            1,
            2,
            3,
            "${{ github.event_name == 'push' && github.ref == 'refs/heads/main' && 1 || 3 }}",
            "${{ github.event_name == 'push' && github.ref == 'refs/heads/main' && 1 || 2 }}",
            "${{ github.event_name == 'push' && 1 || 3 }}",
            "${{ github.ref == 'refs/heads/main' && 1 || 3 }}",
        ):
            with self.subTest(limit=limit):
                workflow = deepcopy(self.workflow)
                workflow["jobs"]["benchmarks"]["strategy"]["max-parallel"] = limit
                with self.assertRaises(AssertionError):
                    self.assert_contract(workflow)

    def test_actual_verdict_command_fails_for_every_incomplete_result(self) -> None:
        command = self.workflow["jobs"]["benchmarks-verdict"]["steps"][0]["run"]
        for result in ["success", "failure", "cancelled", "skipped", "", "unknown"]:
            with self.subTest(result=result):
                process = subprocess.run(
                    ["bash", "--noprofile", "--norc", "-e", "-o", "pipefail", "-c", command],
                    env={**os.environ, "SHARD_RESULT": result},
                    capture_output=True, text=True, check=False,
                )
                self.assertEqual(process.returncode, 0 if result == "success" else 1)
                if result != "success":
                    self.assertIn("incomplete:", process.stdout)

    def run_compare(self, metadata, results="", table="", confirm=None):
        """Run the step's real command with a stand-in for benchstat's tables.

        The second set's collector writes nothing but a marker: confirm is the
        table benchstat then prints, or None when that collection fails.
        """
        steps = {step["name"]: step for step in self.workflow["jobs"]["benchmarks"]["steps"]}
        command = steps["Compare benchmarks against baseline"]["run"]
        with tempfile.TemporaryDirectory() as directory:
            work = Path(directory)
            (work / "scripts").mkdir()
            shutil.copy(ROOT / "scripts" / "check-bench-regression.sh", work / "scripts")
            (work / "bench-baseline.txt").write_text(results, encoding="utf-8")
            (work / "bench-results.txt").write_text(results, encoding="utf-8")
            if metadata is not None:
                (work / "bench-metadata.txt").write_text(metadata, encoding="utf-8")
            (work / "table.txt").write_text(table, encoding="utf-8")
            benchstat = work / "benchstat"
            benchstat.write_text(
                '#!/bin/sh\n[ "$1" = bench-confirm-baseline.txt ] && exec cat confirm.txt\ncat table.txt\n',
                encoding="utf-8",
            )
            (work / "confirm.txt").write_text(confirm or "", encoding="utf-8")
            (work / "scripts" / "run-ci-benchmarks.sh").write_text(
                'echo "second set: $(cut -f2,3 "$PULSE_BENCH_CONFIRM_ROWS" | tr "\\t\\n" " ,")"\n'
                f"exit {1 if confirm is None else 0}\n",
                encoding="utf-8",
            )
            benchstat.chmod(0o755)
            process = subprocess.run(
                ["bash", "--noprofile", "--norc", "-e", "-o", "pipefail", "-c", command],
                cwd=work,
                env={**os.environ, "PATH": f"{work}{os.pathsep}{os.environ['PATH']}"},
                capture_output=True, text=True, check=False,
            )
            comparison = (work / "bench-comparison.txt").read_text(encoding="utf-8")
        return process, comparison

    def test_a_shard_declared_empty_has_nothing_to_compare(self) -> None:
        process, comparison = self.run_compare("selection=affected\nshard=2\npackages=\n")
        self.assertEqual(process.returncode, 0, process.stdout + process.stderr)
        self.assertIn("nothing to compare", process.stdout)
        self.assertIn("nothing to compare", comparison)
        self.assertNotIn("No significant", process.stdout)

    def test_every_other_empty_comparison_is_refused(self) -> None:
        cases = {
            "packages were selected": ("selection=affected\npackages=./internal/api/\n", ""),
            "not an affected selection": ("selection=all (module files changed)\npackages=\n", ""),
            "no metadata": (None, ""),
            "samples beside the declaration": (
                "selection=affected\npackages=\n",
                "BenchmarkExample-4 1 100 ns/op\n",
            ),
        }
        for name, (metadata, results) in cases.items():
            with self.subTest(name):
                process, _ = self.run_compare(metadata, results=results)
                self.assertEqual(process.returncode, 1, process.stdout + process.stderr)
                self.assertIn("BENCHMARK EVIDENCE INSUFFICIENT", process.stdout)
                self.assertNotIn("nothing to compare", process.stdout)

    def test_a_measured_shard_is_still_judged(self) -> None:
        metadata = "selection=affected\npackages=./internal/api/\n"
        samples = "BenchmarkExample-4 1 100 ns/op\n"
        process, _ = self.run_compare(
            metadata, results=samples,
            table="Example-4  100.0n ± 1%  105.0n ± 1%  +5.00% (p=0.001 n=10)\n",
        )
        self.assertEqual(process.returncode, 0, process.stdout + process.stderr)
        self.assertIn("No significant benchmark regressions", process.stdout)
        self.assertNotIn("second set:", process.stdout)

    def test_a_flagged_row_fails_only_when_a_complete_second_set_agrees(self) -> None:
        metadata = "selection=affected\npackages=./internal/api/\n"
        samples = "BenchmarkExample-4 1 100 ns/op\n"
        header = "pkg: example.test/internal/api\n          │ sec/op │ sec/op vs base │\n"
        slow = header + "Example-4  100.0n ± 1%  111.0n ± 1%  +11.00% (p=0.001 n=10)\n"
        for name, confirm, expected, text in [
            ("both sets", slow, 1, "in both independent sets"),
            ("noise", header + "Example-4  100.0n ± 1%  101.0n ± 1%  ~ (p=0.300 n=10)\n", 0, "not confirmed"),
            ("collection failed", None, 1, "BENCHMARKS FLAGGED BY THE FIRST SET"),
            ("empty", "", 1, "BENCHMARK EVIDENCE INSUFFICIENT"),
            ("row lost", header + "Other-4  100.0n ± 1%  101.0n ± 1%  ~ (p=0.300 n=10)\n", 1, "missing from the confirmation"),
        ]:
            with self.subTest(name):
                process, comparison = self.run_compare(metadata, results=samples, table=slow, confirm=confirm)
                self.assertEqual(process.returncode, expected, process.stdout + process.stderr)
                self.assertIn("second set: sec/op Example-4", process.stdout)
                self.assertIn(text, process.stdout)
                self.assertEqual(comparison, slow)

    def test_incomplete_first_evidence_is_final(self) -> None:
        process, _ = self.run_compare(
            "selection=affected\npackages=./internal/api/\n",
            results="BenchmarkExample-4 1 100 ns/op\n",
            table="Example-4  100.0n ± 1%  111.0n ± 1%  +11.00% (p=0.001 n=10)\nLost-4  100.0n ± 1%\n",
            confirm="Example-4  100.0n ± 1%  101.0n ± 1%  ~ (p=0.300 n=10)\n",
        )
        self.assertEqual(process.returncode, 1, process.stdout + process.stderr)
        self.assertIn("BENCHMARK EVIDENCE INSUFFICIENT", process.stdout)
        self.assertNotIn("second set:", process.stdout)

    def test_undefined_percentage_with_complete_measurements_respects_metric_direction(self) -> None:
        metadata = "selection=affected\npackages=./internal/api/\n"
        samples = "BenchmarkExample-4 1 100 ns/op\n"
        # Benchstat's B/op row from Pulse CI: both medians and ten samples
        # exist, but the relative change from zero cannot be calculated.
        for unit, pvalue, expected in [("B/op", "0.033", 1), ("B/s", "0.033", 0), ("B/op", "0.050", 0)]:
            with self.subTest(unit=unit, pvalue=pvalue):
                row = f"Example-4  0.000 ± 0%  8.000 ± ?  ? (p={pvalue} n=10)"
                table = f"          │ {unit} │ {unit} vs base │\n{row}\n"
                process, comparison = self.run_compare(metadata, results=samples, table=table)
                self.assertEqual(process.returncode, expected, process.stdout + process.stderr)
                self.assertEqual(comparison, table)
                self.assertNotIn("BENCHMARK EVIDENCE INSUFFICIENT", process.stdout)
                if expected:
                    self.assertIn("BENCHMARKS FLAGGED BY THE FIRST SET", process.stdout)
                    self.assertIn(f"[{unit}] {row} (zero baseline; percent change undefined)", process.stdout)
                else:
                    self.assertIn("No significant benchmark regressions", process.stdout)

    def test_undefined_percentage_still_needs_two_valid_sampled_medians(self) -> None:
        metadata = "selection=affected\npackages=./internal/api/\n"
        samples = "BenchmarkExample-4 1 100 ns/op\n"
        for row, diagnostic in [
            ("0.000 ± 0%  8.000 ± ?  ? (p=0.033 n1=10 n2=9)", "Under-sampled benchmark"),
            ("0.000 ± 0%  8.000 ± ?  ? (p=1.033 n=10)", "Invalid p-value"),
            ("1.000 ± 0%  8.000 ± ?  ? (p=0.033 n=10)", "Cannot determine direction"),
            ("0.000 ± 0%  0.000 ± ?  ? (p=0.033 n=10)", "Cannot determine direction"),
            ("0.000 ± 0%        ± ?  ? (p=0.033 n=10)", "Cannot determine direction"),
            ("0.000 ± 0%             ? (p=0.033 n=10)", "Unpaired or malformed"),
        ]:
            with self.subTest(row=row):
                table = f"Example-4  {row}\n"
                process, _ = self.run_compare(metadata, results=samples, table=table)
                self.assertEqual(process.returncode, 1, process.stdout + process.stderr)
                self.assertIn("BENCHMARK EVIDENCE INSUFFICIENT", process.stdout)
                self.assertIn(diagnostic, process.stdout)
                self.assertNotIn("No significant benchmark regressions", process.stdout)

    def test_delta_is_not_read_from_the_benchmark_label(self) -> None:
        metadata = "selection=affected\npackages=./internal/api/\n"
        samples = "BenchmarkExample-4 1 100 ns/op\n"
        for label, new, delta, expected in [
            ("Example/+50%-4", 100, "~", 0),
            ("Example/+50%-4", 105, "+5.00%", 0),
            ("Example/-50%-4", 111, "+11.00%", 1),
        ]:
            with self.subTest(label=label, delta=delta):
                table = f"{label}  100.0n ± 0%  {new}.0n ± 1%  {delta} (p=0.001 n=10)\n"
                process, _ = self.run_compare(metadata, results=samples, table=table)
                self.assertEqual(process.returncode, expected, process.stdout + process.stderr)
                self.assertNotIn("BENCHMARK EVIDENCE INSUFFICIENT", process.stdout)


if __name__ == "__main__":
    unittest.main()
