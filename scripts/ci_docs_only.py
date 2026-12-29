#!/usr/bin/env python3
"""Classify documentation, diagnostic recipes and mirrored Help edits.

Public docs already runs these suites and mirror/link checks. The two diagnostic
recipes have a distinct route: the caller must run both in a required check
before marking application CI inapplicable. Only a nonempty diff exclusively
of those two paths can take that route. The workflow limits both routes to main.
Post-merge Help routing additionally requires a direct main push with only
modifications to existing mirror pairs and rendered Help tests.
"""

import argparse
import ast
from pathlib import Path
import re
import subprocess
import sys
import unittest


COMMIT = re.compile(r"[0-9a-f]{40}")
STATIC_HELP_WITNESS_PATH = re.compile(rb"scripts/tests/test_[a-z0-9_]+_docs\.py")
LEGACY_STATIC_HELP_WITNESS_PATHS = frozenset({
    b"scripts/tests/test_api_reference_routes.py",
    b"scripts/tests/test_pve_helper_guidance.py",
})
STATIC_HELP_WITNESS_IMPORTS = frozenset({"__future__", "json", "pathlib", "re", "unittest"})
FORBIDDEN_WITNESS_CALLS = frozenset({
    "__import__", "eval", "exec", "compile", "open", "breakpoint", "input",
    "getattr", "setattr", "delattr", "globals", "locals", "vars",
})
FORBIDDEN_WITNESS_ATTRS = frozenset({
    "write_text", "write_bytes", "unlink", "rmdir", "mkdir", "rename",
    "chmod", "lchmod", "symlink_to", "hardlink_to", "touch", "open",
    "__import__", "__builtins__", "__subclasses__", "__globals__",
    "__loader__", "__spec__", "__code__", "__class__",
})
DIAGNOSTIC_RECIPES = frozenset({
    b"scripts/tests/test_troubleshooting_logs.py",
    b"scripts/tests/test_vm_disk_diagnostics.py",
})
DOC_SUITES = frozenset({
    b"scripts/tests/test_actions_patrol_and_resources_auth_docs.py",
    b"scripts/tests/test_admin_docs.py",
    b"scripts/tests/test_agent_auth_docs.py",
    b"scripts/tests/test_agent_docs.py",
    b"scripts/tests/test_agent_helper_update_docs.py",
    b"scripts/tests/test_agent_log_docs.py",
    b"scripts/tests/test_agent_profile_docs.py",
    b"scripts/tests/test_agent_storage_docs.py",
    b"scripts/tests/test_agent_uninstall_docs.py",
    b"scripts/tests/test_agent_unlink_docs.py",
    b"scripts/tests/test_agent_update_and_availability_auth_docs.py",
    b"scripts/tests/test_alert_intent_policy_api_docs.py",
    b"scripts/tests/test_alerting_and_org_auth_docs.py",
    b"scripts/tests/test_alerting_outage_help_docs.py",
    b"scripts/tests/test_api_auth_docs.py",
    b"scripts/tests/test_api_business_branding_docs.py",
    b"scripts/tests/test_api_maintenance_and_registration_docs.py",
    b"scripts/tests/test_api_reference_routes.py",
    b"scripts/tests/test_api_secret_body_docs.py",
    b"scripts/tests/test_audit_recovery_docs.py",
    b"scripts/tests/test_authentication_diagnostic_docs.py",
    b"scripts/tests/test_auto_update_channels_and_pro_docs.py",
    b"scripts/tests/test_availability_help_docs.py",
    b"scripts/tests/test_bootstrap_import_docs.py",
    b"scripts/tests/test_cloud_companion_and_patrol_help_docs.py",
    b"scripts/tests/test_cloud_migration_docs.py",
    b"scripts/tests/test_configuration_auth_docs.py",
    b"scripts/tests/test_deployment_update_docs.py",
    b"scripts/tests/test_docker_registry_docs.py",
    b"scripts/tests/test_docker_resource_sizing_docs.py",
    b"scripts/tests/test_docker_troubleshooting_docs.py",
    b"scripts/tests/test_docs_mirror.py",
    b"scripts/tests/test_external_agent_docs.py",
    b"scripts/tests/test_failed_upgrade_intake_docs.py",
    b"scripts/tests/test_faq_degraded_collection_and_sso_docs.py",
    b"scripts/tests/test_faq_deployment_docs.py",
    b"scripts/tests/test_guest_disk_reading_docs.py",
    b"scripts/tests/test_guest_network_troubleshooting_docs.py",
    b"scripts/tests/test_http_fixture_docs.py",
    b"scripts/tests/test_icmp_privilege_docs.py",
    b"scripts/tests/test_kubernetes_cluster_health_help_docs.py",
    b"scripts/tests/test_license_recovery_docs.py",
    b"scripts/tests/test_localized_public_docs.py",
    b"scripts/tests/test_login_troubleshooting_docs.py",
    b"scripts/tests/test_map_stale_help_docs.py",
    b"scripts/tests/test_memory_troubleshooting_docs.py",
    b"scripts/tests/test_metric_alert_help_docs.py",
    b"scripts/tests/test_metrics_data_flow_docs.py",
    b"scripts/tests/test_metrics_storage_docs.py",
    b"scripts/tests/test_msp_connection_docs.py",
    b"scripts/tests/test_navigation_help_docs.py",
    b"scripts/tests/test_node_api_docs.py",
    b"scripts/tests/test_notification_troubleshooting_docs.py",
    b"scripts/tests/test_oidc_session_docs.py",
    b"scripts/tests/test_operational_trust_clock_docs.py",
    b"scripts/tests/test_paid_docker_help_docs.py",
    b"scripts/tests/test_password_recovery_docs.py",
    b"scripts/tests/test_patrol_filesystem_verdict_help_docs.py",
    b"scripts/tests/test_patrol_qualification_and_metrics_docs.py",
    b"scripts/tests/test_pbs_docs.py",
    b"scripts/tests/test_performance_troubleshooting_docs.py",
    b"scripts/tests/test_physical_disk_stale_help_docs.py",
    b"scripts/tests/test_pmg_docs.py",
    b"scripts/tests/test_pro_and_ops_auto_update_docs.py",
    b"scripts/tests/test_production_rollout_docs.py",
    b"scripts/tests/test_public_docs_claims.py",
    b"scripts/tests/test_public_report_containment_docs.py",
    b"scripts/tests/test_pve_backup_troubleshooting_docs.py",
    b"scripts/tests/test_pve_helper_guidance.py",
    b"scripts/tests/test_raid_troubleshooting_docs.py",
    b"scripts/tests/test_rbac_seat_limit_docs.py",
    b"scripts/tests/test_recovery_api_docs.py",
    b"scripts/tests/test_recovery_stale_help_docs.py",
    b"scripts/tests/test_relay_and_map_docs.py",
    b"scripts/tests/test_repo_docs_link_drift.py",
    b"scripts/tests/test_reporting_schedule_docs.py",
    b"scripts/tests/test_running_version_help_docs.py",
    b"scripts/tests/test_scheduler_health_api_help_docs.py",
    b"scripts/tests/test_scheduler_polling_docs.py",
    b"scripts/tests/test_security_docs.py",
    b"scripts/tests/test_server_https_docs.py",
    b"scripts/tests/test_server_update_containment_docs.py",
    b"scripts/tests/test_setup_access_docs.py",
    b"scripts/tests/test_signed_installer_docs.py",
    b"scripts/tests/test_stale_reading_help_docs.py",
    b"scripts/tests/test_system_settings_auto_update_api_docs.py",
    b"scripts/tests/test_transparency_docs.py",
    b"scripts/tests/test_truenas_docs.py",
    b"scripts/tests/test_unified_resources_help_docs.py",
    b"scripts/tests/test_unified_resources_stale_help_docs.py",
    b"scripts/tests/test_unraid_troubleshooting_docs.py",
    b"scripts/tests/test_update_recovery_docs.py",
    b"scripts/tests/test_upgrade_v5_docs.py",
    b"scripts/tests/test_upgrade_v6_docs.py",
    b"scripts/tests/test_watchdog_help_docs.py",
    b"scripts/tests/test_webhook_verification_docs.py",
    b"scripts/tests/test_workplace_help_docs.py",
})
DOCUMENT = re.compile(
    rb"(?:[A-Za-z0-9_.-]+\.md|(?:docs|frontend-modern/public/docs)/[A-Za-z0-9_./-]+\.md)"
)
# Guides whose rendered route, heading, or link structure is asserted by
# Playwright Core E2E specs (19-telemetry-disclosure, 20-local-doc-links,
# 71-infrastructure-map, 73-availability-push-checks, 73-cloud-companion).
# Edits to these keep full E2E.
E2E_ASSERTED_DOC_SLUGS = frozenset({
    b"README.md",
    b"MAP.md",
    b"CLOUD_COMPANION.md",
    b"PUSH_CHECKS.md",
    b"PRIVACY.md",
    b"PROXY_AUTH.md",
    b"CONFIGURATION.md",
    b"SECURITY.md",
    b"TERMS.md",
})
HELP_GUIDE = re.compile(rb"(docs|frontend-modern/public/docs)/([A-Za-z0-9_-]+\.md)")
HELP_TEST = re.compile(rb"frontend-modern/src/features/docs/__tests__/[A-Za-z0-9_-]+\.test\.ts")
REGULAR_MODIFICATION = re.compile(rb":100644 100644 [a-f0-9]{40} [a-f0-9]{40} M")
REGULAR_WITNESS_CHANGE = re.compile(
    rb":(?:000000|100644|100755) (?:100644|100755) [a-f0-9]{40} [a-f0-9]{40} [AM]"
)
LS_TREE_REGULAR_BLOB = re.compile(rb"^(?:100644|100755) blob ([a-f0-9]{40})\t(.+)$")


