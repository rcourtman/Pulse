#!/usr/bin/env python3
"""Narrow inert precompilation to changed Go packages and their importers.

Keep early rejection of broken fixtures and API mismatches before backend
fan-out. Test-only changes compile only their own packages; added or modified
production Go files compile their packages plus every root-module package that
transitively imports them (in production or test code). All runtime/vet checks
remain required. Any incomplete, ambiguous, or non-narrowable source evidence
(and non-test `push` events that maintain the shared GOCACHE) retains `./...`.
"""

import argparse
from collections import defaultdict
import json
import os
from pathlib import Path, PurePosixPath
import re
import subprocess
import sys


COMMIT = re.compile(r"[0-9a-f]{40}")
HEADER = re.compile(rb":(000000|100644) 100644 ([0-9a-f]{40}) ([0-9a-f]{40}) ([AM])")
IGNORED_HEADER = re.compile(
    rb":(000000|100644|100755) (000000|100644|100755) ([0-9a-f]{40}) ([0-9a-f]{40}) ([AMD])"
)
TEST_PATH = re.compile(rb"(?:[A-Za-z0-9][A-Za-z0-9_.-]*/)*[A-Za-z0-9][A-Za-z0-9_]*_test\.go")
GO_PATH = re.compile(rb"(?:[A-Za-z0-9][A-Za-z0-9_.-]*/)*[A-Za-z0-9][A-Za-z0-9_]*\.go")
SAFE_REL_PACKAGE = re.compile(r"^\.$|^\./[A-Za-z0-9][A-Za-z0-9_.-]*(/[A-Za-z0-9][A-Za-z0-9_.-]*)*$")
GO_AFFECTING_SUFFIXES = (
    b".go", b".c", b".cc", b".cpp", b".h", b".hh", b".hpp", b".s", b".S", b".syso",
)
SAFE_NON_GO_PREFIXES = (
    b"docs/",
    b"frontend-modern/src/",
    b"frontend-modern/public/",
    b"frontend-modern/browser-verification/",
    b"frontend-modern/scripts/",
    b"tests/integration/",
)
SAFE_NON_GO_EXACT = frozenset({
    b"README.md",
    b"CHANGELOG.md",
    b"CONTRIBUTING.md",
    b"SECURITY.md",
    b"LICENSE",
    b".github/PULL_REQUEST_TEMPLATE.md",
    b"install.sh",
    b"scripts/install.sh",
    b"scripts/install.ps1",
    b"scripts/pulse-auto-update.sh",
})
SAFE_NON_GO_SCRIPT_TEST = re.compile(
    rb"scripts/tests/(?:test_[A-Za-z0-9_.-]+\.py|test-[A-Za-z0-9_.-]+\.sh)"
    rb"|scripts/installtests/[A-Za-z0-9_.-]+\.(?:py|ps1)"
    rb"|scripts/release_control/[A-Za-z0-9_.-]+_test\.py"
)
EMBEDDED_FRONTEND_FILES = frozenset({
    b"frontend-modern/src/utils/featureReleases.json",
})
FULL = ["./..."]


def _is_safe_non_go_path(path):
    if b"\n" in path or b"\r" in path or b".." in path.split(b"/"):
        return False
    if path in EMBEDDED_FRONTEND_FILES:
        return False
    name = path.rsplit(b"/", 1)[-1]
    if name in (b"go.mod", b"go.sum", b"go.work", b"go.work.sum"):
        return False
    if path.endswith(GO_AFFECTING_SUFFIXES):
        return False
    if path in SAFE_NON_GO_EXACT or path.startswith(SAFE_NON_GO_PREFIXES):
        return True
    if SAFE_NON_GO_SCRIPT_TEST.fullmatch(path):
        return True
    return False


def _validate_go_package_parent(path, files):
    parent = PurePosixPath(path.decode("ascii")).parent
    if any(part in ("vendor", "testdata") for part in parent.parts):
        return None
    # A nested module is not part of the root ./... contract. Do not infer
    # a new compiler/module invocation from a similarly named Go file.
    if any(str(ancestor / "go.mod").encode() in files
           for ancestor in (parent, *parent.parents) if str(ancestor) != "."):
        return None
    return "./" + str(parent) if str(parent) != "." else "."


