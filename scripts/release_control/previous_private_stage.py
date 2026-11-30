#!/usr/bin/env python3
"""Find the acknowledged child of this release run, not a similar build."""

from __future__ import annotations

import json
import os
import re
import subprocess
import sys
import time


JOB_NAME = "stage_private_pro_runtime"
DISPATCH_STEP = "Dispatch private Pro runtime staging"
RUN_ID = r"[1-9][0-9]{0,18}"
FINISHED_DISPATCH = {"success", "failure", "cancelled", "timed_out", "startup_failure"}
MAX_READ_ATTEMPTS = 3
RETRY_DELAYS = (1.0, 2.0)
RESPONSE_STATUS = re.compile(rb"^HTTP/[0-9]+(?:\.[0-9]+)? ([1-5][0-9]{2})(?:[ \r\n]|$)")
HTTP_STATUS = re.compile(r"\bHTTP\s+([1-5][0-9]{2})\b")
TRANSIENT_HTTP_CODES = frozenset({429, 500, 502, 503, 504})
TRANSIENT_NETWORK_MARKERS = (
    "connection reset",
    "unexpected eof",
    "eof",
    "tls handshake timeout",
    "i/o timeout",
    "temporary failure",
    "no such host",
)
# GitHub's raw job log prefixes stdout lines with a UTC timestamp. Match
# only the fixed acknowledgement from the POST step, not a later watcher,
# script echoes, links, or child logs. Every attempt runs the same immutable
# workflow source; only an exact, completed parent job's log is read here.
ACK = re.compile(
    rf"^\d{{4}}-\d{{2}}-\d{{2}}T\d{{2}}:\d{{2}}:\d{{2}}(?:\.\d+)?Z "
    rf"Acknowledged private Pro build dispatch run ({RUN_ID}) in rcourtman/pulse-enterprise\.\r?$",
    re.MULTILINE,
)


class EvidenceError(ValueError):
    pass


def _classify_read_error(exc: Exception) -> tuple[str, bool]:
    if isinstance(exc, subprocess.TimeoutExpired):
        return "timeout", True
    if isinstance(exc, subprocess.CalledProcessError):
        raw_stderr = exc.stderr
        if isinstance(raw_stderr, bytes):
            stderr_text = raw_stderr.decode("utf-8", errors="replace")
        else:
            stderr_text = str(raw_stderr or "")
        match = HTTP_STATUS.search(stderr_text)
        if match:
            status = int(match.group(1))
            return f"exit {exc.returncode}, HTTP {status}", status in TRANSIENT_HTTP_CODES
        lowered = stderr_text.lower()
        if any(marker in lowered for marker in TRANSIENT_NETWORK_MARKERS):
            return f"exit {exc.returncode}, transient network error", True
        return f"exit {exc.returncode}", False
    return "os-error", False


def _read_failure_facts(exc: Exception) -> str:
    """Emit only fixed metadata, never captured URLs, headers, bodies or errors.

    These facts are diagnostic, not a new retry classifier. In particular an
    unclassified nonzero exit stays non-retryable, even with a response status.
    """
    if not isinstance(exc, (subprocess.CalledProcessError, subprocess.TimeoutExpired)):
        return ""

    def as_bytes(value: bytes | str | None) -> bytes:
        return value.encode("utf-8", errors="replace") if isinstance(value, str) else value or b""

    stdout, stderr = as_bytes(exc.stdout), as_bytes(exc.stderr)
    status = RESPONSE_STATUS.match(stdout)
    response = f", response HTTP {status[1].decode('ascii')}" if status else ""
    return f"{response}, stdout {len(stdout)} bytes, stderr {len(stderr)} bytes"