def is_static_help_witness_path(path):
    return (
        STATIC_HELP_WITNESS_PATH.fullmatch(path) is not None
        or path in LEGACY_STATIC_HELP_WITNESS_PATHS
    )


def is_static_help_witness_source(path, source):
    """Return True iff path+source is a pure stdlib static Help witness test."""
    if not is_static_help_witness_path(path):
        return False
    try:
        tree = ast.parse(source)
    except (SyntaxError, ValueError):
        return False
    imported = set()
    has_test_class = False
    for node in ast.walk(tree):
        if isinstance(node, ast.Import):
            for alias in node.names:
                top = alias.name.split(".", 1)[0]
                if top not in STATIC_HELP_WITNESS_IMPORTS:
                    return False
                imported.add(top)
        elif isinstance(node, ast.ImportFrom):
            if node.level != 0 or not node.module:
                return False
            top = node.module.split(".", 1)[0]
            if top not in STATIC_HELP_WITNESS_IMPORTS:
                return False
            imported.add(top)
        elif isinstance(node, ast.Call):
            if isinstance(node.func, ast.Name) and node.func.id in FORBIDDEN_WITNESS_CALLS:
                return False
            if isinstance(node.func, ast.Attribute) and node.func.attr in FORBIDDEN_WITNESS_ATTRS:
                return False
        elif isinstance(node, ast.Attribute):
            if node.attr in FORBIDDEN_WITNESS_ATTRS:
                return False
        elif isinstance(node, ast.ClassDef):
            has_test_class = True
    return "unittest" in imported and has_test_class


