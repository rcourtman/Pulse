"""Select component PRs using the entire base-to-tested-tree diff."""

import argparse
import re
import subprocess
import sys

from ci_browser_proof_only import COMMIT, RECEIPT
from ci_docs_only import DOC_SUITES, is_committed_static_help_witness


SOURCE_DIR = rb"frontend-modern/src/(?:components|features)/(?:[A-Za-z0-9_-]+/)*"
COMPONENT = re.compile(SOURCE_DIR + rb"[A-Za-z][A-Za-z0-9_-]*\.tsx")
COMPONENT_STYLE = re.compile(SOURCE_DIR + rb"[A-Za-z][A-Za-z0-9_-]*\.css")
FEATURE_HELPER = re.compile(
    rb"frontend-modern/src/features/(?:[A-Za-z0-9_-]+/)*[A-Za-z][A-Za-z0-9_-]*\.ts"
)
COMPONENT_HELPER = re.compile(
    rb"frontend-modern/src/components/(?:[A-Za-z0-9_-]+/)*[A-Za-z][A-Za-z0-9_-]*\.ts"
)
PAGE_COMPONENT = re.compile(
    rb"frontend-modern/src/pages/[A-Za-z][A-Za-z0-9_-]*\.tsx"
)
STORE_MODULE = re.compile(
    rb"frontend-modern/src/stores/[A-Za-z][A-Za-z0-9_-]*\.ts"
)
UTIL_MODULE = re.compile(
    rb"frontend-modern/src/utils/[A-Za-z][A-Za-z0-9_-]*\.ts"
)
API_MODULE = re.compile(
    rb"frontend-modern/src/api/[A-Za-z][A-Za-z0-9_-]*\.ts"
)
HOOK_MODULE = re.compile(
    rb"frontend-modern/src/hooks/[A-Za-z][A-Za-z0-9_-]*\.ts"
)
TYPE_MODULE = re.compile(
    rb"frontend-modern/src/types/[A-Za-z][A-Za-z0-9_-]*\.ts"
)
I18N_MODULE = re.compile(
    rb"frontend-modern/src/i18n/(?:[A-Za-z][A-Za-z0-9_-]*|messages\.[a-z]{2}(?:-[A-Za-z]{2,4})?)\.ts"
)
APP_SHELL_COMPONENTS = frozenset(
    {
        b"frontend-modern/src/App.tsx",
        b"frontend-modern/src/AppLayout.tsx",
        b"frontend-modern/src/useAppRuntimeState.ts",
        b"frontend-modern/src/index.css",
        b"frontend-modern/src/tailwind-palette.css",
    }
)
APP_SHELL_TEST = re.compile(
    rb"frontend-modern/src/__tests__/(?:App|AppLayout|useAppRuntimeState)(?:\.[A-Za-z0-9_-]+)*\.(?:test|spec)\.tsx?"
)
COMPANION_RELEASE_NOTES = b"docs/releases/RELEASE_NOTES_UNRELEASED.md"
COMPANION_BUNDLESIZE = b"frontend-modern/.bundlesize.json"
EXCLUDED_UTIL_STEMS = frozenset(
    {
        b"agentInstallCommand",
        b"apiClient",
        b"featureReleases",
        b"workloads",
    }
)
EXCLUDED_UTIL_MODULES = frozenset(
    b"frontend-modern/src/utils/" + stem + b".ts" for stem in EXCLUDED_UTIL_STEMS
)
EXCLUDED_UTIL_TEST = re.compile(
    rb"frontend-modern/src/utils/(?:__tests__/)?"
    rb"(?:" + b"|".join(sorted(EXCLUDED_UTIL_STEMS)) + rb")"
    rb"(?:\.[A-Za-z0-9_-]+)*\.(?:test|spec)\.tsx?"
)
EXCLUDED_API_STEMS = frozenset(
    {
        b"agentCapabilities",
        b"connections",
        b"settings",
    }
)
EXCLUDED_API_MODULES = frozenset(
    b"frontend-modern/src/api/" + stem + b".ts" for stem in EXCLUDED_API_STEMS
)
EXCLUDED_API_TEST = re.compile(
    rb"frontend-modern/src/api/(?:__tests__/)?"
    rb"(?:" + b"|".join(sorted(EXCLUDED_API_STEMS)) + rb")"
    rb"(?:\.[A-Za-z0-9_-]+)*\.(?:test|spec)\.tsx?"
)
TEST = re.compile(
    rb"(?:"
    + SOURCE_DIR
    + rb"[A-Za-z0-9_.-]+\.(?:test|spec)\.tsx?|"
    + rb"frontend-modern/src/(?:pages|stores|utils|api|hooks|types|i18n)/(?:__tests__/)?"
    + rb"[A-Za-z0-9_.-]+\.(?:test|spec)\.tsx?"
    + rb")"
)
# Shipped mirrored Help guides that have zero references in any Go file skipped
# by component-only CI (enforced repo-wide by test_ci_component_only.py) and do
# not trigger issue-triage checks. Companion Help guides and static Help doc
# parity tests never admit component-only on their own; they ride along only
# with an admitted frontend component change, while check_docs_mirror.py,
# Script smoke tests, Public docs, and Core E2E still run.
COMPANION_DOC = re.compile(
    rb"(?:docs|frontend-modern/public/docs)/([A-Za-z0-9_-]+\.md)"
)
ADMITTED_COMPANION_DOC_SLUGS = frozenset(
    {
        b"AI_AUTONOMY.md",
        b"AI_PATROL_QUALIFICATION.md",
        b"AI_TRANSPARENCY.md",
        b"ALERTING.md",
        b"ARCHITECTURE.md",
        b"AUDIT_LOGGING.md",
        b"AVAILABILITY.md",
        b"CENTRALIZED_MANAGEMENT.md",
        b"CLOUD.md",
        b"CLOUD_COMPANION.md",
        b"CODE_SIGNING_POLICY.md",
        b"CONTRIBUTING.md",
        b"DEPLOYMENT_MODELS.md",
        b"MAIL_GATEWAY.md",
        b"MAP.md",
        b"METRICS_HISTORY.md",
        b"MIGRATION.md",
        b"MIGRATION_UNIFIED_NAV.md",
        b"OIDC.md",
        b"OPERATIONAL_TRUST.md",
        b"PRIVACY.md",
        b"PRODUCTION_SECURITY.md",
        b"PULSE_PRO.md",
        b"RELAY.md",
        b"RELEASE_PROCESS.md",
        b"SECURITY_REVIEW.md",
        b"STORAGE_ARCHITECTURE.md",
        b"UNIFIED_RESOURCES.md",
        b"VM_DISK_MONITORING.md",
        b"WHAT_HAPPENED_OVERNIGHT.md",
        b"ZFS_MONITORING.md",
    }
)
# Subsystem contract docs required by canonical_completion_guard.py on frontend
# PRs. Canonical Governance unconditionally runs `go test ./internal/repoctl
# -count=1` on every PR, and Script smoke tests still run under component-only
# CI. Exclude deployment-installability.md (read by skipped scripts/installtests)
# and all JSON/schema files. Enforced repo-wide by test_ci_component_only.py.
SUBSYSTEM_CONTRACT_DOC = re.compile(
    rb"docs/release-control/v6/internal/subsystems/([a-z0-9-]+\.md)"
)
ADMITTED_SUBSYSTEM_CONTRACT_SLUGS = frozenset(
    {
        b"agent-lifecycle.md",
        b"ai-runtime.md",
        b"alerts.md",
        b"api-contracts.md",
        b"cloud-paid.md",
        b"frontend-primitives.md",
        b"monitoring.md",
        b"notifications.md",
        b"organization-settings.md",
        b"patrol-intelligence.md",
        b"performance-and-scalability.md",
        b"relay-runtime.md",
        b"security-privacy.md",
        b"storage-recovery.md",
        b"unified-resources.md",
    }
)
# Companion Playwright E2E specs and visual snapshots updated alongside
# frontend components. Core E2E Tests and Script smoke tests still run; shared
# harness helpers, configs, and scripts stay excluded.
COMPANION_E2E_SPEC = re.compile(
    rb"tests/integration/tests/[A-Za-z0-9_.-]+\.spec\.ts"
)
COMPANION_E2E_SNAPSHOT = re.compile(
    rb"tests/integration/tests/[A-Za-z0-9_.-]+\.spec\.ts-snapshots/[A-Za-z0-9_.-]+\.png"
)
# Include both sides of every change. A symlink, submodule, executable or
# type change at a component-looking path is outside this contract.
REGULAR_CHANGE = re.compile(
    rb":(?:100644 100644 [a-f0-9]+ [a-f0-9]+ M|"
    rb"000000 100644 [a-f0-9]+ [a-f0-9]+ A|"
    rb"100644 000000 [a-f0-9]+ [a-f0-9]+ D)"
)


