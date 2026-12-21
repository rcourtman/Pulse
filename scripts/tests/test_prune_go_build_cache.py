#!/usr/bin/env python3
"""Unit tests for scripts/prune-go-build-cache.py."""

from __future__ import annotations

import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import unittest

ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / "scripts" / "prune-go-build-cache.py"


class PruneGoBuildCacheTest(unittest.TestCase):
    def run_cli(self, *args: str) -> subprocess.CompletedProcess[str]:
        return subprocess.run(
            [sys.executable, str(SCRIPT), *args],
            capture_output=True,
            text=True,
            timeout=10,
        )

    def test_backdate_and_prune_retains_active_entries_and_metadata(self) -> None:
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            cache_dir = root / "go build cache"
            shard_a = cache_dir / "0a"
            shard_f = cache_dir / "ff"
            non_hex = cache_dir / "zz"
            shard_a.mkdir(parents=True)
            shard_f.mkdir(parents=True)
            non_hex.mkdir(parents=True)

            stale = shard_a / "0a1111-a"
            active = shard_f / "ff2222-a"
            trim_txt = cache_dir / "trim.txt"
            non_hex_file = non_hex / "keep-me"
            outside_target = root / "outside-target"
            outside_target.write_bytes(b"outside")
            symlink_entry = shard_a / "0a3333-link"
            symlink_entry.symlink_to(outside_target)
            symlink_dir = cache_dir / "ab"
            outside_dir = root / "outside-dir"
            outside_dir.mkdir()
            outside_dir_file = outside_dir / "untouched"
            outside_dir_file.write_bytes(b"keep")
            symlink_dir.symlink_to(outside_dir)

            stale.write_bytes(b"x" * 2048)
            active.write_bytes(b"y" * 4096)
            trim_txt.write_text("12345\n", encoding="utf-8")
            non_hex_file.write_bytes(b"non-hex")

            stamp_file = root / "backdate stamp.ts"
            backdate = self.run_cli(
                "backdate",
                str(cache_dir),
                "--stamp-file",
                str(stamp_file),
            )
            self.assertEqual(backdate.returncode, 0, backdate.stderr)
            old_ts = int(backdate.stdout.strip())
            self.assertEqual(
                stamp_file.read_text(encoding="utf-8"),
                f"{old_ts}\n",
            )
            self.assertEqual(int(stale.stat().st_mtime), old_ts)
            self.assertEqual(int(active.stat().st_mtime), old_ts)
            self.assertGreater(int(trim_txt.stat().st_mtime), old_ts + 3600)
            self.assertGreater(int(non_hex_file.stat().st_mtime), old_ts + 3600)
            self.assertGreater(int(outside_target.stat().st_mtime), old_ts + 3600)
            self.assertGreater(int(outside_dir_file.stat().st_mtime), old_ts + 3600)

            # Simulate Go refreshing an active cache entry during compilation.
            now = int(time.time())
            os.utime(active, (now, now))

            prune = self.run_cli("prune", str(cache_dir), "--stamp-file", str(stamp_file))
            self.assertEqual(prune.returncode, 0, prune.stderr)
            self.assertIn("Pruned 1 stale Go build cache files", prune.stdout)
            self.assertIn("retained 1 active files", prune.stdout)

            self.assertFalse(stale.exists())
            self.assertTrue(active.exists())
            self.assertTrue(trim_txt.exists())
            self.assertTrue(non_hex_file.exists())
            self.assertTrue(symlink_entry.is_symlink())
            self.assertTrue(outside_target.exists())
            self.assertTrue(outside_dir_file.exists())

    def test_prune_stamp_file_missing_and_invalid_handling(self) -> None:
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            cache_dir = root / "gocache"
            (cache_dir / "0a").mkdir(parents=True)
            entry = cache_dir / "0a" / "0a1111-a"
            entry.write_bytes(b"keep")
            missing_stamp = root / "missing.ts"

            skip_res = self.run_cli(
                "prune",
                str(cache_dir),
                "--stamp-file",
                str(missing_stamp),
                "--skip-if-missing",
            )
            self.assertEqual(skip_res.returncode, 0, skip_res.stderr)
            self.assertIn("Skipping Go build cache prune", skip_res.stdout)
            self.assertTrue(entry.exists())

            strict_res = self.run_cli(
                "prune",
                str(cache_dir),
                "--stamp-file",
                str(missing_stamp),
            )
            self.assertEqual(strict_res.returncode, 2)
            self.assertIn("error:", strict_res.stderr)

            bad_stamp = root / "bad.ts"
            bad_stamp.write_text("not-a-timestamp\n", encoding="utf-8")
            bad_res = self.run_cli(
                "prune",
                str(cache_dir),
                "--stamp-file",
                str(bad_stamp),
                "--skip-if-missing",
            )
            self.assertEqual(bad_res.returncode, 2)
            self.assertIn("error:", bad_res.stderr)

    def test_rejects_missing_or_off_cache_dir(self) -> None:
        for cmd in (
            ("backdate", "off"),
            ("backdate", "/nonexistent/go-build-cache-path"),
            ("prune", "off", "--backdate-ts", "1700000000"),
            ("prune", "/nonexistent/go-build-cache-path", "--backdate-ts", "1700000000"),
        ):
            with self.subTest(cmd=cmd):
                res = self.run_cli(*cmd)
                self.assertEqual(res.returncode, 2)
                self.assertIn("error:", res.stderr)


if __name__ == "__main__":
    unittest.main()
