#!/usr/bin/env python3
"""Tests for the GitHub Actions trust contract."""

from __future__ import annotations

import importlib.util
import re
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

from test_provider_msp_startup_workflow import triggered, triggers


REPO_ROOT = Path(__file__).resolve().parents[2]
MODULE_PATH = REPO_ROOT / "scripts" / "check_workflow_trust.py"
SPEC = importlib.util.spec_from_file_location("check_workflow_trust", MODULE_PATH)
assert SPEC and SPEC.loader
workflow_trust = importlib.util.module_from_spec(SPEC)
sys.modules[SPEC.name] = workflow_trust
SPEC.loader.exec_module(workflow_trust)

PIN = "a" * 40
DIGEST = "b" * 64
CHECKOUT_PIN = next(iter(workflow_trust.PROTECTED_CHECKOUT_PINS))
GITHUB_SCRIPT_PIN = next(
    iter(workflow_trust.REVIEWED_NODE24_ACTION_PINS["actions/github-script@"])
)
DOWNLOAD_ARTIFACT_PIN = next(
    iter(workflow_trust.REVIEWED_NODE24_ACTION_PINS["actions/download-artifact@"])
)


class WorkflowTrustTest(unittest.TestCase):
    def audit(self, content: str, name: str = "test.yml") -> list[str]:
        with tempfile.TemporaryDirectory() as temporary_directory:
            path = Path(temporary_directory) / name
            path.write_text(content, encoding="utf-8")
            return [finding.message for finding in workflow_trust.audit_workflow(path)]

    def test_helm_keeps_pr_proof_without_repeating_unchanged_chart_on_push(self) -> None:
        helm = triggers("helm-ci.yml")
        self.assertIn("workflow_dispatch", helm)
        self.assertEqual(helm["push"]["branches"], ["main"])
        for guide in ("docs/KUBERNETES.md", "README.md"):
            with self.subTest(guide=guide):
                self.assertTrue(triggered([guide], helm["pull_request"]["paths"]))
                self.assertFalse(triggered([guide], helm["push"]["paths"]))
                for event in ("push", "pull_request"):
                    for path in (
                        "deploy/helm/pulse/Chart.yaml",
                        "deploy/helm/pulse/templates/deployment.yaml",
                        ".github/workflows/helm-ci.yml",
                    ):
                        self.assertTrue(triggered([guide, path], helm[event]["paths"]))

    def test_patrol_regression_only_coalesces_first_attempts_for_the_same_pr(self) -> None:
        path = REPO_ROOT / ".github/workflows/patrol-qualification-regression.yml"
        workflow = workflow_trust.yaml.safe_load(path.read_text(encoding="utf-8"))
        first_pr = "github.event_name == 'pull_request' && github.run_attempt == 1"
        self.assertEqual(workflow.get("concurrency"), {
            "group": "${{ github.workflow }}-${{ " + first_pr + " && github.ref || github.run_id }}",
            "cancel-in-progress": "${{ " + first_pr + " }}",
        })
        # Cancellation must not substitute for qualifying the surviving PR
        # revision or remove independently scheduled/merged-catalogue proof.
        triggers = workflow[True]  # PyYAML's YAML 1.1 loader reads 'on' as True.
        self.assertEqual(set(triggers), {"pull_request", "push", "schedule", "workflow_dispatch"})
        job = workflow["jobs"]["deterministic-regression"]
        self.assertNotIn("if", job)
        self.assertNotIn("continue-on-error", job)

    def test_pr_check_workflows_coalesce_superseded_first_attempts_without_cancelling_branches(self) -> None:
        first_pr = "github.event_name == 'pull_request' && github.run_attempt == 1"
        expected = {
            "group": "${{ github.workflow }}-${{ " + first_pr + " && github.ref || github.run_id }}",
            "cancel-in-progress": "${{ " + first_pr + " }}",
        }
        for name in ("canonical-governance.yml", "repo-boundary-audit.yml", "helm-ci.yml", "secret-scan.yml"):
            with self.subTest(workflow=name):
                path = REPO_ROOT / ".github/workflows" / name
                workflow = workflow_trust.yaml.safe_load(path.read_text(encoding="utf-8"))
                self.assertEqual(workflow.get("concurrency"), expected)

    def test_secret_scan_remains_required_on_automatic_and_manual_builds(self) -> None:
        workflows = REPO_ROOT / ".github/workflows"
        scan = workflow_trust.yaml.safe_load((workflows / "secret-scan.yml").read_text())
        build = workflow_trust.yaml.safe_load((workflows / "build-and-test.yml").read_text())
        for event in ("push", "pull_request"):
            self.assertEqual(scan[True][event], build[True][event])
        job = scan["jobs"]["secret-scan"]
        self.assertEqual(job["name"], "Secret Scan")
        self.assertNotIn("concurrency", job)
        self.assertNotIn("secret-scan", build["jobs"])
        self.assertIn("workflow_call", scan[True])
        self.assertIn("workflow_dispatch", scan[True])
        self.assertEqual(build["jobs"]["manual-history"], {
            "if": "github.event_name == 'workflow_dispatch'",
            "uses": "./.github/workflows/secret-scan.yml",
        })

    def test_verdict_jobs_stop_on_workflow_cancellation_instead_of_always(self) -> None:
        checks = [
            ("build-and-test.yml", "frontend"),
            ("build-and-test.yml", "backend-api-verdict"),
            ("build-and-test.yml", "scripts-and-build"),
            ("build-and-test.yml", "benchmarks-verdict"),
            ("test-e2e.yml", "e2e-verdict"),
        ]
        for filename, job_name in checks:
            with self.subTest(workflow=filename, job=job_name):
                path = REPO_ROOT / ".github/workflows" / filename
                workflow = workflow_trust.yaml.safe_load(path.read_text(encoding="utf-8"))
                condition = str(workflow["jobs"][job_name].get("if", ""))
                self.assertIn("!cancelled()", condition)
                self.assertNotIn("always()", condition)

    def test_patrol_guide_changes_keep_docs_checks_without_starting_go_qualification(self) -> None:
        patrol = triggers("patrol-qualification-regression.yml")
        docs = triggers("public-docs.yml")
        guides = ["docs/AI_PATROL_QUALIFICATION.md",
                  "frontend-modern/public/docs/AI_PATROL_QUALIFICATION.md"]
        for event in ("pull_request", "push"):
            with self.subTest(event=event):
                if event == "push":
                    self.assertEqual(patrol[event]["branches"], ["main"])
                paths = patrol[event]["paths"]
                for guide in guides:
                    self.assertTrue(triggered([guide], docs[event]["paths"]))
                    self.assertFalse(triggered([guide], paths))
                for retained in ("cmd/patrol-qualify/main.go",
                                 "internal/ai/patrol_run.go",
                                 "tests/qualification/patrol/scenarios/example.json",
                                 "docs/release-control/v6/internal/subsystems/ai-runtime.md"):
                    self.assertTrue(triggered([*guides, retained], paths), retained)

    def test_key_pattern_reuse_is_bounded_without_caching_workflow_verdicts(self) -> None:
        expected = workflow_trust._yaml_key("uses")
        for index in range(128):
            workflow_trust._yaml_key(f"fixture-key-{index}")
        cache = workflow_trust._yaml_key.cache_info()
        self.assertEqual(cache.maxsize, 64)
        self.assertLessEqual(cache.currsize, cache.maxsize)
        self.assertEqual(workflow_trust._yaml_key("uses"), expected)
        with tempfile.TemporaryDirectory() as temporary_directory:
            path = Path(temporary_directory) / "test.yml"
            safe = f"""permissions: {{}}
jobs:
  test:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    steps:
      - uses: owner/action@{PIN}
"""
            for source, rejected in ((safe, False), (safe.replace(PIN, "v2"), True),
                                     (safe, False)):
                path.write_text(source, encoding="utf-8")
                findings = workflow_trust.audit_workflow(path)
                self.assertEqual(bool(findings), rejected)
                if rejected:
                    self.assertTrue(any("full commit SHA" in finding.message
                                        for finding in findings))

    def test_readable_jobs_use_raw_and_decoded_secrets_without_yaml_dump(self) -> None:
        # No fallback is needed, but both raw and YAML-decoded secret access
        # must still be checked. The escaped spelling exists only after decode.
        source = r'''permissions: {}
jobs:
  test:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    env:
      RAW: ${{ secrets.TS_CI_DEPLOY_OAUTH_SECRET }}
      DECODED: "${{ secre\x74s.WORKFLOW_PAT }}"
    steps:
      - run: echo safe
'''
        with mock.patch.object(workflow_trust.yaml, "safe_dump",
                               side_effect=AssertionError("unneeded fallback dump")):
            findings = self.audit(source)
        self.assertTrue(any("environment: release" in finding for finding in findings))
        self.assertTrue(any("deployment environment" in finding for finding in findings))

    def test_unreadable_job_keeps_fallback_and_decoded_secret_rejection(self) -> None:
        # An escaped job key is rejected as a shape, not ignored. Its protected
        # secret still needs the decoded-node check through the fallback path.
        source = r'''permissions: {}
jobs:
  readable:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    steps:
      - run: echo safe
  "\x75nreadable":
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    env:
      DECODED: "${{ secre\x74s.WORKFLOW_PAT }}"
    steps:
      - run: echo safe
'''
        with mock.patch.object(workflow_trust.yaml, "safe_dump",
                               wraps=workflow_trust.yaml.safe_dump) as dump:
            findings = self.audit(source)
        self.assertEqual(dump.call_count, 1)
        self.assertTrue(any("plain block mapping" in finding for finding in findings))
        self.assertTrue(any("environment: release" in finding for finding in findings))

    def test_setup_node_upgrade_preserves_consumer_contract(self) -> None:
        # v7 changes its internal module format, not the Node 24 consumer ABI.
        # No consumer may rely on the removed dummy NODE_AUTH_TOKEN export.
        count = 0
        seen_pins: set[str] = set()
        for path in (REPO_ROOT / ".github/workflows").glob("*.yml"):
            source = path.read_text()
            if "actions/setup-node@" not in source:
                continue
            with self.subTest(workflow=path.name):
                self.assertNotIn("registry-url:", source)
                self.assertNotIn("NODE_AUTH_TOKEN", source)
                for line in source.splitlines():
                    if "uses: actions/setup-node@" in line:
                        count += 1
                        stripped = line.strip()
                        self.assertRegex(
                            stripped,
                            r"^uses: actions/setup-node@[0-9a-f]{40} # v7\.\d+\.\d+$",
                        )
                        seen_pins.add(stripped)
                self.assertEqual(workflow_trust.audit_workflow(path), [])
        self.assertGreater(count, 0)
        self.assertEqual(
            len(seen_pins),
            1,
            f"all workflows must share one pinned actions/setup-node v7 revision, found: {sorted(seen_pins)}",
        )
        native = (REPO_ROOT / ".github/workflows/unified-agent-native.yml").read_text()
        self.assertIn("agentInstallCommand.windows.test.ts", native)
        # Keep both installer/lifecycle families and the authenticated peer
        # controls in the actual recipe, not just a selector in a comment.
        native_recipe = (
            "run: go test -count=1 -v ./scripts/installtests "
            "./scripts/installtests/windowslifecycleserver "
            "-run '^Test(InstallPS1|WindowsAgentLifecycle|UninstallProof|PowerShellParser)'"
        )
        self.assertIn(native_recipe, [line.strip() for line in native.splitlines()])
        self.assertIn("node-version: '24'", native)

    def test_browser_release_uses_governed_node_line(self) -> None:
        browser = (REPO_ROOT / ".github/workflows/qualify-browser-update-release.yml").read_text()
        self.assertEqual(browser.count("actions/setup-node@"), 1)
        self.assertIn("node-version: '24'", browser)
        self.assertNotIn("node-version: '24.", browser)

    def test_accepts_immutable_dependencies_and_explicit_checkout_credentials(self) -> None:
        findings = self.audit(
            f"""permissions:
  contents: read
jobs:
  test:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    steps:
      - uses: actions/checkout@{CHECKOUT_PIN}
        with:
          persist-credentials: false
      - uses: owner/action/path@{PIN} # v1
      - uses: docker://example/image@sha256:{DIGEST}
      - uses: ./.github/workflows/local.yml
"""
        )
        self.assertEqual(findings, [])

    def test_rejects_mutable_action_runner_and_container_references(self) -> None:
        findings = self.audit(
            """permissions:
  contents: read
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: owner/action@v2
      - uses: docker://alpine:3.22
"""
        )
        self.assertTrue(any("mutable hosted runner" in finding for finding in findings))
        self.assertTrue(any("full commit SHA" in finding for finding in findings))
        self.assertTrue(any("sha256 digest" in finding for finding in findings))

    def test_requires_reviewed_node24_action_pins(self) -> None:
        accepted = self.audit(
            f"""permissions: {{}}
jobs:
  test:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    steps:
      - uses: actions/download-artifact@{DOWNLOAD_ARTIFACT_PIN}
      - uses: actions/github-script@{GITHUB_SCRIPT_PIN}
        with:
          script: return true
"""
        )
        self.assertEqual(accepted, [])

        findings = self.audit(
            """permissions: {}
jobs:
  test:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    steps:
      - uses: actions/download-artifact@d3f86a106a0bac45b974a628896c90dbdf5c8093
      - uses: actions/github-script@f28e40c7f34bde8b3046d885e986cb6290c5673b
        with:
          script: return true
"""
        )
        self.assertEqual(
            2,
            sum("Node 24 runtime baseline" in finding for finding in findings),
        )

    def test_artifact_refresh_does_not_admit_a_previous_or_mutable_pin(self) -> None:
        for pin in ("3e5f45b2cfb9172054b4087a40e8e0b5a5461e7c", "v8.0.2", PIN):
            with self.subTest(pin=pin):
                findings = self.audit(
                    f"""permissions: {{}}
jobs:
  test:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    steps:
      - uses: actions/download-artifact@{pin}
"""
                )
                reason = "full commit SHA" if pin == "v8.0.2" else "Node 24 runtime baseline"
                self.assertTrue(any(reason in finding for finding in findings))

    def test_requires_bounded_literal_runner_job_timeout(self) -> None:
        missing = self.audit(
            """permissions: {}
jobs:
  test:
    runs-on: ubuntu-24.04
    steps:
      - run: echo test
"""
        )
        self.assertTrue(
            any("explicit timeout-minutes" in finding for finding in missing)
        )

        duplicate = self.audit(
            """permissions: {}
jobs:
  test:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    timeout-minutes: 20
    steps:
      - run: echo test
"""
        )
        self.assertTrue(
            any("explicit timeout-minutes" in finding for finding in duplicate)
        )

        dynamic = self.audit(
            """permissions: {}
jobs:
  test:
    runs-on: ubuntu-24.04
    timeout-minutes: ${{ inputs.timeout }}
    steps:
      - run: echo test
"""
        )
        self.assertTrue(
            any("integer from 1 through 360" in finding for finding in dynamic)
        )

        for invalid_value in ("0", "361"):
            invalid = self.audit(
                f"""permissions: {{}}
jobs:
  test:
    runs-on: ubuntu-24.04
    timeout-minutes: {invalid_value}
    steps:
      - run: echo test
"""
            )
            self.assertTrue(
                any("integer from 1 through 360" in finding for finding in invalid)
            )

    def test_reusable_workflow_jobs_do_not_require_caller_timeout(self) -> None:
        findings = self.audit(
            """permissions: {}
jobs:
  delegated:
    uses: ./.github/workflows/reusable.yml
"""
        )
        self.assertEqual(findings, [])

    def test_oidc_write_requires_reviewed_literal_hosted_runner(self) -> None:
        trusted = self.audit(
            """permissions: {}
jobs:
  attest:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    permissions:
      id-token: write
    steps:
      - run: echo attest
"""
        )
        self.assertEqual(trusted, [])

        for runner in (
            "self-hosted",
            "[self-hosted, Linux, X64]",
            "${{ matrix.runner }}",
            "ubuntu-26.04",
        ):
            with self.subTest(runner=runner):
                findings = self.audit(
                    f"""permissions: {{}}
jobs:
  attest:
    runs-on: {runner}
    timeout-minutes: 10
    permissions:
      id-token: write
    steps:
      - run: echo attest
"""
                )
                self.assertTrue(
                    any("trusted delivery identity" in finding for finding in findings)
                )

        duplicate = self.audit(
            """permissions: {}
jobs:
  attest:
    runs-on: ubuntu-24.04
    runs-on: windows-2025
    timeout-minutes: 10
    permissions:
      id-token: write
    steps:
      - run: echo attest
"""
        )
        self.assertTrue(
            any("trusted delivery identity" in finding for finding in duplicate)
        )

    def test_top_level_oidc_permission_applies_to_local_jobs(self) -> None:
        findings = self.audit(
            """permissions:
  id-token: write
jobs:
  attest:
    runs-on: self-hosted
    timeout-minutes: 10
    steps:
      - run: echo attest
"""
        )
        self.assertTrue(
            any("trusted delivery identity" in finding for finding in findings)
        )

    def test_secrets_and_write_permissions_require_hosted_runner(self) -> None:
        for privileged in (
            """permissions: {}
jobs:
  privileged:
    runs-on: self-hosted
    timeout-minutes: 10
    env:
      TOKEN: ${{ secrets.DEPLOY_TOKEN }}
    steps:
      - run: echo safe
""",
            """permissions:
  contents: write
jobs:
  privileged:
    runs-on: ${{ inputs.runner }}
    timeout-minutes: 10
    steps:
      - run: echo safe
""",
        ):
            with self.subTest(privileged=privileged):
                findings = self.audit(privileged)
                self.assertTrue(
                    any("retain credentials or code" in finding for finding in findings)
                )

        findings = self.audit(
            """permissions: {}
jobs:
  privileged:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    env:
      TOKEN: ${{ secrets.DEPLOY_TOKEN }}
    steps:
      - run: echo safe
  accelerated:
    runs-on: [self-hosted, Linux, X64, build]
    timeout-minutes: 10
    steps:
      - run: echo credential-free
"""
        )
        self.assertEqual(findings, [])

    def test_reusable_workflow_caller_owns_oidc_runner_boundary(self) -> None:
        findings = self.audit(
            """permissions: {}
jobs:
  attest:
    permissions:
      id-token: write
    uses: ./.github/workflows/attest.yml
"""
        )
        self.assertEqual(findings, [])

    def test_yaml_escaped_keys_cannot_bypass_trust_policy(self) -> None:
        findings = self.audit(
            r'''"o\x6e":
  "pull_request_targ\u0065t":
permissions: {}
"jo\u0062s":
  attest:
    "runs-\U0000006fn": self-hosted
    "timeout-\x6dinutes": 10
    "permi\x73sions":
      "id-\u0074oken": write
    steps:
      - "u\x73es": owner/action@main
      - "\U00000072un": echo "${{ inputs.name }}"
'''
        )
        self.assertTrue(
            any("pull_request_target is prohibited" in finding for finding in findings)
        )
        self.assertTrue(
            any("trusted delivery identity" in finding for finding in findings)
        )
        self.assertTrue(any("full commit SHA" in finding for finding in findings))
        self.assertTrue(
            any("must enter run scripts through env" in finding for finding in findings)
        )

    def test_yaml_expansion_and_flow_forms_cannot_hide_trust_fields(self) -> None:
        explicit = self.audit(
            '''permissions: {}
jobs:
  attest:
    runs-on: self-hosted
    timeout-minutes: 10
    ? "permissions"
    :
      id-token: write
    steps:
      - run: echo attest
'''
        )
        self.assertTrue(any("explicit YAML mapping keys" in item for item in explicit))

        anchored = self.audit(
            '''permissions: {}
jobs:
  attest: &shared_job
    runs-on: self-hosted
    timeout-minutes: 10
    permissions:
      id-token: write
    steps:
      - run: echo attest
  copied: *shared_job
'''
        )
        self.assertTrue(any("YAML anchors" in item for item in anchored))

        flow_alias_keys = self.audit(
            '''permissions: {}
metadata: [&permission_key permissions, &oidc_key id-token, &uses_key uses]
jobs:
  attest:
    runs-on: self-hosted
    timeout-minutes: 10
    *permission_key:
      *oidc_key: write
    steps:
      - *uses_key: owner/action@main
'''
        )
        self.assertTrue(any("YAML anchors" in item for item in flow_alias_keys))

        flow = self.audit(
            '''permissions: {}
jobs:
  test:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    steps: [{uses: owner/action@main}]
'''
        )
        self.assertTrue(any("block mappings and sequences" in item for item in flow))

    def test_rejects_implicit_or_unjustified_checkout_credentials(self) -> None:
        omitted = self.audit(
            f"""permissions: {{}}
steps:
  - uses: actions/checkout@{PIN}
"""
        )
        self.assertTrue(any("must set persist-credentials" in finding for finding in omitted))

        unjustified = self.audit(
            f"""permissions: {{}}
steps:
  - uses: actions/checkout@{PIN}
    with:
      persist-credentials: true
"""
        )
        self.assertTrue(any("require # required" in finding for finding in unjustified))

        mixed_case = self.audit(
            f"""permissions: {{}}
steps:
  - uses: Actions/Checkout@{PIN}
"""
        )
        self.assertTrue(
            any("must set persist-credentials" in finding for finding in mixed_case)
        )

    def test_requires_reviewed_protected_checkout_pin(self) -> None:
        findings = self.audit(
            f"""permissions: {{}}
steps:
  - uses: actions/checkout@{PIN}
    with:
      persist-credentials: false
"""
        )
        self.assertTrue(
            any(
                "privileged-event protection baseline" in finding
                for finding in findings
            )
        )

    def test_rejects_privileged_pr_trigger_and_checkout_opt_out(self) -> None:
        findings = self.audit(
            f"""on:
  pull_request_target:
permissions: {{}}
steps:
  - uses: actions/checkout@{CHECKOUT_PIN}
    with:
      persist-credentials: false
      allow-unsafe-pr-checkout: true
"""
        )
        self.assertTrue(
            any("pull_request_target is prohibited" in finding for finding in findings)
        )
        self.assertTrue(any("must not opt out" in finding for finding in findings))

    def test_closed_pr_cleanup_has_no_pull_request_target_exception(self) -> None:
        workflow = (
            REPO_ROOT
            / ".github"
            / "workflows"
            / "reclaim-closed-pr-capacity.yml"
        ).read_text()
        self.assertIn("  pull_request:\n    types: [closed]", workflow)
        self.assertNotIn("\n  pull_request_target:", workflow)
        self.assertEqual(
            self.audit(workflow, "reclaim-closed-pr-capacity.yml"), []
        )

        # The former reviewed privileged shape is no longer an exception,
        # even under the cleanup's own file name.
        privileged = workflow.replace(
            "  pull_request:\n    types: [closed]",
            "  pull_request_target:\n    types: [closed]",
        )
        findings = self.audit(privileged, "reclaim-closed-pr-capacity.yml")
        self.assertTrue(
            any("pull_request_target is prohibited" in finding for finding in findings)
        )

    def test_workflow_run_requires_canonical_upstream_code(self) -> None:
        missing_branch = self.audit(
            """on:
  workflow_run:
    workflows: [Build]
    types: [completed]
permissions: {}
"""
        )
        self.assertTrue(
            any("literal canonical branch list" in finding for finding in missing_branch)
        )
        quoted_missing_branch = self.audit(
            '''"on":
  "workflow_run":
    workflows: [Build]
permissions: {}
'''
        )
        self.assertTrue(
            any(
                "literal canonical branch list" in finding
                for finding in quoted_missing_branch
            )
        )

        for branches in ("[release]", "[main, release]", "${{ fromJSON(vars.BRANCHES) }}"):
            with self.subTest(branches=branches):
                findings = self.audit(
                    f"""on:
  workflow_run:
    workflows: [Build]
    types: [completed]
    branches: {branches}
permissions: {{}}
"""
                )
                self.assertTrue(
                    any("literal canonical branch list" in finding for finding in findings)
                )

        trusted = self.audit(
            f'''"on":
  "workflow_run":
    workflows: [Build]
    "branches":
      - "main"
permissions: {{}}
steps:
  - "uses": actions/checkout@{CHECKOUT_PIN}
    with:
      "persist-credentials": false
'''
        )
        self.assertEqual(trusted, [])

        untrusted_checkout = self.audit(
            f"""on:
  workflow_run:
    workflows: [Build]
    branches: [main]
permissions: {{}}
steps:
  - uses: actions/checkout@{CHECKOUT_PIN}
    with:
      persist-credentials: false
      ref: ${{{{ github.event.workflow_run.head_sha }}}}
"""
        )
        self.assertTrue(
            any("must not select code" in finding for finding in untrusted_checkout)
        )

    def test_workflow_run_rejects_artifact_and_code_ingress(self) -> None:
        findings = self.audit(
            f"""on:
  workflow_run:
    workflows: [Build]
    branches: [main]
permissions: {{}}
steps:
  - uses: actions/download-artifact@{DOWNLOAD_ARTIFACT_PIN}
  - run: gh run download "$RUN_ID"
  - run: gh pr checkout 17
  - run: git fetch origin refs/pull/17/head
  - run: curl -fsS https://api.github.com/repos/o/r/actions/artifacts/17/zip
"""
        )
        self.assertEqual(
            sum(
                "workflow artifacts or repository code" in finding
                for finding in findings
            ),
            4,
        )
        self.assertTrue(
            any(
                "must not download upstream workflow artifacts" in finding
                for finding in findings
            )
        )

        release_data_only = self.audit(
            """on:
  workflow_run:
    workflows: [Release]
    branches: [main]
permissions: {}
steps:
  - run: gh release download v1.2.3 --pattern release-activation.json
  - run: gh api --method POST repos/o/r/actions/runs/17/rerun
"""
        )
        self.assertEqual(release_data_only, [])

    def test_accepts_documented_authenticated_git_write(self) -> None:
        findings = self.audit(
            f"""permissions: {{}}
steps:
  - uses: actions/checkout@{CHECKOUT_PIN}
    with:
      persist-credentials: true  # required: authenticated git writes
"""
        )
        self.assertEqual(findings, [])

    def test_requires_explicit_least_privilege_permissions(self) -> None:
        missing = self.audit("jobs: {}\n")
        self.assertTrue(any("top-level permissions" in finding for finding in missing))

        broad = self.audit("permissions: write-all\njobs: {}\n")
        self.assertTrue(any("scope mapping" in finding for finding in broad))

        dynamic = self.audit("permissions: ${{ inputs.permissions }}\njobs: {}\n")
        self.assertTrue(any("scope mapping" in finding for finding in dynamic))

    def test_workflow_call_only_may_inherit_caller_permissions(self) -> None:
        inherited = self.audit(
            """on:
  workflow_call:
jobs:
  test:
    runs-on: ubuntu-24.04
    timeout-minutes: 5
    steps:
      - run: echo inherited
"""
        )
        self.assertEqual(inherited, [])

        independently_runnable = self.audit(
            """on:
  workflow_call:
  workflow_dispatch:
jobs:
  test:
    runs-on: ubuntu-24.04
    timeout-minutes: 5
    steps:
      - run: echo independent
"""
        )
        self.assertTrue(
            any("top-level permissions" in finding for finding in independently_runnable)
        )

        job_override = self.audit(
            """on:
  workflow_call:
jobs:
  unsafe:
    permissions:
      contents: write
    runs-on: ubuntu-24.04
    timeout-minutes: 5
    steps:
      - run: echo unsafe
"""
        )
        self.assertTrue(any("top-level permissions" in finding for finding in job_override))

    def test_rejects_broad_or_dynamic_job_permission_overrides(self) -> None:
        broad = self.audit(
            """permissions:
  contents: read
jobs:
  unsafe:
    permissions: write-all
"""
        )
        self.assertTrue(any("job permissions" in finding for finding in broad))

        dynamic = self.audit(
            """permissions: {}
jobs:
  unsafe:
    permissions: ${{ inputs.permissions }}
"""
        )
        self.assertTrue(any("job permissions" in finding for finding in dynamic))

    def test_accepts_explicit_job_permission_mappings(self) -> None:
        findings = self.audit(
            """permissions:
  contents: read
jobs:
  read_only:
    permissions: {}
  publisher:
    permissions:
      contents: write
      id-token: write
"""
        )
        self.assertEqual(findings, [])

    def test_privileged_jobs_cannot_consume_unsigned_caches(self) -> None:
        findings = self.audit(
            f"""permissions:
  contents: read
jobs:
  secret_job:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    steps:
      - uses: actions/setup-go@{PIN}
        with:
          cache: true
      - uses: actions/cache/restore@{PIN}
        with:
          path: ~/.cache
          key: privileged
      - env:
          SIGNING_TOKEN: ${{{{ secrets.SIGNING_TOKEN }}}}
        run: echo signed
  publisher:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    permissions:
      packages: write
    steps:
      - uses: docker/build-push-action@{PIN}
        with:
          cache-from: type=registry,ref=example.invalid/cache
          cache-to: type=registry,ref=example.invalid/cache
"""
        )
        self.assertEqual(
            sum("credential- or write-capable jobs" in finding for finding in findings),
            4,
        )

    def test_read_only_jobs_can_cache_and_privileged_jobs_can_disable_cache(self) -> None:
        findings = self.audit(
            f"""permissions:
  contents: read
jobs:
  read_only:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    steps:
      - uses: actions/cache@{PIN}
        with:
          path: ~/.cache
          key: read-only
  privileged:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    steps:
      - uses: actions/setup-go@{PIN}
        with:
          cache: false
      - uses: actions/setup-node@{PIN}
        with:
          package-manager-cache: false
      - env:
          SIGNING_TOKEN: ${{{{ secrets.SIGNING_TOKEN }}}}
        run: echo signed
"""
        )
        self.assertEqual(findings, [])

    def test_privileged_setup_actions_must_disable_automatic_caching(self) -> None:
        findings = self.audit(
            f"""permissions: {{}}
jobs:
  privileged:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    steps:
      - uses: actions/setup-go@{PIN}
      - uses: actions/setup-node@{PIN}
      - env:
          SIGNING_TOKEN: ${{{{ secrets.SIGNING_TOKEN }}}}
        run: echo signed
"""
        )
        self.assertEqual(
            sum("explicitly disable setup-action caches" in finding for finding in findings),
            2,
        )

    def test_quoted_write_permissions_and_workflow_secrets_are_privileged(self) -> None:
        quoted_write = self.audit(
            f'''permissions: {{}}
jobs:
  publisher:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    permissions:
      "contents": "write"
    steps:
      - uses: actions/cache@{PIN}
'''
        )
        self.assertTrue(
            any(
                "must not restore or save unsigned caches" in finding
                for finding in quoted_write
            )
        )

        inherited_secret = self.audit(
            f'''permissions: {{}}
env:
  SIGNING_TOKEN: ${{{{ secrets.SIGNING_TOKEN }}}}
jobs:
  publisher:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    steps:
      - uses: actions/cache@{PIN}
'''
        )
        self.assertTrue(
            any(
                "must not restore or save unsigned caches" in finding
                for finding in inherited_secret
            )
        )

    def test_job_trust_structure_accepts_any_consistent_yaml_indent(self) -> None:
        indented_privileged_job = self.audit(
            f"""permissions:
    contents: read
jobs:
    publisher:
        runs-on: ubuntu-24.04
        permissions:
            contents: write
        steps:
            - uses: actions/cache@{PIN}
"""
        )
        self.assertTrue(
            any("explicit timeout-minutes" in finding for finding in indented_privileged_job)
        )
        self.assertTrue(
            any(
                "must not restore or save unsigned caches" in finding
                for finding in indented_privileged_job
            )
        )

        indented_top_level_grant = self.audit(
            f"""permissions:
    contents: write
jobs:
    publisher:
        runs-on: ubuntu-24.04
        timeout-minutes: 10
        steps:
            - uses: actions/cache@{PIN}
"""
        )
        self.assertTrue(
            any(
                "must not restore or save unsigned caches" in finding
                for finding in indented_top_level_grant
            )
        )

        trailing_top_level_grant = self.audit(
            f"""jobs:
    publisher:
        runs-on: ubuntu-24.04
        timeout-minutes: 10
        steps:
            - uses: actions/cache@{PIN}
permissions:
    contents: write
"""
        )
        self.assertTrue(
            any(
                "must not restore or save unsigned caches" in finding
                for finding in trailing_top_level_grant
            )
        )

        trailing_top_level_secret = self.audit(
            f"""permissions:
    contents: read
jobs:
    publisher:
        runs-on: ubuntu-24.04
        timeout-minutes: 10
        steps:
            - uses: actions/cache@{PIN}
env:
    SIGNING_TOKEN: ${{{{ secrets.SIGNING_TOKEN }}}}
"""
        )
        self.assertTrue(
            any(
                "must not restore or save unsigned caches" in finding
                for finding in trailing_top_level_secret
            )
        )

        read_only_env_value = self.audit(
            f"""permissions:
    contents: read
jobs:
    validation:
        runs-on: ubuntu-24.04
        timeout-minutes: 10
        env:
            ACCESS_MODE: write
        steps:
            - uses: actions/cache@{PIN}
"""
        )
        self.assertEqual(read_only_env_value, [])

    def test_rejects_shell_template_data_but_accepts_env_data(self) -> None:
        findings = self.audit(
            """permissions: {}
jobs:
  unsafe:
    runs-on: ubuntu-24.04
    steps:
      - run: echo "${{ inputs.name }}"
      - run: echo "${{ inputs['name'] }}"
      - run: echo "${{ toJSON(secrets) }}"
      - run: |
          echo "${{ secrets.ACCESS_TOKEN }}"
          echo "${{ github.token }}"
      -
        run: |2- # explicit indentation remains generated shell source
          echo "${{ github.event.issue.title }}"
      - env:
          NAME: ${{ inputs.name }}
          TOKEN: ${{ github.token }}
        run: printf '%s\\n' "$NAME" >/dev/null
"""
        )
        self.assertEqual(
            sum("must enter run scripts through env" in finding for finding in findings),
            6,
        )

    def test_rejects_template_data_in_executable_action_inputs(self) -> None:
        findings = self.audit(
            f"""permissions: {{}}
jobs:
  unsafe:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    steps:
      - uses: actions/github-script@{GITHUB_SCRIPT_PIN}
        with:
          script: |
            const title = '${{{{ github.event.issue.title }}}}';
            const requested = '${{{{ inputs.name }}}}';
      - with:
          inlineScript: echo "${{{{ secrets.DEPLOY_TOKEN }}}}"
        uses: azure/cli@{PIN}
      - uses: azure/powershell@{PIN}
        with:
          inlineScript: |
            Write-Output '${{{{ steps.prepare.outputs.command }}}}'
      -
        with:
          script: |2- # explicit indentation remains generated source
            const body = '${{{{ github.event.comment.body }}}}';
        uses: actions/github-script@{GITHUB_SCRIPT_PIN}
"""
        )
        self.assertEqual(
            sum("executable action inputs" in finding for finding in findings),
            5,
        )

        safe = self.audit(
            f"""permissions: {{}}
jobs:
  safe:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    steps:
      - uses: actions/github-script@{GITHUB_SCRIPT_PIN}
        env:
          TITLE: ${{{{ github.event.issue.title }}}}
        with:
          script: |
            const title = process.env.TITLE;
            const source = '${{{{ github.sha }}}}';
"""
        )
        self.assertEqual(safe, [])

    def test_rejects_step_and_job_outputs_in_generated_shell(self) -> None:
        findings = self.audit(
            """permissions: {}
jobs:
  unsafe:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    steps:
      - run: echo "${{ steps.parse.outputs.version }}"
      - run: echo "${{ needs.prepare.outputs.release_tag }}"
      - run: echo "${{ steps['parse']['outputs']['version'] }}"
      - env:
          VERSION: ${{ steps.parse.outputs.version }}
          RELEASE_TAG: ${{ needs.prepare.outputs.release_tag }}
        run: printf '%s %s\\n' "$VERSION" "$RELEASE_TAG"
"""
        )
        self.assertEqual(
            sum("must enter run scripts through env" in finding for finding in findings),
            3,
        )

    def test_rejects_raw_workflow_data_in_github_command_files(self) -> None:
        findings = self.audit(
            """permissions: {}
jobs:
  unsafe:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    env:
      JOB_RELEASE: ${{ needs.prepare.outputs.release }}
    steps:
      - env:
          RELEASE_NAME: ${{ inputs.release_name }}
          DERIVED_DIGEST: ${{ steps.build.outputs.digest }}
        run: |
          echo "release=$RELEASE_NAME" >> "$GITHUB_OUTPUT"
          printf 'digest=%s\\n' "$DERIVED_DIGEST" >> "$GITHUB_ENV"
          echo "job_release=$JOB_RELEASE" >> "$GITHUB_STATE"
      - run: |
          EVENT_TAG=$(jq -r '.release.tag_name' "$GITHUB_EVENT_PATH")
          echo "tag=$EVENT_TAG" >> "$GITHUB_OUTPUT"
      -
        env:
          BARE_RELEASE: ${{ inputs.bare_release }}
        run: echo "bare=$BARE_RELEASE" >> "$GITHUB_OUTPUT"
"""
        )
        self.assertEqual(
            sum("validated or encoded" in finding for finding in findings),
            5,
        )

    def test_rejects_aliased_workflow_data_in_github_command_files(self) -> None:
        findings = self.audit(
            """permissions: {}
jobs:
  unsafe:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    steps:
      - env:
          RELEASE_NAME: ${{ inputs.release_name }}
        run: |
          alias="$RELEASE_NAME"
          copied="prefix-${alias}"
          printf 'release=%s\\n' "$copied" >> "$GITHUB_OUTPUT"
          trimmed="${RELEASE_NAME#v}"
          printf 'trimmed=%s\\n' "${trimmed}" >> "$GITHUB_OUTPUT"
      - shell: pwsh
        env:
          RELEASE_NAME: ${{ inputs.release_name }}
        run: |
          $alias = $env:RELEASE_NAME
          "release=$alias" >> $env:GITHUB_OUTPUT
          [string] $braced = "${env:RELEASE_NAME}"
          "braced=$braced" >> $env:GITHUB_OUTPUT
"""
        )
        self.assertEqual(
            sum("validated or encoded" in finding for finding in findings),
            4,
        )

    def test_temporary_bash_environment_does_not_clear_taint(self) -> None:
        findings = self.audit(
            """permissions: {}
jobs:
  unsafe:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    steps:
      - env:
          RELEASE_NAME: ${{ inputs.release_name }}
        run: |
          RELEASE_NAME="safe value" true
          RELEASE_NAME=safe{ true }
          printf 'release=%s\\n' "$RELEASE_NAME" >> "$GITHUB_OUTPUT"
"""
        )
        self.assertEqual(
            sum("validated or encoded" in finding for finding in findings),
            1,
        )

    def test_conditional_bash_reassignment_does_not_clear_possible_taint(self) -> None:
        findings = self.audit(
            """permissions: {}
jobs:
  unsafe:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    steps:
      - env:
          RELEASE_NAME: ${{ inputs.release_name }}
        run: |
          if [ "$RELEASE_NAME" = latest ]; then
            RELEASE_NAME=v1.2.3
          fi
          printf 'release=%s\\n' "$RELEASE_NAME" >> "$GITHUB_OUTPUT"
"""
        )
        self.assertEqual(
            sum("validated or encoded" in finding for finding in findings),
            1,
        )

    def test_unconditional_bash_reassignment_clears_possible_taint(self) -> None:
        findings = self.audit(
            """permissions: {}
jobs:
  safe:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    steps:
      - env:
          RELEASE_NAME: ${{ inputs.release_name }}
        run: |
          RELEASE_NAME=v1.2.3
          printf 'release=%s\\n' "$RELEASE_NAME" >> "$GITHUB_OUTPUT"
"""
        )
        self.assertEqual(findings, [])

    def test_powershell_trusted_reassignment_is_case_insensitive(self) -> None:
        findings = self.audit(
            """permissions: {}
jobs:
  safe:
    runs-on: windows-2025
    timeout-minutes: 10
    steps:
      - shell: pwsh
        env:
          RELEASE_NAME: ${{ inputs.release_name }}
        run: |
          $release_name = 'safe'
          "release=$RELEASE_NAME" >> $env:GITHUB_OUTPUT
"""
        )
        self.assertEqual(findings, [])

    def test_accepts_safe_command_file_writer_for_validated_values(self) -> None:
        findings = self.audit(
            """permissions: {}
jobs:
  safe:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    steps:
      - env:
          RELEASE_INPUT: ${{ inputs.release }}
        run: |
          [[ "$RELEASE_INPUT" =~ ^v[0-9]+\\.[0-9]+\\.[0-9]+$ ]]
          validated_release="$RELEASE_INPUT"
          python3 scripts/write_github_output.py release "$validated_release"
"""
        )
        self.assertEqual(findings, [])

    def test_rejects_dispatch_data_and_whole_github_contexts_in_shell(self) -> None:
        findings = self.audit(
            """permissions: {}
jobs:
  unsafe:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    steps:
      - run: echo "${{ github.event.inputs.release_name }}"
      - run: echo "${{ github.event.client_payload.command }}"
      - run: echo "${{ github['event']['inputs']['release_name'] }}"
      - run: echo "${{ github.event['client_payload']['command'] }}"
      - run: echo "${{ toJSON(github.event) }}"
      - run: echo "${{ toJSON(github) }}"
      - run: echo "${{ github['token'] }}"
      - env:
          RELEASE_NAME: ${{ github.event.inputs.release_name }}
          COMMAND: ${{ github.event.client_payload.command }}
          EVENT_JSON: ${{ toJSON(github.event) }}
        run: printf '%s %s %s\n' "$RELEASE_NAME" "$COMMAND" "$EVENT_JSON"
"""
        )
        self.assertEqual(
            sum("must enter run scripts through env" in finding for finding in findings),
            7,
        )

    def test_rejects_untrusted_github_metadata_in_generated_shell(self) -> None:
        findings = self.audit(
            """on: [pull_request]
permissions: {}
jobs:
  unsafe:
    runs-on: ubuntu-24.04
    steps:
      - run: echo "${{ github.event.pull_request.title }}"
      - run: |
          echo "${{ github.head_ref }}"
          echo "${{ github.event.workflow_run.head_branch }}"
      - env:
          TITLE: ${{ github.event.pull_request.title }}
        run: printf '%s\\n' "$TITLE" >/dev/null
      - run: echo "${{ github.event.pull_request.base.sha }}"
"""
        )
        self.assertEqual(
            sum("untrusted GitHub metadata" in finding for finding in findings),
            3,
        )

    def test_pull_request_workflows_cannot_receive_repository_secrets(self) -> None:
        findings = self.audit(
            """on:
  push:
  pull_request:
permissions: {}
jobs:
  unsafe:
    runs-on: ubuntu-24.04
    steps:
      - env:
          GH_TOKEN: ${{ secrets.WORKFLOW_PAT }}
          GH_TOKEN_BRACKET: ${{ secrets['WORKFLOW_PAT'] }}
          DYNAMIC_SECRET: ${{ secrets[vars.SECRET_NAME] }}
          WHOLE_SECRET_CONTEXT: ${{ toJSON(secrets) }}
          PUBLIC_KEY: ${{ secrets.PULSE_LICENSE_PUBLIC_KEY }}
          PUBLIC_KEY_BRACKET: ${{ secrets['PULSE_LICENSE_PUBLIC_KEY'] }}
        run: echo checked
"""
        )
        self.assertEqual(
            sum("must not reference repository secrets" in finding for finding in findings),
            6,
        )

        # A push to any branch runs before review, so only main may carry
        # secrets, and release credentials need the release environment.
        unfiltered_push = self.audit(
            """on: push
permissions: {}
jobs:
  trusted:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    steps:
      - env:
          GH_TOKEN: ${{ secrets.WORKFLOW_PAT }}
        run: echo checked
"""
        )
        self.assertTrue(any("branches: [main]" in finding for finding in unfiltered_push))
        self.assertTrue(any("environment: release" in finding for finding in unfiltered_push))
        trusted_push = self.audit(
            """on:
  push:
    branches: [main]
permissions: {}
jobs:
  trusted:
    environment: release
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    steps:
      - env:
          GH_TOKEN: ${{ secrets.WORKFLOW_PAT }}
        run: echo checked
"""
        )
        self.assertEqual(trusted_push, [])

    def release_job(self, environment: str, reference: str = "${{ secrets.PULSE_UPDATE_SIGNING_KEY }}",
                    trigger: str = "on: workflow_dispatch", header: str = "") -> list[str]:
        return self.audit(
            f"""{trigger}
permissions: {{}}
{header}jobs:
  sign:
{environment}    runs-on: ubuntu-24.04
    timeout-minutes: 10
    steps:
      - env:
          KEY: {reference}
        run: echo checked
"""
        )

    def test_release_credentials_require_the_release_environment(self) -> None:
        for environment in ("    environment: release\n", "    environment: 'release'\n",
                            "    environment:\n      name: release\n      url: https://example.invalid\n"):
            with self.subTest(environment=environment):
                self.assertEqual(self.release_job(environment), [])
        for environment in ("", "    environment: production\n", "    environment: ${{ inputs.env }}\n",
                            "    environment:\n      url: https://example.invalid\n"):
            with self.subTest(environment=environment):
                self.assertTrue(any("environment: release" in finding
                                    for finding in self.release_job(environment)))
        # Every protected credential is covered, including registry and PAT.
        for name in sorted(workflow_trust.RELEASE_ENVIRONMENT_SECRETS):
            with self.subTest(credential=name):
                self.assertTrue(any(name in finding and "environment: release" in finding
                                    for finding in self.release_job("", f"${{{{ secrets.{name} }}}}")))
        # The public license verification key is not a credential.
        self.assertEqual(self.release_job("", "${{ secrets.PULSE_LICENSE_PUBLIC_KEY }}"), [])

    def test_release_credentials_cannot_hide_from_the_environment_rule(self) -> None:
        hidden = {
            "bracket": "${{ secrets['WORKFLOW_PAT'] }}",
            "dynamic": "${{ secrets[vars.NAME] }}",
            "whole context": "${{ toJSON(secrets) }}",
            "multi-line": "${{\n            secrets.WORKFLOW_PAT }}",
            "quoted hash": "${{ format('#{0}', secrets.WORKFLOW_PAT) }}",
        }
        for name, reference in hidden.items():
            with self.subTest(hidden=name):
                self.assertTrue(any("environment: release" in finding or "dynamic secrets" in finding
                                    for finding in self.release_job("", reference)))
        self.assertTrue(any("dynamic secrets" in finding
                            for finding in self.release_job("    environment: release\n",
                                                            "${{ toJSON(secrets) }}")))
        workflow_env = self.release_job(
            "    environment: release\n", "plain",
            header="env:\n  KEY: ${{ secrets.WORKFLOW_PAT }}\n")
        self.assertTrue(any("inside a job" in finding for finding in workflow_env))

    def test_deployment_credentials_require_a_deployment_environment(self) -> None:
        reference = "${{ secrets.TS_CI_DEPLOY_OAUTH_SECRET }}"
        for environment in ("    environment: infra\n", "    environment: demo-stable\n"):
            with self.subTest(environment=environment):
                self.assertEqual(self.release_job(environment, reference), [])
        resolved = "    environment: ${{ needs.resolve.outputs.environment_name }}\n"
        for environment in ("", "    environment: release\n", "    environment: ${{ inputs.env }}\n", resolved):
            with self.subTest(environment=environment):
                self.assertTrue(any("deployment environment" in finding
                                    for finding in self.release_job(environment, reference)))
        # Only the demo workflow's own job may choose its demo environment at runtime.
        demo = f"""on: workflow_call
permissions: {{}}
jobs:
  update-demo:
{resolved}    runs-on: ubuntu-24.04
    timeout-minutes: 10
    steps:
      - env:
          KEY: {reference}
        run: echo checked
"""
        self.assertEqual(self.audit(demo, name="update-demo-server.yml"), [])
        self.assertTrue(self.audit(demo, name="other.yml"))

    def test_structural_bypasses_are_rejected(self) -> None:
        release = "environment: release"
        cases = {
            "lower-case secret name": self.release_job("", "${{ secrets.workflow_pat }}"),
            "closing braces in a string": self.release_job(
                "", "${{ format('}}{0}', secrets.WORKFLOW_PAT) }}"),
            "YAML-escaped quote before closing braces": self.release_job(
                "", "'${{ format(''}}{0}'', secrets.WORKFLOW_PAT) }}'"),
            "hash glued to the environment name": self.release_job(
                "    environment: release#unprotected\n"),
            "duplicate environment key": self.release_job(
                "    environment: production\n    environment: release\n"),
        }
        for name, findings in cases.items():
            with self.subTest(case=name):
                self.assertTrue(any(release in finding or "duplicate key" in finding
                                    for finding in findings), findings)
        env = "    environment: release\n"
        pushes = {
            "quoted tags filter": "on:\n  push:\n    branches: [main]\n    \"tags\": ['**']",
            "push hidden behind a description": (
                "on:\n  workflow_dispatch:\n    inputs:\n      note:\n        description: |\n"
                "          push:\n            branches: [main]\n  push:"),
        }
        for name, trigger in pushes.items():
            with self.subTest(case=name):
                self.assertTrue(any("branches: [main]" in finding
                                    for finding in self.release_job(env, trigger=trigger)))
        quoted_inherit = self.audit("""on: push
permissions: {}
jobs:
  call:
    uses: ./.github/workflows/reusable.yml
    secrets: 'inherit'
""")
        self.assertTrue(any("branches: [main]" in finding for finding in quoted_inherit))

    def test_push_workflows_with_secrets_admit_only_main(self) -> None:
        env = "    environment: release\n"
        main_only = "on:\n  push:\n    branches: [main]"
        self.assertEqual(self.release_job(env, trigger=main_only), [])
        self.assertEqual(self.release_job(env, trigger="on:\n  push:\n    branches:\n      - main"), [])
        for trigger in ("on: push", "on: [push, workflow_dispatch]", "on:\n  push:",
                        "on:\n  push:\n    branches: [main, 'release/**']",
                        "on:\n  push:\n    branches: ['**']",
                        "on:\n  push:\n    branches: [main]\n    tags: ['v*']",
                        "on:\n  push:\n    branches-ignore: [feature]"):
            with self.subTest(trigger=trigger):
                self.assertTrue(any("branches: [main]" in finding
                                    for finding in self.release_job(env, trigger=trigger)))
        # GITHUB_TOKEN alone is not a repository secret.
        self.assertEqual(self.release_job("", "${{ secrets.GITHUB_TOKEN }}", trigger="on: push"), [])
        inherit = self.audit("""on: push
permissions: {}
jobs:
  call:
    uses: ./.github/workflows/reusable.yml
    secrets: inherit
""")
        self.assertTrue(any("branches: [main]" in finding for finding in inherit))

    def test_live_release_and_deployment_credentials_are_confined(self) -> None:
        for path in sorted((REPO_ROOT / ".github/workflows").glob("*.yml")):
            with self.subTest(workflow=path.name):
                findings = workflow_trust._audit_secret_environments(
                    path, path.read_text(encoding="utf-8").splitlines())
                self.assertEqual([finding.render() for finding in findings], [])

    def test_repository_workflows_satisfy_contract(self) -> None:
        findings = workflow_trust.audit_directory(REPO_ROOT / ".github" / "workflows")
        self.assertEqual([finding.render() for finding in findings], [])


if __name__ == "__main__":
    unittest.main()