def is_admitted_component_source(path):
    if b"/__tests__/" in path:
        return False
    if path in EXCLUDED_UTIL_MODULES or path in EXCLUDED_API_MODULES:
        return False
    return bool(
        path in APP_SHELL_COMPONENTS
        or COMPONENT.fullmatch(path)
        or COMPONENT_STYLE.fullmatch(path)
        or FEATURE_HELPER.fullmatch(path)
        or COMPONENT_HELPER.fullmatch(path)
        or PAGE_COMPONENT.fullmatch(path)
        or STORE_MODULE.fullmatch(path)
        or UTIL_MODULE.fullmatch(path)
        or API_MODULE.fullmatch(path)
        or HOOK_MODULE.fullmatch(path)
        or TYPE_MODULE.fullmatch(path)
        or I18N_MODULE.fullmatch(path)
    )


def is_admitted_component_test(path):
    if EXCLUDED_UTIL_TEST.fullmatch(path) or EXCLUDED_API_TEST.fullmatch(path):
        return False
    return bool(TEST.fullmatch(path) or APP_SHELL_TEST.fullmatch(path))


def is_admitted_companion_doc(path):
    if path == COMPANION_RELEASE_NOTES:
        return True
    match = COMPANION_DOC.fullmatch(path)
    return bool(match and match.group(1) in ADMITTED_COMPANION_DOC_SLUGS)