def is_committed_static_help_witness(head, path):
    """Verify the exact committed blob at head is a regular static Help witness."""
    if not COMMIT.fullmatch(head) or not is_static_help_witness_path(path):
        return False
    try:
        ls = subprocess.run(
            ["git", "ls-tree", "-z", head, "--", path.decode("ascii")],
            capture_output=True, timeout=30, check=False,
        )
    except (OSError, subprocess.TimeoutExpired, UnicodeDecodeError):
        return False
    if ls.returncode != 0 or not ls.stdout.endswith(b"\0"):
        return False
    entries = ls.stdout[:-1].split(b"\0")
    if len(entries) != 1:
        return False
    match = LS_TREE_REGULAR_BLOB.fullmatch(entries[0])
    if match is None or match.group(2) != path:
        return False
    oid = match.group(1).decode("ascii")
    try:
        blob = subprocess.run(
            ["git", "cat-file", "blob", oid],
            capture_output=True, timeout=30, check=False,
        )
    except (OSError, subprocess.TimeoutExpired):
        return False
    if blob.returncode != 0:
        return False
    return is_static_help_witness_source(path, blob.stdout)


def discover_static_help_witnesses(root):
    """Discover all pure static Help witness suites on disk under scripts/tests."""
    tests_dir = Path(root) / "scripts/tests"
    if not tests_dir.is_dir():
        return []
    witnesses = []
    for entry in sorted(tests_dir.iterdir(), key=lambda p: p.name):
        if entry.is_symlink() or not entry.is_file():
            continue
        try:
            rel = f"scripts/tests/{entry.name}".encode("ascii")
        except UnicodeEncodeError:
            continue
        if not is_static_help_witness_path(rel):
            continue
        if is_static_help_witness_source(rel, entry.read_bytes()):
            witnesses.append(entry)
    return witnesses


