#!/usr/bin/env python3
"""Verify component-only CI fast-path admission and negative controls."""

import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import unittest

import yaml


ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))
import ci_component_only  # noqa: E402
BUILD = ROOT / ".github/workflows/build-and-test.yml"
RECEIPT = "frontend-modern/browser-verification/2026-12-08-proof.json"


def component_step_script():
    workflow = BUILD.read_text()
    match = re.search(r"^  changes:\n(.*?)(?=^  [\w-]+:\n|\Z)", workflow, re.M | re.S)
    if match is None:
        raise AssertionError("missing changes job in build-and-test.yml")
    steps = yaml.safe_load(match.group(1))["steps"]
    selected = [step for step in steps if step.get("name") == "Identify component-only pull requests"]
    if len(selected) != 1 or not isinstance(selected[0].get("run"), str):
        raise AssertionError("expected one Identify component-only pull requests step")
    return selected[0]["run"]


class ComponentOnlyAdmissionTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.repo = Path(self.temp.name)
        self.git("init", "-q", "--initial-branch=main")
        self.write(".gitignore", "__pycache__/\n")
        for name in (
            "scripts/ci_browser_proof_only.py",
            "scripts/ci_component_only.py",
            "scripts/ci_docs_only.py",
        ):
            target = self.repo / name
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(ROOT / name, target)
        self.write("internal/api/fixture.go", "package fixture\n")
        self.base = self.commit()
        self.step = component_step_script()

    def git(self, *args):
        return subprocess.check_output(
            [
                "git",
                "-c", "user.name=CI fixture",
                "-c", "user.email=ci@example.invalid",
                "-c", "core.hooksPath=/dev/null",
                *args,
            ],
            cwd=self.repo,
            stderr=subprocess.PIPE,
            text=True,
        ).strip()

    def write(self, relpath, content):
        target = self.repo / relpath
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(content)

    def commit(self):
        self.git("add", "-A")
        self.git("commit", "-q", "-m", "Fixture change")
        return self.git("rev-parse", "HEAD")

    def component_scope(self, base, head):
        with tempfile.TemporaryDirectory() as out_dir:
            output = Path(out_dir) / "outputs"
            subprocess.run(
                ["bash", "-eu", "-o", "pipefail", "-c", self.step],
                cwd=self.repo,
                env={
                    **os.environ,
                    "BASE_SHA": base,
                    "TESTED_SHA": head,
                    "GITHUB_OUTPUT": str(output),
                },
                check=True,
                capture_output=True,
                timeout=10,
            )
            return output.read_text().strip()

    def test_admits_camel_case_tsx_feature_ts_component_hooks_and_utils_presentation(self):
        admitted_sets = (
            (
                "camelCase feature tsx",
                [
                    "frontend-modern/src/features/platformPage/sharedPlatformPage.tsx",
                    "frontend-modern/src/features/platformPage/__tests__/sharedPlatformPage.headings.test.tsx",
                    RECEIPT,
                ],
            ),
            (
                "camelCase component tsx",
                [
                    "frontend-modern/src/components/Alerts/alertSummaryRow.tsx",
                    "frontend-modern/src/components/Alerts/__tests__/alertSummaryRow.test.tsx",
                ],
            ),
            (
                "feature hook and helper ts",
                [
                    "frontend-modern/src/features/alerts/thresholds/hooks/useThresholdsGuestData.ts",
                    "frontend-modern/src/features/storageBackups/storageDomain.ts",
                    "frontend-modern/src/features/storageBackups/__tests__/storageDomain.test.ts",
                ],
            ),
            (
                "component helper ts modules and tests",
                [
                    "frontend-modern/src/components/Workloads/useWorkloadsState.ts",
                    "frontend-modern/src/components/Alerts/alertTablePresentation.ts",
                    "frontend-modern/src/components/shared/dialogModel.ts",
                    "frontend-modern/src/components/whatsNewModel.ts",
                    "frontend-modern/src/components/Infrastructure/resourceDetailMappers.ts",
                    "frontend-modern/src/components/Infrastructure/LazyResourceDetailDrawer.ts",
                    "frontend-modern/src/components/Workloads/__tests__/guestDrawerModel.branchcov2.test.ts",
                ],
            ),
            (
                "component and feature stylesheets",
                [
                    "frontend-modern/src/features/infrastructureMap/infrastructureMap.css",
                    "frontend-modern/src/components/Workloads/nodeDrawer.css",
                    RECEIPT,
                ],
            ),
            (
                "utils presentation module with branchcov test",
                [
                    "frontend-modern/src/utils/alertIncidentPresentation.ts",
                    "frontend-modern/src/utils/__tests__/alertIncidentPresentation.test.ts",
                    "frontend-modern/src/utils/__tests__/alertIncidentPresentation.branchcov0717.test.ts",
                    "frontend-modern/src/components/Alerts/IncidentTimelinePanel.tsx",
                    RECEIPT,
                ],
            ),
            (
                "standalone utils presentation module and spec",
                [
                    "frontend-modern/src/utils/workloadGuestPresentation.ts",
                    "frontend-modern/src/utils/workloadGuestPresentation.spec.ts",
                ],
            ),
            (
                "page component with test and receipt",
                [
                    "frontend-modern/src/pages/Proxmox.tsx",
                    "frontend-modern/src/pages/__tests__/Proxmox.test.tsx",
                    RECEIPT,
                ],
            ),
            (
                "stores modules and tests",
                [
                    "frontend-modern/src/stores/alertsActivation.ts",
                    "frontend-modern/src/stores/containerUpdates.ts",
                    "frontend-modern/src/stores/__tests__/websocket-resilience.test.ts",
                    RECEIPT,
                ],
            ),
            (
                "non-excluded utils helpers and tests",
                [
                    "frontend-modern/src/utils/relativeTimeClock.ts",
                    "frontend-modern/src/utils/truenasDatasetState.ts",
                    "frontend-modern/src/utils/vmwareDisplay.ts",
                    "frontend-modern/src/utils/__tests__/relativeTimeClock.test.ts",
                    RECEIPT,
                ],
            ),
            (
                "non-excluded api modules and tests",
                [
                    "frontend-modern/src/api/monitoring.ts",
                    "frontend-modern/src/api/nodes.ts",
                    "frontend-modern/src/api/resourceOperatorState.ts",
                    "frontend-modern/src/api/resourceOperatorStateEvents.ts",
                    "frontend-modern/src/api/__tests__/resourceOperatorState.test.ts",
                    RECEIPT,
                ],
            ),
            (
                "hooks and types modules and tests",
                [
                    "frontend-modern/src/hooks/useUnifiedResources.ts",
                    "frontend-modern/src/hooks/__tests__/useResources.test.ts",
                    "frontend-modern/src/types/resource.ts",
                    "frontend-modern/src/types/alerts.ts",
                    RECEIPT,
                ],
            ),
            (
                "component with companion Help guide mirror and DOC_SUITES test",
                [
                    "frontend-modern/src/features/alerts/AlertOverviewAlertCard.tsx",
                    "frontend-modern/src/features/alerts/__tests__/AlertOverviewAlertCard.test.tsx",
                    "docs/ALERTING.md",
                    "frontend-modern/public/docs/ALERTING.md",
                    "docs/OIDC.md",
                    "frontend-modern/public/docs/OIDC.md",
                    "scripts/tests/test_alerting_outage_help_docs.py",
                    "scripts/tests/test_oidc_session_docs.py",
                    RECEIPT,
                ],
            ),
            (
                "component with companion subsystem contract docs",
                [
                    "frontend-modern/src/features/alerts/AlertDeliveryLogCard.tsx",
                    "frontend-modern/src/features/alerts/AlertDeliveryLogCard.test.tsx",
                    "docs/release-control/v6/internal/subsystems/alerts.md",
                    "docs/release-control/v6/internal/subsystems/frontend-primitives.md",
                    "docs/release-control/v6/internal/subsystems/unified-resources.md",
                    RECEIPT,
                ],
            ),
            (
                "component with companion Playwright E2E spec and visual snapshot",
                [
                    "frontend-modern/src/features/alerts/AlertDeliveryLogCard.tsx",
                    "tests/integration/tests/06-theme-visual.spec.ts",
                    "tests/integration/tests/06-theme-visual.spec.ts-snapshots/alerts-dark-linux.png",
                    RECEIPT,
                ],
            ),
            (
                "i18n modules, locale catalogs, and tests",
                [
                    "frontend-modern/src/components/Settings/GeneralSettingsPanel.tsx",
                    "frontend-modern/src/i18n/messages.ts",
                    "frontend-modern/src/i18n/messages.de.ts",
                    "frontend-modern/src/i18n/messages.es.ts",
                    "frontend-modern/src/i18n/messages.fr.ts",
                    "frontend-modern/src/i18n/catalogs.ts",
                    "frontend-modern/src/i18n/__tests__/i18n.test.ts",
                    RECEIPT,
                ],
            ),
            (
                "App shell components, stylesheets, and root tests",
                [
                    "frontend-modern/src/App.tsx",
                    "frontend-modern/src/AppLayout.tsx",
                    "frontend-modern/src/useAppRuntimeState.ts",
                    "frontend-modern/src/index.css",
                    "frontend-modern/src/tailwind-palette.css",
                    "frontend-modern/src/__tests__/App.architecture.test.ts",
                    "frontend-modern/src/__tests__/App.firstLoad.test.ts",
                    "frontend-modern/src/__tests__/AppLayout.test.tsx",
                    "frontend-modern/src/__tests__/useAppRuntimeState.test.ts",
                    RECEIPT,
                ],
            ),
            (
                "component with companion unreleased release notes",
                [
                    "frontend-modern/src/features/summary/SummaryRows.tsx",
                    "docs/releases/RELEASE_NOTES_UNRELEASED.md",
                    RECEIPT,
                ],
            ),
            (
                "component with companion bundle size baseline",
                [
                    "frontend-modern/src/components/shared/HistoryChartHeader.tsx",
                    "frontend-modern/.bundlesize.json",
                    RECEIPT,
                ],
            ),
        )
        for label, files in admitted_sets:
            with self.subTest(label=label):
                self.git("reset", "--hard", self.base)
                for path in files:
                    self.write(path, "export const fixture = 1;\n")
                head = self.commit()
                self.assertEqual(self.component_scope(self.base, head), "only=true")

    def test_admits_component_with_new_static_help_witness_but_rejects_non_static(self):
        static_witness = (
            "import unittest\n"
            "from pathlib import Path\n\n"
            "class HelpWitnessTest(unittest.TestCase):\n"
            "    def test_ok(self):\n"
            "        self.assertTrue(Path('docs/ALERTING.md').name.endswith('.md'))\n"
        )
        self.git("reset", "--hard", self.base)
        self.write("frontend-modern/src/features/alerts/AlertOverviewAlertCard.tsx", "export const ok = 1;\n")
        self.write("docs/ALERTING.md", "# Alerting\n")
        self.write("frontend-modern/public/docs/ALERTING.md", "# Alerting\n")
        self.write("scripts/tests/test_new_alert_help_docs.py", static_witness)
        self.assertEqual(self.component_scope(self.base, self.commit()), "only=true")

        non_static_witness = (
            "import subprocess\n"
            "import unittest\n\n"
            "class NonStaticTest(unittest.TestCase):\n"
            "    def test_bad(self):\n"
            "        subprocess.run(['true'], check=True)\n"
        )
        self.git("reset", "--hard", self.base)
        self.write("frontend-modern/src/features/alerts/AlertOverviewAlertCard.tsx", "export const ok = 1;\n")
        self.write("scripts/tests/test_new_alert_help_docs.py", non_static_witness)
        self.assertEqual(self.component_scope(self.base, self.commit()), "only=false")

    def test_tests_and_receipts_alone_do_not_admit_component_only(self):
        for files in (
            [
                "frontend-modern/src/utils/__tests__/alertIncidentPresentation.test.ts",
                RECEIPT,
            ],
            [
                "frontend-modern/src/features/platformPage/__tests__/sharedPlatformPage.headings.test.tsx",
                "frontend-modern/src/features/platformPage/sharedPlatformPage.test.tsx",
            ],
            [
                "docs/ALERTING.md",
                "frontend-modern/public/docs/ALERTING.md",
                "scripts/tests/test_alerting_outage_help_docs.py",
            ],
            [
                "docs/release-control/v6/internal/subsystems/alerts.md",
                "docs/release-control/v6/internal/subsystems/frontend-primitives.md",
            ],
            [
                "tests/integration/tests/06-theme-visual.spec.ts",
                "tests/integration/tests/06-theme-visual.spec.ts-snapshots/alerts-dark-linux.png",
            ],
            [
                "docs/releases/RELEASE_NOTES_UNRELEASED.md",
            ],
            [
                "frontend-modern/.bundlesize.json",
            ],
            [
                "frontend-modern/src/i18n/__tests__/i18n.test.ts",
            ],
            [
                "frontend-modern/src/__tests__/AppLayout.test.tsx",
            ],
            [
                "frontend-modern/src/__tests__/App.architecture.test.ts",
            ],
            [
                "frontend-modern/src/__tests__/useAppRuntimeState.test.ts",
            ],
        ):
            with self.subTest(files=files):
                self.git("reset", "--hard", self.base)
                for path in files:
                    self.write(path, "test fixture\n")
                head = self.commit()
                self.assertEqual(self.component_scope(self.base, head), "only=false")

    def test_excluded_paths_and_non_regular_changes_keep_full_validation(self):
        self.write("frontend-modern/src/features/platformPage/sharedPlatformPage.tsx", "export const ok = 1;\n")
        admitted = self.commit()
        self.assertEqual(self.component_scope(self.base, admitted), "only=true")

        excluded_paths = (
            "frontend-modern/src/components/Settings/types.d.ts",
            "frontend-modern/src/components/Settings/catalog.generated.ts",
            "frontend-modern/src/styles/theme.css",
            "frontend-modern/src/index.tsx",
            "frontend-modern/src/constants.ts",
            "frontend-modern/src/vite-env.d.ts",
            "frontend-modern/src/features/platformPage/types.d.ts",
            "frontend-modern/src/utils/featureReleases.json",
            "frontend-modern/src/utils/featureReleases.ts",
            "frontend-modern/src/utils/apiClient.ts",
            "frontend-modern/src/utils/agentInstallCommand.ts",
            "frontend-modern/src/utils/workloads.ts",
            "frontend-modern/src/utils/platformSupportManifest.generated.ts",
            "frontend-modern/src/utils/selfHostedFeatureCatalog.generated.ts",
            "frontend-modern/src/utils/nested/alertPresentation.ts",
            "frontend-modern/src/utils/__tests__/featureReleases.build.test.ts",
            "frontend-modern/src/utils/__tests__/agentInstallCommand.test.ts",
            "frontend-modern/src/utils/__tests__/apiClient.serverClock.test.ts",
            "frontend-modern/src/utils/__tests__/workloads.test.ts",
            "frontend-modern/src/api/agentCapabilities.ts",
            "frontend-modern/src/api/connections.ts",
            "frontend-modern/src/api/settings.ts",
            "frontend-modern/src/api/generated/agentCapabilities.ts",
            "frontend-modern/src/api/nested/monitoring.ts",
            "frontend-modern/src/api/__tests__/agentCapabilities.test.ts",
            "frontend-modern/src/api/__tests__/connections.test.ts",
            "frontend-modern/src/api/__tests__/settings.test.ts",
            "frontend-modern/src/hooks/nested/useUnifiedResources.ts",
            "frontend-modern/src/types/nested/resource.ts",
            "frontend-modern/src/types/ambient.d.ts",
            "frontend-modern/src/routing/resourceLinks.ts",
            "frontend-modern/src/stores/nested/alertsActivation.ts",
            "frontend-modern/src/pages/nested/Proxmox.tsx",
            "frontend-modern/src/pages/Proxmox.ts",
            "frontend-modern/src/i18n/types.d.ts",
            "frontend-modern/src/i18n/catalog.generated.ts",
            "frontend-modern/src/i18n/nested/messages.ts",
            "frontend-modern/src/__tests__/ConnectionStatusBadge.test.tsx",
            "docs/releases/v6.11.0.md",
            "frontend-modern/package.json",
            "frontend-modern/package-lock.json",
            "frontend-modern/vite.config.ts",
            "frontend-modern/vitest.projects.ts",
            "frontend-modern/eslint.config.js",
            "docs/KUBERNETES.md",
            "frontend-modern/public/docs/KUBERNETES.md",
            "docs/FAQ.md",
            "frontend-modern/public/docs/FAQ.md",
            "docs/TRUENAS.md",
            "frontend-modern/public/docs/TRUENAS.md",
            "docs/RBAC.md",
            "docs/MULTI_TENANT.md",
            "docs/API.md",
            "docs/INSTALL.md",
            "docs/TROUBLESHOOTING.md",
            "docs/ISSUE_TRIAGE.md",
            "docs/UNKNOWN_NEW_GUIDE.md",
            "docs/release-control/v6/internal/subsystems/deployment-installability.md",
            "docs/release-control/v6/internal/subsystems/registry.json",
            "docs/release-control/v6/internal/subsystems/registry.schema.json",
            "docs/release-control/v6/internal/subsystems/unknown-subsystem.md",
            "docs/release-control/v6/internal/status.json",
            "tests/integration/tests/helpers.ts",
            "tests/integration/tests/runtime-defaults.ts",
            "tests/integration/tests/journeys/example.spec.ts",
            "tests/integration/tests/06-theme-visual.spec.ts-snapshots/notes.txt",
            "tests/integration/playwright.config.ts",
            "tests/integration/package.json",
            "scripts/tests/test_auto_update_systemd.py",
            "scripts/tests/test_troubleshooting_logs.py",
            "scripts/ci_component_only.py",
            ".github/workflows/build-and-test.yml",
            "frontend-modern/src/utils/bad\nPresentation.ts",
        )
        for path in excluded_paths:
            with self.subTest(path=path):
                self.git("reset", "--hard", admitted)
                self.git("reset", "--soft", self.base)
                if path == "scripts/ci_component_only.py":
                    with (self.repo / path).open("a") as script:
                        script.write("\n# modified admission control\n")
                else:
                    self.write(path, "excluded input\n")
                self.assertEqual(self.component_scope(self.base, self.commit()), "only=false")

        # Executable mode bit on an otherwise admitted path stays excluded.
        self.git("reset", "--hard", admitted)
        script_like = self.repo / "frontend-modern/src/utils/execPresentation.ts"
        script_like.parent.mkdir(parents=True, exist_ok=True)
        script_like.write_text("export const x = 1;\n")
        script_like.chmod(0o755)
        self.assertEqual(self.component_scope(admitted, self.commit()), "only=false")

        # Symlink at an otherwise admitted presentation path stays excluded.
        self.git("reset", "--hard", admitted)
        symlink_path = self.repo / "frontend-modern/src/utils/linkedPresentation.ts"
        symlink_path.parent.mkdir(parents=True, exist_ok=True)
        symlink_path.symlink_to("apiClient.ts")
        self.assertEqual(self.component_scope(admitted, self.commit()), "only=false")

    def test_no_skipped_go_source_references_an_admitted_component_path(self):
        # Component-only CI runs ./internal/unifiedresources, ./internal/telemetry,
        # and TestContract_AgentCapabilitiesFrontendTypesAreGeneratedFromManifest
        # (which reads AgentIntegrationsPanel.tsx). Any other Go file referencing
        # a frontend-modern/src/ path must stay off the component-only fast path.
        always_run_go_prefixes = (
            "internal/unifiedresources/",
            "internal/telemetry/",
        )
        always_run_api_contract_targets = {
            ("internal/api/contract_test.go", "frontend-modern/src/components/Settings/AgentIntegrationsPanel.tsx"),
        }
        literal_re = re.compile(
            r"(?:frontend-modern/)?(src/(?:(?:components|features|pages|stores|utils|api|hooks|types|routing|contexts|i18n|services|__tests__)/[A-Za-z0-9_./-]+|App\.tsx|AppLayout\.tsx|useAppRuntimeState\.ts|index\.css|tailwind-palette\.css))"
        )
        join_re = re.compile(r'"frontend-modern"\s*,\s*"src"((?:\s*,\s*"[^"]+")+)')

        violations = []
        for go_file in sorted(ROOT.rglob("*.go")):
            rel = go_file.relative_to(ROOT).as_posix()
            if rel.startswith(always_run_go_prefixes):
                continue
            text = go_file.read_text(encoding="utf-8", errors="ignore")
            targets = set(
                "frontend-modern/" + m.group(1).rstrip(".,;:")
                for m in literal_re.finditer(text)
            )
            for m in join_re.finditer(text):
                parts = re.findall(r'"([^"]+)"', m.group(1))
                targets.add("frontend-modern/src/" + "/".join(parts))
            for target in sorted(targets):
                if (rel, target) in always_run_api_contract_targets:
                    continue
                encoded = target.encode("utf-8")
                if (
                    ci_component_only.is_admitted_component_source(encoded)
                    or ci_component_only.is_admitted_component_test(encoded)
                ):
                    violations.append(f"{rel} -> {target}")

        self.assertEqual(
            violations,
            [],
            "Go files skipped by component-only CI reference admitted frontend paths: "
            + ", ".join(violations),
        )

    def test_no_skipped_go_source_references_an_admitted_companion_doc_or_test(self):
        # Any doc or script test referenced by a Go file skipped under
        # component-only CI must stay off the fast path.
        always_run_go_prefixes = (
            "internal/unifiedresources/",
            "internal/telemetry/",
        )
        self.assertNotIn(b"ISSUE_TRIAGE.md", ci_component_only.ADMITTED_COMPANION_DOC_SLUGS)
        for slug in sorted(ci_component_only.ADMITTED_COMPANION_DOC_SLUGS):
            name = slug.decode("ascii")
            self.assertTrue(
                (ROOT / "frontend-modern/public/docs" / name).is_file(),
                f"admitted companion doc slug missing from shipped public/docs: {name}",
            )

        md_re = re.compile(r"\b([A-Za-z0-9_.-]+\.md)\b")
        admin_doc_re = re.compile(r'adminDocBodies\([^,]+,\s*"([A-Za-z0-9_-]+)"')
        script_test_re = re.compile(r"(scripts/tests/[A-Za-z0-9_.-]+\.py)")

        doc_violations = []
        test_violations = []
        self.assertTrue(
            (ROOT / "docs/releases/RELEASE_NOTES_UNRELEASED.md").is_file(),
            "companion RELEASE_NOTES_UNRELEASED.md missing from docs/releases",
        )
        for go_file in sorted(ROOT.rglob("*.go")):
            rel = go_file.relative_to(ROOT).as_posix()
            if rel.startswith(always_run_go_prefixes):
                continue
            text = go_file.read_text(encoding="utf-8", errors="ignore")
            referenced_slugs = {m.group(1) for m in md_re.finditer(text)}
            referenced_slugs.update(f"{m.group(1)}.md" for m in admin_doc_re.finditer(text))
            for slug in sorted(referenced_slugs):
                if (
                    slug.encode("utf-8") in ci_component_only.ADMITTED_COMPANION_DOC_SLUGS
                    or slug == "RELEASE_NOTES_UNRELEASED.md"
                ):
                    doc_violations.append(f"{rel} -> {slug}")
            for match in script_test_re.finditer(text):
                target = match.group(1).encode("utf-8")
                if ci_component_only.is_admitted_companion_doc_test(target) or (
                    ci_component_only.is_committed_static_help_witness
                    and target.endswith(b"_docs.py")
                ):
                    test_violations.append(f"{rel} -> {match.group(1)}")

        self.assertEqual(
            doc_violations,
            [],
            "Go files skipped by component-only CI reference admitted companion docs: "
            + ", ".join(doc_violations),
        )
        self.assertEqual(
            test_violations,
            [],
            "Go files skipped by component-only CI reference admitted companion doc tests: "
            + ", ".join(test_violations),
        )

    def test_no_skipped_go_source_references_an_admitted_subsystem_doc_or_e2e_file(self):
        # Canonical Governance runs `go test ./internal/repoctl -count=1` on
        # every PR to main. Component-only CI runs internal/unifiedresources
        # and internal/telemetry. Any other Go file referencing an admitted
        # subsystem contract doc or companion E2E spec/snapshot must stay off
        # the component-only fast path.
        canonical_governance = (ROOT / ".github/workflows/canonical-governance.yml").read_text(
            encoding="utf-8"
        )
        self.assertIn(
            "go test ./internal/repoctl -count=1",
            canonical_governance,
            "Canonical Governance must keep running internal/repoctl when subsystem docs ride component-only PRs",
        )
        self.assertNotIn(
            b"deployment-installability.md",
            ci_component_only.ADMITTED_SUBSYSTEM_CONTRACT_SLUGS,
        )
        for slug in sorted(ci_component_only.ADMITTED_SUBSYSTEM_CONTRACT_SLUGS):
            name = slug.decode("ascii")
            self.assertTrue(
                (ROOT / "docs/release-control/v6/internal/subsystems" / name).is_file(),
                f"admitted subsystem contract doc missing: {name}",
            )

        covered_go_prefixes = (
            "internal/unifiedresources/",
            "internal/telemetry/",
            "internal/repoctl/",
        )
        subsystems_literal_re = re.compile(
            r"docs/release-control/v6/internal/subsystems/([a-z0-9-]+\.md)"
        )
        subsystems_join_re = re.compile(
            r'"docs"\s*,\s*"release-control"\s*,\s*"v6"\s*,\s*"internal"\s*,\s*"subsystems"\s*,\s*"([a-z0-9-]+\.md)"'
        )
        e2e_tests_re = re.compile(r"tests/integration/tests/[A-Za-z0-9_./-]+")

        subsystem_violations = []
        e2e_violations = []
        for go_file in sorted(ROOT.rglob("*.go")):
            rel = go_file.relative_to(ROOT).as_posix()
            if rel.startswith(covered_go_prefixes):
                continue
            text = go_file.read_text(encoding="utf-8", errors="ignore")
            referenced_slugs = {m.group(1) for m in subsystems_literal_re.finditer(text)}
            referenced_slugs.update(m.group(1) for m in subsystems_join_re.finditer(text))
            for slug in sorted(referenced_slugs):
                if slug.encode("utf-8") in ci_component_only.ADMITTED_SUBSYSTEM_CONTRACT_SLUGS:
                    subsystem_violations.append(f"{rel} -> {slug}")
            for match in e2e_tests_re.finditer(text):
                target = match.group(0).rstrip(".,;:")
                if ci_component_only.is_admitted_companion_e2e_file(target.encode("utf-8")):
                    e2e_violations.append(f"{rel} -> {target}")

        self.assertEqual(
            subsystem_violations,
            [],
            "Go files skipped by component-only CI reference admitted subsystem contract docs: "
            + ", ".join(subsystem_violations),
        )
        self.assertEqual(
            e2e_violations,
            [],
            "Go files skipped by component-only CI reference admitted companion E2E files: "
            + ", ".join(e2e_violations),
        )

    def test_no_skipped_go_source_references_bundlesize_and_frontend_build_still_checks_it(self):
        self.assertTrue(
            (ROOT / "frontend-modern/.bundlesize.json").is_file(),
            "companion frontend-modern/.bundlesize.json missing",
        )
        jobs = yaml.safe_load(BUILD.read_text(encoding="utf-8"))["jobs"]
        frontend_build = jobs["frontend-build"]
        self.assertNotIn("component_only", str(frontend_build.get("if", "")))
        self.assertIn("npm run check:bundlesize", str(frontend_build["steps"]))

        always_run_go_prefixes = (
            "internal/unifiedresources/",
            "internal/telemetry/",
        )
        violations = []
        for go_file in sorted(ROOT.rglob("*.go")):
            rel = go_file.relative_to(ROOT).as_posix()
            if rel.startswith(always_run_go_prefixes):
                continue
            text = go_file.read_text(encoding="utf-8", errors="ignore")
            if ".bundlesize.json" in text:
                violations.append(rel)
        self.assertEqual(
            violations,
            [],
            "Go files skipped by component-only CI reference frontend-modern/.bundlesize.json: "
            + ", ".join(violations),
        )


if __name__ == "__main__":
    unittest.main()
