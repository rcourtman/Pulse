#!/usr/bin/env python3
"""Parse every PowerShell run block in .github/workflows with the real parser.

A workflow PowerShell syntax error only surfaces when the job runs, and some
jobs (stable Authenticode collection, signed Windows auto-update) only run on
the stable release path.  This check extracts every step that GitHub executes
under pwsh/powershell -- explicit ``shell``, ``defaults.run.shell`` and the
implicit pwsh default of Windows runners -- and parses it with
``[System.Management.Automation.Language.Parser]::ParseFile`` so a parse error
fails governance on the pull request instead of a stable promotion.

A known-bad canary block is always parsed too; if it does not fail, the parser
invocation itself is broken and the check fails closed.
"""

from __future__ import annotations

import argparse
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
from dataclasses import dataclass
from pathlib import Path

import yaml

REPO_ROOT = Path(__file__).resolve().parents[2]
WORKFLOW_DIR = REPO_ROOT / ".github" / "workflows"
POWERSHELL_SHELLS = {"pwsh", "powershell"}
EXPRESSION = re.compile(r"\$\{\{.*?\}\}", re.DOTALL)
NON_WINDOWS_IF = re.compile(
    r"runner\.os\s*==\s*'(?:Linux|macOS)'|(?<!!)\bmatrix\.unix\b"
)
CANARY_NAME = "__parser_canary__"
CANARY_SOURCE = '$name = "x"\nthrow "Invalid status for $name: broken."\n'

DRIVER = r"""
$ErrorActionPreference = 'Stop'
$manifest = Get-Content -LiteralPath $env:PULSE_WORKFLOW_PS_MANIFEST -Raw | ConvertFrom-Json
$results = @()
foreach ($entry in $manifest) {
  $tokens = $null
  $errors = $null
  [void][System.Management.Automation.Language.Parser]::ParseFile($entry.path, [ref]$tokens, [ref]$errors)
  $results += [pscustomobject]@{
    label = $entry.label
    errors = @($errors | ForEach-Object { 'line ' + $_.Extent.StartLineNumber + ': ' + $_.Message })
  }
}
[Console]::Out.WriteLine('PULSE_WORKFLOW_PS_RESULTS ' + (ConvertTo-Json -InputObject @($results) -Depth 4 -Compress))
"""


@dataclass(frozen=True)
class Block:
    label: str
    source: str


def _shell(mapping: object) -> str | None:
    if not isinstance(mapping, dict):
        return None
    defaults = mapping.get("defaults")
    if isinstance(defaults, dict) and isinstance(defaults.get("run"), dict):
        shell = defaults["run"].get("shell")
        if isinstance(shell, str):
            return shell.strip()
    return None


def _runs_on_windows(job: dict) -> bool:
    texts: list[str] = []
    runs_on = job.get("runs-on")
    if isinstance(runs_on, str):
        texts.append(runs_on)
    elif isinstance(runs_on, list):
        texts.extend(str(item) for item in runs_on)
    elif isinstance(runs_on, dict):
        texts.append(json.dumps(runs_on))
    strategy = job.get("strategy")
    if isinstance(strategy, dict) and isinstance(strategy.get("matrix"), dict):
        texts.append(json.dumps(strategy["matrix"]))
    return any("windows" in text.lower() for text in texts)


def _step_excluded_from_windows(step: dict) -> bool:
    condition = step.get("if")
    return isinstance(condition, str) and bool(NON_WINDOWS_IF.search(condition))


def extract_blocks(workflow_name: str, document: object) -> list[Block]:
    if not isinstance(document, dict):
        return []
    workflow_shell = _shell(document)
    jobs = document.get("jobs")
    if not isinstance(jobs, dict):
        return []
    blocks: list[Block] = []
    for job_id, job in jobs.items():
        if not isinstance(job, dict) or not isinstance(job.get("steps"), list):
            continue
        job_shell = _shell(job) or workflow_shell
        windows = _runs_on_windows(job)
        for index, step in enumerate(job["steps"], start=1):
            if not isinstance(step, dict) or not isinstance(step.get("run"), str):
                continue
            shell = step.get("shell")
            shell = shell.strip() if isinstance(shell, str) else job_shell
            if shell is None:
                if not windows or _step_excluded_from_windows(step):
                    continue
                shell = "pwsh"
            if shell.split()[0] not in POWERSHELL_SHELLS:
                continue
            name = step.get("name") or step.get("id") or f"step {index}"
            label = f"{workflow_name}:{job_id}:{name}"
            blocks.append(Block(label, EXPRESSION.sub("0", step["run"])))
    return blocks


def collect_blocks(workflow_dir: Path = WORKFLOW_DIR) -> list[Block]:
    blocks: list[Block] = []
    for path in sorted(workflow_dir.glob("*.y*ml")):
        document = yaml.safe_load(path.read_text(encoding="utf-8"))
        blocks.extend(extract_blocks(path.name, document))
    return blocks


def parse_blocks(blocks: list[Block], pwsh: str) -> dict[str, list[str]]:
    with tempfile.TemporaryDirectory(prefix="workflow-ps-parse-") as tmp:
        manifest = []
        for index, block in enumerate([Block(CANARY_NAME, CANARY_SOURCE), *blocks]):
            path = Path(tmp) / f"block{index}.ps1"
            path.write_text(block.source, encoding="utf-8")
            manifest.append({"label": block.label, "path": str(path)})
        manifest_path = Path(tmp) / "manifest.json"
        manifest_path.write_text(json.dumps(manifest), encoding="utf-8")
        env = dict(os.environ, PULSE_WORKFLOW_PS_MANIFEST=str(manifest_path))
        completed = subprocess.run(
            [pwsh, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", DRIVER],
            env=env,
            capture_output=True,
            text=True,
            check=False,
            timeout=300,
        )
    for line in completed.stdout.splitlines():
        if line.startswith("PULSE_WORKFLOW_PS_RESULTS "):
            results = json.loads(line.split(" ", 1)[1])
            return {item["label"]: list(item.get("errors") or []) for item in results}
    raise RuntimeError(
        f"pwsh parser driver produced no results (exit {completed.returncode}): "
        f"{completed.stderr.strip()[:2000]}"
    )


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--workflow-dir", type=Path, default=WORKFLOW_DIR)
    parser.add_argument(
        "--allow-missing-pwsh",
        action="store_true",
        help="local use only: list blocks and exit 0 when pwsh is unavailable",
    )
    args = parser.parse_args(argv)
    blocks = collect_blocks(args.workflow_dir)
    pwsh = shutil.which("pwsh")
    if pwsh is None:
        print(f"pwsh not found; {len(blocks)} PowerShell workflow blocks not parsed", file=sys.stderr)
        return 0 if args.allow_missing_pwsh else 2
    results = parse_blocks(blocks, pwsh)
    if not results.get(CANARY_NAME):
        print("parser canary did not fail; PowerShell parse check is not trustworthy", file=sys.stderr)
        return 3
    failures = 0
    for block in blocks:
        if block.label not in results:
            print(f"{block.label}: no parser result", file=sys.stderr)
            failures += 1
            continue
        for error in results[block.label]:
            print(f"{block.label}: {error}", file=sys.stderr)
            failures += 1
    print(f"parsed {len(blocks)} PowerShell workflow blocks; {failures} problem(s)")
    return 1 if failures else 0


if __name__ == "__main__":
    sys.exit(main())