def run_static_help_witnesses(root):
    """Run every discovered static Help witness suite and return exit status."""
    witnesses = discover_static_help_witnesses(root)
    if not witnesses:
        print("No static Help witness suites discovered.", file=sys.stderr)
        return 1
    tests_dir = str(Path(root) / "scripts/tests")
    loader = unittest.TestLoader()
    suite = unittest.TestSuite()
    for path in witnesses:
        suite.addTests(loader.discover(tests_dir, pattern=path.name))
    result = unittest.TextTestRunner(verbosity=1).run(suite)
    if not result.wasSuccessful() or result.testsRun == 0:
        return 1
    print(f"Static Help witnesses: {len(witnesses)} suites, {result.testsRun} tests passed.")
    return 0


def docs_only_paths(paths, head=None):
    # NUL-framed Git names are bytes. No display quoting, newline splitting,
    # wildcard suite admission, or rename destination can hide a source edit.
    return bool(paths) and all(
        path in DOC_SUITES or (
            DOCUMENT.fullmatch(path) is not None
            and all(part not in (b"", b".", b"..") for part in path.split(b"/"))
        ) or (
            head is not None and is_committed_static_help_witness(head, path)
        ) for path in paths
    )


def changed_tree_paths(base, head):
    if not COMMIT.fullmatch(base) or not COMMIT.fullmatch(head):
        return []
    try:
        result = subprocess.run(
            ["git", "diff", "--no-ext-diff", "--no-renames", "--name-only", "-z",
             base, head, "--"],
            capture_output=True, timeout=30, check=False,
        )
    except (OSError, subprocess.TimeoutExpired):
        print("Documentation diff unavailable; retaining application CI.", file=sys.stderr)
        return []
    if result.returncode != 0 or not result.stdout.endswith(b"\0"):
        return []
    return result.stdout[:-1].split(b"\0")


def docs_only_diff(base, head):
    return docs_only_paths(changed_tree_paths(base, head), head=head)


