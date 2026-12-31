"""Select backend-only PRs using the entire base-to-tested-tree diff.

Symmetric to scripts/ci_component_only.py: when a pull request targeting main
changes only Go files under internal/, cmd/, pkg/, or tests/ (excluding every
Go file read or referenced by frontend-modern unit tests) plus optional
companion subsystem contract docs, the two Vitest frontend-unit shards are
skipped while frontend-build, frontend-checks (real-embed backend runtime),
script-smoke, test-compile, and all backend Go shards still run.
"""

import argparse
import re
import subprocess
import sys

from ci_browser_proof_only import COMMIT


BACKEND_GO_FILE = re.compile(
    rb"(?:internal|cmd|pkg|tests)/(?:[A-Za-z0-9_.-]+/)*[A-Za-z0-9_.-]+\.go"
)

# Go files read or referenced by frontend-modern unit tests (enforced repo-wide
# by scripts/tests/test_ci_backend_only.py). Any PR touching one of these keeps
# the full Vitest shards running.
EXCLUDED_GO_FILES = frozenset(
    {
        b"internal/alerts/canonical_metric.go",
        b"internal/alerts/config/normalize.go",
        b"internal/api/configapi/config_export_import_handlers.go",
        b"internal/api/configapi/setup_script_render.go",
        b"internal/api/diagnostics.go",
        b"internal/api/metrics_reporting_handlers.go",
        b"internal/api/recovery_handlers.go",
        b"internal/api/router.go",
        b"internal/api/router_routes_licensing.go",
        b"internal/api/router_routes_monitoring.go",
        b"internal/api/router_routes_registration.go",
        b"internal/api/security.go",
        b"internal/api/security_setup_fix.go",
        b"internal/api/system_settings.go",
        b"internal/config/availability.go",
        b"internal/config/config.go",
        b"internal/config/persistence.go",
        b"internal/dockeragent/cleanup.go",
        b"internal/dockeragent/collect.go",
        b"internal/dockeragent/container_update.go",
        b"internal/dockeragent/registry.go",
        b"internal/hostagent/availability.go",
        b"internal/license/conversion/events.go",
        b"internal/license/metering/event.go",
        b"internal/models/models.go",
        b"internal/monitoring/availability_probe_agent.go",
        b"internal/monitoring/guest_disk_stability.go",
        b"internal/recovery/mapper/truenas/mapper.go",
        b"internal/recovery/model/types.go",
        b"internal/telemetry/telemetry.go",
        b"internal/unifiedresources/adapters.go",
        b"internal/unifiedresources/metrics.go",
        b"internal/unifiedresources/types.go",
        b"internal/updates/manager.go",
        b"pkg/licensing/conversion_events.go",
        b"pkg/licensing/features.go",
        b"pkg/licensing/metering/event.go",
        b"pkg/server/server.go",
    }
)

# Companion subsystem contract docs required by canonical_completion_guard.py
# on backend PRs. Exclude unified-resources.md (referenced by
# frontend-modern/scripts/__tests__/feature-release-audit.test.mjs).
SUBSYSTEM_CONTRACT_DOC = re.compile(
    rb"docs/release-control/v6/internal/subsystems/([a-z0-9-]+\.md)"
)
EXCLUDED_SUBSYSTEM_CONTRACT_SLUGS = frozenset({b"unified-resources.md"})

# Companion static documentation tests under scripts/tests/ updated alongside
# backend Go changes. script-smoke still runs every scripts/tests/ suite on
# backend-only PRs, and test_ci_backend_only.py enforces repo-wide that no
# frontend-modern test reads these files.
COMPANION_DOC_TEST = re.compile(
    rb"scripts/tests/test_[A-Za-z0-9_]+_docs\.py"
)

# Include both sides of every change. A symlink, submodule, executable or
# type change at a backend-looking path is outside this contract.
REGULAR_CHANGE = re.compile(
    rb":(?:100644 100644 [a-f0-9]+ [a-f0-9]+ M|"
    rb"000000 100644 [a-f0-9]+ [a-f0-9]+ A|"
    rb"100644 000000 [a-f0-9]+ [a-f0-9]+ D)"
)


def is_admitted_backend_go_file(path):
    if path in EXCLUDED_GO_FILES:
        return False
    return bool(BACKEND_GO_FILE.fullmatch(path))


def is_admitted_companion_subsystem_doc(path):
    match = SUBSYSTEM_CONTRACT_DOC.fullmatch(path)
    return bool(match and match.group(1) not in EXCLUDED_SUBSYSTEM_CONTRACT_SLUGS)


def is_admitted_companion_doc_test(path):
    return bool(COMPANION_DOC_TEST.fullmatch(path))


def backend_only_diff(base, head):
    if not COMMIT.fullmatch(base) or not COMMIT.fullmatch(head):
        return False
    try:
        # A stale event base can hide a frontend revert in the tested merge.
        # The raw first parent is available even in Actions' depth-one clone.
        commit = subprocess.check_output(["git", "cat-file", "commit", head], timeout=30)
        if commit.split(b"\n", 2)[1:2] != [b"parent " + base.encode("ascii")]:
            return False
        raw = subprocess.check_output(
            ["git", "diff", "--raw", "--no-ext-diff", "--no-renames", "-z", base, head, "--"],
            timeout=30,
        )
    except (OSError, subprocess.SubprocessError) as error:
        print(f"Backend-only diff unavailable: {error}", file=sys.stderr)
        return False
    records = raw.split(b"\0")
    if records.pop() != b"" or len(records) % 2:
        return False
    has_backend_go = False
    for header, path in zip(records[::2], records[1::2]):
        if not REGULAR_CHANGE.fullmatch(header):
            return False
        if is_admitted_backend_go_file(path):
            has_backend_go = True
        elif not (
            is_admitted_companion_subsystem_doc(path)
            or is_admitted_companion_doc_test(path)
        ):
            return False
    return has_backend_go


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base", required=True)
    parser.add_argument("--head", required=True)
    args = parser.parse_args()
    print("true" if backend_only_diff(args.base, args.head) else "false")
