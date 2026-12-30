#!/usr/bin/env python3
"""Share four package slots between source-listed slices and ordinary packages.

The old recipe reserved two ordinary package workers even after both slow
slices finished. A single queue releases those slots without adding jobs or
increasing the four-binary envelope. Timing weights schedule, never select,
the source-derived ordinary package inventory.
"""

from __future__ import annotations

import argparse
from concurrent.futures import ThreadPoolExecutor, as_completed
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import threading
import time


ROOT = Path(__file__).resolve().parents[2]
MODULE = "github.com/rcourtman/pulse-go-rewrite/"
SLICED = ("internal/monitoring", "scripts/installtests")
FOUR_WAY_EXTRA_SLICED = ("internal/notifications", "pkg/metrics")
ALL_SLICED = (*SLICED, *FOUR_WAY_EXTRA_SLICED)
# Cross-pair 4-way package slices across rest-0..3 so the heavy pkg/metrics
# tail (TestTimeBlockChartsMatchResourceLayout in slice 3/4) and heavy
# scripts/installtests slices do not stack onto rest-3 alongside monitoring 3/4.
# Every tuple is a bijection of (0, 1, 2, 3), preserving exact 1x coverage.
FOUR_WAY_SLICE_INDEX = {
    "internal/monitoring": (0, 1, 2, 3),
    "scripts/installtests": (3, 2, 1, 0),
    "internal/notifications": (0, 1, 2, 3),
    "pkg/metrics": (3, 0, 1, 2),
}
SLOTS = 4


def sliced_packages(count: int = 2) -> tuple[str, ...]:
    """Return the slow packages sliced across `count` rest shards.

    Keep 2-way (release/patch stdin) and 3-way partitions on `SLICED` so
    stable-patch callers and source contracts stay unchanged, while 4-way
    `--from-source` runs also slice `internal/notifications` and `pkg/metrics`.
    """
    return ALL_SLICED if count == 4 else SLICED


def slice_index(package: str, index: int, count: int) -> int:
    """Map a rest shard index to its per-package slice index."""
    if count == 4 and package in FOUR_WAY_SLICE_INDEX:
        return FOUR_WAY_SLICE_INDEX[package][index]
    return index
LEADING_SINGLE_PACKAGES = 2
COMPILE_BATCH_SIZE = 8
ORDINARY_COMMAND = "go test -race -timeout 50m $pkgs"
RECORDER = ROOT / ".github/scripts/record-internal-api-test-seconds.py"

_TEST2JSON_LOCK = threading.Lock()
_TEST2JSON_CACHE: dict[tuple[str, str], str | None] = {}


def test2json_command(name: str, env: dict) -> list[str]:
    """Resolve <GOROOT>/pkg/tool/*/test2json once per toolchain env to skip `go tool` startup."""
    key = (env.get("PATH", ""), env.get("GOROOT", ""))
    with _TEST2JSON_LOCK:
        cached = _TEST2JSON_CACHE.get(key, False)
    if cached is False:
        resolved: str | None = None
        go_bin = shutil.which("go", path=env.get("PATH"))
        if go_bin:
            try:
                real_go = Path(go_bin).resolve()
                if real_go.parent.name == "bin":
                    tool_root = real_go.parent.parent / "pkg" / "tool"
                    if tool_root.is_dir():
                        candidates = sorted(
                            p for p in tool_root.glob("*/test2json")
                            if p.is_file() and os.access(p, os.X_OK)
                        )
                        if len(candidates) == 1:
                            resolved = str(candidates[0])
            except OSError:
                resolved = None
        with _TEST2JSON_LOCK:
            _TEST2JSON_CACHE[key] = resolved
        cached = resolved
    if cached:
        return [cached, "-t", "-p", name]
    return ["go", "tool", "test2json", "-t", "-p", name]