def help_push_diff(base, head):
    if not COMMIT.fullmatch(base) or not COMMIT.fullmatch(head):
        return False
    try:
        commit = subprocess.check_output(["git", "cat-file", "commit", head], timeout=30)
        # The push must advance from the exact first parent. cat-file works
        # with the shallow workflow checkout; a stale base is not a shortcut.
        if commit.split(b"\n", 2)[1:2] != [b"parent " + base.encode("ascii")]:
            return False
        raw = subprocess.check_output(
            ["git", "diff", "--raw", "--no-abbrev", "--no-ext-diff", "--no-renames",
             "--ignore-submodules=none", "-z",
             base, head, "--"], timeout=30,
        )
    except (OSError, subprocess.SubprocessError):
        print("Help push diff unavailable; retaining ordinary CI.", file=sys.stderr)
        return False
    records = raw.split(b"\0")
    if records.pop() != b"" or len(records) % 2:
        return False
    canonical, shipped = set(), set()
    has_test = False
    for header, path in zip(records[::2], records[1::2]):
        # Refuse additions, removal, renames, executables and type changes.
        if not REGULAR_MODIFICATION.fullmatch(header):
            return False
        guide = HELP_GUIDE.fullmatch(path)
        if guide:
            root, name = guide.groups()
            blob = header.split()[3]
            (canonical if root == b"docs" else shipped).add((name, blob))
        elif HELP_TEST.fullmatch(path):
            has_test = True
        else:
            return False
    return has_test and bool(canonical) and canonical == shipped


def e2e_docs_only_diff(base, head):
    if not COMMIT.fullmatch(base) or not COMMIT.fullmatch(head):
        return False
    try:
        raw = subprocess.check_output(
            ["git", "diff", "--raw", "--no-abbrev", "--no-ext-diff", "--no-renames",
             "--ignore-submodules=none", "-z",
             base, head, "--"], timeout=30,
        )
    except (OSError, subprocess.SubprocessError):
        print("Documentation diff unavailable; retaining E2E.", file=sys.stderr)
        return False
    records = raw.split(b"\0")
    if records.pop() != b"" or not records or len(records) % 2:
        return False
    paths = []
    for header, path in zip(records[::2], records[1::2]):
        if path in DOC_SUITES and REGULAR_MODIFICATION.fullmatch(header):
            pass
        elif STATIC_HELP_WITNESS_PATH.fullmatch(path) is not None:
            # Allow adding or modifying a pure static Help witness; deletions,
            # symlinks, and impure scripts keep full E2E.
            if not REGULAR_WITNESS_CHANGE.fullmatch(header):
                return False
            if not is_committed_static_help_witness(head, path):
                return False
        else:
            # Guide additions, deletions, renames, symlinks, and mode changes keep E2E.
            if not REGULAR_MODIFICATION.fullmatch(header):
                return False
            if path.rsplit(b"/", 1)[-1] in E2E_ASSERTED_DOC_SLUGS:
                return False
        paths.append(path)
    return docs_only_paths(paths, head=head)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base")
    parser.add_argument("--head")
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--route", action="store_true", help="also classify isolated diagnostic recipe edits")
    mode.add_argument("--help-push", action="store_true", help="only for the main push workflow")
    mode.add_argument("--e2e-skip", action="store_true",
                      help="classify regular doc-only edits excluding E2E-asserted guides")
    mode.add_argument("--run-static-witnesses", action="store_true",
                      help="discover and run all pure static Help witness suites")
    args = parser.parse_args()
    if args.run_static_witnesses:
        sys.exit(run_static_help_witnesses(Path(__file__).resolve().parents[1]))
    if not args.base or not args.head:
        parser.error("--base and --head are required unless --run-static-witnesses is set")
    if args.help_push:
        print("true" if help_push_diff(args.base, args.head) else "false")
        return
    if args.e2e_skip:
        print("true" if e2e_docs_only_diff(args.base, args.head) else "false")
        return
    if not args.route:
        print("true" if docs_only_diff(args.base, args.head) else "false")
        return
    paths = changed_tree_paths(args.base, args.head)
    if paths and all(path in DIAGNOSTIC_RECIPES for path in paths):
        print("diagnostic-recipes")
    else:
        print("docs" if docs_only_paths(paths, head=args.head) else "runtime")


if __name__ == "__main__":
    main()
