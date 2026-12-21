#!/usr/bin/env python3
"""Run independent read-only governance checks concurrently with deterministic output.

Reads a manifest of `<label> :: <command>` lines (from stdin or `--manifest`),
executes each command with `shell=False` across a bounded worker pool, captures
complete combined stdout/stderr per check, prints every check's output in
declared order, and fails closed if any check exits non-zero.
"""

from __future__ import annotations

import argparse
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass
import os
from pathlib import Path
import shlex
import shutil
import subprocess
import sys
import tempfile
import time


SEPARATOR = " :: "


@dataclass(frozen=True)
class CheckSpec:
    label: str
    argv: tuple[str, ...]


@dataclass
class CheckResult:
    spec: CheckSpec
    returncode: int
    duration_seconds: float
    log_path: Path
    error: str | None = None


def parse_manifest(text: str) -> list[CheckSpec]:
    specs: list[CheckSpec] = []
    seen_labels: set[str] = set()
    for lineno, raw_line in enumerate(text.splitlines(), start=1):
        line = raw_line.strip()
        if not line or line.startswith("#"):
            continue
        if SEPARATOR not in line:
            raise ValueError(f"manifest line {lineno} missing '{SEPARATOR}' separator: {raw_line!r}")
        raw_label, raw_command = line.split(SEPARATOR, 1)
        label = raw_label.strip()
        command = raw_command.strip()
        if not label:
            raise ValueError(f"manifest line {lineno} has an empty check label")
        if label in seen_labels:
            raise ValueError(f"manifest line {lineno} duplicates check label {label!r}")
        if not command:
            raise ValueError(f"manifest line {lineno} has an empty command for {label!r}")
        try:
            argv = tuple(shlex.split(command))
        except ValueError as exc:
            raise ValueError(f"manifest line {lineno} has invalid command quoting for {label!r}: {exc}") from exc
        if not argv:
            raise ValueError(f"manifest line {lineno} parsed to empty argv for {label!r}")
        seen_labels.add(label)
        specs.append(CheckSpec(label=label, argv=argv))
    if not specs:
        raise ValueError("manifest contains no checks")
    return specs


def _run_one(spec: CheckSpec, log_path: Path, cwd: Path | None) -> CheckResult:
    started = time.monotonic()
    with log_path.open("w", encoding="utf-8") as log_file:
        try:
            proc = subprocess.run(
                spec.argv,
                cwd=cwd,
                stdout=log_file,
                stderr=subprocess.STDOUT,
                text=True,
                check=False,
            )
            returncode = proc.returncode
            error = None
        except OSError as exc:
            log_file.write(f"Failed to execute {spec.argv[0]}: {exc}\n")
            returncode = 127
            error = str(exc)
    return CheckResult(
        spec=spec,
        returncode=returncode,
        duration_seconds=time.monotonic() - started,
        log_path=log_path,
        error=error,
    )


def run_checks(
    specs: list[CheckSpec],
    *,
    jobs: int,
    cwd: Path | None = None,
    stdout=None,
    stderr=None,
) -> int:
    if jobs < 1:
        raise ValueError("--jobs must be a positive integer")
    out = sys.stdout if stdout is None else stdout
    err = sys.stderr if stderr is None else stderr
    worker_count = min(jobs, len(specs))
    wall_start = time.monotonic()

    with tempfile.TemporaryDirectory(prefix="pulse-parallel-checks-") as tmpdir:
        tmp_root = Path(tmpdir)
        futures = []
        with ThreadPoolExecutor(max_workers=worker_count) as executor:
            for idx, spec in enumerate(specs):
                log_path = tmp_root / f"{idx:03d}.log"
                futures.append(executor.submit(_run_one, spec, log_path, cwd))
            results = [future.result() for future in futures]

        wall_seconds = time.monotonic() - wall_start
        serial_seconds = sum(result.duration_seconds for result in results)
        failed: list[CheckResult] = []

        for result in results:
            status = "PASS" if result.returncode == 0 else f"FAIL (exit {result.returncode})"
            print(f"::group::{status} {result.spec.label} ({result.duration_seconds:.1f}s)", file=out)
            with result.log_path.open("r", encoding="utf-8", errors="replace") as log_file:
                shutil.copyfileobj(log_file, out)
            print("::endgroup::", file=out)
            out.flush()
            if result.returncode != 0:
                failed.append(result)

        passed = len(results) - len(failed)
        print(
            f"Parallel checks: {passed}/{len(results)} passed in {wall_seconds:.1f}s "
            f"(serial sum {serial_seconds:.1f}s, jobs={worker_count})",
            file=out,
        )
        out.flush()

        if failed:
            print("Failed checks:", file=err)
            for result in failed:
                print(
                    f"  - {result.spec.label} (exit {result.returncode}, {result.duration_seconds:.1f}s)",
                    file=err,
                )
            err.flush()
            return 1
        return 0


def default_jobs() -> int:
    return max(1, min(4, os.cpu_count() or 1))


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--jobs",
        type=int,
        default=default_jobs(),
        help="Maximum concurrent checks (default: min(4, cpu_count)).",
    )
    parser.add_argument(
        "--manifest",
        type=Path,
        default=None,
        help="Optional manifest file path; reads stdin when omitted.",
    )
    args = parser.parse_args(argv)
    if args.jobs < 1:
        print("--jobs must be a positive integer", file=sys.stderr)
        return 2
    manifest_text = (
        args.manifest.read_text(encoding="utf-8")
        if args.manifest is not None
        else sys.stdin.read()
    )
    try:
        specs = parse_manifest(manifest_text)
    except ValueError as exc:
        print(f"Invalid check manifest: {exc}", file=sys.stderr)
        return 2
    return run_checks(specs, jobs=args.jobs)


if __name__ == "__main__":
    raise SystemExit(main())
