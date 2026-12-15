"""Run isolated unittest modules across bounded worker processes when invoked directly.

Direct script execution (``python3 scripts/tests/test_*.py`` with no CLI flags
or test selectors) fans out discovered ``unittest.TestCase`` methods across a
bounded pool of forked worker processes so suites dominated by real timeout and
deadline waits do not sit idle serially on one smoke-shard slot.

Any explicit CLI argument (``-v``, ``-k``, class/method selectors, etc.)
delegates unchanged to ``unittest.main()``. Every discovered test must return
an explicit terminal result; worker crashes, missing results, subTest failures,
and unexpected successes all fail closed.
"""

from __future__ import annotations

from concurrent.futures import ProcessPoolExecutor
import multiprocessing
import os
import sys
import time
import unittest


DEFAULT_MAX_WORKERS = 6


def _discover_test_ids(module) -> list[str]:
    suite = unittest.defaultTestLoader.loadTestsFromModule(module)
    test_ids: list[str] = []
    seen: set[str] = set()

    def walk(node) -> None:
        if isinstance(node, unittest.TestSuite):
            for child in node:
                walk(child)
            return
        if not isinstance(node, unittest.TestCase):
            raise RuntimeError(f"Unsupported test object discovered: {node!r}")
        method_name = getattr(node, "_testMethodName", "")
        if not method_name or method_name == "runTest":
            # Includes unittest.loader._FailedTest wrappers.
            raise RuntimeError(f"Test discovery failed for {node.id()}: {node!r}")
        test_id = f"{node.__class__.__qualname__}.{method_name}"
        if test_id in seen:
            raise RuntimeError(f"Duplicate test id discovered: {test_id}")
        seen.add(test_id)
        test_ids.append(test_id)

    walk(suite)
    if not test_ids:
        raise RuntimeError(f"No unittest cases discovered in {module.__name__}")
    return test_ids


def _run_single_test(args: tuple[str, str]) -> dict:
    module_name, test_id = args
    module = sys.modules[module_name]
    suite = unittest.defaultTestLoader.loadTestsFromName(test_id, module)
    result = unittest.TestResult()
    suite.run(result)
    return {
        "test_id": test_id,
        "tests_run": result.testsRun,
        "failures": [(str(test), tb) for test, tb in result.failures],
        "errors": [(str(test), tb) for test, tb in result.errors],
        "skipped": [(str(test), reason) for test, reason in result.skipped],
        "expected_failures": [(str(test), tb) for test, tb in result.expectedFailures],
        "unexpected_successes": [str(test) for test in result.unexpectedSuccesses],
        "successful": result.wasSuccessful(),
    }


def _worker_count(test_count: int, max_workers: int | None) -> int:
    limit = DEFAULT_MAX_WORKERS if max_workers is None else max_workers
    cpus = os.cpu_count() or 2
    return max(1, min(limit, max(2, cpus), test_count))


def run_parallel_module_main(
    module_name: str,
    *,
    max_workers: int | None = None,
    argv: list[str] | None = None,
    stream=None,
) -> int:
    """Execute a unittest module in parallel when invoked without CLI arguments.

    Returns a process exit code (0 on complete success, 1 on any failure or
    incomplete execution). When explicit CLI arguments are supplied or POSIX
    fork is unavailable, delegates to ``unittest.main(exit=False)``.
    """
    effective_argv = sys.argv if argv is None else argv
    out = sys.stderr if stream is None else stream

    if len(effective_argv) > 1 or os.name != "posix":
        program = unittest.main(module=module_name, argv=effective_argv, exit=False)
        return 0 if program.result.wasSuccessful() else 1

    module = sys.modules[module_name]
    test_ids = _discover_test_ids(module)
    workers = _worker_count(len(test_ids), max_workers)
    if workers <= 1:
        program = unittest.main(module=module_name, argv=effective_argv, exit=False)
        return 0 if program.result.wasSuccessful() else 1

    started = time.monotonic()
    ctx = multiprocessing.get_context("fork")
    results_by_id: dict[str, dict] = {}
    pool_errors: list[tuple[str, str]] = []

    try:
        with ProcessPoolExecutor(max_workers=workers, mp_context=ctx) as pool:
            futures = [
                (test_id, pool.submit(_run_single_test, (module_name, test_id)))
                for test_id in test_ids
            ]
            for test_id, future in futures:
                try:
                    results_by_id[test_id] = future.result()
                except BaseException as exc:
                    pool_errors.append((test_id, f"{type(exc).__name__}: {exc}\n"))
    except BaseException as exc:
        pool_errors.append(("<pool>", f"{type(exc).__name__}: {exc}\n"))

    elapsed = time.monotonic() - started
    total_run = 0
    failures: list[tuple[str, str]] = []
    errors: list[tuple[str, str]] = list(pool_errors)
    skipped: list[tuple[str, str]] = []
    expected_failures: list[tuple[str, str]] = []
    unexpected_successes: list[str] = []
    all_successful = not pool_errors

    for test_id in test_ids:
        entry = results_by_id.get(test_id)
        if entry is None:
            all_successful = False
            if not any(label == test_id for label, _ in errors):
                errors.append((test_id, "Missing test result from worker process.\n"))
            continue
        total_run += entry["tests_run"]
        failures.extend(entry["failures"])
        errors.extend(entry["errors"])
        skipped.extend(entry["skipped"])
        expected_failures.extend(entry["expected_failures"])
        unexpected_successes.extend(entry["unexpected_successes"])
        if not entry["successful"] or entry["tests_run"] != 1:
            all_successful = False
            if entry["tests_run"] != 1 and not entry["failures"] and not entry["errors"]:
                errors.append(
                    (test_id, f"Expected 1 test execution, observed {entry['tests_run']}.\n")
                )

    if total_run != len(test_ids):
        all_successful = False

    for label, tb in errors:
        out.write("=" * 70 + "\n")
        out.write(f"ERROR: {label}\n")
        out.write("-" * 70 + "\n")
        out.write(tb)
        if not tb.endswith("\n"):
            out.write("\n")
    for label, tb in failures:
        out.write("=" * 70 + "\n")
        out.write(f"FAIL: {label}\n")
        out.write("-" * 70 + "\n")
        out.write(tb)
        if not tb.endswith("\n"):
            out.write("\n")
    for label in unexpected_successes:
        out.write("=" * 70 + "\n")
        out.write(f"UNEXPECTED SUCCESS: {label}\n")

    out.write("-" * 70 + "\n")
    out.write(f"Ran {total_run} {'test' if total_run == 1 else 'tests'} in {elapsed:.3f}s\n\n")

    details: list[str] = []
    if failures:
        details.append(f"failures={len(failures)}")
    if errors:
        details.append(f"errors={len(errors)}")
    if skipped:
        details.append(f"skipped={len(skipped)}")
    if expected_failures:
        details.append(f"expected failures={len(expected_failures)}")
    if unexpected_successes:
        details.append(f"unexpected successes={len(unexpected_successes)}")

    if all_successful:
        suffix = f" ({', '.join(details)})" if details else ""
        out.write(f"OK{suffix}\n")
        return 0

    suffix = f" ({', '.join(details)})" if details else ""
    out.write(f"FAILED{suffix}\n")
    return 1


def main_or_exit(module_name: str, *, max_workers: int | None = None) -> None:
    raise SystemExit(run_parallel_module_main(module_name, max_workers=max_workers))