def changed_test_packages(raw, tree):
    if not raw or not raw.endswith(b"\0") or not tree.endswith(b"\0"):
        return FULL
    records = raw[:-1].split(b"\0")
    files = tree[:-1].split(b"\0")
    if (len(records) % 2 or len(files) != len(set(files))
            or b"go.mod" not in files or b"go.work" in files):
        return FULL
    files = set(files)
    seen = set()
    packages = set()
    for header, path in zip(records[::2], records[1::2]):
        match = HEADER.fullmatch(header)
        if not match or not TEST_PATH.fullmatch(path) or path in seen or path not in files:
            return FULL
        old_mode, old_blob, new_blob, status = match.groups()
        if (new_blob == b"0" * 40 or (status == b"A" and (old_mode != b"000000" or old_blob != b"0" * 40))
                or (status == b"M" and (old_mode != b"100644" or old_blob == b"0" * 40))):
            return FULL
        seen.add(path)
        pkg = _validate_go_package_parent(path, files)
        if pkg is None:
            return FULL
        packages.add(pkg)
    return sorted(packages) or FULL


def classify_changed_packages(raw, tree):
    """Classify an exact raw diff into (test_pkgs, prod_pkgs) or None for FULL.

    Returns None whenever any changed path is deleted/renamed Go source, a
    manifest, C/assembly/embed asset, build/workflow control, nested module, or
    any path outside the explicit safe non-Go allowlist.
    """
    if not raw or not raw.endswith(b"\0") or not tree.endswith(b"\0"):
        return None
    records = raw[:-1].split(b"\0")
    files = tree[:-1].split(b"\0")
    if (len(records) % 2 or len(files) != len(set(files))
            or b"go.mod" not in files or b"go.work" in files):
        return None
    files = set(files)
    seen = set()
    test_pkgs = set()
    prod_pkgs = set()
    for header, path in zip(records[::2], records[1::2]):
        if path in seen:
            return None
        seen.add(path)
        if GO_PATH.fullmatch(path):
            match = HEADER.fullmatch(header)
            if not match or path not in files:
                return None
            old_mode, old_blob, new_blob, status = match.groups()
            if (new_blob == b"0" * 40
                    or (status == b"A" and (old_mode != b"000000" or old_blob != b"0" * 40))
                    or (status == b"M" and (old_mode != b"100644" or old_blob == b"0" * 40))):
                return None
            pkg = _validate_go_package_parent(path, files)
            if pkg is None:
                return None
            if TEST_PATH.fullmatch(path):
                test_pkgs.add(pkg)
            else:
                prod_pkgs.add(pkg)
            continue
        if not _is_safe_non_go_path(path):
            return None
        imatch = IGNORED_HEADER.fullmatch(header)
        if not imatch:
            return None
        old_mode, new_mode, old_blob, new_blob, status = imatch.groups()
        if status == b"A":
            if old_mode != b"000000" or old_blob != b"0" * 40 or new_mode == b"000000" or new_blob == b"0" * 40 or path not in files:
                return None
        elif status == b"M":
            if old_mode == b"000000" or new_mode == b"000000" or old_blob == b"0" * 40 or new_blob == b"0" * 40 or path not in files:
                return None
        elif status == b"D":
            if old_mode == b"000000" or new_mode != b"000000" or old_blob == b"0" * 40 or new_blob != b"0" * 40 or path in files:
                return None
        else:
            return None
    if not test_pkgs and not prod_pkgs:
        return None
    return sorted(test_pkgs), sorted(prod_pkgs)


def read_git(*args):
    return subprocess.run(["git", *args], capture_output=True, timeout=30, check=True).stdout


def root_package_directories():
    result = subprocess.run(["go", "list", "-f", "{{.Dir}}", "./..."],
                            capture_output=True, text=True, timeout=30, check=True)
    return set(result.stdout.splitlines())


