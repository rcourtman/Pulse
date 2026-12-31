#!/usr/bin/env python3
"""Run one exhaustive, order-preserving slice of a slow backend test package.

The two fixed packages have outgrown whole-package CI balancing. Source supplies
the test inventory; measured weights only move the contiguous boundary. Reuse
the API selector without changing source order, worker counts or test deadlines.
The existing JSON recorder checks every selected root's completion, including
explicit skips, and preserves failures and unfinished output.
"""

from __future__ import annotations

import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile


ROOT = Path(__file__).resolve().parents[2]
MODULE = "github.com/rcourtman/pulse-go-rewrite/"
PACKAGES = (
    "internal/monitoring",
    "scripts/installtests",
    "internal/notifications",
    "pkg/metrics",
)
RECORDER = ROOT / ".github/scripts/record-internal-api-test-seconds.py"
SELECTOR = ROOT / ".github/scripts/select-internal-api-shard.sh"
WEIGHTS = {
    package: ROOT / f"scripts/release_control/{package.rsplit('/', 1)[-1]}-test-seconds.txt"
    for package in PACKAGES
}
PR_WEIGHT_PREFIX = "# PR_WEIGHT "


def source_tests(output: str) -> list[str]:
    names = [line for line in output.splitlines()
             if line.startswith(("Test", "Fuzz", "Example")) and line.isidentifier()]
    if not names or len(set(names)) != len(names):
        raise ValueError("source listing is empty or repeats test names")
    return names


