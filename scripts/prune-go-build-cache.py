#!/usr/bin/env python3
"""Backdate and prune stale Go build cache entries in CI before saving caches.

GitHub Actions restores cached GOCACHE files with current mtimes, defeating
Go's 5-day trim sweep and causing restored caches to grow unboundedly across
commits until they push the repository over GitHub's 10 GiB cache limit.

Usage:
  prune-go-build-cache.py backdate <cache-dir> [--hours 48] [--stamp-file <path>]
  prune-go-build-cache.py prune <cache-dir> (--backdate-ts <epoch> | --stamp-file <path> [--skip-if-missing]) [--grace-seconds 3600]
"""

from __future__ import annotations

import argparse
import os
import sys
import time

HEX_CHARS = frozenset("0123456789abcdef")


def is_hex_shard_dir(entry: os.DirEntry[str]) -> bool:
    return (
        len(entry.name) == 2
        and all(ch in HEX_CHARS for ch in entry.name)
        and entry.is_dir(follow_symlinks=False)
    )


def backdate_cache(cache_dir: str, hours: int, now: float | None = None) -> int:
    if hours <= 0:
        raise ValueError("hours must be positive")
    if not cache_dir or cache_dir == "off" or not os.path.isdir(cache_dir):
        raise ValueError(f"Go build cache directory not found: {cache_dir!r}")

    # Default 48 hours: older than Go's 1-hour cache-hit mtime refresh
    # threshold (so every entry read or written during the run is refreshed
    # to now), yet well inside Go's 5-day TrimLimit (so cache.Trim() cannot
    # wipe restored objects mid-run).
    old_ts = int((time.time() if now is None else now) - hours * 3600)
    if old_ts <= 0:
        raise ValueError("computed backdate timestamp must be positive")

    with os.scandir(cache_dir) as dirs:
        for d in dirs:
            if not is_hex_shard_dir(d):
                continue
            with os.scandir(d.path) as files:
                for f in files:
                    if not f.is_file(follow_symlinks=False):
                        continue
                    try:
                        os.utime(f.path, (old_ts, old_ts))
                    except FileNotFoundError:
                        pass
    return old_ts


def prune_cache(
    cache_dir: str,
    backdate_ts: int,
    grace_seconds: int = 3600,
) -> tuple[int, int, int, int]:
    if backdate_ts <= 0:
        raise ValueError("backdate_ts must be positive")
    if grace_seconds < 0:
        raise ValueError("grace_seconds must be non-negative")
    if not cache_dir or cache_dir == "off" or not os.path.isdir(cache_dir):
        raise ValueError(f"Go build cache directory not found: {cache_dir!r}")

    cutoff = backdate_ts + grace_seconds
    pruned = pruned_bytes = kept = kept_bytes = 0
    with os.scandir(cache_dir) as dirs:
        for d in dirs:
            if not is_hex_shard_dir(d):
                continue
            with os.scandir(d.path) as files:
                for f in files:
                    if not f.is_file(follow_symlinks=False):
                        continue
                    try:
                        st = f.stat(follow_symlinks=False)
                    except FileNotFoundError:
                        continue
                    if st.st_mtime <= cutoff:
                        try:
                            os.unlink(f.path)
                            pruned += 1
                            pruned_bytes += st.st_size
                        except FileNotFoundError:
                            pass
                    else:
                        kept += 1
                        kept_bytes += st.st_size
    return pruned, pruned_bytes, kept, kept_bytes


def read_stamp_file(stamp_file: str) -> int:
    try:
        raw = open(stamp_file, encoding="utf-8").read().strip()
    except FileNotFoundError as exc:
        raise FileNotFoundError(f"backdate stamp file not found: {stamp_file!r}") from exc
    if not raw:
        raise ValueError(f"backdate stamp file is empty: {stamp_file!r}")
    try:
        value = int(raw)
    except ValueError as exc:
        raise ValueError(f"invalid backdate timestamp in {stamp_file!r}: {raw!r}") from exc
    if value <= 0:
        raise ValueError("backdate_ts must be positive")
    return value


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    subparsers = parser.add_subparsers(dest="command", required=True)

    backdate_parser = subparsers.add_parser(
        "backdate",
        help="Backdate existing hex-shard entries before compiling",
    )
    backdate_parser.add_argument("cache_dir")
    backdate_parser.add_argument("--hours", type=int, default=48)
    backdate_parser.add_argument("--stamp-file", default="")

    prune_parser = subparsers.add_parser(
        "prune",
        help="Remove untouched stale hex-shard entries after compiling",
    )
    prune_parser.add_argument("cache_dir")
    ts_group = prune_parser.add_mutually_exclusive_group(required=True)
    ts_group.add_argument("--backdate-ts", type=int)
    ts_group.add_argument("--stamp-file")
    prune_parser.add_argument(
        "--skip-if-missing",
        action="store_true",
        help="Exit 0 without pruning when --stamp-file does not exist",
    )
    prune_parser.add_argument("--grace-seconds", type=int, default=3600)

    args = parser.parse_args(argv)
    try:
        if args.command == "backdate":
            old_ts = backdate_cache(args.cache_dir, hours=args.hours)
            if args.stamp_file:
                with open(args.stamp_file, "w", encoding="utf-8") as fh:
                    fh.write(f"{old_ts}\n")
            print(old_ts)
            return 0

        if args.stamp_file is not None:
            if args.skip_if_missing and not os.path.exists(args.stamp_file):
                print(
                    f"Skipping Go build cache prune: stamp file not found ({args.stamp_file})."
                )
                return 0
            backdate_ts = read_stamp_file(args.stamp_file)
        else:
            backdate_ts = args.backdate_ts

        pruned, pruned_bytes, kept, kept_bytes = prune_cache(
            args.cache_dir,
            backdate_ts=backdate_ts,
            grace_seconds=args.grace_seconds,
        )
        print(
            f"Pruned {pruned} stale Go build cache files "
            f"({pruned_bytes / (1024 * 1024):.1f} MiB); "
            f"retained {kept} active files "
            f"({kept_bytes / (1024 * 1024):.1f} MiB)."
        )
        return 0
    except (ValueError, FileNotFoundError) as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