def root_package_graph():
    """Return (dir_to_import, import_to_rel, prod_rev, test_rev) for ./..."""
    result = subprocess.run(["go", "list", "-json", "./..."],
                            capture_output=True, text=True, timeout=60, check=True)
    raw = result.stdout
    decoder = json.JSONDecoder()
    pos = 0
    pkgs = []
    while pos < len(raw):
        while pos < len(raw) and raw[pos].isspace():
            pos += 1
        if pos >= len(raw):
            break
        obj, pos = decoder.raw_decode(raw, pos)
        pkgs.append(obj)
    if not pkgs:
        raise ValueError("empty go list -json ./... output")
    root = Path.cwd().resolve()
    dir_to_import = {}
    import_to_rel = {}
    prod_rev = defaultdict(set)
    test_rev = defaultdict(set)
    for pkg in pkgs:
        ip = pkg.get("ImportPath")
        directory = pkg.get("Dir")
        if not ip or not directory:
            raise ValueError("incomplete go list package entry")
        resolved = Path(directory).resolve()
        rel_path = resolved.relative_to(root)
        rel = "." if str(rel_path) == "." else "./" + rel_path.as_posix()
        if not SAFE_REL_PACKAGE.fullmatch(rel):
            raise ValueError(f"unexpected relative package path: {rel}")
        dir_to_import[str(resolved)] = ip
        import_to_rel[ip] = rel
    known = set(import_to_rel)
    for pkg in pkgs:
        ip = pkg["ImportPath"]
        for dep in pkg.get("Imports", ()):
            if dep in known:
                prod_rev[dep].add(ip)
        for dep in set(pkg.get("TestImports", ())) | set(pkg.get("XTestImports", ())):
            if dep in known:
                test_rev[dep].add(ip)
    return dir_to_import, import_to_rel, prod_rev, test_rev


def affected_packages_from_graph(test_pkgs, prod_pkgs, graph):
    dir_to_import, import_to_rel, prod_rev, test_rev = graph
    prod_roots = set()
    test_roots = set()
    for pkg in prod_pkgs:
        ip = dir_to_import.get(str(Path(pkg).resolve()))
        if ip is None:
            return FULL
        prod_roots.add(ip)
    for pkg in test_pkgs:
        ip = dir_to_import.get(str(Path(pkg).resolve()))
        if ip is None:
            return FULL
        test_roots.add(ip)
    prod_closure = set(prod_roots)
    queue = list(prod_roots)
    while queue:
        cur = queue.pop()
        for importer in prod_rev.get(cur, ()):
            if importer not in prod_closure:
                prod_closure.add(importer)
                queue.append(importer)
    test_importers = set()
    for pkg in prod_closure:
        test_importers.update(test_rev.get(pkg, ()))
    affected = prod_closure | test_importers | test_roots
    if not affected or len(affected) >= len(import_to_rel):
        return FULL
    return sorted(import_to_rel[ip] for ip in affected)


def compile_packages(base, head):
    if not COMMIT.fullmatch(base) or not COMMIT.fullmatch(head):
        return FULL
    try:
        if read_git("rev-parse", "--show-prefix").strip() or read_git("rev-parse", "HEAD").strip() != head.encode():
            return FULL
        read_git("diff", "--quiet", "--no-ext-diff", head, "--")
        raw = read_git("diff", "--no-ext-diff", "--no-renames", "--raw", "--abbrev=40", "-z", base, head, "--")
        tree = read_git("ls-tree", "-r", "--full-tree", "--name-only", "-z", head)
        classified = classify_changed_packages(raw, tree)
        if classified is None:
            return FULL
        test_pkgs, prod_pkgs = classified
        if not prod_pkgs:
            # Match the root module's actual platform/build-tag inventory.
            # An ignored or non-buildable directory is not a new invocation.
            directories = root_package_directories()
            if any(str(Path(package).resolve()) not in directories for package in test_pkgs):
                return FULL
            return test_pkgs
        # Main pushes maintain the shared backend-race-objects GOCACHE (fixture
        # prewarming and stale-entry pruning run only on full ./... compiles).
        if os.environ.get("GITHUB_EVENT_NAME") == "push":
            return FULL
        graph = root_package_graph()
        return affected_packages_from_graph(test_pkgs, prod_pkgs, graph)
    except (OSError, ValueError, subprocess.CalledProcessError, subprocess.TimeoutExpired):
        print("Exact compilation scope unavailable; retaining full Go precompilation.", file=sys.stderr)
        return FULL


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base", required=True)
    parser.add_argument("--head", required=True)
    args = parser.parse_args()
    print("\n".join(compile_packages(args.base, args.head)))


if __name__ == "__main__":
    main()