def select(names: list[str], index: int, weights: Path | None = None, count: int = 2) -> list[str]:
    if count not in (2, 3, 4) or not 0 <= index < count or len(names) < count:
        raise ValueError("invalid source size, slice count or index")
    if weights is None:
        return names[len(names) * index // count:len(names) * (index + 1) // count]
    # The same selector already keeps API tests in contiguous source order.
    # Ignore ambient overrides: both workers must use the committed weights
    # and the same default for new, renamed or unmeasured source tests.
    env = {key: value for key, value in os.environ.items() if key != "DEFAULT_WEIGHT"}
    pieces = []
    for part in range(count):
        result = subprocess.run(["bash", str(SELECTOR), str(weights), str(count), str(part)],
                                input="\n".join(names) + "\n", capture_output=True,
                                text=True, env=env, check=True)
        pieces.append(result.stdout.splitlines())
    if not all(pieces) or [name for piece in pieces for name in piece] != names:
        raise ValueError("weighted slices do not cover source order exactly once")
    return pieces[index]


def test_filter(names: list[str], selected: list[str]) -> list[str]:
    chosen = set(selected)
    others = [name for name in names if name not in chosen]
    pattern = lambda items: "^(" + "|".join(re.escape(name) for name in items) + ")$"
    run, skip = pattern(selected), pattern(others)
    flag, value = ("-skip", skip) if len(skip) < len(run) else ("-run", run)
    if len(value.encode()) > 120000:
        raise ValueError("slice filter exceeds the 120000-byte argument bound")
    # Never combine -run with -skip: Go recompiles the latter per test then.
    return [flag, value]


def binary_test_filter(filters: list[str]) -> list[str]:
    if len(filters) != 2 or filters[0] not in ("-run", "-skip"):
        raise ValueError(f"unexpected slice filter: {filters!r}")
    return [f"-test.{filters[0].lstrip('-')}", filters[1]]


def package_dir(package: str) -> Path:
    candidate = ROOT / package.removeprefix(MODULE).removeprefix("./")
    return candidate if candidate.is_dir() else ROOT


def select_for_package(names: list[str], index: int, package: str, count: int) -> tuple[list[str], str]:
    weights = WEIGHTS[package]
    if package != "internal/monitoring" or count != 3:
        return select(names, index, weights, count), "default"
    # The PR tail has a different balance from the two-way push/patch jobs.
    # The shared table's commented profile leaves the legacy schedule intact.
    lines = [line.removeprefix(PR_WEIGHT_PREFIX) for line in weights.read_text().splitlines()
             if line.startswith(PR_WEIGHT_PREFIX)]
    if not lines or not lines[0].startswith("DEFAULT_WEIGHT "):
        raise ValueError("three-way monitoring weights have no default")
    with tempfile.TemporaryDirectory(prefix="monitoring-pr-weights-") as temporary:
        profile = Path(temporary) / weights.name
        profile.write_text("\n".join(lines) + "\n")
        return select(names, index, profile, count), "three-way-pr"


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--package", choices=PACKAGES, required=True)
    parser.add_argument("--index", type=int, required=True)
    parser.add_argument("--count", type=int, choices=(2, 3, 4), default=2)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    package = "./" + args.package
    # Like ordinary packages, slices own runtime admission rather than inherit
    # a caller's selection, wrapper, short/fail-fast mode or compile-only run.
    # Append overrides instead of parsing GOFLAGS: retain quoted compiler and
    # module flags exactly. The command's one source-derived filter follows
    # these empty selectors; listing and execution must see the same universe.
    environment = dict(os.environ)
    environment["GOFLAGS"] = environment.get("GOFLAGS", "") + (
        " -run= -skip= -list= -exec= -fuzz= -short=false -failfast=false"
        " -c=false -n=false -bench= -shuffle=off")
    # Compile and link the race test binary once, then reuse that exact binary
    # for both root discovery (-test.list=.) and JSON-recorded execution
    # (go tool test2json). This avoids linking the full -race binary twice.
    with tempfile.TemporaryDirectory(prefix="go-slice-bin-") as bin_dir:
        binary = Path(bin_dir) / (args.package.rsplit("/", 1)[-1] + ".test")
        # Unlike plain go test, -c links DWARF for a debugger. These binaries
        # live only for discovery and execution. Keep symbols and any explicit
        # linker settings, and don't pass our linker option on to nested builds.
        linker_flags = [] if "-ldflags" in environment.get("GOFLAGS", "") else ["-ldflags=-w"]
        compiled = subprocess.run(
            ["go", "test", "-race", "-json=false", "-c", *linker_flags, "-o", str(binary), package],
            cwd=ROOT, env=environment, capture_output=True, text=True,
        )
        if compiled.returncode:
            sys.stdout.write(compiled.stdout)
            sys.stderr.write(compiled.stderr)
            return compiled.returncode
        if not binary.is_file():
            print(f"Backend slice compile produced no test binary for {package}.", file=sys.stderr)
            return 2
        pkg_dir = package_dir(args.package)
        listing_env = {**environment, "GORACE": (environment.get("GORACE", "") + " atexit_sleep_ms=0").strip()}
        listing = subprocess.run([str(binary), "-test.list=."],
                                 cwd=pkg_dir, env=listing_env, capture_output=True, text=True)
        if listing.returncode:
            sys.stdout.write(listing.stdout)
            sys.stderr.write(listing.stderr)
            return listing.returncode
        try:
            names = source_tests(listing.stdout)
            selected, weight_profile = select_for_package(names, args.index, args.package, args.count)
            filters = test_filter(names, selected)
            binary_filters = binary_test_filter(filters)
        except (OSError, ValueError, subprocess.CalledProcessError) as error:
            print(f"Backend slice selection failed: {error}", file=sys.stderr)
            if isinstance(error, subprocess.CalledProcessError):
                sys.stdout.write(error.stdout or "")
                sys.stderr.write(error.stderr or "")
            return 2
        (args.output / "listed.tests").write_text("\n".join(names) + "\n")
        selection = args.output / "selected.tests"
        selection.write_text("\n".join(selected) + "\n")
        # Run the compiled test binary directly and pipe its output into
        # `go tool test2json -t -p <pkg>` (stdin mode) rather than spawning the
        # binary as a child of `test2json`. Go's `cmd/test2json` ignores SIGINT
        # before execing a child command, which leaks SIG_IGN to tests and their
        # non-interactive shell subprocesses (breaking SIGINT trap tests).
        binary_command = [str(binary), "-test.paniconexit0", "-test.v=test2json",
                          "-test.timeout=50m", *binary_filters]
        converter_command = ["go", "tool", "test2json", "-t", "-p", MODULE + args.package]
        print(f"{args.package} slice {args.index}/{args.count}: {len(selected)} of {len(names)} roots "
              f"({selected[0]} .. {selected[-1]})", flush=True)
        with subprocess.Popen(binary_command, cwd=pkg_dir, env=environment,
                              stdout=subprocess.PIPE, stderr=subprocess.STDOUT) as process:
            converter_exit = None
            try:
                with subprocess.Popen(converter_command, cwd=ROOT, env=environment,
                                      stdin=process.stdout, stdout=subprocess.PIPE,
                                      stderr=subprocess.STDOUT) as converter:
                    process.stdout.close()
                    try:
                        recorded = subprocess.run(
                            [sys.executable, str(RECORDER), str(args.output / "timings.txt"),
                             str(selection), MODULE + args.package],
                            stdin=converter.stdout, cwd=ROOT)
                    finally:
                        converter.stdout.close()
                        converter_exit = converter.wait()
            finally:
                if not process.stdout.closed:
                    process.stdout.close()
                test_exit = process.wait()
        if test_exit == 0 and converter_exit != 0:
            test_exit = converter_exit if converter_exit is not None else 1
    receipt = {"package": MODULE + args.package, "index": args.index, "count": args.count,
               "listed_roots": len(names), "selected_roots": len(selected),
               "weights": str(WEIGHTS[args.package].relative_to(ROOT)),
               "weight_profile": weight_profile,
               "test_exit": test_exit, "recorder_exit": recorded.returncode}
    (args.output / "receipt.json").write_text(json.dumps(receipt, indent=2) + "\n")
    print(json.dumps(receipt), flush=True)
    return 0 if test_exit == recorded.returncode == 0 else 1


if __name__ == "__main__":
    raise SystemExit(main())
