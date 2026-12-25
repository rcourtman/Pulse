#!/usr/bin/env python3
"""Format staged Go files without staging unrelated worktree changes."""

from __future__ import annotations

import os
from pathlib import Path
import subprocess
import sys


REPO_ROOT = Path(__file__).resolve().parents[2]
DEFAULT_REPO_ROOT = REPO_ROOT


def git_env() -> dict[str, str]:
    env = os.environ.copy()
    # Unit tests patch REPO_ROOT to a temporary repository. In that case, the
    # inherited hook environment (alternate index, or the absolute GIT_DIR a
    # pre-commit run from a linked worktree exports) should not leak into the
    # temp repo and point git plumbing at a different repository.
    if REPO_ROOT != DEFAULT_REPO_ROOT:
        for name in ("GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR"):
            env.pop(name, None)
    return env


def git(*args: str, text: bool, input_data: str | bytes | None = None) -> subprocess.CompletedProcess:
    return subprocess.run(
        ["git", *args],
        cwd=REPO_ROOT,
        env=git_env(),
        check=True,
        capture_output=True,
        text=text,
        input=input_data,
    )


def staged_go_files() -> list[str]:
    result = git(
        "diff",
        "--cached",
        "--name-only",
        "--diff-filter=ACMR",
        "-z",
        "--",
        ":(glob)*.go",
        ":(glob)**/*.go",
        text=False,
    )
    return sorted(
        entry.decode("utf-8")
        for entry in result.stdout.split(b"\x00")
        if entry
    )


def staged_blob(path: str) -> bytes:
    return git("show", f":{path}", text=False).stdout


def staged_mode(path: str) -> str:
    output = git("ls-files", "--stage", "--", path, text=True).stdout.strip()
    if not output:
        raise ValueError(f"missing staged index entry for {path}")
    metadata, _, _ = output.partition("\t")
    parts = metadata.split()
    if len(parts) < 3:
        raise ValueError(f"invalid staged index entry for {path}: {output!r}")
    return parts[0]


def pinned_toolchain() -> str | None:
    """The Go toolchain go.mod declares, which is the one CI formats with."""
    go_mod = REPO_ROOT / "go.mod"
    if not go_mod.is_file():
        return None
    declared: dict[str, str] = {}
    for line in go_mod.read_text(encoding="utf-8").splitlines():
        parts = line.split()
        if len(parts) >= 2 and parts[0] in ("go", "toolchain"):
            declared.setdefault(parts[0], parts[1])
    if "toolchain" in declared:
        return declared["toolchain"]
    if "go" in declared:
        return f"go{declared['go']}"
    return None


def gofmt_command() -> str:
    """gofmt from the pinned toolchain.

    gofmt's alignment rules change between Go releases, and GOTOOLCHAIN=auto
    never downgrades, so the gofmt on PATH can rewrite files that CI then
    rejects. Fall back to it only when the pinned toolchain can't be found.
    """
    toolchain = pinned_toolchain()
    if toolchain is None:
        return "gofmt"
    try:
        result = subprocess.run(
            ["go", "env", "GOROOT"],
            cwd=REPO_ROOT,
            env={**os.environ, "GOTOOLCHAIN": toolchain},
            check=True,
            capture_output=True,
            text=True,
        )
    except (OSError, subprocess.CalledProcessError):
        pass
    else:
        name = "gofmt.exe" if os.name == "nt" else "gofmt"
        candidate = Path(result.stdout.strip()) / "bin" / name
        if candidate.is_file():
            return str(candidate)
    print(
        f"WARNING: gofmt from {toolchain} is unavailable, so the gofmt on PATH is used. "
        "Its formatting may differ from CI's.",
        file=sys.stderr,
    )
    return "gofmt"


def gofmt_bytes(data: bytes, *, command: str = "gofmt") -> bytes:
    result = subprocess.run(
        [command, "-s"],
        cwd=REPO_ROOT,
        check=True,
        capture_output=True,
        input=data,
    )
    return result.stdout


def write_blob_to_index(path: str, *, mode: str, data: bytes) -> None:
    blob = (
        git("hash-object", "-w", "--stdin", text=False, input_data=data)
        .stdout.decode("utf-8")
        .strip()
    )
    git("update-index", "--cacheinfo", f"{mode},{blob},{path}", text=True)


def sync_worktree_if_clean(path: str, previous_staged: bytes, formatted: bytes) -> bool:
    absolute = REPO_ROOT / path
    if not absolute.exists():
        return False
    current = absolute.read_bytes()
    if current != previous_staged:
        return False
    absolute.write_bytes(formatted)
    return True


def format_staged_go_files() -> int:
    paths = staged_go_files()
    if not paths:
        print("Skipping Go formatter (no staged Go files).")
        return 0

    print("Running Go formatter on staged Go files...")
    formatted_count = 0
    synced_count = 0
    index_only_count = 0
    command = gofmt_command()

    for path in paths:
        before = staged_blob(path)
        after = gofmt_bytes(before, command=command)
        if after == before:
            continue
        write_blob_to_index(path, mode=staged_mode(path), data=after)
        formatted_count += 1
        if sync_worktree_if_clean(path, before, after):
            synced_count += 1
        else:
            index_only_count += 1

    print(
        f"Go formatter summary: staged_files={len(paths)} formatted={formatted_count} "
        f"worktree_synced={synced_count} index_only={index_only_count}"
    )
    return 0


def main() -> int:
    return format_staged_go_files()


if __name__ == "__main__":
    raise SystemExit(main())