def _partition_linear_batches(packages: list[str], batch_size: int) -> list[list[str]]:
    batches: list[list[str]] = []
    current: list[str] = []
    seen_basenames: set[str] = set()
    for pkg in packages:
        basename = pkg.rsplit("/", 1)[-1]
        if current and (len(current) >= batch_size or basename in seen_basenames):
            batches.append(current)
            current = []
            seen_basenames = set()
        current.append(pkg)
        seen_basenames.add(basename)
    if current:
        batches.append(current)
    return [batch for batch in batches if len(batch) >= 2]


def partition_compile_batches(packages: list[str],
                              batch_size: int = COMPILE_BATCH_SIZE,
                              *, lanes: int = 1) -> list[list[str]]:
    """Group ordinary packages into collision-free batches for `go test -c -o dir/`.

    When `lanes > 1`, packages are striped round-robin across up to
    `min(lanes, len(packages) // 2)` independent lanes before batching so
    adjacent queue items land in distinct batches and all worker slots can
    compile concurrently under `-p=1` without convoying on one batch lock.
    """
    if batch_size < 2 or len(packages) < 2:
        return []
    effective_lanes = min(max(1, lanes), len(packages) // 2)
    if effective_lanes <= 1:
        return _partition_linear_batches(packages, batch_size)
    batches: list[list[str]] = []
    for lane in range(effective_lanes):
        batches.extend(_partition_linear_batches(packages[lane::effective_lanes], batch_size))
    return batches


def compile_ordinary(output: str, packages: list[str], env: dict) -> subprocess.CompletedProcess:
    # Unlike plain go test, -c links DWARF for a debugger. These binaries
    # live only for discovery and execution. Keep symbols and any explicit
    # linker settings, and don't pass our linker option on to nested builds.
    flags = [] if "-ldflags" in env.get("GOFLAGS", "") else ["-ldflags=-w"]
    return subprocess.run(
        ["go", "test", "-race", "-json=false", "-c", *flags, "-o", output, *packages],
        cwd=ROOT, env=env, capture_output=True, text=True,
    )


class _CompileBatch:
    def __init__(self, batch_id: int, packages: list[str], root: Path) -> None:
        self.batch_id = batch_id
        self.packages = packages
        self.directory = root / f"batch-{batch_id}"
        self.lock = threading.Lock()
        self.done = False
        self.ok = False
        self.binaries: dict[str, Path | None] = {}


class BatchCompiler:
    """Lazily precompile collision-free ordinary package batches in one `go test -c` call.

    If a batch compile fails, every package in that batch falls back to the
    single-package compile path so passing siblings still run and failing
    packages retain exact per-package diagnostics.
    """

    def __init__(self, packages: list[str], root: Path, *,
                 leading_single: int = LEADING_SINGLE_PACKAGES,
                 batch_size: int = COMPILE_BATCH_SIZE,
                 lanes: int = SLOTS) -> None:
        self._batches: dict[str, _CompileBatch] = {}
        tail = packages[leading_single:] if leading_single > 0 else list(packages)
        for batch_id, group in enumerate(partition_compile_batches(tail, batch_size, lanes=lanes)):
            batch = _CompileBatch(batch_id, group, root)
            for pkg in group:
                self._batches[pkg] = batch

    def acquire(self, name: str, env: dict) -> tuple[str | None, Path | None]:
        batch = self._batches.get(name)
        if batch is None:
            return None, None
        with batch.lock:
            if not batch.done:
                batch.directory.mkdir(parents=True, exist_ok=True)
                batch_env = {k: v for k, v in env.items() if k != "pkgs"}
                compiled = compile_ordinary(str(batch.directory) + os.sep, batch.packages, batch_env)
                if compiled.returncode == 0:
                    for pkg in batch.packages:
                        candidate = batch.directory / (pkg.rsplit("/", 1)[-1] + ".test")
                        batch.binaries[pkg] = candidate if candidate.is_file() else None
                    batch.ok = True
                else:
                    shutil.rmtree(batch.directory, ignore_errors=True)
                    batch.ok = False
                batch.done = True
            if not batch.ok:
                return None, None
            binary = batch.binaries.get(name)
            return ("binary", binary) if binary is not None else ("empty", None)


def empty_package_coverage(stream, name: str, output: Path) -> int:
    """Verify a zero-root listing's package result without inventing a test.

    The shared shard recorder deliberately rejects empty selections. Keep its
    contract unchanged (including on stable patches) and admit only this exact
    package's zero-test JSON stream with one start and one terminal event.
    """
    terminal = None
    start_count = terminal_count = invalid = 0
    for raw in stream:
        try:
            event = json.loads(raw)
        except ValueError:
            event = None
        if (not isinstance(event, dict) or event.get("Package") != name or
                event.get("Test", "") != "" or terminal_count or
                event.get("Action") not in ("start", "output", "pass", "skip")):
            invalid += 1
        elif event["Action"] == "start":
            start_count += 1
            if start_count != 1:
                invalid += 1
        elif start_count != 1:
            # A retained tail is not the whole zero-root execution. In
            # particular, a successful terminal event alone proves no start.
            invalid += 1
        if not isinstance(event, dict):
            print(raw, end="", flush=True)
            continue
        text = event.get("Output", "")
        if isinstance(text, str):
            print(text, end="", flush=True)
        else:
            invalid += 1
        if event.get("Action") in ("pass", "skip", "fail") and not event.get("Test"):
            terminal = event["Action"]
            terminal_count += 1
    complete = start_count == terminal_count == 1 and invalid == 0
    exit_code = 0 if complete and terminal in ("pass", "skip") else 1
    (output / "empty-coverage.json").write_text(json.dumps({
        "listed_roots": 0, "package_terminal_action": terminal,
        "package_start_count": start_count, "package_terminal_count": terminal_count,
        "invalid_event_count": invalid,
        "coverage_exit": exit_code,
    }, indent=2) + "\n")
    if exit_code:
        print("Empty ordinary package evidence is incomplete or inconsistent.", file=sys.stderr)
    return exit_code


def package_dir(name: str, env: dict) -> Path:
    if name.startswith(MODULE):
        candidate = ROOT / name.removeprefix(MODULE)
        return candidate if candidate.is_dir() else ROOT
    result = subprocess.run(
        ["go", "list", "-f", "{{.Dir}}", name],
        cwd=ROOT, env=env, capture_output=True, text=True,
    )
    if result.returncode == 0:
        directory = Path(result.stdout.strip())
        if directory.is_dir():
            return directory
    return ROOT


def ordinary_execution(name: str, command: list[str], env: dict,
                       output: Path, *,
                       prebuilt_status: str | None = None,
                       prebuilt_binary: Path | None = None) -> dict:
    """Require the listed roots, not just a successful Go driver exit.

    A TestMain/helper can return zero without calling m.Run. Go then reports a
    successful package even though listed tests never ran. Use the same recorder
    as the sliced packages, preserving explicit skips and original Go exits.
    Compile and link the race test binary once with `go test -race -c`, then
    reuse that exact binary for both root discovery (`-test.list=.`) and
    JSON-recorded execution (`test2json`). Empty packages (no test files)
    produce no binary and fall through to the zero-test Go JSON stream.
    """
    output.mkdir(parents=True, exist_ok=True)
    # Discovery runs the compiled race binary only to enumerate roots. Don't
    # spend the race runtime's default one-second exit delay on discovery, and
    # leave the test execution environment's GORACE untouched.
    listing_env = {**env, "GORACE": (env.get("GORACE", "") + " atexit_sleep_ms=0").strip()}

    def run_empty_package() -> dict:
        # Package has no test files; Go links nothing for it. Keep the
        # real Go JSON stream so empty_package_coverage verifies the exact
        # start/skip sequence.
        selection = output / "listed.tests"
        selection.write_text("")
        runtime_env = {**env, "GOFLAGS": env["GOFLAGS"] + " -json=true"}
        with subprocess.Popen(command, cwd=ROOT, env=runtime_env, stdout=subprocess.PIPE,
                              stderr=subprocess.STDOUT, text=True) as process:
            try:
                coverage_exit = empty_package_coverage(process.stdout, name, output)
            except OSError as error:
                print(f"Ordinary coverage collection failed: {error}", file=sys.stderr)
                coverage_exit = None
            finally:
                process.stdout.close()
                test_exit = process.wait()
        return {"started": True, "exit": test_exit, "listing_exit": 0,
                "coverage_exit": coverage_exit, "listed_roots": 0}

    def run_compiled_binary(binary: Path) -> dict:
        pkg_dir = package_dir(name, env)
        listing = subprocess.run([str(binary), "-test.list=."],
                                 cwd=pkg_dir, env=listing_env, capture_output=True, text=True)
        if listing.returncode:
            sys.stdout.write(listing.stdout)
            sys.stderr.write(listing.stderr)
            return {"started": False, "exit": None, "listing_exit": listing.returncode,
                    "coverage_exit": None}
        names = [line for line in listing.stdout.splitlines()
                 if line.startswith(("Test", "Fuzz", "Example")) and line.isidentifier()]
        if len(names) != len(set(names)):
            print("Ordinary package listing repeats roots; no runtime tests started.", file=sys.stderr)
            return {"started": False, "exit": None, "listing_exit": 0, "coverage_exit": 2}
        selection = output / "listed.tests"
        selection.write_text("".join(test + "\n" for test in names))
        recorder = [sys.executable, str(RECORDER), str(output / "timings.txt"), str(selection), name]
        # Run the compiled test binary directly and pipe its output into
        # `test2json -t -p <pkg>` (stdin mode) rather than spawning the
        # binary as a child of `test2json`. Go's `cmd/test2json` ignores SIGINT
        # before execing a child command, which leaks SIG_IGN to tests and their
        # non-interactive shell subprocesses.
        binary_command = [str(binary), "-test.paniconexit0", "-test.v=test2json",
                          "-test.timeout=50m"]
        converter_command = test2json_command(name, env)
        with subprocess.Popen(binary_command, cwd=pkg_dir, env=env,
                              stdout=subprocess.PIPE, stderr=subprocess.STDOUT) as process:
            converter_exit = None
            try:
                with subprocess.Popen(converter_command, cwd=ROOT, env=env,
                                      stdin=process.stdout, stdout=subprocess.PIPE,
                                      stderr=subprocess.STDOUT, text=True) as converter:
                    process.stdout.close()
                    try:
                        coverage_exit = (subprocess.run(recorder, cwd=ROOT, stdin=converter.stdout).returncode
                                         if names else empty_package_coverage(converter.stdout, name, output))
                    except OSError as error:
                        # Runtime already started. A failed recorder/read/write must not
                        # be misreported as a Go process that never launched.
                        print(f"Ordinary coverage collection failed: {error}", file=sys.stderr)
                        coverage_exit = None
                    finally:
                        converter.stdout.close()
                        converter_exit = converter.wait()
            except OSError as error:
                print(f"Ordinary coverage collection failed: {error}", file=sys.stderr)
                coverage_exit = None
            finally:
                if not process.stdout.closed:
                    process.stdout.close()
                test_exit = process.wait()
        if test_exit == 0 and converter_exit != 0:
            test_exit = converter_exit if converter_exit is not None else 1
        return {"started": True, "exit": test_exit, "listing_exit": 0,
                "coverage_exit": coverage_exit, "listed_roots": len(names)}

    if prebuilt_status == "empty":
        return run_empty_package()
    if prebuilt_status == "binary" and prebuilt_binary is not None:
        try:
            return run_compiled_binary(prebuilt_binary)
        finally:
            prebuilt_binary.unlink(missing_ok=True)
    with tempfile.TemporaryDirectory(prefix="go-ordinary-bin-") as bin_dir:
        binary = Path(bin_dir) / (name.rsplit("/", 1)[-1] + ".test")
        compiled = compile_ordinary(str(binary), [name], env)
        if compiled.returncode:
            sys.stdout.write(compiled.stdout)
            sys.stderr.write(compiled.stderr)
            return {"started": False, "exit": None, "listing_exit": compiled.returncode,
                    "coverage_exit": None}
        if not binary.is_file():
            return run_empty_package()
        return run_compiled_binary(binary)


def ordinary_packages(index: int, count: int = 2) -> list[str]:
    listing = subprocess.run(["go", "list", "./..."], cwd=ROOT,
                             capture_output=True, text=True, check=True)
    packages = listing.stdout.splitlines()
    sliced = sliced_packages(count)
    required = {MODULE + name for name in (*sliced, "internal/api")}
    if (not required.issubset(packages) or len(packages) != len(set(packages))
            or any(not name.startswith(MODULE) for name in packages)):
        raise ValueError("incomplete, duplicate or foreign source package inventory")
    ordinary = [name for name in packages if name not in required]
    selection = subprocess.run(
        [sys.executable, str(ROOT / ".github/scripts/select-go-package-shard.py"),
         str(ROOT / ".github/scripts/go-package-test-seconds.txt"), str(count), str(index)],
        cwd=ROOT, input="\n".join(ordinary) + "\n",
        capture_output=True, text=True, check=True)
    selected = selection.stdout.splitlines()
    if (not selected or len(selected) != len(set(selected))
            or not set(selected).issubset(ordinary)):
        raise ValueError("empty or invalid ordinary package shard")
    return selected


def tasks(packages: list[str], index: int, output: Path,
          ordinary_command: str, count: int = 2) -> list[tuple[str, list[str]]]:
    sliced = [(name, [sys.executable, str(ROOT / "scripts/release_control/run_go_package_slice.py"),
                      "--package", name, "--index", str(slice_index(name, index, count)),
                      "--count", str(count), "--output", str(output / name.rsplit("/", 1)[-1])])
              for name in sliced_packages(count)]
    # One package per lease. -p=1 bounds its compiler as well as its binary;
    # GOMAXPROCS=2 still bounds each binary, exactly as in the previous recipe.
    # A completed slice can immediately admit another ordinary package.
    return sliced + [(name, ["bash", "-euo", "pipefail", "-c", ordinary_command])
                     for name in packages]


def run_task(task: tuple[str, list[str]], output: Path | None = None,
             batch_compiler: BatchCompiler | None = None) -> dict:
    name, command = task
    start = time.monotonic()
    try:
        env = dict(os.environ)
        if name not in ALL_SLICED:
            env["pkgs"] = name
            # Keep the bounded compiler assignment compatible with frozen
            # source contracts when main's controls are copied to patches.
            env["GOFLAGS"] = env.get("GOFLAGS", "") + " -p=1"
            # Reuse compiled objects, never an earlier test verdict. Go's
            # result cache cannot see fixture bytes read by shell children.
            # Append after ambient flags so even -count=0 cannot omit tests.
            env["GOFLAGS"] += " -count=1"
            # This worker owns complete ordinary test execution, not ambient
            # selections, listing, wrappers or fuzz sessions. Empty selectors
            # restore Go's unfiltered defaults; compiler/module flags survive.
            # Keep fail-fast off so a failed root cannot hide later assertions.
            env["GOFLAGS"] += " -run= -skip= -list= -exec= -fuzz= -short=false -failfast=false"
            # Build-only and dry-run modes can also return success without any
            # test execution. Keep these distinct from the compile-only gate.
            env["GOFLAGS"] += " -c=false -n=false"
        if name not in ALL_SLICED and command == ["bash", "-euo", "pipefail", "-c", ORDINARY_COMMAND]:
            prebuilt_kwargs: dict[str, object] = {}
            if batch_compiler is not None:
                status, binary = batch_compiler.acquire(name, env)
                if status is not None:
                    prebuilt_kwargs = {"prebuilt_status": status, "prebuilt_binary": binary}
            if output is None:
                # Direct callers get the same verification without retaining
                # fixture artifacts in the source checkout.
                with tempfile.TemporaryDirectory(prefix="ordinary-coverage-") as temporary:
                    observation = ordinary_execution(name, command, env, Path(temporary), **prebuilt_kwargs)
            else:
                observation = ordinary_execution(name, command, env, output / "ordinary" / name, **prebuilt_kwargs)
        else:
            result = subprocess.run(command, cwd=ROOT, env=env)
            observation = {"started": True, "exit": result.returncode}
    except OSError as error:
        print(f"Could not start backend package {name}: {error}", file=sys.stderr)
        # No process exit was observed. In particular, do not manufacture the
        # shell's command-not-found exit for a process that never started.
        observation = {"started": False, "exit": None, "start_error_errno": error.errno}
    return {"package": name, **observation,
            "seconds": round(time.monotonic() - start, 3)}


def retain_results(output: Path, index: int, planned: list[str], results: dict,
                   start: float, *, complete: bool = False) -> None:
    # Record only returned observations, in the original source order. A
    # planned/unobserved task is not evidence of execution or current liveness.
    receipt = {"schema_version": 1, "index": index, "slots": SLOTS,
               "planned_packages": planned, "collection_complete": complete,
               "unobserved_packages": [name for name in planned if name not in results],
               "tasks": [results[name] for name in planned if name in results],
               "seconds": round(time.monotonic() - start, 3)}
    # Readers and the existing always-run artifact upload must see either the
    # previous complete JSON snapshot or this one, never a truncated overwrite.
    temporary = None
    try:
        with tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", dir=output,
                                         prefix=".ordinary-packages-", delete=False) as stream:
            temporary = Path(stream.name)
            json.dump(receipt, stream, indent=2)
            stream.write("\n")
        temporary.replace(output / "ordinary-packages.json")
    finally:
        if temporary is not None:
            temporary.unlink(missing_ok=True)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--index", type=int, required=True)
    parser.add_argument("--count", type=int, choices=(2, 3, 4), default=2)
    parser.add_argument("--from-source", action="store_true",
                        help="Use the checked-out Go package inventory directly.")
    parser.add_argument("--output", type=Path, required=True)
    # Only the existing fixed Go recipe is supported, not arbitrary shell
    # input. Keeping it in the workflow also preserves stable-shipped source
    # contract tests when main's controls are copied to a mechanical patch.
    parser.add_argument("--ordinary-command", choices=(ORDINARY_COMMAND,), required=True)
    args = parser.parse_args()
    try:
        if not 0 <= args.index < args.count:
            raise ValueError("index outside backend partition count")
        packages = ordinary_packages(args.index, args.count)
        if not args.from_source and sys.stdin.read().splitlines() != packages:
            raise ValueError("supplied package order differs from the complete source selection")
    except (OSError, ValueError, subprocess.CalledProcessError) as error:
        print(f"Backend package admission failed: {error}", file=sys.stderr)
        if isinstance(error, subprocess.CalledProcessError):
            sys.stdout.write(error.stdout or "")
            sys.stderr.write(error.stderr or "")
        return 1
    args.output.mkdir(parents=True, exist_ok=True)
    print("Ordinary packages in this shard:\n" + "\n".join(packages), flush=True)
    start = time.monotonic()
    admitted = tasks(packages, args.index, args.output, args.ordinary_command, args.count)
    planned = [name for name, _ in admitted]
    observed = {}
    retain_results(args.output, args.index, planned, observed, start)
    # Drain every admitted task even when a sibling fails. Collect in completion
    # order so a slow first task cannot hide already returned results. Retained
    # snapshots still use source order, including the final legacy tasks list.
    with tempfile.TemporaryDirectory(prefix="go-ordinary-batches-") as batch_root:
        batch_compiler = BatchCompiler(packages, Path(batch_root))
        with ThreadPoolExecutor(max_workers=SLOTS) as pool:
            futures = {pool.submit(run_task, task, args.output, batch_compiler): task[0]
                       for task in admitted}
            for future in as_completed(futures):
                observed[futures[future]] = future.result()
                retain_results(args.output, args.index, planned, observed, start)
    retain_results(args.output, args.index, planned, observed, start, complete=True)
    # Keep the final ordered list and verdict recipe compatible with source
    # contracts on the current stable when these main controls are copied.
    results = [observed[name] for name in planned]
    return 0 if (all(result["exit"] == 0 for result in results) and
                 all(result.get("coverage_exit", 0) == 0 for result in results)) else 1


if __name__ == "__main__":
    raise SystemExit(main())
