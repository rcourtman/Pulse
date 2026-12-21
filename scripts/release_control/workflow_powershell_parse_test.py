#!/usr/bin/env python3
"""Unit tests for workflow_powershell_parse."""

from __future__ import annotations

import shutil
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

import workflow_powershell_parse as wpp  # noqa: E402


def _labels(document: dict) -> list[str]:
    return [block.label for block in wpp.extract_blocks("wf.yml", document)]


class ExtractBlocksTest(unittest.TestCase):
    def test_explicit_shells_are_extracted(self) -> None:
        doc = {"jobs": {"j": {"runs-on": "ubuntu-24.04", "steps": [
            {"name": "a", "shell": "pwsh", "run": "Write-Host a"},
            {"name": "b", "shell": "powershell", "run": "Write-Host b"},
            {"name": "c", "shell": "bash", "run": "echo c"},
            {"name": "d", "run": "echo d"},
            {"name": "e", "uses": "actions/checkout@v4"},
        ]}}}
        self.assertEqual(_labels(doc), ["wf.yml:j:a", "wf.yml:j:b"])

    def test_windows_default_shell_is_pwsh(self) -> None:
        doc = {"jobs": {"w": {"runs-on": "windows-2025", "steps": [
            {"name": "npm", "run": "npm ci"},
            {"name": "bash", "shell": "bash", "run": "echo x"},
        ]}}}
        self.assertEqual(_labels(doc), ["wf.yml:w:npm"])

    def test_defaults_run_shell_applies(self) -> None:
        doc = {
            "defaults": {"run": {"shell": "pwsh"}},
            "jobs": {
                "a": {"runs-on": "ubuntu-24.04", "steps": [{"name": "s", "run": "x"}]},
                "b": {"runs-on": "ubuntu-24.04", "defaults": {"run": {"shell": "bash"}},
                      "steps": [{"name": "s", "run": "x"}]},
            },
        }
        self.assertEqual(_labels(doc), ["wf.yml:a:s"])

    def test_matrix_windows_steps_respect_non_windows_conditions(self) -> None:
        doc = {"jobs": {"m": {
            "runs-on": "${{ matrix.runner }}",
            "strategy": {"matrix": {"include": [
                {"runner": "ubuntu-24.04", "unix": True},
                {"runner": "windows-2025", "unix": False},
            ]}},
            "steps": [
                {"name": "all", "run": "npm ci"},
                {"name": "linux", "if": "runner.os == 'Linux'", "run": "x"},
                {"name": "mac", "if": "runner.os == 'macOS'", "run": "x"},
                {"name": "unix", "if": "${{ matrix.unix }}", "run": "x"},
                {"name": "notunix", "if": "${{ !matrix.unix }}", "run": "x"},
            ],
        }}}
        self.assertEqual(_labels(doc), ["wf.yml:m:all", "wf.yml:m:notunix"])

    def test_expressions_are_neutralised(self) -> None:
        doc = {"jobs": {"j": {"runs-on": "windows-2025", "steps": [
            {"name": "s", "run": 'Write-Host "${{ inputs.tag }}"'},
        ]}}}
        (block,) = wpp.extract_blocks("wf.yml", doc)
        self.assertEqual(block.source, 'Write-Host "0"')

    def test_repository_workflows_cover_stable_only_authenticode_step(self) -> None:
        labels = {block.label for block in wpp.collect_blocks()}
        self.assertIn(
            "build-release-candidate.yml:collect-windows-signing:"
            "Verify Authenticode signatures and write evidence",
            labels,
        )

    def test_missing_pwsh_fails_closed_by_default(self) -> None:
        original = wpp.shutil.which
        wpp.shutil.which = lambda _name: None
        try:
            self.assertEqual(wpp.main([]), 2)
            self.assertEqual(wpp.main(["--allow-missing-pwsh"]), 0)
        finally:
            wpp.shutil.which = original


@unittest.skipUnless(shutil.which("pwsh"), "pwsh not installed")
class ParserIntegrationTest(unittest.TestCase):
    def test_parser_flags_scope_qualified_colon_and_accepts_braced_form(self) -> None:
        pwsh = shutil.which("pwsh")
        assert pwsh
        results = wpp.parse_blocks([
            wpp.Block("bad", 'throw "Invalid status for $name: $($s.Status)."'),
            wpp.Block("good", 'throw "Invalid status for ${name}: $($s.Status)."'),
        ], pwsh)
        self.assertTrue(results[wpp.CANARY_NAME])
        self.assertTrue(results["bad"])
        self.assertEqual(results["good"], [])


if __name__ == "__main__":
    unittest.main()