def is_admitted_companion_doc_test(path, head=None, is_delete=False):
    if path in DOC_SUITES:
        return True
    if is_delete or head is None:
        return False
    return is_committed_static_help_witness(head, path)


def is_admitted_subsystem_contract_doc(path):
    match = SUBSYSTEM_CONTRACT_DOC.fullmatch(path)
    return bool(match and match.group(1) in ADMITTED_SUBSYSTEM_CONTRACT_SLUGS)


def is_admitted_companion_e2e_file(path):
    return bool(
        COMPANION_E2E_SPEC.fullmatch(path)
        or COMPANION_E2E_SNAPSHOT.fullmatch(path)
    )


def component_only_diff(base, head):
    if not COMMIT.fullmatch(base) or not COMMIT.fullmatch(head):
        return False
    try:
        # A stale event base can hide a backend revert in the tested merge.
        # The raw first parent is available even in Actions' depth-one clone.
        commit = subprocess.check_output(["git", "cat-file", "commit", head], timeout=30)
        if commit.split(b"\n", 2)[1:2] != [b"parent " + base.encode("ascii")]:
            return False
        raw = subprocess.check_output(
            ["git", "diff", "--raw", "--no-ext-diff", "--no-renames", "-z", base, head, "--"],
            timeout=30,
        )
    except (OSError, subprocess.SubprocessError) as error:
        print(f"Component diff unavailable: {error}", file=sys.stderr)
        return False
    records = raw.split(b"\0")
    if records.pop() != b"" or len(records) % 2:
        return False
    has_component = False
    for header, path in zip(records[::2], records[1::2]):
        if not REGULAR_CHANGE.fullmatch(header):
            return False
        if is_admitted_component_source(path):
            has_component = True
        elif not (
            is_admitted_component_test(path)
            or path == COMPANION_BUNDLESIZE
            or RECEIPT.fullmatch(path)
            or is_admitted_companion_doc(path)
            or is_admitted_companion_doc_test(
                path, head=head, is_delete=header.endswith(b" D")
            )
            or is_admitted_subsystem_contract_doc(path)
            or is_admitted_companion_e2e_file(path)
        ):
            return False
    return has_component


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base", required=True)
    parser.add_argument("--head", required=True)
    args = parser.parse_args()
    print("true" if component_only_diff(args.base, args.head) else "false")
