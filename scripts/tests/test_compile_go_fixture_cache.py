#!/usr/bin/env python3
"""Verify scripts/compile-go-tests.sh warms lifecycle fixture build objects safely."""

from concurrent.futures import ThreadPoolExecutor
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]
COMPILER = ROOT / "scripts/compile-go-tests.sh"
SELECTOR = ROOT / "scripts/select-go-test-compile-packages.py"
FIXTURE_WORKERS = max(1, min(4, os.cpu_count() or 2))


def _prewarmed_stdlib_gocache():
    candidate = os.environ.get("PULSE_GO_STDLIB_GOCACHE", "").strip()
    if not candidate:
        return None
    path = Path(candidate)
    if not path.is_dir():
        return None
    hex_chars = frozenset("0123456789abcdef")
    try:
        has_shard = any(
            len(entry.name) == 2
            and all(ch in hex_chars for ch in entry.name)
            and entry.is_dir()
            for entry in path.iterdir()
        )
    except OSError:
        return None
    return path if has_shard else None


class LifecycleFixtureCacheWarmupTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        super().setUpClass()
        # Warm only Go standard-library objects once across the build modes
        # scripts/compile-go-tests.sh exercises so each test starts from an
        # isolated GOCACHE copy with zero fixture-module entries instead of
        # recompiling the standard library from scratch five times.
        prewarmed = _prewarmed_stdlib_gocache()
        if prewarmed is not None:
            cls._stdlib_temp = None
            cls.stdlib_gocache = prewarmed
            return
        cls._stdlib_temp = tempfile.TemporaryDirectory()
        cls.stdlib_gocache = Path(cls._stdlib_temp.name) / "stdlib-gocache"
        cls.stdlib_gocache.mkdir(parents=True)
        warmup_env = {
            **os.environ,
            "GOCACHE": str(cls.stdlib_gocache),
            "GOWORK": "off",
            "GOPROXY": "off",
        }
        warmup_commands = (
            (["go", "build", "-race", "os", "testing", "testing/internal/testdeps"], {}),
            (["go", "build", "os", "testing", "testing/internal/testdeps"], {}),
            (["go", "build", "-trimpath", "-buildvcs=false", "os"], {"CGO_ENABLED": "0", "GOFLAGS": ""}),
        )

        def warm_one(command):
            args, extra = command
            subprocess.run(
                args,
                cwd=cls._stdlib_temp.name,
                env={**warmup_env, **extra},
                check=True,
                capture_output=True,
                text=True,
                timeout=120,
            )

        with ThreadPoolExecutor(max_workers=min(len(warmup_commands), FIXTURE_WORKERS)) as pool:
            list(pool.map(warm_one, warmup_commands))

    @classmethod
    def tearDownClass(cls):
        if cls._stdlib_temp is not None:
            cls._stdlib_temp.cleanup()
        super().tearDownClass()

    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name) / "repo"
        self.gocache = Path(self.temp.name) / "gocache"
        shutil.copytree(self.stdlib_gocache, self.gocache)
        self.root.mkdir(parents=True)
        self.git("init", "-q", "--initial-branch=main")
        self.write("go.mod", "module example.invalid/fixturecache\n\ngo 1.24\n")
        for script in (COMPILER, SELECTOR):
            target = self.root / "scripts" / script.name
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(script, target)
        self.write(
            "internal/shared/shared.go",
            'package shared\nfunc Label() string { return "ok" }\n',
        )
        self.write(
            "cmd/pulse-agent/main.go",
            """package main
import (
\t"os"
\t"example.invalid/fixturecache/internal/shared"
)
func init() { os.WriteFile(os.Getenv("CI_COMPILE_SENTINEL"), []byte("init"), 0600) }
func main() {
\tos.WriteFile(os.Getenv("CI_COMPILE_SENTINEL"), []byte("main"), 0600)
\t_ = shared.Label()
}
""",
        )
        self.write(
            "cmd/pulse-agent/fixture_hook.go",
            """//go:build pulse_lifecycle_fixture

package main

const lifecycleFixtureTagActive = true
""",
        )
        self.write(
            "cmd/pulse-agent-runner/main.go",
            """package main
import (
\t"os"
\t"example.invalid/fixturecache/internal/shared"
)
func init() { os.WriteFile(os.Getenv("CI_COMPILE_SENTINEL"), []byte("runner-init"), 0600) }
func main() {
\tos.WriteFile(os.Getenv("CI_COMPILE_SENTINEL"), []byte("runner-main"), 0600)
\t_ = shared.Label()
}
""",
        )
        self.write(
            "cmd/pulse-agent/main_test.go",
            """package main
import "testing"
func TestPlaceholder(t *testing.T) {}
""",
        )
        self.write(
            "internal/monitoring/pmg_polling_reads_test.go",
            """package monitoring
import (
\t"os"
\t"testing"
\t"example.invalid/fixturecache/internal/shared"
)
func init() { os.WriteFile(os.Getenv("CI_COMPILE_SENTINEL"), []byte("monitoring-init"), 0600) }
func TestPMGPlaceholder(t *testing.T) {
\t_ = shared.Label()
}
""",
        )
        self.base = self.commit()

    def write(self, relpath, text):
        path = self.root / relpath
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text)

    def git(self, *args):
        return subprocess.check_output(
            [
                "git",
                "-c",
                "user.name=CI fixture",
                "-c",
                "user.email=ci@example.invalid",
                "-c",
                "core.hooksPath=/dev/null",
                *args,
            ],
            cwd=self.root,
            stderr=subprocess.PIPE,
            text=True,
        ).strip()

    def commit(self):
        self.git("add", "-A")
        self.git("commit", "-q", "-m", "fixture change")
        return self.git("rev-parse", "HEAD")

    def base_env(self, sentinel, **extra):
        return {
            **os.environ,
            "GOCACHE": str(self.gocache),
            "GOWORK": "off",
            "GOPROXY": "off",
            "CI_COMPILE_SENTINEL": str(sentinel),
            **extra,
        }

    def assert_cached_rebuilds(self, checks, sentinel_prefix):
        def run_check(item):
            idx, (args, extra_env) = item
            rebuild_sentinel = Path(self.temp.name) / f"{sentinel_prefix}-{idx}"
            rebuild = subprocess.run(
                args,
                cwd=self.root,
                env=self.base_env(rebuild_sentinel, **extra_env),
                capture_output=True,
                text=True,
                timeout=60,
            )
            return args, rebuild

        with ThreadPoolExecutor(max_workers=min(len(checks), FIXTURE_WORKERS)) as pool:
            results = list(pool.map(run_check, enumerate(checks)))
        for args, rebuild in results:
            with self.subTest(args=args):
                self.assertEqual(rebuild.returncode, 0, rebuild.stdout + rebuild.stderr)
                self.assertNotIn("compile -o", rebuild.stderr)

    def test_full_compile_warms_lifecycle_fixture_objects_without_execution(self):
        sentinel = Path(self.temp.name) / "sentinel"
        result = subprocess.run(
            ["bash", str(self.root / "scripts/compile-go-tests.sh")],
            cwd=self.root,
            env=self.base_env(sentinel),
            capture_output=True,
            text=True,
            timeout=120,
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertFalse(sentinel.exists(), "fixture warmup executed compiled code")
        self.assertIn("Precompiling lifecycle fixture binaries", result.stdout)
        self.assertIn("Precompiling non-race internal/monitoring test binary", result.stdout)
        self.assertEqual(self.git("status", "--porcelain"), "")

        # Subsequent plain builds with the same flags must reuse cached compiled
        # package objects rather than recompiling internal/shared or main.
        out_dir = Path(self.temp.name) / "out"
        out_dir.mkdir()
        self.assert_cached_rebuilds(
            (
                (["go", "build", "-x", "-tags=pulse_lifecycle_fixture", "-o", str(out_dir / "pulse-agent"), "./cmd/pulse-agent"], {}),
                (["go", "build", "-x", "-o", str(out_dir / "pulse-agent-runner"), "./cmd/pulse-agent-runner"], {}),
                (["go", "build", "-x", "-trimpath", "-buildvcs=false", "-ldflags=-s -w", "-o", str(out_dir / "pulse-agent-trimpath"), "./cmd/pulse-agent"], {"CGO_ENABLED": "0", "GOFLAGS": ""}),
                (["go", "test", "-x", "-race=false", "-count=1", "-run=^TestPMGPlaceholder$", "./internal/monitoring"], {}),
            ),
            sentinel_prefix="rebuild-sentinel",
        )

    def test_broken_lifecycle_fixture_tag_file_is_rejected_even_under_dry_run_goflags(self):
        self.write(
            "cmd/pulse-agent/fixture_hook.go",
            """//go:build pulse_lifecycle_fixture

package main

var _ = undefinedLifecycleSymbol
""",
        )
        self.commit()
        sentinel = Path(self.temp.name) / "sentinel"
        result = subprocess.run(
            ["bash", str(self.root / "scripts/compile-go-tests.sh")],
            cwd=self.root,
            env=self.base_env(sentinel, GOFLAGS="-n"),
            capture_output=True,
            text=True,
            timeout=120,
        )
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("undefinedLifecycleSymbol", result.stderr)
        self.assertFalse(sentinel.exists())

    def test_focused_test_only_compile_skips_fixture_warmup(self):
        self.write(
            "cmd/pulse-agent/main_test.go",
            """package main
import "testing"
func TestPlaceholder(t *testing.T) {}
func TestAdded(t *testing.T) {}
""",
        )
        head = self.commit()
        sentinel = Path(self.temp.name) / "sentinel"
        result = subprocess.run(
            ["bash", str(self.root / "scripts/compile-go-tests.sh")],
            cwd=self.root,
            env=self.base_env(
                sentinel,
                PULSE_GO_COMPILE_BASE=self.base,
                PULSE_GO_COMPILE_HEAD=head,
            ),
            capture_output=True,
            text=True,
            timeout=120,
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertNotIn("Precompiling lifecycle fixture binaries", result.stdout)
        self.assertNotIn("Precompiling non-race internal/monitoring test binary", result.stdout)
        self.assertFalse(sentinel.exists())

    def test_ci_full_compile_prunes_stale_gocache_entries_while_preserving_active_objects(self):
        sentinel = Path(self.temp.name) / "sentinel"
        initial_env = self.base_env(sentinel)
        initial_env.pop("GITHUB_ACTIONS", None)
        initial_env.pop("PULSE_GO_COMPILE_PRUNE_CACHE", None)
        first = subprocess.run(
            ["bash", str(self.root / "scripts/compile-go-tests.sh")],
            cwd=self.root,
            env=initial_env,
            capture_output=True,
            text=True,
            timeout=120,
        )
        self.assertEqual(first.returncode, 0, first.stdout + first.stderr)

        stale = self.gocache / "00" / "stale-old-commit-d"
        stale.parent.mkdir(parents=True, exist_ok=True)
        stale.write_bytes(b"stale-cache-payload" * 1024)
        readme = self.gocache / "README"
        readme.write_text("go build cache metadata\n")

        # Mutate shared source so the previous commit's objects become stale.
        self.write(
            "internal/shared/shared.go",
            'package shared\nfunc Label() string { return "v2" }\n',
        )
        self.commit()

        second = subprocess.run(
            ["bash", str(self.root / "scripts/compile-go-tests.sh")],
            cwd=self.root,
            env=self.base_env(sentinel, GITHUB_ACTIONS="true"),
            capture_output=True,
            text=True,
            timeout=120,
        )
        self.assertEqual(second.returncode, 0, second.stdout + second.stderr)
        self.assertFalse(sentinel.exists(), "CI full compile executed compiled code")
        self.assertFalse(stale.exists(), "stale shard entry should be pruned after CI full compile")
        self.assertTrue(readme.exists(), "non-shard cache metadata should remain intact")
        self.assertIn("Pruned ", second.stdout)
        self.assertIn("stale Go build cache files", second.stdout)

        # Retained cache entries must still satisfy downstream race tests and
        # lifecycle fixture builds without recompiling packages.
        out_dir = Path(self.temp.name) / "out-after-prune"
        out_dir.mkdir()
        self.assert_cached_rebuilds(
            (
                (["go", "test", "-race", "-x", "-vet=off", "-count=1", "-run=^TestPlaceholder$", "./cmd/pulse-agent"], {"GORACE": "atexit_sleep_ms=0"}),
                (["go", "build", "-x", "-tags=pulse_lifecycle_fixture", "-o", str(out_dir / "pulse-agent"), "./cmd/pulse-agent"], {}),
                (["go", "build", "-x", "-o", str(out_dir / "pulse-agent-runner"), "./cmd/pulse-agent-runner"], {}),
                (["go", "test", "-x", "-race=false", "-count=1", "-run=^TestPMGPlaceholder$", "./internal/monitoring"], {}),
            ),
            sentinel_prefix="rebuild-after-prune-sentinel",
        )

    def test_local_and_test_only_compiles_preserve_existing_gocache_entries(self):
        sentinel = Path(self.temp.name) / "sentinel"
        preexisting = self.gocache / "00" / "preexisting-entry-d"
        preexisting.parent.mkdir(parents=True, exist_ok=True)
        preexisting.write_text("keep-me")

        local_env = self.base_env(sentinel)
        local_env.pop("GITHUB_ACTIONS", None)
        local_env.pop("PULSE_GO_COMPILE_PRUNE_CACHE", None)
        local_run = subprocess.run(
            ["bash", str(self.root / "scripts/compile-go-tests.sh")],
            cwd=self.root,
            env=local_env,
            capture_output=True,
            text=True,
            timeout=120,
        )
        self.assertEqual(local_run.returncode, 0, local_run.stdout + local_run.stderr)
        self.assertTrue(preexisting.exists(), "local compile must not prune developer GOCACHE")
        self.assertNotIn("stale Go build cache files", local_run.stdout)

        # Narrow test-only CI compile must also preserve unchanged packages' cache entries.
        self.write(
            "cmd/pulse-agent/main_test.go",
            """package main
import "testing"
func TestPlaceholder(t *testing.T) {}
func TestNarrowOnly(t *testing.T) {}
""",
        )
        head = self.commit()
        narrow_run = subprocess.run(
            ["bash", str(self.root / "scripts/compile-go-tests.sh")],
            cwd=self.root,
            env=self.base_env(
                sentinel,
                GITHUB_ACTIONS="true",
                PULSE_GO_COMPILE_BASE=self.base,
                PULSE_GO_COMPILE_HEAD=head,
            ),
            capture_output=True,
            text=True,
            timeout=120,
        )
        self.assertEqual(narrow_run.returncode, 0, narrow_run.stdout + narrow_run.stderr)
        self.assertTrue(preexisting.exists(), "test-only CI compile must not prune other packages' GOCACHE entries")
        self.assertNotIn("stale Go build cache files", narrow_run.stdout)


if __name__ == "__main__":
    unittest.main()
