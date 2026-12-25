import contextlib
import io
import os
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

from format_staged_go import format_staged_go_files, gofmt_command, pinned_toolchain
from repo_file_io import strip_local_git_env


class FormatStagedGoTest(unittest.TestCase):
    def git(self, repo_root: Path, *args: str) -> subprocess.CompletedProcess:
        # Scrub the full hook environment: with only GIT_INDEX_FILE removed, a
        # pre-commit run from a linked worktree exports an absolute GIT_DIR and
        # "git init" here re-initializes the REAL repository as bare.
        env = strip_local_git_env(os.environ.copy())
        return subprocess.run(
            ["git", *args],
            cwd=repo_root,
            check=True,
            capture_output=True,
            text=True,
            env=env,
        )

    def test_formats_staged_go_and_syncs_clean_worktree(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            repo_root = Path(tmpdir)
            go_file = repo_root / "main.go"
            go_file.write_text("package main\nfunc main(){println(\"x\")}\n", encoding="utf-8")

            self.git(repo_root, "init")
            self.git(repo_root, "add", "main.go")

            with patch("format_staged_go.REPO_ROOT", repo_root):
                exit_code = format_staged_go_files()

            self.assertEqual(exit_code, 0)
            self.assertEqual(
                go_file.read_text(encoding="utf-8"),
                "package main\n\nfunc main() { println(\"x\") }\n",
            )
            staged = self.git(repo_root, "show", ":main.go").stdout
            self.assertEqual(staged, go_file.read_text(encoding="utf-8"))

    def test_formats_staged_go_without_overwriting_unstaged_worktree_changes(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            repo_root = Path(tmpdir)
            go_file = repo_root / "main.go"
            go_file.write_text("package main\nfunc main(){println(\"x\")}\n", encoding="utf-8")

            self.git(repo_root, "init")
            self.git(repo_root, "add", "main.go")
            go_file.write_text(
                "package main\nfunc main(){println(\"x\")}\n// unstaged worktree edit\n",
                encoding="utf-8",
            )

            with patch("format_staged_go.REPO_ROOT", repo_root):
                exit_code = format_staged_go_files()

            self.assertEqual(exit_code, 0)
            self.assertEqual(
                go_file.read_text(encoding="utf-8"),
                "package main\nfunc main(){println(\"x\")}\n// unstaged worktree edit\n",
            )
            staged = self.git(repo_root, "show", ":main.go").stdout
            self.assertEqual(staged, "package main\n\nfunc main() { println(\"x\") }\n")

    def test_patched_repo_root_ignores_inherited_alternate_index(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            repo_root = Path(tmpdir)
            go_file = repo_root / "main.go"
            go_file.write_text("package main\nfunc main(){println(\"x\")}\n", encoding="utf-8")

            self.git(repo_root, "init")
            self.git(repo_root, "add", "main.go")

            fake_index = repo_root / "foreign.index"
            fake_index.write_text("not a git index", encoding="utf-8")

            with patch.dict("os.environ", {"GIT_INDEX_FILE": str(fake_index)}, clear=False):
                with patch("format_staged_go.REPO_ROOT", repo_root):
                    exit_code = format_staged_go_files()

            self.assertEqual(exit_code, 0)
            staged = self.git(repo_root, "show", ":main.go").stdout
            self.assertEqual(staged, "package main\n\nfunc main() { println(\"x\") }\n")

    def write_fake_go(self, bin_dir: Path, body: str) -> None:
        bin_dir.mkdir(parents=True)
        fake_go = bin_dir / "go"
        fake_go.write_text(f"#!/bin/sh\n{body}\n", encoding="utf-8")
        fake_go.chmod(0o755)

    def test_formats_with_the_toolchain_go_mod_pins(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            repo_root = Path(tmpdir)
            (repo_root / "go.mod").write_text(
                "module example.test\n\ngo 1.26.0\n\ntoolchain go1.26.12\n", encoding="utf-8"
            )
            pinned = repo_root / "go1.26.12" / "bin" / "gofmt"
            pinned.parent.mkdir(parents=True)
            pinned.write_text("#!/bin/sh\ncat\n", encoding="utf-8")
            self.write_fake_go(repo_root / "bin", f'echo "{repo_root}/$GOTOOLCHAIN"')

            path = f"{repo_root / 'bin'}{os.pathsep}{os.environ['PATH']}"
            with patch.dict("os.environ", {"PATH": path, "GOTOOLCHAIN": "auto"}):
                with patch("format_staged_go.REPO_ROOT", repo_root):
                    self.assertEqual(gofmt_command(), str(pinned))

    def test_go_directive_is_the_pin_without_a_toolchain_line(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            repo_root = Path(tmpdir)
            (repo_root / "go.mod").write_text("module example.test\n\ngo 1.26.0\n", encoding="utf-8")
            with patch("format_staged_go.REPO_ROOT", repo_root):
                self.assertEqual(pinned_toolchain(), "go1.26.0")

    def test_falls_back_with_a_warning_when_the_pinned_toolchain_is_unavailable(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            repo_root = Path(tmpdir)
            (repo_root / "go.mod").write_text("toolchain go1.26.12\n", encoding="utf-8")
            self.write_fake_go(repo_root / "bin", "exit 1")

            path = f"{repo_root / 'bin'}{os.pathsep}{os.environ['PATH']}"
            stderr = io.StringIO()
            with patch.dict("os.environ", {"PATH": path}):
                with patch("format_staged_go.REPO_ROOT", repo_root):
                    with contextlib.redirect_stderr(stderr):
                        self.assertEqual(gofmt_command(), "gofmt")
            self.assertIn("go1.26.12", stderr.getvalue())


if __name__ == "__main__":
    unittest.main()
