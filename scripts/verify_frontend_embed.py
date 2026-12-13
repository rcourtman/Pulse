#!/usr/bin/env python3
"""Verify that internal/api/frontend-modern/dist matches frontend-modern/dist byte-for-byte
when accounting for pre-compressed .gz embedded assets and disallowing symlinks or extra files.
"""

from __future__ import annotations

import gzip
import os
from pathlib import Path
import sys


def scan_tree(root: Path, label: str) -> dict[str, Path]:
    if root.is_symlink() or not root.is_dir():
        raise ValueError(f"{label} is not a real directory: {root}")
    files: dict[str, Path] = {}
    for current_dir, dirnames, filenames in os.walk(root, followlinks=False):
        current = Path(current_dir)
        for dirname in dirnames:
            dpath = current / dirname
            if dpath.is_symlink():
                raise ValueError(f"{label} contains symlink directory: {dpath.relative_to(root).as_posix()}")
        for filename in filenames:
            fpath = current / filename
            rel = fpath.relative_to(root).as_posix()
            if fpath.is_symlink():
                raise ValueError(f"{label} contains symlink file: {rel}")
            files[rel] = fpath
    return files


def verify_embed(src_root: Path, embed_root: Path) -> tuple[int, int]:
    src_files = scan_tree(src_root, "source dist")
    embed_files = scan_tree(embed_root, "embedded dist")

    matched_embed: set[str] = set()
    raw_count = 0
    gz_count = 0

    for rel, src_path in sorted(src_files.items()):
        src_bytes = src_path.read_bytes()
        gz_rel = f"{rel}.gz"
        has_raw = rel in embed_files
        has_gz = not rel.endswith(".gz") and gz_rel in embed_files and gz_rel not in src_files

        if has_raw and has_gz:
            raise ValueError(f"ambiguous embed contains both raw and .gz for {rel}")
        if has_raw:
            if embed_files[rel].read_bytes() != src_bytes:
                raise ValueError(f"raw embed byte mismatch for {rel}")
            matched_embed.add(rel)
            raw_count += 1
        elif has_gz:
            try:
                decompressed = gzip.decompress(embed_files[gz_rel].read_bytes())
            except OSError as exc:
                raise ValueError(f"corrupt gzip embed for {gz_rel}: {exc}") from exc
            if decompressed != src_bytes:
                raise ValueError(f"decompressed embed byte mismatch for {gz_rel}")
            matched_embed.add(gz_rel)
            gz_count += 1
        else:
            raise ValueError(f"missing embedded file for {rel}")

    extra = sorted(set(embed_files) - matched_embed)
    if extra:
        raise ValueError(f"unexpected extra files in embedded dist: {extra[:5]}")

    return raw_count, gz_count


def main(argv: list[str]) -> int:
    if len(argv) != 3:
        print("Usage: verify_frontend_embed.py <src_dist> <embed_dist>", file=sys.stderr)
        return 2
    try:
        raw_count, gz_count = verify_embed(Path(argv[1]), Path(argv[2]))
    except ValueError as exc:
        print(f"ERROR: {exc}", file=sys.stderr)
        return 1
    print(f"Verified embedded dist parity: {raw_count} raw + {gz_count} pre-compressed .gz asset(s)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
