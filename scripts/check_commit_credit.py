#!/usr/bin/env python3
"""Reject commits that credit a coding tool as their author.

Pulse discloses how it is developed in docs/AI_TRANSPARENCY.md. Tool credit in
a commit puts the tool in the public contributor list, and only a history
rewrite removes it from main, so it has to be caught before it lands.
"""

from __future__ import annotations

import argparse
from pathlib import Path
import re
import subprocess
import sys


MESSAGE_CREDIT = re.compile(
    r"^\s*(?:co-authored-by:.*(?:\bclaude\b|@anthropic\.com)"
    r"|claude-session:"
    r"|[\W_]*generated (?:by|with) \[?claude\b"
    r"|.*https://claude\.ai/code/(?:project|session)"
    r"|<!-- claude-projects-attribution:)",
    re.IGNORECASE,
)
IDENTITY_CREDIT = re.compile(r"@anthropic\.com>$", re.IGNORECASE)
HELP = (
    "Remove the credit and commit again: `git commit --amend` for the last commit, "
    "with `--reset-author` when the tool is the author, or `git rebase -i` for an earlier one."
)


def message_problems(message: str) -> list[str]:
    return [line.strip() for line in message.splitlines() if MESSAGE_CREDIT.search(line)]


def commit_problems(commit: str) -> list[str]:
    shown = subprocess.run(
        ["git", "show", "-s", "--format=%an <%ae>%n%cn <%ce>%n%B", commit],
        check=True,
        capture_output=True,
        text=True,
    ).stdout
    author, committer, message = shown.split("\n", 2)
    problems = [
        f"{role} is {identity}"
        for role, identity in (("author", author), ("committer", committer))
        if IDENTITY_CREDIT.search(identity)
    ]
    return problems + message_problems(message)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    source = parser.add_mutually_exclusive_group(required=True)
    source.add_argument("--message-file", type=Path, help="commit message to check")
    source.add_argument("--range", help="commit range to check, such as main..HEAD")
    args = parser.parse_args()

    failures: list[str] = []
    if args.message_file:
        failures = message_problems(args.message_file.read_text(encoding="utf-8"))
    else:
        commits = subprocess.run(
            ["git", "rev-list", "--reverse", args.range, "--"],
            check=True,
            capture_output=True,
            text=True,
        ).stdout.split()
        for commit in commits:
            failures += [f"{commit[:12]}: {problem}" for problem in commit_problems(commit)]

    for failure in failures:
        print(f"commit credits a coding tool: {failure}", file=sys.stderr)
    if failures:
        print(HELP, file=sys.stderr)
    return 1 if failures else 0


if __name__ == "__main__":
    sys.exit(main())