def read_api(endpoint: str, label: str = "GitHub API") -> str:
    last_cause = "unknown"
    for attempt in range(MAX_READ_ATTEMPTS):
        try:
            command = ["gh", "api", endpoint]
            if endpoint.endswith("/logs"):
                # Raw logs are not JSON and can include ANSI escape sequences
                # from runner steps. Pass --allow-escape-sequences so gh returns
                # the captured bytes instead of failing with exit 1, and
                # --include so a failed read retains its numeric status.
                # ACK matching ignores headers; no captured headers are printed.
                command.extend(["--include", "--allow-escape-sequences"])
            response = subprocess.run(command, capture_output=True, timeout=30, check=True)
            break
        except (OSError, subprocess.SubprocessError) as exc:
            last_cause, retryable = _classify_read_error(exc)
            last_cause += _read_failure_facts(exc)
            if retryable and attempt + 1 < MAX_READ_ATTEMPTS:
                delay = RETRY_DELAYS[min(attempt, len(RETRY_DELAYS) - 1)]
                if delay > 0:
                    time.sleep(delay)
                continue
            raise EvidenceError(
                f"could not read the exact prior staging job evidence ({label}: {last_cause})"
            ) from None
    if len(response.stdout) > 2 * 1024 * 1024:
        raise EvidenceError("prior staging job evidence exceeded the read limit")
    return response.stdout.decode("utf-8")


def previous_child(repository: str, run_id: str, attempt: str, source: str) -> str:
    if not (
        re.fullmatch(r"[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+", repository)
        and re.fullmatch(RUN_ID, run_id)
        and re.fullmatch(r"[1-9][0-9]?", attempt)
        and re.fullmatch(r"[0-9a-f]{40}", source)
    ):
        raise EvidenceError("invalid release run identity")

    root = f"repos/{repository}/actions"
    for earlier in range(int(attempt) - 1, 0, -1):
        metadata = json.loads(
            read_api(f"{root}/runs/{run_id}/attempts/{earlier}/jobs?per_page=100", f"attempt {earlier} job list")
        )
        jobs = metadata["jobs"]
        if not isinstance(jobs, list) or metadata["total_count"] != len(jobs):
            raise EvidenceError(f"incomplete attempt {earlier} job evidence")
        stage_jobs = [job for job in jobs if job["name"] == JOB_NAME]
        if len(stage_jobs) != 1:
            raise EvidenceError(f"attempt {earlier} does not identify one staging job")
        job = stage_jobs[0]
        job_id = str(job["id"])
        if not (
            re.fullmatch(RUN_ID, job_id)
            and job["run_id"] == int(run_id)
            and job["run_attempt"] == earlier
            and job["head_sha"] == source
            and job["status"] == "completed"
            and isinstance(job["conclusion"], str)
            and job["conclusion"]
        ):
            raise EvidenceError(f"attempt {earlier} staging job identity or result did not match")
        dispatch = [step for step in job["steps"] if step["name"] == DISPATCH_STEP]
        if job["conclusion"] == "skipped" and not dispatch:
            continue
        if len(dispatch) != 1 or dispatch[0]["status"] != "completed":
            raise EvidenceError(f"attempt {earlier} has no definite dispatch step result")
        conclusion = dispatch[0]["conclusion"]
        if conclusion == "skipped":
            # This attempt could not POST. An older attempt may still own a
            # child, even if this one did not reach the watcher or its log.
            continue
        if job["conclusion"] == "skipped" or conclusion not in FINISHED_DISPATCH:
            raise EvidenceError(f"attempt {earlier} has no definite dispatch step result")

        children = ACK.findall(
            read_api(f"{root}/jobs/{job_id}/logs", f"attempt {earlier} staging job {job_id} log")
        )
        if len(children) != 1:
            raise EvidenceError(f"attempt {earlier} has no unique child acknowledgement; dispatch may have been accepted")
        return children[0]

    # Original execution or every earlier dispatch step definitely skipped.
    return ""


def main() -> int:
    try:
        child = previous_child(*(os.environ[name] for name in (
            "GITHUB_REPOSITORY", "GITHUB_RUN_ID", "GITHUB_RUN_ATTEMPT", "GITHUB_SHA",
        )))
        with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf-8") as output:
            output.write(f"child_id={child}\n")
    except EvidenceError as exc:
        print(f"::error::Private staging retry stopped: {exc}.", file=sys.stderr)
        return 1
    except (KeyError, TypeError, ValueError, OSError):
        print("::error::Private staging retry stopped: invalid or unavailable evidence.", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
